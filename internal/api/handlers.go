// Package api — HTTP-эндпоинты сервиса.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"simple-service/internal/analytics"
	"simple-service/internal/metrics"
	"simple-service/internal/pipeline"
	"simple-service/internal/store"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	maxBody     = 1 << 20
	maxBatch    = 1000
	maxDeviceID = 64
)

type Server struct {
	cfg   analytics.Config
	store store.Store
	proc  *pipeline.Processor
	cache *ttlCache // nil, если кеш выключен
}

func NewServer(cfg analytics.Config, st store.Store, proc *pipeline.Processor, cacheTTL time.Duration) *Server {
	s := &Server{cfg: cfg, store: st, proc: proc}
	if cacheTTL > 0 {
		s.cache = newTTLCache(cacheTTL)
	}
	return s
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /ingest", metrics.Instrument("ingest", s.ingest))
	mux.HandleFunc("GET /analyze", metrics.Instrument("analyze", s.analyze))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", s.ready)
	mux.Handle("GET /metrics", promhttp.Handler())
	return mux
}

// ingest принимает одно событие или массив событий:
// {"device_id":"dev-1","timestamp":"2026-12-21T10:00:00Z","cpu":42.5,"rps":120}
func (s *Server) ingest(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "body too large")
		return
	}
	events, err := decodeEvents(body)
	if err != nil {
		metrics.EventsRejected.WithLabelValues("invalid").Inc()
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	accepted := 0
	for _, ev := range events {
		if err := s.proc.Submit(ev); err != nil {
			// часть пачки могла уже попасть в очередь — сообщаем, сколько именно
			w.Header().Set("Retry-After", "1")
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "accepted": accepted})
			return
		}
		accepted++
	}
	writeJSON(w, http.StatusAccepted, map[string]int{"accepted": accepted})
}

func decodeEvents(body []byte) ([]pipeline.Event, error) {
	var events []pipeline.Event
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(body, &events); err != nil {
			return nil, errors.New("invalid JSON: " + err.Error())
		}
	} else {
		var ev pipeline.Event
		if err := json.Unmarshal(body, &ev); err != nil {
			return nil, errors.New("invalid JSON: " + err.Error())
		}
		events = []pipeline.Event{ev}
	}
	if len(events) == 0 || len(events) > maxBatch {
		return nil, errors.New("batch must contain 1..1000 events")
	}
	now := time.Now().UTC()
	for i := range events {
		ev := &events[i]
		ev.DeviceID = strings.TrimSpace(ev.DeviceID)
		switch {
		case ev.DeviceID == "" || len(ev.DeviceID) > maxDeviceID:
			return nil, errors.New("device_id is required (max 64 chars)")
		case ev.CPU < 0 || ev.CPU > 100:
			return nil, errors.New("cpu must be in range 0..100")
		case ev.RPS < 0:
			return nil, errors.New("rps must be >= 0")
		}
		if ev.Timestamp.IsZero() {
			ev.Timestamp = now
		}
	}
	return events, nil
}

// analyze без параметров отдаёт сводку по всем устройствам,
// с ?device_id= — последний результат анализа конкретного устройства.
func (s *Server) analyze(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("device_id"))
	key := "device:" + id
	if id == "" {
		key = "summary"
	}

	if s.cache != nil {
		if body, ok := s.cache.get(key); ok {
			metrics.CacheRequests.WithLabelValues("local_hit").Inc()
			writeRaw(w, http.StatusOK, body)
			return
		}
	}

	var body []byte
	var err error
	if id == "" {
		body, err = s.summary(r.Context())
	} else {
		body, err = s.deviceAnalysis(r.Context(), id)
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "no data for device "+id)
		return
	case err != nil:
		metrics.StoreErrors.WithLabelValues("analyze").Inc()
		writeError(w, http.StatusBadGateway, "store error")
		return
	}
	if s.cache != nil {
		s.cache.set(key, body)
	}
	writeRaw(w, http.StatusOK, body)
}

// deviceAnalysis: с кешем берём готовый результат, сохранённый воркером;
// без кеша (или если результата нет) пересчитываем по окну из хранилища.
func (s *Server) deviceAnalysis(ctx context.Context, id string) ([]byte, error) {
	if s.cache != nil {
		body, err := s.store.LoadAnalysis(ctx, id)
		if err == nil {
			metrics.CacheRequests.WithLabelValues("redis_hit").Inc()
			return body, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	win, err := s.store.Window(ctx, id)
	if err != nil {
		return nil, err
	}
	metrics.CacheRequests.WithLabelValues("computed").Inc()
	last := win[len(win)-1]
	a := pipeline.Analyze(s.cfg, pipeline.Event{DeviceID: id, Timestamp: time.Now().UTC(), CPU: last.CPU, RPS: last.RPS}, win[:len(win)-1])
	return json.Marshal(a)
}

func (s *Server) summary(ctx context.Context) ([]byte, error) {
	devices, err := s.store.DeviceCount(ctx)
	if err != nil {
		return nil, err
	}
	recent, err := s.store.RecentAnomalies(ctx, 20)
	if err != nil {
		return nil, err
	}
	metrics.CacheRequests.WithLabelValues("computed").Inc()
	return json.Marshal(map[string]any{
		"devices":          devices,
		"window_size":      s.cfg.WindowSize,
		"threshold":        s.cfg.Threshold,
		"recent_anomalies": recent,
	})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	w.Write([]byte("ready"))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	b, _ := json.Marshal(v)
	writeRaw(w, code, b)
}

func writeRaw(w http.ResponseWriter, code int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	w.Write(body)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

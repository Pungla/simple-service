// Package metrics — метрики Prometheus сервиса.
package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	HTTPRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "http_requests_total",
		Help: "HTTP requests by handler and status code",
	}, []string{"handler", "code"})

	HTTPDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "http_request_duration_seconds",
		Help:    "HTTP request latency",
		Buckets: []float64{.0001, .00025, .0005, .001, .0025, .005, .01, .025, .05, .1, .25, .5, 1},
	}, []string{"handler"})

	EventsIngested = promauto.NewCounter(prometheus.CounterOpts{
		Name: "events_ingested_total",
		Help: "Events accepted into the processing queue",
	})

	EventsRejected = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "events_rejected_total",
		Help: "Events rejected (invalid, queue_full)",
	}, []string{"reason"})

	EventsProcessed = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "events_processed_total",
		Help: "Events processed by analytics workers (ok, error)",
	}, []string{"result"})

	ProcessingDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "event_processing_duration_seconds",
		Help:    "Time from dequeue to stored analysis",
		Buckets: []float64{.0002, .0005, .001, .0025, .005, .01, .025, .05, .1},
	})

	QueueDepth = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "processing_queue_depth",
		Help: "Events waiting in worker queues",
	})

	Anomalies = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "anomalies_total",
		Help: "Detected anomalies (|z| > threshold) by metric",
	}, []string{"metric"})

	ForecastAccuracy = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "forecast_accuracy",
		Help: "Exponentially smoothed 1-APE of the rolling-average forecast",
	}, []string{"metric"})

	LastZScore = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "zscore_abs",
		Help:    "Distribution of |z| for incoming values",
		Buckets: []float64{.5, 1, 1.5, 2, 2.5, 3, 4, 6, 10},
	}, []string{"metric"})

	CacheRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "analyze_cache_requests_total",
		Help: "Lookups for /analyze by result (local_hit, redis_hit, computed)",
	}, []string{"result"})

	StoreErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "store_errors_total",
		Help: "Errors talking to the store (Redis)",
	}, []string{"op"})
)

type recorder struct {
	http.ResponseWriter
	code int
}

func (r *recorder) WriteHeader(code int) {
	r.code = code
	r.ResponseWriter.WriteHeader(code)
}

// Instrument оборачивает обработчик: имя handler задаётся явно,
// чтобы число временных рядов не зависело от параметров запроса.
func Instrument(name string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w, code: http.StatusOK}
		h(rec, r)
		HTTPRequests.WithLabelValues(name, strconv.Itoa(rec.code)).Inc()
		HTTPDuration.WithLabelValues(name).Observe(time.Since(start).Seconds())
	}
}

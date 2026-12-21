// Package pipeline — асинхронная обработка потока событий.
// HTTP-обработчик только проверяет данные и кладёт событие в канал,
// а расчёты ведут фоновые горутины-воркеры.
package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"log"
	"math"
	"sync"
	"time"

	"simple-service/internal/analytics"
	"simple-service/internal/metrics"
	"simple-service/internal/store"
)

var ErrQueueFull = errors.New("processing queue is full")

// Event — входящее измерение от устройства.
type Event struct {
	DeviceID  string    `json:"device_id"`
	Timestamp time.Time `json:"timestamp"`
	CPU       float64   `json:"cpu"`
	RPS       float64   `json:"rps"`
}

// Analysis — результат анализа, который отдаёт /analyze.
type Analysis struct {
	DeviceID  string           `json:"device_id"`
	Timestamp time.Time        `json:"timestamp"`
	CPU       analytics.Result `json:"cpu"`
	RPS       analytics.Result `json:"rps"`
	Window    int              `json:"window_size"`
	Threshold float64          `json:"threshold"`
}

// Analyze считает результат для нового события по окну предыдущих значений.
func Analyze(cfg analytics.Config, ev Event, history []store.Sample) Analysis {
	cpuHist := make([]float64, len(history))
	rpsHist := make([]float64, len(history))
	for i, s := range history {
		cpuHist[i], rpsHist[i] = s.CPU, s.RPS
	}
	return Analysis{
		DeviceID:  ev.DeviceID,
		Timestamp: ev.Timestamp,
		CPU:       analytics.Evaluate(cfg, cpuHist, ev.CPU),
		RPS:       analytics.Evaluate(cfg, rpsHist, ev.RPS),
		Window:    cfg.WindowSize,
		Threshold: cfg.Threshold,
	}
}

type Processor struct {
	cfg    analytics.Config
	store  store.Store
	shards []chan Event
	wg     sync.WaitGroup

	accMu sync.Mutex
	acc   map[string]float64 // сглаженная точность прогноза по метрикам
}

// New запускает workers горутин. События одного устройства всегда попадают
// в один и тот же канал (по хешу device_id), поэтому внутри пода порядок
// событий устройства сохраняется.
func New(cfg analytics.Config, st store.Store, workers, queueSize int) *Processor {
	p := &Processor{
		cfg:    cfg,
		store:  st,
		shards: make([]chan Event, workers),
		acc:    map[string]float64{},
	}
	per := queueSize / workers
	if per < 1 {
		per = 1
	}
	for i := range p.shards {
		p.shards[i] = make(chan Event, per)
		p.wg.Add(1)
		go p.worker(p.shards[i])
	}
	go p.reportQueueDepth()
	return p
}

// Submit не блокируется: при переполнении очереди событие отклоняется,
// и клиент получает 503. Это защищает сервис от лавинообразной нагрузки.
func (p *Processor) Submit(ev Event) error {
	h := fnv.New32a()
	h.Write([]byte(ev.DeviceID))
	select {
	case p.shards[h.Sum32()%uint32(len(p.shards))] <- ev:
		metrics.EventsIngested.Inc()
		return nil
	default:
		metrics.EventsRejected.WithLabelValues("queue_full").Inc()
		return ErrQueueFull
	}
}

func (p *Processor) worker(ch <-chan Event) {
	defer p.wg.Done()
	for ev := range ch {
		start := time.Now()
		if err := p.process(ev); err != nil {
			metrics.EventsProcessed.WithLabelValues("error").Inc()
			log.Printf("process %s: %v", ev.DeviceID, err)
			continue
		}
		metrics.EventsProcessed.WithLabelValues("ok").Inc()
		metrics.ProcessingDuration.Observe(time.Since(start).Seconds())
	}
}

func (p *Processor) process(ev Event) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	history, err := p.store.Push(ctx, ev.DeviceID, store.Sample{CPU: ev.CPU, RPS: ev.RPS})
	if err != nil {
		metrics.StoreErrors.WithLabelValues("push").Inc()
		return err
	}
	a := Analyze(p.cfg, ev, history)

	var anomalies []store.AnomalyRecord
	for _, m := range []struct {
		name string
		res  analytics.Result
	}{{"cpu", a.CPU}, {"rps", a.RPS}} {
		if m.res.Samples < p.cfg.MinSamples {
			continue
		}
		metrics.LastZScore.WithLabelValues(m.name).Observe(math.Abs(m.res.ZScore))
		if m.res.Anomaly {
			metrics.Anomalies.WithLabelValues(m.name).Inc()
			anomalies = append(anomalies, store.AnomalyRecord{
				DeviceID: ev.DeviceID, Timestamp: ev.Timestamp,
				Metric: m.name, Value: m.res.Value, ZScore: m.res.ZScore,
			})
			continue
		}
		p.trackAccuracy(m.name, m.res)
	}

	body, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := p.store.SaveAnalysis(ctx, ev.DeviceID, body, anomalies); err != nil {
		metrics.StoreErrors.WithLabelValues("save").Inc()
		return err
	}
	return nil
}

// trackAccuracy ведёт экспоненциально сглаженную оценку 1 − |ошибка|/значение
// для прогноза по скользящему среднему (аномальные точки не учитываются).
func (p *Processor) trackAccuracy(metric string, r analytics.Result) {
	if r.Value == 0 {
		return
	}
	acc := 1 - math.Abs(r.Value-r.Forecast)/math.Abs(r.Value)
	p.accMu.Lock()
	prev, ok := p.acc[metric]
	if !ok {
		prev = acc
	}
	cur := prev + 0.01*(acc-prev)
	p.acc[metric] = cur
	p.accMu.Unlock()
	metrics.ForecastAccuracy.WithLabelValues(metric).Set(cur)
}

func (p *Processor) reportQueueDepth() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for range t.C {
		n := 0
		for _, ch := range p.shards {
			n += len(ch)
		}
		metrics.QueueDepth.Set(float64(n))
	}
}

// Close закрывает очереди и ждёт, пока воркеры обработают оставшиеся события.
func (p *Processor) Close() {
	for _, ch := range p.shards {
		close(ch)
	}
	p.wg.Wait()
}

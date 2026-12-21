package analytics

import "math"

// Config — параметры аналитики, задаются через ConfigMap.
type Config struct {
	WindowSize int     // размер скользящего окна (по заданию 50 событий)
	Threshold  float64 // порог |z| для аномалии (по заданию 2)
	MinSamples int     // сколько значений нужно в окне, прежде чем делать выводы
}

func DefaultConfig() Config {
	return Config{WindowSize: 50, Threshold: 2, MinSamples: 10}
}

// Result — результат анализа одного нового значения.
type Result struct {
	Value    float64 `json:"value"`
	Forecast float64 `json:"forecast"` // прогноз, сделанный до прихода значения: среднее по окну
	Smoothed float64 `json:"smoothed"` // скользящее среднее с учётом нового значения
	ZScore   float64 `json:"zscore"`
	Anomaly  bool    `json:"anomaly"`
	Samples  int     `json:"samples"` // сколько значений было в окне на момент оценки
}

// Evaluate сравнивает новое значение x с окном history, в котором
// лежат предыдущие значения (без x). Прогноз на следующий шаг — это
// скользящее среднее: для метрик без резких трендов (загрузка CPU, RPS)
// оно даёт неплохую оценку и сглаживает шум.
func Evaluate(cfg Config, history []float64, x float64) Result {
	if len(history) > cfg.WindowSize {
		history = history[len(history)-cfg.WindowSize:]
	}
	st := Compute(history)
	r := Result{Value: x, Forecast: st.Mean, Samples: st.N}
	if st.N == 0 {
		r.Forecast = x
	}

	if st.N >= cfg.MinSamples {
		r.ZScore = st.ZScore(x)
		r.Anomaly = math.Abs(r.ZScore) > cfg.Threshold
	}

	// сглаженное значение — среднее по окну, куда уже вошёл x
	// (самое старое значение при этом вытесняется)
	n := st.N
	sum := st.Mean * float64(n)
	if n == cfg.WindowSize {
		sum -= history[0]
		n--
	}
	r.Smoothed = (sum + x) / float64(n+1)
	return r
}

// Detector хранит окно в памяти и анализирует поток одной метрики.
type Detector struct {
	cfg Config
	win *Window
}

func NewDetector(cfg Config) *Detector {
	return &Detector{cfg: cfg, win: NewWindow(cfg.WindowSize)}
}

func (d *Detector) Observe(x float64) Result {
	r := Evaluate(d.cfg, d.win.Values(), x)
	d.win.Add(x)
	return r
}

package analytics

import (
	"math"
	"math/rand"
)

// Synthetic описывает синтетический ряд, похожий на загрузку CPU устройства:
// базовый уровень + суточная (синусоидальная) составляющая + шум,
// в который с заданной вероятностью вставляются выбросы.
type Synthetic struct {
	Base        float64 // базовый уровень, например 40 (% CPU)
	Amplitude   float64 // амплитуда медленной волны
	Period      int     // период волны в событиях
	Noise       float64 // стандартное отклонение гауссова шума
	AnomalyRate float64 // доля выбросов
	AnomalyMin  float64 // минимальная величина выброса в сигмах шума
	AnomalyMax  float64 // максимальная величина выброса в сигмах шума
	Shift       int     // если > 0, на этом шаге уровень ступенькой растёт на ShiftSize
	ShiftSize   float64
}

// Point — одно значение ряда и метка «это вставленная аномалия».
type Point struct {
	Value   float64
	Anomaly bool
}

func (s Synthetic) Generate(n int, rng *rand.Rand) []Point {
	out := make([]Point, n)
	for i := range out {
		v := s.Base + rng.NormFloat64()*s.Noise
		if s.Period > 0 {
			v += s.Amplitude * math.Sin(2*math.Pi*float64(i)/float64(s.Period))
		}
		if s.Shift > 0 && i >= s.Shift {
			v += s.ShiftSize
		}
		// первые 50 точек оставляем чистыми, чтобы окно успело заполниться
		if i > 50 && rng.Float64() < s.AnomalyRate {
			k := s.AnomalyMin + rng.Float64()*(s.AnomalyMax-s.AnomalyMin)
			if rng.Intn(2) == 0 {
				k = -k
			}
			v += k * s.Noise
			out[i].Anomaly = true
		}
		out[i].Value = v
	}
	return out
}

// Report — качество прогноза и детекции на размеченном ряде.
type Report struct {
	Points         int
	ForecastAcc    float64 // 1 − MAPE прогноза на обычных точках
	TP, FP, TN, FN int
}

func (r Report) Precision() float64 { return ratio(r.TP, r.TP+r.FP) }
func (r Report) Recall() float64    { return ratio(r.TP, r.TP+r.FN) }
func (r Report) FPR() float64       { return ratio(r.FP, r.FP+r.TN) }
func (r Report) Accuracy() float64  { return ratio(r.TP+r.TN, r.TP+r.FP+r.TN+r.FN) }

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

// Score прогоняет ряд через детектор и сравнивает результат с разметкой.
// Точки, пока окно не набрало MinSamples значений, не учитываются.
func Score(cfg Config, points []Point) Report {
	d := NewDetector(cfg)
	var rep Report
	var apeSum float64
	var apeN int
	for _, p := range points {
		res := d.Observe(p.Value)
		if res.Samples < cfg.MinSamples {
			continue
		}
		rep.Points++
		switch {
		case p.Anomaly && res.Anomaly:
			rep.TP++
		case p.Anomaly && !res.Anomaly:
			rep.FN++
		case !p.Anomaly && res.Anomaly:
			rep.FP++
		default:
			rep.TN++
		}
		if !p.Anomaly && p.Value != 0 {
			apeSum += math.Abs(p.Value-res.Forecast) / math.Abs(p.Value)
			apeN++
		}
	}
	if apeN > 0 {
		rep.ForecastAcc = 1 - apeSum/float64(apeN)
	}
	return rep
}

// Scenario — именованный набор параметров для проверки качества.
type Scenario struct {
	Name        string
	Description string
	Synthetic
}

// Scenarios — сценарии, на которых проверяется аналитика (тесты и cmd/evaluate).
func Scenarios() []Scenario {
	return []Scenario{
		{"stable", "CPU ~40 %, шум σ=3, 2 % выбросов 4–8σ",
			Synthetic{Base: 40, Noise: 3, AnomalyRate: 0.02, AnomalyMin: 4, AnomalyMax: 8}},
		{"daily-wave", "то же + медленная волна ±15 % с периодом 1000 событий",
			Synthetic{Base: 40, Amplitude: 15, Period: 1000, Noise: 3, AnomalyRate: 0.02, AnomalyMin: 4, AnomalyMax: 8}},
		{"level-shift", "на середине ряда уровень скачком растёт на 20 п.п.",
			Synthetic{Base: 40, Noise: 3, AnomalyRate: 0.02, AnomalyMin: 4, AnomalyMax: 8, Shift: 10000, ShiftSize: 20}},
		{"rps-bursty", "RPS ~500, шум σ=50, волна ±200 с периодом 600, 1 % выбросов",
			Synthetic{Base: 500, Amplitude: 200, Period: 600, Noise: 50, AnomalyRate: 0.01, AnomalyMin: 4, AnomalyMax: 8}},
		{"weak-anomalies", "выбросы всего 2–3σ — на грани порога",
			Synthetic{Base: 40, Noise: 3, AnomalyRate: 0.02, AnomalyMin: 2, AnomalyMax: 3}},
	}
}

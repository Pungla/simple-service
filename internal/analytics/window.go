// Package analytics — статистическая аналитика потока метрик на чистом Go:
// скользящее среднее (rolling average) для сглаживания и прогноза
// и z-score для поиска аномалий.
package analytics

import "math"

// Stats — характеристики окна значений.
type Stats struct {
	N    int
	Mean float64
	Std  float64 // выборочное стандартное отклонение
}

// Compute считает среднее и стандартное отклонение по срезу значений.
// Используется двухпроходная формула: она устойчивее к ошибкам округления,
// чем вариант через сумму квадратов, а окно у нас всего 50 элементов.
func Compute(values []float64) Stats {
	n := len(values)
	if n == 0 {
		return Stats{}
	}
	var sum float64
	for _, v := range values {
		sum += v
	}
	mean := sum / float64(n)
	if n == 1 {
		return Stats{N: 1, Mean: mean}
	}
	var sq float64
	for _, v := range values {
		d := v - mean
		sq += d * d
	}
	return Stats{N: n, Mean: mean, Std: math.Sqrt(sq / float64(n-1))}
}

// ZScore — на сколько стандартных отклонений x отличается от среднего.
// При нулевом разбросе возвращает 0: отклонение считать не от чего.
func (s Stats) ZScore(x float64) float64 {
	if s.Std == 0 {
		return 0
	}
	return (x - s.Mean) / s.Std
}

// Window — кольцевой буфер фиксированного размера для одной метрики.
// Нужен там, где история хранится в памяти процесса (локальный режим, тесты).
// В Kubernetes окно лежит в Redis, а в Go приходит уже срезом значений.
type Window struct {
	buf  []float64
	next int
	full bool
}

func NewWindow(size int) *Window {
	return &Window{buf: make([]float64, size)}
}

func (w *Window) Add(v float64) {
	w.buf[w.next] = v
	w.next = (w.next + 1) % len(w.buf)
	if w.next == 0 {
		w.full = true
	}
}

func (w *Window) Len() int {
	if w.full {
		return len(w.buf)
	}
	return w.next
}

// Values возвращает значения от старых к новым.
func (w *Window) Values() []float64 {
	if !w.full {
		return append([]float64(nil), w.buf[:w.next]...)
	}
	out := make([]float64, 0, len(w.buf))
	out = append(out, w.buf[w.next:]...)
	return append(out, w.buf[:w.next]...)
}

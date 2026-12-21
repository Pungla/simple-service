package analytics

import (
	"math"
	"math/rand"
	"testing"
)

func TestCompute(t *testing.T) {
	st := Compute([]float64{2, 4, 4, 4, 5, 5, 7, 9})
	if st.Mean != 5 {
		t.Fatalf("mean = %v, want 5", st.Mean)
	}
	// выборочное σ для этого набора = sqrt(32/7)
	if math.Abs(st.Std-math.Sqrt(32.0/7)) > 1e-12 {
		t.Fatalf("std = %v", st.Std)
	}
	if z := st.ZScore(5); z != 0 {
		t.Fatalf("zscore of mean = %v", z)
	}
}

func TestWindowKeepsLastValues(t *testing.T) {
	w := NewWindow(3)
	for _, v := range []float64{1, 2, 3, 4, 5} {
		w.Add(v)
	}
	got := w.Values()
	want := []float64{3, 4, 5}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("values = %v, want %v", got, want)
		}
	}
}

func TestEvaluateSmoothedMatchesWindowMean(t *testing.T) {
	cfg := Config{WindowSize: 4, Threshold: 2, MinSamples: 2}
	hist := []float64{10, 20, 30, 40}
	r := Evaluate(cfg, hist, 50)
	// после добавления 50 в окне останутся 20, 30, 40, 50
	if r.Smoothed != 35 {
		t.Fatalf("smoothed = %v, want 35", r.Smoothed)
	}
	if r.Forecast != 25 {
		t.Fatalf("forecast = %v, want 25", r.Forecast)
	}
}

func TestSpikeIsAnomaly(t *testing.T) {
	d := NewDetector(DefaultConfig())
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 50; i++ {
		d.Observe(50 + rng.NormFloat64())
	}
	if r := d.Observe(60); !r.Anomaly {
		t.Fatalf("spike of ~10σ not detected, z=%.2f", r.ZScore)
	}
	if r := d.Observe(50.3); r.Anomaly {
		t.Fatalf("normal value flagged, z=%.2f", r.ZScore)
	}
}

// Требования задания: точность прогноза > 70 %, ложные срабатывания < 10 %.
func TestSyntheticQuality(t *testing.T) {
	for _, s := range Scenarios() {
		name := s.Name
		rep := Score(DefaultConfig(), s.Generate(20000, rand.New(rand.NewSource(42))))
		t.Logf("%-14s acc=%.3f precision=%.3f recall=%.3f fpr=%.3f",
			name, rep.ForecastAcc, rep.Precision(), rep.Recall(), rep.FPR())
		if rep.ForecastAcc < 0.7 {
			t.Errorf("%s: forecast accuracy %.3f < 0.7", name, rep.ForecastAcc)
		}
		if rep.FPR() >= 0.1 {
			t.Errorf("%s: false positive rate %.3f >= 0.1", name, rep.FPR())
		}
	}
}

func BenchmarkEvaluate(b *testing.B) {
	hist := make([]float64, 50)
	for i := range hist {
		hist[i] = float64(i % 7)
	}
	cfg := DefaultConfig()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		Evaluate(cfg, hist, 3.5)
	}
}

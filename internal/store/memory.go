package store

import (
	"context"
	"sync"
)

// MemoryStore — то же самое в памяти процесса. Подходит для локального
// запуска без Redis и для тестов, но не для нескольких реплик.
type MemoryStore struct {
	mu        sync.Mutex
	window    int
	windows   map[string][]Sample
	analyses  map[string][]byte
	anomalies []AnomalyRecord
}

func NewMemoryStore(window int) *MemoryStore {
	return &MemoryStore{
		window:   window,
		windows:  make(map[string][]Sample),
		analyses: make(map[string][]byte),
	}
}

func (m *MemoryStore) Push(_ context.Context, deviceID string, s Sample) ([]Sample, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.windows[deviceID]
	prev := append([]Sample(nil), old...)
	w := append(old, s)
	if len(w) > m.window {
		w = w[len(w)-m.window:]
	}
	m.windows[deviceID] = w
	return prev, nil
}

func (m *MemoryStore) Window(_ context.Context, deviceID string) ([]Sample, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.windows[deviceID]
	if !ok {
		return nil, ErrNotFound
	}
	return append([]Sample(nil), w...), nil
}

func (m *MemoryStore) SaveAnalysis(_ context.Context, deviceID string, analysis []byte, anomalies []AnomalyRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.analyses[deviceID] = analysis
	for _, a := range anomalies {
		m.anomalies = append([]AnomalyRecord{a}, m.anomalies...)
	}
	if len(m.anomalies) > anomaliesMax {
		m.anomalies = m.anomalies[:anomaliesMax]
	}
	return nil
}

func (m *MemoryStore) LoadAnalysis(_ context.Context, deviceID string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.analyses[deviceID]
	if !ok {
		return nil, ErrNotFound
	}
	return b, nil
}

func (m *MemoryStore) RecentAnomalies(_ context.Context, n int) ([]AnomalyRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n > len(m.anomalies) {
		n = len(m.anomalies)
	}
	return append([]AnomalyRecord(nil), m.anomalies[:n]...), nil
}

func (m *MemoryStore) DeviceCount(_ context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return int64(len(m.windows)), nil
}

func (m *MemoryStore) Ping(context.Context) error { return nil }

// Package store хранит скользящие окна и результаты анализа.
// В Kubernetes используется Redis: поды сервиса не хранят состояние,
// поэтому HPA может свободно добавлять и убирать реплики, а события одного
// устройства, попавшие на разные поды, всё равно попадают в одно окно.
package store

import (
	"context"
	"errors"
	"time"
)

var ErrNotFound = errors.New("not found")

// Sample — одно измерение устройства.
type Sample struct {
	CPU float64
	RPS float64
}

// AnomalyRecord — запись в журнале последних аномалий.
type AnomalyRecord struct {
	DeviceID  string    `json:"device_id"`
	Timestamp time.Time `json:"timestamp"`
	Metric    string    `json:"metric"`
	Value     float64   `json:"value"`
	ZScore    float64   `json:"zscore"`
}

type Store interface {
	// Push атомарно добавляет измерение в окно устройства и возвращает
	// окно в том виде, каким оно было до добавления (от старых к новым).
	Push(ctx context.Context, deviceID string, s Sample) ([]Sample, error)
	// Window возвращает текущее окно устройства.
	Window(ctx context.Context, deviceID string) ([]Sample, error)
	// SaveAnalysis сохраняет готовый результат анализа (JSON) и аномалии.
	SaveAnalysis(ctx context.Context, deviceID string, analysis []byte, anomalies []AnomalyRecord) error
	// LoadAnalysis возвращает сохранённый результат или ErrNotFound.
	LoadAnalysis(ctx context.Context, deviceID string) ([]byte, error)
	RecentAnomalies(ctx context.Context, n int) ([]AnomalyRecord, error)
	DeviceCount(ctx context.Context) (int64, error)
	Ping(ctx context.Context) error
}

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// pushScript выполняется в Redis атомарно: читает окно, дописывает новое
// значение, обрезает окно до нужной длины и продлевает TTL. Без скрипта два
// пода могли бы одновременно прочитать одно и то же окно.
var pushScript = redis.NewScript(`
local old = redis.call('LRANGE', KEYS[1], 0, -1)
redis.call('RPUSH', KEYS[1], ARGV[1])
redis.call('LTRIM', KEYS[1], -tonumber(ARGV[2]), -1)
redis.call('EXPIRE', KEYS[1], ARGV[3])
redis.call('SADD', KEYS[2], ARGV[4])
return old
`)

const (
	devicesKey   = "devices"
	anomaliesKey = "anomalies"
	anomaliesMax = 200
)

type RedisStore struct {
	rdb    *redis.Client
	window int
	ttl    time.Duration
}

func NewRedisStore(addr, password string, window int, ttl time.Duration, poolSize int) *RedisStore {
	rdb := redis.NewClient(&redis.Options{
		Addr:         addr,
		Password:     password,
		PoolSize:     poolSize,
		DialTimeout:  2 * time.Second,
		ReadTimeout:  500 * time.Millisecond,
		WriteTimeout: 500 * time.Millisecond,
	})
	return &RedisStore{rdb: rdb, window: window, ttl: ttl}
}

func windowKey(id string) string   { return "win:" + id }
func analysisKey(id string) string { return "an:" + id }

func (s *RedisStore) Push(ctx context.Context, deviceID string, smp Sample) ([]Sample, error) {
	val := strconv.FormatFloat(smp.CPU, 'f', -1, 64) + "," + strconv.FormatFloat(smp.RPS, 'f', -1, 64)
	res, err := pushScript.Run(ctx, s.rdb,
		[]string{windowKey(deviceID), devicesKey},
		val, s.window, int(s.ttl.Seconds()), deviceID).StringSlice()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	return parseSamples(res)
}

func (s *RedisStore) Window(ctx context.Context, deviceID string) ([]Sample, error) {
	res, err := s.rdb.LRange(ctx, windowKey(deviceID), 0, -1).Result()
	if err != nil {
		return nil, err
	}
	if len(res) == 0 {
		return nil, ErrNotFound
	}
	return parseSamples(res)
}

func (s *RedisStore) SaveAnalysis(ctx context.Context, deviceID string, analysis []byte, anomalies []AnomalyRecord) error {
	pipe := s.rdb.Pipeline()
	pipe.Set(ctx, analysisKey(deviceID), analysis, s.ttl)
	if len(anomalies) > 0 {
		vals := make([]any, 0, len(anomalies))
		for _, a := range anomalies {
			b, err := json.Marshal(a)
			if err != nil {
				return err
			}
			vals = append(vals, b)
		}
		pipe.LPush(ctx, anomaliesKey, vals...)
		pipe.LTrim(ctx, anomaliesKey, 0, anomaliesMax-1)
	}
	_, err := pipe.Exec(ctx)
	return err
}

func (s *RedisStore) LoadAnalysis(ctx context.Context, deviceID string) ([]byte, error) {
	b, err := s.rdb.Get(ctx, analysisKey(deviceID)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, ErrNotFound
	}
	return b, err
}

func (s *RedisStore) RecentAnomalies(ctx context.Context, n int) ([]AnomalyRecord, error) {
	res, err := s.rdb.LRange(ctx, anomaliesKey, 0, int64(n-1)).Result()
	if err != nil {
		return nil, err
	}
	out := make([]AnomalyRecord, 0, len(res))
	for _, r := range res {
		var a AnomalyRecord
		if err := json.Unmarshal([]byte(r), &a); err == nil {
			out = append(out, a)
		}
	}
	return out, nil
}

func (s *RedisStore) DeviceCount(ctx context.Context) (int64, error) {
	return s.rdb.SCard(ctx, devicesKey).Result()
}

func (s *RedisStore) Ping(ctx context.Context) error {
	return s.rdb.Ping(ctx).Err()
}

func (s *RedisStore) Close() error { return s.rdb.Close() }

func parseSamples(vals []string) ([]Sample, error) {
	out := make([]Sample, 0, len(vals))
	for _, v := range vals {
		cpuStr, rpsStr, ok := strings.Cut(v, ",")
		if !ok {
			return nil, fmt.Errorf("bad sample %q", v)
		}
		cpu, err1 := strconv.ParseFloat(cpuStr, 64)
		rps, err2 := strconv.ParseFloat(rpsStr, 64)
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("bad sample %q", v)
		}
		out = append(out, Sample{CPU: cpu, RPS: rps})
	}
	return out, nil
}

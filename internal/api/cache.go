package api

import (
	"sync"
	"time"
)

// ttlCache — локальный кеш готовых JSON-ответов /analyze с коротким TTL.
// Повторный запрос того же устройства в течение TTL обслуживается из памяти
// пода без обращения к Redis.
type ttlCache struct {
	ttl time.Duration
	mu  sync.RWMutex
	m   map[string]cacheEntry
}

type cacheEntry struct {
	body    []byte
	expires time.Time
}

func newTTLCache(ttl time.Duration) *ttlCache {
	c := &ttlCache{ttl: ttl, m: make(map[string]cacheEntry)}
	go c.cleanup()
	return c
}

func (c *ttlCache) get(key string) ([]byte, bool) {
	c.mu.RLock()
	e, ok := c.m[key]
	c.mu.RUnlock()
	if !ok || time.Now().After(e.expires) {
		return nil, false
	}
	return e.body, true
}

func (c *ttlCache) set(key string, body []byte) {
	c.mu.Lock()
	c.m[key] = cacheEntry{body: body, expires: time.Now().Add(c.ttl)}
	c.mu.Unlock()
}

// cleanup раз в несколько TTL удаляет просроченные записи,
// чтобы кеш не рос бесконечно при большом числе устройств.
func (c *ttlCache) cleanup() {
	t := time.NewTicker(5*c.ttl + time.Second)
	defer t.Stop()
	for range t.C {
		now := time.Now()
		c.mu.Lock()
		for k, e := range c.m {
			if now.After(e.expires) {
				delete(c.m, k)
			}
		}
		c.mu.Unlock()
	}
}

package main

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Cache keeps recent candle sets so the API does not hit Binance on every call.
type Cache interface {
	Get(ctx context.Context, key string) ([]Candle, bool)
	Set(ctx context.Context, key string, candles []Candle)
}

type MemoryCache struct {
	mu      sync.RWMutex
	ttl     time.Duration
	entries map[string]memoryEntry
}

type memoryEntry struct {
	candles []Candle
	expires time.Time
}

func NewMemoryCache(ttl time.Duration) *MemoryCache {
	return &MemoryCache{ttl: ttl, entries: map[string]memoryEntry{}}
}

func (m *MemoryCache) Get(_ context.Context, key string) ([]Candle, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry, ok := m.entries[key]
	if !ok || time.Now().After(entry.expires) {
		return nil, false
	}
	return entry.candles, true
}

func (m *MemoryCache) Set(_ context.Context, key string, candles []Candle) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[key] = memoryEntry{candles: candles, expires: time.Now().Add(m.ttl)}
}

type RedisCache struct {
	client *redis.Client
	ttl    time.Duration
}

func NewRedisCache(client *redis.Client, ttl time.Duration) *RedisCache {
	return &RedisCache{client: client, ttl: ttl}
}

func (c *RedisCache) Get(ctx context.Context, key string) ([]Candle, bool) {
	raw, err := c.client.Get(ctx, "candles:"+key).Bytes()
	if err != nil {
		return nil, false
	}
	var candles []Candle
	if err := json.Unmarshal(raw, &candles); err != nil {
		return nil, false
	}
	return candles, true
}

func (c *RedisCache) Set(ctx context.Context, key string, candles []Candle) {
	raw, err := json.Marshal(candles)
	if err != nil {
		return
	}
	_ = c.client.Set(ctx, "candles:"+key, raw, c.ttl).Err()
}

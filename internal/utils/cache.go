package utils

// This is a minimal, self-contained replacement for the original yaklang cache
// helpers. The ported Java tooling only needs a simple TTL cache with Get/Set, so
// this avoids any third-party cache dependency. Expiry is evaluated lazily on Get.

import (
	"sync"
	"time"
)

type cacheEntry[T any] struct {
	value    T
	expireAt time.Time // zero means "never expires"
}

const defaultMaxCacheEntries = 4096

// CacheWithKey is a concurrency-safe key/value cache with optional per-instance TTL
// and a bounded entry cap so long-running processes cannot grow unboundedly.
type CacheWithKey[U comparable, T any] struct {
	mu         sync.RWMutex
	ttl        time.Duration
	maxEntries int
	m          map[U]cacheEntry[T]
}

// Cache is a CacheWithKey keyed by string.
type Cache[T any] struct {
	*CacheWithKey[string, T]
}

// NewTTLCacheWithKey creates a cache whose entries expire after the given TTL.
// If no TTL is supplied (or it is <= 0), entries never expire.
func NewTTLCacheWithKey[U comparable, T any](ttls ...time.Duration) *CacheWithKey[U, T] {
	var ttl time.Duration
	if len(ttls) > 0 {
		ttl = ttls[0]
	}
	return &CacheWithKey[U, T]{
		ttl:        ttl,
		maxEntries: defaultMaxCacheEntries,
		m:          make(map[U]cacheEntry[T]),
	}
}

// NewTTLCache creates a string-keyed TTL cache.
func NewTTLCache[T any](ttls ...time.Duration) *Cache[T] {
	return &Cache[T]{CacheWithKey: NewTTLCacheWithKey[string, T](ttls...)}
}

// Set stores value under key, applying the cache TTL (if any).
func (c *CacheWithKey[U, T]) Set(key U, value T) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if c.maxEntries > 0 && len(c.m) >= c.maxEntries {
		if _, exists := c.m[key]; !exists {
			// Sweep expired entries first; if still at cap, evict a batch so Set stays O(1) amortized.
			if c.ttl > 0 {
				for k, v := range c.m {
					if !v.expireAt.IsZero() && now.After(v.expireAt) {
						delete(c.m, k)
					}
				}
			}
			if len(c.m) >= c.maxEntries {
				target := c.maxEntries / 4
				if target < 1 {
					target = 1
				}
				evicted := 0
				for k := range c.m {
					delete(c.m, k)
					evicted++
					if evicted >= target {
						break
					}
				}
			}
		}
	}
	entry := cacheEntry[T]{value: value}
	if c.ttl > 0 {
		entry.expireAt = now.Add(c.ttl)
	}
	c.m[key] = entry
}

// Get returns the value stored under key and whether it was present and unexpired.
func (c *CacheWithKey[U, T]) Get(key U) (T, bool) {
	c.mu.RLock()
	entry, ok := c.m[key]
	c.mu.RUnlock()
	if !ok {
		var zero T
		return zero, false
	}
	if !entry.expireAt.IsZero() && time.Now().After(entry.expireAt) {
		c.mu.Lock()
		if cur, still := c.m[key]; still && cur.expireAt == entry.expireAt {
			delete(c.m, key)
		}
		c.mu.Unlock()
		var zero T
		return zero, false
	}
	return entry.value, true
}

// GetOrLoad returns the cached value for key, or loads, stores and returns it.
func (c *CacheWithKey[U, T]) GetOrLoad(key U, loader func() (T, error)) (T, error) {
	if v, ok := c.Get(key); ok {
		return v, nil
	}
	v, err := loader()
	if err != nil {
		var zero T
		return zero, err
	}
	c.Set(key, v)
	return v, nil
}

// Delete removes key from the cache.
func (c *CacheWithKey[U, T]) Delete(key U) {
	c.mu.Lock()
	delete(c.m, key)
	c.mu.Unlock()
}

// Close clears the cache.
func (c *CacheWithKey[U, T]) Close() {
	c.mu.Lock()
	c.m = make(map[U]cacheEntry[T])
	c.mu.Unlock()
}

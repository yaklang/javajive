package utils

import (
	"testing"
	"time"
)

func TestCacheWithKeyBoundedCapacity(t *testing.T) {
	c := NewTTLCacheWithKey[int, int](time.Minute)
	for i := 0; i < defaultMaxCacheEntries*3; i++ {
		c.Set(i, i)
	}
	c.mu.RLock()
	size := len(c.m)
	c.mu.RUnlock()
	if size > defaultMaxCacheEntries {
		t.Fatalf("cache size %d exceeded cap %d", size, defaultMaxCacheEntries)
	}
}

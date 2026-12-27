package ratelimit

import (
	"context"
	"sync"
	"time"
)

// MemoryLimiter keeps counters in process memory. It is meant for tests; it does
// not share counts between replicas.
type MemoryLimiter struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string]*entry
}

type entry struct {
	count     int
	expiresAt time.Time
}

func NewMemoryLimiter() *MemoryLimiter {
	return &MemoryLimiter{now: time.Now, entries: map[string]*entry{}}
}

func (l *MemoryLimiter) current(key string) *entry {
	e, ok := l.entries[key]
	if !ok || !l.now().Before(e.expiresAt) {
		delete(l.entries, key)
		return nil
	}
	return e
}

func (l *MemoryLimiter) Blocked(_ context.Context, key string, limit int) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.current(key)
	return e != nil && e.count >= limit, nil
}

func (l *MemoryLimiter) Hit(_ context.Context, key string, window time.Duration) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.current(key); e != nil {
		e.count++
		return nil
	}
	l.entries[key] = &entry{count: 1, expiresAt: l.now().Add(window)}
	return nil
}

func (l *MemoryLimiter) Reset(_ context.Context, key string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
	return nil
}

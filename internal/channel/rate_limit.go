package channel

import (
	"sync"
	"time"
)

type tokenBucket struct {
	tokens   float64
	lastTick time.Time
}

type ipRateLimiter struct {
	mu          sync.Mutex
	ratePerSec  float64
	burst       float64
	buckets     map[string]*tokenBucket
	lastPruneAt time.Time
}

func newIPRateLimiter(burst int, refillInterval time.Duration) *ipRateLimiter {
	b := float64(max(burst, 1))
	rps := 1.0
	if refillInterval > 0 {
		rps = 1.0 / refillInterval.Seconds()
	}
	return &ipRateLimiter{
		ratePerSec: rps,
		burst:      b,
		buckets:    make(map[string]*tokenBucket),
	}
}

func (l *ipRateLimiter) Allow(key string, now time.Time) bool {
	if l == nil {
		return true
	}
	if key == "" {
		key = "unknown"
	}
	if now.IsZero() {
		now = time.Now()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets == nil {
		l.buckets = make(map[string]*tokenBucket)
	}
	if l.lastPruneAt.IsZero() || now.Sub(l.lastPruneAt) >= 5*time.Minute {
		l.lastPruneAt = now
		staleCutoff := now.Add(-15 * time.Minute)
		for k, b := range l.buckets {
			if b.lastTick.Before(staleCutoff) {
				delete(l.buckets, k)
			}
		}
	}
	b, ok := l.buckets[key]
	if !ok {
		l.buckets[key] = &tokenBucket{tokens: l.burst - 1, lastTick: now}
		return true
	}
	elapsed := now.Sub(b.lastTick).Seconds()
	if elapsed > 0 {
		b.tokens = min(l.burst, b.tokens+elapsed*l.ratePerSec)
		b.lastTick = now
	}
	if b.tokens < 1.0 {
		return false
	}
	b.tokens -= 1.0
	return true
}

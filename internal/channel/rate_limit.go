package channel

import (
	"sync"
	"time"
)

const ipRateLimiterShards = 64

type tokenBucket struct {
	tokens   float64
	lastTick time.Time
}

type ipRateLimiterShard struct {
	mu          sync.Mutex
	buckets     map[string]*tokenBucket
	lastPruneAt time.Time
	_           [64]byte // pad to avoid false sharing across CPU cache lines
}

type ipRateLimiter struct {
	ratePerSec float64
	burst      float64
	shards     [ipRateLimiterShards]ipRateLimiterShard
}

func newIPRateLimiter(burst int, refillInterval time.Duration) *ipRateLimiter {
	b := float64(max(burst, 1))
	rps := 1.0
	if refillInterval > 0 {
		rps = 1.0 / refillInterval.Seconds()
	}
	l := &ipRateLimiter{
		ratePerSec: rps,
		burst:      b,
	}
	for i := range l.shards {
		l.shards[i].buckets = make(map[string]*tokenBucket)
	}
	return l
}

func fnv1a32(s string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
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
	sh := &l.shards[fnv1a32(key)&(ipRateLimiterShards-1)]
	sh.mu.Lock()
	if sh.buckets == nil {
		sh.buckets = make(map[string]*tokenBucket)
	}
	if sh.lastPruneAt.IsZero() || now.Sub(sh.lastPruneAt) >= 5*time.Minute {
		sh.lastPruneAt = now
		staleCutoff := now.Add(-15 * time.Minute)
		for k, b := range sh.buckets {
			if b.lastTick.Before(staleCutoff) {
				delete(sh.buckets, k)
			}
		}
	}
	b, ok := sh.buckets[key]
	if !ok {
		sh.buckets[key] = &tokenBucket{tokens: l.burst - 1, lastTick: now}
		sh.mu.Unlock()
		return true
	}
	elapsed := now.Sub(b.lastTick).Seconds()
	if elapsed > 0 {
		b.tokens = min(l.burst, b.tokens+elapsed*l.ratePerSec)
		b.lastTick = now
	}
	if b.tokens < 1.0 {
		sh.mu.Unlock()
		return false
	}
	b.tokens -= 1.0
	sh.mu.Unlock()
	return true
}

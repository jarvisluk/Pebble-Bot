package cluster

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultStatusFreshTTL is how long a slow cluster-status sub-snapshot
	// (local workspace git probes, harness/bin probes, SQLite push/conflict reads)
	// is considered fresh before a non-blocking background SWR refresh runs.
	DefaultStatusFreshTTL = 3 * time.Second
)

// RenderedStatusCache holds an immutable, pre-assembled cluster status snapshot
// along with a bounded cache of pre-marshaled JSON payloads keyed by client
// device identity so steady-state GET /api/cluster/status requests serve in
// microseconds with zero I/O and zero JSON marshaling.
type RenderedStatusCache struct {
	StateHash     uint64
	SlowUpdatedAt time.Time
	SlowStoreGen  uint64
	SlowTopoHash  uint64
	BasePayload   any

	mu              sync.RWMutex
	encodedByClient map[string][]byte
}

// NewRenderedStatusCache creates a new immutable rendered snapshot container.
func NewRenderedStatusCache(stateHash uint64, slowUpdatedAt time.Time, slowStoreGen, slowTopoHash uint64, basePayload any) *RenderedStatusCache {
	return &RenderedStatusCache{
		StateHash:       stateHash,
		SlowUpdatedAt:   slowUpdatedAt,
		SlowStoreGen:    slowStoreGen,
		SlowTopoHash:    slowTopoHash,
		BasePayload:     basePayload,
		encodedByClient: make(map[string][]byte, 4),
	}
}

// GetEncoded returns pre-marshaled JSON bytes for clientKey if present.
func (r *RenderedStatusCache) GetEncoded(clientKey string) ([]byte, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	raw, ok := r.encodedByClient[clientKey]
	r.mu.RUnlock()
	return raw, ok
}

// PutEncoded stores pre-marshaled JSON bytes for clientKey up to maxEntries.
func (r *RenderedStatusCache) PutEncoded(clientKey string, raw []byte, maxEntries int) {
	if r == nil || len(raw) == 0 || maxEntries <= 0 {
		return
	}
	r.mu.Lock()
	if r.encodedByClient == nil {
		r.encodedByClient = make(map[string][]byte, 4)
	}
	if _, exists := r.encodedByClient[clientKey]; exists || len(r.encodedByClient) < maxEntries {
		r.encodedByClient[clientKey] = raw
	}
	r.mu.Unlock()
}

// EncodedCount returns the number of cached client variants (used in tests).
func (r *RenderedStatusCache) EncodedCount() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	n := len(r.encodedByClient)
	r.mu.RUnlock()
	return n
}

// StatusCache coordinates lock-free rendered JSON caching, singleflight cold-start
// and invalidation refreshes, and stale-while-revalidate background refreshes for
// GET /api/cluster/status. Its zero value is ready to use.
type StatusCache struct {
	version  atomic.Uint64
	storeGen atomic.Uint64
	rendered atomic.Pointer[RenderedStatusCache]

	mu              sync.Mutex
	freshTTL        time.Duration
	slowVal         any
	slowUpdatedAt   time.Time
	slowStoreGen    uint64
	slowTopoHash    uint64
	fullRefreshing  bool
	fullDone        chan struct{}
	storeRefreshing bool
	storeDone       chan struct{}
}

// Version returns the monotonic status generation counter.
func (c *StatusCache) Version() uint64 {
	return c.version.Load()
}

// StoreVersion returns the monotonic store/membership invalidation counter.
func (c *StatusCache) StoreVersion() uint64 {
	return c.storeGen.Load()
}

// BumpVersion invalidates the pre-rendered JSON cache without forcing a
// synchronous SQLite/store re-read.
func (c *StatusCache) BumpVersion() {
	c.version.Add(1)
	c.rendered.Store(nil)
}

// InvalidateStore invalidates both the pre-rendered JSON cache and the cached
// store/mesh sub-snapshot so the next request reflects membership, leave, or
// conflict-resolution writes immediately.
func (c *StatusCache) InvalidateStore() {
	c.version.Add(1)
	c.storeGen.Add(1)
	c.rendered.Store(nil)
}

// SetFreshTTL overrides the stale-while-revalidate fresh window (for tests).
func (c *StatusCache) SetFreshTTL(d time.Duration) {
	c.mu.Lock()
	c.freshTTL = d
	c.mu.Unlock()
}

// FreshTTL returns the active stale-while-revalidate fresh window.
func (c *StatusCache) FreshTTL() time.Duration {
	c.mu.Lock()
	d := c.freshTTL
	c.mu.Unlock()
	if d <= 0 {
		return DefaultStatusFreshTTL
	}
	return d
}

// LoadRendered returns the current lock-free rendered status cache, or nil.
func (c *StatusCache) LoadRendered() *RenderedStatusCache {
	return c.rendered.Load()
}

// StoreRendered atomically publishes a newly rendered status cache.
func (c *StatusCache) StoreRendered(r *RenderedStatusCache) {
	c.rendered.Store(r)
}

// TriggerAsyncFullRefresh starts at most one background full refresh if none is
// already running and baseCtx is not cancelled.
func (c *StatusCache) TriggerAsyncFullRefresh(baseCtx context.Context, topoHash uint64, fullFn func(prev any) any) {
	if baseCtx != nil && baseCtx.Err() != nil {
		return
	}
	c.mu.Lock()
	if c.fullRefreshing {
		c.mu.Unlock()
		return
	}
	prev := c.slowVal
	startStoreGen := c.storeGen.Load()
	done := make(chan struct{})
	c.fullRefreshing = true
	c.fullDone = done
	c.mu.Unlock()

	go func() {
		var next any
		defer func() {
			c.mu.Lock()
			// Only commit if no newer store invalidation superseded this refresh.
			if next != nil && c.storeGen.Load() == startStoreGen {
				c.slowVal = next
				c.slowUpdatedAt = time.Now()
				c.slowStoreGen = startStoreGen
				c.slowTopoHash = topoHash
				c.rendered.Store(nil)
			}
			c.fullRefreshing = false
			c.fullDone = nil
			close(done)
			c.mu.Unlock()
		}()
		next = fullFn(prev)
	}()
}

// GetOrRefreshSlow returns the cached slow sub-snapshot using:
//   - Singleflight synchronous full refresh on cold start (no cached value yet).
//   - Singleflight synchronous lightweight store refresh when storeGen or topoHash changed,
//     plus a non-blocking background full refresh.
//   - Immediate stale-while-revalidate return when warm, kicking off at most one
//     background full refresh when older than FreshTTL.
func (c *StatusCache) GetOrRefreshSlow(
	reqCtx context.Context,
	baseCtx context.Context,
	storeGen uint64,
	topoHash uint64,
	fullFn func(prev any) any,
	storeFn func(prev any) any,
) (val any, updatedAt time.Time, gotStoreGen uint64, gotTopoHash uint64) {
	for {
		c.mu.Lock()
		freshTTL := c.freshTTL
		if freshTTL <= 0 {
			freshTTL = DefaultStatusFreshTTL
		}

		// Case 1: Cold start — no slow snapshot yet.
		if c.slowVal == nil {
			if c.fullRefreshing {
				done := c.fullDone
				c.mu.Unlock()
				select {
				case <-done:
					continue
				case <-reqCtx.Done():
					return nil, time.Time{}, storeGen, topoHash
				}
			}
			startStoreGen := c.storeGen.Load()
			done := make(chan struct{})
			c.fullRefreshing = true
			c.fullDone = done
			c.mu.Unlock()

			var next any
			func() {
				defer func() {
					c.mu.Lock()
					if next != nil {
						c.slowVal = next
						c.slowUpdatedAt = time.Now()
						c.slowStoreGen = startStoreGen
						c.slowTopoHash = topoHash
						c.rendered.Store(nil)
					}
					c.fullRefreshing = false
					c.fullDone = nil
					close(done)
					c.mu.Unlock()
				}()
				next = fullFn(nil)
			}()
			if next != nil {
				c.mu.Lock()
				val, updatedAt, gotStoreGen, gotTopoHash = c.slowVal, c.slowUpdatedAt, c.slowStoreGen, c.slowTopoHash
				c.mu.Unlock()
				return val, updatedAt, gotStoreGen, gotTopoHash
			}
			return nil, time.Time{}, storeGen, topoHash
		}

		// Case 2: Store or topology invalidated — refresh lightweight store/mesh state synchronously via singleflight.
		if c.slowStoreGen != storeGen || c.slowTopoHash != topoHash {
			if c.storeRefreshing {
				done := c.storeDone
				c.mu.Unlock()
				select {
				case <-done:
					continue
				case <-reqCtx.Done():
					c.mu.Lock()
					val, updatedAt, gotStoreGen, gotTopoHash = c.slowVal, c.slowUpdatedAt, c.slowStoreGen, c.slowTopoHash
					c.mu.Unlock()
					return val, updatedAt, gotStoreGen, gotTopoHash
				}
			}
			prev := c.slowVal
			done := make(chan struct{})
			c.storeRefreshing = true
			c.storeDone = done
			c.mu.Unlock()

			var next any
			func() {
				defer func() {
					c.mu.Lock()
					if next != nil {
						c.slowVal = next
						c.slowStoreGen = storeGen
						c.slowTopoHash = topoHash
						c.rendered.Store(nil)
					}
					c.storeRefreshing = false
					c.storeDone = nil
					close(done)
					c.mu.Unlock()
				}()
				next = storeFn(prev)
			}()

			// Also refresh slow probes asynchronously in the background.
			c.TriggerAsyncFullRefresh(baseCtx, topoHash, fullFn)

			c.mu.Lock()
			val, updatedAt, gotStoreGen, gotTopoHash = c.slowVal, c.slowUpdatedAt, c.slowStoreGen, c.slowTopoHash
			c.mu.Unlock()
			return val, updatedAt, gotStoreGen, gotTopoHash
		}

		// Case 3: Warm hit — return immediately and trigger async SWR if stale.
		val, updatedAt, gotStoreGen, gotTopoHash = c.slowVal, c.slowUpdatedAt, c.slowStoreGen, c.slowTopoHash
		needsRefresh := !c.fullRefreshing && time.Since(updatedAt) >= freshTTL
		c.mu.Unlock()

		if needsRefresh {
			c.TriggerAsyncFullRefresh(baseCtx, topoHash, fullFn)
		}
		return val, updatedAt, gotStoreGen, gotTopoHash
	}
}

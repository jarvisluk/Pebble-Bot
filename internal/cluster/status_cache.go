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

	mu          sync.Mutex
	encodedSnap atomic.Pointer[map[string][]byte]
}

// NewRenderedStatusCache creates a new immutable rendered snapshot container.
func NewRenderedStatusCache(stateHash uint64, slowUpdatedAt time.Time, slowStoreGen, slowTopoHash uint64, basePayload any) *RenderedStatusCache {
	return &RenderedStatusCache{
		StateHash:     stateHash,
		SlowUpdatedAt: slowUpdatedAt,
		SlowStoreGen:  slowStoreGen,
		SlowTopoHash:  slowTopoHash,
		BasePayload:   basePayload,
	}
}

// GetEncoded returns pre-marshaled JSON bytes for clientKey if present.
func (r *RenderedStatusCache) GetEncoded(clientKey string) ([]byte, bool) {
	if r == nil {
		return nil, false
	}
	m := r.encodedSnap.Load()
	if m == nil {
		return nil, false
	}
	raw, ok := (*m)[clientKey]
	return raw, ok
}

// PutEncoded stores pre-marshaled JSON bytes for clientKey up to maxEntries.
func (r *RenderedStatusCache) PutEncoded(clientKey string, raw []byte, maxEntries int) {
	if r == nil || len(raw) == 0 || maxEntries <= 0 {
		return
	}
	r.mu.Lock()
	var curMap map[string][]byte
	if cur := r.encodedSnap.Load(); cur != nil {
		curMap = *cur
	}
	if _, exists := curMap[clientKey]; exists || len(curMap) < maxEntries {
		next := make(map[string][]byte, len(curMap)+1)
		for k, v := range curMap {
			next[k] = v
		}
		next[clientKey] = raw
		r.encodedSnap.Store(&next)
	}
	r.mu.Unlock()
}

// EncodedCount returns the number of cached client variants (used in tests).
func (r *RenderedStatusCache) EncodedCount() int {
	if r == nil {
		return 0
	}
	if m := r.encodedSnap.Load(); m != nil {
		return len(*m)
	}
	return 0
}

type slowStatusSnap struct {
	val       any
	updatedAt time.Time
	storeGen  uint64
	topoHash  uint64
}

// StatusCache coordinates lock-free rendered JSON caching, singleflight cold-start
// and invalidation refreshes, and stale-while-revalidate background refreshes for
// GET /api/cluster/status. Its zero value is ready to use.
type StatusCache struct {
	version        atomic.Uint64
	storeGen       atomic.Uint64
	rendered       atomic.Pointer[RenderedStatusCache]
	slowSnap       atomic.Pointer[slowStatusSnap]
	freshTTLNs     atomic.Int64
	fullRefreshing atomic.Bool

	mu              sync.Mutex
	slowVal         any
	slowUpdatedAt   time.Time
	slowStoreGen    uint64
	slowTopoHash    uint64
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
	c.freshTTLNs.Store(int64(d))
}

// FreshTTL returns the active stale-while-revalidate fresh window.
func (c *StatusCache) FreshTTL() time.Duration {
	if d := time.Duration(c.freshTTLNs.Load()); d > 0 {
		return d
	}
	return DefaultStatusFreshTTL
}

// LoadRendered returns the current lock-free rendered status cache, or nil.
func (c *StatusCache) LoadRendered() *RenderedStatusCache {
	return c.rendered.Load()
}

// StoreRendered atomically publishes a newly rendered status cache.
func (c *StatusCache) StoreRendered(r *RenderedStatusCache) {
	c.rendered.Store(r)
}

// Prewarm starts a non-blocking background full refresh if the cache has not yet
// been populated for topoHash or is older than FreshTTL.
func (c *StatusCache) Prewarm(baseCtx context.Context, topoHash uint64, fullFn func(prev any) any) {
	if c == nil || fullFn == nil {
		return
	}
	if snap := c.slowSnap.Load(); snap != nil && snap.topoHash == topoHash && !snap.updatedAt.IsZero() && time.Since(snap.updatedAt) < c.FreshTTL() {
		return
	}
	c.TriggerAsyncFullRefresh(baseCtx, topoHash, fullFn)
}

// TriggerAsyncFullRefresh starts at most one background full refresh if none is
// already running and baseCtx is not cancelled.
func (c *StatusCache) TriggerAsyncFullRefresh(baseCtx context.Context, topoHash uint64, fullFn func(prev any) any) {
	if baseCtx != nil && baseCtx.Err() != nil {
		return
	}
	c.mu.Lock()
	if c.fullRefreshing.Load() {
		c.mu.Unlock()
		return
	}
	prev := c.slowVal
	startStoreGen := c.storeGen.Load()
	done := make(chan struct{})
	c.fullRefreshing.Store(true)
	c.fullDone = done
	c.mu.Unlock()

	go func() {
		var next any
		defer func() {
			c.mu.Lock()
			// Only commit if no newer store invalidation superseded this refresh.
			if next != nil && c.storeGen.Load() == startStoreGen {
				now := time.Now()
				c.slowVal = next
				c.slowUpdatedAt = now
				c.slowStoreGen = startStoreGen
				c.slowTopoHash = topoHash
				c.slowSnap.Store(&slowStatusSnap{
					val:       next,
					updatedAt: now,
					storeGen:  startStoreGen,
					topoHash:  topoHash,
				})
				c.rendered.Store(nil)
			}
			c.fullRefreshing.Store(false)
			c.fullDone = nil
			close(done)
			c.mu.Unlock()
		}()
		next = fullFn(prev)
	}()
}

// Wait blocks until any in-flight asynchronous full refresh finishes or ctx is done.
func (c *StatusCache) Wait(ctx context.Context) {
	if c == nil {
		return
	}
	c.mu.Lock()
	done := c.fullDone
	c.mu.Unlock()
	if done == nil {
		return
	}
	if ctx == nil {
		<-done
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// GetOrRefreshSlow returns the cached slow sub-snapshot using:
//   - Singleflight synchronous full refresh on cold start (no cached value yet).
//   - Singleflight synchronous lightweight store refresh when storeGen or topoHash changed,
//     plus a non-blocking background full refresh.
//   - Immediate lock-free stale-while-revalidate return when warm, kicking off at most one
//     background full refresh when older than FreshTTL.
func (c *StatusCache) GetOrRefreshSlow(
	reqCtx context.Context,
	baseCtx context.Context,
	storeGen uint64,
	topoHash uint64,
	fullFn func(prev any) any,
	storeFn func(prev any) any,
) (val any, updatedAt time.Time, gotStoreGen uint64, gotTopoHash uint64) {
	// Lock-free warm fast path.
	if snap := c.slowSnap.Load(); snap != nil && snap.storeGen == storeGen && snap.topoHash == topoHash {
		if !c.fullRefreshing.Load() && time.Since(snap.updatedAt) >= c.FreshTTL() {
			c.TriggerAsyncFullRefresh(baseCtx, topoHash, fullFn)
		}
		return snap.val, snap.updatedAt, snap.storeGen, snap.topoHash
	}
	for {
		c.mu.Lock()
		freshTTL := c.FreshTTL()

		// Case 1: Cold start — no slow snapshot yet.
		if c.slowVal == nil {
			if c.fullRefreshing.Load() {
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
			c.fullRefreshing.Store(true)
			c.fullDone = done
			c.mu.Unlock()

			var next any
			func() {
				defer func() {
					c.mu.Lock()
					if next != nil {
						now := time.Now()
						c.slowVal = next
						c.slowUpdatedAt = now
						c.slowStoreGen = startStoreGen
						c.slowTopoHash = topoHash
						c.slowSnap.Store(&slowStatusSnap{
							val:       next,
							updatedAt: now,
							storeGen:  startStoreGen,
							topoHash:  topoHash,
						})
						c.rendered.Store(nil)
					}
					c.fullRefreshing.Store(false)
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
						c.slowSnap.Store(&slowStatusSnap{
							val:       next,
							updatedAt: c.slowUpdatedAt,
							storeGen:  storeGen,
							topoHash:  topoHash,
						})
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
		needsRefresh := !c.fullRefreshing.Load() && time.Since(updatedAt) >= freshTTL
		c.mu.Unlock()

		if needsRefresh {
			c.TriggerAsyncFullRefresh(baseCtx, topoHash, fullFn)
		}
		return val, updatedAt, gotStoreGen, gotTopoHash
	}
}

// GetOrRefreshSlowWithColdFallback behaves like GetOrRefreshSlow except on cold
// start (slowVal == nil): when storeFn is non-nil it immediately populates a
// lightweight store-backed snapshot via singleflight (leaving updatedAt zero so
// it is immediately eligible for full SWR refresh), triggers a non-blocking
// background full refresh, and returns without stalling cold callers on slow
// peer/git/harness probes.
func (c *StatusCache) GetOrRefreshSlowWithColdFallback(
	reqCtx context.Context,
	baseCtx context.Context,
	storeGen uint64,
	topoHash uint64,
	fullFn func(prev any) any,
	storeFn func(prev any) any,
) (val any, updatedAt time.Time, gotStoreGen uint64, gotTopoHash uint64) {
	if storeFn == nil {
		return c.GetOrRefreshSlow(reqCtx, baseCtx, storeGen, topoHash, fullFn, nil)
	}
	// Lock-free warm fast path.
	if snap := c.slowSnap.Load(); snap != nil && snap.storeGen == storeGen && snap.topoHash == topoHash {
		if !c.fullRefreshing.Load() && (snap.updatedAt.IsZero() || time.Since(snap.updatedAt) >= c.FreshTTL()) {
			c.TriggerAsyncFullRefresh(baseCtx, topoHash, fullFn)
		}
		return snap.val, snap.updatedAt, snap.storeGen, snap.topoHash
	}
	for {
		c.mu.Lock()
		// Case 1: Cold start — populate immediately via singleflight storeFn instead of blocking on fullFn.
		if c.slowVal == nil {
			if c.storeRefreshing {
				done := c.storeDone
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
			c.storeRefreshing = true
			c.storeDone = done
			c.mu.Unlock()

			var next any
			func() {
				defer func() {
					c.mu.Lock()
					if next != nil && c.slowVal == nil {
						c.slowVal = next
						c.slowUpdatedAt = time.Time{}
						c.slowStoreGen = startStoreGen
						c.slowTopoHash = topoHash
						c.slowSnap.Store(&slowStatusSnap{
							val:       next,
							updatedAt: time.Time{},
							storeGen:  startStoreGen,
							topoHash:  topoHash,
						})
						c.rendered.Store(nil)
					}
					c.storeRefreshing = false
					c.storeDone = nil
					close(done)
					c.mu.Unlock()
				}()
				next = storeFn(nil)
			}()

			c.TriggerAsyncFullRefresh(baseCtx, topoHash, fullFn)

			c.mu.Lock()
			val, updatedAt, gotStoreGen, gotTopoHash = c.slowVal, c.slowUpdatedAt, c.slowStoreGen, c.slowTopoHash
			c.mu.Unlock()
			return val, updatedAt, gotStoreGen, gotTopoHash
		}
		c.mu.Unlock()
		return c.GetOrRefreshSlow(reqCtx, baseCtx, storeGen, topoHash, fullFn, storeFn)
	}
}

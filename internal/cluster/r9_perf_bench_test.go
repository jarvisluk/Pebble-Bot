package cluster

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestR9StatusCacheLockFreeReadAndInvalidate(t *testing.T) {
	var cache StatusCache
	cache.SetFreshTTL(50 * time.Millisecond)

	var fullCalls atomic.Int64
	fullFn := func(prev any) any {
		n := fullCalls.Add(1)
		return n
	}
	storeFn := func(prev any) any {
		return prev
	}

	ctx := context.Background()
	val, _, gotGen, gotTopo := cache.GetOrRefreshSlow(ctx, ctx, cache.StoreVersion(), 42, fullFn, storeFn)
	if val == nil || gotGen != 0 || gotTopo != 42 {
		t.Fatalf("unexpected cold start result: val=%v gen=%d topo=%d", val, gotGen, gotTopo)
	}

	// Concurrent warm readers + occasional invalidation under -race.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if id == 0 && i%50 == 0 {
					cache.BumpVersion()
				}
				v, _, _, _ := cache.GetOrRefreshSlow(ctx, ctx, cache.StoreVersion(), 42, fullFn, storeFn)
				if v == nil {
					t.Errorf("got nil snapshot")
					return
				}
			}
		}(g)
	}
	wg.Wait()

	cache.InvalidateStore()
	if cache.StoreVersion() != 1 {
		t.Fatalf("expected StoreVersion=1, got %d", cache.StoreVersion())
	}
	v2, _, gotGen2, _ := cache.GetOrRefreshSlow(ctx, ctx, cache.StoreVersion(), 42, fullFn, storeFn)
	if v2 == nil || gotGen2 != 1 {
		t.Fatalf("expected refreshed snapshot at storeGen=1, got val=%v gen=%d", v2, gotGen2)
	}
}

func BenchmarkR9StatusCache_WarmHitParallel(b *testing.B) {
	var cache StatusCache
	cache.SetFreshTTL(time.Hour)
	ctx := context.Background()
	fullFn := func(prev any) any { return "warm-snapshot" }
	storeFn := func(prev any) any { return prev }

	// Warm the cache once.
	_, _, _, _ = cache.GetOrRefreshSlow(ctx, ctx, 0, 99, fullFn, storeFn)

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			v, _, _, _ := cache.GetOrRefreshSlow(ctx, ctx, 0, 99, fullFn, storeFn)
			if v == nil {
				b.Fatal("nil snapshot")
			}
		}
	})
}

func BenchmarkR9EvaluateOwnership_FailoverGrace(b *testing.B) {
	now := time.Unix(1700000000, 0)
	peers := []PeerObservation{
		{HostID: "host-a", Priority: 1, Online: false, LastSeenAt: now.Add(-5 * time.Second)},
		{HostID: "host-c", Priority: 3, Online: true, ActiveHostID: "host-a", LastSeenAt: now},
		{HostID: "host-d", Priority: 4, Online: true, ActiveHostID: "host-a", LastSeenAt: now},
		{HostID: "host-e", Priority: 5, Online: true, ActiveHostID: "host-a", LastSeenAt: now},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dec := EvaluateOwnership("host-b", 2, peers, now, 25*time.Second)
		if dec.State != RoleStandby {
			b.Fatalf("unexpected state: %+v", dec)
		}
	}
}

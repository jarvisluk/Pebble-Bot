package memory

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func setSearchCacheLoadHookForTest(t *testing.T, fn func(ctx context.Context, s *Store) (*searchCacheSnapshot, bool, error)) {
	t.Helper()
	prev := searchCacheLoadFn
	searchCacheLoadFn = fn
	t.Cleanup(func() { searchCacheLoadFn = prev })
}

func TestSearchCacheSingleFlight_FirstCallerCancelDoesNotAbortWaiter(t *testing.T) {
	s, _, _ := newTestStore(t, Config{})
	t.Cleanup(s.Close)

	started := make(chan struct{})
	release := make(chan struct{})
	wantSnap := &searchCacheSnapshot{totalChunks: 42}
	var calls atomic.Int32

	setSearchCacheLoadHookForTest(t, func(ctx context.Context, _ *Store) (*searchCacheSnapshot, bool, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return wantSnap, false, nil
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	})

	leaderCtx, leaderCancel := context.WithCancel(context.Background())
	leaderDone := make(chan error, 1)
	go func() {
		_, err := s.getOrLoadSearchCache(leaderCtx)
		leaderDone <- err
	}()

	<-started

	type result struct {
		snap *searchCacheSnapshot
		err  error
	}
	waiterDone := make(chan result, 1)
	go func() {
		snap, err := s.getOrLoadSearchCache(context.Background())
		waiterDone <- result{snap: snap, err: err}
	}()

	// Wait until waiter has joined the in-flight rebuild.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s.searchCacheStats().misses.Load() >= 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}

	leaderCancel()
	select {
	case err := <-leaderDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("leader err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("leader did not return after cancel")
	}

	close(release)
	select {
	case res := <-waiterDone:
		if res.err != nil {
			t.Fatalf("waiter err = %v, want nil", res.err)
		}
		if res.snap != wantSnap {
			t.Fatalf("waiter snap = %p, want %p", res.snap, wantSnap)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter hung after leader cancellation")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("loader calls = %d, want 1", got)
	}
}

func TestSearchCacheSingleFlight_CloseDrainsDetachedRebuild(t *testing.T) {
	s, _, _ := newTestStore(t, Config{})

	started := make(chan struct{})
	canceled := make(chan struct{})
	var exited atomic.Bool

	setSearchCacheLoadHookForTest(t, func(ctx context.Context, _ *Store) (*searchCacheSnapshot, bool, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		time.Sleep(25 * time.Millisecond)
		exited.Store(true)
		return nil, false, ctx.Err()
	})

	callDone := make(chan error, 1)
	go func() {
		_, err := s.getOrLoadSearchCache(context.Background())
		callDone <- err
	}()

	<-started
	s.Close()

	select {
	case <-canceled:
	default:
		t.Fatal("Close() returned before detached rebuild context was canceled")
	}
	if !exited.Load() {
		t.Fatal("Close() returned before detached rebuild goroutine exited")
	}
	select {
	case err := <-callDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("caller err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("caller hung after Close()")
	}

	// Post-Close calls must return nil, nil without launching a new rebuild.
	snap, err := s.getOrLoadSearchCache(context.Background())
	if snap != nil || err != nil {
		t.Fatalf("post-Close getOrLoadSearchCache = (%v, %v), want (nil, nil)", snap, err)
	}
}

func TestSearchCacheSingleFlight_PanicDoesNotHangWaiters(t *testing.T) {
	s, _, _ := newTestStore(t, Config{})
	t.Cleanup(s.Close)

	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32

	setSearchCacheLoadHookForTest(t, func(_ context.Context, _ *Store) (*searchCacheSnapshot, bool, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			panic("boom rebuild panic")
		}
		return &searchCacheSnapshot{totalChunks: 7}, false, nil
	})

	leaderDone := make(chan error, 1)
	go func() {
		_, err := s.getOrLoadSearchCache(context.Background())
		leaderDone <- err
	}()
	<-started

	waiterDone := make(chan error, 1)
	go func() {
		_, err := s.getOrLoadSearchCache(context.Background())
		waiterDone <- err
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s.searchCacheStats().misses.Load() >= 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}

	close(release)
	for name, ch := range map[string]chan error{"leader": leaderDone, "waiter": waiterDone} {
		select {
		case err := <-ch:
			if err == nil || !strings.Contains(err.Error(), "boom rebuild panic") {
				t.Fatalf("%s err = %v, want panic error", name, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s hung after loader panic", name)
		}
	}

	// Flight slot must be cleared so subsequent rebuild succeeds.
	snap, err := s.getOrLoadSearchCache(context.Background())
	if err != nil {
		t.Fatalf("post-panic retry err = %v, want nil", err)
	}
	if snap == nil || snap.totalChunks != 7 {
		t.Fatalf("post-panic retry snap = %+v, want totalChunks=7", snap)
	}
}

func TestSearchCacheSingleFlight_MidFlightInvalidationDoesNotReturnStale(t *testing.T) {
	s, _, _ := newTestStore(t, Config{})
	t.Cleanup(s.Close)

	started := make(chan struct{})
	release := make(chan struct{})
	staleSnap := &searchCacheSnapshot{totalChunks: 1}
	freshSnap := &searchCacheSnapshot{totalChunks: 2}
	var calls atomic.Int32

	setSearchCacheLoadHookForTest(t, func(_ context.Context, _ *Store) (*searchCacheSnapshot, bool, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			return staleSnap, false, nil
		}
		return freshSnap, false, nil
	})

	type result struct {
		snap *searchCacheSnapshot
		err  error
	}
	leaderDone := make(chan result, 1)
	go func() {
		snap, err := s.getOrLoadSearchCache(context.Background())
		leaderDone <- result{snap: snap, err: err}
	}()
	<-started

	waiterDone := make(chan result, 1)
	go func() {
		snap, err := s.getOrLoadSearchCache(context.Background())
		waiterDone <- result{snap: snap, err: err}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s.searchCacheStats().misses.Load() >= 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}

	// Invalidate while rebuild #1 is in flight.
	s.invalidateVecCache()
	close(release)

	for name, ch := range map[string]chan result{"leader": leaderDone, "waiter": waiterDone} {
		select {
		case res := <-ch:
			if res.err != nil {
				t.Fatalf("%s err = %v, want nil", name, res.err)
			}
			if res.snap != nil {
				t.Fatalf("%s received stale snap %p after mid-flight invalidation, want nil", name, res.snap)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s hung after mid-flight invalidation", name)
		}
	}

	s.vecCacheMu.RLock()
	cached := s.searchCache
	s.vecCacheMu.RUnlock()
	if cached != nil {
		t.Fatalf("cache populated with stale snapshot %p after invalidation", cached)
	}

	// Subsequent call must rebuild and cache the fresh snapshot.
	snap, err := s.getOrLoadSearchCache(context.Background())
	if err != nil {
		t.Fatalf("follow-up load err = %v, want nil", err)
	}
	if snap != freshSnap {
		t.Fatalf("follow-up snap = %p, want freshSnap %p", snap, freshSnap)
	}
}

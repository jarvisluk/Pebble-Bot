package memory

import (
	"bot-hub/internal/state"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestSearchCacheSingleflightDeduplicatesConcurrentRebuilds(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	if err := os.MkdirAll(filepath.Join(wsDir, "_shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ms, err := NewStore(wsDir, st, Config{MagpieConfigDir: filepath.Join(tmp, "nonexistent")})
	if err != nil {
		t.Fatal(err)
	}
	defer ms.Close()

	ctx := context.Background()
	for i := range 20 {
		if _, err := ms.Save(ctx, SaveReq{
			Scope: ScopeGlobal,
			Title: "Singleflight doc",
			Text:  "Concurrent cold cache rebuild deduplication test payload",
			Tags:  []string{"sf", string(rune('a' + i%5))},
		}); err != nil {
			t.Fatal(err)
		}
	}
	ms.invalidateVecCache()
	before := ms.SearchCacheStats().Rebuilds

	const workers = 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	snaps := make(chan *searchCacheSnapshot, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			snap, err := ms.getOrLoadSearchCache(ctx)
			if err != nil {
				errs <- err
				return
			}
			snaps <- snap
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	close(snaps)

	for err := range errs {
		t.Fatalf("getOrLoadSearchCache failed: %v", err)
	}
	var first *searchCacheSnapshot
	for snap := range snaps {
		if snap == nil {
			t.Fatal("expected non-nil snapshot")
		}
		if first == nil {
			first = snap
		} else if snap != first {
			t.Fatalf("expected all concurrent callers to share one rebuilt snapshot")
		}
	}
	after := ms.SearchCacheStats().Rebuilds
	if got := after - before; got != 1 {
		t.Fatalf("expected exactly 1 rebuild under concurrent cold load, got %d", got)
	}
}

func TestCommitEmbeddingBatchPreservesTextAndSessionCaches(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	if err := os.MkdirAll(filepath.Join(wsDir, "_shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	router := &stubEmbedRouter{
		fn: func(inputs []string) [][]float32 {
			out := make([][]float32, len(inputs))
			for i := range inputs {
				out[i] = []float32{0.5, 0.5, 0.5, 0.5}
			}
			return out
		},
	}
	ms, err := NewStore(wsDir, st, Config{
		MagpieConfigDir: filepath.Join(tmp, "nonexistent"),
		Semantic: EmbeddingConfig{
			Enabled:    true,
			Provider:   EmbedProviderLocal,
			LocalModel: "test-local-embed",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ms.Close()
	ms.SetMeshEmbedRouter(router)

	ctx := context.Background()
	if _, err := ms.WriteIndex(ctx, ScopeBot, "alpha", "# Alpha\n\n- keep warm\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot,
		BotID: "alpha",
		Title: "Warm cache doc",
		Text:  "Embedding sync must not cold-thrash text search cache.",
	}); err != nil {
		t.Fatal(err)
	}

	// Warm all caches: searchCache, indexCache, vecCache, metaCache, sessionVecCache.
	if _, err := ms.ReadIndex(ctx, ScopeBot, "alpha"); err != nil {
		t.Fatal(err)
	}
	scBefore, err := ms.getOrLoadSearchCache(ctx)
	if err != nil || scBefore == nil {
		t.Fatalf("warm searchCache failed: %v", err)
	}
	metaBefore, err := ms.getOrLoadMetaCache(ctx)
	if err != nil || metaBefore == nil {
		t.Fatalf("warm metaCache failed: %v", err)
	}
	_, embedClient := ms.runtimeConfig()
	model := embedClient.Model()
	if _, err := ms.getOrLoadVecCache(ctx, model); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.getOrLoadSessionVecCache(ctx, model); err != nil {
		t.Fatal(err)
	}
	invalBefore := ms.SearchCacheStats().Invalidations
	ms.vecCacheMu.RLock()
	vecGenBefore := ms.vecCacheGen
	embedGenBefore := ms.embedCacheGen
	sessionGenBefore := ms.sessionVecGen
	ms.vecCacheMu.RUnlock()

	pending, err := ms.snapshotPendingEmbeddings(ctx, model)
	if err != nil || len(pending) == 0 {
		t.Fatalf("expected pending embeddings, got len=%d err=%v", len(pending), err)
	}
	vecs := make([][]float32, len(pending))
	for i := range vecs {
		vecs[i] = []float32{0.1, 0.2, 0.3, 0.4}
	}
	written, err := ms.commitEmbeddingBatch(ctx, embedClient, model, pending, vecs)
	if err != nil || written == 0 {
		t.Fatalf("commitEmbeddingBatch failed: written=%d err=%v", written, err)
	}

	ms.vecCacheMu.RLock()
	scAfter := ms.searchCache
	idxAfterLen := len(ms.indexCache)
	vcAfter := ms.vecCache
	mcAfter := ms.metaCache
	vecGenAfter := ms.vecCacheGen
	embedGenAfter := ms.embedCacheGen
	sessionGenAfter := ms.sessionVecGen
	ms.vecCacheMu.RUnlock()

	if scAfter != scBefore {
		t.Fatal("expected searchCache pointer to be preserved across commitEmbeddingBatch")
	}
	if idxAfterLen == 0 {
		t.Fatal("expected indexCache to remain warm across commitEmbeddingBatch")
	}
	if vcAfter != nil || mcAfter != nil {
		t.Fatal("expected vecCache and metaCache to be invalidated after commitEmbeddingBatch")
	}
	if vecGenAfter != vecGenBefore || sessionGenAfter != sessionGenBefore {
		t.Fatalf("expected vecCacheGen/sessionVecGen unchanged (got %d/%d, want %d/%d)", vecGenAfter, sessionGenAfter, vecGenBefore, sessionGenBefore)
	}
	if embedGenAfter <= embedGenBefore {
		t.Fatalf("expected embedCacheGen incremented (got %d, before %d)", embedGenAfter, embedGenBefore)
	}
	if ms.SearchCacheStats().Invalidations != invalBefore {
		t.Fatalf("expected searchCache invalidation count unchanged, got %d vs %d", ms.SearchCacheStats().Invalidations, invalBefore)
	}
}

func TestSearchCacheSingleflightWaiterContextCancel(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	if err := os.MkdirAll(filepath.Join(wsDir, "_shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ms, err := NewStore(wsDir, st, Config{MagpieConfigDir: filepath.Join(tmp, "nonexistent")})
	if err != nil {
		t.Fatal(err)
	}
	defer ms.Close()

	ms.vecCacheMu.RLock()
	gen := ms.vecCacheGen
	ms.vecCacheMu.RUnlock()
	flight := &searchCacheFlight{done: make(chan struct{}), gen: gen}
	ms.searchFlightMu.Lock()
	ms.searchFlight = flight
	ms.searchFlightMu.Unlock()
	defer func() {
		ms.searchFlightMu.Lock()
		ms.searchFlight = nil
		ms.searchFlightMu.Unlock()
		close(flight.done)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err = ms.getOrLoadSearchCache(ctx)
	if err != context.DeadlineExceeded {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
}

func TestSplitLongLineFastPathAndEncodeFloat32sInto(t *testing.T) {
	t.Parallel()
	short := "short ascii line"
	got := splitLongLine(short, 80)
	if len(got) != 1 || got[0] != short {
		t.Fatalf("unexpected splitLongLine short: %+v", got)
	}
	utf8Short := "你好世界测试"
	got = splitLongLine(utf8Short, 10)
	if len(got) != 1 || got[0] != utf8Short {
		t.Fatalf("unexpected splitLongLine utf8 short: %+v", got)
	}
	vec1 := []float32{1.25, -2.5, 3.75, 4.0}
	vec2 := []float32{5.5, 6.25}
	var buf []byte
	buf = encodeFloat32sInto(vec1, buf)
	cap1 := cap(buf)
	if d := DecodeFloat32s(buf); len(d) != len(vec1) || d[0] != 1.25 || d[3] != 4.0 {
		t.Fatalf("decode vec1 mismatch: %+v", d)
	}
	buf = encodeFloat32sInto(vec2, buf)
	if cap(buf) != cap1 {
		t.Fatalf("expected buffer reuse: cap %d -> %d", cap1, cap(buf))
	}
	if d := DecodeFloat32s(buf); len(d) != len(vec2) || d[0] != 5.5 || d[1] != 6.25 {
		t.Fatalf("decode vec2 mismatch: %+v", d)
	}
}

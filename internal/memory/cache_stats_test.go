package memory

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

func TestSearchCacheStatsHitsMissesRebuildsInvalidationsAndConcurrency(t *testing.T) {
	t.Parallel()
	ms, _, _ := newFileBackedTestStore(t, Config{})
	ctx := context.Background()

	if st := ms.SearchCacheStats(); st.Hits != 0 || st.Misses != 0 || st.Rebuilds != 0 || st.Invalidations != 0 {
		t.Fatalf("initial SearchCacheStats = %+v, want all zero", st)
	}

	saved, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal,
		Kind:  KindFact,
		Title: "Cache Stats Seed",
		Text:  "QUARTZ_CACHE_STATS_TOKEN unique payload for cache observability.",
	})
	tbMust(t, err)

	afterSave := ms.SearchCacheStats()
	if afterSave.Invalidations == 0 {
		t.Fatalf("expected Save to increment Invalidations, got %+v", afterSave)
	}

	res, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "QUARTZ_CACHE_STATS_TOKEN"})
	tbFailIf(t, err != nil || len(res.Items) != 1, "first Search failed: res=%+v err=%v", res, err)

	afterMiss := ms.SearchCacheStats()
	if afterMiss.Misses != 1 || afterMiss.Rebuilds != 1 || afterMiss.Hits != 0 || afterMiss.LastRebuildMs < 0 {
		t.Fatalf("after first Search stats = %+v, want Misses=1 Rebuilds=1 Hits=0 LastRebuildMs>=0", afterMiss)
	}

	res, err = ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "QUARTZ_CACHE_STATS_TOKEN"})
	tbFailIf(t, err != nil || len(res.Items) != 1, "second Search failed: res=%+v err=%v", res, err)

	afterHit := ms.SearchCacheStats()
	if afterHit.Hits != 1 || afterHit.Misses != 1 || afterHit.Rebuilds != 1 {
		t.Fatalf("after second Search stats = %+v, want Hits=1 Misses=1 Rebuilds=1", afterHit)
	}

	const workers = 8
	const iters = 6
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iters {
				r, sErr := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "QUARTZ_CACHE_STATS_TOKEN"})
				if sErr != nil {
					errCh <- sErr
				} else if len(r.Items) != 1 {
					errCh <- fmt.Errorf("expected 1 hit, got %d", len(r.Items))
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("concurrent Search error: %v", e)
	}

	wantHits := int64(1 + workers*iters)
	afterConcurrent := ms.SearchCacheStats()
	if afterConcurrent.Hits != wantHits || afterConcurrent.Misses != 1 || afterConcurrent.Rebuilds != 1 {
		t.Fatalf("after concurrent searches stats = %+v, want Hits=%d Misses=1 Rebuilds=1", afterConcurrent, wantHits)
	}

	newText := "QUARTZ_CACHE_STATS_TOKEN updated payload triggers invalidation."
	tbMust(t, tbDrop1(ms.Patch(ctx, saved.Item.ID, PatchReq{Text: &newText})))
	afterPatch := ms.SearchCacheStats()
	if afterPatch.Invalidations <= afterConcurrent.Invalidations {
		t.Fatalf("expected Patch to increment Invalidations: before=%d after=%d", afterConcurrent.Invalidations, afterPatch.Invalidations)
	}

	res, err = ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "QUARTZ_CACHE_STATS_TOKEN"})
	tbFailIf(t, err != nil || len(res.Items) != 1, "Search after Patch failed: res=%+v err=%v", res, err)
	afterRebuild := ms.SearchCacheStats()
	if afterRebuild.Misses != 2 || afterRebuild.Rebuilds != 2 || afterRebuild.Hits != wantHits {
		t.Fatalf("after rebuild Search stats = %+v, want Misses=2 Rebuilds=2 Hits=%d", afterRebuild, wantHits)
	}
}

func TestEmbeddingCacheStatsHitsMissesEvictionsAndConcurrency(t *testing.T) {
	t.Parallel()
	var embedCalls atomic.Int64
	client := NewRoutedEmbeddingClient(
		EmbeddingConfig{Enabled: true, Model: "test-embed-v1"},
		func() bool { return true },
		func(ctx context.Context, model string, inputs []string) ([][]float32, error) {
			embedCalls.Add(1)
			out := make([][]float32, len(inputs))
			for i := range inputs {
				out[i] = []float32{1, 0, float32(i)}
			}
			return out, nil
		},
	)
	ctx := context.Background()

	if st := client.EmbeddingCacheStats(); st.Hits != 0 || st.Misses != 0 || st.Evictions != 0 {
		t.Fatalf("initial EmbeddingCacheStats = %+v, want all zero", st)
	}

	if _, err := client.EmbedQuery(ctx, "alpha"); err != nil {
		t.Fatalf("first EmbedQuery: %v", err)
	}
	if _, err := client.EmbedQuery(ctx, "alpha"); err != nil {
		t.Fatalf("second EmbedQuery: %v", err)
	}
	st := client.EmbeddingCacheStats()
	if st.Misses != 1 || st.Hits != 1 || st.Evictions != 0 || embedCalls.Load() != 1 {
		t.Fatalf("after hit/miss stats = %+v calls=%d, want Misses=1 Hits=1 Evictions=0 calls=1", st, embedCalls.Load())
	}

	const workers = 8
	const iters = 10
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iters {
				if _, err := client.EmbedQuery(ctx, "alpha"); err != nil {
					errCh <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("concurrent EmbedQuery error: %v", e)
	}

	wantHits := int64(1 + workers*iters)
	st = client.EmbeddingCacheStats()
	if st.Hits != wantHits || st.Misses != 1 || st.Evictions != 0 {
		t.Fatalf("after concurrent EmbedQuery stats = %+v, want Hits=%d Misses=1 Evictions=0", st, wantHits)
	}

	// Insert enough distinct keys to exceed queryCacheMaxEntries (64) and trigger eviction.
	for i := 0; i < queryCacheMaxEntries; i++ {
		if _, err := client.EmbedQuery(ctx, fmt.Sprintf("distinct-query-%d", i)); err != nil {
			t.Fatalf("EmbedQuery %d: %v", i, err)
		}
	}
	st = client.EmbeddingCacheStats()
	if st.Evictions != queryCacheMaxEntries {
		t.Fatalf("after overflow EmbeddingCacheStats = %+v, want Evictions=%d", st, queryCacheMaxEntries)
	}
	if st.Misses != 1+queryCacheMaxEntries {
		t.Fatalf("after overflow EmbeddingCacheStats = %+v, want Misses=%d", st, 1+queryCacheMaxEntries)
	}

	// Verify Store.EmbeddingCacheStats returns zero when semantic client is disabled.
	ms, _, _ := newFileBackedTestStore(t, Config{})
	if storeStats := ms.EmbeddingCacheStats(); storeStats.Hits != 0 || storeStats.Misses != 0 || storeStats.Evictions != 0 {
		t.Fatalf("disabled Store.EmbeddingCacheStats = %+v, want all zero", storeStats)
	}
}

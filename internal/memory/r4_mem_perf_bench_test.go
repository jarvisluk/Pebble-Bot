package memory

import (
	"bot-hub/internal/state"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func newR4TestStore(t *testing.T) (*Store, string) {
	t.Helper()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	if err := os.MkdirAll(filepath.Join(wsDir, "_shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ms, err := NewStore(wsDir, st, Config{MagpieConfigDir: filepath.Join(tmp, "nonexistent-magpie")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ms.Close)
	return ms, wsDir
}

func TestR4ReadIndexCacheAndInvalidation(t *testing.T) {
	ms, wsDir := newR4TestStore(t)
	ctx := context.Background()
	if _, err := ms.WriteIndex(ctx, ScopeBot, "alpha", "# Alpha\n\n- v1\n"); err != nil {
		t.Fatal(err)
	}
	backdateMemoryTree(t, wsDir)
	if _, err := ms.SyncFromDisk(ctx); err != nil {
		t.Fatal(err)
	}
	diskSnap := ms.diskCache.Load()
	if diskSnap == nil {
		t.Fatalf("expected diskSnap != nil after SyncFromDisk")
	}
	if !diskSnap.isClean() {
		t.Fatalf("expected diskSnap.isClean() == true right after SyncFromDisk (watcher=%v)", diskSnap.watcher != nil)
	}
	doc1, err := ms.ReadIndex(ctx, ScopeBot, "alpha")
	if err != nil || doc1.Content != "# Alpha\n\n- v1\n" {
		t.Fatalf("ReadIndex #1 = %+v, err=%v", doc1, err)
	}
	ms.vecCacheMu.RLock()
	cacheLen := len(ms.indexCache)
	ms.vecCacheMu.RUnlock()
	if cacheLen != 1 {
		t.Fatalf("expected indexCache len=1 after ReadIndex, got %d (clean=%v)", cacheLen, diskSnap.isClean())
	}
	if !diskSnap.isClean() {
		t.Fatalf("expected diskSnap.isClean() == true AFTER ReadIndex #1")
	}

	// Concurrent cached reads under -race.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				d, err := ms.ReadIndex(ctx, ScopeBot, "alpha")
				if err != nil || d.Content != "# Alpha\n\n- v1\n" {
					t.Errorf("concurrent ReadIndex = %+v, err=%v", d, err)
					return
				}
			}
		}()
	}
	wg.Wait()

	// WriteIndex invalidates cache.
	if _, err := ms.WriteIndex(ctx, ScopeBot, "alpha", "# Alpha\n\n- v2\n"); err != nil {
		t.Fatal(err)
	}
	doc2, err := ms.ReadIndex(ctx, ScopeBot, "alpha")
	if err != nil || doc2.Content != "# Alpha\n\n- v2\n" {
		t.Fatalf("ReadIndex after WriteIndex = %+v, err=%v", doc2, err)
	}

	// Sync again, warm cache, then modify externally on disk.
	backdateMemoryTree(t, wsDir)
	if _, err := ms.SyncFromDisk(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.ReadIndex(ctx, ScopeBot, "alpha"); err != nil {
		t.Fatal(err)
	}
	idxPath := filepath.Join(wsDir, "alpha", "memory", "MEMORY.md")
	if err := AtomicWriteFile(idxPath, []byte("# Alpha\n\n- v3 external\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc3, err := ms.ReadIndex(ctx, ScopeBot, "alpha")
	if err != nil || doc3.Content != "# Alpha\n\n- v3 external\n" {
		t.Fatalf("ReadIndex after external edit = %+v, err=%v", doc3, err)
	}
}

func TestR4StatusMetaCacheAndDreams(t *testing.T) {
	ms, wsDir := newR4TestStore(t)
	ctx := context.Background()
	if _, err := ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Title: "Deployment rule", Text: "Always check canary latency."}); err != nil {
		t.Fatal(err)
	}
	st1, err := ms.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st1.DocCount != 1 || st1.ChunkCount < 1 || len(st1.RecentDreams) != 0 {
		t.Fatalf("unexpected initial status: %+v", st1)
	}

	// Add a dream file on disk and verify Status picks it up.
	dreamPath := filepath.Join(wsDir, "_shared", "memory", "dreams", "2026-12-17.md")
	if err := AtomicWriteFile(dreamPath, []byte("# Dream Summary\n\nConsolidated deployment lessons.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st2, err := ms.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st2.DocCount != 2 || len(st2.RecentDreams) != 1 || st2.RecentDreams[0].Date != "2026-12-17" {
		t.Fatalf("unexpected status after dream: %+v", st2)
	}
	// Mutating returned RecentDreams must not corrupt cached snapshot.
	st2.RecentDreams[0].Summary = "mutated"
	st3, err := ms.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(st3.RecentDreams) != 1 || st3.RecentDreams[0].Summary == "mutated" {
		t.Fatalf("cached RecentDreams was mutated: %+v", st3.RecentDreams)
	}
}

func TestR4GetByIDAndLexicalMMRConcurrent(t *testing.T) {
	ms, _ := newR4TestStore(t)
	ctx := context.Background()
	var ids []string
	for _, title := range []string{
		"Deployment canary checklist",
		"Deployment rollback procedure",
		"Database migration strategy",
		"Caching invalidation rules",
	} {
		res, err := ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "alpha", Title: title, Text: title + " details for cluster operations."})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.Item.ID)
	}
	// Warm searchCache.
	res, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, BotID: "alpha", Query: "deployment", Limit: 10, Compact: true})
	if err != nil || len(res.Items) < 2 {
		t.Fatalf("Search failed: res=%+v err=%v", res, err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				if g, err := ms.Get(ctx, GetOpts{ID: ids[0]}); err != nil || g.Item == nil || g.Item.ID != ids[0] {
					t.Errorf("Get failed: g=%+v err=%v", g, err)
					return
				}
				if r, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, BotID: "alpha", Query: "deployment", Limit: 10, Compact: true}); err != nil || len(r.Items) < 2 {
					t.Errorf("Search failed: r=%+v err=%v", r, err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkReadIndexWarm(b *testing.B) {
	ms, _ := newBenchStore(b, 50)
	ctx := context.Background()
	if _, err := ms.ReadIndex(ctx, ScopeBot, "alpha"); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		doc, err := ms.ReadIndex(ctx, ScopeBot, "alpha")
		if err != nil || doc.Content == "" {
			b.Fatalf("ReadIndex failed: err=%v", err)
		}
	}
}

func BenchmarkStatusWarm(b *testing.B) {
	ms, _ := newBenchStore(b, 150)
	ctx := context.Background()
	if _, err := ms.Status(ctx); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		st, err := ms.Status(ctx)
		if err != nil || st.DocCount == 0 {
			b.Fatalf("Status failed: err=%v", err)
		}
	}
}

func BenchmarkGetByIDWarm(b *testing.B) {
	ms, _ := newBenchStore(b, 150)
	ctx := context.Background()
	// Warm searchCache.
	if _, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "deployment", Limit: 5}); err != nil {
		b.Fatal(err)
	}
	opts := GetOpts{ID: "mem_bench_0005"}
	if res, err := ms.Get(ctx, opts); err != nil || res.Item == nil {
		b.Fatalf("warmup Get failed: err=%v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		res, err := ms.Get(ctx, opts)
		if err != nil || res.Item == nil {
			b.Fatalf("Get failed: err=%v", err)
		}
	}
}

func BenchmarkQuerySearchPipeline(b *testing.B) {
	ms, _ := newBenchStore(b, 200)
	ctx := context.Background()
	opts := SearchOpts{
		Scope:   ScopeAll,
		BotID:   "alpha",
		Query:   "deployment",
		Limit:   20,
		Compact: true,
	}
	// Warm caches.
	if _, err := ms.Search(ctx, opts); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cands, vecActive, _ := ms.retrieveCandidates(ctx, opts, opts.Query)
		ranked := ms.rankAndRerank(ctx, cands, vecActive, opts.Limit)
		ms.hydrateRankedCandidates(ctx, ranked)
		if len(ranked) == 0 {
			b.Fatal("expected hits")
		}
	}
}

func BenchmarkQuerySearchFull(b *testing.B) {
	ms, _ := newBenchStore(b, 200)
	ctx := context.Background()
	opts := SearchOpts{
		Scope:   ScopeAll,
		BotID:   "alpha",
		Query:   "deployment",
		Limit:   20,
		Compact: true,
	}
	if _, err := ms.Search(ctx, opts); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		res, err := ms.Search(ctx, opts)
		if err != nil || len(res.Items) == 0 {
			b.Fatalf("Search failed: err=%v", err)
		}
	}
}

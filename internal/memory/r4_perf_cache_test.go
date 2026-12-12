package memory

import (
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func newFileBackedTestStore(t *testing.T, cfg Config) (*Store, *state.Store, string) {
	t.Helper()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if cfg.MagpieConfigDir == "" {
		cfg.MagpieConfigDir = filepath.Join(tmp, "nonexistent-magpie")
	}
	ms, err := NewStore(wsDir, st, cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(ms.Close)
	return ms, st, wsDir
}

func TestVectorCacheInvalidationOnUpdateDeleteReindexAndConfigChange(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		type emb struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		out := make([]emb, len(req.Input))
		for i, text := range req.Input {
			low := strings.ToLower(text)
			switch {
			case strings.Contains(low, "sailboat") || strings.Contains(low, "yacht") || strings.Contains(low, "harbor"):
				out[i] = emb{Index: i, Embedding: []float32{0.96, 0.04, 0.0}}
			case strings.Contains(low, "telescope") || strings.Contains(low, "nebula") || strings.Contains(low, "observatory"):
				out[i] = emb{Index: i, Embedding: []float32{0.04, 0.96, 0.0}}
			default:
				out[i] = emb{Index: i, Embedding: []float32{0.0, 0.0, 1.0}}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": out})
	}))
	defer srv.Close()

	cfg := Config{
		Semantic: EmbeddingConfig{
			Enabled: true,
			BaseURL: srv.URL,
			Model:   "vec-cache-v1",
		},
	}
	ms, _, _ := newFileBackedTestStore(t, cfg)
	ctx := context.Background()

	boatDoc, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal,
		Kind:  KindFact,
		Title: "Harbor Vessel",
		Text:  "The wooden sailboat rests quietly in the harbor.",
	})
	if err != nil {
		t.Fatal(err)
	}
	starDoc, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal,
		Kind:  KindFact,
		Title: "Night Sky",
		Text:  "Observatory telescope tracks a distant nebula.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := ms.SyncEmbeddings(ctx); err != nil || n != 2 {
		t.Fatalf("SyncEmbeddings: n=%d err=%v", n, err)
	}

	res1, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "yacht"})
	if err != nil || len(res1.Items) == 0 || res1.Items[0].ID != boatDoc.Item.ID {
		t.Fatalf("expected semantic hit %s for 'yacht', got %+v err=%v", boatDoc.Item.ID, res1, err)
	}
	ms.vecCacheMu.RLock()
	snap1 := ms.vecCache
	ms.vecCacheMu.RUnlock()
	if snap1 == nil || len(snap1.docs) != 2 {
		t.Fatalf("expected populated vecCache with 2 docs, got %+v", snap1)
	}

	res2, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "yacht"})
	if err != nil || len(res2.Items) == 0 || res2.Items[0].ID != boatDoc.Item.ID {
		t.Fatalf("second semantic search failed: %+v err=%v", res2, err)
	}
	ms.vecCacheMu.RLock()
	snap2 := ms.vecCache
	ms.vecCacheMu.RUnlock()
	if snap1 != snap2 {
		t.Fatal("expected repeated search to reuse cached vecCacheSnapshot pointer")
	}

	newTitle := "Dome Facility"
	newText := "Now repurposed into an observatory telescope dome."
	if _, err := ms.Patch(ctx, boatDoc.Item.ID, PatchReq{Title: &newTitle, Text: &newText}); err != nil {
		t.Fatalf("Patch: %v", err)
	}
	ms.vecCacheMu.RLock()
	afterPatchSnap := ms.vecCache
	ms.vecCacheMu.RUnlock()
	if afterPatchSnap != nil {
		t.Fatal("expected Patch to invalidate vecCache")
	}
	resAfterPatch, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "yacht"})
	if err != nil {
		t.Fatalf("Search after patch: %v", err)
	}
	for _, it := range resAfterPatch.Items {
		if it.ID == boatDoc.Item.ID {
			t.Fatalf("stale vector for patched doc %s still matched 'yacht'", boatDoc.Item.ID)
		}
	}

	if _, err := ms.Forget(ctx, starDoc.Item.ID, ForgetOpts{HardDelete: true}); err != nil {
		t.Fatalf("Forget HardDelete: %v", err)
	}
	ms.vecCacheMu.RLock()
	afterDelSnap := ms.vecCache
	ms.vecCacheMu.RUnlock()
	if afterDelSnap != nil {
		t.Fatal("expected HardDelete to invalidate vecCache")
	}
	resAfterDel, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "nebula"})
	if err != nil {
		t.Fatalf("Search after delete: %v", err)
	}
	for _, it := range resAfterDel.Items {
		if it.ID == starDoc.Item.ID {
			t.Fatalf("deleted doc %s leaked from vecCache", starDoc.Item.ID)
		}
	}

	if _, err := ms.SyncEmbeddings(ctx); err != nil {
		t.Fatalf("SyncEmbeddings before reindex: %v", err)
	}
	resBeforeReindex, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "nebula"})
	if err != nil || len(resBeforeReindex.Items) == 0 || resBeforeReindex.Items[0].ID != boatDoc.Item.ID {
		t.Fatalf("expected re-embedded boatDoc to match 'nebula', got %+v err=%v", resBeforeReindex, err)
	}
	ms.vecCacheMu.RLock()
	snapBeforeReindex := ms.vecCache
	ms.vecCacheMu.RUnlock()

	if _, err := ms.Reindex(ctx); err != nil {
		t.Fatalf("Reindex: %v", err)
	}
	ms.vecCacheMu.RLock()
	snapRightAfterReindex := ms.vecCache
	ms.vecCacheMu.RUnlock()
	if snapRightAfterReindex != nil && snapRightAfterReindex == snapBeforeReindex {
		t.Fatal("expected Reindex to invalidate prior vecCache snapshot")
	}
	resAfterReindex, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "nebula"})
	if err != nil || len(resAfterReindex.Items) == 0 || resAfterReindex.Items[0].ID != boatDoc.Item.ID {
		t.Fatalf("expected preserved embedding to match after Reindex, got %+v err=%v", resAfterReindex, err)
	}

	ms.UpdateConfig(Config{
		Semantic: EmbeddingConfig{
			Enabled: true,
			BaseURL: srv.URL,
			Model:   "vec-cache-v2",
		},
	})
	ms.vecCacheMu.RLock()
	afterCfgSnap := ms.vecCache
	ms.vecCacheMu.RUnlock()
	if afterCfgSnap != nil {
		t.Fatal("expected UpdateConfig to invalidate vecCache")
	}

	ms.Close()
	ms.vecCacheMu.RLock()
	afterCloseVec := ms.vecCache
	afterCloseMeta := ms.metaCache
	ms.vecCacheMu.RUnlock()
	if afterCloseVec != nil || afterCloseMeta != nil || ms.diskCache.Load() != nil {
		t.Fatal("expected Close() to clear vecCache, metaCache, and diskCache")
	}
}

func TestFastSyncDetectsExternalCreateEditDeleteImmediately(t *testing.T) {
	t.Parallel()
	ms, _, wsDir := newFileBackedTestStore(t, Config{})
	ctx := context.Background()

	if _, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot,
		BotID: "alpha",
		Kind:  KindFact,
		Title: "Seed Note",
		Text:  "Initial baseline memory note for alpha.",
	}); err != nil {
		t.Fatal(err)
	}
	warmRes, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "baseline"})
	if err != nil || len(warmRes.Items) != 1 {
		t.Fatalf("warmup Search failed: res=%+v err=%v", warmRes, err)
	}
	if ms.diskCache.Load() == nil {
		t.Fatal("expected warmup Search to populate diskCache")
	}

	extPath := filepath.Join(wsDir, "alpha", "memory", "items", "external-note.md")
	extV1 := "---\nid: mem_ext_001\nkind: fact\ntitle: \"External Create\"\nstatus: active\n---\n\nQUARTZ_ALPHA_TOKEN created directly on disk.\n"
	if err := os.WriteFile(extPath, []byte(extV1), 0o644); err != nil {
		t.Fatal(err)
	}
	resCreate, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "QUARTZ_ALPHA_TOKEN"})
	if err != nil || len(resCreate.Items) != 1 || resCreate.Items[0].ID != "mem_ext_001" {
		t.Fatalf("external file create not immediately visible: res=%+v err=%v", resCreate, err)
	}

	extV2 := "---\nid: mem_ext_001\nkind: fact\ntitle: \"External Edit\"\nstatus: active\n---\n\nOBSIDIAN_BETA_TOKEN edited in place on disk without rename.\n"
	if err := os.WriteFile(extPath, []byte(extV2), 0o644); err != nil {
		t.Fatal(err)
	}
	resEdit, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "OBSIDIAN_BETA_TOKEN"})
	if err != nil || len(resEdit.Items) != 1 || resEdit.Items[0].ID != "mem_ext_001" {
		t.Fatalf("external in-place edit not immediately visible: res=%+v err=%v", resEdit, err)
	}
	resOldToken, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "QUARTZ_ALPHA_TOKEN"})
	if err != nil || len(resOldToken.Items) != 0 {
		t.Fatalf("stale pre-edit content still returned: res=%+v err=%v", resOldToken, err)
	}

	if err := os.Remove(extPath); err != nil {
		t.Fatal(err)
	}
	resDel, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "OBSIDIAN_BETA_TOKEN"})
	if err != nil || len(resDel.Items) != 0 {
		t.Fatalf("deleted external file still visible: res=%+v err=%v", resDel, err)
	}

	newBotDir := filepath.Join(wsDir, "brandnew", "memory", "items")
	if err := os.MkdirAll(newBotDir, 0o755); err != nil {
		t.Fatal(err)
	}
	newBotFile := filepath.Join(newBotDir, "fresh.md")
	newBotBody := "---\nid: mem_fresh_001\nkind: fact\ntitle: \"Fresh Bot\"\nstatus: active\n---\n\nSAPPHIRE_GAMMA_TOKEN inside newly created workspace.\n"
	if err := os.WriteFile(newBotFile, []byte(newBotBody), 0o644); err != nil {
		t.Fatal(err)
	}
	resNewBot, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "SAPPHIRE_GAMMA_TOKEN"})
	if err != nil || len(resNewBot.Items) != 1 || resNewBot.Items[0].BotID != "brandnew" {
		t.Fatalf("new workspace file not immediately visible: res=%+v err=%v", resNewBot, err)
	}

	stats, err := ms.SyncFromDisk(ctx)
	if err != nil || stats.Scanned != 2 || stats.Unchanged != 2 || stats.Indexed != 0 {
		t.Fatalf("explicit SyncFromDisk stats unexpected: %+v err=%v", stats, err)
	}
}

func TestBatchedRecordAccessAccuracyAndConcurrency(t *testing.T) {
	t.Parallel()
	ms, st, _ := newFileBackedTestStore(t, Config{})
	ctx := context.Background()

	ids := make([]string, 0, 5)
	for i := range 5 {
		res, err := ms.Save(ctx, SaveReq{
			Scope: ScopeGlobal,
			Kind:  KindFact,
			Title: fmt.Sprintf("Batch Access Item %d", i),
			Text:  fmt.Sprintf("Shared keyword ZIRCON_ACCESS_BATCH item number %d.", i),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.Item.ID)
	}

	res, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "ZIRCON_ACCESS_BATCH", Limit: 10})
	if err != nil || len(res.Items) != 5 {
		t.Fatalf("Search expected 5 hits, got %+v err=%v", res, err)
	}
	for _, id := range ids {
		var cnt int
		if err := st.DB().QueryRow(`SELECT access_count FROM memory_stats WHERE doc_id = ?`, id).Scan(&cnt); err != nil || cnt != 1 {
			t.Fatalf("doc %s expected access_count=1 after first Search, got %d err=%v", id, cnt, err)
		}
	}

	const workers = 8
	const iters = 5
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iters {
				r, sErr := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "ZIRCON_ACCESS_BATCH", Limit: 10})
				if sErr != nil {
					errCh <- sErr
				} else if len(r.Items) != 5 {
					errCh <- fmt.Errorf("expected 5 hits, got %d", len(r.Items))
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("concurrent Search error: %v", e)
	}

	wantCount := 1 + workers*iters
	for _, id := range ids {
		var cnt int
		if err := st.DB().QueryRow(`SELECT access_count FROM memory_stats WHERE doc_id = ?`, id).Scan(&cnt); err != nil || cnt != wantCount {
			t.Fatalf("doc %s expected access_count=%d after concurrent searches, got %d err=%v", id, wantCount, cnt, err)
		}
	}
}

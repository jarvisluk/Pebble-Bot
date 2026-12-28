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
	"time"
)

// backdateMemoryTree shifts mtimes of all files and directories under root
// outside racyMtimeWindow() so SyncFromDisk/ensureSynced deterministically
// populates diskCache even on fast Linux filesystems without sleeping.
func backdateMemoryTree(t testing.TB, root string) {
	t.Helper()
	var paths []string
	if err := filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		paths = append(paths, path)
		return nil
	}); err != nil {
		t.Fatalf("backdateMemoryTree walk %s: %v", root, err)
	}
	past := time.Now().Add(-time.Second)
	for i := len(paths) - 1; i >= 0; i-- {
		if err := os.Chtimes(paths[i], past, past); err != nil {
			t.Fatalf("backdateMemoryTree chtimes %s: %v", paths[i], err)
		}
	}
}

func newFileBackedTestStore(t *testing.T, cfg Config) (*Store, *state.Store, string) {
	t.Helper()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	tbMust(t, os.MkdirAll(wsDir, 0o755))
	st := tbVal(state.NewStore(filepath.Join(tmp, "state", "hub.db")))(t, "state.NewStore: %v")
	t.Cleanup(func() { _ = st.Close() })
	zzSet(cfg.MagpieConfigDir == "", &cfg.MagpieConfigDir, filepath.Join(tmp, "nonexistent-magpie"))
	ms := tbVal(NewStore(wsDir, st, cfg))(t, "NewStore: %v")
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
	cfg := Config{Semantic: EmbeddingConfig{Enabled: true, BaseURL: srv.URL, Model: "vec-cache-v1"}}
	ms, _, _ := newFileBackedTestStore(t, cfg)
	ctx := context.Background()
	boatDoc, err := ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindFact, Title: "Harbor Vessel", Text: "The wooden sailboat rests quietly in the harbor."})
	tbMust(t, err)
	starDoc, err := ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindFact, Title: "Night Sky", Text: "Observatory telescope tracks a distant nebula."})
	tbMust(t, err)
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
	tbFailIf(t, snap1 == nil || len(snap1.docs) != 2, "expected populated vecCache with 2 docs, got %+v", snap1)
	res2, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "yacht"})
	tbFailIf(t, err != nil || len(res2.Items) == 0 || res2.Items[0].ID != boatDoc.Item.ID, "second semantic search failed: %+v err=%v", res2, err)
	ms.vecCacheMu.RLock()
	snap2 := ms.vecCache
	ms.vecCacheMu.RUnlock()
	tbFailNowIf(t, snap1 != snap2, "expected repeated search to reuse cached vecCacheSnapshot pointer")
	newTitle, newText := "Dome Facility", "Now repurposed into an observatory telescope dome."
	tbMustf(t, tbDrop1(ms.Patch(ctx, boatDoc.Item.ID, PatchReq{Title: &newTitle, Text: &newText})), "Patch: %v")
	ms.vecCacheMu.RLock()
	afterPatchSnap := ms.vecCache
	ms.vecCacheMu.RUnlock()
	tbFailNowIf(t, afterPatchSnap != nil, "expected Patch to invalidate vecCache")
	resAfterPatch, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "yacht"})
	tbFailIf(t, err != nil, "Search after patch: %v", err)
	for _, it := range resAfterPatch.Items {
		tbFailIf(t, it.ID == boatDoc.Item.ID, "stale vector for patched doc %s still matched 'yacht'", boatDoc.Item.ID)
	}
	tbMustf(t, tbDrop1(ms.Forget(ctx, starDoc.Item.ID, ForgetOpts{HardDelete: true})), "Forget HardDelete: %v")
	ms.vecCacheMu.RLock()
	afterDelSnap := ms.vecCache
	ms.vecCacheMu.RUnlock()
	tbFailNowIf(t, afterDelSnap != nil, "expected HardDelete to invalidate vecCache")
	resAfterDel, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "nebula"})
	tbFailIf(t, err != nil, "Search after delete: %v", err)
	for _, it := range resAfterDel.Items {
		tbFailIf(t, it.ID == starDoc.Item.ID, "deleted doc %s leaked from vecCache", starDoc.Item.ID)
	}
	tbMustf(t, tbDrop1(ms.SyncEmbeddings(ctx)), "SyncEmbeddings before reindex: %v")
	resBeforeReindex, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "nebula"})
	tbFailIf(t, err != nil || len(resBeforeReindex.Items) == 0 || resBeforeReindex.Items[0].ID != boatDoc.Item.ID, "expected re-embedded boatDoc to match 'nebula', got %+v err=%v", resBeforeReindex, err)
	ms.vecCacheMu.RLock()
	snapBeforeReindex := ms.vecCache
	ms.vecCacheMu.RUnlock()
	tbMustf(t, tbDrop1(ms.Reindex(ctx)), "Reindex: %v")
	ms.vecCacheMu.RLock()
	snapRightAfterReindex := ms.vecCache
	ms.vecCacheMu.RUnlock()
	tbFailNowIf(t, snapRightAfterReindex != nil && snapRightAfterReindex == snapBeforeReindex, "expected Reindex to invalidate prior vecCache snapshot")
	resAfterReindex, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "nebula"})
	tbFailIf(t, err != nil || len(resAfterReindex.Items) == 0 || resAfterReindex.Items[0].ID != boatDoc.Item.ID, "expected preserved embedding to match after Reindex, got %+v err=%v", resAfterReindex, err)
	ms.UpdateConfig(Config{Semantic: EmbeddingConfig{Enabled: true, BaseURL: srv.URL, Model: "vec-cache-v2"}})
	ms.vecCacheMu.RLock()
	afterCfgSnap := ms.vecCache
	ms.vecCacheMu.RUnlock()
	tbFailNowIf(t, afterCfgSnap != nil, "expected UpdateConfig to invalidate vecCache")
	ms.Close()
	ms.vecCacheMu.RLock()
	afterCloseVec, afterCloseMeta := ms.vecCache, ms.metaCache
	ms.vecCacheMu.RUnlock()
	tbFailNowIf(t, afterCloseVec != nil || afterCloseMeta != nil || ms.diskCache.Load() != nil, "expected Close() to clear vecCache, metaCache, and diskCache")
}
func TestFastSyncDetectsExternalCreateEditDeleteImmediately(t *testing.T) {
	t.Parallel()
	ms, _, wsDir := newFileBackedTestStore(t, Config{})
	ctx := context.Background()
	tbMust(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "alpha", Kind: KindFact, Title: "Seed Note", Text: "Initial baseline memory note for alpha."})))
	backdateMemoryTree(t, wsDir)
	warmRes, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "baseline"})
	tbFailIf(t, err != nil || len(warmRes.Items) != 1, "warmup Search failed: res=%+v err=%v", warmRes, err)
	tbFailNowIf(t, ms.diskCache.Load() == nil, "expected warmup Search to populate diskCache")
	extPath, extV1 := filepath.Join(wsDir, "alpha", "memory", "items", "external-note.md"), "---\nid: mem_ext_001\nkind: fact\ntitle: \"External Create\"\nstatus: active\n---\n\nQUARTZ_ALPHA_TOKEN created directly on disk.\n"
	tbMust(t, os.WriteFile(extPath, []byte(extV1), 0o644))
	resCreate, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "QUARTZ_ALPHA_TOKEN"})
	tbFailIf(t, err != nil || len(resCreate.Items) != 1 || resCreate.Items[0].ID != "mem_ext_001", "external file create not immediately visible: res=%+v err=%v", resCreate, err)
	extV2 := "---\nid: mem_ext_001\nkind: fact\ntitle: \"External Edit\"\nstatus: active\n---\n\nOBSIDIAN_BETA_TOKEN edited in place on disk without rename.\n"
	tbMust(t, os.WriteFile(extPath, []byte(extV2), 0o644))
	resEdit, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "OBSIDIAN_BETA_TOKEN"})
	tbFailIf(t, err != nil || len(resEdit.Items) != 1 || resEdit.Items[0].ID != "mem_ext_001", "external in-place edit not immediately visible: res=%+v err=%v", resEdit, err)
	resOldToken, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "QUARTZ_ALPHA_TOKEN"})
	tbFailIf(t, err != nil || len(resOldToken.Items) != 0, "stale pre-edit content still returned: res=%+v err=%v", resOldToken, err)
	tbMust(t, os.Remove(extPath))
	resDel, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "OBSIDIAN_BETA_TOKEN"})
	tbFailIf(t, err != nil || len(resDel.Items) != 0, "deleted external file still visible: res=%+v err=%v", resDel, err)
	newBotDir := filepath.Join(wsDir, "brandnew", "memory", "items")
	tbMust(t, os.MkdirAll(newBotDir, 0o755))
	newBotFile, newBotBody := filepath.Join(newBotDir, "fresh.md"), "---\nid: mem_fresh_001\nkind: fact\ntitle: \"Fresh Bot\"\nstatus: active\n---\n\nSAPPHIRE_GAMMA_TOKEN inside newly created workspace.\n"
	tbMust(t, os.WriteFile(newBotFile, []byte(newBotBody), 0o644))
	resNewBot, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "SAPPHIRE_GAMMA_TOKEN"})
	tbFailIf(t, err != nil || len(resNewBot.Items) != 1 || resNewBot.Items[0].BotID != "brandnew", "new workspace file not immediately visible: res=%+v err=%v", resNewBot, err)
	stats, err := ms.SyncFromDisk(ctx)
	tbFailIf(t, err != nil || stats.Scanned != 2 || stats.Unchanged != 2 || stats.Indexed != 0, "explicit SyncFromDisk stats unexpected: %+v err=%v", stats, err)
}
func TestBatchedRecordAccessAccuracyAndConcurrency(t *testing.T) {
	t.Parallel()
	ms, st, _ := newFileBackedTestStore(t, Config{})
	ctx, ids := context.Background(), make([]string, 0, 5)
	for i := range 5 {
		res := tbVal(ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindFact, Title: fmt.Sprintf("Batch Access Item %d", i), Text: fmt.Sprintf("Shared keyword ZIRCON_ACCESS_BATCH item number %d.", i)}))(t)
		ids = append(ids, res.Item.ID)
	}
	res, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "ZIRCON_ACCESS_BATCH", Limit: 10})
	tbFailIf(t, err != nil || len(res.Items) != 5, "Search expected 5 hits, got %+v err=%v", res, err)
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
				if r, sErr := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "ZIRCON_ACCESS_BATCH", Limit: 10}); sErr != nil {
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

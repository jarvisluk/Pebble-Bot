package memory

import (
	"bot-hub/internal/fetchutil"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSyncEmbeddingsStopsImmediatelyWhenUpdateConfigDisables(t *testing.T) {
	t.Parallel()
	var batchCalls atomic.Int32
	firstBatchStarted, releaseFirstBatch := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := batchCalls.Add(1)
		if call == 1 {
			close(firstBatchStarted)
			<-releaseFirstBatch
		}
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		resp := struct {
			Data []item `json:"data"`
		}{Data: make([]item, len(req.Input))}
		for i := range req.Input {
			resp.Data[i] = item{Index: i, Embedding: []float32{0.5, 0.5, 0.5, 0.5}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()
	ms, _, _ := newTestStore(t, Config{Semantic: EmbeddingConfig{Enabled: true, Provider: EmbedProviderCustom, BaseURL: srv.URL, Model: "test-embed-v1"}})
	ctx := context.Background()
	for i := 0; i < 40; i++ {
		tbMust(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "dev", Kind: KindFact, Title: fmt.Sprintf("Fact %02d", i), Text: fmt.Sprintf("Unique durable memory statement number %d for embedding batch test.", i)})))
	}
	doneCh := make(chan error, 1)
	go func() {
		_, err := ms.SyncEmbeddings(ctx)
		doneCh <- err
	}()
	<-firstBatchStarted
	ms.UpdateConfig(Config{Semantic: EmbeddingConfig{Enabled: false}})
	close(releaseFirstBatch)
	tbMustf(t, <-doneCh, "SyncEmbeddings returned error: %v")
	tbGotEq(t, batchCalls.Load(), 1, "expected SyncEmbeddings to stop after UpdateConfig disable (1 batch call), got %d calls")
	var embCount int
	tbMust(t, ms.db.QueryRow(`SELECT COUNT(*) FROM memory_embeddings`).Scan(&embCount))
	tbFailIf(t, embCount != 0, "expected 0 committed embeddings after disable, got %d", embCount)
}
func TestChunkSHA256IncludesDocTitle(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()
	saved := tbVal(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "dev", Kind: KindFact, Title: "Original Title", Text: "Unchanged body paragraph."}))(t)
	var sha1 string
	tbMust(t, ms.db.QueryRow(`SELECT sha256 FROM memory_chunks WHERE doc_id = ? LIMIT 1`, saved.Item.ID).Scan(&sha1))
	newTitle := "Renamed Title"
	tbMust(t, tbDrop1(ms.Patch(ctx, saved.Item.ID, PatchReq{Title: &newTitle})))
	var sha2 string
	tbMust(t, ms.db.QueryRow(`SELECT sha256 FROM memory_chunks WHERE doc_id = ? LIMIT 1`, saved.Item.ID).Scan(&sha2))
	tbFailIf(t, sha1 == sha2, "expected chunk sha256 to change when doc.title changes, stayed %q", sha1)
}
func TestSearchScopeAllSessionIsolationInternalExclusionAndPreLimitTags(t *testing.T) {
	t.Parallel()
	ms, st, _ := newTestStore(t, Config{})
	ctx := context.Background()
	for _, m := range []state.ChatMessage{{BotID: "botA", SessionID: "ses_a", Role: "user", Text: "zebra-needle belongs to botA"}, {BotID: "botA", SessionID: "ses_a", Role: "internal", Text: "zebra-needle internal system secret"}, {BotID: "botA", SessionID: "ses_a", Role: "context_rotation", Text: "zebra-needle rotation divider"}, {BotID: "botB", SessionID: "ses_b", Role: "user", Text: "zebra-needle belongs to botB private"}} {
		tbMust(t, tbDrop1(st.AppendMessage(m)))
	}
	res := tbVal(ms.Search(ctx, SearchOpts{Scope: ScopeAll, BotID: "botA", Query: "zebra-needle", IncludeSessions: true, Limit: 20}))(t)
	tbLazyF(t, len(res.Items) != 1, "expected exactly 1 visible session hit for botA, got %d: %+v", func() []any { return []any{len(res.Items), res.Items} })
	tbFailIf(t, res.Items[0].BotID != "botA" || !strings.Contains(res.Items[0].Text, "belongs to botA"), "unexpected session hit: %+v", res.Items[0])
	if resGlobal := tbVal(ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, BotID: "botA", Query: "zebra-needle", IncludeSessions: true, Limit: 20}))(t); len(resGlobal.Items) != 0 {
		t.Fatalf("expected 0 session hits for ScopeGlobal, got %+v", resGlobal.Items)
	}
	baseTime := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 2; i++ {
		ts := baseTime.Add(time.Duration(i) * time.Minute)
		ms.clock = func() time.Time { return ts }
		tbMust(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "botA", Kind: KindFact, Title: fmt.Sprintf("Old Urgent %d", i), Text: fmt.Sprintf("Older tagged item %d", i), Tags: []string{"urgent", "ops"}})))
	}
	for i := 0; i < 12; i++ {
		ts := baseTime.Add(time.Duration(100+i) * time.Minute)
		ms.clock = func() time.Time { return ts }
		tbMust(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "botA", Kind: KindFact, Title: fmt.Sprintf("Newer Untagged %d", i), Text: fmt.Sprintf("Newer untagged item %d", i)})))
	}
	if tagged := tbVal(ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "botA", Tags: []string{"#urgent", "ops"}, Limit: 5}))(t); len(tagged.Items) != 2 {
		t.Fatalf("expected both older tagged items when filtering tags before SQL LIMIT, got %d: %+v", len(tagged.Items), tagged.Items)
	}
}
func TestLocalLlamaManagerMaxBytesAndPromptCloseDuringStartup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mgr := NewLocalLlamaManager(dir)
	defer mgr.Close()
	bigSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(make([]byte, 4096))
	}))
	defer bigSrv.Close()
	mgr.maxDownloadBytes, mgr.allowPrivateHosts = 512, true
	dest := filepath.Join(dir, "test.bin")
	err := mgr.downloadFile(context.Background(), bigSrv.URL, dest, 100, "")
	tbFailIf(t, !errors.Is(err, fetchutil.ErrSizeExceeded), "expected fetchutil.ErrSizeExceeded, got %v", err)
	if runtime.GOOS == "windows" {
		return
	}
	rtDir := mgr.runtimeDir()
	tbMust(t, os.MkdirAll(rtDir, 0o755))
	tbMust(t, os.MkdirAll(mgr.modelsDir(), 0o755))
	fakeBin, script := mgr.runtimeBinaryPath(), "#!/bin/sh\nexec sleep 30\n"
	tbMust(t, os.WriteFile(fakeBin, []byte(script), 0o755))
	preset, _ := FindLocalEmbedPreset(DefaultLocalEmbedModelID)
	tbMust(t, os.WriteFile(mgr.modelFilePath(preset), []byte("gguf"), 0o644))
	mgr2 := NewLocalLlamaManager(dir)
	mgr2.startupTimeout = 45 * time.Second
	acqErrCh := make(chan error, 1)
	go func() {
		_, rel, err := mgr2.AcquireEndpoint(context.Background(), preset.ID)
		tbIf(rel != nil, func() { rel() })
		acqErrCh <- err
	}()
	time.Sleep(150 * time.Millisecond)
	startClose := time.Now()
	mgr2.Close()
	closeDur := time.Since(startClose)
	tbFailIf(t, closeDur > 5*time.Second, "expected Close() to cancel in-flight waitForHealth promptly, took %s", closeDur)
	tbFailNowIf(t, <-acqErrCh == nil, "expected AcquireEndpoint to fail when manager closes during health wait")
}
func TestMagpieCJKFilenameCollisionAndDreamCodeFenceAndGlobalSupersede(t *testing.T) {
	t.Parallel()
	magpieDir := filepath.Join(t.TempDir(), "magpie")
	memDir := filepath.Join(magpieDir, "memory")
	tbMust(t, os.MkdirAll(memDir, 0o755))
	item1, item2 := "---\nkind: fact\nscope: global\nstatus: active\ntags: [bot:ops]\ntitle: 中文规则\n---\n\n第一条中文记忆内容。\n", "---\nkind: fact\nscope: global\nstatus: active\ntags: [bot:ops]\ntitle: 中文规则\n---\n\n第二条不同的中文记忆内容。\n"
	tbMust(t, os.WriteFile(filepath.Join(memDir, "m_20261201_0001.md"), []byte(item1), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(memDir, "m_20261201_0002.md"), []byte(item2), 0o644))
	ms, _, _ := newTestStore(t, Config{MagpieConfigDir: magpieDir})
	ctx := context.Background()
	imp, err := ms.ImportFromMagpie(ctx, ImportOpts{Mode: "bots_only"})
	tbLazyF(t, err != nil || imp.Imported != 2, "ImportFromMagpie CJK: imported=%d err=%v", func() []any { return []any{imp.Imported, err} })
	list, err := ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "ops", Limit: 10})
	tbLazyF(t, err != nil || len(list.Items) != 2, "expected both CJK imported items preserved (no filename collision), got %d: %+v", func() []any { return []any{len(list.Items), list.Items} })
	fenced := "```json\n" + `{"summary":"keep snippet","operations":[{"action":"ADD","kind":"procedure","title":"Build","text":"Run:\n` + "```sh\\nmake test\\n```" + `\nDone"}]}` + "\n```"
	plan, err := ParseDreamPlan(fenced)
	tbFailIf(t, err != nil || len(plan.Operations) != 1 || !strings.Contains(plan.Operations[0].Text, "make test"), "ParseDreamPlan failed on embedded code fence: plan=%+v err=%v", plan, err)
	orig, err := ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindRule, Title: "Release Policy", Text: "Release on Tuesdays."})
	tbMust(t, err)
	globalPlan := &DreamPlan{Summary: "Propose release day change", Operations: []DreamOp{{Action: DreamActionSupersede, ID: orig.Item.ID, Kind: KindRule, Title: "Release Policy", Text: "Release on Wednesdays."}}}
	tbMust(t, tbDrop1(ms.ApplyDreamPlan(ctx, ScopeGlobal, "", globalPlan, time.Now())))
	origAfter, err := ms.Get(ctx, GetOpts{ID: orig.Item.ID})
	tbFailIf(t, err != nil || origAfter.Item.Status != StatusActive, "expected active global item to remain active while replacement is still candidate, got %+v err=%v", origAfter, err)
	dupPlan := &DreamPlan{Summary: "Add unique bot fact", Operations: []DreamOp{{Action: DreamActionAdd, Kind: KindFact, Title: "Retry Dedup", Text: "Exactly once memory."}}}
	r1, err := ms.ApplyDreamPlan(ctx, ScopeBot, "ops", dupPlan, time.Now())
	tbFailIf(t, err != nil || r1.Added != 1, "first ApplyDreamPlan: %+v err=%v", r1, err)
	r2, err := ms.ApplyDreamPlan(ctx, ScopeBot, "ops", dupPlan, time.Now())
	tbFailIf(t, err != nil || r2.Added != 0 || r2.Skipped != 1, "retry ApplyDreamPlan should skip duplicate ADD: %+v err=%v", r2, err)
}

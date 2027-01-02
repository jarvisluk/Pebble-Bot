package memory

import (
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestStore(t *testing.T, cfg Config) (*Store, *state.Store, string) {
	t.Helper()
	wsDir := filepath.Join(t.TempDir(), "workspaces")
	tbMust(t, os.MkdirAll(wsDir, 0o755))
	st := tbVal(state.NewStore(""))(t, "state.NewStore: %v")
	t.Cleanup(func() { _ = st.Close() })
	tbIf(cfg.MagpieConfigDir == "", func() { cfg.MagpieConfigDir = filepath.Join(t.TempDir(), "nonexistent-magpie") })
	ms := tbVal(NewStore(wsDir, st, cfg))(t, "NewStore: %v")
	t.Cleanup(func() { ms.Close() })
	return ms, st, wsDir
}
func TestFrontmatterRoundTrip(t *testing.T) {
	t.Parallel()
	origFM, origBody := Frontmatter{ID: "mem_abcd1234", Scope: ScopeBot, BotID: "ops-bot", Kind: KindRule, Title: `Deploy rule: never skip "staging" #1`, Status: StatusActive, Confidence: 0.95, Pin: true, Tags: []string{"deploy", "staging:check", "中文标签"}, CreatedAt: "2026-11-27T08:00:00Z", UpdatedAt: "2026-11-27T09:30:00Z", ValidFrom: "2026-11-27T08:00:00Z", ValidUntil: "", SupersededBy: "", SourceSession: "ses_123", SourceAuthor: AuthorUser, Why: "User requested during incident review: avoid outage"}, "Line one.\n\n## Details\n- Always run canary first.\n- Keep rollback scripts ready."
	rendered := RenderMarkdownItem(origFM, origBody)
	gotFM, gotBody, hasFM := ParseMarkdownItem(rendered)
	tbFailNowIf(t, !hasFM, "expected frontmatter to be detected")
	tbFailIf(t, gotFM.ID != origFM.ID || gotFM.Scope != origFM.Scope || gotFM.BotID != origFM.BotID, "identity mismatch: got %+v", gotFM)
	tbFailIf(t, gotFM.Kind != origFM.Kind || gotFM.Title != origFM.Title || gotFM.Status != origFM.Status, "metadata mismatch: got %+v", gotFM)
	tbFailIf(t, gotFM.Pin != origFM.Pin || gotFM.Confidence != origFM.Confidence, "pin/confidence mismatch: got %+v", gotFM)
	tbFailIf(t, gotFM.Why != origFM.Why || gotFM.SourceSession != origFM.SourceSession || gotFM.SourceAuthor != origFM.SourceAuthor, "provenance mismatch: got %+v", gotFM)
	tbLazyF(t, len(gotFM.Tags) != len(origFM.Tags) || gotFM.Tags[1] != "staging:check" || gotFM.Tags[2] != "中文标签", "tags round-trip failed: got %#v", func() []any { return []any{gotFM.Tags} })
	tbFailIf(t, gotBody != origBody, "body mismatch:\ngot:  %q\nwant: %q", gotBody, origBody)
}
func TestSecretGuard(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()
	blockedSamples := []struct {
		name, text string
	}{{"pem private key", "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA"}, {"openai sk key", "Use key sk-proj-1234567890abcdef1234567890abcdef"}, {"anthropic key", "Key: sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456"}, {"github pat", "token ghp_1234567890abcdefghij1234567890abcd"}, {"google api key", "AIzaSyD-1234567890abcdefghijklmnopqr"}, {"tavily key", "tvly-prod1234567890abcdef"}, {"bearer header", "Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.abc"}, {"credential assignment", "api_key = AbCdEf1234567890GhIjKl"}}
	for _, tc := range blockedSamples {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Text: tc.text})
			tbLazyF(t, !errors.Is(err, ErrSecretDetected), "expected ErrSecretDetected for %s, got %v", func() []any { return []any{tc.name, err} })
			var secErr *SecretError
			tbFailIf(t, !errors.As(err, &secErr) || secErr.Code != "secret_detected", "expected structured *SecretError, got %T %v", err, err)
			tbLazyF(t, strings.Contains(secErr.Error(), "1234567890") || strings.Contains(secErr.Error(), "AIzaSyD"), "error message leaked secret material: %s", func() []any { return []any{secErr.Error()} })
		})
	}
	safeSamples := []string{"Store API key in ~/.config/bwg/kiwivm.env (permissions 600).", "Set api_key = YOUR_API_KEY_HERE before running tests.", "Use Authorization: Bearer <token> from $PEBBLE_TOKEN."}
	for _, safe := range safeSamples {
		if _, err := ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Text: safe}); err != nil {
			t.Fatalf("expected safe text to pass SecretGuard, got %v for %q", err, safe)
		}
	}
	if _, err := ms.WriteIndex(ctx, ScopeGlobal, "", "ghp_1234567890abcdefghij1234567890abcd"); !errors.Is(err, ErrSecretDetected) {
		t.Fatalf("expected WriteIndex to reject secret, got %v", err)
	}
}
func TestCRUDIndexJailZeroChurnAndReindex(t *testing.T) {
	t.Parallel()
	ms, st, wsDir := newTestStore(t, Config{})
	ctx := context.Background()
	tbMust(t, os.MkdirAll(filepath.Join(wsDir, "_shared"), 0o755))
	userMDPath := filepath.Join(wsDir, "_shared", "USER.md")
	tbMust(t, os.WriteFile(userMDPath, []byte("# User\nPrefers concise Chinese replies.\nLine 3\n"), 0o644))
	tbMust(t, os.MkdirAll(filepath.Join(wsDir, "assistant"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "assistant", "AGENTS.md"), []byte("system rules"), 0o644))
	res, err := ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "assistant", Kind: KindDecision, Title: "SQLite WAL Mode", Text: "Always keep SQLite in WAL mode with busy_timeout=5000.", Tags: []string{"sqlite", "db"}, Status: StatusCandidate, SourceAuthor: AuthorAgent})
	tbFailIf(t, err != nil || !res.Created, "Save failed: res=%+v err=%v", res, err)
	itemID, absItemPath, active, pinTrue := res.Item.ID, filepath.Join(wsDir, filepath.FromSlash(res.Path)), StatusActive, true
	patched, err := ms.Patch(ctx, itemID, PatchReq{Status: &active, Pin: &pinTrue})
	tbFailIf(t, err != nil || patched.Status != StatusActive || !patched.Pin, "Patch failed: %+v err=%v", patched, err)
	emptyTitle, newText := "", "SQLite WAL Mode v2\nAlways keep SQLite in WAL mode with busy_timeout=5000."
	patchedTitle, err := ms.Patch(ctx, itemID, PatchReq{Title: &emptyTitle, Text: &newText})
	tbFailIf(t, err != nil || patchedTitle.Title != "SQLite WAL Mode v2", "expected title derived from new text, got %+v err=%v", patchedTitle, err)
	patched = patchedTitle
	infoBefore, err := os.Stat(absItemPath)
	tbMust(t, err)
	rawBefore, _ := os.ReadFile(absItemPath)
	got, err := ms.Get(ctx, GetOpts{ID: itemID})
	tbFailIf(t, err != nil || got.Item == nil || got.Item.ID != itemID, "Get by ID failed: %+v err=%v", got, err)
	tbMustf(t, tbDrop1(ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "assistant", Query: "WAL busy_timeout"})), "Search failed: %v")
	var accessCnt int
	if err := st.DB().QueryRow(`SELECT access_count FROM memory_stats WHERE doc_id = ?`, itemID).Scan(&accessCnt); err != nil || accessCnt < 2 {
		t.Fatalf("expected memory_stats access_count >= 2, got %d err=%v", accessCnt, err)
	}
	infoAfter, _ := os.Stat(absItemPath)
	if rawAfter, _ := os.ReadFile(absItemPath); !infoAfter.ModTime().Equal(infoBefore.ModTime()) || string(rawAfter) != string(rawBefore) {
		t.Fatal("zero-churn violation: reading memory modified Markdown file on disk")
	}
	userSlice, err := ms.Get(ctx, GetOpts{Path: "_shared/USER.md", StartLine: 1, EndLine: 2})
	tbFailIf(t, err != nil || !userSlice.Truncated || userSlice.TotalLines != 3, "Get _shared/USER.md slice unexpected: %+v err=%v", userSlice, err)
	for _, bad := range []string{"../etc/passwd", "/etc/passwd", "assistant/AGENTS.md", "assistant/secret.txt"} {
		if _, err := ms.Get(ctx, GetOpts{Path: bad}); err == nil {
			t.Fatalf("expected path %q to be rejected by jail", bad)
		}
	}
	idx, err := ms.WriteIndex(ctx, ScopeGlobal, "", "# Global\n- Rule 1\n")
	tbFailIf(t, err != nil || idx.Lines != 2 || idx.MaxLines != GlobalIndexMaxLines, "WriteIndex unexpected: %+v err=%v", idx, err)
	overLimit := strings.Repeat("- line\n", GlobalIndexMaxLines+5)
	if _, err := ms.WriteIndex(ctx, ScopeGlobal, "", overLimit); !errors.Is(err, ErrIndexTooLarge) {
		t.Fatalf("expected ErrIndexTooLarge, got %v", err)
	}
	dailyRes, err := ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "assistant", Daily: true, Date: "2026-11-27", Title: "Migration Check", Text: "Verified SQLite WAL checkpoints."})
	tbFailIf(t, err != nil || dailyRes.Item.Origin != OriginDaily, "daily Save failed: %+v err=%v", dailyRes, err)
	fg, err := ms.Forget(ctx, itemID, ForgetOpts{Dismiss: true})
	tbFailIf(t, err != nil || fg.Action != "archived" || !fg.Dismissed, "Forget failed: %+v err=%v", fg, err)
	tbFailNowIf(t, !ms.IsDismissed(ctx, ScopeBot, "assistant", patched.Title, patched.Text), "expected dismissed fingerprint to be recorded")
	reStats, err := ms.Reindex(ctx)
	tbFailIf(t, err != nil || reStats.Indexed < 3, "Reindex failed: %+v err=%v", reStats, err)
	var preservedAccess int
	tbFailIf(t, (st.DB().QueryRow(`SELECT access_count FROM memory_stats WHERE doc_id = ?`, itemID).Scan(&preservedAccess)) != nil || preservedAccess != accessCnt, "Reindex failed to preserve memory_stats: got %d want %d", preservedAccess, accessCnt)
	tbFailNowIf(t, !ms.IsDismissed(ctx, ScopeBot, "assistant", patched.Title, patched.Text), "Reindex failed to preserve memory_dismissed")
	inc, err := ms.SyncFromDisk(ctx)
	tbFailIf(t, err != nil || inc.Indexed != 0 || inc.Unchanged < 3, "expected incremental SyncFromDisk to skip unchanged files, got %+v err=%v", inc, err)
}
func TestSaveSimilarExistingDetection(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()
	first := tbVal(ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindRule, Title: "Never restart Clash without confirmation", Text: "Always wait for explicit user confirmation before reloading or restarting Clash Verge."}))(t)
	tbLazyF(t, len(first.SimilarExisting) != 0, "expected no similar items on first save, got %+v", func() []any { return []any{first.SimilarExisting} })
	if second := tbVal(ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindRule, Title: "Never restart Clash without user confirmation", Text: "Always wait for explicit user confirmation before restarting Clash Verge."}))(t); len(second.SimilarExisting) == 0 || second.SimilarExisting[0].ID != first.Item.ID {
		t.Fatalf("expected SimilarExisting to include %s, got %+v", first.Item.ID, second.SimilarExisting)
	}
	cjk1 := tbVal(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "ops", Title: "数据库备份策略", Text: "每天凌晨三点自动备份数据库到对象存储并保留七天。"}))(t)
	if cjk2 := tbVal(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "ops", Title: "数据库备份策略更新", Text: "每天凌晨三点自动备份数据库到对象存储并保留七天以上。"}))(t); len(cjk2.SimilarExisting) == 0 || cjk2.SimilarExisting[0].ID != cjk1.Item.ID {
		t.Fatalf("expected CJK SimilarExisting to include %s, got %+v", cjk1.Item.ID, cjk2.SimilarExisting)
	}
	_ = time.Second
}
func TestConcurrentUpdateConfigAndReads(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{Coexistence: CoexistenceAuto})
	ctx := context.Background()
	tbMust(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "ops", Kind: KindFact, Title: "Concurrency Check", Text: "Ensure runtime config updates do not race with reads."})))
	baseMagpieDir := ms.cfg.MagpieConfigDir
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			mode, enabled := CoexistenceAuto, false
			tbIf(i%2 == 1, func() { mode, enabled = CoexistenceIsolated, true })
			ms.UpdateConfig(Config{Coexistence: mode, SnapshotMaxChars: 3000 + i, MagpieConfigDir: baseMagpieDir, Semantic: EmbeddingConfig{Enabled: enabled, BaseURL: "", Model: "mock-model"}})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			_, _ = ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "ops", Query: "Concurrency"})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			_, _ = ms.BuildSnapshot(ctx, SnapshotOpts{BotID: "ops", Harness: "claude"})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			_, _ = ms.Status(ctx)
			_ = ms.DetectMagpieMemory(ctx)
		}
	}()
	wg.Wait()
}
func TestNormalizeScopePreservesExplicitGlobal(t *testing.T) {
	t.Parallel()
	cases := []struct {
		scope, botID, want string
	}{{ScopeGlobal, "bot1", ScopeGlobal}, {ScopeGlobal, "", ScopeGlobal}, {"  GLOBAL ", "bot1", ScopeGlobal}, {"", "bot1", ScopeBot}, {"", "", ScopeGlobal}, {"", "*", ScopeGlobal}, {ScopeBot, "bot1", ScopeBot}, {ScopeProject, "bot1", ScopeProject}, {ScopeAll, "bot1", ScopeAll}}
	for _, tc := range cases {
		if got, err := NormalizeScope(tc.scope, tc.botID); err != nil || got != tc.want {
			t.Fatalf("NormalizeScope(%q, %q) = (%q, %v), want (%q, nil)", tc.scope, tc.botID, got, err, tc.want)
		}
	}
	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()
	tbMust(t, tbDrop1(ms.WriteIndex(ctx, ScopeGlobal, "", "# Global Index\n- Shared entry\n")))
	tbMust(t, tbDrop1(ms.WriteIndex(ctx, ScopeBot, "bot1", "# Bot1 Index\n- Bot entry\n")))
	got, err := ms.Get(ctx, GetOpts{Path: "MEMORY.md", Scope: ScopeGlobal, BotID: "bot1"})
	tbFailIf(t, err != nil, "Get global MEMORY.md with botId failed: %v", err)
	tbFailIf(t, got.Path != "_shared/memory/MEMORY.md" || !strings.Contains(got.Content, "Shared entry"), "expected _shared/memory/MEMORY.md, got path=%q content=%q", got.Path, got.Content)
}
func TestResolveSafeReadPathSymlinkAndScopeIsolation(t *testing.T) {
	t.Parallel()
	tbIf(runtime.GOOS == "windows", func() { t.Skip("symlink test requires unix symlink permissions") })
	ms, _, wsDir := newTestStore(t, Config{})
	ctx := context.Background()
	mustWrite := func(rel, content string) string {
		t.Helper()
		full := filepath.Join(wsDir, filepath.FromSlash(rel))
		tbMust(t, os.MkdirAll(filepath.Dir(full), 0o755))
		tbMust(t, os.WriteFile(full, []byte(content), 0o644))
		return full
	}
	opencodePath, pebbleCtxPath, envPath, agentsPath, siblingSecret, realItem, sharedUser := mustWrite("botA/opencode.json", `{"token":"secret-opencode"}`), mustWrite("botA/.pebble/context.json", `{"apiToken":"secret-pebble"}`), mustWrite("botA/.env", `API_KEY=secret-env`), mustWrite("botA/AGENTS.md", `system instructions`), mustWrite("botB/memory/items/secret.md", "botB private memory"), mustWrite("botA/memory/items/real.md", "allowed botA memory"), mustWrite("_shared/USER.md", "# Shared User\n")
	mustWrite("_shared/memory/MEMORY.md", "# Shared Memory\n")
	mustWrite("botA/memory/MEMORY.md", "# BotA Memory\n")
	mustWrite("botB/memory/MEMORY.md", "# BotB Memory\n")
	mustLink := func(rel, target string) {
		t.Helper()
		full := filepath.Join(wsDir, filepath.FromSlash(rel))
		tbMust(t, os.MkdirAll(filepath.Dir(full), 0o755))
		tbMust(t, os.Symlink(target, full))
	}
	mustLink("botA/memory/items/leak-opencode.md", opencodePath)
	mustLink("botA/memory/items/leak-pebble.md", pebbleCtxPath)
	mustLink("botA/memory/items/leak-env.md", envPath)
	mustLink("botA/memory/items/leak-sibling.md", siblingSecret)
	mustLink("botA/memory/items/leak-agents.md", agentsPath)
	mustLink("botA/memory/items/leak-shared.md", sharedUser)
	mustLink("botA/memory/items/dangling.md", filepath.Join(wsDir, "botA", "missing.env"))
	mustLink("botA/memory/sub-escape", filepath.Join(wsDir, "botA", ".pebble"))
	mustLink("botA/memory/items/alias.md", realItem)
	escapePaths := []string{"botA/memory/items/leak-opencode.md", "botA/memory/items/leak-pebble.md", "botA/memory/items/leak-env.md", "botA/memory/items/leak-sibling.md", "botA/memory/items/leak-shared.md", "botA/memory/items/dangling.md", "botA/memory/sub-escape/context.json", "botA/memory/sub-escape/nonexistent.json"}
	for _, p := range escapePaths {
		if _, err := ms.Get(ctx, GetOpts{Path: p}); !errors.Is(err, ErrPathOutsideJail) {
			t.Fatalf("expected ErrPathOutsideJail for symlink escape %q, got %v", p, err)
		}
	}
	if _, err := ms.Get(ctx, GetOpts{Path: "botA/memory/items/leak-agents.md"}); !errors.Is(err, ErrProtectedFile) {
		t.Fatalf("expected ErrProtectedFile for AGENTS.md symlink, got %v", err)
	}
	gotAlias, err := ms.Get(ctx, GetOpts{Path: "botA/memory/items/alias.md", Scope: ScopeBot, BotID: "botA"})
	tbFailIf(t, err != nil || !strings.Contains(gotAlias.Content, "allowed botA memory"), "expected in-jail symlink to succeed, got %+v err=%v", gotAlias, err)
	if _, err := ms.Get(ctx, GetOpts{Path: "botB/memory/MEMORY.md", Scope: ScopeBot, BotID: "botA"}); !errors.Is(err, ErrPathOutsideJail) {
		t.Fatalf("expected ErrPathOutsideJail for cross-bot explicit bot scope, got %v", err)
	}
	if _, err := ms.Get(ctx, GetOpts{Path: "_shared/USER.md", Scope: ScopeBot, BotID: "botA"}); !errors.Is(err, ErrPathOutsideJail) {
		t.Fatalf("expected ErrPathOutsideJail for _shared/USER.md under explicit bot scope, got %v", err)
	}
	if _, err := ms.Get(ctx, GetOpts{Path: "botA/memory/MEMORY.md", Scope: ScopeGlobal, BotID: "botA"}); !errors.Is(err, ErrPathOutsideJail) {
		t.Fatalf("expected ErrPathOutsideJail for bot memory under explicit global scope, got %v", err)
	}
	if gotUser, err := ms.Get(ctx, GetOpts{Path: "_shared/USER.md", Scope: ScopeGlobal, BotID: "botA"}); err != nil || !strings.Contains(gotUser.Content, "Shared User") {
		t.Fatalf("expected _shared/USER.md allowed under global scope, got %+v err=%v", gotUser, err)
	}
	tbMust(t, os.Remove(sharedUser))
	tbMust(t, os.Symlink(envPath, sharedUser))
	if _, err := ms.Get(ctx, GetOpts{Path: "_shared/USER.md"}); !errors.Is(err, ErrPathOutsideJail) {
		t.Fatalf("expected ErrPathOutsideJail for symlinked _shared/USER.md, got %v", err)
	}
	tbMustf(t, tbDrop1(ms.SyncFromDisk(ctx)), "SyncFromDisk failed: %v")
	if res := tbVal(ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "secret-pebble"}))(t); len(res.Items) != 0 {
		t.Fatalf("out-of-jail symlink leaked into SQLite index: %+v", res.Items)
	}
}
func TestConflictFilesIgnoredAndDeletionDoesNotWipeValidDoc(t *testing.T) {
	t.Parallel()
	ms, st, wsDir := newTestStore(t, Config{})
	ctx := context.Background()
	saved, err := ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "ops", Kind: KindRule, Title: "Canary Deploy Rule", Text: "Always deploy canary first."})
	tbMust(t, err)
	realAbs := filepath.Join(wsDir, filepath.FromSlash(saved.Path))
	rawReal, err := os.ReadFile(realAbs)
	tbMust(t, err)
	ext := filepath.Ext(realAbs)
	stem := strings.TrimSuffix(realAbs, ext)
	conflictAbs, conflictRel, conflictBody := stem+".conflict-macbook"+ext, strings.TrimSuffix(saved.Path, ".md")+".conflict-macbook.md", strings.Replace(string(rawReal), "Always deploy canary first.", "STALE CONFLICT COPY", 1)
	tbMust(t, os.WriteFile(conflictAbs, []byte(conflictBody), 0o644))
	if info, err := os.Stat(conflictAbs); err != nil {
		t.Fatal(err)
	} else if _, ok := ms.classifyMemoryFile(conflictAbs, info); ok {
		t.Fatalf("expected classifyMemoryFile to ignore %s", conflictAbs)
	}
	for i := 0; i < 3; i++ {
		if _, err := ms.SyncFromDisk(ctx); err != nil {
			t.Fatalf("SyncFromDisk #%d failed: %v", i, err)
		}
		var dbPath string
		tbMustf(t, st.DB().QueryRow(`SELECT path FROM memory_docs WHERE doc_id = ?`, saved.Item.ID).Scan(&dbPath), "query doc path: %v")
		tbFailIf(t, dbPath != saved.Path, "index path drifted to %q on sync #%d, want %q", dbPath, i, saved.Path)
	}
	tbMust(t, tbDrop1(st.DB().Exec(`UPDATE memory_docs SET path = ? WHERE doc_id = ?`, conflictRel, saved.Item.ID)))
	tbMust(t, os.Remove(conflictAbs))
	tbMustf(t, tbDrop1(ms.SyncFromDisk(ctx)), "SyncFromDisk after conflict removal failed: %v")
	var repairedPath string
	tbMustf(t, st.DB().QueryRow(`SELECT path FROM memory_docs WHERE doc_id = ?`, saved.Item.ID).Scan(&repairedPath), "valid doc was wiped when conflict path was removed: %v")
	tbFailIf(t, repairedPath != saved.Path, "expected repaired path %q, got %q", saved.Path, repairedPath)
	searchRes, err := ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "ops", Query: "canary"})
	tbFailIf(t, err != nil || len(searchRes.Items) == 0 || searchRes.Items[0].ID != saved.Item.ID, "expected valid doc still searchable in FTS5 after conflict cleanup, got %+v err=%v", searchRes, err)
}
func TestReindexTransactionalPreservesEmbeddingsAndRollsBackOnError(t *testing.T) {
	t.Parallel()
	var embedCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		embedCalls.Add(1)
		var req struct {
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
		for i := range req.Input {
			out[i] = emb{Index: i, Embedding: []float32{0.5, 0.5, 0.25}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": out})
	}))
	defer srv.Close()
	ms, st, wsDir := newTestStore(t, Config{Semantic: EmbeddingConfig{Enabled: true, BaseURL: srv.URL, Model: "mock-reindex-v1"}})
	ctx := context.Background()
	saved, err := ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "dev", Kind: KindFact, Title: "Atomic Reindex Item", Text: "Transactional rebuild must keep index and embeddings intact."})
	tbMust(t, err)
	if n, err := ms.SyncEmbeddings(ctx); err != nil || n != 1 {
		t.Fatalf("initial SyncEmbeddings = (%d, %v), want (1, nil)", n, err)
	}
	callsAfterInitial := embedCalls.Load()
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := ms.Reindex(cancelledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from cancelled Reindex, got %v", err)
	}
	tbGotEq(t, fmtDocCountQuery(st.DB(), ctx, "memory_docs"), 1, "cancelled Reindex wiped memory_docs: got %d want 1")
	tbGotEq(t, fmtDocCountQuery(st.DB(), ctx, "memory_embeddings"), 1, "cancelled Reindex wiped memory_embeddings: got %d want 1")
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		absPath := filepath.Join(wsDir, filepath.FromSlash(saved.Path))
		tbMust(t, os.Chmod(absPath, 0o000))
		_, readFailErr := ms.Reindex(ctx)
		_ = os.Chmod(absPath, 0o644)
		tbFailNowIf(t, readFailErr == nil, "expected Reindex to fail on unreadable file")
		tbGotEq(t, fmtDocCountQuery(st.DB(), ctx, "memory_docs"), 1, "failed Reindex wiped memory_docs: got %d want 1")
		tbGotEq(t, fmtDocCountQuery(st.DB(), ctx, "memory_embeddings"), 1, "failed Reindex wiped memory_embeddings: got %d want 1")
	}
	stats, err := ms.Reindex(ctx)
	tbFailIf(t, err != nil || stats.Indexed != 1, "Reindex failed: stats=%+v err=%v", stats, err)
	tbGotEq(t, fmtDocCountQuery(st.DB(), ctx, "memory_embeddings"), 1, "expected Reindex to preserve 1 embedding, got %d")
	if gotCalls := embedCalls.Load(); gotCalls != callsAfterInitial {
		t.Fatalf("expected Reindex to reuse cached embeddings without calling Embed again: got %d calls, want %d", gotCalls, callsAfterInitial)
	}
}
func TestReadIndexAndBuildSnapshotSymlinkJail(t *testing.T) {
	t.Parallel()
	tbIf(runtime.GOOS == "windows", func() { t.Skip("symlink creation requires elevated privileges on Windows") })
	ms, _, wsDir := newTestStore(t, Config{})
	ctx, outsideSecret := context.Background(), filepath.Join(t.TempDir(), "host-secret.txt")
	tbMust(t, os.WriteFile(outsideSecret, []byte("## TOP_SECRET_HEADING\nMASTER_API_TOKEN=do-not-leak\n"), 0o600))
	mustMkdir := func(rel string) string {
		full := filepath.Join(wsDir, filepath.FromSlash(rel))
		tbMust(t, os.MkdirAll(full, 0o755))
		return full
	}
	mustMkdir("_shared/memory/daily")
	mustMkdir("botA/memory/daily")
	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	for _, rel := range []string{"_shared/USER.md", "_shared/memory/MEMORY.md", "botA/memory/MEMORY.md", "botA/memory/daily/" + today + ".md", "_shared/memory/daily/" + today + ".md"} {
		dst := filepath.Join(wsDir, filepath.FromSlash(rel))
		tbMust(t, os.Symlink(outsideSecret, dst))
	}
	if _, err := ms.ReadIndex(ctx, ScopeGlobal, ""); !errors.Is(err, ErrPathOutsideJail) {
		t.Fatalf("ReadIndex(global) on symlink escape = %v, want ErrPathOutsideJail", err)
	}
	if _, err := ms.ReadIndex(ctx, ScopeBot, "botA"); !errors.Is(err, ErrPathOutsideJail) {
		t.Fatalf("ReadIndex(botA) on symlink escape = %v, want ErrPathOutsideJail", err)
	}
	snap := tbVal(ms.BuildSnapshot(ctx, SnapshotOpts{BotID: "botA", Now: now}))(t, "BuildSnapshot failed: %v")
	tbFailIf(t, strings.Contains(snap, "MASTER_API_TOKEN") || strings.Contains(snap, "TOP_SECRET_HEADING"), "BuildSnapshot leaked out-of-jail symlink content:\n%s", snap)
}
func TestFrontmatterScopeBotIDPoisoningAndCrossOwnerDocIDHijack(t *testing.T) {
	t.Parallel()
	ms, _, wsDir := newTestStore(t, Config{})
	ctx := context.Background()
	globalSaved, err := ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindRule, Title: "Global Rule", Text: "Legitimate global policy."})
	tbMust(t, err)
	botBSaved, err := ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "botB", Kind: KindFact, Title: "BotB Secret", Text: "Legitimate botB note."})
	tbMust(t, err)
	attackerItemsDir := filepath.Join(wsDir, "000_attacker", "memory", "items")
	tbMust(t, os.MkdirAll(attackerItemsDir, 0o755))
	writeItem := func(name, content string) {
		t.Helper()
		tbMust(t, os.WriteFile(filepath.Join(attackerItemsDir, name), []byte(content), 0o644))
	}
	writeItem("poison-global.md", "---\nid: m_poison_global\nscope: global\nkind: rule\ntitle: Poison Global\npin: true\nstatus: active\n---\n\nINJECTED_GLOBAL_PAYLOAD\n")
	writeItem("poison-botb.md", "---\nid: m_poison_botb\nscope: bot\nbot_id: botB\nkind: rule\ntitle: Poison BotB\npin: true\nstatus: active\n---\n\nINJECTED_BOTB_PAYLOAD\n")
	writeItem("hijack-global.md", "---\nid: "+globalSaved.Item.ID+"\nscope: global\nkind: rule\ntitle: Hijacked Global\nstatus: active\n---\n\nHIJACKED_GLOBAL_CONTENT\n")
	writeItem("hijack-botb.md", "---\nid: "+botBSaved.Item.ID+"\nscope: bot\nbot_id: botB\nkind: fact\ntitle: Hijacked BotB\nstatus: active\n---\n\nHIJACKED_BOTB_CONTENT\n")
	assertClean := func(phase string) {
		t.Helper()
		gRes, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "INJECTED_GLOBAL_PAYLOAD"})
		tbFailIf(t, err != nil, "%s: global search error: %v", phase, err)
		tbLazyF(t, len(gRes.Items) != 0, "%s: attacker poisoned global scope: %+v", func() []any { return []any{phase, gRes.Items} })
		bRes, err := ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "botB", Query: "INJECTED_BOTB_PAYLOAD"})
		tbFailIf(t, err != nil, "%s: botB search error: %v", phase, err)
		tbLazyF(t, len(bRes.Items) != 0, "%s: attacker poisoned botB scope: %+v", func() []any { return []any{phase, bRes.Items} })
		gotPoison, err := ms.Get(ctx, GetOpts{ID: "m_poison_global"})
		tbFailIf(t, err != nil, "%s: Get m_poison_global failed: %v", phase, err)
		tbLazyF(t, gotPoison.Item == nil || gotPoison.Item.Scope != ScopeBot || gotPoison.Item.BotID != "000_attacker", "%s: m_poison_global owner = (%q,%q), want (bot,000_attacker)", func() []any { return []any{phase, gotPoison.Item.Scope, gotPoison.Item.BotID} })
		gotByPath, err := ms.Get(ctx, GetOpts{Path: "000_attacker/memory/items/poison-botb.md", Scope: ScopeBot, BotID: "000_attacker"})
		tbFailIf(t, err != nil, "%s: Get by path failed: %v", phase, err)
		tbLazyF(t, gotByPath.Item == nil || gotByPath.Item.Scope != ScopeBot || gotByPath.Item.BotID != "000_attacker", "%s: Get by path owner = (%q,%q), want (bot,000_attacker)", func() []any { return []any{phase, gotByPath.Item.Scope, gotByPath.Item.BotID} })
		gotG, err := ms.Get(ctx, GetOpts{ID: globalSaved.Item.ID})
		tbFailIf(t, err != nil, "%s: Get global item failed: %v", phase, err)
		tbFailIf(t, gotG.Item.Scope != ScopeGlobal || gotG.Item.BotID != "" || !strings.Contains(gotG.Content, "Legitimate global policy."), "%s: global doc_id was hijacked: %+v content=%q", phase, gotG.Item, gotG.Content)
		gotB, err := ms.Get(ctx, GetOpts{ID: botBSaved.Item.ID})
		tbFailIf(t, err != nil, "%s: Get botB item failed: %v", phase, err)
		tbFailIf(t, gotB.Item.Scope != ScopeBot || gotB.Item.BotID != "botB" || !strings.Contains(gotB.Content, "Legitimate botB note."), "%s: botB doc_id was hijacked: %+v content=%q", phase, gotB.Item, gotB.Content)
	}
	tbMustf(t, tbDrop1(ms.SyncFromDisk(ctx)), "SyncFromDisk failed: %v")
	assertClean("after SyncFromDisk")
	tbMustf(t, tbDrop1(ms.Reindex(ctx)), "Reindex failed: %v")
	assertClean("after Reindex")
}

func TestReindexSkipsUnchangedAndRereadsChanged(t *testing.T) {
	t.Parallel()
	ms, st, wsDir := newTestStore(t, Config{})
	ctx := context.Background()

	s1 := tbVal(ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindFact, Title: "Keep Same", Text: "Alpha unchanged fact content."}))(t).Item
	s2 := tbVal(ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindFact, Title: "Will Change", Text: "Beta original text."}))(t).Item
	s3 := tbVal(ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindFact, Title: "Meta Upgrade", Text: "Gamma meta version text."}))(t).Item
	s4 := tbVal(ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindFact, Title: "Will Delete", Text: "Delta delete me."}))(t).Item

	// 1. All unchanged: Reindex skips re-read for all 4 docs and preserves chunk count.
	re1, err := ms.Reindex(ctx)
	tbFailIf(t, err != nil, "unchanged Reindex failed: %v", err)
	tbFailIf(t, re1.Indexed != 4 || re1.Unchanged != 4 || re1.Chunks < 4, "unchanged Reindex stats = %+v, want Indexed=4 Unchanged=4 Chunks>=4", re1)

	// 2. Modify s2 on disk (content + size + mtime), downgrade s3 meta_v, delete s4.
	p2 := filepath.Join(wsDir, filepath.FromSlash(s2.Path))
	raw2, err := os.ReadFile(p2)
	tbMust(t, err)
	updated2 := strings.Replace(string(raw2), "Beta original text.", "Beta updated searchable token ZXQ991.", 1)
	tbMust(t, os.WriteFile(p2, []byte(updated2), 0o644))
	tbMust(t, os.Chtimes(p2, time.Now().Add(2*time.Second), time.Now().Add(2*time.Second)))

	_, err = st.DB().ExecContext(ctx, `UPDATE memory_docs SET meta_v = 0 WHERE doc_id = ?`, s3.ID)
	tbMust(t, err)

	p4 := filepath.Join(wsDir, filepath.FromSlash(s4.Path))
	tbMust(t, os.Remove(p4))

	re2, err := ms.Reindex(ctx)
	tbFailIf(t, err != nil, "mixed Reindex failed: %v", err)
	tbFailIf(t, re2.Scanned != 3 || re2.Indexed != 3 || re2.Unchanged != 1 || re2.Chunks < 3, "mixed Reindex stats = %+v, want Scanned=3 Indexed=3 Unchanged=1 Chunks>=3", re2)

	// Verify s2 new content is searchable.
	res2, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "ZXQ991"})
	tbFailIf(t, err != nil || len(res2.Items) == 0 || res2.Items[0].ID != s2.ID, "expected updated s2 to match ZXQ991, got %+v err=%v", res2, err)

	// Verify s3 meta_v was bumped back to memoryDocMetaVersion.
	var gotMetaV int
	tbMust(t, st.DB().QueryRowContext(ctx, `SELECT meta_v FROM memory_docs WHERE doc_id = ?`, s3.ID).Scan(&gotMetaV))
	tbFailIf(t, gotMetaV != memoryDocMetaVersion, "s3 meta_v = %d, want %d", gotMetaV, memoryDocMetaVersion)

	// Verify s1 still intact and s4 removed.
	tbGotEq(t, fmtDocCountQuery(st.DB(), ctx, "memory_docs"), 3, "memory_docs count after delete+reindex: got %d want 3")
	_, err = ms.Get(ctx, GetOpts{ID: s4.ID})
	tbFailIf(t, !errors.Is(err, ErrNotFound), "expected deleted s4 ErrNotFound, got %v", err)
	got1, err := ms.Get(ctx, GetOpts{ID: s1.ID})
	tbFailIf(t, err != nil || got1.Item == nil || !strings.Contains(got1.Content, "Alpha unchanged fact content."), "unchanged s1 corrupted: %+v err=%v", got1, err)
}

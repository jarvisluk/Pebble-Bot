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
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := state.NewStore("")
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if cfg.MagpieConfigDir == "" {
		cfg.MagpieConfigDir = filepath.Join(t.TempDir(), "nonexistent-magpie")
	}
	ms, err := NewStore(wsDir, st, cfg)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { ms.Close() })
	return ms, st, wsDir
}

func TestFrontmatterRoundTrip(t *testing.T) {
	t.Parallel()
	origFM := Frontmatter{
		ID:            "mem_abcd1234",
		Scope:         ScopeBot,
		BotID:         "ops-bot",
		Kind:          KindRule,
		Title:         `Deploy rule: never skip "staging" #1`,
		Status:        StatusActive,
		Confidence:    0.95,
		Pin:           true,
		Tags:          []string{"deploy", "staging:check", "中文标签"},
		CreatedAt:     "2026-11-27T08:00:00Z",
		UpdatedAt:     "2026-11-27T09:30:00Z",
		ValidFrom:     "2026-11-27T08:00:00Z",
		ValidUntil:    "",
		SupersededBy:  "",
		SourceSession: "ses_123",
		SourceAuthor:  AuthorUser,
		Why:           "User requested during incident review: avoid outage",
	}
	origBody := "Line one.\n\n## Details\n- Always run canary first.\n- Keep rollback scripts ready."

	rendered := RenderMarkdownItem(origFM, origBody)
	gotFM, gotBody, hasFM := ParseMarkdownItem(rendered)
	if !hasFM {
		t.Fatal("expected frontmatter to be detected")
	}
	if gotFM.ID != origFM.ID || gotFM.Scope != origFM.Scope || gotFM.BotID != origFM.BotID {
		t.Fatalf("identity mismatch: got %+v", gotFM)
	}
	if gotFM.Kind != origFM.Kind || gotFM.Title != origFM.Title || gotFM.Status != origFM.Status {
		t.Fatalf("metadata mismatch: got %+v", gotFM)
	}
	if gotFM.Pin != origFM.Pin || gotFM.Confidence != origFM.Confidence {
		t.Fatalf("pin/confidence mismatch: got %+v", gotFM)
	}
	if gotFM.Why != origFM.Why || gotFM.SourceSession != origFM.SourceSession || gotFM.SourceAuthor != origFM.SourceAuthor {
		t.Fatalf("provenance mismatch: got %+v", gotFM)
	}
	if len(gotFM.Tags) != len(origFM.Tags) || gotFM.Tags[1] != "staging:check" || gotFM.Tags[2] != "中文标签" {
		t.Fatalf("tags round-trip failed: got %#v", gotFM.Tags)
	}
	if gotBody != origBody {
		t.Fatalf("body mismatch:\ngot:  %q\nwant: %q", gotBody, origBody)
	}
}

func TestSecretGuard(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()

	blockedSamples := []struct {
		name string
		text string
	}{
		{"pem private key", "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA"},
		{"openai sk key", "Use key sk-proj-1234567890abcdef1234567890abcdef"},
		{"anthropic key", "Key: sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456"},
		{"github pat", "token ghp_1234567890abcdefghij1234567890abcd"},
		{"google api key", "AIzaSyD-1234567890abcdefghijklmnopqr"},
		{"tavily key", "tvly-prod1234567890abcdef"},
		{"bearer header", "Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.abc"},
		{"credential assignment", "api_key = AbCdEf1234567890GhIjKl"},
	}

	for _, tc := range blockedSamples {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Text: tc.text})
			if !errors.Is(err, ErrSecretDetected) {
				t.Fatalf("expected ErrSecretDetected for %s, got %v", tc.name, err)
			}
			var secErr *SecretError
			if !errors.As(err, &secErr) || secErr.Code != "secret_detected" {
				t.Fatalf("expected structured *SecretError, got %T %v", err, err)
			}
			if strings.Contains(secErr.Error(), "1234567890") || strings.Contains(secErr.Error(), "AIzaSyD") {
				t.Fatalf("error message leaked secret material: %s", secErr.Error())
			}
		})
	}

	safeSamples := []string{
		"Store API key in ~/.config/bwg/kiwivm.env (permissions 600).",
		"Set api_key = YOUR_API_KEY_HERE before running tests.",
		"Use Authorization: Bearer <token> from $PEBBLE_TOKEN.",
	}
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

	if err := os.MkdirAll(filepath.Join(wsDir, "_shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	userMDPath := filepath.Join(wsDir, "_shared", "USER.md")
	if err := os.WriteFile(userMDPath, []byte("# User\nPrefers concise Chinese replies.\nLine 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(wsDir, "assistant"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "assistant", "AGENTS.md"), []byte("system rules"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := ms.Save(ctx, SaveReq{
		Scope:        ScopeBot,
		BotID:        "assistant",
		Kind:         KindDecision,
		Title:        "SQLite WAL Mode",
		Text:         "Always keep SQLite in WAL mode with busy_timeout=5000.",
		Tags:         []string{"sqlite", "db"},
		Status:       StatusCandidate,
		SourceAuthor: AuthorAgent,
	})
	if err != nil || !res.Created {
		t.Fatalf("Save failed: res=%+v err=%v", res, err)
	}
	itemID := res.Item.ID
	absItemPath := filepath.Join(wsDir, filepath.FromSlash(res.Path))

	active := StatusActive
	pinTrue := true
	patched, err := ms.Patch(ctx, itemID, PatchReq{Status: &active, Pin: &pinTrue})
	if err != nil || patched.Status != StatusActive || !patched.Pin {
		t.Fatalf("Patch failed: %+v err=%v", patched, err)
	}

	emptyTitle := ""
	newText := "SQLite WAL Mode v2\nAlways keep SQLite in WAL mode with busy_timeout=5000."
	patchedTitle, err := ms.Patch(ctx, itemID, PatchReq{Title: &emptyTitle, Text: &newText})
	if err != nil || patchedTitle.Title != "SQLite WAL Mode v2" {
		t.Fatalf("expected title derived from new text, got %+v err=%v", patchedTitle, err)
	}
	patched = patchedTitle

	infoBefore, err := os.Stat(absItemPath)
	if err != nil {
		t.Fatal(err)
	}
	rawBefore, _ := os.ReadFile(absItemPath)

	got, err := ms.Get(ctx, GetOpts{ID: itemID})
	if err != nil || got.Item == nil || got.Item.ID != itemID {
		t.Fatalf("Get by ID failed: %+v err=%v", got, err)
	}
	if _, err := ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "assistant", Query: "WAL busy_timeout"}); err != nil {
		t.Fatalf("Search failed: %v", err)
	}

	var accessCnt int
	if err := st.DB().QueryRow(`SELECT access_count FROM memory_stats WHERE doc_id = ?`, itemID).Scan(&accessCnt); err != nil || accessCnt < 2 {
		t.Fatalf("expected memory_stats access_count >= 2, got %d err=%v", accessCnt, err)
	}
	infoAfter, _ := os.Stat(absItemPath)
	rawAfter, _ := os.ReadFile(absItemPath)
	if !infoAfter.ModTime().Equal(infoBefore.ModTime()) || string(rawAfter) != string(rawBefore) {
		t.Fatal("zero-churn violation: reading memory modified Markdown file on disk")
	}

	userSlice, err := ms.Get(ctx, GetOpts{Path: "_shared/USER.md", StartLine: 1, EndLine: 2})
	if err != nil || !userSlice.Truncated || userSlice.TotalLines != 3 {
		t.Fatalf("Get _shared/USER.md slice unexpected: %+v err=%v", userSlice, err)
	}
	for _, bad := range []string{"../etc/passwd", "/etc/passwd", "assistant/AGENTS.md", "assistant/secret.txt"} {
		if _, err := ms.Get(ctx, GetOpts{Path: bad}); err == nil {
			t.Fatalf("expected path %q to be rejected by jail", bad)
		}
	}

	idx, err := ms.WriteIndex(ctx, ScopeGlobal, "", "# Global\n- Rule 1\n")
	if err != nil || idx.Lines != 2 || idx.MaxLines != GlobalIndexMaxLines {
		t.Fatalf("WriteIndex unexpected: %+v err=%v", idx, err)
	}
	overLimit := strings.Repeat("- line\n", GlobalIndexMaxLines+5)
	if _, err := ms.WriteIndex(ctx, ScopeGlobal, "", overLimit); !errors.Is(err, ErrIndexTooLarge) {
		t.Fatalf("expected ErrIndexTooLarge, got %v", err)
	}

	dailyRes, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "assistant", Daily: true, Date: "2026-11-27",
		Title: "Migration Check", Text: "Verified SQLite WAL checkpoints.",
	})
	if err != nil || dailyRes.Item.Origin != OriginDaily {
		t.Fatalf("daily Save failed: %+v err=%v", dailyRes, err)
	}

	fg, err := ms.Forget(ctx, itemID, ForgetOpts{Dismiss: true})
	if err != nil || fg.Action != "archived" || !fg.Dismissed {
		t.Fatalf("Forget failed: %+v err=%v", fg, err)
	}
	if !ms.IsDismissed(ctx, ScopeBot, "assistant", patched.Title, patched.Text) {
		t.Fatal("expected dismissed fingerprint to be recorded")
	}

	reStats, err := ms.Reindex(ctx)
	if err != nil || reStats.Indexed < 3 {
		t.Fatalf("Reindex failed: %+v err=%v", reStats, err)
	}
	var preservedAccess int
	if err := st.DB().QueryRow(`SELECT access_count FROM memory_stats WHERE doc_id = ?`, itemID).Scan(&preservedAccess); err != nil || preservedAccess != accessCnt {
		t.Fatalf("Reindex failed to preserve memory_stats: got %d want %d", preservedAccess, accessCnt)
	}
	if !ms.IsDismissed(ctx, ScopeBot, "assistant", patched.Title, patched.Text) {
		t.Fatal("Reindex failed to preserve memory_dismissed")
	}

	inc, err := ms.SyncFromDisk(ctx)
	if err != nil || inc.Indexed != 0 || inc.Unchanged < 3 {
		t.Fatalf("expected incremental SyncFromDisk to skip unchanged files, got %+v err=%v", inc, err)
	}
}

func TestSaveSimilarExistingDetection(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()

	first, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal,
		Kind:  KindRule,
		Title: "Never restart Clash without confirmation",
		Text:  "Always wait for explicit user confirmation before reloading or restarting Clash Verge.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.SimilarExisting) != 0 {
		t.Fatalf("expected no similar items on first save, got %+v", first.SimilarExisting)
	}

	second, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal,
		Kind:  KindRule,
		Title: "Never restart Clash without user confirmation",
		Text:  "Always wait for explicit user confirmation before restarting Clash Verge.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.SimilarExisting) == 0 || second.SimilarExisting[0].ID != first.Item.ID {
		t.Fatalf("expected SimilarExisting to include %s, got %+v", first.Item.ID, second.SimilarExisting)
	}

	cjk1, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "ops",
		Title: "数据库备份策略",
		Text:  "每天凌晨三点自动备份数据库到对象存储并保留七天。",
	})
	if err != nil {
		t.Fatal(err)
	}
	cjk2, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "ops",
		Title: "数据库备份策略更新",
		Text:  "每天凌晨三点自动备份数据库到对象存储并保留七天以上。",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cjk2.SimilarExisting) == 0 || cjk2.SimilarExisting[0].ID != cjk1.Item.ID {
		t.Fatalf("expected CJK SimilarExisting to include %s, got %+v", cjk1.Item.ID, cjk2.SimilarExisting)
	}
	_ = time.Second
}

func TestConcurrentUpdateConfigAndReads(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{Coexistence: CoexistenceAuto})
	ctx := context.Background()

	if _, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "ops", Kind: KindFact,
		Title: "Concurrency Check", Text: "Ensure runtime config updates do not race with reads.",
	}); err != nil {
		t.Fatal(err)
	}

	baseMagpieDir := ms.cfg.MagpieConfigDir
	var wg sync.WaitGroup
	wg.Add(4)

	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			mode := CoexistenceAuto
			enabled := false
			if i%2 == 1 {
				mode = CoexistenceIsolated
				enabled = true
			}
			ms.UpdateConfig(Config{
				Coexistence:      mode,
				SnapshotMaxChars: 3000 + i,
				MagpieConfigDir:  baseMagpieDir,
				Semantic: EmbeddingConfig{
					Enabled: enabled,
					BaseURL: "",
					Model:   "mock-model",
				},
			})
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
		scope string
		botID string
		want  string
	}{
		{ScopeGlobal, "bot1", ScopeGlobal},
		{ScopeGlobal, "", ScopeGlobal},
		{"  GLOBAL ", "bot1", ScopeGlobal},
		{"", "bot1", ScopeBot},
		{"", "", ScopeGlobal},
		{"", "*", ScopeGlobal},
		{ScopeBot, "bot1", ScopeBot},
		{ScopeProject, "bot1", ScopeProject},
		{ScopeAll, "bot1", ScopeAll},
	}
	for _, tc := range cases {
		got, err := NormalizeScope(tc.scope, tc.botID)
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeScope(%q, %q) = (%q, %v), want (%q, nil)", tc.scope, tc.botID, got, err, tc.want)
		}
	}

	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()
	if _, err := ms.WriteIndex(ctx, ScopeGlobal, "", "# Global Index\n- Shared entry\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.WriteIndex(ctx, ScopeBot, "bot1", "# Bot1 Index\n- Bot entry\n"); err != nil {
		t.Fatal(err)
	}
	got, err := ms.Get(ctx, GetOpts{Path: "MEMORY.md", Scope: ScopeGlobal, BotID: "bot1"})
	if err != nil {
		t.Fatalf("Get global MEMORY.md with botId failed: %v", err)
	}
	if got.Path != "_shared/memory/MEMORY.md" || !strings.Contains(got.Content, "Shared entry") {
		t.Fatalf("expected _shared/memory/MEMORY.md, got path=%q content=%q", got.Path, got.Content)
	}
}

func TestResolveSafeReadPathSymlinkAndScopeIsolation(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires unix symlink permissions")
	}

	ms, _, wsDir := newTestStore(t, Config{})
	ctx := context.Background()

	mustWrite := func(rel, content string) string {
		t.Helper()
		full := filepath.Join(wsDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return full
	}

	opencodePath := mustWrite("botA/opencode.json", `{"token":"secret-opencode"}`)
	pebbleCtxPath := mustWrite("botA/.pebble/context.json", `{"apiToken":"secret-pebble"}`)
	envPath := mustWrite("botA/.env", `API_KEY=secret-env`)
	agentsPath := mustWrite("botA/AGENTS.md", `system instructions`)
	siblingSecret := mustWrite("botB/memory/items/secret.md", "botB private memory")
	realItem := mustWrite("botA/memory/items/real.md", "allowed botA memory")
	sharedUser := mustWrite("_shared/USER.md", "# Shared User\n")
	mustWrite("_shared/memory/MEMORY.md", "# Shared Memory\n")
	mustWrite("botA/memory/MEMORY.md", "# BotA Memory\n")
	mustWrite("botB/memory/MEMORY.md", "# BotB Memory\n")

	mustLink := func(rel, target string) {
		t.Helper()
		full := filepath.Join(wsDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, full); err != nil {
			t.Fatal(err)
		}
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

	escapePaths := []string{
		"botA/memory/items/leak-opencode.md",
		"botA/memory/items/leak-pebble.md",
		"botA/memory/items/leak-env.md",
		"botA/memory/items/leak-sibling.md",
		"botA/memory/items/leak-shared.md",
		"botA/memory/items/dangling.md",
		"botA/memory/sub-escape/context.json",
		"botA/memory/sub-escape/nonexistent.json",
	}
	for _, p := range escapePaths {
		if _, err := ms.Get(ctx, GetOpts{Path: p}); !errors.Is(err, ErrPathOutsideJail) {
			t.Fatalf("expected ErrPathOutsideJail for symlink escape %q, got %v", p, err)
		}
	}
	if _, err := ms.Get(ctx, GetOpts{Path: "botA/memory/items/leak-agents.md"}); !errors.Is(err, ErrProtectedFile) {
		t.Fatalf("expected ErrProtectedFile for AGENTS.md symlink, got %v", err)
	}

	gotAlias, err := ms.Get(ctx, GetOpts{Path: "botA/memory/items/alias.md", Scope: ScopeBot, BotID: "botA"})
	if err != nil || !strings.Contains(gotAlias.Content, "allowed botA memory") {
		t.Fatalf("expected in-jail symlink to succeed, got %+v err=%v", gotAlias, err)
	}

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

	if err := os.Remove(sharedUser); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(envPath, sharedUser); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.Get(ctx, GetOpts{Path: "_shared/USER.md"}); !errors.Is(err, ErrPathOutsideJail) {
		t.Fatalf("expected ErrPathOutsideJail for symlinked _shared/USER.md, got %v", err)
	}

	if _, err := ms.SyncFromDisk(ctx); err != nil {
		t.Fatalf("SyncFromDisk failed: %v", err)
	}
	res, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "secret-pebble"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 0 {
		t.Fatalf("out-of-jail symlink leaked into SQLite index: %+v", res.Items)
	}
}

func TestConflictFilesIgnoredAndDeletionDoesNotWipeValidDoc(t *testing.T) {
	t.Parallel()
	ms, st, wsDir := newTestStore(t, Config{})
	ctx := context.Background()

	saved, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "ops", Kind: KindRule,
		Title: "Canary Deploy Rule", Text: "Always deploy canary first.",
	})
	if err != nil {
		t.Fatal(err)
	}
	realAbs := filepath.Join(wsDir, filepath.FromSlash(saved.Path))
	rawReal, err := os.ReadFile(realAbs)
	if err != nil {
		t.Fatal(err)
	}

	ext := filepath.Ext(realAbs)
	stem := strings.TrimSuffix(realAbs, ext)
	conflictAbs := stem + ".conflict-macbook" + ext
	conflictRel := strings.TrimSuffix(saved.Path, ".md") + ".conflict-macbook.md"
	conflictBody := strings.Replace(string(rawReal), "Always deploy canary first.", "STALE CONFLICT COPY", 1)
	if err := os.WriteFile(conflictAbs, []byte(conflictBody), 0o644); err != nil {
		t.Fatal(err)
	}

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
		if err := st.DB().QueryRow(`SELECT path FROM memory_docs WHERE doc_id = ?`, saved.Item.ID).Scan(&dbPath); err != nil {
			t.Fatalf("query doc path: %v", err)
		}
		if dbPath != saved.Path {
			t.Fatalf("index path drifted to %q on sync #%d, want %q", dbPath, i, saved.Path)
		}
	}

	if _, err := st.DB().Exec(`UPDATE memory_docs SET path = ? WHERE doc_id = ?`, conflictRel, saved.Item.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(conflictAbs); err != nil {
		t.Fatal(err)
	}
	if _, err := ms.SyncFromDisk(ctx); err != nil {
		t.Fatalf("SyncFromDisk after conflict removal failed: %v", err)
	}

	var repairedPath string
	if err := st.DB().QueryRow(`SELECT path FROM memory_docs WHERE doc_id = ?`, saved.Item.ID).Scan(&repairedPath); err != nil {
		t.Fatalf("valid doc was wiped when conflict path was removed: %v", err)
	}
	if repairedPath != saved.Path {
		t.Fatalf("expected repaired path %q, got %q", saved.Path, repairedPath)
	}
	searchRes, err := ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "ops", Query: "canary"})
	if err != nil || len(searchRes.Items) == 0 || searchRes.Items[0].ID != saved.Item.ID {
		t.Fatalf("expected valid doc still searchable in FTS5 after conflict cleanup, got %+v err=%v", searchRes, err)
	}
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

	ms, st, wsDir := newTestStore(t, Config{
		Semantic: EmbeddingConfig{
			Enabled: true,
			BaseURL: srv.URL,
			Model:   "mock-reindex-v1",
		},
	})
	ctx := context.Background()

	saved, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "dev", Kind: KindFact,
		Title: "Atomic Reindex Item", Text: "Transactional rebuild must keep index and embeddings intact.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := ms.SyncEmbeddings(ctx); err != nil || n != 1 {
		t.Fatalf("initial SyncEmbeddings = (%d, %v), want (1, nil)", n, err)
	}
	callsAfterInitial := embedCalls.Load()

	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := ms.Reindex(cancelledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from cancelled Reindex, got %v", err)
	}
	if docs := fmtDocCountQuery(st.DB(), ctx, "memory_docs"); docs != 1 {
		t.Fatalf("cancelled Reindex wiped memory_docs: got %d want 1", docs)
	}
	if embs := fmtDocCountQuery(st.DB(), ctx, "memory_embeddings"); embs != 1 {
		t.Fatalf("cancelled Reindex wiped memory_embeddings: got %d want 1", embs)
	}

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		absPath := filepath.Join(wsDir, filepath.FromSlash(saved.Path))
		if err := os.Chmod(absPath, 0o000); err != nil {
			t.Fatal(err)
		}
		_, readFailErr := ms.Reindex(ctx)
		_ = os.Chmod(absPath, 0o644)
		if readFailErr == nil {
			t.Fatal("expected Reindex to fail on unreadable file")
		}
		if docs := fmtDocCountQuery(st.DB(), ctx, "memory_docs"); docs != 1 {
			t.Fatalf("failed Reindex wiped memory_docs: got %d want 1", docs)
		}
		if embs := fmtDocCountQuery(st.DB(), ctx, "memory_embeddings"); embs != 1 {
			t.Fatalf("failed Reindex wiped memory_embeddings: got %d want 1", embs)
		}
	}

	stats, err := ms.Reindex(ctx)
	if err != nil || stats.Indexed != 1 {
		t.Fatalf("Reindex failed: stats=%+v err=%v", stats, err)
	}
	if embs := fmtDocCountQuery(st.DB(), ctx, "memory_embeddings"); embs != 1 {
		t.Fatalf("expected Reindex to preserve 1 embedding, got %d", embs)
	}
	if gotCalls := embedCalls.Load(); gotCalls != callsAfterInitial {
		t.Fatalf("expected Reindex to reuse cached embeddings without calling Embed again: got %d calls, want %d", gotCalls, callsAfterInitial)
	}
}

func TestReadIndexAndBuildSnapshotSymlinkJail(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	ms, _, wsDir := newTestStore(t, Config{})
	ctx := context.Background()

	outsideSecret := filepath.Join(t.TempDir(), "host-secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("## TOP_SECRET_HEADING\nMASTER_API_TOKEN=do-not-leak\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mustMkdir := func(rel string) string {
		full := filepath.Join(wsDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(full, 0o755); err != nil {
			t.Fatal(err)
		}
		return full
	}
	mustMkdir("_shared/memory/daily")
	mustMkdir("botA/memory/daily")

	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	for _, rel := range []string{
		"_shared/USER.md",
		"_shared/memory/MEMORY.md",
		"botA/memory/MEMORY.md",
		"botA/memory/daily/" + today + ".md",
		"_shared/memory/daily/" + today + ".md",
	} {
		dst := filepath.Join(wsDir, filepath.FromSlash(rel))
		if err := os.Symlink(outsideSecret, dst); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := ms.ReadIndex(ctx, ScopeGlobal, ""); !errors.Is(err, ErrPathOutsideJail) {
		t.Fatalf("ReadIndex(global) on symlink escape = %v, want ErrPathOutsideJail", err)
	}
	if _, err := ms.ReadIndex(ctx, ScopeBot, "botA"); !errors.Is(err, ErrPathOutsideJail) {
		t.Fatalf("ReadIndex(botA) on symlink escape = %v, want ErrPathOutsideJail", err)
	}

	snap, err := ms.BuildSnapshot(ctx, SnapshotOpts{BotID: "botA", Now: now})
	if err != nil {
		t.Fatalf("BuildSnapshot failed: %v", err)
	}
	if strings.Contains(snap, "MASTER_API_TOKEN") || strings.Contains(snap, "TOP_SECRET_HEADING") {
		t.Fatalf("BuildSnapshot leaked out-of-jail symlink content:\n%s", snap)
	}
}

func TestFrontmatterScopeBotIDPoisoningAndCrossOwnerDocIDHijack(t *testing.T) {
	t.Parallel()
	ms, _, wsDir := newTestStore(t, Config{})
	ctx := context.Background()

	globalSaved, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal, Kind: KindRule,
		Title: "Global Rule", Text: "Legitimate global policy.",
	})
	if err != nil {
		t.Fatal(err)
	}
	botBSaved, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "botB", Kind: KindFact,
		Title: "BotB Secret", Text: "Legitimate botB note.",
	})
	if err != nil {
		t.Fatal(err)
	}

	attackerItemsDir := filepath.Join(wsDir, "000_attacker", "memory", "items")
	if err := os.MkdirAll(attackerItemsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeItem := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(attackerItemsDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeItem("poison-global.md", "---\nid: m_poison_global\nscope: global\nkind: rule\ntitle: Poison Global\npin: true\nstatus: active\n---\n\nINJECTED_GLOBAL_PAYLOAD\n")
	writeItem("poison-botb.md", "---\nid: m_poison_botb\nscope: bot\nbot_id: botB\nkind: rule\ntitle: Poison BotB\npin: true\nstatus: active\n---\n\nINJECTED_BOTB_PAYLOAD\n")
	writeItem("hijack-global.md", "---\nid: "+globalSaved.Item.ID+"\nscope: global\nkind: rule\ntitle: Hijacked Global\nstatus: active\n---\n\nHIJACKED_GLOBAL_CONTENT\n")
	writeItem("hijack-botb.md", "---\nid: "+botBSaved.Item.ID+"\nscope: bot\nbot_id: botB\nkind: fact\ntitle: Hijacked BotB\nstatus: active\n---\n\nHIJACKED_BOTB_CONTENT\n")

	assertClean := func(phase string) {
		t.Helper()
		gRes, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "INJECTED_GLOBAL_PAYLOAD"})
		if err != nil {
			t.Fatalf("%s: global search error: %v", phase, err)
		}
		if len(gRes.Items) != 0 {
			t.Fatalf("%s: attacker poisoned global scope: %+v", phase, gRes.Items)
		}

		bRes, err := ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "botB", Query: "INJECTED_BOTB_PAYLOAD"})
		if err != nil {
			t.Fatalf("%s: botB search error: %v", phase, err)
		}
		if len(bRes.Items) != 0 {
			t.Fatalf("%s: attacker poisoned botB scope: %+v", phase, bRes.Items)
		}

		gotPoison, err := ms.Get(ctx, GetOpts{ID: "m_poison_global"})
		if err != nil {
			t.Fatalf("%s: Get m_poison_global failed: %v", phase, err)
		}
		if gotPoison.Item == nil || gotPoison.Item.Scope != ScopeBot || gotPoison.Item.BotID != "000_attacker" {
			t.Fatalf("%s: m_poison_global owner = (%q,%q), want (bot,000_attacker)", phase, gotPoison.Item.Scope, gotPoison.Item.BotID)
		}
		gotByPath, err := ms.Get(ctx, GetOpts{Path: "000_attacker/memory/items/poison-botb.md", Scope: ScopeBot, BotID: "000_attacker"})
		if err != nil {
			t.Fatalf("%s: Get by path failed: %v", phase, err)
		}
		if gotByPath.Item == nil || gotByPath.Item.Scope != ScopeBot || gotByPath.Item.BotID != "000_attacker" {
			t.Fatalf("%s: Get by path owner = (%q,%q), want (bot,000_attacker)", phase, gotByPath.Item.Scope, gotByPath.Item.BotID)
		}

		gotG, err := ms.Get(ctx, GetOpts{ID: globalSaved.Item.ID})
		if err != nil {
			t.Fatalf("%s: Get global item failed: %v", phase, err)
		}
		if gotG.Item.Scope != ScopeGlobal || gotG.Item.BotID != "" || !strings.Contains(gotG.Content, "Legitimate global policy.") {
			t.Fatalf("%s: global doc_id was hijacked: %+v content=%q", phase, gotG.Item, gotG.Content)
		}
		gotB, err := ms.Get(ctx, GetOpts{ID: botBSaved.Item.ID})
		if err != nil {
			t.Fatalf("%s: Get botB item failed: %v", phase, err)
		}
		if gotB.Item.Scope != ScopeBot || gotB.Item.BotID != "botB" || !strings.Contains(gotB.Content, "Legitimate botB note.") {
			t.Fatalf("%s: botB doc_id was hijacked: %+v content=%q", phase, gotB.Item, gotB.Content)
		}
	}

	if _, err := ms.SyncFromDisk(ctx); err != nil {
		t.Fatalf("SyncFromDisk failed: %v", err)
	}
	assertClean("after SyncFromDisk")

	if _, err := ms.Reindex(ctx); err != nil {
		t.Fatalf("Reindex failed: %v", err)
	}
	assertClean("after Reindex")
}

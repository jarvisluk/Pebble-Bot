package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestShouldSyncPathFilters(t *testing.T) {
	t.Parallel()
	allowed := []string{"workspaces/_shared/USER.md", "workspaces/assistant/AGENTS.md", "workspaces/assistant/memory/notes.md", "workspaces/assistant/session.md", "workspaces/assistant/tmp_notes.md", "workspaces/slate/state/bwg-watch/catalog.json", "state/media/med_123_abcd.png"}
	for _, p := range allowed {
		tbFailIf(t, !ShouldSyncPath(p), "expected path %q to be syncable", p)
		base := p[strings.LastIndexByte(p, '/')+1:]
		tbFailIf(t, !shouldSyncWalkedFile(p, base), "expected shouldSyncWalkedFile(%q) to be true", p)
		tbFailIf(t, shouldSkipWalkedFileName(base), "expected shouldSkipWalkedFileName(%q) to be false", base)
	}
	blocked := []string{"", "/etc/passwd", "../secret.txt", "workspaces/../.env", ".env", "workspaces/assistant/.env", "workspaces/assistant/.env.local", "workspaces/assistant/.pebble", "workspaces/assistant/.pebble/context.json", "workspaces/assistant/sub/.pebble/context.json", "workspaces/assistant/opencode.json", "workspaces/assistant/PEBBLE.md", "workspaces/assistant/BOT_HUB.md", "workspaces/assistant/CLAUDE.md", "workspaces/assistant/.agents/skills/pebble-setup/SKILL.md", "workspaces/assistant/.claude/skills/pebble-setup/SKILL.md", "workspaces/assistant/_shared/USER.md", "workspaces/assistant/.git/config", "workspaces/assistant/node_modules/pkg/index.js", "workspaces/assistant/.venv/bin/python", "workspaces/assistant/venv/lib/site.py", "workspaces/assistant/scripts/__pycache__/run.cpython-312.pyc", "workspaces/assistant/scripts/run.pyc", "workspaces/assistant/notes.conflict-macbook.md", "workspaces/assistant/data.db", "workspaces/assistant/data.db-journal", "workspaces/slate/state/bwg-watch/catalog.json.tmp", "workspaces/slate/state/bwg-watch/CATALOG.TMP", "workspaces/echo/live-records/stream.part", "workspaces/echo/notes.swp", "workspaces/echo/notes.swo", "workspaces/echo/run.lock", "workspaces/echo/tg-rec-session/tg_user.session", "workspaces/echo/tg-rec-session/tg_user.SESSION", "workspaces/echo/tg-rec-session/tg_user.session-journal", "workspaces/echo/tg-rec-session/tg_user.session-wal", "workspaces/echo/tg-rec-session/tg_user.session-shm", "media/img_123.png", "state/media", "state/media/", "state/media/../hub.db", "state/media/../tailcat-identity.json", "state/media/.env", "state/media/.pebble/context.json", "state/media/leak.db", "state/media/med_1.conflict-host.png", "state/hub.db", "state/hub.db-wal", "state/hub.db-shm", "state/tailcat-identity.json", "state/mirrors/repo/HEAD", "state/worktrees/task1/file.go", "config/bots.json"}
	for _, p := range blocked {
		tbFailIf(t, ShouldSyncPath(p), "expected path %q to be blocked", p)
	}
	walkedBlocked := []string{
		"workspaces/slate/state/bwg-watch/catalog.json.tmp",
		"workspaces/slate/state/bwg-watch/CATALOG.TMP",
		"workspaces/echo/live-records/stream.part",
		"workspaces/echo/notes.swp",
		"workspaces/echo/notes.swo",
		"workspaces/echo/run.lock",
		"workspaces/assistant/data.db-journal",
		"workspaces/echo/tg-rec-session/tg_user.session",
		"workspaces/echo/tg-rec-session/tg_user.session-journal",
		"workspaces/echo/tg-rec-session/tg_user.session-wal",
		"workspaces/echo/tg-rec-session/tg_user.session-shm",
	}
	for _, p := range walkedBlocked {
		base := p[strings.LastIndexByte(p, '/')+1:]
		tbFailIf(t, shouldSyncWalkedFile(p, base), "expected shouldSyncWalkedFile(%q) to be false", p)
		tbFailIf(t, !shouldSkipWalkedFileName(base), "expected shouldSkipWalkedFileName(%q) to be true", base)
	}
}
func TestWriteSyncedFileConflictPreservation(t *testing.T) {
	t.Parallel()
	tmp, rel := t.TempDir(), "workspaces/assistant/memory/todo.md"
	abs := filepath.Join(tmp, filepath.FromSlash(rel))
	tbMust(t, os.MkdirAll(filepath.Dir(abs), 0o755))
	tbMust(t, os.WriteFile(abs, []byte("local-newer"), 0o644))
	now := time.Now()
	_ = os.Chtimes(abs, now, now)
	conflict := tbVal(WriteSyncedFile(tmp, rel, "mac-mini", []byte("remote-older"), now.Add(-time.Minute)))(t)
	tbFailIf(t, conflict != "workspaces/assistant/memory/todo.conflict-mac-mini.md", "unexpected conflict path: %q", conflict)
	gotMain, _ := os.ReadFile(abs)
	tbFailIf(t, string(gotMain) != "local-newer", "expected local-newer to remain main, got %q", gotMain)
	gotConflict, _ := os.ReadFile(filepath.Join(tmp, filepath.FromSlash(conflict)))
	tbFailIf(t, string(gotConflict) != "remote-older", "expected remote-older in conflict file, got %q", gotConflict)
}
func TestPeerPullAndPushSync(t *testing.T) {
	t.Parallel()
	primaryDir, standbyDir := t.TempDir(), t.TempDir()
	primaryCfg, standbyCfg := &config.HubConfig{ProjectRoot: primaryDir, SharedDir: filepath.Join(primaryDir, "workspaces", "_shared"), DefaultHarness: "opencode", Bots: []config.BotConfig{{ID: "assistant", Name: "Mini Assistant", Workspace: filepath.Join(primaryDir, "workspaces", "assistant"), Harness: "opencode", Model: "m1"}}}, &config.HubConfig{ProjectRoot: standbyDir, SharedDir: filepath.Join(standbyDir, "workspaces", "_shared"), DefaultHarness: "claude", DefaultModel: "sonnet", Bots: []config.BotConfig{}}
	tbMust(t, os.MkdirAll(filepath.Join(primaryDir, "workspaces", "_shared"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(primaryDir, "workspaces", "_shared", "USER.md"), []byte("user prefs"), 0o644))
	tbMust(t, os.MkdirAll(filepath.Join(primaryDir, "workspaces", "assistant"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(primaryDir, "workspaces", "assistant", "AGENTS.md"), []byte("be helpful"), 0o644))
	_ = os.WriteFile(filepath.Join(primaryDir, "workspaces", "assistant", "opencode.json"), []byte("{}"), 0o644)
	_ = os.WriteFile(filepath.Join(primaryDir, "workspaces", "assistant", ".env"), []byte("SECRET=1"), 0o600)
	_ = os.MkdirAll(filepath.Join(primaryDir, "workspaces", "assistant", ".pebble"), 0o700)
	_ = os.WriteFile(filepath.Join(primaryDir, "workspaces", "assistant", ".pebble", "context.json"), []byte(`{"version":1,"apiToken":"secret"}`), 0o600)
	mux, primarySvc := http.NewServeMux(), New(primaryCfg)
	mux.HandleFunc("GET /api/sync/portable", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(config.ExportPortable(primaryCfg, "mac-mini"))
	})
	mux.HandleFunc("GET /api/sync/manifest", func(w http.ResponseWriter, _ *http.Request) {
		m, _ := BuildManifest(primaryDir, "mac-mini", true)
		_ = json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("GET /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		data, _, err := ReadSyncedFile(primaryDir, r.URL.Query().Get("path"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	})
	_ = primarySvc
	srv := httptest.NewServer(mux)
	defer srv.Close()
	standbySvc := New(standbyCfg)
	summary, err := standbySvc.PullFromPeer(context.Background(), srv.Client(), srv.URL, "")
	tbMust(t, err)
	tbFailIf(t, summary.FilesSynced != 2 || summary.PortableBots != 1, "unexpected sync summary: %+v", summary)
	tbLazyF(t, len(standbyCfg.Bots) != 1 || standbyCfg.Bots[0].Harness != "opencode" || standbyCfg.Bots[0].Model != "m1", "expected standby bot to sync remote harness/model, got %+v", func() []any { return []any{standbyCfg.Bots} })
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(standbyDir, "workspaces", "assistant", "AGENTS.md"))), "expected AGENTS.md synced: %v")
	if _, err := os.Stat(filepath.Join(standbyDir, "workspaces", "assistant", "opencode.json")); !os.IsNotExist(err) {
		t.Fatalf("opencode.json should not be synced")
	}
	if _, err := os.Stat(filepath.Join(standbyDir, "workspaces", "assistant", ".env")); !os.IsNotExist(err) {
		t.Fatalf(".env should not be synced")
	}
	if _, err := os.Stat(filepath.Join(standbyDir, "workspaces", "assistant", ".pebble", "context.json")); !os.IsNotExist(err) {
		t.Fatalf(".pebble/context.json should not be synced")
	}
}
func TestGitCheckpointPushAndPull(t *testing.T) {
	t.Parallel()
	ctx, bareDir := context.Background(), t.TempDir()
	if _, err := runGit(ctx, bareDir, "init", "--bare", "-b", "main"); err != nil {
		t.Skipf("git bare init failed: %v", err)
	}
	primaryDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(primaryDir, "workspaces", "_shared"), 0o755)
	_ = os.WriteFile(filepath.Join(primaryDir, "workspaces", "_shared", "USER.md"), []byte("shared rules"), 0o644)
	_ = os.MkdirAll(filepath.Join(primaryDir, "workspaces", "ops", ".pebble"), 0o700)
	_ = os.WriteFile(filepath.Join(primaryDir, "workspaces", "ops", ".pebble", "context.json"), []byte(`{"version":1,"apiToken":"secret"}`), 0o600)
	_ = os.WriteFile(filepath.Join(primaryDir, ".env"), []byte("API_KEY=secret"), 0o600)
	_ = os.MkdirAll(filepath.Join(primaryDir, "state"), 0o755)
	_ = os.WriteFile(filepath.Join(primaryDir, "state", "hub.db"), []byte("sqlite"), 0o600)
	primaryCfg := &config.HubConfig{ProjectRoot: primaryDir, Sync: &config.SyncConfig{Role: "primary", Git: &config.SyncGitConfig{Enabled: true, RepoURL: bareDir, Branch: "main"}}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops Bot", Harness: "opencode", Model: "m1"}}}
	pushRes, err := CheckpointPush(ctx, primaryCfg, "mac-mini")
	tbFailIf(t, err != nil, "CheckpointPush failed: %v", err)
	tbFailIf(t, !pushRes.Committed || !pushRes.Pushed, "expected committed and pushed, got %+v", pushRes)
	lsFiles, err := runGit(ctx, primaryDir, "ls-files")
	tbMust(t, err)
	tbFailIf(t, strings.Contains(lsFiles, ".env") || strings.Contains(lsFiles, ".pebble") || strings.Contains(lsFiles, "hub.db"), "sensitive files leaked into git: %s", lsFiles)
	standbyDir := t.TempDir()
	standbyCfg := &config.HubConfig{ProjectRoot: standbyDir, DefaultHarness: "claude", DefaultModel: "sonnet", Sync: &config.SyncConfig{Role: "standby", Git: &config.SyncGitConfig{Enabled: true, RepoURL: bareDir, Branch: "main"}}}
	pullRes, err := CheckpointPull(ctx, standbyCfg)
	tbFailIf(t, err != nil, "CheckpointPull failed: %v", err)
	tbFailIf(t, !pullRes.Pulled || !pullRes.ConfigChange || len(pullRes.AddedBots) != 1 || pullRes.AddedBots[0] != "ops", "unexpected pull result: %+v", pullRes)
	gotUser, err := os.ReadFile(filepath.Join(standbyDir, "workspaces", "_shared", "USER.md"))
	tbFailIf(t, err != nil || string(gotUser) != "shared rules", "expected USER.md restored, got %q (%v)", gotUser, err)
}
func TestWebDAVReadOnlyAndPropfind(t *testing.T) {
	t.Parallel()
	wsRoot := t.TempDir()
	_ = os.MkdirAll(filepath.Join(wsRoot, "assistant"), 0o755)
	_ = os.WriteFile(filepath.Join(wsRoot, "assistant", "AGENTS.md"), []byte("hello dav"), 0o644)
	_ = os.WriteFile(filepath.Join(wsRoot, "assistant", ".env"), []byte("SECRET=1"), 0o600)
	_ = os.MkdirAll(filepath.Join(wsRoot, "assistant", ".pebble"), 0o700)
	_ = os.WriteFile(filepath.Join(wsRoot, "assistant", ".pebble", "context.json"), []byte(`{"apiToken":"secret"}`), 0o600)
	h, req := NewWebDAVHandler(wsRoot, true), httptest.NewRequest("PROPFIND", "/assistant/", nil)
	req.Header.Set("Depth", "1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusMultiStatus, "PROPFIND status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	tbLazyF(t, !strings.Contains(rec.Body.String(), "AGENTS.md") || strings.Contains(rec.Body.String(), ".env") || strings.Contains(rec.Body.String(), ".pebble"), "unexpected PROPFIND body:\n%s", func() []any { return []any{rec.Body.String()} })
	req, rec = httptest.NewRequest(http.MethodGet, "/assistant/.pebble/context.json", nil), httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	tbFailIf(t, rec.Code != http.StatusForbidden, "expected 403 on GET .pebble/context.json, got %d", rec.Code)
	req, rec = httptest.NewRequest(http.MethodGet, "/assistant/AGENTS.md", nil), httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK || rec.Body.String() != "hello dav", "GET AGENTS.md status=%d body=%q", func() []any { return []any{rec.Code, rec.Body.String()} })
	req, rec = httptest.NewRequest(http.MethodPut, "/assistant/new.txt", strings.NewReader("nope")), httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	tbFailIf(t, rec.Code != http.StatusForbidden, "expected 403 on read-only PUT, got %d", rec.Code)
}
func TestBidirectionalDeltaSyncWithStores(t *testing.T) {
	t.Parallel()
	primaryDir, standbyDir := t.TempDir(), t.TempDir()
	pStore, err := state.NewStore(filepath.Join(primaryDir, "state", "sessions.json"))
	tbMust(t, err)
	defer pStore.Close()
	sStore, err := state.NewStore(filepath.Join(standbyDir, "state", "sessions.json"))
	tbMust(t, err)
	defer sStore.Close()
	_, _ = pStore.AppendMessage(state.ChatMessage{ID: "p_msg_1", BotID: "assistant", Role: "user", Text: "from primary", CreatedAt: "2026-11-24T01:00:00Z"})
	_, _ = pStore.RecordRoutineRun(state.RoutineRun{ID: "p_run_1", BotID: "assistant", RoutineID: "check", StartedAt: "2026-11-24T01:01:00Z", FinishedAt: "2026-11-24T01:01:01Z"})
	primaryCfg, standbyCfg, mux := &config.HubConfig{ProjectRoot: primaryDir, SharedDir: filepath.Join(primaryDir, "workspaces", "_shared"), DefaultHarness: "opencode", Bots: []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: filepath.Join(primaryDir, "workspaces", "assistant")}}}, &config.HubConfig{ProjectRoot: standbyDir, SharedDir: filepath.Join(standbyDir, "workspaces", "_shared"), DefaultHarness: "claude"}, http.NewServeMux()
	mux.HandleFunc("GET /api/sync/portable", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(config.ExportPortable(primaryCfg, "mac-mini"))
	})
	mux.HandleFunc("POST /api/sync/portable", func(w http.ResponseWriter, r *http.Request) {
		var b config.PortableBundle
		_ = json.NewDecoder(r.Body).Decode(&b)
		changed, _, _, _ := config.ApplyPortable(primaryCfg, b)
		_ = json.NewEncoder(w).Encode(map[string]any{"changed": changed})
	})
	mux.HandleFunc("GET /api/sync/manifest", func(w http.ResponseWriter, _ *http.Request) {
		m, _ := BuildManifest(primaryDir, "mac-mini", true)
		_ = json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("GET /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		data, _, err := ReadSyncedFile(primaryDir, r.URL.Query().Get("path"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	})
	mux.HandleFunc("PUT /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		afterMsg, _ := strconv.ParseInt(r.URL.Query().Get("afterMsgId"), 10, 64)
		afterRun := r.URL.Query().Get("afterRunAt")
		msgs, nextMsg, _ := pStore.ExportMessagesSince(afterMsg, 500)
		runs, nextRun, _ := pStore.ExportRoutineRunsSince(afterRun, 500)
		_ = json.NewEncoder(w).Encode(state.SyncDelta{Messages: msgs, NextMsgCursor: nextMsg, RoutineRuns: runs, NextRunCursor: nextRun})
	})
	mux.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		var d state.SyncDelta
		_ = json.NewDecoder(r.Body).Decode(&d)
		mIns, _ := pStore.ImportMessages(d.Messages)
		rIns, _ := pStore.ImportRoutineRuns(d.RoutineRuns)
		_ = json.NewEncoder(w).Encode(map[string]any{"messagesInserted": mIns, "routineRunsInserted": rIns})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	standbySvc := NewWithStore(standbyCfg, sStore)
	pullSum := tbVal(standbySvc.PullFromPeer(context.Background(), srv.Client(), srv.URL, ""))(t)
	tbFailIf(t, pullSum.MessagesSynced != 1 || pullSum.RoutineRunsSynced != 1, "expected 1 msg and 1 run pulled, got %+v", pullSum)
	_, _ = sStore.AppendMessage(state.ChatMessage{ID: "s_msg_2", BotID: "assistant", Role: "user", Text: "from standby takeover", CreatedAt: "2026-11-24T01:05:00Z"})
	pushSum := tbVal(standbySvc.PushToPeer(context.Background(), srv.Client(), srv.URL, ""))(t)
	tbFailIf(t, pushSum.MessagesSynced != 1, "expected 1 new message pushed back, got %+v", pushSum)
	pushSum2 := tbVal(standbySvc.PushToPeer(context.Background(), srv.Client(), srv.URL, ""))(t)
	tbFailIf(t, pushSum2.MessagesSynced != 0 || pushSum2.RoutineRunsSynced != 0, "expected 0 synced on second push, got %+v", pushSum2)
}
func TestRebuildWorkspaceGlueProvisionsPebbleSetupSkill(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfg := &config.HubConfig{ProjectRoot: root, SharedDir: filepath.Join(root, "workspaces", "_shared"), Bots: []config.BotConfig{{ID: "oc", Harness: "opencode", Workspace: filepath.Join(root, "workspaces", "oc")}, {ID: "cl", Harness: "claude", Workspace: filepath.Join(root, "workspaces", "cl")}}}
	tbMust(t, RebuildWorkspaceGlue(cfg))
	for _, b := range cfg.Bots {
		if _, err := os.Stat(filepath.Join(b.Workspace, ".agents", "skills", config.PebbleSetupSkillName, "SKILL.md")); err != nil {
			t.Fatalf("expected shared pebble-setup skill in %s: %v", b.ID, err)
		}
	}
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(cfg.Bots[1].Workspace, ".claude", "skills", config.PebbleSetupSkillName, "SKILL.md"))), "expected claude pebble-setup skill: %v")
}
func TestEnsureGitIgnoreMigratesLegacyBlock(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	giPath, initial := filepath.Join(root, ".gitignore"), "# user notes\ncustom-ignore/\n\n# bot-hub-sync:begin\n.env\n**/BOT_HUB.md\n# bot-hub-sync:end\n\n# tail\nlocal.tmp\n"
	tbMust(t, os.WriteFile(giPath, []byte(initial), 0o644))
	tbMust(t, EnsureGitIgnore(root))
	raw := tbVal(os.ReadFile(giPath))(t)
	s := string(raw)
	tbFailIf(t, strings.Contains(s, "bot-hub-sync"), "expected legacy bot-hub-sync block migrated:\n%s", s)
	tbFailIf(t, strings.Count(s, gitIgnoreBegin) != 1 || !strings.Contains(s, "**/PEBBLE.md") || !strings.Contains(s, "**/BOT_HUB.md") || !strings.Contains(s, "**/.pebble/"), "unexpected migrated .gitignore:\n%s", s)
	tbFailIf(t, !strings.Contains(s, "custom-ignore/") || !strings.Contains(s, "local.tmp"), "expected user .gitignore entries preserved:\n%s", s)
}
func TestShouldSyncPathCaseInsensitiveAndMCPConfigs(t *testing.T) {
	t.Parallel()
	blocked := []string{"workspaces/assistant/OPENCODE.JSON", "workspaces/assistant/OpenCode.Json", "workspaces/assistant/.agents/mcp_config.json", "workspaces/assistant/.AGENTS/MCP_CONFIG.JSON", "workspaces/assistant/.pi/mcp.json", "workspaces/assistant/.PI/MCP.JSON", "workspaces/assistant/.PEBBLE/context.json", "workspaces/assistant/.ENV", "workspaces/assistant/.Env.Local", "workspaces/assistant/.GIT/config", "workspaces/assistant/claude.md", "workspaces/assistant/pebble.md"}
	for _, p := range blocked {
		tbFailIf(t, ShouldSyncPath(p), "expected %q to be blocked case-insensitively", p)
	}
}
func TestGitCheckpointBlocksMCPConfigs(t *testing.T) {
	t.Parallel()
	ctx, bareDir := context.Background(), t.TempDir()
	if _, err := runGit(ctx, bareDir, "init", "--bare", "-b", "main"); err != nil {
		t.Skipf("git bare init failed: %v", err)
	}
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "workspaces", "ops", ".agents"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "workspaces", "ops", ".pi"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "workspaces", "ops", "notes.md"), []byte("safe"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "workspaces", "ops", ".agents", "mcp_config.json"), []byte(`{"token":"secret"}`), 0o600)
	_ = os.WriteFile(filepath.Join(root, "workspaces", "ops", ".pi", "mcp.json"), []byte(`{"token":"secret"}`), 0o600)
	_ = os.WriteFile(filepath.Join(root, "workspaces", "ops", "opencode.json"), []byte(`{"token":"secret"}`), 0o600)
	cfg := &config.HubConfig{ProjectRoot: root, Sync: &config.SyncConfig{Role: "primary", Git: &config.SyncGitConfig{Enabled: true, RepoURL: bareDir, Branch: "main"}}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops"}}}
	tbMustf(t, tbDrop1(CheckpointPush(ctx, cfg, "host-1")), "CheckpointPush failed: %v")
	lsFiles := tbVal(runGit(ctx, root, "ls-files"))(t)
	for _, forbidden := range []string{"mcp_config.json", ".pi/mcp.json", "opencode.json"} {
		tbFailIf(t, strings.Contains(strings.ToLower(lsFiles), forbidden), "sensitive config %q leaked into git:\n%s", forbidden, lsFiles)
	}
}
func TestSyncerAndWebDAVRejectSymlinks(t *testing.T) {
	t.Parallel()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	tbMust(t, os.WriteFile(outsideFile, []byte("top-secret"), 0o600))
	root := t.TempDir()
	wsDir := filepath.Join(root, "workspaces", "assistant")
	tbMust(t, os.MkdirAll(wsDir, 0o755))
	if err := os.Symlink(outsideDir, filepath.Join(wsDir, "dirlink")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(wsDir, "filelink.txt")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	for _, rel := range []string{"workspaces/assistant/dirlink/secret.txt", "workspaces/assistant/filelink.txt"} {
		if _, _, err := ReadSyncedFile(root, rel); err == nil {
			t.Fatalf("ReadSyncedFile(%q) should fail on symlink", rel)
		}
		if _, err := WriteSyncedFile(root, rel, "peer", []byte("pwned"), time.Now()); err == nil {
			t.Fatalf("WriteSyncedFile(%q) should fail on symlink", rel)
		}
		if _, _, err := ApplyRemoteFileEntry(root, "local", nil, FileEntry{Path: rel, Deleted: true}, nil); err == nil {
			t.Fatalf("ApplyRemoteFileEntry delete (%q) should fail on symlink", rel)
		}
	}
	dav := NewWebDAVHandler(filepath.Join(root, "workspaces"), false)
	cases := []struct {
		method, path, body string
	}{{http.MethodGet, "/assistant/dirlink/secret.txt", ""}, {http.MethodHead, "/assistant/dirlink/secret.txt", ""}, {"PROPFIND", "/assistant/dirlink/", ""}, {http.MethodPut, "/assistant/dirlink/secret.txt", "overwrite"}, {http.MethodPut, "/assistant/dirlink/newfile.txt", "create"}, {"MKCOL", "/assistant/dirlink/newdir", ""}, {http.MethodDelete, "/assistant/dirlink/secret.txt", ""}, {http.MethodGet, "/assistant/filelink.txt", ""}, {http.MethodPut, "/assistant/filelink.txt", "overwrite"}, {http.MethodDelete, "/assistant/filelink.txt", ""}, {http.MethodGet, "/assistant/OPENCODE.JSON", ""}, {http.MethodGet, "/assistant/.AGENTS/MCP_CONFIG.JSON", ""}, {http.MethodGet, "/assistant/.PI/MCP.JSON", ""}}
	for _, tc := range cases {
		req, rec := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)), httptest.NewRecorder()
		dav.ServeHTTP(rec, req)
		tbLazyF(t, rec.Code != http.StatusForbidden, "WebDAV %s %s = %d, want 403", func() []any { return []any{tc.method, tc.path, rec.Code} })
	}
	got, err := os.ReadFile(outsideFile)
	tbFailIf(t, err != nil || string(got) != "top-secret", "outside file modified or deleted: content=%q err=%v", string(got), err)
	if _, err := os.Stat(filepath.Join(outsideDir, "newfile.txt")); !os.IsNotExist(err) {
		t.Fatal("outside newfile.txt was created via symlink")
	}
}
func TestResolvePeerTokenOriginGuard(t *testing.T) {
	t.Parallel()
	svc := New(&config.HubConfig{Sync: &config.SyncConfig{PeerURL: "https://peer.example.com:8443/prefix", PeerToken: "stored-secret-token"}})
	base, tok, _ := svc.resolvePeer(nil, "", "")
	tbFailIf(t, base != "https://peer.example.com:8443/prefix" || tok != "stored-secret-token", "empty peerUrl resolved (%q, %q)", base, tok)
	base, tok, _ = svc.resolvePeer(nil, "https://PEER.EXAMPLE.COM:8443/", "")
	tbFailIf(t, base != "https://PEER.EXAMPLE.COM:8443" || tok != "stored-secret-token", "same-origin resolved (%q, %q)", base, tok)
	for _, foreign := range []string{"https://attacker.example:8443", "https://peer.example.com:9999", "http://peer.example.com:8443"} {
		_, tok, _ = svc.resolvePeer(nil, foreign, "")
		tbFailIf(t, tok != "", "foreign peerUrl %q leaked stored PeerToken %q", foreign, tok)
		_, tok, _ = svc.resolvePeer(nil, foreign, "explicit-token")
		tbFailIf(t, tok != "explicit-token", "explicit token not preserved for %q: got %q", foreign, tok)
	}
}
func TestBidirectionalEchoPreventionAndLogicalSessionSync(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	aDir, bDir := filepath.Join(dir, "host-a"), filepath.Join(dir, "host-b")
	aStore, err := state.NewStore(filepath.Join(aDir, "state", "sessions.json"))
	tbMust(t, err)
	defer aStore.Close()
	_ = aStore.SetMeta("sync_host_id", "host-a")
	bStore, err := state.NewStore(filepath.Join(bDir, "state", "sessions.json"))
	tbMust(t, err)
	defer bStore.Close()
	_ = bStore.SetMeta("sync_host_id", "host-b")
	sessA, err := aStore.EnsureActiveSession("assistant", "opencode", "sonnet")
	tbMust(t, err)
	tbMust(t, tbDrop1(aStore.RecordTurnDetail(sessA.ID, state.TurnRecordUpdate{RuntimeSessionID: "rt_hostA_only", Harness: "opencode", Model: "sonnet", PromptTitle: "Cluster sync design", CostUSD: 0.08, IncrementTurn: true})))
	tbMust(t, tbDrop1(aStore.AppendMessage(state.ChatMessage{ID: "msg_a1", SessionID: sessA.ID, BotID: "assistant", Turn: 1, Role: "user", Text: "hello from host A", OriginHost: "host-a", CreatedAt: "2026-12-12T10:00:00Z"})))
	aCfg, bCfg := &config.HubConfig{ProjectRoot: aDir, SharedDir: filepath.Join(aDir, "workspaces", "_shared"), DefaultHarness: "opencode", Bots: []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: filepath.Join(aDir, "workspaces", "assistant")}}}, &config.HubConfig{ProjectRoot: bDir, SharedDir: filepath.Join(bDir, "workspaces", "_shared"), DefaultHarness: "claude"}
	var pushedToAMsgUIDs []string
	var lastGetExcludeOrigin string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sync/portable", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(config.ExportPortable(aCfg, "host-a"))
	})
	mux.HandleFunc("POST /api/sync/portable", func(w http.ResponseWriter, r *http.Request) {
		var b config.PortableBundle
		_ = json.NewDecoder(r.Body).Decode(&b)
		changed, _, _, _ := config.ApplyPortable(aCfg, b)
		_ = json.NewEncoder(w).Encode(map[string]any{"changed": changed})
	})
	mux.HandleFunc("GET /api/sync/manifest", func(w http.ResponseWriter, _ *http.Request) {
		m, _ := BuildManifestWithStore(aDir, "host-a", aStore, true)
		_ = json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("GET /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		data, _, err := ReadSyncedFile(aDir, r.URL.Query().Get("path"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	})
	mux.HandleFunc("PUT /api/sync/file", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		afterMsg, _ := strconv.ParseInt(r.URL.Query().Get("afterMsgId"), 10, 64)
		afterRun, afterSess, excludeOrigin := r.URL.Query().Get("afterRunAt"), r.URL.Query().Get("afterSessionAt"), r.URL.Query().Get("excludeOrigin")
		lastGetExcludeOrigin = excludeOrigin
		msgs, nextMsg, _ := aStore.ExportMessagesSinceExcludingOrigin(afterMsg, 500, excludeOrigin)
		runs, nextRun, _ := aStore.ExportRoutineRunsSince(afterRun, 500)
		sessions, nextSess, _ := aStore.ExportSessionsSince(afterSess, 500)
		_ = json.NewEncoder(w).Encode(state.SyncDelta{Messages: msgs, NextMsgCursor: nextMsg, RoutineRuns: runs, NextRunCursor: nextRun, Sessions: sessions, NextSessionCursor: nextSess})
	})
	mux.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		var d state.SyncDelta
		_ = json.NewDecoder(r.Body).Decode(&d)
		for _, m := range d.Messages {
			pushedToAMsgUIDs = append(pushedToAMsgUIDs, m.MsgUID)
		}
		sIns, _ := aStore.ImportSessions(d.Sessions)
		mIns, _ := aStore.ImportMessages(d.Messages)
		rIns, _ := aStore.ImportRoutineRuns(d.RoutineRuns)
		_ = json.NewEncoder(w).Encode(map[string]any{"messagesInserted": mIns, "routineRunsInserted": rIns, "sessionsSynced": sIns})
	})
	srvA := httptest.NewServer(mux)
	defer srvA.Close()
	bSvc := NewWithStore(bCfg, bStore)
	pullSum, err := bSvc.PullFromPeer(context.Background(), srvA.Client(), srvA.URL, "")
	tbMust(t, err)
	tbFailIf(t, lastGetExcludeOrigin != "host-b", "expected pullDelta to send excludeOrigin=host-b, got %q", lastGetExcludeOrigin)
	tbFailIf(t, pullSum.MessagesSynced != 1 || pullSum.SessionsSynced != 1, "expected 1 message and 1 session synced on pull, got %+v", pullSum)
	gotSessB, ok := bStore.GetSessionByID(sessA.ID)
	tbFailIf(t, !ok || gotSessB.RuntimeSessionID != "" || gotSessB.Title != "Cluster sync design", "unexpected synced session on host B: ok=%v rec=%+v", ok, gotSessB)
	recalledB, err := bStore.RecallSession(state.RecallOptions{BotID: "assistant", SessionID: sessA.ID})
	tbFailIf(t, err != nil || recalledB.TotalCount != 1 || recalledB.Messages[0].ID != "msg_a1", "expected RecallSession to work across hosts on B, got %+v err=%v", recalledB, err)
	tbMust(t, tbDrop1(bStore.AppendMessage(state.ChatMessage{ID: "msg_b1", SessionID: sessA.ID, BotID: "assistant", Turn: 2, Role: "user", Text: "follow-up from host B", OriginHost: "host-b", CreatedAt: "2026-12-12T10:05:00Z"})))
	pushSum := tbVal(bSvc.PushToPeer(context.Background(), srvA.Client(), srvA.URL, ""))(t)
	tbFailIf(t, pushSum.MessagesSynced != 1, "expected 1 message pushed to host A, got %+v", pushSum)
	tbFailIf(t, len(pushedToAMsgUIDs) != 1 || pushedToAMsgUIDs[0] != "msg_b1", "echo prevention failed: pushed message UIDs = %v, want [msg_b1] only", pushedToAMsgUIDs)
	gotSessA, _ := aStore.GetSessionByID(sessA.ID)
	tbFailIf(t, gotSessA.RuntimeSessionID != "rt_hostA_only", "host A runtime_session_id corrupted after sync: %+v", gotSessA)
}
func TestPullDeltaDoesNotAdvanceCursorOnImportFailureAndAdvancesOnEchoOnly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.db")
	store, err := state.NewStore(dbPath)
	tbMust(t, err)
	defer store.Close()
	_ = store.SetMeta("sync_host_id", "host-b")
	cfg, echoOnly, mux := &config.HubConfig{ProjectRoot: dir, SharedDir: filepath.Join(dir, "workspaces", "_shared"), Bots: []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: filepath.Join(dir, "workspaces", "assistant")}}, Sync: &config.SyncConfig{PeerURL: "tailscale://host-a.ts.net:3789#token=secret-status-tok"}}, false, http.NewServeMux()
	mux.HandleFunc("GET /api/sync/portable", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(config.ExportPortable(cfg, "host-a"))
	})
	mux.HandleFunc("GET /api/sync/manifest", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(Manifest{HostID: "host-a", Files: []FileEntry{}})
	})
	mux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, _ *http.Request) {
		if echoOnly {
			_ = json.NewEncoder(w).Encode(state.SyncDelta{Messages: nil, NextMsgCursor: 25})
			return
		}
		_ = json.NewEncoder(w).Encode(state.SyncDelta{Sessions: []state.SyncSessionRow{{ID: "sess_pull_1", BotID: "assistant", Title: "Pull retry test", Status: "active", CreatedAt: "2026-12-12T10:00:00.000000000Z", LastActiveAt: "2026-12-12T10:00:00.000000000Z"}}, NextSessionCursor: state.FormatSessionSyncCursor("2026-12-12T10:00:00.000000000Z", "sess_pull_1"), Messages: []state.SyncMessageRow{{RowID: 10, MsgUID: "msg_pull_1", SessionID: "sess_pull_1", BotID: "assistant", Turn: 1, Role: "user", Text: "must not be skipped on retry", OriginHost: "host-a", CreatedAt: "2026-12-12T10:00:01Z"}}, NextMsgCursor: 10})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	svc := NewWithStore(cfg, store)
	if st := svc.Status(); strings.Contains(st.PeerURL, "secret-status-tok") || st.PeerURL != "tailscale://host-a.ts.net:3789" {
		t.Fatalf("expected sanitized PeerURL in Status(), got %q", st.PeerURL)
	}
	rawDB, err := sql.Open("sqlite", dbPath)
	tbMust(t, err)
	defer rawDB.Close()
	if _, err := rawDB.Exec(`
		CREATE TRIGGER fail_session_import BEFORE INSERT ON sessions
		BEGIN SELECT RAISE(ABORT, 'simulated_session_import_failure'); END;
	`); err != nil {
		t.Fatal(err)
	}
	tbFailNowIf(t, tbDrop1(svc.PullFromPeer(context.Background(), srv.Client(), srv.URL, "")) == nil, "expected PullFromPeer error when ImportSessions fails")
	tbGotEq(t, store.GetMeta("sync_cursor:pull_msg:host-a"), "", "pull message cursor advanced despite ImportSessions failure: %q")
	tbGotEq(t, store.GetMeta("sync_cursor:pull_session:host-a"), "", "pull session cursor advanced despite ImportSessions failure: %q")
	tbMust(t, tbDrop1(rawDB.Exec(`DROP TRIGGER fail_session_import`)))
	if _, err := rawDB.Exec(`
		CREATE TRIGGER fail_msg_import BEFORE INSERT ON messages
		BEGIN SELECT RAISE(ABORT, 'simulated_msg_import_failure'); END;
	`); err != nil {
		t.Fatal(err)
	}
	tbFailNowIf(t, tbDrop1(svc.PullFromPeer(context.Background(), srv.Client(), srv.URL, "")) == nil, "expected PullFromPeer error when ImportMessages fails")
	tbGotEq(t, store.GetMeta("sync_cursor:pull_msg:host-a"), "", "pull message cursor advanced despite ImportMessages failure: %q")
	tbMust(t, tbDrop1(rawDB.Exec(`DROP TRIGGER fail_msg_import`)))
	sum, err := svc.PullFromPeer(context.Background(), srv.Client(), srv.URL, "")
	tbFailIf(t, err != nil, "retry PullFromPeer failed: %v", err)
	tbFailIf(t, sum.MessagesSynced != 1, "expected 1 message imported on retry, got %+v", sum)
	tbGotEq(t, store.GetMeta("sync_cursor:pull_msg:host-a"), "10", "expected pull message cursor=10 after successful import, got %q")
	msgs, err := store.ListMessages("assistant", 10)
	tbFailIf(t, err != nil || len(msgs) != 1 || msgs[0].ID != "msg_pull_1", "expected msg_pull_1 imported on retry, got %+v err=%v", msgs, err)
	echoOnly = true
	sumEcho := tbVal(svc.PullFromPeer(context.Background(), srv.Client(), srv.URL, ""))(t, "echo-only PullFromPeer failed: %v")
	tbFailIf(t, sumEcho.MessagesSynced != 0, "expected 0 messages synced on echo-only batch, got %+v", sumEcho)
	tbGotEq(t, store.GetMeta("sync_cursor:pull_msg:host-a"), "25", "expected pull message cursor=25 after echo-only batch, got %q")
}

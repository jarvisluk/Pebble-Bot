package syncer

import (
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

	"bot-hub/internal/config"
	"bot-hub/internal/state"
)

func TestShouldSyncPathFilters(t *testing.T) {
	t.Parallel()
	allowed := []string{
		"workspaces/_shared/USER.md",
		"workspaces/assistant/AGENTS.md",
		"workspaces/assistant/memory/notes.md",
		"state/media/med_123_abcd.png",
	}
	for _, p := range allowed {
		if !ShouldSyncPath(p) {
			t.Fatalf("expected path %q to be syncable", p)
		}
	}

	blocked := []string{
		"",
		"/etc/passwd",
		"../secret.txt",
		"workspaces/../.env",
		".env",
		"workspaces/assistant/.env",
		"workspaces/assistant/.env.local",
		"workspaces/assistant/.pebble",
		"workspaces/assistant/.pebble/context.json",
		"workspaces/assistant/sub/.pebble/context.json",
		"workspaces/assistant/opencode.json",
		"workspaces/assistant/PEBBLE.md",
		"workspaces/assistant/BOT_HUB.md",
		"workspaces/assistant/CLAUDE.md",
		"workspaces/assistant/.agents/skills/pebble-setup/SKILL.md",
		"workspaces/assistant/.claude/skills/pebble-setup/SKILL.md",
		"workspaces/assistant/_shared/USER.md",
		"workspaces/assistant/.git/config",
		"workspaces/assistant/node_modules/pkg/index.js",
		"workspaces/assistant/notes.conflict-macbook.md",
		"workspaces/assistant/data.db",
		"media/img_123.png",
		"state/media",
		"state/media/",
		"state/media/../hub.db",
		"state/media/../tailcat-identity.json",
		"state/media/.env",
		"state/media/.pebble/context.json",
		"state/media/leak.db",
		"state/media/med_1.conflict-host.png",
		"state/hub.db",
		"state/hub.db-wal",
		"state/hub.db-shm",
		"state/tailcat-identity.json",
		"state/mirrors/repo/HEAD",
		"state/worktrees/task1/file.go",
		"config/bots.json",
	}
	for _, p := range blocked {
		if ShouldSyncPath(p) {
			t.Fatalf("expected path %q to be blocked", p)
		}
	}
}

func TestWriteSyncedFileConflictPreservation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	rel := "workspaces/assistant/memory/todo.md"
	abs := filepath.Join(tmp, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte("local-newer"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	_ = os.Chtimes(abs, now, now)

	conflict, err := WriteSyncedFile(tmp, rel, "mac-mini", []byte("remote-older"), now.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if conflict != "workspaces/assistant/memory/todo.conflict-mac-mini.md" {
		t.Fatalf("unexpected conflict path: %q", conflict)
	}
	gotMain, _ := os.ReadFile(abs)
	if string(gotMain) != "local-newer" {
		t.Fatalf("expected local-newer to remain main, got %q", gotMain)
	}
	gotConflict, _ := os.ReadFile(filepath.Join(tmp, filepath.FromSlash(conflict)))
	if string(gotConflict) != "remote-older" {
		t.Fatalf("expected remote-older in conflict file, got %q", gotConflict)
	}
}

func TestPeerPullAndPushSync(t *testing.T) {
	t.Parallel()
	primaryDir := t.TempDir()
	standbyDir := t.TempDir()

	primaryCfg := &config.HubConfig{
		ProjectRoot:    primaryDir,
		SharedDir:      filepath.Join(primaryDir, "workspaces", "_shared"),
		DefaultHarness: "opencode",
		Bots: []config.BotConfig{
			{ID: "assistant", Name: "Mini Assistant", Workspace: filepath.Join(primaryDir, "workspaces", "assistant"), Harness: "opencode", Model: "m1"},
		},
	}
	standbyCfg := &config.HubConfig{
		ProjectRoot:    standbyDir,
		SharedDir:      filepath.Join(standbyDir, "workspaces", "_shared"),
		DefaultHarness: "claude",
		DefaultModel:   "sonnet",
		Bots:           []config.BotConfig{},
	}

	if err := os.MkdirAll(filepath.Join(primaryDir, "workspaces", "_shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(primaryDir, "workspaces", "_shared", "USER.md"), []byte("user prefs"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(primaryDir, "workspaces", "assistant"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(primaryDir, "workspaces", "assistant", "AGENTS.md"), []byte("be helpful"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(primaryDir, "workspaces", "assistant", "opencode.json"), []byte("{}"), 0o644)
	_ = os.WriteFile(filepath.Join(primaryDir, "workspaces", "assistant", ".env"), []byte("SECRET=1"), 0o600)
	_ = os.MkdirAll(filepath.Join(primaryDir, "workspaces", "assistant", ".pebble"), 0o700)
	_ = os.WriteFile(filepath.Join(primaryDir, "workspaces", "assistant", ".pebble", "context.json"), []byte(`{"version":1,"apiToken":"secret"}`), 0o600)

	mux := http.NewServeMux()
	primarySvc := New(primaryCfg)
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
	if err != nil {
		t.Fatal(err)
	}
	if summary.FilesSynced != 2 || summary.PortableBots != 1 {
		t.Fatalf("unexpected sync summary: %+v", summary)
	}
	if len(standbyCfg.Bots) != 1 || standbyCfg.Bots[0].Harness != "claude" || standbyCfg.Bots[0].Model != "sonnet" {
		t.Fatalf("expected standby bot to inherit local harness/model, got %+v", standbyCfg.Bots)
	}
	if _, err := os.Stat(filepath.Join(standbyDir, "workspaces", "assistant", "AGENTS.md")); err != nil {
		t.Fatalf("expected AGENTS.md synced: %v", err)
	}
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
	ctx := context.Background()
	bareDir := t.TempDir()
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

	primaryCfg := &config.HubConfig{
		ProjectRoot: primaryDir,
		Sync: &config.SyncConfig{
			Role: "primary",
			Git:  &config.SyncGitConfig{Enabled: true, RepoURL: bareDir, Branch: "main"},
		},
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops Bot", Harness: "opencode", Model: "m1"},
		},
	}

	pushRes, err := CheckpointPush(ctx, primaryCfg, "mac-mini")
	if err != nil {
		t.Fatalf("CheckpointPush failed: %v", err)
	}
	if !pushRes.Committed || !pushRes.Pushed {
		t.Fatalf("expected committed and pushed, got %+v", pushRes)
	}

	lsFiles, err := runGit(ctx, primaryDir, "ls-files")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(lsFiles, ".env") || strings.Contains(lsFiles, ".pebble") || strings.Contains(lsFiles, "hub.db") {
		t.Fatalf("sensitive files leaked into git: %s", lsFiles)
	}

	standbyDir := t.TempDir()
	standbyCfg := &config.HubConfig{
		ProjectRoot:    standbyDir,
		DefaultHarness: "claude",
		DefaultModel:   "sonnet",
		Sync: &config.SyncConfig{
			Role: "standby",
			Git:  &config.SyncGitConfig{Enabled: true, RepoURL: bareDir, Branch: "main"},
		},
	}
	pullRes, err := CheckpointPull(ctx, standbyCfg)
	if err != nil {
		t.Fatalf("CheckpointPull failed: %v", err)
	}
	if !pullRes.Pulled || !pullRes.ConfigChange || len(pullRes.AddedBots) != 1 || pullRes.AddedBots[0] != "ops" {
		t.Fatalf("unexpected pull result: %+v", pullRes)
	}
	gotUser, err := os.ReadFile(filepath.Join(standbyDir, "workspaces", "_shared", "USER.md"))
	if err != nil || string(gotUser) != "shared rules" {
		t.Fatalf("expected USER.md restored, got %q (%v)", gotUser, err)
	}
}

func TestWebDAVReadOnlyAndPropfind(t *testing.T) {
	t.Parallel()
	wsRoot := t.TempDir()
	_ = os.MkdirAll(filepath.Join(wsRoot, "assistant"), 0o755)
	_ = os.WriteFile(filepath.Join(wsRoot, "assistant", "AGENTS.md"), []byte("hello dav"), 0o644)
	_ = os.WriteFile(filepath.Join(wsRoot, "assistant", ".env"), []byte("SECRET=1"), 0o600)
	_ = os.MkdirAll(filepath.Join(wsRoot, "assistant", ".pebble"), 0o700)
	_ = os.WriteFile(filepath.Join(wsRoot, "assistant", ".pebble", "context.json"), []byte(`{"apiToken":"secret"}`), 0o600)

	h := NewWebDAVHandler(wsRoot, true)

	req := httptest.NewRequest("PROPFIND", "/assistant/", nil)
	req.Header.Set("Depth", "1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMultiStatus {
		t.Fatalf("PROPFIND status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "AGENTS.md") || strings.Contains(rec.Body.String(), ".env") || strings.Contains(rec.Body.String(), ".pebble") {
		t.Fatalf("unexpected PROPFIND body:\n%s", rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/assistant/.pebble/context.json", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on GET .pebble/context.json, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/assistant/AGENTS.md", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "hello dav" {
		t.Fatalf("GET AGENTS.md status=%d body=%q", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPut, "/assistant/new.txt", strings.NewReader("nope"))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on read-only PUT, got %d", rec.Code)
	}
}

func TestBidirectionalDeltaSyncWithStores(t *testing.T) {
	t.Parallel()
	primaryDir := t.TempDir()
	standbyDir := t.TempDir()

	pStore, err := state.NewStore(filepath.Join(primaryDir, "state", "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer pStore.Close()
	sStore, err := state.NewStore(filepath.Join(standbyDir, "state", "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer sStore.Close()

	_, _ = pStore.AppendMessage(state.ChatMessage{
		ID:        "p_msg_1",
		BotID:     "assistant",
		Role:      "user",
		Text:      "from primary",
		CreatedAt: "2026-11-24T01:00:00Z",
	})
	_, _ = pStore.RecordRoutineRun(state.RoutineRun{
		ID:         "p_run_1",
		BotID:      "assistant",
		RoutineID:  "check",
		StartedAt:  "2026-11-24T01:01:00Z",
		FinishedAt: "2026-11-24T01:01:01Z",
	})

	primaryCfg := &config.HubConfig{
		ProjectRoot:    primaryDir,
		SharedDir:      filepath.Join(primaryDir, "workspaces", "_shared"),
		DefaultHarness: "opencode",
		Bots: []config.BotConfig{
			{ID: "assistant", Name: "Assistant", Workspace: filepath.Join(primaryDir, "workspaces", "assistant")},
		},
	}
	standbyCfg := &config.HubConfig{
		ProjectRoot:    standbyDir,
		SharedDir:      filepath.Join(standbyDir, "workspaces", "_shared"),
		DefaultHarness: "claude",
	}

	mux := http.NewServeMux()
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
		_ = json.NewEncoder(w).Encode(state.SyncDelta{
			Messages:      msgs,
			NextMsgCursor: nextMsg,
			RoutineRuns:   runs,
			NextRunCursor: nextRun,
		})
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
	pullSum, err := standbySvc.PullFromPeer(context.Background(), srv.Client(), srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if pullSum.MessagesSynced != 1 || pullSum.RoutineRunsSynced != 1 {
		t.Fatalf("expected 1 msg and 1 run pulled, got %+v", pullSum)
	}

	_, _ = sStore.AppendMessage(state.ChatMessage{
		ID:        "s_msg_2",
		BotID:     "assistant",
		Role:      "user",
		Text:      "from standby takeover",
		CreatedAt: "2026-11-24T01:05:00Z",
	})
	pushSum, err := standbySvc.PushToPeer(context.Background(), srv.Client(), srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if pushSum.MessagesSynced != 1 {
		t.Fatalf("expected 1 new message pushed back, got %+v", pushSum)
	}

	pushSum2, err := standbySvc.PushToPeer(context.Background(), srv.Client(), srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if pushSum2.MessagesSynced != 0 || pushSum2.RoutineRunsSynced != 0 {
		t.Fatalf("expected 0 synced on second push, got %+v", pushSum2)
	}
}

func TestRebuildWorkspaceGlueProvisionsPebbleSetupSkill(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfg := &config.HubConfig{
		ProjectRoot: root,
		SharedDir:   filepath.Join(root, "workspaces", "_shared"),
		Bots: []config.BotConfig{
			{ID: "oc", Harness: "opencode", Workspace: filepath.Join(root, "workspaces", "oc")},
			{ID: "cl", Harness: "claude", Workspace: filepath.Join(root, "workspaces", "cl")},
		},
	}
	if err := RebuildWorkspaceGlue(cfg); err != nil {
		t.Fatal(err)
	}
	for _, b := range cfg.Bots {
		if _, err := os.Stat(filepath.Join(b.Workspace, ".agents", "skills", config.PebbleSetupSkillName, "SKILL.md")); err != nil {
			t.Fatalf("expected shared pebble-setup skill in %s: %v", b.ID, err)
		}
	}
	if _, err := os.Stat(filepath.Join(cfg.Bots[1].Workspace, ".claude", "skills", config.PebbleSetupSkillName, "SKILL.md")); err != nil {
		t.Fatalf("expected claude pebble-setup skill: %v", err)
	}
}

func TestEnsureGitIgnoreMigratesLegacyBlock(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	giPath := filepath.Join(root, ".gitignore")
	initial := "# user notes\ncustom-ignore/\n\n# bot-hub-sync:begin\n.env\n**/BOT_HUB.md\n# bot-hub-sync:end\n\n# tail\nlocal.tmp\n"
	if err := os.WriteFile(giPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureGitIgnore(root); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(giPath)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if strings.Contains(s, "bot-hub-sync") {
		t.Fatalf("expected legacy bot-hub-sync block migrated:\n%s", s)
	}
	if strings.Count(s, gitIgnoreBegin) != 1 || !strings.Contains(s, "**/PEBBLE.md") || !strings.Contains(s, "**/BOT_HUB.md") || !strings.Contains(s, "**/.pebble/") {
		t.Fatalf("unexpected migrated .gitignore:\n%s", s)
	}
	if !strings.Contains(s, "custom-ignore/") || !strings.Contains(s, "local.tmp") {
		t.Fatalf("expected user .gitignore entries preserved:\n%s", s)
	}
}

func TestShouldSyncPathCaseInsensitiveAndMCPConfigs(t *testing.T) {
	t.Parallel()
	blocked := []string{
		"workspaces/assistant/OPENCODE.JSON",
		"workspaces/assistant/OpenCode.Json",
		"workspaces/assistant/.agents/mcp_config.json",
		"workspaces/assistant/.AGENTS/MCP_CONFIG.JSON",
		"workspaces/assistant/.pi/mcp.json",
		"workspaces/assistant/.PI/MCP.JSON",
		"workspaces/assistant/.PEBBLE/context.json",
		"workspaces/assistant/.ENV",
		"workspaces/assistant/.Env.Local",
		"workspaces/assistant/.GIT/config",
		"workspaces/assistant/claude.md",
		"workspaces/assistant/pebble.md",
	}
	for _, p := range blocked {
		if ShouldSyncPath(p) {
			t.Fatalf("expected %q to be blocked case-insensitively", p)
		}
	}
}

func TestGitCheckpointBlocksMCPConfigs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bareDir := t.TempDir()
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

	cfg := &config.HubConfig{
		ProjectRoot: root,
		Sync: &config.SyncConfig{
			Role: "primary",
			Git:  &config.SyncGitConfig{Enabled: true, RepoURL: bareDir, Branch: "main"},
		},
		Bots: []config.BotConfig{{ID: "ops", Name: "Ops"}},
	}

	if _, err := CheckpointPush(ctx, cfg, "host-1"); err != nil {
		t.Fatalf("CheckpointPush failed: %v", err)
	}
	lsFiles, err := runGit(ctx, root, "ls-files")
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"mcp_config.json", ".pi/mcp.json", "opencode.json"} {
		if strings.Contains(strings.ToLower(lsFiles), forbidden) {
			t.Fatalf("sensitive config %q leaked into git:\n%s", forbidden, lsFiles)
		}
	}
}

func TestSyncerAndWebDAVRejectSymlinks(t *testing.T) {
	t.Parallel()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	wsDir := filepath.Join(root, "workspaces", "assistant")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(wsDir, "dirlink")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(wsDir, "filelink.txt")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	for _, rel := range []string{
		"workspaces/assistant/dirlink/secret.txt",
		"workspaces/assistant/filelink.txt",
	} {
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
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/assistant/dirlink/secret.txt", ""},
		{http.MethodHead, "/assistant/dirlink/secret.txt", ""},
		{"PROPFIND", "/assistant/dirlink/", ""},
		{http.MethodPut, "/assistant/dirlink/secret.txt", "overwrite"},
		{http.MethodPut, "/assistant/dirlink/newfile.txt", "create"},
		{"MKCOL", "/assistant/dirlink/newdir", ""},
		{http.MethodDelete, "/assistant/dirlink/secret.txt", ""},
		{http.MethodGet, "/assistant/filelink.txt", ""},
		{http.MethodPut, "/assistant/filelink.txt", "overwrite"},
		{http.MethodDelete, "/assistant/filelink.txt", ""},
		{http.MethodGet, "/assistant/OPENCODE.JSON", ""},
		{http.MethodGet, "/assistant/.AGENTS/MCP_CONFIG.JSON", ""},
		{http.MethodGet, "/assistant/.PI/MCP.JSON", ""},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		dav.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("WebDAV %s %s = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}

	got, err := os.ReadFile(outsideFile)
	if err != nil || string(got) != "top-secret" {
		t.Fatalf("outside file modified or deleted: content=%q err=%v", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "newfile.txt")); !os.IsNotExist(err) {
		t.Fatal("outside newfile.txt was created via symlink")
	}
}

func TestResolvePeerTokenOriginGuard(t *testing.T) {
	t.Parallel()
	svc := New(&config.HubConfig{
		Sync: &config.SyncConfig{
			PeerURL:   "https://peer.example.com:8443/prefix",
			PeerToken: "stored-secret-token",
		},
	})

	base, tok, _ := svc.resolvePeer(nil, "", "")
	if base != "https://peer.example.com:8443/prefix" || tok != "stored-secret-token" {
		t.Fatalf("empty peerUrl resolved (%q, %q)", base, tok)
	}

	base, tok, _ = svc.resolvePeer(nil, "https://PEER.EXAMPLE.COM:8443/", "")
	if base != "https://PEER.EXAMPLE.COM:8443" || tok != "stored-secret-token" {
		t.Fatalf("same-origin resolved (%q, %q)", base, tok)
	}

	for _, foreign := range []string{
		"https://attacker.example:8443",
		"https://peer.example.com:9999",
		"http://peer.example.com:8443",
	} {
		_, tok, _ = svc.resolvePeer(nil, foreign, "")
		if tok != "" {
			t.Fatalf("foreign peerUrl %q leaked stored PeerToken %q", foreign, tok)
		}
		_, tok, _ = svc.resolvePeer(nil, foreign, "explicit-token")
		if tok != "explicit-token" {
			t.Fatalf("explicit token not preserved for %q: got %q", foreign, tok)
		}
	}
}

func TestBidirectionalEchoPreventionAndLogicalSessionSync(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	aDir := filepath.Join(dir, "host-a")
	bDir := filepath.Join(dir, "host-b")

	aStore, err := state.NewStore(filepath.Join(aDir, "state", "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer aStore.Close()
	_ = aStore.SetMeta("sync_host_id", "host-a")

	bStore, err := state.NewStore(filepath.Join(bDir, "state", "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer bStore.Close()
	_ = bStore.SetMeta("sync_host_id", "host-b")

	// Host A creates a session with host-local runtime_session_id and a message with OriginHost="host-a".
	sessA, err := aStore.EnsureActiveSession("assistant", "opencode", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := aStore.RecordTurnDetail(sessA.ID, state.TurnRecordUpdate{
		RuntimeSessionID: "rt_hostA_only",
		Harness:          "opencode",
		Model:            "sonnet",
		PromptTitle:      "Cluster sync design",
		CostUSD:          0.08,
		IncrementTurn:    true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := aStore.AppendMessage(state.ChatMessage{
		ID:         "msg_a1",
		SessionID:  sessA.ID,
		BotID:      "assistant",
		Turn:       1,
		Role:       "user",
		Text:       "hello from host A",
		OriginHost: "host-a",
		CreatedAt:  "2026-12-12T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	aCfg := &config.HubConfig{
		ProjectRoot:    aDir,
		SharedDir:      filepath.Join(aDir, "workspaces", "_shared"),
		DefaultHarness: "opencode",
		Bots: []config.BotConfig{
			{ID: "assistant", Name: "Assistant", Workspace: filepath.Join(aDir, "workspaces", "assistant")},
		},
	}
	bCfg := &config.HubConfig{
		ProjectRoot:    bDir,
		SharedDir:      filepath.Join(bDir, "workspaces", "_shared"),
		DefaultHarness: "claude",
	}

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
		afterRun := r.URL.Query().Get("afterRunAt")
		afterSess := r.URL.Query().Get("afterSessionAt")
		excludeOrigin := r.URL.Query().Get("excludeOrigin")
		lastGetExcludeOrigin = excludeOrigin
		msgs, nextMsg, _ := aStore.ExportMessagesSinceExcludingOrigin(afterMsg, 500, excludeOrigin)
		runs, nextRun, _ := aStore.ExportRoutineRunsSince(afterRun, 500)
		sessions, nextSess, _ := aStore.ExportSessionsSince(afterSess, 500)
		_ = json.NewEncoder(w).Encode(state.SyncDelta{
			Messages:          msgs,
			NextMsgCursor:     nextMsg,
			RoutineRuns:       runs,
			NextRunCursor:     nextRun,
			Sessions:          sessions,
			NextSessionCursor: nextSess,
		})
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
		_ = json.NewEncoder(w).Encode(map[string]any{
			"messagesInserted":    mIns,
			"routineRunsInserted": rIns,
			"sessionsSynced":      sIns,
		})
	})

	srvA := httptest.NewServer(mux)
	defer srvA.Close()

	bSvc := NewWithStore(bCfg, bStore)

	// 1. Host B pulls from Host A -> receives session (without runtime_session_id) and msg_a1.
	pullSum, err := bSvc.PullFromPeer(context.Background(), srvA.Client(), srvA.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if lastGetExcludeOrigin != "host-b" {
		t.Fatalf("expected pullDelta to send excludeOrigin=host-b, got %q", lastGetExcludeOrigin)
	}
	if pullSum.MessagesSynced != 1 || pullSum.SessionsSynced != 1 {
		t.Fatalf("expected 1 message and 1 session synced on pull, got %+v", pullSum)
	}
	gotSessB, ok := bStore.GetSessionByID(sessA.ID)
	if !ok || gotSessB.RuntimeSessionID != "" || gotSessB.Title != "Cluster sync design" {
		t.Fatalf("unexpected synced session on host B: ok=%v rec=%+v", ok, gotSessB)
	}
	recalledB, err := bStore.RecallSession(state.RecallOptions{BotID: "assistant", SessionID: sessA.ID})
	if err != nil || recalledB.TotalCount != 1 || recalledB.Messages[0].ID != "msg_a1" {
		t.Fatalf("expected RecallSession to work across hosts on B, got %+v err=%v", recalledB, err)
	}

	// 2. Host B adds a local message and pushes back to Host A.
	// msg_a1 (origin=host-a) MUST NOT be echoed back on the wire!
	if _, err := bStore.AppendMessage(state.ChatMessage{
		ID:         "msg_b1",
		SessionID:  sessA.ID,
		BotID:      "assistant",
		Turn:       2,
		Role:       "user",
		Text:       "follow-up from host B",
		OriginHost: "host-b",
		CreatedAt:  "2026-12-12T10:05:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	pushSum, err := bSvc.PushToPeer(context.Background(), srvA.Client(), srvA.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if pushSum.MessagesSynced != 1 {
		t.Fatalf("expected 1 message pushed to host A, got %+v", pushSum)
	}
	if len(pushedToAMsgUIDs) != 1 || pushedToAMsgUIDs[0] != "msg_b1" {
		t.Fatalf("echo prevention failed: pushed message UIDs = %v, want [msg_b1] only", pushedToAMsgUIDs)
	}
	// Host A's local runtime_session_id must remain intact after Host B's push.
	gotSessA, _ := aStore.GetSessionByID(sessA.ID)
	if gotSessA.RuntimeSessionID != "rt_hostA_only" {
		t.Fatalf("host A runtime_session_id corrupted after sync: %+v", gotSessA)
	}
}

func TestPullDeltaDoesNotAdvanceCursorOnImportFailureAndAdvancesOnEchoOnly(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.db")
	store, err := state.NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_ = store.SetMeta("sync_host_id", "host-b")

	cfg := &config.HubConfig{
		ProjectRoot: dir,
		SharedDir:   filepath.Join(dir, "workspaces", "_shared"),
		Bots:        []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: filepath.Join(dir, "workspaces", "assistant")}},
		Sync: &config.SyncConfig{
			PeerURL: "tailscale://host-a.ts.net:3789#token=secret-status-tok",
		},
	}

	echoOnly := false
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sync/portable", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(config.ExportPortable(cfg, "host-a"))
	})
	mux.HandleFunc("GET /api/sync/manifest", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(Manifest{
			HostID: "host-a",
			Files:  []FileEntry{},
		})
	})
	mux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, _ *http.Request) {
		if echoOnly {
			_ = json.NewEncoder(w).Encode(state.SyncDelta{
				Messages:      nil,
				NextMsgCursor: 25,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(state.SyncDelta{
			Sessions: []state.SyncSessionRow{{
				ID:           "sess_pull_1",
				BotID:        "assistant",
				Title:        "Pull retry test",
				Status:       "active",
				CreatedAt:    "2026-12-12T10:00:00.000000000Z",
				LastActiveAt: "2026-12-12T10:00:00.000000000Z",
			}},
			NextSessionCursor: state.FormatSessionSyncCursor("2026-12-12T10:00:00.000000000Z", "sess_pull_1"),
			Messages: []state.SyncMessageRow{{
				RowID:      10,
				MsgUID:     "msg_pull_1",
				SessionID:  "sess_pull_1",
				BotID:      "assistant",
				Turn:       1,
				Role:       "user",
				Text:       "must not be skipped on retry",
				OriginHost: "host-a",
				CreatedAt:  "2026-12-12T10:00:01Z",
			}},
			NextMsgCursor: 10,
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc := NewWithStore(cfg, store)

	// Verify SyncStatus sanitizes embedded PeerURL token.
	st := svc.Status()
	if strings.Contains(st.PeerURL, "secret-status-tok") || st.PeerURL != "tailscale://host-a.ts.net:3789" {
		t.Fatalf("expected sanitized PeerURL in Status(), got %q", st.PeerURL)
	}

	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()

	// 1. Failing ImportSessions must NOT advance msg or session pull cursors.
	if _, err := rawDB.Exec(`
		CREATE TRIGGER fail_session_import BEFORE INSERT ON sessions
		BEGIN SELECT RAISE(ABORT, 'simulated_session_import_failure'); END;
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PullFromPeer(context.Background(), srv.Client(), srv.URL, ""); err == nil {
		t.Fatal("expected PullFromPeer error when ImportSessions fails")
	}
	if cur := store.GetMeta("sync_cursor:pull_msg:host-a"); cur != "" {
		t.Fatalf("pull message cursor advanced despite ImportSessions failure: %q", cur)
	}
	if cur := store.GetMeta("sync_cursor:pull_session:host-a"); cur != "" {
		t.Fatalf("pull session cursor advanced despite ImportSessions failure: %q", cur)
	}
	if _, err := rawDB.Exec(`DROP TRIGGER fail_session_import`); err != nil {
		t.Fatal(err)
	}

	// 2. Failing ImportMessages must NOT advance pull message cursor.
	if _, err := rawDB.Exec(`
		CREATE TRIGGER fail_msg_import BEFORE INSERT ON messages
		BEGIN SELECT RAISE(ABORT, 'simulated_msg_import_failure'); END;
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PullFromPeer(context.Background(), srv.Client(), srv.URL, ""); err == nil {
		t.Fatal("expected PullFromPeer error when ImportMessages fails")
	}
	if cur := store.GetMeta("sync_cursor:pull_msg:host-a"); cur != "" {
		t.Fatalf("pull message cursor advanced despite ImportMessages failure: %q", cur)
	}
	if _, err := rawDB.Exec(`DROP TRIGGER fail_msg_import`); err != nil {
		t.Fatal(err)
	}

	// 3. Retry succeeds and imports the message without skipping it, then advances cursors.
	sum, err := svc.PullFromPeer(context.Background(), srv.Client(), srv.URL, "")
	if err != nil {
		t.Fatalf("retry PullFromPeer failed: %v", err)
	}
	if sum.MessagesSynced != 1 {
		t.Fatalf("expected 1 message imported on retry, got %+v", sum)
	}
	if cur := store.GetMeta("sync_cursor:pull_msg:host-a"); cur != "10" {
		t.Fatalf("expected pull message cursor=10 after successful import, got %q", cur)
	}
	msgs, err := store.ListMessages("assistant", 10)
	if err != nil || len(msgs) != 1 || msgs[0].ID != "msg_pull_1" {
		t.Fatalf("expected msg_pull_1 imported on retry, got %+v err=%v", msgs, err)
	}

	// 4. Echo-only batch (len(Messages)==0 && NextMsgCursor > afterMsgID) still advances cursor cleanly.
	echoOnly = true
	sumEcho, err := svc.PullFromPeer(context.Background(), srv.Client(), srv.URL, "")
	if err != nil {
		t.Fatalf("echo-only PullFromPeer failed: %v", err)
	}
	if sumEcho.MessagesSynced != 0 {
		t.Fatalf("expected 0 messages synced on echo-only batch, got %+v", sumEcho)
	}
	if cur := store.GetMeta("sync_cursor:pull_msg:host-a"); cur != "25" {
		t.Fatalf("expected pull message cursor=25 after echo-only batch, got %q", cur)
	}
}

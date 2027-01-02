package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncFilePutManagedPathReturns413SkipBeforeReadingBody(t *testing.T) {
	t.Parallel()

	srv, _ := newTestServer(t, `{"http":{"apiToken":"tok"},"bots":[{"id":"amber","name":"Amber"}]}`)

	managedPaths := []string{
		"workspaces/amber/.agents/skills/pebble-ripple/SKILL.md",
		"workspaces/amber/.agents/skills/pebble-setup/references/permissions-and-tools.md",
		"workspaces/amber/.claude/skills/pebble-ripple/SKILL.md",
		"workspaces/amber/.agents/rules/pebble.md",
		"workspaces/amber/.agents/rules/user-prefs.md",
	}
	for _, rel := range managedPaths {
		body := &trackingReader{data: []byte("legacy-node-builtin-skill-payload")}
		req := httptest.NewRequest(http.MethodPut, "/api/sync/file?path="+rel+"&host=legacy-peer", body)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()

		srv.srv.Handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("PUT %s status = %d (%s), want 413", rel, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("X-Pebble-Sync-Skip"); got != "managed_path" {
			t.Fatalf("PUT %s X-Pebble-Sync-Skip = %q, want managed_path", rel, got)
		}
		if body.reads != 0 {
			t.Fatalf("PUT %s Read() called %d times, want 0", rel, body.reads)
		}
	}

	// Secret/config/traversal paths MUST still be hard-rejected with 400 Bad Request.
	for _, rel := range []string{
		"workspaces/amber/.env",
		"workspaces/amber/.pebble/context.json",
		"workspaces/amber/opencode.json",
		"workspaces/amber/.agents/mcp_config.json",
		"workspaces/amber/.pi/mcp.json",
		"state/hub.db",
		"../secret.txt",
	} {
		req := httptest.NewRequest(http.MethodPut, "/api/sync/file?path="+rel+"&host=legacy-peer", strings.NewReader("bad"))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()

		srv.srv.Handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("PUT %s status = %d (%s), want 400", rel, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("X-Pebble-Sync-Skip"); got != "" {
			t.Fatalf("PUT %s unexpectedly set X-Pebble-Sync-Skip=%q", rel, got)
		}
	}
}

func TestNewHTTPServerAutoHealsManagedConflictsBeforeSystemAlerts(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	// Seed stale managed conflicts from before upgrade.
	for _, rel := range []string{
		"workspaces/amber/.agents/skills/pebble-ripple/SKILL.md",
		"workspaces/amber/.agents/skills/pebble-setup/references/permissions-and-tools.md",
	} {
		copyRel := strings.TrimSuffix(rel, ".md") + ".conflict-predator.md"
		absCopy := filepath.Join(dir, filepath.FromSlash(copyRel))
		if err := os.MkdirAll(filepath.Dir(absCopy), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(absCopy, []byte("stale conflict copy"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if _, err := st.RecordSyncConflict(state.SyncConflict{
			Path:         rel,
			LocalHost:    "mac-mini",
			RemoteHost:   "predator",
			WinnerSHA:    "aaa",
			ConflictSHA:  "bbb",
			ConflictPath: copyRel,
		}); err != nil {
			t.Fatalf("RecordSyncConflict: %v", err)
		}
	}

	cfg := &config.HubConfig{
		ProjectRoot: dir,
		SharedDir:   filepath.Join(dir, "workspaces", "_shared"),
		StateFile:   filepath.Join(dir, "state", "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "tok"},
	}
	h := hub.New(cfg, st, nil, harness.NewRegistry())
	defer h.Close()

	srv := NewHTTPServer(h, cfg.HTTP)
	_ = srv

	// ActiveSystemAlerts must report 0 file_conflict alerts right after server init.
	for _, a := range h.ActiveSystemAlerts() {
		if a.Code == hub.SystemAlertCodeFileConflict {
			t.Fatalf("expected stale managed conflicts auto-healed before system alerts, still got %+v", a)
		}
	}
	if unresolved, err := st.ListSyncConflicts(false); err != nil || len(unresolved) != 0 {
		t.Fatalf("expected 0 unresolved conflicts after NewHTTPServer, got %d err=%v", len(unresolved), err)
	}
}

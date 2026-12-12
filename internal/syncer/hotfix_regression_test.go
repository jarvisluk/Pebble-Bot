package syncer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"bot-hub/internal/config"
)

func TestSyncerUsesApplyAndExportPortableCallbacks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfg := &config.HubConfig{
		ProjectRoot: root,
		SharedDir:   filepath.Join(root, "workspaces", "_shared"),
		Bots:        []config.BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(root, "workspaces", "a")}},
	}
	svc := New(cfg)

	var applyCalls atomic.Int32
	var exportCalls atomic.Int32
	svc.SetApplyPortableFunc(func(bundle config.PortableBundle) (bool, []string, []string, *config.HubConfig, error) {
		applyCalls.Add(1)
		snap := &config.HubConfig{
			ProjectRoot: root,
			SharedDir:   filepath.Join(root, "workspaces", "_shared"),
			Bots:        []config.BotConfig{{ID: "synced-bot", Name: "Synced", Workspace: filepath.Join(root, "workspaces", "synced-bot")}},
		}
		return true, []string{"synced-bot"}, nil, snap, nil
	})
	svc.SetExportPortableFunc(func(sourceHost string) config.PortableBundle {
		exportCalls.Add(1)
		return config.PortableBundle{
			Version:    1,
			SourceHost: sourceHost,
			Bots:       []config.PortableBotConfig{{ID: "from-callback", Name: "From Callback"}},
		}
	})

	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/sync/portable":
			_ = json.NewEncoder(w).Encode(config.PortableBundle{
				Version: 1,
				Bots:    []config.PortableBotConfig{{ID: "synced-bot", Name: "Synced"}},
			})
		case "/api/sync/manifest":
			_ = json.NewEncoder(w).Encode(Manifest{HostID: "peer-1"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer peerSrv.Close()

	sum, err := svc.PullFromPeer(context.Background(), peerSrv.Client(), peerSrv.URL, "")
	if err != nil {
		t.Fatalf("PullFromPeer failed: %v", err)
	}
	if !sum.ConfigChanged || applyCalls.Load() != 1 {
		t.Fatalf("expected PullFromPeer to invoke applyPortableFn once, calls=%d sum=%+v", applyCalls.Load(), sum)
	}
	if _, err := os.Stat(filepath.Join(root, "workspaces", "synced-bot")); err != nil {
		t.Fatalf("expected RebuildWorkspaceGlue to use detached cfgSnap for synced-bot: %v", err)
	}

	if _, err := svc.CheckpointPush(context.Background()); err != nil {
		t.Fatalf("CheckpointPush failed: %v", err)
	}
	if exportCalls.Load() != 1 {
		t.Fatalf("expected CheckpointPush to invoke exportPortableFn once, got %d", exportCalls.Load())
	}
	portableRaw, err := os.ReadFile(filepath.Join(root, "config", "portable.json"))
	if err != nil || !strings.Contains(string(portableRaw), "from-callback") {
		t.Fatalf("expected portable.json exported via callback, err=%v body=%s", err, string(portableRaw))
	}
	if _, err := svc.CheckpointPull(context.Background()); err != nil {
		t.Fatalf("CheckpointPull failed: %v", err)
	}
	if applyCalls.Load() != 2 {
		t.Fatalf("expected CheckpointPull to invoke applyPortableFn (total 2), got %d", applyCalls.Load())
	}
}

func TestWebDAVMountPrefixFilteredDeleteAndSymlinkRejection(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	wsRoot := filepath.Join(root, "workspaces")
	botDir := filepath.Join(wsRoot, "bot1")
	outsideSecret := filepath.Join(root, "host-secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	mustWrite := func(rel, content string) {
		p := filepath.Join(wsRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("bot1/notes.md", "hello")
	mustWrite("bot1/memory/items/fact.md", "fact")
	mustWrite("bot1/.pebble/context.json", `{"botId":"bot1"}`)
	mustWrite("bot1/.env", "API_KEY=secret")
	mustWrite("bot1/opencode.json", `{"mcp":{}}`)
	mustWrite("bot1/.agents/mcp_config.json", `{"mcpServers":{}}`)
	if err := os.MkdirAll(filepath.Join(wsRoot, "_shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(wsRoot, "_shared"), filepath.Join(botDir, "_shared")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSecret, filepath.Join(botDir, "escape.md")); err != nil {
		t.Fatal(err)
	}

	dav := http.StripPrefix("/webdav", NewWebDAVHandlerWithPrefix(wsRoot, "/webdav", false))

	req := httptest.NewRequest("PROPFIND", "/webdav/bot1", nil)
	req.Header.Set("Depth", "1")
	rec := httptest.NewRecorder()
	dav.ServeHTTP(rec, req)
	if rec.Code != http.StatusMultiStatus {
		t.Fatalf("PROPFIND status = %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<D:href>/webdav/bot1/</D:href>") || !strings.Contains(body, "<D:href>/webdav/bot1/notes.md</D:href>") {
		t.Fatalf("expected /webdav mount prefix in PROPFIND hrefs:\n%s", body)
	}

	putReq := httptest.NewRequest(http.MethodPut, "/webdav/bot1/escape.md", strings.NewReader("pwned"))
	putRec := httptest.NewRecorder()
	dav.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusForbidden {
		t.Fatalf("PUT through symlink status = %d, want 403", putRec.Code)
	}
	if raw, _ := os.ReadFile(outsideSecret); string(raw) != "top-secret" {
		t.Fatalf("outside secret was modified through WebDAV symlink: %q", string(raw))
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/webdav/bot1", nil)
	delRec := httptest.NewRecorder()
	dav.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /webdav/bot1 status = %d: %s", delRec.Code, delRec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(botDir, "notes.md")); !os.IsNotExist(err) {
		t.Fatalf("expected syncable notes.md deleted, got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(botDir, "memory", "items", "fact.md")); !os.IsNotExist(err) {
		t.Fatalf("expected syncable memory/items/fact.md deleted, got err=%v", err)
	}
	for _, preserved := range []string{
		".pebble/context.json",
		".env",
		"opencode.json",
		".agents/mcp_config.json",
		"_shared",
	} {
		if _, err := os.Lstat(filepath.Join(botDir, filepath.FromSlash(preserved))); err != nil {
			t.Fatalf("DELETE /webdav/bot1 destroyed excluded/sensitive entry %q: %v", preserved, err)
		}
	}
}

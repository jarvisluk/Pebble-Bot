package syncer

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSyncerUsesApplyAndExportPortableCallbacks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfg := &config.HubConfig{ProjectRoot: root, SharedDir: filepath.Join(root, "workspaces", "_shared"), Bots: []config.BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(root, "workspaces", "a")}}}
	svc := New(cfg)
	var applyCalls, exportCalls atomic.Int32
	svc.SetApplyPortableFunc(func(bundle config.PortableBundle) (bool, []string, []string, *config.HubConfig, error) {
		applyCalls.Add(1)
		snap := &config.HubConfig{ProjectRoot: root, SharedDir: filepath.Join(root, "workspaces", "_shared"), Bots: []config.BotConfig{{ID: "synced-bot", Name: "Synced", Workspace: filepath.Join(root, "workspaces", "synced-bot")}}}
		return true, []string{"synced-bot"}, nil, snap, nil
	})
	svc.SetExportPortableFunc(func(sourceHost string) config.PortableBundle {
		exportCalls.Add(1)
		return config.PortableBundle{Version: 1, SourceHost: sourceHost, Bots: []config.PortableBotConfig{{ID: "from-callback", Name: "From Callback"}}}
	})
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/sync/portable":
			_ = json.NewEncoder(w).Encode(config.PortableBundle{Version: 1, Bots: []config.PortableBotConfig{{ID: "synced-bot", Name: "Synced"}}})
		case "/api/sync/manifest":
			_ = json.NewEncoder(w).Encode(Manifest{HostID: "peer-1"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer peerSrv.Close()
	sum, err := svc.PullFromPeer(context.Background(), peerSrv.Client(), peerSrv.URL, "")
	tbFailIf(t, err != nil, "PullFromPeer failed: %v", err)
	tbLazyF(t, !sum.ConfigChanged || applyCalls.Load() != 1, "expected PullFromPeer to invoke applyPortableFn once, calls=%d sum=%+v", func() []any { return []any{applyCalls.Load(), sum} })
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(root, "workspaces", "synced-bot"))), "expected RebuildWorkspaceGlue to use detached cfgSnap for synced-bot: %v")
	tbMustf(t, tbDrop1(svc.CheckpointPush(context.Background())), "CheckpointPush failed: %v")
	tbLazyF(t, exportCalls.Load() != 1, "expected CheckpointPush to invoke exportPortableFn once, got %d", func() []any { return []any{exportCalls.Load()} })
	portableRaw, err := os.ReadFile(filepath.Join(root, "config", "portable.json"))
	tbFailIf(t, err != nil || !strings.Contains(string(portableRaw), "from-callback"), "expected portable.json exported via callback, err=%v body=%s", err, string(portableRaw))
	tbMustf(t, tbDrop1(svc.CheckpointPull(context.Background())), "CheckpointPull failed: %v")
	tbLazyF(t, applyCalls.Load() != 2, "expected CheckpointPull to invoke applyPortableFn (total 2), got %d", func() []any { return []any{applyCalls.Load()} })
}
func TestWebDAVMountPrefixFilteredDeleteAndSymlinkRejection(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	wsRoot := filepath.Join(root, "workspaces")
	botDir, outsideSecret := filepath.Join(wsRoot, "bot1"), filepath.Join(root, "host-secret.txt")
	tbMust(t, os.WriteFile(outsideSecret, []byte("top-secret"), 0o600))
	mustWrite := func(rel, content string) {
		p := filepath.Join(wsRoot, filepath.FromSlash(rel))
		tbMust(t, os.MkdirAll(filepath.Dir(p), 0o755))
		tbMust(t, os.WriteFile(p, []byte(content), 0o600))
	}
	mustWrite("bot1/notes.md", "hello")
	mustWrite("bot1/memory/items/fact.md", "fact")
	mustWrite("bot1/.pebble/context.json", `{"botId":"bot1"}`)
	mustWrite("bot1/.env", "API_KEY=secret")
	mustWrite("bot1/opencode.json", `{"mcp":{}}`)
	mustWrite("bot1/.agents/mcp_config.json", `{"mcpServers":{}}`)
	tbMust(t, os.MkdirAll(filepath.Join(wsRoot, "_shared"), 0o755))
	tbMust(t, os.Symlink(filepath.Join(wsRoot, "_shared"), filepath.Join(botDir, "_shared")))
	tbMust(t, os.Symlink(outsideSecret, filepath.Join(botDir, "escape.md")))
	dav, req := http.StripPrefix("/webdav", NewWebDAVHandlerWithPrefix(wsRoot, "/webdav", false)), httptest.NewRequest("PROPFIND", "/webdav/bot1", nil)
	req.Header.Set("Depth", "1")
	rec := httptest.NewRecorder()
	dav.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusMultiStatus, "PROPFIND status = %d: %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	body := rec.Body.String()
	tbFailIf(t, !strings.Contains(body, "<D:href>/webdav/bot1/</D:href>") || !strings.Contains(body, "<D:href>/webdav/bot1/notes.md</D:href>"), "expected /webdav mount prefix in PROPFIND hrefs:\n%s", body)
	putReq, putRec := httptest.NewRequest(http.MethodPut, "/webdav/bot1/escape.md", strings.NewReader("pwned")), httptest.NewRecorder()
	dav.ServeHTTP(putRec, putReq)
	tbFailIf(t, putRec.Code != http.StatusForbidden, "PUT through symlink status = %d, want 403", putRec.Code)
	if raw, _ := os.ReadFile(outsideSecret); string(raw) != "top-secret" {
		t.Fatalf("outside secret was modified through WebDAV symlink: %q", string(raw))
	}
	delReq, delRec := httptest.NewRequest(http.MethodDelete, "/webdav/bot1", nil), httptest.NewRecorder()
	dav.ServeHTTP(delRec, delReq)
	tbLazyF(t, delRec.Code != http.StatusNoContent, "DELETE /webdav/bot1 status = %d: %s", func() []any { return []any{delRec.Code, delRec.Body.String()} })
	if _, err := os.Stat(filepath.Join(botDir, "notes.md")); !os.IsNotExist(err) {
		t.Fatalf("expected syncable notes.md deleted, got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(botDir, "memory", "items", "fact.md")); !os.IsNotExist(err) {
		t.Fatalf("expected syncable memory/items/fact.md deleted, got err=%v", err)
	}
	for _, preserved := range []string{".pebble/context.json", ".env", "opencode.json", ".agents/mcp_config.json", "_shared"} {
		if _, err := os.Lstat(filepath.Join(botDir, filepath.FromSlash(preserved))); err != nil {
			t.Fatalf("DELETE /webdav/bot1 destroyed excluded/sensitive entry %q: %v", preserved, err)
		}
	}
}

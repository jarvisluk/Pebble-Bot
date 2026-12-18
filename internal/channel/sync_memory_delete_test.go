package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIsSyncedMemoryFile(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"workspaces/_shared/memory/m_123.md", true},
		{"workspaces/main/memory/note.markdown", true},
		{"memory/note.md", true},
		{"workspaces/_shared/memory/image.png", false},
		{"workspaces/main/notes/readme.md", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isSyncedMemoryFile(tc.path); got != tc.want {
			t.Fatalf("isSyncedMemoryFile(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestHandleSyncFilePutDeletedPrunesMemoryIndex(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatalf("NewMessageStore: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}},
	}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())

	ctx := context.Background()
	saved, err := h.MemorySave(ctx, "", hub.MemorySaveRequest{
		SaveReq: memory.SaveReq{
			Scope: memory.ScopeGlobal,
			Kind:  memory.KindFact,
			Title: "Wan Stress Forget Sync",
			Text:  "Should be pruned on remote synced delete",
		},
	})
	if err != nil {
		t.Fatalf("MemorySave: %v", err)
	}
	rel := filepath.ToSlash(filepath.Join("workspaces", saved.Path))
	absPath := filepath.Join(h.Config().ProjectRoot, "workspaces", saved.Path)

	// Confirm item exists in memory index before remote delete.
	if _, err := h.MemoryGet(ctx, "", memory.GetOpts{ID: saved.Item.ID}); err != nil {
		t.Fatalf("MemoryGet before delete: %v", err)
	}

	// Build manifest so local SyncFileRecord tracks the saved file (as happens after initial sync).
	mRec := httptest.NewRecorder()
	srv.handleSyncManifest(mRec, httptest.NewRequest(http.MethodGet, "/api/sync/manifest", nil))
	if mRec.Code != http.StatusOK {
		t.Fatalf("handleSyncManifest status = %d", mRec.Code)
	}
	localHost := srv.syncService().HostID()
	remoteVC := `{"` + localHost + `":1,"remote-peer":2}`

	// Simulate remote peer pushing a hard-delete via PUT /api/sync/file?deleted=1.
	reqURL := "/api/sync/file?path=" + url.QueryEscape(rel) + "&deleted=1&host=remote-peer&vc=" + url.QueryEscape(remoteVC)
	req := httptest.NewRequest(http.MethodPut, reqURL, nil)
	rec := httptest.NewRecorder()
	srv.handleSyncFilePut(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("handleSyncFilePut status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// File on disk must be removed immediately and memory_docs index must be
	// pruned by the debounced async memory disk sync worker.
	if _, statErr := os.Stat(absPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected file %s to be deleted, statErr=%v", absPath, statErr)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := h.MemoryGet(ctx, "", memory.GetOpts{ID: saved.Item.ID}); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected MemoryGet(%s) to fail after synced delete, but item still exists in index", saved.Item.ID)
		}
		time.Sleep(15 * time.Millisecond) // archcheck:allow
	}
}

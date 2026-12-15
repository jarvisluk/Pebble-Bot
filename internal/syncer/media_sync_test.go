package syncer_test

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestConfigMediaPathHelpers(t *testing.T) {
	t.Parallel()
	tbFailIf(t, config.DefaultMediaRelDir != "state/media", "DefaultMediaRelDir = %q, want state/media", config.DefaultMediaRelDir)
	root := t.TempDir()
	cfg, wantMedia := &config.HubConfig{ProjectRoot: root, StateFile: filepath.Join(root, "state", "sessions.json")}, filepath.Join(root, "state", "media")
	if got := config.MediaDir(cfg); got != wantMedia {
		t.Fatalf("MediaDir(cfg) = %q, want %q", got, wantMedia)
	}
	if got := config.MediaDirWithDB(cfg, filepath.Join(root, "state", "hub.db")); got != wantMedia {
		t.Fatalf("MediaDirWithDB = %q, want %q", got, wantMedia)
	}
	if got := config.MediaRelDir(cfg); got != config.DefaultMediaRelDir {
		t.Fatalf("MediaRelDir(cfg) = %q, want %q", got, config.DefaultMediaRelDir)
	}
	cfgProjectOnly := &config.HubConfig{ProjectRoot: root}
	if got := config.MediaDir(cfgProjectOnly); got != wantMedia {
		t.Fatalf("MediaDir(projectOnly) = %q, want %q", got, wantMedia)
	}
	if got := config.MediaDir(nil); got != filepath.Join(os.TempDir(), "pebble-media") {
		t.Fatalf("MediaDir(nil) = %q, want temp fallback", got)
	}
	if got := config.MediaRelDir(nil); got != config.DefaultMediaRelDir {
		t.Fatalf("MediaRelDir(nil) = %q, want %q", got, config.DefaultMediaRelDir)
	}
}
func TestHubMediaDirSingleSourceAndEndToEndSync(t *testing.T) {
	t.Parallel()
	ctx, primaryRoot, standbyRoot, outsideDir := context.Background(), t.TempDir(), t.TempDir(), t.TempDir()
	primaryStore, err := state.NewStore(filepath.Join(primaryRoot, "state", "sessions.json"))
	tbMust(t, err)
	defer primaryStore.Close()
	standbyStore, err := state.NewStore(filepath.Join(standbyRoot, "state", "sessions.json"))
	tbMust(t, err)
	defer standbyStore.Close()
	primaryCfg, standbyCfg := &config.HubConfig{ProjectRoot: primaryRoot, SharedDir: filepath.Join(primaryRoot, "workspaces", "_shared"), StateFile: filepath.Join(primaryRoot, "state", "sessions.json"), DefaultHarness: "opencode", Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(primaryRoot, "workspaces", "alpha"), Harness: "opencode"}}}, &config.HubConfig{ProjectRoot: standbyRoot, SharedDir: filepath.Join(standbyRoot, "workspaces", "_shared"), StateFile: filepath.Join(standbyRoot, "state", "sessions.json"), DefaultHarness: "opencode", Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(standbyRoot, "workspaces", "alpha"), Harness: "opencode"}}}
	_ = os.MkdirAll(primaryCfg.Bots[0].Workspace, 0o755)
	_ = os.MkdirAll(standbyCfg.Bots[0].Workspace, 0o755)
	primaryHub := hub.New(primaryCfg, primaryStore, nil, harness.NewRegistry())
	defer primaryHub.Close()
	standbyHub := hub.New(standbyCfg, standbyStore, nil, harness.NewRegistry())
	defer standbyHub.Close()
	if wantPrimaryMediaDir := filepath.Join(primaryRoot, filepath.FromSlash(config.DefaultMediaRelDir)); primaryHub.MediaDir() != wantPrimaryMediaDir {
		t.Fatalf("primaryHub.MediaDir() = %q, want %q", primaryHub.MediaDir(), wantPrimaryMediaDir)
	}
	pngBytes := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00, 0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82}
	tbMust(t, os.WriteFile(filepath.Join(primaryCfg.Bots[0].Workspace, "chart.png"), pngBytes, 0o644))
	outMedia, err := primaryHub.SaveOutboundImage(primaryCfg.Bots[0].Workspace, hub.OutboundImage{Path: "chart.png", Alt: "chart"})
	tbFailIf(t, err != nil, "SaveOutboundImage: %v", err)
	inboundContent := []byte("inbound attachment payload")
	inAtt, err := primaryHub.SaveInboundAttachment("alpha", "report.txt", inboundContent)
	tbFailIf(t, err != nil, "SaveInboundAttachment: %v", err)
	_ = os.WriteFile(filepath.Join(primaryRoot, "state", "tailcat-identity.json"), []byte(`{"privateKey":"secret"}`), 0o600)
	_ = os.MkdirAll(filepath.Join(primaryRoot, "state", "mirrors", "demo"), 0o755)
	_ = os.WriteFile(filepath.Join(primaryRoot, "state", "mirrors", "demo", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(primaryRoot, "state", "worktrees", "tsk1"), 0o755)
	_ = os.WriteFile(filepath.Join(primaryRoot, "state", "worktrees", "tsk1", "code.go"), []byte("package p"), 0o644)
	_ = os.WriteFile(filepath.Join(primaryRoot, "state", "media", ".env"), []byte("SECRET=1"), 0o600)
	_ = os.WriteFile(filepath.Join(primaryRoot, "state", "media", "rogue.db"), []byte("sqlite"), 0o600)
	_ = os.MkdirAll(filepath.Join(primaryRoot, "media"), 0o755)
	_ = os.WriteFile(filepath.Join(primaryRoot, "media", "legacy.png"), pngBytes, 0o644)
	outsideSecret := filepath.Join(outsideDir, "secret.png")
	_ = os.WriteFile(outsideSecret, []byte("outside-secret"), 0o600)
	_ = os.Symlink(outsideSecret, filepath.Join(primaryRoot, "state", "media", "escape.png"))
	manifestNoMedia, err := syncer.BuildManifest(primaryRoot, "primary", false)
	tbFailIf(t, err != nil, "BuildManifest(includeMedia=false): %v", err)
	for _, f := range manifestNoMedia.Files {
		tbLazyF(t, strings.HasPrefix(f.Path, config.DefaultMediaRelDir+"/"), "includeMedia=false leaked media entry %q", func() []any { return []any{f.Path} })
	}
	manifestWithMedia, err := syncer.BuildManifest(primaryRoot, "primary", true)
	tbFailIf(t, err != nil, "BuildManifest(includeMedia=true): %v", err)
	wantOutRel, wantInRel, found := config.DefaultMediaRelDir+"/"+outMedia.ID, config.DefaultMediaRelDir+"/"+inAtt.Media.ID, make(map[string]bool, len(manifestWithMedia.Files))
	for _, f := range manifestWithMedia.Files {
		found[f.Path] = true
		tbLazyF(t, strings.HasPrefix(f.Path, "state/") && !strings.HasPrefix(f.Path, config.DefaultMediaRelDir+"/"), "sensitive state path leaked into manifest: %q", func() []any { return []any{f.Path} })
		tbLazyF(t, strings.HasPrefix(f.Path, "media/"), "legacy root media path should not be synced: %q", func() []any { return []any{f.Path} })
		tbLazyF(t, strings.HasSuffix(f.Path, ".env") || strings.HasSuffix(f.Path, ".db") || strings.HasSuffix(f.Path, "escape.png"), "excluded file leaked into manifest: %q", func() []any { return []any{f.Path} })
	}
	tbFailIf(t, !found[wantOutRel] || !found[wantInRel], "expected %q and %q in manifest, got %v", wantOutRel, wantInRel, found)
	primarySvc, mux := syncer.NewWithStore(primaryCfg, primaryStore), http.NewServeMux()
	mux.HandleFunc("GET /api/sync/portable", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(config.ExportPortable(primaryCfg, primarySvc.HostID()))
	})
	mux.HandleFunc("POST /api/sync/portable", func(w http.ResponseWriter, r *http.Request) {
		var b config.PortableBundle
		_ = json.NewDecoder(r.Body).Decode(&b)
		changed, _, _, _ := config.ApplyPortable(primaryCfg, b)
		_ = json.NewEncoder(w).Encode(map[string]any{"changed": changed})
	})
	mux.HandleFunc("GET /api/sync/manifest", func(w http.ResponseWriter, r *http.Request) {
		inc := r.URL.Query().Get("media") == "1"
		m, err := syncer.BuildManifestWithStore(primaryRoot, primarySvc.HostID(), primaryStore, inc)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("GET /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		data, _, err := syncer.ReadSyncedFile(primaryRoot, r.URL.Query().Get("path"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	})
	mux.HandleFunc("PUT /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		rel := r.URL.Query().Get("path")
		if !syncer.ShouldSyncPath(rel) {
			http.Error(w, "path is not syncable", http.StatusBadRequest)
			return
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mtimeSec, _ := strconv.ParseInt(r.URL.Query().Get("mtime"), 10, 64)
		sum := sha256.Sum256(data)
		entry := syncer.FileEntry{Path: rel, Size: int64(len(data)), ModTimeUnix: mtimeSec, SHA256: hex.EncodeToString(sum[:]), Deleted: r.URL.Query().Get("deleted") == "1", VC: syncer.ParseVectorClock(r.URL.Query().Get("vc")), UpdatedBy: r.URL.Query().Get("host"), UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
		_, conflict, err := syncer.ApplyRemoteFileEntry(primaryRoot, primarySvc.HostID(), primaryStore, entry, func() ([]byte, error) { return data, nil })
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "conflictPath": conflict})
	})
	mux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(state.SyncDelta{}) })
	mux.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"messagesInserted": 0, "routineRunsInserted": 0})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	standbySvc := syncer.NewWithStore(standbyCfg, standbyStore)
	pullSum, err := standbySvc.PullFromPeer(ctx, srv.Client(), srv.URL, "")
	tbFailIf(t, err != nil, "PullFromPeer: %v", err)
	tbFailIf(t, pullSum.FilesSynced < 2, "expected media files pulled, got summary=%+v", pullSum)
	resolvedOutPath, _, err := standbyHub.ResolveMediaFile(outMedia.ID)
	tbLazyF(t, err != nil, "standbyHub.ResolveMediaFile(%s) failed after pull: %v", func() []any { return []any{outMedia.ID, err} })
	gotOutBytes, err := os.ReadFile(resolvedOutPath)
	tbFailIf(t, err != nil || !bytes.Equal(gotOutBytes, pngBytes), "pulled outbound image mismatch: err=%v len=%d", err, len(gotOutBytes))
	resolvedInPath, _, err := standbyHub.ResolveMediaFile(inAtt.Media.ID)
	tbLazyF(t, err != nil, "standbyHub.ResolveMediaFile(%s) failed after pull: %v", func() []any { return []any{inAtt.Media.ID, err} })
	gotInBytes, err := os.ReadFile(resolvedInPath)
	tbFailIf(t, err != nil || !bytes.Equal(gotInBytes, inboundContent), "pulled inbound attachment mismatch: err=%v body=%q", err, string(gotInBytes))
	for _, forbidden := range []string{filepath.Join(standbyRoot, "state", "tailcat-identity.json"), filepath.Join(standbyRoot, "state", "mirrors", "demo", "HEAD"), filepath.Join(standbyRoot, "state", "worktrees", "tsk1", "code.go"), filepath.Join(standbyRoot, "state", "media", ".env"), filepath.Join(standbyRoot, "state", "media", "rogue.db"), filepath.Join(standbyRoot, "state", "media", "escape.png"), filepath.Join(standbyRoot, "media", "legacy.png")} {
		if _, err := os.Lstat(forbidden); !os.IsNotExist(err) {
			t.Fatalf("forbidden path %q should not have been synced (err=%v)", forbidden, err)
		}
	}
	pushPayload := []byte("created on standby host")
	tbMust(t, os.WriteFile(filepath.Join(standbyCfg.Bots[0].Workspace, "note.txt"), pushPayload, 0o644))
	pushedMedia, err := standbyHub.SaveOutboundFile(standbyCfg.Bots[0].Workspace, hub.OutboundFile{Path: "note.txt"})
	tbFailIf(t, err != nil, "standbyHub.SaveOutboundFile: %v", err)
	pushSum, err := standbySvc.PushToPeer(ctx, srv.Client(), srv.URL, "")
	tbFailIf(t, err != nil, "PushToPeer: %v", err)
	tbFailIf(t, pushSum.FilesSynced < 1, "expected standby media pushed to primary, got summary=%+v", pushSum)
	resolvedPushedPath, _, err := primaryHub.ResolveMediaFile(pushedMedia.ID)
	tbLazyF(t, err != nil, "primaryHub.ResolveMediaFile(%s) failed after push: %v", func() []any { return []any{pushedMedia.ID, err} })
	gotPushedBytes, err := os.ReadFile(resolvedPushedPath)
	tbFailIf(t, err != nil || !bytes.Equal(gotPushedBytes, pushPayload), "pushed media mismatch: err=%v body=%q", err, string(gotPushedBytes))
	symRoot := t.TempDir()
	_ = os.MkdirAll(filepath.Join(symRoot, "state"), 0o755)
	if err := os.Symlink(outsideDir, filepath.Join(symRoot, "state", "media")); err == nil {
		if mSym := tbVal(syncer.BuildManifest(symRoot, "sym", true))(t, "BuildManifest on symlinked state/media failed: %v"); len(mSym.Files) != 0 {
			t.Fatalf("symlinked state/media leaked files: %+v", mSym.Files)
		}
		tbFailNowIf(t, tbDrop2(syncer.ReadSyncedFile(symRoot, "state/media/secret.png")) == nil, "ReadSyncedFile allowed reading through symlinked state/media")
	}
}

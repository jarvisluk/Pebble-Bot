package desktophost

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/compat"
)

func startSyncMockLocalHTTP(t *testing.T, syncStatus int, syncBody string, syncCalled chan<- struct{}) func(ctx context.Context, d string) error {
	t.Helper()
	return func(ctx context.Context, d string) error {
		cfg, _, err := config.Load(d, "")
		if err != nil {
			return err
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/api/meta", func(w http.ResponseWriter, _ *http.Request) {
			WriteJSON(w, map[string]any{"ok": true, "hostId": "test-local"})
		})
		mux.HandleFunc("/api/settings", func(w http.ResponseWriter, _ *http.Request) {
			WriteJSON(w, map[string]any{"ok": true})
		})
		mux.HandleFunc("/api/sync/now", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(syncStatus)
			_, _ = w.Write([]byte(syncBody))
			if syncCalled != nil {
				select {
				case syncCalled <- struct{}{}:
				default:
				}
			}
		})
		srv := &http.Server{Addr: strings.TrimPrefix(cfg.HTTP.BaseURL(), "http://"), Handler: mux}
		go func() {
			<-ctx.Done()
			sctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = srv.Shutdown(sctx)
		}()
		if err = srv.ListenAndServe(); err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}

func prepareIsolatedJoinDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := EnsureConfig(dir); err != nil {
		t.Fatalf("EnsureConfig: %v", err)
	}
	cfg, _, err := config.Load(dir, "")
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	port := freeLocalPort(t)
	if err := config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host = "127.0.0.1"
		raw.HTTP.Port = port
		return nil
	}); err != nil {
		t.Fatalf("UpdateRaw port: %v", err)
	}
	return dir
}

func TestApplyJoinedBootstrapPersistsGenesisMeshIDAndSurfacesSyncWarning(t *testing.T) {
	dir := prepareIsolatedJoinDir(t)
	warnCh := make(chan Snapshot, 8)

	h := New(dir, Hooks{
		ServeLocal: startSyncMockLocalHTTP(t, http.StatusUpgradeRequired, `{"code":"peer_version_too_old","error":"peer 0.1.0 is below 0.3.20"}`, nil),
		OnChange: func(s Snapshot) {
			if s.InitialSyncWarning != "" {
				select {
				case warnCh <- s:
				default:
				}
			}
		},
	})
	t.Cleanup(func() {
		h.opMu.Lock()
		h.haltLocked()
		h.opMu.Unlock()
	})

	bs := tunnel.MeshBootstrapResult{
		MeshID:       "mesh-genesis-abc123",
		RemoteHostID: "remote-host-1",
		InviterName:  "Old Mac Mini",
		MeshLink:     "mesh://peer-old@192.168.1.50:4433",
		Token:        "tok-mesh",
		Role:         "peer",
		Compat: &compat.Report{
			Status:        compat.StatusDegraded,
			Severity:      compat.SeverityWarning,
			Reason:        compat.ReasonPeerVersionTooOld,
			CanPair:       true,
			RemoteVersion: "0.1.0",
			LocalVersion:  "0.3.25",
		},
	}

	h.opMu.Lock()
	err := h.applyJoinedBootstrapAndStart("Joined Mac", "standard", bs, false)
	h.opMu.Unlock()
	if err != nil {
		t.Fatalf("applyJoinedBootstrapAndStart failed: %v", err)
	}

	// BH-DH-01: genesis_mesh_id (meta key "mesh_id") and pending_initial_mesh_sync must be persisted.
	cfg, _, lerr := config.Load(dir, "")
	if lerr != nil {
		t.Fatalf("config.Load: %v", lerr)
	}
	st, serr := state.NewStore(cfg.StateFile)
	if serr != nil {
		t.Fatalf("state.NewStore: %v", serr)
	}
	defer st.Close()
	if got := st.GetMeta(hub.GenesisMeshIDMetaKey); got != "mesh-genesis-abc123" {
		t.Fatalf("persisted %s = %q, want mesh-genesis-abc123", hub.GenesisMeshIDMetaKey, got)
	}
	if got := st.GetMeta("pending_initial_mesh_sync"); got != "1" {
		t.Fatalf("persisted pending_initial_mesh_sync = %q, want 1", got)
	}

	// BH-DH-02 & BH-DH-03: JoinCompat & InitialSyncWarning (HTTP 426) must surface on Snapshot.
	var snap Snapshot
	select {
	case snap = <-warnCh:
	case <-time.After(3 * time.Second):
		snap = h.Snapshot()
	}
	if snap.JoinCompat == nil || snap.JoinCompat.Status != compat.StatusDegraded || !snap.JoinCompat.CanPair {
		t.Fatalf("unexpected Snapshot.JoinCompat: %+v", snap.JoinCompat)
	}
	if !strings.Contains(snap.InitialSyncWarning, "426") || !strings.Contains(snap.InitialSyncWarning, "0.1.0") {
		t.Fatalf("expected InitialSyncWarning to include HTTP 426 & detail, got %q", snap.InitialSyncWarning)
	}
}

func TestApplyJoinedBootstrapClearsSyncWarningOn200(t *testing.T) {
	dir := prepareIsolatedJoinDir(t)
	syncCalled := make(chan struct{}, 1)
	h := New(dir, Hooks{
		ServeLocal: startSyncMockLocalHTTP(t, http.StatusOK, `{"ok":true,"syncedPeers":1}`, syncCalled),
	})
	t.Cleanup(func() {
		h.opMu.Lock()
		h.haltLocked()
		h.opMu.Unlock()
	})

	h.opMu.Lock()
	err := h.applyJoinedBootstrapAndStart("Joined Mac", "standard", tunnel.MeshBootstrapResult{
		MeshID:       "mesh-genesis-ok",
		RemoteHostID: "remote-host-2",
		InviterName:  "New Mac",
		MeshLink:     "mesh://peer-new@192.168.1.51:4433",
		Token:        "tok-mesh",
	}, true)
	h.opMu.Unlock()
	if err != nil {
		t.Fatalf("applyJoinedBootstrapAndStart failed: %v", err)
	}

	select {
	case <-syncCalled:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for /api/sync/now")
	}
	if warn := h.Snapshot().InitialSyncWarning; warn != "" {
		t.Fatalf("expected empty InitialSyncWarning on HTTP 200 sync, got %q", warn)
	}
}

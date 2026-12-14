package desktophost

import (
	"bot-hub/internal/config"
	"bot-hub/internal/mesh"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func startDummyLocalHTTP(t *testing.T, dir string) func(ctx context.Context, d string) error {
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
		srv := &http.Server{Addr: cfg.HTTP.Host + ":" + "0", Handler: mux}
		ln, err := http.NewServeMux(), error(nil)
		_ = ln
		srv.Addr = strings.TrimPrefix(cfg.HTTP.BaseURL(), "http://")
		go func() {
			<-ctx.Done()
			sctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = srv.Shutdown(sctx)
		}()
		err = srv.ListenAndServe()
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}

func TestLoadMigratesLegacyRemotePrefsToMigrationBanner(t *testing.T) {
	dir := t.TempDir()
	raw := `{"mode":"remote","link":"tailcat://connect/tc-old?port=3789","remoteToken":"old-tok"}`
	if err := os.WriteFile(filepath.Join(dir, "desktop.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	h := New(dir, Hooks{})
	h.Load()
	snap := h.Snapshot()
	if snap.Mode != "" {
		t.Fatalf("expected legacy remote mode to reset to setup state, got %q", snap.Mode)
	}
	if snap.LegacyRemoteLink != "tailcat://connect/tc-old?port=3789" {
		t.Fatalf("expected legacy remote link preserved for migration, got %q", snap.LegacyRemoteLink)
	}
}

func TestStartRejectsLegacyRemoteMode(t *testing.T) {
	dir := t.TempDir()
	h := New(dir, Hooks{})
	h.Start(Prefs{Mode: "remote", Link: "http://127.0.0.1:9999"})
	snap := h.Snapshot()
	if snap.StatusState != "error" || !strings.Contains(snap.StatusError, "removed") {
		t.Fatalf("expected remote mode rejection error, got %+v", snap)
	}
}

func TestControlServerRejectsRemoteModeAndServesLANPeers(t *testing.T) {
	dir := t.TempDir()
	h := New(dir, Hooks{})
	h.browseLANFn = func(_ context.Context, _ time.Duration, _ string) ([]mesh.LANDiscoveredPeer, error) {
		return []mesh.LANDiscoveredPeer{
			{PeerID: "peer-1", MeshID: "m1", Name: "Mac mini", PriorityTier: "primary", MeshPort: 4433, Addrs: []string{"192.168.1.5:4433"}, MeshLink: "mesh://peer-1@192.168.1.5:4433"},
		}, nil
	}
	cs := newControlServer(h, "ctrl-secret")
	handler := cs.handler()

	req := httptest.NewRequest(http.MethodPost, "/control/start", strings.NewReader(`{"mode":"remote"}`))
	req.Host = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer ctrl-secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for remote mode, got %d %s", rec.Code, rec.Body.String())
	}

	lanReq := httptest.NewRequest(http.MethodGet, "/control/lan-peers", nil)
	lanReq.Host = "127.0.0.1:12345"
	lanReq.Header.Set("Authorization", "Bearer ctrl-secret")
	lanRec := httptest.NewRecorder()
	handler.ServeHTTP(lanRec, lanReq)
	if lanRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for lan-peers, got %d %s", lanRec.Code, lanRec.Body.String())
	}
	var out LANDiscoveryResponse
	if err := json.Unmarshal(lanRec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode lan-peers: %v", err)
	}
	if len(out.Groups) != 1 || out.Groups[0].PrimaryPeer.Name != "Mac mini" {
		t.Fatalf("unexpected lan-peers output: %+v", out)
	}
}

func TestStartJoinMeshAndLANJoinLifecycle(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureConfig(dir); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	_ = config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host = "127.0.0.1"
		raw.HTTP.Port = 18789
		return nil
	})

	h := New(dir, Hooks{
		ServeLocal: startDummyLocalHTTP(t, dir),
	})
	defer h.Halt()

	h.joinInviteFn = func(_ context.Context, rawLink string, opts tunnel.MeshJoinClientOptions) (tunnel.MeshBootstrapResult, error) {
		return tunnel.MeshBootstrapResult{
			MeshID:        "mesh-abc",
			RemoteHostID:  "mac-mini",
			InviterPeerID: "peer-mini",
			InviterName:   "Mac mini",
			MeshLink:      "mesh://peer-mini@192.168.1.5:4433",
			Token:         "joined-tok",
			Role:          opts.Role,
		}, nil
	}
	h.StartJoinMesh(JoinMeshRequest{
		Link:         "pebble://join?v=1&p=abc&t=xyz",
		DeviceName:   "Work Laptop",
		PriorityTier: "standard",
	})
	snap := h.Snapshot()
	if snap.Mode != "local" || snap.StatusState != "" || snap.ActiveURL == "" {
		t.Fatalf("expected local peer running after join, got %+v", snap)
	}
	reloaded, _, err := config.Load(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Sync == nil || len(reloaded.Sync.Peers) != 1 || reloaded.Sync.Peers[0].Label != "Mac mini" {
		t.Fatalf("expected joined peer persisted in config.Sync.Peers, got %+v", reloaded.Sync)
	}

	h.Halt()
	var pollCount atomic.Int32
	h.reqLANJoinFn = func(_ context.Context, targetLink string, _ tunnel.MeshJoinClientOptions) (tunnel.LANJoinPending, error) {
		return tunnel.LANJoinPending{
			ID:          "ljr_1",
			Status:      "pending",
			SASCode:     "123 456",
			InviterName: "Mac mini",
			TargetLink:  targetLink,
			Nonce:       "secret-nonce-1234",
		}, nil
	}
	h.pollLANJoinFn = func(_ context.Context, _ tunnel.LANJoinPending, _ *mesh.Identity) (tunnel.LANJoinPollResult, error) {
		if pollCount.Add(1) == 1 {
			return tunnel.LANJoinPollResult{ID: "ljr_1", Status: "pending", SASCode: "123 456"}, nil
		}
		return tunnel.LANJoinPollResult{
			ID:     "ljr_1",
			Status: "approved",
			Bootstrap: &tunnel.MeshBootstrapResult{
				MeshID:       "mesh-abc",
				RemoteHostID: "mac-mini",
				InviterName:  "Mac mini",
				MeshLink:     "mesh://peer-mini@192.168.1.5:4433",
				Token:        "lan-tok",
				Role:         "peer",
			},
		}, nil
	}

	pending, err := h.StartLANJoinRequest(context.Background(), "mesh://peer-mini@192.168.1.5:4433", "Work Laptop", "standard")
	if err != nil {
		t.Fatalf("StartLANJoinRequest failed: %v", err)
	}
	if pending.SASCode != "123 456" || pending.Nonce != "" {
		t.Fatalf("unexpected pending result: %+v", pending)
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		cur := h.Snapshot()
		if cur.Mode == "local" && cur.ActiveURL != "" && cur.PendingLANJoin == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for LAN join approval to start local peer, snap=%+v", h.Snapshot())
}

func TestLegacyMigrationSkipsLocalUnboxWizard(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureConfig(dir); err != nil {
		t.Fatal(err)
	}
	initCfg, _, err := config.Load(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	_ = config.UpdateRaw(initCfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host = "127.0.0.1"
		raw.HTTP.Port = 18791
		return nil
	})
	h := New(dir, Hooks{
		ServeLocal: startDummyLocalHTTP(t, dir),
	})
	defer h.Halt()

	h.joinInviteFn = func(_ context.Context, rawLink string, opts tunnel.MeshJoinClientOptions) (tunnel.MeshBootstrapResult, error) {
		return tunnel.MeshBootstrapResult{
			MeshID:        "mesh-predator",
			RemoteHostID:  "predator",
			InviterPeerID: "peer-predator",
			InviterName:   "Predator",
			MeshLink:      "mesh://peer-predator@192.168.31.13:47077",
			Token:         opts.ExplicitTok,
			Role:          opts.Role,
		}, nil
	}
	h.StartJoinMesh(JoinMeshRequest{
		Link:          "tailcat://connect/legacy-link?port=3789",
		Token:         "legacy-tok",
		DeviceName:    "MacBook",
		LegacyMigrate: true,
	})
	snap := h.Snapshot()
	if snap.Mode != "local" || snap.ActiveURL == "" {
		t.Fatalf("expected local peer running after legacy migration, got %+v", snap)
	}
	cfg, _, err := config.Load(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if v := st.GetMeta("local_setup_completed"); v != "1" {
		t.Fatalf("expected local_setup_completed=1 after legacy migration, got v=%q", v)
	}
}

package desktophost

import (
	"bot-hub/internal/config"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func freeLocalPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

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
		mux.HandleFunc("/api/settings", func(w http.ResponseWriter, _ *http.Request) { WriteJSON(w, map[string]any{"ok": true}) })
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
		if err = srv.ListenAndServe(); err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}
func TestLoadMigratesLegacyRemotePrefsToMigrationBanner(t *testing.T) {
	t.Parallel()
	dir, raw := t.TempDir(), `{"mode":"remote","link":"tailcat://connect/tc-old?port=3789","remoteToken":"old-tok"}`
	tbMust(t, os.WriteFile(filepath.Join(dir, "desktop.json"), []byte(raw), 0o600))
	h := New(dir, Hooks{})
	h.Load()
	snap := h.Snapshot()
	tbFailIf(t, snap.Mode != "", "expected legacy remote mode to reset to setup state, got %q", snap.Mode)
	tbFailIf(t, snap.LegacyRemoteLink != "tailcat://connect/tc-old?port=3789", "expected legacy remote link preserved for migration, got %q", snap.LegacyRemoteLink)
}
func TestStartRejectsLegacyRemoteMode(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := New(dir, Hooks{})
	h.Start(Prefs{Mode: "remote", Link: "http://127.0.0.1:9999"})
	snap := h.Snapshot()
	tbFailIf(t, snap.StatusState != "error" || !strings.Contains(snap.StatusError, "removed"), "expected remote mode rejection error, got %+v", snap)
}
func TestControlServerRejectsRemoteModeAndServesLANPeers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := New(dir, Hooks{})
	h.browseLANFn = func(_ context.Context, _ time.Duration, _ string) ([]mesh.LANDiscoveredPeer, error) {
		return []mesh.LANDiscoveredPeer{{PeerID: "peer-1", MeshID: "m1", Name: "Mac mini", PriorityTier: "primary", MeshPort: 4433, Addrs: []string{"192.168.1.5:4433"}, MeshLink: "mesh://peer-1@192.168.1.5:4433"}}, nil
	}
	cs := newControlServer(h, "ctrl-secret")
	handler, req := cs.handler(), httptest.NewRequest(http.MethodPost, "/control/start", strings.NewReader(`{"mode":"remote"}`))
	req.Host = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer ctrl-secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusBadRequest, "expected 400 for remote mode, got %d %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	lanReq := httptest.NewRequest(http.MethodGet, "/control/lan-peers", nil)
	lanReq.Host = "127.0.0.1:12345"
	lanReq.Header.Set("Authorization", "Bearer ctrl-secret")
	lanRec := httptest.NewRecorder()
	handler.ServeHTTP(lanRec, lanReq)
	tbLazyF(t, lanRec.Code != http.StatusOK, "expected 200 for lan-peers, got %d %s", func() []any { return []any{lanRec.Code, lanRec.Body.String()} })
	var out LANDiscoveryResponse
	tbMustf(t, json.Unmarshal(lanRec.Body.Bytes(), &out), "decode lan-peers: %v")
	tbFailIf(t, len(out.Groups) != 1 || out.Groups[0].PrimaryPeer.Name != "Mac mini", "unexpected lan-peers output: %+v", out)
}
func TestStartJoinMeshAndLANJoinLifecycle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	cfg, _ := tbVal2(config.Load(dir, ""))(t)
	_ = config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host, raw.HTTP.Port = "127.0.0.1", freeLocalPort(t)
		return nil
	})
	h := New(dir, Hooks{ServeLocal: startDummyLocalHTTP(t, dir)})
	defer h.Halt()
	h.joinInviteFn = func(_ context.Context, rawLink string, opts tunnel.MeshJoinClientOptions) (tunnel.MeshBootstrapResult, error) {
		return tunnel.MeshBootstrapResult{MeshID: "mesh-abc", RemoteHostID: "mac-mini", InviterPeerID: "peer-mini", InviterName: "Mac mini", MeshLink: "mesh://peer-mini@192.168.1.5:4433", Token: "joined-tok", Role: opts.Role}, nil
	}
	h.StartJoinMesh(JoinMeshRequest{Link: "pebble://join?v=1&p=abc&t=xyz", DeviceName: "Work Laptop", PriorityTier: "standard"})
	snap := h.Snapshot()
	tbFailIf(t, snap.Mode != "local" || snap.StatusState != "" || snap.ActiveURL == "", "expected local peer running after join, got %+v", snap)
	reloaded, _ := tbVal2(config.Load(dir, ""))(t)
	tbFailIf(t, reloaded.Sync == nil || len(reloaded.Sync.Peers) != 1 || reloaded.Sync.Peers[0].Label != "Mac mini", "expected joined peer persisted in config.Sync.Peers, got %+v", reloaded.Sync)
	h.Halt()
	var pollCount atomic.Int32
	h.reqLANJoinFn = func(_ context.Context, targetLink string, _ tunnel.MeshJoinClientOptions) (tunnel.LANJoinPending, error) {
		return tunnel.LANJoinPending{ID: "ljr_1", Status: "pending", SASCode: "123 456", InviterName: "Mac mini", TargetLink: targetLink, Nonce: "secret-nonce-1234"}, nil
	}
	h.pollLANJoinFn = func(_ context.Context, _ tunnel.LANJoinPending, _ *mesh.Identity) (tunnel.LANJoinPollResult, error) {
		if pollCount.Add(1) == 1 {
			return tunnel.LANJoinPollResult{ID: "ljr_1", Status: "pending", SASCode: "123 456"}, nil
		}
		return tunnel.LANJoinPollResult{ID: "ljr_1", Status: "approved", Bootstrap: &tunnel.MeshBootstrapResult{MeshID: "mesh-abc", RemoteHostID: "mac-mini", InviterName: "Mac mini", MeshLink: "mesh://peer-mini@192.168.1.5:4433", Token: "lan-tok", Role: "peer"}}, nil
	}
	pending := tbVal(h.StartLANJoinRequest(context.Background(), "mesh://peer-mini@192.168.1.5:4433", "Work Laptop", "standard"))(t, "StartLANJoinRequest failed: %v")
	tbFailIf(t, pending.SASCode != "123 456" || pending.Nonce != "", "unexpected pending result: %+v", pending)
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if cur := h.Snapshot(); cur.Mode == "local" && cur.ActiveURL != "" && cur.PendingLANJoin == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for LAN join approval to start local peer, snap=%+v", h.Snapshot())
}
func TestLegacyMigrationSkipsLocalUnboxWizard(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	initCfg, _ := tbVal2(config.Load(dir, ""))(t)
	_ = config.UpdateRaw(initCfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host, raw.HTTP.Port = "127.0.0.1", freeLocalPort(t)
		return nil
	})
	h := New(dir, Hooks{ServeLocal: startDummyLocalHTTP(t, dir)})
	defer h.Halt()
	h.joinInviteFn = func(_ context.Context, rawLink string, opts tunnel.MeshJoinClientOptions) (tunnel.MeshBootstrapResult, error) {
		return tunnel.MeshBootstrapResult{MeshID: "mesh-predator", RemoteHostID: "predator", InviterPeerID: "peer-predator", InviterName: "Predator", MeshLink: "mesh://peer-predator@192.168.31.13:47077", Token: opts.ExplicitTok, Role: opts.Role}, nil
	}
	h.StartJoinMesh(JoinMeshRequest{Link: "tailcat://connect/legacy-link?port=3789", Token: "legacy-tok", DeviceName: "MacBook", LegacyMigrate: true})
	snap := h.Snapshot()
	tbFailIf(t, snap.Mode != "local" || snap.ActiveURL == "", "expected local peer running after legacy migration, got %+v", snap)
	cfg, _ := tbVal2(config.Load(dir, ""))(t)
	st := tbVal(state.NewStore(cfg.StateFile))(t)
	defer st.Close()
	tbGotEq(t, st.GetMeta("local_setup_completed"), "1", "expected local_setup_completed=1 after legacy migration, got v=%q")
}
func TestStartLocalDoesNotBlockOnSlowSettings(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	initCfg, _ := tbVal2(config.Load(dir, ""))(t)
	_ = config.UpdateRaw(initCfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host, raw.HTTP.Port = "127.0.0.1", freeLocalPort(t)
		return nil
	})
	settingsGate := make(chan struct{})
	defer close(settingsGate)
	var settingsHit atomic.Int32
	var metaServedAt atomic.Int64
	serveLocal := func(ctx context.Context, d string) error {
		cfg, _, err := config.Load(d, "")
		if err != nil {
			return err
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/api/meta", func(w http.ResponseWriter, _ *http.Request) {
			metaServedAt.CompareAndSwap(0, time.Now().UnixNano())
			WriteJSON(w, map[string]any{"ok": true, "hostId": "test-local"})
		})
		mux.HandleFunc("/api/settings", func(w http.ResponseWriter, r *http.Request) {
			settingsHit.Add(1)
			select {
			case <-settingsGate:
			case <-r.Context().Done():
				return
			}
			WriteJSON(w, map[string]any{"ok": true})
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
	h := New(dir, Hooks{ServeLocal: serveLocal})
	defer h.Halt()
	h.Start(Prefs{Mode: "local", DeviceName: "MacMini"})
	snap := h.Snapshot()
	tbFailIf(t, snap.ActiveURL == "" || snap.StatusState != "", "expected local peer ready, got %+v", snap)
	// Measure time after /api/meta is served rather than total Start wall time,
	// because Windows loopback pre-probe against an unbound port can consume the
	// 1.5s probeLocalMeta timeout before ServeLocal even starts. settingsGate
	// stays closed until test cleanup (exceeding warmClient's 3s timeout), so
	// returning within 2s of /api/meta proves Start never waits synchronously on
	// /api/settings.
	servedNano := metaServedAt.Load()
	tbFailIf(t, servedNano == 0, "expected /api/meta to be served before Start returns")
	sinceMeta := time.Since(time.Unix(0, servedNano))
	tbFailIf(t, sinceMeta > 2*time.Second, "Start blocked on slow /api/settings for %v after /api/meta ready", sinceMeta)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && settingsHit.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	tbFailIf(t, settingsHit.Load() == 0, "expected async /api/settings warmup to be triggered")
}

func TestDiscoverLANPeersFiltersRemoteDesktopAndDeduplicates(t *testing.T) {
	t.Parallel()
	id, err := mesh.GenerateIdentity()
	tbMust(t, err)
	fullPID := id.PeerID.String()

	dir := t.TempDir()
	h := New(dir, Hooks{})
	h.browseLANFn = func(_ context.Context, _ time.Duration, _ string) ([]mesh.LANDiscoveredPeer, error) {
		return []mesh.LANDiscoveredPeer{
			{
				PeerID:       fullPID[:12],
				MeshID:       "2db25013de25",
				Name:         "predator",
				Service:      "pebble-remote-desktop",
				ServiceType:  mesh.MDNSRemoteDesktopServiceType,
				HTTPPort:     7890,
				Addrs:        []string{"192.168.31.13:7890"},
				MeshLink:     "",
			},
			{
				PeerID:       fullPID,
				MeshID:       "8f7b38121f99",
				Name:         "predator-a0c1",
				Service:      "pebble",
				ServiceType:  mesh.MDNSServiceType,
				PriorityTier: "primary",
				MeshPort:     43237,
				Addrs:        []string{"192.168.31.13:43237"},
				MeshLink:     mesh.FormatPeerLink(id.PeerID, "192.168.31.13:43237"),
			},
			{
				PeerID:       fullPID,
				MeshID:       "8f7b38121f99",
				Name:         "predator-a0c1 (2)",
				Service:      "pebble",
				ServiceType:  mesh.MDNSServiceType,
				PriorityTier: "standard",
				MeshPort:     43237,
				Addrs:        []string{"192.168.31.113:43237"},
				MeshLink:     mesh.FormatPeerLink(id.PeerID, "192.168.31.113:43237"),
			},
		}, nil
	}
	resp := h.DiscoverLANPeers(context.Background(), 100*time.Millisecond)
	tbFailIf(t, len(resp.Peers) != 1, "expected 1 valid deduplicated peer, got %d: %+v", len(resp.Peers), resp.Peers)
	tbFailIf(t, len(resp.Groups) != 1, "expected 1 group, got %d: %+v", len(resp.Groups), resp.Groups)
	tbFailIf(t, resp.Groups[0].PrimaryPeer.Name != "predator-a0c1", "unexpected primary name: %+v", resp.Groups[0].PrimaryPeer)
	tbFailIf(t, len(resp.Groups[0].PrimaryPeer.Addrs) != 2, "expected 2 merged addrs, got %v", resp.Groups[0].PrimaryPeer.Addrs)
}

func TestStartLocalReusesHealthySameOriginServiceOnAddrInUse(t *testing.T) {
	origPoll, origDrain, origGrace := localAddrInUsePollPeriod, localDrainRetryTimeout, localOtherPebbleGrace
	localAddrInUsePollPeriod = 20 * time.Millisecond
	localDrainRetryTimeout = 150 * time.Millisecond
	localOtherPebbleGrace = 60 * time.Millisecond
	t.Cleanup(func() {
		localAddrInUsePollPeriod = origPoll
		localDrainRetryTimeout = origDrain
		localOtherPebbleGrace = origGrace
	})
	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	tbMust(t, os.MkdirAll(filepath.Join(dir, "state"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(dir, "state", "cluster-identity.json"), []byte(`{"hostId":"host-reuse-1"}`), 0o600))

	port := freeLocalPort(t)
	cfg, _ := tbVal2(config.Load(dir, ""))(t)
	tbMust(t, config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host, raw.HTTP.Port = "127.0.0.1", port
		return nil
	}))
	cfg, _ = tbVal2(config.Load(dir, ""))(t)

	// Start an independent healthy Pebble server on the same hostId and port.
	mux := http.NewServeMux()
	mux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) {
		if cfg.HTTP.APIToken != "" && r.Header.Get("Authorization") != "Bearer "+cfg.HTTP.APIToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("X-Pebble-PID", "999999")
		WriteJSON(w, map[string]any{"protocolVersion": 1, "hostId": "host-reuse-1"})
	})
	mux.HandleFunc("/api/settings", func(w http.ResponseWriter, _ *http.Request) { WriteJSON(w, map[string]any{"ok": true}) })
	ln, err := net.Listen("tcp", strings.TrimPrefix(cfg.HTTP.BaseURL(), "http://"))
	tbMust(t, err)
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	h := New(dir, Hooks{
		ServeLocal: func(context.Context, string) error {
			return &net.OpError{Op: "listen", Net: "tcp", Err: syscall.EADDRINUSE}
		},
	})
	defer h.Halt()

	h.Start(Prefs{Mode: "local"})
	snap := h.Snapshot()
	tbFailIf(t, snap.StatusState != "" || snap.StatusError != "", "expected healthy same-origin reuse, got %+v", snap)
	tbFailIf(t, snap.ActiveURL != cfg.HTTP.BaseURL(), "expected ActiveURL=%q got %q", cfg.HTTP.BaseURL(), snap.ActiveURL)
}

func TestStartLocalRejectsForeignProcessOnAddrInUse(t *testing.T) {
	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	tbMust(t, os.MkdirAll(filepath.Join(dir, "state"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(dir, "state", "cluster-identity.json"), []byte(`{"hostId":"host-mine"}`), 0o600))

	port := freeLocalPort(t)
	cfg, _ := tbVal2(config.Load(dir, ""))(t)
	tbMust(t, config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host, raw.HTTP.Port = "127.0.0.1", port
		return nil
	}))
	cfg, _ = tbVal2(config.Load(dir, ""))(t)

	// Foreign Pebble server with a DIFFERENT hostId on the same port must NOT be reused.
	mux := http.NewServeMux()
	mux.HandleFunc("/api/meta", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Pebble-PID", "888888")
		WriteJSON(w, map[string]any{"protocolVersion": 1, "hostId": "host-other"})
	})
	ln, err := net.Listen("tcp", strings.TrimPrefix(cfg.HTTP.BaseURL(), "http://"))
	tbMust(t, err)
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	h := New(dir, Hooks{
		ServeLocal: func(context.Context, string) error {
			return &net.OpError{Op: "listen", Net: "tcp", Err: syscall.EADDRINUSE}
		},
	})
	defer h.Halt()

	h.Start(Prefs{Mode: "local"})
	snap := h.Snapshot()
	tbFailIf(t, snap.StatusState != "error", "expected error state for foreign occupant, got %+v", snap)
	tbFailIf(t, !strings.Contains(snap.StatusError, "already in use by another process"), "expected friendly port-in-use error, got %q", snap.StatusError)
	tbFailIf(t, snap.ActiveURL != "", "expected empty ActiveURL when port belongs to foreign process, got %q", snap.ActiveURL)
}

func TestStartLocalRejectsDrainingSameOriginServiceOnAddrInUse(t *testing.T) {
	origPoll, origDrain, origGrace := localAddrInUsePollPeriod, localDrainRetryTimeout, localOtherPebbleGrace
	localAddrInUsePollPeriod = 20 * time.Millisecond
	localDrainRetryTimeout = 150 * time.Millisecond
	localOtherPebbleGrace = 60 * time.Millisecond
	t.Cleanup(func() {
		localAddrInUsePollPeriod = origPoll
		localDrainRetryTimeout = origDrain
		localOtherPebbleGrace = origGrace
	})

	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	tbMust(t, os.MkdirAll(filepath.Join(dir, "state"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(dir, "state", "cluster-identity.json"), []byte(`{"hostId":"host-draining-1"}`), 0o600))

	port := freeLocalPort(t)
	cfg, _ := tbVal2(config.Load(dir, ""))(t)
	tbMust(t, config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host, raw.HTTP.Port = "127.0.0.1", port
		return nil
	}))
	cfg, _ = tbVal2(config.Load(dir, ""))(t)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Pebble-PID", "777777")
		WriteJSON(w, map[string]any{"protocolVersion": 2, "hostId": "host-draining-1", "draining": true})
	})
	ln, err := net.Listen("tcp", strings.TrimPrefix(cfg.HTTP.BaseURL(), "http://"))
	tbMust(t, err)
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	h := New(dir, Hooks{
		ServeLocal: func(context.Context, string) error {
			return &net.OpError{Op: "listen", Net: "tcp", Err: syscall.EADDRINUSE}
		},
	})
	defer h.Halt()

	h.Start(Prefs{Mode: "local"})
	snap := h.Snapshot()
	tbFailIf(t, snap.StatusState != "error", "expected error state when existing same-origin instance is draining, got %+v", snap)
	tbFailIf(t, snap.ActiveURL != "", "expected empty ActiveURL for draining instance, got %q", snap.ActiveURL)
}

func TestStartLocalWaitsForDrainingPebbleAndRecovers(t *testing.T) {
	origPoll, origDrain, origGrace := localAddrInUsePollPeriod, localDrainRetryTimeout, localOtherPebbleGrace
	localAddrInUsePollPeriod = 20 * time.Millisecond
	localDrainRetryTimeout = 5 * time.Second
	localOtherPebbleGrace = 80 * time.Millisecond
	t.Cleanup(func() {
		localAddrInUsePollPeriod = origPoll
		localDrainRetryTimeout = origDrain
		localOtherPebbleGrace = origGrace
	})

	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	initCfg, _ := tbVal2(config.Load(dir, ""))(t)

	oldLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	port := oldLn.Addr().(*net.TCPAddr).Port
	tbMust(t, config.UpdateRaw(initCfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host, raw.HTTP.Port = "127.0.0.1", port
		return nil
	}))

	oldMux := http.NewServeMux()
	oldMux.HandleFunc("/api/meta", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Pebble-PID", "999999")
		w.Header().Set("X-Pebble-Draining", "1")
		WriteJSON(w, map[string]any{"protocolVersion": 2, "draining": true})
	})
	oldSrv := &http.Server{Handler: oldMux}
	oldDone := make(chan struct{})
	go func() {
		_ = oldSrv.Serve(oldLn)
		close(oldDone)
	}()
	defer func() {
		_ = oldSrv.Close()
		<-oldDone
	}()

	var attempts atomic.Int32
	firstConflict := make(chan struct{}, 1)
	serveLocal := func(ctx context.Context, d string) error {
		attempts.Add(1)
		cfg, _, lerr := config.Load(d, "")
		if lerr != nil {
			return lerr
		}
		addr := strings.TrimPrefix(cfg.HTTP.BaseURL(), "http://")
		ln, lerr := net.Listen("tcp", addr)
		if lerr != nil {
			select {
			case firstConflict <- struct{}{}:
			default:
			}
			return lerr
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/api/meta", func(w http.ResponseWriter, _ *http.Request) {
			WriteJSON(w, map[string]any{"protocolVersion": 2, "hostId": "recovered-local"})
		})
		mux.HandleFunc("/api/settings", func(w http.ResponseWriter, _ *http.Request) {
			WriteJSON(w, map[string]any{"ok": true})
		})
		srv := &http.Server{Handler: mux}
		go func() {
			<-ctx.Done()
			sctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = srv.Shutdown(sctx)
		}()
		if serr := srv.Serve(ln); serr != nil && serr != http.ErrServerClosed {
			return serr
		}
		return nil
	}

	h := New(dir, Hooks{ServeLocal: serveLocal})
	defer h.Halt()

	go func() {
		select {
		case <-firstConflict:
			<-time.After(150 * time.Millisecond)
			_ = oldSrv.Close()
		case <-time.After(3 * time.Second):
		}
	}()

	h.Start(Prefs{Mode: "local", DeviceName: "MacMini"})
	snap := h.Snapshot()
	tbFailIf(t, snap.ActiveURL == "" || snap.StatusState != "", "expected local service to recover after draining peer exited, got %+v", snap)
	tbFailIf(t, attempts.Load() < 2, "expected at least 2 ServeLocal attempts after EADDRINUSE, got %d", attempts.Load())
}

func TestStartLocalNeverReusesDrainingPebble(t *testing.T) {
	origPoll, origDrain, origGrace := localAddrInUsePollPeriod, localDrainRetryTimeout, localOtherPebbleGrace
	localAddrInUsePollPeriod = 20 * time.Millisecond
	localDrainRetryTimeout = 150 * time.Millisecond
	localOtherPebbleGrace = 60 * time.Millisecond
	t.Cleanup(func() {
		localAddrInUsePollPeriod = origPoll
		localDrainRetryTimeout = origDrain
		localOtherPebbleGrace = origGrace
	})

	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	tbMust(t, os.MkdirAll(filepath.Join(dir, "state"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(dir, "state", "cluster-identity.json"), []byte(`{"hostId":"host-drain-no-reuse"}`), 0o600))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	cfg, _ := tbVal2(config.Load(dir, ""))(t)
	tbMust(t, config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host, raw.HTTP.Port = "127.0.0.1", port
		return nil
	}))

	mux := http.NewServeMux()
	mux.HandleFunc("/api/meta", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Pebble-PID", "999997")
		w.Header().Set("X-Pebble-Draining", "1")
		WriteJSON(w, map[string]any{"protocolVersion": 2, "hostId": "host-drain-no-reuse", "draining": true})
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	h := New(dir, Hooks{
		ServeLocal: func(context.Context, string) error {
			return &net.OpError{Op: "listen", Net: "tcp", Err: syscall.EADDRINUSE}
		},
	})
	defer h.Halt()

	h.Start(Prefs{Mode: "local"})
	snap := h.Snapshot()
	tbFailIf(t, snap.ActiveURL != "" || snap.StatusState != "error", "must never reuse a draining Pebble instance, got %+v", snap)
}

func TestStartLocalWaitsForVersionMismatchUpgrade(t *testing.T) {
	origPoll, origDrain, origGrace := localAddrInUsePollPeriod, localDrainRetryTimeout, localOtherPebbleGrace
	localAddrInUsePollPeriod = 20 * time.Millisecond
	localDrainRetryTimeout = 5 * time.Second
	localOtherPebbleGrace = 80 * time.Millisecond
	t.Cleanup(func() {
		localAddrInUsePollPeriod = origPoll
		localDrainRetryTimeout = origDrain
		localOtherPebbleGrace = origGrace
	})

	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	tbMust(t, os.MkdirAll(filepath.Join(dir, "state"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(dir, "state", "cluster-identity.json"), []byte(`{"hostId":"host-upgrade-1"}`), 0o600))

	oldLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	port := oldLn.Addr().(*net.TCPAddr).Port
	initCfg, _ := tbVal2(config.Load(dir, ""))(t)
	tbMust(t, config.UpdateRaw(initCfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host, raw.HTTP.Port = "127.0.0.1", port
		return nil
	}))

	// Old Pebble version without X-Pebble-Draining header.
	oldMux := http.NewServeMux()
	oldMux.HandleFunc("/api/meta", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Pebble-PID", "999996")
		WriteJSON(w, map[string]any{"protocolVersion": 2, "hostId": "host-upgrade-1", "version": "0.0.1-old"})
	})
	oldSrv := &http.Server{Handler: oldMux}
	oldDone := make(chan struct{})
	go func() {
		_ = oldSrv.Serve(oldLn)
		close(oldDone)
	}()
	defer func() {
		_ = oldSrv.Close()
		<-oldDone
	}()

	var attempts atomic.Int32
	firstConflict := make(chan struct{}, 1)
	serveLocal := func(ctx context.Context, d string) error {
		attempts.Add(1)
		cfg, _, lerr := config.Load(d, "")
		if lerr != nil {
			return lerr
		}
		ln, lerr := net.Listen("tcp", strings.TrimPrefix(cfg.HTTP.BaseURL(), "http://"))
		if lerr != nil {
			select {
			case firstConflict <- struct{}{}:
			default:
			}
			return lerr
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/api/meta", func(w http.ResponseWriter, _ *http.Request) {
			WriteJSON(w, map[string]any{"protocolVersion": 2, "hostId": "host-upgrade-1"})
		})
		mux.HandleFunc("/api/settings", func(w http.ResponseWriter, _ *http.Request) { WriteJSON(w, map[string]any{"ok": true}) })
		srv := &http.Server{Handler: mux}
		go func() {
			<-ctx.Done()
			sctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = srv.Shutdown(sctx)
		}()
		if serr := srv.Serve(ln); serr != nil && serr != http.ErrServerClosed {
			return serr
		}
		return nil
	}

	h := New(dir, Hooks{ServeLocal: serveLocal})
	defer h.Halt()

	go func() {
		select {
		case <-firstConflict:
			// Exceed localOtherPebbleGrace (80ms) to ensure version mismatch waits rather than reusing old version.
			<-time.After(180 * time.Millisecond)
			_ = oldSrv.Close()
		case <-time.After(3 * time.Second):
		}
	}()

	h.Start(Prefs{Mode: "local"})
	snap := h.Snapshot()
	tbFailIf(t, snap.ActiveURL == "" || snap.StatusState != "", "expected local service to bind after old version exited, got %+v", snap)
	tbFailIf(t, attempts.Load() < 2, "expected takeover attempt after old version exited, got %d", attempts.Load())
}

func TestStartLocalFailsFastOnNonPebblePortConflict(t *testing.T) {
	origPoll, origDrain, origGrace := localAddrInUsePollPeriod, localDrainRetryTimeout, localOtherPebbleGrace
	localAddrInUsePollPeriod = 20 * time.Millisecond
	localDrainRetryTimeout = 5 * time.Second
	localOtherPebbleGrace = 3 * time.Second
	t.Cleanup(func() {
		localAddrInUsePollPeriod = origPoll
		localDrainRetryTimeout = origDrain
		localOtherPebbleGrace = origGrace
	})

	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	initCfg, _ := tbVal2(config.Load(dir, ""))(t)

	otherLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	port := otherLn.Addr().(*net.TCPAddr).Port
	tbMust(t, config.UpdateRaw(initCfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host, raw.HTTP.Port = "127.0.0.1", port
		return nil
	}))
	otherSrv := &http.Server{Handler: http.NotFoundHandler()}
	otherDone := make(chan struct{})
	go func() {
		_ = otherSrv.Serve(otherLn)
		close(otherDone)
	}()
	defer func() {
		_ = otherSrv.Close()
		<-otherDone
	}()

	var attempts atomic.Int32
	serveLocal := func(_ context.Context, d string) error {
		attempts.Add(1)
		cfg, _, lerr := config.Load(d, "")
		if lerr != nil {
			return lerr
		}
		ln, lerr := net.Listen("tcp", strings.TrimPrefix(cfg.HTTP.BaseURL(), "http://"))
		if lerr != nil {
			return lerr
		}
		_ = ln.Close()
		return nil
	}

	h := New(dir, Hooks{ServeLocal: serveLocal})
	defer h.Halt()

	t0 := time.Now()
	h.Start(Prefs{Mode: "local", DeviceName: "MacBookPro"})
	elapsed := time.Since(t0)
	snap := h.Snapshot()
	tbFailIf(t, snap.StatusState != "error" || !strings.Contains(strings.ToLower(snap.StatusError), "already in use by another process"), "expected friendly port-in-use error, got %+v", snap)
	tbFailIf(t, attempts.Load() != 1, "expected single attempt for non-Pebble port conflict, got %d", attempts.Load())
	tbFailIf(t, elapsed > 2*time.Second, "expected fast failure on non-Pebble conflict, took %v", elapsed)
}

func TestStartLocalTakesOverWhenReusedServiceExits(t *testing.T) {
	origPoll, origDrain, origGrace, origMon := localAddrInUsePollPeriod, localDrainRetryTimeout, localOtherPebbleGrace, localReusedMonitorPeriod
	localAddrInUsePollPeriod = 20 * time.Millisecond
	localDrainRetryTimeout = 5 * time.Second
	localOtherPebbleGrace = 60 * time.Millisecond
	localReusedMonitorPeriod = 30 * time.Millisecond
	t.Cleanup(func() {
		localAddrInUsePollPeriod = origPoll
		localDrainRetryTimeout = origDrain
		localOtherPebbleGrace = origGrace
		localReusedMonitorPeriod = origMon
	})

	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	tbMust(t, os.MkdirAll(filepath.Join(dir, "state"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(dir, "state", "cluster-identity.json"), []byte(`{"hostId":"host-takeover-1"}`), 0o600))

	extLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	port := extLn.Addr().(*net.TCPAddr).Port
	initCfg, _ := tbVal2(config.Load(dir, ""))(t)
	tbMust(t, config.UpdateRaw(initCfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host, raw.HTTP.Port = "127.0.0.1", port
		return nil
	}))

	extMux := http.NewServeMux()
	extMux.HandleFunc("/api/meta", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Pebble-PID", "999995")
		WriteJSON(w, map[string]any{"protocolVersion": 2, "hostId": "host-takeover-1"})
	})
	extMux.HandleFunc("/api/settings", func(w http.ResponseWriter, _ *http.Request) { WriteJSON(w, map[string]any{"ok": true}) })
	extSrv := &http.Server{Handler: extMux}
	extDone := make(chan struct{})
	go func() {
		_ = extSrv.Serve(extLn)
		close(extDone)
	}()
	defer func() {
		_ = extSrv.Close()
		<-extDone
	}()

	var boundSelf atomic.Bool
	serveLocal := func(ctx context.Context, d string) error {
		cfg, _, lerr := config.Load(d, "")
		if lerr != nil {
			return lerr
		}
		ln, lerr := net.Listen("tcp", strings.TrimPrefix(cfg.HTTP.BaseURL(), "http://"))
		if lerr != nil {
			return lerr
		}
		boundSelf.Store(true)
		mux := http.NewServeMux()
		mux.HandleFunc("/api/meta", func(w http.ResponseWriter, _ *http.Request) {
			WriteJSON(w, map[string]any{"protocolVersion": 2, "hostId": "host-takeover-1"})
		})
		mux.HandleFunc("/api/settings", func(w http.ResponseWriter, _ *http.Request) { WriteJSON(w, map[string]any{"ok": true}) })
		srv := &http.Server{Handler: mux}
		go func() {
			<-ctx.Done()
			sctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = srv.Shutdown(sctx)
		}()
		if serr := srv.Serve(ln); serr != nil && serr != http.ErrServerClosed {
			return serr
		}
		return nil
	}

	h := New(dir, Hooks{ServeLocal: serveLocal})
	defer h.Halt()

	// Step 1: Starts by reusing the healthy external Pebble instance.
	h.Start(Prefs{Mode: "local"})
	snap := h.Snapshot()
	tbFailIf(t, snap.ActiveURL == "" || snap.StatusState != "", "expected reuse of healthy external Pebble, got %+v", snap)
	tbFailIf(t, boundSelf.Load(), "should initially reuse external service rather than binding itself")

	// Step 2: External service exits; watchdog must detect and automatically take over port.
	_ = extSrv.Close()
	<-extDone

	deadline := time.Now().Add(3 * time.Second)
	pollTicker := time.NewTicker(20 * time.Millisecond)
	defer pollTicker.Stop()
	for time.Now().Before(deadline) && !boundSelf.Load() {
		<-pollTicker.C
	}
	tbFailIf(t, !boundSelf.Load(), "expected reused-service watchdog to take over port after external service exited")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur := h.Snapshot()
		if cur.ActiveURL != "" && cur.StatusState == "" {
			return
		}
		<-pollTicker.C
	}
	t.Fatalf("expected healthy ActiveURL after watchdog takeover, got %+v", h.Snapshot())
}

func TestStartLocalPreProbesReusableServiceWithoutInvokingServeLocal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tbMust(t, EnsureConfig(dir))
	tbMust(t, os.MkdirAll(filepath.Join(dir, "state"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(dir, "state", "cluster-identity.json"), []byte(`{"hostId":"host-preprobe-1"}`), 0o600))

	extLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	port := extLn.Addr().(*net.TCPAddr).Port
	cfg, _ := tbVal2(config.Load(dir, ""))(t)
	tbMust(t, config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host, raw.HTTP.Port = "127.0.0.1", port
		return nil
	}))

	extMux := http.NewServeMux()
	extMux.HandleFunc("/api/meta", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Pebble-PID", "999994")
		WriteJSON(w, map[string]any{"protocolVersion": 2, "hostId": "host-preprobe-1"})
	})
	extMux.HandleFunc("/api/settings", func(w http.ResponseWriter, _ *http.Request) {
		WriteJSON(w, map[string]any{"ok": true})
	})
	extSrv := &http.Server{Handler: extMux}
	extDone := make(chan struct{})
	go func() {
		_ = extSrv.Serve(extLn)
		close(extDone)
	}()
	defer func() {
		_ = extSrv.Close()
		<-extDone
	}()

	var serveLocalCalls atomic.Int32
	h := New(dir, Hooks{ServeLocal: func(ctx context.Context, d string) error {
		serveLocalCalls.Add(1)
		return syscall.EADDRINUSE
	}})
	defer h.Halt()

	h.Start(Prefs{Mode: "local"})
	snap := h.Snapshot()
	tbFailIf(t, snap.ActiveURL == "" || snap.StatusState != "", "expected reuse of healthy external service, got %+v", snap)
	if n := serveLocalCalls.Load(); n != 0 {
		t.Fatalf("expected ServeLocal NOT to be invoked when healthy same-origin service is already listening, got calls=%d", n)
	}
}

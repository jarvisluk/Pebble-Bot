package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type meshLeaveBenchEnv struct {
	tmp   string
	cfg   *config.HubConfig
	store *state.Store
	hub   *hub.Hub
	srv   *HTTPServer
	peers []mesh.PeerID
}

func newMeshLeaveBenchEnv(tb testing.TB) *meshLeaveBenchEnv {
	tb.Helper()
	tmp := tb.TempDir()
	if _, _, err := config.EnsureStarterConfig(tmp, "opencode"); err != nil {
		tb.Fatalf("EnsureStarterConfig: %v", err)
	}
	cfg, _, err := config.Load(tmp, "")
	if err != nil {
		tb.Fatalf("config.Load: %v", err)
	}
	enabled := true
	cfg.Mesh = &config.MeshConfig{
		Enabled:    &enabled,
		ListenAddr: "127.0.0.1:0",
	}
	cfg.Node = &config.NodeConfig{
		ID:           "local-studio",
		Name:         "Local Studio",
		PriorityTier: protocol.PeerPriorityStandard,
	}
	cfg.HTTP = config.HTTPConfig{
		Host:     "127.0.0.1",
		APIToken: "admin-tok",
	}
	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		tb.Fatalf("state.NewStore: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "opencode"})
	h := hub.New(cfg, store, nil, reg)
	srv := NewHTTPServer(h, cfg.HTTP)

	peers := make([]mesh.PeerID, 8)
	for i := range peers {
		id, gerr := mesh.GenerateIdentity()
		if gerr != nil {
			tb.Fatalf("GenerateIdentity: %v", gerr)
		}
		peers[i] = id.PeerID
	}

	tb.Cleanup(func() {
		_ = srv.Shutdown(context.Background())
		h.Close()
	})
	return &meshLeaveBenchEnv{
		tmp:   tmp,
		cfg:   cfg,
		store: store,
		hub:   h,
		srv:   srv,
		peers: peers,
	}
}

func (e *meshLeaveBenchEnv) populate(tb testing.TB, pushDeviceCount int) {
	tb.Helper()
	// 1. Sync & Mesh config state (in-memory + on-disk)
	syncPeers := []config.SyncPeerConfig{
		{ID: "peer-box-1", Label: "Peer Box 1", URL: "http://127.0.0.1:19991", Token: "tok-1", Priority: 10},
		{ID: "peer-box-2", Label: "Peer Box 2", URL: "http://127.0.0.1:19992", Token: "tok-2", Priority: 20},
		{ID: "peer-box-3", Label: "Peer Box 3", URL: "http://127.0.0.1:19993", Token: "tok-3", Priority: 30},
		{ID: "peer-box-4", Label: "Peer Box 4", URL: "http://127.0.0.1:19994", Token: "tok-4", Priority: 40},
	}
	e.cfg.Sync = &config.SyncConfig{
		ClusterName: "bench-cluster",
		Role:        "standby",
		Priority:    20,
		PeerURL:     "http://127.0.0.1:19991",
		PeerToken:   "tok-1",
		Peers:       syncPeers,
	}
	if e.cfg.Mesh != nil {
		e.cfg.Mesh.DeviceOrder = []string{"local-studio", "peer-box-1", "peer-box-2", "peer-box-3"}
		e.cfg.Mesh.OnDemandDevices = []string{"node-gpu-0", "node-gpu-1"}
		e.cfg.Mesh.DeviceOrderUpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if err := config.UpdateRawNoSync(e.cfg, func(raw *config.HubConfig) error {
		raw.Sync = e.cfg.Sync
		if raw.Mesh == nil {
			raw.Mesh = &config.MeshConfig{}
		}
		raw.Mesh.DeviceOrder = append([]string(nil), e.cfg.Mesh.DeviceOrder...)
		raw.Mesh.OnDemandDevices = append([]string(nil), e.cfg.Mesh.OnDemandDevices...)
		raw.Mesh.DeviceOrderUpdatedAt = e.cfg.Mesh.DeviceOrderUpdatedAt
		return nil
	}); err != nil {
		tb.Fatalf("populate config: %v", err)
	}

	// 2. Mesh device peers
	for i, p := range e.peers {
		e.hub.RegisterDeviceMeshPeer(fmt.Sprintf("peer-box-%d", i), p, fmt.Sprintf("127.0.0.1:%d", 24000+i))
	}

	// 3. Connected nodes in node.Registry
	for i := 0; i < 6; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		_, _ = e.hub.Nodes().Poll(ctx, node.PollRequest{
			ID:           fmt.Sprintf("node-gpu-%d", i),
			Name:         fmt.Sprintf("GPU Node %d", i),
			PriorityTier: protocol.PeerPriorityOnDemand,
			Permissions:  []string{node.PermExec},
		}, time.Millisecond)
		cancel()
	}

	// 4. Active invites & pending LAN join requests
	now := time.Now().UTC()
	e.srv.meshOnboard.mu.Lock()
	e.srv.meshOnboard.invites = make(map[string]*meshInviteRecord, 5)
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("inv_bench_%d", i)
		e.srv.meshOnboard.invites[id] = &meshInviteRecord{
			ID:          id,
			EnrollToken: fmt.Sprintf("enroll-token-%d", i),
			URI:         "pebble://invite/bench",
			CreatedAt:   now,
			ExpiresAt:   now.Add(10 * time.Minute),
			MaxUses:     3,
		}
	}
	e.srv.meshOnboard.joinReqs = make(map[string]*lanJoinRequestRecord, 5)
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("ljr_bench_%d", i)
		e.srv.meshOnboard.joinReqs[id] = &lanJoinRequestRecord{
			ID:        id,
			PeerID:    e.peers[i%len(e.peers)].String(),
			Name:      fmt.Sprintf("Phone %d", i),
			Role:      protocol.PeerPriorityClientOnly,
			Status:    "pending",
			CreatedAt: now,
			ExpiresAt: now.Add(90 * time.Second),
			nonce:     "1234567890abcdef",
		}
	}
	e.srv.meshOnboard.mu.Unlock()

	// 5. SQLite cluster manifest meta keys + 50+ push devices
	if err := e.store.SetMetaBatch(map[string]string{
		"cluster_manifest":    `{"clusterId":"bench-cluster","epoch":9,"hosts":[{"hostId":"local-studio"},{"hostId":"peer-box-1"}]}`,
		"cluster_manifest_v1": `{"clusterId":"bench-cluster","epoch":9,"hosts":[{"hostId":"local-studio"},{"hostId":"peer-box-1"}]}`,
	}); err != nil {
		tb.Fatalf("SetMetaBatch: %v", err)
	}
	pushDevs := make([]state.PushDevice, pushDeviceCount)
	for i := 0; i < pushDeviceCount; i++ {
		pushDevs[i] = state.PushDevice{
			DeviceID:  fmt.Sprintf("iphone-bench-%03d", i),
			Platform:  "ios",
			Env:       "production",
			BundleID:  "com.pebble.ios",
			PushToken: fmt.Sprintf("apns-tok-%03d", i),
			Enabled:   true,
		}
	}
	if err := e.store.UpsertPushDevicesBatch(pushDevs); err != nil {
		tb.Fatalf("UpsertPushDevicesBatch: %v", err)
	}
	e.srv.fleetRuntime().SetState(cluster.RoleActive, "local-studio")
}

func BenchmarkMeshLeavePopulated(b *testing.B) {
	env := newMeshLeaveBenchEnv(b)
	handler := env.srv.srv.Handler

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		env.populate(b, 60)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/mesh/leave", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer admin-tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		b.StartTimer()

		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("POST /api/mesh/leave status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
}

func BenchmarkMeshLeaveIdempotentStorm(b *testing.B) {
	env := newMeshLeaveBenchEnv(b)
	handler := env.srv.srv.Handler

	// Ensure standalone baseline before storm.
	initReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/mesh/leave", strings.NewReader(`{}`))
	initReq.Header.Set("Authorization", "Bearer admin-tok")
	initReq.Header.Set("Content-Type", "application/json")
	initRec := httptest.NewRecorder()
	handler.ServeHTTP(initRec, initReq)
	if initRec.Code != http.StatusOK {
		b.Fatalf("initial leave failed: %d %s", initRec.Code, initRec.Body.String())
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/mesh/leave", strings.NewReader(`{}`))
			req.Header.Set("Authorization", "Bearer admin-tok")
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				b.Errorf("POST /api/mesh/leave status=%d body=%s", rec.Code, rec.Body.String())
			}
		}
	})
}

func BenchmarkHubLeaveMeshNetwork(b *testing.B) {
	b.Run("Standalone", func(b *testing.B) {
		env := newMeshLeaveBenchEnv(b)
		if _, err := env.hub.LeaveMeshNetwork(); err != nil {
			b.Fatalf("initial LeaveMeshNetwork: %v", err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := env.hub.LeaveMeshNetwork(); err != nil {
				b.Fatalf("LeaveMeshNetwork: %v", err)
			}
		}
	})

	b.Run("Populated", func(b *testing.B) {
		env := newMeshLeaveBenchEnv(b)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			env.populate(b, 60)
			b.StartTimer()
			res, err := env.hub.LeaveMeshNetwork()
			if err != nil {
				b.Fatalf("LeaveMeshNetwork: %v", err)
			}
			if res.RemovedMobileClients != 60 {
				b.Fatalf("expected 60 removedMobileClients, got %d", res.RemovedMobileClients)
			}
		}
	})
}

func TestMeshLeaveStressConcurrency(t *testing.T) {
	t.Parallel()
	env := newMeshLeaveBenchEnv(t)
	env.populate(t, 50)
	handler := env.srv.srv.Handler

	goroutines, reqsPerWorker := 120, 10
	if testing.Short() {
		goroutines, reqsPerWorker = 24, 4
	}
	totalReqs := goroutines * reqsPerWorker

	latencies := make([]time.Duration, totalReqs)
	var errCount atomic.Int64
	var wg sync.WaitGroup

	start := time.Now()
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < reqsPerWorker; j++ {
				idx := worker*reqsPerWorker + j
				var method, path, body string
				switch (worker + j) % 4 {
				case 0:
					method, path, body = http.MethodPost, "/api/mesh/leave", `{}`
				case 1:
					method, path = http.MethodGet, "/api/mesh/status"
				case 2:
					method, path = http.MethodGet, "/api/cluster/status"
				default:
					method, path = http.MethodGet, "/api/settings"
				}
				req := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
				req.Header.Set("Authorization", "Bearer admin-tok")
				if body != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				rec := httptest.NewRecorder()
				t0 := time.Now()
				handler.ServeHTTP(rec, req)
				latencies[idx] = time.Since(t0)
				if rec.Code != http.StatusOK {
					errCount.Add(1)
					t.Errorf("%s %s = %d body=%s", method, path, rec.Code, rec.Body.String())
				}
			}
		}(g)
	}
	wg.Wait()
	elapsed := time.Since(start)

	if errCount.Load() > 0 {
		t.Fatalf("stress test had %d failed requests", errCount.Load())
	}

	slices.Sort(latencies)
	p50 := latencies[len(latencies)*50/100]
	p99 := latencies[len(latencies)*99/100]
	qps := float64(totalReqs) / elapsed.Seconds()
	t.Logf("STRESS_RESULT goroutines=%d total=%d elapsed=%v QPS=%.1f P50=%v P99=%v",
		goroutines, totalReqs, elapsed.Round(time.Microsecond), qps, p50, p99)
}

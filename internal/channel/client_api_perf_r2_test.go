package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newPerfR2TestServer(t testing.TB, apiToken string) (*HTTPServer, *hub.Hub, *state.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{
		StateFile: filepath.Join(dir, "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: dir, Harness: "claude"},
		},
	}
	h := hub.New(cfg, st, nil, harness.NewRegistry())
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 0, APIToken: apiToken})
	return srv, h, st
}

func doPerfReq(srv *HTTPServer, method, target, token, body string) *httptest.ResponseRecorder {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, target, nil)
	}
	r.Host = "127.0.0.1:3789"
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, r)
	return rec
}

func TestSettingsPerfSWRAndInvalidation(t *testing.T) {
	srv, _, _ := newPerfR2TestServer(t, "tok")

	// Cold request populates topo cache.
	rec1 := doPerfReq(srv, http.MethodGet, "/api/settings", "tok", "")
	if rec1.Code != http.StatusOK {
		t.Fatalf("cold GET /api/settings = %d %s", rec1.Code, rec1.Body.String())
	}

	// Concurrent warm reads must succeed race-free from cache.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := doPerfReq(srv, http.MethodGet, "/api/settings", "tok", "")
			if rec.Code != http.StatusOK {
				t.Errorf("warm GET /api/settings = %d", rec.Code)
			}
		}()
	}
	wg.Wait()

	// Mutation via PUT /api/settings must be reflected immediately with zero staleness.
	putRec := doPerfReq(srv, http.MethodPut, "/api/settings", "tok", `{"node":{"name":"PerfMini"},"desktop":{"allowPeerView":false}}`)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings = %d %s", putRec.Code, putRec.Body.String())
	}
	recAfter := doPerfReq(srv, http.MethodGet, "/api/settings", "tok", "")
	if recAfter.Code != http.StatusOK {
		t.Fatalf("post-PUT GET /api/settings = %d", recAfter.Code)
	}
	var body struct {
		Node struct {
			Name string `json:"name"`
		} `json:"node"`
		Desktop struct {
			AllowPeerView bool `json:"allowPeerView"`
		} `json:"desktop"`
	}
	if err := json.Unmarshal(recAfter.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if body.Node.Name != "PerfMini" || body.Desktop.AllowPeerView {
		t.Fatalf("stale settings after PUT: %+v", body)
	}

	// ?fresh=1 forces refresh and succeeds.
	freshRec := doPerfReq(srv, http.MethodGet, "/api/settings?fresh=1", "tok", "")
	if freshRec.Code != http.StatusOK {
		t.Fatalf("fresh GET /api/settings = %d", freshRec.Code)
	}
}

func TestLanPeersPerfSWRAndSingleflight(t *testing.T) {
	srv, _, _ := newPerfR2TestServer(t, "tok")
	var browseCalls atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv.meshOnboard.browseFn = func(_ context.Context, _ time.Duration, _ string) ([]mesh.LANDiscoveredPeer, error) {
		if browseCalls.Add(1) == 1 {
			started <- struct{}{}
			<-release
		}
		return []mesh.LANDiscoveredPeer{
			{PeerID: "peer-1", MeshID: "mesh-1", Name: "PeerOne", PriorityTier: "primary", MeshPort: 4433, Addrs: []string{"192.168.1.10:4433"}},
		}, nil
	}

	// 8 concurrent cold requests must coalesce via singleflight into 1 browse call.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := doPerfReq(srv, http.MethodGet, "/api/mesh/lan-peers", "tok", "")
			if rec.Code != http.StatusOK {
				t.Errorf("cold GET /api/mesh/lan-peers = %d", rec.Code)
			}
		}()
	}
	<-started
	close(release)
	wg.Wait()
	if got := browseCalls.Load(); got != 1 {
		t.Fatalf("concurrent cold browseCalls = %d, want 1", got)
	}

	// Warm request must hit cache without calling browseFn again.
	start := time.Now()
	warmRec := doPerfReq(srv, http.MethodGet, "/api/mesh/lan-peers", "tok", "")
	warmDur := time.Since(start)
	if warmRec.Code != http.StatusOK {
		t.Fatalf("warm GET /api/mesh/lan-peers = %d", warmRec.Code)
	}
	if got := browseCalls.Load(); got != 1 {
		t.Fatalf("warm browseCalls = %d, want 1", got)
	}
	if warmDur > 20*time.Millisecond {
		t.Fatalf("warm GET /api/mesh/lan-peers took %v, expected < 20ms", warmDur)
	}

	// ?fresh=1 bypasses cache and invokes browseFn.
	freshRec := doPerfReq(srv, http.MethodGet, "/api/mesh/lan-peers?fresh=1", "tok", "")
	if freshRec.Code != http.StatusOK {
		t.Fatalf("fresh GET /api/mesh/lan-peers = %d", freshRec.Code)
	}
	if got := browseCalls.Load(); got != 2 {
		t.Fatalf("fresh browseCalls = %d, want 2", got)
	}
}

func TestPeerDesktopStatePerfSWRAndInvalidation(t *testing.T) {
	srv, _, _ := newPerfR2TestServer(t, "tok")
	var metricCalls atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(_ context.Context, _ string) desktop.DisplayMetrics {
			if metricCalls.Add(1) == 1 {
				started <- struct{}{}
				<-release
			}
			return desktop.DisplayMetrics{LogicalX: 0, LogicalY: 0, LogicalWidth: 1920, LogicalHeight: 1080}
		},
	}

	// 6 concurrent cold requests coalesce via singleflight into 1 displayMetrics call.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := doPerfReq(srv, http.MethodGet, "/api/peer/desktop/state", "tok", "")
			if rec.Code != http.StatusOK {
				t.Errorf("cold GET /api/peer/desktop/state = %d %s", rec.Code, rec.Body.String())
			}
		}()
	}
	<-started
	close(release)
	wg.Wait()
	if got := metricCalls.Load(); got != 1 {
		t.Fatalf("concurrent cold displayMetrics calls = %d, want 1", got)
	}

	// Warm hit must not call displayMetrics again.
	start := time.Now()
	warmRec := doPerfReq(srv, http.MethodGet, "/api/peer/desktop/state", "tok", "")
	warmDur := time.Since(start)
	if warmRec.Code != http.StatusOK {
		t.Fatalf("warm GET /api/peer/desktop/state = %d", warmRec.Code)
	}
	if got := metricCalls.Load(); got != 1 {
		t.Fatalf("warm displayMetrics calls = %d, want 1", got)
	}
	if warmDur > 20*time.Millisecond {
		t.Fatalf("warm GET /api/peer/desktop/state took %v, expected < 20ms", warmDur)
	}

	// Disabling peer view via PUT /api/settings must take effect immediately (403).
	putRec := doPerfReq(srv, http.MethodPut, "/api/settings", "tok", `{"desktop":{"allowPeerView":false}}`)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings disable peer view = %d", putRec.Code)
	}
	deniedRec := doPerfReq(srv, http.MethodGet, "/api/peer/desktop/state", "tok", "")
	if deniedRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 after disabling peer view, got %d", deniedRec.Code)
	}
}

func TestIntranetServicesPerfSWRAndInvalidation(t *testing.T) {
	srv, _, _ := newPerfR2TestServer(t, "tok")

	// Cold call populates SWR cache.
	rec1 := doPerfReq(srv, http.MethodGet, "/api/intranet/services", "tok", "")
	if rec1.Code != http.StatusOK {
		t.Fatalf("cold GET /api/intranet/services = %d %s", rec1.Code, rec1.Body.String())
	}

	// Concurrent warm calls return rapidly from cache.
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := doPerfReq(srv, http.MethodGet, "/api/intranet/services", "tok", "")
			if rec.Code != http.StatusOK {
				t.Errorf("warm GET /api/intranet/services = %d", rec.Code)
			}
		}()
	}
	wg.Wait()
	if dur := time.Since(start); dur > 50*time.Millisecond {
		t.Fatalf("8 concurrent warm GET /api/intranet/services took %v, expected < 50ms", dur)
	}

	// Mutation invalidates cache and reflects updated hiddenPorts immediately.
	hideRec := doPerfReq(srv, http.MethodPost, "/api/intranet/hidden-ports", "tok", `{"port":8088,"hidden":true}`)
	if hideRec.Code != http.StatusOK {
		t.Fatalf("POST /api/intranet/hidden-ports = %d %s", hideRec.Code, hideRec.Body.String())
	}
	afterRec := doPerfReq(srv, http.MethodGet, "/api/intranet/services", "tok", "")
	if afterRec.Code != http.StatusOK || !strings.Contains(afterRec.Body.String(), "8088") {
		t.Fatalf("expected hidden port 8088 immediately after mutation, got %d %s", afterRec.Code, afterRec.Body.String())
	}
}

func TestTaskGetPerfSingleLookupAndNotFound(t *testing.T) {
	srv, _, st := newPerfR2TestServer(t, "tok")
	task, err := st.CreateBotTask(state.BotTask{
		ID:     "tsk_perf_local_1",
		BotID:  "alpha",
		Kind:   state.TaskKindWorker,
		Title:  "Fast Local Task",
		Status: state.TaskStatusCompleted,
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}

	rec := doPerfReq(srv, http.MethodGet, "/api/tasks/"+task.ID, "tok", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/tasks/%s = %d %s", task.ID, rec.Code, rec.Body.String())
	}
	var got state.BotTask
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode task: %v", err)
	}
	if got.ID != task.ID || got.Title != "Fast Local Task" {
		t.Fatalf("unexpected task: %+v", got)
	}

	nfRec := doPerfReq(srv, http.MethodGet, "/api/tasks/tsk_does_not_exist", "tok", "")
	if nfRec.Code != http.StatusNotFound {
		t.Fatalf("missing task status = %d, want 404", nfRec.Code)
	}
}

func TestDebugLogsMeshPerfSWRAndClearInvalidation(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	enabled := true
	cfgA := &config.HubConfig{StateFile: filepath.Join(dirA, "hub.db"), Mesh: &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}}
	cfgB := &config.HubConfig{StateFile: filepath.Join(dirB, "hub.db"), Mesh: &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}}

	stA, err := state.NewStore(cfgA.StateFile)
	if err != nil {
		t.Fatalf("NewStore A: %v", err)
	}
	defer func() { _ = stA.Close() }()
	hubA := hub.New(cfgA, stA, nil, harness.NewRegistry())
	defer hubA.Close()
	if err := hubA.StartMesh(); err != nil {
		t.Fatalf("StartMesh A: %v", err)
	}

	stB, err := state.NewStore(cfgB.StateFile)
	if err != nil {
		t.Fatalf("NewStore B: %v", err)
	}
	defer func() { _ = stB.Close() }()
	hubB := hub.New(cfgB, stB, nil, harness.NewRegistry())
	defer hubB.Close()
	if err := hubB.StartMesh(); err != nil {
		t.Fatalf("StartMesh B: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	peerB := hubB.MeshNode().PeerID()
	hubB.RegisterDeviceMeshPeer("hub-a", hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())
	if _, err := hubA.MeshNode().DialAddr(ctx, hubB.MeshNode().LocalAddr().String(), &peerB); err != nil {
		t.Fatalf("DialAddr A->B: %v", err)
	}

	hubA.DiagLogs().Append(diaglog.Entry{TS: 1000, Level: "info", Source: "hub", SourceID: "hub-a", SourceName: "HubA", Category: "perf", Message: "local-1"})
	hubB.DiagLogs().Append(diaglog.Entry{TS: 1500, Level: "warn", Source: "hub", SourceID: "hub-b", SourceName: "HubB", Category: "perf", Message: "remote-1"})

	srv := NewHTTPServer(hubA, config.HTTPConfig{Host: "127.0.0.1", Port: 0, APIToken: "mesh-tok"})

	// Cold query populates SWR cache.
	rec1 := doPerfReq(srv, http.MethodGet, "/api/debug/logs?scope=mesh&limit=50", "mesh-tok", "")
	if rec1.Code != http.StatusOK || !strings.Contains(rec1.Body.String(), "remote-1") {
		t.Fatalf("cold scope=mesh = %d %s", rec1.Code, rec1.Body.String())
	}

	// Warm query hits cache in microseconds.
	start := time.Now()
	rec2 := doPerfReq(srv, http.MethodGet, "/api/debug/logs?scope=mesh&limit=50", "mesh-tok", "")
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), "remote-1") {
		t.Fatalf("warm scope=mesh = %d %s", rec2.Code, rec2.Body.String())
	}
	if dur := time.Since(start); dur > 20*time.Millisecond {
		t.Fatalf("warm scope=mesh took %v, expected < 20ms", dur)
	}

	// DELETE /api/debug/logs?scope=mesh must invalidate cache immediately.
	delRec := doPerfReq(srv, http.MethodDelete, "/api/debug/logs?scope=mesh", "mesh-tok", "")
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE scope=mesh = %d %s", delRec.Code, delRec.Body.String())
	}
	rec3 := doPerfReq(srv, http.MethodGet, "/api/debug/logs?scope=mesh&limit=50", "mesh-tok", "")
	if rec3.Code != http.StatusOK || strings.Contains(rec3.Body.String(), "remote-1") {
		t.Fatalf("expected remote-1 cleared after DELETE, got %d %s", rec3.Code, rec3.Body.String())
	}
}

func BenchmarkSettingsGETSteadyState(b *testing.B) {
	srv, _, _ := newPerfR2TestServer(b, "tok")
	// Warm up SWR topo cache.
	_ = doPerfReq(srv, http.MethodGet, "/api/settings", "tok", "")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := doPerfReq(srv, http.MethodGet, "/api/settings", "tok", "")
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkLanPeersGETSteadyState(b *testing.B) {
	srv, _, _ := newPerfR2TestServer(b, "tok")
	srv.meshOnboard.browseFn = func(_ context.Context, _ time.Duration, _ string) ([]mesh.LANDiscoveredPeer, error) {
		time.Sleep(50 * time.Millisecond) // archcheck:allow simulated mDNS/display probe latency in benchmark
		return []mesh.LANDiscoveredPeer{
			{PeerID: "peer-1", MeshID: "mesh-1", Name: "MacMini", PriorityTier: "primary", MeshPort: 4433, Addrs: []string{"192.168.1.10:4433"}},
		}, nil
	}
	_ = doPerfReq(srv, http.MethodGet, "/api/mesh/lan-peers", "tok", "")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := doPerfReq(srv, http.MethodGet, "/api/mesh/lan-peers", "tok", "")
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkLanPeersGETFreshUncached(b *testing.B) {
	srv, _, _ := newPerfR2TestServer(b, "tok")
	srv.meshOnboard.browseFn = func(_ context.Context, _ time.Duration, _ string) ([]mesh.LANDiscoveredPeer, error) {
		time.Sleep(50 * time.Millisecond) // archcheck:allow simulated mDNS/display probe latency in benchmark
		return []mesh.LANDiscoveredPeer{
			{PeerID: "peer-1", MeshID: "mesh-1", Name: "MacMini", PriorityTier: "primary", MeshPort: 4433, Addrs: []string{"192.168.1.10:4433"}},
		}, nil
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := doPerfReq(srv, http.MethodGet, "/api/mesh/lan-peers?fresh=1", "tok", "")
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkPeerDesktopStateGETSteadyState(b *testing.B) {
	srv, _, _ := newPerfR2TestServer(b, "tok")
	srv.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(_ context.Context, _ string) desktop.DisplayMetrics {
			time.Sleep(50 * time.Millisecond) // archcheck:allow simulated mDNS/display probe latency in benchmark
			return desktop.DisplayMetrics{LogicalWidth: 1920, LogicalHeight: 1080}
		},
	}
	_ = doPerfReq(srv, http.MethodGet, "/api/peer/desktop/state", "tok", "")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := doPerfReq(srv, http.MethodGet, "/api/peer/desktop/state", "tok", "")
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkPeerDesktopStateGETFreshUncached(b *testing.B) {
	srv, _, _ := newPerfR2TestServer(b, "tok")
	srv.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(_ context.Context, _ string) desktop.DisplayMetrics {
			time.Sleep(50 * time.Millisecond) // archcheck:allow simulated mDNS/display probe latency in benchmark
			return desktop.DisplayMetrics{LogicalWidth: 1920, LogicalHeight: 1080}
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := doPerfReq(srv, http.MethodGet, "/api/peer/desktop/state?fresh=1", "tok", "")
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkIntranetServicesGETSteadyState(b *testing.B) {
	srv, _, _ := newPerfR2TestServer(b, "tok")
	_ = doPerfReq(srv, http.MethodGet, "/api/intranet/services", "tok", "")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := doPerfReq(srv, http.MethodGet, "/api/intranet/services", "tok", "")
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkTaskGetSteadyState(b *testing.B) {
	srv, _, st := newPerfR2TestServer(b, "tok")
	task, err := st.CreateBotTask(state.BotTask{
		ID:     "tsk_bench_1",
		BotID:  "alpha",
		Kind:   state.TaskKindWorker,
		Title:  "Bench Task",
		Status: state.TaskStatusCompleted,
	})
	if err != nil {
		b.Fatalf("CreateBotTask: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := doPerfReq(srv, http.MethodGet, "/api/tasks/"+task.ID, "tok", "")
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkDebugLogsGETLocalSteadyState(b *testing.B) {
	srv, h, _ := newPerfR2TestServer(b, "tok")
	for i := 0; i < 200; i++ {
		h.DiagLogs().Append(diaglog.Entry{Level: "info", Source: "hub", SourceID: "hub-a", Category: "perf", Message: "sample log line"})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := doPerfReq(srv, http.MethodGet, "/api/debug/logs?limit=50", "tok", "")
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

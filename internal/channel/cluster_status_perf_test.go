package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestClusterStatusMutationFreshnessAndClientIsolation(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(
		t,
		`{
		"http":{"apiToken":"tok"},
		"sync":{
			"priority":10,
			"peers":[
				{"id":"peer-a","label":"Peer A","url":"http://127.0.0.1:19981","priority":20},
				{"id":"peer-b","label":"Peer B","url":"http://127.0.0.1:19982","priority":30}
			]
		},
		"bots":[{"id":"ops","name":"Ops"}]
	}`,
	)
	mux, selfHostID := srv.srv.Handler, h.HostID()
	srv.SetOwnerAuthVerifier(func(context.Context, string) error { return nil })

	doReq := func(method, path, body string, hdrs map[string]string, remoteAddr string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Host = "127.0.0.1:3789"
		if remoteAddr != "" {
			r.RemoteAddr = remoteAddr
		}
		r.Header.Set("Origin", "http://127.0.0.1:3789")
		r.Header.Set("Authorization", "Bearer tok")
		for k, v := range hdrs {
			r.Header.Set(k, v)
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		return rr
	}

	type statusSnap struct {
		SelfHostID      string            `json:"selfHostId"`
		RoleState       cluster.RoleState `json:"roleState"`
		Hosts           []clusterHostView `json:"hosts"`
		Peers           []meshPeerView    `json:"peers"`
		DeviceOrder     []string          `json:"deviceOrder"`
		OnDemandDevices []string          `json:"onDemandDevices"`
	}
	getStatus := func(hdrs map[string]string, remoteAddr string) statusSnap {
		t.Helper()
		rec := doReq(http.MethodGet, "/api/cluster/status", "", hdrs, remoteAddr)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/cluster/status = %d: %s", rec.Code, rec.Body.String())
		}
		var out statusSnap
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode cluster status: %v", err)
		}
		return out
	}

	// 1. Warm the cache and verify baseline.
	st0 := getStatus(nil, "")
	if st0.SelfHostID != selfHostID || len(st0.Hosts) != 3 {
		t.Fatalf("unexpected baseline status: self=%q hosts=%d", st0.SelfHostID, len(st0.Hosts))
	}

	// 2. Client-specific isClientDevice isolation on the SAME cached snapshot.
	localDesktop := getStatus(map[string]string{
		"X-Pebble-Client":    "apple",
		headerClientPlatform: testDesktopPlatformForGOOS(),
	}, "127.0.0.1:50101")
	remoteDesktop := getStatus(map[string]string{
		"X-Pebble-Client":    "apple",
		headerClientPlatform: "macos",
		headerClientHostID:   "peer-a",
	}, "198.51.100.20:50102")
	mobileClient := getStatus(map[string]string{
		"X-Pebble-Client":    "ios",
		headerClientPlatform: "ios",
	}, "127.0.0.1:50103")

	for _, p := range localDesktop.Peers {
		if p.IsClientDevice == nil {
			t.Fatalf("localDesktop peer %s missing isClientDevice", p.ID)
		}
		if p.IsSelf && !*p.IsClientDevice {
			t.Fatalf("localDesktop self peer should have isClientDevice=true")
		}
		if !p.IsSelf && *p.IsClientDevice {
			t.Fatalf("localDesktop non-self peer %s should have isClientDevice=false", p.ID)
		}
	}
	for _, p := range remoteDesktop.Peers {
		if p.IsClientDevice == nil {
			t.Fatalf("remoteDesktop peer %s missing isClientDevice", p.ID)
		}
		if p.ID == "peer-a" && !*p.IsClientDevice {
			t.Fatalf("remoteDesktop peer-a should have isClientDevice=true")
		}
		if p.ID != "peer-a" && *p.IsClientDevice {
			t.Fatalf("remoteDesktop peer %s should have isClientDevice=false", p.ID)
		}
	}
	for _, p := range mobileClient.Peers {
		if p.IsClientDevice == nil || *p.IsClientDevice {
			t.Fatalf("mobileClient peer %s should have isClientDevice=false", p.ID)
		}
	}

	// 3. Bounded client-variant cache: 30 unique clientHostIDs must cap cache entries at clusterStatusMaxClientVariants.
	for i := 0; i < 30; i++ {
		cid := fmt.Sprintf("ephemeral-client-%d", i)
		st := getStatus(map[string]string{
			"X-Pebble-Client":    "apple",
			headerClientPlatform: "macos",
			headerClientHostID:   cid,
		}, "198.51.100.30:50200")
		if st.SelfHostID != selfHostID {
			t.Fatalf("unexpected selfHostId for %s", cid)
		}
	}
	if rendered := srv.fleetRuntime().StatusCache().LoadRendered(); rendered != nil {
		if got := rendered.EncodedCount(); got > clusterStatusMaxClientVariants {
			t.Fatalf("encoded client variant cache exceeded cap: got %d > %d", got, clusterStatusMaxClientVariants)
		}
	}

	// 4. Reorder hosts -> immediate reflection.
	recReorder := doReq(http.MethodPost, "/api/cluster/hosts/reorder", fmt.Sprintf(`{"hostIds":["peer-b","peer-a",%q]}`, selfHostID), nil, "")
	if recReorder.Code != http.StatusOK {
		t.Fatalf("reorder = %d: %s", recReorder.Code, recReorder.Body.String())
	}
	stReordered := getStatus(nil, "")
	if len(stReordered.Hosts) < 3 || stReordered.Hosts[0].HostID != "peer-b" || stReordered.Hosts[1].HostID != "peer-a" {
		t.Fatalf("reorder not immediately reflected in /api/cluster/status: %+v", stReordered.Hosts)
	}

	// 5. Yield -> immediate roleState == handing_back.
	recYield := doReq(http.MethodPost, "/api/cluster/yield", `{}`, nil, "")
	if recYield.Code != http.StatusOK {
		t.Fatalf("yield = %d: %s", recYield.Code, recYield.Body.String())
	}
	stYield := getStatus(nil, "")
	if stYield.RoleState != cluster.RoleHandingBack {
		t.Fatalf("expected roleState=%q after yield, got %q", cluster.RoleHandingBack, stYield.RoleState)
	}

	// 6. Direct Hub SetMeshDeviceSchedule mutation -> immediate reflection.
	onDemand := []string{"peer-b"}
	if _, err := h.SetMeshDeviceSchedule([]string{"peer-a", selfHostID}, &onDemand); err != nil {
		t.Fatalf("SetMeshDeviceSchedule: %v", err)
	}
	stSched := getStatus(nil, "")
	if !slices.Equal(stSched.DeviceOrder, []string{"peer-a", selfHostID}) || !slices.Equal(stSched.OnDemandDevices, []string{"peer-b"}) {
		t.Fatalf("schedule mutation not immediately reflected: order=%v onDemand=%v", stSched.DeviceOrder, stSched.OnDemandDevices)
	}

	// 7. Settings change (allowPeerView=false) -> immediate reflection on self host.
	recSettings := doReq(http.MethodPut, "/api/settings", `{"desktop":{"allowPeerView":false}}`, nil, "")
	if recSettings.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings = %d: %s", recSettings.Code, recSettings.Body.String())
	}
	stSettings := getStatus(nil, "")
	for _, host := range stSettings.Hosts {
		if host.IsSelf && (host.AllowPeerView || host.AllowPeerControl) {
			t.Fatalf("allowPeerView=false not immediately reflected on self host: %+v", host)
		}
	}

	// 8. Remove host -> immediate reflection.
	recRemove := doReq(http.MethodPost, "/api/cluster/hosts/remove", `{"hostId":"peer-b"}`, nil, "")
	if recRemove.Code != http.StatusOK {
		t.Fatalf("remove = %d: %s", recRemove.Code, recRemove.Body.String())
	}
	stRemoved := getStatus(nil, "")
	for _, host := range stRemoved.Hosts {
		if host.HostID == "peer-b" {
			t.Fatalf("removed host peer-b still present in /api/cluster/status")
		}
	}
}

func TestClusterStatusSWRNonBlockingAndConcurrentRace(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(
		t,
		`{
		"http":{"apiToken":"tok"},
		"sync":{"priority":10,"peers":[{"id":"peer-1","label":"Peer 1","url":"http://127.0.0.1:19983","priority":20}]},
		"bots":[{"id":"ops","name":"Ops"}]
	}`,
	)
	mux, selfHostID := srv.srv.Handler, h.HostID()
	srv.fleetRuntime().StatusCache().SetFreshTTL(15 * time.Millisecond)

	// Warm initial snapshot.
	warmReq := httptest.NewRequest(http.MethodGet, "/api/cluster/status", nil)
	warmReq.Host = "127.0.0.1:3789"
	warmReq.Header.Set("Authorization", "Bearer tok")
	warmRec := httptest.NewRecorder()
	mux.ServeHTTP(warmRec, warmReq)
	if warmRec.Code != http.StatusOK {
		t.Fatalf("warm GET /api/cluster/status = %d", warmRec.Code)
	}

	const workers = 24
	const iters = 30
	var wg sync.WaitGroup
	var errCount atomic.Int64

	// Concurrent readers across varied client headers.
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				req := httptest.NewRequest(http.MethodGet, "/api/cluster/status", nil)
				req.Host = "127.0.0.1:3789"
				req.Header.Set("Authorization", "Bearer tok")
				switch id % 3 {
				case 0:
					req.Header.Set("X-Pebble-Client", "apple")
					req.Header.Set(headerClientPlatform, testDesktopPlatformForGOOS())
				case 1:
					req.Header.Set("X-Pebble-Client", "ios")
					req.Header.Set(headerClientPlatform, "ios")
				default:
					req.RemoteAddr = "198.51.100.50:55555"
					req.Header.Set("X-Pebble-Client", "apple")
					req.Header.Set(headerClientHostID, "peer-1")
				}
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(selfHostID)) {
					errCount.Add(1)
				}
			}
		}(w)
	}

	// Concurrent mutators exercising fleet runtime transitions & invalidation while readers run.
	wg.Add(1)
	go func() {
		defer wg.Done()
		rt := srv.fleetRuntime()
		for i := 0; i < 10; i++ {
			if i%2 == 0 {
				rt.Yield(10*time.Second, time.Now())
			} else {
				rt.RecordMerge(fmt.Sprintf("merge-%d", i))
			}
			rt.InvalidateStatus()
			time.Sleep(5 * time.Millisecond) // archcheck:allow — pace concurrent mutation writer
		}
	}()

	wg.Wait()
	if n := errCount.Load(); n > 0 {
		t.Fatalf("concurrent cluster status had %d failures", n)
	}
}

func TestClusterStatusSlowBackendSingleflightAndSWR(t *testing.T) {
	t.Parallel()
	var cache cluster.StatusCache
	cache.SetFreshTTL(15 * time.Millisecond)

	const slowDelay = 120 * time.Millisecond
	var fullCalls atomic.Int32
	var storeCalls atomic.Int32

	fullFn := func(prev any) any {
		n := fullCalls.Add(1)
		time.Sleep(slowDelay) // archcheck:allow — simulate slow backend for singleflight/SWR
		return fmt.Sprintf("full-%d", n)
	}
	storeFn := func(prev any) any {
		n := storeCalls.Add(1)
		return fmt.Sprintf("store-%d", n)
	}

	// 1. Cold start with 20 concurrent callers: singleflight executes fullFn exactly ONCE.
	var coldWG sync.WaitGroup
	coldStart := time.Now()
	for i := 0; i < 20; i++ {
		coldWG.Add(1)
		go func() {
			defer coldWG.Done()
			v, _, _, _ := cache.GetOrRefreshSlow(context.Background(), context.Background(), 0, 42, fullFn, storeFn)
			if v == nil {
				t.Errorf("cold start returned nil")
			}
		}()
	}
	coldWG.Wait()
	if got := fullCalls.Load(); got != 1 {
		t.Fatalf("cold-start singleflight failed: expected 1 fullFn call, got %d", got)
	}
	_ = coldStart

	// 2. Wait for FreshTTL to expire so next wave triggers SWR background refresh.
	time.Sleep(25 * time.Millisecond) // archcheck:allow — wait past 15ms FreshTTL to trigger SWR

	// 50 concurrent readers MUST return immediately (< 30ms total, vs 120ms slowDelay) while at most 1 background refresh runs.
	var swrWG sync.WaitGroup
	swrStart := time.Now()
	for i := 0; i < 50; i++ {
		swrWG.Add(1)
		go func() {
			defer swrWG.Done()
			v, _, _, _ := cache.GetOrRefreshSlow(context.Background(), context.Background(), 0, 42, fullFn, storeFn)
			if v == nil {
				t.Errorf("swr read returned nil")
			}
		}()
	}
	swrWG.Wait()
	swrElapsed := time.Since(swrStart)
	if swrElapsed >= slowDelay/2 {
		t.Fatalf("SWR readers blocked on slow backend: elapsed=%v (slowDelay=%v)", swrElapsed, slowDelay)
	}

	// 3. While background fullFn #2 is still in flight, invalidate store -> storeFn runs immediately and
	//    the stale in-flight fullFn #2 MUST NOT overwrite the newer storeGen result.
	cache.InvalidateStore()
	newGen := cache.StoreVersion()
	vAfterInv, _, gotGen, _ := cache.GetOrRefreshSlow(context.Background(), context.Background(), newGen, 42, fullFn, storeFn)
	if gotGen != newGen || vAfterInv != "store-1" {
		t.Fatalf("expected immediate store-1 at gen %d, got val=%v gen=%d", newGen, vAfterInv, gotGen)
	}

	// Wait for the older in-flight fullFn #2 to finish and verify it did not clobber store-1.
	time.Sleep(slowDelay + 40*time.Millisecond) // archcheck:allow — wait for in-flight slow refresh to settle
	vLater, _, gotGenLater, _ := cache.GetOrRefreshSlow(context.Background(), context.Background(), newGen, 42, fullFn, storeFn)
	if gotGenLater != newGen || vLater != "store-1" {
		t.Fatalf("stale background refresh clobbered invalidated state: got val=%v gen=%d (want store-1, gen %d)", vLater, gotGenLater, newGen)
	}
}

func newClusterStatusBenchServer(b *testing.B) *HTTPServer {
	b.Helper()
	tmp := b.TempDir()
	if _, _, err := config.EnsureStarterConfig(tmp, "opencode"); err != nil {
		b.Fatalf("EnsureStarterConfig: %v", err)
	}
	cfg, _, err := config.Load(tmp, "")
	if err != nil {
		b.Fatalf("config.Load: %v", err)
	}
	cfg.HTTP = config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok"}
	cfg.Sync = &config.SyncConfig{
		Priority: 10,
		Peers: []config.SyncPeerConfig{
			{ID: "peer-mac-mini", Label: "Mac Mini", URL: "http://127.0.0.1:19991", Priority: 20},
			{ID: "peer-predator", Label: "Predator", URL: "http://127.0.0.1:19992", Priority: 30},
		},
	}
	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		b.Fatalf("state.NewStore: %v", err)
	}
	b.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "opencode"})
	h := hub.New(cfg, store, nil, reg)
	return NewHTTPServer(h, cfg.HTTP)
}

func BenchmarkClusterStatus(b *testing.B) {
	srv := newClusterStatusBenchServer(b)
	mux := srv.srv.Handler
	newReq := func(clientHost string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/api/cluster/status", nil)
		r.Host = "127.0.0.1:3789"
		r.Header.Set("Authorization", "Bearer tok")
		r.Header.Set("X-Pebble-Client", "apple")
		r.Header.Set(headerClientPlatform, testDesktopPlatformForGOOS())
		if clientHost != "" {
			r.RemoteAddr = "198.51.100.10:50000"
			r.Header.Set(headerClientHostID, clientHost)
		}
		return r
	}

	// Warm once so lazy init (syncer, updater, fleetRuntime) is excluded from both measurements.
	warmRec := httptest.NewRecorder()
	mux.ServeHTTP(warmRec, newReq(""))
	if warmRec.Code != http.StatusOK {
		b.Fatalf("warm /api/cluster/status = %d", warmRec.Code)
	}

	b.Run("UncachedDirectBaseline", func(b *testing.B) {
		rt := srv.fleetRuntime()
		req := newReq("")
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			fast := srv.collectClusterStatusFastState(rt)
			slow := srv.collectClusterSlowSnapshot(context.Background(), fast.selfHostID, fast.activeHostID, nil)
			base := srv.assembleClusterStatusResponse(&fast, slow)
			raw := srv.encodeClusterStatusForClient(base, req)
			rec := httptest.NewRecorder()
			writePreencodedJSON(rec, http.StatusOK, raw)
			if rec.Code != http.StatusOK {
				b.Fatalf("status = %d", rec.Code)
			}
		}
	})

	b.Run("CachedSteadyState", func(b *testing.B) {
		req := newReq("")
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("status = %d", rec.Code)
			}
		}
	})

	b.Run("CachedParallel", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			req := newReq("")
			for pb.Next() {
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					b.Fatalf("status = %d", rec.Code)
				}
			}
		})
	})

	b.Run("CachedMultiClient", func(b *testing.B) {
		reqs := []*http.Request{newReq(""), newReq("peer-mac-mini"), newReq("peer-predator")}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, reqs[i%len(reqs)])
			if rec.Code != http.StatusOK {
				b.Fatalf("status = %d", rec.Code)
			}
		}
	})
}

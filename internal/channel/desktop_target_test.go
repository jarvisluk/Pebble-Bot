package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/desktop"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDesktopTargetHTTP(t *testing.T) {
	t.Parallel()
	s, h := newTestServer(
		t,
		`{
		"http": {"host": "127.0.0.1", "port": 0},
		"desktopHarness": "opencode",
		"desktopModel": "anthropic/claude-haiku-4-5",
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`,
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _ = h.Nodes().Poll(ctx, node.PollRequest{ID: "macbook", Name: "MacBook Pro", OS: "darwin", Arch: "arm64", Permissions: []string{node.PermDesktop}}, 2*time.Second)
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		var connected bool
		for _, n := range h.Nodes().List() {
			if n.ID == "macbook" && n.Connected {
				connected = true
				break
			}
		}
		if connected {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	rec, req := httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
	s.handleDesktopTargets(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "GET /api/desktop/targets status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var targetsResp struct {
		ActiveTarget hub.ActiveDesktopTarget `json:"activeTarget"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &targetsResp))
	wantSelfTarget := "host:" + s.selfHostID()
	tbFailIf(t, targetsResp.ActiveTarget.Target != wantSelfTarget || targetsResp.ActiveTarget.Temporary, "expected initial self target %s, got %+v", wantSelfTarget, targetsResp.ActiveTarget)
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodPut, "/api/desktop/target", strings.NewReader(`{"target":"macbook","ttlMinutes":15}`))
	s.handleDesktopTargetSet(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "PUT /api/desktop/target status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var setResp struct {
		ActiveTarget hub.ActiveDesktopTarget `json:"activeTarget"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &setResp))
	tbFailIf(t, setResp.ActiveTarget.Target != "macbook" || !setResp.ActiveTarget.Temporary, "expected temporary macbook target, got %+v", setResp.ActiveTarget)
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodPut, "/api/desktop/target", strings.NewReader(`{"target":"local"}`))
	s.handleDesktopTargetSet(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "PUT /api/desktop/target local status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &setResp))
	tbFailIf(t, setResp.ActiveTarget.Target != wantSelfTarget || setResp.ActiveTarget.Temporary, "expected canonical self target %s, got %+v", wantSelfTarget, setResp.ActiveTarget)
}
func TestBotBindingHTTPAndNodeExecForwarding(t *testing.T) {
	t.Parallel()
	s, h := newTestServer(
		t,
		`{
		"http": {"host": "127.0.0.1", "port": 0},
		"desktopHarness": "opencode",
		"desktopModel": "anthropic/claude-haiku-4-5",
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`,
	)
	rec, req := httptest.NewRecorder(), httptest.NewRequest(http.MethodPatch, "/api/bots/a", strings.NewReader(`{"desktopTarget":"linux-box","browserMode":"isolated"}`))
	req.SetPathValue("id", "a")
	s.handleUpdateBot(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "PATCH /api/bots/a status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var botResp struct {
		DesktopTarget string `json:"desktopTarget"`
		BrowserMode   string `json:"browserMode"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &botResp))
	tbFailIf(t, botResp.DesktopTarget != "linux-box" || botResp.BrowserMode != "isolated", "unexpected updated bot fields: %+v", botResp)
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/desktop/task", strings.NewReader(`{"botId":"a","goal":"check"}`))
	s.handleDesktopTask(rec, req)
	tbLazyF(t, rec.Code != http.StatusServiceUnavailable, "expected 503 for offline bound node, got status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gotCmdCh := make(chan node.Command, 1)
	go func() {
		if cmd, err := h.Nodes().Poll(ctx, node.PollRequest{ID: "linux-box", Name: "Linux Box", OS: "linux", Arch: "amd64", Permissions: []string{node.PermExec, node.PermDesktop}, ProtocolVersion: protocol.CurrentProtocol, Capabilities: []string{protocol.CapNodeExecEnv, protocol.CapNodeBrowserProfile, protocol.CapNodeVirtualSlots}}, 2*time.Second); err == nil && cmd != nil {
			gotCmdCh <- *cmd
			_ = h.Nodes().Deliver(node.Result{CallID: cmd.CallID, NodeID: "linux-box", OK: true, Output: "done"})
		}
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		var connected bool
		for _, n := range h.Nodes().List() {
			if n.ID == "linux-box" && n.Connected {
				connected = true
				break
			}
		}
		if connected {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
	s.handleDesktopTargets(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"virtualSupported":true`), "expected virtualSupported=true for linux node, body=%s", func() []any { return []any{rec.Body.String()} })
	rec, req = httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/nodes/_default/call", strings.NewReader(`{"botId":"a","action":"exec","args":{"command":"agent-browser get url"}}`))
	req.SetPathValue("id", "_default")
	s.handleNodeCall(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "handleNodeCall status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	select {
	case cmd := <-gotCmdCh:
		var args struct {
			Env                 map[string]string `json:"env"`
			BrowserProfileBotID string            `json:"browserProfileBotId"`
		}
		tbMust(t, json.Unmarshal(cmd.Args, &args))
		tbFailIf(t, args.Env["AGENT_BROWSER_SESSION"] != "bot-a" || args.BrowserProfileBotID != "a", "unexpected forwarded exec args: %+v", args)
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for node exec command")
	}
}

func TestDesktopTargetsLocalStatusCacheAndSingleflight(t *testing.T) {
	t.Parallel()
	s, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0},
		"bots": [{"id": "a", "name": "A"}]
	}`)

	var (
		clockMu sync.Mutex
		now     = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
		probes  atomic.Int64
		fail    atomic.Bool
		started = make(chan struct{}, 1)
		release = make(chan struct{})
	)

	s.localDeskStatus.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	s.localDeskStatus.probeFn = func(ctx context.Context) (*desktop.HostStatus, error) {
		n := probes.Add(1)
		if n == 1 {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		}
		if fail.Load() {
			return nil, errors.New("probe timeout")
		}
		backend := "cg"
		if n >= 2 {
			backend = "sck"
		}
		return &desktop.HostStatus{
			Supported:  true,
			Backend:    backend,
			PowerState: "awake",
		}, nil
	}

	const workers = 12
	var wg sync.WaitGroup
	codes := make([]int, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
			s.handleDesktopTargets(rec, req)
			codes[idx] = rec.Code
		}(i)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first status probe")
	}
	// Hold probe briefly so concurrent callers coalesce via singleflight.
	time.Sleep(30 * time.Millisecond) // archcheck:allow — hold probe briefly so concurrent callers coalesce via singleflight
	close(release)
	wg.Wait()

	for i, code := range codes {
		if code != http.StatusOK {
			t.Fatalf("worker %d got status %d", i, code)
		}
	}
	if got := probes.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced status probe, got %d", got)
	}

	readLocalBackend := func(query string) string {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/desktop/targets"+query, nil)
		s.handleDesktopTargets(rec, req)
		tbLazyF(t, rec.Code != http.StatusOK, "status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
		var resp struct {
			Targets []struct {
				Local   bool   `json:"local"`
				Backend string `json:"backend"`
			} `json:"targets"`
		}
		tbMust(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		for _, tgt := range resp.Targets {
			if tgt.Local {
				return tgt.Backend
			}
		}
		t.Fatalf("missing local target in %s", rec.Body.String())
		return ""
	}

	// Within TTL: reuse cached value without re-probing.
	if b := readLocalBackend(""); b != "cg" {
		t.Fatalf("expected cached backend cg, got %q", b)
	}
	if got := probes.Load(); got != 1 {
		t.Fatalf("expected cache hit (1 probe), got %d", got)
	}

	// After TTL expires: re-probe and observe updated backend.
	clockMu.Lock()
	now = now.Add(localDeskStatusCacheTTL + time.Millisecond)
	clockMu.Unlock()
	if b := readLocalBackend(""); b != "sck" {
		t.Fatalf("expected refreshed backend sck, got %q", b)
	}
	if got := probes.Load(); got != 2 {
		t.Fatalf("expected 2 probes after TTL expiry, got %d", got)
	}

	// On probe error: retain previous snapshot and cache for shorter error TTL.
	fail.Store(true)
	clockMu.Lock()
	now = now.Add(localDeskStatusCacheTTL + time.Millisecond)
	clockMu.Unlock()
	if b := readLocalBackend(""); b != "sck" {
		t.Fatalf("expected previous backend sck on error, got %q", b)
	}
	if got := probes.Load(); got != 3 {
		t.Fatalf("expected 3 probes on error refresh, got %d", got)
	}
	if b := readLocalBackend(""); b != "sck" {
		t.Fatalf("expected cached backend sck within error TTL, got %q", b)
	}
	if got := probes.Load(); got != 3 {
		t.Fatalf("expected error TTL cache hit (3 probes), got %d", got)
	}

	// After error TTL expires and probe recovers: refresh succeeds.
	fail.Store(false)
	clockMu.Lock()
	now = now.Add(localDeskStatusErrorTTL + time.Millisecond)
	clockMu.Unlock()
	if b := readLocalBackend("?botId=a"); b != "sck" {
		t.Fatalf("expected backend sck after recovery, got %q", b)
	}
	if got := probes.Load(); got != 4 {
		t.Fatalf("expected 4 probes after error TTL expiry, got %d", got)
	}
}

func TestDesktopEnginePoolRemainsLazyAcrossReadOnlyStartupEndpoints(t *testing.T) {
	t.Parallel()
	s, h := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "lazy-tok"},
		"desktop": {"allowPeerView": true},
		"bots": [{"id": "a", "name": "A"}]
	}`)
	if h.PeekLocalDesktopPool() != nil {
		t.Fatal("hub.New must not eagerly initialize local desktop EnginePool")
	}
	mux := s.srv.Handler
	for _, path := range []string{
		"/api/meta",
		"/api/bots",
		"/api/desktop/targets",
		"/api/desktop/state?target=local",
		"/api/desktop/permissions?target=local",
		"/api/peer/desktop/state",
		"/api/peer/desktop/permissions",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer lazy-tok")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", path, rec.Code, rec.Body.String())
		}
		if h.PeekLocalDesktopPool() != nil {
			t.Fatalf("GET %s eagerly initialized local desktop EnginePool", path)
		}
	}
	if s.localDeskPool() == nil || h.PeekLocalDesktopPool() == nil {
		t.Fatal("expected explicit localDeskPool() call to lazily initialize EnginePool")
	}
}

func TestHandleDesktopTargetsListsOnlyPhysicalMachinesAndActiveMachineVirtualScreens(t *testing.T) {
	t.Parallel()
	s, h := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok"},
		"sync": {
			"hostId": "mac-mini",
			"peers": [{"id": "predator-a0c1", "label": "predator", "url": "http://127.0.0.1:1"}]
		},
		"bots": [
			{"id": "beacon", "name": "Beacon", "desktopTarget": "host:predator-a0c1:virtual:beacon"},
			{"id": "idle-bot", "name": "Idle", "desktopTarget": "host:predator-a0c1:virtual:unstarted"}
		]
	}`)
	// Initially predator has no active virtual screens (static bot bindings must not appear).
	s.fleetObsMu.Lock()
	if s.fleetPeerObs == nil {
		s.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	s.fleetPeerObs["predator-a0c1"] = cluster.PeerObservation{
		HostID: "predator-a0c1",
		Online: true,
	}
	s.fleetObsMu.Unlock()

	type targetEntry struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		HostID  string `json:"hostId"`
		Slot    string `json:"slot"`
		Local   bool   `json:"local"`
		Virtual bool   `json:"virtual"`
	}
	type virtualEntry struct {
		ID         string `json:"id"`
		Slot       string `json:"slot"`
		PowerState string `json:"powerState"`
		Virtual    bool   `json:"virtual"`
	}
	type machineEntry struct {
		MachineID      string         `json:"machineId"`
		HostID         string         `json:"hostId"`
		NodeID         string         `json:"nodeId"`
		Name           string         `json:"name"`
		VirtualScreens []virtualEntry `json:"virtualScreens"`
	}
	fetchTargets := func() (targets []targetEntry, machines []machineEntry) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
		s.handleDesktopTargets(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Targets  []targetEntry  `json:"targets"`
			Machines []machineEntry `json:"machines"`
		}
		tbMust(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		return resp.Targets, resp.Machines
	}

	targets, machines := fetchTargets()
	for _, tgt := range targets {
		if (tgt.Virtual && !tgt.Local) || tgt.Slot != "" || strings.Contains(tgt.ID, ":virtual:") || strings.HasPrefix(tgt.ID, "virtual:") {
			t.Fatalf("top-level targets must contain only physical machines, found virtual target: %+v", tgt)
		}
	}
	for _, m := range machines {
		if m.HostID == "predator-a0c1" && len(m.VirtualScreens) != 0 {
			t.Fatalf("expected 0 virtualScreens for unstarted static bindings, got %+v", m.VirtualScreens)
		}
	}

	// Report running, frozen, and stopped virtual screens on predator + a connected linux node.
	s.fleetObsMu.Lock()
	obs := s.fleetPeerObs["predator-a0c1"]
	obs.VirtualScreens = []cluster.PeerVirtualScreen{
		{Slot: "beacon", PowerState: string(desktop.PowerRunning)},
		{Slot: "atlas", PowerState: string(desktop.PowerFrozen)},
		{Slot: "released", PowerState: string(desktop.PowerStopped)},
	}
	s.fleetPeerObs["predator-a0c1"] = obs
	s.fleetObsMu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _ = h.Nodes().Poll(ctx, node.PollRequest{
			ID:              "linux-box",
			Name:            "Linux Box",
			OS:              "linux",
			Arch:            "amd64",
			Permissions:     []string{node.PermDesktop},
			ProtocolVersion: protocol.CurrentProtocol,
			Capabilities:    []string{protocol.CapNodeVirtualSlots},
			VirtualScreens: []node.NodeVirtualScreen{
				{Slot: "worker", PowerState: string(desktop.PowerRunning)},
				{Slot: "gone", PowerState: string(desktop.PowerStopped)},
			},
		}, 2*time.Second)
	}()
	deadline := time.Now().Add(2 * time.Second)
	pollTick := time.NewTicker(10 * time.Millisecond)
	defer pollTick.Stop()
	for time.Now().Before(deadline) {
		if n, ok := h.Nodes().Get("linux-box"); ok && n.Connected {
			break
		}
		<-pollTick.C
	}

	targets, machines = fetchTargets()
	for _, tgt := range targets {
		if (tgt.Virtual && !tgt.Local) || tgt.Slot != "" || strings.Contains(tgt.ID, ":virtual:") || strings.HasPrefix(tgt.ID, "virtual:") {
			t.Fatalf("top-level targets must never include virtual screens even when active, got %+v", tgt)
		}
	}
	var predatorVS, nodeVS []virtualEntry
	for _, m := range machines {
		if m.HostID == "predator-a0c1" {
			predatorVS = m.VirtualScreens
		}
		if m.NodeID == "linux-box" {
			nodeVS = m.VirtualScreens
		}
	}
	if len(predatorVS) != 2 || predatorVS[0].Slot != "beacon" || predatorVS[0].PowerState != "running" || predatorVS[1].Slot != "atlas" || predatorVS[1].PowerState != "frozen" {
		t.Fatalf("unexpected predator active virtualScreens: %+v", predatorVS)
	}
	if len(nodeVS) != 1 || nodeVS[0].Slot != "worker" || nodeVS[0].PowerState != "running" {
		t.Fatalf("unexpected node active virtualScreens: %+v", nodeVS)
	}
}

func TestHandleDesktopStatePeerVirtualScreensLifecycleSync(t *testing.T) {
	t.Parallel()
	var (
		mu    sync.Mutex
		slots = []cluster.PeerVirtualScreen{
			{Slot: "beacon", PowerState: string(desktop.PowerRunning)},
		}
	)
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/peer/desktop/state" {
			http.NotFound(w, r)
			return
		}
		slot := r.URL.Query().Get("slot")
		mu.Lock()
		curSlots := append([]cluster.PeerVirtualScreen(nil), slots...)
		mu.Unlock()
		st := desktop.HostStatus{Platform: "linux", Supported: true, PowerState: "awake"}
		if slot != "" {
			st.Virtual = true
			st.PowerState = string(desktop.PowerStopped)
			for _, vs := range curSlots {
				if vs.Slot == slot {
					st.PowerState = vs.PowerState
					break
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":           st,
			"allowPeerView":    true,
			"allowPeerControl": true,
			"virtualScreens":   curSlots,
		})
	}))
	defer peerSrv.Close()

	s, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok"},
		"bots": [{"id": "a", "name": "A"}],
		"sync": {
			"hostId": "mac-mini",
			"peers": [{"id": "predator-a0c1", "label": "predator", "url": "`+peerSrv.URL+`"}]
		}
	}`)
	s.fleetObsMu.Lock()
	if s.fleetPeerObs == nil {
		s.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	s.fleetPeerObs["predator-a0c1"] = cluster.PeerObservation{HostID: "predator-a0c1", Online: true}
	s.fleetObsMu.Unlock()

	callState := func(target string) (powerState string, vsCount int, firstState string) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/desktop/state?target="+target, nil)
		s.handleDesktopState(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/desktop/state?target=%s status=%d body=%s", target, rec.Code, rec.Body.String())
		}
		var resp struct {
			Status         desktop.HostStatus `json:"status"`
			VirtualScreens []struct {
				ID         string `json:"id"`
				Slot       string `json:"slot"`
				PowerState string `json:"powerState"`
			} `json:"virtualScreens"`
		}
		tbMust(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		if len(resp.VirtualScreens) > 0 {
			firstState = resp.VirtualScreens[0].PowerState
		}
		return resp.Status.PowerState, len(resp.VirtualScreens), firstState
	}

	// 1. Running
	ps, n, first := callState("host:predator-a0c1:virtual:beacon")
	if ps != "running" || n != 1 || first != "running" {
		t.Fatalf("expected running virtual screen, got ps=%q n=%d first=%q", ps, n, first)
	}
	// 2. Frozen
	mu.Lock()
	slots = []cluster.PeerVirtualScreen{{Slot: "beacon", PowerState: string(desktop.PowerFrozen)}}
	mu.Unlock()
	ps, n, first = callState("host:predator-a0c1:virtual:beacon")
	if ps != "frozen" || n != 1 || first != "frozen" {
		t.Fatalf("expected frozen virtual screen, got ps=%q n=%d first=%q", ps, n, first)
	}
	// 3. Released -> disappears from virtualScreens and status becomes stopped
	mu.Lock()
	slots = nil
	mu.Unlock()
	ps, n, _ = callState("host:predator-a0c1:virtual:beacon")
	if ps != "stopped" || n != 0 {
		t.Fatalf("expected stopped & empty virtualScreens after release, got ps=%q n=%d", ps, n)
	}
	// Verify fleetPeerObs was updated so /api/desktop/targets also reflects release immediately.
	s.fleetObsMu.Lock()
	obsSlots := append([]cluster.PeerVirtualScreen(nil), s.fleetPeerObs["predator-a0c1"].VirtualScreens...)
	s.fleetObsMu.Unlock()
	if len(obsSlots) != 0 {
		t.Fatalf("expected fleetPeerObs.VirtualScreens cleared after release, got %+v", obsSlots)
	}
}

func TestHandleDesktopStateRejectsInvalidLocalVirtualSlot(t *testing.T) {
	t.Parallel()
	s, h := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok"},
		"bots": [{"id": "a", "name": "A"}]
	}`)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/desktop/state?target=virtual:../bad%20slot", nil)
	s.handleDesktopState(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid virtual slot, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "invalid virtual screen slot") {
		t.Fatalf("expected invalid virtual screen slot error, got %s", rec.Body.String())
	}
	if h.PeekLocalDesktopPool() != nil {
		t.Fatal("invalid slot probe must not eagerly initialize local desktop EnginePool")
	}

	recValid := httptest.NewRecorder()
	reqValid := httptest.NewRequest(http.MethodGet, "/api/desktop/state?target=virtual:idle_slot-1", nil)
	s.handleDesktopState(recValid, reqValid)
	if recValid.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid unstarted virtual slot, got %d: %s", recValid.Code, recValid.Body.String())
	}
	if h.PeekLocalDesktopPool() != nil {
		t.Fatal("valid unstarted slot probe must not eagerly initialize local desktop EnginePool")
	}
}

package channel

import (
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

func TestHandleDesktopTargetsIncludesPeerHostBoundVirtualScreens(t *testing.T) {
	t.Parallel()
	s, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok"},
		"sync": {
			"hostId": "mac-mini",
			"peers": [{"id": "predator-a0c1", "label": "predator", "url": "http://127.0.0.1:1"}]
		},
		"bots": [{"id": "beacon", "name": "Beacon", "desktopTarget": "host:predator-a0c1:virtual:beacon"}]
	}`)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
	s.handleDesktopTargets(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Targets []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			HostID  string `json:"hostId"`
			Slot    string `json:"slot"`
			Virtual bool   `json:"virtual"`
		} `json:"targets"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	var found bool
	for _, tgt := range resp.Targets {
		if tgt.ID == "host:predator-a0c1:virtual:beacon" && tgt.Virtual && tgt.HostID == "predator-a0c1" && tgt.Slot == "beacon" {
			found = true
			if tgt.Name != "predator · Virtual Screen beacon" {
				t.Fatalf("unexpected peer virtual target name: %q", tgt.Name)
			}
		}
	}
	if !found {
		t.Fatalf("expected peer host virtual target in /api/desktop/targets, got %+v", resp.Targets)
	}
}

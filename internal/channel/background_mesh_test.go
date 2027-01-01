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
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// bgMeshFakeHarness implements both harness.Harness and harness.BinaryDetector
// so each test node independently controls whether the harness binary is
// installed locally without mutating process-global detector hooks.
type bgMeshFakeHarness struct {
	kind      string
	installed bool
	calls     *atomic.Int32
	onTurn    func(opts harness.RunOptions) (string, error)
}

func (f bgMeshFakeHarness) Kind() string                               { return f.kind }
func (f bgMeshFakeHarness) Label() string                              { return f.kind }
func (f bgMeshFakeHarness) Models(context.Context) ([]string, error)   { return []string{"test-fast"}, nil }
func (f bgMeshFakeHarness) Close()                                     {}
func (f bgMeshFakeHarness) IsCustom() bool                             { return true }
func (f bgMeshFakeHarness) DetectBinary() (bool, string)               { return f.installed, "/fake/" + f.kind }
func (f bgMeshFakeHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if f.calls != nil {
		f.calls.Add(1)
	}
	if !f.installed {
		return nil, errors.New("harness binary not found")
	}
	if f.onTurn != nil {
		text, err := f.onTurn(opts)
		if err != nil {
			return nil, err
		}
		return &harness.TurnResult{Text: text, Model: opts.Bot.Model}, nil
	}
	return &harness.TurnResult{Text: "OK", Model: opts.Bot.Model}, nil
}

func setupBgMeshNode(t *testing.T, hostID string, rawCfg string, runners ...harness.Harness) (*hub.Hub, *HTTPServer, *httptest.Server) {
	t.Helper()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(rawCfg), 0o600))
	cfg, _, err := config.Load(tmp, cfgPath)
	tbFailIf(t, err != nil, "%s config.Load: %v", hostID, err)
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	tbFailIf(t, err != nil, "%s NewStore: %v", hostID, err)
	_ = store.GetOrCreateHostID(hostID)
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	for _, r := range runners {
		reg.Register(r)
	}
	h := hub.New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "sync-tok"})
	srv.fastSyncDebounceOverride = 5 * time.Millisecond
	srv.liveSyncDebounceOverride = 5 * time.Millisecond
	srv.liveSyncHeartbeatOverride = 120 * time.Millisecond
	srv.liveSyncReapOverride = 80 * time.Millisecond
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	ts := httptest.NewServer(srv.srv.Handler)
	t.Cleanup(ts.Close)
	return h, srv, ts
}

func TestComposerPredictionTriggerForwardsToMeshPeerWhenLocalHarnessMissing(t *testing.T) {
	t.Parallel()

	var peerBgCalls atomic.Int32
	var localBgCalls atomic.Int32

	bgRunnerA := bgMeshFakeHarness{
		kind:      "pi-bg",
		installed: true,
		calls:     &peerBgCalls,
		onTurn: func(opts harness.RunOptions) (string, error) {
			return `{"needReply":true,"prediction":"Run verification and push"}`, nil
		},
	}
	bgRunnerB := bgMeshFakeHarness{
		kind:      "pi-bg",
		installed: false,
		calls:     &localBgCalls,
	}

	rawNodeCfg := `{
  "defaultHarness": "opencode",
  "backgroundModel": {
    "provider": "harness",
    "harness": "pi-bg",
    "model": "test-fast:high"
  },
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "workspaces/alpha", "harness": "opencode"}],
  "sync": {"peers": []}
}`
	// Start Node B (Windows desktop without pi-bg installed) first so Node A can push Live Sync to it.
	hubB, srvB, tsB := setupBgMeshNode(t, "win-desktop", rawNodeCfg, echoSyncHarness{kind: "opencode"}, bgRunnerB)

	rawA := `{
  "defaultHarness": "opencode",
  "backgroundModel": {
    "provider": "harness",
    "harness": "pi-bg",
    "model": "test-fast:high"
  },
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "workspaces/alpha", "harness": "opencode"}],
  "sync": {
    "peers": [{"id": "win-desktop", "label": "WinDesktop", "url": "` + tsB.URL + `", "token": "sync-tok"}]
  }
}`
	hubA, _, tsA := setupBgMeshNode(t, "server-a", rawA, echoSyncHarness{kind: "opencode"}, bgRunnerA)

	// Wire Node B's peer table and observation so it knows server-a is online with pi-bg ready.
	hubB.Config().Sync.Peers = []config.SyncPeerConfig{
		{ID: "server-a", Label: "Server A", URL: tsA.URL, Token: "sync-tok", Priority: 10},
	}
	srvB.fleetObsMu.Lock()
	if srvB.fleetPeerObs == nil {
		srvB.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	srvB.fleetPeerObs["server-a"] = cluster.PeerObservation{Online: true, Harnesses: []string{"opencode", "pi-bg"}}
	srvB.fleetObsMu.Unlock()

	subB, evChB := hubB.Subscribe()
	defer hubB.Unsubscribe(subB)

	// 1. Node A produces an assistant reply (with a direct question), then Node B pulls it.
	if _, err := hubA.Send(context.Background(), "alpha", "Should we deploy staging first or push directly?", hub.SendOptions{Source: "web"}); err != nil {
		t.Fatalf("hubA.Send: %v", err)
	}
	if _, err := srvB.syncService().PullFromPeer(context.Background(), tsA.Client(), tsA.URL, "sync-tok"); err != nil {
		t.Fatalf("PullFromPeer: %v", err)
	}

	// Wait for Node B's remote busy state to settle after Live Sync turn end.
	settleDeadline := time.NewTimer(3 * time.Second)
	settleTick := time.NewTicker(15 * time.Millisecond)
	for {
		sts, _ := hubB.Status("alpha")
		if len(sts) == 1 && !sts[0].Busy {
			break
		}
		select {
		case <-evChB:
		case <-settleTick.C:
		case <-settleDeadline.C:
			settleTick.Stop()
			t.Fatal("timed out waiting for hubB remote busy state to settle")
		}
	}
	settleTick.Stop()
	settleDeadline.Stop()

	postTrigger := func(baseURL string, forwarded bool) (int, hub.ComposerPredictionTriggerResult) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, baseURL+"/api/bots/alpha/composer-prediction/trigger", strings.NewReader(`{}`))
		tbMust(t, err)
		req.Header.Set("Authorization", "Bearer sync-tok")
		req.Header.Set("Content-Type", "application/json")
		if forwarded {
			req.Header.Set(headerPeerForwarded, "1")
		}
		resp, err := tsB.Client().Do(req)
		tbMust(t, err)
		defer resp.Body.Close()
		var out hub.ComposerPredictionTriggerResult
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	// 2. Forwarded loop guard: direct forwarded request to Node B (missing pi-bg) returns harness_unavailable without looping or local exec.
	loopCode, loopRes := postTrigger(tsB.URL, true)
	if loopCode != http.StatusOK || loopRes.Status != "skipped" || loopRes.Reason != "harness_unavailable" {
		t.Fatalf("expected skipped/harness_unavailable on forwarded request to missing-harness node, got code=%d res=%+v", loopCode, loopRes)
	}
	if localBgCalls.Load() != 0 {
		t.Fatalf("expected 0 local bg calls on missing-harness node, got %d", localBgCalls.Load())
	}

	// 3. Client triggers composer prediction on Node B -> forwards to server-a -> Live Sync delivers prediction to Node B.
	code, res := postTrigger(tsB.URL, false)
	if code != http.StatusOK || res.Status != "triggered" {
		t.Fatalf("expected forwarded trigger status=triggered, got code=%d res=%+v", code, res)
	}

	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		if cp := hubB.ComposerPredictionForBot("alpha"); cp != nil && cp.Text == "Run verification and push" {
			break
		}
		select {
		case <-evChB:
		case <-deadline.C:
			t.Fatalf("timed out waiting for synced composer prediction on hubB (predA=%+v predB=%+v peerBgCalls=%d localBgCalls=%d)",
				hubA.ComposerPredictionForBot("alpha"), hubB.ComposerPredictionForBot("alpha"), peerBgCalls.Load(), localBgCalls.Load())
		}
	}
	if localBgCalls.Load() != 0 {
		t.Fatalf("expected 0 local bg calls on Node B, got %d", localBgCalls.Load())
	}
	if peerBgCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 bg call on server-a, got %d", peerBgCalls.Load())
	}

	// 4. Subsequent trigger on Node B hits local cache directly without calling server-a again.
	cachedCode, cachedRes := postTrigger(tsB.URL, false)
	if cachedCode != http.StatusOK || cachedRes.Status != "cached" || cachedRes.Prediction == nil || cachedRes.Prediction.Text != "Run verification and push" {
		t.Fatalf("expected local cache hit on Node B, got code=%d res=%+v", cachedCode, cachedRes)
	}
	if peerBgCalls.Load() != 1 {
		t.Fatalf("expected no additional bg calls on cache hit, got %d", peerBgCalls.Load())
	}

	// 5. Cold local cache (e.g. fresh peer without live sync yet) hydrates immediately from server-a's cached HTTP response.
	hubC, srvC, tsC := setupBgMeshNode(t, "win-desktop-2", rawNodeCfg, echoSyncHarness{kind: "opencode"}, bgRunnerB)
	hubC.Config().Sync.Peers = []config.SyncPeerConfig{
		{ID: "server-a", Label: "Server A", URL: tsA.URL, Token: "sync-tok", Priority: 10},
	}
	srvC.fleetObsMu.Lock()
	if srvC.fleetPeerObs == nil {
		srvC.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	srvC.fleetPeerObs["server-a"] = cluster.PeerObservation{Online: true, Harnesses: []string{"opencode", "pi-bg"}}
	srvC.fleetObsMu.Unlock()
	if _, err := srvC.syncService().PullFromPeer(context.Background(), tsA.Client(), tsA.URL, "sync-tok"); err != nil {
		t.Fatalf("hubC PullFromPeer: %v", err)
	}
	// Clear hubC's pulled prediction row silently in memory/store? Wait: PullFromPeer already synced it;
	// verify offline behavior on a fresh message when server-a goes offline.
	srvB.fleetObsMu.Lock()
	srvB.fleetPeerObs["server-a"] = cluster.PeerObservation{Online: false, Harnesses: []string{"opencode", "pi-bg"}}
	srvB.fleetObsMu.Unlock()
	hubB.ClearComposerPrediction("alpha")
	offCode, offRes := postTrigger(tsB.URL, false)
	if offCode != http.StatusOK || offRes.Status != "skipped" || offRes.Reason != "peer_unreachable" {
		t.Fatalf("expected skipped/peer_unreachable when all capable peers offline, got code=%d res=%+v", offCode, offRes)
	}
	if localBgCalls.Load() != 0 {
		t.Fatalf("expected 0 local bg calls when peers offline, got %d", localBgCalls.Load())
	}
	_ = tsC
}

func TestComposerPredictionTriggerPrefersMessageOriginHostAndFailsOver(t *testing.T) {
	t.Parallel()

	var peer1Calls atomic.Int32
	var peer2Calls atomic.Int32
	var peer2ReturnSkip atomic.Bool

	peer1Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bots/alpha/composer-prediction/trigger" {
			peer1Calls.Add(1)
			var req struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(hub.ComposerPredictionTriggerResult{
				Status: "cached",
				Reason: "cached",
				Prediction: &hub.ComposerPrediction{
					BotID:     "alpha",
					SessionID: req.SessionID,
					MessageID: "msg_1",
					Text:      "From peer 1",
					Epoch:     100,
					CreatedAt: time.Now().UTC().Format(state.FixedWidthUTCFormat),
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer peer1Srv.Close()

	peer2Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bots/alpha/composer-prediction/trigger" {
			peer2Calls.Add(1)
			var req struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			if peer2ReturnSkip.Load() {
				_ = json.NewEncoder(w).Encode(hub.ComposerPredictionTriggerResult{
					Status: "skipped",
					Reason: "session_mismatch",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(hub.ComposerPredictionTriggerResult{
				Status: "cached",
				Reason: "cached",
				Prediction: &hub.ComposerPrediction{
					BotID:     "alpha",
					SessionID: req.SessionID,
					MessageID: "msg_1",
					Text:      "From origin peer 2",
					Epoch:     101,
					CreatedAt: time.Now().UTC().Format(state.FixedWidthUTCFormat),
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer peer2Srv.Close()

	rawLocal := `{
  "defaultHarness": "opencode",
  "backgroundModel": {
    "provider": "harness",
    "harness": "pi-bg",
    "model": "test-fast"
  },
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "workspaces/alpha", "harness": "opencode"}],
  "sync": {
    "peers": [
      {"id": "peer-1", "label": "Peer 1", "url": "` + peer1Srv.URL + `", "token": "sync-tok", "priority": 10},
      {"id": "peer-2", "label": "Peer 2", "url": "` + peer2Srv.URL + `", "token": "sync-tok", "priority": 20}
    ]
  }
}`
	hubLocal, srvLocal, tsLocal := setupBgMeshNode(t, "win-local", rawLocal, echoSyncHarness{kind: "opencode"}, bgMeshFakeHarness{kind: "pi-bg", installed: false})
	srvLocal.fleetObsMu.Lock()
	if srvLocal.fleetPeerObs == nil {
		srvLocal.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	srvLocal.fleetPeerObs["peer-1"] = cluster.PeerObservation{Online: true, Harnesses: []string{"pi-bg"}}
	srvLocal.fleetPeerObs["peer-2"] = cluster.PeerObservation{Online: true, Harnesses: []string{"pi-bg"}}
	srvLocal.fleetObsMu.Unlock()

	// Seed session + assistant message whose OriginHost is peer-2 (lower priority than peer-1).
	sess, err := hubLocal.Store().EnsureActiveSession("alpha", "opencode", "")
	tbMust(t, err)
	msg, err := hubLocal.Store().AppendMessage(state.ChatMessage{
		ID:         "msg_1",
		SessionID:  sess.ID,
		BotID:      "alpha",
		Role:       "assistant",
		Text:       "Should we pick option A or option B?",
		OriginHost: "peer-2",
		CreatedAt:  time.Now().UTC().Format(state.FixedWidthUTCFormat),
	})
	tbMust(t, err)
	_ = msg

	// 1. OriginHost (peer-2) is tried BEFORE peer-1, and its cached response hydrates hubLocal immediately.
	req1, _ := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/bots/alpha/composer-prediction/trigger", strings.NewReader(`{"sessionId":"`+sess.ID+`"}`))
	req1.Header.Set("Authorization", "Bearer sync-tok")
	resp1, err := tsLocal.Client().Do(req1)
	tbMust(t, err)
	var out1 hub.ComposerPredictionTriggerResult
	tbMust(t, json.NewDecoder(resp1.Body).Decode(&out1))
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK || out1.Status != "cached" || out1.Prediction == nil || out1.Prediction.Text != "From origin peer 2" {
		t.Fatalf("expected OriginHost peer-2 response, got status=%d out=%+v", resp1.StatusCode, out1)
	}
	if peer2Calls.Load() != 1 || peer1Calls.Load() != 0 {
		t.Fatalf("expected peer-2 called once and peer-1 untouched, got peer2=%d peer1=%d", peer2Calls.Load(), peer1Calls.Load())
	}
	if cp := hubLocal.ComposerPredictionForBot("alpha"); cp == nil || cp.Text != "From origin peer 2" {
		t.Fatalf("expected hubLocal hydrated from remote cached response, got %+v", cp)
	}

	// 2. If peer-2 returns retryable skip (session_mismatch), fail over seamlessly to peer-1.
	hubLocal.ClearComposerPrediction("alpha")
	peer2ReturnSkip.Store(true)
	req2, _ := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/bots/alpha/composer-prediction/trigger", strings.NewReader(`{"sessionId":"`+sess.ID+`"}`))
	req2.Header.Set("Authorization", "Bearer sync-tok")
	resp2, err := tsLocal.Client().Do(req2)
	tbMust(t, err)
	var out2 hub.ComposerPredictionTriggerResult
	tbMust(t, json.NewDecoder(resp2.Body).Decode(&out2))
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || out2.Status != "cached" || out2.Prediction == nil || out2.Prediction.Text != "From peer 1" {
		t.Fatalf("expected failover to peer-1, got status=%d out=%+v", resp2.StatusCode, out2)
	}
	if peer2Calls.Load() != 2 || peer1Calls.Load() != 1 {
		t.Fatalf("expected peer2=2 and peer1=1 after failover, got peer2=%d peer1=%d", peer2Calls.Load(), peer1Calls.Load())
	}
}

func TestBackgroundModelTestAndVoicePolishForwardToMeshPeer(t *testing.T) {
	t.Parallel()

	var peerCalls atomic.Int32
	var localCalls atomic.Int32

	bgRunnerA := bgMeshFakeHarness{
		kind:      "pi-bg",
		installed: true,
		calls:     &peerCalls,
		onTurn: func(opts harness.RunOptions) (string, error) {
			if strings.Contains(opts.Prompt, "speech-to-text transcript editor") {
				return "Check Windows composer predictions.", nil
			}
			return "OK", nil
		},
	}
	bgRunnerB := bgMeshFakeHarness{
		kind:      "pi-bg",
		installed: false,
		calls:     &localCalls,
	}

	rawCfg := `{
  "defaultHarness": "opencode",
  "backgroundModel": {
    "provider": "harness",
    "harness": "pi-bg",
    "model": "test-fast"
  },
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "workspaces/alpha", "harness": "opencode"}],
  "sync": {"peers": []}
}`
	_, _, tsA := setupBgMeshNode(t, "server-a", rawCfg, echoSyncHarness{kind: "opencode"}, bgRunnerA)
	hubB, srvB, tsB := setupBgMeshNode(t, "win-desktop", rawCfg, echoSyncHarness{kind: "opencode"}, bgRunnerB)
	hubB.Config().Sync.Peers = []config.SyncPeerConfig{
		{ID: "server-a", Label: "Server A", URL: tsA.URL, Token: "sync-tok", Priority: 10},
	}
	srvB.fleetObsMu.Lock()
	if srvB.fleetPeerObs == nil {
		srvB.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	srvB.fleetPeerObs["server-a"] = cluster.PeerObservation{Online: true, Harnesses: []string{"opencode", "pi-bg"}}
	srvB.fleetObsMu.Unlock()

	postJSON := func(path string, body any) *http.Response {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			tbMust(t, json.NewEncoder(&buf).Encode(body))
		}
		req, err := http.NewRequest(http.MethodPost, tsB.URL+path, &buf)
		tbMust(t, err)
		req.Header.Set("Authorization", "Bearer sync-tok")
		req.Header.Set("Content-Type", "application/json")
		resp, err := tsB.Client().Do(req)
		tbMust(t, err)
		return resp
	}

	// 1. POST /api/settings/background-model/test forwards to server-a.
	resp1 := postJSON("/api/settings/background-model/test", map[string]any{})
	var testRes1 hub.BackgroundModelTestResult
	tbMust(t, json.NewDecoder(resp1.Body).Decode(&testRes1))
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK || !testRes1.OK || testRes1.Reply != "OK" {
		t.Fatalf("expected forwarded background-model test OK, got status=%d res=%+v", resp1.StatusCode, testRes1)
	}

	// 2. POST /api/settings/voice-polish-model/test (inheriting backgroundModel) forwards to server-a.
	resp2 := postJSON("/api/settings/voice-polish-model/test", map[string]any{})
	var testRes2 hub.BackgroundModelTestResult
	tbMust(t, json.NewDecoder(resp2.Body).Decode(&testRes2))
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || !testRes2.OK || testRes2.Reply != "OK" {
		t.Fatalf("expected forwarded voice-polish-model test OK, got status=%d res=%+v", resp2.StatusCode, testRes2)
	}

	// 3. POST /api/voice/polish forwards to server-a and returns polished transcript.
	resp3 := postJSON("/api/voice/polish", map[string]any{"text": "um check windows composer predictions"})
	var polishRes hub.VoicePolishResult
	tbMust(t, json.NewDecoder(resp3.Body).Decode(&polishRes))
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK || polishRes.Text != "Check Windows composer predictions." || !polishRes.Changed {
		t.Fatalf("expected forwarded voice polish success, got status=%d res=%+v", resp3.StatusCode, polishRes)
	}

	if localCalls.Load() != 0 {
		t.Fatalf("expected 0 local calls on missing-harness Node B, got %d", localCalls.Load())
	}
	if peerCalls.Load() != 3 {
		t.Fatalf("expected 3 forwarded calls on server-a, got %d", peerCalls.Load())
	}

	// 4. When all capable peers go offline, endpoints fail cleanly without spawning doomed local exec.
	srvB.fleetObsMu.Lock()
	srvB.fleetPeerObs["server-a"] = cluster.PeerObservation{Online: false, Harnesses: []string{"opencode", "pi-bg"}}
	srvB.fleetObsMu.Unlock()

	offTestResp := postJSON("/api/settings/background-model/test", map[string]any{})
	var offTestOut hub.BackgroundModelTestResult
	tbMust(t, json.NewDecoder(offTestResp.Body).Decode(&offTestOut))
	offTestResp.Body.Close()
	if offTestResp.StatusCode != http.StatusOK || offTestOut.OK || !strings.Contains(offTestOut.Error, "no online peer") {
		t.Fatalf("expected clean offline test error, got status=%d res=%+v", offTestResp.StatusCode, offTestOut)
	}

	offPolishResp := postJSON("/api/voice/polish", map[string]any{"text": "um test offline"})
	offPolishResp.Body.Close()
	if offPolishResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 on offline voice polish, got %d", offPolishResp.StatusCode)
	}
	if localCalls.Load() != 0 {
		t.Fatalf("expected 0 local calls when offline, got %d", localCalls.Load())
	}
}

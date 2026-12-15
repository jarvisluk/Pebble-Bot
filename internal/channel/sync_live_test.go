package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

type streamingLiveHarness struct {
	kind    string
	started chan struct{}
	release chan struct{}
}

func (s *streamingLiveHarness) Kind() string  { return s.kind }
func (s *streamingLiveHarness) Label() string { return s.kind }
func (s *streamingLiveHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if opts.OnThought != nil {
		opts.OnThought("Inspecting cluster state")
	}
	if opts.OnToolUse != nil {
		opts.OnToolUse("bash")
	}
	if opts.OnText != nil {
		opts.OnText("Working on the answer...")
	}
	select {
	case s.started <- struct{}{}:
	default:
	}
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &harness.TurnResult{Text: "Final synced answer"}, nil
}
func (s *streamingLiveHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (s *streamingLiveHarness) Close()                                   {}

func setupLiveSyncNode(t *testing.T, name string, rawCfg string, hImpl harness.Harness) (*hub.Hub, *HTTPServer, *httptest.Server) {
	t.Helper()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(rawCfg), 0o600))
	cfg, _, err := config.Load(tmp, cfgPath)
	tbFailIf(t, err != nil, "%s config.Load: %v", name, err)
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	tbFailIf(t, err != nil, "%s NewStore: %v", name, err)
	_ = store.GetOrCreateHostID(name)
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	if hImpl == nil {
		hImpl = echoSyncHarness{kind: "opencode"}
	}
	reg.Register(hImpl)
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

func TestCrossNodeLiveTurnSyncEndToEnd(t *testing.T) {
	t.Parallel()

	rawB := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "sync": {"autoSync": true}
}`
	hubB, _, tsB := setupLiveSyncNode(t, "node-b", rawB, nil)

	streamH := &streamingLiveHarness{
		kind:    "opencode",
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	rawA := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": "node-b", "label": "Node B", "url": "` + tsB.URL + `", "token": "sync-tok", "priority": 20}
    ]
  }
}`
	hubA, _, tsA := setupLiveSyncNode(t, "node-a", rawA, streamH)
	_ = hubA

	subID, evCh := hubB.Subscribe()
	defer hubB.Unsubscribe(subID)

	sendDone := make(chan int, 1)
	go func() {
		req, err := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/alpha/message", bytes.NewBufferString(`{"message":"run live check"}`))
		if err != nil {
			sendDone <- -1
			return
		}
		req.Header.Set("Authorization", "Bearer sync-tok")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			sendDone <- -2
			return
		}
		_ = resp.Body.Close()
		sendDone <- resp.StatusCode
	}()

	select {
	case <-streamH.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn to start on node-a")
	}

	gotBusyOnB := false
	gotToolOnB := false
	gotChunkOnB := false
	deadline := time.After(3 * time.Second)
	for !(gotBusyOnB && gotToolOnB && gotChunkOnB) {
		select {
		case ev := <-evCh:
			switch ev.Type {
			case "bot_status":
				if st, ok := ev.Payload.(hub.BotStatus); ok && st.ID == "alpha" && st.Busy {
					gotBusyOnB = true
				}
			case "tool_use":
				if ev.BotID == "alpha" {
					gotToolOnB = true
				}
			case "turn_chunk":
				if ev.BotID == "alpha" {
					gotChunkOnB = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for cross-node live events on node-b (busy=%v tool=%v chunk=%v)", gotBusyOnB, gotToolOnB, gotChunkOnB)
		}
	}

	statusReq, err := http.NewRequest(http.MethodGet, tsB.URL+"/api/bots", nil)
	tbMust(t, err)
	statusReq.Header.Set("Authorization", "Bearer sync-tok")
	statusResp, err := http.DefaultClient.Do(statusReq)
	tbMust(t, err)
	defer statusResp.Body.Close()
	tbFailIf(t, statusResp.StatusCode != http.StatusOK, "GET /api/bots status = %d", statusResp.StatusCode)
	var body struct {
		Bots []hub.BotStatus `json:"bots"`
	}
	tbMust(t, json.NewDecoder(statusResp.Body).Decode(&body))
	tbFailIf(t, len(body.Bots) != 1, "expected 1 bot on node-b, got %d", len(body.Bots))
	bSt := body.Bots[0]
	tbFailIf(t, !bSt.Busy || bSt.LiveTurn == nil, "expected node-b /api/bots to report Busy + LiveTurn mid-turn, got %+v", bSt)
	tbFailIf(t, bSt.LiveTurn.ToolCount < 1 || bSt.LiveTurn.LastTool != "bash", "expected tool state on node-b, got %+v", bSt.LiveTurn)
	tbFailIf(t, bSt.Workspace != hubB.BotWorkspace("alpha"), "node-b workspace must remain local, got %q want %q", bSt.Workspace, hubB.BotWorkspace("alpha"))

	close(streamH.release)

	select {
	case code := <-sendDone:
		tbFailIf(t, code != http.StatusOK, "node-a send status = %d", code)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for send completion on node-a")
	}

	gotIdleOnB := false
	idleDeadline := time.After(3 * time.Second)
	for !gotIdleOnB {
		select {
		case ev := <-evCh:
			if ev.Type == "bot_status" {
				if st, ok := ev.Payload.(hub.BotStatus); ok && st.ID == "alpha" && !st.Busy && st.LiveTurn == nil {
					gotIdleOnB = true
				}
			}
		case <-idleDeadline:
			t.Fatal("timed out waiting for idle bot_status on node-b after turn finished")
		}
	}

	stsB, err := hubB.Status("alpha")
	tbMust(t, err)
	tbFailIf(t, stsB[0].Busy || stsB[0].LiveTurn != nil, "expected node-b idle after completion, got %+v", stsB[0])
}

func TestCrossNodeLiveSyncNoEchoLoop(t *testing.T) {
	t.Parallel()

	var nodeBServer *httptest.Server
	rawA := `{
  "primaryBotId": "alpha",
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}],
  "sync": {"autoSync": true}
}`
	hubA, srvA, tsA := setupLiveSyncNode(t, "node-a", rawA, nil)

	rawB := `{
  "primaryBotId": "alpha",
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": "node-a", "label": "Node A", "url": "` + tsA.URL + `", "token": "sync-tok", "priority": 20}
    ]
  }
}`
	hubB, _, tsB := setupLiveSyncNode(t, "node-b", rawB, nil)
	nodeBServer = tsB

	var echoedToA atomic.Int32
	origA := srvA.hub
	_ = origA
	subA, chA := hubA.Subscribe()
	defer hubA.Unsubscribe(subA)
	go func() {
		for ev := range chA {
			if ev.Type == "bot_status" {
				echoedToA.Add(1)
			}
		}
	}()

	payload, _ := json.Marshal(liveSyncBatch{
		OriginHost: "node-a",
		SentAt:     time.Now().UnixMilli(),
		Events: []liveSyncEvent{
			{
				Type:  "bot_status",
				BotID: "alpha",
				Payload: func() json.RawMessage {
					raw, _ := json.Marshal(hub.RemoteBotLiveState{
						OriginHost: "node-a",
						BotID:      "alpha",
						Busy:       true,
						UpdatedAt:  time.Now().UnixMilli(),
					})
					return raw
				}(),
			},
		},
	})
	req, err := http.NewRequest(http.MethodPost, nodeBServer.URL+"/api/sync/live", bytes.NewReader(payload))
	tbMust(t, err)
	req.Header.Set("Authorization", "Bearer sync-tok")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	tbMust(t, err)
	_ = resp.Body.Close()
	tbFailIf(t, resp.StatusCode != http.StatusOK, "POST /api/sync/live status = %d", resp.StatusCode)

	stsB, err := hubB.Status("alpha")
	tbMust(t, err)
	tbFailIf(t, !stsB[0].Busy, "expected node-b busy after receiving live batch")

	time.Sleep(80 * time.Millisecond)
	tbFailIf(t, echoedToA.Load() != 0, "expected 0 echoed bot_status events back on node-a, got %d", echoedToA.Load())
}

func TestCrossNodeLiveSyncHeartbeatReconcileRecovery(t *testing.T) {
	t.Parallel()

	rawB := `{
  "primaryBotId": "alpha",
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}],
  "sync": {"autoSync": true}
}`
	hubB, _, tsB := setupLiveSyncNode(t, "node-b", rawB, nil)

	streamH := &streamingLiveHarness{
		kind:    "opencode",
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	rawA := `{
  "primaryBotId": "alpha",
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": "node-b", "label": "Node B", "url": "` + tsB.URL + `", "token": "sync-tok", "priority": 20}
    ]
  }
}`
	_, srvA, tsA := setupLiveSyncNode(t, "node-a", rawA, streamH)
	srvA.markLiveSyncPeerFailed("node-b")

	sendDone := make(chan int, 1)
	go func() {
		req, err := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/alpha/message", bytes.NewBufferString(`{"message":"recover via heartbeat"}`))
		if err != nil {
			sendDone <- -1
			return
		}
		req.Header.Set("Authorization", "Bearer sync-tok")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			sendDone <- -2
			return
		}
		_ = resp.Body.Close()
		sendDone <- resp.StatusCode
	}()

	select {
	case <-streamH.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn to start on node-a")
	}

	deadline := time.Now().Add(3 * time.Second)
	recovered := false
	for time.Now().Before(deadline) {
		sts, err := hubB.Status("alpha")
		if err == nil && len(sts) == 1 && sts[0].Busy && sts[0].LiveTurn != nil && sts[0].LiveTurn.ToolCount >= 1 {
			recovered = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	close(streamH.release)
	<-sendDone
	tbFailIf(t, !recovered, "expected node-b to recover mid-turn live state via reconcile heartbeat even after initial peer backoff")
}

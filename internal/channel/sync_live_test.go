package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/coalesce"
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

func TestCrossNodeSecretRequestSyncAndRespondEndToEnd(t *testing.T) {
	t.Parallel()

	lnA, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	urlA := "http://" + lnA.Addr().String()

	tmpA := t.TempDir()
	storeA, err := state.NewStore(filepath.Join(tmpA, "hub.db"))
	tbFailIf(t, err != nil, "node-a NewStore: %v", err)
	hostIDA := storeA.GetOrCreateHostID("node-a")

	rawB := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": "` + hostIDA + `", "label": "Node A", "url": "` + urlA + `", "token": "sync-tok", "priority": 10}
    ]
  }
}`
	hubB, _, tsB := setupLiveSyncNode(t, "node-b", rawB, nil)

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
	cfgPathA := filepath.Join(tmpA, "bots.json")
	tbMust(t, os.WriteFile(cfgPathA, []byte(rawA), 0o600))
	cfgA, _, err := config.Load(tmpA, cfgPathA)
	tbFailIf(t, err != nil, "node-a config.Load: %v", err)
	msgStoreA, _ := state.NewMessageStore(filepath.Join(tmpA, "messages"))
	regA := harness.NewRegistry()
	regA.Register(echoSyncHarness{kind: "opencode"})
	hubA := hub.New(cfgA, storeA, msgStoreA, regA)
	t.Cleanup(func() { hubA.Close() })
	srvA := NewHTTPServer(hubA, config.HTTPConfig{Host: "127.0.0.1", APIToken: "sync-tok"})
	srvA.fastSyncDebounceOverride = 5 * time.Millisecond
	srvA.liveSyncDebounceOverride = 5 * time.Millisecond
	srvA.liveSyncHeartbeatOverride = 120 * time.Millisecond
	srvA.liveSyncReapOverride = 80 * time.Millisecond
	t.Cleanup(func() { _ = srvA.Shutdown(context.Background()) })
	httpSrvA := &http.Server{Handler: srvA.srv.Handler}
	go func() { _ = httpSrvA.Serve(lnA) }()
	t.Cleanup(func() { _ = httpSrvA.Close() })

	subID, evCh := hubB.Subscribe()
	defer hubB.Unsubscribe(subID)

	type secOutcome struct {
		res hub.SecretRequestResult
		err error
	}
	resCh := make(chan secOutcome, 1)
	go func() {
		res, err := hubA.RequestSecret(context.Background(), "alpha", hub.SecretRequestParams{
			Label:  "Cross-Node Test Token",
			Preset: hub.SecretPresetAPIToken,
		})
		resCh <- secOutcome{res: res, err: err}
	}()

	var seenID string
	deadline := time.After(3 * time.Second)
	for seenID == "" {
		select {
		case ev := <-evCh:
			if ev.Type != "secret_requests" {
				continue
			}
			if m, ok := ev.Payload.(map[string]any); ok {
				if items, ok := m["items"].([]hub.PendingSecretRequest); ok && len(items) == 1 {
					seenID = items[0].ID
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for secret_requests SSE event on node-b")
		}
	}

	// Verify GET /api/secrets on node-b lists the remote pending request.
	listReq, err := http.NewRequest(http.MethodGet, tsB.URL+"/api/secrets", nil)
	tbMust(t, err)
	listReq.Header.Set("Authorization", "Bearer sync-tok")
	listResp, err := http.DefaultClient.Do(listReq)
	tbMust(t, err)
	defer listResp.Body.Close()
	tbFailIf(t, listResp.StatusCode != http.StatusOK, "GET /api/secrets on node-b status=%d", listResp.StatusCode)
	var listBody struct {
		Items []hub.PendingSecretRequest `json:"items"`
	}
	tbMust(t, json.NewDecoder(listResp.Body).Decode(&listBody))
	tbFailIf(t, len(listBody.Items) != 1 || listBody.Items[0].ID != seenID, "expected secret %q in node-b GET /api/secrets, got %+v", seenID, listBody.Items)

	// Submit via node-b; it must forward to node-a and resolve cleanly.
	submitBody := `{"action":"submit","value":"dummy-secret-value-for-test","saveToVault":false}`
	subReq, err := http.NewRequest(http.MethodPost, tsB.URL+"/api/secrets/"+seenID+"/respond", bytes.NewBufferString(submitBody))
	tbMust(t, err)
	subReq.Header.Set("Authorization", "Bearer sync-tok")
	subReq.Header.Set("Content-Type", "application/json")
	subResp, err := http.DefaultClient.Do(subReq)
	tbMust(t, err)
	defer subResp.Body.Close()
	tbFailIf(t, subResp.StatusCode != http.StatusOK, "POST /api/secrets/{id}/respond on node-b status=%d", subResp.StatusCode)

	select {
	case out := <-resCh:
		tbFailIf(t, out.err != nil, "RequestSecret on node-a failed: %v", out.err)
		tbFailIf(t, out.res.Status != hub.SecretStatusSaved, "expected saved status, got %+v", out.res)
		if out.res.File != "" {
			_ = os.Remove(out.res.File)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for RequestSecret on node-a to resolve after node-b respond")
	}

	if rem := hubB.ListSecrets(""); len(rem) != 0 {
		t.Fatalf("expected node-b pending secrets to be empty after respond, got %+v", rem)
	}
}

func TestCrossNodeQuestionsAndApprovalsSyncAndReplyEndToEnd(t *testing.T) {
	t.Parallel()

	lnA, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	urlA := "http://" + lnA.Addr().String()

	tmpA := t.TempDir()
	storeA, err := state.NewStore(filepath.Join(tmpA, "hub.db"))
	tbFailIf(t, err != nil, "node-a NewStore: %v", err)
	hostIDA := storeA.GetOrCreateHostID("node-a")

	rawB := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": "` + hostIDA + `", "label": "Node A", "url": "` + urlA + `", "token": "sync-tok", "priority": 10}
    ]
  }
}`
	hubB, _, tsB := setupLiveSyncNode(t, "node-b", rawB, nil)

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
	cfgPathA := filepath.Join(tmpA, "bots.json")
	tbMust(t, os.WriteFile(cfgPathA, []byte(rawA), 0o600))
	cfgA, _, err := config.Load(tmpA, cfgPathA)
	tbFailIf(t, err != nil, "node-a config.Load: %v", err)
	msgStoreA, _ := state.NewMessageStore(filepath.Join(tmpA, "messages"))
	regA := harness.NewRegistry()
	regA.Register(echoSyncHarness{kind: "opencode"})
	hubA := hub.New(cfgA, storeA, msgStoreA, regA)
	t.Cleanup(func() { hubA.Close() })
	srvA := NewHTTPServer(hubA, config.HTTPConfig{Host: "127.0.0.1", APIToken: "sync-tok"})
	srvA.fastSyncDebounceOverride = 5 * time.Millisecond
	srvA.liveSyncDebounceOverride = 5 * time.Millisecond
	srvA.liveSyncHeartbeatOverride = 120 * time.Millisecond
	srvA.liveSyncReapOverride = 80 * time.Millisecond
	t.Cleanup(func() { _ = srvA.Shutdown(context.Background()) })
	httpSrvA := &http.Server{Handler: srvA.srv.Handler}
	go func() { _ = httpSrvA.Serve(lnA) }()
	t.Cleanup(func() { _ = httpSrvA.Close() })

	botA, ok := hubA.GetBot("alpha")
	tbFailIf(t, !ok, "expected alpha bot on node-a")

	subID, evCh := hubB.Subscribe()
	defer hubB.Unsubscribe(subID)

	// 1. Cross-node question
	qResCh := make(chan struct {
		resp harness.QuestionResponse
		err  error
	}, 1)
	go func() {
		resp, err := hubA.AskQuestion(context.Background(), botA, harness.QuestionRequest{
			Title:  "Pick target",
			Fields: []harness.QuestionField{{Key: "target", Title: "Target", Type: "string"}},
		})
		qResCh <- struct {
			resp harness.QuestionResponse
			err  error
		}{resp: resp, err: err}
	}()

	var seenQID string
	qDeadline := time.After(3 * time.Second)
	for seenQID == "" {
		select {
		case ev := <-evCh:
			if ev.Type != "questions" {
				continue
			}
			if m, ok := ev.Payload.(map[string]any); ok {
				if items, ok := m["items"].([]hub.PendingQuestion); ok && len(items) == 1 {
					seenQID = items[0].ID
				}
			}
		case <-qDeadline:
			t.Fatal("timed out waiting for questions SSE event on node-b")
		}
	}

	qReq, err := http.NewRequest(http.MethodPost, tsB.URL+"/api/questions/"+seenQID+"/reply", bytes.NewBufferString(`{"answers":{"target":"staging"},"cancelled":false}`))
	tbMust(t, err)
	qReq.Header.Set("Authorization", "Bearer sync-tok")
	qReq.Header.Set("Content-Type", "application/json")
	qResp, err := http.DefaultClient.Do(qReq)
	tbMust(t, err)
	defer qResp.Body.Close()
	tbFailIf(t, qResp.StatusCode != http.StatusOK, "POST /api/questions/{id}/reply on node-b status=%d", qResp.StatusCode)

	select {
	case out := <-qResCh:
		tbFailIf(t, out.err != nil || out.resp.Cancelled, "AskQuestion failed: %+v err=%v", out.resp, out.err)
		tbFailIf(t, out.resp.Answers["target"] != "staging", "unexpected question answer: %+v", out.resp.Answers)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for AskQuestion on node-a to resolve")
	}
	if rem := hubB.ListQuestions(""); len(rem) != 0 {
		t.Fatalf("expected node-b pending questions to be empty after reply, got %+v", rem)
	}

	// 2. Cross-node approval
	aResCh := make(chan struct {
		resp harness.PermissionResponse
		err  error
	}, 1)
	go func() {
		resp, err := hubA.RequestApproval(context.Background(), botA, "default", harness.PermissionRequest{
			ToolName: "bash",
			Kind:     "execute",
			Title:    "Run build",
		})
		aResCh <- struct {
			resp harness.PermissionResponse
			err  error
		}{resp: resp, err: err}
	}()

	var seenAID string
	aDeadline := time.After(3 * time.Second)
	for seenAID == "" {
		select {
		case ev := <-evCh:
			if ev.Type != "approvals" {
				continue
			}
			if m, ok := ev.Payload.(map[string]any); ok {
				if items, ok := m["items"].([]hub.PendingApproval); ok && len(items) == 1 {
					seenAID = items[0].ID
				}
			}
		case <-aDeadline:
			t.Fatal("timed out waiting for approvals SSE event on node-b")
		}
	}

	aReq, err := http.NewRequest(http.MethodPost, tsB.URL+"/api/approvals/"+seenAID+"/reply", bytes.NewBufferString(`{"decision":"allow_once"}`))
	tbMust(t, err)
	aReq.Header.Set("Authorization", "Bearer sync-tok")
	aReq.Header.Set("Content-Type", "application/json")
	aResp, err := http.DefaultClient.Do(aReq)
	tbMust(t, err)
	defer aResp.Body.Close()
	tbFailIf(t, aResp.StatusCode != http.StatusOK, "POST /api/approvals/{id}/reply on node-b status=%d", aResp.StatusCode)

	select {
	case out := <-aResCh:
		tbFailIf(t, out.err != nil || out.resp.Decision != "allow_once", "RequestApproval failed: %+v err=%v", out.resp, out.err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for RequestApproval on node-a to resolve")
	}
	if rem := hubB.ListApprovals(""); len(rem) != 0 {
		t.Fatalf("expected node-b pending approvals to be empty after reply, got %+v", rem)
	}
}

func TestCrossNodeTakeoverSyncAndResolveEndToEnd(t *testing.T) {
	t.Parallel()

	lnA, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	urlA := "http://" + lnA.Addr().String()

	tmpA := t.TempDir()
	storeA, err := state.NewStore(filepath.Join(tmpA, "hub.db"))
	tbFailIf(t, err != nil, "node-a NewStore: %v", err)
	hostIDA := storeA.GetOrCreateHostID("node-a")

	rawB := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": "` + hostIDA + `", "label": "Node A", "url": "` + urlA + `", "token": "sync-tok", "priority": 10}
    ]
  }
}`
	hubB, _, tsB := setupLiveSyncNode(t, "node-b", rawB, nil)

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
	cfgPathA := filepath.Join(tmpA, "bots.json")
	tbMust(t, os.WriteFile(cfgPathA, []byte(rawA), 0o600))
	cfgA, _, err := config.Load(tmpA, cfgPathA)
	tbFailIf(t, err != nil, "node-a config.Load: %v", err)
	msgStoreA, _ := state.NewMessageStore(filepath.Join(tmpA, "messages"))
	regA := harness.NewRegistry()
	regA.Register(echoSyncHarness{kind: "opencode"})
	hubA := hub.New(cfgA, storeA, msgStoreA, regA)
	t.Cleanup(func() { hubA.Close() })
	srvA := NewHTTPServer(hubA, config.HTTPConfig{Host: "127.0.0.1", APIToken: "sync-tok"})
	srvA.fastSyncDebounceOverride = 5 * time.Millisecond
	srvA.liveSyncDebounceOverride = 5 * time.Millisecond
	srvA.liveSyncHeartbeatOverride = 120 * time.Millisecond
	srvA.liveSyncReapOverride = 80 * time.Millisecond
	t.Cleanup(func() { _ = srvA.Shutdown(context.Background()) })
	httpSrvA := &http.Server{Handler: srvA.srv.Handler}
	go func() { _ = httpSrvA.Serve(lnA) }()
	t.Cleanup(func() { _ = httpSrvA.Close() })

	subID, evCh := hubB.Subscribe()
	defer hubB.Unsubscribe(subID)

	resCh := make(chan struct {
		note string
		err  error
	}, 1)
	go func() {
		note, err := hubA.Desktop().RequestTakeoverWithTask(context.Background(), "local", "alpha", "Alpha", "Complete 2FA", "Safari", "", "local")
		resCh <- struct {
			note string
			err  error
		}{note: note, err: err}
	}()

	var seenID string
	deadline := time.After(3 * time.Second)
	for seenID == "" {
		select {
		case ev := <-evCh:
			if ev.Type != "takeover" {
				continue
			}
			if m, ok := ev.Payload.(map[string]any); ok {
				if items, ok := m["items"].([]desktop.TakeoverRequest); ok && len(items) == 1 {
					seenID = items[0].ID
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for takeover SSE event on node-b")
		}
	}

	// Verify GET /api/desktop/takeovers on node-b lists the remote takeover.
	listReq, err := http.NewRequest(http.MethodGet, tsB.URL+"/api/desktop/takeovers", nil)
	tbMust(t, err)
	listReq.Header.Set("Authorization", "Bearer sync-tok")
	listResp, err := http.DefaultClient.Do(listReq)
	tbMust(t, err)
	defer listResp.Body.Close()
	tbFailIf(t, listResp.StatusCode != http.StatusOK, "GET /api/desktop/takeovers on node-b status=%d", listResp.StatusCode)
	var listBody struct {
		Items []desktop.TakeoverRequest `json:"items"`
	}
	tbMust(t, json.NewDecoder(listResp.Body).Decode(&listBody))
	tbFailIf(t, len(listBody.Items) != 1 || listBody.Items[0].ID != seenID, "expected takeover %q in node-b GET /api/desktop/takeovers, got %+v", seenID, listBody.Items)

	// Resolve via node-b; it must forward to node-a and unblock RequestTakeoverWithTask.
	resolveReq, err := http.NewRequest(http.MethodPost, tsB.URL+"/api/desktop/takeover/resolve", bytes.NewBufferString(`{"id":"`+seenID+`","note":"2FA done"}`))
	tbMust(t, err)
	resolveReq.Header.Set("Authorization", "Bearer sync-tok")
	resolveReq.Header.Set("Content-Type", "application/json")
	resolveResp, err := http.DefaultClient.Do(resolveReq)
	tbMust(t, err)
	defer resolveResp.Body.Close()
	tbFailIf(t, resolveResp.StatusCode != http.StatusOK, "POST /api/desktop/takeover/resolve on node-b status=%d", resolveResp.StatusCode)

	select {
	case out := <-resCh:
		tbFailIf(t, out.err != nil || out.note != "2FA done", "RequestTakeoverWithTask failed: note=%q err=%v", out.note, out.err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for RequestTakeoverWithTask on node-a to resolve")
	}
	if rem := hubB.ListTakeovers(); len(rem) != 0 {
		t.Fatalf("expected node-b pending takeovers to be empty after resolve, got %+v", rem)
	}
}

func TestHTTPServerShutdownBoundsHungLiveSyncAndClosesListener(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		StateFile:   filepath.Join(tmp, "state.json"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: tmp, Harness: "opencode"}},
	}
	store, err := state.NewStore(cfg.StateFile)
	tbMust(t, err)
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	h := hub.New(cfg, store, msgStore, harness.NewRegistry())
	t.Cleanup(func() { h.Close() })

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok-drain"})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	addr := ln.Addr().String()
	go func() { _ = srv.srv.Serve(ln) }()

	metaCheck := func(wantDraining bool) {
		t.Helper()
		req, rerr := http.NewRequest(http.MethodGet, "http://"+addr+"/api/meta", nil)
		tbMust(t, rerr)
		req.Header.Set("Authorization", "Bearer tok-drain")
		resp, derr := http.DefaultClient.Do(req)
		tbMust(t, derr)
		defer resp.Body.Close()
		var info protocol.ServerInfo
		tbMust(t, json.NewDecoder(resp.Body).Decode(&info))
		if info.Draining != wantDraining {
			t.Fatalf("/api/meta draining = %v, want %v", info.Draining, wantDraining)
		}
	}
	metaCheck(false)
	h.BeginDrain("shutdown")
	metaCheck(true)

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)
	srv.liveSyncMu.Lock()
	srv.liveSyncDispatcher = coalesce.NewPeerDispatcher(coalesce.PeerDispatcherConfig[string, livePeerPayload]{
		SendTimeout: 10 * time.Second,
		Deliver: func(ctx context.Context, peer string, payload livePeerPayload) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return nil
		},
	})
	disp := srv.liveSyncDispatcher
	srv.liveSyncMu.Unlock()
	disp.Dispatch("hung-peer", livePeerPayload{})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for hung liveSync worker to start")
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Shutdown(shutCtx) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("HTTPServer.Shutdown hung on wedged liveSyncDispatcher")
	}

	if conn, dialErr := net.DialTimeout("tcp", addr, 200*time.Millisecond); dialErr == nil {
		_ = conn.Close()
		t.Fatalf("expected HTTP listener %s to be closed after Shutdown", addr)
	}
}

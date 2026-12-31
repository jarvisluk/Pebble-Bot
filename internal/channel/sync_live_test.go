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
	"strings"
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
			if p, ok := ev.Payload.(hub.SecretRequestsPayload); ok && len(p.Items) == 1 {
				seenID = p.Items[0].ID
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
			if p, ok := ev.Payload.(hub.QuestionsPayload); ok && len(p.Items) == 1 {
				seenQID = p.Items[0].ID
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
			if p, ok := ev.Payload.(hub.ApprovalsPayload); ok && len(p.Items) == 1 {
				seenAID = p.Items[0].ID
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
			if p, ok := ev.Payload.(hub.TakeoverPayload); ok && len(p.Items) == 1 {
				seenID = p.Items[0].ID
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

func TestAppendLiveSyncEventCoalescesComposerPrediction(t *testing.T) {
	t.Parallel()
	var events []liveSyncEvent
	events = appendLiveSyncEvent(events, liveSyncEvent{Type: "composer_prediction", BotID: "alpha", Payload: json.RawMessage(`{"botId":"alpha","text":"v1","epoch":1}`)})
	events = appendLiveSyncEvent(events, liveSyncEvent{Type: "composer_prediction", BotID: "beta", Payload: json.RawMessage(`{"botId":"beta","text":"b1","epoch":1}`)})
	events = appendLiveSyncEvent(events, liveSyncEvent{Type: "composer_prediction", BotID: "alpha", Payload: json.RawMessage(`{"botId":"alpha","text":"","epoch":2}`)})
	if len(events) != 2 {
		t.Fatalf("expected 2 coalesced events, got %d: %+v", len(events), events)
	}
	if events[0].BotID != "alpha" || string(events[0].Payload) != `{"botId":"alpha","text":"","epoch":2}` {
		t.Fatalf("expected alpha event replaced with latest clear, got %+v", events[0])
	}
	if events[1].BotID != "beta" {
		t.Fatalf("expected beta event preserved, got %+v", events[1])
	}
}

func TestCrossNodeComposerPredictionLiveSyncAndHTTPDelta(t *testing.T) {
	t.Parallel()

	bgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"prediction":"Run verification and push"}`}},
			},
		})
	}))
	defer bgSrv.Close()

	rawB := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "sync": {"autoSync": true}
}`
	hubB, srvB, tsB := setupLiveSyncNode(t, "node-b", rawB, nil)

	rawA := `{
  "primaryBotId": "alpha",
  "backgroundModel": {
    "provider": "openai",
    "baseUrl": "` + bgSrv.URL + `",
    "model": "gpt-4o-mini",
    "apiKey": "test-key"
  },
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
	hubA, _, tsA := setupLiveSyncNode(t, "node-a", rawA, nil)

	subB, evChB := hubB.Subscribe()
	defer hubB.Unsubscribe(subB)

	waitPredOnB := func(wantText string) hub.ComposerPrediction {
		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		var seen []string
		for {
			select {
			case ev := <-evChB:
				seen = append(seen, ev.Type)
				if ev.Type != "composer_prediction" || ev.BotID != "alpha" {
					continue
				}
				pred, ok := ev.Payload.(hub.ComposerPrediction)
				if !ok {
					continue
				}
				if pred.Text == wantText {
					return pred
				}
			case <-deadline.C:
				t.Fatalf("timed out waiting for composer_prediction(%q) on node-b (seen=%v predA=%+v predB=%+v)", wantText, seen, hubA.ComposerPredictionForBot("alpha"), hubB.ComposerPredictionForBot("alpha"))
			}
		}
	}

	// 1. Node A finishes a turn -> on-demand trigger generates prediction -> Live Sync delivers to Node B.
	if _, err := hubA.Send(context.Background(), "alpha", "Check status", hub.SendOptions{Source: "web"}); err != nil {
		t.Fatalf("hubA.Send: %v", err)
	}
	reqTrig1, _ := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/alpha/composer-prediction/trigger", nil)
	reqTrig1.Header.Set("Authorization", "Bearer sync-tok")
	respTrig1, trigErr := tsA.Client().Do(reqTrig1)
	if trigErr != nil {
		t.Fatalf("POST trigger 1: %v", trigErr)
	}
	var trigBody1 hub.ComposerPredictionTriggerResult
	_ = json.NewDecoder(respTrig1.Body).Decode(&trigBody1)
	respTrig1.Body.Close()
	if respTrig1.StatusCode != http.StatusOK || trigBody1.Status != "triggered" {
		t.Fatalf("POST trigger 1 status=%d body=%+v", respTrig1.StatusCode, trigBody1)
	}
	predB := waitPredOnB("Run verification and push")
	if predB.SessionID == "" || predB.MessageID == "" || predB.Epoch == 0 {
		t.Fatalf("unexpected synced prediction on node-b: %+v", predB)
	}

	// Pull messages/sessions too so node-b Status hydration matches session & message IDs.
	if _, err := srvB.syncService().PullFromPeer(context.Background(), tsA.Client(), tsA.URL, "sync-tok"); err != nil {
		t.Fatalf("PullFromPeer: %v", err)
	}
	// Live Sync delivers remote live_turn clear asynchronously from composer_prediction;
	// wait briefly for node-b's remote busy state to settle before checking hydrated prediction.
	var stsB []hub.BotStatus
	var err error
	hydrateTimer := time.NewTimer(3 * time.Second)
	defer hydrateTimer.Stop()
	hydrateTick := time.NewTicker(20 * time.Millisecond)
	defer hydrateTick.Stop()
	for {
		stsB, err = hubB.Status("alpha")
		if err == nil && len(stsB) == 1 && !stsB[0].Busy && stsB[0].ComposerPrediction != nil {
			break
		}
		select {
		case <-evChB:
		case <-hydrateTick.C:
		case <-hydrateTimer.C:
			t.Fatalf("expected hydrated ComposerPrediction on node-b, got %+v err=%v", stsB, err)
		}
	}
	if stsB[0].ComposerPrediction.Text != "Run verification and push" {
		t.Fatalf("hydrated text = %q", stsB[0].ComposerPrediction.Text)
	}

	// 2. Node A resets session -> clear tombstone syncs to Node B.
	if _, _, err := hubA.ResetSession("alpha"); err != nil {
		t.Fatalf("hubA.ResetSession: %v", err)
	}
	clearedB := waitPredOnB("")
	if clearedB.Epoch <= predB.Epoch {
		t.Fatalf("expected clear epoch > %d, got %d", predB.Epoch, clearedB.Epoch)
	}
	stsB, _ = hubB.Status("alpha")
	if stsB[0].ComposerPrediction != nil {
		t.Fatalf("expected nil ComposerPrediction on node-b after reset, got %+v", stsB[0].ComposerPrediction)
	}

	// 3. Offline HTTP SyncDelta pull path: standalone node-c pulls from node-a without live sync.
	hubC, srvC, _ := setupLiveSyncNode(t, "node-c", rawB, nil)
	subA, evChA := hubA.Subscribe()
	defer hubA.Unsubscribe(subA)
	if _, err := hubA.Send(context.Background(), "alpha", "Second turn", hub.SendOptions{Source: "web"}); err != nil {
		t.Fatalf("hubA.Send 2: %v", err)
	}
	if trigRes, err := hubA.TriggerComposerPrediction("alpha", ""); err != nil || trigRes.Status != "triggered" {
		t.Fatalf("hubA.TriggerComposerPrediction 2 = (%+v, %v), want triggered", trigRes, err)
	}
	deadlineA := time.NewTimer(3 * time.Second)
	for {
		select {
		case ev := <-evChA:
			if ev.Type == "composer_prediction" {
				if p, ok := ev.Payload.(hub.ComposerPrediction); ok && p.Text == "Run verification and push" {
					deadlineA.Stop()
					goto pullC
				}
			}
		case <-deadlineA.C:
			t.Fatal("timed out waiting for second prediction on node-a")
		}
	}
pullC:
	if _, err := srvC.syncService().PullFromPeer(context.Background(), tsA.Client(), tsA.URL, "sync-tok"); err != nil {
		t.Fatalf("node-c PullFromPeer: %v", err)
	}
	stsC, err := hubC.Status("alpha")
	if err != nil || len(stsC) != 1 || stsC[0].ComposerPrediction == nil || stsC[0].ComposerPrediction.Text != "Run verification and push" {
		t.Fatalf("expected node-c to hydrate prediction via HTTP SyncDelta, got %+v err=%v", stsC, err)
	}

	// Clear on A and pull tombstone onto C.
	hubA.ClearComposerPrediction("alpha")
	if _, err := srvC.syncService().PullFromPeer(context.Background(), tsA.Client(), tsA.URL, "sync-tok"); err != nil {
		t.Fatalf("node-c PullFromPeer clear: %v", err)
	}
	stsC, _ = hubC.Status("alpha")
	if stsC[0].ComposerPrediction != nil {
		t.Fatalf("expected node-c prediction cleared via HTTP SyncDelta tombstone, got %+v", stsC[0].ComposerPrediction)
	}
}

func TestHTTPDismissComposerPredictionAndHeterogeneousMultiRoundConvergence(t *testing.T) {
	t.Parallel()

	bgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": `{"prediction":"Merge and deploy now"}`}},
			},
		})
	}))
	defer bgSrv.Close()

	rawPeer := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "sync": {"autoSync": true}
}`
	hubB, srvB, tsB := setupLiveSyncNode(t, "node-b", rawPeer, nil)

	rawA := `{
  "primaryBotId": "alpha",
  "backgroundModel": {
    "provider": "openai",
    "baseUrl": "` + bgSrv.URL + `",
    "model": "gpt-4o-mini",
    "apiKey": "test-key"
  },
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
	hubA, _, tsA := setupLiveSyncNode(t, "node-a", rawA, nil)

	subB, evChB := hubB.Subscribe()
	defer hubB.Unsubscribe(subB)

	waitPredOnB := func(wantText string) hub.ComposerPrediction {
		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		var seen []string
		for {
			select {
			case ev := <-evChB:
				seen = append(seen, ev.Type)
				if ev.Type != "composer_prediction" || ev.BotID != "alpha" {
					continue
				}
				pred, ok := ev.Payload.(hub.ComposerPrediction)
				if ok && pred.Text == wantText {
					return pred
				}
			case <-deadline.C:
				t.Fatalf("timed out waiting for composer_prediction(%q) on node-b (seen=%v predA=%+v predB=%+v)", wantText, seen, hubA.ComposerPredictionForBot("alpha"), hubB.ComposerPredictionForBot("alpha"))
			}
		}
	}

	// 1. Turn + on-demand trigger generates prediction on A and syncs to B.
	if _, err := hubA.Send(context.Background(), "alpha", "Ready to ship?", hub.SendOptions{Source: "web"}); err != nil {
		t.Fatalf("hubA.Send: %v", err)
	}
	reqTrig, _ := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/alpha/composer-prediction/trigger", nil)
	reqTrig.Header.Set("Authorization", "Bearer sync-tok")
	respTrig, err := tsA.Client().Do(reqTrig)
	if err != nil {
		t.Fatalf("POST trigger: %v", err)
	}
	var trigBody hub.ComposerPredictionTriggerResult
	_ = json.NewDecoder(respTrig.Body).Decode(&trigBody)
	respTrig.Body.Close()
	if respTrig.StatusCode != http.StatusOK || trigBody.Status != "triggered" {
		t.Fatalf("POST trigger status=%d body=%+v", respTrig.StatusCode, trigBody)
	}
	predB := waitPredOnB("Merge and deploy now")
	if predB.Epoch == 0 {
		t.Fatalf("expected non-zero synced epoch, got %+v", predB)
	}

	// Verify HTTP trigger cache hit returns 200 cached + prediction.
	reqCached, _ := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/alpha/composer-prediction/trigger", strings.NewReader(`{"sessionId":"`+predB.SessionID+`"}`))
	reqCached.Header.Set("Authorization", "Bearer sync-tok")
	reqCached.Header.Set("Content-Type", "application/json")
	respCached, err := tsA.Client().Do(reqCached)
	if err != nil {
		t.Fatalf("POST trigger cached: %v", err)
	}
	var cachedBody hub.ComposerPredictionTriggerResult
	_ = json.NewDecoder(respCached.Body).Decode(&cachedBody)
	respCached.Body.Close()
	if respCached.StatusCode != http.StatusOK || cachedBody.Status != "cached" || cachedBody.Prediction == nil || cachedBody.Prediction.Text != "Merge and deploy now" {
		t.Fatalf("POST trigger cached status=%d body=%+v", respCached.StatusCode, cachedBody)
	}

	// Verify HTTP trigger 404 on unknown bot & 400 on malformed JSON.
	reqTrig404, _ := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/unknown/composer-prediction/trigger", nil)
	reqTrig404.Header.Set("Authorization", "Bearer sync-tok")
	respTrig404, err := tsA.Client().Do(reqTrig404)
	if err != nil {
		t.Fatalf("POST trigger unknown: %v", err)
	}
	respTrig404.Body.Close()
	if respTrig404.StatusCode != http.StatusNotFound {
		t.Fatalf("POST trigger unknown status = %d, want 404", respTrig404.StatusCode)
	}

	reqTrig400, _ := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/alpha/composer-prediction/trigger", strings.NewReader(`{not-json`))
	reqTrig400.Header.Set("Authorization", "Bearer sync-tok")
	reqTrig400.Header.Set("Content-Type", "application/json")
	respTrig400, err := tsA.Client().Do(reqTrig400)
	if err != nil {
		t.Fatalf("POST trigger invalid json: %v", err)
	}
	respTrig400.Body.Close()
	if respTrig400.StatusCode != http.StatusBadRequest {
		t.Fatalf("POST trigger invalid json status = %d, want 400", respTrig400.StatusCode)
	}

	// 2. Manual HTTP POST /api/bots/unknown/composer-prediction/clear -> 404.
	req404, _ := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/unknown/composer-prediction/clear", nil)
	req404.Header.Set("Authorization", "Bearer sync-tok")
	resp404, err := tsA.Client().Do(req404)
	if err != nil {
		t.Fatalf("DELETE unknown bot: %v", err)
	}
	resp404.Body.Close()
	if resp404.StatusCode != http.StatusNotFound {
		t.Fatalf("DELETE unknown status = %d, want 404", resp404.StatusCode)
	}

	// 3. Manual HTTP POST /api/bots/alpha/composer-prediction/clear on A clears A and propagates to B.
	reqDel, _ := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/alpha/composer-prediction/clear", nil)
	reqDel.Header.Set("Authorization", "Bearer sync-tok")
	respDel, err := tsA.Client().Do(reqDel)
	if err != nil {
		t.Fatalf("DELETE alpha: %v", err)
	}
	var delBody struct {
		OK    bool   `json:"ok"`
		BotID string `json:"botId"`
		Epoch uint64 `json:"epoch"`
	}
	_ = json.NewDecoder(respDel.Body).Decode(&delBody)
	respDel.Body.Close()
	if respDel.StatusCode != http.StatusOK || !delBody.OK || delBody.Epoch == 0 {
		t.Fatalf("DELETE alpha status=%d body=%+v", respDel.StatusCode, delBody)
	}
	clearedB := waitPredOnB("")
	if clearedB.Epoch < delBody.Epoch {
		t.Fatalf("expected node-b clear epoch >= %d, got %d", delBody.Epoch, clearedB.Epoch)
	}
	if predA := hubA.ComposerPredictionForBot("alpha"); predA != nil {
		t.Fatalf("expected nil on node-a after DELETE, got %+v", predA)
	}
	if predOnB := hubB.ComposerPredictionForBot("alpha"); predOnB != nil {
		t.Fatalf("expected nil on node-b after DELETE sync, got %+v", predOnB)
	}

	// Verify HTTP trigger on A after manual dismiss returns 200 skipped/dismissed (does not re-run model).
	reqAfterDismiss, _ := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/alpha/composer-prediction/trigger", nil)
	reqAfterDismiss.Header.Set("Authorization", "Bearer sync-tok")
	respAfterDismiss, err := tsA.Client().Do(reqAfterDismiss)
	if err != nil {
		t.Fatalf("POST trigger after dismiss: %v", err)
	}
	var dismissTrigBody hub.ComposerPredictionTriggerResult
	_ = json.NewDecoder(respAfterDismiss.Body).Decode(&dismissTrigBody)
	respAfterDismiss.Body.Close()
	if respAfterDismiss.StatusCode != http.StatusOK || dismissTrigBody.Status != "skipped" || dismissTrigBody.Reason != "dismissed" {
		t.Fatalf("POST trigger after dismiss status=%d body=%+v, want skipped/dismissed", respAfterDismiss.StatusCode, dismissTrigBody)
	}

	// Verify cross-node dismiss propagation: once Node B pulls messages and has a background model,
	// triggering on Node B for the same message ALSO returns skipped/dismissed without calling the model.
	provB, baseB, modB, keyB := config.BackgroundModelProviderOpenAI, bgSrv.URL, "gpt-4o-mini", "test-key"
	if err := hubB.SetBackgroundModelConfig(hub.BackgroundModelConfigPatch{
		Provider: &provB, BaseURL: &baseB, Model: &modB, APIKey: &keyB,
	}); err != nil {
		t.Fatalf("hubB.SetBackgroundModelConfig: %v", err)
	}

	// 4. Multi-round (4 rounds) convergence between new node-b and new node-a:
	// round 1 converges messages/sessions/predictions, rounds 2..4 perform zero redundant writes.
	verBefore := hubB.Store().ComposerPredictionVersion()
	if _, err := srvB.syncService().PullFromPeer(context.Background(), tsA.Client(), tsA.URL, "sync-tok"); err != nil {
		t.Fatalf("round 1 PullFromPeer: %v", err)
	}
	resOnB, err := hubB.TriggerComposerPrediction("alpha", "")
	if err != nil || resOnB.Status != "skipped" || resOnB.Reason != "dismissed" {
		t.Fatalf("node-b TriggerComposerPrediction after cross-node dismiss = (%+v, %v), want skipped/dismissed", resOnB, err)
	}
	verAfterR1 := hubB.Store().ComposerPredictionVersion()
	for round := 2; round <= 4; round++ {
		res, err := srvB.syncService().PullFromPeer(context.Background(), tsA.Client(), tsA.URL, "sync-tok")
		if err != nil {
			t.Fatalf("round %d PullFromPeer: %v", round, err)
		}
		if res.MessagesSynced != 0 || res.SessionsSynced != 0 {
			t.Fatalf("round %d expected 0 pulled items after convergence, got %+v", round, res)
		}
		if gotVer := hubB.Store().ComposerPredictionVersion(); gotVer != verAfterR1 {
			t.Fatalf("round %d composer prediction store version changed (%d -> %d); expected 0 duplicate writes", round, verAfterR1, gotVer)
		}
	}
	_ = verBefore

	// 5. Heterogeneous old peer (does not understand afterPredAt / composerPredictions) vs new node-c:
	// verify 4 rounds of pull/push converge cleanly without loops or errors.
	var oldGetCount, oldPostCount int
	oldPeerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/sync/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"hostId": "legacy-node", "syncProtocolVersion": 1})
		case "/api/sync/delta":
			if r.Method == http.MethodGet {
				oldGetCount++
				// Legacy node omits composerPredictions & nextComposerPredCursor completely.
				_ = json.NewEncoder(w).Encode(map[string]any{"nextMsgCursor": 0})
				return
			}
			oldPostCount++
			// Legacy node ignores unknown composerPredictions JSON fields and returns 200.
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "messagesInserted": 0, "routineRunsInserted": 0, "sessionsSynced": 0})
		case "/api/sync/manifest":
			_ = json.NewEncoder(w).Encode(map[string]any{"hostId": "legacy-node", "files": []any{}})
		case "/api/sync/file":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case "/api/sync/portable":
			_ = json.NewEncoder(w).Encode(map[string]any{"hostId": "legacy-node"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer oldPeerSrv.Close()

	hubC, srvC, _ := setupLiveSyncNode(t, "node-c", rawPeer, nil)
	if _, err := hubC.DismissComposerPrediction("alpha"); err != nil {
		t.Fatalf("hubC.DismissComposerPrediction: %v", err)
	}
	for round := 1; round <= 4; round++ {
		if _, err := srvC.syncService().PullFromPeer(context.Background(), oldPeerSrv.Client(), oldPeerSrv.URL, "sync-tok"); err != nil {
			t.Fatalf("heterogeneous pull round %d: %v", round, err)
		}
		if _, err := srvC.syncService().PushToPeer(context.Background(), oldPeerSrv.Client(), oldPeerSrv.URL, "sync-tok"); err != nil {
			t.Fatalf("heterogeneous push round %d: %v", round, err)
		}
	}
	// Push should send the tombstone once on round 1, then 0 delta POSTs on rounds 2..4.
	if oldPostCount != 1 {
		t.Fatalf("heterogeneous push POST count = %d across 4 rounds, want 1 (zero duplicates from round 2)", oldPostCount)
	}
	if oldGetCount != 4 {
		t.Fatalf("heterogeneous pull GET count = %d, want 4", oldGetCount)
	}
}

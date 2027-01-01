package node

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestLongPollDisconnectTriggersTaskFailureAndOnNodeOffline(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	reg.SetPollOfflineTimeout(80 * time.Millisecond)

	offlineCh := make(chan []string, 2)
	reg.SetLifecycleHooks(NodeLifecycleHooks{
		OnNodeOffline: func(nodeID string, activeTaskIDs []string) {
			if nodeID == "poll-node" {
				offlineCh <- activeTaskIDs
			}
		},
	})

	// Register node via a short long-poll that returns immediately.
	pollCtx, cancelPoll := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelPoll()
	_, _ = reg.Poll(pollCtx, PollRequest{
		ID:          "poll-node",
		Name:        "Poll Node",
		Permissions: []string{PermAgent, PermExec},
	}, 20*time.Millisecond)

	// Attach an active agent task and a pending RPC waiter on the polled node.
	evCh := make(chan AgentEvent, 4)
	reg.mu.Lock()
	e := reg.nodes["poll-node"]
	if e == nil {
		reg.mu.Unlock()
		t.Fatal("expected poll-node registered")
	}
	taskCtx, taskCancel := context.WithCancel(context.Background())
	defer taskCancel()
	reg.agentTasks["tsk-poll-1"] = &agentTaskEntry{
		nodeID:  "poll-node",
		taskID:  "tsk-poll-1",
		running: true,
		ctx:     taskCtx,
		cancel:  taskCancel,
		cb: AgentTaskCallbacks{
			OnEvent: func(ev AgentEvent) {
				evCh <- ev
			},
		},
	}
	e.activeTasks["tsk-poll-1"] = struct{}{}
	waiterCh := make(chan Result, 1)
	reg.pending["call-poll-1"] = waiterCh
	reg.pendingNode["call-poll-1"] = "poll-node"
	reg.mu.Unlock()

	select {
	case lostIDs := <-offlineCh:
		if !slices.Contains(lostIDs, "tsk-poll-1") {
			t.Fatalf("expected OnNodeOffline with tsk-poll-1, got %v", lostIDs)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnNodeOffline on long-poll disconnect")
	}

	select {
	case ev := <-evCh:
		if ev.Type != AgentEventError || !strings.Contains(ev.Error, "poll timeout") {
			t.Fatalf("expected poll timeout error event, got %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for agent task error event")
	}

	select {
	case res := <-waiterCh:
		if res.OK || res.Error == "" {
			t.Fatalf("expected failed pending RPC waiter on poll offline, got %+v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for pending RPC waiter failure")
	}

	if info, ok := reg.Get("poll-node"); !ok || info.Connected {
		t.Fatalf("expected poll-node offline after poll timeout, got ok=%v info=%+v", ok, info)
	}
}

func TestWSDisconnectWithZeroAgentTasksStillTriggersOnNodeOffline(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	reg.SetDisconnectGracePeriod(200 * time.Millisecond)

	offlineCh := make(chan string, 2)
	reg.SetLifecycleHooks(NodeLifecycleHooks{
		OnNodeOffline: func(nodeID string, _ []string) {
			offlineCh <- nodeID
		},
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		reg.ServeWS(r.Context(), conn)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	helloBytes, err := marshalWSFrame(FrameHello, WSHelloPayload{
		ID:          "ws-idle-node",
		Name:        "WS Idle Node",
		Permissions: []string{PermAgent},
	})
	if err != nil {
		t.Fatalf("marshal hello: %v", err)
	}
	if err := conn.Write(ctx, websocket.MessageText, helloBytes); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatalf("read hello ack: %v", err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "bye")

	select {
	case gotID := <-offlineCh:
		if gotID != "ws-idle-node" {
			t.Fatalf("OnNodeOffline nodeID = %q, want ws-idle-node", gotID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnNodeOffline on WS disconnect with 0 active agent tasks")
	}
}

func TestProjectSyncTickRecordsSyncErrorsInDiagnostics(t *testing.T) {
	t.Parallel()
	badDir := filepath.Join(t.TempDir(), "not-a-git-repo")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	syncEnabled := true
	agent := NewAgent(AgentOptions{
		NodeID:      "diag-node",
		BaseURL:     "http://127.0.0.1:1",
		Permissions: []string{PermFiles},
		Enabled:     true,
		Workspaces: []NodeWorkspace{{
			ID:          "ws-bad",
			ProjectID:   "proj-bad",
			Path:        badDir,
			SyncEnabled: &syncEnabled,
		}},
	})
	agent.setState("connected", true, "")
	agent.projectSyncTick(context.Background())

	diags := agent.WorkspaceSyncDiagnostics()
	if len(diags) != 1 {
		t.Fatalf("expected 1 workspace sync diagnostic, got %d (%+v)", len(diags), diags)
	}
	if diags[0].LastError == "" || diags[0].LastErrorOp == "" || diags[0].LastErrorAt.IsZero() {
		t.Fatalf("expected recorded sync error in diagnostics, got %+v", diags[0])
	}
}

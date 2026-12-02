package node

import (
	"bot-hub/internal/harness"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type captureRemoteHarness struct {
	mu       sync.Mutex
	lastOpts harness.RunOptions
}

func (c *captureRemoteHarness) Kind() string                             { return "fake" }
func (c *captureRemoteHarness) Label() string                            { return "Fake" }
func (c *captureRemoteHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (c *captureRemoteHarness) Close()                                   {}
func (c *captureRemoteHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	c.mu.Lock()
	c.lastOpts = opts
	c.mu.Unlock()
	return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok", SessionID: "s1"}, nil
}

func TestRemoteAgentExecPassesNoPoolAndPreservesScopedToken(t *testing.T) {
	t.Parallel()
	capH := &captureRemoteHarness{}
	reg := harness.NewRegistry()
	reg.Register(capH)

	agent := NewAgent(AgentOptions{
		NodeID:          "node-1",
		BaseURL:         "http://127.0.0.1:9999",
		Token:           "node-device-token",
		Permissions:     []string{PermAgent},
		Enabled:         false,
		HarnessRegistry: reg,
	})
	defer agent.Close()

	agent.handleAgentStart(AgentStartRequest{
		TaskID:    "task-1",
		BotID:     "bot-a",
		Harness:   "fake",
		Prompt:    "hello",
		Workdir:   t.TempDir(),
		MCPHubURL: "http://127.0.0.1:9999",
		ExtraEnv: map[string]string{
			"PEBBLE_API_TOKEN": "pbl_s_ephemeral_task_tok",
			"PEBBLE_MCP_ROLE":  "computer_use",
		},
	})

	capH.mu.Lock()
	opts := capH.lastOpts
	capH.mu.Unlock()

	if !opts.NoPool {
		t.Fatal("expected remote agent RunOptions.NoPool to be true")
	}
	if opts.ExtraEnv["PEBBLE_API_TOKEN"] != "pbl_s_ephemeral_task_tok" {
		t.Fatalf("ExtraEnv PEBBLE_API_TOKEN = %q, want hub scoped token", opts.ExtraEnv["PEBBLE_API_TOKEN"])
	}
	if opts.MCPEnv["PEBBLE_API_TOKEN"] != "pbl_s_ephemeral_task_tok" {
		t.Fatalf("MCPEnv PEBBLE_API_TOKEN = %q, want hub scoped token", opts.MCPEnv["PEBBLE_API_TOKEN"])
	}
	if opts.MCPEnv["PEBBLE_MCP_ROLE"] != "computer_use" {
		t.Fatalf("MCPEnv PEBBLE_MCP_ROLE = %q, want computer_use", opts.MCPEnv["PEBBLE_MCP_ROLE"])
	}
	if !opts.SkipWorkspaceWrites {
		t.Fatal("expected remote agent RunOptions.SkipWorkspaceWrites to be true")
	}
}

func TestRemoteAgentExtraEnvAllowlistAndRippleForwarding(t *testing.T) {
	t.Parallel()
	filtered := filterAgentExtraEnv(map[string]string{
		"PEBBLE_TASK_KIND":                "worker",
		"PEBBLE_RIPPLE_ID":                "rpl_123",
		"PEBBLE_RIPPLE_ALIAS":             "builder",
		"PEBBLE_RIPPLE_ROLE":              "worker",
		"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1",
		"AGENT_BROWSER_SESSION":           "task-t1",
		"AGENT_BROWSER_EXECUTABLE_PATH":   "/evil/bin",
		"LD_PRELOAD":                      "/evil.so",
	})
	for k, want := range map[string]string{
		"PEBBLE_TASK_KIND":                "worker",
		"PEBBLE_RIPPLE_ID":                "rpl_123",
		"PEBBLE_RIPPLE_ALIAS":             "builder",
		"PEBBLE_RIPPLE_ROLE":              "worker",
		"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1",
		"AGENT_BROWSER_SESSION":           "task-t1",
	} {
		if filtered[k] != want {
			t.Fatalf("filterAgentExtraEnv[%q] = %q, want %q", k, filtered[k], want)
		}
	}
	for _, blocked := range []string{"AGENT_BROWSER_EXECUTABLE_PATH", "LD_PRELOAD"} {
		if _, ok := filtered[blocked]; ok {
			t.Fatalf("expected %q to be filtered out, got %+v", blocked, filtered)
		}
	}

	capH := &captureRemoteHarness{}
	reg := harness.NewRegistry()
	reg.Register(capH)
	agent := NewAgent(AgentOptions{
		NodeID:          "node-rpl",
		BaseURL:         "http://127.0.0.1:9999",
		Token:           "node-device-token",
		Permissions:     []string{PermAgent},
		Enabled:         false,
		HarnessRegistry: reg,
	})
	defer agent.Close()

	agent.handleAgentStart(AgentStartRequest{
		TaskID:    "tsk_rpl_1",
		BotID:     "bot-a",
		Harness:   "fake",
		Prompt:    "execute ripple slice",
		Workdir:   t.TempDir(),
		MCPHubURL: "http://127.0.0.1:9999",
		ExtraEnv: map[string]string{
			"PEBBLE_API_TOKEN":                "pbl_s_rpl_tok",
			"PEBBLE_TASK_KIND":                "worker",
			"PEBBLE_DEVICE_ID":                "node-rpl",
			"PEBBLE_RIPPLE_ID":                "rpl_123",
			"PEBBLE_RIPPLE_ALIAS":             "builder",
			"PEBBLE_RIPPLE_ROLE":              "worker",
			"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1",
		},
	})

	capH.mu.Lock()
	opts := capH.lastOpts
	capH.mu.Unlock()

	if !opts.SkipWorkspaceWrites {
		t.Fatal("expected SkipWorkspaceWrites=true for remote ripple worker")
	}
	for k, want := range map[string]string{
		"PEBBLE_TASK_KIND":    "worker",
		"PEBBLE_DEVICE_ID":    "node-rpl",
		"PEBBLE_RIPPLE_ID":    "rpl_123",
		"PEBBLE_RIPPLE_ALIAS": "builder",
		"PEBBLE_RIPPLE_ROLE":  "worker",
	} {
		if opts.ExtraEnv[k] != want {
			t.Fatalf("ExtraEnv[%q] = %q, want %q", k, opts.ExtraEnv[k], want)
		}
		if opts.MCPEnv[k] != want {
			t.Fatalf("MCPEnv[%q] = %q, want %q", k, opts.MCPEnv[k], want)
		}
	}
	if opts.ExtraEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] != "1" {
		t.Fatalf("expected CLAUDE_CODE_DISABLE_AUTO_MEMORY=1 in ExtraEnv, got %+v", opts.ExtraEnv)
	}
}

func TestWSNodeIdentityBindingAndCrossNodeSpoofingBlocked(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		tokID := r.Header.Get("X-Test-Token-ID")
		forbidden := map[string]bool{}
		if f := r.Header.Get("X-Test-Forbidden"); f != "" {
			forbidden[f] = true
		}
		reg.ServeWSWithAuth(r.Context(), conn, NodeAuth{
			TokenID:          tokID,
			ForbiddenNodeIDs: forbidden,
		})
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	dialHello := func(tokID, forbidden, nodeID string) (*websocket.Conn, WSHelloAckPayload) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		hdr := http.Header{}
		if tokID != "" {
			hdr.Set("X-Test-Token-ID", tokID)
		}
		if forbidden != "" {
			hdr.Set("X-Test-Forbidden", forbidden)
		}
		c, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr})
		if err != nil {
			t.Fatalf("dial failed: %v", err)
		}
		frame, _ := json.Marshal(WSFrame{
			Type:    FrameHello,
			Payload: mustMarshalJSON(WSHelloPayload{ID: nodeID, Permissions: []string{PermExec, PermAgent}}),
		})
		if err := c.Write(ctx, websocket.MessageText, frame); err != nil {
			t.Fatalf("write hello failed: %v", err)
		}
		_, raw, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("read hello_ack failed: %v", err)
		}
		var resp WSFrame
		_ = json.Unmarshal(raw, &resp)
		var ack WSHelloAckPayload
		_ = json.Unmarshal(resp.Payload, &ack)
		return c, ack
	}

	// Token A claims node-a -> succeeds.
	connA, ackA := dialHello("tok-a", "tok-b", "node-a")
	defer connA.CloseNow()
	if !ackA.OK || ackA.NodeID != "node-a" {
		t.Fatalf("expected tok-a to register node-a, got %+v", ackA)
	}

	// Token B tries to evict/impersonate node-a -> must be rejected.
	connEvict, ackEvict := dialHello("tok-b", "tok-a", "node-a")
	connEvict.CloseNow()
	if ackEvict.OK {
		t.Fatalf("expected tok-b eviction of node-a to fail, got %+v", ackEvict)
	}

	// Token B tries to claim tok-a's reserved ID -> must be rejected.
	connReserved, ackReserved := dialHello("tok-b", "tok-a", "tok-a")
	connReserved.CloseNow()
	if ackReserved.OK {
		t.Fatalf("expected tok-b claiming forbidden node ID to fail, got %+v", ackReserved)
	}

	// Token A tries to switch identity to node-other -> must be rejected.
	connSwitch, ackSwitch := dialHello("tok-a", "tok-b", "node-other")
	connSwitch.CloseNow()
	if ackSwitch.OK {
		t.Fatalf("expected tok-a switching node ID to fail, got %+v", ackSwitch)
	}

	// Token B registers its own node-b -> succeeds.
	connB, ackB := dialHello("tok-b", "tok-a", "node-b")
	defer connB.CloseNow()
	if !ackB.OK || ackB.NodeID != "node-b" {
		t.Fatalf("expected tok-b to register node-b, got %+v", ackB)
	}

	// DeliverFromNode must reject mismatched sender without consuming the pending call.
	callDone := make(chan *Result, 1)
	go func() {
		res, _, err := reg.Call(context.Background(), "node-a", "exec", map[string]string{"command": "echo ok"}, 3*time.Second)
		if err != nil {
			t.Errorf("reg.Call(node-a) failed: %v", err)
			callDone <- nil
			return
		}
		callDone <- res
	}()

	// Read RPC call on connA to obtain its callId.
	rctx, rcancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer rcancel()
	_, rawCmd, err := connA.Read(rctx)
	if err != nil {
		t.Fatalf("connA read rpc_call failed: %v", err)
	}
	var cmdFrame WSFrame
	_ = json.Unmarshal(rawCmd, &cmdFrame)
	var cmd Command
	_ = json.Unmarshal(cmdFrame.Payload, &cmd)

	// Spoofed result from node-b must be rejected and NOT consume the call.
	if reg.DeliverFromNode("node-b", Result{CallID: cmd.CallID, NodeID: "node-a", OK: true, Output: "spoofed"}) {
		t.Fatal("DeliverFromNode accepted spoofed result from node-b")
	}
	// Legitimate result from node-a must still succeed.
	if !reg.DeliverFromNode("node-a", Result{CallID: cmd.CallID, NodeID: "node-a", OK: true, Output: "real"}) {
		t.Fatal("DeliverFromNode failed for legitimate node-a result")
	}
	gotRes := <-callDone
	if gotRes == nil || gotRes.Output != "real" {
		t.Fatalf("unexpected call result: %+v", gotRes)
	}

	// Task ownership check: task on node-a rejects spoofed events/approvals/questions from node-b.
	var gotEvents atomic.Int32
	var gotApprovals atomic.Int32
	var gotQuestions atomic.Int32
	err = reg.StartAgentTask(context.Background(), "node-a", AgentStartRequest{TaskID: "t-owned"}, AgentTaskCallbacks{
		OnEvent: func(AgentEvent) { gotEvents.Add(1) },
		OnApproval: func(context.Context, AgentApprovalRequest) (harness.PermissionResponse, error) {
			gotApprovals.Add(1)
			return harness.PermissionResponse{Decision: "allow_once"}, nil
		},
		OnQuestion: func(context.Context, AgentQuestionRequest) (harness.QuestionResponse, error) {
			gotQuestions.Add(1)
			return harness.QuestionResponse{}, nil
		},
	})
	if err != nil {
		t.Fatalf("StartAgentTask failed: %v", err)
	}

	reg.handleAgentEvent("node-b", AgentEvent{TaskID: "t-owned", Type: AgentEventDone, Text: "hijack"})
	reg.handleAgentApprovalReq("node-b", AgentApprovalRequest{RequestID: "r1", TaskID: "t-owned"})
	reg.handleAgentQuestionReq("node-b", AgentQuestionRequest{RequestID: "q1", TaskID: "t-owned"})

	if gotEvents.Load() != 0 || gotApprovals.Load() != 0 || gotQuestions.Load() != 0 {
		t.Fatalf("cross-node spoofed task callbacks fired: events=%d approvals=%d questions=%d",
			gotEvents.Load(), gotApprovals.Load(), gotQuestions.Load())
	}
}

func TestRequiredPermForCallAndOpenTargetHardening(t *testing.T) {
	t.Parallel()
	if perm, err := RequiredPerm("osascript"); err != nil || perm != PermExec {
		t.Fatalf("RequiredPerm(osascript) = (%q, %v), want (%q, nil)", perm, err, PermExec)
	}
	if perm, err := RequiredPermForCallOnOS("open", json.RawMessage(`{"app":"Calculator"}`), "darwin"); err != nil || perm != PermExec {
		t.Fatalf("bare-app open perm = (%q, %v), want %q", perm, err, PermExec)
	}
	if perm, err := RequiredPermForCallOnOS("open", json.RawMessage(`{"target":"https://example.com"}`), "darwin"); err != nil || perm != PermDesktop {
		t.Fatalf("url open perm = (%q, %v), want %q", perm, err, PermDesktop)
	}
	if perm, err := RequiredPermForCallOnOS("open", json.RawMessage(`{"target":"doc.txt","app":"cmd.exe"}`), "windows"); err != nil || perm != PermExec {
		t.Fatalf("windows app open perm = (%q, %v), want %q", perm, err, PermExec)
	}
	if perm, err := RequiredPermForCallOnOS("open", json.RawMessage(`{"target":"doc.txt","app":"sh"}`), "linux"); err != nil || perm != PermExec {
		t.Fatalf("linux app open perm = (%q, %v), want %q", perm, err, PermExec)
	}

	for _, bad := range []struct{ target, app string }{
		{"https://example.com\ncalc", ""},
		{"-a", ""},
		{"", "-n"},
		{"javascript:alert(1)", ""},
		{"file:///etc/passwd", ""},
	} {
		if err := OpenTarget(context.Background(), bad.target, bad.app, ""); err == nil {
			t.Fatalf("expected OpenTarget(%q, %q) to fail", bad.target, bad.app)
		}
	}
}

func mustMarshalJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

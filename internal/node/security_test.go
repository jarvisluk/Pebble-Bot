package node

import (
	"bot-hub/internal/harness"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

	connA, ackA := dialHello("tok-a", "tok-b", "node-a")
	defer connA.CloseNow()
	if !ackA.OK || ackA.NodeID != "node-a" {
		t.Fatalf("expected tok-a to register node-a, got %+v", ackA)
	}

	connEvict, ackEvict := dialHello("tok-b", "tok-a", "node-a")
	connEvict.CloseNow()
	if ackEvict.OK {
		t.Fatalf("expected tok-b eviction of node-a to fail, got %+v", ackEvict)
	}

	connReserved, ackReserved := dialHello("tok-b", "tok-a", "tok-a")
	connReserved.CloseNow()
	if ackReserved.OK {
		t.Fatalf("expected tok-b claiming forbidden node ID to fail, got %+v", ackReserved)
	}

	connSwitch, ackSwitch := dialHello("tok-a", "tok-b", "node-other")
	connSwitch.CloseNow()
	if ackSwitch.OK {
		t.Fatalf("expected tok-a switching node ID to fail, got %+v", ackSwitch)
	}

	connB, ackB := dialHello("tok-b", "tok-a", "node-b")
	defer connB.CloseNow()
	if !ackB.OK || ackB.NodeID != "node-b" {
		t.Fatalf("expected tok-b to register node-b, got %+v", ackB)
	}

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

	if reg.DeliverFromNode("node-b", Result{CallID: cmd.CallID, NodeID: "node-a", OK: true, Output: "spoofed"}) {
		t.Fatal("DeliverFromNode accepted spoofed result from node-b")
	}
	if !reg.DeliverFromNode("node-a", Result{CallID: cmd.CallID, NodeID: "node-a", OK: true, Output: "real"}) {
		t.Fatal("DeliverFromNode failed for legitimate node-a result")
	}
	gotRes := <-callDone
	if gotRes == nil || gotRes.Output != "real" {
		t.Fatalf("unexpected call result: %+v", gotRes)
	}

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

func TestNodeExecAndFileWorkspaceJailing(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	wsDir := filepath.Join(base, "ws")
	outsideDir := filepath.Join(base, "outside")
	prefixTrickDir := filepath.Join(base, "ws-evil")
	for _, d := range []string{wsDir, outsideDir, prefixTrickDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	outsideSecret := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	prefixFile := filepath.Join(prefixTrickDir, "leak.txt")
	if err := os.WriteFile(prefixFile, []byte("prefix-leak"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Symlinks inside wsDir pointing outside: file, dir, and dangling target.
	symFile := filepath.Join(wsDir, "link-secret.txt")
	if err := os.Symlink(outsideSecret, symFile); err != nil {
		t.Fatal(err)
	}
	symDir := filepath.Join(wsDir, "link-outside")
	if err := os.Symlink(outsideDir, symDir); err != nil {
		t.Fatal(err)
	}
	danglingTarget := filepath.Join(outsideDir, "dangling-write.txt")
	symDangling := filepath.Join(wsDir, "link-dangling.txt")
	if err := os.Symlink(danglingTarget, symDangling); err != nil {
		t.Fatal(err)
	}

	jailed := NewAgent(AgentOptions{
		NodeID:      "jailed-node",
		Permissions: []string{PermFiles, PermExec},
		Workspaces:  []NodeWorkspace{{ID: "main", Name: "Main", Path: wsDir}},
		Enabled:     false,
	})
	defer jailed.Close()

	// 1. Authorized workspace operations succeed.
	insideFile := filepath.Join(wsDir, "sub", "ok.txt")
	if res := jailed.fileWrite(mustMarshalJSON(map[string]any{"path": insideFile, "content": "hello"})); !res.OK {
		t.Fatalf("fileWrite inside workspace failed: %+v", res)
	}
	if res := jailed.fileRead(mustMarshalJSON(map[string]any{"path": insideFile})); !res.OK || res.Output != "hello" {
		t.Fatalf("fileRead inside workspace failed: %+v", res)
	}
	if res := jailed.fileList(mustMarshalJSON(map[string]any{"path": wsDir})); !res.OK || !strings.Contains(res.Output, "sub") {
		t.Fatalf("fileList inside workspace failed: %+v", res)
	}
	if res := jailed.execShell(context.Background(), mustMarshalJSON(map[string]any{"command": "pwd", "cwd": wsDir})); !res.OK || res.ExitCode != 0 {
		t.Fatalf("execShell inside workspace failed: %+v", res)
	}
	// Empty cwd defaults cleanly into the authorized workspace.
	if res := jailed.execShell(context.Background(), mustMarshalJSON(map[string]any{"command": "echo ok"})); !res.OK || !strings.Contains(res.Output, "ok") {
		t.Fatalf("execShell with empty cwd failed: %+v", res)
	}

	// 2. Agent scratch temp dir operations succeed.
	scratchParent, err := nodeScratchParentDir("test-jail")
	if err != nil {
		t.Fatal(err)
	}
	scratchDir, err := os.MkdirTemp(scratchParent, "case-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(scratchDir) })
	scratchFile := filepath.Join(scratchDir, "note.txt")
	if res := jailed.fileWrite(mustMarshalJSON(map[string]any{"path": scratchFile, "content": "scratch"})); !res.OK {
		t.Fatalf("fileWrite in scratch dir failed: %+v", res)
	}
	if res := jailed.fileRead(mustMarshalJSON(map[string]any{"path": scratchFile})); !res.OK || res.Output != "scratch" {
		t.Fatalf("fileRead in scratch dir failed: %+v", res)
	}
	if res := jailed.execShell(context.Background(), mustMarshalJSON(map[string]any{"command": "pwd", "cwd": scratchDir})); !res.OK || res.ExitCode != 0 {
		t.Fatalf("execShell in scratch dir failed: %+v", res)
	}

	// 3. Paths outside authorized workspaces (absolute, .., prefix trick, symlinks, dangling symlinks) are rejected.
	blockedReadPaths := []string{
		outsideSecret,
		filepath.Join(wsDir, "..", "outside", "secret.txt"),
		prefixFile,
		symFile,
		filepath.Join(symDir, "secret.txt"),
	}
	for _, p := range blockedReadPaths {
		res := jailed.fileRead(mustMarshalJSON(map[string]any{"path": p}))
		if res.OK || !strings.Contains(res.Error, "outside authorized workspaces") {
			t.Fatalf("fileRead(%q) expected workspace jail rejection, got %+v", p, res)
		}
	}

	blockedListPaths := []string{
		outsideDir,
		filepath.Join(wsDir, "..", "outside"),
		prefixTrickDir,
		symDir,
	}
	for _, p := range blockedListPaths {
		res := jailed.fileList(mustMarshalJSON(map[string]any{"path": p}))
		if res.OK || !strings.Contains(res.Error, "outside authorized workspaces") {
			t.Fatalf("fileList(%q) expected workspace jail rejection, got %+v", p, res)
		}
	}

	blockedWritePaths := []string{
		filepath.Join(outsideDir, "new-dir", "pwn.txt"),
		filepath.Join(wsDir, "..", "outside", "pwn2.txt"),
		filepath.Join(prefixTrickDir, "pwn3.txt"),
		filepath.Join(symDir, "pwn4.txt"),
		symDangling,
	}
	for _, p := range blockedWritePaths {
		res := jailed.fileWrite(mustMarshalJSON(map[string]any{"path": p, "content": "evil"}))
		if res.OK || !strings.Contains(res.Error, "outside authorized workspaces") {
			t.Fatalf("fileWrite(%q) expected workspace jail rejection, got %+v", p, res)
		}
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "new-dir")); !os.IsNotExist(err) {
		t.Fatalf("blocked fileWrite created directory outside workspace: err=%v", err)
	}
	if _, err := os.Stat(danglingTarget); !os.IsNotExist(err) {
		t.Fatalf("blocked dangling symlink fileWrite created target outside workspace: err=%v", err)
	}

	for _, badCwd := range []string{outsideDir, filepath.Join(wsDir, "..", "outside"), prefixTrickDir, symDir} {
		res := jailed.execShell(context.Background(), mustMarshalJSON(map[string]any{"command": "pwd", "cwd": badCwd}))
		if res.OK || !strings.Contains(res.Error, "outside authorized workspaces") {
			t.Fatalf("execShell(cwd=%q) expected workspace jail rejection, got %+v", badCwd, res)
		}
	}

	// 4. Backward compatibility: node without configured Workspaces remains unrestricted.
	unrestricted := NewAgent(AgentOptions{
		NodeID:      "legacy-node",
		Permissions: []string{PermFiles, PermExec},
		Enabled:     false,
	})
	defer unrestricted.Close()

	if res := unrestricted.fileRead(mustMarshalJSON(map[string]any{"path": outsideSecret})); !res.OK || res.Output != "top-secret" {
		t.Fatalf("unrestricted node fileRead failed: %+v", res)
	}
	if res := unrestricted.execShell(context.Background(), mustMarshalJSON(map[string]any{"command": "pwd", "cwd": outsideDir})); !res.OK || res.ExitCode != 0 {
		t.Fatalf("unrestricted node execShell failed: %+v", res)
	}
}

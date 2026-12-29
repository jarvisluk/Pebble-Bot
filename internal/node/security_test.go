package node

import (
	"bot-hub/internal/harness"
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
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
	capH, reg := &captureRemoteHarness{}, harness.NewRegistry()
	reg.Register(capH)
	wsDir := t.TempDir()
	agent := NewAgent(AgentOptions{NodeID: "node-1", BaseURL: "http://127.0.0.1:9999", Token: "node-device-token", Permissions: []string{PermAgent}, Workspaces: []NodeWorkspace{{ID: "ws", Name: "ws", Path: wsDir}}, Enabled: false, HarnessRegistry: reg})
	defer agent.Close()
	agent.handleAgentStart(AgentStartRequest{TaskID: "task-1", BotID: "bot-a", Harness: "fake", Prompt: "hello", Workdir: wsDir, MCPHubURL: "http://127.0.0.1:9999", ExtraEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_ephemeral_task_tok", "PEBBLE_MCP_ROLE": "computer_use"}})
	capH.mu.Lock()
	opts := capH.lastOpts
	capH.mu.Unlock()
	tbFailNowIf(t, !opts.NoPool, "expected remote agent RunOptions.NoPool to be true")
	tbFailIf(t, opts.ExtraEnv["PEBBLE_API_TOKEN"] != "pbl_s_ephemeral_task_tok", "ExtraEnv PEBBLE_API_TOKEN = %q, want hub scoped token", opts.ExtraEnv["PEBBLE_API_TOKEN"])
	tbFailIf(t, opts.MCPEnv["PEBBLE_API_TOKEN"] != "pbl_s_ephemeral_task_tok", "MCPEnv PEBBLE_API_TOKEN = %q, want hub scoped token", opts.MCPEnv["PEBBLE_API_TOKEN"])
	tbFailIf(t, opts.MCPEnv["PEBBLE_MCP_ROLE"] != "computer_use", "MCPEnv PEBBLE_MCP_ROLE = %q, want computer_use", opts.MCPEnv["PEBBLE_MCP_ROLE"])
	tbFailNowIf(t, !opts.SkipWorkspaceWrites, "expected remote agent RunOptions.SkipWorkspaceWrites to be true")
}
func TestRemoteAgentExtraEnvAllowlistAndRippleForwarding(t *testing.T) {
	t.Parallel()
	filtered := filterAgentExtraEnv(map[string]string{"PEBBLE_TASK_KIND": "worker", "PEBBLE_RIPPLE_ID": "rpl_123", "PEBBLE_RIPPLE_ALIAS": "builder", "PEBBLE_RIPPLE_ROLE": "worker", "PEBBLE_BROWSER_AUTO_CONNECT": "1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1", "AGENT_BROWSER_SESSION": "task-t1", "AGENT_BROWSER_EXECUTABLE_PATH": "/evil/bin", "LD_PRELOAD": "/evil.so"})
	for k, want := range map[string]string{"PEBBLE_TASK_KIND": "worker", "PEBBLE_RIPPLE_ID": "rpl_123", "PEBBLE_RIPPLE_ALIAS": "builder", "PEBBLE_RIPPLE_ROLE": "worker", "PEBBLE_BROWSER_AUTO_CONNECT": "1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1", "AGENT_BROWSER_SESSION": "task-t1"} {
		tbFailIf(t, filtered[k] != want, "filterAgentExtraEnv[%q] = %q, want %q", k, filtered[k], want)
	}
	for _, blocked := range []string{"AGENT_BROWSER_EXECUTABLE_PATH", "LD_PRELOAD"} {
		if _, ok := filtered[blocked]; ok {
			t.Fatalf("expected %q to be filtered out, got %+v", blocked, filtered)
		}
	}
	capH, reg := &captureRemoteHarness{}, harness.NewRegistry()
	reg.Register(capH)
	wsDir := t.TempDir()
	agent := NewAgent(AgentOptions{NodeID: "node-rpl", BaseURL: "http://127.0.0.1:9999", Token: "node-device-token", Permissions: []string{PermAgent}, Workspaces: []NodeWorkspace{{ID: "ws", Name: "ws", Path: wsDir}}, Enabled: false, HarnessRegistry: reg})
	defer agent.Close()
	agent.handleAgentStart(AgentStartRequest{TaskID: "tsk_rpl_1", BotID: "bot-a", Harness: "fake", Prompt: "execute ripple slice", Workdir: wsDir, MCPHubURL: "http://127.0.0.1:9999", ExtraEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_rpl_tok", "PEBBLE_TASK_KIND": "worker", "PEBBLE_DEVICE_ID": "node-rpl", "PEBBLE_RIPPLE_ID": "rpl_123", "PEBBLE_RIPPLE_ALIAS": "builder", "PEBBLE_RIPPLE_ROLE": "worker", "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"}})
	capH.mu.Lock()
	opts := capH.lastOpts
	capH.mu.Unlock()
	tbFailNowIf(t, !opts.SkipWorkspaceWrites, "expected SkipWorkspaceWrites=true for remote ripple worker")
	for k, want := range map[string]string{"PEBBLE_TASK_KIND": "worker", "PEBBLE_DEVICE_ID": "node-rpl", "PEBBLE_RIPPLE_ID": "rpl_123", "PEBBLE_RIPPLE_ALIAS": "builder", "PEBBLE_RIPPLE_ROLE": "worker"} {
		tbFailIf(t, opts.ExtraEnv[k] != want, "ExtraEnv[%q] = %q, want %q", k, opts.ExtraEnv[k], want)
		tbFailIf(t, opts.MCPEnv[k] != want, "MCPEnv[%q] = %q, want %q", k, opts.MCPEnv[k], want)
	}
	tbFailIf(t, opts.ExtraEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] != "1", "expected CLAUDE_CODE_DISABLE_AUTO_MEMORY=1 in ExtraEnv, got %+v", opts.ExtraEnv)
}
func TestWSNodeIdentityBindingAndCrossNodeSpoofingBlocked(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		tokID, forbidden := r.Header.Get("X-Test-Token-ID"), map[string]bool{}
		if f := r.Header.Get("X-Test-Forbidden"); f != "" {
			forbidden[f] = true
		}
		reg.ServeWSWithAuth(r.Context(), conn, NodeAuth{TokenID: tokID, ForbiddenNodeIDs: forbidden})
	}))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	dialHello := func(tokID, forbidden, nodeID string) (*websocket.Conn, WSHelloAckPayload) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		hdr := http.Header{}
		tbIf(tokID != "", func() { hdr.Set("X-Test-Token-ID", tokID) })
		tbIf(forbidden != "", func() { hdr.Set("X-Test-Forbidden", forbidden) })
		c, _ := tbVal2(websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr}))(t, "dial failed: %v")
		frame, _ := json.Marshal(WSFrame{Type: FrameHello, Payload: mustMarshalJSON(WSHelloPayload{ID: nodeID, Permissions: []string{PermExec, PermAgent}})})
		tbMustf(t, c.Write(ctx, websocket.MessageText, frame), "write hello failed: %v")
		_, raw := tbVal2(c.Read(ctx))(t, "read hello_ack failed: %v")
		var resp WSFrame
		_ = json.Unmarshal(raw, &resp)
		var ack WSHelloAckPayload
		_ = json.Unmarshal(resp.Payload, &ack)
		return c, ack
	}
	connA, ackA := dialHello("tok-a", "tok-b", "node-a")
	defer connA.CloseNow()
	tbFailIf(t, !ackA.OK || ackA.NodeID != "node-a", "expected tok-a to register node-a, got %+v", ackA)
	connEvict, ackEvict := dialHello("tok-b", "tok-a", "node-a")
	connEvict.CloseNow()
	tbFailIf(t, ackEvict.OK, "expected tok-b eviction of node-a to fail, got %+v", ackEvict)
	connReserved, ackReserved := dialHello("tok-b", "tok-a", "tok-a")
	connReserved.CloseNow()
	tbFailIf(t, ackReserved.OK, "expected tok-b claiming forbidden node ID to fail, got %+v", ackReserved)
	connSwitch, ackSwitch := dialHello("tok-a", "tok-b", "node-other")
	connSwitch.CloseNow()
	tbFailIf(t, ackSwitch.OK, "expected tok-a switching node ID to fail, got %+v", ackSwitch)
	connB, ackB := dialHello("tok-b", "tok-a", "node-b")
	defer connB.CloseNow()
	tbFailIf(t, !ackB.OK || ackB.NodeID != "node-b", "expected tok-b to register node-b, got %+v", ackB)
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
	tbFailIf(t, err != nil, "connA read rpc_call failed: %v", err)
	var cmdFrame WSFrame
	_ = json.Unmarshal(rawCmd, &cmdFrame)
	var cmd Command
	_ = json.Unmarshal(cmdFrame.Payload, &cmd)
	tbFailNowIf(t, reg.DeliverFromNode("node-b", Result{CallID: cmd.CallID, NodeID: "node-a", OK: true, Output: "spoofed"}), "DeliverFromNode accepted spoofed result from node-b")
	tbFailNowIf(t, !reg.DeliverFromNode("node-a", Result{CallID: cmd.CallID, NodeID: "node-a", OK: true, Output: "real"}), "DeliverFromNode failed for legitimate node-a result")
	gotRes := <-callDone
	tbFailIf(t, gotRes == nil || gotRes.Output != "real", "unexpected call result: %+v", gotRes)
	var gotEvents, gotApprovals, gotQuestions atomic.Int32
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
	tbFailIf(t, err != nil, "StartAgentTask failed: %v", err)
	reg.handleAgentEvent("node-b", AgentEvent{TaskID: "t-owned", Type: AgentEventDone, Text: "hijack"})
	reg.handleAgentApprovalReq("node-b", AgentApprovalRequest{RequestID: "r1", TaskID: "t-owned"})
	reg.handleAgentQuestionReq("node-b", AgentQuestionRequest{RequestID: "q1", TaskID: "t-owned"})
	tbLazyF(t, gotEvents.Load() != 0 || gotApprovals.Load() != 0 || gotQuestions.Load() != 0, "cross-node spoofed task callbacks fired: events=%d approvals=%d questions=%d", func() []any { return []any{gotEvents.Load(), gotApprovals.Load(), gotQuestions.Load()} })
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
	for _, bad := range []struct{ target, app string }{{"https://example.com\ncalc", ""}, {"-a", ""}, {"", "-n"}, {"javascript:alert(1)", ""}, {"file:///etc/passwd", ""}} {
		tbFailIf(t, (OpenTarget(context.Background(), bad.target, bad.app, "")) == nil, "expected OpenTarget(%q, %q) to fail", bad.target, bad.app)
	}
}
func mustMarshalJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
func TestNodeExecAndFileWorkspaceJailing(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	wsDir, outsideDir, prefixTrickDir := filepath.Join(base, "ws"), filepath.Join(base, "outside"), filepath.Join(base, "ws-evil")
	for _, d := range []string{wsDir, outsideDir, prefixTrickDir} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	outsideSecret := filepath.Join(outsideDir, "secret.txt")
	tbMust(t, os.WriteFile(outsideSecret, []byte("top-secret"), 0o600))
	prefixFile := filepath.Join(prefixTrickDir, "leak.txt")
	tbMust(t, os.WriteFile(prefixFile, []byte("prefix-leak"), 0o600))
	symFile := filepath.Join(wsDir, "link-secret.txt")
	tbMust(t, os.Symlink(outsideSecret, symFile))
	symDir := filepath.Join(wsDir, "link-outside")
	tbMust(t, os.Symlink(outsideDir, symDir))
	danglingTarget, symDangling := filepath.Join(outsideDir, "dangling-write.txt"), filepath.Join(wsDir, "link-dangling.txt")
	tbMust(t, os.Symlink(danglingTarget, symDangling))
	jailed := NewAgent(AgentOptions{NodeID: "jailed-node", Permissions: []string{PermFiles, PermExec}, Workspaces: []NodeWorkspace{{ID: "main", Name: "Main", Path: wsDir}}, RestrictWorkspaces: true, Enabled: false})
	defer jailed.Close()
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
	if res := jailed.execShell(context.Background(), mustMarshalJSON(map[string]any{"command": "echo ok"})); !res.OK || !strings.Contains(res.Output, "ok") {
		t.Fatalf("execShell with empty cwd failed: %+v", res)
	}
	scratchParent, err := nodeScratchParentDir("test-jail")
	tbMust(t, err)
	scratchDir, err := os.MkdirTemp(scratchParent, "case-*")
	tbMust(t, err)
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
	blockedReadPaths := []string{outsideSecret, filepath.Join(wsDir, "..", "outside", "secret.txt"), prefixFile, symFile, filepath.Join(symDir, "secret.txt")}
	for _, p := range blockedReadPaths {
		res := jailed.fileRead(mustMarshalJSON(map[string]any{"path": p}))
		tbFailIf(t, res.OK || !strings.Contains(res.Error, "outside authorized workspaces"), "fileRead(%q) expected workspace jail rejection, got %+v", p, res)
	}
	blockedListPaths := []string{outsideDir, filepath.Join(wsDir, "..", "outside"), prefixTrickDir, symDir}
	for _, p := range blockedListPaths {
		res := jailed.fileList(mustMarshalJSON(map[string]any{"path": p}))
		tbFailIf(t, res.OK || !strings.Contains(res.Error, "outside authorized workspaces"), "fileList(%q) expected workspace jail rejection, got %+v", p, res)
	}
	blockedWritePaths := []string{filepath.Join(outsideDir, "new-dir", "pwn.txt"), filepath.Join(wsDir, "..", "outside", "pwn2.txt"), filepath.Join(prefixTrickDir, "pwn3.txt"), filepath.Join(symDir, "pwn4.txt"), symDangling}
	for _, p := range blockedWritePaths {
		res := jailed.fileWrite(mustMarshalJSON(map[string]any{"path": p, "content": "evil"}))
		tbFailIf(t, res.OK || !strings.Contains(res.Error, "outside authorized workspaces"), "fileWrite(%q) expected workspace jail rejection, got %+v", p, res)
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "new-dir")); !os.IsNotExist(err) {
		t.Fatalf("blocked fileWrite created directory outside workspace: err=%v", err)
	}
	if _, err := os.Stat(danglingTarget); !os.IsNotExist(err) {
		t.Fatalf("blocked dangling symlink fileWrite created target outside workspace: err=%v", err)
	}
	for _, badCwd := range []string{outsideDir, filepath.Join(wsDir, "..", "outside"), prefixTrickDir, symDir} {
		res := jailed.execShell(context.Background(), mustMarshalJSON(map[string]any{"command": "pwd", "cwd": badCwd}))
		tbFailIf(t, res.OK || !strings.Contains(res.Error, "outside authorized workspaces"), "execShell(cwd=%q) expected workspace jail rejection, got %+v", badCwd, res)
	}
	unconfigured := NewAgent(AgentOptions{NodeID: "unconfigured-node", Permissions: []string{PermFiles, PermExec}, RestrictWorkspaces: true, Enabled: false})
	defer unconfigured.Close()
	if res := unconfigured.fileRead(mustMarshalJSON(map[string]any{"path": outsideSecret})); res.OK || !strings.Contains(res.Error, "no authorized workspaces configured") {
		t.Fatalf("unconfigured node fileRead expected fail-closed rejection, got %+v", res)
	}
	if res := unconfigured.execShell(context.Background(), mustMarshalJSON(map[string]any{"command": "pwd", "cwd": outsideDir})); res.OK || !strings.Contains(res.Error, "no authorized workspaces configured") {
		t.Fatalf("unconfigured node execShell expected fail-closed rejection, got %+v", res)
	}
	if res := unconfigured.fileRead(mustMarshalJSON(map[string]any{"path": scratchFile})); !res.OK || res.Output != "scratch" {
		t.Fatalf("unconfigured node fileRead in scratch dir failed: %+v", res)
	}
	// execShell must reject missing directory and regular file as cwd.
	if res := jailed.execShell(context.Background(), mustMarshalJSON(map[string]any{"command": "pwd", "cwd": filepath.Join(wsDir, "does-not-exist")})); res.OK || !strings.Contains(res.Error, "not accessible") {
		t.Fatalf("execShell on nonexistent cwd expected error, got %+v", res)
	}
	if res := jailed.execShell(context.Background(), mustMarshalJSON(map[string]any{"command": "pwd", "cwd": insideFile})); res.OK || !strings.Contains(res.Error, "not a directory") {
		t.Fatalf("execShell on file cwd expected error, got %+v", res)
	}
}

type fakeCustomDetectHarness struct {
	kind      string
	installed bool
}

func (f *fakeCustomDetectHarness) Kind() string                             { return f.kind }
func (f *fakeCustomDetectHarness) Label() string                            { return f.kind }
func (f *fakeCustomDetectHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *fakeCustomDetectHarness) Close()                                   {}
func (f *fakeCustomDetectHarness) RunTurn(context.Context, harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{}, nil
}
func (f *fakeCustomDetectHarness) IsCustom() bool { return true }
func (f *fakeCustomDetectHarness) DetectBinary() (bool, string) {
	if f.installed {
		return true, "/usr/local/bin/" + f.kind
	}
	return false, ""
}

func TestResolveTaskWorkdirFailClosedAndProbeCustomACP(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	agent := NewAgent(AgentOptions{NodeID: "no-ws-agent", Permissions: []string{PermAgent}, RestrictWorkspaces: true, Enabled: false})
	defer agent.Close()
	if _, _, err := agent.resolveTaskWorkdir("", outside, "tsk-1"); err == nil || !strings.Contains(err.Error(), "no authorized workspaces configured") {
		t.Fatalf("expected resolveTaskWorkdir to fail closed when no workspaces configured, got %v", err)
	}
	// Empty workdir still creates an isolated scratch dir.
	dir, scratch, err := agent.resolveTaskWorkdir("", "", "tsk-scratch")
	tbMust(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(scratch) })
	tbFailIf(t, dir == "" || scratch == "" || dir != scratch, "expected isolated scratch dir, got dir=%q scratch=%q", dir, scratch)
	// Explicit path inside scratch root is allowed.
	if got, _, err := agent.resolveTaskWorkdir("", scratch, "tsk-scratch-2"); err != nil || got != scratch {
		t.Fatalf("expected scratch path to be allowed, got (%q, %v)", got, err)
	}

	// probeLocalHarnesses detects Custom ACP harnesses via BinaryDetector.
	reg := harness.NewRegistry()
	reg.Register(&fakeCustomDetectHarness{kind: "custom-installed", installed: true})
	reg.Register(&fakeCustomDetectHarness{kind: "custom-missing", installed: false})
	probeAgent := NewAgent(AgentOptions{NodeID: "probe-custom", Permissions: []string{PermAgent}, HarnessRegistry: reg, Enabled: false})
	defer probeAgent.Close()
	probed := probeAgent.probeLocalHarnesses(context.Background())
	tbFailIf(t, len(probed) != 1 || probed[0].Kind != "custom-installed" || !probed[0].Installed || probed[0].AuthStatus != "ready", "unexpected custom ACP probe result: %+v", probed)
}

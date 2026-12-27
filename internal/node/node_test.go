package node

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRegistryAndAgentEndToEnd(t *testing.T) {
	t.Parallel()
	var changes atomic.Int32
	reg, mux := NewRegistry(func() { changes.Add(1) }), http.NewServeMux()
	mux.HandleFunc("POST /api/nodes/poll", func(w http.ResponseWriter, r *http.Request) {
		var req PollRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		cmd, err := reg.Poll(r.Context(), req, 5*time.Second)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if cmd == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(cmd)
	})
	mux.HandleFunc("POST /api/nodes/result", func(w http.ResponseWriter, r *http.Request) {
		var res Result
		if err := json.NewDecoder(r.Body).Decode(&res); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reg.Deliver(res)
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /api/nodes/disconnect", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		reg.Disconnect(req.ID)
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	dir := t.TempDir()
	agent := NewAgent(AgentOptions{NodeID: "macbook", Name: "MacBook Pro", BaseURL: srv.URL, Permissions: []string{PermFiles, PermExec}, Workspaces: []NodeWorkspace{{ID: "ws-main", Name: "Main", Path: dir}}, Enabled: true})
	defer agent.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if list := reg.List(); len(list) == 1 && list[0].Connected {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	list := reg.List()
	tbFailIf(t, len(list) != 1 || !list[0].Connected, "expected 1 connected node, got %+v", list)
	tbFailIf(t, list[0].ProtocolVersion != protocol.CurrentProtocol || !list[0].HasCapability(protocol.CapNodeExecEnv) || !list[0].HasCapability(protocol.CapNodeDesktopPermissions), "expected current protocol & capabilities on node, got %+v", list[0])
	for _, act := range []string{"desktop_permissions", "desktop_permission_request"} {
		if perm, err := RequiredPerm(act); err != nil || perm != PermDesktop {
			t.Fatalf("RequiredPerm(%q) = (%q, %v), want (%q, nil)", act, perm, err, PermDesktop)
		}
	}
	res, resolvedID, err := reg.Call(context.Background(), "", "exec", map[string]string{"command": "echo hello-node"}, 10*time.Second)
	tbFailIf(t, err != nil, "exec failed: %v", err)
	tbFailIf(t, resolvedID != "macbook" || !res.OK || !strings.Contains(res.Output, "hello-node"), "unexpected exec result: resolved=%q res=%+v", resolvedID, res)
	fp := filepath.Join(dir, "sub", "note.txt")
	res, _, err = reg.Call(context.Background(), "", "file_write", map[string]any{"path": fp, "content": "alpha"}, 10*time.Second)
	tbFailIf(t, err != nil || !res.OK, "file_write failed: err=%v res=%+v", err, res)
	res, _, err = reg.Call(context.Background(), "", "file_read", map[string]any{"path": fp}, 10*time.Second)
	tbFailIf(t, err != nil || !res.OK || res.Output != "alpha", "file_read failed: err=%v res=%+v", err, res)
	res, _, err = reg.Call(context.Background(), "", "file_list", map[string]any{"path": filepath.Dir(fp)}, 10*time.Second)
	tbFailIf(t, err != nil || !res.OK || !strings.Contains(res.Output, "note.txt"), "file_list failed: err=%v res=%+v", err, res)
	agent.Configure(true, "MacBook Pro", []string{PermFiles})
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if list = reg.List(); len(list) == 1 && len(list[0].Permissions) == 1 && list[0].Permissions[0] == PermFiles {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	tbFailIf(t, tbDrop2(reg.Call(context.Background(), "macbook", "exec", map[string]string{"command": "pwd"}, 5*time.Second)) == nil, "expected permission denial after removing PermExec")
	agent.Configure(false, "", nil)
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if list = reg.List(); len(list) == 1 && !list[0].Connected {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	tbFailIf(t, list[0].Connected, "expected node disconnected after Configure(false)")
	tbMustf(t, tbDrop1(os.Stat(fp)), "written file missing: %v")
	tbFailIf(t, changes.Load() == 0, "expected onChange callback to fire")
}

type fakeRemoteHarness struct {
	kind     string
	caps     harness.PermissionCapabilities
	fn       func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
	mu       sync.Mutex
	lastOpts harness.RunOptions
}

func (f *fakeRemoteHarness) Kind() string                                           { return f.kind }
func (f *fakeRemoteHarness) Label() string                                          { return "Fake " + f.kind }
func (f *fakeRemoteHarness) PermissionCapabilities() harness.PermissionCapabilities { return f.caps }
func (f *fakeRemoteHarness) Models(context.Context) ([]string, error)               { return []string{"fake-1"}, nil }
func (f *fakeRemoteHarness) Close()                                                 {}
func (f *fakeRemoteHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	f.lastOpts = opts
	f.mu.Unlock()
	if f.fn != nil {
		return f.fn(ctx, opts)
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess-default", Text: "ok"}, nil
}
func newWSTestServer(t *testing.T, reg *Registry) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/nodes/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		reg.ServeWS(r.Context(), conn)
	})
	mux.HandleFunc("POST /api/nodes/disconnect", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		reg.Disconnect(req.ID)
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}
func waitForNodeCondition(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", msg)
}
func TestIntersectPermissionMode(t *testing.T) {
	t.Parallel()
	cases := []struct {
		req, ceil, want string
	}{{"auto", "auto", "auto"}, {"auto", "ask", "ask"}, {"auto", "plan", "plan"}, {"ask", "auto", "ask"}, {"ask", "plan", "plan"}, {"plan", "auto", "plan"}, {"plan", "ask", "plan"}, {"auto", "edit", "ask"}, {"edit", "auto", "ask"}, {"edit", "ask", "ask"}, {"ask", "edit", "ask"}, {"edit", "edit", "ask"}, {"edit", "plan", "plan"}, {"plan", "edit", "plan"}, {"", "ask", "ask"}, {"", "edit", "ask"}, {"auto", "", "auto"}, {"auto", "invalid", "plan"}, {"invalid", "auto", "ask"}}
	for _, tc := range cases {
		if got := IntersectPermissionMode(tc.req, tc.ceil); got != tc.want {
			t.Errorf("IntersectPermissionMode(%q, %q) = %q, want %q", tc.req, tc.ceil, got, tc.want)
		}
	}
}
func TestWSHandshakeStreamingApprovalsAndCancel(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	srv, wsRoot := newWSTestServer(t, reg), t.TempDir()
	tbMust(t, os.MkdirAll(filepath.Join(wsRoot, ".git"), 0o755))
	subDir := filepath.Join(wsRoot, "sub")
	tbMust(t, os.MkdirAll(subDir, 0o755))
	var turnCount atomic.Int32
	var secondTurnSession string
	fake := &fakeRemoteHarness{
		kind: "opencode", caps: harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}, InteractiveApproval: true, SupportsAllowAlways: true},
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := turnCount.Add(1)
			if n == 1 {
				tbIf(opts.OnText != nil, func() { opts.OnText("hello ") })
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read_file") })
				permResp, err := opts.OnPermission(ctx, harness.PermissionRequest{ID: "p1", ToolName: "bash", Kind: "shell", Summary: "run echo"})
				if err != nil {
					return nil, err
				}
				qResp, err := opts.OnQuestion(ctx, harness.QuestionRequest{ID: "q1", Title: "Pick one", Fields: []harness.QuestionField{{Key: "env", Title: "Env", Type: "text"}}})
				if err != nil {
					return nil, err
				}
				tbIf(opts.OnText != nil, func() { opts.OnText(permResp.Decision + ":" + qResp.Answers["env"].(string)) })
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "remote-sess-1", Text: "hello " + permResp.Decision + ":" + qResp.Answers["env"].(string), Tools: []string{"read_file"}}, nil
			}
			if n == 2 {
				secondTurnSession = opts.SessionID
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: opts.SessionID, Text: "follow-up:" + opts.Prompt}, nil
			}
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	hreg := harness.NewRegistry()
	hreg.Register(fake)
	agent := NewAgent(AgentOptions{NodeID: "studio-1", Name: "Mac Studio", BaseURL: srv.URL, Token: "node-tok", Permissions: []string{PermFiles, PermExec, PermAgent}, Enabled: true, Workspaces: []NodeWorkspace{{ID: "repo", Name: "Repo", Path: wsRoot}}, MaxPermissionMode: config.PermissionModeAsk, HarnessRegistry: hreg})
	defer agent.Close()
	waitForNodeCondition(t, 5*time.Second, func() bool {
		info, ok := reg.Get("studio-1")
		return ok && info.Connected && info.Transport == "ws"
	}, "ws node registration")
	info, _ := reg.Get("studio-1")
	tbLazyF(t, !info.HasCapability(protocol.CapNodeWS) || !info.HasCapability(protocol.CapNodeAgentExec) || !info.HasCapability(protocol.CapNodeWorkspaces), "missing expected WS/agent/workspace capabilities: %+v", func() []any { return []any{info.Capabilities} })
	tbFailIf(t, info.MaxPermissionMode != config.PermissionModeAsk, "MaxPermissionMode = %q, want ask", info.MaxPermissionMode)
	tbLazyF(t, len(info.Harnesses) != 1 || info.Harnesses[0].Kind != "opencode" || !info.Harnesses[0].Installed, "unexpected advertised harnesses: %+v", func() []any { return []any{info.Harnesses} })
	tbLazyF(t, len(info.Workspaces) != 1 || info.Workspaces[0].ID != "repo" || !info.Workspaces[0].IsGit, "unexpected advertised workspaces: %+v", func() []any { return []any{info.Workspaces} })
	rpcRes, _, err := reg.Call(context.Background(), "studio-1", "exec", map[string]string{"command": "echo ws-rpc"}, 5*time.Second)
	tbFailIf(t, err != nil || !rpcRes.OK || !strings.Contains(rpcRes.Output, "ws-rpc"), "WS rpc_call failed: err=%v res=%+v", err, rpcRes)
	var evMu sync.Mutex
	var events []AgentEvent
	var doneCh = make(chan AgentEvent, 1)
	err = reg.StartAgentTask(context.Background(), "studio-1", AgentStartRequest{TaskID: "task-1", BotID: "coder", BotName: "Coder", Harness: "opencode", PermissionMode: config.PermissionModeAuto, WorkspaceID: "repo", Workdir: "sub", Prompt: "inspect repo", ContextSummary: "Parent summary", ContextFiles: []AgentContextFile{{Path: "notes/ctx.md", Content: "context body"}}, MCPHubURL: srv.URL}, AgentTaskCallbacks{
		OnEvent: func(evt AgentEvent) {
			evMu.Lock()
			events = append(events, evt)
			evMu.Unlock()
			if evt.Type == AgentEventDone || evt.Type == AgentEventError {
				select {
				case doneCh <- evt:
				default:
				}
			}
		},
		OnApproval: func(_ context.Context, req AgentApprovalRequest) (harness.PermissionResponse, error) {
			tbErrIf(t, req.TaskID != "task-1" || req.Request.ToolName != "bash", "unexpected approval req: %+v", req)
			return harness.PermissionResponse{Decision: "allow_once", OptionID: "allow_once"}, nil
		},
		OnQuestion: func(_ context.Context, req AgentQuestionRequest) (harness.QuestionResponse, error) {
			tbErrIf(t, req.TaskID != "task-1" || req.Request.ID != "q1", "unexpected question req: %+v", req)
			return harness.QuestionResponse{Answers: map[string]any{"env": "prod"}}, nil
		},
	})
	tbFailIf(t, err != nil, "StartAgentTask failed: %v", err)
	select {
	case doneEvt := <-doneCh:
		tbFailIf(t, doneEvt.Type != AgentEventDone || doneEvt.Text != "hello allow_once:prod" || doneEvt.SessionID != "remote-sess-1", "unexpected done event: %+v", doneEvt)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for agent done event")
	}
	fake.mu.Lock()
	lastOpts := fake.lastOpts
	fake.mu.Unlock()
	tbLazyF(t, lastOpts.PermissionMode != config.PermissionModeAsk || lastOpts.Bot.PermissionMode != config.PermissionModeAsk, "expected downward-clamped permissionMode ask, got opts=%q bot=%q", func() []any { return []any{lastOpts.PermissionMode, lastOpts.Bot.PermissionMode} })
	tbFailIf(t, lastOpts.Bot.Workspace != subDir, "expected resolved workdir %q, got %q", subDir, lastOpts.Bot.Workspace)
	tbFailIf(t, lastOpts.ExtraEnv["PEBBLE_TASK_ID"] != "task-1" || lastOpts.ExtraEnv["PEBBLE_API_TOKEN"] != "" || lastOpts.MCPEnv["PEBBLE_TASK_ID"] != "task-1" || lastOpts.MCPEnv["PEBBLE_API_TOKEN"] != "" || !slices.Contains(lastOpts.MCPCommand, "mcp"), "unexpected MCP/env wiring (node token must never leak): cmd=%v extra=%v mcp=%v", lastOpts.MCPCommand, lastOpts.ExtraEnv, lastOpts.MCPEnv)
	tbLazyF(t, !strings.Contains(lastOpts.Prompt, "Parent summary") || !strings.Contains(lastOpts.Prompt, "ctx.md"), "expected context summary/files in prompt, got:\n%s", func() []any { return []any{lastOpts.Prompt} })
	evMu.Lock()
	var sawChunk, sawTool bool
	for _, ev := range events {
		tbIf(ev.Type == AgentEventChunk, func() { sawChunk = true })
		tbIf(ev.Type == AgentEventToolUse && ev.ToolName == "read_file", func() { sawTool = true })
	}
	evMu.Unlock()
	tbFailIf(t, !sawChunk || !sawTool, "expected chunk and tool_use events, got %+v", events)
	errCh := make(chan AgentEvent, 1)
	if err := reg.StartAgentTask(
		context.Background(), "studio-1", AgentStartRequest{TaskID: "task-escape", BotID: "coder", Harness: "opencode", WorkspaceID: "repo", Workdir: "../outside", Prompt: "nope"},
		AgentTaskCallbacks{
			OnEvent: func(evt AgentEvent) {
				if evt.Type == AgentEventError {
					select {
					case errCh <- evt:
					default:
					}
				}
			},
		},
	); err != nil {
		t.Fatalf("StartAgentTask dispatch failed: %v", err)
	}
	select {
	case ev := <-errCh:
		tbFailIf(t, !strings.Contains(ev.Error, "escapes authorized workspace"), "expected path traversal error, got %+v", ev)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for path traversal error event")
	}
	tbMustf(t, reg.SendAgentTask(context.Background(), "studio-1", AgentSendRequest{TaskID: "task-1", Prompt: "continue"}), "SendAgentTask failed: %v")
	select {
	case doneEvt := <-doneCh:
		tbFailIf(t, doneEvt.Type != AgentEventDone || doneEvt.Text != "follow-up:continue", "unexpected follow-up done event: %+v", doneEvt)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for follow-up done event")
	}
	tbFailIf(t, secondTurnSession != "remote-sess-1", "expected second turn to reuse remote-sess-1, got %q", secondTurnSession)
	cancelCh, doneCh2 := make(chan AgentEvent, 1), make(chan AgentEvent, 1)
	if err := reg.StartAgentTask(
		context.Background(), "studio-1", AgentStartRequest{TaskID: "task-cancel", BotID: "coder", Harness: "opencode", Prompt: "wait forever"},
		AgentTaskCallbacks{
			OnEvent: func(evt AgentEvent) {
				if evt.Type == AgentEventError {
					select {
					case cancelCh <- evt:
					default:
					}
				}
				if evt.Type == AgentEventDone {
					select {
					case doneCh2 <- evt:
					default:
					}
				}
			},
		},
	); err != nil {
		t.Fatalf("StartAgentTask cancel test failed: %v", err)
	}
	waitForNodeCondition(t, 3*time.Second, func() bool { return turnCount.Load() >= 3 }, "third turn to enter RunTurn")
	tbMustf(t, reg.CancelAgentTask(context.Background(), "studio-1", "task-cancel", "stop now"), "CancelAgentTask failed: %v")
	select {
	case ev := <-cancelCh:
		tbFailIf(t, !strings.Contains(ev.Error, "cancelled"), "expected cancelled error, got %+v", ev)
	case ev := <-doneCh2:
		t.Fatalf("expected error on cancel, got done: %+v", ev)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for cancelled event")
	}
}
func TestPermAgentDenial(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	srv := newWSTestServer(t, reg)
	agent := NewAgent(AgentOptions{NodeID: "no-agent", BaseURL: srv.URL, Permissions: []string{PermFiles, PermExec}, Enabled: true})
	defer agent.Close()
	waitForNodeCondition(t, 5*time.Second, func() bool {
		info, ok := reg.Get("no-agent")
		return ok && info.Connected
	}, "no-agent connected")
	err := reg.StartAgentTask(context.Background(), "no-agent", AgentStartRequest{TaskID: "t1", BotID: "b1", Prompt: "hi"}, AgentTaskCallbacks{})
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), PermLabel(PermAgent)), "expected PermAgent denial error, got %v", err)
}
func TestWSDisconnectGracePeriodReconnectAndExpiry(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	reg.SetDisconnectGracePeriod(300 * time.Millisecond)
	reconnCh, offlineCh := make(chan []string, 4), make(chan []string, 4)
	reg.SetLifecycleHooks(NodeLifecycleHooks{OnNodeReconnected: func(_ string, _ NodeInfo, activeTaskIDs []string) { reconnCh <- activeTaskIDs }, OnNodeOffline: func(_ string, activeTaskIDs []string) { offlineCh <- activeTaskIDs }})
	var connMu sync.Mutex
	var lastWS *websocket.Conn
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/nodes/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		connMu.Lock()
		lastWS = conn
		connMu.Unlock()
		reg.ServeWS(r.Context(), conn)
	})
	mux.HandleFunc("POST /api/nodes/disconnect", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	unblockTurn := make(chan struct{})
	fake := &fakeRemoteHarness{
		kind: "opencode",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			select {
			case <-unblockTurn:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-grace", Text: "resumed-ok"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	hreg := harness.NewRegistry()
	hreg.Register(fake)
	agent := NewAgent(AgentOptions{NodeID: "grace-node", BaseURL: srv.URL, Permissions: []string{PermAgent}, Enabled: true, HarnessRegistry: hreg})
	defer agent.Close()
	waitForNodeCondition(t, 5*time.Second, func() bool {
		info, ok := reg.Get("grace-node")
		return ok && info.Connected
	}, "grace-node connected")
	<-reconnCh
	doneCh := make(chan AgentEvent, 1)
	if err := reg.StartAgentTask(
		context.Background(), "grace-node", AgentStartRequest{TaskID: "grace-task-1", BotID: "b1", Harness: "opencode", Prompt: "run"},
		AgentTaskCallbacks{
			OnEvent: func(evt AgentEvent) {
				if evt.Type == AgentEventDone || evt.Type == AgentEventError {
					select {
					case doneCh <- evt:
					default:
					}
				}
			},
		},
	); err != nil {
		t.Fatal(err)
	}
	waitForNodeCondition(t, 3*time.Second, func() bool { return len(agent.activeTaskIDs()) == 1 }, "task running on node")
	connMu.Lock()
	firstConn := lastWS
	connMu.Unlock()
	_ = firstConn.Close(websocket.StatusInternalError, "simulated drop")
	waitForNodeCondition(t, 2*time.Second, func() bool {
		info, ok := reg.Get("grace-node")
		return ok && info.Connected && info.Reconnecting
	}, "grace-node in grace period")
	select {
	case agent.wakeCh <- struct{}{}:
	default:
	}
	select {
	case ids := <-reconnCh:
		tbFailIf(t, !slices.Contains(ids, "grace-task-1"), "expected reconnect hello to report grace-task-1, got %v", ids)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for node reconnect")
	}
	close(unblockTurn)
	select {
	case ev := <-doneCh:
		tbFailIf(t, ev.Type != AgentEventDone || ev.Text != "resumed-ok", "expected task to finish after reconnect, got %+v", ev)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for resumed task completion")
	}
	reg.SetDisconnectGracePeriod(120 * time.Millisecond)
	unblock2 := make(chan struct{})
	defer close(unblock2)
	fake.mu.Lock()
	fake.fn = func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		select {
		case <-unblock2:
			return &harness.TurnResult{BotID: opts.Bot.ID}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	fake.mu.Unlock()
	errCh2 := make(chan AgentEvent, 1)
	if err := reg.StartAgentTask(
		context.Background(), "grace-node", AgentStartRequest{TaskID: "grace-task-2", BotID: "b1", Harness: "opencode", Prompt: "run"},
		AgentTaskCallbacks{
			OnEvent: func(evt AgentEvent) {
				if evt.Type == AgentEventError {
					select {
					case errCh2 <- evt:
					default:
					}
				}
			},
		},
	); err != nil {
		t.Fatal(err)
	}
	waitForNodeCondition(t, 3*time.Second, func() bool { return len(agent.activeTaskIDs()) == 1 }, "second task running on node")
	connMu.Lock()
	secondConn := lastWS
	connMu.Unlock()
	srv.CloseClientConnections()
	_ = secondConn.CloseNow()
	srv.Close()
	select {
	case lostIDs := <-offlineCh:
		tbFailIf(t, !slices.Contains(lostIDs, "grace-task-2"), "expected OnNodeOffline with grace-task-2, got %v", lostIDs)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnNodeOffline after grace expiry")
	}
	select {
	case ev := <-errCh2:
		tbFailIf(t, ev.Type != AgentEventError, "expected error event on grace expiry, got %+v", ev)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for task error event after grace expiry")
	}
	if info, _ := reg.Get("grace-node"); info.Connected {
		t.Fatalf("expected grace-node offline after grace expiry, got %+v", info)
	}
}
func TestRegistryResolveConnected(t *testing.T) {
	t.Parallel()
	reg, now := NewRegistry(nil), time.Now()
	reg.mu.Lock()
	reg.nodes["node_acer"], reg.nodes["node_offline"], reg.nodes["node_dup_1"], reg.nodes["node_dup_2"] = &nodeEntry{info: NodeInfo{ID: "node_acer", Name: "Acer"}, connected: true, lastSeen: now}, &nodeEntry{info: NodeInfo{ID: "node_offline", Name: "OfflineBox"}, connected: false}, &nodeEntry{info: NodeInfo{ID: "node_dup_1", Name: "SharedName"}, connected: true, lastSeen: now}, &nodeEntry{info: NodeInfo{ID: "node_dup_2", Name: "SharedName"}, connected: true, lastSeen: now}
	reg.mu.Unlock()
	if info, ok := reg.ResolveConnected("node_acer"); !ok || info.ID != "node_acer" {
		t.Fatalf("exact ID resolve failed: ok=%v info=%+v", ok, info)
	}
	if info, ok := reg.ResolveConnected("NODE_ACER"); !ok || info.ID != "node_acer" {
		t.Fatalf("case-insensitive ID resolve failed: ok=%v info=%+v", ok, info)
	}
	if info, ok := reg.ResolveConnected("acer"); !ok || info.ID != "node_acer" {
		t.Fatalf("unique display name resolve failed: ok=%v info=%+v", ok, info)
	}
	if _, ok := reg.ResolveConnected("OfflineBox"); ok {
		t.Fatalf("expected offline node not to resolve")
	}
	if _, ok := reg.ResolveConnected("SharedName"); ok {
		t.Fatalf("expected ambiguous duplicate display name not to resolve")
	}
}

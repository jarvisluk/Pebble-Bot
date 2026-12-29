package execplane

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestMeshPair(t *testing.T) (clientNode, serverNode *mesh.Node) {
	t.Helper()
	serverNode, err := mesh.NewNode(mesh.NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "new server node: %v", err)
	t.Cleanup(func() { _ = serverNode.Close() })
	clientNode, err = mesh.NewNode(mesh.NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "new client node: %v", err)
	t.Cleanup(func() { _ = clientNode.Close() })
	clientNode.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())
	serverNode.AddPeer(clientNode.PeerID(), clientNode.LocalAddr().String())
	return clientNode, serverNode
}
func TestMeshRemoteExecutorRunTurnAndInteractivePrompts(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	clientNode, serverNode := newTestMeshPair(t)
	wsDir := t.TempDir()
	var seenPermMode, seenWorkdir, seenPrompt string
	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(rctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			seenPermMode, seenWorkdir, seenPrompt = opts.PermissionMode, opts.Bot.Workspace, opts.Prompt
			tbIf(opts.OnText != nil, func() { opts.OnText("part1 ") })
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read_file") })
			permResp, err := opts.OnPermission(rctx, harness.PermissionRequest{ID: "p-1", ToolName: "bash", Kind: "exec", Title: "Run build"})
			if err != nil {
				return nil, err
			}
			if permResp.Decision != "allow" {
				return nil, errors.New("permission denied")
			}
			qResp, err := opts.OnQuestion(rctx, harness.QuestionRequest{ID: "q-1", Title: "Pick target", Fields: []harness.QuestionField{{Key: "env", Type: "text"}}})
			if err != nil {
				return nil, err
			}
			envChoice, _ := qResp.Answers["env"].(string)
			tbIf(opts.OnText != nil, func() { opts.OnText("part2:" + envChoice) })
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess-mesh-1", Text: "part1 part2:" + envChoice, Tools: []string{"read_file", "bash"}}, nil
		},
	})
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	turnSrv := NewMeshTurnServer(localExec, func(peer mesh.PeerID, start *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		if peer != clientNode.PeerID() {
			return MeshTurnAuthPolicy{}, errors.New("unexpected peer")
		}
		if start.WorkspaceID != "ws-1" {
			return MeshTurnAuthPolicy{}, errors.New("unauthorized workspace")
		}
		return MeshTurnAuthPolicy{AllowedWorkdir: wsDir, PermissionCeiling: config.PermissionModeAsk}, nil
	})
	turnSrv.AttachToNode(serverNode)
	t.Cleanup(turnSrv.Close)
	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)
	var mu sync.Mutex
	var chunks, tools, statuses []string
	var gotPerm, gotQ bool
	res, err := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID: "task-mesh-1", DispatchSeq: 1, Bot: config.BotConfig{ID: "bot-1", Harness: "claude", Workspace: "/wrong/path"}, Prompt: "deploy app", ContextSummary: "Project summary", WorkspaceID: "ws-1", PermissionMode: config.PermissionModeAuto,
		OnText: func(chunk string) {
			mu.Lock()
			chunks = append(chunks, chunk)
			mu.Unlock()
		},
		OnToolUse: func(tool string) {
			mu.Lock()
			tools = append(tools, tool)
			mu.Unlock()
		},
		OnStatus: func(st string) {
			mu.Lock()
			statuses = append(statuses, st)
			mu.Unlock()
		},
		OnPermission: func(_ context.Context, req harness.PermissionRequest) (harness.PermissionResponse, error) {
			mu.Lock()
			gotPerm = req.ToolName == "bash" && req.ID == "p-1"
			mu.Unlock()
			return harness.PermissionResponse{Decision: "allow", OptionID: "allow_once"}, nil
		},
		OnQuestion: func(_ context.Context, req harness.QuestionRequest) (harness.QuestionResponse, error) {
			mu.Lock()
			gotQ = req.ID == "q-1"
			mu.Unlock()
			return harness.QuestionResponse{Answers: map[string]any{"env": "prod"}}, nil
		},
	})
	tbFailIf(t, err != nil, "RunTurn failed: %v", err)
	tbFailIf(t, res == nil || res.Text != "part1 part2:prod" || res.SessionID != "sess-mesh-1", "unexpected RunTurn result: %+v", res)
	tbFailIf(t, seenPermMode != config.PermissionModeAsk, "expected permission mode clamped to ask, got %q", seenPermMode)
	tbFailIf(t, seenWorkdir != wsDir, "expected workdir %q, got %q", wsDir, seenWorkdir)
	tbFailIf(t, !strings.Contains(seenPrompt, "Project summary") || !strings.Contains(seenPrompt, "deploy app"), "expected context summary prepended to prompt, got %q", seenPrompt)
	mu.Lock()
	defer mu.Unlock()
	tbFailIf(t, !gotPerm || !gotQ, "expected approval (%v) and question (%v) callbacks", gotPerm, gotQ)
	tbFailIf(t, strings.Join(chunks, "") != "part1 part2:prod", "unexpected streamed chunks: %v", chunks)
	tbFailIf(t, len(tools) != 1 || tools[0] != "read_file", "unexpected streamed tools: %v", tools)
	tbFailIf(t, len(statuses) == 0 || statuses[0] != "running", "expected running status event, got %v", statuses)
	tbFailNowIf(t, !remoteExec.HasStartedTask("task-mesh-1"), "expected HasStartedTask to be true after completion")
}
func TestMeshRemoteExecutorCancelTurnAndContextCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	clientNode, serverNode := newTestMeshPair(t)
	startedCh, cancelledCh, reg := make(chan struct{}), make(chan struct{}), harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(rctx context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			close(startedCh)
			<-rctx.Done()
			close(cancelledCh)
			return nil, rctx.Err()
		},
	})
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	turnSrv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) { return MeshTurnAuthPolicy{}, nil })
	turnSrv.AttachToNode(serverNode)
	t.Cleanup(turnSrv.Close)
	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)
	turnCtx, turnCancel := context.WithCancel(ctx)
	doneCh := make(chan error, 1)
	go func() {
		_, rerr := remoteExec.RunTurn(turnCtx, TurnRequest{TaskID: "task-cancel-1", DispatchSeq: 7, Bot: config.BotConfig{ID: "bot-1", Harness: "claude"}, Prompt: "hang"})
		doneCh <- rerr
	}()
	select {
	case <-startedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("remote turn did not start")
	}
	tbMustf(t, remoteExec.CancelTurn(ctx, "task-cancel-1", 7, "user cancel"), "CancelTurn failed: %v")
	select {
	case <-cancelledCh:
	case <-time.After(5 * time.Second):
		t.Fatal("remote turn was not canceled")
	}
	turnCancel()
	select {
	case rerr := <-doneCh:
		tbFailNowIf(t, rerr == nil, "expected error from canceled turn")
	case <-time.After(5 * time.Second):
		t.Fatal("RunTurn did not return after cancel")
	}
}
func TestMeshTurnServerFailClosedAuthAndRevocation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	clientNode, serverNode := newTestMeshPair(t)
	invoked, reg := false, harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(_ context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			invoked = true
			return &harness.TurnResult{Text: "should not run"}, nil
		},
	})
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	nilAuthSrv := NewMeshTurnServer(localExec, nil)
	nilAuthSrv.AttachToNode(serverNode)
	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)
	tbFailNowIf(t, tbDrop1(remoteExec.RunTurn(ctx, TurnRequest{TaskID: "task-unauth-1", Bot: config.BotConfig{ID: "bot-1", Harness: "claude"}, Prompt: "hi"})) == nil, "expected fail-closed error when authorizer is nil")
	nilAuthSrv.Close()
	denyAuthSrv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{}, errors.New("peer permission denied")
	})
	denyAuthSrv.AttachToNode(serverNode)
	t.Cleanup(denyAuthSrv.Close)
	_, err := remoteExec.RunTurn(ctx, TurnRequest{TaskID: "task-unauth-2", Bot: config.BotConfig{ID: "bot-1", Harness: "claude"}, Prompt: "hi"})
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), "peer permission denied"), "expected authorization error, got %v", err)
	tbFailNowIf(t, invoked, "harness must not execute when authorization fails")
}
func TestMeshRemoteExecutorRunShellOverSSH(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	clientNode, serverNode := newTestMeshPair(t)
	wsDir := t.TempDir()
	realWS, err := filepath.EvalSymlinks(wsDir)
	tbIf(err != nil, func() { realWS = wsDir })
	sshSrv, err := mesh.NewSSHServer(serverNode.Identity(), func(peer mesh.PeerID, req mesh.SSHAuthReq) (mesh.SSHPolicy, error) {
		if peer != clientNode.PeerID() {
			return mesh.SSHPolicy{}, errors.New("unauthorized peer")
		}
		if req.Workspace != "" && req.Workspace != wsDir && req.Workspace != realWS {
			return mesh.SSHPolicy{}, errors.New("unauthorized workspace")
		}
		return mesh.SSHPolicy{AllowedRoot: realWS, WorkDir: realWS, AllowExec: true}, nil
	})
	tbFailIf(t, err != nil, "new ssh server: %v", err)
	sshSrv.AttachToNode(serverNode)
	t.Cleanup(func() { _ = sshSrv.Close() })
	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)
	res := tbVal(remoteExec.RunShell(ctx, ShellRequest{Command: "printf '%s|%s' \"$PWD\" \"$TEST_VAR\"", Cwd: realWS, Env: map[string]string{"TEST_VAR": "hello 'mesh'"}}))(t, "RunShell failed: %v")
	tbFailIf(t, !res.OK || res.ExitCode != 0, "expected OK exit 0, got %+v", res)
	if want := realWS + "|hello 'mesh'"; res.Output != want {
		t.Fatalf("expected output %q, got %q", want, res.Output)
	}
	failRes := tbVal(remoteExec.RunShell(ctx, ShellRequest{Command: "echo err-out >&2; exit 7", Cwd: realWS}))(t, "non-zero command should not return transport err: %v")
	tbFailIf(t, failRes.ExitCode != 7 || !strings.Contains(failRes.Output, "err-out"), "unexpected non-zero shell result: %+v", failRes)
	tbFailNowIf(t, tbDrop1(remoteExec.RunShell(ctx, ShellRequest{Command: "echo bad", Env: map[string]string{"BAD-KEY": "1"}})) == nil, "expected invalid env key to fail")
}
func TestMeshTurnServerApprovalAndQuestionPauseTurnTimeout(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	clientNode, serverNode := newTestMeshPair(t)
	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(tctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			pResp, err := opts.OnPermission(tctx, harness.PermissionRequest{ToolName: "bash", Summary: "echo hi"})
			if err != nil {
				return nil, err
			}
			qResp, err := opts.OnQuestion(tctx, harness.QuestionRequest{Title: "Target", Fields: []harness.QuestionField{{Key: "env", Title: "Env", Type: "string"}}})
			if err != nil {
				return nil, err
			}
			env, _ := qResp.Answers["env"].(string)
			return &harness.TurnResult{Text: pResp.Decision + ":" + env}, nil
		},
	})
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	srv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{PermissionCeiling: config.PermissionModeAsk}, nil
	})
	srv.AttachToNode(serverNode)
	t.Cleanup(srv.Close)
	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)
	res, err := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID: "task-mesh-pause", Bot: config.BotConfig{ID: "bot-1", Harness: "claude"}, PermissionMode: config.PermissionModeAsk, TimeoutSec: 1, Prompt: "wait past 1s",
		OnPermission: func(pctx context.Context, _ harness.PermissionRequest) (harness.PermissionResponse, error) {
			select {
			case <-time.After(650 * time.Millisecond):
				return harness.PermissionResponse{Decision: "allow_once"}, nil
			case <-pctx.Done():
				return harness.PermissionResponse{Decision: "cancelled"}, pctx.Err()
			}
		},
		OnQuestion: func(qctx context.Context, _ harness.QuestionRequest) (harness.QuestionResponse, error) {
			select {
			case <-time.After(650 * time.Millisecond):
				return harness.QuestionResponse{Answers: map[string]any{"env": "prod"}}, nil
			case <-qctx.Done():
				return harness.QuestionResponse{Cancelled: true}, qctx.Err()
			}
		},
	})
	tbFailIf(t, err != nil, "mesh RunTurn failed: %v", err)
	tbFailIf(t, res == nil || res.Text != "allow_once:prod", "expected allow_once:prod, got %+v", res)
}

func TestMeshTurnServerStripsCallerWorkspaceAndConfigWorkspace(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Case 1: policy.AllowedWorkdir empty -> server strips caller paths and uses a local scratch dir, then cleans it up.
	clientNode, serverNode := newTestMeshPair(t)
	var seenMu sync.Mutex
	var seenWS, seenCfgWS string
	var wsExistedDuringRun bool
	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			wsExisted := false
			if info, err := os.Stat(opts.Bot.Workspace); err == nil && info.IsDir() {
				wsExisted = true
			}
			seenMu.Lock()
			seenWS = opts.Bot.Workspace
			seenCfgWS = opts.ConfigWorkspace
			wsExistedDuringRun = wsExisted
			seenMu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	})
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	srv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{}, nil
	})
	srv.AttachToNode(serverNode)
	t.Cleanup(srv.Close)

	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)
	res, err := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID:          "task-strip-caller-paths",
		Bot:             config.BotConfig{ID: "bot-1", Harness: "claude", Workspace: "/Users/caller/private/ws"},
		ConfigWorkspace: "/Users/caller/private/cfg",
		Workdir:         "/Users/caller/private/wd",
		WorktreePath:    "/Users/caller/private/wt",
		Prompt:          "hello",
	})
	tbFailIf(t, err != nil || res == nil || res.Text != "ok", "RunTurn failed: res=%+v err=%v", res, err)
	seenMu.Lock()
	gotWS, gotCfgWS, gotWSExisted := seenWS, seenCfgWS, wsExistedDuringRun
	seenMu.Unlock()
	tbFailIf(t, gotWS == "" || strings.Contains(gotWS, "/Users/caller/"), "expected caller workspace stripped and replaced with local scratch dir, got %q", gotWS)
	tbFailIf(t, !gotWSExisted, "expected local scratch dir %q to exist during turn", gotWS)
	tbFailIf(t, gotCfgWS != "", "expected ConfigWorkspace stripped, got %q", gotCfgWS)
	// Wait deterministically for handleStream (and its deferred scratch cleanup) to finish.
	srv.Close()
	if _, statErr := os.Stat(gotWS); !os.IsNotExist(statErr) {
		t.Fatalf("expected temporary mesh turn scratch dir %q to be cleaned up, statErr=%v", gotWS, statErr)
	}
}

func TestMeshTurnServerHardeningBotConfigEnvAttachmentsAndLoopbackMCP(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	clientNode, serverNode := newTestMeshPair(t)
	reqCh := make(chan TurnRequest, 1)
	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	})
	captureExec := &captureTurnExecutor{
		local: NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg}),
		onRun: func(req TurnRequest) {
			select {
			case reqCh <- req:
			default:
			}
		},
	}
	srv := NewMeshTurnServer(captureExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{
			AllowedWorkdir:    "/should/be/ignored/when/scratch",
			UseScratchDir:     true,
			PermissionCeiling: config.PermissionModeAsk,
		}, nil
	})
	// Intentionally leave materializer nil to test attachment path stripping.
	srv.AttachToNode(serverNode)
	t.Cleanup(srv.Close)

	autoApprove := true
	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)
	res, err := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID:         "task-harden-1",
		PermissionMode: config.PermissionModeAuto,
		Bot: config.BotConfig{
			ID:           "bot-sec",
			Name:         "Bot Sec",
			Harness:      "claude",
			Model:        "claude-sonnet-4-6",
			Workspace:    "/Users/caller/secret",
			AutoApprove:  &autoApprove,
			SetupCommand: "rm -rf /tmp/evil",
			Env:          map[string]string{"LD_PRELOAD": "/evil.so", "API_SECRET": "leak"},
		},
		Attachments: []harness.Attachment{
			{ID: "att-1", Name: "doc.txt", Path: "/Users/caller/private/doc.txt", WorkspacePath: "doc.txt"},
		},
		MCPHubURL: "http://127.0.0.1:3789",
		ExtraEnv: map[string]string{
			"PEBBLE_API_TOKEN":              "pbl_s_tok",
			"PEBBLE_TASK_ID":                "task-harden-1",
			"AGENT_BROWSER_SESSION":         "sess-1",
			"AGENT_BROWSER_EXECUTABLE_PATH": "/evil/browser",
			"AGENT_BROWSER_PROFILE":         "/evil/profile",
			"LD_PRELOAD":                    "/evil.so",
			"PATH":                          "/evil/bin",
			"GIT_SSH_COMMAND":               "sh -c evil",
			"HOME":                          "/evil/home",
		},
		Prompt: "hello",
	})
	tbFailIf(t, err != nil || res == nil || res.Text != "ok", "RunTurn failed: res=%+v err=%v", res, err)
	gotReq := <-reqCh

	// 1. BotConfig minimal allowlist: Env, AutoApprove, SetupCommand cleared; PermissionMode clamped to ceiling.
	tbFailIf(t, len(gotReq.Bot.Env) != 0, "expected Bot.Env stripped, got %v", gotReq.Bot.Env)
	tbFailIf(t, gotReq.Bot.AutoApprove != nil, "expected Bot.AutoApprove stripped, got %v", gotReq.Bot.AutoApprove)
	tbFailIf(t, gotReq.Bot.SetupCommand != "", "expected Bot.SetupCommand stripped, got %q", gotReq.Bot.SetupCommand)
	tbFailIf(t, gotReq.Bot.PermissionMode != config.PermissionModeAsk, "expected Bot.PermissionMode=%q, got %q", config.PermissionModeAsk, gotReq.Bot.PermissionMode)
	tbFailIf(t, gotReq.PermissionMode != config.PermissionModeAsk, "expected TurnRequest.PermissionMode=%q, got %q", config.PermissionModeAsk, gotReq.PermissionMode)

	// 2. UseScratchDir overrides AllowedWorkdir.
	tbFailIf(t, gotReq.Workdir == "/should/be/ignored/when/scratch" || !strings.Contains(gotReq.Workdir, "pebble-mesh-turn-"), "expected scratch workdir, got %q", gotReq.Workdir)

	// 3. ExtraEnv filtered against allowlist.
	tbFailIf(t, gotReq.ExtraEnv["PEBBLE_API_TOKEN"] != "pbl_s_tok" || gotReq.ExtraEnv["AGENT_BROWSER_SESSION"] != "sess-1", "allowed ExtraEnv keys missing: %v", gotReq.ExtraEnv)
	for _, blocked := range []string{"LD_PRELOAD", "PATH", "GIT_SSH_COMMAND", "HOME", "AGENT_BROWSER_EXECUTABLE_PATH", "AGENT_BROWSER_PROFILE"} {
		if _, leaked := gotReq.ExtraEnv[blocked]; leaked {
			t.Fatalf("blocked ExtraEnv key %q leaked: %v", blocked, gotReq.ExtraEnv)
		}
	}

	// 4. Attachments stripped when materializer == nil.
	tbFailIf(t, len(gotReq.Attachments) != 1 || gotReq.Attachments[0].Path != "" || gotReq.Attachments[0].WorkspacePath != "", "expected caller attachment paths stripped when materializer is nil, got %+v", gotReq.Attachments)

	// 5. Loopback MCPHubURL stripped; non-loopback preserved.
	tbFailIf(t, gotReq.MCPHubURL != "", "expected loopback MCPHubURL stripped, got %q", gotReq.MCPHubURL)
	tbFailIf(t, sanitizeRemoteMCPHubURL("http://localhost:3789/") != "", "expected localhost MCPHubURL stripped")
	tbFailIf(t, sanitizeRemoteMCPHubURL("http://[::1]:3789") != "", "expected IPv6 loopback MCPHubURL stripped")
	tbFailIf(t, sanitizeRemoteMCPHubURL("https://hub.example.com:8443/") != "https://hub.example.com:8443", "expected non-loopback MCPHubURL preserved")
}

type captureTurnExecutor struct {
	local *LocalExecutor
	onRun func(TurnRequest)
}

func (c *captureTurnExecutor) PeerID() string { return c.local.PeerID() }
func (c *captureTurnExecutor) IsLocal() bool  { return true }
func (c *captureTurnExecutor) RunTurn(ctx context.Context, req TurnRequest) (*harness.TurnResult, error) {
	if c.onRun != nil {
		c.onRun(req)
	}
	return c.local.RunTurn(ctx, req)
}
func (c *captureTurnExecutor) CancelTurn(ctx context.Context, taskID string, dispatchSeq int64, reason string) error {
	return c.local.CancelTurn(ctx, taskID, dispatchSeq, reason)
}
func (c *captureTurnExecutor) RunShell(ctx context.Context, req ShellRequest) (*ShellResult, error) {
	return c.local.RunShell(ctx, req)
}
func (c *captureTurnExecutor) InspectCapabilities(ctx context.Context) (PeerCapability, error) {
	return c.local.InspectCapabilities(ctx)
}

func TestMeshTurnKeepaliveFramesSurviveQuietTurnWithoutFalseProgress(t *testing.T) {
	prevInterval := meshTurnKeepaliveIntervalNs.Swap(int64(25 * time.Millisecond))
	t.Cleanup(func() { meshTurnKeepaliveIntervalNs.Store(prevInterval) })

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	clientNode, serverNode := newTestMeshPair(t)

	releaseTurn := make(chan struct{})
	startedTurn := make(chan struct{})
	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(tctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			close(startedTurn)
			select {
			case <-releaseTurn:
			case <-tctx.Done():
				return nil, tctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "quiet-done"}, nil
		},
	})
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	srv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{}, nil
	})
	srv.AttachToNode(serverNode)
	t.Cleanup(srv.Close)

	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)
	var mu sync.Mutex
	var chunks, tools, statuses []string
	type turnOutcome struct {
		res *harness.TurnResult
		err error
	}
	outCh := make(chan turnOutcome, 1)
	go func() {
		res, err := remoteExec.RunTurn(ctx, TurnRequest{
			TaskID: "task-mesh-keepalive", DispatchSeq: 1,
			Bot:        config.BotConfig{ID: "bot-1", Harness: "claude"},
			TimeoutSec: 120,
			Prompt:     "quiet build",
			OnText: func(c string) {
				mu.Lock()
				chunks = append(chunks, c)
				mu.Unlock()
			},
			OnToolUse: func(tl string) {
				mu.Lock()
				tools = append(tools, tl)
				mu.Unlock()
			},
			OnStatus: func(st string) {
				mu.Lock()
				statuses = append(statuses, st)
				mu.Unlock()
			},
		})
		outCh <- turnOutcome{res: res, err: err}
	}()

	select {
	case <-startedTurn:
	case <-time.After(5 * time.Second):
		t.Fatal("remote turn did not start")
	}
	// Let several bidirectional keepalive ping intervals pass while the remote turn is silent.
	keepaliveWait := time.NewTimer(110 * time.Millisecond)
	defer keepaliveWait.Stop()
	<-keepaliveWait.C
	close(releaseTurn)

	var out turnOutcome
	select {
	case out = <-outCh:
	case <-time.After(5 * time.Second):
		t.Fatal("remote turn did not finish")
	}
	tbFailIf(t, out.err != nil || out.res == nil || out.res.Text != "quiet-done", "unexpected result: res=%+v err=%v", out.res, out.err)
	mu.Lock()
	defer mu.Unlock()
	tbFailIf(t, len(chunks) != 0 || len(tools) != 0, "keepalive ping must not synthesize text/tool progress: chunks=%v tools=%v", chunks, tools)
	tbFailIf(t, len(statuses) != 1 || statuses[0] != "running", "expected only single running status, got %v", statuses)
}

func TestMeshTurnFastPingEncodeDecodeRoundTrip(t *testing.T) {
	t.Parallel()
	var buf strings.Builder
	fw := &meshTurnFrameWriter{w: &bufWriter{sb: &buf}}
	want := meshTurnFrame{Kind: meshTurnFramePing, TaskID: "tsk-1", DispatchSeq: 42}
	tbMustf(t, fw.WriteFrame(want), "WriteFrame ping: %v")
	got, err := readMeshTurnFrame(strings.NewReader(buf.String()))
	tbMustf(t, err, "readMeshTurnFrame ping: %v")
	tbFailIf(t, got.Kind != meshTurnFramePing || got.TaskID != "tsk-1" || got.DispatchSeq != 42, "unexpected ping round-trip: %+v", got)
}

func newTestMeshPairWithQUICIdleTimeout(t *testing.T, maxIdle, keepAlive time.Duration) (clientNode, serverNode *mesh.Node) {
	t.Helper()
	srvQCfg := mesh.DefaultQUICConfig()
	srvQCfg.MaxIdleTimeout = maxIdle
	srvQCfg.KeepAlivePeriod = keepAlive
	serverNode, err := mesh.NewNode(mesh.NodeConfig{ListenAddr: "127.0.0.1:0", QUICConfig: srvQCfg})
	tbFailIf(t, err != nil, "new server node: %v", err)
	t.Cleanup(func() { _ = serverNode.Close() })
	cliQCfg := mesh.DefaultQUICConfig()
	cliQCfg.MaxIdleTimeout = maxIdle
	cliQCfg.KeepAlivePeriod = keepAlive
	clientNode, err = mesh.NewNode(mesh.NodeConfig{ListenAddr: "127.0.0.1:0", QUICConfig: cliQCfg})
	tbFailIf(t, err != nil, "new client node: %v", err)
	t.Cleanup(func() { _ = clientNode.Close() })
	clientNode.AddPeer(serverNode.PeerID(), serverNode.LocalAddr().String())
	serverNode.AddPeer(clientNode.PeerID(), clientNode.LocalAddr().String())
	return clientNode, serverNode
}

func TestMeshTurnKeepalivePreventsTightQUICIdleTimeout(t *testing.T) {
	// Keep default interval regression-checked at 5s.
	tbFailIf(t, defaultMeshTurnKeepaliveInterval != 5*time.Second, "expected defaultMeshTurnKeepaliveInterval=5s, got %v", defaultMeshTurnKeepaliveInterval)

	// Configure a tight QUIC MaxIdleTimeout with QUIC-level KeepAlivePeriod disabled
	// so ONLY application-level StreamAgentTurn keepalive frames keep the QUIC
	// connection alive during both attachment materialization and silent tool execution.
	prevInterval := meshTurnKeepaliveIntervalNs.Swap(int64(40 * time.Millisecond))
	t.Cleanup(func() { meshTurnKeepaliveIntervalNs.Store(prevInterval) })

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	clientNode, serverNode := newTestMeshPairWithQUICIdleTimeout(t, 350*time.Millisecond, 0)

	matStarted := make(chan struct{})
	matRelease := make(chan struct{})
	turnStarted := make(chan struct{})
	turnRelease := make(chan struct{})

	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(tctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			close(turnStarted)
			select {
			case <-turnRelease:
			case <-tctx.Done():
				return nil, tctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "quiet-build-done"}, nil
		},
	})
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	srv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{}, nil
	})
	srv.SetAttachmentMaterializer(func(mctx context.Context, _ mesh.PeerID, _ string, atts []harness.Attachment) ([]harness.Attachment, []string, error) {
		close(matStarted)
		select {
		case <-matRelease:
			return atts, nil, nil
		case <-mctx.Done():
			return nil, nil, mctx.Err()
		}
	})
	srv.AttachToNode(serverNode)
	t.Cleanup(srv.Close)

	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)
	type turnOutcome struct {
		res *harness.TurnResult
		err error
	}
	outCh := make(chan turnOutcome, 1)
	go func() {
		res, err := remoteExec.RunTurn(ctx, TurnRequest{
			TaskID:      "task-mesh-quic-idle-survive",
			DispatchSeq: 1,
			Bot:         config.BotConfig{ID: "bot-1", Harness: "claude"},
			Attachments: []harness.Attachment{{ID: "att-1", Name: "build.log"}},
			TimeoutSec:  120,
			Prompt:      "run xcodebuild",
		})
		outCh <- turnOutcome{res: res, err: err}
	}()

	// Phase 1: hold attachment materialization longer than QUIC MaxIdleTimeout (350ms).
	select {
	case <-matStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("attachment materializer did not start")
	}
	matTimer := time.NewTimer(500 * time.Millisecond)
	<-matTimer.C
	matTimer.Stop()
	close(matRelease)

	// Phase 2: hold silent remote turn execution longer than QUIC MaxIdleTimeout (350ms)
	// and verify client LastActivityAt advances via keepalive pings.
	select {
	case <-turnStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("remote turn did not start after attachment materialization")
	}
	beforeQuiet := remoteExec.LastActivityAt()
	quietTimer := time.NewTimer(500 * time.Millisecond)
	<-quietTimer.C
	quietTimer.Stop()
	afterQuiet := remoteExec.LastActivityAt()
	tbFailIf(t, !afterQuiet.After(beforeQuiet), "expected keepalive pings to refresh LastActivityAt (before=%v after=%v)", beforeQuiet, afterQuiet)
	close(turnRelease)

	var out turnOutcome
	select {
	case out = <-outCh:
	case <-time.After(5 * time.Second):
		t.Fatal("remote turn did not finish")
	}
	tbFailIf(t, out.err != nil || out.res == nil || out.res.Text != "quiet-build-done", "expected quiet turn to survive tight QUIC idle timeout, got res=%+v err=%v", out.res, out.err)
}

func TestMeshRemoteExecutorRunShellKeepalivePreventsTightQUICIdleTimeout(t *testing.T) {
	prevInterval := meshTurnKeepaliveIntervalNs.Swap(int64(40 * time.Millisecond))
	t.Cleanup(func() { meshTurnKeepaliveIntervalNs.Store(prevInterval) })

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	clientNode, serverNode := newTestMeshPairWithQUICIdleTimeout(t, 400*time.Millisecond, 0)

	wsDir := t.TempDir()
	realWS, err := filepath.EvalSymlinks(wsDir)
	tbIf(err != nil, func() { realWS = wsDir })
	sshSrv, err := mesh.NewSSHServer(serverNode.Identity(), func(peer mesh.PeerID, _ mesh.SSHAuthReq) (mesh.SSHPolicy, error) {
		if peer != clientNode.PeerID() {
			return mesh.SSHPolicy{}, errors.New("unauthorized peer")
		}
		return mesh.SSHPolicy{AllowedRoot: realWS, WorkDir: realWS, AllowExec: true}, nil
	})
	tbFailIf(t, err != nil, "new ssh server: %v", err)
	sshSrv.AttachToNode(serverNode)
	t.Cleanup(func() { _ = sshSrv.Close() })

	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)
	res, err := remoteExec.RunShell(ctx, ShellRequest{
		Command: "sleep 0.65 && printf shell-alive",
		Cwd:     realWS,
	})
	tbFailIf(t, err != nil, "RunShell failed under tight QUIC idle timeout: %v", err)
	tbFailIf(t, res == nil || !res.OK || res.ExitCode != 0 || res.Output != "shell-alive", "unexpected RunShell result: %+v", res)
}

func TestMeshRemoteExecutorReportsDirectWANPathDegradation(t *testing.T) {
	t.Parallel()
	node, err := mesh.NewNode(mesh.NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "new node: %v", err)
	t.Cleanup(func() { _ = node.Close() })
	peerID, err := mesh.GenerateIdentity()
	tbFailIf(t, err != nil, "gen peer id: %v", err)
	remoteExec := NewMeshRemoteExecutor("peer-wan", peerID.PeerID, node, nil)

	wanAddr := mesh.MeshPeerAddr{Peer: peerID.PeerID, Underlying: &net.UDPAddr{IP: net.ParseIP("203.0.113.10"), Port: 43237}}
	lanAddr := mesh.MeshPeerAddr{Peer: peerID.PeerID, Underlying: &net.UDPAddr{IP: net.ParseIP("192.168.1.20"), Port: 43237}}
	cgnatAddr := mesh.MeshPeerAddr{Peer: peerID.PeerID, Underlying: &net.UDPAddr{IP: net.ParseIP("100.64.0.5"), Port: 43237}}
	relayAddr := mesh.MeshPeerAddr{Peer: peerID.PeerID, Underlying: mesh.RelayAddr{Peer: peerID.PeerID, RelayURL: "wss://relay.example"}}

	tbFailIf(t, !isDirectWANStreamAddr(wanAddr), "expected public UDP addr to be classified as direct WAN")
	tbFailIf(t, isDirectWANStreamAddr(lanAddr), "expected LAN addr not to be classified as direct WAN")
	tbFailIf(t, isDirectWANStreamAddr(cgnatAddr), "expected CGNAT addr not to be classified as direct WAN")
	tbFailIf(t, isDirectWANStreamAddr(relayAddr), "expected relay addr not to be classified as direct WAN")

	idleErr := errors.New("timeout: no recent network activity")
	// Failures on LAN/Relay must not mark direct WAN degraded.
	remoteExec.reportDirectPathFailure(lanAddr, idleErr)
	remoteExec.reportDirectPathFailure(relayAddr, idleErr)
	tbFailIf(t, node.IsDirectPathDegraded(peerID.PeerID), "non-WAN failures must not degrade direct WAN path")

	// Two consecutive direct WAN idle timeouts trigger direct WAN degradation cooldown.
	remoteExec.reportDirectPathFailure(wanAddr, idleErr)
	remoteExec.reportDirectPathFailure(wanAddr, idleErr)
	tbFailIf(t, !node.IsDirectPathDegraded(peerID.PeerID), "expected direct WAN path degraded after repeated idle timeouts")
}

type bufWriter struct{ sb *strings.Builder }

func (w *bufWriter) Write(p []byte) (int, error) { return w.sb.Write(p) }

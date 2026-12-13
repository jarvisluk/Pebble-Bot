package execplane

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/mesh"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestMeshPair(t *testing.T) (clientNode, serverNode *mesh.Node) {
	t.Helper()
	serverNode, err := mesh.NewNode(mesh.NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("new server node: %v", err)
	}
	t.Cleanup(func() { _ = serverNode.Close() })

	clientNode, err = mesh.NewNode(mesh.NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("new client node: %v", err)
	}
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

	var (
		seenPermMode string
		seenWorkdir  string
		seenPrompt   string
	)
	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(rctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			seenPermMode = opts.PermissionMode
			seenWorkdir = opts.Bot.Workspace
			seenPrompt = opts.Prompt

			if opts.OnText != nil {
				opts.OnText("part1 ")
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("read_file")
			}
			permResp, err := opts.OnPermission(rctx, harness.PermissionRequest{
				ID:       "p-1",
				ToolName: "bash",
				Kind:     "exec",
				Title:    "Run build",
			})
			if err != nil {
				return nil, err
			}
			if permResp.Decision != "allow" {
				return nil, errors.New("permission denied")
			}
			qResp, err := opts.OnQuestion(rctx, harness.QuestionRequest{
				ID:    "q-1",
				Title: "Pick target",
				Fields: []harness.QuestionField{
					{Key: "env", Type: "text"},
				},
			})
			if err != nil {
				return nil, err
			}
			envChoice, _ := qResp.Answers["env"].(string)
			if opts.OnText != nil {
				opts.OnText("part2:" + envChoice)
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "sess-mesh-1",
				Text:      "part1 part2:" + envChoice,
				Tools:     []string{"read_file", "bash"},
			}, nil
		},
	})

	localExec := NewLocalExecutor(LocalExecutorConfig{
		PeerID:    "local",
		Harnesses: reg,
	})
	turnSrv := NewMeshTurnServer(localExec, func(peer mesh.PeerID, start *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		if peer != clientNode.PeerID() {
			return MeshTurnAuthPolicy{}, errors.New("unexpected peer")
		}
		if start.WorkspaceID != "ws-1" {
			return MeshTurnAuthPolicy{}, errors.New("unauthorized workspace")
		}
		return MeshTurnAuthPolicy{
			AllowedWorkdir:    wsDir,
			PermissionCeiling: config.PermissionModeAsk,
		}, nil
	})
	turnSrv.AttachToNode(serverNode)
	t.Cleanup(turnSrv.Close)

	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)

	var (
		mu       sync.Mutex
		chunks   []string
		tools    []string
		statuses []string
		gotPerm  bool
		gotQ     bool
	)
	res, err := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID:         "task-mesh-1",
		DispatchSeq:    1,
		Bot:            config.BotConfig{ID: "bot-1", Harness: "claude", Workspace: "/wrong/path"},
		Prompt:         "deploy app",
		ContextSummary: "Project summary",
		WorkspaceID:    "ws-1",
		PermissionMode: config.PermissionModeAuto,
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
			return harness.QuestionResponse{
				Answers: map[string]any{"env": "prod"},
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res == nil || res.Text != "part1 part2:prod" || res.SessionID != "sess-mesh-1" {
		t.Fatalf("unexpected RunTurn result: %+v", res)
	}
	if seenPermMode != config.PermissionModeAsk {
		t.Fatalf("expected permission mode clamped to ask, got %q", seenPermMode)
	}
	if seenWorkdir != wsDir {
		t.Fatalf("expected workdir %q, got %q", wsDir, seenWorkdir)
	}
	if !strings.Contains(seenPrompt, "Project summary") || !strings.Contains(seenPrompt, "deploy app") {
		t.Fatalf("expected context summary prepended to prompt, got %q", seenPrompt)
	}
	mu.Lock()
	defer mu.Unlock()
	if !gotPerm || !gotQ {
		t.Fatalf("expected approval (%v) and question (%v) callbacks", gotPerm, gotQ)
	}
	if strings.Join(chunks, "") != "part1 part2:prod" {
		t.Fatalf("unexpected streamed chunks: %v", chunks)
	}
	if len(tools) != 1 || tools[0] != "read_file" {
		t.Fatalf("unexpected streamed tools: %v", tools)
	}
	if len(statuses) == 0 || statuses[0] != "running" {
		t.Fatalf("expected running status event, got %v", statuses)
	}
	if !remoteExec.HasStartedTask("task-mesh-1") {
		t.Fatal("expected HasStartedTask to be true after completion")
	}
}

func TestMeshRemoteExecutorCancelTurnAndContextCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	clientNode, serverNode := newTestMeshPair(t)
	startedCh := make(chan struct{})
	cancelledCh := make(chan struct{})

	reg := harness.NewRegistry()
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
	turnSrv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{}, nil
	})
	turnSrv.AttachToNode(serverNode)
	t.Cleanup(turnSrv.Close)

	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)

	turnCtx, turnCancel := context.WithCancel(ctx)
	doneCh := make(chan error, 1)
	go func() {
		_, rerr := remoteExec.RunTurn(turnCtx, TurnRequest{
			TaskID:      "task-cancel-1",
			DispatchSeq: 7,
			Bot:         config.BotConfig{ID: "bot-1", Harness: "claude"},
			Prompt:      "hang",
		})
		doneCh <- rerr
	}()

	select {
	case <-startedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("remote turn did not start")
	}

	if err := remoteExec.CancelTurn(ctx, "task-cancel-1", 7, "user cancel"); err != nil {
		t.Fatalf("CancelTurn failed: %v", err)
	}

	select {
	case <-cancelledCh:
	case <-time.After(5 * time.Second):
		t.Fatal("remote turn was not canceled")
	}

	turnCancel()
	select {
	case rerr := <-doneCh:
		if rerr == nil {
			t.Fatal("expected error from canceled turn")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunTurn did not return after cancel")
	}
}

func TestMeshTurnServerFailClosedAuthAndRevocation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	clientNode, serverNode := newTestMeshPair(t)
	invoked := false
	reg := harness.NewRegistry()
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
	if _, err := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID: "task-unauth-1",
		Bot:    config.BotConfig{ID: "bot-1", Harness: "claude"},
		Prompt: "hi",
	}); err == nil {
		t.Fatal("expected fail-closed error when authorizer is nil")
	}
	nilAuthSrv.Close()

	denyAuthSrv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{}, errors.New("peer permission denied")
	})
	denyAuthSrv.AttachToNode(serverNode)
	t.Cleanup(denyAuthSrv.Close)

	_, err := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID: "task-unauth-2",
		Bot:    config.BotConfig{ID: "bot-1", Harness: "claude"},
		Prompt: "hi",
	})
	if err == nil || !strings.Contains(err.Error(), "peer permission denied") {
		t.Fatalf("expected authorization error, got %v", err)
	}
	if invoked {
		t.Fatal("harness must not execute when authorization fails")
	}
}

func TestMeshRemoteExecutorRunShellOverSSH(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	clientNode, serverNode := newTestMeshPair(t)
	wsDir := t.TempDir()
	realWS, err := filepath.EvalSymlinks(wsDir)
	if err != nil {
		realWS = wsDir
	}

	sshSrv, err := mesh.NewSSHServer(serverNode.Identity(), func(peer mesh.PeerID, req mesh.SSHAuthReq) (mesh.SSHPolicy, error) {
		if peer != clientNode.PeerID() {
			return mesh.SSHPolicy{}, errors.New("unauthorized peer")
		}
		if req.Workspace != "" && req.Workspace != wsDir && req.Workspace != realWS {
			return mesh.SSHPolicy{}, errors.New("unauthorized workspace")
		}
		return mesh.SSHPolicy{
			AllowedRoot: realWS,
			WorkDir:     realWS,
			AllowExec:   true,
		}, nil
	})
	if err != nil {
		t.Fatalf("new ssh server: %v", err)
	}
	sshSrv.AttachToNode(serverNode)
	t.Cleanup(func() { _ = sshSrv.Close() })

	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)

	res, err := remoteExec.RunShell(ctx, ShellRequest{
		Command: "printf '%s|%s' \"$PWD\" \"$TEST_VAR\"",
		Cwd:     realWS,
		Env:     map[string]string{"TEST_VAR": "hello 'mesh'"},
	})
	if err != nil {
		t.Fatalf("RunShell failed: %v", err)
	}
	if !res.OK || res.ExitCode != 0 {
		t.Fatalf("expected OK exit 0, got %+v", res)
	}
	if want := realWS + "|hello 'mesh'"; res.Output != want {
		t.Fatalf("expected output %q, got %q", want, res.Output)
	}

	failRes, err := remoteExec.RunShell(ctx, ShellRequest{
		Command: "echo err-out >&2; exit 7",
		Cwd:     realWS,
	})
	if err != nil {
		t.Fatalf("non-zero command should not return transport err: %v", err)
	}
	if failRes.ExitCode != 7 || !strings.Contains(failRes.Output, "err-out") {
		t.Fatalf("unexpected non-zero shell result: %+v", failRes)
	}

	if _, err := remoteExec.RunShell(ctx, ShellRequest{
		Command: "echo bad",
		Env:     map[string]string{"BAD-KEY": "1"},
	}); err == nil {
		t.Fatal("expected invalid env key to fail")
	}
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
			pResp, err := opts.OnPermission(tctx, harness.PermissionRequest{
				ToolName: "bash",
				Summary:  "echo hi",
			})
			if err != nil {
				return nil, err
			}
			qResp, err := opts.OnQuestion(tctx, harness.QuestionRequest{
				Title:  "Target",
				Fields: []harness.QuestionField{{Key: "env", Title: "Env", Type: "string"}},
			})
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
		TaskID:         "task-mesh-pause",
		Bot:            config.BotConfig{ID: "bot-1", Harness: "claude"},
		PermissionMode: config.PermissionModeAsk,
		TimeoutSec:     1,
		Prompt:         "wait past 1s",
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
	if err != nil {
		t.Fatalf("mesh RunTurn failed: %v", err)
	}
	if res == nil || res.Text != "allow_once:prod" {
		t.Fatalf("expected allow_once:prod, got %+v", res)
	}
}

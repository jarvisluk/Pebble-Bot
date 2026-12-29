package execplane

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
	"bot-hub/internal/worktree"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

type capturedNotice struct {
	code    string
	message string
	details map[string]any
}

func TestMeshTurnServerUserEnvSetupRedactionAndGates(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	clientNode, serverNode := newTestMeshPair(t)
	wsDir := t.TempDir()
	stateDir := t.TempDir()
	setupMarker := filepath.Join(wsDir, "setup-runs.log")

	var mu sync.Mutex
	var lastBotEnv, lastExtraEnv map[string]string
	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			lastBotEnv = cloneStringMap(opts.Bot.Env)
			lastExtraEnv = cloneStringMap(opts.ExtraEnv)
			mu.Unlock()
			secret := opts.Bot.Env["VAULT_API_KEY"]
			if opts.OnText != nil && secret != "" {
				// Split secret across chunks to test streaming cross-chunk redaction.
				mid := len(secret) / 2
				opts.OnText("leaked:" + secret[:mid])
				opts.OnText(secret[mid:] + ":end")
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "mesh-sess-1",
				Text:      "final:" + secret + ":done",
			}, nil
		},
	})

	var policyMu sync.Mutex
	curPolicy := MeshTurnAuthPolicy{
		AllowedWorkdir:    wsDir,
		PermissionCeiling: config.PermissionModeAuto,
		AllowExec:         true,
		StateDir:          stateDir,
	}
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	turnSrv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		policyMu.Lock()
		defer policyMu.Unlock()
		return curPolicy, nil
	})
	turnSrv.AttachToNode(serverNode)
	t.Cleanup(turnSrv.Close)

	remoteExec := NewMeshRemoteExecutor("peer-mesh", serverNode.PeerID(), clientNode, nil)

	const secretVal = "sk-mesh-ultra-secret-987654"
	setupCmd := fmt.Sprintf(`printf "run:%%s:%%s\n" "$VAULT_API_KEY" "${PEBBLE_API_TOKEN:-NONE}" >> %q`, setupMarker)

	// 1. Positive turn 1: UserEnv + SensitiveEnvKeys + SetupCommand + blocked key notice + caps + redaction.
	var notices []capturedNotice
	var gotCaps []string
	var streamed strings.Builder
	res, err := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID:         "tsk-mesh-env-1",
		DispatchSeq:    1,
		Bot:            config.BotConfig{ID: "bot-env", Harness: "claude"},
		Prompt:         "turn 1",
		PermissionMode: config.PermissionModeAuto,
		ExtraEnv:       map[string]string{"PEBBLE_API_TOKEN": "ctrl-token-1", "PEBBLE_TASK_ID": "tsk-mesh-env-1"},
		UserEnv: map[string]string{
			"VAULT_API_KEY":    secretVal,
			"CUSTOM_MODE":      "fast",
			"PEBBLE_API_TOKEN": "hijack-token",
			"LD_PRELOAD":       "/tmp/evil.so",
		},
		SensitiveEnvKeys: []string{"VAULT_API_KEY"},
		SetupCommand:     setupCmd,
		OnText:           func(chunk string) { streamed.WriteString(chunk) },
		OnNotice: func(code, message string, details map[string]any) {
			notices = append(notices, capturedNotice{code: code, message: message, details: details})
		},
		OnRemoteCaps: func(caps []string) { gotCaps = caps },
	})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	if !slices.Contains(gotCaps, protocol.CapNodeRemoteEnv) || !slices.Contains(gotCaps, protocol.CapNodeRemoteSetup) {
		t.Fatalf("expected remote env & setup caps, got %v", gotCaps)
	}
	if strings.Contains(streamed.String(), secretVal) {
		t.Fatalf("secret leaked in streamed output: %q", streamed.String())
	}
	if strings.Contains(res.Text, secretVal) {
		t.Fatalf("secret leaked in final text: %q", res.Text)
	}
	mu.Lock()
	gotBotEnv, gotExtraEnv := lastBotEnv, lastExtraEnv
	mu.Unlock()
	if gotBotEnv["VAULT_API_KEY"] != secretVal || gotBotEnv["CUSTOM_MODE"] != "fast" {
		t.Fatalf("expected filtered userEnv in Bot.Env, got %+v", gotBotEnv)
	}
	if _, blocked := gotBotEnv["PEBBLE_API_TOKEN"]; blocked {
		t.Fatalf("PEBBLE_API_TOKEN must not enter Bot.Env: %+v", gotBotEnv)
	}
	if _, blocked := gotBotEnv["LD_PRELOAD"]; blocked {
		t.Fatalf("LD_PRELOAD must not enter Bot.Env: %+v", gotBotEnv)
	}
	if gotExtraEnv["PEBBLE_API_TOKEN"] != "ctrl-token-1" {
		t.Fatalf("control-plane ExtraEnv must be preserved, got %+v", gotExtraEnv)
	}
	rawMarker, err := os.ReadFile(setupMarker)
	tbFailIf(t, err != nil, "expected setup marker file: %v", err)
	lines := strings.Split(strings.TrimSpace(string(rawMarker)), "\n")
	if len(lines) != 1 || lines[0] != "run:"+secretVal+":NONE" {
		t.Fatalf("unexpected setup marker output (must see UserEnv and NOT PEBBLE_API_TOKEN): %q", string(rawMarker))
	}
	sawBlockedNotice := false
	for _, n := range notices {
		if n.code == protocol.NoticeRemoteEnvKeysBlocked {
			sawBlockedNotice = true
			if strings.Contains(n.message, "hijack-token") || strings.Contains(n.message, "/tmp/evil.so") {
				t.Fatalf("blocked notice leaked env values: %+v", n)
			}
		}
	}
	if !sawBlockedNotice {
		t.Fatalf("expected %s notice, got %+v", protocol.NoticeRemoteEnvKeysBlocked, notices)
	}

	// 2. Follow-up turn 2 hits BootstrapManager stamp cache (setup command must NOT run a second time).
	_, err = remoteExec.RunTurn(ctx, TurnRequest{
		TaskID:           "tsk-mesh-env-1",
		DispatchSeq:      2,
		IsFollowUp:       true,
		Bot:              config.BotConfig{ID: "bot-env", Harness: "claude"},
		Prompt:           "turn 2",
		PermissionMode:   config.PermissionModeAuto,
		UserEnv:          map[string]string{"VAULT_API_KEY": secretVal},
		SensitiveEnvKeys: []string{"VAULT_API_KEY"},
		SetupCommand:     setupCmd,
	})
	tbFailIf(t, err != nil, "turn 2 failed: %v", err)
	rawMarker2, err := os.ReadFile(setupMarker)
	tbFailIf(t, err != nil, "read setup marker after turn 2: %v", err)
	if gotLines := strings.Split(strings.TrimSpace(string(rawMarker2)), "\n"); len(gotLines) != 1 {
		t.Fatalf("expected setup command stamp cache hit on turn 2, got %d lines: %q", len(gotLines), string(rawMarker2))
	}

	// 3. Negative SetupCommand gates.
	gateCases := []struct {
		name      string
		policy    MeshTurnAuthPolicy
		permMode  string
		wantCode  string
	}{
		{
			name:     "no_exec_perm",
			policy:   MeshTurnAuthPolicy{AllowedWorkdir: wsDir, PermissionCeiling: config.PermissionModeAuto, AllowExec: false, StateDir: stateDir},
			permMode: config.PermissionModeAuto,
			wantCode: protocol.NoticeRemoteSetupSkippedNoExecPerm,
		},
		{
			name:     "plan_mode_requested",
			policy:   MeshTurnAuthPolicy{AllowedWorkdir: wsDir, PermissionCeiling: config.PermissionModeAuto, AllowExec: true, StateDir: stateDir},
			permMode: config.PermissionModePlan,
			wantCode: protocol.NoticeRemoteSetupSkippedPlanMode,
		},
		{
			name:     "plan_mode_ceiling_clamp",
			policy:   MeshTurnAuthPolicy{AllowedWorkdir: wsDir, PermissionCeiling: config.PermissionModePlan, AllowExec: true, StateDir: stateDir},
			permMode: config.PermissionModeAuto,
			wantCode: protocol.NoticeRemoteSetupSkippedPlanMode,
		},
		{
			name:     "scratch_dir",
			policy:   MeshTurnAuthPolicy{UseScratchDir: true, PermissionCeiling: config.PermissionModeAuto, AllowExec: true, StateDir: stateDir},
			permMode: config.PermissionModeAuto,
			wantCode: protocol.NoticeRemoteSetupSkippedScratchDir,
		},
	}
	for i, tc := range gateCases {
		t.Run(tc.name, func(t *testing.T) {
			gateMarker := filepath.Join(wsDir, "gate-"+tc.name+".log")
			policyMu.Lock()
			curPolicy = tc.policy
			policyMu.Unlock()
			var gateNotices []capturedNotice
			_, gErr := remoteExec.RunTurn(ctx, TurnRequest{
				TaskID:         fmt.Sprintf("tsk-gate-%d", i),
				DispatchSeq:    1,
				Bot:            config.BotConfig{ID: "bot-gate-" + tc.name, Harness: "claude"},
				Prompt:         "gate check",
				PermissionMode: tc.permMode,
				SetupCommand:   fmt.Sprintf("echo ran > %q", gateMarker),
				OnNotice: func(code, message string, details map[string]any) {
					gateNotices = append(gateNotices, capturedNotice{code: code, message: message, details: details})
				},
			})
			tbFailIf(t, gErr != nil, "gate case %s failed unexpectedly: %v", tc.name, gErr)
			if _, statErr := os.Stat(gateMarker); statErr == nil {
				t.Fatalf("gate case %s executed SetupCommand when it should have been skipped", tc.name)
			}
			found := false
			for _, n := range gateNotices {
				if n.code == tc.wantCode {
					found = true
				}
			}
			if !found {
				t.Fatalf("gate case %s expected notice %q, got %+v", tc.name, tc.wantCode, gateNotices)
			}
		})
	}

	// 4. SetupCommand failure: redacts secret; worker continues, routine aborts.
	policyMu.Lock()
	curPolicy = MeshTurnAuthPolicy{AllowedWorkdir: wsDir, PermissionCeiling: config.PermissionModeAuto, AllowExec: true, StateDir: stateDir}
	policyMu.Unlock()
	failCmd := `echo "bad token=$VAULT_API_KEY" >&2; exit 42`

	var workerNotices []capturedNotice
	_, wErr := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID:           "tsk-setup-fail-worker",
		DispatchSeq:      1,
		Bot:              config.BotConfig{ID: "bot-fail-w", Harness: "claude"},
		Prompt:           "worker setup fail",
		PermissionMode:   config.PermissionModeAuto,
		ExtraEnv:         map[string]string{"PEBBLE_TASK_KIND": "worker"},
		UserEnv:          map[string]string{"VAULT_API_KEY": secretVal},
		SensitiveEnvKeys: []string{"VAULT_API_KEY"},
		SetupCommand:     failCmd,
		OnNotice: func(code, message string, details map[string]any) {
			workerNotices = append(workerNotices, capturedNotice{code: code, message: message, details: details})
		},
	})
	tbFailIf(t, wErr != nil, "worker turn should continue on setup failure, got %v", wErr)
	sawFailNotice := false
	for _, n := range workerNotices {
		if n.code == protocol.NoticeRemoteSetupFailed {
			sawFailNotice = true
			if strings.Contains(n.message, secretVal) {
				t.Fatalf("setup failure notice leaked secret: %q", n.message)
			}
		}
	}
	if !sawFailNotice {
		t.Fatalf("expected %s notice for worker, got %+v", protocol.NoticeRemoteSetupFailed, workerNotices)
	}

	var routineNotices []capturedNotice
	_, rErr := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID:           "tsk-setup-fail-routine",
		DispatchSeq:      1,
		Bot:              config.BotConfig{ID: "bot-fail-r", Harness: "claude"},
		Prompt:           "routine setup fail",
		PermissionMode:   config.PermissionModeAuto,
		ExtraEnv:         map[string]string{"PEBBLE_TASK_KIND": "routine"},
		UserEnv:          map[string]string{"VAULT_API_KEY": secretVal},
		SensitiveEnvKeys: []string{"VAULT_API_KEY"},
		SetupCommand:     failCmd,
		OnNotice: func(code, message string, details map[string]any) {
			routineNotices = append(routineNotices, capturedNotice{code: code, message: message, details: details})
		},
	})
	if rErr == nil {
		t.Fatal("expected routine turn to abort when remote setup fails")
	}
	if strings.Contains(rErr.Error(), secretVal) {
		t.Fatalf("routine setup error leaked secret: %q", rErr.Error())
	}
	if len(routineNotices) == 0 || routineNotices[0].code != protocol.NoticeRemoteSetupFailed {
		t.Fatalf("expected %s notice for routine, got %+v", protocol.NoticeRemoteSetupFailed, routineNotices)
	}
}

func initTestGitRepo(t *testing.T, dir string) {
	t.Helper()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	run("init")
	if err := os.MkdirAll(filepath.Join(dir, "pkg", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pkg", "sub", "hello.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "init")
}

func TestMeshTurnServerIsolatedWorktreeGuardsSubdirAndCheckpoint(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	clientNode, serverNode := newTestMeshPair(t)
	repoDir := t.TempDir()
	initTestGitRepo(t, repoDir)
	stateDir := t.TempDir()
	locker := worktree.NewLocker()

	subDir := filepath.Join(repoDir, "pkg", "sub")
	prep, err := worktree.Prepare(ctx, locker, worktree.PrepareRequest{
		TaskID:    "tsk-mesh-wt-1",
		StateDir:  stateDir,
		BaseDir:   subDir,
		Isolation: worktree.IsolationWorktree,
	})
	tbFailIf(t, err != nil, "prepare worktree: %v", err)

	var seenMu sync.Mutex
	var seenWorkspace string
	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			seenMu.Lock()
			seenWorkspace = opts.Bot.Workspace
			seenMu.Unlock()
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "hello.txt"), []byte("v2-from-mesh\n"), 0o644); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "wt-sess-1", Text: "edited"}, nil
		},
	})

	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	turnSrv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, start *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		if start.WorktreePath == "" {
			return MeshTurnAuthPolicy{AllowedWorkdir: repoDir, AllowExec: true, StateDir: stateDir}, nil
		}
		return MeshTurnAuthPolicy{
			AllowedWorkdir:    prep.WorktreePath,
			BaseWorkdir:       subDir,
			PermissionCeiling: config.PermissionModeAuto,
			AllowExec:         true,
			StateDir:          stateDir,
		}, nil
	})
	turnSrv.AttachToNode(serverNode)
	t.Cleanup(turnSrv.Close)

	remoteExec := NewMeshRemoteExecutor("peer-wt", serverNode.PeerID(), clientNode, nil)

	// Negative: empty WorktreePath with Isolation=worktree must be rejected without touching repoDir.
	_, err = remoteExec.RunTurn(ctx, TurnRequest{
		TaskID:         "tsk-mesh-wt-empty",
		DispatchSeq:    1,
		Bot:            config.BotConfig{ID: "bot-wt", Harness: "claude"},
		Prompt:         "should reject",
		Isolation:      worktree.IsolationWorktree,
		WorktreePath:   "",
		PermissionMode: config.PermissionModeAuto,
	})
	if err == nil || !strings.Contains(err.Error(), "isolated task workspace") {
		t.Fatalf("expected isolated task workspace error when WorktreePath is empty, got %v", err)
	}

	// Positive: subdirectory alignment + automatic checkpoint emission after turn.
	var gotCkpt string
	res, err := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID:         "tsk-mesh-wt-1",
		DispatchSeq:    1,
		Bot:            config.BotConfig{ID: "bot-wt", Harness: "claude"},
		Prompt:         "edit file",
		Isolation:      worktree.IsolationWorktree,
		WorktreePath:   prep.WorktreePath,
		WorktreeBranch: prep.Branch,
		BaseRef:        prep.BaseRef,
		PermissionMode: config.PermissionModeAuto,
		OnCheckpoint:   func(ref string) { gotCkpt = ref },
	})
	tbFailIf(t, err != nil, "mesh worktree turn failed: %v", err)
	tbFailIf(t, res == nil || res.Text != "edited", "unexpected res: %+v", res)
	wantSub := filepath.Join(prep.WorktreePath, "pkg", "sub")
	seenMu.Lock()
	gotWorkspace := seenWorkspace
	seenMu.Unlock()
	if worktree.EvalCleanPath(gotWorkspace) != worktree.EvalCleanPath(wantSub) {
		t.Fatalf("expected mesh turn subdir %q, got %q", wantSub, gotWorkspace)
	}
	if strings.TrimSpace(gotCkpt) == "" {
		t.Fatal("expected MeshTurnServer to capture and emit checkpoint ref after turn")
	}
}

type fakeSemiColdBridge struct {
	mu          sync.Mutex
	startCount  atomic.Int32
	sendCount   atomic.Int32
	lastStart   TurnRequest
	cb          RemoteTurnCallbacks
	syncErrOnce bool
}

func (b *fakeSemiColdBridge) InspectPeer(_ context.Context, peerID string) (PeerCapability, bool) {
	return PeerCapability{PeerID: peerID, Online: true, HasAgent: true}, true
}
func (b *fakeSemiColdBridge) StartTurn(_ context.Context, _ string, req TurnRequest, cb RemoteTurnCallbacks) error {
	b.mu.Lock()
	b.lastStart = req
	b.cb = cb
	b.mu.Unlock()
	n := b.startCount.Add(1)
	go func() {
		cb.OnEvent(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventStatus, Status: "running"})
		cb.OnEvent(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventDone, SessionID: "sess-1", Text: fmt.Sprintf("started-%d", n)})
	}()
	return nil
}
func (b *fakeSemiColdBridge) SendTurn(_ context.Context, _ string, req TurnRequest) error {
	b.sendCount.Add(1)
	b.mu.Lock()
	syncErr := b.syncErrOnce
	b.syncErrOnce = false
	cb := b.cb
	b.mu.Unlock()
	if syncErr {
		return errors.New("unknown remote agent task")
	}
	go func() {
		cb.OnEvent(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventError, Error: fmt.Sprintf("unknown remote task %q", req.TaskID)})
	}()
	return nil
}
func (b *fakeSemiColdBridge) CancelTurn(_ context.Context, _, _ string, _ int64, _ string) error {
	return nil
}
func (b *fakeSemiColdBridge) RunShell(_ context.Context, _ string, _ ShellRequest) (*ShellResult, error) {
	return nil, errors.New("unsupported")
}

func TestRemoteNodeExecutorSemiColdUnknownTaskFallback(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	bridge := &fakeSemiColdBridge{}
	exec := NewRemoteNodeExecutor("node-semi", bridge)

	// Turn 1: initial start marks task as started.
	r1, err := exec.RunTurn(ctx, TurnRequest{
		TaskID: "tsk-semi-1", DispatchSeq: 1, Bot: config.BotConfig{ID: "b1"}, Prompt: "t1",
		Isolation: worktree.IsolationWorktree, WorktreePath: "/managed/worktrees/tsk-semi-1", WorktreeBranch: "feat/x", BaseRef: "refs/pebble/base/tsk-semi-1",
	})
	tbFailIf(t, err != nil || r1.Text != "started-1", "turn 1: res=%+v err=%v", r1, err)

	// Turn 2: remote node restarted/evicted -> async RemoteEventError("unknown remote task") -> transparent StartTurn fallback!
	r2, err := exec.RunTurn(ctx, TurnRequest{
		TaskID: "tsk-semi-1", DispatchSeq: 2, IsFollowUp: true, SessionID: "sess-1", Bot: config.BotConfig{ID: "b1"}, Prompt: "t2",
		Isolation: worktree.IsolationWorktree, WorktreePath: "/managed/worktrees/tsk-semi-1", WorktreeBranch: "feat/x", BaseRef: "refs/pebble/base/tsk-semi-1",
	})
	tbFailIf(t, err != nil || r2.Text != "started-2", "turn 2 async fallback failed: res=%+v err=%v", r2, err)
	if bridge.sendCount.Load() != 1 || bridge.startCount.Load() != 2 {
		t.Fatalf("expected 1 SendTurn and 2 StartTurn calls, got send=%d start=%d", bridge.sendCount.Load(), bridge.startCount.Load())
	}
	bridge.mu.Lock()
	ls := bridge.lastStart
	bridge.mu.Unlock()
	if ls.SessionID != "sess-1" || ls.WorktreePath != "/managed/worktrees/tsk-semi-1" || ls.WorktreeBranch != "feat/x" || ls.BaseRef != "refs/pebble/base/tsk-semi-1" || ls.IsFollowUp {
		t.Fatalf("fallback StartTurn lost worktree/session context: %+v", ls)
	}

	// Turn 3: synchronous "unknown remote agent task" error -> transparent StartTurn fallback!
	bridge.mu.Lock()
	bridge.syncErrOnce = true
	bridge.mu.Unlock()
	r3, err := exec.RunTurn(ctx, TurnRequest{
		TaskID: "tsk-semi-1", DispatchSeq: 3, IsFollowUp: true, SessionID: "sess-1", Bot: config.BotConfig{ID: "b1"}, Prompt: "t3",
		Isolation: worktree.IsolationWorktree, WorktreePath: "/managed/worktrees/tsk-semi-1",
	})
	tbFailIf(t, err != nil || r3.Text != "started-3", "turn 3 sync fallback failed: res=%+v err=%v", r3, err)
}

func TestMeshRemoteExecutorLegacyPeerWithoutCaps(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	clientNode, serverNode := newTestMeshPair(t)
	// Simulate an older Mesh peer that ignores unknown start fields and emits status without Caps.
	serverNode.HandleStream(mesh.StreamAgentTurn, func(_ context.Context, _ mesh.PeerID, stream io.ReadWriteCloser) {
		defer func() { _ = stream.Close() }()
		br := bufio.NewReaderSize(stream, meshTurnIOBufSize)
		fw := &meshTurnFrameWriter{w: stream}
		f, err := readMeshTurnFrame(br)
		if err != nil || f.Start == nil {
			return
		}
		_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameStatus, TaskID: f.Start.TaskID, DispatchSeq: f.Start.DispatchSeq, Text: "running"})
		_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameDone, TaskID: f.Start.TaskID, DispatchSeq: f.Start.DispatchSeq, Result: &harness.TurnResult{BotID: f.Start.Bot.ID, Text: "old-mesh-ok"}})
	})

	remoteExec := NewMeshRemoteExecutor("old-mesh-peer", serverNode.PeerID(), clientNode, nil)
	var capsCalled bool
	var gotCaps []string
	res, err := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID:       "tsk-old-mesh",
		DispatchSeq:  1,
		Bot:          config.BotConfig{ID: "bot-old", Harness: "claude"},
		Prompt:       "hi",
		UserEnv:      map[string]string{"FOO": "bar"},
		SetupCommand: "echo hi",
		OnRemoteCaps: func(caps []string) {
			capsCalled = true
			gotCaps = caps
		},
	})
	tbFailIf(t, err != nil || res == nil || res.Text != "old-mesh-ok", "legacy mesh turn failed: res=%+v err=%v", res, err)
	if !capsCalled || len(gotCaps) != 0 {
		t.Fatalf("expected OnRemoteCaps called with empty caps for legacy mesh peer, called=%v caps=%v", capsCalled, gotCaps)
	}
}

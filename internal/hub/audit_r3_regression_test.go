package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func boolPtrR3(v bool) *bool { return &v }

// M2-P1-1: Coordinator cannot grant allow_always; sessionAllow is scoped by (botID, deviceID, taskScope);
// AskQuestionForTask enforces bounded timeout and clean cancellation.
func TestM2P1_1_CoordinatorAllowAlwaysRejectedScopedSessionAllowAndQuestionTimeout(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&taskTestHarness{
		kind: "r3fake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		Bots: []config.BotConfig{
			{
				ID:                    "ops",
				Name:                  "Ops",
				Workspace:             filepath.Join(tmp, "workspaces", "ops"),
				Harness:               "r3fake",
				PermissionMode:        config.PermissionModeAsk,
				CoordinatorCanApprove: boolPtrR3(true),
			},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	bot, _ := h.GetBot("ops")
	req := harness.PermissionRequest{
		ToolName: "bash",
		Kind:     "shell",
		Summary:  "echo hi",
		Options: []harness.PermissionOption{
			{ID: "real_once", Kind: "allow_once", Label: "Allow once"},
			{ID: "session_allow", Kind: "allow_always", Label: "Allow for session"},
			{ID: "deny", Kind: "reject", Label: "Deny"},
		},
	}

	// 1. Coordinator MUST NOT be able to reply with allow_always.
	resCh := make(chan harness.PermissionResponse, 1)
	go func() {
		r, _ := h.RequestApprovalForTask(context.Background(), bot, "tsk-coord", "local", config.PermissionModeAsk, req)
		resCh <- r
	}()
	var aprID string
	waitForHubCondition(t, 2*time.Second, func() bool {
		list := h.ListApprovals("ops")
		if len(list) == 1 {
			aprID = list[0].ID
			return true
		}
		return false
	}, "pending coordinator approval")

	if _, err := h.ReplyApprovalAsCoordinator("ops", aprID, "allow_always", "session_allow", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for coordinator allow_always, got %v", err)
	}
	// Approval must still be pending after rejected allow_always; allow_once succeeds.
	if _, err := h.ReplyApprovalAsCoordinator("ops", aprID, "allow_once", "session_allow", ""); err != nil {
		t.Fatalf("coordinator allow_once failed: %v", err)
	}
	gotCoord := <-resCh
	if gotCoord.Decision != "allow_once" || gotCoord.OptionID == "session_allow" {
		t.Fatalf("unexpected coordinator approval response: %+v", gotCoord)
	}

	// 2. Human allow_always on (bot=ops, device=local, task=tsk-1) auto-approves ONLY (ops, local, tsk-1).
	humanDone := make(chan harness.PermissionResponse, 1)
	go func() {
		r, _ := h.RequestApprovalForTask(context.Background(), bot, "tsk-1", "local", config.PermissionModeAsk, req)
		humanDone <- r
	}()
	var apr2 string
	waitForHubCondition(t, 2*time.Second, func() bool {
		list := h.ListApprovals("ops")
		if len(list) == 1 {
			apr2 = list[0].ID
			return true
		}
		return false
	}, "pending human approval")
	if _, err := h.ReplyApproval(apr2, "allow_always", "session_allow", ""); err != nil {
		t.Fatalf("human ReplyApproval allow_always failed: %v", err)
	}
	<-humanDone

	// Same (bot, local, tsk-1) must hit sessionAllow immediately.
	ctxFast, cancelFast := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancelFast()
	autoResp, err := h.RequestApprovalForTask(ctxFast, bot, "tsk-1", "local", config.PermissionModeAsk, req)
	if err != nil || autoResp.Decision != "allow_once" {
		t.Fatalf("expected sessionAllow hit on same (bot, local, tsk-1), got %+v err=%v", autoResp, err)
	}

	// Main lane (taskID="") MUST NOT inherit task-scoped allow_always.
	ctxMain, cancelMain := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelMain()
	if _, err := h.RequestApproval(ctxMain, bot, config.PermissionModeAsk, req); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected main lane to prompt (not inherit task sessionAllow), got err=%v", err)
	}

	// Different task (tsk-2) MUST NOT inherit tsk-1 allow_always.
	ctxT2, cancelT2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelT2()
	if _, err := h.RequestApprovalForTask(ctxT2, bot, "tsk-2", "local", config.PermissionModeAsk, req); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected tsk-2 to prompt (not inherit tsk-1 sessionAllow), got err=%v", err)
	}

	// Different device (remote-mac) on same task MUST NOT inherit local allow_always.
	ctxRem, cancelRem := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelRem()
	if _, err := h.RequestApprovalForTask(ctxRem, bot, "tsk-1", "remote-mac", config.PermissionModeAsk, req); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected remote device to prompt (not inherit local sessionAllow), got err=%v", err)
	}

	// 3. AskQuestionForTask must time out cleanly rather than hanging indefinitely.
	origTimeout := questionWaitTimeout
	questionWaitTimeout = 40 * time.Millisecond
	t.Cleanup(func() { questionWaitTimeout = origTimeout })

	qResp, qErr := h.AskQuestionForTask(context.Background(), bot, "", "local", harness.QuestionRequest{
		Title:  "Need input",
		Fields: []harness.QuestionField{{Key: "k", Title: "K", Type: "string"}},
	})
	if qErr != nil || !qResp.Cancelled || !strings.Contains(qResp.Message, "timed out") {
		t.Fatalf("expected bounded question timeout, got resp=%+v err=%v", qResp, qErr)
	}
	if len(h.ListQuestions("ops")) != 0 {
		t.Fatalf("expected timed-out question removed from hub, got %+v", h.ListQuestions("ops"))
	}
}

// M2-P1-2: SendToTask rejects desktop/routine tasks, resets InjectedAt, sets run.finishing before finalizeTaskFailed,
// and surfaces queued follow-ups on turn failure.
func TestM2P1_2_SendToTaskWorkerOnlyResetInjectedAtAndFinishingOnError(t *testing.T) {
	t.Parallel()
	turn1Started := make(chan struct{})
	releaseTurn1 := make(chan struct{})
	var calls atomic.Int32

	th := &taskTestHarness{
		kind: "r3task",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := calls.Add(1)
			if opts.Prompt == "fail-turn-1" {
				close(turn1Started)
				<-releaseTurn1
				return nil, errors.New("synthetic turn failure")
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: fmt.Sprintf("ses-%d", n),
				Text:      "ok:" + opts.Prompt,
			}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)

	// 1. Desktop task MUST reject SendToTask so computer_use sandbox cannot be stripped.
	deskTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:          "ops",
		Kind:           state.TaskKindDesktop,
		Prompt:         "click button",
		PermissionMode: config.PermissionModeAuto,
		MCPRole:        "computer_use",
		Delivery:       state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask desktop: %v", err)
	}
	if _, err := h.WaitTask(context.Background(), deskTask.ID); err != nil {
		t.Fatalf("WaitTask desktop: %v", err)
	}
	if _, err := h.SendToTask(context.Background(), deskTask.ID, "escalate"); err == nil {
		t.Fatal("expected SendToTask on desktop task to be rejected")
	}

	// 2. Routine task MUST reject SendToTask.
	routineTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Kind:     state.TaskKindRoutine,
		Prompt:   "daily digest",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask routine: %v", err)
	}
	if _, err := h.WaitTask(context.Background(), routineTask.ID); err != nil {
		t.Fatalf("WaitTask routine: %v", err)
	}
	if _, err := h.SendToTask(context.Background(), routineTask.ID, "followup"); err == nil {
		t.Fatal("expected SendToTask on routine task to be rejected")
	}

	// 3. Worker task reactivated by SendToTask resets InjectedAt.
	workerTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Prompt:   "initial work",
		Delivery: state.TaskDeliveryReceipt,
	})
	if err != nil {
		t.Fatalf("SpawnTask worker: %v", err)
	}
	if _, err := h.WaitTask(context.Background(), workerTask.ID); err != nil {
		t.Fatalf("WaitTask worker: %v", err)
	}
	if err := store.MarkReceiptsInjected([]string{workerTask.ID}); err != nil {
		t.Fatalf("MarkReceiptsInjected: %v", err)
	}
	before, _, _ := store.GetBotTask(workerTask.ID)
	if before.InjectedAt == "" {
		t.Fatal("expected InjectedAt to be set before reactivation")
	}
	reactivated, err := h.SendToTask(context.Background(), workerTask.ID, "second pass")
	if err != nil {
		t.Fatalf("SendToTask worker: %v", err)
	}
	if reactivated.InjectedAt != "" {
		t.Fatalf("expected InjectedAt reset on reactivation, got %q", reactivated.InjectedAt)
	}
	if _, err := h.WaitTask(context.Background(), workerTask.ID); err != nil {
		t.Fatalf("WaitTask worker turn 2: %v", err)
	}

	// 4. Queued follow-ups when a turn fails must be surfaced (never silently dropped) and subsequent SendToTask must reactivate cleanly.
	failTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Prompt:   "fail-turn-1",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask fail-turn-1: %v", err)
	}
	<-turn1Started
	if _, err := h.SendToTask(context.Background(), failTask.ID, "queued-while-failing"); err != nil {
		t.Fatalf("SendToTask queued follow-up: %v", err)
	}
	close(releaseTurn1)
	failed, err := h.WaitTask(context.Background(), failTask.ID)
	if err != nil || failed.Status != state.TaskStatusFailed {
		t.Fatalf("expected failed status, got %+v err=%v", failed, err)
	}
	if !strings.Contains(failed.Error, "1 queued follow-up") {
		t.Fatalf("expected dropped queued follow-up surfaced in error, got %q", failed.Error)
	}
	// Follow-up sent after failure must reactivate cleanly and complete.
	if _, err := h.SendToTask(context.Background(), failTask.ID, "recover-turn"); err != nil {
		t.Fatalf("SendToTask after failure: %v", err)
	}
	recovered, err := h.WaitTask(context.Background(), failTask.ID)
	if err != nil || recovered.Status != state.TaskStatusCompleted || recovered.Output != "ok:recover-turn" {
		t.Fatalf("expected recovered completion, got %+v err=%v", recovered, err)
	}
}

func runGitCmdR3(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=test@local",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=test@local",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

// M2-P1-3: Baseline commit diff for committed worktree edits, binary/CRLF/dirty preservation on current isolation,
// diff size truncation & error propagation, and RollbackTask/SendToTask serialization + isolation guard.
func TestM2P1_3_WorktreeBaselineBinaryDiffErrorPropagationAndRollbackLock(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}

	repo := t.TempDir()
	runGitCmdR3(t, repo, "init")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("line1\r\nline2\r\n\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "user.txt"), []byte("clean\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmdR3(t, repo, "add", "-A")
	runGitCmdR3(t, repo, "commit", "--no-verify", "-m", "chore: initial")
	baseSHA := runGitCmdR3(t, repo, "rev-parse", "HEAD")

	blockRun := make(chan struct{})
	runStarted := make(chan struct{})
	binaryPayload := []byte{0x00, 0x01, 0x02, 0xff, 'P', 'N', 'G', 0x0d, 0x0a, 0x00, 0x7f}

	th := &taskTestHarness{
		kind: "wt3",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch opts.Prompt {
			case "commit-in-worktree":
				// Agent modifies files AND makes a git commit inside the worktree.
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "committed.txt"), []byte("agent commit\n"), 0o644); err != nil {
					return nil, err
				}
				cmd := exec.Command("git", "-C", opts.Bot.Workspace, "add", "committed.txt")
				if out, err := cmd.CombinedOutput(); err != nil {
					return nil, fmt.Errorf("git add: %v %s", err, out)
				}
				cmd2 := exec.Command("git", "-C", opts.Bot.Workspace, "commit", "--no-verify", "-m", "chore: agent change")
				cmd2.Env = append(os.Environ(),
					"GIT_AUTHOR_NAME=Agent", "GIT_AUTHOR_EMAIL=a@local",
					"GIT_COMMITTER_NAME=Agent", "GIT_COMMITTER_EMAIL=a@local",
				)
				if out, err := cmd2.CombinedOutput(); err != nil {
					return nil, fmt.Errorf("git commit: %v %s", err, out)
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "committed"}, nil

			case "current-binary-and-crlf":
				// Modify CRLF file with trailing blank lines and add a binary file.
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "base.txt"), []byte("line1\r\nchanged\r\n\r\n\r\n"), 0o644); err != nil {
					return nil, err
				}
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "blob.bin"), binaryPayload, 0o644); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "edited"}, nil

			case "hold-active":
				close(runStarted)
				<-blockRun
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "held"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)

	// 1. Worktree task that runs `git commit`: GetTaskDiff must show committed edits, RollbackTask must reset to baseline.
	wtTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "commit-in-worktree",
		Workdir:   repo,
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask worktree: %v", err)
	}
	doneWT, err := h.WaitTask(context.Background(), wtTask.ID)
	if err != nil || doneWT.Status != state.TaskStatusCompleted {
		t.Fatalf("WaitTask worktree: %+v err=%v", doneWT, err)
	}
	diffWT, err := h.GetTaskDiff(context.Background(), wtTask.ID)
	if err != nil {
		t.Fatalf("GetTaskDiff worktree: %v", err)
	}
	if len(diffWT.Files) != 1 || diffWT.Files[0].Path != "committed.txt" {
		t.Fatalf("expected committed.txt in worktree diff against baseline, got %+v", diffWT.Files)
	}
	if _, err := h.RollbackTask(context.Background(), wtTask.ID, false); err != nil {
		t.Fatalf("RollbackTask(removeWorktree=false): %v", err)
	}
	if gotSHA := runGitCmdR3(t, doneWT.WorktreePath, "rev-parse", "HEAD"); gotSHA != baseSHA {
		t.Fatalf("expected worktree HEAD reset to pre-task baseline %s, got %s", baseSHA, gotSHA)
	}
	if _, err := os.Stat(filepath.Join(doneWT.WorktreePath, "committed.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected committed.txt removed after rollback")
	}

	// Removing worktree MUST block subsequent SendToTask rather than silently executing in main repo.
	if _, err := h.RollbackTask(context.Background(), wtTask.ID, true); err != nil {
		t.Fatalf("RollbackTask(removeWorktree=true): %v", err)
	}
	if _, err := h.SendToTask(context.Background(), wtTask.ID, "followup after remove"); err == nil {
		t.Fatal("expected SendToTask rejected after worktree removal")
	}

	// 2. Current isolation on dirty repo: preserve pre-existing uncommitted user.txt while reverting binary + CRLF edits.
	dirtyContent := []byte("pre-existing user draft\n")
	if err := os.WriteFile(filepath.Join(repo, "user.txt"), dirtyContent, 0o644); err != nil {
		t.Fatal(err)
	}
	curTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     "ops",
		Prompt:    "current-binary-and-crlf",
		Workdir:   repo,
		Isolation: state.TaskIsolationCurrent,
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask current: %v", err)
	}
	doneCur, err := h.WaitTask(context.Background(), curTask.ID)
	if err != nil || doneCur.Status != state.TaskStatusCompleted {
		t.Fatalf("WaitTask current: %+v err=%v", doneCur, err)
	}
	diffCur, err := h.GetTaskDiff(context.Background(), curTask.ID)
	if err != nil {
		t.Fatalf("GetTaskDiff current: %v", err)
	}
	for _, f := range diffCur.Files {
		if f.Path == "user.txt" {
			t.Fatalf("pre-existing dirty user.txt must NOT appear in task diff: %+v", diffCur.Files)
		}
	}
	if !strings.Contains(diffCur.Patch, "GIT binary patch") {
		t.Fatalf("expected --binary patch in GetTaskDiff, got:\n%s", diffCur.Patch)
	}

	// GetTaskDiff respects maxTaskDiffBytes truncation for UI previews, while RollbackTask
	// streams `git diff --binary | git apply -R` directly with NO 4 MiB cap!
	origCap := maxTaskDiffBytes
	maxTaskDiffBytes = 16
	truncDiff, err := h.GetTaskDiff(context.Background(), curTask.ID)
	if err != nil {
		maxTaskDiffBytes = origCap
		t.Fatalf("GetTaskDiff under small cap failed: %v", err)
	}
	if !truncDiff.Truncated {
		maxTaskDiffBytes = origCap
		t.Fatal("expected GetTaskDiff to report Truncated=true under small maxTaskDiffBytes")
	}

	// Streaming rollback MUST still succeed even when patch exceeds maxTaskDiffBytes,
	// reverting blob.bin + base.txt (CRLF intact) and keeping user.txt dirty draft untouched!
	if _, err := h.RollbackTask(context.Background(), curTask.ID, false); err != nil {
		maxTaskDiffBytes = origCap
		t.Fatalf("RollbackTask current binary/CRLF failed under small maxTaskDiffBytes: %v", err)
	}
	maxTaskDiffBytes = origCap
	if _, err := os.Stat(filepath.Join(repo, "blob.bin")); !os.IsNotExist(err) {
		t.Fatal("expected blob.bin removed by binary rollback")
	}
	restoredBase, _ := os.ReadFile(filepath.Join(repo, "base.txt"))
	if !bytes.Equal(restoredBase, []byte("line1\r\nline2\r\n\r\n")) {
		t.Fatalf("expected exact CRLF base.txt restored, got %q", string(restoredBase))
	}
	userAfter, _ := os.ReadFile(filepath.Join(repo, "user.txt"))
	if !bytes.Equal(userAfter, dirtyContent) {
		t.Fatalf("pre-existing dirty user.txt was clobbered: got %q", string(userAfter))
	}

	// 3. GetTaskDiff error propagation: broken CheckpointRef/repo must return error and NOT clear CheckpointRef.
	badDir := filepath.Join(t.TempDir(), "missing-repo")
	badTask, err := store.CreateBotTask(state.BotTask{
		BotID:         "ops",
		Kind:          state.TaskKindWorker,
		Prompt:        "broken",
		Status:        state.TaskStatusCompleted,
		DeviceID:      "local",
		Workdir:       badDir,
		Isolation:     state.TaskIsolationCurrent,
		CheckpointRef: "refs/pebble/checkpoints/does-not-exist",
		Delivery:      state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.RollbackTask(context.Background(), badTask.ID, false); err == nil {
		t.Fatal("expected RollbackTask to propagate error on inaccessible git workspace")
	}
	badAfter, _, _ := store.GetBotTask(badTask.ID)
	if badAfter.CheckpointRef == "" {
		t.Fatal("expected CheckpointRef preserved on rollback error")
	}

	// 4. RollbackTask MUST reject while task is running.
	activeTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "hold-active",
		Workdir:  repo,
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	<-runStarted
	if _, err := h.RollbackTask(context.Background(), activeTask.ID, false); err == nil {
		close(blockRun)
		t.Fatal("expected RollbackTask to reject active running task")
	}
	close(blockRun)
	_, _ = h.WaitTask(context.Background(), activeTask.ID)
}

// M2-P1-4: StartCacheWindowProbe identity-checked unregisterRun must not wipe a freshly restarted probe's meta/workspaces.
func TestM2P1_4_CacheWindowProbeRestartIdentityCheck(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	reg := harness.NewRegistry()
	var turnCount atomic.Int32
	reg.Register(&taskTestHarness{
		kind: "claude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := turnCount.Add(1)
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: fmt.Sprintf("probe-ses-%d", n),
				Text:      "ok",
				Usage: harness.Usage{
					InputTokens:      5000,
					CacheReadTokens:  0,
					CacheWriteTokens: 0,
				},
			}, nil
		},
	})

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "claude"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	// Directly verify identity-checked unregisterRun semantics on hubProbeRunner.
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	meta1 := &probeRunMeta{
		harnessKind: "claude",
		sessionDirs: map[string]string{"s1": dir1},
		sessionIDs:  map[string]struct{}{"s1": {}},
	}
	meta2 := &probeRunMeta{
		harnessKind: "claude",
		sessionDirs: map[string]string{"s2": dir2},
		sessionIDs:  map[string]struct{}{"s2": {}},
	}
	key := cachewindow.NormalizeTarget("claude", "anthropic", "", "claude-sonnet-4-5").Key()
	h.probeRunner.registerRun(key, meta1)
	// Probe #2 registers for the same profileKey.
	h.probeRunner.registerRun(key, meta2)
	// Probe #1's late cleanup calls unregisterRun(key, meta1): MUST return false and leave meta2 intact!
	if h.probeRunner.unregisterRun(key, meta1) {
		t.Fatal("unregisterRun(key, meta1) must not remove meta2")
	}
	if got := h.probeRunner.getRun(key); got != meta2 {
		t.Fatalf("expected meta2 still registered, got %v", got)
	}
	runner, _ := reg.Get("claude")
	meta1.cleanup(runner)
	if _, err := os.Stat(dir2); err != nil {
		t.Fatalf("meta1.cleanup must not remove meta2's temp workspace dir2: %v", err)
	}
	if _, err := os.Stat(dir1); !os.IsNotExist(err) {
		t.Fatalf("expected meta1's dir1 removed by meta1.cleanup")
	}
	if !h.probeRunner.unregisterRun(key, meta2) {
		t.Fatal("expected unregisterRun(key, meta2) to succeed")
	}
	meta2.cleanup(runner)

	// End-to-end rapid back-to-back StartCacheWindowProbe restarts on the same target.
	h.cacheProber.SleepFunc = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	h.probeOptsOverride = func() cachewindow.ProbeOptions {
		return cachewindow.ProbeOptions{
			SmokeDelaySec: 1,
			AnchorsSec:    []int{2},
		}
	}
	for i := 0; i < 3; i++ {
		_, err := h.StartCacheWindowProbe(StartCacheProbeRequest{
			Harness:  "claude",
			Provider: "anthropic",
			Model:    "claude-sonnet-4-5",
		})
		if err != nil {
			t.Fatalf("iteration %d StartCacheWindowProbe: %v", i, err)
		}
		waitForHubCondition(t, 3*time.Second, func() bool {
			resp, _ := h.ListCacheWindows()
			return len(resp.ActiveProbes) == 0
		}, "probe finish")
	}
}

// Desktop lock canonicalization: "local" and "host:<selfHostID>" share the same mutex entry.
func TestDesktopLockCanonicalTargetExclusivity(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	release := make(chan struct{})
	th := &taskTestHarness{
		kind: "deskfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			close(started)
			select {
			case <-release:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	h.cfg.DesktopHarness = "deskfake"
	selfHostID := h.HostID()

	errCh := make(chan error, 1)
	go func() {
		_, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
			BotID:  "ops",
			Goal:   "open app",
			Target: "local",
		})
		errCh <- err
	}()
	<-started

	// ActiveDesktopTaskBot must see the lock under BOTH "local" and "host:<selfHostID>".
	if holder := h.ActiveDesktopTaskBot("host:" + selfHostID); holder != "ops" {
		close(release)
		t.Fatalf("ActiveDesktopTaskBot(host:%s) = %q, want ops", selfHostID, holder)
	}
	// Concurrent RunDesktopTask targeting "host:<selfHostID>" MUST fail with ErrDesktopTaskBusy!
	if _, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{
		BotID:  "ops",
		Goal:   "conflicting task",
		Target: "host:" + selfHostID,
	}); !errors.Is(err, ErrDesktopTaskBusy) {
		close(release)
		t.Fatalf("expected ErrDesktopTaskBusy for host:%s alias, got %v", selfHostID, err)
	}

	close(release)
	if err := <-errCh; err != nil {
		t.Fatalf("RunDesktopTask failed: %v", err)
	}
	if holder := h.ActiveDesktopTaskBot("local"); holder != "" {
		t.Fatalf("expected desktop lock cleared after completion, got %q", holder)
	}
}

// CreateBot checks isClosed(), and DeleteBot/Hub.Close cleanly waits on laneWG without racing store.Close().
func TestCreateBotAfterCloseAndDeleteBotLaneWG(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	turnStarted := make(chan struct{})
	releaseTurn := make(chan struct{})
	reg := harness.NewRegistry()
	reg.Register(&taskTestHarness{
		kind: "lanefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Prompt == "block" {
				close(turnStarted)
				select {
				case <-releaseTurn:
				case <-ctx.Done():
					// Briefly touch workspace/return after cancel to verify Hub.Close waits on laneWG.
					time.Sleep(25 * time.Millisecond)
				}
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "lanefake"},
			{ID: "beta", Name: "Beta", Workspace: filepath.Join(tmp, "workspaces", "beta"), Harness: "lanefake"},
		},
	}
	h := New(cfg, store, nil, reg)

	// Start blocking turn on beta, then DeleteBot(beta) concurrently with Hub.Close().
	go func() {
		_, _ = h.Send(context.Background(), "beta", "block", SendOptions{Source: "web"})
	}()
	<-turnStarted

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = h.DeleteBot("beta")
	}()
	go func() {
		defer wg.Done()
		time.Sleep(5 * time.Millisecond)
		h.Close()
	}()
	close(releaseTurn)
	wg.Wait()

	// CreateBot after Close must fail with ErrHubClosed.
	if _, err := h.CreateBot(CreateBotRequest{ID: "gamma", Name: "Gamma", Harness: "lanefake"}); !errors.Is(err, ErrHubClosed) {
		t.Fatalf("expected ErrHubClosed from CreateBot after Close, got %v", err)
	}
}

// Remote task bridge cleanup on node offline/reconnect lets subsequent SendToTask restart cleanly with SessionID.
func TestRemoteTaskBridgeCleanupOnReconnect(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&envCaptureHarness{})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "fake"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	var mu sync.Mutex
	var startCount int
	var secondStartSession string

	makeNode := func() func() {
		return newTestRemoteNodeWS(t, h.Nodes(), "restart-mac", func(kind string, startReq *node.AgentStartRequest, sendReq *node.AgentSendRequest, emit func(node.AgentEvent)) {
			if kind == "start" && startReq != nil {
				mu.Lock()
				startCount++
				c := startCount
				if c == 2 {
					secondStartSession = startReq.SessionID
				}
				mu.Unlock()
				emit(node.AgentEvent{TaskID: startReq.TaskID, Type: node.AgentEventStatus, Status: "running"})
				emit(node.AgentEvent{TaskID: startReq.TaskID, Type: node.AgentEventDone, Text: fmt.Sprintf("turn-%d", c), SessionID: "rs-persist"})
				return
			}
			if kind == "send" && sendReq != nil {
				// Simulate restarted node that lost in-memory task state.
				emit(node.AgentEvent{TaskID: sendReq.TaskID, Type: node.AgentEventError, Error: "unknown remote task"})
			}
		})
	}

	stop1 := makeNode()
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "alpha",
		Kind:     state.TaskKindWorker,
		DeviceID: "restart-mac",
		Prompt:   "first",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		stop1()
		t.Fatalf("SpawnTask: %v", err)
	}
	if done1, err := h.WaitTask(context.Background(), tk.ID); err != nil || done1.Status != state.TaskStatusCompleted {
		stop1()
		t.Fatalf("WaitTask turn 1: %+v err=%v", done1, err)
	}

	// Disconnect node and reconnect fresh instance (empty ActiveTaskIDs).
	h.Nodes().Disconnect("restart-mac")
	stop1()
	stop2 := makeNode()
	defer stop2()

	// Wait for reconnect hook to purge stale h.remoteTasks bridge.
	waitForHubCondition(t, 2*time.Second, func() bool {
		h.tasksMu.Lock()
		_, stillCached := h.remoteTasks[tk.ID]
		h.tasksMu.Unlock()
		return !stillCached
	}, "stale remoteTasks bridge evicted after reconnect")

	// SendToTask must dispatch a fresh StartAgentTask carrying RuntimeSessionID instead of failing with unknown remote task.
	if _, err := h.SendToTask(context.Background(), tk.ID, "after-restart"); err != nil {
		t.Fatalf("SendToTask after node restart: %v", err)
	}
	done2, err := h.WaitTask(context.Background(), tk.ID)
	if err != nil || done2.Status != state.TaskStatusCompleted || done2.Output != "turn-2" {
		t.Fatalf("expected clean turn-2 completion after node restart, got %+v err=%v", done2, err)
	}
	mu.Lock()
	gotSess := secondStartSession
	mu.Unlock()
	if gotSess != "rs-persist" {
		t.Fatalf("expected second StartAgentTask to resume session rs-persist, got %q", gotSess)
	}
}

// Recursive child task spawn tracks hop depth and enforces MaxBotHopDepth.
func TestSpawnTaskCallerHopAndMaxDepth(t *testing.T) {
	t.Parallel()
	block := make(chan struct{})
	defer close(block)
	th := &taskTestHarness{
		kind: "hopfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			select {
			case <-block:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)

	parentID := ""
	for depth := 0; depth <= MaxBotHopDepth; depth++ {
		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
			BotID:        "ops",
			CallerBotID:  "ops",
			ParentTaskID: parentID,
			Prompt:       fmt.Sprintf("depth-%d", depth),
			Delivery:     state.TaskDeliverySilent,
		})
		if err != nil {
			t.Fatalf("SpawnTask at depth %d failed unexpectedly: %v", depth, err)
		}
		parentID = tk.ID
	}

	// Next recursive spawn exceeds MaxBotHopDepth and must be rejected.
	if _, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:        "ops",
		CallerBotID:  "ops",
		ParentTaskID: parentID,
		Prompt:       "too-deep",
		Delivery:     state.TaskDeliverySilent,
	}); err == nil || !strings.Contains(err.Error(), "hop depth limit") {
		t.Fatalf("expected hop depth limit error, got %v", err)
	}
}

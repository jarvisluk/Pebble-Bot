package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/memory"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestDeliveryGuardrailDefaultAndEnforcement(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestGitRepo(t)

	var (
		mu          sync.Mutex
		wakePrompts []string
	)
	th := &taskTestHarness{
		kind: "guardrailfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] != "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-task-" + opts.ExtraEnv["PEBBLE_TASK_ID"], Text: "worker-finished:" + opts.Prompt}, nil
			}
			mu.Lock()
			wakePrompts = append(wakePrompts, opts.Prompt)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-main", Text: "NO_REPLY"}, nil
		},
	}

	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Projects = []project.ProjectConfig{{ID: "pebble-demo", Name: "Pebble Demo"}}
		cfg.Node = &config.NodeConfig{Workspaces: []config.NodeWorkspaceConfig{{ID: "ws-demo", Name: "Demo", Path: repo, ProjectID: "pebble-demo"}}}
	})

	// 1. Standalone worker with empty delivery defaults to wake without triggering guardrail.
	tDefault, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "default-worker"})
	tbMustf(t, err, "SpawnTask default worker: %v")
	tbFailIf(t, tDefault.Delivery != state.TaskDeliveryWake || tDefault.DeliveryGuardrail != nil, "expected default wake without guardrail, got delivery=%q guardrail=%+v", tDefault.Delivery, tDefault.DeliveryGuardrail)
	_, err = h.WaitTask(ctx, tDefault.ID)
	tbMust(t, err)

	// 2. Standalone async desktop with empty delivery also defaults to wake.
	tDeskDefault, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindDesktop, Prompt: "default-desktop", MCPRole: "computer_use"})
	tbMustf(t, err, "SpawnTask default desktop: %v")
	tbFailIf(t, tDeskDefault.Delivery != state.TaskDeliveryWake, "expected standalone desktop default wake, got %q", tDeskDefault.Delivery)
	_, err = h.WaitTask(ctx, tDeskDefault.ID)
	tbMust(t, err)

	// 3. Worktree task with accidental receipt delivery -> upgraded to wake + guardrail notice + coordinator wake.
	tWorktreeReceipt, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:     "ops",
		Title:     "Fix worktree merge",
		Prompt:    "fix-worktree-receipt",
		Workdir:   repo,
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliveryReceipt,
	})
	tbMustf(t, err, "SpawnTask worktree receipt: %v")
	tbFailIf(t, tWorktreeReceipt.Delivery != state.TaskDeliveryWake, "expected worktree receipt upgraded to wake, got %q", tWorktreeReceipt.Delivery)
	tbFailIf(t, tWorktreeReceipt.DeliveryGuardrail == nil || tWorktreeReceipt.DeliveryGuardrail.RequestedDelivery != state.TaskDeliveryReceipt || tWorktreeReceipt.DeliveryGuardrail.EffectiveDelivery != state.TaskDeliveryWake || tWorktreeReceipt.DeliveryGuardrail.Reason != TaskDeliveryGuardrailReasonWorktreeOrBranch, "unexpected deliveryGuardrail: %+v", tWorktreeReceipt.DeliveryGuardrail)
	_, err = h.WaitTask(ctx, tWorktreeReceipt.ID)
	tbMust(t, err)

	// Verify TaskEventNotice was recorded for the guardrail upgrade.
	events, evErr := h.ListTaskEvents(tWorktreeReceipt.ID, 0, 50)
	tbMustf(t, evErr, "ListTaskEvents: %v")
	foundNotice := false
	for _, ev := range events {
		if ev.EventType == state.TaskEventNotice {
			if m, ok := ev.Payload.(map[string]any); ok && m["kind"] == "delivery_guardrail" {
				foundNotice = true
			}
		}
	}
	tbFailIf(t, !foundNotice, "expected delivery_guardrail notice event in task events, got %+v", events)

	// Verify coordinator actually received wake callback for the upgraded worktree task.
	waitCondition(t, 3*time.Second, "coordinator woken for upgraded worktree task", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range wakePrompts {
			if strings.Contains(p, tWorktreeReceipt.ID) {
				return true
			}
		}
		return false
	})

	// 4. Writable project/workdir task (isolation=current, auto mode) with silent delivery -> upgraded to wake.
	tWritableProj, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:          "ops",
		Title:          "Edit repo directly",
		Prompt:         "edit-project-silent",
		Workdir:        repo,
		Isolation:      state.TaskIsolationCurrent,
		PermissionMode: config.PermissionModeAuto,
		Delivery:       state.TaskDeliverySilent,
	})
	tbMustf(t, err, "SpawnTask writable project silent: %v")
	tbFailIf(t, tWritableProj.Delivery != state.TaskDeliveryWake || tWritableProj.DeliveryGuardrail == nil || tWritableProj.DeliveryGuardrail.Reason != TaskDeliveryGuardrailReasonWritableProject, "expected writable project silent upgraded to wake, got delivery=%q guardrail=%+v", tWritableProj.Delivery, tWritableProj.DeliveryGuardrail)
	_, err = h.WaitTask(ctx, tWritableProj.ID)
	tbMust(t, err)

	// 5. Multi-stage task chain (DependsOn, writable) with silent delivery -> upgraded to wake.
	tChain, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:          "ops",
		Title:          "Stage 2 merge",
		Prompt:         "stage-2-chain",
		DependsOn:      []string{tWritableProj.ID},
		PermissionMode: config.PermissionModeAuto,
		Delivery:       state.TaskDeliverySilent,
	})
	tbMustf(t, err, "SpawnTask multi-stage chain: %v")
	tbFailIf(t, tChain.Delivery != state.TaskDeliveryWake || tChain.DeliveryGuardrail == nil || tChain.DeliveryGuardrail.Reason != TaskDeliveryGuardrailReasonMultiStageChain, "expected multi-stage chain upgraded to wake, got delivery=%q guardrail=%+v", tChain.Delivery, tChain.DeliveryGuardrail)
	_, err = h.WaitTask(ctx, tChain.ID)
	tbMust(t, err)

	// 6. Explicit AllowNonWake=true override on worktree task honors silent delivery.
	tOverride, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:        "ops",
		Title:        "Silent worktree override",
		Prompt:       "worktree-override-silent",
		Workdir:      repo,
		Isolation:    state.TaskIsolationWorktree,
		Delivery:     state.TaskDeliverySilent,
		AllowNonWake: true,
	})
	tbMustf(t, err, "SpawnTask worktree AllowNonWake: %v")
	tbFailIf(t, tOverride.Delivery != state.TaskDeliverySilent || tOverride.DeliveryGuardrail != nil, "expected AllowNonWake to preserve silent without guardrail, got delivery=%q guardrail=%+v", tOverride.Delivery, tOverride.DeliveryGuardrail)
	_, err = h.WaitTask(ctx, tOverride.ID)
	tbMust(t, err)

	// 7. Legitimate exemptions stay unbroken:
	// 7a. Read-only plan mode targeting repo with isolation=current.
	tReadOnly, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:          "ops",
		Title:          "Read-only audit",
		Prompt:         "readonly-audit",
		Workdir:        repo,
		Isolation:      state.TaskIsolationCurrent,
		PermissionMode: config.PermissionModePlan,
		Delivery:       state.TaskDeliveryReceipt,
	})
	tbMustf(t, err, "SpawnTask read-only plan: %v")
	tbFailIf(t, tReadOnly.Delivery != state.TaskDeliveryReceipt || tReadOnly.DeliveryGuardrail != nil, "expected read-only plan task to keep receipt, got delivery=%q guardrail=%+v", tReadOnly.Delivery, tReadOnly.DeliveryGuardrail)
	_, err = h.WaitTask(ctx, tReadOnly.ID)
	tbMust(t, err)

	// 7b. Plain non-project/non-workdir worker task with receipt/silent.
	tNonDev, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Title:    "Disk status note",
		Prompt:   "plain-nondev-receipt",
		Delivery: state.TaskDeliveryReceipt,
	})
	tbMustf(t, err, "SpawnTask plain non-dev receipt: %v")
	tbFailIf(t, tNonDev.Delivery != state.TaskDeliveryReceipt || tNonDev.DeliveryGuardrail != nil, "expected plain non-dev task to keep receipt, got delivery=%q guardrail=%+v", tNonDev.Delivery, tNonDev.DeliveryGuardrail)
	_, err = h.WaitTask(ctx, tNonDev.ID)
	tbMust(t, err)

	// 7c. Routine task with receipt.
	tRoutine, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Kind:     state.TaskKindRoutine,
		Title:    "Daily routine",
		Prompt:   "routine-check",
		Workdir:  repo,
		Delivery: state.TaskDeliveryReceipt,
	})
	tbMustf(t, err, "SpawnTask routine: %v")
	tbFailIf(t, tRoutine.Delivery != state.TaskDeliveryReceipt || tRoutine.DeliveryGuardrail != nil, "expected routine to keep receipt, got delivery=%q guardrail=%+v", tRoutine.Delivery, tRoutine.DeliveryGuardrail)
	_, err = h.WaitTask(ctx, tRoutine.ID)
	tbMust(t, err)

	// 7d. Ripple member with silent delivery.
	rp, err := store.CreateRipple(state.Ripple{ID: "rip_guardrail_1", BotID: "ops", Title: "Ripple", Goal: "goal", Status: state.RippleStatusActive, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)})
	tbMustf(t, err, "CreateRipple: %v")
	tRipple, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:     "ops",
		Title:     "@worker1",
		Prompt:    "ripple-member",
		RippleID:  rp.ID,
		Alias:     "worker1",
		Workdir:   repo,
		Isolation: state.TaskIsolationWorktree,
		Delivery:  state.TaskDeliverySilent,
	})
	tbMustf(t, err, "SpawnTask ripple member: %v")
	tbFailIf(t, tRipple.Delivery != state.TaskDeliverySilent || tRipple.DeliveryGuardrail != nil, "expected ripple member to keep silent, got delivery=%q guardrail=%+v", tRipple.Delivery, tRipple.DeliveryGuardrail)
	_, err = h.WaitTask(ctx, tRipple.ID)
	tbMust(t, err)
}

func TestDeliveryGuardrailConcurrentSpawnRace(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestGitRepo(t)
	th := &taskTestHarness{
		kind: "guardrailrace",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-race", Text: "NO_REPLY"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)

	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			allowNonWake := idx%2 == 0
			tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
				BotID:        "ops",
				Title:        fmt.Sprintf("Race worker %d", idx),
				Prompt:       fmt.Sprintf("race-job-%d", idx),
				Workdir:      repo,
				Isolation:    state.TaskIsolationWorktree,
				Delivery:     state.TaskDeliverySilent,
				AllowNonWake: allowNonWake,
			})
			if err != nil {
				errs <- err
				return
			}
			if allowNonWake && tk.Delivery != state.TaskDeliverySilent {
				errs <- fmt.Errorf("worker %d expected silent with AllowNonWake, got %q", idx, tk.Delivery)
				return
			}
			if !allowNonWake && (tk.Delivery != state.TaskDeliveryWake || tk.DeliveryGuardrail == nil) {
				errs <- fmt.Errorf("worker %d expected wake guardrail, got delivery=%q guardrail=%+v", idx, tk.Delivery, tk.DeliveryGuardrail)
				return
			}
			if _, err := h.WaitTask(ctx, tk.ID); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestCarryoverAutoInjectedOnRotateCompactAndAutoCompact(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestGitRepo(t)

	// Normalize default branch to main, create one unmerged branch and one already-merged branch.
	_, err := runGit(ctx, repo, nil, "branch", "-M", "main")
	tbMustf(t, err, "git branch -M main: %v")

	// Already-merged branch (must NOT appear in carryover).
	_, err = runGit(ctx, repo, nil, "checkout", "-b", "feat/already-merged")
	tbMust(t, err)
	tbMust(t, os.WriteFile(filepath.Join(repo, "merged.txt"), []byte("merged\n"), 0o644))
	_, err = runGit(ctx, repo, nil, "add", "merged.txt")
	tbMust(t, err)
	_, err = runGit(ctx, repo, nil, "commit", "-m", "merged commit")
	tbMust(t, err)
	_, err = runGit(ctx, repo, nil, "checkout", "main")
	tbMust(t, err)
	_, err = runGit(ctx, repo, nil, "merge", "--ff-only", "feat/already-merged")
	tbMust(t, err)

	// Unmerged branch (MUST appear in carryover).
	_, err = runGit(ctx, repo, nil, "checkout", "-b", "feat/unmerged-guardrail")
	tbMust(t, err)
	tbMust(t, os.WriteFile(filepath.Join(repo, "unmerged.txt"), []byte("pending\n"), 0o644))
	_, err = runGit(ctx, repo, nil, "add", "unmerged.txt")
	tbMust(t, err)
	_, err = runGit(ctx, repo, nil, "commit", "-m", "unmerged work")
	tbMust(t, err)
	_, err = runGit(ctx, repo, nil, "checkout", "main")
	tbMust(t, err)

	var (
		mu          sync.Mutex
		mainPrompts []string
	)
	holdTask := make(chan struct{})
	taskStarted := make(chan struct{})
	th := &taskTestHarness{
		kind: "carryoverfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] != "" {
				if strings.Contains(opts.Prompt, "hold-running-task") {
					select {
					case <-taskStarted:
					default:
						close(taskStarted)
					}
					<-holdTask
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-run", Text: "done"}, nil
				}
				if strings.Contains(opts.Prompt, "dirty-worktree-task") {
					if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "unlanded_fix.txt"), []byte("wip\n"), 0o644); err != nil {
						return nil, err
					}
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-wt", Text: "edited"}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-ok", Text: "ok"}, nil
			}
			mu.Lock()
			mainPrompts = append(mainPrompts, opts.Prompt)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-main-" + fmt.Sprint(len(mainPrompts)), Text: "ok"}, nil
		},
	}

	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Projects = []project.ProjectConfig{{ID: "pebble-core", Name: "Pebble Core"}}
		cfg.Node = &config.NodeConfig{Workspaces: []config.NodeWorkspaceConfig{{ID: "ws-core", Name: "Core", Path: repo, ProjectID: "pebble-core"}}}
		cfg.Bots[0].AllowedProjects = []string{"pebble-core"}
	})
	defer func() {
		select {
		case <-holdTask:
		default:
			close(holdTask)
		}
	}()

	// Attach a real memory store with pinned decision, tagged backlog item, and pinned generic rule.
	memStore, err := memory.NewStore(filepath.Dir(h.cfg.SharedDir), store, memory.Config{})
	tbMustf(t, err, "memory.NewStore: %v")
	defer memStore.Close()
	h.memory = memStore
	pinTrue := true
	_, err = memStore.Save(ctx, memory.SaveReq{
		Scope: memory.ScopeBot, BotID: "ops", Kind: memory.KindDecision, Pin: &pinTrue,
		Title: "Ship Batch II anti-drop guardrails", Text: "Merge both guardrails and verify gates.",
	})
	tbMust(t, err)
	_, err = memStore.Save(ctx, memory.SaveReq{
		Scope: memory.ScopeBot, BotID: "ops", Kind: memory.KindFact, Tags: []string{"backlog"},
		Title: "Pending ASR remote fallback cleanup", Text: "Remaining item in batch III.",
	})
	tbMust(t, err)
	_, err = memStore.Save(ctx, memory.SaveReq{
		Scope: memory.ScopeGlobal, Kind: memory.KindRule, Pin: &pinTrue,
		Title: "Generic style rule should not clutter carryover", Text: "Keep replies concise.",
	})
	tbMust(t, err)

	// Create an active ripple.
	rp, err := store.CreateRipple(state.Ripple{
		ID: "rip_carryover_1", BotID: "ops", Title: "Batch II Implementation", Goal: "guardrails",
		TargetBranch: "pebble/batch2-integration", Status: state.RippleStatusActive,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	})
	tbMust(t, err)

	// Spawn a completed worktree task that leaves uncommitted edits (unlanded!).
	wtTk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID: "ops", Title: "Unlanded worktree edit", Prompt: "dirty-worktree-task",
		Workdir: repo, Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true,
	})
	tbMust(t, err)
	_, err = h.WaitTask(ctx, wtTk.ID)
	tbMust(t, err)

	// Spawn a running sub-task.
	runTk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID: "ops", Title: "Active background build", Prompt: "hold-running-task",
		Delivery: state.TaskDeliverySilent, AllowNonWake: true,
	})
	tbMust(t, err)
	select {
	case <-taskStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for running task to start")
	}

	// Turn 1 to establish active session.
	_, err = h.Send(ctx, "ops", "start work", SendOptions{Source: "web"})
	tbMust(t, err)

	// 1. RotateSession (/new) with manual handoff note -> persists carryover & injects live carryover on Turn 2.
	rotRes, err := h.RotateSession("ops", "Manual handoff: continue with review step.", false)
	tbMustf(t, err, "RotateSession: %v")
	tbFailIf(t, !rotRes.Rotated || !strings.Contains(rotRes.Carryover, "[Unclosed deliverables carryover"), "expected carryover in RotateResult, got %+v", rotRes)

	archived, hasArch := store.LatestArchivedSession("ops")
	tbFailIf(t, !hasArch || !strings.Contains(archived.HandoffNote, "Manual handoff: continue with review step.") || !strings.Contains(archived.HandoffNote, pebbleCarryoverOpenTag), "expected archived handoff note to contain both manual note and carryover tag, got:\n%s", archived.HandoffNote)

	_, err = h.Send(ctx, "ops", "resume after rotate", SendOptions{Source: "web"})
	tbMust(t, err)

	mu.Lock()
	turn2Prompt := mainPrompts[len(mainPrompts)-1]
	mu.Unlock()
	for _, want := range []string{
		"[Previous session handoff note]",
		"Manual handoff: continue with review step.",
		"[Unclosed deliverables carryover",
		runTk.ID,
		wtTk.ID,
		"feat/unmerged-guardrail",
		rp.ID,
		"Ship Batch II anti-drop guardrails",
		"Pending ASR remote fallback cleanup",
	} {
		tbFailIf(t, !strings.Contains(turn2Prompt, want), "expected Turn 2 prompt after rotate to contain %q, got:\n%s", want, turn2Prompt)
	}
	for _, unwanted := range []string{
		"feat/already-merged",
		pebbleCarryoverOpenTag, // stripped from handoff note block so there is no duplication
	} {
		tbFailIf(t, strings.Contains(turn2Prompt, unwanted), "did not expect Turn 2 prompt to contain %q, got:\n%s", unwanted, turn2Prompt)
	}
	carryoverIdx := strings.Index(turn2Prompt, "[Unclosed deliverables carryover")
	tbFailIf(t, carryoverIdx < 0, "expected carryover section in Turn 2 prompt")
	carryoverSection := turn2Prompt[carryoverIdx:]
	tbFailIf(t, strings.Contains(carryoverSection, "Generic style rule should not clutter carryover") || strings.Contains(rotRes.Carryover, "Generic style rule should not clutter carryover"), "generic rule must not clutter carryover section, got:\n%s", carryoverSection)
	tbFailIf(t, strings.Count(turn2Prompt, "[Unclosed deliverables carryover") != 1, "expected exactly 1 carryover block, got:\n%s", turn2Prompt)

	// 2. CheckpointSession (compact_context timing=now) -> returns carryover and injects on next turn.
	cpRes, err := h.CheckpointSession("ops", "ops", CheckpointSessionInput{
		Topic:   "Guardrail checkpoint",
		Summary: "Completed phase 1.",
		Timing:  "now",
	})
	tbMustf(t, err, "CheckpointSession: %v")
	tbFailIf(t, !cpRes.Rotated || !strings.Contains(cpRes.Carryover, "feat/unmerged-guardrail"), "expected carryover on CheckpointSessionResult, got %+v", cpRes)

	_, err = h.Send(ctx, "ops", "resume after compact", SendOptions{Source: "web"})
	tbMust(t, err)
	mu.Lock()
	turn3Prompt := mainPrompts[len(mainPrompts)-1]
	mu.Unlock()
	tbFailIf(t, !strings.Contains(turn3Prompt, "[Unclosed deliverables carryover") || !strings.Contains(turn3Prompt, wtTk.ID) || !strings.Contains(turn3Prompt, "feat/unmerged-guardrail"), "expected carryover after CheckpointSession, got:\n%s", turn3Prompt)

	// 3. Post-native-auto_compact next turn (ColdReasonAutoCompacted) -> injects carryover without mutating /compact.
	curSess, ok := store.Get("ops")
	tbFailIf(t, !ok || curSess.ID == "", "expected active session before auto_compact simulation")
	tbMust(t, store.SetPendingColdReason("ops", curSess.ID, state.ColdReasonAutoCompacted))
	_, err = h.Send(ctx, "ops", "continue after native compact", SendOptions{Source: "web"})
	tbMust(t, err)
	mu.Lock()
	turn4Prompt := mainPrompts[len(mainPrompts)-1]
	mu.Unlock()
	tbFailIf(t, !strings.Contains(turn4Prompt, "[Unclosed deliverables carryover") || !strings.Contains(turn4Prompt, "feat/unmerged-guardrail"), "expected carryover on turn after ColdReasonAutoCompacted, got:\n%s", turn4Prompt)

	// 4. ClearSession (status=cleared) must NOT carry over anything (zero-handoff contract).
	_, existed, err := h.ClearSession("ops")
	tbMustf(t, err, "ClearSession: %v")
	tbFailIf(t, !existed, "expected active session to be cleared")
	_, err = h.Send(ctx, "ops", "fresh cleared turn", SendOptions{Source: "web"})
	tbMust(t, err)
	mu.Lock()
	turn5Prompt := mainPrompts[len(mainPrompts)-1]
	mu.Unlock()
	tbFailIf(t, strings.Contains(turn5Prompt, "[Unclosed deliverables carryover"), "ClearSession must not carry over unclosed block, got:\n%s", turn5Prompt)

	// Release running task cleanly before teardown.
	close(holdTask)
	_, _ = h.WaitTask(ctx, runTk.ID)
}

func TestCarryoverNonGitSafeFallbackIdempotencyAndBudget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	th := &taskTestHarness{
		kind: "carryoverclean",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-clean", Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)

	// Non-git workspace with zero active tasks/ripples/backlog -> returns empty string safely.
	bot, ok := h.GetBot("ops")
	tbFailIf(t, !ok, "expected bot ops")
	if got := h.buildUnclosedDeliverablesCarryover(ctx, bot); got != "" {
		t.Fatalf("expected empty carryover for clean non-git bot, got:\n%s", got)
	}

	// Idempotent append/strip on handoff notes.
	once := appendCarryoverToHandoffNote("User note", "Carryover v1")
	twice := appendCarryoverToHandoffNote(once, "Carryover v2")
	tbFailIf(t, strings.Contains(twice, "Carryover v1") || !strings.Contains(twice, "Carryover v2") || !strings.Contains(twice, "User note"), "expected idempotent carryover replacement, got:\n%s", twice)
	tbFailIf(t, stripCarryoverBlock(twice) != "User note", "expected stripCarryoverBlock to recover exact user note, got %q", stripCarryoverBlock(twice))

	// Budget discipline: create many pending tasks with long titles and verify bounded output + overflow hint.
	for i := 0; i < 15; i++ {
		_, err := store.CreateBotTask(state.BotTask{
			BotID:    "ops",
			Kind:     state.TaskKindWorker,
			Title:    fmt.Sprintf("Long task %02d %s", i, strings.Repeat("alpha-beta-", 10)),
			Prompt:   "work",
			Status:   state.TaskStatusRunning,
			Delivery: state.TaskDeliveryWake,
		})
		tbMust(t, err)
	}
	got := h.buildUnclosedDeliverablesCarryover(ctx, bot)
	tbFailIf(t, got == "", "expected non-empty carryover for pending tasks")
	tbFailIf(t, !strings.Contains(got, "+9 more; inspect with task_status"), "expected overflow hint for >%d tasks, got:\n%s", maxCarryoverTasks, got)
	tbFailIf(t, utf8.RuneCountInString(got) > maxCarryoverSummaryRunes+160, "expected carryover strictly bounded near %d runes, got %d:\n%s", maxCarryoverSummaryRunes, utf8.RuneCountInString(got), got)
}

func TestCarryoverConcurrentRotateAndBuildRace(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestGitRepo(t)
	th := &taskTestHarness{
		kind: "carryoverrace",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-crace", Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		cfg.Projects = []project.ProjectConfig{{ID: "p1", Name: "P1"}}
		cfg.Node = &config.NodeConfig{Workspaces: []config.NodeWorkspaceConfig{{ID: "ws1", Name: "WS1", Path: repo, ProjectID: "p1"}}}
		cfg.Bots[0].AllowedProjects = []string{"p1"}
	})
	_, err := store.CreateBotTask(state.BotTask{BotID: "ops", Kind: state.TaskKindWorker, Title: "Pending", Prompt: "p", Status: state.TaskStatusQueued, Delivery: state.TaskDeliveryWake})
	tbMust(t, err)
	bot, _ := h.GetBot("ops")

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				_ = h.buildUnclosedDeliverablesCarryover(ctx, bot)
			} else {
				_, _ = h.RotateSession("ops", fmt.Sprintf("note-%d", idx), false)
			}
		}(i)
	}
	wg.Wait()
}

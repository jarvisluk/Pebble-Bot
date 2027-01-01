package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTaskWatchdogWaitingForUserPausesStallAndHardStopTimers(t *testing.T) {
	t.Parallel()
	approvalStarted := make(chan struct{})
	release := make(chan struct{})
	var coordWakes atomic.Int32

	rh := &recoveryTestHarness{
		kind: "waitpausefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				coordWakes.Add(1)
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			if opts.OnPermission != nil {
				close(approvalStarted)
				resp, err := opts.OnPermission(ctx, harness.PermissionRequest{
					ID:       "apr-pause-1",
					ToolName: "bash",
					Summary:  "deploy migration",
				})
				if err != nil {
					return nil, err
				}
				if resp.Decision != "allow_once" {
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "denied"}, nil
				}
			}
			select {
			case <-release:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "completed after approval"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	h, _, clk := newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:          "forge",
		Kind:           state.TaskKindWorker,
		Title:          "Approval paused task",
		Prompt:         "run guarded command",
		PermissionMode: config.PermissionModeAsk,
		Delivery:       state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-approvalStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for approval request")
	}
	var pendingApprovalID string
	waitUntil(t, 3*time.Second, "task enters waiting_approval", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		if gErr != nil || cur.Status != state.TaskStatusWaitingApproval {
			return false
		}
		for _, ap := range h.ListApprovals("forge") {
			if ap.TaskID == tk.ID {
				pendingApprovalID = ap.ID
				return true
			}
		}
		return false
	})

	// Advance 45 minutes while waiting for user approval (> 10m stall AND > 30m hard stop):
	// timers MUST be paused (no stall alert, no coordinator wake, no auto-stop!).
	clk.Advance(45 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	cur, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatalf("GetTask during approval wait: %v", err)
	}
	if cur.Status != state.TaskStatusWaitingApproval {
		t.Fatalf("expected task to remain waiting_approval during 45m wait, got %q", cur.Status)
	}
	if cur.StalledAt != "" || cur.StallAlertCardID != "" {
		t.Fatalf("expected no stall state during waiting_approval, got stalledAt=%q card=%q", cur.StalledAt, cur.StallAlertCardID)
	}
	if coordWakes.Load() != 0 {
		t.Fatalf("expected 0 coordinator wakes while waiting_approval, got %d", coordWakes.Load())
	}

	// User approves: task returns to running and resets the no-progress timer to now.
	if _, err := h.ReplyApproval(pendingApprovalID, "allow_once", "allow_once", ""); err != nil {
		t.Fatalf("ReplyApproval: %v", err)
	}
	waitUntil(t, 3*time.Second, "task resumes running after approval", func() bool {
		got, gErr := h.GetTask(tk.ID)
		return gErr == nil && got.Status == state.TaskStatusRunning
	})

	// 9 minutes after approval: still < 10m -> no stall!
	clk.Advance(9 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	cur, _ = h.GetTask(tk.ID)
	if cur.Status != state.TaskStatusRunning || cur.StalledAt != "" {
		t.Fatalf("expected healthy running task 9m after approval, got status=%q stalledAt=%q", cur.Status, cur.StalledAt)
	}

	// Verify waiting_takeover also pauses stall & 30m stop-loss timers.
	h.setTaskWaitingState(tk.ID, "forge", state.TaskStatusWaitingTakeover, state.TaskEventTakeover, map[string]any{"state": "requested"})
	clk.Advance(45 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	cur, _ = h.GetTask(tk.ID)
	if cur.Status != state.TaskStatusWaitingTakeover || cur.StalledAt != "" {
		t.Fatalf("expected waiting_takeover to pause timers for 45m, got status=%q stalledAt=%q", cur.Status, cur.StalledAt)
	}
	h.restoreTaskRunningState(tk.ID, "forge", state.TaskStatusWaitingTakeover)

	close(release)
	waitUntil(t, 3*time.Second, "task completes cleanly", func() bool {
		got, gErr := h.GetTask(tk.ID)
		return gErr == nil && got.Status == state.TaskStatusCompleted
	})
}

func TestTaskWatchdogStage1CoordinatorResolvesWithoutUserCard(t *testing.T) {
	t.Parallel()
	workerStarted := make(chan struct{})
	coordWakeCh := make(chan string, 2)
	var h *Hub

	rh := &recoveryTestHarness{
		kind: "stage1resolvefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				prompt := opts.Prompt
				if strings.Contains(prompt, "[Task Stall Self-Check:") {
					coordWakeCh <- prompt
					// Coordinator diagnoses hang and cancels task directly — no user card should be created!
					tasks, _ := h.ListTasks("forge", state.TaskListFilter{Status: state.TaskStatusRunning, Limit: 5})
					for _, item := range tasks {
						_, _ = h.CancelTaskWithReason(item.ID, "Coordinator detected deadlock during self-check")
					}
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Cancelled hung build task after self-check."}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("gradle_assemble")
			}
			if opts.OnToolState != nil {
				opts.OnToolState(1, "gradle_assemble")
			}
			close(workerStarted)
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	var st *state.Store
	var clk *watchdogTestClock
	h, st, clk = newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Gradle Release Build",
		Prompt:   "assemble release apk",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-workerStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}

	// 10m silence during active long build tool ("gradle_assemble") must NOT false-alarm yet.
	clk.Advance(10 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	if cur, gErr := h.GetTask(tk.ID); gErr == nil && cur.StalledAt != "" {
		t.Fatalf("expected NO false stall alert at 10m during active gradle_assemble, got stalledAt=%q", cur.StalledAt)
	}

	// 30m silence during active long build tool -> Stage 1 wakes Coordinator with full diagnostic context.
	clk.Advance(20 * time.Minute) // total 30m
	h.CheckStalledTasksAt(clk.Now())

	select {
	case prompt := <-coordWakeCh:
		for _, want := range []string{tk.ID, "Gradle Release Build", "Phase: running_tool", "gradle_assemble", "Last progress at:", "Recent events:", "task_keep_waiting"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("coordinator self-check prompt missing %q:\n%s", want, prompt)
			}
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Stage 1 coordinator wake")
	}

	waitUntil(t, 3*time.Second, "coordinator cancels hung task", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusCancelled && strings.Contains(cur.Error, "Coordinator detected deadlock")
	})

	// Ensure NO user-facing task_stalled card was ever created since Coordinator resolved it.
	msgs, _ := st.ListMessages("forge", 50)
	for _, m := range msgs {
		if m.Role == "card" && m.Card != nil && m.Card.Code == CardCodeTaskStalled {
			t.Fatalf("expected NO user stall card when Coordinator resolved the stall, found card %+v", m.Card)
		}
	}
}

func TestTaskWatchdogStage1EscalatesOnDiagnosisAndGraceExpiry(t *testing.T) {
	t.Parallel()

	t.Run("escalates_with_coordinator_diagnosis", func(t *testing.T) {
		t.Parallel()
		workerStarted := make(chan struct{})
		release := make(chan struct{})
		rh := &recoveryTestHarness{
			kind: "stage1diagfake",
			fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Waiting on external mirror response; confirm whether to keep waiting or re-dispatch."}, nil
				}
				if opts.OnToolUse != nil {
					opts.OnToolUse("curl_download")
				}
				close(workerStarted)
				select {
				case <-release:
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			},
		}
		h, st, clk := newWatchdogTestHub(t, rh)

		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
			BotID:    "forge",
			Title:    "Download Weights",
			Prompt:   "download model weights",
			Delivery: state.TaskDeliverySilent,
		})
		if err != nil {
			t.Fatalf("SpawnTask: %v", err)
		}
		select {
		case <-workerStarted:
		case <-time.After(3 * time.Second):
			t.Fatal("worker did not start")
		}

		clk.Advance(15 * time.Minute)
		h.CheckStalledTasksAt(clk.Now())

		waitUntil(t, 3*time.Second, "stall card created with coordinator diagnosis", func() bool {
			cur, gErr := h.GetTask(tk.ID)
			return gErr == nil && cur.StallAlertCardID != ""
		})
		cur, _ := h.GetTask(tk.ID)
		cardMsg, found, _ := st.GetMessageByUID(cur.StallAlertCardID)
		if !found || cardMsg.Card == nil || cardMsg.Card.Code != CardCodeTaskStalled {
			t.Fatalf("expected task_stalled card, got found=%v card=%+v", found, cardMsg.Card)
		}
		var sawDiag bool
		for _, f := range cardMsg.Card.Fields {
			if f.Label == "Summary" && strings.Contains(f.Value, "external mirror response") {
				sawDiag = true
				break
			}
		}
		if !sawDiag {
			t.Fatalf("expected coordinator diagnosis in stall card Summary field, got fields=%+v", cardMsg.Card.Fields)
		}
		close(release)
		waitUntil(t, 3*time.Second, "worker completes", func() bool {
			got, gErr := h.GetTask(tk.ID)
			return gErr == nil && got.Status == state.TaskStatusCompleted
		})
	})

	t.Run("escalates_when_coordinator_self_check_exceeds_grace", func(t *testing.T) {
		t.Parallel()
		workerStarted := make(chan struct{})
		coordEntered := make(chan struct{})
		releaseCoord := make(chan struct{})
		releaseWorker := make(chan struct{})
		rh := &recoveryTestHarness{
			kind: "stage1gracefake",
			fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
					close(coordEntered)
					select {
					case <-releaseCoord:
						return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				close(workerStarted)
				select {
				case <-releaseWorker:
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			},
		}
		h, _, clk := newWatchdogTestHub(t, rh)

		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
			BotID:    "forge",
			Title:    "Slow Coordinator Check",
			Prompt:   "long run",
			Delivery: state.TaskDeliverySilent,
		})
		if err != nil {
			t.Fatalf("SpawnTask: %v", err)
		}
		select {
		case <-workerStarted:
		case <-time.After(3 * time.Second):
			t.Fatal("worker did not start")
		}

		// At 15m: Coordinator self-check begins; NO user card yet!
		clk.Advance(15 * time.Minute)
		h.CheckStalledTasksAt(clk.Now())
		select {
		case <-coordEntered:
		case <-time.After(3 * time.Second):
			t.Fatal("coordinator self-check did not start")
		}
		cur, _ := h.GetTask(tk.ID)
		if cur.StallAlertCardID != "" {
			t.Fatalf("expected NO user card before escalate grace expires, got %q", cur.StallAlertCardID)
		}

		// Advance 4m (> 3m escalate grace) while Coordinator is still busy -> fallback escalates to user card!
		clk.Advance(4 * time.Minute)
		h.CheckStalledTasksAt(clk.Now())
		cur, _ = h.GetTask(tk.ID)
		if cur.StallAlertCardID == "" {
			t.Fatalf("expected fallback escalation card after grace window expired")
		}

		close(releaseCoord)
		close(releaseWorker)
		waitUntil(t, 3*time.Second, "worker completes", func() bool {
			got, gErr := h.GetTask(tk.ID)
			return gErr == nil && got.Status == state.TaskStatusCompleted
		})
	})
}

func TestTaskCancelClosedLoopNotifiesCoordinatorAcrossAllTaskTypes(t *testing.T) {
	t.Parallel()
	var wakeMu sync.Mutex
	var wakePrompts []string
	var startedMu sync.Mutex
	startedByTask := make(map[string]chan struct{})

	ensureStartedCh := func(prompt string) chan struct{} {
		startedMu.Lock()
		defer startedMu.Unlock()
		ch, ok := startedByTask[prompt]
		if !ok {
			ch = make(chan struct{})
			startedByTask[prompt] = ch
		}
		return ch
	}

	rh := &recoveryTestHarness{
		kind: "cancelclosedloopfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				wakeMu.Lock()
				wakePrompts = append(wakePrompts, opts.Prompt)
				wakeMu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			ch := ensureStartedCh(opts.Prompt)
			select {
			case <-ch:
			default:
				close(ch)
			}
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	hasCoordWake := func(substrs ...string) bool {
		wakeMu.Lock()
		defer wakeMu.Unlock()
		for _, p := range wakePrompts {
			ok := true
			for _, sub := range substrs {
				if !strings.Contains(p, sub) {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
		return false
	}

	// 1. Silent task cancelled -> Coordinator notified with task ID & reason.
	silentCh := ensureStartedCh("work-silent")
	tkSilent, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID: "forge", Title: "Silent Job", Prompt: "work-silent", Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask silent: %v", err)
	}
	<-silentCh
	if _, err := h.CancelTask(tkSilent.ID); err != nil {
		t.Fatalf("CancelTask silent: %v", err)
	}
	waitUntil(t, 8*time.Second, "coordinator woken for cancelled silent task", func() bool {
		return hasCoordWake(tkSilent.ID, "Cancelled by user")
	})

	// 2. Receipt task cancelled -> Coordinator notified with task ID & reason.
	receiptCh := ensureStartedCh("work-receipt")
	tkReceipt, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID: "forge", Title: "Receipt Job", Prompt: "work-receipt", Delivery: state.TaskDeliveryReceipt,
	})
	if err != nil {
		t.Fatalf("SpawnTask receipt: %v", err)
	}
	<-receiptCh
	if _, err := h.CancelTask(tkReceipt.ID); err != nil {
		t.Fatalf("CancelTask receipt: %v", err)
	}
	waitUntil(t, 8*time.Second, "coordinator woken for cancelled receipt task", func() bool {
		return hasCoordWake(tkReceipt.ID, "Cancelled by user")
	})

	// 3. Wake task cancelled via stall card Stop button -> explicit "Cancelled by user (suspected stalled)".
	wakeCh := ensureStartedCh("work-wake-stalled")
	tkWake, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID: "forge", Title: "Wake Stalled Job", Prompt: "work-wake-stalled", Delivery: state.TaskDeliveryWake,
	})
	if err != nil {
		t.Fatalf("SpawnTask wake: %v", err)
	}
	<-wakeCh
	clk.Advance(16 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 8*time.Second, "wake task stall card created", func() bool {
		cur, gErr := h.GetTask(tkWake.ID)
		return gErr == nil && cur.StallAlertCardID != ""
	})
	stalledWake, _ := h.GetTask(tkWake.ID)
	if _, err := h.RespondChatCard(context.Background(), stalledWake.StallAlertCardID, ChatCardRespondRequest{ActionID: "stop"}); err != nil {
		t.Fatalf("RespondChatCard(stop): %v", err)
	}
	waitUntil(t, 8*time.Second, "coordinator woken with suspected-stalled cancel reason", func() bool {
		return hasCoordWake(tkWake.ID, "Cancelled by user (suspected stalled)")
	})

	// 4. Queued task (blocked on incomplete dependency, never started!) cancelled -> Coordinator notified!
	blockerCh := ensureStartedCh("work-blocker")
	tkBlocker, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID: "forge", Title: "Blocker Job", Prompt: "work-blocker", Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask blocker: %v", err)
	}
	<-blockerCh
	tkQueued, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID: "forge", Title: "Queued Dependent Job", Prompt: "work-queued", DependsOn: []string{tkBlocker.ID}, Delivery: state.TaskDeliverySilent, AllowNonWake: true,
	})
	if err != nil {
		t.Fatalf("SpawnTask queued: %v", err)
	}
	waitUntil(t, 2*time.Second, "queued task waiting on dep", func() bool {
		cur, gErr := h.GetTask(tkQueued.ID)
		return gErr == nil && cur.Status == state.TaskStatusQueued
	})
	if _, err := h.CancelTask(tkQueued.ID); err != nil {
		t.Fatalf("CancelTask queued: %v", err)
	}
	waitUntil(t, 8*time.Second, "coordinator woken for cancelled queued task", func() bool {
		return hasCoordWake(tkQueued.ID, "Previous status: queued", "Cancelled by user")
	})

	// 5. Ripple member (Delivery: silent, RippleID set) cancelled -> Ripple board notified & Coordinator woken!
	rip, err := st.CreateRipple(state.Ripple{
		ID:     "rpl_cancel_loop",
		BotID:  "forge",
		Title:  "Cancel Loop Ripple",
		Goal:   "verify member cancel notice",
		Status: state.RippleStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateRipple: %v", err)
	}
	rippleMemberCh := ensureStartedCh("work-ripple-member")
	tkRipple, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Title:    "@builder",
		Prompt:   "work-ripple-member",
		RippleID: rip.ID,
		Alias:    "builder",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask ripple member: %v", err)
	}
	<-rippleMemberCh
	if _, err := h.CancelTaskWithReason(tkRipple.ID, "Cancelled by user (suspected stalled)"); err != nil {
		t.Fatalf("CancelTaskWithReason ripple member: %v", err)
	}
	waitUntil(t, 8*time.Second, "ripple board notified and coordinator woken for cancelled member", func() bool {
		posts, pErr := st.ListRipplePosts(rip.ID, state.RipplePostFilter{Limit: 20})
		if pErr != nil {
			return false
		}
		var hasBoardPost bool
		for _, p := range posts {
			if strings.Contains(p.Body, "@builder") && strings.Contains(p.Body, tkRipple.ID) && strings.Contains(p.Body, "Cancelled by user (suspected stalled)") {
				hasBoardPost = true
				break
			}
		}
		return hasBoardPost && hasCoordWake("@builder", tkRipple.ID, "Cancelled by user (suspected stalled)")
	})

	// Cleanup blocker task.
	_, _ = h.cancelTask(tkBlocker.ID, true)
}

func TestTaskRedispatchClosedLoopNotifiesCoordinatorAndPreservesTimeout(t *testing.T) {
	t.Parallel()
	var wakeMu sync.Mutex
	var wakePrompts []string
	var workerCalls atomic.Int32
	run1Started := make(chan struct{})
	run2TimeoutCh := make(chan int, 1)

	rh := &recoveryTestHarness{
		kind: "redispatchloopfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				wakeMu.Lock()
				wakePrompts = append(wakePrompts, opts.Prompt)
				wakeMu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			n := workerCalls.Add(1)
			if n == 1 {
				close(run1Started)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			run2TimeoutCh <- opts.Bot.TimeoutSec
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "redispatched ok"}, nil
		},
	}
	h, st, _ := newWatchdogTestHub(t, rh)

	orig, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:      "forge",
		Title:      "Timed Worker",
		Prompt:     "do timed work",
		Delivery:   state.TaskDeliverySilent,
		TimeoutSec: 2400,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-run1Started:
	case <-time.After(3 * time.Second):
		t.Fatal("worker 1 did not start")
	}

	// Verify TimeoutSec persisted on original BotTask in SQLite.
	savedOrig, ok, err := st.GetBotTask(orig.ID)
	if err != nil || !ok || savedOrig.TimeoutSec != 2400 {
		t.Fatalf("expected persisted orig.TimeoutSec=2400, got %d (ok=%v err=%v)", savedOrig.TimeoutSec, ok, err)
	}

	replacement, err := h.RedispatchTask(context.Background(), orig.ID)
	if err != nil {
		t.Fatalf("RedispatchTask: %v", err)
	}
	if replacement.TimeoutSec != 2400 {
		t.Fatalf("expected replacement task TimeoutSec=2400, got %d", replacement.TimeoutSec)
	}

	select {
	case gotTimeout := <-run2TimeoutCh:
		if gotTimeout != 2400 {
			t.Fatalf("expected redispatched worker harness Bot.TimeoutSec=2400, got %d", gotTimeout)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for redispatched worker")
	}

	// Verify Coordinator was notified with both old and new task IDs and preserved timeout policy.
	waitUntil(t, 8*time.Second, "coordinator woken with redispatch handoff", func() bool {
		wakeMu.Lock()
		defer wakeMu.Unlock()
		for _, p := range wakePrompts {
			if strings.Contains(p, "[Task re-dispatched:") && strings.Contains(p, orig.ID) && strings.Contains(p, replacement.ID) && strings.Contains(p, "2400s") {
				return true
			}
		}
		return false
	})
}

func TestTaskKeepWaitingExtendsHardStopAndTurnTimeout(t *testing.T) {
	t.Parallel()
	workerStarted := make(chan struct{})
	release := make(chan struct{})
	var wakeMu sync.Mutex
	var wakePrompts []string
	var pauseGroupReady = make(chan struct{})

	rh := &recoveryTestHarness{
		kind: "keepwaitextendfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				wakeMu.Lock()
				wakePrompts = append(wakePrompts, opts.Prompt)
				wakeMu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Needs user decision."}, nil
			}
			close(workerStarted)
			select {
			case <-release:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	h, _, clk := newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Title:    "Long Compilation",
		Prompt:   "compile llvm",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-workerStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}

	// Attach a real pausableDeadline to verify KeepWaiting ALSO extends the underlying turn timeout!
	baseCtx, pg := harness.WithTurnTimeoutPauseGroup(context.Background())
	dlCtx, dlCancel := harness.NewPausableTimeout(baseCtx, 5*time.Minute)
	defer dlCancel()
	run := h.lookupTaskRun(tk.ID)
	origPG := run.activePauseGroup
	run.setActivePauseGroup(pg)
	defer run.setActivePauseGroup(origPG)
	close(pauseGroupReady)
	beforeDL, ok := dlCtx.Deadline()
	if !ok {
		t.Fatal("expected deadline on pausable timeout")
	}

	// At T+16m: Stage 1 wakes Coordinator -> escalates to stall card.
	clk.Advance(16 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 3*time.Second, "stall card created at T+16m", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.StallAlertCardID != ""
	})

	// At T+19m: user clicks "Keep waiting" -> snoozes next alert to T+34m AND extends hard stop to T+49m!
	clk.Advance(3 * time.Minute) // now = T+19m
	stalledTk, _ := h.GetTask(tk.ID)
	if _, err := h.RespondChatCard(context.Background(), stalledTk.StallAlertCardID, ChatCardRespondRequest{ActionID: "keep_waiting"}); err != nil {
		t.Fatalf("RespondChatCard(keep_waiting): %v", err)
	}

	// Underlying pausableDeadline must have been extended by ~30m!
	afterDL, ok := dlCtx.Deadline()
	if !ok || afterDL.Sub(beforeDL) < 25*time.Minute {
		t.Fatalf("expected underlying pausableDeadline extended by ~30m, before=%v after=%v diff=%v", beforeDL, afterDL, afterDL.Sub(beforeDL))
	}

	// At T+33m (past the original 30m hard stop, 14m after keep_waiting): MUST NOT auto-stop or re-alert!
	clk.Advance(14 * time.Minute) // now = T+33m
	h.CheckStalledTasksAt(clk.Now())
	cur, _ := h.GetTask(tk.ID)
	if cur.Status != state.TaskStatusRunning || cur.StalledAt != "" {
		t.Fatalf("expected task to survive and stay snoozed at T+33m after keep_waiting, got status=%q stalledAt=%q err=%q", cur.Status, cur.StalledAt, cur.Error)
	}

	// At T+48m (1m before extended T+49m ceiling): still running!
	clk.Advance(15 * time.Minute) // now = T+48m
	h.CheckStalledTasksAt(clk.Now())
	cur, _ = h.GetTask(tk.ID)
	if cur.Status != state.TaskStatusRunning {
		t.Fatalf("expected task still running at T+48m before extended T+49m ceiling, got status=%q", cur.Status)
	}

	// At T+50m (past extended T+49m ceiling with no progress): Stage 3 auto-stops and wakes Coordinator!
	clk.Advance(2 * time.Minute) // now = T+50m
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 8*time.Second, "task auto-stopped at extended hard-stop deadline", func() bool {
		got, gErr := h.GetTask(tk.ID)
		return gErr == nil && got.Status == state.TaskStatusCancelled && strings.Contains(got.Error, "Auto-stopped after")
	})
	waitUntil(t, 8*time.Second, "coordinator woken after extended hard-stop auto-stop", func() bool {
		wakeMu.Lock()
		defer wakeMu.Unlock()
		for _, p := range wakePrompts {
			if strings.Contains(p, "[Task auto-stopped:") && strings.Contains(p, tk.ID) {
				return true
			}
		}
		return false
	})
	close(release)
}

func TestTaskWatchdogStage3AutoStopsAfter30mAndWakesCoordinator(t *testing.T) {
	t.Parallel()
	workerStarted := make(chan struct{})
	workerCancelled := make(chan struct{})
	var wakeMu sync.Mutex
	var wakePrompts []string

	rh := &recoveryTestHarness{
		kind: "stage3autostopfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				wakeMu.Lock()
				wakePrompts = append(wakePrompts, opts.Prompt)
				wakeMu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Checking stalled task."}, nil
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("hung_cli")
			}
			close(workerStarted)
			<-ctx.Done()
			close(workerCancelled)
			return nil, ctx.Err()
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Title:    "Hung Background Worker",
		Prompt:   "run hung_cli",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-workerStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}

	// Stage 1 at 15m -> Coordinator self-check -> escalates to user stall card.
	clk.Advance(15 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 3*time.Second, "stall card created at Stage 1", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.StallAlertCardID != ""
	})
	stalledTk, _ := h.GetTask(tk.ID)
	openCardID := stalledTk.StallAlertCardID

	// Still silent at 29m: must NOT auto-stop yet!
	clk.Advance(14 * time.Minute) // total 29m
	h.CheckStalledTasksAt(clk.Now())
	cur, _ := h.GetTask(tk.ID)
	if cur.Status != state.TaskStatusRunning {
		t.Fatalf("expected task still running at 29m, got status=%q", cur.Status)
	}

	// Cross 30m with no progress and no keep_waiting -> Stage 3 auto-stops task, resolves card, wakes Coordinator!
	clk.Advance(2 * time.Minute) // total 31m
	h.CheckStalledTasksAt(clk.Now())

	select {
	case <-workerCancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("expected worker context to be cancelled by Stage 3 auto-stop")
	}

	stopped, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatalf("GetTask after auto-stop: %v", err)
	}
	if stopped.Status != state.TaskStatusCancelled || !strings.Contains(stopped.Error, "Auto-stopped after") {
		t.Fatalf("expected auto-stopped cancelled status & reason, got status=%q err=%q", stopped.Status, stopped.Error)
	}
	if stopped.StalledAt != "" || stopped.StallAlertCardID != "" {
		t.Fatalf("expected stall fields cleared on auto-stop, got stalledAt=%q card=%q", stopped.StalledAt, stopped.StallAlertCardID)
	}

	cardMsg, found, _ := st.GetMessageByUID(openCardID)
	if !found || cardMsg.Card == nil || cardMsg.Card.Status != state.ChatCardStatusDismissed || cardMsg.Card.ResolvedActionID != state.CardResolveReasonAutoAborted || cardMsg.Card.ResolvedReason != state.CardResolveReasonAutoAborted {
		t.Fatalf("expected open stall card dismissed as auto_aborted, got found=%v card=%+v", found, cardMsg.Card)
	}
	if cardMsg.Card.TaskTitle != "Hung Background Worker" {
		t.Fatalf("expected TaskTitle preserved on resolved card, got %q", cardMsg.Card.TaskTitle)
	}

	waitUntil(t, 8*time.Second, "coordinator immediately woken on 30m auto-stop", func() bool {
		wakeMu.Lock()
		defer wakeMu.Unlock()
		for _, p := range wakePrompts {
			if strings.Contains(p, "[Task auto-stopped:") && strings.Contains(p, tk.ID) && strings.Contains(p, "Auto-stopped after") {
				return true
			}
		}
		return false
	})
}

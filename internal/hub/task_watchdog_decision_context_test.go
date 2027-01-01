package hub

import (
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTaskWatchdogCumulativeDecisionContextAcrossRepeatedAllows(t *testing.T) {
	t.Parallel()
	step1Done := make(chan struct{})
	startLongCmd := make(chan struct{})
	longCmdStarted := make(chan struct{})
	repeatToolState := make(chan struct{})
	repeatToolDone := make(chan struct{})
	releaseWorker := make(chan struct{})

	var (
		promptsMu sync.Mutex
		prompts   []string
		checks    atomic.Int32
		h         *Hub
	)

	reasons := []string{
		"Checked gradle daemon logs: still compiling kotlin classes",
		"Verified javac CPU 280% and new .class artifacts written",
		"Verified dex packaging stage 85% complete in build output",
	}

	rh := &recoveryTestHarness{
		kind: "cumulcontextfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				if strings.Contains(opts.Prompt, "[Task Stall Self-Check:") {
					n := int(checks.Add(1))
					promptsMu.Lock()
					prompts = append(prompts, opts.Prompt)
					promptsMu.Unlock()
					if n <= len(reasons) {
						tasks, _ := h.ListTasks("forge", state.TaskListFilter{Status: state.TaskStatusRunning, Limit: 5})
						for _, item := range tasks {
							if _, err := h.KeepWaitingTaskWithOptions(item.ID, KeepWaitingOptions{
								ExtendMinutes: 20,
								Reason:        reasons[n-1],
								Source:        "coordinator",
							}); err != nil {
								return nil, err
							}
						}
					}
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			// Initial quick tool at T+0m.
			if opts.OnToolUse != nil {
				opts.OnToolUse("read_file")
			}
			close(step1Done)

			// Wait until T+5m, then start long blocking gradle command and emit partial output.
			select {
			case <-startLongCmd:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("gradle_assemble")
			}
			if opts.OnToolState != nil {
				opts.OnToolState(1, "gradle_assemble")
			}
			if opts.OnText != nil {
				opts.OnText("compiling :app:assembleRelease")
			}
			close(longCmdStarted)

			// At T+10m, emit another OnToolState for the SAME running command to verify
			// actionStartedAt is NOT reset by duplicate state updates for the same tool.
			select {
			case <-repeatToolState:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if opts.OnToolState != nil {
				opts.OnToolState(1, "gradle_assemble")
			}
			close(repeatToolDone)

			select {
			case <-releaseWorker:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "apk ready"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}

	var clk *watchdogTestClock
	h, _, clk = newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Android Release APK",
		Prompt:   "build android release apk",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-step1Done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker step 1 did not run")
	}

	// T+5m: start long gradle_assemble command.
	clk.Advance(5 * time.Minute)
	close(startLongCmd)
	select {
	case <-longCmdStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("long command did not start")
	}

	// T+10m: duplicate OnToolState(1, "gradle_assemble") updates lastProgressAt to T+10m
	// while preserving actionStartedAt at T+5m.
	clk.Advance(5 * time.Minute)
	close(repeatToolState)
	select {
	case <-repeatToolDone:
	case <-time.After(5 * time.Second):
		t.Fatal("repeat tool state did not run")
	}
	lastRealProgressAt := clk.Now().UTC().Format(state.FixedWidthUTCFormat)

	// T+40m (silent 30m since T+10m, command elapsed 35m since T+5m, task elapsed 40m):
	// Trigger #1 -> Coordinator inspects and allows (+20m -> snoozed until T+60m).
	clk.Advance(30 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "trigger #1 completed and allowed", func() bool {
		if checks.Load() < 1 {
			return false
		}
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.StalledAt == "" && cur.StallMeta != nil && cur.StallMeta.KeepWaitingCount == 1
	})

	after1, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatalf("GetTask after trigger #1: %v", err)
	}
	if after1.LastProgressAt != lastRealProgressAt {
		t.Fatalf("KeepWaiting must NOT overwrite LastProgressAt: got %q want %q", after1.LastProgressAt, lastRealProgressAt)
	}
	if after1.StallMeta == nil || after1.StallMeta.CheckCount != 1 || after1.StallMeta.KeepWaitingCount != 1 {
		t.Fatalf("unexpected StallMeta after #1: %+v", after1.StallMeta)
	}

	// T+61m (21m after 1st allow; cumulative silent 51m, command 56m, task 1h 1m):
	// Trigger #2 -> MUST show cumulative counts & durations and echo verification #1!
	clk.Advance(21 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "trigger #2 completed and allowed", func() bool {
		if checks.Load() < 2 {
			return false
		}
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.StalledAt == "" && cur.StallMeta != nil && cur.StallMeta.KeepWaitingCount == 2
	})

	// T+82m (21m after 2nd allow; cumulative silent 1h 12m, command 1h 17m, task 1h 22m):
	// Trigger #3 -> MUST show Trigger #3 (previously allowed 2 time(s)), cumulative durations,
	// Risk signal, AND echo both prior verification records; 3rd allow also succeeds (no hard cap!).
	clk.Advance(21 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "trigger #3 completed and allowed (no rigid allow cap)", func() bool {
		if checks.Load() < 3 {
			return false
		}
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.StalledAt == "" && cur.StallMeta != nil && cur.StallMeta.KeepWaitingCount == 3
	})

	promptsMu.Lock()
	defer promptsMu.Unlock()
	if len(prompts) < 3 {
		t.Fatalf("expected 3 coordinator self-check prompts, got %d", len(prompts))
	}

	// Trigger #1 assertions
	for _, want := range []string{
		"Trigger: #1 (consecutive no-progress check #1; previously allowed 0 time(s) via keep-waiting)",
		"Current command/action: gradle_assemble (command elapsed 35m, silent 30m; task elapsed 40m)",
		"Last output: compiling :app:assembleRelease",
		"Same-host congestion: 0 other task(s) stalled/queued",
		"--reason",
	} {
		if !strings.Contains(prompts[0], want) {
			t.Fatalf("trigger #1 prompt missing %q:\n%s", want, prompts[0])
		}
	}

	// Trigger #2 assertions (cumulative durations NOT reset!)
	for _, want := range []string{
		"Trigger: #2 (consecutive no-progress check #2; previously allowed 1 time(s) via keep-waiting)",
		"Current command/action: gradle_assemble (command elapsed 56m, silent 51m; task elapsed 1h 1m)",
		"Recent keep-waiting verification records:",
		reasons[0],
	} {
		if !strings.Contains(prompts[1], want) {
			t.Fatalf("trigger #2 prompt missing %q:\n%s", want, prompts[1])
		}
	}

	// Trigger #3 assertions (cumulative durations STILL not reset, both records echoed, risk signal present)
	for _, want := range []string{
		"Trigger: #3 (consecutive no-progress check #3; previously allowed 2 time(s) via keep-waiting)",
		"Current command/action: gradle_assemble (command elapsed 1h 17m, silent 1h 12m; task elapsed 1h 22m)",
		"already allowed 2 time(s)",
		reasons[0],
		reasons[1],
		"pause dispatching new tasks to this host",
	} {
		if !strings.Contains(prompts[2], want) {
			t.Fatalf("trigger #3 prompt missing %q:\n%s", want, prompts[2])
		}
	}

	after3, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatalf("GetTask after trigger #3: %v", err)
	}
	if after3.StallMeta == nil || after3.StallMeta.CheckCount != 3 || after3.StallMeta.KeepWaitingCount != 3 || len(after3.StallMeta.KeepWaitingHistory) != 3 {
		t.Fatalf("unexpected StallMeta after #3: %+v", after3.StallMeta)
	}
	if after3.LastProgressAt != lastRealProgressAt {
		t.Fatalf("LastProgressAt must remain %q after 3 keep-waitings, got %q", lastRealProgressAt, after3.LastProgressAt)
	}

	close(releaseWorker)
	waitUntil(t, 5*time.Second, "worker completes cleanly", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusCompleted
	})
}

func TestTaskWatchdogSameHostCongestionIsolationAndSelfExclusion(t *testing.T) {
	t.Parallel()
	coordWakeCh := make(chan string, 4)
	rh := &recoveryTestHarness{
		kind: "hostcongfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				if strings.Contains(opts.Prompt, "[Task Stall Self-Check:") {
					coordWakeCh <- opts.Prompt
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	t0 := clk.Now().UTC()
	t0Str := t0.Format(state.FixedWidthUTCFormat)
	recentStr := t0.Add(14 * time.Minute).Format(state.FixedWidthUTCFormat)

	// Host A ("predator-a0c1"): target task + 1 simultaneously stalled peer + 1 queued peer + 1 healthy running peer.
	target, err := st.CreateBotTask(state.BotTask{
		BotID:          "forge",
		Kind:           state.TaskKindWorker,
		Title:          "Predator Target Task",
		Prompt:         "run build",
		Status:         state.TaskStatusRunning,
		DeviceID:       "predator-a0c1",
		StartedAt:      t0Str,
		LastProgressAt: t0Str,
		CurrentAction:  "run_tests",
		Delivery:       state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("CreateBotTask target: %v", err)
	}
	// Register placement record with AgentHostID to verify AgentHostID matching too.
	h.cacheTaskPlacement(target.ID, taskPlacementRecord{
		Decision: execplane.PlacementDecision{
			Mode:          execplane.ModeRemoteSamePeer,
			BrainPeerID:   "predator-a0c1",
			BrainPeerName: "Predator",
		},
		TargetDeviceID: "predator-a0c1",
	})

	peerStalled, err := st.CreateBotTask(state.BotTask{
		BotID:          "forge",
		Kind:           state.TaskKindWorker,
		Title:          "Predator Peer Stalled",
		Prompt:         "peer stalled",
		Status:         state.TaskStatusRunning,
		DeviceID:       "predator-a0c1",
		StartedAt:      t0Str,
		LastProgressAt: t0Str,
		CurrentAction:  "lint",
		Delivery:       state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("CreateBotTask peerStalled: %v", err)
	}
	// Note: peerStalled does NOT have StalledAt set yet — verify simultaneous-tick detection catches it!
	_ = peerStalled

	if _, err := st.CreateBotTask(state.BotTask{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Predator Peer Queued",
		Prompt:   "peer queued",
		Status:   state.TaskStatusQueued,
		DeviceID: "predator-a0c1",
		Delivery: state.TaskDeliverySilent,
	}); err != nil {
		t.Fatalf("CreateBotTask peerQueued: %v", err)
	}

	if _, err := st.CreateBotTask(state.BotTask{
		BotID:          "forge",
		Kind:           state.TaskKindWorker,
		Title:          "Predator Peer Healthy",
		Prompt:         "peer healthy",
		Status:         state.TaskStatusRunning,
		DeviceID:       "predator-a0c1",
		StartedAt:      t0Str,
		LastProgressAt: recentStr,
		CurrentAction:  "editing",
		Delivery:       state.TaskDeliverySilent,
	}); err != nil {
		t.Fatalf("CreateBotTask peerHealthy: %v", err)
	}

	// Host B ("mac-mini-9999"): 1 stalled + 1 queued -> MUST be isolated from Predator!
	if _, err := st.CreateBotTask(state.BotTask{
		BotID:          "forge",
		Kind:           state.TaskKindWorker,
		Title:          "MacMini Stalled",
		Prompt:         "macmini stalled",
		Status:         state.TaskStatusRunning,
		DeviceID:       "mac-mini-9999",
		StartedAt:      t0Str,
		LastProgressAt: t0Str,
		StalledAt:      t0Str,
		Delivery:       state.TaskDeliverySilent,
	}); err != nil {
		t.Fatalf("CreateBotTask macmini stalled: %v", err)
	}
	if _, err := st.CreateBotTask(state.BotTask{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "MacMini Queued",
		Prompt:   "macmini queued",
		Status:   state.TaskStatusQueued,
		DeviceID: "mac-mini-9999",
		Delivery: state.TaskDeliverySilent,
	}); err != nil {
		t.Fatalf("CreateBotTask macmini queued: %v", err)
	}

	// Local host ("local"): 1 stalled -> MUST be isolated from Predator!
	if _, err := st.CreateBotTask(state.BotTask{
		BotID:          "forge",
		Kind:           state.TaskKindWorker,
		Title:          "Local Stalled",
		Prompt:         "local stalled",
		Status:         state.TaskStatusRunning,
		DeviceID:       "local",
		StartedAt:      t0Str,
		LastProgressAt: t0Str,
		StalledAt:      t0Str,
		Delivery:       state.TaskDeliverySilent,
	}); err != nil {
		t.Fatalf("CreateBotTask local stalled: %v", err)
	}

	// Advance 16m (>= unified 15m threshold) and check congestion directly + via CheckStalledTasksAt.
	clk.Advance(16 * time.Minute)
	now := clk.Now()

	activeTasks, err := st.ListBotTasks("", state.TaskListFilter{
		Statuses: []string{state.TaskStatusRunning, state.TaskStatusQueued},
		Limit:    50,
	})
	if err != nil {
		t.Fatalf("ListBotTasks: %v", err)
	}
	cong := h.computeSameHostCongestion(activeTasks, target, now, nil)
	if cong.StalledCount != 1 || cong.QueuedCount != 1 || cong.StalledOrQueued() != 2 || cong.OtherRunning != 1 {
		t.Fatalf("unexpected Predator same-host congestion (must exclude self & isolate other hosts): %+v", cong)
	}

	// Trigger watchdog and verify prompt surfaced exact congestion + host-wide risk guidance.
	h.CheckStalledTasksAt(now)
	var targetPrompt string
	deadline := time.After(5 * time.Second)
	for targetPrompt == "" {
		select {
		case p := <-coordWakeCh:
			if strings.Contains(p, target.ID) {
				targetPrompt = p
			}
		case <-deadline:
			t.Fatal("timed out waiting for Predator Target Task self-check wake")
		}
	}
	for _, want := range []string{
		"Same-host congestion: 2 other task(s) stalled/queued on host Predator (1 stalled, 1 queued; 1 other running)",
		"Risk signal: 2 other task(s) stalled/queued on the same host (possible host-wide congestion)",
		"pause dispatching new tasks to this host",
	} {
		if !strings.Contains(targetPrompt, want) {
			t.Fatalf("self-check prompt missing congestion detail %q:\n%s", want, targetPrompt)
		}
	}

	// Verify local host normalization: "" and "local" collapse to the same host key.
	localA := state.BotTask{ID: "tsk_la", DeviceID: "", Status: state.TaskStatusRunning, StalledAt: t0Str}
	localB := state.BotTask{ID: "tsk_lb", DeviceID: "local", Status: state.TaskStatusQueued}
	localCong := h.computeSameHostCongestion([]state.BotTask{localA, localB}, localA, now, nil)
	if localCong.HostKey != "local" || localCong.QueuedCount != 1 || localCong.StalledOrQueued() != 1 {
		t.Fatalf("expected empty and 'local' DeviceID to normalize to same local host, got %+v", localCong)
	}
}

func TestKeepWaitingVerificationEvidenceEnforcement(t *testing.T) {
	t.Parallel()
	rh := &recoveryTestHarness{
		kind: "verifyenforcefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	t0 := clk.Now().UTC().Format(state.FixedWidthUTCFormat)
	tk, err := st.CreateBotTask(state.BotTask{
		BotID:          "forge",
		Kind:           state.TaskKindWorker,
		Title:          "Verification Gate Task",
		Prompt:         "run heavy job",
		Status:         state.TaskStatusRunning,
		StartedAt:      t0,
		LastProgressAt: t0,
		CurrentAction:  "go test ./...",
		Delivery:       state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}

	// All blind / empty / generic reasons from coordinator MUST be rejected.
	rejectedReasons := []string{
		"",
		"   ",
		"ok",
		"wait",
		"keep waiting",
		"Still running.",
		"looks good",
		"normal",
		"........",
		"aaaaaaaaaa",
		"继续等待", // i18n:allow-cjk
		"正常",   // i18n:allow-cjk
	}
	for _, r := range rejectedReasons {
		if _, err := h.KeepWaitingTaskWithOptions(tk.ID, KeepWaitingOptions{
			Source: "coordinator",
			Reason: r,
		}); !errors.Is(err, ErrKeepWaitingReasonRequired) {
			t.Fatalf("KeepWaitingTaskWithOptions(reason=%q) err = %v, want ErrKeepWaitingReasonRequired", r, err)
		}
	}
	// Empty Source also defaults to coordinator and must reject empty reason.
	if _, err := h.KeepWaitingTask(tk.ID); !errors.Is(err, ErrKeepWaitingReasonRequired) {
		t.Fatalf("KeepWaitingTask(no reason) err = %v, want ErrKeepWaitingReasonRequired", err)
	}

	// Substantive verification evidence MUST succeed and persist in StallMeta.
	clk.Advance(12 * time.Minute)
	got, err := h.KeepWaitingTaskWithOptions(tk.ID, KeepWaitingOptions{
		Source:        "coordinator",
		ExtendMinutes: 15,
		Reason:        "Inspected task_read: go test compiling package 14/22 with fresh output",
	})
	if err != nil {
		t.Fatalf("KeepWaitingTaskWithOptions(valid reason) failed: %v", err)
	}
	if got.StallMeta == nil || got.StallMeta.KeepWaitingCount != 1 || len(got.StallMeta.KeepWaitingHistory) != 1 {
		t.Fatalf("expected persisted KeepWaitingCount=1, got %+v", got.StallMeta)
	}
	if got.StallMeta.KeepWaitingHistory[0].Reason != "Inspected task_read: go test compiling package 14/22 with fresh output" {
		t.Fatalf("unexpected persisted reason: %+v", got.StallMeta.KeepWaitingHistory[0])
	}
	if got.LastProgressAt != t0 {
		t.Fatalf("KeepWaiting must preserve LastProgressAt=%q, got %q", t0, got.LastProgressAt)
	}

	// Chinese concrete verification evidence also succeeds.
	if _, err := h.KeepWaitingTaskWithOptions(tk.ID, KeepWaitingOptions{
		Source: "coordinator",
		Reason: "已查构建日志，正在编译第 12 个模块", // i18n:allow-cjk
	}); err != nil {
		t.Fatalf("KeepWaitingTaskWithOptions(valid zh reason) failed: %v", err)
	}

	// Explicit human user action (source="user") still allows empty reason (UI button compatibility),
	// while still incrementing cumulative KeepWaitingCount and recording user confirmation in history.
	afterUser, err := h.KeepWaitingTaskWithOptions(tk.ID, KeepWaitingOptions{
		Source: "user",
	})
	if err != nil {
		t.Fatalf("KeepWaitingTaskWithOptions(source=user) failed: %v", err)
	}
	if afterUser.StallMeta == nil || afterUser.StallMeta.KeepWaitingCount != 3 || len(afterUser.StallMeta.KeepWaitingHistory) != 3 {
		t.Fatalf("expected KeepWaitingCount=3 after user allow, got %+v", afterUser.StallMeta)
	}
	if afterUser.StallMeta.KeepWaitingHistory[2].Source != "user" || afterUser.StallMeta.KeepWaitingHistory[2].Reason == "" {
		t.Fatalf("expected user confirmation recorded in history, got %+v", afterUser.StallMeta.KeepWaitingHistory[2])
	}
}

func TestTaskWatchdogStallMetaSurvivesRecoveryHydration(t *testing.T) {
	t.Parallel()
	rh := &recoveryTestHarness{
		kind: "stallmetarecoverfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	started := clk.Now().UTC().Format(state.FixedWidthUTCFormat)
	actionStart := clk.Now().UTC().Add(2 * time.Minute).Format(state.FixedWidthUTCFormat)
	tk, err := st.CreateBotTask(state.BotTask{
		BotID:          "forge",
		Kind:           state.TaskKindWorker,
		Title:          "Recovered Stall Telemetry Task",
		Prompt:         "build",
		Status:         state.TaskStatusRunning,
		StartedAt:      started,
		LastProgressAt: actionStart,
		CurrentAction:  "cargo build --release",
		StallMeta: &state.TaskStallMeta{
			CheckCount:        2,
			KeepWaitingCount:  2,
			ActionStartedAt:   actionStart,
			LastKeepWaitingAt: clk.Now().UTC().Add(35 * time.Minute).Format(state.FixedWidthUTCFormat),
			KeepWaitingHistory: []state.TaskKeepWaitingRecord{
				{At: clk.Now().UTC().Add(20 * time.Minute).Format(state.FixedWidthUTCFormat), Source: "coordinator", Reason: "Checked cargo build artifacts growing"},
				{At: clk.Now().UTC().Add(35 * time.Minute).Format(state.FixedWidthUTCFormat), Source: "coordinator", Reason: "Checked rustc linking final binary"},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}

	// Reload from SQLite and register a fresh activeTaskRun (simulating Hub restart recovery).
	reloaded, ok, err := st.GetBotTaskFresh(tk.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTaskFresh: ok=%v err=%v", ok, err)
	}
	if reloaded.StallMeta == nil || reloaded.StallMeta.CheckCount != 2 || reloaded.StallMeta.KeepWaitingCount != 2 || len(reloaded.StallMeta.KeepWaitingHistory) != 2 {
		t.Fatalf("StallMeta did not round-trip through SQLite: %+v", reloaded.StallMeta)
	}

	h.tasksMu.Lock()
	run := h.registerTaskRunLocked(reloaded, 0, TaskSpawnRequest{BotID: "forge"})
	h.tasksMu.Unlock()

	snap := run.stallCheckSnapshot()
	if snap.stallCheckCount != 2 || snap.keepWaitingCount != 2 || len(snap.keepWaitingHistory) != 2 {
		t.Fatalf("registerTaskRunLocked failed to hydrate StallMeta: %+v", snap)
	}
	if snap.actionStartedAt.UTC().Format(state.FixedWidthUTCFormat) != actionStart {
		t.Fatalf("registerTaskRunLocked failed to hydrate actionStartedAt: got %v want %q", snap.actionStartedAt, actionStart)
	}
}

func TestRippleWatchdogReportsActualIdleDurationTriggerCountAndHostCongestion(t *testing.T) {
	t.Parallel()
	rh := &recoveryTestHarness{
		kind: "ripplewatchdogctx",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	t0 := clk.Now().UTC()
	t0Str := t0.Format(state.FixedWidthUTCFormat)
	rip, err := st.CreateRipple(state.Ripple{
		ID:              "rpl_watchdog_ctx",
		BotID:           "forge",
		Title:           "Deploy Pipeline",
		Goal:            "verify ripple watchdog context",
		Status:          state.RippleStatusActive,
		DeviceID:        "predator-a0c1",
		StallTimeoutSec: 300, // 5m threshold
		CreatedAt:       t0Str,
	})
	if err != nil {
		t.Fatalf("CreateRipple: %v", err)
	}
	if _, err := st.CreateBotTask(state.BotTask{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "@builder",
		Prompt:   "build",
		Status:   state.TaskStatusWaiting,
		DeviceID: "predator-a0c1",
		RippleID: rip.ID,
		Alias:    "builder",
		Delivery: state.TaskDeliverySilent,
	}); err != nil {
		t.Fatalf("CreateBotTask ripple member: %v", err)
	}
	// Another queued task on the same host ("predator-a0c1") to verify host congestion reporting.
	if _, err := st.CreateBotTask(state.BotTask{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Queued Host Peer",
		Prompt:   "peer",
		Status:   state.TaskStatusQueued,
		DeviceID: "predator-a0c1",
		Delivery: state.TaskDeliverySilent,
	}); err != nil {
		t.Fatalf("CreateBotTask queued peer: %v", err)
	}
	if _, err := st.AppendRipplePost(state.RipplePost{
		RippleID:    rip.ID,
		BotID:       "forge",
		AuthorKind:  state.RippleAuthorWorker,
		AuthorID:    "builder",
		AuthorAlias: "builder",
		Body:        "waiting for next step",
		CreatedAt:   t0.Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatalf("AppendRipplePost: %v", err)
	}

	// Advance 18m (well above 5m threshold) -> notice #1 must report ACTUAL 18m idle (not 300s) + congestion!
	clk.Advance(18 * time.Minute)
	h.checkStalledRipplesAt(clk.Now())

	posts, err := st.ListRipplePosts(rip.ID, state.RipplePostFilter{Limit: 20})
	if err != nil {
		t.Fatalf("ListRipplePosts: %v", err)
	}
	var notice1 string
	for _, p := range posts {
		if p.AuthorKind == state.RippleAuthorSystem && strings.Contains(p.Body, "Watchdog notice") {
			notice1 = p.Body
		}
	}
	if notice1 == "" {
		t.Fatalf("expected ripple watchdog notice #1, got posts=%+v", posts)
	}
	for _, want := range []string{
		"Watchdog notice (#1) [total #1]:",
		"stalled for 18m",
		"threshold 5m",
		"ripple elapsed 18m",
		"same-host congestion: 1 other task(s) stalled/queued on host predator-a0c1 (1 queued)",
		"pause new dispatches to this host",
	} {
		if !strings.Contains(notice1, want) {
			t.Fatalf("ripple watchdog notice #1 missing %q:\n%s", want, notice1)
		}
	}

	// New post followed by another 12m idle -> notice #2 increments cumulative notice count!
	if _, err := st.AppendRipplePost(state.RipplePost{
		RippleID:    rip.ID,
		BotID:       "forge",
		AuthorKind:  state.RippleAuthorCoordinator,
		AuthorID:    "coordinator",
		AuthorAlias: "coordinator",
		Body:        "checking status",
		CreatedAt:   clk.Now().UTC().Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatalf("AppendRipplePost #2: %v", err)
	}
	clk.Advance(12 * time.Minute)
	h.checkStalledRipplesAt(clk.Now())
	posts, _ = st.ListRipplePosts(rip.ID, state.RipplePostFilter{Limit: 20})
	var notice2 string
	for _, p := range posts {
		if p.AuthorKind == state.RippleAuthorSystem && strings.Contains(p.Body, "[total #2]:") {
			notice2 = p.Body
		}
	}
	if notice2 == "" || !strings.Contains(notice2, "stalled for 12m") || !strings.Contains(notice2, "ripple elapsed 30m") {
		t.Fatalf("expected ripple watchdog notice #2 with actual stall 12m and total elapsed 30m, got %q", notice2)
	}
}

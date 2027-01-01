package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTaskWatchdogFixed15mIntervalConsecutiveEscalationAndProgressReset(t *testing.T) {
	t.Parallel()
	workerStarted := make(chan struct{})
	emitProgressCh := make(chan struct{}, 2)
	progressDoneCh := make(chan struct{}, 2)
	releaseWorker := make(chan struct{})

	var (
		promptsMu sync.Mutex
		prompts   []string
		checks    atomic.Int32
		h         *Hub
	)

	rh := &recoveryTestHarness{
		kind: "fixed15mescalatefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				if strings.Contains(opts.Prompt, "[Task Stall Self-Check:") {
					n := int(checks.Add(1))
					promptsMu.Lock()
					prompts = append(prompts, opts.Prompt)
					promptsMu.Unlock()
					tasks, _ := h.ListTasks("forge", state.TaskListFilter{Status: state.TaskStatusRunning, Limit: 5})
					for _, item := range tasks {
						// Omit ExtendMinutes to verify default is fixed 15m (no stepped backoff).
						if _, err := h.KeepWaitingTaskWithOptions(item.ID, KeepWaitingOptions{
							Reason: "Verified active build job still progressing on CI check #" + string(rune('0'+n)),
							Source: "coordinator",
						}); err != nil {
							return nil, err
						}
					}
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			// Simulate a long blocking command (gh run watch / gradle) so we verify
			// even blocking tools follow the unified 15m first & subsequent check interval.
			if opts.OnToolUse != nil {
				opts.OnToolUse("gh run watch 12345")
			}
			if opts.OnToolState != nil {
				opts.OnToolState(1, "gh run watch 12345")
			}
			close(workerStarted)
			for {
				select {
				case <-emitProgressCh:
					if opts.OnText != nil {
						opts.OnText("CI job completed, starting verification tests")
					}
					if opts.OnToolState != nil {
						opts.OnToolState(0, "")
					}
					progressDoneCh <- struct{}{}
				case <-releaseWorker:
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
		},
	}

	var clk *watchdogTestClock
	h, _, clk = newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "CI Watch Task",
		Prompt:   "watch CI and verify",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-workerStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}

	// 1. T+10m and T+14m: MUST NOT fire before unified 15m first check (no 10m check).
	for _, delta := range []time.Duration{10 * time.Minute, 4 * time.Minute} {
		clk.Advance(delta)
		h.CheckStalledTasksAt(clk.Now())
		if checks.Load() != 0 {
			t.Fatalf("expected 0 checks before 15m (now=%v), got %d", clk.Now(), checks.Load())
		}
	}

	// 2. T+15m: Check #1 fires -> default KeepWaiting extends by fixed 15m (to T+30m).
	clk.Advance(1 * time.Minute) // T+15m
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "check #1 completed and snoozed", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && checks.Load() == 1 && cur.StalledAt == "" && cur.StallMeta != nil && cur.StallMeta.ConsecutiveCheckCount == 1
	})
	after1, _ := h.GetTask(tk.ID)
	if after1.StallMeta == nil || after1.StallMeta.SnoozedUntil == "" {
		t.Fatalf("expected persisted SnoozedUntil after check #1, got %+v", after1.StallMeta)
	}

	// 3. T+29m (+14m after check #1): still within fixed 15m grace -> NO check #2 yet.
	clk.Advance(14 * time.Minute) // T+29m
	h.CheckStalledTasksAt(clk.Now())
	if checks.Load() != 1 {
		t.Fatalf("expected still 1 check at +14m into grace, got %d", checks.Load())
	}

	// 4. T+30m (+15m after check #1): Check #2 fires (fixed 15m, no stepped backoff) -> default KeepWaiting extends by fixed 15m (to T+45m).
	clk.Advance(1 * time.Minute) // T+30m
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "check #2 completed and snoozed", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && checks.Load() == 2 && cur.StalledAt == "" && cur.StallMeta != nil && cur.StallMeta.ConsecutiveCheckCount == 2
	})

	// 5. T+44m (+14m after check #2): still within fixed 15m grace -> NO check #3 yet.
	clk.Advance(14 * time.Minute) // T+44m
	h.CheckStalledTasksAt(clk.Now())
	if checks.Load() != 2 {
		t.Fatalf("expected still 2 checks at +14m into 2nd grace, got %d", checks.Load())
	}

	// 6. T+45m (+15m after check #2): Check #3 fires (proves NO stepped backoff to 20m/30m!).
	clk.Advance(1 * time.Minute) // T+45m
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "check #3 completed at fixed +15m interval", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && checks.Load() == 3 && cur.StalledAt == "" && cur.StallMeta != nil && cur.StallMeta.ConsecutiveCheckCount == 3
	})

	// 7. Real progress resumes at T+46m -> ConsecutiveCheckCount resets to 0, ProgressEpoch advances, SnoozedUntil clears!
	clk.Advance(1 * time.Minute) // T+46m
	emitProgressCh <- struct{}{}
	select {
	case <-progressDoneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not emit progress")
	}
	waitUntil(t, 5*time.Second, "real progress resets ConsecutiveCheckCount to 0", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.StallMeta != nil && cur.StallMeta.ConsecutiveCheckCount == 0 && cur.StallMeta.ProgressEpoch >= 1 && cur.StallMeta.SnoozedUntil == ""
	})

	// 8. Another 15m of silence (T+61m) -> Check #4 fires as consecutive check #1 again (reset verified!).
	clk.Advance(15 * time.Minute) // T+61m
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "check #4 fires with reset consecutive count = 1", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && checks.Load() == 4 && cur.StalledAt == "" && cur.StallMeta != nil && cur.StallMeta.ConsecutiveCheckCount == 1 && cur.StallMeta.CheckCount == 4
	})

	promptsMu.Lock()
	defer promptsMu.Unlock()
	if len(prompts) != 4 {
		t.Fatalf("expected 4 self-check prompts, got %d", len(prompts))
	}

	// Check #1 prompt: normal silent allow guidance, NO escalated pressure.
	if !strings.Contains(prompts[0], "consecutive no-progress check #1") || !strings.Contains(prompts[0], "NO_REPLY") {
		t.Fatalf("check #1 prompt missing consecutive #1 / NO_REPLY silent allow guidance:\n%s", prompts[0])
	}
	if strings.Contains(prompts[0], "ESCALATED PRESSURE") {
		t.Fatalf("check #1 prompt must NOT trigger ESCALATED PRESSURE:\n%s", prompts[0])
	}

	// Check #2 & #3 prompts: escalated pressure prohibiting blind waiting and driving better strategy.
	for idx, p := range prompts[1:3] {
		for _, want := range []string{"ESCALATED PRESSURE", "DO NOT blindly extend", "wakeup_schedule"} {
			if !strings.Contains(p, want) {
				t.Fatalf("check #%d prompt missing %q:\n%s", idx+2, want, p)
			}
		}
	}

	// Check #4 prompt (after real progress reset): back to consecutive check #1, NO escalated pressure!
	if !strings.Contains(prompts[3], "Trigger: #4 (consecutive no-progress check #1;") {
		t.Fatalf("check #4 prompt should reset consecutive count to #1:\n%s", prompts[3])
	}
	if strings.Contains(prompts[3], "ESCALATED PRESSURE") {
		t.Fatalf("check #4 prompt after real progress reset must NOT trigger ESCALATED PRESSURE:\n%s", prompts[3])
	}

	close(releaseWorker)
	waitUntil(t, 5*time.Second, "worker finishes cleanly", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusCompleted
	})
}

func TestTaskWatchdogSilentAllowSuppressesChatBubblesEvenWithoutNoReply(t *testing.T) {
	t.Parallel()
	workerStarted := make(chan struct{})
	releaseWorker := make(chan struct{})
	var checks atomic.Int32
	var h *Hub

	rh := &recoveryTestHarness{
		kind: "silentallowfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				if strings.Contains(opts.Prompt, "[Task Stall Self-Check:") {
					n := checks.Add(1)
					tasks, _ := h.ListTasks("forge", state.TaskListFilter{Status: state.TaskStatusRunning, Limit: 5})
					for _, item := range tasks {
						if _, err := h.KeepWaitingTaskWithOptions(item.ID, KeepWaitingOptions{
							Reason: "Verified process PID 1234 actively building target",
							Source: "coordinator",
						}); err != nil {
							return nil, err
						}
					}
					if n == 1 {
						// Even if the LLM forgets NO_REPLY on Check #1 routine allow and emits
						// routine confirmation chatter, the delivery guardrail MUST keep it silent!
						return &harness.TurnResult{
							BotID: opts.Bot.ID,
							Text:  "Verified task is still running normally, extended monitoring by 15 minutes.",
						}, nil
					}
					// On Check #2+, explicit justification why waiting is unavoidable IS allowed to reach the user.
					return &harness.TurnResult{
						BotID: opts.Bot.ID,
						Text:  "Still compiling LLVM from source after 30m; cannot split further, keeping wait for 15m.",
					}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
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

	var st *state.Store
	var clk *watchdogTestClock
	h, st, clk = newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Silent Allow Check Task",
		Prompt:   "compile llvm",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-workerStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}

	// Check #1 at T+15m -> routine allow MUST emit 0 visible assistant bubbles and 0 stall cards!
	clk.Advance(15 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "check #1 completed", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && checks.Load() == 1 && cur.StalledAt == "" && cur.StallMeta != nil && cur.StallMeta.KeepWaitingCount == 1
	})
	// Ensure turn persistence has settled by checking the silent internal audit row in SQLite
	// and confirming ZERO visible assistant bubbles / stall cards exist in ListMessages.
	waitUntil(t, 3*time.Second, "check #1 internal audit recorded silently", func() bool {
		var count int
		_ = st.DB().QueryRow(`SELECT COUNT(*) FROM messages WHERE bot_id = 'forge' AND role = 'internal' AND text LIKE '%extended monitoring by 15 minutes%'`).Scan(&count)
		return count >= 1
	})
	msgs, _ := st.ListMessages("forge", 50)
	for _, m := range msgs {
		if m.Role == "assistant" {
			t.Fatalf("Check #1 routine keep-waiting must NOT emit visible assistant bubble, got: %+v", m)
		}
		if m.Role == "card" && m.Card != nil && m.Card.Code == CardCodeTaskStalled {
			t.Fatalf("Check #1 routine keep-waiting must NOT emit stall card, got: %+v", m.Card)
		}
	}

	// Check #2 at T+30m -> explicit non-NO_REPLY explanation IS delivered to the user (still 0 stall cards since extended).
	clk.Advance(15 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "check #2 explicit justification delivered", func() bool {
		all, _ := st.ListMessages("forge", 50)
		for _, m := range all {
			if m.Role == "assistant" && strings.Contains(m.Text, "cannot split further") {
				return true
			}
		}
		return false
	})
	if pending := h.findPendingTaskStallCards("forge", tk.ID); len(pending) != 0 {
		t.Fatalf("expected 0 stall cards after Check #2 keep-waiting, got %d", len(pending))
	}

	close(releaseWorker)
	waitUntil(t, 5*time.Second, "worker finishes", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusCompleted
	})
}

func TestTaskWatchdogGracePeriodSurvivesHostSwitchConcurrencyAndNeverFalsePopsCard(t *testing.T) {
	t.Parallel()
	ownerStarted := make(chan struct{})
	ownerRelease := make(chan struct{})
	var hostBWakes atomic.Int32

	ownerHarness := &recoveryTestHarness{
		kind: "hostswitchownerfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			close(ownerStarted)
			select {
			case <-ownerRelease:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	hostBHarness := &recoveryTestHarness{
		kind: "hostswitchpeerfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				hostBWakes.Add(1)
				// Simulate exact 12:39 incident: Coordinator recognizes task was extended 5s ago
				// and intentionally does NOT call task_keep_waiting a second time.
				return &harness.TurnResult{
					BotID: opts.Bot.ID,
					Text:  "Already extended 5 seconds ago; no need to call task_keep_waiting again.",
				}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
		},
	}

	newClusterHub := func(hostID string, hImpl harness.Harness, peerID string) (*Hub, *watchdogTestClock) {
		dir := t.TempDir()
		store, err := state.NewStore(filepath.Join(dir, "state", "sessions.json"))
		if err != nil {
			t.Fatalf("NewStore(%s): %v", hostID, err)
		}
		t.Cleanup(func() { _ = store.Close() })
		_ = store.GetOrCreateHostID(hostID)
		reg := harness.NewRegistry()
		reg.Register(hImpl)
		cfg := &config.HubConfig{
			ProjectRoot: dir,
			SharedDir:   filepath.Join(dir, "workspaces", "_shared"),
			StateFile:   filepath.Join(dir, "state", "sessions.json"),
			Sync: &config.SyncConfig{
				Peers: []config.SyncPeerConfig{
					{ID: peerID, Label: peerID, URL: "http://127.0.0.1:1"},
				},
			},
			Bots: []config.BotConfig{
				{ID: "forge", Name: "Forge", Harness: hImpl.Kind(), Workspace: filepath.Join(dir, "workspaces", "forge")},
			},
		}
		h := NewWithOptions(cfg, store, nil, reg, HubOptions{DisableAutoRecovery: true, SkipStartupSettlement: true})
		t.Cleanup(func() { h.Close() })
		clk := &watchdogTestClock{now: time.Date(2027, 1, 1, 4, 20, 0, 0, time.UTC)}
		h.setNowFunc(clk.Now)
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("GenerateKey: %v", err)
		}
		evLog, err := h.OpenEventLog(filepath.Join(dir, "state", "eventlog.db"), priv)
		if err != nil {
			t.Fatalf("OpenEventLog(%s): %v", hostID, err)
		}
		t.Cleanup(func() { _ = evLog.Close() })
		return h, clk
	}

	hostA, clkA := newClusterHub("predator", ownerHarness, "mbp")
	hostB, clkB := newClusterHub("mbp", hostBHarness, "predator")

	tk, err := hostA.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindRoutine,
		Title:    "CI Monitor",
		Prompt:   "gh run watch",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask on hostA: %v", err)
	}
	select {
	case <-ownerStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("owner task did not start")
	}

	// T+15m on Host A: Check #1 fires, Coordinator extends by 15m (grace valid until T+30m).
	clkA.Advance(15 * time.Minute)
	clkB.Advance(15 * time.Minute)
	hostA.CheckStalledTasksAt(clkA.Now())
	waitUntil(t, 5*time.Second, "hostA stall check #1 marked", func() bool {
		cur, gErr := hostA.GetTask(tk.ID)
		return gErr == nil && cur.StallMeta != nil && cur.StallMeta.ConsecutiveCheckCount == 1
	})
	extended, err := hostA.KeepWaitingTaskWithOptions(tk.ID, KeepWaitingOptions{
		Source: "coordinator",
		Reason: "Verified gh run watch job 12/13 running cleanly on GitHub Actions",
	})
	if err != nil {
		t.Fatalf("KeepWaitingTaskWithOptions on hostA: %v", err)
	}
	if extended.StallMeta == nil || extended.StallMeta.SnoozedUntil == "" || extended.StallMeta.ConsecutiveCheckCount != 1 {
		t.Fatalf("expected persisted SnoozedUntil and ConsecutiveCheckCount=1, got %+v", extended.StallMeta)
	}

	// Sync EventLog to Host B -> Host B receives persisted SnoozedUntil & ConsecutiveCheckCount.
	reconcileEventLogsPair(t, hostA.EventLog(), hostB.EventLog())
	hostB.SyncMeshLedger(context.Background())

	// Simulate host switch: Host B takes ownership of the task (registers a fresh activeTaskRun
	// hydrated from SQLite, preserving LastProgressAt from T+0m).
	syncedOnB, ok, err := hostB.store.GetBotTaskFresh(tk.ID)
	if err != nil || !ok {
		t.Fatalf("hostB GetBotTaskFresh: ok=%v err=%v", ok, err)
	}
	syncedOnB.OriginHost = hostB.selfCanonicalScheduleID()
	if err := hostB.store.UpdateBotTask(syncedOnB); err != nil {
		t.Fatalf("hostB UpdateBotTask takeover: %v", err)
	}
	hostB.tasksMu.Lock()
	runB := hostB.registerTaskRunLocked(syncedOnB, 0, TaskSpawnRequest{BotID: "forge"})
	if ts, parsed := parseTimestamp(syncedOnB.LastProgressAt); parsed {
		runB.lastProgressAt = ts
	}
	hostB.tasksMu.Unlock()

	// Bug (a) regression: 5 seconds after Host A extended 15m, Host B runs watchdog ticks
	// (and also at +5m, +14m) -> MUST NOT re-trigger check or wake Coordinator!
	for _, step := range []time.Duration{5 * time.Second, 5 * time.Minute, 9 * time.Minute} {
		clkB.Advance(step)
		hostB.CheckStalledTasksAt(clkB.Now())
		if hostBWakes.Load() != 0 {
			t.Fatalf("Bug (a) regression: hostB woke Coordinator during active grace window after +%v (wakes=%d)", step, hostBWakes.Load())
		}
		curB, _ := hostB.GetTask(tk.ID)
		if curB.StalledAt != "" || curB.StallAlertCardID != "" {
			t.Fatalf("Bug (a) regression: hostB marked task stalled during active grace window: stalledAt=%q card=%q", curB.StalledAt, curB.StallAlertCardID)
		}
	}

	// Bug (b) regression: Even if a stale StalledAt was somehow present AND escalateTaskStallToUserCard
	// is invoked directly while grace deadline is still valid (without Coordinator re-calling keep-waiting),
	// MUST NEVER pop an orange "May be stalled" user card, and MUST clear the stale StalledAt!
	staleNow := clkB.Now()
	staleStr := staleNow.Format(state.FixedWidthUTCFormat)
	runB.mu.Lock()
	runB.stalledAt = staleNow
	runB.stallStage = taskStallStageCoordinatorCheck
	epB := runB.stallEpisodeSeq
	runB.mu.Unlock()
	_ = hostB.store.UpdateBotTaskProgress(tk.ID, syncedOnB.LastProgressAt, syncedOnB.CurrentAction, staleStr, "")

	hostB.escalateTaskStallToUserCard(tk.ID, epB, staleNow, "Already extended 5s ago; no duplicate keep-waiting needed.")
	if pending := hostB.findPendingTaskStallCards("forge", tk.ID); len(pending) != 0 {
		t.Fatalf("Bug (b) regression: popped %d stall card(s) while grace window is still valid!", len(pending))
	}
	afterEsc, _ := hostB.GetTask(tk.ID)
	if afterEsc.StalledAt != "" || afterEsc.StallAlertCardID != "" {
		t.Fatalf("expected escalateTaskStallToUserCard during active grace to clear stale StalledAt, got stalledAt=%q card=%q", afterEsc.StalledAt, afterEsc.StallAlertCardID)
	}

	// Also verify concurrent CheckStalledTasksAt vs KeepWaitingTaskWithOptions race safety on Host A.
	var wg sync.WaitGroup
	startBarrier := make(chan struct{})
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startBarrier
			if idx%2 == 0 {
				hostA.CheckStalledTasksAt(clkA.Now().Add(5 * time.Second))
			} else {
				_, _ = hostA.KeepWaitingTaskWithOptions(tk.ID, KeepWaitingOptions{
					Source: "coordinator",
					Reason: "Concurrent check confirms gh run watch still active",
				})
			}
		}(i)
	}
	close(startBarrier)
	wg.Wait()
	if pendingA := hostA.findPendingTaskStallCards("forge", tk.ID); len(pendingA) != 0 {
		t.Fatalf("expected 0 pending stall cards on hostA during concurrent grace checks, got %d", len(pendingA))
	}

	// Once grace expires on Host B (T+30m05s), Check #2 fires with preserved ConsecutiveCheckCount=2!
	clkB.Advance(1 * time.Minute) // now T+30m05s > T+30m00s
	hostB.CheckStalledTasksAt(clkB.Now())
	waitUntil(t, 5*time.Second, "hostB triggers consecutive check #2 once grace expires", func() bool {
		cur, gErr := hostB.GetTask(tk.ID)
		return gErr == nil && hostBWakes.Load() >= 1 && cur.StallMeta != nil && cur.StallMeta.ConsecutiveCheckCount == 2
	})

	close(ownerRelease)
	waitUntil(t, 5*time.Second, "owner task completes", func() bool {
		cur, gErr := hostA.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusCompleted
	})
}

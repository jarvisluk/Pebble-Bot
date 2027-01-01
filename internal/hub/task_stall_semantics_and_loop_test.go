package hub

import (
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

func TestIsLongRunningBlockingToolClassification(t *testing.T) {
	t.Parallel()
	positive := []string{
		"Bash",
		"Bash: go test -race ./...",
		"run_command",
		"Run run_command",
		"shell",
		"shell_command",
		"exec_command",
		"local_shell_call",
		"command_execution",
		"execute_command",
		"run_shell_command",
		"run_terminal_cmd",
		"mcp__pebble__node_exec",
		"desktop_task",
		"xcodebuild test",
		"gradle_assemble",
		"./gradlew assembleRelease",
		"make test",
		"go test ./...",
		"cargo build --release",
		"gh run watch 12345",
		"docker build .",
		"pytest tests/",
		"./scripts/ui-regress.sh",
		"run_build",
		"curl_download",
	}
	for _, raw := range positive {
		if !isLongRunningBlockingTool(raw) {
			t.Errorf("isLongRunningBlockingTool(%q) = false, want true", raw)
		}
	}
	negative := []string{
		"",
		"read_file",
		"Run read_file",
		"edit_file",
		"write_file",
		"update_steps",
		"list_dir",
		"grep_search",
		"task_status",
		"task_read",
		"task_cancel",
		"task_keep_waiting",
		"list_bots",
		"recall_memory",
		"hung_cli",
	}
	for _, raw := range negative {
		if isLongRunningBlockingTool(raw) {
			t.Errorf("isLongRunningBlockingTool(%q) = true, want false", raw)
		}
	}
}

func TestTaskWatchdogLongBlockingCommandThresholdsAndFastToolDistinction(t *testing.T) {
	t.Parallel()
	longToolStarted := make(chan struct{})
	fastToolStarted := make(chan struct{})
	releaseAll := make(chan struct{})
	coordWakeCh := make(chan string, 8)

	rh := &recoveryTestHarness{
		kind: "longcmdthreshfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				coordWakeCh <- opts.Prompt
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Needs check."}, nil
			}
			switch opts.Prompt {
			case "long-cmd":
				if opts.OnToolUse != nil {
					opts.OnToolUse("run_command")
				}
				if opts.OnToolState != nil {
					opts.OnToolState(1, "run_command")
				}
				close(longToolStarted)
			case "fast-tool":
				if opts.OnToolUse != nil {
					opts.OnToolUse("read_file")
				}
				if opts.OnToolState != nil {
					opts.OnToolState(1, "read_file")
				}
				close(fastToolStarted)
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "dep done"}, nil
			}
			select {
			case <-releaseAll:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	longTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Title:    "Full CI Test Suite",
		Prompt:   "long-cmd",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask longTask: %v", err)
	}
	fastTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Title:    "Stuck Read File",
		Prompt:   "fast-tool",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask fastTask: %v", err)
	}
	depTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:        "forge",
		Title:        "Queued Dependent Task",
		Prompt:       "wait-dep",
		DependsOn:    []string{longTask.ID},
		Delivery:     state.TaskDeliverySilent,
		AllowNonWake: true,
	})
	if err != nil {
		t.Fatalf("SpawnTask depTask: %v", err)
	}

	select {
	case <-longToolStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("longTask did not start")
	}
	select {
	case <-fastToolStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("fastTask did not start")
	}
	waitUntil(t, 3*time.Second, "depTask queued waiting on dependsOn", func() bool {
		cur, gErr := h.GetTask(depTask.ID)
		return gErr == nil && cur.Status == state.TaskStatusQueued && cur.CurrentAction == "waiting_deps"
	})

	// T+11m: under unified 15m check interval, NONE of fastTask, longTask, or depTask should stall yet!
	clk.Advance(11 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	for _, tk := range []*state.BotTask{fastTask, longTask, depTask} {
		cur, _ := h.GetTask(tk.ID)
		if cur.StalledAt != "" || cur.StallAlertCardID != "" {
			t.Fatalf("expected NO stall at 11m (<15m unified threshold) for %s, got stalledAt=%q card=%q", tk.Title, cur.StalledAt, cur.StallAlertCardID)
		}
	}

	// T+16m: both fastTask and longTask cross unified 15m check interval -> Stage 1 check, while depTask stays queued!
	clk.Advance(5 * time.Minute) // total 16m
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "fastTask stall card created at 16m", func() bool {
		cur, gErr := h.GetTask(fastTask.ID)
		return gErr == nil && cur.StallAlertCardID != ""
	})
	waitUntil(t, 5*time.Second, "longTask escalates to stall card at 16m without being killed", func() bool {
		cur, gErr := h.GetTask(longTask.ID)
		return gErr == nil && cur.Status == state.TaskStatusRunning && cur.StallAlertCardID != ""
	})
	longCardTask, _ := h.GetTask(longTask.ID)
	longCardID := longCardTask.StallAlertCardID
	if cardMsg, found, _ := st.GetMessageByUID(longCardID); !found || cardMsg.Card == nil || !strings.Contains(cardMsg.Card.Description, "15m") {
		t.Fatalf("expected long-tool stall card description to cite 15m threshold, got %+v", cardMsg.Card)
	}
	curDep, _ := h.GetTask(depTask.ID)
	if curDep.Status != state.TaskStatusQueued || curDep.StalledAt != "" || curDep.StallAlertCardID != "" {
		t.Fatalf("expected dependsOn task untouched at 16m, got status=%q stalledAt=%q card=%q", curDep.Status, curDep.StalledAt, curDep.StallAlertCardID)
	}

	// T+31m: fastTask crosses 30m hard stop -> auto_aborted; longTask stays running under 60m long-tool ceiling!
	clk.Advance(15 * time.Minute) // total 31m
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "fastTask auto-aborted at 31m", func() bool {
		cur, gErr := h.GetTask(fastTask.ID)
		return gErr == nil && cur.Status == state.TaskStatusCancelled
	})
	curLong, _ := h.GetTask(longTask.ID)
	if curLong.Status != state.TaskStatusRunning {
		t.Fatalf("expected longTask still running at 31m (<60m ceiling), got status=%q", curLong.Status)
	}

	// T+55m: longTask still below 60m long-tool hard-stop ceiling -> keeps running! depTask still queued!
	clk.Advance(24 * time.Minute) // total 55m
	h.CheckStalledTasksAt(clk.Now())
	curLong, _ = h.GetTask(longTask.ID)
	if curLong.Status != state.TaskStatusRunning {
		t.Fatalf("expected longTask still running at 55m (<60m ceiling), got status=%q", curLong.Status)
	}
	curDep, _ = h.GetTask(depTask.ID)
	if curDep.Status != state.TaskStatusQueued || curDep.StalledAt != "" {
		t.Fatalf("expected dependsOn task still queued and never stalled at 55m, got status=%q stalledAt=%q", curDep.Status, curDep.StalledAt)
	}

	// T+61m: genuine deadlocked long command hits 60m safety-net auto-abort -> card dismissed with reason=auto_aborted!
	clk.Advance(6 * time.Minute) // total 61m
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "longTask auto-aborted at 61m safety ceiling", func() bool {
		cur, gErr := h.GetTask(longTask.ID)
		return gErr == nil && cur.Status == state.TaskStatusCancelled && strings.Contains(cur.Error, "Auto-stopped after")
	})
	cardMsg, found, _ := st.GetMessageByUID(longCardID)
	if !found || cardMsg.Card == nil || cardMsg.Card.Status != state.ChatCardStatusDismissed || cardMsg.Card.ResolvedReason != state.CardResolveReasonAutoAborted || cardMsg.Card.ResolvedActionID != state.CardResolveReasonAutoAborted {
		t.Fatalf("expected long-tool card dismissed with auto_aborted, got found=%v card=%+v", found, cardMsg.Card)
	}
	if cardMsg.Card.TaskTitle != "Full CI Test Suite" {
		t.Fatalf("expected TaskTitle preserved on auto_aborted card, got %q", cardMsg.Card.TaskTitle)
	}
	close(releaseAll)
}

func TestTaskStallCardAttributionAndStructuredTerminalSemantics(t *testing.T) {
	t.Parallel()
	type workerCtrl struct {
		started chan struct{}
		action  chan string
	}
	var mu sync.Mutex
	ctrls := make(map[string]*workerCtrl)
	getCtrl := func(prompt string) *workerCtrl {
		mu.Lock()
		defer mu.Unlock()
		c, ok := ctrls[prompt]
		if !ok {
			c = &workerCtrl{started: make(chan struct{}), action: make(chan string, 4)}
			ctrls[prompt] = c
		}
		return c
	}

	rh := &recoveryTestHarness{
		kind: "stallsemanticsfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Waiting on worker."}, nil
			}
			c := getCtrl(opts.Prompt)
			select {
			case <-c.started:
			default:
				close(c.started)
			}
			for {
				select {
				case act := <-c.action:
					switch act {
					case "progress":
						if opts.OnToolUse != nil {
							opts.OnToolUse("git -C /home/acer/repo status")
						}
					case "complete":
						return &harness.TurnResult{BotID: opts.Bot.ID, Text: "all done"}, nil
					case "fail":
						return nil, errors.New("upstream compile failed with exit 2")
					}
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	spawnAndTriggerStallCard := func(title, prompt string) (state.BotTask, string) {
		t.Helper()
		c := getCtrl(prompt)
		tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
			BotID:    "forge",
			Title:    title,
			Prompt:   prompt,
			Delivery: state.TaskDeliverySilent,
		})
		if err != nil {
			t.Fatalf("SpawnTask(%s): %v", prompt, err)
		}
		select {
		case <-c.started:
		case <-time.After(5 * time.Second):
			t.Fatalf("worker %s did not start", prompt)
		}
		clk.Advance(16 * time.Minute)
		h.CheckStalledTasksAt(clk.Now())
		waitUntil(t, 5*time.Second, "stall card created for "+prompt, func() bool {
			cur, gErr := h.GetTask(tk.ID)
			return gErr == nil && cur.StallAlertCardID != ""
		})
		cur, _ := h.GetTask(tk.ID)
		return *cur, cur.StallAlertCardID
	}

	assertCard := func(cardID, wantStatus, wantReason, wantTitleSubstr, wantSummarySubstr string) {
		t.Helper()
		waitUntil(t, 5*time.Second, "card "+cardID+" reaches "+wantReason, func() bool {
			msg, found, _ := st.GetMessageByUID(cardID)
			return found && msg.Card != nil && msg.Card.Status == wantStatus && msg.Card.ResolvedReason == wantReason
		})
		msg, found, _ := st.GetMessageByUID(cardID)
		if !found || msg.Card == nil {
			t.Fatalf("card %s missing", cardID)
		}
		card := msg.Card
		if card.ResolvedActionID != wantReason {
			t.Fatalf("card %s ResolvedActionID=%q, want %q", cardID, card.ResolvedActionID, wantReason)
		}
		if !strings.Contains(card.TaskTitle, wantTitleSubstr) {
			t.Fatalf("card %s TaskTitle=%q missing %q", cardID, card.TaskTitle, wantTitleSubstr)
		}
		if wantSummarySubstr != "" && !strings.Contains(card.ResultSummary, wantSummarySubstr) {
			t.Fatalf("card %s ResultSummary=%q missing %q", cardID, card.ResultSummary, wantSummarySubstr)
		}
	}

	// 1. Progress resumed (untitled task verifies automatic prompt fallback for TaskTitle!).
	tkResumed, cardResumed := spawnAndTriggerStallCard("", "Audit database migration indexes")
	getCtrl("Audit database migration indexes").action <- "progress"
	assertCard(cardResumed, state.ChatCardStatusDismissed, state.CardResolveReasonResumed, "Audit database migration indexes", "git status")
	getCtrl("Audit database migration indexes").action <- "complete"
	waitUntil(t, 5*time.Second, "resumed task completes", func() bool {
		cur, _ := h.GetTask(tkResumed.ID)
		return cur != nil && cur.Status == state.TaskStatusCompleted
	})

	// 2. Natural completion while stall card is open.
	tkComp, cardComp := spawnAndTriggerStallCard("Generate Release Notes", "case-complete")
	getCtrl("case-complete").action <- "complete"
	assertCard(cardComp, state.ChatCardStatusDismissed, state.CardResolveReasonCompleted, "Generate Release Notes", "Task completed")
	waitUntil(t, 5*time.Second, "completed task done", func() bool {
		cur, _ := h.GetTask(tkComp.ID)
		return cur != nil && cur.Status == state.TaskStatusCompleted
	})

	// 3. Task execution failure while stall card is open.
	tkFail, cardFail := spawnAndTriggerStallCard("Build Release Archive", "case-fail")
	getCtrl("case-fail").action <- "fail"
	assertCard(cardFail, state.ChatCardStatusDismissed, state.CardResolveReasonFailed, "Build Release Archive", "upstream compile failed")
	waitUntil(t, 5*time.Second, "failed task done", func() bool {
		cur, _ := h.GetTask(tkFail.ID)
		return cur != nil && cur.Status == state.TaskStatusFailed
	})

	// 4. User clicks Keep waiting, then Stop.
	tkUser, cardKeep := spawnAndTriggerStallCard("Sync Remote Artifacts", "case-user-actions")
	if _, err := h.RespondChatCard(context.Background(), cardKeep, ChatCardRespondRequest{ActionID: "keep_waiting"}); err != nil {
		t.Fatalf("RespondChatCard(keep_waiting): %v", err)
	}
	assertCard(cardKeep, state.ChatCardStatusConfirmed, state.CardResolveReasonKeepWaiting, "Sync Remote Artifacts", "Kept waiting")

	// Trigger a second stall card on the same task and stop it via card button.
	clk.Advance(16 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "second stall card created", func() bool {
		cur, gErr := h.GetTask(tkUser.ID)
		return gErr == nil && cur.StallAlertCardID != "" && cur.StallAlertCardID != cardKeep
	})
	curUser, _ := h.GetTask(tkUser.ID)
	cardStop := curUser.StallAlertCardID
	if _, err := h.RespondChatCard(context.Background(), cardStop, ChatCardRespondRequest{ActionID: "stop"}); err != nil {
		t.Fatalf("RespondChatCard(stop): %v", err)
	}
	assertCard(cardStop, state.ChatCardStatusConfirmed, state.CardResolveReasonStop, "Sync Remote Artifacts", "Stopped")

	// 5. Direct RedispatchTask API call resolves stall card as redispatch (NOT overwritten as stop!).
	tkRedisp, cardRedisp := spawnAndTriggerStallCard("Compile Android APK", "case-direct-redispatch")
	newTk, err := h.RedispatchTask(context.Background(), tkRedisp.ID)
	if err != nil {
		t.Fatalf("RedispatchTask: %v", err)
	}
	assertCard(cardRedisp, state.ChatCardStatusConfirmed, state.CardResolveReasonRedispatch, "Compile Android APK", newTk.ID)
	_, _ = h.cancelTask(newTk.ID, true)
}

func TestTaskStallCardMainBotAwarenessEliminatesBlindSpot(t *testing.T) {
	t.Parallel()
	workerStarted := make(chan struct{})
	emitResume := make(chan struct{})
	releaseWorker := make(chan struct{})
	var promptMu sync.Mutex
	var mainBotPrompts []string

	rh := &recoveryTestHarness{
		kind: "stallawarefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				promptMu.Lock()
				mainBotPrompts = append(mainBotPrompts, opts.Prompt)
				promptMu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Checking status."}, nil
			}
			close(workerStarted)
			select {
			case <-emitResume:
				if opts.OnToolUse != nil {
					opts.OnToolUse("go test ./internal/hub")
				}
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			select {
			case <-releaseWorker:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Title:    "Refactor Sync Engine",
		Prompt:   "refactor sync",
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

	// Trigger stall card.
	clk.Advance(16 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "stall card created", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.StallAlertCardID != ""
	})

	// 1. GetTask exposes live pending StallAlert view.
	pendingTk, err := h.GetTask(tk.ID)
	if err != nil || pendingTk.StallAlert == nil {
		t.Fatalf("expected StallAlert hydrated on pending task, got task=%+v err=%v", pendingTk, err)
	}
	if pendingTk.StallAlert.Status != state.ChatCardStatusPending || pendingTk.StallAlert.TaskTitle != "Refactor Sync Engine" {
		t.Fatalf("unexpected pending StallAlert: %+v", pendingTk.StallAlert)
	}
	cardID := pendingTk.StallAlert.CardID

	// 2. Main Bot prompt receives active pending stall card live context when user asks!
	if _, err := h.Send(context.Background(), "forge", "Why did that stalled alert show up?", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send pending question: %v", err)
	}
	promptMu.Lock()
	lastPendingPrompt := mainBotPrompts[len(mainBotPrompts)-1]
	promptMu.Unlock()
	for _, want := range []string{"[Sub-task Stall Alert Cards — Live State]", cardID, "Refactor Sync Engine", "status=pending", "task_keep_waiting"} {
		if !strings.Contains(lastPendingPrompt, want) {
			t.Fatalf("main bot prompt missing active stall card context %q:\n%s", want, lastPendingPrompt)
		}
	}

	// 3. Task resumes progress -> stall card auto-dismisses with reason=resumed.
	close(emitResume)
	waitUntil(t, 5*time.Second, "stall card dismissed as resumed", func() bool {
		msg, found, _ := st.GetMessageByUID(cardID)
		return found && msg.Card != nil && msg.Card.Status == state.ChatCardStatusDismissed && msg.Card.ResolvedReason == state.CardResolveReasonResumed
	})

	// GetTask STILL exposes the resolved StallAlert (status=dismissed, reason=resumed)!
	resumedTk, err := h.GetTask(tk.ID)
	if err != nil || resumedTk.StallAlert == nil {
		t.Fatalf("expected resolved StallAlert hydrated on GetTask, got task=%+v err=%v", resumedTk, err)
	}
	if resumedTk.StallAlert.Status != state.ChatCardStatusDismissed || resumedTk.StallAlert.Reason != state.CardResolveReasonResumed {
		t.Fatalf("unexpected resolved StallAlert: %+v", resumedTk.StallAlert)
	}

	// 4. Main Bot prompt receives recently resolved stall card status & reason!
	if _, err := h.Send(context.Background(), "forge", "Is that card still stuck or did it clear?", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Send resolved question: %v", err)
	}
	promptMu.Lock()
	lastResolvedPrompt := mainBotPrompts[len(mainBotPrompts)-1]
	promptMu.Unlock()
	for _, want := range []string{"Recently resolved stall cards", cardID, "Refactor Sync Engine", "status=dismissed", "reason=resumed"} {
		if !strings.Contains(lastResolvedPrompt, want) {
			t.Fatalf("main bot prompt missing resolved stall card context %q:\n%s", want, lastResolvedPrompt)
		}
	}

	// 5. Seed/handoff line formatting renders live card status & reason instead of stale pending text.
	cardMsg, found, _ := st.GetMessageByUID(cardID)
	if !found {
		t.Fatalf("card %s not found", cardID)
	}
	seedLine := formatSeedMessageLine(cardMsg)
	for _, want := range []string{"code=task_stalled", "Refactor Sync Engine", "status=dismissed", "reason=resumed"} {
		if !strings.Contains(seedLine, want) {
			t.Fatalf("formatSeedMessageLine missing %q: %s", want, seedLine)
		}
	}

	close(releaseWorker)
	waitUntil(t, 5*time.Second, "worker finishes cleanly", func() bool {
		cur, _ := h.GetTask(tk.ID)
		return cur != nil && cur.Status == state.TaskStatusCompleted
	})
}

func TestCoordinatorSelfCheckKeepWaitingSuppressesUserCardAndExtendsMonitoring(t *testing.T) {
	t.Parallel()
	workerStarted := make(chan struct{})
	releaseWorker := make(chan struct{})
	var coordChecks atomic.Int32
	var selfCheckPromptsMu sync.Mutex
	var selfCheckPrompts []string
	var h *Hub

	rh := &recoveryTestHarness{
		kind: "coordkeepwaitfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				if strings.Contains(opts.Prompt, "[Task Stall Self-Check:") {
					n := coordChecks.Add(1)
					selfCheckPromptsMu.Lock()
					selfCheckPrompts = append(selfCheckPrompts, opts.Prompt)
					selfCheckPromptsMu.Unlock()
					if n == 1 {
						// Coordinator inspects the task, confirms healthy, and calls KeepWaitingTaskWithOptions (25m extend).
						tasks, _ := h.ListTasks("forge", state.TaskListFilter{Status: state.TaskStatusRunning, Limit: 5})
						for _, item := range tasks {
							if _, err := h.KeepWaitingTaskWithOptions(item.ID, KeepWaitingOptions{
								ExtendMinutes: 25,
								Reason:        "Confirmed build progress in workspace logs",
								Source:        "coordinator",
							}); err != nil {
								return nil, err
							}
						}
						return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
					}
					// Second self-check after extended window still silent -> let escalation pop user card.
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "Still silent after extended 25m window; needs user decision."}, nil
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
		Title:    "Long Migration Job",
		Prompt:   "run migration",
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

	// T+15m: Stage 1 wakes Coordinator -> Coordinator calls KeepWaitingTaskWithOptions(+25m).
	clk.Advance(15 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "coordinator first self-check completed and cleared stalled flag", func() bool {
		if coordChecks.Load() < 1 {
			return false
		}
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.StalledAt == "" && cur.StallAlertCardID == ""
	})

	// Verify prompt explicitly advertised task_keep_waiting and CLI.
	selfCheckPromptsMu.Lock()
	p0 := selfCheckPrompts[0]
	selfCheckPromptsMu.Unlock()
	for _, want := range []string{"task_keep_waiting", "pebble task keep-waiting --id " + tk.ID, "extendMinutes"} {
		if !strings.Contains(p0, want) {
			t.Fatalf("self-check prompt missing %q:\n%s", want, p0)
		}
	}

	// Verify ZERO user stall cards were created!
	msgs, _ := st.ListMessages("forge", 50)
	for _, m := range msgs {
		if m.Role == "card" && m.Card != nil && m.Card.Code == CardCodeTaskStalled {
			t.Fatalf("expected NO user stall card after Coordinator called keep_waiting, got %+v", m.Card)
		}
	}

	// T+25m (+15m after keep_waiting): still within 25m extended snooze -> no re-alert, no card!
	clk.Advance(15 * time.Minute) // total 25m
	h.CheckStalledTasksAt(clk.Now())
	cur, _ := h.GetTask(tk.ID)
	if cur.Status != state.TaskStatusRunning || cur.StalledAt != "" || cur.StallAlertCardID != "" {
		t.Fatalf("expected task snoozed at +15m of 25m extension, got status=%q stalledAt=%q card=%q", cur.Status, cur.StalledAt, cur.StallAlertCardID)
	}
	if coordChecks.Load() != 1 {
		t.Fatalf("expected no second coordinator check during snooze window, got %d", coordChecks.Load())
	}

	// T+36m (+26m after keep_waiting): extended snooze expired with STILL no progress -> re-checks & escalates to user card!
	clk.Advance(11 * time.Minute) // total 36m (26m since keep_waiting at T+10m)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "second self-check escalates to user card after extended window expires", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && coordChecks.Load() >= 2 && cur.StallAlertCardID != ""
	})

	// T+56m (+41m after keep_waiting; hard stop was extended to 25m+15m=40m from T+15m = T+55m):
	// Stage 3 safety net auto-aborts genuine deadlock!
	clk.Advance(15 * time.Minute) // total 56m
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 5*time.Second, "task auto-aborted after extended hard-stop ceiling", func() bool {
		cur, gErr := h.GetTask(tk.ID)
		return gErr == nil && cur.Status == state.TaskStatusCancelled && strings.Contains(cur.Error, "Auto-stopped after")
	})
	close(releaseWorker)
}

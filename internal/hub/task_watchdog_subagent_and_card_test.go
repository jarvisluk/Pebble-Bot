package hub

import (
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsInternalSubagentToolAcrossHarnesses(t *testing.T) {
	t.Parallel()
	positive := []string{
		"Run invoke_subagent",
		"invoke_subagent",
		"Run run_workflow",
		"run_workflow",
		"Run swarm",
		"Agent",
		"Agent (Explore codebase)",
		"Task",
		"Task: audit modules",
		"TaskOutput",
		"spawn_agent",
		"wait_agent",
		"collab_agent_tool_call",
		"collabAgentToolCall",
		"subagent",
		"mcp__custom__run_subagent",
	}
	for _, raw := range positive {
		if !isInternalSubagentTool(raw) {
			t.Errorf("isInternalSubagentTool(%q) = false, want true", raw)
		}
	}
	negative := []string{
		"xcodebuild test",
		"gradle_assemble",
		"run_build",
		"curl_download",
		"git -C /home/acer/repo status",
		"Run update_steps",
		"task_status",
		"task_read",
		"task_cancel",
		"mcp__pebble__task_spawn",
		"read_file",
	}
	for _, raw := range negative {
		if isInternalSubagentTool(raw) {
			t.Errorf("isInternalSubagentTool(%q) = true, want false", raw)
		}
	}
}

func TestSanitizeUserFacingActionAndCardFormatting(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw  string
		want string
	}{
		{"#127778 tool:Run invoke_subagent", "Sub-agent"},
		{"Run invoke_subagent", "Sub-agent"},
		{"#127995 tool:Run update_steps", "Update steps"},
		{"#127996 tool:git -C /home/acer/srv/pebble/state/worktrees/tsk_123 status --porcelain", "git status"},
		{"/usr/bin/python3 /home/acer/srv/pebble/scripts/check.py --verbose", "python3"},
		{"xcodebuild test", "xcodebuild test"},
		{"run_build", "run_build"},
	}
	for _, tc := range cases {
		if got := sanitizeUserFacingAction(tc.raw); got != tc.want {
			t.Errorf("sanitizeUserFacingAction(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	diag := sanitizeCoordinatorDiagnosisForCard("Waiting on mirror. Recent events: #127778 tool:Run invoke_subagent -> #127996 tool:git -C /home/acer/repo status")
	if strings.Contains(diag, "#127778") || strings.Contains(diag, "tool:") || strings.Contains(diag, "/home/acer/") {
		t.Fatalf("sanitizeCoordinatorDiagnosisForCard leaked raw log: %q", diag)
	}
	if !strings.Contains(diag, "Waiting on mirror") {
		t.Fatalf("sanitizeCoordinatorDiagnosisForCard dropped prose: %q", diag)
	}

	rec := buildTaskRecoverySummary(
		state.BotTask{
			Tools: []string{"Run invoke_subagent", "git -C /home/acer/srv/pebble/repo diff --stat"},
		},
		[]string{"Run update_steps"},
		"compiled 12/14 packages",
	)
	if strings.Contains(rec, "/home/acer/") || strings.Contains(rec, "Run invoke_subagent") {
		t.Fatalf("buildTaskRecoverySummary leaked internal path/prefix: %q", rec)
	}
	if !strings.Contains(rec, "Sub-agent") || !strings.Contains(rec, "git diff") || !strings.Contains(rec, "Update steps") {
		t.Fatalf("buildTaskRecoverySummary missing sanitized actions: %q", rec)
	}
}

func TestTaskWatchdogInternalSubagentAvoidsFalseStallAt11mAndCatchesRealDeadlock(t *testing.T) {
	t.Parallel()
	workerReady := make(chan struct{})
	release := make(chan struct{})
	coordWakeCh := make(chan string, 4)

	rh := &recoveryTestHarness{
		kind: "subagentstallfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				coordWakeCh <- opts.Prompt
				// Return NO_REPLY so escalation uses the fallback user-facing summary formatter.
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			// Simulate Antigravity async invoke_subagent followed by update_steps + git -C /home/acer/...
			if opts.OnToolUse != nil {
				opts.OnToolUse("Run invoke_subagent")
			}
			if opts.OnToolState != nil {
				opts.OnToolState(1, "Run invoke_subagent")
				opts.OnToolState(0, "")
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("Run update_steps")
				opts.OnToolUse("git -C /home/acer/srv/pebble/state/worktrees/tsk_999 status --porcelain")
			}
			close(workerReady)
			select {
			case <-release:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	h, st, clk := newWatchdogTestHub(t, rh)

	longTitle := "Investigate and fix end-to-end streaming performance regression across Web, Apple macOS/iOS, and Android clients with full telemetry audit and benchmark comparison"
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    longTitle,
		Prompt:   "delegate work to subagent",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	select {
	case <-workerReady:
	case <-time.After(15 * time.Second):
		t.Fatal("worker did not reach waiting state")
	}

	// At 11m and 25m: MUST NOT falsely report stalled while waiting on internal subagent!
	clk.Advance(11 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	cur, _ := h.GetTask(tk.ID)
	if cur.StalledAt != "" || cur.StallAlertCardID != "" {
		t.Fatalf("expected NO false stall alert at 11m during subagent wait, got stalledAt=%q card=%q", cur.StalledAt, cur.StallAlertCardID)
	}

	clk.Advance(14 * time.Minute) // total 25m
	h.CheckStalledTasksAt(clk.Now())
	cur, _ = h.GetTask(tk.ID)
	if cur.StalledAt != "" || cur.StallAlertCardID != "" {
		t.Fatalf("expected NO false stall alert at 25m during subagent wait, got stalledAt=%q card=%q", cur.StalledAt, cur.StallAlertCardID)
	}

	// At 31m: genuine subagent deadlock MUST trigger Stage 1 with Phase: waiting_subagent -> user card!
	clk.Advance(6 * time.Minute) // total 31m
	h.CheckStalledTasksAt(clk.Now())
	select {
	case wakePrompt := <-coordWakeCh:
		if !strings.Contains(wakePrompt, "Phase: waiting_subagent") {
			t.Fatalf("expected coordinator wake prompt to report Phase: waiting_subagent, got:\n%s", wakePrompt)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for Stage 1 coordinator wake at 31m")
	}

	waitUntil(t, 15*time.Second, "stall card created with sanitized user-facing fields", func() bool {
		got, gErr := h.GetTask(tk.ID)
		return gErr == nil && got.StallAlertCardID != ""
	})
	stalledTk, _ := h.GetTask(tk.ID)
	cardMsg, found, _ := st.GetMessageByUID(stalledTk.StallAlertCardID)
	if !found || cardMsg.Card == nil {
		t.Fatalf("expected stall card in store")
	}
	fieldMap := make(map[string]string)
	for _, f := range cardMsg.Card.Fields {
		fieldMap[f.Label] = f.Value
	}
	if len([]rune(fieldMap["Task"])) > 96 {
		t.Fatalf("expected Task field truncated to <=96 runes, got len=%d (%q)", len([]rune(fieldMap["Task"])), fieldMap["Task"])
	}
	if gotAct := fieldMap["Last action"]; strings.Contains(gotAct, "/home/acer/") || strings.Contains(gotAct, "tool:") {
		t.Fatalf("Last action field leaked internal path/prefix: %q", gotAct)
	}
	summary := fieldMap["Summary"]
	if summary == "" {
		t.Fatalf("expected non-empty Summary field, got fields=%+v", cardMsg.Card.Fields)
	}
	for _, forbidden := range []string{"#", "tool:", "->", "/home/acer/", "Phase:", "Recent events:"} {
		if strings.Contains(summary, forbidden) {
			t.Fatalf("Summary field leaked raw internal token %q: %q", forbidden, summary)
		}
	}
	if !strings.Contains(summary, "Waiting for sub-agent") {
		t.Fatalf("expected human-readable waiting summary, got %q", summary)
	}

	// At 55m: still below 60m subagent hard-stop ceiling -> keeps running.
	clk.Advance(24 * time.Minute) // total 55m
	h.CheckStalledTasksAt(clk.Now())
	cur, _ = h.GetTask(tk.ID)
	if cur.Status != state.TaskStatusRunning {
		t.Fatalf("expected task still running at 55m (<60m subagent ceiling), got status=%q", cur.Status)
	}

	// At 61m: Stage 3 stop-loss auto-stops genuine deadlocked subagent task.
	clk.Advance(6 * time.Minute) // total 61m
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 15*time.Second, "deadlocked subagent task auto-stopped at 61m", func() bool {
		got, gErr := h.GetTask(tk.ID)
		return gErr == nil && got.Status == state.TaskStatusCancelled && strings.Contains(got.Error, "Auto-stopped after")
	})
	close(release)
}

func TestTaskWatchdogActiveChildTaskProgressPreventsParentFalseStall(t *testing.T) {
	t.Parallel()
	parentStarted := make(chan struct{})
	childStarted := make(chan struct{})
	releaseParent := make(chan struct{})
	releaseChild := make(chan struct{})
	var coordWakes atomic.Int32

	rh := &recoveryTestHarness{
		kind: "childprogressfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				coordWakes.Add(1)
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NO_REPLY"}, nil
			}
			if opts.Prompt == "parent-work" {
				close(parentStarted)
				select {
				case <-releaseParent:
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "parent done"}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			close(childStarted)
			select {
			case <-releaseChild:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "child done"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	h, _, clk := newWatchdogTestHub(t, rh)

	parent, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Parent Orchestrator Task",
		Prompt:   "parent-work",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask parent: %v", err)
	}
	select {
	case <-parentStarted:
	case <-time.After(15 * time.Second):
		t.Fatal("parent did not start")
	}

	child, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:        "forge",
		Kind:         state.TaskKindWorker,
		Title:        "Active Child Worker",
		Prompt:       "child-work",
		ParentTaskID: parent.ID,
		Delivery:     state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask child: %v", err)
	}
	select {
	case <-childStarted:
	case <-time.After(15 * time.Second):
		t.Fatal("child did not start")
	}

	// Advance 35m total in 7m increments while ONLY the child task makes progress.
	// Parent has 0 own events for 35m (> 10m stall AND > 30m hard stop), yet MUST NOT stall or auto-stop!
	for i := 0; i < 5; i++ {
		clk.Advance(7 * time.Minute)
		h.recordTaskProgress(child.ID, "running step")
		h.CheckStalledTasksAt(clk.Now())
		pCur, _ := h.GetTask(parent.ID)
		if pCur.Status != state.TaskStatusRunning || pCur.StalledAt != "" || pCur.StallAlertCardID != "" {
			t.Fatalf("step %d: expected parent healthy while child makes progress, got status=%q stalledAt=%q card=%q", i, pCur.Status, pCur.StalledAt, pCur.StallAlertCardID)
		}
	}
	if coordWakes.Load() != 0 {
		t.Fatalf("expected 0 coordinator wakes while child is progressing, got %d", coordWakes.Load())
	}

	// When child enters waiting_approval for 45m, parent MUST ALSO pause stall & hard-stop timers.
	h.setTaskWaitingState(child.ID, "forge", state.TaskStatusWaitingApproval, state.TaskEventApproval, map[string]any{"state": "requested"})
	clk.Advance(45 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	pCur, _ := h.GetTask(parent.ID)
	if pCur.Status != state.TaskStatusRunning || pCur.StalledAt != "" {
		t.Fatalf("expected parent timers paused while child waits on user approval, got status=%q stalledAt=%q", pCur.Status, pCur.StalledAt)
	}
	h.restoreTaskRunningState(child.ID, "forge", state.TaskStatusWaitingApproval)

	// Once child ALSO stops progressing for 11m, genuine stall IS detected!
	clk.Advance(11 * time.Minute)
	h.CheckStalledTasksAt(clk.Now())
	waitUntil(t, 15*time.Second, "stalled parent and child both flagged after child goes silent", func() bool {
		cCur, _ := h.GetTask(child.ID)
		pCur2, _ := h.GetTask(parent.ID)
		return cCur.StalledAt != "" && pCur2.StalledAt != ""
	})

	close(releaseChild)
	close(releaseParent)
	waitUntil(t, 15*time.Second, "tasks finish cleanly", func() bool {
		cCur, _ := h.GetTask(child.ID)
		pCur2, _ := h.GetTask(parent.ID)
		return cCur.Status == state.TaskStatusCompleted && pCur2.Status == state.TaskStatusCompleted
	})
}

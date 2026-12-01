package state

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsTaskTerminalStatus(t *testing.T) {
	t.Parallel()
	terminal := []string{TaskStatusCompleted, TaskStatusFailed, TaskStatusCancelled}
	for _, st := range terminal {
		if !IsTaskTerminalStatus(st) {
			t.Fatalf("expected %q to be terminal", st)
		}
	}
	nonTerminal := []string{"", TaskStatusQueued, TaskStatusRunning, TaskStatusWaitingApproval, TaskStatusWaitingQuestion, TaskStatusWaitingTakeover}
	for _, st := range nonTerminal {
		if IsTaskTerminalStatus(st) {
			t.Fatalf("expected %q to be non-terminal", st)
		}
	}
}

func TestBotTaskCRUDListingAndEvents(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Nil store guards.
	var nilStore *Store
	if _, err := nilStore.CreateBotTask(BotTask{BotID: "dev"}); err == nil {
		t.Fatal("expected error creating task on nil store")
	}
	if _, _, err := nilStore.GetBotTask("x"); err == nil {
		t.Fatal("expected error getting task on nil store")
	}
	if err := nilStore.UpdateBotTask(BotTask{ID: "x"}); err == nil {
		t.Fatal("expected error updating task on nil store")
	}
	if list, err := nilStore.ListBotTasks("dev", TaskListFilter{}); err != nil || len(list) != 0 {
		t.Fatalf("expected empty list on nil store, got %+v err=%v", list, err)
	}
	if _, err := nilStore.AppendBotTaskEvent("x", "dev", TaskEventStatus, nil); err == nil {
		t.Fatal("expected error appending event on nil store")
	}
	if evs, err := nilStore.ListBotTaskEvents("x", 0, 10); err != nil || len(evs) != 0 {
		t.Fatalf("expected empty events on nil store, got %+v err=%v", evs, err)
	}

	// CreateBotTask populates defaults and appends random entropy to generated IDs.
	t1, err := st.CreateBotTask(BotTask{
		BotID:     "dev",
		Title:     "Run tests",
		Prompt:    "go test ./...",
		DependsOn: []string{"tsk_parent"},
		Tools:     []string{"bash", "read_file"},
		CostUSD:   0.123456789,
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	if !strings.HasPrefix(t1.ID, "tsk_") || len(strings.Split(t1.ID, "_")) < 4 {
		t.Fatalf("expected random entropy suffix on generated task ID, got %q", t1.ID)
	}
	if t1.Kind != TaskKindWorker || t1.Status != TaskStatusQueued || t1.DeviceID != "local" || t1.Delivery != TaskDeliveryReceipt {
		t.Fatalf("unexpected defaults: %+v", t1)
	}
	if len(t1.CreatedAt) != len(FixedWidthUTCFormat) {
		t.Fatalf("expected fixed-width UTC CreatedAt, got %q", t1.CreatedAt)
	}

	// GetBotTask round-trip.
	got, found, err := st.GetBotTask(" " + t1.ID + " ")
	if err != nil || !found {
		t.Fatalf("GetBotTask: found=%v err=%v", found, err)
	}
	if got.ID != t1.ID || len(got.DependsOn) != 1 || got.DependsOn[0] != "tsk_parent" || len(got.Tools) != 2 {
		t.Fatalf("unexpected fetched task: %+v", got)
	}
	if got.CostUSD != 0.123457 {
		t.Fatalf("expected rounded cost 0.123457, got %v", got.CostUSD)
	}

	if _, foundMissing, err := st.GetBotTask("tsk_does_not_exist"); err != nil || foundMissing {
		t.Fatalf("expected not found for missing task, got found=%v err=%v", foundMissing, err)
	}

	// UpdateBotTask updates mutable fields and returns ErrTaskNotFound for unknown ID.
	got.Status = TaskStatusRunning
	got.Harness = "codex"
	got.Model = "o3"
	got.PermissionMode = "plan"
	got.Workdir = "/repo"
	got.WorkspaceID = "ws-1"
	got.Isolation = TaskIsolationWorktree
	got.WorktreeBranch = "task/1"
	got.WorktreePath = "/repo/.wt/1"
	got.CheckpointRef = "abc123"
	got.RuntimeSessionID = "rt-1"
	got.Output = "partial output"
	got.Tools = []string{"bash"}
	got.DurationMs = 1500
	got.InputTokens = 300
	got.OutputTokens = 120
	got.StartedAt = "2026-11-25T10:00:00.000000000Z"
	if err := st.UpdateBotTask(got); err != nil {
		t.Fatalf("UpdateBotTask: %v", err)
	}
	reloaded, found, err := st.GetBotTask(t1.ID)
	if err != nil || !found {
		t.Fatalf("reload failed: found=%v err=%v", found, err)
	}
	if reloaded.Status != TaskStatusRunning || reloaded.CheckpointRef != "abc123" || reloaded.WorktreeBranch != "task/1" || reloaded.Output != "partial output" {
		t.Fatalf("unexpected updated task: %+v", reloaded)
	}
	if err := st.UpdateBotTask(BotTask{ID: "tsk_nonexistent"}); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}

	// Create second task on another bot + kind for filtering.
	t2, err := st.CreateBotTask(BotTask{
		BotID:     "ops",
		Kind:      TaskKindDesktop,
		Title:     "Inspect desktop",
		Prompt:    "take screenshot",
		Status:    TaskStatusCompleted,
		Delivery:  TaskDeliveryReceipt,
		Output:    "Desktop looks healthy.",
		CreatedAt: "2026-11-25T10:05:00Z",
	})
	if err != nil {
		t.Fatalf("CreateBotTask t2: %v", err)
	}

	allTasks, err := st.ListBotTasks("", TaskListFilter{Limit: 500})
	if err != nil || len(allTasks) != 2 {
		t.Fatalf("ListBotTasks all: len=%d err=%v", len(allTasks), err)
	}
	opsTasks, err := st.ListBotTasks("ops", TaskListFilter{Kind: TaskKindDesktop, Status: TaskStatusCompleted})
	if err != nil || len(opsTasks) != 1 || opsTasks[0].ID != t2.ID {
		t.Fatalf("ListBotTasks filtered: %+v err=%v", opsTasks, err)
	}

	// AppendBotTaskEvent + ListBotTaskEvents with pagination.
	ev1, err := st.AppendBotTaskEvent(t1.ID, "dev", TaskEventStatus, map[string]any{"status": TaskStatusRunning})
	if err != nil || ev1.Seq <= 0 {
		t.Fatalf("AppendBotTaskEvent 1: ev=%+v err=%v", ev1, err)
	}
	ev2, err := st.AppendBotTaskEvent(t1.ID, "dev", TaskEventChunk, map[string]any{"delta": "hello"})
	if err != nil || ev2.Seq <= ev1.Seq {
		t.Fatalf("AppendBotTaskEvent 2: ev=%+v err=%v", ev2, err)
	}
	ev3, err := st.AppendBotTaskEvent(t1.ID, "dev", TaskEventToolUse, nil)
	if err != nil || ev3.Seq <= ev2.Seq {
		t.Fatalf("AppendBotTaskEvent 3: ev=%+v err=%v", ev3, err)
	}

	allEvs, err := st.ListBotTaskEvents(t1.ID, 0, 2000)
	if err != nil || len(allEvs) != 3 {
		t.Fatalf("ListBotTaskEvents all: len=%d err=%v", len(allEvs), err)
	}
	if m, ok := allEvs[1].Payload.(map[string]any); !ok || m["delta"] != "hello" {
		t.Fatalf("expected decoded map payload, got %#v", allEvs[1].Payload)
	}
	if allEvs[2].Payload != nil {
		t.Fatalf("expected nil payload for empty {}, got %#v", allEvs[2].Payload)
	}
	afterEvs, err := st.ListBotTaskEvents(t1.ID, ev1.Seq, 1)
	if err != nil || len(afterEvs) != 1 || afterEvs[0].Seq != ev2.Seq {
		t.Fatalf("ListBotTaskEvents afterSeq: %+v err=%v", afterEvs, err)
	}
}

func TestSettleInterruptedTasksAndPendingTaskReceipts(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Seed tasks in non-terminal and terminal states.
	queued, err := st.CreateBotTask(BotTask{BotID: "dev", Status: TaskStatusQueued, Prompt: "q"})
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := st.CreateBotTask(BotTask{BotID: "dev", Status: TaskStatusWaitingApproval, Prompt: "w"})
	if err != nil {
		t.Fatal(err)
	}
	completed, err := st.CreateBotTask(BotTask{
		BotID:    "dev",
		Status:   TaskStatusCompleted,
		Delivery: TaskDeliveryReceipt,
		Output:   "Task finished cleanly.",
		Prompt:   "c",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Also seed a completed routine task whose ID already exists in routine_runs (must be excluded from ListPendingTaskReceipts).
	routineTask, err := st.CreateBotTask(BotTask{
		ID:       "run_dup_receipt",
		BotID:    "dev",
		Kind:     TaskKindRoutine,
		Status:   TaskStatusCompleted,
		Delivery: TaskDeliveryReceipt,
		Output:   "Routine report",
		Prompt:   "r",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordRoutineRun(RoutineRun{
		ID:        routineTask.ID,
		BotID:     "dev",
		RoutineID: "daily",
		Delivery:  "receipt",
		Status:    "ok",
		Output:    "Routine report",
	}); err != nil {
		t.Fatal(err)
	}

	settled, err := st.SettleInterruptedTasks("")
	if err != nil || settled != 2 {
		t.Fatalf("SettleInterruptedTasks: settled=%d err=%v, want 2", settled, err)
	}

	// Second call is a no-op.
	if settled2, err := st.SettleInterruptedTasks("again"); err != nil || settled2 != 0 {
		t.Fatalf("expected 0 settled on second call, got %d err=%v", settled2, err)
	}

	for _, id := range []string{queued.ID, waiting.ID} {
		got, ok, err := st.GetBotTask(id)
		if err != nil || !ok {
			t.Fatalf("GetBotTask %s: ok=%v err=%v", id, ok, err)
		}
		if got.Status != TaskStatusFailed || got.Error != "interrupted by hub restart" || got.FinishedAt == "" {
			t.Fatalf("unexpected settled task %s: %+v", id, got)
		}
		evs, err := st.ListBotTaskEvents(id, 0, 10)
		if err != nil || len(evs) != 1 || evs[0].EventType != TaskEventStatus {
			t.Fatalf("expected 1 status event for settled task %s, got %+v err=%v", id, evs, err)
		}
	}

	// Completed task was untouched.
	compAfter, _, _ := st.GetBotTask(completed.ID)
	if compAfter.Status != TaskStatusCompleted {
		t.Fatalf("expected completed task untouched, got %+v", compAfter)
	}

	// ListPendingTaskReceipts returns only completed.ID (excludes routine_runs duplicate).
	receipts, err := st.ListPendingTaskReceipts("dev", 10)
	if err != nil || len(receipts) != 1 || receipts[0].ID != completed.ID {
		t.Fatalf("ListPendingTaskReceipts: got %+v err=%v", receipts, err)
	}

	// MarkReceiptsInjected atomically marks both routine_runs and bot_tasks.
	if err := st.MarkReceiptsInjected([]string{completed.ID, routineTask.ID}); err != nil {
		t.Fatalf("MarkReceiptsInjected: %v", err)
	}
	if leftTasks, _ := st.ListPendingTaskReceipts("dev", 10); len(leftTasks) != 0 {
		t.Fatalf("expected 0 pending task receipts after inject, got %+v", leftTasks)
	}
	if leftRoutines, _ := st.ListPendingReceipts("dev", 10); len(leftRoutines) != 0 {
		t.Fatalf("expected 0 pending routine receipts after inject, got %+v", leftRoutines)
	}

	// DismissPendingReceipts atomically dismisses both tables.
	tDismiss, err := st.CreateBotTask(BotTask{
		BotID:    "dev",
		Status:   TaskStatusCompleted,
		Delivery: TaskDeliveryReceipt,
		Output:   "Pending dismiss",
		Prompt:   "d",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordRoutineRun(RoutineRun{
		BotID:     "dev",
		RoutineID: "daily2",
		Delivery:  "receipt",
		Status:    "ok",
		Output:    "Routine pending dismiss",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.DismissPendingReceipts("dev"); err != nil {
		t.Fatalf("DismissPendingReceipts: %v", err)
	}
	gotDismissed, _, _ := st.GetBotTask(tDismiss.ID)
	if gotDismissed.InjectedAt != "dismissed" {
		t.Fatalf("expected task injected_at=dismissed, got %q", gotDismissed.InjectedAt)
	}
	if leftRoutines, _ := st.ListPendingReceipts("dev", 10); len(leftRoutines) != 0 {
		t.Fatalf("expected 0 pending routine receipts after dismiss, got %+v", leftRoutines)
	}
}

func TestBotTaskTargetedWorktreeUpdatesAndListing(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Nil store guards.
	var nilStore *Store
	if err := nilStore.UpdateBotTaskWorktree("x", "", "", "", ""); err == nil {
		t.Fatal("expected error on nil store UpdateBotTaskWorktree")
	}
	if err := nilStore.UpdateBotTaskCheckpoint("x", ""); err == nil {
		t.Fatal("expected error on nil store UpdateBotTaskCheckpoint")
	}
	if err := nilStore.UpdateBotTaskLastReadSeq("x", 1); err == nil {
		t.Fatal("expected error on nil store UpdateBotTaskLastReadSeq")
	}
	if list, err := nilStore.ListBotTasksWithWorktree(""); err != nil || len(list) != 0 {
		t.Fatalf("expected empty list on nil store, got %+v err=%v", list, err)
	}

	t1, err := st.CreateBotTask(BotTask{
		BotID:       "dev",
		Prompt:      "work",
		Status:      TaskStatusRunning,
		Output:      "keep output",
		LastReadSeq: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := st.CreateBotTask(BotTask{
		BotID:  "ops",
		Prompt: "plain task without worktree",
		Status: TaskStatusCompleted,
	})
	if err != nil {
		t.Fatal(err)
	}
	t3, err := st.CreateBotTask(BotTask{
		BotID:         "ops",
		Prompt:        "checkpoint only",
		Status:        TaskStatusCompleted,
		CheckpointRef: "refs/pebble/checkpoints/t3",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = t2

	// UpdateBotTaskWorktree updates only worktree columns, preserving Status, Output, LastReadSeq.
	if err := st.UpdateBotTaskWorktree(t1.ID, "/state/worktrees/t1", "pebble/task-t1", "refs/pebble/base/t1", "refs/pebble/checkpoints/t1"); err != nil {
		t.Fatalf("UpdateBotTaskWorktree: %v", err)
	}
	got, _, _ := st.GetBotTask(t1.ID)
	if got.Status != TaskStatusRunning || got.Output != "keep output" || got.LastReadSeq != 5 ||
		got.WorktreePath != "/state/worktrees/t1" || got.WorktreeBranch != "pebble/task-t1" ||
		got.BaseRef != "refs/pebble/base/t1" || got.CheckpointRef != "refs/pebble/checkpoints/t1" {
		t.Fatalf("unexpected task after UpdateBotTaskWorktree: %+v", got)
	}

	// UpdateBotTaskCheckpoint clears checkpoint without clobbering worktree or status.
	if err := st.UpdateBotTaskCheckpoint(t1.ID, ""); err != nil {
		t.Fatalf("UpdateBotTaskCheckpoint: %v", err)
	}
	got, _, _ = st.GetBotTask(t1.ID)
	if got.CheckpointRef != "" || got.WorktreePath != "/state/worktrees/t1" || got.BaseRef != "refs/pebble/base/t1" || got.Status != TaskStatusRunning {
		t.Fatalf("unexpected task after UpdateBotTaskCheckpoint: %+v", got)
	}

	// UpdateBotTaskLastReadSeq advances monotonically and ignores regressions.
	if err := st.UpdateBotTaskLastReadSeq(t1.ID, 12); err != nil {
		t.Fatalf("UpdateBotTaskLastReadSeq(12): %v", err)
	}
	if err := st.UpdateBotTaskLastReadSeq(t1.ID, 8); err != nil {
		t.Fatalf("UpdateBotTaskLastReadSeq(8): %v", err)
	}
	got, _, _ = st.GetBotTask(t1.ID)
	if got.LastReadSeq != 12 {
		t.Fatalf("expected LastReadSeq=12 (monotonic), got %d", got.LastReadSeq)
	}

	// Unknown ID returns ErrTaskNotFound.
	if err := st.UpdateBotTaskWorktree("missing", "", "", "", ""); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}
	if err := st.UpdateBotTaskCheckpoint("missing", ""); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}
	if err := st.UpdateBotTaskLastReadSeq("missing", 1); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}

	// ListBotTasksWithWorktree filters properly.
	allWT, err := st.ListBotTasksWithWorktree("")
	if err != nil || len(allWT) != 2 {
		t.Fatalf("ListBotTasksWithWorktree all: len=%d err=%v", len(allWT), err)
	}
	devWT, err := st.ListBotTasksWithWorktree("dev")
	if err != nil || len(devWT) != 1 || devWT[0].ID != t1.ID {
		t.Fatalf("ListBotTasksWithWorktree dev: %+v err=%v", devWT, err)
	}
	opsWT, err := st.ListBotTasksWithWorktree("ops")
	if err != nil || len(opsWT) != 1 || opsWT[0].ID != t3.ID {
		t.Fatalf("ListBotTasksWithWorktree ops: %+v err=%v", opsWT, err)
	}
}

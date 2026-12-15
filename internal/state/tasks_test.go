package state

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsTaskTerminalStatus(t *testing.T) {
	t.Parallel()
	terminal := []string{TaskStatusCompleted, TaskStatusFailed, TaskStatusCancelled}
	for _, st := range terminal {
		tbFailIf(t, !IsTaskTerminalStatus(st), "expected %q to be terminal", st)
	}
	nonTerminal := []string{"", TaskStatusQueued, TaskStatusRunning, TaskStatusWaitingApproval, TaskStatusWaitingQuestion, TaskStatusWaitingSecret, TaskStatusWaitingTakeover}
	for _, st := range nonTerminal {
		tbFailIf(t, IsTaskTerminalStatus(st), "expected %q to be non-terminal", st)
	}
}
func TestBotTaskCRUDListingAndEvents(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbMust(t, err)
	defer st.Close()
	var nilStore *Store
	tbFailNowIf(t, tbDrop1(nilStore.CreateBotTask(BotTask{BotID: "dev"})) == nil, "expected error creating task on nil store")
	tbFailNowIf(t, tbDrop2(nilStore.GetBotTask("x")) == nil, "expected error getting task on nil store")
	tbFailNowIf(t, nilStore.UpdateBotTask(BotTask{ID: "x"}) == nil, "expected error updating task on nil store")
	if list, err := nilStore.ListBotTasks("dev", TaskListFilter{}); err != nil || len(list) != 0 {
		t.Fatalf("expected empty list on nil store, got %+v err=%v", list, err)
	}
	tbFailNowIf(t, tbDrop1(nilStore.AppendBotTaskEvent("x", "dev", TaskEventStatus, nil)) == nil, "expected error appending event on nil store")
	if evs, err := nilStore.ListBotTaskEvents("x", 0, 10); err != nil || len(evs) != 0 {
		t.Fatalf("expected empty events on nil store, got %+v err=%v", evs, err)
	}
	t1, err := st.CreateBotTask(BotTask{BotID: "dev", Title: "Run tests", Prompt: "go test ./...", DependsOn: []string{"tsk_parent"}, Tools: []string{"bash", "read_file"}, CostUSD: 0.123456789})
	tbFailIf(t, err != nil, "CreateBotTask: %v", err)
	tbLazyF(t, !strings.HasPrefix(t1.ID, "tsk_") || len(strings.Split(t1.ID, "_")) < 4, "expected random entropy suffix on generated task ID, got %q", func() []any { return []any{t1.ID} })
	tbFailIf(t, t1.Kind != TaskKindWorker || t1.Status != TaskStatusQueued || t1.DeviceID != "local" || t1.Delivery != TaskDeliveryReceipt, "unexpected defaults: %+v", t1)
	tbLazyF(t, len(t1.CreatedAt) != len(FixedWidthUTCFormat), "expected fixed-width UTC CreatedAt, got %q", func() []any { return []any{t1.CreatedAt} })
	got, found, err := st.GetBotTask(" " + t1.ID + " ")
	tbFailIf(t, err != nil || !found, "GetBotTask: found=%v err=%v", found, err)
	tbFailIf(t, got.ID != t1.ID || len(got.DependsOn) != 1 || got.DependsOn[0] != "tsk_parent" || len(got.Tools) != 2, "unexpected fetched task: %+v", got)
	tbFailIf(t, got.CostUSD != 0.123457, "expected rounded cost 0.123457, got %v", got.CostUSD)
	if _, foundMissing, err := st.GetBotTask("tsk_does_not_exist"); err != nil || foundMissing {
		t.Fatalf("expected not found for missing task, got found=%v err=%v", foundMissing, err)
	}
	got.Status, got.Harness, got.Model, got.PermissionMode, got.Workdir = TaskStatusRunning, "codex", "o3", "plan", "/repo"
	got.WorkspaceID, got.Isolation, got.WorktreeBranch, got.WorktreePath = "ws-1", TaskIsolationWorktree, "task/1", "/repo/.wt/1"
	got.CheckpointRef, got.RuntimeSessionID, got.Output, got.Tools, got.DurationMs, got.InputTokens, got.OutputTokens, got.StartedAt = "abc123", "rt-1", "partial output", []string{"bash"}, 1500, 300, 120, "2026-11-25T10:00:00.000000000Z"
	tbMustf(t, st.UpdateBotTask(got), "UpdateBotTask: %v")
	reloaded, found, err := st.GetBotTask(t1.ID)
	tbFailIf(t, err != nil || !found, "reload failed: found=%v err=%v", found, err)
	tbFailIf(t, reloaded.Status != TaskStatusRunning || reloaded.CheckpointRef != "abc123" || reloaded.WorktreeBranch != "task/1" || reloaded.Output != "partial output", "unexpected updated task: %+v", reloaded)
	if err := st.UpdateBotTask(BotTask{ID: "tsk_nonexistent"}); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}
	t2, err := st.CreateBotTask(BotTask{BotID: "ops", Kind: TaskKindDesktop, Title: "Inspect desktop", Prompt: "take screenshot", Status: TaskStatusCompleted, Delivery: TaskDeliveryReceipt, Output: "Desktop looks healthy.", CreatedAt: "2026-11-25T10:05:00Z"})
	tbFailIf(t, err != nil, "CreateBotTask t2: %v", err)
	allTasks, err := st.ListBotTasks("", TaskListFilter{Limit: 500})
	tbFailIf(t, err != nil || len(allTasks) != 2, "ListBotTasks all: len=%d err=%v", len(allTasks), err)
	opsTasks, err := st.ListBotTasks("ops", TaskListFilter{Kind: TaskKindDesktop, Status: TaskStatusCompleted})
	tbFailIf(t, err != nil || len(opsTasks) != 1 || opsTasks[0].ID != t2.ID, "ListBotTasks filtered: %+v err=%v", opsTasks, err)
	ev1, err := st.AppendBotTaskEvent(t1.ID, "dev", TaskEventStatus, map[string]any{"status": TaskStatusRunning})
	tbFailIf(t, err != nil || ev1.Seq <= 0, "AppendBotTaskEvent 1: ev=%+v err=%v", ev1, err)
	ev2, err := st.AppendBotTaskEvent(t1.ID, "dev", TaskEventChunk, map[string]any{"delta": "hello"})
	tbFailIf(t, err != nil || ev2.Seq <= ev1.Seq, "AppendBotTaskEvent 2: ev=%+v err=%v", ev2, err)
	ev3, err := st.AppendBotTaskEvent(t1.ID, "dev", TaskEventToolUse, nil)
	tbFailIf(t, err != nil || ev3.Seq <= ev2.Seq, "AppendBotTaskEvent 3: ev=%+v err=%v", ev3, err)
	allEvs, err := st.ListBotTaskEvents(t1.ID, 0, 2000)
	tbFailIf(t, err != nil || len(allEvs) != 3, "ListBotTaskEvents all: len=%d err=%v", len(allEvs), err)
	if m, ok := allEvs[1].Payload.(map[string]any); !ok || m["delta"] != "hello" {
		t.Fatalf("expected decoded map payload, got %#v", allEvs[1].Payload)
	}
	tbFailIf(t, allEvs[2].Payload != nil, "expected nil payload for empty {}, got %#v", allEvs[2].Payload)
	afterEvs, err := st.ListBotTaskEvents(t1.ID, ev1.Seq, 1)
	tbFailIf(t, err != nil || len(afterEvs) != 1 || afterEvs[0].Seq != ev2.Seq, "ListBotTaskEvents afterSeq: %+v err=%v", afterEvs, err)
}
func TestSettleInterruptedTasksAndPendingTaskReceipts(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbMust(t, err)
	defer st.Close()
	queued, err := st.CreateBotTask(BotTask{BotID: "dev", Status: TaskStatusQueued, Prompt: "q"})
	tbMust(t, err)
	waiting, err := st.CreateBotTask(BotTask{BotID: "dev", Status: TaskStatusWaitingApproval, Prompt: "w"})
	tbMust(t, err)
	completed, err := st.CreateBotTask(BotTask{BotID: "dev", Status: TaskStatusCompleted, Delivery: TaskDeliveryReceipt, Output: "Task finished cleanly.", Prompt: "c"})
	tbMust(t, err)
	routineTask, err := st.CreateBotTask(BotTask{ID: "run_dup_receipt", BotID: "dev", Kind: TaskKindRoutine, Status: TaskStatusCompleted, Delivery: TaskDeliveryReceipt, Output: "Routine report", Prompt: "r"})
	tbMust(t, err)
	tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{ID: routineTask.ID, BotID: "dev", RoutineID: "daily", Delivery: "receipt", Status: "ok", Output: "Routine report"})))
	settled, err := st.SettleInterruptedTasks("")
	tbFailIf(t, err != nil || settled != 2, "SettleInterruptedTasks: settled=%d err=%v, want 2", settled, err)
	if settled2, err := st.SettleInterruptedTasks("again"); err != nil || settled2 != 0 {
		t.Fatalf("expected 0 settled on second call, got %d err=%v", settled2, err)
	}
	for _, id := range []string{queued.ID, waiting.ID} {
		got, ok, err := st.GetBotTask(id)
		tbFailIf(t, err != nil || !ok, "GetBotTask %s: ok=%v err=%v", id, ok, err)
		tbFailIf(t, got.Status != TaskStatusFailed || got.Error != "interrupted by hub restart" || got.FinishedAt == "", "unexpected settled task %s: %+v", id, got)
		evs, err := st.ListBotTaskEvents(id, 0, 10)
		tbFailIf(t, err != nil || len(evs) != 1 || evs[0].EventType != TaskEventStatus, "expected 1 status event for settled task %s, got %+v err=%v", id, evs, err)
	}
	compAfter, _, _ := st.GetBotTask(completed.ID)
	tbFailIf(t, compAfter.Status != TaskStatusCompleted, "expected completed task untouched, got %+v", compAfter)
	receipts, err := st.ListPendingTaskReceipts("dev", 10)
	tbFailIf(t, err != nil || len(receipts) != 1 || receipts[0].ID != completed.ID, "ListPendingTaskReceipts: got %+v err=%v", receipts, err)
	tbMustf(t, st.MarkReceiptsInjected([]string{completed.ID, routineTask.ID}), "MarkReceiptsInjected: %v")
	if leftTasks, _ := st.ListPendingTaskReceipts("dev", 10); len(leftTasks) != 0 {
		t.Fatalf("expected 0 pending task receipts after inject, got %+v", leftTasks)
	}
	if leftRoutines, _ := st.ListPendingReceipts("dev", 10); len(leftRoutines) != 0 {
		t.Fatalf("expected 0 pending routine receipts after inject, got %+v", leftRoutines)
	}
	tDismiss := tbVal(st.CreateBotTask(BotTask{BotID: "dev", Status: TaskStatusCompleted, Delivery: TaskDeliveryReceipt, Output: "Pending dismiss", Prompt: "d"}))(t)
	tbMust(t, tbDrop1(st.RecordRoutineRun(RoutineRun{BotID: "dev", RoutineID: "daily2", Delivery: "receipt", Status: "ok", Output: "Routine pending dismiss"})))
	tbMustf(t, st.DismissPendingReceipts("dev"), "DismissPendingReceipts: %v")
	gotDismissed, _, _ := st.GetBotTask(tDismiss.ID)
	tbFailIf(t, gotDismissed.InjectedAt != "dismissed", "expected task injected_at=dismissed, got %q", gotDismissed.InjectedAt)
	if leftRoutines, _ := st.ListPendingReceipts("dev", 10); len(leftRoutines) != 0 {
		t.Fatalf("expected 0 pending routine receipts after dismiss, got %+v", leftRoutines)
	}
}
func TestBotTaskTargetedWorktreeUpdatesAndListing(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbMust(t, err)
	defer st.Close()
	var nilStore *Store
	tbFailNowIf(t, nilStore.UpdateBotTaskWorktree("x", "", "", "", "") == nil, "expected error on nil store UpdateBotTaskWorktree")
	tbFailNowIf(t, nilStore.UpdateBotTaskCheckpoint("x", "") == nil, "expected error on nil store UpdateBotTaskCheckpoint")
	tbFailNowIf(t, nilStore.UpdateBotTaskLastReadSeq("x", 1) == nil, "expected error on nil store UpdateBotTaskLastReadSeq")
	if list, err := nilStore.ListBotTasksWithWorktree(""); err != nil || len(list) != 0 {
		t.Fatalf("expected empty list on nil store, got %+v err=%v", list, err)
	}
	t1, err := st.CreateBotTask(BotTask{BotID: "dev", Prompt: "work", Status: TaskStatusRunning, Output: "keep output", LastReadSeq: 5})
	tbMust(t, err)
	t2, err := st.CreateBotTask(BotTask{BotID: "ops", Prompt: "plain task without worktree", Status: TaskStatusCompleted})
	tbMust(t, err)
	t3, err := st.CreateBotTask(BotTask{BotID: "ops", Prompt: "checkpoint only", Status: TaskStatusCompleted, CheckpointRef: "refs/pebble/checkpoints/t3", Workdir: "/ext/repo-a"})
	tbMust(t, err)
	t4, err := st.CreateBotTask(BotTask{BotID: "ops", Prompt: "base ref only", Status: TaskStatusFailed, BaseRef: "refs/pebble/base/t4", Workdir: "/ext/repo-b"})
	tbMust(t, err)
	_ = t2
	tbMustf(t, st.UpdateBotTaskWorktree(t1.ID, "/state/worktrees/t1", "pebble/task-t1", "refs/pebble/base/t1", "refs/pebble/checkpoints/t1"), "UpdateBotTaskWorktree: %v")
	got, _, _ := st.GetBotTask(t1.ID)
	tbFailIf(t, got.Status != TaskStatusRunning || got.Output != "keep output" || got.LastReadSeq != 5 || got.WorktreePath != "/state/worktrees/t1" || got.WorktreeBranch != "pebble/task-t1" || got.BaseRef != "refs/pebble/base/t1" || got.CheckpointRef != "refs/pebble/checkpoints/t1", "unexpected task after UpdateBotTaskWorktree: %+v", got)
	tbMustf(t, st.UpdateBotTaskCheckpoint(t1.ID, ""), "UpdateBotTaskCheckpoint: %v")
	got, _, _ = st.GetBotTask(t1.ID)
	tbFailIf(t, got.CheckpointRef != "" || got.WorktreePath != "/state/worktrees/t1" || got.BaseRef != "refs/pebble/base/t1" || got.Status != TaskStatusRunning, "unexpected task after UpdateBotTaskCheckpoint: %+v", got)
	tbMustf(t, st.UpdateBotTaskLastReadSeq(t1.ID, 12), "UpdateBotTaskLastReadSeq(12): %v")
	tbMustf(t, st.UpdateBotTaskLastReadSeq(t1.ID, 8), "UpdateBotTaskLastReadSeq(8): %v")
	got, _, _ = st.GetBotTask(t1.ID)
	tbFailIf(t, got.LastReadSeq != 12, "expected LastReadSeq=12 (monotonic), got %d", got.LastReadSeq)
	if err := st.UpdateBotTaskWorktree("missing", "", "", "", ""); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}
	if err := st.UpdateBotTaskCheckpoint("missing", ""); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}
	if err := st.UpdateBotTaskLastReadSeq("missing", 1); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}
	allWT, err := st.ListBotTasksWithWorktree("")
	tbFailIf(t, err != nil || len(allWT) != 3, "ListBotTasksWithWorktree all: len=%d err=%v", len(allWT), err)
	devWT, err := st.ListBotTasksWithWorktree("dev")
	tbFailIf(t, err != nil || len(devWT) != 1 || devWT[0].ID != t1.ID, "ListBotTasksWithWorktree dev: %+v err=%v", devWT, err)
	opsWT, err := st.ListBotTasksWithWorktree("ops")
	tbFailIf(t, err != nil || len(opsWT) != 2, "ListBotTasksWithWorktree ops: %+v err=%v", opsWT, err)
	seenOps := map[string]bool{opsWT[0].ID: true, opsWT[1].ID: true}
	tbFailIf(t, !seenOps[t3.ID] || !seenOps[t4.ID], "expected t3 and t4 in opsWT, got %+v", opsWT)
	dirs := tbVal(st.ListDistinctKnownRepoDirs(50))(t, "ListDistinctKnownRepoDirs: %v")
	dirSet := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		dirSet[d] = true
	}
	tbFailIf(t, !dirSet["/ext/repo-a"] || !dirSet["/ext/repo-b"], "expected external repo dirs in ListDistinctKnownRepoDirs, got %v", dirs)
}
func TestBotTaskDispatchSeqBumpAndFencedUpdate(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbMust(t, err)
	defer st.Close()
	var nilStore *Store
	tbFailNowIf(t, tbDrop1(nilStore.BumpBotTaskDispatchSeq("tsk_x")) == nil, "expected error bumping dispatch_seq on nil store")
	tbFailNowIf(t, tbDrop1(nilStore.UpdateBotTaskFenced(BotTask{ID: "tsk_x"}, 1)) == nil, "expected error in UpdateBotTaskFenced on nil store")
	if _, err := st.BumpBotTaskDispatchSeq(""); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound for empty taskID, got %v", err)
	}
	if _, err := st.BumpBotTaskDispatchSeq("tsk_missing"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound for missing taskID, got %v", err)
	}
	if updated, err := st.UpdateBotTaskFenced(BotTask{ID: "tsk_missing", Status: TaskStatusCompleted}, 0); err != nil || updated {
		t.Fatalf("expected updated=false err=nil for missing task, got updated=%v err=%v", updated, err)
	}
	created, err := st.CreateBotTask(BotTask{BotID: "dev", Prompt: "run fenced task", Status: TaskStatusQueued})
	tbFailIf(t, err != nil, "CreateBotTask: %v", err)
	tbFailIf(t, created.DispatchSeq != 0, "expected initial DispatchSeq=0, got %d", created.DispatchSeq)
	seq1, err := st.BumpBotTaskDispatchSeq(created.ID)
	tbFailIf(t, err != nil || seq1 != 1, "BumpBotTaskDispatchSeq #1: seq=%d err=%v, want 1", seq1, err)
	got, ok, err := st.GetBotTask(created.ID)
	tbFailIf(t, err != nil || !ok || got.DispatchSeq != 1, "expected DispatchSeq=1 in DB, got %+v ok=%v err=%v", got, ok, err)
	got.Status, got.Output = TaskStatusRunning, "turn-1-running"
	updated, err := st.UpdateBotTaskFenced(got, seq1)
	tbFailIf(t, err != nil || !updated, "UpdateBotTaskFenced(matching=%d): updated=%v err=%v", seq1, updated, err)
	seq2, err := st.BumpBotTaskDispatchSeq(created.ID)
	tbFailIf(t, err != nil || seq2 != 2, "BumpBotTaskDispatchSeq #2: seq=%d err=%v, want 2", seq2, err)
	stale := got
	stale.Status, stale.Output = TaskStatusCompleted, "stale-turn-1-output"
	updated, err = st.UpdateBotTaskFenced(stale, seq1)
	tbFailIf(t, err != nil || updated, "expected stale UpdateBotTaskFenced(seq=%d) rejected, got updated=%v err=%v", seq1, updated, err)
	afterStale, ok, err := st.GetBotTask(created.ID)
	tbFailIf(t, err != nil || !ok, "GetBotTask after stale write: ok=%v err=%v", ok, err)
	tbFailIf(t, afterStale.Status != TaskStatusRunning || afterStale.Output != "turn-1-running" || afterStale.DispatchSeq != 2, "DB modified by stale fenced write: %+v", afterStale)
	meta := afterStale
	meta.DispatchSeq, meta.Title = 1, "Updated Title"
	tbMustf(t, st.UpdateBotTask(meta), "UpdateBotTask: %v")
	afterMeta, ok, err := st.GetBotTask(created.ID)
	tbFailIf(t, err != nil || !ok || afterMeta.Title != "Updated Title" || afterMeta.DispatchSeq != 2, "expected UpdateBotTask to preserve dispatch_seq=2, got %+v ok=%v err=%v", afterMeta, ok, err)
	afterMeta.Status, afterMeta.Output = TaskStatusCompleted, "turn-2-output"
	updated, err = st.UpdateBotTaskFenced(afterMeta, seq2)
	tbFailIf(t, err != nil || !updated, "UpdateBotTaskFenced(matching=%d): updated=%v err=%v", seq2, updated, err)
	finalTask, _, _ := st.GetBotTask(created.ID)
	tbFailIf(t, finalTask.Status != TaskStatusCompleted || finalTask.Output != "turn-2-output" || finalTask.DispatchSeq != 2, "unexpected final task: %+v", finalTask)
}
func TestOpenSQLiteMigratesLegacyBotTasksDispatchSeq(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "legacy_tasks.db")
	legacyDB, err := sql.Open("sqlite", dbPath)
	tbMust(t, err)
	if _, err = legacyDB.Exec(`
CREATE TABLE bot_tasks (
  id                 TEXT PRIMARY KEY,
  bot_id             TEXT NOT NULL,
  kind               TEXT NOT NULL DEFAULT 'worker',
  title              TEXT NOT NULL DEFAULT '',
  prompt             TEXT NOT NULL DEFAULT '',
  status             TEXT NOT NULL DEFAULT 'queued',
  device_id          TEXT NOT NULL DEFAULT 'local',
  harness            TEXT NOT NULL DEFAULT '',
  model              TEXT NOT NULL DEFAULT '',
  permission_mode    TEXT NOT NULL DEFAULT '',
  workdir            TEXT NOT NULL DEFAULT '',
  workspace_id       TEXT NOT NULL DEFAULT '',
  isolation          TEXT NOT NULL DEFAULT '',
  worktree_branch    TEXT NOT NULL DEFAULT '',
  worktree_path      TEXT NOT NULL DEFAULT '',
  checkpoint_ref     TEXT NOT NULL DEFAULT '',
  base_ref           TEXT NOT NULL DEFAULT '',
  ripple_id          TEXT NOT NULL DEFAULT '',
  alias              TEXT NOT NULL DEFAULT '',
  role               TEXT NOT NULL DEFAULT '',
  group_name         TEXT NOT NULL DEFAULT '',
  last_read_seq      INTEGER NOT NULL DEFAULT 0,
  forked_from        TEXT NOT NULL DEFAULT '',
  delivery           TEXT NOT NULL DEFAULT 'receipt',
  depends_on_json    TEXT NOT NULL DEFAULT '[]',
  parent_task_id     TEXT NOT NULL DEFAULT '',
  routine_id         TEXT NOT NULL DEFAULT '',
  routine_name       TEXT NOT NULL DEFAULT '',
  trigger            TEXT NOT NULL DEFAULT '',
  slot_key           TEXT NOT NULL DEFAULT '',
  runtime_session_id TEXT NOT NULL DEFAULT '',
  output             TEXT NOT NULL DEFAULT '',
  error              TEXT NOT NULL DEFAULT '',
  tools_json         TEXT NOT NULL DEFAULT '[]',
  duration_ms        INTEGER NOT NULL DEFAULT 0,
  cost_usd           REAL NOT NULL DEFAULT 0,
  input_tokens       INTEGER NOT NULL DEFAULT 0,
  output_tokens      INTEGER NOT NULL DEFAULT 0,
  created_at         TEXT NOT NULL,
  started_at         TEXT NOT NULL DEFAULT '',
  finished_at        TEXT NOT NULL DEFAULT '',
  injected_at        TEXT NOT NULL DEFAULT ''
);
INSERT INTO bot_tasks(id, bot_id, prompt, status, created_at)
VALUES ('tsk_legacy_1', 'dev', 'legacy prompt', 'completed', '2026-11-25T10:00:00.000000000Z');
`); err != nil {
		_ = legacyDB.Close()
		t.Fatal(err)
	}
	_ = legacyDB.Close()
	st, err := NewStore(dbPath)
	tbFailIf(t, err != nil, "NewStore failed on legacy bot_tasks DB: %v", err)
	got, ok, err := st.GetBotTask("tsk_legacy_1")
	if err != nil || !ok {
		_ = st.Close()
		t.Fatalf("GetBotTask legacy row failed: ok=%v err=%v", ok, err)
	}
	if got.DispatchSeq != 0 || got.Prompt != "legacy prompt" {
		_ = st.Close()
		t.Fatalf("unexpected migrated legacy task: %+v", got)
	}
	nextSeq, err := st.BumpBotTaskDispatchSeq("tsk_legacy_1")
	if err != nil || nextSeq != 1 {
		_ = st.Close()
		t.Fatalf("BumpBotTaskDispatchSeq on migrated row failed: seq=%d err=%v", nextSeq, err)
	}
	_ = st.Close()
	st2, err := NewStore(dbPath)
	tbFailIf(t, err != nil, "second NewStore open failed: %v", err)
	defer st2.Close()
	got2, ok, err := st2.GetBotTask("tsk_legacy_1")
	tbFailIf(t, err != nil || !ok || got2.DispatchSeq != 1, "expected persisted DispatchSeq=1 after reopen, got %+v ok=%v err=%v", got2, ok, err)
	tbFailIf(t, got2.ReplyToBotID != "" || got2.ReplyDelivery != "", "expected empty default reply columns on legacy row, got %+v", got2)
}
func TestBotTaskReplyColumnsClaimAndMessageEventHelpers(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbMust(t, err)
	defer st.Close()
	tk, err := st.CreateBotTask(BotTask{BotID: "worker", Prompt: "check logs", Delivery: TaskDeliverySilent, ReplyToBotID: "sender", ReplyDelivery: TaskReplyDeliveryWake})
	tbFailIf(t, err != nil, "CreateBotTask: %v", err)
	got, ok, err := st.GetBotTask(tk.ID)
	tbFailIf(t, err != nil || !ok, "GetBotTask: ok=%v err=%v", ok, err)
	tbFailIf(t, got.ReplyToBotID != "sender" || got.ReplyDelivery != TaskReplyDeliveryWake, "unexpected reply columns: %+v", got)
	claimed, err := st.ClaimTaskReplyDelivery(tk.ID)
	tbFailIf(t, err != nil || !claimed, "first ClaimTaskReplyDelivery: claimed=%v err=%v", claimed, err)
	claimedAgain, err := st.ClaimTaskReplyDelivery(tk.ID)
	tbFailIf(t, err != nil || claimedAgain, "duplicate ClaimTaskReplyDelivery must return false: claimed=%v err=%v", claimedAgain, err)
	if seq, err := st.LatestBotTaskMessageEventSeq(tk.ID); err != nil || seq != 0 {
		t.Fatalf("expected 0 before message events, got %d err=%v", seq, err)
	}
	_, _ = st.AppendBotTaskEvent(tk.ID, "worker", TaskEventStatus, map[string]any{"status": TaskStatusRunning})
	m1, _ := st.AppendBotTaskEvent(tk.ID, "worker", TaskEventMessage, map[string]any{"role": "assistant", "text": "hello"})
	_, _ = st.AppendBotTaskEvent(tk.ID, "worker", TaskEventToolUse, map[string]any{"tool": "bash"})
	m2, _ := st.AppendBotTaskEvent(tk.ID, "worker", TaskEventMessage, map[string]any{"role": "user", "text": "next"})
	if latestSeq, err := st.LatestBotTaskMessageEventSeq(tk.ID); err != nil || latestSeq != m2.Seq {
		t.Fatalf("expected latest message seq=%d, got %d err=%v", m2.Seq, latestSeq, err)
	}
	delta, err := st.ListBotTaskMessageEventsAfter(tk.ID, m1.Seq, 10)
	tbFailIf(t, err != nil || len(delta) != 1 || delta[0].Seq != m2.Seq, "ListBotTaskMessageEventsAfter: got %+v err=%v", delta, err)
}

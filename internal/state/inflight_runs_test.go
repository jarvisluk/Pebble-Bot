package state

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInFlightRunsCRUDAndSettleExcept(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbFailIf(t, err != nil, "NewStore: %v", err)
	defer st.Close()
	run := InFlightRun{RunID: "turn:ops:msg_1", OwnerKind: InFlightOwnerBot, OwnerID: "ops", BotID: "ops", SessionID: "sess_1", RuntimeSessionID: "rt_1", Harness: "agy", Model: "gemini-4-neon", TurnNum: 3, UserMsgID: "msg_1", Prompt: "deploy latest", Source: "http", RunnerDetached: true}
	tbMustf(t, st.UpsertInFlightRun(run), "UpsertInFlightRun: %v")
	got, ok, err := st.GetInFlightRun(run.RunID)
	tbFailIf(t, err != nil || !ok, "GetInFlightRun: ok=%v err=%v", ok, err)
	tbFailIf(t, !got.RunnerDetached || got.Prompt != "deploy latest" || got.TurnNum != 3, "unexpected row: %+v", got)
	longText := strings.Repeat("你好世界", 3000)
	tbMustf(t, st.UpdateInFlightRunProgress(run.RunID, 42, "rt_2", longText, []string{"read_file", "run_command"}), "UpdateInFlightRunProgress: %v")
	got, ok, err = st.GetInFlightRun(run.RunID)
	tbFailIf(t, err != nil || !ok, "GetInFlightRun after progress: ok=%v err=%v", ok, err)
	tbLazyF(t, got.LastSeq != 42 || got.RuntimeSessionID != "rt_2" || len(got.Tools) != 2 || len(got.PartialText) > maxInFlightPartialTextBytes, "unexpected progress update: seq=%d rt=%s tools=%v textLen=%d", func() []any { return []any{got.LastSeq, got.RuntimeSessionID, got.Tools, len(got.PartialText)} })
	cnt, err := st.IncrementInFlightRunRecovery(run.RunID)
	tbFailIf(t, err != nil || cnt != 1, "IncrementInFlightRunRecovery: cnt=%d err=%v", cnt, err)
	got, _, _ = st.GetInFlightRun(run.RunID)
	tbFailIf(t, got.RunnerDetached || got.LastSeq != 0 || got.RecoveryCount != 1, "expected recovery reset detached/seq: %+v", got)
	list, err := st.ListRunningInFlightRuns()
	tbFailIf(t, err != nil || len(list) != 1, "ListRunningInFlightRuns: len=%d err=%v", len(list), err)
	tKeep, err := st.CreateBotTask(BotTask{BotID: "ops", Prompt: "keep", Status: TaskStatusRunning})
	tbMust(t, err)
	tDrop, err := st.CreateBotTask(BotTask{BotID: "ops", Prompt: "drop", Status: TaskStatusRunning})
	tbMust(t, err)
	settled, err := st.SettleInterruptedTasksExcept(map[string]bool{tKeep.ID: true}, "interrupted by hub restart")
	tbFailIf(t, err != nil || settled != 1, "SettleInterruptedTasksExcept: settled=%d err=%v", settled, err)
	kept, _, _ := st.GetBotTask(tKeep.ID)
	if dropped, _, _ := st.GetBotTask(tDrop.ID); kept.Status != TaskStatusRunning || dropped.Status != TaskStatusFailed {
		t.Fatalf("unexpected statuses: kept=%s dropped=%s", kept.Status, dropped.Status)
	}
	tbMustf(t, st.DeleteInFlightRun(run.RunID), "DeleteInFlightRun: %v")
	list, err = st.ListRunningInFlightRuns()
	tbFailIf(t, err != nil || len(list) != 0, "expected empty running list after delete, got %d err=%v", len(list), err)
}

func TestListStaleDetachedInFlightRunsUsesCreatedAt(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbFailIf(t, err != nil, "NewStore: %v", err)
	defer st.Close()

	now := time.Now().UTC()
	staleCreated := formatFixedUTC(now.Add(-2 * time.Hour))
	freshCreated := formatFixedUTC(now.Add(-5 * time.Minute))

	staleDetached := InFlightRun{
		RunID:          "turn:ops:stale-detached",
		OwnerKind:      InFlightOwnerBot,
		OwnerID:        "ops",
		BotID:          "ops",
		Status:         InFlightStatusRunning,
		RunnerDetached: true,
		CreatedAt:      staleCreated,
	}
	tbMustf(t, st.UpsertInFlightRun(staleDetached), "UpsertInFlightRun staleDetached: %v")

	// Re-upsert refreshes updated_at to now; created_at must remain 2h old so it is still reported stale.
	staleDetached.PartialText = "refreshed"
	tbMustf(t, st.UpsertInFlightRun(staleDetached), "UpsertInFlightRun refresh: %v")

	freshDetached := InFlightRun{
		RunID:          "turn:ops:fresh-detached",
		OwnerKind:      InFlightOwnerBot,
		OwnerID:        "ops",
		BotID:          "ops",
		Status:         InFlightStatusRunning,
		RunnerDetached: true,
		CreatedAt:      freshCreated,
	}
	tbMustf(t, st.UpsertInFlightRun(freshDetached), "UpsertInFlightRun freshDetached: %v")

	staleAttached := InFlightRun{
		RunID:          "turn:ops:stale-attached",
		OwnerKind:      InFlightOwnerBot,
		OwnerID:        "ops",
		BotID:          "ops",
		Status:         InFlightStatusRunning,
		RunnerDetached: false,
		CreatedAt:      staleCreated,
	}
	tbMustf(t, st.UpsertInFlightRun(staleAttached), "UpsertInFlightRun staleAttached: %v")

	staleCompleted := InFlightRun{
		RunID:          "turn:ops:stale-completed",
		OwnerKind:      InFlightOwnerBot,
		OwnerID:        "ops",
		BotID:          "ops",
		Status:         InFlightStatusCompleted,
		RunnerDetached: true,
		CreatedAt:      staleCreated,
	}
	tbMustf(t, st.UpsertInFlightRun(staleCompleted), "UpsertInFlightRun staleCompleted: %v")

	gotStale, err := st.ListStaleDetachedInFlightRuns(now, time.Hour)
	tbFailIf(t, err != nil, "ListStaleDetachedInFlightRuns(1h): %v", err)
	tbFailIf(t, len(gotStale) != 1 || gotStale[0].RunID != staleDetached.RunID, "expected only %s, got %+v", staleDetached.RunID, gotStale)

	gotAllDetached, err := st.ListStaleDetachedInFlightRuns(now, 0)
	tbFailIf(t, err != nil, "ListStaleDetachedInFlightRuns(0): %v", err)
	tbFailIf(t, len(gotAllDetached) != 2, "expected 2 detached running rows, got %d (%+v)", len(gotAllDetached), gotAllDetached)
}

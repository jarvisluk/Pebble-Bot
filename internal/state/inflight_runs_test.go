package state

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestInFlightRunsCRUDAndSettleExcept(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	run := InFlightRun{
		RunID:            "turn:ops:msg_1",
		OwnerKind:        InFlightOwnerBot,
		OwnerID:          "ops",
		BotID:            "ops",
		SessionID:        "sess_1",
		RuntimeSessionID: "rt_1",
		Harness:          "agy",
		Model:            "gemini-4-neon",
		TurnNum:          3,
		UserMsgID:        "msg_1",
		Prompt:           "deploy latest",
		Source:           "http",
		RunnerDetached:   true,
	}
	if err := st.UpsertInFlightRun(run); err != nil {
		t.Fatalf("UpsertInFlightRun: %v", err)
	}

	got, ok, err := st.GetInFlightRun(run.RunID)
	if err != nil || !ok {
		t.Fatalf("GetInFlightRun: ok=%v err=%v", ok, err)
	}
	if !got.RunnerDetached || got.Prompt != "deploy latest" || got.TurnNum != 3 {
		t.Fatalf("unexpected row: %+v", got)
	}

	longText := strings.Repeat("你好世界", 3000)
	if err := st.UpdateInFlightRunProgress(run.RunID, 42, "rt_2", longText, []string{"read_file", "run_command"}); err != nil {
		t.Fatalf("UpdateInFlightRunProgress: %v", err)
	}
	got, ok, err = st.GetInFlightRun(run.RunID)
	if err != nil || !ok {
		t.Fatalf("GetInFlightRun after progress: ok=%v err=%v", ok, err)
	}
	if got.LastSeq != 42 || got.RuntimeSessionID != "rt_2" || len(got.Tools) != 2 || len(got.PartialText) > maxInFlightPartialTextBytes {
		t.Fatalf("unexpected progress update: seq=%d rt=%s tools=%v textLen=%d", got.LastSeq, got.RuntimeSessionID, got.Tools, len(got.PartialText))
	}

	cnt, err := st.IncrementInFlightRunRecovery(run.RunID)
	if err != nil || cnt != 1 {
		t.Fatalf("IncrementInFlightRunRecovery: cnt=%d err=%v", cnt, err)
	}
	got, _, _ = st.GetInFlightRun(run.RunID)
	if got.RunnerDetached || got.LastSeq != 0 || got.RecoveryCount != 1 {
		t.Fatalf("expected recovery reset detached/seq: %+v", got)
	}

	list, err := st.ListRunningInFlightRuns()
	if err != nil || len(list) != 1 {
		t.Fatalf("ListRunningInFlightRuns: len=%d err=%v", len(list), err)
	}

	tKeep, err := st.CreateBotTask(BotTask{BotID: "ops", Prompt: "keep", Status: TaskStatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	tDrop, err := st.CreateBotTask(BotTask{BotID: "ops", Prompt: "drop", Status: TaskStatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	settled, err := st.SettleInterruptedTasksExcept(map[string]bool{tKeep.ID: true}, "interrupted by hub restart")
	if err != nil || settled != 1 {
		t.Fatalf("SettleInterruptedTasksExcept: settled=%d err=%v", settled, err)
	}
	kept, _, _ := st.GetBotTask(tKeep.ID)
	dropped, _, _ := st.GetBotTask(tDrop.ID)
	if kept.Status != TaskStatusRunning || dropped.Status != TaskStatusFailed {
		t.Fatalf("unexpected statuses: kept=%s dropped=%s", kept.Status, dropped.Status)
	}

	if err := st.DeleteInFlightRun(run.RunID); err != nil {
		t.Fatalf("DeleteInFlightRun: %v", err)
	}
	list, err = st.ListRunningInFlightRuns()
	if err != nil || len(list) != 0 {
		t.Fatalf("expected empty running list after delete, got %d err=%v", len(list), err)
	}
}

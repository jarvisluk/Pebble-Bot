package state

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestWakeupsStoreCRUDAndAtomicCAS(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	created, err := st.CreateDeferredWakeup(DeferredWakeup{
		TargetKind: WakeupTargetBot,
		TargetID:   "ops",
		WaitTargets: []WakeupWaitTarget{
			{Kind: WakeupWaitKindTask, ID: "tsk_1", Label: "build", BotID: "ops", Done: false},
			{Kind: WakeupWaitKindBot, ID: "dev", Label: "Dev", BotID: "dev", Done: false, MinTurn: 3},
		},
		WaitMode:       WakeupWaitModeAll,
		FireAt:         "2026-12-18T12:10:00Z",
		TimeoutAt:      "2026-12-18T12:30:00Z",
		Prompt:         "Resume synthesis after dependencies complete.",
		PassSummary:    true,
		Hop:            1,
		CreatedByBotID: "ops",
	})
	if err != nil {
		t.Fatalf("CreateDeferredWakeup: %v", err)
	}
	if created.ID == "" || created.Status != WakeupStatusPending || len(created.WaitTargets) != 2 {
		t.Fatalf("unexpected created wakeup: %+v", created)
	}

	got, ok, err := st.GetDeferredWakeup(created.ID)
	if err != nil || !ok {
		t.Fatalf("GetDeferredWakeup: ok=%v err=%v", ok, err)
	}
	if got.Prompt != created.Prompt || !got.PassSummary || got.WaitTargets[1].MinTurn != 3 || got.Hop != 1 {
		t.Fatalf("mismatch after get: %+v", got)
	}

	list, err := st.ListDeferredWakeups(WakeupListFilter{
		TargetKind: WakeupTargetBot,
		TargetID:   "ops",
		Status:     WakeupStatusPending,
	})
	if err != nil || len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("ListDeferredWakeups: len=%d err=%v list=%+v", len(list), err, list)
	}

	got.WaitTargets[0].Done = true
	if err := st.UpdateDeferredWakeup(got); err != nil {
		t.Fatalf("UpdateDeferredWakeup: %v", err)
	}
	afterUpd, ok, err := st.GetDeferredWakeup(created.ID)
	if err != nil || !ok || !afterUpd.WaitTargets[0].Done || afterUpd.WaitTargets[1].Done {
		t.Fatalf("unexpected after update: %+v err=%v", afterUpd, err)
	}

	// Atomic MarkWakeupFired: first succeeds, second returns false.
	fired, won, err := st.MarkWakeupFired(created.ID, WakeupStatusFired, "dependency_satisfied")
	if err != nil || !won || fired.Status != WakeupStatusFired || fired.TriggerReason != "dependency_satisfied" {
		t.Fatalf("MarkWakeupFired #1: won=%v err=%v got=%+v", won, err, fired)
	}
	_, won2, err := st.MarkWakeupFired(created.ID, WakeupStatusExpired, "timeout")
	if err != nil || won2 {
		t.Fatalf("MarkWakeupFired #2 should not win CAS: won=%v err=%v", won2, err)
	}

	// Cancel on already-fired returns transitioned=false.
	_, cancelled, err := st.CancelDeferredWakeup(created.ID)
	if err != nil || cancelled {
		t.Fatalf("CancelDeferredWakeup on fired: cancelled=%v err=%v", cancelled, err)
	}

	// Create second wakeup and cancel it.
	w2, err := st.CreateDeferredWakeup(DeferredWakeup{
		TargetKind: WakeupTargetTask,
		TargetID:   "tsk_target",
		Prompt:     "check later",
		FireAt:     "2026-12-18T13:00:00Z",
	})
	if err != nil {
		t.Fatalf("CreateDeferredWakeup #2: %v", err)
	}
	c2, okCancel, err := st.CancelDeferredWakeup(w2.ID)
	if err != nil || !okCancel || c2.Status != WakeupStatusCancelled {
		t.Fatalf("CancelDeferredWakeup #2: ok=%v err=%v got=%+v", okCancel, err, c2)
	}

	if _, _, err := st.CancelDeferredWakeup("wkp_missing"); !errors.Is(err, ErrWakeupNotFound) {
		t.Fatalf("expected ErrWakeupNotFound, got %v", err)
	}
}

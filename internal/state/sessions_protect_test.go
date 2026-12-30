package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestProtectActiveSessionPreventsArchiveAndSupersedeBeforeInFlightRow(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	// Local session starts turn Stage 1 preparation (EnsureActiveSession done, no inflight_runs row yet).
	localSess, err := st.EnsureActiveSession("forge", "claude", "opus")
	if err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}
	release := st.ProtectActiveSession(localSess.ID)

	future := formatFixedUTC(time.Now().UTC().Add(5 * time.Minute))

	// 1. Remote sync tries to archive localSess and also introduces a newer remote active session.
	_, err = st.ImportSessions([]SyncSessionRow{
		{
			ID:           localSess.ID,
			BotID:        "forge",
			Harness:      "codex",
			Model:        "gpt-5",
			Status:       "archived",
			CreatedAt:    localSess.CreatedAt,
			LastActiveAt: future,
			EndedAt:      future,
			OwnerHost:    "remote-host-1",
		},
		{
			ID:           "sess_remote_newer_1",
			BotID:        "forge",
			Harness:      "claude",
			Model:        "opus",
			Status:       "active",
			TurnCount:    3,
			CreatedAt:    future,
			LastActiveAt: future,
			OwnerHost:    "remote-host-1",
		},
	})
	if err != nil {
		t.Fatalf("ImportSessions while protected: %v", err)
	}

	got, ok := st.GetSessionByID(localSess.ID)
	if !ok {
		t.Fatalf("local session %s vanished", localSess.ID)
	}
	if got.Status != "active" {
		t.Fatalf("protected local session was archived/superseded during pre-inflight window: %+v", got)
	}
	if got.Harness != "claude" || got.Model != "opus" {
		t.Fatalf("protected local session metadata was overwritten by remote sync: %+v", got)
	}

	// 2. Once turn finishes and releases protection, normal reconciliation applies.
	release()
	if st.IsSessionProtected(localSess.ID) {
		t.Fatal("expected IsSessionProtected == false after release")
	}
	_, err = st.ImportSessions([]SyncSessionRow{
		{
			ID:           "sess_remote_newer_2",
			BotID:        "forge",
			Harness:      "claude",
			Model:        "opus",
			Status:       "active",
			TurnCount:    4,
			CreatedAt:    future,
			LastActiveAt: formatFixedUTC(time.Now().UTC().Add(6 * time.Minute)),
			OwnerHost:    "remote-host-1",
		},
	})
	if err != nil {
		t.Fatalf("ImportSessions after release: %v", err)
	}
	gotAfter, ok := st.GetSessionByID(localSess.ID)
	if !ok {
		t.Fatalf("local session %s vanished after release", localSess.ID)
	}
	if gotAfter.Status != "superseded" {
		t.Fatalf("expected unprotected older local session to be superseded after release, got %+v", gotAfter)
	}
}

func TestRecoverInFlightDeliveriesExceptPreservesAttachedTasks(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	tkAttached, err := st.CreateBotTask(BotTask{
		BotID:    "forge",
		Kind:     TaskKindWorker,
		Title:    "Attached Task",
		Prompt:   "work",
		Status:   TaskStatusRunning,
		Delivery: TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("CreateBotTask attached: %v", err)
	}
	tkOrphan, err := st.CreateBotTask(BotTask{
		BotID:    "forge",
		Kind:     TaskKindWorker,
		Title:    "Orphan Task",
		Prompt:   "work",
		Status:   TaskStatusRunning,
		Delivery: TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("CreateBotTask orphan: %v", err)
	}

	_, err = st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: tkAttached.ID, Source: "user", PayloadJSON: `{"prompt":"msg-attached"}`})
	if err != nil {
		t.Fatalf("EnqueueAgentDelivery attached: %v", err)
	}
	_, err = st.EnqueueAgentDelivery(AgentDelivery{TargetKind: DeliveryTargetTask, TargetID: tkOrphan.ID, Source: "user", PayloadJSON: `{"prompt":"msg-orphan"}`})
	if err != nil {
		t.Fatalf("EnqueueAgentDelivery orphan: %v", err)
	}
	if _, err := st.ClaimPendingDeliveries(DeliveryTargetTask, tkAttached.ID, 1, 10); err != nil {
		t.Fatalf("ClaimPendingDeliveries attached: %v", err)
	}
	if _, err := st.ClaimPendingDeliveries(DeliveryTargetTask, tkOrphan.ID, 1, 10); err != nil {
		t.Fatalf("ClaimPendingDeliveries orphan: %v", err)
	}

	if _, err := st.RecoverInFlightDeliveriesExcept(map[string]bool{tkAttached.ID: true}); err != nil {
		t.Fatalf("RecoverInFlightDeliveriesExcept: %v", err)
	}

	// Attached task delivery must remain in_flight (NOT pending); orphan task delivery must be reset to pending.
	pendAttached, err := st.ListPendingDeliveries(DeliveryTargetTask, tkAttached.ID, 10)
	if err != nil || len(pendAttached) != 0 {
		t.Fatalf("attached task in_flight delivery must not be reset to pending, got %+v err=%v", pendAttached, err)
	}
	pendOrphan, err := st.ListPendingDeliveries(DeliveryTargetTask, tkOrphan.ID, 10)
	if err != nil || len(pendOrphan) != 1 {
		t.Fatalf("orphan task in_flight delivery must be reset to pending, got %+v err=%v", pendOrphan, err)
	}
}

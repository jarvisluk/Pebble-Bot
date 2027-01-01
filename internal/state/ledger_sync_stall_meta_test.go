package state

import (
	"path/filepath"
	"testing"
	"time"
)

func TestUpsertSyncedBotTaskMergesStallMetaAndConvergesHeterogeneousNodes(t *testing.T) {
	t.Parallel()
	newStore, err := NewStore(filepath.Join(t.TempDir(), "new.json"))
	if err != nil {
		t.Fatalf("NewStore(new): %v", err)
	}
	defer newStore.Close()

	peerStore, err := NewStore(filepath.Join(t.TempDir(), "peer.json"))
	if err != nil {
		t.Fatalf("NewStore(peer): %v", err)
	}
	defer peerStore.Close()

	t0 := "2027-01-01T04:00:00.000000000Z"
	t1 := "2027-01-01T04:10:00.000000000Z"
	t2 := "2027-01-01T04:11:00.000000000Z"
	t3 := "2027-01-01T04:12:00.000000000Z"

	// Owner node ("predator-a0c1") creates running routine task and advances keep-waiting to 3.
	ownerTask := BotTask{
		ID:             "tsk_sync_stall_meta",
		BotID:          "forge",
		Kind:           TaskKindRoutine,
		Title:          "Watch CI",
		Prompt:         "gh run watch",
		Status:         TaskStatusRunning,
		DeviceID:       "local",
		OriginHost:     "predator-a0c1",
		Delivery:       TaskDeliverySilent,
		CreatedAt:      t0,
		StartedAt:      t0,
		LastProgressAt: t0,
		CurrentAction:  "gh run watch",
		UpdatedAt:      t0,
	}
	if _, err := newStore.CreateBotTask(ownerTask); err != nil {
		t.Fatalf("CreateBotTask(owner): %v", err)
	}
	if err := newStore.UpdateBotTaskProgress(ownerTask.ID, t0, "gh run watch", "", ""); err != nil {
		t.Fatalf("UpdateBotTaskProgress: %v", err)
	}
	ownerMeta := &TaskStallMeta{
		CheckCount:        2,
		KeepWaitingCount:  3,
		ActionStartedAt:   t0,
		LastKeepWaitingAt: t2,
		KeepWaitingHistory: []TaskKeepWaitingRecord{
			{At: t1, Source: "coordinator", ExtendMinutes: 10, Reason: "gh run watch step 1 active"},
			{At: t2, Source: "coordinator", ExtendMinutes: 10, Reason: "gh run watch step 2 active"},
		},
	}
	if err := newStore.UpdateBotTaskStallMeta(ownerTask.ID, ownerMeta); err != nil {
		t.Fatalf("UpdateBotTaskStallMeta: %v", err)
	}
	ownerGot, ok, err := newStore.GetBotTaskFresh(ownerTask.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTaskFresh(owner): ok=%v err=%v", ok, err)
	}
	if ownerGot.UpdatedAt < t2 {
		t.Fatalf("expected UpdateBotTaskStallMeta to advance updated_at >= %s, got %s", t2, ownerGot.UpdatedAt)
	}

	// Simulate peer node ("mbp") that had a stale/buggy stalled snapshot with a
	// slightly ahead clock (t3 > t2) and KeepWaitingCount=0.
	peerInitial := ownerTask
	peerInitial.StalledAt = t3
	peerInitial.StallAlertCardID = "card_stale_peer"
	peerInitial.UpdatedAt = t3
	peerInitial.StallMeta = &TaskStallMeta{CheckCount: 4, KeepWaitingCount: 0}
	if _, err := peerStore.CreateBotTask(peerInitial); err != nil {
		t.Fatalf("CreateBotTask(peer): %v", err)
	}

	// Round 1: Owner -> Peer must clear StalledAt/StallAlertCardID and merge StallMeta
	// monotonically (KeepWaitingCount=3, CheckCount=max(4,2)=4) even though peer had t3 > t2.
	changed, err := peerStore.UpsertSyncedBotTask(ownerGot)
	if err != nil {
		t.Fatalf("round 1 owner->peer UpsertSyncedBotTask: %v", err)
	}
	if !changed {
		t.Fatal("round 1 owner->peer expected changed=true")
	}
	peerAfterR1, ok, err := peerStore.GetBotTaskFresh(ownerTask.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTaskFresh(peer): ok=%v err=%v", ok, err)
	}
	if peerAfterR1.StalledAt != "" || peerAfterR1.StallAlertCardID != "" {
		t.Fatalf("expected stalled state cleared on peer, got stalledAt=%q card=%q", peerAfterR1.StalledAt, peerAfterR1.StallAlertCardID)
	}
	if peerAfterR1.StallMeta == nil || peerAfterR1.StallMeta.KeepWaitingCount != 3 || peerAfterR1.StallMeta.CheckCount != 4 || len(peerAfterR1.StallMeta.KeepWaitingHistory) != 2 {
		t.Fatalf("unexpected peer StallMeta after R1: %+v", peerAfterR1.StallMeta)
	}

	// Round 1 reverse: Peer -> Owner merges CheckCount=4 monotonically without losing KeepWaitingCount=3.
	changedRev, err := newStore.UpsertSyncedBotTask(peerAfterR1)
	if err != nil {
		t.Fatalf("round 1 peer->owner UpsertSyncedBotTask: %v", err)
	}
	if !changedRev {
		t.Fatal("round 1 peer->owner expected changed=true to merge CheckCount=4")
	}

	// Also simulate an older heterogeneous peer sending a snapshot that omits StallMeta altogether.
	legacySnapshot := peerAfterR1
	legacySnapshot.StallMeta = nil
	if changedLegacy, err := newStore.UpsertSyncedBotTask(legacySnapshot); err != nil {
		t.Fatalf("legacy nil StallMeta upsert: %v", err)
	} else if changedLegacy {
		t.Fatal("legacy snapshot omitting StallMeta must not overwrite/oscillate new node")
	}
	ownerAfterLegacy, _, _ := newStore.GetBotTaskFresh(ownerTask.ID)
	if ownerAfterLegacy.StallMeta == nil || ownerAfterLegacy.StallMeta.KeepWaitingCount != 3 {
		t.Fatalf("legacy nil StallMeta wiped owner StallMeta: %+v", ownerAfterLegacy.StallMeta)
	}

	// Rounds 2, 3, 4: Bidirectional sync must converge with changed=false on every round.
	for round := 2; round <= 4; round++ {
		aSnap, _, _ := newStore.GetBotTaskFresh(ownerTask.ID)
		bSnap, _, _ := peerStore.GetBotTaskFresh(ownerTask.ID)
		if ch, err := peerStore.UpsertSyncedBotTask(aSnap); err != nil || ch {
			t.Fatalf("round %d A->B expected changed=false err=nil, got changed=%v err=%v", round, ch, err)
		}
		if ch, err := newStore.UpsertSyncedBotTask(bSnap); err != nil || ch {
			t.Fatalf("round %d B->A expected changed=false err=nil, got changed=%v err=%v", round, ch, err)
		}
	}
}

func TestUpdateBotTaskProgressAdvancesUpdatedAt(t *testing.T) {
	t.Parallel()
	s, err := NewStore(filepath.Join(t.TempDir(), "prog.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer s.Close()

	oldTS := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Format(FixedWidthUTCFormat)
	_, err = s.CreateBotTask(BotTask{
		ID:        "tsk_prog_upd",
		BotID:     "forge",
		Kind:      TaskKindWorker,
		Prompt:    "build",
		Status:    TaskStatusRunning,
		CreatedAt: oldTS,
		UpdatedAt: oldTS,
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	futureStall := time.Date(2027, 6, 1, 12, 0, 0, 0, time.UTC).Format(FixedWidthUTCFormat)
	if err := s.UpdateBotTaskProgress("tsk_prog_upd", oldTS, "gh run watch", futureStall, "card_1"); err != nil {
		t.Fatalf("UpdateBotTaskProgress: %v", err)
	}
	got, ok, err := s.GetBotTaskFresh("tsk_prog_upd")
	if err != nil || !ok {
		t.Fatalf("GetBotTaskFresh: ok=%v err=%v", ok, err)
	}
	if got.UpdatedAt < futureStall {
		t.Fatalf("expected updated_at >= %s, got %s", futureStall, got.UpdatedAt)
	}
}

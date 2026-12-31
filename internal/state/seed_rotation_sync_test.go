package state

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestRecentContextMessagesDeduplicatesAgentReplyWhenAssistantExists(t *testing.T) {
	t.Parallel()
	store := tbVal(NewStore(filepath.Join(t.TempDir(), "pebble.db")))(t)
	defer store.Close()

	base := time.Now().UTC().Add(-10 * time.Minute)
	ts := func(secs int) string { return base.Add(time.Duration(secs) * time.Second).Format(time.RFC3339Nano) }

	// Turn 1: standalone legacy agent_reply (no assistant row) -> MUST be kept.
	_, err := store.AppendMessage(ChatMessage{
		BotID: "b1", SessionID: "s1", Turn: 1, Role: "agent_reply", From: "bot:b1",
		Text: "standalone legacy reply", CreatedAt: ts(1),
	})
	tbMust(t, err)

	// Turn 2: duplicate agent_reply + assistant in same (session_id, turn) -> agent_reply suppressed.
	_, err = store.AppendMessage(ChatMessage{
		BotID: "b1", SessionID: "s1", Turn: 2, Role: "agent_reply", From: "bot:b1",
		Text: "duplicate agent_reply", Tools: []string{"Bash"}, CreatedAt: ts(2),
	})
	tbMust(t, err)
	_, err = store.AppendMessage(ChatMessage{
		BotID: "b1", SessionID: "s1", Turn: 2, Role: "assistant", From: "bot:b1",
		Text: "final assistant reply", Tools: []string{"Bash"}, CreatedAt: ts(3),
	})
	tbMust(t, err)

	// Turn 3: user message to anchor RecentContextMessagesBefore.
	user3, err := store.AppendMessage(ChatMessage{
		BotID: "b1", SessionID: "s1", Turn: 3, Role: "user", From: "user",
		Text: "latest question", CreatedAt: ts(4),
	})
	tbMust(t, err)

	// Limit=2 before user3 must yield [standalone legacy reply, final assistant reply] without wasting LIMIT on duplicate.
	gotBefore := tbVal(store.RecentContextMessagesBefore("b1", 2, user3.ID))(t)
	if len(gotBefore) != 2 || gotBefore[0].Text != "standalone legacy reply" || gotBefore[1].Text != "final assistant reply" {
		t.Fatalf("RecentContextMessagesBefore(2) = %+v, want [standalone legacy reply, final assistant reply]", gotBefore)
	}

	// RecentContextMessages(3) must yield [standalone legacy reply, final assistant reply, latest question].
	gotRecent := tbVal(store.RecentContextMessages("b1", 3))(t)
	if len(gotRecent) != 3 || gotRecent[0].Text != "standalone legacy reply" || gotRecent[1].Text != "final assistant reply" || gotRecent[2].Text != "latest question" {
		t.Fatalf("RecentContextMessages(3) = %+v, want [standalone legacy reply, final assistant reply, latest question]", gotRecent)
	}
}

func TestImportMessagesBackfillsRotationJSON(t *testing.T) {
	t.Parallel()
	peerStore := tbVal(NewStore(filepath.Join(t.TempDir(), "peer.db")))(t)
	defer peerStore.Close()

	created := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339Nano)
	completed := time.Now().UTC().Add(-1 * time.Minute).Format(time.RFC3339Nano)

	initialRot := ContextRotationRecord{
		ID:                "rot_1",
		BotID:             "coder",
		OldSessionID:      "s1",
		NewSessionID:      "s2",
		Harness:           "agy",
		Reason:            "cache_expired",
		PrevContextTokens: 50000,
		CreatedAt:         created,
	}
	initialJSON, err := json.Marshal(initialRot)
	tbMust(t, err)

	row := SyncMessageRow{
		MsgUID:       "msg_div_1",
		SessionID:    "s2",
		BotID:        "coder",
		Turn:         0,
		Role:         "context_rotation",
		Sender:       "system",
		Text:         "Context rotated",
		RotationJSON: string(initialJSON),
		OriginHost:   "host-a",
		CreatedAt:    created,
	}
	affected, err := peerStore.ImportMessages([]SyncMessageRow{row})
	tbMust(t, err)
	tbGotEq(t, affected, 1, "initial divider import affected = %d, want 1")

	// Backfilled divider arrives from execution host with actualFirstTurnContextTokens & completedAt.
	backfilledRot := initialRot
	backfilledRot.ActualFirstTurnContextTokens = 14500
	backfilledRot.SavedTokens = 35500
	backfilledRot.CompletedAt = completed
	backfilledJSON, err := json.Marshal(backfilledRot)
	tbMust(t, err)

	backfilledRow := row
	backfilledRow.RotationJSON = string(backfilledJSON)
	affected, err = peerStore.ImportMessages([]SyncMessageRow{backfilledRow})
	tbMust(t, err)
	tbGotEq(t, affected, 1, "backfilled divider import affected = %d, want 1")

	msgs := tbVal(peerStore.ListMessages("coder", 10))(t)
	if len(msgs) != 1 || msgs[0].Rotation == nil {
		t.Fatalf("expected 1 divider with rotation, got %+v", msgs)
	}
	if msgs[0].Rotation.ActualFirstTurnContextTokens != 14500 || msgs[0].Rotation.SavedTokens != 35500 || msgs[0].Rotation.CompletedAt != completed {
		t.Fatalf("expected backfilled rotation fields, got %+v", msgs[0].Rotation)
	}

	// Re-importing the stale un-backfilled row MUST NOT overwrite the backfilled row.
	affected, err = peerStore.ImportMessages([]SyncMessageRow{row})
	tbMust(t, err)
	tbGotEq(t, affected, 0, "stale un-backfilled import affected = %d, want 0")

	msgsAfterStale := tbVal(peerStore.ListMessages("coder", 10))(t)
	if len(msgsAfterStale) != 1 || msgsAfterStale[0].Rotation == nil || msgsAfterStale[0].Rotation.ActualFirstTurnContextTokens != 14500 {
		t.Fatalf("stale import regressed rotation_json: %+v", msgsAfterStale)
	}
}

func TestImportMessagesReassignsUserSessionAndTurn(t *testing.T) {
	t.Parallel()
	peerStore := tbVal(NewStore(filepath.Join(t.TempDir(), "peer.db")))(t)
	defer peerStore.Close()

	created := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	row := SyncMessageRow{
		MsgUID:     "msg_u1",
		SessionID:  "s_old",
		BotID:      "tide",
		Turn:       12,
		Role:       "user",
		Sender:     "user",
		Text:       "check status",
		OriginHost: "predator",
		CreatedAt:  created,
	}
	affected, err := peerStore.ImportMessages([]SyncMessageRow{row})
	tbMust(t, err)
	tbGotEq(t, affected, 1, "initial user import affected = %d, want 1")

	reassigned := row
	reassigned.SessionID = "s_new"
	reassigned.Turn = 1
	affected, err = peerStore.ImportMessages([]SyncMessageRow{reassigned})
	tbMust(t, err)
	tbGotEq(t, affected, 1, "reassigned user import affected = %d, want 1")

	got, ok, err := peerStore.GetMessageByUID("msg_u1")
	tbMust(t, err)
	if !ok || got.SessionID != "s_new" || got.Turn != 1 {
		t.Fatalf("got reassigned message = %+v (ok=%v), want session=s_new turn=1", got, ok)
	}
}

func TestImportMessagesMergesResolvedCardJSON(t *testing.T) {
	t.Parallel()
	peerStore := tbVal(NewStore(filepath.Join(t.TempDir(), "peer.db")))(t)
	defer peerStore.Close()

	created := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	pendingCard, err := json.Marshal(ChatCard{ID: "c1", Status: ChatCardStatusPending, Title: "Approve?"})
	tbMust(t, err)
	resolvedCard, err := json.Marshal(ChatCard{ID: "c1", Status: ChatCardStatusConfirmed, Title: "Approve?", ResolvedAt: created})
	tbMust(t, err)

	row := SyncMessageRow{
		MsgUID:     "msg_card_1",
		SessionID:  "s1",
		BotID:      "amber",
		Turn:       1,
		Role:       "assistant",
		Sender:     "bot:amber",
		CardJSON:   string(pendingCard),
		OriginHost: "host-a",
		CreatedAt:  created,
	}
	affected, err := peerStore.ImportMessages([]SyncMessageRow{row})
	tbMust(t, err)
	tbGotEq(t, affected, 1, "initial card import affected = %d, want 1")

	resolvedRow := row
	resolvedRow.CardJSON = string(resolvedCard)
	affected, err = peerStore.ImportMessages([]SyncMessageRow{resolvedRow})
	tbMust(t, err)
	tbGotEq(t, affected, 1, "resolved card import affected = %d, want 1")

	got, ok, err := peerStore.GetMessageByUID("msg_card_1")
	tbMust(t, err)
	if !ok || got.Card == nil || got.Card.Status != ChatCardStatusConfirmed || got.Card.ResolvedAt != created {
		t.Fatalf("expected confirmed card after sync, got %+v (ok=%v)", got.Card, ok)
	}

	// Re-importing pending card MUST NOT regress the resolved card.
	affected, err = peerStore.ImportMessages([]SyncMessageRow{row})
	tbMust(t, err)
	tbGotEq(t, affected, 0, "stale pending card import affected = %d, want 0")
}

func TestImportMessagesPerItemCardRevisionConvergenceAcrossHeterogeneousNodes(t *testing.T) {
	t.Parallel()
	newNodeA := tbVal(NewStore(filepath.Join(t.TempDir(), "new-a.db")))(t)
	defer newNodeA.Close()
	newNodeB := tbVal(NewStore(filepath.Join(t.TempDir(), "new-b.db")))(t)
	defer newNodeB.Close()
	oldNodeC := tbVal(NewStore(filepath.Join(t.TempDir(), "old-c.db")))(t)
	defer oldNodeC.Close()

	created := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339Nano)
	t1 := time.Now().UTC().Add(-1 * time.Minute).Format(time.RFC3339Nano)
	t2 := time.Now().UTC().Format(time.RFC3339Nano)

	cardRev0 := ChatCard{
		ID: "crd_dream_sync", Kind: "info", Code: "dream_global_rule", Title: "Global rule auto-activated", Status: ChatCardStatusPending, Revision: 0,
		Items: []ChatCardItem{
			{ID: "mem_1", Title: "Rule 1", Status: ChatCardStatusPending},
			{ID: "mem_2", Title: "Rule 2", Status: ChatCardStatusPending},
		},
	}
	cardRev1 := cardRev0
	cardRev1.Revision = 1
	cardRev1.Items = []ChatCardItem{
		{ID: "mem_1", Title: "Rule 1", Status: ChatCardStatusConfirmed, ResolvedActionID: "revert", ResolvedActionKind: "memory_revert_global", ResolvedAt: t1},
		{ID: "mem_2", Title: "Rule 2", Status: ChatCardStatusPending},
	}
	cardRev2 := cardRev1
	cardRev2.Revision = 2
	cardRev2.Status = ChatCardStatusConfirmed
	cardRev2.ResolvedAt = t2
	cardRev2.Items = []ChatCardItem{
		cardRev1.Items[0],
		{ID: "mem_2", Title: "Rule 2", Status: ChatCardStatusConfirmed, ResolvedActionID: "demote", ResolvedActionKind: "memory_demote_to_project", ResolvedAt: t2},
	}

	makeRow := func(c ChatCard) SyncMessageRow {
		raw, err := json.Marshal(c)
		tbMust(t, err)
		return SyncMessageRow{
			MsgUID: "crd_dream_sync", SessionID: "s1", BotID: "chief", Turn: 1, Role: "card", Sender: "bot:chief",
			CardJSON: string(raw), OriginHost: "node-a", CreatedAt: created,
		}
	}

	// Seed rev0 on all nodes.
	rowRev0 := makeRow(cardRev0)
	for _, st := range []*Store{newNodeA, newNodeB, oldNodeC} {
		affected, err := st.ImportMessages([]SyncMessageRow{rowRev0})
		tbMust(t, err)
		tbGotEq(t, affected, 1, "initial rev0 import affected = %d, want 1")
	}

	// Node A resolves item 1 (rev1, overall card still pending) -> sync to newNodeB must advance to rev1.
	rowRev1 := makeRow(cardRev1)
	affected, err := newNodeA.ImportMessages([]SyncMessageRow{rowRev1})
	tbMust(t, err)
	tbGotEq(t, affected, 1, "newNodeA rev1 affected = %d, want 1")

	affected, err = newNodeB.ImportMessages([]SyncMessageRow{rowRev1})
	tbMust(t, err)
	tbGotEq(t, affected, 1, "newNodeB rev1 affected = %d, want 1")

	// Simulate heterogeneous old node C (still at rev0) pushing back to newNodeA & newNodeB for 3 rounds -> 0 regressions, 0 churn.
	for round := 1; round <= 3; round++ {
		if a, err := newNodeA.ImportMessages([]SyncMessageRow{rowRev0}); err != nil || a != 0 {
			t.Fatalf("round %d stale rev0->newNodeA: affected=%d err=%v, want 0", round, a, err)
		}
		if a, err := newNodeB.ImportMessages([]SyncMessageRow{rowRev1}); err != nil || a != 0 {
			t.Fatalf("round %d duplicate rev1->newNodeB: affected=%d err=%v, want 0", round, a, err)
		}
	}

	gotB1, ok, err := newNodeB.GetMessageByUID("crd_dream_sync")
	tbMust(t, err)
	if !ok || gotB1.Card == nil || gotB1.Card.Revision != 1 || gotB1.Card.Items[0].ResolvedActionKind != "memory_revert_global" || gotB1.Card.Items[1].Status != ChatCardStatusPending {
		t.Fatalf("expected newNodeB at rev1 with item 0 reverted and item 1 pending, got %+v", gotB1.Card)
	}

	// Node A resolves item 2 (rev2, overall card confirmed) -> syncs to both newNodeB and oldNodeC, then converges to 0 churn over 3 rounds.
	rowRev2 := makeRow(cardRev2)
	for _, st := range []*Store{newNodeA, newNodeB, oldNodeC} {
		affected, err := st.ImportMessages([]SyncMessageRow{rowRev2})
		tbMust(t, err)
		tbGotEq(t, affected, 1, "rev2 import affected = %d, want 1")
	}
	for round := 1; round <= 3; round++ {
		for _, st := range []*Store{newNodeA, newNodeB, oldNodeC} {
			if a, err := st.ImportMessages([]SyncMessageRow{rowRev2}); err != nil || a != 0 {
				t.Fatalf("round %d duplicate rev2: affected=%d err=%v, want 0", round, a, err)
			}
			if a, err := st.ImportMessages([]SyncMessageRow{rowRev1}); err != nil || a != 0 {
				t.Fatalf("round %d stale rev1: affected=%d err=%v, want 0", round, a, err)
			}
		}
	}
	gotB2, ok, err := newNodeB.GetMessageByUID("crd_dream_sync")
	tbMust(t, err)
	if !ok || gotB2.Card == nil || gotB2.Card.Revision != 2 || gotB2.Card.Status != ChatCardStatusConfirmed || gotB2.Card.Items[1].ResolvedActionKind != "memory_demote_to_project" {
		t.Fatalf("expected newNodeB converged at rev2, got %+v", gotB2.Card)
	}
}

func TestImportMessagesSyncsContextRotationsAndBackfills(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "peer.db")
	peerStore := tbVal(NewStore(dbPath))(t)

	created := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339Nano)
	completed := time.Now().UTC().Add(-1 * time.Minute).Format(time.RFC3339Nano)

	initialRot := ContextRotationRecord{
		ID:                "rot_sync_1",
		BotID:             "compass",
		OldSessionID:      "s1",
		NewSessionID:      "s2",
		Harness:           "agy",
		Reason:            "cache_expired",
		PrevContextTokens: 60000,
		EstSeedTokens:     11000,
		CreatedAt:         created,
	}
	initialJSON, err := json.Marshal(initialRot)
	tbMust(t, err)

	row := SyncMessageRow{
		MsgUID:       "msg_div_sync_1",
		SessionID:    "s2",
		BotID:        "compass",
		Turn:         0,
		Role:         "context_rotation",
		Sender:       "system",
		Text:         "",
		RotationJSON: string(initialJSON),
		OriginHost:   "predator",
		CreatedAt:    created,
	}
	_, err = peerStore.ImportMessages([]SyncMessageRow{row})
	tbMust(t, err)

	var count int
	tbMust(t, peerStore.db.QueryRow(`SELECT COUNT(*) FROM context_rotations WHERE id = 'rot_sync_1'`).Scan(&count))
	tbGotEq(t, count, 1, "context_rotations row count after initial import = %d, want 1")

	backfilled := initialRot
	backfilled.ActualFirstTurnContextTokens = 12345
	backfilled.SavedTokens = 47655
	backfilled.CompletedAt = completed
	backfilledJSON, err := json.Marshal(backfilled)
	tbMust(t, err)
	row.RotationJSON = string(backfilledJSON)
	_, err = peerStore.ImportMessages([]SyncMessageRow{row})
	tbMust(t, err)

	var actual int
	var comp string
	tbMust(t, peerStore.db.QueryRow(`SELECT actual_first_turn_context_tokens, completed_at FROM context_rotations WHERE id = 'rot_sync_1'`).Scan(&actual, &comp))
	if actual != 12345 || comp != completed {
		t.Fatalf("context_rotations not updated on backfill: actual=%d completed_at=%q", actual, comp)
	}

	// Simulate legacy DB where context_rotations was missing historical divider rows.
	_, err = peerStore.db.Exec(`DELETE FROM context_rotations WHERE id = 'rot_sync_1'`)
	tbMust(t, err)
	tbMust(t, peerStore.Close())

	reopened := tbVal(NewStore(dbPath))(t)
	defer reopened.Close()
	tbMust(t, reopened.db.QueryRow(`SELECT actual_first_turn_context_tokens, completed_at FROM context_rotations WHERE id = 'rot_sync_1'`).Scan(&actual, &comp))
	if actual != 12345 || comp != completed {
		t.Fatalf("reopen backfill failed: actual=%d completed_at=%q", actual, comp)
	}
}

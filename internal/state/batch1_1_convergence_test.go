package state

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

// TestHeterogeneousNodesInterruptedMessageMultiRoundConvergence verifies that a
// new node emitting a frozen interrupted message (InterruptedReason set) and an
// older peer (which strips unknown JSON field "interruptedReason") converge in
// round 1, preserve InterruptedReason monotonically on the new node, and transfer
// zero rows from round 2 onward across >=3 rounds.
func TestHeterogeneousNodesInterruptedMessageMultiRoundConvergence(t *testing.T) {
	t.Parallel()
	newNode, err := NewStore(filepath.Join(t.TempDir(), "new.db"))
	tbMust(t, err)
	defer newNode.Close()

	oldNode, err := NewStore(filepath.Join(t.TempDir(), "old.db"))
	tbMust(t, err)
	defer oldNode.Close()

	saved, err := newNode.AppendMessage(ChatMessage{
		BotID:             "forge",
		Role:              "assistant",
		From:              "forge",
		Text:              "Partial analysis before power loss...",
		ClientMsgID:       "freeze:forge:predator:1",
		OriginHost:        "mac-mini",
		Interrupted:       true,
		InterruptedReason: "host_offline",
	})
	tbMust(t, err)
	if !saved.Interrupted || saved.InterruptedReason != "host_offline" {
		t.Fatalf("expected interrupted fields persisted on new node, got %+v", saved)
	}

	var newToOldCursor, oldToNewCursor int64
	for round := 1; round <= 4; round++ {
		// New -> Old (simulate legacy peer stripping unknown interruptedReason on wire).
		exportedNew, nextNew, err := newNode.ExportMessagesSince(newToOldCursor, 100)
		tbMust(t, err)
		var wireToOld []SyncMessageRow
		for _, r := range exportedNew {
			raw, mErr := json.Marshal(r)
			tbMust(t, mErr)
			var m map[string]any
			tbMust(t, json.Unmarshal(raw, &m))
			delete(m, "interruptedReason") // legacy binary doesn't know this field
			stripped, mErr := json.Marshal(m)
			tbMust(t, mErr)
			var legacyRow SyncMessageRow
			tbMust(t, json.Unmarshal(stripped, &legacyRow))
			wireToOld = append(wireToOld, legacyRow)
		}
		impOld, err := oldNode.ImportMessages(wireToOld)
		tbMust(t, err)
		if nextNew > newToOldCursor {
			newToOldCursor = nextNew
		}

		// Old -> New (legacy peer echoes back without interruptedReason).
		exportedOld, nextOld, err := oldNode.ExportMessagesSince(oldToNewCursor, 100)
		tbMust(t, err)
		impNew, err := newNode.ImportMessages(exportedOld)
		tbMust(t, err)
		if nextOld > oldToNewCursor {
			oldToNewCursor = nextOld
		}

		if round == 1 {
			tbFailIf(t, len(exportedNew) != 1 || impOld != 1, "round 1 new->old: exported=%d affected=%d", len(exportedNew), impOld)
		} else {
			tbFailIf(t, len(exportedNew) != 0 || impOld != 0, "round %d new->old must be zero, got exported=%d affected=%d", round, len(exportedNew), impOld)
			tbFailIf(t, len(exportedOld) != 0 || impNew != 0, "round %d old->new must be zero, got exported=%d affected=%d", round, len(exportedOld), impNew)
		}
	}

	// Verify new node preserved InterruptedReason monotonically despite old peer echo.
	newID, ok := newNode.FindMessageByClientMsgID("forge", "freeze:forge:predator:1")
	tbFailNowIf(t, !ok, "expected frozen message on new node")
	gotNew, foundNew, err := newNode.GetMessageByUID(newID)
	tbMust(t, err)
	tbFailNowIf(t, !foundNew, "expected frozen message row on new node")
	tbFailIf(t, !gotNew.Interrupted || gotNew.InterruptedReason != "host_offline", "new node lost interrupted metadata after heterogeneous sync: %+v", gotNew)

	// Verify old node received the frozen partial text cleanly.
	oldID, ok := oldNode.FindMessageByClientMsgID("forge", "freeze:forge:predator:1")
	tbFailNowIf(t, !ok, "expected frozen message on old node")
	gotOld, foundOld, err := oldNode.GetMessageByUID(oldID)
	tbMust(t, err)
	tbFailNowIf(t, !foundOld, "expected frozen message row on old node")
	tbFailIf(t, gotOld.Text != "Partial analysis before power loss...", "unexpected frozen text on old node: %q", gotOld.Text)
}

// TestHeterogeneousNodesRoutineWatchStateMultiRoundConvergence verifies that
// watch state sync converges across new/old nodes in >=3 rounds with zero
// duplicate transfer from round 2 onward, and that stale watch errors never
// resurrect ghost red dots after recovery or healthy runs from a legacy peer.
func TestHeterogeneousNodesRoutineWatchStateMultiRoundConvergence(t *testing.T) {
	t.Parallel()
	nodeNew, err := NewStore(filepath.Join(t.TempDir(), "node-new.db"))
	tbMust(t, err)
	defer nodeNew.Close()

	nodePeer, err := NewStore(filepath.Join(t.TempDir(), "node-peer.db"))
	tbMust(t, err)
	defer nodePeer.Close()

	// Step 1: nodeNew records a watch error at T1.
	t1 := "2026-12-31T01:00:00.000000000Z"
	tbMust(t, nodeNew.UpsertRoutineWatchState(RoutineWatchState{
		BotID:         "ops",
		RoutineID:     "disk-watch",
		LastHash:      "err-hash-1",
		LastExitCode:  2,
		LastCheckedAt: t1,
	}))
	tbFailIf(t, nodeNew.CountRoutineErrors("ops", []string{"disk-watch"}, []string{"disk-watch"}) != 1, "expected 1 active watch error on nodeNew at T1")

	// Step 2: nodePeer recovers at T2 (exit code 0).
	t2 := "2026-12-31T01:05:00.000000000Z"
	tbMust(t, nodePeer.UpsertRoutineWatchState(RoutineWatchState{
		BotID:         "ops",
		RoutineID:     "disk-watch",
		LastHash:      "ok-hash-2",
		LastExitCode:  0,
		LastCheckedAt: t2,
	}))

	// Multi-round bidirectional delta sync (>=3 rounds).
	var newToPeerCursor, peerToNewCursor string
	for round := 1; round <= 4; round++ {
		expNew, nextNew, err := nodeNew.ExportRoutineWatchStatesSince(newToPeerCursor, 100)
		tbMust(t, err)
		resPeer, err := nodePeer.ImportSyncDelta(SyncDelta{RoutineWatchStates: expNew})
		tbMust(t, err)
		if nextNew > newToPeerCursor {
			newToPeerCursor = nextNew
		}

		expPeer, nextPeer, err := nodePeer.ExportRoutineWatchStatesSince(peerToNewCursor, 100)
		tbMust(t, err)
		resNew, err := nodeNew.ImportSyncDelta(SyncDelta{RoutineWatchStates: expPeer})
		tbMust(t, err)
		if nextPeer > peerToNewCursor {
			peerToNewCursor = nextPeer
		}

		if round == 1 {
			// nodePeer must reject older T1 error (0 applied); nodeNew must accept newer T2 recovery (1 applied).
			tbFailIf(t, resPeer.RoutineWatchStatesSynced != 0, "round 1 peer should reject stale T1 watch error, got %d", resPeer.RoutineWatchStatesSynced)
			tbFailIf(t, resNew.RoutineWatchStatesSynced != 1, "round 1 new should accept T2 recovery, got %d", resNew.RoutineWatchStatesSynced)
			// Advance opposite cursors past imported rows on round 1 as syncer does after bidirectional catchup.
			_, nextNewAfter, err := nodeNew.ExportRoutineWatchStatesSince(newToPeerCursor, 100)
			tbMust(t, err)
			if nextNewAfter > newToPeerCursor {
				newToPeerCursor = nextNewAfter
			}
			_, nextPeerAfter, err := nodePeer.ExportRoutineWatchStatesSince(peerToNewCursor, 100)
			tbMust(t, err)
			if nextPeerAfter > peerToNewCursor {
				peerToNewCursor = nextPeerAfter
			}
		} else {
			tbFailIf(t, len(expNew) != 0 || resPeer.RoutineWatchStatesSynced != 0, "round %d new->peer should be zero, got exp=%d synced=%d", round, len(expNew), resPeer.RoutineWatchStatesSynced)
			tbFailIf(t, len(expPeer) != 0 || resNew.RoutineWatchStatesSynced != 0, "round %d peer->new should be zero, got exp=%d synced=%d", round, len(expPeer), resNew.RoutineWatchStatesSynced)
		}
	}

	// Both nodes converged to exit=0 at T2, zero ghost red dots!
	wsNew, ok := nodeNew.GetRoutineWatchState("ops", "disk-watch")
	if !ok || wsNew.LastExitCode != 0 || wsNew.LastCheckedAt != t2 {
		t.Fatalf("nodeNew watch state did not converge: %+v", wsNew)
	}
	tbFailIf(t, nodeNew.CountRoutineErrors("ops", []string{"disk-watch"}, []string{"disk-watch"}) != 0, "ghost red dot remained on nodeNew after watch recovery")
	tbFailIf(t, nodePeer.CountRoutineErrors("ops", []string{"disk-watch"}, []string{"disk-watch"}) != 0, "ghost red dot remained on nodePeer")

	// Heterogeneous legacy peer case: legacy node only sends RoutineRuns (no RoutineWatchStates).
	// A strictly newer healthy run ("ok") must suppress the older watch error red dot.
	t3 := "2026-12-31T02:00:00.000000000Z"
	t4 := "2026-12-31T02:05:00.000000000Z"
	tbMust(t, nodeNew.UpsertRoutineWatchState(RoutineWatchState{
		BotID:         "ops",
		RoutineID:     "legacy-watch",
		LastHash:      "err-hash-3",
		LastExitCode:  1,
		LastCheckedAt: t3,
	}))
	tbFailIf(t, nodeNew.CountRoutineErrors("ops", []string{"legacy-watch"}, []string{"legacy-watch"}) != 1, "expected error before healthy run")

	// Simulate legacy SyncDelta JSON without routineWatchStates field at all.
	legacyJSON := `{"routineRuns":[{"id":"run_healthy_1","botId":"ops","routineId":"legacy-watch","status":"ok","startedAt":"` + t4 + `","finishedAt":"` + t4 + `"}]}`
	var legacyDelta SyncDelta
	tbMust(t, json.Unmarshal([]byte(legacyJSON), &legacyDelta))
	_, err = nodeNew.ImportSyncDelta(legacyDelta)
	tbMust(t, err)

	tbFailIf(t, nodeNew.CountRoutineErrors("ops", []string{"legacy-watch"}, []string{"legacy-watch"}) != 0, "expected newer healthy run from legacy peer to suppress stale watch ghost red dot")
	staleWatchSnapshot := RoutineWatchState{BotID: "ops", RoutineID: "legacy-watch", LastExitCode: 1, LastCheckedAt: t3}
	latestRun, _ := nodeNew.LatestRoutineRun("ops", "legacy-watch")
	tbFailIf(t, !IsWatchErrorSupersededByRun(&staleWatchSnapshot, &latestRun), "expected IsWatchErrorSupersededByRun=true")
}

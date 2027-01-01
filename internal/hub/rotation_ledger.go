package hub

import (
	"bot-hub/internal/state"
	"log"
	"strings"
	"time"
)

// ContextRotationLedger is the single writer and backfiller for context_rotation
// divider messages and context_rotations table records across all rotation/compaction paths.
type ContextRotationLedger struct {
	hub *Hub
}

func (h *Hub) rotationLedger() ContextRotationLedger {
	return ContextRotationLedger{hub: h}
}

func (l ContextRotationLedger) record(rec state.ContextRotationRecord, dividerSessionID string, dividerTurn int, dividerCreatedAt string) (state.ContextRotationRecord, state.ChatMessage) {
	h := l.hub
	if h == nil {
		return rec, state.ChatMessage{}
	}
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = state.NewContextRotationID()
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = h.now().UTC().Format(time.RFC3339Nano)
	}
	recCopy := rec
	dividerMsg := h.appendMessage(state.ChatMessage{
		BotID:     rec.BotID,
		SessionID: dividerSessionID,
		Turn:      dividerTurn,
		Role:      "context_rotation",
		From:      "system",
		Text:      "",
		Rotation:  &recCopy,
		CreatedAt: dividerCreatedAt,
	})
	rec.DividerMsgUID = dividerMsg.ID
	if h.store != nil {
		if _, err := h.store.InsertContextRotation(rec); err != nil {
			log.Printf("hub: failed to insert %s rotation for bot %s session %s: %v", rec.Reason, rec.BotID, dividerSessionID, err)
		}
	}
	return rec, dividerMsg
}

const crossHostSupersededDedupeWindow = 60 * time.Second

// RecordOrReusePreTurnColdResetRotation records a same-session cold-reset
// divider (model_switched / harness_switched / cross_host_superseded) while
// preventing duplicate cross_host_superseded dividers for the same session
// within a short window:
//   - if an uncompleted pending cross_host_superseded already exists for the
//     session, reuse its ID without appending a duplicate divider;
//   - if a cross_host_superseded already completed within crossHostSupersededDedupeWindow,
//     suppress the duplicate divider and return recorded=false.
func (l ContextRotationLedger) RecordOrReusePreTurnColdResetRotation(rec state.ContextRotationRecord, dividerSessionID string, dividerTurn int, userMsgID string, turnStart time.Time) (state.ContextRotationRecord, bool) {
	h := l.hub
	if h != nil && h.store != nil && rec.Reason == "cross_host_superseded" && strings.TrimSpace(dividerSessionID) != "" {
		now := turnStart
		if now.IsZero() {
			now = h.now()
		}
		existing, isPending, found, err := h.store.FindPendingOrRecentSameSessionRotation(rec.BotID, dividerSessionID, rec.Reason, crossHostSupersededDedupeWindow, now)
		if err == nil && found {
			if isPending {
				return existing, true
			}
			return state.ContextRotationRecord{}, false
		}
	}
	recorded, _ := l.RecordPreTurnRotation(rec, dividerSessionID, dividerTurn, userMsgID, turnStart)
	return recorded, strings.TrimSpace(recorded.ID) != ""
}

// RecordPreTurnRotation appends a pre-turn divider (anchored 1ms before userMsgID)
// and inserts the context_rotations row. Used by auto_rotate / cold_turn_compact /
// context_limit_fallback and same-session coldReset (model_switched / cross_host_superseded).
func (l ContextRotationLedger) RecordPreTurnRotation(rec state.ContextRotationRecord, dividerSessionID string, dividerTurn int, userMsgID string, turnStart time.Time) (state.ContextRotationRecord, state.ChatMessage) {
	var store *state.Store
	if l.hub != nil {
		store = l.hub.store
	}
	dividerCreatedAt := dividerTimestampBeforeUser(store, userMsgID, turnStart)
	return l.record(rec, dividerSessionID, dividerTurn, dividerCreatedAt)
}

// RecordPostTurnRotation appends a post-turn divider (anchored before any already-queued
// next user message) and inserts the context_rotations row. Used by auto_compact,
// pebble_compact, CheckpointSession, and deferred end-of-turn archive rotation.
func (l ContextRotationLedger) RecordPostTurnRotation(rec state.ContextRotationRecord, dividerSessionID string, dividerTurn int, now time.Time) (state.ContextRotationRecord, state.ChatMessage) {
	var store *state.Store
	if l.hub != nil {
		store = l.hub.store
	}
	dividerCreatedAt := postTurnDividerTimestamp(store, rec.BotID, dividerSessionID, dividerTurn, now)
	return l.record(rec, dividerSessionID, dividerTurn, dividerCreatedAt)
}

// RecordImmediateRotation appends a divider with current timestamp and inserts the
// context_rotations row. Used by immediate manual RotateSession.
func (l ContextRotationLedger) RecordImmediateRotation(rec state.ContextRotationRecord, dividerSessionID string, dividerTurn int) (state.ContextRotationRecord, state.ChatMessage) {
	return l.record(rec, dividerSessionID, dividerTurn, "")
}

// BackfillOnTurn reconciles divider messages after a non-compact turn completes.
// If CommitTurnOutcome already completed a pre-turn cross-session rotation, it publishes
// the updated divider; otherwise it queries SQLite via BackfillPendingRotationAndDivider
// (covering cross-session manual/checkpoint/pebble_compact AND same-session
// auto_compact/model_switched/cross_host_superseded, surviving Hub restarts).
func (l ContextRotationLedger) BackfillOnTurn(lane *botLane, botID, sessionID, harnessKind string, isCompactTurn, isSlashCmd bool, completedInCommit *state.ContextRotationRecord, firstStepContextTokens, actualContextTokens int, preTurnRotationID string, crossHostSuperseded bool, turnStart time.Time) {
	h := l.hub
	if h == nil || h.store == nil || sessionID == "" || isCompactTurn {
		return
	}
	if completedInCommit != nil && completedInCommit.DividerMsgUID != "" {
		if updatedMsg, ok, uErr := h.store.UpdateMessageRotation(completedInCommit.DividerMsgUID, *completedInCommit); uErr == nil && ok {
			h.publishUpdatedMessage(updatedMsg)
		}
		return
	}
	if isSlashCmd {
		return
	}
	postTok := firstStepContextTokens
	if postTok <= 0 {
		postTok = actualContextTokens
	}
	if postTok <= 0 {
		return
	}
	var (
		updatedMsg state.ChatMessage
		ok         bool
		err        error
	)
	if strings.TrimSpace(preTurnRotationID) != "" {
		updatedMsg, ok, err = h.store.BackfillRotationByIDAndDivider(preTurnRotationID, sessionID, postTok)
	}
	if !ok && err == nil {
		updatedMsg, ok, err = h.store.BackfillPendingRotationAndDividerForTurn(botID, sessionID, postTok, turnStart, crossHostSuperseded)
	}
	if err != nil || !ok {
		return
	}
	if updatedMsg.Rotation != nil && updatedMsg.Rotation.Reason == "auto_compact" {
		beforeTok := updatedMsg.Rotation.PrevContextTokens
		lowGain := beforeTok > 0 && (beforeTok-postTok)*100/beforeTok < autoCompactMinReductionPct
		compactTurn := 0
		if lane != nil {
			compactTurn = lane.compact.updateCompactBackfill(sessionID, harnessKind, postTok, lowGain)
		}
		if compactTurn == 0 && harnessKind != "" {
			if binding, hasB, bErr := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sessionID, harnessKind); bErr == nil && hasB {
				compactTurn = binding.LastCompactTurn
			}
		}
		completedAt := updatedMsg.Rotation.CompletedAt
		if completedAt == "" {
			completedAt = h.now().UTC().Format(time.RFC3339Nano)
		}
		_ = h.store.RecordHarnessCompactOutcome(state.HarnessBindingOwnerSession, sessionID, harnessKind, compactTurn, completedAt, postTok, false, lowGain)
	}
	h.publishUpdatedMessage(updatedMsg)
}

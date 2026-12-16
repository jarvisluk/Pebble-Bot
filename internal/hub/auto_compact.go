package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"log"
	"time"
)

const autoCompactCooldownNormalTurns, autoCompactCooldownDegradedTurns, autoCompactFailureBackoff, autoCompactMinGrowthTokens, autoCompactMinReductionPct = 3, 5, 10 * time.Minute, 15000, 15

func isAutoCompactSource(opts SendOptions) bool { return opts.autoCompact }
func effectiveContextWindowTokens(sc *config.SessionContextConfig, reportedWindow int) int {
	if sc != nil && sc.HasExplicitContextWindow() {
		return sc.ContextWindowTokens
	}
	def := config.DefaultSessionContextWindowTokens
	return zzPick(reportedWindow > 0 && reportedWindow < def, reportedWindow, def)
}
func (h *Hub) recordAutoCompactFailure(lane *botLane, sessionID, harnessKind string, turnCount int) {
	if lane == nil || sessionID == "" {
		return
	}
	now := h.now()
	lane.compactMu.Lock()
	lane.lastCompactSessionID, lane.lastCompactHarness, lane.lastCompactTurn = sessionID, harnessKind, turnCount
	lane.lastCompactAt = now
	lane.compactFailures++
	lane.compactMu.Unlock()
	if h.store != nil {
		_ = h.store.RecordHarnessCompactOutcome(state.HarnessBindingOwnerSession, sessionID, harnessKind, turnCount, now.UTC().Format(state.FixedWidthUTCFormat), 0, true, false)
	}
}
func (h *Hub) finishAutoCompact(lane *botLane, bot config.BotConfig, sess state.SessionRecord, target cachewindow.Target, model string, beforeTokens, afterTokens int, warmHit *bool) {
	now := h.now().UTC()
	nowStr, saved, completedAt, lowGain := now.Format(time.RFC3339Nano), 0, "", false
	if afterTokens > 0 {
		saved, completedAt = beforeTokens-afterTokens, nowStr
		zzSet(beforeTokens > 0 && (beforeTokens-afterTokens)*100/beforeTokens < autoCompactMinReductionPct, &lowGain, true)
	}
	rec := state.ContextRotationRecord{ID: state.NewContextRotationID(), BotID: bot.ID, OldSessionID: sess.ID, NewSessionID: sess.ID, Harness: target.Harness, Provider: target.Provider, Model: model, Reason: "auto_compact", PrevContextTokens: beforeTokens, ActualFirstTurnContextTokens: afterTokens, SavedTokens: saved, WarmHit: warmHit, CreatedAt: nowStr, CompletedAt: completedAt}
	recCopy := rec
	dividerMsg := h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: sess.TurnCount, Role: "context_rotation", From: "system", Text: "", Rotation: &recCopy})
	if rec.DividerMsgUID = dividerMsg.ID; h.store != nil {
		if _, err := h.store.InsertContextRotation(rec); err != nil {
			log.Printf("hub: failed to insert auto-compact rotation for bot %s session %s: %v", bot.ID, sess.ID, err)
		}
	}
	lane.compactMu.Lock()
	lane.lastCompactSessionID, lane.lastCompactHarness, lane.lastCompactTurn, lane.lastCompactAt, lane.lastCompactAfterTokens, lane.compactFailures, lane.compactLowGain = sess.ID, bot.Harness, sess.TurnCount, now, afterTokens, 0, lowGain
	if afterTokens == 0 && dividerMsg.ID != "" {
		lane.pendingCompactDividerID, lane.pendingCompactSessionID, lane.pendingCompactHarness, lane.pendingCompactBeforeTok, lane.pendingCompactRecord = dividerMsg.ID, sess.ID, bot.Harness, beforeTokens, rec
	} else {
		lane.pendingCompactDividerID, lane.pendingCompactSessionID, lane.pendingCompactHarness, lane.pendingCompactBeforeTok, lane.pendingCompactRecord = "", "", "", 0, state.ContextRotationRecord{}
	}
	lane.compactMu.Unlock()
	if h.store != nil {
		_ = h.store.RecordHarnessCompactOutcome(state.HarnessBindingOwnerSession, sess.ID, bot.Harness, sess.TurnCount, nowStr, afterTokens, false, lowGain)
	}
}
func (h *Hub) backfillPendingAutoCompact(lane *botLane, botID, sessionID, harnessKind string, firstStepContextTokens, actualContextTokens int) {
	if lane == nil || h.store == nil || sessionID == "" {
		return
	}
	postTok := 0
	if firstStepContextTokens > 0 {
		postTok = firstStepContextTokens
	} else if actualContextTokens > 0 {
		postTok = actualContextTokens
	}
	if postTok <= 0 {
		return
	}
	lane.compactMu.Lock()
	if lane.pendingCompactDividerID == "" || lane.pendingCompactSessionID != sessionID || lane.pendingCompactHarness != harnessKind {
		lane.compactMu.Unlock()
		return
	}
	divID, beforeTok, rec := lane.pendingCompactDividerID, lane.pendingCompactBeforeTok, lane.pendingCompactRecord
	lane.compactMu.Unlock()
	rec.ActualFirstTurnContextTokens, rec.SavedTokens = postTok, beforeTok-postTok
	rec.CompletedAt = h.now().UTC().Format(time.RFC3339Nano)
	updatedMsg, ok, err := h.store.CompleteContextRotationAndDivider(rec.ID, divID, rec)
	if err != nil || !ok {
		return
	}
	lowGain := beforeTok > 0 && (beforeTok-postTok)*100/beforeTok < autoCompactMinReductionPct
	var compactTurn int
	lane.compactMu.Lock()
	if lane.pendingCompactDividerID == divID {
		lane.pendingCompactDividerID, lane.pendingCompactSessionID, lane.pendingCompactHarness, lane.pendingCompactBeforeTok, lane.pendingCompactRecord, lane.lastCompactAfterTokens, lane.compactLowGain = "", "", "", 0, state.ContextRotationRecord{}, postTok, lowGain
	}
	compactTurn = lane.lastCompactTurn
	lane.compactMu.Unlock()
	_ = h.store.RecordHarnessCompactOutcome(state.HarnessBindingOwnerSession, sessionID, harnessKind, compactTurn, rec.CompletedAt, postTok, false, lowGain)
	h.broadcast(Event{Type: "message_updated", BotID: botID, Payload: updatedMsg})
}
func (h *Hub) maybeEnqueueAutoCompact(lane *botLane, bot config.BotConfig, sc *config.SessionContextConfig, sessionID, runtimeSessionID string, turnNum, actualContextTokens, reportedWindow int, doRotate, isSlashCmd bool) bool {
	if lane == nil || doRotate || isSlashCmd || sessionID == "" || runtimeSessionID == "" || h.IsDraining() || !h.HarnessSupportsCompact(bot.Harness) || actualContextTokens <= 0 {
		return false
	}
	windowTokens, thresholdPct := effectiveContextWindowTokens(sc, reportedWindow), sc.EffectiveAutoCompactThresholdPct()
	if runner, err := h.registry.Get(bot.Harness); err == nil && harness.HandlesNativeAutoCompact(runner, harness.RunOptions{Bot: bot, ContextWindowTokens: windowTokens, AutoCompactThresholdPct: thresholdPct}) {
		return false
	}
	if thresholdTokens := windowTokens * thresholdPct / 100; thresholdTokens <= 0 || actualContextTokens < thresholdTokens {
		return false
	}
	if lane.queued.Load() > 0 || lane.compacting.Load() {
		return false
	}
	now := h.now()
	if h.store != nil {
		if binding, ok, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sessionID, bot.Harness); err == nil && ok {
			if binding.LastCompactTurn > 0 || binding.LastCompactAt != "" || binding.CompactFailures > 0 || binding.CompactLowGain > 0 || binding.LastCompactAfterTokens > 0 {
				if minTurns := zzPick(binding.CompactFailures > 0 || binding.CompactLowGain > 0, autoCompactCooldownDegradedTurns, autoCompactCooldownNormalTurns); binding.LastCompactTurn > 0 && turnNum-binding.LastCompactTurn < minTurns {
					return false
				}
				if binding.CompactFailures > 0 && binding.LastCompactAt != "" {
					if lastAt, parsed := parseTimestamp(binding.LastCompactAt); parsed && now.Sub(lastAt) < autoCompactFailureBackoff {
						return false
					}
				}
				if binding.LastCompactAfterTokens > 0 && actualContextTokens < binding.LastCompactAfterTokens+autoCompactMinGrowthTokens {
					return false
				}
			}
		}
	}
	lane.compactMu.Lock()
	if lane.lastCompactSessionID == sessionID && lane.lastCompactHarness == bot.Harness {
		if minTurns := zzPick(lane.compactFailures > 0 || lane.compactLowGain, autoCompactCooldownDegradedTurns, autoCompactCooldownNormalTurns); turnNum-lane.lastCompactTurn < minTurns {
			lane.compactMu.Unlock()
			return false
		}
		if lane.compactFailures > 0 && !lane.lastCompactAt.IsZero() && now.Sub(lane.lastCompactAt) < autoCompactFailureBackoff {
			lane.compactMu.Unlock()
			return false
		}
		if lane.lastCompactAfterTokens > 0 && actualContextTokens < lane.lastCompactAfterTokens+autoCompactMinGrowthTokens {
			lane.compactMu.Unlock()
			return false
		}
	}
	lane.compactMu.Unlock()
	if !lane.autoCompactQueued.CompareAndSwap(false, true) {
		return false
	}
	baseCtx := h.bgCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	job := turnJob{ctx: baseCtx, prompt: "/compact", opts: SendOptions{Source: "auto_compact", autoCompact: true}, queuedSessionID: sessionID, queuedHarness: bot.Harness, autoCompactBeforeTokens: actualContextTokens, respCh: make(chan turnResponse, 1)}
	lane.enqueueMu.Lock()
	if lane.stopping {
		lane.enqueueMu.Unlock()
		lane.autoCompactQueued.Store(false)
		return false
	}
	lane.queueMu.Lock()
	lane.nextMemSeq++
	lane.pushQueuedLocked(&queuedBotJob{id: -lane.nextMemSeq, priority: state.DeliveryPriorityMaintenance, mode: state.DeliveryModeQueue, createdAt: now.UTC().Format(time.RFC3339Nano), msgPersisted: true, job: job})
	lane.queueMu.Unlock()
	lane.enqueueMu.Unlock()
	lane.signalWake()
	return true
}

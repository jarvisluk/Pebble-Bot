package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"log"
	"strings"
	"time"
)

const autoCompactCooldownNormalTurns, autoCompactCooldownDegradedTurns, autoCompactFailureBackoff, autoCompactMinGrowthTokens, autoCompactMinReductionPct = 3, 5, 10 * time.Minute, 15000, 15

type hubTimer interface {
	Stop() bool
}

func (h *Hub) setAfterFunc(fn func(d time.Duration, cb func()) hubTimer) {
	if h == nil {
		return
	}
	if fn == nil {
		h.afterFunc.Store(nil)
		return
	}
	h.afterFunc.Store(&fn)
}

func (h *Hub) startTimer(d time.Duration, cb func()) hubTimer {
	if h != nil {
		if fn := h.afterFunc.Load(); fn != nil && *fn != nil {
			return (*fn)(d, cb)
		}
	}
	return time.AfterFunc(d, cb)
}

func (h *Hub) isHubClosed() bool {
	if h == nil {
		return true
	}
	h.closeMu.Lock()
	closed := h.closed
	h.closeMu.Unlock()
	return closed
}

func isPreExpiryWarmEligibleTarget(target cachewindow.Target, resolved cachewindow.ResolvedTTL) bool {
	if resolved.TTLSec <= 0 {
		return false
	}
	if cachewindow.HasDeterministicTTL(target) {
		return true
	}
	return resolved.Source == cachewindow.TTLSourceResponse1h && resolved.CacheMode == cachewindow.CacheModeExplicit
}

func sessionMatchesTargetForTTL(sess state.SessionRecord, botHarness string, target cachewindow.Target) bool {
	if strings.TrimSpace(sess.Harness) == "" || !strings.EqualFold(strings.TrimSpace(sess.Harness), strings.TrimSpace(botHarness)) {
		return false
	}
	sessTarget := cachewindow.NormalizeTarget(sess.Harness, sess.Provider, sess.Model, "")
	return sessTarget.Key() == target.Key()
}

// preExpiryWarmSettingsCancelReason is a deprecated no-op retained for callers
// outside auto_compact.go after removing pre_expiry_warm_compact timers.
func preExpiryWarmSettingsCancelReason(_, _ *config.SessionContextConfig, _ string) string {
	return ""
}

func isAutoCompactSource(opts SendOptions) bool { return opts.autoCompact }
func effectiveContextWindowTokens(sc *config.SessionContextConfig, reportedWindow int) int {
	return effectiveContextWindowTokensForModel(sc, "", reportedWindow)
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
// postTurnDividerTimestamp computes the CreatedAt timestamp for a post-turn
// context_rotation divider message. If a subsequent user message was already
// queued/appended while the compacted turn was running (so its timestamp is <= now),
// the divider is anchored 1ms before the earliest such queued user message so it
// renders above that next user turn instead of below it.
func postTurnDividerTimestamp(store *state.Store, botID, sessionID string, completedTurn int, now time.Time) string {
	nowUTC := now.UTC()
	nowStr := nowUTC.Format(state.FixedWidthUTCFormat)
	if store == nil || botID == "" {
		return nowStr
	}
	recent, err := store.RecentContextMessages(botID, 20)
	if err != nil || len(recent) == 0 {
		return nowStr
	}
	var lastCompletedTS time.Time
	hasLastCompleted := false
	for _, m := range recent {
		if sessionID != "" && m.SessionID == sessionID && (completedTurn <= 0 || m.Turn == completedTurn) {
			if m.Role == "assistant" || m.Role == "agent_reply" {
				if ts, ok := parseHubMsgTime(m.CreatedAt); ok && (!hasLastCompleted || ts.After(lastCompletedTS)) {
					lastCompletedTS = ts
					hasLastCompleted = true
				}
			}
		}
	}
	var earliestNext time.Time
	hasNext := false
	for _, m := range recent {
		if m.Role != "user" {
			continue
		}
		mTime, ok := parseHubMsgTime(m.CreatedAt)
		if !ok || mTime.After(nowUTC) {
			continue
		}
		isQueuedAfter := false
		if sessionID != "" && m.SessionID == sessionID && completedTurn > 0 && m.Turn > completedTurn {
			isQueuedAfter = true
		} else if (m.SessionID == "" || (m.SessionID == sessionID && m.Turn == 0)) && (!hasLastCompleted || !mTime.Before(lastCompletedTS)) {
			isQueuedAfter = true
		} else if hasLastCompleted && sessionID != "" && m.SessionID != sessionID && mTime.After(lastCompletedTS) {
			isQueuedAfter = true
		}
		if isQueuedAfter && (!hasNext || mTime.Before(earliestNext)) {
			earliestNext = mTime
			hasNext = true
		}
	}
	if !hasNext {
		return nowStr
	}
	candidate := earliestNext.Add(-time.Millisecond)
	if hasLastCompleted && candidate.Before(lastCompletedTS) {
		// If queued user message shares the exact millisecond of lastCompletedTS,
		// prefer staying strictly before earliestNext so ordering remains correct.
		if earliestNext.After(lastCompletedTS) {
			candidate = lastCompletedTS
		}
	}
	return candidate.UTC().Format(state.FixedWidthUTCFormat)
}

func parseHubMsgTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC(), true
	}
	if t, err := time.Parse(state.FixedWidthUTCFormat, raw); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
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
	dividerCreatedAt := postTurnDividerTimestamp(h.store, bot.ID, sess.ID, sess.TurnCount, now)
	dividerMsg := h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: sess.TurnCount, Role: "context_rotation", From: "system", Text: "", Rotation: &recCopy, CreatedAt: dividerCreatedAt})
	if rec.DividerMsgUID = dividerMsg.ID; h.store != nil {
		if dividerMsg.ID != "" {
			if updated, ok, err := h.store.UpdateMessageRotation(dividerMsg.ID, rec); err == nil && ok {
				h.publishUpdatedMessage(updated)
			}
		}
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
	h.publishUpdatedMessage(updatedMsg)
}
func (h *Hub) autoCompactCooldownBlocked(lane *botLane, sessionID, harnessKind string, turnNum, actualContextTokens int, now time.Time) bool {
	if h.store != nil {
		if binding, ok, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sessionID, harnessKind); err == nil && ok {
			if binding.LastCompactTurn > 0 || binding.LastCompactAt != "" || binding.CompactFailures > 0 || binding.CompactLowGain > 0 || binding.LastCompactAfterTokens > 0 {
				if minTurns := zzPick(binding.CompactFailures > 0 || binding.CompactLowGain > 0, autoCompactCooldownDegradedTurns, autoCompactCooldownNormalTurns); binding.LastCompactTurn > 0 && turnNum-binding.LastCompactTurn < minTurns {
					return true
				}
				if binding.CompactFailures > 0 && binding.LastCompactAt != "" {
					if lastAt, parsed := parseTimestamp(binding.LastCompactAt); parsed && now.Sub(lastAt) < autoCompactFailureBackoff {
						return true
					}
				}
				if binding.LastCompactAfterTokens > 0 && actualContextTokens < binding.LastCompactAfterTokens+autoCompactMinGrowthTokens {
					return true
				}
			}
		}
	}
	lane.compactMu.Lock()
	defer lane.compactMu.Unlock()
	if lane.lastCompactSessionID == sessionID && lane.lastCompactHarness == harnessKind {
		if minTurns := zzPick(lane.compactFailures > 0 || lane.compactLowGain, autoCompactCooldownDegradedTurns, autoCompactCooldownNormalTurns); turnNum-lane.lastCompactTurn < minTurns {
			return true
		}
		if lane.compactFailures > 0 && !lane.lastCompactAt.IsZero() && now.Sub(lane.lastCompactAt) < autoCompactFailureBackoff {
			return true
		}
		if lane.lastCompactAfterTokens > 0 && actualContextTokens < lane.lastCompactAfterTokens+autoCompactMinGrowthTokens {
			return true
		}
	}
	return false
}

func (h *Hub) enqueueAutoCompactJob(lane *botLane, sessionID, harnessKind string, beforeTokens int, deadline time.Time, requireIdle bool, expectedTurnCount int) bool {
	if lane == nil || sessionID == "" || harnessKind == "" {
		return false
	}
	if !lane.autoCompactQueued.CompareAndSwap(false, true) {
		return false
	}
	baseCtx := h.bgCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	now := h.now()
	job := turnJob{
		ctx:                     baseCtx,
		prompt:                  "/compact",
		opts:                    SendOptions{Source: "auto_compact", autoCompact: true},
		queuedSessionID:         sessionID,
		queuedHarness:           harnessKind,
		autoCompactBeforeTokens: beforeTokens,
		autoCompactDeadline:     deadline,
		autoCompactExpectedTurn: expectedTurnCount,
		respCh:                  make(chan turnResponse, 1),
	}
	lane.enqueueMu.Lock()
	if lane.stopping {
		lane.enqueueMu.Unlock()
		lane.autoCompactQueued.Store(false)
		return false
	}
	lane.queueMu.Lock()
	if requireIdle && (lane.busy.Load() || lane.compacting.Load() || len(lane.pendingJobs) > 0 || lane.queued.Load() > 0 || lane.queuedUser.Load() > 0 || (!deadline.IsZero() && !h.now().Before(deadline))) {
		lane.queueMu.Unlock()
		lane.enqueueMu.Unlock()
		lane.autoCompactQueued.Store(false)
		return false
	}
	lane.nextMemSeq++
	lane.pushQueuedLocked(&queuedBotJob{id: -lane.nextMemSeq, priority: state.DeliveryPriorityMaintenance, mode: state.DeliveryModeQueue, createdAt: now.UTC().Format(time.RFC3339Nano), msgPersisted: true, job: job})
	lane.queueMu.Unlock()
	lane.enqueueMu.Unlock()
	lane.signalWake()
	return true
}

func (h *Hub) maybeEnqueueAutoCompact(lane *botLane, bot config.BotConfig, sc *config.SessionContextConfig, sessionID, runtimeSessionID string, turnNum, actualContextTokens, reportedWindow int, doRotate, isSlashCmd bool) bool {
	if lane == nil || doRotate || isSlashCmd || sessionID == "" || runtimeSessionID == "" || h.IsDraining() || h.shouldSuppressNativeAutoCompact(sc) || !h.HarnessSupportsCompact(bot.Harness) || actualContextTokens <= 0 {
		return false
	}
	windowTokens, thresholdPct := effectiveContextWindowTokensForModel(sc, bot.Model, reportedWindow), sc.EffectiveAutoCompactThresholdPct()
	if runner, err := h.registry.Get(bot.Harness); err == nil && harness.HandlesNativeAutoCompact(runner, harness.RunOptions{Bot: bot, ContextWindowTokens: windowTokens, AutoCompactThresholdPct: thresholdPct}) {
		return false
	}
	if thresholdTokens := effectiveAutoCompactThresholdTokens(windowTokens, thresholdPct, bot.Model); thresholdTokens <= 0 || actualContextTokens < thresholdTokens {
		return false
	}
	if lane.queued.Load() > 0 || lane.compacting.Load() {
		return false
	}
	if h.autoCompactCooldownBlocked(lane, sessionID, bot.Harness, turnNum, actualContextTokens, h.now()) {
		return false
	}
	return h.enqueueAutoCompactJob(lane, sessionID, bot.Harness, actualContextTokens, time.Time{}, false, 0)
}

// rearmPreExpiryWarmForSession and restorePreExpiryWarmTimers are deprecated no-ops
// retained for callers outside auto_compact.go after removing pre_expiry_warm_compact timers.
func (h *Hub) rearmPreExpiryWarmForSession(_ *botLane, _ config.BotConfig, _ string, _ uint64) bool {
	return false
}

func (h *Hub) restorePreExpiryWarmTimers() {}

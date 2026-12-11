package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"log"
	"time"
)

const (
	autoCompactCooldownNormalTurns   = 3
	autoCompactCooldownDegradedTurns = 5
	autoCompactFailureBackoff        = 10 * time.Minute
	autoCompactMinGrowthTokens       = 15000
	autoCompactMinReductionPct       = 15
)

func isAutoCompactSource(opts SendOptions) bool {
	return opts.autoCompact
}

// effectiveContextWindowTokens resolves the working context window ceiling for
// fill-level display and auto-compact threshold calculation.
// Explicit user config always wins; otherwise defaults to 300K, capped downward
// if the harness/ACP reports a smaller hard model limit (e.g. 200K).
func effectiveContextWindowTokens(sc *config.SessionContextConfig, reportedWindow int) int {
	if sc != nil && sc.HasExplicitContextWindow() {
		return sc.ContextWindowTokens
	}
	def := config.DefaultSessionContextWindowTokens
	if reportedWindow > 0 && reportedWindow < def {
		return reportedWindow
	}
	return def
}

func (h *Hub) recordAutoCompactFailure(lane *botLane, sessionID, harnessKind string, turnCount int) {
	if lane == nil || sessionID == "" {
		return
	}
	lane.compactMu.Lock()
	defer lane.compactMu.Unlock()
	lane.lastCompactSessionID = sessionID
	lane.lastCompactHarness = harnessKind
	lane.lastCompactTurn = turnCount
	lane.lastCompactAt = h.now()
	lane.compactFailures++
}

func (h *Hub) finishAutoCompact(
	lane *botLane,
	bot config.BotConfig,
	sess state.SessionRecord,
	target cachewindow.Target,
	model string,
	beforeTokens int,
	afterTokens int,
) {
	now := h.now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	saved := 0
	completedAt := ""
	lowGain := false
	if afterTokens > 0 {
		saved = beforeTokens - afterTokens
		completedAt = nowStr
		if beforeTokens > 0 && (beforeTokens-afterTokens)*100/beforeTokens < autoCompactMinReductionPct {
			lowGain = true
		}
	}

	rec := state.ContextRotationRecord{
		ID:                           state.NewContextRotationID(),
		BotID:                        bot.ID,
		OldSessionID:                 sess.ID,
		NewSessionID:                 sess.ID,
		Harness:                      target.Harness,
		Provider:                     target.Provider,
		Model:                        model,
		Reason:                       "auto_compact",
		PrevContextTokens:            beforeTokens,
		ActualFirstTurnContextTokens: afterTokens,
		SavedTokens:                  saved,
		CreatedAt:                    nowStr,
		CompletedAt:                  completedAt,
	}
	recCopy := rec
	dividerMsg := h.appendMessage(state.ChatMessage{
		BotID:     bot.ID,
		SessionID: sess.ID,
		Turn:      sess.TurnCount,
		Role:      "context_rotation",
		From:      "system",
		Text:      "",
		Rotation:  &recCopy,
	})
	rec.DividerMsgUID = dividerMsg.ID
	if h.store != nil {
		if _, err := h.store.InsertContextRotation(rec); err != nil {
			log.Printf("hub: failed to insert auto-compact rotation for bot %s session %s: %v", bot.ID, sess.ID, err)
		}
	}

	lane.compactMu.Lock()
	defer lane.compactMu.Unlock()
	lane.lastCompactSessionID = sess.ID
	lane.lastCompactHarness = bot.Harness
	lane.lastCompactTurn = sess.TurnCount
	lane.lastCompactAt = now
	lane.lastCompactAfterTokens = afterTokens
	lane.compactFailures = 0
	lane.compactLowGain = lowGain
	if afterTokens == 0 && dividerMsg.ID != "" {
		lane.pendingCompactDividerID = dividerMsg.ID
		lane.pendingCompactSessionID = sess.ID
		lane.pendingCompactHarness = bot.Harness
		lane.pendingCompactBeforeTok = beforeTokens
		lane.pendingCompactRecord = rec
	} else {
		lane.pendingCompactDividerID = ""
		lane.pendingCompactSessionID = ""
		lane.pendingCompactHarness = ""
		lane.pendingCompactBeforeTok = 0
		lane.pendingCompactRecord = state.ContextRotationRecord{}
	}
}

func (h *Hub) backfillPendingAutoCompact(
	lane *botLane,
	botID string,
	sessionID string,
	harnessKind string,
	firstExact bool,
	firstTotal int,
	actualContextTokens int,
) {
	if lane == nil || h.store == nil || sessionID == "" {
		return
	}
	postTok := 0
	if firstExact && firstTotal > 0 {
		postTok = firstTotal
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
	divID := lane.pendingCompactDividerID
	beforeTok := lane.pendingCompactBeforeTok
	rec := lane.pendingCompactRecord
	lane.compactMu.Unlock()

	rec.ActualFirstTurnContextTokens = postTok
	rec.SavedTokens = beforeTok - postTok
	rec.CompletedAt = h.now().UTC().Format(time.RFC3339Nano)
	updatedMsg, ok, err := h.store.CompleteContextRotationAndDivider(rec.ID, divID, rec)
	if err != nil || !ok {
		return
	}

	lane.compactMu.Lock()
	if lane.pendingCompactDividerID == divID {
		lane.pendingCompactDividerID = ""
		lane.pendingCompactSessionID = ""
		lane.pendingCompactHarness = ""
		lane.pendingCompactBeforeTok = 0
		lane.pendingCompactRecord = state.ContextRotationRecord{}
		lane.lastCompactAfterTokens = postTok
		if beforeTok > 0 && (beforeTok-postTok)*100/beforeTok < autoCompactMinReductionPct {
			lane.compactLowGain = true
		} else {
			lane.compactLowGain = false
		}
	}
	lane.compactMu.Unlock()

	h.broadcast(Event{
		Type:    "message_updated",
		BotID:   botID,
		Payload: updatedMsg,
	})
}

func (h *Hub) maybeEnqueueAutoCompact(
	lane *botLane,
	bot config.BotConfig,
	sc *config.SessionContextConfig,
	sessionID string,
	runtimeSessionID string,
	turnNum int,
	actualContextTokens int,
	reportedWindow int,
	doRotate bool,
	isSlashCmd bool,
) bool {
	if lane == nil || doRotate || isSlashCmd || sessionID == "" || runtimeSessionID == "" || h.IsDraining() {
		return false
	}
	if !h.HarnessSupportsCompact(bot.Harness) || !sc.ShouldAutoCompactHarness(bot.Harness) {
		return false
	}
	if actualContextTokens <= 0 {
		return false
	}
	windowTokens := effectiveContextWindowTokens(sc, reportedWindow)
	thresholdPct := sc.EffectiveAutoCompactThresholdPct()
	thresholdTokens := windowTokens * thresholdPct / 100
	if thresholdTokens <= 0 || actualContextTokens < thresholdTokens {
		return false
	}
	// Never cut in front of user-queued messages or double-queue.
	if lane.queued.Load() > 0 || lane.compacting.Load() {
		return false
	}

	now := h.now()
	lane.compactMu.Lock()
	if lane.lastCompactSessionID == sessionID && lane.lastCompactHarness == bot.Harness {
		minTurns := autoCompactCooldownNormalTurns
		if lane.compactFailures > 0 || lane.compactLowGain {
			minTurns = autoCompactCooldownDegradedTurns
		}
		if turnNum-lane.lastCompactTurn < minTurns {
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
	job := turnJob{
		ctx:                     baseCtx,
		prompt:                  "/compact",
		opts:                    SendOptions{Source: "auto_compact", autoCompact: true},
		queuedSessionID:         sessionID,
		queuedHarness:           bot.Harness,
		autoCompactBeforeTokens: actualContextTokens,
		respCh:                  make(chan turnResponse, 1),
	}

	lane.queued.Add(1)
	select {
	case <-lane.stopCh:
		lane.queued.Add(-1)
		lane.autoCompactQueued.Store(false)
		return false
	case lane.ch <- job:
		return true
	default:
		lane.queued.Add(-1)
		lane.autoCompactQueued.Store(false)
		return false
	}
}

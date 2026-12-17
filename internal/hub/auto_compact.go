package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"log"
	"strconv"
	"strings"
	"time"
)

const autoCompactCooldownNormalTurns, autoCompactCooldownDegradedTurns, autoCompactFailureBackoff, autoCompactMinGrowthTokens, autoCompactMinReductionPct = 3, 5, 10 * time.Minute, 15000, 15
const preExpiryWarmMaxLead = 120 * time.Second
const (
	preExpiryWarmBusyRetryDelay   = 15 * time.Second
	preExpiryWarmBusyRetryMinLeft = 15 * time.Second
	preExpiryWarmBusyRetryMargin  = 10 * time.Second
)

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

func preExpiryWarmLeadWindow(effectiveTTL time.Duration) time.Duration {
	if effectiveTTL <= 0 {
		return 0
	}
	lead := effectiveTTL / 4
	if lead > preExpiryWarmMaxLead {
		lead = preExpiryWarmMaxLead
	}
	return lead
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

func preExpiryWarmSettingsCancelReason(prevSC, nextSC *config.SessionContextConfig, harnessKind string) string {
	if !nextSC.IsPreExpiryWarmCompact() {
		return "settings_disabled"
	}
	if prevSC == nil {
		return ""
	}
	if prevSC.EffectiveFallbackTTLSec() != nextSC.EffectiveFallbackTTLSec() ||
		prevSC.EffectiveManualTTLForHarness(harnessKind) != nextSC.EffectiveManualTTLForHarness(harnessKind) {
		return "settings_ttl_changed"
	}
	if prevSC.EffectiveMinRotateTokens() != nextSC.EffectiveMinRotateTokens() {
		return "settings_min_tokens_changed"
	}
	return ""
}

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
	if h.autoCompactCooldownBlocked(lane, sessionID, bot.Harness, turnNum, actualContextTokens, h.now()) {
		return false
	}
	return h.enqueueAutoCompactJob(lane, sessionID, bot.Harness, actualContextTokens, time.Time{}, false, 0)
}

type preExpiryWarmSpec struct {
	botID         string
	sessionID     string
	runtimeID     string
	harness       string
	model         string
	turnCount     int
	contextTokens int
	sessionGen    uint64
	expiresAt     time.Time
}

func (h *Hub) maybeArmPreExpiryWarmCompact(lane *botLane, bot config.BotConfig, sc *config.SessionContextConfig, sessionID, runtimeSessionID string, target cachewindow.Target, turnNum, actualContextTokens int, cacheTouchAt string, sessionTTL int, sessionGen uint64, doRotate, isSlashCmd, isCompactTurn bool) bool {
	if lane == nil || doRotate || isSlashCmd || isCompactTurn || sessionID == "" || runtimeSessionID == "" || h.isHubClosed() || h.IsDraining() {
		return false
	}
	if !sc.IsPreExpiryWarmCompact() || h.shouldSuppressNativeAutoCompact(sc) || !h.HarnessSupportsCompact(bot.Harness) {
		return false
	}
	if minTokens := sc.EffectiveMinRotateTokens(); actualContextTokens <= 0 || actualContextTokens < minTokens {
		return false
	}
	lastTouch, ok := parseTimestamp(cacheTouchAt)
	if !ok {
		return false
	}
	var prof cachewindow.Profile
	if h.store != nil {
		if sp, found, err := h.store.GetCacheWindowProfile(target.Key()); err == nil && found {
			prof = stateProfileToCacheWindow(sp)
		}
	}
	resolved := cachewindow.ResolveTTL(cachewindow.ResolveTTLInput{
		Target:             target,
		Profile:            prof,
		SessionCacheTTLSec: sessionTTL,
		ManualTTLSec:       sc.EffectiveManualTTLForHarness(bot.Harness),
		FallbackTTLSec:     sc.EffectiveFallbackTTLSec(),
	})
	if !isPreExpiryWarmEligibleTarget(target, resolved) {
		h.logCacheDiag("info", "pre_expiry_warm_skipped", map[string]string{
			"bot":     bot.ID,
			"session": sessionID,
			"harness": bot.Harness,
			"reason":  "non_deterministic_ttl",
		})
		return false
	}
	effectiveTTL := time.Duration(resolved.TTLSec) * time.Second
	lead := preExpiryWarmLeadWindow(effectiveTTL)
	expiresAt := lastTouch.Add(effectiveTTL)
	fireAt := expiresAt.Add(-lead)
	now := h.now()
	if !now.Before(expiresAt) {
		h.logCacheDiag("warn", "pre_expiry_warm_skipped", map[string]string{
			"bot":     bot.ID,
			"session": sessionID,
			"harness": bot.Harness,
			"reason":  "ttl_missed",
		})
		return false
	}
	if lane.queued.Load() > 0 || lane.compacting.Load() || lane.autoCompactQueued.Load() {
		h.logCacheDiag("info", "pre_expiry_warm_skipped", map[string]string{
			"bot":     bot.ID,
			"session": sessionID,
			"harness": bot.Harness,
			"reason":  "lane_busy",
		})
		return false
	}
	if h.autoCompactCooldownBlocked(lane, sessionID, bot.Harness, turnNum, actualContextTokens, now) {
		h.logCacheDiag("info", "pre_expiry_warm_skipped", map[string]string{
			"bot":     bot.ID,
			"session": sessionID,
			"harness": bot.Harness,
			"reason":  "cooldown",
		})
		return false
	}
	lane.enqueueMu.Lock()
	stopping := lane.stopping
	lane.enqueueMu.Unlock()
	if stopping || lane.sessionGen.Load() != sessionGen {
		return false
	}
	delay := fireAt.Sub(now)
	if delay < 0 {
		delay = 0
	}
	spec := preExpiryWarmSpec{
		botID:         bot.ID,
		sessionID:     sessionID,
		runtimeID:     runtimeSessionID,
		harness:       bot.Harness,
		model:         bot.Model,
		turnCount:     turnNum,
		contextTokens: actualContextTokens,
		sessionGen:    sessionGen,
		expiresAt:     expiresAt,
	}
	lane.preExpiryMu.Lock()
	lane.preExpirySeq++
	seq := lane.preExpirySeq
	prev := lane.preExpiryTimer
	lane.preExpiryTimer = nil
	lane.preExpirySessionID = ""
	lane.preExpiryMu.Unlock()
	if prev != nil {
		prev.Stop()
	}
	timer := h.startTimer(delay, func() {
		h.firePreExpiryWarmCompact(lane, spec, seq)
	})
	lane.preExpiryMu.Lock()
	if lane.preExpirySeq == seq && !h.isHubClosed() {
		lane.preExpiryTimer = timer
		lane.preExpirySessionID = sessionID
		lane.preExpiryMu.Unlock()
		h.logCacheDiag("info", "pre_expiry_warm_armed", map[string]string{
			"bot":            bot.ID,
			"session":        sessionID,
			"harness":        bot.Harness,
			"model":          bot.Model,
			"ttl_sec":        strconv.Itoa(resolved.TTLSec),
			"lead_sec":       strconv.Itoa(int(lead.Seconds())),
			"fire_in_sec":    strconv.Itoa(int(delay.Seconds())),
			"context_tokens": strconv.Itoa(actualContextTokens),
		})
		return true
	}
	lane.preExpiryMu.Unlock()
	if timer != nil {
		timer.Stop()
	}
	return false
}

func (h *Hub) firePreExpiryWarmCompact(lane *botLane, spec preExpiryWarmSpec, seq uint64) {
	if h == nil || lane == nil {
		return
	}
	lane.preExpiryMu.Lock()
	if lane.preExpirySeq != seq {
		lane.preExpiryMu.Unlock()
		return
	}
	lane.preExpirySeq++
	lane.preExpiryTimer = nil
	lane.preExpirySessionID = ""
	lane.preExpiryMu.Unlock()
	logSkip := func(level, reason string) {
		h.logCacheDiag(level, "pre_expiry_warm_skipped", map[string]string{
			"bot":     spec.botID,
			"session": spec.sessionID,
			"harness": spec.harness,
			"reason":  reason,
		})
	}
	if h.isHubClosed() || h.IsDraining() {
		return
	}
	if lane.busy.Load() || lane.compacting.Load() || lane.queued.Load() > 0 || lane.queuedUser.Load() > 0 || lane.autoCompactQueued.Load() {
		h.schedulePreExpiryWarmBusyRetry(lane, spec)
		logSkip("info", "lane_busy")
		return
	}
	if lane.sessionGen.Load() != spec.sessionGen {
		logSkip("info", "session_changed")
		return
	}
	if h.hasActiveBotSubtasks(spec.botID) {
		h.schedulePreExpiryWarmBusyRetry(lane, spec)
		logSkip("info", "lane_busy")
		return
	}
	h.lanesMu.RLock()
	curLane := h.lanes[spec.botID]
	var bot config.BotConfig
	var sc *config.SessionContextConfig
	if curLane == lane {
		bot = lane.bot
		sc = bot.EffectiveSessionContext(h.cfg)
	}
	h.lanesMu.RUnlock()
	if curLane != lane || bot.Harness != spec.harness || strings.TrimSpace(bot.Model) != strings.TrimSpace(spec.model) {
		logSkip("info", "session_changed")
		return
	}
	if !sc.IsPreExpiryWarmCompact() || !h.HarnessSupportsCompact(bot.Harness) || h.shouldSuppressNativeAutoCompact(sc) {
		logSkip("info", "disabled")
		return
	}
	if h.store == nil {
		return
	}
	sess, ok := h.store.Get(bot.ID)
	if !ok || sess.ID != spec.sessionID || sess.Status != "active" || sess.TurnCount != spec.turnCount {
		logSkip("info", "session_changed")
		return
	}
	binding, hasBinding, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness)
	runtimeID := strings.TrimSpace(sess.RuntimeSessionID)
	if hasBinding && strings.TrimSpace(binding.RuntimeSessionID) != "" {
		runtimeID = strings.TrimSpace(binding.RuntimeSessionID)
	}
	if runtimeID == "" {
		logSkip("info", "session_changed")
		return
	}
	touchRaw := ""
	if hasBinding && strings.TrimSpace(binding.LastCacheTouchAt) != "" {
		touchRaw = strings.TrimSpace(binding.LastCacheTouchAt)
	}
	if touchRaw == "" {
		touchRaw = strings.TrimSpace(sess.LastCacheTouchAt)
	}
	if touchRaw == "" {
		return
	}
	lastTouch, ok := parseTimestamp(touchRaw)
	if !ok {
		return
	}
	liveCtxTokens := sess.LastContextTokens
	if liveCtxTokens <= 0 && hasBinding {
		liveCtxTokens = binding.LastContextTokens
	}
	if liveCtxTokens <= 0 || liveCtxTokens < sc.EffectiveMinRotateTokens() {
		logSkip("info", "below_min_tokens")
		return
	}
	provider := sess.Provider
	if hasBinding && strings.TrimSpace(binding.LastProvider) != "" {
		provider = binding.LastProvider
	}
	liveModel := sess.Model
	if hasBinding && strings.TrimSpace(binding.LastModel) != "" {
		liveModel = binding.LastModel
	}
	liveTarget := cachewindow.NormalizeTarget(bot.Harness, provider, liveModel, bot.Model)
	sessionTTL := 0
	if hasBinding && binding.LastCacheTTLSec > 0 {
		sessionTTL = binding.LastCacheTTLSec
	}
	if sessionMatchesTargetForTTL(sess, bot.Harness, liveTarget) && sess.LastCacheTTLSec > sessionTTL {
		sessionTTL = sess.LastCacheTTLSec
	}
	var prof cachewindow.Profile
	if sp, found, err := h.store.GetCacheWindowProfile(liveTarget.Key()); err == nil && found {
		prof = stateProfileToCacheWindow(sp)
	}
	resolved := cachewindow.ResolveTTL(cachewindow.ResolveTTLInput{
		Target:             liveTarget,
		Profile:            prof,
		SessionCacheTTLSec: sessionTTL,
		ManualTTLSec:       sc.EffectiveManualTTLForHarness(bot.Harness),
		FallbackTTLSec:     sc.EffectiveFallbackTTLSec(),
	})
	if !isPreExpiryWarmEligibleTarget(liveTarget, resolved) {
		logSkip("info", "non_deterministic_ttl")
		return
	}
	effectiveTTL := time.Duration(resolved.TTLSec) * time.Second
	lead := preExpiryWarmLeadWindow(effectiveTTL)
	expiresAt := lastTouch.Add(effectiveTTL)
	fireAt := expiresAt.Add(-lead)
	now := h.now()
	if !now.Before(expiresAt) {
		logSkip("warn", "ttl_missed")
		return
	}
	if now.Before(fireAt) {
		rearmed := h.maybeArmPreExpiryWarmCompact(lane, bot, sc, sess.ID, runtimeID, liveTarget, sess.TurnCount, liveCtxTokens, touchRaw, sessionTTL, spec.sessionGen, false, false, false)
		h.logCacheDiag("info", "pre_expiry_warm_skipped", map[string]string{
			"bot":     spec.botID,
			"session": spec.sessionID,
			"harness": spec.harness,
			"reason":  "early_fire_rearmed",
			"rearmed": strconv.FormatBool(rearmed),
		})
		return
	}
	if h.autoCompactCooldownBlocked(lane, sess.ID, bot.Harness, sess.TurnCount, liveCtxTokens, now) {
		logSkip("info", "cooldown")
		return
	}
	if h.enqueueAutoCompactJob(lane, sess.ID, bot.Harness, liveCtxTokens, expiresAt, true, sess.TurnCount) {
		h.logCacheDiag("info", "pre_expiry_warm_fired", map[string]string{
			"bot":           bot.ID,
			"session":       sess.ID,
			"harness":       bot.Harness,
			"before_tokens": strconv.Itoa(liveCtxTokens),
		})
	} else {
		if !h.now().Before(expiresAt) {
			logSkip("warn", "ttl_missed")
		} else {
			spec.expiresAt = expiresAt
			h.schedulePreExpiryWarmBusyRetry(lane, spec)
			logSkip("info", "lane_busy")
		}
	}
}

func (h *Hub) schedulePreExpiryWarmBusyRetry(lane *botLane, spec preExpiryWarmSpec) bool {
	if h == nil || lane == nil || spec.expiresAt.IsZero() || h.isHubClosed() || h.IsDraining() {
		return false
	}
	if lane.sessionGen.Load() != spec.sessionGen {
		return false
	}
	remaining := spec.expiresAt.Sub(h.now())
	if remaining <= preExpiryWarmBusyRetryMinLeft {
		return false
	}
	retryDelay := preExpiryWarmBusyRetryDelay
	if maxDelay := remaining - preExpiryWarmBusyRetryMargin; retryDelay > maxDelay {
		retryDelay = maxDelay
	}
	if retryDelay < 0 {
		retryDelay = 0
	}
	lane.enqueueMu.Lock()
	stopping := lane.stopping
	lane.enqueueMu.Unlock()
	if stopping || lane.sessionGen.Load() != spec.sessionGen {
		return false
	}
	lane.preExpiryMu.Lock()
	if lane.preExpiryTimer != nil {
		lane.preExpiryMu.Unlock()
		return false
	}
	lane.preExpirySeq++
	retrySeq := lane.preExpirySeq
	lane.preExpiryMu.Unlock()
	timer := h.startTimer(retryDelay, func() {
		h.firePreExpiryWarmCompact(lane, spec, retrySeq)
	})
	lane.preExpiryMu.Lock()
	if lane.preExpirySeq == retrySeq && !h.isHubClosed() && lane.sessionGen.Load() == spec.sessionGen {
		lane.preExpiryTimer = timer
		lane.preExpirySessionID = spec.sessionID
		lane.preExpiryMu.Unlock()
		h.logCacheDiag("info", "pre_expiry_warm_retry_scheduled", map[string]string{
			"bot":          spec.botID,
			"session":      spec.sessionID,
			"harness":      spec.harness,
			"retry_in_sec": strconv.Itoa(int(retryDelay.Seconds())),
		})
		return true
	}
	lane.preExpiryMu.Unlock()
	if timer != nil {
		timer.Stop()
	}
	return false
}

func (h *Hub) rearmPreExpiryWarmForSession(lane *botLane, bot config.BotConfig, expectedSessionID string, expectedGen uint64) bool {
	if h == nil || h.store == nil || lane == nil || h.isHubClosed() || h.IsDraining() {
		return false
	}
	if lane.sessionGen.Load() != expectedGen {
		return false
	}
	h.lanesMu.RLock()
	sc := bot.EffectiveSessionContext(h.cfg)
	h.lanesMu.RUnlock()
	if !sc.IsPreExpiryWarmCompact() || h.shouldSuppressNativeAutoCompact(sc) || !h.HarnessSupportsCompact(bot.Harness) {
		return false
	}
	sess, ok := h.store.Get(bot.ID)
	if !ok || sess.ID == "" || sess.Status != "active" {
		return false
	}
	if expectedSessionID != "" && sess.ID != expectedSessionID {
		return false
	}
	binding, hasBinding, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness)
	runtimeID := ""
	if hasBinding && strings.TrimSpace(binding.RuntimeSessionID) != "" {
		runtimeID = strings.TrimSpace(binding.RuntimeSessionID)
	} else if strings.TrimSpace(sess.RuntimeSessionID) != "" && (strings.TrimSpace(sess.Harness) == "" || strings.EqualFold(strings.TrimSpace(sess.Harness), strings.TrimSpace(bot.Harness))) {
		runtimeID = strings.TrimSpace(sess.RuntimeSessionID)
	}
	if runtimeID == "" {
		return false
	}
	touchRaw := ""
	if hasBinding && strings.TrimSpace(binding.LastCacheTouchAt) != "" {
		touchRaw = strings.TrimSpace(binding.LastCacheTouchAt)
	}
	if touchRaw == "" {
		touchRaw = strings.TrimSpace(sess.LastCacheTouchAt)
	}
	if touchRaw == "" {
		return false
	}
	ctxTokens := sess.LastContextTokens
	if ctxTokens <= 0 && hasBinding {
		ctxTokens = binding.LastContextTokens
	}
	if ctxTokens <= 0 || ctxTokens < sc.EffectiveMinRotateTokens() {
		return false
	}
	provider := sess.Provider
	if hasBinding && strings.TrimSpace(binding.LastProvider) != "" {
		provider = binding.LastProvider
	}
	liveModel := sess.Model
	if hasBinding && strings.TrimSpace(binding.LastModel) != "" {
		liveModel = binding.LastModel
	}
	target := cachewindow.NormalizeTarget(bot.Harness, provider, liveModel, bot.Model)
	sessionTTL := 0
	if hasBinding && binding.LastCacheTTLSec > 0 {
		sessionTTL = binding.LastCacheTTLSec
	}
	if sessionMatchesTargetForTTL(sess, bot.Harness, target) && sess.LastCacheTTLSec > sessionTTL {
		sessionTTL = sess.LastCacheTTLSec
	}
	return h.maybeArmPreExpiryWarmCompact(lane, bot, sc, sess.ID, runtimeID, target, sess.TurnCount, ctxTokens, touchRaw, sessionTTL, expectedGen, false, false, false)
}

func (h *Hub) restorePreExpiryWarmTimers() {
	if h == nil || h.store == nil || h.isHubClosed() || h.IsDraining() {
		return
	}
	type laneSnapshot struct {
		lane *botLane
		bot  config.BotConfig
	}
	h.lanesMu.RLock()
	snaps := make([]laneSnapshot, 0, len(h.lanes))
	for _, lane := range h.lanes {
		if lane != nil {
			snaps = append(snaps, laneSnapshot{lane: lane, bot: lane.bot})
		}
	}
	h.lanesMu.RUnlock()
	for _, snap := range snaps {
		if snap.lane.busy.Load() || snap.lane.queued.Load() > 0 || snap.lane.compacting.Load() || snap.lane.autoCompactQueued.Load() {
			continue
		}
		h.rearmPreExpiryWarmForSession(snap.lane, snap.bot, "", snap.lane.sessionGen.Load())
	}
}

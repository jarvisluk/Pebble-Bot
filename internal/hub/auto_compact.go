package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const autoCompactCooldownNormalTurns, autoCompactCooldownDegradedTurns, autoCompactFailureBackoff, autoCompactMinGrowthTokens, autoCompactMinReductionPct = 3, 5, 10 * time.Minute, 15000, 15

type hubTimer interface {
	Stop() bool
}

// laneCompactState consolidates pending end-of-turn rotation, compaction cooldown/outcome
// memory, and idle-compact timer state under a single leaf mutex.
//
// Lock discipline: mu is strictly a leaf lock. Never call store, emitStatus, lanesMu,
// queueMu, closeMu, or timer.Stop() while holding mu.
type laneCompactState struct {
	mu sync.Mutex

	pendingRotate             bool
	pendingHandoff            string
	pendingRotateStatus       string
	pendingRotateBeforeTokens int
	pendingRotateSessionID    string
	pendingRotateBlockID      string
	onColdHandoffNote         string
	onColdSessionID           string
	pendingFinalizeSessionID  string
	pendingFinalizeBlockID    string

	lastSessionID   string
	lastHarness     string
	lastTurn        int
	lastAt          time.Time
	lastAfterTokens int
	failures        int
	lowGain         bool

	idleTimer     hubTimer
	idleSessionID string
	idleSeq       uint64
}

func (s *laneCompactState) clearPendingRotate() {
	s.mu.Lock()
	s.pendingRotate, s.pendingHandoff, s.pendingRotateStatus = false, "", ""
	s.pendingRotateBeforeTokens = 0
	s.pendingRotateSessionID, s.pendingRotateBlockID = "", ""
	s.mu.Unlock()
}

func (s *laneCompactState) clearAllRotateState() {
	s.mu.Lock()
	s.pendingRotate, s.pendingHandoff, s.pendingRotateStatus = false, "", ""
	s.pendingRotateBeforeTokens = 0
	s.pendingRotateSessionID, s.pendingRotateBlockID = "", ""
	s.onColdHandoffNote, s.onColdSessionID = "", ""
	s.pendingFinalizeSessionID, s.pendingFinalizeBlockID = "", ""
	s.mu.Unlock()
}

func (s *laneCompactState) setPendingRotate(handoff, status string, beforeTokens int) {
	s.setPendingRotateWithBlock(handoff, status, beforeTokens, "", "")
}

func (s *laneCompactState) setPendingRotateWithBlock(handoff, status string, beforeTokens int, sessionID, blockID string) {
	s.mu.Lock()
	s.pendingRotate = true
	s.pendingHandoff = handoff
	s.pendingRotateStatus = status
	s.pendingRotateBeforeTokens = beforeTokens
	s.pendingRotateSessionID = strings.TrimSpace(sessionID)
	s.pendingRotateBlockID = strings.TrimSpace(blockID)
	s.mu.Unlock()
}

func (s *laneCompactState) takePendingRotate() (pending bool, handoff, status string, beforeTokens int) {
	pending, handoff, status, beforeTokens, _, _ = s.takePendingRotateWithBlock()
	return pending, handoff, status, beforeTokens
}

func (s *laneCompactState) takePendingRotateWithBlock() (pending bool, handoff, status string, beforeTokens int, sessionID, blockID string) {
	s.mu.Lock()
	pending, handoff, status, beforeTokens = s.pendingRotate, s.pendingHandoff, s.pendingRotateStatus, s.pendingRotateBeforeTokens
	sessionID, blockID = s.pendingRotateSessionID, s.pendingRotateBlockID
	s.pendingRotate, s.pendingHandoff, s.pendingRotateStatus, s.pendingRotateBeforeTokens = false, "", "", 0
	s.pendingRotateSessionID, s.pendingRotateBlockID = "", ""
	s.mu.Unlock()
	return pending, handoff, status, beforeTokens, sessionID, blockID
}

func (s *laneCompactState) setOnColdHandoff(note string) {
	s.setOnColdHandoffForSession("", note)
}

func (s *laneCompactState) setOnColdHandoffForSession(sessionID, note string) {
	s.mu.Lock()
	s.onColdSessionID = strings.TrimSpace(sessionID)
	s.onColdHandoffNote = note
	s.mu.Unlock()
}

func (s *laneCompactState) hasOnColdHandoffForSession(sessionID string) bool {
	sessionID = strings.TrimSpace(sessionID)
	s.mu.Lock()
	note := strings.TrimSpace(s.onColdHandoffNote)
	stagedSID := s.onColdSessionID
	s.mu.Unlock()
	if note == "" {
		return false
	}
	if stagedSID != "" && sessionID != "" && stagedSID != sessionID {
		return false
	}
	return true
}

func (s *laneCompactState) peekOnColdHandoffForSession(sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	s.mu.Lock()
	note := s.onColdHandoffNote
	stagedSID := s.onColdSessionID
	s.mu.Unlock()
	if stagedSID != "" && sessionID != "" && stagedSID != sessionID {
		return ""
	}
	return note
}

func (s *laneCompactState) mergeOnColdHandoffForSession(sessionID, fallbackExisting, incoming, carryover string) string {
	sessionID = strings.TrimSpace(sessionID)
	s.mu.Lock()
	existing := ""
	if s.onColdHandoffNote != "" && (s.onColdSessionID == "" || sessionID == "" || s.onColdSessionID == sessionID) {
		existing = s.onColdHandoffNote
	}
	if strings.TrimSpace(existing) == "" {
		existing = fallbackExisting
	}
	merged := mergeStagedOnColdHandoff(existing, incoming, carryover)
	s.onColdSessionID = sessionID
	s.onColdHandoffNote = merged
	s.mu.Unlock()
	return merged
}

func (s *laneCompactState) takeOnColdHandoff() string {
	return s.takeOnColdHandoffForSession("")
}

func (s *laneCompactState) takeOnColdHandoffForSession(sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	s.mu.Lock()
	note := s.onColdHandoffNote
	stagedSID := s.onColdSessionID
	s.onColdHandoffNote = ""
	s.onColdSessionID = ""
	s.mu.Unlock()
	if stagedSID != "" && sessionID != "" && stagedSID != sessionID {
		return ""
	}
	return note
}

func (s *laneCompactState) setPendingFinalizeBlock(sessionID, blockID string) {
	s.mu.Lock()
	s.pendingFinalizeSessionID = strings.TrimSpace(sessionID)
	s.pendingFinalizeBlockID = strings.TrimSpace(blockID)
	s.mu.Unlock()
}

func (s *laneCompactState) takePendingFinalizeBlock(sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	s.mu.Lock()
	stagedSID := s.pendingFinalizeSessionID
	blockID := s.pendingFinalizeBlockID
	s.pendingFinalizeSessionID = ""
	s.pendingFinalizeBlockID = ""
	s.mu.Unlock()
	if blockID == "" {
		return ""
	}
	if stagedSID != "" && sessionID != "" && stagedSID != sessionID {
		return ""
	}
	return blockID
}

func (s *laneCompactState) recordFailure(sessionID, harnessKind string, turnCount int, now time.Time) {
	s.mu.Lock()
	s.lastSessionID, s.lastHarness, s.lastTurn = sessionID, harnessKind, turnCount
	s.lastAt = now
	s.failures++
	s.mu.Unlock()
}

func (s *laneCompactState) recordSuccess(sessionID, harnessKind string, turnCount int, now time.Time, afterTokens int, lowGain bool) {
	s.mu.Lock()
	s.lastSessionID = sessionID
	s.lastHarness = harnessKind
	s.lastTurn = turnCount
	s.lastAt = now
	s.lastAfterTokens = afterTokens
	s.failures = 0
	s.lowGain = lowGain
	s.mu.Unlock()
}

func (s *laneCompactState) recordStageOnCold(handoffNote, sessionID, harnessKind string, turnCount int, now time.Time, afterTokens int, lowGain bool) {
	s.mu.Lock()
	s.onColdSessionID = strings.TrimSpace(sessionID)
	s.onColdHandoffNote = handoffNote
	s.lastSessionID = sessionID
	s.lastHarness = harnessKind
	s.lastTurn = turnCount
	s.lastAt = now
	s.lastAfterTokens = afterTokens
	s.failures = 0
	s.lowGain = lowGain
	s.mu.Unlock()
}

func (s *laneCompactState) recordMergeStageOnCold(fallbackExisting, incoming, carryover, sessionID, harnessKind string, turnCount int, now time.Time, afterTokens int, lowGain bool) string {
	trimmedSID := strings.TrimSpace(sessionID)
	s.mu.Lock()
	existing := ""
	if s.onColdHandoffNote != "" && (s.onColdSessionID == "" || trimmedSID == "" || s.onColdSessionID == trimmedSID) {
		existing = s.onColdHandoffNote
	}
	if strings.TrimSpace(existing) == "" {
		existing = fallbackExisting
	}
	merged := mergeStagedOnColdHandoff(existing, incoming, carryover)
	s.onColdSessionID = trimmedSID
	s.onColdHandoffNote = merged
	s.lastSessionID = sessionID
	s.lastHarness = harnessKind
	s.lastTurn = turnCount
	s.lastAt = now
	s.lastAfterTokens = afterTokens
	s.failures = 0
	s.lowGain = lowGain
	s.mu.Unlock()
	return merged
}

func (s *laneCompactState) updateCompactBackfill(sessionID, harnessKind string, postTok int, lowGain bool) int {
	s.mu.Lock()
	compactTurn := 0
	if s.lastSessionID == sessionID && s.lastHarness == harnessKind {
		s.lastAfterTokens = postTok
		s.lowGain = lowGain
		compactTurn = s.lastTurn
	}
	s.mu.Unlock()
	return compactTurn
}

func (s *laneCompactState) lastAfterTokensFor(sessionID, harnessKind string) int {
	s.mu.Lock()
	v := 0
	if s.lastSessionID == sessionID && s.lastHarness == harnessKind && s.lastAfterTokens > 0 {
		v = s.lastAfterTokens
	}
	s.mu.Unlock()
	return v
}

func (s *laneCompactState) isLowGainBlocked(sessionID, harnessKind string) bool {
	s.mu.Lock()
	blocked := s.lastSessionID == sessionID && s.lastHarness == harnessKind && s.lowGain
	s.mu.Unlock()
	return blocked
}

func (s *laneCompactState) isCooldownBlocked(sessionID, harnessKind string, turnNum, actualContextTokens int, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastSessionID == sessionID && s.lastHarness == harnessKind {
		if minTurns := zzPick(s.failures > 0 || s.lowGain, autoCompactCooldownDegradedTurns, autoCompactCooldownNormalTurns); turnNum-s.lastTurn < minTurns {
			return true
		}
		if s.failures > 0 && !s.lastAt.IsZero() && now.Sub(s.lastAt) < autoCompactFailureBackoff {
			return true
		}
		if s.lastAfterTokens > 0 && actualContextTokens < s.lastAfterTokens+autoCompactMinGrowthTokens {
			return true
		}
	}
	return false
}

// cancelIdleTimer atomically detaches any armed idle-compact timer under mu and stops it
// strictly outside the lock.
func (s *laneCompactState) cancelIdleTimer() (string, bool) {
	s.mu.Lock()
	s.idleSeq++
	t := s.idleTimer
	sessID := s.idleSessionID
	s.idleTimer = nil
	s.idleSessionID = ""
	s.mu.Unlock()
	if t != nil {
		t.Stop()
		return sessID, true
	}
	return "", false
}

// beginArmIdleTimer advances the timer sequence, detaches any previously armed timer,
// and stops the previous timer strictly outside mu.
func (s *laneCompactState) beginArmIdleTimer() uint64 {
	s.mu.Lock()
	s.idleSeq++
	seq := s.idleSeq
	prev := s.idleTimer
	s.idleTimer = nil
	s.idleSessionID = ""
	s.mu.Unlock()
	if prev != nil {
		prev.Stop()
	}
	return seq
}

// commitArmIdleTimer installs timer if seq is still current and sessionGen matches.
// If rejected, timer.Stop() is called strictly outside mu.
func (s *laneCompactState) commitArmIdleTimer(seq uint64, timer hubTimer, sessionID string, sessionGen *atomic.Uint64, expectedGen uint64) bool {
	s.mu.Lock()
	if s.idleSeq == seq && (sessionGen == nil || sessionGen.Load() == expectedGen) {
		s.idleTimer = timer
		s.idleSessionID = sessionID
		s.mu.Unlock()
		return true
	}
	s.mu.Unlock()
	if timer != nil {
		timer.Stop()
	}
	return false
}

// claimIdleTimerFire atomically validates and consumes the timer firing for seq.
func (s *laneCompactState) claimIdleTimerFire(seq uint64) bool {
	s.mu.Lock()
	if s.idleSeq != seq {
		s.mu.Unlock()
		return false
	}
	s.idleSeq++
	s.idleTimer = nil
	s.idleSessionID = ""
	s.mu.Unlock()
	return true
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

func hasDeterministicOrExplicitTTL(target cachewindow.Target, resolved cachewindow.ResolvedTTL) bool {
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

func isAutoCompactSource(opts SendOptions) bool { return opts.autoCompact }
func effectiveContextWindowTokens(sc *config.SessionContextConfig, reportedWindow int) int {
	return effectiveContextWindowTokensForModel(sc, "", reportedWindow)
}
func (h *Hub) recordAutoCompactFailure(lane *botLane, sessionID, harnessKind string, turnCount int) {
	if lane == nil || sessionID == "" {
		return
	}
	now := h.now()
	lane.compact.recordFailure(sessionID, harnessKind, turnCount, now)
	if h.store != nil {
		_ = h.store.RecordHarnessCompactOutcome(state.HarnessBindingOwnerSession, sessionID, harnessKind, turnCount, now.UTC().Format(state.FixedWidthUTCFormat), 0, true, false)
	}
	h.telemetry.acFailed.Add(1)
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
		WarmHit:                      warmHit,
		CreatedAt:                    nowStr,
		CompletedAt:                  completedAt,
	}
	h.rotationLedger().RecordPostTurnRotation(rec, sess.ID, sess.TurnCount, now)
	h.telemetry.acSucceeded.Add(1)
	if lowGain {
		h.telemetry.acLowGain.Add(1)
	}
	if lane != nil {
		lane.compact.recordSuccess(sess.ID, bot.Harness, sess.TurnCount, now, afterTokens, lowGain)
	}
	if h.store != nil {
		_ = h.store.RecordHarnessCompactOutcome(state.HarnessBindingOwnerSession, sess.ID, bot.Harness, sess.TurnCount, nowStr, afterTokens, false, lowGain)
	}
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
	return lane.compact.isCooldownBlocked(sessionID, harnessKind, turnNum, actualContextTokens, now)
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

func (h *Hub) maybeEnqueueAutoCompact(lane *botLane, bot config.BotConfig, sc *config.SessionContextConfig, sessionID, runtimeSessionID string, turnNum, actualContextTokens, reportedWindow int, doRotate, isSlashCmd bool, resolvedModel string) bool {
	if lane == nil || doRotate || isSlashCmd || sessionID == "" || runtimeSessionID == "" || h.IsDraining() || h.shouldSuppressNativeAutoCompact(sc) || !h.HarnessSupportsCompact(bot.Harness) || actualContextTokens <= 0 {
		return false
	}
	model := firstNonEmpty(resolvedModel, bot.Model)
	windowTokens, thresholdPct := effectiveContextWindowTokensForModel(sc, model, reportedWindow), sc.EffectiveAutoCompactThresholdPct()
	optsBot := bot
	optsBot.Model = model
	if runner, err := h.registry.Get(bot.Harness); err == nil && harness.HandlesNativeAutoCompact(runner, harness.RunOptions{Bot: optsBot, ContextWindowTokens: windowTokens, AutoCompactThresholdPct: thresholdPct}) {
		return false
	}
	if thresholdTokens := effectiveAutoCompactThresholdTokens(windowTokens, thresholdPct, model); thresholdTokens <= 0 || actualContextTokens < thresholdTokens {
		return false
	}
	if lane.queued.Load() > 0 || lane.compacting.Load() {
		return false
	}
	if h.autoCompactCooldownBlocked(lane, sessionID, bot.Harness, turnNum, actualContextTokens, h.now()) {
		h.telemetry.acCooldownSkipped.Add(1)
		return false
	}
	if h.enqueueAutoCompactJob(lane, sessionID, bot.Harness, actualContextTokens, time.Time{}, false, 0) {
		h.telemetry.acTriggered.Add(1)
		return true
	}
	return false
}

// resolveCompactRuntimeSession resolves and validates the active local runtime session for
// synthetic compaction turns (auto_compact and pebble_compact), clearing stale remote or
// missing runtime bindings when detected.
func (h *Hub) resolveCompactRuntimeSession(runner harness.Harness, bot config.BotConfig, sess state.SessionRecord) (state.SessionRecord, state.HarnessBinding, bool, string) {
	var (
		binding                   state.HarnessBinding
		hasBinding                bool
		effectiveRuntimeSessionID string
	)
	localHost := strings.TrimSpace(h.HostID())
	if h.store != nil && sess.ID != "" && bot.Harness != "" {
		binding, hasBinding, _ = h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness)
		if hasBinding {
			effectiveRuntimeSessionID = strings.TrimSpace(binding.RuntimeSessionID)
		} else if sess.RuntimeSessionID != "" && (sess.Harness == "" || sess.Harness == bot.Harness) {
			effectiveRuntimeSessionID = strings.TrimSpace(sess.RuntimeSessionID)
		}
	} else {
		effectiveRuntimeSessionID = strings.TrimSpace(sess.RuntimeSessionID)
	}
	staleRemoteOwner := false
	if hasBinding && strings.TrimSpace(binding.HostID) != "" && localHost != "" && !strings.EqualFold(strings.TrimSpace(binding.HostID), localHost) {
		staleRemoteOwner = true
	} else if hasBinding && effectiveRuntimeSessionID != "" && h.store != nil && sess.ID != "" && localHost != "" {
		if warmHost, warmExecAt, _, warmOK := h.store.LatestSessionWarmTurn(sess.ID); warmOK && warmHost != "" && !strings.EqualFold(warmHost, localHost) {
			localTouch := state.NormalizeTimestampUTC(binding.LastCacheTouchAt)
			if localTouch == "" {
				localTouch = state.NormalizeTimestampUTC(binding.UpdatedAt)
			}
			if localTouch == "" || warmExecAt > localTouch {
				staleRemoteOwner = true
			}
		}
	}
	if staleRemoteOwner {
		if h.store != nil && sess.ID != "" && bot.Harness != "" {
			_ = h.store.ClearSessionHarnessRuntimeWithReason(sess.ID, bot.Harness, state.ColdReasonCrossHostSuperseded)
			h.InvalidateBotStatusCache(bot.ID)
			binding, hasBinding, _ = h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness)
			if refreshed, ok := h.store.GetSessionByID(sess.ID); ok {
				sess = refreshed
			}
		}
		effectiveRuntimeSessionID = ""
	}
	if effectiveRuntimeSessionID != "" && !harness.HasRuntimeSession(runner, bot, effectiveRuntimeSessionID) {
		if h.store != nil && sess.ID != "" && bot.Harness != "" {
			_ = h.store.ClearSessionHarnessRuntimeWithReason(sess.ID, bot.Harness, state.ColdReasonMissingRuntimeSession)
			h.InvalidateBotStatusCache(bot.ID)
			binding, hasBinding, _ = h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness)
			if refreshed, ok := h.store.GetSessionByID(sess.ID); ok {
				sess = refreshed
			}
		}
		effectiveRuntimeSessionID = ""
	}
	return sess, binding, hasBinding, effectiveRuntimeSessionID
}

// runAutoCompactTurn executes a silent native /compact turn directly without traversing
// the normal user-turn pipeline.
func (h *Hub) runAutoCompactTurn(ctx context.Context, lane *botLane, bot config.BotConfig, job turnJob) (*harness.TurnResult, error) {
	rtEnv, cleanup, err := h.buildTurnRuntimeEnv(ctx, lane, bot, job.opts)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	if job.queuedHarness != "" && bot.Harness != job.queuedHarness {
		return nil, fmt.Errorf("auto-compact skipped: harness switched from %s to %s", job.queuedHarness, bot.Harness)
	}
	if !harness.SupportsCompact(rtEnv.runner) {
		return nil, fmt.Errorf("auto-compact skipped: harness %s does not support /compact", bot.Harness)
	}
	if h.store == nil {
		return &harness.TurnResult{BotID: bot.ID}, nil
	}

	gen := lane.sessionGen.Load()
	sess, sErr := h.store.EnsureActiveSession(bot.ID, bot.Harness, bot.Model)
	if sErr != nil {
		return nil, sErr
	}
	h.onActiveSessionEnsured(bot.ID, sess, bot.Harness, bot.Model)

	sess, binding, hasBinding, effectiveRuntimeSessionID := h.resolveCompactRuntimeSession(rtEnv.runner, bot, sess)
	if sess.ID == "" || (job.queuedSessionID != "" && sess.ID != job.queuedSessionID) || effectiveRuntimeSessionID == "" {
		return &harness.TurnResult{BotID: bot.ID, SessionID: effectiveRuntimeSessionID}, nil
	}

	h.lanesMu.RLock()
	sc := bot.EffectiveSessionContext(h.cfg)
	h.lanesMu.RUnlock()

	prevContextWindow := sess.LastContextWindowTokens
	if prevContextWindow == 0 && hasBinding {
		prevContextWindow = binding.LastContextWindowTokens
	}
	modelForWindow := strings.TrimSpace(bot.Model)
	if modelForWindow == "" && (sess.Harness == "" || sess.Harness == bot.Harness) {
		modelForWindow = strings.TrimSpace(sess.Model)
	}
	effCtxWindow := effectiveContextWindowTokensForModel(sc, modelForWindow, prevContextWindow)
	runAutoCompactThresholdPct := sc.EffectiveAutoCompactThresholdPct()
	extraEnv := maps.Clone(rtEnv.extraEnv)
	if h.shouldSuppressNativeAutoCompact(sc) {
		runAutoCompactThresholdPct = 0
		if strings.EqualFold(bot.Harness, "claude") {
			extraEnv["DISABLE_AUTO_COMPACT"] = "1"
		}
	}

	var toolMu sync.Mutex
	var toolOrder []string
	toolCounts := make(map[string]int)
	turnCtx, pauseGroup := harness.WithTurnTimeoutPauseGroup(ctx)
	lane.cancelMu.Lock()
	lane.activePauseGroup = pauseGroup
	lane.cancelMu.Unlock()
	clearPauseGroup := func() {
		lane.cancelMu.Lock()
		if lane.activePauseGroup == pauseGroup {
			lane.activePauseGroup = nil
		}
		lane.activeRunnerRunID = ""
		lane.cancelMu.Unlock()
	}
	lane.turnMu.Lock()
	lane.activeSessionID, lane.activeTurn, lane.turnLastMsgID, lane.turnSentTexts = sess.ID, sess.TurnCount+1, "", nil
	lane.turnMu.Unlock()

	runID := makeBotTurnRunID(bot.ID, "")
	sysPromptAppend := h.buildMainTurnSystemPromptAppend(bot, rtEnv.platPath, true, true, false)
	runOpts := harness.RunOptions{
		Bot:                      bot,
		Prompt:                   job.prompt,
		SessionID:                effectiveRuntimeSessionID,
		WorkspaceSandbox:         bot.WorkspaceSandbox,
		InheritHostConfig:        !h.StrictHarnessIsolation(),
		PermissionMode:           bot.EffectivePermissionMode(),
		PlatformInstructionsPath: rtEnv.platPath,
		SystemPromptAppend:       sysPromptAppend,
		MCPCommand:               rtEnv.mcpCmd,
		MCPEnv:                   rtEnv.mcpEnv,
		ExtraEnv:                 extraEnv,
		RedactSecrets:            rtEnv.vaultSecrets,
		ContextWindowTokens:      effCtxWindow,
		AutoCompactThresholdPct:  runAutoCompactThresholdPct,
		OnText: func(chunk string) {
			if job.opts.OnText != nil {
				job.opts.OnText(chunk)
			}
		},
		OnToolUse: func(toolName string) {
			toolName = normalizeHubToolName(toolName)
			if toolName == "" {
				return
			}
			toolMu.Lock()
			if toolCounts[toolName] == 0 {
				toolOrder = append(toolOrder, toolName)
			}
			toolCounts[toolName]++
			toolMu.Unlock()
			if job.opts.OnToolUse != nil {
				job.opts.OnToolUse(toolName)
			}
		},
	}

	res, usedRunnerd, err := h.executeViaRunnerOrLocal(turnCtx, runID, state.InFlightOwnerBot, bot.ID, false, false, bot.Harness, rtEnv.runner, runOpts, 0, nil)
	clearPauseGroup()
	lane.turnMu.Lock()
	lane.activeSessionID, lane.activeTurn = "", 0
	lane.turnMu.Unlock()
	toolMu.Lock()
	tools := formatToolCounts(toolOrder, toolCounts)
	toolMu.Unlock()

	if errors.Is(err, runnerd.ErrRunDetached) {
		return nil, runnerd.ErrRunDetached
	}
	if err != nil {
		if usedRunnerd {
			h.clearInFlightRun(runID, usedRunnerd)
		}
		if !errors.Is(ctx.Err(), context.Canceled) && gen == lane.sessionGen.Load() {
			h.recordAutoCompactFailure(lane, sess.ID, bot.Harness, sess.TurnCount)
			h.LogDiag("warn", "turn", fmt.Sprintf("Auto-compact failed: %v", err), map[string]string{
				"botId":     bot.ID,
				"sessionId": sess.ID,
				"harness":   bot.Harness,
				"err":       err.Error(),
			})
			if res != nil && strings.TrimSpace(res.Text) != "" {
				h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: sess.TurnCount, Tools: tools, From: "bot:" + bot.ID, Text: res.Text})
			}
		}
		return nil, err
	}

	if gen != lane.sessionGen.Load() {
		if usedRunnerd {
			h.ackRunnerRun(runID)
		}
		h.InvalidateBotStatusCache(bot.ID)
		return res, nil
	}

	target := cachewindow.NormalizeTarget(bot.Harness, res.Provider, res.Model, bot.Model)
	actualContextTokens := 0
	if res.Usage.ContextUsedTokens > 0 {
		actualContextTokens = res.Usage.ContextUsedTokens
	}
	firstTotal, firstCacheRead, firstCacheWrite, firstExact := res.Usage.FirstStepTelemetry()
	contextUnknown, modelToSave := !firstExact && actualContextTokens == 0, strings.TrimSpace(res.Model)
	if modelToSave == "" {
		modelToSave = bot.Model
	}
	harness.EnsureUsageCost(modelToSave, &res.Usage)
	touchAtRFC3339 := h.now().UTC().Format(time.RFC3339)
	localHost := strings.TrimSpace(h.HostID())

	detectedCacheTTLSec := 0
	if res.Usage.EffectiveCacheWrite1hTokens() >= cachewindow.MinCacheWrite1hTokens {
		detectedCacheTTLSec = 3600
	}
	turnUpd := state.TurnRecordUpdate{
		PromptTitle:         job.prompt,
		CostUSD:             res.Usage.CostUSD,
		TouchAt:             touchAtRFC3339,
		IncrementTurn:       false,
		RuntimeSessionID:    res.SessionID,
		Harness:             bot.Harness,
		Provider:            target.Provider,
		Model:               modelToSave,
		InputTokens:         res.Usage.InputTokens,
		CacheReadTokens:     res.Usage.CacheReadTokens,
		CacheWriteTokens:    res.Usage.CacheWriteTokens,
		ContextTokens:       actualContextTokens,
		ContextWindowTokens: res.Usage.ContextWindowTokens,
		ContextUnknown:      contextUnknown,
		CacheTTLSec:         detectedCacheTTLSec,
		ClearContextTokens:  true,
		ClearCacheTouchAt:   true,
	}

	res.Tools = tools
	commitIn := state.TurnOutcomeCommit{
		BotID:                bot.ID,
		SessionID:            sess.ID,
		TurnUpdate:           &turnUpd,
		SetPendingColdReason: state.ColdReasonAutoCompacted,
		EmitOutboxKind:       "turn_committed",
		EmitOutboxPayload:    marshalTurnOutboxPayload(bot.ID, sess.ID, bot.Harness, sess.TurnCount, state.ColdReasonAutoCompacted),
	}
	if strings.TrimSpace(res.Text) != "" {
		commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{
			BotID:                bot.ID,
			SessionID:            sess.ID,
			Turn:                 sess.TurnCount,
			Role:                 "internal",
			From:                 "bot:" + bot.ID,
			Text:                 res.Text,
			Tools:                tools,
			DurationMs:           res.DurationMs,
			GenerationDurationMs: res.GenerationDurationMs(),
			CostUSD:              res.Usage.CostUSD,
			InputTokens:          res.Usage.InputTokens,
			OutputTokens:         res.Usage.OutputTokens,
			CacheReadTokens:      res.Usage.CacheReadTokens,
			CacheWriteTokens:     res.Usage.CacheWriteTokens,
			ContextTokens:        actualContextTokens,
			ColdReason:           state.ColdReasonAutoCompacted,
		})
	}
	if bot.Harness != "" {
		boundRuntimeID := strings.TrimSpace(res.SessionID)
		if boundRuntimeID == "" {
			boundRuntimeID = effectiveRuntimeSessionID
		}
		compactWindow := res.Usage.ContextWindowTokens
		if compactWindow <= 0 {
			compactWindow = prevContextWindow
		}
		nextBinding := binding
		nextBinding.OwnerKind = state.HarnessBindingOwnerSession
		nextBinding.OwnerID = sess.ID
		nextBinding.Harness = bot.Harness
		nextBinding.RuntimeSessionID = boundRuntimeID
		nextBinding.LastProvider = target.Provider
		nextBinding.LastModel = modelToSave
		nextBinding.LastContextTokens = actualContextTokens
		nextBinding.LastContextWindowTokens = compactWindow
		nextBinding.LastCacheTouchAt = ""
		nextBinding.LastCacheTTLSec = 0
		nextBinding.HostID = localHost
		nextBinding.LastColdReason = state.ColdReasonAutoCompacted
		nextBinding.UpdatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
		commitIn.Binding = &nextBinding
		commitIn.AdvanceBindingSeq = true
	}
	commitRes, saveErr := h.store.CommitTurnOutcome(commitIn)
	if saveErr != nil {
		return res, fmt.Errorf("turn succeeded but failed to persist session: %w", saveErr)
	}
	if commitRes.Session != nil {
		h.updateCachedBotSession(bot.ID, *commitRes.Session, bot.Harness, bot.Model)
	}
	if usedRunnerd {
		h.ackRunnerRun(runID)
	}
	var compactWarmHit *bool
	if compactTelemetry := firstCacheRead > 0 || firstCacheWrite > 0 || (firstTotal > 0 && harnessSupportsCacheTelemetry(bot.Harness)); firstExact && compactTelemetry && firstTotal > 0 {
		hit := firstCacheRead >= cachewindow.MinClassifyCacheRead
		compactWarmHit = &hit
	}
	h.finishAutoCompact(lane, bot, sess, target, modelToSave, job.autoCompactBeforeTokens, actualContextTokens, compactWarmHit)
	return res, nil
}

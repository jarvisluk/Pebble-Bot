package hub

import (
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

type RotateResult struct {
	Rotated   bool   `json:"rotated"`
	Deferred  bool   `json:"deferred"`
	SessionID string `json:"sessionId,omitempty"`
	Carryover string `json:"carryover,omitempty"`
}

func (h *Hub) ResetSession(botID string) (state.SessionRecord, bool, error) {
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return state.SessionRecord{}, false, fmt.Errorf("bot %q not found", botID)
	}
	h.cancelIdleCompactTimer(lane, "session_reset")
	h.ClearComposerPrediction(botID)
	lane.enqueueMu.Lock()
	lane.sessionGen.Add(1)
	lane.cancelMu.Lock()
	cancel := lane.cancel
	lane.cancelMu.Unlock()
	if cancel != nil {
		cancel(errTurnUserStopped)
	}
	h.drainQueuedLaneJobsWithErr(lane, errTurnUserStopped)
	lane.enqueueMu.Unlock()
	lane.compact.clearAllRotateState()
	lane.clearInjectedProjectContext()
	lane.clearInFlightSeedContext()
	if cancel != nil {
		h.desktop.CancelTakeoversByBot(botID)
	}
	zzIf(h.cancelIsolatedByBot(botID) > 0, func() { h.desktop.CancelTakeoversByBot(botID) })
	h.CancelApprovalsByBot(botID)
	h.clearSessionAllow(botID)
	if !lane.busy.Load() {
		h.clearActiveBotHop(botID)
	}
	prev, existed, err := h.store.ArchiveActive(botID, "reset", "", "")
	if err == nil {
		h.InvalidateBotStatusCache(botID)
		_ = h.store.DismissPendingReceipts(botID)
	}
	if err == nil && existed {
		h.appendMessage(state.ChatMessage{
			BotID:     botID,
			SessionID: prev.ID,
			Role:      "system",
			From:      "system",
			Text:      fmt.Sprintf("Session reset (previous: %s). Workspace and memory/ preserved.", prev.SessionID),
			Notice:    state.NewLocalizedNotice(state.NoticeSessionReset, map[string]string{"sessionId": prev.SessionID}),
		})
		h.emitStatus(lane)
	}
	return prev, existed, err
}

// ClearSession archives the active session with status='cleared' and zero handoff,
// preserving 1 Bot = 1 Active Session so the next turn starts cleanly.
func (h *Hub) ClearSession(botID string) (state.SessionRecord, bool, error) {
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return state.SessionRecord{}, false, fmt.Errorf("bot %q not found", botID)
	}
	h.cancelIdleCompactTimer(lane, "session_cleared")
	h.ClearComposerPrediction(botID)
	lane.enqueueMu.Lock()
	lane.sessionGen.Add(1)
	lane.cancelMu.Lock()
	cancel := lane.cancel
	lane.cancelMu.Unlock()
	if cancel != nil {
		cancel(errTurnUserStopped)
	}
	h.drainQueuedLaneJobsWithErr(lane, errTurnUserStopped)
	lane.enqueueMu.Unlock()
	lane.compact.clearAllRotateState()
	lane.clearInjectedProjectContext()
	lane.clearInFlightSeedContext()
	if cancel != nil {
		h.desktop.CancelTakeoversByBot(botID)
	}
	zzIf(h.cancelIsolatedByBot(botID) > 0, func() { h.desktop.CancelTakeoversByBot(botID) })
	h.CancelApprovalsByBot(botID)
	h.clearSessionAllow(botID)
	if !lane.busy.Load() {
		h.clearActiveBotHop(botID)
	}
	prev, existed, err := h.store.ArchiveActive(botID, "cleared", "", "")
	if err == nil {
		h.InvalidateBotStatusCache(botID)
		_ = h.store.DismissPendingReceipts(botID)
	}
	if err == nil && existed {
		h.appendMessage(state.ChatMessage{
			BotID:     botID,
			SessionID: prev.ID,
			Role:      "system",
			From:      "system",
			Text:      fmt.Sprintf("Session cleared (previous: %s). No handoff carried forward.", prev.SessionID),
			Notice:    state.NewLocalizedNotice(state.NoticeSessionCleared, map[string]string{"sessionId": prev.SessionID}),
		})
		h.emitStatus(lane)
	}
	return prev, existed, err
}
func (h *Hub) RotateSession(botID, handoffNote string, deferUntilTurnEnd bool) (*RotateResult, error) {
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	res, _, err := h.rotateSessionInternal(botID, lane, handoffNote, deferUntilTurnEnd, true)
	return res, err
}

func (h *Hub) rotateSessionBeforeUserTurn(botID string, lane *botLane) (state.ChatMessage, error) {
	if lane == nil {
		h.lanesMu.RLock()
		lane = h.lanes[botID]
		h.lanesMu.RUnlock()
		if lane == nil {
			return state.ChatMessage{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
	}
	_, dividerMsg, err := h.rotateSessionInternal(botID, lane, "", false, false)
	return dividerMsg, err
}

func (h *Hub) rotateSessionInternal(botID string, lane *botLane, handoffNote string, deferUntilTurnEnd, emitStatus bool) (*RotateResult, state.ChatMessage, error) {
	userNote := strings.TrimSpace(handoffNote)
	if deferUntilTurnEnd && lane.busy.Load() {
		lane.compact.setPendingRotate(userNote, "reset", 0)
		rec, _ := h.store.Get(botID)
		return &RotateResult{Deferred: true, SessionID: rec.ID}, state.ChatMessage{}, nil
	}
	h.lanesMu.RLock()
	botSnap := lane.bot
	h.lanesMu.RUnlock()
	carryover := h.buildUnclosedDeliverablesCarryover(context.Background(), botSnap)
	note := appendCarryoverToHandoffNote(userNote, carryover)
	h.cancelIdleCompactTimer(lane, "session_rotated")
	h.ClearComposerPrediction(botID)
	lane.sessionGen.Add(1)
	lane.compact.clearAllRotateState()
	lane.clearInjectedProjectContext()
	lane.clearInFlightSeedContext()
	h.CancelApprovalsByBot(botID)
	h.clearSessionAllow(botID)
	if !lane.busy.Load() {
		h.clearActiveBotHop(botID)
	}
	prev, existed, err := h.store.ArchiveActive(botID, "reset", "", note)
	if err != nil {
		return nil, state.ChatMessage{}, err
	}
	h.InvalidateBotStatusCache(botID)
	zzIf(h.store != nil, func() { _ = h.store.DismissPendingReceipts(botID) })
	var dividerMsg state.ChatMessage
	if existed {
		now := h.now().UTC()
		nowStr := now.Format(time.RFC3339Nano)
		idleSec := 0
		if prev.LastCacheTouchAt != "" {
			if touch, pErr := time.Parse(time.RFC3339Nano, prev.LastCacheTouchAt); pErr == nil {
				if d := int(now.Sub(touch).Seconds()); d > 0 {
					idleSec = d
				}
			}
		}
		rotRec := state.ContextRotationRecord{
			ID:                state.NewContextRotationID(),
			BotID:             botID,
			OldSessionID:      prev.ID,
			Harness:           prev.Harness,
			Provider:          prev.Provider,
			Model:             prev.Model,
			Reason:            "manual",
			TTLSource:         prev.EffectiveTTLSource,
			IdleSec:           idleSec,
			EffectiveTTLSec:   prev.EffectiveTTLSec,
			PrevContextTokens: prev.LastContextTokens,
			CreatedAt:         nowStr,
		}
		_, dividerMsg = h.rotationLedger().RecordImmediateRotation(rotRec, prev.ID, prev.TurnCount)
		if emitStatus {
			h.emitStatus(lane)
		}
		zzIf(userNote == "" && prev.TurnCount >= 3, func() { h.triggerSessionFlushAsync(botID, prev.ID, "session_rotate") })
	}
	return &RotateResult{Rotated: existed, SessionID: prev.ID, Carryover: carryover}, dividerMsg, nil
}
func (h *Hub) privateBotIDsExcept(callerBotID string) []string {
	if callerBotID == "" {
		return nil
	}
	h.lanesMu.RLock()
	var excluded []string
	for id, lane := range h.lanes {
		if id != callerBotID && lane.bot.PrivateSessions {
			excluded = append(excluded, id)
		}
	}
	h.lanesMu.RUnlock()
	return excluded
}
func (h *Hub) isPrivateFor(targetBotID, callerBotID string) bool {
	if callerBotID == "" || targetBotID == "" || targetBotID == callerBotID {
		return false
	}
	b, ok := h.GetBot(targetBotID)
	return ok && b.PrivateSessions
}
func (h *Hub) IsPrivateFor(targetBotID, callerBotID string) bool {
	return h.isPrivateFor(strings.TrimSpace(targetBotID), strings.TrimSpace(callerBotID))
}
func (h *Hub) ListSessions(callerBotID string, opts state.SessionListOptions) ([]state.SessionSummary, error) {
	if h.store == nil {
		return []state.SessionSummary{}, nil
	}
	callerBotID = strings.TrimSpace(callerBotID)
	botFilter := strings.TrimSpace(opts.BotID)
	if botFilter == "" && strings.TrimSpace(opts.Query) == "" {
		opts.BotID = "*"
		opts.IncludeActive = true
		opts.ActiveOnly = true
	} else if botFilter != "" && botFilter != "*" && h.isPrivateFor(botFilter, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q sessions are private", ErrForbidden, botFilter)
	}
	opts.ExcludedBotIDs = append(opts.ExcludedBotIDs, h.privateBotIDsExcept(callerBotID)...)
	list, err := h.store.ListSessions(opts)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return list, nil
	}
	botNames := make(map[string]string, len(list))
	botBusy := make(map[string]bool, len(list))
	lastMsgPreviews := make(map[string]string, len(list))
	for i := range list {
		s := &list[i]
		name, ok := botNames[s.BotID]
		if !ok {
			if bot, found := h.GetBot(s.BotID); found {
				name = cmp.Or(bot.Name, bot.ID)
			} else {
				name = s.BotID
			}
			botNames[s.BotID] = name
		}
		s.BotName = name
		if s.Status == "active" {
			busy, bOK := botBusy[s.BotID]
			if !bOK {
				busy = h.isBotLaneBusy(s.BotID)
				botBusy[s.BotID] = busy
			}
			s.Busy = busy
		}
		preview, pOK := lastMsgPreviews[s.BotID]
		if !pOK {
			if msgs, mErr := h.Messages(s.BotID, 1); mErr == nil && len(msgs) > 0 {
				preview = firstLineSummary(msgs[len(msgs)-1].Text, 140)
			}
			lastMsgPreviews[s.BotID] = preview
		}
		s.LastMessagePreview = preview
	}
	return list, nil
}
func (h *Hub) RecallSession(callerBotID string, opts state.RecallOptions) (*state.RecallResult, error) {
	if h.store == nil {
		return nil, state.ErrSessionNotFound
	}
	callerBotID = strings.TrimSpace(callerBotID)
	zzIf(opts.BotID == "" && callerBotID != "" && (opts.SessionID == "" || strings.EqualFold(opts.SessionID, "previous")), func() { opts.BotID = callerBotID })
	if opts.BotID != "" && opts.BotID != "*" && h.isPrivateFor(opts.BotID, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q sessions are private", ErrForbidden, opts.BotID)
	}
	res, err := h.store.RecallSession(opts)
	if err != nil {
		return nil, err
	}
	if h.isPrivateFor(res.Session.BotID, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q sessions are private", ErrForbidden, res.Session.BotID)
	}
	if !opts.SkipRecallTrack && !strings.EqualFold(strings.TrimSpace(res.Session.Status), "active") {
		h.trackPostRotationRecall(callerBotID, res.Session.BotID, res.Session.SessionID)
	}
	return res, nil
}
func (h *Hub) trackPostRotationRecall(callerBotID, targetBotID, targetSessionID string) {
	if h == nil || h.store == nil || callerBotID == "" || targetBotID != "" && targetBotID != "*" && targetBotID != callerBotID {
		return
	}
	active, ok := h.store.Get(callerBotID)
	if !ok || active.ID == "" || active.TurnCount > 2 {
		return
	}
	sid := strings.TrimSpace(targetSessionID)
	if sid != "" && (sid == active.ID || (active.RuntimeSessionID != "" && sid == active.RuntimeSessionID) || strings.EqualFold(sid, "active") || strings.EqualFold(sid, "current")) {
		return
	}
	_ = h.store.MarkRecentRotationRecalled(callerBotID, active.ID)
}
func (h *Hub) SearchMessages(callerBotID string, restrictedDevice bool, opts state.HistorySearchOptions) (*state.HistorySearchResult, error) {
	queryTrimmed := strings.TrimSpace(opts.Query)
	if queryTrimmed == "" || h == nil || h.store == nil {
		return &state.HistorySearchResult{Query: queryTrimmed, Hits: []state.HistoryHit{}}, nil
	}
	callerBotID = strings.TrimSpace(callerBotID)
	botFilter := strings.TrimSpace(opts.BotID)

	if botFilter != "" && botFilter != "*" {
		h.lanesMu.RLock()
		lane := h.lanes[botFilter]
		var active, isPrivate bool
		if lane != nil {
			active = true
			isPrivate = lane.bot.PrivateSessions
		}
		h.lanesMu.RUnlock()
		if !active {
			return &state.HistorySearchResult{Query: queryTrimmed, Hits: []state.HistoryHit{}}, nil
		}
		if (restrictedDevice && isPrivate) || (callerBotID != "" && botFilter != callerBotID && isPrivate) {
			return nil, fmt.Errorf("%w: bot %q sessions are private", ErrForbidden, botFilter)
		}
		opts.BotID = botFilter
		opts.AllowedBotIDs = nil
	} else {
		h.lanesMu.RLock()
		visibleActive := make([]string, 0, len(h.order))
		for _, id := range h.order {
			lane := h.lanes[id]
			if lane == nil {
				continue
			}
			isPrivate := lane.bot.PrivateSessions
			if restrictedDevice && isPrivate {
				continue
			}
			if callerBotID != "" && id != callerBotID && isPrivate {
				continue
			}
			visibleActive = append(visibleActive, id)
		}
		h.lanesMu.RUnlock()
		if len(visibleActive) == 0 {
			return &state.HistorySearchResult{Query: queryTrimmed, Hits: []state.HistoryHit{}}, nil
		}
		opts.BotID = "*"
		opts.AllowedBotIDs = visibleActive
	}
	if opts.Limit <= 0 {
		opts.Limit = 20
	}
	opts.Limit = min(opts.Limit, 50)
	if opts.MaxChars <= 0 {
		opts.MaxChars = 140
	}
	opts.MaxChars = min(opts.MaxChars, 500)
	opts.SkipRecallTrack = true
	return h.store.SearchHistory(opts)
}

func (h *Hub) SearchHistory(callerBotID string, opts state.HistorySearchOptions) (*state.HistorySearchResult, error) {
	queryTrimmed := strings.TrimSpace(opts.Query)
	if h.store == nil {
		return &state.HistorySearchResult{Query: queryTrimmed, Hits: []state.HistoryHit{}}, nil
	}
	callerBotID = strings.TrimSpace(callerBotID)
	botFilter := strings.TrimSpace(opts.BotID)
	if botFilter == "" && callerBotID != "" {
		botFilter = callerBotID
		opts.BotID = botFilter
	}
	if botFilter != "" && botFilter != "*" && h.isPrivateFor(botFilter, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q sessions are private", ErrForbidden, botFilter)
	}
	if privExcluded := h.privateBotIDsExcept(callerBotID); len(privExcluded) > 0 {
		opts.ExcludedBotIDs = append(opts.ExcludedBotIDs, privExcluded...)
	}
	if !opts.SkipRecallTrack {
		h.trackPostRotationRecall(callerBotID, botFilter, strings.TrimSpace(opts.SessionID))
	}
	lexRes, err := h.store.SearchHistory(opts)
	if err != nil {
		return nil, err
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 10
	}
	sessionTrimmed := strings.TrimSpace(opts.SessionID)
	res := lexRes
	if h.memory != nil && h.memory.EmbeddingReady() && queryTrimmed != "" {
		vecSessionID := sessionTrimmed
		if vecSessionID != "" {
			if rec, ok := h.store.GetSessionByID(vecSessionID); ok && rec.ID != "" {
				vecSessionID = rec.ID
			}
		}
		vecCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		vecHits, vecErr := h.memory.SearchHistoryVector(vecCtx, memory.SessionVectorSearchOpts{Query: opts.Query, BotID: opts.BotID, ExcludedBotIDs: opts.ExcludedBotIDs, SessionID: vecSessionID, Before: opts.Before, After: opts.After, Limit: limit})
		cancel()
		if vecErr == nil && len(vecHits) > 0 {
			type fusedHit struct {
				hit   state.HistoryHit
				score float64
			}
			byID := make(map[string]*fusedHit, len(lexRes.Hits)+len(vecHits))
			const rrfK = 40.0
			for i, hit := range lexRes.Hits {
				byID[hit.MessageID] = &fusedHit{hit: hit, score: 1.0 / (rrfK + float64(i+1))}
			}
			for i, vh := range vecHits {
				vecScore := (1.0 / (rrfK + float64(i+1))) * (0.7 + 0.6*vh.Score)
				if existing, ok := byID[vh.MessageID]; ok {
					existing.score += vecScore
					continue
				}
				byID[vh.MessageID] = &fusedHit{hit: state.HistoryHit{MessageID: vh.MessageID, SessionID: vh.SessionID, BotID: vh.BotID, Turn: vh.Turn, Role: "user", Excerpt: vh.Excerpt, CreatedAt: vh.CreatedAt}, score: vecScore}
			}
			merged := make([]*fusedHit, 0, len(byID))
			for _, item := range byID {
				merged = append(merged, item)
			}
			sort.SliceStable(merged, func(i, j int) bool {
				if merged[i].score != merged[j].score {
					return merged[i].score > merged[j].score
				}
				return merged[i].hit.CreatedAt > merged[j].hit.CreatedAt
			})
			hasMore := lexRes.HasMore || len(merged) > limit
			if len(merged) > limit {
				merged = merged[:limit]
			}
			outHits := make([]state.HistoryHit, len(merged))
			for i, m := range merged {
				outHits[i] = m.hit
			}
			total := lexRes.Total
			if len(byID) > total {
				total = len(byID)
			}
			res = &state.HistorySearchResult{Query: lexRes.Query, Total: total, Returned: len(outHits), HasMore: hasMore, Hits: outHits}
		}
	}
	h.annotateAndFuseCompactionBlocks(res, opts, queryTrimmed, sessionTrimmed, limit)
	return res, nil
}

func (h *Hub) annotateAndFuseCompactionBlocks(res *state.HistorySearchResult, opts state.HistorySearchOptions, queryTrimmed, sessionTrimmed string, limit int) {
	if h == nil || h.store == nil || res == nil {
		return
	}
	wantFuse := queryTrimmed != "" && sessionTrimmed == ""
	var seenSession map[string]struct{}
	if len(res.Hits) > 0 {
		seenSession = make(map[string]struct{}, len(res.Hits))
		sessIDs := make([]string, 0, len(res.Hits))
		for i := range res.Hits {
			sid := res.Hits[i].SessionID
			if sid == "" {
				continue
			}
			if _, dup := seenSession[sid]; !dup {
				seenSession[sid] = struct{}{}
				sessIDs = append(sessIDs, sid)
			}
		}
		if len(sessIDs) > 0 {
			if blockMetaBySession := h.store.LookupBlocksBySessionIDs(sessIDs); len(blockMetaBySession) > 0 {
				for i := range res.Hits {
					if meta, ok := blockMetaBySession[res.Hits[i].SessionID]; ok {
						res.Hits[i].BlockID = meta.ID
						res.Hits[i].BlockTopic = meta.Topic
					}
				}
			}
		}
	}
	if !wantFuse {
		return
	}
	blockHits, err := h.store.SearchCompactionBlocks(opts.BotID, opts.ExcludedBotIDs, queryTrimmed, limit)
	if err != nil || len(blockHits) == 0 {
		return
	}
	if seenSession == nil {
		seenSession = make(map[string]struct{}, len(blockHits))
	}
	seenBlock := make(map[string]struct{}, len(res.Hits)+len(blockHits))
	for i := range res.Hits {
		if bid := res.Hits[i].BlockID; bid != "" {
			seenBlock[bid] = struct{}{}
		}
	}
	added := 0
	for i := range blockHits {
		bh := &blockHits[i]
		if _, dupBlock := seenBlock[bh.BlockID]; dupBlock {
			continue
		}
		if bh.SessionID != "" {
			if _, dupSess := seenSession[bh.SessionID]; dupSess {
				continue
			}
			seenSession[bh.SessionID] = struct{}{}
		}
		seenBlock[bh.BlockID] = struct{}{}
		if len(res.Hits) < limit {
			res.Hits = append(res.Hits, state.HistoryHit{
				MessageID:  "block:" + bh.BlockID,
				SessionID:  bh.SessionID,
				BotID:      bh.BotID,
				Role:       "compaction_block",
				Excerpt:    bh.Excerpt,
				CreatedAt:  bh.CreatedAt,
				BlockID:    bh.BlockID,
				BlockTopic: bh.Topic,
			})
		} else {
			res.HasMore = true
		}
		added++
	}
	if added > 0 {
		res.Total += added
		res.Returned = len(res.Hits)
	}
}

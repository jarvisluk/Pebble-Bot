package hub

import (
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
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
}

func (h *Hub) ResetSession(botID string) (state.SessionRecord, bool, error) {
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return state.SessionRecord{}, false, fmt.Errorf("bot %q not found", botID)
	}
	lane.sessionGen.Add(1)
	lane.rotateMu.Lock()
	lane.pendingRotate = false
	lane.pendingHandoff = ""
	lane.rotateMu.Unlock()
	lane.clearInjectedProjectContext()

	lane.cancelMu.Lock()
	cancel := lane.cancel
	lane.cancelMu.Unlock()
	if cancel != nil {
		cancel(errTurnUserStopped)
		h.desktop.CancelTakeoversByBot(botID)
	}
	lane.enqueueMu.Lock()
	h.drainQueuedLaneJobsWithErr(lane, errTurnUserStopped)
	lane.enqueueMu.Unlock()
	if h.cancelIsolatedByBot(botID) > 0 {
		h.desktop.CancelTakeoversByBot(botID)
	}
	h.CancelApprovalsByBot(botID)
	h.clearSessionAllow(botID)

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
	note := strings.TrimSpace(handoffNote)
	if deferUntilTurnEnd && lane.busy.Load() {
		lane.rotateMu.Lock()
		lane.pendingRotate = true
		lane.pendingHandoff = note
		lane.rotateMu.Unlock()
		rec, _ := h.store.Get(botID)
		return &RotateResult{Deferred: true, SessionID: rec.ID}, nil
	}

	lane.sessionGen.Add(1)
	lane.rotateMu.Lock()
	lane.pendingRotate = false
	lane.pendingHandoff = ""
	lane.rotateMu.Unlock()
	lane.clearInjectedProjectContext()
	h.CancelApprovalsByBot(botID)
	h.clearSessionAllow(botID)

	prev, existed, err := h.store.ArchiveActive(botID, "reset", "", note)
	if err != nil {
		return nil, err
	}
	h.InvalidateBotStatusCache(botID)
	if h.store != nil {
		_ = h.store.DismissPendingReceipts(botID)
	}
	if existed {
		h.appendMessage(state.ChatMessage{
			BotID:     botID,
			SessionID: prev.ID,
			Role:      "system",
			From:      "system",
			Text:      fmt.Sprintf("Session archived (%s). The next turn will start a new session.", prev.ID),
		})
		h.emitStatus(lane)
		if note == "" && prev.TurnCount >= 3 {
			h.triggerSessionFlushAsync(botID, prev.ID, "session_rotate")
		}
	}
	return &RotateResult{Rotated: existed, SessionID: prev.ID}, nil
}

func (h *Hub) privateBotIDsExcept(callerBotID string) []string {
	if callerBotID == "" {
		return nil
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	var excluded []string
	for id, lane := range h.lanes {
		if id != callerBotID && lane.bot.PrivateSessions {
			excluded = append(excluded, id)
		}
	}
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
	if botFilter == "" && callerBotID != "" {
		botFilter = callerBotID
		opts.BotID = botFilter
	}
	if botFilter != "" && botFilter != "*" && h.isPrivateFor(botFilter, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q sessions are private", ErrForbidden, botFilter)
	}
	opts.ExcludedBotIDs = append(opts.ExcludedBotIDs, h.privateBotIDsExcept(callerBotID)...)
	return h.store.ListSessions(opts)
}

func (h *Hub) RecallSession(callerBotID string, opts state.RecallOptions) (*state.RecallResult, error) {
	if h.store == nil {
		return nil, state.ErrSessionNotFound
	}
	callerBotID = strings.TrimSpace(callerBotID)
	if opts.BotID == "" && callerBotID != "" && (opts.SessionID == "" || strings.EqualFold(opts.SessionID, "previous")) {
		opts.BotID = callerBotID
	}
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
	h.trackPostRotationRecall(callerBotID, res.Session.BotID)
	return res, nil
}

func (h *Hub) trackPostRotationRecall(callerBotID, targetBotID string) {
	if h == nil || h.store == nil || callerBotID == "" {
		return
	}
	if targetBotID != "" && targetBotID != "*" && targetBotID != callerBotID {
		return
	}
	if active, ok := h.store.Get(callerBotID); ok && active.ID != "" && active.TurnCount <= 2 {
		_ = h.store.MarkRecentRotationRecalled(callerBotID, active.ID)
	}
}

func (h *Hub) SearchHistory(callerBotID string, opts state.HistorySearchOptions) (*state.HistorySearchResult, error) {
	if h.store == nil {
		return &state.HistorySearchResult{
			Query: strings.TrimSpace(opts.Query),
			Hits:  []state.HistoryHit{},
		}, nil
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
	opts.ExcludedBotIDs = append(opts.ExcludedBotIDs, h.privateBotIDsExcept(callerBotID)...)
	h.trackPostRotationRecall(callerBotID, botFilter)

	lexRes, err := h.store.SearchHistory(opts)
	if err != nil {
		return nil, err
	}
	if h.memory == nil || !h.memory.EmbeddingReady() || strings.TrimSpace(opts.Query) == "" {
		return lexRes, nil
	}

	limit := opts.Limit
	if limit <= 0 {
		limit = 10
	}
	vecSessionID := strings.TrimSpace(opts.SessionID)
	if vecSessionID != "" {
		if rec, ok := h.store.GetSessionByID(vecSessionID); ok && rec.ID != "" {
			vecSessionID = rec.ID
		}
	}
	vecCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	vecHits, vecErr := h.memory.SearchHistoryVector(vecCtx, memory.SessionVectorSearchOpts{
		Query:          opts.Query,
		BotID:          opts.BotID,
		ExcludedBotIDs: opts.ExcludedBotIDs,
		SessionID:      vecSessionID,
		Before:         opts.Before,
		After:          opts.After,
		Limit:          limit,
	})
	cancel()
	if vecErr != nil || len(vecHits) == 0 {
		return lexRes, nil
	}

	type fusedHit struct {
		hit   state.HistoryHit
		score float64
	}
	byID := make(map[string]*fusedHit, len(lexRes.Hits)+len(vecHits))
	const rrfK = 40.0
	for i, hit := range lexRes.Hits {
		byID[hit.MessageID] = &fusedHit{
			hit:   hit,
			score: 1.0 / (rrfK + float64(i+1)),
		}
	}
	for i, vh := range vecHits {
		vecScore := (1.0 / (rrfK + float64(i+1))) * (0.7 + 0.6*vh.Score)
		if existing, ok := byID[vh.MessageID]; ok {
			existing.score += vecScore
			continue
		}
		byID[vh.MessageID] = &fusedHit{
			hit: state.HistoryHit{
				MessageID: vh.MessageID,
				SessionID: vh.SessionID,
				BotID:     vh.BotID,
				Turn:      vh.Turn,
				Role:      "user",
				Excerpt:   vh.Excerpt,
				CreatedAt: vh.CreatedAt,
			},
			score: vecScore,
		}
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
	return &state.HistorySearchResult{
		Query:    lexRes.Query,
		Total:    total,
		Returned: len(outHits),
		HasMore:  hasMore,
		Hits:     outHits,
	}, nil
}

package hub

import (
	"bot-hub/internal/state"
	"fmt"
	"strings"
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
	return res, nil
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
	return h.store.SearchHistory(opts)
}

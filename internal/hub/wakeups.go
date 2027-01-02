package hub

import (
	"bot-hub/internal/state"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

const (
	StaleOneShotThreshold           = 24 * time.Hour
	WakeupReasonStaleConfirmPending = "stale_confirm_pending"
)

var ErrWakeupNotFound = state.ErrWakeupNotFound

func isStaleOverdueWakeup(w state.DeferredWakeup, now time.Time) bool {
	if strings.TrimSpace(w.FireAt) == "" || len(w.WaitTargets) > 0 {
		return false
	}
	ft, err := parseWakeupTime(w.FireAt)
	if err != nil {
		return false
	}
	return now.Sub(ft.UTC()) > StaleOneShotThreshold
}

func (h *Hub) requestStaleWakeupConfirmation(w state.DeferredWakeup, now time.Time) bool {
	if h == nil || h.store == nil || h.isClosed() || w.Status != state.WakeupStatusPending {
		return false
	}
	h.stopWakeupTimer(w.ID)
	if w.TriggerReason == WakeupReasonStaleConfirmPending {
		return false
	}
	w.TriggerReason = WakeupReasonStaleConfirmPending
	w.UpdatedAt = now.UTC().Format(state.FixedWidthUTCFormat)
	if err := h.store.UpdateDeferredWakeup(w); err != nil {
		return false
	}
	h.publishMeshLedgerWakeup(w)
	h.broadcastWakeupsUpdated(w.TargetKind, w.TargetID)

	ownerBotID := h.wakeupOwnerBotID(w.TargetKind, w.TargetID)
	if ownerBotID == "" || !h.hasBot(ownerBotID) {
		return true
	}
	scheduledStr := w.FireAt
	if ft, err := parseWakeupTime(w.FireAt); err == nil {
		scheduledStr = ft.In(h.DefaultLocation()).Format("2006-01-02 15:04")
	}
	summary := state.CleanAutoTitle(w.Prompt, 140)
	fields := []state.ChatCardField{
		{Label: "Scheduled at", Value: scheduledStr},
	}
	if summary != "" {
		fields = append(fields, state.ChatCardField{Label: "Prompt", Value: summary})
	}
	wakeFalse := false
	_, _ = h.CreateChatCard(ownerBotID, ChatCardCreateRequest{
		Kind:          "confirm",
		Code:          CardCodeStaleWakeupConfirm,
		Badge:         "Overdue > 24h",
		Title:         "Overdue scheduled wakeup",
		Description:   "This one-shot wakeup is more than 24 hours past its scheduled time. Choose whether to run it now or cancel it.",
		Fields:        fields,
		WakeOnResolve: &wakeFalse,
		ClientMsgID:   "stale_wakeup_confirm:" + w.ID,
		Actions: []state.ChatCardAction{
			{ID: "cancel", Label: "Cancel", Style: "secondary", Kind: "stale_wakeup_cancel", Payload: map[string]any{"wakeupId": w.ID}},
			{ID: "run_now", Label: "Run now", Style: "primary", Kind: "stale_wakeup_run", Payload: map[string]any{"wakeupId": w.ID}},
		},
	})
	return true
}

type ScheduleWakeupRequest struct {
	TargetKind      string                   `json:"targetKind"`
	TargetID        string                   `json:"targetId"`
	WaitTargets     []state.WakeupWaitTarget `json:"waitTargets,omitempty"`
	WaitMode        string                   `json:"waitMode,omitempty"`
	DelaySec        int                      `json:"delaySec,omitempty"`
	FireAt          string                   `json:"fireAt,omitempty"`
	TimeoutSec      int                      `json:"timeoutSec,omitempty"`
	TimeoutAt       string                   `json:"timeoutAt,omitempty"`
	Prompt          string                   `json:"prompt"`
	PassSummary     *bool                    `json:"passSummary,omitempty"`
	Hop             int                      `json:"hop,omitempty"`
	CreatedByBotID  string                   `json:"createdByBotId,omitempty"`
	CreatedByTaskID string                   `json:"createdByTaskId,omitempty"`
}

type ScheduleWakeupResult struct {
	Wakeup           state.DeferredWakeup `json:"wakeup"`
	FiredImmediately bool                 `json:"firedImmediately"`
}

func (h *Hub) ScheduleWakeup(ctx context.Context, callerBotID string, req ScheduleWakeupRequest) (ScheduleWakeupResult, error) {
	if h.isClosed() {
		return ScheduleWakeupResult{}, ErrHubClosed
	}
	if h.store == nil {
		return ScheduleWakeupResult{}, errors.New("state store unavailable")
	}
	callerBotID = strings.TrimSpace(callerBotID)
	createdByBotID := cmp.Or(strings.TrimSpace(req.CreatedByBotID), callerBotID)
	createdByTaskID := strings.TrimSpace(req.CreatedByTaskID)
	if ctx != nil {
		if createdByTaskID == "" {
			createdByTaskID = callerTaskIDFromContext(ctx)
		}
		if createdByBotID == "" {
			createdByBotID = callerBotIDFromContext(ctx)
		}
	}

	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return ScheduleWakeupResult{}, errors.New("prompt is required")
	}

	targetKind := strings.ToLower(strings.TrimSpace(req.TargetKind))
	targetID := strings.TrimSpace(req.TargetID)
	if targetKind == "" {
		if targetID != "" && strings.HasPrefix(targetID, "tsk_") {
			targetKind = state.WakeupTargetTask
		} else {
			targetKind = state.WakeupTargetBot
		}
	}
	if targetKind == state.WakeupTargetBot && targetID == "" {
		targetID = createdByBotID
	}
	if targetKind != state.WakeupTargetBot && targetKind != state.WakeupTargetTask {
		return ScheduleWakeupResult{}, fmt.Errorf("invalid targetKind %q (expected 'bot' or 'task')", targetKind)
	}
	if targetID == "" {
		return ScheduleWakeupResult{}, errors.New("targetId is required")
	}

	// Validate target existence and privacy.
	switch targetKind {
	case state.WakeupTargetBot:
		if _, ok := h.GetBot(targetID); !ok {
			return ScheduleWakeupResult{}, fmt.Errorf("bot %q not found: %w", targetID, ErrBotNotFound)
		}
		if h.isPrivateFor(targetID, callerBotID) {
			return ScheduleWakeupResult{}, fmt.Errorf("%w: bot %q is private", ErrForbidden, targetID)
		}
	case state.WakeupTargetTask:
		task, ok, err := h.store.GetBotTask(targetID)
		if err != nil {
			return ScheduleWakeupResult{}, err
		}
		if !ok {
			return ScheduleWakeupResult{}, fmt.Errorf("task %q not found: %w", targetID, state.ErrTaskNotFound)
		}
		if task.Status == state.TaskStatusCancelled {
			return ScheduleWakeupResult{}, errors.New("cannot schedule wakeup for cancelled task")
		}
		if h.isPrivateFor(task.BotID, callerBotID) {
			return ScheduleWakeupResult{}, fmt.Errorf("%w: task %q belongs to a private bot", ErrForbidden, targetID)
		}
	}

	// Enforce hop limit.
	hop := h.effectiveCallerHop(createdByBotID, createdByTaskID, req.Hop)
	if hop >= MaxBotHopDepth {
		return ScheduleWakeupResult{}, fmt.Errorf("wakeup hop depth limit (%d) exceeded", MaxBotHopDepth)
	}

	waitMode := strings.ToLower(strings.TrimSpace(req.WaitMode))
	if waitMode == "" {
		waitMode = state.WakeupWaitModeAll
	}
	if waitMode != state.WakeupWaitModeAll && waitMode != state.WakeupWaitModeAny {
		return ScheduleWakeupResult{}, fmt.Errorf("invalid waitMode %q (expected 'all' or 'any')", waitMode)
	}

	now := h.now().UTC()
	var fireAtStr, timeoutAtStr string
	var fireAtTime time.Time
	var hasFireAt bool

	if rawFire := strings.TrimSpace(req.FireAt); rawFire != "" {
		t, err := parseWakeupTime(rawFire)
		if err != nil {
			return ScheduleWakeupResult{}, fmt.Errorf("invalid fireAt: %w", err)
		}
		fireAtTime = t.UTC()
		fireAtStr = fireAtTime.Format(time.RFC3339Nano)
		hasFireAt = true
	} else if req.DelaySec > 0 {
		fireAtTime = now.Add(time.Duration(req.DelaySec) * time.Second)
		fireAtStr = fireAtTime.Format(time.RFC3339Nano)
		hasFireAt = true
	}

	if rawTimeout := strings.TrimSpace(req.TimeoutAt); rawTimeout != "" {
		t, err := parseWakeupTime(rawTimeout)
		if err != nil {
			return ScheduleWakeupResult{}, fmt.Errorf("invalid timeoutAt: %w", err)
		}
		timeoutAtStr = t.UTC().Format(time.RFC3339Nano)
	} else if req.TimeoutSec > 0 {
		timeoutAtStr = now.Add(time.Duration(req.TimeoutSec) * time.Second).Format(time.RFC3339Nano)
	}

	if len(req.WaitTargets) == 0 && !hasFireAt {
		return ScheduleWakeupResult{}, errors.New("at least one of waitTargets, delaySec, or fireAt is required")
	}

	// Normalize & check-on-register for waitTargets.
	resolvedTargets := make([]state.WakeupWaitTarget, 0, len(req.WaitTargets))
	for _, rawWT := range req.WaitTargets {
		wt, err := h.resolveAndCheckWaitTarget(callerBotID, rawWT)
		if err != nil {
			return ScheduleWakeupResult{}, err
		}
		resolvedTargets = append(resolvedTargets, wt)
	}

	// Cycle detection (DFS over incremental in-memory pending dependency graph).
	if len(resolvedTargets) > 0 {
		hasCycle, err := h.hasWakeupDependencyCycle(targetKind, targetID, resolvedTargets)
		if err != nil {
			return ScheduleWakeupResult{}, err
		}
		if hasCycle {
			return ScheduleWakeupResult{}, errors.New("dependency cycle detected in deferred wakeups")
		}
	}

	passSummary := true
	if req.PassSummary != nil {
		passSummary = *req.PassSummary
	}

	nowStr := now.Format(time.RFC3339Nano)
	w, err := h.store.CreateDeferredWakeup(state.DeferredWakeup{
		TargetKind:      targetKind,
		TargetID:        targetID,
		WaitTargets:     resolvedTargets,
		WaitMode:        waitMode,
		FireAt:          fireAtStr,
		TimeoutAt:       timeoutAtStr,
		Prompt:          prompt,
		PassSummary:     passSummary,
		Status:          state.WakeupStatusPending,
		Hop:             hop,
		CreatedByBotID:  createdByBotID,
		CreatedByTaskID: createdByTaskID,
		CreatedAt:       nowStr,
		UpdatedAt:       nowStr,
		OriginHost:      h.selfCanonicalScheduleID(),
	})
	if err != nil {
		return ScheduleWakeupResult{}, err
	}
	h.publishMeshLedgerWakeup(w)

	// Check-on-register immediate satisfaction.
	if len(w.WaitTargets) > 0 && waitTargetsSatisfied(w.WaitTargets, w.WaitMode) {
		fired, ok, fErr := h.fireWakeup(w.ID, state.WakeupStatusFired, "satisfied_on_register")
		if fErr != nil {
			return ScheduleWakeupResult{}, fErr
		}
		if ok {
			return ScheduleWakeupResult{Wakeup: fired, FiredImmediately: true}, nil
		}
		return ScheduleWakeupResult{Wakeup: w, FiredImmediately: true}, nil
	}
	if len(w.WaitTargets) == 0 && hasFireAt && !fireAtTime.After(now) {
		fired, ok, fErr := h.fireWakeup(w.ID, state.WakeupStatusFired, "timer")
		if fErr != nil {
			return ScheduleWakeupResult{}, fErr
		}
		if ok {
			return ScheduleWakeupResult{Wakeup: fired, FiredImmediately: true}, nil
		}
		return ScheduleWakeupResult{Wakeup: w, FiredImmediately: true}, nil
	}

	h.armWakeupTimer(w)
	h.broadcastWakeupsUpdated(w.TargetKind, w.TargetID)
	return ScheduleWakeupResult{Wakeup: w, FiredImmediately: false}, nil
}

func (h *Hub) ListWakeups(callerBotID string, filter state.WakeupListFilter) ([]state.DeferredWakeup, error) {
	if h.store == nil {
		return []state.DeferredWakeup{}, nil
	}
	callerBotID = strings.TrimSpace(callerBotID)
	if filter.TargetKind == state.WakeupTargetBot && filter.TargetID != "" {
		if h.isPrivateFor(filter.TargetID, callerBotID) {
			return nil, fmt.Errorf("%w: bot %q is private", ErrForbidden, filter.TargetID)
		}
	}
	if filter.TargetKind == state.WakeupTargetTask && filter.TargetID != "" {
		if task, ok, err := h.store.GetBotTask(filter.TargetID); err == nil && ok {
			if h.isPrivateFor(task.BotID, callerBotID) {
				return nil, fmt.Errorf("%w: task %q belongs to a private bot", ErrForbidden, filter.TargetID)
			}
		}
	}
	var (
		list []state.DeferredWakeup
		err  error
	)
	if filter.Status == state.WakeupStatusPending || strings.EqualFold(strings.TrimSpace(filter.Status), state.WakeupStatusPending) {
		list, err = h.store.ListPendingWakeupsReadOnly(filter.TargetKind, filter.TargetID, filter.Limit)
		if err == nil && list == nil {
			list = []state.DeferredWakeup{}
		}
	} else {
		list, err = h.store.ListDeferredWakeups(filter)
	}
	if err != nil {
		return nil, err
	}
	if callerBotID == "" {
		return list, nil
	}
	out := make([]state.DeferredWakeup, 0, len(list))
	for _, w := range list {
		ownerBot := h.wakeupOwnerBotID(w.TargetKind, w.TargetID)
		if ownerBot != "" && h.isPrivateFor(ownerBot, callerBotID) {
			continue
		}
		out = append(out, w)
	}
	return out, nil
}

func (h *Hub) FireWakeupNow(_ context.Context, callerBotID, id string) (state.DeferredWakeup, error) {
	if h.isClosed() {
		return state.DeferredWakeup{}, ErrHubClosed
	}
	if h.IsDraining() {
		return state.DeferredWakeup{}, ErrHubDraining
	}
	if h.store == nil {
		return state.DeferredWakeup{}, errors.New("state store unavailable")
	}
	id = strings.TrimSpace(id)
	cur, ok, err := h.store.GetDeferredWakeup(id)
	if err != nil {
		return state.DeferredWakeup{}, err
	}
	if !ok {
		return state.DeferredWakeup{}, ErrWakeupNotFound
	}
	if ownerBot := h.wakeupOwnerBotID(cur.TargetKind, cur.TargetID); ownerBot != "" && h.isPrivateFor(ownerBot, strings.TrimSpace(callerBotID)) {
		return state.DeferredWakeup{}, fmt.Errorf("%w: wakeup %q belongs to a private bot", ErrForbidden, id)
	}
	if cur.Status != state.WakeupStatusPending {
		return cur, nil
	}
	fired, _, err := h.fireWakeup(id, state.WakeupStatusFired, "manual")
	if err != nil {
		return state.DeferredWakeup{}, err
	}
	h.notifyLocalLiveEvent(Event{
		Type:    "wakeup_stopped",
		BotID:   h.wakeupOwnerBotID(fired.TargetKind, fired.TargetID),
		Payload: map[string]any{"id": id, "status": fired.Status},
	})
	return fired, nil
}

func (h *Hub) CancelWakeup(callerBotID, id string) (state.DeferredWakeup, error) {
	if h.store == nil {
		return state.DeferredWakeup{}, errors.New("state store unavailable")
	}
	id = strings.TrimSpace(id)
	cur, ok, err := h.store.GetDeferredWakeup(id)
	if err != nil {
		return state.DeferredWakeup{}, err
	}
	if !ok {
		return state.DeferredWakeup{}, ErrWakeupNotFound
	}
	if ownerBot := h.wakeupOwnerBotID(cur.TargetKind, cur.TargetID); ownerBot != "" && h.isPrivateFor(ownerBot, strings.TrimSpace(callerBotID)) {
		return state.DeferredWakeup{}, fmt.Errorf("%w: wakeup %q belongs to a private bot", ErrForbidden, id)
	}
	h.stopWakeupTimer(id)
	updated, transitioned, err := h.store.CancelDeferredWakeup(id)
	if err != nil {
		return state.DeferredWakeup{}, err
	}
	if transitioned {
		h.publishMeshLedgerWakeup(updated)
		h.broadcastWakeupsUpdated(updated.TargetKind, updated.TargetID)
		h.notifyLocalLiveEvent(Event{
			Type:    "wakeup_stopped",
			BotID:   h.wakeupOwnerBotID(updated.TargetKind, updated.TargetID),
			Payload: map[string]any{"id": id, "status": updated.Status},
		})
	}
	return updated, nil
}

func (h *Hub) resolveAndCheckWaitTarget(callerBotID string, raw state.WakeupWaitTarget) (state.WakeupWaitTarget, error) {
	wt := state.WakeupWaitTarget{
		Kind:    strings.ToLower(strings.TrimSpace(raw.Kind)),
		ID:      strings.TrimSpace(raw.ID),
		Label:   strings.TrimSpace(raw.Label),
		BotID:   strings.TrimSpace(raw.BotID),
		MinTurn: raw.MinTurn,
	}
	if wt.ID == "" {
		return state.WakeupWaitTarget{}, errors.New("waitTarget id is required")
	}
	switch wt.Kind {
	case state.WakeupWaitKindBot:
		bot, ok := h.GetBot(wt.ID)
		if !ok {
			return state.WakeupWaitTarget{}, fmt.Errorf("waitTarget bot %q not found: %w", wt.ID, ErrBotNotFound)
		}
		if h.isPrivateFor(wt.ID, callerBotID) {
			return state.WakeupWaitTarget{}, fmt.Errorf("%w: waitTarget bot %q is private", ErrForbidden, wt.ID)
		}
		wt.BotID = wt.ID
		if wt.Label == "" {
			wt.Label = cmp.Or(bot.Name, bot.ID)
		}
		if !h.isBotLaneBusy(wt.ID) {
			if wt.MinTurn <= 0 {
				wt.Done = true
			} else if rec, ok := h.store.Get(wt.ID); ok && rec.TurnCount >= wt.MinTurn {
				wt.Done = true
			}
		}
	case state.WakeupWaitKindSession:
		sess, ok := h.store.GetSessionByID(wt.ID)
		if !ok {
			return state.WakeupWaitTarget{}, fmt.Errorf("waitTarget session %q not found: %w", wt.ID, state.ErrSessionNotFound)
		}
		if h.isPrivateFor(sess.BotID, callerBotID) {
			return state.WakeupWaitTarget{}, fmt.Errorf("%w: waitTarget session %q belongs to a private bot", ErrForbidden, wt.ID)
		}
		wt.BotID = sess.BotID
		if wt.Label == "" {
			if bot, ok := h.GetBot(sess.BotID); ok {
				wt.Label = cmp.Or(sess.Title, bot.Name, sess.BotID)
			} else {
				wt.Label = cmp.Or(sess.Title, sess.ID)
			}
		}
		if sess.Status != "active" {
			wt.Done = true
		} else if !h.isBotLaneBusy(sess.BotID) && (wt.MinTurn <= 0 || sess.TurnCount >= wt.MinTurn) {
			wt.Done = true
		}
	case state.WakeupWaitKindTask:
		task, ok, err := h.store.GetBotTask(wt.ID)
		if err != nil {
			return state.WakeupWaitTarget{}, err
		}
		if !ok {
			return state.WakeupWaitTarget{}, fmt.Errorf("waitTarget task %q not found: %w", wt.ID, state.ErrTaskNotFound)
		}
		if h.isPrivateFor(task.BotID, callerBotID) {
			return state.WakeupWaitTarget{}, fmt.Errorf("%w: waitTarget task %q belongs to a private bot", ErrForbidden, wt.ID)
		}
		wt.BotID = task.BotID
		if wt.Label == "" {
			wt.Label = cmp.Or(task.Title, task.Alias, task.ID)
		}
		if state.IsTaskTerminalStatus(task.Status) {
			wt.Done = true
		}
	default:
		return state.WakeupWaitTarget{}, fmt.Errorf("invalid waitTarget kind %q (expected 'bot', 'session', or 'task')", wt.Kind)
	}
	return wt, nil
}

func wakeupNodeKey(kind, id string) string {
	return strings.ToLower(strings.TrimSpace(kind)) + ":" + strings.TrimSpace(id)
}

func waitTargetGraphKeys(wt state.WakeupWaitTarget) []string {
	switch wt.Kind {
	case state.WakeupWaitKindSession:
		keys := []string{wakeupNodeKey(state.WakeupWaitKindSession, wt.ID)}
		if wt.BotID != "" {
			keys = append(keys, wakeupNodeKey(state.WakeupTargetBot, wt.BotID))
		}
		return keys
	case state.WakeupWaitKindBot:
		return []string{wakeupNodeKey(state.WakeupTargetBot, wt.ID)}
	case state.WakeupWaitKindTask:
		return []string{wakeupNodeKey(state.WakeupTargetTask, wt.ID)}
	default:
		return []string{wakeupNodeKey(wt.Kind, wt.ID)}
	}
}

func (h *Hub) hasWakeupDependencyCycle(targetKind, targetID string, newWaitTargets []state.WakeupWaitTarget) (bool, error) {
	if h == nil || h.store == nil {
		return false, nil
	}
	return h.store.HasPendingWakeupCycle(targetKind, targetID, newWaitTargets)
}

func detectWakeupCycle(pending []state.DeferredWakeup, newTargetNode string, newWaitTargets []state.WakeupWaitTarget) bool {
	adj := make(map[string][]string, len(pending)+1)
	for _, w := range pending {
		if w.Status != state.WakeupStatusPending || len(w.WaitTargets) == 0 {
			continue
		}
		src := wakeupNodeKey(w.TargetKind, w.TargetID)
		for _, wt := range w.WaitTargets {
			adj[src] = append(adj[src], waitTargetGraphKeys(wt)...)
		}
	}
	for _, wt := range newWaitTargets {
		for _, dst := range waitTargetGraphKeys(wt) {
			if dst == newTargetNode {
				return true
			}
			// DFS from dst to see if we can reach newTargetNode.
			visited := map[string]bool{dst: true}
			stack := []string{dst}
			for len(stack) > 0 {
				cur := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				for _, next := range adj[cur] {
					if next == newTargetNode {
						return true
					}
					if !visited[next] {
						visited[next] = true
						stack = append(stack, next)
					}
				}
			}
		}
	}
	return false
}

func waitTargetsSatisfied(targets []state.WakeupWaitTarget, mode string) bool {
	if len(targets) == 0 {
		return false
	}
	if mode == state.WakeupWaitModeAny {
		for _, wt := range targets {
			if wt.Done {
				return true
			}
		}
		return false
	}
	for _, wt := range targets {
		if !wt.Done {
			return false
		}
	}
	return true
}

func parseWakeupTime(raw string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, raw)
}

// SetWakeupRemoteGrace overrides the grace delay before a non-origin peer fires
// a synced wakeup while its origin host still appears online (intended for tests).
func (h *Hub) SetWakeupRemoteGrace(d time.Duration) {
	if h == nil {
		return
	}
	h.wakeupsMu.Lock()
	h.wakeupRemoteGrace = d
	h.wakeupsMu.Unlock()
}

func (h *Hub) effectiveWakeupRemoteGrace() time.Duration {
	if h == nil {
		return defaultWakeupRemoteGrace
	}
	h.wakeupsMu.Lock()
	d := h.wakeupRemoteGrace
	h.wakeupsMu.Unlock()
	if d <= 0 {
		return defaultWakeupRemoteGrace
	}
	return d
}

// SweepDueWakeupsForOfflineHost immediately evaluates all pending wakeups
// originated by offlineHostID (and any overdue synced wakeups) so surviving
// online hosts trigger due wakeups directly without ever missing a trigger.
func (h *Hub) SweepDueWakeupsForOfflineHost(offlineHostID string) []string {
	if h == nil || h.isClosed() || h.IsDraining() || h.store == nil {
		return nil
	}
	pending, err := h.store.ListDeferredWakeups(state.WakeupListFilter{
		Status: state.WakeupStatusPending,
		Limit:  500,
	})
	if err != nil || len(pending) == 0 {
		return nil
	}
	now := h.now().UTC()
	var firedIDs []string
	for _, w := range pending {
		if offlineHostID != "" && w.OriginHost != "" && !strings.EqualFold(strings.TrimSpace(w.OriginHost), strings.TrimSpace(offlineHostID)) {
			continue
		}
		if w.TimeoutAt != "" {
			if t, tErr := parseWakeupTime(w.TimeoutAt); tErr == nil && !t.After(now) {
				if _, ok, _ := h.fireWakeup(w.ID, state.WakeupStatusExpired, "timeout"); ok {
					firedIDs = append(firedIDs, w.ID)
				}
				continue
			}
		}
		if w.TriggerReason == WakeupReasonStaleConfirmPending {
			continue
		}
		if isStaleOverdueWakeup(w, now) {
			h.requestStaleWakeupConfirmation(w, now)
			continue
		}
		if w.FireAt != "" {
			if t, tErr := parseWakeupTime(w.FireAt); tErr == nil && !t.After(now) {
				if _, ok, _ := h.fireWakeup(w.ID, state.WakeupStatusFired, "failover_timer"); ok {
					firedIDs = append(firedIDs, w.ID)
				}
				continue
			}
		}
		h.armWakeupTimer(w)
	}
	return firedIDs
}

func (h *Hub) armWakeupTimer(w state.DeferredWakeup) {
	if h == nil || h.isClosed() || w.Status != state.WakeupStatusPending || w.TriggerReason == WakeupReasonStaleConfirmPending {
		return
	}
	var deadline time.Time
	var fireStatus, fireReason string

	if w.TimeoutAt != "" {
		if t, err := parseWakeupTime(w.TimeoutAt); err == nil {
			deadline = t
			fireStatus = state.WakeupStatusExpired
			fireReason = "timeout"
		}
	}
	if w.FireAt != "" {
		if t, err := parseWakeupTime(w.FireAt); err == nil {
			if deadline.IsZero() || t.Before(deadline) {
				deadline = t
				fireStatus = state.WakeupStatusFired
				fireReason = "timer"
			}
		}
	}
	if deadline.IsZero() {
		return
	}

	now := h.now().UTC()
	if isStaleOverdueWakeup(w, now) {
		h.requestStaleWakeupConfirmation(w, now)
		return
	}
	selfHost := h.selfCanonicalScheduleID()
	origin := strings.TrimSpace(w.OriginHost)
	isRemoteOrigin := origin != "" && !strings.EqualFold(origin, selfHost)
	if isRemoteOrigin && h.isPeerHostOnline(origin) {
		// Give the origin host a short head start while it is online so it fires first;
		// if it goes offline or fails to fire, this online peer triggers right after grace.
		deadline = deadline.Add(h.effectiveWakeupRemoteGrace())
		if fireReason == "timer" {
			fireReason = "failover_timer"
		}
	}

	delay := deadline.Sub(now)
	if delay < 0 {
		delay = 0
	}

	id := w.ID
	h.wakeupsMu.Lock()
	if h.wakeupTimers == nil {
		h.wakeupTimers = make(map[string]hubTimer)
	}
	if old, ok := h.wakeupTimers[id]; ok && old != nil {
		old.Stop()
	}
	h.wakeupTimers[id] = h.startTimer(delay, func() {
		h.GoBackground(func() {
			if h.isClosed() || h.IsDraining() {
				return
			}
			_, _, _ = h.fireWakeup(id, fireStatus, fireReason)
		})
	})
	h.wakeupsMu.Unlock()
}

func (h *Hub) stopWakeupTimer(id string) {
	if h == nil {
		return
	}
	h.wakeupsMu.Lock()
	if t, ok := h.wakeupTimers[id]; ok && t != nil {
		t.Stop()
		delete(h.wakeupTimers, id)
	}
	h.wakeupsMu.Unlock()
}

func (h *Hub) stopAllWakeupTimers() {
	if h == nil {
		return
	}
	h.wakeupsMu.Lock()
	for id, t := range h.wakeupTimers {
		if t != nil {
			t.Stop()
		}
		delete(h.wakeupTimers, id)
	}
	h.wakeupsMu.Unlock()
}

func (h *Hub) onBotTurnFinished(botID, sessionID string, _ error) {
	if h == nil || h.store == nil || h.isClosed() || h.IsDraining() {
		return
	}
	botID = strings.TrimSpace(botID)
	sessionID = strings.TrimSpace(sessionID)
	if botID == "" {
		return
	}

	pending, needsSessionLookup, err := h.store.MatchPendingWakeupsForBotTurn(botID, sessionID)
	if err != nil {
		return
	}
	var (
		turnCount    int
		haveTurnInfo bool
	)
	if needsSessionLookup && sessionID == "" {
		if rec, ok := h.store.Get(botID); ok {
			sessionID = rec.ID
			turnCount = rec.TurnCount
			haveTurnInfo = true
		}
		pending, _, err = h.store.MatchPendingWakeupsForBotTurn(botID, sessionID)
		if err != nil {
			return
		}
	}
	if len(pending) == 0 {
		return
	}
	if !haveTurnInfo {
		if sessionID != "" {
			if rec, ok := h.store.GetSessionByID(sessionID); ok {
				turnCount = rec.TurnCount
			}
		} else if rec, ok := h.store.Get(botID); ok {
			sessionID = rec.ID
			turnCount = rec.TurnCount
		}
	}

	for _, w := range pending {
		if len(w.WaitTargets) == 0 {
			continue
		}
		changed := false
		for i := range w.WaitTargets {
			wt := &w.WaitTargets[i]
			if wt.Done {
				continue
			}
			matched := false
			switch wt.Kind {
			case state.WakeupWaitKindBot:
				matched = wt.ID == botID
			case state.WakeupWaitKindSession:
				matched = (sessionID != "" && wt.ID == sessionID) || (wt.BotID != "" && wt.BotID == botID)
			}
			if matched && (wt.MinTurn <= 0 || turnCount >= wt.MinTurn) {
				wt.Done = true
				changed = true
			}
		}
		if !changed {
			continue
		}
		if err := h.store.UpdateDeferredWakeup(w); err != nil {
			continue
		}
		h.publishMeshLedgerWakeup(w)
		if waitTargetsSatisfied(w.WaitTargets, w.WaitMode) {
			wid := w.ID
			h.GoBackground(func() {
				_, _, _ = h.fireWakeup(wid, state.WakeupStatusFired, "dependency_satisfied")
			})
		} else {
			h.broadcastWakeupsUpdated(w.TargetKind, w.TargetID)
		}
	}
}

func (h *Hub) onTaskSettled(task state.BotTask) {
	if h == nil || h.store == nil || h.isClosed() || h.IsDraining() {
		return
	}
	taskID := strings.TrimSpace(task.ID)
	if !state.IsTaskTerminalStatus(task.Status) || taskID == "" {
		return
	}
	pending, err := h.store.MatchPendingWakeupsForTask(taskID)
	if err != nil || len(pending) == 0 {
		return
	}
	for _, w := range pending {
		if len(w.WaitTargets) == 0 {
			continue
		}
		changed := false
		for i := range w.WaitTargets {
			wt := &w.WaitTargets[i]
			if wt.Done {
				continue
			}
			if wt.Kind == state.WakeupWaitKindTask && wt.ID == task.ID {
				wt.Done = true
				changed = true
			}
		}
		if !changed {
			continue
		}
		if err := h.store.UpdateDeferredWakeup(w); err != nil {
			continue
		}
		h.publishMeshLedgerWakeup(w)
		if waitTargetsSatisfied(w.WaitTargets, w.WaitMode) {
			wid := w.ID
			h.GoBackground(func() {
				_, _, _ = h.fireWakeup(wid, state.WakeupStatusFired, "dependency_satisfied")
			})
		} else {
			h.broadcastWakeupsUpdated(w.TargetKind, w.TargetID)
		}
	}
}

const defaultWakeupSweepTick = 20 * time.Second

func (h *Hub) SetWakeupSweepTick(d time.Duration) {
	if h == nil {
		return
	}
	h.wakeupsMu.Lock()
	h.wakeupSweepTick = d
	h.wakeupsMu.Unlock()
}

func (h *Hub) effectiveWakeupSweepTick() time.Duration {
	if h == nil {
		return defaultWakeupSweepTick
	}
	h.wakeupsMu.Lock()
	d := h.wakeupSweepTick
	h.wakeupsMu.Unlock()
	if d <= 0 {
		return defaultWakeupSweepTick
	}
	return d
}

func (h *Hub) startWakeupRecovery() {
	if h == nil || h.store == nil {
		return
	}
	// Since this Hub holds hub.instance.lock, no prior Hub process can finish any
	// wakeup left in 'delivering' state — recover them unconditionally on startup.
	if _, err := h.store.RecoverAllDeliveringWakeupsOnStartup(h.now().UTC(), state.DefaultWakeupMaxAttempts); err != nil {
		log.Printf("[wakeups] failed to recover delivering wakeups on startup: %v", err)
	}
	h.GoBackground(func() {
		// In cluster mode, wait for first-round cluster sync reconciliation
		// (bounded fallback timeout) so a rebooted/rejoining node never races
		// stale local wakeups already fired or cancelled by surviving peers.
		if !h.WaitClusterSyncReady(h.bgCtx) {
			return
		}
		if h.EventLog() != nil {
			h.SyncMeshLedger(h.bgCtx)
		}
		pending, err := h.store.ListDeferredWakeups(state.WakeupListFilter{
			Status: state.WakeupStatusPending,
			Limit:  500,
		})
		if err != nil {
			pending = nil
		}
		pendingTaskWakes, err := h.store.ListAllPendingTaskWakes()
		if err != nil {
			pendingTaskWakes = nil
		}
		if len(pending) > 0 || len(pendingTaskWakes) > 0 {
			h.recoverPendingWakeups(pending, pendingTaskWakes)
		}
		h.startWakeupSweeperLoop()
	})
}

func (h *Hub) startWakeupSweeperLoop() {
	if h == nil || h.store == nil {
		return
	}
	h.bgWG.Add(1)
	go func() {
		defer h.bgWG.Done()
		ticker := time.NewTicker(h.effectiveWakeupSweepTick())
		defer ticker.Stop()
		for {
			select {
			case <-h.bgCtx.Done():
				return
			case <-ticker.C:
				h.SweepWakeupsAt(h.now().UTC())
			}
		}
	}()
}

// SweepWakeupsAt reclaims expired 'delivering' wakeup leases and re-evaluates
// any recovered pending wakeups so no wakeup stays stranded in 'delivering' or
// loses its retry timer.
func (h *Hub) SweepWakeupsAt(now time.Time) {
	if h == nil || h.isClosed() || h.IsDraining() || h.store == nil {
		return
	}
	now = now.UTC()
	swept, err := h.store.SweepExpiredWakeupLeases(now, state.DefaultWakeupMaxAttempts)
	if err != nil {
		log.Printf("[wakeups] periodic lease sweep failed: %v", err)
		return
	}
	pending, pErr := h.store.ListDeferredWakeups(state.WakeupListFilter{
		Status: state.WakeupStatusPending,
		Limit:  500,
	})
	if pErr != nil || len(pending) == 0 {
		return
	}
	if swept > 0 {
		h.recoverPendingWakeups(pending, nil)
		return
	}
	// Also sweep any overdue wakeups whose origin host went offline.
	for _, w := range pending {
		origin := strings.TrimSpace(w.OriginHost)
		if origin == "" || strings.EqualFold(origin, h.selfCanonicalScheduleID()) {
			continue
		}
		if h.isPeerHostOnline(origin) {
			continue
		}
		if w.TriggerReason == WakeupReasonStaleConfirmPending {
			continue
		}
		if isStaleOverdueWakeup(w, now) {
			h.requestStaleWakeupConfirmation(w, now)
			continue
		}
		if w.FireAt != "" {
			if t, tErr := parseWakeupTime(w.FireAt); tErr == nil && !t.After(now) {
				_, _, _ = h.fireWakeup(w.ID, state.WakeupStatusFired, "failover_timer")
				continue
			}
		}
		if w.TimeoutAt != "" {
			if t, tErr := parseWakeupTime(w.TimeoutAt); tErr == nil && !t.After(now) {
				_, _, _ = h.fireWakeup(w.ID, state.WakeupStatusExpired, "timeout")
			}
		}
	}
}

func (h *Hub) recoverPendingWakeups(pending []state.DeferredWakeup, pendingTaskWakes []state.PendingTaskWakeRow) {
	if h == nil || h.store == nil || h.isClosed() || h.IsDraining() {
		return
	}
	h.recoverPendingTaskWakeRows(pendingTaskWakes)
	if len(pending) == 0 {
		return
	}
	now := h.now().UTC()
	for _, w := range pending {
		if h.isClosed() || h.IsDraining() || (h.bgCtx != nil && h.bgCtx.Err() != nil) {
			return
		}
		if w.NextRetryAt != "" {
			if retryAt, rErr := parseWakeupTime(w.NextRetryAt); rErr == nil && retryAt.After(now) {
				h.armWakeupRetryTimer(w.ID, w.NextRetryAt, cmp.Or(strings.TrimSpace(w.TriggerReason), "retry"))
				continue
			}
		}
		if len(w.WaitTargets) > 0 {
			changed := false
			for i := range w.WaitTargets {
				wt := &w.WaitTargets[i]
				if wt.Done {
					continue
				}
				switch wt.Kind {
				case state.WakeupWaitKindTask:
					if task, ok, gErr := h.store.GetBotTask(wt.ID); gErr == nil && ok && state.IsTaskTerminalStatus(task.Status) {
						wt.Done = true
						changed = true
					}
				case state.WakeupWaitKindBot:
					if !h.isBotLaneBusy(wt.ID) {
						if wt.MinTurn <= 0 {
							wt.Done = true
							changed = true
						} else if rec, ok := h.store.Get(wt.ID); ok && rec.TurnCount >= wt.MinTurn {
							wt.Done = true
							changed = true
						}
					}
				case state.WakeupWaitKindSession:
					if sess, ok := h.store.GetSessionByID(wt.ID); ok {
						if sess.Status != "active" || (!h.isBotLaneBusy(sess.BotID) && (wt.MinTurn <= 0 || sess.TurnCount >= wt.MinTurn)) {
							wt.Done = true
							changed = true
						}
					}
				}
			}
			if changed {
				_ = h.store.UpdateDeferredWakeup(w)
			}
			if waitTargetsSatisfied(w.WaitTargets, w.WaitMode) {
				_, _, _ = h.fireWakeup(w.ID, state.WakeupStatusFired, "recovery_dependency_satisfied")
				continue
			}
			if changed && w.TargetKind == state.WakeupTargetBot {
				h.InvalidateBotStatusCache(w.TargetID)
			}
		}
		if w.TimeoutAt != "" {
			if t, err := parseWakeupTime(w.TimeoutAt); err == nil && !t.After(now) {
				_, _, _ = h.fireWakeup(w.ID, state.WakeupStatusExpired, "timeout")
				continue
			}
		}
		if w.TriggerReason == WakeupReasonStaleConfirmPending {
			continue
		}
		if isStaleOverdueWakeup(w, now) {
			h.requestStaleWakeupConfirmation(w, now)
			continue
		}
		if w.FireAt != "" {
			if t, err := parseWakeupTime(w.FireAt); err == nil && !t.After(now) {
				selfHost := h.selfCanonicalScheduleID()
				origin := strings.TrimSpace(w.OriginHost)
				if origin != "" && !strings.EqualFold(origin, selfHost) && now.Before(t.Add(h.effectiveWakeupRemoteGrace())) {
					continue
				}
				_, _, _ = h.fireWakeup(w.ID, state.WakeupStatusFired, "timer")
				continue
			}
		}
		h.armWakeupTimer(w)
	}
}

func (h *Hub) armWakeupRetryTimer(id, nextRetryAt, triggerReason string) {
	if h == nil || h.isClosed() || h.IsDraining() || id == "" || nextRetryAt == "" {
		return
	}
	retryAt, err := parseWakeupTime(nextRetryAt)
	if err != nil {
		return
	}
	delay := retryAt.Sub(h.now().UTC())
	if delay < 0 {
		delay = 0
	}
	h.wakeupsMu.Lock()
	if h.wakeupTimers == nil {
		h.wakeupTimers = make(map[string]hubTimer)
	}
	if old, ok := h.wakeupTimers[id]; ok && old != nil {
		old.Stop()
	}
	h.wakeupTimers[id] = h.startTimer(delay, func() {
		h.GoBackground(func() {
			if h.isClosed() || h.IsDraining() {
				return
			}
			retryStatus := state.WakeupStatusFired
			if strings.EqualFold(strings.TrimSpace(triggerReason), "timeout") {
				retryStatus = state.WakeupStatusExpired
			}
			_, _, _ = h.fireWakeup(id, retryStatus, triggerReason)
		})
	})
	h.wakeupsMu.Unlock()
}

func (h *Hub) fireWakeup(id, status, triggerReason string) (state.DeferredWakeup, bool, error) {
	if h == nil || h.store == nil {
		return state.DeferredWakeup{}, false, errors.New("state store unavailable")
	}
	if h.isClosed() || h.IsDraining() {
		return state.DeferredWakeup{}, false, nil
	}
	h.stopWakeupTimer(id)
	now := h.now().UTC()
	if cur, ok, gErr := h.store.GetDeferredWakeup(id); gErr == nil && ok && cur.Status == state.WakeupStatusPending {
		if triggerReason != "manual" && status != state.WakeupStatusExpired {
			if cur.TriggerReason == WakeupReasonStaleConfirmPending {
				return cur, false, nil
			}
			if isStaleOverdueWakeup(cur, now) {
				h.requestStaleWakeupConfirmation(cur, now)
				return cur, false, nil
			}
		}
		origin := strings.TrimSpace(cur.OriginHost)
		selfHost := h.selfCanonicalScheduleID()
		if origin != "" && !strings.EqualFold(origin, selfHost) && triggerReason != "manual" {
			// If the origin host is still online and within the grace window, re-arm instead of racing.
			if h.isPeerHostOnline(origin) && cur.FireAt != "" {
				if ft, fErr := parseWakeupTime(cur.FireAt); fErr == nil && now.Before(ft.Add(h.effectiveWakeupRemoteGrace())) {
					h.armWakeupTimer(cur)
					return cur, false, nil
				}
			}
			// Claim cross-node fire lease in EventLog so multiple online peers never double-fire.
			if !h.claimMeshWakeupFire(h.bgCtx, id) {
				return cur, false, nil
			}
		} else if h.EventLog() != nil {
			// Origin host also records its claim in EventLog so peers know it was claimed.
			_ = h.claimMeshWakeupFire(h.bgCtx, id)
		}
	}
	w, won, _, err := h.store.ClaimWakeupForDelivery(id, state.DefaultWakeupLeaseDuration, triggerReason, now)
	if err != nil {
		return state.DeferredWakeup{}, false, err
	}
	if !won {
		return w, false, nil
	}
	if status == "" {
		status = state.WakeupStatusFired
	}

	fullPrompt := h.buildWakeupDeliveryPrompt(w)
	var sendErr error
	switch w.TargetKind {
	case state.WakeupTargetBot:
		if _, _, _, err := h.HandleInputAsyncWithReceipt(w.TargetID, fullPrompt, SendOptions{
			Source: "system:wakeup",
			Hop:    w.Hop + 1,
		}); err != nil {
			sendErr = err
			log.Printf("[wakeups] failed to deliver bot wakeup id=%s bot=%s: %v", w.ID, w.TargetID, err)
		}
	case state.WakeupTargetTask:
		ctx := h.bgCtx
		if ctx == nil {
			ctx = context.Background()
		}
		if _, _, err := h.SendToTaskWithReceipt(ctx, w.TargetID, fullPrompt, TaskSendOptions{
			Source: "system:wakeup",
			Mode:   DeliveryModeQueue,
			Hop:    w.Hop + 1,
		}); err != nil {
			sendErr = err
			log.Printf("[wakeups] failed to deliver task wakeup id=%s task=%s: %v", w.ID, w.TargetID, err)
		} else {
			_, _ = h.wakeTaskForDeliveries(ctx, w.TargetID)
		}
	}
	if sendErr != nil {
		maxAttempts := state.DefaultWakeupMaxAttempts
		if isPermanentWakeupDeliveryError(sendErr) {
			maxAttempts = 1
		}
		failed, nextRetryAt, _ := h.store.MarkWakeupDeliveryFailed(w.ID, sendErr.Error(), maxAttempts, h.now().UTC())
		w.LastError = truncateRunes(strings.TrimSpace(sendErr.Error()), 500)
		w.UpdatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
		if failed {
			w.Status = state.WakeupStatusFailed
			w.NextRetryAt = ""
			h.publishMeshLedgerWakeup(w)
			h.notifyLocalLiveEvent(Event{
				Type:    "wakeup_stopped",
				BotID:   h.wakeupOwnerBotID(w.TargetKind, w.TargetID),
				Payload: map[string]any{"id": w.ID, "status": w.Status},
			})
		} else {
			w.Status = state.WakeupStatusPending
			w.NextRetryAt = nextRetryAt
			if nextRetryAt != "" {
				h.armWakeupRetryTimer(w.ID, nextRetryAt, triggerReason)
			}
		}
		h.broadcastWakeupsUpdated(w.TargetKind, w.TargetID)
		return w, true, sendErr
	}
	_ = h.store.MarkWakeupDeliverySucceeded(w.ID, status, triggerReason, h.now().UTC())
	w.Status = status
	w.TriggerReason = triggerReason
	w.LastError = ""
	w.NextRetryAt = ""
	w.UpdatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
	h.publishMeshLedgerWakeup(w)
	h.notifyLocalLiveEvent(Event{
		Type:    "wakeup_stopped",
		BotID:   h.wakeupOwnerBotID(w.TargetKind, w.TargetID),
		Payload: map[string]any{"id": w.ID, "status": w.Status},
	})
	h.broadcastWakeupsUpdated(w.TargetKind, w.TargetID)
	return w, true, nil
}

func isPermanentWakeupDeliveryError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrBotNotFound) ||
		errors.Is(err, state.ErrTaskNotFound) ||
		errors.Is(err, state.ErrSessionNotFound) ||
		errors.Is(err, ErrForbidden) {
		return true
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	for _, kw := range []string{
		"not found",
		"cancelled task",
		"finished desktop task",
		"only worker tasks support follow-ups",
		"cannot wake",
		"workspace was removed",
		"workspace is missing",
		"hop depth limit",
		"hop limit",
	} {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return false
}

func (h *Hub) buildWakeupDeliveryPrompt(w state.DeferredWakeup) string {
	var b strings.Builder
	reason := cmp.Or(strings.TrimSpace(w.TriggerReason), "triggered")
	fmt.Fprintf(&b, "[Deferred wakeup (id=%s, reason=%s)]\n%s", w.ID, reason, strings.TrimSpace(w.Prompt))
	if strings.EqualFold(reason, "timeout") {
		var unfinished []string
		for _, wt := range w.WaitTargets {
			if !wt.Done {
				label := cmp.Or(wt.Label, wt.ID)
				unfinished = append(unfinished, fmt.Sprintf("%s:%s (%s)", wt.Kind, wt.ID, label))
			}
		}
		if len(unfinished) > 0 {
			fmt.Fprintf(&b, "\n\n[Wait timeout fallback: wait deadline expired before all upstream dependencies completed. Still unfinished: %s. Inspect their status, decide whether to retry, pivot, or report clearly to the user.]", strings.Join(unfinished, ", "))
		} else {
			b.WriteString("\n\n[Wait timeout fallback: wait deadline expired before the expected dependency signal arrived. Inspect current status and take appropriate fallback action or report clearly to the user.]")
		}
	}
	if w.PassSummary && len(w.WaitTargets) > 0 && h.store != nil {
		var sections []string
		for _, wt := range w.WaitTargets {
			label := cmp.Or(wt.Label, wt.ID)
			switch wt.Kind {
			case state.WakeupWaitKindTask:
				if task, ok, err := h.store.GetBotTask(wt.ID); err == nil && ok {
					body := cmp.Or(strings.TrimSpace(task.Output), strings.TrimSpace(task.Error))
					if body != "" {
						sections = append(sections, fmt.Sprintf("- Task %s (%s, status=%s):\n%s", label, task.ID, task.Status, boundWakeOutput(body, task.ID)))
					} else {
						sections = append(sections, fmt.Sprintf("- Task %s (%s, status=%s)", label, task.ID, task.Status))
					}
				}
			case state.WakeupWaitKindBot, state.WakeupWaitKindSession:
				botID := cmp.Or(wt.BotID, wt.ID)
				if msgs, err := h.Messages(botID, 10); err == nil {
					var latest string
					for i := len(msgs) - 1; i >= 0; i-- {
						if msgs[i].Role == "assistant" && strings.TrimSpace(msgs[i].Text) != "" {
							latest = msgs[i].Text
							break
						}
					}
					if latest != "" {
						sections = append(sections, fmt.Sprintf("- Bot %s (%s):\n%s", label, wt.ID, boundWakeOutput(latest, wt.ID)))
					} else {
						sections = append(sections, fmt.Sprintf("- Bot %s (%s, done=%v)", label, wt.ID, wt.Done))
					}
				}
			}
		}
		if len(sections) > 0 {
			b.WriteString("\n\nUpstream summaries (use `recall_session` or `task_read` for full details):\n")
			b.WriteString(strings.Join(sections, "\n"))
		}
	}
	if w.TargetKind == state.WakeupTargetBot {
		b.WriteString("\n\n[Coordinator note: reply with ONLY `NO_REPLY` to stay silent. Plain text is delivered to the user automatically unless your last outbound call (`send_message`/`send_card`/`request_secret`/`request_takeover`) had no subsequent tool calls; if you ran more tools after a mid-turn update, your final non-`NO_REPLY` reply is delivered.]")
	}
	return b.String()
}

func (h *Hub) wakeupOwnerBotID(targetKind, targetID string) string {
	if targetKind == state.WakeupTargetBot {
		return targetID
	}
	if targetKind == state.WakeupTargetTask && h.store != nil {
		if task, ok, err := h.store.GetBotTask(targetID); err == nil && ok {
			return task.BotID
		}
	}
	return ""
}

func (h *Hub) broadcastWakeupsUpdated(targetKind, targetID string) {
	h.broadcastWakeupsUpdatedMode(targetKind, targetID, false)
}

func (h *Hub) broadcastWakeupsUpdatedLocal(targetKind, targetID string) {
	h.broadcastWakeupsUpdatedMode(targetKind, targetID, true)
}

func (h *Hub) broadcastWakeupsUpdatedMode(targetKind, targetID string, localOnly bool) {
	if h == nil || h.store == nil {
		return
	}
	pending, err := h.store.ListPendingWakeupsReadOnly(targetKind, targetID, 100)
	if err != nil {
		return
	}
	if pending == nil {
		pending = []state.DeferredWakeup{}
	}
	ownerBotID := h.wakeupOwnerBotID(targetKind, targetID)
	if targetKind == state.WakeupTargetBot && ownerBotID != "" {
		h.updateCachedBotPendingWakeups(ownerBotID, pending)
	}
	payload := map[string]any{
		"targetKind": targetKind,
		"targetId":   targetID,
		"wakeups":    pending,
	}
	if localOnly {
		h.BroadcastLocalSSE("wakeup_updated", ownerBotID, payload)
		return
	}
	h.broadcast(Event{
		Type:    "wakeup_updated",
		BotID:   ownerBotID,
		Payload: payload,
	})
	if targetKind == state.WakeupTargetBot && ownerBotID != "" {
		h.lanesMu.RLock()
		lane := h.lanes[ownerBotID]
		h.lanesMu.RUnlock()
		if lane != nil {
			h.emitStatus(lane)
		}
	}
}

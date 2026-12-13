package push

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	unifiedBotActivityKey     = "bots"
	maxLiveActivityBots       = 4
	defaultStartDebounceDelay = 1500 * time.Millisecond
	defaultIdleEndDelay       = 125 * time.Second
	pushToStartCooldown       = 30 * time.Second
)

type rawActiveBot struct {
	BotID             string
	BotName           string
	StartedAt         time.Time
	StepCount         int
	Queued            int
	MainBusy          bool
	LastTool          string
	RecentTools       []string
	ActiveCloneCount  int
	CloneStatus       string
	InApproval        bool
	ApprovalSummary   string
}

func (m *Manager) OnActivityTokenRegistered(deviceID, activityKey, token string) {
	if m == nil || strings.TrimSpace(activityKey) != unifiedBotActivityKey {
		return
	}
	devID := strings.TrimSpace(deviceID)
	tok := strings.TrimSpace(token)
	m.mu.Lock()
	if tok != "" {
		m.botActivityAlive = true
		if devID != "" && m.lastStartSentAt != nil {
			delete(m.lastStartSentAt, devID)
		}
	}
	m.mu.Unlock()
}

func (m *Manager) buildUnifiedBotActivitySnapshot() (LiveActivityAttributes, LiveActivityContentState, int) {
	m.mu.Lock()
	rawList := make([]rawActiveBot, 0, len(m.botRuns))
	for botID, run := range m.botRuns {
		if run == nil || !run.Busy {
			continue
		}
		clones := m.activeClones[botID]
		cloneStatus := ""
		if !run.MainBusy && len(clones) > 0 {
			cloneStatus = formatActiveClonesStatus(clones, run.ActiveCloneTaskID, run.LastCloneTool)
		}
		rawList = append(rawList, rawActiveBot{
			BotID:            botID,
			BotName:          run.BotName,
			StartedAt:        run.StartedAt,
			StepCount:        run.StepCount,
			Queued:           run.Queued,
			MainBusy:         run.MainBusy,
			LastTool:         run.LastTool,
			RecentTools:      cloneStrings(run.RecentTools),
			ActiveCloneCount: len(clones),
			CloneStatus:      cloneStatus,
			InApproval:       m.activeApprovalBots[botID],
			ApprovalSummary:  m.approvalSummary[botID],
		})
	}
	m.mu.Unlock()

	if len(rawList) == 0 {
		return LiveActivityAttributes{}, LiveActivityContentState{}, 0
	}

	sort.Slice(rawList, func(i, j int) bool {
		if rawList[i].InApproval != rawList[j].InApproval {
			return rawList[i].InApproval
		}
		if !rawList[i].StartedAt.Equal(rawList[j].StartedAt) {
			return rawList[i].StartedAt.Before(rawList[j].StartedAt)
		}
		return rawList[i].BotID < rawList[j].BotID
	})

	totalActive := len(rawList)
	totalSteps := 0
	earliestStarted := rawList[0].StartedAt
	anyApproval := false
	for _, r := range rawList {
		totalSteps += r.StepCount
		if !r.StartedAt.IsZero() && (earliestStarted.IsZero() || r.StartedAt.Before(earliestStarted)) {
			earliestStarted = r.StartedAt
		}
		if r.InApproval {
			anyApproval = true
		}
	}
	if earliestStarted.IsZero() {
		earliestStarted = m.now()
	}

	limit := totalActive
	if limit > maxLiveActivityBots {
		limit = maxLiveActivityBots
	}
	items := make([]LiveActivityBotItem, 0, limit)
	for i := 0; i < limit; i++ {
		r := rawList[i]
		prof := m.resolveBotProfile(r.BotID, r.BotName)
		name := strings.TrimSpace(r.BotName)
		if name == "" {
			name = prof.Name
		}
		phase := "running"
		statusText := "Thinking…"
		summary := ""
		if r.InApproval {
			phase = "approval"
			statusText = "Approval required"
			summary = r.ApprovalSummary
		} else if r.MainBusy {
			if r.LastTool != "" {
				statusText = fmt.Sprintf("Running %s", r.LastTool)
			}
		} else if r.CloneStatus != "" {
			statusText = r.CloneStatus
		} else {
			statusText = "Running"
		}
		started := r.StartedAt
		if started.IsZero() {
			started = earliestStarted
		}
		var recentTools []string
		if totalActive == 1 {
			recentTools = r.RecentTools
		}
		items = append(items, LiveActivityBotItem{
			BotID:       r.BotID,
			BotName:     name,
			BotAvatar:   prof.Avatar,
			BotColor:    prof.Color,
			Phase:       phase,
			StatusText:  statusText,
			StartedAt:   float64(started.UnixMilli()) / 1000.0,
			Summary:     summary,
			RecentTools: recentTools,
		})
	}

	primary := items[0]
	aggPhase := "running"
	if anyApproval {
		aggPhase = "approval"
	}
	aggStatus := primary.StatusText
	aggSummary := ""
	queuedCount := 0
	activeTaskCount := 0
	var recentTools []string
	if totalActive == 1 {
		aggSummary = primary.Summary
		queuedCount = rawList[0].Queued
		activeTaskCount = rawList[0].ActiveCloneCount
		recentTools = primary.RecentTools
	} else if anyApproval {
		aggStatus = "Approval required"
		aggSummary = primary.Summary
	}

	attrs := LiveActivityAttributes{
		Kind:      "bot",
		BotID:     primary.BotID,
		BotName:   primary.BotName,
		BotAvatar: primary.BotAvatar,
		BotColor:  primary.BotColor,
	}
	stateVal := LiveActivityContentState{
		Phase:           aggPhase,
		StatusText:      aggStatus,
		StepCount:       totalSteps,
		StartedAt:       float64(earliestStarted.UnixMilli()) / 1000.0,
		Summary:         aggSummary,
		ActiveTaskCount: activeTaskCount,
		QueuedCount:     queuedCount,
		RecentTools:     recentTools,
		BotID:           primary.BotID,
		BotName:         primary.BotName,
		BotAvatar:       primary.BotAvatar,
		BotColor:        primary.BotColor,
		Bots:            items,
		TotalActiveBots: totalActive,
	}
	return attrs, stateVal, totalActive
}

func (m *Manager) syncUnifiedBotActivity(
	allowStart bool,
	finishedBotID string,
	finishedName string,
	finishedStartedAt time.Time,
	finishedSteps int,
	finishedSummary string,
) {
	attrs, stateVal, activeCount := m.buildUnifiedBotActivitySnapshot()
	if activeCount > 0 {
		m.mu.Lock()
		m.cancelEndTimerLocked()
		m.pendingCompleted = nil
		m.pendingCompletedAttrs = nil
		m.botActivityAlive = true
		m.lastBotPushAt = m.now()
		m.mu.Unlock()
		m.deliverUnifiedBotActivity(attrs, stateVal, allowStart)
		return
	}

	m.mu.Lock()
	m.cancelStartTimerLocked()
	wasAlive := m.botActivityAlive
	idleDelay := m.idleEndDelay
	m.mu.Unlock()

	if !wasAlive && !m.hasAnyUnifiedActivityToken() {
		return
	}

	prof := m.resolveBotProfile(finishedBotID, finishedName)
	resolvedName := strings.TrimSpace(finishedName)
	if resolvedName == "" {
		resolvedName = prof.Name
	}
	if finishedStartedAt.IsZero() {
		finishedStartedAt = m.now()
	}
	summary := compactPreview(finishedSummary, 90)
	if summary == "" {
		summary = "Task completed"
	}
	completedAttrs := LiveActivityAttributes{
		Kind:      "bot",
		BotID:     finishedBotID,
		BotName:   resolvedName,
		BotAvatar: prof.Avatar,
		BotColor:  prof.Color,
	}
	completedState := LiveActivityContentState{
		Phase:      "completed",
		StatusText: "Completed",
		StepCount:  finishedSteps,
		StartedAt:  float64(finishedStartedAt.UnixMilli()) / 1000.0,
		Summary:    summary,
		BotID:      finishedBotID,
		BotName:    resolvedName,
		BotAvatar:  prof.Avatar,
		BotColor:   prof.Color,
	}

	if idleDelay <= 0 {
		m.mu.Lock()
		m.cancelEndTimerLocked()
		m.pendingCompleted = nil
		m.pendingCompletedAttrs = nil
		m.botActivityAlive = false
		m.clearStartCooldownLocked()
		m.mu.Unlock()
		m.sendUnifiedBotEnd(completedAttrs, completedState, false)
		return
	}

	m.sendUnifiedBotCompletedUpdate(completedAttrs, completedState)
	m.mu.Lock()
	m.pendingCompleted = &completedState
	m.pendingCompletedAttrs = &completedAttrs
	m.scheduleEndTimerLocked(idleDelay)
	m.mu.Unlock()
}

func (m *Manager) hasAnyUnifiedActivityToken() bool {
	if m.store == nil {
		return false
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return false
	}
	for _, d := range devices {
		if d.Enabled && d.Platform == "ios" && strings.TrimSpace(d.ActivityTokens[unifiedBotActivityKey]) != "" {
			return true
		}
	}
	return false
}

func (m *Manager) deliverUnifiedBotActivity(attrs LiveActivityAttributes, stateVal LiveActivityContentState, allowStart bool) {
	parentCtx := m.parentContext()
	if parentCtx.Err() != nil || m.store == nil || m.sender == nil {
		return
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return
	}
	now := m.now()
	nowUnix := now.Unix()
	m.mu.Lock()
	startDelay := m.startDebounceDelay
	m.mu.Unlock()

	needsDebouncedStart := false
	for _, d := range devices {
		if parentCtx.Err() != nil {
			return
		}
		if !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(m.sender, d.Platform) {
			continue
		}
		actToken := strings.TrimSpace(d.ActivityTokens[unifiedBotActivityKey])
		if actToken != "" {
			err := m.sendSingleLiveActivity(parentCtx, d, "update", actToken, "activity", unifiedBotActivityKey, attrs, stateVal, nowUnix, 0)
			if errors.Is(err, ErrInvalidToken) && allowStart && strings.TrimSpace(d.LiveActivityStartToken) != "" && parentCtx.Err() == nil {
				if m.tryMarkStartSent(d.DeviceID, now) {
					_ = m.sendSingleLiveActivity(parentCtx, d, "start", d.LiveActivityStartToken, "start", unifiedBotActivityKey, attrs, stateVal, nowUnix, 0)
				}
			}
			continue
		}
		if !allowStart || strings.TrimSpace(d.LiveActivityStartToken) == "" {
			continue
		}
		if startDelay <= 0 {
			if m.tryMarkStartSent(d.DeviceID, now) {
				_ = m.sendSingleLiveActivity(parentCtx, d, "start", d.LiveActivityStartToken, "start", unifiedBotActivityKey, attrs, stateVal, nowUnix, 0)
			}
		} else {
			needsDebouncedStart = true
		}
	}
	if needsDebouncedStart {
		m.mu.Lock()
		if !m.pendingStart {
			m.scheduleStartTimerLocked(startDelay)
		}
		m.mu.Unlock()
	}
}

func (m *Manager) tryMarkStartSent(deviceID string, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lastStartSentAt == nil {
		m.lastStartSentAt = make(map[string]time.Time)
	}
	if prev, ok := m.lastStartSentAt[deviceID]; ok && now.Sub(prev) < pushToStartCooldown {
		return false
	}
	m.lastStartSentAt[deviceID] = now
	return true
}

func (m *Manager) clearStartCooldownLocked() {
	if len(m.lastStartSentAt) > 0 {
		m.lastStartSentAt = make(map[string]time.Time)
	}
}

func (m *Manager) sendUnifiedBotCompletedUpdate(attrs LiveActivityAttributes, stateVal LiveActivityContentState) {
	parentCtx := m.parentContext()
	if parentCtx.Err() != nil || m.store == nil || m.sender == nil {
		return
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return
	}
	nowUnix := m.now().Unix()
	for _, d := range devices {
		if parentCtx.Err() != nil {
			return
		}
		if !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(m.sender, d.Platform) {
			continue
		}
		actToken := strings.TrimSpace(d.ActivityTokens[unifiedBotActivityKey])
		if actToken == "" {
			continue
		}
		_ = m.sendSingleLiveActivity(parentCtx, d, "update", actToken, "activity", unifiedBotActivityKey, attrs, stateVal, nowUnix, 0)
	}
}

func (m *Manager) sendUnifiedBotEnd(attrs LiveActivityAttributes, stateVal LiveActivityContentState, immediateDismiss bool) {
	parentCtx := m.parentContext()
	if parentCtx.Err() != nil || m.store == nil || m.sender == nil {
		return
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return
	}
	nowUnix := m.now().Unix()
	dismissDate := nowUnix
	if !immediateDismiss {
		dismissDate = nowUnix + dismissAfterSeconds
	}
	for _, d := range devices {
		if parentCtx.Err() != nil {
			return
		}
		if !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(m.sender, d.Platform) {
			continue
		}
		actToken := strings.TrimSpace(d.ActivityTokens[unifiedBotActivityKey])
		if actToken == "" {
			continue
		}
		_ = m.sendSingleLiveActivity(parentCtx, d, "end", actToken, "activity", unifiedBotActivityKey, attrs, stateVal, nowUnix, dismissDate)
		if parentCtx.Err() == nil {
			_ = m.store.ClearInvalidPushToken(d.DeviceID, "activity", unifiedBotActivityKey, actToken)
		}
	}
}

func (m *Manager) flushPendingBotActivityStart(gen uint64) {
	m.mu.Lock()
	if !m.pendingStart || (gen != 0 && gen != m.startTimerGen) {
		m.mu.Unlock()
		return
	}
	m.pendingStart = false
	m.startTimer = nil
	m.mu.Unlock()

	attrs, stateVal, activeCount := m.buildUnifiedBotActivitySnapshot()
	if activeCount == 0 {
		return
	}
	parentCtx := m.parentContext()
	if parentCtx.Err() != nil || m.store == nil || m.sender == nil {
		return
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return
	}
	now := m.now()
	nowUnix := now.Unix()
	for _, d := range devices {
		if parentCtx.Err() != nil {
			return
		}
		if !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(m.sender, d.Platform) {
			continue
		}
		if strings.TrimSpace(d.ActivityTokens[unifiedBotActivityKey]) != "" {
			continue
		}
		if strings.TrimSpace(d.LiveActivityStartToken) == "" {
			continue
		}
		if !m.tryMarkStartSent(d.DeviceID, now) {
			continue
		}
		_ = m.sendSingleLiveActivity(parentCtx, d, "start", d.LiveActivityStartToken, "start", unifiedBotActivityKey, attrs, stateVal, nowUnix, 0)
	}
}

func (m *Manager) flushPendingBotActivityEnd(gen uint64) {
	m.mu.Lock()
	if gen != 0 && gen != m.endTimerGen {
		m.mu.Unlock()
		return
	}
	m.endTimer = nil
	for _, run := range m.botRuns {
		if run != nil && run.Busy {
			m.mu.Unlock()
			return
		}
	}
	completedState := m.pendingCompleted
	completedAttrs := m.pendingCompletedAttrs
	m.pendingCompleted = nil
	m.pendingCompletedAttrs = nil
	m.botActivityAlive = false
	m.clearStartCooldownLocked()
	m.mu.Unlock()

	if completedState == nil || completedAttrs == nil {
		return
	}
	m.sendUnifiedBotEnd(*completedAttrs, *completedState, true)
}

func (m *Manager) scheduleStartTimerLocked(delay time.Duration) {
	m.cancelStartTimerLocked()
	m.pendingStart = true
	m.startTimerGen++
	gen := m.startTimerGen
	m.startTimer = time.AfterFunc(delay, func() {
		m.enqueueTimerAction(func() {
			m.flushPendingBotActivityStart(gen)
		})
	})
}

func (m *Manager) cancelStartTimerLocked() {
	m.pendingStart = false
	m.startTimerGen++
	if m.startTimer != nil {
		m.startTimer.Stop()
		m.startTimer = nil
	}
}

func (m *Manager) scheduleEndTimerLocked(delay time.Duration) {
	m.cancelEndTimerLocked()
	m.endTimerGen++
	gen := m.endTimerGen
	m.endTimer = time.AfterFunc(delay, func() {
		m.enqueueTimerAction(func() {
			m.flushPendingBotActivityEnd(gen)
		})
	})
}

func (m *Manager) cancelEndTimerLocked() {
	m.endTimerGen++
	if m.endTimer != nil {
		m.endTimer.Stop()
		m.endTimer = nil
	}
}

func (m *Manager) enqueueTimerAction(fn func()) {
	if m == nil || fn == nil {
		return
	}
	select {
	case <-m.ctx.Done():
	case <-m.stopCh:
	case m.timerCh <- fn:
	}
}

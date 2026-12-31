package push

import (
	"bot-hub/internal/state"
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const unifiedBotActivityKey, maxLiveActivityBots, maxLiveActivitySubBots, defaultStartDebounceDelay, defaultIdleEndDelay, pushToStartCooldown = "bots", 4, 3, 1500 * time.Millisecond, 125 * time.Second, 30 * time.Second

type rawSubBot struct {
	TaskID, Label, Status, LastTool, ApprovalSummary string
	Order                                            int
	Blocked                                          bool
}

type rawActiveBot struct {
	BotID, BotName    string
	StartedAt         time.Time
	StepCount, Queued int
	MainBusy          bool
	LastTool          string
	RecentTools       []string
	ActiveCloneCount  int
	BlockedCloneCount int
	CloneStatus       string
	SubBots           []rawSubBot
	InApproval        bool
	MainApproval      bool
	ApprovalSummary   string
}

func buildRawSubBots(clones map[string]*activeCloneInfo, taskApprs map[string]string) ([]rawSubBot, int) {
	if len(clones) == 0 {
		return nil, 0
	}
	list := make([]rawSubBot, 0, len(clones))
	blockedCount := 0
	for id, info := range clones {
		if info == nil {
			continue
		}
		aprSum := ""
		if taskApprs != nil {
			aprSum = strings.TrimSpace(taskApprs[id])
		}
		blocked := aprSum != "" || info.Status == state.TaskStatusWaitingQuestion || info.Status == state.TaskStatusWaitingSecret || info.Status == state.TaskStatusWaitingTakeover
		if blocked {
			blockedCount++
		}
		lbl := cmp.Or(cloneDisplayName(info), id)
		list = append(list, rawSubBot{
			TaskID:          id,
			Label:           lbl,
			Status:          info.Status,
			LastTool:        info.LastTool,
			ApprovalSummary: aprSum,
			Order:           info.Order,
			Blocked:         blocked,
		})
	}
	slices.SortFunc(list, func(a, b rawSubBot) int {
		if a.Blocked != b.Blocked {
			if a.Blocked {
				return -1
			}
			return 1
		}
		aQueued := a.Status == state.TaskStatusQueued
		bQueued := b.Status == state.TaskStatusQueued
		if aQueued != bQueued {
			if !aQueued {
				return -1
			}
			return 1
		}
		if a.Order != b.Order {
			return cmp.Compare(a.Order, b.Order)
		}
		return cmp.Compare(a.TaskID, b.TaskID)
	})
	return list, blockedCount
}

func formatSubBotStatusText(sb rawSubBot) string {
	if sb.ApprovalSummary != "" {
		return compactPreview(sb.ApprovalSummary, 48)
	}
	switch sb.Status {
	case state.TaskStatusWaitingApproval:
		return "Approval required"
	case state.TaskStatusWaitingQuestion:
		return "Waiting for reply"
	case state.TaskStatusWaitingSecret:
		return "Waiting for input"
	case state.TaskStatusWaitingTakeover:
		return "Waiting for takeover"
	default:
		if sb.LastTool != "" {
			return compactPreview(sb.LastTool, 44)
		}
		if sb.Status == state.TaskStatusQueued {
			return "Queued"
		}
		return "Thinking…"
	}
}

func (m *Manager) findActiveTakeoverByKeyLocked(activityKey string) *activeTakeoverEntry {
	for _, entry := range m.activeTakeover {
		if entry == nil {
			continue
		}
		for _, k := range entry.AliasKeys {
			if k == activityKey {
				return entry
			}
		}
	}
	return nil
}

func (m *Manager) OnActivityTokenRegistered(deviceID, activityKey, token string) {
	if m == nil {
		return
	}
	key, devID, tok := strings.TrimSpace(activityKey), strings.TrimSpace(deviceID), strings.TrimSpace(token)
	if strings.HasPrefix(key, "desktop:") {
		if devID == "" || tok == "" || m.activeSender() == nil || m.store == nil {
			return
		}
		now := m.now()
		var catchUpActive, catchUpEnd bool
		m.mu.Lock()
		if m.findActiveTakeoverByKeyLocked(key) != nil {
			delete(m.recentlyEndedTakeovers, key)
			catchUpActive = true
		} else if endedAt, ok := m.recentlyEndedTakeovers[key]; ok && now.Sub(endedAt) <= recentlyEndedTakeoverTTL {
			catchUpEnd = true
		}
		m.mu.Unlock()
		if catchUpActive {
			m.enqueueTimerAction(func() { m.deliverDesktopTakeoverActivityToDevice(devID, key) })
		} else if catchUpEnd {
			m.enqueueTimerAction(func() { m.deliverDesktopTakeoverEndToDevice(devID, key, tok) })
		}
		return
	}
	if key != unifiedBotActivityKey {
		return
	}
	var needsCatchUp bool
	m.mu.Lock()
	if tok != "" {
		m.botActivityAlive = true
		if devID != "" && m.lastStartSentAt != nil {
			delete(m.lastStartSentAt, devID)
		}
		if devID != "" && m.sender != nil && m.store != nil && m.hasAnyBusyBotLocked() {
			if delivered := m.deviceDeliveredSeq[devID]; delivered > 0 && m.botStateSeq > delivered {
				needsCatchUp = true
			}
		}
	} else if devID != "" && m.deviceDeliveredSeq != nil {
		delete(m.deviceDeliveredSeq, devID)
	}
	m.mu.Unlock()
	if needsCatchUp {
		m.enqueueTimerAction(func() { m.deliverUnifiedBotActivityToDevice(devID) })
	}
}
func (m *Manager) hasAnyBusyBotLocked() bool {
	for _, run := range m.botRuns {
		if run != nil && run.Busy {
			return true
		}
	}
	return false
}
func (m *Manager) effectiveToolThrottleLocked() time.Duration {
	if m.toolThrottleDelay > 0 {
		return m.toolThrottleDelay
	}
	return toolThrottleInterval
}
func (m *Manager) isDeviceDelivered(deviceID string, seq uint64) bool {
	if deviceID == "" || seq == 0 {
		return false
	}
	m.mu.Lock()
	delivered := m.deviceDeliveredSeq[deviceID] >= seq
	m.mu.Unlock()
	return delivered
}
func (m *Manager) markDeviceDelivered(deviceID string, seq uint64) {
	if deviceID == "" || seq == 0 {
		return
	}
	m.mu.Lock()
	if m.deviceDeliveredSeq == nil {
		m.deviceDeliveredSeq = make(map[string]uint64)
	}
	if seq > m.deviceDeliveredSeq[deviceID] {
		m.deviceDeliveredSeq[deviceID] = seq
	}
	m.mu.Unlock()
}
func (m *Manager) clearDeviceDeliveredLocked() {
	if len(m.deviceDeliveredSeq) > 0 {
		m.deviceDeliveredSeq = make(map[string]uint64)
	}
}
func (m *Manager) nextAPNsTimestamp(nowUnix int64) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if nowUnix <= m.lastAPNsTimestamp {
		nowUnix = m.lastAPNsTimestamp + 1
	}
	m.lastAPNsTimestamp = nowUnix
	return nowUnix
}
func (m *Manager) buildUnifiedBotActivitySnapshot() (LiveActivityAttributes, LiveActivityContentState, int) {
	attrs, stateVal, activeCount, _ := m.buildUnifiedBotActivitySnapshotWithSeq()
	return attrs, stateVal, activeCount
}
func (m *Manager) buildUnifiedBotActivitySnapshotWithSeq() (LiveActivityAttributes, LiveActivityContentState, int, uint64) {
	m.mu.Lock()
	snapSeq := m.botStateSeq
	rawList := make([]rawActiveBot, 0, len(m.botRuns))
	for botID, run := range m.botRuns {
		if run == nil || !run.Busy {
			continue
		}
		clones, cloneStatus := m.activeClones[botID], ""
		subList, blockedClones := buildRawSubBots(clones, m.taskApprovals[botID])
		if !run.MainBusy && len(clones) > 0 {
			cloneStatus = formatActiveClonesStatus(clones, run.ActiveCloneTaskID, run.LastCloneTool)
		}
		inAppr := m.activeApprovalBots[botID] || blockedClones > 0
		rawList = append(rawList, rawActiveBot{
			BotID:             botID,
			BotName:           run.BotName,
			StartedAt:         run.StartedAt,
			StepCount:         run.StepCount,
			Queued:            run.Queued,
			MainBusy:          run.MainBusy,
			LastTool:          run.LastTool,
			RecentTools:       cloneStrings(run.RecentTools),
			ActiveCloneCount:  len(clones),
			BlockedCloneCount: blockedClones,
			CloneStatus:       cloneStatus,
			SubBots:           subList,
			InApproval:        inAppr,
			MainApproval:      m.mainApprovalBots[botID] || (m.activeApprovalBots[botID] && len(m.taskApprovals[botID]) == 0),
			ApprovalSummary:   m.approvalSummary[botID],
		})
	}
	m.mu.Unlock()
	if len(rawList) == 0 {
		return LiveActivityAttributes{}, LiveActivityContentState{}, 0, snapSeq
	}
	slices.SortFunc(rawList, func(a, b rawActiveBot) int {
		if a.InApproval != b.InApproval {
			if a.InApproval {
				return -1
			}
			return 1
		}
		if !a.StartedAt.Equal(b.StartedAt) {
			if a.StartedAt.Before(b.StartedAt) {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.BotID, b.BotID)
	})
	totalActive, totalSteps, totalSubBots, totalBlockedSubBots, earliestStarted, anyApproval := len(rawList), 0, 0, 0, rawList[0].StartedAt, false
	for _, r := range rawList {
		totalSteps += r.StepCount
		totalSubBots += r.ActiveCloneCount
		totalBlockedSubBots += r.BlockedCloneCount
		if !r.StartedAt.IsZero() && (earliestStarted.IsZero() || r.StartedAt.Before(earliestStarted)) {
			earliestStarted = r.StartedAt
		}
		zzSet(r.InApproval, &anyApproval, true)
	}
	if earliestStarted.IsZero() {
		earliestStarted = m.now()
	}
	limit := min(totalActive, maxLiveActivityBots)
	items := make([]LiveActivityBotItem, 0, limit)
	for i := 0; i < limit; i++ {
		r := rawList[i]
		prof := m.resolveBotProfile(r.BotID, r.BotName)
		name, phase, statusText, summary := cmp.Or(strings.TrimSpace(r.BotName), prof.Name), "running", "Thinking…", ""
		if r.InApproval {
			phase = "approval"
		}
		if r.MainApproval {
			statusText, summary = "Approval required", r.ApprovalSummary
		} else if r.MainBusy {
			if r.LastTool != "" {
				statusText = "Running " + r.LastTool
			}
		} else if r.BlockedCloneCount > 0 {
			statusText = "Waiting for sub-bot confirmation"
			if len(r.SubBots) == 0 {
				summary = r.ApprovalSummary
			}
		} else if r.CloneStatus != "" {
			statusText = r.CloneStatus
		} else if r.InApproval {
			statusText, summary = "Approval required", r.ApprovalSummary
		} else {
			statusText = "Running"
		}
		started := r.StartedAt
		zzSet(started.IsZero(), &started, earliestStarted)
		var recentTools []string
		if totalActive == 1 {
			recentTools = r.RecentTools
		}
		items = append(items, LiveActivityBotItem{
			BotID:              r.BotID,
			BotName:            name,
			BotAvatar:          prof.Avatar,
			BotColor:           prof.Color,
			Phase:              phase,
			StatusText:         statusText,
			StartedAt:          float64(started.UnixMilli()) / 1000.0,
			Summary:            summary,
			RecentTools:        recentTools,
			ActiveSubBotCount:  r.ActiveCloneCount,
			BlockedSubBotCount: r.BlockedCloneCount,
		})
	}
	primary, aggPhase := items[0], "running"
	zzSet(anyApproval, &aggPhase, "approval")
	aggStatus, aggSummary, queuedCount, activeTaskCount, overflowSubBots, blockedSubBots := primary.StatusText, "", 0, 0, 0, 0
	var recentTools []string
	var subBotItems []LiveActivitySubBotItem
	if totalActive == 1 {
		r0 := rawList[0]
		aggSummary, queuedCount, activeTaskCount, blockedSubBots, recentTools = primary.Summary, r0.Queued, r0.ActiveCloneCount, r0.BlockedCloneCount, primary.RecentTools
		if len(r0.SubBots) > 0 {
			subLimit := min(len(r0.SubBots), maxLiveActivitySubBots)
			subBotItems = make([]LiveActivitySubBotItem, 0, subLimit)
			for i := 0; i < subLimit; i++ {
				sb := r0.SubBots[i]
				sbPhase := "running"
				if sb.Blocked {
					sbPhase = "approval"
				}
				subBotItems = append(subBotItems, LiveActivitySubBotItem{
					TaskID:     sb.TaskID,
					Label:      sb.Label,
					Color:      resolveSubBotColorHex(cmp.Or(sb.TaskID, sb.Label), primary.BotColor),
					Phase:      sbPhase,
					StatusText: formatSubBotStatusText(sb),
				})
			}
			if r0.ActiveCloneCount > subLimit {
				overflowSubBots = r0.ActiveCloneCount - subLimit
			}
		}
	} else {
		activeTaskCount, blockedSubBots = totalSubBots, totalBlockedSubBots
		if anyApproval {
			aggStatus, aggSummary = "Approval required", primary.Summary
		}
	}
	attrs, stateVal := LiveActivityAttributes{Kind: "bot", BotID: primary.BotID, BotName: primary.BotName, BotAvatar: primary.BotAvatar, BotColor: primary.BotColor}, LiveActivityContentState{Phase: aggPhase, StatusText: aggStatus, StepCount: totalSteps, StartedAt: float64(earliestStarted.UnixMilli()) / 1000.0, Summary: aggSummary, ActiveTaskCount: activeTaskCount, QueuedCount: queuedCount, RecentTools: recentTools, BotID: primary.BotID, BotName: primary.BotName, BotAvatar: primary.BotAvatar, BotColor: primary.BotColor, Bots: items, TotalActiveBots: totalActive, SubBots: subBotItems, OverflowSubBotCount: overflowSubBots, BlockedSubBotCount: blockedSubBots}
	return attrs, stateVal, totalActive, snapSeq
}
func (m *Manager) syncUnifiedBotActivity(allowStart bool, finishedBotID, finishedName string, finishedStartedAt time.Time, finishedSteps int, finishedSummary string) {
	if attrs, stateVal, activeCount, snapSeq := m.buildUnifiedBotActivitySnapshotWithSeq(); activeCount > 0 {
		m.mu.Lock()
		m.cancelEndTimerLocked()
		m.cancelToolFlushLocked()
		m.pendingCompleted, m.pendingCompletedAttrs, m.botActivityAlive = nil, nil, true
		m.lastBotPushAt = m.now()
		m.mu.Unlock()
		m.deliverUnifiedBotActivityWithSeq(attrs, stateVal, snapSeq, allowStart)
		return
	}
	m.mu.Lock()
	m.cancelStartTimerLocked()
	m.cancelToolFlushLocked()
	wasAlive, idleDelay := m.botActivityAlive, m.idleEndDelay
	m.mu.Unlock()
	if !wasAlive && !m.hasAnyUnifiedActivityToken() {
		return
	}
	prof := m.resolveBotProfile(finishedBotID, finishedName)
	resolvedName := cmp.Or(strings.TrimSpace(finishedName), prof.Name)
	if finishedStartedAt.IsZero() {
		finishedStartedAt = m.now()
	}
	summary := compactPreview(finishedSummary, 90)
	summary = cmp.Or(summary, "Task completed")
	completedAttrs, completedState := LiveActivityAttributes{Kind: "bot", BotID: finishedBotID, BotName: resolvedName, BotAvatar: prof.Avatar, BotColor: prof.Color}, LiveActivityContentState{Phase: "completed", StatusText: "Completed", StepCount: finishedSteps, StartedAt: float64(finishedStartedAt.UnixMilli()) / 1000.0, Summary: summary, BotID: finishedBotID, BotName: resolvedName, BotAvatar: prof.Avatar, BotColor: prof.Color}
	if idleDelay <= 0 {
		m.mu.Lock()
		m.cancelEndTimerLocked()
		m.pendingCompleted, m.pendingCompletedAttrs, m.botActivityAlive = nil, nil, false
		m.clearStartCooldownLocked()
		m.clearDeviceDeliveredLocked()
		m.mu.Unlock()
		m.sendUnifiedBotEnd(completedAttrs, completedState, false)
		return
	}
	m.sendUnifiedBotCompletedUpdate(completedAttrs, completedState)
	m.mu.Lock()
	m.pendingCompleted, m.pendingCompletedAttrs = &completedState, &completedAttrs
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
	m.mu.Lock()
	snapSeq := m.botStateSeq
	m.mu.Unlock()
	m.deliverUnifiedBotActivityWithSeq(attrs, stateVal, snapSeq, allowStart)
}
func (m *Manager) deliverUnifiedBotActivityWithSeq(attrs LiveActivityAttributes, stateVal LiveActivityContentState, snapSeq uint64, allowStart bool) {
	parentCtx := m.parentContext()
	sender := m.activeSender()
	if parentCtx.Err() != nil || m.store == nil || sender == nil {
		return
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return
	}
	now := m.now()
	apnsTS := m.nextAPNsTimestamp(now.Unix())
	m.mu.Lock()
	startDelay := m.startDebounceDelay
	m.mu.Unlock()
	needsDebouncedStart := false
	for _, d := range devices {
		if parentCtx.Err() != nil {
			return
		}
		if !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(sender, d.Platform) {
			continue
		}
		if actToken := strings.TrimSpace(d.ActivityTokens[unifiedBotActivityKey]); actToken != "" {
			if m.isDeviceDelivered(d.DeviceID, snapSeq) {
				continue
			}
			if err := m.sendSingleLiveActivity(parentCtx, d, "update", actToken, "activity", unifiedBotActivityKey, attrs, stateVal, apnsTS, 0); err == nil {
				m.markDeviceDelivered(d.DeviceID, snapSeq)
			} else if errors.Is(err, ErrInvalidToken) && allowStart && strings.TrimSpace(d.LiveActivityStartToken) != "" && parentCtx.Err() == nil {
				if m.tryMarkStartSent(d.DeviceID, now) {
					if err2 := m.sendSingleLiveActivity(parentCtx, d, "start", d.LiveActivityStartToken, "start", unifiedBotActivityKey, attrs, stateVal, apnsTS, 0); err2 == nil {
						m.markDeviceDelivered(d.DeviceID, snapSeq)
					}
				}
			}
			continue
		}
		if !allowStart || strings.TrimSpace(d.LiveActivityStartToken) == "" {
			continue
		}
		if startDelay <= 0 {
			if m.tryMarkStartSent(d.DeviceID, now) {
				if err := m.sendSingleLiveActivity(parentCtx, d, "start", d.LiveActivityStartToken, "start", unifiedBotActivityKey, attrs, stateVal, apnsTS, 0); err == nil {
					m.markDeviceDelivered(d.DeviceID, snapSeq)
				}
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
func (m *Manager) deliverUnifiedBotActivityToDevice(deviceID string) {
	parentCtx := m.parentContext()
	sender := m.activeSender()
	if parentCtx.Err() != nil || m.store == nil || sender == nil || strings.TrimSpace(deviceID) == "" {
		return
	}
	attrs, stateVal, activeCount, snapSeq := m.buildUnifiedBotActivitySnapshotWithSeq()
	if activeCount == 0 {
		return
	}
	d, ok, err := m.store.GetPushDevice(deviceID)
	if err != nil || !ok || !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(sender, d.Platform) {
		return
	}
	actToken := strings.TrimSpace(d.ActivityTokens[unifiedBotActivityKey])
	if actToken == "" {
		return
	}
	m.mu.Lock()
	alreadyDelivered := snapSeq > 0 && m.deviceDeliveredSeq[d.DeviceID] >= snapSeq
	m.mu.Unlock()
	if alreadyDelivered {
		return
	}
	apnsTS := m.nextAPNsTimestamp(m.now().Unix())
	if err := m.sendSingleLiveActivity(parentCtx, d, "update", actToken, "activity", unifiedBotActivityKey, attrs, stateVal, apnsTS, 0); err == nil {
		m.markDeviceDelivered(d.DeviceID, snapSeq)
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
	sender := m.activeSender()
	if parentCtx.Err() != nil || m.store == nil || sender == nil {
		return
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return
	}
	apnsTS := m.nextAPNsTimestamp(m.now().Unix())
	for _, d := range devices {
		if parentCtx.Err() != nil {
			return
		}
		if !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(sender, d.Platform) {
			continue
		}
		actToken := strings.TrimSpace(d.ActivityTokens[unifiedBotActivityKey])
		if actToken == "" {
			continue
		}
		_ = m.sendSingleLiveActivity(parentCtx, d, "update", actToken, "activity", unifiedBotActivityKey, attrs, stateVal, apnsTS, 0)
	}
}
func (m *Manager) sendUnifiedBotEnd(attrs LiveActivityAttributes, stateVal LiveActivityContentState, immediateDismiss bool) {
	parentCtx := m.parentContext()
	sender := m.activeSender()
	if parentCtx.Err() != nil || m.store == nil || sender == nil {
		return
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return
	}
	nowUnix := m.now().Unix()
	apnsTS := m.nextAPNsTimestamp(nowUnix)
	dismissDate := nowUnix
	zzSet(!immediateDismiss, &dismissDate, nowUnix+dismissAfterSeconds)
	for _, d := range devices {
		if parentCtx.Err() != nil {
			return
		}
		if !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(sender, d.Platform) {
			continue
		}
		actToken := strings.TrimSpace(d.ActivityTokens[unifiedBotActivityKey])
		if actToken == "" {
			continue
		}
		if _ = m.sendSingleLiveActivity(parentCtx, d, "end", actToken, "activity", unifiedBotActivityKey, attrs, stateVal, apnsTS, dismissDate); parentCtx.Err() == nil {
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
	m.pendingStart, m.startTimer = false, nil
	m.mu.Unlock()
	attrs, stateVal, activeCount, snapSeq := m.buildUnifiedBotActivitySnapshotWithSeq()
	if activeCount == 0 {
		return
	}
	parentCtx := m.parentContext()
	sender := m.activeSender()
	if parentCtx.Err() != nil || m.store == nil || sender == nil {
		return
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return
	}
	now := m.now()
	apnsTS := m.nextAPNsTimestamp(now.Unix())
	for _, d := range devices {
		if parentCtx.Err() != nil {
			return
		}
		if !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(sender, d.Platform) {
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
		if err := m.sendSingleLiveActivity(parentCtx, d, "start", d.LiveActivityStartToken, "start", unifiedBotActivityKey, attrs, stateVal, apnsTS, 0); err == nil {
			m.markDeviceDelivered(d.DeviceID, snapSeq)
		}
	}
}
func (m *Manager) flushPendingToolUpdate(gen uint64) {
	m.mu.Lock()
	if !m.pendingToolFlush || (gen != 0 && gen != m.toolFlushTimerGen) {
		m.mu.Unlock()
		return
	}
	m.pendingToolFlush, m.toolFlushTimer = false, nil
	if !m.hasAnyBusyBotLocked() {
		m.mu.Unlock()
		return
	}
	now := m.now()
	for _, run := range m.botRuns {
		if run != nil && run.Busy {
			run.LastPushAt = now
		}
	}
	m.mu.Unlock()
	m.syncUnifiedBotActivity(false, "", "", time.Time{}, 0, "")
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
	completedState, completedAttrs := m.pendingCompleted, m.pendingCompletedAttrs
	m.pendingCompleted, m.pendingCompletedAttrs, m.botActivityAlive = nil, nil, false
	m.clearStartCooldownLocked()
	m.clearDeviceDeliveredLocked()
	m.mu.Unlock()
	if completedState == nil || completedAttrs == nil {
		return
	}
	m.sendUnifiedBotEnd(*completedAttrs, *completedState, true)
}
func (m *Manager) scheduleToolFlushForRemainingLocked(now time.Time, run *botRunState) {
	throttle := m.effectiveToolThrottleLocked()
	var wait time.Duration
	if rem := throttle - now.Sub(m.lastBotPushAt); rem > wait {
		wait = rem
	}
	if run != nil {
		if rem := throttle - now.Sub(run.LastPushAt); rem > wait {
			wait = rem
		}
	}
	if wait <= 0 {
		wait = throttle
	}
	m.scheduleToolFlushLocked(wait)
}
func (m *Manager) scheduleToolFlushLocked(delay time.Duration) {
	if m.pendingToolFlush {
		return
	}
	if delay < time.Millisecond {
		delay = time.Millisecond
	}
	m.pendingToolFlush = true
	m.toolFlushTimerGen++
	gen := m.toolFlushTimerGen
	m.toolFlushTimer = time.AfterFunc(delay, func() {
		m.enqueueTimerAction(func() { m.flushPendingToolUpdate(gen) })
	})
}
func (m *Manager) cancelToolFlushLocked() {
	m.pendingToolFlush = false
	m.toolFlushTimerGen++
	if m.toolFlushTimer != nil {
		m.toolFlushTimer.Stop()
		m.toolFlushTimer = nil
	}
}
func (m *Manager) scheduleStartTimerLocked(delay time.Duration) {
	m.cancelStartTimerLocked()
	m.pendingStart = true
	m.startTimerGen++
	gen := m.startTimerGen
	m.startTimer = time.AfterFunc(delay, func() {
		m.enqueueTimerAction(func() { m.flushPendingBotActivityStart(gen) })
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
		m.enqueueTimerAction(func() { m.flushPendingBotActivityEnd(gen) })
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

type remoteHostOfflinePayload struct {
	HostID         string   `json:"hostId"`
	ClearedBotIDs  []string `json:"clearedBotIds,omitempty"`
	ClearedTaskIDs []string `json:"clearedTaskIds,omitempty"`
}

// HandleRemoteHostOffline reconciles iOS Live Activities when a peer host goes
// offline or its remote live state expires. Any stale remote bots/sub-bots are
// removed; if other bots remain active on online hosts an immediate downgrade
// update is pushed, otherwise any lingering Live Activity is ended immediately
// (including across hosts via synced APNs activity tokens).
func (m *Manager) HandleRemoteHostOffline(offlineHostID string, clearedBotIDs, clearedTaskIDs []string) {
	if m == nil || m.activeSender() == nil {
		return
	}
	m.enqueueRawEvent(rawEvent{
		Type: "remote_host_offline",
		Payload: remoteHostOfflinePayload{
			HostID:         strings.TrimSpace(offlineHostID),
			ClearedBotIDs:  cloneStrings(clearedBotIDs),
			ClearedTaskIDs: cloneStrings(clearedTaskIDs),
		},
	})
}

func (m *Manager) handleRemoteHostOffline(payload any) {
	var p remoteHostOfflinePayload
	switch v := payload.(type) {
	case remoteHostOfflinePayload:
		p = v
	case *remoteHostOfflinePayload:
		if v != nil {
			p = *v
		}
	default:
		if !decodePayload(payload, &p) {
			return
		}
	}
	parentCtx := m.parentContext()
	if parentCtx.Err() != nil {
		return
	}
	// Run dispatch guard and beforeDispatch (SyncMeshPushDevices) so we hold
	// up-to-date synced APNs Live Activity tokens registered on the offline host.
	if !m.shouldDispatch(parentCtx) {
		return
	}

	now := m.now()
	clearedTaskSet := make(map[string]struct{}, len(p.ClearedTaskIDs))
	for _, tid := range p.ClearedTaskIDs {
		if id := strings.TrimSpace(tid); id != "" {
			clearedTaskSet[id] = struct{}{}
		}
	}
	clearedBotSet := make(map[string]struct{}, len(p.ClearedBotIDs))
	for _, bid := range p.ClearedBotIDs {
		if id := strings.TrimSpace(bid); id != "" {
			clearedBotSet[id] = struct{}{}
		}
	}

	var firstClearedBotID, firstClearedBotName string
	var firstStartedAt time.Time
	var firstSteps int
	var stateChanged bool

	m.mu.Lock()
	if len(clearedTaskSet) > 0 {
		for botID, clones := range m.activeClones {
			for tid := range clones {
				if _, match := clearedTaskSet[tid]; match {
					delete(clones, tid)
					if botApprs := m.taskApprovals[botID]; botApprs != nil {
						delete(botApprs, tid)
						if len(botApprs) == 0 {
							delete(m.taskApprovals, botID)
						}
					}
					stateChanged = true
				}
			}
			if len(clones) == 0 {
				delete(m.activeClones, botID)
				if run := m.botRuns[botID]; run != nil && run.Busy && !run.MainBusy {
					if firstClearedBotID == "" {
						firstClearedBotID, firstClearedBotName, firstStartedAt, firstSteps = botID, run.BotName, run.StartedAt, run.StepCount
					}
					run.Busy, run.Queued, run.RecentTools, run.ActiveCloneTaskID, run.LastCloneTool = false, 0, nil, "", ""
					stateChanged = true
				}
			}
		}
	}
	for botID := range clearedBotSet {
		if run := m.botRuns[botID]; run != nil && run.Busy {
			if firstClearedBotID == "" {
				firstClearedBotID, firstClearedBotName, firstStartedAt, firstSteps = botID, run.BotName, run.StartedAt, run.StepCount
			}
			run.MainBusy = false
			if len(m.activeClones[botID]) == 0 {
				run.Busy, run.Queued, run.RecentTools, run.ActiveCloneTaskID, run.LastCloneTool = false, 0, nil, "", ""
			}
			stateChanged = true
		}
	}
	if stateChanged {
		m.botStateSeq++
	}
	wasAlive := m.botActivityAlive
	m.mu.Unlock()

	attrs, stateVal, activeCount, snapSeq := m.buildUnifiedBotActivitySnapshotWithSeq()
	if activeCount > 0 {
		if stateChanged {
			m.mu.Lock()
			m.cancelEndTimerLocked()
			m.cancelToolFlushLocked()
			m.pendingCompleted, m.pendingCompletedAttrs, m.botActivityAlive = nil, nil, true
			m.lastBotPushAt = now
			m.mu.Unlock()
			m.deliverUnifiedBotActivityWithSeq(attrs, stateVal, snapSeq, false)
		}
		return
	}

	if !wasAlive && !m.hasAnyUnifiedActivityToken() {
		return
	}
	m.mu.Lock()
	m.cancelStartTimerLocked()
	m.cancelToolFlushLocked()
	m.cancelEndTimerLocked()
	m.pendingCompleted, m.pendingCompletedAttrs, m.botActivityAlive = nil, nil, false
	m.clearStartCooldownLocked()
	m.clearDeviceDeliveredLocked()
	m.mu.Unlock()

	prof := m.resolveBotProfile(firstClearedBotID, firstClearedBotName)
	resolvedName := cmp.Or(strings.TrimSpace(firstClearedBotName), prof.Name, "Pebble")
	if firstStartedAt.IsZero() {
		firstStartedAt = now
	}
	summary := "Host offline; waiting for main bot decision"
	if host := strings.TrimSpace(p.HostID); host != "" && !strings.EqualFold(host, "expired") {
		summary = compactPreview(fmt.Sprintf("%s went offline; waiting for decision", host), 90)
	}
	endAttrs := LiveActivityAttributes{
		Kind:      "bot",
		BotID:     firstClearedBotID,
		BotName:   resolvedName,
		BotAvatar: prof.Avatar,
		BotColor:  prof.Color,
	}
	endState := LiveActivityContentState{
		Phase:      "completed",
		StatusText: "Host offline",
		StepCount:  firstSteps,
		StartedAt:  float64(firstStartedAt.UnixMilli()) / 1000.0,
		Summary:    summary,
		BotID:      firstClearedBotID,
		BotName:    resolvedName,
		BotAvatar:  prof.Avatar,
		BotColor:   prof.Color,
	}
	m.sendUnifiedBotEnd(endAttrs, endState, true)
}

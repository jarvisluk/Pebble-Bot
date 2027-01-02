package push

import (
	"bot-hub/internal/state"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const unifiedBotActivityKey, maxLiveActivityBots, maxLiveActivitySubBots, defaultStartDebounceDelay, defaultIdleEndDelay, pushToStartCooldown = "bots", 4, 3, 1500 * time.Millisecond, 125 * time.Second, 30 * time.Second

var (
	reTakeoverURL         = regexp.MustCompile(`https?://[^\s)\]>,"']+`)
	reTakeoverParenPath   = regexp.MustCompile(`\s*\(\s*(?:(?:/[A-Za-z0-9._~@%+-]+){3,}(?:/[^\s)\]>,"']*)?|[A-Za-z]:\\(?:[^\s\\)\]>,"']+\\){2,}[^\s)\]>,"']*)\s*\)`)
	reTakeoverUnixPath    = regexp.MustCompile(`(?:/[A-Za-z0-9._~@%+-]+){3,}(?:/[^\s)\]>,"']*)?`)
	reTakeoverWindowsPath = regexp.MustCompile(`[A-Za-z]:\\(?:[^\s\\)\]>,"']+\\){2,}[^\s)\]>,"']*`)
	reTakeoverEmptyParens = regexp.MustCompile(`\(\s*\)|\[\s*\]`)
	reTakeoverMultiSpace  = regexp.MustCompile(`\s+`)
)

func compactTakeoverReason(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = reTakeoverURL.ReplaceAllStringFunc(s, func(match string) string {
		trimmed := strings.TrimRight(match, ".,;:!?")
		suffix := match[len(trimmed):]
		u, err := url.Parse(trimmed)
		if err != nil || strings.TrimSpace(u.Host) == "" {
			return match
		}
		host := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(u.Host)), "www.")
		return host + suffix
	})
	s = reTakeoverParenPath.ReplaceAllString(s, "")
	replacePathWithBase := func(match string) string {
		clean := strings.TrimRight(match, `/\.,;:!?`)
		sep := "/"
		if strings.Contains(clean, `\`) {
			sep = `\`
		}
		parts := strings.Split(clean, sep)
		base := ""
		for i := len(parts) - 1; i >= 0; i-- {
			if seg := strings.TrimSpace(parts[i]); seg != "" {
				base = seg
				break
			}
		}
		if base == "" || len([]rune(base)) > 36 {
			return ""
		}
		return base
	}
	s = reTakeoverUnixPath.ReplaceAllStringFunc(s, replacePathWithBase)
	s = reTakeoverWindowsPath.ReplaceAllStringFunc(s, replacePathWithBase)
	s = reTakeoverEmptyParens.ReplaceAllString(s, "")
	s = reTakeoverMultiSpace.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	if maxRunes > 0 {
		s = compactPreview(s, maxRunes)
	}
	return s
}

type unifiedSyncOptions struct {
	allowStart         bool
	immediateStart     bool
	immediateEndIfIdle bool
	startDedupKey      string
	finishedBotID      string
	finishedName       string
	finishedStartedAt  time.Time
	finishedSteps      int
	finishedSummary    string
}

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
	now := m.now()
	var catchUpActive, catchUpCompleted, catchUpEnd bool
	m.mu.Lock()
	if tok != "" {
		m.botActivityAlive = true
		if devID != "" && m.lastStartSentAt != nil {
			delete(m.lastStartSentAt, devID)
		}
		if devID != "" && m.sender != nil && m.store != nil {
			if m.hasAnyActiveLiveActivityLocked() {
				delivered := m.deviceDeliveredSeq[devID]
				if (delivered > 0 && m.botStateSeq > delivered) || m.hasActiveTakeoverLocked() {
					catchUpActive = true
				}
			} else if m.pendingCompleted != nil && m.pendingCompletedAttrs != nil {
				catchUpCompleted = true
			} else if !m.recentlyEndedUnifiedAt.IsZero() && now.Sub(m.recentlyEndedUnifiedAt) <= recentlyEndedTakeoverTTL {
				catchUpEnd = true
			}
		}
	} else if devID != "" && m.deviceDeliveredSeq != nil {
		delete(m.deviceDeliveredSeq, devID)
	}
	m.mu.Unlock()
	if catchUpActive {
		m.enqueueTimerAction(func() { m.deliverUnifiedBotActivityToDevice(devID) })
	} else if catchUpCompleted {
		m.enqueueTimerAction(func() { m.deliverUnifiedBotCompletedToDevice(devID) })
	} else if catchUpEnd {
		m.enqueueTimerAction(func() { m.deliverUnifiedBotEndToDevice(devID, tok) })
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
func (m *Manager) hasActiveTakeoverLocked() bool {
	for _, entry := range m.activeTakeover {
		if entry != nil {
			return true
		}
	}
	return false
}
func (m *Manager) hasAnyActiveLiveActivityLocked() bool {
	return m.hasActiveTakeoverLocked() || m.hasAnyBusyBotLocked()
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
	takeovers := make([]activeTakeoverEntry, 0, len(m.activeTakeover))
	for _, entry := range m.activeTakeover {
		if entry == nil {
			continue
		}
		cp := *entry
		if len(entry.SubBots) > 0 {
			cp.SubBots = append([]LiveActivitySubBotItem(nil), entry.SubBots...)
		}
		takeovers = append(takeovers, cp)
	}
	m.mu.Unlock()
	if len(takeovers) == 0 && len(rawList) == 0 {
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
	if len(takeovers) > 0 {
		slices.SortFunc(takeovers, func(a, b activeTakeoverEntry) int {
			if !a.StartedAt.Equal(b.StartedAt) {
				if a.StartedAt.Before(b.StartedAt) {
					return -1
				}
				return 1
			}
			if c := cmp.Compare(a.Target, b.Target); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
		primary := takeovers[0]
		started := primary.StartedAt
		if started.IsZero() {
			started = m.now()
		}
		cleanReason := compactTakeoverReason(primary.Reason, 120)
		if cleanReason == "" {
			cleanReason = cmp.Or(compactPreview(primary.Reason, 120), "Manual action required")
		}
		primarySubBots := primary.SubBots
		if len(primarySubBots) > 0 {
			copied := make([]LiveActivitySubBotItem, len(primarySubBots))
			copy(copied, primarySubBots)
			for i := range copied {
				copied[i].StatusText = cleanReason
			}
			primarySubBots = copied
		}
		otherRaw := make([]rawActiveBot, 0, len(rawList))
		totalSteps := 0
		for _, r := range rawList {
			totalSteps += r.StepCount
			if primary.BotID != "" && r.BotID == primary.BotID {
				continue
			}
			otherRaw = append(otherRaw, r)
		}
		otherLimit := min(len(otherRaw), maxLiveActivityBots)
		var otherItems []LiveActivityBotItem
		if otherLimit > 0 {
			otherItems = make([]LiveActivityBotItem, 0, otherLimit)
			for i := 0; i < otherLimit; i++ {
				r := otherRaw[i]
				prof := m.resolveBotProfile(r.BotID, r.BotName)
				name := cmp.Or(strings.TrimSpace(r.BotName), prof.Name)
				phase := "running"
				if r.InApproval {
					phase = "approval"
				}
				stText := "Thinking…"
				if r.MainApproval {
					stText = "Approval required"
				} else if r.MainBusy && r.LastTool != "" {
					stText = "Running " + r.LastTool
				} else if r.CloneStatus != "" {
					stText = r.CloneStatus
				}
				rStarted := r.StartedAt
				if rStarted.IsZero() {
					rStarted = started
				}
				otherItems = append(otherItems, LiveActivityBotItem{
					BotID:              r.BotID,
					BotName:            name,
					BotAvatar:          prof.Avatar,
					BotColor:           prof.Color,
					Phase:              phase,
					StatusText:         stText,
					StartedAt:          float64(rStarted.UnixMilli()) / 1000.0,
					ActiveSubBotCount:  r.ActiveCloneCount,
					BlockedSubBotCount: r.BlockedCloneCount,
				})
			}
		}
		attrs := LiveActivityAttributes{
			Kind:       "bot",
			BotID:      primary.BotID,
			BotName:    primary.BotName,
			BotAvatar:  primary.BotAvatar,
			BotColor:   primary.BotColor,
			Target:     primary.Target,
			TargetName: primary.TargetName,
		}
		stateVal := LiveActivityContentState{
			Phase:              "takeover",
			StatusText:         "Waiting for takeover",
			StepCount:          totalSteps,
			StartedAt:          float64(started.UnixMilli()) / 1000.0,
			TakeoverReason:     cleanReason,
			TakeoverTarget:     primary.Target,
			TakeoverCount:      len(takeovers),
			ActiveTaskCount:    len(primarySubBots),
			BotID:              primary.BotID,
			BotName:            primary.BotName,
			BotAvatar:          primary.BotAvatar,
			BotColor:           primary.BotColor,
			TargetName:         primary.TargetName,
			Bots:               otherItems,
			TotalActiveBots:    len(otherRaw),
			SubBots:            primarySubBots,
			BlockedSubBotCount: len(primarySubBots),
		}
		return attrs, stateVal, max(1, len(rawList)), snapSeq
	}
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
	m.syncUnifiedBotActivityWithOptions(unifiedSyncOptions{
		allowStart:        allowStart,
		finishedBotID:     finishedBotID,
		finishedName:      finishedName,
		finishedStartedAt: finishedStartedAt,
		finishedSteps:     finishedSteps,
		finishedSummary:   finishedSummary,
	})
}
func (m *Manager) syncUnifiedBotActivityWithOptions(opts unifiedSyncOptions) {
	if attrs, stateVal, activeCount, snapSeq := m.buildUnifiedBotActivitySnapshotWithSeq(); activeCount > 0 {
		m.mu.Lock()
		m.cancelEndTimerLocked()
		m.cancelEndRetryTimerLocked()
		m.cancelToolFlushLocked()
		if opts.immediateStart {
			m.cancelStartTimerLocked()
		}
		m.pendingCompleted, m.pendingCompletedAttrs, m.botActivityAlive = nil, nil, true
		m.lastUnifiedPhase = stateVal.Phase
		m.recentlyEndedUnifiedAt = time.Time{}
		m.lastBotPushAt = m.now()
		m.mu.Unlock()
		m.deliverUnifiedBotActivityWithOptions(attrs, stateVal, snapSeq, opts.allowStart, opts.immediateStart, opts.startDedupKey)
		return
	}
	m.mu.Lock()
	m.cancelStartTimerLocked()
	m.cancelToolFlushLocked()
	wasAlive, idleDelay := m.botActivityAlive, m.idleEndDelay
	m.mu.Unlock()
	if !wasAlive && !m.hasAnyUnifiedActivityToken() {
		if opts.immediateEndIfIdle {
			m.mu.Lock()
			m.recentlyEndedUnifiedAt = m.now()
			m.lastUnifiedPhase = ""
			m.mu.Unlock()
		}
		return
	}
	prof := m.resolveBotProfile(opts.finishedBotID, opts.finishedName)
	resolvedName := cmp.Or(strings.TrimSpace(opts.finishedName), prof.Name)
	finishedStartedAt := opts.finishedStartedAt
	if finishedStartedAt.IsZero() {
		finishedStartedAt = m.now()
	}
	summary := compactPreview(opts.finishedSummary, 90)
	summary = cmp.Or(summary, "Task completed")
	completedAttrs, completedState := LiveActivityAttributes{Kind: "bot", BotID: opts.finishedBotID, BotName: resolvedName, BotAvatar: prof.Avatar, BotColor: prof.Color}, LiveActivityContentState{Phase: "completed", StatusText: "Completed", StepCount: opts.finishedSteps, StartedAt: float64(finishedStartedAt.UnixMilli()) / 1000.0, Summary: summary, BotID: opts.finishedBotID, BotName: resolvedName, BotAvatar: prof.Avatar, BotColor: prof.Color}
	if opts.immediateEndIfIdle || idleDelay <= 0 {
		m.mu.Lock()
		m.cancelEndTimerLocked()
		m.cancelEndRetryTimerLocked()
		m.pendingCompleted, m.pendingCompletedAttrs, m.botActivityAlive = nil, nil, false
		m.lastUnifiedPhase = ""
		m.recentlyEndedUnifiedAt = m.now()
		m.clearStartCooldownLocked()
		m.clearDeviceDeliveredLocked()
		m.mu.Unlock()
		m.sendUnifiedBotEnd(completedAttrs, completedState, opts.immediateEndIfIdle)
		return
	}
	m.sendUnifiedBotCompletedUpdate(completedAttrs, completedState)
	m.mu.Lock()
	m.pendingCompleted, m.pendingCompletedAttrs = &completedState, &completedAttrs
	m.lastUnifiedPhase = "completed"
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
	m.deliverUnifiedBotActivityWithOptions(attrs, stateVal, snapSeq, allowStart, false, "")
}
func (m *Manager) deliverUnifiedBotActivityWithOptions(attrs LiveActivityAttributes, stateVal LiveActivityContentState, snapSeq uint64, allowStart, immediateStart bool, startDedupKey string) {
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
	claimedStart := false
	tryClaimStart := func() bool {
		if startDedupKey == "" || claimedStart {
			return true
		}
		if !m.claimAlertDedup(parentCtx, startDedupKey, 2*time.Minute) {
			return false
		}
		claimedStart = true
		return true
	}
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
				if tryClaimStart() && m.tryMarkStartSent(d.DeviceID, now) {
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
		if immediateStart || startDelay <= 0 {
			if tryClaimStart() && m.tryMarkStartSent(d.DeviceID, now) {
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
func (m *Manager) deliverUnifiedBotCompletedToDevice(deviceID string) {
	parentCtx := m.parentContext()
	sender := m.activeSender()
	if parentCtx.Err() != nil || m.store == nil || sender == nil || strings.TrimSpace(deviceID) == "" {
		return
	}
	m.mu.Lock()
	if m.hasAnyActiveLiveActivityLocked() || m.pendingCompleted == nil || m.pendingCompletedAttrs == nil {
		m.mu.Unlock()
		return
	}
	attrs, stateVal := *m.pendingCompletedAttrs, *m.pendingCompleted
	m.mu.Unlock()
	d, ok, err := m.store.GetPushDevice(deviceID)
	if err != nil || !ok || !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(sender, d.Platform) {
		return
	}
	actToken := strings.TrimSpace(d.ActivityTokens[unifiedBotActivityKey])
	if actToken == "" {
		return
	}
	apnsTS := m.nextAPNsTimestamp(m.now().Unix())
	_ = m.sendSingleLiveActivity(parentCtx, d, "update", actToken, "activity", unifiedBotActivityKey, attrs, stateVal, apnsTS, 0)
}
func (m *Manager) deliverUnifiedBotEndToDevice(deviceID, expectedToken string) {
	parentCtx := m.parentContext()
	sender := m.activeSender()
	if parentCtx.Err() != nil || m.store == nil || sender == nil || strings.TrimSpace(deviceID) == "" {
		return
	}
	m.mu.Lock()
	stillActive := m.hasAnyActiveLiveActivityLocked() || m.pendingCompleted != nil
	m.mu.Unlock()
	if stillActive {
		return
	}
	d, ok, err := m.store.GetPushDevice(deviceID)
	if err != nil || !ok || !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(sender, d.Platform) {
		return
	}
	actToken := strings.TrimSpace(d.ActivityTokens[unifiedBotActivityKey])
	if actToken == "" || (expectedToken != "" && actToken != expectedToken) {
		return
	}
	now := m.now()
	nowUnix := now.Unix()
	apnsTS := m.nextAPNsTimestamp(nowUnix)
	endAttrs := LiveActivityAttributes{Kind: "bot", BotName: "Pebble"}
	endState := LiveActivityContentState{Phase: "completed", StatusText: "Completed", StartedAt: float64(now.UnixMilli()) / 1000.0, Summary: "Task completed"}
	if err := m.sendSingleLiveActivity(parentCtx, d, "end", actToken, "activity", unifiedBotActivityKey, endAttrs, endState, apnsTS, nowUnix); err == nil && parentCtx.Err() == nil {
		m.clearInvalidToken(d.DeviceID, "activity", unifiedBotActivityKey, actToken)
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
const (
	defaultUnifiedEndRetryBaseDelay   = 5 * time.Second
	defaultUnifiedEndRetryMaxAttempts = 4
)

func (m *Manager) effectiveUnifiedEndRetryBaseDelay() time.Duration {
	if m != nil && m.endRetryBaseDelay > 0 {
		return m.endRetryBaseDelay
	}
	return defaultUnifiedEndRetryBaseDelay
}

func (m *Manager) effectiveUnifiedEndRetryMaxAttempts() int {
	if m != nil && m.endRetryMaxAttempts > 0 {
		return m.endRetryMaxAttempts
	}
	return defaultUnifiedEndRetryMaxAttempts
}

func (m *Manager) sendUnifiedBotEnd(attrs LiveActivityAttributes, stateVal LiveActivityContentState, immediateDismiss bool) {
	m.sendUnifiedBotEndAttempt(attrs, stateVal, immediateDismiss, 0)
}

func (m *Manager) sendUnifiedBotEndAttempt(attrs LiveActivityAttributes, stateVal LiveActivityContentState, immediateDismiss bool, retryAttempt int) {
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
	needsRetry := false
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
		sendErr := m.sendSingleLiveActivity(parentCtx, d, "end", actToken, "activity", unifiedBotActivityKey, attrs, stateVal, apnsTS, dismissDate)
		if sendErr == nil {
			if parentCtx.Err() == nil {
				m.clearInvalidToken(d.DeviceID, "activity", unifiedBotActivityKey, actToken)
			}
		} else if !errors.Is(sendErr, ErrInvalidToken) && !errors.Is(sendErr, context.Canceled) && parentCtx.Err() == nil {
			// Retain the activity token when end push fails so a subsequent retry can
			// dismiss the Live Activity instead of leaving it stuck on screen for 8h.
			needsRetry = true
		}
	}
	if needsRetry && parentCtx.Err() == nil && retryAttempt < m.effectiveUnifiedEndRetryMaxAttempts() {
		delay := m.effectiveUnifiedEndRetryBaseDelay() << retryAttempt
		m.mu.Lock()
		if !m.closed && !m.hasAnyActiveLiveActivityLocked() {
			m.scheduleUnifiedEndRetryLocked(attrs, stateVal, immediateDismiss, retryAttempt+1, delay)
		}
		m.mu.Unlock()
	}
}

func (m *Manager) scheduleUnifiedEndRetryLocked(attrs LiveActivityAttributes, stateVal LiveActivityContentState, immediateDismiss bool, nextAttempt int, delay time.Duration) {
	m.cancelEndRetryTimerLocked()
	if delay < time.Millisecond {
		delay = time.Millisecond
	}
	m.endRetryTimerGen++
	gen := m.endRetryTimerGen
	m.endRetryTimer = time.AfterFunc(delay, func() {
		m.enqueueTimerAction(func() {
			m.mu.Lock()
			if m.closed || gen != m.endRetryTimerGen {
				m.mu.Unlock()
				return
			}
			m.endRetryTimer = nil
			if m.hasAnyActiveLiveActivityLocked() || m.pendingCompleted != nil {
				m.mu.Unlock()
				return
			}
			m.mu.Unlock()
			m.sendUnifiedBotEndAttempt(attrs, stateVal, immediateDismiss, nextAttempt)
		})
	})
}

func (m *Manager) cancelEndRetryTimerLocked() {
	m.endRetryTimerGen++
	if m.endRetryTimer != nil {
		m.endRetryTimer.Stop()
		m.endRetryTimer = nil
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
	if m.hasAnyActiveLiveActivityLocked() {
		m.mu.Unlock()
		return
	}
	completedState, completedAttrs := m.pendingCompleted, m.pendingCompletedAttrs
	m.pendingCompleted, m.pendingCompletedAttrs, m.botActivityAlive = nil, nil, false
	m.lastUnifiedPhase = ""
	m.recentlyEndedUnifiedAt = m.now()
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
	var clearedTakeovers []*activeTakeoverEntry
	hostID := strings.TrimSpace(p.HostID)

	m.mu.Lock()
	for target, entry := range m.activeTakeover {
		if entry == nil {
			continue
		}
		hostMatch := hostID != "" && !strings.EqualFold(hostID, "expired") && (strings.EqualFold(entry.OriginHostID, hostID) || strings.EqualFold(entry.Target, "host:"+hostID) || strings.HasPrefix(strings.ToLower(entry.Target), "host:"+strings.ToLower(hostID)+":"))
		_, taskMatch := clearedTaskSet[entry.TaskID]
		_, botMatch := clearedBotSet[entry.BotID]
		if hostMatch || taskMatch || botMatch {
			m.cancelPendingTakeoverTimerLocked(target)
			delete(m.activeTakeover, target)
			clearedTakeovers = append(clearedTakeovers, entry)
			if m.recentlyEndedTakeovers == nil {
				m.recentlyEndedTakeovers = make(map[string]time.Time)
			}
			for _, k := range entry.AliasKeys {
				m.recentlyEndedTakeovers[k] = now
			}
			if firstClearedBotID == "" && entry.BotID != "" {
				firstClearedBotID, firstClearedBotName, firstStartedAt = entry.BotID, entry.BotName, entry.StartedAt
			}
			stateChanged = true
		}
	}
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

	for _, prev := range clearedTakeovers {
		m.pushDesktopTakeoverEnd(prev)
	}

	attrs, stateVal, activeCount, snapSeq := m.buildUnifiedBotActivitySnapshotWithSeq()
	if activeCount > 0 {
		if stateChanged {
			m.mu.Lock()
			m.cancelEndTimerLocked()
			m.cancelEndRetryTimerLocked()
			m.cancelToolFlushLocked()
			m.pendingCompleted, m.pendingCompletedAttrs, m.botActivityAlive = nil, nil, true
			m.lastUnifiedPhase = stateVal.Phase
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
	m.cancelEndRetryTimerLocked()
	m.pendingCompleted, m.pendingCompletedAttrs, m.botActivityAlive = nil, nil, false
	m.lastUnifiedPhase = ""
	m.recentlyEndedUnifiedAt = now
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

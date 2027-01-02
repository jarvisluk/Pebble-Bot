package push

import (
	"bot-hub/internal/state"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	alertDedupWindow           = 30 * time.Second
	botMessageDedupWindow      = 10 * time.Minute
	projectDivergedDedupWindow = 24 * time.Hour
	systemAlertDedupWindow     = time.Hour
	defaultAlertSendTimeout    = 10 * time.Second
	defaultAlertMaxAttempts    = 3
	defaultAlertRetryBaseDelay = 500 * time.Millisecond
)

func buildAlertDedupKey(kind, collapseID, botID, target string, alert APSAlert) string {
	parts := [7]string{
		strings.TrimSpace(kind),
		strings.TrimSpace(collapseID),
		strings.TrimSpace(botID),
		strings.TrimSpace(target),
		strings.TrimSpace(alert.Title),
		strings.TrimSpace(alert.Subtitle),
		strings.TrimSpace(alert.Body),
	}
	total := 7
	for _, p := range parts {
		total += len(p)
	}
	var sum [sha256.Size]byte
	if total <= 512 {
		var stackBuf [512]byte
		buf := stackBuf[:0]
		for _, p := range parts {
			buf = append(buf, p...)
			buf = append(buf, 0)
		}
		sum = sha256.Sum256(buf)
	} else {
		h := sha256.New()
		var zero [1]byte
		for _, p := range parts {
			_, _ = h.Write([]byte(p))
			_, _ = h.Write(zero[:])
		}
		h.Sum(sum[:0])
	}
	var hexBuf [24]byte
	hex.Encode(hexBuf[:], sum[:12])
	return string(hexBuf[:])
}
func takeoverActivityKeys(target, originHostID, selfHostID string) []string {
	t := cmp.Or(strings.TrimSpace(target), "local")
	origin := strings.TrimSpace(originHostID)
	if origin == "" {
		origin = strings.TrimSpace(selfHostID)
	}
	keys := make([]string, 0, 4)
	add := func(k string) {
		if k == "" {
			return
		}
		for _, ex := range keys {
			if ex == k {
				return
			}
		}
		keys = append(keys, k)
	}
	add("desktop:" + t)
	if origin != "" {
		switch {
		case strings.EqualFold(t, "local"):
			add("desktop:host:" + origin)
		case strings.HasPrefix(t, "local:virtual:"):
			slot := strings.TrimPrefix(t, "local:virtual:")
			if slot != "" {
				add("desktop:host:" + origin + ":virtual:" + slot)
				add("desktop:virtual:" + slot)
			}
		case strings.HasPrefix(t, "virtual:"):
			slot := strings.TrimPrefix(t, "virtual:")
			if slot != "" {
				add("desktop:local:virtual:" + slot)
				add("desktop:host:" + origin + ":virtual:" + slot)
			}
		case strings.EqualFold(t, "host:"+origin):
			add("desktop:local")
		case strings.HasPrefix(t, "host:"+origin+":virtual:"):
			slot := strings.TrimPrefix(t, "host:"+origin+":virtual:")
			if slot != "" {
				add("desktop:local:virtual:" + slot)
				add("desktop:virtual:" + slot)
			}
		}
	}
	return keys
}

func buildTakeoverLiveActivityPayload(entry *activeTakeoverEntry) (LiveActivityAttributes, LiveActivityContentState) {
	if entry == nil {
		return LiveActivityAttributes{Kind: "desktop"}, LiveActivityContentState{Phase: "takeover", StatusText: "Waiting for takeover"}
	}
	attrs := LiveActivityAttributes{
		Kind:       "desktop",
		BotID:      entry.BotID,
		BotName:    entry.BotName,
		BotAvatar:  entry.BotAvatar,
		BotColor:   entry.BotColor,
		Target:     entry.Target,
		TargetName: entry.TargetName,
	}
	var subBots []LiveActivitySubBotItem
	if len(entry.SubBots) > 0 {
		subBots = make([]LiveActivitySubBotItem, len(entry.SubBots))
		copy(subBots, entry.SubBots)
	}
	stateVal := LiveActivityContentState{
		Phase:              "takeover",
		StatusText:         "Waiting for takeover",
		StartedAt:          float64(entry.StartedAt.UnixMilli()) / 1000.0,
		TakeoverReason:     entry.Reason,
		BotID:              entry.BotID,
		BotName:            entry.BotName,
		BotAvatar:          entry.BotAvatar,
		BotColor:           entry.BotColor,
		TargetName:         entry.TargetName,
		SubBots:            subBots,
		ActiveTaskCount:    len(subBots),
		BlockedSubBotCount: len(subBots),
	}
	return attrs, stateVal
}

func buildTakeoverEndLiveActivityPayload(entry *activeTakeoverEntry, now time.Time) (LiveActivityAttributes, LiveActivityContentState) {
	attrs := LiveActivityAttributes{Kind: "desktop"}
	stateVal := LiveActivityContentState{
		Phase:      "completed",
		StatusText: "Takeover resolved",
		StartedAt:  float64(now.UnixMilli()) / 1000.0,
		Summary:    "Automation resumed",
	}
	if entry != nil {
		attrs.BotID = entry.BotID
		attrs.BotName = entry.BotName
		attrs.BotAvatar = entry.BotAvatar
		attrs.BotColor = entry.BotColor
		attrs.Target = entry.Target
		attrs.TargetName = entry.TargetName
		stateVal.BotID = entry.BotID
		stateVal.BotName = entry.BotName
		stateVal.BotAvatar = entry.BotAvatar
		stateVal.BotColor = entry.BotColor
		stateVal.TargetName = entry.TargetName
	}
	return attrs, stateVal
}

func (m *Manager) cancelPendingTakeoverTimerLocked(target string) {
	if m.pendingTakeoverTimers == nil {
		return
	}
	if ent := m.pendingTakeoverTimers[target]; ent != nil && ent.timer != nil {
		ent.timer.Stop()
	}
	delete(m.pendingTakeoverTimers, target)
}

func (m *Manager) scheduleRemoteTakeoverStart(entry *activeTakeoverEntry, delay time.Duration) {
	if entry == nil {
		return
	}
	target, id := entry.Target, entry.ID
	m.mu.Lock()
	if m.ctx != nil && m.ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	if m.pendingTakeoverTimers == nil {
		m.pendingTakeoverTimers = make(map[string]*syncedPushTimerEntry)
	}
	m.cancelPendingTakeoverTimerLocked(target)
	m.syncedTimerSeq++
	gen := m.syncedTimerSeq
	ent := &syncedPushTimerEntry{
		gen: gen,
		timer: time.AfterFunc(delay, func() {
			m.enqueueTimerAction(func() {
				m.mu.Lock()
				curTimer := m.pendingTakeoverTimers[target]
				if curTimer == nil || curTimer.gen != gen {
					m.mu.Unlock()
					return
				}
				delete(m.pendingTakeoverTimers, target)
				active := m.activeTakeover[target]
				m.mu.Unlock()
				if active == nil || active.ID != id {
					return
				}
				m.dispatchTakeoverStart(active, true)
			})
		}),
	}
	m.pendingTakeoverTimers[target] = ent
	m.mu.Unlock()
}

func (m *Manager) dispatchTakeoverStart(entry *activeTakeoverEntry, isRemote bool) {
	if entry == nil {
		return
	}
	deepLink := "pebble://desktop?target=" + url.QueryEscape(entry.Target)
	zzIf(entry.BotID != "", func() { deepLink += "&bot=" + url.QueryEscape(entry.BotID) })
	title := "Remote desktop takeover needed"
	targetDisplay := compactPreview(cmp.Or(entry.TargetName, entry.Target), 64)
	subtitle := targetDisplay
	loc := &PushLoc{}
	if entry.BotName != "" {
		title = entry.BotName
		switch {
		case entry.TaskLabel != "" && targetDisplay != "" && !strings.EqualFold(targetDisplay, "local"):
			subtitle = compactPreview(entry.TaskLabel+" · Takeover needed ("+targetDisplay+")", 80)
			loc.SubtitleKey = LocKeyTakeoverSubtitleTaskTarget
			loc.SubtitleArgs = []string{entry.TaskLabel, targetDisplay}
		case entry.TaskLabel != "":
			subtitle = compactPreview(entry.TaskLabel+" · Takeover needed", 80)
			loc.SubtitleKey = LocKeyTakeoverSubtitleTask
			loc.SubtitleArgs = []string{entry.TaskLabel}
		case targetDisplay != "" && !strings.EqualFold(targetDisplay, "local"):
			subtitle = compactPreview("Takeover needed · "+targetDisplay, 80)
			loc.SubtitleKey = LocKeyTakeoverSubtitleTarget
			loc.SubtitleArgs = []string{targetDisplay}
		default:
			subtitle = "Takeover needed"
			loc.SubtitleKey = LocKeyTakeoverSubtitle
		}
	} else {
		loc.TitleKey = LocKeyTakeoverTitle
	}
	if entry.ReasonIsDefault {
		loc.BodyKey = LocKeyTakeoverBodyDefault
	}
	dedupKey := ""
	if strings.TrimSpace(entry.ID) != "" {
		dedupKey = "takeover:" + strings.TrimSpace(entry.ID)
	}
	m.pushAlertInternalWithLoc(
		APSAlert{Title: title, Subtitle: subtitle, Body: entry.Reason},
		loc,
		"time-sensitive",
		"takeover-"+entry.Target,
		deepLink,
		entry.BotID,
		entry.Target,
		"takeover",
		dedupKey,
		alertDedupWindow,
		entry.TaskID,
		entry.TaskLabel,
	)
	laStartDedupKey := ""
	if strings.TrimSpace(entry.ID) != "" {
		laStartDedupKey = "la_takeover_start:" + strings.TrimSpace(entry.ID)
	}
	m.syncUnifiedBotActivityWithOptions(unifiedSyncOptions{
		allowStart:     true,
		immediateStart: true,
		startDedupKey:  laStartDedupKey,
	})
}

func (m *Manager) handleTakeover(payload any) {
	var p struct {
		Items []struct {
			ID           string `json:"id"`
			Target       string `json:"target"`
			TargetName   string `json:"targetName"`
			BotID        string `json:"botId"`
			BotName      string `json:"botName"`
			TaskID       string `json:"taskId"`
			DeviceID     string `json:"deviceId"`
			OriginHostID string `json:"originHostId"`
			Reason       string `json:"reason"`
			App          string `json:"app"`
		} `json:"items"`
	}
	if !decodePayload(payload, &p) {
		return
	}
	now := m.now()
	m.mu.Lock()
	selfHostID := m.selfHostID
	m.mu.Unlock()
	current := make(map[string]*activeTakeoverEntry, len(p.Items))
	type startAction struct {
		entry    *activeTakeoverEntry
		isRemote bool
	}
	var toStart []startAction
	var takeoverMutated bool
	for _, item := range p.Items {
		target := cmp.Or(strings.TrimSpace(item.Target), "local")
		originHostID := strings.TrimSpace(item.OriginHostID)
		botID := strings.TrimSpace(item.BotID)
		taskID := strings.TrimSpace(item.TaskID)
		reason := compactTakeoverReason(item.Reason, 160)
		if reason == "" {
			reason = compactPreview(item.Reason, 160)
		}
		reasonIsDefault := reason == ""
		reason = cmp.Or(reason, "Manual action required")
		var botName, botAvatar, botColor string
		if botID != "" {
			prof := m.resolveBotProfile(botID, item.BotName)
			botName, botAvatar, botColor = prof.Name, prof.Avatar, prof.Color
		} else {
			botName = strings.TrimSpace(item.BotName)
		}
		var taskLabel string
		var subBots []LiveActivitySubBotItem
		if taskID != "" {
			taskLabel = m.resolveTaskLabel(botID, taskID)
			subBots = []LiveActivitySubBotItem{{
				TaskID:     taskID,
				Label:      cmp.Or(taskLabel, taskID),
				Color:      resolveSubBotColorHex(cmp.Or(taskID, taskLabel), botColor),
				Phase:      "takeover",
				StatusText: reason,
			}}
		}
		targetName := strings.TrimSpace(item.TargetName)
		if targetName == "" || strings.EqualFold(targetName, "local") {
			if !strings.EqualFold(target, "local") && (strings.HasPrefix(target, "host:") || strings.HasPrefix(target, "node:")) {
				targetName = cmp.Or(m.resolveHostLabel(target), target)
			} else {
				targetName = target
			}
		}
		aliasKeys := takeoverActivityKeys(target, originHostID, selfHostID)
		entry := &activeTakeoverEntry{
			ID:              strings.TrimSpace(item.ID),
			Target:          target,
			TargetName:      targetName,
			OriginHostID:    originHostID,
			BotID:           botID,
			BotName:         botName,
			BotAvatar:       botAvatar,
			BotColor:        botColor,
			TaskID:          taskID,
			TaskLabel:       taskLabel,
			Reason:          reason,
			ReasonIsDefault: reasonIsDefault,
			SubBots:         subBots,
			AliasKeys:       aliasKeys,
			StartedAt:       now,
		}
		current[target] = entry
		m.mu.Lock()
		prev := m.activeTakeover[target]
		if prev != nil && prev.ID == entry.ID {
			entry.StartedAt = prev.StartedAt
		}
		if prev == nil || prev.ID != entry.ID || prev.Reason != entry.Reason || prev.TargetName != entry.TargetName || prev.BotID != entry.BotID || prev.TaskID != entry.TaskID {
			takeoverMutated = true
		}
		m.activeTakeover[target] = entry
		for _, k := range aliasKeys {
			delete(m.recentlyEndedTakeovers, k)
		}
		if taskID != "" {
			delete(m.recentlyClearedTakeoverTasks, taskID)
		}
		m.mu.Unlock()
		if prev == nil || prev.ID != entry.ID {
			isRemote := originHostID != "" && selfHostID != "" && !strings.EqualFold(originHostID, selfHostID)
			toStart = append(toStart, startAction{entry: entry, isRemote: isRemote})
		}
	}
	m.mu.Lock()
	wasTakeoverPhase := m.lastUnifiedPhase == "takeover"
	var cleared []*activeTakeoverEntry
	for target, prev := range m.activeTakeover {
		if _, ok := current[target]; !ok {
			m.cancelPendingTakeoverTimerLocked(target)
			delete(m.activeTakeover, target)
			if prev != nil {
				cleared = append(cleared, prev)
				takeoverMutated = true
				if m.recentlyEndedTakeovers == nil {
					m.recentlyEndedTakeovers = make(map[string]time.Time)
				}
				for _, k := range prev.AliasKeys {
					m.recentlyEndedTakeovers[k] = now
				}
				if prev.TaskID != "" {
					if m.recentlyClearedTakeoverTasks == nil {
						m.recentlyClearedTakeoverTasks = make(map[string]time.Time)
					}
					m.recentlyClearedTakeoverTasks[prev.TaskID] = now
					if clones := m.activeClones[prev.BotID]; clones != nil {
						if info := clones[prev.TaskID]; info != nil && info.Status == state.TaskStatusWaitingTakeover {
							info.Status = state.TaskStatusRunning
						}
					}
				}
			}
		}
	}
	for k, ts := range m.recentlyEndedTakeovers {
		if now.Sub(ts) > recentlyEndedTakeoverTTL {
			delete(m.recentlyEndedTakeovers, k)
		}
	}
	for tid, ts := range m.recentlyClearedTakeoverTasks {
		if now.Sub(ts) > 30*time.Second {
			delete(m.recentlyClearedTakeoverTasks, tid)
		}
	}
	if takeoverMutated {
		m.botStateSeq++
	}
	m.mu.Unlock()
	var dispatchedImmediateStart bool
	for _, st := range toStart {
		if st.isRemote {
			if delay := m.effectiveSyncedPushGraceDelay(); delay > 0 {
				m.scheduleRemoteTakeoverStart(st.entry, delay)
				continue
			}
		}
		m.dispatchTakeoverStart(st.entry, st.isRemote)
		dispatchedImmediateStart = true
	}
	for _, prev := range cleared {
		m.pushDesktopTakeoverEnd(prev)
	}
	if len(current) == 0 {
		m.endAllLegacyDesktopTokens()
	}
	if len(cleared) > 0 || (len(current) == 0 && wasTakeoverPhase) {
		var finishedBotID, finishedName string
		var finishedStartedAt time.Time
		if len(cleared) > 0 {
			finishedBotID = cleared[0].BotID
			finishedName = cleared[0].BotName
			finishedStartedAt = cleared[0].StartedAt
		}
		m.syncUnifiedBotActivityWithOptions(unifiedSyncOptions{
			allowStart:         false,
			immediateEndIfIdle: true,
			finishedBotID:      finishedBotID,
			finishedName:       finishedName,
			finishedStartedAt:  finishedStartedAt,
			finishedSummary:    "Takeover resolved",
		})
	} else if takeoverMutated && !dispatchedImmediateStart && len(toStart) == 0 && len(current) > 0 {
		m.syncUnifiedBotActivityWithOptions(unifiedSyncOptions{allowStart: false})
	}
}
func (m *Manager) handleQuestions(payload any) {
	var p struct {
		Items []struct {
			ID      string `json:"id"`
			BotID   string `json:"botId"`
			BotName string `json:"botName"`
			Title   string `json:"title"`
			Prompt  string `json:"prompt"`
		} `json:"items"`
	}
	if !decodePayload(payload, &p) {
		return
	}
	current := make(map[string]bool, len(p.Items))
	for _, item := range p.Items {
		current[item.ID] = true
		m.mu.Lock()
		seen := m.knownQuestions[item.ID]
		m.knownQuestions[item.ID] = true
		m.mu.Unlock()
		if seen {
			continue
		}
		name := m.resolveBotProfile(item.BotID, item.BotName).Name
		name = cmp.Or(name, "Bot")
		body := compactPreview(item.Title, 120)
		zzIf(body == "", func() { body = compactPreview(item.Prompt, 120) })
		loc := &PushLoc{
			TitleKey:  LocKeyQuestionTitle,
			TitleArgs: []string{name},
		}
		if body == "" {
			body = "Waiting for your reply"
			loc.BodyKey = LocKeyQuestionBodyDefault
		}
		m.pushAlertWithLoc(APSAlert{Title: name + " is waiting for a reply", Body: body}, loc, "active", "question-"+item.BotID, "pebble://bot/"+url.PathEscape(item.BotID), item.BotID, "", "question")
	}
	m.mu.Lock()
	for id := range m.knownQuestions {
		zzIf(!current[id], func() { delete(m.knownQuestions, id) })
	}
	m.mu.Unlock()
}
func (m *Manager) handleSecrets(payload any) {
	var p struct {
		Items []struct {
			ID      string `json:"id"`
			BotID   string `json:"botId"`
			BotName string `json:"botName"`
		} `json:"items"`
	}
	if !decodePayload(payload, &p) {
		return
	}
	current := make(map[string]bool, len(p.Items))
	for _, item := range p.Items {
		current[item.ID] = true
		m.mu.Lock()
		seen := m.knownSecrets[item.ID]
		m.knownSecrets[item.ID] = true
		m.mu.Unlock()
		if seen {
			continue
		}
		name := m.resolveBotProfile(item.BotID, item.BotName).Name
		name = cmp.Or(name, "Bot")
		loc := &PushLoc{
			TitleKey:  LocKeySecretTitle,
			TitleArgs: []string{name},
			BodyKey:   LocKeySecretBodyDefault,
		}
		m.pushAlertWithLoc(APSAlert{Title: name + " is waiting for input", Body: "Input required"}, loc, "active", "secret-"+item.BotID, "pebble://bot/"+url.PathEscape(item.BotID), item.BotID, "", "secret")
	}
	m.mu.Lock()
	for id := range m.knownSecrets {
		zzIf(!current[id], func() { delete(m.knownSecrets, id) })
	}
	m.mu.Unlock()
}
func (m *Manager) handleApprovals(payload any) {
	var p struct {
		Items []struct {
			ID        string `json:"id"`
			BotID     string `json:"botId"`
			BotName   string `json:"botName"`
			TaskID    string `json:"taskId"`
			TaskAlias string `json:"taskAlias"`
			TaskTitle string `json:"taskTitle"`
			ToolName  string `json:"toolName"`
			Title     string `json:"title"`
			Summary   string `json:"summary"`
		} `json:"items"`
	}
	if !decodePayload(payload, &p) {
		return
	}
	currentIDs, currentBots, currentMainBots := make(map[string]bool, len(p.Items)), make(map[string]bool), make(map[string]bool)
	currentTaskApprs := make(map[string]map[string]string)
	for _, item := range p.Items {
		currentIDs[item.ID] = true
		botID := strings.TrimSpace(item.BotID)
		taskID := strings.TrimSpace(item.TaskID)
		if botID != "" {
			currentBots[botID] = true
			if taskID == "" {
				currentMainBots[botID] = true
			}
		}
		label := compactPreview(item.ToolName, 64)
		zzIf(label == "", func() { label = compactPreview(item.Title, 64) })
		summary, body := compactPreview(item.Summary, 100), label
		if summary != "" {
			if body != "" {
				body += ": " + summary
			} else {
				body = summary
			}
		}
		bodyIsDefault := body == ""
		body = cmp.Or(body, "Approval required to run action")
		if botID != "" && taskID != "" {
			byTask := currentTaskApprs[botID]
			if byTask == nil {
				byTask = make(map[string]string)
				currentTaskApprs[botID] = byTask
			}
			byTask[taskID] = body
		}

		m.mu.Lock()
		seen := m.knownApprovals[item.ID]
		m.knownApprovals[item.ID] = true
		run := m.botRuns[botID]
		var startedAt time.Time
		var steps, queued int
		zzIf(run != nil, func() { startedAt, steps, queued = run.StartedAt, run.StepCount, run.Queued })
		if botID != "" && taskID != "" {
			if clones := m.activeClones[botID]; clones != nil {
				if info := clones[taskID]; info != nil {
					if info.Alias == "" && strings.TrimSpace(item.TaskAlias) != "" {
						info.Alias = strings.TrimSpace(item.TaskAlias)
					}
					if info.Title == "" && strings.TrimSpace(item.TaskTitle) != "" {
						info.Title = strings.TrimSpace(item.TaskTitle)
					}
				}
			}
		}
		m.mu.Unlock()
		if seen {
			continue
		}
		name := m.resolveBotProfile(botID, item.BotName).Name
		name = cmp.Or(name, "Bot")
		apprLoc := &PushLoc{
			TitleKey:  LocKeyApprovalTitle,
			TitleArgs: []string{name},
		}
		if bodyIsDefault {
			apprLoc.BodyKey = LocKeyApprovalBodyDefault
		}
		m.pushAlertWithLoc(APSAlert{Title: name + " needs approval", Body: body}, apprLoc, "time-sensitive", "approval-"+botID, "pebble://bot/"+url.PathEscape(botID), botID, "", "approval")
		if botID != "" {
			zzIf(startedAt.IsZero(), func() { startedAt = m.now() })
			m.mu.Lock()
			m.activeApprovalBots[botID] = true
			if taskID != "" {
				if m.taskApprovals[botID] == nil {
					m.taskApprovals[botID] = make(map[string]string)
				}
				m.taskApprovals[botID][taskID] = body
				if m.approvalSummary[botID] == "" {
					m.approvalSummary[botID] = body
				}
			} else {
				m.mainApprovalBots[botID] = true
				m.approvalSummary[botID] = body
			}
			if run := m.botRuns[botID]; run == nil || !run.Busy {
				m.botRuns[botID] = &botRunState{BotID: botID, BotName: name, StartedAt: startedAt, StepCount: steps, Queued: queued, MainBusy: taskID == "", Busy: true}
			}
			m.botStateSeq++
			m.mu.Unlock()
			m.syncUnifiedBotActivity(false, "", "", time.Time{}, 0, "")
		}
	}
	var restoredAny bool
	m.mu.Lock()
	for id := range m.knownApprovals {
		zzIf(!currentIDs[id], func() { delete(m.knownApprovals, id) })
	}
	for botID := range m.mainApprovalBots {
		if !currentMainBots[botID] {
			delete(m.mainApprovalBots, botID)
			restoredAny = true
		}
	}
	for botID, prevTasks := range m.taskApprovals {
		nextTasks := currentTaskApprs[botID]
		if len(nextTasks) == 0 {
			delete(m.taskApprovals, botID)
			if len(prevTasks) > 0 {
				restoredAny = true
			}
			continue
		}
		for tid := range prevTasks {
			if _, ok := nextTasks[tid]; !ok {
				restoredAny = true
			}
		}
		m.taskApprovals[botID] = nextTasks
	}
	for botID, nextTasks := range currentTaskApprs {
		if _, ok := m.taskApprovals[botID]; !ok {
			m.taskApprovals[botID] = nextTasks
		}
	}
	for botID := range m.activeApprovalBots {
		if !currentBots[botID] {
			delete(m.activeApprovalBots, botID)
			delete(m.mainApprovalBots, botID)
			delete(m.approvalSummary, botID)
			delete(m.taskApprovals, botID)
			if run := m.botRuns[botID]; run != nil && run.Busy {
				restoredAny = true
			}
		}
	}
	if restoredAny {
		m.botStateSeq++
	}
	m.mu.Unlock()
	zzIf(restoredAny, func() { m.syncUnifiedBotActivity(false, "", "", time.Time{}, 0, "") })
}
func senderSupportsPlatform(sender Sender, platform string) bool {
	if sender == nil {
		return false
	}
	if pf, ok := sender.(PlatformFilter); ok {
		return pf.SupportsPlatform(platform)
	}
	if strings.EqualFold(sender.Mode(), "direct") {
		return isApplePlatform(platform)
	}
	return true
}
func (m *Manager) handleProjectDiverged(payload any) {
	var p struct {
		ProjectID     string   `json:"projectId"`
		ProjectName   string   `json:"projectName"`
		Branches      []string `json:"branches"`
		DivergedPeers []string `json:"divergedPeers"`
		Fingerprint   string   `json:"fingerprint"`
	}
	if !decodePayload(payload, &p) {
		return
	}
	projectID := strings.TrimSpace(p.ProjectID)
	if projectID == "" || len(p.Branches) == 0 {
		return
	}
	cleanBranches := make([]string, 0, len(p.Branches))
	for _, b := range p.Branches {
		if trimmed := strings.TrimSpace(b); trimmed != "" {
			cleanBranches = append(cleanBranches, trimmed)
		}
	}
	if len(cleanBranches) == 0 {
		return
	}
	name := compactPreview(cmp.Or(strings.TrimSpace(p.ProjectName), projectID), 48)
	branchesStr := strings.Join(cleanBranches, ", ")
	branchLabel := "Branch: "
	if len(cleanBranches) > 1 {
		branchLabel = "Branches: "
	}
	body := branchLabel + branchesStr
	cleanPeers := make([]string, 0, len(p.DivergedPeers))
	seenPeers := make(map[string]struct{}, len(p.DivergedPeers))
	for _, peer := range p.DivergedPeers {
		if resolved := compactPreview(m.resolveHostLabel(peer), 48); resolved != "" {
			if _, dup := seenPeers[resolved]; dup {
				continue
			}
			seenPeers[resolved] = struct{}{}
			cleanPeers = append(cleanPeers, resolved)
		}
	}
	peersStr := strings.Join(cleanPeers, ", ")
	if len(cleanPeers) > 0 {
		body += " (" + peersStr + ")"
	}
	body = compactPreview(body, 160)

	loc := &PushLoc{
		TitleKey:  LocKeyProjectDivergedTitle,
		TitleArgs: []string{name},
	}
	switch {
	case len(cleanBranches) > 1 && len(cleanPeers) > 0:
		loc.BodyKey = LocKeyProjectDivergedBodyBranchesPeers
		loc.BodyArgs = []string{branchesStr, peersStr}
	case len(cleanBranches) > 1:
		loc.BodyKey = LocKeyProjectDivergedBodyBranches
		loc.BodyArgs = []string{branchesStr}
	case len(cleanPeers) > 0:
		loc.BodyKey = LocKeyProjectDivergedBodyBranchPeers
		loc.BodyArgs = []string{branchesStr, peersStr}
	default:
		loc.BodyKey = LocKeyProjectDivergedBodyBranch
		loc.BodyArgs = []string{branchesStr}
	}

	dedupKey := ""
	if fp := strings.TrimSpace(p.Fingerprint); fp != "" {
		dedupKey = "project_diverged:" + projectID + ":" + fp
	}
	m.pushAlertWithOptionsAndLoc(
		APSAlert{
			Title: "Repo sync diverged: " + name,
			Body:  body,
		},
		loc,
		"active",
		"project-diverged-"+projectID,
		"pebble://settings/projects",
		"",
		"",
		"project_diverged",
		dedupKey,
		projectDivergedDedupWindow,
	)
}

func (m *Manager) handleProjectSyncFailed(payload any) {
	var p struct {
		ProjectID   string `json:"projectId"`
		ProjectName string `json:"projectName"`
		Failures    int    `json:"failures"`
		Error       string `json:"error"`
	}
	if !decodePayload(payload, &p) {
		return
	}
	projectID := strings.TrimSpace(p.ProjectID)
	if projectID == "" {
		return
	}
	name := compactPreview(cmp.Or(strings.TrimSpace(p.ProjectName), projectID), 48)
	rawErr := strings.TrimSpace(p.Error)
	errText := compactPreview(cmp.Or(rawErr, "Upstream sync failed"), 140)
	loc := &PushLoc{
		TitleKey:  LocKeyProjectSyncFailedTitle,
		TitleArgs: []string{name},
	}
	if rawErr == "" {
		loc.BodyKey = LocKeyProjectSyncFailedBodyDefault
	}
	dedupKey := "project_sync_failed:" + projectID + ":" + buildAlertDedupKey("project_sync_failed", projectID, "", "", APSAlert{Body: errText})
	m.pushAlertWithOptionsAndLoc(
		APSAlert{
			Title: "Repo sync failed: " + name,
			Body:  errText,
		},
		loc,
		"active",
		"project-sync-failed-"+projectID,
		"pebble://settings/projects",
		"",
		"",
		"project_sync_failed",
		dedupKey,
		projectDivergedDedupWindow,
	)
}

func (m *Manager) handleTaskPausedQuota(botID string, payload any) {
	var p struct {
		TaskID  string `json:"taskId"`
		BotID   string `json:"botId"`
		Alias   string `json:"alias"`
		Title   string `json:"title"`
		Harness string `json:"harness"`
		Model   string `json:"model"`
		Error   string `json:"error"`
	}
	if !decodePayload(payload, &p) {
		return
	}
	resolvedBotID := cmp.Or(strings.TrimSpace(p.BotID), strings.TrimSpace(botID))
	taskID := strings.TrimSpace(p.TaskID)
	if resolvedBotID == "" && taskID == "" {
		return
	}
	name := m.resolveBotProfile(resolvedBotID, "").Name
	name = cmp.Or(strings.TrimSpace(name), strings.TrimSpace(p.Alias), "Bot")
	taskLabel := cloneDisplayName(&activeCloneInfo{TaskID: taskID, Alias: strings.TrimSpace(p.Alias), Title: strings.TrimSpace(p.Title)})
	if taskLabel == "" && taskID != "" {
		taskLabel = m.resolveTaskLabel(resolvedBotID, taskID)
	}
	detail := strings.TrimSpace(p.Model)
	if h := strings.TrimSpace(p.Harness); h != "" && detail != "" {
		detail = h + "/" + detail
	} else if detail == "" {
		detail = h
	}
	rawErr := strings.TrimSpace(p.Error)
	body, errLocKey := sanitizeUserFacingErrorSummaryWithLoc(cmp.Or(rawErr, "Quota or rate limit reached"))
	if detail != "" {
		body = compactPreview(detail+": "+body, 160)
	}
	loc := &PushLoc{
		TitleKey:  LocKeyTaskPausedQuotaTitle,
		TitleArgs: []string{name},
	}
	if rawErr == "" || errLocKey == LocKeyErrorUsageLimit {
		if detail != "" {
			loc.BodyKey = LocKeyTaskPausedQuotaBodyDetailLimit
			loc.BodyArgs = []string{detail}
		} else {
			loc.BodyKey = LocKeyTaskPausedQuotaBodyLimit
		}
	} else if detail == "" && errLocKey != "" {
		loc.BodyKey = errLocKey
	}
	deepLink := "pebble://settings/quota"
	if resolvedBotID != "" {
		deepLink = "pebble://bot/" + url.PathEscape(resolvedBotID)
	}
	foldKey := "task_paused_quota:" + cmp.Or(resolvedBotID, taskID) + ":" + strings.TrimSpace(p.Harness) + ":" + strings.TrimSpace(p.Model)
	if !m.tryClaimLocalFoldWindow(foldKey, systemAlertDedupWindow) {
		return
	}
	alertTitle := name + " paused (quota limit)"
	alertSubtitle := ""
	if taskLabel != "" {
		alertSubtitle = compactPreview(taskLabel, 64)
	}
	if !m.pushAlertInternalWithLoc(
		APSAlert{
			Title:    alertTitle,
			Subtitle: alertSubtitle,
			Body:     body,
		},
		loc,
		"time-sensitive",
		"task-paused-quota-"+cmp.Or(resolvedBotID, taskID)+"-"+strings.TrimSpace(p.Model),
		deepLink,
		resolvedBotID,
		"",
		"task_paused_quota",
		foldKey,
		systemAlertDedupWindow,
		taskID,
		taskLabel,
	) {
		m.releaseLocalFoldWindow(foldKey)
	}
}

func (m *Manager) handleMeshJoinRequest(payload any) {
	var p struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		PeerID  string `json:"peerId"`
		SASCode string `json:"sasCode"`
		Status  string `json:"status"`
	}
	if !decodePayload(payload, &p) {
		return
	}
	reqID := strings.TrimSpace(p.ID)
	if reqID == "" {
		return
	}
	if st := strings.TrimSpace(p.Status); st != "" && !strings.EqualFold(st, "pending") {
		return
	}
	rawName := cmp.Or(strings.TrimSpace(p.Name), strings.TrimSpace(p.PeerID))
	deviceName := compactPreview(cmp.Or(rawName, "New device"), 48)
	body := deviceName + " requested to join your mesh"
	sas := strings.TrimSpace(p.SASCode)
	if sas != "" {
		body += " (code: " + sas + ")"
	}
	loc := &PushLoc{
		TitleKey: LocKeyMeshJoinRequestTitle,
	}
	switch {
	case rawName != "" && sas != "":
		loc.BodyKey = LocKeyMeshJoinRequestBodyCode
		loc.BodyArgs = []string{deviceName, sas}
	case rawName != "":
		loc.BodyKey = LocKeyMeshJoinRequestBody
		loc.BodyArgs = []string{deviceName}
	case sas != "":
		loc.BodyKey = LocKeyMeshJoinRequestBodyAnonCode
		loc.BodyArgs = []string{sas}
	default:
		loc.BodyKey = LocKeyMeshJoinRequestBodyAnon
	}
	m.pushAlertWithOptionsAndLoc(
		APSAlert{
			Title: "New device join request",
			Body:  compactPreview(body, 160),
		},
		loc,
		"time-sensitive",
		"mesh-join-"+reqID,
		"pebble://settings/remote",
		"",
		"",
		"mesh_join_request",
		"mesh_join_request:"+reqID,
		systemAlertDedupWindow,
	)
}

// QuotaAlertOptions configures a quota alert push with a caller-supplied stable
// dedup key and custom dedup window (bypassing the default 30s body-hash dedup).
type QuotaAlertOptions struct {
	Alert       APSAlert
	Loc         *PushLoc
	Level       string        // "active" or "time-sensitive"
	CollapseID  string        // short stable collapse ID (<= 64 chars)
	DeepLink    string
	Kind        string        // e.g. "quota_warn", "quota_critical", "quota_reset", "quota_reset_soon", "quota_test"
	DedupKey    string        // stable key e.g. "<cycleKey>:<kind>"
	DedupWindow time.Duration // custom dedup window e.g. 7*24*time.Hour
}

// SendQuotaAlert dispatches a quota alert notification honoring a caller-provided
// stable dedupKey and dedupWindow. Returns true if the alert passed guards and was dispatched.
func (m *Manager) SendQuotaAlert(opts QuotaAlertOptions) bool {
	level := strings.TrimSpace(opts.Level)
	if level == "" {
		level = "active"
	}
	kind := strings.TrimSpace(opts.Kind)
	if kind == "" {
		kind = "quota_alert"
	}
	collapseID := strings.TrimSpace(opts.CollapseID)
	if len(collapseID) > 64 {
		sum := sha256.Sum256([]byte(collapseID))
		var hexBuf [16]byte
		hex.Encode(hexBuf[:], sum[:8])
		collapseID = "quota-" + string(hexBuf[:])
	}
	dedupWindow := opts.DedupWindow
	if dedupWindow <= 0 {
		dedupWindow = alertDedupWindow
	}
	return m.pushAlertWithOptionsAndLoc(opts.Alert, opts.Loc, level, collapseID, opts.DeepLink, "", "", kind, strings.TrimSpace(opts.DedupKey), dedupWindow)
}

func (m *Manager) pushAlert(alert APSAlert, level, collapseID, deepLink, botID, target, kind string) {
	m.pushAlertWithOptionsAndLoc(alert, nil, level, collapseID, deepLink, botID, target, kind, "", alertDedupWindow)
}

func (m *Manager) pushAlertWithLoc(alert APSAlert, loc *PushLoc, level, collapseID, deepLink, botID, target, kind string) {
	m.pushAlertWithOptionsAndLoc(alert, loc, level, collapseID, deepLink, botID, target, kind, "", alertDedupWindow)
}

func (m *Manager) effectiveAlertSendTimeout() time.Duration {
	if m != nil && m.alertSendTimeout > 0 {
		return m.alertSendTimeout
	}
	return defaultAlertSendTimeout
}

func (m *Manager) effectiveAlertMaxAttempts() int {
	if m != nil && m.alertMaxAttempts > 0 {
		return m.alertMaxAttempts
	}
	return defaultAlertMaxAttempts
}

func (m *Manager) effectiveAlertRetryBaseDelay() time.Duration {
	if m != nil && m.alertRetryBaseDelay > 0 {
		return m.alertRetryBaseDelay
	}
	return defaultAlertRetryBaseDelay
}

func (m *Manager) clearInvalidToken(deviceID, field, activityKey, expectedToken string) {
	if m == nil || m.store == nil {
		return
	}
	cleared, err := m.store.ClearInvalidPushTokenCAS(deviceID, field, activityKey, expectedToken)
	if err != nil || !cleared {
		return
	}
	m.mu.Lock()
	cb := m.onTokenCleared
	m.mu.Unlock()
	if cb != nil {
		cb(strings.TrimSpace(deviceID), strings.TrimSpace(field), strings.TrimSpace(activityKey), strings.TrimSpace(expectedToken))
	}
}

func (m *Manager) sendAlertToDevice(parentCtx context.Context, d state.PushDevice, collapseID string, payload APNSPayload, kind, botID string) bool {
	maxAttempts := m.effectiveAlertMaxAttempts()
	sendTimeout := m.effectiveAlertSendTimeout()
	baseDelay := m.effectiveAlertRetryBaseDelay()
	start := time.Now()
	var lastErr error
	attempts := 0
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if parentCtx.Err() != nil {
			return false
		}
		attempts = attempt
		sender := m.activeSender()
		if sender == nil {
			return false
		}
		ctx, cancel := context.WithTimeout(parentCtx, sendTimeout)
		err := sender.Send(ctx, SendRequest{
			Platform:   d.Platform,
			Env:        d.Env,
			BundleID:   d.BundleID,
			PushType:   PushTypeAlert,
			Token:      d.PushToken,
			Priority:   10,
			CollapseID: collapseID,
			Payload:    payload,
		})
		cancel()
		if err == nil {
			m.clearLastPushError()
			durMs := time.Since(start).Milliseconds()
			m.emitDiag("info", "push", "push_alert_sent", map[string]string{
				"kind":       kind,
				"botId":      botID,
				"deviceId":   d.DeviceID,
				"platform":   d.Platform,
				"env":        d.Env,
				"attempts":   strconv.Itoa(attempts),
				"durationMs": strconv.FormatInt(durMs, 10),
			})
			if attempts > 1 {
				log.Printf("[push] alert delivered after retry kind=%s bot=%s device=%s platform=%s attempts=%d durationMs=%d", kind, botID, d.DeviceID, d.Platform, attempts, durMs)
			}
			return true
		}
		lastErr = err
		if errors.Is(err, ErrInvalidToken) {
			if parentCtx.Err() == nil {
				m.clearInvalidToken(d.DeviceID, "push", "", d.PushToken)
			}
			log.Printf("[push] alert invalid token cleared kind=%s bot=%s device=%s platform=%s err=%v", kind, botID, d.DeviceID, d.Platform, err)
			m.emitDiag("warn", "push", "push_alert_invalid_token", map[string]string{
				"kind":     kind,
				"botId":    botID,
				"deviceId": d.DeviceID,
				"platform": d.Platform,
				"env":      d.Env,
				"error":    err.Error(),
			})
			return false
		}
		if attempt >= maxAttempts || parentCtx.Err() != nil || !isRetryablePushError(err) {
			break
		}
		backoff := baseDelay << (attempt - 1)
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-parentCtx.Done():
			timer.Stop()
			return false
		}
	}
	if lastErr != nil && parentCtx.Err() == nil {
		m.recordPushError(m.activeSender(), lastErr)
		durMs := time.Since(start).Milliseconds()
		log.Printf("[push] alert delivery failed kind=%s bot=%s device=%s platform=%s env=%s attempts=%d durationMs=%d err=%v", kind, botID, d.DeviceID, d.Platform, d.Env, attempts, durMs, lastErr)
		m.emitDiag("warn", "push", "push_alert_failed", map[string]string{
			"kind":       kind,
			"botId":      botID,
			"deviceId":   d.DeviceID,
			"platform":   d.Platform,
			"env":        d.Env,
			"attempts":   strconv.Itoa(attempts),
			"durationMs": strconv.FormatInt(durMs, 10),
			"error":      lastErr.Error(),
		})
	}
	return false
}

func (m *Manager) pushAlertWithOptions(alert APSAlert, level, collapseID, deepLink, botID, target, kind, explicitDedupKey string, dedupWindow time.Duration) bool {
	return m.pushAlertInternalWithLoc(alert, nil, level, collapseID, deepLink, botID, target, kind, explicitDedupKey, dedupWindow, "", "")
}

func (m *Manager) pushAlertWithOptionsAndLoc(alert APSAlert, loc *PushLoc, level, collapseID, deepLink, botID, target, kind, explicitDedupKey string, dedupWindow time.Duration) bool {
	return m.pushAlertInternalWithLoc(alert, loc, level, collapseID, deepLink, botID, target, kind, explicitDedupKey, dedupWindow, "", "")
}

func (m *Manager) pushAlertInternal(alert APSAlert, level, collapseID, deepLink, botID, target, kind, explicitDedupKey string, dedupWindow time.Duration, taskID, taskLabel string) bool {
	return m.pushAlertInternalWithLoc(alert, nil, level, collapseID, deepLink, botID, target, kind, explicitDedupKey, dedupWindow, taskID, taskLabel)
}

func (m *Manager) pushAlertInternalWithLoc(alert APSAlert, loc *PushLoc, level, collapseID, deepLink, botID, target, kind, explicitDedupKey string, dedupWindow time.Duration, taskID, taskLabel string) bool {
	parentCtx := m.parentContext()
	sender := m.activeSender()
	if parentCtx.Err() != nil || m.store == nil || sender == nil || !m.isKindEnabled(kind) || !m.shouldDispatch(parentCtx) {
		return false
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		log.Printf("[push] list push devices failed kind=%s bot=%s err=%v", kind, botID, err)
		m.emitDiag("warn", "push", "push_devices_list_failed", map[string]string{
			"kind":  kind,
			"botId": botID,
			"error": err.Error(),
		})
		return false
	}
	eligible := make([]state.PushDevice, 0, len(devices))
	for _, d := range devices {
		if !d.Enabled || d.PushToken == "" || !senderSupportsPlatform(sender, d.Platform) {
			continue
		}
		eligible = append(eligible, d)
	}
	if len(eligible) == 0 {
		return false
	}
	cleanBotID := strings.TrimSpace(botID)
	if cleanBotID != "" && kind != "takeover" {
		if anyFocused, focusedDeviceIDs := m.checkActivePresence(cleanBotID); anyFocused {
			switch kind {
			case "bot_message", "task_completed":
				m.emitDiag("info", "push", "push_alert_suppressed_active_presence", map[string]string{
					"kind":  kind,
					"botId": cleanBotID,
					"scope": "all",
				})
				return false
			case "approval", "question", "secret", "card":
				if len(focusedDeviceIDs) > 0 {
					filtered := eligible[:0]
					for _, d := range eligible {
						if _, isFocusedDev := focusedDeviceIDs[strings.TrimSpace(d.DeviceID)]; isFocusedDev {
							continue
						}
						filtered = append(filtered, d)
					}
					eligible = filtered
					if len(eligible) == 0 {
						m.emitDiag("info", "push", "push_alert_suppressed_active_presence", map[string]string{
							"kind":  kind,
							"botId": cleanBotID,
							"scope": "focused_devices",
						})
						return false
					}
				}
			}
		}
	}
	dedupKey := strings.TrimSpace(explicitDedupKey)
	if dedupKey == "" {
		dedupKey = buildAlertDedupKey(kind, collapseID, botID, target, alert)
	}
	if dedupWindow <= 0 {
		dedupWindow = alertDedupWindow
	}
	if !m.claimAlertDedup(parentCtx, dedupKey, dedupWindow) {
		return false
	}
	badgeCount := m.computeAlertBadge()
	payload := APNSPayload{APS: APSBody{Alert: &alert, Badge: &badgeCount, Sound: "default", InterruptionLevel: level, MutableContent: 1}, DeepLink: deepLink, BotID: botID, TaskID: strings.TrimSpace(taskID), TaskLabel: strings.TrimSpace(taskLabel), Target: target, Kind: kind, Loc: loc.Clone()}
	if cleanBotID != "" {
		prof := m.resolveBotProfile(cleanBotID, "")
		payload.APS.ThreadID, payload.BotID, payload.BotName, payload.BotAvatar, payload.BotColor = "bot-"+cleanBotID, cleanBotID, prof.Name, prof.Avatar, prof.Color
	}
	var succeeded atomic.Int32
	sendOne := func(d state.PushDevice) {
		if m.sendAlertToDevice(parentCtx, d, collapseID, payload, kind, botID) {
			succeeded.Add(1)
		}
	}
	if len(eligible) <= 1 {
		for _, d := range eligible {
			sendOne(d)
		}
	} else {
		const maxPushConcurrency = 8
		sem := make(chan struct{}, min(len(eligible), maxPushConcurrency))
		var wg sync.WaitGroup
		for _, d := range eligible {
			if parentCtx.Err() != nil {
				break
			}
			sem <- struct{}{}
			wg.Add(1)
			go func(dev state.PushDevice) {
				defer func() {
					<-sem
					wg.Done()
				}()
				sendOne(dev)
			}(d)
		}
		wg.Wait()
	}
	if succeeded.Load() == 0 {
		if parentCtx.Err() == nil {
			m.releaseAlertDedup(parentCtx, dedupKey)
		}
		return false
	}
	return true
}
func (m *Manager) pushDesktopActivity(activityKey, target, botID, event string, stateVal LiveActivityContentState) {
	m.pushLiveActivity(activityKey, LiveActivityAttributes{Kind: "desktop", BotID: botID, BotName: stateVal.BotName, BotAvatar: stateVal.BotAvatar, BotColor: stateVal.BotColor, Target: target, TargetName: stateVal.TargetName}, event, stateVal)
}

func (m *Manager) pushDesktopTakeoverStart(entry *activeTakeoverEntry, attrs LiveActivityAttributes, stateVal LiveActivityContentState, isRemote bool) {
	parentCtx := m.parentContext()
	sender := m.activeSender()
	if parentCtx.Err() != nil || m.store == nil || sender == nil || entry == nil {
		return
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return
	}
	primaryKey := "desktop:" + entry.Target
	if len(entry.AliasKeys) > 0 {
		primaryKey = entry.AliasKeys[0]
	}
	nowUnix := m.now().Unix()
	apnsTS := m.nextAPNsTimestamp(nowUnix)
	laStartDedupKey := ""
	if entry.ID != "" {
		laStartDedupKey = "la_takeover_start:" + entry.ID
	}
	claimedStart := false
	tryClaimStart := func() bool {
		if laStartDedupKey == "" {
			return true
		}
		if claimedStart {
			return true
		}
		if !m.claimAlertDedup(parentCtx, laStartDedupKey, 2*time.Minute) {
			return false
		}
		claimedStart = true
		return true
	}
	for _, d := range devices {
		if parentCtx.Err() != nil {
			return
		}
		if !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(sender, d.Platform) {
			continue
		}
		var existingKey, existingTok string
		for _, k := range entry.AliasKeys {
			if tok := strings.TrimSpace(d.ActivityTokens[k]); tok != "" {
				existingKey, existingTok = k, tok
				break
			}
		}
		if existingTok != "" {
			if err := m.sendSingleLiveActivity(parentCtx, d, "update", existingTok, "activity", existingKey, attrs, stateVal, apnsTS, 0); errors.Is(err, ErrInvalidToken) && strings.TrimSpace(d.LiveActivityStartToken) != "" && parentCtx.Err() == nil {
				if !isRemote || tryClaimStart() {
					_ = m.sendSingleLiveActivity(parentCtx, d, "start", d.LiveActivityStartToken, "start", primaryKey, attrs, stateVal, apnsTS, 0)
				}
			}
			continue
		}
		if strings.TrimSpace(d.LiveActivityStartToken) == "" {
			continue
		}
		if !tryClaimStart() {
			continue
		}
		_ = m.sendSingleLiveActivity(parentCtx, d, "start", d.LiveActivityStartToken, "start", primaryKey, attrs, stateVal, apnsTS, 0)
	}
}

func (m *Manager) pushDesktopTakeoverEnd(entry *activeTakeoverEntry) {
	parentCtx := m.parentContext()
	sender := m.activeSender()
	if parentCtx.Err() != nil || m.store == nil || sender == nil || entry == nil {
		return
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return
	}
	now := m.now()
	nowUnix := now.Unix()
	apnsTS := m.nextAPNsTimestamp(nowUnix)
	attrs, stateVal := buildTakeoverEndLiveActivityPayload(entry, now)
	for _, d := range devices {
		if parentCtx.Err() != nil {
			return
		}
		if !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(sender, d.Platform) {
			continue
		}
		for _, key := range entry.AliasKeys {
			tok := strings.TrimSpace(d.ActivityTokens[key])
			if tok == "" {
				continue
			}
			if err := m.sendSingleLiveActivity(parentCtx, d, "end", tok, "activity", key, attrs, stateVal, apnsTS, nowUnix); err == nil && parentCtx.Err() == nil {
				m.clearInvalidToken(d.DeviceID, "activity", key, tok)
			}
		}
	}
}

func (m *Manager) endAllLegacyDesktopTokens() {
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
	nowUnix := now.Unix()
	for _, d := range devices {
		if parentCtx.Err() != nil {
			return
		}
		if !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(sender, d.Platform) {
			continue
		}
		for key, rawTok := range d.ActivityTokens {
			if !strings.HasPrefix(key, "desktop:") {
				continue
			}
			tok := strings.TrimSpace(rawTok)
			if tok == "" {
				continue
			}
			target := strings.TrimPrefix(key, "desktop:")
			attrs, stateVal := buildTakeoverEndLiveActivityPayload(&activeTakeoverEntry{Target: target}, now)
			apnsTS := m.nextAPNsTimestamp(nowUnix)
			if err := m.sendSingleLiveActivity(parentCtx, d, "end", tok, "activity", key, attrs, stateVal, apnsTS, nowUnix); err == nil && parentCtx.Err() == nil {
				m.clearInvalidToken(d.DeviceID, "activity", key, tok)
			}
		}
	}
}

func (m *Manager) deliverDesktopTakeoverActivityToDevice(deviceID, activityKey string) {
	parentCtx := m.parentContext()
	sender := m.activeSender()
	if parentCtx.Err() != nil || m.store == nil || sender == nil || strings.TrimSpace(deviceID) == "" || strings.TrimSpace(activityKey) == "" {
		return
	}
	m.mu.Lock()
	entry := m.findActiveTakeoverByKeyLocked(activityKey)
	var cp activeTakeoverEntry
	if entry != nil {
		cp = *entry
		if len(entry.SubBots) > 0 {
			cp.SubBots = append([]LiveActivitySubBotItem(nil), entry.SubBots...)
		}
	}
	m.mu.Unlock()
	if entry == nil {
		return
	}
	d, ok, err := m.store.GetPushDevice(deviceID)
	if err != nil || !ok || !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(sender, d.Platform) {
		return
	}
	tok := strings.TrimSpace(d.ActivityTokens[activityKey])
	if tok == "" {
		return
	}
	attrs, stateVal := buildTakeoverLiveActivityPayload(&cp)
	apnsTS := m.nextAPNsTimestamp(m.now().Unix())
	_ = m.sendSingleLiveActivity(parentCtx, d, "update", tok, "activity", activityKey, attrs, stateVal, apnsTS, 0)
}

func (m *Manager) deliverDesktopTakeoverEndToDevice(deviceID, activityKey, expectedToken string) {
	parentCtx := m.parentContext()
	sender := m.activeSender()
	if parentCtx.Err() != nil || m.store == nil || sender == nil || strings.TrimSpace(deviceID) == "" || strings.TrimSpace(activityKey) == "" {
		return
	}
	m.mu.Lock()
	stillActive := m.findActiveTakeoverByKeyLocked(activityKey) != nil
	m.mu.Unlock()
	if stillActive {
		return
	}
	d, ok, err := m.store.GetPushDevice(deviceID)
	if err != nil || !ok || !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(sender, d.Platform) {
		return
	}
	tok := strings.TrimSpace(d.ActivityTokens[activityKey])
	if tok == "" || (expectedToken != "" && tok != expectedToken) {
		return
	}
	target := strings.TrimPrefix(activityKey, "desktop:")
	now := m.now()
	nowUnix := now.Unix()
	apnsTS := m.nextAPNsTimestamp(nowUnix)
	attrs, stateVal := buildTakeoverEndLiveActivityPayload(&activeTakeoverEntry{Target: target}, now)
	if err := m.sendSingleLiveActivity(parentCtx, d, "end", tok, "activity", activityKey, attrs, stateVal, apnsTS, nowUnix); err == nil && parentCtx.Err() == nil {
		m.clearInvalidToken(d.DeviceID, "activity", activityKey, tok)
	}
}

func (m *Manager) sendSingleLiveActivity(parentCtx context.Context, d state.PushDevice, sendEvent, token, tokenField, activityKey string, attrs LiveActivityAttributes, stateVal LiveActivityContentState, nowUnix, dismissDate int64) error {
	if !m.shouldDispatch(parentCtx) {
		return nil
	}
	sender := m.activeSender()
	if sender == nil {
		return nil
	}
	aps := APSBody{Event: sendEvent, ContentState: &stateVal, Timestamp: nowUnix}
	zzIf(sendEvent == "start", func() { aps.AttributesType, aps.Attributes = "PebbleActivityAttributes", &attrs })
	zzIf(sendEvent == "end" && dismissDate > 0, func() { aps.DismissalDate = dismissDate })
	req := SendRequest{
		Platform: d.Platform,
		Env:      d.Env,
		BundleID: d.BundleID,
		PushType: PushTypeLiveActivity,
		Token:    token,
		Priority: 10,
		Payload: APNSPayload{
			APS:       aps,
			BotID:     attrs.BotID,
			BotName:   attrs.BotName,
			BotAvatar: attrs.BotAvatar,
			BotColor:  attrs.BotColor,
			Target:    attrs.Target,
			Kind:      attrs.Kind,
		},
	}
	maxAttempts := m.effectiveAlertMaxAttempts()
	sendTimeout := m.effectiveAlertSendTimeout()
	baseDelay := m.effectiveAlertRetryBaseDelay()
	var lastErr error
	attempts := 0
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if parentCtx.Err() != nil {
			return parentCtx.Err()
		}
		attempts = attempt
		curSender := m.activeSender()
		if curSender == nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(parentCtx, sendTimeout)
		err := curSender.Send(ctx, req)
		cancel()
		if err == nil {
			m.clearLastPushError()
			if attempts > 1 {
				log.Printf("[push] live activity delivered after retry event=%s activity=%s bot=%s device=%s attempts=%d", sendEvent, activityKey, attrs.BotID, d.DeviceID, attempts)
			}
			return nil
		}
		lastErr = err
		if errors.Is(err, ErrInvalidToken) {
			if parentCtx.Err() == nil {
				m.clearInvalidToken(d.DeviceID, tokenField, activityKey, token)
			}
			break
		}
		if attempt >= maxAttempts || parentCtx.Err() != nil || !isRetryablePushError(err) {
			break
		}
		backoff := baseDelay << (attempt - 1)
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-parentCtx.Done():
			timer.Stop()
			return parentCtx.Err()
		}
	}
	if lastErr != nil && parentCtx.Err() == nil && !errors.Is(lastErr, context.Canceled) {
		m.recordPushError(m.activeSender(), lastErr)
		log.Printf("[push] live activity send failed event=%s activity=%s bot=%s device=%s attempts=%d err=%v", sendEvent, activityKey, attrs.BotID, d.DeviceID, attempts, lastErr)
		m.emitDiag("warn", "push", "push_live_activity_failed", map[string]string{
			"event":       sendEvent,
			"activityKey": activityKey,
			"botId":       attrs.BotID,
			"deviceId":    d.DeviceID,
			"platform":    d.Platform,
			"env":         d.Env,
			"attempts":    strconv.Itoa(attempts),
			"error":       lastErr.Error(),
		})
	}
	return lastErr
}
func (m *Manager) pushLiveActivity(activityKey string, attrs LiveActivityAttributes, event string, stateVal LiveActivityContentState) {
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
	type laJob struct {
		device      state.PushDevice
		sendEvent   string
		token       string
		tokenField  string
		dismissDate int64
	}
	jobs := make([]laJob, 0, len(devices))
	for _, d := range devices {
		if !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(sender, d.Platform) {
			continue
		}
		actToken, sendEvent := strings.TrimSpace(d.ActivityTokens[activityKey]), event
		token, tokenField := actToken, "activity"
		if token != "" {
			zzIf(sendEvent == "start", func() { sendEvent = "update" })
		} else {
			if event != "start" || strings.TrimSpace(d.LiveActivityStartToken) == "" {
				continue
			}
			sendEvent, token, tokenField = "start", d.LiveActivityStartToken, "start"
		}
		dismissDate := int64(0)
		zzIf(sendEvent == "end", func() { dismissDate = nowUnix })
		jobs = append(jobs, laJob{device: d, sendEvent: sendEvent, token: token, tokenField: tokenField, dismissDate: dismissDate})
	}
	runJob := func(j laJob) {
		if parentCtx.Err() != nil {
			return
		}
		err := m.sendSingleLiveActivity(parentCtx, j.device, j.sendEvent, j.token, j.tokenField, activityKey, attrs, stateVal, apnsTS, j.dismissDate)
		if errors.Is(err, ErrInvalidToken) && j.tokenField == "activity" && event == "start" && strings.TrimSpace(j.device.LiveActivityStartToken) != "" && parentCtx.Err() == nil {
			_ = m.sendSingleLiveActivity(parentCtx, j.device, "start", j.device.LiveActivityStartToken, "start", activityKey, attrs, stateVal, apnsTS, 0)
		}
		zzIf(err == nil && j.sendEvent == "end" && j.tokenField == "activity" && parentCtx.Err() == nil, func() { m.clearInvalidToken(j.device.DeviceID, "activity", activityKey, j.token) })
	}
	if len(jobs) <= 1 {
		for _, j := range jobs {
			runJob(j)
		}
		return
	}
	const maxLAConcurrency = 8
	sem := make(chan struct{}, min(len(jobs), maxLAConcurrency))
	var wg sync.WaitGroup
	for _, j := range jobs {
		if parentCtx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(job laJob) {
			defer func() {
				<-sem
				wg.Done()
			}()
			runJob(job)
		}(j)
	}
	wg.Wait()
}
func decodePayload(v, dst any) bool {
	if v == nil {
		return false
	}
	if raw, ok := v.(json.RawMessage); ok {
		return len(raw) > 0 && json.Unmarshal(raw, dst) == nil
	}
	enc, b, err := encodePushJSONPooled(v)
	if err != nil {
		return false
	}
	ok := json.Unmarshal(b, dst) == nil
	releasePushJSONEncoder(enc)
	return ok
}

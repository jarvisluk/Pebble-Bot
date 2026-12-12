package push

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

const (
	toolThrottleInterval = 3 * time.Second
	alertMinRunDuration  = 5 * time.Second
	dismissAfterSeconds  = 300
	eventQueueSize       = 256
)

type botRunState struct {
	BotID      string
	BotName    string
	StartedAt  time.Time
	StepCount  int
	LastTool   string
	LastPushAt time.Time
	MainBusy   bool
	Busy       bool
}

type activeCloneInfo struct {
	TaskID   string
	Alias    string
	Title    string
	LastTool string
}

type Manager struct {
	store  *state.Store
	sender Sender

	mu                 sync.Mutex
	botRuns            map[string]*botRunState
	activeClones       map[string]map[string]*activeCloneInfo
	activeTakeover     map[string]string
	knownQuestions     map[string]bool
	knownApprovals     map[string]bool
	activeApprovalBots map[string]bool
	botNames           map[string]string
	nowFunc            func() time.Time
	eventCh            chan rawEvent
	stopCh             chan struct{}
	stopOnce           sync.Once
	ctx                context.Context
	cancel             context.CancelFunc
	wg                 sync.WaitGroup
}

type rawEvent struct {
	Type    string
	BotID   string
	Payload any
}

func NewManager(cfg *config.HubConfig, store *state.Store) *Manager {
	var sender Sender
	if cfg != nil && cfg.Push.IsEnabled() {
		apnsCfg := cfg.Push.APNs
		if apns, err := NewAPNsSender(APNsSenderOptions{
			KeyPath:       apnsCfg.KeyPath,
			KeyPEM:        apnsCfg.KeyPEM,
			KeyID:         apnsCfg.KeyID,
			TeamID:        apnsCfg.TeamID,
			DefaultBundle: apnsCfg.BundleID,
			DefaultEnv:    apnsCfg.DefaultEnv,
		}); err == nil {
			sender = apns
		} else if !errors.Is(err, ErrNotConfigured) {
			log.Printf("push: apns init error: %v", err)
		} else if relay, err := NewRelaySender(cfg.Push.RelayURL, nil); err == nil {
			sender = relay
		}
	}
	return NewManagerWithSender(store, sender)
}

func NewManagerWithSender(store *state.Store, sender Sender) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		store:              store,
		sender:             sender,
		botRuns:            make(map[string]*botRunState),
		activeClones:       make(map[string]map[string]*activeCloneInfo),
		activeTakeover:     make(map[string]string),
		knownQuestions:     make(map[string]bool),
		knownApprovals:     make(map[string]bool),
		activeApprovalBots: make(map[string]bool),
		botNames:           make(map[string]string),
		eventCh:            make(chan rawEvent, eventQueueSize),
		stopCh:             make(chan struct{}),
		ctx:                ctx,
		cancel:             cancel,
	}
	if sender != nil {
		m.wg.Add(1)
		go m.worker()
	}
	return m
}

func (m *Manager) parentContext() context.Context {
	if m != nil && m.ctx != nil {
		return m.ctx
	}
	return context.Background()
}

func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.stopOnce.Do(func() {
		if m.cancel != nil {
			m.cancel()
		}
		if m.stopCh != nil {
			close(m.stopCh)
		}
	})
	m.wg.Wait()
}

func (m *Manager) Status() Status {
	mode := "disabled"
	configured := false
	if m != nil && m.sender != nil {
		mode = m.sender.Mode()
		configured = true
	}
	count := 0
	if m != nil && m.store != nil {
		if list, err := m.store.ListPushDevices(); err == nil {
			count = len(list)
		}
	}
	return Status{
		Configured:  configured,
		Mode:        mode,
		DeviceCount: count,
	}
}

func (m *Manager) EnqueueEvent(evtType, botID string, payload any) {
	if m == nil || m.sender == nil {
		return
	}
	select {
	case m.eventCh <- rawEvent{Type: evtType, BotID: botID, Payload: payload}:
	default:
	}
}

func (m *Manager) worker() {
	defer m.wg.Done()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.stopCh:
			return
		case evt := <-m.eventCh:
			if m.ctx.Err() != nil {
				return
			}
			m.processEvent(evt)
		}
	}
}

func (m *Manager) now() time.Time {
	if m != nil && m.nowFunc != nil {
		return m.nowFunc()
	}
	return time.Now()
}

func (m *Manager) processEvent(evt rawEvent) {
	switch evt.Type {
	case "bot_status":
		m.handleBotStatus(evt.BotID, evt.Payload)
	case "tool_use":
		m.handleToolUse(evt.BotID, evt.Payload)
	case "task_created", "task_updated", "task_completed":
		m.handleTaskLifecycle(evt.Type, evt.BotID, evt.Payload)
	case "task_tool_use":
		m.handleTaskToolUse(evt.BotID, evt.Payload)
	case "message":
		m.handleMessage(evt.BotID, evt.Payload)
	case "takeover":
		m.handleTakeover(evt.Payload)
	case "questions":
		m.handleQuestions(evt.Payload)
	case "approvals":
		m.handleApprovals(evt.Payload)
	case "routine_run":
		m.handleRoutineRun(evt.BotID, evt.Payload)
	}
}

func isActiveCloneStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case state.TaskStatusQueued,
		state.TaskStatusRunning,
		state.TaskStatusWaitingApproval,
		state.TaskStatusWaitingQuestion,
		state.TaskStatusWaitingTakeover:
		return true
	default:
		return false
	}
}

func cloneDisplayName(info *activeCloneInfo) string {
	if info == nil {
		return ""
	}
	if alias := strings.TrimPrefix(strings.TrimSpace(info.Alias), "@"); alias != "" {
		return "@" + compactPreview(alias, 24)
	}
	if title := compactPreview(info.Title, 32); title != "" {
		return title
	}
	return ""
}

func formatActiveClonesStatus(clones map[string]*activeCloneInfo, activeTaskID, latestTool string) string {
	n := len(clones)
	if n <= 0 {
		return "Running"
	}
	if latestTool != "" {
		label := cloneDisplayName(clones[activeTaskID])
		if n == 1 {
			if label != "" {
				return compactPreview(fmt.Sprintf("%s: Running %s", label, latestTool), 64)
			}
			return compactPreview(fmt.Sprintf("Running %s", latestTool), 64)
		}
		if label != "" {
			return compactPreview(fmt.Sprintf("%d sub-bots · %s: %s", n, label, latestTool), 64)
		}
		return compactPreview(fmt.Sprintf("%d sub-bots · Running %s", n, latestTool), 64)
	}
	if n == 1 {
		var only *activeCloneInfo
		for _, info := range clones {
			only = info
			break
		}
		if only != nil && only.LastTool != "" {
			return formatActiveClonesStatus(clones, only.TaskID, only.LastTool)
		}
		if label := cloneDisplayName(only); label != "" {
			return compactPreview(fmt.Sprintf("1 sub-bot working (%s)", label), 64)
		}
		return "1 sub-bot working"
	}
	return fmt.Sprintf("%d sub-bots working", n)
}

func (m *Manager) handleBotStatus(botID string, payload any) {
	var st struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Status  string `json:"status"`
		Busy    bool   `json:"busy"`
		IsBusy  bool   `json:"isBusy"`
		Running bool   `json:"running"`
	}
	if !decodePayload(payload, &st) {
		return
	}
	if botID == "" {
		botID = st.ID
	}
	if botID == "" {
		return
	}
	name := strings.TrimSpace(st.Name)
	if name == "" {
		name = botID
	}
	busy := st.Busy || st.IsBusy || st.Running || strings.EqualFold(st.Status, "busy") || strings.EqualFold(st.Status, "running")

	now := m.now()
	m.mu.Lock()
	m.botNames[botID] = name
	run, exists := m.botRuns[botID]
	if busy {
		if !exists || !run.Busy {
			run = &botRunState{
				BotID:      botID,
				BotName:    name,
				StartedAt:  now,
				StepCount:  0,
				LastPushAt: now,
				MainBusy:   true,
				Busy:       true,
			}
			m.botRuns[botID] = run
			m.mu.Unlock()
			m.pushBotActivity("bot:"+botID, botID, name, "start", LiveActivityContentState{
				Phase:      "running",
				StatusText: "Thinking…",
				StepCount:  0,
				StartedAt:  float64(now.UnixMilli()) / 1000.0,
			}, "")
			return
		}
		wasMainBusy := run.MainBusy
		run.BotName = name
		run.MainBusy = true
		if !wasMainBusy && !m.activeApprovalBots[botID] {
			run.LastPushAt = now
			startedAt := run.StartedAt
			steps := run.StepCount
			m.mu.Unlock()
			m.pushBotActivity("bot:"+botID, botID, name, "update", LiveActivityContentState{
				Phase:      "running",
				StatusText: "Thinking…",
				StepCount:  steps,
				StartedAt:  float64(startedAt.UnixMilli()) / 1000.0,
			}, "")
			return
		}
		m.mu.Unlock()
		return
	}

	if exists && run.Busy {
		wasMainBusy := run.MainBusy
		run.BotName = name
		run.MainBusy = false
		clones := m.activeClones[botID]
		if len(clones) > 0 {
			if wasMainBusy && !m.activeApprovalBots[botID] {
				statusText := formatActiveClonesStatus(clones, "", "")
				run.LastPushAt = now
				startedAt := run.StartedAt
				steps := run.StepCount
				m.mu.Unlock()
				m.pushBotActivity("bot:"+botID, botID, name, "update", LiveActivityContentState{
					Phase:      "running",
					StatusText: statusText,
					StepCount:  steps,
					StartedAt:  float64(startedAt.UnixMilli()) / 1000.0,
				}, "")
				return
			}
			m.mu.Unlock()
			return
		}
		run.Busy = false
		startedAt := run.StartedAt
		steps := run.StepCount
		m.mu.Unlock()
		m.pushBotActivity("bot:"+botID, botID, name, "end", LiveActivityContentState{
			Phase:      "completed",
			StatusText: "Completed",
			StepCount:  steps,
			StartedAt:  float64(startedAt.UnixMilli()) / 1000.0,
			Summary:    "Task completed",
		}, "")
		return
	}
	m.mu.Unlock()
}

func (m *Manager) handleTaskLifecycle(evtType, botID string, payload any) {
	var t struct {
		ID     string `json:"id"`
		TaskID string `json:"taskId"`
		BotID  string `json:"botId"`
		Status string `json:"status"`
		Alias  string `json:"alias"`
		Title  string `json:"title"`
	}
	if !decodePayload(payload, &t) {
		return
	}
	taskID := strings.TrimSpace(t.ID)
	if taskID == "" {
		taskID = strings.TrimSpace(t.TaskID)
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		botID = strings.TrimSpace(t.BotID)
	}
	if botID == "" || taskID == "" {
		return
	}

	active := false
	if evtType != "task_completed" {
		status := strings.ToLower(strings.TrimSpace(t.Status))
		if status == "" && evtType == "task_created" {
			status = state.TaskStatusQueued
		}
		active = isActiveCloneStatus(status)
	}

	now := m.now()
	m.mu.Lock()
	if m.activeClones == nil {
		m.activeClones = make(map[string]map[string]*activeCloneInfo)
	}
	name := m.botNames[botID]
	if name == "" {
		name = botID
	}

	clones := m.activeClones[botID]
	prevCount := len(clones)

	if active {
		if clones == nil {
			clones = make(map[string]*activeCloneInfo)
			m.activeClones[botID] = clones
		}
		info, ok := clones[taskID]
		if !ok {
			info = &activeCloneInfo{TaskID: taskID}
			clones[taskID] = info
		}
		if alias := strings.TrimSpace(t.Alias); alias != "" {
			info.Alias = alias
		}
		if title := strings.TrimSpace(t.Title); title != "" {
			info.Title = title
		}
		newCount := len(clones)

		run, exists := m.botRuns[botID]
		if !exists || !run.Busy {
			statusText := formatActiveClonesStatus(clones, "", "")
			run = &botRunState{
				BotID:      botID,
				BotName:    name,
				StartedAt:  now,
				StepCount:  0,
				LastPushAt: now,
				MainBusy:   false,
				Busy:       true,
			}
			m.botRuns[botID] = run
			m.mu.Unlock()
			m.pushBotActivity("bot:"+botID, botID, name, "start", LiveActivityContentState{
				Phase:      "running",
				StatusText: statusText,
				StepCount:  0,
				StartedAt:  float64(now.UnixMilli()) / 1000.0,
			}, "")
			return
		}
		if !run.MainBusy && newCount != prevCount && !m.activeApprovalBots[botID] {
			statusText := formatActiveClonesStatus(clones, "", "")
			run.LastPushAt = now
			startedAt := run.StartedAt
			steps := run.StepCount
			m.mu.Unlock()
			m.pushBotActivity("bot:"+botID, botID, name, "update", LiveActivityContentState{
				Phase:      "running",
				StatusText: statusText,
				StepCount:  steps,
				StartedAt:  float64(startedAt.UnixMilli()) / 1000.0,
			}, "")
			return
		}
		m.mu.Unlock()
		return
	}

	if clones == nil {
		m.mu.Unlock()
		return
	}
	if _, existed := clones[taskID]; !existed {
		m.mu.Unlock()
		return
	}
	delete(clones, taskID)
	remaining := len(clones)
	if remaining == 0 {
		delete(m.activeClones, botID)
	}

	run, exists := m.botRuns[botID]
	if !exists || !run.Busy || run.MainBusy {
		m.mu.Unlock()
		return
	}
	if remaining == 0 {
		run.Busy = false
		startedAt := run.StartedAt
		steps := run.StepCount
		m.mu.Unlock()
		m.pushBotActivity("bot:"+botID, botID, name, "end", LiveActivityContentState{
			Phase:      "completed",
			StatusText: "Completed",
			StepCount:  steps,
			StartedAt:  float64(startedAt.UnixMilli()) / 1000.0,
			Summary:    "Task completed",
		}, "")
		return
	}
	if !m.activeApprovalBots[botID] {
		statusText := formatActiveClonesStatus(clones, "", "")
		run.LastPushAt = now
		startedAt := run.StartedAt
		steps := run.StepCount
		m.mu.Unlock()
		m.pushBotActivity("bot:"+botID, botID, name, "update", LiveActivityContentState{
			Phase:      "running",
			StatusText: statusText,
			StepCount:  steps,
			StartedAt:  float64(startedAt.UnixMilli()) / 1000.0,
		}, "")
		return
	}
	m.mu.Unlock()
}

func (m *Manager) handleTaskToolUse(botID string, payload any) {
	var p struct {
		BotID     string `json:"botId"`
		TaskID    string `json:"taskId"`
		Tool      string `json:"tool"`
		Alias     string `json:"alias"`
		TaskAlias string `json:"taskAlias"`
		Title     string `json:"title"`
	}
	if !decodePayload(payload, &p) {
		return
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		botID = strings.TrimSpace(p.BotID)
	}
	taskID := strings.TrimSpace(p.TaskID)
	toolName := compactPreview(p.Tool, 64)
	if botID == "" || toolName == "" {
		return
	}
	now := m.now()

	m.mu.Lock()
	clones := m.activeClones[botID]
	if len(clones) == 0 {
		m.mu.Unlock()
		return
	}
	if taskID != "" {
		info, ok := clones[taskID]
		if !ok {
			m.mu.Unlock()
			return
		}
		info.LastTool = toolName
		if info.Alias == "" {
			if alias := strings.TrimSpace(p.Alias); alias != "" {
				info.Alias = alias
			} else if alias := strings.TrimSpace(p.TaskAlias); alias != "" {
				info.Alias = alias
			}
		}
		if info.Title == "" && strings.TrimSpace(p.Title) != "" {
			info.Title = strings.TrimSpace(p.Title)
		}
	}
	name := m.botNames[botID]
	if name == "" {
		name = botID
	}
	run, exists := m.botRuns[botID]
	if !exists || !run.Busy {
		run = &botRunState{
			BotID:     botID,
			BotName:   name,
			StartedAt: now,
			MainBusy:  false,
			Busy:      true,
		}
		m.botRuns[botID] = run
	}
	run.StepCount++
	run.LastTool = toolName
	if run.MainBusy || m.activeApprovalBots[botID] {
		m.mu.Unlock()
		return
	}
	if now.Sub(run.LastPushAt) < toolThrottleInterval {
		m.mu.Unlock()
		return
	}
	run.LastPushAt = now
	startedAt := run.StartedAt
	steps := run.StepCount
	statusText := formatActiveClonesStatus(clones, taskID, toolName)
	m.mu.Unlock()

	m.pushBotActivity("bot:"+botID, botID, name, "update", LiveActivityContentState{
		Phase:      "running",
		StatusText: statusText,
		StepCount:  steps,
		StartedAt:  float64(startedAt.UnixMilli()) / 1000.0,
	}, "")
}

func (m *Manager) handleToolUse(botID string, payload any) {
	var p struct {
		BotID string `json:"botId"`
		Tool  string `json:"tool"`
	}
	if !decodePayload(payload, &p) {
		return
	}
	if botID == "" {
		botID = p.BotID
	}
	if botID == "" {
		return
	}
	toolName := compactPreview(p.Tool, 64)
	if toolName == "" {
		return
	}
	now := m.now()

	m.mu.Lock()
	name := m.botNames[botID]
	if name == "" {
		name = botID
	}
	run, exists := m.botRuns[botID]
	if !exists || !run.Busy {
		run = &botRunState{
			BotID:     botID,
			BotName:   name,
			StartedAt: now,
			MainBusy:  true,
			Busy:      true,
		}
		m.botRuns[botID] = run
	} else {
		run.MainBusy = true
	}
	run.StepCount++
	run.LastTool = toolName
	if now.Sub(run.LastPushAt) < toolThrottleInterval {
		m.mu.Unlock()
		return
	}
	run.LastPushAt = now
	startedAt := run.StartedAt
	steps := run.StepCount
	m.mu.Unlock()

	m.pushBotActivity("bot:"+botID, botID, name, "update", LiveActivityContentState{
		Phase:      "running",
		StatusText: fmt.Sprintf("Running %s", toolName),
		StepCount:  steps,
		StartedAt:  float64(startedAt.UnixMilli()) / 1000.0,
	}, "")
}

func (m *Manager) handleMessage(botID string, payload any) {
	var msg struct {
		BotID string `json:"botId"`
		Role  string `json:"role"`
		From  string `json:"from"`
		Text  string `json:"text"`
	}
	if !decodePayload(payload, &msg) {
		return
	}
	if botID == "" {
		botID = msg.BotID
	}
	if botID == "" || (!strings.EqualFold(msg.Role, "assistant") && !strings.EqualFold(msg.Role, "agent_reply")) {
		return
	}

	now := m.now()
	m.mu.Lock()
	name := m.botNames[botID]
	if name == "" {
		name = botID
	}
	run := m.botRuns[botID]
	var dur time.Duration
	if run != nil {
		dur = now.Sub(run.StartedAt)
	}
	m.mu.Unlock()

	from := strings.ToLower(strings.TrimSpace(msg.From))
	isAutomatedReceipt := strings.HasPrefix(from, "routine:") ||
		strings.HasPrefix(from, "task:") ||
		strings.HasPrefix(from, "schedule") ||
		strings.HasPrefix(from, "webhook")
	if dur < alertMinRunDuration && !isAutomatedReceipt {
		return
	}
	preview := compactPreview(msg.Text, 120)
	if preview == "" {
		preview = "New reply"
	}
	m.pushAlert(APSAlert{
		Title: name,
		Body:  preview,
	}, "active", "bot-"+botID, "pebble://bot/"+botID, botID, "", "bot_message")
}

func (m *Manager) handleRoutineRun(botID string, payload any) {
	var run struct {
		BotID       string `json:"botId"`
		RoutineID   string `json:"routineId"`
		RoutineName string `json:"routineName"`
		Status      string `json:"status"`
		Error       string `json:"error"`
	}
	if !decodePayload(payload, &run) {
		return
	}
	if botID == "" {
		botID = run.BotID
	}
	if botID == "" || !strings.EqualFold(strings.TrimSpace(run.Status), "error") {
		return
	}
	m.mu.Lock()
	name := m.botNames[botID]
	if name == "" {
		name = botID
	}
	m.mu.Unlock()

	rtName := strings.TrimSpace(run.RoutineName)
	if rtName == "" {
		rtName = strings.TrimSpace(run.RoutineID)
	}
	errText := compactPreview(run.Error, 120)
	title := name
	if rtName != "" {
		title = fmt.Sprintf("%s · %s", name, rtName)
	}
	body := errText
	if body == "" {
		body = "Routine failed"
	}
	collapse := "routine-" + botID
	if run.RoutineID != "" {
		collapse += "-" + run.RoutineID
	}
	m.pushAlert(APSAlert{
		Title: title,
		Body:  body,
	}, "active", collapse, "pebble://bot/"+botID, botID, "", "routine_error")
}

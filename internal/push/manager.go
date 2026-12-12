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
	BotID       string
	BotName     string
	StartedAt   time.Time
	StepCount   int
	LastTool    string
	RecentTools []string
	LastPushAt  time.Time
	Queued      int
	Busy        bool
}

const maxRecentTools = 5

func appendRecentTool(list []string, tool string) []string {
	t := compactPreview(tool, 32)
	if t == "" {
		return list
	}
	if len(list) > 0 && list[len(list)-1] == t {
		return list
	}
	list = append(list, t)
	if len(list) > maxRecentTools {
		list = append([]string(nil), list[len(list)-maxRecentTools:]...)
	}
	return list
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

type botIdentity struct {
	Name   string
	Avatar string
	Color  string
}

type Manager struct {
	store  *state.Store
	sender Sender

	mu                 sync.Mutex
	botRuns            map[string]*botRunState
	activeTakeover     map[string]string
	knownQuestions     map[string]bool
	knownApprovals     map[string]bool
	activeApprovalBots map[string]bool
	botNames           map[string]string
	botIdentities      map[string]botIdentity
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
		activeTakeover:     make(map[string]string),
		knownQuestions:     make(map[string]bool),
		knownApprovals:     make(map[string]bool),
		activeApprovalBots: make(map[string]bool),
		botNames:           make(map[string]string),
		botIdentities:      make(map[string]botIdentity),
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

func (m *Manager) processEvent(evt rawEvent) {
	switch evt.Type {
	case "bot_status":
		m.handleBotStatus(evt.BotID, evt.Payload)
	case "tool_use":
		m.handleToolUse(evt.BotID, evt.Payload)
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

func (m *Manager) handleBotStatus(botID string, payload any) {
	var st struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Avatar  string `json:"avatar"`
		Color   string `json:"color"`
		Status  string `json:"status"`
		Busy    bool   `json:"busy"`
		IsBusy  bool   `json:"isBusy"`
		Running bool   `json:"running"`
		Queued  int    `json:"queued"`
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
	avatar := strings.TrimSpace(st.Avatar)
	color := strings.TrimSpace(st.Color)
	queued := st.Queued
	if queued < 0 {
		queued = 0
	}
	busy := st.Busy || st.IsBusy || st.Running || strings.EqualFold(st.Status, "busy") || strings.EqualFold(st.Status, "running")

	now := time.Now()
	m.mu.Lock()
	m.botNames[botID] = name
	if m.botIdentities == nil {
		m.botIdentities = make(map[string]botIdentity)
	}
	m.botIdentities[botID] = botIdentity{
		Name:   name,
		Avatar: avatar,
		Color:  color,
	}
	run, exists := m.botRuns[botID]
	if busy {
		if !exists || !run.Busy {
			run = &botRunState{
				BotID:      botID,
				BotName:    name,
				StartedAt:  now,
				StepCount:  0,
				LastPushAt: now,
				Queued:     queued,
				Busy:       true,
			}
			m.botRuns[botID] = run
			m.mu.Unlock()
			m.pushBotActivity("bot:"+botID, botID, name, "start", LiveActivityContentState{
				Phase:       "running",
				StatusText:  "Thinking…",
				StepCount:   0,
				StartedAt:   float64(now.UnixMilli()) / 1000.0,
				QueuedCount: queued,
			}, "")
			return
		}
		run.BotName = name
		queuedChanged := run.Queued != queued
		run.Queued = queued
		inApproval := m.activeApprovalBots[botID]
		startedAt := run.StartedAt
		steps := run.StepCount
		lastTool := run.LastTool
		recentTools := cloneStrings(run.RecentTools)
		m.mu.Unlock()
		if queuedChanged && !inApproval {
			statusText := "Thinking…"
			if lastTool != "" {
				statusText = fmt.Sprintf("Running %s", lastTool)
			}
			m.pushBotActivity("bot:"+botID, botID, name, "update", LiveActivityContentState{
				Phase:       "running",
				StatusText:  statusText,
				StepCount:   steps,
				StartedAt:   float64(startedAt.UnixMilli()) / 1000.0,
				QueuedCount: queued,
				RecentTools: recentTools,
			}, "")
		}
		return
	}

	if exists && run.Busy {
		run.Busy = false
		run.Queued = 0
		run.RecentTools = nil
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
	now := time.Now()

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
			Busy:      true,
		}
		m.botRuns[botID] = run
	}
	run.StepCount++
	run.LastTool = toolName
	run.RecentTools = appendRecentTool(run.RecentTools, toolName)
	if now.Sub(run.LastPushAt) < toolThrottleInterval {
		m.mu.Unlock()
		return
	}
	run.LastPushAt = now
	startedAt := run.StartedAt
	steps := run.StepCount
	queued := run.Queued
	recentTools := cloneStrings(run.RecentTools)
	m.mu.Unlock()

	m.pushBotActivity("bot:"+botID, botID, name, "update", LiveActivityContentState{
		Phase:       "running",
		StatusText:  fmt.Sprintf("Running %s", toolName),
		StepCount:   steps,
		StartedAt:   float64(startedAt.UnixMilli()) / 1000.0,
		QueuedCount: queued,
		RecentTools: recentTools,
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

	m.mu.Lock()
	name := m.botNames[botID]
	if name == "" {
		name = botID
	}
	run := m.botRuns[botID]
	var dur time.Duration
	if run != nil {
		dur = time.Since(run.StartedAt)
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

package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	BotLoadStateIdle      = "idle"
	BotLoadStateBusy      = "busy"
	BotLoadStateCongested = "congested"
)

type BotLoadHealth struct {
	State                   string `json:"state"`
	QueuedCount             int    `json:"queuedCount"`
	MaxQueueWaitSec         int64  `json:"maxQueueWaitSec"`
	RecentConsecutiveErrors int    `json:"recentConsecutiveErrors"`
}

type BotStatus struct {
	ID                    string                       `json:"id"`
	Name                  string                       `json:"name"`
	Tag                   string                       `json:"tag,omitempty"`
	Description           string                       `json:"description,omitempty"`
	Avatar                string                       `json:"avatar,omitempty"`
	Color                 string                       `json:"color,omitempty"`
	Workspace             string                       `json:"workspace"`
	Harness               string                       `json:"harness"`
	Model                 string                       `json:"model,omitempty"`
	ModelOptions          map[string]string            `json:"modelOptions,omitempty"`
	SubagentHarness       string                       `json:"subagentHarness,omitempty"`
	SubagentModel         string                       `json:"subagentModel,omitempty"`
	IsPrimary                      bool                         `json:"isPrimary,omitempty"`
	LiveTurn                       *LiveTurnStatus              `json:"liveTurn,omitempty"`
	HarnessInherited               bool                         `json:"harnessInherited"`
	ModelInherited                 bool                         `json:"modelInherited"`
	PrivateSessions                bool                         `json:"privateSessions,omitempty"`
	DesktopTarget                  string                       `json:"desktopTarget,omitempty"`
	ProjectTarget                  string                       `json:"projectTarget,omitempty"`
	BrowserMode                    string                       `json:"browserMode,omitempty"`
	PermissionMode                 string                       `json:"permissionMode,omitempty"`
	PermissionModeInherited        bool                         `json:"permissionModeInherited"`
	WorkspaceSandbox               bool                         `json:"workspaceSandbox,omitempty"`
	CoordinatorCanApprove          *bool                        `json:"coordinatorCanApprove,omitempty"`
	EffectiveCoordinatorCanApprove bool                         `json:"effectiveCoordinatorCanApprove"`
	AllowedProjects       []string                     `json:"allowedProjects,omitempty"`
	EnvRefs               []string                     `json:"envRefs,omitempty"`
	RequiresBins          []string                     `json:"requiresBins,omitempty"`
	SetupCommand          string                       `json:"setupCommand,omitempty"`
	SessionContext        *config.SessionContextConfig `json:"sessionContext,omitempty"`
	ArchivedSessions      int                          `json:"archivedSessions,omitempty"`
	Busy                    bool                         `json:"busy"`
	LoadState               string                       `json:"loadState,omitempty"`
	ActiveTaskCount         int                          `json:"activeTaskCount,omitempty"`
	Compacting              bool                         `json:"compacting,omitempty"`
	SupportsSteer           bool                         `json:"supportsSteer,omitempty"`
	Queued                  int64                        `json:"queued"`
	MaxQueueWaitSec         int64                        `json:"maxQueueWaitSec,omitempty"`
	RecentConsecutiveErrors int                          `json:"recentConsecutiveErrors,omitempty"`
	QueueHeld               bool                         `json:"queueHeld,omitempty"`
	QueuedItems           []state.QueuedItem           `json:"queuedItems,omitempty"`
	PendingWakeups        []state.DeferredWakeup       `json:"pendingWakeups,omitempty"`
	Session               *state.SessionRecord         `json:"session,omitempty"`
	LatestStage           *state.StageRef              `json:"latestStage,omitempty"`
	LastMessage           *state.ChatMessage           `json:"lastMessage,omitempty"`
	ComposerPrediction    *ComposerPrediction          `json:"composerPrediction,omitempty"`
	RoutineErrorCount     int                          `json:"routineErrorCount,omitempty"`
	UnreadCount           int                          `json:"unreadCount"`
	LastReadAt            string                       `json:"lastReadAt,omitempty"`
	LastReadMsgID         string                       `json:"lastReadMsgId,omitempty"`
	FirstUnreadMsgID      string                       `json:"firstUnreadMsgId,omitempty"`
	ManualUnread          bool                         `json:"manualUnread,omitempty"`
}
type BotDetail struct {
	BotStatus
	Instructions string `json:"instructions"`
}
type BotRosterEntry struct {
	ID                      string `json:"id"`
	Name                    string `json:"name"`
	Tag                     string `json:"tag,omitempty"`
	Description             string `json:"description,omitempty"`
	IsPrimary               bool   `json:"isPrimary,omitempty"`
	PrivateSessions         bool   `json:"privateSessions,omitempty"`
	LoadState               string `json:"loadState,omitempty"`
	QueuedCount             int    `json:"queuedCount"`
	MaxQueueWaitSec         int64  `json:"maxQueueWaitSec"`
	RecentConsecutiveErrors int    `json:"recentConsecutiveErrors"`
}
type CreateBotRequest struct {
	ID                    string            `json:"id"`
	Name                  string            `json:"name"`
	Tag                   string            `json:"tag,omitempty"`
	Description           string            `json:"description,omitempty"`
	Avatar                string            `json:"avatar,omitempty"`
	Color                 string            `json:"color,omitempty"`
	Harness               string            `json:"harness,omitempty"`
	Model                 string            `json:"model,omitempty"`
	ModelOptions          map[string]string `json:"modelOptions,omitempty"`
	SubagentHarness       string            `json:"subagentHarness,omitempty"`
	SubagentModel         string            `json:"subagentModel,omitempty"`
	Instructions          string            `json:"instructions,omitempty"`
	PrivateSessions       bool              `json:"privateSessions,omitempty"`
	DesktopTarget         string            `json:"desktopTarget,omitempty"`
	ProjectTarget         string            `json:"projectTarget,omitempty"`
	BrowserMode           string            `json:"browserMode,omitempty"`
	PermissionMode        string            `json:"permissionMode,omitempty"`
	WorkspaceSandbox      bool              `json:"workspaceSandbox,omitempty"`
	CoordinatorCanApprove *bool             `json:"coordinatorCanApprove,omitempty"`
	AllowedProjects       []string          `json:"allowedProjects,omitempty"`
	EnvRefs               []string          `json:"envRefs,omitempty"`
	RequiresBins          []string          `json:"requiresBins,omitempty"`
	SetupCommand          string            `json:"setupCommand,omitempty"`
}
type BotUpdate struct {
	Name                  *string                      `json:"name,omitempty"`
	Tag                   *string                      `json:"tag,omitempty"`
	Description           *string                      `json:"description,omitempty"`
	Avatar                *string                      `json:"avatar,omitempty"`
	Color                 *string                      `json:"color,omitempty"`
	Harness               *string                      `json:"harness,omitempty"`
	Model                 *string                      `json:"model,omitempty"`
	ModelOptions          map[string]string            `json:"modelOptions,omitzero"`
	SubagentHarness       *string                      `json:"subagentHarness,omitempty"`
	SubagentModel         *string                      `json:"subagentModel,omitempty"`
	Instructions          *string                      `json:"instructions,omitempty"`
	PrivateSessions       *bool                        `json:"privateSessions,omitempty"`
	DesktopTarget         *string                      `json:"desktopTarget,omitempty"`
	ProjectTarget         *string                      `json:"projectTarget,omitempty"`
	BrowserMode           *string                      `json:"browserMode,omitempty"`
	PermissionMode        *string                      `json:"permissionMode,omitempty"`
	WorkspaceSandbox      *bool                        `json:"workspaceSandbox,omitempty"`
	CoordinatorCanApprove      *bool                        `json:"coordinatorCanApprove,omitempty"`
	ClearCoordinatorCanApprove bool                         `json:"clearCoordinatorCanApprove,omitempty"`
	AllowedProjects            []string                     `json:"allowedProjects,omitzero"`
	EnvRefs                    []string                     `json:"envRefs,omitzero"`
	RequiresBins               []string                     `json:"requiresBins,omitzero"`
	SetupCommand               *string                      `json:"setupCommand,omitempty"`
	SessionContext             *config.SessionContextConfig `json:"sessionContext,omitempty"`
	ClearSessionContext        bool                         `json:"clearSessionContext,omitempty"`
}

func (u *BotUpdate) UnmarshalJSON(data []byte) error {
	type alias BotUpdate
	var aux alias
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*u = BotUpdate(aux)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err == nil {
		if v, exists := raw["coordinatorCanApprove"]; exists && strings.TrimSpace(string(v)) == "null" {
			u.CoordinatorCanApprove = nil
			u.ClearCoordinatorCanApprove = true
		}
	}
	return nil
}

func (h *Hub) BotName(botID string) string {
	if b, ok := h.GetBot(botID); ok {
		return b.Name
	}
	return botID
}
func (h *Hub) BotWorkspace(botID string) string {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if lane := h.lanes[botID]; lane != nil {
		return lane.bot.Workspace
	}
	return ""
}
func (h *Hub) activeTaskCountForBot(botID string) int {
	if h == nil || botID == "" {
		return 0
	}
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	count := 0
	for _, st := range h.tasks {
		if st != nil && st.run != nil && !st.run.isQueued() && st.run.botID == botID && strings.TrimSpace(st.run.replyToBotID) == "" {
			count++
		}
	}
	return count
}

var activeTaskCountsPool = sync.Pool{
	New: func() any { return make(map[string]int, 16) },
}

func (h *Hub) borrowActiveTaskCountsByBot() map[string]int {
	if h == nil {
		return nil
	}
	h.tasksMu.Lock()
	if len(h.tasks) == 0 {
		h.tasksMu.Unlock()
		return nil
	}
	var counts map[string]int
	for _, st := range h.tasks {
		if st != nil && st.run != nil && !st.run.isQueued() && st.run.botID != "" && strings.TrimSpace(st.run.replyToBotID) == "" {
			if counts == nil {
				counts = activeTaskCountsPool.Get().(map[string]int)
			}
			counts[st.run.botID]++
		}
	}
	h.tasksMu.Unlock()
	return counts
}

func releaseActiveTaskCountsByBot(counts map[string]int) {
	if counts == nil || len(counts) > 256 {
		return
	}
	clear(counts)
	activeTaskCountsPool.Put(counts)
}

func (h *Hub) activeTaskCountsByBot() map[string]int {
	if h == nil {
		return nil
	}
	h.tasksMu.Lock()
	if len(h.tasks) == 0 {
		h.tasksMu.Unlock()
		return nil
	}
	var counts map[string]int
	for _, st := range h.tasks {
		if st != nil && st.run != nil && !st.run.isQueued() && st.run.botID != "" && strings.TrimSpace(st.run.replyToBotID) == "" {
			if counts == nil {
				counts = make(map[string]int, len(h.tasks))
			}
			counts[st.run.botID]++
		}
	}
	h.tasksMu.Unlock()
	return counts
}
func (h *Hub) Bots() []config.BotConfig {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	out := make([]config.BotConfig, 0, len(h.order))
	for _, id := range h.order {
		cp := h.lanes[id].bot
		cp.AllowedProjects = config.CloneAllowedProjects(cp.AllowedProjects)
		cp.EnvRefs = config.CloneEnvRefs(cp.EnvRefs)
		cp.RequiresBins = config.CloneStringSlice(cp.RequiresBins)
		out = append(out, cp)
	}
	return out
}
func (h *Hub) recordBotConsecutiveError(botID string) int {
	if h == nil || strings.TrimSpace(botID) == "" {
		return 0
	}
	h.lanesMu.RLock()
	lane := h.lanes[strings.TrimSpace(botID)]
	h.lanesMu.RUnlock()
	if lane == nil {
		return 0
	}
	return int(lane.consecutiveErrors.Add(1))
}

func (h *Hub) resetBotConsecutiveErrors(botID string) {
	if h == nil || strings.TrimSpace(botID) == "" {
		return
	}
	h.lanesMu.RLock()
	lane := h.lanes[strings.TrimSpace(botID)]
	h.lanesMu.RUnlock()
	if lane != nil {
		lane.consecutiveErrors.Store(0)
	}
}

func (h *Hub) BotLoadHealthSnapshot(botID string) BotLoadHealth {
	out := BotLoadHealth{State: BotLoadStateIdle}
	if h == nil || strings.TrimSpace(botID) == "" {
		return out
	}
	bid := strings.TrimSpace(botID)
	now := h.now().UTC()

	h.lanesMu.RLock()
	lane := h.lanes[bid]
	h.lanesMu.RUnlock()
	if lane == nil {
		return out
	}

	busy := lane.busy.Load()
	queueHeld := lane.queueHeld.Load()
	consecErrs := int(lane.consecutiveErrors.Load())

	queuedItems := lane.snapshotQueuedItems()
	queuedCount := len(queuedItems)
	var maxWaitSec int64
	considerQueuedAt := func(raw string) {
		if ts := parseCreatedAtOrZero(raw); !ts.IsZero() {
			if sec := int64(now.Sub(ts).Seconds()); sec > maxWaitSec {
				maxWaitSec = sec
			}
		}
	}
	for _, qi := range queuedItems {
		considerQueuedAt(qi.CreatedAt)
	}

	activeTasks := 0
	h.tasksMu.RLock()
	for _, st := range h.tasks {
		if st != nil && st.run != nil && st.run.botID == bid {
			activeTasks++
		}
	}
	h.tasksMu.RUnlock()

	if h.store != nil {
		if queuedTasks, err := h.store.ListBotTasks(bid, state.TaskListFilter{Status: state.TaskStatusQueued, Limit: 200}); err == nil {
			for _, tk := range queuedTasks {
				queuedCount++
				considerQueuedAt(tk.CreatedAt)
			}
		}
	}

	if !busy && queuedCount == 0 && !queueHeld {
		if remote, ok := h.lookupRemoteBotLive(bid); ok {
			if remote.Busy {
				busy = true
			}
			if remote.QueueHeld {
				queueHeld = true
			}
			if int(remote.Queued) > queuedCount {
				queuedCount = int(remote.Queued)
			}
			for _, qi := range remote.QueuedItems {
				considerQueuedAt(qi.CreatedAt)
			}
		}
	}

	loadState := BotLoadStateIdle
	switch {
	case queuedCount >= 3 || maxWaitSec >= 300 || queueHeld || consecErrs >= 3:
		loadState = BotLoadStateCongested
	case busy || queuedCount > 0 || activeTasks > 0:
		loadState = BotLoadStateBusy
	}
	return BotLoadHealth{
		State:                   loadState,
		QueuedCount:             queuedCount,
		MaxQueueWaitSec:         maxWaitSec,
		RecentConsecutiveErrors: consecErrs,
	}
}

func (h *Hub) BotRoster() []BotRosterEntry {
	h.lanesMu.RLock()
	base := make([]BotRosterEntry, 0, len(h.order))
	for _, id := range h.order {
		b := h.lanes[id].bot
		base = append(base, BotRosterEntry{
			ID:              b.ID,
			Name:            b.Name,
			Tag:             b.Tag,
			Description:     b.Description,
			IsPrimary:       h.isPrimaryBotLocked(b.ID),
			PrivateSessions: b.PrivateSessions,
		})
	}
	h.lanesMu.RUnlock()
	for i := range base {
		lh := h.BotLoadHealthSnapshot(base[i].ID)
		base[i].LoadState = lh.State
		base[i].QueuedCount = lh.QueuedCount
		base[i].MaxQueueWaitSec = lh.MaxQueueWaitSec
		base[i].RecentConsecutiveErrors = lh.RecentConsecutiveErrors
	}
	return base
}
func (h *Hub) hasBot(botID string) bool {
	h.lanesMu.RLock()
	_, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	return ok
}
func (h *Hub) GetBot(botID string) (config.BotConfig, bool) {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	lane, ok := h.lanes[botID]
	if !ok {
		return config.BotConfig{}, false
	}
	cp := lane.bot
	cp.AllowedProjects = config.CloneAllowedProjects(cp.AllowedProjects)
	cp.EnvRefs = config.CloneEnvRefs(cp.EnvRefs)
	cp.RequiresBins = config.CloneStringSlice(cp.RequiresBins)
	return cp, true
}

type botRoutineRef struct {
	id       string
	hasWatch bool
}

func buildEnabledRoutines(schedules []config.ScheduleConfig) []botRoutineRef {
	if len(schedules) == 0 {
		return nil
	}
	var out []botRoutineRef
	for _, sc := range schedules {
		if !sc.IsEnabled() {
			continue
		}
		rid := sc.EffectiveID()
		if rid == "" {
			continue
		}
		out = append(out, botRoutineRef{id: rid, hasWatch: strings.TrimSpace(sc.WatchCommand) != ""})
	}
	return out
}

type botStatusStats struct {
	hasSession                       bool
	session                          state.SessionRecord
	archivedCount, routineErrorCount int
	harnessKind, botModel            string
	target                           cachewindow.Target
	profileKey                       string
	profileFound                     bool
	profile                          cachewindow.Profile
	hasLastMessage                   bool
	lastMessage                      state.ChatMessage
	pendingWakeups                   []state.DeferredWakeup
}
type botLaneSnapshot struct {
	bot                             config.BotConfig
	isPrimary                       bool
	effectiveCoordinatorCanApprove  bool
	effectiveSC                     *config.SessionContextConfig
	enabledRoutines                 []botRoutineRef
	busy, compacting, supportsSteer bool
	queued                          int64
	queueHeld                       bool
	queuedItems                     []state.QueuedItem
	live                            *LiveTurnStatus
	inFlightSeedSessionID           string
	inFlightSeedTokens              int
}

type BotStatusCacheStatsSnapshot struct {
	Hits              int64 `json:"hits"`
	Misses            int64 `json:"misses"`
	Invalidations     int64 `json:"invalidations"`
	FullInvalidations int64 `json:"fullInvalidations"`
}

type botStatusCacheCounters struct {
	hits              atomic.Int64
	misses            atomic.Int64
	invalidations     atomic.Int64
	fullInvalidations atomic.Int64
}

func (h *Hub) BotStatusCacheStats() BotStatusCacheStatsSnapshot {
	if h == nil {
		return BotStatusCacheStatsSnapshot{}
	}
	return BotStatusCacheStatsSnapshot{
		Hits:              h.botStatsCounters.hits.Load(),
		Misses:            h.botStatsCounters.misses.Load(),
		Invalidations:     h.botStatsCounters.invalidations.Load(),
		FullInvalidations: h.botStatsCounters.fullInvalidations.Load(),
	}
}

func (h *Hub) InvalidateBotStatusCache(botID string) {
	if h == nil {
		return
	}
	h.botStatsMu.Lock()
	if botID == "" {
		clear(h.botStats)
		h.botStatsAllGen++
		h.botStatsCounters.invalidations.Add(1)
		h.botStatsCounters.fullInvalidations.Add(1)
	} else {
		delete(h.botStats, botID)
		if h.botStatsGen == nil {
			h.botStatsGen = make(map[string]uint64)
		}
		h.botStatsGen[botID]++
		h.botStatsCounters.invalidations.Add(1)
	}
	h.botStatsMu.Unlock()
}
func cloneDeferredWakeups(src []state.DeferredWakeup) []state.DeferredWakeup {
	if len(src) == 0 {
		return nil
	}
	out := make([]state.DeferredWakeup, len(src))
	for i := range src {
		out[i] = src[i]
		if len(src[i].WaitTargets) > 0 {
			wt := make([]state.WakeupWaitTarget, len(src[i].WaitTargets))
			copy(wt, src[i].WaitTargets)
			out[i].WaitTargets = wt
		}
	}
	return out
}

func (h *Hub) updateCachedBotPendingWakeups(botID string, pending []state.DeferredWakeup) {
	if h == nil || botID == "" {
		return
	}
	if len(pending) > 50 {
		pending = pending[:50]
	}
	cloned := cloneDeferredWakeups(pending)
	h.botStatsMu.Lock()
	if cached, ok := h.botStats[botID]; ok {
		cached.pendingWakeups = cloned
		h.botStats[botID] = cached
	}
	if h.botStatsGen == nil {
		h.botStatsGen = make(map[string]uint64)
	}
	h.botStatsGen[botID]++
	h.botStatsMu.Unlock()
}

func (h *Hub) onActiveSessionEnsured(botID string, rec state.SessionRecord, harnessKind, botModel string) {
	if h == nil || botID == "" {
		return
	}
	wantKey := cachewindow.NormalizeTarget(harnessKind, rec.Provider, rec.Model, botModel).Key()
	h.botStatsMu.RLock()
	cached, ok := h.botStats[botID]
	h.botStatsMu.RUnlock()
	if ok && cached.hasSession && cached.session.ID == rec.ID && cached.session.Harness == rec.Harness && cached.session.Model == rec.Model && cached.profileKey == wantKey {
		return
	}
	h.InvalidateBotStatusCache(botID)
}
func (h *Hub) updateCachedBotSession(botID string, rec state.SessionRecord, harnessKind, botModel string) {
	if h == nil || botID == "" {
		return
	}
	target := cachewindow.NormalizeTarget(harnessKind, rec.Provider, rec.Model, botModel)
	wantKey := target.Key()
	h.botStatsMu.Lock()
	if cached, ok := h.botStats[botID]; ok && cached.hasSession && cached.session.ID == rec.ID && cached.profileKey == wantKey {
		cached.session = rec
		cached.harnessKind = harnessKind
		cached.botModel = botModel
		cached.target = target
		if h.botStats[botID] = cached; h.botStatsGen == nil {
			h.botStatsGen = make(map[string]uint64)
		}
		h.botStatsGen[botID]++
		h.botStatsMu.Unlock()
		return
	}
	delete(h.botStats, botID)
	if h.botStatsGen == nil {
		h.botStatsGen = make(map[string]uint64)
	}
	h.botStatsGen[botID]++
	h.botStatsMu.Unlock()
}
func truncatePreviewText(text string, maxRunes int) string {
	if maxRunes <= 0 || len(text) <= maxRunes {
		return text
	}
	count := 0
	for i := range text {
		if count == maxRunes {
			return text[:i]
		}
		count++
	}
	return text
}
func isSameTurnAndSessionMsg(a, b state.ChatMessage) bool {
	if a.SessionID == "" || a.SessionID != b.SessionID {
		return false
	}
	return a.Turn > 0 && a.Turn == b.Turn
}
func hasSameAttemptAssistantMsg(msgs []state.ChatMessage, target state.ChatMessage, beforeIdx int) bool {
	if beforeIdx >= len(msgs) {
		beforeIdx = len(msgs) - 1
	}
	for i := beforeIdx; i >= 0; i-- {
		m := msgs[i]
		if m.ID != "" && target.ID != "" && m.ID == target.ID {
			continue
		}
		if m.Role == "user" || m.Role == "system" || m.Role == "context_rotation" {
			break
		}
		if m.Role == "assistant" && isSameTurnAndSessionMsg(m, target) {
			return true
		}
	}
	return false
}
func pickLastPreviewMessage(msgs []state.ChatMessage) (state.ChatMessage, bool) {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role == "context_rotation" || m.Role == "system" || m.Role == "internal" || m.Role == "agent_reply" {
			continue
		}
		if m.Role == "agent_reply" && hasSameAttemptAssistantMsg(msgs, m, i-1) {
			continue
		}
		m.Text = truncatePreviewText(m.Text, 512)
		return m, true
	}
	return state.ChatMessage{}, false
}
func (h *Hub) onSessionMessageAppended(saved state.ChatMessage) {
	if h == nil || saved.BotID == "" {
		return
	}
	updatesSessionTitle, updatesPreview := saved.SessionID != "" && (saved.Role == "user" || (saved.Role == "bot_in" && saved.To == "")) && strings.TrimSpace(saved.Text) != "", saved.Role != "system" && saved.Role != "context_rotation" && saved.Role != "internal" && saved.Role != "agent_reply"
	if !updatesSessionTitle && !updatesPreview {
		return
	}
	h.botStatsMu.Lock()
	if cached, ok := h.botStats[saved.BotID]; ok {
		keep := true
		if updatesSessionTitle {
			if cached.hasSession && cached.session.ID == saved.SessionID && cached.session.Title != "" {
				cached.session.LastActiveAt = saved.CreatedAt
			} else {
				keep = false
			}
		}
		if keep && updatesPreview {
			if saved.Role == "agent_reply" && cached.hasLastMessage && cached.lastMessage.Role == "assistant" && isSameTurnAndSessionMsg(cached.lastMessage, saved) {
			} else {
				cp := saved
				cp.Text = truncatePreviewText(cp.Text, 512)
				cached.hasLastMessage, cached.lastMessage = true, cp
			}
		}
		if keep {
			h.botStats[saved.BotID] = cached
		} else {
			delete(h.botStats, saved.BotID)
		}
		if h.botStatsGen == nil {
			h.botStatsGen = make(map[string]uint64)
		}
		h.botStatsGen[saved.BotID]++
		h.botStatsMu.Unlock()
		return
	}
	delete(h.botStats, saved.BotID)
	if h.botStatsGen == nil {
		h.botStatsGen = make(map[string]uint64)
	}
	h.botStatsGen[saved.BotID]++
	h.botStatsMu.Unlock()
}
func (h *Hub) loadBotStatusStats(botID, harnessKind, botModel string, enabledRoutines []botRoutineRef) botStatusStats {
	if h.store == nil {
		return botStatusStats{}
	}
	for {
		h.botStatsMu.RLock()
		cached, ok := h.botStats[botID]
		h.botStatsMu.RUnlock()
		if ok {
			if !cached.hasSession || (cached.harnessKind == harnessKind && cached.botModel == botModel) {
				h.botStatsCounters.hits.Add(1)
				return cached
			}
			if wantKey := cachewindow.NormalizeTarget(harnessKind, cached.session.Provider, cached.session.Model, botModel).Key(); cached.profileKey == wantKey {
				h.botStatsCounters.hits.Add(1)
				return cached
			}
		}
		h.botStatsMu.Lock()
		if cached, ok = h.botStats[botID]; ok {
			if !cached.hasSession || (cached.harnessKind == harnessKind && cached.botModel == botModel) || cached.profileKey == cachewindow.NormalizeTarget(harnessKind, cached.session.Provider, cached.session.Model, botModel).Key() {
				h.botStatsMu.Unlock()
				h.botStatsCounters.hits.Add(1)
				return cached
			}
		}
		if waitCh, loading := h.botStatsLoading[botID]; loading {
			h.botStatsMu.Unlock()
			<-waitCh
			continue
		}
		h.botStatsCounters.misses.Add(1)
		done := make(chan struct{})
		if h.botStatsLoading == nil {
			h.botStatsLoading = make(map[string]chan struct{})
		}
		h.botStatsLoading[botID] = done
		botGen, allGen := h.botStatsGen[botID], h.botStatsAllGen
		h.botStatsMu.Unlock()
		var stats botStatusStats
		func() {
			defer func() {
				h.botStatsMu.Lock()
				if cur, exists := h.botStatsLoading[botID]; exists && cur == done {
					delete(h.botStatsLoading, botID)
				}
				h.botStatsMu.Unlock()
				close(done)
			}()
			if rec, found := h.store.Get(botID); found {
				stats.hasSession, stats.session = true, rec
				stats.harnessKind, stats.botModel = harnessKind, botModel
				stats.target = cachewindow.NormalizeTarget(harnessKind, rec.Provider, rec.Model, botModel)
				stats.profileKey = stats.target.Key()
				if sp, pFound, err := h.store.GetCacheWindowProfile(stats.profileKey); err == nil && pFound {
					stats.profileFound = true
					stats.profile = stateProfileToCacheWindow(sp)
				}
			}
			stats.archivedCount = h.store.ArchivedCount(botID)
			if preview, hasPrev, rErr := h.store.GetLastPreviewMessage(botID); rErr == nil && hasPrev {
				preview.Text = truncatePreviewText(preview.Text, 512)
				stats.hasLastMessage, stats.lastMessage = true, preview
			}
			if len(enabledRoutines) > 0 {
				routineIDs := make([]string, 0, len(enabledRoutines))
				var watchIDs []string
				for _, ref := range enabledRoutines {
					if routineIDs = append(routineIDs, ref.id); ref.hasWatch {
						watchIDs = append(watchIDs, ref.id)
					}
				}
				stats.routineErrorCount = h.store.CountRoutineErrors(botID, routineIDs, watchIDs)
			}
			if list, err := h.store.ListPendingWakeupsReadOnly(state.WakeupTargetBot, botID, 50); err == nil && len(list) > 0 {
				stats.pendingWakeups = cloneDeferredWakeups(list)
			}
			h.botStatsMu.Lock()
			if h.botStatsAllGen == allGen && h.botStatsGen[botID] == botGen {
				if h.botStats == nil {
					h.botStats = make(map[string]botStatusStats)
				}
				h.botStats[botID] = stats
			}
			h.botStatsMu.Unlock()
		}()
		return stats
	}
}
func (h *Hub) snapshotLaneLocked(lane *botLane) botLaneSnapshot {
	return h.snapshotLaneLockedWithCaches(lane, nil, nil)
}
func (h *Hub) snapshotLaneLockedWithCaches(lane *botLane, defaultSC *config.SessionContextConfig, steerCache map[string]bool) botLaneSnapshot {
	return h.snapshotLaneLockedWithSlab(lane, defaultSC, steerCache, nil)
}
func cloneStringSliceIntoSlab(slab *[]string, src []string) []string {
	if len(src) == 0 {
		return nil
	}
	if slab == nil {
		return config.CloneStringSlice(src)
	}
	start := len(*slab)
	*slab = append(*slab, src...)
	end := len(*slab)
	return (*slab)[start:end:end]
}
func (h *Hub) snapshotLaneLockedWithSlab(lane *botLane, defaultSC *config.SessionContextConfig, steerCache map[string]bool, strSlab *[]string) botLaneSnapshot {
	botCopy := lane.bot
	botCopy.Schedules, botCopy.Env = nil, nil
	if lane.bot.CoordinatorCanApprove != nil {
		v := *lane.bot.CoordinatorCanApprove
		botCopy.CoordinatorCanApprove = &v
	}
	botCopy.AllowedProjects = cloneStringSliceIntoSlab(strSlab, lane.bot.AllowedProjects)
	botCopy.EnvRefs = config.CloneEnvRefs(lane.bot.EnvRefs)
	botCopy.RequiresBins = cloneStringSliceIntoSlab(strSlab, lane.bot.RequiresBins)
	botCopy.SessionContext = cloneSessionContextConfig(lane.bot.SessionContext)
	enabledRoutines := lane.enabledRoutines
	effectiveSC := defaultSC
	if effectiveSC == nil || lane.bot.SessionContext != nil {
		effectiveSC = lane.bot.EffectiveSessionContext(h.cfg)
	}
	var supportsSteer bool
	if steerCache != nil {
		if cached, ok := steerCache[botCopy.Harness]; ok {
			supportsSteer = cached
		} else {
			supportsSteer = h.botSupportsSteer(botCopy)
			steerCache[botCopy.Harness] = supportsSteer
		}
	} else {
		supportsSteer = h.botSupportsSteer(botCopy)
	}
	queuedItems := lane.snapshotQueuedItems()
	seedSessID, seedTokens := lane.inFlightSeedSnapshot()
	return botLaneSnapshot{bot: botCopy, isPrimary: h.isPrimaryBotLocked(lane.bot.ID), effectiveCoordinatorCanApprove: lane.bot.CanCoordinatorApprove(h.cfg), effectiveSC: effectiveSC, enabledRoutines: enabledRoutines, busy: lane.busy.Load(), compacting: lane.compacting.Load(), supportsSteer: supportsSteer, queued: int64(len(queuedItems)), queueHeld: lane.queueHeld.Load(), queuedItems: queuedItems, live: lane.liveTurnSnapshot(), inFlightSeedSessionID: seedSessID, inFlightSeedTokens: seedTokens}
}
func (h *Hub) buildBotStatus(snap botLaneSnapshot) BotStatus {
	return h.buildBotStatusWithActiveCount(snap, h.activeTaskCountForBot(snap.bot.ID))
}
func (h *Hub) buildBotStatusWithActiveCount(snap botLaneSnapshot, activeTaskCount int) BotStatus {
	return h.buildBotStatusFromSnapPtr(&snap, activeTaskCount, nil, nil)
}
func (h *Hub) buildBotStatusFromSnapPtr(snap *botLaneSnapshot, activeTaskCount int, lastMsgDst *state.ChatMessage, sessRecDst *state.SessionRecord) BotStatus {
	var sessPtr *state.SessionRecord
	var lastMsgPtr *state.ChatMessage
	archivedCount, routineErrorCount := 0, 0
	var pendingWakeups []state.DeferredWakeup
	if h.store != nil {
		stats := h.loadBotStatusStats(snap.bot.ID, snap.bot.Harness, snap.bot.Model, snap.enabledRoutines)
		archivedCount, routineErrorCount = stats.archivedCount, stats.routineErrorCount
		pendingWakeups = cloneDeferredWakeups(stats.pendingWakeups)
		if stats.hasLastMessage {
			if lastMsgDst != nil {
				*lastMsgDst = stats.lastMessage
				lastMsgPtr = lastMsgDst
			} else {
				cp := stats.lastMessage
				lastMsgPtr = &cp
			}
		}
		if stats.hasSession {
			var recCopy *state.SessionRecord
			if sessRecDst != nil {
				*sessRecDst = stats.session
				recCopy = sessRecDst
			} else {
				rc := stats.session
				recCopy = &rc
			}
			var prof cachewindow.Profile
			if stats.profileFound {
				prof = stats.profile
			}
			target := stats.target
			if stats.harnessKind != snap.bot.Harness || stats.botModel != snap.bot.Model {
				target = cachewindow.NormalizeTarget(snap.bot.Harness, recCopy.Provider, recCopy.Model, snap.bot.Model)
			}
			resolved := cachewindow.ResolveTTL(cachewindow.ResolveTTLInput{Target: target, Profile: prof, SessionCacheTTLSec: recCopy.LastCacheTTLSec, ManualTTLSec: snap.effectiveSC.EffectiveManualTTLForHarness(snap.bot.Harness), FallbackTTLSec: snap.effectiveSC.EffectiveFallbackTTLSec()})
			recCopy.EffectiveTTLSec, recCopy.EffectiveTTLSource = resolved.TTLSec, resolved.Source
			if snap.live != nil && snap.live.SessionID == recCopy.ID && snap.live.ContextTokens > 0 {
				recCopy.LastContextTokens = snap.live.ContextTokens
				if snap.live.ContextWindowTokens > 0 {
					recCopy.LastContextWindowTokens = snap.live.ContextWindowTokens
				}
			} else if snap.inFlightSeedSessionID != "" && snap.inFlightSeedSessionID == recCopy.ID && recCopy.LastContextTokens == 0 && snap.inFlightSeedTokens > 0 {
				recCopy.LastContextTokens = snap.inFlightSeedTokens
			}
			modelForWindow := strings.TrimSpace(snap.bot.Model)
			if modelForWindow == "" {
				modelForWindow = strings.TrimSpace(recCopy.Model)
			}
			recCopy.ContextWindowTokens = effectiveContextWindowTokensForModel(snap.effectiveSC, modelForWindow, recCopy.LastContextWindowTokens)
			sessPtr = recCopy
		}
	}
	// snap.bot.AllowedProjects, EnvRefs, RequiresBins, SessionContext, CoordinatorCanApprove
	// are already owned deep clones produced by snapshotLaneLocked.
	var composerPred *ComposerPrediction
	if !snap.busy && !snap.compacting && snap.queued == 0 {
		activeSessID := ""
		if sessPtr != nil {
			activeSessID = sessPtr.ID
		}
		composerPred = h.getBotComposerPrediction(snap.bot.ID, activeSessID, lastMsgPtr, activeTaskCount)
	}
	var unreadSum state.BotUnreadSummary
	if h.store != nil {
		if sum, uErr := h.store.GetBotUnreadSummary(snap.bot.ID); uErr == nil {
			unreadSum = sum
		}
	}
	st := BotStatus{ID: snap.bot.ID, Name: snap.bot.Name, Tag: snap.bot.Tag, Description: snap.bot.Description, Avatar: snap.bot.Avatar, Color: snap.bot.Color, Workspace: snap.bot.Workspace, Harness: snap.bot.Harness, Model: snap.bot.Model, ModelOptions: config.CloneModelOptions(snap.bot.ModelOptions), SubagentHarness: snap.bot.SubagentHarness, SubagentModel: snap.bot.SubagentModel, IsPrimary: snap.isPrimary, HarnessInherited: snap.bot.HarnessInherited, ModelInherited: snap.bot.ModelInherited, PrivateSessions: snap.bot.PrivateSessions, DesktopTarget: snap.bot.DesktopTarget, ProjectTarget: snap.bot.ProjectTarget, BrowserMode: snap.bot.BrowserMode, PermissionMode: snap.bot.EffectivePermissionMode(), PermissionModeInherited: snap.bot.PermissionModeInherited, WorkspaceSandbox: snap.bot.WorkspaceSandbox, CoordinatorCanApprove: snap.bot.CoordinatorCanApprove, EffectiveCoordinatorCanApprove: snap.effectiveCoordinatorCanApprove, AllowedProjects: snap.bot.AllowedProjects, EnvRefs: snap.bot.EnvRefs, RequiresBins: snap.bot.RequiresBins, SetupCommand: strings.TrimSpace(snap.bot.SetupCommand), SessionContext: snap.bot.SessionContext, ArchivedSessions: archivedCount, Busy: snap.busy, ActiveTaskCount: activeTaskCount, Compacting: snap.compacting, SupportsSteer: snap.supportsSteer, Queued: snap.queued, QueueHeld: snap.queueHeld, QueuedItems: snap.queuedItems, PendingWakeups: pendingWakeups, LiveTurn: snap.live, Session: sessPtr, LatestStage: h.getBotLatestStage(snap.bot.ID), LastMessage: lastMsgPtr, ComposerPrediction: composerPred, RoutineErrorCount: routineErrorCount, UnreadCount: unreadSum.UnreadCount, LastReadAt: unreadSum.LastReadAt, LastReadMsgID: unreadSum.LastReadMsgID, FirstUnreadMsgID: unreadSum.FirstUnreadMsgID, ManualUnread: unreadSum.ManualUnread}
	lh := h.BotLoadHealthSnapshot(snap.bot.ID)
	st.LoadState = lh.State
	st.MaxQueueWaitSec = lh.MaxQueueWaitSec
	st.RecentConsecutiveErrors = lh.RecentConsecutiveErrors
	if !st.Busy && !st.Compacting && st.LiveTurn == nil && st.Queued == 0 && !st.QueueHeld {
		if remote, ok := h.lookupRemoteBotLive(snap.bot.ID); ok {
			st.Busy = remote.Busy
			st.Compacting = remote.Compacting
			st.SupportsSteer = remote.SupportsSteer
			st.Queued = remote.Queued
			st.QueueHeld = remote.QueueHeld
			st.QueuedItems = remote.QueuedItems
			st.LiveTurn = remote.LiveTurn
			if remote.IsActive() {
				st.ComposerPrediction = nil
			}
			if remote.Session != nil {
				cp := *remote.Session
				if cp.ContextWindowTokens <= 0 {
					modelForWindow := strings.TrimSpace(snap.bot.Model)
					if modelForWindow == "" {
						modelForWindow = strings.TrimSpace(cp.Model)
					}
					cp.ContextWindowTokens = effectiveContextWindowTokensForModel(snap.effectiveSC, modelForWindow, cp.LastContextWindowTokens)
				}
				st.Session = &cp
			} else if st.Session != nil && remote.LiveTurn != nil {
				if remote.LiveTurn.SessionID != "" && remote.LiveTurn.SessionID != st.Session.ID {
					fresh := state.SessionRecord{
						ID:                      remote.LiveTurn.SessionID,
						BotID:                   snap.bot.ID,
						SessionID:               remote.LiveTurn.SessionID,
						Harness:                 snap.bot.Harness,
						Model:                   snap.bot.Model,
						Status:                  "active",
						LastContextTokens:       remote.LiveTurn.ContextTokens,
						LastContextWindowTokens: remote.LiveTurn.ContextWindowTokens,
						ContextWindowTokens:     effectiveContextWindowTokensForModel(snap.effectiveSC, strings.TrimSpace(snap.bot.Model), remote.LiveTurn.ContextWindowTokens),
					}
					st.Session = &fresh
				} else if remote.LiveTurn.ContextTokens > 0 {
					st.Session.LastContextTokens = remote.LiveTurn.ContextTokens
					if remote.LiveTurn.ContextWindowTokens > 0 {
						st.Session.LastContextWindowTokens = remote.LiveTurn.ContextWindowTokens
						modelForWindow := cmp.Or(strings.TrimSpace(snap.bot.Model), strings.TrimSpace(st.Session.Model))
						st.Session.ContextWindowTokens = effectiveContextWindowTokensForModel(snap.effectiveSC, modelForWindow, st.Session.LastContextWindowTokens)
					}
				}
			}
		}
	}
	return st
}
func (h *Hub) Status(botID string) ([]BotStatus, error) {
	h.lanesMu.RLock()
	var snaps []botLaneSnapshot
	if botID != "" {
		lane, ok := h.lanes[botID]
		if !ok {
			h.lanesMu.RUnlock()
			return nil, fmt.Errorf("bot %q not found", botID)
		}
		snaps = []botLaneSnapshot{h.snapshotLaneLocked(lane)}
	} else {
		var stackSnaps [16]botLaneSnapshot
		if len(h.order) <= len(stackSnaps) {
			snaps = stackSnaps[:0]
		} else {
			snaps = make([]botLaneSnapshot, 0, len(h.order))
		}
		var defaultSC *config.SessionContextConfig
		var steerCache map[string]bool
		var strSlab []string
		if len(h.order) > 1 {
			defaultSC = (config.BotConfig{}).EffectiveSessionContext(h.cfg)
			steerCache = make(map[string]bool, 4)
			totalStrs := 0
			for _, id := range h.order {
				if lane := h.lanes[id]; lane != nil {
					totalStrs += len(lane.bot.AllowedProjects) + len(lane.bot.RequiresBins)
				}
			}
			if totalStrs > 0 {
				strSlab = make([]string, 0, totalStrs)
			}
		}
		for _, id := range h.order {
			if lane := h.lanes[id]; lane != nil {
				snaps = append(snaps, h.snapshotLaneLockedWithSlab(lane, defaultSC, steerCache, &strSlab))
			}
		}
	}
	h.lanesMu.RUnlock()
	out := make([]BotStatus, len(snaps))
	if len(snaps) == 1 {
		out[0] = h.buildBotStatus(snaps[0])
		return out, nil
	}
	activeCounts := h.borrowActiveTaskCountsByBot()
	lastMsgs := make([]state.ChatMessage, len(snaps))
	sessRecs := make([]state.SessionRecord, len(snaps))
	for i := range snaps {
		out[i] = h.buildBotStatusFromSnapPtr(&snaps[i], activeCounts[snaps[i].bot.ID], &lastMsgs[i], &sessRecs[i])
	}
	releaseActiveTaskCountsByBot(activeCounts)
	return out, nil
}

// BusyBotSnapshot holds the lightweight in-memory fields of a currently busy
// bot without querying SQLite for task counts or sessions.
type BusyBotSnapshot struct {
	ID            string
	Name          string
	Avatar        string
	Color         string
	DesktopTarget string
}

// BusyBotsSnapshot returns currently busy bots directly from memory under
// lanesMu.RLock without touching SQLite.
func (h *Hub) BusyBotsSnapshot() []BusyBotSnapshot {
	if h == nil {
		return nil
	}
	type candidate struct {
		snap BusyBotSnapshot
		busy bool
	}
	h.lanesMu.RLock()
	candidates := make([]candidate, 0, len(h.order))
	for _, id := range h.order {
		lane := h.lanes[id]
		if lane == nil {
			continue
		}
		candidates = append(candidates, candidate{
			snap: BusyBotSnapshot{
				ID:            lane.bot.ID,
				Name:          lane.bot.Name,
				Avatar:        lane.bot.Avatar,
				Color:         lane.bot.Color,
				DesktopTarget: lane.bot.DesktopTarget,
			},
			busy: lane.busy.Load(),
		})
	}
	h.lanesMu.RUnlock()
	var out []BusyBotSnapshot
	for _, c := range candidates {
		busy := c.busy
		if !busy {
			if remote, ok := h.lookupRemoteBotLive(c.snap.ID); ok && remote.Busy {
				busy = true
			}
		}
		if busy {
			out = append(out, c.snap)
		}
	}
	return out
}
func (h *Hub) GetBotDetail(botID string) (*BotDetail, error) {
	sts, err := h.Status(botID)
	if err != nil {
		return nil, err
	}
	st := sts[0]
	raw, _ := os.ReadFile(filepath.Join(st.Workspace, "AGENTS.md"))
	return &BotDetail{BotStatus: st, Instructions: string(raw)}, nil
}
func (h *Hub) CreateBot(req CreateBotRequest) (*BotStatus, error) {
	req.ID, req.Name = strings.TrimSpace(req.ID), strings.TrimSpace(req.Name)
	tag, err := config.NormalizeBotTag(req.Tag)
	if err != nil {
		return nil, err
	}
	req.Tag, req.Description = tag, strings.TrimSpace(req.Description)
	avatar, err := config.NormalizeBotAvatar(req.Avatar)
	if err != nil {
		return nil, err
	}
	req.Avatar = avatar
	color, err := config.NormalizeBotColor(req.Color)
	if err != nil {
		return nil, err
	}
	req.Color, req.Model = color, strings.TrimSpace(req.Model)
	if err := config.ValidateModelID(req.Model); err != nil {
		return nil, err
	}
	harnessInput := strings.TrimSpace(req.Harness)
	effectiveHarness := harnessInput
	if effectiveHarness == "" {
		effectiveHarness = h.DefaultHarness()
	}
	runner, err := h.registry.Get(effectiveHarness)
	if err != nil {
		return nil, err
	}
	dt, err := config.NormalizeDesktopTarget(req.DesktopTarget)
	if err != nil {
		return nil, err
	}
	req.DesktopTarget = dt
	pt, err := config.NormalizeProjectTarget(req.ProjectTarget)
	if err != nil {
		return nil, err
	}
	if pt != "" {
		if projID, _ := config.ParseProjectTarget(pt); !h.ProjectExists(projID) {
			return nil, fmt.Errorf("project %q not found: %w", projID, ErrProjectNotFound)
		}
	}
	req.ProjectTarget = pt
	bm, err := config.NormalizeBrowserMode(req.BrowserMode)
	if err != nil {
		return nil, err
	}
	req.BrowserMode = bm
	pm, err := config.NormalizePermissionMode(req.PermissionMode)
	if err != nil {
		return nil, err
	}
	if pm != "" && !harness.CapabilitiesOf(runner).SupportsMode(pm) {
		return nil, fmt.Errorf("harness %q does not support permission mode %q", effectiveHarness, pm)
	}
	if req.WorkspaceSandbox && !harness.CapabilitiesOf(runner).SupportsNativeSandbox {
		return nil, fmt.Errorf("harness %q does not support native workspace sandbox", effectiveHarness)
	}
	req.PermissionMode = pm
	allowedProjects, err := config.NormalizeAllowedProjects(req.AllowedProjects)
	if err != nil {
		return nil, err
	}
	envRefs, err := config.NormalizeEnvRefs(req.EnvRefs)
	if err != nil {
		return nil, err
	}
	reqBins, err := config.NormalizeBinList(req.RequiresBins)
	if err != nil {
		return nil, err
	}
	setupCmd, err := config.NormalizeSetupCommand(req.SetupCommand)
	if err != nil {
		return nil, err
	}
	req.AllowedProjects, req.EnvRefs, req.RequiresBins, req.SetupCommand, req.Instructions = allowedProjects, envRefs, reqBins, setupCmd, strings.TrimSpace(req.Instructions)
	if err := config.ValidateBotID(req.ID); err != nil {
		return nil, err
	}
	h.lanesMu.Lock()
	if h.isClosed() {
		h.lanesMu.Unlock()
		return nil, ErrHubClosed
	}
	if _, exists := h.lanes[req.ID]; exists {
		h.lanesMu.Unlock()
		return nil, fmt.Errorf("bot %q already exists", req.ID)
	}
	if err := config.ValidateModelOptions(req.ModelOptions); err != nil {
		h.lanesMu.Unlock()
		return nil, err
	}
	bot := config.BotConfig{ID: req.ID, Name: req.Name, Tag: req.Tag, Description: req.Description, Avatar: req.Avatar, Color: req.Color, Model: req.Model, ModelOptions: config.CloneModelOptions(req.ModelOptions), SubagentHarness: strings.TrimSpace(req.SubagentHarness), SubagentModel: strings.TrimSpace(req.SubagentModel), Harness: harnessInput, PrivateSessions: req.PrivateSessions, DesktopTarget: req.DesktopTarget, ProjectTarget: req.ProjectTarget, BrowserMode: req.BrowserMode, PermissionMode: req.PermissionMode, WorkspaceSandbox: req.WorkspaceSandbox, CoordinatorCanApprove: req.CoordinatorCanApprove, AllowedProjects: config.CloneAllowedProjects(req.AllowedProjects), EnvRefs: config.CloneEnvRefs(req.EnvRefs), RequiresBins: config.CloneStringSlice(req.RequiresBins), SetupCommand: req.SetupCommand}
	config.NormalizeBot(&bot, h.cfg)
	if bot.HarnessInherited && strings.TrimSpace(h.cfg.DefaultHarness) == "" && bot.Harness != effectiveHarness {
		bot.Harness = effectiveHarness
		if bot.ModelInherited {
			bot.Model = h.cfg.DefaultModelFor(bot.Harness)
		}
	}
	if !harness.CapabilitiesOf(runner).SupportsMode(bot.EffectivePermissionMode()) {
		bot.PermissionMode = config.PermissionModeAuto
	}
	scopedTok := h.GetOrIssueBotToken(bot.ID)
	if err := config.EnsureWorkspaceWithToken(&bot, h.cfg, req.Instructions, scopedTok); err != nil {
		h.RevokeBotToken(bot.ID)
		h.lanesMu.Unlock()
		return nil, fmt.Errorf("init workspace for %q: %w", req.ID, err)
	}
	if h.cfg.Bots = append(h.cfg.Bots, bot); h.cfg.ProjectRoot != "" {
		if _, err := config.SaveLocal(h.cfg); err != nil {
			h.cfg.Bots = h.cfg.Bots[:len(h.cfg.Bots)-1]
			h.RevokeBotToken(bot.ID)
			h.lanesMu.Unlock()
			return nil, fmt.Errorf("save config: %w", err)
		}
	}
	h.startLaneLocked(bot)
	snap := h.snapshotLaneLocked(h.lanes[bot.ID])
	h.lanesMu.Unlock()
	if h.store != nil {
		if removed, _ := h.store.DeleteTrashedBot(bot.ID); removed {
			h.broadcast(Event{Type: "bot_trash_updated", BotID: bot.ID, Payload: BotTrashUpdatedPayload{ID: bot.ID, Action: "replaced"}})
			h.recordMeshBotTrashClearedToEventLog(bot.ID, "replaced")
		}
	}
	h.InvalidateBotStatusCache(bot.ID)
	h.InvalidateBotCommandsCache(bot.ID)
	st := h.buildBotStatus(snap)
	h.broadcast(Event{Type: "bot_created", BotID: bot.ID, Payload: st})
	h.notifySchedulesChanged()
	h.SyncPortableMetaSnapshotForBot(bot.ID)
	h.notifyLocalSyncChange("portable", "")
	return &st, nil
}

type BotUpdatePreview struct {
	DryRun             bool   `json:"dryRun"`
	Valid              bool   `json:"valid"`
	BotID              string `json:"botId"`
	Harness            string `json:"harness"`
	Model              string `json:"model"`
	SubagentHarness    string `json:"subagentHarness,omitempty"`
	SubagentModel      string `json:"subagentModel,omitempty"`
	HarnessInherited   bool   `json:"harnessInherited"`
	ModelInherited     bool   `json:"modelInherited"`
	WorkspaceSandbox   bool   `json:"workspaceSandbox,omitempty"`
	HarnessChanged     bool   `json:"harnessChanged"`
	SessionWillArchive bool   `json:"sessionWillArchive"`
}

func (h *Hub) normalizeBotUpdate(upd *BotUpdate) error {
	if upd.Harness != nil {
		*upd.Harness = strings.TrimSpace(*upd.Harness)
		if *upd.Harness != "" {
			if _, err := h.registry.Get(*upd.Harness); err != nil {
				return err
			}
		}
	}
	if upd.Name != nil && strings.TrimSpace(*upd.Name) == "" {
		return errors.New("name is required")
	}
	if upd.Tag != nil {
		tag, err := config.NormalizeBotTag(*upd.Tag)
		if err != nil {
			return err
		}
		*upd.Tag = tag
	}
	if upd.Avatar != nil {
		avatar, err := config.NormalizeBotAvatar(*upd.Avatar)
		if err != nil {
			return err
		}
		*upd.Avatar = avatar
	}
	if upd.Color != nil {
		color, err := config.NormalizeBotColor(*upd.Color)
		if err != nil {
			return err
		}
		*upd.Color = color
	}
	if upd.DesktopTarget != nil {
		dt, err := config.NormalizeDesktopTarget(*upd.DesktopTarget)
		if err != nil {
			return err
		}
		*upd.DesktopTarget = dt
	}
	if upd.ProjectTarget != nil {
		pt, err := config.NormalizeProjectTarget(*upd.ProjectTarget)
		if err != nil {
			return err
		}
		if pt != "" {
			if projID, _ := config.ParseProjectTarget(pt); !h.ProjectExists(projID) {
				return fmt.Errorf("project %q not found: %w", projID, ErrProjectNotFound)
			}
		}
		*upd.ProjectTarget = pt
	}
	if upd.BrowserMode != nil {
		bm, err := config.NormalizeBrowserMode(*upd.BrowserMode)
		if err != nil {
			return err
		}
		*upd.BrowserMode = bm
	}
	if upd.PermissionMode != nil {
		pm, err := config.NormalizePermissionMode(*upd.PermissionMode)
		if err != nil {
			return err
		}
		*upd.PermissionMode = pm
	}
	if upd.Model != nil {
		*upd.Model = strings.TrimSpace(*upd.Model)
		if err := config.ValidateModelID(*upd.Model); err != nil {
			return err
		}
	}
	if upd.SubagentHarness != nil {
		*upd.SubagentHarness = strings.TrimSpace(*upd.SubagentHarness)
		if *upd.SubagentHarness != "" {
			if _, err := h.registry.Get(*upd.SubagentHarness); err != nil {
				return err
			}
		}
	}
	if upd.SubagentModel != nil {
		*upd.SubagentModel = strings.TrimSpace(*upd.SubagentModel)
		if err := config.ValidateModelID(*upd.SubagentModel); err != nil {
			return err
		}
	}
	if upd.AllowedProjects != nil {
		norm, err := config.NormalizeAllowedProjects(upd.AllowedProjects)
		if err != nil {
			return err
		}
		if norm == nil {
			upd.AllowedProjects = []string{}
		} else {
			upd.AllowedProjects = norm
		}
	}
	if upd.EnvRefs != nil {
		norm, err := config.NormalizeEnvRefs(upd.EnvRefs)
		if err != nil {
			return err
		}
		if norm == nil {
			upd.EnvRefs = []string{}
		} else {
			upd.EnvRefs = norm
		}
	}
	if upd.RequiresBins != nil {
		norm, err := config.NormalizeBinList(upd.RequiresBins)
		if err != nil {
			return err
		}
		if norm == nil {
			upd.RequiresBins = []string{}
		} else {
			upd.RequiresBins = norm
		}
	}
	if upd.SetupCommand != nil {
		norm, err := config.NormalizeSetupCommand(*upd.SetupCommand)
		if err != nil {
			return err
		}
		upd.SetupCommand = &norm
	}
	if upd.ModelOptions != nil {
		if err := config.ValidateModelOptions(upd.ModelOptions); err != nil {
			return err
		}
	}
	if upd.SessionContext != nil {
		if err := config.ValidateSessionContextConfig(upd.SessionContext); err != nil {
			return err
		}
	}
	return nil
}
func (h *Hub) ValidateCreateBot(ctx context.Context, req CreateBotRequest, strict bool) error {
	if err := config.ValidateBotID(strings.TrimSpace(req.ID)); err != nil {
		return err
	}
	if _, err := config.NormalizeBotTag(req.Tag); err != nil {
		return err
	}
	model := strings.TrimSpace(req.Model)
	if err := config.ValidateModelID(model); err != nil {
		return err
	}
	if sh := strings.TrimSpace(req.SubagentHarness); sh != "" {
		if _, err := h.registry.Get(sh); err != nil {
			return err
		}
	}
	if err := config.ValidateModelID(strings.TrimSpace(req.SubagentModel)); err != nil {
		return err
	}
	if err := config.ValidateModelOptions(req.ModelOptions); err != nil {
		return err
	}
	if _, err := config.NormalizeAllowedProjects(req.AllowedProjects); err != nil {
		return err
	}
	if _, err := config.NormalizeEnvRefs(req.EnvRefs); err != nil {
		return err
	}
	if _, err := config.NormalizeBinList(req.RequiresBins); err != nil {
		return err
	}
	if _, err := config.NormalizeSetupCommand(req.SetupCommand); err != nil {
		return err
	}
	targetHarness := strings.TrimSpace(req.Harness)
	if targetHarness == "" {
		targetHarness = h.DefaultHarness()
	}
	runner, err := h.registry.Get(targetHarness)
	if err != nil {
		return err
	}
	if req.WorkspaceSandbox && !harness.CapabilitiesOf(runner).SupportsNativeSandbox {
		return fmt.Errorf("harness %q does not support native workspace sandbox", targetHarness)
	}
	if strict {
		if err := h.ValidateHarnessReady(ctx, targetHarness); err != nil {
			return err
		}
		if model != "" {
			if err := h.ValidateModelForHarness(ctx, targetHarness, model); err != nil {
				return err
			}
		}
	}
	return nil
}
func (h *Hub) ValidateBotUpdate(ctx context.Context, botID string, upd BotUpdate, strict bool) (*BotUpdatePreview, error) {
	if err := h.normalizeBotUpdate(&upd); err != nil {
		return nil, err
	}
	defaultHarness := h.DefaultHarness()
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	var bot config.BotConfig
	if ok {
		bot = lane.bot
	}
	if explicitDef := strings.TrimSpace(h.cfg.DefaultHarness); explicitDef != "" {
		defaultHarness = explicitDef
	}
	defaultModel, defaultModels := h.cfg.DefaultModel, h.cfg.DefaultModels
	h.lanesMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	nextHarness, nextHarnessInherited := bot.Harness, bot.HarnessInherited
	if upd.Harness != nil {
		if *upd.Harness == "" {
			nextHarness = defaultHarness
			nextHarnessInherited = true
		} else {
			nextHarness = *upd.Harness
			nextHarnessInherited = false
		}
	}
	harnessChanged := nextHarness != bot.Harness
	nextModel, nextInherited := bot.Model, bot.ModelInherited
	if upd.Model != nil {
		nextModel = *upd.Model
		nextInherited = nextModel == ""
	}
	if nextInherited {
		tmpCfg := &config.HubConfig{DefaultHarness: defaultHarness, DefaultModel: defaultModel, DefaultModels: defaultModels}
		nextModel = tmpCfg.DefaultModelFor(nextHarness)
	}
	nextWorkspaceSandbox := bot.WorkspaceSandbox
	if upd.WorkspaceSandbox != nil {
		nextWorkspaceSandbox = *upd.WorkspaceSandbox
	}
	if runner, err := h.registry.Get(nextHarness); err == nil {
		if caps := harness.CapabilitiesOf(runner); nextWorkspaceSandbox && !caps.SupportsNativeSandbox {
			if upd.WorkspaceSandbox != nil && *upd.WorkspaceSandbox {
				return nil, fmt.Errorf("harness %q does not support native workspace sandbox", nextHarness)
			}
			nextWorkspaceSandbox = false
		}
	}
	if strict {
		if upd.Harness != nil {
			if err := h.ValidateHarnessReady(ctx, nextHarness); err != nil {
				return nil, err
			}
		}
		if (upd.Model != nil || harnessChanged) && !nextInherited && nextModel != "" {
			if err := h.ValidateModelForHarness(ctx, nextHarness, nextModel); err != nil {
				return nil, err
			}
		}
	}
	nextSubagentHarness := bot.SubagentHarness
	if upd.SubagentHarness != nil {
		nextSubagentHarness = *upd.SubagentHarness
	}
	nextSubagentModel := bot.SubagentModel
	if upd.SubagentModel != nil {
		nextSubagentModel = *upd.SubagentModel
	}
	return &BotUpdatePreview{DryRun: true, Valid: true, BotID: botID, Harness: nextHarness, Model: nextModel, SubagentHarness: nextSubagentHarness, SubagentModel: nextSubagentModel, HarnessInherited: nextHarnessInherited, ModelInherited: nextInherited, WorkspaceSandbox: nextWorkspaceSandbox, HarnessChanged: harnessChanged, SessionWillArchive: false}, nil
}
func (h *Hub) UpdateBot(botID string, upd BotUpdate) (*BotStatus, error) {
	if err := h.normalizeBotUpdate(&upd); err != nil {
		return nil, err
	}
	detectedDefaultHarness := h.DefaultHarness()
	h.lanesMu.Lock()
	lane, ok := h.lanes[botID]
	if !ok {
		h.lanesMu.Unlock()
		return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	bot := lane.bot
	effDefaultHarness := strings.TrimSpace(h.cfg.DefaultHarness)
	if effDefaultHarness == "" {
		effDefaultHarness = detectedDefaultHarness
	}
	prevHarness, prevPermMode, prevModel := bot.Harness, bot.EffectivePermissionMode(), strings.TrimSpace(bot.Model)
	prevModelOptions := config.CloneModelOptions(bot.ModelOptions)
	if upd.Name != nil {
		bot.Name = strings.TrimSpace(*upd.Name)
	}
	if upd.Tag != nil {
		bot.Tag = *upd.Tag
	}
	if upd.Description != nil {
		bot.Description = strings.TrimSpace(*upd.Description)
	}
	if upd.Avatar != nil {
		bot.Avatar = *upd.Avatar
	}
	if upd.Color != nil {
		bot.Color = *upd.Color
	}
	if upd.Harness != nil {
		if *upd.Harness == "" {
			bot.HarnessInherited = true
			bot.Harness = effDefaultHarness
		} else {
			bot.HarnessInherited = false
			bot.Harness = *upd.Harness
		}
	}
	harnessChanged := bot.Harness != prevHarness
	if upd.Model != nil {
		bot.Model = *upd.Model
		bot.ModelInherited = bot.Model == ""
	}
	if upd.SubagentHarness != nil {
		bot.SubagentHarness = *upd.SubagentHarness
	}
	if upd.SubagentModel != nil {
		bot.SubagentModel = *upd.SubagentModel
	}
	if upd.PrivateSessions != nil {
		bot.PrivateSessions = *upd.PrivateSessions
	}
	if upd.DesktopTarget != nil {
		bot.DesktopTarget = *upd.DesktopTarget
	}
	if upd.ProjectTarget != nil {
		bot.ProjectTarget = *upd.ProjectTarget
	}
	if upd.BrowserMode != nil {
		bot.BrowserMode = *upd.BrowserMode
	}
	if upd.ClearCoordinatorCanApprove {
		bot.CoordinatorCanApprove = nil
	} else if upd.CoordinatorCanApprove != nil {
		v := *upd.CoordinatorCanApprove
		bot.CoordinatorCanApprove = &v
	}
	if upd.AllowedProjects != nil {
		if len(upd.AllowedProjects) == 0 {
			bot.AllowedProjects = nil
		} else {
			bot.AllowedProjects = config.CloneAllowedProjects(upd.AllowedProjects)
		}
	}
	if upd.EnvRefs != nil {
		if len(upd.EnvRefs) == 0 {
			bot.EnvRefs = nil
		} else {
			bot.EnvRefs = config.CloneEnvRefs(upd.EnvRefs)
		}
	}
	if upd.RequiresBins != nil {
		if len(upd.RequiresBins) == 0 {
			bot.RequiresBins = nil
		} else {
			bot.RequiresBins = config.CloneStringSlice(upd.RequiresBins)
		}
	}
	if upd.SetupCommand != nil {
		bot.SetupCommand = strings.TrimSpace(*upd.SetupCommand)
	}
	if upd.ModelOptions != nil {
		bot.ModelOptions = config.CloneModelOptions(upd.ModelOptions)
	} else if harnessChanged {
		bot.ModelOptions = nil
	}
	if upd.ClearSessionContext {
		bot.SessionContext = nil
	} else if upd.SessionContext != nil {
		bot.SessionContext = cloneSessionContextConfig(upd.SessionContext)
	}
	if upd.PermissionMode != nil {
		pm := *upd.PermissionMode
		if pm == "" {
			bot.PermissionModeInherited = true
			bot.PermissionMode = h.cfg.EffectiveDefaultPermissionMode()
			bot.AutoApprove = nil
		} else {
			bot.PermissionModeInherited = false
			bot.PermissionMode = pm
			bot.AutoApprove = nil
		}
	} else if harnessChanged && bot.PermissionModeInherited {
		bot.PermissionMode = h.cfg.EffectiveDefaultPermissionMode()
	}
	if upd.WorkspaceSandbox != nil {
		bot.WorkspaceSandbox = *upd.WorkspaceSandbox
	}
	if runner, err := h.registry.Get(bot.Harness); err == nil {
		caps, effPM := harness.CapabilitiesOf(runner), bot.EffectivePermissionMode()
		if !caps.SupportsMode(effPM) {
			if upd.PermissionMode != nil && *upd.PermissionMode != "" {
				h.lanesMu.Unlock()
				return nil, fmt.Errorf("harness %q does not support permission mode %q", bot.Harness, effPM)
			}
			bot.PermissionMode = config.PermissionModeAuto
			if !bot.PermissionModeInherited {
				bot.AutoApprove = nil
			}
		}
		if bot.WorkspaceSandbox && !caps.SupportsNativeSandbox {
			if upd.WorkspaceSandbox != nil && *upd.WorkspaceSandbox {
				h.lanesMu.Unlock()
				return nil, fmt.Errorf("harness %q does not support native workspace sandbox", bot.Harness)
			}
			bot.WorkspaceSandbox = false
		}
	}
	if bot.ModelInherited {
		bot.Model = h.cfg.DefaultModelFor(bot.Harness)
	}
	modelOptsChanged := !harnessChanged && modelOptionsThinkingChangedForTarget(bot.Harness, prevModel, bot.Model, prevModelOptions, bot.ModelOptions, bot.Env)
	permChanged, modelChanged := bot.EffectivePermissionMode() != prevPermMode, !harnessChanged && (!sameConfiguredModelIdentity(bot.Harness, prevModel, bot.Model, bot.Env) || modelOptsChanged)
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	if cfgPath != "" {
		if err := validateConfigFileWritable(cfgPath); err != nil {
			h.lanesMu.Unlock()
			return nil, fmt.Errorf("save config: %w", err)
		}
	}
	instructionsChanged := false
	if upd.Instructions != nil {
		if err := os.MkdirAll(bot.Workspace, 0o755); err != nil {
			h.lanesMu.Unlock()
			return nil, fmt.Errorf("create workspace: %w", err)
		}
		content := strings.TrimSpace(*upd.Instructions)
		if content != "" {
			content += "\n"
		}
		agentsPath := filepath.Join(bot.Workspace, "AGENTS.md")
		prevRaw, readErr := os.ReadFile(agentsPath)
		if readErr != nil {
			instructionsChanged = !os.IsNotExist(readErr) || content != ""
		} else {
			instructionsChanged = string(prevRaw) != content
		}
		if instructionsChanged {
			if err := writeFileAtomic(agentsPath, []byte(content), 0o644); err != nil {
				h.lanesMu.Unlock()
				return nil, fmt.Errorf("write AGENTS.md: %w", err)
			}
		}
	}
	lane.bot = bot
	lane.enabledRoutines = buildEnabledRoutines(bot.Schedules)
	for i := range h.cfg.Bots {
		if h.cfg.Bots[i].ID == botID {
			h.cfg.Bots[i] = bot
		}
	}
	snap := h.snapshotLaneLocked(lane)
	h.lanesMu.Unlock()
	if cfgPath != "" {
		botCopy := cloneBotsSlice([]config.BotConfig{bot})[0]
		updCoord := upd.ClearCoordinatorCanApprove || upd.CoordinatorCanApprove != nil
		updAllowed := upd.AllowedProjects != nil
		updEnvRefs := upd.EnvRefs != nil
		updBins := upd.RequiresBins != nil
		updSetup := upd.SetupCommand != nil
		updSC := upd.ClearSessionContext || upd.SessionContext != nil
		updPerm := upd.PermissionMode != nil
		updModel := upd.Model != nil
		updModelOpts := upd.ModelOptions != nil
		updSubHarness := upd.SubagentHarness != nil
		updSubModel := upd.SubagentModel != nil
		h.cfgPersist.enqueue(cfgPath, projectRoot, "bot:"+botID, func(raw *config.HubConfig) error {
			for i := range raw.Bots {
				rb := &raw.Bots[i]
				if rb.ID != botID {
					continue
				}
				rb.Name, rb.Tag, rb.Description = botCopy.Name, botCopy.Tag, botCopy.Description
				if botCopy.HarnessInherited {
					rb.Harness = ""
				} else {
					rb.Harness = botCopy.Harness
				}
				rb.Avatar, rb.Color = botCopy.Avatar, botCopy.Color
				rb.PrivateSessions, rb.DesktopTarget, rb.ProjectTarget, rb.BrowserMode, rb.WorkspaceSandbox = botCopy.PrivateSessions, botCopy.DesktopTarget, botCopy.ProjectTarget, botCopy.BrowserMode, botCopy.WorkspaceSandbox
				if updSubHarness {
					rb.SubagentHarness = botCopy.SubagentHarness
				}
				if updSubModel {
					rb.SubagentModel = botCopy.SubagentModel
				}
				if updCoord {
					rb.CoordinatorCanApprove = botCopy.CoordinatorCanApprove
				}
				if updAllowed {
					rb.AllowedProjects = config.CloneAllowedProjects(botCopy.AllowedProjects)
				}
				if updEnvRefs {
					rb.EnvRefs = config.CloneEnvRefs(botCopy.EnvRefs)
				}
				if updBins {
					rb.RequiresBins = config.CloneStringSlice(botCopy.RequiresBins)
				}
				if updSetup {
					rb.SetupCommand = strings.TrimSpace(botCopy.SetupCommand)
				}
				if updSC {
					rb.SessionContext = cloneSessionContextConfig(botCopy.SessionContext)
				}
				if updPerm || harnessChanged {
					if botCopy.PermissionModeInherited {
						rb.PermissionMode = ""
						rb.AutoApprove = nil
					} else if rb.PermissionMode = botCopy.PermissionMode; updPerm || rb.PermissionMode != "" {
						rb.AutoApprove = nil
					}
				}
				if updModel || harnessChanged {
					if rb.Model = ""; !botCopy.ModelInherited {
						rb.Model = botCopy.Model
					}
				}
				if updModelOpts || harnessChanged {
					rb.ModelOptions = config.CloneModelOptions(botCopy.ModelOptions)
				}
				return nil
			}
			return nil
		})
	}
	h.InvalidateBotStatusCache(botID)
	h.InvalidateBotCommandsCache(botID)
	var st BotStatus
	if harnessChanged {
		if bot.Harness == "claude" {
			_ = config.EnsureWorkspaceSkill(&bot)
		}
		lane.sessionGen.Add(1)
		if h.store != nil {
			if switched, existed, _ := h.store.SwitchActiveSessionHarness(botID, prevHarness, bot.Harness, bot.Model); existed {
				h.InvalidateBotStatusCache(botID)
				text := fmt.Sprintf("Switched harness to %s (continuing session %s).", bot.Harness, switched.ID)
				if prevHarness != "" {
					text = fmt.Sprintf("Switched harness from %s to %s (continuing session %s).", prevHarness, bot.Harness, switched.ID)
				}
				h.appendMessage(state.ChatMessage{
					BotID:     botID,
					SessionID: switched.ID,
					Role:      "system",
					From:      "system",
					Text:      text,
					Notice:    state.NewLocalizedNotice(state.NoticeHarnessSwitched, map[string]string{"from": prevHarness, "to": bot.Harness, "sessionId": switched.ID}),
				})
			}
		}
		st, _ = h.statusOne(botID)
	} else if modelChanged {
		h.cancelIdleCompactTimer(lane, "model_changed")
		lane.sessionGen.Add(1)
		if h.store != nil {
			_ = h.store.InvalidateActiveSessionModelContext(botID)
			if sess, ok := h.store.Get(botID); ok && sess.ID != "" {
				_ = h.store.SetPendingColdReason(botID, sess.ID, state.ColdReasonModelSwitched)
			}
		}
		st = h.buildBotStatus(snap)
	} else {
		if instructionsChanged {
			h.cancelIdleCompactTimer(lane, "instructions_updated")
			if h.store != nil {
				if sess, ok := h.store.Get(botID); ok && sess.ID != "" {
					_ = h.store.SetPendingColdReason(botID, sess.ID, state.ColdReasonInstructionsUpdated)
				}
			}
		}
		st = h.buildBotStatus(snap)
	}
	if harnessChanged || permChanged {
		h.CancelApprovalsByBot(botID)
		h.clearSessionAllow(botID)
	}
	h.broadcast(Event{Type: "bot_status", BotID: botID, Payload: st})
	h.syncSingleBotPortableMetaInMemoryAndPersistAsync(botID, func() {
		h.notifyLocalSyncChange("portable", "bot:"+botID)
	})
	return &st, nil
}
func (h *Hub) DeleteBot(botID string) error {
	return h.DeleteBotWithActor(botID, "admin")
}
func (h *Hub) statusOne(botID string) (BotStatus, error) {
	sts, err := h.Status(botID)
	if err != nil {
		return BotStatus{}, err
	}
	return sts[0], nil
}
func cloneSessionContextConfig(sc *config.SessionContextConfig) *config.SessionContextConfig {
	if sc == nil {
		return nil
	}
	if sc.AutoRotate == nil && len(sc.HarnessAutoRotate) == 0 && sc.RecentMessages == nil && sc.ShowContextStats == nil && sc.MinRotateTokens == 0 && sc.SeedMaxChars == 0 && sc.FallbackTTLSec == 0 && len(sc.HarnessDefaultTTLSec) == 0 && sc.ContextWindowTokens == 0 && sc.AutoCompactThresholdPct == 0 && strings.TrimSpace(sc.CompactionMode) == "" && sc.MinCompactGrowthTokens == 0 && sc.SoftCompactThresholdPct == 0 && sc.IdleCompactGraceSec == 0 && strings.TrimSpace(sc.UpdatedAt) == "" {
		return nil
	}
	cp := *sc
	cp.UpdatedAt = strings.TrimSpace(sc.UpdatedAt)
	cp.ClearContextWindow, cp.ClearHarnessDefaultTTL, cp.ClearHarnessAutoRotate = false, false, false
	if sc.AutoRotate != nil {
		v := *sc.AutoRotate
		cp.AutoRotate = &v
	}
	if len(sc.HarnessAutoRotate) > 0 {
		cloned := make(map[string]bool, len(sc.HarnessAutoRotate))
		for k, v := range sc.HarnessAutoRotate {
			cloned[k] = v
		}
		cp.HarnessAutoRotate = cloned
	}
	if sc.RecentMessages != nil {
		v := *sc.RecentMessages
		cp.RecentMessages = &v
	}
	if sc.ShowContextStats != nil {
		v := *sc.ShowContextStats
		cp.ShowContextStats = &v
	}
	if len(sc.HarnessDefaultTTLSec) > 0 {
		cloned := make(map[string]int, len(sc.HarnessDefaultTTLSec))
		for k, v := range sc.HarnessDefaultTTLSec {
			cloned[k] = v
		}
		cp.HarnessDefaultTTLSec = cloned
	}
	return &cp
}

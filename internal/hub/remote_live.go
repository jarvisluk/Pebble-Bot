package hub

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/state"
	"encoding/json"
	"log"
	"sort"
	"strings"
	"time"
)

const (
	remoteBotLiveTTL    = 15 * time.Second
	remoteTaskLiveTTL   = 30 * time.Second
	remoteSecretLiveTTL = 30 * time.Second
)

type RemoteBotLiveState struct {
	OriginHost    string               `json:"originHost"`
	BotID         string               `json:"botId"`
	Busy          bool                 `json:"busy"`
	Compacting    bool                 `json:"compacting,omitempty"`
	SupportsSteer bool                 `json:"supportsSteer,omitempty"`
	Queued        int64                `json:"queued,omitempty"`
	QueueHeld     bool                 `json:"queueHeld,omitempty"`
	QueuedItems   []state.QueuedItem   `json:"queuedItems,omitempty"`
	LiveTurn      *LiveTurnStatus      `json:"liveTurn,omitempty"`
	Session       *state.SessionRecord `json:"session,omitempty"`
	UpdatedAt     int64                `json:"updatedAt"`
}

func (s RemoteBotLiveState) IsActive() bool {
	return s.Busy || s.Compacting || s.Queued > 0 || s.QueueHeld || s.LiveTurn != nil
}

func (s RemoteBotLiveState) Clone() RemoteBotLiveState {
	cp := s
	if len(s.QueuedItems) > 0 {
		cp.QueuedItems = make([]state.QueuedItem, len(s.QueuedItems))
		copy(cp.QueuedItems, s.QueuedItems)
	}
	if s.LiveTurn != nil {
		cp.LiveTurn = s.LiveTurn.clone()
	}
	if s.Session != nil {
		sessCopy := *s.Session
		cp.Session = &sessCopy
	}
	return cp
}

func RemoteBotLiveStateFromStatus(originHost string, st BotStatus, nowMs int64) RemoteBotLiveState {
	out := RemoteBotLiveState{
		OriginHost:    strings.TrimSpace(originHost),
		BotID:         strings.TrimSpace(st.ID),
		Busy:          st.Busy,
		Compacting:    st.Compacting,
		SupportsSteer: st.SupportsSteer,
		Queued:        st.Queued,
		QueueHeld:     st.QueueHeld,
		UpdatedAt:     nowMs,
	}
	if len(st.QueuedItems) > 0 {
		out.QueuedItems = make([]state.QueuedItem, len(st.QueuedItems))
		copy(out.QueuedItems, st.QueuedItems)
	}
	if st.LiveTurn != nil {
		out.LiveTurn = st.LiveTurn.clone()
	}
	if st.Session != nil {
		sessCopy := *st.Session
		out.Session = &sessCopy
	}
	return out
}

type remoteLiveBotEntry struct {
	state        RemoteBotLiveState
	expiresAt    time.Time
	textBuf      []byte
	textDirty    bool
	interimBuf   []byte
	interimDirty bool
}

type remoteLiveTaskEntry struct {
	originHost    string
	task          state.BotTask
	expiresAt     time.Time
	liveTextBuf   []byte
	liveTextDirty bool
}

func appendCappedBytes(buf []byte, chunk string, maxBytes int) []byte {
	if chunk == "" || maxBytes <= 0 {
		return buf
	}
	if len(chunk) >= maxBytes {
		return append(buf[:0], chunk[len(chunk)-maxBytes:]...)
	}
	if overflow := len(buf) + len(chunk) - maxBytes; overflow > 0 {
		copy(buf, buf[overflow:])
		buf = buf[:len(buf)-overflow]
	}
	return append(buf, chunk...)
}

func (e *remoteLiveBotEntry) snapshotState() RemoteBotLiveState {
	cp := e.state.Clone()
	if cp.LiveTurn != nil {
		if e.textDirty {
			cp.LiveTurn.Text = string(e.textBuf)
		}
		if e.interimDirty {
			cp.LiveTurn.InterimText = string(e.interimBuf)
		}
	}
	return cp
}

func (e *remoteLiveBotEntry) materializeText() {
	if e.state.LiveTurn == nil {
		e.resetLiveTextBuffers()
		return
	}
	if e.textDirty {
		e.state.LiveTurn.Text = string(e.textBuf)
		e.textDirty = false
	}
	if e.interimDirty {
		e.state.LiveTurn.InterimText = string(e.interimBuf)
		e.interimDirty = false
	}
}

func (e *remoteLiveBotEntry) appendLiveText(chunk string) {
	if chunk == "" || e.state.LiveTurn == nil {
		return
	}
	if len(chunk) >= liveTextMaxBytes {
		e.textBuf = append(e.textBuf[:0], chunk[len(chunk)-liveTextMaxBytes:]...)
		e.textDirty = true
		return
	}
	if !e.textDirty && e.state.LiveTurn.Text != "" {
		e.textBuf = append(e.textBuf[:0], e.state.LiveTurn.Text...)
	}
	e.textBuf = appendCappedBytes(e.textBuf, chunk, liveTextMaxBytes)
	e.textDirty = true
}

func (e *remoteLiveBotEntry) appendInterimText(chunk string) {
	if chunk == "" || e.state.LiveTurn == nil {
		return
	}
	if len(chunk) >= liveInterimMaxBytes {
		e.interimBuf = append(e.interimBuf[:0], chunk[len(chunk)-liveInterimMaxBytes:]...)
		e.interimDirty = true
		return
	}
	if !e.interimDirty && e.state.LiveTurn.InterimText != "" {
		e.interimBuf = append(e.interimBuf[:0], e.state.LiveTurn.InterimText...)
	}
	e.interimBuf = appendCappedBytes(e.interimBuf, chunk, liveInterimMaxBytes)
	e.interimDirty = true
}

func (e *remoteLiveBotEntry) resetLiveTextBuffers() {
	e.textDirty = false
	e.interimDirty = false
	e.textBuf = e.textBuf[:0]
	e.interimBuf = e.interimBuf[:0]
}

func (e *remoteLiveBotEntry) clearInterimBuffer() {
	e.interimDirty = false
	e.interimBuf = e.interimBuf[:0]
}

func (e *remoteLiveTaskEntry) appendLiveText(chunk string) {
	if chunk == "" {
		return
	}
	if len(chunk) >= liveTextMaxBytes {
		e.liveTextBuf = append(e.liveTextBuf[:0], chunk[len(chunk)-liveTextMaxBytes:]...)
		e.liveTextDirty = true
		return
	}
	if !e.liveTextDirty && e.task.LiveText != "" {
		e.liveTextBuf = append(e.liveTextBuf[:0], e.task.LiveText...)
	}
	e.liveTextBuf = appendCappedBytes(e.liveTextBuf, chunk, liveTextMaxBytes)
	e.liveTextDirty = true
}

type remoteLiveSecretsEntry struct {
	items     []PendingSecretRequest
	expiresAt time.Time
}

type remoteLiveQuestionsEntry struct {
	items     []PendingQuestion
	expiresAt time.Time
}

type remoteLiveApprovalsEntry struct {
	items     []PendingApproval
	expiresAt time.Time
}

type remoteLiveTakeoversEntry struct {
	items     []desktop.TakeoverRequest
	expiresAt time.Time
}

func IsCrossNodeLiveEvent(eventType string) bool {
	switch eventType {
	case "bot_status",
		"tool_use",
		"turn_chunk",
		"turn_plan",
		"turn_steered",
		"task_created",
		"task_updated",
		"task_completed",
		"task_chunk",
		"task_tool_use",
		"task_event",
		"routine_run",
		"secret_requests",
		"questions",
		"approvals",
		"takeover",
		"wakeup_stopped":
		return true
	default:
		return false
	}
}

func isActiveTaskStatus(status string) bool {
	switch strings.TrimSpace(status) {
	case "", state.TaskStatusCompleted, state.TaskStatusFailed, state.TaskStatusCancelled:
		return false
	default:
		return true
	}
}

func (h *Hub) SetOnLocalLiveEvent(fn func(evt Event)) {
	if h == nil {
		return
	}
	h.syncHookMu.Lock()
	h.onLocalLiveEvent = fn
	h.syncHookMu.Unlock()
}

func (h *Hub) notifyLocalLiveEvent(evt Event) {
	if h == nil || !IsCrossNodeLiveEvent(evt.Type) {
		return
	}
	h.syncHookMu.RLock()
	fn := h.onLocalLiveEvent
	h.syncHookMu.RUnlock()
	if fn != nil {
		fn(evt)
	}
}

func (h *Hub) isLocalBotActive(botID string) bool {
	if h == nil || botID == "" {
		return false
	}
	h.lanesMu.RLock()
	lane := h.lanes[botID]
	h.lanesMu.RUnlock()
	if lane == nil {
		return false
	}
	return lane.busy.Load() || lane.compacting.Load() || lane.queued.Load() > 0 || lane.queueHeld.Load() || lane.liveTurnSnapshot() != nil
}

func (h *Hub) ClearRemoteLiveBot(botID string) {
	if h == nil || botID == "" {
		return
	}
	h.remoteLiveMu.Lock()
	delete(h.remoteLiveBots, botID)
	h.remoteLiveBotCount.Store(int32(len(h.remoteLiveBots)))
	h.remoteLiveMu.Unlock()
}

func (h *Hub) lookupRemoteBotLive(botID string) (RemoteBotLiveState, bool) {
	if h == nil || botID == "" || h.remoteLiveBotCount.Load() == 0 {
		return RemoteBotLiveState{}, false
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	entry := h.remoteLiveBots[botID]
	if entry == nil || !entry.state.IsActive() || now.After(entry.expiresAt) {
		h.remoteLiveMu.RUnlock()
		return RemoteBotLiveState{}, false
	}
	cp := entry.snapshotState()
	h.remoteLiveMu.RUnlock()
	return cp, true
}

func (h *Hub) SnapshotActiveLocalLiveStates() []RemoteBotLiveState {
	if h == nil {
		return nil
	}
	nowMs := h.now().UnixMilli()
	origin := h.HostID()
	h.lanesMu.RLock()
	var out []RemoteBotLiveState
	for _, id := range h.order {
		lane := h.lanes[id]
		if lane == nil {
			continue
		}
		busy := lane.busy.Load()
		compacting := lane.compacting.Load()
		queueHeld := lane.queueHeld.Load()
		queuedItems := lane.snapshotQueuedItems()
		live := lane.liveTurnSnapshot()
		if !busy && !compacting && len(queuedItems) == 0 && !queueHeld && live == nil {
			continue
		}
		out = append(out, RemoteBotLiveState{
			OriginHost:    origin,
			BotID:         lane.bot.ID,
			Busy:          busy,
			Compacting:    compacting,
			SupportsSteer: h.botSupportsSteer(lane.bot),
			Queued:        int64(len(queuedItems)),
			QueueHeld:     queueHeld,
			QueuedItems:   queuedItems,
			LiveTurn:      live,
			UpdatedAt:     nowMs,
		})
	}
	h.lanesMu.RUnlock()
	return out
}

func (h *Hub) SnapshotActiveLocalLiveTasks() []state.BotTask {
	if h == nil || h.store == nil {
		return nil
	}
	h.tasksMu.Lock()
	ids := make([]string, 0, len(h.tasks))
	for id, st := range h.tasks {
		if st != nil && st.run != nil {
			ids = append(ids, id)
		}
	}
	h.tasksMu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	out := make([]state.BotTask, 0, len(ids))
	for _, id := range ids {
		t, ok, err := h.store.GetBotTask(id)
		if err != nil || !ok || !isActiveTaskStatus(t.Status) {
			continue
		}
		h.hydrateTaskLiveState(&t)
		if t.Placement == nil {
			h.HydrateTaskPlacement(&t)
		}
		out = append(out, t)
	}
	return out
}

func remoteSessionSnapshotEqual(a, b *state.SessionRecord) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	if a == nil {
		return true
	}
	return a.ID == b.ID &&
		a.SessionID == b.SessionID &&
		a.TurnCount == b.TurnCount &&
		a.LastContextTokens == b.LastContextTokens &&
		a.LastContextWindowTokens == b.LastContextWindowTokens &&
		a.ContextWindowTokens == b.ContextWindowTokens &&
		a.LastCacheTouchAt == b.LastCacheTouchAt &&
		a.EffectiveTTLSec == b.EffectiveTTLSec &&
		a.EffectiveTTLSource == b.EffectiveTTLSource
}

func remoteLiveStatesEquivalent(a, b RemoteBotLiveState) bool {
	if a.OriginHost != b.OriginHost ||
		a.BotID != b.BotID ||
		a.Busy != b.Busy ||
		a.Compacting != b.Compacting ||
		a.SupportsSteer != b.SupportsSteer ||
		a.Queued != b.Queued ||
		a.QueueHeld != b.QueueHeld ||
		len(a.QueuedItems) != len(b.QueuedItems) ||
		!remoteSessionSnapshotEqual(a.Session, b.Session) {
		return false
	}
	for i := range a.QueuedItems {
		if a.QueuedItems[i].ID != b.QueuedItems[i].ID || a.QueuedItems[i].Text != b.QueuedItems[i].Text {
			return false
		}
	}
	if (a.LiveTurn == nil) != (b.LiveTurn == nil) {
		return false
	}
	if a.LiveTurn == nil {
		return true
	}
	la, lb := a.LiveTurn, b.LiveTurn
	if la.TurnID != lb.TurnID ||
		la.SessionID != lb.SessionID ||
		la.Turn != lb.Turn ||
		la.ToolCount != lb.ToolCount ||
		la.LastTool != lb.LastTool ||
		la.SegmentSeq != lb.SegmentSeq ||
		la.InterimKind != lb.InterimKind ||
		la.InterimText != lb.InterimText ||
		la.ContextTokens != lb.ContextTokens ||
		la.ContextWindowTokens != lb.ContextWindowTokens ||
		len(la.Text) != len(lb.Text) ||
		len(la.Steps) != len(lb.Steps) ||
		len(la.Segments) != len(lb.Segments) {
		return false
	}
	if (la.Plan == nil) != (lb.Plan == nil) {
		return false
	}
	if la.Plan != nil && *la.Plan != *lb.Plan {
		return false
	}
	return true
}

func (h *Hub) ApplyRemoteLiveBotState(incoming RemoteBotLiveState) {
	h.applyRemoteLiveBotState(incoming, false)
}

func (h *Hub) applyRemoteLiveBotState(incoming RemoteBotLiveState, quietIfUnchanged bool) {
	if h == nil {
		return
	}
	origin := strings.TrimSpace(incoming.OriginHost)
	botID := strings.TrimSpace(incoming.BotID)
	if origin == "" || botID == "" || strings.EqualFold(origin, h.HostID()) {
		return
	}
	if _, ok := h.GetBot(botID); !ok {
		return
	}
	if h.isLocalBotActive(botID) {
		if !incoming.IsActive() {
			h.remoteLiveMu.Lock()
			if cur := h.remoteLiveBots[botID]; cur != nil && strings.EqualFold(cur.state.OriginHost, origin) {
				delete(h.remoteLiveBots, botID)
				h.remoteLiveBotCount.Store(int32(len(h.remoteLiveBots)))
			}
			h.remoteLiveMu.Unlock()
		}
		return
	}

	now := h.now()
	incoming.OriginHost = origin
	incoming.BotID = botID
	if incoming.UpdatedAt <= 0 {
		incoming.UpdatedAt = now.UnixMilli()
	}

	shouldBroadcast := false
	h.remoteLiveMu.Lock()
	if h.remoteLiveBots == nil {
		h.remoteLiveBots = make(map[string]*remoteLiveBotEntry)
	}
	cur := h.remoteLiveBots[botID]
	if incoming.IsActive() {
		if cur != nil && strings.EqualFold(cur.state.OriginHost, origin) && cur.state.IsActive() && incoming.UpdatedAt < cur.state.UpdatedAt {
			cur.expiresAt = now.Add(remoteBotLiveTTL)
			h.remoteLiveMu.Unlock()
			return
		}
		next := incoming.Clone()
		if cur != nil && strings.EqualFold(cur.state.OriginHost, origin) && cur.state.LiveTurn != nil {
			cur.materializeText()
			if next.LiveTurn == nil && next.Busy && !next.Compacting {
				next.LiveTurn = cur.state.LiveTurn.clone()
			} else if next.LiveTurn != nil && cur.state.LiveTurn.TurnID != "" && cur.state.LiveTurn.TurnID == next.LiveTurn.TurnID {
				mergeLiveTurnMonotonic(next.LiveTurn, cur.state.LiveTurn)
			}
		} else if cur != nil {
			cur.materializeText()
		}
		changed := cur == nil || !remoteLiveStatesEquivalent(cur.state, next)
		h.remoteLiveBots[botID] = &remoteLiveBotEntry{
			state:     next,
			expiresAt: now.Add(remoteBotLiveTTL),
		}
		h.remoteLiveBotCount.Store(int32(len(h.remoteLiveBots)))
		shouldBroadcast = !quietIfUnchanged || changed
	} else {
		if cur != nil && strings.EqualFold(cur.state.OriginHost, origin) {
			delete(h.remoteLiveBots, botID)
			h.remoteLiveBotCount.Store(int32(len(h.remoteLiveBots)))
			shouldBroadcast = true
		}
	}
	h.remoteLiveMu.Unlock()

	if shouldBroadcast {
		if st, err := h.statusOne(botID); err == nil {
			h.BroadcastLocalSSE("bot_status", botID, st)
		}
	}
}

func mergeLiveTurnMonotonic(dst, prev *LiveTurnStatus) {
	if dst == nil || prev == nil {
		return
	}
	if len(dst.Steps) < len(prev.Steps) {
		dst.Steps = append([]LiveTurnStep(nil), prev.Steps...)
	}
	if dst.ToolCount < prev.ToolCount {
		dst.ToolCount = prev.ToolCount
		if len(prev.Tools) > len(dst.Tools) {
			dst.Tools = append([]string(nil), prev.Tools...)
		}
		if dst.LastTool == "" {
			dst.LastTool = prev.LastTool
		}
	}
	if len(dst.Text) < len(prev.Text) {
		dst.Text = prev.Text
	}
	if len(dst.Segments) < len(prev.Segments) {
		dst.Segments = mergeLiveSegments(prev.Segments, dst.Segments)
	}
	if dst.SegmentSeq < prev.SegmentSeq {
		dst.SegmentSeq = prev.SegmentSeq
		dst.InterimKind = prev.InterimKind
		dst.InterimText = prev.InterimText
	}
	if dst.Plan == nil && prev.Plan != nil {
		p := *prev.Plan
		dst.Plan = &p
	}
	if dst.ContextTokens == 0 && prev.ContextTokens > 0 {
		dst.ContextTokens = prev.ContextTokens
	}
	if dst.ContextWindowTokens == 0 && prev.ContextWindowTokens > 0 {
		dst.ContextWindowTokens = prev.ContextWindowTokens
	}
	if dst.AfterMessageID == "" && prev.AfterMessageID != "" {
		dst.AfterMessageID = prev.AfterMessageID
	}
}

func mergeLiveSegments(existing, incoming []LiveTurnSegment) []LiveTurnSegment {
	if len(incoming) == 0 {
		return existing
	}
	if len(existing) == 0 {
		cp := append([]LiveTurnSegment(nil), incoming...)
		if len(cp) > liveSegmentsMax {
			cp = cp[len(cp)-liveSegmentsMax:]
		}
		return cp
	}
	bySeq := make(map[int64]LiveTurnSegment, len(existing)+len(incoming))
	for _, s := range existing {
		bySeq[s.Seq] = s
	}
	for _, s := range incoming {
		bySeq[s.Seq] = s
	}
	merged := make([]LiveTurnSegment, 0, len(bySeq))
	for _, s := range bySeq {
		merged = append(merged, s)
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Seq < merged[j].Seq })
	if len(merged) > liveSegmentsMax {
		merged = merged[len(merged)-liveSegmentsMax:]
	}
	return merged
}

func (h *Hub) ReconcileRemoteLiveHost(originHost string, activeBots []RemoteBotLiveState, activeTasks []state.BotTask) {
	if h == nil {
		return
	}
	origin := strings.TrimSpace(originHost)
	if origin == "" || strings.EqualFold(origin, h.HostID()) {
		return
	}
	seenBots := make(map[string]bool, len(activeBots))
	for _, st := range activeBots {
		st.OriginHost = origin
		if st.BotID == "" || !st.IsActive() {
			continue
		}
		seenBots[st.BotID] = true
		h.applyRemoteLiveBotState(st, true)
	}

	var clearedBots []string
	h.remoteLiveMu.Lock()
	for botID, entry := range h.remoteLiveBots {
		if entry != nil && strings.EqualFold(entry.state.OriginHost, origin) && !seenBots[botID] {
			delete(h.remoteLiveBots, botID)
			clearedBots = append(clearedBots, botID)
		}
	}
	h.remoteLiveBotCount.Store(int32(len(h.remoteLiveBots)))
	seenTasks := make(map[string]bool, len(activeTasks))
	now := h.now()
	if len(activeTasks) > 0 && h.remoteLiveTasks == nil {
		h.remoteLiveTasks = make(map[string]*remoteLiveTaskEntry)
	}
	for _, task := range activeTasks {
		if task.ID == "" || !isActiveTaskStatus(task.Status) {
			continue
		}
		seenTasks[task.ID] = true
		h.remoteLiveTasks[task.ID] = &remoteLiveTaskEntry{
			originHost: origin,
			task:       task,
			expiresAt:  now.Add(remoteTaskLiveTTL),
		}
	}
	for taskID, entry := range h.remoteLiveTasks {
		if entry != nil && strings.EqualFold(entry.originHost, origin) && !seenTasks[taskID] {
			delete(h.remoteLiveTasks, taskID)
		}
	}
	h.remoteLiveMu.Unlock()

	for _, botID := range clearedBots {
		if st, err := h.statusOne(botID); err == nil {
			h.BroadcastLocalSSE("bot_status", botID, st)
		}
	}
}

func (h *Hub) ReapExpiredRemoteLiveStates() int {
	if h == nil {
		return 0
	}
	now := h.now()
	var expiredBots []string
	reaped := 0
	h.remoteLiveMu.Lock()
	for botID, entry := range h.remoteLiveBots {
		if entry == nil || now.After(entry.expiresAt) {
			delete(h.remoteLiveBots, botID)
			expiredBots = append(expiredBots, botID)
			reaped++
		}
	}
	h.remoteLiveBotCount.Store(int32(len(h.remoteLiveBots)))
	for taskID, entry := range h.remoteLiveTasks {
		if entry == nil || now.After(entry.expiresAt) {
			delete(h.remoteLiveTasks, taskID)
			reaped++
		}
	}
	secretsChanged := false
	for origin, entry := range h.remoteLiveSecrets {
		if entry == nil || now.After(entry.expiresAt) {
			delete(h.remoteLiveSecrets, origin)
			secretsChanged = true
			reaped++
		}
	}
	questionsChanged := false
	for origin, entry := range h.remoteLiveQuestions {
		if entry == nil || now.After(entry.expiresAt) {
			delete(h.remoteLiveQuestions, origin)
			questionsChanged = true
			reaped++
		}
	}
	approvalsChanged := false
	for origin, entry := range h.remoteLiveApprovals {
		if entry == nil || now.After(entry.expiresAt) {
			delete(h.remoteLiveApprovals, origin)
			approvalsChanged = true
			reaped++
		}
	}
	takeoversChanged := false
	for origin, entry := range h.remoteLiveTakeovers {
		if entry == nil || now.After(entry.expiresAt) {
			delete(h.remoteLiveTakeovers, origin)
			takeoversChanged = true
			reaped++
		}
	}
	h.remoteLiveMu.Unlock()

	for _, botID := range expiredBots {
		if h.isLocalBotActive(botID) {
			continue
		}
		if st, err := h.statusOne(botID); err == nil {
			h.BroadcastLocalSSE("bot_status", botID, st)
		}
	}
	if secretsChanged {
		h.broadcastMergedSecretsLocal()
	}
	if questionsChanged {
		h.broadcastMergedQuestionsLocal()
	}
	if approvalsChanged {
		h.broadcastMergedApprovalsLocal()
	}
	if takeoversChanged {
		h.broadcastMergedTakeoversLocal()
	}
	return reaped
}

func (h *Hub) HasRemoteLiveStates() bool {
	if h == nil {
		return false
	}
	h.remoteLiveMu.RLock()
	n := len(h.remoteLiveBots) + len(h.remoteLiveTasks) + len(h.remoteLiveSecrets) + len(h.remoteLiveQuestions) + len(h.remoteLiveApprovals) + len(h.remoteLiveTakeovers)
	h.remoteLiveMu.RUnlock()
	return n > 0
}

func (h *Hub) ApplyRemoteLiveEvent(originHost, eventType, botID string, rawPayload json.RawMessage) {
	if h == nil {
		return
	}
	origin := strings.TrimSpace(originHost)
	eventType = strings.TrimSpace(eventType)
	if origin == "" || eventType == "" || strings.EqualFold(origin, h.HostID()) {
		return
	}

	switch eventType {
	case "bot_status":
		var decoded struct {
			RemoteBotLiveState
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawPayload, &decoded); err != nil {
			return
		}
		st := decoded.RemoteBotLiveState
		if st.BotID == "" {
			st.BotID = decoded.ID
		}
		if st.BotID == "" {
			st.BotID = botID
		}
		st.OriginHost = origin
		h.ApplyRemoteLiveBotState(st)

	case "tool_use":
		h.applyRemoteToolUse(origin, botID, rawPayload)

	case "turn_chunk":
		h.applyRemoteTurnChunk(origin, botID, rawPayload)

	case "turn_plan":
		h.applyRemoteTurnPlan(origin, botID, rawPayload)

	case "turn_steered":
		bid := strings.TrimSpace(botID)
		if bid == "" || h.isLocalBotActive(bid) {
			return
		}
		if _, ok := h.GetBot(bid); !ok {
			return
		}
		h.touchRemoteBotLiveTTL(bid, origin)
		h.BroadcastLocalSSE(eventType, bid, rawPayload)

	case "task_created", "task_updated", "task_completed":
		var task state.BotTask
		if err := json.Unmarshal(rawPayload, &task); err != nil {
			return
		}
		bid := strings.TrimSpace(botID)
		if bid == "" {
			bid = strings.TrimSpace(task.BotID)
		}
		if task.ID != "" {
			now := h.now()
			h.remoteLiveMu.Lock()
			if eventType == "task_completed" || !isActiveTaskStatus(task.Status) {
				delete(h.remoteLiveTasks, task.ID)
			} else {
				if h.remoteLiveTasks == nil {
					h.remoteLiveTasks = make(map[string]*remoteLiveTaskEntry)
				}
				h.remoteLiveTasks[task.ID] = &remoteLiveTaskEntry{
					originHost: origin,
					task:       task,
					expiresAt:  now.Add(remoteTaskLiveTTL),
				}
			}
			h.remoteLiveMu.Unlock()
		}
		h.BroadcastLocalSSE(eventType, bid, rawPayload)

	case "task_chunk", "task_tool_use", "task_event", "routine_run":
		var meta struct {
			TaskID string   `json:"taskId"`
			BotID  string   `json:"botId"`
			Chunk  string   `json:"chunk"`
			Tools  []string `json:"tools"`
		}
		_ = json.Unmarshal(rawPayload, &meta)
		bid := strings.TrimSpace(botID)
		if bid == "" {
			bid = strings.TrimSpace(meta.BotID)
		}
		if meta.TaskID != "" {
			now := h.now()
			h.remoteLiveMu.Lock()
			if entry := h.remoteLiveTasks[meta.TaskID]; entry != nil && strings.EqualFold(entry.originHost, origin) {
				entry.expiresAt = now.Add(remoteTaskLiveTTL)
				if eventType == "task_chunk" && meta.Chunk != "" {
					entry.appendLiveText(meta.Chunk)
				} else if eventType == "task_tool_use" && len(meta.Tools) > 0 {
					entry.task.Tools = append([]string(nil), meta.Tools...)
				}
			}
			h.remoteLiveMu.Unlock()
		}
		h.BroadcastLocalSSE(eventType, bid, rawPayload)

	case "secret_requests":
		h.applyRemoteSecretRequests(origin, rawPayload)

	case "questions":
		h.applyRemoteQuestions(origin, rawPayload)

	case "approvals":
		h.applyRemoteApprovals(origin, rawPayload)

	case "takeover":
		h.applyRemoteTakeovers(origin, rawPayload)

	case "wakeup_stopped":
		var p struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawPayload, &p); err != nil {
			log.Printf("[remote-live] invalid wakeup_stopped payload from origin=%s: %v", origin, err)
			return
		}
		if id := strings.TrimSpace(p.ID); id != "" {
			h.stopWakeupTimer(id)
		}
	}
}

func pendingSecretListsEquivalent(a, b []PendingSecretRequest) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].BotID != b[i].BotID ||
			a[i].Label != b[i].Label ||
			a[i].ExpiresAt != b[i].ExpiresAt ||
			a[i].OriginHost != b[i].OriginHost ||
			len(a[i].ProviderMatches) != len(b[i].ProviderMatches) {
			return false
		}
	}
	return true
}

func (h *Hub) ApplyRemoteSecrets(originHost string, items []PendingSecretRequest) {
	if h == nil {
		return
	}
	origin := strings.TrimSpace(originHost)
	if origin == "" || strings.EqualFold(origin, h.HostID()) {
		return
	}
	clean := make([]PendingSecretRequest, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.ID) == "" || strings.TrimSpace(it.BotID) == "" {
			continue
		}
		if strings.TrimSpace(it.OriginHost) == "" {
			it.OriginHost = origin
		}
		clean = append(clean, it)
	}
	now := h.now()
	changed := false
	h.remoteLiveMu.Lock()
	if len(clean) == 0 {
		if _, existed := h.remoteLiveSecrets[origin]; existed {
			delete(h.remoteLiveSecrets, origin)
			changed = true
		}
	} else {
		if h.remoteLiveSecrets == nil {
			h.remoteLiveSecrets = make(map[string]*remoteLiveSecretsEntry)
		}
		prev := h.remoteLiveSecrets[origin]
		changed = prev == nil || !pendingSecretListsEquivalent(prev.items, clean)
		h.remoteLiveSecrets[origin] = &remoteLiveSecretsEntry{
			items:     clean,
			expiresAt: now.Add(remoteSecretLiveTTL),
		}
	}
	h.remoteLiveMu.Unlock()
	if changed {
		h.broadcastMergedSecretsLocal()
	}
}

func (h *Hub) applyRemoteSecretRequests(origin string, rawPayload json.RawMessage) {
	var p struct {
		Items []PendingSecretRequest `json:"items"`
	}
	if err := json.Unmarshal(rawPayload, &p); err != nil {
		log.Printf("[remote-live] invalid secret_requests payload from origin=%s: %v", origin, err)
		return
	}
	h.ApplyRemoteSecrets(origin, p.Items)
}

func (h *Hub) LookupRemoteSecretOrigin(secretID string) (string, bool) {
	if h == nil {
		return "", false
	}
	secretID = strings.TrimSpace(secretID)
	if secretID == "" {
		return "", false
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	defer h.remoteLiveMu.RUnlock()
	for origin, entry := range h.remoteLiveSecrets {
		if entry == nil || now.After(entry.expiresAt) {
			continue
		}
		for _, it := range entry.items {
			if it.ID == secretID {
				if oh := strings.TrimSpace(it.OriginHost); oh != "" {
					return oh, true
				}
				return origin, true
			}
		}
	}
	return "", false
}

func (h *Hub) RemoveRemoteSecret(secretID string) bool {
	if h == nil {
		return false
	}
	secretID = strings.TrimSpace(secretID)
	if secretID == "" {
		return false
	}
	removed := false
	h.remoteLiveMu.Lock()
	for origin, entry := range h.remoteLiveSecrets {
		if entry == nil {
			continue
		}
		idx := -1
		for i, it := range entry.items {
			if it.ID == secretID {
				idx = i
				break
			}
		}
		if idx < 0 {
			continue
		}
		removed = true
		if len(entry.items) == 1 {
			delete(h.remoteLiveSecrets, origin)
		} else {
			next := make([]PendingSecretRequest, 0, len(entry.items)-1)
			next = append(next, entry.items[:idx]...)
			next = append(next, entry.items[idx+1:]...)
			entry.items = next
		}
		break
	}
	h.remoteLiveMu.Unlock()
	if removed {
		h.broadcastMergedSecretsLocal()
	}
	return removed
}

func (h *Hub) mergeRemoteSecrets(localItems []PendingSecretRequest, botID string) []PendingSecretRequest {
	if h == nil {
		if localItems == nil {
			return []PendingSecretRequest{}
		}
		return localItems
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	if len(h.remoteLiveSecrets) == 0 {
		h.remoteLiveMu.RUnlock()
		if localItems == nil {
			return []PendingSecretRequest{}
		}
		return localItems
	}
	seen := make(map[string]bool, len(localItems))
	merged := make([]PendingSecretRequest, 0, len(localItems))
	for _, it := range localItems {
		seen[it.ID] = true
		merged = append(merged, it)
	}
	added := false
	for _, entry := range h.remoteLiveSecrets {
		if entry == nil || now.After(entry.expiresAt) {
			continue
		}
		for _, it := range entry.items {
			if botID != "" && it.BotID != botID {
				continue
			}
			if seen[it.ID] {
				continue
			}
			seen[it.ID] = true
			merged = append(merged, it)
			added = true
		}
	}
	h.remoteLiveMu.RUnlock()
	if added && len(merged) > 1 {
		sort.Slice(merged, func(i, j int) bool {
			if merged[i].CreatedAt != merged[j].CreatedAt {
				return merged[i].CreatedAt < merged[j].CreatedAt
			}
			return merged[i].ID < merged[j].ID
		})
	}
	return merged
}

func (h *Hub) broadcastMergedSecretsLocal() {
	if h == nil {
		return
	}
	h.secretsMu.Lock()
	localItems := h.listSecretsLocked("")
	h.secretsMu.Unlock()
	merged := h.mergeRemoteSecrets(localItems, "")
	h.BroadcastLocalSSE("secret_requests", "", map[string]any{"items": merged})
}

func pendingQuestionListsEquivalent(a, b []PendingQuestion) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].BotID != b[i].BotID ||
			a[i].TaskID != b[i].TaskID ||
			a[i].Title != b[i].Title ||
			len(a[i].Fields) != len(b[i].Fields) {
			return false
		}
	}
	return true
}

func (h *Hub) ApplyRemoteQuestions(originHost string, items []PendingQuestion) {
	if h == nil {
		return
	}
	origin := strings.TrimSpace(originHost)
	if origin == "" || strings.EqualFold(origin, h.HostID()) {
		return
	}
	clean := make([]PendingQuestion, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.ID) == "" || strings.TrimSpace(it.BotID) == "" {
			continue
		}
		clean = append(clean, it)
	}
	now := h.now()
	changed := false
	h.remoteLiveMu.Lock()
	if len(clean) == 0 {
		if _, existed := h.remoteLiveQuestions[origin]; existed {
			delete(h.remoteLiveQuestions, origin)
			changed = true
		}
	} else {
		if h.remoteLiveQuestions == nil {
			h.remoteLiveQuestions = make(map[string]*remoteLiveQuestionsEntry)
		}
		prev := h.remoteLiveQuestions[origin]
		changed = prev == nil || !pendingQuestionListsEquivalent(prev.items, clean)
		h.remoteLiveQuestions[origin] = &remoteLiveQuestionsEntry{
			items:     clean,
			expiresAt: now.Add(remoteSecretLiveTTL),
		}
	}
	h.remoteLiveMu.Unlock()
	if changed {
		h.broadcastMergedQuestionsLocal()
	}
}

func (h *Hub) applyRemoteQuestions(origin string, rawPayload json.RawMessage) {
	var p struct {
		Items []PendingQuestion `json:"items"`
	}
	if err := json.Unmarshal(rawPayload, &p); err != nil {
		return
	}
	h.ApplyRemoteQuestions(origin, p.Items)
}

func (h *Hub) LookupRemoteQuestionOrigin(questionID string) (string, bool) {
	if h == nil {
		return "", false
	}
	questionID = strings.TrimSpace(questionID)
	if questionID == "" {
		return "", false
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	defer h.remoteLiveMu.RUnlock()
	for origin, entry := range h.remoteLiveQuestions {
		if entry == nil || now.After(entry.expiresAt) {
			continue
		}
		for _, it := range entry.items {
			if it.ID == questionID {
				return origin, true
			}
		}
	}
	return "", false
}

func (h *Hub) RemoveRemoteQuestion(questionID string) bool {
	if h == nil {
		return false
	}
	questionID = strings.TrimSpace(questionID)
	if questionID == "" {
		return false
	}
	removed := false
	h.remoteLiveMu.Lock()
	for origin, entry := range h.remoteLiveQuestions {
		if entry == nil {
			continue
		}
		idx := -1
		for i, it := range entry.items {
			if it.ID == questionID {
				idx = i
				break
			}
		}
		if idx < 0 {
			continue
		}
		removed = true
		if len(entry.items) == 1 {
			delete(h.remoteLiveQuestions, origin)
		} else {
			next := make([]PendingQuestion, 0, len(entry.items)-1)
			next = append(next, entry.items[:idx]...)
			next = append(next, entry.items[idx+1:]...)
			entry.items = next
		}
		break
	}
	h.remoteLiveMu.Unlock()
	if removed {
		h.broadcastMergedQuestionsLocal()
	}
	return removed
}

func (h *Hub) mergeRemoteQuestions(localItems []PendingQuestion, botID string) []PendingQuestion {
	if h == nil {
		if localItems == nil {
			return []PendingQuestion{}
		}
		return localItems
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	if len(h.remoteLiveQuestions) == 0 {
		h.remoteLiveMu.RUnlock()
		if localItems == nil {
			return []PendingQuestion{}
		}
		return localItems
	}
	seen := make(map[string]bool, len(localItems))
	merged := make([]PendingQuestion, 0, len(localItems))
	for _, it := range localItems {
		seen[it.ID] = true
		merged = append(merged, it)
	}
	added := false
	for _, entry := range h.remoteLiveQuestions {
		if entry == nil || now.After(entry.expiresAt) {
			continue
		}
		for _, it := range entry.items {
			if botID != "" && it.BotID != botID {
				continue
			}
			if seen[it.ID] {
				continue
			}
			seen[it.ID] = true
			merged = append(merged, it)
			added = true
		}
	}
	h.remoteLiveMu.RUnlock()
	if added && len(merged) > 1 {
		sort.Slice(merged, func(i, j int) bool {
			if merged[i].CreatedAt != merged[j].CreatedAt {
				return merged[i].CreatedAt < merged[j].CreatedAt
			}
			return merged[i].ID < merged[j].ID
		})
	}
	return merged
}

func (h *Hub) broadcastMergedQuestionsLocal() {
	if h == nil {
		return
	}
	h.questionsMu.Lock()
	localItems := h.listQuestionsLocked("")
	h.questionsMu.Unlock()
	merged := h.mergeRemoteQuestions(localItems, "")
	h.BroadcastLocalSSE("questions", "", map[string]any{"items": merged})
}

func pendingApprovalListsEquivalent(a, b []PendingApproval) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].BotID != b[i].BotID ||
			a[i].TaskID != b[i].TaskID ||
			a[i].ToolName != b[i].ToolName ||
			a[i].Title != b[i].Title ||
			len(a[i].Options) != len(b[i].Options) {
			return false
		}
	}
	return true
}

func (h *Hub) ApplyRemoteApprovals(originHost string, items []PendingApproval) {
	if h == nil {
		return
	}
	origin := strings.TrimSpace(originHost)
	if origin == "" || strings.EqualFold(origin, h.HostID()) {
		return
	}
	clean := make([]PendingApproval, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.ID) == "" || strings.TrimSpace(it.BotID) == "" {
			continue
		}
		clean = append(clean, it)
	}
	now := h.now()
	changed := false
	h.remoteLiveMu.Lock()
	if len(clean) == 0 {
		if _, existed := h.remoteLiveApprovals[origin]; existed {
			delete(h.remoteLiveApprovals, origin)
			changed = true
		}
	} else {
		if h.remoteLiveApprovals == nil {
			h.remoteLiveApprovals = make(map[string]*remoteLiveApprovalsEntry)
		}
		prev := h.remoteLiveApprovals[origin]
		changed = prev == nil || !pendingApprovalListsEquivalent(prev.items, clean)
		h.remoteLiveApprovals[origin] = &remoteLiveApprovalsEntry{
			items:     clean,
			expiresAt: now.Add(remoteSecretLiveTTL),
		}
	}
	h.remoteLiveMu.Unlock()
	if changed {
		h.broadcastMergedApprovalsLocal()
	}
}

func (h *Hub) applyRemoteApprovals(origin string, rawPayload json.RawMessage) {
	var p struct {
		Items []PendingApproval `json:"items"`
	}
	if err := json.Unmarshal(rawPayload, &p); err != nil {
		return
	}
	h.ApplyRemoteApprovals(origin, p.Items)
}

func (h *Hub) LookupRemoteApprovalOrigin(approvalID string) (string, bool) {
	if h == nil {
		return "", false
	}
	approvalID = strings.TrimSpace(approvalID)
	if approvalID == "" {
		return "", false
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	defer h.remoteLiveMu.RUnlock()
	for origin, entry := range h.remoteLiveApprovals {
		if entry == nil || now.After(entry.expiresAt) {
			continue
		}
		for _, it := range entry.items {
			if it.ID == approvalID {
				return origin, true
			}
		}
	}
	return "", false
}

func (h *Hub) RemoveRemoteApproval(approvalID string) bool {
	if h == nil {
		return false
	}
	approvalID = strings.TrimSpace(approvalID)
	if approvalID == "" {
		return false
	}
	removed := false
	h.remoteLiveMu.Lock()
	for origin, entry := range h.remoteLiveApprovals {
		if entry == nil {
			continue
		}
		idx := -1
		for i, it := range entry.items {
			if it.ID == approvalID {
				idx = i
				break
			}
		}
		if idx < 0 {
			continue
		}
		removed = true
		if len(entry.items) == 1 {
			delete(h.remoteLiveApprovals, origin)
		} else {
			next := make([]PendingApproval, 0, len(entry.items)-1)
			next = append(next, entry.items[:idx]...)
			next = append(next, entry.items[idx+1:]...)
			entry.items = next
		}
		break
	}
	h.remoteLiveMu.Unlock()
	if removed {
		h.broadcastMergedApprovalsLocal()
	}
	return removed
}

func (h *Hub) mergeRemoteApprovals(localItems []PendingApproval, botID string) []PendingApproval {
	if h == nil {
		if localItems == nil {
			return []PendingApproval{}
		}
		return localItems
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	if len(h.remoteLiveApprovals) == 0 {
		h.remoteLiveMu.RUnlock()
		if localItems == nil {
			return []PendingApproval{}
		}
		return localItems
	}
	seen := make(map[string]bool, len(localItems))
	merged := make([]PendingApproval, 0, len(localItems))
	for _, it := range localItems {
		seen[it.ID] = true
		merged = append(merged, it)
	}
	added := false
	for _, entry := range h.remoteLiveApprovals {
		if entry == nil || now.After(entry.expiresAt) {
			continue
		}
		for _, it := range entry.items {
			if botID != "" && it.BotID != botID {
				continue
			}
			if seen[it.ID] {
				continue
			}
			seen[it.ID] = true
			merged = append(merged, it)
			added = true
		}
	}
	h.remoteLiveMu.RUnlock()
	if added && len(merged) > 1 {
		sort.Slice(merged, func(i, j int) bool {
			if merged[i].CreatedAt != merged[j].CreatedAt {
				return merged[i].CreatedAt < merged[j].CreatedAt
			}
			return merged[i].ID < merged[j].ID
		})
	}
	return merged
}

func (h *Hub) broadcastMergedApprovalsLocal() {
	if h == nil {
		return
	}
	h.approvalsMu.Lock()
	localItems := h.listApprovalsLocked("")
	h.approvalsMu.Unlock()
	merged := h.mergeRemoteApprovals(localItems, "")
	h.BroadcastLocalSSE("approvals", "", map[string]any{"items": merged})
}

func (h *Hub) ListTakeovers() []desktop.TakeoverRequest {
	if h == nil {
		return []desktop.TakeoverRequest{}
	}
	var localItems []desktop.TakeoverRequest
	if h.desktop != nil {
		localItems = h.desktop.ListTakeovers()
	}
	return h.mergeRemoteTakeovers(localItems)
}

func (h *Hub) SnapshotActiveLocalTakeovers() []desktop.TakeoverRequest {
	if h == nil || h.desktop == nil {
		return nil
	}
	items := h.desktop.ListTakeovers()
	if len(items) == 0 {
		return nil
	}
	return items
}

func (h *Hub) broadcastTakeovers(items []desktop.TakeoverRequest) {
	if items == nil {
		items = []desktop.TakeoverRequest{}
	}
	h.notifyLocalLiveEvent(Event{Type: "takeover", Payload: map[string]any{"items": items}})
	merged := h.mergeRemoteTakeovers(items)
	h.BroadcastLocalSSE("takeover", "", map[string]any{"items": merged})
	h.notifyDrainState()
}

func pendingTakeoverListsEquivalent(a, b []desktop.TakeoverRequest) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].BotID != b[i].BotID ||
			a[i].Target != b[i].Target ||
			a[i].Reason != b[i].Reason ||
			a[i].TaskID != b[i].TaskID {
			return false
		}
	}
	return true
}

func (h *Hub) ApplyRemoteTakeovers(originHost string, items []desktop.TakeoverRequest) {
	if h == nil {
		return
	}
	origin := strings.TrimSpace(originHost)
	if origin == "" || strings.EqualFold(origin, h.HostID()) {
		return
	}
	clean := make([]desktop.TakeoverRequest, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.ID) == "" && strings.TrimSpace(it.BotID) == "" {
			continue
		}
		clean = append(clean, it)
	}
	now := h.now()
	changed := false
	h.remoteLiveMu.Lock()
	if len(clean) == 0 {
		if _, existed := h.remoteLiveTakeovers[origin]; existed {
			delete(h.remoteLiveTakeovers, origin)
			changed = true
		}
	} else {
		if h.remoteLiveTakeovers == nil {
			h.remoteLiveTakeovers = make(map[string]*remoteLiveTakeoversEntry)
		}
		prev := h.remoteLiveTakeovers[origin]
		changed = prev == nil || !pendingTakeoverListsEquivalent(prev.items, clean)
		h.remoteLiveTakeovers[origin] = &remoteLiveTakeoversEntry{
			items:     clean,
			expiresAt: now.Add(remoteSecretLiveTTL),
		}
	}
	h.remoteLiveMu.Unlock()
	if changed {
		h.broadcastMergedTakeoversLocal()
	}
}

func (h *Hub) applyRemoteTakeovers(origin string, rawPayload json.RawMessage) {
	var p struct {
		Items []desktop.TakeoverRequest `json:"items"`
	}
	if err := json.Unmarshal(rawPayload, &p); err != nil {
		return
	}
	h.ApplyRemoteTakeovers(origin, p.Items)
}

func (h *Hub) LookupRemoteTakeoverOrigin(key string) (string, bool) {
	if h == nil {
		return "", false
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", false
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	defer h.remoteLiveMu.RUnlock()
	for origin, entry := range h.remoteLiveTakeovers {
		if entry == nil || now.After(entry.expiresAt) {
			continue
		}
		for _, it := range entry.items {
			if it.ID == key || (it.BotID != "" && it.BotID == key) {
				return origin, true
			}
		}
	}
	return "", false
}

func (h *Hub) RemoveRemoteTakeover(key string) bool {
	if h == nil {
		return false
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return false
	}
	removed := false
	h.remoteLiveMu.Lock()
	for origin, entry := range h.remoteLiveTakeovers {
		if entry == nil {
			continue
		}
		next := make([]desktop.TakeoverRequest, 0, len(entry.items))
		originRemoved := false
		for _, it := range entry.items {
			if it.ID == key || (it.BotID != "" && it.BotID == key) {
				originRemoved = true
				removed = true
				continue
			}
			next = append(next, it)
		}
		if originRemoved {
			if len(next) == 0 {
				delete(h.remoteLiveTakeovers, origin)
			} else {
				entry.items = next
			}
		}
	}
	h.remoteLiveMu.Unlock()
	if removed {
		h.broadcastMergedTakeoversLocal()
	}
	return removed
}

func (h *Hub) mergeRemoteTakeovers(localItems []desktop.TakeoverRequest) []desktop.TakeoverRequest {
	if h == nil {
		if localItems == nil {
			return []desktop.TakeoverRequest{}
		}
		return localItems
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	if len(h.remoteLiveTakeovers) == 0 {
		h.remoteLiveMu.RUnlock()
		if localItems == nil {
			return []desktop.TakeoverRequest{}
		}
		return localItems
	}
	seen := make(map[string]bool, len(localItems))
	merged := make([]desktop.TakeoverRequest, 0, len(localItems))
	for _, it := range localItems {
		if it.ID != "" {
			seen[it.ID] = true
		}
		merged = append(merged, it)
	}
	added := false
	for _, entry := range h.remoteLiveTakeovers {
		if entry == nil || now.After(entry.expiresAt) {
			continue
		}
		for _, it := range entry.items {
			if it.ID != "" && seen[it.ID] {
				continue
			}
			if it.ID != "" {
				seen[it.ID] = true
			}
			merged = append(merged, it)
			added = true
		}
	}
	h.remoteLiveMu.RUnlock()
	if added && len(merged) > 1 {
		sort.Slice(merged, func(i, j int) bool {
			if merged[i].CreatedAt != merged[j].CreatedAt {
				return merged[i].CreatedAt < merged[j].CreatedAt
			}
			return merged[i].ID < merged[j].ID
		})
	}
	return merged
}

func (h *Hub) broadcastMergedTakeoversLocal() {
	if h == nil {
		return
	}
	var localItems []desktop.TakeoverRequest
	if h.desktop != nil {
		localItems = h.desktop.ListTakeovers()
	}
	merged := h.mergeRemoteTakeovers(localItems)
	h.BroadcastLocalSSE("takeover", "", map[string]any{"items": merged})
}

func (h *Hub) touchRemoteBotLiveTTL(botID, origin string) {
	now := h.now()
	h.remoteLiveMu.Lock()
	if entry := h.remoteLiveBots[botID]; entry != nil && strings.EqualFold(entry.state.OriginHost, origin) {
		entry.expiresAt = now.Add(remoteBotLiveTTL)
	}
	h.remoteLiveMu.Unlock()
}

func (h *Hub) ensureRemoteLiveTurnLocked(botID, origin, turnID, sessionID string, turn int, startedAt int64, afterMessageID string, now time.Time) (*remoteLiveBotEntry, bool) {
	if h.remoteLiveBots == nil {
		h.remoteLiveBots = make(map[string]*remoteLiveBotEntry)
	}
	entry := h.remoteLiveBots[botID]
	newlyBusy := entry == nil || !entry.state.Busy
	if entry == nil {
		entry = &remoteLiveBotEntry{
			state: RemoteBotLiveState{
				OriginHost: origin,
				BotID:      botID,
				Busy:       true,
				UpdatedAt:  now.UnixMilli(),
			},
		}
		h.remoteLiveBots[botID] = entry
		h.remoteLiveBotCount.Store(int32(len(h.remoteLiveBots)))
	} else {
		entry.state.OriginHost = origin
		entry.state.Busy = true
		entry.state.UpdatedAt = now.UnixMilli()
	}
	entry.expiresAt = now.Add(remoteBotLiveTTL)
	lt := entry.state.LiveTurn
	if lt == nil || (turnID != "" && lt.TurnID != "" && lt.TurnID != turnID) {
		lt = &LiveTurnStatus{
			TurnID:         turnID,
			SessionID:      sessionID,
			Turn:           turn,
			StartedAt:      startedAt,
			AfterMessageID: afterMessageID,
		}
		entry.state.LiveTurn = lt
		entry.resetLiveTextBuffers()
	} else {
		if lt.TurnID == "" && turnID != "" {
			lt.TurnID = turnID
		}
		if lt.SessionID == "" && sessionID != "" {
			lt.SessionID = sessionID
		}
		if lt.Turn <= 0 && turn > 0 {
			lt.Turn = turn
		}
		if lt.StartedAt <= 0 && startedAt > 0 {
			lt.StartedAt = startedAt
		}
		if afterMessageID != "" {
			lt.AfterMessageID = afterMessageID
		}
	}
	return entry, newlyBusy
}

func (h *Hub) applyRemoteToolUse(origin, botID string, rawPayload json.RawMessage) {
	var p struct {
		BotID          string            `json:"botId"`
		Tool           string            `json:"tool"`
		TurnID         string            `json:"turnId"`
		SessionID      string            `json:"sessionId"`
		Turn           int               `json:"turn"`
		Seq            int64             `json:"seq"`
		CreatedAt      int64             `json:"createdAt"`
		StartedAt      int64             `json:"startedAt"`
		AfterMessageID string            `json:"afterMessageId"`
		Tools          []string          `json:"tools"`
		ToolCount      int               `json:"toolCount"`
		SegmentSeq     int64             `json:"segmentSeq"`
		InterimKind    string            `json:"interimKind"`
		InterimText    string            `json:"interimText"`
		Segments       []LiveTurnSegment `json:"segments"`
		Plan           *LiveTurnPlan     `json:"plan"`
	}
	if err := json.Unmarshal(rawPayload, &p); err != nil {
		return
	}
	bid := strings.TrimSpace(p.BotID)
	if bid == "" {
		bid = strings.TrimSpace(botID)
	}
	if bid == "" || h.isLocalBotActive(bid) {
		return
	}
	if _, ok := h.GetBot(bid); !ok {
		return
	}

	now := h.now()
	h.remoteLiveMu.Lock()
	entry, newlyBusy := h.ensureRemoteLiveTurnLocked(bid, origin, p.TurnID, p.SessionID, p.Turn, p.StartedAt, p.AfterMessageID, now)
	lt := entry.state.LiveTurn
	if p.Tool != "" {
		lt.LastTool = p.Tool
		stepSeq := p.Seq
		if stepSeq <= 0 {
			stepSeq = int64(len(lt.Steps) + 1)
		}
		createdAt := p.CreatedAt
		if createdAt <= 0 {
			createdAt = now.UnixMilli()
		}
		dup := len(lt.Steps) > 0 && lt.Steps[len(lt.Steps)-1].Seq == stepSeq && lt.Steps[len(lt.Steps)-1].Tool == p.Tool
		if !dup {
			lt.Steps = append(lt.Steps, LiveTurnStep{Seq: stepSeq, Kind: "tool", Tool: p.Tool, CreatedAt: createdAt})
			if len(lt.Steps) > liveStepsMax {
				lt.Steps = lt.Steps[len(lt.Steps)-liveStepsMax:]
			}
		}
	}
	if len(p.Tools) > 0 {
		lt.Tools = append([]string(nil), p.Tools...)
	}
	if p.ToolCount > lt.ToolCount {
		lt.ToolCount = p.ToolCount
	}
	if p.SegmentSeq > lt.SegmentSeq {
		lt.SegmentSeq = p.SegmentSeq
		if p.InterimKind != "" {
			lt.InterimKind = p.InterimKind
		}
		if p.InterimText != "" {
			lt.InterimText = p.InterimText
			entry.clearInterimBuffer()
		}
	} else if p.SegmentSeq == lt.SegmentSeq && p.InterimText != "" {
		if p.InterimKind != "" {
			lt.InterimKind = p.InterimKind
		}
		lt.InterimText = p.InterimText
		entry.clearInterimBuffer()
	}
	if len(p.Segments) > 0 {
		lt.Segments = mergeLiveSegments(lt.Segments, p.Segments)
	}
	if p.Plan != nil && p.Plan.Total > 0 {
		planCopy := *p.Plan
		lt.Plan = &planCopy
	}
	h.remoteLiveMu.Unlock()

	if newlyBusy {
		if st, err := h.statusOne(bid); err == nil {
			h.BroadcastLocalSSE("bot_status", bid, st)
		}
	}
	h.BroadcastLocalSSE("tool_use", bid, rawPayload)
}

func (h *Hub) applyRemoteTurnChunk(origin, botID string, rawPayload json.RawMessage) {
	var p struct {
		BotID          string            `json:"botId"`
		TurnID         string            `json:"turnId"`
		SessionID      string            `json:"sessionId"`
		Turn           int               `json:"turn"`
		Chunk          string            `json:"chunk"`
		StartedAt      int64             `json:"startedAt"`
		AfterMessageID string            `json:"afterMessageId"`
		SegmentSeq     int64             `json:"segmentSeq"`
		InterimKind    string            `json:"interimKind"`
		InterimText    string            `json:"interimText"`
		Segments       []LiveTurnSegment `json:"segments"`
	}
	if err := json.Unmarshal(rawPayload, &p); err != nil {
		return
	}
	bid := strings.TrimSpace(p.BotID)
	if bid == "" {
		bid = strings.TrimSpace(botID)
	}
	if bid == "" || h.isLocalBotActive(bid) {
		return
	}
	if _, ok := h.GetBot(bid); !ok {
		return
	}

	now := h.now()
	h.remoteLiveMu.Lock()
	entry, newlyBusy := h.ensureRemoteLiveTurnLocked(bid, origin, p.TurnID, p.SessionID, p.Turn, p.StartedAt, p.AfterMessageID, now)
	lt := entry.state.LiveTurn
	if p.Chunk != "" {
		entry.appendLiveText(p.Chunk)
	}
	if p.SegmentSeq > lt.SegmentSeq {
		lt.SegmentSeq = p.SegmentSeq
		if p.InterimKind != "" {
			lt.InterimKind = p.InterimKind
		}
		if p.InterimText != "" {
			lt.InterimText = p.InterimText
			entry.clearInterimBuffer()
		} else if lt.InterimKind == "prose" && p.Chunk != "" {
			lt.InterimText = strings.TrimLeft(p.Chunk, " \t\r\n")
			entry.clearInterimBuffer()
		}
	} else if p.SegmentSeq == lt.SegmentSeq && p.SegmentSeq > 0 {
		if p.InterimKind != "" && lt.InterimKind == "" {
			lt.InterimKind = p.InterimKind
		}
		if p.InterimText != "" {
			lt.InterimText = p.InterimText
			entry.clearInterimBuffer()
		} else if lt.InterimKind == "prose" && p.Chunk != "" {
			entry.appendInterimText(p.Chunk)
		}
	} else if lt.SegmentSeq == 0 && (p.InterimText != "" || p.Chunk != "") {
		lt.SegmentSeq = 1
		if p.InterimKind != "" {
			lt.InterimKind = p.InterimKind
		} else {
			lt.InterimKind = "prose"
		}
		if p.InterimText != "" {
			lt.InterimText = p.InterimText
			entry.clearInterimBuffer()
		} else {
			lt.InterimText = strings.TrimLeft(p.Chunk, " \t\r\n")
			entry.clearInterimBuffer()
		}
	}
	if len(p.Segments) > 0 {
		lt.Segments = mergeLiveSegments(lt.Segments, p.Segments)
	}
	h.remoteLiveMu.Unlock()

	if newlyBusy {
		if st, err := h.statusOne(bid); err == nil {
			h.BroadcastLocalSSE("bot_status", bid, st)
		}
	}
	h.BroadcastLocalSSE("turn_chunk", bid, rawPayload)
}

func (h *Hub) applyRemoteTurnPlan(origin, botID string, rawPayload json.RawMessage) {
	var p struct {
		BotID     string        `json:"botId"`
		TurnID    string        `json:"turnId"`
		SessionID string        `json:"sessionId"`
		Turn           int           `json:"turn"`
		StartedAt      int64         `json:"startedAt"`
		AfterMessageID string        `json:"afterMessageId"`
		Plan           *LiveTurnPlan `json:"plan"`
	}
	if err := json.Unmarshal(rawPayload, &p); err != nil || p.Plan == nil || p.Plan.Total <= 0 {
		return
	}
	bid := strings.TrimSpace(p.BotID)
	if bid == "" {
		bid = strings.TrimSpace(botID)
	}
	if bid == "" || h.isLocalBotActive(bid) {
		return
	}
	if _, ok := h.GetBot(bid); !ok {
		return
	}

	now := h.now()
	h.remoteLiveMu.Lock()
	entry, newlyBusy := h.ensureRemoteLiveTurnLocked(bid, origin, p.TurnID, p.SessionID, p.Turn, p.StartedAt, p.AfterMessageID, now)
	planCopy := *p.Plan
	entry.state.LiveTurn.Plan = &planCopy
	h.remoteLiveMu.Unlock()

	if newlyBusy {
		if st, err := h.statusOne(bid); err == nil {
			h.BroadcastLocalSSE("bot_status", bid, st)
		}
	}
	h.BroadcastLocalSSE("turn_plan", bid, rawPayload)
}

func (h *Hub) lookupRemoteLiveTask(taskID string) (state.BotTask, bool) {
	if h == nil || taskID == "" {
		return state.BotTask{}, false
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	entry := h.remoteLiveTasks[taskID]
	if entry == nil || now.After(entry.expiresAt) {
		h.remoteLiveMu.RUnlock()
		return state.BotTask{}, false
	}
	cp := entry.task
	if entry.liveTextDirty {
		cp.LiveText = string(entry.liveTextBuf)
	}
	if len(cp.Tools) > 0 {
		cp.Tools = append([]string(nil), cp.Tools...)
	}
	h.remoteLiveMu.RUnlock()
	return cp, true
}

func (h *Hub) LookupRemoteTaskOrigin(taskID string) (string, bool) {
	if h == nil {
		return "", false
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return "", false
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	entry := h.remoteLiveTasks[taskID]
	if entry == nil || now.After(entry.expiresAt) {
		h.remoteLiveMu.RUnlock()
		return "", false
	}
	origin := strings.TrimSpace(entry.originHost)
	h.remoteLiveMu.RUnlock()
	if origin == "" || (h.HostID() != "" && strings.EqualFold(origin, h.HostID())) {
		return "", false
	}
	return origin, true
}

func (h *Hub) mergeRemoteLiveTasks(tasks []state.BotTask, botID string, filter state.TaskListFilter) []state.BotTask {
	if h == nil {
		return tasks
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	if len(h.remoteLiveTasks) == 0 {
		h.remoteLiveMu.RUnlock()
		return tasks
	}
	existing := make(map[string]bool, len(tasks))
	for _, t := range tasks {
		existing[t.ID] = true
	}
	var extras []state.BotTask
	for _, entry := range h.remoteLiveTasks {
		if entry == nil || now.After(entry.expiresAt) || existing[entry.task.ID] {
			continue
		}
		t := entry.task
		if botID != "" && t.BotID != botID {
			continue
		}
		if filter.Kind != "" && t.Kind != filter.Kind {
			continue
		}
		if filter.Status != "" && t.Status != filter.Status {
			continue
		}
		if len(filter.Statuses) > 0 {
			matched := false
			for _, st := range filter.Statuses {
				if t.Status == strings.TrimSpace(st) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		if filter.RippleID != "" && t.RippleID != filter.RippleID {
			continue
		}
		if entry.liveTextDirty {
			t.LiveText = string(entry.liveTextBuf)
		}
		if len(t.Tools) > 0 {
			t.Tools = append([]string(nil), t.Tools...)
		}
		extras = append(extras, t)
	}
	h.remoteLiveMu.RUnlock()
	if len(extras) == 0 {
		return tasks
	}
	sort.Slice(extras, func(i, j int) bool { return extras[i].CreatedAt > extras[j].CreatedAt })
	merged := append(extras, tasks...)
	if filter.Limit > 0 && len(merged) > filter.Limit {
		merged = merged[:filter.Limit]
	}
	return merged
}

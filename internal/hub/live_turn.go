package hub

import (
	"bot-hub/internal/state"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Live-turn streaming limits: coalesce OnText chunks for ~80ms or 512 bytes,
// cap the retained live text at 64KiB and recorded live steps at 200.
const (
	liveTextMaxBytes    = 64 << 10
	liveStepsMax        = 200
	liveChunkFlushBytes = 512
	liveChunkFlushDelay = 80 * time.Millisecond
)

// LiveTurnStep is one recorded step of a visible in-flight bot turn.
type LiveTurnStep struct {
	Seq       int64  `json:"seq"`
	Kind      string `json:"kind"` // "tool"
	Tool      string `json:"tool"`
	CreatedAt int64  `json:"createdAt"` // ms epoch
}

// LiveTurnStatus is the live in-flight turn state surfaced on BotStatus for
// direct user-visible turns. It is omitted (nil) while the bot is idle.
type LiveTurnStatus struct {
	TurnID    string         `json:"turnId"`
	SessionID string         `json:"sessionId"`
	Turn      int            `json:"turn"`
	StartedAt int64          `json:"startedAt"` // ms epoch
	Steps     []LiveTurnStep `json:"steps,omitempty"`
	Tools     []string       `json:"tools,omitempty"`
	ToolCount int            `json:"toolCount"`
	LastTool  string         `json:"lastTool,omitempty"`
	Text      string         `json:"text,omitempty"` // capped at liveTextMaxBytes

	nextSeq     int64
	toolOrder   []string
	toolCounts  map[string]int
	needNewline bool
}

func (l *LiveTurnStatus) clone() *LiveTurnStatus {
	if l == nil {
		return nil
	}
	cp := *l
	if l.Steps != nil {
		cp.Steps = append([]LiveTurnStep(nil), l.Steps...)
	}
	if l.Tools != nil {
		cp.Tools = append([]string(nil), l.Tools...)
	}
	cp.toolOrder = nil
	cp.toolCounts = nil
	return &cp
}

// liveTurnSnapshot returns a deep copy of the lane's live turn (nil when idle).
func (l *botLane) liveTurnSnapshot() *LiveTurnStatus {
	l.liveMu.Lock()
	defer l.liveMu.Unlock()
	return l.live.clone()
}

// startLiveTurn initializes the lane's live turn state for a visible turn.
func (h *Hub) startLiveTurn(lane *botLane, sessionID string, turnNum int, startedAt time.Time) {
	turnID := fmt.Sprintf("%s:%d:%d", sessionID, turnNum, startedAt.UnixMilli())
	lane.liveMu.Lock()
	lane.live = &LiveTurnStatus{
		TurnID:    turnID,
		SessionID: sessionID,
		Turn:      turnNum,
		StartedAt: startedAt.UnixMilli(),
	}
	lane.liveChunk = nil
	lane.stopLiveTimerLocked()
	lane.liveMu.Unlock()
}

// endLiveTurn flushes any pending coalesced chunk and clears the live turn atomically.
func (h *Hub) endLiveTurn(lane *botLane) {
	if lane == nil {
		return
	}
	lane.liveMu.Lock()
	h.flushLiveChunkLocked(lane)
	lane.live = nil
	lane.liveChunk = nil
	lane.stopLiveTimerLocked()
	lane.liveMu.Unlock()
}

func (l *botLane) stopLiveTimerLocked() {
	if l.liveTimer != nil {
		l.liveTimer.Stop()
		l.liveTimer = nil
	}
}

// liveAppendText buffers an OnText chunk on the lane, capping total live text,
// auto-separating text across tool boundaries with "\n", and coalescing emission
// (~80ms or >=512 bytes). No-op while no live turn is active (auto-compact /
// non-user-visible turns).
func (h *Hub) liveAppendText(lane *botLane, chunk string) {
	if lane == nil || chunk == "" {
		return
	}
	lane.liveMu.Lock()
	lt := lane.live
	if lt == nil {
		lane.liveMu.Unlock()
		return
	}
	if lt.needNewline {
		lt.needNewline = false
		if lt.Text != "" && !strings.HasSuffix(lt.Text, "\n") && !strings.HasPrefix(chunk, "\n") {
			chunk = "\n" + chunk
		}
	}
	if rem := liveTextMaxBytes - len(lt.Text); rem > 0 {
		if len(chunk) > rem {
			lt.Text += truncateUTF8(chunk, rem)
		} else {
			lt.Text += chunk
		}
	}
	lane.liveChunk = append(lane.liveChunk, chunk...)
	if len(lane.liveChunk) >= liveChunkFlushBytes {
		h.flushLiveChunkLocked(lane)
	} else if lane.liveTimer == nil {
		lane.liveTimer = time.AfterFunc(liveChunkFlushDelay, func() {
			h.flushLiveChunk(lane)
		})
	}
	lane.liveMu.Unlock()
}

// flushLiveChunk broadcasts any pending coalesced turn_chunk event.
func (h *Hub) flushLiveChunk(lane *botLane) {
	if lane == nil {
		return
	}
	lane.liveMu.Lock()
	h.flushLiveChunkLocked(lane)
	lane.liveMu.Unlock()
}

// flushLiveChunkLocked broadcasts any pending coalesced turn_chunk event.
// Caller must hold lane.liveMu.
func (h *Hub) flushLiveChunkLocked(lane *botLane) {
	chunk := lane.liveChunk
	lane.liveChunk = nil
	lane.stopLiveTimerLocked()
	lt := lane.live
	if lt == nil || len(chunk) == 0 {
		return
	}
	evt := Event{
		Type:  "turn_chunk",
		BotID: lane.bot.ID,
		Payload: map[string]any{
			"botId":     lane.bot.ID,
			"turnId":    lt.TurnID,
			"sessionId": lt.SessionID,
			"turn":      lt.Turn,
			"chunk":     string(chunk),
			"startedAt": lt.StartedAt,
		},
	}
	// Broadcast under liveMu so turn_chunk and tool_use events stay ordered.
	h.broadcast(evt)
}

// emitLiveToolStep atomically flushes pending turn_chunk text, records the tool
// step on the lane's active live turn (if any), and broadcasts the tool_use SSE
// event under lane.liveMu so chunk -> tool_use -> chunk ordering is strictly
// preserved without timer races.
func (h *Hub) emitLiveToolStep(lane *botLane, botID, tool string) {
	if lane == nil {
		h.broadcast(Event{
			Type:    "tool_use",
			BotID:   botID,
			Payload: liveToolUsePayload(botID, tool, nil),
		})
		return
	}
	lane.liveMu.Lock()
	h.flushLiveChunkLocked(lane)
	var snap *LiveTurnStatus
	if tool != "" && lane.live != nil {
		lt := lane.live
		lt.nextSeq++
		step := LiveTurnStep{
			Seq:       lt.nextSeq,
			Kind:      "tool",
			Tool:      tool,
			CreatedAt: h.now().UnixMilli(),
		}
		if len(lt.Steps) >= liveStepsMax {
			copy(lt.Steps, lt.Steps[1:])
			lt.Steps[len(lt.Steps)-1] = step
		} else {
			lt.Steps = append(lt.Steps, step)
		}
		if lt.toolCounts == nil {
			lt.toolCounts = make(map[string]int)
		}
		if lt.toolCounts[tool] == 0 {
			lt.toolOrder = append(lt.toolOrder, tool)
		}
		lt.toolCounts[tool]++
		lt.ToolCount++
		lt.LastTool = tool
		lt.Tools = formatToolCounts(lt.toolOrder, lt.toolCounts)
		if lt.Text != "" {
			lt.needNewline = true
		}
		snap = lt.clone()
	}
	h.broadcast(Event{
		Type:    "tool_use",
		BotID:   botID,
		Payload: liveToolUsePayload(botID, tool, snap),
	})
	lane.liveMu.Unlock()
}

// liveToolUsePayload enriches a tool_use SSE payload with live turn fields.
func liveToolUsePayload(botID, tool string, lt *LiveTurnStatus) map[string]any {
	payload := map[string]any{
		"botId": botID,
		"tool":  tool,
	}
	if lt == nil {
		return payload
	}
	payload["turnId"] = lt.TurnID
	payload["sessionId"] = lt.SessionID
	payload["turn"] = lt.Turn
	if n := len(lt.Steps); n > 0 {
		payload["seq"] = lt.Steps[n-1].Seq
		payload["createdAt"] = lt.Steps[n-1].CreatedAt
	}
	payload["startedAt"] = lt.StartedAt
	payload["tools"] = append([]string(nil), lt.Tools...)
	payload["toolCount"] = lt.ToolCount
	return payload
}

// truncateUTF8 cuts s to at most max bytes on a rune boundary.
func truncateUTF8(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// emitLiveToolStepByBot records and broadcasts a tool step on a bot's live
// turn, if any, looking the lane up by bot ID. Used by desktop/browser tool_use
// emission.
func (h *Hub) emitLiveToolStepByBot(botID, tool string) {
	var lane *botLane
	if botID != "" {
		h.lanesMu.RLock()
		lane = h.lanes[botID]
		h.lanesMu.RUnlock()
	}
	h.emitLiveToolStep(lane, botID, tool)
}

// taskLiveStreamer coalesces OnText chunks (~80ms or 512 bytes), tracks capped
// in-flight liveText/liveTools on activeTaskRun for mid-turn hydration,
// auto-inserts "\n" across tool boundaries, persists coalesced chunks and tool
// events to SQLite, and broadcasts task_chunk/task_tool_use with the real
// SQLite bot_task_events.seq in strict atomic order.
type taskLiveStreamer struct {
	hub       *Hub
	run       *activeTaskRun
	taskID    string
	botID     string
	kind      string
	deviceID  string
	startedAt int64

	mu             sync.Mutex
	closed         bool
	pending        []byte
	timer          *time.Timer
	liveText       string
	needNewline    bool
	toolOrder      []string
	toolCounts     map[string]int
	toolTotal      int
	formattedTools []string
	fallbackSeq    int64
}

func (h *Hub) newTaskLiveStreamer(task *state.BotTask, deviceID string) *taskLiveStreamer {
	var run *activeTaskRun
	if task != nil {
		run = h.lookupTaskRun(task.ID)
		run.clearLiveState()
	}
	s := &taskLiveStreamer{
		hub:        h,
		run:        run,
		deviceID:   deviceID,
		startedAt:  h.now().UnixMilli(),
		toolCounts: make(map[string]int),
	}
	if task != nil {
		s.taskID = task.ID
		s.botID = task.BotID
		s.kind = task.Kind
	}
	return s
}

func (s *taskLiveStreamer) AppendText(chunk string) {
	if s == nil || chunk == "" {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.needNewline {
		s.needNewline = false
		if s.liveText != "" && !strings.HasSuffix(s.liveText, "\n") && !strings.HasPrefix(chunk, "\n") {
			chunk = "\n" + chunk
		}
	}
	if rem := liveTextMaxBytes - len(s.liveText); rem > 0 {
		if len(chunk) > rem {
			s.liveText += truncateUTF8(chunk, rem)
		} else {
			s.liveText += chunk
		}
	}
	if s.run != nil {
		s.run.setLiveState(s.liveText, s.formattedTools)
	}
	s.pending = append(s.pending, chunk...)
	if len(s.pending) >= liveChunkFlushBytes {
		s.flushLocked()
	} else if s.timer == nil {
		s.timer = time.AfterFunc(liveChunkFlushDelay, s.Flush)
	}
	s.mu.Unlock()
}

func (s *taskLiveStreamer) Flush() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if !s.closed {
		s.flushLocked()
	}
	s.mu.Unlock()
}

// flushLocked persists and broadcasts any buffered chunk bytes. Caller holds s.mu.
func (s *taskLiveStreamer) flushLocked() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if len(s.pending) == 0 {
		return
	}
	chunk := string(s.pending)
	s.pending = nil

	var seq int64
	if s.hub != nil && s.hub.store != nil {
		if ev, err := s.hub.store.AppendBotTaskEvent(s.taskID, s.botID, state.TaskEventChunk, map[string]any{
			"chunk": chunk,
		}); err == nil && ev.Seq > 0 {
			seq = ev.Seq
		}
	}
	if seq == 0 {
		s.fallbackSeq++
		seq = s.fallbackSeq
	}
	payload := map[string]any{
		"taskId":    s.taskID,
		"botId":     s.botID,
		"kind":      s.kind,
		"chunk":     chunk,
		"seq":       seq,
		"createdAt": s.hub.now().UnixMilli(),
		"startedAt": s.startedAt,
	}
	if s.deviceID != "" {
		payload["deviceId"] = s.deviceID
	}
	s.hub.broadcast(Event{
		Type:    "task_chunk",
		BotID:   s.botID,
		Payload: payload,
	})
}

func (s *taskLiveStreamer) RecordTool(toolName string) {
	if s == nil || toolName == "" {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	// Flush buffered text first so SQLite seqs and SSE frames stay strictly ordered.
	s.flushLocked()

	if s.toolCounts[toolName] == 0 {
		s.toolOrder = append(s.toolOrder, toolName)
	}
	s.toolCounts[toolName]++
	s.toolTotal++
	s.formattedTools = formatToolCounts(s.toolOrder, s.toolCounts)
	if s.liveText != "" {
		s.needNewline = true
	}
	if s.run != nil {
		s.run.setLiveState(s.liveText, s.formattedTools)
	}

	var seq int64
	if s.hub != nil && s.hub.store != nil {
		if ev, err := s.hub.store.AppendBotTaskEvent(s.taskID, s.botID, state.TaskEventToolUse, map[string]any{
			"tool": toolName,
		}); err == nil && ev.Seq > 0 {
			seq = ev.Seq
		}
	}
	if seq == 0 {
		s.fallbackSeq++
		seq = s.fallbackSeq
	}
	payload := map[string]any{
		"taskId":    s.taskID,
		"botId":     s.botID,
		"kind":      s.kind,
		"tool":      toolName,
		"seq":       seq,
		"createdAt": s.hub.now().UnixMilli(),
		"startedAt": s.startedAt,
		"tools":     append([]string(nil), s.formattedTools...),
		"toolCount": s.toolTotal,
	}
	if s.deviceID != "" {
		payload["deviceId"] = s.deviceID
	}
	s.hub.broadcast(Event{
		Type:    "task_tool_use",
		BotID:   s.botID,
		Payload: payload,
	})
	s.mu.Unlock()
}

// Close flushes any pending chunk, stops timers, clears transient run state,
// and returns the formatted tools collected during this turn. Idempotent.
func (s *taskLiveStreamer) Close() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if !s.closed {
		s.flushLocked()
		s.closed = true
	}
	tools := append([]string(nil), s.formattedTools...)
	s.mu.Unlock()
	if s.run != nil {
		s.run.clearLiveState()
	}
	return tools
}

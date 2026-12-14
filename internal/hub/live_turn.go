package hub

import (
	"bot-hub/internal/state"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Live-turn streaming limits: coalesce OnText/OnThought chunks for ~80ms or
// 512 bytes, cap the retained live text at 64KiB, active interim text at 4KiB,
// recorded live steps at 200, and archived interim segments at 40.
const (
	liveTextMaxBytes    = 64 << 10
	liveInterimMaxBytes = 4 << 10
	liveStepsMax        = 200
	liveSegmentsMax     = 40
	liveChunkFlushBytes = 512
	liveChunkFlushDelay = 80 * time.Millisecond
)

type LiveTurnStep struct {
	Seq       int64  `json:"seq"`
	Kind      string `json:"kind"`
	Tool      string `json:"tool"`
	CreatedAt int64  `json:"createdAt"`
}

// LiveTurnSegment is an archived intermediate prose or thought summary produced
// earlier in an active turn before being superseded by a later update.
type LiveTurnSegment struct {
	Seq       int64  `json:"seq"`
	Kind      string `json:"kind"` // "prose" | "thought"
	Text      string `json:"text"`
	CreatedAt int64  `json:"createdAt"` // ms epoch
}

// LiveTurnPlan is an optional compact checklist/plan progress indicator.
type LiveTurnPlan struct {
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Current string `json:"current,omitempty"`
}

// LiveTurnStatus is the live in-flight turn state surfaced on BotStatus for
// direct user-visible turns. It is omitted (nil) while the bot is idle.
type LiveTurnStatus struct {
	TurnID      string            `json:"turnId"`
	SessionID   string            `json:"sessionId"`
	Turn        int               `json:"turn"`
	StartedAt   int64             `json:"startedAt"` // ms epoch
	Steps       []LiveTurnStep    `json:"steps,omitempty"`
	Tools       []string          `json:"tools,omitempty"`
	ToolCount   int               `json:"toolCount"`
	LastTool    string            `json:"lastTool,omitempty"`
	Text        string            `json:"text,omitempty"` // capped at liveTextMaxBytes
	SegmentSeq  int64             `json:"segmentSeq,omitempty"`
	InterimKind string            `json:"interimKind,omitempty"` // "prose" | "thought"
	InterimText string            `json:"interimText,omitempty"` // active stay-readable interim text
	Segments    []LiveTurnSegment `json:"segments,omitempty"`
	Plan        *LiveTurnPlan     `json:"plan,omitempty"`

	nextSeq          int64
	toolOrder        []string
	toolCounts       map[string]int
	needNewline      bool
	proseSealed      bool
	thoughtSealed    bool
	sawTool          bool
	hasStreamedProse bool
	activeProse              string
	activeProseFull          string
	lastSubstantiveProseFull string
	lastSubstantiveProseSeq  int64
	activeThoughtRaw         string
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
	if l.Segments != nil {
		cp.Segments = append([]LiveTurnSegment(nil), l.Segments...)
	}
	if l.Plan != nil {
		p := *l.Plan
		cp.Plan = &p
	}
	cp.toolOrder = nil
	cp.toolCounts = nil
	return &cp
}

// finalizeTurnTexts splits a finished turn's output into:
//   - finalText: prose written after the last tool call (falling back to fallbackText)
//   - processTrace: archived pre-tool prose / thought summaries for the collapsible pill
func isNoReplyMarker(s string) bool {
	clean := strings.TrimSpace(s)
	clean = strings.Trim(clean, "`*")
	clean = strings.TrimSpace(clean)
	return strings.EqualFold(clean, "NO_REPLY")
}

func (l *LiveTurnStatus) finalizeTurnTexts(fallbackText string) (finalText, processTrace string) {
	fallback := strings.TrimSpace(fallbackText)
	if l == nil {
		return fallback, ""
	}
	postToolProse := ""
	if (l.sawTool || len(l.Segments) > 0) && !l.proseSealed {
		postToolProse = strings.TrimSpace(l.activeProseFull)
	}
	if postToolProse != "" && (fallback == "" || strings.HasSuffix(fallback, postToolProse)) {
		finalText = postToolProse
	} else {
		finalText = fallback
	}
	var recoveredSeq int64
	if isNoReplyMarker(finalText) {
		if cur := strings.TrimSpace(l.activeProseFull); cur != "" && !isNoReplyMarker(cur) {
			finalText = cur
		} else if l.lastSubstantiveProseFull != "" {
			finalText = l.lastSubstantiveProseFull
			recoveredSeq = l.lastSubstantiveProseSeq
		}
	}

	var traceParts []string
	seen := make(map[string]bool)
	addTrace := func(s string) {
		t := strings.TrimSpace(s)
		if t == "" || t == finalText || isNoReplyMarker(t) || seen[t] {
			return
		}
		seen[t] = true
		traceParts = append(traceParts, t)
	}
	for _, seg := range l.Segments {
		if recoveredSeq != 0 && seg.Seq == recoveredSeq {
			continue
		}
		addTrace(seg.Text)
	}
	if l.InterimKind == "thought" {
		addTrace(l.InterimText)
	} else if (l.sawTool || len(l.Segments) > 0) && (l.proseSealed || postToolProse != finalText) {
		interim := strings.TrimSpace(l.InterimText)
		if finalText != "" && strings.HasSuffix(interim, finalText) {
			interim = strings.TrimSpace(strings.TrimSuffix(interim, finalText))
		}
		addTrace(interim)
	}
	return finalText, strings.Join(traceParts, "\n\n")
}

// liveTurnSnapshot returns a deep copy of the lane's live turn (nil when idle).
func (l *botLane) liveTurnSnapshot() *LiveTurnStatus {
	l.liveMu.Lock()
	defer l.liveMu.Unlock()
	return l.live.clone()
}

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

// endLiveTurn flushes any pending coalesced chunk, clears the live turn atomically,
// and returns a final snapshot of the turn's segmented progress.
func (h *Hub) endLiveTurn(lane *botLane) *LiveTurnStatus {
	if lane == nil {
		return nil
	}
	lane.liveMu.Lock()
	h.flushLiveChunkLocked(lane)
	snap := lane.live.clone()
	lane.live = nil
	lane.liveChunk = nil
	lane.liveChunkDirty = false
	lane.stopLiveTimerLocked()
	lane.liveMu.Unlock()
	return snap
}

func (l *LiveTurnStatus) archiveCurrentInterimLocked(nowMs int64) {
	t := strings.TrimSpace(l.InterimText)
	if t == "" || l.InterimKind == "" {
		return
	}
	if l.InterimKind == "prose" {
		if full := strings.TrimSpace(l.activeProseFull); full != "" && !isNoReplyMarker(full) {
			l.lastSubstantiveProseFull = full
			l.lastSubstantiveProseSeq = l.SegmentSeq
		}
		if isNoReplyMarker(t) {
			return
		}
	}
	if n := len(l.Segments); n > 0 && l.Segments[n-1].Text == t && l.Segments[n-1].Kind == l.InterimKind {
		return
	}
	seg := LiveTurnSegment{
		Seq:       l.SegmentSeq,
		Kind:      l.InterimKind,
		Text:      t,
		CreatedAt: nowMs,
	}
	if len(l.Segments) >= liveSegmentsMax {
		copy(l.Segments, l.Segments[1:])
		l.Segments[len(l.Segments)-1] = seg
	} else {
		l.Segments = append(l.Segments, seg)
	}
}

// extractThoughtSummary distills raw streaming thought/reasoning text into a
// single calm, readable summary line (latest non-empty paragraph or heading),
// capped so verbose CoT drafts never bloat the interim bubble.
func extractThoughtSummary(raw string) string {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	parts := strings.Split(norm, "\n\n")
	candidate := ""
	for i := len(parts) - 1; i >= 0; i-- {
		p := strings.TrimSpace(parts[i])
		if p != "" {
			candidate = p
			break
		}
	}
	if candidate == "" {
		return ""
	}
	lines := strings.Split(candidate, "\n")
	var cleaned []string
	for _, ln := range lines {
		s := strings.TrimSpace(ln)
		s = strings.TrimLeft(s, "#>-*• ")
		s = strings.ReplaceAll(s, "**", "")
		s = strings.ReplaceAll(s, "__", "")
		s = strings.TrimSpace(s)
		if s != "" {
			cleaned = append(cleaned, s)
		}
	}
	out := strings.Join(cleaned, " ")
	runes := []rune(out)
	const maxRunes = 200
	if len(runes) > maxRunes {
		out = strings.TrimSpace(string(runes[:maxRunes])) + "…"
	}
	return out
}

func (l *botLane) stopLiveTimerLocked() {
	if l.liveTimer != nil {
		l.liveTimer.Stop()
		l.liveTimer = nil
	}
}

// liveAppendText buffers an OnText chunk on the lane, capping total live text,
// auto-separating text across tool boundaries with "\n", updating the active
// stay-readable interim segment, and coalescing emission (~80ms or >=512 bytes).
// No-op while no live turn is active (auto-compact / non-user-visible turns).
func (h *Hub) liveSealProse(lane *botLane) {
	if lane == nil {
		return
	}
	lane.liveMu.Lock()
	if lt := lane.live; lt != nil {
		if lt.Text != "" {
			lt.needNewline = true
		}
		if strings.TrimSpace(lt.activeProse) != "" {
			lt.proseSealed = true
		}
	}
	lane.liveMu.Unlock()
}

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
	lt.hasStreamedProse = true
	// Transitioning from sealed pre-tool prose or a thought phase into fresh prose:
	// flush any buffered prior chunk first, archive the previous interim segment,
	// and bump SegmentSeq so clients trigger the dust-vaporize swap.
	if lt.proseSealed || lt.InterimKind == "thought" {
		h.flushLiveChunkLocked(lane)
		lt.archiveCurrentInterimLocked(h.now().UnixMilli())
		lt.activeProse = ""
		lt.activeProseFull = ""
		lt.activeThoughtRaw = ""
		lt.proseSealed = false
		lt.thoughtSealed = false
		lt.SegmentSeq++
		lt.InterimKind = "prose"
		lt.InterimText = ""
	} else if lt.SegmentSeq == 0 {
		lt.SegmentSeq = 1
		lt.InterimKind = "prose"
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
	if rem := liveInterimMaxBytes - len(lt.activeProse); rem > 0 {
		if len(chunk) > rem {
			lt.activeProse += truncateUTF8(chunk, rem)
		} else {
			lt.activeProse += chunk
		}
	}
	lt.activeProseFull += chunk
	lt.InterimText = strings.TrimSpace(lt.activeProse)

	lane.liveChunk = append(lane.liveChunk, chunk...)
	lane.liveChunkDirty = true
	if len(lane.liveChunk) >= liveChunkFlushBytes {
		h.flushLiveChunkLocked(lane)
	} else if lane.liveTimer == nil {
		lane.liveTimer = time.AfterFunc(liveChunkFlushDelay, func() {
			h.flushLiveChunk(lane)
		})
	}
	lane.liveMu.Unlock()
}

// liveAppendThought distills streaming thought/reasoning chunks into a concise
// summary when no prose segment is currently occupying the interim bubble.
func (h *Hub) liveAppendThought(lane *botLane, chunk string) {
	if lane == nil || chunk == "" {
		return
	}
	lane.liveMu.Lock()
	lt := lane.live
	if lt == nil {
		lane.liveMu.Unlock()
		return
	}
	// Prose takes priority over thought (Scheme B: stay-readable prose stays visible
	// across tool calls until the next prose segment or final reply arrives).
	if lt.InterimKind == "prose" {
		lane.liveMu.Unlock()
		return
	}
	newParagraph := lt.thoughtSealed ||
		(strings.Contains(chunk, "\n\n") && strings.TrimSpace(lt.InterimText) != "")
	if newParagraph {
		h.flushLiveChunkLocked(lane)
		lt.archiveCurrentInterimLocked(h.now().UnixMilli())
		lt.activeThoughtRaw = ""
		lt.thoughtSealed = false
		lt.SegmentSeq++
		lt.InterimKind = "thought"
		lt.InterimText = ""
	} else if lt.SegmentSeq == 0 {
		lt.SegmentSeq = 1
		lt.InterimKind = "thought"
	}
	if rem := liveInterimMaxBytes - len(lt.activeThoughtRaw); rem > 0 {
		if len(chunk) > rem {
			lt.activeThoughtRaw += truncateUTF8(chunk, rem)
		} else {
			lt.activeThoughtRaw += chunk
		}
	}
	summary := extractThoughtSummary(lt.activeThoughtRaw)
	if summary != "" && summary != lt.InterimText {
		lt.InterimText = summary
		lane.liveChunkDirty = true
		if lane.liveTimer == nil {
			lane.liveTimer = time.AfterFunc(liveChunkFlushDelay, func() {
				h.flushLiveChunk(lane)
			})
		}
	}
	lane.liveMu.Unlock()
}

// emitLivePlan updates the optional checklist/plan progress on the active live turn.
func (h *Hub) emitLivePlan(lane *botLane, done, total int, current string) {
	if lane == nil || total <= 0 {
		return
	}
	lane.liveMu.Lock()
	lt := lane.live
	if lt == nil {
		lane.liveMu.Unlock()
		return
	}
	plan := &LiveTurnPlan{
		Done:    done,
		Total:   total,
		Current: strings.TrimSpace(current),
	}
	if lt.Plan != nil && *lt.Plan == *plan {
		lane.liveMu.Unlock()
		return
	}
	lt.Plan = plan
	payload := map[string]any{
		"botId":     lane.bot.ID,
		"turnId":    lt.TurnID,
		"sessionId": lt.SessionID,
		"turn":      lt.Turn,
		"startedAt": lt.StartedAt,
		"plan":      plan,
	}
	h.broadcast(Event{
		Type:    "turn_plan",
		BotID:   lane.bot.ID,
		Payload: payload,
	})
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

func (h *Hub) flushLiveChunkLocked(lane *botLane) {
	chunk := lane.liveChunk
	dirty := lane.liveChunkDirty
	lane.liveChunk = nil
	lane.liveChunkDirty = false
	lane.stopLiveTimerLocked()
	lt := lane.live
	if lt == nil || (len(chunk) == 0 && !dirty) {
		return
	}
	payload := map[string]any{
		"botId":     lane.bot.ID,
		"turnId":    lt.TurnID,
		"sessionId": lt.SessionID,
		"turn":      lt.Turn,
		"chunk":     string(chunk),
		"startedAt": lt.StartedAt,
	}
	if lt.SegmentSeq > 0 {
		payload["segmentSeq"] = lt.SegmentSeq
	}
	if lt.InterimKind != "" {
		payload["interimKind"] = lt.InterimKind
	}
	if lt.InterimText != "" {
		payload["interimText"] = lt.InterimText
	}
	if len(lt.Segments) > 0 {
		payload["segments"] = append([]LiveTurnSegment(nil), lt.Segments...)
	}
	evt := Event{
		Type:    "turn_chunk",
		BotID:   lane.bot.ID,
		Payload: payload,
	}
	h.broadcast(evt)
}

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
		lt.sawTool = true
		if lt.Text != "" {
			lt.needNewline = true
		}
		if strings.TrimSpace(lt.activeProse) != "" {
			lt.proseSealed = true
		}
		if lt.InterimKind == "thought" && strings.TrimSpace(lt.InterimText) != "" {
			lt.thoughtSealed = true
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
	if lt.SegmentSeq > 0 {
		payload["segmentSeq"] = lt.SegmentSeq
	}
	if lt.InterimKind != "" {
		payload["interimKind"] = lt.InterimKind
	}
	if lt.InterimText != "" {
		payload["interimText"] = lt.InterimText
	}
	if len(lt.Segments) > 0 {
		payload["segments"] = append([]LiveTurnSegment(nil), lt.Segments...)
	}
	if lt.Plan != nil {
		payload["plan"] = lt.Plan
	}
	return payload
}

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

func (h *Hub) emitLiveToolStepByBot(botID, tool string) {
	var lane *botLane
	if botID != "" {
		h.lanesMu.RLock()
		lane = h.lanes[botID]
		h.lanesMu.RUnlock()
	}
	h.emitLiveToolStep(lane, botID, tool)
}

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

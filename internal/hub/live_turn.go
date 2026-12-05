package hub

import (
	"fmt"
	"time"
	"unicode/utf8"
)

// Live-turn streaming limits: coalesce OnText chunks for ~80ms or 512 bytes,
// cap the retained live text at 64KiB.
const (
	liveTextMaxBytes    = 64 << 10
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

	nextSeq int64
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

// endLiveTurn flushes any pending coalesced chunk and clears the live turn.
func (h *Hub) endLiveTurn(lane *botLane) {
	if lane == nil {
		return
	}
	h.flushLiveChunk(lane)
	lane.liveMu.Lock()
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
// and coalesces emission (~80ms or >=512 bytes). No-op while no live turn is
// active (auto-compact / non-user-visible turns).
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
	if rem := liveTextMaxBytes - len(lt.Text); rem > 0 {
		if len(chunk) > rem {
			lt.Text += truncateUTF8(chunk, rem)
		} else {
			lt.Text += chunk
		}
	}
	lane.liveChunk = append(lane.liveChunk, chunk...)
	flushNow := len(lane.liveChunk) >= liveChunkFlushBytes
	if !flushNow && lane.liveTimer == nil {
		lane.liveTimer = time.AfterFunc(liveChunkFlushDelay, func() {
			h.flushLiveChunk(lane)
		})
	}
	lane.liveMu.Unlock()
	if flushNow {
		h.flushLiveChunk(lane)
	}
}

// flushLiveChunk broadcasts any pending coalesced turn_chunk event.
func (h *Hub) flushLiveChunk(lane *botLane) {
	if lane == nil {
		return
	}
	lane.liveMu.Lock()
	chunk := lane.liveChunk
	lane.liveChunk = nil
	lane.stopLiveTimerLocked()
	lt := lane.live
	if lt == nil || len(chunk) == 0 {
		lane.liveMu.Unlock()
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
	lane.liveMu.Unlock()
}

// appendLiveToolStep flushes pending chunks, records a tool step on the live
// turn, and returns a snapshot copy (nil when no live turn is active).
func (h *Hub) appendLiveToolStep(lane *botLane, tool string) *LiveTurnStatus {
	if lane == nil || tool == "" {
		return nil
	}
	h.flushLiveChunk(lane)
	lane.liveMu.Lock()
	defer lane.liveMu.Unlock()
	lt := lane.live
	if lt == nil {
		return nil
	}
	lt.nextSeq++
	seq := lt.nextSeq
	lt.Steps = append(lt.Steps, LiveTurnStep{
		Seq:       seq,
		Kind:      "tool",
		Tool:      tool,
		CreatedAt: h.now().UnixMilli(),
	})
	lt.ToolCount++
	lt.LastTool = tool
	lt.Tools = append(lt.Tools, tool)
	return lt.clone()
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
	payload["tools"] = formatLiveTools(lt.Tools)
	payload["toolCount"] = lt.ToolCount
	return payload
}

// formatLiveTools formats an ordered tool list as "name" / "name×N" entries.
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

func formatLiveTools(tools []string) []string {
	if len(tools) == 0 {
		return nil
	}
	counts := make(map[string]int, len(tools))
	order := make([]string, 0, len(tools))
	for _, t := range tools {
		if counts[t] == 0 {
			order = append(order, t)
		}
		counts[t]++
	}
	return formatToolCounts(order, counts)
}

// appendLiveToolStepByBot records a tool step on a bot's live turn, if any,
// looking the lane up by bot ID. Used by desktop/browser tool_use emission.
func (h *Hub) appendLiveToolStepByBot(botID, tool string) *LiveTurnStatus {
	if botID == "" || tool == "" {
		return nil
	}
	h.lanesMu.RLock()
	lane := h.lanes[botID]
	h.lanesMu.RUnlock()
	if lane == nil {
		return nil
	}
	return h.appendLiveToolStep(lane, tool)
}

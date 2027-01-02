package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

const MaxClientMsgIDLen = 128

var ErrInvalidClientMsgID = errors.New("invalid clientMsgId")

func NormalizeClientMsgID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", nil
	}
	if len(id) > MaxClientMsgIDLen {
		return "", fmt.Errorf("%w: exceeds maximum length of %d characters", ErrInvalidClientMsgID, MaxClientMsgIDLen)
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x20 || id[i] == 0x7f {
			return "", fmt.Errorf("%w: contains control characters", ErrInvalidClientMsgID)
		}
	}
	return id, nil
}

const (
	CrossBotAudiencePeer = "peer"
	CrossBotAudienceUser = "user"
)

func NormalizeCrossBotAudience(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", CrossBotAudiencePeer:
		return CrossBotAudiencePeer, nil
	case CrossBotAudienceUser:
		return CrossBotAudienceUser, nil
	default:
		return "", fmt.Errorf("invalid audience %q (expected peer or user)", raw)
	}
}

func NormalizeTaskReplyDelivery(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", state.TaskReplyDeliveryWake:
		return state.TaskReplyDeliveryWake, nil
	case state.TaskReplyDeliveryRecord, state.TaskDeliverySilent:
		return state.TaskReplyDeliveryRecord, nil
	default:
		return "", fmt.Errorf("invalid replyDelivery %q (expected wake or record)", raw)
	}
}

type crossBotReplyTarget struct {
	FromBotID     string `json:"fromBotId"`
	Hop           int    `json:"hop,omitempty"`
	ReplyDelivery string `json:"replyDelivery,omitempty"`
	NotifyUser    bool   `json:"notifyUser,omitempty"`
	RefID         string `json:"refId,omitempty"`
}

func mergeCrossBotReplyTarget(dst []crossBotReplyTarget, t crossBotReplyTarget) []crossBotReplyTarget {
	from := strings.TrimSpace(t.FromBotID)
	if from == "" {
		return dst
	}
	mode, err := NormalizeTaskReplyDelivery(t.ReplyDelivery)
	if err != nil {
		mode = state.TaskReplyDeliveryWake
	}
	t.FromBotID = from
	t.ReplyDelivery = mode
	t.RefID = strings.TrimSpace(t.RefID)
	for i := range dst {
		if dst[i].FromBotID != from {
			continue
		}
		if t.Hop > dst[i].Hop {
			dst[i].Hop = t.Hop
		}
		if t.ReplyDelivery == state.TaskReplyDeliveryWake {
			dst[i].ReplyDelivery = state.TaskReplyDeliveryWake
		}
		dst[i].NotifyUser = dst[i].NotifyUser || t.NotifyUser
		if t.RefID != "" {
			dst[i].RefID = t.RefID
		}
		return dst
	}
	return append(dst, t)
}

func mergeCrossBotReplyTargets(primary SendOptions, defaultRefID string, steered []crossBotReplyTarget) []crossBotReplyTarget {
	var out []crossBotReplyTarget
	if primary.asyncReply && strings.TrimSpace(primary.FromBotID) != "" {
		out = mergeCrossBotReplyTarget(out, crossBotReplyTarget{
			FromBotID:     primary.FromBotID,
			Hop:           primary.Hop,
			ReplyDelivery: primary.replyDelivery,
			NotifyUser:    primary.NotifyUser,
			RefID:         strings.TrimSpace(defaultRefID),
		})
	}
	for _, st := range steered {
		if strings.TrimSpace(st.RefID) == "" {
			st.RefID = strings.TrimSpace(defaultRefID)
		}
		out = mergeCrossBotReplyTarget(out, st)
	}
	return out
}

type SendOptions struct {
	Source, FromBotID        string
	Hop                      int
	NotifyUser               bool
	MediaIDs                 []string
	DeliveryMode             string
	ClientMsgID              string
	TaskID                   string
	Stage                    *state.StageRef
	ModelFallback            *state.ModelFallbackInfo
	ReplyTo                  *state.MessageReplyTo
	ForwardedFrom            *state.MessageForwardedFrom
	OnText                   func(chunk string)
	OnToolUse                func(toolName string)
	SkipWarmRoute            bool
	PlacementOutcome         string
	EnqueuedAt               time.Time
	onTurnStart              func()
	autoCompact              bool
	pebbleCompact            bool
	pebbleCompactStageOnCold bool
	displayText              string
	steered                  bool
	rotateBeforeTurn         bool
	asyncReply               bool
	replyDelivery            string
}

func IsInternalSystemWakeupSource(opts SendOptions) bool {
	return isInternalSystemWakeupSource(opts)
}

func isWarmRoutableInternalWakeup(opts SendOptions) bool {
	if opts.SkipWarmRoute || opts.FromBotID != "" || opts.autoCompact || opts.pebbleCompact {
		return false
	}
	if opts.OnText != nil || opts.OnToolUse != nil {
		return false
	}
	return isInternalSystemWakeupSource(opts)
}

func hasSourceKind(src, kind string) bool {
	return src == kind || strings.HasPrefix(src, kind+":")
}

func isCompactSource(opts SendOptions) bool {
	if isSyntheticCompactSource(opts) {
		return true
	}
	src := strings.ToLower(strings.TrimSpace(opts.Source))
	return src == "auto_compact" || src == "pebble_compact"
}

func isInternalSystemWakeupSource(opts SendOptions) bool {
	if opts.FromBotID != "" {
		return false
	}
	if isCompactSource(opts) {
		return true
	}
	src := strings.ToLower(strings.TrimSpace(opts.Source))
	return hasSourceKind(src, "system") ||
		hasSourceKind(src, "task") ||
		hasSourceKind(src, "ripple") ||
		hasSourceKind(src, "routine") ||
		hasSourceKind(src, "schedule") ||
		hasSourceKind(src, "cron") ||
		hasSourceKind(src, "watch") ||
		hasSourceKind(src, "card") ||
		hasSourceKind(src, "terminal") ||
		hasSourceKind(src, "peer") ||
		src == "memory_dream" ||
		src == "memory_flush"
}

func matchesToolBaseName(toolName, base string) bool {
	s := strings.ToLower(strings.TrimSpace(toolName))
	if s == "" {
		return false
	}
	return s == base ||
		strings.HasSuffix(s, " "+base) ||
		strings.HasSuffix(s, ":"+base) ||
		strings.HasSuffix(s, "__"+base) ||
		strings.HasSuffix(s, "/"+base) ||
		strings.HasSuffix(s, "."+base)
}

func isASCIIWhitespace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

// parseNewSessionCmd matches case-insensitive `^/new(?:\s+([\s\S]+))?$` after trimming
// surrounding whitespace, requiring end-of-string or whitespace after `/new` so `/news`
// does not match, while preserving multiline body content.
func parseNewSessionCmd(input string) (body string, hasBody bool, ok bool) {
	trimmed := strings.TrimSpace(input)
	if len(trimmed) < 4 || !strings.EqualFold(trimmed[:4], "/new") {
		return "", false, false
	}
	if len(trimmed) == 4 {
		return "", false, true
	}
	r, _ := utf8.DecodeRuneInString(trimmed[4:])
	if !unicode.IsSpace(r) {
		return "", false, false
	}
	body = strings.TrimSpace(trimmed[4:])
	return body, body != "", true
}

// parseRippleCmd matches `(?s)^/ripple\s+(.+)$` with non-empty trimmed goal.
func parseRippleCmd(input string) (string, bool) {
	if !strings.HasPrefix(input, "/ripple") || len(input) <= 7 || !isASCIIWhitespace(input[7]) {
		return "", false
	}
	i := 8
	for i < len(input) && isASCIIWhitespace(input[i]) {
		i++
	}
	goal := strings.TrimSpace(input[i:])
	if goal == "" {
		return "", false
	}
	return goal, true
}

// parseAskCmd matches `(?s)^/ask\s+([a-zA-Z0-9_-]+)\s+(.+)$`.
func parseAskCmd(input string) (string, string, bool) {
	if !strings.HasPrefix(input, "/ask") || len(input) <= 4 || !isASCIIWhitespace(input[4]) {
		return "", "", false
	}
	i := 5
	for i < len(input) && isASCIIWhitespace(input[i]) {
		i++
	}
	idStart := i
	for i < len(input) {
		c := input[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			i++
			continue
		}
		break
	}
	if i == idStart || i >= len(input) || !isASCIIWhitespace(input[i]) {
		return "", "", false
	}
	targetID := input[idStart:i]
	for i < len(input) && isASCIIWhitespace(input[i]) {
		i++
	}
	if i >= len(input) {
		return "", "", false
	}
	return targetID, input[i:], true
}

// parseMentionBot matches `(?s)^@([A-Za-z0-9_.-]+)\s+(.+)$`.
func parseMentionBot(input string) (string, string, bool) {
	if len(input) < 3 || input[0] != '@' {
		return "", "", false
	}
	i := 1
	for i < len(input) {
		c := input[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-' {
			i++
			continue
		}
		break
	}
	if i == 1 || i >= len(input) || !isASCIIWhitespace(input[i]) {
		return "", "", false
	}
	targetID := input[1:i]
	for i < len(input) && isASCIIWhitespace(input[i]) {
		i++
	}
	if i >= len(input) {
		return "", "", false
	}
	return targetID, input[i:], true
}

type callerTaskIDCtxKey struct{}
type callerBotIDCtxKey struct{}

func WithCallerTaskID(ctx context.Context, taskID string) context.Context {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return ctx
	}
	return context.WithValue(ctx, callerTaskIDCtxKey{}, taskID)
}
func callerTaskIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(callerTaskIDCtxKey{}).(string)
	return strings.TrimSpace(v)
}
func WithCallerBotID(ctx context.Context, botID string) context.Context {
	if botID = strings.TrimSpace(botID); botID == "" {
		return ctx
	}
	return context.WithValue(ctx, callerBotIDCtxKey{}, botID)
}
func callerBotIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(callerBotIDCtxKey{}).(string)
	return strings.TrimSpace(v)
}
func (h *Hub) recordTaskHop(_, taskID string, hop int) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return
	}
	h.hopsMu.Lock()
	if h.taskHops == nil {
		h.taskHops = make(map[string]int)
	}
	h.taskHops[taskID] = max(0, hop)
	h.hopsMu.Unlock()
}
func (h *Hub) clearTaskHop(_, taskID string) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return
	}
	h.hopsMu.Lock()
	delete(h.taskHops, taskID)
	h.hopsMu.Unlock()
}
func (h *Hub) setActiveBotHop(botID string, hop int) {
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return
	}
	h.hopsMu.Lock()
	if h.hops == nil {
		h.hops = make(map[string]int)
	}
	h.hops[botID] = max(0, hop)
	h.hopsMu.Unlock()
}
func (h *Hub) raiseActiveBotHop(botID string, hop int) {
	botID = strings.TrimSpace(botID)
	if botID == "" || hop <= 0 {
		return
	}
	h.hopsMu.Lock()
	if h.hops == nil {
		h.hops = make(map[string]int)
	}
	if cur, ok := h.hops[botID]; !ok || hop > cur {
		h.hops[botID] = hop
	}
	h.hopsMu.Unlock()
}
func (h *Hub) clearActiveBotHop(botID string) {
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return
	}
	h.hopsMu.Lock()
	delete(h.hops, botID)
	h.hopsMu.Unlock()
}
func (h *Hub) activeTaskHop(taskID string) (int, bool) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return 0, false
	}
	h.hopsMu.Lock()
	if th, ok := h.taskHops[taskID]; ok {
		h.hopsMu.Unlock()
		return max(0, th), true
	}
	h.hopsMu.Unlock()
	h.tasksMu.Lock()
	if pr := h.activeTaskRunLocked(taskID); pr != nil {
		hop := max(0, pr.hop)
		h.tasksMu.Unlock()
		return hop, true
	}
	h.tasksMu.Unlock()
	return 0, false
}
func (h *Hub) HasActiveCallerHop(fromBotID, callerTaskID string) bool {
	fromBotID, callerTaskID = strings.TrimSpace(fromBotID), strings.TrimSpace(callerTaskID)
	h.hopsMu.Lock()
	defer h.hopsMu.Unlock()
	if callerTaskID != "" {
		_, ok := h.taskHops[callerTaskID]
		return ok
	}
	if fromBotID != "" {
		_, ok := h.hops[fromBotID]
		return ok
	}
	return false
}
func (h *Hub) effectiveCallerHop(fromBotID, callerTaskID string, suppliedHop int) int {
	fromBotID, callerTaskID = strings.TrimSpace(fromBotID), strings.TrimSpace(callerTaskID)
	h.hopsMu.Lock()
	defer h.hopsMu.Unlock()
	if callerTaskID != "" {
		if th, ok := h.taskHops[callerTaskID]; ok {
			return max(0, th)
		}
		hop := max(0, suppliedHop)
		if fromBotID != "" {
			if active, ok := h.hops[fromBotID]; ok && active > hop {
				hop = active
			}
		}
		return hop
	}
	if fromBotID != "" {
		if active, ok := h.hops[fromBotID]; ok {
			return max(0, active)
		}
	}
	return max(0, suppliedHop)
}
func (h *Hub) enterSyncCall(fromBotID, toBotID string) error {
	fromBotID, toBotID = strings.TrimSpace(fromBotID), strings.TrimSpace(toBotID)
	if fromBotID == "" || toBotID == "" {
		return nil
	}
	h.hopsMu.Lock()
	defer h.hopsMu.Unlock()
	visited, queue := map[string]bool{toBotID: true}, []string{toBotID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for next, cnt := range h.activeSyncCalls[cur] {
			if cnt <= 0 {
				continue
			}
			if next == fromBotID {
				return fmt.Errorf("synchronous bot-to-bot cycle detected (%s <-> %s); use async=true to avoid deadlock", fromBotID, toBotID)
			}
			if !visited[next] {
				visited[next] = true
				queue = append(queue, next)
			}
		}
	}
	if h.activeSyncCalls == nil {
		h.activeSyncCalls = make(map[string]map[string]int)
	}
	if h.activeSyncCalls[fromBotID] == nil {
		h.activeSyncCalls[fromBotID] = make(map[string]int)
	}
	h.activeSyncCalls[fromBotID][toBotID]++
	return nil
}
func (h *Hub) leaveSyncCall(fromBotID, toBotID string) {
	fromBotID, toBotID = strings.TrimSpace(fromBotID), strings.TrimSpace(toBotID)
	if fromBotID == "" || toBotID == "" {
		return
	}
	h.hopsMu.Lock()
	if m := h.activeSyncCalls[fromBotID]; m != nil {
		m[toBotID]--
		if m[toBotID] <= 0 {
			delete(m, toBotID)
		}
		if len(m) == 0 {
			delete(h.activeSyncCalls, fromBotID)
		}
	}
	h.hopsMu.Unlock()
}
func (h *Hub) currentMessageTurnContext(botID string) (string, int) {
	var (
		sessID string
		turn   int
	)
	h.lanesMu.RLock()
	lane := h.lanes[botID]
	h.lanesMu.RUnlock()
	if lane != nil {
		lane.turnMu.Lock()
		sessID, turn = lane.activeSessionID, lane.activeTurn
		lane.turnMu.Unlock()
	}
	if sessID == "" && h.store != nil {
		if rec, ok := h.store.Get(botID); ok {
			sessID, turn = rec.ID, rec.TurnCount
		}
	}
	return sessID, turn
}
func isHumanAuthoredUserMessage(msg state.ChatMessage) bool {
	if msg.Role != "user" || strings.TrimSpace(msg.BotID) == "" || strings.TrimSpace(msg.ID) == "" {
		return false
	}
	src := strings.ToLower(strings.TrimSpace(msg.From))
	if src == "webhook" ||
		src == "auto_compact" || src == "pebble_compact" ||
		src == "routine" || strings.HasPrefix(src, "routine:") ||
		src == "schedule" || strings.HasPrefix(src, "schedule:") ||
		src == "task" || strings.HasPrefix(src, "task:") ||
		src == "ripple" || strings.HasPrefix(src, "ripple:") ||
		src == "system" || strings.HasPrefix(src, "system:") ||
		strings.HasPrefix(src, "bot:") || strings.HasPrefix(src, "bot_reply:") ||
		src == "card" || strings.HasPrefix(src, "card:") ||
		src == "terminal" || strings.HasPrefix(src, "terminal:") {
		return false
	}
	return true
}

func (h *Hub) appendMessage(msg state.ChatMessage) state.ChatMessage {
	return h.appendMessageWithPushAlert(msg, false)
}
func (h *Hub) appendMessageWithPushAlert(msg state.ChatMessage, forcePushAlert bool) state.ChatMessage {
	if strings.TrimSpace(msg.OriginHost) == "" {
		msg.OriginHost = h.HostID()
	}
	var (
		saved state.ChatMessage
		err   error
	)
	if h.store != nil {
		if saved, err = h.store.AppendMessage(msg); err == nil {
			h.onSessionMessageAppended(saved)
			h.enqueueEventLogMessage(saved, true)
		}
	} else if h.messages != nil {
		if saved, err = h.messages.Append(msg); err == nil {
			h.bumpFallbackMessageVersion(saved.BotID)
		}
	} else {
		return msg
	}
	if err != nil {
		return msg
	}
	if saved.Role != "internal" {
		mode := pushModeNormal
		if forcePushAlert {
			mode = pushModeForceAlert
		}
		h.broadcastInternalWithMode(Event{Type: "message", BotID: saved.BotID, Payload: saved}, mode)
		isLocalOrigin := strings.EqualFold(strings.TrimSpace(saved.OriginHost), strings.TrimSpace(h.HostID()))
		if isLocalOrigin {
			if isVisibleForPrediction(saved) {
				h.clearStaleComposerPredictionOnMessage(saved.BotID, saved.SessionID, saved.ID)
			}
			h.notifyLocalSyncChange("messages", saved.ID)
			if isHumanAuthoredUserMessage(saved) {
				_, _ = h.MarkBotRead(saved.BotID, saved.ID, saved.CreatedAt, false)
			}
		}
	}
	return saved
}

type eventLogMirrorJob struct {
	bridge      *state.EventLogBridge
	msg         state.ChatMessage
	recordMedia bool
	mediaDir    string
	flushCh     chan struct{}
}

const (
	maxEventLogMirrorPending = 4096
	maxEventLogMirrorBatch   = 64
)

func (h *Hub) enqueueEventLogMessage(msg state.ChatMessage, recordMedia bool) {
	if h == nil {
		return
	}
	bridge := h.EventLogBridge()
	if bridge == nil {
		return
	}
	var mediaDir string
	if recordMedia && len(msg.Media) > 0 {
		mediaDir = h.MediaDir()
	}
	h.eventLogMirrorMu.Lock()
	if h.eventLogMirrorClosed {
		h.eventLogMirrorMu.Unlock()
		return
	}
	if h.eventLogMirrorCond == nil {
		h.eventLogMirrorCond = sync.NewCond(&h.eventLogMirrorMu)
	}
	if !h.eventLogMirrorRunning {
		h.eventLogMirrorRunning = true
		done := make(chan struct{})
		h.eventLogMirrorDone = done
		go h.runEventLogMirrorWorker(done)
	}
	if len(h.eventLogMirrorPending) >= maxEventLogMirrorPending {
		for i := range h.eventLogMirrorPending {
			if h.eventLogMirrorPending[i].flushCh == nil {
				h.eventLogMirrorPending = append(h.eventLogMirrorPending[:i], h.eventLogMirrorPending[i+1:]...)
				break
			}
		}
	}
	h.eventLogMirrorPending = append(h.eventLogMirrorPending, eventLogMirrorJob{
		bridge:      bridge,
		msg:         msg,
		recordMedia: recordMedia,
		mediaDir:    mediaDir,
	})
	h.eventLogMirrorCond.Signal()
	h.eventLogMirrorMu.Unlock()
}

// FlushEventLog waits until all EventLog mirror jobs enqueued prior to this
// call have been written, or until ctx is canceled.
func (h *Hub) FlushEventLog(ctx context.Context) error {
	if h == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	h.eventLogMirrorMu.Lock()
	if !h.eventLogMirrorRunning || (len(h.eventLogMirrorPending) == 0 && !h.eventLogMirrorInFlight) {
		h.eventLogMirrorMu.Unlock()
		return nil
	}
	ch := make(chan struct{})
	h.eventLogMirrorPending = append(h.eventLogMirrorPending, eventLogMirrorJob{flushCh: ch})
	h.eventLogMirrorCond.Signal()
	h.eventLogMirrorMu.Unlock()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// encodeChatMessageMirrorEvent builds an eventlog.LocalEventInput whose
// StreamID, Kind, and EntityPayload bytes are 100% identical to
// state.EventLogBridge.RecordMessage.
func encodeChatMessageMirrorEvent(bridge *state.EventLogBridge, msg state.ChatMessage) (eventlog.LocalEventInput, bool) {
	if bridge == nil || strings.TrimSpace(msg.ID) == "" || strings.TrimSpace(msg.BotID) == "" {
		return eventlog.LocalEventInput{}, false
	}
	if strings.TrimSpace(msg.OriginHost) == "" {
		msg.OriginHost = bridge.OriginHost()
	}
	if strings.TrimSpace(msg.CreatedAt) == "" {
		msg.CreatedAt = time.Now().UTC().Format(state.FixedWidthUTCFormat)
	} else {
		msg.CreatedAt = state.NormalizeTimestampUTC(msg.CreatedAt)
	}
	msgJSON, err := json.Marshal(msg)
	if err != nil {
		return eventlog.LocalEventInput{}, false
	}
	payload, err := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
		EntityID:   msg.ID,
		OriginHost: msg.OriginHost,
		Data:       msgJSON,
	})
	if err != nil {
		return eventlog.LocalEventInput{}, false
	}
	return eventlog.LocalEventInput{
		StreamID: state.MessageStreamID(msg.BotID),
		Kind:     state.EventKindMsgAppended,
		Payload:  payload,
	}, true
}

func flushEventLogMirrorGroup(bridge *state.EventLogBridge, msgs []state.ChatMessage, inputs []eventlog.LocalEventInput, mediaJobs []eventLogMirrorJob) {
	if bridge == nil {
		return
	}
	timeout := 2 * time.Second
	if extra := time.Duration(len(msgs)+len(mediaJobs)) * 100 * time.Millisecond; extra > timeout {
		timeout = extra
	}
	if timeout > 10*time.Second {
		timeout = 10 * time.Second
	}
	evCtx, evCancel := context.WithTimeout(context.Background(), timeout)
	defer evCancel()
	if len(msgs) == 1 {
		_, _ = bridge.RecordMessage(evCtx, msgs[0])
	} else if len(msgs) > 1 {
		inputs = inputs[:0]
		for _, m := range msgs {
			if evIn, ok := encodeChatMessageMirrorEvent(bridge, m); ok {
				inputs = append(inputs, evIn)
			}
		}
		if len(inputs) > 0 {
			if evLog := bridge.Log(); evLog != nil {
				_, _ = evLog.AppendLocalBatch(evCtx, inputs)
			}
		}
	}
	for _, job := range mediaJobs {
		for _, m := range job.msg.Media {
			_, _, _ = bridge.RecordMediaBlob(evCtx, job.mediaDir, m)
		}
	}
}

func (h *Hub) runEventLogMirrorWorker(done chan struct{}) {
	defer close(done)
	var (
		batch      []eventLogMirrorJob
		msgs       []state.ChatMessage
		inputs     []eventlog.LocalEventInput
		mediaJobs  []eventLogMirrorJob
		flushChans []chan struct{}
	)
	for {
		h.eventLogMirrorMu.Lock()
		h.eventLogMirrorInFlight = false
		for len(h.eventLogMirrorPending) == 0 && !h.eventLogMirrorClosed {
			h.eventLogMirrorCond.Wait()
		}
		if len(h.eventLogMirrorPending) == 0 && h.eventLogMirrorClosed {
			h.eventLogMirrorRunning = false
			h.eventLogMirrorMu.Unlock()
			return
		}
		n := len(h.eventLogMirrorPending)
		if n > maxEventLogMirrorBatch {
			n = maxEventLogMirrorBatch
		}
		batch = append(batch[:0], h.eventLogMirrorPending[:n]...)
		if n == len(h.eventLogMirrorPending) {
			clear(h.eventLogMirrorPending)
			h.eventLogMirrorPending = h.eventLogMirrorPending[:0]
		} else {
			rem := copy(h.eventLogMirrorPending, h.eventLogMirrorPending[n:])
			clear(h.eventLogMirrorPending[rem:])
			h.eventLogMirrorPending = h.eventLogMirrorPending[:rem]
		}
		h.eventLogMirrorInFlight = true
		h.eventLogMirrorMu.Unlock()

		var curBridge *state.EventLogBridge
		msgs = msgs[:0]
		mediaJobs = mediaJobs[:0]
		flushChans = flushChans[:0]

		for _, job := range batch {
			if job.flushCh != nil {
				// Commit any accumulated events before releasing the flush barrier
				// so FlushEventLog guarantees all prior enqueued jobs are durable.
				if curBridge != nil && (len(msgs) > 0 || len(mediaJobs) > 0) {
					flushEventLogMirrorGroup(curBridge, msgs, inputs, mediaJobs)
					msgs = msgs[:0]
					mediaJobs = mediaJobs[:0]
					curBridge = nil
				}
				flushChans = append(flushChans, job.flushCh)
				continue
			}
			if job.bridge == nil {
				continue
			}
			// Release any prior flush barriers before starting work on jobs
			// enqueued after them, preserving strict barrier ordering.
			for _, ch := range flushChans {
				close(ch)
			}
			flushChans = flushChans[:0]

			if curBridge != nil && job.bridge != curBridge {
				flushEventLogMirrorGroup(curBridge, msgs, inputs, mediaJobs)
				msgs = msgs[:0]
				mediaJobs = mediaJobs[:0]
			}
			curBridge = job.bridge
			msgs = append(msgs, job.msg)
			if job.recordMedia && len(job.msg.Media) > 0 && job.mediaDir != "" {
				mediaJobs = append(mediaJobs, job)
			}
		}
		if curBridge != nil && (len(msgs) > 0 || len(mediaJobs) > 0) {
			flushEventLogMirrorGroup(curBridge, msgs, inputs, mediaJobs)
		}
		for _, ch := range flushChans {
			close(ch)
		}
	}
}

func (h *Hub) closeEventLogMirror() {
	if h == nil {
		return
	}
	h.eventLogMirrorMu.Lock()
	if h.eventLogMirrorClosed {
		h.eventLogMirrorMu.Unlock()
		return
	}
	h.eventLogMirrorClosed = true
	const maxShutdownDrain = 64
	if len(h.eventLogMirrorPending) > maxShutdownDrain {
		trimmed := make([]eventLogMirrorJob, 0, maxShutdownDrain)
		for _, job := range h.eventLogMirrorPending {
			if job.flushCh != nil {
				close(job.flushCh)
			}
		}
		start := len(h.eventLogMirrorPending) - maxShutdownDrain
		for _, job := range h.eventLogMirrorPending[start:] {
			if job.flushCh == nil {
				trimmed = append(trimmed, job)
			}
		}
		h.eventLogMirrorPending = trimmed
	}
	done := h.eventLogMirrorDone
	if h.eventLogMirrorCond != nil {
		h.eventLogMirrorCond.Broadcast()
	}
	h.eventLogMirrorMu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}
func (h *Hub) publishUpdatedMessage(updated state.ChatMessage) {
	h.enqueueEventLogMessage(updated, false)
	h.broadcast(Event{Type: "message_updated", BotID: updated.BotID, Payload: updated})
	h.notifyLocalSyncChange("messages", updated.ID)
}
func (h *Hub) updateMessageMeta(msgID string, tools []string, durationMs int64, costUSD float64, inTok, outTok int, cacheToks ...int) {
	if msgID == "" || h.store == nil {
		return
	}
	updated, ok, err := h.store.UpdateMessageMeta(msgID, tools, durationMs, costUSD, inTok, outTok, cacheToks...)
	if err != nil || !ok {
		return
	}
	h.InvalidateBotStatusCache(updated.BotID)
	h.publishUpdatedMessage(updated)
}
func (h *Hub) updateMessageTurnMeta(msgID string, meta state.MessageTurnMeta) {
	if msgID == "" || h.store == nil {
		return
	}
	updated, ok, err := h.store.UpdateMessageTurnMeta(msgID, meta)
	if err != nil || !ok {
		return
	}
	h.InvalidateBotStatusCache(updated.BotID)
	h.publishUpdatedMessage(updated)
}
func (h *Hub) appendInternalMessage(msg state.ChatMessage) state.ChatMessage {
	if msg.Role = "internal"; h.store != nil {
		if saved, err := h.store.AppendMessage(msg); err == nil {
			return saved
		}
		return msg
	}
	if h.messages != nil {
		if saved, err := h.messages.Append(msg); err == nil {
			h.bumpFallbackMessageVersion(saved.BotID)
			return saved
		}
	}
	return msg
}
func (h *Hub) CollabMessages(botID, peerID string, limit int) ([]state.ChatMessage, error) {
	h.lanesMu.RLock()
	_, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("bot %q not found", botID)
	}
	if strings.TrimSpace(peerID) == "" {
		return nil, fmt.Errorf("peerId is required")
	}
	if h.store != nil {
		return h.store.ListCollabMessages(botID, peerID, limit)
	}
	if h.messages == nil {
		return []state.ChatMessage{}, nil
	}
	return h.messages.ListCollab(botID, peerID, limit)
}

var ErrSubBotOutboundForbidden = errors.New("send_message is unavailable in sub-bot sessions; reply directly in ordinary text or post updates via ripple_post")

func (h *Hub) taskCanSendOutbound(taskID string) (string, bool) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return "", false
	}
	h.tasksMu.Lock()
	run := h.activeTaskRunLocked(taskID)
	h.tasksMu.Unlock()
	if run != nil {
		kind := strings.TrimSpace(run.kind)
		allowed := strings.EqualFold(kind, state.TaskKindRoutine) ||
			(strings.EqualFold(kind, state.TaskKindWorker) && strings.TrimSpace(run.replyToBotID) != "" && strings.TrimSpace(run.rippleID) == "")
		return kind, allowed
	}
	if h.store != nil {
		if t, found, err := h.store.GetBotTask(taskID); err == nil && found {
			kind := strings.TrimSpace(t.Kind)
			allowed := strings.EqualFold(kind, state.TaskKindRoutine) ||
				(strings.EqualFold(kind, state.TaskKindWorker) && strings.TrimSpace(t.ReplyToBotID) != "" && strings.TrimSpace(t.RippleID) == "")
			return kind, allowed
		}
	}
	return "", false
}
func (h *Hub) TaskOutboundSentCount(taskID string) int {
	taskID = strings.TrimSpace(taskID)
	if h == nil || taskID == "" {
		return 0
	}
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	if st := h.getTaskStateLocked(taskID); st != nil {
		return st.outboundSent
	}
	return 0
}
func (h *Hub) TaskCardSentCount(taskID string) int {
	taskID = strings.TrimSpace(taskID)
	if h == nil || taskID == "" {
		return 0
	}
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	if st := h.getTaskStateLocked(taskID); st != nil {
		return st.cardSent
	}
	return 0
}
func (h *Hub) clearTaskDeliveryCounters(taskID string) {
	taskID = strings.TrimSpace(taskID)
	if h == nil || taskID == "" {
		return
	}
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	st := h.getTaskStateLocked(taskID)
	if st == nil {
		return
	}
	st.outboundSent = 0
	st.cardSent = 0
	h.gcTaskStateLocked(taskID)
}
func (h *Hub) ConsumeTaskOutboundSent(taskID string) int {
	taskID = strings.TrimSpace(taskID)
	if h == nil || taskID == "" {
		return 0
	}
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	st := h.getTaskStateLocked(taskID)
	if st == nil {
		return 0
	}
	n := st.outboundSent
	st.outboundSent = 0
	h.gcTaskStateLocked(taskID)
	return n
}
func (h *Hub) SendOutboundMessage(botID, text string, images []OutboundImage, files ...OutboundFile) (state.ChatMessage, error) {
	return h.sendOutboundMessage(botID, "", text, images, files...)
}
func (h *Hub) SendOutboundMessageDetached(botID, text string, images []OutboundImage, files ...OutboundFile) (state.ChatMessage, error) {
	return h.sendOutboundMessage(botID, "detached", text, images, files...)
}
func (h *Hub) SendOutboundMessageForTask(botID, taskID, text string, images []OutboundImage, files ...OutboundFile) (state.ChatMessage, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return h.sendOutboundMessage(botID, "", text, images, files...)
	}
	_, allowed := h.taskCanSendOutbound(taskID)
	if !allowed {
		return state.ChatMessage{}, ErrSubBotOutboundForbidden
	}
	msg, err := h.sendOutboundMessage(botID, taskID, text, images, files...)
	if err != nil {
		return state.ChatMessage{}, err
	}
	h.tasksMu.Lock()
	h.taskStateLocked(taskID).outboundSent++
	h.tasksMu.Unlock()
	return msg, nil
}
func (h *Hub) sendOutboundMessage(botID, taskID, text string, images []OutboundImage, files ...OutboundFile) (state.ChatMessage, error) {
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	laneBot := config.BotConfig{}
	if ok {
		laneBot = lane.bot
	}
	h.lanesMu.RUnlock()
	if !ok {
		return state.ChatMessage{}, fmt.Errorf("bot %q not found", botID)
	}
	if strings.TrimSpace(text) == "" && len(images) == 0 && len(files) == 0 {
		return state.ChatMessage{}, fmt.Errorf("text, images, or files is required")
	}
	var media []state.MessageMedia
	for _, img := range images {
		m, err := h.SaveOutboundImage(laneBot.Workspace, img)
		if err != nil {
			return state.ChatMessage{}, err
		}
		media = append(media, m)
	}
	for _, f := range files {
		m, err := h.SaveOutboundFile(laneBot.Workspace, f)
		if err != nil {
			return state.ChatMessage{}, err
		}
		media = append(media, m)
	}
	lane.turnMu.Lock()
	sessID, turn := lane.activeSessionID, lane.activeTurn
	lane.turnMu.Unlock()
	if sessID == "" && h.store != nil {
		if sess, err := h.store.EnsureActiveSession(botID, laneBot.Harness, laneBot.Model); err == nil {
			h.onActiveSessionEnsured(botID, sess, laneBot.Harness, laneBot.Model)
			sessID, turn = sess.ID, sess.TurnCount
		}
	}
	outboundMsg := state.ChatMessage{BotID: botID, SessionID: sessID, Turn: turn, Role: "assistant", From: "bot:" + botID, Text: text, Media: media}
	if taskID != "" {
		outboundMsg.Tools = []string{"send_message"}
	}
	saved := h.appendBoundaryMessageAndCheckpointWithPushAlert(botID, outboundMsg, true)
	if taskID == "" {
		lane.turnMu.Lock()
		lane.turnLastMsgID = saved.ID
		if trimmed := strings.TrimSpace(text); trimmed != "" {
			lane.turnSentTexts = append(lane.turnSentTexts, trimmed)
		}
		lane.turnMu.Unlock()
		lane.turnSentCount.Add(1)
		lane.recordUserOutbound()
	}
	h.markLaneInitialRead(lane)
	return saved, nil
}
func (h *Hub) bumpFallbackMessageVersion(botID string) {
	if h == nil {
		return
	}
	if botID = strings.TrimSpace(botID); botID == "" {
		return
	}
	h.msgVerMu.RLock()
	c := h.msgVers[botID]
	h.msgVerMu.RUnlock()
	if c == nil {
		h.msgVerMu.Lock()
		if h.msgVers == nil {
			h.msgVers = make(map[string]*atomic.Uint64)
		}
		if c = h.msgVers[botID]; c == nil {
			c = &atomic.Uint64{}
			h.msgVers[botID] = c
		}
		h.msgVerMu.Unlock()
	}
	c.Add(1)
}
func (h *Hub) MessagesVersion(botID string) (string, uint64, error) {
	epoch, ver, _, err := h.MessagesVersions(botID)
	return epoch, ver, err
}
func (h *Hub) MessagesVersions(botID string) (string, uint64, uint64, error) {
	h.lanesMu.RLock()
	_, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return "", 0, 0, fmt.Errorf("bot %q not found", botID)
	}
	if h.store != nil {
		epoch, ver, rewriteVer := h.store.BotMessageVersions(botID)
		return epoch, ver, rewriteVer, nil
	}
	var ver uint64
	h.msgVerMu.RLock()
	if c := h.msgVers[botID]; c != nil {
		ver = c.Load()
	}
	h.msgVerMu.RUnlock()
	return h.msgVerEpoch, ver, ver, nil
}
func (h *Hub) Messages(botID string, limit int) ([]state.ChatMessage, error) {
	h.lanesMu.RLock()
	_, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("bot %q not found", botID)
	}
	if h.store != nil {
		return h.store.ListMessages(botID, limit)
	}
	if h.messages == nil {
		return []state.ChatMessage{}, nil
	}
	return h.messages.List(botID, limit)
}
func (h *Hub) MessagesPage(botID string, opts state.MessagePageOptions) (state.MessagePageResult, error) {
	h.lanesMu.RLock()
	_, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return state.MessagePageResult{}, fmt.Errorf("bot %q not found", botID)
	}
	if h.store != nil {
		return h.store.ListMessagesPage(botID, opts)
	}
	if h.messages == nil {
		return state.MessagePageResult{Messages: []state.ChatMessage{}}, nil
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 200
	}
	msgs, err := h.messages.List(botID, limit)
	if err != nil {
		return state.MessagePageResult{}, err
	}
	res := state.MessagePageResult{Messages: msgs}
	if len(msgs) > 0 {
		res.OldestID = msgs[0].ID
		res.NewestID = msgs[len(msgs)-1].ID
	}
	return res, nil
}
func (h *Hub) handleInstantInput(botID, input string, opts SendOptions) (*harness.TurnResult, bool, error) {
	if input == "" && len(opts.MediaIDs) == 0 {
		rec, _ := h.store.Get(botID)
		return &harness.TurnResult{BotID: botID, SessionID: rec.SessionID}, true, nil
	}
	if _, hasBody, ok := parseNewSessionCmd(input); ok && !hasBody && len(opts.MediaIDs) == 0 {
		res, err := h.RotateSession(botID, "", false)
		if err != nil {
			return nil, true, err
		}
		text := "No active session to rotate."
		if res.Rotated {
			text = fmt.Sprintf("Session rotated (previous: %s). The next turn will start a new session.", res.SessionID)
		}
		return &harness.TurnResult{BotID: botID, SessionID: res.SessionID, Text: text}, true, nil
	}
	switch input {
	case "/status":
		sts, err := h.Status(botID)
		if err != nil {
			return nil, true, err
		}
		st := sts[0]
		sessID := "(not started yet)"
		turns := 0
		cost := 0.0
		sessModel := ""
		if st.Session != nil {
			sessID, turns, cost = st.Session.SessionID, st.Session.TurnCount, st.Session.TotalCostUSD
			sessModel = strings.TrimSpace(st.Session.Model)
		}
		stateStr := "idle"
		if st.Busy {
			stateStr = "busy"
		}
		harnessID := strings.TrimSpace(st.Harness)
		if harnessID == "" && h.cfg != nil {
			harnessID = strings.TrimSpace(h.cfg.DefaultHarness)
		}
		modelStr := strings.TrimSpace(st.Model)
		if modelStr == "" {
			modelStr = sessModel
		}
		if modelStr == "" && h.cfg != nil {
			if harnessID != "" {
				modelStr = strings.TrimSpace(h.cfg.DefaultModels[harnessID])
			}
			if modelStr == "" {
				modelStr = strings.TrimSpace(h.cfg.DefaultModel)
			}
		}
		modelStr = cmp.Or(modelStr, "(default)")
		engineLine := ""
		if harnessID != "" {
			engineLine = fmt.Sprintf("\nEngine: %s", harnessID)
		}
		projLine := ""
		if st.ProjectTarget != "" {
			projLine = fmt.Sprintf("\nProject: %s", st.ProjectTarget)
		}
		text := fmt.Sprintf("Bot: %s (%s)\nWorkspace: %s%s%s\nModel: %s\nSession: %s\nTurns: %d | Cost: $%.4f\nQueue: %s (pending: %d)", st.Name, st.ID, st.Workspace, projLine, engineLine, modelStr, sessID, turns, cost, stateStr, st.Queued)
		return &harness.TurnResult{BotID: botID, SessionID: sessID, Text: text}, true, nil
	case "/reset":
		prev, existed, err := h.ResetSession(botID)
		if err != nil {
			return nil, true, err
		}
		text := "No active session to reset."
		notice := &harness.TurnNotice{Code: state.NoticeSessionResetNone}
		if existed {
			text = fmt.Sprintf("Session reset (previous: %s). Workspace & memory/ are preserved.", prev.SessionID)
			notice = &harness.TurnNotice{Code: state.NoticeSessionReset, Params: map[string]string{"sessionId": prev.SessionID}}
		}
		return &harness.TurnResult{BotID: botID, Text: text, Notice: notice}, true, nil
	case "/clear":
		prev, existed, err := h.ClearSession(botID)
		if err != nil {
			return nil, true, err
		}
		text := "No active session to clear."
		notice := &harness.TurnNotice{Code: state.NoticeSessionClearedNone}
		if existed {
			text = fmt.Sprintf("Session cleared (previous: %s). No handoff carried forward.", prev.SessionID)
			notice = &harness.TurnNotice{Code: state.NoticeSessionCleared, Params: map[string]string{"sessionId": prev.SessionID}}
		}
		return &harness.TurnResult{BotID: botID, Text: text, Notice: notice}, true, nil
	case "/bots":
		sts, _ := h.Status("")
		var lines []string
		for _, st := range sts {
			tag := "new"
			if st.Session != nil {
				tag = fmt.Sprintf("turns=%d", st.Session.TurnCount)
			}
			desc := st.Description
			desc = cmp.Or(desc, "no description")
			lines = append(lines, fmt.Sprintf("- %s (%s): %s [%s]", st.ID, st.Name, desc, tag))
		}
		rec, _ := h.store.Get(botID)
		return &harness.TurnResult{BotID: botID, SessionID: rec.SessionID, Text: strings.Join(lines, "\n")}, true, nil
	}
	if input == "/mode" || strings.HasPrefix(input, "/mode ") || strings.HasPrefix(input, "/mode\t") {
		arg := strings.TrimSpace(strings.TrimPrefix(input, "/mode"))
		bot, ok := h.GetBot(botID)
		if !ok {
			return nil, true, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
		runner, err := h.registry.Get(bot.Harness)
		if err != nil {
			return nil, true, err
		}
		caps := harness.CapabilitiesOf(runner)
		rec, _ := h.store.Get(botID)
		if arg == "" {
			text := fmt.Sprintf("Current permission mode: %s\nAvailable modes: %s", bot.EffectivePermissionMode(), strings.Join(caps.Modes, ", "))
			return &harness.TurnResult{BotID: botID, SessionID: rec.SessionID, Text: text}, true, nil
		}
		norm, err := config.NormalizePermissionMode(arg)
		if err != nil || norm == "" {
			return nil, true, fmt.Errorf("invalid permission mode %q (available: %s)", arg, strings.Join(caps.Modes, ", "))
		}
		st, err := h.UpdateBot(botID, BotUpdate{PermissionMode: &norm})
		if err != nil {
			return nil, true, err
		}
		return &harness.TurnResult{
			BotID:     botID,
			SessionID: rec.SessionID,
			Text:      fmt.Sprintf("Switched %s permission mode to %s.", st.Name, st.PermissionMode),
			Notice:    &harness.TurnNotice{Code: state.NoticeModeSwitched, Params: map[string]string{"name": st.Name, "mode": st.PermissionMode}},
		}, true, nil
	}
	if input == "/project" || strings.HasPrefix(input, "/project ") || strings.HasPrefix(input, "/project\t") {
		arg := strings.TrimSpace(strings.TrimPrefix(input, "/project"))
		bot, ok := h.GetBot(botID)
		if !ok {
			return nil, true, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
		rec, _ := h.store.Get(botID)
		if arg == "" {
			focus, _ := h.GetBotProjectFocus(botID)
			cur := focus.EffectiveTarget
			if cur == "" {
				cur = "(none)"
			} else if focus.ActiveScope != "" {
				cur = fmt.Sprintf("%s (%s)", cur, focus.ActiveScope)
			}
			var lines []string
			lines = append(lines, fmt.Sprintf("Focused project: %s", cur))
			if projs, _ := h.ListProjects(context.Background()); len(projs) == 0 {
				lines = append(lines, "Registered projects: (none)")
			} else {
				lines = append(lines, "Registered projects:")
				for _, pv := range projs {
					var mountDescs []string
					for _, m := range pv.Mounts {
						stateLabel := "offline"
						if m.Online {
							stateLabel = "online"
						}
						mountDescs = append(mountDescs, fmt.Sprintf("%s (%s)", m.NodeID, stateLabel))
					}
					if len(mountDescs) > 0 {
						lines = append(lines, fmt.Sprintf("- %s: %s", pv.Config.ID, strings.Join(mountDescs, ", ")))
					} else {
						lines = append(lines, fmt.Sprintf("- %s (no mounts)", pv.Config.ID))
					}
				}
			}
			lines = append(lines, "Usage: /project [--session] <projectId>[@<nodeId>] | /project off")
			return &harness.TurnResult{BotID: botID, SessionID: rec.SessionID, Text: strings.Join(lines, "\n")}, true, nil
		}
		includeCtx := false
		if strings.EqualFold(arg, "off") || strings.EqualFold(arg, "clear") || strings.EqualFold(arg, "none") {
			if _, err := h.SetBotProjectFocus(context.Background(), botID, SetBotProjectFocusRequest{Scope: ProjectFocusScopeAll, IncludeContext: &includeCtx}); err != nil {
				return nil, true, err
			}
			return &harness.TurnResult{BotID: botID, SessionID: rec.SessionID, Text: fmt.Sprintf("Cleared focused project for %s.", bot.Name)}, true, nil
		}
		fields, scope := strings.Fields(arg), ProjectFocusScopePersistent
		if len(fields) > 0 && (fields[0] == "--session" || fields[0] == "-s") {
			scope, fields = ProjectFocusScopeSession, fields[1:]
		}
		var targetExpr string
		if len(fields) == 1 {
			targetExpr = fields[0]
		} else if len(fields) == 2 && !strings.Contains(fields[0], "@") {
			targetExpr = fields[0] + "@" + fields[1]
		} else {
			return nil, true, errors.New("usage: /project [--session] <projectId>[@<nodeId>] | /project off")
		}
		focus, err := h.SetBotProjectFocus(context.Background(), botID, SetBotProjectFocusRequest{Target: targetExpr, Scope: scope, IncludeContext: &includeCtx})
		if err != nil {
			return nil, true, err
		}
		scopeNote := ""
		if scope == ProjectFocusScopeSession {
			scopeNote = " (current session only)"
		}
		return &harness.TurnResult{BotID: botID, SessionID: rec.SessionID, Text: fmt.Sprintf("Focused %s on project %s%s. Project rules and context will be injected on the next turn.", bot.Name, focus.EffectiveTarget, scopeNote)}, true, nil
	}
	if input == "/ripple" {
		var sessID string
		if h.store != nil {
			if rec, ok := h.store.Get(botID); ok {
				sessID = rec.SessionID
			}
		}
		return &harness.TurnResult{BotID: botID, SessionID: sessID, Text: h.formatBotRipplesStatus(botID)}, true, nil
	}
	return nil, false, nil
}
func (h *Hub) validateMessageBotTarget(fromBotID, toBotID string, hop int) error {
	if fromBotID == toBotID {
		return fmt.Errorf("bot %q cannot message itself", fromBotID)
	}
	if hop = h.effectiveCallerHop(fromBotID, "", hop); hop >= MaxBotHopDepth {
		return fmt.Errorf("bot-to-bot hop limit reached (%d); refusing to avoid runaway loop", MaxBotHopDepth)
	}
	if _, ok := h.GetBot(toBotID); !ok {
		return fmt.Errorf("target bot %q not found: %w", toBotID, ErrBotNotFound)
	}
	return nil
}
func (h *Hub) HandleInput(ctx context.Context, botID, rawInput string, opts SendOptions) (*harness.TurnResult, error) {
	clientMsgID, err := NormalizeClientMsgID(opts.ClientMsgID)
	if err != nil {
		return nil, err
	}
	opts.ClientMsgID = clientMsgID
	input := strings.TrimSpace(rawInput)
	if opts.ForwardedFrom != nil {
		if opts.ClientMsgID != "" {
			if _, found := h.findExistingBotClientMsg(botID, opts.ClientMsgID); found {
				return &harness.TurnResult{BotID: botID}, nil
			}
		}
		return h.Send(ctx, botID, input, opts)
	}
	if res, handled, err := h.handleInstantInput(botID, input, opts); handled {
		return res, err
	}
	if opts.ClientMsgID != "" {
		if _, found := h.findExistingBotClientMsg(botID, opts.ClientMsgID); found {
			return &harness.TurnResult{BotID: botID}, nil
		}
	}
	if body, hasBody, ok := parseNewSessionCmd(input); ok && (hasBody || len(opts.MediaIDs) > 0) {
		opts.rotateBeforeTurn = true
		return h.Send(ctx, botID, body, opts)
	}
	if harness.IsCompactCommand(input) {
		if bot, ok := h.GetBot(botID); ok {
			h.lanesMu.RLock()
			sc := bot.EffectiveSessionContext(h.cfg)
			h.lanesMu.RUnlock()
			if h.shouldInterceptSlashCompact(bot, sc) {
				focus := strings.TrimSpace(strings.TrimPrefix(input, "/compact"))
				return h.RunPebbleCompact(ctx, botID, focus)
			}
		}
	}
	if goal, ok := parseRippleCmd(input); ok {
		r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: botID, Goal: goal})
		if err != nil {
			return nil, err
		}
		sendOpts := opts
		sendOpts.displayText = input
		return h.Send(ctx, botID, buildCoordinatorDirectivePrompt(*r, goal), sendOpts)
	}
	askHop := opts.Hop
	if isUserDirectSource(opts) {
		askHop = 0
	}
	if targetID, forwarded, ok := parseAskCmd(input); ok {
		res, err := h.MessageBot(ctx, botID, targetID, forwarded, askHop)
		if err != nil {
			return nil, err
		}
		res.Text = fmt.Sprintf("[%s]\n%s", targetID, res.Text)
		return res, nil
	}
	if targetID, forwarded, ok := parseMentionBot(input); ok {
		if targetID != botID {
			if _, exists := h.GetBot(targetID); exists {
				res, err := h.MessageBot(ctx, botID, targetID, forwarded, askHop)
				if err != nil {
					return nil, err
				}
				res.Text = fmt.Sprintf("[%s]\n%s", targetID, res.Text)
				return res, nil
			}
		}
		if member, ok := h.findActiveRippleMember(botID, targetID); ok {
			if _, err := h.SendToTask(ctx, member.ID, forwarded); err != nil {
				return nil, err
			}
			rec, _ := h.store.Get(botID)
			return &harness.TurnResult{BotID: botID, SessionID: rec.SessionID, Text: fmt.Sprintf("Sent directly to @%s (%s).", member.Alias, member.ID)}, nil
		}
	}
	return h.Send(ctx, botID, input, opts)
}
func (h *Hub) HandleInputAsync(botID, rawInput string, opts SendOptions) (*harness.TurnResult, string, bool, error) {
	res, receipt, accepted, err := h.HandleInputAsyncWithReceipt(botID, rawInput, opts)
	return res, receipt.MessageID, accepted, err
}
func (h *Hub) HandleInputAsyncWithReceipt(botID, rawInput string, opts SendOptions) (*harness.TurnResult, SendReceipt, bool, error) {
	clientMsgID, err := NormalizeClientMsgID(opts.ClientMsgID)
	if err != nil {
		return nil, SendReceipt{}, false, err
	}
	opts.ClientMsgID = clientMsgID
	input := strings.TrimSpace(rawInput)
	if opts.ForwardedFrom != nil {
		if opts.ClientMsgID != "" {
			if dupReceipt, found := h.findExistingBotClientMsg(botID, opts.ClientMsgID); found {
				return nil, dupReceipt, true, nil
			}
		}
		receipt, err := h.SendAsyncWithReceipt(botID, input, opts)
		if err != nil {
			return nil, SendReceipt{}, false, err
		}
		return nil, receipt, true, nil
	}
	if res, handled, err := h.handleInstantInput(botID, input, opts); handled {
		return res, SendReceipt{}, false, err
	}
	if opts.ClientMsgID != "" {
		if dupReceipt, found := h.findExistingBotClientMsg(botID, opts.ClientMsgID); found {
			return nil, dupReceipt, true, nil
		}
	}
	if body, hasBody, ok := parseNewSessionCmd(input); ok && (hasBody || len(opts.MediaIDs) > 0) {
		opts.rotateBeforeTurn = true
		receipt, err := h.SendAsyncWithReceipt(botID, body, opts)
		if err != nil {
			return nil, SendReceipt{}, false, err
		}
		return nil, receipt, true, nil
	}
	if harness.IsCompactCommand(input) {
		if bot, ok := h.GetBot(botID); ok {
			h.lanesMu.RLock()
			sc := bot.EffectiveSessionContext(h.cfg)
			h.lanesMu.RUnlock()
			if h.shouldInterceptSlashCompact(bot, sc) {
				focus := strings.TrimSpace(strings.TrimPrefix(input, "/compact"))
				enqueued, err := h.EnqueuePebbleCompactAsync(botID, focus)
				if err != nil {
					return nil, SendReceipt{}, false, err
				}
				if !enqueued {
					return &harness.TurnResult{BotID: botID, Text: "No active session to compact (or compaction already queued)."}, SendReceipt{}, false, nil
				}
				return nil, SendReceipt{AppliedMode: AppliedDeliveryQueued}, true, nil
			}
		}
	}
	askHop := opts.Hop
	if isUserDirectSource(opts) {
		askHop = 0
	}
	dispatchAsk := func(targetID, forwarded string) error {
		if err := h.validateMessageBotTarget(botID, targetID, askHop); err != nil {
			return err
		}
		if !h.tryAddBG() {
			return ErrHubClosed
		}
		go func() {
			defer h.bgWG.Done()
			if _, err := h.MessageBot(h.TurnContext(), botID, targetID, forwarded, askHop); err != nil && !errors.Is(err, context.Canceled) {
				if _, ok := h.GetBot(botID); ok {
					var sessID string
					var turnNum int
					if h.store != nil {
						if rec, ok := h.store.Get(botID); ok {
							sessID, turnNum = rec.ID, rec.TurnCount+1
						}
					}
					h.appendMessage(state.ChatMessage{BotID: botID, SessionID: sessID, Turn: turnNum, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %v", err)})
				}
			}
		}()
		return nil
	}
	if goal, ok := parseRippleCmd(input); ok {
		r, err := h.CreateRipple(h.TurnContext(), RippleCreateRequest{BotID: botID, Goal: goal})
		if err != nil {
			return nil, SendReceipt{}, false, err
		}
		sendOpts := opts
		sendOpts.displayText = input
		receipt, err := h.SendAsyncWithReceipt(botID, buildCoordinatorDirectivePrompt(*r, goal), sendOpts)
		if err != nil {
			return nil, SendReceipt{}, false, err
		}
		return nil, receipt, true, nil
	}
	if targetID, forwarded, ok := parseAskCmd(input); ok {
		if err := dispatchAsk(targetID, forwarded); err != nil {
			return nil, SendReceipt{}, false, err
		}
		return nil, SendReceipt{AppliedMode: AppliedDeliveryQueued}, true, nil
	}
	if targetID, forwarded, ok := parseMentionBot(input); ok {
		if targetID != botID {
			if _, exists := h.GetBot(targetID); exists {
				if err := dispatchAsk(targetID, forwarded); err != nil {
					return nil, SendReceipt{}, false, err
				}
				return nil, SendReceipt{AppliedMode: AppliedDeliveryQueued}, true, nil
			}
		}
		if member, ok := h.findActiveRippleMember(botID, targetID); ok {
			if _, err := h.SendToTaskWithOptions(h.TurnContext(), member.ID, forwarded, TaskSendOptions{Mode: opts.DeliveryMode, ClientMsgID: opts.ClientMsgID}); err != nil {
				return nil, SendReceipt{}, false, err
			}
			rec, _ := h.store.Get(botID)
			return &harness.TurnResult{BotID: botID, SessionID: rec.SessionID, Text: fmt.Sprintf("Sent directly to @%s (%s).", member.Alias, member.ID)}, SendReceipt{}, false, nil
		}
	}
	receipt, err := h.SendAsyncWithReceipt(botID, input, opts)
	if err != nil {
		return nil, SendReceipt{}, false, err
	}
	return nil, receipt, true, nil
}
type MessageBotOptions struct {
	ReplyDelivery string
	NotifyUser    bool
	Audience      string
	ClientMsgID   string
}

func crossBotOutClientMsgID(clientMsgID string) string {
	if clientMsgID = strings.TrimSpace(clientMsgID); clientMsgID == "" {
		return ""
	}
	prefixed := "cbout:" + clientMsgID
	if len(prefixed) <= MaxClientMsgIDLen {
		return prefixed
	}
	return "cbout:" + HashScopedTokenHex(clientMsgID)[:32]
}

func (h *Hub) findExistingCrossBotAsyncTask(toBotID, fromBotID, message, replyMode, clientMsgID string) (*state.BotTask, bool) {
	if h == nil || h.store == nil || clientMsgID == "" {
		return nil, false
	}
	existing, ok, err := h.store.GetMessageByClientMsgID(toBotID, clientMsgID)
	if err != nil || !ok {
		return nil, false
	}
	tid := strings.TrimSpace(existing.TaskID)
	if tid == "" {
		return nil, false
	}
	if tk, found, tErr := h.store.GetBotTask(tid); tErr == nil && found {
		return &tk, true
	}
	originHost := strings.TrimSpace(existing.OriginHost)
	localHost := strings.TrimSpace(h.HostID())
	if originHost == "" || localHost == "" || strings.EqualFold(originHost, localHost) {
		return nil, false
	}
	title := state.CleanAutoTitle(message, 80)
	if title == "" {
		title = fmt.Sprintf("Message from %s", fromBotID)
	}
	return &state.BotTask{
		ID:            tid,
		BotID:         toBotID,
		Kind:          state.TaskKindWorker,
		Title:         title,
		Status:        state.TaskStatusRunning,
		ReplyToBotID:  strings.TrimSpace(fromBotID),
		ReplyDelivery: replyMode,
		CreatedAt:     existing.CreatedAt,
	}, true
}

func (h *Hub) MarkBotUserOutbound(botID string) {
	if h == nil {
		return
	}
	if botID = strings.TrimSpace(botID); botID == "" {
		return
	}
	h.lanesMu.RLock()
	lane := h.lanes[botID]
	h.lanesMu.RUnlock()
	if lane != nil {
		lane.recordUserOutbound()
	}
}

func (h *Hub) MarkBotWorkAfterOutbound(botID string) {
	if h == nil {
		return
	}
	if botID = strings.TrimSpace(botID); botID == "" {
		return
	}
	h.lanesMu.RLock()
	lane := h.lanes[botID]
	h.lanesMu.RUnlock()
	if lane != nil {
		lane.recordWorkAfterOutbound()
	}
}

func (h *Hub) markBotCrossBotUserHandled(botID string) {
	if h == nil {
		return
	}
	if botID = strings.TrimSpace(botID); botID == "" {
		return
	}
	h.lanesMu.RLock()
	lane := h.lanes[botID]
	h.lanesMu.RUnlock()
	if lane != nil {
		lane.turnCrossBotUserHandled.Store(true)
	}
}

func resolveCrossBotNotifyUser(opts MessageBotOptions) (bool, error) {
	audience, err := NormalizeCrossBotAudience(opts.Audience)
	if err != nil {
		return false, err
	}
	return opts.NotifyUser || audience == CrossBotAudienceUser, nil
}

func buildCrossBotPrompt(fromBotID, message string, notifyUser bool) string {
	from := strings.TrimSpace(fromBotID)
	const antiDropRule = " If this handoff delivers approved requirements or actionable work, NEVER stop at saving a memory memo or verbally listing Waves without spawning real tasks: apply minimum granularity—default 1 normal feature/fix = 1 sub-task (finish routine cross-client edits, tests, and merge in 1 worktree; never split 1 normal item by backend/Web/Apple/Android + batch merge, and for same-repo governance/refactors touching shared core packages/files such as `internal/hub` or `internal/push`, never split 1:1 per PM checklist item into multiple parallel worktrees—default to 1 cohesive serial task, split only on zero-overlap file/package boundaries, and prefer 1-2 cohesive slices over 4+ overlapping slices + Batch Merge), split only for independent parallel items or massive/cross-repo epics, and consolidate >=3 parallel tasks into 1 Ripple board (`ripple_start`) instead of scattering chat tasks. Create real tasks this turn via `task_spawn` (1-2) or `ripple_start` (>=3), chain sequential dependencies explicitly via `dependsOn` for automatic relay, and include the actual created task list (with real task IDs) in your receipt."
	if notifyUser {
		return fmt.Sprintf("[User-facing handoff from bot:%s]\n%s\n\n[User-facing handoff note: bot:%s marked this handoff as requiring user visibility or decision. Call `send_message` (or `send_card` for structured choices/confirmations) to reach the user directly in your chat, then return a brief plain-text confirmation to bot:%s. If you finish with non-`NO_REPLY` plain text without a final outbound call (or after running more tools following a mid-turn outbound update), Pebble delivers your reply to the user automatically; if your last outbound call had no subsequent tools, no duplicate is sent.%s]", from, message, from, from, antiDropRule)
	}
	return fmt.Sprintf("[Message from bot:%s]\n%s\n\n[Cross-bot routing note: your ordinary plain-text reply is sent ONLY back to bot:%s (it is not posted as a user chat reply and triggers no user notification). If this handoff asks you to report to, align with, or get a decision from the user, you MUST call `send_message` (or `send_card` for structured choices/confirmations) to notify the user directly in your chat, then return a brief plain-text confirmation to bot:%s. If this is purely an internal peer-to-peer exchange that does not need the user's attention, reply in plain text without calling `send_message`.%s]", from, message, from, from, antiDropRule)
}

func (h *Hub) MessageBot(ctx context.Context, fromBotID, toBotID, message string, hop int) (*harness.TurnResult, error) {
	return h.MessageBotWithOptions(ctx, fromBotID, toBotID, message, hop, MessageBotOptions{})
}
func (h *Hub) MessageBotWithOptions(ctx context.Context, fromBotID, toBotID, message string, hop int, opts MessageBotOptions) (*harness.TurnResult, error) {
	if fromBotID == toBotID {
		return nil, fmt.Errorf("bot %q cannot message itself", fromBotID)
	}
	clientMsgID, err := NormalizeClientMsgID(opts.ClientMsgID)
	if err != nil {
		return nil, err
	}
	notifyUser, err := resolveCrossBotNotifyUser(opts)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.ReplyDelivery) != "" {
		if _, err := NormalizeTaskReplyDelivery(opts.ReplyDelivery); err != nil {
			return nil, err
		}
	}
	if hop = h.effectiveCallerHop(fromBotID, callerTaskIDFromContext(ctx), hop); hop >= MaxBotHopDepth {
		return nil, fmt.Errorf("bot-to-bot hop limit reached (%d); refusing to avoid runaway loop", MaxBotHopDepth)
	}
	if _, ok := h.GetBot(toBotID); !ok {
		return nil, fmt.Errorf("target bot %q not found", toBotID)
	}
	if clientMsgID != "" {
		if _, found := h.findExistingBotClientMsg(toBotID, clientMsgID); found {
			return &harness.TurnResult{BotID: toBotID}, nil
		}
	}
	if err := h.enterSyncCall(fromBotID, toBotID); err != nil {
		return nil, err
	}
	defer h.leaveSyncCall(fromBotID, toBotID)
	var fromSessID string
	var fromTurn int
	if fromBotID != "" {
		if _, ok := h.GetBot(fromBotID); ok {
			if h.store != nil {
				if rec, ok := h.store.Get(fromBotID); ok {
					fromSessID, fromTurn = rec.ID, rec.TurnCount+1
				}
			}
			h.appendMessage(state.ChatMessage{BotID: fromBotID, SessionID: fromSessID, Turn: fromTurn, Role: "bot_out", From: "bot:" + fromBotID, To: "bot:" + toBotID, Text: message, ClientMsgID: crossBotOutClientMsgID(clientMsgID)})
		}
	}
	wrappedPrompt := buildCrossBotPrompt(fromBotID, message, notifyUser)
	res, err := h.Send(ctx, toBotID, wrappedPrompt, SendOptions{Source: "bot:" + fromBotID, FromBotID: fromBotID, Hop: hop + 1, NotifyUser: notifyUser, ClientMsgID: clientMsgID, displayText: message})
	if err != nil {
		return nil, err
	}
	if fromBotID != "" {
		if _, ok := h.GetBot(fromBotID); ok && !isNoReplyMarker(res.Text) && (strings.TrimSpace(res.Text) != "" || res.SessionID != "") {
			h.appendMessage(state.ChatMessage{BotID: fromBotID, SessionID: fromSessID, Turn: fromTurn, Role: "bot_in", From: "bot:" + toBotID, To: "bot:" + fromBotID, Text: res.Text, DurationMs: res.DurationMs, CostUSD: res.Usage.CostUSD})
		}
	}
	return res, nil
}
func (h *Hub) MessageBotSteer(ctx context.Context, fromBotID, toBotID, message string, hop int) (SendReceipt, error) {
	return h.MessageBotSteerWithOptions(ctx, fromBotID, toBotID, message, hop, MessageBotOptions{})
}
func (h *Hub) MessageBotSteerWithOptions(ctx context.Context, fromBotID, toBotID, message string, hop int, opts MessageBotOptions) (SendReceipt, error) {
	if fromBotID == toBotID {
		return SendReceipt{}, fmt.Errorf("bot %q cannot message itself", fromBotID)
	}
	clientMsgID, err := NormalizeClientMsgID(opts.ClientMsgID)
	if err != nil {
		return SendReceipt{}, err
	}
	notifyUser, err := resolveCrossBotNotifyUser(opts)
	if err != nil {
		return SendReceipt{}, err
	}
	replyMode, err := NormalizeTaskReplyDelivery(opts.ReplyDelivery)
	if err != nil {
		return SendReceipt{}, err
	}
	if hop = h.effectiveCallerHop(fromBotID, callerTaskIDFromContext(ctx), hop); hop >= MaxBotHopDepth {
		return SendReceipt{}, fmt.Errorf("bot-to-bot hop limit reached (%d); refusing to avoid runaway loop", MaxBotHopDepth)
	}
	if _, ok := h.GetBot(toBotID); !ok {
		return SendReceipt{}, fmt.Errorf("target bot %q not found", toBotID)
	}
	if clientMsgID != "" {
		if dupReceipt, found := h.findExistingBotClientMsg(toBotID, clientMsgID); found {
			return dupReceipt, nil
		}
	}
	wrappedPrompt := buildCrossBotPrompt(fromBotID, message, notifyUser)
	receipt, err := h.SendAsyncWithReceipt(toBotID, wrappedPrompt, SendOptions{Source: "bot:" + fromBotID, FromBotID: fromBotID, Hop: hop + 1, NotifyUser: notifyUser, DeliveryMode: DeliveryModeSteer, ClientMsgID: clientMsgID, displayText: message, asyncReply: true, replyDelivery: replyMode})
	if err != nil {
		return SendReceipt{}, err
	}
	if fromBotID != "" {
		h.clearBotDirectUserTurn(toBotID)
		if _, ok := h.GetBot(fromBotID); ok {
			var fromSessID string
			var fromTurn int
			if h.store != nil {
				if rec, ok := h.store.Get(fromBotID); ok {
					fromSessID, fromTurn = rec.ID, rec.TurnCount+1
				}
			}
			h.appendMessage(state.ChatMessage{BotID: fromBotID, SessionID: fromSessID, Turn: fromTurn, Role: "bot_out", From: "bot:" + fromBotID, To: "bot:" + toBotID, Text: message, ClientMsgID: crossBotOutClientMsgID(clientMsgID)})
		}
	}
	return receipt, nil
}
func (h *Hub) MessageBotAsync(ctx context.Context, fromBotID, toBotID, message string, hop int) (*state.BotTask, error) {
	return h.MessageBotAsyncWithOptions(ctx, fromBotID, toBotID, message, hop, MessageBotOptions{})
}
func (h *Hub) MessageBotAsyncWithDelivery(ctx context.Context, fromBotID, toBotID, message string, hop int, replyDelivery string) (*state.BotTask, error) {
	return h.MessageBotAsyncWithOptions(ctx, fromBotID, toBotID, message, hop, MessageBotOptions{ReplyDelivery: replyDelivery})
}
func (h *Hub) MessageBotAsyncWithOptions(ctx context.Context, fromBotID, toBotID, message string, hop int, opts MessageBotOptions) (*state.BotTask, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if fromBotID == toBotID {
		return nil, fmt.Errorf("bot %q cannot message itself", fromBotID)
	}
	clientMsgID, err := NormalizeClientMsgID(opts.ClientMsgID)
	if err != nil {
		return nil, err
	}
	notifyUser, err := resolveCrossBotNotifyUser(opts)
	if err != nil {
		return nil, err
	}
	if hop = h.effectiveCallerHop(fromBotID, callerTaskIDFromContext(ctx), hop); hop >= MaxBotHopDepth {
		return nil, fmt.Errorf("bot-to-bot hop limit reached (%d); refusing to avoid runaway loop", MaxBotHopDepth)
	}
	h.lanesMu.RLock()
	toLane, ok := h.lanes[toBotID]
	h.lanesMu.RUnlock()
	if !ok || toLane == nil {
		return nil, fmt.Errorf("target bot %q not found", toBotID)
	}
	replyMode, err := NormalizeTaskReplyDelivery(opts.ReplyDelivery)
	if err != nil {
		return nil, err
	}
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	if h.IsDraining() {
		return nil, ErrHubDraining
	}
	if clientMsgID != "" {
		releaseFlight, ferr := toLane.acquireClientMsgFlight(ctx, clientMsgID)
		if ferr != nil {
			return nil, ferr
		}
		defer releaseFlight()
		if existingTask, found := h.findExistingCrossBotAsyncTask(toBotID, fromBotID, message, replyMode, clientMsgID); found {
			return existingTask, nil
		}
	}
	var taskID string
	if h.store != nil {
		taskID = h.store.NewTaskID()
	}
	wrappedPrompt := buildCrossBotPrompt(fromBotID, message, notifyUser)
	title := state.CleanAutoTitle(message, 80)
	if title == "" {
		title = fmt.Sprintf("Message from %s", fromBotID)
	}
	delivery := state.TaskDeliverySilent
	if notifyUser {
		delivery = state.TaskDeliveryReceipt
	}
	var beforeLaunch func(state.BotTask)
	if fromBotID != "" {
		beforeLaunch = func(spawned state.BotTask) {
			tid := cmp.Or(strings.TrimSpace(spawned.ID), taskID)
			if _, ok := h.GetBot(fromBotID); ok {
				var fromSessID string
				var fromTurn int
				if h.store != nil {
					if rec, ok := h.store.Get(fromBotID); ok {
						fromSessID, fromTurn = rec.ID, rec.TurnCount+1
					}
				}
				h.appendMessage(state.ChatMessage{BotID: fromBotID, SessionID: fromSessID, Turn: fromTurn, Role: "bot_out", From: "bot:" + fromBotID, To: "bot:" + toBotID, Text: message, ClientMsgID: crossBotOutClientMsgID(clientMsgID), TaskID: tid})
			}
			var toSessID string
			var toTurn int
			if h.store != nil {
				if rec, ok := h.store.Get(toBotID); ok {
					toSessID, toTurn = rec.ID, rec.TurnCount
				}
			}
			h.appendMessage(state.ChatMessage{BotID: toBotID, SessionID: toSessID, Turn: toTurn, Role: "bot_in", From: "bot:" + fromBotID, To: "bot:" + toBotID, Text: message, ClientMsgID: clientMsgID, TaskID: tid})
		}
	}
	return h.SpawnTask(ctx, TaskSpawnRequest{TaskID: taskID, BotID: toBotID, CallerBotID: fromBotID, Kind: state.TaskKindWorker, Title: title, Prompt: wrappedPrompt, Delivery: delivery, ReplyToBotID: strings.TrimSpace(fromBotID), ReplyDelivery: replyMode, Hop: hop + 1, hopResolved: true, beforeLaunch: beforeLaunch})
}

func (h *Hub) deliverCrossBotReplyToCaller(fromBotID, toBotID, taskID, refID, replyText, replyDelivery string, hop int, durationMs int64, costUSD float64) {
	fromBotID = strings.TrimSpace(fromBotID)
	toBotID = strings.TrimSpace(toBotID)
	if fromBotID == "" || toBotID == "" || fromBotID == toBotID {
		return
	}
	if _, ok := h.GetBot(toBotID); !ok {
		return
	}
	replyText = strings.TrimSpace(replyText)
	if replyText == "" {
		return
	}
	mode, err := NormalizeTaskReplyDelivery(replyDelivery)
	if err != nil {
		mode = state.TaskReplyDeliveryWake
	}
	srcRef := strings.TrimSpace(refID)
	if srcRef == "" {
		srcRef = strings.TrimSpace(taskID)
	}
	if srcRef == "" {
		srcRef = fromBotID
	}
	tid := strings.TrimSpace(taskID)
	wakeFailReason := ""
	if mode == state.TaskReplyDeliveryWake {
		if hop < MaxBotHopDepth && !h.IsDraining() && !h.isClosed() {
			header := fmt.Sprintf("[Async reply from bot:%s]", fromBotID)
			if tid != "" {
				header = fmt.Sprintf("[Async reply from bot:%s (task=%s)]", fromBotID, tid)
			}
			wakePrompt := fmt.Sprintf("%s\n%s\n\n[Cross-bot routing note: your ordinary plain-text reply is recorded ONLY to bot:%s (not shown as a user chat reply and triggers no user notification). Call `send_message` (or `send_card`) if you need to update or ask the user in chat; otherwise reply in plain text or `NO_REPLY` if no further coordination is needed.]", header, boundWakeOutput(replyText, taskID), fromBotID)
			if msgID, err := h.SendAsync(toBotID, wakePrompt, SendOptions{Source: "bot_reply:" + srcRef, FromBotID: fromBotID, Hop: hop + 1, TaskID: tid, displayText: replyText}); err == nil {
				if msgID != "" && (durationMs > 0 || costUSD > 0) {
					h.updateMessageMeta(msgID, nil, durationMs, costUSD, 0, 0)
				}
				return
			} else {
				wakeFailReason = firstLineSummary(err.Error(), 200)
				log.Printf("[hub] wake reply bot=%s from=%s ref=%s failed (falling back to timeline record): %v", toBotID, fromBotID, srcRef, err)
			}
		} else if hop >= MaxBotHopDepth {
			wakeFailReason = fmt.Sprintf("hop limit reached (%d)", MaxBotHopDepth)
			log.Printf("[hub] hop limit reached (%d) waking reply bot=%s from=%s ref=%s; recording bot_in instead", MaxBotHopDepth, toBotID, fromBotID, srcRef)
		} else if h.IsDraining() {
			wakeFailReason = "hub is draining"
			log.Printf("[hub] hub draining while waking reply bot=%s from=%s ref=%s; recording bot_in instead", toBotID, fromBotID, srcRef)
		}
	}
	var replySessID string
	var replyTurn int
	if h.store != nil {
		if rec, ok := h.store.Get(toBotID); ok {
			replySessID, replyTurn = rec.ID, rec.TurnCount
		}
	}
	h.appendMessage(state.ChatMessage{BotID: toBotID, SessionID: replySessID, Turn: replyTurn, Role: "bot_in", From: "bot:" + fromBotID, To: "bot:" + toBotID, Text: replyText, DurationMs: durationMs, CostUSD: costUSD, TaskID: tid})
	if wakeFailReason != "" {
		refLabel := cmp.Or(tid, srcRef)
		alertText := fmt.Sprintf("Cross-bot reply wake failed (from bot:%s, ref=%s): %s. Reply was saved to timeline; inspect and follow up.", fromBotID, refLabel, wakeFailReason)
		var stage *state.StageRef
		if tid != "" {
			stage = &state.StageRef{Kind: "task", TaskID: tid, Title: fmt.Sprintf("Reply from %s", fromBotID)}
		}
		h.appendMessage(state.ChatMessage{
			BotID:     toBotID,
			SessionID: replySessID,
			Turn:      replyTurn,
			Role:      "system",
			From:      "error",
			Text:      alertText,
			TaskID:    tid,
			Stage:     stage,
		})
		if tid != "" && h.store != nil {
			_, _ = h.store.AppendBotTaskEvent(tid, fromBotID, state.TaskEventError, map[string]any{
				"code":      "cross_bot_wake_failed",
				"fromBotId": fromBotID,
				"toBotId":   toBotID,
				"refId":     srcRef,
				"error":     wakeFailReason,
			})
		}
		h.broadcast(Event{Type: "cross_bot_wake_failed", BotID: toBotID, Payload: map[string]any{
			"fromBotId": fromBotID,
			"toBotId":   toBotID,
			"taskId":    tid,
			"refId":     srcRef,
			"error":     wakeFailReason,
		}})
		h.LogDiag("error", "cross_bot", fmt.Sprintf("Cross-bot reply wake failed for bot=%s from=%s ref=%s: %s", toBotID, fromBotID, srcRef, wakeFailReason), map[string]string{
			"fromBotId": fromBotID,
			"toBotId":   toBotID,
			"taskId":    tid,
			"refId":     srcRef,
			"err":       wakeFailReason,
		})
	}
}

func (h *Hub) appendResponderBotOut(responderBotID, callerBotID, taskID, text string, durationMs int64, costUSD float64) {
	responderBotID = strings.TrimSpace(responderBotID)
	callerBotID = strings.TrimSpace(callerBotID)
	if responderBotID == "" || callerBotID == "" || responderBotID == callerBotID {
		return
	}
	var sessID string
	var turn int
	if h.store != nil {
		if rec, ok := h.store.Get(responderBotID); ok {
			sessID, turn = rec.ID, rec.TurnCount
		}
	}
	h.appendMessage(state.ChatMessage{BotID: responderBotID, SessionID: sessID, Turn: turn, Role: "bot_out", From: "bot:" + responderBotID, To: "bot:" + callerBotID, Text: text, DurationMs: durationMs, CostUSD: costUSD, TaskID: strings.TrimSpace(taskID)})
}

func (h *Hub) deliverTurnCrossBotReplies(responderBotID, defaultRefID string, opts SendOptions, steered []crossBotReplyTarget, rawText string, durationMs int64, costUSD float64) {
	targets := mergeCrossBotReplyTargets(opts, defaultRefID, steered)
	if len(targets) == 0 {
		return
	}
	trimmed := strings.TrimSpace(rawText)
	if isNoReplyMarker(trimmed) {
		return
	}
	replyText := trimmed
	if replyText == "" {
		replyText = "(no output)"
	}
	for _, target := range targets {
		h.deliverCrossBotReplyToCaller(responderBotID, target.FromBotID, "", target.RefID, replyText, target.ReplyDelivery, target.Hop, durationMs, costUSD)
	}
}

func (h *Hub) deliverTurnCrossBotErrorReplies(responderBotID, defaultRefID string, opts SendOptions, steered []crossBotReplyTarget, errText string) {
	targets := mergeCrossBotReplyTargets(opts, defaultRefID, steered)
	if len(targets) == 0 {
		return
	}
	replyText := strings.TrimSpace(errText)
	if replyText == "" {
		replyText = "Error: execution failed"
	} else if !strings.HasPrefix(replyText, "Error:") {
		replyText = "Error: " + replyText
	}
	for _, target := range targets {
		h.appendResponderBotOut(responderBotID, target.FromBotID, "", replyText, 0, 0)
		h.deliverCrossBotReplyToCaller(responderBotID, target.FromBotID, "", target.RefID, replyText, target.ReplyDelivery, target.Hop, 0, 0)
	}
}
func (h *Hub) Send(ctx context.Context, botID, prompt string, opts SendOptions) (*harness.TurnResult, error) {
	if isWarmRoutableInternalWakeup(opts) {
		if res, _, handled, err := h.tryForwardInternalWarmWake(ctx, botID, prompt, opts, false); handled {
			if err == nil && opts.onTurnStart != nil {
				opts.onTurnStart()
			}
			return res, err
		}
	}
	lane, qJob, _, err := h.enqueueOrSteerBot(ctx, botID, prompt, opts, true, true)
	if err != nil {
		return nil, err
	}
	if qJob == nil {
		return &harness.TurnResult{BotID: botID}, nil
	}
	job := qJob.job
	select {
	case resp := <-job.respCh:
		return resp.res, resp.err
	case <-lane.stopped:
		select {
		case resp := <-job.respCh:
			return resp.res, resp.err
		default:
			return nil, ErrHubClosed
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

var ErrBotQueueFull = errors.New("bot message queue is full")

func (h *Hub) SendAsync(botID, prompt string, opts SendOptions) (string, error) {
	receipt, err := h.SendAsyncWithReceipt(botID, prompt, opts)
	if err != nil {
		return "", err
	}
	return receipt.MessageID, nil
}
func (h *Hub) SendAsyncWithReceipt(botID, prompt string, opts SendOptions) (SendReceipt, error) {
	if isWarmRoutableInternalWakeup(opts) {
		if _, receipt, handled, err := h.tryForwardInternalWarmWake(h.TurnContext(), botID, prompt, opts, true); handled {
			return receipt, err
		}
	}
	_, _, receipt, err := h.enqueueOrSteerBot(h.TurnContext(), botID, prompt, opts, false, false)
	if err != nil {
		return SendReceipt{}, err
	}
	return receipt, nil
}
func (h *Hub) Interrupt(botID string) (bool, error) {
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return false, fmt.Errorf("bot %q not found", botID)
	}
	lane.stopRequested.Store(true)
	lane.steer.end()
	lane.queueMu.Lock()
	if lane.hasWaitingQueuedLocked() {
		lane.queueHeld.Store(true)
	}
	lane.queueMu.Unlock()
	lane.cancelMu.Lock()
	cancel := lane.cancel
	lane.cancelMu.Unlock()
	interrupted := false
	if cancel != nil {
		cancel(errTurnUserStopped)
		interrupted = true
	}
	if h.cancelDesktopTasksByBot(botID) > 0 {
		interrupted = true
	}
	if interrupted {
		if h.desktop != nil {
			h.desktop.CancelMainSessionTakeoversByBot(botID)
		}
		h.cancelMainSessionApprovalsByBot(botID)
		h.cancelMainSessionQuestionsByBot(botID)
		h.cancelMainSessionSecretsByBot(botID)
	}
	h.emitStatus(lane)
	return interrupted, nil
}
func (h *Hub) cancelMainSessionApprovalsByBot(botID string) int {
	if botID = strings.TrimSpace(botID); botID == "" {
		return 0
	}
	h.approvalsMu.Lock()
	var cancelled []*pendingApprovalEntry
	for id, entry := range h.approvals {
		if entry.item.BotID == botID && strings.TrimSpace(entry.item.TaskID) == "" && !entry.persistent {
			delete(h.approvals, id)
			cancelled = append(cancelled, entry)
		}
	}
	items := h.listApprovalsLocked("")
	h.approvalsMu.Unlock()
	if len(cancelled) > 0 {
		h.broadcastApprovals(items)
	}
	for _, entry := range cancelled {
		entry.resolve(harness.PermissionResponse{Decision: "cancelled", Reason: "cancelled"})
	}
	return len(cancelled)
}
func (h *Hub) cancelMainSessionQuestionsByBot(botID string) int {
	if botID = strings.TrimSpace(botID); botID == "" {
		return 0
	}
	h.questionsMu.Lock()
	var cancelled []*pendingQuestionEntry
	for id, entry := range h.questions {
		if entry.item.BotID == botID && strings.TrimSpace(entry.item.TaskID) == "" {
			delete(h.questions, id)
			cancelled = append(cancelled, entry)
		}
	}
	items := h.listQuestionsLocked("")
	h.questionsMu.Unlock()
	for _, entry := range cancelled {
		select {
		case entry.ch <- harness.QuestionResponse{Cancelled: true}:
		default:
		}
	}
	if len(cancelled) > 0 {
		h.broadcastQuestions(items)
	}
	return len(cancelled)
}

package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	DeliveryModeAuto              = "auto"
	DeliveryModeSteer             = "steer"
	DeliveryModeQueue             = "queue"
	AppliedDeliveryStarted        = "started"
	AppliedDeliverySteered        = "steered"
	AppliedDeliveryQueued         = "queued"
	AppliedDeliveryQueuedFront      = "queued_front"
	defaultTaskWakeCoalesceWindow   = 600 * time.Millisecond
	defaultTaskWakeStuckNoticeDelay = 2 * time.Minute
)

var (
	ErrQueueItemNotFound    = errors.New("queued item not found")
	ErrQueueItemNotEditable = errors.New("queued item cannot be edited")
)

type SendReceipt struct {
	MessageID    string `json:"messageId,omitempty"`
	ClientMsgID  string `json:"clientMsgId,omitempty"`
	AppliedMode  string `json:"appliedMode"`
	QueueItemID  int64  `json:"queueItemId,omitempty"`
	Deduplicated bool   `json:"deduplicated,omitempty"`
}

func normalizeDeliveryMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case DeliveryModeSteer:
		return DeliveryModeSteer
	case DeliveryModeQueue:
		return DeliveryModeQueue
	case DeliveryModeAuto:
		return DeliveryModeAuto
	default:
		return ""
	}
}
func isSlashPrompt(prompt string) bool {
	return strings.HasPrefix(strings.TrimSpace(prompt), "/")
}
func deliveryPriorityForBot(opts SendOptions, mode string) int {
	if mode == state.DeliveryModeQueuedFront {
		return state.DeliveryPriorityFront
	}
	if isSyntheticCompactSource(opts) {
		return state.DeliveryPriorityMaintenance
	}
	if src := strings.TrimSpace(opts.Source); src == "routine" || strings.HasPrefix(src, "routine:") {
		return state.DeliveryPriorityMaintenance
	}
	if opts.FromBotID != "" || isInternalSystemWakeupSource(opts) {
		return state.DeliveryPriorityAgent
	}
	return state.DeliveryPriorityUser
}
func deliveryPriorityForTask(source, mode string) int {
	if mode == state.DeliveryModeQueuedFront {
		return state.DeliveryPriorityFront
	}
	if src := strings.TrimSpace(source); strings.HasPrefix(src, "ripple:") || strings.HasPrefix(src, "bot:") || strings.HasPrefix(src, "bot_reply:") || src == "mcp" {
		return state.DeliveryPriorityAgent
	}
	return state.DeliveryPriorityUser
}

type activeSteerHandle struct {
	mu        sync.Mutex
	active    bool
	ch        chan harness.SteerRequest
	done      chan struct{}
	sessionID string
	turn      int
	postWG    sync.WaitGroup
}

func (a *activeSteerHandle) begin(allowed bool, sessionID string, turn int) <-chan harness.SteerRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !allowed {
		a.active, a.ch, a.done, a.sessionID, a.turn = false, nil, nil, "", 0
		return nil
	}
	ch, done := make(chan harness.SteerRequest, 1), make(chan struct{})
	a.active, a.ch, a.done, a.sessionID, a.turn = true, ch, done, sessionID, turn
	return ch
}
func (a *activeSteerHandle) end() {
	a.mu.Lock()
	done := a.done
	a.active, a.ch, a.done, a.sessionID, a.turn = false, nil, nil, "", 0
	a.mu.Unlock()
	if done != nil {
		close(done)
	}
	a.postWG.Wait()
}
func (a *activeSteerHandle) trySteer(ctx context.Context, prompt string, atts []harness.Attachment) (bool, string, int, error) {
	return a.trySteerWithHook(ctx, prompt, atts, nil)
}
func (a *activeSteerHandle) trySteerWithHook(ctx context.Context, prompt string, atts []harness.Attachment, onAccepted func(sessID string, turn int)) (bool, string, int, error) {
	a.mu.Lock()
	active, ch, done, sessID, turn := a.active, a.ch, a.done, a.sessionID, a.turn
	if !active || ch == nil || done == nil {
		a.mu.Unlock()
		return false, "", 0, nil
	}
	a.postWG.Add(1)
	a.mu.Unlock()
	defer a.postWG.Done()
	if ctx == nil {
		ctx = context.Background()
	}
	req, timer := harness.SteerRequest{Prompt: prompt, Attachments: atts, ResultCh: make(chan error, 1)}, time.NewTimer(4*time.Second)
	defer timer.Stop()
	select {
	case ch <- req:
	case <-done:
		return false, "", 0, harness.ErrSteerTurnInactive
	case <-ctx.Done():
		return false, "", 0, ctx.Err()
	case <-timer.C:
		return false, "", 0, harness.ErrSteerTurnInactive
	}
	accept := func(err error) (bool, string, int, error) {
		if err != nil {
			return false, "", 0, err
		}
		if onAccepted != nil {
			onAccepted(sessID, turn)
		}
		return true, sessID, turn, nil
	}
	select {
	case err := <-req.ResultCh:
		return accept(err)
	case <-done:
		select {
		case err := <-req.ResultCh:
			return accept(err)
		default:
			return false, "", 0, harness.ErrSteerTurnInactive
		}
	case <-ctx.Done():
		return false, "", 0, ctx.Err()
	case <-timer.C:
		return false, "", 0, harness.ErrSteerTurnInactive
	}
}

type botQueuePayload struct {
	Prompt           string                      `json:"prompt"`
	DisplayText      string                      `json:"displayText,omitempty"`
	Source           string                      `json:"source,omitempty"`
	FromBotID        string                      `json:"fromBotId,omitempty"`
	Hop              int                         `json:"hop,omitempty"`
	NotifyUser       bool                        `json:"notifyUser,omitempty"`
	AsyncReply       bool                        `json:"asyncReply,omitempty"`
	ReplyDelivery    string                      `json:"replyDelivery,omitempty"`
	ClientMsgID      string                      `json:"clientMsgId,omitempty"`
	TaskID           string                      `json:"taskId,omitempty"`
	Media            []state.MessageMedia        `json:"media,omitempty"`
	Attachments      []harness.Attachment        `json:"attachments,omitempty"`
	Stage            *state.StageRef             `json:"stage,omitempty"`
	ModelFallback    *state.ModelFallbackInfo    `json:"modelFallback,omitempty"`
	ReplyTo          *state.MessageReplyTo       `json:"replyTo,omitempty"`
	ForwardedFrom    *state.MessageForwardedFrom `json:"forwardedFrom,omitempty"`
	RotateBeforeTurn bool                        `json:"rotateBeforeTurn,omitempty"`
}

func encodeBotQueuePayload(p botQueuePayload) string {
	b, err := json.Marshal(p)
	if err != nil {
		return "{}"
	}
	return string(b)
}
func decodeBotQueuePayload(raw string) botQueuePayload {
	if raw = strings.TrimSpace(raw); raw == "" || raw == "{}" || raw == "null" {
		return botQueuePayload{}
	}
	var p botQueuePayload
	if json.Unmarshal([]byte(raw), &p) != nil {
		return botQueuePayload{}
	}
	if p.Prompt == "" {
		var alt struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(raw), &alt) == nil && alt.Text != "" {
			p.Prompt = alt.Text
		}
	}
	return p
}

type queuedBotJob struct {
	id                                 int64
	priority                           int
	mode, createdAt                    string
	persisted, msgPersisted, dequeuing bool
	media                              []state.MessageMedia
	job                                turnJob
}

func (q *queuedBotJob) toQueuedItem() state.QueuedItem {
	txt := strings.TrimSpace(q.job.opts.displayText)
	if txt == "" {
		txt = strings.TrimSpace(q.job.prompt)
	}
	kind, editable := state.ClassifyQueuedItem(q.job.opts.Source, q.job.opts.FromBotID)
	display := state.FormatQueuedDisplayText(kind, txt)
	return state.QueuedItem{ID: q.id, Text: display, Preview: firstLineSummary(display, 140), Kind: kind, Editable: editable, Source: q.job.opts.Source, FromBotID: q.job.opts.FromBotID, Mode: q.mode, Priority: q.priority, Media: append([]state.MessageMedia(nil), q.media...), ReplyTo: cloneReplyTo(q.job.opts.ReplyTo), ForwardedFrom: cloneForwardedFrom(q.job.opts.ForwardedFrom), ClientMsgID: q.job.opts.ClientMsgID, CreatedAt: q.createdAt}
}
func (l *botLane) signalWake() {
	select {
	case l.wakeCh <- struct{}{}:
	default:
	}
}
func queuedJobLess(a, b *queuedBotJob) bool {
	if a.priority != b.priority {
		return a.priority < b.priority
	}
	return a.id < b.id
}
func (l *botLane) pushQueuedLocked(item *queuedBotJob) {
	n := len(l.pendingJobs)
	l.pendingJobs = append(l.pendingJobs, item)
	i := n
	for i > 0 && queuedJobLess(item, l.pendingJobs[i-1]) {
		l.pendingJobs[i] = l.pendingJobs[i-1]
		i--
	}
	l.pendingJobs[i] = item
	l.queued.Store(int64(n + 1))
}
func (l *botLane) hasWaitingQueuedLocked() bool {
	for _, q := range l.pendingJobs {
		if !q.dequeuing {
			return true
		}
	}
	return false
}
func (l *botLane) popNextQueuedLocked() *queuedBotJob {
	if len(l.pendingJobs) == 0 {
		return nil
	}
	item := l.pendingJobs[0]
	l.pendingJobs[0] = nil
	l.pendingJobs = l.pendingJobs[1:]
	if len(l.pendingJobs) == 0 {
		l.pendingJobs = l.pendingJobs[:0]
	}
	l.queued.Store(int64(len(l.pendingJobs)))
	if !l.hasWaitingQueuedLocked() {
		l.queueHeld.Store(false)
	}
	return item
}
func (l *botLane) removeQueuedLocked(target *queuedBotJob) bool {
	for i, q := range l.pendingJobs {
		if q == target {
			copy(l.pendingJobs[i:], l.pendingJobs[i+1:])
			last := len(l.pendingJobs) - 1
			l.pendingJobs[last] = nil
			l.pendingJobs = l.pendingJobs[:last]
			l.queued.Store(int64(last))
			if !l.hasWaitingQueuedLocked() {
				l.queueHeld.Store(false)
			}
			return true
		}
	}
	return false
}
func (l *botLane) snapshotQueuedItems() []state.QueuedItem {
	l.queueMu.Lock()
	defer l.queueMu.Unlock()
	if len(l.pendingJobs) == 0 {
		return nil
	}
	out := make([]state.QueuedItem, 0, len(l.pendingJobs))
	for _, q := range l.pendingJobs {
		if isSyntheticCompactSource(q.job.opts) || q.msgPersisted {
			continue
		}
		out = append(out, q.toQueuedItem())
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func (h *Hub) botSupportsSteer(bot config.BotConfig) bool {
	if h == nil || h.registry == nil {
		return false
	}
	runner, err := h.registry.Get(bot.Harness)
	if err != nil {
		return false
	}
	return harness.SupportsSteer(runner)
}
func (h *Hub) taskSupportsSteer(t state.BotTask) bool {
	if h == nil || h.registry == nil {
		return false
	}
	if t.Kind != state.TaskKindWorker && t.Kind != state.TaskKindDesktop {
		return false
	}
	if t.Kind == state.TaskKindDesktop && state.IsTaskTerminalStatus(t.Status) {
		return false
	}
	if h.isRemoteBrainTask(&t) {
		return false
	}
	hk := h.resolveTaskHarness(t)
	if hk == "" {
		return false
	}
	runner, err := h.registry.Get(hk)
	if err != nil {
		return false
	}
	return harness.SupportsSteer(runner)
}
func (h *Hub) hydrateLanePendingFromStore(lane *botLane) {
	if h.store == nil || lane == nil {
		return
	}
	pending, err := h.store.ListPendingDeliveries(state.DeliveryTargetBot, lane.bot.ID, botLaneQueueCap)
	if err != nil || len(pending) == 0 {
		return
	}
	lane.queueMu.Lock()
	for _, d := range pending {
		p := decodeBotQueuePayload(d.PayloadJSON)
		if strings.TrimSpace(p.Prompt) == "" && len(p.Attachments) == 0 {
			continue
		}
		opts, mode := SendOptions{Source: p.Source, FromBotID: p.FromBotID, Hop: p.Hop, NotifyUser: p.NotifyUser, ClientMsgID: p.ClientMsgID, TaskID: p.TaskID, Stage: p.Stage, ModelFallback: state.CloneModelFallbackInfo(p.ModelFallback), ReplyTo: cloneReplyTo(p.ReplyTo), ForwardedFrom: cloneForwardedFrom(p.ForwardedFrom), displayText: p.DisplayText, rotateBeforeTurn: p.RotateBeforeTurn, asyncReply: p.AsyncReply, replyDelivery: p.ReplyDelivery}, d.Mode
		mode = cmp.Or(mode, state.DeliveryModeQueue)
		prio := d.Priority
		if prio <= 0 {
			prio = deliveryPriorityForBot(opts, mode)
		}
		lane.pushQueuedLocked(&queuedBotJob{id: d.ID, priority: prio, mode: mode, createdAt: d.CreatedAt, persisted: true, media: p.Media, job: turnJob{ctx: h.TurnContext(), prompt: p.Prompt, attachments: p.Attachments, opts: opts}})
	}
	if len(lane.pendingJobs) > 0 {
		lane.queueHeld.Store(true)
	}
	lane.queueMu.Unlock()
}
func (h *Hub) persistUserMessageForTurn(botID string, bot config.BotConfig, prompt string, media []state.MessageMedia, opts SendOptions, sessionOverride string, turnOverride int, minCreatedAt time.Time) (state.ChatMessage, string, string, bool) {
	role, from, to := "user", opts.Source, ""
	if from = cmp.Or(from, "user"); opts.FromBotID != "" {
		role, from, to = "bot_in", "bot:"+opts.FromBotID, "bot:"+botID
	}
	sessID, turnNum := sessionOverride, turnOverride
	var prevLastActiveAt string
	if sessID == "" && h.store != nil {
		if sess, err := h.store.EnsureActiveSession(botID, bot.Harness, bot.Model); err == nil {
			h.onActiveSessionEnsured(botID, sess, bot.Harness, bot.Model)
			sessID, turnNum = sess.ID, sess.TurnCount+1
			prevLastActiveAt = strings.TrimSpace(sess.LastActiveAt)
		}
	}
	persistedText := prompt
	if strings.TrimSpace(opts.displayText) != "" {
		persistedText = opts.displayText
	}
	var createdAt string
	if !minCreatedAt.IsZero() {
		minTS := minCreatedAt.UTC().Add(time.Millisecond)
		now := h.now().UTC()
		if now.Before(minTS) {
			now = minTS
		}
		createdAt = now.Format(state.FixedWidthUTCFormat)
	}
	internalWakeup := isInternalSystemWakeupSource(opts)
	taskID := strings.TrimSpace(opts.TaskID)
	var userMsg state.ChatMessage
	if internalWakeup {
		userMsg = h.appendInternalMessage(state.ChatMessage{BotID: botID, SessionID: sessID, Turn: turnNum, From: from, To: to, Text: persistedText, Media: media, TaskID: taskID, CreatedAt: createdAt})
	} else {
		userMsg = h.appendMessage(state.ChatMessage{BotID: botID, SessionID: sessID, Turn: turnNum, Role: role, From: from, To: to, Text: persistedText, Media: media, ReplyTo: cloneReplyTo(opts.ReplyTo), ForwardedFrom: cloneForwardedFrom(opts.ForwardedFrom), ClientMsgID: opts.ClientMsgID, Steered: opts.steered, TaskID: taskID, CreatedAt: createdAt})
	}
	if len(opts.MediaIDs) > 0 {
		h.commitInboundAttachments(opts.MediaIDs, sessID, userMsg.ID)
	}
	return userMsg, sessID, prevLastActiveAt, internalWakeup
}
func (l *botLane) acquireClientMsgFlight(ctx context.Context, clientMsgID string) (func(), error) {
	if l == nil || clientMsgID == "" {
		return func() {}, nil
	}
	for {
		l.queueMu.Lock()
		if waitCh, busy := l.inFlightClientMsgs[clientMsgID]; busy {
			l.queueMu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-l.stopCh:
				return nil, ErrHubClosed
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if l.inFlightClientMsgs == nil {
			l.inFlightClientMsgs = make(map[string]chan struct{})
		}
		doneCh := make(chan struct{})
		l.inFlightClientMsgs[clientMsgID] = doneCh
		l.queueMu.Unlock()
		return func() {
			l.queueMu.Lock()
			if l.inFlightClientMsgs[clientMsgID] == doneCh {
				delete(l.inFlightClientMsgs, clientMsgID)
			}
			l.queueMu.Unlock()
			close(doneCh)
		}, nil
	}
}

func (h *Hub) findExistingBotClientMsgInLaneLocked(botID string, lane *botLane, clientMsgID string) (SendReceipt, bool) {
	if clientMsgID == "" {
		return SendReceipt{}, false
	}
	if h.store != nil {
		if msgUID, ok := h.store.FindMessageByClientMsgID(botID, clientMsgID); ok {
			return SendReceipt{MessageID: msgUID, ClientMsgID: clientMsgID, AppliedMode: AppliedDeliveryStarted, Deduplicated: true}, true
		}
	} else if h.messages != nil {
		if msgUID, ok := h.messages.FindByClientMsgID(botID, clientMsgID); ok {
			return SendReceipt{MessageID: msgUID, ClientMsgID: clientMsgID, AppliedMode: AppliedDeliveryStarted, Deduplicated: true}, true
		}
	}
	if lane != nil {
		for _, q := range lane.pendingJobs {
			if q.job.opts.ClientMsgID != clientMsgID {
				continue
			}
			if q.msgPersisted && q.job.userMsgID != "" {
				return SendReceipt{MessageID: q.job.userMsgID, ClientMsgID: clientMsgID, AppliedMode: AppliedDeliveryStarted, Deduplicated: true}, true
			}
			applied := AppliedDeliveryQueued
			if q.mode == state.DeliveryModeQueuedFront {
				applied = AppliedDeliveryQueuedFront
			}
			return SendReceipt{ClientMsgID: clientMsgID, AppliedMode: applied, QueueItemID: q.id, Deduplicated: true}, true
		}
	}
	if h.store != nil {
		if d, ok := h.store.FindActiveDeliveryByClientMsgID(state.DeliveryTargetBot, botID, clientMsgID); ok {
			applied := AppliedDeliveryQueued
			if d.Mode == state.DeliveryModeQueuedFront {
				applied = AppliedDeliveryQueuedFront
			}
			return SendReceipt{ClientMsgID: clientMsgID, AppliedMode: applied, QueueItemID: d.ID, Deduplicated: true}, true
		}
	}
	return SendReceipt{}, false
}

func (h *Hub) findExistingBotClientMsg(botID, clientMsgID string) (SendReceipt, bool) {
	if clientMsgID == "" {
		return SendReceipt{}, false
	}
	h.lanesMu.RLock()
	lane := h.lanes[botID]
	h.lanesMu.RUnlock()
	if lane == nil {
		return h.findExistingBotClientMsgInLaneLocked(botID, nil, clientMsgID)
	}
	lane.queueMu.Lock()
	defer lane.queueMu.Unlock()
	return h.findExistingBotClientMsgInLaneLocked(botID, lane, clientMsgID)
}

func (h *Hub) updateBotHopOnSteer(botID string, opts SendOptions) {
	if botID = strings.TrimSpace(botID); botID == "" {
		return
	}
	h.hopsMu.Lock()
	defer h.hopsMu.Unlock()
	cur, ok := h.hops[botID]
	if !ok {
		return
	}
	if isUserDirectSource(opts) {
		h.hops[botID] = 0
		return
	}
	if opts.Hop > cur {
		h.hops[botID] = opts.Hop
	}
}
func (h *Hub) enqueueOrSteerBot(ctx context.Context, botID, prompt string, opts SendOptions, withResp, blocking bool) (*botLane, *queuedBotJob, SendReceipt, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	clientMsgID, err := NormalizeClientMsgID(opts.ClientMsgID)
	if err != nil {
		return nil, nil, SendReceipt{}, err
	}
	opts.ClientMsgID = clientMsgID
	if blocking {
		select {
		case <-ctx.Done():
			return nil, nil, SendReceipt{}, ctx.Err()
		default:
		}
	}
	fromActive := opts.FromBotID != "" && h.isBotActiveForDrain(opts.FromBotID)
	if h.IsDraining() && opts.Hop == 0 && !fromActive {
		return nil, nil, SendReceipt{}, ErrHubDraining
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	laneBot := config.BotConfig{}
	if ok {
		laneBot = lane.bot
	}
	h.lanesMu.RUnlock()
	if !ok {
		return nil, nil, SendReceipt{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	select {
	case <-lane.stopCh:
		return nil, nil, SendReceipt{}, ErrHubClosed
	default:
	}
	if opts.ClientMsgID != "" {
		releaseFlight, ferr := lane.acquireClientMsgFlight(ctx, opts.ClientMsgID)
		if ferr != nil {
			return nil, nil, SendReceipt{}, ferr
		}
		defer releaseFlight()
		lane.queueMu.Lock()
		dupReceipt, dup := h.findExistingBotClientMsgInLaneLocked(botID, lane, opts.ClientMsgID)
		lane.queueMu.Unlock()
		if dup {
			return lane, nil, dupReceipt, nil
		}
	}
	media, atts, err := h.resolveInboundAttachments(opts.MediaIDs)
	if err != nil {
		return nil, nil, SendReceipt{}, err
	}
	opts.ReplyTo = h.resolveReplyTo(botID, opts.ReplyTo)
	opts.ForwardedFrom = sanitizeForwardedFrom(opts.ForwardedFrom)
	reqMode := normalizeDeliveryMode(opts.DeliveryMode)
	if reqMode == DeliveryModeAuto {
		if opts.FromBotID != "" || isInternalSystemWakeupSource(opts) {
			reqMode = DeliveryModeQueue
		} else {
			reqMode = h.DefaultRunningSendMode()
		}
	}
	if !isSyntheticCompactSource(opts) {
		h.cancelIdleCompactTimer(lane, "new_user_turn")
		if !isInternalSystemWakeupSource(opts) {
			h.ClearComposerPrediction(botID)
		}
	}
	if opts.rotateBeforeTurn {
		reqMode = DeliveryModeQueue
	}
	slash := opts.ForwardedFrom == nil && isSlashPrompt(prompt)
	if wantsSteer := !withResp && !isSyntheticCompactSource(opts) && !slash && !opts.rotateBeforeTurn && reqMode == DeliveryModeSteer; wantsSteer && lane.busy.Load() && !lane.compacting.Load() && !lane.stopRequested.Load() && !lane.isStreamingFinalProse() {
		if h.botSupportsSteer(laneBot) {
			steerAtts := atts
			if len(atts) > 0 {
				steerAtts, _ = h.MaterializeAttachmentsForBot(botID, atts)
			}
			steerBase := prompt
			if strings.TrimSpace(steerBase) == "" && len(steerAtts) > 0 {
				steerBase = harness.DefaultAttachmentOnlyPrompt
			}
			steerPrompt := h.formatPromptWithReplyTo(botID, steerBase, opts.ReplyTo)
			steerPrompt = formatPromptWithForwardedFrom(steerPrompt, opts.ForwardedFrom)
			steeredOpts := opts
			steeredOpts.steered = true
			var (
				steerRunID   string
				steerMeta    botInFlightMeta
				hasSteerMeta bool
			)
			if steered, sessID, turnNum, _ := lane.steer.trySteerWithHook(ctx, steerPrompt, steerAtts, func(_ string, _ int) {
				h.updateBotHopOnSteer(botID, steeredOpts)
				if isUserDirectSource(steeredOpts) {
					lane.resetOutboundOnUserSteer()
				}
				if steeredOpts.asyncReply && strings.TrimSpace(steeredOpts.FromBotID) != "" {
					steerRunID, steerMeta, hasSteerMeta = lane.recordCrossBotSteer(crossBotReplyTarget{
						FromBotID:     steeredOpts.FromBotID,
						Hop:           steeredOpts.Hop,
						ReplyDelivery: steeredOpts.replyDelivery,
						NotifyUser:    steeredOpts.NotifyUser,
					})
				}
			}); steered {
				if hasSteerMeta && h.store != nil {
					_ = h.store.UpdateInFlightRunMeta(steerRunID, encodeBotInFlightMeta(steerMeta))
				}
				checkpointed := h.checkpointLiveTurnForSteer(lane, botID, sessID, turnNum, h.now())
				userMsg, _, _, internalWakeup := h.persistUserMessageForTurn(botID, laneBot, prompt, media, steeredOpts, sessID, turnNum, time.Time{})
				if !internalWakeup && userMsg.ID != "" {
					lane.addPendingSteerRead(userMsg.ID)
				}
				ensured := false
				if isUserDirectSource(steeredOpts) {
					ensured = h.ensureLiveTurn(lane, sessID, turnNum, h.now())
				}
				anchored := false
				if !internalWakeup && userMsg.ID != "" {
					h.SetLiveTurnAfterMessageID(lane, userMsg.ID)
					anchored = true
				}
				if checkpointed || ensured || anchored {
					h.emitStatus(lane)
				}
				steerPayload := TurnSteeredPayload{BotID: botID, MessageID: userMsg.ID, SessionID: sessID, Turn: turnNum, Text: userMsg.Text}
				if lt := lane.liveTurnSnapshot(); lt != nil {
					steerPayload.TurnID = lt.TurnID
					steerPayload.AfterMessageID = lt.AfterMessageID
					if lt.StartedAt > 0 {
						steerPayload.StartedAt = lt.StartedAt
					}
				}
				h.broadcast(Event{Type: "turn_steered", BotID: botID, Payload: steerPayload})
				return lane, nil, SendReceipt{MessageID: userMsg.ID, ClientMsgID: opts.ClientMsgID, AppliedMode: AppliedDeliverySteered}, nil
			}
		}
	}
	if lane.slots != nil {
		if blocking {
			select {
			case lane.slots <- struct{}{}:
			case <-ctx.Done():
				return nil, nil, SendReceipt{}, ctx.Err()
			case <-lane.stopCh:
				return nil, nil, SendReceipt{}, ErrHubClosed
			}
		} else {
			select {
			case lane.slots <- struct{}{}:
			case <-lane.stopCh:
				return nil, nil, SendReceipt{}, ErrHubClosed
			default:
				return nil, nil, SendReceipt{}, fmt.Errorf("bot %q: %w", botID, ErrBotQueueFull)
			}
		}
	}
	releaseSlot := func() {
		if lane.slots != nil {
			select {
			case <-lane.slots:
			default:
			}
		}
	}
	fromActive = opts.FromBotID != "" && h.isBotActiveForDrain(opts.FromBotID)
	lane.enqueueMu.Lock()
	if lane.stopping {
		lane.enqueueMu.Unlock()
		releaseSlot()
		return nil, nil, SendReceipt{}, ErrHubClosed
	}
	if blocking && ctx.Err() != nil {
		lane.enqueueMu.Unlock()
		releaseSlot()
		return nil, nil, SendReceipt{}, ctx.Err()
	}
	if h.IsDraining() && opts.Hop == 0 && !fromActive {
		lane.enqueueMu.Unlock()
		releaseSlot()
		return nil, nil, SendReceipt{}, ErrHubDraining
	}
	lane.queueMu.Lock()
	busyNow, heldNow, hasPending := lane.busy.Load(), lane.queueHeld.Load(), len(lane.pendingJobs) > 0
	fastStart, deliveryMode, appliedMode := !busyNow && !heldNow && !hasPending, state.DeliveryModeQueue, AppliedDeliveryQueued
	if fastStart {
		appliedMode = AppliedDeliveryStarted
	} else if reqMode == DeliveryModeSteer && !slash && !lane.compacting.Load() {
		deliveryMode, appliedMode = state.DeliveryModeQueuedFront, AppliedDeliveryQueuedFront
	}
	priority := deliveryPriorityForBot(opts, deliveryMode)
	var (
		userMsgID        string
		queuedSessID     string
		prevLastActiveAt string
		msgPersisted     bool
	)
	if fastStart {
		var minCreatedAt time.Time
		if opts.rotateBeforeTurn {
			if divMsg, rErr := h.rotateSessionBeforeUserTurn(botID, lane); rErr == nil && divMsg.CreatedAt != "" {
				if ts, ok := parseTimestamp(divMsg.CreatedAt); ok {
					minCreatedAt = ts
				}
			}
			opts.rotateBeforeTurn = false
		}
		userMsg, sessID, prevAct, internalWakeup := h.persistUserMessageForTurn(botID, laneBot, prompt, media, opts, "", 0, minCreatedAt)
		if queuedSessID, prevLastActiveAt = sessID, prevAct; !internalWakeup {
			userMsgID = userMsg.ID
		}
		msgPersisted = true
	}
	job := turnJob{ctx: ctx, prompt: prompt, attachments: atts, opts: opts, userMsgID: userMsgID, queuedSessionID: queuedSessID, prevSessionLastActiveAt: prevLastActiveAt}
	if withResp {
		job.respCh = make(chan turnResponse, 1)
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	var itemID int64
	persisted := false
	if !fastStart && h.store != nil && !isSyntheticCompactSource(opts) {
		d, enqErr := h.store.EnqueueAgentDelivery(state.AgentDelivery{TargetKind: state.DeliveryTargetBot, TargetID: botID, Source: opts.Source, Priority: priority, Mode: deliveryMode, PayloadJSON: encodeBotQueuePayload(botQueuePayload{Prompt: prompt, DisplayText: opts.displayText, Source: opts.Source, FromBotID: opts.FromBotID, Hop: opts.Hop, NotifyUser: opts.NotifyUser, AsyncReply: opts.asyncReply, ReplyDelivery: opts.replyDelivery, ClientMsgID: opts.ClientMsgID, TaskID: strings.TrimSpace(opts.TaskID), Media: media, Attachments: atts, Stage: opts.Stage, ModelFallback: state.CloneModelFallbackInfo(opts.ModelFallback), ReplyTo: cloneReplyTo(opts.ReplyTo), ForwardedFrom: cloneForwardedFrom(opts.ForwardedFrom), RotateBeforeTurn: opts.rotateBeforeTurn})})
		if enqErr != nil {
			lane.queueMu.Unlock()
			lane.enqueueMu.Unlock()
			releaseSlot()
			return nil, nil, SendReceipt{}, enqErr
		}
		itemID, nowStr, persisted = d.ID, d.CreatedAt, true
		if len(opts.MediaIDs) > 0 {
			h.commitInboundAttachments(opts.MediaIDs, "", "")
		}
	} else {
		lane.nextMemSeq++
		itemID = -lane.nextMemSeq
	}
	if job.opts.EnqueuedAt.IsZero() {
		job.opts.EnqueuedAt = h.now()
	}
	qJob := &queuedBotJob{id: itemID, priority: priority, mode: deliveryMode, createdAt: nowStr, persisted: persisted, msgPersisted: msgPersisted, media: media, job: job}
	lane.pushQueuedLocked(qJob)
	lane.queueMu.Unlock()
	lane.enqueueMu.Unlock()
	lane.signalWake()
	if !fastStart {
		h.emitStatus(lane)
	}
	h.notifyDrainState()
	receipt := SendReceipt{MessageID: userMsgID, ClientMsgID: opts.ClientMsgID, AppliedMode: appliedMode}
	if !fastStart && itemID != 0 {
		receipt.QueueItemID = itemID
	}
	return lane, qJob, receipt, nil
}
func (h *Hub) DeleteBotQueueItem(botID string, itemID int64) error {
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	lane.queueMu.Lock()
	idx := -1
	var removed *queuedBotJob
	for i, q := range lane.pendingJobs {
		if q.id == itemID && !q.dequeuing {
			idx, removed = i, q
			break
		}
	}
	if idx < 0 {
		lane.queueMu.Unlock()
		return ErrQueueItemNotFound
	}
	copy(lane.pendingJobs[idx:], lane.pendingJobs[idx+1:])
	last := len(lane.pendingJobs) - 1
	lane.pendingJobs[last] = nil
	lane.pendingJobs = lane.pendingJobs[:last]
	lane.queued.Store(int64(last))
	if !lane.hasWaitingQueuedLocked() {
		lane.queueHeld.Store(false)
	}
	lane.queueMu.Unlock()
	if !isSyntheticCompactSource(removed.job.opts) && lane.slots != nil {
		select {
		case <-lane.slots:
		default:
		}
	}
	if removed.persisted && h.store != nil {
		_, _, _ = h.store.DeletePendingDelivery(state.DeliveryTargetBot, botID, itemID)
	}
	if removed.job.respCh != nil {
		select {
		case removed.job.respCh <- turnResponse{err: errTurnUserStopped}:
		default:
		}
	} else if removed.job.opts.asyncReply && strings.TrimSpace(removed.job.opts.FromBotID) != "" {
		h.deliverTurnCrossBotErrorReplies(botID, fmt.Sprintf("queue-%d", itemID), removed.job.opts, nil, errTurnUserStopped.Error())
	}
	h.emitStatus(lane)
	h.notifyDrainState()
	return nil
}
func (h *Hub) UpdateBotQueueItem(botID string, itemID int64, text string) (state.QueuedItem, error) {
	if text = strings.TrimSpace(text); text == "" {
		return state.QueuedItem{}, errors.New("message text is required")
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return state.QueuedItem{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	lane.queueMu.Lock()
	var target *queuedBotJob
	for _, q := range lane.pendingJobs {
		if q.id == itemID && !q.dequeuing {
			target = q
			break
		}
	}
	if target == nil {
		lane.queueMu.Unlock()
		return state.QueuedItem{}, ErrQueueItemNotFound
	}
	if _, editable := state.ClassifyQueuedItem(target.job.opts.Source, target.job.opts.FromBotID); !editable {
		lane.queueMu.Unlock()
		return state.QueuedItem{}, ErrQueueItemNotEditable
	}
	if target.job.prompt = text; strings.TrimSpace(target.job.opts.displayText) != "" {
		target.job.opts.displayText = text
	}
	if target.job.opts.ForwardedFrom != nil && target.job.opts.ForwardedFrom.HasPayload {
		cp := cloneForwardedFrom(target.job.opts.ForwardedFrom)
		cp.HasPayload = false
		cp.Text = ""
		cp.Comment = ""
		target.job.opts.ForwardedFrom = cp
	}
	persisted, payload, item := target.persisted, encodeBotQueuePayload(botQueuePayload{Prompt: target.job.prompt, DisplayText: target.job.opts.displayText, Source: target.job.opts.Source, FromBotID: target.job.opts.FromBotID, Hop: target.job.opts.Hop, NotifyUser: target.job.opts.NotifyUser, AsyncReply: target.job.opts.asyncReply, ReplyDelivery: target.job.opts.replyDelivery, ClientMsgID: target.job.opts.ClientMsgID, TaskID: strings.TrimSpace(target.job.opts.TaskID), Media: target.media, Attachments: target.job.attachments, Stage: target.job.opts.Stage, ModelFallback: state.CloneModelFallbackInfo(target.job.opts.ModelFallback), ReplyTo: cloneReplyTo(target.job.opts.ReplyTo), ForwardedFrom: cloneForwardedFrom(target.job.opts.ForwardedFrom), RotateBeforeTurn: target.job.opts.rotateBeforeTurn}), target.toQueuedItem()
	lane.queueMu.Unlock()
	if persisted && h.store != nil {
		if _, _, err := h.store.UpdatePendingDeliveryPayload(state.DeliveryTargetBot, botID, itemID, payload); err != nil {
			return state.QueuedItem{}, err
		}
	}
	h.emitStatus(lane)
	return item, nil
}
func (h *Hub) SteerBotQueueItem(ctx context.Context, botID string, itemID int64) (SendReceipt, error) {
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	laneBot := config.BotConfig{}
	if ok {
		laneBot = lane.bot
	}
	h.lanesMu.RUnlock()
	if !ok {
		return SendReceipt{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	lane.queueMu.Lock()
	idx := -1
	var target *queuedBotJob
	for i, q := range lane.pendingJobs {
		if q.id == itemID && !q.dequeuing {
			idx, target = i, q
			break
		}
	}
	if idx < 0 {
		lane.queueMu.Unlock()
		return SendReceipt{}, ErrQueueItemNotFound
	}
	slash := target.job.opts.ForwardedFrom == nil && isSlashPrompt(target.job.prompt)
	if canTrySteer := !slash && !target.job.opts.rotateBeforeTurn && lane.busy.Load() && !lane.compacting.Load() && !lane.stopRequested.Load() && !lane.isStreamingFinalProse() && h.botSupportsSteer(laneBot); !canTrySteer {
		target.priority, target.mode = state.DeliveryPriorityFront, state.DeliveryModeQueuedFront
		sort.SliceStable(
			lane.pendingJobs,
			func(i, j int) bool {
				if lane.pendingJobs[i].priority != lane.pendingJobs[j].priority {
					return lane.pendingJobs[i].priority < lane.pendingJobs[j].priority
				}
				return lane.pendingJobs[i].id < lane.pendingJobs[j].id
			},
		)
		persisted := target.persisted
		if !lane.busy.Load() && lane.queueHeld.Load() {
			lane.queueHeld.Store(false)
		}
		lane.queueMu.Unlock()
		if persisted && h.store != nil {
			_, _, _ = h.store.PromotePendingDelivery(state.DeliveryTargetBot, botID, itemID, state.DeliveryPriorityFront, state.DeliveryModeQueuedFront)
		}
		lane.signalWake()
		h.emitStatus(lane)
		return SendReceipt{AppliedMode: AppliedDeliveryQueuedFront, QueueItemID: itemID}, nil
	}
	copy(lane.pendingJobs[idx:], lane.pendingJobs[idx+1:])
	last := len(lane.pendingJobs) - 1
	lane.pendingJobs[last] = nil
	lane.pendingJobs = lane.pendingJobs[:last]
	lane.queued.Store(int64(last))
	if !lane.hasWaitingQueuedLocked() {
		lane.queueHeld.Store(false)
	}
	lane.queueMu.Unlock()
	steerAtts := target.job.attachments
	if len(steerAtts) > 0 {
		steerAtts, _ = h.MaterializeAttachmentsForBot(botID, steerAtts)
	}
	steerBase := target.job.prompt
	if strings.TrimSpace(steerBase) == "" && len(steerAtts) > 0 {
		steerBase = harness.DefaultAttachmentOnlyPrompt
	}
	steerPrompt := h.formatPromptWithReplyTo(botID, steerBase, target.job.opts.ReplyTo)
	steerPrompt = formatPromptWithForwardedFrom(steerPrompt, target.job.opts.ForwardedFrom)
	steeredOpts := target.job.opts
	steeredOpts.steered = true
	var (
		steerRunID   string
		steerMeta    botInFlightMeta
		hasSteerMeta bool
	)
	if steered, sessID, turnNum, _ := lane.steer.trySteerWithHook(ctx, steerPrompt, steerAtts, func(_ string, _ int) {
		h.updateBotHopOnSteer(botID, steeredOpts)
		if isUserDirectSource(steeredOpts) {
			lane.resetOutboundOnUserSteer()
		}
		if steeredOpts.asyncReply && strings.TrimSpace(steeredOpts.FromBotID) != "" {
			steerRunID, steerMeta, hasSteerMeta = lane.recordCrossBotSteer(crossBotReplyTarget{
				FromBotID:     steeredOpts.FromBotID,
				Hop:           steeredOpts.Hop,
				ReplyDelivery: steeredOpts.replyDelivery,
				NotifyUser:    steeredOpts.NotifyUser,
				RefID:         fmt.Sprintf("queue-%d", target.id),
			})
		}
	}); steered {
		if hasSteerMeta && h.store != nil {
			_ = h.store.UpdateInFlightRunMeta(steerRunID, encodeBotInFlightMeta(steerMeta))
		}
		if !isSyntheticCompactSource(target.job.opts) && lane.slots != nil {
			select {
			case <-lane.slots:
			default:
			}
		}
		if target.persisted && h.store != nil {
			_ = h.store.AckDeliveryByID(target.id)
		}
		_ = h.checkpointLiveTurnForSteer(lane, botID, sessID, turnNum, h.now())
		userMsg, _, _, internalWakeup := h.persistUserMessageForTurn(botID, laneBot, target.job.prompt, target.media, steeredOpts, sessID, turnNum, time.Time{})
		if !internalWakeup && userMsg.ID != "" {
			lane.addPendingSteerRead(userMsg.ID)
		}
		if isUserDirectSource(steeredOpts) {
			h.ensureLiveTurn(lane, sessID, turnNum, h.now())
		}
		if !internalWakeup && userMsg.ID != "" {
			h.SetLiveTurnAfterMessageID(lane, userMsg.ID)
		}
		h.emitStatus(lane)
		steerPayload := TurnSteeredPayload{BotID: botID, MessageID: userMsg.ID, QueueItemID: target.id, SessionID: sessID, Turn: turnNum, Text: userMsg.Text}
		if lt := lane.liveTurnSnapshot(); lt != nil {
			steerPayload.TurnID = lt.TurnID
			steerPayload.AfterMessageID = lt.AfterMessageID
			if lt.StartedAt > 0 {
				steerPayload.StartedAt = lt.StartedAt
			}
		}
		h.broadcast(Event{Type: "turn_steered", BotID: botID, Payload: steerPayload})
		h.notifyDrainState()
		return SendReceipt{MessageID: userMsg.ID, AppliedMode: AppliedDeliverySteered}, nil
	}
	target.priority, target.mode = state.DeliveryPriorityFront, state.DeliveryModeQueuedFront
	lane.queueMu.Lock()
	lane.pushQueuedLocked(target)
	if !lane.busy.Load() && lane.queueHeld.Load() {
		lane.queueHeld.Store(false)
	}
	lane.queueMu.Unlock()
	if target.persisted && h.store != nil {
		_, _, _ = h.store.PromotePendingDelivery(state.DeliveryTargetBot, botID, itemID, state.DeliveryPriorityFront, state.DeliveryModeQueuedFront)
	}
	lane.signalWake()
	h.emitStatus(lane)
	return SendReceipt{AppliedMode: AppliedDeliveryQueuedFront, QueueItemID: itemID}, nil
}
func (h *Hub) ResumeBotQueue(botID string) error {
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	lane.queueMu.Lock()
	lane.queueHeld.Store(false)
	lane.queueMu.Unlock()
	lane.signalWake()
	h.emitStatus(lane)
	return nil
}
func applyTaskPendingDeliveries(t *state.BotTask, pending []state.AgentDelivery, held bool) {
	if len(pending) == 0 {
		t.Queued, t.QueuedItems = 0, nil
		return
	}
	type rippleBoardGroup struct {
		idx            int
		minSeq, maxSeq int64
		count          int
	}
	rippleGroups, items := make(map[string]*rippleBoardGroup), make([]state.QueuedItem, 0, len(pending))
	for _, d := range pending {
		p := decodeTaskDeliveryPayload(d.PayloadJSON)
		if p.EventSeq > 0 {
			continue
		}
		txt := strings.TrimSpace(p.Text)
		if txt == "" && strings.HasPrefix(d.Source, "ripple:") && d.BoardSeq > 0 {
			if grp, ok := rippleGroups[d.Source]; ok {
				if d.BoardSeq < grp.minSeq {
					grp.minSeq = d.BoardSeq
				}
				if d.BoardSeq > grp.maxSeq {
					grp.maxSeq = d.BoardSeq
				}
				grp.count++
				label := fmt.Sprintf("Board update #%d..#%d (%d)", grp.minSeq, grp.maxSeq, grp.count)
				items[grp.idx].ID = d.ID
				items[grp.idx].Text = label
				items[grp.idx].Preview = label
				items[grp.idx].CreatedAt = d.CreatedAt
				continue
			}
			txt = fmt.Sprintf("Board update #%d", d.BoardSeq)
			rippleGroups[d.Source] = &rippleBoardGroup{idx: len(items), minSeq: d.BoardSeq, maxSeq: d.BoardSeq, count: 1}
		}
		mode := d.Mode
		mode = cmp.Or(mode, state.DeliveryModeQueue)
		kind, editable := state.ClassifyQueuedItem(d.Source, "")
		display := state.FormatQueuedDisplayText(kind, txt)
		items = append(items, state.QueuedItem{ID: d.ID, Text: display, Preview: firstLineSummary(display, 140), Kind: kind, Editable: editable, Source: d.Source, Mode: mode, Priority: d.Priority, Media: append([]state.MessageMedia(nil), p.Media...), ClientMsgID: p.ClientMsgID, CreatedAt: d.CreatedAt})
	}
	if t.Queued = len(items); len(items) == 0 {
		t.QueuedItems = nil
	} else {
		t.QueuedItems = items
	}
	if held {
		t.QueueHeld = true
	}
}
func skipTaskPendingDeliveriesLookup(t *state.BotTask) bool {
	if t == nil {
		return true
	}
	if t.Kind != state.TaskKindWorker && t.Kind != state.TaskKindDesktop {
		return true
	}
	return state.IsTaskTerminalStatus(t.Status) && strings.TrimSpace(t.RippleID) == ""
}
func (h *Hub) hydrateTaskQueueState(t *state.BotTask) {
	if t == nil {
		return
	}
	if t.SupportsSteer = h.taskSupportsSteer(*t); skipTaskPendingDeliveriesLookup(t) {
		t.Queued, t.QueuedItems, t.QueueHeld = 0, nil, false
		return
	}
	if h.store == nil {
		return
	}
	pending, err := h.store.ListPendingDeliveries(state.DeliveryTargetTask, t.ID, 50)
	if err != nil {
		t.Queued, t.QueuedItems = 0, nil
		return
	}
	applyTaskPendingDeliveries(t, pending, len(pending) > 0 && h.isTaskQueueHeld(t.ID))
}
func (h *Hub) hydrateTasksQueueState(tasks []state.BotTask) {
	if len(tasks) == 0 {
		return
	}
	var activeIDs []string
	var lastHarness string
	var lastSteer bool
	var hasLastHarness bool
	for i := range tasks {
		t := &tasks[i]
		if h != nil && h.registry != nil && (t.Kind == state.TaskKindWorker || t.Kind == state.TaskKindDesktop) && !(t.Kind == state.TaskKindDesktop && state.IsTaskTerminalStatus(t.Status)) && !h.isRemoteBrainTask(t) {
			hk := h.resolveTaskHarness(*t)
			if hk == "" {
				t.SupportsSteer = false
			} else if hasLastHarness && hk == lastHarness {
				t.SupportsSteer = lastSteer
			} else {
				runner, err := h.registry.Get(hk)
				lastHarness, hasLastHarness = hk, true
				lastSteer = err == nil && harness.SupportsSteer(runner)
				t.SupportsSteer = lastSteer
			}
		} else {
			t.SupportsSteer = false
		}
		if skipTaskPendingDeliveriesLookup(t) {
			t.Queued, t.QueuedItems, t.QueueHeld = 0, nil, false
			continue
		}
		if h.store == nil {
			continue
		}
		activeIDs = append(activeIDs, t.ID)
	}
	if len(activeIDs) == 0 {
		return
	}
	pendingByTask, err := h.store.ListPendingDeliveriesBatch(state.DeliveryTargetTask, activeIDs, 50)
	if err != nil {
		for i := range tasks {
			if !skipTaskPendingDeliveriesLookup(&tasks[i]) {
				tasks[i].Queued = 0
				tasks[i].QueuedItems = nil
			}
		}
		return
	}
	var heldMap map[string]bool
	if len(pendingByTask) > 0 {
		h.tasksMu.Lock()
		if len(h.tasks) > 0 {
			for tid := range pendingByTask {
				if st := h.tasks[tid]; st != nil && st.queueHeld {
					if heldMap == nil {
						heldMap = make(map[string]bool, len(pendingByTask))
					}
					heldMap[tid] = true
				}
			}
		}
		h.tasksMu.Unlock()
	}
	for i := range tasks {
		t := &tasks[i]
		if skipTaskPendingDeliveriesLookup(t) {
			continue
		}
		pending := pendingByTask[t.ID]
		applyTaskPendingDeliveries(t, pending, heldMap[t.ID])
	}
}
func (h *Hub) isTaskQueueHeld(taskID string) bool {
	if h == nil {
		return false
	}
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	if st := h.getTaskStateLocked(taskID); st != nil {
		return st.queueHeld
	}
	return false
}
func (h *Hub) setTaskQueueHeld(taskID string, held bool) {
	if h == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	h.tasksMu.Lock()
	if held {
		h.taskStateLocked(taskID).queueHeld = true
	} else if st := h.getTaskStateLocked(taskID); st != nil {
		st.queueHeld = false
		h.gcTaskStateLocked(taskID)
	}
	h.tasksMu.Unlock()
}
func (h *Hub) DeleteTaskQueueItem(taskID string, itemID int64) (*state.BotTask, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	taskID = strings.TrimSpace(taskID)
	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	_, deleted, err := h.store.DeletePendingDelivery(state.DeliveryTargetTask, taskID, itemID)
	if err != nil {
		return nil, err
	}
	if !deleted {
		return nil, ErrQueueItemNotFound
	}
	if n, _ := h.store.CountPendingDeliveries(state.DeliveryTargetTask, taskID); n == 0 {
		h.setTaskQueueHeld(taskID, false)
	}
	h.hydrateTaskLiveState(&task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
	return &task, nil
}
func (h *Hub) UpdateTaskQueueItem(taskID string, itemID int64, text string) (*state.BotTask, state.QueuedItem, error) {
	if text = strings.TrimSpace(text); text == "" {
		return nil, state.QueuedItem{}, errors.New("message text is required")
	}
	if h.store == nil {
		return nil, state.QueuedItem{}, errors.New("state store unavailable")
	}
	taskID = strings.TrimSpace(taskID)
	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		return nil, state.QueuedItem{}, err
	}
	if !ok {
		return nil, state.QueuedItem{}, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	cur, found, err := h.store.GetPendingDelivery(state.DeliveryTargetTask, taskID, itemID)
	if err != nil {
		return nil, state.QueuedItem{}, err
	}
	if !found {
		return nil, state.QueuedItem{}, ErrQueueItemNotFound
	}
	kind, editable := state.ClassifyQueuedItem(cur.Source, "")
	if !editable {
		return nil, state.QueuedItem{}, ErrQueueItemNotEditable
	}
	p := decodeTaskDeliveryPayload(cur.PayloadJSON)
	p.Text = text
	updated, ok2, err := h.store.UpdatePendingDeliveryPayload(state.DeliveryTargetTask, taskID, itemID, encodeTaskDeliveryPayload(p))
	if err != nil {
		return nil, state.QueuedItem{}, err
	}
	if !ok2 {
		return nil, state.QueuedItem{}, ErrQueueItemNotFound
	}
	h.hydrateTaskLiveState(&task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
	item := state.QueuedItem{ID: updated.ID, Text: text, Preview: firstLineSummary(text, 140), Kind: kind, Editable: editable, Source: updated.Source, Mode: updated.Mode, Priority: updated.Priority, Media: append([]state.MessageMedia(nil), p.Media...), ClientMsgID: p.ClientMsgID, CreatedAt: updated.CreatedAt}
	return &task, item, nil
}
func (h *Hub) SteerTaskQueueItem(ctx context.Context, taskID string, itemID int64) (*state.BotTask, SendReceipt, error) {
	if h.store == nil {
		return nil, SendReceipt{}, errors.New("state store unavailable")
	}
	taskID = strings.TrimSpace(taskID)
	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		return nil, SendReceipt{}, err
	}
	if !ok {
		return nil, SendReceipt{}, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	cur, found, err := h.store.GetPendingDelivery(state.DeliveryTargetTask, taskID, itemID)
	if err != nil {
		return nil, SendReceipt{}, err
	}
	if !found {
		return nil, SendReceipt{}, ErrQueueItemNotFound
	}
	p, run := decodeTaskDeliveryPayload(cur.PayloadJSON), h.lookupTaskRun(taskID)
	if canTrySteer := run != nil && !isSlashPrompt(p.Text) && h.taskSupportsSteer(task); canTrySteer {
		steerAtts := p.Attachments
		if len(steerAtts) > 0 {
			steerAtts, _ = h.MaterializeAttachmentsForTask(task.ID, steerAtts)
		}
		if steered, _, _, _ := run.steer.trySteer(ctx, p.Text, steerAtts); steered {
			_ = h.store.AckDeliveryByID(itemID)
			evPayload := map[string]any{"role": "user", "text": p.Text, "intent": "steer"}
			if len(p.Media) > 0 {
				evPayload["media"] = p.Media
			}
			if strings.TrimSpace(p.ClientMsgID) != "" {
				evPayload["clientMsgId"] = strings.TrimSpace(p.ClientMsgID)
			}
			ev, _ := h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventMessage, evPayload)
			if ev.Seq > 0 {
				run.addPendingSteerEvent(ev.Seq)
			}
			h.hydrateTaskLiveState(&task)
			h.broadcast(Event{Type: "task_event", BotID: task.BotID, Payload: ev})
			h.broadcast(Event{Type: "turn_steered", BotID: task.BotID, Payload: TurnSteeredPayload{BotID: task.BotID, TaskID: task.ID, QueueItemID: itemID, Text: p.Text}})
			h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
			return &task, SendReceipt{AppliedMode: AppliedDeliverySteered}, nil
		}
	}
	if _, _, _ = h.store.PromotePendingDelivery(state.DeliveryTargetTask, taskID, itemID, state.DeliveryPriorityFront, state.DeliveryModeQueuedFront); run == nil {
		h.setTaskQueueHeld(taskID, false)
		if woken, wErr := h.wakeTaskForDeliveries(ctx, taskID); wErr == nil && woken != nil {
			task = *woken
		}
	}
	h.hydrateTaskLiveState(&task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
	return &task, SendReceipt{AppliedMode: AppliedDeliveryQueuedFront, QueueItemID: itemID}, nil
}
func (h *Hub) ResumeTaskQueue(ctx context.Context, taskID string) (*state.BotTask, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	taskID = strings.TrimSpace(taskID)
	h.setTaskQueueHeld(taskID, false)
	task, err := h.wakeTaskForDeliveries(ctx, taskID)
	if err != nil {
		return nil, err
	}
	h.hydrateTaskLiveState(task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: *task})
	return task, nil
}

type pendingTaskWakeEntry struct {
	taskID, summary string
	label           string
	status          string
	rippleID        string
	replyToBotID    string
	stage           *state.StageRef
	hop             int
}
type pendingTaskWakeBatch struct {
	botID      string
	entries    []pendingTaskWakeEntry
	cancelCh   chan struct{}
	cancelOnce sync.Once
	persistWG  sync.WaitGroup
	flushed    bool
}

func (b *pendingTaskWakeBatch) cancel() {
	if b != nil {
		b.cancelOnce.Do(func() {
			close(b.cancelCh)
		})
	}
}

type taskWakeCoalescer struct {
	mu               sync.Mutex
	pending          map[string]*pendingTaskWakeBatch
	flushing         map[string]int
	window           time.Duration
	stuckNoticeDelay time.Duration
}

func (r *taskWakeCoalescer) beginFlushLocked(botID string) {
	if r.flushing == nil {
		r.flushing = make(map[string]int)
	}
	r.flushing[botID]++
}

func (r *taskWakeCoalescer) endFlushLocked(botID string) {
	if r.flushing == nil {
		return
	}
	if n := r.flushing[botID] - 1; n > 0 {
		r.flushing[botID] = n
		return
	}
	delete(r.flushing, botID)
}

func (r *taskWakeCoalescer) endFlush(botID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.endFlushLocked(botID)
	r.mu.Unlock()
}

func (h *Hub) taskWakeReg(create bool) *taskWakeCoalescer {
	if h == nil {
		return nil
	}
	if reg := h.taskWakeCoalescer.Load(); reg != nil {
		return reg
	}
	if !create {
		return nil
	}
	reg := &taskWakeCoalescer{
		pending:  make(map[string]*pendingTaskWakeBatch),
		flushing: make(map[string]int),
	}
	if h.taskWakeCoalescer.CompareAndSwap(nil, reg) {
		return reg
	}
	return h.taskWakeCoalescer.Load()
}
func (h *Hub) setTaskWakeCoalesceWindow(d time.Duration) {
	if h == nil {
		return
	}
	reg := h.taskWakeReg(true)
	reg.mu.Lock()
	reg.window = d
	reg.mu.Unlock()
}
func (h *Hub) setTaskWakeStuckNoticeDelay(d time.Duration) {
	if h == nil {
		return
	}
	reg := h.taskWakeReg(true)
	reg.mu.Lock()
	reg.stuckNoticeDelay = d
	reg.mu.Unlock()
}
func (h *Hub) taskWakeStuckNoticeDelay() time.Duration {
	if h == nil {
		return defaultTaskWakeStuckNoticeDelay
	}
	reg := h.taskWakeReg(false)
	if reg == nil {
		return defaultTaskWakeStuckNoticeDelay
	}
	reg.mu.Lock()
	d := reg.stuckNoticeDelay
	reg.mu.Unlock()
	if d == 0 {
		return defaultTaskWakeStuckNoticeDelay
	}
	return d
}
func (h *Hub) cleanupTaskWakeCoalescer() {
	if h == nil {
		return
	}
	reg := h.taskWakeCoalescer.Swap(nil)
	if reg == nil {
		return
	}
	reg.mu.Lock()
	for botID, batch := range reg.pending {
		batch.flushed = true
		batch.cancel()
		delete(reg.pending, botID)
	}
	clear(reg.flushing)
	reg.mu.Unlock()
}
func (h *Hub) recoverPendingTaskWakes() {
	if h == nil || h.store == nil || h.isClosed() || h.IsDraining() {
		return
	}
	rows, err := h.store.ListAllPendingTaskWakes()
	if err != nil || len(rows) == 0 {
		return
	}
	h.recoverPendingTaskWakeRows(rows)
}

func (h *Hub) recoverPendingTaskWakeRows(rows []state.PendingTaskWakeRow) {
	if h == nil || h.store == nil || h.isClosed() || h.IsDraining() || len(rows) == 0 {
		return
	}
	byBot := make(map[string][]pendingTaskWakeEntry)
	for _, r := range rows {
		var stage *state.StageRef
		var label, status string
		if strings.TrimSpace(r.Stage) != "" {
			var parsed state.StageRef
			if err := json.Unmarshal([]byte(r.Stage), &parsed); err == nil {
				stage = &parsed
				label = strings.TrimSpace(parsed.Title)
				status = strings.TrimSpace(parsed.Subtitle)
			}
		}
		byBot[r.BotID] = append(byBot[r.BotID], pendingTaskWakeEntry{
			taskID:  r.TaskID,
			summary: r.Summary,
			label:   label,
			status:  status,
			stage:   stage,
			hop:     r.Hop,
		})
	}
	reg := h.taskWakeReg(true)
	for botID, entries := range byBot {
		reg.mu.Lock()
		_, active := reg.pending[botID]
		flushing := reg.flushing[botID] > 0
		if !active && !flushing {
			reg.beginFlushLocked(botID)
		}
		reg.mu.Unlock()
		if active || flushing {
			continue
		}
		h.flushTaskWakeEntriesWithDone(botID, entries, 0, func() {
			reg.endFlush(botID)
		})
	}
}

func (h *Hub) enqueueTaskWakeCoalesced(task state.BotTask, summary string, nextHop int) {
	if h == nil || h.isClosed() {
		return
	}
	label := strings.TrimSpace(task.Title)
	if label == "" {
		label = task.ID
	}
	entry := pendingTaskWakeEntry{
		taskID:       task.ID,
		summary:      summary,
		label:        label,
		status:       string(task.Status),
		rippleID:     strings.TrimSpace(task.RippleID),
		replyToBotID: strings.TrimSpace(task.ReplyToBotID),
		stage:        TaskStageRef(task),
		hop:          nextHop,
	}
	persistPendingTaskWake := func() {
		if h.store == nil {
			return
		}
		stageJSON := ""
		if entry.stage != nil {
			if raw, err := json.Marshal(entry.stage); err == nil {
				stageJSON = string(raw)
			}
		}
		_ = h.store.UpsertPendingTaskWake(state.PendingTaskWakeRow{
			BotID:      task.BotID,
			TaskID:     entry.taskID,
			Summary:    entry.summary,
			Stage:      stageJSON,
			Hop:        entry.hop,
			EnqueuedAt: h.now().UTC().Format(state.FixedWidthUTCFormat),
		})
		if task.ID != "" && task.BotID != "" {
			latest := task
			h.hydrateTaskLiveState(&latest)
			h.broadcast(Event{Type: "task_updated", BotID: latest.BotID, Payload: latest})
		}
	}
	if h.IsDraining() {
		persistPendingTaskWake()
		return
	}
	if h.bgCtx == nil {
		persistPendingTaskWake()
		h.flushTaskWakeEntries(task.BotID, []pendingTaskWakeEntry{entry})
		return
	}
	reg := h.taskWakeReg(true)
	reg.mu.Lock()
	delay := reg.window
	if delay == 0 {
		delay = defaultTaskWakeCoalesceWindow
	}
	if delay < 0 {
		reg.mu.Unlock()
		persistPendingTaskWake()
		h.flushTaskWakeEntries(task.BotID, []pendingTaskWakeEntry{entry})
		return
	}
	if existing, ok := reg.pending[task.BotID]; ok && !existing.flushed {
		existing.entries = append(existing.entries, entry)
		existing.persistWG.Add(1)
		reg.mu.Unlock()
		persistPendingTaskWake()
		existing.persistWG.Done()
		return
	}
	batch := &pendingTaskWakeBatch{botID: task.BotID, entries: []pendingTaskWakeEntry{entry}, cancelCh: make(chan struct{})}
	batch.persistWG.Add(1)
	reg.pending[task.BotID] = batch
	reg.mu.Unlock()
	// Persist after registering batch in reg.pending so startup recoverPendingTaskWakes
	// sees the active coalesced batch and never double-delivers the first entry.
	// Hold persistWG across UpsertPendingTaskWake so timer flush waits for every
	// enqueued entry's write before clearPendingWakes can delete the consumed rows.
	persistPendingTaskWake()
	batch.persistWG.Done()
	if !h.GoBackground(func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-h.bgCtx.Done():
			reg.mu.Lock()
			if reg.pending[task.BotID] == batch {
				batch.flushed = true
				delete(reg.pending, task.BotID)
			}
			reg.mu.Unlock()
			return
		case <-batch.cancelCh:
			reg.mu.Lock()
			if reg.pending[task.BotID] == batch {
				batch.flushed = true
				delete(reg.pending, task.BotID)
			}
			reg.mu.Unlock()
			return
		case <-timer.C:
		}
		reg.mu.Lock()
		if batch.flushed {
			reg.mu.Unlock()
			return
		}
		batch.flushed = true
		entries := append([]pendingTaskWakeEntry(nil), batch.entries...)
		hasEntries := len(entries) > 0
		if hasEntries {
			reg.beginFlushLocked(task.BotID)
		}
		if reg.pending[task.BotID] == batch {
			delete(reg.pending, task.BotID)
		}
		reg.mu.Unlock()
		batch.persistWG.Wait()
		if !hasEntries {
			return
		}
		if h.isClosed() || h.IsDraining() {
			reg.endFlush(task.BotID)
			return
		}
		h.flushTaskWakeEntriesWithDone(task.BotID, entries, 0, func() {
			reg.endFlush(task.BotID)
		})
	}) {
		reg.mu.Lock()
		if reg.pending[task.BotID] == batch {
			batch.flushed = true
			delete(reg.pending, task.BotID)
		}
		reg.mu.Unlock()
		batch.cancel()
	}
}
func hasCompletedTaskWakeNoticeEntry(entries []pendingTaskWakeEntry) bool {
	for _, e := range entries {
		if strings.TrimSpace(e.rippleID) != "" || strings.TrimSpace(e.replyToBotID) != "" {
			continue
		}
		if e.status == state.TaskStatusCompleted {
			return true
		}
	}
	return false
}
func (h *Hub) appendTaskWakeStuckNotice(botID string, entries []pendingTaskWakeEntry) bool {
	if h == nil || h.isClosed() || h.IsDraining() {
		return false
	}
	completed := make([]pendingTaskWakeEntry, 0, len(entries))
	for _, e := range entries {
		if strings.TrimSpace(e.rippleID) != "" || strings.TrimSpace(e.replyToBotID) != "" {
			continue
		}
		if e.status != state.TaskStatusCompleted {
			continue
		}
		completed = append(completed, e)
	}
	if len(completed) == 0 {
		return false
	}
	entryLabel := func(e pendingTaskWakeEntry) string {
		if lbl := strings.TrimSpace(e.label); lbl != "" {
			return lbl
		}
		if e.stage != nil {
			if lbl := strings.TrimSpace(e.stage.Title); lbl != "" {
				return lbl
			}
		}
		return e.taskID
	}
	var (
		text   string
		stage  *state.StageRef
		notice *state.LocalizedNotice
	)
	if len(completed) == 1 {
		lbl := entryLabel(completed[0])
		text = fmt.Sprintf("Background task %q completed. Open the task card to view full details.", lbl)
		stage = completed[0].stage
		notice = state.NewLocalizedNotice(state.NoticeBackgroundTasksCompleted, map[string]string{"count": "1", "labels": lbl})
	} else {
		const maxLabels = 3
		limit := len(completed)
		if limit > maxLabels {
			limit = maxLabels
		}
		labels := make([]string, 0, limit)
		for i := 0; i < limit; i++ {
			labels = append(labels, entryLabel(completed[i]))
		}
		suffix := ""
		if len(completed) > maxLabels {
			suffix = ", ..."
		}
		joinedLabels := strings.Join(labels, ", ") + suffix
		text = fmt.Sprintf("%d background tasks completed (%s). Open task details to view full output.", len(completed), joinedLabels)
		notice = state.NewLocalizedNotice(state.NoticeBackgroundTasksCompleted, map[string]string{"count": fmt.Sprintf("%d", len(completed)), "labels": joinedLabels})
	}
	var sessID string
	if h.store != nil {
		if rec, ok := h.store.Get(botID); ok {
			sessID = rec.ID
		}
	}
	h.appendBoundaryMessageAndCheckpoint(botID, state.ChatMessage{
		BotID:     botID,
		SessionID: sessID,
		Turn:      0,
		Role:      "system",
		From:      "system",
		Text:      text,
		Notice:    notice,
		Stage:     stage,
	})
	return true
}
func (h *Hub) flushTaskWakeEntries(botID string, entries []pendingTaskWakeEntry) {
	h.flushTaskWakeEntriesWithAttempt(botID, entries, 0)
}

func (h *Hub) flushTaskWakeEntriesWithAttempt(botID string, entries []pendingTaskWakeEntry, attempt int) {
	h.flushTaskWakeEntriesWithDone(botID, entries, attempt, nil)
}

func (h *Hub) flushTaskWakeEntriesWithDone(botID string, entries []pendingTaskWakeEntry, attempt int, onDone func()) {
	finish := func() {
		if onDone != nil {
			onDone()
		}
	}
	if h == nil || len(entries) == 0 || h.isClosed() || h.IsDraining() {
		finish()
		return
	}
	if !h.tryAddTask() {
		finish()
		return
	}
	go func() {
		defer h.taskWg.Done()
		defer finish()
		ctx := h.taskBaseCtx
		if ctx == nil {
			ctx = context.Background()
		}
		var (
			prompt  string
			source  string
			stage   *state.StageRef
			maxHop  int
			taskIDs = make([]string, 0, len(entries))
		)
		if len(entries) == 1 {
			prompt, source, stage, maxHop, taskIDs = entries[0].summary, "task:"+entries[0].taskID, entries[0].stage, entries[0].hop, append(taskIDs, entries[0].taskID)
		} else {
			parts := make([]string, 0, len(entries)+1)
			parts = append(parts, fmt.Sprintf("[Coalesced task completions (%d)]", len(entries)))
			for _, e := range entries {
				parts, taskIDs = append(parts, e.summary), append(taskIDs, e.taskID)
				if e.hop > maxHop {
					maxHop = e.hop
				}
				if e.stage != nil {
					stage = e.stage
				}
			}
			prompt, source = strings.Join(parts, "\n\n"), "task:batch"
		}
		var (
			noticeOnce    sync.Once
			emitNotice    = func() { noticeOnce.Do(func() { _ = h.appendTaskWakeStuckNotice(botID, entries) }) }
			wakeStarted   = make(chan struct{})
			startedFlag   atomic.Bool
			startOnce     sync.Once
			clearWakeOnce sync.Once
			clearPendingWakes = func() {
				clearWakeOnce.Do(func() {
					if h.store == nil {
						return
					}
					_ = h.store.DeletePendingTaskWakesByTaskIDs(botID, taskIDs)
					_ = h.store.MarkReceiptsInjected(taskIDs)
					for _, tid := range taskIDs {
						if latest, ok, gErr := h.store.GetBotTask(tid); gErr == nil && ok {
							h.hydrateTaskLiveState(&latest)
							h.broadcast(Event{Type: "task_updated", BotID: latest.BotID, Payload: latest})
						}
					}
				})
			}
			sendDone     = make(chan struct{})
			watchdogDone chan struct{}
		)
		if stuckDelay := h.taskWakeStuckNoticeDelay(); stuckDelay > 0 && hasCompletedTaskWakeNoticeEntry(entries) {
			watchdogDone = make(chan struct{})
			go func() {
				defer close(watchdogDone)
				timer := time.NewTimer(stuckDelay)
				defer timer.Stop()
				select {
				case <-wakeStarted:
				case <-sendDone:
				case <-ctx.Done():
				case <-timer.C:
					emitNotice()
				}
			}()
		}
		_, err := h.Send(ctx, botID, prompt, SendOptions{
			Source: source,
			Hop:    maxHop,
			Stage:  stage,
			onTurnStart: func() {
				startOnce.Do(func() {
					startedFlag.Store(true)
					close(wakeStarted)
				})
			},
		})
		close(sendDone)
		if watchdogDone != nil {
			<-watchdogDone
		}
		if err != nil {
			if errors.Is(err, ErrBotNotFound) {
				clearPendingWakes()
				return
			}
			// If the wake turn had already started and was cancelled (e.g. user clicked Stop)
			// while the hub is still running, clear the row so PendingSummary doesn't stay stuck.
			if startedFlag.Load() && errors.Is(err, context.Canceled) && !h.isClosed() && !h.IsDraining() {
				clearPendingWakes()
				return
			}
			if !errors.Is(err, context.Canceled) && !errors.Is(err, ErrHubClosed) && !errors.Is(err, ErrHubDraining) {
				log.Printf("[tasks] wake bot=%s for tasks=%v failed: %v", botID, taskIDs, err)
				emitNotice()
				if attempt < 3 && !h.isClosed() && !h.IsDraining() {
					delay := h.taskWakeRetryDelay(attempt)
					h.startTimer(delay, func() {
						if h.isClosed() || h.IsDraining() {
							return
						}
						h.flushTaskWakeEntriesWithAttempt(botID, entries, attempt+1)
					})
				}
			}
			return
		}
		clearPendingWakes()
	}()
}

func (h *Hub) taskWakeRetryDelay(attempt int) time.Duration {
	return time.Duration(attempt+1) * 5 * time.Second
}

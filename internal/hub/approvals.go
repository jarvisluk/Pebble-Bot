package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type PendingQuestion struct {
	ID             string                  `json:"id"`
	BotID          string                  `json:"botId"`
	BotName        string                  `json:"botName,omitempty"`
	TaskID         string                  `json:"taskId,omitempty"`
	TaskAlias      string                  `json:"taskAlias,omitempty"`
	TaskTitle      string                  `json:"taskTitle,omitempty"`
	TaskRequestSeq int                     `json:"taskRequestSeq,omitempty"`
	RippleID       string                  `json:"rippleId,omitempty"`
	DeviceID       string                  `json:"deviceId,omitempty"`
	Title          string                  `json:"title,omitempty"`
	Fields         []harness.QuestionField `json:"fields"`
	WaitingSec     int64                   `json:"waitingSec,omitempty"`
	CreatedAt      string                  `json:"createdAt"`
}
type pendingQuestionEntry struct {
	item          PendingQuestion
	createdAtTime time.Time
	ch            chan harness.QuestionResponse
}
type PendingApproval struct {
	ID             string                     `json:"id"`
	BotID          string                     `json:"botId"`
	BotName        string                     `json:"botName,omitempty"`
	TaskID         string                     `json:"taskId,omitempty"`
	TaskAlias      string                     `json:"taskAlias,omitempty"`
	TaskTitle      string                     `json:"taskTitle,omitempty"`
	TaskRequestSeq int                        `json:"taskRequestSeq,omitempty"`
	RippleID       string                     `json:"rippleId,omitempty"`
	DeviceID       string                     `json:"deviceId,omitempty"`
	ToolName       string                     `json:"toolName"`
	Kind           string                     `json:"kind"`
	Title          string                     `json:"title,omitempty"`
	Summary        string                     `json:"summary,omitempty"`
	RawInput       map[string]any             `json:"rawInput,omitempty"`
	Options        []harness.PermissionOption `json:"options,omitempty"`
	Mode           string                     `json:"mode,omitempty"`
	WaitingSec     int64                      `json:"waitingSec,omitempty"`
	CreatedAt      string                     `json:"createdAt"`
	ExpiresAt      string                     `json:"expiresAt,omitempty"`
}

func (h *Hub) lookupTaskAttribution(taskID string) (alias, title, rippleID string) {
	if h == nil || taskID == "" {
		return "", "", ""
	}
	h.tasksMu.RLock()
	run := h.activeTaskRunLocked(taskID)
	h.tasksMu.RUnlock()
	if run != nil {
		return run.alias, run.title, run.rippleID
	}
	if h.store == nil {
		return "", "", ""
	}
	task, found, err := h.store.GetBotTask(taskID)
	if err != nil || !found {
		return "", "", ""
	}
	return strings.TrimSpace(task.Alias), strings.TrimSpace(task.Title), strings.TrimSpace(task.RippleID)
}

type pendingApprovalEntry struct {
	item          PendingApproval
	createdAtTime time.Time
	expiresAt     time.Time
	ch            chan harness.PermissionResponse
	persistent    bool
	timer         *time.Timer
	resolveOnce   sync.Once
	onResolve     func(harness.PermissionResponse)
}

func (e *pendingApprovalEntry) resolve(resp harness.PermissionResponse) {
	if e == nil {
		return
	}
	e.resolveOnce.Do(func() {
		if e.timer != nil {
			e.timer.Stop()
		}
		if e.ch != nil {
			select {
			case e.ch <- resp:
			default:
			}
		}
		if e.onResolve != nil {
			e.onResolve(resp)
		}
	})
}

func isUserDirectSource(opts SendOptions) bool {
	if opts.FromBotID != "" || isInternalSystemWakeupSource(opts) {
		return false
	}
	src := strings.ToLower(strings.TrimSpace(opts.Source))
	if src == "webhook" || hasSourceKind(src, "bot") || hasSourceKind(src, "bot_reply") {
		return false
	}
	return true
}
func isInteractiveQuestionSource(opts SendOptions) bool {
	return !isCompactSource(opts)
}
func newQuestionID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "q_" + hex.EncodeToString(b)
}
func (h *Hub) listQuestionsLocked(botID string) []PendingQuestion {
	now := h.now().UTC()
	items := make([]PendingQuestion, 0, len(h.questions))
	for _, entry := range h.questions {
		if botID != "" && entry.item.BotID != botID {
			continue
		}
		it := entry.item
		ts := entry.createdAtTime
		if ts.IsZero() {
			ts = parseCreatedAtOrZero(it.CreatedAt)
		}
		if !ts.IsZero() {
			it.WaitingSec = max(int64(0), int64(now.Sub(ts).Seconds()))
		}
		items = append(items, it)
	}
	if len(items) > 1 {
		slices.SortFunc(items, func(a, b PendingQuestion) int {
			if c := cmp.Compare(a.CreatedAt, b.CreatedAt); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
	}
	return items
}
func (h *Hub) ListQuestions(botID string) []PendingQuestion {
	h.questionsMu.RLock()
	localItems := h.listQuestionsLocked(botID)
	h.questionsMu.RUnlock()
	return h.mergeRemoteQuestions(localItems, botID)
}
func (h *Hub) countQuestions() int {
	if !h.hasRemotePendingQuestions() {
		h.questionsMu.RLock()
		n := len(h.questions)
		h.questionsMu.RUnlock()
		return n
	}
	h.questionsMu.RLock()
	localCount := len(h.questions)
	var localIDs map[string]struct{}
	if localCount > 0 {
		localIDs = make(map[string]struct{}, localCount)
		for _, entry := range h.questions {
			if id := entry.item.ID; id != "" {
				localIDs[id] = struct{}{}
			}
		}
	}
	h.questionsMu.RUnlock()
	now := h.now()
	h.remoteLiveMu.RLock()
	n := h.remoteLiveQuestions.countLocked(localCount, localIDs, now, questionPendingSpec)
	h.remoteLiveMu.RUnlock()
	return n
}
func (h *Hub) SnapshotActiveLocalQuestions() []PendingQuestion {
	if h == nil {
		return nil
	}
	h.questionsMu.RLock()
	defer h.questionsMu.RUnlock()
	if len(h.questions) == 0 {
		return nil
	}
	return h.listQuestionsLocked("")
}
func (h *Hub) broadcastQuestions(items []PendingQuestion) {
	if items == nil {
		items = []PendingQuestion{}
	}
	h.notifyLocalLiveEvent(Event{Type: "questions", Payload: QuestionsPayload{Items: items}})
	merged := h.mergeRemoteQuestions(items, "")
	h.BroadcastLocalSSE("questions", "", QuestionsPayload{Items: merged})
	if h.push != nil {
		h.push.EnqueueEvent("questions", "", QuestionsPayload{Items: items})
	}
	h.notifyDrainState()
}
func (h *Hub) AskQuestion(ctx context.Context, bot config.BotConfig, req harness.QuestionRequest) (harness.QuestionResponse, error) {
	return h.AskQuestionForTask(ctx, bot, "", "", req)
}
func (h *Hub) AskQuestionForTask(ctx context.Context, bot config.BotConfig, taskID, deviceID string, req harness.QuestionRequest) (harness.QuestionResponse, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	taskID, deviceID = strings.TrimSpace(taskID), strings.TrimSpace(deviceID)
	taskAlias, taskTitle, rippleID := h.lookupTaskAttribution(taskID)
	taskReqSeq := h.nextTaskInteractionSeq(taskID)
	id, fields := newQuestionID(), make([]harness.QuestionField, len(req.Fields))
	copy(fields, req.Fields)
	createdAt := h.now().UTC()
	entry := &pendingQuestionEntry{item: PendingQuestion{ID: id, BotID: bot.ID, BotName: bot.Name, TaskID: taskID, TaskAlias: taskAlias, TaskTitle: taskTitle, TaskRequestSeq: taskReqSeq, RippleID: rippleID, DeviceID: deviceID, Title: req.Title, Fields: fields, CreatedAt: createdAt.Format(time.RFC3339Nano)}, createdAtTime: createdAt, ch: make(chan harness.QuestionResponse, 1)}
	var items []PendingQuestion
	h.questionsMu.Lock()
	h.questions[id] = entry
	if taskID == "" {
		items = h.listQuestionsLocked("")
	}
	h.questionsMu.Unlock()
	if taskID != "" {
		evPayload := map[string]any{"questionId": id, "title": req.Title, "deviceId": deviceID, "taskRequestSeq": taskReqSeq}
		zzIf(taskAlias != "", func() { evPayload["taskAlias"] = taskAlias })
		zzIf(taskTitle != "", func() { evPayload["taskTitle"] = taskTitle })
		zzIf(rippleID != "", func() { evPayload["rippleId"] = rippleID })
		h.setTaskWaitingState(taskID, bot.ID, state.TaskStatusWaitingQuestion, state.TaskEventQuestion, evPayload)
		h.questionsMu.Lock()
		items = h.listQuestionsLocked("")
		h.questionsMu.Unlock()
	}
	h.clearComposerPredictionIfActive(bot.ID)
	h.broadcastQuestions(items)
	defer func() {
		h.questionsMu.Lock()
		if _, existed := h.questions[id]; existed {
			delete(h.questions, id)
			items := h.listQuestionsLocked("")
			h.questionsMu.Unlock()
			h.broadcastQuestions(items)
		} else {
			h.questionsMu.Unlock()
		}
		zzIf(taskID != "", func() { h.restoreTaskRunningState(taskID, bot.ID, state.TaskStatusWaitingQuestion) })
	}()
	resumeTurnTimeout := harness.PauseTurnTimeout(ctx)
	defer resumeTurnTimeout()
	if taskID != "" && h.isManagedDeliveryTask(taskID) {
		resumeLaneTimeout := h.pauseBotLaneTurnTimeout(bot.ID)
		defer resumeLaneTimeout()
	}
	select {
	case resp := <-entry.ch:
		return resp, nil
	case <-ctx.Done():
		return harness.QuestionResponse{Cancelled: true}, ctx.Err()
	}
}
func (h *Hub) CancelQuestionsByBot(botID string) int {
	botID = strings.TrimSpace(botID)
	h.questionsMu.Lock()
	var cancelled []*pendingQuestionEntry
	for id, entry := range h.questions {
		if botID == "" || entry.item.BotID == botID {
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
	zzIf(len(cancelled) > 0, func() { h.broadcastQuestions(items) })
	return len(cancelled)
}
func (h *Hub) CancelQuestionsByTask(taskID string) int {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return 0
	}
	h.questionsMu.Lock()
	var cancelled []*pendingQuestionEntry
	for id, entry := range h.questions {
		if entry.item.TaskID == taskID {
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
	zzIf(len(cancelled) > 0, func() { h.broadcastQuestions(items) })
	return len(cancelled)
}
func (h *Hub) CancelQuestionsByHost(hostID string) int {
	if hostID = strings.TrimSpace(hostID); hostID == "" {
		return 0
	}
	h.questionsMu.Lock()
	var cancelled []*pendingQuestionEntry
	for id, entry := range h.questions {
		if matchesOfflineHostTarget(entry.item.DeviceID, hostID) {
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
	zzIf(len(cancelled) > 0, func() { h.broadcastQuestions(items) })
	return len(cancelled)
}
func (h *Hub) AnswerQuestion(id string, answers map[string]any, cancelled bool, message string) ([]PendingQuestion, error) {
	h.questionsMu.Lock()
	entry, ok := h.questions[id]
	if !ok {
		h.questionsMu.Unlock()
		return nil, ErrQuestionNotFound
	}
	delete(h.questions, id)
	items := h.listQuestionsLocked("")
	h.questionsMu.Unlock()
	select {
	case entry.ch <- harness.QuestionResponse{Answers: answers, Cancelled: cancelled, Message: message}:
	default:
	}
	h.broadcastQuestions(items)
	return items, nil
}
func (h *Hub) hasPendingQuestionForTask(taskID string) bool {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return false
	}
	h.questionsMu.RLock()
	defer h.questionsMu.RUnlock()
	for _, entry := range h.questions {
		if entry.item.TaskID == taskID {
			return true
		}
	}
	return false
}
func (h *Hub) hasPendingApprovalForTask(taskID string) bool {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return false
	}
	h.approvalsMu.RLock()
	defer h.approvalsMu.RUnlock()
	for _, entry := range h.approvals {
		if entry.item.TaskID == taskID {
			return true
		}
	}
	return false
}
func newApprovalID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "apr_" + hex.EncodeToString(b)
}
func (h *Hub) listApprovalsLocked(botID string) []PendingApproval {
	now := h.now().UTC()
	items := make([]PendingApproval, 0, len(h.approvals))
	for _, entry := range h.approvals {
		if botID != "" && entry.item.BotID != botID {
			continue
		}
		it := entry.item
		ts := entry.createdAtTime
		if ts.IsZero() {
			ts = parseCreatedAtOrZero(it.CreatedAt)
		}
		if !ts.IsZero() {
			it.WaitingSec = max(int64(0), int64(now.Sub(ts).Seconds()))
		}
		items = append(items, it)
	}
	if len(items) > 1 {
		slices.SortFunc(items, func(a, b PendingApproval) int {
			if c := cmp.Compare(a.CreatedAt, b.CreatedAt); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
	}
	return items
}
func (h *Hub) ListApprovals(botID string) []PendingApproval {
	h.approvalsMu.RLock()
	localItems := h.listApprovalsLocked(botID)
	h.approvalsMu.RUnlock()
	return h.mergeRemoteApprovals(localItems, botID)
}
func (h *Hub) countApprovals() int {
	if !h.hasRemotePendingApprovals() {
		h.approvalsMu.RLock()
		n := len(h.approvals)
		h.approvalsMu.RUnlock()
		return n
	}
	h.approvalsMu.RLock()
	localCount := len(h.approvals)
	var localIDs map[string]struct{}
	if localCount > 0 {
		localIDs = make(map[string]struct{}, localCount)
		for _, entry := range h.approvals {
			if id := entry.item.ID; id != "" {
				localIDs[id] = struct{}{}
			}
		}
	}
	h.approvalsMu.RUnlock()
	now := h.now()
	h.remoteLiveMu.RLock()
	n := h.remoteLiveApprovals.countLocked(localCount, localIDs, now, approvalPendingSpec)
	h.remoteLiveMu.RUnlock()
	return n
}
func (h *Hub) SnapshotActiveLocalApprovals() []PendingApproval {
	if h == nil {
		return nil
	}
	h.approvalsMu.RLock()
	defer h.approvalsMu.RUnlock()
	if len(h.approvals) == 0 {
		return nil
	}
	return h.listApprovalsLocked("")
}
func (h *Hub) broadcastApprovals(items []PendingApproval) {
	if items == nil {
		items = []PendingApproval{}
	}
	h.notifyLocalLiveEvent(Event{Type: "approvals", Payload: ApprovalsPayload{Items: items}})
	merged := h.mergeRemoteApprovals(items, "")
	h.BroadcastLocalSSE("approvals", "", ApprovalsPayload{Items: merged})
	if h.push != nil {
		h.push.EnqueueEvent("approvals", "", ApprovalsPayload{Items: items})
	}
	h.notifyDrainState()
}
func approvalAllowKey(req harness.PermissionRequest) string {
	name := strings.ToLower(strings.TrimSpace(req.ToolName))
	zzIf(name == "", func() { name = strings.ToLower(strings.TrimSpace(req.Kind)) })
	return cmp.Or(name, "tool")
}
func scopedApprovalAllowKey(taskID, deviceID string, req harness.PermissionRequest) string {
	dev := strings.TrimSpace(deviceID)
	zzIf(dev == "" || strings.EqualFold(dev, "local"), func() { dev = "local" })
	taskScope := "main"
	if tid := strings.TrimSpace(taskID); tid != "" {
		taskScope = "task:" + tid
	}
	return dev + "\x00" + taskScope + "\x00" + approvalAllowKey(req)
}
func (h *Hub) isSessionAllowed(botID, key string) bool {
	if botID == "" || key == "" {
		return false
	}
	h.allowlistMu.RLock()
	defer h.allowlistMu.RUnlock()
	return h.sessionAllow[botID][key]
}
func (h *Hub) addSessionAllow(botID, key string) {
	if botID == "" || key == "" {
		return
	}
	h.allowlistMu.Lock()
	zzIf(h.sessionAllow == nil, func() { h.sessionAllow = make(map[string]map[string]bool) })
	m := h.sessionAllow[botID]
	if m == nil {
		m = make(map[string]bool)
		h.sessionAllow[botID] = m
	}
	m[key] = true
	h.allowlistMu.Unlock()
}
func (h *Hub) clearSessionAllow(botID string) {
	if botID == "" {
		return
	}
	h.allowlistMu.Lock()
	delete(h.sessionAllow, botID)
	h.allowlistMu.Unlock()
}
func (h *Hub) clearTaskSessionAllow(botID, taskID string) {
	botID, taskID = strings.TrimSpace(botID), strings.TrimSpace(taskID)
	if botID == "" || taskID == "" {
		return
	}
	marker := "\x00task:" + taskID + "\x00"
	h.allowlistMu.Lock()
	if m := h.sessionAllow[botID]; m != nil {
		for k := range m {
			zzIf(strings.Contains(k, marker), func() { delete(m, k) })
		}
		zzIf(len(m) == 0, func() { delete(h.sessionAllow, botID) })
	}
	h.allowlistMu.Unlock()
}
func (h *Hub) CancelApprovalsByTask(taskID string) int {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return 0
	}
	h.approvalsMu.Lock()
	var cancelled []*pendingApprovalEntry
	for id, entry := range h.approvals {
		if entry.item.TaskID == taskID {
			delete(h.approvals, id)
			cancelled = append(cancelled, entry)
		}
	}
	items := h.listApprovalsLocked("")
	h.approvalsMu.Unlock()
	zzIf(len(cancelled) > 0, func() { h.broadcastApprovals(items) })
	for _, entry := range cancelled {
		entry.resolve(harness.PermissionResponse{Decision: "cancelled", Reason: "cancelled"})
	}
	return len(cancelled)
}
func (h *Hub) CancelApprovalsByBot(botID string) int {
	return h.cancelApprovalsByBot(botID, botID == "")
}
func (h *Hub) CancelAllApprovalsByBot(botID string) int {
	return h.cancelApprovalsByBot(botID, true)
}
func (h *Hub) cancelApprovalsByBot(botID string, includePersistent bool) int {
	h.approvalsMu.Lock()
	var cancelled []*pendingApprovalEntry
	for id, entry := range h.approvals {
		if botID != "" && entry.item.BotID != botID {
			continue
		}
		if !includePersistent && entry.persistent {
			continue
		}
		delete(h.approvals, id)
		cancelled = append(cancelled, entry)
	}
	items := h.listApprovalsLocked("")
	h.approvalsMu.Unlock()
	zzIf(len(cancelled) > 0, func() { h.broadcastApprovals(items) })
	for _, entry := range cancelled {
		entry.resolve(harness.PermissionResponse{Decision: "cancelled", Reason: "cancelled"})
	}
	return len(cancelled)
}
func (h *Hub) CancelApprovalsByHost(hostID string) int {
	if hostID = strings.TrimSpace(hostID); hostID == "" {
		return 0
	}
	h.approvalsMu.Lock()
	var cancelled []*pendingApprovalEntry
	for id, entry := range h.approvals {
		if matchesOfflineHostTarget(entry.item.DeviceID, hostID) {
			delete(h.approvals, id)
			cancelled = append(cancelled, entry)
		}
	}
	items := h.listApprovalsLocked("")
	h.approvalsMu.Unlock()
	zzIf(len(cancelled) > 0, func() { h.broadcastApprovals(items) })
	for _, entry := range cancelled {
		entry.resolve(harness.PermissionResponse{Decision: "cancelled", Reason: "host_offline"})
	}
	return len(cancelled)
}
func (h *Hub) CancelPendingUpdateApprovals(reason string) int {
	if h == nil {
		return 0
	}
	r := cmp.Or(strings.TrimSpace(reason), "cancelled")
	h.approvalsMu.Lock()
	var cancelled []*pendingApprovalEntry
	for id, entry := range h.approvals {
		if entry != nil && isUpdateApproval(entry.item) {
			delete(h.approvals, id)
			h.recordSettledUpdateApprovalLocked(id, "cancelled")
			cancelled = append(cancelled, entry)
		}
	}
	items := h.listApprovalsLocked("")
	h.approvalsMu.Unlock()
	zzIf(len(cancelled) > 0, func() { h.broadcastApprovals(items) })
	for _, entry := range cancelled {
		entry.resolve(harness.PermissionResponse{Decision: "cancelled", Reason: r})
	}
	return len(cancelled)
}
func (h *Hub) expireApproval(id string) {
	if h == nil {
		return
	}
	h.approvalsMu.Lock()
	entry, ok := h.approvals[id]
	if !ok {
		h.approvalsMu.Unlock()
		return
	}
	delete(h.approvals, id)
	if isUpdateApproval(entry.item) {
		h.recordSettledUpdateApprovalLocked(id, "expired")
	}
	items := h.listApprovalsLocked("")
	h.approvalsMu.Unlock()
	h.broadcastApprovals(items)
	entry.resolve(harness.PermissionResponse{Decision: "expired", Reason: "update approval expired"})
}
func (h *Hub) AppendSystemMessage(botID, text string) {
	if h == nil || strings.TrimSpace(botID) == "" || strings.TrimSpace(text) == "" {
		return
	}
	sessID, turn := h.currentMessageTurnContext(botID)
	h.appendMessage(state.ChatMessage{
		BotID:     strings.TrimSpace(botID),
		SessionID: sessID,
		Turn:      turn,
		Role:      "system",
		From:      "system",
		Text:      strings.TrimSpace(text),
	})
}
func (h *Hub) auditApproval(botID, taskID string, req harness.PermissionRequest, resp harness.PermissionResponse) {
	if h.store == nil && h.messages == nil {
		return
	}
	tool := cmp.Or(strings.TrimSpace(req.ToolName), req.Kind)
	tool = cmp.Or(tool, "tool")
	summary := firstLineSummary(req.Summary, 80)
	var text string
	var notice *state.LocalizedNotice
	switch resp.Decision {
	case "allow_once":
		if summary != "" {
			text = fmt.Sprintf("Approved %s: %s", tool, summary)
		} else {
			text = fmt.Sprintf("Approved %s", tool)
		}
		notice = state.NewLocalizedNotice(state.NoticeApprovalAllowedOnce, map[string]string{"tool": tool, "summary": summary})
	case "allow_always":
		text = fmt.Sprintf("Always allowed for this session: %s", tool)
		notice = state.NewLocalizedNotice(state.NoticeApprovalAllowedSession, map[string]string{"tool": tool})
	case "reject":
		if summary != "" {
			text = fmt.Sprintf("Rejected %s: %s", tool, summary)
		} else {
			text = fmt.Sprintf("Rejected %s", tool)
		}
		rejectReason := firstLineSummary(resp.Reason, 80)
		if rejectReason != "" {
			text += fmt.Sprintf(" (%s)", rejectReason)
		}
		notice = state.NewLocalizedNotice(state.NoticeApprovalRejected, map[string]string{"tool": tool, "summary": summary, "reason": rejectReason})
	default:
		return
	}
	if taskID != "" {
		if h.store != nil {
			_, _ = h.store.AppendBotTaskEvent(taskID, botID, state.TaskEventApproval, map[string]any{"toolName": tool, "decision": resp.Decision, "reason": resp.Reason, "text": text})
		}
		return
	}
	var sessID string
	var turn int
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
	h.appendMessage(state.ChatMessage{BotID: botID, SessionID: sessID, Turn: turn, Role: "system", From: "system", Text: text, Notice: notice})
}
func (h *Hub) RequestApproval(ctx context.Context, bot config.BotConfig, mode string, req harness.PermissionRequest) (harness.PermissionResponse, error) {
	return h.RequestApprovalForTask(ctx, bot, "", "", mode, req)
}
func (h *Hub) RequestApprovalForTask(ctx context.Context, bot config.BotConfig, taskID, deviceID, mode string, req harness.PermissionRequest) (harness.PermissionResponse, error) {
	_, resp, err := h.requestApprovalForTaskWithTTL(ctx, bot, taskID, deviceID, mode, req, 0)
	return resp, err
}
func (h *Hub) recordSettledUpdateApprovalLocked(id, outcome string) {
	if id == "" || outcome == "" {
		return
	}
	if h.settledUpdateApprovals == nil {
		h.settledUpdateApprovals = make(map[string]string)
	}
	if len(h.settledUpdateApprovals) >= 64 {
		for k := range h.settledUpdateApprovals {
			delete(h.settledUpdateApprovals, k)
			if len(h.settledUpdateApprovals) < 48 {
				break
			}
		}
	}
	h.settledUpdateApprovals[id] = outcome
}
func (h *Hub) requestApprovalForTaskWithTTL(ctx context.Context, bot config.BotConfig, taskID, deviceID, mode string, req harness.PermissionRequest, ttl time.Duration) (string, harness.PermissionResponse, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	taskID, deviceID = strings.TrimSpace(taskID), strings.TrimSpace(deviceID)
	allowKey := scopedApprovalAllowKey(taskID, deviceID, req)
	allowSessionCache := !isHumanOnlyOnceApprovalRequest(req)
	if allowSessionCache && h.isSessionAllowed(bot.ID, allowKey) {
		var allowAlwaysID, fallbackID string
		for _, opt := range req.Options {
			if opt.Kind == "allow_once" && opt.ID != "session_allow" {
				return "", harness.PermissionResponse{Decision: "allow_once", OptionID: opt.ID}, nil
			}
			zzIf(opt.Kind == "allow_always" && opt.ID != "session_allow" && allowAlwaysID == "", func() { allowAlwaysID = opt.ID })
			zzIf((opt.Kind == "allow_once" || opt.Kind == "allow_always") && fallbackID == "", func() { fallbackID = opt.ID })
		}
		if allowAlwaysID != "" {
			return "", harness.PermissionResponse{Decision: "allow_once", OptionID: allowAlwaysID}, nil
		}
		return "", harness.PermissionResponse{Decision: "allow_once", OptionID: fallbackID}, nil
	}
	id := newApprovalID()
	taskAlias, taskTitle, rippleID := h.lookupTaskAttribution(taskID)
	taskReqSeq := h.nextTaskInteractionSeq(taskID)
	opts := make([]harness.PermissionOption, len(req.Options))
	copy(opts, req.Options)
	zzIf(len(opts) == 0, func() { opts = harness.StandardPermissionOptions(true) })
	kind := req.Kind
	zzIf(kind == "", func() { kind = harness.ClassifyToolKind(req.ToolName) })
	createdAt := h.now().UTC()
	var expiresAt time.Time
	var expiresAtStr string
	if ttl > 0 {
		expiresAt = createdAt.Add(ttl)
		expiresAtStr = expiresAt.Format(time.RFC3339Nano)
	}
	entry := &pendingApprovalEntry{item: PendingApproval{ID: id, BotID: bot.ID, BotName: bot.Name, TaskID: taskID, TaskAlias: taskAlias, TaskTitle: taskTitle, TaskRequestSeq: taskReqSeq, RippleID: rippleID, DeviceID: deviceID, ToolName: req.ToolName, Kind: kind, Title: req.Title, Summary: req.Summary, RawInput: harness.SanitizePermissionInput(req.RawInput), Options: opts, Mode: mode, CreatedAt: createdAt.Format(time.RFC3339Nano), ExpiresAt: expiresAtStr}, createdAtTime: createdAt, expiresAt: expiresAt, ch: make(chan harness.PermissionResponse, 1)}
	var items []PendingApproval
	h.approvalsMu.Lock()
	h.approvals[id] = entry
	if taskID == "" {
		items = h.listApprovalsLocked("")
	}
	h.approvalsMu.Unlock()
	if taskID != "" {
		evPayload := map[string]any{"approvalId": id, "toolName": req.ToolName, "kind": kind, "title": req.Title, "summary": req.Summary, "deviceId": deviceID, "taskRequestSeq": taskReqSeq}
		zzIf(taskAlias != "", func() { evPayload["taskAlias"] = taskAlias })
		zzIf(taskTitle != "", func() { evPayload["taskTitle"] = taskTitle })
		zzIf(rippleID != "", func() { evPayload["rippleId"] = rippleID })
		h.setTaskWaitingState(taskID, bot.ID, state.TaskStatusWaitingApproval, state.TaskEventApproval, evPayload)
		h.approvalsMu.Lock()
		items = h.listApprovalsLocked("")
		h.approvalsMu.Unlock()
	}
	h.clearComposerPredictionIfActive(bot.ID)
	h.broadcastApprovals(items)
	defer func() {
		h.approvalsMu.Lock()
		if _, existed := h.approvals[id]; existed {
			delete(h.approvals, id)
			if isUpdateApproval(entry.item) {
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					h.recordSettledUpdateApprovalLocked(id, "expired")
				} else if ctx.Err() != nil {
					h.recordSettledUpdateApprovalLocked(id, "cancelled")
				}
			}
			items := h.listApprovalsLocked("")
			h.approvalsMu.Unlock()
			h.broadcastApprovals(items)
		} else {
			h.approvalsMu.Unlock()
		}
		zzIf(taskID != "", func() { h.restoreTaskRunningState(taskID, bot.ID, state.TaskStatusWaitingApproval) })
	}()
	resumeTurnTimeout := harness.PauseTurnTimeout(ctx)
	defer resumeTurnTimeout()
	if taskID != "" && h.isManagedDeliveryTask(taskID) {
		resumeLaneTimeout := h.pauseBotLaneTurnTimeout(bot.ID)
		defer resumeLaneTimeout()
	}
	select {
	case resp := <-entry.ch:
		zzIf(allowSessionCache && resp.Decision == "allow_always", func() { h.addSessionAllow(bot.ID, allowKey) })
		zzIf(resp.Decision != "cancelled" && resp.Decision != "superseded" && resp.Decision != "expired", func() { h.auditApproval(bot.ID, taskID, req, resp) })
		return id, resp, nil
	case <-ctx.Done():
		return id, harness.PermissionResponse{Decision: "cancelled"}, ctx.Err()
	}
}
func (h *Hub) canCoordinatorApprove(botID string) bool {
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if lane, ok := h.lanes[botID]; ok {
		return lane.bot.CanCoordinatorApprove(h.cfg)
	}
	if h.cfg != nil && h.cfg.CoordinatorCanApprove != nil {
		return *h.cfg.CoordinatorCanApprove
	}
	return false
}
func (h *Hub) ReplyApprovalAsCoordinator(callerBotID, id, decision, optionID, reason string) ([]PendingApproval, error) {
	callerBotID, decision = strings.TrimSpace(callerBotID), strings.ToLower(strings.TrimSpace(decision))
	switch decision {
	case "allow_once", "reject":
	case "allow_always":
		return nil, fmt.Errorf("%w: coordinator approval only permits allow_once or reject (allow_always requires human approval)", ErrForbidden)
	default:
		return nil, fmt.Errorf("invalid decision %q (expected allow_once or reject)", decision)
	}
	zzIf(strings.EqualFold(strings.TrimSpace(optionID), "session_allow"), func() { optionID = "" })
	if callerBotID == "" {
		return nil, fmt.Errorf("%w: callerBotId is required for coordinator approval", ErrForbidden)
	}
	h.approvalsMu.RLock()
	entry, ok := h.approvals[id]
	var item PendingApproval
	zzIf(ok, func() { item = entry.item })
	h.approvalsMu.RUnlock()
	if !ok {
		return nil, ErrApprovalNotFound
	}
	if item.TaskID == "" {
		return nil, fmt.Errorf("%w: coordinator cannot approve non-task prompts", ErrForbidden)
	}
	if isCrossBotApproval(item) {
		return nil, fmt.Errorf("%w: cross-bot modification requires human approval", ErrForbidden)
	}
	if isUpdateApproval(item) {
		return nil, fmt.Errorf("%w: runtime update requires human approval", ErrForbidden)
	}
	if isWorkspaceAuthApproval(item) {
		return nil, fmt.Errorf("%w: workspace authorization requires human approval", ErrForbidden)
	}
	authorizedOwner := item.BotID == callerBotID
	if !authorizedOwner && h.store != nil {
		if t, found, _ := h.store.GetBotTask(item.TaskID); found && t.ParentTaskID != "" {
			if pt, pfound, _ := h.store.GetBotTask(t.ParentTaskID); pfound && pt.BotID == callerBotID {
				authorizedOwner = true
			}
		}
	}
	if !authorizedOwner {
		return nil, fmt.Errorf("%w: bot %q is not the coordinator for task %q", ErrForbidden, callerBotID, item.TaskID)
	}
	if !h.canCoordinatorApprove(item.BotID) && !h.canCoordinatorApprove(callerBotID) {
		return nil, fmt.Errorf("%w: coordinator approval is disabled for bot %q", ErrForbidden, item.BotID)
	}
	return h.ReplyApproval(id, decision, optionID, reason)
}
func (h *Hub) ReplyApproval(id, decision, optionID, reason string) ([]PendingApproval, error) {
	decision = strings.ToLower(strings.TrimSpace(decision))
	switch decision {
	case "allow_once", "allow_always", "reject":
	default:
		return nil, fmt.Errorf("invalid decision %q (expected allow_once, allow_always, or reject)", decision)
	}
	now := h.now().UTC()
	h.approvalsMu.Lock()
	entry, ok := h.approvals[id]
	if !ok {
		settled := h.settledUpdateApprovals[id]
		h.approvalsMu.Unlock()
		switch settled {
		case "superseded":
			return nil, ErrUpdateApprovalSuperseded
		case "expired":
			return nil, ErrUpdateApprovalTimeout
		case "cancelled":
			return nil, ErrUpdateApprovalCancelled
		default:
			return nil, ErrApprovalNotFound
		}
	}
	if !entry.expiresAt.IsZero() && !now.Before(entry.expiresAt) {
		delete(h.approvals, id)
		if isUpdateApproval(entry.item) {
			h.recordSettledUpdateApprovalLocked(id, "expired")
		}
		items := h.listApprovalsLocked("")
		h.approvalsMu.Unlock()
		h.broadcastApprovals(items)
		entry.resolve(harness.PermissionResponse{Decision: "expired", Reason: "update approval expired"})
		return nil, ErrUpdateApprovalTimeout
	}
	delete(h.approvals, id)
	items := h.listApprovalsLocked("")
	h.approvalsMu.Unlock()
	h.broadcastApprovals(items)
	entry.resolve(harness.PermissionResponse{Decision: decision, OptionID: strings.TrimSpace(optionID), Reason: strings.TrimSpace(reason)})
	return items, nil
}

const CrossBotApprovalToolPrefix = "cross_bot:"

type CrossBotApprovalRequest struct {
	CallerBotID string
	TaskID      string
	DeviceID    string
	TargetBotID string
	Action      string
	Title       string
	Summary     string
	RawInput    map[string]any
	AllowAlways bool
}

func isCrossBotApproval(item PendingApproval) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(item.ToolName)), CrossBotApprovalToolPrefix)
}

func (h *Hub) RequestCrossBotApproval(ctx context.Context, req CrossBotApprovalRequest) error {
	if h == nil {
		return nil
	}
	callerID := strings.TrimSpace(req.CallerBotID)
	targetID := strings.TrimSpace(req.TargetBotID)
	if callerID == "" || targetID == "" || callerID == targetID {
		return nil
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	zzIf(action == "", func() { action = "modify" })
	callerBot, ok := h.GetBot(callerID)
	if !ok {
		callerBot = config.BotConfig{ID: callerID, Name: callerID}
	}
	callerName := cmp.Or(strings.TrimSpace(callerBot.Name), callerID)
	targetName := targetID
	if tb, ok := h.GetBot(targetID); ok && strings.TrimSpace(tb.Name) != "" {
		targetName = strings.TrimSpace(tb.Name)
	}
	title := strings.TrimSpace(req.Title)
	zzIf(title == "", func() { title = fmt.Sprintf("Modify bot %q", targetName) })
	summary := strings.TrimSpace(req.Summary)
	zzIf(summary == "", func() {
		summary = fmt.Sprintf("Bot %q requests permission to run %s on bot %q.", callerName, action, targetName)
	})
	rawInput := make(map[string]any, len(req.RawInput)+3)
	for k, v := range req.RawInput {
		rawInput[k] = v
	}
	rawInput["callerBotId"] = callerID
	rawInput["targetBotId"] = targetID
	rawInput["action"] = action
	permReq := harness.PermissionRequest{
		ToolName: CrossBotApprovalToolPrefix + action + ":" + targetID,
		Kind:     "write",
		Title:    title,
		Summary:  summary,
		RawInput: rawInput,
		Options:  harness.StandardPermissionOptions(req.AllowAlways),
	}
	resumeTurnTimeout := h.PauseTurnTimeoutForTakeover(req.TaskID, callerID)
	defer resumeTurnTimeout()
	resp, err := h.RequestApprovalForTask(ctx, callerBot, req.TaskID, req.DeviceID, config.PermissionModeAsk, permReq)
	if err != nil {
		return fmt.Errorf("%w: cross-bot modification of bot %q cancelled: %v", ErrForbidden, targetID, err)
	}
	switch resp.Decision {
	case "allow_once", "allow_always":
		return nil
	default:
		if reason := strings.TrimSpace(resp.Reason); reason != "" {
			return fmt.Errorf("%w: cross-bot modification of bot %q denied by user: %s", ErrForbidden, targetID, reason)
		}
		return fmt.Errorf("%w: cross-bot modification of bot %q denied by user", ErrForbidden, targetID)
	}
}

const (
	UpdateApprovalToolName        = "update_apply"
	UpdateApprovalKind            = "update"
	UpdateApprovalOptionGraceful  = "upgrade_graceful"
	UpdateApprovalOptionImmediate = "upgrade_immediate"
)

var (
	ErrUpdateApprovalTimeout    = errors.New("update approval timed out")
	ErrUpdateApprovalCancelled  = errors.New("update approval cancelled")
	ErrUpdateApprovalSuperseded = errors.New("update approval superseded by a newer request")
	updateApprovalTimeout       = 24 * time.Hour
)

const updateApprovalSlowCreateThreshold = 50 * time.Millisecond

// UpdateApprovalStats captures lock-free metrics for update approval flows.
type UpdateApprovalStats struct {
	CreateCalls           int64
	CreateSuccess         int64
	CreateErrors          int64
	SupersededCount       int64
	ResolveCount          int64
	AllowGraceful         int64
	AllowImmediate        int64
	Rejected              int64
	Expired               int64
	Cancelled             int64
	TotalCreateDurationNs int64
	TotalWaitDurationNs   int64
	LastWaitDurationNs    int64
}

var (
	updateApprovalCreateCalls     atomic.Int64
	updateApprovalCreateSuccess   atomic.Int64
	updateApprovalCreateErrors    atomic.Int64
	updateApprovalSupersededCount atomic.Int64
	updateApprovalResolveCount    atomic.Int64
	updateApprovalAllowGraceful   atomic.Int64
	updateApprovalAllowImmediate  atomic.Int64
	updateApprovalRejected        atomic.Int64
	updateApprovalExpired         atomic.Int64
	updateApprovalCancelled       atomic.Int64
	updateApprovalCreateDurNs     atomic.Int64
	updateApprovalWaitDurNs       atomic.Int64
	updateApprovalLastWaitDurNs   atomic.Int64
)

func GetUpdateApprovalStats() UpdateApprovalStats {
	return UpdateApprovalStats{
		CreateCalls:           updateApprovalCreateCalls.Load(),
		CreateSuccess:         updateApprovalCreateSuccess.Load(),
		CreateErrors:          updateApprovalCreateErrors.Load(),
		SupersededCount:       updateApprovalSupersededCount.Load(),
		ResolveCount:          updateApprovalResolveCount.Load(),
		AllowGraceful:         updateApprovalAllowGraceful.Load(),
		AllowImmediate:        updateApprovalAllowImmediate.Load(),
		Rejected:              updateApprovalRejected.Load(),
		Expired:               updateApprovalExpired.Load(),
		Cancelled:             updateApprovalCancelled.Load(),
		TotalCreateDurationNs: updateApprovalCreateDurNs.Load(),
		TotalWaitDurationNs:   updateApprovalWaitDurNs.Load(),
		LastWaitDurationNs:    updateApprovalLastWaitDurNs.Load(),
	}
}

func ResetUpdateApprovalStats() {
	updateApprovalCreateCalls.Store(0)
	updateApprovalCreateSuccess.Store(0)
	updateApprovalCreateErrors.Store(0)
	updateApprovalSupersededCount.Store(0)
	updateApprovalResolveCount.Store(0)
	updateApprovalAllowGraceful.Store(0)
	updateApprovalAllowImmediate.Store(0)
	updateApprovalRejected.Store(0)
	updateApprovalExpired.Store(0)
	updateApprovalCancelled.Store(0)
	updateApprovalCreateDurNs.Store(0)
	updateApprovalWaitDurNs.Store(0)
	updateApprovalLastWaitDurNs.Store(0)
}

type UpdateApprovalResult struct {
	ApprovalID string
	Mode       string
}

func (h *Hub) auditUpdateApprovalTerminal(botID, taskID, outcome, targetVersion string) {
	if h == nil || (h.store == nil && h.messages == nil) || strings.TrimSpace(botID) == "" {
		return
	}
	var text string
	var notice *state.LocalizedNotice
	params := map[string]string{}
	if v := strings.TrimSpace(targetVersion); v != "" {
		params["version"] = v
	}
	switch outcome {
	case "superseded":
		text = "Update approval superseded by a newer update request"
		notice = state.NewLocalizedNotice(state.NoticeUpdateApprovalSuperseded, params)
	case "expired":
		text = "Update approval expired"
		notice = state.NewLocalizedNotice(state.NoticeUpdateApprovalExpired, params)
	case "cancelled":
		text = "Update approval cancelled"
		notice = state.NewLocalizedNotice(state.NoticeUpdateApprovalCancelled, params)
	case "apply_cancelled":
		text = "Runtime update cancelled; service resumed"
		notice = state.NewLocalizedNotice(state.NoticeUpdateApplyCancelled, params)
	default:
		return
	}
	if taskID != "" {
		if h.store != nil {
			_, _ = h.store.AppendBotTaskEvent(taskID, botID, state.TaskEventApproval, map[string]any{"toolName": UpdateApprovalToolName, "decision": outcome, "text": text})
		}
		return
	}
	var sessID string
	var turn int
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
	h.appendMessage(state.ChatMessage{BotID: botID, SessionID: sessID, Turn: turn, Role: "system", From: "system", Text: text, Notice: notice})
}

func (h *Hub) RecordUpdateApplyCancelled(botID, targetVersion string) {
	h.auditUpdateApprovalTerminal(botID, "", "apply_cancelled", targetVersion)
}

func isUpdateApproval(item PendingApproval) bool {
	return strings.EqualFold(strings.TrimSpace(item.ToolName), UpdateApprovalToolName) || strings.EqualFold(strings.TrimSpace(item.Kind), UpdateApprovalKind)
}

func isHumanOnlyOnceApprovalRequest(req harness.PermissionRequest) bool {
	return strings.EqualFold(strings.TrimSpace(req.ToolName), UpdateApprovalToolName) ||
		strings.EqualFold(strings.TrimSpace(req.Kind), UpdateApprovalKind) ||
		strings.EqualFold(strings.TrimSpace(req.ToolName), WorkspaceAuthApprovalToolName) ||
		strings.EqualFold(strings.TrimSpace(req.Kind), WorkspaceAuthApprovalKind)
}

type UpdateApprovalRequest struct {
	CallerBotID     string
	TaskID          string
	DeviceID        string
	Source          string // "local", "peer", or "release"
	LocalPath       string
	StagedPath      string
	FromPeer        string
	FromPeerName    string
	Channel         string
	Proxy           string
	CurrentVersion  string
	TargetVersion   string
	SHA256          string
	IdleSeconds     int
	DrainTimeoutSec int
	Force           bool
	HostID          string
	HostName        string
	InstallKind     string
	InstallPath     string
	TTL             time.Duration
	OnResolve       func(resp harness.PermissionResponse)
	OnResolveWithID func(approvalID string, resp harness.PermissionResponse)
}

type PendingUpdateApproval struct {
	ID         string
	ExpiresAt  time.Time
	Superseded int
	Done       <-chan harness.PermissionResponse
}

func (h *Hub) CreateUpdateApproval(req UpdateApprovalRequest) (res PendingUpdateApproval, err error) {
	startTime := time.Now()
	updateApprovalCreateCalls.Add(1)
	defer func() {
		dur := time.Since(startTime)
		updateApprovalCreateDurNs.Add(dur.Nanoseconds())
		if err != nil {
			updateApprovalCreateErrors.Add(1)
			if h != nil {
				h.LogDiag(diaglog.LevelWarn, diaglog.CategoryRuntime, "update approval creation failed", map[string]string{
					"botId": strings.TrimSpace(req.CallerBotID),
					"error": err.Error(),
				})
			}
		} else {
			updateApprovalCreateSuccess.Add(1)
			if res.Superseded > 0 {
				updateApprovalSupersededCount.Add(int64(res.Superseded))
			}
			if h != nil && dur >= updateApprovalSlowCreateThreshold {
				h.LogDiag(diaglog.LevelWarn, diaglog.CategoryRuntime, "slow update approval creation", map[string]string{
					"botId":      strings.TrimSpace(req.CallerBotID),
					"approvalId": res.ID,
					"durationMs": fmt.Sprintf("%d", dur.Milliseconds()),
				})
			}
		}
	}()
	if h == nil {
		return PendingUpdateApproval{}, fmt.Errorf("%w: hub unavailable for update approval", ErrForbidden)
	}
	callerID := strings.TrimSpace(req.CallerBotID)
	if callerID == "" {
		return PendingUpdateApproval{}, fmt.Errorf("%w: caller bot ID is required for update approval", ErrForbidden)
	}
	callerBot, ok := h.GetBot(callerID)
	if !ok {
		callerBot = config.BotConfig{ID: callerID, Name: callerID}
	}
	callerName := cmp.Or(strings.TrimSpace(callerBot.Name), callerID)
	source := strings.ToLower(strings.TrimSpace(req.Source))
	if source == "" {
		switch {
		case strings.TrimSpace(req.LocalPath) != "" || strings.TrimSpace(req.StagedPath) != "":
			source = "local"
		case strings.TrimSpace(req.FromPeer) != "":
			source = "peer"
		default:
			source = "release"
		}
	}
	hostID := strings.TrimSpace(req.HostID)
	hostName := strings.TrimSpace(req.HostName)
	hostLabel := hostName
	if hostLabel != "" && hostID != "" && !strings.EqualFold(hostLabel, hostID) {
		hostLabel = fmt.Sprintf("%s (%s)", hostLabel, hostID)
	} else if hostLabel == "" {
		hostLabel = cmp.Or(hostID, "local")
	}
	curVer := strings.TrimSpace(req.CurrentVersion)
	tgtVer := strings.TrimSpace(req.TargetVersion)
	title := fmt.Sprintf("Apply Pebble runtime update on %s", hostLabel)
	if tgtVer != "" {
		title = fmt.Sprintf("Apply Pebble runtime update %s on %s", tgtVer, hostLabel)
	}
	var lines []string
	switch source {
	case "local":
		srcDisplay := cmp.Or(strings.TrimSpace(req.LocalPath), strings.TrimSpace(req.StagedPath))
		lines = append(lines, fmt.Sprintf("Source: local (%s)", srcDisplay))
	case "peer":
		peerLabel := cmp.Or(strings.TrimSpace(req.FromPeerName), strings.TrimSpace(req.FromPeer))
		if peerLabel != "" && req.FromPeer != "" && !strings.EqualFold(peerLabel, req.FromPeer) {
			peerLabel = fmt.Sprintf("%s (%s)", peerLabel, strings.TrimSpace(req.FromPeer))
		}
		lines = append(lines, fmt.Sprintf("Source: peer (%s)", peerLabel))
	default:
		ch := cmp.Or(strings.TrimSpace(req.Channel), "default")
		lines = append(lines, fmt.Sprintf("Source: release (channel: %s)", ch))
	}
	switch {
	case curVer != "" && tgtVer != "":
		lines = append(lines, fmt.Sprintf("Version: %s -> %s", curVer, tgtVer))
	case tgtVer != "":
		lines = append(lines, fmt.Sprintf("Version: %s", tgtVer))
	case curVer != "":
		lines = append(lines, fmt.Sprintf("Version: %s -> latest", curVer))
	}
	if sha := strings.TrimSpace(req.SHA256); sha != "" {
		lines = append(lines, fmt.Sprintf("SHA256: %s", sha))
	}
	whenIdleText := "graceful drain (stop new work, restart when active tasks finish)"
	if req.IdleSeconds > 0 {
		whenIdleText = fmt.Sprintf("%ds continuous idle (graceful drain on approval)", req.IdleSeconds)
	}
	if req.DrainTimeoutSec > 0 {
		whenIdleText += fmt.Sprintf(" (timeout %ds)", req.DrainTimeoutSec)
	}
	lines = append(lines, fmt.Sprintf("When idle: %s", whenIdleText))
	if req.Force {
		lines = append(lines, "Force: true")
	}
	hostLine := fmt.Sprintf("Host: %s (%s/%s)", hostLabel, runtime.GOOS, runtime.GOARCH)
	if kind := strings.TrimSpace(req.InstallKind); kind != "" {
		hostLine += " [" + kind + "]"
	}
	lines = append(lines, hostLine)
	if installPath := strings.TrimSpace(req.InstallPath); installPath != "" {
		lines = append(lines, fmt.Sprintf("Target: %s", installPath))
	}
	reqLine := fmt.Sprintf("Requested by: %s (%s)", callerName, callerID)
	if tid := strings.TrimSpace(req.TaskID); tid != "" {
		reqLine += " [task " + tid + "]"
	}
	lines = append(lines, reqLine)

	ttl := req.TTL
	if ttl <= 0 {
		ttl = updateApprovalTimeout
	}
	createdAt := h.now().UTC()
	var expiresAt time.Time
	var expiresAtStr string
	if ttl > 0 {
		expiresAt = createdAt.Add(ttl)
		expiresAtStr = expiresAt.Format(time.RFC3339)
		lines = append(lines, fmt.Sprintf("Valid until: %s", expiresAtStr))
	}

	rawInput := map[string]any{
		"callerBotId":   callerID,
		"callerBotName": callerName,
		"source":        source,
		"idleSeconds":   req.IdleSeconds,
		"whenIdle":      whenIdleText,
		"force":         req.Force,
		"hostId":        hostID,
		"hostName":      hostName,
		"hostLabel":     hostLabel,
		"os":            runtime.GOOS,
		"arch":          runtime.GOARCH,
		"ttlSeconds":    int(ttl.Seconds()),
	}
	zzIf(strings.TrimSpace(req.TaskID) != "", func() { rawInput["taskId"] = strings.TrimSpace(req.TaskID) })
	zzIf(strings.TrimSpace(req.LocalPath) != "", func() { rawInput["localPath"] = strings.TrimSpace(req.LocalPath) })
	zzIf(strings.TrimSpace(req.StagedPath) != "", func() { rawInput["stagedPath"] = strings.TrimSpace(req.StagedPath) })
	zzIf(strings.TrimSpace(req.FromPeer) != "", func() { rawInput["fromPeer"] = strings.TrimSpace(req.FromPeer) })
	zzIf(strings.TrimSpace(req.FromPeerName) != "", func() { rawInput["fromPeerName"] = strings.TrimSpace(req.FromPeerName) })
	zzIf(strings.TrimSpace(req.Channel) != "", func() { rawInput["channel"] = strings.TrimSpace(req.Channel) })
	zzIf(strings.TrimSpace(req.Proxy) != "", func() { rawInput["proxy"] = strings.TrimSpace(req.Proxy) })
	zzIf(curVer != "", func() { rawInput["currentVersion"] = curVer })
	zzIf(tgtVer != "", func() { rawInput["targetVersion"] = tgtVer })
	zzIf(strings.TrimSpace(req.SHA256) != "", func() { rawInput["sha256"] = strings.TrimSpace(req.SHA256) })
	zzIf(req.DrainTimeoutSec > 0, func() { rawInput["drainTimeoutSec"] = req.DrainTimeoutSec })
	zzIf(strings.TrimSpace(req.InstallKind) != "", func() { rawInput["installKind"] = strings.TrimSpace(req.InstallKind) })
	zzIf(strings.TrimSpace(req.InstallPath) != "", func() { rawInput["installPath"] = strings.TrimSpace(req.InstallPath) })
	zzIf(expiresAtStr != "", func() { rawInput["expiresAt"] = expiresAtStr })

	permReq := harness.PermissionRequest{
		ToolName: UpdateApprovalToolName,
		Kind:     UpdateApprovalKind,
		Title:    title,
		Summary:  strings.Join(lines, "\n"),
		RawInput: rawInput,
		Options: []harness.PermissionOption{
			{ID: UpdateApprovalOptionGraceful, Kind: "allow_once", Label: "Graceful upgrade"},
			{ID: UpdateApprovalOptionImmediate, Kind: "allow_once", Label: "Restart now"},
			{ID: "reject", Kind: "reject", Label: "Reject"},
		},
	}
	taskID := strings.TrimSpace(req.TaskID)
	deviceID := strings.TrimSpace(req.DeviceID)
	taskAlias, taskTitle, rippleID := h.lookupTaskAttribution(taskID)
	taskReqSeq := h.nextTaskInteractionSeq(taskID)
	id := newApprovalID()
	doneCh := make(chan harness.PermissionResponse, 1)
	userOnResolve := req.OnResolve
	userOnResolveWithID := req.OnResolveWithID
	entry := &pendingApprovalEntry{
		item: PendingApproval{
			ID:             id,
			BotID:          callerBot.ID,
			BotName:        callerBot.Name,
			TaskID:         taskID,
			TaskAlias:      taskAlias,
			TaskTitle:      taskTitle,
			TaskRequestSeq: taskReqSeq,
			RippleID:       rippleID,
			DeviceID:       deviceID,
			ToolName:       permReq.ToolName,
			Kind:           permReq.Kind,
			Title:          permReq.Title,
			Summary:        permReq.Summary,
			RawInput:       harness.SanitizePermissionInput(permReq.RawInput),
			Options:        permReq.Options,
			Mode:           config.PermissionModeAsk,
			CreatedAt:      createdAt.Format(time.RFC3339Nano),
			ExpiresAt:      expiresAtStr,
		},
		createdAtTime: createdAt,
		expiresAt:     expiresAt,
		ch:            doneCh,
		persistent:    true,
		onResolve: func(resp harness.PermissionResponse) {
			updateApprovalResolveCount.Add(1)
			switch resp.Decision {
			case "allow_once", "allow_always":
				if strings.EqualFold(strings.TrimSpace(resp.OptionID), UpdateApprovalOptionImmediate) {
					updateApprovalAllowImmediate.Add(1)
				} else {
					updateApprovalAllowGraceful.Add(1)
				}
				h.auditApproval(callerBot.ID, taskID, permReq, resp)
			case "reject":
				updateApprovalRejected.Add(1)
				h.auditApproval(callerBot.ID, taskID, permReq, resp)
			case "superseded":
				if !h.isClosed() {
					h.auditUpdateApprovalTerminal(callerBot.ID, taskID, resp.Decision, tgtVer)
				}
			case "expired":
				updateApprovalExpired.Add(1)
				if !h.isClosed() {
					h.auditUpdateApprovalTerminal(callerBot.ID, taskID, resp.Decision, tgtVer)
					h.LogDiag(diaglog.LevelWarn, diaglog.CategoryRuntime, "update approval expired", map[string]string{
						"botId":      callerBot.ID,
						"approvalId": id,
					})
				}
			case "cancelled":
				updateApprovalCancelled.Add(1)
				if !h.isClosed() {
					h.auditUpdateApprovalTerminal(callerBot.ID, taskID, resp.Decision, tgtVer)
					h.LogDiag(diaglog.LevelWarn, diaglog.CategoryRuntime, "update approval cancelled", map[string]string{
						"botId":      callerBot.ID,
						"approvalId": id,
					})
				}
			}
			if userOnResolve != nil {
				userOnResolve(resp)
			}
			if userOnResolveWithID != nil {
				userOnResolveWithID(id, resp)
			}
		},
	}

	h.approvalsMu.Lock()
	if h.isClosed() {
		h.approvalsMu.Unlock()
		return PendingUpdateApproval{}, fmt.Errorf("%w: hub is closing", ErrUpdateApprovalCancelled)
	}
	var superseded []*pendingApprovalEntry
	for oldID, oldEntry := range h.approvals {
		if oldEntry == nil || !isUpdateApproval(oldEntry.item) {
			continue
		}
		entryHost, _ := oldEntry.item.RawInput["hostId"].(string)
		if hostID != "" && strings.TrimSpace(entryHost) != "" && !strings.EqualFold(strings.TrimSpace(entryHost), hostID) {
			continue
		}
		delete(h.approvals, oldID)
		h.recordSettledUpdateApprovalLocked(oldID, "superseded")
		superseded = append(superseded, oldEntry)
	}
	h.approvals[id] = entry
	if ttl > 0 {
		entry.timer = time.AfterFunc(ttl, func() {
			h.expireApproval(id)
		})
	}
	items := h.listApprovalsLocked("")
	h.approvalsMu.Unlock()

	for _, oldEntry := range superseded {
		oldEntry.resolve(harness.PermissionResponse{Decision: "superseded", Reason: "superseded by newer update request"})
	}
	h.clearComposerPredictionIfActive(callerBot.ID)
	h.broadcastApprovals(items)

	return PendingUpdateApproval{
		ID:         id,
		ExpiresAt:  expiresAt,
		Superseded: len(superseded),
		Done:       doneCh,
	}, nil
}

func (h *Hub) RequestUpdateApproval(ctx context.Context, req UpdateApprovalRequest) (UpdateApprovalResult, error) {
	waitStart := time.Now()
	defer func() {
		d := time.Since(waitStart).Nanoseconds()
		updateApprovalWaitDurNs.Add(d)
		updateApprovalLastWaitDurNs.Store(d)
	}()
	pending, err := h.CreateUpdateApproval(req)
	if err != nil {
		return UpdateApprovalResult{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	resumeTurnTimeout := h.PauseTurnTimeoutForTakeover(req.TaskID, strings.TrimSpace(req.CallerBotID))
	defer resumeTurnTimeout()
	select {
	case resp := <-pending.Done:
		switch resp.Decision {
		case "allow_once", "allow_always":
			applyMode := "graceful"
			if strings.EqualFold(strings.TrimSpace(resp.OptionID), UpdateApprovalOptionImmediate) {
				applyMode = "immediate"
			}
			return UpdateApprovalResult{ApprovalID: pending.ID, Mode: applyMode}, nil
		case "expired":
			return UpdateApprovalResult{}, fmt.Errorf("%w: runtime update request was not approved in time", ErrUpdateApprovalTimeout)
		case "superseded":
			return UpdateApprovalResult{}, fmt.Errorf("%w: runtime update approval was superseded by a newer request", ErrUpdateApprovalSuperseded)
		case "cancelled":
			return UpdateApprovalResult{}, fmt.Errorf("%w: runtime update approval was cancelled", ErrUpdateApprovalCancelled)
		default:
			if reason := strings.TrimSpace(resp.Reason); reason != "" {
				return UpdateApprovalResult{}, fmt.Errorf("%w: runtime update denied by user: %s", ErrForbidden, reason)
			}
			return UpdateApprovalResult{}, fmt.Errorf("%w: runtime update denied by user", ErrForbidden)
		}
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return UpdateApprovalResult{}, fmt.Errorf("%w: runtime update request was not approved in time", ErrUpdateApprovalTimeout)
		}
		return UpdateApprovalResult{}, fmt.Errorf("%w: runtime update approval cancelled: %v", ErrUpdateApprovalCancelled, ctx.Err())
	}
}

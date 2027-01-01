package hub

import (
	"bot-hub/internal/state"
	"cmp"
	"fmt"
	"strings"
	"time"
)

const (
	defaultInteractionWaitTick   = 30 * time.Second
	defaultInteractionRepeatStep = 30 * time.Minute
)

var defaultInteractionWaitThresholds = []time.Duration{
	15 * time.Minute,
	30 * time.Minute,
}

type pendingWaitCardEntry struct {
	cardID         string
	botID          string
	taskID         string
	taskAlias      string
	taskTitle      string
	title          string
	kind           string
	taskRequestSeq int
	createdAt      time.Time
}

type interactionWaitEscalation struct {
	escalationCount int
	lastEscalatedAt time.Time
}

type waitingInteractionItem struct {
	key            string
	kind           string // "takeover" | "approval" | "question" | "secret" | "card"
	id             string
	cardID         string
	botID          string
	taskID         string
	taskAlias      string
	taskTitle      string
	label          string
	taskRequestSeq int
	createdAt      time.Time
}

func (h *Hub) nextTaskInteractionSeq(taskID string) int {
	tid := strings.TrimSpace(taskID)
	if h == nil || tid == "" {
		return 0
	}
	h.tasksMu.Lock()
	st := h.taskStateLocked(tid)
	st.interactionReqCount++
	seq := st.interactionReqCount
	h.tasksMu.Unlock()
	return seq
}

func (h *Hub) TaskInteractionRequestCount(taskID string) int {
	tid := strings.TrimSpace(taskID)
	if h == nil || tid == "" {
		return 0
	}
	h.tasksMu.RLock()
	st := h.getTaskStateLocked(tid)
	n := 0
	if st != nil {
		n = st.interactionReqCount
	}
	h.tasksMu.RUnlock()
	return n
}

func (h *Hub) SetInteractionWaitConfig(thresholds []time.Duration, tick time.Duration) {
	if h == nil {
		return
	}
	h.interactionWaitMu.Lock()
	if len(thresholds) > 0 {
		cp := make([]time.Duration, len(thresholds))
		copy(cp, thresholds)
		h.interactionWaitThresholds = cp
	} else {
		h.interactionWaitThresholds = nil
	}
	h.interactionWaitTick = tick
	h.interactionWaitMu.Unlock()
}

func (h *Hub) effectiveInteractionWaitThresholds() []time.Duration {
	if h == nil {
		return defaultInteractionWaitThresholds
	}
	h.interactionWaitMu.Lock()
	t := h.interactionWaitThresholds
	h.interactionWaitMu.Unlock()
	if len(t) > 0 {
		return t
	}
	return defaultInteractionWaitThresholds
}

func (h *Hub) effectiveInteractionWaitTick() time.Duration {
	if h == nil {
		return defaultInteractionWaitTick
	}
	h.interactionWaitMu.Lock()
	d := h.interactionWaitTick
	h.interactionWaitMu.Unlock()
	if d > 0 {
		return d
	}
	return defaultInteractionWaitTick
}

func (h *Hub) registerPendingWaitCard(entry pendingWaitCardEntry) {
	if h == nil || strings.TrimSpace(entry.cardID) == "" || strings.TrimSpace(entry.botID) == "" {
		return
	}
	if entry.createdAt.IsZero() {
		entry.createdAt = h.now().UTC()
	}
	h.interactionWaitMu.Lock()
	if h.pendingWaitCards == nil {
		h.pendingWaitCards = make(map[string]*pendingWaitCardEntry)
	}
	cp := entry
	h.pendingWaitCards[entry.cardID] = &cp
	h.interactionWaitMu.Unlock()
}

func (h *Hub) unregisterPendingWaitCard(cardID string) {
	if h == nil || strings.TrimSpace(cardID) == "" {
		return
	}
	cid := strings.TrimSpace(cardID)
	h.interactionWaitMu.Lock()
	delete(h.pendingWaitCards, cid)
	delete(h.interactionWaitState, "card:"+cid)
	h.interactionWaitMu.Unlock()
}

func (h *Hub) startInteractionWaitWatchdog() {
	if h == nil || h.bgCtx == nil {
		return
	}
	h.bgWG.Add(1)
	go func() {
		defer h.bgWG.Done()
		ticker := time.NewTicker(h.effectiveInteractionWaitTick())
		defer ticker.Stop()
		for {
			select {
			case <-h.bgCtx.Done():
				return
			case <-ticker.C:
				h.checkWaitingInteractionsAt(h.now().UTC())
			}
		}
	}()
}

func parseCreatedAtOrZero(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return ts.UTC()
	}
	if ts, err := time.Parse(time.RFC3339, s); err == nil {
		return ts.UTC()
	}
	return time.Time{}
}

func (h *Hub) collectWaitingInteractions(now time.Time) []waitingInteractionItem {
	var out []waitingInteractionItem

	// 1. Active human takeovers
	if h.desktop != nil {
		takeovers := h.desktop.ListTakeovers()
		if len(takeovers) > 0 {
			h.takeoverCardsMu.Lock()
			cardSnap := make(map[string]activeTakeoverCard, len(h.activeTakeoverCards))
			for k, v := range h.activeTakeoverCards {
				if v != nil {
					cardSnap[k] = *v
				}
			}
			h.takeoverCardsMu.Unlock()
			for _, tk := range takeovers {
				cardMeta := cardSnap[tk.ID]
				createdAt := cardMeta.createdAt
				if createdAt.IsZero() {
					createdAt = parseCreatedAtOrZero(tk.CreatedAt)
				}
				if createdAt.IsZero() {
					createdAt = now
				}
				alias, title, _ := h.lookupTaskAttribution(tk.TaskID)
				out = append(out, waitingInteractionItem{
					key:            "takeover:" + tk.ID,
					kind:           "takeover",
					id:             tk.ID,
					cardID:         cmp.Or(cardMeta.cardID, "tko_"+tk.ID),
					botID:          strings.TrimSpace(tk.BotID),
					taskID:         strings.TrimSpace(tk.TaskID),
					taskAlias:      alias,
					taskTitle:      title,
					label:          cmp.Or(strings.TrimSpace(tk.Reason), strings.TrimSpace(tk.TargetName), "Human takeover"),
					taskRequestSeq: cardMeta.taskRequestSeq,
					createdAt:      createdAt,
				})
			}
		}
	}

	// 2. Pending permission approvals
	h.approvalsMu.Lock()
	for _, entry := range h.approvals {
		if entry == nil || entry.persistent {
			continue
		}
		it := entry.item
		createdAt := parseCreatedAtOrZero(it.CreatedAt)
		if createdAt.IsZero() {
			createdAt = now
		}
		out = append(out, waitingInteractionItem{
			key:            "approval:" + it.ID,
			kind:           "approval",
			id:             it.ID,
			botID:          strings.TrimSpace(it.BotID),
			taskID:         strings.TrimSpace(it.TaskID),
			taskAlias:      it.TaskAlias,
			taskTitle:      it.TaskTitle,
			label:          cmp.Or(strings.TrimSpace(it.Title), strings.TrimSpace(it.ToolName), "Permission approval"),
			taskRequestSeq: it.TaskRequestSeq,
			createdAt:      createdAt,
		})
	}
	h.approvalsMu.Unlock()

	// 3. Pending interactive questions
	h.questionsMu.Lock()
	for _, entry := range h.questions {
		if entry == nil {
			continue
		}
		it := entry.item
		createdAt := parseCreatedAtOrZero(it.CreatedAt)
		if createdAt.IsZero() {
			createdAt = now
		}
		out = append(out, waitingInteractionItem{
			key:            "question:" + it.ID,
			kind:           "question",
			id:             it.ID,
			botID:          strings.TrimSpace(it.BotID),
			taskID:         strings.TrimSpace(it.TaskID),
			taskAlias:      it.TaskAlias,
			taskTitle:      it.TaskTitle,
			label:          cmp.Or(strings.TrimSpace(it.Title), "Interactive question"),
			taskRequestSeq: it.TaskRequestSeq,
			createdAt:      createdAt,
		})
	}
	h.questionsMu.Unlock()

	// 4. Pending secret requests
	h.secretsMu.Lock()
	for _, entry := range h.secrets {
		if entry == nil {
			continue
		}
		it := entry.item
		createdAt := entry.createdAt
		if createdAt.IsZero() {
			createdAt = parseCreatedAtOrZero(it.CreatedAt)
		}
		if createdAt.IsZero() {
			createdAt = now
		}
		out = append(out, waitingInteractionItem{
			key:            "secret:" + it.ID,
			kind:           "secret",
			id:             it.ID,
			botID:          strings.TrimSpace(it.BotID),
			taskID:         strings.TrimSpace(it.TaskID),
			taskAlias:      it.TaskAlias,
			taskTitle:      it.TaskTitle,
			label:          cmp.Or(strings.TrimSpace(it.Label), "Secret request"),
			taskRequestSeq: it.TaskRequestSeq,
			createdAt:      createdAt,
		})
	}
	h.secretsMu.Unlock()

	// 5. Pending blocking chat cards (send_card confirm/choice/etc.)
	h.interactionWaitMu.Lock()
	var cards []pendingWaitCardEntry
	for _, c := range h.pendingWaitCards {
		if c != nil {
			cards = append(cards, *c)
		}
	}
	h.interactionWaitMu.Unlock()
	for _, c := range cards {
		if h.store != nil {
			if msg, ok, err := h.store.GetMessageByUID(c.cardID); err == nil && ok && msg.Card != nil && msg.Card.Status != state.ChatCardStatusPending {
				h.unregisterPendingWaitCard(c.cardID)
				continue
			}
		}
		out = append(out, waitingInteractionItem{
			key:            "card:" + c.cardID,
			kind:           "card",
			id:             c.cardID,
			cardID:         c.cardID,
			botID:          strings.TrimSpace(c.botID),
			taskID:         strings.TrimSpace(c.taskID),
			taskAlias:      c.taskAlias,
			taskTitle:      c.taskTitle,
			label:          cmp.Or(strings.TrimSpace(c.title), "Interactive card"),
			taskRequestSeq: c.taskRequestSeq,
			createdAt:      c.createdAt,
		})
	}

	return out
}

func (h *Hub) updateCardWaitingField(cardID string, waited time.Duration, reqSeq int) {
	if h == nil || h.store == nil || strings.TrimSpace(cardID) == "" {
		return
	}
	msg, ok, err := h.store.GetMessageByUID(strings.TrimSpace(cardID))
	if err != nil || !ok || msg.Card == nil || msg.Card.Status != state.ChatCardStatusPending {
		return
	}
	card := *msg.Card
	waitVal := formatCompactDuration(waited)
	updatedWait := false
	updatedReq := reqSeq <= 0
	fields := make([]state.ChatCardField, len(card.Fields))
	copy(fields, card.Fields)
	for i := range fields {
		if strings.EqualFold(strings.TrimSpace(fields[i].Label), "Waiting") {
			fields[i].Value = waitVal
			updatedWait = true
		} else if strings.EqualFold(strings.TrimSpace(fields[i].Label), "Request") && reqSeq > 0 {
			fields[i].Value = fmt.Sprintf("#%d for this task", reqSeq)
			updatedReq = true
		}
	}
	if !updatedReq && reqSeq > 0 && len(fields) < maxCardFields {
		fields = append(fields, state.ChatCardField{Label: "Request", Value: fmt.Sprintf("#%d for this task", reqSeq)})
	}
	if !updatedWait && len(fields) < maxCardFields {
		fields = append(fields, state.ChatCardField{Label: "Waiting", Value: waitVal})
	}
	card.Fields = fields
	if reqSeq > 0 && card.TaskRequestSeq == 0 {
		card.TaskRequestSeq = reqSeq
	}
	if updated, ok, uerr := h.store.UpdateMessageCardWithBase(msg, card); uerr == nil && ok {
		h.publishUpdatedMessage(updated)
	}
}

func (h *Hub) checkWaitingInteractionsAt(now time.Time) {
	if h == nil || h.isClosed() || h.IsDraining() {
		return
	}
	now = now.UTC()
	items := h.collectWaitingInteractions(now)
	activeKeys := make(map[string]struct{}, len(items))
	for _, it := range items {
		activeKeys[it.key] = struct{}{}
	}

	thresholds := h.effectiveInteractionWaitThresholds()
	repeatStep := defaultInteractionRepeatStep
	if len(thresholds) > 0 && thresholds[len(thresholds)-1] < repeatStep {
		repeatStep = thresholds[len(thresholds)-1]
	}

	type trigger struct {
		item            waitingInteractionItem
		waited          time.Duration
		escalationCount int
	}
	var toFire []trigger

	h.interactionWaitMu.Lock()
	if h.interactionWaitState == nil {
		h.interactionWaitState = make(map[string]*interactionWaitEscalation)
	}
	for k := range h.interactionWaitState {
		if _, alive := activeKeys[k]; !alive {
			delete(h.interactionWaitState, k)
		}
	}
	for _, it := range items {
		waited := now.Sub(it.createdAt)
		if waited < 0 {
			continue
		}
		st := h.interactionWaitState[it.key]
		if st == nil {
			st = &interactionWaitEscalation{}
			h.interactionWaitState[it.key] = st
		}
		shouldEscalate := false
		if st.escalationCount < len(thresholds) {
			if waited >= thresholds[st.escalationCount] {
				shouldEscalate = true
			}
		} else if repeatStep > 0 && !st.lastEscalatedAt.IsZero() && now.Sub(st.lastEscalatedAt) >= repeatStep {
			shouldEscalate = true
		}
		if shouldEscalate {
			st.escalationCount++
			st.lastEscalatedAt = now
			toFire = append(toFire, trigger{
				item:            it,
				waited:          waited,
				escalationCount: st.escalationCount,
			})
		}
	}
	h.interactionWaitMu.Unlock()

	for _, tr := range toFire {
		h.emitInteractionWaitEscalation(tr.item, tr.waited, tr.escalationCount)
	}
}

func (h *Hub) emitInteractionWaitEscalation(item waitingInteractionItem, waited time.Duration, escalationCount int) {
	if h == nil || strings.TrimSpace(item.botID) == "" || item.botID == ExternalAgentVirtualBotID {
		return
	}
	if _, ok := h.GetBot(item.botID); !ok {
		return
	}
	waitStr := formatCompactDuration(waited)
	if item.cardID != "" {
		h.updateCardWaitingField(item.cardID, waited, item.taskRequestSeq)
	}

	var metaParts []string
	metaParts = append(metaParts, fmt.Sprintf("Waiting: %s", waitStr))
	if item.taskRequestSeq > 0 {
		metaParts = append(metaParts, fmt.Sprintf("Request #%d for this task", item.taskRequestSeq))
	}
	if item.taskID != "" {
		taskLabel := cmp.Or(strings.TrimSpace(item.taskTitle), strings.TrimSpace(item.taskAlias), item.taskID)
		metaParts = append(metaParts, fmt.Sprintf("Task: %s (%s)", taskLabel, item.taskID))
	}
	metaLine := strings.Join(metaParts, " · ")

	actionHint := "Decide whether to keep waiting, or revoke/cancel this request and switch to an alternative path."
	if item.kind == "takeover" && item.taskID != "" {
		actionHint = fmt.Sprintf("Decide whether to keep waiting, or call `revoke_takeover(taskId=%q, instruction=\"...\")` to cancel takeover and redirect the task onto an alternative path.", item.taskID)
	}

	chatNotice := fmt.Sprintf("Pending %s reminder (#%d): %s (%s). %s",
		item.kind, escalationCount, item.label, metaLine, "Decide whether to keep waiting, or revoke/cancel this request and switch to an alternative path.")
	sessID, turn := h.currentMessageTurnContext(item.botID)
	var stage *state.StageRef
	if item.taskID != "" {
		stage = &state.StageRef{Kind: "task", TaskID: item.taskID, Title: cmp.Or(item.taskTitle, item.label)}
	}
	h.appendMessage(state.ChatMessage{
		BotID:     item.botID,
		SessionID: sessID,
		Turn:      turn,
		Role:      "system",
		From:      "system",
		Text:      chatNotice,
		TaskID:    item.taskID,
		Stage:     stage,
	})

	if item.taskID != "" && h.store != nil {
		_, _ = h.store.AppendBotTaskEvent(item.taskID, item.botID, state.TaskEventStatus, map[string]any{
			"waitEscalation":  true,
			"interactionKind": item.kind,
			"interactionId":   item.id,
			"waitingSec":      int64(waited.Seconds()),
			"taskRequestSeq":  item.taskRequestSeq,
			"escalationCount": escalationCount,
		})
	}

	h.broadcast(Event{Type: "interaction_wait_escalated", BotID: item.botID, Payload: map[string]any{
		"kind":            item.kind,
		"id":              item.id,
		"taskId":          item.taskID,
		"label":           item.label,
		"waitingSec":      int64(waited.Seconds()),
		"taskRequestSeq":  item.taskRequestSeq,
		"escalationCount": escalationCount,
	}})

	wakePrompt := fmt.Sprintf("[Pending User Interaction Escalation #%d — %s]\nItem: %s (id=%s)\n%s\n\n%s\nReply concisely if you want to prompt the user or take corrective action, or reply ONLY `NO_REPLY` if continuing to wait is intentional.",
		escalationCount, item.kind, item.label, item.id, metaLine, actionHint)
	_, _ = h.SendAsync(item.botID, wakePrompt, SendOptions{Source: "system:wait_escalation", TaskID: item.taskID})
}

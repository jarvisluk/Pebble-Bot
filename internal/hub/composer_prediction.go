package hub

import (
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	composerPredictionTimeoutSec     = 10
	composerPredictionMaxMessages    = 12
	composerPredictionMaxMsgRunes    = 500
	composerPredictionMaxPromptRunes = 3200
	composerPredictionMaxOutputRunes = 120
)

const composerPredictionSystemPrompt = `You predict the single most likely next message the user would type into the chat composer right now.
Rules:
1. Know when to stay silent: ONLY generate a prediction when the assistant's latest message clearly leaves an open decision or option for the user to choose, a pending next step or confirmation, a follow-up question, or a blocker awaiting user direction.
2. If the conversation has naturally concluded, was a self-contained answer, or needs no obvious next input, you MUST output {"prediction":""}. Never invent filler, pleasantries (like "Thanks", "OK", "Got it"), or forced follow-ups.
3. Match the user's exact language (e.g., Simplified Chinese if the user writes in Chinese, English if in English) and concise, direct tone.
4. Keep the prediction short, natural, single-line, at most 120 characters, with no surrounding quotes and no markdown.
5. Output ONLY a single valid JSON object: {"prediction":"..."} or {"prediction":""}.`

type ComposerPrediction struct {
	BotID     string `json:"botId"`
	SessionID string `json:"sessionId,omitempty"`
	MessageID string `json:"messageId,omitempty"`
	Text      string `json:"text"`
	Epoch     uint64 `json:"epoch,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

type composerPredState struct {
	epoch   uint64
	cancel  context.CancelFunc
	current *ComposerPrediction
}

type composerPredictionContext struct {
	sessionID string
	lastMsgID string
	prompt    string
}

func (h *Hub) composerPredBaseContext() context.Context {
	if h != nil && h.bgCtx != nil {
		return h.bgCtx
	}
	return context.Background()
}

func (h *Hub) ComposerPredictionForBot(botID string) *ComposerPrediction {
	if h == nil || strings.TrimSpace(botID) == "" || !h.ComposerPredictionsEnabled() {
		return nil
	}
	h.composerPredMu.Lock()
	st := h.composerPreds[botID]
	var cp *ComposerPrediction
	if st != nil && st.current != nil && strings.TrimSpace(st.current.Text) != "" {
		v := *st.current
		cp = &v
	}
	h.composerPredMu.Unlock()
	return cp
}

func (h *Hub) getBotComposerPrediction(botID, activeSessionID, lastMsgID string) *ComposerPrediction {
	cp := h.ComposerPredictionForBot(botID)
	if cp == nil {
		return nil
	}
	if activeSessionID != "" && cp.SessionID != "" && cp.SessionID != activeSessionID {
		return nil
	}
	if lastMsgID != "" && cp.MessageID != "" && cp.MessageID != lastMsgID {
		return nil
	}
	return cp
}

func (h *Hub) ClearComposerPrediction(botID string) {
	if h == nil || strings.TrimSpace(botID) == "" {
		return
	}
	h.composerPredMu.Lock()
	if h.composerPreds == nil {
		h.composerPreds = make(map[string]*composerPredState)
	}
	st := h.composerPreds[botID]
	if st == nil {
		st = &composerPredState{}
		h.composerPreds[botID] = st
	}
	st.epoch++
	epoch := st.epoch
	cancel := st.cancel
	st.cancel = nil
	hadCurrent := st.current != nil
	st.current = nil
	h.composerPredMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if hadCurrent {
		h.broadcast(Event{
			Type:    "composer_prediction",
			BotID:   botID,
			Payload: ComposerPrediction{BotID: botID, Text: "", Epoch: epoch},
		})
	}
}

func (h *Hub) ClearAllComposerPredictions() {
	if h == nil {
		return
	}
	type clearedItem struct {
		botID string
		epoch uint64
	}
	var cancels []context.CancelFunc
	var cleared []clearedItem
	h.composerPredMu.Lock()
	for botID, st := range h.composerPreds {
		if st == nil {
			continue
		}
		st.epoch++
		if st.cancel != nil {
			cancels = append(cancels, st.cancel)
			st.cancel = nil
		}
		if st.current != nil {
			st.current = nil
			cleared = append(cleared, clearedItem{botID: botID, epoch: st.epoch})
		}
	}
	h.composerPredMu.Unlock()
	for _, fn := range cancels {
		fn()
	}
	for _, item := range cleared {
		h.broadcast(Event{
			Type:    "composer_prediction",
			BotID:   item.botID,
			Payload: ComposerPrediction{BotID: item.botID, Text: "", Epoch: item.epoch},
		})
	}
}

func (h *Hub) cancelAllComposerPredictionsSilent() {
	if h == nil {
		return
	}
	var cancels []context.CancelFunc
	h.composerPredMu.Lock()
	for _, st := range h.composerPreds {
		if st == nil {
			continue
		}
		st.epoch++
		if st.cancel != nil {
			cancels = append(cancels, st.cancel)
			st.cancel = nil
		}
		st.current = nil
	}
	h.composerPredMu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

func (h *Hub) deleteComposerPredictionState(botID string) {
	if h == nil || strings.TrimSpace(botID) == "" {
		return
	}
	h.composerPredMu.Lock()
	st := h.composerPreds[botID]
	var cancel context.CancelFunc
	if st != nil {
		st.epoch++
		cancel = st.cancel
		st.cancel = nil
		st.current = nil
		delete(h.composerPreds, botID)
	}
	h.composerPredMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (h *Hub) isLaneIdleForPrediction(botID string) bool {
	h.lanesMu.RLock()
	lane := h.lanes[botID]
	h.lanesMu.RUnlock()
	if lane == nil {
		return false
	}
	return !lane.busy.Load() && !lane.compacting.Load() && lane.queued.Load() == 0
}

func isVisibleForPrediction(m state.ChatMessage) bool {
	return m.Role != "internal" && m.Role != "context_rotation"
}

func (h *Hub) latestVisibleSessionMessage(botID string) (sessionID string, msg state.ChatMessage, ok bool) {
	if h.store != nil {
		sess, exists := h.store.Get(botID)
		if !exists || strings.TrimSpace(sess.ID) == "" {
			return "", state.ChatMessage{}, false
		}
		sessionID = sess.ID
	}
	msgs, err := h.Messages(botID, 32)
	if err != nil || len(msgs) == 0 {
		return sessionID, state.ChatMessage{}, false
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if sessionID != "" && m.SessionID != sessionID {
			continue
		}
		if !isVisibleForPrediction(m) {
			continue
		}
		return sessionID, m, true
	}
	return sessionID, state.ChatMessage{}, false
}

func (h *Hub) collectComposerPredictionContext(botID string) (composerPredictionContext, bool) {
	var sessionID string
	if h.store != nil {
		sess, exists := h.store.Get(botID)
		if !exists || strings.TrimSpace(sess.ID) == "" {
			return composerPredictionContext{}, false
		}
		sessionID = sess.ID
	}
	msgs, err := h.Messages(botID, 32)
	if err != nil || len(msgs) == 0 {
		return composerPredictionContext{}, false
	}
	var lastVisible *state.ChatMessage
	var dialog []state.ChatMessage
	for i := range msgs {
		m := msgs[i]
		if sessionID != "" && m.SessionID != sessionID {
			continue
		}
		if !isVisibleForPrediction(m) {
			continue
		}
		cp := m
		lastVisible = &cp
		if m.Role == "user" || m.Role == "assistant" {
			trimmed := strings.TrimSpace(m.Text)
			if trimmed != "" && !strings.EqualFold(trimmed, "NO_REPLY") {
				dialog = append(dialog, cp)
			}
		}
	}
	if lastVisible == nil || lastVisible.Role != "assistant" {
		return composerPredictionContext{}, false
	}
	lastText := strings.TrimSpace(lastVisible.Text)
	if lastText == "" || strings.EqualFold(lastText, "NO_REPLY") {
		return composerPredictionContext{}, false
	}
	if len(dialog) == 0 {
		return composerPredictionContext{}, false
	}
	if len(dialog) > composerPredictionMaxMessages {
		dialog = dialog[len(dialog)-composerPredictionMaxMessages:]
	}
	lines := make([]string, 0, len(dialog))
	totalRunes := 0
	for i := len(dialog) - 1; i >= 0; i-- {
		m := dialog[i]
		roleLabel := "User"
		if m.Role == "assistant" {
			roleLabel = "Assistant"
		}
		body := collapseWhitespace(m.Text)
		body = truncatePredictionRunes(body, composerPredictionMaxMsgRunes)
		line := roleLabel + ": " + body
		lineRunes := utf8.RuneCountInString(line)
		if len(lines) > 0 && totalRunes+lineRunes+1 > composerPredictionMaxPromptRunes {
			break
		}
		lines = append(lines, line)
		totalRunes += lineRunes + 1
	}
	if len(lines) == 0 {
		return composerPredictionContext{}, false
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	prompt := "Recent conversation:\n" + strings.Join(lines, "\n") + "\n\nReturn JSON {\"prediction\":\"...\"} or {\"prediction\":\"\"}."
	return composerPredictionContext{
		sessionID: sessionID,
		lastMsgID: lastVisible.ID,
		prompt:    prompt,
	}, true
}

func (h *Hub) isComposerPredictionFresh(botID string, epoch uint64, sessionID, lastMsgID string) bool {
	if h == nil || h.isHubClosed() || h.IsDraining() || !h.ComposerPredictionsEnabled() {
		return false
	}
	if !h.isLaneIdleForPrediction(botID) {
		return false
	}
	h.composerPredMu.Lock()
	st := h.composerPreds[botID]
	epochOK := st != nil && st.epoch == epoch
	h.composerPredMu.Unlock()
	if !epochOK {
		return false
	}
	curSessID, lastMsg, ok := h.latestVisibleSessionMessage(botID)
	if !ok {
		return false
	}
	if sessionID != "" && curSessID != sessionID {
		return false
	}
	if lastMsgID != "" && lastMsg.ID != lastMsgID {
		return false
	}
	if lastMsg.Role != "assistant" {
		return false
	}
	return true
}

func (h *Hub) TriggerComposerPredictionAsync(botID string) {
	if h == nil || strings.TrimSpace(botID) == "" {
		return
	}
	if h.isHubClosed() || h.IsDraining() || !h.ComposerPredictionsEnabled() || !h.BackgroundModelConfigured() {
		return
	}
	if !h.isLaneIdleForPrediction(botID) {
		return
	}
	pctx, ok := h.collectComposerPredictionContext(botID)
	if !ok {
		return
	}

	runCtx, cancel := context.WithTimeout(h.composerPredBaseContext(), time.Duration(composerPredictionTimeoutSec)*time.Second)

	h.composerPredMu.Lock()
	if h.composerPreds == nil {
		h.composerPreds = make(map[string]*composerPredState)
	}
	st := h.composerPreds[botID]
	if st == nil {
		st = &composerPredState{}
		h.composerPreds[botID] = st
	}
	prevCancel := st.cancel
	st.epoch++
	epoch := st.epoch
	st.cancel = cancel
	h.composerPredMu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}

	started := h.GoBackground(func() {
		defer func() {
			cancel()
			h.composerPredMu.Lock()
			if cur := h.composerPreds[botID]; cur != nil && cur.epoch == epoch {
				cur.cancel = nil
			}
			h.composerPredMu.Unlock()
		}()
		if !h.isComposerPredictionFresh(botID, epoch, pctx.sessionID, pctx.lastMsgID) {
			return
		}
		res, err := h.RunBackgroundTask(runCtx, BackgroundRunOptions{
			Kind:         BgTaskComposerPrediction,
			BotID:        botID,
			SystemPrompt: composerPredictionSystemPrompt,
			Prompt:       pctx.prompt,
			TimeoutSec:   composerPredictionTimeoutSec,
		})
		if err != nil || res == nil {
			return
		}
		predText := parseComposerPredictionResponse(res.Text)
		if predText == "" {
			return
		}
		if !h.isComposerPredictionFresh(botID, epoch, pctx.sessionID, pctx.lastMsgID) {
			return
		}
		pred := ComposerPrediction{
			BotID:     botID,
			SessionID: pctx.sessionID,
			MessageID: pctx.lastMsgID,
			Text:      predText,
			Epoch:     epoch,
			CreatedAt: h.now().UTC().Format(state.FixedWidthUTCFormat),
		}
		h.composerPredMu.Lock()
		cur := h.composerPreds[botID]
		if cur == nil || cur.epoch != epoch || !h.ComposerPredictionsEnabled() {
			h.composerPredMu.Unlock()
			return
		}
		cp := pred
		cur.current = &cp
		h.composerPredMu.Unlock()

		h.broadcast(Event{
			Type:    "composer_prediction",
			BotID:   botID,
			Payload: pred,
		})
	})
	if !started {
		cancel()
		h.composerPredMu.Lock()
		if cur := h.composerPreds[botID]; cur != nil && cur.epoch == epoch {
			cur.cancel = nil
		}
		h.composerPredMu.Unlock()
	}
}

func parseComposerPredictionResponse(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "```") {
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			s = s[nl+1:]
		} else {
			s = strings.TrimPrefix(s, "```")
		}
		if end := strings.LastIndex(s, "```"); end >= 0 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start < 0 || end <= start {
		return ""
	}
	var payload struct {
		Prediction string `json:"prediction"`
	}
	if err := json.Unmarshal([]byte(s[start:end+1]), &payload); err != nil {
		return ""
	}
	return sanitizeComposerPredictionText(payload.Prediction)
}

func sanitizeComposerPredictionText(raw string) string {
	s := collapseWhitespace(raw)
	if s == "" {
		return ""
	}
	for {
		trimmed := stripMatchingOuterQuotes(s)
		if trimmed == s {
			break
		}
		s = strings.TrimSpace(trimmed)
	}
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "no_reply", "none", "null", "n/a", "nil":
		return ""
	}
	return truncatePredictionRunes(s, composerPredictionMaxOutputRunes)
}

func stripMatchingOuterQuotes(s string) string {
	if len(s) < 2 {
		return s
	}
	first, fSize := utf8.DecodeRuneInString(s)
	if fSize >= len(s) {
		return s
	}
	last, lSize := utf8.DecodeLastRuneInString(s)
	if (first == '"' && last == '"') ||
		(first == '\'' && last == '\'') ||
		(first == '`' && last == '`') ||
		(first == '\u300c' && last == '\u300d') ||
		(first == '\u300e' && last == '\u300f') ||
		(first == '\u201c' && last == '\u201d') ||
		(first == '\u2018' && last == '\u2019') {
		return s[fSize : len(s)-lSize]
	}
	return s
}

func collapseWhitespace(s string) string {
	// Fast path: already trimmed with only single ASCII spaces between non-whitespace.
	clean := len(s) > 0 && s[0] > ' ' && s[len(s)-1] > ' '
	if clean {
		prevSpace := false
		for i := 0; i < len(s); i++ {
			b := s[i]
			if b == ' ' {
				if prevSpace {
					clean = false
					break
				}
				prevSpace = true
				continue
			}
			if b < ' ' || b >= utf8.RuneSelf {
				if b < ' ' {
					clean = false
					break
				}
				r, size := utf8.DecodeRuneInString(s[i:])
				if unicode.IsSpace(r) {
					clean = false
					break
				}
				prevSpace = false
				i += size - 1
				continue
			}
			prevSpace = false
		}
		if clean {
			return s
		}
	}
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if b.Len() > 0 && !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		inSpace = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func truncatePredictionRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return strings.TrimSpace(s[:i])
		}
		count++
	}
	return s
}

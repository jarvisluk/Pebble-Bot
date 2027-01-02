package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	composerPredictionTimeoutSec      = 10
	composerPredictionMaxMessages     = 12
	composerPredictionMaxMsgRunes     = 500
	composerPredictionLatestMsgRunes  = 1200
	composerPredictionLatestHeadRunes = 450
	composerPredictionLatestTailRunes = 700
	composerPredictionMaxPromptRunes  = 3200
	composerPredictionMaxOutputRunes  = 120
	meshComposerPredStreamID          = "mesh:composer_predictions"
	meshComposerPredUpdatedKind       = "composer_prediction.updated"
)

const composerPredictionSystemPrompt = `You decide whether the user actually needs to type a reply right now, and ONLY if so, predict one short, high-value next message in the user's voice.

Gate 1 — Silence first (default to {"needReply":false,"prediction":""}):
Prefer silence whenever you are unsure. Output {"needReply":false,"prediction":""} in ALL of these cases:
- Background tasks, sub-agents, or Ripples are currently running and the assistant only gave a handoff, dispatch, or progress update (e.g., dispatched/checking/working in background, will update later) without explicitly blocking on a user decision right now.
- The task is naturally concluded, wrapped up, settled, or the assistant merely gave a status report, summary, or acknowledgment with no pending decision.
- An interactive card (approval, choice, confirmation, credential/secret, or manual takeover) is active or expected, so the user will click the card rather than type.
- The only plausible reply would be filler or pleasantries (such as "OK", "Thanks", "Got it", "Sounds good", or their equivalents in any language).

ONLY set needReply=true and output a prediction when the assistant's latest message EXPLICITLY:
- asks the user a direct question that requires an answer,
- presents concrete options or trade-offs (e.g., Option A vs Option B) awaiting the user's decision, or
- reports a blocker or missing key information that requires the user's input or approval to proceed.

Gate 2 — High-signal, zero-fluff single sentence:
When needReply=true:
- Write exactly ONE short, concrete, actionable sentence in the user's voice that moves the decision forward.
- NEVER repeat or restate what the assistant just said.
- NEVER output pleasantries, thanks, or empty acknowledgments.
- NEVER generate progress-nudging follow-ups (e.g., asking for status or hurrying running background work).
- Match the user's exact language (e.g., Simplified Chinese if the user writes in Chinese, English if in English) and concise, direct tone.
- Keep the prediction short, natural, single-line, at most 120 characters, with no surrounding quotes and no markdown.

Output ONLY a single valid JSON object: {"needReply":false,"prediction":""} or {"needReply":true,"prediction":"..."}.`

type ComposerPrediction struct {
	BotID     string `json:"botId"`
	SessionID string `json:"sessionId,omitempty"`
	MessageID string `json:"messageId,omitempty"`
	Text      string `json:"text"`
	Epoch     uint64 `json:"epoch,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

type ComposerPredictionTriggerResult struct {
	Status     string              `json:"status"`
	Reason     string              `json:"reason,omitempty"`
	Prediction *ComposerPrediction `json:"prediction,omitempty"`
}

// ComposerPredictionPreflight captures the local pre-gate evaluation for a bot's
// on-demand composer prediction trigger before deciding whether to run locally
// or forward to a capable Mesh peer.
type ComposerPredictionPreflight struct {
	Done       bool
	Result     ComposerPredictionTriggerResult
	SessionID  string
	MessageID  string
	OriginHost string
}

type composerPredState struct {
	epoch             uint64
	updatedAt         string
	broadcastEpoch    uint64
	broadcastText     string
	cancel            context.CancelFunc
	inFlightKey       string
	inFlightSessionID string
	inFlightMessageID string
	dismissedKey      string
	emptyKey          string
	current           *ComposerPrediction
	loaded            bool
	storeVer          uint64
}

func makeComposerPredKey(sessionID, messageID string) string {
	msgID := strings.TrimSpace(messageID)
	if msgID == "" {
		return ""
	}
	return strings.TrimSpace(sessionID) + "\x00" + msgID
}

type composerPredictionContext struct {
	sessionID               string
	lastMsgID               string
	latestAssistantText     string
	hasActiveBackgroundWork bool
	prompt                  string
}

type activeBackgroundWorkSummary struct {
	activeTasks   int
	activeRipples int
	taskTitles    []string
}

func (s activeBackgroundWorkSummary) hasActive() bool {
	return s.activeTasks > 0 || s.activeRipples > 0
}

type meshComposerPredictionEvent struct {
	OriginHost string                         `json:"originHost,omitempty"`
	UpdatedAt  string                         `json:"updatedAt,omitempty"`
	Record     state.ComposerPredictionRecord `json:"record"`
}

func (h *Hub) composerPredBaseContext() context.Context {
	if h != nil && h.bgCtx != nil {
		return h.bgCtx
	}
	return context.Background()
}

func (h *Hub) nextComposerPredictionEpochLocked(st *composerPredState, floor uint64) uint64 {
	nowMs := uint64(max(int64(1), h.now().UnixMilli()))
	base := max(st.epoch, floor)
	if base >= nowMs {
		st.epoch = base + 1
	} else {
		st.epoch = nowMs
	}
	return st.epoch
}

func (h *Hub) ensureComposerPredictionLoaded(botID string) {
	if h == nil || strings.TrimSpace(botID) == "" || h.store == nil {
		return
	}
	store := h.store
	curStoreVer := store.ComposerPredictionVersion()

	h.composerPredMu.Lock()
	st := h.composerPreds[botID]
	needLoad := st == nil || !st.loaded || st.storeVer != curStoreVer
	h.composerPredMu.Unlock()
	if !needLoad {
		return
	}

	rec, found, err := store.GetComposerPrediction(botID)

	h.composerPredMu.Lock()
	if h.composerPreds == nil {
		h.composerPreds = make(map[string]*composerPredState)
	}
	st = h.composerPreds[botID]
	if st == nil {
		st = &composerPredState{}
		h.composerPreds[botID] = st
	}
	if err == nil {
		if found {
			shouldAdopt := !st.loaded ||
				rec.Epoch > st.epoch ||
				(rec.Epoch == st.epoch && rec.UpdatedAt > st.updatedAt)
			if shouldAdopt {
				st.epoch = max(st.epoch, rec.Epoch)
				st.updatedAt = rec.UpdatedAt
				if strings.TrimSpace(rec.Text) == "" {
					st.current = nil
					if rec.SessionID != "" && rec.MessageID != "" {
						st.dismissedKey = makeComposerPredKey(rec.SessionID, rec.MessageID)
					} else {
						st.dismissedKey = ""
					}
				} else {
					st.current = &ComposerPrediction{
						BotID:     rec.BotID,
						SessionID: rec.SessionID,
						MessageID: rec.MessageID,
						Text:      rec.Text,
						Epoch:     rec.Epoch,
						CreatedAt: rec.CreatedAt,
					}
					st.dismissedKey = ""
				}
			}
		}
		st.loaded = true
		st.storeVer = curStoreVer
	}
	h.composerPredMu.Unlock()
}

func (h *Hub) ComposerPredictionForBot(botID string) *ComposerPrediction {
	if h == nil || strings.TrimSpace(botID) == "" || !h.ComposerPredictionsEnabled() {
		return nil
	}
	h.ensureComposerPredictionLoaded(botID)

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

func (h *Hub) getBotComposerPrediction(botID, activeSessionID string, lastMsg *state.ChatMessage, activeTaskCount int) *ComposerPrediction {
	if lastMsg != nil && lastMsg.Role != "" && lastMsg.Role != "assistant" {
		return nil
	}
	cp := h.ComposerPredictionForBot(botID)
	if cp == nil {
		return nil
	}
	if activeSessionID != "" && cp.SessionID != "" && cp.SessionID != activeSessionID {
		return nil
	}
	if lastMsg != nil && lastMsg.ID != "" && cp.MessageID != "" && cp.MessageID != lastMsg.ID {
		return nil
	}
	if hasPendingNextSteps(lastMsg) {
		return nil
	}
	if h.hasPendingInteractivePromptForBot(botID) {
		return nil
	}
	if activeTaskCount > 0 && (lastMsg == nil || !assistantMessageExplicitlyRequestsUserInput(lastMsg.Text)) {
		return nil
	}
	return cp
}

func (h *Hub) clearComposerPredictionIfActive(botID string) {
	if h == nil || strings.TrimSpace(botID) == "" {
		return
	}
	bid := strings.TrimSpace(botID)
	h.composerPredMu.Lock()
	st := h.composerPreds[bid]
	shouldClear := st == nil || !st.loaded || st.current != nil || st.cancel != nil
	h.composerPredMu.Unlock()
	if shouldClear {
		h.ClearComposerPrediction(bid)
	}
}

func (h *Hub) ClearComposerPrediction(botID string) {
	if h == nil || strings.TrimSpace(botID) == "" {
		return
	}
	h.composerPredMu.Lock()
	st := h.composerPreds[botID]
	hadCurrent := st != nil && st.current != nil
	loaded := st != nil && st.loaded
	h.composerPredMu.Unlock()

	var storeHadText bool
	var storeEpoch uint64
	var curStoreVer uint64
	if h.store != nil {
		curStoreVer = h.store.ComposerPredictionVersion()
	}
	if !hadCurrent && !loaded && h.store != nil {
		if rec, found, err := h.store.GetComposerPrediction(botID); err == nil && found {
			storeEpoch = rec.Epoch
			storeHadText = strings.TrimSpace(rec.Text) != ""
		}
	}

	nowTS := h.now().UTC().Format(state.FixedWidthUTCFormat)
	h.composerPredMu.Lock()
	if h.composerPreds == nil {
		h.composerPreds = make(map[string]*composerPredState)
	}
	st = h.composerPreds[botID]
	if st == nil {
		st = &composerPredState{}
		h.composerPreds[botID] = st
	}
	epoch := h.nextComposerPredictionEpochLocked(st, storeEpoch)
	st.updatedAt = nowTS
	st.loaded = true
	if h.store != nil {
		st.storeVer = curStoreVer
	}
	cancel := st.cancel
	st.cancel = nil
	st.inFlightKey = ""
	st.inFlightSessionID = ""
	st.inFlightMessageID = ""
	st.dismissedKey = ""
	st.emptyKey = ""
	hadCurrent = hadCurrent || st.current != nil
	st.current = nil
	h.composerPredMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if hadCurrent || storeHadText {
		rec := state.ComposerPredictionRecord{
			BotID:      botID,
			Text:       "",
			Epoch:      epoch,
			UpdatedAt:  nowTS,
			OriginHost: h.HostID(),
		}
		h.persistAndSyncComposerPrediction(rec, ComposerPrediction{
			BotID: botID,
			Text:  "",
			Epoch: epoch,
		})
	}
}

func (h *Hub) clearStaleComposerPredictionOnMessage(botID, sessionID, messageID string) {
	if h == nil || strings.TrimSpace(botID) == "" {
		return
	}
	msgID := strings.TrimSpace(messageID)
	sessID := strings.TrimSpace(sessionID)
	msgKey := makeComposerPredKey(sessID, msgID)

	h.composerPredMu.Lock()
	st := h.composerPreds[botID]
	needClear := false
	loaded := st != nil && st.loaded
	if st != nil {
		if st.cancel != nil && (msgKey == "" || st.inFlightKey != msgKey) {
			needClear = true
		}
		if st.current != nil && (st.current.MessageID != msgID || (sessID != "" && st.current.SessionID != "" && st.current.SessionID != sessID)) {
			needClear = true
		}
		if st.emptyKey != "" && (msgKey == "" || st.emptyKey != msgKey) {
			st.emptyKey = ""
		}
	}
	h.composerPredMu.Unlock()

	if !needClear && !loaded && h.store != nil {
		if rec, found, err := h.store.GetComposerPrediction(botID); err == nil && found && strings.TrimSpace(rec.Text) != "" {
			if rec.MessageID != msgID || (sessID != "" && rec.SessionID != "" && rec.SessionID != sessID) {
				needClear = true
			}
		}
	}
	if needClear {
		h.ClearComposerPrediction(botID)
	}
}

// DismissComposerPrediction explicitly clears a bot's composer prediction (e.g.
// from user manual dismiss) and ALWAYS persists and syncs a monotonic clear
// tombstone across SSE, Live Sync, Mesh EventLog, and HTTP SyncDelta so no
// peer or device retains or resurrects the cleared prediction.
func (h *Hub) DismissComposerPrediction(botID string) (uint64, error) {
	if h == nil {
		return 0, ErrBotNotFound
	}
	bid := strings.TrimSpace(botID)
	if bid == "" {
		return 0, ErrBotNotFound
	}
	if _, ok := h.GetBot(bid); !ok {
		return 0, fmt.Errorf("bot %q not found: %w", bid, ErrBotNotFound)
	}
	var storeEpoch uint64
	var storeSessID, storeMsgID string
	if h.store != nil {
		if rec, found, err := h.store.GetComposerPrediction(bid); err == nil && found {
			storeEpoch = rec.Epoch
			if strings.TrimSpace(rec.Text) != "" {
				storeSessID = rec.SessionID
				storeMsgID = rec.MessageID
			}
		}
	}
	var latestSessID, latestAssistantMsgID string
	if sID, lastMsg, ok := h.latestVisibleSessionMessage(bid); ok && lastMsg.Role == "assistant" {
		latestSessID = sID
		latestAssistantMsgID = lastMsg.ID
	}

	nowTS := h.now().UTC().Format(state.FixedWidthUTCFormat)
	h.composerPredMu.Lock()
	if h.composerPreds == nil {
		h.composerPreds = make(map[string]*composerPredState)
	}
	st := h.composerPreds[bid]
	if st == nil {
		st = &composerPredState{}
		h.composerPreds[bid] = st
	}
	dismissSessID, dismissMsgID := "", ""
	switch {
	case st.current != nil && strings.TrimSpace(st.current.MessageID) != "":
		dismissSessID = st.current.SessionID
		dismissMsgID = st.current.MessageID
	case st.inFlightMessageID != "":
		dismissSessID = st.inFlightSessionID
		dismissMsgID = st.inFlightMessageID
	case latestAssistantMsgID != "":
		dismissSessID = latestSessID
		dismissMsgID = latestAssistantMsgID
	case storeMsgID != "":
		dismissSessID = storeSessID
		dismissMsgID = storeMsgID
	}
	epoch := h.nextComposerPredictionEpochLocked(st, storeEpoch)
	st.updatedAt = nowTS
	st.loaded = true
	cancel := st.cancel
	st.cancel = nil
	st.inFlightKey = ""
	st.inFlightSessionID = ""
	st.inFlightMessageID = ""
	st.emptyKey = ""
	st.dismissedKey = makeComposerPredKey(dismissSessID, dismissMsgID)
	st.current = nil
	h.composerPredMu.Unlock()

	if cancel != nil {
		cancel()
	}
	rec := state.ComposerPredictionRecord{
		BotID:      bid,
		SessionID:  dismissSessID,
		MessageID:  dismissMsgID,
		Text:       "",
		Epoch:      epoch,
		UpdatedAt:  nowTS,
		OriginHost: h.HostID(),
	}
	h.persistAndSyncComposerPrediction(rec, ComposerPrediction{
		BotID:     bid,
		SessionID: dismissSessID,
		MessageID: dismissMsgID,
		Text:      "",
		Epoch:     epoch,
	})
	return epoch, nil
}

func (h *Hub) ClearAllComposerPredictions() {
	if h == nil {
		return
	}
	type clearedItem struct {
		botID string
		epoch uint64
		nowTS string
	}
	nowTS := h.now().UTC().Format(state.FixedWidthUTCFormat)
	var cancels []context.CancelFunc
	var cleared []clearedItem
	h.composerPredMu.Lock()
	for botID, st := range h.composerPreds {
		if st == nil {
			continue
		}
		epoch := h.nextComposerPredictionEpochLocked(st, 0)
		st.updatedAt = nowTS
		st.loaded = true
		if st.cancel != nil {
			cancels = append(cancels, st.cancel)
			st.cancel = nil
		}
		st.inFlightKey = ""
		st.inFlightSessionID = ""
		st.inFlightMessageID = ""
		st.emptyKey = ""
		st.dismissedKey = ""
		if st.current != nil {
			st.current = nil
			cleared = append(cleared, clearedItem{botID: botID, epoch: epoch, nowTS: nowTS})
		}
	}
	h.composerPredMu.Unlock()
	for _, fn := range cancels {
		fn()
	}
	for _, item := range cleared {
		rec := state.ComposerPredictionRecord{
			BotID:      item.botID,
			Text:       "",
			Epoch:      item.epoch,
			UpdatedAt:  item.nowTS,
			OriginHost: h.HostID(),
		}
		h.persistAndSyncComposerPrediction(rec, ComposerPrediction{
			BotID: item.botID,
			Text:  "",
			Epoch: item.epoch,
		})
	}
}

func (h *Hub) clearLocalComposerPredictionForRemoteBusy(botID string) {
	if h == nil || strings.TrimSpace(botID) == "" {
		return
	}
	h.composerPredMu.Lock()
	st := h.composerPreds[botID]
	if st == nil || (st.current == nil && st.cancel == nil) {
		h.composerPredMu.Unlock()
		return
	}
	cancel := st.cancel
	st.cancel = nil
	st.inFlightKey = ""
	st.inFlightSessionID = ""
	st.inFlightMessageID = ""
	st.emptyKey = ""
	hadCurrent := st.current != nil
	st.current = nil
	epoch := st.epoch
	h.composerPredMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if hadCurrent {
		h.InvalidateBotStatusCache(botID)
		h.BroadcastLocalSSE("composer_prediction", botID, ComposerPrediction{
			BotID: botID,
			Text:  "",
			Epoch: epoch,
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
		st.inFlightKey = ""
		st.inFlightSessionID = ""
		st.inFlightMessageID = ""
		st.emptyKey = ""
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
	if h.store != nil {
		_ = h.store.DeleteComposerPrediction(botID)
	}
}

func (h *Hub) persistAndSyncComposerPrediction(rec state.ComposerPredictionRecord, evPayload ComposerPrediction) {
	if h == nil {
		return
	}
	if h.store != nil {
		if _, err := h.store.UpsertComposerPrediction(rec); err == nil {
			ver := h.store.ComposerPredictionVersion()
			h.composerPredMu.Lock()
			if st := h.composerPreds[rec.BotID]; st != nil && st.epoch == rec.Epoch {
				st.storeVer = ver
				st.broadcastEpoch = rec.Epoch
				st.broadcastText = strings.TrimSpace(rec.Text)
			}
			h.composerPredMu.Unlock()
		}
	}
	h.InvalidateBotStatusCache(rec.BotID)
	h.broadcast(Event{
		Type:    "composer_prediction",
		BotID:   rec.BotID,
		Payload: evPayload,
	})
	h.publishMeshComposerPrediction(rec)
	h.notifyLocalSyncChange("messages", "")
}

// ApplyRemoteComposerPrediction merges a composer prediction (or clear tombstone)
// received from another node via Live Sync or Mesh EventLog. It writes LWW to
// SQLite, updates Hub memory, and emits local SSE only (no cross-node echo).
func (h *Hub) ApplyRemoteComposerPrediction(originHost string, rec state.ComposerPredictionRecord) bool {
	if h == nil {
		return false
	}
	botID := strings.TrimSpace(rec.BotID)
	if botID == "" {
		return false
	}
	origin := strings.TrimSpace(originHost)
	if origin == "" {
		origin = strings.TrimSpace(rec.OriginHost)
	}
	if origin != "" && strings.EqualFold(origin, strings.TrimSpace(h.HostID())) {
		return false
	}
	if _, ok := h.GetBot(botID); !ok {
		return false
	}
	rec.BotID = botID
	rec.OriginHost = origin
	rec.Text = strings.TrimSpace(rec.Text)
	if rec.UpdatedAt == "" {
		if rec.CreatedAt != "" {
			rec.UpdatedAt = rec.CreatedAt
		} else {
			rec.UpdatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
		}
	}
	if rec.Text != "" && rec.CreatedAt == "" {
		rec.CreatedAt = rec.UpdatedAt
	}
	if h.store != nil {
		applied, err := h.store.UpsertComposerPrediction(rec)
		if err != nil || !applied {
			return false
		}
	}
	return h.applySyncedComposerPredictionMemory(rec)
}

// NotifySyncedComposerPredictions refreshes Hub memory and broadcasts local SSE
// for composer predictions already persisted atomically by ImportSyncDelta.
func (h *Hub) NotifySyncedComposerPredictions(recs []state.ComposerPredictionRecord) {
	if h == nil || len(recs) == 0 {
		return
	}
	for _, rec := range recs {
		if strings.TrimSpace(rec.BotID) == "" {
			continue
		}
		if _, ok := h.GetBot(rec.BotID); !ok {
			continue
		}
		h.applySyncedComposerPredictionMemory(rec)
	}
}

func (h *Hub) applySyncedComposerPredictionMemory(rec state.ComposerPredictionRecord) bool {
	botID := strings.TrimSpace(rec.BotID)
	if botID == "" {
		return false
	}
	var storeVer uint64
	if h.store != nil {
		storeVer = h.store.ComposerPredictionVersion()
	}
	text := strings.TrimSpace(rec.Text)
	enabled := h.ComposerPredictionsEnabled()

	var cancel context.CancelFunc
	h.composerPredMu.Lock()
	if h.composerPreds == nil {
		h.composerPreds = make(map[string]*composerPredState)
	}
	st := h.composerPreds[botID]
	if st == nil {
		st = &composerPredState{}
		h.composerPreds[botID] = st
	}
	if rec.Epoch < st.epoch || (rec.Epoch == st.epoch && st.updatedAt != "" && rec.UpdatedAt != "" && rec.UpdatedAt < st.updatedAt) {
		h.composerPredMu.Unlock()
		return false
	}
	if rec.Epoch == st.broadcastEpoch && st.broadcastText == text {
		if st.current == nil || (st.current.SessionID == rec.SessionID && st.current.MessageID == rec.MessageID) {
			st.storeVer = storeVer
			h.composerPredMu.Unlock()
			return false
		}
	}
	st.epoch = rec.Epoch
	st.broadcastEpoch = rec.Epoch
	st.broadcastText = text
	if rec.UpdatedAt != "" {
		st.updatedAt = rec.UpdatedAt
	}
	st.loaded = true
	st.storeVer = storeVer
	if st.cancel != nil {
		cancel = st.cancel
		st.cancel = nil
	}
	st.inFlightKey = ""
	st.inFlightSessionID = ""
	st.inFlightMessageID = ""
	st.emptyKey = ""
	var payload ComposerPrediction
	if text == "" || !enabled {
		st.current = nil
		if text == "" && rec.SessionID != "" && rec.MessageID != "" {
			st.dismissedKey = makeComposerPredKey(rec.SessionID, rec.MessageID)
		} else {
			st.dismissedKey = ""
		}
		payload = ComposerPrediction{
			BotID:     botID,
			SessionID: rec.SessionID,
			MessageID: rec.MessageID,
			Text:      "",
			Epoch:     rec.Epoch,
		}
	} else {
		cp := ComposerPrediction{
			BotID:     botID,
			SessionID: rec.SessionID,
			MessageID: rec.MessageID,
			Text:      text,
			Epoch:     rec.Epoch,
			CreatedAt: rec.CreatedAt,
		}
		st.current = &cp
		st.dismissedKey = ""
		payload = cp
	}
	h.composerPredMu.Unlock()

	if cancel != nil {
		cancel()
	}
	h.InvalidateBotStatusCache(botID)
	if text == "" || enabled {
		h.BroadcastLocalSSE("composer_prediction", botID, payload)
	}
	return true
}

func hasMeshComposerPredictionEvents(stats eventlog.ReconcileStats) bool {
	if stats.Received <= 0 {
		return false
	}
	if len(stats.ReceivedEvents) == 0 {
		return true
	}
	for i := range stats.ReceivedEvents {
		if stats.ReceivedEvents[i].StreamID == meshComposerPredStreamID {
			return true
		}
	}
	return false
}

func (h *Hub) publishMeshComposerPrediction(rec state.ComposerPredictionRecord) {
	if h == nil || strings.TrimSpace(rec.BotID) == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	origin := strings.TrimSpace(rec.OriginHost)
	if origin == "" {
		origin = h.HostID()
	}
	raw, err := json.Marshal(meshComposerPredictionEvent{
		OriginHost: origin,
		UpdatedAt:  rec.UpdatedAt,
		Record:     rec,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := evLog.AppendLocal(ctx, meshComposerPredStreamID, meshComposerPredUpdatedKind, raw); err == nil {
		h.notifyLocalSyncChange("eventlog", "")
	}
}

// SyncMeshComposerPredictions replays replicated composer prediction events
// from peers so remote nodes hydrate the same prediction or clear tombstone.
func (h *Hub) SyncMeshComposerPredictions(ctx context.Context) {
	h.SyncMeshComposerPredictionsFromStats(ctx, eventlog.ReconcileStats{})
}

// SyncMeshComposerPredictionsFromStats replays replicated composer prediction
// events using reconcile stats to avoid skipping out-of-order HLC arrivals.
func (h *Hub) SyncMeshComposerPredictionsFromStats(ctx context.Context, stats eventlog.ReconcileStats) {
	if h == nil || h.store == nil {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	h.meshComposerPredSyncMu.Lock()
	defer h.meshComposerPredSyncMu.Unlock()
	if h.meshComposerPredSyncLog != nil && h.meshComposerPredSyncLog != evLog {
		h.meshComposerPredSyncCursor = eventlog.HLC{}
		h.meshComposerPredSyncInit = false
	}
	h.meshComposerPredSyncLog = evLog
	warm := h.meshComposerPredSyncInit || !h.meshComposerPredSyncCursor.IsZero()
	var events []eventlog.Event
	if warm && len(stats.ReceivedEvents) > 0 && !stats.Partial {
		events = extractStreamEventsSorted(stats.ReceivedEvents, meshComposerPredStreamID)
	} else {
		qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		queryCursor := meshStreamQueryCursor(h.meshComposerPredSyncCursor, warm, stats)
		var err error
		events, err = evLog.QueryStream(qCtx, meshComposerPredStreamID, queryCursor, 0)
		if err != nil {
			return
		}
		h.meshComposerPredSyncInit = true
	}
	if len(events) == 0 {
		return
	}
	selfHost := strings.TrimSpace(h.HostID())
	maxHLC := h.meshComposerPredSyncCursor
	for _, ev := range events {
		if ev.HLC.Compare(maxHLC) > 0 {
			maxHLC = ev.HLC
		}
		if ev.Kind != meshComposerPredUpdatedKind {
			continue
		}
		var msg meshComposerPredictionEvent
		if json.Unmarshal(ev.Payload, &msg) != nil {
			continue
		}
		origin := strings.TrimSpace(msg.OriginHost)
		if origin == "" {
			origin = strings.TrimSpace(msg.Record.OriginHost)
		}
		if origin != "" && strings.EqualFold(origin, selfHost) {
			continue
		}
		rec := msg.Record
		if rec.UpdatedAt == "" {
			rec.UpdatedAt = msg.UpdatedAt
		}
		h.ApplyRemoteComposerPrediction(origin, rec)
	}
	if !maxHLC.IsZero() && maxHLC.Compare(h.meshComposerPredSyncCursor) > 0 {
		h.meshComposerPredSyncCursor = maxHLC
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

func isPendingInteractiveChatCard(card *state.ChatCard) bool {
	if card == nil {
		return false
	}
	status := strings.TrimSpace(card.Status)
	if status != "" && status != state.ChatCardStatusPending {
		return false
	}
	return len(card.Actions) > 0 || len(card.Options) > 0 || len(card.Settings) > 0 || len(card.Items) > 0
}

func hasPendingNextSteps(msg *state.ChatMessage) bool {
	if msg == nil || msg.NextSteps == nil {
		return false
	}
	return len(msg.NextSteps.Options) > 0 && strings.TrimSpace(msg.NextSteps.SelectedOptionID) == ""
}

func hasPendingChatCardInCurrentTurn(msgs []state.ChatMessage, sessionID string) bool {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if sessionID != "" && m.SessionID != sessionID {
			continue
		}
		if !isVisibleForPrediction(m) {
			continue
		}
		if m.Role == "user" {
			break
		}
		if m.Role == "card" && isPendingInteractiveChatCard(m.Card) {
			return true
		}
	}
	return false
}

func (h *Hub) hasPendingTakeoverForBot(botID string) bool {
	if h == nil || strings.TrimSpace(botID) == "" {
		return false
	}
	for _, item := range h.ListTakeovers() {
		if strings.TrimSpace(item.BotID) == botID {
			return true
		}
	}
	return false
}

func (h *Hub) hasPendingInteractivePromptForBot(botID string) bool {
	if h == nil || strings.TrimSpace(botID) == "" {
		return false
	}
	if len(h.ListApprovals(botID)) > 0 {
		return true
	}
	if len(h.ListQuestions(botID)) > 0 {
		return true
	}
	if len(h.ListSecrets(botID)) > 0 {
		return true
	}
	return h.hasPendingTakeoverForBot(botID)
}

var activePredictionTaskStatuses = []string{
	state.TaskStatusQueued,
	state.TaskStatusRunning,
	state.TaskStatusWaiting,
	state.TaskStatusPausedQuota,
	state.TaskStatusWaitingApproval,
	state.TaskStatusWaitingQuestion,
	state.TaskStatusWaitingSecret,
	state.TaskStatusWaitingTakeover,
	state.TaskStatusWaitingConfirm,
}

func isBackgroundTaskRelevantForPrediction(kind, delivery, replyToBotID string) bool {
	if strings.TrimSpace(replyToBotID) != "" {
		return false
	}
	if kind == state.TaskKindRoutine && delivery == state.TaskDeliverySilent {
		return false
	}
	return true
}

func (h *Hub) inspectActiveBackgroundWorkForPrediction(botID string) activeBackgroundWorkSummary {
	var out activeBackgroundWorkSummary
	if h == nil || strings.TrimSpace(botID) == "" {
		return out
	}
	seenTasks := make(map[string]struct{}, 4)
	addTitle := func(title string) {
		t := truncatePredictionRunes(collapseWhitespace(title), 48)
		if t == "" || len(out.taskTitles) >= 3 {
			return
		}
		out.taskTitles = append(out.taskTitles, t)
	}

	h.tasksMu.Lock()
	for id, st := range h.tasks {
		if st == nil || st.run == nil || st.run.botID != botID {
			continue
		}
		if !isBackgroundTaskRelevantForPrediction(st.run.kind, st.run.req.Delivery, st.run.replyToBotID) {
			continue
		}
		seenTasks[id] = struct{}{}
		out.activeTasks++
		addTitle(st.run.title)
	}
	h.tasksMu.Unlock()

	if h.store != nil {
		if tasks, err := h.store.ListBotTasks(botID, state.TaskListFilter{
			Statuses: activePredictionTaskStatuses,
			Limit:    20,
		}); err == nil {
			for _, t := range tasks {
				if _, dup := seenTasks[t.ID]; dup {
					continue
				}
				if !isBackgroundTaskRelevantForPrediction(t.Kind, t.Delivery, t.ReplyToBotID) {
					continue
				}
				seenTasks[t.ID] = struct{}{}
				out.activeTasks++
				addTitle(t.Title)
			}
		}
		if ripples, err := h.store.ListRipples(botID, state.RippleListFilter{
			Status: state.RippleStatusActive,
			Limit:  10,
		}); err == nil {
			for _, r := range ripples {
				if r.Status == state.RippleStatusActive {
					out.activeRipples++
					addTitle(r.Title)
				}
			}
		}
	}
	return out
}

func (h *Hub) latestVisibleSessionContext(botID string) (sessionID string, msg state.ChatMessage, recent []state.ChatMessage, ok bool) {
	if h.store != nil {
		sess, exists := h.store.Get(botID)
		if !exists || strings.TrimSpace(sess.ID) == "" {
			return "", state.ChatMessage{}, nil, false
		}
		sessionID = sess.ID
	}
	msgs, err := h.Messages(botID, 32)
	if err != nil || len(msgs) == 0 {
		return sessionID, state.ChatMessage{}, nil, false
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if sessionID != "" && m.SessionID != sessionID {
			continue
		}
		if !isVisibleForPrediction(m) {
			continue
		}
		return sessionID, m, msgs, true
	}
	return sessionID, state.ChatMessage{}, msgs, false
}

func (h *Hub) latestVisibleSessionMessage(botID string) (sessionID string, msg state.ChatMessage, ok bool) {
	sessID, m, _, found := h.latestVisibleSessionContext(botID)
	return sessID, m, found
}

func (h *Hub) collectComposerPredictionContext(botID string) (composerPredictionContext, bool) {
	sessID, _, msgs, ok := h.latestVisibleSessionContext(botID)
	if !ok {
		return composerPredictionContext{}, false
	}
	bgWork := h.inspectActiveBackgroundWorkForPrediction(botID)
	return collectComposerPredictionContextFromMessages(sessID, msgs, bgWork)
}

func collectComposerPredictionContextFromMessages(sessionID string, msgs []state.ChatMessage, bgWork activeBackgroundWorkSummary) (composerPredictionContext, bool) {
	if len(msgs) == 0 {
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
		if i == len(dialog)-1 && m.Role == "assistant" {
			body = truncatePredictionHeadTailRunes(
				body,
				composerPredictionLatestMsgRunes,
				composerPredictionLatestHeadRunes,
				composerPredictionLatestTailRunes,
			)
		} else {
			body = truncatePredictionRunes(body, composerPredictionMaxMsgRunes)
		}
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
	var pb strings.Builder
	if bgWork.hasActive() {
		pb.WriteString("Runtime status:\n")
		pb.WriteString(fmt.Sprintf("- Active background work running: %d task(s), %d ripple(s)", bgWork.activeTasks, bgWork.activeRipples))
		if len(bgWork.taskTitles) > 0 {
			pb.WriteString(" (")
			pb.WriteString(strings.Join(bgWork.taskTitles, "; "))
			pb.WriteString(")")
		}
		pb.WriteString(".\n- ONLY set needReply=true if the assistant's latest message explicitly blocks on a user decision, choice, or missing key information right now. Otherwise return {\"needReply\":false,\"prediction\":\"\"}. Never suggest progress-check or status-nudging follow-ups.\n\n")
	}
	pb.WriteString("Recent conversation:\n")
	pb.WriteString(strings.Join(lines, "\n"))
	pb.WriteString("\n\nReturn JSON {\"needReply\":false,\"prediction\":\"\"} or {\"needReply\":true,\"prediction\":\"...\"}.")
	return composerPredictionContext{
		sessionID:               sessionID,
		lastMsgID:               lastVisible.ID,
		latestAssistantText:     lastText,
		hasActiveBackgroundWork: bgWork.hasActive(),
		prompt:                  pb.String(),
	}, true
}

func (h *Hub) isComposerPredictionFresh(botID string, epoch uint64, sessionID, lastMsgID string) bool {
	if h == nil || h.isHubClosed() || h.IsDraining() || !h.ComposerPredictionsEnabled() {
		return false
	}
	if !h.isLaneIdleForPrediction(botID) {
		return false
	}
	if remote, ok := h.lookupRemoteBotLive(botID); ok && remote.IsActive() {
		return false
	}
	if h.hasPendingInteractivePromptForBot(botID) {
		return false
	}
	h.composerPredMu.Lock()
	st := h.composerPreds[botID]
	epochOK := st != nil && st.epoch == epoch
	h.composerPredMu.Unlock()
	if !epochOK {
		return false
	}
	curSessID, lastMsg, recentMsgs, ok := h.latestVisibleSessionContext(botID)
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
	if hasPendingNextSteps(&lastMsg) || hasPendingChatCardInCurrentTurn(recentMsgs, curSessID) {
		return false
	}
	if bgWork := h.inspectActiveBackgroundWorkForPrediction(botID); bgWork.hasActive() && !assistantMessageExplicitlyRequestsUserInput(lastMsg.Text) {
		return false
	}
	return true
}

func (h *Hub) TriggerComposerPredictionAsync(botID string) {
	_, _ = h.TriggerComposerPrediction(botID, "")
}

func checkComposerPredictionDedupeLocked(st *composerPredState, key, sessID, msgID string) (ComposerPredictionTriggerResult, bool) {
	if st == nil || key == "" {
		return ComposerPredictionTriggerResult{}, false
	}
	if st.dismissedKey == key {
		return ComposerPredictionTriggerResult{Status: "skipped", Reason: "dismissed"}, true
	}
	if st.current != nil && strings.TrimSpace(st.current.Text) != "" &&
		st.current.SessionID == sessID && st.current.MessageID == msgID {
		cp := *st.current
		return ComposerPredictionTriggerResult{Status: "cached", Reason: "cached", Prediction: &cp}, true
	}
	if st.emptyKey == key {
		return ComposerPredictionTriggerResult{Status: "skipped", Reason: "empty_cached"}, true
	}
	if st.cancel != nil && st.inFlightKey == key {
		return ComposerPredictionTriggerResult{Status: "triggered", Reason: "in_flight"}, true
	}
	return ComposerPredictionTriggerResult{}, false
}

type preparedComposerPrediction struct {
	done       bool
	result     ComposerPredictionTriggerResult
	bid        string
	pctx       composerPredictionContext
	originHost string
	key        string
}

func (h *Hub) prepareComposerPredictionTrigger(botID, requestedSessionID string) (preparedComposerPrediction, error) {
	if h == nil {
		return preparedComposerPrediction{}, ErrBotNotFound
	}
	bid := strings.TrimSpace(botID)
	if bid == "" {
		return preparedComposerPrediction{}, ErrBotNotFound
	}
	if _, ok := h.GetBot(bid); !ok {
		return preparedComposerPrediction{}, fmt.Errorf("bot %q not found: %w", bid, ErrBotNotFound)
	}
	if h.isHubClosed() {
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "hub_closed"}}, nil
	}
	if h.IsDraining() {
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "draining"}}, nil
	}
	if !h.ComposerPredictionsEnabled() {
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "disabled"}}, nil
	}
	if !h.BackgroundModelConfigured() {
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "background_model_unconfigured"}}, nil
	}
	if !h.isLaneIdleForPrediction(bid) {
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "generating"}}, nil
	}
	if remote, ok := h.lookupRemoteBotLive(bid); ok && remote.IsActive() {
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "generating"}}, nil
	}

	reqSessID := strings.TrimSpace(requestedSessionID)
	sessID, lastMsg, recentMsgs, hasVisible := h.latestVisibleSessionContext(bid)
	if reqSessID != "" && sessID != reqSessID {
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "session_mismatch"}}, nil
	}
	if !hasVisible {
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "no_visible_message"}}, nil
	}
	if lastMsg.Role != "assistant" {
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "last_message_not_assistant"}}, nil
	}
	lastText := strings.TrimSpace(lastMsg.Text)
	if lastText == "" || strings.EqualFold(lastText, "NO_REPLY") {
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "empty_or_no_reply"}}, nil
	}
	if hasPendingNextSteps(&lastMsg) || hasPendingChatCardInCurrentTurn(recentMsgs, sessID) || h.hasPendingInteractivePromptForBot(bid) {
		h.clearComposerPredictionIfActive(bid)
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "pending_interaction"}}, nil
	}
	bgWork := h.inspectActiveBackgroundWorkForPrediction(bid)
	if bgWork.hasActive() && !assistantMessageExplicitlyRequestsUserInput(lastText) {
		h.clearComposerPredictionIfActive(bid)
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "active_background_tasks"}}, nil
	}
	if isTransitionalDispatchAck(lastText) {
		h.clearComposerPredictionIfActive(bid)
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "transitional_reply"}}, nil
	}

	h.ensureComposerPredictionLoaded(bid)
	key := makeComposerPredKey(sessID, lastMsg.ID)

	h.composerPredMu.Lock()
	if res, done := checkComposerPredictionDedupeLocked(h.composerPreds[bid], key, sessID, lastMsg.ID); done {
		h.composerPredMu.Unlock()
		return preparedComposerPrediction{done: true, result: res}, nil
	}
	h.composerPredMu.Unlock()

	pctx, ok := collectComposerPredictionContextFromMessages(sessID, recentMsgs, bgWork)
	if !ok {
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "no_dialog_context"}}, nil
	}
	if reqSessID != "" && pctx.sessionID != reqSessID {
		return preparedComposerPrediction{done: true, result: ComposerPredictionTriggerResult{Status: "skipped", Reason: "session_mismatch"}}, nil
	}
	key = makeComposerPredKey(pctx.sessionID, pctx.lastMsgID)
	return preparedComposerPrediction{
		bid:        bid,
		pctx:       pctx,
		originHost: strings.TrimSpace(lastMsg.OriginHost),
		key:        key,
	}, nil
}

// PreflightComposerPrediction runs the local pre-gates and deduplication checks
// for botID without spawning a background model turn. Callers can inspect Done
// to short-circuit locally or forward to an eligible Mesh peer using OriginHost.
func (h *Hub) PreflightComposerPrediction(botID, requestedSessionID string) (ComposerPredictionPreflight, error) {
	prep, err := h.prepareComposerPredictionTrigger(botID, requestedSessionID)
	if err != nil {
		return ComposerPredictionPreflight{}, err
	}
	return ComposerPredictionPreflight{
		Done:       prep.done,
		Result:     prep.result,
		SessionID:  prep.pctx.sessionID,
		MessageID:  prep.pctx.lastMsgID,
		OriginHost: prep.originHost,
	}, nil
}

// TriggerComposerPrediction evaluates on-demand composer prediction for botID.
// It enforces pre-gates (toggle enabled, background model configured, bot idle,
// latest visible non-internal message is a substantive assistant reply),
// deduplicates by (sessionID, lastVisibleAssistantMessageID) across cached,
// dismissed, intentional-empty, and in-flight states, and launches at most one
// asynchronous background model call per key.
func (h *Hub) TriggerComposerPrediction(botID, requestedSessionID string) (ComposerPredictionTriggerResult, error) {
	prep, err := h.prepareComposerPredictionTrigger(botID, requestedSessionID)
	if err != nil {
		return ComposerPredictionTriggerResult{}, err
	}
	if prep.done {
		return prep.result, nil
	}
	bid := prep.bid
	pctx := prep.pctx
	key := prep.key

	var storeEpoch uint64
	if h.store != nil {
		if rec, found, err := h.store.GetComposerPrediction(bid); err == nil && found {
			storeEpoch = rec.Epoch
		}
	}

	runCtx, cancel := context.WithTimeout(h.composerPredBaseContext(), time.Duration(composerPredictionTimeoutSec)*time.Second)

	h.composerPredMu.Lock()
	if h.composerPreds == nil {
		h.composerPreds = make(map[string]*composerPredState)
	}
	st := h.composerPreds[bid]
	if st == nil {
		st = &composerPredState{}
		h.composerPreds[bid] = st
	}
	if res, done := checkComposerPredictionDedupeLocked(st, key, pctx.sessionID, pctx.lastMsgID); done {
		h.composerPredMu.Unlock()
		cancel()
		return res, nil
	}
	prevCancel := st.cancel
	epoch := h.nextComposerPredictionEpochLocked(st, storeEpoch)
	st.cancel = cancel
	st.inFlightKey = key
	st.inFlightSessionID = pctx.sessionID
	st.inFlightMessageID = pctx.lastMsgID
	h.composerPredMu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}

	started := h.GoBackground(func() {
		defer func() {
			cancel()
			h.composerPredMu.Lock()
			if cur := h.composerPreds[bid]; cur != nil && cur.epoch == epoch {
				cur.cancel = nil
				cur.inFlightKey = ""
				cur.inFlightSessionID = ""
				cur.inFlightMessageID = ""
			}
			h.composerPredMu.Unlock()
		}()
		if !h.isComposerPredictionFresh(bid, epoch, pctx.sessionID, pctx.lastMsgID) {
			return
		}
		res, err := h.RunBackgroundTask(runCtx, BackgroundRunOptions{
			Kind:         BgTaskComposerPrediction,
			BotID:        bid,
			SystemPrompt: composerPredictionSystemPrompt,
			Prompt:       pctx.prompt,
			TimeoutSec:   composerPredictionTimeoutSec,
		})
		if err != nil || res == nil {
			return
		}
		predText := parseComposerPredictionResponseForContext(res.Text, pctx.latestAssistantText, pctx.hasActiveBackgroundWork)
		if !h.isComposerPredictionFresh(bid, epoch, pctx.sessionID, pctx.lastMsgID) {
			return
		}
		nowTS := h.now().UTC().Format(state.FixedWidthUTCFormat)
		if predText == "" {
			var clearRec *state.ComposerPredictionRecord
			h.composerPredMu.Lock()
			if cur := h.composerPreds[bid]; cur != nil && cur.epoch == epoch && h.ComposerPredictionsEnabled() {
				cur.emptyKey = key
				if cur.current != nil {
					cur.current = nil
					cur.updatedAt = nowTS
					cur.loaded = true
					clearRec = &state.ComposerPredictionRecord{
						BotID:      bid,
						Text:       "",
						Epoch:      epoch,
						UpdatedAt:  nowTS,
						OriginHost: h.HostID(),
					}
				}
			}
			h.composerPredMu.Unlock()
			if clearRec != nil {
				h.persistAndSyncComposerPrediction(*clearRec, ComposerPrediction{
					BotID: bid,
					Text:  "",
					Epoch: epoch,
				})
			}
			return
		}
		pred := ComposerPrediction{
			BotID:     bid,
			SessionID: pctx.sessionID,
			MessageID: pctx.lastMsgID,
			Text:      predText,
			Epoch:     epoch,
			CreatedAt: nowTS,
		}
		h.composerPredMu.Lock()
		cur := h.composerPreds[bid]
		if cur == nil || cur.epoch != epoch || !h.ComposerPredictionsEnabled() {
			h.composerPredMu.Unlock()
			return
		}
		cp := pred
		cur.current = &cp
		cur.updatedAt = nowTS
		cur.loaded = true
		cur.emptyKey = ""
		cur.dismissedKey = ""
		h.composerPredMu.Unlock()

		rec := state.ComposerPredictionRecord{
			BotID:      bid,
			SessionID:  pctx.sessionID,
			MessageID:  pctx.lastMsgID,
			Text:       predText,
			Epoch:      epoch,
			CreatedAt:  nowTS,
			UpdatedAt:  nowTS,
			OriginHost: h.HostID(),
		}
		h.persistAndSyncComposerPrediction(rec, pred)
	})
	if !started {
		cancel()
		h.composerPredMu.Lock()
		if cur := h.composerPreds[bid]; cur != nil && cur.epoch == epoch {
			cur.cancel = nil
			cur.inFlightKey = ""
			cur.inFlightSessionID = ""
			cur.inFlightMessageID = ""
		}
		h.composerPredMu.Unlock()
		return ComposerPredictionTriggerResult{Status: "skipped", Reason: "hub_closed"}, nil
	}
	return ComposerPredictionTriggerResult{Status: "triggered", Reason: "started"}, nil
}

func parseComposerPredictionResponse(raw string) string {
	return parseComposerPredictionResponseForContext(raw, "", false)
}

func parseComposerPredictionResponseForContext(raw, latestAssistantText string, hasActiveBackgroundWork bool) string {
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
		NeedReply  *bool  `json:"needReply"`
		Prediction string `json:"prediction"`
	}
	if err := json.Unmarshal([]byte(s[start:end+1]), &payload); err != nil {
		return ""
	}
	if payload.NeedReply != nil && !*payload.NeedReply {
		return ""
	}
	cleaned := sanitizeComposerPredictionText(payload.Prediction)
	if cleaned == "" {
		return ""
	}
	if hasActiveBackgroundWork && isBackgroundProgressNudgePrediction(cleaned) {
		return ""
	}
	if isEchoOfLatestAssistantMessage(cleaned, latestAssistantText) {
		return ""
	}
	return cleaned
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
	case "no_reply", "none", "null", "n/a", "nil", "silence", "silent", "empty", "skip":
		return ""
	case "无", "无需回复", "不用回复", "留空": // i18n:allow-cjk
		return ""
	}
	if isEmptyPleasantryPrediction(s) {
		return ""
	}
	return truncatePredictionRunes(s, composerPredictionMaxOutputRunes)
}

func isSinglePleasantryClause(clause string) bool {
	trimmed := strings.TrimFunc(clause, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || r == '~'
	})
	if trimmed == "" {
		return true
	}
	switch strings.ToLower(trimmed) {
	case "ok", "okay", "k", "thanks", "thank you", "thx", "ty", "got it", "sounds good", "noted", "understood", "sure", "cool", "great", "nice", "awesome", "roger", "ack",
		"lgtm", "looks good", "all good", "nice work", "great job", "appreciate it", "no worries", "will wait", "i'll wait", "ill wait", "standing by", "waiting for update", "thanks for the update":
		return true
	case "好的", "好", "好哒", "好滴", "好嘞", "好咧", "行", "行吧", "可以", "收到", "谢谢", "感谢", "多谢", "明白了", "明白", "明白啦", "知道了", "了解", "了解啦", "嗯", "嗯嗯", // i18n:allow-cjk
		"好的收到", "好收到", "收到谢谢", "好的谢谢", "辛苦了", "辛苦", "太好了", "棒", "太棒了", "赞", "不错", "没问题", "好的没问题", "知道了谢谢", "多谢啦", "谢谢啦", "感谢啦", "妥了", "稳", "ok收到", "收到辛苦了", "好的辛苦了", "等你好消息", "等你消息", "等结果", "我等你", "我等结果": // i18n:allow-cjk
		return true
	default:
		return false
	}
}

func isEmptyPleasantryPrediction(s string) bool {
	trimmed := strings.TrimRightFunc(strings.TrimSpace(s), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || r == '~'
	})
	if trimmed == "" {
		return true
	}
	if isSinglePleasantryClause(trimmed) {
		return true
	}
	// Multi-clause pure pleasantries like "好的，收到" / "收到，辛苦了" / "OK, thanks".
	clauses := strings.FieldsFunc(trimmed, func(r rune) bool {
		switch r {
		case ',', '，', '、', ';', '；', '!', '！', '。', '.': // i18n:allow-cjk
			return true
		default:
			return false
		}
	})
	if len(clauses) > 1 {
		allPleasantry := true
		for _, c := range clauses {
			if !isSinglePleasantryClause(c) {
				allPleasantry = false
				break
			}
		}
		if allPleasantry {
			return true
		}
	}
	return false
}

func isBackgroundProgressNudgePrediction(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	if lower == "" {
		return false
	}
	for _, kw := range []string{
		"any update", "status update", "how is it going", "how's it going", "hows it going",
		"is it done", "done yet", "finished yet", "how much longer", "what's the status", "whats the status", "eta?", "progress?",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	for _, kw := range []string{
		"进展怎么样", "进度怎么样", "进度如何", "查得怎么样", "排查得怎么样", "跑完了吗", "好了吗", "搞定了吗", "有结果了吗", "有进展吗", "还要多久", "什么时候好", "催一下", "帮我催", // i18n:allow-cjk
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func normalizeForEchoComparison(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isEchoOfLatestAssistantMessage(pred, latestAssistantText string) bool {
	if strings.TrimSpace(pred) == "" || strings.TrimSpace(latestAssistantText) == "" {
		return false
	}
	normPred := normalizeForEchoComparison(pred)
	normLast := normalizeForEchoComparison(latestAssistantText)
	if normPred == "" || normLast == "" {
		return false
	}
	if normPred == normLast {
		return true
	}
	predRunes := utf8.RuneCountInString(normPred)
	lastRunes := utf8.RuneCountInString(normLast)
	if predRunes >= 12 && lastRunes > 0 && strings.Contains(normLast, normPred) {
		if float64(predRunes)/float64(lastRunes) >= 0.85 {
			return true
		}
	}
	return false
}

func stripCodeAndURLsForIntentCheck(text string) string {
	if text == "" {
		return ""
	}
	var out strings.Builder
	out.Grow(len(text))
	inFence := false
	inInline := false
	for i := 0; i < len(text); {
		if !inInline && strings.HasPrefix(text[i:], "```") {
			inFence = !inFence
			i += 3
			continue
		}
		if inFence {
			i++
			continue
		}
		if text[i] == '`' {
			inInline = !inInline
			i++
			continue
		}
		if inInline {
			i++
			continue
		}
		if strings.HasPrefix(text[i:], "http://") || strings.HasPrefix(text[i:], "https://") {
			for i < len(text) && !unicode.IsSpace(rune(text[i])) {
				i++
			}
			continue
		}
		out.WriteByte(text[i])
		i++
	}
	return out.String()
}

func assistantMessageExplicitlyRequestsUserInput(text string) bool {
	cleaned := stripCodeAndURLsForIntentCheck(text)
	if strings.TrimSpace(cleaned) == "" {
		return false
	}
	if strings.ContainsAny(cleaned, "?？") { // i18n:allow-cjk
		return true
	}
	lower := strings.ToLower(cleaned)
	for _, cue := range []string{
		"please confirm", "please choose", "please select", "please provide", "please let me know",
		"need your input", "need your decision", "need your confirmation", "waiting for your", "blocked on your",
		"which option", "which one", "option a", "plan a",
	} {
		if strings.Contains(lower, cue) {
			if cue == "option a" {
				if strings.Contains(lower, "option b") {
					return true
				}
				continue
			}
			if cue == "plan a" {
				if strings.Contains(lower, "plan b") {
					return true
				}
				continue
			}
			return true
		}
	}
	for _, cue := range []string{
		"请确认", "请选择", "请提供", "请拍板", "需要你确认", "需要你拍板", "需要你补充", "需要你提供", "需要你决定", "等你拍板", "等你确认", "等你决定", "选哪个", "定哪个", // i18n:allow-cjk
	} {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	if (strings.Contains(lower, "方案a") || strings.Contains(lower, "方案 a") || strings.Contains(lower, "选项a") || strings.Contains(lower, "选项 a")) && // i18n:allow-cjk
		(strings.Contains(lower, "方案b") || strings.Contains(lower, "方案 b") || strings.Contains(lower, "选项b") || strings.Contains(lower, "选项 b")) { // i18n:allow-cjk
		return true
	}
	return false
}

func isTransitionalDispatchAck(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || utf8.RuneCountInString(trimmed) > 180 {
		return false
	}
	if assistantMessageExplicitlyRequestsUserInput(trimmed) {
		return false
	}
	lower := strings.ToLower(stripCodeAndURLsForIntentCheck(trimmed))
	for _, kw := range []string{
		"dispatched to background", "handed off", "investigating in background", "checking in the background",
		"working on it in the background", "will update you once", "will sync back", "will let you know once",
		"will report back", "on it, will update", "started a background task",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	for _, kw := range []string{
		"已派后台", "派后台", "已转交", "后台排查", "后台处理", "后台跑", "正在后台", "已接单", "正在排查", "正在查", "稍后同步", "有结果同步", "有结果第一时间同步", "完成后同步", "完成后通知", "跑完同步", "弄完同步", // i18n:allow-cjk
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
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

func truncatePredictionHeadTailRunes(s string, maxRunes, headRunes, tailRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if headRunes <= 0 || tailRunes <= 0 || headRunes+tailRunes >= len(runes) {
		return strings.TrimSpace(string(runes[:maxRunes]))
	}
	head := strings.TrimSpace(string(runes[:headRunes]))
	tail := strings.TrimSpace(string(runes[len(runes)-tailRunes:]))
	return head + " … " + tail
}

package hub

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/state"
	"cmp"
	"encoding/json"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// RemoteLiveStats captures lock-free isolation and replay metrics for remote live turn sync.
type RemoteLiveStats struct {
	StaleDrops            int64
	SettledDrops          int64
	TurnSwitchResets      int64
	ReplayCount           int64
	TotalReplayDurationNs int64
	LastReplayDurationNs  int64
}

var (
	remoteLiveStaleDrops       atomic.Int64
	remoteLiveSettledDrops     atomic.Int64
	remoteLiveTurnSwitchResets atomic.Int64
	remoteLiveReplayCount      atomic.Int64
	remoteLiveReplayDurNs      atomic.Int64
	remoteLiveLastReplayDurNs  atomic.Int64
)

func GetRemoteLiveStats() RemoteLiveStats {
	return RemoteLiveStats{
		StaleDrops:            remoteLiveStaleDrops.Load(),
		SettledDrops:          remoteLiveSettledDrops.Load(),
		TurnSwitchResets:      remoteLiveTurnSwitchResets.Load(),
		ReplayCount:           remoteLiveReplayCount.Load(),
		TotalReplayDurationNs: remoteLiveReplayDurNs.Load(),
		LastReplayDurationNs:  remoteLiveLastReplayDurNs.Load(),
	}
}

func ResetRemoteLiveStats() {
	remoteLiveStaleDrops.Store(0)
	remoteLiveSettledDrops.Store(0)
	remoteLiveTurnSwitchResets.Store(0)
	remoteLiveReplayCount.Store(0)
	remoteLiveReplayDurNs.Store(0)
	remoteLiveLastReplayDurNs.Store(0)
}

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

type remoteLiveSettledMark struct {
	originHost      string
	sessionID       string
	turn            int
	turnID          string
	lastUpdatedAtMs int64
	expiresAt       time.Time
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
		return append(buf[:0], truncateTailUTF8(chunk, maxBytes)...)
	}
	if overflow := len(buf) + len(chunk) - maxBytes; overflow > 0 {
		for overflow < len(buf) && !utf8.RuneStart(buf[overflow]) {
			overflow++
		}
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
		e.textBuf = append(e.textBuf[:0], truncateTailUTF8(chunk, liveTextMaxBytes)...)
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
	if len(chunk) >= liveProseMaxBytes {
		e.interimBuf = append(e.interimBuf[:0], truncateTailUTF8(chunk, liveProseMaxBytes)...)
		e.interimDirty = true
		return
	}
	if !e.interimDirty && e.state.LiveTurn.InterimText != "" {
		e.interimBuf = append(e.interimBuf[:0], e.state.LiveTurn.InterimText...)
	}
	e.interimBuf = appendCappedBytes(e.interimBuf, chunk, liveProseMaxBytes)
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

func (e *remoteLiveBotEntry) currentTextUTF16Len() int {
	if e.textDirty {
		return utf16LenBytes(e.textBuf)
	}
	if e.state.LiveTurn == nil {
		return 0
	}
	return utf16Len(e.state.LiveTurn.Text)
}

func (e *remoteLiveBotEntry) currentInterimUTF16Len() int {
	if e.interimDirty {
		return utf16LenBytes(e.interimBuf)
	}
	if e.state.LiveTurn == nil {
		return 0
	}
	return utf16Len(e.state.LiveTurn.InterimText)
}

func (e *remoteLiveTaskEntry) appendLiveText(chunk string) {
	if chunk == "" {
		return
	}
	if len(chunk) >= liveTextMaxBytes {
		e.liveTextBuf = append(e.liveTextBuf[:0], truncateTailUTF8(chunk, liveTextMaxBytes)...)
		e.liveTextDirty = true
		return
	}
	if !e.liveTextDirty && e.task.LiveText != "" {
		e.liveTextBuf = append(e.liveTextBuf[:0], e.task.LiveText...)
	}
	e.liveTextBuf = appendCappedBytes(e.liveTextBuf, chunk, liveTextMaxBytes)
	e.liveTextDirty = true
}

type remotePendingEntry[T any] struct {
	items     []T
	expiresAt time.Time
}

type remotePendingSpec[T any] struct {
	normalize  func(origin string, item T) (T, bool)
	itemEqual  func(a, b T) bool
	matchKey   func(item T, key string) bool
	itemOrigin func(item T) string
	itemID     func(item T) string
	itemBotID  func(item T) string
	createdAt  func(item T) string
	removeAll  bool
}

// remotePendingStore consolidates cross-node ephemeral pending collections
// (secrets, questions, approvals, takeovers) with origin-scoped TTL expiry,
// deduplicated merge, key lookup, and removal. Caller holds Hub.remoteLiveMu.
type remotePendingStore[T any] struct {
	byOrigin map[string]*remotePendingEntry[T]
}

func (s *remotePendingStore[T]) lenLocked() int {
	return len(s.byOrigin)
}

func (s *remotePendingStore[T]) applyLocked(origin string, items []T, now time.Time, ttl time.Duration, spec remotePendingSpec[T]) bool {
	clean := make([]T, 0, len(items))
	for _, it := range items {
		if norm, ok := spec.normalize(origin, it); ok {
			clean = append(clean, norm)
		}
	}
	if len(clean) == 0 {
		if _, existed := s.byOrigin[origin]; existed {
			delete(s.byOrigin, origin)
			return true
		}
		return false
	}
	if s.byOrigin == nil {
		s.byOrigin = make(map[string]*remotePendingEntry[T])
	}
	prev := s.byOrigin[origin]
	changed := prev == nil || !pendingListsEquivalent(prev.items, clean, spec.itemEqual)
	s.byOrigin[origin] = &remotePendingEntry[T]{
		items:     clean,
		expiresAt: now.Add(ttl),
	}
	return changed
}

func pendingListsEquivalent[T any](a, b []T, eq func(a, b T) bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !eq(a[i], b[i]) {
			return false
		}
	}
	return true
}

func (s *remotePendingStore[T]) lookupOriginLocked(key string, now time.Time, spec remotePendingSpec[T]) (string, bool) {
	for origin, entry := range s.byOrigin {
		if entry == nil || now.After(entry.expiresAt) {
			continue
		}
		for _, it := range entry.items {
			if spec.matchKey(it, key) {
				if spec.itemOrigin != nil {
					if oh := strings.TrimSpace(spec.itemOrigin(it)); oh != "" {
						return oh, true
					}
				}
				return origin, true
			}
		}
	}
	return "", false
}

func (s *remotePendingStore[T]) removeLocked(key string, spec remotePendingSpec[T]) bool {
	removed := false
	for origin, entry := range s.byOrigin {
		if entry == nil {
			continue
		}
		if !spec.removeAll {
			idx := -1
			for i, it := range entry.items {
				if spec.matchKey(it, key) {
					idx = i
					break
				}
			}
			if idx < 0 {
				continue
			}
			removed = true
			if len(entry.items) == 1 {
				delete(s.byOrigin, origin)
			} else {
				next := make([]T, 0, len(entry.items)-1)
				next = append(next, entry.items[:idx]...)
				next = append(next, entry.items[idx+1:]...)
				entry.items = next
			}
			return true
		}
		next := make([]T, 0, len(entry.items))
		originRemoved := false
		for _, it := range entry.items {
			if spec.matchKey(it, key) {
				originRemoved = true
				removed = true
				continue
			}
			next = append(next, it)
		}
		if originRemoved {
			if len(next) == 0 {
				delete(s.byOrigin, origin)
			} else {
				entry.items = next
			}
		}
	}
	return removed
}

func (s *remotePendingStore[T]) reapExpiredLocked(now time.Time) (int, bool) {
	reaped := 0
	for origin, entry := range s.byOrigin {
		if entry == nil || now.After(entry.expiresAt) {
			delete(s.byOrigin, origin)
			reaped++
		}
	}
	return reaped, reaped > 0
}

func (s *remotePendingStore[T]) clearOriginLocked(targetOrigin string) bool {
	if len(s.byOrigin) == 0 {
		return false
	}
	cleared := false
	for origin := range s.byOrigin {
		if strings.EqualFold(strings.TrimSpace(origin), strings.TrimSpace(targetOrigin)) {
			delete(s.byOrigin, origin)
			cleared = true
		}
	}
	return cleared
}

func (s *remotePendingStore[T]) mergeLocked(localItems []T, botID string, now time.Time, spec remotePendingSpec[T]) ([]T, bool) {
	if len(s.byOrigin) == 0 {
		if localItems == nil {
			return []T{}, false
		}
		return localItems, false
	}
	seen := make(map[string]bool, len(localItems))
	merged := make([]T, 0, len(localItems))
	for _, it := range localItems {
		if id := spec.itemID(it); id != "" {
			seen[id] = true
		}
		merged = append(merged, it)
	}
	added := false
	for _, entry := range s.byOrigin {
		if entry == nil || now.After(entry.expiresAt) {
			continue
		}
		for _, it := range entry.items {
			if botID != "" && spec.itemBotID != nil && spec.itemBotID(it) != botID {
				continue
			}
			id := spec.itemID(it)
			if id != "" && seen[id] {
				continue
			}
			if id != "" {
				seen[id] = true
			}
			merged = append(merged, it)
			added = true
		}
	}
	return merged, added
}

func (s *remotePendingStore[T]) hasAnyLocked() bool {
	return len(s.byOrigin) > 0
}

func (s *remotePendingStore[T]) countLocked(localCount int, localIDs map[string]struct{}, now time.Time, spec remotePendingSpec[T]) int {
	if len(s.byOrigin) == 0 {
		return localCount
	}
	var seen map[string]struct{}
	count := localCount
	for _, entry := range s.byOrigin {
		if entry == nil || now.After(entry.expiresAt) {
			continue
		}
		for _, it := range entry.items {
			id := spec.itemID(it)
			if id != "" {
				if seen == nil {
					seen = make(map[string]struct{}, len(localIDs)+len(entry.items))
					for lid := range localIDs {
						seen[lid] = struct{}{}
					}
				}
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}
			}
			count++
		}
	}
	return count
}

func (h *Hub) hasRemotePendingApprovals() bool {
	if h == nil {
		return false
	}
	h.remoteLiveMu.RLock()
	has := h.remoteLiveApprovals.hasAnyLocked()
	h.remoteLiveMu.RUnlock()
	return has
}

func (h *Hub) hasRemotePendingQuestions() bool {
	if h == nil {
		return false
	}
	h.remoteLiveMu.RLock()
	has := h.remoteLiveQuestions.hasAnyLocked()
	h.remoteLiveMu.RUnlock()
	return has
}

func (h *Hub) hasRemotePendingSecrets() bool {
	if h == nil {
		return false
	}
	h.remoteLiveMu.RLock()
	has := h.remoteLiveSecrets.hasAnyLocked()
	h.remoteLiveMu.RUnlock()
	return has
}

func (h *Hub) countTakeovers() int {
	if h == nil {
		return 0
	}
	var localItems []desktop.TakeoverRequest
	if h.desktop != nil {
		localItems = h.desktop.ListTakeovers()
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	if !h.remoteLiveTakeovers.hasAnyLocked() {
		h.remoteLiveMu.RUnlock()
		return len(localItems)
	}
	spec := h.takeoverPendingSpecForHub()
	var localIDs map[string]struct{}
	if len(localItems) > 0 {
		localIDs = make(map[string]struct{}, len(localItems))
		for _, it := range localItems {
			if id := spec.itemID(it); id != "" {
				localIDs[id] = struct{}{}
			}
		}
	}
	n := h.remoteLiveTakeovers.countLocked(len(localItems), localIDs, now, spec)
	h.remoteLiveMu.RUnlock()
	return n
}

func sortPendingMerged[T any](merged []T, spec remotePendingSpec[T]) {
	if len(merged) <= 1 {
		return
	}
	sort.Slice(merged, func(i, j int) bool {
		ci, cj := spec.createdAt(merged[i]), spec.createdAt(merged[j])
		if ci != cj {
			return ci < cj
		}
		return spec.itemID(merged[i]) < spec.itemID(merged[j])
	})
}

var (
	secretPendingSpec = remotePendingSpec[PendingSecretRequest]{
		normalize: func(origin string, it PendingSecretRequest) (PendingSecretRequest, bool) {
			if strings.TrimSpace(it.ID) == "" || strings.TrimSpace(it.BotID) == "" {
				return it, false
			}
			if strings.TrimSpace(it.OriginHost) == "" {
				it.OriginHost = origin
			}
			return it, true
		},
		itemEqual: func(a, b PendingSecretRequest) bool {
			return a.ID == b.ID && a.BotID == b.BotID && a.Label == b.Label &&
				a.ExpiresAt == b.ExpiresAt && a.OriginHost == b.OriginHost &&
				len(a.ProviderMatches) == len(b.ProviderMatches)
		},
		matchKey:   func(it PendingSecretRequest, key string) bool { return it.ID == key },
		itemOrigin: func(it PendingSecretRequest) string { return it.OriginHost },
		itemID:     func(it PendingSecretRequest) string { return it.ID },
		itemBotID:  func(it PendingSecretRequest) string { return it.BotID },
		createdAt:  func(it PendingSecretRequest) string { return it.CreatedAt },
	}
	questionPendingSpec = remotePendingSpec[PendingQuestion]{
		normalize: func(_ string, it PendingQuestion) (PendingQuestion, bool) {
			return it, strings.TrimSpace(it.ID) != "" && strings.TrimSpace(it.BotID) != ""
		},
		itemEqual: func(a, b PendingQuestion) bool {
			return a.ID == b.ID && a.BotID == b.BotID && a.TaskID == b.TaskID &&
				a.Title == b.Title && len(a.Fields) == len(b.Fields)
		},
		matchKey:  func(it PendingQuestion, key string) bool { return it.ID == key },
		itemID:    func(it PendingQuestion) string { return it.ID },
		itemBotID: func(it PendingQuestion) string { return it.BotID },
		createdAt: func(it PendingQuestion) string { return it.CreatedAt },
	}
	approvalPendingSpec = remotePendingSpec[PendingApproval]{
		normalize: func(_ string, it PendingApproval) (PendingApproval, bool) {
			return it, strings.TrimSpace(it.ID) != "" && strings.TrimSpace(it.BotID) != ""
		},
		itemEqual: func(a, b PendingApproval) bool {
			return a.ID == b.ID && a.BotID == b.BotID && a.TaskID == b.TaskID &&
				a.ToolName == b.ToolName && a.Title == b.Title && len(a.Options) == len(b.Options)
		},
		matchKey:  func(it PendingApproval, key string) bool { return it.ID == key },
		itemID:    func(it PendingApproval) string { return it.ID },
		itemBotID: func(it PendingApproval) string { return it.BotID },
		createdAt: func(it PendingApproval) string { return it.CreatedAt },
	}
	takeoverPendingSpec = remotePendingSpec[desktop.TakeoverRequest]{
		normalize: func(origin string, it desktop.TakeoverRequest) (desktop.TakeoverRequest, bool) {
			return normalizeRemoteTakeoverItem(nil, origin, it)
		},
		itemEqual: func(a, b desktop.TakeoverRequest) bool {
			return a.ID == b.ID && a.BotID == b.BotID && a.Target == b.Target &&
				a.TargetName == b.TargetName && a.DeviceID == b.DeviceID &&
				a.OriginHostID == b.OriginHostID &&
				a.Reason == b.Reason && a.TaskID == b.TaskID
		},
		matchKey: func(it desktop.TakeoverRequest, key string) bool {
			return it.ID == key || (it.TaskID != "" && it.TaskID == key) || (it.BotID != "" && it.BotID == key)
		},
		itemOrigin: func(it desktop.TakeoverRequest) string { return it.OriginHostID },
		itemID:     func(it desktop.TakeoverRequest) string { return it.ID },
		createdAt:  func(it desktop.TakeoverRequest) string { return it.CreatedAt },
		removeAll:  true,
	}
)

func normalizeRemoteTakeoverItem(h *Hub, origin string, it desktop.TakeoverRequest) (desktop.TakeoverRequest, bool) {
	if strings.TrimSpace(it.ID) == "" && strings.TrimSpace(it.BotID) == "" {
		return it, false
	}
	origin = strings.TrimSpace(origin)
	it.OriginHostID = cmp.Or(strings.TrimSpace(it.OriginHostID), origin)
	rawTarget := strings.TrimSpace(it.Target)
	if origin != "" {
		spec := desktop.ParseTarget(rawTarget)
		if rawTarget == "" || strings.EqualFold(rawTarget, "local") {
			it.Target = "host:" + origin
		} else if spec.Kind == desktop.TargetKindLocal && spec.IsVirtualSlot() {
			it.Target = "host:" + origin + ":virtual:" + spec.VirtualSlot
		}
	}
	rawDev := strings.TrimSpace(it.DeviceID)
	if rawDev == "" || strings.EqualFold(rawDev, "local") || desktop.ParseTarget(rawDev).Kind == desktop.TargetKindLocal {
		if strings.TrimSpace(it.Target) != "" {
			it.DeviceID = it.Target
		} else if origin != "" {
			it.DeviceID = "host:" + origin
		}
	}
	tn := strings.TrimSpace(it.TargetName)
	if tn == "" || strings.EqualFold(tn, "local") {
		if h != nil {
			it.TargetName = h.ResolveDesktopTargetDisplayName(it.Target, it.DeviceID)
		} else if origin != "" {
			spec := desktop.ParseTarget(it.Target)
			it.TargetName = formatVirtualTargetName(origin, spec.VirtualSlot)
		}
	}
	return it, true
}

func (h *Hub) takeoverPendingSpecForHub() remotePendingSpec[desktop.TakeoverRequest] {
	spec := takeoverPendingSpec
	spec.normalize = func(origin string, it desktop.TakeoverRequest) (desktop.TakeoverRequest, bool) {
		return normalizeRemoteTakeoverItem(h, origin, it)
	}
	return spec
}

func IsCrossNodeLiveEvent(eventType string) bool {
	switch eventType {
	case "bot_status",
		"message",
		"message_updated",
		"tool_use",
		"turn_chunk",
		"turn_plan",
		"turn_retry",
		"live_usage",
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
		"wakeup_stopped",
		"composer_prediction":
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
	delete(h.remoteLiveSettled, botID)
	h.remoteLiveBotCount.Store(int32(len(h.remoteLiveBots)))
	h.remoteLiveMu.Unlock()
}

func isStaleAfterRemoteLiveSettled(mark remoteLiveSettledMark, incoming RemoteBotLiveState) bool {
	if mark.originHost != "" && incoming.OriginHost != "" && !strings.EqualFold(mark.originHost, incoming.OriginHost) {
		return false
	}
	if incoming.Compacting || incoming.Queued > 0 || incoming.QueueHeld {
		return false
	}
	if lt := incoming.LiveTurn; lt != nil {
		if mark.turnID != "" && lt.TurnID != "" && lt.TurnID == mark.turnID {
			return true
		}
		if mark.sessionID != "" && lt.SessionID != "" && lt.SessionID != mark.sessionID {
			return false
		}
		if mark.turn > 0 && lt.Turn > 0 {
			return lt.Turn <= mark.turn
		}
		return mark.lastUpdatedAtMs > 0 && incoming.UpdatedAt > 0 && incoming.UpdatedAt <= mark.lastUpdatedAtMs
	}
	if incoming.Session != nil {
		if mark.sessionID != "" && incoming.Session.ID != "" && incoming.Session.ID != mark.sessionID {
			return false
		}
		if mark.turn > 0 && incoming.Session.TurnCount > mark.turn {
			return false
		}
		if mark.sessionID != "" && incoming.Session.ID == mark.sessionID && mark.turn > 0 && incoming.Session.TurnCount <= mark.turn {
			return true
		}
	}
	return mark.lastUpdatedAtMs > 0 && incoming.UpdatedAt > 0 && incoming.UpdatedAt <= mark.lastUpdatedAtMs
}

func (h *Hub) isRemoteTurnSettledLocked(botID, origin, turnID, sessionID string, turn int, now time.Time) bool {
	mark, ok := h.remoteLiveSettled[botID]
	if !ok {
		return false
	}
	if now.After(mark.expiresAt) {
		delete(h.remoteLiveSettled, botID)
		return false
	}
	if mark.originHost != "" && origin != "" && !strings.EqualFold(mark.originHost, origin) {
		delete(h.remoteLiveSettled, botID)
		return false
	}
	if mark.turnID != "" && turnID != "" && turnID == mark.turnID {
		return true
	}
	if mark.sessionID != "" && sessionID != "" && sessionID != mark.sessionID {
		delete(h.remoteLiveSettled, botID)
		return false
	}
	if mark.turn > 0 && turn > 0 {
		if turn <= mark.turn {
			return true
		}
		delete(h.remoteLiveSettled, botID)
		return false
	}
	return false
}

func remoteLiveMatchesSyncedAssistant(st RemoteBotLiveState, msg state.ChatMessage) bool {
	if msg.Role != "assistant" {
		return false
	}
	entryOrigin := strings.TrimSpace(st.OriginHost)
	msgOrigin := strings.TrimSpace(msg.OriginHost)
	if entryOrigin != "" && msgOrigin != "" && !strings.EqualFold(entryOrigin, msgOrigin) {
		return false
	}
	if lt := st.LiveTurn; lt != nil {
		if lt.SessionID != "" && msg.SessionID != "" && lt.SessionID != msg.SessionID {
			return false
		}
		if lt.Turn > 0 && msg.Turn > 0 {
			if msg.Turn < lt.Turn {
				return false
			}
			if msg.Turn > lt.Turn {
				return true
			}
		}
		if lt.StartedAt > 0 && strings.TrimSpace(msg.CreatedAt) != "" {
			if ts, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(msg.CreatedAt)); err == nil {
				if ts.UnixMilli()+1000 < lt.StartedAt {
					return false
				}
			}
		}
		return true
	}
	if !st.Busy || st.Compacting || st.Queued > 0 || st.QueueHeld {
		return false
	}
	if st.Session != nil && st.Session.ID != "" && msg.SessionID != "" && st.Session.ID != msg.SessionID {
		return false
	}
	return true
}

// ClearRemoteLiveBotForSyncedMessage clears a matching remoteLiveBots entry when
// a cross-node synced terminal assistant message lands locally, and broadcasts an
// updated idle bot_status immediately instead of waiting for the 15s live TTL.
func (h *Hub) ClearRemoteLiveBotForSyncedMessage(msg state.ChatMessage) bool {
	if h == nil || msg.Role != "assistant" {
		return false
	}
	botID := strings.TrimSpace(msg.BotID)
	if botID == "" {
		return false
	}
	now := h.now()
	cleared := false
	h.remoteLiveMu.Lock()
	entry := h.remoteLiveBots[botID]
	if entry != nil && remoteLiveMatchesSyncedAssistant(entry.state, msg) {
		if !entry.state.Compacting && entry.state.Queued == 0 && !entry.state.QueueHeld {
			mark := remoteLiveSettledMark{
				originHost:      cmp.Or(strings.TrimSpace(entry.state.OriginHost), strings.TrimSpace(msg.OriginHost)),
				sessionID:       strings.TrimSpace(msg.SessionID),
				turn:            msg.Turn,
				lastUpdatedAtMs: entry.state.UpdatedAt,
				expiresAt:       now.Add(remoteBotLiveTTL),
			}
			if lt := entry.state.LiveTurn; lt != nil {
				mark.turnID = strings.TrimSpace(lt.TurnID)
				if mark.sessionID == "" {
					mark.sessionID = strings.TrimSpace(lt.SessionID)
				}
				if mark.turn <= 0 {
					mark.turn = lt.Turn
				}
			}
			if h.remoteLiveSettled == nil {
				h.remoteLiveSettled = make(map[string]remoteLiveSettledMark)
			}
			h.remoteLiveSettled[botID] = mark
			delete(h.remoteLiveBots, botID)
			h.remoteLiveBotCount.Store(int32(len(h.remoteLiveBots)))
		} else {
			entry.state.LiveTurn = nil
			entry.resetLiveTextBuffers()
			entry.state.Busy = false
		}
		cleared = true
	} else if entry == nil && strings.TrimSpace(msg.OriginHost) != "" && (strings.TrimSpace(msg.SessionID) != "" || msg.Turn > 0) {
		if h.remoteLiveSettled == nil {
			h.remoteLiveSettled = make(map[string]remoteLiveSettledMark)
		}
		prev, hasPrev := h.remoteLiveSettled[botID]
		if !hasPrev || now.After(prev.expiresAt) || prev.sessionID != strings.TrimSpace(msg.SessionID) || msg.Turn >= prev.turn {
			h.remoteLiveSettled[botID] = remoteLiveSettledMark{
				originHost: strings.TrimSpace(msg.OriginHost),
				sessionID:  strings.TrimSpace(msg.SessionID),
				turn:       msg.Turn,
				expiresAt:  now.Add(remoteBotLiveTTL),
			}
		}
	}
	h.remoteLiveMu.Unlock()
	if cleared && !h.isLocalBotActive(botID) {
		if st, err := h.statusOne(botID); err == nil {
			h.BroadcastLocalSSE("bot_status", botID, st)
		}
	}
	return cleared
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
		la.InterimOrder != lb.InterimOrder ||
		la.InterimKind != lb.InterimKind ||
		la.InterimText != lb.InterimText ||
		!intPtrEqual(la.TextOffset, lb.TextOffset) ||
		!intPtrEqual(la.InterimOffset, lb.InterimOffset) ||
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
	if (la.Retry == nil) != (lb.Retry == nil) {
		return false
	}
	if la.Retry != nil && *la.Retry != *lb.Retry {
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
		if mark, ok := h.remoteLiveSettled[botID]; ok {
			if now.After(mark.expiresAt) {
				delete(h.remoteLiveSettled, botID)
			} else if isStaleAfterRemoteLiveSettled(mark, incoming) {
				h.remoteLiveMu.Unlock()
				return
			} else {
				delete(h.remoteLiveSettled, botID)
			}
		}
		if cur != nil && strings.EqualFold(cur.state.OriginHost, origin) && cur.state.IsActive() && incoming.UpdatedAt < cur.state.UpdatedAt {
			cur.expiresAt = now.Add(remoteBotLiveTTL)
			h.remoteLiveMu.Unlock()
			return
		}
		next := incoming.Clone()
		if cur != nil && strings.EqualFold(cur.state.OriginHost, origin) && cur.state.LiveTurn != nil {
			if next.LiveTurn != nil {
				if isStaleRemoteLiveTurnEvent(cur.state.LiveTurn, next.LiveTurn.TurnID, next.LiveTurn.SessionID, next.LiveTurn.Turn) {
					remoteLiveStaleDrops.Add(1)
					cur.expiresAt = now.Add(remoteBotLiveTTL)
					h.remoteLiveMu.Unlock()
					return
				}
				cur.materializeText()
				if cur.state.LiveTurn.TurnID != "" &&
					cur.state.LiveTurn.TurnID == next.LiveTurn.TurnID &&
					!isDifferentRemoteLiveTurn(cur.state.LiveTurn, next.LiveTurn.TurnID, next.LiveTurn.SessionID, next.LiveTurn.Turn, next.LiveTurn.AfterMessageID) {
					next.LiveTurn.MergeMonotonicFrom(cur.state.LiveTurn)
				}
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

	if incoming.IsActive() {
		h.clearLocalComposerPredictionForRemoteBusy(botID)
	}

	if shouldBroadcast {
		if st, err := h.statusOne(botID); err == nil {
			h.BroadcastLocalSSE("bot_status", botID, st)
		}
	}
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

	var localActiveTasks map[string]bool
	for _, task := range activeTasks {
		if task.ID != "" && isActiveTaskStatus(task.Status) && h.lookupTaskRun(task.ID) != nil {
			if localActiveTasks == nil {
				localActiveTasks = make(map[string]bool)
			}
			localActiveTasks[task.ID] = true
		}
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
	var tasksToPersist []state.BotTask
	for _, task := range activeTasks {
		if task.ID == "" || !isActiveTaskStatus(task.Status) || localActiveTasks[task.ID] {
			continue
		}
		seenTasks[task.ID] = true
		if strings.TrimSpace(task.OriginHost) == "" {
			task.OriginHost = origin
		}
		h.remoteLiveTasks[task.ID] = &remoteLiveTaskEntry{
			originHost: origin,
			task:       task,
			expiresAt:  now.Add(remoteTaskLiveTTL),
		}
		tasksToPersist = append(tasksToPersist, task)
	}
	for taskID, entry := range h.remoteLiveTasks {
		if entry != nil && strings.EqualFold(entry.originHost, origin) && !seenTasks[taskID] {
			delete(h.remoteLiveTasks, taskID)
		}
	}
	h.remoteLiveMu.Unlock()

	if h.store != nil {
		for _, tk := range tasksToPersist {
			prev, hadPrev, _ := h.store.GetBotTask(tk.ID)
			if changed, uErr := h.store.UpsertSyncedBotTask(tk); uErr == nil && changed {
				if fresh, ok, gErr := h.store.GetBotTask(tk.ID); gErr == nil && ok {
					tk = fresh
				}
				h.reconcileSyncedTaskStallCards(prev, hadPrev, tk)
			}
		}
	}

	for _, botID := range clearedBots {
		if st, err := h.statusOne(botID); err == nil {
			h.BroadcastLocalSSE("bot_status", botID, st)
		}
	}
}

type frozenRemoteBotTurn struct {
	botID     string
	sessionID string
	turn      int
	turnID    string
	text      string
	tools     []string
}

func extractFrozenRemoteBotTurnLocked(botID string, entry *remoteLiveBotEntry) (frozenRemoteBotTurn, bool) {
	if entry == nil || entry.state.LiveTurn == nil {
		return frozenRemoteBotTurn{}, false
	}
	snap := entry.snapshotState()
	lt := snap.LiveTurn
	if lt == nil {
		return frozenRemoteBotTurn{}, false
	}
	var parts []string
	for _, seg := range lt.Segments {
		if strings.EqualFold(strings.TrimSpace(seg.Kind), "thought") {
			continue
		}
		if t := strings.TrimSpace(seg.Text); t != "" {
			parts = append(parts, t)
		}
	}
	if !strings.EqualFold(strings.TrimSpace(lt.InterimKind), "thought") {
		if it := strings.TrimSpace(lt.InterimText); it != "" {
			if len(parts) == 0 || parts[len(parts)-1] != it {
				parts = append(parts, it)
			}
		}
	}
	text := strings.TrimSpace(strings.Join(parts, "\n\n"))
	if text == "" {
		text = strings.TrimSpace(lt.Text)
	}
	if text == "" {
		return frozenRemoteBotTurn{}, false
	}
	var tools []string
	if len(lt.Tools) > 0 {
		tools = append([]string(nil), lt.Tools...)
	}
	return frozenRemoteBotTurn{
		botID:     botID,
		sessionID: strings.TrimSpace(lt.SessionID),
		turn:      lt.Turn,
		turnID:    strings.TrimSpace(lt.TurnID),
		text:      text,
		tools:     tools,
	}, true
}

func (h *Hub) freezeInterruptedStreamMessage(botID, sessionID string, turn int, text string, tools []string, reason, clientMsgID string) (state.ChatMessage, bool) {
	if h == nil || h.isClosed() {
		return state.ChatMessage{}, false
	}
	body := strings.TrimSpace(text)
	if body == "" || IsNoReplyMarker(body) {
		return state.ChatMessage{}, false
	}
	if strings.TrimSpace(sessionID) == "" && h.store != nil {
		if rec, ok := h.store.Get(botID); ok {
			sessionID = rec.ID
			if turn <= 0 {
				turn = rec.TurnCount
			}
		}
	}
	reason = cmp.Or(strings.TrimSpace(reason), "stream_interrupted")
	saved := h.appendMessage(state.ChatMessage{
		BotID:             botID,
		SessionID:         sessionID,
		Turn:              turn,
		Role:              "assistant",
		From:              "bot:" + botID,
		Text:              body,
		Tools:             tools,
		ClientMsgID:       strings.TrimSpace(clientMsgID),
		Interrupted:       true,
		InterruptedReason: reason,
	})
	return saved, saved.ID != ""
}

func (h *Hub) ClearRemoteLiveHost(originHost string) ([]string, []string) {
	clearedBots, clearedTasks, _ := h.clearRemoteLiveHostWithTaskText(originHost)
	return clearedBots, clearedTasks
}

func (h *Hub) clearRemoteLiveHostWithTaskText(originHost string) ([]string, []string, map[string]string) {
	if h == nil {
		return nil, nil, nil
	}
	origin := strings.TrimSpace(originHost)
	if origin == "" || strings.EqualFold(origin, h.HostID()) {
		return nil, nil, nil
	}
	var clearedBots []string
	var clearedTasks []string
	var frozenBots []frozenRemoteBotTurn
	var frozenTaskText map[string]string
	h.remoteLiveMu.Lock()
	for botID, entry := range h.remoteLiveBots {
		if entry != nil && strings.EqualFold(entry.state.OriginHost, origin) {
			if frozen, ok := extractFrozenRemoteBotTurnLocked(botID, entry); ok {
				frozenBots = append(frozenBots, frozen)
			}
			delete(h.remoteLiveBots, botID)
			clearedBots = append(clearedBots, botID)
		}
	}
	h.remoteLiveBotCount.Store(int32(len(h.remoteLiveBots)))
	for botID, mark := range h.remoteLiveSettled {
		if strings.EqualFold(mark.originHost, origin) {
			delete(h.remoteLiveSettled, botID)
		}
	}
	for taskID, entry := range h.remoteLiveTasks {
		if entry != nil && strings.EqualFold(entry.originHost, origin) {
			liveTxt := entry.task.LiveText
			if entry.liveTextDirty {
				liveTxt = string(entry.liveTextBuf)
			}
			if trimmed := strings.TrimSpace(liveTxt); trimmed != "" {
				if frozenTaskText == nil {
					frozenTaskText = make(map[string]string)
				}
				frozenTaskText[taskID] = trimmed
			}
			delete(h.remoteLiveTasks, taskID)
			clearedTasks = append(clearedTasks, taskID)
		}
	}
	secretsChanged := h.remoteLiveSecrets.clearOriginLocked(origin)
	questionsChanged := h.remoteLiveQuestions.clearOriginLocked(origin)
	approvalsChanged := h.remoteLiveApprovals.clearOriginLocked(origin)
	takeoversChanged := h.remoteLiveTakeovers.clearOriginLocked(origin)
	h.remoteLiveMu.Unlock()

	// Persist frozen main-turn partial replies BEFORE emitting idle bot_status
	// so clients transition seamlessly from live streaming bubble to frozen message.
	for _, fb := range frozenBots {
		if h.isLocalBotActive(fb.botID) {
			continue
		}
		key := cmp.Or(fb.turnID, fb.sessionID+":"+strconv.Itoa(fb.turn))
		cid := "freeze:" + strings.ToLower(origin) + ":" + fb.botID + ":" + key
		h.freezeInterruptedStreamMessage(fb.botID, fb.sessionID, fb.turn, fb.text, fb.tools, "host_offline", cid)
	}

	for _, botID := range clearedBots {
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
	if h.push != nil {
		h.push.HandleRemoteHostOffline(origin, clearedBots, clearedTasks)
	}
	return clearedBots, clearedTasks, frozenTaskText
}

func (h *Hub) ReapExpiredRemoteLiveStates() int {
	if h == nil {
		return 0
	}
	now := h.now()
	var expiredBots []string
	var expiredTasks []string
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
	for botID, mark := range h.remoteLiveSettled {
		if now.After(mark.expiresAt) {
			delete(h.remoteLiveSettled, botID)
		}
	}
	for taskID, entry := range h.remoteLiveTasks {
		if entry == nil || now.After(entry.expiresAt) {
			delete(h.remoteLiveTasks, taskID)
			expiredTasks = append(expiredTasks, taskID)
			reaped++
		}
	}
	n, secretsChanged := h.remoteLiveSecrets.reapExpiredLocked(now)
	reaped += n
	n, questionsChanged := h.remoteLiveQuestions.reapExpiredLocked(now)
	reaped += n
	n, approvalsChanged := h.remoteLiveApprovals.reapExpiredLocked(now)
	reaped += n
	n, takeoversChanged := h.remoteLiveTakeovers.reapExpiredLocked(now)
	reaped += n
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
	if (len(expiredBots) > 0 || len(expiredTasks) > 0) && h.push != nil {
		h.push.HandleRemoteHostOffline("expired", expiredBots, expiredTasks)
	}
	return reaped
}

func (h *Hub) HasRemoteLiveStates() bool {
	if h == nil {
		return false
	}
	h.remoteLiveMu.RLock()
	n := len(h.remoteLiveBots) + len(h.remoteLiveTasks) +
		h.remoteLiveSecrets.lenLocked() +
		h.remoteLiveQuestions.lenLocked() +
		h.remoteLiveApprovals.lenLocked() +
		h.remoteLiveTakeovers.lenLocked()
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
	replayStart := time.Now()
	defer func() {
		d := time.Since(replayStart).Nanoseconds()
		remoteLiveReplayCount.Add(1)
		remoteLiveReplayDurNs.Add(d)
		remoteLiveLastReplayDurNs.Store(d)
	}()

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

	case "turn_retry":
		h.applyRemoteTurnRetry(origin, botID, rawPayload)

	case "live_usage":
		h.applyRemoteLiveUsage(origin, botID, rawPayload)

	case "turn_steered":
		h.applyRemoteTurnSteered(origin, botID, rawPayload)

	case "composer_prediction":
		var pred ComposerPrediction
		if err := json.Unmarshal(rawPayload, &pred); err != nil {
			return
		}
		bid := strings.TrimSpace(pred.BotID)
		if bid == "" {
			bid = strings.TrimSpace(botID)
		}
		if bid == "" {
			return
		}
		nowTS := h.now().UTC().Format(state.FixedWidthUTCFormat)
		updatedAt := pred.CreatedAt
		if strings.TrimSpace(updatedAt) == "" {
			updatedAt = nowTS
		}
		h.ApplyRemoteComposerPrediction(origin, state.ComposerPredictionRecord{
			BotID:      bid,
			SessionID:  pred.SessionID,
			MessageID:  pred.MessageID,
			Text:       pred.Text,
			Epoch:      pred.Epoch,
			CreatedAt:  pred.CreatedAt,
			UpdatedAt:  updatedAt,
			OriginHost: origin,
		})

	case "task_created", "task_updated", "task_completed":
		var task state.BotTask
		if err := json.Unmarshal(rawPayload, &task); err != nil {
			return
		}
		if task.ID != "" && h.lookupTaskRun(task.ID) != nil {
			return
		}
		bid := strings.TrimSpace(botID)
		if bid == "" {
			bid = strings.TrimSpace(task.BotID)
		}
		if task.ID != "" {
			if strings.TrimSpace(task.OriginHost) == "" {
				task.OriginHost = origin
			}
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
			if h.store != nil && strings.TrimSpace(task.BotID) != "" {
				prev, hadPrev, _ := h.store.GetBotTask(task.ID)
				if changed, uErr := h.store.UpsertSyncedBotTask(task); uErr == nil && changed {
					freshTask := task
					if fresh, ok, gErr := h.store.GetBotTask(task.ID); gErr == nil && ok {
						freshTask = fresh
					}
					h.reconcileSyncedTaskStallCards(prev, hadPrev, freshTask)
					if state.IsTaskTerminalStatus(freshTask.Status) || freshTask.Status == state.TaskStatusPausedOffline {
						h.notifyTaskWaiters(freshTask.ID)
					}
					if state.IsTaskTerminalStatus(freshTask.Status) {
						h.onTaskSettled(freshTask)
					}
				}
			}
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
		if meta.TaskID != "" && h.lookupTaskRun(meta.TaskID) != nil {
			return
		}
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
		applyRemotePendingPayload(h, origin, rawPayload, "secret_requests", h.ApplyRemoteSecrets)

	case "questions":
		applyRemotePendingPayload(h, origin, rawPayload, "", h.ApplyRemoteQuestions)

	case "approvals":
		applyRemotePendingPayload(h, origin, rawPayload, "", h.ApplyRemoteApprovals)

	case "takeover":
		applyRemotePendingPayload(h, origin, rawPayload, "", h.ApplyRemoteTakeovers)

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

func applyRemotePendingPayload[T any](h *Hub, origin string, rawPayload json.RawMessage, logKind string, applyFn func(string, []T)) {
	var p struct {
		Items []T `json:"items"`
	}
	if err := json.Unmarshal(rawPayload, &p); err != nil {
		if logKind != "" {
			log.Printf("[remote-live] invalid %s payload from origin=%s: %v", logKind, origin, err)
		}
		return
	}
	applyFn(origin, p.Items)
}

func applyRemotePending[T any](h *Hub, store *remotePendingStore[T], spec remotePendingSpec[T], originHost string, items []T, broadcast func()) {
	if h == nil {
		return
	}
	origin := strings.TrimSpace(originHost)
	if origin == "" || strings.EqualFold(origin, h.HostID()) {
		return
	}
	now := h.now()
	h.remoteLiveMu.Lock()
	changed := store.applyLocked(origin, items, now, remoteSecretLiveTTL, spec)
	h.remoteLiveMu.Unlock()
	if changed {
		broadcast()
	}
}

func lookupRemotePendingOrigin[T any](h *Hub, store *remotePendingStore[T], spec remotePendingSpec[T], key string) (string, bool) {
	if h == nil {
		return "", false
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", false
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	origin, ok := store.lookupOriginLocked(key, now, spec)
	h.remoteLiveMu.RUnlock()
	return origin, ok
}

func removeRemotePending[T any](h *Hub, store *remotePendingStore[T], spec remotePendingSpec[T], key string, broadcast func()) bool {
	if h == nil {
		return false
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return false
	}
	h.remoteLiveMu.Lock()
	removed := store.removeLocked(key, spec)
	h.remoteLiveMu.Unlock()
	if removed {
		broadcast()
	}
	return removed
}

func mergeRemotePending[T any](h *Hub, store *remotePendingStore[T], spec remotePendingSpec[T], localItems []T, botID string) []T {
	if h == nil {
		if localItems == nil {
			return []T{}
		}
		return localItems
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	merged, added := store.mergeLocked(localItems, botID, now, spec)
	h.remoteLiveMu.RUnlock()
	if added {
		sortPendingMerged(merged, spec)
	}
	return merged
}

func (h *Hub) ApplyRemoteSecrets(originHost string, items []PendingSecretRequest) {
	applyRemotePending(h, &h.remoteLiveSecrets, secretPendingSpec, originHost, items, h.broadcastMergedSecretsLocal)
	for _, it := range items {
		if bid := strings.TrimSpace(it.BotID); bid != "" {
			h.clearLocalComposerPredictionForRemoteBusy(bid)
		}
	}
}

func (h *Hub) LookupRemoteSecretOrigin(secretID string) (string, bool) {
	return lookupRemotePendingOrigin(h, &h.remoteLiveSecrets, secretPendingSpec, secretID)
}

func (h *Hub) RemoveRemoteSecret(secretID string) bool {
	return removeRemotePending(h, &h.remoteLiveSecrets, secretPendingSpec, secretID, h.broadcastMergedSecretsLocal)
}

func (h *Hub) mergeRemoteSecrets(localItems []PendingSecretRequest, botID string) []PendingSecretRequest {
	return mergeRemotePending(h, &h.remoteLiveSecrets, secretPendingSpec, localItems, botID)
}

func (h *Hub) broadcastMergedSecretsLocal() {
	if h == nil {
		return
	}
	h.secretsMu.Lock()
	localItems := h.listSecretsLocked("")
	h.secretsMu.Unlock()
	merged := h.mergeRemoteSecrets(localItems, "")
	h.BroadcastLocalSSE("secret_requests", "", SecretRequestsPayload{Items: merged})
}

func (h *Hub) ApplyRemoteQuestions(originHost string, items []PendingQuestion) {
	applyRemotePending(h, &h.remoteLiveQuestions, questionPendingSpec, originHost, items, h.broadcastMergedQuestionsLocal)
	for _, it := range items {
		if bid := strings.TrimSpace(it.BotID); bid != "" {
			h.clearLocalComposerPredictionForRemoteBusy(bid)
		}
	}
}

func (h *Hub) LookupRemoteQuestionOrigin(questionID string) (string, bool) {
	return lookupRemotePendingOrigin(h, &h.remoteLiveQuestions, questionPendingSpec, questionID)
}

func (h *Hub) RemoveRemoteQuestion(questionID string) bool {
	return removeRemotePending(h, &h.remoteLiveQuestions, questionPendingSpec, questionID, h.broadcastMergedQuestionsLocal)
}

func (h *Hub) mergeRemoteQuestions(localItems []PendingQuestion, botID string) []PendingQuestion {
	return mergeRemotePending(h, &h.remoteLiveQuestions, questionPendingSpec, localItems, botID)
}

func (h *Hub) broadcastMergedQuestionsLocal() {
	if h == nil {
		return
	}
	h.questionsMu.Lock()
	localItems := h.listQuestionsLocked("")
	h.questionsMu.Unlock()
	merged := h.mergeRemoteQuestions(localItems, "")
	h.BroadcastLocalSSE("questions", "", QuestionsPayload{Items: merged})
}

func (h *Hub) ApplyRemoteApprovals(originHost string, items []PendingApproval) {
	applyRemotePending(h, &h.remoteLiveApprovals, approvalPendingSpec, originHost, items, h.broadcastMergedApprovalsLocal)
	for _, it := range items {
		if bid := strings.TrimSpace(it.BotID); bid != "" {
			h.clearLocalComposerPredictionForRemoteBusy(bid)
		}
	}
}

func (h *Hub) LookupRemoteApprovalOrigin(approvalID string) (string, bool) {
	return lookupRemotePendingOrigin(h, &h.remoteLiveApprovals, approvalPendingSpec, approvalID)
}

func (h *Hub) RemoveRemoteApproval(approvalID string) bool {
	return removeRemotePending(h, &h.remoteLiveApprovals, approvalPendingSpec, approvalID, h.broadcastMergedApprovalsLocal)
}

func (h *Hub) mergeRemoteApprovals(localItems []PendingApproval, botID string) []PendingApproval {
	return mergeRemotePending(h, &h.remoteLiveApprovals, approvalPendingSpec, localItems, botID)
}

func (h *Hub) broadcastMergedApprovalsLocal() {
	if h == nil {
		return
	}
	h.approvalsMu.Lock()
	localItems := h.listApprovalsLocked("")
	h.approvalsMu.Unlock()
	merged := h.mergeRemoteApprovals(localItems, "")
	h.BroadcastLocalSSE("approvals", "", ApprovalsPayload{Items: merged})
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
	for _, it := range items {
		if bid := strings.TrimSpace(it.BotID); bid != "" {
			h.clearComposerPredictionIfActive(bid)
		}
	}
	h.reconcileActiveTakeoverCards(items)
	h.notifyLocalLiveEvent(Event{Type: "takeover", Payload: TakeoverPayload{Items: items}})
	merged := h.mergeRemoteTakeovers(items)
	if merged == nil {
		merged = []desktop.TakeoverRequest{}
	}
	h.BroadcastLocalSSE("takeover", "", TakeoverPayload{Items: merged})
	if h.push != nil {
		h.push.EnqueueEvent("takeover", "", TakeoverPayload{Items: merged})
	}
	h.notifyDrainState()
}

func (h *Hub) ApplyRemoteTakeovers(originHost string, items []desktop.TakeoverRequest) {
	applyRemotePending(h, &h.remoteLiveTakeovers, h.takeoverPendingSpecForHub(), originHost, items, h.broadcastMergedTakeoversLocal)
	for _, it := range items {
		if bid := strings.TrimSpace(it.BotID); bid != "" {
			h.clearLocalComposerPredictionForRemoteBusy(bid)
		}
	}
}

func (h *Hub) LookupRemoteTakeoverOrigin(key string) (string, bool) {
	return lookupRemotePendingOrigin(h, &h.remoteLiveTakeovers, h.takeoverPendingSpecForHub(), key)
}

func (h *Hub) RemoveRemoteTakeover(key string) bool {
	return removeRemotePending(h, &h.remoteLiveTakeovers, h.takeoverPendingSpecForHub(), key, h.broadcastMergedTakeoversLocal)
}

func (h *Hub) RemoveRemoteTakeoversByTask(taskID string) bool {
	if h == nil {
		return false
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return false
	}
	removed := false
	h.remoteLiveMu.Lock()
	for origin, entry := range h.remoteLiveTakeovers.byOrigin {
		if entry == nil || len(entry.items) == 0 {
			continue
		}
		kept := entry.items[:0]
		for _, it := range entry.items {
			if strings.TrimSpace(it.TaskID) == tid {
				removed = true
				continue
			}
			kept = append(kept, it)
		}
		if len(kept) == 0 {
			delete(h.remoteLiveTakeovers.byOrigin, origin)
		} else {
			entry.items = kept
		}
	}
	h.remoteLiveMu.Unlock()
	if removed {
		h.broadcastMergedTakeoversLocal()
	}
	return removed
}

func (h *Hub) mergeRemoteTakeovers(localItems []desktop.TakeoverRequest) []desktop.TakeoverRequest {
	return mergeRemotePending(h, &h.remoteLiveTakeovers, h.takeoverPendingSpecForHub(), localItems, "")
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
	if merged == nil {
		merged = []desktop.TakeoverRequest{}
	}
	h.BroadcastLocalSSE("takeover", "", TakeoverPayload{Items: merged})
	if h.push != nil {
		h.push.EnqueueEvent("takeover", "", TakeoverPayload{Items: merged})
	}
}

func (h *Hub) touchRemoteBotLiveTTL(botID, origin string) {
	now := h.now()
	h.remoteLiveMu.Lock()
	if entry := h.remoteLiveBots[botID]; entry != nil && strings.EqualFold(entry.state.OriginHost, origin) {
		entry.expiresAt = now.Add(remoteBotLiveTTL)
	}
	h.remoteLiveMu.Unlock()
}

func parseRemoteTurnSteerEpoch(turnID string) int {
	idx := strings.LastIndex(turnID, ":s")
	if idx < 0 || idx+2 >= len(turnID) {
		return 0
	}
	n := 0
	for i := idx + 2; i < len(turnID); i++ {
		ch := turnID[i]
		if ch < '0' || ch > '9' {
			return 0
		}
		n = n*10 + int(ch-'0')
	}
	return n
}

func remoteTurnIDSessionTurnPrefix(turnID string) string {
	first := strings.IndexByte(turnID, ':')
	if first <= 0 {
		return ""
	}
	secondOff := strings.IndexByte(turnID[first+1:], ':')
	if secondOff <= 0 {
		return ""
	}
	return turnID[:first+1+secondOff+1]
}

func isStaleRemoteLiveTurnEvent(cur *LiveTurnStatus, incomingTurnID, incomingSessionID string, incomingTurn int) bool {
	if cur == nil {
		return false
	}
	curTurnID := strings.TrimSpace(cur.TurnID)
	inTurnID := strings.TrimSpace(incomingTurnID)
	if curTurnID != "" && inTurnID != "" && curTurnID == inTurnID {
		return false
	}
	curSess := strings.TrimSpace(cur.SessionID)
	inSess := strings.TrimSpace(incomingSessionID)
	sameSession := curSess == "" || inSess == "" || curSess == inSess
	if !sameSession {
		return false
	}
	if cur.Turn > 0 && incomingTurn > 0 {
		if incomingTurn < cur.Turn {
			return true
		}
		if incomingTurn == cur.Turn && curTurnID != "" && inTurnID != "" {
			return parseRemoteTurnSteerEpoch(inTurnID) < parseRemoteTurnSteerEpoch(curTurnID)
		}
		return false
	}
	if curTurnID != "" && inTurnID != "" {
		curPrefix := remoteTurnIDSessionTurnPrefix(curTurnID)
		inPrefix := remoteTurnIDSessionTurnPrefix(inTurnID)
		if curPrefix != "" && curPrefix == inPrefix {
			return parseRemoteTurnSteerEpoch(inTurnID) < parseRemoteTurnSteerEpoch(curTurnID)
		}
	}
	return false
}

func isDifferentRemoteLiveTurn(cur *LiveTurnStatus, incomingTurnID, incomingSessionID string, incomingTurn int, incomingAfterMsgID string) bool {
	if cur == nil {
		return true
	}
	curTurnID := strings.TrimSpace(cur.TurnID)
	inTurnID := strings.TrimSpace(incomingTurnID)
	if curTurnID != "" && inTurnID != "" && curTurnID != inTurnID {
		return true
	}
	curSess := strings.TrimSpace(cur.SessionID)
	inSess := strings.TrimSpace(incomingSessionID)
	if curSess != "" && inSess != "" && curSess != inSess {
		return true
	}
	if cur.Turn > 0 && incomingTurn > 0 && cur.Turn != incomingTurn {
		return true
	}
	curAfter := strings.TrimSpace(cur.AfterMessageID)
	inAfter := strings.TrimSpace(incomingAfterMsgID)
	if curAfter != "" && inAfter != "" && curAfter != inAfter {
		return true
	}
	return false
}

func (h *Hub) ensureRemoteLiveTurnLocked(botID, origin, turnID, sessionID string, turn int, startedAt int64, afterMessageID string, now time.Time) (*remoteLiveBotEntry, bool, bool) {
	if h.remoteLiveBots == nil {
		h.remoteLiveBots = make(map[string]*remoteLiveBotEntry)
	}
	entry := h.remoteLiveBots[botID]
	if entry != nil && entry.state.LiveTurn != nil && isStaleRemoteLiveTurnEvent(entry.state.LiveTurn, turnID, sessionID, turn) {
		remoteLiveStaleDrops.Add(1)
		entry.expiresAt = now.Add(remoteBotLiveTTL)
		return entry, false, true
	}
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
	if isDifferentRemoteLiveTurn(lt, turnID, sessionID, turn, afterMessageID) {
		if lt != nil {
			remoteLiveTurnSwitchResets.Add(1)
		}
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
	return entry, newlyBusy, false
}

func (h *Hub) applyRemoteToolUse(origin, botID string, rawPayload json.RawMessage) {
	var p LiveToolUseDelta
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
	if h.isRemoteTurnSettledLocked(bid, origin, p.TurnID, p.SessionID, p.Turn, now) {
		remoteLiveSettledDrops.Add(1)
		h.remoteLiveMu.Unlock()
		return
	}
	entry, newlyBusy, stale := h.ensureRemoteLiveTurnLocked(bid, origin, p.TurnID, p.SessionID, p.Turn, p.StartedAt, p.AfterMessageID, now)
	if stale {
		h.remoteLiveMu.Unlock()
		return
	}
	if entry.state.LiveTurn.ApplyToolUseDelta(p, now.UnixMilli()) {
		entry.clearInterimBuffer()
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
	var p LiveTurnChunkDelta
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
	if h.isRemoteTurnSettledLocked(bid, origin, p.TurnID, p.SessionID, p.Turn, now) {
		remoteLiveSettledDrops.Add(1)
		h.remoteLiveMu.Unlock()
		return
	}
	entry, newlyBusy, stale := h.ensureRemoteLiveTurnLocked(bid, origin, p.TurnID, p.SessionID, p.Turn, p.StartedAt, p.AfterMessageID, now)
	if stale {
		h.remoteLiveMu.Unlock()
		return
	}
	entry.state.LiveTurn.applyTurnChunkDeltaWithHooks(p, entry.appendLiveText, entry.appendInterimText, entry.clearInterimBuffer, entry.currentTextUTF16Len, entry.currentInterimUTF16Len)
	h.remoteLiveMu.Unlock()

	if newlyBusy {
		if st, err := h.statusOne(bid); err == nil {
			h.BroadcastLocalSSE("bot_status", bid, st)
		}
	}
	h.BroadcastLocalSSE("turn_chunk", bid, rawPayload)
}

func (h *Hub) applyRemoteTurnPlan(origin, botID string, rawPayload json.RawMessage) {
	var p LiveTurnPlanDelta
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
	if h.isRemoteTurnSettledLocked(bid, origin, p.TurnID, p.SessionID, p.Turn, now) {
		remoteLiveSettledDrops.Add(1)
		h.remoteLiveMu.Unlock()
		return
	}
	entry, newlyBusy, stale := h.ensureRemoteLiveTurnLocked(bid, origin, p.TurnID, p.SessionID, p.Turn, p.StartedAt, p.AfterMessageID, now)
	if stale {
		h.remoteLiveMu.Unlock()
		return
	}
	entry.state.LiveTurn.ApplyTurnPlanDelta(p)
	h.remoteLiveMu.Unlock()

	if newlyBusy {
		if st, err := h.statusOne(bid); err == nil {
			h.BroadcastLocalSSE("bot_status", bid, st)
		}
	}
	h.BroadcastLocalSSE("turn_plan", bid, rawPayload)
}

func (h *Hub) applyRemoteTurnRetry(origin, botID string, rawPayload json.RawMessage) {
	var p LiveTurnRetryDelta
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
	if h.isRemoteTurnSettledLocked(bid, origin, p.TurnID, p.SessionID, p.Turn, now) {
		remoteLiveSettledDrops.Add(1)
		h.remoteLiveMu.Unlock()
		return
	}
	entry, newlyBusy, stale := h.ensureRemoteLiveTurnLocked(bid, origin, p.TurnID, p.SessionID, p.Turn, p.StartedAt, p.AfterMessageID, now)
	if stale {
		h.remoteLiveMu.Unlock()
		return
	}
	entry.state.LiveTurn.ApplyTurnRetryDelta(p)
	h.remoteLiveMu.Unlock()

	if newlyBusy {
		if st, err := h.statusOne(bid); err == nil {
			h.BroadcastLocalSSE("bot_status", bid, st)
		}
	}
	h.BroadcastLocalSSE("turn_retry", bid, rawPayload)
}

func (h *Hub) applyRemoteTurnSteered(origin, botID string, rawPayload json.RawMessage) {
	var p TurnSteeredPayload
	if err := json.Unmarshal(rawPayload, &p); err != nil {
		bid := strings.TrimSpace(botID)
		if bid == "" || h.isLocalBotActive(bid) {
			return
		}
		if _, ok := h.GetBot(bid); !ok {
			return
		}
		h.touchRemoteBotLiveTTL(bid, origin)
		h.BroadcastLocalSSE("turn_steered", bid, rawPayload)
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
	if strings.TrimSpace(p.TaskID) != "" {
		h.BroadcastLocalSSE("turn_steered", bid, rawPayload)
		return
	}
	nextTurnID := strings.TrimSpace(p.TurnID)
	nextAfterID := cmp.Or(strings.TrimSpace(p.AfterMessageID), strings.TrimSpace(p.MessageID))
	now := h.now()
	startedAt := p.StartedAt
	if startedAt <= 0 {
		startedAt = now.UnixMilli()
	}
	h.remoteLiveMu.Lock()
	if h.isRemoteTurnSettledLocked(bid, origin, nextTurnID, p.SessionID, p.Turn, now) {
		remoteLiveSettledDrops.Add(1)
		h.remoteLiveMu.Unlock()
		return
	}
	if nextTurnID != "" || nextAfterID != "" {
		_, _, stale := h.ensureRemoteLiveTurnLocked(bid, origin, nextTurnID, p.SessionID, p.Turn, startedAt, nextAfterID, now)
		if stale {
			h.remoteLiveMu.Unlock()
			return
		}
	} else if entry := h.remoteLiveBots[bid]; entry != nil && strings.EqualFold(entry.state.OriginHost, origin) {
		entry.expiresAt = now.Add(remoteBotLiveTTL)
	}
	h.remoteLiveMu.Unlock()
	h.BroadcastLocalSSE("turn_steered", bid, rawPayload)
}

func (h *Hub) applyRemoteLiveUsage(origin, botID string, rawPayload json.RawMessage) {
	var p liveUsagePayload
	if err := json.Unmarshal(rawPayload, &p); err != nil || p.ContextTokens <= 0 {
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
	if entry := h.remoteLiveBots[bid]; entry != nil && strings.EqualFold(entry.state.OriginHost, origin) {
		entry.expiresAt = now.Add(remoteBotLiveTTL)
		if entry.state.LiveTurn != nil && (p.TurnID == "" || entry.state.LiveTurn.TurnID == "" || entry.state.LiveTurn.TurnID == p.TurnID) {
			entry.state.LiveTurn.ContextTokens = p.ContextTokens
			if p.ContextWindowTokens > 0 {
				entry.state.LiveTurn.ContextWindowTokens = p.ContextWindowTokens
			}
		}
		if entry.state.Session != nil && (p.SessionID == "" || entry.state.Session.ID == p.SessionID) {
			entry.state.Session.LastContextTokens = p.ContextTokens
			if p.ContextWindowTokens > 0 {
				entry.state.Session.LastContextWindowTokens = p.ContextWindowTokens
			}
		}
	}
	h.remoteLiveMu.Unlock()
	h.BroadcastLocalSSE("live_usage", bid, rawPayload)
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

func (h *Hub) clearRemoteLiveTask(taskID string) {
	if h == nil {
		return
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return
	}
	h.remoteLiveMu.Lock()
	delete(h.remoteLiveTasks, taskID)
	h.remoteLiveMu.Unlock()
}

func (h *Hub) LookupRemoteTaskOrigin(taskID string) (string, bool) {
	if h == nil {
		return "", false
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return "", false
	}
	if h.lookupTaskRun(taskID) != nil {
		return "", false
	}
	now := h.now()
	h.remoteLiveMu.RLock()
	entry := h.remoteLiveTasks[taskID]
	if entry != nil && !now.After(entry.expiresAt) {
		origin := strings.TrimSpace(entry.originHost)
		h.remoteLiveMu.RUnlock()
		if origin == "" || h.isSelfOriginHost(origin) {
			return "", false
		}
		return origin, true
	}
	h.remoteLiveMu.RUnlock()
	// Fallback to persisted ledger OriginHost when the in-memory live TTL cache
	// has expired (e.g. long silent commands > remoteTaskLiveTTL) so controls
	// such as task_keep_waiting / task_cancel still route to the owning host.
	if h.store != nil {
		if tk, ok, err := h.store.GetBotTask(taskID); err == nil && ok {
			if !state.IsTaskTerminalStatus(tk.Status) && tk.Status != state.TaskStatusPausedOffline {
				if origin := strings.TrimSpace(tk.OriginHost); origin != "" && !h.isSelfOriginHost(origin) {
					return origin, true
				}
			}
		}
	}
	return "", false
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

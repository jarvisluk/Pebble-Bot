package hub

import (
	"strings"
	"time"
)

const DefaultPresenceTTL = 45 * time.Second

// ClientPresence represents an ephemeral client foreground/active-chat heartbeat.
// Presence is strictly in-memory (never written to SQLite/EventLog) and expires
// automatically after presenceTTL if heartbeats stop.
type ClientPresence struct {
	ClientID    string `json:"clientId"`
	DeviceID    string `json:"deviceId,omitempty"`
	Platform    string `json:"platform,omitempty"` // web|ios|ipados|macos|android
	ActiveBotID string `json:"activeBotId,omitempty"`
	Focused     bool   `json:"focused"`
	OriginHost  string `json:"originHost,omitempty"`
	UpdatedAt   int64  `json:"updatedAt,omitempty"` // unix milliseconds
}

type presenceEntry struct {
	ClientPresence
	expiresAt time.Time
}

func (h *Hub) effectivePresenceTTL() time.Duration {
	if h != nil && h.presenceTTL > 0 {
		return h.presenceTTL
	}
	return DefaultPresenceTTL
}

// SetPresenceTTLForTest overrides the in-memory presence TTL (primarily for deterministic tests).
func (h *Hub) SetPresenceTTLForTest(ttl time.Duration) {
	if h == nil {
		return
	}
	h.presenceMu.Lock()
	h.presenceTTL = ttl
	h.presenceMu.Unlock()
}

// SetOnLocalPresenceChanged registers a callback invoked whenever local presence
// meaningfully changes (focused/activeBotId/deviceId transitions or client disconnect)
// so the HTTP layer can forward lightweight memory-only updates to Mesh peers.
func (h *Hub) SetOnLocalPresenceChanged(fn func(originHost string, snapshot []ClientPresence)) {
	if h == nil {
		return
	}
	h.onLocalPresenceChangedMu.Lock()
	h.onLocalPresenceChanged = fn
	h.onLocalPresenceChangedMu.Unlock()
}

func (h *Hub) notifyLocalPresenceChanged(snapshot []ClientPresence) {
	if h == nil {
		return
	}
	h.onLocalPresenceChangedMu.RLock()
	fn := h.onLocalPresenceChanged
	h.onLocalPresenceChangedMu.RUnlock()
	if fn != nil {
		fn(h.selfCanonicalScheduleID(), snapshot)
	}
}

func (h *Hub) snapshotLocalPresencesLocked(now time.Time) []ClientPresence {
	if len(h.localPresences) == 0 {
		return nil
	}
	out := make([]ClientPresence, 0, len(h.localPresences))
	for cid, ent := range h.localPresences {
		if !ent.expiresAt.IsZero() && now.After(ent.expiresAt) {
			delete(h.localPresences, cid)
			continue
		}
		out = append(out, ent.ClientPresence)
	}
	return out
}

// UpdateLocalPresence records or refreshes a client's active presence state.
// Returns true when the effective focused state (focused/activeBotId/deviceId)
// changed compared to the previous non-expired record.
func (h *Hub) UpdateLocalPresence(in ClientPresence) bool {
	if h == nil {
		return false
	}
	clientID := strings.TrimSpace(in.ClientID)
	if clientID == "" {
		return false
	}
	now := h.now()
	ttl := h.effectivePresenceTTL()
	clean := ClientPresence{
		ClientID:    clientID,
		DeviceID:    strings.TrimSpace(in.DeviceID),
		Platform:    strings.ToLower(strings.TrimSpace(in.Platform)),
		ActiveBotID: strings.TrimSpace(in.ActiveBotID),
		Focused:     in.Focused,
		OriginHost:  h.selfCanonicalScheduleID(),
		UpdatedAt:   now.UnixMilli(),
	}

	h.presenceMu.Lock()
	if h.localPresences == nil {
		h.localPresences = make(map[string]presenceEntry, 8)
	}
	prev, hadPrev := h.localPresences[clientID]
	if hadPrev && !prev.expiresAt.IsZero() && now.After(prev.expiresAt) {
		hadPrev = false
	}
	changed := !hadPrev ||
		prev.Focused != clean.Focused ||
		prev.ActiveBotID != clean.ActiveBotID ||
		prev.DeviceID != clean.DeviceID
	h.localPresences[clientID] = presenceEntry{
		ClientPresence: clean,
		expiresAt:      now.Add(ttl),
	}
	var snap []ClientPresence
	if changed {
		snap = h.snapshotLocalPresencesLocked(now)
	}
	h.presenceMu.Unlock()

	if changed {
		h.notifyLocalPresenceChanged(snap)
	}
	return changed
}

// RemoveLocalPresence immediately drops a client's presence (e.g., when its SSE
// connection closes). Returns true if an active entry was removed.
func (h *Hub) RemoveLocalPresence(clientID string) bool {
	if h == nil {
		return false
	}
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return false
	}
	now := h.now()
	h.presenceMu.Lock()
	prev, exists := h.localPresences[clientID]
	if !exists {
		h.presenceMu.Unlock()
		return false
	}
	delete(h.localPresences, clientID)
	wasActive := prev.Focused && (prev.expiresAt.IsZero() || !now.After(prev.expiresAt))
	var snap []ClientPresence
	if wasActive {
		snap = h.snapshotLocalPresencesLocked(now)
	}
	h.presenceMu.Unlock()

	if wasActive {
		h.notifyLocalPresenceChanged(snap)
	}
	return true
}

// ApplyRemotePresence replaces the in-memory presence snapshot received from a
// remote Mesh peer host. Zero disk I/O.
func (h *Hub) ApplyRemotePresence(originHost string, items []ClientPresence) {
	if h == nil {
		return
	}
	origin := strings.TrimSpace(originHost)
	if origin == "" || strings.EqualFold(origin, h.selfCanonicalScheduleID()) {
		return
	}
	now := h.now()
	ttl := h.effectivePresenceTTL()
	h.presenceMu.Lock()
	defer h.presenceMu.Unlock()
	if len(items) == 0 {
		delete(h.remotePresences, origin)
		return
	}
	if h.remotePresences == nil {
		h.remotePresences = make(map[string]map[string]presenceEntry, 4)
	}
	next := make(map[string]presenceEntry, len(items))
	for _, it := range items {
		cid := strings.TrimSpace(it.ClientID)
		if cid == "" {
			continue
		}
		next[cid] = presenceEntry{
			ClientPresence: ClientPresence{
				ClientID:    cid,
				DeviceID:    strings.TrimSpace(it.DeviceID),
				Platform:    strings.ToLower(strings.TrimSpace(it.Platform)),
				ActiveBotID: strings.TrimSpace(it.ActiveBotID),
				Focused:     it.Focused,
				OriginHost:  origin,
				UpdatedAt:   it.UpdatedAt,
			},
			expiresAt: now.Add(ttl),
		}
	}
	if len(next) == 0 {
		delete(h.remotePresences, origin)
	} else {
		h.remotePresences[origin] = next
	}
}

// SnapshotLocalPresences returns all non-expired local client presences.
func (h *Hub) SnapshotLocalPresences() []ClientPresence {
	if h == nil {
		return nil
	}
	now := h.now()
	h.presenceMu.Lock()
	defer h.presenceMu.Unlock()
	return h.snapshotLocalPresencesLocked(now)
}

// ActivePresenceForBot reports whether any non-expired local or remote client
// is currently focused on botID, along with the set of focused device IDs.
func (h *Hub) ActivePresenceForBot(botID string) (anyFocused bool, focusedDeviceIDs map[string]struct{}) {
	if h == nil {
		return false, nil
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return false, nil
	}
	now := h.now()
	h.presenceMu.Lock()
	defer h.presenceMu.Unlock()

	checkEntry := func(ent presenceEntry) bool {
		if !ent.expiresAt.IsZero() && now.After(ent.expiresAt) {
			return false
		}
		if ent.Focused && ent.ActiveBotID == botID {
			anyFocused = true
			if devID := strings.TrimSpace(ent.DeviceID); devID != "" {
				if focusedDeviceIDs == nil {
					focusedDeviceIDs = make(map[string]struct{}, 2)
				}
				focusedDeviceIDs[devID] = struct{}{}
			}
		}
		return true
	}

	for cid, ent := range h.localPresences {
		if !checkEntry(ent) {
			delete(h.localPresences, cid)
		}
	}
	for host, m := range h.remotePresences {
		for cid, ent := range m {
			if !checkEntry(ent) {
				delete(m, cid)
			}
		}
		if len(m) == 0 {
			delete(h.remotePresences, host)
		}
	}
	return anyFocused, focusedDeviceIDs
}

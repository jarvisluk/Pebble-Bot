package execplane

import (
	"strings"
	"time"
)

// DefaultReservationTTL is the default in-flight reservation window used when
// scattering concurrent worker spawns before remote heartbeats reflect ActiveTasks.
const DefaultReservationTTL = 15 * time.Second

func normalizeReservationPeerID(peerID string) string {
	id := strings.TrimSpace(peerID)
	if strings.EqualFold(id, "local") {
		return "local"
	}
	return id
}

func (r *Router) nowTime() time.Time {
	if r != nil && r.now != nil {
		return r.now()
	}
	return time.Now()
}

// pruneExpiredLocked removes expired reservation timestamps for peerID.
// Caller must hold r.resMu.
func (r *Router) pruneExpiredLocked(id string, now time.Time) []time.Time {
	if r.reservations == nil {
		return nil
	}
	entries := r.reservations[id]
	if len(entries) == 0 {
		return nil
	}
	kept := entries[:0]
	for _, exp := range entries {
		if exp.After(now) {
			kept = append(kept, exp)
		}
	}
	if len(kept) == 0 {
		delete(r.reservations, id)
		return nil
	}
	r.reservations[id] = kept
	return kept
}

// ReservePeer temporarily increments the in-flight task reservation count for
// peerID so concurrent scatter placements in the same turn distribute across peers.
func (r *Router) ReservePeer(peerID string, ttl time.Duration) {
	if r == nil {
		return
	}
	id := normalizeReservationPeerID(peerID)
	if id == "" {
		return
	}
	if ttl <= 0 {
		ttl = DefaultReservationTTL
	}
	now := r.nowTime()
	r.resMu.Lock()
	defer r.resMu.Unlock()
	if r.reservations == nil {
		r.reservations = make(map[string][]time.Time)
	}
	entries := r.pruneExpiredLocked(id, now)
	r.reservations[id] = append(entries, now.Add(ttl))
}

// ReleasePeerReservation decrements an active in-flight reservation for peerID.
func (r *Router) ReleasePeerReservation(peerID string) {
	if r == nil {
		return
	}
	id := normalizeReservationPeerID(peerID)
	if id == "" {
		return
	}
	now := r.nowTime()
	r.resMu.Lock()
	defer r.resMu.Unlock()
	entries := r.pruneExpiredLocked(id, now)
	if len(entries) == 0 {
		return
	}
	// Release the earliest-expiring reservation first (FIFO).
	dropIdx := 0
	for i := 1; i < len(entries); i++ {
		if entries[i].Before(entries[dropIdx]) {
			dropIdx = i
		}
	}
	entries = append(entries[:dropIdx], entries[dropIdx+1:]...)
	if len(entries) == 0 {
		delete(r.reservations, id)
	} else {
		r.reservations[id] = entries
	}
}

// ReservedCount returns the number of unexpired in-flight reservations for peerID.
func (r *Router) ReservedCount(peerID string) int {
	if r == nil {
		return 0
	}
	id := normalizeReservationPeerID(peerID)
	if id == "" {
		return 0
	}
	now := r.nowTime()
	r.resMu.Lock()
	defer r.resMu.Unlock()
	return len(r.pruneExpiredLocked(id, now))
}

// reservedForPeer returns total unexpired reservations matching p, checking both
// p.PeerID and "local" when p.IsLocal without double-counting when PeerID is "local".
func (r *Router) reservedForPeer(p *PeerCapability) int {
	if r == nil || p == nil {
		return 0
	}
	id := normalizeReservationPeerID(p.PeerID)
	now := r.nowTime()
	r.resMu.Lock()
	defer r.resMu.Unlock()
	total := 0
	if id != "" {
		total += len(r.pruneExpiredLocked(id, now))
	}
	if p.IsLocal && id != "local" {
		total += len(r.pruneExpiredLocked("local", now))
	}
	return total
}

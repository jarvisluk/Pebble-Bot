package execplane

import "time"

// DefaultReservationTTL is the default in-flight reservation window used when
// scattering concurrent worker spawns before remote heartbeats reflect ActiveTasks.
const DefaultReservationTTL = 15 * time.Second

// ReservePeer temporarily increments the in-flight task reservation count for
// peerID so concurrent scatter placements in the same turn distribute across peers.
func (r *Router) ReservePeer(peerID string, ttl time.Duration) {}

// ReleasePeerReservation decrements an active in-flight reservation for peerID.
func (r *Router) ReleasePeerReservation(peerID string) {}

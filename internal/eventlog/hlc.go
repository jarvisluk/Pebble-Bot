package eventlog

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

// PeerID is a 32-byte Ed25519 public key identifying a peer in the mesh.
type PeerID = [32]byte

const (
	// HLCEncodedSize is the fixed byte length of a sortable binary-encoded HLC:
	// 8 bytes sign-flipped big-endian PhysicalMs + 4 bytes big-endian Logical + 32 bytes Peer.
	HLCEncodedSize = 8 + 4 + 32

	// DefaultMaxDrift is the default maximum future physical clock skew accepted
	// from remote peers during HLC merge.
	DefaultMaxDrift = 60 * time.Second
)

var (
	// ErrClockDriftExceeded indicates a remote HLC's physical timestamp exceeds
	// the configured maximum allowed future drift relative to local wall time.
	ErrClockDriftExceeded = errors.New("remote HLC exceeds maximum allowed clock drift")

	// ErrInvalidHLCBytes indicates a malformed binary HLC representation.
	ErrInvalidHLCBytes = errors.New("invalid encoded HLC bytes")
)

// HLC is a Hybrid Logical Clock timestamp with strict total ordering on
// (PhysicalMs, Logical, Peer).
type HLC struct {
	PhysicalMs int64    `cbor:"1,keyasint" json:"physicalMs"`
	Logical    uint32   `cbor:"2,keyasint" json:"logical"`
	Peer       [32]byte `cbor:"3,keyasint" json:"peer"`
}

// Compare defines the strict total order over HLC values:
// PhysicalMs ascending, then Logical ascending, then Peer lexicographically.
func (h HLC) Compare(other HLC) int {
	if h.PhysicalMs < other.PhysicalMs {
		return -1
	}
	if h.PhysicalMs > other.PhysicalMs {
		return 1
	}
	if h.Logical < other.Logical {
		return -1
	}
	if h.Logical > other.Logical {
		return 1
	}
	return bytes.Compare(h.Peer[:], other.Peer[:])
}

// Before reports whether h strictly precedes other in total HLC order.
func (h HLC) Before(other HLC) bool {
	return h.Compare(other) < 0
}

// After reports whether h strictly follows other in total HLC order.
func (h HLC) After(other HLC) bool {
	return h.Compare(other) > 0
}

// Equal reports whether h and other represent the exact same HLC instant.
func (h HLC) Equal(other HLC) bool {
	return h.PhysicalMs == other.PhysicalMs && h.Logical == other.Logical && h.Peer == other.Peer
}

// IsZero reports whether h is the zero HLC value.
func (h HLC) IsZero() bool {
	return h.PhysicalMs == 0 && h.Logical == 0 && h.Peer == [32]byte{}
}

// EncodeBytes encodes h into a fixed 44-byte big-endian representation whose
// unsigned lexicographical byte order (including SQLite BLOB comparison)
// matches h.Compare identically across all int64 physical timestamps.
func (h HLC) EncodeBytes() [HLCEncodedSize]byte {
	var buf [HLCEncodedSize]byte
	// Flip sign bit so signed int64 sorts identically under unsigned byte comparison.
	orderedMs := uint64(h.PhysicalMs) ^ (uint64(1) << 63)
	binary.BigEndian.PutUint64(buf[0:8], orderedMs)
	binary.BigEndian.PutUint32(buf[8:12], h.Logical)
	copy(buf[12:44], h.Peer[:])
	return buf
}

// EncodeSortableHex returns the lowercase hexadecimal representation of EncodeBytes.
// Because hex digits 0-9a-f preserve unsigned byte ordering, TEXT comparisons in
// SQLite or JSON also preserve strict HLC total order.
func (h HLC) EncodeSortableHex() string {
	b := h.EncodeBytes()
	return hex.EncodeToString(b[:])
}

// MarshalBinary implements encoding.BinaryMarshaler.
func (h HLC) MarshalBinary() ([]byte, error) {
	b := h.EncodeBytes()
	out := make([]byte, HLCEncodedSize)
	copy(out, b[:])
	return out, nil
}

// UnmarshalBinary implements encoding.BinaryUnmarshaler.
func (h *HLC) UnmarshalBinary(data []byte) error {
	decoded, err := DecodeHLCBytes(data)
	if err != nil {
		return err
	}
	*h = decoded
	return nil
}

// DecodeHLCBytes decodes a 44-byte sortable binary HLC.
func DecodeHLCBytes(data []byte) (HLC, error) {
	if len(data) != HLCEncodedSize {
		return HLC{}, fmt.Errorf("%w: got %d bytes, want %d", ErrInvalidHLCBytes, len(data), HLCEncodedSize)
	}
	orderedMs := binary.BigEndian.Uint64(data[0:8])
	physMs := int64(orderedMs ^ (uint64(1) << 63))
	logical := binary.BigEndian.Uint32(data[8:12])
	var peer [32]byte
	copy(peer[:], data[12:44])
	return HLC{
		PhysicalMs: physMs,
		Logical:    logical,
		Peer:       peer,
	}, nil
}

// DecodeHLCHex decodes a sortable hex-encoded HLC produced by EncodeSortableHex.
func DecodeHLCHex(s string) (HLC, error) {
	raw, err := hex.DecodeString(s)
	if err != nil {
		return HLC{}, fmt.Errorf("%w: %v", ErrInvalidHLCBytes, err)
	}
	return DecodeHLCBytes(raw)
}

// String formats the HLC in a concise human-readable form.
func (h HLC) String() string {
	return fmt.Sprintf("%d:%d:%s", h.PhysicalMs, h.Logical, hex.EncodeToString(h.Peer[:4]))
}

// ClockOption configures a Clock instance.
type ClockOption func(*Clock)

// WithMaxDrift configures the maximum future physical clock skew accepted by Observe.
// A non-positive duration disables the future drift guard.
func WithMaxDrift(d time.Duration) ClockOption {
	return func(c *Clock) {
		c.maxDrift = d
	}
}

// WithNowFunc injects a wall clock source, primarily for deterministic tests.
func WithNowFunc(fn func() time.Time) ClockOption {
	return func(c *Clock) {
		if fn != nil {
			c.nowFunc = fn
		}
	}
}

// WithInitialHLC seeds the clock with a previously persisted HLC watermark so
// timestamps remain strictly monotonic across restarts.
func WithInitialHLC(h HLC) ClockOption {
	return func(c *Clock) {
		c.last = HLC{
			PhysicalMs: h.PhysicalMs,
			Logical:    h.Logical,
			Peer:       c.peer,
		}
	}
}

// Clock generates strictly monotonic local HLC timestamps and performs
// drift-bounded causal merges with remote HLC timestamps.
type Clock struct {
	mu       sync.Mutex
	peer     [32]byte
	last     HLC
	maxDrift time.Duration
	nowFunc  func() time.Time
}

// NewClock creates a Hybrid Logical Clock owned by peer.
func NewClock(peer [32]byte, opts ...ClockOption) *Clock {
	c := &Clock{
		peer:     peer,
		last:     HLC{Peer: peer},
		maxDrift: DefaultMaxDrift,
		nowFunc:  time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	c.last.Peer = peer
	return c
}

// Peer returns the 32-byte peer identity bound to this clock.
func (c *Clock) Peer() [32]byte {
	return c.peer
}

// MaxDrift returns the configured maximum allowed remote future drift.
func (c *Clock) MaxDrift() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.maxDrift
}

// Last returns the most recently generated or observed local HLC.
func (c *Clock) Last() HLC {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

// Restore advances the clock watermark to at least (h.PhysicalMs, h.Logical)
// without checking drift (used when recovering persisted state from disk).
func (c *Clock) Restore(h HLC) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if h.PhysicalMs > c.last.PhysicalMs || (h.PhysicalMs == c.last.PhysicalMs && h.Logical > c.last.Logical) {
		c.last.PhysicalMs = h.PhysicalMs
		c.last.Logical = h.Logical
	}
	c.last.Peer = c.peer
}

// Now advances the clock for a local event and returns a strictly monotonically
// increasing HLC.
func (c *Clock) Now() HLC {
	c.mu.Lock()
	defer c.mu.Unlock()

	pt := c.nowFunc().UTC().UnixMilli()
	if pt > c.last.PhysicalMs {
		c.last.PhysicalMs = pt
		c.last.Logical = 0
	} else {
		if c.last.Logical == math.MaxUint32 {
			c.last.PhysicalMs++
			c.last.Logical = 0
		} else {
			c.last.Logical++
		}
	}
	c.last.Peer = c.peer
	return c.last
}

// ValidateDrift checks whether remote.PhysicalMs is within the clock's configured
// maximum allowed future drift without mutating the clock.
func (c *Clock) ValidateDrift(remote HLC) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.validateDriftLocked(remote, c.nowFunc().UTC().UnixMilli())
}

func (c *Clock) validateDriftLocked(remote HLC, pt int64) error {
	if c.maxDrift > 0 && remote.PhysicalMs > pt {
		diff := uint64(remote.PhysicalMs) - uint64(pt)
		maxMs := uint64(c.maxDrift.Milliseconds())
		if diff > maxMs {
			return fmt.Errorf(
				"%w: remote=%dms local=%dms max_drift=%dms",
				ErrClockDriftExceeded,
				remote.PhysicalMs,
				pt,
				maxMs,
			)
		}
	}
	return nil
}

// Observe merges a remote HLC into the local clock, enforcing the configured
// future drift bound. On success it returns the new local HLC strictly greater
// than both the prior local HLC and the remote HLC.
func (c *Clock) Observe(remote HLC) (HLC, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	pt := c.nowFunc().UTC().UnixMilli()
	if err := c.validateDriftLocked(remote, pt); err != nil {
		return HLC{}, err
	}

	lOld := c.last.PhysicalMs
	lNew := pt
	if lOld > lNew {
		lNew = lOld
	}
	if remote.PhysicalMs > lNew {
		lNew = remote.PhysicalMs
	}

	var nextLogical uint32
	switch {
	case lNew == lOld && lNew == remote.PhysicalMs:
		m := c.last.Logical
		if remote.Logical > m {
			m = remote.Logical
		}
		if m == math.MaxUint32 {
			lNew++
			nextLogical = 0
		} else {
			nextLogical = m + 1
		}
	case lNew == lOld:
		if c.last.Logical == math.MaxUint32 {
			lNew++
			nextLogical = 0
		} else {
			nextLogical = c.last.Logical + 1
		}
	case lNew == remote.PhysicalMs:
		if remote.Logical == math.MaxUint32 {
			lNew++
			nextLogical = 0
		} else {
			nextLogical = remote.Logical + 1
		}
	default:
		nextLogical = 0
	}

	c.last = HLC{
		PhysicalMs: lNew,
		Logical:    nextLogical,
		Peer:       c.peer,
	}
	return c.last, nil
}

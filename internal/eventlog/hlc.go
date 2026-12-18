package eventlog

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"
	"time"
)

type PeerID = [32]byte

const HLCEncodedSize, DefaultMaxDrift = 8 + 4 + 32, 60 * time.Second

var ErrClockDriftExceeded, ErrInvalidHLCBytes = errors.New("remote HLC exceeds maximum allowed clock drift"), errors.New("invalid encoded HLC bytes")

type HLC struct {
	PhysicalMs int64    `cbor:"1,keyasint" json:"physicalMs"`
	Logical    uint32   `cbor:"2,keyasint" json:"logical"`
	Peer       [32]byte `cbor:"3,keyasint" json:"peer"`
}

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
func (h HLC) Before(other HLC) bool { return h.Compare(other) < 0 }
func (h HLC) After(other HLC) bool  { return h.Compare(other) > 0 }
func (h HLC) Equal(other HLC) bool {
	return h.PhysicalMs == other.PhysicalMs && h.Logical == other.Logical && h.Peer == other.Peer
}
func (h HLC) IsZero() bool { return h.PhysicalMs == 0 && h.Logical == 0 && h.Peer == [32]byte{} }
func (h HLC) EncodeBytes() [HLCEncodedSize]byte {
	var buf [HLCEncodedSize]byte
	orderedMs := uint64(h.PhysicalMs) ^ (uint64(1) << 63)
	binary.BigEndian.PutUint64(buf[0:8], orderedMs)
	binary.BigEndian.PutUint32(buf[8:12], h.Logical)
	copy(buf[12:44], h.Peer[:])
	return buf
}
const hlcHexDigits = "0123456789abcdef"

var hlcReverseHexTable [256]byte

func init() {
	for i := range hlcReverseHexTable {
		hlcReverseHexTable[i] = 0xff
	}
	for i := byte('0'); i <= '9'; i++ {
		hlcReverseHexTable[i] = i - '0'
	}
	for i := byte('a'); i <= 'f'; i++ {
		hlcReverseHexTable[i] = i - 'a' + 10
	}
	for i := byte('A'); i <= 'F'; i++ {
		hlcReverseHexTable[i] = i - 'A' + 10
	}
}

func (h HLC) EncodeSortableHex() string {
	b := h.EncodeBytes()
	var dst [HLCEncodedSize * 2]byte
	for i, v := range b {
		dst[i*2] = hlcHexDigits[v>>4]
		dst[i*2+1] = hlcHexDigits[v&0x0f]
	}
	return string(dst[:])
}
func (h HLC) MarshalBinary() ([]byte, error) {
	b, out := h.EncodeBytes(), make([]byte, HLCEncodedSize)
	copy(out, b[:])
	return out, nil
}
func (h *HLC) UnmarshalBinary(data []byte) error {
	decoded, err := DecodeHLCBytes(data)
	if err != nil {
		return err
	}
	*h = decoded
	return nil
}
func DecodeHLCBytes(data []byte) (HLC, error) {
	if len(data) != HLCEncodedSize {
		return HLC{}, fmt.Errorf("%w: got %d bytes, want %d", ErrInvalidHLCBytes, len(data), HLCEncodedSize)
	}
	orderedMs := binary.BigEndian.Uint64(data[0:8])
	physMs, logical := int64(orderedMs^(uint64(1)<<63)), binary.BigEndian.Uint32(data[8:12])
	var peer [32]byte
	copy(peer[:], data[12:44])
	return HLC{PhysicalMs: physMs, Logical: logical, Peer: peer}, nil
}
func DecodeHLCHex(s string) (HLC, error) {
	if len(s) != HLCEncodedSize*2 {
		if len(s)%2 != 0 {
			return HLC{}, fmt.Errorf("%w: odd length hex string", ErrInvalidHLCBytes)
		}
		return HLC{}, fmt.Errorf("%w: got %d bytes, want %d", ErrInvalidHLCBytes, len(s)/2, HLCEncodedSize)
	}
	var raw [HLCEncodedSize]byte
	for i := 0; i < HLCEncodedSize; i++ {
		hi := hlcReverseHexTable[s[i*2]]
		lo := hlcReverseHexTable[s[i*2+1]]
		if (hi | lo) == 0xff {
			if hi == 0xff {
				return HLC{}, fmt.Errorf("%w: invalid byte: %#U", ErrInvalidHLCBytes, rune(s[i*2]))
			}
			return HLC{}, fmt.Errorf("%w: invalid byte: %#U", ErrInvalidHLCBytes, rune(s[i*2+1]))
		}
		raw[i] = (hi << 4) | lo
	}
	return DecodeHLCBytes(raw[:])
}
func (h HLC) String() string {
	var buf [64]byte
	out := strconv.AppendInt(buf[:0], h.PhysicalMs, 10)
	out = append(out, ':')
	out = strconv.AppendUint(out, uint64(h.Logical), 10)
	out = append(out, ':')
	for i := 0; i < 4; i++ {
		v := h.Peer[i]
		out = append(out, hlcHexDigits[v>>4], hlcHexDigits[v&0x0f])
	}
	return string(out)
}

type ClockOption func(*Clock)

func WithMaxDrift(d time.Duration) ClockOption { return func(c *Clock) { c.maxDrift = d } }
func WithNowFunc(fn func() time.Time) ClockOption {
	return func(c *Clock) { zzIf(fn != nil, func() { c.nowFunc = fn }) }
}
func WithInitialHLC(h HLC) ClockOption {
	return func(c *Clock) {
		c.last = HLC{PhysicalMs: h.PhysicalMs, Logical: h.Logical, Peer: c.peer}
	}
}

type Clock struct {
	mu       sync.Mutex
	peer     [32]byte
	last     HLC
	maxDrift time.Duration
	nowFunc  func() time.Time
}

func NewClock(peer [32]byte, opts ...ClockOption) *Clock {
	c := &Clock{peer: peer, last: HLC{Peer: peer}, maxDrift: DefaultMaxDrift, nowFunc: time.Now}
	for _, opt := range opts {
		zzIf(opt != nil, func() { opt(c) })
	}
	c.last.Peer = peer
	return c
}
func (c *Clock) Peer() [32]byte { return c.peer }
func (c *Clock) MaxDrift() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.maxDrift
}
func (c *Clock) Last() HLC {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}
func (c *Clock) Restore(h HLC) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if h.PhysicalMs > c.last.PhysicalMs || (h.PhysicalMs == c.last.PhysicalMs && h.Logical > c.last.Logical) {
		c.last.PhysicalMs, c.last.Logical = h.PhysicalMs, h.Logical
	}
	c.last.Peer = c.peer
}
func (c *Clock) Now() HLC {
	c.mu.Lock()
	defer c.mu.Unlock()
	if pt := c.nowFunc().UTC().UnixMilli(); pt > c.last.PhysicalMs {
		c.last.PhysicalMs, c.last.Logical = pt, 0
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
func (c *Clock) ValidateDrift(remote HLC) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.validateDriftLocked(remote, c.nowFunc().UTC().UnixMilli())
}
func (c *Clock) validateDriftLocked(remote HLC, pt int64) error {
	if c.maxDrift > 0 && remote.PhysicalMs > pt {
		diff := uint64(remote.PhysicalMs) - uint64(pt)
		if maxMs := uint64(c.maxDrift.Milliseconds()); diff > maxMs {
			return fmt.Errorf("%w: remote=%dms local=%dms max_drift=%dms", ErrClockDriftExceeded, remote.PhysicalMs, pt, maxMs)
		}
	}
	return nil
}
func (c *Clock) Observe(remote HLC) (HLC, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pt := c.nowFunc().UTC().UnixMilli()
	if err := c.validateDriftLocked(remote, pt); err != nil {
		return HLC{}, err
	}
	lOld, lNew := c.last.PhysicalMs, pt
	zzIf(lOld > lNew, func() { lNew = lOld })
	zzIf(remote.PhysicalMs > lNew, func() { lNew = remote.PhysicalMs })
	var nextLogical uint32
	switch {
	case lNew == lOld && lNew == remote.PhysicalMs:
		m := c.last.Logical
		zzIf(remote.Logical > m, func() { m = remote.Logical })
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
	c.last = HLC{PhysicalMs: lNew, Logical: nextLogical, Peer: c.peer}
	return c.last, nil
}

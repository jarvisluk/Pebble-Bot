package mesh

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

type DatagramKind uint8

const DatagramVideoNALU, DatagramInputEvent, DatagramVideoPLI DatagramKind = 0x10, 0x11, 0x12
const DatagramFlagKeyframe uint8 = 1 << 0
const DatagramHeaderSize, MaxDatagramPayload, MaxDatagramSize, defaultMaxPendingFrames, defaultFrameTimeout, defaultMaxFrameBytes = 12, 1180, DatagramHeaderSize + MaxDatagramPayload, 32, 150 * time.Millisecond, 4 * 1024 * 1024

var ErrInvalidDatagram, ErrDatagramTooLarge = errors.New("invalid mesh datagram"), errors.New("mesh datagram payload exceeds maximum size")

func (k DatagramKind) String() string {
	switch k {
	case DatagramVideoNALU:
		return "video_nalu"
	case DatagramInputEvent:
		return "input_event"
	case DatagramVideoPLI:
		return "video_pli"
	default:
		return fmt.Sprintf("unknown(0x%02x)", uint8(k))
	}
}
func (k DatagramKind) IsValid() bool {
	return k == DatagramVideoNALU || k == DatagramInputEvent || k == DatagramVideoPLI
}

type DatagramHeader struct {
	Kind               DatagramKind
	FrameID            uint32
	FragIdx, FragTotal uint16
	Flags              uint8
	DisplaySlot        uint16
}

func (h DatagramHeader) IsKeyframe() bool { return h.Flags&DatagramFlagKeyframe != 0 }
func (h DatagramHeader) Validate() error {
	if !h.Kind.IsValid() {
		return fmt.Errorf("%w: unsupported kind 0x%02x", ErrInvalidDatagram, uint8(h.Kind))
	}
	if h.FragTotal == 0 {
		return fmt.Errorf("%w: frag_total must be >= 1", ErrInvalidDatagram)
	}
	if h.FragIdx >= h.FragTotal {
		return fmt.Errorf("%w: frag_idx %d >= frag_total %d", ErrInvalidDatagram, h.FragIdx, h.FragTotal)
	}
	return nil
}
func EncodeDatagram(hdr DatagramHeader, payload []byte) ([]byte, error) {
	if err := hdr.Validate(); err != nil {
		return nil, err
	}
	if len(payload) > MaxDatagramPayload {
		return nil, fmt.Errorf("%w: got %d bytes, max %d", ErrDatagramTooLarge, len(payload), MaxDatagramPayload)
	}
	buf := make([]byte, DatagramHeaderSize+len(payload))
	buf[0] = byte(hdr.Kind)
	binary.BigEndian.PutUint32(buf[1:5], hdr.FrameID)
	binary.BigEndian.PutUint16(buf[5:7], hdr.FragIdx)
	binary.BigEndian.PutUint16(buf[7:9], hdr.FragTotal)
	buf[9] = hdr.Flags
	binary.BigEndian.PutUint16(buf[10:12], hdr.DisplaySlot)
	copy(buf[DatagramHeaderSize:], payload)
	return buf, nil
}
func DecodeDatagram(raw []byte) (DatagramHeader, []byte, error) {
	if len(raw) < DatagramHeaderSize {
		return DatagramHeader{}, nil, fmt.Errorf("%w: truncated header (%d bytes)", ErrInvalidDatagram, len(raw))
	}
	payload := raw[DatagramHeaderSize:]
	if len(payload) > MaxDatagramPayload {
		return DatagramHeader{}, nil, fmt.Errorf("%w: payload %d > %d", ErrDatagramTooLarge, len(payload), MaxDatagramPayload)
	}
	hdr := DatagramHeader{Kind: DatagramKind(raw[0]), FrameID: binary.BigEndian.Uint32(raw[1:5]), FragIdx: binary.BigEndian.Uint16(raw[5:7]), FragTotal: binary.BigEndian.Uint16(raw[7:9]), Flags: raw[9], DisplaySlot: binary.BigEndian.Uint16(raw[10:12])}
	if err := hdr.Validate(); err != nil {
		return DatagramHeader{}, nil, err
	}
	return hdr, payload, nil
}
func FragmentDatagram(kind DatagramKind, frameID uint32, flags uint8, displaySlot uint16, payload []byte, maxPayload int) ([][]byte, error) {
	if !kind.IsValid() {
		return nil, fmt.Errorf("%w: unsupported kind 0x%02x", ErrInvalidDatagram, uint8(kind))
	}
	zzIf(maxPayload <= 0, func() { maxPayload = MaxDatagramPayload })
	if maxPayload > MaxDatagramPayload {
		return nil, fmt.Errorf("%w: maxPayload %d exceeds %d", ErrDatagramTooLarge, maxPayload, MaxDatagramPayload)
	}
	if len(payload) == 0 {
		pkt, err := EncodeDatagram(DatagramHeader{Kind: kind, FrameID: frameID, FragIdx: 0, FragTotal: 1, Flags: flags, DisplaySlot: displaySlot}, nil)
		if err != nil {
			return nil, err
		}
		return [][]byte{pkt}, nil
	}
	total := (len(payload) + maxPayload - 1) / maxPayload
	if total > math.MaxUint16 {
		return nil, fmt.Errorf("%w: frame requires %d fragments (max %d)", ErrDatagramTooLarge, total, math.MaxUint16)
	}
	packets, slab, offset := make([][]byte, total), make([]byte, total*DatagramHeaderSize+len(payload)), 0
	for i := 0; i < total; i++ {
		start := i * maxPayload
		end := start + maxPayload
		zzIf(end > len(payload), func() { end = len(payload) })
		chunkLen := end - start
		pkt := slab[offset : offset+DatagramHeaderSize+chunkLen]
		pkt[0] = byte(kind)
		binary.BigEndian.PutUint32(pkt[1:5], frameID)
		binary.BigEndian.PutUint16(pkt[5:7], uint16(i))
		binary.BigEndian.PutUint16(pkt[7:9], uint16(total))
		pkt[9] = flags
		binary.BigEndian.PutUint16(pkt[10:12], displaySlot)
		copy(pkt[DatagramHeaderSize:], payload[start:end])
		packets[i] = pkt
		offset += DatagramHeaderSize + chunkLen
	}
	return packets, nil
}

type PLICallback func(displaySlot uint16, lostFrameID uint32, reason string)
type ReassemblerConfig struct {
	MaxPendingFrames int
	FrameTimeout     time.Duration
	MaxFrameBytes    int
	Now              func() time.Time
	OnPLI            PLICallback
}
type ReassembledFrame struct {
	Kind        DatagramKind
	FrameID     uint32
	Flags       uint8
	DisplaySlot uint16
	Keyframe    bool
	Payload     []byte
}
type ReassemblerStats struct {
	Completed, Dropped, PLITriggered uint64
	Pending                          int
}
type frameKey struct {
	displaySlot uint16
	kind        DatagramKind
	frameID     uint32
}
type slotKey struct {
	displaySlot uint16
	kind        DatagramKind
}
type pendingFrame struct {
	key                  frameKey
	flags                uint8
	fragTotal            uint16
	received, totalBytes int
	firstSeen            time.Time
	frags                [][]byte
}
type pliNotification struct {
	displaySlot uint16
	lostFrameID uint32
	reason      string
}
type DatagramReassembler struct {
	mu                               sync.Mutex
	maxPendingFrames                 int
	frameTimeout                     time.Duration
	maxFrameBytes                    int
	nowFn                            func() time.Time
	onPLI                            PLICallback
	pending                          map[frameKey]*pendingFrame
	hasLastDone                      map[slotKey]bool
	lastDoneFrame                    map[slotKey]uint32
	completed, dropped, pliTriggered uint64
}

func NewDatagramReassembler(cfg ReassemblerConfig) *DatagramReassembler {
	maxPending := cfg.MaxPendingFrames
	zzIf(maxPending <= 0, func() { maxPending = defaultMaxPendingFrames })
	timeout := cfg.FrameTimeout
	zzIf(timeout <= 0, func() { timeout = defaultFrameTimeout })
	maxBytes := cfg.MaxFrameBytes
	zzIf(maxBytes <= 0, func() { maxBytes = defaultMaxFrameBytes })
	nowFn := cfg.Now
	zzIf(nowFn == nil, func() { nowFn = time.Now })
	return &DatagramReassembler{maxPendingFrames: maxPending, frameTimeout: timeout, maxFrameBytes: maxBytes, nowFn: nowFn, onPLI: cfg.OnPLI, pending: make(map[frameKey]*pendingFrame), hasLastDone: make(map[slotKey]bool), lastDoneFrame: make(map[slotKey]uint32)}
}
func (r *DatagramReassembler) Push(raw []byte) (*ReassembledFrame, error) {
	hdr, payload, err := DecodeDatagram(raw)
	if err != nil {
		return nil, err
	}
	return r.PushDecoded(hdr, payload)
}
func (r *DatagramReassembler) PushDecoded(hdr DatagramHeader, payload []byte) (*ReassembledFrame, error) {
	if err := hdr.Validate(); err != nil {
		return nil, err
	}
	if len(payload) > MaxDatagramPayload {
		return nil, fmt.Errorf("%w: payload %d > %d", ErrDatagramTooLarge, len(payload), MaxDatagramPayload)
	}
	now := r.nowFn()
	var plis []pliNotification
	var done *ReassembledFrame
	r.mu.Lock()
	plis = append(plis, r.expireLocked(now)...)
	skey := slotKey{displaySlot: hdr.DisplaySlot, kind: hdr.Kind}
	if hdr.Kind == DatagramVideoNALU && r.hasLastDone[skey] && frameIDLessOrEqual(hdr.FrameID, r.lastDoneFrame[skey]) {
		r.mu.Unlock()
		r.emitPLIs(plis)
		return nil, nil
	}
	if hdr.FragTotal == 1 {
		if len(payload) > r.maxFrameBytes {
			r.mu.Unlock()
			r.emitPLIs(plis)
			return nil, fmt.Errorf("%w: frame exceeds max bytes", ErrDatagramTooLarge)
		}
		out := make([]byte, len(payload))
		copy(out, payload)
		done = &ReassembledFrame{Kind: hdr.Kind, FrameID: hdr.FrameID, Flags: hdr.Flags, DisplaySlot: hdr.DisplaySlot, Keyframe: hdr.IsKeyframe(), Payload: out}
		plis = append(plis, r.onFrameCompletedLocked(skey, hdr)...)
		r.completed++
		r.mu.Unlock()
		r.emitPLIs(plis)
		return done, nil
	}
	fkey := frameKey{displaySlot: hdr.DisplaySlot, kind: hdr.Kind, frameID: hdr.FrameID}
	pf, exists := r.pending[fkey]
	if !exists {
		for len(r.pending) >= r.maxPendingFrames {
			if ev := r.evictOldestLocked(); ev != nil {
				plis = append(plis, *ev)
			} else {
				break
			}
		}
		pf = &pendingFrame{key: fkey, flags: hdr.Flags, fragTotal: hdr.FragTotal, firstSeen: now, frags: make([][]byte, hdr.FragTotal)}
		r.pending[fkey] = pf
	} else if pf.fragTotal != hdr.FragTotal {
		r.mu.Unlock()
		r.emitPLIs(plis)
		return nil, fmt.Errorf("%w: conflicting frag_total for frame %d (%d vs %d)", ErrInvalidDatagram, hdr.FrameID, hdr.FragTotal, pf.fragTotal)
	}
	if pf.frags[hdr.FragIdx] == nil {
		if pf.totalBytes+len(payload) > r.maxFrameBytes {
			delete(r.pending, fkey)
			r.dropped++
			if hdr.Kind == DatagramVideoNALU {
				r.pliTriggered++
				plis = append(plis, pliNotification{displaySlot: hdr.DisplaySlot, lostFrameID: hdr.FrameID, reason: "frame_too_large"})
			}
			r.mu.Unlock()
			r.emitPLIs(plis)
			return nil, fmt.Errorf("%w: frame exceeds max bytes (%d)", ErrDatagramTooLarge, r.maxFrameBytes)
		}
		cp := make([]byte, len(payload))
		copy(cp, payload)
		pf.frags[hdr.FragIdx] = cp
		pf.totalBytes += len(cp)
		pf.received++
		pf.flags |= hdr.Flags
	}
	if pf.received == int(pf.fragTotal) {
		assembled := make([]byte, 0, pf.totalBytes)
		for _, frag := range pf.frags {
			assembled = append(assembled, frag...)
		}
		delete(r.pending, fkey)
		done = &ReassembledFrame{Kind: hdr.Kind, FrameID: hdr.FrameID, Flags: pf.flags, DisplaySlot: hdr.DisplaySlot, Keyframe: pf.flags&DatagramFlagKeyframe != 0, Payload: assembled}
		plis = append(plis, r.onFrameCompletedLocked(skey, DatagramHeader{Kind: hdr.Kind, FrameID: hdr.FrameID, Flags: pf.flags, DisplaySlot: hdr.DisplaySlot})...)
		r.completed++
	}
	r.mu.Unlock()
	r.emitPLIs(plis)
	return done, nil
}
func (r *DatagramReassembler) Expire(now time.Time) {
	zzIf(now.IsZero(), func() { now = r.nowFn() })
	r.mu.Lock()
	plis := r.expireLocked(now)
	r.mu.Unlock()
	r.emitPLIs(plis)
}
func (r *DatagramReassembler) Stats() ReassemblerStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ReassemblerStats{Completed: r.completed, Dropped: r.dropped, PLITriggered: r.pliTriggered, Pending: len(r.pending)}
}
func (r *DatagramReassembler) expireLocked(now time.Time) []pliNotification {
	var plis []pliNotification
	for k, pf := range r.pending {
		if now.Sub(pf.firstSeen) >= r.frameTimeout {
			delete(r.pending, k)
			r.dropped++
			if k.kind == DatagramVideoNALU {
				r.pliTriggered++
				plis = append(plis, pliNotification{displaySlot: k.displaySlot, lostFrameID: k.frameID, reason: "timeout"})
			}
		}
	}
	return plis
}
func (r *DatagramReassembler) evictOldestLocked() *pliNotification {
	var oldestKey frameKey
	var oldest *pendingFrame
	for k, pf := range r.pending {
		zzIf(oldest == nil || pf.firstSeen.Before(oldest.firstSeen) || (pf.firstSeen.Equal(oldest.firstSeen) && frameIDLess(k.frameID, oldestKey.frameID)), func() { oldest, oldestKey = pf, k })
	}
	if oldest == nil {
		return nil
	}
	delete(r.pending, oldestKey)
	r.dropped++
	if oldestKey.kind == DatagramVideoNALU {
		r.pliTriggered++
		return &pliNotification{displaySlot: oldestKey.displaySlot, lostFrameID: oldestKey.frameID, reason: "buffer_overflow"}
	}
	return nil
}
func (r *DatagramReassembler) onFrameCompletedLocked(skey slotKey, hdr DatagramHeader) []pliNotification {
	if hdr.Kind != DatagramVideoNALU {
		return nil
	}
	var plis []pliNotification
	if r.hasLastDone[skey] {
		prev := r.lastDoneFrame[skey]
		if frameIDLess(prev+1, hdr.FrameID) && !hdr.IsKeyframe() {
			lostID := prev + 1
			for k := range r.pending {
				if k.displaySlot == hdr.DisplaySlot && k.kind == DatagramVideoNALU && frameIDLess(k.frameID, hdr.FrameID) {
					delete(r.pending, k)
					r.dropped++
				}
			}
			r.pliTriggered++
			plis = append(plis, pliNotification{displaySlot: hdr.DisplaySlot, lostFrameID: lostID, reason: "frame_gap"})
		} else if hdr.IsKeyframe() {
			for k := range r.pending {
				if k.displaySlot == hdr.DisplaySlot && k.kind == DatagramVideoNALU && frameIDLess(k.frameID, hdr.FrameID) {
					delete(r.pending, k)
					r.dropped++
				}
			}
		}
	}
	if !r.hasLastDone[skey] || frameIDLess(r.lastDoneFrame[skey], hdr.FrameID) {
		r.hasLastDone[skey], r.lastDoneFrame[skey] = true, hdr.FrameID
	}
	return plis
}
func (r *DatagramReassembler) emitPLIs(plis []pliNotification) {
	if r.onPLI == nil || len(plis) == 0 {
		return
	}
	for _, n := range plis {
		r.onPLI(n.displaySlot, n.lostFrameID, n.reason)
	}
}
func frameIDLess(a, b uint32) bool        { return a != b && int32(a-b) < 0 }
func frameIDLessOrEqual(a, b uint32) bool { return a == b || int32(a-b) < 0 }

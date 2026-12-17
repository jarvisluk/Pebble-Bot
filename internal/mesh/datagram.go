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

const DatagramVideoNALU, DatagramInputEvent, DatagramVideoPLI, DatagramVideoFEC DatagramKind = 0x10, 0x11, 0x12, 0x13
const DatagramFlagKeyframe uint8 = 1 << 0
const DatagramHeaderSize, MaxDatagramPayload, MaxDatagramSize, defaultMaxPendingFrames, defaultFrameTimeout, defaultMaxFrameBytes = 12, 1180, DatagramHeaderSize + MaxDatagramPayload, 32, 500 * time.Millisecond, 4 * 1024 * 1024
const (
	fecMinFragments         = 4
	fecGroupSizeIDR         = 6
	fecGroupSizeDelta       = 8
	fecGroupSizeIDRMedLoss  = 4
	fecGroupSizeDeltaMed    = 5
	fecGroupSizeIDRHighLoss = 3
	fecGroupSizeDeltaHigh   = 4
	deadFrameMaxEntries     = 256
)

// xorBytes XORs src into dst (len(dst) must be >= len(src)) 8 bytes at a time.
func xorBytes(dst, src []byte) {
	n := len(src)
	i := 0
	for ; i+8 <= n; i += 8 {
		v := binary.LittleEndian.Uint64(dst[i:i+8]) ^ binary.LittleEndian.Uint64(src[i:i+8])
		binary.LittleEndian.PutUint64(dst[i:i+8], v)
	}
	for ; i < n; i++ {
		dst[i] ^= src[i]
	}
}

var ErrInvalidDatagram, ErrDatagramTooLarge = errors.New("invalid mesh datagram"), errors.New("mesh datagram payload exceeds maximum size")

func (k DatagramKind) String() string {
	switch k {
	case DatagramVideoNALU:
		return "video_nalu"
	case DatagramInputEvent:
		return "input_event"
	case DatagramVideoPLI:
		return "video_pli"
	case DatagramVideoFEC:
		return "video_fec"
	default:
		return fmt.Sprintf("unknown(0x%02x)", uint8(k))
	}
}
func (k DatagramKind) IsValid() bool {
	return k == DatagramVideoNALU || k == DatagramInputEvent || k == DatagramVideoPLI || k == DatagramVideoFEC
}

type DatagramHeader struct {
	Kind               DatagramKind
	FrameID            uint32
	FragIdx, FragTotal uint16
	Flags              uint8
	DisplaySlot        uint16
	XORLen             uint16
}

func (h DatagramHeader) IsKeyframe() bool { return h.Flags&DatagramFlagKeyframe != 0 }
func (h DatagramHeader) Validate() error {
	if !h.Kind.IsValid() {
		return fmt.Errorf("%w: unsupported kind 0x%02x", ErrInvalidDatagram, uint8(h.Kind))
	}
	if h.Kind == DatagramVideoFEC {
		if h.FragTotal == 0 {
			return fmt.Errorf("%w: fec group_count must be >= 1", ErrInvalidDatagram)
		}
		if uint32(h.FragIdx)+uint32(h.FragTotal) > math.MaxUint16+1 {
			return fmt.Errorf("%w: fec group [%d,%d) out of range", ErrInvalidDatagram, h.FragIdx, uint32(h.FragIdx)+uint32(h.FragTotal))
		}
		return nil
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
	if hdr.Kind == DatagramVideoFEC {
		buf[0] = byte(hdr.Kind)
		buf[1] = hdr.Flags
		binary.BigEndian.PutUint32(buf[2:6], hdr.FrameID)
		binary.BigEndian.PutUint16(buf[6:8], hdr.FragIdx)
		binary.BigEndian.PutUint16(buf[8:10], hdr.FragTotal)
		binary.BigEndian.PutUint16(buf[10:12], hdr.XORLen)
		copy(buf[DatagramHeaderSize:], payload)
		return buf, nil
	}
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
	var hdr DatagramHeader
	if DatagramKind(raw[0]) == DatagramVideoFEC {
		hdr = DatagramHeader{
			Kind:      DatagramVideoFEC,
			Flags:     raw[1],
			FrameID:   binary.BigEndian.Uint32(raw[2:6]),
			FragIdx:   binary.BigEndian.Uint16(raw[6:8]),
			FragTotal: binary.BigEndian.Uint16(raw[8:10]),
			XORLen:    binary.BigEndian.Uint16(raw[10:12]),
		}
	} else {
		hdr = DatagramHeader{Kind: DatagramKind(raw[0]), FrameID: binary.BigEndian.Uint32(raw[1:5]), FragIdx: binary.BigEndian.Uint16(raw[5:7]), FragTotal: binary.BigEndian.Uint16(raw[7:9]), Flags: raw[9], DisplaySlot: binary.BigEndian.Uint16(raw[10:12])}
	}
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

// EncodeVideoNALUWithFEC fragments a video NALU into DatagramVideoNALU (0x10)
// packets and, when total fragments >= 4, interleaves one backward-compatible
// XOR parity DatagramVideoFEC (0x13) packet per group of K fragments
// (K=6 for keyframes, K=8 for P-frames).
func EncodeVideoNALUWithFEC(frameID uint32, flags uint8, displaySlot uint16, payload []byte, maxPayload int) ([][]byte, error) {
	return EncodeVideoNALUWithAdaptiveFEC(frameID, flags, displaySlot, payload, maxPayload, 0)
}

// AdaptiveFECGroupSize selects the XOR parity group size K for a video frame
// given the current observed packet loss rate (0.0-1.0).
func AdaptiveFECGroupSize(keyframe bool, lossRate float64) int {
	switch {
	case lossRate >= 0.025:
		if keyframe {
			return fecGroupSizeIDRHighLoss
		}
		return fecGroupSizeDeltaHigh
	case lossRate >= 0.01:
		if keyframe {
			return fecGroupSizeIDRMedLoss
		}
		return fecGroupSizeDeltaMed
	default:
		if keyframe {
			return fecGroupSizeIDR
		}
		return fecGroupSizeDelta
	}
}

// EncodeVideoNALUWithAdaptiveFEC fragments a video NALU and interleaves XOR
// parity packets whose group size adapts to the observed network packet loss
// rate, using a single contiguous parity slab, 64-bit word-wise XOR, and
// round-robin group interleaving to survive multi-packet burst drops.
func EncodeVideoNALUWithAdaptiveFEC(frameID uint32, flags uint8, displaySlot uint16, payload []byte, maxPayload int, lossRate float64) ([][]byte, error) {
	dataPkts, err := FragmentDatagram(DatagramVideoNALU, frameID, flags, displaySlot, payload, maxPayload)
	if err != nil {
		return dataPkts, err
	}
	isKey := flags&DatagramFlagKeyframe != 0
	minFrags := fecMinFragments
	if lossRate >= 0.01 {
		minFrags = 2
	}
	if len(dataPkts) < minFrags {
		return dataPkts, nil
	}
	groupSize := AdaptiveFECGroupSize(isKey, lossRate)
	numGroups := (len(dataPkts) + groupSize - 1) / groupSize

	// Pre-compute total parity slab size for a single contiguous allocation.
	totalParityBytes := 0
	for start := 0; start < len(dataPkts); start += groupSize {
		end := start + groupSize
		if end > len(dataPkts) {
			end = len(dataPkts)
		}
		maxLen := 0
		for i := start; i < end; i++ {
			if l := len(dataPkts[i]) - DatagramHeaderSize; l > maxLen {
				maxLen = l
			}
		}
		totalParityBytes += DatagramHeaderSize + maxLen
	}
	paritySlab := make([]byte, totalParityBytes)
	slabOff := 0

	parityPkts := make([][]byte, numGroups)
	for g := 0; g < numGroups; g++ {
		start := g * groupSize
		end := start + groupSize
		if end > len(dataPkts) {
			end = len(dataPkts)
		}
		maxLen := 0
		var xorLen uint16
		for i := start; i < end; i++ {
			p := dataPkts[i][DatagramHeaderSize:]
			if len(p) > maxLen {
				maxLen = len(p)
			}
			xorLen ^= uint16(len(p))
		}
		parity := paritySlab[slabOff : slabOff+DatagramHeaderSize+maxLen]
		slabOff += DatagramHeaderSize + maxLen
		parity[0] = byte(DatagramVideoFEC)
		parity[1] = flags
		binary.BigEndian.PutUint32(parity[2:6], frameID)
		binary.BigEndian.PutUint16(parity[6:8], uint16(start))
		binary.BigEndian.PutUint16(parity[8:10], uint16(end-start))
		binary.BigEndian.PutUint16(parity[10:12], xorLen)
		xorDst := parity[DatagramHeaderSize:]
		for i := start; i < end; i++ {
			xorBytes(xorDst, dataPkts[i][DatagramHeaderSize:])
		}
		parityPkts[g] = parity
	}

	out := make([][]byte, 0, len(dataPkts)+numGroups)
	if numGroups == 1 {
		out = append(out, dataPkts...)
		out = append(out, parityPkts[0])
		return out, nil
	}
	// Round-robin interleave across groups so burst drops of up to numGroups
	// consecutive packets hit at most 1 packet per FEC group.
	for slot := 0; slot < groupSize; slot++ {
		for g := 0; g < numGroups; g++ {
			idx := g*groupSize + slot
			if idx < len(dataPkts) {
				out = append(out, dataPkts[idx])
			}
		}
	}
	for g := 0; g < numGroups; g++ {
		out = append(out, parityPkts[g])
	}
	return out, nil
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
	Completed, Dropped, PLITriggered, FECRecovered uint64
	Pending                                        int
}
type fecGroupKey struct {
	start uint16
	count uint16
}
type fecParityEntry struct {
	flags     uint8
	xorLen    uint16
	payload   []byte
	firstSeen time.Time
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
	fec                  map[fecGroupKey]fecParityEntry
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
	pendingFEC                       map[uint32]map[fecGroupKey]fecParityEntry
	deadFrames                       map[frameKey]time.Time
	hasLastDone                      map[slotKey]bool
	lastDoneFrame                    map[slotKey]uint32
	completed, dropped, pliTriggered uint64
	fecRecovered                     uint64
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
	return &DatagramReassembler{maxPendingFrames: maxPending, frameTimeout: timeout, maxFrameBytes: maxBytes, nowFn: nowFn, onPLI: cfg.OnPLI, pending: make(map[frameKey]*pendingFrame), pendingFEC: make(map[uint32]map[fecGroupKey]fecParityEntry), deadFrames: make(map[frameKey]time.Time), hasLastDone: make(map[slotKey]bool), lastDoneFrame: make(map[slotKey]uint32)}
}
func (r *DatagramReassembler) deadFrameTTL() time.Duration {
	ttl := r.frameTimeout * 4
	if ttl < 2*time.Second {
		ttl = 2 * time.Second
	}
	return ttl
}
func (r *DatagramReassembler) markDeadLocked(k frameKey, now time.Time) {
	if r.deadFrames == nil {
		r.deadFrames = make(map[frameKey]time.Time)
	}
	r.deadFrames[k] = now
	if len(r.deadFrames) > deadFrameMaxEntries {
		ttl := r.deadFrameTTL()
		for dk, ts := range r.deadFrames {
			if now.Sub(ts) >= ttl {
				delete(r.deadFrames, dk)
			}
		}
		for len(r.deadFrames) > deadFrameMaxEntries {
			var oldestKey frameKey
			var oldestTime time.Time
			first := true
			for dk, ts := range r.deadFrames {
				if first || ts.Before(oldestTime) {
					first, oldestKey, oldestTime = false, dk, ts
				}
			}
			delete(r.deadFrames, oldestKey)
		}
	}
}
func (r *DatagramReassembler) isDeadFrameLocked(k frameKey, now time.Time) bool {
	ts, ok := r.deadFrames[k]
	if !ok {
		return false
	}
	if now.Sub(ts) >= r.deadFrameTTL() {
		delete(r.deadFrames, k)
		return false
	}
	return true
}
func (r *DatagramReassembler) isDeadVideoFrameLocked(frameID uint32, now time.Time) bool {
	ttl := r.deadFrameTTL()
	for dk, ts := range r.deadFrames {
		if dk.kind == DatagramVideoNALU && dk.frameID == frameID {
			if now.Sub(ts) < ttl {
				return true
			}
			delete(r.deadFrames, dk)
		}
	}
	return false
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
	if hdr.Kind == DatagramVideoFEC {
		done, extraPLIs := r.pushFECLocked(hdr, payload, now)
		plis = append(plis, extraPLIs...)
		r.mu.Unlock()
		r.emitPLIs(plis)
		return done, nil
	}
	skey := slotKey{displaySlot: hdr.DisplaySlot, kind: hdr.Kind}
	if hdr.Kind == DatagramVideoNALU && r.hasLastDone[skey] && frameIDLessOrEqual(hdr.FrameID, r.lastDoneFrame[skey]) {
		delete(r.pendingFEC, hdr.FrameID)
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
	if r.isDeadFrameLocked(fkey, now) {
		if hdr.Kind == DatagramVideoNALU {
			delete(r.pendingFEC, hdr.FrameID)
		}
		r.mu.Unlock()
		r.emitPLIs(plis)
		return nil, nil
	}
	pf, exists := r.pending[fkey]
	if !exists {
		for len(r.pending) >= r.maxPendingFrames {
			if ev := r.evictOldestLocked(now); ev != nil {
				plis = append(plis, *ev)
			} else {
				break
			}
		}
		pf = &pendingFrame{key: fkey, flags: hdr.Flags, fragTotal: hdr.FragTotal, firstSeen: now, frags: make([][]byte, hdr.FragTotal)}
		if hdr.Kind == DatagramVideoNALU {
			if preFEC, ok := r.pendingFEC[hdr.FrameID]; ok {
				for gkey, entry := range preFEC {
					if int(gkey.start)+int(gkey.count) <= int(pf.fragTotal) {
						if pf.fec == nil {
							pf.fec = make(map[fecGroupKey]fecParityEntry, len(preFEC))
						}
						pf.fec[gkey] = entry
					}
				}
				delete(r.pendingFEC, hdr.FrameID)
			}
		}
		r.pending[fkey] = pf
	} else if pf.fragTotal != hdr.FragTotal {
		r.mu.Unlock()
		r.emitPLIs(plis)
		return nil, fmt.Errorf("%w: conflicting frag_total for frame %d (%d vs %d)", ErrInvalidDatagram, hdr.FrameID, hdr.FragTotal, pf.fragTotal)
	}
	if pf.frags[hdr.FragIdx] == nil {
		if pf.totalBytes+len(payload) > r.maxFrameBytes {
			delete(r.pending, fkey)
			r.markDeadLocked(fkey, now)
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
		if hdr.Kind == DatagramVideoNALU && pf.received < int(pf.fragTotal) && len(pf.fec) > 0 {
			r.tryFECRecoveryLocked(pf)
		}
	}
	if pf.received == int(pf.fragTotal) {
		var extraPLIs []pliNotification
		done, extraPLIs = r.finishPendingFrameLocked(pf)
		plis = append(plis, extraPLIs...)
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
	return ReassemblerStats{Completed: r.completed, Dropped: r.dropped, PLITriggered: r.pliTriggered, FECRecovered: r.fecRecovered, Pending: len(r.pending)}
}
func (r *DatagramReassembler) findPendingVideoFrameLocked(frameID uint32, flags uint8) *pendingFrame {
	var fallback *pendingFrame
	for k, pf := range r.pending {
		if k.kind != DatagramVideoNALU || k.frameID != frameID {
			continue
		}
		if (pf.flags&DatagramFlagKeyframe) == (flags&DatagramFlagKeyframe) {
			return pf
		}
		if fallback == nil {
			fallback = pf
		}
	}
	return fallback
}
func (r *DatagramReassembler) isVideoFrameStaleForAllSlotsLocked(frameID uint32) bool {
	seenVideoSlot := false
	for sk, has := range r.hasLastDone {
		if !has || sk.kind != DatagramVideoNALU {
			continue
		}
		seenVideoSlot = true
		if !frameIDLessOrEqual(frameID, r.lastDoneFrame[sk]) {
			return false
		}
	}
	return seenVideoSlot
}
func (r *DatagramReassembler) pushFECLocked(hdr DatagramHeader, payload []byte, now time.Time) (*ReassembledFrame, []pliNotification) {
	gkey := fecGroupKey{start: hdr.FragIdx, count: hdr.FragTotal}
	pf := r.findPendingVideoFrameLocked(hdr.FrameID, hdr.Flags)
	if pf == nil {
		if r.isVideoFrameStaleForAllSlotsLocked(hdr.FrameID) || r.isDeadVideoFrameLocked(hdr.FrameID, now) {
			return nil, nil
		}
		if _, exists := r.pendingFEC[hdr.FrameID]; !exists {
			maxFECFrames := r.maxPendingFrames * 2
			if len(r.pendingFEC) >= maxFECFrames {
				var oldestFID uint32
				var oldestTime time.Time
				haveOldest := false
				for fid, groups := range r.pendingFEC {
					for _, e := range groups {
						if !haveOldest || e.firstSeen.Before(oldestTime) {
							haveOldest, oldestFID, oldestTime = true, fid, e.firstSeen
						}
						break
					}
				}
				if haveOldest {
					delete(r.pendingFEC, oldestFID)
				}
			}
			r.pendingFEC[hdr.FrameID] = make(map[fecGroupKey]fecParityEntry)
		}
		if _, dup := r.pendingFEC[hdr.FrameID][gkey]; dup {
			return nil, nil
		}
		cp := make([]byte, len(payload))
		copy(cp, payload)
		r.pendingFEC[hdr.FrameID][gkey] = fecParityEntry{flags: hdr.Flags, xorLen: hdr.XORLen, payload: cp, firstSeen: now}
		return nil, nil
	}
	if int(gkey.start)+int(gkey.count) > int(pf.fragTotal) {
		return nil, nil
	}
	if pf.fec == nil {
		pf.fec = make(map[fecGroupKey]fecParityEntry)
	}
	if _, dup := pf.fec[gkey]; dup {
		return nil, nil
	}
	cp := make([]byte, len(payload))
	copy(cp, payload)
	pf.fec[gkey] = fecParityEntry{flags: hdr.Flags, xorLen: hdr.XORLen, payload: cp, firstSeen: now}
	r.tryFECRecoveryLocked(pf)
	if pf.received == int(pf.fragTotal) {
		return r.finishPendingFrameLocked(pf)
	}
	return nil, nil
}
func (r *DatagramReassembler) tryFECRecoveryLocked(pf *pendingFrame) {
	if len(pf.fec) == 0 {
		return
	}
	for gkey, entry := range pf.fec {
		end := int(gkey.start) + int(gkey.count)
		if end > int(pf.fragTotal) {
			delete(pf.fec, gkey)
			continue
		}
		missingCount := 0
		missingIdx := -1
		for i := int(gkey.start); i < end; i++ {
			if pf.frags[i] == nil {
				missingCount++
				missingIdx = i
				if missingCount > 1 {
					break
				}
			}
		}
		if missingCount == 0 {
			delete(pf.fec, gkey)
			continue
		}
		if missingCount != 1 {
			continue
		}
		recLen := entry.xorLen
		for i := int(gkey.start); i < end; i++ {
			if i == missingIdx {
				continue
			}
			recLen ^= uint16(len(pf.frags[i]))
		}
		if int(recLen) > MaxDatagramPayload || int(recLen) > len(entry.payload) {
			delete(pf.fec, gkey)
			continue
		}
		if pf.totalBytes+int(recLen) > r.maxFrameBytes {
			delete(pf.fec, gkey)
			continue
		}
		rec := make([]byte, recLen)
		copy(rec, entry.payload[:recLen])
		for i := int(gkey.start); i < end; i++ {
			if i == missingIdx {
				continue
			}
			f := pf.frags[i]
			n := len(f)
			if n > int(recLen) {
				n = int(recLen)
			}
			xorBytes(rec, f[:n])
		}
		pf.frags[missingIdx] = rec
		pf.totalBytes += len(rec)
		pf.received++
		r.fecRecovered++
		delete(pf.fec, gkey)
	}
}
func (r *DatagramReassembler) finishPendingFrameLocked(pf *pendingFrame) (*ReassembledFrame, []pliNotification) {
	assembled := make([]byte, 0, pf.totalBytes)
	for _, frag := range pf.frags {
		assembled = append(assembled, frag...)
	}
	delete(r.pending, pf.key)
	delete(r.pendingFEC, pf.key.frameID)
	skey := slotKey{displaySlot: pf.key.displaySlot, kind: pf.key.kind}
	done := &ReassembledFrame{Kind: pf.key.kind, FrameID: pf.key.frameID, Flags: pf.flags, DisplaySlot: pf.key.displaySlot, Keyframe: pf.flags&DatagramFlagKeyframe != 0, Payload: assembled}
	plis := r.onFrameCompletedLocked(skey, DatagramHeader{Kind: pf.key.kind, FrameID: pf.key.frameID, Flags: pf.flags, DisplaySlot: pf.key.displaySlot})
	r.completed++
	return done, plis
}
func (r *DatagramReassembler) expireLocked(now time.Time) []pliNotification {
	var plis []pliNotification
	for k, pf := range r.pending {
		timeout := r.frameTimeout
		// Keyframes (IDRs) are 5-10x larger than P-frames; give them generous timeout
		// grace (>=600ms) so congested high-RTT links never expire intact IDRs mid-flight.
		if k.kind == DatagramVideoNALU && pf.flags&DatagramFlagKeyframe != 0 {
			timeout = r.frameTimeout * 4
			if timeout < 600*time.Millisecond {
				timeout = 600 * time.Millisecond
			}
		}
		if now.Sub(pf.firstSeen) >= timeout {
			delete(r.pending, k)
			delete(r.pendingFEC, k.frameID)
			r.markDeadLocked(k, now)
			r.dropped++
			if k.kind == DatagramVideoNALU {
				r.pliTriggered++
				plis = append(plis, pliNotification{displaySlot: k.displaySlot, lostFrameID: k.frameID, reason: "timeout"})
			}
		}
	}
	fecTimeout := r.frameTimeout * 4
	if fecTimeout < 600*time.Millisecond {
		fecTimeout = 600 * time.Millisecond
	}
	for fid, groups := range r.pendingFEC {
		for gkey, e := range groups {
			if now.Sub(e.firstSeen) >= fecTimeout {
				delete(groups, gkey)
			}
		}
		if len(groups) == 0 {
			delete(r.pendingFEC, fid)
		}
	}
	return plis
}
func (r *DatagramReassembler) evictOldestLocked(now time.Time) *pliNotification {
	var oldestKey frameKey
	var oldest *pendingFrame
	for k, pf := range r.pending {
		zzIf(oldest == nil || pf.firstSeen.Before(oldest.firstSeen) || (pf.firstSeen.Equal(oldest.firstSeen) && frameIDLess(k.frameID, oldestKey.frameID)), func() { oldest, oldestKey = pf, k })
	}
	if oldest == nil {
		return nil
	}
	delete(r.pending, oldestKey)
	delete(r.pendingFEC, oldestKey.frameID)
	r.markDeadLocked(oldestKey, now)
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
		if prev := r.lastDoneFrame[skey]; frameIDLess(prev+1, hdr.FrameID) && !hdr.IsKeyframe() {
			lostID := prev + 1
			for k := range r.pending {
				if k.displaySlot == hdr.DisplaySlot && k.kind == DatagramVideoNALU && frameIDLess(k.frameID, hdr.FrameID) {
					delete(r.pending, k)
					delete(r.pendingFEC, k.frameID)
					r.dropped++
				}
			}
			r.pliTriggered++
			plis = append(plis, pliNotification{displaySlot: hdr.DisplaySlot, lostFrameID: lostID, reason: "frame_gap"})
		} else if hdr.IsKeyframe() {
			for k := range r.pending {
				if k.displaySlot == hdr.DisplaySlot && k.kind == DatagramVideoNALU && frameIDLess(k.frameID, hdr.FrameID) {
					delete(r.pending, k)
					delete(r.pendingFEC, k.frameID)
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

package desktop

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var ErrVirtualScreenAsleep = errors.New("virtual screen is asleep")

type PacketKind uint8

const PacketCodecConfig, PacketVideoFrame, PacketStillJPEG PacketKind = 0x01, 0x02, 0x03
const CodecWireH264, CodecWireHEVC, CodecWireJPEG uint8 = 0x01, 0x02, 0x03
const FlagIDR, FlagConfigIncluded, FlagDiscontinuity, FlagRemoteJPEG, FlagIdleHeartbeat uint8 = 0x01, 0x02, 0x04, 0x08, 0x10

type CodecConfigV2 struct {
	Codec, CodecString                                    string
	Description                                           []byte
	ParamSets                                             [][]byte
	Width, Height, LogicalW, LogicalH, LogicalX, LogicalY int
}

func (c CodecConfigV2) EncodePayload() []byte {
	codecStr := c.CodecString
	if len(codecStr) > 255 {
		codecStr = codecStr[:255]
	}
	desc := c.Description
	if len(desc) > 0xFFFF {
		desc = desc[:0xFFFF]
	}
	isHEVC := NormalizeVideoCodec(c.Codec) == "hevc"
	type psItem struct {
		nalType uint8
		data    []byte
	}
	items := make([]psItem, 0, len(c.ParamSets))
	for _, raw := range c.ParamSets {
		ps := stripLeadingStartCode(raw)
		if len(ps) == 0 || len(ps) > 0xFFFF {
			continue
		}
		var nt uint8
		if isHEVC {
			if len(ps) < 2 {
				continue
			}
			nt = (ps[0] >> 1) & 0x3F
		} else {
			nt = ps[0] & 0x1F
		}
		if items = append(items, psItem{nalType: nt, data: ps}); len(items) == 255 {
			break
		}
	}
	size := 1 + len(codecStr) + 2 + len(desc) + 1
	for _, it := range items {
		size += 3 + len(it.data)
	}
	buf := make([]byte, 0, size)
	buf = append(buf, byte(len(codecStr)))
	buf = append(buf, codecStr...)
	buf = append(buf, byte(len(desc)>>8), byte(len(desc)))
	buf = append(buf, desc...)
	buf = append(buf, byte(len(items)))
	for _, it := range items {
		buf = append(buf, it.nalType, byte(len(it.data)>>8), byte(len(it.data)))
		buf = append(buf, it.data...)
	}
	return buf
}

type VideoPacketV2 struct {
	Kind                              PacketKind
	MsgType, Codec, Flags             uint8
	Epoch                             uint16
	Seq                               uint32
	PTSUs                             uint64
	Width, Height, LogicalW, LogicalH uint16
	LogicalX, LogicalY                int16
	Config                            *CodecConfigV2
	Payload                           []byte
}

func (e *Engine) FrameIfAwake(ctx context.Context, maxDim, quality int) (*FrameResult, string, PowerState, error) {
	if e == nil {
		return nil, "", PowerStopped, errors.New("desktop engine unavailable")
	}
	if e.vm != nil {
		if vst := e.vm.Status(); vst.Virtual && vst.PowerState != PowerRunning {
			return nil, "", vst.PowerState, ErrVirtualScreenAsleep
		}
	}
	fr, err := e.Frame(ctx, "", maxDim, quality)
	if err != nil {
		return nil, "", PowerRunning, err
	}
	return fr, FrameHash(fr.JPEGBase64), PowerRunning, nil
}
const (
	fnvOffset64 uint64 = 14695981039346656037
	fnvPrime64  uint64 = 1099511628211
)

func FrameHash(b64 string) string {
	if b64 == "" {
		return ""
	}
	h := fnvOffset64
	for i := 0; i < len(b64); i++ {
		h ^= uint64(b64[i])
		h *= fnvPrime64
	}
	return strconv.FormatUint(h, 16)
}
func FrameBytesHash(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	h := fnvOffset64
	for _, b := range data {
		h ^= uint64(b)
		h *= fnvPrime64
	}
	return strconv.FormatUint(h, 16)
}
func DecodeFrameBytes(fr *FrameResult) ([]byte, error) {
	if fr == nil || fr.JPEGBase64 == "" {
		return nil, errors.New("empty frame")
	}
	return base64.StdEncoding.DecodeString(fr.JPEGBase64)
}

type streamHubKey struct {
	codec, preset string
}

const subQueueDeltaCap = 4

type subQueue struct {
	mu                                 sync.Mutex
	pendingConfig, pendingKey          VideoPacketV2
	hasPendingConfig, hasPendingKey    bool
	deltas                             []VideoPacketV2
	enqueuedAt                         []time.Time
	deltaHead, deltaCount              int
	maxDeltas                          int
	maxFrameAge                        time.Duration
	needIDR, markDiscontinuity, closed bool
	notifyCh                           chan struct{}
	orphanDropped                      atomic.Uint64
	orphanBytesSaved                   atomic.Uint64
	backpressureDrops                  atomic.Uint64
}

func newSubQueue() *subQueue {
	return newSubQueueWithLimits(subQueueDeltaCap, 0)
}

func newSubQueueWithLimits(maxDeltas int, maxFrameAge time.Duration) *subQueue {
	if maxDeltas <= 0 {
		maxDeltas = subQueueDeltaCap
	}
	var enqueuedAt []time.Time
	if maxFrameAge > 0 {
		enqueuedAt = make([]time.Time, maxDeltas)
	}
	return &subQueue{
		deltas:      make([]VideoPacketV2, maxDeltas),
		enqueuedAt:  enqueuedAt,
		maxDeltas:   maxDeltas,
		maxFrameAge: maxFrameAge,
		needIDR:     true,
		notifyCh:    make(chan struct{}, 1),
	}
}
func (q *subQueue) signalLocked() {
	select {
	case q.notifyCh <- struct{}{}:
	default:
	}
}
func (q *subQueue) clearDeltasLocked() {
	if q.deltaCount > 0 {
		n := len(q.deltas)
		for i := 0; i < q.deltaCount; i++ {
			idx := q.deltaHead + i
			if idx >= n {
				idx -= n
			}
			q.deltas[idx] = VideoPacketV2{}
		}
		q.deltaHead = 0
		q.deltaCount = 0
	}
}
func (q *subQueue) SeedReplay(cfg, idr VideoPacketV2, liveAhead bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.pendingConfig, q.hasPendingConfig = cfg, true
	q.pendingKey, q.hasPendingKey = idr, true
	q.clearDeltasLocked()
	q.needIDR = liveAhead
	q.markDiscontinuity = liveAhead
	q.signalLocked()
}
func (q *subQueue) SeedColdReplay(cfg, idr VideoPacketV2) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.pendingConfig, q.hasPendingConfig = cfg, true
	q.pendingKey, q.hasPendingKey = idr, true
	q.clearDeltasLocked()
	q.needIDR = true
	q.markDiscontinuity = false
	q.signalLocked()
}
func (q *subQueue) PushConfig(cfg VideoPacketV2) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	if q.hasPendingKey && q.pendingKey.Epoch != cfg.Epoch {
		q.pendingKey, q.hasPendingKey, q.needIDR = VideoPacketV2{}, false, true
	}
	if q.deltaCount > 0 && q.deltas[q.deltaHead].Epoch != cfg.Epoch {
		q.clearDeltasLocked()
		q.needIDR = true
	}
	q.pendingConfig, q.hasPendingConfig = cfg, true
	q.signalLocked()
}
func (q *subQueue) PushFrame(pkt VideoPacketV2) (needKeyframe bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	if pkt.Flags&FlagIDR != 0 {
		q.clearDeltasLocked()
		if q.markDiscontinuity {
			pkt.Flags |= FlagDiscontinuity
			q.markDiscontinuity = false
		}
		q.pendingKey, q.hasPendingKey, q.needIDR = pkt, true, false
		q.signalLocked()
		return false
	}
	if q.needIDR {
		q.orphanDropped.Add(1)
		q.orphanBytesSaved.Add(uint64(len(pkt.Payload)))
		return false
	}
	var now time.Time
	if q.maxFrameAge > 0 {
		now = time.Now()
		if q.deltaCount > 0 && len(q.enqueuedAt) > 0 && now.Sub(q.enqueuedAt[q.deltaHead]) > q.maxFrameAge {
			var saved uint64
			n := len(q.deltas)
			for i := 0; i < q.deltaCount; i++ {
				idx := q.deltaHead + i
				if idx >= n {
					idx -= n
				}
				saved += uint64(len(q.deltas[idx].Payload))
			}
			saved += uint64(len(pkt.Payload))
			q.orphanDropped.Add(uint64(q.deltaCount + 1))
			q.orphanBytesSaved.Add(saved)
			q.backpressureDrops.Add(1)
			q.clearDeltasLocked()
			q.needIDR, q.markDiscontinuity = true, true
			return true
		}
	}
	capLimit := q.maxDeltas
	if capLimit <= 0 {
		capLimit = subQueueDeltaCap
	}
	if len(q.deltas) < capLimit {
		q.deltas = make([]VideoPacketV2, capLimit)
		if q.maxFrameAge > 0 {
			q.enqueuedAt = make([]time.Time, capLimit)
		}
		q.deltaHead, q.deltaCount = 0, 0
	}
	if q.deltaCount < capLimit {
		tail := q.deltaHead + q.deltaCount
		if tail >= capLimit {
			tail -= capLimit
		}
		q.deltas[tail] = pkt
		if q.maxFrameAge > 0 && len(q.enqueuedAt) == capLimit {
			q.enqueuedAt[tail] = now
		}
		q.deltaCount++
		q.signalLocked()
		return false
	}
	var saved uint64
	for i := 0; i < q.deltaCount; i++ {
		idx := q.deltaHead + i
		if idx >= capLimit {
			idx -= capLimit
		}
		saved += uint64(len(q.deltas[idx].Payload))
	}
	saved += uint64(len(pkt.Payload))
	q.orphanDropped.Add(uint64(q.deltaCount + 1))
	q.orphanBytesSaved.Add(saved)
	q.backpressureDrops.Add(1)
	q.clearDeltasLocked()
	q.needIDR, q.markDiscontinuity = true, true
	return true
}
func (q *subQueue) Pop() (VideoPacketV2, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.hasPendingConfig {
		pkt := q.pendingConfig
		q.pendingConfig, q.hasPendingConfig = VideoPacketV2{}, false
		return pkt, true
	}
	if q.hasPendingKey {
		pkt := q.pendingKey
		q.pendingKey, q.hasPendingKey = VideoPacketV2{}, false
		return pkt, true
	}
	if q.deltaCount > 0 {
		pkt := q.deltas[q.deltaHead]
		q.deltas[q.deltaHead] = VideoPacketV2{}
		q.deltaHead++
		if q.deltaHead >= len(q.deltas) {
			q.deltaHead = 0
		}
		q.deltaCount--
		return pkt, true
	}
	return VideoPacketV2{}, false
}
func (q *subQueue) Close() {
	q.mu.Lock()
	q.closed = true
	q.pendingConfig, q.hasPendingConfig = VideoPacketV2{}, false
	q.pendingKey, q.hasPendingKey = VideoPacketV2{}, false
	q.clearDeltasLocked()
	q.signalLocked()
	q.mu.Unlock()
}

type v1SubQueue struct {
	mu                    sync.Mutex
	pendingKey            H264Chunk
	hasPendingKey         bool
	deltas                [subQueueDeltaCap]H264Chunk
	deltaHead, deltaCount int
	needIDR, closed       bool
	notifyCh              chan struct{}
}

func newV1SubQueue() *v1SubQueue {
	return &v1SubQueue{needIDR: true, notifyCh: make(chan struct{}, 1)}
}
func (q *v1SubQueue) signalLocked() {
	select {
	case q.notifyCh <- struct{}{}:
	default:
	}
}
func (q *v1SubQueue) clearDeltasLocked() {
	for i := 0; i < q.deltaCount; i++ {
		idx := q.deltaHead + i
		if idx >= subQueueDeltaCap {
			idx -= subQueueDeltaCap
		}
		q.deltas[idx] = H264Chunk{}
	}
	q.deltaHead = 0
	q.deltaCount = 0
}
func (q *v1SubQueue) SeedReplay(idr H264Chunk, liveAhead bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.pendingKey, q.hasPendingKey = idr, true
	q.clearDeltasLocked()
	q.needIDR = liveAhead
	q.signalLocked()
}
func (q *v1SubQueue) Push(chunk H264Chunk) (needKeyframe bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	if chunk.Key {
		q.clearDeltasLocked()
		q.pendingKey, q.hasPendingKey, q.needIDR = chunk, true, false
		q.signalLocked()
		return false
	}
	if q.needIDR {
		return false
	}
	if q.deltaCount < subQueueDeltaCap {
		tail := q.deltaHead + q.deltaCount
		if tail >= subQueueDeltaCap {
			tail -= subQueueDeltaCap
		}
		q.deltas[tail] = chunk
		q.deltaCount++
		q.signalLocked()
		return false
	}
	q.clearDeltasLocked()
	q.needIDR = true
	return true
}
func (q *v1SubQueue) Pop() (H264Chunk, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.hasPendingKey {
		c := q.pendingKey
		q.pendingKey, q.hasPendingKey = H264Chunk{}, false
		return c, true
	}
	if q.deltaCount > 0 {
		c := q.deltas[q.deltaHead]
		q.deltas[q.deltaHead] = H264Chunk{}
		q.deltaHead++
		if q.deltaHead >= subQueueDeltaCap {
			q.deltaHead = 0
		}
		q.deltaCount--
		return c, true
	}
	return H264Chunk{}, false
}
func (q *v1SubQueue) Close() {
	q.mu.Lock()
	q.closed = true
	q.pendingKey, q.hasPendingKey = H264Chunk{}, false
	q.clearDeltasLocked()
	q.signalLocked()
	q.mu.Unlock()
}

type streamSubscriber struct {
	id         uint64
	queue      *v1SubQueue
	metaCh     chan H264Meta
	readyCh    chan struct{}
	lastMetaOK bool
}
type streamSubscriberV2 struct {
	id         uint64
	queue      *subQueue
	metaCh     chan H264Meta
	readyCh    chan struct{}
	ctrl       StreamControl
	lastMetaOK bool
}
type subscriberStreamControl struct {
	st    *sharedVideoStream
	subID uint64
}

func (c *subscriberStreamControl) SetBitrate(kbps int) {
	if c == nil || c.st == nil || kbps <= 0 {
		return
	}
	c.st.setSubscriberBitrate(c.subID, kbps)
}
func (c *subscriberStreamControl) ForceKeyframe() {
	if c == nil || c.st == nil {
		return
	}
	c.st.requestKeyframeRateLimited(DefaultExplicitPLIGap)
}

type cachedKeyframeSnapshot struct {
	config VideoPacketV2
	idr    VideoPacketV2
	v1IDR  *H264Chunk
	epoch  uint16
	seq    uint32
}

// StreamHubStats exposes live backpressure, PLI deduplication, and instant-TTFF metrics.
type StreamHubStats struct {
	KeyframeRequests    uint64
	KeyframeCoalesced   uint64
	DroppedFrames       uint64
	OrphanDeltasDropped uint64
	OrphanBytesSaved    uint64
	InstantTTFFHits     uint64
	InputWakes          uint64
}

type sharedVideoStream struct {
	key                 streamHubKey
	gen                 uint64
	mu                  sync.Mutex
	subs                map[uint64]*streamSubscriber
	subsV2              map[uint64]*streamSubscriberV2
	subBitrates         map[uint64]int
	appliedBitrate      int
	meta                *H264Meta
	ctrl                StreamControl
	cancel              context.CancelFunc
	done                chan struct{}
	err                 error
	restarted           atomic.Bool
	keyGate             *KeyframeGate
	lastKeyReqAt        time.Time
	keyframeReqs        atomic.Uint64
	droppedFrames       atomic.Uint64
	orphanDeltasDropped atomic.Uint64
	orphanBytesSaved    atomic.Uint64
	graceTimer          *time.Timer
	streamEpoch         uint16
	lastSeq             uint32
	lastConfigKey       string
	lastConfig, lastIDR *VideoPacketV2
	lastIDRSeq          uint32
	lastV1IDR           *H264Chunk
	lastV1IDRSeq        uint32
	latestSnap          atomic.Pointer[cachedKeyframeSnapshot]
}
type coldStreamSnapshot struct {
	meta       H264Meta
	config     VideoPacketV2
	idr        VideoPacketV2
	v1IDR      *H264Chunk
	epoch      uint16
	capturedAt time.Time
}

type StreamHub struct {
	mu                       sync.Mutex
	nextID                   uint64
	nextStreamGen            uint64
	minValidGen              uint64
	streams                  map[streamHubKey]*sharedVideoStream
	latestGen                map[streamHubKey]uint64
	coldSnapshots            map[streamHubKey]coldStreamSnapshot
	startFn                  func(ctx context.Context, preset, codec string, onMeta func(H264Meta) error, onReady func(StreamControl), onChunk func(H264Chunk) error) error
	grace, firstFrameTimeout time.Duration
	coldSnapshotTTL          time.Duration
	maxQueueDeltas           int
	maxQueueAge              time.Duration
	keyframeMinInterval      time.Duration
	instantTTFFHits          atomic.Uint64
	lastInputWakeNs          atomic.Int64
	inputWakes               atomic.Uint64
}

func NewStreamHub(startFn func(ctx context.Context, preset, codec string, onMeta func(H264Meta) error, onReady func(StreamControl), onChunk func(H264Chunk) error) error) *StreamHub {
	return &StreamHub{
		streams:             make(map[streamHubKey]*sharedVideoStream),
		latestGen:           make(map[streamHubKey]uint64),
		coldSnapshots:       make(map[streamHubKey]coldStreamSnapshot),
		startFn:             startFn,
		grace:               0,
		firstFrameTimeout:   DefaultFirstFrameWatchdog,
		maxQueueDeltas:      subQueueDeltaCap,
		keyframeMinInterval: DefaultBackpressurePLIGap,
	}
}

// SetMaxQueueDeltas configures the bounded per-subscriber delta frame queue cap.
func (h *StreamHub) SetMaxQueueDeltas(n int) {
	if h == nil || n <= 0 {
		return
	}
	h.mu.Lock()
	h.maxQueueDeltas = n
	h.mu.Unlock()
}

// SetMaxQueueAge configures the maximum age a P-frame may sit queued before
// smart drop-to-IDR triggers. Zero disables age-based eviction.
func (h *StreamHub) SetMaxQueueAge(d time.Duration) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.maxQueueAge = d
	h.mu.Unlock()
}

// SetKeyframeMinInterval configures the minimum deduplicated PLI cooldown.
func (h *StreamHub) SetKeyframeMinInterval(d time.Duration) {
	if h == nil || d <= 0 {
		return
	}
	h.mu.Lock()
	h.keyframeMinInterval = d
	for _, st := range h.streams {
		st.keyGate.SetMinGap(d)
	}
	h.mu.Unlock()
}

// HasCachedKeyframe reports whether an atomic SPS/PPS + IDR snapshot is ready
// for instant TTFF on the given (preset, codec) stream.
func (h *StreamHub) HasCachedKeyframe(preset, codec string) bool {
	if h == nil {
		return false
	}
	presetName, _ := ResolveVideoPreset(preset)
	codecName := NormalizeVideoCodec(codec)
	key := streamHubKey{codec: codecName, preset: presetName}
	h.mu.Lock()
	st := h.streams[key]
	_, coldOK := h.validColdSnapshotLocked(key)
	h.mu.Unlock()
	if st != nil && st.latestSnap.Load() != nil {
		return true
	}
	return coldOK
}

// NotifyInputActivity immediately wakes any active damage-driven capture stream
// (rate-limited to at most once per 16ms via lock-free atomic debounce) so HID
// mouse/scroll/key events wake capture/encoding back to full 60fps in <16ms.
func (h *StreamHub) NotifyInputActivity() {
	if h == nil {
		return
	}
	nowNs := time.Now().UnixNano()
	prevNs := h.lastInputWakeNs.Load()
	if prevNs > 0 && nowNs-prevNs < int64(16*time.Millisecond) {
		return
	}
	if !h.lastInputWakeNs.CompareAndSwap(prevNs, nowNs) {
		return
	}
	h.mu.Lock()
	if len(h.streams) == 0 {
		h.mu.Unlock()
		return
	}
	streams := make([]*sharedVideoStream, 0, len(h.streams))
	for _, st := range h.streams {
		streams = append(streams, st)
	}
	h.mu.Unlock()
	for _, st := range streams {
		st.mu.Lock()
		ctrl := st.ctrl
		st.mu.Unlock()
		if waker, ok := ctrl.(InputActivityWaker); ok && waker != nil {
			h.inputWakes.Add(1)
			waker.WakeCapture()
		}
	}
}

// Stats returns aggregate backpressure, PLI deduplication, and instant-TTFF counters.
func (h *StreamHub) Stats() StreamHubStats {
	if h == nil {
		return StreamHubStats{}
	}
	var out StreamHubStats
	out.InstantTTFFHits = h.instantTTFFHits.Load()
	out.InputWakes = h.inputWakes.Load()
	h.mu.Lock()
	streams := make([]*sharedVideoStream, 0, len(h.streams))
	for _, st := range h.streams {
		streams = append(streams, st)
	}
	h.mu.Unlock()
	for _, st := range streams {
		sent, coalesced := st.keyGate.Stats()
		out.KeyframeRequests += sent
		out.KeyframeCoalesced += coalesced
		out.DroppedFrames += st.droppedFrames.Load()
		out.OrphanDeltasDropped += st.orphanDeltasDropped.Load()
		out.OrphanBytesSaved += st.orphanBytesSaved.Load()
		st.mu.Lock()
		for _, sub := range st.subsV2 {
			out.OrphanDeltasDropped += sub.queue.orphanDropped.Load()
			out.OrphanBytesSaved += sub.queue.orphanBytesSaved.Load()
		}
		st.mu.Unlock()
	}
	return out
}
func (h *StreamHub) SetColdSnapshotTTL(d time.Duration) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.coldSnapshotTTL = d
	if d <= 0 {
		h.nextStreamGen++
		h.minValidGen = h.nextStreamGen
		clear(h.coldSnapshots)
	}
	h.mu.Unlock()
}
func (h *StreamHub) isLatestStreamGenLocked(key streamHubKey, gen uint64) bool {
	if gen == 0 || gen < h.minValidGen {
		return false
	}
	return gen >= h.latestGen[key]
}
func (h *StreamHub) saveColdSnapshotLocked(key streamHubKey, st *sharedVideoStream) {
	if h.coldSnapshotTTL <= 0 || st == nil || st.restarted.Load() || (st.err != nil && !errors.Is(st.err, context.Canceled)) {
		return
	}
	if !h.isLatestStreamGenLocked(key, st.gen) {
		return
	}
	if st.meta == nil || st.lastConfig == nil || st.lastIDR == nil {
		return
	}
	cfgCopy := *st.lastConfig
	cfgCopy.Payload = append([]byte(nil), st.lastConfig.Payload...)
	idrCopy := *st.lastIDR
	idrCopy.Payload = append([]byte(nil), st.lastIDR.Payload...)
	var v1Copy *H264Chunk
	if st.lastV1IDR != nil {
		c := *st.lastV1IDR
		if len(c.Data) > 0 {
			c.Data = append([]byte(nil), c.Data...)
		}
		if len(c.AVCCData) > 0 {
			c.AVCCData = append([]byte(nil), c.AVCCData...)
		}
		v1Copy = &c
	}
	ep := st.streamEpoch
	if ep == 0 {
		ep = 1
	}
	if h.coldSnapshots == nil {
		h.coldSnapshots = make(map[streamHubKey]coldStreamSnapshot)
	}
	h.coldSnapshots[key] = coldStreamSnapshot{
		meta:       *st.meta,
		config:     cfgCopy,
		idr:        idrCopy,
		v1IDR:      v1Copy,
		epoch:      ep,
		capturedAt: time.Now(),
	}
}
func (h *StreamHub) validColdSnapshotLocked(key streamHubKey) (coldStreamSnapshot, bool) {
	if h.coldSnapshotTTL <= 0 || len(h.coldSnapshots) == 0 {
		return coldStreamSnapshot{}, false
	}
	snap, ok := h.coldSnapshots[key]
	if !ok {
		return coldStreamSnapshot{}, false
	}
	if time.Since(snap.capturedAt) > h.coldSnapshotTTL {
		delete(h.coldSnapshots, key)
		return coldStreamSnapshot{}, false
	}
	return snap, true
}
func (h *StreamHub) validColdSnapshotForSubscribeLocked(key streamHubKey) (coldStreamSnapshot, bool) {
	if snap, ok := h.validColdSnapshotLocked(key); ok {
		return snap, true
	}
	if h.coldSnapshotTTL <= 0 || len(h.coldSnapshots) == 0 {
		return coldStreamSnapshot{}, false
	}
	// Cross-preset same-codec bootstrap fallback: any fresh cached IDR of the
	// same codec lets the viewer paint Frame-0 in <10ms while the live encoder
	// for the exact requested preset boots and takes over with a bumped epoch.
	var best coldStreamSnapshot
	var found bool
	now := time.Now()
	for k, snap := range h.coldSnapshots {
		if now.Sub(snap.capturedAt) > h.coldSnapshotTTL {
			delete(h.coldSnapshots, k)
			continue
		}
		if k.codec != key.codec {
			continue
		}
		if !found || snap.capturedAt.After(best.capturedAt) {
			best = snap
			found = true
		}
	}
	return best, found
}
func (h *StreamHub) SetFirstFrameTimeout(d time.Duration) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.firstFrameTimeout = d
	h.mu.Unlock()
}
func (h *StreamHub) SetGracePeriod(d time.Duration) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.grace = d
	h.mu.Unlock()
}
func (h *StreamHub) ActiveStreamCount() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.streams)
}
func (h *StreamHub) RestartAll() {
	if h == nil {
		return
	}
	h.mu.Lock()
	list := make([]*sharedVideoStream, 0, len(h.streams))
	for k, st := range h.streams {
		list = append(list, st)
		delete(h.streams, k)
	}
	h.nextStreamGen++
	h.minValidGen = h.nextStreamGen
	clear(h.coldSnapshots)
	h.mu.Unlock()
	for _, st := range list {
		st.restarted.Store(true)
		st.mu.Lock()
		if st.graceTimer != nil {
			st.graceTimer.Stop()
			st.graceTimer = nil
		}
		cancel := st.cancel
		st.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
}
func (h *StreamHub) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	list := make([]*sharedVideoStream, 0, len(h.streams))
	for k, st := range h.streams {
		list = append(list, st)
		delete(h.streams, k)
	}
	h.nextStreamGen++
	h.minValidGen = h.nextStreamGen
	clear(h.coldSnapshots)
	h.mu.Unlock()
	for _, st := range list {
		st.mu.Lock()
		if st.graceTimer != nil {
			st.graceTimer.Stop()
			st.graceTimer = nil
		}
		cancel := st.cancel
		st.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
}
func (h *StreamHub) getOrCreateStreamLocked(key streamHubKey) (*sharedVideoStream, context.Context, bool) {
	st := h.streams[key]
	if st != nil {
		return st, nil, false
	}
	if h.grace > presetSwitchStreamHubGrace {
		for otherKey, other := range h.streams {
			if otherKey == key {
				continue
			}
			other.mu.Lock()
			if len(other.subs) == 0 && len(other.subsV2) == 0 && other.graceTimer != nil {
				if other.graceTimer.Stop() {
					other.graceTimer.Reset(presetSwitchStreamHubGrace)
				}
			}
			other.mu.Unlock()
		}
	}
	sctx, scancel := context.WithCancel(context.Background())
	h.nextStreamGen++
	if h.latestGen == nil {
		h.latestGen = make(map[streamHubKey]uint64)
	}
	h.latestGen[key] = h.nextStreamGen
	minGap := h.keyframeMinInterval
	if minGap <= 0 {
		minGap = DefaultBackpressurePLIGap
	}
	st = &sharedVideoStream{
		key:         key,
		gen:         h.nextStreamGen,
		subs:        make(map[uint64]*streamSubscriber),
		subsV2:      make(map[uint64]*streamSubscriberV2),
		subBitrates: make(map[uint64]int),
		cancel:      scancel,
		done:        make(chan struct{}),
		keyGate:     NewKeyframeGate(minGap, max(DefaultPLIInFlightCooldown, minGap*2)),
	}
	h.streams[key] = st
	return st, sctx, true
}
func (h *StreamHub) Subscribe(ctx context.Context, preset, codec string, onMeta func(H264Meta) error, onReady func(StreamControl), onChunk func(H264Chunk) error) error {
	if h == nil || h.startFn == nil {
		return errors.New("stream hub unavailable")
	}
	presetName, _ := ResolveVideoPreset(preset)
	codecName := NormalizeVideoCodec(codec)
	key, sub := streamHubKey{codec: codecName, preset: presetName}, &streamSubscriber{queue: newV1SubQueue(), metaCh: make(chan H264Meta, 1), readyCh: make(chan struct{}, 1)}
	h.mu.Lock()
	h.nextID++
	sub.id = h.nextID
	st, sctx, created := h.getOrCreateStreamLocked(key)
	st.mu.Lock()
	if st.graceTimer != nil {
		st.graceTimer.Stop()
		st.graceTimer = nil
	}
	st.subs[sub.id] = sub
	cachedMeta, cachedCtrl, needLiveIDR := st.meta, st.ctrl, false
	if st.lastV1IDR != nil {
		replayChunk := *st.lastV1IDR
		if len(replayChunk.Data) == 0 && len(replayChunk.AVCCData) > 0 {
			replayChunk.Data = avccToAnnexB(replayChunk.AVCCData, replayChunk.ParamSets)
		}
		liveAhead := st.lastSeq > st.lastV1IDRSeq
		sub.queue.SeedReplay(replayChunk, liveAhead)
		needLiveIDR = liveAhead
	} else if snap, ok := h.validColdSnapshotLocked(key); ok && snap.v1IDR != nil {
		if st.streamEpoch < snap.epoch {
			st.streamEpoch = snap.epoch
		}
		if cachedMeta == nil {
			m := snap.meta
			cachedMeta = &m
		}
		replayChunk := *snap.v1IDR
		if len(replayChunk.Data) == 0 && len(replayChunk.AVCCData) > 0 {
			replayChunk.Data = avccToAnnexB(replayChunk.AVCCData, replayChunk.ParamSets)
		}
		sub.queue.SeedReplay(replayChunk, true)
	} else if !created && cachedCtrl != nil {
		needLiveIDR = true
	}
	st.mu.Unlock()
	if created {
		go h.runShared(sctx, st)
	}
	h.mu.Unlock()
	defer func() {
		sub.queue.Close()
		h.unsubscribe(key, st, sub.id)
	}()
	readySent := false
	if cachedMeta != nil && onMeta != nil {
		if err := onMeta(*cachedMeta); err != nil {
			return err
		}
		sub.lastMetaOK = true
	}
	if cachedCtrl != nil && onReady != nil {
		readySent = true
		onReady(cachedCtrl)
	}
	if needLiveIDR {
		st.requestKeyframeRateLimited(DefaultExplicitPLIGap)
	}
	deliverPending := func() error {
		for {
			chunk, ok := sub.queue.Pop()
			if !ok {
				return nil
			}
			if !sub.lastMetaOK || (!readySent && onReady != nil) {
				st.mu.Lock()
				m, ctrl := st.meta, st.ctrl
				st.mu.Unlock()
				if !sub.lastMetaOK && m != nil && onMeta != nil {
					if err := onMeta(*m); err != nil {
						return err
					}
					sub.lastMetaOK = true
				}
				if !readySent && ctrl != nil && onReady != nil {
					readySent = true
					onReady(ctrl)
				}
			}
			if onChunk != nil {
				if err := onChunk(chunk); err != nil {
					return err
				}
			}
		}
	}
	if err := deliverPending(); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-st.done:
			st.mu.Lock()
			err := st.err
			st.mu.Unlock()
			return err
		case meta := <-sub.metaCh:
			if onMeta != nil {
				if err := onMeta(meta); err != nil {
					return err
				}
			}
			sub.lastMetaOK = true
			st.mu.Lock()
			ctrl := st.ctrl
			st.mu.Unlock()
			if !readySent && ctrl != nil && onReady != nil {
				readySent = true
				onReady(ctrl)
			}
		case <-sub.readyCh:
			if !readySent && onReady != nil {
				st.mu.Lock()
				ctrl := st.ctrl
				st.mu.Unlock()
				if ctrl != nil {
					readySent = true
					onReady(ctrl)
				}
			}
		case <-sub.queue.notifyCh:
			if err := deliverPending(); err != nil {
				return err
			}
		}
	}
}
// Prewarm captures a single bootstrap IDR for (preset, codec) into the cold
// snapshot cache and immediately stops the underlying capture session (skipping
// the idle grace timer) if no real viewer attached in the meantime. Subsequent
// SubscribeV2 calls receive onMeta + Frame-0 CodecConfig/IDR in <10ms while the
// live encoder boots asynchronously.
func (h *StreamHub) Prewarm(ctx context.Context, preset, codec string) error {
	if h == nil || h.startFn == nil {
		return errors.New("stream hub unavailable")
	}
	presetName, _ := ResolveVideoPreset(preset)
	codecName := NormalizeVideoCodec(codec)
	key := streamHubKey{codec: codecName, preset: presetName}

	h.mu.Lock()
	if h.coldSnapshotTTL <= 0 {
		h.coldSnapshotTTL = defaultColdSnapshotTTL
	}
	if _, ok := h.validColdSnapshotLocked(key); ok {
		h.mu.Unlock()
		return nil
	}
	if st := h.streams[key]; st != nil && st.latestSnap.Load() != nil {
		h.mu.Unlock()
		return nil
	}
	h.mu.Unlock()

	prewarmCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	gotIDR := false
	err := h.subscribeV2Internal(prewarmCtx, presetName, codecName, true, nil, nil, func(pkt VideoPacketV2) error {
		if pkt.Kind == PacketVideoFrame && pkt.Flags&FlagIDR != 0 {
			gotIDR = true
			cancel()
			return context.Canceled
		}
		return nil
	})
	if gotIDR {
		return nil
	}
	return err
}
func (h *StreamHub) SubscribeV2(ctx context.Context, preset, codec string, onMeta func(H264Meta) error, onReady func(StreamControl), onPacket func(VideoPacketV2) error) error {
	return h.subscribeV2Internal(ctx, preset, codec, false, onMeta, onReady, onPacket)
}
func (h *StreamHub) subscribeV2Internal(ctx context.Context, preset, codec string, skipGraceOnUnsub bool, onMeta func(H264Meta) error, onReady func(StreamControl), onPacket func(VideoPacketV2) error) error {
	if h == nil || h.startFn == nil {
		return errors.New("stream hub unavailable")
	}
	presetName, _ := ResolveVideoPreset(preset)
	codecName := NormalizeVideoCodec(codec)
	h.mu.Lock()
	maxDeltas, maxAge := h.maxQueueDeltas, h.maxQueueAge
	key, sub := streamHubKey{codec: codecName, preset: presetName}, &streamSubscriberV2{queue: newSubQueueWithLimits(maxDeltas, maxAge), metaCh: make(chan H264Meta, 1), readyCh: make(chan struct{}, 1)}
	h.nextID++
	sub.id = h.nextID
	st, sctx, created := h.getOrCreateStreamLocked(key)
	sub.ctrl = &subscriberStreamControl{st: st, subID: sub.id}
	st.mu.Lock()
	if st.graceTimer != nil {
		st.graceTimer.Stop()
		st.graceTimer = nil
	}
	st.subsV2[sub.id] = sub
	cachedMeta, hasBackendCtrl, needLiveIDR := st.meta, st.ctrl != nil, false
	if snap := st.latestSnap.Load(); snap != nil {
		replayIDR := snap.idr
		replayIDR.Flags |= FlagIdleHeartbeat
		liveAhead := st.lastSeq > snap.seq
		sub.queue.SeedReplay(snap.config, replayIDR, liveAhead)
		needLiveIDR = liveAhead
		if !skipGraceOnUnsub {
			h.instantTTFFHits.Add(1)
		}
	} else if st.lastConfig != nil && st.lastIDR != nil {
		replayIDR := *st.lastIDR
		replayIDR.Flags |= FlagIdleHeartbeat
		liveAhead := st.lastSeq > st.lastIDRSeq
		sub.queue.SeedReplay(*st.lastConfig, replayIDR, liveAhead)
		needLiveIDR = liveAhead
		if !skipGraceOnUnsub {
			h.instantTTFFHits.Add(1)
		}
	} else if !skipGraceOnUnsub {
		if snap, ok := h.validColdSnapshotForSubscribeLocked(key); ok {
			if st.streamEpoch < snap.epoch {
				st.streamEpoch = snap.epoch
			}
			if cachedMeta == nil {
				m := snap.meta
				if m.Preset != "" && m.Preset != presetName {
					m.Preset = presetName
				}
				cachedMeta = &m
			}
			replayIDR := snap.idr
			replayIDR.Flags |= FlagIdleHeartbeat
			sub.queue.SeedColdReplay(snap.config, replayIDR)
			h.instantTTFFHits.Add(1)
		} else if !created && hasBackendCtrl {
			needLiveIDR = true
		}
	} else if !created && hasBackendCtrl {
		needLiveIDR = true
	}
	st.mu.Unlock()
	if created {
		go h.runShared(sctx, st)
	}
	h.mu.Unlock()
	defer func() {
		sub.queue.Close()
		h.unsubscribeWithGrace(key, st, sub.id, !skipGraceOnUnsub)
	}()
	readySent := false
	if cachedMeta != nil && onMeta != nil {
		if err := onMeta(*cachedMeta); err != nil {
			return err
		}
		sub.lastMetaOK = true
	}
	if hasBackendCtrl && onReady != nil {
		readySent = true
		onReady(sub.ctrl)
	}
	if needLiveIDR {
		st.requestKeyframeRateLimited(DefaultExplicitPLIGap)
	}
	deliverPending := func() error {
		for {
			pkt, ok := sub.queue.Pop()
			if !ok {
				return nil
			}
			if !sub.lastMetaOK || (!readySent && onReady != nil) {
				st.mu.Lock()
				m, hasCtrl := st.meta, st.ctrl != nil
				st.mu.Unlock()
				if !sub.lastMetaOK && m != nil && onMeta != nil {
					if err := onMeta(*m); err != nil {
						return err
					}
					sub.lastMetaOK = true
				}
				if hasCtrl && !readySent && onReady != nil {
					readySent = true
					onReady(sub.ctrl)
				}
			}
			if onPacket != nil {
				if err := onPacket(pkt); err != nil {
					return err
				}
			}
		}
	}
	if err := deliverPending(); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-st.done:
			st.mu.Lock()
			err := st.err
			st.mu.Unlock()
			return err
		case meta := <-sub.metaCh:
			if onMeta != nil {
				if err := onMeta(meta); err != nil {
					return err
				}
			}
			sub.lastMetaOK = true
			st.mu.Lock()
			hasCtrl := st.ctrl != nil
			st.mu.Unlock()
			if hasCtrl && !readySent && onReady != nil {
				readySent = true
				onReady(sub.ctrl)
			}
		case <-sub.readyCh:
			if !readySent && onReady != nil {
				st.mu.Lock()
				hasCtrl := st.ctrl != nil
				st.mu.Unlock()
				if hasCtrl {
					readySent = true
					onReady(sub.ctrl)
				}
			}
		case <-sub.queue.notifyCh:
			if err := deliverPending(); err != nil {
				return err
			}
		}
	}
}
func (st *sharedVideoStream) setSubscriberBitrate(subID uint64, kbps int) {
	floorKbps, _, ceilKbps := PresetBitrateBounds(st.key.preset)
	if (st.key.preset == "low" || st.key.preset == "preview") && floorKbps > ExtremeFloorBitrateKbps {
		floorKbps = ExtremeFloorBitrateKbps
	}
	if st.key.preset == "ultra" && floorKbps > 8000 {
		floorKbps = 8000
	}
	kbps = max(kbps, floorKbps)
	kbps = min(kbps, ceilKbps)
	st.mu.Lock()
	if _, ok := st.subsV2[subID]; !ok {
		st.mu.Unlock()
		return
	}
	st.subBitrates[subID] = kbps
	ctrl, target, apply := st.computeTargetBitrateLocked()
	st.mu.Unlock()
	if apply && ctrl != nil {
		ctrl.SetBitrate(target)
	}
}
func (st *sharedVideoStream) computeTargetBitrateLocked() (StreamControl, int, bool) {
	if st.ctrl == nil || len(st.subBitrates) == 0 {
		return nil, 0, false
	}
	target := 0
	for _, want := range st.subBitrates {
		if want > target {
			target = want
		}
	}
	if target <= 0 || target == st.appliedBitrate {
		return nil, 0, false
	}
	st.appliedBitrate = target
	return st.ctrl, target, true
}
func (st *sharedVideoStream) requestKeyframeRateLimited(minGap time.Duration) {
	st.mu.Lock()
	ctrl := st.ctrl
	st.mu.Unlock()
	if ctrl == nil {
		return
	}
	now := time.Now()
	if st.keyGate != nil {
		if !st.keyGate.Request(now, minGap) {
			return
		}
		st.keyframeReqs.Add(1)
		ctrl.ForceKeyframe()
		return
	}
	st.mu.Lock()
	if !st.lastKeyReqAt.IsZero() && now.Sub(st.lastKeyReqAt) < minGap {
		st.mu.Unlock()
		return
	}
	st.lastKeyReqAt = now
	st.mu.Unlock()
	ctrl.ForceKeyframe()
}
func clampUint16(v int) uint16 {
	if v <= 0 {
		return 0
	}
	if v > math.MaxUint16 {
		return math.MaxUint16
	}
	return uint16(v)
}
func clampInt16(v int) int16 {
	if v < math.MinInt16 {
		return math.MinInt16
	}
	if v > math.MaxInt16 {
		return math.MaxInt16
	}
	return int16(v)
}
func codecWireID(codec string) uint8 {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "hevc", "h265", "h.265":
		return CodecWireHEVC
	case "jpeg", "mjpeg":
		return CodecWireJPEG
	default:
		return CodecWireH264
	}
}
func buildConfigV2(codecName string, meta *H264Meta, paramSets [][]byte, codecDesc []byte) CodecConfigV2 {
	isHEVC, cfg := NormalizeVideoCodec(codecName) == "hevc", CodecConfigV2{Codec: codecName}
	if meta != nil {
		cfg.Width, cfg.Height, cfg.LogicalW = meta.Width, meta.Height, int(math.Round(meta.LogicalWidth))
		cfg.LogicalH, cfg.LogicalX, cfg.LogicalY = int(math.Round(meta.LogicalHeight)), int(math.Round(meta.LogicalX)), int(math.Round(meta.LogicalY))
	}
	if len(paramSets) > 0 {
		cfg.ParamSets = make([][]byte, 0, len(paramSets))
		for _, ps := range paramSets {
			if len(ps) > 0 {
				cfg.ParamSets = append(cfg.ParamSets, append([]byte(nil), ps...))
			}
		}
	}
	if isHEVC {
		var vps, sps, pps []byte
		for _, ps := range cfg.ParamSets {
			clean := stripLeadingStartCode(ps)
			if len(clean) < 2 {
				continue
			}
			switch (clean[0] >> 1) & 0x3F {
			case 32:
				vps = clean
			case 33:
				sps = clean
			case 34:
				pps = clean
			}
		}
		if len(codecDesc) > 0 {
			cfg.Description = append([]byte(nil), codecDesc...)
			if cs, err := ParseCodecStringFromHVCC(codecDesc); err == nil {
				cfg.CodecString = cs
			}
		}
		if len(sps) > 0 && len(pps) > 0 {
			if built, cs, err := BuildHVCCConfig(vps, sps, pps); err == nil {
				if len(cfg.Description) == 0 {
					cfg.Description = built
				}
				cfg.CodecString = cmp.Or(cfg.CodecString, cs)
			}
		}
		cfg.CodecString = cmp.Or(cfg.CodecString, "hvc1.1.6.L120.90")
		return cfg
	}
	var sps, pps []byte
	for _, ps := range cfg.ParamSets {
		clean := stripLeadingStartCode(ps)
		if len(clean) == 0 {
			continue
		}
		switch clean[0] & 0x1F {
		case 7:
			sps = clean
		case 8:
			pps = clean
		}
	}
	if len(codecDesc) > 0 {
		cfg.Description = append([]byte(nil), codecDesc...)
		if cs, err := ParseCodecStringFromAVCC(codecDesc); err == nil {
			cfg.CodecString = cs
		}
	}
	if len(sps) > 0 && len(pps) > 0 {
		if built, cs, err := BuildAVCCConfig(sps, pps); err == nil {
			if len(cfg.Description) == 0 {
				cfg.Description = built
			}
			cfg.CodecString = cmp.Or(cfg.CodecString, cs)
		}
	}
	cfg.CodecString = cmp.Or(cfg.CodecString, "avc1.640028")
	return cfg
}
func configFingerprint(codecName string, meta *H264Meta, paramSets [][]byte, codecDesc []byte) string {
	total := len(codecName) + 1 + 4 + len(codecDesc)
	if meta != nil {
		total += 64
	}
	for _, ps := range paramSets {
		total += 4 + len(ps)
	}
	var b strings.Builder
	b.Grow(total)
	b.WriteString(codecName)
	b.WriteByte('|')
	var numBuf [24]byte
	if meta != nil {
		b.Write(strconv.AppendInt(numBuf[:0], int64(meta.Width), 10))
		b.WriteByte('x')
		b.Write(strconv.AppendInt(numBuf[:0], int64(meta.Height), 10))
		b.WriteByte('@')
		b.Write(strconv.AppendInt(numBuf[:0], int64(math.Round(meta.LogicalX)), 10))
		b.WriteByte(',')
		b.Write(strconv.AppendInt(numBuf[:0], int64(math.Round(meta.LogicalY)), 10))
		b.WriteByte(',')
		b.Write(strconv.AppendInt(numBuf[:0], int64(math.Round(meta.LogicalWidth)), 10))
		b.WriteByte(',')
		b.Write(strconv.AppendInt(numBuf[:0], int64(math.Round(meta.LogicalHeight)), 10))
		b.WriteByte('|')
	}
	var lbuf [4]byte
	binary.BigEndian.PutUint32(lbuf[:], uint32(len(codecDesc)))
	b.Write(lbuf[:])
	b.Write(codecDesc)
	for _, ps := range paramSets {
		binary.BigEndian.PutUint32(lbuf[:], uint32(len(ps)))
		b.Write(lbuf[:])
		b.Write(ps)
	}
	return b.String()
}

type lazyAnnexBCtxKey struct{}

func withLazyAnnexB(ctx context.Context) context.Context {
	return context.WithValue(ctx, lazyAnnexBCtxKey{}, true)
}
func lazyAnnexBFromContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(lazyAnnexBCtxKey{}).(bool)
	return v
}
func (h *StreamHub) runShared(ctx context.Context, st *sharedVideoStream) {
	defer func() {
		h.mu.Lock()
		if h.streams[st.key] == st {
			delete(h.streams, st.key)
		}
		h.mu.Unlock()
		close(st.done)
	}()
	h.mu.Lock()
	ffTimeout := h.firstFrameTimeout
	h.mu.Unlock()
	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()
	firstFrameCh := make(chan struct{})
	var firstFrameOnce sync.Once
	var stalled atomic.Bool
	if ffTimeout > 0 {
		go func() {
			timer := time.NewTimer(ffTimeout)
			defer timer.Stop()
			select {
			case <-firstFrameCh:
				return
			case <-runCtx.Done():
				return
			case <-timer.C:
				stalled.Store(true)
				runCancel()
			}
		}()
	}
	err := h.startFn(withLazyAnnexB(runCtx), st.key.preset, st.key.codec, func(meta H264Meta) error {
		m := meta
		st.mu.Lock()
		st.meta = &m
		for _, sub := range st.subs {
			select {
			case sub.metaCh <- m:
			default:
			}
		}
		for _, sub := range st.subsV2 {
			select {
			case sub.metaCh <- m:
			default:
			}
		}
		st.mu.Unlock()
		return nil
	},
		func(ctrl StreamControl) {
			st.mu.Lock()
			st.ctrl = ctrl
			for _, sub := range st.subs {
				select {
				case sub.readyCh <- struct{}{}:
				default:
				}
			}
			for _, sub := range st.subsV2 {
				select {
				case sub.readyCh <- struct{}{}:
				default:
				}
			}
			_, target, apply := st.computeTargetBitrateLocked()
			st.mu.Unlock()
			if apply && ctrl != nil {
				ctrl.SetBitrate(target)
			}
		},
		func(chunk H264Chunk) error {
			if runCtx.Err() != nil {
				return runCtx.Err()
			}
			firstFrameOnce.Do(func() { close(firstFrameCh) })
			st.mu.Lock()
			metaCopy, codecName := st.meta, st.key.codec
			if metaCopy != nil && metaCopy.Codec != "" {
				codecName = NormalizeVideoCodec(metaCopy.Codec)
			}
			isHEVC, avcc, paramSets, codecDesc, isKey := codecName == "hevc", chunk.AVCCData, chunk.ParamSets, chunk.CodecDesc, chunk.Key
			if len(avcc) == 0 && len(chunk.Data) > 0 {
				var extractedPS [][]byte
				var hasIDR bool
				if avcc, extractedPS, hasIDR = AnnexBToAVCC(chunk.Data, isHEVC); len(paramSets) == 0 && len(extractedPS) > 0 {
					paramSets = extractedPS
				}
				if hasIDR {
					isKey = true
				}
				if len(avcc) == 0 {
					avcc = make([]byte, 4+len(chunk.Data))
					binary.BigEndian.PutUint32(avcc[:4], uint32(len(chunk.Data)))
					copy(avcc[4:], chunk.Data)
				}
			}
			ptsUs := chunk.PTSUs
			if ptsUs == 0 {
				ptsUs = uint64(time.Now().UnixMicro())
			}
			var w, hgt, lw, lh uint16
			var lx, ly int16
			if metaCopy != nil {
				w = clampUint16(metaCopy.Width)
				hgt = clampUint16(metaCopy.Height)
				lw = clampUint16(int(math.Round(metaCopy.LogicalWidth)))
				lh = clampUint16(int(math.Round(metaCopy.LogicalHeight)))
				lx = clampInt16(int(math.Round(metaCopy.LogicalX)))
				ly = clampInt16(int(math.Round(metaCopy.LogicalY)))
			}
			wireCodec, needNewEpoch := codecWireID(codecName), false
			if isKey {
				fp := configFingerprint(codecName, metaCopy, paramSets, codecDesc)
				if st.streamEpoch == 0 || st.lastConfig == nil {
					needNewEpoch = true
				} else if (len(paramSets) > 0 || len(codecDesc) > 0) && fp != st.lastConfigKey {
					needNewEpoch = true
				} else if metaCopy != nil && (int(st.lastConfig.Width) != metaCopy.Width || int(st.lastConfig.Height) != metaCopy.Height) {
					needNewEpoch = true
				}
				if needNewEpoch {
					st.streamEpoch++
					if st.streamEpoch == 0 {
						st.streamEpoch = 1
					}
					st.lastSeq = 1
					cfgV2 := buildConfigV2(codecName, metaCopy, paramSets, codecDesc)
					cfgPayload, cfgCopy := cfgV2.EncodePayload(), cfgV2
					cfgPkt := VideoPacketV2{Kind: PacketCodecConfig, MsgType: uint8(PacketCodecConfig), Codec: wireCodec, Flags: FlagConfigIncluded, Epoch: st.streamEpoch, Seq: 1, PTSUs: ptsUs, Width: w, Height: hgt, LogicalW: lw, LogicalH: lh, LogicalX: lx, LogicalY: ly, Config: &cfgCopy, Payload: cfgPayload}
					st.lastConfig, st.lastConfigKey, st.lastIDR, st.lastIDRSeq = &cfgPkt, fp, nil, 0
					for _, sub := range st.subsV2 {
						sub.queue.PushConfig(cfgPkt)
					}
				}
			}
			needKeyframe := false
			if st.streamEpoch == 0 {
				needKeyframe = true
			} else {
				st.lastSeq++
				var flags uint8
				if isKey {
					flags |= FlagIDR
				}
				if chunk.IdleHeartbeat {
					flags |= FlagIdleHeartbeat
				}
				framePkt := VideoPacketV2{Kind: PacketVideoFrame, MsgType: uint8(PacketVideoFrame), Codec: wireCodec, Flags: flags, Epoch: st.streamEpoch, Seq: st.lastSeq, PTSUs: ptsUs, Width: w, Height: hgt, LogicalW: lw, LogicalH: lh, LogicalX: lx, LogicalY: ly, Payload: avcc}
				if isKey {
					idrCopy := framePkt
					st.lastIDR, st.lastIDRSeq = &idrCopy, framePkt.Seq
					v1Copy := chunk
					st.lastV1IDR, st.lastV1IDRSeq = &v1Copy, framePkt.Seq
					if st.lastConfig != nil {
						st.latestSnap.Store(&cachedKeyframeSnapshot{
							config: *st.lastConfig,
							idr:    idrCopy,
							v1IDR:  &v1Copy,
							epoch:  st.streamEpoch,
							seq:    framePkt.Seq,
						})
					}
					if st.keyGate != nil {
						st.keyGate.OnIDRArrived(time.Now())
					}
				}
				for _, sub := range st.subsV2 {
					if sub.queue.PushFrame(framePkt) {
						needKeyframe = true
					}
				}
			}
			if len(st.subs) > 0 {
				v1Chunk := chunk
				if len(v1Chunk.Data) == 0 && len(avcc) > 0 {
					v1Chunk.Data = avccToAnnexB(avcc, paramSets)
				}
				for _, sub := range st.subs {
					if sub.queue.Push(v1Chunk) {
						needKeyframe = true
					}
				}
			}
			st.mu.Unlock()
			if needKeyframe {
				st.requestKeyframeRateLimited(DefaultBackpressurePLIGap)
			}
			return nil
		},
	)
	if stalled.Load() && ctx.Err() == nil {
		err = ErrCaptureStalled
	}
	if st.restarted.Load() {
		err = nil
	}
	st.mu.Lock()
	st.err = err
	st.mu.Unlock()
	h.mu.Lock()
	st.mu.Lock()
	if h.isLatestStreamGenLocked(st.key, st.gen) {
		if !st.restarted.Load() && (err == nil || errors.Is(err, context.Canceled)) {
			h.saveColdSnapshotLocked(st.key, st)
		} else {
			delete(h.coldSnapshots, st.key)
			if IsScreenRecordingDeniedError(err) {
				clear(h.coldSnapshots)
			}
		}
	}
	st.mu.Unlock()
	h.mu.Unlock()
}
func (h *StreamHub) unsubscribe(key streamHubKey, st *sharedVideoStream, subID uint64) {
	h.unsubscribeWithGrace(key, st, subID, true)
}
func (h *StreamHub) unsubscribeWithGrace(key streamHubKey, st *sharedVideoStream, subID uint64, allowGrace bool) {
	h.mu.Lock()
	st.mu.Lock()
	delete(st.subs, subID)
	if subV2, ok := st.subsV2[subID]; ok {
		st.orphanDeltasDropped.Add(subV2.queue.orphanDropped.Load())
		st.orphanBytesSaved.Add(subV2.queue.orphanBytesSaved.Load())
		delete(st.subsV2, subID)
	}
	delete(st.subBitrates, subID)
	empty := len(st.subs) == 0 && len(st.subsV2) == 0
	var cancel context.CancelFunc
	var recompCtrl StreamControl
	var recompKbps int
	var applyRecomp bool
	if !empty {
		recompCtrl, recompKbps, applyRecomp = st.computeTargetBitrateLocked()
	} else {
		if !allowGrace || h.grace <= 0 {
			h.saveColdSnapshotLocked(key, st)
			if h.streams[key] == st {
				delete(h.streams, key)
			}
			cancel = st.cancel
		} else if st.graceTimer == nil {
			grace := h.grace
			if len(h.streams) > 1 && grace > presetSwitchStreamHubGrace {
				grace = presetSwitchStreamHubGrace
			}
			st.graceTimer = time.AfterFunc(grace, func() {
				h.mu.Lock()
				st.mu.Lock()
				stillEmpty := len(st.subs) == 0 && len(st.subsV2) == 0
				var c context.CancelFunc
				if stillEmpty {
					h.saveColdSnapshotLocked(key, st)
					if h.streams[key] == st {
						delete(h.streams, key)
					}
					c = st.cancel
				}
				st.graceTimer = nil
				st.mu.Unlock()
				h.mu.Unlock()
				if c != nil {
					c()
				}
			})
		}
	}
	st.mu.Unlock()
	h.mu.Unlock()
	if applyRecomp && recompCtrl != nil {
		recompCtrl.SetBitrate(recompKbps)
	}
	if cancel != nil {
		cancel()
	}
}
func (e *Engine) SubscribeVideoStream(ctx context.Context, preset, codec string, onMeta func(H264Meta) error, onReady func(StreamControl), onChunk func(H264Chunk) error) error {
	if e == nil {
		return errors.New("desktop engine unavailable")
	}
	return e.ensureStreamHub().Subscribe(ctx, preset, codec, onMeta, onReady, onChunk)
}
func (e *Engine) SubscribeVideoStreamV2(ctx context.Context, preset, codec string, onMeta func(H264Meta) error, onReady func(StreamControl), onPacket func(VideoPacketV2) error) error {
	if e == nil {
		return errors.New("desktop engine unavailable")
	}
	return e.ensureStreamHub().SubscribeV2(ctx, preset, codec, onMeta, onReady, onPacket)
}
const (
	defaultStreamHubGrace      = 45 * time.Second
	presetSwitchStreamHubGrace = 1 * time.Second
	defaultColdSnapshotTTL     = 30 * time.Minute
)

func (e *Engine) ensureStreamHub() *StreamHub {
	e.hubMu.Lock()
	defer e.hubMu.Unlock()
	if e.streamHub == nil {
		e.streamHub = NewStreamHub(e.StartVideoStream)
		e.streamHub.SetGracePeriod(defaultStreamHubGrace)
		e.streamHub.SetColdSnapshotTTL(defaultColdSnapshotTTL)
	}
	return e.streamHub
}

type InputSession struct {
	mu                    sync.Mutex
	heldMods, heldButtons map[string]bool
	heldKeys              map[string]UnifiedInput
}

func NewInputSession() *InputSession {
	return &InputSession{
		heldMods:    make(map[string]bool),
		heldButtons: make(map[string]bool),
		heldKeys:    make(map[string]UnifiedInput),
	}
}
func inputKeyTrackID(ev UnifiedInput) string {
	if c := strings.TrimSpace(ev.Code); c != "" {
		return "code:" + c
	}
	if k := strings.TrimSpace(ev.Key); k != "" {
		return "key:" + strings.ToLower(k)
	}
	return ""
}
func (s *InputSession) Track(ev UnifiedInput) {
	if s == nil {
		return
	}
	kind := normalizeInputKind(ev.Kind)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch kind {
	case "down":
		btn := normalizeMouseButton(ev.Button)
		s.heldButtons[btn] = true
	case "up":
		btn := normalizeMouseButton(ev.Button)
		delete(s.heldButtons, btn)
	case "keydown":
		if mod := canonicalModifierKey(ev.Key, ev.Code); mod != "" {
			s.heldMods[mod] = true
		} else if id := inputKeyTrackID(ev); id != "" {
			s.heldKeys[id] = UnifiedInput{Kind: "keyup", Key: ev.Key, Code: ev.Code}
		}
	case "keyup":
		if mod := canonicalModifierKey(ev.Key, ev.Code); mod != "" {
			delete(s.heldMods, mod)
		} else if id := inputKeyTrackID(ev); id != "" {
			delete(s.heldKeys, id)
		}
	}
}
func (s *InputSession) ReleaseEvents() []UnifiedInput {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.heldMods) == 0 && len(s.heldButtons) == 0 && len(s.heldKeys) == 0 {
		return nil
	}
	out := make([]UnifiedInput, 0, len(s.heldButtons)+len(s.heldKeys)+len(s.heldMods))
	for btn := range s.heldButtons {
		out = append(out, UnifiedInput{Kind: "up", Button: btn})
		delete(s.heldButtons, btn)
	}
	for id, rel := range s.heldKeys {
		out = append(out, rel)
		delete(s.heldKeys, id)
	}
	for mod := range s.heldMods {
		out = append(out, UnifiedInput{Kind: "keyup", Key: mod, Code: mod})
		delete(s.heldMods, mod)
	}
	return out
}
func canonicalModifierKey(key, code string) string {
	for _, raw := range []string{key, code} {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "meta", "metaleft", "metaright", "cmd", "command", "super", "os":
			return "Meta"
		case "control", "controlleft", "controlright", "ctrl":
			return "Control"
		case "alt", "altleft", "altright", "option":
			return "Alt"
		case "shift", "shiftleft", "shiftright":
			return "Shift"
		}
	}
	return ""
}

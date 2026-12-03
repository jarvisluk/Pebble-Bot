package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ErrVirtualScreenAsleep indicates a virtual screen is frozen or stopped and must not be auto-woken by grid polling.
var ErrVirtualScreenAsleep = errors.New("virtual screen is asleep")

// PacketKind identifies the v2 binary packet type carried by VideoPacketV2.
type PacketKind uint8

const (
	PacketCodecConfig PacketKind = 0x01
	PacketVideoFrame  PacketKind = 0x02
	PacketStillJPEG   PacketKind = 0x03
)

// Wire codec identifiers matching docs/remote-desktop-v2.md §4.1.
const (
	CodecWireH264 uint8 = 0x01
	CodecWireHEVC uint8 = 0x02
	CodecWireJPEG uint8 = 0x03
)

// VideoPacketV2 flag bitmask constants matching docs/remote-desktop-v2.md §4.1.
const (
	FlagIDR            uint8 = 0x01
	FlagConfigIncluded uint8 = 0x02
	FlagDiscontinuity  uint8 = 0x04
	FlagRemoteJPEG     uint8 = 0x08
	FlagIdleHeartbeat  uint8 = 0x10
)

// CodecConfigV2 holds codec configuration sent before the first IDR of each stream epoch.
type CodecConfigV2 struct {
	Codec       string   // "h264" | "hevc"
	CodecString string   // RFC 6381 codec string, e.g. "avc1.640028" or "hvc1.1.6.L120.90"
	Description []byte   // ISO BMFF avcC / hvcC box bytes (WebCodecs description)
	ParamSets   [][]byte // Raw parameter set NALUs (H.264: SPS, PPS; HEVC: VPS, SPS, PPS)
	Width       int
	Height      int
	LogicalW    int
	LogicalH    int
	LogicalX    int
	LogicalY    int
}

// EncodePayload serializes CodecConfigV2 into the v2 binary CodecConfig payload format (§4.2).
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
		items = append(items, psItem{nalType: nt, data: ps})
		if len(items) == 255 {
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

// VideoPacketV2 represents a single immutable v2 video/config packet fanned out by StreamHub.
type VideoPacketV2 struct {
	Kind     PacketKind
	MsgType  uint8 // Always equals uint8(Kind)
	Codec    uint8 // CodecWireH264 | CodecWireHEVC | CodecWireJPEG
	Flags    uint8
	Epoch    uint16
	Seq      uint32
	PTSUs    uint64
	Width    uint16
	Height   uint16
	LogicalW uint16
	LogicalH uint16
	LogicalX int16
	LogicalY int16
	Config   *CodecConfigV2
	Payload  []byte
}

// FrameIfAwake captures a frame only if the screen is already awake (never wakes frozen/stopped virtual slots).
// Returns (frame, hash, powerState, err). When asleep, err is ErrVirtualScreenAsleep and powerState is "frozen"|"stopped".
func (e *Engine) FrameIfAwake(ctx context.Context, maxDim, quality int) (*FrameResult, string, PowerState, error) {
	if e == nil {
		return nil, "", PowerStopped, errors.New("desktop engine unavailable")
	}
	if e.vm != nil {
		vst := e.vm.Status()
		if vst.Virtual && vst.PowerState != PowerRunning {
			return nil, "", vst.PowerState, ErrVirtualScreenAsleep
		}
	}
	fr, err := e.Frame(ctx, "", maxDim, quality)
	if err != nil {
		return nil, "", PowerRunning, err
	}
	return fr, FrameHash(fr.JPEGBase64), PowerRunning, nil
}

// FrameHash computes a fast 64-bit content hash over encoded frame bytes so unchanged screens emit 0 bytes.
func FrameHash(b64 string) string {
	if b64 == "" {
		return ""
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(b64))
	return strconv.FormatUint(h.Sum64(), 16)
}

// FrameBytesHash computes a fast 64-bit content hash over raw JPEG/WebP frame bytes.
func FrameBytesHash(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	h := fnv.New64a()
	_, _ = h.Write(data)
	return strconv.FormatUint(h.Sum64(), 16)
}

// DecodeFrameBytes decodes a FrameResult's base64 JPEG into raw bytes.
func DecodeFrameBytes(fr *FrameResult) ([]byte, error) {
	if fr == nil || fr.JPEGBase64 == "" {
		return nil, errors.New("empty frame")
	}
	return base64.StdEncoding.DecodeString(fr.JPEGBase64)
}

type streamHubKey struct {
	codec  string
	preset string
}

const subQueueDeltaCap = 4

// subQueue is a single per-subscriber lock-protected drop-to-next-IDR queue for v2 packets.
// It guarantees strict Epoch/Seq monotonicity and never places an IDR behind stale deltas.
type subQueue struct {
	mu                sync.Mutex
	pendingConfig     *VideoPacketV2
	pendingKey        *VideoPacketV2
	deltas            []VideoPacketV2
	needIDR           bool
	markDiscontinuity bool
	closed            bool
	notifyCh          chan struct{}
}

func newSubQueue() *subQueue {
	return &subQueue{
		deltas:   make([]VideoPacketV2, 0, subQueueDeltaCap),
		needIDR:  true,
		notifyCh: make(chan struct{}, 1),
	}
}

func (q *subQueue) signalLocked() {
	select {
	case q.notifyCh <- struct{}{}:
	default:
	}
}

func (q *subQueue) SeedReplay(cfg VideoPacketV2, idr VideoPacketV2, liveAhead bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	c := cfg
	k := idr
	q.pendingConfig = &c
	q.pendingKey = &k
	q.deltas = q.deltas[:0]
	q.needIDR = liveAhead
	q.markDiscontinuity = liveAhead
	q.signalLocked()
}

func (q *subQueue) PushConfig(cfg VideoPacketV2) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	// If a new stream epoch begins, discard any unconsumed packets from older epochs
	// so the consumer never observes old-epoch frames after a newer CodecConfig.
	if q.pendingKey != nil && q.pendingKey.Epoch != cfg.Epoch {
		q.pendingKey = nil
		q.needIDR = true
	}
	if len(q.deltas) > 0 && q.deltas[0].Epoch != cfg.Epoch {
		q.deltas = q.deltas[:0]
		q.needIDR = true
	}
	c := cfg
	q.pendingConfig = &c
	q.signalLocked()
}

func (q *subQueue) PushFrame(pkt VideoPacketV2) (needKeyframe bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	if pkt.Flags&FlagIDR != 0 {
		// Atomically discard stale deltas and place the IDR ahead of any future deltas.
		q.deltas = q.deltas[:0]
		if q.markDiscontinuity {
			pkt.Flags |= FlagDiscontinuity
			q.markDiscontinuity = false
		}
		p := pkt
		q.pendingKey = &p
		q.needIDR = false
		q.signalLocked()
		return false
	}

	if q.needIDR {
		return false
	}
	if len(q.deltas) < subQueueDeltaCap {
		q.deltas = append(q.deltas, pkt)
		q.signalLocked()
		return false
	}

	// Slow subscriber: discard queued deltas, switch to wait-for-IDR mode, and mark the next IDR discontinuous.
	q.deltas = q.deltas[:0]
	q.needIDR = true
	q.markDiscontinuity = true
	return true
}

func (q *subQueue) Pop() (VideoPacketV2, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pendingConfig != nil {
		pkt := *q.pendingConfig
		q.pendingConfig = nil
		return pkt, true
	}
	if q.pendingKey != nil {
		pkt := *q.pendingKey
		q.pendingKey = nil
		return pkt, true
	}
	if len(q.deltas) > 0 {
		pkt := q.deltas[0]
		copy(q.deltas, q.deltas[1:])
		q.deltas = q.deltas[:len(q.deltas)-1]
		return pkt, true
	}
	return VideoPacketV2{}, false
}

func (q *subQueue) Close() {
	q.mu.Lock()
	q.closed = true
	q.pendingConfig = nil
	q.pendingKey = nil
	q.deltas = q.deltas[:0]
	q.signalLocked()
	q.mu.Unlock()
}

// v1SubQueue is a drop-to-IDR queue for legacy H264Chunk subscribers (prevents IDR/delta reordering).
type v1SubQueue struct {
	mu         sync.Mutex
	pendingKey *H264Chunk
	deltas     []H264Chunk
	needIDR    bool
	closed     bool
	notifyCh   chan struct{}
}

func newV1SubQueue() *v1SubQueue {
	return &v1SubQueue{
		deltas:   make([]H264Chunk, 0, subQueueDeltaCap),
		needIDR:  true,
		notifyCh: make(chan struct{}, 1),
	}
}

func (q *v1SubQueue) signalLocked() {
	select {
	case q.notifyCh <- struct{}{}:
	default:
	}
}

func (q *v1SubQueue) SeedReplay(idr H264Chunk, liveAhead bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	k := idr
	q.pendingKey = &k
	q.deltas = q.deltas[:0]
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
		q.deltas = q.deltas[:0]
		k := chunk
		q.pendingKey = &k
		q.needIDR = false
		q.signalLocked()
		return false
	}
	if q.needIDR {
		return false
	}
	if len(q.deltas) < subQueueDeltaCap {
		q.deltas = append(q.deltas, chunk)
		q.signalLocked()
		return false
	}
	q.deltas = q.deltas[:0]
	q.needIDR = true
	return true
}

func (q *v1SubQueue) Pop() (H264Chunk, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pendingKey != nil {
		c := *q.pendingKey
		q.pendingKey = nil
		return c, true
	}
	if len(q.deltas) > 0 {
		c := q.deltas[0]
		copy(q.deltas, q.deltas[1:])
		q.deltas = q.deltas[:len(q.deltas)-1]
		return c, true
	}
	return H264Chunk{}, false
}

func (q *v1SubQueue) Close() {
	q.mu.Lock()
	q.closed = true
	q.pendingKey = nil
	q.deltas = q.deltas[:0]
	q.signalLocked()
	q.mu.Unlock()
}

type streamSubscriber struct {
	id         uint64
	queue      *v1SubQueue
	metaCh     chan H264Meta
	lastMetaOK bool
}

type streamSubscriberV2 struct {
	id         uint64
	queue      *subQueue
	metaCh     chan H264Meta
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
	c.st.requestKeyframeRateLimited(150 * time.Millisecond)
}

type sharedVideoStream struct {
	key             streamHubKey
	mu              sync.Mutex
	subs            map[uint64]*streamSubscriber
	subsV2          map[uint64]*streamSubscriberV2
	subBitrates     map[uint64]int
	appliedBitrate  int
	meta            *H264Meta
	ctrl            StreamControl
	cancel          context.CancelFunc
	done            chan struct{}
	err             error
	lastKeyReqAt    time.Time
	graceTimer      *time.Timer
	streamEpoch     uint16
	lastSeq         uint32
	lastConfigKey   string
	lastConfig      *VideoPacketV2
	lastIDR         *VideoPacketV2
	lastIDRSeq      uint32
	lastV1IDR       *H264Chunk
	lastV1IDRSeq    uint32
}

// StreamHub multiplexes one shared hardware/ffmpeg encoder per (codec, preset) across multiple viewers,
// preventing duplicate SCStream/VTCompressionSession/ffmpeg processes, caching the latest CodecConfig + IDR
// for sub-100ms late-join replay, and isolating slow subscribers via drop-to-next-IDR queues.
type StreamHub struct {
	mu                sync.Mutex
	nextID            uint64
	streams           map[streamHubKey]*sharedVideoStream
	startFn           func(ctx context.Context, preset, codec string, onMeta func(H264Meta) error, onReady func(StreamControl), onChunk func(H264Chunk) error) error
	grace             time.Duration
	firstFrameTimeout time.Duration
}

// NewStreamHub creates a StreamHub backed by startFn (typically Engine.StartVideoStream).
func NewStreamHub(startFn func(ctx context.Context, preset, codec string, onMeta func(H264Meta) error, onReady func(StreamControl), onChunk func(H264Chunk) error) error) *StreamHub {
	return &StreamHub{
		streams:           make(map[streamHubKey]*sharedVideoStream),
		startFn:           startFn,
		grace:             0,
		firstFrameTimeout: DefaultFirstFrameWatchdog,
	}
}

// SetFirstFrameTimeout overrides the server-side first-frame watchdog (0 disables the watchdog).
func (h *StreamHub) SetFirstFrameTimeout(d time.Duration) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.firstFrameTimeout = d
	h.mu.Unlock()
}

// SetGracePeriod configures how long a shared encoder remains warm after its last viewer leaves.
func (h *StreamHub) SetGracePeriod(d time.Duration) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.grace = d
	h.mu.Unlock()
}

// ActiveStreamCount reports how many shared encoders are currently running (useful in tests & metrics).
func (h *StreamHub) ActiveStreamCount() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.streams)
}

// Close cancels all active shared encoders.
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
	sctx, scancel := context.WithCancel(context.Background())
	st = &sharedVideoStream{
		key:         key,
		subs:        make(map[uint64]*streamSubscriber),
		subsV2:      make(map[uint64]*streamSubscriberV2),
		subBitrates: make(map[uint64]int),
		cancel:      scancel,
		done:        make(chan struct{}),
	}
	h.streams[key] = st
	return st, sctx, true
}

// Subscribe attaches a v1 viewer to the shared (codec, preset) encoder, starting it if needed,
// and streams metadata and Annex-B access units until ctx is cancelled or the encoder exits.
func (h *StreamHub) Subscribe(
	ctx context.Context,
	preset string,
	codec string,
	onMeta func(H264Meta) error,
	onReady func(StreamControl),
	onChunk func(H264Chunk) error,
) error {
	if h == nil || h.startFn == nil {
		return errors.New("stream hub unavailable")
	}
	presetName, _ := ResolveVideoPreset(preset)
	codecName := NormalizeVideoCodec(codec)
	key := streamHubKey{codec: codecName, preset: presetName}

	sub := &streamSubscriber{
		queue:  newV1SubQueue(),
		metaCh: make(chan H264Meta, 1),
	}

	h.mu.Lock()
	h.nextID++
	sub.id = h.nextID
	st, sctx, created := h.getOrCreateStreamLocked(key)
	st.mu.Lock()
	if st.graceTimer != nil {
		st.graceTimer.Stop()
		st.graceTimer = nil
	}
	// Register subscriber BEFORE launching runShared so early meta/IDR frames are never missed.
	st.subs[sub.id] = sub
	cachedMeta := st.meta
	cachedCtrl := st.ctrl
	needLiveIDR := false
	if st.lastV1IDR != nil {
		liveAhead := st.lastSeq > st.lastV1IDRSeq
		sub.queue.SeedReplay(*st.lastV1IDR, liveAhead)
		needLiveIDR = liveAhead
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

	if cachedMeta != nil && onMeta != nil {
		if err := onMeta(*cachedMeta); err != nil {
			return err
		}
		sub.lastMetaOK = true
	}
	if cachedCtrl != nil && onReady != nil {
		onReady(cachedCtrl)
	}
	if needLiveIDR {
		st.requestKeyframeRateLimited(150 * time.Millisecond)
	}

	deliverPending := func() error {
		for {
			chunk, ok := sub.queue.Pop()
			if !ok {
				return nil
			}
			if !sub.lastMetaOK {
				st.mu.Lock()
				m := st.meta
				ctrl := st.ctrl
				st.mu.Unlock()
				if m != nil && onMeta != nil {
					if err := onMeta(*m); err != nil {
						return err
					}
					sub.lastMetaOK = true
				}
				if ctrl != nil && onReady != nil {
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

	// Immediately drain seeded replay IDR if present.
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
			if ctrl != nil && onReady != nil {
				onReady(ctrl)
			}
		case <-sub.queue.notifyCh:
			if err := deliverPending(); err != nil {
				return err
			}
		}
	}
}

// SubscribeV2 attaches a v2 viewer to the shared (codec, preset) encoder, immediately replaying
// cached (meta, CodecConfig, lastIDR) on late join / reconnect and fanning out strictly monotonic
// VideoPacketV2 packets through a per-subscriber drop-to-next-IDR queue.
func (h *StreamHub) SubscribeV2(
	ctx context.Context,
	preset string,
	codec string,
	onMeta func(H264Meta) error,
	onReady func(StreamControl),
	onPacket func(VideoPacketV2) error,
) error {
	if h == nil || h.startFn == nil {
		return errors.New("stream hub unavailable")
	}
	presetName, _ := ResolveVideoPreset(preset)
	codecName := NormalizeVideoCodec(codec)
	key := streamHubKey{codec: codecName, preset: presetName}

	sub := &streamSubscriberV2{
		queue:  newSubQueue(),
		metaCh: make(chan H264Meta, 1),
	}

	h.mu.Lock()
	h.nextID++
	sub.id = h.nextID
	st, sctx, created := h.getOrCreateStreamLocked(key)
	sub.ctrl = &subscriberStreamControl{st: st, subID: sub.id}

	st.mu.Lock()
	if st.graceTimer != nil {
		st.graceTimer.Stop()
		st.graceTimer = nil
	}
	// Register subscriber BEFORE launching runShared to eliminate startup race.
	st.subsV2[sub.id] = sub
	cachedMeta := st.meta
	hasBackendCtrl := st.ctrl != nil
	needLiveIDR := false
	if st.lastConfig != nil && st.lastIDR != nil {
		replayIDR := *st.lastIDR
		replayIDR.Flags |= FlagIdleHeartbeat
		liveAhead := st.lastSeq > st.lastIDRSeq
		sub.queue.SeedReplay(*st.lastConfig, replayIDR, liveAhead)
		needLiveIDR = liveAhead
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
		h.unsubscribe(key, st, sub.id)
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
		st.requestKeyframeRateLimited(150 * time.Millisecond)
	}

	deliverPending := func() error {
		for {
			pkt, ok := sub.queue.Pop()
			if !ok {
				return nil
			}
			if !sub.lastMetaOK {
				st.mu.Lock()
				m := st.meta
				hasCtrl := st.ctrl != nil
				st.mu.Unlock()
				if m != nil && onMeta != nil {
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

	// Immediately drain seeded replay [CodecConfig, lastIDR] before entering the event loop.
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
		case <-sub.queue.notifyCh:
			if err := deliverPending(); err != nil {
				return err
			}
		}
	}
}

func (st *sharedVideoStream) setSubscriberBitrate(subID uint64, kbps int) {
	floorKbps, _, ceilKbps := PresetBitrateBounds(st.key.preset)
	if kbps < floorKbps {
		kbps = floorKbps
	}
	if kbps > ceilKbps {
		kbps = ceilKbps
	}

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

// computeTargetBitrateLocked selects the highest desired bitrate across active v2 subscribers
// on this tier so a single viewer gets full bitrate backoff while a slow viewer sharing a tier
// never degrades bitrate for faster viewers (the slow viewer instead migrates to a lower tier).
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
	now := time.Now()
	if ctrl == nil || (!st.lastKeyReqAt.IsZero() && now.Sub(st.lastKeyReqAt) < minGap) {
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
	isHEVC := NormalizeVideoCodec(codecName) == "hevc"
	cfg := CodecConfigV2{
		Codec: codecName,
	}
	if meta != nil {
		cfg.Width = meta.Width
		cfg.Height = meta.Height
		cfg.LogicalW = int(math.Round(meta.LogicalWidth))
		cfg.LogicalH = int(math.Round(meta.LogicalHeight))
		cfg.LogicalX = int(math.Round(meta.LogicalX))
		cfg.LogicalY = int(math.Round(meta.LogicalY))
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
				if cfg.CodecString == "" {
					cfg.CodecString = cs
				}
			}
		}
		if cfg.CodecString == "" {
			cfg.CodecString = "hvc1.1.6.L120.90"
		}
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
			if cfg.CodecString == "" {
				cfg.CodecString = cs
			}
		}
	}
	if cfg.CodecString == "" {
		cfg.CodecString = "avc1.640028"
	}
	return cfg
}

func configFingerprint(codecName string, meta *H264Meta, paramSets [][]byte, codecDesc []byte) string {
	var b bytes.Buffer
	b.WriteString(codecName)
	b.WriteByte('|')
	if meta != nil {
		fmt.Fprintf(&b, "%dx%d@%d,%d,%d,%d|",
			meta.Width, meta.Height,
			int(math.Round(meta.LogicalX)), int(math.Round(meta.LogicalY)),
			int(math.Round(meta.LogicalWidth)), int(math.Round(meta.LogicalHeight)),
		)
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

	err := h.startFn(
		runCtx,
		st.key.preset,
		st.key.codec,
		func(meta H264Meta) error {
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
			metaCopy := st.meta
			codecName := st.key.codec
			if metaCopy != nil && metaCopy.Codec != "" {
				codecName = NormalizeVideoCodec(metaCopy.Codec)
			}
			isHEVC := codecName == "hevc"

			avcc := chunk.AVCCData
			paramSets := chunk.ParamSets
			codecDesc := chunk.CodecDesc
			isKey := chunk.Key
			if len(avcc) == 0 && len(chunk.Data) > 0 {
				var extractedPS [][]byte
				var hasIDR bool
				avcc, extractedPS, hasIDR = AnnexBToAVCC(chunk.Data, isHEVC)
				if len(paramSets) == 0 && len(extractedPS) > 0 {
					paramSets = extractedPS
				}
				if hasIDR {
					isKey = true
				}
				if len(avcc) == 0 {
					// Synthetic/opaque test chunk without Annex-B start codes: wrap as single length-prefixed NALU.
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
			wireCodec := codecWireID(codecName)

			// Detect initial config or any parameter-set / geometry change -> bump streamEpoch & reset seq=1.
			needNewEpoch := false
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
					cfgPayload := cfgV2.EncodePayload()
					cfgCopy := cfgV2
					cfgPkt := VideoPacketV2{
						Kind:     PacketCodecConfig,
						MsgType:  uint8(PacketCodecConfig),
						Codec:    wireCodec,
						Flags:    FlagConfigIncluded,
						Epoch:    st.streamEpoch,
						Seq:      1,
						PTSUs:    ptsUs,
						Width:    w,
						Height:   hgt,
						LogicalW: lw,
						LogicalH: lh,
						LogicalX: lx,
						LogicalY: ly,
						Config:   &cfgCopy,
						Payload:  cfgPayload,
					}
					st.lastConfig = &cfgPkt
					st.lastConfigKey = fp
					st.lastIDR = nil
					st.lastIDRSeq = 0
					for _, sub := range st.subsV2 {
						sub.queue.PushConfig(cfgPkt)
					}
				}
			}

			needKeyframe := false
			if st.streamEpoch == 0 {
				// Delta arrived before any IDR/CodecConfig: drop and request IDR.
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
				framePkt := VideoPacketV2{
					Kind:     PacketVideoFrame,
					MsgType:  uint8(PacketVideoFrame),
					Codec:    wireCodec,
					Flags:    flags,
					Epoch:    st.streamEpoch,
					Seq:      st.lastSeq,
					PTSUs:    ptsUs,
					Width:    w,
					Height:   hgt,
					LogicalW: lw,
					LogicalH: lh,
					LogicalX: lx,
					LogicalY: ly,
					Payload:  avcc,
				}
				if isKey {
					idrCopy := framePkt
					st.lastIDR = &idrCopy
					st.lastIDRSeq = framePkt.Seq
					v1Copy := chunk
					st.lastV1IDR = &v1Copy
					st.lastV1IDRSeq = framePkt.Seq
				}
				for _, sub := range st.subsV2 {
					if sub.queue.PushFrame(framePkt) {
						needKeyframe = true
					}
				}
			}

			for _, sub := range st.subs {
				if sub.queue.Push(chunk) {
					needKeyframe = true
				}
			}
			st.mu.Unlock()

			if needKeyframe {
				st.requestKeyframeRateLimited(1 * time.Second)
			}
			return nil
		},
	)

	if stalled.Load() && ctx.Err() == nil {
		err = ErrCaptureStalled
	}

	st.mu.Lock()
	st.err = err
	st.mu.Unlock()
}

func (h *StreamHub) unsubscribe(key streamHubKey, st *sharedVideoStream, subID uint64) {
	h.mu.Lock()
	st.mu.Lock()
	delete(st.subs, subID)
	delete(st.subsV2, subID)
	delete(st.subBitrates, subID)
	empty := len(st.subs) == 0 && len(st.subsV2) == 0
	var (
		cancel      context.CancelFunc
		recompCtrl  StreamControl
		recompKbps  int
		applyRecomp bool
	)
	if !empty {
		recompCtrl, recompKbps, applyRecomp = st.computeTargetBitrateLocked()
	} else {
		if h.grace <= 0 {
			if h.streams[key] == st {
				delete(h.streams, key)
			}
			cancel = st.cancel
		} else if st.graceTimer == nil {
			st.graceTimer = time.AfterFunc(h.grace, func() {
				h.mu.Lock()
				st.mu.Lock()
				stillEmpty := len(st.subs) == 0 && len(st.subsV2) == 0
				var c context.CancelFunc
				if stillEmpty {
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

// SubscribeVideoStream attaches a v1 viewer to the Engine's shared StreamHub encoder.
func (e *Engine) SubscribeVideoStream(
	ctx context.Context,
	preset string,
	codec string,
	onMeta func(H264Meta) error,
	onReady func(StreamControl),
	onChunk func(H264Chunk) error,
) error {
	if e == nil {
		return errors.New("desktop engine unavailable")
	}
	return e.ensureStreamHub().Subscribe(ctx, preset, codec, onMeta, onReady, onChunk)
}

// SubscribeVideoStreamV2 attaches a v2 viewer to the Engine's shared StreamHub encoder.
func (e *Engine) SubscribeVideoStreamV2(
	ctx context.Context,
	preset string,
	codec string,
	onMeta func(H264Meta) error,
	onReady func(StreamControl),
	onPacket func(VideoPacketV2) error,
) error {
	if e == nil {
		return errors.New("desktop engine unavailable")
	}
	return e.ensureStreamHub().SubscribeV2(ctx, preset, codec, onMeta, onReady, onPacket)
}

func (e *Engine) ensureStreamHub() *StreamHub {
	e.hubMu.Lock()
	defer e.hubMu.Unlock()
	if e.streamHub == nil {
		e.streamHub = NewStreamHub(e.StartVideoStream)
	}
	return e.streamHub
}

// InputSession tracks held modifier keys and mouse buttons for one client stream so
// focus loss, tab switch, or disconnect always injects synthetic release events.
type InputSession struct {
	mu          sync.Mutex
	heldMods    map[string]bool
	heldButtons map[string]bool
}

func NewInputSession() *InputSession {
	return &InputSession{
		heldMods:    make(map[string]bool),
		heldButtons: make(map[string]bool),
	}
}

// Track records held modifiers/buttons from an outgoing UnifiedInput event.
func (s *InputSession) Track(ev UnifiedInput) {
	if s == nil {
		return
	}
	kind := strings.ToLower(strings.TrimSpace(ev.Kind))
	s.mu.Lock()
	defer s.mu.Unlock()
	switch kind {
	case "down":
		btn := strings.ToLower(strings.TrimSpace(ev.Button))
		if btn == "" {
			btn = "left"
		}
		s.heldButtons[btn] = true
	case "up":
		btn := strings.ToLower(strings.TrimSpace(ev.Button))
		if btn == "" {
			btn = "left"
		}
		delete(s.heldButtons, btn)
	case "keydown":
		if mod := canonicalModifierKey(ev.Key, ev.Code); mod != "" {
			s.heldMods[mod] = true
		}
	case "keyup":
		if mod := canonicalModifierKey(ev.Key, ev.Code); mod != "" {
			delete(s.heldMods, mod)
		}
	}
}

// ReleaseEvents returns synthetic keyup and mouseup events for all currently held keys/buttons
// and clears the session's tracked state.
func (s *InputSession) ReleaseEvents() []UnifiedInput {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.heldMods) == 0 && len(s.heldButtons) == 0 {
		return nil
	}
	out := make([]UnifiedInput, 0, len(s.heldMods)+len(s.heldButtons))
	for btn := range s.heldButtons {
		out = append(out, UnifiedInput{Kind: "up", Button: btn})
		delete(s.heldButtons, btn)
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

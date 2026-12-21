package channel

import (
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jarvisluk/pebble-kit/desktop/v2wire"
)

func makeTestV2WireFrame(t *testing.T, msgType, flags uint8, seq uint32, payload []byte) []byte {
	t.Helper()
	b, err := v2wire.EncodeFrame(v2wire.FrameHeader{
		Version:     v2wire.WireVersion,
		MsgType:     msgType,
		Codec:       v2wire.CodecH264,
		Flags:       flags,
		StreamEpoch: 1,
		PTSUs:       uint64(seq) * 16_000,
		Seq:         seq,
		Width:       1920,
		Height:      1080,
	}, payload)
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}
	return b
}

func TestMeshVideoStreamQueueMediaQueueSheddingAndPLICooldown(t *testing.T) {
	var (
		clockMu sync.Mutex
		now     = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		pliMu   sync.Mutex
		plis    []string
	)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	q := newMeshStreamVideoQueue(func(reason string) {
		pliMu.Lock()
		plis = append(plis, reason)
		pliMu.Unlock()
	}, getNow)
	defer q.Close()

	// Enqueue meshVideoStreamMaxDeltas deltas: all accepted without shedding.
	for i := 1; i <= meshVideoStreamMaxDeltas; i++ {
		d := makeTestV2WireFrame(t, V2MsgVideoFrame, 0, uint32(i), []byte("d"))
		q.Enqueue(meshVideoStreamMsgBinary, d)
	}
	if st := q.Stats(); st.Queued != meshVideoStreamMaxDeltas || st.AwaitingIDR {
		t.Fatalf("expected %d queued deltas, got %+v", meshVideoStreamMaxDeltas, st)
	}

	// Next delta overflows MaxQueuedDeltas -> sheds queued deltas, enters AwaitingIDR, triggers PLI.
	overflowSeq := uint32(meshVideoStreamMaxDeltas + 1)
	q.Enqueue(meshVideoStreamMsgBinary, makeTestV2WireFrame(t, V2MsgVideoFrame, 0, overflowSeq, []byte("overflow")))
	st := q.Stats()
	wantShed := uint64(meshVideoStreamMaxDeltas + 1)
	if !st.AwaitingIDR || st.Queued != 0 || st.ShedFrames != wantShed || st.PLITriggered != 1 {
		t.Fatalf("unexpected shed state after overflow delta: %+v (wantShed=%d)", st, wantShed)
	}

	// Subsequent delta while awaiting IDR is dropped silently.
	q.Enqueue(meshVideoStreamMsgBinary, makeTestV2WireFrame(t, V2MsgVideoFrame, 0, overflowSeq+1, []byte("d-drop")))
	if st := q.Stats(); st.DroppedWhileAwaitingIDR != 1 {
		t.Fatalf("expected DroppedWhileAwaitingIDR=1, got %+v", st)
	}

	// Fresh IDR clears AwaitingIDR and is dequeued cleanly.
	idrSeq := overflowSeq + 2
	idr := makeTestV2WireFrame(t, V2MsgVideoFrame, V2FlagKey, idrSeq, []byte("idr"))
	dAfterIDR := makeTestV2WireFrame(t, V2MsgVideoFrame, 0, idrSeq+1, []byte("d-after-idr"))
	q.Enqueue(meshVideoStreamMsgBinary, idr)
	q.Enqueue(meshVideoStreamMsgBinary, dAfterIDR)
	f, ok, _, _ := q.Pop()
	if !ok || f.typ != websocket.MessageBinary {
		t.Fatalf("expected IDR frame pop, got ok=%v typ=%v", ok, f.typ)
	}
	hdr, err := DecodeV2FrameHeader(f.data)
	if err != nil || hdr.Flags&V2FlagKey == 0 || hdr.Seq != idrSeq {
		t.Fatalf("expected IDR seq=%d, got hdr=%+v err=%v", idrSeq, hdr, err)
	}

	// Advance past MaxFrameAge (80ms) while still within PLICooldown (250ms).
	advance(100 * time.Millisecond)
	if _, ok, _, _ := q.Pop(); ok {
		t.Fatal("expected stale delta (>80ms) to be shed on Pop")
	}
	st = q.Stats()
	if !st.AwaitingIDR || st.PLITriggered != 1 || st.PLISuppressed != 1 {
		t.Fatalf("expected PLI suppressed within 250ms cooldown, got %+v", st)
	}

	// Recover with IDR, enqueue delta, advance past both MaxFrameAge (80ms) and PLICooldown (250ms).
	idr2 := makeTestV2WireFrame(t, V2MsgVideoFrame, V2FlagKey, idrSeq+2, []byte("idr2"))
	d8 := makeTestV2WireFrame(t, V2MsgVideoFrame, 0, idrSeq+3, []byte("d8"))
	q.Enqueue(meshVideoStreamMsgBinary, idr2)
	_, _, _, _ = q.Pop()
	q.Enqueue(meshVideoStreamMsgBinary, d8)
	advance(300 * time.Millisecond)
	if _, ok, _, _ := q.Pop(); ok {
		t.Fatal("expected stale delta (>80ms) to be shed on Pop after cooldown")
	}
	if st := q.Stats(); st.PLITriggered != 2 {
		t.Fatalf("expected PLITriggered=2 after 250ms cooldown elapsed, got %+v", st)
	}

	pliMu.Lock()
	defer pliMu.Unlock()
	if len(plis) != 2 || plis[0] != "queue_depth_exceeded" || plis[1] != "head_frame_age_exceeded" {
		t.Fatalf("unexpected PLI reasons: %v", plis)
	}
}

func TestMeshVideoStreamQueue120HzBurstAndDeferredPLIRetry(t *testing.T) {
	var (
		clockMu sync.Mutex
		now     = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		pliMu   sync.Mutex
		plis    []string
	)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	q := newMeshStreamVideoQueue(func(reason string) {
		pliMu.Lock()
		plis = append(plis, reason)
		pliMu.Unlock()
	}, getNow)
	defer q.Close()

	// 1. Unsent IDR + full 120Hz delta burst must NOT shed the new GOP.
	q.Enqueue(meshVideoStreamMsgBinary, makeTestV2WireFrame(t, V2MsgVideoFrame, V2FlagKey, 1, []byte("idr1")))
	for i := 0; i < meshVideoStreamMaxDeltas; i++ {
		advance(8 * time.Millisecond)
		q.Enqueue(meshVideoStreamMsgBinary, makeTestV2WireFrame(t, V2MsgVideoFrame, 0, uint32(2+i), []byte("d")))
	}
	if st := q.Stats(); st.AwaitingIDR || st.ShedFrames != 0 {
		t.Fatalf("expected 120Hz burst behind unsent IDR to stay intact, got %+v", st)
	}

	// 2. Overflow triggers PLI #1; fast IDR recovery followed by a second overflow within 250ms
	//    must automatically retry PLI once cooldown expires rather than blackholing deltas.
	q.Enqueue(meshVideoStreamMsgBinary, makeTestV2WireFrame(t, V2MsgVideoFrame, 0, 20, []byte("overflow1")))
	advance(20 * time.Millisecond)
	q.Enqueue(meshVideoStreamMsgBinary, makeTestV2WireFrame(t, V2MsgVideoFrame, V2FlagKey, 21, []byte("idr2")))
	_, _, _, _ = q.Pop()
	for i := 0; i <= meshVideoStreamMaxDeltas; i++ {
		q.Enqueue(meshVideoStreamMsgBinary, makeTestV2WireFrame(t, V2MsgVideoFrame, 0, uint32(22+i), []byte("d2")))
	}
	if st := q.Stats(); !st.AwaitingIDR || st.PLITriggered != 1 || st.PLISuppressed != 1 {
		t.Fatalf("expected suppressed second PLI inside cooldown, got %+v", st)
	}
	advance(250 * time.Millisecond)
	q.Enqueue(meshVideoStreamMsgBinary, makeTestV2WireFrame(t, V2MsgVideoFrame, 0, 40, []byte("d-after-cooldown")))
	if st := q.Stats(); st.PLITriggered != 2 {
		t.Fatalf("expected deferred PLI to fire after cooldown, got %+v", st)
	}
}

func TestMeshVideoStreamQueueControlAndConfigPriority(t *testing.T) {
	q := newMeshStreamVideoQueue(nil, nil)
	defer q.Close()

	idr := makeTestV2WireFrame(t, V2MsgVideoFrame, V2FlagKey, 1, []byte("idr"))
	cfg := makeTestV2WireFrame(t, V2MsgCodecConfig, 0, 0, []byte("sps-pps"))
	ctrl := []byte(`{"type":"video_ready"}`)

	q.Enqueue(meshVideoStreamMsgBinary, idr)
	q.Enqueue(meshVideoStreamMsgBinary, cfg)
	q.Enqueue(meshVideoStreamMsgJSON, ctrl)

	// Order must be: JSON control -> CodecConfig -> VideoFrame.
	f1, ok1, _, _ := q.Pop()
	f2, ok2, _, _ := q.Pop()
	f3, ok3, _, _ := q.Pop()
	if !ok1 || f1.typ != websocket.MessageText {
		t.Fatalf("expected JSON control first, got ok=%v typ=%v", ok1, f1.typ)
	}
	h2, err2 := DecodeV2FrameHeader(f2.data)
	if !ok2 || err2 != nil || h2.MsgType != V2MsgCodecConfig {
		t.Fatalf("expected CodecConfig second, got ok=%v hdr=%+v err=%v", ok2, h2, err2)
	}
	h3, err3 := DecodeV2FrameHeader(f3.data)
	if !ok3 || err3 != nil || h3.MsgType != V2MsgVideoFrame {
		t.Fatalf("expected VideoFrame third, got ok=%v hdr=%+v err=%v", ok3, h3, err3)
	}
}

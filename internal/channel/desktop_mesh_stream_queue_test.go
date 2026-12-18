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

	// Enqueue 2 deltas (MaxQueuedDeltas=2): both accepted.
	d1 := makeTestV2WireFrame(t, V2MsgVideoFrame, 0, 1, []byte("d1"))
	d2 := makeTestV2WireFrame(t, V2MsgVideoFrame, 0, 2, []byte("d2"))
	d3 := makeTestV2WireFrame(t, V2MsgVideoFrame, 0, 3, []byte("d3"))
	d4 := makeTestV2WireFrame(t, V2MsgVideoFrame, 0, 4, []byte("d4"))
	idr := makeTestV2WireFrame(t, V2MsgVideoFrame, V2FlagKey, 5, []byte("idr"))
	d6 := makeTestV2WireFrame(t, V2MsgVideoFrame, 0, 6, []byte("d6"))

	q.Enqueue(meshVideoStreamMsgBinary, d1)
	q.Enqueue(meshVideoStreamMsgBinary, d2)
	if st := q.Stats(); st.Queued != 2 || st.AwaitingIDR {
		t.Fatalf("expected 2 queued deltas, got %+v", st)
	}

	// 3rd delta overflows MaxQueuedDeltas=2 -> sheds queued deltas, enters AwaitingIDR, triggers PLI.
	q.Enqueue(meshVideoStreamMsgBinary, d3)
	st := q.Stats()
	if !st.AwaitingIDR || st.Queued != 0 || st.ShedFrames != 3 || st.PLITriggered != 1 {
		t.Fatalf("unexpected shed state after 3rd delta: %+v", st)
	}

	// Subsequent delta while awaiting IDR is dropped silently.
	q.Enqueue(meshVideoStreamMsgBinary, d4)
	if st := q.Stats(); st.DroppedWhileAwaitingIDR != 1 {
		t.Fatalf("expected DroppedWhileAwaitingIDR=1, got %+v", st)
	}

	// Fresh IDR clears AwaitingIDR and is dequeued cleanly.
	q.Enqueue(meshVideoStreamMsgBinary, idr)
	q.Enqueue(meshVideoStreamMsgBinary, d6)
	f, ok, _, _ := q.Pop()
	if !ok || f.typ != websocket.MessageBinary {
		t.Fatalf("expected IDR frame pop, got ok=%v typ=%v", ok, f.typ)
	}
	hdr, err := DecodeV2FrameHeader(f.data)
	if err != nil || hdr.Flags&V2FlagKey == 0 || hdr.Seq != 5 {
		t.Fatalf("expected IDR seq=5, got hdr=%+v err=%v", hdr, err)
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
	idr2 := makeTestV2WireFrame(t, V2MsgVideoFrame, V2FlagKey, 7, []byte("idr2"))
	d8 := makeTestV2WireFrame(t, V2MsgVideoFrame, 0, 8, []byte("d8"))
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

package mesh

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestDatagramWireHeaderFormat(t *testing.T) {
	payload := []byte("nalu-slice-bytes")
	hdr := DatagramHeader{
		Kind:        DatagramVideoNALU,
		FrameID:     0x11223344,
		FragIdx:     2,
		FragTotal:   5,
		Flags:       DatagramFlagKeyframe,
		DisplaySlot: 7,
	}

	raw, err := EncodeDatagram(hdr, payload)
	if err != nil {
		t.Fatalf("EncodeDatagram: %v", err)
	}
	if len(raw) != DatagramHeaderSize+len(payload) {
		t.Fatalf("encoded len = %d, want %d", len(raw), DatagramHeaderSize+len(payload))
	}

	// Verify exact 12-byte wire layout:
	// [1B Kind][4B FrameID][2B FragIdx][2B FragTotal][1B Flags][2B DisplaySlot][Payload]
	if raw[0] != byte(DatagramVideoNALU) {
		t.Fatalf("byte[0] kind = 0x%02x, want 0x%02x", raw[0], byte(DatagramVideoNALU))
	}
	if got := binary.BigEndian.Uint32(raw[1:5]); got != 0x11223344 {
		t.Fatalf("bytes[1:5] frameID = 0x%x, want 0x11223344", got)
	}
	if got := binary.BigEndian.Uint16(raw[5:7]); got != 2 {
		t.Fatalf("bytes[5:7] fragIdx = %d, want 2", got)
	}
	if got := binary.BigEndian.Uint16(raw[7:9]); got != 5 {
		t.Fatalf("bytes[7:9] fragTotal = %d, want 5", got)
	}
	if raw[9] != DatagramFlagKeyframe {
		t.Fatalf("byte[9] flags = 0x%02x, want 0x%02x", raw[9], DatagramFlagKeyframe)
	}
	if got := binary.BigEndian.Uint16(raw[10:12]); got != 7 {
		t.Fatalf("bytes[10:12] displaySlot = %d, want 7", got)
	}
	if !bytes.Equal(raw[12:], payload) {
		t.Fatalf("payload mismatch: got %q, want %q", raw[12:], payload)
	}

	decHdr, decPayload, err := DecodeDatagram(raw)
	if err != nil {
		t.Fatalf("DecodeDatagram: %v", err)
	}
	if decHdr != hdr || !decHdr.IsKeyframe() || !bytes.Equal(decPayload, payload) {
		t.Fatalf("decoded = (%+v, %q), want (%+v, %q)", decHdr, decPayload, hdr, payload)
	}

	// Reject payload > 1180B.
	if _, err := EncodeDatagram(hdr, make([]byte, MaxDatagramPayload+1)); !errors.Is(err, ErrDatagramTooLarge) {
		t.Fatalf("oversized encode err = %v, want ErrDatagramTooLarge", err)
	}
	// Reject truncated packet.
	if _, _, err := DecodeDatagram(raw[:11]); !errors.Is(err, ErrInvalidDatagram) {
		t.Fatalf("truncated decode err = %v, want ErrInvalidDatagram", err)
	}
}

func TestDatagramFragmentAndOutOfOrderReassembly(t *testing.T) {
	nalu := make([]byte, 25*1024+137)
	for i := range nalu {
		nalu[i] = byte((i * 31) & 0xff)
	}

	pkts, err := FragmentDatagram(DatagramVideoNALU, 42, DatagramFlagKeyframe, 3, nalu, MaxDatagramPayload)
	if err != nil {
		t.Fatalf("FragmentDatagram: %v", err)
	}
	if len(pkts) < 20 {
		t.Fatalf("expected >= 20 fragments, got %d", len(pkts))
	}
	for i, pkt := range pkts {
		if len(pkt) > MaxDatagramSize {
			t.Fatalf("fragment %d len = %d > MaxDatagramSize %d", i, len(pkt), MaxDatagramSize)
		}
	}

	var pliCalls int
	r := NewDatagramReassembler(ReassemblerConfig{
		OnPLI: func(_ uint16, _ uint32, _ string) {
			pliCalls++
		},
	})

	// Feed fragments out of order (reverse + duplicates).
	var completed *ReassembledFrame
	for i := len(pkts) - 1; i >= 0; i-- {
		frame, err := r.Push(pkts[i])
		if err != nil {
			t.Fatalf("Push(frag %d): %v", i, err)
		}
		if i > 0 {
			// Inject duplicate fragment mid-stream to ensure idempotency.
			if dup, err := r.Push(pkts[i]); err != nil || dup != nil {
				t.Fatalf("duplicate Push(frag %d) = (%v, %v), want (nil, nil)", i, dup, err)
			}
		}
		if frame != nil {
			completed = frame
		}
	}

	if completed == nil {
		t.Fatal("expected reassembled frame on final fragment")
	}
	if completed.FrameID != 42 || !completed.Keyframe || completed.DisplaySlot != 3 {
		t.Fatalf("unexpected frame metadata: %+v", completed)
	}
	if !bytes.Equal(completed.Payload, nalu) {
		t.Fatalf("reassembled payload mismatch (len %d vs %d)", len(completed.Payload), len(nalu))
	}
	if pliCalls != 0 {
		t.Fatalf("expected 0 PLI callbacks on clean out-of-order assembly, got %d", pliCalls)
	}
}

func TestDatagramReassemblerLossTriggersPLI(t *testing.T) {
	type pliEvent struct {
		slot   uint16
		frame  uint32
		reason string
	}
	var (
		mu     sync.Mutex
		events []pliEvent
		now    = time.Unix(1700000000, 0)
	)
	recordPLI := func(slot uint16, frame uint32, reason string) {
		mu.Lock()
		events = append(events, pliEvent{slot: slot, frame: frame, reason: reason})
		mu.Unlock()
	}

	r := NewDatagramReassembler(ReassemblerConfig{
		MaxPendingFrames: 2,
		FrameTimeout:     100 * time.Millisecond,
		Now:              func() time.Time { return now },
		OnPLI:            recordPLI,
	})

	// 1. Frame 10 arrives partially, then times out -> PLI("timeout").
	f10, err := FragmentDatagram(DatagramVideoNALU, 10, 0, 1, bytes.Repeat([]byte("a"), 2500), 1000)
	if err != nil {
		t.Fatalf("fragment f10: %v", err)
	}
	if _, err := r.Push(f10[0]); err != nil {
		t.Fatalf("push f10[0]: %v", err)
	}
	now = now.Add(150 * time.Millisecond)
	r.Expire(now)

	// 2. Bounded out-of-order buffer overflow: MaxPendingFrames=2, push partial frames 11, 12, 13 -> evicts 11 -> PLI("buffer_overflow").
	for _, fid := range []uint32{11, 12, 13} {
		frags, _ := FragmentDatagram(DatagramVideoNALU, fid, 0, 1, bytes.Repeat([]byte("b"), 2500), 1000)
		now = now.Add(5 * time.Millisecond)
		if _, err := r.Push(frags[0]); err != nil {
			t.Fatalf("push partial frame %d: %v", fid, err)
		}
	}

	// 3. Frame gap detection: complete frame 20 (keyframe), skip frame 21 completely, complete frame 22 -> PLI("frame_gap") for 21.
	f20, _ := FragmentDatagram(DatagramVideoNALU, 20, DatagramFlagKeyframe, 2, []byte("kf20"), 1000)
	f22, _ := FragmentDatagram(DatagramVideoNALU, 22, 0, 2, []byte("delta22"), 1000)
	if frame, err := r.Push(f20[0]); err != nil || frame == nil {
		t.Fatalf("push f20 = (%v, %v)", frame, err)
	}
	if frame, err := r.Push(f22[0]); err != nil || frame == nil {
		t.Fatalf("push f22 = (%v, %v)", frame, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) < 3 {
		t.Fatalf("expected >= 3 PLI events, got %+v", events)
	}
	wantReasons := map[string]bool{"timeout": false, "buffer_overflow": false, "frame_gap": false}
	for _, ev := range events {
		if _, ok := wantReasons[ev.reason]; ok {
			wantReasons[ev.reason] = true
		}
	}
	for reason, seen := range wantReasons {
		if !seen {
			t.Errorf("missing expected PLI reason %q in events %+v", reason, events)
		}
	}
}

func TestRealQUICDatagramsNALUInputAndPLI(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	sender, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("sender node: %v", err)
	}
	defer func() { _ = sender.Close() }()

	receiver, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("receiver node: %v", err)
	}
	defer func() { _ = receiver.Close() }()

	sender.AddPeer(receiver.PeerID(), receiver.LocalAddr().String())

	pliReceivedCh := make(chan DatagramHeader, 4)
	sender.HandleDatagram(DatagramVideoPLI, func(_ PeerID, hdr DatagramHeader, _ []byte) {
		select {
		case pliReceivedCh <- hdr:
		default:
		}
	})

	inputCh := make(chan []byte, 4)
	receiver.HandleDatagram(DatagramInputEvent, func(_ PeerID, _ DatagramHeader, payload []byte) {
		select {
		case inputCh <- payload:
		default:
		}
	})

	videoDoneCh := make(chan *ReassembledFrame, 4)
	reassembler := NewDatagramReassembler(ReassemblerConfig{
		FrameTimeout: 500 * time.Millisecond,
		OnPLI: func(slot uint16, lostFrame uint32, _ string) {
			_ = receiver.SendVideoPLI(ctx, sender.PeerID(), slot, lostFrame)
		},
	})
	receiver.HandleDatagram(DatagramVideoNALU, func(_ PeerID, hdr DatagramHeader, payload []byte) {
		frame, err := reassembler.PushDecoded(hdr, payload)
		if err == nil && frame != nil {
			select {
			case videoDoneCh <- frame:
			default:
			}
		}
	})

	// 1. Send a multi-fragment keyframe NALU (~9 KiB) over real QUIC datagrams.
	wantNALU := bytes.Repeat([]byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x99, 0xAA}, 1200)
	if err := sender.SendVideoNALU(ctx, receiver.PeerID(), 1, 100, true, wantNALU); err != nil {
		t.Fatalf("SendVideoNALU: %v", err)
	}

	select {
	case frame := <-videoDoneCh:
		if frame.FrameID != 100 || !frame.Keyframe || frame.DisplaySlot != 1 {
			t.Fatalf("unexpected reassembled video frame header: %+v", frame)
		}
		if !bytes.Equal(frame.Payload, wantNALU) {
			t.Fatalf("reassembled video payload mismatch: len %d vs %d", len(frame.Payload), len(wantNALU))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for reassembled QUIC video NALU datagrams")
	}

	// 2. Send a HID input event datagram.
	wantInput := []byte(`{"type":"mouse_move","x":640,"y":360}`)
	if err := sender.SendInputEvent(ctx, receiver.PeerID(), 1, 1, wantInput); err != nil {
		t.Fatalf("SendInputEvent: %v", err)
	}
	select {
	case got := <-inputCh:
		if !bytes.Equal(got, wantInput) {
			t.Fatalf("input datagram = %q, want %q", got, wantInput)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for QUIC input event datagram")
	}

	// 3. Simulate loss of Frame 101 by sending Frame 102 directly -> receiver detects gap and sends PLI back over QUIC!
	if err := sender.SendVideoNALU(ctx, receiver.PeerID(), 1, 102, false, []byte("delta-102")); err != nil {
		t.Fatalf("SendVideoNALU(102): %v", err)
	}
	select {
	case pli := <-pliReceivedCh:
		if pli.DisplaySlot != 1 || pli.FrameID != 101 {
			t.Fatalf("received PLI = %+v, want displaySlot=1 frameID=101", pli)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for QUIC PLI feedback datagram")
	}
}

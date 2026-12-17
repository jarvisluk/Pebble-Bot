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
	payload, hdr := []byte("nalu-slice-bytes"), DatagramHeader{Kind: DatagramVideoNALU, FrameID: 0x11223344, FragIdx: 2, FragTotal: 5, Flags: DatagramFlagKeyframe, DisplaySlot: 7}
	raw, err := EncodeDatagram(hdr, payload)
	tbFailIf(t, err != nil, "EncodeDatagram: %v", err)
	tbFailIf(t, len(raw) != DatagramHeaderSize+len(payload), "encoded len = %d, want %d", len(raw), DatagramHeaderSize+len(payload))
	tbLazyF(t, raw[0] != byte(DatagramVideoNALU), "byte[0] kind = 0x%02x, want 0x%02x", func() []any { return []any{raw[0], byte(DatagramVideoNALU)} })
	tbGotEq(t, binary.BigEndian.Uint32(raw[1:5]), 0x11223344, "bytes[1:5] frameID = 0x%x, want 0x11223344")
	tbGotEq(t, binary.BigEndian.Uint16(raw[5:7]), 2, "bytes[5:7] fragIdx = %d, want 2")
	tbGotEq(t, binary.BigEndian.Uint16(raw[7:9]), 5, "bytes[7:9] fragTotal = %d, want 5")
	tbFailIf(t, raw[9] != DatagramFlagKeyframe, "byte[9] flags = 0x%02x, want 0x%02x", raw[9], DatagramFlagKeyframe)
	tbGotEq(t, binary.BigEndian.Uint16(raw[10:12]), 7, "bytes[10:12] displaySlot = %d, want 7")
	tbLazyF(t, !bytes.Equal(raw[12:], payload), "payload mismatch: got %q, want %q", func() []any { return []any{raw[12:], payload} })
	decHdr, decPayload, err := DecodeDatagram(raw)
	tbFailIf(t, err != nil, "DecodeDatagram: %v", err)
	tbFailIf(t, decHdr != hdr || !decHdr.IsKeyframe() || !bytes.Equal(decPayload, payload), "decoded = (%+v, %q), want (%+v, %q)", decHdr, decPayload, hdr, payload)
	if _, err := EncodeDatagram(hdr, make([]byte, MaxDatagramPayload+1)); !errors.Is(err, ErrDatagramTooLarge) {
		t.Fatalf("oversized encode err = %v, want ErrDatagramTooLarge", err)
	}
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
	tbFailIf(t, err != nil, "FragmentDatagram: %v", err)
	tbFailIf(t, len(pkts) < 20, "expected >= 20 fragments, got %d", len(pkts))
	for i, pkt := range pkts {
		tbFailIf(t, len(pkt) > MaxDatagramSize, "fragment %d len = %d > MaxDatagramSize %d", i, len(pkt), MaxDatagramSize)
	}
	var pliCalls int
	r := NewDatagramReassembler(ReassemblerConfig{OnPLI: func(_ uint16, _ uint32, _ string) { pliCalls++ }})
	var completed *ReassembledFrame
	for i := len(pkts) - 1; i >= 0; i-- {
		frame, err := r.Push(pkts[i])
		tbFailIf(t, err != nil, "Push(frag %d): %v", i, err)
		if i > 0 {
			if dup, err := r.Push(pkts[i]); err != nil || dup != nil {
				t.Fatalf("duplicate Push(frag %d) = (%v, %v), want (nil, nil)", i, dup, err)
			}
		}
		tbIf(frame != nil, func() { completed = frame })
	}
	tbFailNowIf(t, completed == nil, "expected reassembled frame on final fragment")
	tbFailIf(t, completed.FrameID != 42 || !completed.Keyframe || completed.DisplaySlot != 3, "unexpected frame metadata: %+v", completed)
	tbLazyF(t, !bytes.Equal(completed.Payload, nalu), "reassembled payload mismatch (len %d vs %d)", func() []any { return []any{len(completed.Payload), len(nalu)} })
	tbFailIf(t, pliCalls != 0, "expected 0 PLI callbacks on clean out-of-order assembly, got %d", pliCalls)
}
func TestDatagramReassemblerLossTriggersPLI(t *testing.T) {
	type pliEvent struct {
		slot   uint16
		frame  uint32
		reason string
	}
	var mu sync.Mutex
	var events []pliEvent
	var now = time.Unix(1700000000, 0)
	recordPLI := func(slot uint16, frame uint32, reason string) {
		mu.Lock()
		events = append(events, pliEvent{slot: slot, frame: frame, reason: reason})
		mu.Unlock()
	}
	r := NewDatagramReassembler(ReassemblerConfig{MaxPendingFrames: 2, FrameTimeout: 100 * time.Millisecond, Now: func() time.Time { return now }, OnPLI: recordPLI})
	f10, err := FragmentDatagram(DatagramVideoNALU, 10, 0, 1, bytes.Repeat([]byte("a"), 2500), 1000)
	tbFailIf(t, err != nil, "fragment f10: %v", err)
	tbMustf(t, tbDrop1(r.Push(f10[0])), "push f10[0]: %v")
	now = now.Add(150 * time.Millisecond)
	r.Expire(now)
	for _, fid := range []uint32{11, 12, 13} {
		frags, _ := FragmentDatagram(DatagramVideoNALU, fid, 0, 1, bytes.Repeat([]byte("b"), 2500), 1000)
		now = now.Add(5 * time.Millisecond)
		if _, err := r.Push(frags[0]); err != nil {
			t.Fatalf("push partial frame %d: %v", fid, err)
		}
	}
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
	tbFailIf(t, len(events) < 3, "expected >= 3 PLI events, got %+v", events)
	wantReasons := map[string]bool{"timeout": false, "buffer_overflow": false, "frame_gap": false}
	for _, ev := range events {
		if _, ok := wantReasons[ev.reason]; ok {
			wantReasons[ev.reason] = true
		}
	}
	for reason, seen := range wantReasons {
		tbErrIf(t, !seen, "missing expected PLI reason %q in events %+v", reason, events)
	}
}
func TestRealQUICDatagramsNALUInputAndPLI(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sender, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "sender node: %v", err)
	defer func() { _ = sender.Close() }()
	receiver, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "receiver node: %v", err)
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
		if frame, err := reassembler.PushDecoded(hdr, payload); err == nil && frame != nil {
			select {
			case videoDoneCh <- frame:
			default:
			}
		}
	})
	wantNALU := bytes.Repeat([]byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x99, 0xAA}, 1200)
	tbMustf(t, sender.SendVideoNALU(ctx, receiver.PeerID(), 1, 100, true, wantNALU), "SendVideoNALU: %v")
	select {
	case frame := <-videoDoneCh:
		tbFailIf(t, frame.FrameID != 100 || !frame.Keyframe || frame.DisplaySlot != 1, "unexpected reassembled video frame header: %+v", frame)
		tbLazyF(t, !bytes.Equal(frame.Payload, wantNALU), "reassembled video payload mismatch: len %d vs %d", func() []any { return []any{len(frame.Payload), len(wantNALU)} })
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for reassembled QUIC video NALU datagrams")
	}
	wantInput := []byte(`{"type":"mouse_move","x":640,"y":360}`)
	tbMustf(t, sender.SendInputEvent(ctx, receiver.PeerID(), 1, 1, wantInput), "SendInputEvent: %v")
	select {
	case got := <-inputCh:
		tbFailIf(t, !bytes.Equal(got, wantInput), "input datagram = %q, want %q", got, wantInput)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for QUIC input event datagram")
	}
	tbMustf(t, sender.SendVideoNALU(ctx, receiver.PeerID(), 1, 102, false, []byte("delta-102")), "SendVideoNALU(102): %v")
	select {
	case pli := <-pliReceivedCh:
		tbFailIf(t, pli.DisplaySlot != 1 || pli.FrameID != 101, "received PLI = %+v, want displaySlot=1 frameID=101", pli)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for QUIC PLI feedback datagram")
	}
}

func TestDatagramReassemblerNoZombieRecreationAndKeyframeGrace(t *testing.T) {
	now := time.Unix(1700000000, 0)
	var pliCount int
	r := NewDatagramReassembler(ReassemblerConfig{
		FrameTimeout: 100 * time.Millisecond,
		Now:          func() time.Time { return now },
		OnPLI:        func(_ uint16, _ uint32, _ string) { pliCount++ },
	})

	// P-frame expires at 100ms; late fragments arriving afterwards must NOT recreate it or fire duplicate PLIs.
	pFrags, err := FragmentDatagram(DatagramVideoNALU, 50, 0, 0, bytes.Repeat([]byte("p"), 3000), 1000)
	tbFailIf(t, err != nil || len(pFrags) != 3, "fragment pFrags: %v (len=%d)", err, len(pFrags))
	tbMustf(t, tbDrop1(r.Push(pFrags[0])), "push pFrags[0]: %v")
	now = now.Add(110 * time.Millisecond)
	r.Expire(now)
	tbFailIf(t, pliCount != 1, "expected 1 PLI on initial timeout, got %d", pliCount)
	tbFailIf(t, r.Stats().Pending != 0, "expected 0 pending after expiry, got %d", r.Stats().Pending)

	// Late fragment arrives after expiry -> must be ignored (no zombie pending entry, no second PLI).
	tbMustf(t, tbDrop1(r.Push(pFrags[1])), "push late pFrags[1]: %v")
	tbFailIf(t, r.Stats().Pending != 0, "late fragment recreated zombie frame (pending=%d)", r.Stats().Pending)
	now = now.Add(200 * time.Millisecond)
	r.Expire(now)
	tbFailIf(t, pliCount != 1, "zombie frame triggered duplicate PLI (got %d, want 1)", pliCount)

	// Keyframe gets 2.5x timeout grace (250ms when FrameTimeout=100ms).
	kFrags, err := FragmentDatagram(DatagramVideoNALU, 51, DatagramFlagKeyframe, 0, bytes.Repeat([]byte("k"), 3000), 1000)
	tbFailIf(t, err != nil || len(kFrags) != 3, "fragment kFrags: %v", err)
	tbMustf(t, tbDrop1(r.Push(kFrags[0])), "push kFrags[0]: %v")
	now = now.Add(180 * time.Millisecond)
	r.Expire(now)
	tbFailIf(t, r.Stats().Pending != 1, "keyframe expired prematurely at 180ms (<250ms grace)")
	tbMustf(t, tbDrop1(r.Push(kFrags[1])), "push kFrags[1]: %v")
	frame, err := r.Push(kFrags[2])
	tbFailIf(t, err != nil || frame == nil || !frame.Keyframe, "expected keyframe to complete within grace window, frame=%+v err=%v", frame, err)
	tbFailIf(t, pliCount != 1, "expected no extra PLI on completed keyframe, got %d", pliCount)
}

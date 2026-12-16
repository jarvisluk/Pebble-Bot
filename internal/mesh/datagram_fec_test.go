package mesh

import (
	"bytes"
	"context"
	"encoding/binary"
	"math/rand"
	"testing"
	"time"
)

func TestDatagramFECWireHeaderFormat(t *testing.T) {
	xorPayload := []byte("xor-parity-payload-bytes")
	hdr := DatagramHeader{
		Kind:      DatagramVideoFEC,
		Flags:     DatagramFlagKeyframe,
		FrameID:   0xAABBCCDD,
		FragIdx:   6, // groupStart
		FragTotal: 6, // groupCount
		XORLen:    1180 ^ 345,
	}
	raw, err := EncodeDatagram(hdr, xorPayload)
	if err != nil {
		t.Fatalf("EncodeDatagram(FEC): %v", err)
	}
	if len(raw) != DatagramHeaderSize+len(xorPayload) {
		t.Fatalf("encoded len = %d, want %d", len(raw), DatagramHeaderSize+len(xorPayload))
	}
	if raw[0] != byte(DatagramVideoFEC) {
		t.Fatalf("raw[0] = 0x%02x, want 0x%02x", raw[0], byte(DatagramVideoFEC))
	}
	if raw[1] != DatagramFlagKeyframe {
		t.Fatalf("raw[1] flags = 0x%02x, want 0x%02x", raw[1], DatagramFlagKeyframe)
	}
	if got := binary.BigEndian.Uint32(raw[2:6]); got != 0xAABBCCDD {
		t.Fatalf("raw[2:6] frameID = 0x%x, want 0xAABBCCDD", got)
	}
	if got := binary.BigEndian.Uint16(raw[6:8]); got != 6 {
		t.Fatalf("raw[6:8] groupStart = %d, want 6", got)
	}
	if got := binary.BigEndian.Uint16(raw[8:10]); got != 6 {
		t.Fatalf("raw[8:10] groupCount = %d, want 6", got)
	}
	if got := binary.BigEndian.Uint16(raw[10:12]); got != (1180 ^ 345) {
		t.Fatalf("raw[10:12] xorLen = %d, want %d", got, 1180^345)
	}
	decHdr, decPayload, err := DecodeDatagram(raw)
	if err != nil {
		t.Fatalf("DecodeDatagram(FEC): %v", err)
	}
	if decHdr != hdr {
		t.Fatalf("decoded header = %+v, want %+v", decHdr, hdr)
	}
	if !bytes.Equal(decPayload, xorPayload) {
		t.Fatalf("decoded payload mismatch")
	}
}

func makeDeterministicPayload(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte((i*37 + int(seed)*13 + i/251) & 0xff)
	}
	return b
}

func TestDatagramFECSingleFragmentLossRecovery(t *testing.T) {
	t.Run("PFrameMiddleAndShortFinalFragmentLoss", func(t *testing.T) {
		// 10 fragments: 9*1180 + 317 = 10937 bytes -> K=8 groups: [0..7], [8..9]
		payload := makeDeterministicPayload(9*MaxDatagramPayload+317, 7)
		pkts, err := EncodeVideoNALUWithFEC(100, 0, 1, payload, MaxDatagramPayload)
		if err != nil {
			t.Fatalf("EncodeVideoNALUWithFEC: %v", err)
		}
		// Expect 10 data + 2 FEC = 12 packets
		if len(pkts) != 12 {
			t.Fatalf("packet count = %d, want 12", len(pkts))
		}

		// Drop frag 3 (middle of group 0) and frag 9 (shorter final fragment in group 1).
		var pliCalls int
		r := NewDatagramReassembler(ReassemblerConfig{
			OnPLI: func(_ uint16, _ uint32, _ string) { pliCalls++ },
		})
		var done *ReassembledFrame
		for _, pkt := range pkts {
			hdr, _, derr := DecodeDatagram(pkt)
			if derr != nil {
				t.Fatalf("DecodeDatagram: %v", derr)
			}
			if hdr.Kind == DatagramVideoNALU && (hdr.FragIdx == 3 || hdr.FragIdx == 9) {
				continue
			}
			fr, perr := r.Push(pkt)
			if perr != nil {
				t.Fatalf("Push: %v", perr)
			}
			if fr != nil {
				done = fr
			}
		}
		if done == nil {
			t.Fatal("expected frame to complete via FEC recovery")
		}
		if !bytes.Equal(done.Payload, payload) {
			t.Fatalf("recovered payload mismatch: got len %d, want %d", len(done.Payload), len(payload))
		}
		if pliCalls != 0 {
			t.Fatalf("expected 0 PLIs, got %d", pliCalls)
		}
		st := r.Stats()
		if st.FECRecovered != 2 || st.Dropped != 0 || st.Pending != 0 {
			t.Fatalf("unexpected stats: %+v", st)
		}
	})

	t.Run("4KIDRMultiGroupLossIncludingShortFinalFragment", func(t *testing.T) {
		// ~200KB 4K IDR frame: 173 full fragments + 1 short fragment (419 bytes) = 174 fragments.
		// K=6 -> 29 groups. Drop 1 fragment in every 3rd group plus the final short fragment (173).
		payload := makeDeterministicPayload(173*MaxDatagramPayload+419, 42)
		pkts, err := EncodeVideoNALUWithFEC(200, DatagramFlagKeyframe, 0, payload, MaxDatagramPayload)
		if err != nil {
			t.Fatalf("EncodeVideoNALUWithFEC: %v", err)
		}
		dropIdx := map[uint16]bool{173: true}
		for g := 0; g < 28; g += 3 {
			dropIdx[uint16(g*6+(g%6))] = true
		}
		var pliCalls int
		r := NewDatagramReassembler(ReassemblerConfig{
			OnPLI: func(_ uint16, _ uint32, _ string) { pliCalls++ },
		})
		var done *ReassembledFrame
		for _, pkt := range pkts {
			hdr, _, derr := DecodeDatagram(pkt)
			if derr != nil {
				t.Fatalf("DecodeDatagram: %v", derr)
			}
			if hdr.Kind == DatagramVideoNALU && dropIdx[hdr.FragIdx] {
				continue
			}
			fr, perr := r.Push(pkt)
			if perr != nil {
				t.Fatalf("Push: %v", perr)
			}
			if fr != nil {
				done = fr
			}
		}
		if done == nil {
			t.Fatal("expected 4K IDR frame to complete via FEC recovery")
		}
		if !done.Keyframe || done.FrameID != 200 {
			t.Fatalf("unexpected metadata: %+v", done)
		}
		if !bytes.Equal(done.Payload, payload) {
			t.Fatalf("recovered 4K IDR payload mismatch: len %d vs %d", len(done.Payload), len(payload))
		}
		if pliCalls != 0 {
			t.Fatalf("expected 0 PLIs, got %d", pliCalls)
		}
		if st := r.Stats(); st.FECRecovered != uint64(len(dropIdx)) {
			t.Fatalf("FECRecovered = %d, want %d", st.FECRecovered, len(dropIdx))
		}
	})

	t.Run("FECParityArrivesBeforeDataFragments", func(t *testing.T) {
		payload := makeDeterministicPayload(5*MaxDatagramPayload+123, 99)
		pkts, err := EncodeVideoNALUWithFEC(300, DatagramFlagKeyframe, 2, payload, MaxDatagramPayload)
		if err != nil {
			t.Fatalf("EncodeVideoNALUWithFEC: %v", err)
		}
		// Reverse packet order so FEC parity arrives first, and drop frag 5 (the short last fragment).
		r := NewDatagramReassembler(ReassemblerConfig{})
		var done *ReassembledFrame
		for i := len(pkts) - 1; i >= 0; i-- {
			hdr, _, derr := DecodeDatagram(pkts[i])
			if derr != nil {
				t.Fatalf("DecodeDatagram: %v", derr)
			}
			if hdr.Kind == DatagramVideoNALU && hdr.FragIdx == 5 {
				continue
			}
			fr, perr := r.Push(pkts[i])
			if perr != nil {
				t.Fatalf("Push: %v", perr)
			}
			if fr != nil {
				done = fr
			}
		}
		if done == nil {
			t.Fatal("expected frame recovery when FEC arrives before data fragments")
		}
		if !bytes.Equal(done.Payload, payload) {
			t.Fatalf("payload mismatch: len %d vs %d", len(done.Payload), len(payload))
		}
	})
}

func TestDatagramFECRandomPacketLoss4K60(t *testing.T) {
	const (
		totalFrames = 120 // 2 seconds at 60fps
		lossRate    = 0.015
	)
	simulate := func(withFEC bool) (completed, dropped int, fecRecovered uint64) {
		rng := rand.New(rand.NewSource(20261216))
		now := time.Unix(1700000000, 0)
		r := NewDatagramReassembler(ReassemblerConfig{
			Now:          func() time.Time { return now },
			FrameTimeout: 150 * time.Millisecond,
		})
		for f := 1; f <= totalFrames; f++ {
			now = now.Add(16 * time.Millisecond)
			isIDR := (f == 1 || f == 61)
			var payload []byte
			var flags uint8
			if isIDR {
				flags = DatagramFlagKeyframe
				payload = makeDeterministicPayload(160*1024+111, byte(f))
			} else {
				payload = makeDeterministicPayload(18*1024+77, byte(f))
			}
			var pkts [][]byte
			var err error
			if withFEC {
				pkts, err = EncodeVideoNALUWithFEC(uint32(f), flags, 0, payload, MaxDatagramPayload)
			} else {
				pkts, err = FragmentDatagram(DatagramVideoNALU, uint32(f), flags, 0, payload, MaxDatagramPayload)
			}
			if err != nil {
				t.Fatalf("encode frame %d: %v", f, err)
			}
			var got *ReassembledFrame
			for _, pkt := range pkts {
				if rng.Float64() < lossRate {
					continue
				}
				fr, perr := r.Push(pkt)
				if perr != nil {
					t.Fatalf("push frame %d: %v", f, perr)
				}
				if fr != nil {
					got = fr
				}
			}
			if got != nil {
				if !bytes.Equal(got.Payload, payload) {
					t.Fatalf("frame %d payload corrupted", f)
				}
				completed++
			} else {
				dropped++
			}
		}
		return completed, dropped, r.Stats().FECRecovered
	}

	noFECComp, noFECDrop, _ := simulate(false)
	fecComp, fecDrop, fecRec := simulate(true)
	t.Logf("4K60 @ 1.5%% loss: no-FEC completed=%d/%d dropped=%d | XOR-FEC completed=%d/%d dropped=%d fecRecovered=%d",
		noFECComp, totalFrames, noFECDrop, fecComp, totalFrames, fecDrop, fecRec)
	if fecRec == 0 {
		t.Fatal("expected XOR-FEC to recover lost fragments")
	}
	if fecDrop >= noFECDrop/3 {
		t.Fatalf("expected XOR-FEC to cut frame drops by >3x: fecDrop=%d vs noFECDrop=%d", fecDrop, noFECDrop)
	}
}

func TestDatagramFECBackwardCompatibilityAndDuplicates(t *testing.T) {
	// Small frame (<4 fragments) emits no FEC packets.
	small := makeDeterministicPayload(2*MaxDatagramPayload+50, 1)
	smallPkts, err := EncodeVideoNALUWithFEC(10, 0, 0, small, MaxDatagramPayload)
	if err != nil {
		t.Fatalf("EncodeVideoNALUWithFEC small: %v", err)
	}
	if len(smallPkts) != 3 {
		t.Fatalf("small frame packets = %d, want 3 (no FEC)", len(smallPkts))
	}

	// Larger frame: older receiver ignoring 0x13 still decodes cleanly from 0x10 packets alone.
	large := makeDeterministicPayload(10*MaxDatagramPayload+200, 2)
	allPkts, err := EncodeVideoNALUWithFEC(11, DatagramFlagKeyframe, 0, large, MaxDatagramPayload)
	if err != nil {
		t.Fatalf("EncodeVideoNALUWithFEC large: %v", err)
	}
	rOld := NewDatagramReassembler(ReassemblerConfig{})
	var oldDone *ReassembledFrame
	for _, pkt := range allPkts {
		if DatagramKind(pkt[0]) == DatagramVideoFEC {
			continue // Simulate older receiver ignoring unknown 0x13 type.
		}
		fr, perr := rOld.Push(pkt)
		if perr != nil {
			t.Fatalf("old receiver push: %v", perr)
		}
		if fr != nil {
			oldDone = fr
		}
	}
	if oldDone == nil || !bytes.Equal(oldDone.Payload, large) {
		t.Fatal("older receiver failed to decode frame without FEC packets")
	}

	// Duplicate and late FEC packets are harmless and trigger 0 PLIs.
	var pliCalls int
	rNew := NewDatagramReassembler(ReassemblerConfig{
		OnPLI: func(_ uint16, _ uint32, _ string) { pliCalls++ },
	})
	var fecPkts [][]byte
	var newDone *ReassembledFrame
	for _, pkt := range allPkts {
		if DatagramKind(pkt[0]) == DatagramVideoFEC {
			fecPkts = append(fecPkts, pkt)
			// Push duplicate FEC packet before completion.
			if fr, perr := rNew.Push(pkt); perr != nil || fr != nil {
				t.Fatalf("first FEC push = (%v, %v)", fr, perr)
			}
		}
		fr, perr := rNew.Push(pkt)
		if perr != nil {
			t.Fatalf("new receiver push: %v", perr)
		}
		if fr != nil {
			newDone = fr
		}
	}
	if newDone == nil || !bytes.Equal(newDone.Payload, large) {
		t.Fatal("new receiver failed to decode frame with duplicate FEC")
	}
	// Late FEC packets after completion must be ignored without error or PLI.
	for _, fp := range fecPkts {
		if fr, perr := rNew.Push(fp); perr != nil || fr != nil {
			t.Fatalf("late FEC push = (%v, %v), want (nil, nil)", fr, perr)
		}
	}
	if pliCalls != 0 {
		t.Fatalf("expected 0 PLIs, got %d", pliCalls)
	}
}

func TestSendVideoNALUMicroPacingAndFECRealQUIC(t *testing.T) {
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

	reasm := NewDatagramReassembler(ReassemblerConfig{FrameTimeout: time.Second})
	doneCh := make(chan *ReassembledFrame, 2)
	var fecSeen int
	handler := func(_ PeerID, hdr DatagramHeader, payload []byte) {
		if hdr.Kind == DatagramVideoFEC {
			fecSeen++
		}
		if fr, rerr := reasm.PushDecoded(hdr, payload); rerr == nil && fr != nil {
			select {
			case doneCh <- fr:
			default:
			}
		}
	}
	receiver.HandleDatagram(DatagramVideoNALU, handler)
	receiver.HandleDatagram(DatagramVideoFEC, handler)

	// 36KB frame -> >30 data fragments + FEC (>16 datagrams -> exercises micro-pacing).
	want := makeDeterministicPayload(36*1024+91, 55)
	t0 := time.Now()
	if err := sender.SendVideoNALU(ctx, receiver.PeerID(), 1, 500, true, want); err != nil {
		t.Fatalf("SendVideoNALU: %v", err)
	}
	elapsed := time.Since(t0)
	if elapsed > 2*time.Second {
		t.Fatalf("SendVideoNALU took unexpectedly long: %v", elapsed)
	}

	select {
	case got := <-doneCh:
		if !bytes.Equal(got.Payload, want) {
			t.Fatalf("reassembled payload mismatch: len %d vs %d", len(got.Payload), len(want))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for paced FEC video frame")
	}

	// Verify canceled context aborts pacing promptly.
	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if err := sender.SendVideoNALU(canceledCtx, receiver.PeerID(), 1, 501, true, want); err == nil {
		t.Fatal("expected error when sending with canceled context")
	}
}

package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

func makeR10AnnexBFrame(sliceBytes int, slices int, threeByteSC bool) []byte {
	sc := []byte{0, 0, 0, 1}
	if threeByteSC {
		sc = []byte{0, 0, 1}
	}
	sps := []byte{0x67, 0x64, 0x00, 0x28, 0xac, 0xd9, 0x40, 0x50, 0x05, 0xbb, 0x01, 0x10}
	pps := []byte{0x68, 0xeb, 0xe3, 0xcb, 0x22, 0xc0}
	var buf bytes.Buffer
	buf.Write(sc)
	buf.Write(sps)
	buf.Write(sc)
	buf.Write(pps)
	payload := bytes.Repeat([]byte{0x41, 0x42, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48}, (sliceBytes/8)+1)[:sliceBytes]
	for i := 0; i < slices; i++ {
		buf.Write(sc)
		if i == 0 {
			buf.Write([]byte{0x65, 0x88, 0x84, 0x00})
		} else {
			buf.Write([]byte{0x65, 0x00, 0x84, 0x00})
		}
		buf.Write(payload)
	}
	return buf.Bytes()
}

func BenchmarkR10AnnexBToAVCC128KB(b *testing.B) {
	frame := makeR10AnnexBFrame(32*1024, 4, true)
	b.ReportAllocs()
	b.SetBytes(int64(len(frame)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		avcc, ps, hasIDR := AnnexBToAVCC(frame, false)
		if len(avcc) == 0 || len(ps) != 2 || !hasIDR {
			b.Fatalf("unexpected result: avcc=%d ps=%d idr=%v", len(avcc), len(ps), hasIDR)
		}
	}
}

func BenchmarkR10AnnexBSplitterPush(b *testing.B) {
	idr := makeR10AnnexBFrame(8*1024, 2, false)
	var pBuf bytes.Buffer
	pBuf.Write([]byte{0, 0, 0, 1, 0x41, 0x9a, 0x24, 0x6c})
	pBuf.Write(bytes.Repeat([]byte{0x33}, 4*1024))
	pFrame := pBuf.Bytes()

	var stream bytes.Buffer
	for i := 0; i < 6; i++ {
		stream.Write(idr)
		for j := 0; j < 4; j++ {
			stream.Write(pFrame)
		}
	}
	data := stream.Bytes()

	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var sp AnnexBSplitter
		count := 0
		if err := sp.Push(data, func(H264Chunk) error {
			count++
			return nil
		}); err != nil {
			b.Fatal(err)
		}
		if err := sp.Flush(func(H264Chunk) error {
			count++
			return nil
		}); err != nil {
			b.Fatal(err)
		}
		if count == 0 {
			b.Fatal("expected emitted frames")
		}
	}
}

func BenchmarkR10ParseTargetCanonical(b *testing.B) {
	targets := []string{
		"local",
		"virtual:dev",
		"host:mac-mini",
		"host:mac-mini:virtual:slot1",
		"node:linux-gpu:virtual:research",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		spec := ParseTarget(targets[i%len(targets)])
		if spec.Raw == "" {
			b.Fatal("empty target")
		}
	}
}

func BenchmarkR10AllowManualInput120Hz(b *testing.B) {
	coord := NewCoordinator(nil, nil)
	coord.SetControlLeaseTTL(30 * time.Second)
	if _, err := coord.ClaimControl("host:mac-mini:virtual:slot1", "client-a", "MacBook", false); err != nil {
		b.Fatal(err)
	}
	defer coord.ReleaseControl("host:mac-mini:virtual:slot1", "client-a")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := coord.AllowManualInput("host:mac-mini:virtual:slot1", "client-a"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR10RustFragmentNALU64KB(b *testing.B) {
	c1, s1 := net.Pipe()
	c2, s2 := net.Pipe()
	defer c1.Close()
	defer s1.Close()
	defer c2.Close()
	defer s2.Close()

	// Minimal PBV1 server over net.Pipe replying with a single V2 wire packet.
	go func() {
		r := bufio.NewReaderSize(s2, 128*1024)
		var hdr [8]byte
		var respBuf bytes.Buffer
		codecStr := "avc1.640028"
		wirePkt := make([]byte, V2FrameHeaderLen+32)
		wirePkt[0] = V2WireVersion
		wirePkt[1] = V2MsgVideoFrame
		wirePkt[2] = CodecWireH264
		wirePkt[3] = FlagIDR
		binary.BigEndian.PutUint32(wirePkt[16:20], 1)
		binary.BigEndian.PutUint32(wirePkt[20:24], 32)

		respBuf.WriteString(pbv1Magic)
		respBuf.WriteByte(pbv1StatusOK)
		var len2 [2]byte
		binary.BigEndian.PutUint16(len2[:], uint16(len(codecStr)))
		respBuf.Write(len2[:])
		respBuf.WriteString(codecStr)
		var len4 [4]byte
		binary.BigEndian.PutUint32(len4[:], 1)
		respBuf.Write(len4[:])
		binary.BigEndian.PutUint32(len4[:], uint32(len(wirePkt)))
		respBuf.Write(len4[:])
		respBuf.Write(wirePkt)
		reply := respBuf.Bytes()

		discard := make([]byte, 128*1024)
		for {
			if _, err := io.ReadFull(r, hdr[:]); err != nil {
				return
			}
			bodyLen := int(binary.BigEndian.Uint32(hdr[4:8]))
			rem := bodyLen
			for rem > 0 {
				chunk := rem
				if chunk > len(discard) {
					chunk = len(discard)
				}
				if _, err := io.ReadFull(r, discard[:chunk]); err != nil {
					return
				}
				rem -= chunk
			}
			if _, err := s2.Write(reply); err != nil {
				return
			}
		}
	}()

	client := &RustDesktopClient{
		authToken:     "bench-token-0123456789abcdef0123456789abcdef",
		controlConn:   c1,
		controlReader: bufio.NewReaderSize(c1, 64*1024),
		videoConn:     c2,
		videoReader:   bufio.NewReaderSize(c2, 128*1024),
	}
	defer client.Close()

	annexB := makeR10AnnexBFrame(32*1024, 2, false)
	req := RustFragmentNALURequest{
		AnnexB:   annexB,
		Seq:      1,
		PTSUs:    1000,
		Width:    1920,
		Height:   1080,
		LogicalW: 1920,
		LogicalH: 1080,
		MTU:      1200,
		Epoch:    1,
	}
	ctx := context.Background()

	b.ReportAllocs()
	b.SetBytes(int64(len(annexB)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := client.FragmentNALU(ctx, req)
		if err != nil || len(res.Packets) != 1 {
			b.Fatalf("FragmentNALU failed: res=%+v err=%v", res, err)
		}
	}
}

func TestR10ParseTargetParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		raw  string
		kind TargetKind
		host string
		node string
		slot string
	}{
		{"", "local", TargetKindLocal, "", "", ""},
		{"LOCAL", "local", TargetKindLocal, "", "", ""},
		{"virtual:dev", "virtual:dev", TargetKindLocal, "", "", "dev"},
		{"VIRTUAL: dev ", "virtual:dev", TargetKindLocal, "", "", "dev"},
		{"local:virtual:s1", "virtual:s1", TargetKindLocal, "", "", "s1"},
		{"host:mac-mini", "host:mac-mini", TargetKindHost, "mac-mini", "", ""},
		{"peer:mac-mini", "host:mac-mini", TargetKindHost, "mac-mini", "", ""},
		{"host:mac-mini:virtual:slot1", "host:mac-mini:virtual:slot1", TargetKindHost, "mac-mini", "", "slot1"},
		{"HOST:mac-mini:VIRTUAL:slot1", "host:mac-mini:virtual:slot1", TargetKindHost, "mac-mini", "", "slot1"},
		{"node:gpu-1:virtual:dev", "node:gpu-1:virtual:dev", TargetKindNode, "", "gpu-1", "dev"},
		{"gpu-1:virtual:dev", "gpu-1:virtual:dev", TargetKindNode, "", "gpu-1", "dev"},
	}
	for _, tc := range cases {
		got := ParseTarget(tc.in)
		if got.Raw != tc.raw || got.Kind != tc.kind || got.HostID != tc.host || got.NodeID != tc.node || got.VirtualSlot != tc.slot {
			t.Fatalf("ParseTarget(%q) = %+v, want raw=%q kind=%q host=%q node=%q slot=%q", tc.in, got, tc.raw, tc.kind, tc.host, tc.node, tc.slot)
		}
	}
}

func TestR10AnnexBToAVCCAndSplitterParity(t *testing.T) {
	t.Parallel()
	frame := makeR10AnnexBFrame(1024, 3, true)
	avcc, ps, hasIDR := AnnexBToAVCC(frame, false)
	if !hasIDR || len(ps) != 2 || len(avcc) == 0 {
		t.Fatalf("AnnexBToAVCC unexpected: hasIDR=%v ps=%d avcc=%d", hasIDR, len(ps), len(avcc))
	}
	var sp AnnexBSplitter
	var chunks []H264Chunk
	if err := sp.Push(frame, func(c H264Chunk) error { chunks = append(chunks, c); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := sp.Push(frame, func(c H264Chunk) error { chunks = append(chunks, c); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := sp.Flush(func(c H264Chunk) error { chunks = append(chunks, c); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 || !chunks[0].Key || !chunks[1].Key || len(chunks[1].ParamSets) != 2 {
		t.Fatalf("unexpected chunks: count=%d", len(chunks))
	}
}

func TestR10CoordinatorLazyLeaseRefreshAndExpiry(t *testing.T) {
	t.Parallel()
	idleCh := make(chan ScreenState, 4)
	coord := NewCoordinator(func(st ScreenState) {
		if st.Owner == OwnerIdle {
			select {
			case idleCh <- st:
			default:
			}
		}
	}, nil)
	coord.SetControlLeaseTTL(150 * time.Millisecond)
	if _, err := coord.ClaimControl("host:mac-mini:virtual:slot1", "c1", "MacBook", false); err != nil {
		t.Fatal(err)
	}
	// Wait past half TTL using a timer, then refresh so the initial timer fires and re-arms.
	waitHalf := time.NewTimer(80 * time.Millisecond)
	defer waitHalf.Stop()
	<-waitHalf.C
	if err := coord.AllowManualInput("host:mac-mini:virtual:slot1", "c1"); err != nil {
		t.Fatalf("AllowManualInput refresh failed: %v", err)
	}
	waitSecondHalf := time.NewTimer(90 * time.Millisecond)
	defer waitSecondHalf.Stop()
	<-waitSecondHalf.C
	if st := coord.ScreenState("host:mac-mini:virtual:slot1"); st.Owner != OwnerHumanManual || st.OwnerClientID != "c1" {
		t.Fatalf("expected lease still held after refresh, got %+v", st)
	}
	// Wait via callback channel for natural expiry without further refreshes.
	expireDeadline := time.NewTimer(2 * time.Second)
	defer expireDeadline.Stop()
	select {
	case <-idleCh:
	case <-expireDeadline.C:
		t.Fatalf("expected lease to expire, still %+v", coord.ScreenState("host:mac-mini:virtual:slot1"))
	}
}

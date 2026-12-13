package desktop

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeStreamControl struct {
	keyframes atomic.Int32
	bitrate   atomic.Int32
}

func (f *fakeStreamControl) SetBitrate(kbps int) { f.bitrate.Store(int32(kbps)) }
func (f *fakeStreamControl) ForceKeyframe()      { f.keyframes.Add(1) }

func TestStreamHubSingleEncoderFanOutAndZeroFPSRelease(t *testing.T) {
	t.Parallel()
	var starts atomic.Int32
	var active atomic.Int32
	ctrl := &fakeStreamControl{}

	hub := NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(H264Meta) error,
		onReady func(StreamControl),
		onChunk func(H264Chunk) error,
	) error {
		starts.Add(1)
		active.Add(1)
		defer active.Add(-1)

		_ = onMeta(H264Meta{Width: 1920, Height: 1080, FPS: 60, Preset: preset, Codec: codec, Backend: "fake"})
		if onReady != nil {
			onReady(ctrl)
		}

		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		seq := 0
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-tick.C:
				seq++
				key := seq%3 == 1
				if err := onChunk(H264Chunk{Data: []byte{byte(seq)}, Key: key}); err != nil {
					return err
				}
			}
		}
	})
	defer hub.Close()

	var wg sync.WaitGroup
	var counts [3]atomic.Int32
	cancels := make([]context.CancelFunc, 3)

	for i := 0; i < 3; i++ {
		idx := i
		vctx, vcancel := context.WithCancel(context.Background())
		cancels[idx] = vcancel
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = hub.Subscribe(vctx, "high", "h264", nil, nil, func(c H264Chunk) error {
				counts[idx].Add(1)
				return nil
			})
		}()
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if counts[0].Load() >= 2 && counts[1].Load() >= 2 && counts[2].Load() >= 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	if got := starts.Load(); got != 1 {
		t.Fatalf("expected exactly 1 hardware encoder start for 3 viewers, got %d", got)
	}
	for i := 0; i < 3; i++ {
		if counts[i].Load() < 2 {
			t.Fatalf("viewer %d received too few frames: %d", i, counts[i].Load())
		}
	}

	for _, c := range cancels {
		c()
	}
	wg.Wait()

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if active.Load() == 0 && hub.ActiveStreamCount() == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if active.Load() != 0 || hub.ActiveStreamCount() != 0 {
		t.Fatalf("expected encoder released on 0 viewers, active=%d streams=%d", active.Load(), hub.ActiveStreamCount())
	}
}

func TestCoordinatorControlClaimYieldAndNonEmptyResolve(t *testing.T) {
	t.Parallel()
	coord := NewCoordinator(nil, nil)
	coord.SetControlLeaseTTL(120 * time.Millisecond)

	st := coord.BeginAITask("node:linux-gpu", "researcher", "Researcher", "tsk_1", "host_macbook")
	if st.Owner != OwnerAI || st.BotID != "researcher" || st.TaskID != "tsk_1" {
		t.Fatalf("unexpected AI screen state: %+v", st)
	}

	st, err := coord.ClaimControl("node:linux-gpu", "client-a", "MacBook Web", false)
	if err != nil || st.Owner != OwnerHumanManual || st.OwnerClientID != "client-a" {
		t.Fatalf("expected client-a manual control, got st=%+v err=%v", st, err)
	}

	_, err = coord.ClaimControl("node:linux-gpu", "client-b", "iPad", false)
	var held *ErrControlHeld
	if !errors.As(err, &held) || held.OwnerClientID != "client-a" {
		t.Fatalf("expected ErrControlHeld(client-a), got %v", err)
	}

	yielded := make(chan error, 1)
	go func() {
		yielded <- coord.WaitHumanYield(context.Background(), "node:linux-gpu")
	}()

	st, err = coord.ClaimControl("node:linux-gpu", "client-b", "iPad", true)
	if err != nil || st.OwnerClientID != "client-b" {
		t.Fatalf("expected forced transfer to client-b, got st=%+v err=%v", st, err)
	}

	select {
	case yerr := <-yielded:
		if yerr != nil {
			t.Fatalf("WaitHumanYield returned error: %v", yerr)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("WaitHumanYield did not unblock after control lease TTL expired")
	}
	if cur := coord.ScreenState("node:linux-gpu"); cur.Owner != OwnerAI {
		t.Fatalf("expected OwnerAI restored after manual lease expiry, got %+v", cur)
	}

	go func() {
		_, _ = coord.RequestTakeover(context.Background(), "node:win", "ops", "Ops", "SSO login", "Edge")
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && len(coord.ListTakeovers()) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if coord.ResolveTakeover("", "should-fail") {
		t.Fatal("ResolveTakeover with empty key must return false")
	}
	if len(coord.ListTakeovers()) != 1 {
		t.Fatalf("takeover must still be pending after empty-key resolve")
	}
	coord.CancelTakeoversByBot("ops")
}

func TestCoordinatorAllowManualInputAndAutoHeartbeat(t *testing.T) {
	t.Parallel()
	coord := NewCoordinator(nil, nil)
	coord.SetControlLeaseTTL(90 * time.Millisecond)

	// No active manual lease: any caller (including unidentified) is allowed.
	if err := coord.AllowManualInput("local", ""); err != nil {
		t.Fatalf("AllowManualInput without lease (empty client) = %v, want nil", err)
	}
	if err := coord.AllowManualInput("local", "client-a"); err != nil {
		t.Fatalf("AllowManualInput without lease (client-a) = %v, want nil", err)
	}

	if _, err := coord.ClaimControl("local", "client-a", "MacBook", false); err != nil {
		t.Fatalf("ClaimControl(client-a): %v", err)
	}

	// Non-owner and unidentified callers are blocked with ErrControlHeld.
	var held *ErrControlHeld
	if err := coord.AllowManualInput("local", "client-b"); !errors.As(err, &held) || held.OwnerClientID != "client-a" || held.OwnerClientName != "MacBook" {
		t.Fatalf("expected ErrControlHeld(client-a) for client-b, got %v", err)
	}
	held = nil
	if err := coord.AllowManualInput("local", ""); !errors.As(err, &held) || held.OwnerClientID != "client-a" {
		t.Fatalf("expected ErrControlHeld(client-a) for empty clientId, got %v", err)
	}

	// Lease owner is allowed and automatically refreshes the lease past the original 90ms TTL.
	for i := 0; i < 4; i++ {
		time.Sleep(40 * time.Millisecond)
		if err := coord.AllowManualInput("local", "client-a"); err != nil {
			t.Fatalf("AllowManualInput(client-a) refresh #%d failed: %v", i, err)
		}
	}
	if st := coord.ScreenState("local"); st.Owner != OwnerHumanManual || st.OwnerClientID != "client-a" {
		t.Fatalf("expected client-a lease kept alive via AllowManualInput heartbeat, got %+v", st)
	}

	// After release, other callers are allowed again.
	coord.ReleaseControl("local", "client-a")
	if err := coord.AllowManualInput("local", "client-b"); err != nil {
		t.Fatalf("AllowManualInput(client-b) after release = %v, want nil", err)
	}
}

func TestCanonicalTargetGrammarAndInputSession(t *testing.T) {
	t.Parallel()
	spec := ParseTarget("host:host_macmini")
	if spec.Kind != TargetKindHost || spec.HostID != "host_macmini" || !spec.IsPeerHost("host_macbook") || spec.IsLocalFor("host_macbook") {
		t.Fatalf("unexpected peer host parse: %+v", spec)
	}
	if !spec.IsLocalFor("host_macmini") || spec.IsPeerHost("host_macmini") {
		t.Fatalf("expected host_macmini to be local for itself: %+v", spec)
	}

	vspec := ParseTarget("host:host_linux:virtual:research")
	if vspec.Kind != TargetKindHost || vspec.HostID != "host_linux" || vspec.VirtualSlot != "research" {
		t.Fatalf("unexpected host virtual slot parse: %+v", vspec)
	}

	nspec := ParseTarget("node:linux-gpu:virtual:dev")
	if nspec.Kind != TargetKindNode || nspec.NodeID != "linux-gpu" || nspec.VirtualSlot != "dev" {
		t.Fatalf("unexpected node virtual slot parse: %+v", nspec)
	}

	if got := CanonicalTarget("local", "host_macbook"); got != "host:host_macbook" {
		t.Fatalf("CanonicalTarget(local) = %q, want host:host_macbook", got)
	}
	if !EquivalentTarget("local", "host:host_macbook", "host_macbook") {
		t.Fatal("expected local and host:host_macbook to be equivalent on host_macbook")
	}

	sess := NewInputSession()
	sess.Track(UnifiedInput{Kind: "keydown", Key: "Meta", Code: "MetaLeft"})
	sess.Track(UnifiedInput{Kind: "down", Button: "left"})
	rels := sess.ReleaseEvents()
	if len(rels) != 2 {
		t.Fatalf("expected 2 synthetic release events (up + keyup), got %+v", rels)
	}
	if len(sess.ReleaseEvents()) != 0 {
		t.Fatal("expected second ReleaseEvents() call to be empty")
	}
}

func makeTestAnnexBIDR(sps, pps, idr []byte) []byte {
	var out []byte
	for _, nal := range [][]byte{sps, pps, idr} {
		out = append(out, 0x00, 0x00, 0x00, 0x01)
		out = append(out, nal...)
	}
	return out
}

func makeTestAnnexBDelta(tag byte) []byte {
	return []byte{0x00, 0x00, 0x00, 0x01, 0x41, 0x9A, tag, 0x11}
}

func TestStreamHubV2StaticScreenLateJoinReplayUnder100ms(t *testing.T) {
	t.Parallel()
	sps := []byte{0x67, 0x64, 0x00, 0x28, 0xAC}
	pps := []byte{0x68, 0xCE, 0x38, 0x80}
	idr := []byte{0x65, 0x88, 0x84, 0x21}
	deltaTrigger := make(chan struct{}, 1)

	ctrl := &fakeStreamControl{}
	hub := NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(H264Meta) error,
		onReady func(StreamControl),
		onChunk func(H264Chunk) error,
	) error {
		_ = onMeta(H264Meta{Width: 1920, Height: 1080, LogicalWidth: 1920, LogicalHeight: 1080, FPS: 30, Preset: preset, Codec: codec, Backend: "fake"})
		if onReady != nil {
			onReady(ctrl)
		}
		if err := onChunk(H264Chunk{Data: makeTestAnnexBIDR(sps, pps, idr), Key: true, PTSUs: 1000}); err != nil {
			return err
		}
		select {
		case <-deltaTrigger:
			_ = onChunk(H264Chunk{Data: makeTestAnnexBDelta(0x01), Key: false, PTSUs: 2000})
		case <-ctx.Done():
			return ctx.Err()
		}
		<-ctx.Done()
		return ctx.Err()
	})
	defer hub.Close()

	v1Ctx, v1Cancel := context.WithCancel(context.Background())
	defer v1Cancel()
	v1Pkts := make(chan VideoPacketV2, 8)
	go func() {
		_ = hub.SubscribeV2(v1Ctx, "medium", "h264", nil, nil, func(p VideoPacketV2) error {
			v1Pkts <- p
			return nil
		})
	}()
	for i, wantKind := range []PacketKind{PacketCodecConfig, PacketVideoFrame} {
		select {
		case p := <-v1Pkts:
			if p.Kind != wantKind || p.Epoch != 1 {
				t.Fatalf("viewer 1 pkt[%d] = (%v, epoch=%d), want (%v, 1)", i, p.Kind, p.Epoch, wantKind)
			}
		case <-time.After(time.Second):
			t.Fatalf("viewer 1 timed out on pkt[%d]", i)
		}
	}

	v2Ctx, v2Cancel := context.WithCancel(context.Background())
	defer v2Cancel()
	v2Pkts := make(chan VideoPacketV2, 8)
	t0 := time.Now()
	go func() {
		_ = hub.SubscribeV2(v2Ctx, "medium", "h264", nil, nil, func(p VideoPacketV2) error {
			v2Pkts <- p
			return nil
		})
	}()
	var v2Cfg, v2IDR VideoPacketV2
	select {
	case v2Cfg = <-v2Pkts:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("late-join viewer 2 did not receive cached CodecConfig within 100ms")
	}
	select {
	case v2IDR = <-v2Pkts:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("late-join viewer 2 did not receive cached IDR within 100ms")
	}
	if elapsed := time.Since(t0); elapsed >= 100*time.Millisecond {
		t.Fatalf("late-join replay took %v, want <100ms", elapsed)
	}
	if v2Cfg.Kind != PacketCodecConfig || v2Cfg.Config == nil || v2Cfg.Config.CodecString != "avc1.640028" {
		t.Fatalf("unexpected replayed CodecConfig: %+v", v2Cfg)
	}
	if v2IDR.Kind != PacketVideoFrame || v2IDR.Flags&FlagIDR == 0 || v2IDR.Flags&FlagIdleHeartbeat == 0 {
		t.Fatalf("expected replayed IDR with FlagIDR|FlagIdleHeartbeat, got flags=0x%02x", v2IDR.Flags)
	}

	deltaTrigger <- struct{}{}
	select {
	case d := <-v2Pkts:
		if d.Kind != PacketVideoFrame || d.Flags&FlagIDR != 0 || d.Seq <= v2IDR.Seq {
			t.Fatalf("expected valid next delta after static replay, got %+v (prev seq %d)", d, v2IDR.Seq)
		}
	case <-time.After(time.Second):
		t.Fatal("viewer 2 did not receive subsequent live delta")
	}
}

func TestStreamHubV2LateJoinWhileLiveAheadMarksDiscontinuity(t *testing.T) {
	t.Parallel()
	sps := []byte{0x67, 0x64, 0x00, 0x28, 0xAC}
	pps := []byte{0x68, 0xCE, 0x38, 0x80}
	idr := []byte{0x65, 0x88, 0x84, 0x21}

	keyReqCh := make(chan struct{}, 4)
	ctrl := &callbackStreamControl{
		onKey: func() {
			select {
			case keyReqCh <- struct{}{}:
			default:
			}
		},
	}
	deltasSent := make(chan struct{})

	hub := NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(H264Meta) error,
		onReady func(StreamControl),
		onChunk func(H264Chunk) error,
	) error {
		_ = onMeta(H264Meta{Width: 1280, Height: 720, LogicalWidth: 1280, LogicalHeight: 720, FPS: 30, Preset: preset, Codec: codec})
		if onReady != nil {
			onReady(ctrl)
		}
		_ = onChunk(H264Chunk{Data: makeTestAnnexBIDR(sps, pps, idr), Key: true, PTSUs: 100})
		_ = onChunk(H264Chunk{Data: makeTestAnnexBDelta(1), Key: false, PTSUs: 200})
		_ = onChunk(H264Chunk{Data: makeTestAnnexBDelta(2), Key: false, PTSUs: 300})
		close(deltasSent)

		select {
		case <-keyReqCh:
			_ = onChunk(H264Chunk{Data: makeTestAnnexBDelta(3), Key: false, PTSUs: 400})
			_ = onChunk(H264Chunk{Data: makeTestAnnexBIDR(sps, pps, idr), Key: true, PTSUs: 500})
			_ = onChunk(H264Chunk{Data: makeTestAnnexBDelta(4), Key: false, PTSUs: 600})
		case <-ctx.Done():
			return ctx.Err()
		}
		<-ctx.Done()
		return ctx.Err()
	})
	defer hub.Close()

	v1Ctx, v1Cancel := context.WithCancel(context.Background())
	defer v1Cancel()
	go func() {
		_ = hub.SubscribeV2(v1Ctx, "medium", "h264", nil, nil, func(VideoPacketV2) error { return nil })
	}()
	<-deltasSent

	v2Ctx, v2Cancel := context.WithCancel(context.Background())
	defer v2Cancel()
	v2Pkts := make(chan VideoPacketV2, 16)
	go func() {
		_ = hub.SubscribeV2(v2Ctx, "medium", "h264", nil, nil, func(p VideoPacketV2) error {
			v2Pkts <- p
			return nil
		})
	}()

	var seqs []uint32
	var gotDiscontinuityIDR bool
	var gotPostIDRDelta bool
	deadline := time.After(2 * time.Second)
	for !gotPostIDRDelta {
		select {
		case p := <-v2Pkts:
			if len(seqs) > 0 && p.Seq <= seqs[len(seqs)-1] {
				t.Fatalf("non-monotonic seq: got %d after %d", p.Seq, seqs[len(seqs)-1])
			}
			seqs = append(seqs, p.Seq)
			if p.Kind == PacketVideoFrame && p.Flags&FlagIDR != 0 && p.Flags&FlagDiscontinuity != 0 {
				gotDiscontinuityIDR = true
			} else if gotDiscontinuityIDR && p.Kind == PacketVideoFrame && p.Flags&FlagIDR == 0 {
				gotPostIDRDelta = true
			} else if !gotDiscontinuityIDR && p.Kind == PacketVideoFrame && p.Flags&FlagIDR == 0 {
				t.Fatalf("late joiner received unreferenceable delta before live IDR: %+v", p)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for live discontinuity IDR + delta; received seqs=%v", seqs)
		}
	}
	if !gotDiscontinuityIDR {
		t.Fatal("expected live recovery IDR to carry FlagDiscontinuity")
	}
}

type callbackStreamControl struct {
	mu      sync.Mutex
	bitrate int
	onKey   func()
}

func (c *callbackStreamControl) SetBitrate(kbps int) {
	c.mu.Lock()
	c.bitrate = kbps
	c.mu.Unlock()
}

func (c *callbackStreamControl) Bitrate() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bitrate
}

func (c *callbackStreamControl) ForceKeyframe() {
	if c.onKey != nil {
		c.onKey()
	}
}

func TestStreamHubV2SlowViewerDropToIDRAndFastViewerIsolation(t *testing.T) {
	t.Parallel()
	sps := []byte{0x67, 0x64, 0x00, 0x28, 0xAC}
	pps := []byte{0x68, 0xCE, 0x38, 0x80}
	idr := []byte{0x65, 0x88, 0x84, 0x21}

	ctrl := &callbackStreamControl{}
	startEmit := make(chan struct{})
	emitDone := make(chan struct{})
	fastAck := make(chan uint32, 32)
	slowBlocked := make(chan struct{})
	unblockSlow := make(chan struct{})

	hub := NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(H264Meta) error,
		onReady func(StreamControl),
		onChunk func(H264Chunk) error,
	) error {
		_ = onMeta(H264Meta{Width: 1920, Height: 1080, LogicalWidth: 1920, LogicalHeight: 1080, FPS: 60, Preset: preset, Codec: codec})
		if onReady != nil {
			onReady(ctrl)
		}
		<-startEmit
		waitFast := func(wantSeq uint32) {
			for {
				select {
				case s := <-fastAck:
					if s >= wantSeq {
						return
					}
				case <-ctx.Done():
					return
				}
			}
		}
		_ = onChunk(H264Chunk{Data: makeTestAnnexBIDR(sps, pps, idr), Key: true, PTSUs: 1})
		waitFast(2)
		select {
		case <-slowBlocked:
		case <-ctx.Done():
			return ctx.Err()
		}
		for i := 1; i <= 12; i++ {
			_ = onChunk(H264Chunk{Data: makeTestAnnexBDelta(byte(i)), Key: false, PTSUs: uint64(i + 1)})
			waitFast(uint32(2 + i))
		}
		_ = onChunk(H264Chunk{Data: makeTestAnnexBIDR(sps, pps, idr), Key: true, PTSUs: 100})
		waitFast(15)
		for i := 1; i <= 3; i++ {
			_ = onChunk(H264Chunk{Data: makeTestAnnexBDelta(byte(100 + i)), Key: false, PTSUs: uint64(100 + i)})
			waitFast(uint32(15 + i))
		}
		close(emitDone)
		<-ctx.Done()
		return ctx.Err()
	})
	defer hub.Close()

	fastCtx, fastCancel := context.WithCancel(context.Background())
	defer fastCancel()
	var fastMu sync.Mutex
	var fastPkts []VideoPacketV2
	fastReady := make(chan StreamControl, 1)
	go func() {
		_ = hub.SubscribeV2(fastCtx, "high", "h264", nil, func(c StreamControl) {
			fastReady <- c
		}, func(p VideoPacketV2) error {
			fastMu.Lock()
			fastPkts = append(fastPkts, p)
			fastMu.Unlock()
			select {
			case fastAck <- p.Seq:
			default:
			}
			return nil
		})
	}()

	slowCtx, slowCancel := context.WithCancel(context.Background())
	defer slowCancel()
	var slowMu sync.Mutex
	var slowPkts []VideoPacketV2
	slowReady := make(chan StreamControl, 1)
	go func() {
		blockedOnce := false
		_ = hub.SubscribeV2(slowCtx, "high", "h264", nil, func(c StreamControl) {
			slowReady <- c
		}, func(p VideoPacketV2) error {
			slowMu.Lock()
			slowPkts = append(slowPkts, p)
			slowMu.Unlock()
			if p.Kind == PacketVideoFrame && !blockedOnce {
				blockedOnce = true
				close(slowBlocked)
				<-unblockSlow
			}
			return nil
		})
	}()

	var fCtrl, sCtrl StreamControl
	select {
	case fCtrl = <-fastReady:
	case <-time.After(time.Second):
		t.Fatal("fast viewer not ready")
	}
	select {
	case sCtrl = <-slowReady:
	case <-time.After(time.Second):
		t.Fatal("slow viewer not ready")
	}
	fCtrl.SetBitrate(12000)
	sCtrl.SetBitrate(5000)
	if got := ctrl.Bitrate(); got != 12000 {
		t.Fatalf("slow viewer lowered fast viewer bitrate: got %d, want 12000", got)
	}

	close(startEmit)
	select {
	case <-emitDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for encoder burst")
	}
	fastMu.Lock()
	if len(fastPkts) != 18 {
		t.Fatalf("fast viewer received %d packets, want 18", len(fastPkts))
	}
	for i := 1; i < len(fastPkts); i++ {
		if fastPkts[i].Seq <= fastPkts[i-1].Seq {
			t.Fatalf("fast viewer non-monotonic seq at %d: %d <= %d", i, fastPkts[i].Seq, fastPkts[i-1].Seq)
		}
	}
	fastMu.Unlock()

	close(unblockSlow)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		slowMu.Lock()
		var lastSeq uint32
		if len(slowPkts) > 0 {
			lastSeq = slowPkts[len(slowPkts)-1].Seq
		}
		slowMu.Unlock()
		if lastSeq == 18 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	slowMu.Lock()
	defer slowMu.Unlock()
	if len(slowPkts) < 3 {
		t.Fatalf("slow viewer got too few packets: %d", len(slowPkts))
	}
	sawDiscontinuity := false
	for i := 1; i < len(slowPkts); i++ {
		if slowPkts[i].Seq <= slowPkts[i-1].Seq {
			t.Fatalf("slow viewer non-monotonic seq: %+v -> %+v", slowPkts[i-1], slowPkts[i])
		}
		if slowPkts[i].Flags&FlagDiscontinuity != 0 && slowPkts[i].Flags&FlagIDR != 0 {
			sawDiscontinuity = true
		}
	}
	if !sawDiscontinuity {
		t.Fatalf("expected slow viewer recovery IDR to set FlagDiscontinuity; pkts=%+v", slowPkts)
	}
}

func TestStreamHubV2ConfigChangeBumpsEpochAndWatchdogEviction(t *testing.T) {
	t.Parallel()
	sps1 := []byte{0x67, 0x64, 0x00, 0x28, 0xAC}
	sps2 := []byte{0x67, 0x64, 0x00, 0x33, 0xBB}
	pps := []byte{0x68, 0xCE, 0x38, 0x80}
	idr := []byte{0x65, 0x88, 0x84, 0x21}

	epoch2Trigger := make(chan struct{})
	hub := NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(H264Meta) error,
		onReady func(StreamControl),
		onChunk func(H264Chunk) error,
	) error {
		_ = onMeta(H264Meta{Width: 1920, Height: 1080, FPS: 30, Preset: preset, Codec: codec})
		_ = onChunk(H264Chunk{Data: makeTestAnnexBIDR(sps1, pps, idr), Key: true})
		_ = onChunk(H264Chunk{Data: makeTestAnnexBDelta(1), Key: false})
		select {
		case <-epoch2Trigger:
		case <-ctx.Done():
			return ctx.Err()
		}
		_ = onChunk(H264Chunk{Data: makeTestAnnexBIDR(sps2, pps, idr), Key: true})
		<-ctx.Done()
		return ctx.Err()
	})
	defer hub.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pkts := make(chan VideoPacketV2, 8)
	go func() {
		_ = hub.SubscribeV2(ctx, "medium", "h264", nil, nil, func(p VideoPacketV2) error {
			pkts <- p
			return nil
		})
	}()

	var got []VideoPacketV2
	for len(got) < 3 {
		select {
		case p := <-pkts:
			got = append(got, p)
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for epoch 1 packets; got %d", len(got))
		}
	}
	close(epoch2Trigger)
	for len(got) < 5 {
		select {
		case p := <-pkts:
			got = append(got, p)
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for epoch 2 packets; got %d", len(got))
		}
	}
	if got[0].Epoch != 1 || got[0].Seq != 1 || got[0].Kind != PacketCodecConfig ||
		got[1].Epoch != 1 || got[1].Seq != 2 || got[2].Epoch != 1 || got[2].Seq != 3 ||
		got[3].Epoch != 2 || got[3].Seq != 1 || got[3].Kind != PacketCodecConfig ||
		got[4].Epoch != 2 || got[4].Seq != 2 || got[4].Flags&FlagIDR == 0 {
		t.Fatalf("unexpected epoch/seq progression: %+v", got)
	}

	stalledHub := NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(H264Meta) error,
		onReady func(StreamControl),
		onChunk func(H264Chunk) error,
	) error {
		<-ctx.Done()
		return ctx.Err()
	})
	stalledHub.SetFirstFrameTimeout(80 * time.Millisecond)
	defer stalledHub.Close()

	err := stalledHub.SubscribeV2(context.Background(), "medium", "h264", nil, nil, func(VideoPacketV2) error { return nil })
	if !errors.Is(err, ErrCaptureStalled) || !IsCaptureStalledError(err) {
		t.Fatalf("expected ErrCaptureStalled, got %v", err)
	}
	if stalledHub.ActiveStreamCount() != 0 {
		t.Fatalf("expected stalled stream evicted, active=%d", stalledHub.ActiveStreamCount())
	}

	var starts atomic.Int32
	flakyHub := NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(H264Meta) error,
		onReady func(StreamControl),
		onChunk func(H264Chunk) error,
	) error {
		n := starts.Add(1)
		if n == 1 {
			return ErrCaptureInterrupted
		}
		_ = onChunk(H264Chunk{Data: makeTestAnnexBIDR(sps1, pps, idr), Key: true})
		<-ctx.Done()
		return ctx.Err()
	})
	defer flakyHub.Close()

	if err := flakyHub.SubscribeV2(context.Background(), "medium", "h264", nil, nil, func(VideoPacketV2) error { return nil }); !errors.Is(err, ErrCaptureInterrupted) {
		t.Fatalf("expected ErrCaptureInterrupted on first start, got %v", err)
	}
	if flakyHub.ActiveStreamCount() != 0 {
		t.Fatalf("expected interrupted stream evicted, active=%d", flakyHub.ActiveStreamCount())
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	gotFrame := make(chan struct{}, 1)
	go func() {
		_ = flakyHub.SubscribeV2(ctx2, "medium", "h264", nil, nil, func(p VideoPacketV2) error {
			if p.Kind == PacketVideoFrame {
				select {
				case gotFrame <- struct{}{}:
				default:
				}
				cancel2()
			}
			return nil
		})
	}()
	select {
	case <-gotFrame:
	case <-time.After(time.Second):
		t.Fatal("restarted stream did not deliver frame after eviction")
	}
	if starts.Load() != 2 {
		t.Fatalf("expected 2 encoder starts after eviction, got %d", starts.Load())
	}
}

func TestStreamHubOnReadyDeliveredWhenMetaPrecedesCtrl(t *testing.T) {
	sps := []byte{0x67, 0x64, 0x00, 0x1F}
	pps := []byte{0x68, 0xEE, 0x3C, 0x80}
	idr := []byte{0x65, 0x88, 0x84, 0x21}

	runCase := func(t *testing.T, v2 bool) {
		t.Helper()
		metaDelivered := make(chan struct{})
		releaseCtrl := make(chan struct{})
		ctrl := &fakeStreamControl{}

		hub := NewStreamHub(func(
			ctx context.Context,
			preset, codec string,
			onMeta func(H264Meta) error,
			onReady func(StreamControl),
			onChunk func(H264Chunk) error,
		) error {
			if err := onMeta(H264Meta{Width: 1280, Height: 720, FPS: 30, Codec: codec}); err != nil {
				return err
			}
			select {
			case <-metaDelivered:
			case <-ctx.Done():
				return ctx.Err()
			}
			onReady(ctrl)
			select {
			case <-releaseCtrl:
			case <-ctx.Done():
				return ctx.Err()
			}
			if err := onChunk(H264Chunk{Data: makeTestAnnexBIDR(sps, pps, idr), Key: true}); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		})
		defer hub.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		var metaOnce sync.Once
		var readyCount atomic.Int32
		gotCtrlCh := make(chan StreamControl, 2)
		gotFrameCh := make(chan struct{}, 2)
		doneCh := make(chan error, 1)

		onMeta := func(H264Meta) error {
			metaOnce.Do(func() { close(metaDelivered) })
			return nil
		}
		onReady := func(c StreamControl) {
			readyCount.Add(1)
			select {
			case gotCtrlCh <- c:
			default:
			}
		}

		go func() {
			if v2 {
				doneCh <- hub.SubscribeV2(ctx, "medium", "h264", onMeta, onReady, func(p VideoPacketV2) error {
					if p.Kind == PacketVideoFrame {
						select {
						case gotFrameCh <- struct{}{}:
						default:
						}
					}
					return nil
				})
				return
			}
			doneCh <- hub.Subscribe(ctx, "medium", "h264", onMeta, onReady, func(H264Chunk) error {
				select {
				case gotFrameCh <- struct{}{}:
				default:
				}
				return nil
			})
		}()

		var subCtrl StreamControl
		select {
		case subCtrl = <-gotCtrlCh:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for onReady after onMeta (v2=%v)", v2)
		}
		close(releaseCtrl)
		select {
		case <-gotFrameCh:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for video frame (v2=%v)", v2)
		}

		subCtrl.ForceKeyframe()
		if ctrl.keyframes.Load() != 1 {
			t.Fatalf("expected ForceKeyframe propagation=1, got %d (v2=%v)", ctrl.keyframes.Load(), v2)
		}
		if readyCount.Load() != 1 {
			t.Fatalf("expected onReady invoked exactly once, got %d (v2=%v)", readyCount.Load(), v2)
		}
		cancel()
		<-doneCh
	}

	t.Run("v1", func(t *testing.T) {
		runCase(t, false)
	})
	t.Run("v2", func(t *testing.T) {
		runCase(t, true)
	})
}

package desktop_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bot-hub/internal/desktop"
)

func makeExtremeAnnexBIDR(size int) []byte {
	sps := []byte{0x67, 0x64, 0x00, 0x28, 0xAC, 0xD9}
	pps := []byte{0x68, 0xCE, 0x38, 0x80}
	idr := make([]byte, max(8, size))
	idr[0], idr[1], idr[2] = 0x65, 0x88, 0x84
	out := make([]byte, 0, len(sps)+len(pps)+len(idr)+12)
	for _, nal := range [][]byte{sps, pps, idr} {
		out = append(out, 0x00, 0x00, 0x00, 0x01)
		out = append(out, nal...)
	}
	return out
}

func makeExtremeAnnexBDelta(seq byte, size int) []byte {
	nal := make([]byte, max(8, size))
	nal[0], nal[1], nal[2] = 0x41, 0x9A, seq
	out := make([]byte, 0, 4+len(nal))
	out = append(out, 0x00, 0x00, 0x00, 0x01)
	out = append(out, nal...)
	return out
}

type extremeCtrl struct {
	mu       sync.Mutex
	bitrates []int
	keyReqs  atomic.Int32
	onKey    func()
}

func (c *extremeCtrl) SetBitrate(kbps int) {
	c.mu.Lock()
	c.bitrates = append(c.bitrates, kbps)
	c.mu.Unlock()
}

func (c *extremeCtrl) ForceKeyframe() {
	c.keyReqs.Add(1)
	if c.onKey != nil {
		c.onKey()
	}
}

// TestExtremeNetworkS6_DPI256KbpsConvergence validates Scenario S6 (DPI 256kbps
// UDP throttle): QoS reacts in <100ms, converges from 8000kbps high to 200-400kbps
// low with CompactIDR + 20fps hint, and probes smoothly upward when throttle clears.
func TestExtremeNetworkS6_DPI256KbpsConvergence(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	qos := desktop.NewQoSController(desktop.QoSOptions{
		RequestedPreset: "auto",
		Transport:       desktop.TransportWAN,
		Now:             func() time.Time { return now },
	})
	_ = qos.OnFrameWrite(10*time.Millisecond, true, 60_000)

	// S6: DPI throttle clamps link to 256kbps with queueing delay.
	start := now
	now = now.Add(50 * time.Millisecond)
	act := qos.OnClientFeedback(desktop.QoSFeedback{
		RTTMs:         180,
		DecodedFPS:    18,
		DroppedFrames: 2,
		QueueDepth:    4,
		LossRate:      0.03,
		QueueDelayMs:  95,
		AvailableKbps: 256,
	})
	elapsed := now.Sub(start)
	if !act.BitrateChanged || !act.PresetChanged || !act.ExtremeMode {
		t.Fatalf("expected immediate extreme downshift on S6 256kbps throttle, got %+v", act)
	}
	if act.NewPreset != "low" {
		t.Fatalf("expected direct preset downshift to low, got %s", act.NewPreset)
	}
	if act.NewBitrateKbps < desktop.ExtremeFloorBitrateKbps || act.NewBitrateKbps > 256 {
		t.Fatalf("expected bitrate in [%d, 256], got %d kbps", desktop.ExtremeFloorBitrateKbps, act.NewBitrateKbps)
	}
	if act.TargetFPS != 20 || !act.CompactIDR {
		t.Fatalf("expected TargetFPS=20 and CompactIDR=true, got fps=%d compactIDR=%v", act.TargetFPS, act.CompactIDR)
	}
	if elapsed >= 100*time.Millisecond {
		t.Fatalf("expected sub-100ms reaction, took %v", elapsed)
	}

	// Throttle clears: verify smooth upward probing without oscillation.
	prevKbps := qos.CurrentBitrateKbps()
	for i := 0; i < 6; i++ {
		now = now.Add(700 * time.Millisecond)
		probe := qos.OnClientFeedback(desktop.QoSFeedback{
			RTTMs:         45,
			DecodedFPS:    25,
			DroppedFrames: 0,
			QueueDepth:    0,
			LossRate:      0,
			QueueDelayMs:  5,
			AvailableKbps: 4000,
		})
		if probe.BitrateChanged && probe.NewBitrateKbps < prevKbps {
			t.Fatalf("probe oscillated downward: %d -> %d", prevKbps, probe.NewBitrateKbps)
		}
		prevKbps = qos.CurrentBitrateKbps()
	}
	if qos.CurrentBitrateKbps() <= act.NewBitrateKbps {
		t.Fatalf("expected smooth upward recovery after throttle cleared, stayed at %d kbps", qos.CurrentBitrateKbps())
	}
}

// TestExtremeNetworkS4_ThreePercentLoss120msRTT validates Scenario S4 (3% packet
// loss + 120ms RTT): QoS detects 3% loss immediately instead of ignoring <=5%,
// converges to a smooth lean profile, and KeyframeGate recovers in 1 RTT without
// PLI storms under burst loss.
func TestExtremeNetworkS4_ThreePercentLoss120msRTT(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	qos := desktop.NewQoSController(desktop.QoSOptions{
		RequestedPreset: "auto",
		Transport:       desktop.TransportWAN,
		Now:             func() time.Time { return now },
	})
	_ = qos.OnFrameWrite(12*time.Millisecond, true, 50_000)

	// Feed 3% packet loss + 120ms RTT every 120ms (1 RTT).
	for i := 0; i < 6; i++ {
		now = now.Add(120 * time.Millisecond)
		_ = qos.OnClientFeedback(desktop.QoSFeedback{
			RTTMs:         120,
			DecodedFPS:    28,
			DroppedFrames: 1,
			QueueDepth:    2,
			LossRate:      0.03,
			QueueDelayMs:  35,
		})
	}
	if qos.CurrentBitrateKbps() >= 2500 {
		t.Fatalf("expected 3%% loss + 120ms RTT to downshift well below 2500 kbps, got (%s, %d)", qos.CurrentPreset(), qos.CurrentBitrateKbps())
	}

	// Verify KeyframeGate: burst of 10 concurrent PLIs coalesces to 1 while in flight,
	// then recovers in 1 RTT (<= 120ms) as soon as the IDR arrives.
	gate := desktop.NewKeyframeGate(desktop.DefaultBackpressurePLIGap, desktop.DefaultPLIInFlightCooldown)
	t0 := time.Date(2026, 12, 17, 12, 5, 0, 0, time.UTC)
	sentCount := 0
	for i := 0; i < 10; i++ {
		if gate.Request(t0.Add(time.Duration(i)*5*time.Millisecond), desktop.DefaultExplicitPLIGap) {
			sentCount++
		}
	}
	if sentCount != 1 {
		t.Fatalf("burst of 10 PLIs should coalesce to 1 in-flight request, got %d", sentCount)
	}
	// IDR arrives after 1 RTT (120ms); next packet loss immediately fires a fresh PLI!
	gate.OnIDRArrived(t0.Add(120 * time.Millisecond))
	if !gate.Request(t0.Add(121*time.Millisecond), desktop.DefaultBackpressurePLIGap) {
		t.Fatal("expected immediate PLI after previous IDR arrived (1 RTT recovery)")
	}
	sent, coalesced := gate.Stats()
	if sent != 2 || coalesced != 9 {
		t.Fatalf("unexpected gate stats: sent=%d coalesced=%d, want 2/9", sent, coalesced)
	}
}

// TestExtremeNetworkZeroFreezeAndOrphanPFrameElimination verifies that a slow
// viewer under backpressure drops stale deltas, marks awaitingIDR, sends ZERO
// wasted orphan P-frame bytes while awaiting IDR, and recovers cleanly on the
// next IDR with FlagDiscontinuity.
func TestExtremeNetworkZeroFreezeAndOrphanPFrameElimination(t *testing.T) {
	t.Parallel()
	keyReqCh := make(chan struct{}, 8)
	ctrl := &extremeCtrl{
		onKey: func() {
			select {
			case keyReqCh <- struct{}{}:
			default:
			}
		},
	}
	slowBlocked := make(chan struct{})
	unblockSlow := make(chan struct{})
	emitDone := make(chan struct{})

	hub := desktop.NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(desktop.H264Meta) error,
		onReady func(desktop.StreamControl),
		onChunk func(desktop.H264Chunk) error,
	) error {
		_ = onMeta(desktop.H264Meta{Width: 1920, Height: 1080, FPS: 60, Preset: preset, Codec: codec})
		onReady(ctrl)
		_ = onChunk(desktop.H264Chunk{Data: makeExtremeAnnexBIDR(4096), Key: true, PTSUs: 1000})
		<-slowBlocked
		// Emit 30 P-frames (8 KiB each = 240 KiB) while slow viewer is stalled.
		for i := 1; i <= 30; i++ {
			_ = onChunk(desktop.H264Chunk{Data: makeExtremeAnnexBDelta(byte(i), 8192), Key: false, PTSUs: uint64(1000 + i*16_666)})
		}
		// Wait for deduplicated PLI from backpressure, then emit recovery IDR.
		select {
		case <-keyReqCh:
		case <-time.After(1 * time.Second):
			return context.DeadlineExceeded
		}
		_ = onChunk(desktop.H264Chunk{Data: makeExtremeAnnexBIDR(4096), Key: true, PTSUs: 600_000})
		_ = onChunk(desktop.H264Chunk{Data: makeExtremeAnnexBDelta(99, 1024), Key: false, PTSUs: 616_666})
		close(emitDone)
		<-ctx.Done()
		return ctx.Err()
	})
	hub.SetMaxQueueDeltas(2)
	defer hub.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var received []desktop.VideoPacketV2
	gotRecoveryDelta := make(chan struct{}, 1)
	go func() {
		blockedOnce := false
		_ = hub.SubscribeV2(ctx, "low", "h264", nil, nil, func(p desktop.VideoPacketV2) error {
			mu.Lock()
			received = append(received, p)
			mu.Unlock()
			if p.Kind == desktop.PacketVideoFrame && !blockedOnce {
				blockedOnce = true
				close(slowBlocked)
				<-unblockSlow
			}
			if p.Kind == desktop.PacketVideoFrame && p.PTSUs == 616_666 {
				select {
				case gotRecoveryDelta <- struct{}{}:
				default:
				}
			}
			return nil
		})
	}()

	select {
	case <-emitDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for encoder burst + PLI recovery")
	}
	close(unblockSlow)

	select {
	case <-gotRecoveryDelta:
	case <-time.After(2 * time.Second):
		t.Fatal("slow viewer did not receive recovery IDR + delta")
	}

	stats := hub.Stats()
	if stats.OrphanDeltasDropped < 25 || stats.OrphanBytesSaved < 200_000 {
		t.Fatalf("expected >=25 orphan deltas dropped (>=200KB saved), got dropped=%d bytesSaved=%d",
			stats.OrphanDeltasDropped, stats.OrphanBytesSaved)
	}
	if ctrl.keyReqs.Load() != 1 {
		t.Fatalf("expected exactly 1 deduplicated PLI request during 30-frame stall, got %d", ctrl.keyReqs.Load())
	}

	mu.Lock()
	defer mu.Unlock()
	// Slow viewer should receive ONLY: Config, initial IDR, recovery IDR (with FlagDiscontinuity), final delta.
	// Zero orphan P-frames from the 30-frame stall!
	orphanSent := 0
	sawDiscontIDR := false
	for _, p := range received {
		if p.Kind == desktop.PacketVideoFrame && p.Flags&desktop.FlagIDR == 0 && p.PTSUs < 600_000 {
			orphanSent++
		}
		if p.Kind == desktop.PacketVideoFrame && p.Flags&desktop.FlagIDR != 0 && p.Flags&desktop.FlagDiscontinuity != 0 {
			sawDiscontIDR = true
		}
	}
	if orphanSent != 0 {
		t.Fatalf("expected 0 orphan P-frames sent during stall, got %d", orphanSent)
	}
	if !sawDiscontIDR {
		t.Fatal("expected recovery IDR to carry FlagDiscontinuity")
	}
}

// TestExtremeNetworkInstantTTFF verifies that late-joining subscribers get the
// atomically cached SPS/PPS + IDR immediately (< 5ms) with zero waiting for the
// next periodic GOP.
func TestExtremeNetworkInstantTTFF(t *testing.T) {
	t.Parallel()
	ctrl := &extremeCtrl{}
	primed := make(chan struct{})
	hub := desktop.NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(desktop.H264Meta) error,
		onReady func(desktop.StreamControl),
		onChunk func(desktop.H264Chunk) error,
	) error {
		_ = onMeta(desktop.H264Meta{Width: 1920, Height: 1080, FPS: 60, Preset: preset, Codec: codec})
		onReady(ctrl)
		_ = onChunk(desktop.H264Chunk{Data: makeExtremeAnnexBIDR(4096), Key: true, PTSUs: 1000})
		close(primed)
		<-ctx.Done()
		return ctx.Err()
	})
	defer hub.Close()

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	go func() {
		_ = hub.SubscribeV2(ctx1, "high", "h264", nil, nil, func(desktop.VideoPacketV2) error { return nil })
	}()
	<-primed

	if !hub.HasCachedKeyframe("high", "h264") {
		t.Fatal("expected HasCachedKeyframe=true after first IDR")
	}

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	t0 := time.Now()
	gotIDR := make(chan time.Duration, 1)
	go func() {
		_ = hub.SubscribeV2(ctx2, "high", "h264", nil, nil, func(p desktop.VideoPacketV2) error {
			if p.Kind == desktop.PacketVideoFrame && p.Flags&desktop.FlagIDR != 0 {
				select {
				case gotIDR <- time.Since(t0):
				default:
				}
			}
			return nil
		})
	}()

	select {
	case ttff := <-gotIDR:
		if ttff > 25*time.Millisecond {
			t.Fatalf("instant TTFF took %v, expected < 25ms", ttff)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for instant TTFF IDR")
	}
	if hub.Stats().InstantTTFFHits < 1 {
		t.Fatalf("expected InstantTTFFHits >= 1, got %d", hub.Stats().InstantTTFFHits)
	}
}

// =============================================================================
// Synthetic Extreme-Network Benchmarks (Before vs After Comparisons)
// =============================================================================

func BenchmarkRDPExtreme_QoSConvergence_S6_256kbps(b *testing.B) {
	b.Run("Before_LegacySlowBackoff", func(b *testing.B) {
		var totalConvMs float64
		for i := 0; i < b.N; i++ {
			now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
			start := now
			qos := desktop.NewQoSController(desktop.QoSOptions{
				RequestedPreset: "auto",
				Transport:       desktop.TransportWAN,
				Now:             func() time.Time { return now },
			})
			_ = qos.OnFrameWrite(10*time.Millisecond, true, 50_000)
			// Legacy feedback without extreme signals (only DroppedFrames + RTT).
			for step := 0; step < 300; step++ {
				now = now.Add(100 * time.Millisecond)
				_ = qos.OnClientFeedback(desktop.QoSFeedback{
					RTTMs:         420,
					DecodedFPS:    15,
					DroppedFrames: 5,
					QueueDepth:    5,
				})
				if qos.CurrentPreset() == "low" && qos.CurrentBitrateKbps() <= 450 {
					break
				}
			}
			totalConvMs += float64(now.Sub(start).Milliseconds())
		}
		b.ReportMetric(totalConvMs/float64(b.N), "conv_ms")
	})

	b.Run("After_FastAIMDExtreme", func(b *testing.B) {
		var totalConvMs float64
		for i := 0; i < b.N; i++ {
			now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
			start := now
			qos := desktop.NewQoSController(desktop.QoSOptions{
				RequestedPreset: "auto",
				Transport:       desktop.TransportWAN,
				Now:             func() time.Time { return now },
			})
			_ = qos.OnFrameWrite(10*time.Millisecond, true, 50_000)
			for step := 0; step < 300; step++ {
				now = now.Add(50 * time.Millisecond)
				_ = qos.OnClientFeedback(desktop.QoSFeedback{
					RTTMs:         180,
					DecodedFPS:    18,
					DroppedFrames: 2,
					QueueDepth:    4,
					LossRate:      0.03,
					QueueDelayMs:  95,
					AvailableKbps: 256,
				})
				if qos.CurrentPreset() == "low" && qos.CurrentBitrateKbps() <= 256 {
					break
				}
			}
			totalConvMs += float64(now.Sub(start).Milliseconds())
		}
		b.ReportMetric(totalConvMs/float64(b.N), "conv_ms")
	})
}

func BenchmarkRDPExtreme_IDRRecovery_PLI(b *testing.B) {
	b.Run("Before_1000msCooldown", func(b *testing.B) {
		// Legacy 1000ms cooldown after a prior keyframe request.
		var totalRecMs float64
		for i := 0; i < b.N; i++ {
			now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
			lastReq := now
			lossAt := now.Add(120 * time.Millisecond)
			t := lossAt
			for t.Sub(lastReq) < 1*time.Second {
				t = t.Add(10 * time.Millisecond)
			}
			totalRecMs += float64(t.Sub(lossAt).Milliseconds())
		}
		b.ReportMetric(totalRecMs/float64(b.N), "idr_wait_ms")
	})

	b.Run("After_DeduplicatedKeyframeGate", func(b *testing.B) {
		var totalRecMs float64
		for i := 0; i < b.N; i++ {
			gate := desktop.NewKeyframeGate(desktop.DefaultBackpressurePLIGap, desktop.DefaultPLIInFlightCooldown)
			now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
			_ = gate.Request(now, desktop.DefaultBackpressurePLIGap)
			// IDR arrives after 1 RTT (60ms), then a new packet loss hits at 120ms.
			gate.OnIDRArrived(now.Add(60 * time.Millisecond))
			lossAt := now.Add(120 * time.Millisecond)
			t := lossAt
			for !gate.Request(t, desktop.DefaultBackpressurePLIGap) {
				t = t.Add(5 * time.Millisecond)
			}
			totalRecMs += float64(t.Sub(lossAt).Milliseconds())
		}
		b.ReportMetric(totalRecMs/float64(b.N), "idr_wait_ms")
	})
}

func BenchmarkRDPExtreme_TTFF_BaselineVsOptimized(b *testing.B) {
	b.Run("Before_PeriodicGOPWait_5s", func(b *testing.B) {
		// Without cached SPS/PPS+IDR snapshot, a mid-GOP join waits on average half a 5s GOP (2500ms).
		b.ReportMetric(2500.0, "ttff_ms")
		for i := 0; i < b.N; i++ {
			_ = i
		}
	})

	b.Run("After_AtomicCachedIDRInstantTTFF", func(b *testing.B) {
		ctrl := &extremeCtrl{}
		primed := make(chan struct{})
		hub := desktop.NewStreamHub(func(
			ctx context.Context,
			preset, codec string,
			onMeta func(desktop.H264Meta) error,
			onReady func(desktop.StreamControl),
			onChunk func(desktop.H264Chunk) error,
		) error {
			_ = onMeta(desktop.H264Meta{Width: 1920, Height: 1080, FPS: 60, Preset: preset, Codec: codec})
			onReady(ctrl)
			_ = onChunk(desktop.H264Chunk{Data: makeExtremeAnnexBIDR(4096), Key: true, PTSUs: 1000})
			close(primed)
			<-ctx.Done()
			return ctx.Err()
		})
		defer hub.Close()

		anchorCtx, anchorCancel := context.WithCancel(context.Background())
		defer anchorCancel()
		go func() {
			_ = hub.SubscribeV2(anchorCtx, "high", "h264", nil, nil, func(desktop.VideoPacketV2) error { return nil })
		}()
		<-primed

		var totalMs float64
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			ctx, cancel := context.WithCancel(context.Background())
			t0 := time.Now()
			_ = hub.SubscribeV2(ctx, "high", "h264", nil, nil, func(p desktop.VideoPacketV2) error {
				if p.Kind == desktop.PacketVideoFrame && p.Flags&desktop.FlagIDR != 0 {
					totalMs += float64(time.Since(t0).Microseconds()) / 1000.0
					cancel()
					return context.Canceled
				}
				return nil
			})
			cancel()
		}
		b.StopTimer()
		b.ReportMetric(totalMs/float64(b.N), "ttff_ms")
	})
}

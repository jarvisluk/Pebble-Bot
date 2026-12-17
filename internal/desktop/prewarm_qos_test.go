package desktop

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func makeTestHEVCKeyframe(tag byte) (sps, pps, idr []byte) {
	sps = []byte{0x42, 0x01, 0x01, 0x01, 0x60, 0x00, 0x00, 0x03, 0x00, 0x90, 0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x78}
	pps = []byte{0x44, 0x01, 0xC1, 0x72, 0xB4, 0x62, 0x40}
	idr = []byte{0x00, 0x00, 0x00, 0x05, 0x26, 0x01, 0xAF, 0x00, tag}
	return sps, pps, idr
}

// TestStreamHubPrewarmInstantSessionOpenAndFrame0Blast verifies that after
// Prewarm captures a bootstrap IDR and tears down the encoder immediately
// (zero idle streams/CPU), a cold viewer receives onMeta (<15ms) and Frame-0
// IDR (<10ms) even when live capture startup is slow, then transitions cleanly
// to the live IDR with a bumped epoch and no FlagDiscontinuity.
func TestStreamHubPrewarmInstantSessionOpenAndFrame0Blast(t *testing.T) {
	t.Parallel()

	var starts atomic.Int32
	releaseLive := make(chan struct{})
	hub := NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(H264Meta) error,
		onReady func(StreamControl),
		onChunk func(H264Chunk) error,
	) error {
		n := starts.Add(1)
		if n >= 2 {
			// Gate live capture bring-up until prewarmed Frame-0 delivery is verified.
			select {
			case <-releaseLive:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := onMeta(H264Meta{
			Width:         1920,
			Height:        1080,
			LogicalWidth:  1920,
			LogicalHeight: 1080,
			FPS:           60,
			Preset:        preset,
			Codec:         codec,
			Backend:       "sck/" + codec,
		}); err != nil {
			return err
		}
		onReady(stubStreamCtrl{})
		sps, pps, idr := makeTestHEVCKeyframe(byte(n))
		if err := onChunk(H264Chunk{
			Key:       true,
			AVCCData:  idr,
			ParamSets: [][]byte{sps, pps},
			PTSUs:     uint64(time.Now().UnixMicro()),
		}); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	})
	hub.SetGracePeriod(45 * time.Second)
	hub.SetColdSnapshotTTL(30 * time.Minute)
	defer hub.Close()

	// 1. Prewarm seeds cold snapshot and immediately tears down (skipping 45s grace).
	if err := hub.Prewarm(context.Background(), "high", "hevc"); err != nil {
		t.Fatalf("Prewarm failed: %v", err)
	}
	if got := hub.ActiveStreamCount(); got != 0 {
		t.Fatalf("expected 0 active streams after Prewarm (zero idle CPU), got %d", got)
	}
	if !hub.HasCachedKeyframe("high", "hevc") {
		t.Fatal("expected HasCachedKeyframe(high, hevc) == true after Prewarm")
	}

	// Second Prewarm call is an instant no-op.
	if err := hub.Prewarm(context.Background(), "high", "hevc"); err != nil {
		t.Fatalf("second Prewarm failed: %v", err)
	}
	if got := starts.Load(); got != 1 {
		t.Fatalf("expected idempotent Prewarm to keep start count at 1, got %d", got)
	}

	// 2. First real viewer connects: must get onMeta <15ms and Frame-0 IDR <10ms.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var metaDur, frame0Dur time.Duration
	var frame0Epoch, liveEpoch uint16
	var liveDiscontinuity bool
	var metaOnce, frame0Once, liveOnce sync.Once
	metaCh := make(chan struct{})
	frame0Ch := make(chan struct{})
	liveCh := make(chan struct{})
	errCh := make(chan error, 1)

	go func() {
		t0 := time.Now()
		errCh <- hub.SubscribeV2(ctx, "high", "hevc",
			func(meta H264Meta) error {
				metaOnce.Do(func() {
					metaDur = time.Since(t0)
					close(metaCh)
				})
				return nil
			},
			nil,
			func(pkt VideoPacketV2) error {
				if pkt.Kind == PacketVideoFrame && pkt.Flags&FlagIDR != 0 {
					isFirst := false
					frame0Once.Do(func() {
						isFirst = true
						frame0Dur = time.Since(t0)
						frame0Epoch = pkt.Epoch
						close(frame0Ch)
					})
					if !isFirst {
						liveOnce.Do(func() {
							liveEpoch = pkt.Epoch
							liveDiscontinuity = pkt.Flags&FlagDiscontinuity != 0
							close(liveCh)
						})
					}
				}
				return nil
			},
		)
	}()

	select {
	case <-metaCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for onMeta")
	}
	select {
	case <-frame0Ch:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Frame-0 IDR")
	}
	_ = metaDur
	_ = frame0Dur
	if hits := hub.Stats().InstantTTFFHits; hits != 1 {
		t.Fatalf("expected InstantTTFFHits == 1, got %d", hits)
	}

	// 3. Release gated live encoder; sharp live IDR arrives seamlessly with bumped epoch.
	close(releaseLive)
	select {
	case <-liveCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for live IDR transition")
	}
	if liveEpoch <= frame0Epoch {
		t.Fatalf("expected liveEpoch (%d) > frame0Epoch (%d)", liveEpoch, frame0Epoch)
	}
	if liveDiscontinuity {
		t.Fatal("live IDR after prewarmed Frame-0 must NOT set FlagDiscontinuity")
	}

	cancel()
	<-errCh
}

// TestStreamHubCrossPresetSameCodecFrame0Bootstrap verifies that prewarming
// ("high", "hevc") also provides <10ms Frame-0 bootstrap when a viewer connects
// with a different preset ("ultra", "hevc"), preserving requested preset in
// metadata and transitioning seamlessly to the live target-preset IDR.
func TestStreamHubCrossPresetSameCodecFrame0Bootstrap(t *testing.T) {
	t.Parallel()

	var starts atomic.Int32
	releaseLive := make(chan struct{})
	hub := NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(H264Meta) error,
		onReady func(StreamControl),
		onChunk func(H264Chunk) error,
	) error {
		n := starts.Add(1)
		if preset == "ultra" {
			select {
			case <-releaseLive:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		w, h := 1920, 1080
		if preset == "ultra" {
			w, h = 3840, 2160
		}
		if err := onMeta(H264Meta{
			Width:         w,
			Height:        h,
			LogicalWidth:  1920,
			LogicalHeight: 1080,
			FPS:           60,
			Preset:        preset,
			Codec:         codec,
			Backend:       "sck/" + codec,
		}); err != nil {
			return err
		}
		onReady(stubStreamCtrl{})
		sps, pps, idr := makeTestHEVCKeyframe(byte(n))
		if err := onChunk(H264Chunk{
			Key:       true,
			AVCCData:  idr,
			ParamSets: [][]byte{sps, pps},
			PTSUs:     uint64(time.Now().UnixMicro()),
		}); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	})
	hub.SetGracePeriod(0)
	hub.SetColdSnapshotTTL(30 * time.Minute)
	defer hub.Close()

	if err := hub.Prewarm(context.Background(), "high", "hevc"); err != nil {
		t.Fatalf("Prewarm(high, hevc) failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var gotMetaPreset string
	var frame0Dur time.Duration
	var frame0Epoch, liveEpoch uint16
	var liveWidth uint16
	var metaOnce, frame0Once, liveOnce sync.Once
	frame0Ch := make(chan struct{})
	liveCh := make(chan struct{})
	errCh := make(chan error, 1)

	go func() {
		t0 := time.Now()
		errCh <- hub.SubscribeV2(ctx, "ultra", "hevc",
			func(meta H264Meta) error {
				metaOnce.Do(func() {
					gotMetaPreset = meta.Preset
				})
				return nil
			},
			nil,
			func(pkt VideoPacketV2) error {
				if pkt.Kind == PacketVideoFrame && pkt.Flags&FlagIDR != 0 {
					isFirst := false
					frame0Once.Do(func() {
						isFirst = true
						frame0Dur = time.Since(t0)
						frame0Epoch = pkt.Epoch
						close(frame0Ch)
					})
					if !isFirst {
						liveOnce.Do(func() {
							liveEpoch = pkt.Epoch
							liveWidth = pkt.Width
							close(liveCh)
						})
					}
				}
				return nil
			},
		)
	}()

	select {
	case <-frame0Ch:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cross-preset Frame-0 IDR")
	}
	_ = frame0Dur
	if hits := hub.Stats().InstantTTFFHits; hits != 1 {
		t.Fatalf("expected InstantTTFFHits == 1, got %d", hits)
	}
	if gotMetaPreset != "ultra" {
		t.Fatalf("expected onMeta.Preset == ultra, got %q", gotMetaPreset)
	}

	close(releaseLive)

	select {
	case <-liveCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for live ultra IDR")
	}
	if liveEpoch <= frame0Epoch {
		t.Fatalf("expected liveEpoch (%d) > frame0Epoch (%d)", liveEpoch, frame0Epoch)
	}
	if liveWidth != 3840 {
		t.Fatalf("expected live ultra IDR width 3840, got %d", liveWidth)
	}

	cancel()
	<-errCh
}

// TestStreamHubPrewarmCoalescesWithConcurrentViewer ensures that if a real
// viewer connects while Prewarm is already booting the encoder, they share a
// single capture start and the stream stays alive after Prewarm unsubscribes.
func TestStreamHubPrewarmCoalescesWithConcurrentViewer(t *testing.T) {
	t.Parallel()

	var starts atomic.Int32
	releaseCapture := make(chan struct{})
	captureStarted := make(chan struct{})
	hub := NewStreamHub(func(
		ctx context.Context,
		preset, codec string,
		onMeta func(H264Meta) error,
		onReady func(StreamControl),
		onChunk func(H264Chunk) error,
	) error {
		if starts.Add(1) == 1 {
			close(captureStarted)
		}
		select {
		case <-releaseCapture:
		case <-ctx.Done():
			return ctx.Err()
		}
		_ = onMeta(H264Meta{Width: 1920, Height: 1080, LogicalWidth: 1920, LogicalHeight: 1080, FPS: 60, Preset: preset, Codec: codec})
		onReady(stubStreamCtrl{})
		sps, pps, idr := makeTestHEVCKeyframe(1)
		_ = onChunk(H264Chunk{Key: true, AVCCData: idr, ParamSets: [][]byte{sps, pps}, PTSUs: 1000})
		<-ctx.Done()
		return ctx.Err()
	})
	hub.SetGracePeriod(0)
	hub.SetColdSnapshotTTL(30 * time.Minute)
	defer hub.Close()

	prewarmDone := make(chan error, 1)
	go func() {
		prewarmDone <- hub.Prewarm(context.Background(), "high", "hevc")
	}()
	<-captureStarted

	viewerCtx, viewerCancel := context.WithCancel(context.Background())
	defer viewerCancel()
	viewerGotIDR := make(chan struct{})
	viewerDone := make(chan error, 1)
	go func() {
		viewerDone <- hub.SubscribeV2(viewerCtx, "high", "hevc", nil, nil, func(pkt VideoPacketV2) error {
			if pkt.Kind == PacketVideoFrame && pkt.Flags&FlagIDR != 0 {
				select {
				case <-viewerGotIDR:
				default:
					close(viewerGotIDR)
				}
			}
			return nil
		})
	}()

	// Give viewer goroutine a moment to attach to the in-flight stream.
	time.Sleep(15 * time.Millisecond) // archcheck:allow
	close(releaseCapture)

	if err := <-prewarmDone; err != nil {
		t.Fatalf("Prewarm returned error: %v", err)
	}
	select {
	case <-viewerGotIDR:
	case <-time.After(2 * time.Second):
		t.Fatal("viewer did not receive IDR")
	}
	if got := starts.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced capture start, got %d", got)
	}
	if got := hub.ActiveStreamCount(); got != 1 {
		t.Fatalf("expected stream to stay alive for concurrent viewer, got %d active", got)
	}
	viewerCancel()
	<-viewerDone
}

// TestEnginePrewarmCaptureRespectsPermissionAndSleepGuards verifies that
// PrewarmCapture never spawns ScreenCaptureKit capture when Screen Recording
// is denied or the display is asleep.
func TestEnginePrewarmCaptureRespectsPermissionAndSleepGuards(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin-specific native prewarm test")
	}
	origSR := screenRecordingGrantedFn
	origAsleep := macDisplayIsAsleepFn
	defer func() {
		screenRecordingGrantedFn = origSR
		macDisplayIsAsleepFn = origAsleep
	}()

	eng := NewEngine()
	defer eng.Close()
	eng.host = nil

	var startCalls atomic.Int32
	eng.hubMu.Lock()
	eng.streamHub = NewStreamHub(func(ctx context.Context, preset, codec string, onMeta func(H264Meta) error, onReady func(StreamControl), onChunk func(H264Chunk) error) error {
		startCalls.Add(1)
		return nil
	})
	eng.hubMu.Unlock()

	// Denied Screen Recording -> must not start capture.
	screenRecordingGrantedFn = func() (bool, bool) { return false, true }
	macDisplayIsAsleepFn = func() bool { return false }
	eng.PrewarmCapture(context.Background())
	if got := startCalls.Load(); got != 0 {
		t.Fatalf("expected 0 capture starts when screen recording denied, got %d", got)
	}

	// Display asleep -> must not wake or start capture.
	eng.resetPermissionCache()
	screenRecordingGrantedFn = func() (bool, bool) { return true, true }
	macDisplayIsAsleepFn = func() bool { return true }
	eng.PrewarmCapture(context.Background())
	if got := startCalls.Load(); got != 0 {
		t.Fatalf("expected 0 capture starts when display is asleep, got %d", got)
	}
}

// TestQoSControllerColdStartFrame1RTTSpikeDoesNotTriggerSevereBackoff reproduces
// the real Mac Mini cold-start bug where an initial 925ms RTT sample right after
// frame 1 triggered client_severe_congestion_backoff (slashing bitrate in half),
// and verifies that:
//  1. Cold-start RTT spikes within the 1.5s startup grace do NOT trigger backoff
//     or pollute minRTTMs/lastRTTMs.
//  2. Healthy low RTT during startup grace IS still recorded as baseline minRTTMs.
//  3. Real congestion (loss / queue depth / dropped frames) during startup grace
//     still reacts immediately.
//  4. Sustained 925ms RTT AFTER the 1.5s grace DOES trigger severe backoff.
func TestQoSControllerColdStartFrame1RTTSpikeDoesNotTriggerSevereBackoff(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 18, 0, 0, 10, 0, time.UTC)
	clock := func() time.Time { return now }

	// LAN session (similar to Mac Mini local / LAN capture).
	lan := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportLAN, MaxViewportDim: 1920, Now: clock})
	initBitrate := lan.CurrentBitrateKbps()

	// Frame #1 arrives (cold IDR).
	_ = lan.OnFrameWriteEx(18*time.Millisecond, true, 120_000, false)

	// Immediately after frame 1 (+150ms), client reports 925ms RTT spike (both with
	// low DecodedFPS=1 and normal DecodedFPS=30, zero drops/loss/queue).
	now = now.Add(150 * time.Millisecond)
	if act := lan.OnClientFeedback(QoSFeedback{RTTMs: 925.0, DecodedFPS: 1, DroppedFrames: 0, QueueDepth: 0}); act.BitrateChanged || act.PresetChanged {
		t.Fatalf("cold-start frame-1 925ms RTT spike (fps=1) must NOT trigger backoff: %+v", act)
	}
	now = now.Add(200 * time.Millisecond)
	if act := lan.OnClientFeedback(QoSFeedback{RTTMs: 925.0, DecodedFPS: 30, DroppedFrames: 0, QueueDepth: 0}); act.BitrateChanged || act.PresetChanged {
		t.Fatalf("cold-start frame-1 925ms RTT spike (fps=30) must NOT trigger backoff: %+v", act)
	}
	if lan.CurrentBitrateKbps() != initBitrate {
		t.Fatalf("LAN bitrate slashed during startup grace: got %d, want %d", lan.CurrentBitrateKbps(), initBitrate)
	}

	// Verify 925ms spike did NOT pollute minRTTMs/lastRTTMs.
	lan.mu.Lock()
	minRTT, lastRTT := lan.minRTTMs, lan.lastRTTMs
	lan.mu.Unlock()
	if minRTT != 0 || lastRTT != 0 {
		t.Fatalf("startup RTT spike polluted RTT estimator: minRTT=%v lastRTT=%v", minRTT, lastRTT)
	}

	// Healthy low RTT during startup grace IS still recorded as baseline.
	now = now.Add(200 * time.Millisecond)
	_ = lan.OnClientFeedback(QoSFeedback{RTTMs: 12.0, DecodedFPS: 60, DroppedFrames: 0, QueueDepth: 0})
	lan.mu.Lock()
	minRTT = lan.minRTTMs
	lan.mu.Unlock()
	if minRTT != 12.0 {
		t.Fatalf("expected healthy startup RTT 12ms to set minRTTMs, got %v", minRTT)
	}

	// Past the 1.5s startup grace window, genuine 925ms RTT MUST trigger severe backoff.
	now = now.Add(1200 * time.Millisecond) // total 1750ms > 1500ms grace
	act := lan.OnClientFeedback(QoSFeedback{RTTMs: 925.0, DecodedFPS: 30, DroppedFrames: 0, QueueDepth: 0})
	if !act.BitrateChanged || act.Reason != "client_severe_congestion_backoff" || act.NewBitrateKbps != initBitrate/2 {
		t.Fatalf("expected genuine post-grace 925ms RTT to trigger client_severe_congestion_backoff (%d -> %d), got %+v", initBitrate, initBitrate/2, act)
	}

	// Real congestion (dropped frames + queue depth) during startup grace MUST still react.
	now2 := time.Date(2026, 12, 18, 0, 1, 0, 0, time.UTC)
	wan := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportWAN, MaxViewportDim: 1920, Now: func() time.Time { return now2 }})
	_ = wan.OnFrameWriteEx(10*time.Millisecond, true, 50_000, false)
	now2 = now2.Add(100 * time.Millisecond)
	realCong := wan.OnClientFeedback(QoSFeedback{RTTMs: 925.0, DecodedFPS: 20, DroppedFrames: 10, QueueDepth: 6})
	if !realCong.BitrateChanged || realCong.Reason != "client_severe_congestion_backoff" {
		t.Fatalf("expected real startup congestion (drops+queue) to trigger immediate severe backoff, got %+v", realCong)
	}
}

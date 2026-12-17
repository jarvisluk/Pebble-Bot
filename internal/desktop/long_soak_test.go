package desktop

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

type mockWakerStream struct {
	wakes       atomic.Int64
	lastWakeAt  atomic.Int64
	forceKey    atomic.Int64
	bitrateKbps atomic.Int64
}

func newMockWakerStream() *mockWakerStream {
	return &mockWakerStream{}
}

func (m *mockWakerStream) WakeCapture() {
	m.wakes.Add(1)
	m.lastWakeAt.Store(time.Now().UnixNano())
}

func (m *mockWakerStream) ForceKeyframe() {
	m.forceKey.Add(1)
}

func (m *mockWakerStream) SetBitrate(kbps int) {
	m.bitrateKbps.Store(int64(kbps))
}

func TestLongSoak_MinRTTWindowAgesOutLuckyOutlier(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	q := NewQoSController(QoSOptions{
		RequestedPreset: "auto",
		Transport:       TransportLAN,
		Now:             func() time.Time { return now },
	})

	// t=0: lucky 0.2ms loopback/NIC outlier.
	q.OnClientFeedback(QoSFeedback{RTTMs: 0.2, DecodedFPS: 60})
	if got := q.MinRTTMs(); got != 0.2 {
		t.Fatalf("expected initial minRTT 0.2ms, got %.2fms", got)
	}

	// Normal 3.0ms LAN RTT across 2 bucket rotations (65s total).
	for sec := 1; sec <= 65; sec++ {
		now = now.Add(time.Second)
		q.OnClientFeedback(QoSFeedback{RTTMs: 3.0, DecodedFPS: 60})
	}
	if got := q.MinRTTMs(); got < 2.9 || got > 3.1 {
		t.Fatalf("expected lucky 0.2ms outlier to age out to ~3.0ms, got %.2fms", got)
	}

	// Verify a brief 120ms spike right across a single 30s bucket rotation does NOT
	// erase the 3.0ms baseline held in the previous bucket.
	now = now.Add(31 * time.Second)
	q.OnClientFeedback(QoSFeedback{RTTMs: 120.0, DecodedFPS: 60})
	if got := q.MinRTTMs(); got < 2.9 || got > 3.1 {
		t.Fatalf("expected previous bucket to preserve ~3.0ms baseline during spike, got %.2fms", got)
	}
}

func TestLongSoak_ExtremeQoSLANRecoveryAndPreviewExit(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	// Case 1: Low-ceiling preset ("preview", ceiling 1000 kbps) must exit extremeActive
	// once it recovers to its preset ceiling with clean feedback.
	qPrev := NewQoSController(QoSOptions{
		RequestedPreset:    "preview",
		Transport:          TransportLAN,
		ExtremeNetworkMode: true,
		Now:                func() time.Time { return now },
	})
	// Trigger extreme congestion after startup grace.
	now = now.Add(2 * time.Second)
	qPrev.OnClientFeedback(QoSFeedback{RTTMs: 250, LossRate: 0.25, QueueDelayMs: 300, DecodedFPS: 10})
	if !qPrev.IsExtremeMode() {
		t.Fatalf("expected preview QoS to enter extreme mode on severe loss/queue delay")
	}
	// Feed clean LAN feedback for 30s.
	for i := 0; i < 15; i++ {
		now = now.Add(2 * time.Second)
		qPrev.OnFrameWrite(2*time.Millisecond, false, 10_000)
		qPrev.OnClientFeedback(QoSFeedback{RTTMs: 4.0, LossRate: 0, QueueDelayMs: 2.0, DecodedFPS: 30})
	}
	if qPrev.IsExtremeMode() {
		t.Fatalf("expected preview QoS to exit extreme mode at ceiling, still extreme (bitrate=%d)", qPrev.CurrentBitrateKbps())
	}

	// Case 2: LAN auto preset recovers faster (+35% ramp) from extreme mode.
	qLAN := NewQoSController(QoSOptions{
		RequestedPreset:    "auto",
		Transport:          TransportLAN,
		ExtremeNetworkMode: true,
		Now:                func() time.Time { return now },
	})
	now = now.Add(2 * time.Second)
	qLAN.OnClientFeedback(QoSFeedback{RTTMs: 250, LossRate: 0.25, QueueDelayMs: 300, DecodedFPS: 10})
	if !qLAN.IsExtremeMode() {
		t.Fatalf("expected LAN auto QoS to enter extreme mode")
	}
	exitedAt := -1
	for sec := 2; sec <= 30; sec += 2 {
		now = now.Add(2 * time.Second)
		qLAN.OnFrameWrite(2*time.Millisecond, false, 20_000)
		qLAN.OnClientFeedback(QoSFeedback{RTTMs: 3.0, LossRate: 0, QueueDelayMs: 1.0, DecodedFPS: 60})
		if !qLAN.IsExtremeMode() && exitedAt < 0 {
			exitedAt = sec
		}
	}
	if exitedAt < 0 || exitedAt > 18 {
		t.Fatalf("expected LAN QoS to exit extreme mode within 18s, exitedAt=%ds (bitrate=%d)", exitedAt, qLAN.CurrentBitrateKbps())
	}
}

func TestLongSoak_HIDWakeDebounceAndInstantIdleExit(t *testing.T) {
	hub := NewStreamHub(nil)
	mock := newMockWakerStream()
	hub.mu.Lock()
	hub.streams[streamHubKey{codec: "h264", preset: "high"}] = &sharedVideoStream{
		key:  streamHubKey{codec: "h264", preset: "high"},
		ctrl: mock,
	}
	hub.mu.Unlock()

	t0 := time.Now()
	hub.NotifyInputActivity()
	wakeLatency := time.Since(t0)
	if mock.wakes.Load() != 1 {
		t.Fatalf("expected immediate first wake, got %d", mock.wakes.Load())
	}
	if wakeLatency >= 16*time.Millisecond {
		t.Fatalf("expected wake latency < 16ms, got %v", wakeLatency)
	}

	// Burst of 60 rapid HID events within <1ms must be debounced to 0 additional wakes.
	for i := 0; i < 60; i++ {
		hub.NotifyInputActivity()
	}
	if mock.wakes.Load() != 1 {
		t.Fatalf("expected 16ms debounce to suppress rapid burst, got %d wakes", mock.wakes.Load())
	}
	stats := hub.Stats()
	if stats.InputWakes != 1 {
		t.Fatalf("expected Stats().InputWakes == 1, got %d", stats.InputWakes)
	}

	// Also verify QoSController.OnInputActivity exits idle cleanly.
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	q := NewQoSController(QoSOptions{
		RequestedPreset: "auto",
		Transport:       TransportLAN,
		Now:             func() time.Time { return now },
	})
	q.OnFrameWrite(3*time.Millisecond, false, 20_000)
	now = now.Add(6 * time.Second)
	// Simulate HID wake before next frame write.
	action := q.OnInputActivity()
	if action.Reason != "hid_input_wake" || !action.IdleResume {
		t.Fatalf("expected hid_input_wake action with IdleResume=true, got %+v", action)
	}
	// Feedback arriving right after wake must not trigger false backoff during grace window.
	fbAct := q.OnClientFeedback(QoSFeedback{RTTMs: 12, DecodedFPS: 20, QueueDepth: 2})
	if fbAct.BitrateChanged || fbAct.PresetChanged {
		t.Fatalf("unexpected QoS backoff right after HID wake: %+v", fbAct)
	}
}

func TestLongSoak_10MinuteSustained60FPS_QoSAndMemoryStability(t *testing.T) {
	const (
		totalMinutes  = 10
		fps           = 60
		totalFrames   = totalMinutes * 60 * fps // 36,000 frames
		frameInterval = time.Second / fps
	)

	// Force GC and record baseline goroutines.
	runtime.GC()
	baseGoroutines := runtime.NumGoroutine()

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	qos := NewQoSController(QoSOptions{
		RequestedPreset: "auto",
		Transport:       TransportLAN,
		Now:             func() time.Time { return now },
	})
	initialLANBitrate := qos.CurrentBitrateKbps()
	if initialLANBitrate < 16000 {
		t.Fatalf("expected LAN initial auto bitrate >= 16000 kbps, got %d", initialLANBitrate)
	}

	// Real subQueue exercised across all 36,000 frames + periodic stall bursts.
	sq := newSubQueueWithLimits(6, 0)
	hub := NewStreamHub(nil)
	mock := newMockWakerStream()
	hub.mu.Lock()
	hub.streams[streamHubKey{codec: "h264", preset: "high"}] = &sharedVideoStream{
		key:  streamHubKey{codec: "h264", preset: "high"},
		ctrl: mock,
	}
	hub.mu.Unlock()

	// Pre-allocate reusable frame payloads to mirror steady-state encoder buffers.
	keyPayload := make([]byte, 48<<10)
	deltaPayload := make([]byte, 12<<10)
	for i := range keyPayload {
		keyPayload[i] = byte(i)
	}
	for i := range deltaPayload {
		deltaPayload[i] = byte(i ^ 0x5a)
	}

	var (
		deliveredFrames  int
		orphanPFrames    int
		needKeyTracked   = true
		idleWakeCount    int
		maxWakeLatencyNs int64
		spikeMinutes     = map[int]bool{2: true, 5: true, 8: true}
		spikeRecoverySec = make(map[int]float64)
		inSpike          bool
		activeSpikeMin   int
		spikeEndedAt     time.Time
		min1HeapAlloc    uint64
		min10HeapAlloc   uint64
	)

	// Inject lucky 0.2ms RTT outlier at frame 0 to prove sliding minRTT ages it out.
	qos.OnClientFeedback(QoSFeedback{RTTMs: 0.2, DecodedFPS: 60})

	for frame := 0; frame < totalFrames; frame++ {
		now = now.Add(frameInterval)
		sec := frame / fps
		min := sec / 60
		secInMin := sec % 60
		isKey := frame%120 == 0 // 2-second GOP

		// 1. Periodic idle-to-motion burst: every 90s, simulate a 6s static pause
		// followed by immediate HID wake at the end of the pause.
		inIdlePause := (sec%90 >= 40 && sec%90 < 46) && !spikeMinutes[min]
		if inIdlePause {
			// During static screen idle, only 2fps heartbeats arrive.
			if frame%30 != 0 {
				continue
			}
		}
		if sec%90 == 46 && frame%fps == 0 && !spikeMinutes[min] {
			// Reset hub debounce timestamp so simulated time wake is measured cleanly.
			hub.lastInputWakeNs.Store(0)
			tWake := time.Now()
			hub.NotifyInputActivity()
			if d := time.Since(tWake).Nanoseconds(); d > maxWakeLatencyNs {
				maxWakeLatencyNs = d
			}
			qos.OnInputActivity()
			idleWakeCount++
		}

		// 2. Transient Wi-Fi roam / jitter spikes at minutes 2, 5, and 8 (4s duration).
		isSpikeWindow := spikeMinutes[min] && secInMin >= 0 && secInMin < 4
		if isSpikeWindow && !inSpike {
			inSpike = true
			activeSpikeMin = min
		} else if !isSpikeWindow && inSpike {
			inSpike = false
			spikeEndedAt = now
		}

		// 3. Push video packet through subQueue; every 45s inject a brief consumer
		// stall burst (10 frames back-to-back without popping) to verify zero orphan P-frames.
		stallBurst := (sec%45 == 20) && (frame%fps < 10)
		var flags uint8
		payload := deltaPayload
		if isKey {
			flags = FlagIDR
			payload = keyPayload
		} else if inIdlePause {
			flags = FlagIdleHeartbeat
		}
		pkt := VideoPacketV2{
			Kind:    PacketVideoFrame,
			Epoch:   1,
			Seq:     uint32(frame + 1),
			Codec:   CodecWireH264,
			Flags:   flags,
			Payload: payload,
		}
		needKey := sq.PushFrame(pkt)
		if needKey {
			needKeyTracked = true
			// Encoder responds with an IDR on the next frame.
			sq.PushFrame(VideoPacketV2{
				Kind:    PacketVideoFrame,
				Epoch:   1,
				Seq:     uint32(frame + 1),
				Codec:   CodecWireH264,
				Flags:   FlagIDR,
				Payload: keyPayload,
			})
		}

		if !stallBurst {
			for {
				p, ok := sq.Pop()
				if !ok {
					break
				}
				if p.Flags&FlagIDR != 0 {
					needKeyTracked = false
				} else if needKeyTracked {
					orphanPFrames++
				}
				deliveredFrames++
			}
		}

		// 4. Feed QoS write timing and 1Hz client feedback.
		if isSpikeWindow {
			qos.OnFrameWriteEx(220*time.Millisecond, isKey, len(pkt.Payload), false)
			if frame%fps == 0 {
				qos.OnClientFeedback(QoSFeedback{
					RTTMs:         140.0,
					DecodeMs:      14.0,
					DecodedFPS:    25.0,
					DroppedFrames: 6,
					QueueDepth:    5,
					QueueDelayMs:  60.0,
				})
			}
		} else {
			qos.OnFrameWriteEx(2*time.Millisecond, isKey, len(pkt.Payload), inIdlePause)
			if frame%fps == 0 {
				// Normal 3.0ms LAN RTT (higher than the 0.2ms lucky outlier at t=0).
				qos.OnClientFeedback(QoSFeedback{
					RTTMs:         3.0,
					DecodeMs:      3.5,
					DecodedFPS:    60.0,
					DroppedFrames: 0,
					QueueDepth:    0,
					QueueDelayMs:  1.0,
				})
			}
		}

		// Record recovery time after each spike.
		if activeSpikeMin > 0 && !inSpike {
			if _, recorded := spikeRecoverySec[activeSpikeMin]; !recorded {
				if qos.CurrentBitrateKbps() >= initialLANBitrate {
					spikeRecoverySec[activeSpikeMin] = now.Sub(spikeEndedAt).Seconds()
					activeSpikeMin = 0
				}
			}
		}

		// Capture HeapAlloc at end of minute 1 (warmup complete) for flat-heap check.
		if frame == 60*fps {
			runtime.GC()
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			min1HeapAlloc = ms.HeapAlloc
		}
	}

	// Drain any remaining queued frame cleanly.
	sq.Close()
	_, _ = sq.Pop()

	runtime.GC()
	var msEnd runtime.MemStats
	runtime.ReadMemStats(&msEnd)
	min10HeapAlloc = msEnd.HeapAlloc
	endGoroutines := runtime.NumGoroutine()
	goroutineDelta := endGoroutines - baseGoroutines

	var heapDeltaBytes int64
	if min10HeapAlloc >= min1HeapAlloc {
		heapDeltaBytes = int64(min10HeapAlloc - min1HeapAlloc)
	} else {
		heapDeltaBytes = -int64(min1HeapAlloc - min10HeapAlloc)
	}

	t.Logf("10-min soak (36,000 frames @ 60fps): delivered=%d orphanPFrames=%d idleWakes=%d maxWakeLatency=%v finalBitrate=%dkbps finalMinRTT=%.2fms goroutines=%d->%d(delta=%d) heapMin1=%dKB heapMin10=%dKB(delta=%dKB) spikeRecoverySec=%v",
		deliveredFrames, orphanPFrames, idleWakeCount, time.Duration(maxWakeLatencyNs),
		qos.CurrentBitrateKbps(), qos.MinRTTMs(),
		baseGoroutines, endGoroutines, goroutineDelta,
		min1HeapAlloc/1024, min10HeapAlloc/1024, heapDeltaBytes/1024,
		spikeRecoverySec,
	)

	// Assertions.
	if orphanPFrames != 0 {
		t.Fatalf("expected 0 orphan P-frames over 36,000 frames, got %d", orphanPFrames)
	}
	if idleWakeCount < 4 {
		t.Fatalf("expected >= 4 idle-to-motion HID wakes, got %d", idleWakeCount)
	}
	if time.Duration(maxWakeLatencyNs) >= 16*time.Millisecond {
		t.Fatalf("expected max HID wake latency < 16ms, got %v", time.Duration(maxWakeLatencyNs))
	}
	for _, m := range []int{2, 5, 8} {
		recSec, ok := spikeRecoverySec[m]
		if !ok {
			t.Fatalf("QoS failed to recover full LAN bitrate (%dkbps) after minute-%d spike (final=%dkbps)", initialLANBitrate, m, qos.CurrentBitrateKbps())
		}
		if recSec > 20.0 {
			t.Fatalf("minute-%d spike recovery too slow: %.1fs (want <= 20s)", m, recSec)
		}
	}
	if got := qos.MinRTTMs(); got < 2.9 || got > 3.1 {
		t.Fatalf("expected sliding minRTT to settle at ~3.0ms after 10 min, got %.2fms", got)
	}
	if qos.CurrentBitrateKbps() < initialLANBitrate {
		t.Fatalf("expected final bitrate >= %dkbps, got %dkbps", initialLANBitrate, qos.CurrentBitrateKbps())
	}
	if goroutineDelta > 2 {
		t.Fatalf("goroutine leak detected: baseline=%d end=%d delta=%d", baseGoroutines, endGoroutines, goroutineDelta)
	}
	if heapDeltaBytes > 2<<20 {
		t.Fatalf("heap grew unexpectedly between min 1 and min 10: delta=%d bytes (> 2 MiB)", heapDeltaBytes)
	}
}

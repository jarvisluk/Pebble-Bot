package desktop

import (
	"testing"
	"time"
)

func TestQoSControllerConservativeAutoDefaultsAndJitterTolerance(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	wan := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportWAN, Now: clock})
	tbLazyF(t, wan.CurrentPreset() != "high" || wan.CurrentBitrateKbps() != 8000, "WAN auto initial = (%s, %d), want (high, 8000)", func() []any { return []any{wan.CurrentPreset(), wan.CurrentBitrateKbps()} })
	if tc := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportTailcat, Now: clock}); tc.CurrentPreset() != "high" || tc.CurrentBitrateKbps() != 6500 {
		t.Fatalf("Tailcat auto initial = (%s, %d), want (high, 6500)", tc.CurrentPreset(), tc.CurrentBitrateKbps())
	}
	if act := wan.OnFrameWrite(350*time.Millisecond, true, 120_000); act.BitrateChanged || act.PresetChanged {
		t.Fatalf("Frame #1 slow IDR must not trigger backoff: %+v", act)
	}
	now = now.Add(33 * time.Millisecond)
	if act := wan.OnFrameWrite(8*time.Millisecond, false, 12_000); act.BitrateChanged || act.PresetChanged {
		t.Fatalf("healthy frame should not trigger change yet: %+v", act)
	}
	now = now.Add(33 * time.Millisecond)
	if act := wan.OnFrameWrite(200*time.Millisecond, false, 15_000); act.BitrateChanged || act.PresetChanged {
		t.Fatalf("single 200ms write jitter must NOT trigger backoff or preset drop: %+v", act)
	}
	tbLazyF(t, wan.CurrentPreset() != "high" || wan.CurrentBitrateKbps() != 8000, "state altered by single jitter: (%s, %d)", func() []any { return []any{wan.CurrentPreset(), wan.CurrentBitrateKbps()} })
}
func TestQoSControllerBitrateFirstBackoffThenPresetStepDown(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	qos := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportWAN, Now: clock})
	_ = qos.OnFrameWrite(10*time.Millisecond, true, 50_000)
	var last QoSAction
	for i := 0; i < 3; i++ {
		now = now.Add(50 * time.Millisecond)
		last = qos.OnFrameWrite(150*time.Millisecond, false, 20_000)
	}
	tbLazyF(t, !last.BitrateChanged || last.PresetChanged || last.NewBitrateKbps != 6000 || qos.CurrentPreset() != "high", "expected bitrate-first backoff to 6000 @ high, got act=%+v cur=(%s,%d)", func() []any { return []any{last, qos.CurrentPreset(), qos.CurrentBitrateKbps()} })
	now = now.Add(1600 * time.Millisecond)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 120, DecodedFPS: 20, DroppedFrames: 4})
	tbLazyF(t, !last.BitrateChanged || last.PresetChanged || qos.CurrentBitrateKbps() != 4500, "expected 2nd bitrate step to 4500, got act=%+v cur=%d", func() []any { return []any{last, qos.CurrentBitrateKbps()} })
	now = now.Add(1600 * time.Millisecond)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 180, DecodedFPS: 20, DroppedFrames: 5})
	tbLazyF(t, !last.BitrateChanged || last.PresetChanged || qos.CurrentBitrateKbps() != 3500, "expected backoff to high floor 3500, got act=%+v cur=%d", func() []any { return []any{last, qos.CurrentBitrateKbps()} })
	now = now.Add(2 * time.Second)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 380, DecodedFPS: 15, DroppedFrames: 5})
	tbFailIf(t, last.PresetChanged || qos.CurrentPreset() != "high", "preset stepped down too early before 4s floor hold: act=%+v", last)
	now = now.Add(2500 * time.Millisecond)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 380, DecodedFPS: 15, DroppedFrames: 5})
	tbLazyF(t, !last.PresetChanged || last.NewPreset != "medium" || qos.CurrentPreset() != "medium", "expected preset step-down to medium after >=4s at floor, got act=%+v cur=%s", func() []any { return []any{last, qos.CurrentPreset()} })
}
func TestQoSControllerLANRampUpToHighAndUltra(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	lanUnconstrained := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportLAN, MaxViewportDim: 0, Now: clock})
	tbLazyF(t, lanUnconstrained.CurrentPreset() != "high" || lanUnconstrained.CurrentBitrateKbps() != 16000, "LAN unconstrained auto initial = (%s, %d), want (high, 16000)", func() []any { return []any{lanUnconstrained.CurrentPreset(), lanUnconstrained.CurrentBitrateKbps()} })
	_ = lanUnconstrained.OnFrameWrite(5*time.Millisecond, true, 200_000)
	for i := 0; i < 6; i++ {
		now = now.Add(2100 * time.Millisecond)
		_ = lanUnconstrained.OnFrameWrite(3*time.Millisecond, false, 40_000)
	}
	tbLazyF(t, lanUnconstrained.CurrentPreset() != "ultra" || lanUnconstrained.CurrentBitrateKbps() != 50000, "LAN unconstrained should ramp to 50000 kbps @ ultra, got (%s, %d)", func() []any { return []any{lanUnconstrained.CurrentPreset(), lanUnconstrained.CurrentBitrateKbps()} })

	now2 := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	lan := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportLAN, MaxViewportDim: 2560, Now: func() time.Time { return now2 }})
	tbLazyF(t, lan.CurrentPreset() != "high" || lan.CurrentBitrateKbps() != 16000, "LAN 2560 auto initial = (%s, %d), want (high, 16000)", func() []any { return []any{lan.CurrentPreset(), lan.CurrentBitrateKbps()} })
	_ = lan.OnFrameWrite(5*time.Millisecond, true, 80_000)
	for i := 0; i < 4 && lan.CurrentPreset() != "ultra"; i++ {
		now2 = now2.Add(2100 * time.Millisecond)
		_ = lan.OnFrameWrite(4*time.Millisecond, false, 20_000)
	}
	if lan.CurrentPreset() != "ultra" || lan.CurrentBitrateKbps() < 25000 {
		t.Fatalf("expected LAN 2560 to step up to ultra, got (%s, %d)", lan.CurrentPreset(), lan.CurrentBitrateKbps())
	}

	lan1080 := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportLAN, MaxViewportDim: 1920, Now: clock})
	tbLazyF(t, lan1080.CurrentPreset() != "high" || lan1080.CurrentBitrateKbps() != 14000, "LAN 1080p auto initial = (%s, %d), want (high, 14000)", func() []any { return []any{lan1080.CurrentPreset(), lan1080.CurrentBitrateKbps()} })

	tcNow := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	tc := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportTailcat, Now: func() time.Time { return tcNow }})
	_ = tc.OnFrameWrite(10*time.Millisecond, true, 40_000)
	for i := 0; i < 12; i++ {
		tcNow = tcNow.Add(2100 * time.Millisecond)
		_ = tc.OnFrameWrite(10*time.Millisecond, false, 16_000)
	}
	tbLazyF(t, tc.CurrentBitrateKbps() > 25000, "Tailcat exceeded 25000 ceiling: (%s, %d)", func() []any { return []any{tc.CurrentPreset(), tc.CurrentBitrateKbps()} })
}
func TestQoSControllerCellularInitialAndSevereBackoff(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	cell := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportCellular, MaxViewportDim: 1080, Now: clock})
	tbLazyF(t, cell.CurrentPreset() != "high" || cell.CurrentBitrateKbps() != 5000, "Cellular 1080p auto initial = (%s, %d), want (high, 5000)", func() []any { return []any{cell.CurrentPreset(), cell.CurrentBitrateKbps()} })
	_ = cell.OnFrameWrite(15*time.Millisecond, true, 30_000)
	now = now.Add(100 * time.Millisecond)
	_ = cell.OnFrameWrite(12*time.Millisecond, false, 18_000)
	now = now.Add(2100 * time.Millisecond)
	rampAct := cell.OnClientFeedback(QoSFeedback{RTTMs: 110, DecodedFPS: 30, DroppedFrames: 0})
	tbFailIf(t, !rampAct.BitrateChanged || rampAct.NewBitrateKbps <= 5000, "expected cellular 110ms RTT to ramp up bitrate above 5000, got act=%+v", rampAct)
	now = now.Add(1 * time.Second)
	act := cell.OnClientFeedback(QoSFeedback{RTTMs: 650, DecodedFPS: 12, DroppedFrames: 0})
	tbFailIf(t, !act.BitrateChanged || act.NewBitrateKbps >= rampAct.NewBitrateKbps, "expected severe RTT >=500ms to halve cellular bitrate, got act=%+v", act)
	for i := 0; i < 12; i++ {
		now = now.Add(1200 * time.Millisecond)
		_ = cell.OnClientFeedback(QoSFeedback{RTTMs: 700, DecodedFPS: 10, DroppedFrames: 0})
	}
	tbLazyF(t, cell.CurrentPreset() != "low" || cell.CurrentBitrateKbps() > 1800, "expected sustained severe cellular RTT to step down to low, got (%s, %d)", func() []any { return []any{cell.CurrentPreset(), cell.CurrentBitrateKbps()} })
	for i := 0; i < 6; i++ {
		now = now.Add(900 * time.Millisecond)
		_ = cell.OnClientFeedback(QoSFeedback{RTTMs: 700, DecodedFPS: 10, DroppedFrames: 0})
	}
	tbLazyF(t, cell.CurrentBitrateKbps() != 300, "expected cellular low floor to reach 300 kbps under sustained severe RTT, got %d", func() []any { return []any{cell.CurrentBitrateKbps()} })
	if got := MinTransportClass(TransportLAN, TransportCellular); got != TransportCellular {
		t.Fatalf("MinTransportClass(lan, cellular) = %s, want cellular", got)
	}
	if got := MinTransportClass(TransportTailcat, TransportLAN); got != TransportTailcat {
		t.Fatalf("MinTransportClass(tailcat, lan) = %s, want tailcat", got)
	}
}
func TestQoSControllerNoIdleRampUpAndSoftResumeOnMotion(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	qos := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportCellular, MaxViewportDim: 1080, Now: clock})
	_ = qos.OnFrameWriteEx(10*time.Millisecond, true, 40_000, false)
	for i := 0; i < 10; i++ {
		now = now.Add(2100 * time.Millisecond)
		if act := qos.OnFrameWriteEx(2*time.Millisecond, false, 600, false); act.BitrateChanged || act.PresetChanged {
			t.Fatalf("tiny static skip frame must not ramp bitrate: %+v", act)
		}
		if act := qos.OnFrameWriteEx(2*time.Millisecond, false, 20_000, true); act.BitrateChanged || act.PresetChanged {
			t.Fatalf("idle heartbeat frame must not ramp bitrate: %+v", act)
		}
		if act := qos.OnClientFeedback(QoSFeedback{RTTMs: 45, DecodedFPS: 0, DroppedFrames: 0}); act.BitrateChanged || act.PresetChanged {
			t.Fatalf("stillness client feedback must not ramp bitrate: %+v", act)
		}
	}
	if qos.CurrentBitrateKbps() != 5000 || qos.CurrentPreset() != "high" {
		t.Fatalf("idle screen should keep initial (high, 5000), got (%s, %d)", qos.CurrentPreset(), qos.CurrentBitrateKbps())
	}
	for i := 0; i < 4; i++ {
		now = now.Add(2100 * time.Millisecond)
		_ = qos.OnFrameWriteEx(8*time.Millisecond, false, 25_000, false)
	}
	ramped := qos.CurrentBitrateKbps()
	if ramped <= 9000 {
		t.Fatalf("expected active motion to ramp cellular bitrate above 9000, got %d", ramped)
	}
	now = now.Add(8 * time.Second)
	resumeAct := qos.OnFrameWriteEx(160*time.Millisecond, false, 45_000, false)
	if !resumeAct.BitrateChanged || resumeAct.PresetChanged || resumeAct.NewBitrateKbps >= ramped {
		t.Fatalf("expected idle-to-motion resume to soft-cap bitrate below %d without preset drop, got %+v", ramped, resumeAct)
	}
	for i := 0; i < 3; i++ {
		now = now.Add(200 * time.Millisecond)
		if act := qos.OnFrameWriteEx(140*time.Millisecond, false, 30_000, false); act.BitrateChanged || act.PresetChanged {
			t.Fatalf("transient slow writes within idle resume grace should not collapse bitrate/preset: %+v", act)
		}
	}
}
func TestQoSControllerBaselineRTTInflationAndHighBaselineWAN(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	cell := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportCellular, MaxViewportDim: 1080, Now: clock})
	_ = cell.OnFrameWriteEx(10*time.Millisecond, true, 40_000, false)
	now = now.Add(1 * time.Second)
	_ = cell.OnClientFeedback(QoSFeedback{RTTMs: 45, DecodedFPS: 60, DroppedFrames: 0})
	now = now.Add(1 * time.Second)
	act := cell.OnClientFeedback(QoSFeedback{RTTMs: 185, DecodedFPS: 60, DroppedFrames: 0})
	if !act.BitrateChanged || act.NewBitrateKbps >= 5000 {
		t.Fatalf("expected +140ms RTT bufferbloat inflation to trigger early backoff, got %+v", act)
	}

	now2 := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	wan := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportWAN, MaxViewportDim: 1920, Now: func() time.Time { return now2 }})
	_ = wan.OnFrameWriteEx(15*time.Millisecond, true, 50_000, false)
	now2 = now2.Add(50 * time.Millisecond)
	_ = wan.OnFrameWriteEx(15*time.Millisecond, false, 20_000, false)
	now2 = now2.Add(1 * time.Second)
	_ = wan.OnClientFeedback(QoSFeedback{RTTMs: 190, DecodedFPS: 60, DroppedFrames: 0})
	now2 = now2.Add(1200 * time.Millisecond)
	ramp := wan.OnClientFeedback(QoSFeedback{RTTMs: 205, DecodedFPS: 60, DroppedFrames: 0})
	if !ramp.BitrateChanged || ramp.NewBitrateKbps <= 8000 {
		t.Fatalf("expected stable high-baseline WAN (190->205ms, +15ms) to ramp up bitrate, got %+v", ramp)
	}
}
func TestQoSControllerStatic60FPSPeriodicIDRAndNoOpPresetUpgrade(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	qos := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportCellular, MaxViewportDim: 2560, Now: func() time.Time { return now }})
	qos.SetSourceMaxDim(1920)
	for sec := 0; sec < 20; sec++ {
		for f := 0; f < 60; f++ {
			now = now.Add(16 * time.Millisecond)
			isKey := sec%5 == 0 && f == 0
			size := 500
			if isKey {
				size = 65_000
			}
			if act := qos.OnFrameWriteEx(4*time.Millisecond, isKey, size, false); act.BitrateChanged || act.PresetChanged {
				t.Fatalf("static 60fps stream with periodic 5s IDR must not ramp at sec=%d: %+v", sec, act)
			}
		}
		if act := qos.OnClientFeedback(QoSFeedback{RTTMs: 55, DecodedFPS: 60, DroppedFrames: 0}); act.BitrateChanged || act.PresetChanged {
			t.Fatalf("static 60fps client feedback must not ramp at sec=%d: %+v", sec, act)
		}
	}
	if qos.CurrentPreset() != "high" || qos.CurrentBitrateKbps() != 6000 {
		t.Fatalf("static screen should stay at (high, 6000), got (%s, %d)", qos.CurrentPreset(), qos.CurrentBitrateKbps())
	}
	for sec := 0; sec < 15; sec++ {
		for f := 0; f < 60; f++ {
			now = now.Add(16 * time.Millisecond)
			act := qos.OnFrameWriteEx(4*time.Millisecond, false, 35_000, false)
			if act.PresetChanged {
				t.Fatalf("1080p source (1920 < high.MaxDim=2560) must not perform no-op high->ultra restart: %+v", act)
			}
		}
		if act := qos.OnClientFeedback(QoSFeedback{RTTMs: 55, DecodedFPS: 60, DroppedFrames: 0}); act.PresetChanged {
			t.Fatalf("1080p source feedback must not perform no-op high->ultra restart: %+v", act)
		}
	}
	if qos.CurrentPreset() != "high" || qos.CurrentBitrateKbps() < 18000 {
		t.Fatalf("active 1080p motion on 5G should ramp bitrate high while staying in high preset, got (%s, %d)", qos.CurrentPreset(), qos.CurrentBitrateKbps())
	}
}
func TestQoSControllerHEVCCellularPresetRecoveryAndGentleProxyBackoff(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 2, 0, 0, 0, time.UTC)
	qos := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportCellular, MaxViewportDim: 2560, Now: func() time.Time { return now }})
	qos.SetSourceMaxDim(1920)
	act := qos.OnClientFeedback(QoSFeedback{DecodedFPS: 30, DroppedFrames: 3, QueueDepth: 4})
	if !act.BitrateChanged || act.NewBitrateKbps != 4500 || act.PresetChanged {
		t.Fatalf("gentle proxy backpressure should trim 6000->4500 without floor crash, got %+v", act)
	}
	now = now.Add(2 * time.Second)
	_ = qos.OnClientFeedback(QoSFeedback{RTTMs: 600, DecodedFPS: 15, DroppedFrames: 12, QueueDepth: 7})
	now = now.Add(2500 * time.Millisecond)
	down := qos.OnClientFeedback(QoSFeedback{RTTMs: 600, DecodedFPS: 15, DroppedFrames: 12, QueueDepth: 7})
	if !down.PresetChanged || down.NewPreset != "medium" {
		t.Fatalf("expected sustained severe congestion to step down to medium, got %+v", down)
	}
	var recovered QoSAction
	for sec := 0; sec < 5 && !recovered.PresetChanged; sec++ {
		for f := 0; f < 30; f++ {
			now = now.Add(33 * time.Millisecond)
			if wAct := qos.OnFrameWriteEx(4*time.Millisecond, false, 1800, false); wAct.PresetChanged {
				recovered = wAct
				break
			}
		}
		if !recovered.PresetChanged {
			if fbAct := qos.OnClientFeedback(QoSFeedback{RTTMs: 75, DecodedFPS: 30, DroppedFrames: 0, QueueDepth: 0}); fbAct.PresetChanged {
				recovered = fbAct
			}
		}
	}
	if !recovered.PresetChanged || recovered.NewPreset != "high" || recovered.NewBitrateKbps != 6000 {
		t.Fatalf("low-bitrate HEVC stream downgraded to medium must recover cleanly to (high, 6000), got %+v (cur=%s/%d)", recovered, qos.CurrentPreset(), qos.CurrentBitrateKbps())
	}
	for sec := 0; sec < 10; sec++ {
		for f := 0; f < 56; f++ {
			now = now.Add(18 * time.Millisecond)
			if a := qos.OnFrameWriteEx(4*time.Millisecond, false, 1800, false); a.BitrateChanged || a.PresetChanged {
				t.Fatalf("low-demand 840kbps HEVC stream at (high, 6000) should stay calm, got %+v at sec=%d", a, sec)
			}
		}
		if a := qos.OnClientFeedback(QoSFeedback{RTTMs: 60, DecodedFPS: 56, DroppedFrames: 0, QueueDepth: 0}); a.BitrateChanged || a.PresetChanged {
			t.Fatalf("low-demand HEVC feedback at (high, 6000) should not ramp blindly, got %+v at sec=%d", a, sec)
		}
	}
}
func TestQoSControllerCellularUltraBoundsVsLANUltra(t *testing.T) {
	t.Parallel()
	if f, initK, c := PresetBitrateBoundsForTransport("ultra", TransportCellular); f != 8000 || initK != 18000 || c != 25000 {
		t.Fatalf("cellular ultra bounds = (%d, %d, %d), want (8000, 18000, 25000)", f, initK, c)
	}
	if f, initK, c := PresetBitrateBoundsForTransport("ultra", TransportLAN); f != 10000 || initK != 30000 || c != 50000 {
		t.Fatalf("LAN ultra bounds = (%d, %d, %d), want (10000, 30000, 50000)", f, initK, c)
	}

	cellNow := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cellUltra := NewQoSController(QoSOptions{RequestedPreset: "ultra", Transport: TransportCellular, MaxViewportDim: 3840, Now: func() time.Time { return cellNow }})
	if cellUltra.CurrentPreset() != "ultra" || cellUltra.CurrentBitrateKbps() != 18000 {
		t.Fatalf("cellular ultra initial = (%s, %d), want (ultra, 18000)", cellUltra.CurrentPreset(), cellUltra.CurrentBitrateKbps())
	}
	_ = cellUltra.OnFrameWrite(10*time.Millisecond, true, 180_000)
	for i := 0; i < 6; i++ {
		cellNow = cellNow.Add(2100 * time.Millisecond)
		_ = cellUltra.OnFrameWrite(8*time.Millisecond, false, 60_000)
	}
	if cellUltra.CurrentPreset() != "ultra" || cellUltra.CurrentBitrateKbps() != 25000 {
		t.Fatalf("cellular ultra should cap ramp at 25000 kbps, got (%s, %d)", cellUltra.CurrentPreset(), cellUltra.CurrentBitrateKbps())
	}
	for i := 0; i < 10; i++ {
		cellNow = cellNow.Add(1 * time.Second)
		_ = cellUltra.OnClientFeedback(QoSFeedback{RTTMs: 650, DecodedFPS: 15, DroppedFrames: 10})
	}
	if cellUltra.CurrentPreset() != "ultra" || cellUltra.CurrentBitrateKbps() != 8000 {
		t.Fatalf("cellular ultra should back off to floor 8000 kbps without preset drop, got (%s, %d)", cellUltra.CurrentPreset(), cellUltra.CurrentBitrateKbps())
	}

	lanNow := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	lanUltra := NewQoSController(QoSOptions{RequestedPreset: "ultra", Transport: TransportLAN, MaxViewportDim: 3840, Now: func() time.Time { return lanNow }})
	if lanUltra.CurrentPreset() != "ultra" || lanUltra.CurrentBitrateKbps() != 30000 {
		t.Fatalf("LAN ultra initial = (%s, %d), want (ultra, 30000)", lanUltra.CurrentPreset(), lanUltra.CurrentBitrateKbps())
	}
	_ = lanUltra.OnFrameWrite(5*time.Millisecond, true, 220_000)
	for i := 0; i < 6; i++ {
		lanNow = lanNow.Add(2100 * time.Millisecond)
		_ = lanUltra.OnFrameWrite(4*time.Millisecond, false, 90_000)
	}
	if lanUltra.CurrentPreset() != "ultra" || lanUltra.CurrentBitrateKbps() != 50000 {
		t.Fatalf("LAN ultra should ramp to 50000 kbps, got (%s, %d)", lanUltra.CurrentPreset(), lanUltra.CurrentBitrateKbps())
	}
	for i := 0; i < 10; i++ {
		lanNow = lanNow.Add(1 * time.Second)
		_ = lanUltra.OnClientFeedback(QoSFeedback{RTTMs: 650, DecodedFPS: 15, DroppedFrames: 10})
	}
	if lanUltra.CurrentPreset() != "ultra" || lanUltra.CurrentBitrateKbps() != 10000 {
		t.Fatalf("LAN ultra should back off to floor 10000 kbps, got (%s, %d)", lanUltra.CurrentPreset(), lanUltra.CurrentBitrateKbps())
	}

	autoToUltra := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportCellular, MaxViewportDim: 1920, Now: func() time.Time { return cellNow }})
	act := autoToUltra.SetProfile("ultra", 3840)
	if !act.PresetChanged || act.NewPreset != "ultra" || act.NewBitrateKbps != 18000 {
		t.Fatalf("cellular SetProfile(ultra, 3840) = %+v, want preset=ultra bitrate=18000", act)
	}
}

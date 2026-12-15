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
	tbLazyF(t, wan.CurrentPreset() != "medium" || wan.CurrentBitrateKbps() != 4000, "WAN auto initial = (%s, %d), want (medium, 4000)", func() []any { return []any{wan.CurrentPreset(), wan.CurrentBitrateKbps()} })
	if tc := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportTailcat, Now: clock}); tc.CurrentPreset() != "medium" || tc.CurrentBitrateKbps() != 3000 {
		t.Fatalf("Tailcat auto initial = (%s, %d), want (medium, 3000)", tc.CurrentPreset(), tc.CurrentBitrateKbps())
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
	tbLazyF(t, wan.CurrentPreset() != "medium" || wan.CurrentBitrateKbps() != 4000, "state altered by single jitter: (%s, %d)", func() []any { return []any{wan.CurrentPreset(), wan.CurrentBitrateKbps()} })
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
	tbLazyF(t, !last.BitrateChanged || last.PresetChanged || last.NewBitrateKbps != 3000 || qos.CurrentPreset() != "medium", "expected bitrate-first backoff to 3000 @ medium, got act=%+v cur=(%s,%d)", func() []any { return []any{last, qos.CurrentPreset(), qos.CurrentBitrateKbps()} })
	now = now.Add(1600 * time.Millisecond)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 120, DecodedFPS: 20, DroppedFrames: 4})
	tbLazyF(t, !last.BitrateChanged || last.PresetChanged || qos.CurrentBitrateKbps() != 2250, "expected 2nd bitrate step to 2250, got act=%+v cur=%d", func() []any { return []any{last, qos.CurrentBitrateKbps()} })
	now = now.Add(1600 * time.Millisecond)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 180, DecodedFPS: 20, DroppedFrames: 5})
	tbLazyF(t, !last.BitrateChanged || last.PresetChanged || qos.CurrentBitrateKbps() != 1687, "expected 3rd bitrate step to 1687, got act=%+v cur=%d", func() []any { return []any{last, qos.CurrentBitrateKbps()} })
	now = now.Add(1600 * time.Millisecond)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 180, DecodedFPS: 20, DroppedFrames: 5})
	tbLazyF(t, !last.BitrateChanged || last.PresetChanged || qos.CurrentBitrateKbps() != 1265, "expected 4th bitrate step to 1265, got act=%+v cur=%d", func() []any { return []any{last, qos.CurrentBitrateKbps()} })
	now = now.Add(1600 * time.Millisecond)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 180, DecodedFPS: 20, DroppedFrames: 5})
	tbLazyF(t, !last.BitrateChanged || last.PresetChanged || qos.CurrentBitrateKbps() != 1200, "expected backoff to medium floor 1200, got act=%+v cur=%d", func() []any { return []any{last, qos.CurrentBitrateKbps()} })
	now = now.Add(2 * time.Second)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 360, DecodedFPS: 15, DroppedFrames: 5})
	tbFailIf(t, last.PresetChanged || qos.CurrentPreset() != "medium", "preset stepped down too early before 4s floor hold: act=%+v", last)
	now = now.Add(2500 * time.Millisecond)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 360, DecodedFPS: 15, DroppedFrames: 5})
	tbLazyF(t, !last.PresetChanged || last.NewPreset != "low" || qos.CurrentPreset() != "low", "expected preset step-down to low after >=4s at floor, got act=%+v cur=%s", func() []any { return []any{last, qos.CurrentPreset()} })
}
func TestQoSControllerLANRampUpToHighAndUltra(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	lanUnconstrained := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportLAN, MaxViewportDim: 0, Now: clock})
	tbLazyF(t, lanUnconstrained.CurrentPreset() != "ultra" || lanUnconstrained.CurrentBitrateKbps() != 30000, "LAN unconstrained auto initial = (%s, %d), want (ultra, 30000)", func() []any { return []any{lanUnconstrained.CurrentPreset(), lanUnconstrained.CurrentBitrateKbps()} })
	_ = lanUnconstrained.OnFrameWrite(5*time.Millisecond, true, 200_000)
	for i := 0; i < 4; i++ {
		now = now.Add(3100 * time.Millisecond)
		_ = lanUnconstrained.OnFrameWrite(3*time.Millisecond, false, 40_000)
	}
	tbLazyF(t, lanUnconstrained.CurrentPreset() != "ultra" || lanUnconstrained.CurrentBitrateKbps() != 50000, "LAN unconstrained should ramp to 50000 kbps @ ultra, got (%s, %d)", func() []any { return []any{lanUnconstrained.CurrentPreset(), lanUnconstrained.CurrentBitrateKbps()} })

	now2 := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	lan := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportLAN, MaxViewportDim: 2560, Now: func() time.Time { return now2 }})
	tbLazyF(t, lan.CurrentPreset() != "high" || lan.CurrentBitrateKbps() != 16000, "LAN 2560 auto initial = (%s, %d), want (high, 16000)", func() []any { return []any{lan.CurrentPreset(), lan.CurrentBitrateKbps()} })
	_ = lan.OnFrameWrite(5*time.Millisecond, true, 80_000)
	for i := 0; i < 4 && lan.CurrentPreset() != "ultra"; i++ {
		now2 = now2.Add(3100 * time.Millisecond)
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
	for i := 0; i < 10; i++ {
		tcNow = tcNow.Add(3500 * time.Millisecond)
		_ = tc.OnFrameWrite(10*time.Millisecond, false, 8_000)
	}
	tbLazyF(t, tc.CurrentBitrateKbps() > 10000, "Tailcat exceeded 10000 ceiling: (%s, %d)", func() []any { return []any{tc.CurrentPreset(), tc.CurrentBitrateKbps()} })
}
func TestQoSControllerCellularInitialAndSevereBackoff(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	cell := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportCellular, MaxViewportDim: 1080, Now: clock})
	tbLazyF(t, cell.CurrentPreset() != "medium" || cell.CurrentBitrateKbps() != 2200, "Cellular auto initial = (%s, %d), want (medium, 2200)", func() []any { return []any{cell.CurrentPreset(), cell.CurrentBitrateKbps()} })
	_ = cell.OnFrameWrite(15*time.Millisecond, true, 30_000)
	now = now.Add(3500 * time.Millisecond)
	rampAct := cell.OnClientFeedback(QoSFeedback{RTTMs: 110, DecodedFPS: 30, DroppedFrames: 0})
	tbFailIf(t, !rampAct.BitrateChanged || rampAct.NewBitrateKbps <= 2200, "expected cellular 110ms RTT to ramp up bitrate above 2200, got act=%+v", rampAct)
	now = now.Add(1 * time.Second)
	act := cell.OnClientFeedback(QoSFeedback{RTTMs: 650, DecodedFPS: 12, DroppedFrames: 0})
	tbFailIf(t, !act.BitrateChanged || act.NewBitrateKbps >= rampAct.NewBitrateKbps, "expected severe RTT >=500ms to halve cellular bitrate, got act=%+v", act)
	for i := 0; i < 6; i++ {
		now = now.Add(1500 * time.Millisecond)
		_ = cell.OnClientFeedback(QoSFeedback{RTTMs: 700, DecodedFPS: 10, DroppedFrames: 0})
	}
	tbLazyF(t, cell.CurrentPreset() != "low" || cell.CurrentBitrateKbps() > 1800, "expected sustained severe cellular RTT to step down to low, got (%s, %d)", func() []any { return []any{cell.CurrentPreset(), cell.CurrentBitrateKbps()} })
	for i := 0; i < 4; i++ {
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

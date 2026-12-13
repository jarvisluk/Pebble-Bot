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
	if wan.CurrentPreset() != "medium" || wan.CurrentBitrateKbps() != 4000 {
		t.Fatalf("WAN auto initial = (%s, %d), want (medium, 4000)", wan.CurrentPreset(), wan.CurrentBitrateKbps())
	}

	tc := NewQoSController(QoSOptions{RequestedPreset: "auto", Transport: TransportTailcat, Now: clock})
	if tc.CurrentPreset() != "medium" || tc.CurrentBitrateKbps() != 3000 {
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
	if wan.CurrentPreset() != "medium" || wan.CurrentBitrateKbps() != 4000 {
		t.Fatalf("state altered by single jitter: (%s, %d)", wan.CurrentPreset(), wan.CurrentBitrateKbps())
	}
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
	if !last.BitrateChanged || last.PresetChanged || last.NewBitrateKbps != 3000 || qos.CurrentPreset() != "medium" {
		t.Fatalf("expected bitrate-first backoff to 3000 @ medium, got act=%+v cur=(%s,%d)", last, qos.CurrentPreset(), qos.CurrentBitrateKbps())
	}

	now = now.Add(1600 * time.Millisecond)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 120, DecodedFPS: 20, DroppedFrames: 4})
	if !last.BitrateChanged || last.PresetChanged || qos.CurrentBitrateKbps() != 2250 {
		t.Fatalf("expected 2nd bitrate step to 2250, got act=%+v cur=%d", last, qos.CurrentBitrateKbps())
	}

	now = now.Add(1600 * time.Millisecond)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 180, DecodedFPS: 20, DroppedFrames: 5})
	if !last.BitrateChanged || last.PresetChanged || qos.CurrentBitrateKbps() != 1687 {
		t.Fatalf("expected 3rd bitrate step to 1687, got act=%+v cur=%d", last, qos.CurrentBitrateKbps())
	}

	now = now.Add(1600 * time.Millisecond)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 180, DecodedFPS: 20, DroppedFrames: 5})
	if !last.BitrateChanged || last.PresetChanged || qos.CurrentBitrateKbps() != 1265 {
		t.Fatalf("expected 4th bitrate step to 1265, got act=%+v cur=%d", last, qos.CurrentBitrateKbps())
	}

	now = now.Add(1600 * time.Millisecond)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 180, DecodedFPS: 20, DroppedFrames: 5})
	if !last.BitrateChanged || last.PresetChanged || qos.CurrentBitrateKbps() != 1200 {
		t.Fatalf("expected backoff to medium floor 1200, got act=%+v cur=%d", last, qos.CurrentBitrateKbps())
	}

	now = now.Add(2 * time.Second)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 360, DecodedFPS: 15, DroppedFrames: 5})
	if last.PresetChanged || qos.CurrentPreset() != "medium" {
		t.Fatalf("preset stepped down too early before 4s floor hold: act=%+v", last)
	}

	now = now.Add(2500 * time.Millisecond)
	last = qos.OnClientFeedback(QoSFeedback{RTTMs: 360, DecodedFPS: 15, DroppedFrames: 5})
	if !last.PresetChanged || last.NewPreset != "low" || qos.CurrentPreset() != "low" {
		t.Fatalf("expected preset step-down to low after >=4s at floor, got act=%+v cur=%s", last, qos.CurrentPreset())
	}
}

func TestQoSControllerLANRampUpToHighAndUltra(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	lan := NewQoSController(QoSOptions{
		RequestedPreset: "auto",
		Transport:       TransportLAN,
		MaxViewportDim:  2560,
		Now:             clock,
	})
	if lan.CurrentPreset() != "medium" || lan.CurrentBitrateKbps() != 6000 {
		t.Fatalf("LAN auto initial = (%s, %d), want (medium, 6000)", lan.CurrentPreset(), lan.CurrentBitrateKbps())
	}

	_ = lan.OnFrameWrite(5*time.Millisecond, true, 60_000)
	now = now.Add(3100 * time.Millisecond)
	act := lan.OnFrameWrite(4*time.Millisecond, false, 10_000)
	if !act.PresetChanged || act.NewPreset != "high" || lan.CurrentBitrateKbps() != 12000 {
		t.Fatalf("expected LAN step-up to high @ 12000 after 3s smooth, got act=%+v cur=(%s,%d)", act, lan.CurrentPreset(), lan.CurrentBitrateKbps())
	}

	tcNow := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	tc := NewQoSController(QoSOptions{
		RequestedPreset: "auto",
		Transport:       TransportTailcat,
		Now:             func() time.Time { return tcNow },
	})
	_ = tc.OnFrameWrite(10*time.Millisecond, true, 40_000)
	for i := 0; i < 10; i++ {
		tcNow = tcNow.Add(3500 * time.Millisecond)
		_ = tc.OnFrameWrite(10*time.Millisecond, false, 8_000)
	}
	if tc.CurrentBitrateKbps() > 10000 {
		t.Fatalf("Tailcat exceeded 10000 ceiling: (%s, %d)", tc.CurrentPreset(), tc.CurrentBitrateKbps())
	}
}

func TestQoSControllerCellularInitialAndSevereBackoff(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	cell := NewQoSController(QoSOptions{
		RequestedPreset: "auto",
		Transport:       TransportCellular,
		MaxViewportDim:  1080,
		Now:             clock,
	})
	if cell.CurrentPreset() != "medium" || cell.CurrentBitrateKbps() != 2200 {
		t.Fatalf("Cellular auto initial = (%s, %d), want (medium, 2200)", cell.CurrentPreset(), cell.CurrentBitrateKbps())
	}

	_ = cell.OnFrameWrite(15*time.Millisecond, true, 30_000)
	now = now.Add(3500 * time.Millisecond)
	rampAct := cell.OnClientFeedback(QoSFeedback{RTTMs: 110, DecodedFPS: 30, DroppedFrames: 0})
	if !rampAct.BitrateChanged || rampAct.NewBitrateKbps <= 2200 {
		t.Fatalf("expected cellular 110ms RTT to ramp up bitrate above 2200, got act=%+v", rampAct)
	}

	now = now.Add(1 * time.Second)
	act := cell.OnClientFeedback(QoSFeedback{RTTMs: 650, DecodedFPS: 12, DroppedFrames: 0})
	if !act.BitrateChanged || act.NewBitrateKbps >= rampAct.NewBitrateKbps {
		t.Fatalf("expected severe RTT >=500ms to halve cellular bitrate, got act=%+v", act)
	}

	for i := 0; i < 6; i++ {
		now = now.Add(1500 * time.Millisecond)
		_ = cell.OnClientFeedback(QoSFeedback{RTTMs: 700, DecodedFPS: 10, DroppedFrames: 0})
	}
	if cell.CurrentPreset() != "low" || cell.CurrentBitrateKbps() > 1800 {
		t.Fatalf("expected sustained severe cellular RTT to step down to low, got (%s, %d)", cell.CurrentPreset(), cell.CurrentBitrateKbps())
	}
	for i := 0; i < 4; i++ {
		now = now.Add(900 * time.Millisecond)
		_ = cell.OnClientFeedback(QoSFeedback{RTTMs: 700, DecodedFPS: 10, DroppedFrames: 0})
	}
	if cell.CurrentBitrateKbps() != 300 {
		t.Fatalf("expected cellular low floor to reach 300 kbps under sustained severe RTT, got %d", cell.CurrentBitrateKbps())
	}

	if got := MinTransportClass(TransportLAN, TransportCellular); got != TransportCellular {
		t.Fatalf("MinTransportClass(lan, cellular) = %s, want cellular", got)
	}
	if got := MinTransportClass(TransportTailcat, TransportLAN); got != TransportTailcat {
		t.Fatalf("MinTransportClass(tailcat, lan) = %s, want tailcat", got)
	}
}

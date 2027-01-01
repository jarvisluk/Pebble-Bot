package hub

import (
	"bot-hub/internal/project"
	"sync/atomic"
	"testing"
	"time"
)

func TestParsePmsetBatteryOutput(t *testing.T) {
	t.Parallel()
	if !parsePmsetBatteryOutput("Now drawing from 'Battery Power'\n -InternalBattery-0\t80%; discharging") {
		t.Fatal("expected Battery Power to parse as on battery")
	}
	if parsePmsetBatteryOutput("Now drawing from 'AC Power'\n -InternalBattery-0\t75%; charging") {
		t.Fatal("expected AC Power to parse as not on battery")
	}
	if parsePmsetBatteryOutput("") {
		t.Fatal("expected empty output to parse as not on battery")
	}
}

func TestCachedBatteryDetectorRespects60sTTL(t *testing.T) {
	t.Parallel()

	var nowMu atomic.Int64
	cur := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	nowMu.Store(cur.UnixNano())

	var calls atomic.Int32
	var state atomic.Bool
	state.Store(false)

	det := newCachedBatteryDetector(
		DefaultBatteryCacheTTL,
		func() time.Time { return time.Unix(0, nowMu.Load()) },
		func() bool {
			calls.Add(1)
			return state.Load()
		},
	)

	if det.IsOnBattery() {
		t.Fatal("expected initial AC state")
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 probe call, got %d", calls.Load())
	}

	// Flip underlying state but stay within 60s TTL: must return cached value without probing.
	state.Store(true)
	nowMu.Store(cur.Add(59 * time.Second).UnixNano())
	if det.IsOnBattery() {
		t.Fatal("expected cached false within 60s TTL")
	}
	if calls.Load() != 1 {
		t.Fatalf("expected still 1 probe call within TTL, got %d", calls.Load())
	}

	// Advance past 60s TTL: must re-probe and observe true.
	nowMu.Store(cur.Add(60 * time.Second).UnixNano())
	if !det.IsOnBattery() {
		t.Fatal("expected true after 60s TTL expiry")
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 probe calls after TTL expiry, got %d", calls.Load())
	}
}

func TestHubEffectiveUpstreamFetchIntervalBatteryBackoff(t *testing.T) {
	t.Parallel()

	h := &Hub{}
	base := 2 * time.Minute

	h.SetBatteryPowerSource(BatteryPowerFunc(func() bool { return false }))
	if got, onBatt := h.effectiveUpstreamFetchInterval(base); onBatt || got != base {
		t.Fatalf("AC power: expected (%v, false), got (%v, %v)", base, got, onBatt)
	}

	h.SetBatteryPowerSource(BatteryPowerFunc(func() bool { return true }))
	want := base * DefaultBatteryMirrorBackoffMultiplier
	if got, onBatt := h.effectiveUpstreamFetchInterval(base); !onBatt || got != want {
		t.Fatalf("Battery power: expected (%v, true), got (%v, %v)", want, got, onBatt)
	}

	if got, onBatt := h.effectiveUpstreamFetchInterval(0); onBatt || got != 0 {
		t.Fatalf("zero base interval: expected (0, false), got (%v, %v)", got, onBatt)
	}
}

func TestHubMirrorFetchSummaryEmptySafe(t *testing.T) {
	t.Parallel()

	var nilHub *Hub
	if snap := nilHub.MirrorFetchSummary(); snap.Event != project.MirrorFetchSummaryEvent || snap.FetchCount != 0 {
		t.Fatalf("unexpected nil hub summary: %+v", snap)
	}

	h := &Hub{mirrors: project.NewMirrorManager(t.TempDir())}
	h.mirrors.FetchMetrics().RecordBatteryDeferred()
	h.mirrors.FetchMetrics().RecordFetch(25*time.Millisecond, false, nil)
	snap := h.MirrorFetchSummary()
	if snap.Event != project.MirrorFetchSummaryEvent {
		t.Fatalf("expected event %q, got %q", project.MirrorFetchSummaryEvent, snap.Event)
	}
	if snap.FetchCount != 1 || snap.NoopCount != 1 || snap.BatteryDeferredCount != 1 || snap.TotalDurationMS != 25 {
		t.Fatalf("unexpected summary snapshot: %+v", snap)
	}
}

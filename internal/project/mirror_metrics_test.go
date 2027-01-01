package project

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestMirrorFetchMetricsSnapshotAndConcurrency(t *testing.T) {
	t.Parallel()

	var m MirrorFetchMetrics
	const workers = 8
	const perWorker = 25

	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func(id int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				switch i % 3 {
				case 0:
					m.RecordFetch(10*time.Millisecond, true, nil)
				case 1:
					m.RecordFetch(5*time.Millisecond, false, nil)
				case 2:
					m.RecordFetch(2*time.Millisecond, false, errors.New("boom"))
				}
				if i%5 == 0 {
					m.RecordBatteryDeferred()
				}
			}
		}(w)
	}
	wg.Wait()

	snap := m.Snapshot()
	if snap.Event != MirrorFetchSummaryEvent {
		t.Fatalf("expected event %q, got %q", MirrorFetchSummaryEvent, snap.Event)
	}
	expectedFetches := int64(workers * perWorker)
	if snap.FetchCount != expectedFetches {
		t.Fatalf("expected fetch_count=%d, got %d", expectedFetches, snap.FetchCount)
	}
	// Each worker has indices 0..24: 9 changed (0,3,...,24), 8 noop (1,4,...,22), 8 err (2,5,...,23)
	if snap.NoopCount != int64(workers*8) {
		t.Fatalf("expected noop_count=%d, got %d", workers*8, snap.NoopCount)
	}
	if snap.ErrorCount != int64(workers*8) {
		t.Fatalf("expected error_count=%d, got %d", workers*8, snap.ErrorCount)
	}
	expectedMS := int64(workers * (9*10 + 8*5 + 8*2))
	if snap.TotalDurationMS != expectedMS {
		t.Fatalf("expected total_duration_ms=%d, got %d", expectedMS, snap.TotalDurationMS)
	}
	if snap.BatteryDeferredCount != int64(workers*5) {
		t.Fatalf("expected battery_deferred_count=%d, got %d", workers*5, snap.BatteryDeferredCount)
	}

	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	for _, key := range []string{"event", "fetch_count", "noop_count", "error_count", "total_duration_ms", "battery_deferred_count"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("missing JSON key %q in %s", key, string(raw))
		}
	}

	m.Reset()
	if after := m.Snapshot(); after.FetchCount != 0 || after.NoopCount != 0 || after.ErrorCount != 0 || after.TotalDurationMS != 0 || after.BatteryDeferredCount != 0 {
		t.Fatalf("expected zeroed snapshot after Reset, got %+v", after)
	}
}

func TestMirrorManagerFetchMetricsNilSafe(t *testing.T) {
	t.Parallel()
	var mgr *MirrorManager
	if mgr.FetchMetrics() != nil {
		t.Fatal("expected nil FetchMetrics on nil MirrorManager")
	}
	if snap := mgr.MirrorFetchSummary(); snap.Event != MirrorFetchSummaryEvent || snap.FetchCount != 0 {
		t.Fatalf("unexpected nil MirrorManager summary: %+v", snap)
	}
}

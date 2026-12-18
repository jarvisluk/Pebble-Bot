package runnerd

import "testing"

func TestR12_ManagedRunRingBufferWraparound(t *testing.T) {
	run := &managedRun{
		runID:  "run-ring-test",
		notify: make(chan struct{}, 1),
	}
	total := maxBufferedEventsPerRun + 5000
	for i := 1; i <= total; i++ {
		seq := run.appendEventLocked(Frame{Kind: FrameText, Text: "x"})
		if seq != int64(i) {
			t.Fatalf("seq = %d, want %d", seq, i)
		}
	}
	if run.eventCount != maxBufferedEventsPerRun {
		t.Fatalf("eventCount = %d, want %d", run.eventCount, maxBufferedEventsPerRun)
	}
	wantBase := int64(total - maxBufferedEventsPerRun + 1)
	if run.baseSeq != wantBase {
		t.Fatalf("baseSeq = %d, want %d", run.baseSeq, wantBase)
	}

	// Slice entire retained window from cursor 0
	all := run.sliceEventsAfterLocked(0)
	if len(all) != maxBufferedEventsPerRun {
		t.Fatalf("len(all) = %d, want %d", len(all), maxBufferedEventsPerRun)
	}
	for i, f := range all {
		wantSeq := wantBase + int64(i)
		if f.Seq != wantSeq {
			t.Fatalf("all[%d].Seq = %d, want %d", i, f.Seq, wantSeq)
		}
	}

	// Slice tail across wrap boundary
	cursor := int64(total - 10)
	tail := run.sliceEventsAfterLocked(cursor)
	if len(tail) != 10 {
		t.Fatalf("len(tail) = %d, want 10", len(tail))
	}
	for i, f := range tail {
		if f.Seq != cursor+1+int64(i) {
			t.Fatalf("tail[%d].Seq = %d, want %d", i, f.Seq, cursor+1+int64(i))
		}
	}
}

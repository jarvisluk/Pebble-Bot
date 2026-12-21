package state

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func openR21StateStore(tb testing.TB) *Store {
	tb.Helper()
	s, err := NewStore(filepath.Join(tb.TempDir(), "state.db"))
	if err != nil {
		tb.Fatalf("NewStore: %v", err)
	}
	tb.Cleanup(func() { _ = s.Close() })
	return s
}

func seedR21HarnessBindings(tb testing.TB, s *Store, ownerKind, ownerID string) {
	tb.Helper()
	for _, h := range []string{"claude-code", "codex", "gemini", "opencode"} {
		if err := s.UpsertHarnessBinding(HarnessBinding{
			OwnerKind:        ownerKind,
			OwnerID:          ownerID,
			Harness:          h,
			RuntimeSessionID: fmt.Sprintf("rt-%s-%s", ownerID, h),
			LastSyncedSeq:    42,
			LastModel:        "model-" + h,
			LastProvider:     "provider-" + h,
		}); err != nil {
			tb.Fatalf("UpsertHarnessBinding(%s): %v", h, err)
		}
	}
}

func seedR21RoutineSlots(tb testing.TB, s *Store, count int) string {
	tb.Helper()
	var target string
	base := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	for i := 0; i < count; i++ {
		slot := fmt.Sprintf("bot-a:daily:%04d", i)
		if i == count/2 {
			target = slot
		}
		if _, err := s.RecordRoutineRun(RoutineRun{
			BotID:      "bot-a",
			RoutineID:  "daily",
			Status:     "ok",
			Output:     "ok",
			SlotKey:    slot,
			StartedAt:  base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano),
			FinishedAt: base.Add(time.Duration(i)*time.Minute + 5*time.Second).Format(time.RFC3339Nano),
		}); err != nil {
			tb.Fatalf("RecordRoutineRun(%d): %v", i, err)
		}
	}
	return target
}

func BenchmarkR21_ListHarnessBindings(b *testing.B) {
	s := openR21StateStore(b)
	seedR21HarnessBindings(b, s, "session", "sess-r21")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, err := s.ListHarnessBindings("session", "sess-r21")
		if err != nil || len(rows) != 4 {
			b.Fatalf("ListHarnessBindings: len=%d err=%v", len(rows), err)
		}
	}
}

func BenchmarkR21_HasCompletedRoutineSlotKey(b *testing.B) {
	s := openR21StateStore(b)
	slot := seedR21RoutineSlots(b, s, 64)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !s.HasCompletedRoutineSlotKey(slot) {
			b.Fatalf("expected slot %q completed", slot)
		}
	}
}

func BenchmarkR21_HasCompletedRoutineSlotKey_Miss(b *testing.B) {
	s := openR21StateStore(b)
	seedR21RoutineSlots(b, s, 64)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if s.HasCompletedRoutineSlotKey("bot-a:daily:missing") {
			b.Fatalf("expected missing slot false")
		}
	}
}

func TestR21_ListHarnessBindings_InvalidationAndCopySafety(t *testing.T) {
	s := openR21StateStore(t)
	seedR21HarnessBindings(t, s, "session", "sess-inv")

	list1, err := s.ListHarnessBindings("session", "sess-inv")
	if err != nil || len(list1) != 4 {
		t.Fatalf("initial ListHarnessBindings: len=%d err=%v", len(list1), err)
	}
	list1[0].LastModel = "mutated-by-caller"
	list1[0].Harness = "corrupted"

	list2, err := s.ListHarnessBindings("session", "sess-inv")
	if err != nil || len(list2) != 4 {
		t.Fatalf("second ListHarnessBindings: len=%d err=%v", len(list2), err)
	}
	if list2[0].LastModel == "mutated-by-caller" || list2[0].Harness == "corrupted" {
		t.Fatalf("cache corrupted by caller mutation: %+v", list2[0])
	}

	if err := s.UpsertHarnessBinding(HarnessBinding{
		OwnerKind:        "session",
		OwnerID:          "sess-inv",
		Harness:          "zeta",
		RuntimeSessionID: "rt-zeta",
		LastSyncedSeq:    99,
		LastModel:        "model-zeta",
	}); err != nil {
		t.Fatalf("UpsertHarnessBinding zeta: %v", err)
	}
	list3, err := s.ListHarnessBindings("session", "sess-inv")
	if err != nil || len(list3) != 5 {
		t.Fatalf("after upsert ListHarnessBindings: len=%d err=%v", len(list3), err)
	}

	if err := s.DeleteHarnessBinding("session", "sess-inv", "zeta"); err != nil {
		t.Fatalf("DeleteHarnessBinding zeta: %v", err)
	}
	list4, err := s.ListHarnessBindings("session", "sess-inv")
	if err != nil || len(list4) != 4 {
		t.Fatalf("after delete ListHarnessBindings: len=%d err=%v", len(list4), err)
	}

	if err := s.DeleteHarnessBindingsByOwner("session", "sess-inv"); err != nil {
		t.Fatalf("DeleteHarnessBindingsByOwner: %v", err)
	}
	list5, err := s.ListHarnessBindings("session", "sess-inv")
	if err != nil || len(list5) != 0 {
		t.Fatalf("after delete-by-owner ListHarnessBindings: len=%d err=%v", len(list5), err)
	}
}

func TestR21_HasCompletedRoutineSlotKey_Invalidation(t *testing.T) {
	s := openR21StateStore(t)
	const slot = "bot-z:morning:2026-12-21"
	if s.HasCompletedRoutineSlotKey(slot) {
		t.Fatalf("expected false before run recorded")
	}
	if _, err := s.RecordRoutineRun(RoutineRun{
		BotID:      "bot-z",
		RoutineID:  "morning",
		Status:     "error",
		SlotKey:    slot,
		StartedAt:  "2026-12-21T08:00:00Z",
		FinishedAt: "2026-12-21T08:00:01Z",
	}); err != nil {
		t.Fatalf("RecordRoutineRun error: %v", err)
	}
	if s.HasCompletedRoutineSlotKey(slot) {
		t.Fatalf("expected false after error run")
	}
	if _, err := s.RecordRoutineRun(RoutineRun{
		BotID:      "bot-z",
		RoutineID:  "morning",
		Status:     "silent",
		SlotKey:    slot,
		StartedAt:  "2026-12-21T08:05:00Z",
		FinishedAt: "2026-12-21T08:05:01Z",
	}); err != nil {
		t.Fatalf("RecordRoutineRun silent: %v", err)
	}
	if !s.HasCompletedRoutineSlotKey(slot) {
		t.Fatalf("expected true after silent run")
	}
}

func TestR21_ConcurrentCacheSafety(t *testing.T) {
	s := openR21StateStore(t)
	seedR21HarnessBindings(t, s, "session", "sess-race")
	const slot = "bot-race:tick:1"

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				if id == 0 && i%5 == 0 {
					_ = s.UpsertHarnessBinding(HarnessBinding{
						OwnerKind:        "session",
						OwnerID:          "sess-race",
						Harness:          "codex",
						RuntimeSessionID: fmt.Sprintf("rt-%d", i),
						LastSyncedSeq:    int64(i),
					})
					_, _ = s.RecordRoutineRun(RoutineRun{
						BotID:      "bot-race",
						RoutineID:  "tick",
						Status:     "ok",
						SlotKey:    slot,
						StartedAt:  time.Now().UTC().Format(time.RFC3339Nano),
						FinishedAt: time.Now().UTC().Format(time.RFC3339Nano),
					})
				} else {
					_, _ = s.ListHarnessBindings("session", "sess-race")
					_ = s.HasCompletedRoutineSlotKey(slot)
				}
			}
		}(g)
	}
	wg.Wait()
}

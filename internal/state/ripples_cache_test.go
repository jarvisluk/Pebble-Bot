package state

import (
	"path/filepath"
	"testing"
)

func TestListRipplesCacheInvalidationAndIsolation(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// Empty cache hit returns non-nil empty slice.
	empty, err := st.ListRipples("alpha", RippleListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("expected non-nil empty slice, got %#v", empty)
	}
	empty2, err := st.ListRipples("alpha", RippleListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if empty2 == nil || len(empty2) != 0 {
		t.Fatalf("expected cached non-nil empty slice, got %#v", empty2)
	}

	// Create invalidates cache.
	created, err := st.CreateRipple(Ripple{
		BotID: "alpha",
		Title: "Initial title",
		Goal:  "Test cache",
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := st.ListRipples("alpha", RippleListFilter{Limit: 10})
	if err != nil || len(list) != 1 || list[0].Title != "Initial title" {
		t.Fatalf("after create: len=%d list=%+v err=%v", len(list), list, err)
	}

	// Caller mutating returned slice must not corrupt cached entry.
	list[0].Title = "Mutated by caller"
	list2, err := st.ListRipples("alpha", RippleListFilter{Limit: 10})
	if err != nil || len(list2) != 1 || list2[0].Title != "Initial title" {
		t.Fatalf("cache corrupted by caller mutation: %+v err=%v", list2, err)
	}

	// Update invalidates cache.
	created.Title = "Updated title"
	created.Status = RippleStatusPaused
	if err := st.UpdateRipple(created); err != nil {
		t.Fatal(err)
	}
	active, err := st.ListRipples("alpha", RippleListFilter{Status: RippleStatusActive, Limit: 10})
	if err != nil || len(active) != 0 {
		t.Fatalf("after update to paused, active list=%+v err=%v", active, err)
	}
	paused, err := st.ListRipples("alpha", RippleListFilter{Status: RippleStatusPaused, Limit: 10})
	if err != nil || len(paused) != 1 || paused[0].Title != "Updated title" {
		t.Fatalf("after update to paused, paused list=%+v err=%v", paused, err)
	}

	// IncrementRippleStats invalidates cache.
	if err := st.IncrementRippleStats(created.ID, 3, 0.25); err != nil {
		t.Fatal(err)
	}
	afterStats, err := st.ListRipples("", RippleListFilter{Status: RippleStatusPaused, Limit: 10})
	if err != nil || len(afterStats) != 1 || afterStats[0].TotalTurns != 3 {
		t.Fatalf("after stats increment: %+v err=%v", afterStats, err)
	}

	// AppendRipplePost updates updated_at and invalidates cache.
	post, err := st.AppendRipplePost(RipplePost{
		RippleID:    created.ID,
		BotID:       "alpha",
		AuthorKind:  RippleAuthorUser,
		AuthorAlias: "user",
		Body:        "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	afterPost, err := st.ListRipples("alpha", RippleListFilter{Limit: 10})
	if err != nil || len(afterPost) != 1 || afterPost[0].UpdatedAt != post.CreatedAt {
		t.Fatalf("after post append: updatedAt=%q postCreatedAt=%q err=%v", afterPost[0].UpdatedAt, post.CreatedAt, err)
	}
}

func BenchmarkListRipples_EmptyWarm(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	filter := RippleListFilter{Limit: 30}
	if _, err := st.ListRipples("alpha", filter); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := st.ListRipples("alpha", filter)
		if err != nil || len(out) != 0 {
			b.Fatalf("unexpected: len=%d err=%v", len(out), err)
		}
	}
}

func BenchmarkListRipples_PopulatedWarm(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	for i := 0; i < 10; i++ {
		if _, err := st.CreateRipple(Ripple{
			BotID: "alpha",
			Title: "Ripple item",
			Goal:  "Benchmark list ripples",
		}); err != nil {
			b.Fatal(err)
		}
	}
	filter := RippleListFilter{Status: RippleStatusActive, Limit: 30}
	if _, err := st.ListRipples("alpha", filter); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := st.ListRipples("alpha", filter)
		if err != nil || len(out) != 10 {
			b.Fatalf("unexpected: len=%d err=%v", len(out), err)
		}
	}
}

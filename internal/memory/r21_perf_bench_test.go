package memory

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"bot-hub/internal/state"
)

func openR21MemoryStore(tb testing.TB) *Store {
	tb.Helper()
	dir := tb.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "state.db"))
	if err != nil {
		tb.Fatalf("state.NewStore: %v", err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	s, err := NewStore(dir, st, Config{})
	if err != nil {
		tb.Fatalf("NewStore memory: %v", err)
	}
	tb.Cleanup(func() { s.Close() })
	return s
}

func seedR21Dismissed(tb testing.TB, s *Store, count int) (string, string) {
	tb.Helper()
	ctx := context.Background()
	var hitTitle, hitText string
	for i := 0; i < count; i++ {
		title := fmt.Sprintf("Dismissed Note %03d", i)
		text := fmt.Sprintf("Legacy preference content %03d that should remain suppressed.", i)
		res, err := s.Save(ctx, SaveReq{
			Scope:        ScopeBot,
			BotID:        "alpha",
			Title:        title,
			Text:         text,
			SourceAuthor: AuthorUser,
		})
		if err != nil {
			tb.Fatalf("Save(%d): %v", i, err)
		}
		if i == count/2 {
			hitTitle, hitText = title, text
		}
		if _, err := s.Forget(ctx, res.Item.ID, ForgetOpts{
			Dismiss: true,
		}); err != nil {
			tb.Fatalf("Forget(%d): %v", i, err)
		}
	}
	return hitTitle, hitText
}

func BenchmarkR21_IsDismissed_Hit(b *testing.B) {
	s := openR21MemoryStore(b)
	hitTitle, hitText := seedR21Dismissed(b, s, 20)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !s.IsDismissed(ctx, ScopeBot, "alpha", hitTitle, hitText) {
			b.Fatalf("expected dismissed=true")
		}
	}
}

func BenchmarkR21_IsDismissed_Miss(b *testing.B) {
	s := openR21MemoryStore(b)
	seedR21Dismissed(b, s, 20)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if s.IsDismissed(ctx, ScopeBot, "alpha", "Fresh Title", "Brand new content never dismissed") {
			b.Fatalf("expected dismissed=false")
		}
	}
}

func TestR21_IsDismissed_InvalidationAndRace(t *testing.T) {
	s := openR21MemoryStore(t)
	ctx := context.Background()

	const title = "Ephemeral Preference"
	const text = "Do not persist this preference."
	if s.IsDismissed(ctx, ScopeBot, "beta", title, text) {
		t.Fatalf("expected false before dismiss")
	}
	saved, err := s.Save(ctx, SaveReq{
		Scope:        ScopeBot,
		BotID:        "beta",
		Title:        title,
		Text:         text,
		SourceAuthor: AuthorUser,
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := s.Forget(ctx, saved.Item.ID, ForgetOpts{Dismiss: true}); err != nil {
		t.Fatalf("Forget: %v", err)
	}
	if !s.IsDismissed(ctx, ScopeBot, "beta", title, text) {
		t.Fatalf("expected true after Forget(Dismiss: true)")
	}
	if s.IsDismissed(ctx, ScopeBot, "other-bot", title, text) {
		t.Fatalf("expected false for different botID")
	}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				_ = s.IsDismissed(ctx, ScopeBot, "beta", title, text)
				_ = s.IsDismissed(ctx, ScopeBot, "beta", "Other", fmt.Sprintf("text-%d-%d", id, i))
			}
		}(g)
	}
	wg.Wait()
}

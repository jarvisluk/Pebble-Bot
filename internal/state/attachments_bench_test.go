package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkFindMediaBlobHashFallbackMiss2000(b *testing.B) {
	dir := b.TempDir()
	s, err := NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer s.Close()

	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	const totalMsgs = 2500
	for i := 0; i < totalMsgs; i++ {
		msg := ChatMessage{
			BotID:     "alpha",
			SessionID: "sess_bench",
			Role:      "user",
			From:      "user",
			Text:      fmt.Sprintf("history message %d with some payload text", i),
			CreatedAt: base.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano),
		}
		if i%5 == 0 {
			msg.Media = []MessageMedia{
				{
					ID:       fmt.Sprintf("med_other_%04d.png", i),
					Kind:     "image",
					URL:      fmt.Sprintf("/api/media/med_other_%04d.png", i),
					MimeType: "image/png",
					Name:     fmt.Sprintf("img_%04d.png", i),
					BlobHash: fmt.Sprintf("blake2b_%04d", i),
				},
			}
		}
		if _, err := s.AppendMessage(msg); err != nil {
			b.Fatalf("AppendMessage(%d): %v", i, err)
		}
	}

	b.Run("Miss_ColdRepeat", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if h, _ := s.FindMediaBlobHash("med_missing_9999.png"); h != "" {
				b.Fatalf("expected miss, got %q", h)
			}
		}
	})

	b.Run("Miss_UniqueIDs", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			id := fmt.Sprintf("med_missing_%d.png", i)
			if h, _ := s.FindMediaBlobHash(id); h != "" {
				b.Fatalf("expected miss, got %q", h)
			}
		}
	})

	b.Run("Hit_MessageFallback", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if h, _ := s.FindMediaBlobHash("med_other_0050.png"); h != "blake2b_0050" {
				b.Fatalf("expected blake2b_0050, got %q", h)
			}
		}
	})
}

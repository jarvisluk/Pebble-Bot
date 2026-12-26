package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func BenchmarkContainsCaseInsensitive(b *testing.B) {
	haystack := "The quick brown fox jumps over the lazy dog while running SQLite FTS5 indexing on Pebble Bot Hub."
	b.Run("ASCIIHit", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if !containsCaseInsensitive(haystack, "sqlite fts5") {
				b.Fatal("expected hit")
			}
		}
	})
	b.Run("ASCIIMiss", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if containsCaseInsensitive(haystack, "postgresql") {
				b.Fatal("expected miss")
			}
		}
	})
	b.Run("UnicodeHit", func(b *testing.B) {
		uni := "Analyzing Café résumé handling in Pebble 存储引擎 with UTF-8 tokens."
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if !containsCaseInsensitive(uni, "CAFÉ") {
				b.Fatal("expected hit")
			}
		}
	})
}

func BenchmarkBuildSnippetExcerpt(b *testing.B) {
	shortClean := "Confirmed SQLite WAL mode keeps readers non-blocking during delta sync."
	longClean := strings.Repeat("Routine execution telemetry reported healthy latency across all active mesh workers. ", 6) +
		"Target marker SQLite_Cursor_Batch resolved N+1 queries cleanly. " +
		strings.Repeat("Additional verification confirmed zero race conditions across concurrent sessions. ", 4)
	wsHeavy := "  Confirmed\t\tSQLite\n\nWAL   mode\t\tkeeps   readers\nnon-blocking.  "

	b.Run("ShortCleanASCII", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if got := buildSnippetExcerpt(shortClean, "sqlite", 240); got == "" {
				b.Fatal("empty")
			}
		}
	})
	b.Run("LongCleanASCIIHit", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if got := buildSnippetExcerpt(longClean, "sqlite_cursor_batch", 160); got == "" {
				b.Fatal("empty")
			}
		}
	})
	b.Run("WhitespaceHeavy", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if got := buildSnippetExcerpt(wsHeavy, "wal", 240); got == "" {
				b.Fatal("empty")
			}
		}
	})
}

func BenchmarkTruncateMessageText(b *testing.B) {
	shortText := strings.Repeat("short message payload for recall slicing ", 5)
	longText := strings.Repeat("long message payload exceeding truncation limit ", 60)

	b.Run("NoOpWithinLimit", func(b *testing.B) {
		m := ChatMessage{ID: "msg_1", Text: shortText}
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			truncateMessageText(&m, 500)
		}
	})
	b.Run("Truncated", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			m := ChatMessage{ID: "msg_2", Text: longText}
			truncateMessageText(&m, 500)
		}
	})
}

func BenchmarkImportMessagesDetailedUpdates(b *testing.B) {
	dbPath := filepath.Join(b.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	const batchSize = 64
	baseTime := time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)
	seed := make([]SyncMessageRow, batchSize)
	for i := 0; i < batchSize; i++ {
		seed[i] = SyncMessageRow{
			MsgUID:    fmt.Sprintf("sync_msg_%04d", i),
			SessionID: "sess_sync",
			BotID:     "bot-sync",
			Turn:      i + 1,
			Role:      "assistant",
			Text:      "initial sync payload for update benchmark",
			CreatedAt: formatFixedUTC(baseTime.Add(time.Duration(i) * time.Second)),
		}
	}
	if _, err := st.ImportMessagesDetailed(seed); err != nil {
		b.Fatal(err)
	}

	updates := make([]SyncMessageRow, batchSize)
	copy(updates, seed)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i > 0 {
			b.StopTimer()
			if _, err := st.db.Exec(`UPDATE messages SET bot_read_at = '' WHERE bot_id = 'bot-sync'`); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
		}
		readAt := formatFixedUTC(baseTime.Add(time.Duration(batchSize+i) * time.Second))
		for j := range updates {
			updates[j].BotReadAt = readAt
		}
		res, err := st.ImportMessagesDetailed(updates)
		if err != nil {
			b.Fatal(err)
		}
		if len(res.Updated) != batchSize {
			b.Fatalf("expected %d updated, got %d", batchSize, len(res.Updated))
		}
	}
}

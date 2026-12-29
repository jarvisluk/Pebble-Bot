package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkPerf20261229e_UpdateMessageTurnMeta(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("bot_perf", "claude", "claude-sonnet-4")
	if err != nil {
		b.Fatal(err)
	}
	msg, err := st.AppendMessage(ChatMessage{
		SessionID: sess.SessionID,
		BotID:     "bot_perf",
		Turn:      1,
		Role:      "assistant",
		Text:      "benchmark response payload for turn metadata update",
		CreatedAt: formatFixedUTC(time.Now().UTC()),
	})
	if err != nil {
		b.Fatal(err)
	}
	hitRate := 0.85
	meta := MessageTurnMeta{
		Tools:                  []string{"read_file", "edit_file"},
		DurationMs:             1250,
		GenerationDurationMs:   900,
		CostUSD:                0.012,
		InputTokens:            4200,
		OutputTokens:           380,
		CacheReadTokens:        3500,
		CacheWriteTokens:       200,
		ContextTokens:          4580,
		FirstStepContextTokens: 4200,
		CacheHitRate:           &hitRate,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		meta.DurationMs = int64(1000 + i)
		if _, ok, err := st.UpdateMessageTurnMeta(msg.ID, meta); err != nil || !ok {
			b.Fatalf("UpdateMessageTurnMeta failed: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkPerf20261229e_UpdateMessageMeta(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("bot_perf", "claude", "claude-sonnet-4")
	if err != nil {
		b.Fatal(err)
	}
	msg, err := st.AppendMessage(ChatMessage{
		SessionID: sess.SessionID,
		BotID:     "bot_perf",
		Turn:      1,
		Role:      "assistant",
		Text:      "benchmark response payload for meta update",
		CreatedAt: formatFixedUTC(time.Now().UTC()),
	})
	if err != nil {
		b.Fatal(err)
	}
	tools := []string{"bash", "read_file"}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok, err := st.UpdateMessageMeta(msg.ID, tools, int64(500+i), 0.01, 1000, 200, 800, 50); err != nil || !ok {
			b.Fatalf("UpdateMessageMeta failed: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkPerf20261229e_ReassignMessageSession(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	s1, err := st.EnsureActiveSession("bot_perf", "claude", "claude-sonnet-4")
	if err != nil {
		b.Fatal(err)
	}
	s2, err := st.EnsureActiveSession("bot_perf2", "claude", "claude-sonnet-4")
	if err != nil {
		b.Fatal(err)
	}
	msg, err := st.AppendMessage(ChatMessage{
		SessionID: s1.SessionID,
		BotID:     "bot_perf",
		Turn:      1,
		Role:      "user",
		Text:      "reassign session benchmark message",
		CreatedAt: formatFixedUTC(time.Now().UTC()),
	})
	if err != nil {
		b.Fatal(err)
	}
	sessions := [2]string{s1.SessionID, s2.SessionID}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.ReassignMessageSession(msg.ID, sessions[i&1], 1); err != nil {
			b.Fatalf("ReassignMessageSession failed: %v", err)
		}
	}
}

func BenchmarkPerf20261229e_UpdateMessageRotation(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("bot_perf", "claude", "claude-sonnet-4")
	if err != nil {
		b.Fatal(err)
	}
	msg, err := st.AppendMessage(ChatMessage{
		SessionID: sess.SessionID,
		BotID:     "bot_perf",
		Turn:      1,
		Role:      "context_rotation",
		Text:      "rotation divider",
		CreatedAt: formatFixedUTC(time.Now().UTC()),
	})
	if err != nil {
		b.Fatal(err)
	}
	rec := ContextRotationRecord{
		ID:           fmt.Sprintf("rot_%d", 1),
		BotID:        "bot_perf",
		OldSessionID: "old_s",
		NewSessionID: sess.SessionID,
		Reason:       "ttl_expired",
		SeedMessages: 4,
		SavedTokens:  12000,
		CreatedAt:    formatFixedUTC(time.Now().UTC()),
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec.SavedTokens = 12000 + i
		if _, ok, err := st.UpdateMessageRotation(msg.ID, rec); err != nil || !ok {
			b.Fatalf("UpdateMessageRotation failed: ok=%v err=%v", ok, err)
		}
	}
}

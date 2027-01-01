package state

import (
	"fmt"
	"path/filepath"
	"testing"
)

func pb2bSampleRichMessage(botID, sessionID string, i int) ChatMessage {
	rate := 0.875
	closable := true
	return ChatMessage{
		ID:                     fmt.Sprintf("msg_%d", i),
		BotID:                  botID,
		SessionID:              sessionID,
		Turn:                   i + 1,
		Role:                   "assistant",
		From:                   "bot:" + botID,
		Text:                   "Implemented storage hot-path optimizations with full backward compatibility.",
		CreatedAt:              "2027-01-02T00:00:00.000000Z",
		DurationMs:             1420,
		GenerationDurationMs:   980,
		CostUSD:                0.0123,
		InputTokens:            4096,
		OutputTokens:           512,
		CacheReadTokens:        3200,
		CacheWriteTokens:       896,
		ContextTokens:          4608,
		FirstStepContextTokens: 4096,
		CacheHitRate:           &rate,
		Tools:                  []string{"read_file", "edit_file", "run_command"},
		Media: []MessageMedia{
			{ID: "med_1", Kind: "image", URL: "/media/med_1.png", MimeType: "image/png", Name: "bench.png", Size: 12345},
		},
		Stage: &StageRef{
			ID:       "stg_1",
			Kind:     "task",
			Title:    "Benchmark",
			Subtitle: "Running",
			TaskID:   "task_1",
			Closable: &closable,
		},
		Card: &ChatCard{
			Kind:   "confirm",
			Title:  "Deploy Change",
			Status: ChatCardStatusPending,
			Fields: []ChatCardField{{Label: "Branch", Value: "perf-20270102-pb-storage", Mono: true}},
		},
		NextSteps: &NextStepCard{
			Title: "Next action?",
			Options: []NextStepOption{
				{ID: "opt_1", Label: "Run tests", Prompt: "go test"},
				{ID: "opt_2", Label: "Commit", Prompt: "git commit"},
			},
		},
		Rotation: &ContextRotationRecord{
			ID:           "rot_1",
			BotID:        botID,
			OldSessionID: "ses_old",
			NewSessionID: sessionID,
			Harness:      "claude",
		},
		ReplyTo: &MessageReplyTo{
			MessageID:  "msg_prev",
			Role:       "user",
			SenderName: "user",
			Excerpt:    "Optimize storage",
		},
		ForwardedFrom: &MessageForwardedFrom{
			BotID:     "planner",
			MessageID: "msg_fwd_1",
		},
	}
}

func BenchmarkPB2B_PrepareMessageInsert_Minimal(b *testing.B) {
	store, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	msg := ChatMessage{
		ID:        "msg_min",
		BotID:     "coder",
		SessionID: "ses_min",
		Turn:      1,
		Role:      "assistant",
		From:      "bot:coder",
		Text:      "ok",
		CreatedAt: "2027-01-02T00:00:00.000000Z",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = store.prepareMessageInsert(msg)
	}
}

func BenchmarkPB2B_PrepareMessageInsert_EmptyStructs(b *testing.B) {
	store, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	msg := ChatMessage{
		ID:            "msg_empty",
		BotID:         "coder",
		SessionID:     "ses_empty",
		Turn:          1,
		Role:          "assistant",
		From:          "bot:coder",
		Text:          "ok",
		CreatedAt:     "2027-01-02T00:00:00.000000Z",
		Stage:         &StageRef{},
		Card:          &ChatCard{},
		NextSteps:     &NextStepCard{},
		ReplyTo:       &MessageReplyTo{},
		ForwardedFrom: &MessageForwardedFrom{},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = store.prepareMessageInsert(msg)
	}
}

func BenchmarkPB2B_PrepareMessageInsert_Rich(b *testing.B) {
	store, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	msg := pb2bSampleRichMessage("coder", "ses_rich", 1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = store.prepareMessageInsert(msg)
	}
}

func BenchmarkPB2B_AppendMessage_Rich(b *testing.B) {
	store, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msg := pb2bSampleRichMessage("coder", "ses_append", i)
		if _, err := store.AppendMessage(msg); err != nil {
			b.Fatalf("AppendMessage: %v", err)
		}
	}
}

func BenchmarkPB2B_UpdateMessageTurnMeta(b *testing.B) {
	store, err := NewStore(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	saved, err := store.AppendMessage(ChatMessage{
		ID:        "msg_meta_bench",
		BotID:     "coder",
		SessionID: "ses_meta",
		Turn:      1,
		Role:      "assistant",
		From:      "bot:coder",
		Text:      "meta test",
		CreatedAt: "2027-01-02T00:00:00.000000Z",
	})
	if err != nil {
		b.Fatalf("AppendMessage: %v", err)
	}
	rate := 0.91
	meta := MessageTurnMeta{
		Tools:                  []string{"read_file", "edit_file", "run_command", "batch_search"},
		DurationMs:             1100,
		GenerationDurationMs:   800,
		CostUSD:                0.02,
		InputTokens:            3000,
		OutputTokens:           400,
		CacheReadTokens:        2400,
		CacheWriteTokens:       600,
		ContextTokens:          3400,
		FirstStepContextTokens: 3000,
		CacheHitRate:           &rate,
		Stage:                  &StageRef{Kind: "task", Title: "Meta", Subtitle: "Done"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := store.UpdateMessageTurnMeta(saved.ID, meta); err != nil {
			b.Fatalf("UpdateMessageTurnMeta: %v", err)
		}
	}
}

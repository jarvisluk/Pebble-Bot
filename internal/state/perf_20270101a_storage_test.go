package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkPerf20270101a_UpdateMessageTurnMeta(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	msg, err := st.AppendMessage(ChatMessage{
		SessionID: "sess_perf",
		BotID:     "bot_perf",
		Role:      "assistant",
		From:      "bot_perf",
		To:        "user",
		Text:      "turn meta bench payload",
	})
	if err != nil {
		b.Fatal(err)
	}
	hitRate := 0.75
	meta := MessageTurnMeta{
		Tools:                  []string{"read_file", "run_command"},
		DurationMs:             1234,
		GenerationDurationMs:   900,
		CostUSD:                0.012,
		InputTokens:            4000,
		OutputTokens:           300,
		CacheReadTokens:        3000,
		CacheWriteTokens:       200,
		ContextTokens:          4200,
		FirstStepContextTokens: 3800,
		CacheHitRate:           &hitRate,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		meta.DurationMs = int64(1000 + i)
		if _, ok, err := st.UpdateMessageTurnMeta(msg.ID, meta); err != nil || !ok {
			b.Fatalf("UpdateMessageTurnMeta: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkPerf20270101a_UpdateMessageMeta(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	msg, err := st.AppendMessage(ChatMessage{
		SessionID: "sess_perf",
		BotID:     "bot_perf",
		Role:      "assistant",
		From:      "bot_perf",
		To:        "user",
		Text:      "meta bench payload",
	})
	if err != nil {
		b.Fatal(err)
	}
	tools := []string{"read_file", "edit_file"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok, err := st.UpdateMessageMeta(msg.ID, tools, int64(i), 0.01, 500, 120, 400, 50); err != nil || !ok {
			b.Fatalf("UpdateMessageMeta: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkPerf20270101a_GetAndMarkBotRead(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	var lastUID string
	for i := 0; i < 20; i++ {
		m, err := st.AppendMessage(ChatMessage{
			SessionID: "sess_perf",
			BotID:     "bot_perf",
			Role:      "assistant",
			From:      "bot_perf",
			To:        "user",
			Text:      fmt.Sprintf("msg %d", i),
		})
		if err != nil {
			b.Fatal(err)
		}
		lastUID = m.ID
	}
	if _, _, err := st.MarkBotRead("bot_perf", lastUID, "", "host-a"); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok, err := st.GetBotReadState("bot_perf"); err != nil || !ok {
			b.Fatalf("GetBotReadState: ok=%v err=%v", ok, err)
		}
		if _, _, err := st.MarkBotRead("bot_perf", lastUID, "", "host-a"); err != nil {
			b.Fatalf("MarkBotRead: %v", err)
		}
	}
}

func BenchmarkPerf20270101a_ImportBotReadStatesTx_64(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	base := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	states := make([]BotReadState, 64)
	for i := range states {
		ts := formatFixedUTC(base.Add(time.Duration(i) * time.Second))
		states[i] = BotReadState{
			BotID:         fmt.Sprintf("bot_%02d", i),
			LastReadAt:    ts,
			LastReadMsgID: fmt.Sprintf("msg_%02d", i),
			UpdatedAt:     ts,
			OriginHost:    "peer-a",
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ts := formatFixedUTC(base.Add(time.Duration(i+1000) * time.Second))
		for j := range states {
			states[j].LastReadAt = ts
			states[j].UpdatedAt = ts
		}
		tx, err := st.db.Begin()
		if err != nil {
			b.Fatal(err)
		}
		if _, err := st.importBotReadStatesTx(tx, states); err != nil {
			_ = tx.Rollback()
			b.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			b.Fatal(err)
		}
	}
}

func TestPerf20270101a_StateReadWriteParity(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	msg, err := st.AppendMessage(ChatMessage{
		SessionID: "sess_p",
		BotID:     "bot_p",
		Role:      "assistant",
		From:      "bot_p",
		To:        "user",
		Text:      "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	updated, ok, err := st.UpdateMessageMeta(msg.ID, []string{"read_file"}, 123, 0.5, 100, 50)
	if err != nil || !ok || updated.DurationMs != 123 || updated.InputTokens != 100 {
		t.Fatalf("UpdateMessageMeta no-cache: ok=%v err=%v msg=%+v", ok, err, updated)
	}
	updated, ok, err = st.UpdateMessageMeta(msg.ID, []string{"edit_file"}, 456, 0.7, 200, 80, 150, 20)
	if err != nil || !ok || updated.DurationMs != 456 || updated.CacheReadTokens != 150 || updated.CacheWriteTokens != 20 {
		t.Fatalf("UpdateMessageMeta with-cache: ok=%v err=%v msg=%+v", ok, err, updated)
	}
	hr := 0.8
	updated, ok, err = st.UpdateMessageTurnMeta(msg.ID, MessageTurnMeta{
		Tools:           []string{"run_command"},
		DurationMs:      789,
		InputTokens:     300,
		OutputTokens:    90,
		CacheReadTokens: 240,
		CacheHitRate:    &hr,
	})
	if err != nil || !ok || updated.DurationMs != 789 || updated.CacheReadTokens != 240 {
		t.Fatalf("UpdateMessageTurnMeta: ok=%v err=%v msg=%+v", ok, err, updated)
	}

	// Read state + batch import parity
	rs, changed, err := st.MarkBotRead("bot_p", msg.ID, "", "host-a")
	if err != nil || !changed || rs.LastReadMsgID != msg.ID {
		t.Fatalf("MarkBotRead: changed=%v err=%v rs=%+v", changed, err, rs)
	}
	got, ok, err := st.GetBotReadState("bot_p")
	if err != nil || !ok || got.LastReadMsgID != msg.ID {
		t.Fatalf("GetBotReadState: ok=%v err=%v got=%+v", ok, err, got)
	}
	base := time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)
	batch := []BotReadState{
		{BotID: "bot_1", LastReadAt: formatFixedUTC(base), LastReadMsgID: "m1", UpdatedAt: formatFixedUTC(base), OriginHost: "h2"},
		{BotID: "bot_2", LastReadAt: formatFixedUTC(base.Add(time.Second)), LastReadMsgID: "m2", UpdatedAt: formatFixedUTC(base.Add(time.Second)), OriginHost: "h2"},
		{BotID: "bot_3", LastReadAt: formatFixedUTC(base.Add(2 * time.Second)), LastReadMsgID: "m3", UpdatedAt: formatFixedUTC(base.Add(2 * time.Second)), OriginHost: "h2"},
	}
	tx, err := st.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	changedBots, err := st.importBotReadStatesTx(tx, batch)
	if err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if len(changedBots) != 3 {
		t.Fatalf("expected 3 changed bots, got %v", changedBots)
	}
}

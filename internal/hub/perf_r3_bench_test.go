package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkR3_LiveAppendTextStream(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	cfg := &config.HubConfig{
		StateFile: filepath.Join(dir, "hub.db"),
		Bots:      []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "mock", Model: "m1"}},
	}
	h := New(cfg, st, nil, harness.NewRegistry())
	defer h.Close()

	lane := h.lanes["alpha"]
	chunk := "This is a realistic streamed token delta.\n"

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		h.startLiveTurn(lane, "sess-bench", i+1, h.now())
		for c := 0; c < 100; c++ {
			h.liveAppendText(lane, chunk)
		}
		h.endLiveTurn(lane)
	}
}

func BenchmarkR3_EmitLiveToolStep(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	cfg := &config.HubConfig{
		StateFile: filepath.Join(dir, "hub.db"),
		Bots:      []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "mock", Model: "m1"}},
	}
	h := New(cfg, st, nil, harness.NewRegistry())
	defer h.Close()

	lane := h.lanes["alpha"]
	h.startLiveTurn(lane, "sess-bench", 1, h.now())
	// Seed a realistic heavy live turn with 150 steps, 20 segments, and 32KB prose.
	lane.liveMu.Lock()
	lt := lane.live
	lt.textBuf.WriteString(strings.Repeat("a", 32<<10))
	lt.activeProseBuf.WriteString(strings.Repeat("b", 16<<10))
	lt.activeProseFullBuf.WriteString(strings.Repeat("b", 16<<10))
	for i := 0; i < 150; i++ {
		lt.Steps = append(lt.Steps, LiveTurnStep{Seq: int64(i + 1), Order: int64(i + 1), Kind: "tool", Tool: "read_file", CreatedAt: 1000})
	}
	for i := 0; i < 20; i++ {
		lt.Segments = append(lt.Segments, LiveTurnSegment{Seq: int64(i + 1), Order: int64(i + 1), Kind: "prose", Text: strings.Repeat("segment text ", 20), CreatedAt: 1000})
	}
	lane.liveMu.Unlock()

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		h.emitLiveToolStep(lane, "alpha", "bash")
	}
}

func BenchmarkR3_HubStatusMultiBot(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	bots := make([]config.BotConfig, 16)
	for i := 0; i < 16; i++ {
		id := fmt.Sprintf("bot-%02d", i)
		bots[i] = config.BotConfig{
			ID:              id,
			Name:            fmt.Sprintf("Bot %02d", i),
			Harness:         "claude",
			Model:           "claude-opus-4-6",
			AllowedProjects: []string{"proj-a", "proj-b"},
			RequiresBins:    []string{"git", "go"},
		}
		if _, err := st.EnsureActiveSession(id, "claude", "claude-opus-4-6"); err != nil {
			b.Fatal(err)
		}
		if _, err := st.AppendMessage(state.ChatMessage{BotID: id, Role: "assistant", Text: "latest reply"}); err != nil {
			b.Fatal(err)
		}
	}
	cfg := &config.HubConfig{StateFile: filepath.Join(dir, "hub.db"), Bots: bots}
	h := New(cfg, st, nil, harness.NewRegistry())
	defer h.Close()

	// Seed 20 active task runs across bots.
	h.tasksMu.Lock()
	for i := 0; i < 20; i++ {
		tid := fmt.Sprintf("tsk_%d", i)
		h.taskStateLocked(tid).run = &activeTaskRun{taskID: tid, botID: fmt.Sprintf("bot-%02d", i%16)}
	}
	h.tasksMu.Unlock()

	// Warm up botStats cache once.
	if _, err := h.Status(""); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		sts, err := h.Status("")
		if err != nil || len(sts) != 16 {
			b.Fatalf("Status: len=%d err=%v", len(sts), err)
		}
	}
}

func BenchmarkR3_HubStatusColdCacheMiss(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	cfg := &config.HubConfig{
		StateFile: filepath.Join(dir, "hub.db"),
		Bots:      []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "claude", Model: "claude-opus-4-6"}},
	}
	h := New(cfg, st, nil, harness.NewRegistry())
	defer h.Close()

	sess, err := st.EnsureActiveSession("alpha", "claude", "claude-opus-4-6")
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if _, err := st.AppendMessage(state.ChatMessage{
			BotID:     "alpha",
			SessionID: sess.ID,
			Turn:      i + 1,
			Role:      "assistant",
			Text:      strings.Repeat("assistant message content ", 20),
			Tools:     []string{"read_file", "edit_file", "bash"},
		}); err != nil {
			b.Fatal(err)
		}
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		h.InvalidateBotStatusCache("alpha")
		sts, err := h.Status("alpha")
		if err != nil || len(sts) != 1 || sts[0].LastMessage == nil {
			b.Fatalf("Status cold: len=%d err=%v", len(sts), err)
		}
	}
}

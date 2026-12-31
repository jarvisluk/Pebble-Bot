package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkPerf20270101aEstimateSeedTokens(b *testing.B) {
	ws := b.TempDir()
	agents := make([]byte, 8192)
	for i := range agents {
		agents[i] = 'a'
	}
	if err := os.WriteFile(filepath.Join(ws, "AGENTS.md"), agents, 0644); err != nil {
		b.Fatal(err)
	}
	bot := config.BotConfig{
		ID:        "bench-bot",
		Name:      "Bench Bot",
		Harness:   "claude",
		Workspace: ws,
	}
	cfg := &config.HubConfig{Bots: []config.BotConfig{bot}}
	h := New(cfg, nil, nil, nil)
	defer h.Close()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		est, _, _, _ := h.estimateSeedTokens(bot, cfg.SessionContext, "memory snapshot text", "", "hello world", "", []state.RoutineRun(nil), []state.BotTask(nil))
		if est <= 0 {
			b.Fatal("expected positive token estimate")
		}
	}
}

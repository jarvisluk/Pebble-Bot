package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkHydrateTasksPlacement_Cold50(b *testing.B) {
	tmp := b.TempDir()
	ws := filepath.Join(tmp, "workspaces", "alpha")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		b.Fatalf("mkdir ws: %v", err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		b.Fatalf("open state: %v", err)
	}
	b.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: ws, Harness: "mock", Model: "m1"}},
	}
	h := New(cfg, store, nil, reg)
	b.Cleanup(func() { h.Close() })
	const n = 50
	tasks := make([]state.BotTask, n)
	for i := 0; i < n; i++ {
		tid := fmt.Sprintf("tsk_plac_%02d", i)
		tk, err := store.CreateBotTask(state.BotTask{
			ID:     tid,
			BotID:  "alpha",
			Kind:   state.TaskKindWorker,
			Title:  "task",
			Prompt: "work",
			Status: state.TaskStatusCompleted,
		})
		if err != nil {
			b.Fatalf("create task: %v", err)
		}
		if _, err := store.AppendBotTaskEvent(tk.ID, tk.BotID, TaskEventPlacement, map[string]any{
			"mode":          string(execplane.ModeLocalSamePeer),
			"brainPeerId":   "local",
			"brainIsLocal":  true,
			"handsPeerId":   "local",
			"handsIsLocal":  true,
			"reason":        "local placement",
		}); err != nil {
			b.Fatalf("append event: %v", err)
		}
		tasks[i] = tk
	}
	ep := h.execPlaneState()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ep.mu.Lock()
		clear(ep.taskPlacements)
		ep.mu.Unlock()
		for j := range tasks {
			tasks[j].Placement = nil
		}
		h.HydrateTasksPlacement(tasks)
	}
}

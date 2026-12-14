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

func TestListTasksBatchHydrationAndNegativeCache(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "alpha")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	reg := harness.NewRegistry()
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: ws, Harness: "mock", Model: "m1"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	for i := 0; i < 50; i++ {
		status := state.TaskStatusCompleted
		if i < 5 {
			status = state.TaskStatusRunning
		}
		tk, err := store.CreateBotTask(state.BotTask{
			ID:     fmt.Sprintf("tsk_batch_%02d", i),
			BotID:  "alpha",
			Kind:   state.TaskKindWorker,
			Title:  fmt.Sprintf("Task %d", i),
			Prompt: "work",
			Status: status,
		})
		if err != nil {
			t.Fatal(err)
		}
		if i%10 == 0 {
			_, err = store.AppendBotTaskEvent(tk.ID, tk.BotID, TaskEventPlacement, map[string]any{
				"mode":          string(execplane.ModeLocalSamePeer),
				"brainPeerId":   "local",
				"brainIsLocal":  true,
				"handsPeerId":   "local",
				"handsIsLocal":  true,
				"reason":        "local placement",
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		if i < 5 {
			_, err = store.EnqueueAgentDelivery(state.AgentDelivery{
				TargetKind:  state.DeliveryTargetTask,
				TargetID:    tk.ID,
				Source:      "web",
				PayloadJSON: `{"text":"queued follow-up"}`,
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	tasks, err := h.ListTasks("alpha", state.TaskListFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 50 {
		t.Fatalf("len(tasks) = %d, want 50", len(tasks))
	}

	withPlacement := 0
	withQueued := 0
	for _, tk := range tasks {
		if tk.Placement != nil {
			withPlacement++
		}
		if tk.Queued > 0 {
			withQueued++
		}
	}
	if withPlacement != 5 {
		t.Fatalf("withPlacement = %d, want 5", withPlacement)
	}
	if withQueued != 5 {
		t.Fatalf("withQueued = %d, want 5", withQueued)
	}

	st := h.execPlaneState()
	st.mu.Lock()
	cachedCount := len(st.taskPlacements)
	st.mu.Unlock()
	if cachedCount != 50 {
		t.Fatalf("expected 50 positive+negative placement cache entries, got %d", cachedCount)
	}
}

func BenchmarkListTasks50(b *testing.B) {
	tmp := b.TempDir()
	ws := filepath.Join(tmp, "workspaces", "alpha")
	_ = os.MkdirAll(ws, 0o755)
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()

	reg := harness.NewRegistry()
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: ws, Harness: "mock", Model: "m1"}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	for i := 0; i < 50; i++ {
		status := state.TaskStatusCompleted
		if i < 5 {
			status = state.TaskStatusRunning
		}
		tk, err := store.CreateBotTask(state.BotTask{
			ID:     fmt.Sprintf("tsk_bench_%02d", i),
			BotID:  "alpha",
			Kind:   state.TaskKindWorker,
			Title:  fmt.Sprintf("Task %d", i),
			Prompt: "benchmark task",
			Status: status,
		})
		if err != nil {
			b.Fatal(err)
		}
		if i%5 == 0 {
			_, _ = store.AppendBotTaskEvent(tk.ID, tk.BotID, TaskEventPlacement, map[string]any{
				"mode":         string(execplane.ModeLocalSamePeer),
				"brainPeerId":  "local",
				"brainIsLocal": true,
				"handsPeerId":  "local",
				"handsIsLocal": true,
			})
		}
	}

	b.Run("warm_cache", func(b *testing.B) {
		_, _ = h.ListTasks("alpha", state.TaskListFilter{Limit: 50})
		b.ResetTimer()
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			tasks, err := h.ListTasks("alpha", state.TaskListFilter{Limit: 50})
			if err != nil || len(tasks) != 50 {
				b.Fatalf("ListTasks: len=%d err=%v", len(tasks), err)
			}
		}
	})

	b.Run("cold_cache", func(b *testing.B) {
		b.ResetTimer()
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			h.InvalidateTaskPlacementCache("")
			tasks, err := h.ListTasks("alpha", state.TaskListFilter{Limit: 50})
			if err != nil || len(tasks) != 50 {
				b.Fatalf("ListTasks: len=%d err=%v", len(tasks), err)
			}
		}
	})
}

func TestTaskPlacementCacheInvalidateAndEvictGenerationalSafety(t *testing.T) {
	st := newHubExecPlaneState()
	putTaskPlacementCacheLocked(st, "hot-task", cachedTaskPlacement{
		rec:   taskPlacementRecord{Decision: execplane.PlacementDecision{SelectedHarness: "v1"}},
		found: true,
	})
	delete(st.taskPlacements, "hot-task")
	putTaskPlacementCacheLocked(st, "hot-task", cachedTaskPlacement{
		rec:   taskPlacementRecord{Decision: execplane.PlacementDecision{SelectedHarness: "v2"}},
		found: true,
	})
	for i := 0; i < maxCachedTaskPlacements-1; i++ {
		putTaskPlacementCacheLocked(st, fmt.Sprintf("fill-%d", i), cachedTaskPlacement{found: true})
	}
	got, ok := st.taskPlacements["hot-task"]
	if !ok || got.rec.Decision.SelectedHarness != "v2" {
		t.Fatalf("hot-task was prematurely evicted by stale order entry: ok=%v got=%+v", ok, got)
	}
	if len(st.taskPlacements) > maxCachedTaskPlacements {
		t.Fatalf("cache size exceeded cap: %d > %d", len(st.taskPlacements), maxCachedTaskPlacements)
	}
	if len(st.taskPlacementOrder) > maxCachedTaskPlacements*2 {
		t.Fatalf("taskPlacementOrder failed to compact: len=%d", len(st.taskPlacementOrder))
	}
}


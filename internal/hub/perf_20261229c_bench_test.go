package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"fmt"
	"testing"
)

func BenchmarkPerf20261229c_CoalesceTaskStreamOps_NoMerge(b *testing.B) {
	ops := []taskStreamOp{
		{chunk: "step 1 output", createdAt: 1001},
		{isTool: true, toolName: "read_file", createdAt: 1002},
		{chunk: "step 2 output", createdAt: 1003},
		{isTool: true, toolName: "edit_file", createdAt: 1004},
		{chunk: "step 3 output", createdAt: 1005},
		{isTool: true, toolName: "run_tests", createdAt: 1006},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := coalesceTaskStreamOps(ops)
		if len(out) != len(ops) {
			b.Fatalf("unexpected len %d", len(out))
		}
	}
}

func BenchmarkPerf20261229c_HydrateTasksLiveState(b *testing.B) {
	h := &Hub{
		cfg: &config.HubConfig{
			SessionContext: &config.SessionContextConfig{
				ContextWindowTokens: 200000,
			},
		},
		lanes: map[string]*botLane{
			"bot-a": {bot: config.BotConfig{ID: "bot-a", Model: "claude-sonnet-4"}},
			"bot-b": {bot: config.BotConfig{ID: "bot-b", Model: "claude-opus-4"}},
		},
		tasks: make(map[string]*taskRuntimeState, 4),
	}
	for i := 0; i < 4; i++ {
		tid := fmt.Sprintf("task-%d", i)
		run := &activeTaskRun{
			taskID: tid,
			botID:  "bot-a",
		}
		run.setLiveState("streaming output", []string{"read_file"})
		h.tasks[tid] = &taskRuntimeState{run: run}
	}

	baseTasks := make([]state.BotTask, 16)
	for i := range baseTasks {
		botID := "bot-a"
		if i >= 8 {
			botID = "bot-b"
		}
		status := state.TaskStatusCompleted
		if i < 4 {
			status = state.TaskStatusRunning
		}
		baseTasks[i] = state.BotTask{
			ID:     fmt.Sprintf("task-%d", i),
			BotID:  botID,
			Status: status,
		}
	}
	work := make([]state.BotTask, len(baseTasks))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		copy(work, baseTasks)
		h.hydrateTasksLiveState(work)
	}
}

func BenchmarkPerf20261229c_HydrateTasksContextWindow(b *testing.B) {
	h := &Hub{
		cfg: &config.HubConfig{
			SessionContext: &config.SessionContextConfig{
				ContextWindowTokens: 200000,
			},
		},
		lanes: map[string]*botLane{
			"bot-a": {bot: config.BotConfig{ID: "bot-a", Model: "claude-sonnet-4"}},
			"bot-b": {bot: config.BotConfig{ID: "bot-b", Model: "claude-opus-4"}},
		},
	}

	tasks := make([]state.BotTask, 32)
	for i := range tasks {
		botID := "bot-a"
		if i >= 16 {
			botID = "bot-b"
		}
		tasks[i] = state.BotTask{
			ID:    fmt.Sprintf("task-%d", i),
			BotID: botID,
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.hydrateTasksContextWindow(tasks)
	}
}

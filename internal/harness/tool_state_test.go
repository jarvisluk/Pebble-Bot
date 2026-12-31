package harness

import (
	"bot-hub/internal/config"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestACPTurnAccumulatorEmitsToolStateOnCallUpdateAndClose(t *testing.T) {
	t.Parallel()
	type stateEvent struct {
		open int
		tool string
	}
	var events []stateEvent
	acc := &acpTurnAccumulator{
		opts: RunOptions{
			OnToolState: func(openCount int, activeTool string) {
				events = append(events, stateEvent{open: openCount, tool: activeTool})
			},
		},
		timing: newTurnTimingTracker(time.Now()),
	}

	acc.applyUpdate(acpSessionUpdate{
		SessionUpdate: "tool_call",
		ToolCallID:    "tc-1",
		Title:         "xcodebuild test",
		Status:        "in_progress",
	})
	// Subsequent tool_call_update for the SAME ToolCallID must still fire OnToolState!
	acc.applyUpdate(acpSessionUpdate{
		SessionUpdate: "tool_call_update",
		ToolCallID:    "tc-1",
		Title:         "xcodebuild test",
		Status:        "in_progress",
	})
	// Completing the tool must report openCount=0.
	acc.applyUpdate(acpSessionUpdate{
		SessionUpdate: "tool_call_update",
		ToolCallID:    "tc-1",
		Title:         "xcodebuild test",
		Status:        "completed",
	})

	if len(events) != 3 {
		t.Fatalf("expected 3 OnToolState events, got %d: %+v", len(events), events)
	}
	if events[0].open != 1 || events[0].tool == "" {
		t.Fatalf("unexpected start state: %+v", events[0])
	}
	if events[1].open != 1 || events[1].tool == "" {
		t.Fatalf("unexpected update state: %+v", events[1])
	}
	if events[2].open != 0 || events[2].tool != "" {
		t.Fatalf("unexpected close state: %+v", events[2])
	}
}

func TestTurnTimingTrackerToolStateAndTimeoutTouch(t *testing.T) {
	t.Parallel()
	type stateEvent struct {
		open int
		tool string
	}
	var events []stateEvent
	turnCtx, wrapped, cancel := prepareTurnTimeout(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "forge", TimeoutSec: 120, PermissionMode: config.PermissionModeAuto},
		OnToolState: func(openCount int, activeTool string) {
			events = append(events, stateEvent{open: openCount, tool: activeTool})
		},
	})
	defer cancel()
	if turnCtx == nil {
		t.Fatal("expected non-nil turnCtx")
	}

	tracker := newTurnTimingTracker(time.Now())
	tracker.setOnToolState(wrapped.OnToolState)
	tracker.onToolStartNamed("call-1", "shell")
	tracker.onToolUpdate("shell")
	tracker.onToolEnd("call-1")

	if len(events) != 3 {
		t.Fatalf("expected 3 tool state events, got %d: %+v", len(events), events)
	}
	if events[0] != (stateEvent{open: 1, tool: "shell"}) {
		t.Fatalf("unexpected event[0]: %+v", events[0])
	}
	if events[1] != (stateEvent{open: 1, tool: "shell"}) {
		t.Fatalf("unexpected event[1]: %+v", events[1])
	}
	if events[2] != (stateEvent{open: 0, tool: ""}) {
		t.Fatalf("unexpected event[2]: %+v", events[2])
	}
}

func TestClaudeSidechainActivityRefreshesToolStateWithoutLeakingSubagentOutput(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	fakeClaude := filepath.Join(tmp, "claude")
	script := `#!/bin/sh
while IFS= read -r line; do
  case "$line" in
    *'"type":"user"'*)
      printf '{"type":"stream_event","session_id":"cl-sub-1","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_agent_1","name":"Agent"}}}\n'
      printf '{"type":"assistant","session_id":"cl-sub-1","parent_tool_use_id":"toolu_agent_1","isSidechain":true,"message":{"id":"m-sub-1","model":"claude-haiku-4-5","content":[{"type":"text","text":"SUBAGENT_PRIVATE_STEP"}]}}\n'
      printf '{"type":"user","session_id":"cl-sub-1","parent_tool_use_id":"toolu_agent_1","isSidechain":true,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"sub_t1","content":"ok"}]}}\n'
      printf '{"type":"user","session_id":"cl-sub-1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_agent_1","content":"subagent done"}]}}\n'
      printf '{"type":"assistant","session_id":"cl-sub-1","message":{"id":"m-main","model":"claude-opus-4","content":[{"type":"text","text":"Parent done"}]}}\n'
      printf '{"type":"result","session_id":"cl-sub-1","is_error":false,"result":"Parent done"}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()

	type stateEvent struct {
		open int
		tool string
	}
	var events []stateEvent
	var streamed strings.Builder
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "cl-side", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Prompt: "delegate",
		OnText: func(s string) { streamed.WriteString(s) },
		OnToolState: func(openCount int, activeTool string) {
			events = append(events, stateEvent{open: openCount, tool: activeTool})
		},
	})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if strings.Contains(res.Text, "SUBAGENT_PRIVATE_STEP") || strings.Contains(streamed.String(), "SUBAGENT_PRIVATE_STEP") {
		t.Fatalf("sidechain text leaked into parent: res=%q streamed=%q", res.Text, streamed.String())
	}
	// Expected: start(1, Agent) -> sidechain assistant update(1, Agent) -> sidechain user update(1, Agent) -> end(0, "")
	if len(events) < 4 {
		t.Fatalf("expected >= 4 OnToolState events including sidechain heartbeats, got %d: %+v", len(events), events)
	}
	if events[0] != (stateEvent{open: 1, tool: "Agent"}) {
		t.Fatalf("unexpected start event: %+v", events[0])
	}
	if events[1] != (stateEvent{open: 1, tool: "Agent"}) || events[2] != (stateEvent{open: 1, tool: "Agent"}) {
		t.Fatalf("expected sidechain heartbeat events preserving open Agent tool, got %+v", events)
	}
	if last := events[len(events)-1]; last != (stateEvent{open: 0, tool: ""}) {
		t.Fatalf("unexpected final tool state: %+v", last)
	}
}

func TestCodexExecSubagentToolEmitsNamedToolStateAndUpdates(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	fakeCodex := filepath.Join(tmp, "codex")
	script := `#!/bin/sh
printf '{"type":"thread.started","thread_id":"th-sub-1"}\n'
printf '{"type":"item.updated","item":{"id":"it-1","type":"collab_agent_tool_call","tool":"spawn_agent"}}\n'
printf '{"type":"item.updated","item":{"id":"it-1","type":"collab_agent_tool_call","tool":"spawn_agent"}}\n'
printf '{"type":"item.completed","item":{"id":"it-1","type":"collab_agent_tool_call","tool":"spawn_agent"}}\n'
printf '{"type":"item.completed","item":{"id":"it-2","type":"agent_message","text":"All done"}}\n'
printf '{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":5}}\n'
`
	if err := os.WriteFile(fakeCodex, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake codex: %v", err)
	}
	h := &CodexHarness{binary: fakeCodex, stateDir: tmp}
	defer h.Close()

	type stateEvent struct {
		open int
		tool string
	}
	var events []stateEvent
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "cx-sub", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Prompt: "delegate",
		NoPool: true,
		OnToolState: func(openCount int, activeTool string) {
			events = append(events, stateEvent{open: openCount, tool: activeTool})
		},
	})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if res.Text != "All done" {
		t.Fatalf("unexpected result text: %q", res.Text)
	}
	if len(events) != 3 {
		t.Fatalf("expected 3 OnToolState events (start, update, end), got %d: %+v", len(events), events)
	}
	if events[0] != (stateEvent{open: 1, tool: "spawn_agent"}) || events[1] != (stateEvent{open: 1, tool: "spawn_agent"}) || events[2] != (stateEvent{open: 0, tool: ""}) {
		t.Fatalf("unexpected codex tool state sequence: %+v", events)
	}
}

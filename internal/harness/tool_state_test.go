package harness

import (
	"bot-hub/internal/config"
	"context"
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

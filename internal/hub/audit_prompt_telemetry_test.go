package hub

import (
	"bot-hub/internal/state"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestCrossHostMismatchedAbsWorkdirAndManagedWorktreeHint(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		rawWorkdir   string
		remoteWSRoot string
		wantMismatch bool
	}{
		{
			name:         "predator_repo_path_to_mac_mount",
			rawWorkdir:   "/home/acer/codespace/pebble",
			remoteWSRoot: "/Users/junrong/codespace/bot-hub",
			wantMismatch: true,
		},
		{
			name:         "mac_worktree_path_to_remote_mount",
			rawWorkdir:   "/Users/junrong/Library/Application Support/pebble/state/worktrees/tsk_abc123",
			remoteWSRoot: "/Users/junrong/codespace/bot-hub",
			wantMismatch: true,
		},
		{
			name:         "windows_task_dir_path_to_remote_mount",
			rawWorkdir:   `C:\Users\me\AppData\Local\pebble\state\task-dirs\tsk_1`,
			remoteWSRoot: "/Users/junrong/codespace/bot-hub",
			wantMismatch: true,
		},
		{
			name:         "relative_subdir_preserved",
			rawWorkdir:   "internal/hub",
			remoteWSRoot: "/Users/junrong/codespace/bot-hub",
			wantMismatch: false,
		},
		{
			name:         "matching_remote_root_preserved",
			rawWorkdir:   "/Users/junrong/codespace/bot-hub",
			remoteWSRoot: "/Users/junrong/codespace/bot-hub",
			wantMismatch: false,
		},
		{
			name:         "matching_remote_subdir_preserved",
			rawWorkdir:   "/Users/junrong/codespace/bot-hub/internal/mcp",
			remoteWSRoot: "/Users/junrong/codespace/bot-hub",
			wantMismatch: false,
		},
	}

	for _, tc := range cases {
		if got := isCrossHostMismatchedAbsWorkdir(tc.rawWorkdir, tc.remoteWSRoot); got != tc.wantMismatch {
			t.Fatalf("%s: isCrossHostMismatchedAbsWorkdir(%q, %q) = %v, want %v", tc.name, tc.rawWorkdir, tc.remoteWSRoot, got, tc.wantMismatch)
		}
	}
}

func TestRecordMCPToolTelemetryPersistsStructuredTaskEventAndLaneLabel(t *testing.T) {
	t.Parallel()

	// 1. Existing callers omitting optional telemetry fields stay byte-identical.
	legacy, err := json.Marshal(taskEventToolPayload{Tool: "read_file"})
	if err != nil {
		t.Fatalf("marshal legacy payload: %v", err)
	}
	if string(legacy) != `{"tool":"read_file"}` {
		t.Fatalf("unexpected legacy payload JSON: %s", string(legacy))
	}

	// 2. Structured call_tool telemetry persists targetTool, nodeId, serverId, isError, errorCode, errorBrief.
	st, err := state.NewStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("open state store: %v", err)
	}
	defer st.Close()

	tk, err := st.CreateBotTask(state.BotTask{
		ID:     "tsk_tel_1",
		BotID:  "forge",
		Kind:   state.TaskKindWorker,
		Title:  "telemetry test",
		Prompt: "verify tool telemetry",
		Status: state.TaskStatusRunning,
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	lane := &botLane{}
	h := &Hub{
		store: st,
		lanes: map[string]*botLane{"forge": lane},
	}

	h.RecordMCPToolTelemetry(MCPToolTelemetry{
		BotID:      "forge",
		TaskID:     tk.ID,
		Tool:       "call_tool",
		TargetTool: "ripple_start",
		NodeID:     "mac-mini",
		ServerID:   "pebble",
		IsError:    true,
		ErrorCode:  "coordinator_only",
		ErrorBrief: "creating ripples is restricted\n  to coordinator",
	})

	evs, err := st.ListBotTaskEvents(tk.ID, 0, 10)
	if err != nil {
		t.Fatalf("list task events: %v", err)
	}
	if len(evs) != 1 || evs[0].EventType != state.TaskEventToolUse {
		t.Fatalf("expected 1 tool_use event, got %+v", evs)
	}
	rawPayload, err := json.Marshal(evs[0].Payload)
	if err != nil {
		t.Fatalf("marshal payload %#v: %v", evs[0].Payload, err)
	}
	var gotPayload taskEventToolPayload
	if err := json.Unmarshal(rawPayload, &gotPayload); err != nil {
		t.Fatalf("unmarshal payload %q: %v", string(rawPayload), err)
	}
	if gotPayload.Tool != "call_tool" || gotPayload.TargetTool != "ripple_start" ||
		gotPayload.NodeID != "mac-mini" || gotPayload.ServerID != "pebble" ||
		!gotPayload.IsError || gotPayload.ErrorCode != "coordinator_only" ||
		gotPayload.ErrorBrief != "creating ripples is restricted to coordinator" {
		t.Fatalf("unexpected structured tool_use payload: %+v", gotPayload)
	}

	// 3. Main-bot session (no TaskID) appends compact backward-compatible label to lane.
	h.RecordMCPToolTelemetry(MCPToolTelemetry{
		BotID:      "forge",
		Tool:       "call_tool",
		TargetTool: "send_card",
		IsError:    false,
	})
	h.RecordMCPToolTelemetry(MCPToolTelemetry{
		BotID:      "forge",
		Tool:       "call_tool",
		TargetTool: "ripple_start",
		IsError:    true,
	})

	lane.liveMu.Lock()
	gotLabels := append([]string(nil), lane.mcpToolTelemetry...)
	lane.liveMu.Unlock()
	if len(gotLabels) != 2 || gotLabels[0] != "call_tool:send_card" || gotLabels[1] != "call_tool:ripple_start [err]" {
		t.Fatalf("unexpected lane mcpToolTelemetry labels: %+v", gotLabels)
	}
}

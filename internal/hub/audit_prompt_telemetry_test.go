package hub

import (
	"bot-hub/internal/diaglog"
	"bot-hub/internal/state"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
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

func TestRecordMCPToolTelemetryUTF8TruncationOverflowAndOwnership(t *testing.T) {
	t.Parallel()

	st, err := state.NewStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("open state store: %v", err)
	}
	defer st.Close()

	tk, err := st.CreateBotTask(state.BotTask{
		ID:     "tsk_tel_utf8",
		BotID:  "forge",
		Kind:   state.TaskKindWorker,
		Title:  "utf8 telemetry test",
		Prompt: "verify utf8 truncation and ownership",
		Status: state.TaskStatusRunning,
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	diag := diaglog.NewStore(filepath.Join(t.TempDir(), "diag.db"), diaglog.DefaultCapacity)
	defer func() { _ = diag.Close() }()
	lane := &botLane{}
	h := &Hub{
		store:    st,
		diagLogs: diag,
		lanes:    map[string]*botLane{"forge": lane},
	}

	// 1. Multi-byte Chinese ErrorBrief > 200 bytes and > 200 runes stays valid UTF-8 and bounded.
	longChinese := strings.Repeat("中文错误", 70) // 280 runes, 840 bytes
	h.RecordMCPToolTelemetry(MCPToolTelemetry{
		BotID:      "forge",
		TaskID:     tk.ID,
		Tool:       "call_tool",
		TargetTool: "read_file",
		IsError:    true,
		ErrorCode:  "io_err",
		ErrorBrief: longChinese,
	})
	evs, err := st.ListBotTaskEvents(tk.ID, 0, 10)
	if err != nil {
		t.Fatalf("list task events: %v", err)
	}
	if len(evs) != 1 {
		t.Fatalf("expected 1 event, got %d", len(evs))
	}
	rawPayload, _ := json.Marshal(evs[0].Payload)
	var gotPayload taskEventToolPayload
	if err := json.Unmarshal(rawPayload, &gotPayload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if !utf8.ValidString(gotPayload.ErrorBrief) {
		t.Fatalf("ErrorBrief is not valid UTF-8: %q", gotPayload.ErrorBrief)
	}
	if n := utf8.RuneCountInString(gotPayload.ErrorBrief); n != 200 {
		t.Fatalf("ErrorBrief rune count = %d, want 200", n)
	}

	// 2. Ownership mismatch drops event and emits diaglog warning.
	h.RecordMCPToolTelemetry(MCPToolTelemetry{
		BotID:      "other-bot",
		TaskID:     tk.ID,
		Tool:       "call_tool",
		TargetTool: "write_file",
	})
	evsAfterMismatch, err := st.ListBotTaskEvents(tk.ID, 0, 10)
	if err != nil {
		t.Fatalf("list task events after mismatch: %v", err)
	}
	if len(evsAfterMismatch) != 1 {
		t.Fatalf("expected mismatched bot telemetry to be dropped, got %d events", len(evsAfterMismatch))
	}

	// 3. Unknown task drops event and emits diaglog warning.
	h.RecordMCPToolTelemetry(MCPToolTelemetry{
		BotID:      "forge",
		TaskID:     "tsk_nonexistent",
		Tool:       "call_tool",
		TargetTool: "read_file",
	})

	entries := diag.Query(diaglog.QueryFilter{Category: "telemetry", Level: "warn", Limit: 10}).Entries
	if len(entries) < 2 {
		t.Fatalf("expected at least 2 telemetry warn diag entries, got %d", len(entries))
	}

	// 4. Overflow past maxLaneMCPToolTelemetry increments exported dropped counter.
	beforeDropped := MCPToolTelemetryDroppedCount()
	for i := 0; i < maxLaneMCPToolTelemetry+5; i++ {
		h.RecordMCPToolTelemetry(MCPToolTelemetry{
			BotID:      "forge",
			Tool:       "call_tool",
			TargetTool: "send_card",
		})
	}
	lane.liveMu.Lock()
	laneLen := len(lane.mcpToolTelemetry)
	lane.liveMu.Unlock()
	if laneLen != maxLaneMCPToolTelemetry {
		t.Fatalf("lane.mcpToolTelemetry len = %d, want %d", laneLen, maxLaneMCPToolTelemetry)
	}
	if got := MCPToolTelemetryDroppedCount() - beforeDropped; got < 5 {
		t.Fatalf("expected dropped counter delta >= 5, got %d", got)
	}

	// 5. mergeMCPToolTelemetry enriches tools without inflating observedToolCalls.
	toolCounts := map[string]int{"call_tool": 2}
	toolOrder := []string{"call_tool"}
	tools, observed := mergeMCPToolTelemetry(toolOrder, toolCounts, []string{"call_tool:send_card", "call_tool:ripple_start [err]"}, 2)
	if observed != 2 {
		t.Fatalf("observedToolCalls = %d, want 2 (no double-counting with mcpToolTelemetry)", observed)
	}
	if len(tools) != 3 || tools[0] != "call_tool×2" || tools[1] != "call_tool:send_card" || tools[2] != "call_tool:ripple_start [err]" {
		t.Fatalf("unexpected merged tools: %+v", tools)
	}
}

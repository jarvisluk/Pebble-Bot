package hub

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
)

func TestRemoteTaskContextReceiptStandardAndComputerUse(t *testing.T) {
	t.Parallel()

	const contractBody = "## Subagent Contract\n- Never commit secrets.\n- Always run race tests.\n"

	cases := []struct {
		name               string
		mcpRole            string
		wantContract       bool
		projectID          string
		nodeID             string
		wantSysAppendEmpty bool
	}{
		{
			name:         "non_computer_use_includes_subagent_contract",
			mcpRole:      "",
			wantContract: true,
			projectID:    "proj_remote_alpha",
			nodeID:       "fake-remote-receipt-std",
		},
		{
			name:               "computer_use_excludes_subagent_contract",
			mcpRole:            "computer_use",
			wantContract:       false,
			projectID:          "proj_remote_cu",
			nodeID:             "fake-remote-receipt-cu",
			wantSysAppendEmpty: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			th := &taskTestHarness{
				kind: "remrec",
				fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "unused", Text: "local"}, nil
				},
			}
			var botWorkspace string
			h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
				botWorkspace = filepath.Join(cfg.ProjectRoot, "workspaces", "ops")
				cfg.Bots = []config.BotConfig{
					{
						ID:             "ops",
						Name:           "Ops",
						Workspace:      botWorkspace,
						Harness:        th.Kind(),
						Model:          "claude-sonnet-4-6",
						PermissionMode: config.PermissionModeAuto,
					},
				}
			})
			if err := os.MkdirAll(botWorkspace, 0o755); err != nil {
				t.Fatalf("MkdirAll workspace: %v", err)
			}
			if err := os.WriteFile(filepath.Join(botWorkspace, "AGENTS.md"), []byte("# Ops\n\n"+contractBody+"\n## Other\nignored\n"), 0o644); err != nil {
				t.Fatalf("WriteFile AGENTS.md: %v", err)
			}

			srv := startTestNodeWSServer(t, h, nil)
			conn, cleanup := dialFakeHubNodeWS(t, srv.URL, tc.nodeID)
			defer cleanup()
			waitForHubCondition(t, 5*time.Second, func() bool {
				info, ok := h.Nodes().Get(tc.nodeID)
				return ok && info.Connected && info.Transport == "ws"
			}, tc.nodeID+" connected")

			task := &state.BotTask{
				ID:          "tsk_" + tc.nodeID,
				BotID:       "ops",
				Kind:        state.TaskKindWorker,
				Title:       "Remote Receipt Test",
				Prompt:      "verify remote receipt",
				DeviceID:    tc.nodeID,
				ProjectID:   tc.projectID,
				Harness:     th.Kind(),
				Model:       "claude-sonnet-4-6",
				Status:      state.TaskStatusRunning,
				DispatchSeq: 1,
			}
			spawnReq := TaskSpawnRequest{
				BotID:     "ops",
				DeviceID:  tc.nodeID,
				ProjectID: tc.projectID,
				MCPRole:   tc.mcpRole,
				Delivery:  state.TaskDeliverySilent,
			}
			h.tasksMu.Lock()
			if _, err := store.CreateBotTask(*task); err != nil {
				h.tasksMu.Unlock()
				t.Fatalf("CreateBotTask: %v", err)
			}
			run := h.registerTaskRunLocked(*task, 1, spawnReq)
			h.tasksMu.Unlock()
			defer func() {
				run.cancel()
				h.tasksMu.Lock()
				if st := h.tasks[task.ID]; st != nil && st.run == run {
					st.run = nil
					h.gcTaskStateLocked(task.ID)
				}
				h.tasksMu.Unlock()
			}()

			turnErrCh := make(chan error, 1)
			go func() {
				_, err := h.executeBotTaskTurn(context.Background(), task, "verify remote receipt", nil, spawnReq, 1, false, 1, nil)
				turnErrCh <- err
			}()

			frame := readFakeNodeFrame(t, conn)
			if frame.Type != node.FrameAgentStart {
				t.Fatalf("expected FrameAgentStart, got %+v", frame)
			}
			var startReq node.AgentStartRequest
			if err := json.Unmarshal(frame.Payload, &startReq); err != nil {
				t.Fatalf("unmarshal AgentStartRequest: %v", err)
			}
			capturedSys := startReq.SystemPromptAppend
			if tc.wantContract && !strings.Contains(capturedSys, "## Subagent Contract") {
				t.Fatalf("expected captured SystemPromptAppend to contain subagent contract, got %q", capturedSys)
			}
			if tc.wantSysAppendEmpty && strings.Contains(capturedSys, "## Subagent Contract") {
				t.Fatalf("expected computer_use SystemPromptAppend to omit subagent contract, got %q", capturedSys)
			}

			writeFakeNodeFrame(t, conn, node.FrameAgentEvent, node.AgentEvent{
				TaskID:      task.ID,
				DispatchSeq: startReq.DispatchSeq,
				Type:        node.AgentEventDone,
				Text:        "remote done",
			})
			if err := <-turnErrCh; err != nil {
				t.Fatalf("executeBotTaskTurn: %v", err)
			}

			rec, err := h.GetTaskContextReceipt(task.ID)
			if err != nil {
				t.Fatalf("GetTaskContextReceipt: %v", err)
			}
			if rec == nil {
				t.Fatalf("expected context receipt for remote task %s, got nil", task.ID)
			}

			effectiveProjectID := firstNonEmptyTrimmed(tc.projectID, task.ProjectID)
			wantHash := computeContextPrefixHash(th.Kind(), effectiveProjectID, capturedSys)
			if rec.PrefixHash != wantHash {
				t.Errorf("PrefixHash = %q, want %q (capturedSys=%q)", rec.PrefixHash, wantHash, capturedSys)
			}

			var meta taskContextReceiptMeta
			if err := json.Unmarshal([]byte(rec.ReceiptJSON), &meta); err != nil {
				t.Fatalf("unmarshal ReceiptJSON: %v", err)
			}
			if !meta.RemoteBrain {
				t.Errorf("RemoteBrain = %v, want true", meta.RemoteBrain)
			}
			if meta.SubagentContractIncluded != tc.wantContract {
				t.Errorf("SubagentContractIncluded = %v, want %v", meta.SubagentContractIncluded, tc.wantContract)
			}
			if meta.ProjectMemoryInjected {
				t.Errorf("ProjectMemoryInjected = %v, want false", meta.ProjectMemoryInjected)
			}
			if meta.ReusedFrozenSysPrompt {
				t.Errorf("ReusedFrozenSysPrompt = %v, want false", meta.ReusedFrozenSysPrompt)
			}
			if meta.SysAppendBytes != len(capturedSys) {
				t.Errorf("SysAppendBytes = %d, want %d (capturedSys=%q)", meta.SysAppendBytes, len(capturedSys), capturedSys)
			}
		})
	}
}

func TestRemoteTaskContextReceiptSkipsShutdownRecoverable(t *testing.T) {
	t.Parallel()

	th := &taskTestHarness{
		kind: "remshut",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "unused", Text: "local"}, nil
		},
	}
	var botWorkspace string
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		botWorkspace = filepath.Join(cfg.ProjectRoot, "workspaces", "ops")
		cfg.Bots = []config.BotConfig{
			{
				ID:             "ops",
				Name:           "Ops",
				Workspace:      botWorkspace,
				Harness:        th.Kind(),
				Model:          "claude-sonnet-4-6",
				PermissionMode: config.PermissionModeAuto,
			},
		}
	})
	if err := os.MkdirAll(botWorkspace, 0o755); err != nil {
		t.Fatalf("MkdirAll workspace: %v", err)
	}
	if err := os.WriteFile(filepath.Join(botWorkspace, "AGENTS.md"), []byte("## Subagent Contract\n- Keep clean.\n"), 0o644); err != nil {
		t.Fatalf("WriteFile AGENTS.md: %v", err)
	}

	const nodeID = "fake-remote-receipt-shut"
	srv := startTestNodeWSServer(t, h, nil)
	conn, cleanup := dialFakeHubNodeWS(t, srv.URL, nodeID)
	defer cleanup()
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get(nodeID)
		return ok && info.Connected && info.Transport == "ws"
	}, nodeID+" connected")

	task := &state.BotTask{
		ID:          "tsk_remote_shutdown_rec",
		BotID:       "ops",
		Kind:        state.TaskKindWorker,
		Title:       "Remote Shutdown Test",
		Prompt:      "wait forever",
		DeviceID:    nodeID,
		ProjectID:   "proj_shut",
		Harness:     th.Kind(),
		Model:       "claude-sonnet-4-6",
		Status:      state.TaskStatusRunning,
		DispatchSeq: 1,
	}
	spawnReq := TaskSpawnRequest{
		BotID:     "ops",
		DeviceID:  nodeID,
		ProjectID: "proj_shut",
		Delivery:  state.TaskDeliverySilent,
	}
	h.tasksMu.Lock()
	if _, err := store.CreateBotTask(*task); err != nil {
		h.tasksMu.Unlock()
		t.Fatalf("CreateBotTask: %v", err)
	}
	run := h.registerTaskRunLocked(*task, 1, spawnReq)
	h.tasksMu.Unlock()
	defer func() {
		run.cancel()
		h.tasksMu.Lock()
		if st := h.tasks[task.ID]; st != nil && st.run == run {
			st.run = nil
			h.gcTaskStateLocked(task.ID)
		}
		h.tasksMu.Unlock()
	}()

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := h.executeBotTaskTurn(ctx, task, "wait forever", nil, spawnReq, 1, false, 1, nil)
		errCh <- err
	}()

	frame := readFakeNodeFrame(t, conn)
	if frame.Type != node.FrameAgentStart {
		t.Fatalf("expected FrameAgentStart, got %+v", frame)
	}

	// Simulate hub shutdown + context cancellation so executeRemoteBotTaskTurn
	// returns errTaskShutdownRecoverable.
	h.closeMu.Lock()
	h.closed = true
	h.closeMu.Unlock()
	cancel()

	gotErr := <-errCh
	if !errors.Is(gotErr, errTaskShutdownRecoverable) {
		t.Fatalf("expected errTaskShutdownRecoverable, got %v", gotErr)
	}

	rec, err := h.GetTaskContextReceipt(task.ID)
	if err != nil {
		t.Fatalf("GetTaskContextReceipt: %v", err)
	}
	if rec != nil {
		t.Fatalf("expected no context receipt for shutdown-recoverable remote turn, got %+v", rec)
	}
}

package hub

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
)

func newAnchorTestHub(t *testing.T, clock *atomic.Int64) *Hub {
	t.Helper()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatalf("new msg store: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(&fakeHarness{})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots: []config.BotConfig{
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: "fake"},
		},
	}
	h := New(cfg, store, msgStore, reg)
	if clock != nil {
		fn := func() time.Time {
			return time.UnixMilli(clock.Load()).UTC()
		}
		h.nowFunc.Store(&fn)
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func TestAppendTaskStageCardUsesPersistTimestampNotBackfilledTaskCreatedAt(t *testing.T) {
	t.Parallel()
	var clock atomic.Int64
	persistTime := time.Date(2026, 12, 24, 10, 6, 0, 0, time.UTC)
	clock.Store(persistTime.UnixMilli())
	h := newAnchorTestHub(t, &clock)

	taskCreatedAt := "2026-12-24T10:00:00.000000000Z"
	userCreatedAt := "2026-12-24T10:05:00.000000000Z"
	if _, err := h.store.AppendMessage(state.ChatMessage{
		BotID:     "forge",
		Role:      "user",
		From:      "user",
		Text:      "later user message",
		CreatedAt: userCreatedAt,
	}); err != nil {
		t.Fatalf("append user msg: %v", err)
	}

	h.appendTaskStageCard(state.BotTask{
		ID:        "tsk_anchor_1",
		BotID:     "forge",
		Kind:      state.TaskKindWorker,
		Status:    state.TaskStatusQueued,
		Title:     "CI Monitor",
		CreatedAt: taskCreatedAt,
	})

	msgs, err := h.store.ListMessages("forge", 20)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(msgs))
	}
	// Stage card must appear AFTER the earlier user message rather than backfilling before it.
	if msgs[0].Role != "user" || msgs[1].Role != "stage" {
		t.Fatalf("expected order [user, stage], got [%s, %s]", msgs[0].Role, msgs[1].Role)
	}
	gotTS, err := time.Parse(time.RFC3339Nano, msgs[1].CreatedAt)
	if err != nil {
		t.Fatalf("parse stage CreatedAt %q: %v", msgs[1].CreatedAt, err)
	}
	if !gotTS.Equal(persistTime) {
		t.Fatalf("expected stage card CreatedAt=%s (persist time), got %s", persistTime.Format(time.RFC3339Nano), gotTS.Format(time.RFC3339Nano))
	}
}

func TestConsecutiveSubagentDispatchesAdvanceAfterMessageIDEvenWhenEmpty(t *testing.T) {
	t.Parallel()
	var clock atomic.Int64
	t0 := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	clock.Store(t0.UnixMilli())
	h := newAnchorTestHub(t, &clock)

	sess, err := h.store.EnsureActiveSession("forge", "fake", "")
	if err != nil {
		t.Fatalf("ensure session: %v", err)
	}
	h.lanesMu.RLock()
	lane := h.lanes["forge"]
	h.lanesMu.RUnlock()
	lane.turnMu.Lock()
	lane.activeSessionID, lane.activeTurn = sess.ID, 1
	lane.turnMu.Unlock()

	h.startLiveTurn(lane, sess.ID, 1, t0)
	h.emitLiveToolStep(lane, "forge", "task_spawn")

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// First subagent dispatch (with content in live turn)
	t1 := t0.Add(2 * time.Second)
	clock.Store(t1.UnixMilli())
	h.appendTaskStageCard(state.BotTask{
		ID:     "tsk_seq_1",
		BotID:  "forge",
		Kind:   state.TaskKindWorker,
		Status: state.TaskStatusQueued,
		Title:  "Worker 1",
	})
	snap1 := lane.liveTurnSnapshot()
	if snap1 == nil {
		t.Fatalf("expected liveTurn after first subagent")
	}
	if snap1.AfterMessageID == "" {
		t.Fatalf("expected non-empty AfterMessageID after first subagent")
	}
	if snap1.StartedAt < t1.UnixMilli() {
		t.Fatalf("expected StartedAt >= %d, got %d", t1.UnixMilli(), snap1.StartedAt)
	}
	if snap1.steerEpoch != 1 {
		t.Fatalf("expected steerEpoch=1, got %d", snap1.steerEpoch)
	}

	// Second consecutive subagent dispatch with ZERO content in live turn (hasContent == false)
	t2 := t0.Add(5 * time.Second)
	clock.Store(t2.UnixMilli())
	h.appendTaskStageCard(state.BotTask{
		ID:     "tsk_seq_2",
		BotID:  "forge",
		Kind:   state.TaskKindWorker,
		Status: state.TaskStatusQueued,
		Title:  "Worker 2",
	})
	snap2 := lane.liveTurnSnapshot()
	if snap2 == nil {
		t.Fatalf("expected liveTurn after second subagent")
	}
	if snap2.AfterMessageID == "" || snap2.AfterMessageID == snap1.AfterMessageID {
		t.Fatalf("expected AfterMessageID to advance from %q, got %q", snap1.AfterMessageID, snap2.AfterMessageID)
	}
	if snap2.TurnID == snap1.TurnID {
		t.Fatalf("expected TurnID to advance after second empty boundary checkpoint, still %q", snap2.TurnID)
	}
	if snap2.StartedAt < t2.UnixMilli() {
		t.Fatalf("expected StartedAt >= %d, got %d", t2.UnixMilli(), snap2.StartedAt)
	}
	if snap2.steerEpoch != 2 {
		t.Fatalf("expected steerEpoch=2, got %d", snap2.steerEpoch)
	}

	// Verify bot_status was emitted with the updated AfterMessageID
	var sawSecondStatus bool
	deadline := time.After(2 * time.Second)
	for !sawSecondStatus {
		select {
		case evt := <-evCh:
			if evt.Type == "bot_status" && evt.BotID == "forge" {
				if st, ok := evt.Payload.(BotStatus); ok && st.LiveTurn != nil && st.LiveTurn.AfterMessageID == snap2.AfterMessageID {
					sawSecondStatus = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for bot_status with AfterMessageID=%q", snap2.AfterMessageID)
		}
	}
	h.endLiveTurn(lane)
}

func TestSpawnTaskEmitsStageMessageAndBotStatusBeforeTaskCreated(t *testing.T) {
	t.Parallel()
	var clock atomic.Int64
	t0 := time.Date(2026, 12, 26, 13, 0, 0, 0, time.UTC)
	clock.Store(t0.UnixMilli())
	h := newAnchorTestHub(t, &clock)

	sess, err := h.store.EnsureActiveSession("forge", "fake", "")
	if err != nil {
		t.Fatalf("ensure session: %v", err)
	}
	h.lanesMu.RLock()
	lane := h.lanes["forge"]
	h.lanesMu.RUnlock()
	lane.turnMu.Lock()
	lane.activeSessionID, lane.activeTurn = sess.ID, 1
	lane.turnMu.Unlock()
	h.startLiveTurn(lane, sess.ID, 1, t0)

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	clock.Store(t0.Add(3 * time.Second).UnixMilli())
	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Title:    "Order Check Worker",
		Prompt:   "say hi",
		Kind:     state.TaskKindWorker,
		Delivery: state.TaskDeliveryReceipt,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}

	var (
		stageMsgIdx    = -1
		botStatusIdx   = -1
		taskCreatedIdx = -1
		stageMsgID     string
		idx            = 0
	)
	deadline := time.After(3 * time.Second)
	for taskCreatedIdx < 0 {
		select {
		case evt := <-evCh:
			if evt.BotID != "forge" {
				continue
			}
			switch evt.Type {
			case "message":
				if m, ok := evt.Payload.(state.ChatMessage); ok && m.Role == "stage" && m.Stage != nil && m.Stage.TaskID == task.ID {
					stageMsgIdx = idx
					stageMsgID = m.ID
				}
			case "bot_status":
				if st, ok := evt.Payload.(BotStatus); ok && st.LiveTurn != nil && stageMsgID != "" && st.LiveTurn.AfterMessageID == stageMsgID && botStatusIdx < 0 {
					botStatusIdx = idx
				}
			case "task_created":
				if bt, ok := evt.Payload.(state.BotTask); ok && bt.ID == task.ID {
					taskCreatedIdx = idx
				}
			}
			idx++
		case <-deadline:
			t.Fatalf("timed out waiting for task_created (stageMsgIdx=%d botStatusIdx=%d)", stageMsgIdx, botStatusIdx)
		}
	}
	if stageMsgIdx < 0 {
		t.Fatalf("expected stage message event before task_created")
	}
	if botStatusIdx < 0 {
		t.Fatalf("expected bot_status with AfterMessageID=%q before task_created", stageMsgID)
	}
	if !(stageMsgIdx < botStatusIdx && botStatusIdx < taskCreatedIdx) {
		t.Fatalf("expected order message(stage) < bot_status < task_created, got %d, %d, %d", stageMsgIdx, botStatusIdx, taskCreatedIdx)
	}
	h.endLiveTurn(lane)
}

func TestAllMidTurnBoundaryEntryPointsAdvanceLiveTurnCheckpoint(t *testing.T) {
	t.Parallel()
	var clock atomic.Int64
	t0 := time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC)
	clock.Store(t0.UnixMilli())
	h := newAnchorTestHub(t, &clock)

	sess, err := h.store.EnsureActiveSession("forge", "fake", "")
	if err != nil {
		t.Fatalf("ensure session: %v", err)
	}
	h.lanesMu.RLock()
	lane := h.lanes["forge"]
	h.lanesMu.RUnlock()
	lane.turnMu.Lock()
	lane.activeSessionID, lane.activeTurn = sess.ID, 2
	lane.turnMu.Unlock()
	h.startLiveTurn(lane, sess.ID, 2, t0)

	assertAdvanced := func(name string, prevAfterID, prevTurnID string) (string, string) {
		t.Helper()
		snap := lane.liveTurnSnapshot()
		if snap == nil {
			t.Fatalf("%s: expected non-nil liveTurn", name)
		}
		if snap.AfterMessageID == "" || snap.AfterMessageID == prevAfterID {
			t.Fatalf("%s: expected AfterMessageID to advance from %q, got %q", name, prevAfterID, snap.AfterMessageID)
		}
		if snap.TurnID == prevTurnID {
			t.Fatalf("%s: expected TurnID to advance from %q", name, prevTurnID)
		}
		return snap.AfterMessageID, snap.TurnID
	}

	curAfter, curTurnID := "", lane.liveTurnSnapshot().TurnID

	// 1. OpenBotStage (browser / ripple / file / desktop / artifact)
	clock.Add(1000)
	if _, err := h.OpenBotStage("forge", StageOpenPayload{Kind: "browser", Title: "Docs", URL: "https://example.com"}); err != nil {
		t.Fatalf("OpenBotStage: %v", err)
	}
	curAfter, curTurnID = assertAdvanced("OpenBotStage", curAfter, curTurnID)

	// 2. CreateChatCard (cards.go)
	clock.Add(1000)
	if _, err := h.CreateChatCard("forge", ChatCardCreateRequest{
		Kind:  "confirm",
		Title: "Confirm deploy",
	}); err != nil {
		t.Fatalf("CreateChatCard: %v", err)
	}
	curAfter, curTurnID = assertAdvanced("CreateChatCard", curAfter, curTurnID)

	// 3. appendSecretReceipt (secrets.go)
	clock.Add(1000)
	h.appendSecretReceipt(PendingSecretRequest{
		ID:    "sec_test_1",
		BotID: "forge",
		Label: "API Key",
	}, SecretStatusSaved)
	curAfter, curTurnID = assertAdvanced("appendSecretReceipt", curAfter, curTurnID)

	// 4. SendOutboundMessage (messaging.go)
	clock.Add(1000)
	if _, err := h.SendOutboundMessage("forge", "progress update", nil); err != nil {
		t.Fatalf("SendOutboundMessage: %v", err)
	}
	curAfter, curTurnID = assertAdvanced("SendOutboundMessage", curAfter, curTurnID)

	// 5. HandbackTerminal (terminal.go) - test via appendBoundaryMessageAndCheckpoint path by opening a local terminal
	clock.Add(1000)
	termInfo, err := h.CreateTerminal("forge", CreateTerminalRequest{Title: "Shell"})
	if err != nil {
		t.Fatalf("CreateTerminal: %v", err)
	}
	if _, err := h.HandbackTerminal(context.Background(), termInfo.ID, HandbackTerminalRequest{}); err != nil {
		t.Fatalf("HandbackTerminal: %v", err)
	}
	curAfter, curTurnID = assertAdvanced("HandbackTerminal", curAfter, curTurnID)

	// 6. appendTaskDirectReceipt (tasks.go) - independent Turn=0 and advances checkpoint
	clock.Add(1000)
	if ok := h.appendTaskDirectReceipt(state.BotTask{
		ID:     "tsk_receipt_1",
		BotID:  "forge",
		Title:  "Background Worker",
		Status: state.TaskStatusCompleted,
		Output: "All green.",
	}, "Background Worker"); !ok {
		t.Fatalf("expected appendTaskDirectReceipt to persist receipt")
	}
	curAfter, _ = assertAdvanced("appendTaskDirectReceipt", curAfter, curTurnID)

	msgs, err := h.Messages("forge", 20)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	var receiptMsg *state.ChatMessage
	for i := range msgs {
		if msgs[i].ID == curAfter {
			receiptMsg = &msgs[i]
			break
		}
	}
	if receiptMsg == nil {
		t.Fatalf("expected direct receipt message %q in history", curAfter)
	}
	if receiptMsg.Turn != 0 {
		t.Fatalf("expected independent direct receipt Turn=0 (not colliding with activeTurn=2), got %d", receiptMsg.Turn)
	}
	h.endLiveTurn(lane)
}

func TestSSEFastSerializesAfterMessageID(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		evt  Event
	}{
		{
			name: "turn_chunk",
			evt: Event{
				Type:  "turn_chunk",
				BotID: "forge",
				Payload: liveTurnChunkPayload{
					BotID:          "forge",
					TurnID:         "s1:1:1000:s1",
					SessionID:      "s1",
					Turn:           1,
					Chunk:          "hello",
					StartedAt:      1000,
					AfterMessageID: "msg_boundary_1",
				},
			},
		},
		{
			name: "tool_use",
			evt: Event{
				Type:  "tool_use",
				BotID: "forge",
				Payload: liveToolUseDetailPayload{
					BotID:          "forge",
					Tool:           "read_file",
					TurnID:         "s1:1:1000:s1",
					SessionID:      "s1",
					Turn:           1,
					StartedAt:      1000,
					AfterMessageID: "msg_boundary_1",
					Tools:          []string{"read_file"},
					ToolCount:      1,
				},
			},
		},
		{
			name: "turn_plan",
			evt: Event{
				Type:  "turn_plan",
				BotID: "forge",
				Payload: liveTurnPlanPayload{
					BotID:          "forge",
					TurnID:         "s1:1:1000:s1",
					SessionID:      "s1",
					Turn:           1,
					StartedAt:      1000,
					AfterMessageID: "msg_boundary_1",
					Plan:           &LiveTurnPlan{Done: 1, Total: 3, Current: "step"},
				},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, ok := appendEventSuffixFast([]byte(`{"seq":1,`), tc.evt)
			if !ok {
				t.Fatalf("appendEventSuffixFast returned ok=false for %s", tc.name)
			}
			var decoded struct {
				Payload struct {
					AfterMessageID string `json:"afterMessageId"`
				} `json:"payload"`
			}
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatalf("invalid JSON from appendEventSuffixFast (%s): %v\nraw=%s", tc.name, err, string(raw))
			}
			if decoded.Payload.AfterMessageID != "msg_boundary_1" {
				t.Fatalf("expected afterMessageId=msg_boundary_1, got %q (raw=%s)", decoded.Payload.AfterMessageID, string(raw))
			}
		})
	}
}

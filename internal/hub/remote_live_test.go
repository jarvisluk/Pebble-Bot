package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func newTestRemoteLiveHub(t *testing.T, hostID string) (*Hub, *time.Time) {
	t.Helper()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "bots.json")
	raw := `{"primaryBotId":"alpha","bots":[{"id":"alpha","name":"Alpha","workspace":"./workspaces/alpha","harness":"opencode"}]}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, _, err := config.Load(tmp, cfgPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	_ = store.GetOrCreateHostID(hostID)
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	h := New(cfg, store, msgStore, reg)
	curNow := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	h.setNowFunc(func() time.Time { return curNow })
	t.Cleanup(func() { h.Close() })
	return h, &curNow
}

func TestRemoteLiveBotOverlayAndExpiry(t *testing.T) {
	h, now := newTestRemoteLiveHub(t, "node-b")

	var localLiveHookCalls atomic.Int32
	h.SetOnLocalLiveEvent(func(Event) {
		localLiveHookCalls.Add(1)
	})

	subID, ch := h.Subscribe()
	defer h.Unsubscribe(subID)

	startedMs := now.UnixMilli()
	h.ApplyRemoteLiveBotState(RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		LiveTurn: &LiveTurnStatus{
			TurnID:    "sess-1:1:100",
			SessionID: "sess-1",
			Turn:      1,
			StartedAt: startedMs,
		},
		UpdatedAt: startedMs,
	})

	if localLiveHookCalls.Load() != 0 {
		t.Fatalf("remote live state must not trigger onLocalLiveEvent (echo), got %d", localLiveHookCalls.Load())
	}

	select {
	case ev := <-ch:
		if ev.Type != "bot_status" || ev.BotID != "alpha" {
			t.Fatalf("unexpected event: %+v", ev)
		}
		st, ok := ev.Payload.(BotStatus)
		if !ok || !st.Busy || st.LiveTurn == nil || st.LiveTurn.TurnID != "sess-1:1:100" {
			t.Fatalf("unexpected bot_status payload: %+v", ev.Payload)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for local SSE bot_status")
	}

	toolPayload, _ := json.Marshal(map[string]any{
		"botId":     "alpha",
		"tool":      "bash",
		"turnId":    "sess-1:1:100",
		"sessionId": "sess-1",
		"turn":      1,
		"seq":       1,
		"tools":     []string{"bash"},
		"toolCount": 1,
		"startedAt": startedMs,
	})
	h.ApplyRemoteLiveEvent("node-a", "tool_use", "alpha", toolPayload)

	chunkPayload, _ := json.Marshal(map[string]any{
		"botId":       "alpha",
		"turnId":      "sess-1:1:100",
		"sessionId":   "sess-1",
		"turn":        1,
		"chunk":       "checking logs...",
		"segmentSeq":  1,
		"interimKind": "prose",
		"interimText": "checking logs...",
		"startedAt":   startedMs,
	})
	h.ApplyRemoteLiveEvent("node-a", "turn_chunk", "alpha", chunkPayload)

	planPayload, _ := json.Marshal(map[string]any{
		"botId":  "alpha",
		"turnId": "sess-1:1:100",
		"plan":   map[string]any{"done": 1, "total": 3, "current": "Run tests"},
	})
	h.ApplyRemoteLiveEvent("node-a", "turn_plan", "alpha", planPayload)

	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 {
		t.Fatalf("Status(alpha): err=%v len=%d", err, len(sts))
	}
	st := sts[0]
	if !st.Busy || st.LiveTurn == nil {
		t.Fatalf("expected overlaid remote busy + liveTurn, got %+v", st)
	}
	if st.LiveTurn.ToolCount != 1 || st.LiveTurn.LastTool != "bash" {
		t.Fatalf("expected tool_use overlay, got %+v", st.LiveTurn)
	}
	if st.LiveTurn.Text != "checking logs..." || st.LiveTurn.InterimText != "checking logs..." {
		t.Fatalf("expected turn_chunk overlay, got %+v", st.LiveTurn)
	}
	if st.LiveTurn.Plan == nil || st.LiveTurn.Plan.Done != 1 || st.LiveTurn.Plan.Total != 3 {
		t.Fatalf("expected turn_plan overlay, got %+v", st.LiveTurn.Plan)
	}

	*now = now.Add(remoteBotLiveTTL + time.Second)
	if reaped := h.ReapExpiredRemoteLiveStates(); reaped != 1 {
		t.Fatalf("ReapExpiredRemoteLiveStates() = %d, want 1", reaped)
	}

	sts, err = h.Status("alpha")
	if err != nil || len(sts) != 1 {
		t.Fatalf("Status(alpha) after reap: err=%v len=%d", err, len(sts))
	}
	if sts[0].Busy || sts[0].LiveTurn != nil {
		t.Fatalf("expected idle after TTL expiry, got %+v", sts[0])
	}
}

func TestRemoteLiveReconcileAndTaskOverlay(t *testing.T) {
	h, now := newTestRemoteLiveHub(t, "node-b")

	task := state.BotTask{
		ID:        "task-remote-1",
		BotID:     "alpha",
		Kind:      state.TaskKindWorker,
		Title:     "Remote Subtask",
		Status:    state.TaskStatusRunning,
		CreatedAt: now.Format(time.RFC3339),
	}
	rawTask, _ := json.Marshal(task)
	h.ApplyRemoteLiveEvent("node-a", "task_created", "alpha", rawTask)

	rawChunk, _ := json.Marshal(map[string]any{
		"taskId": "task-remote-1",
		"botId":  "alpha",
		"chunk":  "working hard",
	})
	h.ApplyRemoteLiveEvent("node-a", "task_chunk", "alpha", rawChunk)

	gotTask, err := h.GetTask("task-remote-1")
	if err != nil || gotTask == nil {
		t.Fatalf("GetTask(task-remote-1): err=%v", err)
	}
	if gotTask.LiveText != "working hard" {
		t.Fatalf("expected LiveText 'working hard', got %q", gotTask.LiveText)
	}

	list, err := h.ListTasks("alpha", state.TaskListFilter{Limit: 20})
	if err != nil || len(list) != 1 || list[0].ID != "task-remote-1" {
		t.Fatalf("ListTasks unexpected: err=%v list=%+v", err, list)
	}

	h.ReconcileRemoteLiveHost("node-a", nil, nil)
	if h.HasRemoteLiveStates() {
		t.Fatalf("expected empty remote live states after empty reconcile")
	}
	list, err = h.ListTasks("alpha", state.TaskListFilter{Limit: 20})
	if err != nil || len(list) != 0 {
		t.Fatalf("expected 0 tasks after reconcile clear, got %+v (err=%v)", list, err)
	}
}

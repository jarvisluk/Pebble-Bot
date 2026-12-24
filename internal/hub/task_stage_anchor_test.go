package hub

import (
	"path/filepath"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
)

func TestAppendTaskStageCardPreservesTaskCreatedAt(t *testing.T) {
	t.Parallel()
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
	t.Cleanup(func() { h.Close() })

	taskCreatedAt := "2026-12-24T10:00:00.000Z"
	userCreatedAt := "2026-12-24T10:05:00.000Z"
	if _, err := store.AppendMessage(state.ChatMessage{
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

	msgs, err := store.ListMessages("forge", 20)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	var stageMsg *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "stage" && msgs[i].Stage != nil && msgs[i].Stage.TaskID == "tsk_anchor_1" {
			stageMsg = &msgs[i]
			break
		}
	}
	if stageMsg == nil {
		t.Fatalf("expected persisted stage card for task tsk_anchor_1, got %d messages", len(msgs))
	}
	wantTS, err := time.Parse(time.RFC3339Nano, taskCreatedAt)
	if err != nil {
		t.Fatalf("parse wantTS: %v", err)
	}
	gotTS, err := time.Parse(time.RFC3339Nano, stageMsg.CreatedAt)
	if err != nil {
		t.Fatalf("parse gotTS %q: %v", stageMsg.CreatedAt, err)
	}
	if !gotTS.Equal(wantTS) {
		t.Fatalf("expected stage card CreatedAt=%s, got %s", wantTS.Format(time.RFC3339Nano), gotTS.Format(time.RFC3339Nano))
	}
	if len(msgs) >= 2 && msgs[0].Role != "stage" {
		t.Fatalf("expected stage card anchored before later user message, got order: %s, %s", msgs[0].Role, msgs[1].Role)
	}
}

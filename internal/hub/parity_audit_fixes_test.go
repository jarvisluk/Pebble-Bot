package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/state"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestParityUpdateTaskStageCardPublishesToEventLogAndSync(t *testing.T) {
	t.Parallel()
	h, _ := newMeshSyncTestHub(t, `{"bots":[{"id":"a","name":"Bot A","harness":"fake"}]}`)
	var mu sync.Mutex
	var syncHits []struct{ kind, id string }
	h.SetOnLocalSyncChange(func(kind, msgID string) {
		mu.Lock()
		syncHits = append(syncHits, struct{ kind, id string }{kind, msgID})
		mu.Unlock()
	})
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	cardMsg, err := h.store.AppendMessage(state.ChatMessage{
		BotID: "a",
		Role:  "stage",
		From:  "a",
		Text:  "stage",
		Stage: &state.StageRef{
			TaskID:   "task-123",
			Subtitle: "running",
		},
	})
	tbMust(t, err)

	h.syncTaskStageCardFromEvent(Event{
		Type:  "task_updated",
		BotID: "a",
		Payload: state.BotTask{
			ID:     "task-123",
			BotID:  "a",
			Status: state.TaskStatusCompleted,
		},
	})

	deadline := time.After(500 * time.Millisecond)
	sawUpdate := false
	for !sawUpdate {
		select {
		case ev := <-evCh:
			if ev.Type == "message_updated" && ev.BotID == "a" {
				sawUpdate = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for message_updated SSE event")
		}
	}

	mu.Lock()
	foundSync := false
	for _, hit := range syncHits {
		if hit.kind == "messages" && hit.id == cardMsg.ID {
			foundSync = true
			break
		}
	}
	mu.Unlock()
	if !foundSync {
		t.Fatalf("expected notifyLocalSyncChange(messages, %s), got %+v", cardMsg.ID, syncHits)
	}
}

func TestParityCollectDreamMessagesDeduplicatesAgentReply(t *testing.T) {
	t.Parallel()
	h, _ := newMeshSyncTestHub(t, `{"bots":[{"id":"a","name":"Bot A","harness":"fake"}]}`)
	sess, err := h.store.EnsureActiveSession("a", "fake", "model-x")
	tbMust(t, err)

	// Turn 1: has BOTH assistant and legacy agent_reply -> agent_reply must be skipped.
	_, err = h.store.AppendMessage(state.ChatMessage{
		BotID: "a", SessionID: sess.ID, Turn: 1, Role: "user", From: "user", Text: "hello turn 1",
	})
	tbMust(t, err)
	_, err = h.store.AppendMessage(state.ChatMessage{
		BotID: "a", SessionID: sess.ID, Turn: 1, Role: "assistant", From: "a", Text: "canonical assistant reply",
	})
	tbMust(t, err)
	_, err = h.store.AppendMessage(state.ChatMessage{
		BotID: "a", SessionID: sess.ID, Turn: 1, Role: "agent_reply", From: "a", Text: "duplicate legacy reply",
	})
	tbMust(t, err)

	// Turn 2: ONLY agent_reply (no assistant row) -> must be kept.
	_, err = h.store.AppendMessage(state.ChatMessage{
		BotID: "a", SessionID: sess.ID, Turn: 2, Role: "agent_reply", From: "a", Text: "legacy-only reply",
	})
	tbMust(t, err)

	excerpts, _, _, _, count := h.collectDreamMessages("a", 0)
	if count != 3 {
		t.Fatalf("expected 3 deduplicated messages (user, assistant, legacy-only agent_reply), got %d (excerpts=%v)", count, excerpts)
	}
	joined := strings.Join(excerpts, "\n")
	if strings.Contains(joined, "duplicate legacy reply") {
		t.Fatalf("expected duplicate agent_reply to be excluded, got:\n%s", joined)
	}
	if !strings.Contains(joined, "canonical assistant reply") {
		t.Fatalf("expected canonical assistant reply to be present, got:\n%s", joined)
	}
	if !strings.Contains(joined, "legacy-only reply") {
		t.Fatalf("expected legacy-only agent_reply to be preserved, got:\n%s", joined)
	}
}

func TestParityPostTurnDividerTimestampAndRotationUID(t *testing.T) {
	t.Parallel()
	h, _ := newMeshSyncTestHub(t, `{"bots":[{"id":"a","name":"Bot A","harness":"fake"}]}`)
	sess, err := h.store.EnsureActiveSession("a", "fake", "model-x")
	tbMust(t, err)

	t0 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	tReply := t0.Add(2 * time.Second)
	tQueued := t0.Add(3 * time.Second)
	tNow := t0.Add(5 * time.Second)
	h.setNowFunc(func() time.Time { return tNow })

	_, err = h.store.AppendMessage(state.ChatMessage{
		BotID: "a", SessionID: sess.ID, Turn: 1, Role: "user", From: "user", Text: "first prompt",
		CreatedAt: t0.Format(state.FixedWidthUTCFormat),
	})
	tbMust(t, err)
	_, err = h.store.AppendMessage(state.ChatMessage{
		BotID: "a", SessionID: sess.ID, Turn: 1, Role: "assistant", From: "a", Text: "first answer",
		CreatedAt: tReply.Format(state.FixedWidthUTCFormat),
	})
	tbMust(t, err)
	// Simulate a queued next user message appended before the post-turn compaction divider.
	_, err = h.store.AppendMessage(state.ChatMessage{
		BotID: "a", SessionID: sess.ID, Turn: 2, Role: "user", From: "user", Text: "queued next prompt",
		CreatedAt: tQueued.Format(state.FixedWidthUTCFormat),
	})
	tbMust(t, err)

	gotTS := postTurnDividerTimestamp(h.store, "a", sess.ID, 1, tNow)
	wantTS := tQueued.Add(-time.Millisecond).Format(state.FixedWidthUTCFormat)
	if gotTS != wantTS {
		t.Fatalf("postTurnDividerTimestamp = %q, want %q", gotTS, wantTS)
	}

	// Verify finishAutoCompact anchors divider before queued message and populates DividerMsgUID in rotation_json.
	sess.TurnCount = 1
	lane := h.lanes["a"]
	h.finishAutoCompact(lane, lane.bot, sess, cachewindow.Target{Harness: "fake", Provider: "p"}, "m", 100000, 30000, nil)

	var dividerUID, dividerCreatedAt, rotationJSON string
	err = h.store.DB().QueryRow(
		`SELECT msg_uid, created_at, rotation_json FROM messages WHERE bot_id = ? AND role = 'context_rotation' ORDER BY id DESC LIMIT 1`,
		"a",
	).Scan(&dividerUID, &dividerCreatedAt, &rotationJSON)
	if err != nil {
		t.Fatalf("expected context_rotation divider message to be stored: %v", err)
	}
	if dividerCreatedAt != wantTS {
		t.Fatalf("divider CreatedAt = %q, want %q (1ms before queued user message)", dividerCreatedAt, wantTS)
	}
	var rotDividerUID string
	err = h.store.DB().QueryRow(
		`SELECT divider_msg_uid FROM context_rotations WHERE bot_id = ? ORDER BY created_at DESC LIMIT 1`,
		"a",
	).Scan(&rotDividerUID)
	if err != nil {
		t.Fatalf("expected context_rotations row to be stored: %v", err)
	}
	if rotDividerUID != dividerUID {
		t.Fatalf("context_rotations.divider_msg_uid = %q, want %q", rotDividerUID, dividerUID)
	}
	if !strings.Contains(rotationJSON, `"reason":"auto_compact"`) {
		t.Fatalf("expected rotation_json to contain auto_compact record, got %s", rotationJSON)
	}
}

func TestParityNormalizeHubToolNameAndLiveTurn(t *testing.T) {
	t.Parallel()
	if got := normalizeHubToolName("   \r\n\t  "); got != "" {
		t.Fatalf("expected empty string for whitespace-only tool name, got %q", got)
	}
	if got := normalizeHubToolName("  Bash\n\t  git   status  "); got != "Bash git status" {
		t.Fatalf("unexpected whitespace collapse result: %q", got)
	}
	longCJK := strings.Repeat("工具", 70) // 140 runes
	got := normalizeHubToolName(longCJK)
	if !utf8.ValidString(got) {
		t.Fatalf("truncated tool name is not valid UTF-8: %q", got)
	}
	if utf8.RuneCountInString(got) != 120 {
		t.Fatalf("expected 120 runes, got %d (%q)", utf8.RuneCountInString(got), got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected ellipsis suffix, got %q", got)
	}

	h, _ := newMeshSyncTestHub(t, `{"bots":[{"id":"a","name":"Bot A","harness":"fake"}]}`)
	lane := h.lanes["a"]
	lane.liveMu.Lock()
	lane.live = &LiveTurnStatus{TurnID: "t1", SessionID: "s1", Turn: 1}
	lane.liveMu.Unlock()

	h.emitLiveToolStep(lane, "a", "   \n\t  ")
	h.emitLiveToolStep(lane, "a", "  Read\n  file.go ")

	lane.liveMu.Lock()
	toolCount := lane.live.ToolCount
	lastTool := lane.live.LastTool
	lane.liveMu.Unlock()
	if toolCount != 1 || lastTool != "Read file.go" {
		t.Fatalf("expected 1 normalized tool step 'Read file.go', got count=%d last=%q", toolCount, lastTool)
	}
}

func TestParityBuildCrashRecoveryPromptUTF8Safe(t *testing.T) {
	t.Parallel()
	// 3-byte CJK chars repeated so byte length > 600 and len-600 may land mid-rune.
	for _, prefix := range []string{"", "a", "ab"} {
		partial := prefix + strings.Repeat("中", 250)
		prompt := buildCrashRecoveryPrompt("continue", []string{"Bash"}, partial)
		if !utf8.ValidString(prompt) {
			t.Fatalf("prefix %q produced invalid UTF-8 in buildCrashRecoveryPrompt", prefix)
		}
		if !strings.Contains(prompt, "...") {
			t.Fatalf("expected ellipsis truncation for prefix %q", prefix)
		}
	}
}

func TestParityRoutineErrorAckTriggersPortableSync(t *testing.T) {
	t.Parallel()
	h, _ := newMeshSyncTestHub(t, `{"bots":[{"id":"a","name":"Bot A","harness":"fake","schedules":[{"id":"r1","cron":"0 * * * *","prompt":"ping"}]}]}`)
	var mu sync.Mutex
	var kinds []string
	h.SetOnLocalSyncChange(func(kind, _ string) {
		mu.Lock()
		kinds = append(kinds, kind)
		mu.Unlock()
	})

	if _, err := h.AckRoutineError("a", "r1"); err != nil {
		t.Fatalf("AckRoutineError: %v", err)
	}
	if err := h.ClearRoutineErrorAck("a", "r1"); err != nil {
		t.Fatalf("ClearRoutineErrorAck: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(kinds) != 2 || kinds[0] != "portable" || kinds[1] != "portable" {
		t.Fatalf("expected 2 portable sync notifications, got %+v", kinds)
	}
}

func TestParityMarkLaneMessagesBotReadEnqueuesEventLog(t *testing.T) {
	t.Parallel()
	h, _ := newMeshSyncTestHub(t, `{"bots":[{"id":"a","name":"Bot A","harness":"fake"}]}`)
	var mu sync.Mutex
	var syncHits []struct{ kind, id string }
	h.SetOnLocalSyncChange(func(kind, msgID string) {
		mu.Lock()
		syncHits = append(syncHits, struct{ kind, id string }{kind, msgID})
		mu.Unlock()
	})
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	msg, err := h.store.AppendMessage(state.ChatMessage{
		BotID:      "a",
		Role:       "user",
		From:       "user",
		Text:       "hello",
		OriginHost: h.HostID(),
	})
	tbMust(t, err)

	h.markLaneMessagesBotRead([]string{msg.ID})

	deadline := time.After(500 * time.Millisecond)
	sawUpdate := false
	for !sawUpdate {
		select {
		case ev := <-evCh:
			if ev.Type == "message_updated" && ev.BotID == "a" {
				sawUpdate = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for message_updated SSE event from markLaneMessagesBotRead")
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(syncHits) == 0 || syncHits[0].kind != "messages" || syncHits[0].id != msg.ID {
		t.Fatalf("expected messages sync notify for %s, got %+v", msg.ID, syncHits)
	}
}

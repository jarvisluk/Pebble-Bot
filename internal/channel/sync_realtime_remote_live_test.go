package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"encoding/json"
	"testing"
	"time"
)

func TestBroadcastSyncedAssistantClearsRemoteLiveBotAndEmitsIdleStatus(t *testing.T) {
	t.Parallel()
	rawCfg := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "sync": {"autoSync": false}
}`
	h, srv, _ := setupRealtimeSyncNode(t, "node-b", rawCfg)
	startedAt := time.Now().UTC().Add(-2 * time.Second)
	startedMs := startedAt.UnixMilli()

	// Seed an active remote live turn on node-b (normally held up to 15s TTL).
	h.ApplyRemoteLiveBotState(hub.RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		UpdatedAt:  startedMs,
		LiveTurn: &hub.LiveTurnStatus{
			TurnID:    "ses-1:2:" + time.UnixMilli(startedMs).Format("20060102"),
			SessionID: "ses-1",
			Turn:      2,
			StartedAt: startedMs,
			Text:      "streaming reply...",
		},
	})
	stsBefore, err := h.Status("alpha")
	tbMust(t, err)
	if len(stsBefore) != 1 || !stsBefore[0].Busy || stsBefore[0].LiveTurn == nil {
		t.Fatalf("expected active remote live bot before sync, got %+v", stsBefore)
	}

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// Non-matching messages must NOT prematurely clear the active remote live turn:
	// 1. User message
	// 2. Assistant message from a different originHost
	// 3. Assistant message from a different session
	// 4. Assistant message from an older turn
	// 5. Assistant message created >1s before the active liveTurn started (e.g. earlier steer epoch)
	nonMatching := []state.ChatMessage{
		{ID: "m_user", BotID: "alpha", Role: "user", OriginHost: "node-a", SessionID: "ses-1", Turn: 2, Text: "hi", CreatedAt: startedAt.Add(100 * time.Millisecond).Format(time.RFC3339Nano)},
		{ID: "m_other_host", BotID: "alpha", Role: "assistant", OriginHost: "node-c", SessionID: "ses-1", Turn: 2, Text: "other", CreatedAt: startedAt.Add(200 * time.Millisecond).Format(time.RFC3339Nano)},
		{ID: "m_other_sess", BotID: "alpha", Role: "assistant", OriginHost: "node-a", SessionID: "ses-old", Turn: 2, Text: "old sess", CreatedAt: startedAt.Add(300 * time.Millisecond).Format(time.RFC3339Nano)},
		{ID: "m_old_turn", BotID: "alpha", Role: "assistant", OriginHost: "node-a", SessionID: "ses-1", Turn: 1, Text: "turn 1", CreatedAt: startedAt.Add(400 * time.Millisecond).Format(time.RFC3339Nano)},
		{ID: "m_pre_start", BotID: "alpha", Role: "assistant", OriginHost: "node-a", SessionID: "ses-1", Turn: 2, Text: "stale epoch", CreatedAt: startedAt.Add(-3 * time.Second).Format(time.RFC3339Nano)},
	}
	srv.broadcastSyncedMessages(nonMatching, nil, []string{"alpha"}, len(nonMatching))

	stsStillBusy, err := h.Status("alpha")
	tbMust(t, err)
	if len(stsStillBusy) != 1 || !stsStillBusy[0].Busy || stsStillBusy[0].LiveTurn == nil {
		t.Fatalf("non-matching synced messages cleared active remote live bot: %+v", stsStillBusy)
	}

	// Drain events from the non-matching batch.
drainLoop:
	for {
		select {
		case <-evCh:
		default:
			break drainLoop
		}
	}

	// Now deliver the matching terminal assistant message via broadcastSyncedMessages.
	finalMsg := state.ChatMessage{
		ID:         "m_final_2",
		BotID:      "alpha",
		Role:       "assistant",
		From:       "bot:alpha",
		OriginHost: "node-a",
		SessionID:  "ses-1",
		Turn:       2,
		Text:       "final durable reply",
		CreatedAt:  startedAt.Add(1500 * time.Millisecond).Format(time.RFC3339Nano),
	}
	srv.broadcastSyncedMessages([]state.ChatMessage{finalMsg}, nil, []string{"alpha"}, 1)

	stsAfter, err := h.Status("alpha")
	tbMust(t, err)
	if len(stsAfter) != 1 || stsAfter[0].Busy || stsAfter[0].LiveTurn != nil {
		t.Fatalf("expected remoteLiveBots cleared immediately after synced assistant message, got busy=%v liveTurn=%+v", stsAfter[0].Busy, stsAfter[0].LiveTurn)
	}

	// Verify SSE order: "message" must arrive before idle "bot_status".
	var evOrder []string
	var idleStatus *hub.BotStatus
	deadline := time.After(2 * time.Second)
	for len(evOrder) < 2 {
		select {
		case ev := <-evCh:
			if ev.BotID != "alpha" {
				continue
			}
			evOrder = append(evOrder, ev.Type)
			if ev.Type == "bot_status" {
				if st, ok := ev.Payload.(hub.BotStatus); ok {
					cp := st
					idleStatus = &cp
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for message + idle bot_status, got order=%v", evOrder)
		}
	}
	if evOrder[0] != "message" || evOrder[1] != "bot_status" {
		t.Fatalf("expected SSE order [message bot_status], got %v", evOrder)
	}
	if idleStatus == nil || idleStatus.Busy || idleStatus.LiveTurn != nil {
		t.Fatalf("expected idle bot_status payload, got %+v", idleStatus)
	}
}

func TestApplyRemoteLiveMessageDuplicateStillClearsStaleRemoteLive(t *testing.T) {
	t.Parallel()
	rawCfg := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "sync": {"autoSync": false}
}`
	h, srv, _ := setupRealtimeSyncNode(t, "node-b", rawCfg)
	startedAt := time.Now().UTC().Add(-time.Second)

	msg := state.ChatMessage{
		ID:         "m_dup_final",
		BotID:      "alpha",
		Role:       "assistant",
		From:       "bot:alpha",
		OriginHost: "node-a",
		SessionID:  "ses-dup",
		Turn:       1,
		Text:       "done",
		CreatedAt:  startedAt.Add(500 * time.Millisecond).Format(time.RFC3339Nano),
	}
	raw, err := json.Marshal(msg)
	tbMust(t, err)

	// First arrival persists the message.
	srv.applyRemoteLiveMessage("node-a", raw)

	// Simulate an out-of-order live status briefly reviving remoteLiveBots for the same turn.
	h.ApplyRemoteLiveBotState(hub.RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		UpdatedAt:  startedAt.UnixMilli(),
		LiveTurn: &hub.LiveTurnStatus{
			TurnID:    "ses-dup:1:100",
			SessionID: "ses-dup",
			Turn:      1,
			StartedAt: startedAt.UnixMilli(),
			Text:      "done",
		},
	})

	// Second arrival sees Affected==0 but must still clear stale remoteLiveBots.
	srv.applyRemoteLiveMessage("node-a", raw)

	sts, err := h.Status("alpha")
	tbMust(t, err)
	if len(sts) != 1 || sts[0].Busy || sts[0].LiveTurn != nil {
		t.Fatalf("expected duplicate applyRemoteLiveMessage to clear stale remoteLiveBots, got busy=%v liveTurn=%+v", sts[0].Busy, sts[0].LiveTurn)
	}
}

func TestSettledRemoteLiveBlocksStaleBusyResurrectionAndAllowsNextTurn(t *testing.T) {
	t.Parallel()
	rawCfg := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ],
  "sync": {"autoSync": false}
}`
	h, srv, _ := setupRealtimeSyncNode(t, "node-b", rawCfg)
	startedAt := time.Now().UTC().Add(-2 * time.Second)
	startedMs := startedAt.UnixMilli()

	// Seed active remote live turn 1 on node-b.
	h.ApplyRemoteLiveBotState(hub.RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		UpdatedAt:  startedMs,
		Session:    &state.SessionRecord{ID: "ses-race", TurnCount: 1},
		LiveTurn: &hub.LiveTurnStatus{
			TurnID:    "ses-race:1:100",
			SessionID: "ses-race",
			Turn:      1,
			StartedAt: startedMs,
			Text:      "working",
		},
	})

	// Synced terminal assistant message clears remoteLiveBots and records settled mark.
	finalMsg := state.ChatMessage{
		ID:         "m_race_1",
		BotID:      "alpha",
		Role:       "assistant",
		From:       "bot:alpha",
		OriginHost: "node-a",
		SessionID:  "ses-race",
		Turn:       1,
		Text:       "done",
		CreatedAt:  startedAt.Add(time.Second).Format(time.RFC3339Nano),
	}
	srv.broadcastSyncedMessages([]state.ChatMessage{finalMsg}, nil, []string{"alpha"}, 1)

	// Late out-of-order teardown status (Busy=true, LiveTurn=nil) for the settled turn must NOT resurrect busy.
	h.ApplyRemoteLiveBotState(hub.RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		UpdatedAt:  startedMs + 500,
		Session:    &state.SessionRecord{ID: "ses-race", TurnCount: 1},
		LiveTurn:   nil,
	})
	// Late out-of-order live status with the settled turn's LiveTurn must also NOT resurrect busy.
	h.ApplyRemoteLiveBotState(hub.RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		UpdatedAt:  startedMs + 600,
		Session:    &state.SessionRecord{ID: "ses-race", TurnCount: 1},
		LiveTurn: &hub.LiveTurnStatus{
			TurnID:    "ses-race:1:100",
			SessionID: "ses-race",
			Turn:      1,
			StartedAt: startedMs,
			Text:      "working",
		},
	})

	stsIdle, err := h.Status("alpha")
	tbMust(t, err)
	if len(stsIdle) != 1 || stsIdle[0].Busy || stsIdle[0].LiveTurn != nil {
		t.Fatalf("expected stale teardown/live statuses for settled turn to be dropped, got busy=%v liveTurn=%+v", stsIdle[0].Busy, stsIdle[0].LiveTurn)
	}

	// Genuine next turn (turn 2) MUST clear the settled mark and activate normally.
	h.ApplyRemoteLiveBotState(hub.RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		UpdatedAt:  startedMs + 1500,
		Session:    &state.SessionRecord{ID: "ses-race", TurnCount: 2},
		LiveTurn: &hub.LiveTurnStatus{
			TurnID:    "ses-race:2:200",
			SessionID: "ses-race",
			Turn:      2,
			StartedAt: startedMs + 1500,
			Text:      "turn 2 started",
		},
	})

	stsNext, err := h.Status("alpha")
	tbMust(t, err)
	if len(stsNext) != 1 || !stsNext[0].Busy || stsNext[0].LiveTurn == nil || stsNext[0].LiveTurn.Turn != 2 {
		t.Fatalf("expected turn 2 to activate after turn 1 settled, got %+v", stsNext[0])
	}
}

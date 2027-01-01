package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"path/filepath"
	"testing"
)

func TestEmitLiveRetryBroadcastAndClear(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots:        []config.BotConfig{{ID: "bot-retry", Name: "Retry", Workspace: filepath.Join(tmp, "workspaces", "bot-retry"), Harness: "agy", Model: "m1"}},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	subID, ch := h.Subscribe()
	defer h.Unsubscribe(subID)

	lane := &botLane{
		live: &LiveTurnStatus{
			TurnID:    "t-retry-1",
			SessionID: "s-1",
			Turn:      1,
			StartedAt: 1000,
		},
	}
	lane.bot.ID = "bot-retry"

	h.emitLiveRetry(lane, harness.RetryNotice{Attempt: 2, Reason: "EOF", DelayMs: 1500})
	if lane.live.Retry == nil || lane.live.Retry.Attempt != 2 || lane.live.Retry.Reason != "EOF" {
		t.Fatalf("expected Retry set on live turn, got %+v", lane.live.Retry)
	}

	// Duplicate should not broadcast again.
	h.emitLiveRetry(lane, harness.RetryNotice{Attempt: 2, Reason: "EOF", DelayMs: 1500})
	// Clear should broadcast with nil Retry.
	h.emitLiveRetry(lane, harness.RetryNotice{})
	if lane.live.Retry != nil {
		t.Fatalf("expected Retry cleared, got %+v", lane.live.Retry)
	}

	var events []Event
	for {
		select {
		case evt := <-ch:
			if evt.Type == "turn_retry" {
				events = append(events, evt)
			}
		default:
			goto done
		}
	}
done:
	if len(events) != 2 {
		t.Fatalf("expected 2 turn_retry events (set + clear), got %d", len(events))
	}
	p0, ok := events[0].Payload.(liveTurnRetryPayload)
	if !ok || p0.Retry == nil || p0.Retry.Attempt != 2 || p0.Retry.Reason != "EOF" || p0.Retry.DelayMs != 1500 {
		t.Fatalf("unexpected first turn_retry payload: %#v", events[0].Payload)
	}
	p1, ok := events[1].Payload.(liveTurnRetryPayload)
	if !ok || p1.Retry != nil {
		t.Fatalf("unexpected clear turn_retry payload: %#v", events[1].Payload)
	}
}

func TestApplyTurnRetryDelta(t *testing.T) {
	lt := &LiveTurnStatus{TurnID: "t-1"}
	lt.ApplyTurnRetryDelta(LiveTurnRetryDelta{
		TurnID: "t-1",
		Retry:  &LiveTurnRetry{Attempt: 3, Reason: "Unavailable", DelayMs: 2000},
	})
	if lt.Retry == nil || lt.Retry.Attempt != 3 || lt.Retry.Reason != "Unavailable" {
		t.Fatalf("expected retry set, got %+v", lt.Retry)
	}
	lt.ApplyTurnRetryDelta(LiveTurnRetryDelta{TurnID: "t-1", Retry: nil})
	if lt.Retry != nil {
		t.Fatalf("expected retry cleared, got %+v", lt.Retry)
	}
}

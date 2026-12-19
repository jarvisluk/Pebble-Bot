package hub

import (
	"encoding/json"
	"testing"
	"time"

	"bot-hub/internal/state"
)

func TestLookupRemoteTaskOriginAndExpiry(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	h := &Hub{
		remoteLiveTasks: map[string]*remoteLiveTaskEntry{
			"tsk_remote_1": {
				originHost: "host-b",
				task:       state.BotTask{ID: "tsk_remote_1", Status: state.TaskStatusRunning},
				expiresAt:  now.Add(15 * time.Second),
			},
			"tsk_expired": {
				originHost: "host-c",
				task:       state.BotTask{ID: "tsk_expired", Status: state.TaskStatusRunning},
				expiresAt:  now.Add(-1 * time.Second),
			},
		},
	}
	nowFn := func() time.Time { return now }
	h.nowFunc.Store(&nowFn)

	if origin, ok := h.LookupRemoteTaskOrigin("tsk_remote_1"); !ok || origin != "host-b" {
		t.Fatalf("LookupRemoteTaskOrigin(tsk_remote_1) = (%q, %v), want (host-b, true)", origin, ok)
	}
	if origin, ok := h.LookupRemoteTaskOrigin("tsk_expired"); ok || origin != "" {
		t.Fatalf("LookupRemoteTaskOrigin(tsk_expired) = (%q, %v), want empty/false", origin, ok)
	}
	if origin, ok := h.LookupRemoteTaskOrigin("tsk_missing"); ok || origin != "" {
		t.Fatalf("LookupRemoteTaskOrigin(tsk_missing) = (%q, %v), want empty/false", origin, ok)
	}
}

func TestIsCrossNodeLiveEventIncludesWakeupStopped(t *testing.T) {
	if !IsCrossNodeLiveEvent("wakeup_stopped") {
		t.Fatal("expected wakeup_stopped to be a cross-node live event")
	}
}

func TestApplyRemoteLiveEventInvalidPayloadsDoNotPanic(t *testing.T) {
	h := &Hub{}
	h.ApplyRemoteLiveEvent("host-b", "secret_requests", "", json.RawMessage("{invalid"))
	h.ApplyRemoteLiveEvent("host-b", "wakeup_stopped", "", json.RawMessage("{invalid"))
}

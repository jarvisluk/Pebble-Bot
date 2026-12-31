package push

import (
	"bot-hub/internal/state"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLiveActivityCleanupOnRemoteHostOffline verifies that when a remote host
// goes offline, APNs Live Activities are immediately ended (with immediate
// dismissal) when no other online host has busy bots, and downgraded with an
// update when another online host still has active bots.
func TestLiveActivityCleanupOnRemoteHostOffline(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	// Seed a synced iOS Live Activity token (even without live bot events yet,
	// simulating a surviving host that synced the token over EventLog).
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-ha",
		Platform:               "ios",
		Env:                    "sandbox",
		BundleID:               "local.pebble.mobile",
		PushToken:              "push-tok-ha",
		LiveActivityStartToken: "start-tok-ha",
		Enabled:                true,
	}))
	tbMust(t, store.SetPushActivityToken("iphone-ha", unifiedBotActivityKey, "act-synced-1"))

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 2*time.Minute
	defer mgr.Close()

	clock := time.Date(2027, 1, 1, 0, 30, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }

	// Case 1: Only Acer had a busy bot (and clone). Acer goes offline -> immediate APNs end!
	mgr.processEvent(rawEvent{
		Type: "remote_host_offline",
		Payload: remoteHostOfflinePayload{
			HostID:         "acer",
			ClearedBotIDs:  []string{"forge"},
			ClearedTaskIDs: []string{"tsk_acer_1"},
		},
	})
	reqs := sender.list()
	if len(reqs) == 0 {
		t.Fatal("expected immediate APNs Live Activity end when offline host cleared synced token")
	}
	endReq := reqs[len(reqs)-1]
	endPl, ok := endReq.Payload.(APNSPayload)
	if !ok || endReq.PushType != "liveactivity" || endPl.APS.Event != "end" {
		t.Fatalf("expected liveactivity end push, got type=%q payload=%+v", endReq.PushType, endReq.Payload)
	}
	if endPl.APS.DismissalDate != clock.Unix() {
		t.Fatalf("expected immediate dismissal-date=%d, got %d", clock.Unix(), endPl.APS.DismissalDate)
	}

	// Case 2: Both local ("alpha") and remote ("beta" on acer) are busy.
	// Acer goes offline -> downgrade update showing only "alpha" (not zombie "beta").
	tbMust(t, store.SetPushActivityToken("iphone-ha", unifiedBotActivityKey, "act-synced-2"))
	mgr.processEvent(rawEvent{
		Type:  "bot_status",
		BotID: "alpha",
		Payload: map[string]any{
			"id":   "alpha",
			"name": "Alpha",
			"busy": true,
		},
	})
	mgr.processEvent(rawEvent{
		Type:  "bot_status",
		BotID: "beta",
		Payload: map[string]any{
			"id":   "beta",
			"name": "Beta",
			"busy": true,
		},
	})
	beforeCount := len(sender.list())
	mgr.processEvent(rawEvent{
		Type: "remote_host_offline",
		Payload: remoteHostOfflinePayload{
			HostID:        "acer",
			ClearedBotIDs: []string{"beta"},
		},
	})
	reqs = sender.list()
	if len(reqs) <= beforeCount {
		t.Fatalf("expected downgrade update push after partial host offline, before=%d after=%d", beforeCount, len(reqs))
	}
	updPl, ok := reqs[len(reqs)-1].Payload.(APNSPayload)
	if !ok || updPl.APS.Event != "update" || updPl.APS.ContentState == nil {
		t.Fatalf("expected liveactivity downgrade update, got %+v", reqs[len(reqs)-1].Payload)
	}
	if updPl.APS.ContentState.TotalActiveBots != 1 || updPl.APS.ContentState.BotID != "alpha" {
		t.Fatalf("expected TotalActiveBots=1 BotID=alpha after removing beta, got %+v", updPl.APS.ContentState)
	}
}

// TestBackgroundSubTaskFailuresDoNotPushDirectlyToLockScreen verifies P0 Rule 1:
// ordinary background sub-task failures (including dependency cascade errors)
// are handed back to the main Bot and NEVER pushed directly to the user's phone.
func TestBackgroundSubTaskFailuresDoNotPushDirectlyToLockScreen(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-rule1",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "push-tok-rule1",
		Enabled:   true,
	}))

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()

	errorsToEmit := []string{
		"exit status 1: go test failed",
		"dependency task tsk_1798734287528_174_6452dc08 failed",
		"dependency task tsk_1798734289068_175_e62ed990 failed",
		"context deadline exceeded",
		"remote peer disconnected",
		"command timed out after 300s",
		"merge conflict in main.go",
		"lint check failed",
		"compile error: undefined foo",
		"dependency task tsk_999 failed",
	}
	for i, errMsg := range errorsToEmit {
		mgr.processEvent(rawEvent{
			Type:  "task_completed",
			BotID: "forge",
			Payload: map[string]any{
				"id":       "tsk_bg_" + string(rune('a'+i)),
				"botId":    "forge",
				"kind":     "worker",
				"title":    "Background worker",
				"status":   "failed",
				"deviceId": "acer",
				"harness":  "agy",
				"error":    errMsg,
			},
		})
	}

	for _, req := range sender.list() {
		if req.PushType == "alert" {
			t.Fatalf("expected 0 lock-screen alert pushes for background sub-task failures, got %+v", req)
		}
	}
}

// TestSameHostAuthFailureStormFoldsIntoSingleHumanAlert verifies P0 Rule 2:
// a storm of 15 tasks failing with `agy acp session/new error (-32000): Authentication required`
// on host `acer` folds into at most ONE human-friendly lock-screen alert with
// zero raw RPC error codes and zero internal `tsk_...` IDs.
func TestSameHostAuthFailureStormFoldsIntoSingleHumanAlert(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-rule2",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "push-tok-rule2",
		Enabled:   true,
	}))

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()

	clock := time.Date(2027, 1, 1, 0, 27, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }

	for i := 0; i < 15; i++ {
		clock = clock.Add(2 * time.Second)
		mgr.processEvent(rawEvent{
			Type:  "task_completed",
			BotID: "forge",
			Payload: map[string]any{
				"id":       "tsk_1798734289000_" + string(rune('a'+i)),
				"botId":    "forge",
				"kind":     "worker",
				"title":    "Forge task",
				"status":   "failed",
				"deviceId": "acer",
				"harness":  "agy",
				"error":    "agy acp session/new error (-32000): Authentication required for tsk_1798734289000",
			},
		})
	}

	var alerts []SendRequest
	for _, req := range sender.list() {
		if req.PushType == "alert" {
			alerts = append(alerts, req)
		}
	}
	if len(alerts) != 1 {
		t.Fatalf("expected 15 auth failures to fold into exactly 1 alert, got %d: %+v", len(alerts), alerts)
	}
	pl, ok := alerts[0].Payload.(APNSPayload)
	if !ok || pl.APS.Alert == nil {
		t.Fatalf("expected APNSPayload with Alert, got %+v", alerts[0].Payload)
	}
	combined := pl.APS.Alert.Title + " " + pl.APS.Alert.Body
	for _, forbidden := range []string{"-32000", "session/new", "acp", "tsk_"} {
		if strings.Contains(strings.ToLower(combined), strings.ToLower(forbidden)) {
			t.Fatalf("lock-screen alert leaked raw internal error/id %q in %q", forbidden, combined)
		}
	}
	if !strings.Contains(strings.ToLower(combined), "sign in") && !strings.Contains(strings.ToLower(combined), "re-authorize") {
		t.Fatalf("expected human-friendly re-authorization guidance, got %q", combined)
	}
}

func TestSanitizeUserFacingErrorSummaryStripsRPCCodesAndInternalIDs(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
	}{
		{name: "json_rpc_fallback", raw: "upstream backend failed (-32603): internal server error"},
		{name: "bare_json_rpc_code", raw: "JSON-RPC -32001: unexpected transport failure"},
		{name: "internal_ripple_id", raw: "failed while coordinating rpl_1798734283687_96947437 (-32099)"},
		{name: "internal_task_id", raw: "worker tsk_1798734289000_01_abc exited with exit status 2"},
	}
	for _, tc := range cases {
		got := sanitizeUserFacingErrorSummary(tc.raw)
		if strings.TrimSpace(got) == "" {
			t.Fatalf("%s: expected non-empty sanitized summary", tc.name)
		}
		for _, forbidden := range []string{"-32603", "-32001", "-32099", "tsk_", "rpl_", "json-rpc", "exit status"} {
			if strings.Contains(strings.ToLower(got), forbidden) {
				t.Fatalf("%s: sanitized summary %q leaked %q", tc.name, got, forbidden)
			}
		}
	}
}

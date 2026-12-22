package push

import (
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestManagerProjectDivergedAlertAndDedup(t *testing.T) {
	t.Parallel()

	if !isPushRelevantEvent("project_diverged") {
		t.Fatal("expected project_diverged to be push-relevant")
	}

	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-1",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "push-tok",
		Enabled:   true,
	}))

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()

	var mu sync.Mutex
	seenKeys := make(map[string]time.Duration)
	mgr.SetAlertDedup(func(_ context.Context, dedupKey string, window time.Duration) bool {
		mu.Lock()
		defer mu.Unlock()
		if _, exists := seenKeys[dedupKey]; exists {
			return false
		}
		seenKeys[dedupKey] = window
		return true
	})

	payload := map[string]any{
		"projectId":     "proj-1",
		"projectName":   "Bot Hub",
		"branches":      []string{"dev", "main"},
		"divergedPeers": []string{"macmini", "predator"},
		"fingerprint":   "fp-abc123",
	}

	mgr.processEvent(rawEvent{Type: "project_diverged", Payload: payload})
	reqs := sender.list()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 push request, got %d", len(reqs))
	}
	req := reqs[0]
	tbFailIf(t, req.PushType != PushTypeAlert || req.CollapseID != "project-diverged-proj-1", "unexpected request metadata: %+v", req)

	pl, ok := req.Payload.(APNSPayload)
	if !ok || pl.APS.Alert == nil {
		t.Fatalf("expected APNSPayload with alert, got %+v", req.Payload)
	}
	tbFailIf(t, pl.Kind != "project_diverged", "expected kind=project_diverged, got %q", pl.Kind)
	tbFailIf(t, pl.DeepLink != "pebble://settings/projects", "expected deepLink=pebble://settings/projects, got %q", pl.DeepLink)
	tbFailIf(t, pl.APS.InterruptionLevel != "active", "expected active interruption level, got %q", pl.APS.InterruptionLevel)
	tbFailIf(t, pl.APS.Alert.Title != "Repo sync diverged: Bot Hub", "unexpected title: %q", pl.APS.Alert.Title)
	tbFailIf(t, pl.APS.Alert.Body != "Branches: dev, main (macmini, predator)", "unexpected body: %q", pl.APS.Alert.Body)

	mu.Lock()
	gotWindow, ok := seenKeys["project_diverged:proj-1:fp-abc123"]
	mu.Unlock()
	tbFailIf(t, !ok || gotWindow != projectDivergedDedupWindow, "expected dedup key with 24h window, got ok=%v window=%v", ok, gotWindow)

	// Duplicate event with the same fingerprint is suppressed by Mesh alert dedup.
	mgr.processEvent(rawEvent{Type: "project_diverged", Payload: payload})
	tbFailIf(t, len(sender.list()) != 1, "expected duplicate fingerprint push to be suppressed, got %d", len(sender.list()))

	// Invalid payloads (missing projectId or empty branches) are ignored.
	mgr.processEvent(rawEvent{Type: "project_diverged", Payload: map[string]any{"projectId": "", "branches": []string{"main"}}})
	mgr.processEvent(rawEvent{Type: "project_diverged", Payload: map[string]any{"projectId": "proj-1", "branches": []string{}}})
	tbFailIf(t, len(sender.list()) != 1, "expected invalid payloads to be ignored, got %d", len(sender.list()))
}

package push

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func boolPtr(v bool) *bool { return &v }

func TestManagerPushCategoryTogglesAndSystemAlerts(t *testing.T) {
	t.Parallel()

	for _, evtType := range []string{"project_sync_failed", "task_paused_quota", "mesh_join_request"} {
		if !isPushRelevantEvent(evtType) {
			t.Fatalf("expected %q to be push-relevant", evtType)
		}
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

	// 1. project_sync_failed dispatches with ProjectSync category enabled by default.
	mgr.processEvent(rawEvent{
		Type: "project_sync_failed",
		Payload: map[string]any{
			"projectId":   "proj-1",
			"projectName": "Bot Hub",
			"failures":    3,
			"error":       "auth failed",
		},
	})
	reqs := sender.list()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 push for project_sync_failed, got %d", len(reqs))
	}
	pl, _ := reqs[0].Payload.(APNSPayload)
	tbFailIf(t, pl.Kind != "project_sync_failed" || pl.DeepLink != "pebble://settings/projects", "unexpected project_sync_failed payload: %+v", pl)

	// 2. task_paused_quota dispatches time-sensitive alert under Quota category.
	mgr.processEvent(rawEvent{
		Type:  "task_paused_quota",
		BotID: "alpha",
		Payload: map[string]any{
			"taskId":  "task-1",
			"botId":   "alpha",
			"harness": "claude",
			"model":   "sonnet",
			"error":   "HTTP 429 rate limited",
		},
	})
	reqs = sender.list()
	if len(reqs) != 2 {
		t.Fatalf("expected 2 pushes after task_paused_quota, got %d", len(reqs))
	}
	pl, _ = reqs[1].Payload.(APNSPayload)
	tbFailIf(t, pl.Kind != "task_paused_quota" || pl.APS.InterruptionLevel != "time-sensitive" || pl.DeepLink != "pebble://bot/alpha", "unexpected task_paused_quota payload: %+v", pl)

	// 3. mesh_join_request dispatches time-sensitive alert under SystemAndMesh category.
	mgr.processEvent(rawEvent{
		Type: "mesh_join_request",
		Payload: map[string]any{
			"id":      "ljr_abc123",
			"name":    "Mac Studio",
			"sasCode": "42-99-11",
			"status":  "pending",
		},
	})
	reqs = sender.list()
	if len(reqs) != 3 {
		t.Fatalf("expected 3 pushes after mesh_join_request, got %d", len(reqs))
	}
	pl, _ = reqs[2].Payload.(APNSPayload)
	tbFailIf(t, pl.Kind != "mesh_join_request" || pl.APS.InterruptionLevel != "time-sensitive" || pl.DeepLink != "pebble://settings/remote", "unexpected mesh_join_request payload: %+v", pl)

	// 4. Disabling specific categories suppresses matching alerts while leaving others enabled.
	mgr.SetCategories(config.PushCategoriesConfig{
		ProjectSync:   boolPtr(false),
		Quota:         boolPtr(false),
		SystemAndMesh: boolPtr(false),
	})
	before := len(sender.list())
	mgr.processEvent(rawEvent{
		Type: "project_diverged",
		Payload: map[string]any{
			"projectId":   "proj-2",
			"projectName": "Kit",
			"branches":    []string{"main"},
			"fingerprint": "fp-xyz",
		},
	})
	mgr.processEvent(rawEvent{
		Type:  "task_paused_quota",
		BotID: "alpha",
		Payload: map[string]any{
			"taskId": "task-2",
			"botId":  "alpha",
			"error":  "quota exhausted",
		},
	})
	mgr.processEvent(rawEvent{
		Type: "mesh_join_request",
		Payload: map[string]any{
			"id":     "ljr_blocked",
			"name":   "iPad",
			"status": "pending",
		},
	})
	tbFailIf(t, len(sender.list()) != before, "expected disabled categories to suppress alerts, got %d vs %d", len(sender.list()), before)

	// Manual quota_test bypasses category mute so user can still verify push delivery.
	ok := mgr.SendQuotaAlert(QuotaAlertOptions{
		Alert:      APSAlert{Title: "Quota alerts test", Body: "ok"},
		Kind:       "quota_test",
		CollapseID: "quota-test",
		DeepLink:   "pebble://settings/quota",
		DedupKey:   "quota_test:1",
	})
	tbFailIf(t, !ok || len(sender.list()) != before+1, "expected quota_test to bypass category mute")
}

type switchableErrorSender struct {
	mu   sync.Mutex
	mode string
	err  error
	reqs []SendRequest
}

func (s *switchableErrorSender) Mode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mode
}

func (s *switchableErrorSender) Send(_ context.Context, req SendRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, req)
	return s.err
}

func (s *switchableErrorSender) set(mode string, err error) {
	s.mu.Lock()
	s.mode = mode
	s.err = err
	s.mu.Unlock()
}

func TestSystemAlertPushDedupRecoveryAndLastPushError(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-sys",
		Platform:  "ios",
		Env:       "production",
		BundleID:  "local.pebble.mobile",
		PushToken: "tok-sys",
		Enabled:   true,
	}))

	sender := &switchableErrorSender{mode: "apns"}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()

	// 1. Same dedupKey folds into 1 push; ClearLocalFoldPrefix resets it after recovery.
	pl := SystemAlertPushPayload{
		Kind:       "system_file_conflict",
		Title:      "2 file sync conflicts",
		Body:       "notes/a.md, notes/b.md",
		Level:      "active",
		CollapseID: "system-file-conflict",
		DeepLink:   "pebble://settings/devices?sub=conflicts",
		DedupKey:   "system_file_conflict:fp1",
	}
	mgr.processEvent(rawEvent{Type: "system_alert", Payload: pl})
	mgr.processEvent(rawEvent{Type: "system_alert", Payload: pl})
	sender.mu.Lock()
	got1 := len(sender.reqs)
	sender.mu.Unlock()
	tbFailIf(t, got1 != 1, "expected 1 deduplicated push, got %d", got1)

	mgr.ClearLocalFoldPrefix("system_file_conflict:")
	mgr.processEvent(rawEvent{Type: "system_alert", Payload: pl})
	sender.mu.Lock()
	got2 := len(sender.reqs)
	sender.mu.Unlock()
	tbFailIf(t, got2 != 2, "expected recurrence after ClearLocalFoldPrefix to push again, got %d", got2)

	// 2. Delivery failure records structured LastPushError; subsequent success clears it.
	sender.set("apns", errors.New("apns error status=403 reason=ExpiredProviderToken"))
	mgr.ClearLocalFoldPrefix("system_update_rollback:")
	mgr.processEvent(rawEvent{Type: "system_alert", Payload: SystemAlertPushPayload{
		Kind:     "system_update_rollback",
		Title:    "Update rolled back",
		Body:     "Restored v0.3.263",
		Level:    "time-sensitive",
		DedupKey: "system_update_rollback:fp-err",
	}})
	st := mgr.Status()
	if st.LastPushError == nil || st.LastPushError.Code != "apns_invalid_provider_token" || st.LastPushError.Provider != "apns" {
		t.Fatalf("expected apns_invalid_provider_token lastPushError, got %+v", st.LastPushError)
	}
	if _, err := time.Parse(time.RFC3339, st.LastPushError.OccurredAt); err != nil {
		t.Fatalf("expected RFC3339 occurredAt, got %q: %v", st.LastPushError.OccurredAt, err)
	}

	// Relay unreachable classification.
	sender.set("relay", errors.New("push relay status=503: connection refused"))
	mgr.processEvent(rawEvent{Type: "system_alert", Payload: SystemAlertPushPayload{
		Kind:     "system_vault_conflict",
		Title:    "Vault conflict",
		Body:     "API Key",
		DedupKey: "system_vault_conflict:fp-relay",
	}})
	st = mgr.Status()
	if st.LastPushError == nil || st.LastPushError.Code != "relay_unreachable" || st.LastPushError.Provider != "relay" {
		t.Fatalf("expected relay_unreachable lastPushError, got %+v", st.LastPushError)
	}

	// Subsequent successful delivery clears LastPushError.
	sender.set("apns", nil)
	mgr.processEvent(rawEvent{Type: "system_alert", Payload: SystemAlertPushPayload{
		Kind:     "system_vault_conflict",
		Title:    "Vault conflict resolved check",
		Body:     "API Key 2",
		DedupKey: "system_vault_conflict:fp-ok",
	}})
	st = mgr.Status()
	if st.LastPushError != nil {
		t.Fatalf("expected LastPushError to clear on success, got %+v", st.LastPushError)
	}
}

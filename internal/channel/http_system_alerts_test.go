package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"bot-hub/internal/update"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

type failingPushSender struct {
	mode string
	err  error
	done chan struct{}
}

func (f *failingPushSender) Mode() string { return f.mode }
func (f *failingPushSender) Send(_ context.Context, _ push.SendRequest) error {
	if f.done != nil {
		select {
		case f.done <- struct{}{}:
		default:
		}
	}
	return f.err
}

func TestHTTPSystemAlertsAndPushStatusLastError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	cfg := &config.HubConfig{
		ProjectRoot: dir,
		StateFile:   filepath.Join(dir, "sessions.json"),
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	if err := h.Store().UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-err",
		Platform:  "ios",
		Env:       "production",
		BundleID:  "local.pebble.mobile",
		PushToken: "tok-err",
		Enabled:   true,
	}); err != nil {
		t.Fatalf("UpsertPushDevice: %v", err)
	}
	sender := &failingPushSender{
		mode: "apns",
		err:  errors.New("apns error status=403 reason=InvalidProviderToken"),
		done: make(chan struct{}, 4),
	}
	pm := push.NewManagerWithSender(h.Store(), sender)
	defer pm.Close()
	h.SetPushManager(pm)

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "test-token"})
	h.SetUpdateRollbackProvider(func() *update.RollbackEvent {
		return &update.RollbackEvent{
			FromVersion: "0.4.0",
			ToVersion:   "0.3.263",
			Reason:      "startup_health_check_failed",
			At:          time.Now().UTC().Format(time.RFC3339),
		}
	})

	// Wait for rollback push attempt to populate lastPushError via ticker/channel.
	waitTimer := time.NewTimer(2 * time.Second)
	defer waitTimer.Stop()
	pollTicker := time.NewTicker(10 * time.Millisecond)
	defer pollTicker.Stop()
	for h.PushStatus().LastPushError == nil {
		select {
		case <-sender.done:
		case <-pollTicker.C:
		case <-waitTimer.C:
			t.Fatal("timed out waiting for lastPushError")
		}
	}

	// 1. Verify GET /api/system/alerts returns the active rollback alert.
	req := httptest.NewRequest(http.MethodGet, "/api/system/alerts", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	rec := httptest.NewRecorder()
	srv.handleSystemAlerts(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/system/alerts status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var alertsResp struct {
		Alerts []hub.SystemAlert `json:"alerts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &alertsResp); err != nil {
		t.Fatalf("decode alerts: %v", err)
	}
	if len(alertsResp.Alerts) != 1 || alertsResp.Alerts[0].Code != hub.SystemAlertCodeUpdateRollback {
		t.Fatalf("unexpected alerts: %+v", alertsResp.Alerts)
	}

	// 2. Verify GET /api/push/status exposes structured lastPushError.
	req2 := httptest.NewRequest(http.MethodGet, "/api/push/status", nil)
	rec2 := httptest.NewRecorder()
	srv.handlePushStatus(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET /api/push/status status = %d", rec2.Code)
	}
	var pushResp push.Status
	if err := json.Unmarshal(rec2.Body.Bytes(), &pushResp); err != nil {
		t.Fatalf("decode push status: %v", err)
	}
	if pushResp.LastPushError == nil || pushResp.LastPushError.Code != "apns_invalid_provider_token" || pushResp.LastPushError.Provider != "apns" {
		t.Fatalf("unexpected lastPushError: %+v", pushResp.LastPushError)
	}

	// 3. Verify POST /api/system/alerts/{id}/dismiss clears dismissible rollback alert.
	req3 := httptest.NewRequest(http.MethodPost, "/api/system/alerts/update_rollback/dismiss", nil)
	req3.SetPathValue("id", hub.SystemAlertCodeUpdateRollback)
	rec3 := httptest.NewRecorder()
	srv.handleSystemAlertDismiss(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("POST dismiss status = %d, body = %s", rec3.Code, rec3.Body.String())
	}
	var dismissResp struct {
		OK     bool              `json:"ok"`
		Alerts []hub.SystemAlert `json:"alerts"`
	}
	if err := json.Unmarshal(rec3.Body.Bytes(), &dismissResp); err != nil {
		t.Fatalf("decode dismiss: %v", err)
	}
	if !dismissResp.OK || len(dismissResp.Alerts) != 0 {
		t.Fatalf("expected dismissed alert list to be empty, got %+v", dismissResp)
	}
}

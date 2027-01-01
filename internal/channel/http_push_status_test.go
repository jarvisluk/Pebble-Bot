package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

type httpTestPushSender struct {
	fail atomic.Bool
}

func (s *httpTestPushSender) Mode() string                 { return "relay" }
func (s *httpTestPushSender) SupportsPlatform(string) bool { return true }
func (s *httpTestPushSender) Send(_ context.Context, _ push.SendRequest) error {
	if s.fail.Load() {
		return &push.DeliveryError{
			Code:     "relay_unavailable",
			Provider: "relay",
			Message:  "push relay status=503: upstream unavailable",
			Err:      push.ErrTransient,
		}
	}
	return nil
}

func TestHTTPPushStatusExposesAndClearsLastPushError(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	httpCfg := config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "test-tok"}
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		HTTP:        httpCfg,
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "claude"}},
	}
	reg := harness.NewRegistry()
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	sender := &httpTestPushSender{}
	sender.fail.Store(true)
	mgr := push.NewManagerWithSender(store, sender)
	defer mgr.Close()
	h.SetPushManager(mgr)

	srv := NewHTTPServer(h, httpCfg)
	defer srv.Shutdown(t.Context())
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Authorization", "Bearer test-tok")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// Register a push device via POST /api/push/register.
	regRec := doReq(http.MethodPost, "/api/push/register", `{"deviceId":"ios-http-1","platform":"ios","env":"sandbox","bundleId":"local.pebble.mobile","pushToken":"aabbccddeeff00112233445566778899"}`)
	if regRec.Code != http.StatusOK {
		t.Fatalf("POST /api/push/register = %d %s", regRec.Code, regRec.Body.String())
	}

	// Trigger a failing push via SendTestQuotaAlert.
	if ok := h.SendTestQuotaAlert(context.Background()); ok {
		t.Fatalf("expected SendTestQuotaAlert to fail while relay returns 503")
	}

	// GET /api/push/status must expose structured lastPushError.
	stRec := doReq(http.MethodGet, "/api/push/status", "")
	if stRec.Code != http.StatusOK {
		t.Fatalf("GET /api/push/status = %d %s", stRec.Code, stRec.Body.String())
	}
	var statusResp struct {
		Configured    bool   `json:"configured"`
		Mode          string `json:"mode"`
		DeviceCount   int    `json:"deviceCount"`
		LastPushError *struct {
			Code       string `json:"code"`
			Message    string `json:"message"`
			Provider   string `json:"provider"`
			OccurredAt string `json:"occurredAt"`
		} `json:"lastPushError"`
	}
	if err := json.Unmarshal(stRec.Body.Bytes(), &statusResp); err != nil {
		t.Fatalf("unmarshal /api/push/status: %v (%s)", err, stRec.Body.String())
	}
	if !statusResp.Configured || statusResp.Mode != "relay" || statusResp.DeviceCount != 1 {
		t.Fatalf("unexpected push status metadata: %+v", statusResp)
	}
	if statusResp.LastPushError == nil ||
		statusResp.LastPushError.Code != "relay_unavailable" ||
		statusResp.LastPushError.Provider != "relay" ||
		statusResp.LastPushError.Message == "" ||
		statusResp.LastPushError.OccurredAt == "" {
		t.Fatalf("unexpected lastPushError in GET /api/push/status: %+v", statusResp.LastPushError)
	}

	// Recover relay and trigger a successful push -> lastPushError must disappear!
	sender.fail.Store(false)
	if ok := h.SendTestQuotaAlert(context.Background()); !ok {
		t.Fatalf("expected SendTestQuotaAlert to succeed after relay recovered")
	}
	stRec2 := doReq(http.MethodGet, "/api/push/status", "")
	if stRec2.Code != http.StatusOK {
		t.Fatalf("GET /api/push/status (recovered) = %d %s", stRec2.Code, stRec2.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(stRec2.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal recovered status: %v", err)
	}
	if _, exists := raw["lastPushError"]; exists {
		t.Fatalf("expected lastPushError omitted after successful push, got %s", stRec2.Body.String())
	}
}

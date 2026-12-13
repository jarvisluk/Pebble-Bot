package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type httpCardFakeHarness struct {
	kind   string
	models []string
	mu     sync.Mutex
	calls  []harness.RunOptions
}

func (f *httpCardFakeHarness) Kind() string  { return f.kind }
func (f *httpCardFakeHarness) Label() string { return f.kind }
func (f *httpCardFakeHarness) Models(context.Context) ([]string, error) {
	return append([]string(nil), f.models...), nil
}
func (f *httpCardFakeHarness) Close() {}
func (f *httpCardFakeHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, opts)
	f.mu.Unlock()
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "sess_http_card",
		Provider:  f.kind,
		Model:     opts.Bot.Model,
		Text:      "ok",
	}, nil
}

func TestDesktopModelGateAndCardRoutesAuth(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsOps := filepath.Join(tmp, "workspaces", "ops")
	wsOther := filepath.Join(tmp, "workspaces", "other")
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	for _, d := range []string{wsOps, wsOther, sharedDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatal(err)
	}

	fh := &httpCardFakeHarness{
		kind:   "agy",
		models: []string{"gemini-pro", "gemini-flash"},
	}
	reg := harness.NewRegistry()
	reg.Register(fh)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      sharedDir,
		StateFile:      filepath.Join(tmp, "sessions.json"),
		MessagesDir:    filepath.Join(tmp, "messages"),
		ConfigPath:     filepath.Join(tmp, "bots.json"),
		DefaultHarness: "agy",
		DefaultModel:   "gemini-pro",
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: wsOps, Harness: "agy", Model: "gemini-pro"},
			{ID: "other", Name: "Other", Workspace: wsOther, Harness: "agy", Model: "gemini-pro"},
		},
	}
	if _, err := config.SaveLocal(cfg); err != nil {
		t.Fatal(err)
	}

	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "admin-secret"})
	defer srv.Shutdown(t.Context())

	scopedOps := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "main"})
	scopedCU := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "computer_use"})

	doReq := func(method, path, body, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	gateRec := doReq(http.MethodPost, "/api/desktop/task", `{"botId":"ops","mode":"browser","goal":"open example.com"}`, "Bearer admin-secret")
	if gateRec.Code != http.StatusPreconditionFailed {
		t.Fatalf("expected 412 when desktopModel is unset, got %d body=%s", gateRec.Code, gateRec.Body.String())
	}
	var gateBody map[string]any
	if err := json.Unmarshal(gateRec.Body.Bytes(), &gateBody); err != nil || gateBody["code"] != "desktop_model_not_configured" {
		t.Fatalf("expected code=desktop_model_not_configured, got %s (err=%v)", gateRec.Body.String(), err)
	}

	cuCardRec := doReq(http.MethodPost, "/api/bots/ops/cards", `{"title":"No"}`, "Bearer "+scopedCU)
	if cuCardRec.Code != http.StatusForbidden {
		t.Fatalf("expected computer_use create card -> 403, got %d body=%s", cuCardRec.Code, cuCardRec.Body.String())
	}

	crossCardRec := doReq(http.MethodPost, "/api/bots/other/cards", `{"title":"Cross"}`, "Bearer "+scopedOps)
	if crossCardRec.Code != http.StatusForbidden {
		t.Fatalf("expected cross-bot create card -> 403, got %d body=%s", crossCardRec.Code, crossCardRec.Body.String())
	}

	cardBody := `{
		"kind": "config",
		"badge": "Desktop Worker",
		"title": "Confirm browser worker model",
		"options": [
			{"id": "flash", "label": "gemini-flash", "payload": {"harness": "agy", "model": "gemini-flash"}}
		],
		"actions": [
			{"id": "cancel", "label": "Cancel", "style": "secondary", "kind": "dismiss"},
			{"id": "apply", "label": "Confirm", "style": "primary", "kind": "set_desktop_worker"}
		],
		"wakeOnResolve": false
	}`
	createRec := doReq(http.MethodPost, "/api/bots/ops/cards", cardBody, "Bearer "+scopedOps)
	if createRec.Code != http.StatusOK {
		t.Fatalf("scoped self create card status=%d body=%s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Card state.ChatCard `json:"card"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil || created.Card.ID == "" {
		t.Fatalf("failed to parse created card: %s err=%v", createRec.Body.String(), err)
	}

	scopedRespond := doReq(http.MethodPost, "/api/cards/"+created.Card.ID+"/respond", `{"actionId":"apply"}`, "Bearer "+scopedOps)
	if scopedRespond.Code != http.StatusForbidden {
		t.Fatalf("expected scoped bot token respond -> 403, got %d body=%s", scopedRespond.Code, scopedRespond.Body.String())
	}

	missingRec := doReq(http.MethodPost, "/api/cards/card_missing/respond", `{"actionId":"apply"}`, "Bearer admin-secret")
	if missingRec.Code != http.StatusNotFound {
		t.Fatalf("expected missing card -> 404, got %d body=%s", missingRec.Code, missingRec.Body.String())
	}

	respondRec := doReq(http.MethodPost, "/api/cards/"+created.Card.ID+"/respond", `{"actionId":"apply","selectedOption":"flash"}`, "Bearer admin-secret")
	if respondRec.Code != http.StatusOK {
		t.Fatalf("admin respond card failed: %d body=%s", respondRec.Code, respondRec.Body.String())
	}
	if !strings.Contains(respondRec.Body.String(), `"status":"confirmed"`) {
		t.Fatalf("expected confirmed status in response, got %s", respondRec.Body.String())
	}

	dupRec := doReq(http.MethodPost, "/api/cards/"+created.Card.ID+"/respond", `{"actionId":"apply"}`, "Bearer admin-secret")
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("expected duplicate respond -> 409, got %d body=%s", dupRec.Code, dupRec.Body.String())
	}

	unblockedRec := doReq(http.MethodPost, "/api/desktop/task", `{"botId":"ops","mode":"browser","goal":"open example.com"}`, "Bearer admin-secret")
	if unblockedRec.Code != http.StatusOK {
		t.Fatalf("expected desktop task to succeed after card confirm, got %d body=%s", unblockedRec.Code, unblockedRec.Body.String())
	}

	settingsCardBody := `{
		"kind": "settings",
		"title": "Tune update and browser settings",
		"settings": [
			{"key": "desktop.model", "value": "gemini-flash"},
			{"key": "update.channel", "value": "prerelease"}
		],
		"wakeOnResolve": false
	}`
	settingsCreateRec := doReq(http.MethodPost, "/api/bots/ops/cards", settingsCardBody, "Bearer "+scopedOps)
	if settingsCreateRec.Code != http.StatusOK {
		t.Fatalf("create settings card failed: %d body=%s", settingsCreateRec.Code, settingsCreateRec.Body.String())
	}
	var settingsCreated struct {
		Card state.ChatCard `json:"card"`
	}
	if err := json.Unmarshal(settingsCreateRec.Body.Bytes(), &settingsCreated); err != nil || settingsCreated.Card.ID == "" {
		t.Fatalf("parse settings card failed: %s err=%v", settingsCreateRec.Body.String(), err)
	}
	if settingsCreated.Card.Kind != "settings" || len(settingsCreated.Card.Settings) != 2 {
		t.Fatalf("unexpected settings card: %+v", settingsCreated.Card)
	}
	settingsRespondRec := doReq(http.MethodPost, "/api/cards/"+settingsCreated.Card.ID+"/respond", `{"actionId":"apply","values":{"desktop.model":"gemini-pro","update.channel":"stable"}}`, "Bearer admin-secret")
	if settingsRespondRec.Code != http.StatusOK {
		t.Fatalf("respond settings card failed: %d body=%s", settingsRespondRec.Code, settingsRespondRec.Body.String())
	}
	if _, dm := h.DesktopWorkerSnapshot(); dm != "gemini-pro" {
		t.Fatalf("expected overridden desktopModel=gemini-pro, got %q", dm)
	}
}

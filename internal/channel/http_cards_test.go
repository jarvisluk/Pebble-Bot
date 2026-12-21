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
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_http_card", Provider: f.kind, Model: opts.Bot.Model, Text: "ok"}, nil
}
func TestDesktopModelGateAndCardRoutesAuth(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsOps, wsOther, sharedDir := filepath.Join(tmp, "workspaces", "ops"), filepath.Join(tmp, "workspaces", "other"), filepath.Join(tmp, "workspaces", "_shared")
	for _, d := range []string{wsOps, wsOther, sharedDir} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	fh, reg := &httpCardFakeHarness{kind: "agy", models: []string{"gemini-pro", "gemini-flash"}}, harness.NewRegistry()
	reg.Register(fh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: sharedDir, StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), ConfigPath: filepath.Join(tmp, "bots.json"), DefaultHarness: "agy", DefaultModel: "gemini-pro", Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: wsOps, Harness: "agy", Model: "gemini-pro"}, {ID: "other", Name: "Other", Workspace: wsOther, Harness: "agy", Model: "gemini-pro"}}}
	tbMust(t, tbDrop1(config.SaveLocal(cfg)))
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "admin-secret"})
	defer srv.Shutdown(t.Context())
	scopedOps, scopedCU := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "main"}), h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "computer_use"})
	doReq := func(method, path, body, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		tbIf(auth != "", func() { req.Header.Set("Authorization", auth) })
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}
	gateRec := doReq(http.MethodPost, "/api/desktop/task", `{"botId":"ops","mode":"browser","goal":"open example.com"}`, "Bearer admin-secret")
	tbLazyF(t, gateRec.Code != http.StatusPreconditionFailed, "expected 412 when desktopModel is unset, got %d body=%s", func() []any { return []any{gateRec.Code, gateRec.Body.String()} })
	var gateBody map[string]any
	if err := json.Unmarshal(gateRec.Body.Bytes(), &gateBody); err != nil || gateBody["code"] != "desktop_model_not_configured" {
		t.Fatalf("expected code=desktop_model_not_configured, got %s (err=%v)", gateRec.Body.String(), err)
	}
	if cuCardRec := doReq(http.MethodPost, "/api/bots/ops/cards", `{"kind":"confirm","title":"Confirm submit"}`, "Bearer "+scopedCU); cuCardRec.Code != http.StatusOK {
		t.Fatalf("expected computer_use confirm card -> 200, got %d body=%s", cuCardRec.Code, cuCardRec.Body.String())
	}
	if cuSettingsRec := doReq(http.MethodPost, "/api/bots/ops/cards", `{"kind":"settings","title":"No settings","settings":[{"key":"desktop.model"}]}`, "Bearer "+scopedCU); cuSettingsRec.Code != http.StatusForbidden {
		t.Fatalf("expected computer_use settings card -> 403, got %d body=%s", cuSettingsRec.Code, cuSettingsRec.Body.String())
	}
	if cuAdminActRec := doReq(http.MethodPost, "/api/bots/ops/cards", `{"kind":"config","title":"No admin action","actions":[{"id":"apply","label":"Apply","kind":"set_desktop_worker","payload":{"harness":"agy","model":"gemini-flash"}}]}`, "Bearer "+scopedCU); cuAdminActRec.Code != http.StatusForbidden {
		t.Fatalf("expected computer_use admin action card -> 403, got %d body=%s", cuAdminActRec.Code, cuAdminActRec.Body.String())
	}
	if crossCardRec := doReq(http.MethodPost, "/api/bots/other/cards", `{"title":"Cross"}`, "Bearer "+scopedOps); crossCardRec.Code != http.StatusForbidden {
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
	tbLazyF(t, createRec.Code != http.StatusOK, "scoped self create card status=%d body=%s", func() []any { return []any{createRec.Code, createRec.Body.String()} })
	var created struct {
		Card state.ChatCard `json:"card"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil || created.Card.ID == "" {
		t.Fatalf("failed to parse created card: %s err=%v", createRec.Body.String(), err)
	}
	if scopedRespond := doReq(http.MethodPost, "/api/cards/"+created.Card.ID+"/respond", `{"actionId":"apply"}`, "Bearer "+scopedOps); scopedRespond.Code != http.StatusForbidden {
		t.Fatalf("expected scoped bot token respond -> 403, got %d body=%s", scopedRespond.Code, scopedRespond.Body.String())
	}
	if missingRec := doReq(http.MethodPost, "/api/cards/card_missing/respond", `{"actionId":"apply"}`, "Bearer admin-secret"); missingRec.Code != http.StatusNotFound {
		t.Fatalf("expected missing card -> 404, got %d body=%s", missingRec.Code, missingRec.Body.String())
	}
	respondRec := doReq(http.MethodPost, "/api/cards/"+created.Card.ID+"/respond", `{"actionId":"apply","selectedOption":"flash"}`, "Bearer admin-secret")
	tbLazyF(t, respondRec.Code != http.StatusOK, "admin respond card failed: %d body=%s", func() []any { return []any{respondRec.Code, respondRec.Body.String()} })
	tbLazyF(t, !strings.Contains(respondRec.Body.String(), `"status":"confirmed"`), "expected confirmed status in response, got %s", func() []any { return []any{respondRec.Body.String()} })
	if dupRec := doReq(http.MethodPost, "/api/cards/"+created.Card.ID+"/respond", `{"actionId":"apply"}`, "Bearer admin-secret"); dupRec.Code != http.StatusConflict {
		t.Fatalf("expected duplicate respond -> 409, got %d body=%s", dupRec.Code, dupRec.Body.String())
	}
	if unblockedRec := doReq(http.MethodPost, "/api/desktop/task", `{"botId":"ops","mode":"browser","goal":"open example.com"}`, "Bearer admin-secret"); unblockedRec.Code != http.StatusOK {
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
	tbLazyF(t, settingsCreateRec.Code != http.StatusOK, "create settings card failed: %d body=%s", func() []any { return []any{settingsCreateRec.Code, settingsCreateRec.Body.String()} })
	var settingsCreated struct {
		Card state.ChatCard `json:"card"`
	}
	if err := json.Unmarshal(settingsCreateRec.Body.Bytes(), &settingsCreated); err != nil || settingsCreated.Card.ID == "" {
		t.Fatalf("parse settings card failed: %s err=%v", settingsCreateRec.Body.String(), err)
	}
	tbFailIf(t, settingsCreated.Card.Kind != "settings" || len(settingsCreated.Card.Settings) != 2, "unexpected settings card: %+v", settingsCreated.Card)
	if settingsRespondRec := doReq(http.MethodPost, "/api/cards/"+settingsCreated.Card.ID+"/respond", `{"actionId":"apply","values":{"desktop.model":"gemini-pro","update.channel":"stable"}}`, "Bearer admin-secret"); settingsRespondRec.Code != http.StatusOK {
		t.Fatalf("respond settings card failed: %d body=%s", settingsRespondRec.Code, settingsRespondRec.Body.String())
	}
	if _, dm := h.DesktopWorkerSnapshot(); dm != "gemini-pro" {
		t.Fatalf("expected overridden desktopModel=gemini-pro, got %q", dm)
	}
}

func TestHTTPCardBoundsAndDangerousURLSchemesRejected(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsOps, sharedDir := filepath.Join(tmp, "workspaces", "ops"), filepath.Join(tmp, "workspaces", "_shared")
	for _, d := range []string{wsOps, sharedDir} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	fh, reg := &httpCardFakeHarness{kind: "agy", models: []string{"gemini-pro"}}, harness.NewRegistry()
	reg.Register(fh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: sharedDir, StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), ConfigPath: filepath.Join(tmp, "bots.json"), DefaultHarness: "agy", DefaultModel: "gemini-pro", Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: wsOps, Harness: "agy", Model: "gemini-pro"}}}
	tbMust(t, tbDrop1(config.SaveLocal(cfg)))
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "admin-secret"})
	defer srv.Shutdown(t.Context())
	scopedCU := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "computer_use"})
	postCard := func(body, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/bots/ops/cards", strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Authorization", auth)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	overTitle := `{"kind":"confirm","title":"` + strings.Repeat("a", 201) + `"}`
	if rec := postCard(overTitle, "Bearer "+scopedCU); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for oversized title, got %d body=%s", rec.Code, rec.Body.String())
	}

	fields := make([]map[string]any, 0, 17)
	for i := 0; i < 17; i++ {
		fields = append(fields, map[string]any{"label": "k", "value": "v"})
	}
	overFieldsBytes, _ := json.Marshal(map[string]any{"kind": "confirm", "title": "Too many fields", "fields": fields})
	if rec := postCard(string(overFieldsBytes), "Bearer "+scopedCU); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for excessive fields, got %d body=%s", rec.Code, rec.Body.String())
	}

	for _, tc := range []struct {
		name string
		body string
	}{
		{"javascript field url", `{"kind":"confirm","title":"Check","fields":[{"label":"URL","value":"javascript:alert(1)"}]}`},
		{"data markdown link", `{"kind":"confirm","title":"Check","description":"Open [here](data:text/html,<script>alert(1)</script>)"}`},
		{"vbscript payload url", `{"kind":"confirm","title":"Check","actions":[{"id":"ok","label":"OK","kind":"confirm","payload":{"url":"vbscript:msgbox(1)"}}]}`},
	} {
		if rec := postCard(tc.body, "Bearer "+scopedCU); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
	}
}

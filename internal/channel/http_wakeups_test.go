package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

type wakeupHTTPFakeHarness struct{}

func (wakeupHTTPFakeHarness) Kind() string                             { return "wkphttp" }
func (wakeupHTTPFakeHarness) Label() string                            { return "WkpHTTP" }
func (wakeupHTTPFakeHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (wakeupHTTPFakeHarness) Close()                                   {}
func (wakeupHTTPFakeHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_" + opts.Bot.ID, Text: "ok"}, nil
}

func TestWakeupHTTPAPIAndAuth(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatalf("NewMessageStore: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(wakeupHTTPFakeHarness{})
	cfg := &config.HubConfig{
		SharedDir: filepath.Join(tmp, "_shared"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Harness: "wkphttp", Workspace: filepath.Join(tmp, "a")},
			{ID: "priv", Name: "Private", Harness: "wkphttp", Workspace: filepath.Join(tmp, "p"), PrivateSessions: true},
		},
	}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler

	alphaTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha"})

	doReq := func(tok, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = "127.0.0.1:3789"
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// 1. Scoped token schedules a deferred wakeup for alpha.
	rec := doReq(alphaTok, http.MethodPost, "/api/wakeups", `{"targetKind":"bot","targetId":"alpha","delaySec":120,"prompt":"follow up later"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/wakeups = %d %s", rec.Code, rec.Body.String())
	}
	var schedResp struct {
		Wakeup           state.DeferredWakeup `json:"wakeup"`
		FiredImmediately bool                 `json:"firedImmediately"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &schedResp); err != nil {
		t.Fatalf("unmarshal schedule resp: %v", err)
	}
	if schedResp.FiredImmediately || schedResp.Wakeup.ID == "" || schedResp.Wakeup.Status != state.WakeupStatusPending {
		t.Fatalf("unexpected schedule response: %+v", schedResp)
	}

	// 2. Scoped token cannot schedule a wakeup targeting private bot.
	forbRec := doReq(alphaTok, http.MethodPost, "/api/wakeups", `{"targetKind":"bot","targetId":"priv","delaySec":120,"prompt":"peek"}`)
	if forbRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for private bot wakeup, got %d %s", forbRec.Code, forbRec.Body.String())
	}

	// 3. List pending wakeups via GET /api/wakeups.
	listRec := doReq(alphaTok, http.MethodGet, "/api/wakeups?targetKind=bot&targetId=alpha&status=pending", "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/wakeups = %d %s", listRec.Code, listRec.Body.String())
	}
	var listResp struct {
		Wakeups []state.DeferredWakeup `json:"wakeups"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil || len(listResp.Wakeups) != 1 || listResp.Wakeups[0].ID != schedResp.Wakeup.ID {
		t.Fatalf("unexpected list response: %+v err=%v", listResp, err)
	}

	// 4. Fire wakeup manually via POST /api/wakeups/{id}/fire.
	fireRec := doReq(alphaTok, http.MethodPost, "/api/wakeups/"+schedResp.Wakeup.ID+"/fire", `{}`)
	if fireRec.Code != http.StatusOK {
		t.Fatalf("POST /api/wakeups/{id}/fire = %d %s", fireRec.Code, fireRec.Body.String())
	}
	var fireResp struct {
		Wakeup state.DeferredWakeup `json:"wakeup"`
	}
	if err := json.Unmarshal(fireRec.Body.Bytes(), &fireResp); err != nil || fireResp.Wakeup.Status != state.WakeupStatusFired {
		t.Fatalf("unexpected fire response: %+v err=%v", fireResp, err)
	}

	// 5. Schedule another wakeup and cancel it via DELETE /api/wakeups/{id}.
	rec2 := doReq(alphaTok, http.MethodPost, "/api/wakeups", `{"targetKind":"bot","targetId":"alpha","delaySec":300,"prompt":"cancel me"}`)
	if rec2.Code != http.StatusOK {
		t.Fatalf("POST /api/wakeups #2 = %d %s", rec2.Code, rec2.Body.String())
	}
	var schedResp2 struct {
		Wakeup state.DeferredWakeup `json:"wakeup"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &schedResp2)
	delRec := doReq(alphaTok, http.MethodDelete, "/api/wakeups/"+schedResp2.Wakeup.ID, "")
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/wakeups/{id} = %d %s", delRec.Code, delRec.Body.String())
	}
}

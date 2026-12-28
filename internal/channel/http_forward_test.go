package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestHTTPForwardMessageSuccessAndErrors(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	tbMust(t, err)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "opencode"},
			{ID: "beta", Name: "Beta", Workspace: filepath.Join(tmp, "workspaces", "beta"), Harness: "opencode"},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	att, err := h.SaveInboundAttachment("alpha", "spec.md", []byte("# Spec"))
	tbMust(t, err)
	srcMsg, err := store.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "assistant",
		Text:  "Here is the spec",
		Media: []state.MessageMedia{att.Media},
	})
	tbMust(t, err)
	sysMsg, err := store.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "system",
		Text:  "system notice",
	})
	tbMust(t, err)

	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler

	// 1. Unauthenticated request rejected with 401
	unauthReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/"+srcMsg.ID+"/forward", bytes.NewBufferString(`{"targetBotId":"beta"}`))
	unauthReq.Host = "127.0.0.1:3789"
	unauthRec := httptest.NewRecorder()
	mux.ServeHTTP(unauthRec, unauthReq)
	tbFailIf(t, unauthRec.Code != http.StatusUnauthorized, "expected 401 without token, got %d %s", unauthRec.Code, unauthRec.Body.String())

	// 2. Scoped bot token rejected with 403
	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", Role: "coordinator"})
	scopedReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/"+srcMsg.ID+"/forward", bytes.NewBufferString(`{"targetBotId":"beta"}`))
	scopedReq.Host = "127.0.0.1:3789"
	scopedReq.Header.Set("Authorization", "Bearer "+scopedTok)
	scopedRec := httptest.NewRecorder()
	mux.ServeHTTP(scopedRec, scopedReq)
	tbFailIf(t, scopedRec.Code != http.StatusForbidden, "expected 403 for scoped token, got %d %s", scopedRec.Code, scopedRec.Body.String())

	// 3. Valid sync forward with note and attachment
	fwdBody := `{"targetBotId":"beta","note":"Please review","async":false}`
	req := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/"+srcMsg.ID+"/forward", bytes.NewBufferString(fwdBody))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer admin-tok")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	tbFailIf(t, rec.Code != http.StatusOK, "expected 200 for sync forward, got %d %s", rec.Code, rec.Body.String())

	var out struct {
		OK            bool                        `json:"ok"`
		TargetBotID   string                      `json:"targetBotId"`
		MediaCount    int                         `json:"mediaCount"`
		ForwardedFrom *state.MessageForwardedFrom `json:"forwardedFrom"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &out))
	tbFailIf(t, !out.OK || out.TargetBotID != "beta" || out.MediaCount != 1 || out.ForwardedFrom == nil || out.ForwardedFrom.BotID != "alpha" || out.ForwardedFrom.MessageID != srcMsg.ID, "unexpected forward response: %+v", out)

	betaMsgs, err := store.ListMessages("beta", 10)
	tbMust(t, err)
	var fwdUser *state.ChatMessage
	for i := range betaMsgs {
		if betaMsgs[i].Role == "user" {
			fwdUser = &betaMsgs[i]
			break
		}
	}
	tbFailIf(t, fwdUser == nil || fwdUser.ForwardedFrom == nil || fwdUser.ForwardedFrom.BotID != "alpha" || len(fwdUser.Media) != 1 || !strings.Contains(fwdUser.Text, "Please review") || !strings.Contains(fwdUser.Text, "Here is the spec"), "unexpected beta persisted msg: %+v", fwdUser)

	// 4. Async default returns 202 Accepted
	asyncReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/"+srcMsg.ID+"/forward", bytes.NewBufferString(`{"targetBotId":"beta"}`))
	asyncReq.Host = "127.0.0.1:3789"
	asyncReq.Header.Set("Authorization", "Bearer admin-tok")
	asyncRec := httptest.NewRecorder()
	mux.ServeHTTP(asyncRec, asyncReq)
	tbFailIf(t, asyncRec.Code != http.StatusAccepted, "expected 202 for default async forward, got %d %s", asyncRec.Code, asyncRec.Body.String())

	// 5. Same bot returns 400
	sameReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/"+srcMsg.ID+"/forward", bytes.NewBufferString(`{"targetBotId":"alpha"}`))
	sameReq.Host = "127.0.0.1:3789"
	sameReq.Header.Set("Authorization", "Bearer admin-tok")
	sameRec := httptest.NewRecorder()
	mux.ServeHTTP(sameRec, sameReq)
	tbFailIf(t, sameRec.Code != http.StatusBadRequest, "expected 400 for same bot, got %d %s", sameRec.Code, sameRec.Body.String())

	// 6. Missing message returns 404
	missReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/msg_missing/forward", bytes.NewBufferString(`{"targetBotId":"beta"}`))
	missReq.Host = "127.0.0.1:3789"
	missReq.Header.Set("Authorization", "Bearer admin-tok")
	missRec := httptest.NewRecorder()
	mux.ServeHTTP(missRec, missReq)
	tbFailIf(t, missRec.Code != http.StatusNotFound, "expected 404 for missing msg, got %d %s", missRec.Code, missRec.Body.String())

	// 7. Non-forwardable system message returns 400
	sysReq := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/messages/"+sysMsg.ID+"/forward", bytes.NewBufferString(`{"targetBotId":"beta"}`))
	sysReq.Host = "127.0.0.1:3789"
	sysReq.Header.Set("Authorization", "Bearer admin-tok")
	sysRec := httptest.NewRecorder()
	mux.ServeHTTP(sysRec, sysReq)
	tbFailIf(t, sysRec.Code != http.StatusBadRequest, "expected 400 for system msg, got %d %s", sysRec.Code, sysRec.Body.String())
}

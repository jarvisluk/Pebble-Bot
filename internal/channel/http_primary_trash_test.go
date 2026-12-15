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
	"testing"
)

func TestPrimaryBotScopedManagementAndTrashRoutes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, msgStore, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t), harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), PrimaryBotID: "assistant", Bots: []config.BotConfig{{ID: "assistant", Name: "Pebble", Tag: "Chief", Workspace: filepath.Join(tmp, "workspaces", "assistant"), Harness: "opencode"}, {ID: "worker", Name: "Worker", Workspace: filepath.Join(tmp, "workspaces", "worker"), Harness: "opencode"}, {ID: "secret", Name: "Secret", Workspace: filepath.Join(tmp, "workspaces", "secret"), Harness: "opencode", PrivateSessions: true}}}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	adminTok := "admin-secret-token"
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: adminTok})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler
	doReq := func(method, path, tok, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = "127.0.0.1:3789"
		tbIf(tok != "", func() { req.Header.Set("Authorization", "Bearer "+tok) })
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	nonPrimaryTok, idlePrimaryTok, activePrimaryTok, subTaskPrimaryTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "worker"}), h.GetOrIssueBotToken("assistant"), h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "assistant", CanManageBots: true}), h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "assistant", TaskID: "tsk_1", CanManageBots: true})
	for _, tc := range []struct {
		name, tok string
	}{{"non-primary", nonPrimaryTok}, {"idle-primary", idlePrimaryTok}, {"subtask-primary", subTaskPrimaryTok}} {
		if rec := doReq(http.MethodPost, "/api/bots", tc.tok, `{"id":"blocked","name":"Blocked","harness":"opencode"}`); rec.Code != http.StatusForbidden {
			t.Fatalf("%s POST /api/bots = %d %s, want 403", tc.name, rec.Code, rec.Body.String())
		}
		if recTrash := doReq(http.MethodGet, "/api/bots/trash", tc.tok, ""); recTrash.Code != http.StatusForbidden {
			t.Fatalf("%s GET /api/bots/trash = %d %s, want 403", tc.name, recTrash.Code, recTrash.Body.String())
		}
	}
	if rec := doReq(http.MethodPut, "/api/settings", activePrimaryTok, `{"primaryBotId":"worker"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("primary bot PUT /api/settings = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/bots", activePrimaryTok, `{"id":"forge","name":"Forge","tag":"Dev","harness":"opencode"}`); rec.Code != http.StatusCreated {
		t.Fatalf("primary bot POST /api/bots = %d %s, want 201", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/bots", activePrimaryTok, `{"id":"esc","name":"Esc","harness":"opencode","coordinatorCanApprove":true}`); rec.Code != http.StatusForbidden {
		t.Fatalf("primary bot escalating coordinatorCanApprove = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPatch, "/api/bots/forge", activePrimaryTok, `{"description":"Builds Pebble"}`); rec.Code != http.StatusOK {
		t.Fatalf("primary bot PATCH /api/bots/forge = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPatch, "/api/bots/secret", activePrimaryTok, `{"privateSessions":false}`); rec.Code != http.StatusForbidden {
		t.Fatalf("primary bot PATCH private bot = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodDelete, "/api/bots/secret", activePrimaryTok, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("primary bot DELETE private bot = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodDelete, "/api/bots/assistant", activePrimaryTok, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("primary bot DELETE self = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodDelete, "/api/bots/forge", activePrimaryTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("primary bot DELETE /api/bots/forge = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodDelete, "/api/bots/secret", adminTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("admin DELETE /api/bots/secret = %d %s, want 200", rec.Code, rec.Body.String())
	}
	recTrashPrimary := doReq(http.MethodGet, "/api/bots/trash", activePrimaryTok, "")
	tbLazyF(t, recTrashPrimary.Code != http.StatusOK, "primary GET /api/bots/trash = %d %s", func() []any { return []any{recTrashPrimary.Code, recTrashPrimary.Body.String()} })
	var primaryTrashResp struct {
		Bots []hub.TrashedBotSummary `json:"bots"`
	}
	tbMust(t, json.Unmarshal(recTrashPrimary.Body.Bytes(), &primaryTrashResp))
	tbLazyF(t, len(primaryTrashResp.Bots) != 1 || primaryTrashResp.Bots[0].ID != "forge" || primaryTrashResp.Bots[0].DeletedBy != "bot:assistant", "expected primary trash list to show only non-private forge, got %+v", func() []any { return []any{primaryTrashResp.Bots} })
	if rec := doReq(http.MethodPost, "/api/bots/trash/secret/restore", activePrimaryTok, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("primary restore private bot = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodDelete, "/api/bots/trash/forge", activePrimaryTok, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("primary permanent purge = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/bots/trash/forge/restore", activePrimaryTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("primary restore forge = %d %s, want 200", rec.Code, rec.Body.String())
	}
	recTrashAdmin := doReq(http.MethodGet, "/api/bots/trash", adminTok, "")
	tbLazyF(t, recTrashAdmin.Code != http.StatusOK, "admin GET /api/bots/trash = %d %s", func() []any { return []any{recTrashAdmin.Code, recTrashAdmin.Body.String()} })
	var adminTrashResp struct {
		Bots []hub.TrashedBotSummary `json:"bots"`
	}
	tbMust(t, json.Unmarshal(recTrashAdmin.Body.Bytes(), &adminTrashResp))
	tbLazyF(t, len(adminTrashResp.Bots) != 1 || adminTrashResp.Bots[0].ID != "secret", "expected admin trash to include secret, got %+v", func() []any { return []any{adminTrashResp.Bots} })
	if rec := doReq(http.MethodDelete, "/api/bots/trash/secret", adminTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("admin permanent purge secret = %d %s, want 200", rec.Code, rec.Body.String())
	}
	recSet := doReq(http.MethodPut, "/api/settings", adminTok, `{"primaryBotId":"worker"}`)
	tbLazyF(t, recSet.Code != http.StatusOK, "admin PUT /api/settings primaryBotId = %d %s, want 200", func() []any { return []any{recSet.Code, recSet.Body.String()} })
	var settingsResp struct {
		PrimaryBotID string `json:"primaryBotId"`
	}
	tbMust(t, json.Unmarshal(recSet.Body.Bytes(), &settingsResp))
	tbFailIf(t, settingsResp.PrimaryBotID != "worker", "expected primaryBotId=worker, got %q", settingsResp.PrimaryBotID)
}

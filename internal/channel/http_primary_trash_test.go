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
	"time"
)

func waitAndReplyCrossBotApproval(t *testing.T, h *hub.Hub, callerBotID, wantToolPrefix, decision string) hub.PendingApproval {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, item := range h.ListApprovals(callerBotID) {
			if strings.HasPrefix(item.ToolName, wantToolPrefix) {
				if _, err := h.ReplyApproval(item.ID, decision, "", ""); err != nil {
					t.Fatalf("ReplyApproval(%s, %s): %v", item.ID, decision, err)
				}
				return item
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for approval %q on bot %q (current=%+v)", wantToolPrefix, callerBotID, h.ListApprovals(callerBotID))
	return hub.PendingApproval{}
}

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
	nonPrimaryTok, chiefTok, subTaskPrimaryTok := h.GetOrIssueBotToken("worker"), h.GetOrIssueBotToken("assistant"), h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "assistant", TaskID: "tsk_1", IsChief: true})
	// Non-Chief bot and Chief sub-task remain strictly least-privileged (403 on settings, create, trash).
	for _, tc := range []struct {
		name, tok string
	}{{"non-primary", nonPrimaryTok}, {"subtask-primary", subTaskPrimaryTok}} {
		if rec := doReq(http.MethodGet, "/api/settings", tc.tok, ""); rec.Code != http.StatusForbidden {
			t.Fatalf("%s GET /api/settings = %d %s, want 403", tc.name, rec.Code, rec.Body.String())
		}
		if rec := doReq(http.MethodPatch, "/api/settings", tc.tok, `{"defaultRunningSendMode":"queue"}`); rec.Code != http.StatusForbidden {
			t.Fatalf("%s PATCH /api/settings = %d %s, want 403", tc.name, rec.Code, rec.Body.String())
		}
		if rec := doReq(http.MethodPut, "/api/settings", tc.tok, `{"primaryBotId":"worker"}`); rec.Code != http.StatusForbidden {
			t.Fatalf("%s PUT /api/settings = %d %s, want 403", tc.name, rec.Code, rec.Body.String())
		}
		if rec := doReq(http.MethodPost, "/api/bots", tc.tok, `{"id":"blocked","name":"Blocked","harness":"opencode"}`); rec.Code != http.StatusForbidden {
			t.Fatalf("%s POST /api/bots = %d %s, want 403", tc.name, rec.Code, rec.Body.String())
		}
		if recTrash := doReq(http.MethodGet, "/api/bots/trash", tc.tok, ""); recTrash.Code != http.StatusForbidden {
			t.Fatalf("%s GET /api/bots/trash = %d %s, want 403", tc.name, recTrash.Code, recTrash.Body.String())
		}
	}
	// Chief / Primary bot token has admin-equivalent permissions on /api/settings (GET/PATCH/PUT) and bot management.
	if rec := doReq(http.MethodGet, "/api/settings", chiefTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("chief GET /api/settings = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPatch, "/api/settings", chiefTok, `{"defaultRunningSendMode":"queue"}`); rec.Code != http.StatusOK {
		t.Fatalf("chief PATCH /api/settings = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/bots", chiefTok, `{"id":"forge","name":"Forge","tag":"Dev","harness":"opencode","coordinatorCanApprove":true}`); rec.Code != http.StatusCreated {
		t.Fatalf("chief POST /api/bots = %d %s, want 201", rec.Code, rec.Body.String())
	}
	// Chief can update bots directly without cross-bot approval card.
	if rec := doReq(http.MethodPatch, "/api/bots/forge", chiefTok, `{"description":"Builds Pebble"}`); rec.Code != http.StatusOK {
		t.Fatalf("chief PATCH /api/bots/forge = %d %s, want 200", rec.Code, rec.Body.String())
	}
	// Non-primary bot can update itself without approval, and still requires human approval to update another non-private bot.
	doReqWithApproval := func(method, path, tok, body, callerBotID, wantPrefix, decision string) (*httptest.ResponseRecorder, hub.PendingApproval) {
		aprCh := make(chan hub.PendingApproval, 1)
		go func() {
			aprCh <- waitAndReplyCrossBotApproval(t, h, callerBotID, wantPrefix, decision)
		}()
		rec := doReq(method, path, tok, body)
		return rec, <-aprCh
	}
	if rec := doReq(http.MethodPatch, "/api/bots/worker", nonPrimaryTok, `{"description":"Self updated"}`); rec.Code != http.StatusOK {
		t.Fatalf("non-primary self PATCH /api/bots/worker = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec, _ := doReqWithApproval(http.MethodPatch, "/api/bots/forge", nonPrimaryTok, `{"description":"Worker approved"}`, "worker", "cross_bot:update_bot:forge", "allow_once"); rec.Code != http.StatusOK {
		t.Fatalf("approved non-primary PATCH /api/bots/forge = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPatch, "/api/bots/secret", nonPrimaryTok, `{"privateSessions":false}`); rec.Code != http.StatusForbidden {
		t.Fatalf("non-primary PATCH private bot = %d %s, want 403", rec.Code, rec.Body.String())
	}
	// Primary bot self-deletion remains protected (400 cannot_delete_primary_bot).
	if rec := doReq(http.MethodDelete, "/api/bots/assistant", chiefTok, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("chief DELETE self = %d %s, want 400", rec.Code, rec.Body.String())
	}
	// Chief can delete, list trash, restore, and purge directly; audit DeletedBy records bot:assistant.
	if rec := doReq(http.MethodDelete, "/api/bots/forge", chiefTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("chief DELETE /api/bots/forge = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodDelete, "/api/bots/secret", chiefTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("chief DELETE /api/bots/secret = %d %s, want 200", rec.Code, rec.Body.String())
	}
	recTrashChief := doReq(http.MethodGet, "/api/bots/trash", chiefTok, "")
	tbLazyF(t, recTrashChief.Code != http.StatusOK, "chief GET /api/bots/trash = %d %s", func() []any { return []any{recTrashChief.Code, recTrashChief.Body.String()} })
	var chiefTrashResp struct {
		Bots []hub.TrashedBotSummary `json:"bots"`
	}
	tbMust(t, json.Unmarshal(recTrashChief.Body.Bytes(), &chiefTrashResp))
	tbLazyF(t, len(chiefTrashResp.Bots) != 2, "expected chief trash list to include both forge and secret, got %+v", func() []any { return []any{chiefTrashResp.Bots} })
	foundForgeDeletedBy := false
	for _, b := range chiefTrashResp.Bots {
		if b.ID == "forge" && b.DeletedBy == "bot:assistant" {
			foundForgeDeletedBy = true
		}
	}
	tbFailIf(t, !foundForgeDeletedBy, "expected forge DeletedBy=bot:assistant, got %+v", chiefTrashResp.Bots)
	if rec := doReq(http.MethodPost, "/api/bots/trash/forge/restore", chiefTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("chief restore forge = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodDelete, "/api/bots/trash/secret", chiefTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("chief permanent purge secret = %d %s, want 200", rec.Code, rec.Body.String())
	}
	// Raw vault plaintext reveal remains owner-only (403 vault_forbidden even for Chief).
	if rec := doReq(http.MethodPost, "/api/vault/items/any-id/reveal", chiefTok, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("chief POST /api/vault/items/any-id/reveal = %d %s, want 403", rec.Code, rec.Body.String())
	}
	// Chief can reassign primaryBotId via PUT /api/settings, and immediately loses Chief access afterward.
	recSet := doReq(http.MethodPut, "/api/settings", chiefTok, `{"primaryBotId":"worker"}`)
	tbLazyF(t, recSet.Code != http.StatusOK, "chief PUT /api/settings primaryBotId = %d %s, want 200", func() []any { return []any{recSet.Code, recSet.Body.String()} })
	var settingsResp struct {
		PrimaryBotID string `json:"primaryBotId"`
	}
	tbMust(t, json.Unmarshal(recSet.Body.Bytes(), &settingsResp))
	tbFailIf(t, settingsResp.PrimaryBotID != "worker", "expected primaryBotId=worker, got %q", settingsResp.PrimaryBotID)
	if rec := doReq(http.MethodGet, "/api/settings", chiefTok, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("former chief GET /api/settings after reassignment = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodGet, "/api/settings", nonPrimaryTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("new chief worker GET /api/settings = %d %s, want 200", rec.Code, rec.Body.String())
	}
}

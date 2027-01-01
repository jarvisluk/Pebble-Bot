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
	assertForbiddenWithReason := func(rec *httptest.ResponseRecorder, label, wantSubstr string) {
		t.Helper()
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s = %d %s, want 403", label, rec.Code, rec.Body.String())
		}
		var body map[string]any
		tbMust(t, json.Unmarshal(rec.Body.Bytes(), &body))
		reason, _ := body["reason"].(string)
		msg, _ := body["message"].(string)
		if reason == "" || msg == "" || strings.EqualFold(reason, "forbidden") {
			t.Fatalf("%s missing descriptive reason/message: %s", label, rec.Body.String())
		}
		if wantSubstr != "" && !strings.Contains(reason, wantSubstr) {
			t.Fatalf("%s reason=%q, want substring %q", label, reason, wantSubstr)
		}
	}
	// Helper to run requests that require a human PendingApproval card.
	doReqWithApproval := func(method, path, tok, body, callerBotID, wantPrefix, decision string) (*httptest.ResponseRecorder, hub.PendingApproval) {
		aprCh := make(chan hub.PendingApproval, 1)
		go func() {
			aprCh <- waitAndReplyCrossBotApproval(t, h, callerBotID, wantPrefix, decision)
		}()
		rec := doReq(method, path, tok, body)
		return rec, <-aprCh
	}
	// All regular bots (and Chief) can read /api/settings and dry-run previews; direct silent writes
	// are rejected (403 settings_card_required) so changes go through send_card(kind="settings").
	if rec := doReq(http.MethodGet, "/api/settings", nonPrimaryTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("non-primary GET /api/settings = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPut, "/api/settings?dryRun=1", nonPrimaryTok, `{"defaultRunningSendMode":"queue"}`); rec.Code != http.StatusOK {
		t.Fatalf("non-primary PUT /api/settings?dryRun=1 = %d %s, want 200", rec.Code, rec.Body.String())
	}
	assertForbiddenWithReason(doReq(http.MethodPatch, "/api/settings", nonPrimaryTok, `{"defaultRunningSendMode":"steer"}`), "non-primary PATCH /api/settings", "send_card")
	assertForbiddenWithReason(doReq(http.MethodPut, "/api/settings", nonPrimaryTok, `{"primaryBotId":"worker"}`), "non-primary PUT /api/settings primaryBotId", "send_card")
	// Chief sub-task remains blocked from /api/settings with descriptive reason.
	assertForbiddenWithReason(doReq(http.MethodGet, "/api/settings", subTaskPrimaryTok, ""), "subtask-primary GET /api/settings", "sub-task token")
	assertForbiddenWithReason(doReq(http.MethodPatch, "/api/settings", subTaskPrimaryTok, `{"defaultRunningSendMode":"queue"}`), "subtask-primary PATCH /api/settings", "sub-task token")
	assertForbiddenWithReason(doReq(http.MethodPut, "/api/settings", subTaskPrimaryTok, `{"primaryBotId":"worker"}`), "subtask-primary PUT /api/settings", "sub-task token")
	// Non-Chief bot and Chief sub-task remain strictly least-privileged on bot create and trash (403 with reason).
	for _, tc := range []struct {
		name, tok, wantReason string
	}{{"non-primary", nonPrimaryTok, "Chief"}, {"subtask-primary", subTaskPrimaryTok, "sub-task token"}} {
		assertForbiddenWithReason(doReq(http.MethodPost, "/api/bots", tc.tok, `{"id":"blocked","name":"Blocked","harness":"opencode"}`), tc.name+" POST /api/bots", tc.wantReason)
		assertForbiddenWithReason(doReq(http.MethodGet, "/api/bots/trash", tc.tok, ""), tc.name+" GET /api/bots/trash", tc.wantReason)
	}
	// Chief / Primary bot token can read /api/settings and manage bots, but silent settings writes
	// are strictly blocked (403 settings_card_required) and must be proposed via settings cards.
	if rec := doReq(http.MethodGet, "/api/settings", chiefTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("chief GET /api/settings = %d %s, want 200", rec.Code, rec.Body.String())
	}
	assertForbiddenWithReason(doReq(http.MethodPatch, "/api/settings", chiefTok, `{"defaultRunningSendMode":"queue"}`), "chief silent PATCH /api/settings", "send_card")
	// Chief cannot grant coordinatorCanApprove=true when coordinatorCanApprove is disabled for Chief itself (no privilege escalation).
	if rec := doReq(http.MethodPost, "/api/bots", chiefTok, `{"id":"forge-blocked","name":"Forge","tag":"Dev","harness":"opencode","coordinatorCanApprove":true}`); rec.Code != http.StatusForbidden {
		t.Fatalf("chief POST /api/bots with coordinatorCanApprove=true while CanApprove=false = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/bots", chiefTok, `{"id":"forge","name":"Forge","tag":"Dev","harness":"opencode"}`); rec.Code != http.StatusCreated {
		t.Fatalf("chief POST /api/bots = %d %s, want 201", rec.Code, rec.Body.String())
	}
	// Chief can update bots directly without cross-bot approval card.
	if rec := doReq(http.MethodPatch, "/api/bots/forge", chiefTok, `{"description":"Builds Pebble"}`); rec.Code != http.StatusOK {
		t.Fatalf("chief PATCH /api/bots/forge = %d %s, want 200", rec.Code, rec.Body.String())
	}
	// Non-primary bot can update itself without approval, and still requires human approval to update another non-private bot.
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
	// Raw vault plaintext reveal remains owner-only (403 vault_forbidden with reason even for Chief).
	assertForbiddenWithReason(doReq(http.MethodPost, "/api/vault/items/any-id/reveal", chiefTok, ""), "chief POST /api/vault/items/any-id/reveal", "owner")
	// Chief cannot silently reassign primaryBotId via PUT /api/settings; proposing via settings card
	// and confirming as human admin reassigns primaryBotId and transfers Chief access immediately.
	assertForbiddenWithReason(doReq(http.MethodPut, "/api/settings", chiefTok, `{"primaryBotId":"worker"}`), "chief silent PUT /api/settings primaryBotId", "send_card")
	cardRec := doReq(http.MethodPost, "/api/bots/assistant/cards", chiefTok, `{"kind":"settings","title":"Transfer Chief","settings":[{"key":"defaults.primaryBotId","value":"worker"}],"wakeOnResolve":false}`)
	tbLazyF(t, cardRec.Code != http.StatusOK, "chief create primaryBotId card = %d %s, want 200", func() []any { return []any{cardRec.Code, cardRec.Body.String()} })
	var createdCard struct {
		Card struct {
			ID string `json:"id"`
		} `json:"card"`
	}
	tbMust(t, json.Unmarshal(cardRec.Body.Bytes(), &createdCard))
	respCard := doReq(http.MethodPost, "/api/cards/"+createdCard.Card.ID+"/respond", adminTok, `{"actionId":"apply"}`)
	tbLazyF(t, respCard.Code != http.StatusOK, "admin confirm primaryBotId card = %d %s, want 200", func() []any { return []any{respCard.Code, respCard.Body.String()} })
	tbFailIf(t, h.PrimaryBotID() != "worker", "expected primaryBotId=worker, got %q", h.PrimaryBotID())
	if rec := doReq(http.MethodGet, "/api/settings", chiefTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("former chief GET /api/settings after reassignment = %d %s, want 200", rec.Code, rec.Body.String())
	}
	assertForbiddenWithReason(doReq(http.MethodPost, "/api/bots", chiefTok, `{"id":"after","name":"After","harness":"opencode"}`), "former chief POST /api/bots after reassignment", "Chief")
	if rec := doReq(http.MethodGet, "/api/settings", nonPrimaryTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("new chief worker GET /api/settings = %d %s, want 200", rec.Code, rec.Body.String())
	}
}

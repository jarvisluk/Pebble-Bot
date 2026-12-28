package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBotRosterEndpointPrivacyAndLegacyStatusRemoved(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(
		t,
		`{
		"http":{"apiToken":"master-tok"},
		"primaryBotId":"alpha",
		"bots":[
			{"id":"alpha","name":"Alpha","tag":"Chief","description":"Team coordinator"},
			{"id":"secret","name":"Secret","tag":"Private","description":"Confidential helper","privateSessions":true,"envRefs":["TOP_SECRET_KEY"],"allowedProjects":["proj-hidden"],"setupCommand":"echo secret-setup"}
		]
	}`,
	)
	mux := srv.srv.Handler

	// Populate sensitive state on the private bot to verify strict redaction.
	tbMust(t, h.Store().UpsertBotLatestStage("secret", state.StageRef{Kind: "file", Path: "private-diary.md"}))
	sess, err := h.Store().EnsureActiveSession("secret", "opencode", "")
	tbMust(t, err)
	_, err = h.Store().AppendMessage(state.ChatMessage{
		BotID:     "secret",
		SessionID: sess.ID,
		Role:      "user",
		Text:      "super secret diary text",
		CreatedAt: "2026-12-28T00:01:00Z",
	})
	tbMust(t, err)
	h.InvalidateBotStatusCache("secret")

	alphaTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha"})
	defer h.RevokeScopedToken(alphaTok)
	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", Role: "computer_use", TaskID: "tsk_cu"})
	defer h.RevokeScopedToken(cuTok)

	doReq := func(method, path, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Host = "127.0.0.1:3789"
		r.Header.Set("Origin", "http://127.0.0.1:3789")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		return rr
	}

	// 1. Legacy duplicate /api/status route is removed.
	if rec := doReq(http.MethodGet, "/api/status", "master-tok", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/status (master) = %d, want 404", rec.Code)
	}
	if rec := doReq(http.MethodGet, "/api/status", alphaTok, ""); rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/status (scoped) = %d, want 403/404", rec.Code)
	}

	// 2. Scoped GET /api/bots?view=roster returns authoritative live roster with selfBotId and only basic identity.
	rosterRec := doReq(http.MethodGet, "/api/bots?view=roster", alphaTok, "")
	if rosterRec.Code != http.StatusOK {
		t.Fatalf("GET /api/bots?view=roster = %d (%s)", rosterRec.Code, rosterRec.Body.String())
	}
	rosterRaw := rosterRec.Body.String()
	for _, leak := range []string{"private-diary.md", "super secret diary text", "TOP_SECRET_KEY", "proj-hidden", "secret-setup", sess.ID} {
		tbFailIf(t, strings.Contains(rosterRaw, leak), "roster leaked sensitive private field %q: %s", leak, rosterRaw)
	}
	var rosterResp struct {
		Bots      []hub.BotRosterEntry `json:"bots"`
		Count     int                  `json:"count"`
		SelfBotID string               `json:"selfBotId"`
	}
	tbMust(t, json.Unmarshal(rosterRec.Body.Bytes(), &rosterResp))
	tbFailIf(t, rosterResp.SelfBotID != "alpha" || rosterResp.Count != 2 || len(rosterResp.Bots) != 2, "unexpected roster header: %+v", rosterResp)
	tbFailIf(t, rosterResp.Bots[0].ID != "alpha" || !rosterResp.Bots[0].IsPrimary || rosterResp.Bots[0].Tag != "Chief" || rosterResp.Bots[0].Description != "Team coordinator", "unexpected alpha roster entry: %+v", rosterResp.Bots[0])
	tbFailIf(t, rosterResp.Bots[1].ID != "secret" || rosterResp.Bots[1].Name != "Secret" || rosterResp.Bots[1].Tag != "Private" || rosterResp.Bots[1].Description != "Confidential helper" || !rosterResp.Bots[1].PrivateSessions, "unexpected secret roster entry: %+v", rosterResp.Bots[1])

	// 3. computer_use worker cannot query /api/bots?view=roster.
	if rec := doReq(http.MethodGet, "/api/bots?view=roster", cuTok, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("computer_use GET /api/bots?view=roster = %d, want 403", rec.Code)
	}

	// 4. Full GET /api/bots for scoped caller strictly redacts private bot session/env/workspace metadata.
	fullScoped := doReq(http.MethodGet, "/api/bots", alphaTok, "")
	if fullScoped.Code != http.StatusOK {
		t.Fatalf("scoped GET /api/bots = %d (%s)", fullScoped.Code, fullScoped.Body.String())
	}
	fullScopedRaw := fullScoped.Body.String()
	for _, leak := range []string{"private-diary.md", "super secret diary text", "TOP_SECRET_KEY", "proj-hidden", "secret-setup", sess.ID} {
		tbFailIf(t, strings.Contains(fullScopedRaw, leak), "scoped GET /api/bots leaked private field %q: %s", leak, fullScopedRaw)
	}
	var scopedResp statusResponse
	tbMust(t, json.Unmarshal(fullScoped.Body.Bytes(), &scopedResp))
	var secScoped *hub.BotStatus
	for i := range scopedResp.Bots {
		if scopedResp.Bots[i].ID == "secret" {
			secScoped = &scopedResp.Bots[i]
			break
		}
	}
	tbFailNowIf(t, secScoped == nil, "missing secret bot in scoped GET /api/bots")
	tbFailIf(t, secScoped.Name != "Secret" || secScoped.Tag != "Private" || secScoped.Description != "Confidential helper" || !secScoped.PrivateSessions, "basic identity lost on redacted private bot: %+v", *secScoped)
	tbFailIf(t, secScoped.Session != nil || secScoped.LastMessage != nil || secScoped.LatestStage != nil || secScoped.Workspace != "" || len(secScoped.EnvRefs) > 0, "private bot fields not fully redacted: %+v", *secScoped)

	// 5. Admin/master token on GET /api/bots still receives full BotStatus including private bot session.
	fullMaster := doReq(http.MethodGet, "/api/bots", "master-tok", "")
	if fullMaster.Code != http.StatusOK {
		t.Fatalf("master GET /api/bots = %d", fullMaster.Code)
	}
	tbFailIf(t, !strings.Contains(fullMaster.Body.String(), sess.ID), "master GET /api/bots should still expose private bot session for UI")
}

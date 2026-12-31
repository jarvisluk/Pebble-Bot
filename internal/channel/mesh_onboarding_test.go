package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/tailscale/tailcat"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newMeshOnboardingTestServer(t *testing.T, apiToken string) (*HTTPServer, *hub.Hub) {
	t.Helper()
	dir := t.TempDir()
	tbMustf(t, tbDrop2(config.EnsureStarterConfig(dir, "opencode")), "ensure starter config: %v")
	cfg, _ := tbVal2(config.Load(dir, ""))(t, "load config: %v")
	enabled := true
	cfg.HTTP, cfg.Mesh = config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: apiToken}, &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
	st := tbVal(state.NewStore(cfg.StateFile))(t, "open state: %v")
	t.Cleanup(func() { _ = st.Close() })
	reg := harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "opencode"})
	h := hub.New(cfg, st, nil, reg)
	tbMustf(t, h.StartMesh(), "start mesh: %v")
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	srv.SetOwnerAuthVerifier(func(context.Context, string) error { return nil })
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	return srv, h
}
func TestMeshInviteCreateQRAndSingleUseJoin(t *testing.T) {
	srv, _ := newMeshOnboardingTestServer(t, "secret-admin-tok")
	handler := srv.srv.Handler
	doReq := func(method, path, auth, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	unauth := doReq(http.MethodPost, "/api/mesh/invites", "", `{}`)
	tbFailIf(t, unauth.Code != http.StatusUnauthorized, "expected 401 without auth, got %d", unauth.Code)
	created := doReq(http.MethodPost, "/api/mesh/invites", "secret-admin-tok", `{"maxUses":1,"ttlSeconds":300}`)
	if created.Code != http.StatusOK {
		t.Fatalf("create invite failed: %d %s", created.Code, created.Body.String())
	}
	var inv struct {
		ID    string `json:"id"`
		URI   string `json:"uri"`
		QRURL string `json:"qrUrl"`
	}
	tbMustf(t, json.Unmarshal(created.Body.Bytes(), &inv), "decode invite: %v")
	tbFailIf(t, inv.ID == "" || !strings.HasPrefix(inv.URI, "pebble://join?") || inv.QRURL == "", "unexpected invite payload: %+v", inv)
	parsed, err := mesh.ParseInviteURI(inv.URI)
	tbFailIf(t, err != nil || parsed.EnrollToken == "", "parse invite uri failed: err=%v parsed=%+v", err, parsed)
	if qrRec := doReq(http.MethodGet, inv.QRURL, "secret-admin-tok", ""); qrRec.Code != http.StatusOK || !strings.Contains(qrRec.Header().Get("Content-Type"), "image/png") || qrRec.Body.Len() < 32 {
		t.Fatalf("unexpected qr response: code=%d ct=%q len=%d", qrRec.Code, qrRec.Header().Get("Content-Type"), qrRec.Body.Len())
	}
	joinerID := tbVal(mesh.GenerateIdentity())(t, "gen joiner: %v")
	joinPayload, _ := json.Marshal(map[string]any{"enrollToken": parsed.EnrollToken, "peerId": joinerID.PeerID.String(), "name": "New MacBook", "os": "darwin", "role": "peer"})
	joinRec := doReq(http.MethodPost, "/api/mesh/join", "", string(joinPayload))
	if joinRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 pending approval on first invite use, got %d %s", joinRec.Code, joinRec.Body.String())
	}
	var pendingResp struct {
		Status    string             `json:"status"`
		ID        string             `json:"id"`
		RequestID string             `json:"requestId"`
		SASCode   string             `json:"sasCode"`
		PollNonce string             `json:"pollNonce"`
		Bootstrap *meshJoinBootstrap `json:"bootstrap"`
	}
	tbMustf(t, json.Unmarshal(joinRec.Body.Bytes(), &pendingResp), "decode pending join resp: %v")
	tbFailIf(t, pendingResp.Status != "pending" || pendingResp.RequestID == "" || pendingResp.SASCode == "" || pendingResp.PollNonce == "" || pendingResp.Bootstrap != nil, "unexpected pending join payload: %+v", pendingResp)
	if reuseRec := doReq(http.MethodPost, "/api/mesh/join", "", string(joinPayload)); reuseRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on exhausted invite, got %d %s", reuseRec.Code, reuseRec.Body.String())
	}
	// Host owner auth rejection must block approval.
	srv.SetOwnerAuthVerifier(func(context.Context, string) error { return ErrOwnerAuthCancelled })
	denyApprove := doReq(http.MethodPost, "/api/mesh/join-requests/"+pendingResp.RequestID+"/approve", "secret-admin-tok", "")
	tbFailIf(t, denyApprove.Code != http.StatusForbidden, "expected 403 when owner auth cancelled, got %d %s", denyApprove.Code, denyApprove.Body.String())
	// Approve with verified host owner auth -> releases unique per-device token (NOT global APIToken).
	srv.SetOwnerAuthVerifier(func(context.Context, string) error { return nil })
	okApprove := doReq(http.MethodPost, "/api/mesh/join-requests/"+pendingResp.RequestID+"/approve", "secret-admin-tok", "")
	if okApprove.Code != http.StatusOK {
		t.Fatalf("expected 200 on approve, got %d %s", okApprove.Code, okApprove.Body.String())
	}
	pollReq := httptest.NewRequest(http.MethodGet, "/api/mesh/join-requests/"+pendingResp.RequestID, nil)
	pollReq.Host = "127.0.0.1:3789"
	pollReq.Header.Set("X-Pebble-Join-Nonce", pendingResp.PollNonce)
	pollRec := httptest.NewRecorder()
	handler.ServeHTTP(pollRec, pollReq)
	if pollRec.Code != http.StatusOK {
		t.Fatalf("poll approved invite join failed: %d %s", pollRec.Code, pollRec.Body.String())
	}
	var approvedResp struct {
		Status    string             `json:"status"`
		Bootstrap *meshJoinBootstrap `json:"bootstrap"`
	}
	tbMustf(t, json.Unmarshal(pollRec.Body.Bytes(), &approvedResp), "decode poll resp: %v")
	tbFailIf(t, approvedResp.Status != "approved" || approvedResp.Bootstrap == nil || !strings.HasPrefix(approvedResp.Bootstrap.Token, "pbd_") || approvedResp.Bootstrap.Token == "secret-admin-tok" || approvedResp.Bootstrap.MeshLink == "" || approvedResp.Bootstrap.MeshID == "", "unexpected approved bootstrap payload: %+v", approvedResp)
}
func TestLANJoinRequestZeroTrustSASApproveAndReplayGuard(t *testing.T) {
	srv, h := newMeshOnboardingTestServer(t, "lan-secret-tok")
	handler := srv.srv.Handler
	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	joinerID := tbVal(mesh.GenerateIdentity())(t, "gen joiner: %v")
	reqBody, _ := json.Marshal(map[string]any{"peerId": joinerID.PeerID.String(), "name": "iPhone Air", "os": "ios", "role": "client_only", "nonce": "nonce-abcdef123456"})
	wanReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests", bytes.NewReader(reqBody))
	wanReq.Host, wanReq.RemoteAddr = "127.0.0.1:3789", "8.8.8.8:44321"
	wanRec := httptest.NewRecorder()
	handler.ServeHTTP(wanRec, wanReq)
	if wanRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for public WAN IP, got %d %s", wanRec.Code, wanRec.Body.String())
	}
	lanReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests", bytes.NewReader(reqBody))
	lanReq.Host, lanReq.RemoteAddr = "127.0.0.1:3789", "192.168.1.42:51234"
	lanRec := httptest.NewRecorder()
	handler.ServeHTTP(lanRec, lanReq)
	if lanRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 for LAN join request, got %d %s", lanRec.Code, lanRec.Body.String())
	}
	var created struct {
		ID            string `json:"id"`
		Status        string `json:"status"`
		SASCode       string `json:"sasCode"`
		InviterPeerID string `json:"inviterPeerId"`
	}
	tbMustf(t, json.Unmarshal(lanRec.Body.Bytes(), &created), "decode created: %v")
	wantSAS := mesh.ComputeSASCode(created.InviterPeerID, joinerID.PeerID.String(), "nonce-abcdef123456")
	tbFailIf(t, created.SASCode != wantSAS, "SAS mismatch: got %q want %q", created.SASCode, wantSAS)
	select {
	case ev := <-subCh:
		tbFailIf(t, ev.Type != "mesh_join_request", "expected mesh_join_request SSE event, got %q", ev.Type)
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for mesh_join_request SSE event")
	}
	badNonceReq := httptest.NewRequest(http.MethodGet, "/api/mesh/join-requests/"+created.ID+"?nonce=wrong-nonce-value", nil)
	badNonceReq.Host = "127.0.0.1:3789"
	badNonceRec := httptest.NewRecorder()
	handler.ServeHTTP(badNonceRec, badNonceReq)
	tbFailIf(t, badNonceRec.Code != http.StatusUnauthorized, "expected 401 with wrong nonce, got %d", badNonceRec.Code)
	approveReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests/"+created.ID+"/approve", nil)
	approveReq.Host, approveReq.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
	approveReq.Header.Set("Authorization", "Bearer lan-secret-tok")
	approveRec := httptest.NewRecorder()
	handler.ServeHTTP(approveRec, approveReq)
	if approveRec.Code != http.StatusOK {
		t.Fatalf("approve failed: %d %s", approveRec.Code, approveRec.Body.String())
	}
	poll1 := httptest.NewRequest(http.MethodGet, "/api/mesh/join-requests/"+created.ID, nil)
	poll1.Host = "127.0.0.1:3789"
	poll1.Header.Set("X-Pebble-Join-Nonce", "nonce-abcdef123456")
	poll1Rec := httptest.NewRecorder()
	handler.ServeHTTP(poll1Rec, poll1)
	if poll1Rec.Code != http.StatusOK {
		t.Fatalf("poll1 failed: %d %s", poll1Rec.Code, poll1Rec.Body.String())
	}
	var p1 struct {
		Status    string             `json:"status"`
		Bootstrap *meshJoinBootstrap `json:"bootstrap"`
	}
	tbMustf(t, json.Unmarshal(poll1Rec.Body.Bytes(), &p1), "decode poll1: %v")
	tbFailIf(t, p1.Status != "approved" || p1.Bootstrap == nil || !strings.HasPrefix(p1.Bootstrap.Token, "pbd_") || p1.Bootstrap.Token == "lan-secret-tok", "unexpected first poll bootstrap: %+v", p1)
	poll2 := httptest.NewRequest(http.MethodGet, "/api/mesh/join-requests/"+created.ID, nil)
	poll2.Host = "127.0.0.1:3789"
	poll2.Header.Set("X-Pebble-Join-Nonce", "nonce-abcdef123456")
	poll2Rec := httptest.NewRecorder()
	handler.ServeHTTP(poll2Rec, poll2)
	var p2 struct {
		Status    string             `json:"status"`
		Bootstrap *meshJoinBootstrap `json:"bootstrap"`
	}
	_ = json.Unmarshal(poll2Rec.Body.Bytes(), &p2)
	tbFailIf(t, p2.Bootstrap != nil, "expected bootstrap to be one-shot and nil on second poll, got %+v", p2.Bootstrap)
}
func TestOnboardingTwoLayerStateAndNodeNameUpdate(t *testing.T) {
	srv, h := newMeshOnboardingTestServer(t, "tok")
	handler := srv.srv.Handler
	tbMustf(t, h.SetOnboardingCompleted(true), "set onboarding completed: %v")
	tbMustf(t, h.SetLocalSetupCompleted(false), "set local setup false: %v")
	req := httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings failed: %d %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Onboarding struct {
			Completed           bool   `json:"completed"`
			NeedsSetup          bool   `json:"needsSetup"`
			MeshInitialized     bool   `json:"meshInitialized"`
			LocalSetupCompleted bool   `json:"localSetupCompleted"`
			NeedsLocalSetup     bool   `json:"needsLocalSetup"`
			RecommendedTier     string `json:"recommendedTier"`
		} `json:"onboarding"`
	}
	tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &payload), "decode settings: %v")
	tbFailIf(t, !payload.Onboarding.MeshInitialized || payload.Onboarding.LocalSetupCompleted || !payload.Onboarding.NeedsLocalSetup || !payload.Onboarding.NeedsSetup, "expected meshInitialized=true and needsLocalSetup=true, got %+v", payload.Onboarding)
	put := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"localSetupCompleted":true,"node":{"name":"Studio Mac","priorityTier":"primary"}}`))
	put.Host = "127.0.0.1:3789"
	put.Header.Set("Authorization", "Bearer tok")
	putRec := httptest.NewRecorder()
	handler.ServeHTTP(putRec, put)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT settings failed: %d %s", putRec.Code, putRec.Body.String())
	}
	if !h.LocalSetupCompleted() || h.NodeSettings().Name != "Studio Mac" || h.NodeSettings().PriorityTier != "primary" {
		t.Fatalf("expected updated local setup & node name, got local=%v node=%+v", h.LocalSetupCompleted(), h.NodeSettings())
	}
}
func TestMeshJoinAcceptsAdminBearerTokenForLegacyMigration(t *testing.T) {
	srv, _ := newMeshOnboardingTestServer(t, "secret-admin-tok")
	joiner := tbVal(mesh.GenerateIdentity())(t, "gen joiner: %v")
	payload := `{"peerId":"` + joiner.PeerID.String() + `","name":"Migrated Mac","role":"peer","priorityTier":"standard"}`
	badReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join", strings.NewReader(payload))
	badReq.Host = "127.0.0.1:3789"
	badReq.Header.Set("Authorization", "Bearer wrong-tok")
	badRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong bearer token, got %d %s", badRec.Code, badRec.Body.String())
	}
	okReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join", strings.NewReader(payload))
	okReq.Host = "127.0.0.1:3789"
	okReq.Header.Set("Authorization", "Bearer secret-admin-tok")
	okRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid admin bearer token, got %d %s", okRec.Code, okRec.Body.String())
	}
	var resp struct {
		OK        bool              `json:"ok"`
		Bootstrap meshJoinBootstrap `json:"bootstrap"`
	}
	tbMustf(t, json.Unmarshal(okRec.Body.Bytes(), &resp), "decode join resp: %v")
	tbFailIf(t, !resp.OK || !strings.HasPrefix(resp.Bootstrap.Token, "pbd_") || resp.Bootstrap.Token == "secret-admin-tok" || resp.Bootstrap.MeshLink == "", "unexpected bearer join bootstrap: %+v", resp)
}
func TestMeshInviteIncludesTailcatAddrFallbackFromReadyLink(t *testing.T) {
	srv, _ := newMeshOnboardingTestServer(t, "secret-admin-tok")
	wantTC := string(tailcat.NewPrivateKey().Public.Addr())
	srv.tailcat.mu.Lock()
	srv.tailcat.state, srv.tailcat.link = "ready", "tailcat://connect/"+wantTC+"?port=3789"
	srv.tailcat.mu.Unlock()
	req := httptest.NewRequest(http.MethodPost, "/api/mesh/invites", strings.NewReader(`{"maxUses":2,"ttlSeconds":300}`))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer secret-admin-tok")
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("create invite status=%d body=%s", rec.Code, rec.Body.String())
	}
	var inv meshInviteRecord
	tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &inv), "decode invite: %v")
	parsed, err := mesh.ParseInviteURI(inv.URI)
	if err != nil {
		t.Fatalf("ParseInviteURI(%q): %v", inv.URI, err)
	}
	if parsed.Tailcat != wantTC {
		t.Fatalf("expected invite URI to include tc=%s, got %q (uri=%q)", wantTC, parsed.Tailcat, inv.URI)
	}
	hasTailcat := false
	for _, ch := range inv.Channels {
		zzSet(ch == "tailcat", &hasTailcat, true)
	}
	if !hasTailcat {
		t.Fatalf("expected invite channels to include tailcat, got %v", inv.Channels)
	}
	subID, evCh := srv.hub.Subscribe()
	defer srv.hub.Unsubscribe(subID)
	joinBody := `{"enrollToken":"` + parsed.EnrollToken + `","name":"iPhone 16 Pro","os":"ios","role":"client_only"}`
	joinReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join", strings.NewReader(joinBody))
	joinReq.Host = "127.0.0.1:3789"
	joinRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(joinRec, joinReq)
	if joinRec.Code != http.StatusAccepted {
		t.Fatalf("join via invite status=%d body=%s", joinRec.Code, joinRec.Body.String())
	}
	gotInviteUsed, deadline := false, time.After(500*time.Millisecond)
	for !gotInviteUsed {
		select {
		case ev := <-evCh:
			zzSet(ev.Type == "mesh_invite_used", &gotInviteUsed, true)
		case <-deadline:
			t.Fatalf("expected mesh_invite_used SSE event after join")
		}
	}
	listReq := httptest.NewRequest(http.MethodGet, "/api/mesh/invites", nil)
	listReq.Host = "127.0.0.1:3789"
	listReq.Header.Set("Authorization", "Bearer secret-admin-tok")
	listRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(listRec, listReq)
	tbFailIf(t, listRec.Code != http.StatusOK, "list invites status=%d", listRec.Code)
	var listResp struct {
		Invites []meshInviteRecord `json:"invites"`
	}
	tbMustf(t, json.Unmarshal(listRec.Body.Bytes(), &listResp), "decode list invites: %v")
	if len(listResp.Invites) != 1 || listResp.Invites[0].UsedCount != 1 || listResp.Invites[0].MaxUses != 2 {
		t.Fatalf("unexpected listed invites after join: %+v", listResp.Invites)
	}
}

func TestMeshJoinIncludeBootstrapReturnsBothPayloads(t *testing.T) {
	srv, _ := newMeshOnboardingTestServer(t, "secret-inline-tok")
	handler := srv.srv.Handler

	// Unauthorized request with includeBootstrap=1 must still be rejected with 401 and no appBootstrap leak.
	unauthReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join?includeBootstrap=1", strings.NewReader(`{"enrollToken":"invalid","includeBootstrap":true}`))
	unauthReq.Host = "127.0.0.1:3789"
	unauthRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthorized join, got %d", unauthRec.Code)
	}
	if strings.Contains(unauthRec.Body.String(), "appBootstrap") {
		t.Fatalf("unauthorized join response must not include appBootstrap: %s", unauthRec.Body.String())
	}

	// Create invite and join with JSON includeBootstrap: true.
	createReq := httptest.NewRequest(http.MethodPost, "/api/mesh/invites", strings.NewReader(`{"maxUses":2,"ttlSeconds":300}`))
	createReq.Host = "127.0.0.1:3789"
	createReq.Header.Set("Authorization", "Bearer secret-inline-tok")
	createRec := httptest.NewRecorder()
	handler.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusOK {
		t.Fatalf("create invite failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var inv meshInviteRecord
	tbMustf(t, json.Unmarshal(createRec.Body.Bytes(), &inv), "decode invite: %v")
	parsed, err := mesh.ParseInviteURI(inv.URI)
	tbMustf(t, err, "parse invite uri: %v")

	joinBody, _ := json.Marshal(map[string]any{
		"enrollToken":      parsed.EnrollToken,
		"name":             "Pixel Test",
		"os":               "android",
		"role":             "client_only",
		"includeBootstrap": true,
	})
	joinReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join", bytes.NewReader(joinBody))
	joinReq.Host = "127.0.0.1:3789"
	joinRec := httptest.NewRecorder()
	handler.ServeHTTP(joinRec, joinReq)
	if joinRec.Code != http.StatusAccepted {
		t.Fatalf("join with includeBootstrap expected 202 pending, got %d %s", joinRec.Code, joinRec.Body.String())
	}
	if strings.Contains(joinRec.Body.String(), "appBootstrap") {
		t.Fatalf("pending join response must not leak appBootstrap before approval: %s", joinRec.Body.String())
	}
	var pend struct {
		RequestID string `json:"requestId"`
		PollNonce string `json:"pollNonce"`
	}
	tbMustf(t, json.Unmarshal(joinRec.Body.Bytes(), &pend), "decode pending resp: %v")
	appReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests/"+pend.RequestID+"/approve", nil)
	appReq.Host, appReq.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
	appReq.Header.Set("Authorization", "Bearer secret-inline-tok")
	appRec := httptest.NewRecorder()
	handler.ServeHTTP(appRec, appReq)
	if appRec.Code != http.StatusOK {
		t.Fatalf("approve pending join failed: %d %s", appRec.Code, appRec.Body.String())
	}
	pollReq := httptest.NewRequest(http.MethodGet, "/api/mesh/join-requests/"+pend.RequestID, nil)
	pollReq.Host = "127.0.0.1:3789"
	pollReq.Header.Set("X-Pebble-Join-Nonce", pend.PollNonce)
	pollRec := httptest.NewRecorder()
	handler.ServeHTTP(pollRec, pollReq)
	if pollRec.Code != http.StatusOK {
		t.Fatalf("poll approved join failed: %d %s", pollRec.Code, pollRec.Body.String())
	}
	var resp struct {
		OK           bool              `json:"ok"`
		Status       string            `json:"status"`
		Bootstrap    meshJoinBootstrap `json:"bootstrap"`
		AppBootstrap *struct {
			Bots                []map[string]any `json:"bots"`
			BotPreviewsIncluded bool             `json:"botPreviewsIncluded"`
			Server              map[string]any   `json:"server"`
		} `json:"appBootstrap"`
	}
	tbMustf(t, json.Unmarshal(pollRec.Body.Bytes(), &resp), "decode poll resp: %v")
	if resp.Status != "approved" || !strings.HasPrefix(resp.Bootstrap.Token, "pbd_") || resp.Bootstrap.Token == "secret-inline-tok" || resp.Bootstrap.MeshLink == "" {
		t.Fatalf("unexpected mesh bootstrap: %+v", resp.Bootstrap)
	}
	if resp.AppBootstrap == nil || !resp.AppBootstrap.BotPreviewsIncluded || resp.AppBootstrap.Server == nil {
		t.Fatalf("expected populated appBootstrap in approved poll response, got %+v", resp.AppBootstrap)
	}

	// Also verify query param ?includeBootstrap=1 with admin bearer token.
	qReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join?includeBootstrap=1", strings.NewReader(`{"name":"iOS Test","os":"ios","role":"client_only"}`))
	qReq.Host = "127.0.0.1:3789"
	qReq.Header.Set("Authorization", "Bearer secret-inline-tok")
	qRec := httptest.NewRecorder()
	handler.ServeHTTP(qRec, qReq)
	if qRec.Code != http.StatusOK {
		t.Fatalf("bearer join with query includeBootstrap=1 failed: %d %s", qRec.Code, qRec.Body.String())
	}
	resp.AppBootstrap = nil
	tbMustf(t, json.Unmarshal(qRec.Body.Bytes(), &resp), "decode query join resp: %v")
	if resp.AppBootstrap == nil || !resp.AppBootstrap.BotPreviewsIncluded {
		t.Fatalf("expected appBootstrap via query param, got %+v", resp.AppBootstrap)
	}
}

func TestCollectLocalAdvertisableMeshAddrsCacheConsistency(t *testing.T) {
	srv, _ := newMeshOnboardingTestServer(t, "secret-addrs-tok")
	first := srv.collectLocalAdvertisableMeshAddrs()
	if len(first) == 0 {
		t.Fatalf("expected at least one local advertisable mesh addr")
	}
	srv.meshOnboard.mu.Lock()
	cachedAt := srv.meshOnboard.addrsCacheAt
	srv.meshOnboard.mu.Unlock()
	if cachedAt.IsZero() {
		t.Fatalf("expected addrsCacheAt to be populated")
	}
	// Mutating the returned slice must not corrupt the cached slice.
	orig0 := first[0]
	first[0] = "corrupted:0"
	second := srv.collectLocalAdvertisableMeshAddrs()
	if len(second) != len(first) || second[0] != orig0 {
		t.Fatalf("cached addrs corrupted or inconsistent: got %v want first=%q", second, orig0)
	}
}

func TestMeshInviteIncludesMeshIDAndMeshSize(t *testing.T) {
	srv, h := newMeshOnboardingTestServer(t, "mesh-size-tok")
	handler := srv.srv.Handler

	createInvite := func(body string) meshInviteRecord {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/mesh/invites", strings.NewReader(body))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
		req.Header.Set("Authorization", "Bearer mesh-size-tok")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("create invite failed: %d %s", rec.Code, rec.Body.String())
		}
		var inv meshInviteRecord
		tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &inv), "decode invite: %v")
		return inv
	}

	inv1 := createInvite(`{"maxUses":2,"ttlSeconds":300}`)
	tbFailIf(t, inv1.MeshID == "" || inv1.MeshID != srv.meshFingerprint(), "expected meshId=%q, got %q", srv.meshFingerprint(), inv1.MeshID)
	tbFailIf(t, inv1.MeshSize != 1, "expected standalone meshSize=1, got %d", inv1.MeshSize)
	parsed1, err := mesh.ParseInviteURI(inv1.URI)
	tbMustf(t, err, "parse invite 1: %v")
	tbFailIf(t, parsed1.MeshID != inv1.MeshID || parsed1.MeshSize != 1, "parsed URI mismatch: %+v", parsed1)

	// Simulate a second peer in the Mesh via fleet peer observation so cachedMeshPeerCount() > 1.
	srv.fleetObsMu.Lock()
	if srv.fleetPeerObs == nil {
		srv.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	srv.fleetPeerObs["peer-mac-mini"] = cluster.PeerObservation{HostID: "peer-mac-mini", Online: true}
	srv.fleetObsMu.Unlock()
	_ = h

	inv2 := createInvite(`{"maxUses":2,"ttlSeconds":300}`)
	tbFailIf(t, inv2.MeshSize < 2, "expected multi-device meshSize >= 2, got %d", inv2.MeshSize)
	parsed2, err := mesh.ParseInviteURI(inv2.URI)
	tbMustf(t, err, "parse invite 2: %v")
	tbFailIf(t, parsed2.MeshSize != inv2.MeshSize, "expected URI s=%d, got %d (uri=%q)", inv2.MeshSize, parsed2.MeshSize, inv2.URI)
}

func TestMeshPullEnrollSingleUseAndDirectionPullApprove(t *testing.T) {
	// srvMesh is the existing multi-device Mesh; srvNew is the standalone computer being pulled in.
	srvMesh, _ := newMeshOnboardingTestServer(t, "mesh-admin-tok")
	srvNew, _ := newMeshOnboardingTestServer(t, "new-admin-tok")

	doReq := func(h http.Handler, method, path, auth, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Direct pullEnroll=true invite forces maxUses=1, immediately approves on first redemption, and rejects reuse.
	pullInvRec := doReq(srvMesh.srv.Handler, http.MethodPost, "/api/mesh/invites", "mesh-admin-tok", `{"maxUses":5,"ttlSeconds":300,"pullEnroll":true}`)
	if pullInvRec.Code != http.StatusOK {
		t.Fatalf("create pullEnroll invite failed: %d %s", pullInvRec.Code, pullInvRec.Body.String())
	}
	tbFailIf(t, strings.Contains(pullInvRec.Body.String(), "pullEnroll"), "internal pullEnroll flag must not be serialized in JSON: %s", pullInvRec.Body.String())
	var pullInv meshInviteRecord
	tbMustf(t, json.Unmarshal(pullInvRec.Body.Bytes(), &pullInv), "decode pullEnroll invite: %v")
	tbFailIf(t, pullInv.MaxUses != 1, "expected pullEnroll invite to force maxUses=1, got %d", pullInv.MaxUses)
	parsedPull, err := mesh.ParseInviteURI(pullInv.URI)
	tbMustf(t, err, "parse pull invite uri: %v")

	directJoiner := tbVal(mesh.GenerateIdentity())(t, "gen direct joiner: %v")
	directBody, _ := json.Marshal(map[string]any{
		"enrollToken": parsedPull.EnrollToken,
		"peerId":      directJoiner.PeerID.String(),
		"name":        "Direct Pull Mac",
		"os":          "darwin",
		"role":        "peer",
	})
	directRec := doReq(srvMesh.srv.Handler, http.MethodPost, "/api/mesh/join", "", string(directBody))
	if directRec.Code != http.StatusOK {
		t.Fatalf("expected 200 immediate approval for pullEnroll invite, got %d %s", directRec.Code, directRec.Body.String())
	}
	var directResp struct {
		OK        bool               `json:"ok"`
		Status    string             `json:"status"`
		Bootstrap *meshJoinBootstrap `json:"bootstrap"`
	}
	tbMustf(t, json.Unmarshal(directRec.Body.Bytes(), &directResp), "decode direct pull resp: %v")
	tbFailIf(t, !directResp.OK || directResp.Status != "approved" || directResp.Bootstrap == nil || !strings.HasPrefix(directResp.Bootstrap.Token, "pbd_"),
		"unexpected direct pull-enroll response: %+v", directResp)

	// Reusing the single-use pullEnroll invite must fail with 401.
	reuseRec := doReq(srvMesh.srv.Handler, http.MethodPost, "/api/mesh/join", "", string(directBody))
	tbFailIf(t, reuseRec.Code != http.StatusUnauthorized, "expected 401 on reused pullEnroll invite, got %d %s", reuseRec.Code, reuseRec.Body.String())

	// 2. Full direction="pull" approval flow over real QUIC mesh transport:
	//    srvMesh mints a fresh pullEnroll invite, submits a direction="pull" join to srvNew,
	//    and when srvNew's owner approves, srvNew backs up its current profile and joins srvMesh via tunnel.JoinMeshByInvite.
	pullInv2Rec := doReq(srvMesh.srv.Handler, http.MethodPost, "/api/mesh/invites", "mesh-admin-tok", `{"pullEnroll":true,"ttlSeconds":300}`)
	if pullInv2Rec.Code != http.StatusOK {
		t.Fatalf("create pullEnroll invite 2 failed: %d %s", pullInv2Rec.Code, pullInv2Rec.Body.String())
	}
	var pullInv2 meshInviteRecord
	tbMustf(t, json.Unmarshal(pullInv2Rec.Body.Bytes(), &pullInv2), "decode pullEnroll invite 2: %v")
	parsedPull2, err := mesh.ParseInviteURI(pullInv2.URI)
	tbMustf(t, err, "parse pull invite 2: %v")
	// Build loopback-reachable target invite URI pointing directly at srvMesh's test MeshNode.
	targetInviteURI := mesh.FormatInviteURI(mesh.InvitePayload{
		Version:     1,
		PeerID:      srvMesh.hub.MeshNode().PeerID().String(),
		EnrollToken: parsedPull2.EnrollToken,
		Addrs:       []string{srvMesh.hub.MeshNode().LocalAddr().String()},
		Name:        srvMesh.localDeviceDisplayName(),
		MeshID:      srvMesh.meshFingerprint(),
		MeshSize:    2,
	})

	// Seed a sentinel vault file on srvNew so we can verify automatic backup on pull approval.
	origNewMeshID := srvNew.meshFingerprint()
	newStateDir := srvNew.meshProfileStateDir()
	prePullVault := filepath.Join(newStateDir, "vault", "pre-pull.json")
	tbMustf(t, os.MkdirAll(filepath.Dir(prePullVault), 0o700), "mkdir srvNew vault: %v")
	tbMustf(t, os.WriteFile(prePullVault, []byte(`{"origin":"srvNew"}`), 0o600), "write pre-pull vault: %v")

	// srvNew creates its unified QR invite.
	newInvRec := doReq(srvNew.srv.Handler, http.MethodPost, "/api/mesh/invites", "new-admin-tok", `{"maxUses":1,"ttlSeconds":300}`)
	if newInvRec.Code != http.StatusOK {
		t.Fatalf("create srvNew invite failed: %d %s", newInvRec.Code, newInvRec.Body.String())
	}
	var newInv meshInviteRecord
	tbMustf(t, json.Unmarshal(newInvRec.Body.Bytes(), &newInv), "decode srvNew invite: %v")
	parsedNewInv, err := mesh.ParseInviteURI(newInv.URI)
	tbMustf(t, err, "parse srvNew invite: %v")

	// Initiator sends direction="pull" join request to srvNew with targetInviteUri.
	pullReqBody, _ := json.Marshal(map[string]any{
		"enrollToken":     parsedNewInv.EnrollToken,
		"peerId":          srvMesh.hub.MeshNode().PeerID().String(),
		"name":            "Studio Mesh",
		"os":              "darwin",
		"role":            "peer",
		"direction":       "pull",
		"targetMeshId":    srvMesh.meshFingerprint(),
		"targetMeshName":  "Studio Mesh",
		"targetInviteUri": targetInviteURI,
	})
	pendRec := doReq(srvNew.srv.Handler, http.MethodPost, "/api/mesh/join", "", string(pullReqBody))
	if pendRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 pending for direction=pull join, got %d %s", pendRec.Code, pendRec.Body.String())
	}
	var pendResp struct {
		RequestID string `json:"requestId"`
		PollNonce string `json:"pollNonce"`
	}
	tbMustf(t, json.Unmarshal(pendRec.Body.Bytes(), &pendResp), "decode pend resp: %v")

	// Verify GET /api/mesh/join-requests exposes direction, targetMeshId, targetMeshName (and hides targetInviteUri).
	listReqsRec := doReq(srvNew.srv.Handler, http.MethodGet, "/api/mesh/join-requests", "new-admin-tok", "")
	tbFailIf(t, listReqsRec.Code != http.StatusOK, "list join requests failed: %d", listReqsRec.Code)
	tbFailIf(t, strings.Contains(listReqsRec.Body.String(), parsedPull2.EnrollToken), "join-requests view must not leak targetInviteUri token")
	var reqList struct {
		Requests []lanJoinRequestView `json:"requests"`
	}
	tbMustf(t, json.Unmarshal(listReqsRec.Body.Bytes(), &reqList), "decode join-requests: %v")
	tbFailIf(t, len(reqList.Requests) != 1 || reqList.Requests[0].Direction != "pull" || reqList.Requests[0].TargetMeshID != srvMesh.meshFingerprint() || reqList.Requests[0].TargetMeshName != "Studio Mesh",
		"unexpected join request view: %+v", reqList.Requests)

	// Approve on srvNew -> backs up srvNew profile and calls tunnel.JoinMeshByInvite against srvMesh!
	approveRec := doReq(srvNew.srv.Handler, http.MethodPost, "/api/mesh/join-requests/"+pendResp.RequestID+"/approve", "new-admin-tok", "")
	if approveRec.Code != http.StatusOK {
		t.Fatalf("approve direction=pull failed: %d %s", approveRec.Code, approveRec.Body.String())
	}
	var approveResp struct {
		OK        bool               `json:"ok"`
		Status    string             `json:"status"`
		Direction string             `json:"direction"`
		Bootstrap *meshJoinBootstrap `json:"bootstrap"`
	}
	tbMustf(t, json.Unmarshal(approveRec.Body.Bytes(), &approveResp), "decode pull approve resp: %v")
	tbFailIf(t, !approveResp.OK || approveResp.Status != "approved" || approveResp.Direction != "pull" || approveResp.Bootstrap == nil || approveResp.Bootstrap.MeshID != srvMesh.meshFingerprint() || !strings.HasPrefix(approveResp.Bootstrap.Token, "pbd_"),
		"unexpected pull approve response: %+v", approveResp)

	// Verify srvNew adopted the target cluster's immutable genesis meshId after joining srvMesh.
	tbFailIf(t, srvNew.meshFingerprint() != srvMesh.meshFingerprint(),
		"expected pulled-in node meshId=%q to match target cluster meshId=%q", srvNew.meshFingerprint(), srvMesh.meshFingerprint())

	// Verify srvNew's previous Mesh profile was automatically backed up under its old meshId before joining srvMesh.
	backedUpVault := filepath.Join(newStateDir, meshProfilesDirName, origNewMeshID, "vault", "pre-pull.json")
	rawBackup, err := os.ReadFile(backedUpVault)
	tbMustf(t, err, "expected pre-pull vault backup at %s: %v", backedUpVault, err)
	tbFailIf(t, string(rawBackup) != `{"origin":"srvNew"}`, "unexpected backed up vault content: %q", string(rawBackup))
}

func TestLANJoinRequestNotFoundAndExpiryBroadcast(t *testing.T) {
	srv, h := newMeshOnboardingTestServer(t, "lan-expiry-tok")
	handler := srv.srv.Handler
	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// 1. Missing join request returns 404 with structured join_request_not_found code for both approve & reject.
	for _, action := range []string{"approve", "reject"} {
		req := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests/ljr_missing/"+action, nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer lan-expiry-tok")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		tbFailIf(t, rec.Code != http.StatusNotFound, "%s missing request: expected 404, got %d %s", action, rec.Code, rec.Body.String())
		var errBody struct {
			Code  string `json:"code"`
			Error string `json:"error"`
		}
		tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &errBody), "decode %s 404 body: %v", action)
		tbFailIf(t, errBody.Code != "join_request_not_found", "%s missing request: expected code join_request_not_found, got %q", action, errBody.Code)
	}

	// 2. Expiring a pending join request broadcasts mesh_join_request_resolved and rejects subsequent actions with 409 join_request_expired.
	now := time.Now().UTC()
	expRec := &lanJoinRequestRecord{
		ID:        "ljr_fast_expire",
		PeerID:    "peer-fast-expire",
		Name:      "iPhone",
		OS:        "ios",
		Role:      "client_only",
		SASCode:   "945325",
		Status:    "pending",
		CreatedAt: now,
		ExpiresAt: now.Add(40 * time.Millisecond),
		nonce:     "nonce-fast-expire",
		notifyCh:  make(chan struct{}),
	}
	srv.meshOnboard.mu.Lock()
	if srv.meshOnboard.joinReqs == nil {
		srv.meshOnboard.joinReqs = make(map[string]*lanJoinRequestRecord)
	}
	srv.meshOnboard.joinReqs[expRec.ID] = expRec
	srv.scheduleLANJoinRequestExpiryLocked(expRec)
	srv.meshOnboard.mu.Unlock()

	deadline := time.After(2 * time.Second)
	gotResolved := false
	for !gotResolved {
		select {
		case ev := <-subCh:
			if ev.Type == "mesh_join_request_resolved" {
				gotResolved = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for mesh_join_request_resolved expiry broadcast")
		}
	}

	rejReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests/"+expRec.ID+"/reject", nil)
	rejReq.Host = "127.0.0.1:3789"
	rejReq.Header.Set("Authorization", "Bearer lan-expiry-tok")
	rejRec := httptest.NewRecorder()
	handler.ServeHTTP(rejRec, rejReq)
	tbFailIf(t, rejRec.Code != http.StatusConflict, "expected 409 for expired reject, got %d %s", rejRec.Code, rejRec.Body.String())
	var conflictBody struct {
		Code   string `json:"code"`
		Status string `json:"status"`
	}
	tbMustf(t, json.Unmarshal(rejRec.Body.Bytes(), &conflictBody), "decode conflict body: %v")
	tbFailIf(t, conflictBody.Code != "join_request_expired" || conflictBody.Status != "expired", "unexpected conflict body: %+v", conflictBody)
}

func TestMeshPullEnrollPreflightCircuitBreakerAndNonEmptyGuard(t *testing.T) {
	t.Parallel()
	srvMesh, _ := newMeshOnboardingTestServer(t, "mesh-admin-tok")
	srvTarget, hubTarget := newMeshOnboardingTestServer(t, "target-admin-tok")
	origTargetMeshID := srvTarget.meshFingerprint()

	doReq := func(h http.Handler, method, path, auth, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 0. Verify ResolvePairingDirectionWithContext wrapper is fail-closed for standalone & untrusted targets.
	falseVal := false
	trueVal := true
	tbFailIf(t, srvMesh.resolvePairingDirection(mesh.PairingNodeContext{
		PeerID:       srvTarget.hub.MeshNode().PeerID().String(),
		MeshID:       origTargetMeshID,
		MeshSize:     1,
		PebbleLinked: &falseVal,
	}) != mesh.PairingDirectionJoinTarget, "standalone target must resolve to join_target")
	tbFailIf(t, srvMesh.resolvePairingDirection(mesh.PairingNodeContext{
		PeerID:       srvMesh.hub.MeshNode().PeerID().String(),
		MeshID:       srvMesh.meshFingerprint(),
		MeshSize:     1,
		PebbleLinked: &trueVal,
	}) != mesh.PairingDirectionAlreadySameMesh, "same peer must resolve to same_mesh")

	// 1. pullEnroll=true invite rejects standalone (pebbleLinked=false), targetMeshId mismatch, and self-pairing WITHOUT burning the single-use invite.
	pullInvRec := doReq(srvMesh.srv.Handler, http.MethodPost, "/api/mesh/invites", "mesh-admin-tok", `{"pullEnroll":true,"ttlSeconds":300}`)
	if pullInvRec.Code != http.StatusOK {
		t.Fatalf("create pullEnroll invite failed: %d %s", pullInvRec.Code, pullInvRec.Body.String())
	}
	var pullInv meshInviteRecord
	tbMustf(t, json.Unmarshal(pullInvRec.Body.Bytes(), &pullInv), "decode pullEnroll invite: %v")
	tbFailIf(t, !pullInv.PebbleLinked, "expected pebbleLinked=true on invite record")
	parsedPull, err := mesh.ParseInviteURI(pullInv.URI)
	tbMustf(t, err, "parse pull invite uri: %v")
	tbFailIf(t, parsedPull.PebbleLinked == nil || !*parsedPull.PebbleLinked, "expected pl=1 in invite URI %q", pullInv.URI)

	// 1a. Standalone caller (pebbleLinked=false) -> 409 standalone_pull_unsupported, invite NOT burned.
	standaloneBody, _ := json.Marshal(map[string]any{
		"enrollToken":  parsedPull.EnrollToken,
		"peerId":       srvTarget.hub.MeshNode().PeerID().String(),
		"name":         "Standalone Box",
		"pebbleLinked": false,
	})
	standaloneRec := doReq(srvMesh.srv.Handler, http.MethodPost, "/api/mesh/join", "", string(standaloneBody))
	tbFailIf(t, standaloneRec.Code != http.StatusConflict || !strings.Contains(standaloneRec.Body.String(), mesh.PairingErrCodeStandalonePullUnsupported),
		"expected 409 standalone_pull_unsupported, got %d %s", standaloneRec.Code, standaloneRec.Body.String())

	// 1b. Mismatched targetMeshId -> 409 mesh_id_mismatch, invite NOT burned.
	mismatchBody, _ := json.Marshal(map[string]any{
		"enrollToken":  parsedPull.EnrollToken,
		"peerId":       srvTarget.hub.MeshNode().PeerID().String(),
		"name":         "Target Box",
		"targetMeshId": "deadbeefcafe",
		"pebbleLinked": true,
	})
	mismatchRec := doReq(srvMesh.srv.Handler, http.MethodPost, "/api/mesh/join", "", string(mismatchBody))
	tbFailIf(t, mismatchRec.Code != http.StatusConflict || !strings.Contains(mismatchRec.Body.String(), "mesh_id_mismatch"),
		"expected 409 mesh_id_mismatch, got %d %s", mismatchRec.Code, mismatchRec.Body.String())

	// 1c. Self-pairing -> 409 self_pairing_blocked, invite NOT burned.
	selfBody, _ := json.Marshal(map[string]any{
		"enrollToken":  parsedPull.EnrollToken,
		"peerId":       srvMesh.hub.MeshNode().PeerID().String(),
		"name":         "Self",
		"pebbleLinked": true,
	})
	selfRec := doReq(srvMesh.srv.Handler, http.MethodPost, "/api/mesh/join", "", string(selfBody))
	tbFailIf(t, selfRec.Code != http.StatusConflict || !strings.Contains(selfRec.Body.String(), mesh.PairingErrCodeSelfPairingBlocked),
		"expected 409 self_pairing_blocked, got %d %s", selfRec.Code, selfRec.Body.String())

	// 2. Make srvTarget belong to a healthy multi-node Mesh (cachedMeshPeerCount > 1) by adding a peer observation.
	srvTarget.fleetObsMu.Lock()
	if srvTarget.fleetPeerObs == nil {
		srvTarget.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	srvTarget.fleetPeerObs["peer-healthy-mac"] = cluster.PeerObservation{Online: true, LastSeenAt: time.Now()}
	srvTarget.fleetObsMu.Unlock()
	if srvTarget.cachedMeshPeerCount() <= 1 {
		t.Fatalf("expected srvTarget to have >1 peers, got %d", srvTarget.cachedMeshPeerCount())
	}

	// srvTarget creates a unified QR invite.
	targetInvRec := doReq(srvTarget.srv.Handler, http.MethodPost, "/api/mesh/invites", "target-admin-tok", `{"maxUses":1,"ttlSeconds":300}`)
	if targetInvRec.Code != http.StatusOK {
		t.Fatalf("create srvTarget invite failed: %d %s", targetInvRec.Code, targetInvRec.Body.String())
	}
	var targetInv meshInviteRecord
	tbMustf(t, json.Unmarshal(targetInvRec.Body.Bytes(), &targetInv), "decode srvTarget invite: %v")
	parsedTargetInv, err := mesh.ParseInviteURI(targetInv.URI)
	tbMustf(t, err, "parse srvTarget invite: %v")

	// 2a. direction="pull" from a standalone initiator (pl=0) -> 409 standalone_pull_unsupported, srvTarget invite NOT burned.
	standaloneInvURI := mesh.FormatInviteURI(mesh.InvitePayload{
		Version:      1,
		PeerID:       srvMesh.hub.MeshNode().PeerID().String(),
		EnrollToken:  parsedPull.EnrollToken,
		Addrs:        []string{srvMesh.hub.MeshNode().LocalAddr().String()},
		Name:         "Standalone Desktop",
		MeshID:       srvMesh.meshFingerprint(),
		MeshSize:     2,
		PebbleLinked: &falseVal,
	})
	badPullBody, _ := json.Marshal(map[string]any{
		"enrollToken":     parsedTargetInv.EnrollToken,
		"peerId":          srvMesh.hub.MeshNode().PeerID().String(),
		"name":            "Standalone Desktop",
		"direction":       "pull",
		"targetMeshId":    srvMesh.meshFingerprint(),
		"targetMeshName":  "Standalone Desktop",
		"targetInviteUri": standaloneInvURI,
	})
	badPullRec := doReq(srvTarget.srv.Handler, http.MethodPost, "/api/mesh/join", "", string(badPullBody))
	tbFailIf(t, badPullRec.Code != http.StatusConflict || !strings.Contains(badPullRec.Body.String(), mesh.PairingErrCodeStandalonePullUnsupported),
		"expected 409 standalone_pull_unsupported on direction=pull, got %d %s", badPullRec.Code, badPullRec.Body.String())

	// 2b. direction="pull" with valid pebbleLinked=true target invite -> accepted as pending with requireNonEmptyConfirm=true.
	validPullInvURI := mesh.FormatInviteURI(mesh.InvitePayload{
		Version:      1,
		PeerID:       srvMesh.hub.MeshNode().PeerID().String(),
		EnrollToken:  parsedPull.EnrollToken,
		Addrs:        []string{srvMesh.hub.MeshNode().LocalAddr().String()},
		Name:         srvMesh.localDeviceDisplayName(),
		MeshID:       srvMesh.meshFingerprint(),
		MeshSize:     2,
		PebbleLinked: &trueVal,
	})
	goodPullBody, _ := json.Marshal(map[string]any{
		"enrollToken":     parsedTargetInv.EnrollToken,
		"peerId":          srvMesh.hub.MeshNode().PeerID().String(),
		"name":            "Studio Mesh",
		"direction":       "pull",
		"targetMeshId":    srvMesh.meshFingerprint(),
		"targetMeshName":  "Studio Mesh",
		"targetInviteUri": validPullInvURI,
	})
	pendRec := doReq(srvTarget.srv.Handler, http.MethodPost, "/api/mesh/join", "", string(goodPullBody))
	if pendRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 pending after rejected preflight didn't burn invite, got %d %s", pendRec.Code, pendRec.Body.String())
	}
	var pendResp struct {
		RequestID string `json:"requestId"`
	}
	tbMustf(t, json.Unmarshal(pendRec.Body.Bytes(), &pendResp), "decode pendResp: %v")

	listRec := doReq(srvTarget.srv.Handler, http.MethodGet, "/api/mesh/join-requests", "target-admin-tok", "")
	var listResp struct {
		Requests []lanJoinRequestView `json:"requests"`
	}
	tbMustf(t, json.Unmarshal(listRec.Body.Bytes(), &listResp), "decode join-requests: %v")
	tbFailIf(t, len(listResp.Requests) != 1 || !listResp.Requests[0].RequireNonEmptyConfirm || listResp.Requests[0].CurrentPeerCount < 1,
		"expected requireNonEmptyConfirm=true and currentPeerCount>=1, got %+v", listResp.Requests)

	// 3. Approving WITHOUT allowReplaceNonEmptyMesh must be blocked with 409 non_empty_mesh_switch_blocked and keep request pending.
	blockedApprove := doReq(srvTarget.srv.Handler, http.MethodPost, "/api/mesh/join-requests/"+pendResp.RequestID+"/approve", "target-admin-tok", `{}`)
	tbFailIf(t, blockedApprove.Code != http.StatusConflict, "expected 409 without allowReplaceNonEmptyMesh, got %d %s", blockedApprove.Code, blockedApprove.Body.String())
	var blockedBody struct {
		Code                string `json:"code"`
		RequireConfirmation bool   `json:"requireConfirmation"`
		TargetPeerCount     int    `json:"targetPeerCount"`
	}
	tbMustf(t, json.Unmarshal(blockedApprove.Body.Bytes(), &blockedBody), "decode blocked approve: %v")
	tbFailIf(t, blockedBody.Code != mesh.PairingErrCodeNonEmptyMeshSwitchBlocked || !blockedBody.RequireConfirmation || blockedBody.TargetPeerCount < 1,
		"unexpected blocked body: %+v", blockedBody)
	tbFailIf(t, srvTarget.meshFingerprint() != origTargetMeshID, "meshId must remain unchanged after blocked approve")

	// 4. Approving WITH allowReplaceNonEmptyMesh=true succeeds over real QUIC join + reverse QUIC /api/mesh/status probe!
	okApprove := doReq(srvTarget.srv.Handler, http.MethodPost, "/api/mesh/join-requests/"+pendResp.RequestID+"/approve", "target-admin-tok", `{"allowReplaceNonEmptyMesh":true}`)
	if okApprove.Code != http.StatusOK {
		t.Fatalf("expected 200 with allowReplaceNonEmptyMesh=true, got %d %s", okApprove.Code, okApprove.Body.String())
	}
	tbFailIf(t, hubTarget.GenesisMeshID() != srvMesh.meshFingerprint(), "expected target to adopt srvMesh genesis meshId %q, got %q", srvMesh.meshFingerprint(), hubTarget.GenesisMeshID())
}

func TestMeshPullEnrollReverseQUICVerificationFailureLeavesMeshIntact(t *testing.T) {
	srvMesh, _ := newMeshOnboardingTestServer(t, "mesh-verify-tok")
	srvNew, hubNew := newMeshOnboardingTestServer(t, "new-verify-tok")
	origMeshID := srvNew.meshFingerprint()

	doReq := func(h http.Handler, method, path, auth, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	pullInvRec := doReq(srvMesh.srv.Handler, http.MethodPost, "/api/mesh/invites", "mesh-verify-tok", `{"pullEnroll":true,"ttlSeconds":300}`)
	if pullInvRec.Code != http.StatusOK {
		t.Fatalf("create pull invite: %d %s", pullInvRec.Code, pullInvRec.Body.String())
	}
	var pullInv meshInviteRecord
	tbMustf(t, json.Unmarshal(pullInvRec.Body.Bytes(), &pullInv), "decode pull invite: %v")
	parsedPull, err := mesh.ParseInviteURI(pullInv.URI)
	tbMustf(t, err, "parse pull invite: %v")

	trueVal := true
	targetInviteURI := mesh.FormatInviteURI(mesh.InvitePayload{
		Version:      1,
		PeerID:       srvMesh.hub.MeshNode().PeerID().String(),
		EnrollToken:  parsedPull.EnrollToken,
		Addrs:        []string{srvMesh.hub.MeshNode().LocalAddr().String()},
		Name:         "Studio Mesh",
		MeshID:       srvMesh.meshFingerprint(),
		MeshSize:     2,
		PebbleLinked: &trueVal,
	})

	newInvRec := doReq(srvNew.srv.Handler, http.MethodPost, "/api/mesh/invites", "new-verify-tok", `{"maxUses":1,"ttlSeconds":300}`)
	if newInvRec.Code != http.StatusOK {
		t.Fatalf("create new invite: %d", newInvRec.Code)
	}
	var newInv meshInviteRecord
	tbMustf(t, json.Unmarshal(newInvRec.Body.Bytes(), &newInv), "decode new invite: %v")
	parsedNewInv, err := mesh.ParseInviteURI(newInv.URI)
	tbMustf(t, err, "parse new invite: %v")

	pullReqBody, _ := json.Marshal(map[string]any{
		"enrollToken":     parsedNewInv.EnrollToken,
		"peerId":          srvMesh.hub.MeshNode().PeerID().String(),
		"name":            "Studio Mesh",
		"direction":       "pull",
		"targetMeshId":    srvMesh.meshFingerprint(),
		"targetMeshName":  "Studio Mesh",
		"targetInviteUri": targetInviteURI,
	})
	pendRec := doReq(srvNew.srv.Handler, http.MethodPost, "/api/mesh/join", "", string(pullReqBody))
	if pendRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 pending, got %d %s", pendRec.Code, pendRec.Body.String())
	}
	var pendResp struct {
		RequestID string `json:"requestId"`
	}
	tbMustf(t, json.Unmarshal(pendRec.Body.Bytes(), &pendResp), "decode pendResp: %v")

	// Inject reverse QUIC verification failure (simulates target rejecting minted token or meshId mismatch).
	srvNew.meshOnboard.mu.Lock()
	srvNew.meshOnboard.verifyPullJoinFn = func(context.Context, tunnel.MeshBootstrapResult, tunnel.MeshVerifyClientOptions) error {
		return errors.New("simulated reverse QUIC probe 401 unauthorized")
	}
	srvNew.meshOnboard.mu.Unlock()

	failApprove := doReq(srvNew.srv.Handler, http.MethodPost, "/api/mesh/join-requests/"+pendResp.RequestID+"/approve", "new-verify-tok", `{}`)
	tbFailIf(t, failApprove.Code != http.StatusBadGateway || !strings.Contains(failApprove.Body.String(), "pull_enroll_verify_failed"),
		"expected 502 pull_enroll_verify_failed, got %d %s", failApprove.Code, failApprove.Body.String())

	// Genesis meshId MUST NOT be mutated on verification failure, and request MUST still be pending (not approved).
	tbFailIf(t, hubNew.GenesisMeshID() != origMeshID, "expected genesis meshId to stay %q on verify failure, got %q", origMeshID, hubNew.GenesisMeshID())
	listRec := doReq(srvNew.srv.Handler, http.MethodGet, "/api/mesh/join-requests", "new-verify-tok", "")
	var listResp struct {
		Requests []lanJoinRequestView `json:"requests"`
	}
	tbMustf(t, json.Unmarshal(listRec.Body.Bytes(), &listResp), "decode requests: %v")
	tbFailIf(t, len(listResp.Requests) != 1 || listResp.Requests[0].Status != "pending",
		"expected request to stay pending after reverse probe failure, got %+v", listResp.Requests)

	// Also exercise real tunnel.VerifyJoinedMeshPeer failure paths (invalid token -> 401; wrong expectedMeshId -> mismatch).
	badTokErr := tunnel.VerifyJoinedMeshPeer(t.Context(), tunnel.MeshBootstrapResult{
		MeshID:        srvMesh.meshFingerprint(),
		InviterPeerID: srvMesh.hub.MeshNode().PeerID().String(),
		MeshLink:      mesh.FormatPeerLink(srvMesh.hub.MeshNode().PeerID(), srvMesh.hub.MeshNode().LocalAddr().String()),
		Token:         "pbd_invalid_token_1234",
	}, tunnel.MeshVerifyClientOptions{
		Identity:       srvNew.hub.MeshNode().Identity(),
		ExpectedMeshID: srvMesh.meshFingerprint(),
	})
	tbFailIf(t, badTokErr == nil || !strings.Contains(badTokErr.Error(), "401"), "expected VerifyJoinedMeshPeer to fail on 401 token, got %v", badTokErr)

	noQUICErr := tunnel.VerifyJoinedMeshPeer(t.Context(), tunnel.MeshBootstrapResult{
		MeshID:   srvMesh.meshFingerprint(),
		MeshLink: "http://127.0.0.1:3789",
		Token:    "pbd_some_token",
	}, tunnel.MeshVerifyClientOptions{
		Identity:       srvNew.hub.MeshNode().Identity(),
		ExpectedMeshID: srvMesh.meshFingerprint(),
	})
	tbFailIf(t, noQUICErr == nil || !strings.Contains(noQUICErr.Error(), "no QUIC mesh link"), "expected VerifyJoinedMeshPeer to reject non-QUIC link, got %v", noQUICErr)
}

package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/mesh"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"github.com/tailscale/tailcat"
	"net/http"
	"net/http/httptest"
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
	approveReq.Host = "127.0.0.1:3789"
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
func TestLANPeersEndpointUsesBrowseAndGroups(t *testing.T) {
	srv, _ := newMeshOnboardingTestServer(t, "tok")
	srv.meshOnboard.browseFn = func(_ context.Context, _ time.Duration, _ string) ([]mesh.LANDiscoveredPeer, error) {
		return []mesh.LANDiscoveredPeer{{PeerID: "peer-std", MeshID: "mesh-1", Name: "MacBook", PriorityTier: "standard", MeshPort: 4433, Addrs: []string{"192.168.1.11:4433"}}, {PeerID: "peer-pri", MeshID: "mesh-1", Name: "Mac mini", PriorityTier: "primary", MeshPort: 4433, Addrs: []string{"192.168.1.10:4433"}}}, nil
	}
	req := httptest.NewRequest(http.MethodGet, "/api/mesh/lan-peers", nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("lan-peers failed: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Peers  []mesh.LANDiscoveredPeer `json:"peers"`
		Groups []mesh.LANMeshGroup      `json:"groups"`
	}
	tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &resp), "decode lan-peers: %v")
	tbFailIf(t, len(resp.Peers) != 2 || len(resp.Groups) != 1 || resp.Groups[0].PrimaryPeer.PeerID != "peer-pri", "unexpected lan-peers result: %+v", resp)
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
	appReq.Host = "127.0.0.1:3789"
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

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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tailscale/tailcat"
)

func newMeshOnboardingTestServer(t *testing.T, apiToken string) (*HTTPServer, *hub.Hub) {
	t.Helper()
	dir := t.TempDir()
	if _, _, err := config.EnsureStarterConfig(dir, "opencode"); err != nil {
		t.Fatalf("ensure starter config: %v", err)
	}
	cfg, _, err := config.Load(dir, "")
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	enabled := true
	cfg.HTTP = config.HTTPConfig{
		Host:     "127.0.0.1",
		Port:     3789,
		APIToken: apiToken,
	}
	cfg.Mesh = &config.MeshConfig{
		Enabled:    &enabled,
		ListenAddr: "127.0.0.1:0",
	}
	st, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatalf("open state: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg := harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "opencode"})
	h := hub.New(cfg, st, nil, reg)
	if err := h.StartMesh(); err != nil {
		t.Fatalf("start mesh: %v", err)
	}
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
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
		req.Host = "127.0.0.1:3789"
		req.RemoteAddr = "127.0.0.1:50000"
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	unauth := doReq(http.MethodPost, "/api/mesh/invites", "", `{}`)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", unauth.Code)
	}

	created := doReq(http.MethodPost, "/api/mesh/invites", "secret-admin-tok", `{"maxUses":1,"ttlSeconds":300}`)
	if created.Code != http.StatusOK {
		t.Fatalf("create invite failed: %d %s", created.Code, created.Body.String())
	}
	var inv struct {
		ID    string `json:"id"`
		URI   string `json:"uri"`
		QRURL string `json:"qrUrl"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &inv); err != nil {
		t.Fatalf("decode invite: %v", err)
	}
	if inv.ID == "" || !strings.HasPrefix(inv.URI, "pebble://join?") || inv.QRURL == "" {
		t.Fatalf("unexpected invite payload: %+v", inv)
	}

	parsed, err := mesh.ParseInviteURI(inv.URI)
	if err != nil || parsed.EnrollToken == "" {
		t.Fatalf("parse invite uri failed: err=%v parsed=%+v", err, parsed)
	}

	qrRec := doReq(http.MethodGet, inv.QRURL, "secret-admin-tok", "")
	if qrRec.Code != http.StatusOK || !strings.Contains(qrRec.Header().Get("Content-Type"), "image/png") || qrRec.Body.Len() < 32 {
		t.Fatalf("unexpected qr response: code=%d ct=%q len=%d", qrRec.Code, qrRec.Header().Get("Content-Type"), qrRec.Body.Len())
	}

	joinerID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("gen joiner: %v", err)
	}
	joinPayload, _ := json.Marshal(map[string]any{
		"enrollToken": parsed.EnrollToken,
		"peerId":      joinerID.PeerID.String(),
		"name":        "New MacBook",
		"os":          "darwin",
		"role":        "peer",
	})
	joinRec := doReq(http.MethodPost, "/api/mesh/join", "", string(joinPayload))
	if joinRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on first invite use, got %d %s", joinRec.Code, joinRec.Body.String())
	}
	var joinResp struct {
		OK        bool              `json:"ok"`
		Bootstrap meshJoinBootstrap `json:"bootstrap"`
	}
	if err := json.Unmarshal(joinRec.Body.Bytes(), &joinResp); err != nil {
		t.Fatalf("decode join resp: %v", err)
	}
	if !joinResp.OK || joinResp.Bootstrap.Token != "secret-admin-tok" || joinResp.Bootstrap.MeshLink == "" || joinResp.Bootstrap.MeshID == "" {
		t.Fatalf("unexpected bootstrap payload: %+v", joinResp)
	}

	reuseRec := doReq(http.MethodPost, "/api/mesh/join", "", string(joinPayload))
	if reuseRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on exhausted invite, got %d %s", reuseRec.Code, reuseRec.Body.String())
	}
}

func TestLANJoinRequestZeroTrustSASApproveAndReplayGuard(t *testing.T) {
	srv, h := newMeshOnboardingTestServer(t, "lan-secret-tok")
	handler := srv.srv.Handler

	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	joinerID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("gen joiner: %v", err)
	}

	reqBody, _ := json.Marshal(map[string]any{
		"peerId": joinerID.PeerID.String(),
		"name":   "iPhone Air",
		"os":     "ios",
		"role":   "client_only",
		"nonce":  "nonce-abcdef123456",
	})

	wanReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests", bytes.NewReader(reqBody))
	wanReq.Host = "127.0.0.1:3789"
	wanReq.RemoteAddr = "8.8.8.8:44321"
	wanRec := httptest.NewRecorder()
	handler.ServeHTTP(wanRec, wanReq)
	if wanRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for public WAN IP, got %d %s", wanRec.Code, wanRec.Body.String())
	}

	lanReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests", bytes.NewReader(reqBody))
	lanReq.Host = "127.0.0.1:3789"
	lanReq.RemoteAddr = "192.168.1.42:51234"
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
	if err := json.Unmarshal(lanRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	wantSAS := mesh.ComputeSASCode(created.InviterPeerID, joinerID.PeerID.String(), "nonce-abcdef123456")
	if created.SASCode != wantSAS {
		t.Fatalf("SAS mismatch: got %q want %q", created.SASCode, wantSAS)
	}

	select {
	case ev := <-subCh:
		if ev.Type != "mesh_join_request" {
			t.Fatalf("expected mesh_join_request SSE event, got %q", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for mesh_join_request SSE event")
	}

	badNonceReq := httptest.NewRequest(http.MethodGet, "/api/mesh/join-requests/"+created.ID+"?nonce=wrong-nonce-value", nil)
	badNonceReq.Host = "127.0.0.1:3789"
	badNonceRec := httptest.NewRecorder()
	handler.ServeHTTP(badNonceRec, badNonceReq)
	if badNonceRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong nonce, got %d", badNonceRec.Code)
	}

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
	if err := json.Unmarshal(poll1Rec.Body.Bytes(), &p1); err != nil {
		t.Fatalf("decode poll1: %v", err)
	}
	if p1.Status != "approved" || p1.Bootstrap == nil || p1.Bootstrap.Token != "lan-secret-tok" {
		t.Fatalf("unexpected first poll bootstrap: %+v", p1)
	}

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
	if p2.Bootstrap != nil {
		t.Fatalf("expected bootstrap to be one-shot and nil on second poll, got %+v", p2.Bootstrap)
	}
}

func TestOnboardingTwoLayerStateAndNodeNameUpdate(t *testing.T) {
	srv, h := newMeshOnboardingTestServer(t, "tok")
	handler := srv.srv.Handler

	if err := h.SetOnboardingCompleted(true); err != nil {
		t.Fatalf("set onboarding completed: %v", err)
	}
	if err := h.SetLocalSetupCompleted(false); err != nil {
		t.Fatalf("set local setup false: %v", err)
	}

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
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if !payload.Onboarding.MeshInitialized || payload.Onboarding.LocalSetupCompleted || !payload.Onboarding.NeedsLocalSetup || !payload.Onboarding.NeedsSetup {
		t.Fatalf("expected meshInitialized=true and needsLocalSetup=true, got %+v", payload.Onboarding)
	}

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
		return []mesh.LANDiscoveredPeer{
			{PeerID: "peer-std", MeshID: "mesh-1", Name: "MacBook", PriorityTier: "standard", MeshPort: 4433, Addrs: []string{"192.168.1.11:4433"}},
			{PeerID: "peer-pri", MeshID: "mesh-1", Name: "Mac mini", PriorityTier: "primary", MeshPort: 4433, Addrs: []string{"192.168.1.10:4433"}},
		}, nil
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
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode lan-peers: %v", err)
	}
	if len(resp.Peers) != 2 || len(resp.Groups) != 1 || resp.Groups[0].PrimaryPeer.PeerID != "peer-pri" {
		t.Fatalf("unexpected lan-peers result: %+v", resp)
	}
}

func TestMeshJoinAcceptsAdminBearerTokenForLegacyMigration(t *testing.T) {
	srv, _ := newMeshOnboardingTestServer(t, "secret-admin-tok")
	joiner, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("gen joiner: %v", err)
	}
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
	if err := json.Unmarshal(okRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode join resp: %v", err)
	}
	if !resp.OK || resp.Bootstrap.Token != "secret-admin-tok" || resp.Bootstrap.MeshLink == "" {
		t.Fatalf("unexpected bearer join bootstrap: %+v", resp)
	}
}

func TestMeshInviteIncludesTailcatAddrFallbackFromReadyLink(t *testing.T) {
	srv, _ := newMeshOnboardingTestServer(t, "secret-admin-tok")
	wantTC := string(tailcat.NewPrivateKey().Public.Addr())
	srv.tailcat.mu.Lock()
	srv.tailcat.state = "ready"
	srv.tailcat.link = "tailcat://connect/" + wantTC + "?port=3789"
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
	if err := json.Unmarshal(rec.Body.Bytes(), &inv); err != nil {
		t.Fatalf("decode invite: %v", err)
	}
	parsed, err := mesh.ParseInviteURI(inv.URI)
	if err != nil {
		t.Fatalf("ParseInviteURI(%q): %v", inv.URI, err)
	}
	if parsed.Tailcat != wantTC {
		t.Fatalf("expected invite URI to include tc=%s, got %q (uri=%q)", wantTC, parsed.Tailcat, inv.URI)
	}
	hasTailcat := false
	for _, ch := range inv.Channels {
		if ch == "tailcat" {
			hasTailcat = true
		}
	}
	if !hasTailcat {
		t.Fatalf("expected invite channels to include tailcat, got %v", inv.Channels)
	}

	// Subscribe to SSE hub events and verify mesh_invite_used fires even without peerId (e.g. mobile tailcat join)
	subID, evCh := srv.hub.Subscribe()
	defer srv.hub.Unsubscribe(subID)

	joinBody := `{"enrollToken":"` + parsed.EnrollToken + `","name":"iPhone 16 Pro","os":"ios","role":"client_only"}`
	joinReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join", strings.NewReader(joinBody))
	joinReq.Host = "127.0.0.1:3789"
	joinRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(joinRec, joinReq)
	if joinRec.Code != http.StatusOK {
		t.Fatalf("join via invite status=%d body=%s", joinRec.Code, joinRec.Body.String())
	}

	gotInviteUsed := false
	deadline := time.After(500 * time.Millisecond)
	for !gotInviteUsed {
		select {
		case ev := <-evCh:
			if ev.Type == "mesh_invite_used" {
				gotInviteUsed = true
			}
		case <-deadline:
			t.Fatalf("expected mesh_invite_used SSE event after join")
		}
	}

	// Verify list returns the invite with updated usedCount=1
	listReq := httptest.NewRequest(http.MethodGet, "/api/mesh/invites", nil)
	listReq.Host = "127.0.0.1:3789"
	listReq.Header.Set("Authorization", "Bearer secret-admin-tok")
	listRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list invites status=%d", listRec.Code)
	}
	var listResp struct {
		Invites []meshInviteRecord `json:"invites"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list invites: %v", err)
	}
	if len(listResp.Invites) != 1 || listResp.Invites[0].UsedCount != 1 || listResp.Invites[0].MaxUses != 2 {
		t.Fatalf("unexpected listed invites after join: %+v", listResp.Invites)
	}
}

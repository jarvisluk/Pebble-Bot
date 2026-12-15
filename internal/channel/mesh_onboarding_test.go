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
		tbIf(auth != "", func() { req.Header.Set("Authorization", "Bearer "+auth) })
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	unauth := doReq(http.MethodPost, "/api/mesh/invites", "", `{}`)
	tbFailIf(t, unauth.Code != http.StatusUnauthorized, "expected 401 without auth, got %d", unauth.Code)
	created := doReq(http.MethodPost, "/api/mesh/invites", "secret-admin-tok", `{"maxUses":1,"ttlSeconds":300}`)
	tbLazyF(t, created.Code != http.StatusOK, "create invite failed: %d %s", func() []any { return []any{created.Code, created.Body.String()} })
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
	tbLazyF(t, joinRec.Code != http.StatusOK, "expected 200 on first invite use, got %d %s", func() []any { return []any{joinRec.Code, joinRec.Body.String()} })
	var joinResp struct {
		OK        bool              `json:"ok"`
		Bootstrap meshJoinBootstrap `json:"bootstrap"`
	}
	tbMustf(t, json.Unmarshal(joinRec.Body.Bytes(), &joinResp), "decode join resp: %v")
	tbFailIf(t, !joinResp.OK || joinResp.Bootstrap.Token != "secret-admin-tok" || joinResp.Bootstrap.MeshLink == "" || joinResp.Bootstrap.MeshID == "", "unexpected bootstrap payload: %+v", joinResp)
	if reuseRec := doReq(http.MethodPost, "/api/mesh/join", "", string(joinPayload)); reuseRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on exhausted invite, got %d %s", reuseRec.Code, reuseRec.Body.String())
	}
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
	tbLazyF(t, wanRec.Code != http.StatusForbidden, "expected 403 for public WAN IP, got %d %s", func() []any { return []any{wanRec.Code, wanRec.Body.String()} })
	lanReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests", bytes.NewReader(reqBody))
	lanReq.Host, lanReq.RemoteAddr = "127.0.0.1:3789", "192.168.1.42:51234"
	lanRec := httptest.NewRecorder()
	handler.ServeHTTP(lanRec, lanReq)
	tbLazyF(t, lanRec.Code != http.StatusAccepted, "expected 202 for LAN join request, got %d %s", func() []any { return []any{lanRec.Code, lanRec.Body.String()} })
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
	tbLazyF(t, approveRec.Code != http.StatusOK, "approve failed: %d %s", func() []any { return []any{approveRec.Code, approveRec.Body.String()} })
	poll1 := httptest.NewRequest(http.MethodGet, "/api/mesh/join-requests/"+created.ID, nil)
	poll1.Host = "127.0.0.1:3789"
	poll1.Header.Set("X-Pebble-Join-Nonce", "nonce-abcdef123456")
	poll1Rec := httptest.NewRecorder()
	handler.ServeHTTP(poll1Rec, poll1)
	tbLazyF(t, poll1Rec.Code != http.StatusOK, "poll1 failed: %d %s", func() []any { return []any{poll1Rec.Code, poll1Rec.Body.String()} })
	var p1 struct {
		Status    string             `json:"status"`
		Bootstrap *meshJoinBootstrap `json:"bootstrap"`
	}
	tbMustf(t, json.Unmarshal(poll1Rec.Body.Bytes(), &p1), "decode poll1: %v")
	tbFailIf(t, p1.Status != "approved" || p1.Bootstrap == nil || p1.Bootstrap.Token != "lan-secret-tok", "unexpected first poll bootstrap: %+v", p1)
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
	tbLazyF(t, rec.Code != http.StatusOK, "GET settings failed: %d %s", func() []any { return []any{rec.Code, rec.Body.String()} })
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
	tbLazyF(t, putRec.Code != http.StatusOK, "PUT settings failed: %d %s", func() []any { return []any{putRec.Code, putRec.Body.String()} })
	tbLazyF(t, !h.LocalSetupCompleted() || h.NodeSettings().Name != "Studio Mac" || h.NodeSettings().PriorityTier != "primary", "expected updated local setup & node name, got local=%v node=%+v", func() []any { return []any{h.LocalSetupCompleted(), h.NodeSettings()} })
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
	tbLazyF(t, rec.Code != http.StatusOK, "lan-peers failed: %d %s", func() []any { return []any{rec.Code, rec.Body.String()} })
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
	tbLazyF(t, badRec.Code != http.StatusUnauthorized, "expected 401 with wrong bearer token, got %d %s", func() []any { return []any{badRec.Code, badRec.Body.String()} })
	okReq := httptest.NewRequest(http.MethodPost, "/api/mesh/join", strings.NewReader(payload))
	okReq.Host = "127.0.0.1:3789"
	okReq.Header.Set("Authorization", "Bearer secret-admin-tok")
	okRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(okRec, okReq)
	tbLazyF(t, okRec.Code != http.StatusOK, "expected 200 with valid admin bearer token, got %d %s", func() []any { return []any{okRec.Code, okRec.Body.String()} })
	var resp struct {
		OK        bool              `json:"ok"`
		Bootstrap meshJoinBootstrap `json:"bootstrap"`
	}
	tbMustf(t, json.Unmarshal(okRec.Body.Bytes(), &resp), "decode join resp: %v")
	tbFailIf(t, !resp.OK || resp.Bootstrap.Token != "secret-admin-tok" || resp.Bootstrap.MeshLink == "", "unexpected bearer join bootstrap: %+v", resp)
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
	tbLazyF(t, rec.Code != http.StatusOK, "create invite status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var inv meshInviteRecord
	tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &inv), "decode invite: %v")
	parsed, err := mesh.ParseInviteURI(inv.URI)
	tbLazyF(t, err != nil, "ParseInviteURI(%q): %v", func() []any { return []any{inv.URI, err} })
	tbLazyF(t, parsed.Tailcat != wantTC, "expected invite URI to include tc=%s, got %q (uri=%q)", func() []any { return []any{wantTC, parsed.Tailcat, inv.URI} })
}

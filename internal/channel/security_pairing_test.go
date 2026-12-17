package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDesktopMeshBridgeRejectsUntrustedPeerOnPLIAndInput(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	enabled, allowView, allowCtrl := true, true, true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"},
		Desktop:     config.DesktopConfig{AllowPeerView: &allowView, AllowPeerControl: &allowCtrl},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(context.Background())

	var inputCalls atomic.Int32
	srv.v2LocalHooks = &desktopV2LocalHooks{
		sendInput: func(_ context.Context, _ string, _ desktop.UnifiedInput) error {
			inputCalls.Add(1)
			return nil
		},
	}

	bridge := srv.DesktopMeshBridge()
	tbFailNowIf(t, bridge == nil, "expected DesktopMeshBridge")

	untrustedID := tbVal(mesh.GenerateIdentity())(t)
	untrustedNode := tbVal(mesh.NewNode(mesh.NodeConfig{Identity: untrustedID, ListenAddr: "127.0.0.1:0"}))(t)
	defer func() { _ = untrustedNode.Close() }()

	hostNode := h.MeshNode()
	_, hostPort := tbVal2(net.SplitHostPort(hostNode.LocalAddr().String()))(t)
	untrustedNode.AddPeer(hostNode.PeerID(), net.JoinHostPort("127.0.0.1", hostPort))

	// Directly invoke both handlers with an unpaired peer ID -> both must be rejected synchronously.
	bridge.handleInboundVideoPLI(untrustedID.PeerID, mesh.DatagramHeader{Kind: mesh.DatagramVideoPLI, DisplaySlot: 0}, nil)
	nx, ny := 0.4, 0.6
	envBytes, _ := json.Marshal(MeshDesktopInputEnvelope{ClientID: "attacker", Event: &V2InputEvent{Kind: "mouse_move", NX: &nx, NY: &ny}})
	bridge.handleInboundInputEvent(untrustedID.PeerID, mesh.DatagramHeader{Kind: mesh.DatagramInputEvent, DisplaySlot: 0}, envBytes)

	st := bridge.Stats()
	if st.ActiveVideoStreams != 0 || st.VideoFramesSent != 0 {
		t.Fatalf("untrusted peer PLI must not start video streams: %+v", st)
	}
	if st.InputEventsDenied == 0 || st.InputEventsHandled != 0 || inputCalls.Load() != 0 {
		t.Fatalf("untrusted peer input must be denied: stats=%+v inputCalls=%d", st, inputCalls.Load())
	}
}

func TestMeshDevicesListAndRevokeRequiresOwnerAuthAndDisconnects(t *testing.T) {
	srv, h := newMeshOnboardingTestServer(t, "master-static-tok")
	handler := srv.srv.Handler

	doReq := func(method, path, auth, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50001"
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	pairDevice := func(name, platform string, peerID mesh.PeerID) (deviceToken string) {
		t.Helper()
		invRec := doReq(http.MethodPost, "/api/mesh/invites", "master-static-tok", `{"maxUses":1,"ttlSeconds":120}`)
		if invRec.Code != http.StatusOK {
			t.Fatalf("create invite failed: %d %s", invRec.Code, invRec.Body.String())
		}
		var inv meshInviteRecord
		tbMust(t, json.Unmarshal(invRec.Body.Bytes(), &inv))
		parsed := tbVal(mesh.ParseInviteURI(inv.URI))(t)

		joinPayload, _ := json.Marshal(map[string]any{
			"enrollToken": parsed.EnrollToken,
			"peerId":      peerID.String(),
			"name":        name,
			"os":          platform,
			"role":        "client_only",
		})
		joinRec := doReq(http.MethodPost, "/api/mesh/join", "", string(joinPayload))
		if joinRec.Code != http.StatusAccepted {
			t.Fatalf("expected 202 pending, got %d %s", joinRec.Code, joinRec.Body.String())
		}
		var pend struct {
			RequestID string `json:"requestId"`
			PollNonce string `json:"pollNonce"`
		}
		tbMust(t, json.Unmarshal(joinRec.Body.Bytes(), &pend))

		srv.SetOwnerAuthVerifier(func(context.Context, string) error { return nil })
		appRec := doReq(http.MethodPost, "/api/mesh/join-requests/"+pend.RequestID+"/approve", "master-static-tok", "")
		if appRec.Code != http.StatusOK {
			t.Fatalf("approve failed: %d %s", appRec.Code, appRec.Body.String())
		}

		pollReq := httptest.NewRequest(http.MethodGet, "/api/mesh/join-requests/"+pend.RequestID, nil)
		pollReq.Host = "127.0.0.1:3789"
		pollReq.Header.Set("X-Pebble-Join-Nonce", pend.PollNonce)
		pollRec := httptest.NewRecorder()
		handler.ServeHTTP(pollRec, pollReq)
		if pollRec.Code != http.StatusOK {
			t.Fatalf("poll failed: %d %s", pollRec.Code, pollRec.Body.String())
		}
		var pResp struct {
			Bootstrap *meshJoinBootstrap `json:"bootstrap"`
		}
		tbMust(t, json.Unmarshal(pollRec.Body.Bytes(), &pResp))
		if pResp.Bootstrap == nil || !strings.HasPrefix(pResp.Bootstrap.Token, "pbd_") || pResp.Bootstrap.Token == "master-static-tok" {
			t.Fatalf("expected unique pbd_ device token, got %+v", pResp.Bootstrap)
		}
		return pResp.Bootstrap.Token
	}

	id1 := tbVal(mesh.GenerateIdentity())(t)
	id2 := tbVal(mesh.GenerateIdentity())(t)
	tok1 := pairDevice("iPhone 16", "ios", id1.PeerID)
	tok2 := pairDevice("Pixel 10", "android", id2.PeerID)
	if tok1 == tok2 {
		t.Fatal("expected distinct per-device tokens for two paired devices")
	}

	// Both devices are trusted and can authenticate via their own DeviceTokens.
	if !h.IsMeshPeerTrusted(id1.PeerID) || !h.IsMeshPeerTrusted(id2.PeerID) {
		t.Fatal("expected both paired peers to be trusted")
	}
	listRec := doReq(http.MethodGet, "/api/mesh/devices", tok1, "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/mesh/devices with tok1 = %d %s", listRec.Code, listRec.Body.String())
	}
	rawBody := listRec.Body.String()
	if strings.Contains(rawBody, tok1) || strings.Contains(rawBody, tok2) || strings.Contains(rawBody, "tokenHash") {
		t.Fatalf("GET /api/mesh/devices must never expose tokens or hashes: %s", rawBody)
	}
	var listResp struct {
		Devices []struct {
			ID         string `json:"id"`
			PeerID     string `json:"peerId"`
			DeviceName string `json:"deviceName"`
			Revoked    bool   `json:"revoked"`
		} `json:"devices"`
	}
	tbMust(t, json.Unmarshal(listRec.Body.Bytes(), &listResp))
	if len(listResp.Devices) != 2 {
		t.Fatalf("expected 2 paired devices, got %+v", listResp.Devices)
	}
	var dev1ID string
	for _, d := range listResp.Devices {
		if d.PeerID == id1.PeerID.String() {
			dev1ID = d.ID
		}
	}
	if dev1ID == "" {
		t.Fatalf("could not find device 1 in %+v", listResp.Devices)
	}

	// Revoking device 1 MUST require host owner auth.
	srv.SetOwnerAuthVerifier(func(context.Context, string) error { return ErrOwnerAuthCancelled })
	denyDel := doReq(http.MethodDelete, "/api/mesh/devices/"+dev1ID, "master-static-tok", "")
	if denyDel.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when owner auth denied on DELETE /api/mesh/devices, got %d %s", denyDel.Code, denyDel.Body.String())
	}

	// With owner auth approved, device 1 is revoked and peer 1 becomes untrusted; device 2 keeps working.
	srv.SetOwnerAuthVerifier(func(context.Context, string) error { return nil })
	okDel := doReq(http.MethodDelete, "/api/mesh/devices/"+dev1ID, "master-static-tok", "")
	if okDel.Code != http.StatusOK {
		t.Fatalf("DELETE /api/mesh/devices/%s = %d %s", dev1ID, okDel.Code, okDel.Body.String())
	}
	if h.IsMeshPeerTrusted(id1.PeerID) {
		t.Fatal("expected revoked device 1 peer to be untrusted")
	}
	if !h.IsMeshPeerTrusted(id2.PeerID) {
		t.Fatal("expected non-revoked device 2 peer to remain trusted")
	}
	if r1 := doReq(http.MethodGet, "/api/mesh/devices", tok1, ""); r1.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for revoked device token, got %d %s", r1.Code, r1.Body.String())
	}
	if r2 := doReq(http.MethodGet, "/api/mesh/devices", tok2, ""); r2.Code != http.StatusOK {
		t.Fatalf("expected 200 for surviving device token, got %d %s", r2.Code, r2.Body.String())
	}
}

func TestRateLimitLoginAndMeshJoinAndLANJoinIPKeyed(t *testing.T) {
	srv, _ := newMeshOnboardingTestServer(t, "rate-limit-tok")
	handler := srv.srv.Handler

	// 1. POST /api/login per-IP rate limit -> 429 after burst.
	sawLogin429 := false
	for i := 0; i < 20; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"token":"wrong"}`))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "192.168.10.50:40000"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			sawLogin429 = true
			break
		}
	}
	if !sawLogin429 {
		t.Fatal("expected POST /api/login to return 429 Too Many Requests after burst")
	}

	// 2. POST /api/mesh/join per-IP rate limit -> 429 after burst.
	sawJoin429 := false
	for i := 0; i < 20; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/mesh/join", strings.NewReader(`{"enrollToken":"invalid"}`))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "192.168.10.51:40001"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			sawJoin429 = true
			break
		}
	}
	if !sawJoin429 {
		t.Fatal("expected POST /api/mesh/join to return 429 Too Many Requests after burst")
	}

	// 3. POST /api/mesh/join-requests rate-limits by remote IP even when each request uses a fresh ephemeral PeerID.
	sawLAN429 := false
	for i := 0; i < 6; i++ {
		ephemeral := tbVal(mesh.GenerateIdentity())(t)
		body, _ := json.Marshal(map[string]any{
			"peerId": ephemeral.PeerID.String(),
			"name":   "Flooder",
			"os":     "ios",
			"role":   "client_only",
			"nonce":  "nonce-ephemeral-123456",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests", bytes.NewReader(body))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "192.168.10.52:40002"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			sawLAN429 = true
			break
		}
	}
	if !sawLAN429 {
		t.Fatal("expected POST /api/mesh/join-requests to rate limit by IP across ephemeral PeerIDs")
	}
}

func TestOwnerAuthPINVerificationAndFailClosed(t *testing.T) {
	// Clear PIN envs -> fail closed with ErrOwnerAuthUnavailable.
	t.Setenv("PEBBLE_OWNER_PIN_HASH", "")
	t.Setenv("PEBBLE_OWNER_PIN", "")
	if err := verifyOwnerPIN(""); !errors.Is(err, ErrOwnerAuthUnavailable) {
		t.Fatalf("expected ErrOwnerAuthUnavailable when PIN unset, got %v", err)
	}

	// Set valid SHA-256 PIN hash.
	sum := sha256.Sum256([]byte("987654"))
	t.Setenv("PEBBLE_OWNER_PIN_HASH", hex.EncodeToString(sum[:]))

	if err := verifyOwnerPIN(""); !errors.Is(err, ErrOwnerAuthFailed) {
		t.Fatalf("expected ErrOwnerAuthFailed when PIN missing, got %v", err)
	}
	if err := verifyOwnerPIN("000000"); !errors.Is(err, ErrOwnerAuthFailed) {
		t.Fatalf("expected ErrOwnerAuthFailed for wrong PIN, got %v", err)
	}
	if err := verifyOwnerPIN("987654"); err != nil {
		t.Fatalf("expected nil for valid PIN, got %v", err)
	}
}

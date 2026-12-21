package channel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestPairingRoundtripCrossAppL2(t *testing.T) {
	srv, _ := newMeshOnboardingTestServer(t, "secret-admin-tok")
	handler := srv.srv.Handler
	doReq := func(method, path, auth, body string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
		req.Header.Set("Content-Type", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Host creates invite
	created := doReq(http.MethodPost, "/api/mesh/invites", "secret-admin-tok", `{"maxUses":1,"ttlSeconds":300}`, nil)
	if created.Code != http.StatusOK {
		t.Fatalf("create invite = %d, want 200: %s", created.Code, created.Body.String())
	}
	var inv struct {
		ID  string `json:"id"`
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &inv); err != nil {
		t.Fatalf("decode invite: %v", err)
	}
	parsed, err := mesh.ParseInviteURI(inv.URI)
	if err != nil || parsed.EnrollToken == "" {
		t.Fatalf("parse invite uri failed: err=%v parsed=%+v", err, parsed)
	}

	// 2. Wrong token -> 401
	badTok, _ := json.Marshal(map[string]any{"token": "wrong-token", "deviceName": "PRD iOS", "peerId": "peer-deadbeef1234"})
	if rec := doReq(http.MethodPost, "/api/mesh/join", "", string(badTok), nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token = %d, want 401: %s", rec.Code, rec.Body.String())
	}

	// 3. Cross-app PRD-style join (uses "token", "deviceName", and non-Ed25519 app peerId "peer-<hex>")
	// Must succeed with 202 pending + 6-digit SAS + pollNonce (no 401, no 400).
	prdJoin, _ := json.Marshal(map[string]any{
		"token":      parsed.EnrollToken,
		"deviceName": "PRD iPhone 16 Pro",
		"os":         "ios",
		"peerId":     "peer-deadbeef1234",
		"role":       "client_only",
	})
	joinRec := doReq(http.MethodPost, "/api/mesh/join", "", string(prdJoin), nil)
	if joinRec.Code != http.StatusAccepted {
		t.Fatalf("cross-app PRD join = %d, want 202: %s", joinRec.Code, joinRec.Body.String())
	}
	var pending struct {
		Status    string `json:"status"`
		RequestID string `json:"requestId"`
		SASCode   string `json:"sasCode"`
		PollNonce string `json:"pollNonce"`
	}
	if err := json.Unmarshal(joinRec.Body.Bytes(), &pending); err != nil {
		t.Fatalf("decode pending: %v", err)
	}
	compactSAS := strings.ReplaceAll(pending.SASCode, " ", "")
	if pending.Status != "pending" || len(compactSAS) != 6 || pending.PollNonce == "" || pending.RequestID == "" {
		t.Fatalf("unexpected pending response: %+v", pending)
	}

	// 4. Poll with wrong nonce -> 401
	if rec := doReq(http.MethodGet, "/api/mesh/join-requests/"+pending.RequestID, "", "", map[string]string{"X-Pebble-Join-Nonce": "wrong-nonce"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong nonce poll = %d, want 401: %s", rec.Code, rec.Body.String())
	}

	// 5. Host approves -> client polls with valid nonce -> receives sessionToken
	appRec := doReq(http.MethodPost, "/api/mesh/join-requests/"+pending.RequestID+"/approve", "secret-admin-tok", "", nil)
	if appRec.Code != http.StatusOK {
		t.Fatalf("approve = %d, want 200: %s", appRec.Code, appRec.Body.String())
	}
	pollRec := doReq(http.MethodGet, "/api/mesh/join-requests/"+pending.RequestID, "", "", map[string]string{"X-Pebble-Join-Nonce": pending.PollNonce})
	if pollRec.Code != http.StatusOK {
		t.Fatalf("poll approved = %d, want 200: %s", pollRec.Code, pollRec.Body.String())
	}
	var approved struct {
		Status    string `json:"status"`
		Bootstrap struct {
			Token string `json:"token"`
		} `json:"bootstrap"`
	}
	if err := json.Unmarshal(pollRec.Body.Bytes(), &approved); err != nil {
		t.Fatalf("decode approved: %v", err)
	}
	if approved.Status != "approved" || approved.Bootstrap.Token == "" {
		t.Fatalf("unexpected approved payload: %+v", approved)
	}

	// 6. Verify issued token authorizes a real protected endpoint (/api/mesh/devices)
	if devRec := doReq(http.MethodGet, "/api/mesh/devices", approved.Bootstrap.Token, "", nil); devRec.Code != http.StatusOK {
		t.Fatalf("GET /api/mesh/devices with issued token = %d, want 200: %s", devRec.Code, devRec.Body.String())
	}
}

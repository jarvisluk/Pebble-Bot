package channel

import (
	"bot-hub/internal/config"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStructuredAuthError_RevokedTombstoneVsPeerTokenMismatch(t *testing.T) {
	srv, _ := newTestServer(t, `{
		"http": {
			"host": "127.0.0.1",
			"port": 0,
			"apiToken": "admin-secret",
			"deviceTokens": [
				{"id": "dt-active", "token": "pbd_active_token_1234", "revoked": false},
				{"id": "dt-revoked", "token": "pbd_revoked_token_5678", "revoked": true}
			]
		},
		"bots": [{"id": "b1", "name": "Bot 1"}]
	}`)

	// 1. Revoked DeviceToken tombstone -> auth_revoked, retryable=false, X-Pebble-Error-Code=auth_revoked
	recRevoked := httptest.NewRecorder()
	reqRevoked := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3789/api/bots", nil)
	reqRevoked.Header.Set("Authorization", "Bearer pbd_revoked_token_5678")
	srv.srv.Handler.ServeHTTP(recRevoked, reqRevoked)
	if recRevoked.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token status = %d, want 401 (body=%s)", recRevoked.Code, recRevoked.Body.String())
	}
	if got := recRevoked.Header().Get(HeaderPebbleErrorCode); got != ErrCodeAuthRevoked {
		t.Fatalf("revoked token header %s = %q, want %q", HeaderPebbleErrorCode, got, ErrCodeAuthRevoked)
	}
	var bodyRevoked map[string]any
	if err := json.Unmarshal(recRevoked.Body.Bytes(), &bodyRevoked); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if bodyRevoked["code"] != ErrCodeAuthRevoked {
		t.Fatalf("revoked token code = %v, want %q", bodyRevoked["code"], ErrCodeAuthRevoked)
	}
	if bodyRevoked["retryable"] != false {
		t.Fatalf("revoked token retryable = %v, want false", bodyRevoked["retryable"])
	}

	// 2. Sibling peer mismatch via X-Pebble-Target-Peer -> peer_token_mismatch, retryable=true
	selfPeer := srv.selfPeerID()
	if selfPeer == "" {
		// Ensure mesh node peer ID is exercised when available; if test hub has no mesh node,
		// test peerIDMatchesTarget directly as well.
		if peerIDMatchesTarget("12d3koowaaaaaaaaaaaaaaaa", "12d3koowbbbbbbbbbbbbbbbb") {
			t.Fatal("different peer IDs must not match")
		}
		if !peerIDMatchesTarget("12d3koowaaaaaaaaaaaaaaaa", "12d3koowaaaa") {
			t.Fatal("matching prefix peer ID must match")
		}
	} else {
		otherPeer := "12d3koowdeadbeef000000000000000000000000000000000000"
		if strings.EqualFold(selfPeer, otherPeer) {
			otherPeer = "12d3koowcafebabe000000000000000000000000000000000000"
		}
		recMismatch := httptest.NewRecorder()
		reqMismatch := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3789/api/bots", nil)
		reqMismatch.Header.Set("Authorization", "Bearer some-other-host-token")
		reqMismatch.Header.Set(HeaderPebbleTargetPeer, otherPeer)
		srv.srv.Handler.ServeHTTP(recMismatch, reqMismatch)
		if recMismatch.Code != http.StatusUnauthorized {
			t.Fatalf("mismatch status = %d, want 401", recMismatch.Code)
		}
		if got := recMismatch.Header().Get(HeaderPebbleErrorCode); got != ErrCodePeerTokenMismatch {
			t.Fatalf("mismatch header %s = %q, want %q", HeaderPebbleErrorCode, got, ErrCodePeerTokenMismatch)
		}
		if got := recMismatch.Header().Get(HeaderPebblePeerID); got != selfPeer {
			t.Fatalf("mismatch header %s = %q, want %q", HeaderPebblePeerID, got, selfPeer)
		}
		var bodyMismatch map[string]any
		if err := json.Unmarshal(recMismatch.Body.Bytes(), &bodyMismatch); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if bodyMismatch["code"] != ErrCodePeerTokenMismatch || bodyMismatch["retryable"] != true || bodyMismatch["peerId"] != selfPeer {
			t.Fatalf("unexpected mismatch payload: %+v", bodyMismatch)
		}
	}

	// 3. Dynamically revoking active token via Hub single-writer + syncAuthDeviceTokensFromHub records tombstone in index
	if _, ok, err := srv.hub.RevokeDeviceToken("dt-active"); err != nil || !ok {
		t.Fatalf("RevokeDeviceToken(dt-active) = ok:%v err:%v, want ok:true err:nil", ok, err)
	}
	srv.syncAuthDeviceTokensFromHub()

	recDynRevoked := httptest.NewRecorder()
	reqDynRevoked := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3789/api/bots", nil)
	reqDynRevoked.Header.Set("Authorization", "Bearer pbd_active_token_1234")
	reqDynRevoked.Header.Set(HeaderPebbleTargetPeer, "12d3koowdifferentpeer000000000000")
	srv.srv.Handler.ServeHTTP(recDynRevoked, reqDynRevoked)
	if recDynRevoked.Code != http.StatusUnauthorized {
		t.Fatalf("dynamically revoked token status = %d, want 401", recDynRevoked.Code)
	}
	if got := recDynRevoked.Header().Get(HeaderPebbleErrorCode); got != ErrCodeAuthRevoked {
		t.Fatalf("revoked tombstone must take precedence over target peer mismatch: got %q, want %q", got, ErrCodeAuthRevoked)
	}

	_ = config.DeviceTokenConfig{}
}

func TestHandleMessage_IdempotencyKeyMapsToClientMsgID(t *testing.T) {
	srv, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0},
		"bots": [{"id": "b1", "name": "Bot 1"}]
	}`)

	send := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3789/api/bots/b1/message", strings.NewReader(`{"message":"hello idem","async":true}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(HeaderIdempotencyKey, "idem_key_test_001")
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	first := send()
	if first.Code != http.StatusOK && first.Code != http.StatusAccepted {
		t.Fatalf("first send status = %d, body = %s", first.Code, first.Body.String())
	}
	var body1 map[string]any
	if err := json.Unmarshal(first.Body.Bytes(), &body1); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if body1["clientMsgId"] != "idem_key_test_001" {
		t.Fatalf("first clientMsgId = %v, want idem_key_test_001 (body=%s)", body1["clientMsgId"], first.Body.String())
	}

	second := send()
	if second.Code != http.StatusOK && second.Code != http.StatusAccepted {
		t.Fatalf("second send status = %d, body = %s", second.Code, second.Body.String())
	}
	var body2 map[string]any
	if err := json.Unmarshal(second.Body.Bytes(), &body2); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if body2["clientMsgId"] != "idem_key_test_001" {
		t.Fatalf("second clientMsgId = %v, want idem_key_test_001 (body=%s)", body2["clientMsgId"], second.Body.String())
	}
}

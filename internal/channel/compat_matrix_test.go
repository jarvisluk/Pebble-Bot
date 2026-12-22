package channel

import (
	"bot-hub/internal/protocol"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jarvisluk/pebble-kit/compat"
	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestCompatMatrixLayer0AndSecurityBoundaries(t *testing.T) {
	srv, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok-sec"},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`)

	// BH-SEC-01: /api/update/self-bundle is 426-exempt, NEVER auth-exempt.
	unauthBundle := httptest.NewRequest(http.MethodGet, "/api/update/self-bundle?os=darwin&arch=arm64&kind=binary", nil)
	unauthBundle.Host = "127.0.0.1:3789"
	unauthBundle.Header.Set(protocol.HeaderProtocol, "1")
	unauthRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(unauthRec, unauthBundle)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated self-bundle status = %d, want 401; body=%s", unauthRec.Code, unauthRec.Body.String())
	}

	// BH-L0-01: Pairing/discovery endpoints are never 426-blocked even when X-Pebble-Protocol: 1.
	metaReq := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
	metaReq.Host = "127.0.0.1:3789"
	metaReq.Header.Set("Authorization", "Bearer tok-sec")
	metaReq.Header.Set(protocol.HeaderProtocol, "1")
	metaRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(metaRec, metaReq)
	if metaRec.Code != http.StatusOK {
		t.Fatalf("/api/meta proto=1 status = %d, want 200; body=%s", metaRec.Code, metaRec.Body.String())
	}
	if got := metaRec.Header().Get(compat.HeaderApp); got != compat.AppPebble {
		t.Fatalf("X-Pebble-App = %q, want %q", got, compat.AppPebble)
	}

	// BH-L0-02: Non-exempt data endpoints still enforce MinClientProtocol when declared=1,
	// while unheadered legacy clients (!Declared) pass through.
	botsOld := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	botsOld.Host = "127.0.0.1:3789"
	botsOld.Header.Set("Authorization", "Bearer tok-sec")
	botsOld.Header.Set(protocol.HeaderProtocol, "1")
	botsOldRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(botsOldRec, botsOld)
	if botsOldRec.Code != http.StatusUpgradeRequired {
		t.Fatalf("/api/bots proto=1 status = %d, want 426; body=%s", botsOldRec.Code, botsOldRec.Body.String())
	}

	botsLegacy := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	botsLegacy.Host = "127.0.0.1:3789"
	botsLegacy.Header.Set("Authorization", "Bearer tok-sec")
	botsLegacyRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(botsLegacyRec, botsLegacy)
	if botsLegacyRec.Code != http.StatusOK {
		t.Fatalf("/api/bots unheadered legacy status = %d, want 200; body=%s", botsLegacyRec.Code, botsLegacyRec.Body.String())
	}
}

func TestCompatMatrixSyncReadWriteSplit(t *testing.T) {
	prevAppVer, prevMinPeer := protocol.AppVersion, protocol.MinPeerVersion
	t.Cleanup(func() {
		protocol.AppVersion, protocol.MinPeerVersion = prevAppVer, prevMinPeer
	})
	protocol.AppVersion, protocol.MinPeerVersion = "0.3.25", "0.3.20"

	srv, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok-sync"},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`)

	// BH-SYNC-01..03: Old peer (0.1.0 < 0.3.20) GET sync endpoints succeed (not 426) with degraded header.
	for _, path := range []string{"/api/sync/portable", "/api/sync/manifest", "/api/sync/delta"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer tok-sync")
		req.Header.Set(protocol.HeaderProtocol, "2")
		req.Header.Set(protocol.HeaderVersion, "0.1.0")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusUpgradeRequired {
			t.Fatalf("GET %s for old peer unexpectedly returned 426: %s", path, rec.Body.String())
		}
		if got := rec.Header().Get(compat.HeaderCompatStatus); got != string(compat.StatusDegraded) {
			t.Fatalf("GET %s X-Pebble-Compat-Status = %q, want degraded", path, got)
		}
	}

	// BH-SYNC-04..07: Old peer (0.1.0 < 0.3.20) write sync endpoints MUST return 426 peer_version_too_old.
	writeCases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/sync/portable", `{}`},
		{http.MethodPost, "/api/sync/delta", `{}`},
		{http.MethodPut, "/api/sync/file?path=test.txt", `hello`},
		{http.MethodPost, "/api/sync/live", `{}`},
	}
	for _, tc := range writeCases {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer tok-sync")
		req.Header.Set(protocol.HeaderProtocol, "2")
		req.Header.Set(protocol.HeaderVersion, "0.1.0")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUpgradeRequired {
			t.Fatalf("%s %s for old peer status = %d, want 426; body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), protocol.ErrCodePeerVersionTooOld) {
			t.Fatalf("%s %s body missing %s: %s", tc.method, tc.path, protocol.ErrCodePeerVersionTooOld, rec.Body.String())
		}
		if got := rec.Header().Get(compat.HeaderCompatStatus); got != string(compat.StatusDegraded) {
			t.Fatalf("%s %s X-Pebble-Compat-Status = %q, want degraded", tc.method, tc.path, got)
		}
	}

	// BH-SYNC-08: Unheadered legacy peer passes GET & POST enforcePeerSyncVersion without 426.
	legacyPost := httptest.NewRequest(http.MethodPost, "/api/sync/live", strings.NewReader(`{}`))
	legacyPost.Host = "127.0.0.1:3789"
	legacyPost.Header.Set("Authorization", "Bearer tok-sync")
	legacyRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(legacyRec, legacyPost)
	if legacyRec.Code == http.StatusUpgradeRequired {
		t.Fatalf("unheadered legacy POST /api/sync/live unexpectedly returned 426")
	}

	// BH-SYNC-09: Current peer version (0.3.25) has no degraded header.
	currGet := httptest.NewRequest(http.MethodGet, "/api/sync/manifest", nil)
	currGet.Host = "127.0.0.1:3789"
	currGet.Header.Set("Authorization", "Bearer tok-sync")
	currGet.Header.Set(protocol.HeaderProtocol, "2")
	currGet.Header.Set(protocol.HeaderVersion, "0.3.25")
	currRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(currRec, currGet)
	if currRec.Code != http.StatusOK {
		t.Fatalf("current peer GET /api/sync/manifest status = %d, want 200", currRec.Code)
	}
	if got := currRec.Header().Get(compat.HeaderCompatStatus); got != "" {
		t.Fatalf("current peer unexpected X-Pebble-Compat-Status = %q", got)
	}
}

func TestCompatMatrixOnboardingNeverBlocksAndReportsCompat(t *testing.T) {
	prevAppVer, prevMinPeer := protocol.AppVersion, protocol.MinPeerVersion
	t.Cleanup(func() {
		protocol.AppVersion, protocol.MinPeerVersion = prevAppVer, prevMinPeer
	})
	protocol.AppVersion, protocol.MinPeerVersion = "0.3.25", "0.3.20"

	srv, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "tok-onb"},
		"bots": [{"id": "a", "name": "A", "harness": "opencode"}]
	}`)

	cases := []struct {
		name        string
		extraFields string
		headers     map[string]string
		wantStatus  string
		wantCanPair bool
	}{
		{
			name:        "old_pebble_peer_proto1",
			extraFields: `,"app":"pebble","version":"0.1.0","protocolVersion":1`,
			headers:     map[string]string{protocol.HeaderProtocol: "1", protocol.HeaderVersion: "0.1.0", compat.HeaderApp: "pebble"},
			wantStatus:  compat.StatusDegraded,
			wantCanPair: true,
		},
		{
			name:        "cross_app_pebble_desktop",
			extraFields: `,"app":"pebble-desktop","version":"1.2.3","protocolVersion":2`,
			headers:     map[string]string{protocol.HeaderProtocol: "2", protocol.HeaderVersion: "1.2.3", compat.HeaderApp: "pebble-desktop"},
			wantStatus:  compat.StatusCompatible,
			wantCanPair: true,
		},
		{
			name:        "unheadered_legacy_peer",
			extraFields: ``,
			headers:     nil,
			wantStatus:  compat.StatusCompatible,
			wantCanPair: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, err := mesh.GenerateIdentity()
			if err != nil {
				t.Fatalf("GenerateIdentity: %v", err)
			}
			payload := fmt.Sprintf(`{"peerId":%q,"name":%q,"os":"darwin","nonce":"nonce-1234567890"%s}`, id.PeerID.String(), tc.name, tc.extraFields)
			req := httptest.NewRequest(http.MethodPost, "/api/mesh/join-requests", strings.NewReader(payload))
			req.Host = "127.0.0.1:3789"
			req.RemoteAddr = "192.168.1.99:55555"
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			srv.srv.Handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK && rec.Code != http.StatusAccepted {
				t.Fatalf("POST /api/mesh/join-requests status = %d, want 200/202; body=%s", rec.Code, rec.Body.String())
			}
			var body struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal join-request response: %v (body=%s)", err, rec.Body.String())
			}
			if body.ID == "" {
				t.Fatalf("expected non-empty request id: %s", rec.Body.String())
			}

			listReq := httptest.NewRequest(http.MethodGet, "/api/mesh/join-requests", nil)
			listReq.Host = "127.0.0.1:3789"
			listReq.Header.Set("Authorization", "Bearer tok-onb")
			listRec := httptest.NewRecorder()
			srv.srv.Handler.ServeHTTP(listRec, listReq)
			if listRec.Code != http.StatusOK {
				t.Fatalf("GET /api/mesh/join-requests status = %d, want 200; body=%s", listRec.Code, listRec.Body.String())
			}
			var listBody struct {
				Requests []struct {
					ID     string         `json:"id"`
					Compat *compat.Report `json:"compat"`
				} `json:"requests"`
			}
			if err := json.Unmarshal(listRec.Body.Bytes(), &listBody); err != nil {
				t.Fatalf("unmarshal list response: %v", err)
			}
			var found *compat.Report
			for _, item := range listBody.Requests {
				if item.ID == body.ID {
					found = item.Compat
					break
				}
			}
			if found == nil {
				t.Fatalf("expected non-nil compat report on pending request %s: %s", body.ID, listRec.Body.String())
			}
			if found.CanPair != tc.wantCanPair {
				t.Fatalf("CanPair = %v, want %v (report=%+v)", found.CanPair, tc.wantCanPair, found)
			}
			if found.Status != tc.wantStatus {
				t.Fatalf("Status = %q, want %q (report=%+v)", found.Status, tc.wantStatus, found)
			}
		})
	}
}

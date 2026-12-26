package channel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLegacyAPITokenSilentUpgradeToClusterDeviceToken(t *testing.T) {
	srv, h := newMeshOnboardingTestServer(t, "legacy-host-api-token")
	var portableSyncHits []string
	h.SetOnLocalSyncChange(func(kind, msgID string) {
		if kind == "portable" {
			portableSyncHits = append(portableSyncHits, msgID)
		}
	})
	handler := srv.srv.Handler

	// 1. Legacy apiToken session sees canUpgradeDeviceToken=true on /api/bootstrap.
	bootReq := httptest.NewRequest(http.MethodGet, "/api/bootstrap", nil)
	bootReq.Host, bootReq.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
	bootReq.Header.Set("Authorization", "Bearer legacy-host-api-token")
	bootRec := httptest.NewRecorder()
	handler.ServeHTTP(bootRec, bootReq)
	if bootRec.Code != http.StatusOK {
		t.Fatalf("bootstrap with legacy apiToken: status=%d body=%s", bootRec.Code, bootRec.Body.String())
	}
	var bootPayload struct {
		CanUpgradeDeviceToken bool `json:"canUpgradeDeviceToken"`
	}
	if err := json.Unmarshal(bootRec.Body.Bytes(), &bootPayload); err != nil {
		t.Fatalf("decode bootstrap: %v", err)
	}
	if !bootPayload.CanUpgradeDeviceToken {
		t.Fatalf("expected canUpgradeDeviceToken=true for legacy apiToken")
	}

	// 2. POST /api/auth/upgrade-device-token issues a pbd_* cluster-synced deviceToken.
	upgBody := bytes.NewBufferString(`{"deviceName":"iPhone 17 Pro","platform":"ios"}`)
	upgReq := httptest.NewRequest(http.MethodPost, "/api/auth/upgrade-device-token", upgBody)
	upgReq.Host, upgReq.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
	upgReq.Header.Set("Authorization", "Bearer legacy-host-api-token")
	upgReq.Header.Set("Content-Type", "application/json")
	upgRec := httptest.NewRecorder()
	handler.ServeHTTP(upgRec, upgReq)
	if upgRec.Code != http.StatusOK {
		t.Fatalf("upgrade-device-token: status=%d body=%s", upgRec.Code, upgRec.Body.String())
	}
	var upgResp struct {
		OK              bool   `json:"ok"`
		AlreadyUpgraded bool   `json:"alreadyUpgraded"`
		Token           string `json:"token"`
		TokenID         string `json:"tokenId"`
	}
	if err := json.Unmarshal(upgRec.Body.Bytes(), &upgResp); err != nil {
		t.Fatalf("decode upgrade resp: %v", err)
	}
	if !upgResp.OK || upgResp.AlreadyUpgraded || !strings.HasPrefix(upgResp.Token, "pbd_") || !strings.HasPrefix(upgResp.TokenID, "dev_") {
		t.Fatalf("unexpected upgrade resp: %+v", upgResp)
	}

	// 3. New pbd_* token authenticates /api/bootstrap and reports canUpgradeDeviceToken=false.
	bootReq2 := httptest.NewRequest(http.MethodGet, "/api/bootstrap", nil)
	bootReq2.Host, bootReq2.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
	bootReq2.Header.Set("Authorization", "Bearer "+upgResp.Token)
	bootRec2 := httptest.NewRecorder()
	handler.ServeHTTP(bootRec2, bootReq2)
	if bootRec2.Code != http.StatusOK {
		t.Fatalf("bootstrap with upgraded deviceToken: status=%d body=%s", bootRec2.Code, bootRec2.Body.String())
	}
	var bootPayload2 struct {
		CanUpgradeDeviceToken bool `json:"canUpgradeDeviceToken"`
	}
	if err := json.Unmarshal(bootRec2.Body.Bytes(), &bootPayload2); err != nil {
		t.Fatalf("decode bootstrap 2: %v", err)
	}
	if bootPayload2.CanUpgradeDeviceToken {
		t.Fatalf("expected canUpgradeDeviceToken=false for upgraded deviceToken")
	}

	// 4. Calling upgrade again with the pbd_* token is idempotent and does not mint a duplicate.
	srv.cfgMu.RLock()
	countBefore := len(srv.cfg.DeviceTokens)
	srv.cfgMu.RUnlock()

	upgReq2 := httptest.NewRequest(http.MethodPost, "/api/auth/upgrade-device-token", bytes.NewBufferString(`{}`))
	upgReq2.Host, upgReq2.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
	upgReq2.Header.Set("Authorization", "Bearer "+upgResp.Token)
	upgRec2 := httptest.NewRecorder()
	handler.ServeHTTP(upgRec2, upgReq2)
	if upgRec2.Code != http.StatusOK {
		t.Fatalf("second upgrade call: status=%d body=%s", upgRec2.Code, upgRec2.Body.String())
	}
	var upgResp2 struct {
		OK              bool   `json:"ok"`
		AlreadyUpgraded bool   `json:"alreadyUpgraded"`
		Token           string `json:"token"`
	}
	if err := json.Unmarshal(upgRec2.Body.Bytes(), &upgResp2); err != nil {
		t.Fatalf("decode upgrade resp 2: %v", err)
	}
	if !upgResp2.OK || !upgResp2.AlreadyUpgraded || upgResp2.Token != "" {
		t.Fatalf("expected alreadyUpgraded=true with empty token, got %+v", upgResp2)
	}
	srv.cfgMu.RLock()
	countAfter := len(srv.cfg.DeviceTokens)
	srv.cfgMu.RUnlock()
	if countAfter != countBefore {
		t.Fatalf("duplicate deviceToken minted: before=%d after=%d", countBefore, countAfter)
	}
	if len(portableSyncHits) == 0 {
		t.Fatalf("expected UpsertDeviceToken to trigger immediate portable sync notification")
	}
}

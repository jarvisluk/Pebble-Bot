package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSecretsHTTPAndAuthBoundaries(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	defer s.Shutdown(t.Context())
	mux, cuToken := s.srv.Handler, h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "computer_use", DeviceID: "local"})
	reqCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/bots/ops/secrets", bytes.NewBufferString(`{"label":"Portal Login","delivery":"secretRef","preset":"website_login","url":"https://portal.example.com/login"}`))
		r.Header.Set("Authorization", "Bearer "+cuToken)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		reqCh <- rec
	}()
	var secID string
	var gotDelivery string
	var gotFields []hub.SecretFieldSpec
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/secrets?botId=ops", nil)
		r.Header.Set("Authorization", "Bearer admin-tok")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		var body struct {
			Items []hub.PendingSecretRequest `json:"items"`
		}
		if json.Unmarshal(rec.Body.Bytes(), &body) == nil && len(body.Items) == 1 {
			secID = body.Items[0].ID
			gotDelivery = body.Items[0].Delivery
			gotFields = body.Items[0].Fields
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tbFailNowIf(t, secID == "", "expected pending secret via GET /api/secrets")
	tbLazyF(t, gotDelivery != hub.SecretDeliveryFile, "expected computer_use delivery=secretRef coerced to file, got %q", func() []any { return []any{gotDelivery} })
	tbFailIf(t, len(gotFields) != 2 || gotFields[0].Name != "username" || gotFields[1].Name != "password", "expected website_login without fields to auto-populate [username, password], got %+v", gotFields)
	rForbidden := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/secrets/"+secID+"/respond", bytes.NewBufferString(`{"action":"submit","values":{"username":"alice","password":"injected"}}`))
	rForbidden.Header.Set("Authorization", "Bearer "+cuToken)
	wForbidden := httptest.NewRecorder()
	mux.ServeHTTP(wForbidden, rForbidden)
	tbLazyF(t, wForbidden.Code != http.StatusForbidden, "expected scoped token respond rejected with 403, got %d: %s", func() []any { return []any{wForbidden.Code, wForbidden.Body.String()} })
	rOK := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/secrets/"+secID+"/respond", bytes.NewBufferString(`{"action":"submit","values":{"username":"alice","password":"real-pass-99"}}`))
	rOK.Header.Set("Authorization", "Bearer admin-tok")
	wOK := httptest.NewRecorder()
	mux.ServeHTTP(wOK, rOK)
	tbLazyF(t, wOK.Code != http.StatusOK, "expected admin respond 200, got %d: %s", func() []any { return []any{wOK.Code, wOK.Body.String()} })
	resRec := <-reqCh
	tbLazyF(t, resRec.Code != http.StatusOK, "expected POST /api/bots/ops/secrets 200, got %d: %s", func() []any { return []any{resRec.Code, resRec.Body.String()} })
	var result hub.SecretRequestResult
	tbMustf(t, json.Unmarshal(resRec.Body.Bytes(), &result), "decode result: %v")
	tbFailIf(t, result.Status != hub.SecretStatusSaved || result.Files["username"] == "" || result.Files["password"] == "", "unexpected secret result: %+v", result)
	rRevoke := httptest.NewRequest(http.MethodDelete, "http://127.0.0.1/api/secrets/"+result.SecretID, nil)
	rRevoke.Header.Set("Authorization", "Bearer "+cuToken)
	wRevoke := httptest.NewRecorder()
	mux.ServeHTTP(wRevoke, rRevoke)
	tbLazyF(t, wRevoke.Code != http.StatusOK, "expected computer_use revoke 200, got %d: %s", func() []any { return []any{wRevoke.Code, wRevoke.Body.String()} })
}

func TestSecretsMeshAggregationAndRespondForwarding(t *testing.T) {
	t.Parallel()
	// Peer A (executing host, e.g. predator) holds the pending secret request.
	tmpA := t.TempDir()
	storeA, _ := state.NewStore(filepath.Join(tmpA, "sessions.json"))
	msgStoreA, _ := state.NewMessageStore(filepath.Join(tmpA, "messages"))
	regA := harness.NewRegistry()
	regA.Register(noopHarness{kind: "opencode"})
	cfgA := &config.HubConfig{ProjectRoot: tmpA, SharedDir: filepath.Join(tmpA, "workspaces", "_shared"), StateFile: filepath.Join(tmpA, "sessions.json"), MessagesDir: filepath.Join(tmpA, "messages"), Bots: []config.BotConfig{{ID: "pebble", Name: "Pebble", Workspace: filepath.Join(tmpA, "pebble"), Harness: "opencode"}}}
	hubA := hub.New(cfgA, storeA, msgStoreA, regA)
	defer hubA.Close()
	srvA := NewHTTPServer(hubA, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok-a"})
	defer srvA.Shutdown(t.Context())
	tsA := httptest.NewServer(srvA.srv.Handler)
	defer tsA.Close()

	// Peer B (client-facing peer, e.g. macOS connected to Mac Mini) has no local secret.
	tmpB := t.TempDir()
	storeB, _ := state.NewStore(filepath.Join(tmpB, "sessions.json"))
	msgStoreB, _ := state.NewMessageStore(filepath.Join(tmpB, "messages"))
	regB := harness.NewRegistry()
	regB.Register(noopHarness{kind: "opencode"})
	cfgB := &config.HubConfig{
		ProjectRoot: tmpB,
		SharedDir:   filepath.Join(tmpB, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmpB, "sessions.json"),
		MessagesDir: filepath.Join(tmpB, "messages"),
		Bots:        []config.BotConfig{{ID: "pebble", Name: "Pebble", Workspace: filepath.Join(tmpB, "pebble"), Harness: "opencode"}},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{{ID: hubA.HostID(), URL: tsA.URL, Token: "tok-a"}},
		},
	}
	hubB := hub.New(cfgB, storeB, msgStoreB, regB)
	defer hubB.Close()
	srvB := NewHTTPServer(hubB, config.HTTPConfig{Host: "127.0.0.1", APIToken: "tok-b"})
	defer srvB.Shutdown(t.Context())

	reqCh := make(chan hub.SecretRequestResult, 1)
	go func() {
		res, _ := hubA.RequestSecret(t.Context(), "pebble", hub.SecretRequestParams{
			Label:    "DOWNSTREAM_BUMP_TOKEN",
			Preset:   hub.SecretPresetAPIToken,
			Delivery: hub.SecretDeliveryFile,
		})
		reqCh <- res
	}()

	var item hub.PendingSecretRequest
	deadline := time.Now().Add(2 * time.Second)
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for time.Now().Before(deadline) {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/secrets?botId=pebble", nil)
		r.Header.Set("Authorization", "Bearer tok-b")
		rec := httptest.NewRecorder()
		srvB.srv.Handler.ServeHTTP(rec, r)
		var body struct {
			Items []hub.PendingSecretRequest `json:"items"`
		}
		if json.Unmarshal(rec.Body.Bytes(), &body) == nil && len(body.Items) == 1 {
			item = body.Items[0]
			break
		}
		<-ticker.C
	}
	tbFailNowIf(t, item.ID == "", "expected peer B GET /api/secrets to aggregate pending secret from peer A")
	tbFailIf(t, item.OriginHost != hubA.HostID(), "expected originHost=%q, got %q", hubA.HostID(), item.OriginHost)

	const secretVal = "super-secret-value-xyz"
	rResp := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/secrets/"+item.ID+"/respond", bytes.NewBufferString(`{"action":"submit","value":"`+secretVal+`"}`))
	rResp.Header.Set("Authorization", "Bearer tok-b")
	wResp := httptest.NewRecorder()
	srvB.srv.Handler.ServeHTTP(wResp, rResp)
	tbFailIf(t, wResp.Code != http.StatusOK, "expected forwarded respond 200, got %d: %s", wResp.Code, wResp.Body.String())
	if bytes.Contains(wResp.Body.Bytes(), []byte(secretVal)) {
		t.Fatalf("respond body leaked plaintext secret value")
	}

	res := <-reqCh
	tbFailIf(t, res.Status != hub.SecretStatusSaved || res.File == "", "expected secret saved strictly on peer A, got %+v", res)
}

func TestHTTPVaultOneClickApprovalCardRoundTrip(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler
	botTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "bot"})

	svc, err := h.EnsureVault()
	tbMustf(t, err, "EnsureVault: %v")
	falseVal := false
	const secretPass = "http-vault-pass-canary-999"
	const totpSecret = "JBSWY3DPEHPK3PXP"
	pw, totp := secretPass, totpSecret
	item, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "Acme Dashboard",
		URL:         "https://dash.acme.test/login",
		Username:    "admin@acme.test",
		Password:    &pw,
		TOTPSecret:  &totp,
		AutoApprove: &falseVal,
	})
	tbMustf(t, err, "UpsertItem: %v")

	chkCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/vault/checkout", bytes.NewBufferString(`{"itemId":"`+item.ID+`"}`))
		r.Header.Set("Authorization", "Bearer "+botTok)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		chkCh <- rec
	}()

	var pending hub.PendingSecretRequest
	var rawList []byte
	deadline := time.Now().Add(3 * time.Second)
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for time.Now().Before(deadline) {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/secrets?botId=ops", nil)
		r.Header.Set("Authorization", "Bearer admin-tok")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		rawList = rec.Body.Bytes()
		var body struct {
			Items []hub.PendingSecretRequest `json:"items"`
		}
		if json.Unmarshal(rawList, &body) == nil && len(body.Items) == 1 {
			pending = body.Items[0]
			break
		}
		<-ticker.C
	}
	tbFailNowIf(t, pending.ID == "", "expected pending vault_approve card via GET /api/secrets")
	tbFailIf(t, bytes.Contains(rawList, []byte(secretPass)) || bytes.Contains(rawList, []byte(totpSecret)), "GET /api/secrets leaked plaintext secret or TOTP seed")
	tbFailIf(t, pending.Mode != hub.SecretModeVaultApprove || len(pending.VaultCandidates) != 1, "expected mode=vault_approve with 1 candidate, got mode=%q cands=%+v", pending.Mode, pending.VaultCandidates)
	cand := pending.VaultCandidates[0]
	tbFailIf(t, cand.ItemID != item.ID || cand.Host != "dash.acme.test" || cand.URL != "https://dash.acme.test/login" || cand.Username != "admin@acme.test" || !cand.HasOTP, "unexpected vaultCandidate: %+v", cand)

	rApprove := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/secrets/"+pending.ID+"/respond", bytes.NewBufferString(`{"action":"provider","provider":"vault","itemId":"`+item.ID+`"}`))
	rApprove.Header.Set("Authorization", "Bearer admin-tok")
	wApprove := httptest.NewRecorder()
	mux.ServeHTTP(wApprove, rApprove)
	tbFailIf(t, wApprove.Code != http.StatusOK, "expected approve 200, got %d: %s", wApprove.Code, wApprove.Body.String())
	tbFailIf(t, bytes.Contains(wApprove.Body.Bytes(), []byte(secretPass)), "respond body leaked plaintext password")

	chkRec := <-chkCh
	tbFailIf(t, chkRec.Code != http.StatusOK, "expected checkout 200, got %d: %s", chkRec.Code, chkRec.Body.String())
	var chkRes hub.VaultCheckoutResult
	tbMustf(t, json.Unmarshal(chkRec.Body.Bytes(), &chkRes), "decode checkout result: %v")
	tbFailIf(t, chkRes.Status != hub.SecretStatusSaved || chkRes.Files["username"] == "" || chkRes.Files["password"] == "" || chkRes.Files["otp"] == "", "expected paired {username,password,otp} files, got %+v", chkRes)
	uRaw, err := os.ReadFile(chkRes.Files["username"])
	tbMustf(t, err, "read username: %v")
	pRaw, err := os.ReadFile(chkRes.Files["password"])
	tbMustf(t, err, "read password: %v")
	oRaw, err := os.ReadFile(chkRes.Files["otp"])
	tbMustf(t, err, "read otp: %v")
	tbFailIf(t, string(uRaw) != "admin@acme.test" || string(pRaw) != secretPass || len(strings.TrimSpace(string(oRaw))) != 6, "unexpected checked out files: user=%q pass=%q otp=%q", string(uRaw), string(pRaw), string(oRaw))
}

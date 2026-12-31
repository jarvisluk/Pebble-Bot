package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func newVaultTestServer(t *testing.T) (*hub.Hub, *HTTPServer, http.Handler, string) {
	t.Helper()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "hub.db")))(t, "new store: %v")
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "hub.db"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	t.Cleanup(func() { _ = s.Shutdown(t.Context()) })
	return h, s, s.srv.Handler, tmp
}
func pairVaultTestPeers(t *testing.T, hubs ...*hub.Hub) {
	t.Helper()
	for _, h := range hubs {
		if h.MeshNode() == nil {
			tbMustf(t, h.StartMesh(), "StartMesh: %v")
		}
	}
	for i, a := range hubs {
		mnA := a.MeshNode()
		for j, b := range hubs {
			if i == j {
				continue
			}
			mnB := b.MeshNode()
			tbMustf(t, mnA.PinPeerPQPublicKey(mnB.PeerID(), mnB.Identity().PQPublicKey), "PinPeerPQPublicKey: %v")
		}
	}
}

func TestVaultHTTPPrincipalsAutoCheckoutAndPeerSync(t *testing.T) {
	t.Parallel()
	h1, _, mux1, _ := newVaultTestServer(t)
	tbMustf(t, h1.StartMesh(), "StartMesh h1: %v")
	doReq := func(mux http.Handler, method, path, tok, body string) *httptest.ResponseRecorder {
		var rdr *bytes.Buffer
		if body != "" {
			rdr = bytes.NewBufferString(body)
		} else {
			rdr = bytes.NewBuffer(nil)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, rdr)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	wCreate := doReq(
		mux1, http.MethodPost, "/api/vault/items", "admin-tok",
		`{
		"kind":"website_login",
		"title":"GitHub",
		"url":"https://github.com/login",
		"username":"jarvisluk",
		"password":"gh_password_top_secret",
		"totpSecret":"JBSWY3DPEHPK3PXP"
	}`,
	)
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("create login failed: %d %s", wCreate.Code, wCreate.Body.String())
	}
	var created struct {
		Item vault.ItemSummary `json:"item"`
	}
	_ = json.Unmarshal(wCreate.Body.Bytes(), &created)
	tbFailIf(t, created.Item.ID == "" || !created.Item.HasTOTP || !created.Item.AutoApprove, "unexpected created item: %+v", created.Item)
	wSSH := doReq(
		mux1, http.MethodPost, "/api/vault/items", "admin-tok",
		`{
		"kind":"ssh_key",
		"title":"Prod Server",
		"generateSsh":true,
		"username":"ubuntu",
		"sshHost":"10.0.0.5"
	}`,
	)
	if wSSH.Code != http.StatusCreated {
		t.Fatalf("create ssh failed: %d %s", wSSH.Code, wSSH.Body.String())
	}
	var createdSSH struct {
		Item vault.ItemSummary `json:"item"`
	}
	_ = json.Unmarshal(wSSH.Body.Bytes(), &createdSSH)
	botToken := h1.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"})
	svc1, _ := h1.EnsureVault()
	extTokBytes, err := os.ReadFile(svc1.ExternalAgentTokenPath())
	tbFailIf(t, err != nil, "read external agent token: %v", err)
	extToken := strings.TrimSpace(string(extTokBytes))
	for _, restrictedTok := range []string{botToken, extToken} {
		if wRev := doReq(mux1, http.MethodPost, "/api/vault/items/"+created.Item.ID+"/reveal", restrictedTok, `{}`); wRev.Code != http.StatusForbidden {
			t.Fatalf("expected 403 on reveal for restricted token %q, got %d", restrictedTok[:10], wRev.Code)
		}
		wExp := doReq(mux1, http.MethodPost, "/api/vault/export", restrictedTok, `{}`)
		tbFailIf(t, wExp.Code != http.StatusForbidden, "expected 403 on export for restricted token, got %d", wExp.Code)
		wDel := doReq(mux1, http.MethodDelete, "/api/vault/items/"+created.Item.ID, restrictedTok, ``)
		tbFailIf(t, wDel.Code != http.StatusForbidden, "expected 403 on delete for restricted token, got %d", wDel.Code)
	}
	if wList := doReq(mux1, http.MethodGet, "/api/vault/items", extToken, ``); wList.Code != http.StatusOK || strings.Contains(wList.Body.String(), "gh_password_top_secret") {
		t.Fatalf("external agent list failed or leaked secret: %d %s", wList.Code, wList.Body.String())
	}
	wChk := doReq(mux1, http.MethodPost, "/api/vault/checkout", extToken, `{"itemId":"`+createdSSH.Item.ID+`","useSshAgent":true,"callerProcess":"claude"}`)
	if wChk.Code != http.StatusOK {
		t.Fatalf("external agent ssh checkout failed: %d %s", wChk.Code, wChk.Body.String())
	}
	var chkRes hub.VaultCheckoutResult
	_ = json.Unmarshal(wChk.Body.Bytes(), &chkRes)
	tbFailIf(t, chkRes.SSHAuthSock == "" || chkRes.SecretID == "", "expected ephemeral SSHAuthSock, got %+v", chkRes)
	if wRevoke := doReq(mux1, http.MethodDelete, "/api/secrets/"+chkRes.SecretID, extToken, ``); wRevoke.Code != http.StatusOK {
		t.Fatalf("external agent revoke failed: %d %s", wRevoke.Code, wRevoke.Body.String())
	}
	wAutoSec := doReq(
		mux1, http.MethodPost, "/api/bots/ops/secrets", botToken,
		`{
		"label":"GitHub Login",
		"preset":"website_login",
		"url":"https://github.com/settings",
		"fields":[
			{"name":"username","label":"User","kind":"username","secret":false},
			{"name":"password","label":"Pass","kind":"password","secret":true},
			{"name":"otp","label":"2FA","kind":"otp","secret":true}
		]
	}`,
	)
	if wAutoSec.Code != http.StatusOK {
		t.Fatalf("bot request_secret auto-vault failed: %d %s", wAutoSec.Code, wAutoSec.Body.String())
	}
	var secRes hub.SecretRequestResult
	_ = json.Unmarshal(wAutoSec.Body.Bytes(), &secRes)
	tbFailIf(t, secRes.Status != hub.SecretStatusSaved || secRes.VaultItemID != created.Item.ID || len(secRes.Files["otp"]) == 0, "expected auto-fulfilled GitHub + OTP files, got %+v", secRes)
	otpBytes, _ := os.ReadFile(secRes.Files["otp"])
	tbFailIf(t, len(strings.TrimSpace(string(otpBytes))) != 6, "expected 6-digit live TOTP in temp file, got %q", string(otpBytes))
	reqCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		reqCh <- doReq(mux1, http.MethodPost, "/api/bots/ops/secrets", botToken, `{
			"label":"Vercel Token",
			"preset":"api_token"
		}`)
	}()
	var pendingID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		wPend := doReq(mux1, http.MethodGet, "/api/secrets?botId=ops", "admin-tok", ``)
		var body struct {
			Items []hub.PendingSecretRequest `json:"items"`
		}
		if json.Unmarshal(wPend.Body.Bytes(), &body) == nil && len(body.Items) == 1 {
			tbFailIf(t, !body.Items[0].DefaultSaveToVault, "expected DefaultSaveToVault=true on api_token request")
			pendingID = body.Items[0].ID
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tbFailNowIf(t, pendingID == "", "timed out waiting for pending secret request")
	if wResp := doReq(mux1, http.MethodPost, "/api/secrets/"+pendingID+"/respond", "admin-tok", `{"action":"submit","value":"vercel_tok_123"}`); wResp.Code != http.StatusOK {
		t.Fatalf("respond secret failed: %d %s", wResp.Code, wResp.Body.String())
	}
	<-reqCh
	itemsAfter, _ := svc1.ListItems("", "Vercel", "")
	tbFailIf(t, len(itemsAfter) != 1, "expected submitted secret saved to vault by default, got %+v", itemsAfter)
	h2, s2, _, _ := newVaultTestServer(t)
	pairVaultTestPeers(t, h1, h2)
	srv1 := httptest.NewServer(mux1)
	defer srv1.Close()
	tbFailNowIf(t, !s2.syncPeerVault(t.Context(), srv1.Client(), srv1.URL, "admin-tok", "both"), "expected syncPeerVault to succeed")
	svc2, _ := h2.EnsureVault()
	rev2, err := svc2.RevealItem(created.Item.ID)
	tbFailIf(t, err != nil || rev2.Secret.Password != "gh_password_top_secret", "expected peer 2 to auto-decrypt synced item via PQC Hybrid KEM grant, got err=%v rev=%+v", err, rev2)
}

type staticURLRoundTripper struct {
	target *url.URL
	inner  http.RoundTripper
}

func (rt staticURLRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	cp := req.Clone(req.Context())
	cp.URL.Scheme = rt.target.Scheme
	cp.URL.Host = rt.target.Host
	cp.Host = rt.target.Host
	return rt.inner.RoundTrip(cp)
}

func TestSyncPeerVaultIsolatesMeshCursorsAndGrantsOnPush(t *testing.T) {
	t.Parallel()
	h1, s1, _, _ := newVaultTestServer(t)
	h2, _, mux2, _ := newVaultTestServer(t)
	h3, _, mux3, _ := newVaultTestServer(t)
	pairVaultTestPeers(t, h1, h2, h3)
	svc1, err := h1.EnsureVault()
	tbMust(t, err)
	created, err := svc1.UpsertItem(vault.UpsertInput{Kind: vault.KindSystemKey, Subkind: vault.SubkindAPIEnv, Title: "SiliconFlow", Env: map[string]string{"SILICONFLOW_API_KEY": "sk-sf-multi-peer-999"}})
	tbMust(t, err)
	srv2 := httptest.NewServer(mux2)
	defer srv2.Close()
	srv3 := httptest.NewServer(mux3)
	defer srv3.Close()
	u2, _ := url.Parse(srv2.URL)
	u3, _ := url.Parse(srv3.URL)
	cli2 := &http.Client{Transport: staticURLRoundTripper{target: u2, inner: srv2.Client().Transport}}
	cli3 := &http.Client{Transport: staticURLRoundTripper{target: u3, inner: srv3.Client().Transport}}
	tbFailNowIf(t, !s1.syncPeerVault(t.Context(), cli2, "http://mesh.local", "admin-tok", "push", "predator-a0c1"), "expected push to peer2 to succeed")
	tbFailNowIf(t, !s1.syncPeerVault(t.Context(), cli3, "http://mesh.local", "admin-tok", "push", "mac-mini-5c08"), "expected push to peer3 to succeed")
	svc2, _ := h2.EnsureVault()
	rev2, err2 := svc2.RevealItem(created.ID)
	tbFailIf(t, err2 != nil || rev2.Secret.Env["SILICONFLOW_API_KEY"] != "sk-sf-multi-peer-999", "peer2 failed to decrypt pushed vault env: err=%v rev=%+v", err2, rev2)
	svc3, _ := h3.EnsureVault()
	rev3, err3 := svc3.RevealItem(created.ID)
	tbFailIf(t, err3 != nil || rev3.Secret.Env["SILICONFLOW_API_KEY"] != "sk-sf-multi-peer-999", "peer3 missed pushed vault env due to shared mesh.local cursor: err=%v rev=%+v", err3, rev3)
}

func TestVaultHTTPPasskeyAssertOTPMergeAndCheckoutUpgrade(t *testing.T) {
	t.Parallel()
	h, _, mux, _ := newVaultTestServer(t)
	doReq := func(method, path, tok, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, bytes.NewBufferString(body))
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	botToken := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"})
	svc, err := h.EnsureVault()
	tbMust(t, err)
	extTokBytes, err := os.ReadFile(svc.ExternalAgentTokenPath())
	tbMust(t, err)
	extToken := strings.TrimSpace(string(extTokBytes))

	// 1. Create a Passkey (autoApprove=true) and a restricted Passkey (autoApprove=false)
	wPK := doReq(http.MethodPost, "/api/vault/items", "admin-tok", `{
		"kind":"passkey",
		"title":"GitHub Passkey",
		"username":"alice",
		"passkeyRpId":"github.com",
		"generatePasskey":true,
		"autoApprove":true
	}`)
	if wPK.Code != http.StatusCreated {
		t.Fatalf("create passkey failed: %d %s", wPK.Code, wPK.Body.String())
	}
	var pkCreated struct {
		Item vault.ItemSummary `json:"item"`
	}
	tbMust(t, json.Unmarshal(wPK.Body.Bytes(), &pkCreated))
	if pkCreated.Item.Kind != vault.KindPasskey || pkCreated.Item.PasskeyRPID != "github.com" || pkCreated.Item.PasskeyCredentialID == "" {
		t.Fatalf("unexpected passkey summary: %+v", pkCreated.Item)
	}

	wPKDeny := doReq(http.MethodPost, "/api/vault/items", "admin-tok", `{
		"kind":"passkey",
		"title":"Bank Passkey",
		"username":"alice",
		"passkeyRpId":"bank.example.com",
		"generatePasskey":true,
		"autoApprove":false
	}`)
	if wPKDeny.Code != http.StatusCreated {
		t.Fatalf("create restricted passkey failed: %d %s", wPKDeny.Code, wPKDeny.Body.String())
	}
	var pkDeny struct {
		Item vault.ItemSummary `json:"item"`
	}
	tbMust(t, json.Unmarshal(wPKDeny.Body.Bytes(), &pkDeny))

	// 2. Scoped bot and external agent can assert autoApprove passkey, signCount increments, zero private key leak
	wAssert1 := doReq(http.MethodPost, "/api/vault/passkey/assert", botToken, `{
		"rpId":"github.com",
		"origin":"https://github.com",
		"challenge":"Y2hhbGxlbmdlMQ"
	}`)
	if wAssert1.Code != http.StatusOK {
		t.Fatalf("scoped passkey assert failed: %d %s", wAssert1.Code, wAssert1.Body.String())
	}
	if strings.Contains(wAssert1.Body.String(), "PRIVATE KEY") || strings.Contains(wAssert1.Body.String(), "passkeyPrivateKey") {
		t.Fatalf("passkey assert leaked private key: %s", wAssert1.Body.String())
	}
	var assert1 vault.PasskeyAssertResponse
	tbMust(t, json.Unmarshal(wAssert1.Body.Bytes(), &assert1))
	if assert1.SignCount != 1 || assert1.Signature == "" || assert1.AuthenticatorData == "" || assert1.ClientDataJSON == "" {
		t.Fatalf("unexpected passkey assertion 1: %+v", assert1)
	}

	wAssert2 := doReq(http.MethodPost, "/api/vault/passkey/assert", extToken, `{
		"itemId":"`+pkCreated.Item.ID+`",
		"origin":"https://github.com",
		"challenge":"Y2hhbGxlbmdlMg"
	}`)
	if wAssert2.Code != http.StatusOK {
		t.Fatalf("external passkey assert failed: %d %s", wAssert2.Code, wAssert2.Body.String())
	}
	var assert2 vault.PasskeyAssertResponse
	tbMust(t, json.Unmarshal(wAssert2.Body.Bytes(), &assert2))
	if assert2.SignCount != 2 {
		t.Fatalf("expected signCount=2, got %d", assert2.SignCount)
	}

	// Policy check: autoApprove=false returns 403 for scoped/external, 200 for admin
	for _, tok := range []string{botToken, extToken} {
		wForb := doReq(http.MethodPost, "/api/vault/passkey/assert", tok, `{
			"itemId":"`+pkDeny.Item.ID+`",
			"origin":"https://bank.example.com",
			"challenge":"Y2hhbGxlbmdlMw"
		}`)
		if wForb.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for autoApprove=false passkey assert, got %d %s", wForb.Code, wForb.Body.String())
		}
		// Reveal & export still 403
		if wRev := doReq(http.MethodPost, "/api/vault/items/"+pkCreated.Item.ID+"/reveal", tok, `{}`); wRev.Code != http.StatusForbidden {
			t.Fatalf("expected 403 on passkey reveal, got %d", wRev.Code)
		}
		if wExp := doReq(http.MethodPost, "/api/vault/export", tok, `{"format":"cxf"}`); wExp.Code != http.StatusForbidden {
			t.Fatalf("expected 403 on cxf export, got %d", wExp.Code)
		}
	}
	wAdminAssert := doReq(http.MethodPost, "/api/vault/passkey/assert", "admin-tok", `{
		"itemId":"`+pkDeny.Item.ID+`",
		"origin":"https://bank.example.com",
		"challenge":"Y2hhbGxlbmdlMw"
	}`)
	if wAdminAssert.Code != http.StatusOK {
		t.Fatalf("expected admin passkey assert 200, got %d %s", wAdminAssert.Code, wAdminAssert.Body.String())
	}

	// 3. Create TOTP login (with recovery codes) and HOTP login, test /api/vault/otp and /api/vault/checkout
	wLogin := doReq(http.MethodPost, "/api/vault/items", "admin-tok", `{
		"kind":"website_login",
		"title":"GitHub Login",
		"url":"https://github.com/login",
		"username":"alice",
		"password":"gh_password_123",
		"totpSecret":"JBSWY3DPEHPK3PXP",
		"recoveryCodes":["REC-111","REC-222","REC-333"]
	}`)
	if wLogin.Code != http.StatusCreated {
		t.Fatalf("create totp login failed: %d %s", wLogin.Code, wLogin.Body.String())
	}

	wOTP := doReq(http.MethodPost, "/api/vault/otp", botToken, `{"domain":"github.com","username":"alice"}`)
	if wOTP.Code != http.StatusOK {
		t.Fatalf("scoped TOTP request failed: %d %s", wOTP.Code, wOTP.Body.String())
	}
	var otpRes vault.OTPResult
	tbMust(t, json.Unmarshal(wOTP.Body.Bytes(), &otpRes))
	if otpRes.OTPType != vault.OTPTypeTOTP || len(otpRes.Code) != 6 || len(otpRes.NextCode) != 6 || otpRes.RecoveryCodesCount != 3 {
		t.Fatalf("unexpected TOTP response: %+v", otpRes)
	}

	// Checkout upgrade: returns live OTP, matching passkeys, and recoveryCodesCount
	wChk := doReq(http.MethodPost, "/api/vault/checkout", botToken, `{"url":"https://github.com/login"}`)
	if wChk.Code != http.StatusOK {
		t.Fatalf("checkout failed: %d %s", wChk.Code, wChk.Body.String())
	}
	var chkRes hub.VaultCheckoutResult
	tbMust(t, json.Unmarshal(wChk.Body.Bytes(), &chkRes))
	if chkRes.OTP == nil || len(chkRes.OTP.Code) != 6 || len(chkRes.OTP.NextCode) != 6 || chkRes.RecoveryCodesCount != 3 || len(chkRes.Passkeys) != 1 || chkRes.Passkeys[0].RPID != "github.com" {
		t.Fatalf("expected upgraded checkout with OTP, passkeys, and recoveryCodesCount, got %+v", chkRes)
	}

	// HOTP counter increment
	wHOTPCreate := doReq(http.MethodPost, "/api/vault/items", "admin-tok", `{
		"kind":"website_login",
		"title":"Corp VPN",
		"url":"https://vpn.example.com",
		"username":"alice",
		"password":"vpn_password",
		"totpSecret":"otpauth://hotp/CorpVPN:alice?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&counter=0"
	}`)
	if wHOTPCreate.Code != http.StatusCreated {
		t.Fatalf("create hotp login failed: %d %s", wHOTPCreate.Code, wHOTPCreate.Body.String())
	}
	wHOTP1 := doReq(http.MethodPost, "/api/vault/otp", extToken, `{"domain":"vpn.example.com","advanceCounter":true}`)
	if wHOTP1.Code != http.StatusOK {
		t.Fatalf("hotp 1 failed: %d %s", wHOTP1.Code, wHOTP1.Body.String())
	}
	var hotp1 vault.OTPResult
	tbMust(t, json.Unmarshal(wHOTP1.Body.Bytes(), &hotp1))
	if hotp1.OTPType != vault.OTPTypeHOTP || hotp1.Code != "755224" || hotp1.Counter != 0 {
		t.Fatalf("unexpected hotp 1: %+v", hotp1)
	}
	wHOTP2 := doReq(http.MethodPost, "/api/vault/otp", extToken, `{"domain":"vpn.example.com","advanceCounter":true}`)
	if wHOTP2.Code != http.StatusOK {
		t.Fatalf("hotp 2 failed: %d %s", wHOTP2.Code, wHOTP2.Body.String())
	}
	var hotp2 vault.OTPResult
	tbMust(t, json.Unmarshal(wHOTP2.Body.Bytes(), &hotp2))
	if hotp2.Code != "287082" || hotp2.Counter != 1 {
		t.Fatalf("expected hotp counter incremented to 1 (code 287082), got %+v", hotp2)
	}

	// 4. Multi-source CSV import with smart merge via HTTP
	chromeCSV := "name,url,username,password,note\nStripe,https://dashboard.stripe.com,ops@example.com,stripe_pass_1,\nNotion,https://notion.so,ops@example.com,notion_pass_1,\n"
	wImp1 := doReq(http.MethodPost, "/api/vault/import", "admin-tok", `{"format":"csv","source":"chrome","onConflict":"merge","content":`+strconvQuote(chromeCSV)+`}`)
	if wImp1.Code != http.StatusOK {
		t.Fatalf("chrome import failed: %d %s", wImp1.Code, wImp1.Body.String())
	}

	// iCloud CSV: Stripe is enrichable (adds OTPAuth + Notes), Notion has conflicting password, Linear is new with confirm-by-default (autoApprove=false)
	icloudCSV := "Title,URL,Username,Password,Notes,OTPAuth\nStripe,https://dashboard.stripe.com,ops@example.com,stripe_pass_1,Billing account,otpauth://totp/Stripe?secret=JBSWY3DPEHPK3PXP\nNotion,https://notion.so,ops@example.com,notion_pass_DIFFERENT,,\nLinear,https://linear.app,ops@example.com,linear_pass_1,,\n"
	wImp2 := doReq(http.MethodPost, "/api/vault/import", "admin-tok", `{"format":"csv","source":"icloud","onConflict":"merge","autoApprove":false,"content":`+strconvQuote(icloudCSV)+`}`)
	if wImp2.Code != http.StatusOK {
		t.Fatalf("icloud merge import failed: %d %s", wImp2.Code, wImp2.Body.String())
	}
	var imp2 vault.ImportResult
	tbMust(t, json.Unmarshal(wImp2.Body.Bytes(), &imp2))
	if imp2.Enriched != 1 || imp2.Updated != 1 || imp2.Conflicts != 1 || imp2.Added != 1 || imp2.Skipped != 1 {
		t.Fatalf("unexpected merge import result: %+v", imp2)
	}
	if len(imp2.Preview) != 3 || imp2.Preview[0].MatchStatus != "enrichable" || imp2.Preview[1].MatchStatus != "conflict" || imp2.Preview[2].MatchStatus != "new" {
		t.Fatalf("unexpected merge preview: %+v", imp2.Preview)
	}

	// Verify audit log recorded both passkey_assert and otp
	audits, err := h.Store().ListVaultAudit(20)
	tbMust(t, err)
	var sawPKAudit, sawOTPAudit bool
	for _, a := range audits {
		if a.Action == "passkey_assert" {
			sawPKAudit = true
		}
		if a.Action == "otp" {
			sawOTPAudit = true
		}
	}
	if !sawPKAudit || !sawOTPAudit {
		t.Fatalf("expected vault_audit entries for passkey_assert and otp, got %+v", audits)
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestVaultConfigAndExportRequireHostOwnerAuth(t *testing.T) {
	_, srv, mux, _ := newVaultTestServer(t)
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host, req.RemoteAddr = "127.0.0.1", "127.0.0.1:50000"
		req.Header.Set("Authorization", "Bearer admin-tok")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	var calls int
	var authErr error
	srv.SetOwnerAuthVerifier(func(_ context.Context, _ string) error {
		calls++
		return authErr
	})

	// Seed one item so export succeeds when approved.
	wCreate := doReq(http.MethodPost, "/api/vault/items", `{"kind":"website_login","title":"Example","url":"https://example.com","username":"u","password":"p"}`)
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("create item failed: %d %s", wCreate.Code, wCreate.Body.String())
	}

	// Cancelled host owner auth blocks config toggle and preserves default externalAgentEnabled=true.
	authErr = ErrOwnerAuthCancelled
	wCfgCancel := doReq(http.MethodPost, "/api/vault/config", `{"externalAgentEnabled":false}`)
	if wCfgCancel.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cancelled vault config, got %d %s", wCfgCancel.Code, wCfgCancel.Body.String())
	}
	if !strings.Contains(wCfgCancel.Body.String(), "owner_auth_cancelled") {
		t.Fatalf("expected owner_auth_cancelled, got %s", wCfgCancel.Body.String())
	}
	if calls != 1 {
		t.Fatalf("expected 1 owner auth call, got %d", calls)
	}

	// No-op config update (externalAgentEnabled already true) must not trigger owner auth.
	wCfgNoop := doReq(http.MethodPost, "/api/vault/config", `{"externalAgentEnabled":true}`)
	if wCfgNoop.Code != http.StatusOK || calls != 1 {
		t.Fatalf("expected 200 and no extra auth call on no-op config, got code=%d calls=%d", wCfgNoop.Code, calls)
	}

	// Approved host owner auth applies config toggle.
	authErr = nil
	wCfgOK := doReq(http.MethodPost, "/api/vault/config", `{"externalAgentEnabled":false}`)
	if wCfgOK.Code != http.StatusOK || calls != 2 {
		t.Fatalf("expected 200 and calls=2, got code=%d calls=%d body=%s", wCfgOK.Code, calls, wCfgOK.Body.String())
	}

	// Export requires host owner auth.
	authErr = ErrOwnerAuthCancelled
	wExpCancel := doReq(http.MethodPost, "/api/vault/export", `{"format":"cxf"}`)
	if wExpCancel.Code != http.StatusForbidden || !strings.Contains(wExpCancel.Body.String(), "owner_auth_cancelled") {
		t.Fatalf("expected 403 owner_auth_cancelled on export, got %d %s", wExpCancel.Code, wExpCancel.Body.String())
	}

	authErr = nil
	wExpOK := doReq(http.MethodPost, "/api/vault/export", `{"format":"cxf"}`)
	if wExpOK.Code != http.StatusOK {
		t.Fatalf("expected 200 on approved export, got %d %s", wExpOK.Code, wExpOK.Body.String())
	}
}

func TestVaultCheckoutComputerUseDevicePinning(t *testing.T) {
	t.Parallel()
	const remoteHost = "luks-macbook-pro-local-4693"
	const secretPassword = "vault_zero_plaintext_pw_99"

	h, s, mux, _ := newVaultTestServer(t)
	selfHost := s.selfHostID()
	tbFailNowIf(t, selfHost == "", "expected non-empty selfHostID")

	// Connect a mock WS node for remoteHost to capture file_write calls.
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		h.Nodes().ServeWSWithAuth(r.Context(), conn, node.NodeAuth{})
	}))
	defer wsSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(wsSrv.URL, "http"), nil)
	tbMustf(t, err, "dial ws: %v")
	defer conn.CloseNow()

	helloFrame, _ := json.Marshal(node.WSFrame{
		Type: node.FrameHello,
		Payload: mustMarshalChannelJSON(node.WSHelloPayload{
			ID:           remoteHost,
			OS:           "darwin",
			Permissions:  []string{node.PermExec, node.PermFiles, node.PermDesktop},
			Capabilities: []string{protocol.CapNodeWS, protocol.CapNodeExecEnv, protocol.CapNodeVirtualSlots},
		}),
	})
	tbMustf(t, conn.Write(ctx, websocket.MessageText, helloFrame), "write hello: %v")
	_, _, err = conn.Read(ctx)
	tbMustf(t, err, "read hello_ack: %v")

	writtenCh := make(chan node.SecretWriteArgs, 16)
	go func() {
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var f node.WSFrame
			if json.Unmarshal(data, &f) != nil || f.Type != node.FrameRPCCall {
				continue
			}
			var cmd node.Command
			_ = json.Unmarshal(f.Payload, &cmd)
			outStr := "ok"
			if cmd.Action == "secret_write" {
				var args node.SecretWriteArgs
				_ = json.Unmarshal(cmd.Args, &args)
				writtenCh <- args
				files := make(map[string]string, len(args.Values))
				for k := range args.Values {
					files[k] = "/remote/secrets/" + args.SecretID + "/" + k
				}
				rawOut, _ := json.Marshal(node.SecretWriteResult{
					Files:     files,
					ExpiresAt: time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339),
				})
				outStr = string(rawOut)
			}
			resFrame, _ := json.Marshal(node.WSFrame{
				Type:    node.FrameRPCResult,
				Payload: mustMarshalChannelJSON(node.Result{CallID: cmd.CallID, NodeID: remoteHost, OK: true, Output: outStr}),
			})
			_ = conn.Write(ctx, websocket.MessageText, resFrame)
		}
	}()

	doReq := func(method, path, tok, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	// Create an auto-approve website_login item in the vault.
	wCreate := doReq(http.MethodPost, "/api/vault/items", "admin-tok", `{
		"kind":"website_login",
		"title":"Portal",
		"url":"https://portal.example.com/login",
		"username":"alice",
		"password":"`+secretPassword+`"
	}`)
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("create vault item failed: %d %s", wCreate.Code, wCreate.Body.String())
	}
	var created struct {
		Item vault.ItemSummary `json:"item"`
	}
	tbMustf(t, json.Unmarshal(wCreate.Body.Bytes(), &created), "decode item: %v")

	cuHostTok := h.IssueScopedToken(hub.ScopedTokenClaims{
		BotID:    "ops",
		TaskID:   "tsk_cu_vault",
		DeviceID: "host:" + remoteHost,
		Role:     "computer_use",
	})
	defer h.RevokeScopedToken(cuHostTok)

	// 1. computer_use can list vault items.
	wList := doReq(http.MethodGet, "/api/vault/items?q=Portal", cuHostTok, "")
	tbFailIf(t, wList.Code != http.StatusOK || !strings.Contains(wList.Body.String(), created.Item.ID), "expected list_vault_items 200, got %d %s", wList.Code, wList.Body.String())

	// 2. Omitted nodeId auto-binds to remoteHost and writes ephemeral files remotely with zero plaintext in HTTP response.
	for _, tc := range []struct {
		name   string
		nodeID string
	}{
		{name: "omitted_nodeId", nodeID: ""},
		{name: "default_nodeId", nodeID: "_default"},
		{name: "bare_host_nodeId", nodeID: remoteHost},
		{name: "prefixed_host_nodeId", nodeID: "host:" + remoteHost},
	} {
		payload := `{"itemId":"` + created.Item.ID + `"}`
		if tc.nodeID != "" {
			payload = `{"itemId":"` + created.Item.ID + `","nodeId":"` + tc.nodeID + `"}`
		}
		wOut := doReq(http.MethodPost, "/api/vault/checkout", cuHostTok, payload)
		tbFailIf(t, wOut.Code != http.StatusOK, "%s: checkout status=%d body=%s", tc.name, wOut.Code, wOut.Body.String())
		tbFailIf(t, strings.Contains(wOut.Body.String(), secretPassword), "%s: plaintext password leaked in checkout response!", tc.name)
		var res hub.VaultCheckoutResult
		tbMustf(t, json.Unmarshal(wOut.Body.Bytes(), &res), "%s: decode checkout: %v", tc.name)
		tbFailIf(t, res.NodeID != remoteHost || len(res.Files) == 0, "%s: expected remote checkout on %q with files, got %+v", tc.name, remoteHost, res)
		// Verify remote secret_write RPC received the password on remoteHost.
		select {
		case sw := <-writtenCh:
			tbFailIf(t, sw.Values["password"] != secretPassword, "%s: expected remote secret_write with password on %q, got %+v", tc.name, remoteHost, sw.Values)
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: timed out waiting for remote secret_write", tc.name)
		}
	}

	// 3. computer_use bound to remoteHost cannot check out to another node, local, or selfHost.
	for _, badNode := range []string{"other-node", "host:other-host", "local", "host:" + selfHost, selfHost, "host:" + remoteHost + ":virtual:desk-1"} {
		wDenied := doReq(http.MethodPost, "/api/vault/checkout", cuHostTok, `{"itemId":"`+created.Item.ID+`","nodeId":"`+badNode+`"}`)
		tbFailIf(t, wDenied.Code != http.StatusForbidden, "checkout with bad nodeId=%q got %d %s, want 403", badNode, wDenied.Code, wDenied.Body.String())
	}

	// 4. computer_use bound to host:<remoteHost>:virtual:desk-1 allows omitted/matching slot and rejects mismatched slot.
	cuSlotTok := h.IssueScopedToken(hub.ScopedTokenClaims{
		BotID:    "ops",
		TaskID:   "tsk_cu_vault_slot",
		DeviceID: "host:" + remoteHost + ":virtual:desk-1",
		Role:     "computer_use",
	})
	defer h.RevokeScopedToken(cuSlotTok)
	wSlotBad := doReq(http.MethodPost, "/api/vault/checkout", cuSlotTok, `{"itemId":"`+created.Item.ID+`","nodeId":"host:`+remoteHost+`:virtual:desk-2"}`)
	tbFailIf(t, wSlotBad.Code != http.StatusForbidden, "checkout with mismatched slot got %d %s, want 403", wSlotBad.Code, wSlotBad.Body.String())
	wSlotOK := doReq(http.MethodPost, "/api/vault/checkout", cuSlotTok, `{"itemId":"`+created.Item.ID+`"}`)
	tbFailIf(t, wSlotOK.Code != http.StatusOK, "checkout with virtual slot omitted nodeId got %d %s, want 200", wSlotOK.Code, wSlotOK.Body.String())
	var slotRes hub.VaultCheckoutResult
	tbMustf(t, json.Unmarshal(wSlotOK.Body.Bytes(), &slotRes), "decode slot checkout: %v")
	tbFailIf(t, slotRes.NodeID != remoteHost, "expected slot checkout on %q, got %+v", remoteHost, slotRes)
	select {
	case sw := <-writtenCh:
		tbFailIf(t, sw.Values["password"] != secretPassword, "expected remote slot secret_write with password, got %+v", sw.Values)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for remote slot secret_write")
	}

	// 5. Local computer_use worker (bound to local or host:<selfHost>) cannot target remote nodes, but can check out locally.
	for _, localDev := range []string{"local", "host:" + selfHost} {
		cuLocalTok := h.IssueScopedToken(hub.ScopedTokenClaims{
			BotID:    "ops",
			TaskID:   "tsk_cu_vault_local",
			DeviceID: localDev,
			Role:     "computer_use",
		})
		wRemoteDenied := doReq(http.MethodPost, "/api/vault/checkout", cuLocalTok, `{"itemId":"`+created.Item.ID+`","nodeId":"host:`+remoteHost+`"}`)
		tbFailIf(t, wRemoteDenied.Code != http.StatusForbidden, "local(%s) checkout to remote got %d %s, want 403", localDev, wRemoteDenied.Code, wRemoteDenied.Body.String())
		wLocalOK := doReq(http.MethodPost, "/api/vault/checkout", cuLocalTok, `{"itemId":"`+created.Item.ID+`"}`)
		tbFailIf(t, wLocalOK.Code != http.StatusOK, "local(%s) checkout got %d %s, want 200", localDev, wLocalOK.Code, wLocalOK.Body.String())
		var localRes hub.VaultCheckoutResult
		tbMustf(t, json.Unmarshal(wLocalOK.Body.Bytes(), &localRes), "decode local checkout: %v")
		tbFailIf(t, localRes.NodeID != "local" || len(localRes.Files) == 0, "local(%s) expected local checkout, got %+v", localDev, localRes)
		h.RevokeScopedToken(cuLocalTok)
	}
}

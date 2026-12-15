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
func TestVaultHTTPPrincipalsAutoCheckoutAndPeerSync(t *testing.T) {
	t.Parallel()
	h1, _, mux1, _ := newVaultTestServer(t)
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
	srv1 := httptest.NewServer(mux1)
	defer srv1.Close()
	tbFailNowIf(t, !s2.syncPeerVault(t.Context(), srv1.Client(), srv1.URL, "admin-tok", "both"), "expected syncPeerVault to succeed")
	svc2, _ := h2.EnsureVault()
	rev2, err := svc2.RevealItem(created.Item.ID)
	tbFailIf(t, err != nil || rev2.Secret.Password != "gh_password_top_secret", "expected peer 2 to auto-decrypt synced item via PQC Hybrid KEM grant, got err=%v rev=%+v", err, rev2)
}

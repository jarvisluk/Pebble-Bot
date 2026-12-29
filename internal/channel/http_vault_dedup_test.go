package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/vault"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func doVaultDedupReq(mux http.Handler, method, path, tok, body string) *httptest.ResponseRecorder {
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
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func TestVaultDedupHTTPFlowScanPreviewMergeIgnoresAndPeerSync(t *testing.T) {
	t.Parallel()
	h1, s1, mux1, _ := newVaultTestServer(t)
	h2, _, mux2, _ := newVaultTestServer(t)
	pairVaultTestPeers(t, h1, h2)

	svc1, err := h1.EnsureVault()
	if err != nil {
		t.Fatalf("EnsureVault h1: %v", err)
	}

	// 1. Auth boundary: scoped bot token and external agent token are rejected (403).
	botTok := h1.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"})
	extTokBytes, err := os.ReadFile(svc1.ExternalAgentTokenPath())
	if err != nil {
		t.Fatalf("read ext token: %v", err)
	}
	extTok := strings.TrimSpace(string(extTokBytes))
	for _, restricted := range []string{botTok, extTok} {
		for _, tc := range []struct {
			method, path, body string
		}{
			{http.MethodPost, "/api/vault/dedup/scan", `{}`},
			{http.MethodPost, "/api/vault/dedup/preview", `{"mode":"safe_all"}`},
			{http.MethodPost, "/api/vault/dedup/merge", `{"mode":"safe_all"}`},
			{http.MethodGet, "/api/vault/dedup/ignores", ``},
			{http.MethodPost, "/api/vault/dedup/ignores", `{"itemIds":["a","b"]}`},
			{http.MethodDelete, "/api/vault/dedup/ignores?a=a&b=b", ``},
			{http.MethodPost, "/api/vault/items/check-duplicate", `{"kind":"website_login","url":"https://a.com","username":"u","password":"p"}`},
		} {
			w := doVaultDedupReq(mux1, tc.method, tc.path, restricted, tc.body)
			if w.Code != http.StatusForbidden {
				t.Fatalf("restricted token on %s %s = %d, want 403 (%s)", tc.method, tc.path, w.Code, w.Body.String())
			}
		}
	}

	// 2. Seed test data:
	// - Cross-node api_env with same env key on node-a vs node-b -> MUST NOT be grouped!
	// - Safe enrichable login pair (one has TOTP, one doesn't, same password) -> safeGroups!
	// - Conflict login pair (different passwords) -> conflictGroups!
	// - Extra login for manual 3-way merge & cross-kind rejection test.
	createItem := func(payload string) vault.ItemSummary {
		w := doVaultDedupReq(mux1, http.MethodPost, "/api/vault/items", "admin-tok", payload)
		if w.Code != http.StatusCreated {
			t.Fatalf("create item failed: %d %s", w.Code, w.Body.String())
		}
		var out struct {
			Item vault.ItemSummary `json:"item"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode created item: %v", err)
		}
		return out.Item
	}

	envNodeA := createItem(`{"kind":"system_key","subkind":"api_env","title":"Key A","targetNodeId":"node-a","env":{"SHARED_TOKEN":"val-1"}}`)
	_ = createItem(`{"kind":"system_key","subkind":"api_env","title":"Key B","targetNodeId":"node-b","env":{"SHARED_TOKEN":"val-1"}}`)

	safe1 := createItem(`{"kind":"website_login","title":"Acme","url":"https://acme.com/login","username":"alice","password":"same-password","note":"primary account note","customFields":{"Region":"us-east"}}`)
	safe2 := createItem(`{"kind":"website_login","title":"Acme Copy","url":"https://www.acme.com","username":"alice","password":"same-password","totpSecret":"JBSWY3DPEHPK3PXP"}`)

	conf1 := createItem(`{"kind":"website_login","title":"Bank Old","url":"https://bank.example.com","username":"bob","password":"old-secret-password"}`)
	conf2 := createItem(`{"kind":"website_login","title":"Bank New","url":"https://bank.example.com/login","username":"bob","password":"new-secret-password"}`)

	// 3. Scan: verify cross-node env NOT grouped, 1 safe group, 1 conflict group, secrets masked!
	wScan := doVaultDedupReq(mux1, http.MethodPost, "/api/vault/dedup/scan", "admin-tok", `{}`)
	if wScan.Code != http.StatusOK {
		t.Fatalf("scan failed: %d %s", wScan.Code, wScan.Body.String())
	}
	if strings.Contains(wScan.Body.String(), "old-secret-password") || strings.Contains(wScan.Body.String(), "new-secret-password") {
		t.Fatalf("scan leaked plaintext secret passwords: %s", wScan.Body.String())
	}
	var scanResp hub.VaultDedupScanResponse
	if err := json.Unmarshal(wScan.Body.Bytes(), &scanResp); err != nil {
		t.Fatalf("decode scan: %v", err)
	}
	if scanResp.Summary.SafeGroups != 1 || scanResp.Summary.ConflictGroups != 1 || scanResp.Summary.TotalGroups != 2 {
		t.Fatalf("unexpected scan summary (cross-node env must not group): %+v", scanResp.Summary)
	}
	if scanResp.SafeGroups[0].Tier != "safe_enrichable" {
		t.Fatalf("expected safe_enrichable tier, got %q", scanResp.SafeGroups[0].Tier)
	}

	// 4. Preview safe_all & execute one-click safe_all merge!
	wPrevSafe := doVaultDedupReq(mux1, http.MethodPost, "/api/vault/dedup/preview", "admin-tok", `{"mode":"safe_all"}`)
	if wPrevSafe.Code != http.StatusOK {
		t.Fatalf("preview safe_all failed: %d %s", wPrevSafe.Code, wPrevSafe.Body.String())
	}
	wMergeSafe := doVaultDedupReq(mux1, http.MethodPost, "/api/vault/dedup/merge", "admin-tok", `{"mode":"safe_all"}`)
	if wMergeSafe.Code != http.StatusOK {
		t.Fatalf("merge safe_all failed: %d %s", wMergeSafe.Code, wMergeSafe.Body.String())
	}
	var safeMergeResp hub.VaultDedupMergeResponse
	if err := json.Unmarshal(wMergeSafe.Body.Bytes(), &safeMergeResp); err != nil {
		t.Fatalf("decode safe_all merge: %v", err)
	}
	if safeMergeResp.MergedGroups != 1 || safeMergeResp.EliminatedItems != 1 || len(safeMergeResp.Winners) != 1 || !safeMergeResp.Winners[0].HasTOTP {
		t.Fatalf("expected safe_all merge to preserve TOTP enrichment, got %+v", safeMergeResp)
	}
	_ = safe1
	_ = safe2

	// 5. Conflict group:
	// - Preview with revealSecrets=true reveals passwords for owner.
	wPrevConf := doVaultDedupReq(mux1, http.MethodPost, "/api/vault/dedup/preview", "admin-tok",
		`{"mode":"manual","keepId":"`+conf1.ID+`","mergeIds":["`+conf2.ID+`"],"revealSecrets":true}`)
	if wPrevConf.Code != http.StatusOK || !strings.Contains(wPrevConf.Body.String(), "new-secret-password") {
		t.Fatalf("preview revealSecrets failed: %d %s", wPrevConf.Code, wPrevConf.Body.String())
	}
	// - Merge without fieldChoices -> 409 vault_unresolved_conflict.
	wUnres := doVaultDedupReq(mux1, http.MethodPost, "/api/vault/dedup/merge", "admin-tok",
		`{"mode":"manual","keepId":"`+conf1.ID+`","mergeIds":["`+conf2.ID+`"]}`)
	if wUnres.Code != http.StatusConflict || !strings.Contains(wUnres.Body.String(), "vault_unresolved_conflict") {
		t.Fatalf("expected 409 vault_unresolved_conflict, got %d %s", wUnres.Code, wUnres.Body.String())
	}
	// - Ignore conflict group -> disappears from scan; unignore -> reappears!
	wIgn := doVaultDedupReq(mux1, http.MethodPost, "/api/vault/dedup/ignores", "admin-tok",
		`{"itemIds":["`+conf1.ID+`","`+conf2.ID+`"]}`)
	if wIgn.Code != http.StatusOK {
		t.Fatalf("ignore failed: %d %s", wIgn.Code, wIgn.Body.String())
	}
	wScanAfterIgn := doVaultDedupReq(mux1, http.MethodPost, "/api/vault/dedup/scan", "admin-tok", `{}`)
	var scanAfterIgn hub.VaultDedupScanResponse
	_ = json.Unmarshal(wScanAfterIgn.Body.Bytes(), &scanAfterIgn)
	if scanAfterIgn.Summary.ConflictGroups != 0 || scanAfterIgn.Summary.IgnoredCount != 1 {
		t.Fatalf("expected ignored conflict group hidden, got %+v", scanAfterIgn.Summary)
	}

	// Sync to peer h2 BEFORE unignoring so we verify E2EE sync of merged tombstones AND ignores!
	ts2 := httptest.NewServer(mux2)
	defer ts2.Close()
	if ok := s1.syncPeerVault(context.Background(), ts2.Client(), ts2.URL, "admin-tok", "both", "peer-2"); !ok {
		t.Fatalf("syncPeerVault h1 -> h2 failed")
	}
	wScanPeer2 := doVaultDedupReq(mux2, http.MethodPost, "/api/vault/dedup/scan", "admin-tok", `{}`)
	var scanPeer2 hub.VaultDedupScanResponse
	_ = json.Unmarshal(wScanPeer2.Body.Bytes(), &scanPeer2)
	if scanPeer2.Summary.SafeGroups != 0 || scanPeer2.Summary.ConflictGroups != 0 || scanPeer2.Summary.IgnoredCount != 1 {
		t.Fatalf("expected peer2 to inherit merged tombstone (0 safe) and ignore rule (1 ignored), got %+v", scanPeer2.Summary)
	}

	// Unignore on h1 -> conflict group reappears -> merge with fieldChoices choosing conf2's password!
	wUnign := doVaultDedupReq(mux1, http.MethodDelete, "/api/vault/dedup/ignores?a="+conf1.ID+"&b="+conf2.ID, "admin-tok", ``)
	if wUnign.Code != http.StatusOK {
		t.Fatalf("unignore failed: %d %s", wUnign.Code, wUnign.Body.String())
	}
	wMergeConf := doVaultDedupReq(mux1, http.MethodPost, "/api/vault/dedup/merge", "admin-tok",
		`{"mode":"manual","keepId":"`+conf1.ID+`","mergeIds":["`+conf2.ID+`"],"fieldChoices":{"password":"`+conf2.ID+`"}}`)
	if wMergeConf.Code != http.StatusOK {
		t.Fatalf("conflict merge with fieldChoices failed: %d %s", wMergeConf.Code, wMergeConf.Body.String())
	}
	revConf, err := svc1.RevealItem(conf1.ID)
	if err != nil || revConf.Secret.Password != "new-secret-password" {
		t.Fatalf("expected chosen password from conf2 on conf1, got err=%v pw=%q", err, revConf.Secret.Password)
	}

	// 6. Manual 3-way merge of same-kind items & cross-kind rejection.
	m1 := createItem(`{"kind":"website_login","title":"One","url":"https://one.example.com","username":"u","password":"pw","tags":["t1"]}`)
	m2 := createItem(`{"kind":"website_login","title":"Two","url":"https://two.example.com","username":"u","password":"pw","tags":["t2"]}`)
	m3 := createItem(`{"kind":"website_login","title":"Three","url":"https://three.example.com","username":"u","password":"pw","tags":["t3"]}`)
	wCross := doVaultDedupReq(mux1, http.MethodPost, "/api/vault/dedup/merge", "admin-tok",
		`{"mode":"manual","itemIds":["`+m1.ID+`","`+envNodeA.ID+`"]}`)
	if wCross.Code != http.StatusBadRequest || !strings.Contains(wCross.Body.String(), "vault_cross_kind_merge") {
		t.Fatalf("expected 400 vault_cross_kind_merge, got %d %s", wCross.Code, wCross.Body.String())
	}
	wManual3 := doVaultDedupReq(mux1, http.MethodPost, "/api/vault/dedup/merge", "admin-tok",
		`{"mode":"manual","keepId":"`+m1.ID+`","mergeIds":["`+m2.ID+`","`+m3.ID+`"]}`)
	if wManual3.Code != http.StatusOK {
		t.Fatalf("manual 3-way merge failed: %d %s", wManual3.Code, wManual3.Body.String())
	}
	revM1, err := svc1.RevealItem(m1.ID)
	if err != nil || len(revM1.Item.Tags) != 3 {
		t.Fatalf("expected 3 merged tags on m1, got err=%v tags=%v", err, revM1.Item.Tags)
	}
}

func TestVaultPreWriteCheckAndSecretRespondDuplicateInterception(t *testing.T) {
	t.Parallel()
	h, _, mux, _ := newVaultTestServer(t)
	svc, err := h.EnsureVault()
	if err != nil {
		t.Fatalf("EnsureVault: %v", err)
	}

	// Seed an existing website_login item with a tag so we verify lossless overwrite/merge.
	existingPw := "initial-password-1"
	autoFalse := false // disable autoApprove so request_secret prompts the interactive card
	existing, err := svc.UpsertItem(vault.UpsertInput{
		Kind:        vault.KindWebsiteLogin,
		Title:       "GitHub Account",
		URL:         "https://github.com/login",
		Username:    "alice",
		Password:    &existingPw,
		Tags:        []string{"work"},
		AutoApprove: &autoFalse,
	})
	if err != nil {
		t.Fatalf("seed existing: %v", err)
	}

	// 1. Pre-write check endpoint detects conflict.
	wChk := doVaultDedupReq(mux, http.MethodPost, "/api/vault/items/check-duplicate", "admin-tok",
		`{"kind":"website_login","title":"GitHub","url":"https://www.github.com/signin","username":"alice","password":"new-password-2"}`)
	if wChk.Code != http.StatusOK {
		t.Fatalf("check-duplicate failed: %d %s", wChk.Code, wChk.Body.String())
	}
	var chkRes vault.PreWriteCheckResult
	if err := json.Unmarshal(wChk.Body.Bytes(), &chkRes); err != nil {
		t.Fatalf("decode check-duplicate: %v", err)
	}
	if !chkRes.HasDuplicate || chkRes.MatchStatus != vault.MatchStatusConflict || len(chkRes.Candidates) != 1 || chkRes.Candidates[0].Existing.ID != existing.ID {
		t.Fatalf("unexpected check-duplicate result: %+v", chkRes)
	}

	// 2. POST /api/vault/items with checkDuplicate=true returns 409 vault_duplicate_detected.
	wCreateDup := doVaultDedupReq(mux, http.MethodPost, "/api/vault/items", "admin-tok",
		`{"kind":"website_login","title":"GitHub","url":"https://github.com","username":"alice","password":"new-password-2","checkDuplicate":true}`)
	if wCreateDup.Code != http.StatusConflict || !strings.Contains(wCreateDup.Body.String(), "vault_duplicate_detected") {
		t.Fatalf("expected 409 vault_duplicate_detected on create, got %d %s", wCreateDup.Code, wCreateDup.Body.String())
	}

	// 3. POST /api/vault/items with dedupMode=merge_enrich enriches missing TOTP while preserving initial password.
	wEnrich := doVaultDedupReq(mux, http.MethodPost, "/api/vault/items", "admin-tok",
		`{"kind":"website_login","title":"GitHub","url":"https://github.com","username":"alice","password":"ignored-conflict-pw","totpSecret":"JBSWY3DPEHPK3PXP","dedupMode":"merge_enrich","dedupTargetId":"`+existing.ID+`"}`)
	if wEnrich.Code != http.StatusOK {
		t.Fatalf("merge_enrich create failed: %d %s", wEnrich.Code, wEnrich.Body.String())
	}
	revAfterEnrich, err := svc.RevealItem(existing.ID)
	if err != nil || revAfterEnrich.Secret.Password != existingPw || !revAfterEnrich.Item.HasTOTP {
		t.Fatalf("expected merge_enrich to keep existing password and add TOTP, got err=%v pw=%q hasTotp=%v", err, revAfterEnrich.Secret.Password, revAfterEnrich.Item.HasTOTP)
	}

	// Helper to spawn an async website_login request_secret card and return its secretId.
	spawnLoginCard := func(label string) string {
		t.Helper()
		trueVal, falseVal := true, false
		res, sErr := h.RequestSecret(context.Background(), "ops", hub.SecretRequestParams{
			Label:  label,
			Preset: hub.SecretPresetWebsiteLogin,
			URL:    "https://github.com/login",
			Fields: []hub.SecretFieldInput{
				{Name: "username", Label: "Username", Kind: "username", Secret: &falseVal, Required: &trueVal},
				{Name: "password", Label: "Password", Kind: "password", Secret: &trueVal, Required: &trueVal},
			},
			Async: true,
		})
		if sErr != nil || res.SecretID == "" {
			t.Fatalf("RequestSecret(%s) failed: err=%v res=%+v", label, sErr, res)
		}
		return res.SecretID
	}

	// 4. request_secret: identical submission silently reuses existing item (0 extra items!).
	secIdent := spawnLoginCard("GitHub Identical")
	wIdent := doVaultDedupReq(mux, http.MethodPost, "/api/secrets/"+secIdent+"/respond", "admin-tok",
		`{"action":"submit","values":{"username":"alice","password":"`+existingPw+`"},"saveToVault":true}`)
	if wIdent.Code != http.StatusOK {
		t.Fatalf("identical secret respond failed: %d %s", wIdent.Code, wIdent.Body.String())
	}
	itemsAfterIdent, _ := svc.ListItems(vault.KindWebsiteLogin, "", "")
	if len(itemsAfterIdent) != 1 {
		t.Fatalf("expected identical secret submission to reuse without duplicate, got %d items", len(itemsAfterIdent))
	}

	// 5. request_secret: conflicting submission without vaultConflictAction -> 409 vault_duplicate_detected
	//    AND pending secret remains alive!
	secConf := spawnLoginCard("GitHub Conflict")
	wConf409 := doVaultDedupReq(mux, http.MethodPost, "/api/secrets/"+secConf+"/respond", "admin-tok",
		`{"action":"submit","values":{"username":"alice","password":"rotated-password-99"},"saveToVault":true}`)
	if wConf409.Code != http.StatusConflict || !strings.Contains(wConf409.Body.String(), "vault_duplicate_detected") {
		t.Fatalf("expected 409 vault_duplicate_detected on conflicting secret submit, got %d %s", wConf409.Code, wConf409.Body.String())
	}
	// Pending secret must STILL be pending.
	stillPending := false
	for _, p := range h.ListSecrets("ops") {
		if p.ID == secConf {
			stillPending = true
			break
		}
	}
	if !stillPending {
		t.Fatalf("expected pending secret %s to remain pending after 409 conflict", secConf)
	}

	// Resubmit with vaultConflictAction=overwrite -> updates existing item password, keeps tag "work", resolves pending secret!
	wOverwrite := doVaultDedupReq(mux, http.MethodPost, "/api/secrets/"+secConf+"/respond", "admin-tok",
		`{"action":"submit","values":{"username":"alice","password":"rotated-password-99"},"saveToVault":true,"vaultConflictAction":"overwrite","vaultConflictTargetId":"`+existing.ID+`"}`)
	if wOverwrite.Code != http.StatusOK {
		t.Fatalf("resubmit with overwrite failed: %d %s", wOverwrite.Code, wOverwrite.Body.String())
	}
	revOverwritten, err := svc.RevealItem(existing.ID)
	if err != nil || revOverwritten.Secret.Password != "rotated-password-99" || !revOverwritten.Item.HasTOTP {
		t.Fatalf("expected overwrite to update password while preserving TOTP, got err=%v pw=%q hasTotp=%v", err, revOverwritten.Secret.Password, revOverwritten.Item.HasTOTP)
	}

	// 6. request_secret: resubmit with vaultConflictAction=merge_enrich -> enriches missing custom field while keeping current password!
	trueVal2, falseVal2 := true, false
	enrichCardRes, err := h.RequestSecret(context.Background(), "ops", hub.SecretRequestParams{
		Label:  "GitHub Enrich",
		Preset: hub.SecretPresetWebsiteLogin,
		URL:    "https://github.com/login",
		Fields: []hub.SecretFieldInput{
			{Name: "username", Label: "Username", Kind: "username", Secret: &falseVal2, Required: &trueVal2},
			{Name: "password", Label: "Password", Kind: "password", Secret: &trueVal2, Required: &trueVal2},
			{Name: "org", Label: "Organization", Kind: "text", Secret: &falseVal2, Required: &falseVal2},
		},
		Async: true,
	})
	if err != nil || enrichCardRes.SecretID == "" {
		t.Fatalf("RequestSecret enrich card: err=%v res=%+v", err, enrichCardRes)
	}
	wEnrichSecret := doVaultDedupReq(mux, http.MethodPost, "/api/secrets/"+enrichCardRes.SecretID+"/respond", "admin-tok",
		`{"action":"submit","values":{"username":"alice","password":"should-not-overwrite-pw","org":"pebble-labs"},"saveToVault":true,"vaultConflictAction":"merge_enrich","vaultConflictTargetId":"`+existing.ID+`"}`)
	if wEnrichSecret.Code != http.StatusOK {
		t.Fatalf("resubmit with merge_enrich failed: %d %s", wEnrichSecret.Code, wEnrichSecret.Body.String())
	}
	revAfterSecretEnrich, err := svc.RevealItem(existing.ID)
	if err != nil || revAfterSecretEnrich.Secret.Password != "rotated-password-99" || revAfterSecretEnrich.Secret.CustomFields["org"] != "pebble-labs" {
		t.Fatalf("expected merge_enrich to preserve password and enrich custom field, got err=%v pw=%q cf=%v", err, revAfterSecretEnrich.Secret.Password, revAfterSecretEnrich.Secret.CustomFields)
	}

	// 7. request_secret: resubmit with vaultConflictAction=create_new -> creates distinct second item!
	secNew := spawnLoginCard("GitHub Separate")
	wNew := doVaultDedupReq(mux, http.MethodPost, "/api/secrets/"+secNew+"/respond", "admin-tok",
		`{"action":"submit","values":{"username":"alice","password":"separate-password-77"},"saveToVault":true,"vaultConflictAction":"create_new"}`)
	if wNew.Code != http.StatusOK {
		t.Fatalf("resubmit with create_new failed: %d %s", wNew.Code, wNew.Body.String())
	}
	itemsAfterNew, _ := svc.ListItems(vault.KindWebsiteLogin, "", "")
	if len(itemsAfterNew) != 2 {
		t.Fatalf("expected create_new to add a 2nd item, got %d items", len(itemsAfterNew))
	}
}

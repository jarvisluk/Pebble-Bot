package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func newTestVaultHTTPNode(t *testing.T, hostID, tier string) (*hub.Hub, *HTTPServer, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore(%s): %v", hostID, err)
	}
	t.Cleanup(func() { _ = store.Close() })
	meshOn := true
	cfg := &config.HubConfig{
		StateFile: filepath.Join(dir, "sessions.json"),
		Node:      &config.NodeConfig{ID: hostID, Name: hostID, PriorityTier: tier},
		Mesh:      &config.MeshConfig{Enabled: &meshOn, ListenAddr: "127.0.0.1:0"},
		HTTP:      config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	t.Cleanup(h.Close)
	srv := NewHTTPServer(h, cfg.HTTP)
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })
	return h, srv, srv.srv.Handler
}

func doVaultTestReq(t *testing.T, handler http.Handler, method, path, tok, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func syncVaultBetweenServices(t *testing.T, src, dst *vault.Service, dstPeerID string) vault.ApplySyncResult {
	t.Helper()
	pubDst := dst.Keyring().KEMPublic()
	bundle, err := src.BuildSyncBundleWithOptions(vault.SyncBundleOptions{
		RecipientPub:     &pubDst,
		RecipientPeerID:  dstPeerID,
		RecipientHasKeys: dst.Keyring().KeyIDs(),
	})
	if err != nil {
		t.Fatalf("BuildSyncBundleWithOptions: %v", err)
	}
	res, err := dst.ApplySyncBundleDetailed(bundle)
	if err != nil {
		t.Fatalf("ApplySyncBundleDetailed: %v", err)
	}
	return res
}

func seedDualVersionConflict(t *testing.T, svcA, svcB *vault.Service, title string) (string, string) {
	t.Helper()
	basePass := "initial-pass-001"
	baseNote := "base note"
	created, err := svcA.UpsertItem(vault.UpsertInput{
		Kind:     vault.KindWebsiteLogin,
		Title:    title,
		URL:      "https://example.com/login",
		Username: "alice@example.com",
		Password: &basePass,
		Note:     &baseNote,
	})
	if err != nil {
		t.Fatalf("create base item: %v", err)
	}
	// Sync base version to B so both A and B share common ancestor revision.
	syncVaultBetweenServices(t, svcA, svcB, "node-b")
	syncVaultBetweenServices(t, svcB, svcA, "node-a")

	// Concurrent offline edits on A and B.
	passA := "local-pass-AAA"
	noteA := "edited on mac mini"
	if _, err := svcA.UpsertItem(vault.UpsertInput{
		ID:       created.ID,
		Kind:     vault.KindWebsiteLogin,
		Title:    title,
		URL:      "https://example.com/login",
		Username: "alice@example.com",
		Password: &passA,
		Note:     &noteA,
	}); err != nil {
		t.Fatalf("offline edit A: %v", err)
	}
	passB := "remote-pass-BBB"
	noteB := "edited on acer"
	if _, err := svcB.UpsertItem(vault.UpsertInput{
		ID:       created.ID,
		Kind:     vault.KindWebsiteLogin,
		Title:    title,
		URL:      "https://example.com/login",
		Username: "alice@example.com",
		Password: &passB,
		Note:     &noteB,
	}); err != nil {
		t.Fatalf("offline edit B: %v", err)
	}

	res := syncVaultBetweenServices(t, svcB, svcA, "node-a")
	if res.ConflictsDetected == 0 {
		t.Fatalf("expected conflict detected on concurrent offline edits, got %+v", res)
	}
	conflicts, err := svcA.ListConflicts(false)
	if err != nil || len(conflicts) == 0 {
		t.Fatalf("ListConflicts: len=%d err=%v", len(conflicts), err)
	}
	for _, c := range conflicts {
		if c.ItemID == created.ID {
			return created.ID, c.ConflictID
		}
	}
	t.Fatalf("conflict for item %s not found in %+v", created.ID, conflicts)
	return "", ""
}

func pinMutualVaultMeshKeys(t *testing.T, a, b *hub.Hub) {
	t.Helper()
	mnA, mnB := a.MeshNode(), b.MeshNode()
	if mnA == nil || mnB == nil {
		t.Fatal("expected mesh nodes on test hubs")
	}
	if err := mnA.PinPeerPQPublicKey(mnB.PeerID(), mnB.Identity().PQPublicKey); err != nil {
		t.Fatalf("pin A->B: %v", err)
	}
	if err := mnB.PinPeerPQPublicKey(mnA.PeerID(), mnA.Identity().PQPublicKey); err != nil {
		t.Fatalf("pin B->A: %v", err)
	}
}

func TestVaultConflictsAPIListGetAndAllFourStrategies(t *testing.T) {
	t.Parallel()
	hubA, _, handlerA := newTestVaultHTTPNode(t, "mac-mini", protocol.PeerPriorityPrimary)
	hubB, _, _ := newTestVaultHTTPNode(t, "predator", protocol.PeerPriorityPrimary)
	pinMutualVaultMeshKeys(t, hubA, hubB)

	svcA, err := hubA.EnsureVault()
	if err != nil {
		t.Fatalf("svcA: %v", err)
	}
	svcB, err := hubB.EnsureVault()
	if err != nil {
		t.Fatalf("svcB: %v", err)
	}

	// 1. Seed conflict 1 and verify list, get, masking vs reveal, and scoped token denial.
	item1, conflict1 := seedDualVersionConflict(t, svcA, svcB, "GitHub Account")

	// Scoped bot token must get 403 on conflict endpoints.
	botTok := hubA.GetOrIssueBotToken("forge")
	if w := doVaultTestReq(t, handlerA, http.MethodGet, "/api/vault/conflicts", botTok, ""); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for bot token on GET /api/vault/conflicts, got %d", w.Code)
	}

	// Masked list (reveal=0) must NOT leak plaintext passwords.
	wList := doVaultTestReq(t, handlerA, http.MethodGet, "/api/vault/conflicts", "admin-tok", "")
	if wList.Code != http.StatusOK {
		t.Fatalf("GET /api/vault/conflicts = %d: %s", wList.Code, wList.Body.String())
	}
	if strings.Contains(wList.Body.String(), "local-pass-AAA") || strings.Contains(wList.Body.String(), "remote-pass-BBB") {
		t.Fatalf("masked conflict list leaked plaintext password: %s", wList.Body.String())
	}
	var listResp struct {
		Conflicts            []vault.SyncConflict `json:"conflicts"`
		PendingConflictCount int                  `json:"pendingConflictCount"`
	}
	if err := json.Unmarshal(wList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if listResp.PendingConflictCount != 1 || len(listResp.Conflicts) != 1 {
		t.Fatalf("expected 1 conflict, got %+v", listResp)
	}

	// Status endpoint must reflect pendingConflictCount == 1.
	wStatus := doVaultTestReq(t, handlerA, http.MethodGet, "/api/vault/status", "admin-tok", "")
	var st vault.VaultStatus
	if err := json.Unmarshal(wStatus.Body.Bytes(), &st); err != nil || st.PendingConflictCount != 1 {
		t.Fatalf("expected status pendingConflictCount=1, got %+v err=%v", st, err)
	}

	// Revealed GET /api/vault/conflicts/{id}?reveal=1 exposes both versions for owner.
	wGet := doVaultTestReq(t, handlerA, http.MethodGet, "/api/vault/conflicts/"+conflict1+"?reveal=1", "admin-tok", "")
	if wGet.Code != http.StatusOK {
		t.Fatalf("GET /api/vault/conflicts/{id}?reveal=1 = %d: %s", wGet.Code, wGet.Body.String())
	}
	if !strings.Contains(wGet.Body.String(), "local-pass-AAA") || !strings.Contains(wGet.Body.String(), "remote-pass-BBB") {
		t.Fatalf("revealed conflict missing local/remote passwords: %s", wGet.Body.String())
	}

	// Strategy 1: keep_local
	wRes1 := doVaultTestReq(t, handlerA, http.MethodPost, "/api/vault/conflicts/"+conflict1+"/resolve", "admin-tok", `{"strategy":"keep_local"}`)
	if wRes1.Code != http.StatusOK {
		t.Fatalf("resolve keep_local = %d: %s", wRes1.Code, wRes1.Body.String())
	}
	rev1, err := svcA.RevealItem(item1)
	if err != nil || rev1.Secret.Password != "local-pass-AAA" {
		t.Fatalf("after keep_local expected local-pass-AAA, got %+v err=%v", rev1.Secret.Password, err)
	}

	// Strategy 2: keep_remote
	item2, conflict2 := seedDualVersionConflict(t, svcA, svcB, "Stripe Dashboard")
	wRes2 := doVaultTestReq(t, handlerA, http.MethodPost, "/api/vault/conflicts/"+conflict2+"/resolve", "admin-tok", `{"strategy":"keep_remote"}`)
	if wRes2.Code != http.StatusOK {
		t.Fatalf("resolve keep_remote = %d: %s", wRes2.Code, wRes2.Body.String())
	}
	rev2, err := svcA.RevealItem(item2)
	if err != nil || rev2.Secret.Password != "remote-pass-BBB" {
		t.Fatalf("after keep_remote expected remote-pass-BBB, got %+v err=%v", rev2.Secret.Password, err)
	}

	// Strategy 3: merge_fields (pick local password + remote note)
	item3, conflict3 := seedDualVersionConflict(t, svcA, svcB, "Cloudflare Console")
	wRes3 := doVaultTestReq(t, handlerA, http.MethodPost, "/api/vault/conflicts/"+conflict3+"/resolve", "admin-tok",
		`{"strategy":"merge_fields","fieldSelections":{"password":"local","note":"remote"}}`)
	if wRes3.Code != http.StatusOK {
		t.Fatalf("resolve merge_fields = %d: %s", wRes3.Code, wRes3.Body.String())
	}
	rev3, err := svcA.RevealItem(item3)
	if err != nil || rev3.Secret.Password != "local-pass-AAA" || rev3.Secret.Note != "edited on acer" {
		t.Fatalf("after merge_fields expected local pass + remote note, got pass=%q note=%q err=%v", rev3.Secret.Password, rev3.Secret.Note, err)
	}

	// Strategy 4: save_as_copy
	item4, conflict4 := seedDualVersionConflict(t, svcA, svcB, "AWS Console")
	wRes4 := doVaultTestReq(t, handlerA, http.MethodPost, "/api/vault/conflicts/"+conflict4+"/resolve", "admin-tok",
		`{"strategy":"save_as_copy","copyTitle":"AWS Console (Remote Copy)"}`)
	if wRes4.Code != http.StatusOK {
		t.Fatalf("resolve save_as_copy = %d: %s", wRes4.Code, wRes4.Body.String())
	}
	var res4 struct {
		OK                   bool                        `json:"ok"`
		Result               vault.ResolveConflictResult `json:"result"`
		PendingConflictCount int                         `json:"pendingConflictCount"`
	}
	if err := json.Unmarshal(wRes4.Body.Bytes(), &res4); err != nil {
		t.Fatalf("unmarshal save_as_copy: %v", err)
	}
	if !res4.OK || res4.PendingConflictCount != 0 || res4.Result.CopyItem == nil {
		t.Fatalf("expected copy item and 0 pending conflicts, got %+v", res4)
	}
	if _, err := svcA.RevealItem(item4); err != nil {
		t.Fatalf("original item4 missing after save_as_copy: %v", err)
	}
	if _, err := svcA.RevealItem(res4.Result.CopyItem.ID); err != nil {
		t.Fatalf("copy item missing after save_as_copy: %v", err)
	}
}

// TestVaultSyncHeterogeneousOldVsNewMultiRoundConvergence enforces the
// multi-round heterogeneous (new node vs legacy node) convergence invariant:
// from round 2 onward, repeated pulls and repeated merges MUST drop to zero.
func TestVaultSyncHeterogeneousOldVsNewMultiRoundConvergence(t *testing.T) {
	t.Parallel()
	hubNew, _, handlerNew := newTestVaultHTTPNode(t, "new-primary", protocol.PeerPriorityPrimary)
	hubLegacy, _, _ := newTestVaultHTTPNode(t, "legacy-laptop", protocol.PeerPriorityStandard)
	pinMutualVaultMeshKeys(t, hubNew, hubLegacy)

	svcNew, err := hubNew.EnsureVault()
	if err != nil {
		t.Fatalf("svcNew: %v", err)
	}
	svcLegacy, err := hubLegacy.EnsureVault()
	if err != nil {
		t.Fatalf("svcLegacy: %v", err)
	}

	// Seed a regular login item AND an internal APNs credential on the new primary node.
	pw := "sync-pass-1"
	if _, err := svcNew.UpsertItem(vault.UpsertInput{
		Kind:     vault.KindWebsiteLogin,
		Title:    "Linear Workspace",
		URL:      "https://linear.app",
		Username: "dev@example.com",
		Password: &pw,
	}); err != nil {
		t.Fatalf("seed new item: %v", err)
	}
	autoFalse := false
	if _, err := svcNew.UpsertItem(vault.UpsertInput{
		ID:          hub.VaultAPNsCredentialsItemID,
		Kind:        vault.KindSystemKey,
		Subkind:     vault.SubkindAPIEnv,
		Title:       "Pebble APNs Push Credentials",
		AutoApprove: &autoFalse,
		Tags:        []string{vault.TagSystemManaged, hub.VaultTagAPNsCredentials},
		Env:         map[string]string{"APNS_KEY_ID": "KEY999"},
	}); err != nil {
		t.Fatalf("seed apns item: %v", err)
	}
	// Seed a regular login item on the legacy node.
	pwLegacy := "legacy-pass-2"
	if _, err := svcLegacy.UpsertItem(vault.UpsertInput{
		Kind:     vault.KindWebsiteLogin,
		Title:    "Legacy Service",
		URL:      "https://legacy.example.com",
		Username: "ops@example.com",
		Password: &pwLegacy,
	}); err != nil {
		t.Fatalf("seed legacy item: %v", err)
	}

	// Run 4 consecutive sync rounds where legacy node sends old-format POST /api/sync/vault
	// (no WantAuthorPeers, no AuthorCredentials) and tracks its pull/push cursors.
	var legacyPullCursor, legacyPushCursor string
	for round := 1; round <= 4; round++ {
		outBundle, err := svcLegacy.BuildSyncBundle(legacyPushCursor, nil, "", nil)
		if err != nil {
			t.Fatalf("round %d legacy BuildSyncBundle: %v", round, err)
		}
		// Strip modern fields to emulate an older node binary.
		outBundle.AuthorCredentials = nil
		outBundle.WantAuthorPeers = nil
		outBundle.RecordVersions = nil
		outBundle.After = legacyPullCursor

		rawBody, err := json.Marshal(outBundle)
		if err != nil {
			t.Fatalf("round %d marshal: %v", round, err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/sync/vault", bytes.NewReader(rawBody))
		req.Header.Set("Authorization", "Bearer admin-tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handlerNew.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("round %d POST /api/sync/vault = %d: %s", round, rec.Code, rec.Body.String())
		}
		var reply syncVaultPostReply
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("round %d unmarshal reply: %v", round, err)
		}

		// Update legacy push cursor from what was sent.
		if nextPush := maxVaultRecordUpdatedAt(outBundle.Records, legacyPushCursor); nextPush > legacyPushCursor {
			legacyPushCursor = nextPush
		}

		var legacyImportedKeys, legacyMerged int
		var replyRecords int
		if reply.Bundle != nil {
			replyRecords = len(reply.Bundle.Records)
			// Verify APNs credential NEVER leaked to legacy/standard node!
			for _, r := range reply.Bundle.Records {
				if hub.IsAPNsVaultRecord(r) {
					t.Fatalf("round %d: APNs credential leaked to legacy standard node!", round)
				}
			}
			if len(reply.Bundle.Records) > 0 || len(reply.Bundle.Grants) > 0 {
				legacyImportedKeys, legacyMerged, err = svcLegacy.ApplySyncBundle(*reply.Bundle)
				if err != nil {
					t.Fatalf("round %d legacy ApplySyncBundle: %v", round, err)
				}
				if nextPull := maxVaultRecordUpdatedAt(reply.Bundle.Records, legacyPullCursor); nextPull > legacyPullCursor {
					legacyPullCursor = nextPull
				}
			}
		}

		if round == 1 {
			if reply.MergedItems == 0 && legacyMerged == 0 {
				t.Fatalf("round 1 expected initial convergence merges, got newMerged=%d legacyMerged=%d", reply.MergedItems, legacyMerged)
			}
		} else {
			// Hard invariant: from round 2 onward, zero repeated pulls and zero repeated merges!
			if reply.ImportedKeys != 0 || reply.MergedItems != 0 || replyRecords != 0 || legacyImportedKeys != 0 || legacyMerged != 0 {
				t.Fatalf("round %d did not converge to zero traffic: new(keys=%d,merged=%d) replyRecords=%d legacy(keys=%d,merged=%d)",
					round, reply.ImportedKeys, reply.MergedItems, replyRecords, legacyImportedKeys, legacyMerged)
			}
		}
	}

	// Verify both nodes hold both user items (and APNs remains strictly hidden from HTTP items list).
	wItems := doVaultTestReq(t, handlerNew, http.MethodGet, "/api/vault/items", "admin-tok", "")
	if wItems.Code != http.StatusOK {
		t.Fatalf("GET /api/vault/items = %d", wItems.Code)
	}
	if strings.Contains(wItems.Body.String(), hub.VaultAPNsCredentialsItemID) {
		t.Fatalf("GET /api/vault/items exposed system APNs credential item: %s", wItems.Body.String())
	}
	if wRevAPNs := doVaultTestReq(t, handlerNew, http.MethodPost, "/api/vault/items/"+hub.VaultAPNsCredentialsItemID+"/reveal", "admin-tok", `{}`); wRevAPNs.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when revealing APNs system item over HTTP, got %d", wRevAPNs.Code)
	}
}

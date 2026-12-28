package channel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bot-hub/internal/config"
	"bot-hub/internal/hub"
)

func TestLegacyClusterMeshIDAutoConvergesToExplicitPeer(t *testing.T) {
	t.Parallel()
	srvMini, hubMini := newMeshOnboardingTestServer(t, "tok-mini")
	srvMBP, hubMBP := newMeshOnboardingTestServer(t, "tok-mbp")
	srvPred, hubPred := newMeshOnboardingTestServer(t, "tok-pred")

	// Mac Mini has an explicit genesis meshId configured in bots.json.
	const explicitID = "f3bb99851e18"
	if _, err := hubMini.SetGenesisMeshID(explicitID); err != nil {
		t.Fatalf("SetGenesisMeshID(mini): %v", err)
	}

	// MBP and Predator simulate legacy nodes: cfg.Mesh.MeshID == "" and only
	// lazily self-derived meta.mesh_id populated.
	for _, h := range []*hub.Hub{hubMBP, hubPred} {
		if h.Config().Mesh != nil {
			h.Config().Mesh.MeshID = ""
		}
		_ = h.Store().SetMeta(hub.GenesisMeshIDMetaKey, "")
		_ = h.Store().SetMeta(hub.GenesisMeshIDAutoConvergedMetaKey, "")
		derived := h.GenesisMeshID()
		if derived == "" || derived == explicitID {
			t.Fatalf("expected distinct legacy self-derived meshId, got %q", derived)
		}
	}

	// Export Mac Mini's portable bundle and apply to MBP and Predator.
	miniBundle := hubMini.ExportPortableBundle("mac-mini")
	if miniBundle.MeshIdentity == nil || miniBundle.MeshIdentity.MeshID != explicitID || !miniBundle.MeshIdentity.Explicit {
		t.Fatalf("expected explicit MeshIdentity in Mac Mini bundle, got %+v", miniBundle.MeshIdentity)
	}

	if _, _, _, _, err := hubMBP.ApplyPortableBundle(miniBundle); err != nil {
		t.Fatalf("ApplyPortableBundle(mini -> mbp) err=%v", err)
	}
	if _, _, _, _, err := hubPred.ApplyPortableBundle(miniBundle); err != nil {
		t.Fatalf("ApplyPortableBundle(mini -> pred) err=%v", err)
	}

	if got := srvMini.meshFingerprint(); got != explicitID {
		t.Fatalf("mini meshId = %q, want %q", got, explicitID)
	}
	if got := srvMBP.meshFingerprint(); got != explicitID {
		t.Fatalf("mbp meshId = %q, want %q", got, explicitID)
	}
	if got := srvPred.meshFingerprint(); got != explicitID {
		t.Fatalf("pred meshId = %q, want %q", got, explicitID)
	}
	if got := hubMBP.Store().GetMeta(hub.GenesisMeshIDMetaKey); got != explicitID {
		t.Fatalf("mbp meta.mesh_id = %q, want %q", got, explicitID)
	}
	if got := hubPred.Config().Mesh.EffectiveMeshID(); got != explicitID {
		t.Fatalf("pred cfg.Mesh.MeshID = %q, want %q", got, explicitID)
	}
}

func TestLegacyClusterMeshIDConvergesDeterministicallyWhenAllNonExplicit(t *testing.T) {
	_, hubA := newMeshOnboardingTestServer(t, "tok-a")
	_, hubB := newMeshOnboardingTestServer(t, "tok-b")
	_, hubC := newMeshOnboardingTestServer(t, "tok-c")

	for _, h := range []*hub.Hub{hubA, hubB, hubC} {
		if h.Config().Mesh != nil {
			h.Config().Mesh.MeshID = ""
		}
		_ = h.Store().SetMeta(hub.GenesisMeshIDMetaKey, "")
		_ = h.Store().SetMeta(hub.GenesisMeshIDAutoConvergedMetaKey, "")
	}
	idA := hubA.GenesisMeshID()
	idB := hubB.GenesisMeshID()
	idC := hubC.GenesisMeshID()

	wantMin := idA
	if idB < wantMin {
		wantMin = idB
	}
	if idC < wantMin {
		wantMin = idC
	}

	// Sync in arbitrary pairwise order across 2 hops; all 3 must converge to min.
	_, _, _, _, _ = hubB.ApplyPortableBundle(hubA.ExportPortableBundle("a"))
	_, _, _, _, _ = hubC.ApplyPortableBundle(hubB.ExportPortableBundle("b"))
	_, _, _, _, _ = hubA.ApplyPortableBundle(hubC.ExportPortableBundle("c"))
	_, _, _, _, _ = hubB.ApplyPortableBundle(hubA.ExportPortableBundle("a"))

	if hubA.GenesisMeshID() != wantMin || hubB.GenesisMeshID() != wantMin || hubC.GenesisMeshID() != wantMin {
		t.Fatalf("expected all 3 legacy nodes to converge to %q, got A=%q B=%q C=%q",
			wantMin, hubA.GenesisMeshID(), hubB.GenesisMeshID(), hubC.GenesisMeshID())
	}
}

func TestExplicitDistinctClusterMeshIDNotOverwrittenByPeerSync(t *testing.T) {
	_, hubA := newMeshOnboardingTestServer(t, "tok-exp-a")
	_, hubB := newMeshOnboardingTestServer(t, "tok-exp-b")

	if _, err := hubA.SetGenesisMeshID("aaaaaaaaaaaa"); err != nil {
		t.Fatalf("SetGenesisMeshID(A): %v", err)
	}
	if _, err := hubB.SetGenesisMeshID("bbbbbbbbbbbb"); err != nil {
		t.Fatalf("SetGenesisMeshID(B): %v", err)
	}
	_, _, _, _, err := hubB.ApplyPortableBundle(hubA.ExportPortableBundle("a"))
	if err != nil {
		t.Fatalf("ApplyPortableBundle: %v", err)
	}
	if got := hubB.GenesisMeshID(); got != "bbbbbbbbbbbb" {
		t.Fatalf("explicit meshId must not be overwritten: got %q, want bbbbbbbbbbbb", got)
	}
}

func TestPortableSyncPropagatesHashedDeviceTokensAndRevocationAcrossHosts(t *testing.T) {
	srvA, hubA := newMeshOnboardingTestServer(t, "admin-tok-a")
	srvB, hubB := newMeshOnboardingTestServer(t, "admin-tok-b")
	doB := func(method, path, auth, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srvB.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// Mint a paired device token for iPhone Air on Host A.
	rawToken, minted, err := srvA.mintPairedDeviceToken("", "iPhone Air", "ios", "client")
	if err != nil {
		t.Fatalf("mintPairedDeviceToken on host A: %v", err)
	}

	// Host B rejects the token before sync (401).
	if recBefore := doB(http.MethodGet, "/api/mesh/status", rawToken, ""); recBefore.Code != http.StatusUnauthorized {
		t.Fatalf("host B before sync status = %d body=%s, want 401", recBefore.Code, recBefore.Body.String())
	}

	// Export Host A's portable bundle and verify plaintext token NEVER appears in JSON.
	bundle := hubA.ExportPortableBundle("host-a")
	rawJSON, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	if strings.Contains(string(rawJSON), rawToken) {
		t.Fatal("portable bundle JSON must NEVER contain plaintext device token")
	}

	// Apply Host A's portable bundle on Host B via POST /api/sync/portable.
	if postRec := doB(http.MethodPost, "/api/sync/portable", "admin-tok-b", string(rawJSON)); postRec.Code != http.StatusOK {
		t.Fatalf("POST /api/sync/portable on host B status = %d body=%s", postRec.Code, postRec.Body.String())
	}

	// Host B now authenticates iPhone Air's bearer token with 200 OK (zero 401 drift!).
	if recAfter := doB(http.MethodGet, "/api/mesh/status", rawToken, ""); recAfter.Code != http.StatusOK {
		t.Fatalf("host B after sync status = %d body=%s, want 200", recAfter.Code, recAfter.Body.String())
	}

	// Revoke iPhone Air on Host A and re-sync -> Host B must reject immediately.
	if _, ok, rerr := hubA.RevokeDeviceToken(minted.ID); rerr != nil || !ok {
		t.Fatalf("RevokeDeviceToken on host A ok=%v err=%v", ok, rerr)
	}
	bundleRevoked := hubA.ExportPortableBundle("host-a")
	revokedJSON, err := json.Marshal(bundleRevoked)
	if err != nil {
		t.Fatalf("marshal revoked bundle: %v", err)
	}
	if postRevRec := doB(http.MethodPost, "/api/sync/portable", "admin-tok-b", string(revokedJSON)); postRevRec.Code != http.StatusOK {
		t.Fatalf("POST revoked portable bundle status = %d body=%s", postRevRec.Code, postRevRec.Body.String())
	}

	if recRevoked := doB(http.MethodGet, "/api/mesh/status", rawToken, ""); recRevoked.Code != http.StatusUnauthorized {
		t.Fatalf("host B after revocation sync status = %d body=%s, want 401", recRevoked.Code, recRevoked.Body.String())
	}
	_ = hubB
	_ = config.DeviceTokenConfig{}
}

func TestMeshIDConvergenceInvalidatesPortableExportCache(t *testing.T) {
	srvMini, hubMini := newMeshOnboardingTestServer(t, "tok-mini-cache")
	srvMBP, hubMBP := newMeshOnboardingTestServer(t, "tok-mbp-cache")
	_ = srvMini

	const explicitID = "f3bb99851e18"
	if _, err := hubMini.SetGenesisMeshID(explicitID); err != nil {
		t.Fatalf("SetGenesisMeshID(mini): %v", err)
	}
	if hubMBP.Config().Mesh != nil {
		hubMBP.Config().Mesh.MeshID = ""
	}
	_ = hubMBP.Store().SetMeta(hub.GenesisMeshIDMetaKey, "")
	_ = hubMBP.Store().SetMeta(hub.GenesisMeshIDAutoConvergedMetaKey, "")
	legacyID := hubMBP.GenesisMeshID()
	if legacyID == "" || legacyID == explicitID {
		t.Fatalf("expected distinct legacy meshId, got %q", legacyID)
	}

	doMBP := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
		req.Header.Set("Authorization", "Bearer tok-mbp-cache")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srvMBP.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// Warm MBP's portable export cache with its pre-convergence legacy meshId.
	getBefore := doMBP(http.MethodGet, "/api/sync/portable", "")
	if getBefore.Code != http.StatusOK {
		t.Fatalf("GET /api/sync/portable before status=%d body=%s", getBefore.Code, getBefore.Body.String())
	}
	var beforeBundle config.PortableBundle
	if err := json.Unmarshal(getBefore.Body.Bytes(), &beforeBundle); err != nil {
		t.Fatalf("unmarshal before bundle: %v", err)
	}
	if beforeBundle.MeshIdentity == nil || beforeBundle.MeshIdentity.MeshID != legacyID {
		t.Fatalf("expected warm cache meshId=%q, got %+v", legacyID, beforeBundle.MeshIdentity)
	}

	// Push Mini's bundle (identical bots/settings, only MeshIdentity converges).
	miniBundle := hubMini.ExportPortableBundle("mac-mini")
	miniJSON, err := json.Marshal(miniBundle)
	if err != nil {
		t.Fatalf("marshal mini bundle: %v", err)
	}
	postRec := doMBP(http.MethodPost, "/api/sync/portable", string(miniJSON))
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST /api/sync/portable status=%d body=%s", postRec.Code, postRec.Body.String())
	}

	// Next GET /api/sync/portable must immediately reflect the converged meshId, not stale cache.
	getAfter := doMBP(http.MethodGet, "/api/sync/portable", "")
	if getAfter.Code != http.StatusOK {
		t.Fatalf("GET /api/sync/portable after status=%d body=%s", getAfter.Code, getAfter.Body.String())
	}
	var afterBundle config.PortableBundle
	if err := json.Unmarshal(getAfter.Body.Bytes(), &afterBundle); err != nil {
		t.Fatalf("unmarshal after bundle: %v", err)
	}
	if afterBundle.MeshIdentity == nil || afterBundle.MeshIdentity.MeshID != explicitID {
		t.Fatalf("expected invalidated cache to export converged meshId=%q, got %+v", explicitID, afterBundle.MeshIdentity)
	}
}

package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMeshProfileBackupSwitchCleanAndRestoreZeroDataLoss(t *testing.T) {
	srv, h := newMeshOnboardingTestServer(t, "profile-admin-tok")
	handler := srv.srv.Handler

	stateDir := srv.meshProfileStateDir()
	tbFailNowIf(t, stateDir == "", "expected non-empty stateDir")
	origMeshID := srv.meshFingerprint()
	tbFailNowIf(t, origMeshID == "", "expected non-empty meshFingerprint")

	// Seed Mesh Alpha state: SQLite message, vault file, mesh-identity.json, cluster-state.json.
	botID := h.Config().Bots[0].ID
	_, err := h.Store().AppendMessage(state.ChatMessage{
		BotID: botID,
		Role:  "user",
		Text:  "alpha-mesh-secret-message",
	})
	tbMustf(t, err, "append alpha message: %v")

	vaultFile := filepath.Join(stateDir, "vault", "vault-keyring.json")
	tbMustf(t, os.MkdirAll(filepath.Dir(vaultFile), 0o700), "mkdir vault: %v")
	tbMustf(t, os.WriteFile(vaultFile, []byte(`{"key":"alpha-vault-key"}`), 0o600), "write vault: %v")

	clusterFile := filepath.Join(stateDir, "cluster-state.json")
	tbMustf(t, os.WriteFile(clusterFile, []byte(`{"cluster":"alpha"}`), 0o600), "write cluster-state: %v")

	origIdentPath := filepath.Join(stateDir, "mesh-identity.json")
	origIdentBytes, err := os.ReadFile(origIdentPath)
	tbMustf(t, err, "read mesh-identity.json: %v")

	doReq := func(method, path, auth, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Unauthenticated switch must be rejected.
	unauth := doReq(http.MethodPost, "/api/mesh/profiles/mesh-beta/switch", "", `{}`)
	tbFailIf(t, unauth.Code != http.StatusUnauthorized, "expected 401 without auth, got %d", unauth.Code)

	// Switch to a brand-new Mesh ("mesh-beta") -> backs up Alpha and initializes clean stateDir.
	swBeta := doReq(http.MethodPost, "/api/mesh/profiles/mesh-beta/switch", "profile-admin-tok", `{"meshName":"Beta Cluster"}`)
	if swBeta.Code != http.StatusOK {
		t.Fatalf("switch to mesh-beta failed: %d %s", swBeta.Code, swBeta.Body.String())
	}
	var betaRes meshProfileSwitchResult
	tbMustf(t, json.Unmarshal(swBeta.Body.Bytes(), &betaRes), "decode beta switch: %v")
	tbFailIf(t, !betaRes.OK || betaRes.Restored || !betaRes.InitializedClean || betaRes.MeshID != "mesh-beta" || betaRes.PreviousMeshID != origMeshID,
		"unexpected beta switch result: %+v", betaRes)

	// Verify stateDir is clean after switching to new Mesh.
	for _, p := range []string{vaultFile, clusterFile, origIdentPath} {
		if _, statErr := os.Stat(p); !os.IsNotExist(statErr) {
			t.Fatalf("expected %s to be cleared for clean new mesh, statErr=%v", p, statErr)
		}
	}

	// Verify GET /api/mesh/profiles lists the backed-up Alpha profile.
	listRec := doReq(http.MethodGet, "/api/mesh/profiles", "profile-admin-tok", "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list profiles failed: %d %s", listRec.Code, listRec.Body.String())
	}
	var listResp struct {
		CurrentMeshID string            `json:"currentMeshId"`
		Profiles      []meshProfileMeta `json:"profiles"`
	}
	tbMustf(t, json.Unmarshal(listRec.Body.Bytes(), &listResp), "decode list profiles: %v")
	tbFailIf(t, len(listResp.Profiles) != 1 || listResp.Profiles[0].MeshID != origMeshID || listResp.Profiles[0].PeerCount < 1 || listResp.Profiles[0].SavedAt == "",
		"unexpected profiles list: %+v", listResp)

	// Write Beta-only state files into stateDir.
	betaVaultFile := filepath.Join(stateDir, "vault", "beta-secret.json")
	tbMustf(t, os.MkdirAll(filepath.Dir(betaVaultFile), 0o700), "mkdir beta vault: %v")
	tbMustf(t, os.WriteFile(betaVaultFile, []byte(`{"key":"beta-only"}`), 0o600), "write beta vault: %v")
	tbMustf(t, os.WriteFile(clusterFile, []byte(`{"cluster":"beta"}`), 0o600), "write beta cluster-state: %v")

	// Switch back to Alpha -> restores Alpha with ZERO data loss.
	swAlpha := doReq(http.MethodPost, "/api/mesh/profiles/"+origMeshID+"/switch", "profile-admin-tok", `{}`)
	if swAlpha.Code != http.StatusOK {
		t.Fatalf("switch back to alpha failed: %d %s", swAlpha.Code, swAlpha.Body.String())
	}
	var alphaRes meshProfileSwitchResult
	tbMustf(t, json.Unmarshal(swAlpha.Body.Bytes(), &alphaRes), "decode alpha switch: %v")
	tbFailIf(t, !alphaRes.OK || !alphaRes.Restored || alphaRes.InitializedClean || alphaRes.MeshID != origMeshID,
		"unexpected alpha restore result: %+v", alphaRes)

	// Verify Beta-only vault file is gone and all Alpha files are restored verbatim.
	if _, statErr := os.Stat(betaVaultFile); !os.IsNotExist(statErr) {
		t.Fatalf("expected beta-only vault file to be removed on restore, statErr=%v", statErr)
	}
	gotVault, err := os.ReadFile(vaultFile)
	tbMustf(t, err, "read restored vault: %v")
	tbFailIf(t, string(gotVault) != `{"key":"alpha-vault-key"}`, "restored vault mismatch: %q", string(gotVault))

	gotCluster, err := os.ReadFile(clusterFile)
	tbMustf(t, err, "read restored cluster-state: %v")
	tbFailIf(t, string(gotCluster) != `{"cluster":"alpha"}`, "restored cluster-state mismatch: %q", string(gotCluster))

	gotIdent, err := os.ReadFile(origIdentPath)
	tbMustf(t, err, "read restored mesh-identity.json: %v")
	tbFailIf(t, string(gotIdent) != string(origIdentBytes), "restored mesh-identity.json mismatch")

	// Open the restored SQLite database independently to confirm the chat message survived with zero data loss.
	restoredStore, err := state.NewStore(h.Config().StateFile)
	tbMustf(t, err, "open restored store: %v")
	defer func() { _ = restoredStore.Close() }()
	msgs, err := restoredStore.ListMessages(botID, 10)
	tbMustf(t, err, "list restored messages: %v")
	foundMsg := false
	for _, m := range msgs {
		if m.Text == "alpha-mesh-secret-message" {
			foundMsg = true
			break
		}
	}
	tbFailIf(t, !foundMsg, "expected restored SQLite DB to retain alpha-mesh-secret-message, got %+v", msgs)
}

func TestMeshLeaveAutomaticallyBacksUpProfile(t *testing.T) {
	tmp := t.TempDir()
	tbMustf(t, tbDrop2(config.EnsureStarterConfig(tmp, "opencode")), "ensure starter config: %v")
	cfg, _ := tbVal2(config.Load(tmp, ""))(t, "load config: %v")
	enabled := true
	cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
	cfg.HTTP = config.HTTPConfig{Host: "127.0.0.1", APIToken: "leave-backup-tok"}
	st := tbVal(state.NewStore(cfg.StateFile))(t, "open state: %v")
	t.Cleanup(func() { _ = st.Close() })
	reg := harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "opencode"})
	h := hub.New(cfg, st, nil, reg)
	tbMustf(t, h.StartMesh(), "start mesh: %v")
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })

	stateDir := srv.meshProfileStateDir()
	vaultFile := filepath.Join(stateDir, "vault", "leave-check.json")
	tbMustf(t, os.MkdirAll(filepath.Dir(vaultFile), 0o700), "mkdir vault: %v")
	tbMustf(t, os.WriteFile(vaultFile, []byte(`{"saved":true}`), 0o600), "write vault: %v")

	meshID := srv.meshFingerprint()
	req := httptest.NewRequest(http.MethodPost, "/api/mesh/leave", strings.NewReader(`{}`))
	req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
	req.Header.Set("Authorization", "Bearer leave-backup-tok")
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/mesh/leave failed: %d %s", rec.Code, rec.Body.String())
	}

	backedUpMeta := filepath.Join(stateDir, meshProfilesDirName, meshID, meshProfileMetaFilename)
	if _, err := os.Stat(backedUpMeta); err != nil {
		t.Fatalf("expected profile.json backup after leave at %s: %v", backedUpMeta, err)
	}
	backedUpVault := filepath.Join(stateDir, meshProfilesDirName, meshID, "vault", "leave-check.json")
	raw, err := os.ReadFile(backedUpVault)
	tbMustf(t, err, "read backed up vault: %v")
	tbFailIf(t, string(raw) != `{"saved":true}`, "unexpected backed up vault content: %q", string(raw))
}

func TestMeshProfileValidationAndConcurrentAccess(t *testing.T) {
	srv, _ := newMeshOnboardingTestServer(t, "race-admin-tok")

	// Path traversal / invalid meshId must be rejected with 400.
	for _, bad := range []string{"..evil", "bad$id", "a b"} {
		if _, err := sanitizeMeshProfileID(bad); err == nil {
			t.Fatalf("expected sanitizeMeshProfileID(%q) to fail", bad)
		}
	}
	badReq := httptest.NewRequest(http.MethodPost, "/api/mesh/profiles/bad$id/switch", strings.NewReader(`{}`))
	badReq.Host = "127.0.0.1:3789"
	badReq.Header.Set("Authorization", "Bearer race-admin-tok")
	badRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(badRec, badReq)
	tbFailIf(t, badRec.Code != http.StatusBadRequest, "expected 400 for invalid meshId, got %d %s", badRec.Code, badRec.Body.String())

	// Concurrent backup + list under -race.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = srv.backupCurrentMeshProfile(srv.meshFingerprint(), "Concurrent Mesh")
		}()
		go func() {
			defer wg.Done()
			_, _ = srv.listMeshProfiles()
		}()
	}
	wg.Wait()
}

func TestMeshProfileSwitchNonEmptyGuardAndCAS(t *testing.T) {
	srv, _ := newMeshOnboardingTestServer(t, "guard-admin-tok")
	origMeshID := srv.meshFingerprint()
	stateDir := srv.meshProfileStateDir()
	vaultFile := filepath.Join(stateDir, "vault", "keep.json")
	tbMustf(t, os.MkdirAll(filepath.Dir(vaultFile), 0o700), "mkdir vault: %v")
	tbMustf(t, os.WriteFile(vaultFile, []byte(`{"keep":true}`), 0o600), "write vault: %v")

	// Simulate a healthy multi-node Mesh (cachedMeshPeerCount >= 2).
	srv.fleetObsMu.Lock()
	if srv.fleetPeerObs == nil {
		srv.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	srv.fleetPeerObs["peer-remote-node"] = cluster.PeerObservation{Online: true, LastSeenAt: time.Now()}
	srv.fleetObsMu.Unlock()

	doReq := func(path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer guard-admin-tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Switching away from non-empty Mesh to unbacked target without allowCreateEmpty -> 409 non_empty_mesh_switch_blocked.
	blocked := doReq("/api/mesh/profiles/mesh-empty-new/switch", `{"meshName":"Empty New"}`)
	tbFailIf(t, blocked.Code != http.StatusConflict || !strings.Contains(blocked.Body.String(), "non_empty_mesh_switch_blocked"),
		"expected 409 non_empty_mesh_switch_blocked, got %d %s", blocked.Code, blocked.Body.String())
	if raw, err := os.ReadFile(vaultFile); err != nil || string(raw) != `{"keep":true}` {
		t.Fatalf("expected vault file preserved after blocked switch, err=%v content=%q", err, string(raw))
	}

	// 2. CAS mismatch -> 409 mesh_id_mismatch.
	casBad := doReq("/api/mesh/profiles/mesh-empty-new/switch", `{"allowCreateEmpty":true,"expectedCurrentMeshId":"wrong-mesh-id"}`)
	tbFailIf(t, casBad.Code != http.StatusConflict || !strings.Contains(casBad.Body.String(), "mesh_id_mismatch"),
		"expected 409 mesh_id_mismatch, got %d %s", casBad.Code, casBad.Body.String())

	// 3. Explicit allowCreateEmpty + matching expectedCurrentMeshId -> 200 OK.
	ok := doReq("/api/mesh/profiles/mesh-empty-new/switch", `{"meshName":"Empty New","allowCreateEmpty":true,"expectedCurrentMeshId":"`+origMeshID+`"}`)
	tbFailIf(t, ok.Code != http.StatusOK, "expected 200 with allowCreateEmpty+CAS, got %d %s", ok.Code, ok.Body.String())
}

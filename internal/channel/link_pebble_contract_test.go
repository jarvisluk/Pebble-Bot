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

	"github.com/jarvisluk/pebble-kit/mesh"
)

// TestLinkPebbleHostDaemonContract verifies the HTTP, Mesh identity, Vault proxy,
// and restart-consistency contract exposed by `pebble host-daemon` to sibling
// `pebble-remote-desktop --link-pebble` consumers.
func TestLinkPebbleHostDaemonContract(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	const adminToken = "link-pebble-admin-tok"

	// Seed a sibling pebble-remote-desktop mesh identity and adopt it into the hub state dir,
	// mirroring desktophost.Host.StartLinkLocalSibling.
	siblingHome := t.TempDir()
	rdDir := filepath.Join(siblingHome, ".pebble-remote-desktop")
	if err := os.MkdirAll(rdDir, 0o700); err != nil {
		t.Fatalf("mkdir sibling dir: %v", err)
	}
	siblingID, err := mesh.LoadOrCreateIdentity(rdDir)
	if err != nil {
		t.Fatalf("create sibling identity: %v", err)
	}
	hubStateDir := filepath.Join(tmp, "state")
	if err := os.MkdirAll(hubStateDir, 0o700); err != nil {
		t.Fatalf("mkdir hub state dir: %v", err)
	}
	if err := mesh.SaveIdentity(mesh.IdentityPath(hubStateDir), siblingID); err != nil {
		t.Fatalf("adopt sibling identity: %v", err)
	}

	startInstance := func() (*hub.Hub, *HTTPServer, http.Handler) {
		stateFile := filepath.Join(hubStateDir, "hub.db")
		store := tbVal(state.NewStore(stateFile))(t, "new store: %v")
		msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
		if err != nil {
			t.Fatalf("new message store: %v", err)
		}
		reg := harness.NewRegistry()
		reg.Register(noopHarness{kind: "opencode"})
		cfg := &config.HubConfig{
			ProjectRoot: tmp,
			SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
			StateFile:   stateFile,
			MessagesDir: filepath.Join(tmp, "messages"),
			Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}},
		}
		h := hub.New(cfg, store, msgStore, reg)
		if err := h.StartMesh(); err != nil {
			h.Close()
			t.Fatalf("StartMesh: %v", err)
		}
		s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: adminToken})
		return h, s, s.srv.Handler
	}

	doReq := func(handler http.Handler, method, path, tok, body string) *httptest.ResponseRecorder {
		var buf *bytes.Buffer
		if body != "" {
			buf = bytes.NewBufferString(body)
		} else {
			buf = bytes.NewBuffer(nil)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, buf)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("X-Pebble-Desktop-Proxy", "1")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}

	// Mirror of pebble-remote-desktop/internal/bridge/pebble_daemon_client.go structs.
	type clusterStatusResp struct {
		SelfHostID string `json:"selfHostId"`
		MeshID     string `json:"meshId"`
		Mesh       *struct {
			Enabled bool   `json:"enabled"`
			PeerID  string `json:"peerId"`
		} `json:"mesh"`
		Hosts []struct {
			HostID string `json:"hostId"`
			PeerID string `json:"peerId"`
			IsSelf bool   `json:"isSelf"`
		} `json:"hosts"`
	}
	type bootstrapResp struct {
		MeshEntryLinks []string `json:"meshEntryLinks"`
		DirectMeshLink string   `json:"directMeshLink"`
	}
	type vaultStatusResp struct {
		TotalItems int `json:"totalItems"`
	}

	// --- Phase 1: Initial startup, identity discovery, auth & Vault CRUD ---
	h1, s1, mux1 := startInstance()
	closed1 := false
	defer func() {
		if !closed1 {
			_ = s1.Shutdown(t.Context())
			h1.Close()
		}
	}()

	// 1. Health liveness check (used by PebbleDaemonClient.Ping with Bearer token when auth is enabled).
	if w := doReq(mux1, http.MethodGet, "/api/health", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/health = %d, want 401", w.Code)
	}
	if w := doReq(mux1, http.MethodGet, "/api/health", adminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("GET /api/health = %d: %s", w.Code, w.Body.String())
	}

	// 2. Auth guard: protected endpoints reject missing Bearer token.
	if w := doReq(mux1, http.MethodGet, "/api/cluster/status", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/cluster/status = %d, want 401", w.Code)
	}
	if w := doReq(mux1, http.MethodGet, "/api/vault/items", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/vault/items = %d, want 401", w.Code)
	}

	// 3. Shared mesh identity discovery via GET /api/cluster/status & GET /api/bootstrap.
	wCluster1 := doReq(mux1, http.MethodGet, "/api/cluster/status", adminToken, "")
	if wCluster1.Code != http.StatusOK {
		t.Fatalf("GET /api/cluster/status = %d: %s", wCluster1.Code, wCluster1.Body.String())
	}
	var cs1 clusterStatusResp
	if err := json.Unmarshal(wCluster1.Body.Bytes(), &cs1); err != nil {
		t.Fatalf("decode /api/cluster/status: %v", err)
	}
	if cs1.SelfHostID == "" {
		t.Fatalf("expected non-empty selfHostId in /api/cluster/status")
	}
	if cs1.Mesh == nil || !cs1.Mesh.Enabled {
		t.Fatalf("expected mesh.enabled=true in /api/cluster/status, got %+v", cs1.Mesh)
	}
	if cs1.Mesh.PeerID != siblingID.PeerID.String() {
		t.Fatalf("expected adopted mesh.peerId=%s, got %s", siblingID.PeerID.String(), cs1.Mesh.PeerID)
	}

	wBoot1 := doReq(mux1, http.MethodGet, "/api/bootstrap", adminToken, "")
	if wBoot1.Code != http.StatusOK {
		t.Fatalf("GET /api/bootstrap = %d: %s", wBoot1.Code, wBoot1.Body.String())
	}
	var bs1 bootstrapResp
	if err := json.Unmarshal(wBoot1.Body.Bytes(), &bs1); err != nil {
		t.Fatalf("decode /api/bootstrap: %v", err)
	}

	// 4. Vault status starts at 0 items.
	readVaultCount := func(h http.Handler) int {
		t.Helper()
		w := doReq(h, http.MethodGet, "/api/vault/status", adminToken, "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/vault/status = %d: %s", w.Code, w.Body.String())
		}
		var st vaultStatusResp
		if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
			t.Fatalf("decode /api/vault/status: %v", err)
		}
		return st.TotalItems
	}
	if got := readVaultCount(mux1); got != 0 {
		t.Fatalf("initial vault totalItems = %d, want 0", got)
	}

	// 5. Vault write, read (redacted), update, reveal, and delete contract.
	createItem := func(h http.Handler, title, password string) string {
		t.Helper()
		w := doReq(h, http.MethodPost, "/api/vault/items", adminToken, `{
			"kind": "website_login",
			"title": "`+title+`",
			"url": "https://example.com/login",
			"username": "alice",
			"password": "`+password+`"
		}`)
		if w.Code != http.StatusCreated {
			t.Fatalf("POST /api/vault/items (%s) = %d: %s", title, w.Code, w.Body.String())
		}
		var created struct {
			Item vault.ItemSummary `json:"item"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.Item.ID == "" {
			t.Fatalf("decode created item (%s): err=%v body=%s", title, err, w.Body.String())
		}
		return created.Item.ID
	}

	ephemeralID := createItem(mux1, "Temp Entry", "ephemeral_secret_pw")
	persistID := createItem(mux1, "Persisted Entry", "persisted_secret_pw")

	if got := readVaultCount(mux1); got != 2 {
		t.Fatalf("vault totalItems after 2 creates = %d, want 2", got)
	}

	// List must redact plaintext passwords.
	wList1 := doReq(mux1, http.MethodGet, "/api/vault/items", adminToken, "")
	if wList1.Code != http.StatusOK {
		t.Fatalf("GET /api/vault/items = %d: %s", wList1.Code, wList1.Body.String())
	}
	if strings.Contains(wList1.Body.String(), "persisted_secret_pw") || strings.Contains(wList1.Body.String(), "ephemeral_secret_pw") {
		t.Fatalf("GET /api/vault/items leaked plaintext password")
	}

	// PATCH updates persisted item title.
	if wPatch := doReq(mux1, http.MethodPatch, "/api/vault/items/"+persistID, adminToken, `{"title":"Persisted Entry v2"}`); wPatch.Code != http.StatusOK {
		t.Fatalf("PATCH /api/vault/items/%s = %d: %s", persistID, wPatch.Code, wPatch.Body.String())
	}

	// Reveal returns the secret for admin token.
	wRev := doReq(mux1, http.MethodPost, "/api/vault/items/"+persistID+"/reveal", adminToken, `{}`)
	if wRev.Code != http.StatusOK || !strings.Contains(wRev.Body.String(), "persisted_secret_pw") {
		t.Fatalf("POST /api/vault/items/%s/reveal = %d: %s", persistID, wRev.Code, wRev.Body.String())
	}

	// Delete ephemeral item and verify immediate cache/status drop.
	if wDel := doReq(mux1, http.MethodDelete, "/api/vault/items/"+ephemeralID, adminToken, ""); wDel.Code != http.StatusOK {
		t.Fatalf("DELETE /api/vault/items/%s = %d: %s", ephemeralID, wDel.Code, wDel.Body.String())
	}
	if got := readVaultCount(mux1); got != 1 {
		t.Fatalf("vault totalItems after delete = %d, want 1", got)
	}

	// --- Phase 2: Simulated host-daemon restart on the same state dir ---
	_ = s1.Shutdown(t.Context())
	h1.Close()
	closed1 = true

	h2, s2, mux2 := startInstance()
	defer func() {
		_ = s2.Shutdown(t.Context())
		h2.Close()
	}()

	// Health check succeeds immediately after restart.
	if w := doReq(mux2, http.MethodGet, "/api/health", adminToken, ""); w.Code != http.StatusOK {
		t.Fatalf("post-restart GET /api/health = %d: %s", w.Code, w.Body.String())
	}

	// Shared meshId, selfHostId, and peerId remain consistent across restart.
	wCluster2 := doReq(mux2, http.MethodGet, "/api/cluster/status", adminToken, "")
	if wCluster2.Code != http.StatusOK {
		t.Fatalf("post-restart GET /api/cluster/status = %d: %s", wCluster2.Code, wCluster2.Body.String())
	}
	var cs2 clusterStatusResp
	if err := json.Unmarshal(wCluster2.Body.Bytes(), &cs2); err != nil {
		t.Fatalf("decode post-restart /api/cluster/status: %v", err)
	}
	if cs2.SelfHostID != cs1.SelfHostID {
		t.Fatalf("selfHostId drifted across restart: before=%q after=%q", cs1.SelfHostID, cs2.SelfHostID)
	}
	if cs2.MeshID != cs1.MeshID {
		t.Fatalf("meshId drifted across restart: before=%q after=%q", cs1.MeshID, cs2.MeshID)
	}
	if cs2.Mesh == nil || cs2.Mesh.PeerID != siblingID.PeerID.String() {
		t.Fatalf("mesh.peerId drifted across restart: want=%s got=%+v", siblingID.PeerID.String(), cs2.Mesh)
	}

	// Vault count and items match pre-restart committed state (no stale cache, no zombie delete).
	if got := readVaultCount(mux2); got != 1 {
		t.Fatalf("post-restart vault totalItems = %d, want 1", got)
	}
	wList2 := doReq(mux2, http.MethodGet, "/api/vault/items", adminToken, "")
	if wList2.Code != http.StatusOK {
		t.Fatalf("post-restart GET /api/vault/items = %d: %s", wList2.Code, wList2.Body.String())
	}
	body2 := wList2.Body.String()
	if !strings.Contains(body2, "Persisted Entry v2") {
		t.Fatalf("post-restart vault items missing updated persisted entry: %s", body2)
	}
	if strings.Contains(body2, "Temp Entry") {
		t.Fatalf("post-restart vault items resurrected deleted entry: %s", body2)
	}
}

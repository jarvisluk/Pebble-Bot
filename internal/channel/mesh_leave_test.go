package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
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

func TestMeshLeaveAuthEnforcement(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	tbMust(t, tbDrop2(config.EnsureStarterConfig(tmp, "opencode")))
	cfg, _ := tbVal2(config.Load(tmp, ""))(t)
	enabled := true
	cfg.Mesh = &config.MeshConfig{Enabled: &enabled}
	cfg.HTTP = config.HTTPConfig{
		Host:     "127.0.0.1",
		APIToken: "admin-secret",
		DeviceTokens: []config.DeviceTokenConfig{
			{ID: "node-only", Name: "Node Only", Token: "node-tok", Scopes: []string{"node"}},
			{ID: "wild-dev", Name: "Wildcard Device", Token: "wild-tok", Scopes: []string{"*"}},
		},
	}
	store := tbVal(state.NewStore(cfg.StateFile))(t)
	reg := harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "opencode"})
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, cfg.HTTP)
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	doLeave := func(token string) *http.Response {
		t.Helper()
		req := tbVal(http.NewRequest(http.MethodPost, ts.URL+"/api/mesh/leave", strings.NewReader(`{}`)))(t)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		return tbVal(http.DefaultClient.Do(req))(t)
	}

	// 1. Unauthenticated must be rejected with 401.
	unauth := doLeave("")
	_ = unauth.Body.Close()
	tbFailIf(t, unauth.StatusCode != http.StatusUnauthorized, "expected 401 for unauthenticated POST /api/mesh/leave, got %d", unauth.StatusCode)

	// 2. Scoped bot token must be rejected with 403.
	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: cfg.Bots[0].ID})
	scopedResp := doLeave(scopedTok)
	_ = scopedResp.Body.Close()
	tbFailIf(t, scopedResp.StatusCode != http.StatusForbidden, "expected 403 for scoped token on POST /api/mesh/leave, got %d", scopedResp.StatusCode)

	// 3. Restricted device token must be rejected with 401/403.
	nodeResp := doLeave("node-tok")
	_ = nodeResp.Body.Close()
	tbFailIf(t, nodeResp.StatusCode != http.StatusUnauthorized && nodeResp.StatusCode != http.StatusForbidden, "expected 401/403 for node device token, got %d", nodeResp.StatusCode)

	// 4. Unrestricted device token must still be rejected with 403 admin_required.
	wildResp := doLeave("wild-tok")
	var wildBody map[string]any
	_ = json.NewDecoder(wildResp.Body).Decode(&wildBody)
	_ = wildResp.Body.Close()
	tbFailIf(t, wildResp.StatusCode != http.StatusForbidden || wildBody["code"] != "admin_required", "expected 403 admin_required for wildcard device token, got %d body=%+v", wildResp.StatusCode, wildBody)

	// 5. Admin token succeeds with 200.
	adminResp := doLeave("admin-secret")
	var adminBody map[string]any
	tbMust(t, json.NewDecoder(adminResp.Body).Decode(&adminBody))
	_ = adminResp.Body.Close()
	tbFailIf(t, adminResp.StatusCode != http.StatusOK || adminBody["ok"] != true || adminBody["roleState"] != string(cluster.RoleStandalone), "expected 200 ok standalone for admin token, got %d body=%+v", adminResp.StatusCode, adminBody)
}

func TestMeshLeaveFullTeardownAndLocalPreservation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	tbMust(t, tbDrop2(config.EnsureStarterConfig(tmp, "opencode")))
	cfg, _ := tbVal2(config.Load(tmp, ""))(t)
	enabled := true
	cfg.Mesh = &config.MeshConfig{
		Enabled:         &enabled,
		DeviceOrder:     []string{"local-studio", "peer-box"},
		OnDemandDevices: []string{"node-gpu"},
	}
	cfg.Node = &config.NodeConfig{ID: "local-studio", Name: "Local Studio", PriorityTier: protocol.PeerPriorityStandard}
	cfg.Sync = &config.SyncConfig{
		ClusterName: "test-cluster",
		Role:        "standby",
		Priority:    20,
		PeerURL:     "http://127.0.0.1:19999",
		PeerToken:   "peer-secret-tok",
		Peers: []config.SyncPeerConfig{
			{ID: "peer-box", Label: "Peer Box", URL: "http://127.0.0.1:19999", Token: "peer-secret-tok", Priority: 10},
		},
	}
	cfg.HTTP = config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"}

	// Create a local workspace file and local chat message to verify preservation.
	botID := cfg.Bots[0].ID
	wsFile := filepath.Join(cfg.Bots[0].Workspace, "local-note.txt")
	tbMust(t, os.MkdirAll(filepath.Dir(wsFile), 0o755))
	tbMust(t, os.WriteFile(wsFile, []byte("keep-local-data"), 0o644))

	store := tbVal(state.NewStore(cfg.StateFile))(t)
	_, err := store.AppendMessage(state.ChatMessage{BotID: botID, Role: "user", Text: "hello local"})
	tbMust(t, err)
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-paired", Platform: "ios", PushToken: "apns-tok", Enabled: true}))
	tbMust(t, store.SetMeta("cluster_manifest_v1", `{"clusterId":"old-cluster","epoch":5,"hosts":[{"hostId":"local-studio"},{"hostId":"peer-box"}]}`))
	tbMust(t, store.SetMeta("cluster_manifest", `{"clusterId":"old-cluster","epoch":5,"hosts":[{"hostId":"local-studio"},{"hostId":"peer-box"}]}`))

	reg := harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "opencode"})
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, cfg.HTTP)
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	// Connect a live QUIC mesh peer to hub's MeshNode.
	hubNode := h.MeshNode()
	tbFailNowIf(t, hubNode == nil, "expected hub MeshNode to be running")
	peerID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	peerNode, err := mesh.NewNode(mesh.NodeConfig{Identity: peerID, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = peerNode.Close() }()
	h.RegisterDeviceMeshPeer("peer-box", peerNode.PeerID(), peerNode.LocalAddr().String())
	peerNode.AddPeer(hubNode.PeerID(), hubNode.LocalAddr().String())
	_, err = hubNode.DialPeer(t.Context(), peerNode.PeerID())
	tbMust(t, err)
	tbFailIf(t, len(hubNode.ConnectedPeers()) == 0, "expected active mesh peer before leave")

	// Connect a remote node agent.
	remoteAgent := node.NewAgent(node.AgentOptions{
		NodeID: "node-gpu", Name: "GPU Node", BaseURL: ts.URL, Token: "admin-tok",
		PriorityTier: protocol.PeerPriorityOnDemand, Permissions: []string{node.PermExec}, Enabled: true,
	})
	defer remoteAgent.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := h.Nodes().Get("node-gpu"); ok && info.Connected {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	info, ok := h.Nodes().Get("node-gpu")
	tbFailIf(t, !ok || !info.Connected, "expected remote node-gpu connected before leave")

	doReq := func(method, path, token, body string) *http.Response {
		t.Helper()
		req := tbVal(http.NewRequest(method, ts.URL+path, strings.NewReader(body)))(t)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		return tbVal(http.DefaultClient.Do(req))(t)
	}

	// Create an active mesh invite and a pending LAN join request.
	invResp := doReq(http.MethodPost, "/api/mesh/invites", "admin-tok", `{"ttlSeconds":300,"maxUses":3}`)
	var invRec meshInviteRecord
	tbMust(t, json.NewDecoder(invResp.Body).Decode(&invRec))
	_ = invResp.Body.Close()
	tbFailIf(t, invResp.StatusCode != http.StatusOK || invRec.ID == "", "failed to create mesh invite")
	parsedInv, err := mesh.ParseInviteURI(invRec.URI)
	tbMust(t, err)

	joinReqID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	ljrResp := doReq(http.MethodPost, "/api/mesh/join-requests", "", `{"peerId":"`+joinReqID.PeerID.String()+`","name":"New Phone","role":"client_only","nonce":"1234567890abcdef"}`)
	_ = ljrResp.Body.Close()
	tbFailIf(t, ljrResp.StatusCode != http.StatusAccepted, "expected 202 for join request, got %d", ljrResp.StatusCode)

	// Call POST /api/mesh/leave.
	leaveResp := doReq(http.MethodPost, "/api/mesh/leave", "admin-tok", `{}`)
	var leaveBody struct {
		OK                   bool           `json:"ok"`
		RoleState            string         `json:"roleState"`
		DisconnectedPeers    int            `json:"disconnectedPeers"`
		RemovedSyncPeers     int            `json:"removedSyncPeers"`
		RemovedNodes         int            `json:"removedNodes"`
		RemovedMobileClients int            `json:"removedMobileClients"`
		RevokedInvites       int            `json:"revokedInvites"`
		ClearedJoinRequests  int            `json:"clearedJoinRequests"`
		Mesh                 hub.MeshStatus `json:"mesh"`
	}
	tbMust(t, json.NewDecoder(leaveResp.Body).Decode(&leaveBody))
	_ = leaveResp.Body.Close()
	tbFailIf(t, leaveResp.StatusCode != http.StatusOK || !leaveBody.OK, "POST /api/mesh/leave failed: code=%d body=%+v", leaveResp.StatusCode, leaveBody)
	tbFailIf(t, leaveBody.RoleState != string(cluster.RoleStandalone), "expected standalone roleState, got %q", leaveBody.RoleState)
	tbFailIf(t, leaveBody.DisconnectedPeers < 1, "expected disconnectedPeers >= 1, got %d", leaveBody.DisconnectedPeers)
	tbFailIf(t, leaveBody.RemovedSyncPeers != 1, "expected removedSyncPeers=1, got %d", leaveBody.RemovedSyncPeers)
	tbFailIf(t, leaveBody.RemovedNodes < 1, "expected removedNodes >= 1, got %d", leaveBody.RemovedNodes)
	tbFailIf(t, leaveBody.RemovedMobileClients != 1, "expected removedMobileClients=1, got %d", leaveBody.RemovedMobileClients)
	tbFailIf(t, leaveBody.RevokedInvites != 1, "expected revokedInvites=1, got %d", leaveBody.RevokedInvites)
	tbFailIf(t, leaveBody.ClearedJoinRequests != 1, "expected clearedJoinRequests=1, got %d", leaveBody.ClearedJoinRequests)
	tbFailIf(t, len(leaveBody.Mesh.ConnectedPeers) != 0, "expected 0 connectedPeers in leave response, got %+v", leaveBody.Mesh.ConnectedPeers)

	// Verify GET /api/mesh/status reflects standalone/unjoined state.
	stResp := doReq(http.MethodGet, "/api/mesh/status", "admin-tok", "")
	var meshSt hub.MeshStatus
	tbMust(t, json.NewDecoder(stResp.Body).Decode(&meshSt))
	_ = stResp.Body.Close()
	tbFailIf(t, stResp.StatusCode != http.StatusOK || len(meshSt.ConnectedPeers) != 0, "expected 0 connectedPeers after leave, got %+v", meshSt)

	// Verify GET /api/cluster/status reflects standalone state with only self host.
	clResp := doReq(http.MethodGet, "/api/cluster/status", "admin-tok", "")
	var clBody struct {
		RoleState     string `json:"roleState"`
		Hosts         []any  `json:"hosts"`
		Nodes         []any  `json:"nodes"`
		MobileClients []any  `json:"mobileClients"`
	}
	tbMust(t, json.NewDecoder(clResp.Body).Decode(&clBody))
	_ = clResp.Body.Close()
	tbFailIf(t, clResp.StatusCode != http.StatusOK || clBody.RoleState != string(cluster.RoleStandalone), "expected standalone cluster status, got %d %+v", clResp.StatusCode, clBody)
	tbFailIf(t, len(clBody.Hosts) != 1 || len(clBody.Nodes) != 0 || len(clBody.MobileClients) != 0, "expected 1 self host, 0 nodes, 0 mobileClients, got %+v", clBody)

	// Verify active invites & pending join requests are cleared, and old invite token is rejected.
	invListResp := doReq(http.MethodGet, "/api/mesh/invites", "admin-tok", "")
	var invList struct {
		Invites []any `json:"invites"`
	}
	tbMust(t, json.NewDecoder(invListResp.Body).Decode(&invList))
	_ = invListResp.Body.Close()
	tbFailIf(t, len(invList.Invites) != 0, "expected 0 invites after leave, got %d", len(invList.Invites))

	oldJoinResp := doReq(http.MethodPost, "/api/mesh/join", "", `{"enrollToken":"`+parsedInv.EnrollToken+`","name":"Latecomer"}`)
	_ = oldJoinResp.Body.Close()
	tbFailIf(t, oldJoinResp.StatusCode != http.StatusUnauthorized, "expected old invite to be rejected with 401 after leave, got %d", oldJoinResp.StatusCode)

	jrListResp := doReq(http.MethodGet, "/api/mesh/join-requests", "admin-tok", "")
	var jrList struct {
		Requests []any `json:"requests"`
	}
	tbMust(t, json.NewDecoder(jrListResp.Body).Decode(&jrList))
	_ = jrListResp.Body.Close()
	tbFailIf(t, len(jrList.Requests) != 0, "expected 0 join requests after leave, got %d", len(jrList.Requests))

	// Verify persisted config on disk has cleared sync & mesh network bindings.
	reloaded, _ := tbVal2(config.Load(tmp, ""))(t)
	if reloaded.Sync != nil {
		tbFailIf(t, len(reloaded.Sync.Peers) != 0 || reloaded.Sync.PeerURL != "" || reloaded.Sync.PeerToken != "" || reloaded.Sync.ClusterName != "", "expected cleared sync config on disk, got %+v", reloaded.Sync)
	}
	if reloaded.Mesh != nil {
		tbFailIf(t, len(reloaded.Mesh.DeviceOrder) != 0 || len(reloaded.Mesh.OnDemandDevices) != 0, "expected cleared mesh device order on disk, got %+v", reloaded.Mesh)
	}

	// Verify local bots, workspace files, and messages are preserved untouched.
	_, botExists := h.GetBot(botID)
	tbFailIf(t, !botExists, "expected local bot %q to be preserved", botID)
	rawNote, err := os.ReadFile(wsFile)
	tbMust(t, err)
	tbFailIf(t, string(rawNote) != "keep-local-data", "expected local workspace file preserved, got %q", string(rawNote))
	msgs, err := store.ListMessages(botID, 10)
	tbMust(t, err)
	tbFailIf(t, len(msgs) != 1 || msgs[0].Text != "hello local", "expected local message preserved, got %+v", msgs)
}

func TestMeshLeaveConcurrentRace(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	tbMust(t, tbDrop2(config.EnsureStarterConfig(tmp, "opencode")))
	cfg, _ := tbVal2(config.Load(tmp, ""))(t)
	enabled := true
	cfg.Mesh = &config.MeshConfig{Enabled: &enabled}
	cfg.HTTP = config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"}
	store := tbVal(state.NewStore(cfg.StateFile))(t)
	reg := harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "opencode"})
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, cfg.HTTP)
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 4; j++ {
				var method, path, body string
				switch (idx + j) % 4 {
				case 0:
					method, path, body = http.MethodPost, "/api/mesh/leave", `{}`
				case 1:
					method, path = http.MethodGet, "/api/mesh/status"
				case 2:
					method, path = http.MethodGet, "/api/cluster/status"
				default:
					method, path = http.MethodGet, "/api/mesh/invites"
				}
				req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
				if err != nil {
					t.Errorf("NewRequest: %v", err)
					return
				}
				req.Header.Set("Authorization", "Bearer admin-tok")
				if body != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Errorf("Do %s %s: %v", method, path, err)
					return
				}
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Errorf("%s %s = %d", method, path, resp.StatusCode)
				}
			}
		}(i)
	}
	wg.Wait()
}

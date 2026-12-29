package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNodeWorkspacesAPILocalProxyBoundConflictAndDevicesBroadcast(t *testing.T) {
	// 1. Stand up two real HTTPServer+Hub nodes (nodeA -> peer nodeB) so we test
	// local CRUD, 409 project-bound guard, proxy forwarding, cluster/status general
	// workspace broadcast, and GET /api/devices projection + auth boundaries.
	baseB := t.TempDir()
	realBaseB, err := filepath.EvalSymlinks(baseB)
	if err != nil {
		realBaseB = baseB
	}
	generalDirB := filepath.Join(realBaseB, "codespace")
	boundDirB := filepath.Join(realBaseB, "synced-repo")
	addedDirB := filepath.Join(realBaseB, "added-via-proxy")
	for _, d := range []string{generalDirB, boundDirB, addedDirB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	srvB, hubB := newPeerProxyTestNode(t, "mac-studio", "tok-b", false, nil)
	// Seed one general folder and one project-bound folder on hubB.
	syncOn := true
	hubB.Config().Node.Workspaces = []config.NodeWorkspaceConfig{
		{ID: "general-b", Name: "Codespace", Path: generalDirB},
		{
			ID:              "bound-b",
			Name:            "Synced Repo",
			Path:            boundDirB,
			ProjectID:       "proj-sync",
			SyncEnabled:     &syncOn,
			AutoFastForward: "clean_current",
			RootCommit:      "abcdef0123456789abcdef0123456789abcdef01",
		},
	}
	tsB := httptest.NewServer(srvB.srv.Handler)
	defer tsB.Close()

	srvA, hubA := newPeerProxyTestNode(t, "predator", "tok-a", false, []config.SyncPeerConfig{
		{ID: "mac-studio", Label: "Mac Studio", URL: tsB.URL, Token: "tok-b", Priority: 10},
	})
	localDirA := filepath.Join(t.TempDir(), "local-ws")
	if err := os.MkdirAll(localDirA, 0o755); err != nil {
		t.Fatal(err)
	}

	// 2. Local POST /api/node/workspaces + GET + NodeSettings snapshot + DELETE.
	rec := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(rec, newPeerProxyReq(http.MethodPost, "/api/node/workspaces", `{"path":"`+localDirA+`","name":"Local WS"}`, "tok-a"))
	if rec.Code != http.StatusOK {
		t.Fatalf("local POST /api/node/workspaces = %d: %s", rec.Code, rec.Body.String())
	}
	var addResp struct {
		Workspace  hub.NodeWorkspaceView   `json:"workspace"`
		Workspaces []hub.NodeWorkspaceView `json:"workspaces"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &addResp); err != nil {
		t.Fatal(err)
	}
	if addResp.Workspace.Name != "Local WS" || !addResp.Workspace.Exists || len(addResp.Workspaces) != 1 {
		t.Fatalf("unexpected local add response: %+v", addResp)
	}
	ns := hubA.NodeSettings()
	if len(ns.Workspaces) != 1 || ns.Workspaces[0].ID != addResp.Workspace.ID {
		t.Fatalf("expected NodeSettings to include readonly Workspaces, got %+v", ns)
	}
	// Reject root and traversal.
	recRoot := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recRoot, newPeerProxyReq(http.MethodPost, "/api/node/workspaces", `{"path":"/"}`, "tok-a"))
	if recRoot.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for filesystem root, got %d: %s", recRoot.Code, recRoot.Body.String())
	}
	recDot := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recDot, newPeerProxyReq(http.MethodPost, "/api/node/workspaces", `{"path":"`+localDirA+`/../escape"}`, "tok-a"))
	if recDot.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal path, got %d: %s", recDot.Code, recDot.Body.String())
	}

	// 3. Proxy round-trip through srvA (?peerId=mac-studio) -> srvB.
	recList := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recList, newPeerProxyReq(http.MethodGet, "/api/node/workspaces?peerId=mac-studio", "", "tok-a"))
	if recList.Code != http.StatusOK {
		t.Fatalf("proxied GET /api/node/workspaces = %d: %s", recList.Code, recList.Body.String())
	}
	var snapB hub.NodeWorkspacesSnapshot
	if err := json.Unmarshal(recList.Body.Bytes(), &snapB); err != nil {
		t.Fatal(err)
	}
	if len(snapB.Workspaces) != 2 {
		t.Fatalf("expected 2 workspaces on mac-studio, got %+v", snapB)
	}

	// Idempotent add on bound project preserves project metadata on hubB.
	recDup := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recDup, newPeerProxyReq(http.MethodPost, "/api/node/workspaces?peerId=mac-studio", `{"path":"`+boundDirB+`","name":"Renamed Synced"}`, "tok-a"))
	if recDup.Code != http.StatusOK {
		t.Fatalf("proxied idempotent POST = %d: %s", recDup.Code, recDup.Body.String())
	}
	for _, ws := range hubB.Config().Node.Workspaces {
		if ws.ID == "bound-b" {
			if ws.Name != "Renamed Synced" || ws.ProjectID != "proj-sync" || ws.RootCommit != "abcdef0123456789abcdef0123456789abcdef01" || ws.AutoFastForward != "clean_current" {
				t.Fatalf("idempotent add corrupted bound workspace fields: %+v", ws)
			}
		}
	}

	// Deleting project-bound workspace MUST return HTTP 409 + code workspace_bound_to_project.
	recDelBound := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recDelBound, newPeerProxyReq(http.MethodDelete, "/api/node/workspaces/bound-b?peerId=mac-studio", "", "tok-a"))
	if recDelBound.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting bound workspace, got %d: %s", recDelBound.Code, recDelBound.Body.String())
	}
	var conflictBody map[string]any
	_ = json.Unmarshal(recDelBound.Body.Bytes(), &conflictBody)
	if conflictBody["code"] != protocol.ErrCodeWorkspaceBoundToProject {
		t.Fatalf("expected code=%s, got %+v", protocol.ErrCodeWorkspaceBoundToProject, conflictBody)
	}

	// Add new general folder on mac-studio via proxy, then evaluate fleet ownership and verify broadcast.
	recAddB := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recAddB, newPeerProxyReq(http.MethodPost, "/api/node/workspaces?peerId=mac-studio", `{"path":"`+addedDirB+`","name":"Added Remote"}`, "tok-a"))
	if recAddB.Code != http.StatusOK {
		t.Fatalf("proxied POST add = %d: %s", recAddB.Code, recAddB.Body.String())
	}
	var addedBResp struct {
		Workspace hub.NodeWorkspaceView `json:"workspace"`
	}
	_ = json.Unmarshal(recAddB.Body.Bytes(), &addedBResp)

	// Run evaluateFleetOwnership on srvA to probe srvB's /api/cluster/status.
	srvA.evaluateFleetOwnership(context.Background())

	// GET /api/devices with a scoped bot token MUST succeed and show both predator and mac-studio with general workspaces.
	scopedTok := hubA.IssueScopedToken(hub.ScopedTokenClaims{BotID: "assistant"})
	recDev := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recDev, newPeerProxyReq(http.MethodGet, "/api/devices", "", scopedTok))
	if recDev.Code != http.StatusOK {
		t.Fatalf("scoped GET /api/devices = %d: %s", recDev.Code, recDev.Body.String())
	}
	var devResp struct {
		Devices []DeviceViewDTO `json:"devices"`
	}
	if err := json.Unmarshal(recDev.Body.Bytes(), &devResp); err != nil {
		t.Fatal(err)
	}
	foundGeneralOnB := false
	foundAddedOnB := false
	for _, d := range devResp.Devices {
		if d.ID == "mac-studio" {
			if !d.Online {
				t.Fatalf("expected mac-studio online in /api/devices: %+v", d)
			}
			for _, ws := range d.Workspaces {
				if ws.ID == "general-b" && ws.ProjectID == "" {
					foundGeneralOnB = true
				}
				if ws.Path == addedDirB && ws.ProjectID == "" {
					foundAddedOnB = true
				}
			}
		}
	}
	if !foundGeneralOnB || !foundAddedOnB {
		t.Fatalf("expected general workspaces on mac-studio visible in /api/devices, got %+v", devResp.Devices)
	}

	// computer_use scoped token MUST be denied GET /api/devices.
	cuTok := hubA.IssueScopedToken(hub.ScopedTokenClaims{BotID: "assistant", Role: "computer_use", DeviceID: "mac-studio"})
	recCU := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recCU, newPeerProxyReq(http.MethodGet, "/api/devices", "", cuTok))
	if recCU.Code != http.StatusForbidden {
		t.Fatalf("computer_use GET /api/devices expected 403, got %d: %s", recCU.Code, recCU.Body.String())
	}

	// Scoped token MUST be denied mutating /api/node/workspaces and /api/node/workspaces/grant-once.
	recScopedPost := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recScopedPost, newPeerProxyReq(http.MethodPost, "/api/node/workspaces", `{"path":"`+localDirA+`"}`, scopedTok))
	if recScopedPost.Code != http.StatusForbidden {
		t.Fatalf("scoped POST /api/node/workspaces expected 403, got %d", recScopedPost.Code)
	}
	recScopedGrant := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recScopedGrant, newPeerProxyReq(http.MethodPost, "/api/node/workspaces/grant-once", `{"path":"`+localDirA+`"}`, scopedTok))
	if recScopedGrant.Code != http.StatusForbidden {
		t.Fatalf("scoped POST /api/node/workspaces/grant-once expected 403, got %d", recScopedGrant.Code)
	}

	// Admin POST /api/node/workspaces/grant-once via proxy succeeds and does not persist to bots.json.
	grantDirB := filepath.Join(realBaseB, "ephemeral-grant")
	if err := os.MkdirAll(grantDirB, 0o755); err != nil {
		t.Fatal(err)
	}
	recGrant := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recGrant, newPeerProxyReq(http.MethodPost, "/api/node/workspaces/grant-once?peerId=mac-studio", `{"path":"`+grantDirB+`","ttlSeconds":60}`, "tok-a"))
	if recGrant.Code != http.StatusOK {
		t.Fatalf("proxied POST grant-once = %d: %s", recGrant.Code, recGrant.Body.String())
	}
	rawCfgB, _ := os.ReadFile(hubB.Config().ConfigPath)
	if strings.Contains(string(rawCfgB), grantDirB) {
		t.Fatalf("grant-once must NOT persist to bots.json")
	}

	// Delete added general workspace on mac-studio via proxy succeeds.
	recDelGen := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recDelGen, newPeerProxyReq(http.MethodDelete, "/api/node/workspaces/"+addedBResp.Workspace.ID+"?peerId=mac-studio", "", "tok-a"))
	if recDelGen.Code != http.StatusOK {
		t.Fatalf("proxied DELETE general workspace = %d: %s", recDelGen.Code, recDelGen.Body.String())
	}

	// Delete local general workspace succeeds.
	recDelLocal := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recDelLocal, newPeerProxyReq(http.MethodDelete, "/api/node/workspaces/"+addResp.Workspace.ID, "", "tok-a"))
	if recDelLocal.Code != http.StatusOK {
		t.Fatalf("local DELETE workspace = %d: %s", recDelLocal.Code, recDelLocal.Body.String())
	}
	if len(hubA.ListNodeWorkspaces().Workspaces) != 0 {
		t.Fatalf("expected 0 local workspaces after delete, got %+v", hubA.ListNodeWorkspaces())
	}

	// 8. PUT /api/node/workspaces/policy: local, proxied Mesh peer, scoped 403, and GET /api/devices visibility.
	recScopedPol := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recScopedPol, newPeerProxyReq(http.MethodPut, "/api/node/workspaces/policy", `{"restrictWorkspaces":true}`, scopedTok))
	if recScopedPol.Code != http.StatusForbidden {
		t.Fatalf("scoped PUT /api/node/workspaces/policy expected 403, got %d: %s", recScopedPol.Code, recScopedPol.Body.String())
	}

	recLocalPol := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recLocalPol, newPeerProxyReq(http.MethodPut, "/api/node/workspaces/policy", `{"restrictWorkspaces":true}`, "tok-a"))
	if recLocalPol.Code != http.StatusOK {
		t.Fatalf("local PUT /api/node/workspaces/policy = %d: %s", recLocalPol.Code, recLocalPol.Body.String())
	}
	var localPolSnap hub.NodeWorkspacesSnapshot
	if err := json.Unmarshal(recLocalPol.Body.Bytes(), &localPolSnap); err != nil || !localPolSnap.RestrictWorkspaces {
		t.Fatalf("unexpected local policy snap: err=%v snap=%+v", err, localPolSnap)
	}
	if !hubA.RestrictWorkspaces() {
		t.Fatal("expected hubA.RestrictWorkspaces() == true")
	}

	recProxyPol := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recProxyPol, newPeerProxyReq(http.MethodPut, "/api/node/workspaces/policy?peerId=mac-studio", `{"restrictWorkspaces":true}`, "tok-a"))
	if recProxyPol.Code != http.StatusOK {
		t.Fatalf("proxied PUT /api/node/workspaces/policy = %d: %s", recProxyPol.Code, recProxyPol.Body.String())
	}
	var proxyPolSnap hub.NodeWorkspacesSnapshot
	if err := json.Unmarshal(recProxyPol.Body.Bytes(), &proxyPolSnap); err != nil || !proxyPolSnap.RestrictWorkspaces {
		t.Fatalf("unexpected proxied policy snap: err=%v snap=%+v", err, proxyPolSnap)
	}
	if !hubB.RestrictWorkspaces() {
		t.Fatal("expected hubB.RestrictWorkspaces() == true after proxy PUT")
	}

	// Verify GET /api/devices reflects restrictWorkspaces=true for both self and proxied peer.
	recDevsAfter := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recDevsAfter, newPeerProxyReq(http.MethodGet, "/api/devices", "", scopedTok))
	if recDevsAfter.Code != http.StatusOK {
		t.Fatalf("GET /api/devices after policy update = %d", recDevsAfter.Code)
	}
	var devsAfter struct {
		Devices []DeviceViewDTO `json:"devices"`
	}
	if err := json.Unmarshal(recDevsAfter.Body.Bytes(), &devsAfter); err != nil {
		t.Fatalf("decode /api/devices: %v", err)
	}
	for _, d := range devsAfter.Devices {
		if (d.ID == "predator" || d.ID == "mac-studio") && !d.RestrictWorkspaces {
			t.Fatalf("expected device %q to report restrictWorkspaces=true, got %+v", d.ID, d)
		}
	}

	// Avoid unused import warnings if time isn't referenced above.
	_ = time.Second
}

func TestHandleNodeCallWorkspaceAuthApprovalAndRetryWS(t *testing.T) {
	base := t.TempDir()
	realBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		realBase = base
	}
	unauthDir := filepath.Join(realBase, "unauth-ws-dir")
	if err := os.MkdirAll(unauthDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(unauthDir, "hello.txt")
	if err := os.WriteFile(secretFile, []byte("from-remote-ws"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv, h := newPeerProxyTestNode(t, "hub-main", "tok-main", false, nil)
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	agent := node.NewAgent(node.AgentOptions{
		NodeID:      "ws-laptop",
		Name:        "WS Laptop",
		BaseURL:     ts.URL,
		Token:       "tok-main",
		Permissions: []string{node.PermFiles, node.PermExec, node.PermAgent},
		Enabled:     true,
	})
	defer agent.Close()

	// Wait for WS node to connect.
	waitCond := func(timeout time.Duration, pred func() bool) bool {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			if pred() {
				return true
			}
			select {
			case <-timer.C:
				return false
			case <-ticker.C:
			}
		}
	}
	if !waitCond(5*time.Second, func() bool {
		info, ok := h.Nodes().Get("ws-laptop")
		return ok && info.Connected
	}) {
		t.Fatal("WS node ws-laptop failed to connect in time")
	}

	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "assistant"})

	// 0. By default (restrictWorkspaces=false, bot permissionMode=auto), file_read on any valid dir succeeds directly without approval!
	{
		recOpen := httptest.NewRecorder()
		body := `{"action":"file_read","args":{"path":"` + secretFile + `"}}`
		srv.srv.Handler.ServeHTTP(recOpen, newPeerProxyReq(http.MethodPost, "/api/nodes/ws-laptop/call", body, scopedTok))
		if recOpen.Code != http.StatusOK || !strings.Contains(recOpen.Body.String(), "from-remote-ws") {
			t.Fatalf("expected unrestricted auto file_read to succeed directly, got status=%d body=%s", recOpen.Code, recOpen.Body.String())
		}
	}

	// Toggle restrictWorkspaces=true via PUT /api/node/workspaces/policy?peerId=ws-laptop (legacy WS RPC).
	{
		recPol := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(recPol, newPeerProxyReq(http.MethodPut, "/api/node/workspaces/policy?peerId=ws-laptop", `{"restrictWorkspaces":true}`, "tok-main"))
		if recPol.Code != http.StatusOK {
			t.Fatalf("PUT /api/node/workspaces/policy?peerId=ws-laptop = %d: %s", recPol.Code, recPol.Body.String())
		}
		var snap hub.NodeWorkspacesSnapshot
		if err := json.Unmarshal(recPol.Body.Bytes(), &snap); err != nil || !snap.RestrictWorkspaces {
			t.Fatalf("expected RestrictWorkspaces=true in WS policy snap, got err=%v snap=%+v", err, snap)
		}
		if !agent.RestrictWorkspaces() {
			t.Fatal("expected WS agent RestrictWorkspaces() == true")
		}
	}

	// 1. With restrictWorkspaces=true, interactive file_read on unauthorized dir -> approval card -> allow_once -> retries and succeeds!
	type callResult struct {
		code int
		body string
	}
	resCh := make(chan callResult, 1)
	go func() {
		rec := httptest.NewRecorder()
		body := `{"action":"file_read","args":{"path":"` + secretFile + `"}}`
		srv.srv.Handler.ServeHTTP(rec, newPeerProxyReq(http.MethodPost, "/api/nodes/ws-laptop/call", body, scopedTok))
		resCh <- callResult{code: rec.Code, body: rec.Body.String()}
	}()

	var apID string
	if !waitCond(5*time.Second, func() bool {
		for _, ap := range h.ListApprovals("") {
			if ap.Kind == hub.WorkspaceAuthApprovalKind {
				apID = ap.ID
				return true
			}
		}
		return false
	}) {
		t.Fatal("expected workspace_auth approval card for interactive handleNodeCall")
	}
	if _, err := h.ReplyApproval(apID, "allow_once", "allow_once", ""); err != nil {
		t.Fatalf("ReplyApproval failed: %v", err)
	}
	got := <-resCh
	if got.code != http.StatusOK || !strings.Contains(got.body, "from-remote-ws") {
		t.Fatalf("expected file_read to succeed after allow_once, got status=%d body=%s", got.code, got.body)
	}

	// 2. Second call (one-shot grant was consumed) -> reject -> returns clear error with Settings guidance.
	resCh2 := make(chan callResult, 1)
	go func() {
		rec := httptest.NewRecorder()
		body := `{"action":"file_read","args":{"path":"` + secretFile + `"}}`
		srv.srv.Handler.ServeHTTP(rec, newPeerProxyReq(http.MethodPost, "/api/nodes/ws-laptop/call", body, scopedTok))
		resCh2 <- callResult{code: rec.Code, body: rec.Body.String()}
	}()

	apID2 := ""
	if !waitCond(5*time.Second, func() bool {
		for _, ap := range h.ListApprovals("") {
			if ap.Kind == hub.WorkspaceAuthApprovalKind {
				apID2 = ap.ID
				return true
			}
		}
		return false
	}) {
		t.Fatal("expected second workspace_auth approval card after one-shot grant consumed")
	}
	if _, err := h.ReplyApproval(apID2, "reject", "reject", "denied"); err != nil {
		t.Fatalf("ReplyApproval reject failed: %v", err)
	}
	got2 := <-resCh2
	var res2 node.Result
	if err := json.Unmarshal([]byte(got2.body), &res2); err != nil {
		t.Fatalf("decode reject response: %v (body=%s)", err, got2.body)
	}
	if res2.OK || !strings.Contains(res2.Error, "Settings -> Devices -> WS Laptop -> Authorized Folders") || !strings.Contains(res2.Error, "denied") {
		t.Fatalf("expected clear Settings guidance on reject, got status=%d res=%+v", got2.code, res2)
	}
}

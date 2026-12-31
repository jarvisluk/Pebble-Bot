package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jarvisluk/pebble-kit/pairing"
)

func newPeerProxyTestNode(t *testing.T, hostID, apiToken string, enableSnapshots bool, peers []config.SyncPeerConfig) (*HTTPServer, *hub.Hub) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"bots":[{"id":"assistant","name":"Assistant"}]}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var snapCfg *config.ConfigHistoryConfig
	if enableSnapshots {
		tr := true
		snapCfg = &config.ConfigHistoryConfig{Enabled: &tr}
	}
	cfg := &config.HubConfig{
		ProjectRoot:   dir,
		ConfigPath:    cfgPath,
		StateFile:     filepath.Join(dir, "state", "hub.db"),
		SharedDir:     filepath.Join(dir, "workspaces", "_shared"),
		Node:          &config.NodeConfig{ID: hostID, Name: hostID},
		Sync:          &config.SyncConfig{Peers: peers},
		HTTP:          config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: apiToken},
		ConfigHistory: snapCfg,
		Bots: []config.BotConfig{
			{ID: "assistant", Name: "Assistant", Workspace: filepath.Join(dir, "workspaces", "assistant")},
		},
	}
	msgs, err := state.NewMessageStore(filepath.Join(dir, "messages"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewDefaultRegistry(cfg)
	h := hub.New(cfg, st, msgs, reg)
	t.Cleanup(func() { h.Close() })

	srv := NewHTTPServer(h, cfg.HTTP)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv, h
}

func newPeerProxyReq(method, target, body, token string) *http.Request {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, target, nil)
	}
	r.Host = "127.0.0.1:3789"
	r.RemoteAddr = "127.0.0.1:54321"
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func TestPeerProxySecurityAndRouting(t *testing.T) {
	// 1. Stand up a mock remote peer to verify header/cookie/401/PIN/scope/loop invariants.
	var lastForwardedHeader string
	var lastOwnerPIN string
	var lastScopeQuery string
	var return401 atomic.Bool

	remoteMux := http.NewServeMux()
	remoteMux.HandleFunc("POST /api/tailcat", func(w http.ResponseWriter, r *http.Request) {
		lastForwardedHeader = r.Header.Get(headerPeerForwarded)
		if return401.Load() {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "pebble_auth", Value: "remote-cookie-must-be-stripped", Path: "/"})
		writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "host": "remote-peer"})
	})
	remoteMux.HandleFunc("GET /api/tailcat/qr.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	})
	remoteMux.HandleFunc("DELETE /api/debug/logs", func(w http.ResponseWriter, r *http.Request) {
		lastScopeQuery = r.URL.Query().Get("scope")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleared": "remote"})
	})
	remoteMux.HandleFunc("POST /api/vault/config", func(w http.ResponseWriter, r *http.Request) {
		lastOwnerPIN = pairing.OwnerPINFromRequest(r)
		if lastOwnerPIN == "" {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "owner PIN required", "code": "owner_auth_pin_required"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"externalAgentEnabled": true})
	})

	remoteSrv := httptest.NewServer(remoteMux)
	defer remoteSrv.Close()

	srvA, hubA := newPeerProxyTestNode(t, "host-a", "admin-tok-a", false, []config.SyncPeerConfig{
		{ID: "host-b", Label: "Host B", URL: remoteSrv.URL, Token: "peer-tok-b"},
	})
	hubA.DiagLogs().Append(diaglog.Entry{Level: "info", Source: "peer", SourceID: "host-a", Category: "test", Message: "local-log-must-stay"})

	// A. POST /api/tailcat?peerId=host-b strips upstream Set-Cookie and injects X-Pebble-Forwarded: 1.
	req := newPeerProxyReq(http.MethodPost, "/api/tailcat?peerId=host-b", `{"enabled":true}`, "admin-tok-a")
	rec := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("proxied POST /api/tailcat = %d body=%s", rec.Code, rec.Body.String())
	}
	if lastForwardedHeader != "1" {
		t.Fatalf("expected X-Pebble-Forwarded=1 on upstream, got %q", lastForwardedHeader)
	}
	if cookies := rec.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("expected Set-Cookie stripped from proxied response, got %+v", cookies)
	}

	// B. Binary QR PNG passes through with image/png Content-Type.
	reqQR := newPeerProxyReq(http.MethodGet, "/api/tailcat/qr.png?peerId=host-b", "", "admin-tok-a")
	recQR := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recQR, reqQR)
	if recQR.Code != http.StatusOK || recQR.Header().Get("Content-Type") != "image/png" || !bytes.HasPrefix(recQR.Body.Bytes(), []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("unexpected proxied QR response: code=%d ct=%q len=%d", recQR.Code, recQR.Header().Get("Content-Type"), recQR.Body.Len())
	}

	// C. Upstream 401 maps to 502 peer_auth_failed so clients are NOT logged out.
	return401.Store(true)
	req401 := newPeerProxyReq(http.MethodPost, "/api/tailcat?peerId=host-b", `{"enabled":true}`, "admin-tok-a")
	rec401 := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(rec401, req401)
	if rec401.Code != http.StatusBadGateway || !strings.Contains(rec401.Body.String(), "peer_auth_failed") {
		t.Fatalf("expected 502 peer_auth_failed on upstream 401, got %d %s", rec401.Code, rec401.Body.String())
	}
	return401.Store(false)

	// D. Loop guard rejects already-forwarded request targeting another peer.
	reqLoop := newPeerProxyReq(http.MethodPost, "/api/tailcat?peerId=host-b", `{"enabled":true}`, "admin-tok-a")
	reqLoop.Header.Set(headerPeerForwarded, "1")
	recLoop := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recLoop, reqLoop)
	if recLoop.Code != http.StatusBadRequest || !strings.Contains(recLoop.Body.String(), "peer_forward_loop") {
		t.Fatalf("expected 400 peer_forward_loop, got %d %s", recLoop.Code, recLoop.Body.String())
	}

	// E. Scoped bot token cannot proxy to remote host.
	botTok := hubA.IssueScopedToken(hub.ScopedTokenClaims{BotID: "assistant", Role: "worker"})
	reqScoped := newPeerProxyReq(http.MethodGet, "/api/settings?peerId=host-b", "", botTok)
	recScoped := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recScoped, reqScoped)
	if recScoped.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for scoped token peer proxy, got %d %s", recScoped.Code, recScoped.Body.String())
	}

	// F. POST /api/update/apply?peerId=host-b rejects localPath.
	reqLocalPath := newPeerProxyReq(http.MethodPost, "/api/update/apply?peerId=host-b", `{"localPath":"/tmp/evil.tar.gz"}`, "admin-tok-a")
	recLocalPath := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recLocalPath, reqLocalPath)
	if recLocalPath.Code != http.StatusForbidden || !strings.Contains(recLocalPath.Body.String(), "local_update_forbidden") {
		t.Fatalf("expected 403 local_update_forbidden for proxied localPath, got %d %s", recLocalPath.Code, recLocalPath.Body.String())
	}

	// G. POST /api/vault/config?peerId=host-b forwards X-Pebble-Owner-PIN.
	reqNoPIN := newPeerProxyReq(http.MethodPost, "/api/vault/config?peerId=host-b", `{"externalAgentEnabled":true}`, "admin-tok-a")
	recNoPIN := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recNoPIN, reqNoPIN)
	if recNoPIN.Code != http.StatusForbidden || !strings.Contains(recNoPIN.Body.String(), "owner_auth_pin_required") {
		t.Fatalf("expected 403 owner_auth_pin_required without PIN, got %d %s", recNoPIN.Code, recNoPIN.Body.String())
	}
	reqWithPIN := newPeerProxyReq(http.MethodPost, "/api/vault/config?peerId=host-b", `{"externalAgentEnabled":true}`, "admin-tok-a")
	reqWithPIN.Header.Set(pairing.HeaderOwnerPIN, "654321")
	recWithPIN := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recWithPIN, reqWithPIN)
	if recWithPIN.Code != http.StatusOK || lastOwnerPIN != "654321" {
		t.Fatalf("expected 200 with forwarded owner PIN, got code=%d pin=%q body=%s", recWithPIN.Code, lastOwnerPIN, recWithPIN.Body.String())
	}

	// H. DELETE /api/debug/logs?peerId=host-b clears ONLY remote with scope=local; local logs stay intact.
	reqClear := newPeerProxyReq(http.MethodDelete, "/api/debug/logs?peerId=host-b", "", "admin-tok-a")
	recClear := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recClear, reqClear)
	if recClear.Code != http.StatusOK || lastScopeQuery != "local" {
		t.Fatalf("expected proxied DELETE /api/debug/logs with scope=local, got code=%d scope=%q", recClear.Code, lastScopeQuery)
	}
	if gotLogs := hubA.DiagLogs().Query(diaglog.QueryFilter{Limit: 10}); len(gotLogs.Entries) == 0 {
		t.Fatal("expected host-a local logs preserved when clearing peer host-b")
	}
}

func TestPatchClusterHostRenameAndRemoteVaultPINAndDesktopReset(t *testing.T) {
	t.Setenv(pairing.EnvOwnerPIN, "998877")

	srvB, hubB := newPeerProxyTestNode(t, "host-b", "tok-b", false, nil)
	tsB := httptest.NewServer(srvB.srv.Handler)
	defer tsB.Close()

	srvA, hubA := newPeerProxyTestNode(t, "host-a", "tok-a", false, []config.SyncPeerConfig{
		{ID: "host-b", Label: "Host B", URL: tsB.URL, Token: "tok-b"},
	})

	// 1. Rename local host via PATCH /api/cluster/hosts/local.
	reqLocal := newPeerProxyReq(http.MethodPatch, "/api/cluster/hosts/local", `{"name":"Mac Studio Main","priorityTier":"primary","priorityWeight":100}`, "tok-a")
	recLocal := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recLocal, reqLocal)
	if recLocal.Code != http.StatusOK {
		t.Fatalf("PATCH local host = %d %s", recLocal.Code, recLocal.Body.String())
	}
	if ns := hubA.NodeSettings(); ns.Name != "Mac Studio Main" || ns.PriorityTier != "primary" || ns.PriorityWeight != 100 {
		t.Fatalf("unexpected local node settings after patch: %+v", ns)
	}

	// 2. Rename remote peer host via PATCH /api/cluster/hosts/host-b.
	reqRemote := newPeerProxyReq(http.MethodPatch, "/api/cluster/hosts/host-b", `{"name":"Predator GPU","priorityTier":"standard","priorityWeight":50}`, "tok-a")
	recRemote := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recRemote, reqRemote)
	if recRemote.Code != http.StatusOK {
		t.Fatalf("PATCH remote host = %d %s", recRemote.Code, recRemote.Body.String())
	}
	if ns := hubB.NodeSettings(); ns.Name != "Predator GPU" || ns.PriorityTier != "standard" || ns.PriorityWeight != 50 {
		t.Fatalf("unexpected remote node settings after patch: %+v", ns)
	}

	// 3. Real end-to-end remote POST /api/vault/config?peerId=host-b (toggling externalAgentEnabled: false):
	//    without PIN -> immediate 403 owner_auth_pin_required; with PIN -> 200 OK.
	reqVaultNoPIN := newPeerProxyReq(http.MethodPost, "/api/vault/config?peerId=host-b", `{"externalAgentEnabled":false}`, "tok-a")
	recVaultNoPIN := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recVaultNoPIN, reqVaultNoPIN)
	if recVaultNoPIN.Code != http.StatusForbidden || !strings.Contains(recVaultNoPIN.Body.String(), "owner_auth_pin_required") {
		t.Fatalf("expected real remote vault config without PIN -> 403 owner_auth_pin_required, got %d %s", recVaultNoPIN.Code, recVaultNoPIN.Body.String())
	}

	reqVaultPIN := newPeerProxyReq(http.MethodPost, "/api/vault/config?peerId=host-b", `{"externalAgentEnabled":false}`, "tok-a")
	reqVaultPIN.Header.Set(pairing.HeaderOwnerPIN, "998877")
	recVaultPIN := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recVaultPIN, reqVaultPIN)
	if recVaultPIN.Code != http.StatusOK {
		t.Fatalf("expected real remote vault config with valid PIN -> 200, got %d %s", recVaultPIN.Code, recVaultPIN.Body.String())
	}

	// 4. Remote POST /api/desktop/reset?peerId=host-b executes DesktopResetFunc on target host.
	prevReset := DesktopResetFunc
	var resetCalled atomic.Int32
	DesktopResetFunc = func() { resetCalled.Add(1) }
	t.Cleanup(func() { DesktopResetFunc = prevReset })

	reqReset := newPeerProxyReq(http.MethodPost, "/api/desktop/reset?peerId=host-b", "", "tok-a")
	recReset := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recReset, reqReset)
	if recReset.Code != http.StatusOK || resetCalled.Load() != 1 {
		t.Fatalf("expected proxied desktop reset 200/1, got code=%d called=%d body=%s", recReset.Code, resetCalled.Load(), recReset.Body.String())
	}
}

func TestConfigSnapshotImpactMetadataAndDryRunRollback(t *testing.T) {
	t.Parallel()

	srv, h := newPeerProxyTestNode(t, "host-snap", "tok-snap", true, nil)

	// Record initial snapshot (1 bot: assistant, default quota alerts disabled).
	entry1, _, err := h.RecordConfigSnapshotNow(context.Background(), "manual", "test", "baseline")
	if err != nil || entry1.Rev == "" {
		t.Fatalf("RecordConfigSnapshotNow baseline: rev=%q err=%v", entry1.Rev, err)
	}

	// Mutate global state: add a new bot, enable quota alerts, change MCP deny.
	if _, err := h.CreateBot(hub.CreateBotRequest{ID: "coder", Name: "Coder"}); err != nil {
		t.Fatalf("CreateBot coder: %v", err)
	}
	qa := state.DefaultQuotaAlertsConfig()
	qa.Enabled = true
	if err := h.SetQuotaAlertsConfig(qa); err != nil {
		t.Fatalf("SetQuotaAlertsConfig: %v", err)
	}
	if err := h.SetGlobalMCPServerEnabled("http:0123456789abcdef", false); err != nil {
		t.Fatalf("SetGlobalMCPServerEnabled: %v", err)
	}

	// 1. GET /api/config/snapshots exposes rollbackScope=global and rollbackPropagatesToMesh=true.
	reqList := newPeerProxyReq(http.MethodGet, "/api/config/snapshots", "", "tok-snap")
	recList := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("GET /api/config/snapshots = %d %s", recList.Code, recList.Body.String())
	}
	var listResp hub.ConfigSnapshotStatus
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal snapshots list: %v", err)
	}
	if listResp.RollbackScope != "global" || !listResp.RollbackPropagatesToMesh || listResp.OnlinePeerCount < 1 {
		t.Fatalf("unexpected snapshot list impact metadata: %+v", listResp)
	}

	// 2. GET /api/config/snapshots/{rev}/diff reports impact with willDeleteBots=["coder"] and globalFieldsChanged including quotaAlerts & mcpPolicy.
	reqDiff := newPeerProxyReq(http.MethodGet, "/api/config/snapshots/"+entry1.Rev+"/diff", "", "tok-snap")
	recDiff := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(recDiff, reqDiff)
	if recDiff.Code != http.StatusOK {
		t.Fatalf("GET diff = %d %s", recDiff.Code, recDiff.Body.String())
	}
	var diffResp hub.ConfigSnapshotDiff
	if err := json.Unmarshal(recDiff.Body.Bytes(), &diffResp); err != nil {
		t.Fatalf("unmarshal diff: %v", err)
	}
	imp := diffResp.Impact
	if imp.Scope != "global" || !imp.PropagatesToMesh || len(imp.WillDeleteBots) != 1 || imp.WillDeleteBots[0] != "coder" {
		t.Fatalf("unexpected diff impact: %+v", imp)
	}
	hasField := func(list []string, want string) bool {
		for _, v := range list {
			if v == want {
				return true
			}
		}
		return false
	}
	if !hasField(imp.GlobalFieldsChanged, "quotaAlerts") || !hasField(imp.GlobalFieldsChanged, "mcpPolicy") {
		t.Fatalf("expected quotaAlerts and mcpPolicy in globalFieldsChanged, got %v", imp.GlobalFieldsChanged)
	}
	if !hasField(imp.LocalFieldsPreserved, "node") || !hasField(imp.LocalFieldsPreserved, "localSecrets") {
		t.Fatalf("expected localFieldsPreserved to list node & localSecrets, got %v", imp.LocalFieldsPreserved)
	}

	// 3. POST /api/config/snapshots/{rev}/rollback with dryRun=true returns identical top-level impact.
	reqDry := newPeerProxyReq(http.MethodPost, "/api/config/snapshots/"+entry1.Rev+"/rollback", `{"dryRun":true}`, "tok-snap")
	recDry := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(recDry, reqDry)
	if recDry.Code != http.StatusOK {
		t.Fatalf("POST dryRun rollback = %d %s", recDry.Code, recDry.Body.String())
	}
	var dryResp hub.ConfigRollbackResult
	if err := json.Unmarshal(recDry.Body.Bytes(), &dryResp); err != nil {
		t.Fatalf("unmarshal dryRun rollback: %v", err)
	}
	if dryResp.Applied || !dryResp.DryRun || dryResp.Impact.Scope != "global" || len(dryResp.Impact.WillDeleteBots) != 1 || dryResp.Impact.WillDeleteBots[0] != "coder" {
		t.Fatalf("unexpected dryRun rollback impact: %+v", dryResp)
	}
}

func TestHostSettingsLocalAndRemoteProxy(t *testing.T) {
	srvB, hubB := newPeerProxyTestNode(t, "host-b", "tok-b", false, nil)
	tsB := httptest.NewServer(srvB.srv.Handler)
	defer tsB.Close()

	srvA, hubA := newPeerProxyTestNode(t, "host-a", "tok-a", false, []config.SyncPeerConfig{
		{ID: "host-b", Label: "Host B", URL: tsB.URL, Token: "tok-b"},
	})

	// 1. Local GET /api/host/settings returns host-a identity and settings.
	recLocal := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recLocal, newPeerProxyReq(http.MethodGet, "/api/host/settings", "", "tok-a"))
	if recLocal.Code != http.StatusOK {
		t.Fatalf("local GET /api/host/settings = %d %s", recLocal.Code, recLocal.Body.String())
	}
	var localResp hostSettingsResponse
	if err := json.Unmarshal(recLocal.Body.Bytes(), &localResp); err != nil {
		t.Fatalf("unmarshal local host settings: %v", err)
	}
	if !localResp.IsSelf || localResp.HostID != "host-a" {
		t.Fatalf("unexpected local host settings: %+v", localResp)
	}

	// 2. Remote GET /api/host/settings?peerId=host-b proxies to host-b.
	recRemote := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recRemote, newPeerProxyReq(http.MethodGet, "/api/host/settings?peerId=host-b", "", "tok-a"))
	if recRemote.Code != http.StatusOK {
		t.Fatalf("remote GET /api/host/settings = %d %s", recRemote.Code, recRemote.Body.String())
	}
	var remoteResp hostSettingsResponse
	if err := json.Unmarshal(recRemote.Body.Bytes(), &remoteResp); err != nil {
		t.Fatalf("unmarshal remote host settings: %v", err)
	}
	if remoteResp.IsSelf || remoteResp.HostID != "host-b" {
		t.Fatalf("unexpected remote host settings: %+v", remoteResp)
	}

	// 3. Remote PATCH /api/host/settings?peerId=host-b updates node, desktop, intranet, and localEmbedPrefs on host-b only.
	patchBody := `{"node":{"name":"Predator Remote","priorityTier":"primary","priorityWeight":88,"maxPermissionMode":"ask"},"desktop":{"allowPeerView":false,"allowPeerControl":false},"intranet":{"allowPeerAccess":false},"localEmbedPrefs":{"idleTimeoutSec":600}}`
	recPatch := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recPatch, newPeerProxyReq(http.MethodPatch, "/api/host/settings?peerId=host-b", patchBody, "tok-a"))
	if recPatch.Code != http.StatusOK {
		t.Fatalf("remote PATCH /api/host/settings = %d %s", recPatch.Code, recPatch.Body.String())
	}
	var patched hostSettingsResponse
	if err := json.Unmarshal(recPatch.Body.Bytes(), &patched); err != nil {
		t.Fatalf("unmarshal patched host settings: %v", err)
	}
	if patched.Name != "Predator Remote" || patched.Node.PriorityTier != "primary" || patched.Node.PriorityWeight != 88 || patched.Node.MaxPermissionMode != "ask" {
		t.Fatalf("unexpected patched remote node: %+v", patched.Node)
	}
	if patched.Desktop.AllowPeerView || patched.Desktop.AllowPeerControl || patched.Intranet.AllowPeerAccess {
		t.Fatalf("unexpected patched desktop/intranet: desktop=%+v intranet=%+v", patched.Desktop, patched.Intranet)
	}
	if patched.LocalEmbedPrefs.IdleTimeoutSec != 600 {
		t.Fatalf("unexpected patched localEmbedPrefs: %+v", patched.LocalEmbedPrefs)
	}
	if gotA := hubA.NodeSettings().Name; gotA == "Predator Remote" {
		t.Fatalf("remote patch leaked to host-a: %q", gotA)
	}
	if gotB := hubB.NodeSettings().Name; gotB != "Predator Remote" {
		t.Fatalf("host-b name not updated: %q", gotB)
	}
}

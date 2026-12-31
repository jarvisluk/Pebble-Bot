package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestHTTPHarnessQuotasEndpoint(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	rawCfg := `{"defaultHarness":"opencode","bots":[{"id":"assistant","name":"Assistant","workspace":"` + dir + `","harness":"opencode"}]}`
	tbMust(t, os.WriteFile(cfgPath, []byte(rawCfg), 0o600))
	cfg := &config.HubConfig{
		ConfigPath:     cfgPath,
		DefaultHarness: "opencode",
		HTTP:           config.HTTPConfig{APIToken: "admin-tok"},
		Bots:           []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "opencode"}},
	}
	reg := harness.NewDefaultRegistry(cfg)
	h := hub.New(cfg, nil, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, cfg.HTTP)
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	req := tbVal(http.NewRequest(http.MethodGet, ts.URL+"/api/harnesses/quota?harness=opencode", nil))(t)
	req.Header.Set("Authorization", "Bearer admin-tok")
	resp := tbVal(http.DefaultClient.Do(req))(t)
	defer resp.Body.Close()
	tbFailIf(t, resp.StatusCode != http.StatusOK, "expected 200, got %d", resp.StatusCode)

	var out harnessQuotasResponse
	tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
	tbFailIf(t, out.FetchedAt == "", "expected non-empty fetchedAt")
	tbFailIf(t, out.PeerID == "" || out.PeerID == "local", "expected canonical self peerId, got %q", out.PeerID)
	tbFailIf(t, out.PeerName == "" || out.PeerName == "This Device" || out.PeerName == "local", "expected real self peerName, got %q", out.PeerName)
	tbFailIf(t, len(out.Quotas) != 1, "expected 1 quota entry, got %d", len(out.Quotas))
	tbFailIf(t, out.Quotas[0].HarnessID != "opencode", "expected opencode, got %q", out.Quotas[0].HarnessID)
	tbFailIf(t, out.Quotas[0].Status == "", "expected non-empty quota status")
	tbFailIf(t, out.Quotas[0].PeerID != out.PeerID || out.Quotas[0].PeerName != out.PeerName, "expected quota item peer identity %q/%q, got %q/%q", out.PeerID, out.PeerName, out.Quotas[0].PeerID, out.Quotas[0].PeerName)

	// Unified Mesh queries for self peer (self peerId, host:<selfID>, and legacy "local" alias) must all resolve identically.
	for _, queryPeer := range []string{out.PeerID, "host:" + out.PeerID, "local"} {
		qReq := tbVal(http.NewRequest(http.MethodGet, ts.URL+"/api/harnesses/quota?harness=opencode&peerId="+queryPeer, nil))(t)
		qReq.Header.Set("Authorization", "Bearer admin-tok")
		qResp := tbVal(http.DefaultClient.Do(qReq))(t)
		tbFailIf(t, qResp.StatusCode != http.StatusOK, "peerId=%q expected 200, got %d", queryPeer, qResp.StatusCode)
		var qOut harnessQuotasResponse
		tbMust(t, json.NewDecoder(qResp.Body).Decode(&qOut))
		qResp.Body.Close()
		tbFailIf(t, qOut.PeerID != out.PeerID || qOut.PeerName != out.PeerName, "peerId=%q expected %q/%q, got %q/%q", queryPeer, out.PeerID, out.PeerName, qOut.PeerID, qOut.PeerName)
	}
}

func TestHTTPHarnessQuotasRemotePeerRouting(t *testing.T) {
	peerDir := t.TempDir()
	peerCfgPath := filepath.Join(peerDir, "bots.json")
	tbMust(t, os.WriteFile(peerCfgPath, []byte(`{"defaultHarness":"opencode","bots":[{"id":"assistant","name":"Assistant","workspace":"`+peerDir+`","harness":"opencode"}]}`), 0o600))
	peerCfg := &config.HubConfig{
		ConfigPath:     peerCfgPath,
		DefaultHarness: "opencode",
		HTTP:           config.HTTPConfig{APIToken: "peer-tok"},
		Node:           &config.NodeConfig{ID: "mac-mini", Name: "Mac mini"},
		Bots:           []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: peerDir, Harness: "opencode"}},
	}
	peerHub := hub.New(peerCfg, nil, nil, harness.NewDefaultRegistry(peerCfg))
	defer peerHub.Close()
	peerSrv := NewHTTPServer(peerHub, peerCfg.HTTP)
	peerTS := httptest.NewServer(peerSrv.srv.Handler)
	defer peerTS.Close()

	localDir := t.TempDir()
	localCfgPath := filepath.Join(localDir, "bots.json")
	tbMust(t, os.WriteFile(localCfgPath, []byte(`{"defaultHarness":"opencode","bots":[{"id":"assistant","name":"Assistant","workspace":"`+localDir+`","harness":"opencode"}]}`), 0o600))
	localCfg := &config.HubConfig{
		ConfigPath:     localCfgPath,
		DefaultHarness: "opencode",
		HTTP:           config.HTTPConfig{APIToken: "local-tok"},
		Node:           &config.NodeConfig{ID: "macbook-pro", Name: "MacBook Pro"},
		Sync:           &config.SyncConfig{Peers: []config.SyncPeerConfig{{ID: "mac-mini", Label: "Mac mini", URL: peerTS.URL, Token: "peer-tok"}}},
		Bots:           []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: localDir, Harness: "opencode"}},
	}
	localHub := hub.New(localCfg, nil, nil, harness.NewDefaultRegistry(localCfg))
	defer localHub.Close()
	localSrv := NewHTTPServer(localHub, localCfg.HTTP)
	localTS := httptest.NewServer(localSrv.srv.Handler)
	defer localTS.Close()

	for _, qp := range []string{"mac-mini", "host:mac-mini"} {
		req := tbVal(http.NewRequest(http.MethodGet, localTS.URL+"/api/harnesses/quota?harness=opencode&peerId="+qp, nil))(t)
		req.Header.Set("Authorization", "Bearer local-tok")
		resp := tbVal(http.DefaultClient.Do(req))(t)
		tbFailIf(t, resp.StatusCode != http.StatusOK, "remote peerId=%q expected 200, got %d", qp, resp.StatusCode)
		var out harnessQuotasResponse
		tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
		resp.Body.Close()
		tbFailIf(t, out.PeerID != "mac-mini" && out.PeerID != peerHub.HostID(), "unexpected remote peerId=%q", out.PeerID)
		tbFailIf(t, out.PeerName != "Mac mini", "expected remote peerName Mac mini, got %q", out.PeerName)
		tbFailIf(t, len(out.Quotas) != 1 || out.Quotas[0].PeerName != "Mac mini", "expected quota item peerName Mac mini, got %+v", out.Quotas)
	}

	// Verify accountAliases are attached on both local and remote /api/harnesses/quota responses
	// without breaking backward-compatible fields.
	qaCfg := state.DefaultQuotaAlertsConfig()
	qaCfg.AccountAliases = map[string]string{
		"macbook-pro:claude": "Work Claude",
		"mac-mini:claude":    "Work Claude",
	}
	tbMust(t, localHub.SetQuotaAlertsConfig(qaCfg))

	for _, ep := range []string{"/api/harnesses/quota?harness=opencode", "/api/harnesses/quota?harness=opencode&peerId=mac-mini"} {
		req := tbVal(http.NewRequest(http.MethodGet, localTS.URL+ep, nil))(t)
		req.Header.Set("Authorization", "Bearer local-tok")
		resp := tbVal(http.DefaultClient.Do(req))(t)
		tbFailIf(t, resp.StatusCode != http.StatusOK, "%s expected 200, got %d", ep, resp.StatusCode)
		var out harnessQuotasResponse
		tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
		resp.Body.Close()
		tbFailIf(t, out.AccountAliases["macbook-pro:claude"] != "Work Claude" || out.AccountAliases["mac-mini:claude"] != "Work Claude",
			"%s expected accountAliases propagated, got %+v", ep, out.AccountAliases)
		tbFailIf(t, len(out.Quotas) != 1, "%s expected backward-compatible quotas list", ep)
	}
}

package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestQuotaAlertsRoutesAuthAndValidation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	rawCfg := `{"defaultHarness":"opencode","bots":[{"id":"assistant","name":"Assistant","workspace":"` + dir + `","harness":"opencode"}]}`
	tbMust(t, os.WriteFile(cfgPath, []byte(rawCfg), 0o600))
	st, err := state.NewStore(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	cfg := &config.HubConfig{
		ConfigPath:     cfgPath,
		DefaultHarness: "opencode",
		HTTP:           config.HTTPConfig{APIToken: "admin-secret"},
		Bots:           []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "opencode"}},
	}
	reg := harness.NewDefaultRegistry(cfg)
	h := hub.New(cfg, st, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, cfg.HTTP)
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	// Scoped non-chief token must be denied (not in scopedTokenAllowsRequest whitelist).
	worker := authPrincipal{Kind: principalScoped, BotID: "worker-1", CanManageBots: false, IsChief: false}
	for _, ep := range []struct{ method, path string }{
		{http.MethodGet, "/api/harnesses/quota/alerts/config"},
		{http.MethodPut, "/api/harnesses/quota/alerts/config"},
		{http.MethodPost, "/api/harnesses/quota/alerts/test"},
	} {
		if scopedTokenAllowsRequest(worker, ep.method, ep.path) {
			t.Fatalf("scoped non-chief token must NOT be allowed on %s %s", ep.method, ep.path)
		}
	}

	// Admin GET returns default disabled config.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/harnesses/quota/alerts/config", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET config: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET config status = %d, want 200", resp.StatusCode)
	}
	var gotCfg state.QuotaAlertsConfig
	if err := json.NewDecoder(resp.Body).Decode(&gotCfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if gotCfg.Enabled || gotCfg.WarnPercent != 20 || gotCfg.CriticalPercent != 5 || gotCfg.HysteresisPercent != 5 || !gotCfg.ResetNotify || !gotCfg.CriticalBypassDND {
		t.Fatalf("unexpected default config: %+v", gotCfg)
	}

	// PUT invalid config (criticalPercent >= warnPercent) -> 400.
	bad := gotCfg
	bad.WarnPercent = 10
	bad.CriticalPercent = 10
	badBody, _ := json.Marshal(bad)
	req, _ = http.NewRequest(http.MethodPut, ts.URL+"/api/harnesses/quota/alerts/config", bytes.NewReader(badBody))
	req.Header.Set("Authorization", "Bearer admin-secret")
	req.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT bad config: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusBadRequest {
		t.Fatalf("PUT bad config status = %d, want 400", resp2.StatusCode)
	}

	// PUT valid config -> 200 and persisted.
	good := gotCfg
	good.Enabled = true
	good.ResetSoonMinutes = 30
	good.AccountAliases = map[string]string{"mbp-1:agy": "Work Google"}
	goodBody, _ := json.Marshal(good)
	req, _ = http.NewRequest(http.MethodPut, ts.URL+"/api/harnesses/quota/alerts/config", bytes.NewReader(goodBody))
	req.Header.Set("Authorization", "Bearer admin-secret")
	req.Header.Set("Content-Type", "application/json")
	resp3, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT good config: %v", err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("PUT good config status = %d, want 200", resp3.StatusCode)
	}
	persisted := h.GetQuotaAlertsConfig()
	if !persisted.Enabled || persisted.ResetSoonMinutes != 30 || persisted.AccountAliases["mbp-1:agy"] != "Work Google" {
		t.Fatalf("persisted config mismatch: %+v", persisted)
	}

	// POST test push -> 200 ok.
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/harnesses/quota/alerts/test", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	resp4, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST test push: %v", err)
	}
	defer resp4.Body.Close()
	if resp4.StatusCode != http.StatusOK {
		t.Fatalf("POST test push status = %d, want 200", resp4.StatusCode)
	}
}

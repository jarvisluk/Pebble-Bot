package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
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
	tbFailIf(t, len(out.Quotas) != 1, "expected 1 quota entry, got %d", len(out.Quotas))
	tbFailIf(t, out.Quotas[0].HarnessID != "opencode", "expected opencode, got %q", out.Quotas[0].HarnessID)
	tbFailIf(t, out.Quotas[0].Status == "", "expected non-empty quota status")
}

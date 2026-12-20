package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestHTTPBackgroundModelSettingsAndTestEndpoint(t *testing.T) {
	t.Parallel()
	openaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-live-check" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid key"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-4o-mini","choices":[{"message":{"content":"OK"}}],"usage":{"prompt_tokens":6,"completion_tokens":1}}`))
	}))
	defer openaiSrv.Close()
	dir := t.TempDir()
	cfgPath, rawCfg := filepath.Join(dir, "bots.json"), `{"defaultHarness":"opencode","bots":[{"id":"assistant","name":"Assistant","workspace":"`+dir+`","harness":"opencode"}]}`
	tbMust(t, os.WriteFile(cfgPath, []byte(rawCfg), 0o600))
	cfg := &config.HubConfig{ConfigPath: cfgPath, DefaultHarness: "opencode", HTTP: config.HTTPConfig{APIToken: "admin-tok"}, Bots: []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "opencode"}}}
	reg := harness.NewDefaultRegistry(cfg)
	h := hub.New(cfg, nil, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, cfg.HTTP)
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	doReq := func(method, path string, body any) *http.Response {
		t.Helper()
		var buf bytes.Buffer
		tbIf(body != nil, func() { tbMust(t, json.NewEncoder(&buf).Encode(body)) })
		req := tbVal(http.NewRequest(method, ts.URL+path, &buf))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		tbIf(body != nil, func() { req.Header.Set("Content-Type", "application/json") })
		resp := tbVal(http.DefaultClient.Do(req))(t)
		return resp
	}
	testResp := doReq(http.MethodPost, "/api/settings/background-model/test", map[string]any{"provider": "openai", "baseUrl": openaiSrv.URL, "model": "gpt-4o-mini", "apiKey": "sk-live-check"})
	defer testResp.Body.Close()
	tbFailIf(t, testResp.StatusCode != http.StatusOK, "expected 200 from test endpoint, got %d", testResp.StatusCode)
	var testOut hub.BackgroundModelTestResult
	tbMust(t, json.NewDecoder(testResp.Body).Decode(&testOut))
	tbFailIf(t, !testOut.OK || testOut.Reply != "OK", "expected OK test result, got %+v", testOut)
	putResp := doReq(http.MethodPut, "/api/settings", map[string]any{"backgroundModel": map[string]any{"provider": "openai", "baseUrl": openaiSrv.URL, "model": "gpt-4o-mini", "apiKey": "sk-live-check"}})
	defer putResp.Body.Close()
	tbFailIf(t, putResp.StatusCode != http.StatusOK, "expected 200 from PUT /api/settings, got %d", putResp.StatusCode)
	var settingsOut struct {
		BackgroundModel hub.RedactedBackgroundModelConfig `json:"backgroundModel"`
	}
	tbMust(t, json.NewDecoder(putResp.Body).Decode(&settingsOut))
	tbFailIf(t, !settingsOut.BackgroundModel.Configured || !settingsOut.BackgroundModel.HasAPIKey || settingsOut.BackgroundModel.Provider != "openai", "unexpected backgroundModel in settings response: %+v", settingsOut.BackgroundModel)
	retestResp := doReq(http.MethodPost, "/api/settings/background-model/test", map[string]any{"provider": "openai", "baseUrl": openaiSrv.URL, "model": "gpt-4o-mini"})
	defer retestResp.Body.Close()
	var retestOut hub.BackgroundModelTestResult
	tbMust(t, json.NewDecoder(retestResp.Body).Decode(&retestOut))
	tbFailIf(t, !retestOut.OK, "expected saved key reused during draft retest, got %+v", retestOut)
}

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
	cfgPath := filepath.Join(dir, "bots.json")
	rawCfg := `{"defaultHarness":"opencode","bots":[{"id":"assistant","name":"Assistant","workspace":"` + dir + `","harness":"opencode"}]}`
	if err := os.WriteFile(cfgPath, []byte(rawCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.HubConfig{
		ConfigPath:     cfgPath,
		DefaultHarness: "opencode",
		HTTP:           config.HTTPConfig{APIToken: "admin-tok"},
		Bots: []config.BotConfig{
			{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "opencode"},
		},
	}
	reg := harness.NewDefaultRegistry(cfg)
	h := hub.New(cfg, nil, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, cfg.HTTP)
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	doReq := func(method, path string, body any) *http.Response {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		req, err := http.NewRequest(method, ts.URL+path, &buf)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer admin-tok")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	testResp := doReq(http.MethodPost, "/api/settings/background-model/test", map[string]any{
		"provider": "openai",
		"baseUrl":  openaiSrv.URL,
		"model":    "gpt-4o-mini",
		"apiKey":   "sk-live-check",
	})
	defer testResp.Body.Close()
	if testResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from test endpoint, got %d", testResp.StatusCode)
	}
	var testOut hub.BackgroundModelTestResult
	if err := json.NewDecoder(testResp.Body).Decode(&testOut); err != nil {
		t.Fatal(err)
	}
	if !testOut.OK || testOut.Reply != "OK" {
		t.Fatalf("expected OK test result, got %+v", testOut)
	}

	putResp := doReq(http.MethodPut, "/api/settings", map[string]any{
		"backgroundModel": map[string]any{
			"provider": "openai",
			"baseUrl":  openaiSrv.URL,
			"model":    "gpt-4o-mini",
			"apiKey":   "sk-live-check",
		},
	})
	defer putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from PUT /api/settings, got %d", putResp.StatusCode)
	}
	var settingsOut struct {
		BackgroundModel hub.RedactedBackgroundModelConfig `json:"backgroundModel"`
	}
	if err := json.NewDecoder(putResp.Body).Decode(&settingsOut); err != nil {
		t.Fatal(err)
	}
	if !settingsOut.BackgroundModel.Configured || !settingsOut.BackgroundModel.HasAPIKey || settingsOut.BackgroundModel.Provider != "openai" {
		t.Fatalf("unexpected backgroundModel in settings response: %+v", settingsOut.BackgroundModel)
	}

	retestResp := doReq(http.MethodPost, "/api/settings/background-model/test", map[string]any{
		"provider": "openai",
		"baseUrl":  openaiSrv.URL,
		"model":    "gpt-4o-mini",
	})
	defer retestResp.Body.Close()
	var retestOut hub.BackgroundModelTestResult
	if err := json.NewDecoder(retestResp.Body).Decode(&retestOut); err != nil {
		t.Fatal(err)
	}
	if !retestOut.OK {
		t.Fatalf("expected saved key reused during draft retest, got %+v", retestOut)
	}
}

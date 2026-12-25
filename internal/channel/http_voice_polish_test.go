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
	"strings"
	"testing"
)

func TestHTTPVoicePolishSettingsTestAndPolishEndpoints(t *testing.T) {
	t.Parallel()
	var gotSys string
	openaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-voice-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid key"}}`))
			return
		}
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for _, m := range req.Messages {
			if m.Role == "system" {
				gotSys = m.Content
			}
		}
		reply := "OK"
		if strings.Contains(gotSys, "speech-to-text transcript editor") {
			reply = "Refactor VoicePolishModel in hub."
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": reply}},
			},
			"usage": map[string]any{"prompt_tokens": 8, "completion_tokens": 5},
		})
	}))
	defer openaiSrv.Close()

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

	doReq := func(method, path string, body any) *http.Response {
		t.Helper()
		var buf bytes.Buffer
		tbIf(body != nil, func() { tbMust(t, json.NewEncoder(&buf).Encode(body)) })
		req := tbVal(http.NewRequest(method, ts.URL+path, &buf))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		tbIf(body != nil, func() { req.Header.Set("Content-Type", "application/json") })
		return tbVal(http.DefaultClient.Do(req))(t)
	}

	// 1. Empty text -> 400.
	emptyResp := doReq(http.MethodPost, "/api/voice/polish", map[string]any{"text": "   "})
	defer emptyResp.Body.Close()
	tbFailIf(t, emptyResp.StatusCode != http.StatusBadRequest, "expected 400 on empty text, got %d", emptyResp.StatusCode)

	// 2. Unconfigured model -> 503.
	unconfResp := doReq(http.MethodPost, "/api/voice/polish", map[string]any{"text": "um hello world"})
	defer unconfResp.Body.Close()
	tbFailIf(t, unconfResp.StatusCode != http.StatusServiceUnavailable, "expected 503 when unconfigured, got %d", unconfResp.StatusCode)

	// 3. Test endpoint with draft override.
	testResp := doReq(http.MethodPost, "/api/settings/voice-polish-model/test", map[string]any{
		"provider": "openai",
		"baseUrl":  openaiSrv.URL,
		"model":    "gpt-4o-mini",
		"apiKey":   "sk-voice-secret",
	})
	defer testResp.Body.Close()
	tbFailIf(t, testResp.StatusCode != http.StatusOK, "expected 200 from test endpoint, got %d", testResp.StatusCode)
	var testOut hub.BackgroundModelTestResult
	tbMust(t, json.NewDecoder(testResp.Body).Decode(&testOut))
	tbFailIf(t, !testOut.OK || testOut.Reply != "OK", "expected OK test result, got %+v", testOut)

	// 4. PATCH /api/settings persists and redacts apiKey.
	patchResp := doReq(http.MethodPatch, "/api/settings", map[string]any{
		"voicePolishModel": map[string]any{
			"provider": "openai",
			"baseUrl":  openaiSrv.URL,
			"model":    "gpt-4o-mini",
			"apiKey":   "sk-voice-secret",
		},
	})
	defer patchResp.Body.Close()
	tbFailIf(t, patchResp.StatusCode != http.StatusOK, "expected 200 from PATCH /api/settings, got %d", patchResp.StatusCode)

	getResp := doReq(http.MethodGet, "/api/settings", nil)
	defer getResp.Body.Close()
	tbFailIf(t, getResp.StatusCode != http.StatusOK, "expected 200 from GET /api/settings, got %d", getResp.StatusCode)
	var settingsOut struct {
		VoicePolishModel hub.RedactedVoicePolishModelConfig `json:"voicePolishModel"`
	}
	tbMust(t, json.NewDecoder(getResp.Body).Decode(&settingsOut))
	tbFailIf(t, !settingsOut.VoicePolishModel.Configured || settingsOut.VoicePolishModel.InheritsBackground || !settingsOut.VoicePolishModel.HasAPIKey || settingsOut.VoicePolishModel.Provider != "openai", "unexpected voicePolishModel in GET /api/settings: %+v", settingsOut.VoicePolishModel)

	// 5. Draft retest reuses saved key.
	retestResp := doReq(http.MethodPost, "/api/settings/voice-polish-model/test", map[string]any{
		"provider": "openai",
		"baseUrl":  openaiSrv.URL,
		"model":    "gpt-4o-mini",
	})
	defer retestResp.Body.Close()
	var retestOut hub.BackgroundModelTestResult
	tbMust(t, json.NewDecoder(retestResp.Body).Decode(&retestOut))
	tbFailIf(t, !retestOut.OK, "expected saved key reused during draft retest, got %+v", retestOut)

	// 6. POST /api/voice/polish succeeds with hotwords.
	polishResp := doReq(http.MethodPost, "/api/voice/polish", map[string]any{
		"text":     "um refactor voice polish model in hub",
		"language": "en",
		"hotwords": []string{"VoicePolishModel"},
	})
	defer polishResp.Body.Close()
	tbFailIf(t, polishResp.StatusCode != http.StatusOK, "expected 200 from POST /api/voice/polish, got %d", polishResp.StatusCode)
	var polishOut hub.VoicePolishResult
	tbMust(t, json.NewDecoder(polishResp.Body).Decode(&polishOut))
	tbFailIf(t, polishOut.Text != "Refactor VoicePolishModel in hub." || !polishOut.Changed || polishOut.Provider != "openai", "unexpected polish response: %+v", polishOut)
	tbFailIf(t, !strings.Contains(gotSys, "VoicePolishModel"), "expected hotword in system prompt, got %q", gotSys)
}

func newVoicePolishTestHTTPServer(t *testing.T, extraCfg func(*config.HubConfig)) (*httptest.Server, *hub.Hub) {
	t.Helper()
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
	if extraCfg != nil {
		extraCfg(cfg)
	}
	reg := harness.NewDefaultRegistry(cfg)
	h := hub.New(cfg, nil, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	ts := httptest.NewServer(srv.srv.Handler)
	t.Cleanup(func() { ts.Close() })
	return ts, h
}

func TestHTTPVoicePolishAuthAndMalformedJSON(t *testing.T) {
	t.Parallel()
	ts, _ := newVoicePolishTestHTTPServer(t, nil)

	endpoints := []string{"/api/voice/polish", "/api/settings/voice-polish-model/test"}
	for _, ep := range endpoints {
		// Unauthenticated -> 401.
		req, err := http.NewRequest(http.MethodPost, ts.URL+ep, bytes.NewBufferString(`{"text":"hello"}`))
		tbMust(t, err)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		tbMust(t, err)
		resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusUnauthorized, "%s unauth expected 401, got %d", ep, resp.StatusCode)

		// Wrong bearer token -> 401.
		req2, err := http.NewRequest(http.MethodPost, ts.URL+ep, bytes.NewBufferString(`{"text":"hello"}`))
		tbMust(t, err)
		req2.Header.Set("Authorization", "Bearer wrong-token")
		req2.Header.Set("Content-Type", "application/json")
		resp2, err := http.DefaultClient.Do(req2)
		tbMust(t, err)
		resp2.Body.Close()
		tbFailIf(t, resp2.StatusCode != http.StatusUnauthorized, "%s wrong token expected 401, got %d", ep, resp2.StatusCode)

		// Malformed JSON -> 400.
		req3, err := http.NewRequest(http.MethodPost, ts.URL+ep, bytes.NewBufferString(`{not-json`))
		tbMust(t, err)
		req3.Header.Set("Authorization", "Bearer admin-tok")
		req3.Header.Set("Content-Type", "application/json")
		resp3, err := http.DefaultClient.Do(req3)
		tbMust(t, err)
		resp3.Body.Close()
		tbFailIf(t, resp3.StatusCode != http.StatusBadRequest, "%s malformed JSON expected 400, got %d", ep, resp3.StatusCode)
	}
}

func TestHTTPVoicePolishUpstreamErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{name: "unauthorized_401", status: http.StatusUnauthorized, body: `{"error":{"message":"invalid key"}}`},
		{name: "ratelimit_429", status: http.StatusTooManyRequests, body: `{"error":{"message":"rate limited"}}`},
		{name: "server_500", status: http.StatusInternalServerError, body: `{"error":{"message":"boom"}}`},
		{name: "invalid_json", status: http.StatusOK, body: `not-valid-json`},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer upstream.Close()

			ts, _ := newVoicePolishTestHTTPServer(t, func(cfg *config.HubConfig) {
				cfg.VoicePolishModel = &config.BackgroundModelConfig{
					Provider: config.BackgroundModelProviderOpenAI,
					BaseURL:  upstream.URL,
					Model:    "gpt-4o-mini",
					APIKey:   "sk-test",
				}
			})

			req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/voice/polish", bytes.NewBufferString(`{"text":"um hello"}`))
			tbMust(t, err)
			req.Header.Set("Authorization", "Bearer admin-tok")
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			tbMust(t, err)
			defer resp.Body.Close()
			tbFailIf(t, resp.StatusCode != http.StatusBadGateway, "%s expected 502, got %d", tc.name, resp.StatusCode)
		})
	}
}

func TestHTTPVoicePolishClearRevertsToInheritBackground(t *testing.T) {
	t.Parallel()
	ts, _ := newVoicePolishTestHTTPServer(t, func(cfg *config.HubConfig) {
		cfg.BackgroundModel = &config.BackgroundModelConfig{
			Provider: config.BackgroundModelProviderHarness,
			Harness:  "opencode",
			Model:    "bg-mini",
		}
		cfg.VoicePolishModel = &config.BackgroundModelConfig{
			Provider: config.BackgroundModelProviderHarness,
			Harness:  "opencode",
			Model:    "vp-fast",
		}
	})

	doReq := func(method, path string, body any) *http.Response {
		t.Helper()
		var buf bytes.Buffer
		tbIf(body != nil, func() { tbMust(t, json.NewEncoder(&buf).Encode(body)) })
		req := tbVal(http.NewRequest(method, ts.URL+path, &buf))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		tbIf(body != nil, func() { req.Header.Set("Content-Type", "application/json") })
		return tbVal(http.DefaultClient.Do(req))(t)
	}

	// Confirm initially dedicated.
	getBefore := doReq(http.MethodGet, "/api/settings", nil)
	defer getBefore.Body.Close()
	tbFailIf(t, getBefore.StatusCode != http.StatusOK, "GET /api/settings before expected 200, got %d", getBefore.StatusCode)
	var before struct {
		VoicePolishModel hub.RedactedVoicePolishModelConfig `json:"voicePolishModel"`
	}
	tbMust(t, json.NewDecoder(getBefore.Body).Decode(&before))
	tbFailIf(t, !before.VoicePolishModel.Configured || before.VoicePolishModel.InheritsBackground, "expected dedicated before clear, got %+v", before.VoicePolishModel)

	// Clear voicePolishModel via PATCH /api/settings.
	patchResp := doReq(http.MethodPatch, "/api/settings", map[string]any{
		"voicePolishModel": map[string]any{
			"provider": "harness",
			"harness":  "",
			"model":    "",
		},
	})
	defer patchResp.Body.Close()
	tbFailIf(t, patchResp.StatusCode != http.StatusOK, "PATCH /api/settings clear expected 200, got %d", patchResp.StatusCode)

	// Confirm reverted to inheritsBackground: true.
	getAfter := doReq(http.MethodGet, "/api/settings", nil)
	defer getAfter.Body.Close()
	tbFailIf(t, getAfter.StatusCode != http.StatusOK, "GET /api/settings after expected 200, got %d", getAfter.StatusCode)
	var after struct {
		VoicePolishModel hub.RedactedVoicePolishModelConfig `json:"voicePolishModel"`
	}
	tbMust(t, json.NewDecoder(getAfter.Body).Decode(&after))
	tbFailIf(t, after.VoicePolishModel.Configured || !after.VoicePolishModel.InheritsBackground || after.VoicePolishModel.EffectiveLabel != "opencode · bg-mini", "expected inheritsBackground=true after clear, got %+v", after.VoicePolishModel)
}

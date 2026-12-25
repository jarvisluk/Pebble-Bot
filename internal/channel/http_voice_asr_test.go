package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func buildMultipartTranscribeBody(t *testing.T, audio []byte, filename string, fields map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if audio != nil {
		fw, err := mw.CreateFormFile("file", filename)
		tbMust(t, err)
		_, err = fw.Write(audio)
		tbMust(t, err)
	}
	for k, v := range fields {
		tbMust(t, mw.WriteField(k, v))
	}
	tbMust(t, mw.Close())
	return &buf, mw.FormDataContentType()
}

func TestHTTPVoiceASRSettingsTestAndTranscribeEndpoints(t *testing.T) {
	t.Parallel()
	var (
		mu         sync.Mutex
		gotAuth    string
		gotModel   string
		gotLang    string
		gotPrompt  string
		gotPath    string
		upstreamSt = http.StatusOK
		upstreamBd = `{"text":"Pebble Hub custom ASR works"}`
	)

	asrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(4 << 20)
		if f, _, err := r.FormFile("file"); err == nil {
			_, _ = io.Copy(io.Discard, f)
			_ = f.Close()
		}
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotModel = r.FormValue("model")
		gotLang = r.FormValue("language")
		gotPrompt = r.FormValue("prompt")
		st := upstreamSt
		bd := upstreamBd
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(st)
		_, _ = w.Write([]byte(bd))
	}))
	defer asrSrv.Close()

	ts, _ := newVoicePolishTestHTTPServer(t, nil)

	doJSON := func(method, path string, body any) *http.Response {
		t.Helper()
		var buf bytes.Buffer
		tbIf(body != nil, func() { tbMust(t, json.NewEncoder(&buf).Encode(body)) })
		req := tbVal(http.NewRequest(method, ts.URL+path, &buf))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		tbIf(body != nil, func() { req.Header.Set("Content-Type", "application/json") })
		return tbVal(http.DefaultClient.Do(req))(t)
	}

	// 1. Unauthenticated requests -> 401.
	{
		body, ct := buildMultipartTranscribeBody(t, []byte("RIFF0000WAVE"), "a.wav", nil)
		req := tbVal(http.NewRequest(http.MethodPost, ts.URL+"/api/voice/transcribe", body))(t)
		req.Header.Set("Content-Type", ct)
		resp := tbVal(http.DefaultClient.Do(req))(t)
		resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusUnauthorized, "unauth /api/voice/transcribe expected 401, got %d", resp.StatusCode)

		req2 := tbVal(http.NewRequest(http.MethodPost, ts.URL+"/api/settings/voice-asr/test", bytes.NewBufferString(`{}`)))(t)
		req2.Header.Set("Content-Type", "application/json")
		resp2 := tbVal(http.DefaultClient.Do(req2))(t)
		resp2.Body.Close()
		tbFailIf(t, resp2.StatusCode != http.StatusUnauthorized, "unauth /api/settings/voice-asr/test expected 401, got %d", resp2.StatusCode)
	}

	// 2. Empty/missing audio -> 400.
	{
		body, ct := buildMultipartTranscribeBody(t, []byte{}, "empty.wav", nil)
		req := tbVal(http.NewRequest(http.MethodPost, ts.URL+"/api/voice/transcribe", body))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		req.Header.Set("Content-Type", ct)
		resp := tbVal(http.DefaultClient.Do(req))(t)
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusBadRequest, "expected 400 on empty audio, got %d", resp.StatusCode)
	}

	// 3. Unconfigured ASR -> 503.
	{
		body, ct := buildMultipartTranscribeBody(t, []byte("RIFF0000WAVEdata"), "test.wav", nil)
		req := tbVal(http.NewRequest(http.MethodPost, ts.URL+"/api/voice/transcribe", body))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		req.Header.Set("Content-Type", ct)
		resp := tbVal(http.DefaultClient.Do(req))(t)
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusServiceUnavailable, "expected 503 when unconfigured, got %d", resp.StatusCode)
	}

	// 4. Test endpoint with draft override (no API key).
	{
		resp := doJSON(http.MethodPost, "/api/settings/voice-asr/test", map[string]any{
			"baseUrl": asrSrv.URL,
			"model":   "FunAudioLLM/SenseVoiceSmall",
		})
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusOK, "expected 200 from test endpoint, got %d", resp.StatusCode)
		var out hub.VoiceASRTestResult
		tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
		tbFailIf(t, !out.OK || out.Model != "FunAudioLLM/SenseVoiceSmall", "unexpected test result: %+v", out)
	}

	// 5. PATCH /api/settings persists voiceAsr and redacts apiKey.
	{
		patchResp := doJSON(http.MethodPatch, "/api/settings", map[string]any{
			"voiceAsr": map[string]any{
				"baseUrl": asrSrv.URL + "/v1",
				"model":   "whisper-1",
				"apiKey":  "sk-secret-asr",
			},
		})
		defer patchResp.Body.Close()
		tbFailIf(t, patchResp.StatusCode != http.StatusOK, "PATCH /api/settings expected 200, got %d", patchResp.StatusCode)

		getResp := doJSON(http.MethodGet, "/api/settings", nil)
		defer getResp.Body.Close()
		rawBytes, err := io.ReadAll(getResp.Body)
		tbMust(t, err)
		tbFailIf(t, strings.Contains(string(rawBytes), "sk-secret-asr"), "plaintext apiKey leaked in GET /api/settings")
		var out struct {
			VoiceASR hub.RedactedVoiceASRConfig `json:"voiceAsr"`
		}
		tbMust(t, json.Unmarshal(rawBytes, &out))
		tbFailIf(t, !out.VoiceASR.Configured || !out.VoiceASR.HasAPIKey || out.VoiceASR.Model != "whisper-1", "unexpected voiceAsr in GET /api/settings: %+v", out.VoiceASR)
	}

	// 6. POST /api/voice/transcribe forwards audio, Bearer key, language, and hotwords.
	{
		body, ct := buildMultipartTranscribeBody(t, []byte("RIFF0000WAVEdata"), "voice.wav", map[string]string{
			"language": "zh-CN",
			"hotwords": "Pebble Hub, SenseVoice",
		})
		req := tbVal(http.NewRequest(http.MethodPost, ts.URL+"/api/voice/transcribe", body))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		req.Header.Set("Content-Type", ct)
		resp := tbVal(http.DefaultClient.Do(req))(t)
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusOK, "expected 200 from /api/voice/transcribe, got %d", resp.StatusCode)
		var out hub.VoiceTranscribeResult
		tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
		tbFailIf(t, out.Text != "Pebble Hub custom ASR works" || out.Model != "whisper-1", "unexpected transcribe out: %+v", out)

		mu.Lock()
		tbFailIf(t, gotAuth != "Bearer sk-secret-asr", "expected Bearer header, got %q", gotAuth)
		tbFailIf(t, gotPath != "/v1/audio/transcriptions", "expected /v1/audio/transcriptions, got %q", gotPath)
		tbFailIf(t, gotModel != "whisper-1" || gotLang != "zh" || gotPrompt != "Pebble Hub, SenseVoice", "unexpected upstream fields: model=%q lang=%q prompt=%q", gotModel, gotLang, gotPrompt)
		mu.Unlock()
	}

	// 7. Upstream 401 -> 502 with structured code.
	{
		mu.Lock()
		upstreamSt = http.StatusUnauthorized
		upstreamBd = `{"error":{"message":"invalid api key"}}`
		mu.Unlock()

		body, ct := buildMultipartTranscribeBody(t, []byte("RIFF0000WAVEdata"), "voice.wav", nil)
		req := tbVal(http.NewRequest(http.MethodPost, ts.URL+"/api/voice/transcribe", body))(t)
		req.Header.Set("Authorization", "Bearer admin-tok")
		req.Header.Set("Content-Type", ct)
		resp := tbVal(http.DefaultClient.Do(req))(t)
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusBadGateway, "expected 502 on upstream 401, got %d", resp.StatusCode)
		var errOut map[string]any
		tbMust(t, json.NewDecoder(resp.Body).Decode(&errOut))
		tbFailIf(t, errOut["code"] != "voice_asr_upstream_error", "expected voice_asr_upstream_error code, got %+v", errOut)
	}

	// 8. Clear voiceAsr reverts configured to false.
	{
		patchResp := doJSON(http.MethodPatch, "/api/settings", map[string]any{
			"voiceAsr": map[string]any{
				"baseUrl":     "",
				"model":       "",
				"clearApiKey": true,
			},
		})
		defer patchResp.Body.Close()
		tbFailIf(t, patchResp.StatusCode != http.StatusOK, "clear PATCH expected 200, got %d", patchResp.StatusCode)
		var out struct {
			VoiceASR hub.RedactedVoiceASRConfig `json:"voiceAsr"`
		}
		tbMust(t, json.NewDecoder(patchResp.Body).Decode(&out))
		tbFailIf(t, out.VoiceASR.Configured || out.VoiceASR.HasAPIKey, "expected cleared voiceAsr, got %+v", out.VoiceASR)
	}
}

func TestHTTPVoiceASRWithoutAPIKeyOnConfiguredHub(t *testing.T) {
	t.Parallel()
	var gotAuth string
	asrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("local whisper ok"))
	}))
	defer asrSrv.Close()

	ts, _ := newVoicePolishTestHTTPServer(t, func(cfg *config.HubConfig) {
		cfg.VoiceASR = &config.VoiceASRConfig{
			BaseURL: asrSrv.URL,
		}
	})

	body, ct := buildMultipartTranscribeBody(t, []byte("RIFF0000WAVEdata"), "voice.wav", nil)
	req := tbVal(http.NewRequest(http.MethodPost, ts.URL+"/api/voice/transcribe", body))(t)
	req.Header.Set("Authorization", "Bearer admin-tok")
	req.Header.Set("Content-Type", ct)
	resp := tbVal(http.DefaultClient.Do(req))(t)
	defer resp.Body.Close()
	tbFailIf(t, resp.StatusCode != http.StatusOK, "expected 200, got %d", resp.StatusCode)
	var out hub.VoiceTranscribeResult
	tbMust(t, json.NewDecoder(resp.Body).Decode(&out))
	tbFailIf(t, out.Text != "local whisper ok", "unexpected text: %q", out.Text)
	tbFailIf(t, gotAuth != "", "expected empty Authorization header, got %q", gotAuth)
}

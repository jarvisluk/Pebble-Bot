package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestNormalizeOpenAITranscriptionEndpoint(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"http://127.0.0.1:8000", "http://127.0.0.1:8000/v1/audio/transcriptions"},
		{"http://127.0.0.1:8000/", "http://127.0.0.1:8000/v1/audio/transcriptions"},
		{"http://127.0.0.1:8000/v1", "http://127.0.0.1:8000/v1/audio/transcriptions"},
		{"http://127.0.0.1:8000/v1/", "http://127.0.0.1:8000/v1/audio/transcriptions"},
		{"http://127.0.0.1:8000/v1/audio/transcriptions", "http://127.0.0.1:8000/v1/audio/transcriptions"},
		{"http://127.0.0.1:8000/v1/audio/transcriptions/", "http://127.0.0.1:8000/v1/audio/transcriptions"},
		{"https://api.groq.com/openai/v1", "https://api.groq.com/openai/v1/audio/transcriptions"},
		{"http://127.0.0.1:8080/audio/transcriptions", "http://127.0.0.1:8080/audio/transcriptions"},
	}
	for _, tc := range cases {
		if got := NormalizeOpenAITranscriptionEndpoint(tc.in); got != tc.want {
			t.Errorf("NormalizeOpenAITranscriptionEndpoint(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeVoiceASRLanguageAndPrompt(t *testing.T) {
	t.Parallel()
	langCases := map[string]string{
		"":      "",
		"auto":  "",
		"AUTO":  "",
		"zh":    "zh",
		"zh-CN": "zh",
		"zh_TW": "zh",
		"en-US": "en",
		"ja-JP": "ja",
		"123":   "",
	}
	for in, want := range langCases {
		if got := normalizeVoiceASRLanguage(in); got != want {
			t.Errorf("normalizeVoiceASRLanguage(%q) = %q, want %q", in, got, want)
		}
	}

	gotPrompt := buildVoiceASRPrompt("Tech terms", []string{" Pebble Hub ", "CoreML", "Pebble Hub", ""})
	wantPrompt := "Tech terms\nPebble Hub, CoreML"
	if gotPrompt != wantPrompt {
		t.Fatalf("buildVoiceASRPrompt = %q, want %q", gotPrompt, wantPrompt)
	}
	if onlyHw := buildVoiceASRPrompt("", []string{"SenseVoice", "FunASR"}); onlyHw != "SenseVoice, FunASR" {
		t.Fatalf("buildVoiceASRPrompt hotwords only = %q", onlyHw)
	}
}

func TestHubVoiceASRTranscribeNoKeyAndBearerKey(t *testing.T) {
	t.Parallel()

	var (
		mu             sync.Mutex
		lastAuth       string
		lastPath       string
		lastModel      string
		lastLang       string
		lastPrompt     string
		lastFilename   string
		lastAudioBytes int
		responseMode   = "json"
	)

	asrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			http.Error(w, "missing file", http.StatusBadRequest)
			return
		}
		defer file.Close()
		audio, _ := io.ReadAll(file)

		mu.Lock()
		lastAuth = r.Header.Get("Authorization")
		lastPath = r.URL.Path
		lastModel = r.FormValue("model")
		lastLang = r.FormValue("language")
		lastPrompt = r.FormValue("prompt")
		lastFilename = hdr.Filename
		lastAudioBytes = len(audio)
		mode := responseMode
		mu.Unlock()

		switch mode {
		case "plain":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte("  plain text transcript  \n"))
		case "html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<!DOCTYPE html><html><body>502 Bad Gateway</body></html>"))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"hello from local whisper","language":"en"}`))
		}
	}))
	defer asrSrv.Close()

	cfg := &config.HubConfig{
		DefaultHarness: "opencode",
		Bots:           []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: t.TempDir(), Harness: "opencode"}},
	}
	h := New(cfg, nil, nil, harness.NewDefaultRegistry(cfg))
	defer h.Close()

	// Unconfigured returns ErrVoiceASRNotConfigured.
	if _, err := h.TranscribeVoice(context.Background(), VoiceTranscribeRequest{Audio: buildSilentWav16kHz(1600)}); !errors.Is(err, ErrVoiceASRNotConfigured) {
		t.Fatalf("expected ErrVoiceASRNotConfigured, got %v", err)
	}
	if _, err := h.TranscribeVoice(context.Background(), VoiceTranscribeRequest{}); !errors.Is(err, ErrVoiceASRAudioEmpty) {
		t.Fatalf("expected ErrVoiceASRAudioEmpty, got %v", err)
	}

	// Configure without API key (typical self-hosted local whisper.cpp / faster-whisper).
	baseURL := asrSrv.URL
	model := "large-v3"
	if err := h.SetVoiceASRConfig(VoiceASRConfigPatch{BaseURL: &baseURL, Model: &model}); err != nil {
		t.Fatalf("SetVoiceASRConfig: %v", err)
	}

	redacted := h.VoiceASRConfig()
	if !redacted.Configured || redacted.HasAPIKey || redacted.Model != "large-v3" {
		t.Fatalf("unexpected redacted config: %+v", redacted)
	}

	wav := buildSilentWav16kHz(3200)
	res, err := h.TranscribeVoice(context.Background(), VoiceTranscribeRequest{
		Audio:    wav,
		Filename: "dictation.wav",
		Language: "zh-CN",
		Hotwords: []string{"Pebble Hub", "Whisper"},
	})
	if err != nil {
		t.Fatalf("TranscribeVoice without key failed: %v", err)
	}
	if res.Text != "hello from local whisper" || res.Model != "large-v3" || res.Language != "en" {
		t.Fatalf("unexpected transcribe result: %+v", res)
	}

	mu.Lock()
	if lastAuth != "" {
		t.Fatalf("expected no Authorization header when apiKey empty, got %q", lastAuth)
	}
	if lastPath != "/v1/audio/transcriptions" {
		t.Fatalf("expected normalized path /v1/audio/transcriptions, got %q", lastPath)
	}
	if lastModel != "large-v3" || lastLang != "zh" || lastPrompt != "Pebble Hub, Whisper" || lastFilename != "dictation.wav" || lastAudioBytes != len(wav) {
		t.Fatalf("unexpected multipart fields: model=%q lang=%q prompt=%q file=%q bytes=%d", lastModel, lastLang, lastPrompt, lastFilename, lastAudioBytes)
	}
	mu.Unlock()

	// Test connection works with saved config.
	testRes := h.TestVoiceASR(context.Background(), nil)
	if !testRes.OK || testRes.Endpoint != asrSrv.URL+"/v1/audio/transcriptions" {
		t.Fatalf("expected TestVoiceASR OK, got %+v", testRes)
	}

	// Update with Bearer API key and test plain-text response.
	apiKey := "sk-asr-bearer-123"
	if err := h.SetVoiceASRConfig(VoiceASRConfigPatch{APIKey: &apiKey}); err != nil {
		t.Fatalf("SetVoiceASRConfig apiKey: %v", err)
	}
	if !h.VoiceASRConfig().HasAPIKey {
		t.Fatal("expected HasAPIKey=true after setting apiKey")
	}

	mu.Lock()
	responseMode = "plain"
	mu.Unlock()

	plainRes, err := h.TranscribeVoice(context.Background(), VoiceTranscribeRequest{Audio: wav, Language: "auto"})
	if err != nil {
		t.Fatalf("TranscribeVoice plain failed: %v", err)
	}
	if plainRes.Text != "plain text transcript" {
		t.Fatalf("expected trimmed plain text, got %q", plainRes.Text)
	}
	mu.Lock()
	if lastAuth != "Bearer sk-asr-bearer-123" || lastLang != "" {
		t.Fatalf("expected Bearer auth and omitted auto language, got auth=%q lang=%q", lastAuth, lastLang)
	}
	mu.Unlock()

	// HTML 200 response should be rejected cleanly.
	mu.Lock()
	responseMode = "html"
	mu.Unlock()
	if _, err := h.TranscribeVoice(context.Background(), VoiceTranscribeRequest{Audio: wav}); err == nil || !strings.Contains(err.Error(), "HTML") {
		t.Fatalf("expected HTML rejection error, got %v", err)
	}

	// Reject env ref in API patch.
	badEnv := "${MY_SECRET}"
	if err := h.ValidateVoiceASRPatch(VoiceASRConfigPatch{APIKey: &badEnv}); err == nil {
		t.Fatal("expected env ref rejection in ValidateVoiceASRPatch")
	}
	if err := h.SetVoiceASRConfig(VoiceASRConfigPatch{APIKey: &badEnv}); err == nil {
		t.Fatal("expected env ref rejection in SetVoiceASRConfig")
	}

	// Clear API key via patch.
	clearKey := true
	if err := h.SetVoiceASRConfig(VoiceASRConfigPatch{ClearAPIKey: &clearKey}); err != nil {
		t.Fatalf("clear apiKey: %v", err)
	}
	if h.VoiceASRConfig().HasAPIKey {
		t.Fatal("expected HasAPIKey=false after ClearAPIKey")
	}
}

func TestHubVoiceASRReusesKeepAliveConnection(t *testing.T) {
	t.Parallel()

	var (
		mu          sync.Mutex
		remoteAddrs = make(map[string]struct{})
	)
	asrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		remoteAddrs[r.RemoteAddr] = struct{}{}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"chunk ok"}`))
	}))
	defer asrSrv.Close()

	cfg := &config.HubConfig{
		DefaultHarness: "opencode",
		Bots:           []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: t.TempDir(), Harness: "opencode"}},
	}
	h := New(cfg, nil, nil, harness.NewDefaultRegistry(cfg))
	defer h.Close()

	baseURL := asrSrv.URL
	if err := h.SetVoiceASRConfig(VoiceASRConfigPatch{BaseURL: &baseURL}); err != nil {
		t.Fatalf("SetVoiceASRConfig: %v", err)
	}

	wav := buildSilentWav16kHz(1600)
	for i := 0; i < 3; i++ {
		res, err := h.TranscribeVoice(context.Background(), VoiceTranscribeRequest{
			Audio:    wav,
			Filename: "chunk.wav",
		})
		if err != nil {
			t.Fatalf("chunk %d failed: %v", i, err)
		}
		if res.Text != "chunk ok" {
			t.Fatalf("chunk %d unexpected text %q", i, res.Text)
		}
	}

	mu.Lock()
	connCount := len(remoteAddrs)
	mu.Unlock()
	if connCount != 1 {
		t.Fatalf("expected pooled keep-alive transport to reuse 1 TCP connection across 3 sequential chunks, got %d", connCount)
	}
}

func TestMergeVoiceASRExpandedPlaintextAPIKeyClearsVaultRef(t *testing.T) {
	t.Parallel()
	cur := &config.VoiceASRConfig{
		Provider:       config.VoiceASRProviderCustom,
		BaseURL:        "http://127.0.0.1:8000",
		Model:          "whisper-1",
		APIKeyVaultRef: "vault:item_old",
	}
	newKey := "sk-draft-override"
	merged := mergeVoiceASRExpanded(cur, VoiceASRConfigPatch{APIKey: &newKey})
	if merged.APIKey != newKey || merged.APIKeyVaultRef != "" {
		t.Fatalf("expected plaintext apiKey override to clear APIKeyVaultRef, got key=%q ref=%q", merged.APIKey, merged.APIKeyVaultRef)
	}
}

func TestHubVoiceASRUnreachableFallsBackToLocalWhisper(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := &config.HubConfig{
		ProjectRoot:    dir,
		DefaultHarness: "opencode",
		Bots:           []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "opencode"}},
	}
	h := New(cfg, nil, nil, harness.NewDefaultRegistry(cfg))
	defer h.Close()

	// Point custom ASR at a closed server so dial immediately fails with offline error.
	deadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := deadSrv.URL
	deadSrv.Close()

	prov := config.VoiceASRProviderCustom
	mdl := "custom-whisper"
	if err := h.SetVoiceASRConfig(VoiceASRConfigPatch{Provider: &prov, BaseURL: &deadURL, Model: &mdl}); err != nil {
		t.Fatalf("SetVoiceASRConfig: %v", err)
	}

	wav := buildSilentWav16kHz(1600)
	// Without local whisper installed, returns ErrVoiceASRHostOffline.
	if _, err := h.TranscribeVoice(context.Background(), VoiceTranscribeRequest{Audio: wav}); !errors.Is(err, ErrVoiceASRHostOffline) {
		t.Fatalf("expected ErrVoiceASRHostOffline when custom ASR dead and no local model, got %v", err)
	}

	// Simulate an installed local whisper preset + transcribe hook -> automatic local fallback!
	preset, ok := FindLocalASRPreset("whisper-small-q5")
	if !ok {
		t.Fatal("missing whisper-small-q5 preset")
	}
	modelsDir := h.localWhisper.modelsDir()
	if err := os.MkdirAll(modelsDir, 0o755); err != nil {
		t.Fatalf("mkdir modelsDir: %v", err)
	}
	if err := os.WriteFile(h.localWhisper.modelFilePath(preset), []byte("fake-ggml-model"), 0o600); err != nil {
		t.Fatalf("write fake model: %v", err)
	}
	h.SetLocalASRTranscribeHookForTesting(func(ctx context.Context, modelID string, req VoiceTranscribeRequest) (*VoiceTranscribeResult, error) {
		return &VoiceTranscribeResult{Text: "local fallback transcript", Model: modelID}, nil
	})

	res, err := h.TranscribeVoice(context.Background(), VoiceTranscribeRequest{Audio: wav})
	if err != nil {
		t.Fatalf("expected local whisper fallback to succeed, got %v", err)
	}
	if res.Text != "local fallback transcript" || !res.FallbackUsed || res.Provider != config.VoiceASRProviderLocal || res.Model != "whisper-small-q5" {
		t.Fatalf("unexpected fallback result: %+v", res)
	}
}

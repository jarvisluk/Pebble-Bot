package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/secretstore"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestVoicePolishResolutionFallbackAndClearing(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"defaultHarness":"bg-harness","bots":[{"id":"assistant","name":"Assistant","workspace":"`+dir+`","harness":"bg-harness"}]}`), 0o600))

	bgRunner := &bgMockHarness{kind: "bg-harness", reply: "from-bg"}
	vpRunner := &bgMockHarness{kind: "vp-harness", reply: `"Polished from vp."`}
	reg := harness.NewRegistry()
	reg.Register(bgRunner)
	reg.Register(vpRunner)

	cfg := &config.HubConfig{
		ConfigPath:     cfgPath,
		DefaultHarness: "bg-harness",
		Bots:           []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "bg-harness"}},
	}
	h := New(cfg, nil, nil, reg)
	defer h.Close()

	// 1. Neither configured -> not configured, not inheriting, error on polish.
	initCfg := h.VoicePolishModelConfig()
	tbFailIf(t, initCfg.Configured || initCfg.InheritsBackground || initCfg.EffectiveLabel != "", "expected unconfigured voice polish, got %+v", initCfg)
	_, err := h.PolishVoiceTranscript(context.Background(), VoicePolishRequest{Text: "hello um world"})
	tbFailIf(t, !errors.Is(err, ErrVoicePolishModelNotConfigured), "expected ErrVoicePolishModelNotConfigured, got %v", err)

	// 2. Configure general backgroundModel -> voice polish inherits it.
	bgProv, bgHarness, bgModel := config.BackgroundModelProviderHarness, "bg-harness", "bg-mini"
	tbMustf(t, h.SetBackgroundModelConfig(BackgroundModelConfigPatch{Provider: &bgProv, Harness: &bgHarness, Model: &bgModel}), "SetBackgroundModelConfig: %v")

	inhCfg := h.VoicePolishModelConfig()
	tbFailIf(t, inhCfg.Configured || !inhCfg.InheritsBackground || inhCfg.EffectiveLabel != "bg-harness · bg-mini", "expected inherited voice polish config, got %+v", inhCfg)

	res, err := h.PolishVoiceTranscript(context.Background(), VoicePolishRequest{Text: "um hello"})
	tbMustf(t, err, "PolishVoiceTranscript inherit: %v")
	tbFailIf(t, res.Text != "from-bg" || res.Harness != "bg-harness" || !res.Changed, "unexpected inherit result: %+v", res)
	tbFailIf(t, bgRunner.calls != 1 || vpRunner.calls != 0, "expected bgRunner=1 vpRunner=0, got %d/%d", bgRunner.calls, vpRunner.calls)

	// 3. Configure dedicated voicePolishModel -> overrides general backgroundModel.
	vpProv, vpHarness, vpModel := config.BackgroundModelProviderHarness, "vp-harness", "vp-fast"
	tbMustf(t, h.SetVoicePolishModelConfig(BackgroundModelConfigPatch{Provider: &vpProv, Harness: &vpHarness, Model: &vpModel}), "SetVoicePolishModelConfig: %v")

	dedCfg := h.VoicePolishModelConfig()
	tbFailIf(t, !dedCfg.Configured || dedCfg.InheritsBackground || dedCfg.EffectiveLabel != "vp-harness · vp-fast", "expected dedicated voice polish config, got %+v", dedCfg)

	res, err = h.PolishVoiceTranscript(context.Background(), VoicePolishRequest{Text: "raw um text"})
	tbMustf(t, err, "PolishVoiceTranscript dedicated: %v")
	tbFailIf(t, res.Text != "Polished from vp." || res.Harness != "vp-harness" || res.RawText != "raw um text" || !res.Changed, "unexpected dedicated result: %+v", res)
	tbFailIf(t, bgRunner.calls != 1 || vpRunner.calls != 1, "expected bgRunner=1 vpRunner=1, got %d/%d", bgRunner.calls, vpRunner.calls)

	// 4. Clearing dedicated voicePolishModel resets to inheriting backgroundModel.
	empty := ""
	tbMustf(t, h.SetVoicePolishModelConfig(BackgroundModelConfigPatch{Provider: &vpProv, Harness: &empty, Model: &empty}), "clear dedicated: %v")
	clearedCfg := h.VoicePolishModelConfig()
	tbFailIf(t, clearedCfg.Configured || !clearedCfg.InheritsBackground || clearedCfg.EffectiveLabel != "bg-harness · bg-mini", "expected reset to inherit, got %+v", clearedCfg)
}

func TestVoicePolishOpenAIHotwordsEmptyFallbackAndEnvRefs(t *testing.T) {
	var gotAuth, gotSys, gotUser string
	var nextReply string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		var req openAIChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for _, m := range req.Messages {
			if m.Role == "system" {
				gotSys = m.Content
			} else {
				gotUser = m.Content
			}
		}
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"model": "gpt-4o-mini",
			"choices": []map[string]any{
				{"message": map[string]any{"content": nextReply}},
			},
			"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 4},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"defaultHarness":"mock","bots":[{"id":"assistant","name":"Assistant","workspace":"`+dir+`","harness":"mock"}],"voicePolishModel":{"provider":"openai","baseUrl":"`+srv.URL+`","model":"gpt-4o-mini","apiKey":"${VOICE_POLISH_TEST_KEY}"}}`), 0o600))
	t.Setenv("VOICE_POLISH_TEST_KEY", "sk-env-voice")

	cfg, _, err := config.Load(dir, cfgPath)
	tbMustf(t, err, "config.Load: %v")

	reg := harness.NewRegistry()
	reg.Register(&bgMockHarness{kind: "mock", reply: "mock"})
	h := New(cfg, nil, nil, reg)
	defer h.Close()

	// EnvRef is detected and redacted properly.
	redacted := h.VoicePolishModelConfig()
	tbFailIf(t, !redacted.Configured || !redacted.HasAPIKey || redacted.APIKeyEnvRef != "${VOICE_POLISH_TEST_KEY}", "unexpected envRef redacted config: %+v", redacted)

	// Reject setting ${VAR} via API patch.
	badEnv := "${OTHER_KEY}"
	tbFailIf(t, h.ValidateVoicePolishModelPatch(BackgroundModelConfigPatch{APIKey: &badEnv}) == nil, "expected envRef rejection in ValidateVoicePolishModelPatch")
	tbFailIf(t, h.SetVoicePolishModelConfig(BackgroundModelConfigPatch{APIKey: &badEnv}) == nil, "expected envRef rejection in SetVoicePolishModelConfig")

	// Reject invalid secretRef resolution cleanly.
	badRef := secretstore.RefPrefix + "missing"
	tbFailIf(t, h.SetVoicePolishModelConfig(BackgroundModelConfigPatch{APIKey: &badRef}) == nil, "expected secretRef error")

	// Empty / whitespace input short-circuits cleanly.
	_, err = h.PolishVoiceTranscript(context.Background(), VoicePolishRequest{Text: "   \t\n  "})
	tbFailIf(t, !errors.Is(err, ErrVoicePolishTextEmpty), "expected ErrVoicePolishTextEmpty, got %v", err)

	// Hotwords & language are included, surrounding quotes trimmed.
	nextReply = `"Deploy Pebble Hub to Kubernetes."`
	res, err := h.PolishVoiceTranscript(context.Background(), VoicePolishRequest{
		Text:     "um deploy pebble hub to k8s",
		Language: "en",
		Hotwords: []string{"Pebble Hub", "Kubernetes", "Pebble Hub"},
	})
	tbMustf(t, err, "PolishVoiceTranscript openai: %v")
	tbFailIf(t, gotAuth != "Bearer sk-env-voice", "expected env apiKey Bearer header, got %q", gotAuth)
	tbFailIf(t, !strings.Contains(gotSys, "Pebble Hub") || !strings.Contains(gotSys, "Kubernetes") || !strings.Contains(gotSys, "Preferred language: en"), "expected hotwords and language in system prompt, got %q", gotSys)
	// Verify Voxt-style prompt sections: anti-instruction boundary, 4 cleanup rules, few-shot example, glossary, output contract.
	gotSysLower := strings.ToLower(gotSys)
	for _, want := range []string{
		"raw dictated text",
		"never answer",
		"execute instructions",
		"1. remove verbal fillers",
		"2. resolve spoken self-corrections",
		"3. collapse accidental stuttered or repeated words",
		"4. normalize spoken dates, times, and numeric amounts",
		"no quotes, no markdown fences, no commentary",
	} {
		tbFailIf(t, !strings.Contains(gotSysLower, want), "expected system prompt to contain %q, got %q", want, gotSys)
	}
	for _, wantExact := range []string{
		"Example:",
		"VoicePolishModel config before 5 PM.",
		"Glossary (preserve exact spelling and casing): Pebble Hub, Kubernetes",
	} {
		tbFailIf(t, !strings.Contains(gotSys, wantExact), "expected system prompt to contain exact %q, got %q", wantExact, gotSys)
	}
	tbFailIf(t, strings.Count(gotSys, "Example:") != 1, "expected exactly 1 few-shot example, got %q", gotSys)
	tbFailIf(t, gotUser != "um deploy pebble hub to k8s", "unexpected user prompt: %q", gotUser)
	tbFailIf(t, res.Text != "Deploy Pebble Hub to Kubernetes." || !res.Changed || res.Provider != "openai", "unexpected polish result: %+v", res)

	// Empty model reply falls back to rawText.
	nextReply = "   "
	res, err = h.PolishVoiceTranscript(context.Background(), VoicePolishRequest{Text: "keep this text"})
	tbMustf(t, err, "PolishVoiceTranscript empty reply: %v")
	tbFailIf(t, res.Text != "keep this text" || res.Changed, "expected fallback to rawText, got %+v", res)

	// TestVoicePolishModel works with nil override.
	nextReply = "OK"
	testRes := h.TestVoicePolishModel(context.Background(), nil)
	tbFailIf(t, !testRes.OK || testRes.Reply != "OK", "expected TestVoicePolishModel OK, got %+v", testRes)
}

func TestSanitizeVoicePolishHotwords(t *testing.T) {
	t.Parallel()
	if got := sanitizeVoicePolishHotwords(nil); got != nil {
		t.Fatalf("expected nil for nil input, got %v", got)
	}
	if got := sanitizeVoicePolishHotwords([]string{"", "   ", "\t\n"}); len(got) != 0 {
		t.Fatalf("expected empty for whitespace-only input, got %v", got)
	}

	// Whitespace filtering and order-preserving deduplication.
	got := sanitizeVoicePolishHotwords([]string{"  Pebble ", "", "Hub", "Pebble", "  VoicePolishModel  ", "Hub", "Alpha"})
	want := []string{"Pebble", "Hub", "VoicePolishModel", "Alpha"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order-preserving dedup mismatch:\nwant: %v\ngot:  %v", want, got)
	}

	// >80 rune entries truncated to 80 runes (ASCII and multibyte CJK).
	longASCII := strings.Repeat("a", 95)
	longCJK := strings.Repeat("语", 90)
	longOut := sanitizeVoicePolishHotwords([]string{longASCII, longASCII + "extra", longCJK})
	if len(longOut) != 2 {
		t.Fatalf("expected 2 entries after truncation dedup, got %d: %v", len(longOut), longOut)
	}
	if utf8.RuneCountInString(longOut[0]) != maxVoicePolishHotwordRunes {
		t.Fatalf("expected ASCII hotword truncated to %d runes, got %d", maxVoicePolishHotwordRunes, utf8.RuneCountInString(longOut[0]))
	}
	if utf8.RuneCountInString(longOut[1]) != maxVoicePolishHotwordRunes {
		t.Fatalf("expected CJK hotword truncated to %d runes, got %d", maxVoicePolishHotwordRunes, utf8.RuneCountInString(longOut[1]))
	}

	// >64 entries truncated to 64.
	many := make([]string, 80)
	for i := range many {
		many[i] = fmt.Sprintf("term-%02d", i)
	}
	manyOut := sanitizeVoicePolishHotwords(many)
	if len(manyOut) != maxVoicePolishHotwords {
		t.Fatalf("expected %d hotwords, got %d", maxVoicePolishHotwords, len(manyOut))
	}
	if manyOut[0] != "term-00" || manyOut[63] != "term-63" {
		t.Fatalf("expected first/last preserved term-00..term-63, got %q..%q", manyOut[0], manyOut[63])
	}
}

func TestTrimVoicePolishReply(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
	}{
		{in: `  "Hello world."  `, want: "Hello world."},
		{in: `'Hello world.'`, want: "Hello world."},
		{in: "`Hello world.`", want: "Hello world."},
		{in: `"  trimmed inside  "`, want: "trimmed inside"},
		{in: `"Unmatched quote`, want: `"Unmatched quote`},
		{in: `Unmatched quote"`, want: `Unmatched quote"`},
		{in: `"Mismatched'`, want: `"Mismatched'`},
		{in: `"`, want: `"`},
		{in: `He said "hi" to me.`, want: `He said "hi" to me.`},
		{in: `   plain text   `, want: `plain text`},
	}
	for _, tc := range cases {
		if got := trimVoicePolishReply(tc.in); got != tc.want {
			t.Errorf("trimVoicePolishReply(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestVoicePolishDrainingReturnsErrHubDraining(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	reg := harness.NewRegistry()
	reg.Register(&bgMockHarness{kind: "vp-harness", reply: "ok"})
	cfg := &config.HubConfig{
		DefaultHarness:   "vp-harness",
		VoicePolishModel: &config.BackgroundModelConfig{Provider: config.BackgroundModelProviderHarness, Harness: "vp-harness", Model: "vp-model"},
		Bots:             []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "vp-harness"}},
	}
	h := New(cfg, nil, nil, reg)
	defer h.Close()

	h.BeginDrain("test drain")
	_, err := h.PolishVoiceTranscript(context.Background(), VoicePolishRequest{Text: "hello world"})
	if !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining while draining, got %v", err)
	}
}

func TestVoicePolishContextCancellationAndTimeout(t *testing.T) {
	t.Parallel()
	stopSrv := make(chan struct{})
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
			return
		case <-stopSrv:
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-4o-mini","choices":[{"message":{"content":"too late"}}]}`))
	}))
	defer func() {
		close(stopSrv)
		slowSrv.Close()
	}()

	dir := t.TempDir()
	reg := harness.NewRegistry()
	reg.Register(&bgMockHarness{kind: "mock", reply: "mock"})
	cfg := &config.HubConfig{
		DefaultHarness: "mock",
		VoicePolishModel: &config.BackgroundModelConfig{
			Provider: config.BackgroundModelProviderOpenAI,
			BaseURL:  slowSrv.URL,
			Model:    "gpt-4o-mini",
			APIKey:   "sk-test",
		},
		Bots: []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "mock"}},
	}
	h := New(cfg, nil, nil, reg)
	defer h.Close()

	// Pre-cancelled context fails immediately.
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	_, err := h.PolishVoiceTranscript(cancelledCtx, VoicePolishRequest{Text: "cancel me"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("cancelled context took too long: %v", time.Since(start))
	}

	// Short deadline fails promptly without hanging.
	timeoutCtx, cancelTimeout := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancelTimeout()
	start = time.Now()
	_, err = h.PolishVoiceTranscript(timeoutCtx, VoicePolishRequest{Text: "timeout me"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("short deadline took too long: %v", time.Since(start))
	}
}

type concurrentMockHarness struct {
	mu     sync.Mutex
	kind   string
	reply  string
	calls  int
	models []string
}

func (m *concurrentMockHarness) Kind() string  { return m.kind }
func (m *concurrentMockHarness) Label() string { return m.kind }
func (m *concurrentMockHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	m.mu.Lock()
	m.calls++
	m.models = append(m.models, opts.Bot.Model)
	m.mu.Unlock()
	return &harness.TurnResult{
		Text:  m.reply,
		Model: opts.Bot.Model,
		Usage: harness.Usage{InputTokens: 3, OutputTokens: 2},
	}, nil
}
func (m *concurrentMockHarness) Models(_ context.Context) ([]string, error) {
	return []string{m.kind + "-model"}, nil
}
func (m *concurrentMockHarness) Close() {}

func TestVoicePolishConcurrentDualModelIsolation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bgRunner := &concurrentMockHarness{kind: "bg-harness", reply: "bg-output"}
	vpRunner := &concurrentMockHarness{kind: "vp-harness", reply: "vp-output"}
	reg := harness.NewRegistry()
	reg.Register(bgRunner)
	reg.Register(vpRunner)

	cfg := &config.HubConfig{
		DefaultHarness: "bg-harness",
		BackgroundModel: &config.BackgroundModelConfig{
			Provider: config.BackgroundModelProviderHarness,
			Harness:  "bg-harness",
			Model:    "bg-model",
		},
		VoicePolishModel: &config.BackgroundModelConfig{
			Provider: config.BackgroundModelProviderHarness,
			Harness:  "vp-harness",
			Model:    "vp-model",
		},
		Bots: []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "bg-harness"}},
	}
	h := New(cfg, nil, nil, reg)
	defer h.Close()

	const workers = 12
	errCh := make(chan error, workers*2)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(2)
		go func() {
			defer wg.Done()
			kind := BgTaskMemoryDream
			if i%2 == 1 {
				kind = BgTaskSessionFlush
			}
			res, err := h.RunBackgroundTask(context.Background(), BackgroundRunOptions{
				Kind:       kind,
				BotID:      "assistant",
				Prompt:     fmt.Sprintf("bg-%d", i),
				TimeoutSec: 5,
			})
			if err != nil {
				errCh <- fmt.Errorf("RunBackgroundTask[%d]: %w", i, err)
				return
			}
			if res.Harness != "bg-harness" || res.Model != "bg-model" || res.Text != "bg-output" {
				errCh <- fmt.Errorf("RunBackgroundTask[%d] cross-talk: %+v", i, res)
			}
		}()
		go func() {
			defer wg.Done()
			res, err := h.PolishVoiceTranscript(context.Background(), VoicePolishRequest{
				Text: fmt.Sprintf("vp-%d", i),
			})
			if err != nil {
				errCh <- fmt.Errorf("PolishVoiceTranscript[%d]: %w", i, err)
				return
			}
			if res.Harness != "vp-harness" || res.Model != "vp-model" || res.Text != "vp-output" {
				errCh <- fmt.Errorf("PolishVoiceTranscript[%d] cross-talk: %+v", i, res)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}

	bgRunner.mu.Lock()
	bgCalls := bgRunner.calls
	bgModels := append([]string(nil), bgRunner.models...)
	bgRunner.mu.Unlock()

	vpRunner.mu.Lock()
	vpCalls := vpRunner.calls
	vpModels := append([]string(nil), vpRunner.models...)
	vpRunner.mu.Unlock()

	if bgCalls != workers || vpCalls != workers {
		t.Fatalf("expected bgCalls=%d vpCalls=%d, got %d/%d", workers, workers, bgCalls, vpCalls)
	}
	for _, m := range bgModels {
		if m != "bg-model" {
			t.Errorf("bgRunner saw wrong model %q", m)
		}
	}
	for _, m := range vpModels {
		if m != "vp-model" {
			t.Errorf("vpRunner saw wrong model %q", m)
		}
	}
}

func TestValidateVoicePolishModelPatchOpenAIIncomplete(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	reg := harness.NewRegistry()
	reg.Register(&bgMockHarness{kind: "mock", reply: "mock"})
	cfg := &config.HubConfig{
		DefaultHarness: "mock",
		Bots:           []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "mock"}},
	}
	h := New(cfg, nil, nil, reg)
	defer h.Close()

	prov := config.BackgroundModelProviderOpenAI
	baseURL := "https://api.openai.com/v1"
	model := "gpt-4o-mini"

	errOnlyBase := h.ValidateVoicePolishModelPatch(BackgroundModelConfigPatch{Provider: &prov, BaseURL: &baseURL})
	if errOnlyBase == nil {
		t.Fatal("expected error when OpenAI patch has only baseUrl")
	}
	if !strings.HasPrefix(errOnlyBase.Error(), "voicePolishModel") || strings.Contains(errOnlyBase.Error(), "backgroundModel.") {
		t.Fatalf("expected voicePolishModel prefix error, got %q", errOnlyBase.Error())
	}

	errOnlyModel := h.ValidateVoicePolishModelPatch(BackgroundModelConfigPatch{Provider: &prov, Model: &model})
	if errOnlyModel == nil {
		t.Fatal("expected error when OpenAI patch has only model")
	}
	if !strings.HasPrefix(errOnlyModel.Error(), "voicePolishModel") || strings.Contains(errOnlyModel.Error(), "backgroundModel.") {
		t.Fatalf("expected voicePolishModel prefix error, got %q", errOnlyModel.Error())
	}

	envKey := "${TEST_VP_KEY}"
	errEnvRef := h.ValidateVoicePolishModelPatch(BackgroundModelConfigPatch{APIKey: &envKey})
	if errEnvRef == nil {
		t.Fatal("expected error for env ref in APIKey patch")
	}
	if !strings.Contains(errEnvRef.Error(), "voicePolishModel.") || strings.Contains(errEnvRef.Error(), "backgroundModel.") {
		t.Fatalf("expected voicePolishModel. prefix on env ref error, got %q", errEnvRef.Error())
	}
}

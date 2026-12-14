package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackgroundModelOpenAIExecutionAndRedaction(t *testing.T) {
	var gotAuth string
	var gotModel string
	var gotPrompt string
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
		gotModel = req.Model
		if len(req.Messages) > 0 {
			gotPrompt = req.Messages[len(req.Messages)-1].Content
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-4o-mini","choices":[{"message":{"content":"OK"}}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	cfg := &config.HubConfig{
		ConfigPath:     cfgPath,
		DefaultHarness: "mock",
		Bots: []config.BotConfig{
			{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "mock"},
		},
		Memory: &config.MemoryConfig{
			Dream: &config.MemoryDreamConfig{
				Model: "legacy-dream-model",
			},
		},
	}
	if err := os.WriteFile(cfgPath, []byte(`{"defaultHarness":"mock","bots":[{"id":"assistant","name":"Assistant","workspace":"`+dir+`","harness":"mock"}],"memory":{"dream":{"model":"legacy-dream-model"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&bgMockHarness{kind: "mock", reply: "mock-reply"})
	h := New(cfg, nil, nil, reg)
	defer h.Close()

	before := h.BackgroundModelConfig()
	if !before.Configured || before.LegacyDreamModel != "legacy-dream-model" {
		t.Fatalf("expected legacy fallback configured, got %+v", before)
	}

	prov := config.BackgroundModelProviderOpenAI
	baseURL := srv.URL
	model := "gpt-4o-mini"
	apiKey := "sk-test-secret-123"
	if err := h.SetBackgroundModelConfig(BackgroundModelConfigPatch{
		Provider: &prov,
		BaseURL:  &baseURL,
		Model:    &model,
		APIKey:   &apiKey,
	}); err != nil {
		t.Fatalf("SetBackgroundModelConfig failed: %v", err)
	}

	after := h.BackgroundModelConfig()
	if !after.Configured || after.Provider != "openai" || !after.HasAPIKey || after.LegacyDreamModel != "" {
		t.Fatalf("unexpected redacted config: %+v", after)
	}
	if h.cfg.Memory.Dream.Model != "" {
		t.Fatalf("expected legacy memory.dream.model cleared after configuring backgroundModel, got %q", h.cfg.Memory.Dream.Model)
	}

	res, err := h.RunBackgroundTask(context.Background(), BackgroundRunOptions{
		Kind:       BgTaskSessionFlush,
		BotID:      "assistant",
		Prompt:     "extract notes",
		TimeoutSec: 10,
	})
	if err != nil {
		t.Fatalf("RunBackgroundTask openai failed: %v", err)
	}
	if res.Text != "OK" || res.InputTokens != 12 || res.OutputTokens != 3 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if gotAuth != "Bearer sk-test-secret-123" || gotModel != "gpt-4o-mini" || gotPrompt != "extract notes" {
		t.Fatalf("unexpected request: auth=%q model=%q prompt=%q", gotAuth, gotModel, gotPrompt)
	}

	testRes := h.TestBackgroundModel(context.Background(), nil)
	if !testRes.OK || testRes.Reply != "OK" {
		t.Fatalf("expected TestBackgroundModel OK, got %+v", testRes)
	}

	clearKey := true
	if err := h.SetBackgroundModelConfig(BackgroundModelConfigPatch{ClearAPIKey: &clearKey}); err != nil {
		t.Fatalf("clear apiKey failed: %v", err)
	}
	if h.BackgroundModelConfig().HasAPIKey {
		t.Fatalf("expected HasAPIKey false after clear")
	}
}

func TestBackgroundModelHarnessDecouplesFromBotHarness(t *testing.T) {
	dir := t.TempDir()
	botRunner := &bgMockHarness{kind: "bot-harness", reply: "from-bot-harness"}
	bgRunner := &bgMockHarness{kind: "bg-harness", reply: "from-bg-harness"}
	reg := harness.NewRegistry()
	reg.Register(botRunner)
	reg.Register(bgRunner)

	cfg := &config.HubConfig{
		DefaultHarness: "bot-harness",
		BackgroundModel: &config.BackgroundModelConfig{
			Provider: config.BackgroundModelProviderHarness,
			Harness:  "bg-harness",
			Model:    "fast-mini",
		},
		Bots: []config.BotConfig{
			{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "bot-harness"},
		},
	}
	h := New(cfg, nil, nil, reg)
	defer h.Close()

	res, err := h.RunBackgroundTask(context.Background(), BackgroundRunOptions{
		Kind:       BgTaskMemoryDream,
		BotID:      "assistant",
		Prompt:     "consolidate",
		TimeoutSec: 10,
	})
	if err != nil {
		t.Fatalf("RunBackgroundTask harness failed: %v", err)
	}
	if res.Text != "from-bg-harness" || res.Harness != "bg-harness" || res.Model != "fast-mini" {
		t.Fatalf("unexpected harness result: %+v", res)
	}
	if botRunner.calls != 0 || bgRunner.calls != 1 {
		t.Fatalf("expected bgRunner called once and botRunner untouched, got bot=%d bg=%d", botRunner.calls, bgRunner.calls)
	}
	if !strings.HasPrefix(bgRunner.lastBot.Workspace, os.TempDir()) && !strings.Contains(bgRunner.lastBot.Workspace, "pebble-bg-") {
		t.Fatalf("expected isolated temp workspace, got %q", bgRunner.lastBot.Workspace)
	}
}

type bgMockHarness struct {
	kind    string
	reply   string
	calls   int
	lastBot config.BotConfig
}

func (m *bgMockHarness) Kind() string  { return m.kind }
func (m *bgMockHarness) Label() string { return m.kind }

func (m *bgMockHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	m.calls++
	m.lastBot = opts.Bot
	return &harness.TurnResult{
		Text:  m.reply,
		Model: opts.Bot.Model,
		Usage: harness.Usage{InputTokens: 5, OutputTokens: 2},
	}, nil
}

func (m *bgMockHarness) Models(_ context.Context) ([]string, error) { return []string{"fast-mini"}, nil }
func (m *bgMockHarness) Close()                                      {}

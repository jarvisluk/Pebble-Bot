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
	t.Parallel()
	var gotAuth, gotModel, gotPrompt string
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
		tbIf(len(req.Messages) > 0, func() { gotPrompt = req.Messages[len(req.Messages)-1].Content })
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"gpt-4o-mini","choices":[{"message":{"content":"OK"}}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	cfg := &config.HubConfig{ConfigPath: cfgPath, DefaultHarness: "mock", Bots: []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "mock"}}, Memory: &config.MemoryConfig{Dream: &config.MemoryDreamConfig{Model: "legacy-dream-model"}}}
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"defaultHarness":"mock","bots":[{"id":"assistant","name":"Assistant","workspace":"`+dir+`","harness":"mock"}],"memory":{"dream":{"model":"legacy-dream-model"}}}`), 0o600))
	reg := harness.NewRegistry()
	reg.Register(&bgMockHarness{kind: "mock", reply: "mock-reply"})
	h := New(cfg, nil, nil, reg)
	defer h.Close()
	before := h.BackgroundModelConfig()
	tbFailIf(t, !before.Configured || before.LegacyDreamModel != "legacy-dream-model", "expected legacy fallback configured, got %+v", before)
	prov, baseURL, model, apiKey := config.BackgroundModelProviderOpenAI, srv.URL, "gpt-4o-mini", "sk-test-secret-123"
	tbMustf(t, h.SetBackgroundModelConfig(BackgroundModelConfigPatch{Provider: &prov, BaseURL: &baseURL, Model: &model, APIKey: &apiKey}), "SetBackgroundModelConfig failed: %v")
	after := h.BackgroundModelConfig()
	tbFailIf(t, !after.Configured || after.Provider != "openai" || !after.HasAPIKey || after.LegacyDreamModel != "", "unexpected redacted config: %+v", after)
	tbFailIf(t, h.cfg.Memory.Dream.Model != "", "expected legacy memory.dream.model cleared after configuring backgroundModel, got %q", h.cfg.Memory.Dream.Model)
	res := tbVal(h.RunBackgroundTask(context.Background(), BackgroundRunOptions{Kind: BgTaskSessionFlush, BotID: "assistant", Prompt: "extract notes", TimeoutSec: 10}))(t, "RunBackgroundTask openai failed: %v")
	tbFailIf(t, res.Text != "OK" || res.InputTokens != 12 || res.OutputTokens != 3, "unexpected result: %+v", res)
	tbFailIf(t, gotAuth != "Bearer sk-test-secret-123" || gotModel != "gpt-4o-mini" || gotPrompt != "extract notes", "unexpected request: auth=%q model=%q prompt=%q", gotAuth, gotModel, gotPrompt)
	testRes := h.TestBackgroundModel(context.Background(), nil)
	tbFailIf(t, !testRes.OK || testRes.Reply != "OK", "expected TestBackgroundModel OK, got %+v", testRes)
	clearKey := true
	tbMustf(t, h.SetBackgroundModelConfig(BackgroundModelConfigPatch{ClearAPIKey: &clearKey}), "clear apiKey failed: %v")
	tbFailIf(t, h.BackgroundModelConfig().HasAPIKey, "expected HasAPIKey false after clear")
}
func TestBackgroundModelHarnessDecouplesFromBotHarness(t *testing.T) {
	t.Parallel()
	dir, botRunner, bgRunner, reg := t.TempDir(), &bgMockHarness{kind: "bot-harness", reply: "from-bot-harness"}, &bgMockHarness{kind: "bg-harness", reply: "from-bg-harness"}, harness.NewRegistry()
	reg.Register(botRunner)
	reg.Register(bgRunner)
	cfg := &config.HubConfig{DefaultHarness: "bot-harness", BackgroundModel: &config.BackgroundModelConfig{Provider: config.BackgroundModelProviderHarness, Harness: "bg-harness", Model: "fast-mini"}, Bots: []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: dir, Harness: "bot-harness"}}}
	h := New(cfg, nil, nil, reg)
	defer h.Close()
	res := tbVal(h.RunBackgroundTask(context.Background(), BackgroundRunOptions{Kind: BgTaskMemoryDream, BotID: "assistant", Prompt: "consolidate", TimeoutSec: 10}))(t, "RunBackgroundTask harness failed: %v")
	tbFailIf(t, res.Text != "from-bg-harness" || res.Harness != "bg-harness" || res.Model != "fast-mini", "unexpected harness result: %+v", res)
	tbLazyF(t, botRunner.calls != 0 || bgRunner.calls != 1, "expected bgRunner called once and botRunner untouched, got bot=%d bg=%d", func() []any { return []any{botRunner.calls, bgRunner.calls} })
	tbLazyF(t, !strings.HasPrefix(bgRunner.lastBot.Workspace, os.TempDir()) && !strings.Contains(bgRunner.lastBot.Workspace, "pebble-bg-"), "expected isolated temp workspace, got %q", func() []any { return []any{bgRunner.lastBot.Workspace} })
}

type bgMockHarness struct {
	kind, reply string
	calls       int
	lastBot     config.BotConfig
}

func (m *bgMockHarness) Kind() string  { return m.kind }
func (m *bgMockHarness) Label() string { return m.kind }
func (m *bgMockHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	m.calls++
	m.lastBot = opts.Bot
	return &harness.TurnResult{Text: m.reply, Model: opts.Bot.Model, Usage: harness.Usage{InputTokens: 5, OutputTokens: 2}}, nil
}
func (m *bgMockHarness) Models(_ context.Context) ([]string, error) {
	return []string{"fast-mini"}, nil
}
func (m *bgMockHarness) Close() {}

package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type permCapHarness struct {
	kind string
	caps harness.PermissionCapabilities
	fn   func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (p *permCapHarness) Kind() string                                           { return p.kind }
func (p *permCapHarness) Label() string                                          { return p.kind }
func (p *permCapHarness) Models(context.Context) ([]string, error)               { return nil, nil }
func (p *permCapHarness) Close()                                                 {}
func (p *permCapHarness) PermissionCapabilities() harness.PermissionCapabilities { return p.caps }
func (p *permCapHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if p == nil || p.fn == nil {
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: opts.SessionID}, nil
	}
	return p.fn(ctx, opts)
}

type modelCatalogHarness struct {
	kind   string
	models []string
}

func (m *modelCatalogHarness) Kind() string  { return m.kind }
func (m *modelCatalogHarness) Label() string { return m.kind }
func (m *modelCatalogHarness) Models(context.Context) ([]string, error) {
	return append([]string(nil), m.models...), nil
}
func (m *modelCatalogHarness) Close() {}
func (m *modelCatalogHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
}
func TestSetDefaultModelsBroadcastsPreviewAndValidation(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&modelCatalogHarness{kind: "opencode", models: []string{"m1", "m2"}})
	reg.Register(&modelCatalogHarness{kind: "claude", models: []string{"sonnet", "opus"}})
	reg.Register(&modelCatalogHarness{kind: "codex", models: nil})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DefaultHarness: "opencode", DefaultModel: "m1", Bots: []config.BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "opencode", Model: "m1", ModelInherited: true}, {ID: "b", Name: "B", Workspace: filepath.Join(tmp, "workspaces", "b"), Harness: "claude", Model: "", ModelInherited: true}, {ID: "c", Name: "C", Workspace: filepath.Join(tmp, "workspaces", "c"), Harness: "opencode", Model: "m1", ModelInherited: false}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	affected := h.PreviewDefaultModelsImpact("m2", map[string]string{"claude": "sonnet"})
	tbFailIf(t, len(affected) != 2 || affected[0] != "a" || affected[1] != "b", "expected affected=[a b], got %v", affected)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	tbMustf(t, h.SetDefaultModels("m2", map[string]string{"claude": "sonnet"}), "SetDefaultModels failed: %v")
	gotStatus, deadline := map[string]string{}, time.After(2*time.Second)
	for len(gotStatus) < 2 {
		select {
		case ev := <-evCh:
			if ev.Type == "bot_status" {
				if st, ok := ev.Payload.(BotStatus); ok {
					gotStatus[st.ID] = st.Model
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for bot_status events, got %+v", gotStatus)
		}
	}
	tbFailIf(t, gotStatus["a"] != "m2" || gotStatus["b"] != "sonnet", "unexpected bot_status models: %+v", gotStatus)
	if botC, ok := h.GetBot("c"); !ok || botC.Model != "m1" || botC.ModelInherited {
		t.Fatalf("expected pinned bot c untouched, got %+v", botC)
	}
	t.Cleanup(SetHarnessDetectorForTest(func(kind string) (bool, string) { return kind != "codex", "/usr/bin/" + kind }))
	t.Cleanup(SetHarnessAuthDetectorForTest(func(_ context.Context, kind string) (string, string) {
		if kind == "claude" {
			return "needs_login", "需登录"
		}
		return "ready", ""
	}))
	ctx := context.Background()
	tbFailNowIf(t, h.ValidateHarnessReady(ctx, "codex") == nil, "expected uninstalled codex to fail ValidateHarnessReady")
	tbFailNowIf(t, h.ValidateHarnessReady(ctx, "claude") == nil, "expected needs_login claude to fail ValidateHarnessReady")
	tbMustf(t, h.ValidateHarnessReady(ctx, "opencode"), "expected opencode ready, got %v")
	tbMustf(t, h.ValidateModelForHarness(ctx, "opencode", "m2"), "expected m2 valid for opencode: %v")
	tbMustf(t, h.ValidateModelForHarness(ctx, "opencode", "M2"), "expected case-insensitive M2 valid for opencode: %v")
	tbMustf(t, h.ValidateModelForHarness(ctx, "claude", "sonnet-high"), "expected effort-suffixed sonnet-high valid for claude: %v")
	if err := h.ValidateModelForHarness(ctx, "opencode", "nonexistent"); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected nonexistent model error with --force hint, got %v", err)
	}
	tbFailNowIf(t, h.ValidateGlobalDefaultModel(ctx, "claude", "anthropic/claude-sonnet") == nil, "expected provider/model rejected for defaultHarness=claude")
	tbMustf(t, h.ValidateGlobalDefaultModel(ctx, "claude", "sonnet"), "expected sonnet accepted for defaultHarness=claude: %v")
	claudeStr, emptyStr := "claude", ""
	tbFailNowIf(t, tbDrop1(h.ValidateBotUpdate(ctx, "c", BotUpdate{Harness: &claudeStr, Model: &emptyStr}, true)) == nil, "expected switching c to claude to fail when claude requires login")
	t.Cleanup(SetHarnessAuthDetectorForTest(func(_ context.Context, kind string) (string, string) { return "ready", "" }))
	tbFailNowIf(t, tbDrop1(h.ValidateBotUpdate(ctx, "c", BotUpdate{Harness: &claudeStr}, true)) == nil, "expected switching c (explicit m1) to claude without updating/inheriting model to fail strict validation")
	preview := tbVal(h.ValidateBotUpdate(ctx, "c", BotUpdate{Harness: &claudeStr, Model: &emptyStr}, true))(t, "expected switching c to claude with inherit-model to pass: %v")
	tbFailIf(t, !preview.DryRun || !preview.Valid || !preview.HarnessChanged || preview.SessionWillArchive || !preview.ModelInherited || preview.Model != "sonnet", "unexpected bot update preview: %+v", preview)
	tbMustf(t, tbDrop1(h.UpdateBot("c", BotUpdate{Harness: &claudeStr, Model: &emptyStr})), "UpdateBot to claude failed: %v")
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(tmp, "workspaces", "c", ".claude", "skills", config.PebbleSetupSkillName, "SKILL.md"))), "expected .claude skill after switching harness to claude: %v")
	badModel := "bad model\nline"
	tbFailNowIf(t, tbDrop1(h.CreateBot(CreateBotRequest{ID: "d", Name: "D", Harness: "opencode", Model: badModel})) == nil, "expected CreateBot to reject whitespace/newline model ID")
	tbFailNowIf(t, tbDrop1(h.UpdateBot("a", BotUpdate{Model: &badModel})) == nil, "expected UpdateBot to reject whitespace/newline model ID")
	tbFailNowIf(t, h.SetDefaultModels(badModel, nil) == nil, "expected SetDefaultModels to reject whitespace/newline model ID")
	tbFailNowIf(t, h.SetDesktopWorker("opencode", badModel) == nil, "expected SetDesktopWorker to reject whitespace/newline model ID")
}
func TestModelsQueriesHarnessDirectly(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&modelCatalogHarness{kind: "opencode", models: []string{"anthropic/claude-sonnet-4-5", "deepseek/deepseek-chat"}})
	reg.Register(harness.NewCodexHarness())
	reg.Register(harness.NewClaudeHarness())
	h := New(&config.HubConfig{SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "b1", Name: "B1", Workspace: filepath.Join(tmp, "ws"), Harness: "codex"}}}, store, msgStore, reg)
	defer h.Close()
	ctx := context.Background()
	ocModels := tbVal(h.Models(ctx, "opencode"))(t)
	tbFailIf(t, len(ocModels) != 2 || ocModels[0] != "anthropic/claude-sonnet-4-5", "unexpected opencode models: %#v", ocModels)
	codexModels := tbVal(h.Models(ctx, "codex"))(t)
	tbFailIf(t, len(codexModels) == 0, "unexpected empty codex models: %#v", codexModels)
	claudeModels := tbVal(h.Models(ctx, "claude"))(t)
	tbFailIf(t, len(claudeModels) != 4 || claudeModels[0] != "sonnet", "unexpected claude models: %#v", claudeModels)
}
func TestDefaultModelIsolationAndSetDefaultHarnessPropagation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&modelCatalogHarness{kind: "opencode", models: []string{"anthropic/claude-sonnet-4-5"}})
	reg.Register(&modelCatalogHarness{kind: "agy", models: []string{"gemini-4-neon-medium"}})
	cfg := &config.HubConfig{SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), DefaultHarness: "opencode", DefaultModel: "gemini-4-neon-medium", Bots: []config.BotConfig{{ID: "inh", Name: "Inherited", Workspace: filepath.Join(tmp, "ws-inh"), Harness: "opencode", HarnessInherited: true, ModelInherited: true}, {ID: "exp", Name: "Explicit", Workspace: filepath.Join(tmp, "ws-exp"), Harness: "opencode", HarnessInherited: false, Model: "anthropic/claude-sonnet-4-5", ModelInherited: false}}}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()
	tbMustf(t, h.SetDefaultHarness("agy"), "SetDefaultHarness(agy): %v")
	tbGotEq(t, cfg.DefaultModelFor("agy"), "gemini-4-neon-medium", "DefaultModelFor(agy) = %q, want gemini-4-neon-medium")
	tbGotEq(t, cfg.DefaultModelFor("opencode"), "", "DefaultModelFor(opencode) leaked global agy model: %q")
	inhBot, ok := h.GetBot("inh")
	tbFailIf(t, !ok || inhBot.Harness != "agy" || inhBot.Model != "gemini-4-neon-medium", "expected inherited bot to follow defaultHarness=agy, got %+v", inhBot)
	expBot, ok := h.GetBot("exp")
	tbFailIf(t, !ok || expBot.Harness != "opencode" || expBot.Model != "anthropic/claude-sonnet-4-5", "expected explicit bot unchanged, got %+v", expBot)
}

type customDetectHarness struct {
	kind           string
	installed      bool
	binPath        string
	modelsCalled   bool
	detectCalled   bool
}

func (c *customDetectHarness) Kind() string  { return c.kind }
func (c *customDetectHarness) Label() string { return c.kind }
func (c *customDetectHarness) Models(context.Context) ([]string, error) {
	c.modelsCalled = true
	return []string{"custom-model"}, nil
}
func (c *customDetectHarness) Close() {}
func (c *customDetectHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
}
func (c *customDetectHarness) IsCustom() bool { return true }
func (c *customDetectHarness) DetectBinary() (bool, string) {
	c.detectCalled = true
	return c.installed, c.binPath
}

func TestWarmModelsCacheUsesBinaryDetectorForCustomHarness(t *testing.T) {
	var builtinDetectedMu sync.Mutex
	var builtinDetected []string
	t.Cleanup(SetHarnessDetectorForTest(func(kind string) (bool, string) {
		builtinDetectedMu.Lock()
		builtinDetected = append(builtinDetected, kind)
		builtinDetectedMu.Unlock()
		return kind == "opencode", "/usr/bin/" + kind
	}))

	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	installedCustom := &customDetectHarness{kind: "custom-ready", installed: true, binPath: "/usr/local/bin/custom-acp"}
	missingCustom := &customDetectHarness{kind: "custom-missing", installed: false}

	reg := harness.NewRegistry()
	reg.Register(&modelCatalogHarness{kind: "opencode", models: []string{"m1"}})
	reg.Register(installedCustom)
	reg.Register(missingCustom)

	h := New(&config.HubConfig{
		SharedDir: filepath.Join(tmp, "_shared"),
		StateFile: filepath.Join(tmp, "sessions.json"),
	}, store, nil, reg)
	defer h.Close()

	h.WarmModelsCache(context.Background())

	tbFailIf(t, !installedCustom.detectCalled || !installedCustom.modelsCalled, "expected installed custom harness to be detected via BinaryDetector and warmed")
	tbFailIf(t, !missingCustom.detectCalled || missingCustom.modelsCalled, "expected missing custom harness to be detected via BinaryDetector and skipped")
	builtinDetectedMu.Lock()
	detected := append([]string(nil), builtinDetected...)
	builtinDetectedMu.Unlock()
	for _, k := range detected {
		tbFailIf(t, k == "custom-ready" || k == "custom-missing", "expected detectHarnessFunc not to be called for custom harness %q", k)
	}
}

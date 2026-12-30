package harness

import (
	"bot-hub/internal/config"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveClaudeModelOptions(t *testing.T) {
	m, eff, fast := resolveClaudeModelOptions(config.BotConfig{
		Model:        "opus:xhigh",
		ModelOptions: map[string]string{"fastMode": "true"},
	})
	if m != "opus" || eff != "xhigh" || !fast {
		t.Fatalf("got (%q, %q, %v), want (opus, xhigh, true)", m, eff, fast)
	}
	// Explicit modelOptions.effort overrides suffix.
	m2, eff2, fast2 := resolveClaudeModelOptions(config.BotConfig{
		Model:        "sonnet-low",
		ModelOptions: map[string]string{"effort": "max", "fastMode": "false"},
	})
	if m2 != "sonnet" || eff2 != "max" || fast2 {
		t.Fatalf("got (%q, %q, %v), want (sonnet, max, false)", m2, eff2, fast2)
	}
	// Unknown effort is ignored cleanly.
	m3, eff3, _ := resolveClaudeModelOptions(config.BotConfig{
		Model:        "claude-sonnet-4-6",
		ModelOptions: map[string]string{"effort": "bogus"},
	})
	if m3 != "claude-sonnet-4-6" || eff3 != "" {
		t.Fatalf("got (%q, %q), want (claude-sonnet-4-6, empty)", m3, eff3)
	}
}

func TestResolveCodexModelOptions(t *testing.T) {
	m, eff, fast := resolveCodexModelOptions(config.BotConfig{
		Model:        "gpt-5.4",
		ModelOptions: map[string]string{"effort": "xhigh", "fastMode": "true"},
	})
	if m != "gpt-5.4" || eff != "xhigh" || !fast {
		t.Fatalf("got (%q, %q, %v), want (gpt-5.4, xhigh, true)", m, eff, fast)
	}
	m2, eff2, fast2 := resolveCodexModelOptions(config.BotConfig{
		Model: "gpt-5.3-codex:minimal",
	})
	if m2 != "gpt-5.3-codex" || eff2 != "minimal" || fast2 {
		t.Fatalf("got (%q, %q, %v), want (gpt-5.3-codex, minimal, false)", m2, eff2, fast2)
	}
}

func TestExtractACPOptionDescriptorsIntensityOrder(t *testing.T) {
	entries := []acpConfigOptionEntry{
		{ID: "model", Category: "model", Options: []struct {
			Value   string `json:"value"`
			Name    string `json:"name"`
			Options []struct {
				Value string `json:"value"`
				Name  string `json:"name"`
			} `json:"options"`
		}{{Value: "m1", Name: "M1"}}},
		{
			ID:       "thought_level",
			Name:     "Reasoning Effort",
			Category: "thought_level",
			Options: []struct {
				Value   string `json:"value"`
				Name    string `json:"name"`
				Options []struct {
					Value string `json:"value"`
					Name  string `json:"name"`
				} `json:"options"`
			}{
				{Value: "xhigh", Name: "Extra High"},
				{Value: "high", Name: "High"},
				{Value: "low", Name: "Low"},
				{Value: "max", Name: "Max"},
				{Value: "medium", Name: "Medium"},
			},
		},
	}
	descs, thoughtID := extractACPOptionDescriptors(entries)
	if thoughtID != "thought_level" {
		t.Fatalf("thoughtID=%q, want thought_level", thoughtID)
	}
	if len(descs) != 1 || descs[0].ID != "thought_level" {
		t.Fatalf("unexpected descriptors: %+v", descs)
	}
	want := []string{"low", "medium", "high", "xhigh", "max"}
	if len(descs[0].Options) != len(want) {
		t.Fatalf("got %d options, want %d", len(descs[0].Options), len(want))
	}
	for i, w := range want {
		if descs[0].Options[i].Value != w {
			t.Fatalf("option[%d]=%q, want %q (all=%+v)", i, descs[0].Options[i].Value, w, descs[0].Options)
		}
	}
}

func TestModelOptionDescriptorsOfBuiltins(t *testing.T) {
	cl := ModelOptionDescriptorsOf(NewClaudeHarness())
	if len(cl) != 2 || cl[0].ID != ModelOptionIDEffort || cl[1].ID != ModelOptionIDFastMode {
		t.Fatalf("unexpected claude descriptors: %+v", cl)
	}
	cx := ModelOptionDescriptorsOf(NewCodexHarness())
	if len(cx) != 2 || cx[0].ID != ModelOptionIDEffort || cx[1].ID != ModelOptionIDFastMode {
		t.Fatalf("unexpected codex descriptors: %+v", cx)
	}
	oc := ModelOptionDescriptorsOf(NewOpenCodeHarness(""))
	if len(oc) != 1 || oc[0].ID != ModelOptionIDEffort {
		t.Fatalf("unexpected opencode descriptors: %+v", oc)
	}
	pi := ModelOptionDescriptorsOf(NewPiHarness())
	if len(pi) != 1 || pi[0].ID != ModelOptionIDEffort || len(pi[0].Options) != 7 {
		t.Fatalf("unexpected pi descriptors: %+v", pi)
	}
}

func TestSessionContextHarnessAutoRotate(t *testing.T) {
	var nilSC *config.SessionContextConfig
	if nilSC.IsAutoRotateForHarness("claude") {
		t.Fatal("nil SessionContextConfig should default autoRotate=false")
	}
	base := &config.SessionContextConfig{
		HarnessAutoRotate: map[string]bool{"claude": false, "codex": true},
	}
	if base.IsAutoRotateForHarness("claude") {
		t.Fatal("expected claude autoRotate=false")
	}
	if !base.IsAutoRotateForHarness("codex") || base.IsAutoRotateForHarness("pi") {
		t.Fatal("expected codex=true and unspecified pi=false")
	}
	merged := base.Merge(&config.SessionContextConfig{
		HarnessAutoRotate: map[string]bool{"pi": true},
	})
	if merged.IsAutoRotateForHarness("claude") || !merged.IsAutoRotateForHarness("pi") || !merged.IsAutoRotateForHarness("codex") {
		t.Fatalf("unexpected merged HarnessAutoRotate: %+v", merged.HarnessAutoRotate)
	}
	cleared := merged.Merge(&config.SessionContextConfig{ClearHarnessAutoRotate: true})
	if len(cleared.HarnessAutoRotate) != 0 || cleared.IsAutoRotateForHarness("codex") {
		t.Fatalf("expected ClearHarnessAutoRotate to reset map, got %+v", cleared.HarnessAutoRotate)
	}
}

func TestClaudeProviderFromEnvIgnoresHostEnv(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "1")
	t.Setenv("CLAUDE_CODE_USE_VERTEX", "1")
	t.Setenv("CLAUDE_CODE_USE_FOUNDRY", "1")
	t.Setenv("ANTHROPIC_BASE_URL", "https://open.bigmodel.cn/api/anthropic")
	if got := claudeProviderFromEnv(); got != "anthropic" {
		t.Fatalf("claudeProviderFromEnv() = %q, want anthropic (host env is stripped by child process)", got)
	}
	if got := claudeProviderFromEnv(map[string]string{"CLAUDE_CODE_USE_BEDROCK": "0"}); got != "anthropic" {
		t.Fatalf("explicit CLAUDE_CODE_USE_BEDROCK=0 must not fall through to host env, got %q", got)
	}
	if got := claudeProviderFromEnv(map[string]string{"ANTHROPIC_BASE_URL": "https://api.anthropic.com"}); got != "anthropic" {
		t.Fatalf("explicit official ANTHROPIC_BASE_URL should resolve to anthropic, got %q", got)
	}
	if got := claudeProviderFromEnv(map[string]string{"CLAUDE_CODE_USE_FOUNDRY": "1"}); got != "foundry" {
		t.Fatalf("CLAUDE_CODE_USE_FOUNDRY=1 = %q, want foundry", got)
	}
}

func TestClaudeProviderMultiLayerSettingsPrecedence(t *testing.T) {
	cfgDir := t.TempDir()
	ws := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)
	writeJSON := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	// Layer 5: <cfgDir>/settings.json
	writeJSON(filepath.Join(cfgDir, "settings.json"), `{"env":{"CLAUDE_CODE_USE_BEDROCK":"1","ANTHROPIC_BASE_URL":"https://cfg-base.example.com/v1"}}`)
	if got := claudeProviderFromEnvWithWorkspace(ws); got != "bedrock" {
		t.Fatalf("layer 5 bedrock = %q, want bedrock", got)
	}

	// Layer 4: <cfgDir>/settings.local.json overrides BEDROCK=0, leaving ANTHROPIC_BASE_URL from layer 5.
	writeJSON(filepath.Join(cfgDir, "settings.local.json"), `{"env":{"CLAUDE_CODE_USE_BEDROCK":"0"}}`)
	if got := claudeProviderFromEnvWithWorkspace(ws); got != "cfg-base.example.com" {
		t.Fatalf("layer 4 disables bedrock -> layer 5 baseURL = %q, want cfg-base.example.com", got)
	}

	// Layer 3: <workspace>/.claude/settings.json sets FOUNDRY=1.
	writeJSON(filepath.Join(ws, ".claude", "settings.json"), `{"env":{"CLAUDE_CODE_USE_FOUNDRY":"true"}}`)
	if got := claudeProviderFromEnvWithWorkspace(ws); got != "foundry" {
		t.Fatalf("layer 3 foundry = %q, want foundry", got)
	}

	// Layer 2: <workspace>/.claude/settings.local.json disables FOUNDRY=0 and clears ANTHROPIC_BASE_URL="".
	writeJSON(filepath.Join(ws, ".claude", "settings.local.json"), `{"env":{"CLAUDE_CODE_USE_FOUNDRY":"0","ANTHROPIC_BASE_URL":""}}`)
	if got := claudeProviderFromEnvWithWorkspace(ws); got != "anthropic" {
		t.Fatalf("layer 2 clears foundry and baseURL = %q, want anthropic", got)
	}

	// Layer 1: ExtraEnv overrides bot.Env which overrides workspace settings.local.json.
	botEnv := map[string]string{"CLAUDE_CODE_USE_VERTEX": "1"}
	extraEnv := map[string]string{"CLAUDE_CODE_USE_VERTEX": "0", "ANTHROPIC_BASE_URL": "https://extra-relay.example.com:8443/v1"}
	if got := claudeProviderFromEnvWithWorkspace(ws, extraEnv, botEnv); got != "extra-relay.example.com" {
		t.Fatalf("layer 1 ExtraEnv overrides bot.Env = %q, want extra-relay.example.com", got)
	}
}

func TestProviderFromURLValueEdgeCases(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{raw: "", want: "anthropic"},
		{raw: "   ", want: "anthropic"},
		{raw: "https://api.anthropic.com", want: "anthropic"},
		{raw: "https://api.anthropic.com:443/v1", want: "anthropic"},
		{raw: "api.anthropic.com/v1", want: "anthropic"},
		{raw: "open.bigmodel.cn/api/anthropic", want: "open.bigmodel.cn"},
		{raw: "https://relay.example.com:8443/v1", want: "relay.example.com"},
		{raw: "http://", want: "custom"},
		{raw: ":::", want: "custom"},
		{raw: "https://bad host/v1", want: "custom"},
	}
	for _, tc := range cases {
		if got := providerFromURLValue(tc.raw, "anthropic", "anthropic.com"); got != tc.want {
			t.Fatalf("providerFromURLValue(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestResolveOpenCodeAnthropicProvider(t *testing.T) {
	xdg := t.TempDir()
	ws := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	writeFile := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	// Default with no config or env.
	if got := resolveOpenCodeAnthropicProvider(ws, ""); got != "anthropic" {
		t.Fatalf("default = %q, want anthropic", got)
	}

	// Bot env ANTHROPIC_BASE_URL fallback.
	if got := resolveOpenCodeAnthropicProvider(ws, "", map[string]string{"ANTHROPIC_BASE_URL": "https://env-relay.example.com/v1"}); got != "env-relay.example.com" {
		t.Fatalf("bot env relay = %q, want env-relay.example.com", got)
	}

	// Global ~/.config/opencode/opencode.json override.
	writeFile(filepath.Join(xdg, "opencode", "opencode.json"), `{"provider":{"anthropic":{"options":{"baseURL":"https://global-relay.example.com:8443/v1"}}}}`)
	if got := resolveOpenCodeAnthropicProvider(ws, ""); got != "global-relay.example.com" {
		t.Fatalf("global opencode.json = %q, want global-relay.example.com", got)
	}

	// Workspace opencode.json overrides global opencode.json.
	writeFile(filepath.Join(ws, "opencode.json"), `{"provider":{"anthropic":{"options":{"baseURL":"https://ws-relay.example.com/anthropic"}}}}`)
	if got := resolveOpenCodeAnthropicProvider(ws, ""); got != "ws-relay.example.com" {
		t.Fatalf("workspace opencode.json = %q, want ws-relay.example.com", got)
	}

	// Official anthropic.com baseURL stays "anthropic".
	writeFile(filepath.Join(ws, "opencode.json"), `{"provider":{"anthropic":{"options":{"baseURL":"https://api.anthropic.com:443/v1"}}}}`)
	if got := resolveOpenCodeAnthropicProvider(ws, ""); got != "anthropic" {
		t.Fatalf("official baseURL = %q, want anthropic", got)
	}

	// Malformed baseURL conservatively maps to "custom".
	writeFile(filepath.Join(ws, "opencode.json"), `{"provider":{"anthropic":{"options":{"baseURL":":::"}}}}`)
	if got := resolveOpenCodeAnthropicProvider(ws, ""); got != "custom" {
		t.Fatalf("malformed baseURL = %q, want custom", got)
	}
}

func TestModelOptionDescriptorJSONCompatibilityAndSorting(t *testing.T) {
	desc := ModelOptionDescriptor{
		ID:    ModelOptionIDEffort,
		Kind:  ModelOptionKindSelect,
		Label: "Thinking level",
		Options: SortThinkingChoices([]OptionChoice{
			{Value: "extra-high", Label: "Extra High"},
			{Value: "low", Label: "Low"},
			{Value: "auto", Label: "Auto"},
			{Value: "none", Label: "None"},
		}),
	}
	wantOrder := []string{"none", "auto", "low", "extra-high"}
	for i, want := range wantOrder {
		if desc.Options[i].Value != want {
			t.Fatalf("sorted[%d] = %q, want %q", i, desc.Options[i].Value, want)
		}
	}
	raw, err := json.Marshal(desc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}
	if _, ok := obj["options"]; !ok {
		t.Fatalf("expected options key in JSON: %s", string(raw))
	}
	if _, ok := obj["choices"]; !ok {
		t.Fatalf("expected choices key in JSON for client compatibility: %s", string(raw))
	}
	var roundTrip ModelOptionDescriptor
	if err := json.Unmarshal([]byte(`{"id":"effort","kind":"select","choices":[{"value":"high","label":"High"}]}`), &roundTrip); err != nil {
		t.Fatalf("unmarshal choices-only: %v", err)
	}
	if len(roundTrip.Options) != 1 || roundTrip.Options[0].Value != "high" {
		t.Fatalf("roundTrip.Options = %+v, want [high]", roundTrip.Options)
	}
}

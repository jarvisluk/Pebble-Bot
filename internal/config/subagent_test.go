package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveSubagentTargetPrecedenceAndIsolation(t *testing.T) {
	t.Parallel()
	hubCfg := &HubConfig{
		DefaultHarness:  "claude",
		DefaultModel:    "claude-haiku-4-5",
		SubagentHarness: "codex",
		SubagentModel:   "gpt-5-codex",
	}
	hubCfg.DefaultModels = map[string]string{
		"claude":   "claude-sonnet-4-5",
		"codex":    "gpt-5-mini",
		"opencode": "anthropic/claude-opus-4-5",
	}

	// Tier 1: Explicit request overrides everything.
	bot := BotConfig{
		ID:              "ops",
		Harness:         "claude",
		Model:           "claude-haiku-4-5",
		SubagentHarness: "opencode",
		SubagentModel:   "anthropic/claude-sonnet-4-5",
	}
	h, m := bot.ResolveSubagentTarget(hubCfg, "codex", "gpt-5.4")
	tbGotEq(t, h, "codex", "tier1 harness mismatch: %q")
	tbGotEq(t, m, "gpt-5.4", "tier1 model mismatch: %q")

	// Tier 1 harness without explicit model must NOT leak bot or hub model from a different harness.
	h, m = bot.ResolveSubagentTarget(hubCfg, "claude", "")
	tbGotEq(t, h, "claude", "tier1 cross-harness target mismatch: %q")
	tbGotEq(t, m, "claude-haiku-4-5", "tier1 cross-harness model should fall back to bot.Model, got %q")

	// Tier 2: Bot override wins over hub default.
	h, m = bot.ResolveSubagentTarget(hubCfg, "", "")
	tbGotEq(t, h, "opencode", "tier2 harness mismatch: %q")
	tbGotEq(t, m, "anthropic/claude-sonnet-4-5", "tier2 model mismatch: %q")

	// Tier 3: Hub global subagent default wins over bot main harness/model.
	botNoOverride := BotConfig{
		ID:      "ops",
		Harness: "claude",
		Model:   "claude-haiku-4-5",
	}
	h, m = botNoOverride.ResolveSubagentTarget(hubCfg, "", "")
	tbGotEq(t, h, "codex", "tier3 harness mismatch: %q")
	tbGotEq(t, m, "gpt-5-codex", "tier3 model mismatch: %q")

	// Tier 3 cross-harness: bot sets only SubagentHarness matching hubCfg.SubagentHarness uses hubCfg.SubagentModel.
	botSameHarnessOnly := BotConfig{
		ID:              "ops",
		Harness:         "claude",
		Model:           "claude-haiku-4-5",
		SubagentHarness: "codex",
	}
	h, m = botSameHarnessOnly.ResolveSubagentTarget(hubCfg, "", "")
	tbGotEq(t, h, "codex", "tier3 same-harness harness mismatch: %q")
	tbGotEq(t, m, "gpt-5-codex", "tier3 same-harness model mismatch: %q")

	// Tier 3 cross-harness: bot sets different SubagentHarness, hubCfg.SubagentModel must NOT leak.
	botDiffHarnessOnly := BotConfig{
		ID:              "ops",
		Harness:         "claude",
		Model:           "claude-haiku-4-5",
		SubagentHarness: "opencode",
	}
	h, m = botDiffHarnessOnly.ResolveSubagentTarget(hubCfg, "", "")
	tbGotEq(t, h, "opencode", "tier3 diff-harness harness mismatch: %q")
	tbGotEq(t, m, "anthropic/claude-opus-4-5", "tier3 diff-harness model should fall back to DefaultModelFor, got %q")

	// Tier 4: When both bot and hub subagent defaults are empty, preserve current bot harness/model.
	emptyHub := &HubConfig{DefaultHarness: "claude"}
	h, m = botNoOverride.ResolveSubagentTarget(emptyHub, "", "")
	tbGotEq(t, h, "claude", "tier4 harness mismatch: %q")
	tbGotEq(t, m, "claude-haiku-4-5", "tier4 model mismatch: %q")

	// Tier 4 with bot overriding only SubagentModel (empty SubagentHarness) keeps bot harness.
	botModelOnly := BotConfig{
		ID:            "ops",
		Harness:       "claude",
		Model:         "claude-haiku-4-5",
		SubagentModel: "claude-opus-4-5",
	}
	h, m = botModelOnly.ResolveSubagentTarget(emptyHub, "", "")
	tbGotEq(t, h, "claude", "tier4 model-only harness mismatch: %q")
	tbGotEq(t, m, "claude-opus-4-5", "tier4 model-only model mismatch: %q")
}

func TestPortableSubagentWorkerLWWAndPerBotOverride(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	raw := `{
  "subagentHarness": "claude",
  "subagentModel": "sonnet",
  "subagentWorkerUpdatedAt": "2026-12-18T10:00:00Z",
  "bots": [
    {
      "id": "assistant",
      "name": "Assistant",
      "harness": "claude",
      "model": "haiku",
      "subagentHarness": "claude",
      "subagentModel": "sonnet"
    }
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))
	localCfg, _, err := Load(tmp, cfgPath)
	tbMust(t, err)

	// Export includes global and per-bot subagent fields.
	strPtr := func(s string) *string { return &s }
	exported := ExportPortable(localCfg, "host-a")
	tbFailIf(t, exported.SubagentHarness == nil || *exported.SubagentHarness != "claude", "exported SubagentHarness mismatch: %v", exported.SubagentHarness)
	tbFailIf(t, exported.SubagentModel == nil || *exported.SubagentModel != "sonnet", "exported SubagentModel mismatch: %v", exported.SubagentModel)
	tbGotEq(t, exported.SubagentWorkerUpdatedAt, "2026-12-18T10:00:00Z", "exported SubagentWorkerUpdatedAt mismatch: %q")
	if len(exported.Bots) != 1 || exported.Bots[0].SubagentHarness == nil || *exported.Bots[0].SubagentHarness != "claude" || exported.Bots[0].SubagentModel == nil || *exported.Bots[0].SubagentModel != "sonnet" {
		t.Fatalf("exported bot missing subagent fields: %+v", exported.Bots)
	}

	// Older remote global timestamp must NOT overwrite newer local subagent worker.
	stale := PortableBundle{
		Version:                 1,
		SubagentHarness:         strPtr("codex"),
		SubagentModel:           strPtr("gpt-5-mini"),
		SubagentWorkerUpdatedAt: "2026-12-18T09:00:00Z",
	}
	changed, _, _, err := ApplyPortable(localCfg, stale)
	tbMust(t, err)
	tbFailIf(t, changed, "stale remote subagent worker should not apply")
	tbGotEq(t, localCfg.SubagentHarness, "claude", "stale update overwrote SubagentHarness: %q")
	tbGotEq(t, localCfg.SubagentModel, "sonnet", "stale update overwrote SubagentModel: %q")

	// Newer remote global timestamp + bot update applies cleanly.
	newer := PortableBundle{
		Version:                 1,
		SubagentHarness:         strPtr("codex"),
		SubagentModel:           strPtr("gpt-5-codex"),
		SubagentWorkerUpdatedAt: "2026-12-18T11:00:00Z",
		Bots: []PortableBotConfig{
			{
				ID:              "assistant",
				Name:            "Assistant",
				Harness:         strPtr("claude"),
				Model:           strPtr("haiku"),
				SubagentHarness: strPtr("opencode"),
				SubagentModel:   strPtr("anthropic/claude-opus-4-5"),
				UpdatedAt:       "2026-12-18T11:00:00Z",
			},
			{
				ID:              "debugger",
				Name:            "Debugger",
				Harness:         strPtr("claude"),
				Model:           strPtr("haiku"),
				SubagentHarness: strPtr("codex"),
				SubagentModel:   strPtr("gpt-5-codex"),
				UpdatedAt:       "2026-12-18T11:00:00Z",
			},
		},
	}
	changed, added, updated, err := ApplyPortable(localCfg, newer)
	tbMust(t, err)
	tbFailIf(t, !changed || len(added) != 1 || added[0] != "debugger" || len(updated) != 1 || updated[0] != "assistant", "unexpected apply result: changed=%v added=%v updated=%v", changed, added, updated)
	tbGotEq(t, localCfg.SubagentHarness, "codex", "newer SubagentHarness not applied: %q")
	tbGotEq(t, localCfg.SubagentModel, "gpt-5-codex", "newer SubagentModel not applied: %q")
	tbGotEq(t, localCfg.Bots[0].SubagentHarness, "opencode", "bot SubagentHarness not updated: %q")
	tbGotEq(t, localCfg.Bots[0].SubagentModel, "anthropic/claude-opus-4-5", "bot SubagentModel not updated: %q")
	tbGotEq(t, localCfg.Bots[1].SubagentHarness, "codex", "new bot SubagentHarness not set: %q")
	tbGotEq(t, localCfg.Bots[1].SubagentModel, "gpt-5-codex", "new bot SubagentModel not set: %q")
}

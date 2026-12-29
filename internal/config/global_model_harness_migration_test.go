package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGlobalModelHarnessMigrationIdempotentAndPreservesPinned(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	raw := `{
		"defaultHarness": "claude",
		"defaultModel": "sonnet",
		"defaultModels": {
			"claude": "sonnet",
			"codex": "gpt-5"
		},
		"bots": [
			{"id": "follow-empty-model", "name": "Follow Empty", "workspace": "./workspaces/a", "harness": "claude"},
			{"id": "follow-match-model", "name": "Follow Match", "workspace": "./workspaces/b", "harness": "claude", "model": "sonnet"},
			{"id": "pinned-custom-model", "name": "Pinned Custom", "workspace": "./workspaces/c", "harness": "claude", "model": "opus"},
			{"id": "other-harness-match-model", "name": "Other Match", "workspace": "./workspaces/d", "harness": "codex", "model": "gpt-5"},
			{"id": "other-harness-custom-model", "name": "Other Custom", "workspace": "./workspaces/e", "harness": "codex", "model": "gpt-5-mini"}
		]
	}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write bots.json: %v", err)
	}
	cfg, _, err := Load(root, cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	migrated, err := MigrateGlobalModelHarness(cfg, "claude")
	if err != nil {
		t.Fatalf("MigrateGlobalModelHarness: %v", err)
	}
	if !migrated {
		t.Fatal("expected migration to run on first call")
	}
	byID := map[string]BotConfig{}
	for _, b := range cfg.Bots {
		byID[b.ID] = b
	}
	if !byID["follow-empty-model"].HarnessInherited || !byID["follow-empty-model"].ModelInherited {
		t.Fatalf("follow-empty-model should inherit harness+model, got %+v", byID["follow-empty-model"])
	}
	if !byID["follow-match-model"].HarnessInherited || !byID["follow-match-model"].ModelInherited {
		t.Fatalf("follow-match-model should inherit harness+model, got %+v", byID["follow-match-model"])
	}
	if byID["pinned-custom-model"].HarnessInherited || byID["pinned-custom-model"].Harness != "claude" || byID["pinned-custom-model"].ModelInherited || byID["pinned-custom-model"].Model != "opus" {
		t.Fatalf("pinned-custom-model must preserve explicit harness+model, got %+v", byID["pinned-custom-model"])
	}
	if byID["other-harness-match-model"].HarnessInherited || byID["other-harness-match-model"].Harness != "codex" || !byID["other-harness-match-model"].ModelInherited {
		t.Fatalf("other-harness-match-model should keep codex harness and inherit codex model, got %+v", byID["other-harness-match-model"])
	}
	if byID["other-harness-custom-model"].HarnessInherited || byID["other-harness-custom-model"].ModelInherited || byID["other-harness-custom-model"].Model != "gpt-5-mini" {
		t.Fatalf("other-harness-custom-model must preserve explicit harness+model, got %+v", byID["other-harness-custom-model"])
	}

	// Verify persisted raw file has migration flag and cleared inherited fields.
	diskBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read bots.json: %v", err)
	}
	var diskCfg HubConfig
	if err := json.Unmarshal(diskBytes, &diskCfg); err != nil {
		t.Fatalf("unmarshal bots.json: %v", err)
	}
	if !diskCfg.GlobalModelHarnessMigrated {
		t.Fatal("expected globalModelHarnessMigrated=true persisted to disk")
	}
	diskByID := map[string]BotConfig{}
	for _, b := range diskCfg.Bots {
		diskByID[b.ID] = b
	}
	if diskByID["follow-empty-model"].Harness != "" || diskByID["follow-match-model"].Harness != "" || diskByID["follow-match-model"].Model != "" {
		t.Fatalf("expected migrated bots cleared on disk, got %+v", diskByID)
	}
	if diskByID["pinned-custom-model"].Harness != "claude" || diskByID["pinned-custom-model"].Model != "opus" {
		t.Fatalf("expected pinned-custom-model intact on disk, got %+v", diskByID["pinned-custom-model"])
	}

	// Second call is an idempotent no-op.
	migrated2, err := MigrateGlobalModelHarness(&diskCfg, "claude")
	if err != nil || migrated2 {
		t.Fatalf("expected second migration to be no-op, got migrated=%v err=%v", migrated2, err)
	}
}

func TestPreExpiryWarmCompatOldJSONIgnoredAndCleaned(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	raw := `{
		"sessionContext": {
			"autoRotate": true,
			"preExpiryWarmCompact": true,
			"preExpiryWarmHarnesses": ["claude", "opencode"],
			"minRotateTokens": 32000
		},
		"bots": [
			{
				"id": "assistant",
				"name": "Assistant",
				"workspace": "./workspaces/assistant",
				"sessionContext": {
					"preExpiryWarmCompact": false,
					"recentMessages": 12
				}
			}
		]
	}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	cfg, _, err := Load(root, cfgPath)
	if err != nil {
		t.Fatalf("expected legacy preExpiryWarmCompact config to load cleanly, got: %v", err)
	}
	if cfg.SessionContext == nil || !cfg.SessionContext.IsAutoRotate() || cfg.SessionContext.MinRotateTokens != 32000 {
		t.Fatalf("unexpected SessionContext: %+v", cfg.SessionContext)
	}
	if _, err := SaveLocal(cfg); err != nil {
		t.Fatalf("SaveLocal: %v", err)
	}
	saved, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read saved: %v", err)
	}
	if strings.Contains(string(saved), "preExpiryWarmCompact") || strings.Contains(string(saved), "preExpiryWarmHarnesses") {
		t.Fatalf("expected retired preExpiryWarmCompact fields cleaned on save, got:\n%s", string(saved))
	}
}

func TestNodeConfigPermissionsEmptySlicePersists(t *testing.T) {
	t.Parallel()
	// Explicit empty permissions [] must marshal and unmarshal as non-nil empty slice (all disabled).
	cfgEmpty := HubConfig{Node: &NodeConfig{Permissions: []string{}}}
	rawEmpty, err := json.Marshal(cfgEmpty)
	if err != nil {
		t.Fatalf("marshal empty: %v", err)
	}
	if !strings.Contains(string(rawEmpty), `"permissions":[]`) {
		t.Fatalf("expected explicit empty permissions to serialize as [], got: %s", string(rawEmpty))
	}
	var decEmpty HubConfig
	if err := json.Unmarshal(rawEmpty, &decEmpty); err != nil {
		t.Fatalf("unmarshal empty: %v", err)
	}
	if decEmpty.Node == nil || decEmpty.Node.Permissions == nil || len(decEmpty.Node.Permissions) != 0 {
		t.Fatalf("expected non-nil empty permissions after round-trip, got %#v", decEmpty.Node)
	}

	// Nil permissions must be omitted and decode as nil (default all enabled).
	cfgNil := HubConfig{Node: &NodeConfig{PriorityTier: PeerPriorityStandard}}
	rawNil, err := json.Marshal(cfgNil)
	if err != nil {
		t.Fatalf("marshal nil: %v", err)
	}
	if strings.Contains(string(rawNil), `"permissions"`) {
		t.Fatalf("expected nil permissions omitted, got: %s", string(rawNil))
	}
	var decNil HubConfig
	if err := json.Unmarshal(rawNil, &decNil); err != nil {
		t.Fatalf("unmarshal nil: %v", err)
	}
	if decNil.Node == nil || decNil.Node.Permissions != nil {
		t.Fatalf("expected nil permissions after round-trip, got %#v", decNil.Node)
	}

	// Explicit subset survives intact.
	cfgSub := HubConfig{Node: &NodeConfig{Permissions: []string{"agent", "files"}}}
	rawSub, err := json.Marshal(cfgSub)
	if err != nil {
		t.Fatalf("marshal sub: %v", err)
	}
	var decSub HubConfig
	if err := json.Unmarshal(rawSub, &decSub); err != nil {
		t.Fatalf("unmarshal sub: %v", err)
	}
	if decSub.Node == nil || !slices.Equal(decSub.Node.Permissions, []string{"agent", "files"}) {
		t.Fatalf("expected [agent files], got %#v", decSub.Node)
	}
}

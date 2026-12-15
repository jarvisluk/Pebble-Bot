package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMemoryConfigDefaultsValidationAndEnvRefs(t *testing.T) {
	var nilMem *MemoryConfig
	tbFailIf(t, !nilMem.IsEnabled() || nilMem.EffectiveCoexistence() != MemoryCoexistenceAuto || nilMem.EffectiveSnapshotMaxChars() != DefaultMemorySnapshotMaxChars || !nilMem.ShouldDisableClaudeAutoMemory() || !nilMem.DreamEnabled() || nilMem.EffectiveDreamDailyAt() != DefaultMemoryDreamDailyAt || nilMem.EffectiveDreamMinNewMessages() != DefaultMemoryDreamMinMessages, "unexpected nil MemoryConfig defaults")
	dreamOff := false
	tbFailIf(t, (&MemoryConfig{Dream: &MemoryDreamConfig{Enabled: &dreamOff}}).DreamEnabled(), "expected explicit Dream.Enabled=false to disable Dream")
	memOff := false
	tbFailIf(t, (&MemoryConfig{Enabled: &memOff}).DreamEnabled(), "expected Memory.Enabled=false to disable Dream")
	invalidCases := []*MemoryConfig{{Coexistence: "bogus"}, {SnapshotMaxChars: -1}, {Dream: &MemoryDreamConfig{DailyAt: "25:99"}}, {Dream: &MemoryDreamConfig{MinNewMessages: -2}}, {Dream: &MemoryDreamConfig{Model: "bad model with space"}}, {Embedding: &MemoryEmbedConfig{BaseURL: "ftp://invalid.local"}}, {Embedding: &MemoryEmbedConfig{Model: "bad model"}}, {Embedding: &MemoryEmbedConfig{Provider: "bogus"}}, {Embedding: &MemoryEmbedConfig{Provider: MemoryEmbedProviderLocal, LocalModel: "unknown-model"}}, {Embedding: &MemoryEmbedConfig{IdleTimeoutSec: MaxMemoryEmbedIdleSec + 1}}, {Embedding: &MemoryEmbedConfig{MirrorURL: "ftp://bad.mirror"}}}
	for i, tc := range invalidCases {
		tbFailIf(t, (ValidateMemoryConfig(tc)) == nil, "case %d (%+v): expected validation error", i, tc)
	}
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	raw := `{
  "memory": {
    "coexistence": "isolated",
    "snapshotMaxChars": 8000,
    "dream": {
      "dailyAt": "04:15",
      "model": "${TEST_DREAM_MODEL}",
      "minNewMessages": 6
    },
    "embedding": {
      "enabled": true,
      "baseUrl": "https://api.example.com/v1",
      "apiKey": "${TEST_EMBED_KEY}",
      "model": "text-embedding-3-small"
    }
  },
  "bots": [{"id": "a"}]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))
	t.Setenv("TEST_DREAM_MODEL", "magpie/fast")
	t.Setenv("TEST_EMBED_KEY", "sk-secret-embed-val")
	cfg, _, err := Load(root, cfgPath)
	tbMust(t, err)
	tbFailIf(t, cfg.Memory == nil || cfg.Memory.EffectiveCoexistence() != MemoryCoexistenceIsolated || cfg.Memory.EffectiveDreamModel() != "magpie/fast" || cfg.Memory.EffectiveEmbedding().APIKey != "sk-secret-embed-val", "unexpected loaded memory config: %+v", cfg.Memory)
	tbGotEq(t, RawMemoryEmbedAPIKeyEnvRef(cfgPath), "${TEST_EMBED_KEY}", "RawMemoryEmbedAPIKeyEnvRef = %q, want ${TEST_EMBED_KEY}")
	target, err := SaveLocal(cfg)
	tbMust(t, err)
	if disk, _ := os.ReadFile(target); strings.Contains(string(disk), "sk-secret-embed-val") || !strings.Contains(string(disk), "${TEST_EMBED_KEY}") {
		t.Fatalf("expected env ref preserved on SaveLocal:\n%s", string(disk))
	}
	remoteCfg := &HubConfig{Memory: &MemoryConfig{Coexistence: MemoryCoexistenceAuto, SnapshotMaxChars: 9500, Dream: &MemoryDreamConfig{DailyAt: "02:45", MinNewMessages: 5}, Embedding: &MemoryEmbedConfig{Enabled: true, BaseURL: "https://embed.remote/v1", APIKey: "remote-secret-must-strip", Model: "embed-v2"}}, Bots: cfg.Bots}
	bundle := ExportPortable(remoteCfg, "remote-host")
	tbFailIf(t, bundle.Memory == nil || bundle.Memory.Embedding == nil || bundle.Memory.Embedding.APIKey != "", "expected ExportPortable to strip embedding.apiKey, got %+v", bundle.Memory)
	changed, _, _, err := ApplyPortable(cfg, bundle)
	tbMust(t, err)
	tbFailNowIf(t, !changed, "expected ApplyPortable to report changed=true for memory update")
	tbLazyF(t, cfg.Memory.EffectiveSnapshotMaxChars() != 9500 || cfg.Memory.EffectiveEmbedding().BaseURL != "https://embed.remote/v1" || cfg.Memory.EffectiveEmbedding().APIKey != "sk-secret-embed-val", "unexpected in-memory config after ApplyPortable: %+v", func() []any { return []any{cfg.Memory} })
	if diskAfter, _ := os.ReadFile(cfgPath); strings.Contains(string(diskAfter), "sk-secret-embed-val") || strings.Contains(string(diskAfter), "remote-secret-must-strip") || !strings.Contains(string(diskAfter), "${TEST_EMBED_KEY}") {
		t.Fatalf("expected local ${TEST_EMBED_KEY} preserved on disk after ApplyPortable:\n%s", string(diskAfter))
	}
}

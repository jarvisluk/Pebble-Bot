package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func boolPtr(v bool) *bool { return &v }
func intPtr(v int) *int    { return &v }
func TestSessionContextConfigDefaultsMergeAndValidation(t *testing.T) {
	var nilSC *SessionContextConfig
	tbFailIf(t, nilSC.IsAutoRotate() || nilSC.IsPreExpiryWarmCompact() || nilSC.EffectiveIdleCompactGraceSec() != 0 || nilSC.ShouldShowContextStats() || nilSC.HasExplicitContextWindow() || nilSC.EffectiveContextWindowTokens() != DefaultSessionContextWindowTokens || nilSC.EffectiveContextWindowTokens() != 200000 || nilSC.EffectiveSoftCompactThresholdPct() != 50 || nilSC.EffectiveAutoCompactThresholdPct() != DefaultSessionAutoCompactThreshold || nilSC.EffectiveRecentMessages() != DefaultSessionRecentMessages || nilSC.EffectiveMinRotateTokens() != DefaultSessionMinRotateTokens || nilSC.EffectiveSeedMaxChars() != DefaultSessionSeedMaxChars || nilSC.EffectiveFallbackTTLSec() != DefaultSessionFallbackTTLSec, "unexpected nil SessionContextConfig defaults")
	tbFailIf(t, !(&SessionContextConfig{AutoRotate: boolPtr(true)}).IsAutoRotate(), "expected explicit AutoRotate=true to return IsAutoRotate()==true")
	zeroSC := &SessionContextConfig{AutoRotate: boolPtr(false), RecentMessages: intPtr(0)}
	tbFailIf(t, zeroSC.IsAutoRotate(), "expected IsAutoRotate() == false")
	tbGotEq(t, zeroSC.EffectiveRecentMessages(), 0, "EffectiveRecentMessages() = %d, want 0")
	tbGotEq(t, (&SessionContextConfig{RecentMessages: intPtr(-3)}).EffectiveRecentMessages(), 0, "negative recentMessages clamped to %d, want 0")
	if got := (&SessionContextConfig{RecentMessages: intPtr(250)}).EffectiveRecentMessages(); got != MaxSessionRecentMessages {
		t.Fatalf("oversized recentMessages clamped to %d, want %d", got, MaxSessionRecentMessages)
	}
	invalidCases := []*SessionContextConfig{{RecentMessages: intPtr(-1)}, {RecentMessages: intPtr(MaxSessionRecentMessages + 1)}, {MinRotateTokens: -100}, {SeedMaxChars: -1}, {FallbackTTLSec: -10}, {ContextWindowTokens: -1}, {ContextWindowTokens: MinSessionContextWindowTokens - 1}, {ContextWindowTokens: MaxSessionContextWindowTokens + 1}, {AutoCompactThresholdPct: -1}, {AutoCompactThresholdPct: MinSessionAutoCompactThreshold - 1}, {AutoCompactThresholdPct: MaxSessionAutoCompactThreshold + 1}}
	for i, tc := range invalidCases {
		tbFailIf(t, (ValidateSessionContextConfig(tc)) == nil, "case %d (%+v): expected validation error", i, tc)
	}
	mergedKeepWin := (&SessionContextConfig{ContextWindowTokens: 250000, AutoCompactThresholdPct: 80}).Merge(&SessionContextConfig{MinRotateTokens: 30000})
	tbFailIf(t, mergedKeepWin.ContextWindowTokens != 250000 || mergedKeepWin.AutoCompactThresholdPct != 80, "expected omitted contextWindowTokens/autoCompactThresholdPct to preserve values, got %+v", mergedKeepWin)
	clearedWin := mergedKeepWin.Merge(&SessionContextConfig{ClearContextWindow: true})
	tbFailIf(t, clearedWin.ContextWindowTokens != 0 || clearedWin.HasExplicitContextWindow() || clearedWin.ClearContextWindow, "expected ClearContextWindow to reset ContextWindowTokens to 0, got %+v", clearedWin)
	hubCfg, bot := &HubConfig{SessionContext: &SessionContextConfig{AutoRotate: boolPtr(true), RecentMessages: intPtr(20), MinRotateTokens: 30000, SeedMaxChars: 32000, FallbackTTLSec: 600, ShowContextStats: boolPtr(true)}}, BotConfig{ID: "dev", SessionContext: &SessionContextConfig{AutoRotate: boolPtr(false), RecentMessages: intPtr(0), FallbackTTLSec: 900}}
	eff := bot.EffectiveSessionContext(hubCfg)
	tbFailIf(t, eff.IsAutoRotate(), "expected bot autoRotate=false override")
	tbFailIf(t, !eff.ShouldShowContextStats(), "expected hub showContextStats=true to be inherited")
	tbLazyF(t, eff.EffectiveRecentMessages() != 0, "expected bot recentMessages=0 override, got %d", func() []any { return []any{eff.EffectiveRecentMessages()} })
	tbFailIf(t, eff.EffectiveMinRotateTokens() != 30000 || eff.EffectiveSeedMaxChars() != 32000, "expected hub minRotateTokens/seedMaxChars inherited, got %+v", eff)
	tbLazyF(t, eff.EffectiveFallbackTTLSec() != 900, "expected bot fallbackTtlSec=900 override, got %d", func() []any { return []any{eff.EffectiveFallbackTTLSec()} })
	*eff.RecentMessages = 55
	*eff.ShowContextStats = false
	tbFailIf(t, *bot.SessionContext.RecentMessages != 0 || *hubCfg.SessionContext.RecentMessages != 20 || !*hubCfg.SessionContext.ShowContextStats, "mutating merged SessionContextConfig must not alias source configs")
	tbFailIf(t, nilSC.IsPreExpiryWarmCompact(), "expected nil SessionContextConfig IsPreExpiryWarmCompact() == false")
	tbFailIf(t, !(&SessionContextConfig{PreExpiryWarmCompact: boolPtr(true)}).IsPreExpiryWarmCompact(), "expected explicit PreExpiryWarmCompact=true")
	tbFailIf(t, (&SessionContextConfig{PreExpiryWarmCompact: boolPtr(false)}).IsPreExpiryWarmCompact(), "expected explicit PreExpiryWarmCompact=false")
	mergedWarm := (&SessionContextConfig{PreExpiryWarmCompact: boolPtr(true), PreExpiryWarmHarnesses: []string{"claude"}}).Merge(&SessionContextConfig{PreExpiryWarmCompact: boolPtr(false), PreExpiryWarmHarnesses: []string{"opencode"}})
	tbFailIf(t, mergedWarm.IsPreExpiryWarmCompact(), "expected merged PreExpiryWarmCompact=false")
	tbFailIf(t, len(mergedWarm.PreExpiryWarmHarnesses) != 0, "expected Merge to drop computed PreExpiryWarmHarnesses, got %+v", mergedWarm.PreExpiryWarmHarnesses)
	botOff := BotConfig{ID: "quiet", SessionContext: &SessionContextConfig{ShowContextStats: boolPtr(false), PreExpiryWarmCompact: boolPtr(false)}}
	tbFailIf(t, botOff.EffectiveSessionContext(hubCfg).ShouldShowContextStats(), "expected bot showContextStats=false override")
	tbFailIf(t, botOff.EffectiveSessionContext(hubCfg).IsPreExpiryWarmCompact(), "expected bot preExpiryWarmCompact=false override")
}
func TestSessionContextConfigLoadAndUpdateRaw(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	raw := `{
  "http": {
    "apiToken": "${TEST_HUB_TOKEN}"
  },
  "sessionContext": {
    "autoRotate": true,
    "recentMessages": 24,
    "minRotateTokens": 32000,
    "seedMaxChars": 36000,
    "fallbackTtlSec": 420
  },
  "bots": [
    {
      "id": "alpha",
      "sessionContext": {
        "recentMessages": 8
      }
    }
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))
	t.Setenv("TEST_HUB_TOKEN", "secret-token-value")
	cfg, _, err := Load(root, cfgPath)
	tbFailIf(t, err != nil, "Load failed: %v", err)
	tbFailIf(t, cfg.SessionContext == nil || cfg.SessionContext.EffectiveRecentMessages() != 24 || cfg.SessionContext.EffectiveFallbackTTLSec() != 420, "unexpected hub sessionContext: %+v", cfg.SessionContext)
	eff := cfg.Bots[0].EffectiveSessionContext(cfg)
	tbFailIf(t, eff.EffectiveRecentMessages() != 8 || eff.EffectiveMinRotateTokens() != 32000, "unexpected bot effective sessionContext: %+v", eff)
	if err := UpdateRaw(cfg, func(disk *HubConfig) error {
		disk.SessionContext = &SessionContextConfig{AutoRotate: boolPtr(false), RecentMessages: intPtr(0), MinRotateTokens: 40000, ContextWindowTokens: 250000, AutoCompactThresholdPct: 80}
		return nil
	}); err != nil {
		t.Fatalf("UpdateRaw failed: %v", err)
	}
	diskBytes := tbVal(os.ReadFile(cfgPath))(t)
	diskStr := string(diskBytes)
	tbFailIf(t, !strings.Contains(diskStr, `"${TEST_HUB_TOKEN}"`) || strings.Contains(diskStr, "secret-token-value"), "expected env ref preserved after UpdateRaw:\n%s", diskStr)
	tbFailIf(t, !strings.Contains(diskStr, `"autoRotate": false`) || !strings.Contains(diskStr, `"recentMessages": 0`) || !strings.Contains(diskStr, `"contextWindowTokens": 250000`) || !strings.Contains(diskStr, `"autoCompactThresholdPct": 80`), "expected updated sessionContext persisted:\n%s", diskStr)
	reloaded, _ := tbVal2(Load(root, cfgPath))(t, "reload failed: %v")
	tbFailIf(t, reloaded.SessionContext == nil || reloaded.SessionContext.IsAutoRotate() || reloaded.SessionContext.EffectiveRecentMessages() != 0 || reloaded.SessionContext.EffectiveContextWindowTokens() != 250000 || reloaded.SessionContext.EffectiveAutoCompactThresholdPct() != 80, "unexpected reloaded sessionContext: %+v", reloaded.SessionContext)
}
func TestPlatformInstructionsMentionSearchHistoryAndAutoRotate(t *testing.T) {
	text := PlatformInstructionsText()
	for _, want := range []string{"search_history(", "recall_session", "compact_context(", "after_turn", "auto-rotate defaults off", "pre-expiry warm compaction", "Prompt cache"} {
		tbFailIf(t, !strings.Contains(text, want), "PlatformInstructionsText missing %q", want)
	}
}

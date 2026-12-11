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
	if nilSC.IsAutoRotate() ||
		nilSC.ShouldShowContextStats() ||
		nilSC.IsAutoCompact() ||
		nilSC.HasExplicitContextWindow() ||
		nilSC.EffectiveContextWindowTokens() != DefaultSessionContextWindowTokens ||
		nilSC.EffectiveAutoCompactThresholdPct() != DefaultSessionAutoCompactThreshold ||
		nilSC.EffectiveRecentMessages() != DefaultSessionRecentMessages ||
		nilSC.EffectiveMinRotateTokens() != DefaultSessionMinRotateTokens ||
		nilSC.EffectiveSeedMaxChars() != DefaultSessionSeedMaxChars ||
		nilSC.EffectiveFallbackTTLSec() != DefaultSessionFallbackTTLSec {
		t.Fatalf("unexpected nil SessionContextConfig defaults")
	}
	if defH := nilSC.EffectiveAutoCompactHarnesses(); len(defH) != 1 || defH[0] != "agy" {
		t.Fatalf("expected default autoCompactHarnesses=[agy], got %v", defH)
	}
	if !(&SessionContextConfig{AutoRotate: boolPtr(true)}).IsAutoRotate() {
		t.Fatalf("expected explicit AutoRotate=true to return IsAutoRotate()==true")
	}
	if !(&SessionContextConfig{AutoCompact: boolPtr(true)}).ShouldAutoCompactHarness("AGY") {
		t.Fatalf("expected AutoCompact=true with nil harnesses to match agy")
	}
	if (&SessionContextConfig{AutoCompact: boolPtr(true)}).ShouldAutoCompactHarness("claude") {
		t.Fatalf("expected AutoCompact=true with default harnesses not to match claude")
	}
	if (&SessionContextConfig{AutoCompact: boolPtr(true), AutoCompactHarnesses: []string{}}).ShouldAutoCompactHarness("agy") {
		t.Fatalf("expected explicit empty autoCompactHarnesses to disable all harnesses")
	}

	// Explicit 0 recentMessages must be preserved rather than defaulting to 16.
	zeroSC := &SessionContextConfig{
		AutoRotate:     boolPtr(false),
		RecentMessages: intPtr(0),
	}
	if zeroSC.IsAutoRotate() {
		t.Fatalf("expected IsAutoRotate() == false")
	}
	if got := zeroSC.EffectiveRecentMessages(); got != 0 {
		t.Fatalf("EffectiveRecentMessages() = %d, want 0", got)
	}

	// Clamping on direct EffectiveRecentMessages calls.
	if got := (&SessionContextConfig{RecentMessages: intPtr(-3)}).EffectiveRecentMessages(); got != 0 {
		t.Fatalf("negative recentMessages clamped to %d, want 0", got)
	}
	if got := (&SessionContextConfig{RecentMessages: intPtr(250)}).EffectiveRecentMessages(); got != MaxSessionRecentMessages {
		t.Fatalf("oversized recentMessages clamped to %d, want %d", got, MaxSessionRecentMessages)
	}

	// Validation rejects out-of-range values.
	invalidCases := []*SessionContextConfig{
		{RecentMessages: intPtr(-1)},
		{RecentMessages: intPtr(MaxSessionRecentMessages + 1)},
		{MinRotateTokens: -100},
		{SeedMaxChars: -1},
		{FallbackTTLSec: -10},
		{ContextWindowTokens: -1},
		{ContextWindowTokens: MinSessionContextWindowTokens - 1},
		{ContextWindowTokens: MaxSessionContextWindowTokens + 1},
		{AutoCompactThresholdPct: -1},
		{AutoCompactThresholdPct: MinSessionAutoCompactThreshold - 1},
		{AutoCompactThresholdPct: MaxSessionAutoCompactThreshold + 1},
		{AutoCompactHarnesses: []string{"bad harness!"}},
	}
	for i, tc := range invalidCases {
		if err := ValidateSessionContextConfig(tc); err == nil {
			t.Fatalf("case %d (%+v): expected validation error", i, tc)
		}
	}

	// Explicit empty AutoCompactHarnesses survives Merge and UpdateRaw JSON serialization.
	mergedEmpty := (&SessionContextConfig{
		AutoCompact:          boolPtr(true),
		ContextWindowTokens:  250000,
		AutoCompactHarnesses: []string{"agy", "codex"},
	}).Merge(&SessionContextConfig{
		AutoCompactHarnesses: []string{},
	})
	if mergedEmpty.AutoCompactHarnesses == nil || len(mergedEmpty.AutoCompactHarnesses) != 0 {
		t.Fatalf("expected non-nil empty AutoCompactHarnesses after Merge, got %#v", mergedEmpty.AutoCompactHarnesses)
	}
	if mergedEmpty.ShouldAutoCompactHarness("agy") {
		t.Fatalf("merged empty harnesses must not match agy")
	}
	if mergedEmpty.ContextWindowTokens != 250000 {
		t.Fatalf("expected omitted contextWindowTokens to preserve 250000, got %d", mergedEmpty.ContextWindowTokens)
	}
	clearedWin := mergedEmpty.Merge(&SessionContextConfig{ClearContextWindow: true})
	if clearedWin.ContextWindowTokens != 0 || clearedWin.HasExplicitContextWindow() || clearedWin.ClearContextWindow {
		t.Fatalf("expected ClearContextWindow to reset ContextWindowTokens to 0, got %+v", clearedWin)
	}

	// Bot override merges cleanly over hub defaults without aliasing.
	hubCfg := &HubConfig{
		SessionContext: &SessionContextConfig{
			AutoRotate:       boolPtr(true),
			RecentMessages:   intPtr(20),
			MinRotateTokens:  30000,
			SeedMaxChars:     32000,
			FallbackTTLSec:   600,
			ShowContextStats: boolPtr(true),
		},
	}
	bot := BotConfig{
		ID: "dev",
		SessionContext: &SessionContextConfig{
			AutoRotate:     boolPtr(false),
			RecentMessages: intPtr(0),
			FallbackTTLSec: 900,
		},
	}
	eff := bot.EffectiveSessionContext(hubCfg)
	if eff.IsAutoRotate() {
		t.Fatalf("expected bot autoRotate=false override")
	}
	if !eff.ShouldShowContextStats() {
		t.Fatalf("expected hub showContextStats=true to be inherited")
	}
	if eff.EffectiveRecentMessages() != 0 {
		t.Fatalf("expected bot recentMessages=0 override, got %d", eff.EffectiveRecentMessages())
	}
	if eff.EffectiveMinRotateTokens() != 30000 || eff.EffectiveSeedMaxChars() != 32000 {
		t.Fatalf("expected hub minRotateTokens/seedMaxChars inherited, got %+v", eff)
	}
	if eff.EffectiveFallbackTTLSec() != 900 {
		t.Fatalf("expected bot fallbackTtlSec=900 override, got %d", eff.EffectiveFallbackTTLSec())
	}
	*eff.RecentMessages = 55
	*eff.ShowContextStats = false
	if *bot.SessionContext.RecentMessages != 0 || *hubCfg.SessionContext.RecentMessages != 20 || !*hubCfg.SessionContext.ShowContextStats {
		t.Fatalf("mutating merged SessionContextConfig must not alias source configs")
	}
	botOff := BotConfig{
		ID:             "quiet",
		SessionContext: &SessionContextConfig{ShowContextStats: boolPtr(false)},
	}
	if botOff.EffectiveSessionContext(hubCfg).ShouldShowContextStats() {
		t.Fatalf("expected bot showContextStats=false override")
	}
}

func TestSessionContextConfigLoadAndUpdateRaw(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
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
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_HUB_TOKEN", "secret-token-value")

	cfg, _, err := Load(root, cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.SessionContext == nil || cfg.SessionContext.EffectiveRecentMessages() != 24 || cfg.SessionContext.EffectiveFallbackTTLSec() != 420 {
		t.Fatalf("unexpected hub sessionContext: %+v", cfg.SessionContext)
	}
	eff := cfg.Bots[0].EffectiveSessionContext(cfg)
	if eff.EffectiveRecentMessages() != 8 || eff.EffectiveMinRotateTokens() != 32000 {
		t.Fatalf("unexpected bot effective sessionContext: %+v", eff)
	}

	if err := UpdateRaw(cfg, func(disk *HubConfig) error {
		disk.SessionContext = &SessionContextConfig{
			AutoRotate:              boolPtr(false),
			RecentMessages:          intPtr(0),
			MinRotateTokens:         40000,
			ContextWindowTokens:     250000,
			AutoCompact:             boolPtr(true),
			AutoCompactThresholdPct: 80,
			AutoCompactHarnesses:    []string{},
		}
		return nil
	}); err != nil {
		t.Fatalf("UpdateRaw failed: %v", err)
	}

	diskBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	diskStr := string(diskBytes)
	if !strings.Contains(diskStr, `"${TEST_HUB_TOKEN}"`) || strings.Contains(diskStr, "secret-token-value") {
		t.Fatalf("expected env ref preserved after UpdateRaw:\n%s", diskStr)
	}
	if !strings.Contains(diskStr, `"autoRotate": false`) || !strings.Contains(diskStr, `"recentMessages": 0`) ||
		!strings.Contains(diskStr, `"contextWindowTokens": 250000`) || !strings.Contains(diskStr, `"autoCompactHarnesses": []`) {
		t.Fatalf("expected updated sessionContext persisted:\n%s", diskStr)
	}

	reloaded, _, err := Load(root, cfgPath)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if reloaded.SessionContext == nil || reloaded.SessionContext.IsAutoRotate() || reloaded.SessionContext.EffectiveRecentMessages() != 0 ||
		reloaded.SessionContext.EffectiveContextWindowTokens() != 250000 ||
		!reloaded.SessionContext.IsAutoCompact() ||
		reloaded.SessionContext.EffectiveAutoCompactThresholdPct() != 80 ||
		reloaded.SessionContext.AutoCompactHarnesses == nil || len(reloaded.SessionContext.AutoCompactHarnesses) != 0 {
		t.Fatalf("unexpected reloaded sessionContext: %+v", reloaded.SessionContext)
	}
}

func TestPlatformInstructionsMentionSearchHistoryAndAutoRotate(t *testing.T) {
	text := PlatformInstructionsText()
	for _, want := range []string{
		"search_history(",
		"recall_session",
		"automatically rotate",
		"prompt cache",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("PlatformInstructionsText missing %q", want)
		}
	}
}

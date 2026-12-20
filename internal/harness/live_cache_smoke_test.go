//go:build live

package harness

import (
	"bot-hub/internal/config"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// TestLiveCacheSmoke is an opt-in, manually invoked live cache probe.
// It is NEVER wired into PR CI.
//
// Example invocations (harness and model are fully configurable — never hardcoded):
//
//	LIVE_CACHE_OPT_IN=1 go test -tags=live -v -run TestLiveCacheSmoke ./internal/harness
//	LIVE_CACHE_OPT_IN=1 LIVE_CACHE_HARNESS=pi LIVE_CACHE_MODEL="" go test -tags=live -v -run TestLiveCacheSmoke ./internal/harness
//	LIVE_CACHE_OPT_IN=1 LIVE_CACHE_HARNESS=agy LIVE_CACHE_MODEL=helium go test -tags=live -v -run TestLiveCacheSmoke ./internal/harness
//
// Supported environment variables:
//   - LIVE_CACHE_OPT_IN=1          Required opt-in gate (fails closed/skips otherwise).
//   - LIVE_CACHE_HARNESS           Any registered harness ID from NewDefaultRegistry(nil).
//                                  When unset, auto-discovers the first installed binary.
//   - LIVE_CACHE_MODEL             Any model ID passed through to BotConfig.Model (empty = harness default/auto).
//   - LIVE_CACHE_MAX_COST_USD      Hard spend guard (default 0.25).
//   - LIVE_CACHE_MAX_TURNS         Hard turn cap (default 6).
//   - LIVE_CACHE_TEST_TTL=1        Optional TTL expiry sleep check (disabled by default).
//   - LIVE_CACHE_TTL_SLEEP_SEC     Seconds to sleep when LIVE_CACHE_TEST_TTL=1 (default 310).
func TestLiveCacheSmoke(t *testing.T) {
	if strings.TrimSpace(os.Getenv("LIVE_CACHE_OPT_IN")) != "1" {
		t.Skip("live cache probe disabled; set LIVE_CACHE_OPT_IN=1 to opt in (never run in PR CI)")
	}

	maxCostUSD := parseLiveFloatEnv("LIVE_CACHE_MAX_COST_USD", 0.25)
	if maxCostUSD <= 0 {
		t.Fatalf("LIVE_CACHE_MAX_COST_USD must be > 0, got %g", maxCostUSD)
	}
	maxTurns := parseLiveIntEnv("LIVE_CACHE_MAX_TURNS", 6)
	if maxTurns < 2 {
		t.Fatalf("LIVE_CACHE_MAX_TURNS must be >= 2, got %d", maxTurns)
	}

	// Ephemeral workspace and state directory — never touch state/hub.db or live bot state.
	rootDir := t.TempDir()
	wsDir := filepath.Join(rootDir, "ws")
	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatalf("mkdir state: %v", err)
	}

	reg := NewDefaultRegistry(&config.HubConfig{StateFile: filepath.Join(stateDir, "hub.db")})
	defer reg.Close()

	harnessKind := strings.TrimSpace(os.Getenv("LIVE_CACHE_HARNESS"))
	if harnessKind == "" {
		harnessKind = discoverAvailableLiveHarness(reg)
		if harnessKind == "" {
			t.Fatal("no installed live harness binary auto-discovered; set LIVE_CACHE_HARNESS explicitly")
		}
		t.Logf("auto-discovered harness=%q", harnessKind)
	}
	h, err := reg.Get(harnessKind)
	if err != nil {
		t.Fatalf("resolve harness %q: %v", harnessKind, err)
	}

	model := strings.TrimSpace(os.Getenv("LIVE_CACHE_MODEL"))
	bot := config.BotConfig{
		ID:             "live-cache-smoke",
		Workspace:      wsDir,
		Model:          model,
		PermissionMode: config.PermissionModePlan,
	}

	stablePrefix := strings.Join([]string{
		"You are running a minimal prompt-cache telemetry probe.",
		"Reply with a single short word like OK. Do not call tools or modify files.",
		"Probe marker: pebble-live-cache-smoke-v1.",
	}, "\n")

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	var totalCost float64
	turns := 0
	runProbeTurn := func(label string, opts RunOptions) *TurnResult {
		t.Helper()
		turns++
		if turns > maxTurns {
			t.Fatalf("hard turn guard hit at turn %d (max=%d) before %s", turns, maxTurns, label)
		}
		res, runErr := h.RunTurn(ctx, opts)
		if runErr != nil {
			t.Fatalf("%s (harness=%s model=%q) failed: %v", label, harnessKind, model, runErr)
		}
		stepCost := res.Usage.CostUSD
		if stepCost == 0 {
			stepCost = EstimateUsageCostUSD(firstNonEmpty(res.Model, model), res.Usage)
		}
		totalCost += stepCost
		t.Logf("[%s] harness=%s model=%q resolved=%q poolReused=%v in=%d totalIn=%d out=%d cacheRead=%d cacheWrite=%d cacheWrite1h=%d includesCache=%v aggOnly=%v costUSD=%.6f cumCostUSD=%.6f",
			label, harnessKind, model, res.Model, res.PoolReused,
			res.Usage.InputTokens, res.Usage.TotalInputTokens(), res.Usage.OutputTokens,
			res.Usage.CacheReadTokens, res.Usage.CacheWriteTokens, res.Usage.CacheWrite1hTokens,
			res.Usage.InputIncludesCache, res.Usage.AggregatedOnly, stepCost, totalCost)
		if totalCost > maxCostUSD {
			t.Fatalf("hard spend guard exceeded after %s: cumulative $%.6f > max $%.6f", label, totalCost, maxCostUSD)
		}
		return res
	}

	// Turn 1: cold turn.
	r1 := runProbeTurn("turn1_cold", RunOptions{
		Bot:                bot,
		Prompt:             "Ping 1. Reply OK.",
		SystemPromptAppend: stablePrefix,
	})

	// Turn 2: warm back-to-back turn with identical prefix and session.
	r2 := runProbeTurn("turn2_warm", RunOptions{
		Bot:                bot,
		SessionID:          r1.SessionID,
		Prompt:             "Ping 2. Reply OK.",
		SystemPromptAppend: stablePrefix,
	})
	if r2.Usage.CacheReadTokens > 0 {
		t.Logf("warm cache hit observed: cacheReadTokens=%d", r2.Usage.CacheReadTokens)
	} else {
		t.Logf("note: turn2_warm reported cacheReadTokens=0 (provider may require a larger prefix or omit cache telemetry)")
	}

	// Turn 3: mutate tool/system prefix to observe cache invalidation behavior.
	if turns < maxTurns {
		mutatedPrefix := stablePrefix + "\nTool-list mutation probe marker: added-synthetic-tool-schema-v2."
		r3 := runProbeTurn("turn3_prefix_mutated", RunOptions{
			Bot:                bot,
			SessionID:          r1.SessionID,
			Prompt:             "Ping 3. Reply OK.",
			SystemPromptAppend: mutatedPrefix,
		})
		t.Logf("mutation check: turn2_cacheRead=%d turn3_cacheRead=%d turn3_poolReused=%v",
			r2.Usage.CacheReadTokens, r3.Usage.CacheReadTokens, r3.PoolReused)
	}

	// Turn 4 & 5: EN vs CJK byte-vs-real-token ratio probe (when turn budget allows).
	if turns+2 <= maxTurns {
		enSample := strings.Repeat("token cache benchmark ", 8)
		cjkSample := strings.Repeat("缓存评估基准测试文字片段", 8)
		rEN := runProbeTurn("turn4_en_ratio", RunOptions{
			Bot:       bot,
			Prompt:    "Count mentally and reply OK:\n" + enSample,
			Ephemeral: true,
			NoPool:    true,
		})
		rCJK := runProbeTurn("turn5_cjk_ratio", RunOptions{
			Bot:       bot,
			Prompt:    "Count mentally and reply OK:\n" + cjkSample,
			Ephemeral: true,
			NoPool:    true,
		})
		enEst := (len(enSample) + 3) / 4
		cjkEst := (len(cjkSample) + 3) / 4
		t.Logf("EN sample: bytes=%d runes=%d estTok=%d reportedTotalIn=%d",
			len(enSample), utf8.RuneCountInString(enSample), enEst, rEN.Usage.TotalInputTokens())
		t.Logf("CJK sample: bytes=%d runes=%d estTok=%d reportedTotalIn=%d",
			len(cjkSample), utf8.RuneCountInString(cjkSample), cjkEst, rCJK.Usage.TotalInputTokens())
	}

	// Optional TTL sleep check — strictly opt-in so default runs never stall 5 minutes.
	if strings.TrimSpace(os.Getenv("LIVE_CACHE_TEST_TTL")) == "1" && turns < maxTurns {
		sleepSec := parseLiveIntEnv("LIVE_CACHE_TTL_SLEEP_SEC", 310)
		t.Logf("sleeping %ds for opt-in TTL check...", sleepSec)
		select {
		case <-time.After(time.Duration(sleepSec) * time.Second):
		case <-ctx.Done():
			t.Fatalf("context expired during TTL sleep: %v", ctx.Err())
		}
		_ = runProbeTurn("turn_post_ttl", RunOptions{
			Bot:                bot,
			SessionID:          r1.SessionID,
			Prompt:             "Post-TTL ping. Reply OK.",
			SystemPromptAppend: stablePrefix,
		})
	}
}

func discoverAvailableLiveHarness(reg *Registry) string {
	// Fallback candidate preference order only when LIVE_CACHE_HARNESS is unset.
	// Any registered harness ID can be passed via LIVE_CACHE_HARNESS without restriction.
	preferred := []string{"pi", "agy", "claude", "codex", "opencode"}
	for _, kind := range preferred {
		if h, err := reg.Get(kind); err == nil && isLiveHarnessInstalled(h) {
			return kind
		}
	}
	for kind := range BuiltinHarnessIDs() {
		if h, err := reg.Get(kind); err == nil && isLiveHarnessInstalled(h) {
			return kind
		}
	}
	return ""
}

func isLiveHarnessInstalled(h Harness) bool {
	if h == nil {
		return false
	}
	if bd, ok := h.(BinaryDetector); ok {
		found, _ := bd.DetectBinary()
		return found
	}
	return false
}

func parseLiveFloatEnv(key string, fallback float64) float64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return fallback
	}
	return v
}

func parseLiveIntEnv(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return v
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

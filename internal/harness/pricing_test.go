package harness

import (
	"math"
	"testing"
)

func almostEqualCost(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func TestLookupModelPricingNormalizationAndPrefixes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw      string
		wantOK   bool
		wantIn   float64
		wantOut  float64
		wantRead float64
	}{
		// Exact matches across providers
		{raw: "claude-fable-5.2", wantOK: true, wantIn: 8, wantOut: 40, wantRead: 0.20},
		{raw: "fable", wantOK: true, wantIn: 8, wantOut: 40, wantRead: 0.20},
		{raw: "claude-mythos-5.1", wantOK: true, wantIn: 10, wantOut: 50, wantRead: 0.25},
		{raw: "claude-fable-5", wantOK: true, wantIn: 10, wantOut: 50, wantRead: 1},
		{raw: "claude-opus-4.1", wantOK: true, wantIn: 15, wantOut: 75, wantRead: 1.50},
		{raw: "claude-opus-5.6", wantOK: true, wantIn: 4, wantOut: 20, wantRead: 0.20},
		{raw: "claude-sonnet-5.6", wantOK: true, wantIn: 2, wantOut: 10, wantRead: 0.10},
		{raw: "opus", wantOK: true, wantIn: 4, wantOut: 20, wantRead: 0.20},
		{raw: "sonnet", wantOK: true, wantIn: 2, wantOut: 10, wantRead: 0.10},
		{raw: "haiku", wantOK: true, wantIn: 0.10, wantOut: 0.50, wantRead: 0.01},
		{raw: "gpt-6.3-astra", wantOK: true, wantIn: 8, wantOut: 40, wantRead: 0.40},
		{raw: "gpt-6-astra", wantOK: true, wantIn: 10, wantOut: 50, wantRead: 1},
		{raw: "gpt-6.1-terra", wantOK: true, wantIn: 1, wantOut: 5, wantRead: 0.05},
		{raw: "gpt-5.4-pro", wantOK: true, wantIn: 30, wantOut: 180, wantRead: 0},
		{raw: "gemini-titanium", wantOK: true, wantIn: 6, wantOut: 30, wantRead: 0.30},
		{raw: "gemini-4-carbon", wantOK: true, wantIn: 4, wantOut: 20, wantRead: 0.20},
		{raw: "gemini-pro-orchestrator-neon", wantOK: true, wantIn: 3, wantOut: 15, wantRead: 0.15},
		{raw: "gemini-pro-orchestrator", wantOK: true, wantIn: 4, wantOut: 20, wantRead: 0.20},
		{raw: "gemini-helium", wantOK: true, wantIn: 1.50, wantOut: 7.50, wantRead: 0.075},
		{raw: "deepseek-v4-pro", wantOK: true, wantIn: 1.32, wantOut: 3.96, wantRead: 0.044},
		{raw: "grok-4.7", wantOK: true, wantIn: 2, wantOut: 6, wantRead: 0.50},
		{raw: "grok-4.20", wantOK: true, wantIn: 1.25, wantOut: 2.50, wantRead: 0.20},
		{raw: "qwen4-max", wantOK: true, wantIn: 1.50, wantOut: 4.50, wantRead: 0.075},
		{raw: "qwen3.8-max", wantOK: true, wantIn: 2, wantOut: 6, wantRead: 0.25},
		{raw: "qwen3.5-plus", wantOK: true, wantIn: 0.40, wantOut: 1.60, wantRead: 0},
		{raw: "qwen3-coder-flash", wantOK: true, wantIn: 0.15, wantOut: 0.47, wantRead: 0.016},
		{raw: "qwen3.6-flash", wantOK: true, wantIn: 0.15, wantOut: 0.47, wantRead: 0.016},
		{raw: "hunyuan-turbos", wantOK: true, wantIn: 0.11, wantOut: 0.28, wantRead: 0},
		{raw: "hunyuan-t1", wantOK: true, wantIn: 0.14, wantOut: 0.56, wantRead: 0},
		{raw: "minimax-m4", wantOK: true, wantIn: 0.80, wantOut: 3.10, wantRead: 0.05},
		{raw: "minimax-m4-highspeed", wantOK: true, wantIn: 1.60, wantOut: 6.20, wantRead: 0.10},
		{raw: "minimax-m3", wantOK: true, wantIn: 0.30, wantOut: 1.20, wantRead: 0.06},
		{raw: "minimax-m3.1-flash", wantOK: true, wantIn: 0.15, wantOut: 0.60, wantRead: 0.015},
		{raw: "minimax-m2.5", wantOK: true, wantIn: 0.30, wantOut: 1.20, wantRead: 0.06},
		{raw: "minimax-m2.5-highspeed", wantOK: true, wantIn: 0.30, wantOut: 1.20, wantRead: 0.06},
		{raw: "minimax-m2.7", wantOK: true, wantIn: 0.30, wantOut: 1.20, wantRead: 0.06},
		{raw: "glm-5.4", wantOK: true, wantIn: 1.40, wantOut: 4.40, wantRead: 0.26},
		{raw: "glm-5.3", wantOK: true, wantIn: 1.40, wantOut: 4.40, wantRead: 0.26},
		{raw: "glm-5.3-flash", wantOK: true, wantIn: 0.15, wantOut: 0.50, wantRead: 0.03},
		{raw: "kimi-k3.2-flash", wantOK: true, wantIn: 0.30, wantOut: 1.20, wantRead: 0.006},
		{raw: "k3.2-flash", wantOK: true, wantIn: 0.30, wantOut: 1.20, wantRead: 0.006},
		{raw: "kimi-k3.1-pro", wantOK: true, wantIn: 2.00, wantOut: 10.00, wantRead: 0.20},
		{raw: "kimi-k2.7-code", wantOK: true, wantIn: 0.95, wantOut: 4.00, wantRead: 0},
		{raw: "kimi-for-coding", wantOK: true, wantIn: 0.95, wantOut: 4.00, wantRead: 0},

		// Provider prefixes, federated paths, case, whitespace
		{raw: "  Anthropic/Claude-Opus-5.5  ", wantOK: true, wantIn: 4, wantOut: 20, wantRead: 0.20},
		{raw: "openai/gpt-6.2-sol-xhigh", wantOK: true, wantIn: 2, wantOut: 10, wantRead: 0.10},
		{raw: "google/gemini-4-neon-high", wantOK: true, wantIn: 3, wantOut: 15, wantRead: 0.15},
		{raw: "deepseek-account/deepseek-v4.1-flash-1214", wantOK: true, wantIn: 0.30, wantOut: 1.20, wantRead: 0.006},
		{raw: "deepseek-official/deepseek-r1-0528", wantOK: true, wantIn: 0.55, wantOut: 2.19, wantRead: 0.14},
		{raw: "openrouter/anthropic/claude-sonnet-5.5:free", wantOK: true, wantIn: 2, wantOut: 10, wantRead: 0.10},
		{raw: "magpie/acer/auto/deepseek-v4.1-flash", wantOK: true, wantIn: 0.30, wantOut: 1.20, wantRead: 0.006},

		// Thinking/effort/release/date suffixes & Anthropic hyphenated versions
		{raw: "claude-opus-4-6[1m]", wantOK: true, wantIn: 5, wantOut: 25, wantRead: 0.50},
		{raw: "claude-haiku-4-5-20251001", wantOK: true, wantIn: 1, wantOut: 5, wantRead: 0.10},
		{raw: "claude-opus-5-6", wantOK: true, wantIn: 4, wantOut: 20, wantRead: 0.20},
		{raw: "claude-sonnet-5-6-latest", wantOK: true, wantIn: 2, wantOut: 10, wantRead: 0.10},
		{raw: "claude-sonnet-5-5-latest", wantOK: true, wantIn: 2, wantOut: 10, wantRead: 0.10},
		{raw: "gpt-5.4-mini-20260521", wantOK: true, wantIn: 0.75, wantOut: 4.50, wantRead: 0.075},
		{raw: "gpt-5.4-2026-05-21-medium", wantOK: true, wantIn: 2.50, wantOut: 15, wantRead: 0.25},
		{raw: "gemini-3.1-pro-preview-20260521", wantOK: true, wantIn: 2, wantOut: 12, wantRead: 0.20},
		{raw: "gemini-2.5-flash-low", wantOK: true, wantIn: 0.30, wantOut: 2.50, wantRead: 0.03},
		{raw: "claude-sonnet-4@20250514", wantOK: true, wantIn: 3, wantOut: 15, wantRead: 0.30},

		// Longest canonical prefix matching on token boundaries
		{raw: "gpt-5.4-mini-custom", wantOK: true, wantIn: 0.75, wantOut: 4.50, wantRead: 0.075},
		{raw: "claude-sonnet-4.5-vertex", wantOK: true, wantIn: 3, wantOut: 15, wantRead: 0.30},
		{raw: "gpt-5-turbo", wantOK: true, wantIn: 1.25, wantOut: 10, wantRead: 0.125},

		// Unknown models and non-boundary collisions must not match
		{raw: "", wantOK: false},
		{raw: "unknown-model-99", wantOK: false},
		{raw: "gpt-50", wantOK: false},
		{raw: "o30", wantOK: false},
		{raw: "grok-40", wantOK: false},
	}

	for _, tc := range cases {
		p, ok := LookupModelPricing(tc.raw)
		if ok != tc.wantOK {
			t.Errorf("LookupModelPricing(%q) ok=%v, want %v (pricing=%+v)", tc.raw, ok, tc.wantOK, p)
			continue
		}
		if !tc.wantOK {
			continue
		}
		if !almostEqualCost(p.InputPerMTok, tc.wantIn) || !almostEqualCost(p.OutputPerMTok, tc.wantOut) || !almostEqualCost(p.CacheReadPerMTok, tc.wantRead) {
			t.Errorf("LookupModelPricing(%q) = {in:%v out:%v read:%v}, want {in:%v out:%v read:%v}",
				tc.raw, p.InputPerMTok, p.OutputPerMTok, p.CacheReadPerMTok, tc.wantIn, tc.wantOut, tc.wantRead)
		}
	}
}

func TestEstimateUsageCostUSDCacheAndInclusiveSemantics(t *testing.T) {
	t.Parallel()

	// Anthropic (InputIncludesCache=false): InputTokens is uncached-only.
	// 200k uncached in ($4/M = $0.80) + 50k out ($20/M = $1.00) + 500k cache read ($0.20/M = $0.10) + 100k cache write ($5/M = $0.50) = $2.40
	uAnthropic := Usage{
		InputTokens:      200_000,
		OutputTokens:     50_000,
		CacheReadTokens:  500_000,
		CacheWriteTokens: 100_000,
	}
	gotAnthropic := EstimateUsageCostUSD("anthropic/claude-opus-5.5", uAnthropic)
	if !almostEqualCost(gotAnthropic, 2.40) {
		t.Fatalf("Anthropic cost = %.9f, want 2.40", gotAnthropic)
	}

	// OpenAI/Codex (InputIncludesCache=true): InputTokens includes CacheReadTokens.
	// Total input=100k, cacheRead=80k -> uncached=20k ($2/M = $0.04) + cacheRead=80k ($0.10/M = $0.008) + out=10k ($10/M = $0.10) = $0.148
	uCodex := Usage{
		InputTokens:        100_000,
		OutputTokens:       10_000,
		CacheReadTokens:    80_000,
		InputIncludesCache: true,
	}
	gotCodex := EstimateUsageCostUSD("openai/gpt-6.2-sol-high", uCodex)
	if !almostEqualCost(gotCodex, 0.148) {
		t.Fatalf("Codex inclusive cost = %.9f, want 0.148", gotCodex)
	}

	// Inclusive underflow protection: CacheReadTokens > InputTokens must clamp uncached input to 0.
	uClamp := Usage{
		InputTokens:        50_000,
		OutputTokens:       10_000,
		CacheReadTokens:    80_000,
		InputIncludesCache: true,
	}
	// uncached=0 + cacheRead=80k ($0.10/M = $0.008) + out=10k ($10/M = $0.10) = $0.108
	gotClamp := EstimateUsageCostUSD("gpt-6.2-sol", uClamp)
	if !almostEqualCost(gotClamp, 0.108) {
		t.Fatalf("Clamped inclusive cost = %.9f, want 0.108", gotClamp)
	}

	// Unknown model & zero tokens return 0.
	if c := EstimateUsageCostUSD("unknown-model", uAnthropic); c != 0 {
		t.Fatalf("Unknown model cost = %v, want 0", c)
	}
	if c := EstimateUsageCostUSD("gpt-6.2-sol", Usage{}); c != 0 {
		t.Fatalf("Zero usage cost = %v, want 0", c)
	}
}

func TestEstimateUsageCostUSDLongContextTiers(t *testing.T) {
	t.Parallel()

	// claude-haiku-5.5: > 100K switches from $0.10/$0.50/$0.01/$0.125 to $0.50/$2.50/$0.05/$0.625.
	haikuStd := EstimateUsageCostUSD("claude-haiku-5.5", Usage{InputTokens: 100_000, OutputTokens: 10_000})
	// 100k * 0.10/M + 10k * 0.50/M = 0.01 + 0.005 = 0.015
	if !almostEqualCost(haikuStd, 0.015) {
		t.Fatalf("haiku-5.5 at 100k = %.9f, want 0.015", haikuStd)
	}
	haikuLong := EstimateUsageCostUSD("claude-haiku-5.5", Usage{InputTokens: 100_001, OutputTokens: 10_000})
	// 100001 * 0.50/M + 10k * 2.50/M = 0.0500005 + 0.025 = 0.0750005
	if !almostEqualCost(haikuLong, 0.0750005) {
		t.Fatalf("haiku-5.5 at 100001 = %.9f, want 0.0750005", haikuLong)
	}

	// gemini-3.1-pro: > 200K switches from $2/$12/$0.20 to $4/$18/$0.40.
	gemStd := EstimateUsageCostUSD("gemini-3.1-pro", Usage{InputTokens: 200_000, OutputTokens: 10_000})
	// 200k * 2/M + 10k * 12/M = 0.40 + 0.12 = 0.52
	if !almostEqualCost(gemStd, 0.52) {
		t.Fatalf("gemini-3.1-pro at 200k = %.9f, want 0.52", gemStd)
	}
	gemLong := EstimateUsageCostUSD("gemini-3.1-pro", Usage{InputTokens: 200_001, OutputTokens: 10_000})
	// 200001 * 4/M + 10k * 18/M = 0.800004 + 0.18 = 0.980004
	if !almostEqualCost(gemLong, 0.980004) {
		t.Fatalf("gemini-3.1-pro at 200001 = %.9f, want 0.980004", gemLong)
	}

	// grok-4.7: >= 200K is 2x ($4/$12/$1.00).
	grokStd := EstimateUsageCostUSD("grok-4.7", Usage{InputTokens: 199_999, OutputTokens: 10_000})
	// 199999 * 2/M + 10k * 6/M = 0.399998 + 0.06 = 0.459998
	if !almostEqualCost(grokStd, 0.459998) {
		t.Fatalf("grok-4.7 at 199999 = %.9f, want 0.459998", grokStd)
	}
	grokLong := EstimateUsageCostUSD("grok-4.7", Usage{InputTokens: 200_000, OutputTokens: 10_000})
	// 200k * 4/M + 10k * 12/M = 0.80 + 0.12 = 0.92
	if !almostEqualCost(grokLong, 0.92) {
		t.Fatalf("grok-4.7 at 200k = %.9f, want 0.92", grokLong)
	}

	// qwen3.7-plus: > 256K switches from $0.40/$1.60 to $1.20/$4.80.
	qwenStd := EstimateUsageCostUSD("qwen3.7-plus", Usage{InputTokens: 256_000, OutputTokens: 10_000})
	// 256k * 0.40/M + 10k * 1.60/M = 0.1024 + 0.016 = 0.1184
	if !almostEqualCost(qwenStd, 0.1184) {
		t.Fatalf("qwen3.7-plus at 256k = %.9f, want 0.1184", qwenStd)
	}
	qwenLong := EstimateUsageCostUSD("qwen3.7-plus", Usage{InputTokens: 256_001, OutputTokens: 10_000})
	// 256001 * 1.20/M + 10k * 4.80/M = 0.3072012 + 0.048 = 0.3552012
	if !almostEqualCost(qwenLong, 0.3552012) {
		t.Fatalf("qwen3.7-plus at 256001 = %.9f, want 0.3552012", qwenLong)
	}

	// minimax-m3: > 512K switches from $0.30/$1.20/$0.06 to $0.60/$2.40/$0.12.
	mmStd := EstimateUsageCostUSD("minimax-m3", Usage{InputTokens: 512_000, OutputTokens: 10_000})
	// 512k * 0.30/M + 10k * 1.20/M = 0.1536 + 0.012 = 0.1656
	if !almostEqualCost(mmStd, 0.1656) {
		t.Fatalf("minimax-m3 at 512k = %.9f, want 0.1656", mmStd)
	}
	mmLong := EstimateUsageCostUSD("minimax-m3", Usage{InputTokens: 512_001, OutputTokens: 10_000})
	// 512001 * 0.60/M + 10k * 2.40/M = 0.3072006 + 0.024 = 0.3312006
	if !almostEqualCost(mmLong, 0.3312006) {
		t.Fatalf("minimax-m3 at 512001 = %.9f, want 0.3312006", mmLong)
	}

	// gpt-6.3-astra: > 272K switches from $8/$40/$0.40/$10 to $16/$60/$0.80/$20.
	astraStd := EstimateUsageCostUSD("gpt-6.3-astra", Usage{InputTokens: 272_000, OutputTokens: 10_000, CacheReadTokens: 100_000, InputIncludesCache: true})
	// uncached=172k * 8/M (1.376) + read=100k * 0.40/M (0.04) + out=10k * 40/M (0.40) = 1.816
	if !almostEqualCost(astraStd, 1.816) {
		t.Fatalf("gpt-6.3-astra at 272k = %.9f, want 1.816", astraStd)
	}
	astraLong := EstimateUsageCostUSD("gpt-6.3-astra", Usage{InputTokens: 272_001, OutputTokens: 10_000, CacheReadTokens: 100_000, InputIncludesCache: true})
	// uncached=172001 * 16/M (2.752016) + read=100k * 0.80/M (0.08) + out=10k * 60/M (0.60) = 3.432016
	if !almostEqualCost(astraLong, 3.432016) {
		t.Fatalf("gpt-6.3-astra at 272001 = %.9f, want 3.432016", astraLong)
	}

	// gemini-2.5-pro: > 200K switches from $1.25/$10/$0.125 to $2.50/$15/$0.25.
	gem25Std := EstimateUsageCostUSD("gemini-2.5-pro", Usage{InputTokens: 200_000, OutputTokens: 10_000})
	// 200k * 1.25/M + 10k * 10/M = 0.25 + 0.10 = 0.35
	if !almostEqualCost(gem25Std, 0.35) {
		t.Fatalf("gemini-2.5-pro at 200k = %.9f, want 0.35", gem25Std)
	}
	gem25Long := EstimateUsageCostUSD("gemini-2.5-pro", Usage{InputTokens: 200_001, OutputTokens: 10_000})
	// 200001 * 2.50/M + 10k * 15/M = 0.5000025 + 0.15 = 0.6500025
	if !almostEqualCost(gem25Long, 0.6500025) {
		t.Fatalf("gemini-2.5-pro at 200001 = %.9f, want 0.6500025", gem25Long)
	}
}

func TestEnsureUsageCostPreservesCLIReportedCost(t *testing.T) {
	t.Parallel()

	// Nil usage -> false.
	if EnsureUsageCost("gpt-6.2-sol", nil) {
		t.Fatalf("expected false for nil usage")
	}

	// Zero CostUSD with positive tokens -> fills fallback cost.
	u := Usage{InputTokens: 100_000, OutputTokens: 20_000}
	if !EnsureUsageCost("gpt-6.2-sol", &u) {
		t.Fatalf("expected EnsureUsageCost to fill missing CostUSD")
	}
	// 100k * $2/M + 20k * $10/M = $0.20 + $0.20 = $0.40
	if !almostEqualCost(u.CostUSD, 0.40) {
		t.Fatalf("filled CostUSD = %.9f, want 0.40", u.CostUSD)
	}

	// Positive CLI-reported CostUSD -> NEVER overwritten.
	cliUsage := Usage{CostUSD: 0.1234, InputTokens: 100_000, OutputTokens: 20_000}
	if EnsureUsageCost("gpt-6.2-sol", &cliUsage) {
		t.Fatalf("expected false when CostUSD is already positive")
	}
	if !almostEqualCost(cliUsage.CostUSD, 0.1234) {
		t.Fatalf("CLI CostUSD was overwritten: got %.9f, want 0.1234", cliUsage.CostUSD)
	}

	// Unknown model -> false, CostUSD remains 0.
	unknown := Usage{InputTokens: 50_000, OutputTokens: 5_000}
	if EnsureUsageCost("nonexistent-model-v9", &unknown) || unknown.CostUSD != 0 {
		t.Fatalf("expected unknown model to leave CostUSD=0, got %+v", unknown)
	}
}

func TestPricingMiniMaxCacheWriteRates(t *testing.T) {
	t.Parallel()
	for _, model := range []string{"minimax-m2.5", "minimax-m2.5-highspeed", "minimax-m2.7"} {
		p, ok := LookupModelPricing(model)
		if !ok {
			t.Fatalf("LookupModelPricing(%q) not found", model)
		}
		if !almostEqualCost(p.CacheWritePerMTok, 0.375) {
			t.Fatalf("LookupModelPricing(%q).CacheWritePerMTok = %v, want 0.375", model, p.CacheWritePerMTok)
		}
	}
}

func TestPricing20261229KimiGLMAndGPT6Sol(t *testing.T) {
	t.Parallel()

	// Kimi K3.2 Flash (both kimi-k3.2-flash and CLI model ID k3.2-flash):
	// $0.30 input, $1.20 output, $0.006 cache read (98% off), $0.30 5m write (1.0x), $0.60 1h write (2.0x).
	for _, id := range []string{"kimi-k3.2-flash", "k3.2-flash", "moonshotai/kimi-k3.2-flash"} {
		got := EstimateUsageCostUSD(id, Usage{
			InputTokens:       100_000, // uncached
			OutputTokens:      50_000,
			CacheReadTokens:   500_000,
			CacheWriteTokens:  300_000, // 200k 5m + 100k 1h
			CacheWrite1hTokens: 100_000,
		})
		// 100k*0.30 (0.03) + 50k*1.20 (0.06) + 500k*0.006 (0.003) + 200k*0.30 (0.06) + 100k*0.60 (0.06) = 0.213
		if !almostEqualCost(got, 0.213) {
			t.Fatalf("%s cost = %.9f, want 0.213", id, got)
		}
	}

	// Kimi K3.1 Pro, K3.1 Pro Highspeed & K3 (5m=1.0x, 1h=2.0x).
	if p, ok := LookupModelPricing("kimi-k3.1-pro"); !ok || !almostEqualCost(p.InputPerMTok, 2.00) || !almostEqualCost(p.OutputPerMTok, 10.00) || !almostEqualCost(p.CacheReadPerMTok, 0.20) {
		t.Fatalf("kimi-k3.1-pro pricing = %+v (ok=%v)", p, ok)
	}
	if p, ok := LookupModelPricing("k3.1-pro"); !ok || !almostEqualCost(p.InputPerMTok, 2.00) {
		t.Fatalf("k3.1-pro pricing = %+v (ok=%v)", p, ok)
	}
	for _, id := range []string{"kimi-k3.1-pro-highspeed", "k3.1-pro-highspeed", "moonshotai/kimi-k3.1-pro-highspeed"} {
		got := EstimateUsageCostUSD(id, Usage{
			InputTokens:        100_000,
			OutputTokens:       50_000,
			CacheReadTokens:    500_000,
			CacheWriteTokens:   300_000, // 200k 5m ($4/M) + 100k 1h ($8/M)
			CacheWrite1hTokens: 100_000,
		})
		// 100k*4 (0.40) + 50k*20 (1.00) + 500k*0.20 (0.10) + 200k*4 (0.80) + 100k*8 (0.80) = 3.10
		if !almostEqualCost(got, 3.10) {
			t.Fatalf("%s cost = %.9f, want 3.10", id, got)
		}
	}
	k3Cost := EstimateUsageCostUSD("kimi-k3", Usage{
		InputTokens:        100_000,
		OutputTokens:       50_000,
		CacheReadTokens:    100_000,
		CacheWriteTokens:   200_000, // 100k 5m ($3/M) + 100k 1h ($6/M)
		CacheWrite1hTokens: 100_000,
	})
	// 100k*3 (0.30) + 50k*15 (0.75) + 100k*0.30 (0.03) + 100k*3 (0.30) + 100k*6 (0.60) = 1.98
	if !almostEqualCost(k3Cost, 1.98) {
		t.Fatalf("kimi-k3 cost = %.9f, want 1.98", k3Cost)
	}

	// GPT-6 Sol cached input is $0.20 short / $0.40 long (>272K), distinct from GPT-6.1/6.2 Sol ($0.10/$0.20).
	gpt6SolShort := EstimateUsageCostUSD("gpt-6-sol", Usage{InputTokens: 200_000, CacheReadTokens: 100_000, InputIncludesCache: true})
	// uncached=100k*$2/M (0.20) + read=100k*$0.20/M (0.02) = 0.22
	if !almostEqualCost(gpt6SolShort, 0.22) {
		t.Fatalf("gpt-6-sol short = %.9f, want 0.22", gpt6SolShort)
	}
	gpt6SolLong := EstimateUsageCostUSD("gpt-6-sol", Usage{InputTokens: 300_000, CacheReadTokens: 100_000, InputIncludesCache: true})
	// uncached=200k*$4/M (0.80) + read=100k*$0.40/M (0.04) = 0.84
	if !almostEqualCost(gpt6SolLong, 0.84) {
		t.Fatalf("gpt-6-sol long = %.9f, want 0.84", gpt6SolLong)
	}

	// Z.ai GLM-5.4 & GLM-5.3 cache read rates.
	for _, id := range []string{"glm-5.4", "glm-5.3"} {
		p, ok := LookupModelPricing(id)
		if !ok || !almostEqualCost(p.InputPerMTok, 1.40) || !almostEqualCost(p.OutputPerMTok, 4.40) || !almostEqualCost(p.CacheReadPerMTok, 0.26) {
			t.Fatalf("%s pricing = %+v (ok=%v)", id, p, ok)
		}
	}
	if p, ok := LookupModelPricing("glm-5.3-flash"); !ok || !almostEqualCost(p.CacheReadPerMTok, 0.03) {
		t.Fatalf("glm-5.3-flash pricing = %+v (ok=%v)", p, ok)
	}
}

package harness

import (
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// ModelPricing defines official API token pricing in USD per 1,000,000 tokens.
// Zero values for CacheReadPerMTok or CacheWritePerMTok fall back to the
// effective input token rate when cache tokens are billed.
type ModelPricing struct {
	InputPerMTok          float64
	OutputPerMTok         float64
	CacheReadPerMTok      float64
	CacheWritePerMTok     float64
	LongContextThreshold  int  // prompt token threshold for long-context tier (0 = none)
	LongContextInclusive  bool // true for >= threshold, false for > threshold
	LongInputPerMTok      float64
	LongOutputPerMTok     float64
	LongCacheReadPerMTok  float64
	LongCacheWritePerMTok float64
}

type pricingEntry struct {
	key     string
	pricing ModelPricing
}

// modelPricingTable holds 2026-12 official API rates (USD per 1M tokens)
// covering all major models across Pebble Bot's built-in harnesses.
var modelPricingTable = map[string]ModelPricing{
	// Anthropic
	"claude-fable-5.2":  {InputPerMTok: 8, OutputPerMTok: 40, CacheReadPerMTok: 0.20, CacheWritePerMTok: 10},
	"fable":             {InputPerMTok: 8, OutputPerMTok: 40, CacheReadPerMTok: 0.20, CacheWritePerMTok: 10},
	"claude-mythos-5.2": {InputPerMTok: 8, OutputPerMTok: 40, CacheReadPerMTok: 0.20, CacheWritePerMTok: 10},
	"claude-fable-5.1":  {InputPerMTok: 10, OutputPerMTok: 50, CacheReadPerMTok: 0.25, CacheWritePerMTok: 12.50},
	"claude-mythos-5.1": {InputPerMTok: 10, OutputPerMTok: 50, CacheReadPerMTok: 0.25, CacheWritePerMTok: 12.50},
	"claude-fable-5":    {InputPerMTok: 10, OutputPerMTok: 50, CacheReadPerMTok: 1, CacheWritePerMTok: 12.50},
	"claude-mythos-5":   {InputPerMTok: 10, OutputPerMTok: 50, CacheReadPerMTok: 1, CacheWritePerMTok: 12.50},
	"claude-opus-5.6":   {InputPerMTok: 4, OutputPerMTok: 20, CacheReadPerMTok: 0.20, CacheWritePerMTok: 5},
	"claude-opus-5.5":   {InputPerMTok: 4, OutputPerMTok: 20, CacheReadPerMTok: 0.20, CacheWritePerMTok: 5},
	"opus":              {InputPerMTok: 4, OutputPerMTok: 20, CacheReadPerMTok: 0.20, CacheWritePerMTok: 5},
	"claude-sonnet-5.6": {InputPerMTok: 2, OutputPerMTok: 10, CacheReadPerMTok: 0.10, CacheWritePerMTok: 2.50},
	"claude-sonnet-5.5": {InputPerMTok: 2, OutputPerMTok: 10, CacheReadPerMTok: 0.10, CacheWritePerMTok: 2.50},
	"sonnet":            {InputPerMTok: 2, OutputPerMTok: 10, CacheReadPerMTok: 0.10, CacheWritePerMTok: 2.50},
	"claude-sonnet-5":   {InputPerMTok: 2, OutputPerMTok: 10, CacheReadPerMTok: 0.20, CacheWritePerMTok: 2.50},
	"claude-haiku-5.5": {
		InputPerMTok: 0.10, OutputPerMTok: 0.50, CacheReadPerMTok: 0.01, CacheWritePerMTok: 0.125,
		LongContextThreshold: 100_000, LongInputPerMTok: 0.50, LongOutputPerMTok: 2.50, LongCacheReadPerMTok: 0.05, LongCacheWritePerMTok: 0.625,
	},
	"haiku": {
		InputPerMTok: 0.10, OutputPerMTok: 0.50, CacheReadPerMTok: 0.01, CacheWritePerMTok: 0.125,
		LongContextThreshold: 100_000, LongInputPerMTok: 0.50, LongOutputPerMTok: 2.50, LongCacheReadPerMTok: 0.05, LongCacheWritePerMTok: 0.625,
	},
	"claude-opus-5":     {InputPerMTok: 5, OutputPerMTok: 25, CacheReadPerMTok: 0.50, CacheWritePerMTok: 6.25},
	"claude-opus-4.8":   {InputPerMTok: 5, OutputPerMTok: 25, CacheReadPerMTok: 0.50, CacheWritePerMTok: 6.25},
	"claude-opus-4.7":   {InputPerMTok: 5, OutputPerMTok: 25, CacheReadPerMTok: 0.50, CacheWritePerMTok: 6.25},
	"claude-opus-4.6":   {InputPerMTok: 5, OutputPerMTok: 25, CacheReadPerMTok: 0.50, CacheWritePerMTok: 6.25},
	"claude-opus-4.5":   {InputPerMTok: 5, OutputPerMTok: 25, CacheReadPerMTok: 0.50, CacheWritePerMTok: 6.25},
	"claude-opus-4.1":   {InputPerMTok: 15, OutputPerMTok: 75, CacheReadPerMTok: 1.50, CacheWritePerMTok: 18.75},
	"claude-opus-4":     {InputPerMTok: 15, OutputPerMTok: 75, CacheReadPerMTok: 1.50, CacheWritePerMTok: 18.75},
	"claude-sonnet-4.6": {InputPerMTok: 3, OutputPerMTok: 15, CacheReadPerMTok: 0.30, CacheWritePerMTok: 3.75},
	"claude-sonnet-4.5": {InputPerMTok: 3, OutputPerMTok: 15, CacheReadPerMTok: 0.30, CacheWritePerMTok: 3.75},
	"claude-sonnet-4":   {InputPerMTok: 3, OutputPerMTok: 15, CacheReadPerMTok: 0.30, CacheWritePerMTok: 3.75},
	"claude-haiku-4.5":  {InputPerMTok: 1, OutputPerMTok: 5, CacheReadPerMTok: 0.10, CacheWritePerMTok: 1.25},

	// OpenAI (GPT-6 / GPT-5.6 / GPT-5.4 apply >272K whole-request long-context tiers: 2x input/cache, 1.5x output)
	"gpt-6.3-astra": {
		InputPerMTok: 8, OutputPerMTok: 40, CacheReadPerMTok: 0.40, CacheWritePerMTok: 10,
		LongContextThreshold: 272_000, LongInputPerMTok: 16, LongOutputPerMTok: 60, LongCacheReadPerMTok: 0.80, LongCacheWritePerMTok: 20,
	},
	"gpt-6.2-astra": {
		InputPerMTok: 8, OutputPerMTok: 40, CacheReadPerMTok: 0.40, CacheWritePerMTok: 10,
		LongContextThreshold: 272_000, LongInputPerMTok: 16, LongOutputPerMTok: 60, LongCacheReadPerMTok: 0.80, LongCacheWritePerMTok: 20,
	},
	"gpt-6-astra": {
		InputPerMTok: 10, OutputPerMTok: 50, CacheReadPerMTok: 1, CacheWritePerMTok: 12.50,
		LongContextThreshold: 272_000, LongInputPerMTok: 20, LongOutputPerMTok: 75, LongCacheReadPerMTok: 2, LongCacheWritePerMTok: 25,
	},
	"gpt-6.2-sol": {
		InputPerMTok: 2, OutputPerMTok: 10, CacheReadPerMTok: 0.10, CacheWritePerMTok: 2.50,
		LongContextThreshold: 272_000, LongInputPerMTok: 4, LongOutputPerMTok: 15, LongCacheReadPerMTok: 0.20, LongCacheWritePerMTok: 5,
	},
	"gpt-6.1-sol": {
		InputPerMTok: 2, OutputPerMTok: 10, CacheReadPerMTok: 0.10, CacheWritePerMTok: 2.50,
		LongContextThreshold: 272_000, LongInputPerMTok: 4, LongOutputPerMTok: 15, LongCacheReadPerMTok: 0.20, LongCacheWritePerMTok: 5,
	},
	"gpt-6-sol": {
		InputPerMTok: 2, OutputPerMTok: 10, CacheReadPerMTok: 0.20, CacheWritePerMTok: 2.50,
		LongContextThreshold: 272_000, LongInputPerMTok: 4, LongOutputPerMTok: 15, LongCacheReadPerMTok: 0.40, LongCacheWritePerMTok: 5,
	},
	"gpt-6.1-terra": {
		InputPerMTok: 1, OutputPerMTok: 5, CacheReadPerMTok: 0.05, CacheWritePerMTok: 1.25,
		LongContextThreshold: 272_000, LongInputPerMTok: 2, LongOutputPerMTok: 7.50, LongCacheReadPerMTok: 0.10, LongCacheWritePerMTok: 2.50,
	},
	"gpt-6-luna": {
		InputPerMTok: 0.10, OutputPerMTok: 0.50, CacheReadPerMTok: 0.01, CacheWritePerMTok: 0.125,
		LongContextThreshold: 272_000, LongInputPerMTok: 0.20, LongOutputPerMTok: 0.75, LongCacheReadPerMTok: 0.02, LongCacheWritePerMTok: 0.25,
	},
	"gpt-5.6-sol": {
		InputPerMTok: 5, OutputPerMTok: 30, CacheReadPerMTok: 0.50,
		LongContextThreshold: 272_000, LongInputPerMTok: 10, LongOutputPerMTok: 45, LongCacheReadPerMTok: 1,
	},
	"gpt-5.4": {
		InputPerMTok: 2.50, OutputPerMTok: 15, CacheReadPerMTok: 0.25,
		LongContextThreshold: 272_000, LongInputPerMTok: 5, LongOutputPerMTok: 22.50, LongCacheReadPerMTok: 0.50,
	},
	"gpt-5.4-mini":  {InputPerMTok: 0.75, OutputPerMTok: 4.50, CacheReadPerMTok: 0.075},
	"gpt-5.4-nano":  {InputPerMTok: 0.20, OutputPerMTok: 1.25, CacheReadPerMTok: 0.02},
	"gpt-5.4-pro":   {InputPerMTok: 30, OutputPerMTok: 180},
	"gpt-5.5-pro":   {InputPerMTok: 30, OutputPerMTok: 180},
	"gpt-5.3-codex": {InputPerMTok: 1.75, OutputPerMTok: 14, CacheReadPerMTok: 0.175},
	"gpt-5.2-codex": {InputPerMTok: 1.75, OutputPerMTok: 14, CacheReadPerMTok: 0.175},
	"gpt-5":         {InputPerMTok: 1.25, OutputPerMTok: 10, CacheReadPerMTok: 0.125},
	"o3-pro":        {InputPerMTok: 20, OutputPerMTok: 80},
	"o3":            {InputPerMTok: 2, OutputPerMTok: 8, CacheReadPerMTok: 0.50},
	"o3-mini":       {InputPerMTok: 1.10, OutputPerMTok: 4.40},

	// Google Gemini
	"gemini-titanium":              {InputPerMTok: 6, OutputPerMTok: 30, CacheReadPerMTok: 0.30},
	"gemini-4-carbon":              {InputPerMTok: 4, OutputPerMTok: 20, CacheReadPerMTok: 0.20},
	"gemini-4-argon":               {InputPerMTok: 4, OutputPerMTok: 20, CacheReadPerMTok: 0.20},
	"gemini-4-neon":                {InputPerMTok: 3, OutputPerMTok: 15, CacheReadPerMTok: 0.15},
	"gemini-pro-orchestrator-neon": {InputPerMTok: 3, OutputPerMTok: 15, CacheReadPerMTok: 0.15},
	"gemini-pro-orchestrator":      {InputPerMTok: 4, OutputPerMTok: 20, CacheReadPerMTok: 0.20},
	"gemini-helium":                {InputPerMTok: 1.50, OutputPerMTok: 7.50, CacheReadPerMTok: 0.075},
	"gemini-4-hydrogen":            {InputPerMTok: 1.50, OutputPerMTok: 7.50, CacheReadPerMTok: 0.075},
	"gemini-3.8-flash":      {InputPerMTok: 0.75, OutputPerMTok: 3.75, CacheReadPerMTok: 0.075},
	"gemini-3.7-flash":      {InputPerMTok: 0.75, OutputPerMTok: 3.75, CacheReadPerMTok: 0.075},
	"gemini-3.6-flash":      {InputPerMTok: 0.75, OutputPerMTok: 3.75, CacheReadPerMTok: 0.075},
	"gemini-3.5-flash-lite": {InputPerMTok: 0.30, OutputPerMTok: 2.50, CacheReadPerMTok: 0.03},
	"gemini-3.1-pro": {
		InputPerMTok: 2, OutputPerMTok: 12, CacheReadPerMTok: 0.20,
		LongContextThreshold: 200_000, LongInputPerMTok: 4, LongOutputPerMTok: 18, LongCacheReadPerMTok: 0.40,
	},
	"gemini-3.1-flash-lite": {InputPerMTok: 0.25, OutputPerMTok: 1.50, CacheReadPerMTok: 0.025},
	"gemini-3-flash":        {InputPerMTok: 0.50, OutputPerMTok: 3, CacheReadPerMTok: 0.05},
	"gemini-2.5-pro": {
		InputPerMTok: 1.25, OutputPerMTok: 10, CacheReadPerMTok: 0.125,
		LongContextThreshold: 200_000, LongInputPerMTok: 2.50, LongOutputPerMTok: 15, LongCacheReadPerMTok: 0.25,
	},
	"gemini-2.5-flash":      {InputPerMTok: 0.30, OutputPerMTok: 2.50, CacheReadPerMTok: 0.03},
	"gemini-2.5-flash-lite": {InputPerMTok: 0.10, OutputPerMTok: 0.40, CacheReadPerMTok: 0.01},

	// DeepSeek
	"deepseek-v4-pro":      {InputPerMTok: 1.32, OutputPerMTok: 3.96, CacheReadPerMTok: 0.044},
	"deepseek-flash":       {InputPerMTok: 0.30, OutputPerMTok: 1.20, CacheReadPerMTok: 0.006},
	"deepseek-v4-flash":    {InputPerMTok: 0.30, OutputPerMTok: 1.20, CacheReadPerMTok: 0.006},
	"deepseek-v4.1-flash":  {InputPerMTok: 0.30, OutputPerMTok: 1.20, CacheReadPerMTok: 0.006},
	"deepseek-r1":          {InputPerMTok: 0.55, OutputPerMTok: 2.19, CacheReadPerMTok: 0.14},
	"deepseek-v3":          {InputPerMTok: 0.27, OutputPerMTok: 1.10, CacheReadPerMTok: 0.07},

	// xAI Grok
	"grok-4.7": {
		InputPerMTok: 2, OutputPerMTok: 6, CacheReadPerMTok: 0.50,
		LongContextThreshold: 200_000, LongContextInclusive: true, LongInputPerMTok: 4, LongOutputPerMTok: 12, LongCacheReadPerMTok: 1.00,
	},
	"grok-4.6": {
		InputPerMTok: 2, OutputPerMTok: 6, CacheReadPerMTok: 0.50,
		LongContextThreshold: 200_000, LongContextInclusive: true, LongInputPerMTok: 4, LongOutputPerMTok: 12, LongCacheReadPerMTok: 1.00,
	},
	"grok-4.5": {
		InputPerMTok: 2, OutputPerMTok: 6, CacheReadPerMTok: 0.30,
		LongContextThreshold: 200_000, LongContextInclusive: true, LongInputPerMTok: 4, LongOutputPerMTok: 12, LongCacheReadPerMTok: 0.60,
	},
	"grok-4.3": {
		InputPerMTok: 1.25, OutputPerMTok: 2.50, CacheReadPerMTok: 0.20,
		LongContextThreshold: 200_000, LongContextInclusive: true, LongInputPerMTok: 2.50, LongOutputPerMTok: 5.00, LongCacheReadPerMTok: 0.40,
	},
	"grok-4.20": {
		InputPerMTok: 1.25, OutputPerMTok: 2.50, CacheReadPerMTok: 0.20,
		LongContextThreshold: 200_000, LongContextInclusive: true, LongInputPerMTok: 2.50, LongOutputPerMTok: 5.00, LongCacheReadPerMTok: 0.40,
	},
	"grok-build-0.1": {
		InputPerMTok: 1, OutputPerMTok: 2, CacheReadPerMTok: 0.20,
		LongContextThreshold: 200_000, LongContextInclusive: true, LongInputPerMTok: 2, LongOutputPerMTok: 4, LongCacheReadPerMTok: 0.40,
	},
	"grok-code-fast-1": {InputPerMTok: 0.20, OutputPerMTok: 1.50},
	"grok-4":           {InputPerMTok: 3, OutputPerMTok: 15, CacheReadPerMTok: 0.75},

	// Alibaba Qwen
	"qwen4-max":   {InputPerMTok: 1.50, OutputPerMTok: 4.50, CacheReadPerMTok: 0.075, CacheWritePerMTok: 1.875},
	"qwen3.8-max": {InputPerMTok: 2, OutputPerMTok: 6, CacheReadPerMTok: 0.25},
	"qwen3.7-max": {InputPerMTok: 2.50, OutputPerMTok: 7.50},
	"qwen3.7-plus": {
		InputPerMTok: 0.40, OutputPerMTok: 1.60,
		LongContextThreshold: 256_000, LongInputPerMTok: 1.20, LongOutputPerMTok: 4.80,
	},
	"qwen3.5-plus": {
		InputPerMTok: 0.40, OutputPerMTok: 1.60,
		LongContextThreshold: 256_000, LongInputPerMTok: 1.20, LongOutputPerMTok: 4.80,
	},
	"qwen3-coder-plus": {
		InputPerMTok: 0.40, OutputPerMTok: 1.60,
		LongContextThreshold: 256_000, LongInputPerMTok: 1.20, LongOutputPerMTok: 4.80,
	},
	"qwen3-coder-flash": {InputPerMTok: 0.15, OutputPerMTok: 0.47, CacheReadPerMTok: 0.016},
	"qwen3.8-flash":     {InputPerMTok: 0.15, OutputPerMTok: 0.47, CacheReadPerMTok: 0.016},
	"qwen3.6-flash":     {InputPerMTok: 0.15, OutputPerMTok: 0.47, CacheReadPerMTok: 0.016},
	"qwen-plus":         {InputPerMTok: 0.40, OutputPerMTok: 1.20},
	"qwen-turbo":        {InputPerMTok: 0.05, OutputPerMTok: 0.20},

	// Tencent Hunyuan
	"hunyuan-turbos": {InputPerMTok: 0.11, OutputPerMTok: 0.28},
	"hunyuan-t1":     {InputPerMTok: 0.14, OutputPerMTok: 0.56},

	// MiniMax
	"minimax-m4":           {InputPerMTok: 0.80, OutputPerMTok: 3.10, CacheReadPerMTok: 0.05},
	"minimax-m4-highspeed": {InputPerMTok: 1.60, OutputPerMTok: 6.20, CacheReadPerMTok: 0.10},
	"minimax-m3": {
		InputPerMTok: 0.30, OutputPerMTok: 1.20, CacheReadPerMTok: 0.06,
		LongContextThreshold: 512_000, LongInputPerMTok: 0.60, LongOutputPerMTok: 2.40, LongCacheReadPerMTok: 0.12,
	},
	"minimax-m3.1-flash":     {InputPerMTok: 0.15, OutputPerMTok: 0.60, CacheReadPerMTok: 0.015},
	"minimax-m2.7":           {InputPerMTok: 0.30, OutputPerMTok: 1.20, CacheReadPerMTok: 0.06, CacheWritePerMTok: 0.375},
	"minimax-m2.5-highspeed": {InputPerMTok: 0.30, OutputPerMTok: 1.20, CacheReadPerMTok: 0.06, CacheWritePerMTok: 0.375},
	"minimax-m2.5":           {InputPerMTok: 0.30, OutputPerMTok: 1.20, CacheReadPerMTok: 0.06, CacheWritePerMTok: 0.375},

	// Other OpenCode / Pi / Kimi models
	"glm-5.4":         {InputPerMTok: 1.40, OutputPerMTok: 4.40, CacheReadPerMTok: 0.26},
	"glm-5.3":         {InputPerMTok: 1.40, OutputPerMTok: 4.40, CacheReadPerMTok: 0.26},
	"glm-5.3-flash":   {InputPerMTok: 0.15, OutputPerMTok: 0.50, CacheReadPerMTok: 0.03},
	"kimi-k3.2-flash": {InputPerMTok: 0.30, OutputPerMTok: 1.20, CacheReadPerMTok: 0.006, CacheWritePerMTok: 0.30},
	"k3.2-flash":      {InputPerMTok: 0.30, OutputPerMTok: 1.20, CacheReadPerMTok: 0.006, CacheWritePerMTok: 0.30},
	"kimi-k3.1-pro-highspeed": {InputPerMTok: 4.00, OutputPerMTok: 20.00, CacheReadPerMTok: 0.20, CacheWritePerMTok: 4.00},
	"k3.1-pro-highspeed":      {InputPerMTok: 4.00, OutputPerMTok: 20.00, CacheReadPerMTok: 0.20, CacheWritePerMTok: 4.00},
	"kimi-k3.1-pro":           {InputPerMTok: 2.00, OutputPerMTok: 10.00, CacheReadPerMTok: 0.20, CacheWritePerMTok: 2.00},
	"k3.1-pro":                {InputPerMTok: 2.00, OutputPerMTok: 10.00, CacheReadPerMTok: 0.20, CacheWritePerMTok: 2.00},
	"kimi-k3":                 {InputPerMTok: 3.00, OutputPerMTok: 15.00, CacheReadPerMTok: 0.30, CacheWritePerMTok: 3.00},
	"kimi-k2.7-code":  {InputPerMTok: 0.95, OutputPerMTok: 4.00},
	"kimi-for-coding": {InputPerMTok: 0.95, OutputPerMTok: 4.00},
}

// sortedPricingPrefixes stores canonical model keys sorted by length descending
// (and lexicographically for tie-breaking) for deterministic longest-prefix lookup.
var sortedPricingPrefixes []pricingEntry

func init() {
	sortedPricingPrefixes = make([]pricingEntry, 0, len(modelPricingTable))
	for k, p := range modelPricingTable {
		sortedPricingPrefixes = append(sortedPricingPrefixes, pricingEntry{key: k, pricing: p})
	}
	sort.Slice(sortedPricingPrefixes, func(i, j int) bool {
		if len(sortedPricingPrefixes[i].key) != len(sortedPricingPrefixes[j].key) {
			return len(sortedPricingPrefixes[i].key) > len(sortedPricingPrefixes[j].key)
		}
		return sortedPricingPrefixes[i].key < sortedPricingPrefixes[j].key
	})
}

var modelPricingSuffixes = []string{
	"-non-thinking",
	"-thinking",
	"-reasoning",
	"-preview",
	"-latest",
	"-xhigh",
	"-medium",
	"-high",
	"-low",
	"-exp",
}

// normalizePricingModelID canonicalizes a raw model identifier for pricing lookup:
// lowercase, strip provider/namespace prefixes, strip bracket/tag/version suffixes,
// and normalize Anthropic hyphenated minor versions (e.g. claude-opus-4-6 -> claude-opus-4.6).
func normalizePricingModelID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	// Strip provider / federated namespace prefixes (e.g. "anthropic/", "openrouter/anthropic/", "deepseek-account/").
	if idx := strings.LastIndexByte(s, '/'); idx >= 0 {
		s = s[idx+1:]
	}
	// Strip bracketed context tags (e.g. "claude-opus-4-6[1m]"), Vertex @date, and :tag suffixes.
	if idx := strings.IndexByte(s, '['); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '@'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, ':'); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// Iteratively strip known thinking/effort/release/date suffixes.
	for {
		prev := s
		s = stripTrailingDateSuffix(s)
		for _, suf := range modelPricingSuffixes {
			if strings.HasSuffix(s, suf) && len(s) > len(suf) {
				s = s[:len(s)-len(suf)]
			}
		}
		if s == prev {
			break
		}
	}
	s = normalizeAnthropicMinorVersion(s)
	return s
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isValidMonthDay(mm, dd string) bool {
	if len(mm) != 2 || len(dd) != 2 || !isAllDigits(mm) || !isAllDigits(dd) {
		return false
	}
	m := int(mm[0]-'0')*10 + int(mm[1]-'0')
	d := int(dd[0]-'0')*10 + int(dd[1]-'0')
	return m >= 1 && m <= 12 && d >= 1 && d <= 31
}

func stripTrailingDateSuffix(s string) string {
	// -YYYY-MM-DD (11 bytes, e.g. "-2026-05-21")
	if len(s) > 11 && s[len(s)-11] == '-' && s[len(s)-6] == '-' && s[len(s)-3] == '-' {
		yyyy := s[len(s)-10 : len(s)-6]
		mm := s[len(s)-5 : len(s)-3]
		dd := s[len(s)-2:]
		if isAllDigits(yyyy) && strings.HasPrefix(yyyy, "20") && isValidMonthDay(mm, dd) {
			return s[:len(s)-11]
		}
	}
	// -YYYYMMDD (9 bytes, e.g. "-20260521")
	if len(s) > 9 && s[len(s)-9] == '-' {
		tail := s[len(s)-8:]
		if isAllDigits(tail) && strings.HasPrefix(tail, "20") && isValidMonthDay(tail[4:6], tail[6:8]) {
			return s[:len(s)-9]
		}
	}
	// -MM-DD (6 bytes, e.g. "-12-14")
	if len(s) > 6 && s[len(s)-6] == '-' && s[len(s)-3] == '-' {
		mm := s[len(s)-5 : len(s)-3]
		dd := s[len(s)-2:]
		if isValidMonthDay(mm, dd) {
			return s[:len(s)-6]
		}
	}
	// -MMDD (5 bytes, e.g. "-1214")
	if len(s) > 5 && s[len(s)-5] == '-' {
		tail := s[len(s)-4:]
		if isValidMonthDay(tail[0:2], tail[2:4]) {
			return s[:len(s)-5]
		}
	}
	return s
}

// normalizeAnthropicMinorVersion converts hyphenated Claude versions like
// "claude-opus-4-6" or "claude-haiku-5-5" to "claude-opus-4.6" / "claude-haiku-5.5".
func normalizeAnthropicMinorVersion(s string) string {
	if !strings.HasPrefix(s, "claude-") {
		return s
	}
	// Layout: "claude-" + family + "-" + major + "-" + minor (+ optional "-" + rest)
	rest := s[len("claude-"):]
	h1 := strings.IndexByte(rest, '-')
	if h1 < 0 {
		return s
	}
	afterFam := rest[h1+1:]
	h2 := strings.IndexByte(afterFam, '-')
	if h2 < 1 || h2 > 2 {
		return s
	}
	major := afterFam[:h2]
	if !isAllDigits(major) {
		return s
	}
	afterMaj := afterFam[h2+1:]
	h3 := strings.IndexByte(afterMaj, '-')
	minor := afterMaj
	if h3 >= 0 {
		minor = afterMaj[:h3]
	}
	if len(minor) < 1 || len(minor) > 2 || !isAllDigits(minor) {
		return s
	}
	// Replace only the single '-' between major and minor with '.'.
	dashPos := len("claude-") + h1 + 1 + h2
	buf := make([]byte, len(s))
	copy(buf, s)
	buf[dashPos] = '.'
	return string(buf)
}

type cachedPricingLookup struct {
	pricing ModelPricing
	ok      bool
}

type pricingFastCacheEntry struct {
	model   string
	pricing ModelPricing
	ok      bool
}

var (
	pricingFastCache   [256]atomic.Pointer[pricingFastCacheEntry]
	pricingLookupMu    sync.RWMutex
	pricingLookupCache = make(map[string]cachedPricingLookup)
)

// LookupModelPricing resolves the built-in 2026-12 API pricing for a model ID.
// It normalizes provider prefixes and effort/date suffixes, checking exact IDs
// first and then the longest canonical prefix on a token boundary.
func LookupModelPricing(model string) (ModelPricing, bool) {
	slot := fastHashHarnessStr(2166136261, model) & 255
	if e := pricingFastCache[slot].Load(); e != nil && e.model == model {
		return e.pricing, e.ok
	}
	if p, ok := modelPricingTable[model]; ok {
		pricingFastCache[slot].Store(&pricingFastCacheEntry{model: model, pricing: p, ok: true})
		return p, true
	}
	pricingLookupMu.RLock()
	if hit, ok := pricingLookupCache[model]; ok {
		pricingLookupMu.RUnlock()
		pricingFastCache[slot].Store(&pricingFastCacheEntry{model: model, pricing: hit.pricing, ok: hit.ok})
		return hit.pricing, hit.ok
	}
	pricingLookupMu.RUnlock()

	p, ok := lookupModelPricingUncached(model)
	pricingLookupMu.Lock()
	if len(pricingLookupCache) >= 512 {
		clear(pricingLookupCache)
	}
	pricingLookupCache[model] = cachedPricingLookup{pricing: p, ok: ok}
	pricingLookupMu.Unlock()
	pricingFastCache[slot].Store(&pricingFastCacheEntry{model: model, pricing: p, ok: ok})
	return p, ok
}

func lookupModelPricingUncached(model string) (ModelPricing, bool) {
	norm := normalizePricingModelID(model)
	if norm == "" {
		return ModelPricing{}, false
	}
	if p, ok := modelPricingTable[norm]; ok {
		return p, true
	}
	for _, entry := range sortedPricingPrefixes {
		if !strings.HasPrefix(norm, entry.key) {
			continue
		}
		if len(norm) == len(entry.key) {
			return entry.pricing, true
		}
		next := norm[len(entry.key)]
		if next == '-' || next == '_' {
			return entry.pricing, true
		}
	}
	return ModelPricing{}, false
}

// EstimateUsageCostUSD calculates an estimated USD cost for u using the built-in
// pricing table for model. Returns 0 for unknown models or zero/negative token usage.
func EstimateUsageCostUSD(model string, u Usage) float64 {
	p, ok := LookupModelPricing(model)
	if !ok {
		return 0
	}
	inTok := max(0, u.InputTokens)
	outTok := max(0, u.OutputTokens)
	cacheRead := max(0, u.CacheReadTokens)
	cacheWrite := max(0, u.CacheWriteTokens)
	cacheWrite1h := max(0, u.CacheWrite1hTokens)
	if inTok == 0 && outTok == 0 && cacheRead == 0 && cacheWrite == 0 && cacheWrite1h == 0 {
		return 0
	}

	var cacheWrite5m int
	if cacheWrite > 0 {
		if cacheWrite1h > cacheWrite {
			cacheWrite1h = cacheWrite
		}
		cacheWrite5m = cacheWrite - cacheWrite1h
	}

	uncachedIn := inTok
	if u.InputIncludesCache {
		uncachedIn = max(0, inTok-cacheRead-cacheWrite5m-cacheWrite1h)
	}

	inRate := p.InputPerMTok
	outRate := p.OutputPerMTok
	cacheReadRate := p.CacheReadPerMTok
	cacheWriteRate := p.CacheWritePerMTok

	if p.LongContextThreshold > 0 {
		promptTokens := u.ContextTokens()
		isLong := (p.LongContextInclusive && promptTokens >= p.LongContextThreshold) ||
			(!p.LongContextInclusive && promptTokens > p.LongContextThreshold)
		if isLong {
			if p.LongInputPerMTok > 0 {
				inRate = p.LongInputPerMTok
			}
			if p.LongOutputPerMTok > 0 {
				outRate = p.LongOutputPerMTok
			}
			if p.LongCacheReadPerMTok > 0 {
				cacheReadRate = p.LongCacheReadPerMTok
			}
			if p.LongCacheWritePerMTok > 0 {
				cacheWriteRate = p.LongCacheWritePerMTok
			}
		}
	}

	if cacheReadRate <= 0 {
		cacheReadRate = inRate
	}
	if cacheWriteRate <= 0 {
		cacheWriteRate = inRate
	}
	cacheWrite1hRate := cacheWriteRate
	if p.CacheWritePerMTok > 0 {
		cacheWrite1hRate = inRate * 2.0
	}

	const perMillion = 1_000_000.0
	cost := (float64(uncachedIn)*inRate +
		float64(outTok)*outRate +
		float64(cacheRead)*cacheReadRate +
		float64(cacheWrite5m)*cacheWriteRate +
		float64(cacheWrite1h)*cacheWrite1hRate) / perMillion
	if cost < 0 {
		return 0
	}
	return cost
}

// CacheReadCostFactor returns the cache-read cost ratio relative to input tokens
// (CacheReadPerMTok / InputPerMTok) for a known model, or (0, false) if unknown
// or if CacheReadPerMTok is unset.
func CacheReadCostFactor(model string) (float64, bool) {
	p, ok := LookupModelPricing(model)
	if !ok || p.InputPerMTok <= 0 || p.CacheReadPerMTok <= 0 {
		return 0, false
	}
	return math.Round((p.CacheReadPerMTok/p.InputPerMTok)*1e6) / 1e6, true
}

// LongContextThresholdForModel returns the prompt token threshold where
// long-context pricing starts (0 if the model has no long-context cliff).
func LongContextThresholdForModel(model string) int {
	p, ok := LookupModelPricing(model)
	if !ok || p.LongContextThreshold <= 0 {
		return 0
	}
	return p.LongContextThreshold
}

// EnsureUsageCost populates u.CostUSD from the built-in pricing table ONLY when
// u.CostUSD <= 0 and token counts are positive. It never overwrites a positive
// CLI-reported CostUSD. Returns true if u.CostUSD was filled.
func EnsureUsageCost(model string, u *Usage) bool {
	if u == nil || u.CostUSD > 0 {
		return false
	}
	if u.InputTokens <= 0 && u.OutputTokens <= 0 && u.CacheReadTokens <= 0 && u.CacheWriteTokens <= 0 && u.CacheWrite1hTokens <= 0 {
		return false
	}
	cost := EstimateUsageCostUSD(model, *u)
	if cost <= 0 {
		return false
	}
	u.CostUSD = cost
	return true
}

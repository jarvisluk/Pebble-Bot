package cachewindow

import (
	"cmp"
	"strings"
	"sync/atomic"
)

const defaultHarness, defaultProvider, defaultModel = "unknown", "default", "default"

type Target struct {
	Harness  string `json:"harness"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

func (t Target) Key() string { return ProfileKey(t.Harness, t.Provider, t.Model) }
func ProfileKey(harness, provider, model string) string {
	h, p, m := normalizeSegment(harness, defaultHarness), normalizeSegment(provider, defaultProvider), normalizeSegment(model, defaultModel)
	return h + "::" + p + "::" + m
}
type normTargetCacheEntry struct {
	harness, runtimeProvider, runtimeModel, configuredModel string
	out                                                     Target
}

var normTargetCache [256]atomic.Pointer[normTargetCacheEntry]

func fastHashStr(h uint32, s string) uint32 {
	n := len(s)
	h ^= uint32(n)
	h *= 16777619
	if n > 0 {
		h ^= uint32(s[0]) | (uint32(s[n>>1]) << 8) | (uint32(s[n-1]) << 16)
		h *= 16777619
	}
	return h
}

func fnv1aStrings4(a, b, c, d string) uint32 {
	h := fastHashStr(2166136261, a)
	h = fastHashStr(h, b)
	h = fastHashStr(h, c)
	return fastHashStr(h, d)
}

func NormalizeTarget(harness, runtimeProvider, runtimeModel, configuredModel string) Target {
	slot := fnv1aStrings4(harness, runtimeProvider, runtimeModel, configuredModel) & 255
	if e := normTargetCache[slot].Load(); e != nil &&
		e.harness == harness &&
		e.runtimeProvider == runtimeProvider &&
		e.runtimeModel == runtimeModel &&
		e.configuredModel == configuredModel {
		return e.out
	}
	h, rp, rm, cm := normalizeSegment(harness, defaultHarness), cleanToken(runtimeProvider), cleanToken(runtimeModel), cleanToken(configuredModel)
	provider, model := rp, rm
	if model = cmp.Or(model, cm); provider != "" {
		if len(model) > len(provider)+1 && model[len(provider)] == '/' && strings.HasPrefix(model, provider) {
			model = strings.TrimSpace(model[len(provider)+1:])
		}
	} else {
		if p, rest, ok := splitProviderModel(model); ok {
			provider, model = p, rest
		} else if rm != "" && cm != "" {
			if p, _, ok := splitProviderModel(cm); ok {
				provider = p
			}
		}
	}
	if provider == "" {
		provider = inferDefaultProvider(h, model)
	}
	out := Target{Harness: h, Provider: normalizeSegment(provider, defaultProvider), Model: normalizeSegment(model, defaultModel)}
	normTargetCache[slot].Store(&normTargetCacheEntry{
		harness:         harness,
		runtimeProvider: runtimeProvider,
		runtimeModel:    runtimeModel,
		configuredModel: configuredModel,
		out:             out,
	})
	return out
}
func splitProviderModel(raw string) (provider, model string, ok bool) {
	p, rest, found := strings.Cut(raw, "/")
	if !found {
		return "", "", false
	}
	p = cleanToken(p)
	if rest = cleanToken(rest); p == "" || rest == "" {
		return "", "", false
	}
	return p, rest, true
}
func inferDefaultProvider(harness, model string) string {
	switch harness {
	case "claude":
		return "anthropic"
	case "codex":
		return "openai"
	case "dsh":
		return "deepseek"
	case "grok":
		return "xai"
	case "agy":
		if p := inferProviderFromModelPrefix(model); p != "" {
			return p
		}
		return "google"
	default:
		return defaultProvider
	}
}
func inferProviderFromModelPrefix(model string) string {
	m := cleanToken(model)
	switch {
	case m == "":
		return ""
	case strings.HasPrefix(m, "claude") || hasClaudeAliasToken(m, "sonnet") || hasClaudeAliasToken(m, "opus") || hasClaudeAliasToken(m, "haiku"):
		return "anthropic"
	case strings.HasPrefix(m, "gpt-"), strings.HasPrefix(m, "gpt4"), strings.HasPrefix(m, "gpt5"), strings.HasPrefix(m, "o1"), strings.HasPrefix(m, "o3"), strings.HasPrefix(m, "o4"), strings.HasPrefix(m, "chatgpt"):
		return "openai"
	case strings.HasPrefix(m, "deepseek"):
		return "deepseek"
	case strings.HasPrefix(m, "grok"):
		return "xai"
	case strings.HasPrefix(m, "gemini"):
		return "google"
	default:
		return ""
	}
}
func cleanToken(s string) string {
	n := len(s)
	if n == 0 {
		return ""
	}
	// Fast path: already trimmed lowercase ASCII (the common case for session IDs, harness, provider, model).
	if s[0] > ' ' && s[n-1] > ' ' {
		isClean := true
		for i := 0; i < n; i++ {
			c := s[i]
			if c >= 0x80 || (c >= 'A' && c <= 'Z') {
				isClean = false
				break
			}
		}
		if isClean {
			return s
		}
	}
	return strings.ToLower(strings.TrimSpace(s))
}
func normalizeSegment(s, fallback string) string {
	v := cleanToken(s)
	if v == "" {
		return fallback
	}
	for strings.Contains(v, "::") {
		v = strings.ReplaceAll(v, "::", ":")
	}
	return v
}

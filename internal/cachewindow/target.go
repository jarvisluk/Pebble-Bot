package cachewindow

import (
	"cmp"
	"strings"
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
func NormalizeTarget(harness, runtimeProvider, runtimeModel, configuredModel string) Target {
	h, rp, rm, cm := normalizeSegment(harness, defaultHarness), cleanToken(runtimeProvider), cleanToken(runtimeModel), cleanToken(configuredModel)
	provider, model := rp, rm
	if model = cmp.Or(model, cm); provider != "" {
		prefix := provider + "/"
		zzIf(strings.HasPrefix(model, prefix) && len(model) > len(prefix), func() { model = strings.TrimSpace(model[len(prefix):]) })
	} else {
		if p, rest, ok := splitProviderModel(model); ok {
			provider, model = p, rest
		} else if rm != "" && cm != "" {
			if p, _, ok := splitProviderModel(cm); ok {
				provider = p
			}
		}
	}
	zzIf(provider == "", func() { provider = inferDefaultProvider(h, model) })
	return Target{Harness: h, Provider: normalizeSegment(provider, defaultProvider), Model: normalizeSegment(model, defaultModel)}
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

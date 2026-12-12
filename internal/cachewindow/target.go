package cachewindow

import "strings"

const (
	defaultHarness  = "unknown"
	defaultProvider = "default"
	defaultModel    = "default"
)

type Target struct {
	Harness  string `json:"harness"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

func (t Target) Key() string {
	return ProfileKey(t.Harness, t.Provider, t.Model)
}

func ProfileKey(harness, provider, model string) string {
	h := normalizeSegment(harness, defaultHarness)
	p := normalizeSegment(provider, defaultProvider)
	m := normalizeSegment(model, defaultModel)
	return h + "::" + p + "::" + m
}

func NormalizeTarget(harness, runtimeProvider, runtimeModel, configuredModel string) Target {
	h := normalizeSegment(harness, defaultHarness)
	rp := cleanToken(runtimeProvider)
	rm := cleanToken(runtimeModel)
	cm := cleanToken(configuredModel)

	provider := rp
	model := rm
	if model == "" {
		model = cm
	}

	if provider != "" {
		prefix := provider + "/"
		if strings.HasPrefix(model, prefix) && len(model) > len(prefix) {
			model = strings.TrimSpace(model[len(prefix):])
		}
	} else {
		if p, rest, ok := splitProviderModel(model); ok {
			provider = p
			model = rest
		} else if rm != "" && cm != "" {
			if p, _, ok := splitProviderModel(cm); ok {
				provider = p
			}
		}
	}

	if provider == "" {
		provider = inferDefaultProvider(h, model)
	}

	return Target{
		Harness:  h,
		Provider: normalizeSegment(provider, defaultProvider),
		Model:    normalizeSegment(model, defaultModel),
	}
}

func splitProviderModel(raw string) (provider, model string, ok bool) {
	p, rest, found := strings.Cut(raw, "/")
	if !found {
		return "", "", false
	}
	p = cleanToken(p)
	rest = cleanToken(rest)
	if p == "" || rest == "" {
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
	case strings.HasPrefix(m, "claude"):
		return "anthropic"
	case strings.HasPrefix(m, "gpt-"),
		strings.HasPrefix(m, "gpt4"),
		strings.HasPrefix(m, "gpt5"),
		strings.HasPrefix(m, "o1"),
		strings.HasPrefix(m, "o3"),
		strings.HasPrefix(m, "o4"),
		strings.HasPrefix(m, "chatgpt"):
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

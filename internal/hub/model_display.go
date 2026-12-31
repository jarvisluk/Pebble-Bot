package hub

import (
	"bot-hub/internal/state"
	"context"
	"strings"
	"time"
)

const modelDisplayLookupTimeout = 2 * time.Second

var modelBrandTokens = map[string]string{
	"gpt":       "GPT",
	"oss":       "OSS",
	"glm":       "GLM",
	"deepseek":  "DeepSeek",
	"openai":    "OpenAI",
	"claude":    "Claude",
	"gemini":    "Gemini",
	"grok":      "Grok",
	"qwen":      "Qwen",
	"kimi":      "Kimi",
	"minimax":   "MiniMax",
	"llama":     "Llama",
	"mistral":   "Mistral",
	"codex":     "Codex",
	"sonnet":    "Sonnet",
	"opus":      "Opus",
	"haiku":     "Haiku",
	"flash":     "Flash",
	"pro":       "Pro",
	"ultra":     "Ultra",
	"mini":      "Mini",
	"nano":      "Nano",
	"max":       "Max",
	"o1":        "o1",
	"o3":        "o3",
	"o4":        "o4",
}

func normalizeModelThinkingLevel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "off", "none", "disabled", "false", "0":
		return "off"
	case "auto", "adaptive", "default":
		return "default"
	case "minimal", "min", "lowest":
		return "minimal"
	case "low":
		return "low"
	case "medium", "med", "moderate", "normal", "standard":
		return "medium"
	case "high":
		return "high"
	case "xhigh", "extra_high", "extrahigh", "extra", "x_high", "very_high", "veryhigh":
		return "xhigh"
	case "max", "maximum", "highest", "ultra":
		return "max"
	default:
		return ""
	}
}

func thinkingLevelEnglishLabel(level string) string {
	switch level {
	case "off":
		return "Off"
	case "minimal":
		return "Minimal"
	case "low":
		return "Low"
	case "medium":
		return "Medium"
	case "high":
		return "High"
	case "xhigh":
		return "XHigh"
	case "max":
		return "Max"
	default:
		return ""
	}
}

// SplitModelThinkingSuffix extracts a trailing thinking-level qualifier such as
// ":high", ":xhigh", or "-high" / "-xhigh" from a model ID.
func SplitModelThinkingSuffix(rawModel string) (base string, level string) {
	s := strings.TrimSpace(rawModel)
	if s == "" {
		return "", ""
	}
	if strings.HasSuffix(strings.ToLower(s), "-xhigh") && len(s) > 6 {
		b := strings.TrimSpace(s[:len(s)-6])
		if b != "" && !strings.HasSuffix(b, "/") {
			return b, "xhigh"
		}
	}
	if idx := strings.LastIndexByte(s, ':'); idx > 0 && idx < len(s)-1 {
		if norm := normalizeModelThinkingLevel(s[idx+1:]); norm != "" {
			if b := strings.TrimSpace(s[:idx]); b != "" {
				return b, norm
			}
		}
	}
	for _, sep := range []byte{'-', '_'} {
		if idx := strings.LastIndexByte(s, sep); idx > 0 && idx < len(s)-1 {
			if norm := normalizeModelThinkingLevel(s[idx+1:]); norm != "" && norm != "default" && norm != "max" {
				if b := strings.TrimSpace(s[:idx]); b != "" && !strings.HasSuffix(b, "/") {
					return b, norm
				}
			}
		}
	}
	return s, ""
}

func stripParenthesizedThinkingLabel(label string) (stripped string, level string) {
	s := strings.TrimSpace(label)
	if !strings.HasSuffix(s, ")") {
		return s, ""
	}
	openIdx := strings.LastIndexByte(s, '(')
	if openIdx <= 0 {
		return s, ""
	}
	inside := strings.TrimSpace(s[openIdx+1 : len(s)-1])
	norm := normalizeModelThinkingLevel(inside)
	if norm == "" {
		return s, ""
	}
	head := strings.TrimSpace(s[:openIdx])
	if head == "" {
		return s, ""
	}
	return head, norm
}

func stripTrailingEightDigitDate(s string) string {
	if len(s) <= 9 {
		return s
	}
	sep := s[len(s)-9]
	if sep != '-' && sep != '_' {
		return s
	}
	for i := len(s) - 8; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return s
		}
	}
	return s[:len(s)-9]
}

func isShortIntToken(s string) bool {
	if len(s) < 1 || len(s) > 2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isSizeToken(s string) bool {
	if len(s) < 2 {
		return false
	}
	last := s[len(s)-1]
	if last != 'b' && last != 'B' && last != 'k' && last != 'K' && last != 'm' && last != 'M' {
		return false
	}
	hasDigit := false
	for i := 0; i < len(s)-1; i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			hasDigit = true
		} else if c != '.' {
			return false
		}
	}
	return hasDigit
}

func isVersionPrefixToken(s string) bool {
	if len(s) < 2 {
		return false
	}
	first := s[0] | 0x20
	if first != 'v' && first != 'm' && first != 'r' && first != 'k' {
		return false
	}
	hasDigitInSeg := false
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			hasDigitInSeg = true
		} else if c == '.' {
			if !hasDigitInSeg {
				return false
			}
			hasDigitInSeg = false
		} else {
			return false
		}
	}
	return hasDigitInSeg
}

func formatSlugToken(tok string) string {
	low := strings.ToLower(tok)
	if mapped, ok := modelBrandTokens[low]; ok {
		return mapped
	}
	if isSizeToken(tok) {
		return strings.ToUpper(tok)
	}
	if isVersionPrefixToken(tok) {
		return strings.ToUpper(tok[:1]) + tok[1:]
	}
	for i := 0; i < len(tok); i++ {
		if tok[i] >= 'A' && tok[i] <= 'Z' {
			return tok
		}
	}
	if len(tok) == 0 {
		return ""
	}
	if tok[0] >= 'a' && tok[0] <= 'z' {
		return string(tok[0]-32) + tok[1:]
	}
	return tok
}

// HumanizeModelSlug converts a raw provider/model slug such as
// "magpie/auto/deepseek-v4.1-flash:high" or "claude-sonnet-4-6" into a clean,
// human-readable label matching the client formatters.
func HumanizeModelSlug(rawModel string) string {
	trimmed := strings.TrimSpace(rawModel)
	if trimmed == "" {
		return ""
	}
	base, _ := SplitModelThinkingSuffix(trimmed)
	if base == "" {
		base = trimmed
	}
	tail := base
	if slashIdx := strings.LastIndexByte(base, '/'); slashIdx > 0 && slashIdx < len(base)-1 {
		tail = strings.TrimSpace(base[slashIdx+1:])
	}
	if tail == "" {
		return ""
	}
	core := stripTrailingEightDigitDate(tail)
	ctxSuffix := ""
	if atIdx := strings.IndexByte(core, '@'); atIdx > 0 && atIdx < len(core)-1 {
		ctxSuffix = strings.TrimSpace(core[atIdx+1:])
		core = strings.TrimSpace(core[:atIdx])
	}
	rawTokens := strings.FieldsFunc(core, func(r rune) bool { return r == '-' || r == '_' })
	if len(rawTokens) == 0 {
		return tail
	}
	var b strings.Builder
	prevLow := ""
	for i := 0; i < len(rawTokens); i++ {
		tok := rawTokens[i]
		low := strings.ToLower(tok)
		if isShortIntToken(tok) && i+1 < len(rawTokens) && isShortIntToken(rawTokens[i+1]) && prevLow != "gpt" && prevLow != "glm" {
			tok = tok + "." + rawTokens[i+1]
			i++
		}
		formatted := formatSlugToken(tok)
		if b.Len() == 0 {
			b.WriteString(formatted)
		} else {
			startsDigit := len(tok) > 0 && tok[0] >= '0' && tok[0] <= '9'
			if (prevLow == "gpt" && (startsDigit || low == "oss")) ||
				(prevLow == "glm" && startsDigit) ||
				((prevLow == "o1" || prevLow == "o3" || prevLow == "o4") && (low == "mini" || low == "pro")) {
				b.WriteByte('-')
				b.WriteString(formatted)
			} else {
				b.WriteByte(' ')
				b.WriteString(formatted)
			}
		}
		prevLow = low
	}
	if ctxSuffix != "" {
		b.WriteString(" (")
		b.WriteString(strings.ToUpper(ctxSuffix))
		b.WriteByte(')')
	}
	if b.Len() == 0 {
		return tail
	}
	return b.String()
}

func (h *Hub) HarnessDisplayLabel(harnessKind string) string {
	k := strings.TrimSpace(harnessKind)
	if k == "" {
		return ""
	}
	if h != nil && h.registry != nil {
		if r, err := h.registry.Get(k); err == nil && r != nil {
			if lbl := strings.TrimSpace(r.Label()); lbl != "" {
				return lbl
			}
		}
	}
	return formatSlugToken(k)
}

func resolveModelDisplayFromMap(rawModel string, displayNames map[string]string) (label string, level string) {
	trimmed := strings.TrimSpace(rawModel)
	if trimmed == "" {
		return "", ""
	}
	base, suffixLevel := SplitModelThinkingSuffix(trimmed)
	if len(displayNames) > 0 {
		if direct := strings.TrimSpace(displayNames[trimmed]); direct != "" {
			stripped, parenLevel := stripParenthesizedThinkingLabel(direct)
			lvl := parenLevel
			if lvl == "" {
				lvl = suffixLevel
			}
			return stripped, lvl
		}
		if base != "" && base != trimmed {
			if baseName := strings.TrimSpace(displayNames[base]); baseName != "" {
				stripped, parenLevel := stripParenthesizedThinkingLabel(baseName)
				lvl := suffixLevel
				if lvl == "" {
					lvl = parenLevel
				}
				return stripped, lvl
			}
		}
	}
	return HumanizeModelSlug(trimmed), suffixLevel
}

// ResolveModelDisplayName resolves a human-friendly display name for rawModel
// using the harness's live ModelDisplayNames catalog when available and falling
// back to HumanizeModelSlug.
func (h *Hub) ResolveModelDisplayName(ctx context.Context, harnessKind, rawModel string) string {
	name, _ := h.resolveModelDisplayNameWithLevel(ctx, harnessKind, rawModel)
	return name
}

func (h *Hub) resolveModelDisplayNameWithLevel(ctx context.Context, harnessKind, rawModel string) (string, string) {
	trimmed := strings.TrimSpace(rawModel)
	if trimmed == "" {
		return "", ""
	}
	var displayNames map[string]string
	if h != nil && strings.TrimSpace(harnessKind) != "" {
		probeCtx := ctx
		if probeCtx == nil {
			probeCtx = context.Background()
		}
		probeCtx, cancel := context.WithTimeout(probeCtx, modelDisplayLookupTimeout)
		displayNames = h.ModelDisplayNames(probeCtx, harnessKind)
		cancel()
	}
	return resolveModelDisplayFromMap(trimmed, displayNames)
}

// ResolveModelFallbackInfo builds a structured state.ModelFallbackInfo with both
// raw harness/model identifiers and resolved human-friendly display names.
func (h *Hub) ResolveModelFallbackInfo(ctx context.Context, fromHarness, fromModel, toHarness, toModel, tier, routineName string) *state.ModelFallbackInfo {
	fromH, fromM := strings.TrimSpace(fromHarness), strings.TrimSpace(fromModel)
	toH, toM := strings.TrimSpace(toHarness), strings.TrimSpace(toModel)
	tier, routineName = strings.TrimSpace(tier), strings.TrimSpace(routineName)

	fromName, fromLvl := h.resolveModelDisplayNameWithLevel(ctx, fromH, fromM)
	toName, toLvl := h.resolveModelDisplayNameWithLevel(ctx, toH, toM)

	if fromName != "" && toName != "" && strings.EqualFold(fromName, toName) {
		if fromLvl != toLvl {
			if fl := thinkingLevelEnglishLabel(fromLvl); fl != "" {
				fromName += " (" + fl + ")"
			}
			if tl := thinkingLevelEnglishLabel(toLvl); tl != "" {
				toName += " (" + tl + ")"
			}
		}
		if strings.EqualFold(fromName, toName) && fromH != "" && toH != "" && !strings.EqualFold(fromH, toH) {
			fromHL := h.HarnessDisplayLabel(fromH)
			toHL := h.HarnessDisplayLabel(toH)
			if fromHL != "" && toHL != "" && !strings.EqualFold(fromHL, toHL) {
				fromName += " (" + fromHL + ")"
				toName += " (" + toHL + ")"
			}
		}
	}

	info := &state.ModelFallbackInfo{
		FromHarness:     fromH,
		FromModel:       fromM,
		FromDisplayName: fromName,
		ToHarness:       toH,
		ToModel:         toM,
		ToDisplayName:   toName,
		Tier:            tier,
		RoutineName:     routineName,
	}
	if !info.HasContent() {
		return nil
	}
	return info
}

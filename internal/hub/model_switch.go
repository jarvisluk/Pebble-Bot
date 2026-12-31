package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

func inferProviderForModelSwitch(harnessKind, model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" || m == "default" {
		return ""
	}
	if p, rest, ok := strings.Cut(m, "/"); ok && strings.TrimSpace(p) != "" && strings.TrimSpace(rest) != "" {
		return strings.TrimSpace(p)
	}
	switch {
	case m == "sonnet" || m == "opus" || m == "haiku" || strings.HasPrefix(m, "claude"):
		return "anthropic"
	case strings.HasPrefix(m, "gpt-"),
		strings.HasPrefix(m, "gpt4"),
		strings.HasPrefix(m, "gpt5"),
		strings.HasPrefix(m, "o1"),
		strings.HasPrefix(m, "o3"),
		strings.HasPrefix(m, "o4"),
		strings.HasPrefix(m, "chatgpt"):
		return "openai"
	case strings.HasPrefix(m, "gemini"):
		return "google"
	case strings.HasPrefix(m, "deepseek"):
		return "deepseek"
	case strings.HasPrefix(m, "grok"):
		return "xai"
	case strings.HasPrefix(m, "qwen"):
		return "qwen"
	case strings.HasPrefix(m, "glm"):
		return "zhipu"
	case strings.HasPrefix(m, "kimi"), strings.HasPrefix(m, "moonshot"):
		return "moonshot"
	case strings.HasPrefix(m, "minimax"):
		return "minimax"
	}
	switch strings.ToLower(strings.TrimSpace(harnessKind)) {
	case "claude":
		return "anthropic"
	case "codex":
		return "openai"
	case "dsh":
		return "deepseek"
	case "grok":
		return "xai"
	case "agy":
		return "google"
	default:
		return ""
	}
}
func hasExplicitProviderPrefix(configuredModel string) bool {
	p, rest, ok := strings.Cut(strings.TrimSpace(configuredModel), "/")
	return ok && strings.TrimSpace(p) != "" && strings.TrimSpace(rest) != ""
}
func stripModelContextSuffix(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.LastIndex(m, "["); idx > 0 && strings.HasSuffix(m, "]") {
		if inner := m[idx+1 : len(m)-1]; len(inner) >= 2 {
			if last := inner[len(inner)-1]; last == 'm' || last == 'k' {
				allDigits := true
				for i := 0; i < len(inner)-1; i++ {
					if inner[i] < '0' || inner[i] > '9' {
						allDigits = false
						break
					}
				}
				if allDigits {
					return strings.TrimSpace(m[:idx])
				}
			}
		}
	}
	return m
}
func explicitProviderFromBotEnv(harnessKind string, botEnv ...map[string]string) string {
	lookup := func(key string) string {
		for _, m := range botEnv {
			if m == nil {
				continue
			}
			if v := strings.TrimSpace(m[key]); v != "" {
				return v
			}
		}
		return ""
	}
	isTruthy := func(v string) bool {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			return true
		default:
			return false
		}
	}
	providerFromURL := func(raw, defProv, defHost string) string {
		trimmed := strings.TrimSpace(raw)
		if !strings.Contains(trimmed, "://") {
			trimmed = "https://" + trimmed
		}
		u, err := url.Parse(trimmed)
		if err != nil {
			return "custom"
		}
		host := strings.ToLower(strings.TrimSpace(u.Hostname()))
		if host == "" {
			return "custom"
		}
		if defHost != "" && (host == defHost || strings.HasSuffix(host, "."+defHost)) {
			return defProv
		}
		return host
	}
	switch strings.ToLower(strings.TrimSpace(harnessKind)) {
	case "claude":
		if isTruthy(lookup("CLAUDE_CODE_USE_BEDROCK")) {
			return "bedrock"
		}
		if isTruthy(lookup("CLAUDE_CODE_USE_VERTEX")) {
			return "vertex"
		}
		if raw := lookup("ANTHROPIC_BASE_URL"); raw != "" {
			return providerFromURL(raw, "anthropic", "anthropic.com")
		}
	case "codex":
		if raw := lookup("OPENAI_BASE_URL"); raw != "" {
			return providerFromURL(raw, "openai", "openai.com")
		}
	}
	return ""
}
func desiredProviderIsAuthoritative(harnessKind, configuredModel string, botEnv ...map[string]string) bool {
	if hasExplicitProviderPrefix(configuredModel) {
		return true
	}
	return explicitProviderFromBotEnv(harnessKind, botEnv...) != ""
}
func resolveDesiredModelTarget(harnessKind, configuredModel string, botEnv ...map[string]string) cachewindow.Target {
	t := cachewindow.NormalizeTarget(harnessKind, "", "", configuredModel)
	if !hasExplicitProviderPrefix(configuredModel) {
		if envProv := explicitProviderFromBotEnv(harnessKind, botEnv...); envProv != "" {
			t.Provider = envProv
		}
	}
	if (t.Provider == "" || t.Provider == "default") && t.Model != "" && t.Model != "default" {
		if p := inferProviderForModelSwitch(harnessKind, t.Model); p != "" {
			t.Provider = p
		}
	}
	return t
}
func resolveLastExecutedRawTarget(harnessKind, sessHarness, sessProvider, sessModel string, binding state.HarnessBinding, hasBinding bool) (cachewindow.Target, bool) {
	var lastProvider, lastModel string
	if hasBinding && (strings.TrimSpace(binding.LastModel) != "" || strings.TrimSpace(binding.LastProvider) != "") {
		lastProvider = strings.TrimSpace(binding.LastProvider)
		if lastModel = strings.TrimSpace(binding.LastModel); lastProvider == "" && strings.EqualFold(strings.TrimSpace(sessHarness), strings.TrimSpace(harnessKind)) &&
			(lastModel == "" || strings.EqualFold(lastModel, strings.TrimSpace(sessModel))) {
			lastProvider = strings.TrimSpace(sessProvider)
		}
	} else if strings.EqualFold(strings.TrimSpace(sessHarness), strings.TrimSpace(harnessKind)) || strings.TrimSpace(sessHarness) == "" {
		lastProvider = strings.TrimSpace(sessProvider)
		lastModel = strings.TrimSpace(sessModel)
	}
	if lastModel == "" && lastProvider == "" {
		return cachewindow.Target{}, false
	}
	return cachewindow.NormalizeTarget(harnessKind, lastProvider, lastModel, ""), true
}
func resolveLastExecutedTarget(harnessKind, sessHarness, sessProvider, sessModel string, binding state.HarnessBinding, hasBinding bool) (cachewindow.Target, bool) {
	t, ok := resolveLastExecutedRawTarget(harnessKind, sessHarness, sessProvider, sessModel, binding, hasBinding)
	if !ok {
		return cachewindow.Target{}, false
	}
	if (t.Provider == "" || t.Provider == "default") && t.Model != "" && t.Model != "default" {
		if p := inferProviderForModelSwitch(harnessKind, t.Model); p != "" {
			t.Provider = p
		}
	}
	return t, true
}
var modelThinkingSuffixes = map[string]bool{
	"off":        true,
	"none":       true,
	"minimal":    true,
	"low":        true,
	"medium":     true,
	"high":       true,
	"xhigh":      true,
	"extra_high": true,
	"extra":      true,
	"max":        true,
}

func stripModelThinkingSuffix(model string) (string, string) {
	s := strings.ToLower(strings.TrimSpace(model))
	if s == "" {
		return "", ""
	}
	sepIdx := max(strings.LastIndexByte(s, '-'), strings.LastIndexByte(s, ':'))
	if sepIdx <= 0 || sepIdx >= len(s)-1 {
		return s, ""
	}
	base := strings.TrimSpace(s[:sepIdx])
	if base == "" || strings.HasSuffix(base, "/") {
		return s, ""
	}
	suffix := strings.TrimSpace(s[sepIdx+1:])
	if !modelThinkingSuffixes[suffix] {
		return s, ""
	}
	return base, suffix
}
type normModelIdentityEntry struct {
	raw, norm string
}

var normModelIdentityCache [128]atomic.Pointer[normModelIdentityEntry]

func isCleanLowerASCIIHub(s string) bool {
	n := len(s)
	if n == 0 {
		return true
	}
	if s[0] <= ' ' || s[n-1] <= ' ' {
		return false
	}
	for i := 0; i < n; i++ {
		c := s[i]
		if c >= 0x80 || (c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

func fastLowerTrimHub(s string) string {
	if isCleanLowerASCIIHub(s) {
		return s
	}
	return strings.ToLower(strings.TrimSpace(s))
}

func normalizeModelIdentityName(model string) string {
	n := len(model)
	var h uint32 = 2166136261 ^ uint32(n)
	h *= 16777619
	if n > 0 {
		h ^= uint32(model[0]) | (uint32(model[n>>1]) << 8) | (uint32(model[n-1]) << 16)
		h *= 16777619
	}
	slot := h & 127
	if e := normModelIdentityCache[slot].Load(); e != nil && e.raw == model {
		return e.norm
	}
	m := stripModelContextSuffix(model)
	m, _ = stripModelThinkingSuffix(m)
	norm := stripModelContextSuffix(m)
	normModelIdentityCache[slot].Store(&normModelIdentityEntry{raw: model, norm: norm})
	return norm
}
func isGeminiModelOrGoogleProvider(provider, model string) bool {
	p := fastLowerTrimHub(provider)
	if p == "google" || p == "gemini" || p == "vertex-google" {
		return true
	}
	m := fastLowerTrimHub(model)
	if _, rest, ok := strings.Cut(m, "/"); ok {
		m = strings.TrimSpace(rest)
	}
	return strings.HasPrefix(m, "gemini")
}

func isThinkingModelOptionKey(k string) bool {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "effort", "thinking", "thought_level", "thinking_level", "thinkinglevel", "thoughtlevel", "reasoning_effort", "reasoningeffort":
		return true
	default:
		return false
	}
}

func normalizeThinkingModelOptionValue(opts map[string]string) string {
	if len(opts) == 0 {
		return ""
	}
	keys := make([]string, 0, len(opts))
	for k := range opts {
		if isThinkingModelOptionKey(k) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		if v := strings.ToLower(strings.TrimSpace(opts[k])); v != "" {
			parts = append(parts, strings.ToLower(strings.TrimSpace(k))+"="+v)
		}
	}
	return strings.Join(parts, ";")
}

func modelOptionsThinkingChangedForTarget(harnessKind, prevModel, nextModel string, prevOpts, nextOpts map[string]string, botEnv ...map[string]string) bool {
	if normalizeThinkingModelOptionValue(prevOpts) == normalizeThinkingModelOptionValue(nextOpts) {
		return false
	}
	prevTarget := resolveDesiredModelTarget(harnessKind, prevModel, botEnv...)
	nextTarget := resolveDesiredModelTarget(harnessKind, nextModel, botEnv...)
	return isGeminiModelOrGoogleProvider(prevTarget.Provider, prevTarget.Model) ||
		isGeminiModelOrGoogleProvider(nextTarget.Provider, nextTarget.Model) ||
		isGeminiModelOrGoogleProvider("", prevModel) ||
		isGeminiModelOrGoogleProvider("", nextModel)
}

func sameModelIdentity(harnessKind string, prev, next cachewindow.Target, configuredModel string, botEnv ...map[string]string) bool {
	cfgModel := fastLowerTrimHub(configuredModel)
	if cfgModel == "" || cfgModel == "default" || cfgModel == "auto" {
		return true
	}
	if prev.Model == next.Model && prev.Provider == next.Provider && prev.Model != "" && prev.Model != "default" {
		return true
	}
	if desiredProviderIsAuthoritative(harnessKind, configuredModel, botEnv...) &&
		prev.Provider != "" && prev.Provider != "default" &&
		next.Provider != "" && next.Provider != "default" &&
		prev.Provider != next.Provider {
		return false
	}
	// Gemini/Google serializes thinking_level at token 0, so thinking-suffix changes bust 100% of KV cache.
	if isGeminiModelOrGoogleProvider(prev.Provider, prev.Model) || isGeminiModelOrGoogleProvider(next.Provider, next.Model) || isGeminiModelOrGoogleProvider("", cfgModel) {
		_, prevThink := stripModelThinkingSuffix(stripModelContextSuffix(prev.Model))
		_, nextThink := stripModelThinkingSuffix(stripModelContextSuffix(next.Model))
		if prevThink != nextThink {
			return false
		}
	}
	pm := normalizeModelIdentityName(prev.Model)
	nm := normalizeModelIdentityName(next.Model)
	if pm == "" || pm == "default" || nm == "" || nm == "default" || nm == "auto" {
		return pm == nm
	}
	if pm == nm {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(harnessKind), "claude") || next.Provider == "anthropic" {
		switch nm {
		case "sonnet", "opus", "haiku":
			if strings.HasPrefix(pm, "claude-"+nm+"-") {
				return true
			}
		}
	}
	if strings.HasPrefix(pm, nm+"-") {
		return true
	}
	return false
}
func sameConfiguredModelIdentity(harnessKind, prevModel, nextModel string, botEnv ...map[string]string) bool {
	pmRaw := strings.ToLower(strings.TrimSpace(prevModel))
	nmRaw := strings.ToLower(strings.TrimSpace(nextModel))
	if pmRaw == nmRaw {
		return true
	}
	if pmRaw == "" || pmRaw == "default" || pmRaw == "auto" || nmRaw == "" || nmRaw == "default" || nmRaw == "auto" {
		return false
	}
	prevTarget := resolveDesiredModelTarget(harnessKind, prevModel, botEnv...)
	nextTarget := resolveDesiredModelTarget(harnessKind, nextModel, botEnv...)
	if prevTarget.Provider != "" && prevTarget.Provider != "default" &&
		nextTarget.Provider != "" && nextTarget.Provider != "default" &&
		prevTarget.Provider != nextTarget.Provider {
		return false
	}
	return sameModelIdentity(harnessKind, prevTarget, nextTarget, nextModel, botEnv...)
}

// inferModelFamily returns the canonical model/thinking-signature family for a model ID
// (e.g. "claude", "openai", "gemini"), or "" if the family is unknown.
func inferModelFamily(model string) string {
	m := normalizeModelIdentityName(model)
	if m == "" || m == "default" || m == "auto" {
		return ""
	}
	if _, rest, ok := strings.Cut(m, "/"); ok && strings.TrimSpace(rest) != "" {
		m = strings.TrimSpace(rest)
	}
	switch {
	case m == "sonnet" || m == "opus" || m == "haiku" || m == "fable" || m == "mythos" || strings.HasPrefix(m, "claude"):
		return "claude"
	case strings.HasPrefix(m, "gpt-"),
		strings.HasPrefix(m, "gpt4"),
		strings.HasPrefix(m, "gpt5"),
		strings.HasPrefix(m, "o1"),
		strings.HasPrefix(m, "o3"),
		strings.HasPrefix(m, "o4"),
		strings.HasPrefix(m, "chatgpt"),
		strings.HasPrefix(m, "codex"):
		return "openai"
	case strings.HasPrefix(m, "gemini"):
		return "gemini"
	case strings.HasPrefix(m, "deepseek"):
		return "deepseek"
	case strings.HasPrefix(m, "grok"):
		return "grok"
	case strings.HasPrefix(m, "qwen"):
		return "qwen"
	case strings.HasPrefix(m, "glm"):
		return "glm"
	case strings.HasPrefix(m, "kimi"), strings.HasPrefix(m, "moonshot"):
		return "moonshot"
	case strings.HasPrefix(m, "minimax"):
		return "minimax"
	case strings.HasPrefix(m, "llama"):
		return "llama"
	case strings.HasPrefix(m, "mistral"), strings.HasPrefix(m, "codestral"):
		return "mistral"
	default:
		return ""
	}
}

func modelFamilyChanged(prevModel, nextModel string) bool {
	pf := inferModelFamily(prevModel)
	nf := inferModelFamily(nextModel)
	return pf != "" && nf != "" && pf != nf
}

type modelSwitchDecision struct {
	ModelChanged,
	ProviderChanged,
	FamilyChanged,
	ForceFreshRuntime bool
	NextTarget cachewindow.Target
}

func evaluateModelSwitch(
	harnessKind string,
	prevTarget cachewindow.Target,
	hasPrev bool,
	configuredModel string,
	prevContextTokens int,
	sc *config.SessionContextConfig,
	botEnv ...map[string]string,
) modelSwitchDecision {
	nextTarget := resolveDesiredModelTarget(harnessKind, configuredModel, botEnv...)
	if !hasPrev {
		return modelSwitchDecision{NextTarget: nextTarget}
	}
	if sameModelIdentity(harnessKind, prevTarget, nextTarget, configuredModel, botEnv...) {
		return modelSwitchDecision{NextTarget: nextTarget}
	}
	providerChanged := prevTarget.Provider != "" && prevTarget.Provider != "default" &&
		nextTarget.Provider != "" && nextTarget.Provider != "default" &&
		prevTarget.Provider != nextTarget.Provider
	// Cross-model-family switches (even behind a shared relay/proxy provider or with small context)
	// must start a fresh runtime so foreign-signed thinking blocks never trigger HTTP 400 errors.
	familyChanged := modelFamilyChanged(prevTarget.Model, nextTarget.Model)
	minRotate := config.DefaultSessionMinRotateTokens
	if sc != nil {
		minRotate = sc.EffectiveMinRotateTokens()
	}
	forceFresh := providerChanged ||
		familyChanged ||
		(prevContextTokens > 0 && minRotate > 0 && prevContextTokens >= minRotate) ||
		exceedsResumeContextSafetyForModel(sc, nextTarget.Model, prevContextTokens, 0)
	return modelSwitchDecision{
		ModelChanged:      true,
		ProviderChanged:   providerChanged,
		FamilyChanged:     familyChanged,
		ForceFreshRuntime: forceFresh,
		NextTarget:        nextTarget,
	}
}
func exceedsResumeContextSafety(sc *config.SessionContextConfig, contextTokens, reportedWindow int) bool {
	return exceedsResumeContextSafetyForModel(sc, "", contextTokens, reportedWindow)
}
func exceedsResumeContextSafetyForModel(sc *config.SessionContextConfig, model string, contextTokens, reportedWindow int) bool {
	if contextTokens <= 0 {
		return false
	}
	window := effectiveContextWindowTokensForModel(sc, model, reportedWindow)
	if window <= 0 {
		return false
	}
	pct := config.DefaultSessionAutoCompactThreshold
	if sc != nil {
		pct = sc.EffectiveAutoCompactThresholdPct()
	}
	thresh := effectiveAutoCompactThresholdTokens(window, pct, model)
	return thresh > 0 && contextTokens >= thresh
}

type handoffWindowOpts struct {
	Header,
	SessionID string
	AnchorFirst *state.ChatMessage
	Messages    []state.ChatMessage
	TotalBefore,
	MaxChars int
	Loc             *time.Location
	AnnotateMessage func(state.ChatMessage) string
}

const (
	handoffMaxOmittedIDs       = 20
	handoffMaxPointerReserve   = 1800
	handoffMinPointerReserve   = 240
	handoffPointerBudgetRatio  = 6
	handoffCatalogMaxEntries   = 12
	handoffCatalogEntryMaxRune = 110
)

func isHandoffUserRole(role string) bool {
	return role == "user" || role == "bot_in"
}
func isHandoffAssistantRole(role string) bool {
	return role == "assistant" || role == "agent_reply" || role == "bot_out"
}
func selectAndFormatHandoffWindow(opts handoffWindowOpts) (string, int) {
	candidates := make([]state.ChatMessage, 0, len(opts.Messages)+1)
	seenIDs := make(map[string]struct{}, len(opts.Messages)+1)
	if opts.AnchorFirst != nil && strings.TrimSpace(opts.AnchorFirst.Text) != "" {
		if candidates = append(candidates, *opts.AnchorFirst); opts.AnchorFirst.ID != "" {
			seenIDs[opts.AnchorFirst.ID] = struct{}{}
		}
	}
	for _, m := range opts.Messages {
		if m.ID != "" {
			if _, dup := seenIDs[m.ID]; dup {
				continue
			}
			seenIDs[m.ID] = struct{}{}
		}
		candidates = append(candidates, m)
	}
	if len(candidates) == 0 {
		return "", 0
	}
	maxChars := opts.MaxChars
	if maxChars <= 0 {
		maxChars = config.DefaultSessionSeedMaxChars
	}
	header := opts.Header
	if header == "" {
		header = "[Recent conversation window]"
	}
	headerLen := utf8.RuneCountInString(header)
	budget := maxChars - headerLen - 1
	if budget <= 0 {
		return "", 0
	}
	lines := make([]string, len(candidates))
	lens := make([]int, len(candidates))
	totalChars := 0
	for i, m := range candidates {
		if opts.AnnotateMessage != nil {
			lines[i] = formatSeedMessageLineWithNoteInLocation(m, opts.Loc, opts.AnnotateMessage(m))
		} else {
			lines[i] = formatSeedMessageLineInLocation(m, opts.Loc)
		}
		lens[i] = utf8.RuneCountInString(lines[i])
		totalChars += lens[i]
		if i > 0 {
			totalChars++
		}
	}
	hasExtraOlder := opts.TotalBefore > len(candidates)
	selected := make([]bool, len(candidates))
	selectedCount := 0
	if totalChars <= budget && !hasExtraOlder {
		for i := range selected {
			selected[i] = true
		}
		selectedCount = len(candidates)
	} else {
		pointerReserve := 0
		if totalChars > budget || hasExtraOlder {
			if pointerReserve = budget / handoffPointerBudgetRatio; pointerReserve > handoffMaxPointerReserve {
				pointerReserve = handoffMaxPointerReserve
			}
			if pointerReserve < handoffMinPointerReserve {
				if budget >= handoffMinPointerReserve*3 {
					pointerReserve = handoffMinPointerReserve
				} else if budget >= 360 {
					pointerReserve = budget / 3
				} else {
					pointerReserve = 0
				}
			}
		}
		msgBudget := budget - pointerReserve
		if msgBudget <= 0 {
			msgBudget = budget
			pointerReserve = 0
		}
		used := 0
		trySelect := func(idx int) bool {
			if idx < 0 || idx >= len(candidates) || selected[idx] {
				return false
			}
			need := lens[idx]
			if selectedCount > 0 {
				need++
			}
			if used+need > msgBudget {
				return false
			}
			selected[idx] = true
			selectedCount++
			used += need
			return true
		}
		latestAssistIdx := -1
		latestUserIdx := -1
		earliestUserIdx := -1
		for i, m := range candidates {
			if isHandoffUserRole(m.Role) {
				if earliestUserIdx == -1 {
					earliestUserIdx = i
				}
				latestUserIdx = i
			}
			if isHandoffAssistantRole(m.Role) {
				latestAssistIdx = i
			}
		}
		trySelect(latestAssistIdx)
		trySelect(latestUserIdx)
		trySelect(earliestUserIdx)
		for i := len(candidates) - 1; i >= 0; i-- {
			if selected[i] {
				continue
			}
			if !trySelect(i) {
				break
			}
		}
		if selectedCount == 0 {
			lastIdx := len(candidates) - 1
			outLines := []string{header, truncateRunes(lines[lastIdx], budget)}
			return strings.Join(outLines, "\n"), 1
		}
	}
	outLines := make([]string, 0, selectedCount+2)
	outLines = append(outLines, header)
	selectedChars := headerLen
	var omittedIDs []string
	var omittedMsgs []state.ChatMessage
	omittedInWindow := 0
	for i, m := range candidates {
		if selected[i] {
			outLines = append(outLines, lines[i])
			selectedChars += 1 + lens[i]
			continue
		}
		omittedInWindow++
		if omittedMsgs = append(omittedMsgs, m); m.ID != "" {
			omittedIDs = append(omittedIDs, m.ID)
		}
	}
	totalOmitted := omittedInWindow
	if opts.TotalBefore > len(candidates) {
		totalOmitted += opts.TotalBefore - len(candidates)
	}
	if totalOmitted > 0 {
		if remain := maxChars - selectedChars - 1; remain > 40 {
			pointer := formatOmittedHandoffCatalogInLocation(opts.SessionID, totalOmitted, omittedMsgs, omittedIDs, remain, opts.Loc)
			if utf8.RuneCountInString(pointer) > remain {
				pointer = truncateRunes(pointer, remain)
			}
			outLines = append(outLines, pointer)
		}
	}
	return strings.Join(outLines, "\n"), selectedCount
}
func formatOmittedHandoffCatalog(sessionID string, totalOmitted int, omittedMsgs []state.ChatMessage, omittedIDs []string, maxRunes int) string {
	return formatOmittedHandoffCatalogInLocation(sessionID, totalOmitted, omittedMsgs, omittedIDs, maxRunes, time.Local)
}
func formatOmittedHandoffCatalogInLocation(sessionID string, totalOmitted int, omittedMsgs []state.ChatMessage, omittedIDs []string, maxRunes int, loc *time.Location) string {
	base := formatOmittedHandoffPointer(sessionID, totalOmitted, omittedIDs)
	if len(omittedMsgs) == 0 || maxRunes < 320 {
		return base
	}
	var entries []string
	for i := len(omittedMsgs) - 1; i >= 0 && len(entries) < handoffCatalogMaxEntries; i-- {
		m := omittedMsgs[i]
		txt := strings.TrimSpace(m.Text)
		if txt == "" && len(m.Tools) == 0 {
			continue
		}
		role := "Assistant"
		if isHandoffUserRole(m.Role) {
			role = "User"
		}
		var tsBuf [32]byte
		var tsBytes []byte
		if parsed, ok := parseTimestamp(m.CreatedAt); ok {
			l := loc
			if l == nil {
				l = time.Local
			}
			tsBytes = parsed.In(l).AppendFormat(tsBuf[:0], "01-02 15:04 MST")
		}
		summary := firstLineSummary(txt, handoffCatalogEntryMaxRune)
		toolSummary := formatCompactToolSummary(m.Tools)
		n := 4 + len(role) + len(summary)
		if len(tsBytes) > 0 {
			n += 3 + len(tsBytes)
		}
		if toolSummary != "" {
			n += 10 + len(toolSummary)
		}
		if m.ID != "" {
			n += 5 + len(m.ID)
		}
		var lb strings.Builder
		lb.Grow(n)
		lb.WriteString("- ")
		if len(tsBytes) > 0 {
			lb.WriteByte('[')
			lb.Write(tsBytes)
			lb.WriteString("] ")
		}
		lb.WriteString(role)
		lb.WriteString(": ")
		lb.WriteString(summary)
		if toolSummary != "" {
			lb.WriteString(" | tools: ")
			lb.WriteString(toolSummary)
		}
		if m.ID != "" {
			lb.WriteString(" (id=")
			lb.WriteString(m.ID)
			lb.WriteByte(')')
		}
		entries = append(entries, lb.String())
	}
	if len(entries) == 0 {
		return base
	}
	for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
		entries[i], entries[j] = entries[j], entries[i]
	}
	recallHint := "recall_session or search_history"
	if sid := strings.TrimSpace(sessionID); sid != "" {
		recallHint = fmt.Sprintf(`recall_session(sessionId=%q) or recall_session(messageId="...") or search_history`, sid)
	}
	header := fmt.Sprintf("[Earlier context omitted: %d message(s). Catalog of omitted turns — use %s to inspect full details; do not assume or replay omitted tool calls:]", totalOmitted, recallHint)
	var out []string
	out = append(out, header)
	used := utf8.RuneCountInString(header)
	for _, entry := range entries {
		need := utf8.RuneCountInString(entry) + 1
		if used+need > maxRunes {
			break
		}
		out = append(out, entry)
		used += need
	}
	if len(out) == 1 {
		return base
	}
	return strings.Join(out, "\n")
}
func formatOmittedHandoffPointer(sessionID string, totalOmitted int, omittedIDs []string) string {
	var idPart string
	if len(omittedIDs) > 0 {
		if len(omittedIDs) > handoffMaxOmittedIDs {
			omittedIDs = omittedIDs[len(omittedIDs)-handoffMaxOmittedIDs:]
		}
		idPart = " (recent omitted IDs: " + strings.Join(omittedIDs, ", ") + ")"
	}
	recallHint := "recall_session or search_history"
	if sid := strings.TrimSpace(sessionID); sid != "" {
		recallHint = fmt.Sprintf(`recall_session(sessionId=%q) or search_history`, sid)
	}
	return fmt.Sprintf("[Earlier context omitted: %d message(s) not shown inline%s. Use %s to inspect omitted turns; do not assume or replay omitted tool calls.]", totalOmitted, idPart, recallHint)
}

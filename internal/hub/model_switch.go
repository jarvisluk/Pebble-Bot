package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"cmp"
	"fmt"
	"strings"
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
	case strings.HasPrefix(m, "gpt-"), strings.HasPrefix(m, "gpt4"), strings.HasPrefix(m, "gpt5"), strings.HasPrefix(m, "o1"), strings.HasPrefix(m, "o3"), strings.HasPrefix(m, "o4"), strings.HasPrefix(m, "chatgpt"):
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
func resolveDesiredModelTarget(harnessKind, configuredModel string) cachewindow.Target {
	t := cachewindow.NormalizeTarget(harnessKind, "", "", configuredModel)
	if (t.Provider == "" || t.Provider == "default") && t.Model != "" && t.Model != "default" {
		if p := inferProviderForModelSwitch(harnessKind, t.Model); p != "" {
			t.Provider = p
		}
	}
	return t
}
func resolveLastExecutedTarget(harnessKind, sessHarness, sessProvider, sessModel string, binding state.HarnessBinding, hasBinding bool) (cachewindow.Target, bool) {
	var lastProvider, lastModel string
	if hasBinding && (strings.TrimSpace(binding.LastModel) != "" || strings.TrimSpace(binding.LastProvider) != "") {
		lastProvider, lastModel = strings.TrimSpace(binding.LastProvider), strings.TrimSpace(binding.LastModel)
		zzSet(lastProvider == "" && strings.EqualFold(strings.TrimSpace(sessHarness), strings.TrimSpace(harnessKind)) && (lastModel == "" || strings.EqualFold(lastModel, strings.TrimSpace(sessModel))), &lastProvider, strings.TrimSpace(sessProvider))
	} else if strings.EqualFold(strings.TrimSpace(sessHarness), strings.TrimSpace(harnessKind)) || strings.TrimSpace(sessHarness) == "" {
		lastProvider, lastModel = strings.TrimSpace(sessProvider), strings.TrimSpace(sessModel)
	}
	if lastModel == "" && lastProvider == "" {
		return cachewindow.Target{}, false
	}
	t := cachewindow.NormalizeTarget(harnessKind, lastProvider, lastModel, "")
	if (t.Provider == "" || t.Provider == "default") && t.Model != "" && t.Model != "default" {
		if p := inferProviderForModelSwitch(harnessKind, t.Model); p != "" {
			t.Provider = p
		}
	}
	return t, true
}
func sameModelIdentity(harnessKind string, prev, next cachewindow.Target, configuredModel string) bool {
	if cfgModel := strings.ToLower(strings.TrimSpace(configuredModel)); cfgModel == "" || cfgModel == "default" {
		return true
	}
	if prev.Provider != "" && prev.Provider != "default" && next.Provider != "" && next.Provider != "default" && prev.Provider != next.Provider {
		return false
	}
	pm, nm := strings.ToLower(strings.TrimSpace(prev.Model)), strings.ToLower(strings.TrimSpace(next.Model))
	if pm == "" || pm == "default" || nm == "" || nm == "default" {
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
	return zzPick(strings.HasPrefix(pm, nm+"-"), true, false)
}

type modelSwitchDecision struct {
	ModelChanged, ProviderChanged, ForceFreshRuntime bool
	NextTarget                                       cachewindow.Target
}

func evaluateModelSwitch(harnessKind string, prevTarget cachewindow.Target, hasPrev bool, configuredModel string, prevContextTokens int, sc *config.SessionContextConfig) modelSwitchDecision {
	nextTarget := resolveDesiredModelTarget(harnessKind, configuredModel)
	if !hasPrev || sameModelIdentity(harnessKind, prevTarget, nextTarget, configuredModel) {
		return modelSwitchDecision{NextTarget: nextTarget}
	}
	providerChanged, minRotate := prevTarget.Provider != "" && prevTarget.Provider != "default" && nextTarget.Provider != "" && nextTarget.Provider != "default" && prevTarget.Provider != nextTarget.Provider, config.DefaultSessionMinRotateTokens
	if sc != nil {
		minRotate = sc.EffectiveMinRotateTokens()
	}
	forceFresh := providerChanged || (prevContextTokens > 0 && minRotate > 0 && prevContextTokens >= minRotate) || exceedsResumeContextSafety(sc, prevContextTokens, 0)
	return modelSwitchDecision{ModelChanged: true, ProviderChanged: providerChanged, ForceFreshRuntime: forceFresh, NextTarget: nextTarget}
}
func exceedsResumeContextSafety(sc *config.SessionContextConfig, contextTokens, reportedWindow int) bool {
	if contextTokens <= 0 {
		return false
	}
	window := effectiveContextWindowTokens(sc, reportedWindow)
	if window <= 0 {
		return false
	}
	pct := config.DefaultSessionAutoCompactThreshold
	if sc != nil {
		pct = sc.EffectiveAutoCompactThresholdPct()
	}
	return contextTokens >= window*pct/100
}

type handoffWindowOpts struct {
	Header, SessionID     string
	AnchorFirst           *state.ChatMessage
	Messages              []state.ChatMessage
	TotalBefore, MaxChars int
}

const handoffMaxOmittedIDs, handoffMaxPointerReserve, handoffMinPointerReserve, handoffPointerBudgetRatio, handoffCatalogMaxEntries, handoffCatalogEntryMaxRune = 20, 1800, 240, 6, 12, 110

func isHandoffUserRole(role string) bool { return role == "user" || role == "bot_in" }
func isHandoffAssistantRole(role string) bool {
	return role == "assistant" || role == "agent_reply" || role == "bot_out"
}
func selectAndFormatHandoffWindow(opts handoffWindowOpts) (string, int) {
	candidates, seenIDs := make([]state.ChatMessage, 0, len(opts.Messages)+1), make(map[string]struct{}, len(opts.Messages)+1)
	if opts.AnchorFirst != nil && strings.TrimSpace(opts.AnchorFirst.Text) != "" {
		candidates = append(candidates, *opts.AnchorFirst)
		if opts.AnchorFirst.ID != "" {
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
	zzSet(maxChars <= 0, &maxChars, config.DefaultSessionSeedMaxChars)
	header := opts.Header
	header = cmp.Or(header, "[Recent conversation window]")
	budget := maxChars - utf8.RuneCountInString(header) - 1
	if budget <= 0 {
		return "", 0
	}
	lines, lens, totalChars := make([]string, len(candidates)), make([]int, len(candidates)), 0
	for i, m := range candidates {
		lines[i] = formatSeedMessageLine(m)
		lens[i] = utf8.RuneCountInString(lines[i])
		totalChars += lens[i]
		if i > 0 {
			totalChars++
		}
	}
	hasExtraOlder, selected, selectedCount := opts.TotalBefore > len(candidates), make([]bool, len(candidates)), 0
	if totalChars <= budget && !hasExtraOlder {
		for i := range selected {
			selected[i] = true
		}
		selectedCount = len(candidates)
	} else {
		pointerReserve := 0
		if totalChars > budget || hasExtraOlder {
			pointerReserve = budget / handoffPointerBudgetRatio
			pointerReserve = min(pointerReserve, handoffMaxPointerReserve)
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
			msgBudget, pointerReserve = budget, 0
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
		latestAssistIdx, latestUserIdx, earliestUserIdx := -1, -1, -1
		for i, m := range candidates {
			if isHandoffUserRole(m.Role) {
				zzSet(earliestUserIdx == -1, &earliestUserIdx, i)
				latestUserIdx = i
			}
			zzSet(isHandoffAssistantRole(m.Role), &latestAssistIdx, i)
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
	var omittedIDs []string
	var omittedMsgs []state.ChatMessage
	omittedInWindow := 0
	for i, m := range candidates {
		if selected[i] {
			outLines = append(outLines, lines[i])
			continue
		}
		omittedInWindow++
		omittedMsgs = append(omittedMsgs, m)
		if m.ID != "" {
			omittedIDs = append(omittedIDs, m.ID)
		}
	}
	totalOmitted := omittedInWindow
	if opts.TotalBefore > len(candidates) {
		totalOmitted += opts.TotalBefore - len(candidates)
	}
	if totalOmitted > 0 {
		currentLen := utf8.RuneCountInString(strings.Join(outLines, "\n"))
		remain := maxChars - currentLen - 1
		if remain > 40 {
			pointer := formatOmittedHandoffCatalog(opts.SessionID, totalOmitted, omittedMsgs, omittedIDs, remain)
			if utf8.RuneCountInString(pointer) > remain {
				pointer = truncateRunes(pointer, remain)
			}
			outLines = append(outLines, pointer)
		}
	}
	return strings.Join(outLines, "\n"), selectedCount
}
func formatOmittedHandoffCatalog(sessionID string, totalOmitted int, omittedMsgs []state.ChatMessage, omittedIDs []string, maxRunes int) string {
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
		role, ts := zzPick(isHandoffUserRole(m.Role), "User", "Assistant"), ""
		if parsed, ok := parseTimestamp(m.CreatedAt); ok {
			ts = "[" + parsed.In(time.Local).Format("01-02 15:04") + "] "
		}
		summary, toolPart := firstLineSummary(txt, handoffCatalogEntryMaxRune), ""
		zzSet(len(m.Tools) > 0, &toolPart, " | tools: "+strings.Join(m.Tools, ", "))
		idPart := ""
		zzSet(m.ID != "", &idPart, " (id="+m.ID+")")
		line := fmt.Sprintf("- %s%s: %s%s%s", ts, role, summary, toolPart, idPart)
		entries = append(entries, line)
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

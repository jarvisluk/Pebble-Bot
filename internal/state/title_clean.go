package state

import (
	"strings"
)

const maxPrefixStripPasses = 16

func hasFoldPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func isWrapperSeparator(b byte) bool {
	return b == ':' || b == '-' || b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func skipLeadingBulletBlock(s string) string {
	rest := strings.TrimLeft(s, " \t\r\n")
	for {
		line, after, hasNL := strings.Cut(rest, "\n")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if !hasNL {
				return ""
			}
			return strings.TrimLeft(after, " \t\r\n")
		}
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			if !hasNL {
				return ""
			}
			rest = after
			continue
		}
		return rest
	}
}

func skipReplyQuoteBlock(s string) string {
	rest := strings.TrimLeft(s, " \t\r\n")
	line, after, hasNL := strings.Cut(rest, "\n")
	trimmed := strings.TrimSpace(line)
	if strings.EqualFold(trimmed, "Referenced message:") || strings.EqualFold(trimmed, "Quoted selection:") {
		if !hasNL {
			return ""
		}
		rest = after
	}
	for {
		l, next, nl := strings.Cut(rest, "\n")
		t := strings.TrimSpace(l)
		if t == "" {
			if !nl {
				return ""
			}
			return strings.TrimLeft(next, " \t\r\n")
		}
		if strings.HasPrefix(t, ">") || strings.HasPrefix(t, "... (truncated;") {
			if !nl {
				return ""
			}
			rest = next
			continue
		}
		return rest
	}
}

func extractColonHeaderLabel(headerContent, prefix string) string {
	rest := strings.TrimSpace(headerContent[len(prefix):])
	if idx := strings.Index(rest, " (id="); idx > 0 {
		rest = strings.TrimSpace(rest[:idx])
	}
	return rest
}

func stripOneLeadingSystemBlock(s string) (rest string, fallbackLabel string, stripped bool) {
	trimmed := strings.TrimLeft(s, " \t\r\n")
	if trimmed == "" {
		return "", "", false
	}

	// 1. Multi-line [Pebble Platform Instructions]...[/Pebble Platform Instructions]
	if hasFoldPrefix(trimmed, "[Pebble Platform Instructions]") {
		const endTag = "[/Pebble Platform Instructions]"
		if idx := strings.Index(strings.ToLower(trimmed), strings.ToLower(endTag)); idx >= 0 {
			return strings.TrimLeft(trimmed[idx+len(endTag):], " \t\r\n"), "", true
		}
		// Malformed/unterminated opening tag: strip just the header line.
		if _, after, hasNL := strings.Cut(trimmed, "\n"); hasNL {
			return strings.TrimLeft(after, " \t\r\n"), "", true
		}
		return "", "", true
	}

	// 2. Multi-line [Re-dispatched from previous task ...]
	if hasFoldPrefix(trimmed, "[Re-dispatched from previous task ") {
		if end := strings.IndexByte(trimmed, ']'); end >= 0 {
			return strings.TrimLeft(trimmed[end+1:], " \t\r\n"), "", true
		}
	}

	// 3. Single-line bracketed system headers.
	if trimmed[0] == '[' {
		if end := strings.IndexByte(trimmed, ']'); end > 0 && !strings.ContainsRune(trimmed[:end], '\n') {
			headerLine := trimmed[:end+1]
			inner := strings.TrimSpace(trimmed[1:end])
			afterHeader := strings.TrimLeft(trimmed[end+1:], " \t\r\n")
			switch {
			case hasFoldPrefix(inner, "Message from bot:") ||
				hasFoldPrefix(inner, "Message from ") ||
				hasFoldPrefix(inner, "User-facing handoff from bot:") ||
				hasFoldPrefix(inner, "Async reply from bot:") ||
				hasFoldPrefix(inner, "Reply from bot:"):
				return afterHeader, "", true

			case hasFoldPrefix(inner, "Scheduled Routine:"):
				lbl := extractColonHeaderLabel(inner, "Scheduled Routine:")
				body := afterHeader
				if hasFoldPrefix(body, "You are running inside an isolated, ephemeral routine turn") {
					if _, next, hasNL := strings.Cut(body, "\n"); hasNL {
						body = skipLeadingBulletBlock(next)
					} else {
						body = ""
					}
				}
				return body, lbl, true

			case hasFoldPrefix(inner, "Routine notification:"):
				return afterHeader, extractColonHeaderLabel(inner, "Routine notification:"), true

			case hasFoldPrefix(inner, "Routine Failure "):
				if idx := strings.IndexByte(inner, ':'); idx >= 0 {
					return afterHeader, strings.TrimSpace(inner[idx+1:]), true
				}
				return afterHeader, "", true

			case hasFoldPrefix(inner, "Task completed:") ||
				hasFoldPrefix(inner, "Task failed:") ||
				hasFoldPrefix(inner, "Task cancelled:"):
				lbl, prefix, ok := parseBracketTaskHeader(headerLine)
				if ok {
					return afterHeader, prefix + lbl, true
				}
				return afterHeader, "", true

			case hasFoldPrefix(inner, "Coalesced task completions") ||
				hasFoldPrefix(inner, "Coalesced follow-up messages") ||
				hasFoldPrefix(inner, "Deferred wakeup") ||
				hasFoldPrefix(inner, "System Note:") ||
				hasFoldPrefix(inner, "Interactive Card Confirmed") ||
				hasFoldPrefix(inner, "Interactive Card Dismissed") ||
				hasFoldPrefix(inner, "Webhook Event") ||
				hasFoldPrefix(inner, "Webhook Payload") ||
				hasFoldPrefix(inner, "Watch Probe Output") ||
				hasFoldPrefix(inner, "Watch Probe Error") ||
				hasFoldPrefix(inner, "Focused Project:") ||
				hasFoldPrefix(inner, "Focused Project cleared") ||
				hasFoldPrefix(inner, "Earlier context omitted:") ||
				hasFoldPrefix(inner, "Recent conversation window") ||
				hasFoldPrefix(inner, "Delta conversation") ||
				hasFoldPrefix(inner, "Coordinator action:") ||
				hasFoldPrefix(inner, "Coordinator note:") ||
				hasFoldPrefix(inner, "Coordinator Reminder:") ||
				hasFoldPrefix(inner, "Cross-bot routing note:") ||
				hasFoldPrefix(inner, "User-facing handoff note:"):
				return afterHeader, "", true

			case hasFoldPrefix(inner, "Ripple Board Updates:"):
				return afterHeader, extractColonHeaderLabel(inner, "Ripple Board Updates:"), true

			case hasFoldPrefix(inner, "Ripple Coordinator Mode Active"):
				lbl := ""
				if _, afterDash, ok := strings.Cut(inner, "—"); ok {
					lbl = strings.TrimSpace(afterDash)
					if idx := strings.Index(lbl, " (id="); idx > 0 {
						lbl = strings.TrimSpace(lbl[:idx])
					}
				}
				return afterHeader, lbl, true

			case hasFoldPrefix(inner, "Ripple ") && strings.Contains(strings.ToLower(inner), "board update #"):
				return afterHeader, "", true

			case hasFoldPrefix(inner, "Replying to earlier "):
				return skipReplyQuoteBlock(afterHeader), "", true

			case hasFoldPrefix(inner, "Workspace modified files") ||
				hasFoldPrefix(inner, "Workspace files modified"):
				return skipLeadingBulletBlock(afterHeader), "", true
			}
		}
	}

	// 4. Unbracketed cross-bot prefixes that models or callers may echo into titles/prompts.
	for _, p := range []string{"message from bot:", "user-facing handoff from bot:", "async reply from bot:", "reply from bot:"} {
		if hasFoldPrefix(trimmed, p) {
			after := trimmed[len(p):]
			// Consume the bot ID token (alphanumeric, '-', '_', '.')
			i := 0
			for i < len(after) {
				c := after[i]
				if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
					i++
					continue
				}
				break
			}
			tail := after[i:]
			if tail == "" || isWrapperSeparator(tail[0]) || strings.HasPrefix(tail, "—") || strings.HasPrefix(tail, "·") {
				tail = strings.TrimLeft(tail, " \t\r\n:-")
				tail = strings.TrimPrefix(tail, "—")
				tail = strings.TrimPrefix(tail, "·")
				return strings.TrimLeft(tail, " \t\r\n"), "", true
			}
		}
	}
	if hasFoldPrefix(trimmed, "message from bot") {
		tail := trimmed[len("message from bot"):]
		trimmedTail := strings.TrimLeft(tail, " \t")
		if trimmedTail == "" || trimmedTail[0] == ':' || trimmedTail[0] == '-' || trimmedTail[0] == '\n' || trimmedTail[0] == '\r' || strings.HasPrefix(trimmedTail, "—") || strings.HasPrefix(trimmedTail, "·") {
			trimmedTail = strings.TrimLeft(trimmedTail, " \t\r\n:-")
			trimmedTail = strings.TrimPrefix(trimmedTail, "—")
			trimmedTail = strings.TrimPrefix(trimmedTail, "·")
			return strings.TrimLeft(trimmedTail, " \t\r\n"), "", true
		}
	}

	return trimmed, "", false
}

var trailingSystemNotePrefixes = []string{
	"[Coordinator action:",
	"[Coordinator note:",
	"[Coordinator Reminder:",
	"[Cross-bot routing note:",
	"[User-facing handoff note:",
}

func stripTrailingSystemNotes(s string) string {
	cur := strings.TrimSpace(s)
	for pass := 0; pass < 4 && cur != ""; pass++ {
		changed := false
		for _, prefix := range trailingSystemNotePrefixes {
			// Match either standalone or preceded by a blank line / newline.
			lowerCur := strings.ToLower(cur)
			lowerPrefix := strings.ToLower(prefix)
			idx := strings.LastIndex(lowerCur, lowerPrefix)
			if idx < 0 {
				continue
			}
			// Must be at start of string or right after a newline, and end with ']'.
			if idx > 0 && cur[idx-1] != '\n' {
				continue
			}
			if !strings.HasSuffix(cur, "]") {
				continue
			}
			cur = strings.TrimSpace(cur[:idx])
			changed = true
			break
		}
		if !changed {
			break
		}
	}
	return cur
}

// StripSystemPromptPrefixes removes leading Pebble system wrapper headers/blocks
// (cross-bot handoff wrappers, routine/task/ripple/wakeup envelopes, platform
// instruction blocks, reply-to quote headers) and trailing coordinator/routing
// footer notes. It returns the cleaned user-facing body alongside an optional
// fallback label extracted from a stripped header (e.g. routine or task name).
func StripSystemPromptPrefixes(raw string) (cleaned string, fallbackLabel string) {
	cur := strings.TrimSpace(raw)
	if cur == "" {
		return "", ""
	}
	for i := 0; i < maxPrefixStripPasses; i++ {
		next, lbl, stripped := stripOneLeadingSystemBlock(cur)
		if !stripped {
			break
		}
		if fallbackLabel == "" && strings.TrimSpace(lbl) != "" {
			fallbackLabel = strings.TrimSpace(lbl)
		}
		cur = next
		if cur == "" {
			break
		}
	}
	cur = stripTrailingSystemNotes(cur)
	return cur, fallbackLabel
}

// CleanExplicitTitle strips leading Pebble system wrapper prefixes from a caller-provided
// title. If the title consisted solely of a system wrapper (e.g. "[Message from bot:prism]"
// or "message from bot"), it returns "" so the caller can fall back to deriving a title
// from the prompt body.
func CleanExplicitTitle(raw string) string {
	cleaned, _ := StripSystemPromptPrefixes(raw)
	return strings.TrimSpace(cleaned)
}

// CleanAutoTitle derives a single-line user-visible title (capped at max runes)
// after stripping Pebble system wrapper prefixes and trailing routing notes.
// If stripping leaves no body text, it falls back to any meaningful label extracted
// from the wrapper header (e.g. routine/task/ripple name), and finally to
// firstLineSummary(raw, max).
func CleanAutoTitle(raw string, max int) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	cleaned, fallbackLabel := StripSystemPromptPrefixes(raw)
	if cleaned != "" {
		return firstLineSummary(cleaned, max)
	}
	if fallbackLabel != "" {
		return firstLineSummary(fallbackLabel, max)
	}
	return firstLineSummary(raw, max)
}

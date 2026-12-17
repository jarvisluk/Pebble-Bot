package push

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxPreviewInputBytes, maxLatexInputRunes, maxLatexDepth, maxLatexOutputBytes = 8192, 2048, 16, 4096

var mdFenceRe, mdMathBlockRe, mdImageRe, mdLinkRe, mdAutoLinkRe, mdBrRe, mdSafeBlockTag, mdSafeInlineTag, mdTableSepRe, mdHeadingRe, mdQuoteRe = regexp.MustCompile("(?s)(?:```|~~~)[^\n]*\n?.*?(?:```|~~~)"), regexp.MustCompile(`(?s)\$\$(.*?)\$\$`), regexp.MustCompile(`!\[([^\]]*)\]\([^)\s]+(?:\s+"[^"]*")?\)`), regexp.MustCompile(`\[([^\]]+)\]\([^)\s]+(?:\s+"[^"]*")?\)`), regexp.MustCompile(`<(https?://[^>\s]+|mailto:[^>\s]+)>`), regexp.MustCompile(`(?i)<br\s*/?>`), regexp.MustCompile(`(?i)</?(?:details|summary)(?:\s+open)?>`), regexp.MustCompile(`(?i)</?(?:sup|sub|kbd|u|s|del|b|strong|i|em|code|mark)>`), regexp.MustCompile(`^\s*\|?(?:\s*:?-{3,}:?\s*\|)+\s*:?-{3,}:?\s*\|?\s*$`), regexp.MustCompile(`^\s{0,3}#{1,6}\s+`), regexp.MustCompile(`^\s*(?:>\s*)+`)
var mdTaskRe, mdListRe, mdRuleRe, mdFootnoteDefRe, mdFootnoteRefRe, mdInlineCodeRe, mdBoldItalicRe, mdBoldRe, mdStrikeRe, mdItalicStarRe, mdItalicUnderRe, mdInlineMathRe = regexp.MustCompile(`^\s*[-*+]\s+\[[xX ]\]\s+`), regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+`), regexp.MustCompile(`^\s*(?:[-*_]\s*){3,}$`), regexp.MustCompile(`^\s*\[\^([^\]]+)\]:\s*`), regexp.MustCompile(`\[\^([^\]]+)\]`), regexp.MustCompile("`+([^`]+)`+"), regexp.MustCompile(`\*\*\*([^*\n]+)\*\*\*|___([^_\n]+)___`), regexp.MustCompile(`\*\*([^*\n]+)\*\*|__([^_\n]+)__`), regexp.MustCompile(`~~([^~\n]+)~~`), regexp.MustCompile(`\*([^*\n]+)\*`), regexp.MustCompile(`(^|[^\pL\pN_])_([^_\n]+?)_([^\pL\pN_]|$)`), regexp.MustCompile(`\$([^\s$][^$\n]*?[^\s$]|[^\s$])\$`)
var mdEscapeRe = regexp.MustCompile("\\\\([\\\\`*_{}\\[\\]()#+\\-.!|>~$])")
var latexPlainMap = map[string]string{"sum": "∑", "prod": "∏", "int": "∫", "oint": "∮", "alpha": "α", "beta": "β", "gamma": "γ", "delta": "δ", "epsilon": "ε", "varepsilon": "ε", "zeta": "ζ", "eta": "η", "theta": "θ", "vartheta": "ϑ", "iota": "ι", "kappa": "κ", "lambda": "λ", "mu": "μ", "nu": "ν", "xi": "ξ", "pi": "π", "rho": "ρ", "sigma": "σ", "tau": "τ", "upsilon": "υ", "phi": "φ", "varphi": "φ", "chi": "χ", "psi": "ψ", "omega": "ω", "Gamma": "Γ", "Delta": "Δ", "Theta": "Θ", "Lambda": "Λ", "Xi": "Ξ", "Pi": "Π", "Sigma": "Σ", "Phi": "Φ", "Psi": "Ψ", "Omega": "Ω", "leq": "≤", "le": "≤", "geq": "≥", "ge": "≥", "neq": "≠", "ne": "≠", "approx": "≈", "equiv": "≡", "sim": "∼", "simeq": "≃", "propto": "∝", "times": "×", "div": "÷", "cdot": "·", "pm": "±", "mp": "∓", "ast": "∗", "star": "⋆", "infty": "∞", "partial": "∂", "nabla": "∇", "forall": "∀", "exists": "∃", "in": "∈", "notin": "∉", "ni": "∋", "subset": "⊂", "subseteq": "⊆", "supset": "⊃", "supseteq": "⊇", "cup": "∪", "cap": "∩", "emptyset": "∅", "varnothing": "∅", "to": "→", "rightarrow": "→", "leftarrow": "←", "leftrightarrow": "↔", "Rightarrow": "⇒", "Leftarrow": "⇐", "Leftrightarrow": "⇔", "mapsto": "↦", "land": "∧", "lor": "∨", "lnot": "¬", "neg": "¬", "therefore": "∴", "because": "∵", "dots": "…", "ldots": "…", "cdots": "⋯", "vdots": "⋮", "angle": "∠", "degree": "°", "circ": "∘", "prime": "′", "quad": " ", "qquad": " ", ",": " ", ";": " ", ":": " ", "!": ""}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}
func readLatexGroupBounds(r []rune, pos int) (start, end, next int) {
	for pos < len(r) && (r[pos] == ' ' || r[pos] == '\t') {
		pos++
	}
	if pos >= len(r) {
		return pos, pos, pos
	}
	if r[pos] != '{' {
		if r[pos] == '\\' {
			e := pos + 1
			for e < len(r) && ((r[e] >= 'a' && r[e] <= 'z') || (r[e] >= 'A' && r[e] <= 'Z')) {
				e++
			}
			zzIf(e == pos+1 && e < len(r), func() { e++ })
			return pos, e, e
		}
		return pos, pos + 1, pos + 1
	}
	depth, s := 0, pos+1
	for i := pos; i < len(r); i++ {
		if r[i] == '{' {
			depth++
		} else if r[i] == '}' {
			depth--
			if depth == 0 {
				return s, i, i + 1
			}
		}
	}
	return s, len(r), len(r)
}
func wrapMathArgIfComplex(s string) string {
	if s = strings.TrimSpace(s); s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) == 1 || !strings.ContainsAny(s, " \t+-*/=<>") {
		return s
	}
	return "(" + s + ")"
}
func writeBoundedString(b *strings.Builder, s string, maxOut int) {
	rem := maxOut - b.Len()
	if rem <= 0 || s == "" {
		return
	}
	zzIf(len(s) > rem, func() { s = truncateUTF8Bytes(s, rem) })
	b.WriteString(s)
}
func writeBoundedRune(b *strings.Builder, ch rune, maxOut int) {
	if b.Len()+utf8.RuneLen(ch) > maxOut {
		return
	}
	b.WriteRune(ch)
}
func latexToPlain(expr string) string {
	if expr = strings.TrimSpace(expr); expr == "" {
		return ""
	}
	expr = truncateUTF8Bytes(expr, maxPreviewInputBytes)
	r := []rune(expr)
	zzIf(len(r) > maxLatexInputRunes, func() { r = r[:maxLatexInputRunes] })
	var b strings.Builder
	b.Grow(min(len(expr), maxLatexOutputBytes))
	latexToPlainSlice(r, 0, &b, maxLatexOutputBytes)
	return strings.TrimSpace(b.String())
}
func latexSubToString(r []rune, depth, maxOut int) string {
	if len(r) == 0 || maxOut <= 0 {
		return ""
	}
	var sub strings.Builder
	latexToPlainSlice(r, depth, &sub, maxOut)
	return strings.TrimSpace(sub.String())
}
func latexToPlainSlice(r []rune, depth int, b *strings.Builder, maxOut int) {
	if b.Len() >= maxOut || len(r) == 0 {
		return
	}
	if depth >= maxLatexDepth {
		for _, ch := range r {
			if b.Len() >= maxOut {
				return
			}
			if ch == '{' || ch == '}' || ch == '\\' {
				continue
			}
			writeBoundedRune(b, ch, maxOut)
		}
		return
	}
	for i := 0; i < len(r) && b.Len() < maxOut; {
		ch := r[i]
		if ch == '\\' {
			if i+1 < len(r) && r[i+1] == '\\' {
				writeBoundedRune(b, ' ', maxOut)
				i += 2
				continue
			}
			if i+1 < len(r) && !((r[i+1] >= 'a' && r[i+1] <= 'z') || (r[i+1] >= 'A' && r[i+1] <= 'Z')) {
				if mapped, ok := latexPlainMap[string(r[i+1])]; ok {
					writeBoundedString(b, mapped, maxOut)
				} else {
					writeBoundedRune(b, r[i+1], maxOut)
				}
				i += 2
				continue
			}
			end := i + 1
			for end < len(r) && ((r[end] >= 'a' && r[end] <= 'z') || (r[end] >= 'A' && r[end] <= 'Z')) {
				end++
			}
			cmd := string(r[i+1 : end])
			i = end
			switch cmd {
			case "left", "right", "big", "Big", "bigg", "Bigg":
				continue
			case "frac", "dfrac", "tfrac":
				s1, e1, next1 := readLatexGroupBounds(r, i)
				s2, e2, next2 := readLatexGroupBounds(r, next1)
				i = next2
				rem := maxOut - b.Len()
				num := wrapMathArgIfComplex(latexSubToString(r[s1:e1], depth+1, rem))
				writeBoundedString(b, num, maxOut)
				writeBoundedRune(b, '/', maxOut)
				rem = maxOut - b.Len()
				den := wrapMathArgIfComplex(latexSubToString(r[s2:e2], depth+1, rem))
				writeBoundedString(b, den, maxOut)
			case "sqrt":
				s1, e1, next := readLatexGroupBounds(r, i)
				i = next
				rem := maxOut - b.Len()
				plainArg := latexSubToString(r[s1:e1], depth+1, rem)
				writeBoundedRune(b, '√', maxOut)
				if utf8.RuneCountInString(plainArg) <= 1 {
					writeBoundedString(b, plainArg, maxOut)
				} else {
					writeBoundedRune(b, '(', maxOut)
					writeBoundedString(b, plainArg, maxOut)
					writeBoundedRune(b, ')', maxOut)
				}
			case "text", "mathrm", "mathbf", "mathit", "mathsf", "mathtt", "boldsymbol", "operatorname", "hat", "bar", "vec", "tilde":
				s1, e1, next := readLatexGroupBounds(r, i)
				i = next
				latexToPlainSlice(r[s1:e1], depth+1, b, maxOut)
			default:
				if mapped, ok := latexPlainMap[cmd]; ok {
					writeBoundedString(b, mapped, maxOut)
				} else {
					writeBoundedString(b, cmd, maxOut)
				}
			}
			continue
		}
		if ch == '^' || ch == '_' {
			s1, e1, next := readLatexGroupBounds(r, i+1)
			i = next
			writeBoundedRune(b, ch, maxOut)
			latexToPlainSlice(r[s1:e1], depth+1, b, maxOut)
			continue
		}
		if ch == '{' || ch == '}' {
			i++
			continue
		}
		writeBoundedRune(b, ch, maxOut)
		i++
	}
}
func hasPreviewMarkdownMeta(s string) bool {
	underscores := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\n', '\r', '`', '*', '$', '~', '<', '>', '[', ']', '!', '\\', '|', '#', '-':
			return true
		case '_':
			underscores++
			if underscores >= 2 {
				return true
			}
		}
	}
	return false
}

func isRE2Space(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

// stripMDQuotePrefix matches ^\s*(?:>\s*)+ without invoking regexp.
func stripMDQuotePrefix(s string) string {
	i, n := 0, len(s)
	for i < n && isRE2Space(s[i]) {
		i++
	}
	if i >= n || s[i] != '>' {
		return s
	}
	for i < n && s[i] == '>' {
		i++
		for i < n && isRE2Space(s[i]) {
			i++
		}
	}
	return s[i:]
}

// stripMDHeadingPrefix matches ^\s{0,3}#{1,6}\s+ without invoking regexp.
func stripMDHeadingPrefix(s string) string {
	i, n := 0, len(s)
	for i < n && i < 3 && isRE2Space(s[i]) {
		i++
	}
	hStart := i
	for i < n && i-hStart < 6 && s[i] == '#' {
		i++
	}
	if i == hStart || i >= n || !isRE2Space(s[i]) {
		return s
	}
	for i < n && isRE2Space(s[i]) {
		i++
	}
	return s[i:]
}

// stripMDTaskPrefix matches ^\s*[-*+]\s+\[[xX ]\]\s+ without invoking regexp.
func stripMDTaskPrefix(s string) string {
	i, n := 0, len(s)
	for i < n && isRE2Space(s[i]) {
		i++
	}
	if i >= n || (s[i] != '-' && s[i] != '*' && s[i] != '+') {
		return s
	}
	i++
	wsStart := i
	for i < n && isRE2Space(s[i]) {
		i++
	}
	if i == wsStart || i+3 >= n || s[i] != '[' || s[i+2] != ']' {
		return s
	}
	if c := s[i+1]; c != 'x' && c != 'X' && c != ' ' {
		return s
	}
	i += 3
	if i >= n || !isRE2Space(s[i]) {
		return s
	}
	for i < n && isRE2Space(s[i]) {
		i++
	}
	return s[i:]
}

// stripMDListPrefix matches ^\s*(?:[-*+]|\d+[.)])\s+ without invoking regexp.
func stripMDListPrefix(s string) string {
	i, n := 0, len(s)
	for i < n && isRE2Space(s[i]) {
		i++
	}
	if i >= n {
		return s
	}
	if s[i] == '-' || s[i] == '*' || s[i] == '+' {
		i++
	} else if s[i] >= '0' && s[i] <= '9' {
		for i < n && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i >= n || (s[i] != '.' && s[i] != ')') {
			return s
		}
		i++
	} else {
		return s
	}
	if i >= n || !isRE2Space(s[i]) {
		return s
	}
	for i < n && isRE2Space(s[i]) {
		i++
	}
	return s[i:]
}

func stripMarkdownForPreview(s string) string {
	if s == "" {
		return ""
	}
	s = truncateUTF8Bytes(s, maxPreviewInputBytes)
	if !hasPreviewMarkdownMeta(s) {
		return s
	}
	if strings.IndexByte(s, '\r') >= 0 {
		s = strings.ReplaceAll(s, "\r\n", "\n")
	}
	if strings.Contains(s, "```") || strings.Contains(s, "~~~") {
		s = mdFenceRe.ReplaceAllString(s, " [Code] ")
	}
	if strings.Contains(s, "$$") {
		s = mdMathBlockRe.ReplaceAllStringFunc(s, func(m string) string {
			inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(m, "$$"), "$$"))
			if inner == "" {
				return " [Formula] "
			}
			return " " + latexToPlain(inner) + " "
		})
	}
	if strings.IndexByte(s, '\n') >= 0 || strings.ContainsAny(s, "#>-*|+[") {
		var sb strings.Builder
		sb.Grow(len(s))
		rem := s
		for {
			line, next, hasNL := strings.Cut(rem, "\n")
			trimmed := strings.TrimSpace(line)
			if trimmed != "" {
				if (strings.IndexByte(trimmed, '|') >= 0 && mdTableSepRe.MatchString(trimmed)) ||
					((trimmed[0] == '-' || trimmed[0] == '*' || trimmed[0] == '_') && mdRuleRe.MatchString(trimmed)) {
					goto nextLine
				}
				if strings.Contains(line, "[^") {
					line = mdFootnoteDefRe.ReplaceAllString(line, "[$1] ")
				}
				line = stripMDQuotePrefix(line)
				line = stripMDHeadingPrefix(line)
				line = stripMDTaskPrefix(line)
				line = stripMDListPrefix(line)
				if strings.IndexByte(line, '|') >= 0 {
					if trimmedLine := strings.TrimSpace(line); strings.HasPrefix(trimmedLine, "|") && strings.HasSuffix(trimmedLine, "|") {
						line = strings.ReplaceAll(line, `\|`, "¦")
						inner := strings.Trim(strings.TrimSpace(line), "|")
						if sb.Len() > 0 {
							sb.WriteByte(' ')
						}
						wroteCell := false
						for cell := range strings.SplitSeq(inner, "|") {
							if strings.IndexByte(cell, '¦') >= 0 {
								cell = strings.ReplaceAll(cell, "¦", "|")
							}
							cell = strings.TrimSpace(cell)
							if cell == "" {
								continue
							}
							if wroteCell {
								sb.WriteString(" · ")
							}
							sb.WriteString(cell)
							wroteCell = true
						}
						goto nextLine
					}
				}
				if sb.Len() > 0 {
					sb.WriteByte(' ')
				}
				sb.WriteString(line)
			}
		nextLine:
			if !hasNL {
				break
			}
			rem = next
		}
		s = sb.String()
	}
	if strings.IndexByte(s, '<') >= 0 {
		s = mdBrRe.ReplaceAllString(s, " ")
		s = mdSafeBlockTag.ReplaceAllString(s, " ")
		s = mdSafeInlineTag.ReplaceAllString(s, "")
		if strings.IndexByte(s, '<') >= 0 {
			s = mdAutoLinkRe.ReplaceAllString(s, "$1")
		}
	}
	if strings.IndexByte(s, '[') >= 0 {
		if strings.Contains(s, "![") {
			s = mdImageRe.ReplaceAllStringFunc(s, func(m string) string {
				if sub := mdImageRe.FindStringSubmatch(m); len(sub) > 1 && strings.TrimSpace(sub[1]) != "" {
					return "[Image: " + strings.TrimSpace(sub[1]) + "]"
				}
				return "[Image]"
			})
		}
		if strings.IndexByte(s, '(') >= 0 {
			s = mdLinkRe.ReplaceAllString(s, "$1")
		}
		if strings.Contains(s, "[^") {
			s = mdFootnoteRefRe.ReplaceAllString(s, "[$1]")
		}
	}
	if strings.IndexByte(s, '`') >= 0 {
		s = mdInlineCodeRe.ReplaceAllString(s, "$1")
	}
	if strings.Contains(s, "**") || strings.Contains(s, "__") {
		s = mdBoldItalicRe.ReplaceAllString(s, "$1$2")
		s = mdBoldRe.ReplaceAllString(s, "$1$2")
	}
	if strings.Contains(s, "~~") {
		s = mdStrikeRe.ReplaceAllString(s, "$1")
	}
	if strings.Count(s, "*") >= 2 {
		s = mdItalicStarRe.ReplaceAllString(s, "$1")
	}
	if strings.Count(s, "_") >= 2 {
		s = mdItalicUnderRe.ReplaceAllString(s, "$1$2$3")
	}
	if strings.IndexByte(s, '$') >= 0 {
		s = mdInlineMathRe.ReplaceAllStringFunc(s, func(m string) string {
			if len(m) <= 2 {
				return m
			}
			return latexToPlain(m[1 : len(m)-1])
		})
	}
	if strings.IndexByte(s, '\\') >= 0 {
		s = mdEscapeRe.ReplaceAllString(s, "$1")
	}
	return s
}
func normalizePreviewWhitespace(s string) string {
	n := len(s)
	if n == 0 {
		return ""
	}
	// Fast check: no leading/trailing space, no non-' ' whitespace, no consecutive spaces.
	needsNorm := false
	prevSpace := true // rejects leading space
	for i := 0; i < n; i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			r, sz := utf8.DecodeRuneInString(s[i:])
			if unicode.IsSpace(r) {
				needsNorm = true
				break
			}
			prevSpace = false
			i += sz - 1
			continue
		}
		if c == ' ' {
			if prevSpace {
				needsNorm = true
				break
			}
			prevSpace = true
		} else if c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
			needsNorm = true
			break
		} else {
			prevSpace = false
		}
	}
	if !needsNorm && !prevSpace {
		return s
	}
	var b strings.Builder
	b.Grow(n)
	inSpace := true
	for i := 0; i < n; {
		c := s[i]
		if c < utf8.RuneSelf {
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
				inSpace = true
				i++
				continue
			}
			if inSpace && b.Len() > 0 {
				b.WriteByte(' ')
			}
			inSpace = false
			b.WriteByte(c)
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			inSpace = true
		} else {
			if inSpace && b.Len() > 0 {
				b.WriteByte(' ')
			}
			inSpace = false
			b.WriteString(s[i : i+sz])
		}
		i += sz
	}
	return b.String()
}

func compactPreview(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return ""
	}
	s = truncateUTF8Bytes(s, maxPreviewInputBytes)
	s = stripMarkdownForPreview(s)
	if s = normalizePreviewWhitespace(s); s == "" {
		return ""
	}
	if len(s) <= maxRunes || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	cut := 0
	for count := 0; count < maxRunes-1 && cut < len(s); count++ {
		_, sz := utf8.DecodeRuneInString(s[cut:])
		cut += sz
	}
	return s[:cut] + "…"
}

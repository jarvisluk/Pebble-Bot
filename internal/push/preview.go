package push

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxPreviewInputBytes, maxLatexInputRunes, maxLatexDepth, maxLatexOutputBytes = 8192, 2048, 16, 4096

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
func truncateMaxRunes(s string, maxRunes int) string {
	if len(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func readLatexGroupBoundsStr(s string, pos int) (start, end, next int) {
	n := len(s)
	for pos < n && (s[pos] == ' ' || s[pos] == '\t') {
		pos++
	}
	if pos >= n {
		return pos, pos, pos
	}
	if s[pos] != '{' {
		if s[pos] == '\\' {
			e := pos + 1
			for e < n && ((s[e] >= 'a' && s[e] <= 'z') || (s[e] >= 'A' && s[e] <= 'Z')) {
				e++
			}
			if e == pos+1 && e < n {
				_, sz := utf8.DecodeRuneInString(s[e:])
				e += sz
			}
			return pos, e, e
		}
		_, sz := utf8.DecodeRuneInString(s[pos:])
		return pos, pos + sz, pos + sz
	}
	depth, gStart := 0, pos+1
	for i := pos; i < n; i++ {
		if s[i] == '{' {
			depth++
		} else if s[i] == '}' {
			depth--
			if depth == 0 {
				return gStart, i, i + 1
			}
		}
	}
	return gStart, n, n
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
func writeBoundedByte(b *strings.Builder, ch byte, maxOut int) {
	if b.Len()+1 > maxOut {
		return
	}
	b.WriteByte(ch)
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
	expr = truncateMaxRunes(expr, maxLatexInputRunes)
	var b strings.Builder
	b.Grow(min(len(expr), maxLatexOutputBytes))
	latexToPlainStr(expr, 0, &b, maxLatexOutputBytes)
	return strings.TrimSpace(b.String())
}
func latexSubToStringStr(s string, depth, maxOut int) string {
	if len(s) == 0 || maxOut <= 0 {
		return ""
	}
	var sub strings.Builder
	sub.Grow(min(len(s), maxOut))
	latexToPlainStr(s, depth, &sub, maxOut)
	return strings.TrimSpace(sub.String())
}
func latexToPlainStr(s string, depth int, b *strings.Builder, maxOut int) {
	n := len(s)
	if b.Len() >= maxOut || n == 0 {
		return
	}
	if depth >= maxLatexDepth {
		for i := 0; i < n && b.Len() < maxOut; {
			c := s[i]
			if c < 0x80 {
				if c != '{' && c != '}' && c != '\\' {
					writeBoundedByte(b, c, maxOut)
				}
				i++
				continue
			}
			ch, sz := utf8.DecodeRuneInString(s[i:])
			writeBoundedRune(b, ch, maxOut)
			i += sz
		}
		return
	}
	for i := 0; i < n && b.Len() < maxOut; {
		c := s[i]
		if c == '\\' {
			if i+1 < n && s[i+1] == '\\' {
				writeBoundedByte(b, ' ', maxOut)
				i += 2
				continue
			}
			if i+1 < n && !((s[i+1] >= 'a' && s[i+1] <= 'z') || (s[i+1] >= 'A' && s[i+1] <= 'Z')) {
				if s[i+1] < 0x80 {
					if mapped, ok := latexPlainMap[s[i+1:i+2]]; ok {
						writeBoundedString(b, mapped, maxOut)
					} else {
						writeBoundedByte(b, s[i+1], maxOut)
					}
					i += 2
				} else {
					ch, sz := utf8.DecodeRuneInString(s[i+1:])
					writeBoundedRune(b, ch, maxOut)
					i += 1 + sz
				}
				continue
			}
			end := i + 1
			for end < n && ((s[end] >= 'a' && s[end] <= 'z') || (s[end] >= 'A' && s[end] <= 'Z')) {
				end++
			}
			cmd := s[i+1 : end]
			i = end
			switch cmd {
			case "left", "right", "big", "Big", "bigg", "Bigg":
				continue
			case "frac", "dfrac", "tfrac":
				s1, e1, next1 := readLatexGroupBoundsStr(s, i)
				s2, e2, next2 := readLatexGroupBoundsStr(s, next1)
				i = next2
				rem := maxOut - b.Len()
				num := wrapMathArgIfComplex(latexSubToStringStr(s[s1:e1], depth+1, rem))
				writeBoundedString(b, num, maxOut)
				writeBoundedByte(b, '/', maxOut)
				rem = maxOut - b.Len()
				den := wrapMathArgIfComplex(latexSubToStringStr(s[s2:e2], depth+1, rem))
				writeBoundedString(b, den, maxOut)
			case "sqrt":
				s1, e1, next := readLatexGroupBoundsStr(s, i)
				i = next
				rem := maxOut - b.Len()
				plainArg := latexSubToStringStr(s[s1:e1], depth+1, rem)
				writeBoundedString(b, "√", maxOut)
				if utf8.RuneCountInString(plainArg) <= 1 {
					writeBoundedString(b, plainArg, maxOut)
				} else {
					writeBoundedByte(b, '(', maxOut)
					writeBoundedString(b, plainArg, maxOut)
					writeBoundedByte(b, ')', maxOut)
				}
			case "text", "mathrm", "mathbf", "mathit", "mathsf", "mathtt", "boldsymbol", "operatorname", "hat", "bar", "vec", "tilde":
				s1, e1, next := readLatexGroupBoundsStr(s, i)
				i = next
				latexToPlainStr(s[s1:e1], depth+1, b, maxOut)
			default:
				if mapped, ok := latexPlainMap[cmd]; ok {
					writeBoundedString(b, mapped, maxOut)
				} else {
					writeBoundedString(b, cmd, maxOut)
				}
			}
			continue
		}
		if c == '^' || c == '_' {
			s1, e1, next := readLatexGroupBoundsStr(s, i+1)
			i = next
			writeBoundedByte(b, c, maxOut)
			latexToPlainStr(s[s1:e1], depth+1, b, maxOut)
			continue
		}
		if c == '{' || c == '}' {
			i++
			continue
		}
		if c < 0x80 {
			writeBoundedByte(b, c, maxOut)
			i++
		} else {
			ch, sz := utf8.DecodeRuneInString(s[i:])
			writeBoundedRune(b, ch, maxOut)
			i += sz
		}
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

func findNextFence(s string, from int) int {
	if from+2 >= len(s) {
		return -1
	}
	sub := s[from:]
	idxTick := strings.Index(sub, "```")
	idxTilde := strings.Index(sub, "~~~")
	switch {
	case idxTick < 0 && idxTilde < 0:
		return -1
	case idxTick < 0:
		return from + idxTilde
	case idxTilde < 0 || idxTick < idxTilde:
		return from + idxTick
	default:
		return from + idxTilde
	}
}

// stripMDFences matches (?s)(?:```|~~~)[^\n]*\n?.*?(?:```|~~~) -> " [Code] ".
func stripMDFences(s string) string {
	start := findNextFence(s, 0)
	if start < 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for start >= 0 {
		after := start + 3
		for after < len(s) && s[after] != '\n' {
			after++
		}
		if after < len(s) && s[after] == '\n' {
			after++
		}
		closeIdx := findNextFence(s, after)
		if closeIdx < 0 {
			break
		}
		if b.Len() == 0 {
			b.Grow(len(s))
		}
		b.WriteString(s[last:start])
		b.WriteString(" [Code] ")
		last = closeIdx + 3
		start = findNextFence(s, last)
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// stripMDMathBlocks matches (?s)\$\$(.*?)\$\$.
func stripMDMathBlocks(s string) string {
	idx := strings.Index(s, "$$")
	if idx < 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for idx >= 0 {
		closeRel := strings.Index(s[idx+2:], "$$")
		if closeRel < 0 {
			break
		}
		closeIdx := idx + 2 + closeRel
		if b.Len() == 0 {
			b.Grow(len(s))
		}
		b.WriteString(s[last:idx])
		inner := strings.TrimSpace(s[idx+2 : closeIdx])
		if inner == "" {
			b.WriteString(" [Formula] ")
		} else {
			b.WriteByte(' ')
			b.WriteString(latexToPlain(inner))
			b.WriteByte(' ')
		}
		last = closeIdx + 2
		nextRel := strings.Index(s[last:], "$$")
		if nextRel < 0 {
			break
		}
		idx = last + nextRel
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// isMDTableSepLine matches ^\s*\|?(?:\s*:?-{3,}:?\s*\|)+\s*:?-{3,}:?\s*\|?\s*$ on a trimmed line.
func isMDTableSepLine(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '|' {
		s = s[1:]
	}
	if len(s) > 0 && s[len(s)-1] == '|' {
		s = s[:len(s)-1]
	}
	cells := 0
	for {
		cell, rest, hasPipe := strings.Cut(s, "|")
		// Trim RE2 spaces around cell.
		i, j := 0, len(cell)
		for i < j && isRE2Space(cell[i]) {
			i++
		}
		for j > i && isRE2Space(cell[j-1]) {
			j--
		}
		c := cell[i:j]
		if len(c) < 3 {
			return false
		}
		if c[0] == ':' {
			c = c[1:]
		}
		if len(c) > 0 && c[len(c)-1] == ':' {
			c = c[:len(c)-1]
		}
		if len(c) < 3 {
			return false
		}
		for k := 0; k < len(c); k++ {
			if c[k] != '-' {
				return false
			}
		}
		cells++
		if !hasPipe {
			break
		}
		s = rest
	}
	return cells >= 2
}

// isMDRuleLine matches ^\s*(?:[-*_]\s*){3,}$ on a trimmed line.
func isMDRuleLine(s string) bool {
	count := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '-' || c == '*' || c == '_' {
			count++
		} else if !isRE2Space(c) {
			return false
		}
	}
	return count >= 3
}

// stripMDFootnoteDefPrefix matches ^\s*\[\^([^\]]+)\]:\s* -> "[$1] ".
func stripMDFootnoteDefPrefix(s string) string {
	i, n := 0, len(s)
	for i < n && isRE2Space(s[i]) {
		i++
	}
	if i+3 >= n || s[i] != '[' || s[i+1] != '^' {
		return s
	}
	rb := strings.IndexByte(s[i+2:], ']')
	if rb <= 0 {
		return s
	}
	idEnd := i + 2 + rb
	if idEnd+1 >= n || s[idEnd+1] != ':' {
		return s
	}
	rest := idEnd + 2
	for rest < n && isRE2Space(s[rest]) {
		rest++
	}
	return "[" + s[i+2:idEnd] + "] " + s[rest:]
}

func equalASCIIFoldPush(a, lowerB string) bool {
	if len(a) != len(lowerB) {
		return false
	}
	for i := 0; i < len(a); i++ {
		c := a[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerB[i] {
			return false
		}
	}
	return true
}

func isSafeInlineTagName(name string) bool {
	switch len(name) {
	case 1:
		c := name[0] | 0x20
		return c == 'u' || c == 's' || c == 'b' || c == 'i'
	case 2:
		return equalASCIIFoldPush(name, "em")
	case 3:
		return equalASCIIFoldPush(name, "sup") || equalASCIIFoldPush(name, "sub") || equalASCIIFoldPush(name, "kbd") || equalASCIIFoldPush(name, "del")
	case 4:
		return equalASCIIFoldPush(name, "code") || equalASCIIFoldPush(name, "mark")
	case 6:
		return equalASCIIFoldPush(name, "strong")
	default:
		return false
	}
}

// stripMDHTMLAndAutoLinks handles mdBrRe, mdSafeBlockTag, mdSafeInlineTag, and mdAutoLinkRe in one pass.
func stripMDHTMLAndAutoLinks(s string) string {
	pos := strings.IndexByte(s, '<')
	if pos < 0 {
		return s
	}
	var b strings.Builder
	last := 0
	n := len(s)
	for pos >= 0 {
		gtRel := strings.IndexByte(s[pos+1:], '>')
		if gtRel < 0 {
			break
		}
		gt := pos + 1 + gtRel
		inner := s[pos+1 : gt]
		replaced := false
		rep := ""

		// 1. (?i)<br\s*/?>
		if len(inner) >= 2 && (inner[0] == 'b' || inner[0] == 'B') && (inner[1] == 'r' || inner[1] == 'R') {
			k := 2
			for k < len(inner) && isRE2Space(inner[k]) {
				k++
			}
			if k == len(inner) || (k == len(inner)-1 && inner[k] == '/') {
				replaced, rep = true, " "
			}
		}
		// 2. (?i)</?(?:details|summary)(?:\s+open)?> or safe inline tags
		if !replaced && len(inner) >= 1 {
			t := inner
			if t[0] == '/' {
				t = t[1:]
			}
			if isSafeInlineTagName(t) {
				replaced, rep = true, ""
			} else if len(t) >= 7 {
				tagName := t
				rest := ""
				for k := 0; k < len(t); k++ {
					if isRE2Space(t[k]) {
						tagName = t[:k]
						rest = t[k:]
						break
					}
				}
				if equalASCIIFoldPush(tagName, "details") || equalASCIIFoldPush(tagName, "summary") {
					if rest == "" {
						replaced, rep = true, " "
					} else {
						k := 0
						for k < len(rest) && isRE2Space(rest[k]) {
							k++
						}
						if equalASCIIFoldPush(rest[k:], "open") {
							replaced, rep = true, " "
						}
					}
				}
			}
		}
		// 3. <(https?://[^>\s]+|mailto:[^>\s]+)>
		if !replaced && (strings.HasPrefix(inner, "https://") || strings.HasPrefix(inner, "http://") || strings.HasPrefix(inner, "mailto:")) {
			hasSpace := false
			for k := 0; k < len(inner); k++ {
				if isRE2Space(inner[k]) {
					hasSpace = true
					break
				}
			}
			if !hasSpace {
				prefixLen := 7
				if strings.HasPrefix(inner, "https://") {
					prefixLen = 8
				}
				if len(inner) > prefixLen {
					replaced, rep = true, inner
				}
			}
		}

		if replaced {
			if b.Len() == 0 {
				b.Grow(n)
			}
			b.WriteString(s[last:pos])
			b.WriteString(rep)
			last = gt + 1
			nextRel := strings.IndexByte(s[last:], '<')
			if nextRel < 0 {
				break
			}
			pos = last + nextRel
		} else {
			nextRel := strings.IndexByte(s[pos+1:], '<')
			if nextRel < 0 {
				break
			}
			pos = pos + 1 + nextRel
		}
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// matchMDLinkParen matches \([^)\s]+(?:\s+"[^"]*")?\) starting at s[openIdx] == '('.
// Returns index right after ')' or -1 if no match.
func matchMDLinkParen(s string, openIdx int) int {
	n := len(s)
	if openIdx >= n || s[openIdx] != '(' {
		return -1
	}
	j := openIdx + 1
	urlStart := j
	for j < n && s[j] != ')' && !isRE2Space(s[j]) {
		j++
	}
	if j == urlStart || j >= n {
		return -1
	}
	if s[j] == ')' {
		return j + 1
	}
	// Optional (?:\s+"[^"]*")
	wsStart := j
	for j < n && isRE2Space(s[j]) {
		j++
	}
	if j == wsStart || j >= n || s[j] != '"' {
		return -1
	}
	j++
	for j < n && s[j] != '"' {
		j++
	}
	if j >= n || s[j] != '"' {
		return -1
	}
	j++
	if j >= n || s[j] != ')' {
		return -1
	}
	return j + 1
}

// stripMDImages matches !\[([^\]]*)\]\([^)\s]+(?:\s+"[^"]*")?\).
func stripMDImages(s string) string {
	pos := strings.Index(s, "![")
	if pos < 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for pos >= 0 {
		rbRel := strings.IndexByte(s[pos+2:], ']')
		if rbRel < 0 {
			break
		}
		rb := pos + 2 + rbRel
		if end := matchMDLinkParen(s, rb+1); end > 0 {
			if b.Len() == 0 {
				b.Grow(len(s))
			}
			b.WriteString(s[last:pos])
			if alt := strings.TrimSpace(s[pos+2 : rb]); alt != "" {
				b.WriteString("[Image: ")
				b.WriteString(alt)
				b.WriteByte(']')
			} else {
				b.WriteString("[Image]")
			}
			last = end
			nextRel := strings.Index(s[last:], "![")
			if nextRel < 0 {
				break
			}
			pos = last + nextRel
		} else {
			nextRel := strings.Index(s[pos+2:], "![")
			if nextRel < 0 {
				break
			}
			pos = pos + 2 + nextRel
		}
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// stripMDLinks matches \[([^\]]+)\]\([^)\s]+(?:\s+"[^"]*")?\) -> "$1".
func stripMDLinks(s string) string {
	pos := strings.IndexByte(s, '[')
	if pos < 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for pos >= 0 {
		rbRel := strings.IndexByte(s[pos+1:], ']')
		if rbRel < 0 {
			break
		}
		rb := pos + 1 + rbRel
		if rb > pos+1 {
			if end := matchMDLinkParen(s, rb+1); end > 0 {
				if b.Len() == 0 {
					b.Grow(len(s))
				}
				b.WriteString(s[last:pos])
				b.WriteString(s[pos+1 : rb])
				last = end
				nextRel := strings.IndexByte(s[last:], '[')
				if nextRel < 0 {
					break
				}
				pos = last + nextRel
				continue
			}
		}
		nextRel := strings.IndexByte(s[pos+1:], '[')
		if nextRel < 0 {
			break
		}
		pos = pos + 1 + nextRel
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// stripMDFootnoteRefs matches \[\^([^\]]+)\] -> "[$1]".
func stripMDFootnoteRefs(s string) string {
	pos := strings.Index(s, "[^")
	if pos < 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for pos >= 0 {
		rbRel := strings.IndexByte(s[pos+2:], ']')
		if rbRel < 0 {
			break
		}
		if rbRel > 0 {
			rb := pos + 2 + rbRel
			if b.Len() == 0 {
				b.Grow(len(s))
			}
			b.WriteString(s[last:pos])
			b.WriteByte('[')
			b.WriteString(s[pos+2 : rb])
			b.WriteByte(']')
			last = rb + 1
			nextRel := strings.Index(s[last:], "[^")
			if nextRel < 0 {
				break
			}
			pos = last + nextRel
		} else {
			nextRel := strings.Index(s[pos+2:], "[^")
			if nextRel < 0 {
				break
			}
			pos = pos + 2 + nextRel
		}
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// stripMDInlineCode matches `+([^`]+)`+ -> "$1".
func stripMDInlineCode(s string) string {
	pos := strings.IndexByte(s, '`')
	if pos < 0 {
		return s
	}
	var b strings.Builder
	last := 0
	n := len(s)
	for pos >= 0 {
		j := pos
		for j < n && s[j] == '`' {
			j++
		}
		innerStart := j
		for j < n && s[j] != '`' {
			j++
		}
		innerEnd := j
		if innerEnd > innerStart && j < n && s[j] == '`' {
			for j < n && s[j] == '`' {
				j++
			}
			if b.Len() == 0 {
				b.Grow(n)
			}
			b.WriteString(s[last:pos])
			b.WriteString(s[innerStart:innerEnd])
			last = j
			nextRel := strings.IndexByte(s[last:], '`')
			if nextRel < 0 {
				break
			}
			pos = last + nextRel
		} else {
			break
		}
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// stripMDDelimSingle matches <ch*count>([^<ch>\n]+)<ch*count> -> "$1".
func stripMDDelimSingle(s string, ch byte, count int) string {
	n := len(s)
	minLen := count*2 + 1
	if n < minLen {
		return s
	}
	var b strings.Builder
	last := 0
	for i := 0; i <= n-minLen; {
		rel := strings.IndexByte(s[i:], ch)
		if rel < 0 {
			break
		}
		p := i + rel
		if p+minLen > n {
			break
		}
		ok := true
		for k := 1; k < count; k++ {
			if s[p+k] != ch {
				ok = false
				break
			}
		}
		if !ok {
			i = p + 1
			continue
		}
		innerStart := p + count
		j := innerStart
		for j < n && s[j] != ch && s[j] != '\n' {
			j++
		}
		if j > innerStart && j+count <= n {
			closeOK := true
			for k := 0; k < count; k++ {
				if s[j+k] != ch {
					closeOK = false
					break
				}
			}
			if closeOK {
				if b.Len() == 0 {
					b.Grow(n)
				}
				b.WriteString(s[last:p])
				b.WriteString(s[innerStart:j])
				last = j + count
				i = last
				continue
			}
		}
		i = p + 1
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// stripMDDelimStarOrUnder matches (?:<*>{count}([^*\n]+)<*>{count}|<_>{count}([^_\n]+)<_>{count}).
func stripMDDelimStarOrUnder(s string, count int) string {
	n := len(s)
	minLen := count*2 + 1
	if n < minLen {
		return s
	}
	var starTok, underTok string
	switch count {
	case 3:
		starTok, underTok = "***", "___"
	case 2:
		starTok, underTok = "**", "__"
	default:
		starTok, underTok = strings.Repeat("*", count), strings.Repeat("_", count)
	}
	var b strings.Builder
	last := 0
	for i := 0; i <= n-minLen; {
		sub := s[i:]
		pStar := strings.Index(sub, starTok)
		pUnder := strings.Index(sub, underTok)
		var rel int
		var ch byte
		switch {
		case pStar < 0 && pUnder < 0:
			rel = -1
		case pStar < 0:
			rel, ch = pUnder, '_'
		case pUnder < 0 || pStar < pUnder:
			rel, ch = pStar, '*'
		default:
			rel, ch = pUnder, '_'
		}
		if rel < 0 {
			break
		}
		i += rel
		if i > n-minLen {
			break
		}
		innerStart := i + count
		j := innerStart
		for j < n && s[j] != ch && s[j] != '\n' {
			j++
		}
		if j > innerStart && j+count <= n {
			closeOK := true
			for k := 0; k < count; k++ {
				if s[j+k] != ch {
					closeOK = false
					break
				}
			}
			if closeOK {
				if b.Len() == 0 {
					b.Grow(n)
				}
				b.WriteString(s[last:i])
				b.WriteString(s[innerStart:j])
				last = j + count
				i = last
				continue
			}
		}
		i++
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func isWordRunePush(r rune) bool {
	if r < utf8.RuneSelf {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
	}
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

// stripMDItalicUnder matches (^|[^\pL\pN_])_([^_\n]+?)_([^\pL\pN_]|$) -> "$1$2$3".
func stripMDItalicUnder(s string) string {
	n := len(s)
	if n < 3 {
		return s
	}
	var b strings.Builder
	last := 0
	for i := 0; i < n; {
		rel := strings.IndexByte(s[i:], '_')
		if rel < 0 {
			break
		}
		p := i + rel
		// Check left boundary: start of string or non-[\pL\pN_].
		leftOK := p == 0
		if !leftOK {
			r, _ := utf8.DecodeLastRuneInString(s[:p])
			leftOK = !isWordRunePush(r)
		}
		if !leftOK {
			i = p + 1
			continue
		}
		// Find nearest closing '_' before '\n'.
		j := p + 1
		for j < n && s[j] != '_' && s[j] != '\n' {
			j++
		}
		if j > p+1 && j < n && s[j] == '_' {
			rightOK := j+1 == n
			rightAdvance := 0
			if !rightOK {
				r, sz := utf8.DecodeRuneInString(s[j+1:])
				if !isWordRunePush(r) {
					rightOK = true
					rightAdvance = sz
				}
			}
			if rightOK {
				if b.Len() == 0 {
					b.Grow(n)
				}
				b.WriteString(s[last:p])
				b.WriteString(s[p+1 : j])
				last = j + 1
				// Advance past the consumed right boundary character just like RE2's ([^\pL\pN_]|$).
				i = j + 1 + rightAdvance
				continue
			}
		}
		i = p + 1
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// stripMDInlineMath matches \$([^\s$][^$\n]*?[^\s$]|[^\s$])\$.
func stripMDInlineMath(s string) string {
	pos := strings.IndexByte(s, '$')
	if pos < 0 {
		return s
	}
	var b strings.Builder
	last := 0
	n := len(s)
	for pos >= 0 {
		if pos+2 >= n {
			break
		}
		first := s[pos+1]
		if first == '$' || isRE2Space(first) {
			nextRel := strings.IndexByte(s[pos+1:], '$')
			if nextRel < 0 {
				break
			}
			pos = pos + 1 + nextRel
			continue
		}
		j := pos + 2
		for j < n && s[j] != '$' && s[j] != '\n' {
			j++
		}
		if j < n && s[j] == '$' && !isRE2Space(s[j-1]) {
			if b.Len() == 0 {
				b.Grow(n)
			}
			b.WriteString(s[last:pos])
			b.WriteString(latexToPlain(s[pos+1 : j]))
			last = j + 1
			nextRel := strings.IndexByte(s[last:], '$')
			if nextRel < 0 {
				break
			}
			pos = last + nextRel
		} else {
			nextRel := strings.IndexByte(s[pos+1:], '$')
			if nextRel < 0 {
				break
			}
			pos = pos + 1 + nextRel
		}
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func isMDEscapableByte(c byte) bool {
	switch c {
	case '\\', '`', '*', '_', '{', '}', '[', ']', '(', ')', '#', '+', '-', '.', '!', '|', '>', '~', '$':
		return true
	default:
		return false
	}
}

// stripMDEscapes matches \\([\\`*_{}\[\]()#+\-.!|>~$]) -> "$1".
func stripMDEscapes(s string) string {
	pos := strings.IndexByte(s, '\\')
	if pos < 0 {
		return s
	}
	var b strings.Builder
	last := 0
	n := len(s)
	for pos >= 0 && pos+1 < n {
		if isMDEscapableByte(s[pos+1]) {
			if b.Len() == 0 {
				b.Grow(n)
			}
			b.WriteString(s[last:pos])
			b.WriteByte(s[pos+1])
			last = pos + 2
			nextRel := strings.IndexByte(s[last:], '\\')
			if nextRel < 0 {
				break
			}
			pos = last + nextRel
		} else {
			nextRel := strings.IndexByte(s[pos+1:], '\\')
			if nextRel < 0 {
				break
			}
			pos = pos + 1 + nextRel
		}
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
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
		s = stripMDFences(s)
	}
	if strings.Contains(s, "$$") {
		s = stripMDMathBlocks(s)
	}
	if strings.IndexByte(s, '\n') >= 0 || strings.ContainsAny(s, "#>-*|+[") {
		var sb strings.Builder
		sb.Grow(len(s))
		rem := s
		for {
			line, next, hasNL := strings.Cut(rem, "\n")
			trimmed := strings.TrimSpace(line)
			if trimmed != "" {
				if (strings.IndexByte(trimmed, '|') >= 0 && isMDTableSepLine(trimmed)) ||
					((trimmed[0] == '-' || trimmed[0] == '*' || trimmed[0] == '_') && isMDRuleLine(trimmed)) {
					goto nextLine
				}
				if strings.Contains(line, "[^") {
					line = stripMDFootnoteDefPrefix(line)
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
		s = stripMDHTMLAndAutoLinks(s)
	}
	if strings.IndexByte(s, '[') >= 0 {
		if strings.Contains(s, "![") {
			s = stripMDImages(s)
		}
		if strings.IndexByte(s, '(') >= 0 {
			s = stripMDLinks(s)
		}
		if strings.Contains(s, "[^") {
			s = stripMDFootnoteRefs(s)
		}
	}
	if strings.IndexByte(s, '`') >= 0 {
		s = stripMDInlineCode(s)
	}
	if strings.Contains(s, "***") || strings.Contains(s, "___") {
		s = stripMDDelimStarOrUnder(s, 3)
	}
	if strings.Contains(s, "**") || strings.Contains(s, "__") {
		s = stripMDDelimStarOrUnder(s, 2)
	}
	if strings.Contains(s, "~~") {
		s = stripMDDelimSingle(s, '~', 2)
	}
	if strings.Count(s, "*") >= 2 {
		s = stripMDDelimSingle(s, '*', 1)
	}
	if strings.Count(s, "_") >= 2 {
		s = stripMDItalicUnder(s)
	}
	if strings.IndexByte(s, '$') >= 0 {
		s = stripMDInlineMath(s)
	}
	if strings.IndexByte(s, '\\') >= 0 {
		s = stripMDEscapes(s)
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

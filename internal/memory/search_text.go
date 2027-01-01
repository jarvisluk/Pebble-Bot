package memory

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func toStringSet(items []string, trim bool) map[string]struct{} {
	if len(items) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(items))
	for _, item := range items {
		if trim {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
		}
		out[item] = struct{}{}
	}
	return out
}
func matchesAllTags(itemTags, reqTags []string) bool {
	if len(reqTags) == 0 {
		return true
	}
	if len(itemTags) == 0 {
		for _, want := range reqTags {
			if strings.TrimPrefix(strings.TrimSpace(want), "#") != "" {
				return false
			}
		}
		return true
	}
	if len(itemTags) <= 8 || len(reqTags) <= 2 {
		for _, want := range reqTags {
			w := strings.TrimPrefix(strings.TrimSpace(want), "#")
			if w == "" {
				continue
			}
			found := false
			for _, t := range itemTags {
				if strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(t), "#"), w) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	}
	have := make(map[string]bool, len(itemTags))
	for _, t := range itemTags {
		have[strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "#"))] = true
	}
	for _, want := range reqTags {
		if w := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(want), "#")); w != "" && !have[w] {
			return false
		}
	}
	return true
}
func isSearchTokenByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
		c == '_' || c == '-' || c == '.' || c == ':'
}

func isSearchTokenRune(r rune) bool {
	if r < utf8.RuneSelf {
		return isSearchTokenByte(byte(r))
	}
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

func trimSearchToken(f string) string {
	start := 0
	for start < len(f) {
		if c := f[start]; c < utf8.RuneSelf {
			if isSearchTokenByte(c) {
				break
			}
			start++
			continue
		}
		r, sz := utf8.DecodeRuneInString(f[start:])
		if isSearchTokenRune(r) {
			break
		}
		start += sz
	}
	end := len(f)
	for end > start {
		if c := f[end-1]; c < utf8.RuneSelf {
			if isSearchTokenByte(c) {
				break
			}
			end--
			continue
		}
		r, sz := utf8.DecodeLastRuneInString(f[start:end])
		if isSearchTokenRune(r) {
			break
		}
		end -= sz
	}
	return f[start:end]
}

// forEachSearchToken iterates cleaned whitespace-delimited search tokens in raw
// without allocating a strings.Fields slice. Stops early if fn returns false.
func forEachSearchToken(raw string, fn func(tok string) bool) {
	n := len(raw)
	i := 0
	for i < n {
		// Skip whitespace
		for i < n {
			c := raw[i]
			if c < utf8.RuneSelf {
				if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
					i++
					continue
				}
				break
			}
			r, sz := utf8.DecodeRuneInString(raw[i:])
			if unicode.IsSpace(r) {
				i += sz
				continue
			}
			break
		}
		if i >= n {
			break
		}
		start := i
		for i < n {
			c := raw[i]
			if c < utf8.RuneSelf {
				if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
					break
				}
				i++
				continue
			}
			r, sz := utf8.DecodeRuneInString(raw[i:])
			if unicode.IsSpace(r) {
				break
			}
			i += sz
		}
		if clean := trimSearchToken(raw[start:i]); clean != "" {
			if !fn(clean) {
				return
			}
		}
	}
}

func extractSearchTokens(raw string) []string {
	var tokens []string
	forEachSearchToken(raw, func(tok string) bool {
		tokens = append(tokens, tok)
		return true
	})
	return tokens
}

func writeFTSQuotedToken(b *strings.Builder, t string) {
	b.WriteByte('"')
	if strings.IndexByte(t, '"') < 0 {
		b.WriteString(t)
	} else {
		for j := 0; j < len(t); j++ {
			if t[j] == '"' {
				b.WriteString(`""`)
			} else {
				b.WriteByte(t[j])
			}
		}
	}
	b.WriteByte('"')
}

func buildFTSMatchQuery(raw, op string) string {
	var b strings.Builder
	count := 0
	forEachSearchToken(raw, func(t string) bool {
		if count == 0 {
			b.Grow(len(raw) + 16)
		} else {
			b.WriteByte(' ')
			b.WriteString(op)
			b.WriteByte(' ')
		}
		writeFTSQuotedToken(&b, t)
		count++
		return true
	})
	return b.String()
}

func buildTrigramMatchQuery(raw string) string {
	var b strings.Builder
	count := 0
	forEachSearchToken(raw, func(t string) bool {
		if utf8.RuneCountInString(t) < 3 {
			return true
		}
		if count == 0 {
			b.Grow(len(raw) + 16)
		} else {
			b.WriteString(" AND ")
		}
		writeFTSQuotedToken(&b, t)
		count++
		return true
	})
	return b.String()
}

func hasShortToken(raw string) bool {
	short := false
	forEachSearchToken(raw, func(t string) bool {
		if len(t) < 3 || utf8.RuneCountInString(t) < 3 {
			short = true
			return false
		}
		return true
	})
	return short
}
func queryNeedsTrigram(raw string) bool {
	for _, r := range raw {
		if r >= 0x80 && (unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) || unicode.Is(unicode.Thai, r)) {
			return true
		}
	}
	return false
}
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func escapeLike(s string) string {
	return likeEscaper.Replace(s)
}
func prefixColumns(cols, prefix string) string {
	parts := strings.Split(cols, ",")
	for i := range parts {
		if trimmed := strings.TrimSpace(parts[i]); trimmed != "" {
			parts[i] = prefix + trimmed
		}
	}
	return strings.Join(parts, ", ")
}
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
func buildSnippet(text, query string, maxRunes int) string {
	var lowerTokens []string
	if query != "" {
		rawToks := extractSearchTokens(query)
		if len(rawToks) > 0 {
			lowerTokens = make([]string, len(rawToks))
			for i, t := range rawToks {
				lowerTokens[i] = strings.ToLower(t)
			}
		}
	}
	return buildSnippetWithLowerTokens(text, lowerTokens, maxRunes)
}
func buildSnippetWithLowerTokens(text string, lowerTokens []string, maxRunes int) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	// Fast path: check if already single-spaced ASCII and within maxRunes.
	clean := trimmed
	isASCII := true
	needsCollapse := false
	prevSpace := false
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c >= utf8.RuneSelf {
			isASCII = false
			break
		}
		if c == ' ' {
			if prevSpace {
				needsCollapse = true
			}
			prevSpace = true
		} else if c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
			needsCollapse = true
			prevSpace = true
		} else {
			prevSpace = false
		}
	}
	if isASCII {
		if needsCollapse {
			var b strings.Builder
			growHint := len(trimmed)
			stopAt := -1
			if len(lowerTokens) == 0 && maxRunes > 0 && growHint > maxRunes+1 {
				growHint = maxRunes + 1
				stopAt = maxRunes + 1
			}
			b.Grow(growHint)
			inSpace := false
			for i := 0; i < len(trimmed); i++ {
				c := trimmed[i]
				if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
					if !inSpace && b.Len() > 0 {
						b.WriteByte(' ')
						inSpace = true
					}
				} else {
					b.WriteByte(c)
					inSpace = false
				}
				if stopAt > 0 && b.Len() >= stopAt {
					break
				}
			}
			clean = b.String()
			if clean == "" {
				return ""
			}
		}
		if len(clean) <= maxRunes {
			return clean
		}
		if len(lowerTokens) > 0 {
			for _, tok := range lowerTokens {
				if byteIdx := indexFoldASCII(clean, tok); byteIdx >= 0 {
					start := max(0, byteIdx-maxRunes/2)
					end := start + maxRunes
					if end > len(clean) {
						end = len(clean)
						start = max(0, end-maxRunes)
					}
					prefix, suffix := "", ""
					if start > 0 {
						prefix = "..."
					}
					if end < len(clean) {
						suffix = "..."
					}
					return prefix + clean[start:end] + suffix
				}
			}
		}
		return clean[:maxRunes-3] + "..."
	}
	// Single-pass Unicode whitespace collapse (avoids strings.Fields + strings.Join allocations).
	var ub strings.Builder
	if len(lowerTokens) == 0 && maxRunes > 0 {
		ub.Grow(min(len(trimmed), (maxRunes+1)*4))
		inSpace := false
		runeCount := 0
		truncated := false
		cutByte := 0
		cutLimit := max(0, maxRunes-3)
		for _, r := range trimmed {
			if unicode.IsSpace(r) {
				if !inSpace && ub.Len() > 0 {
					if runeCount == cutLimit {
						cutByte = ub.Len()
					}
					ub.WriteByte(' ')
					runeCount++
					inSpace = true
					if runeCount > maxRunes {
						truncated = true
						break
					}
				}
				continue
			}
			if runeCount == cutLimit {
				cutByte = ub.Len()
			}
			ub.WriteRune(r)
			runeCount++
			inSpace = false
			if runeCount > maxRunes {
				truncated = true
				break
			}
		}
		clean = strings.TrimRight(ub.String(), " ")
		if clean == "" {
			return ""
		}
		if !truncated {
			return clean
		}
		if cutByte > len(clean) {
			cutByte = len(clean)
		}
		return clean[:cutByte] + "..."
	}
	ub.Grow(len(trimmed))
	inSpace := false
	for _, r := range trimmed {
		if unicode.IsSpace(r) {
			if !inSpace && ub.Len() > 0 {
				ub.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		ub.WriteRune(r)
		inSpace = false
	}
	clean = strings.TrimRight(ub.String(), " ")
	if clean == "" {
		return ""
	}
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	if len(lowerTokens) > 0 {
		lowerClean := strings.ToLower(clean)
		for _, tok := range lowerTokens {
			if byteIdx := strings.Index(lowerClean, tok); byteIdx >= 0 {
				runeIdx := utf8.RuneCountInString(lowerClean[:byteIdx])
				start := max(0, runeIdx-maxRunes/2)
				end := start + maxRunes
				if end > len(runes) {
					end = len(runes)
					start = max(0, end-maxRunes)
				}
				prefix, suffix := "", ""
				if start > 0 {
					prefix = "..."
				}
				if end < len(runes) {
					suffix = "..."
				}
				return prefix + string(runes[start:end]) + suffix
			}
		}
	}
	return string(runes[:maxRunes-3]) + "..."
}

func indexFoldASCII(s, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 {
		return 0
	}
	if n > len(s) {
		return -1
	}
	first := lowerNeedle[0]
	if first >= utf8.RuneSelf {
		return -1
	}
	firstUpper := first
	if first >= 'a' && first <= 'z' {
		firstUpper = first - ('a' - 'A')
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c != first && c != firstUpper {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			sc := s[i+j]
			if sc >= 'A' && sc <= 'Z' {
				sc += 'a' - 'A'
			}
			if sc != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}
func textNgrams(s string) map[string]struct{} {
	norm := normalizeForFingerprint(s)
	if norm == "" {
		return nil
	}
	out := make(map[string]struct{})
	for _, w := range strings.Fields(norm) {
		if runes := []rune(w); hasCJKRunes(runes) {
			zzIf(len(runes) == 1, func() { out[string(runes)] = struct{}{} })
			for i := 0; i+2 <= len(runes); i++ {
				out[string(runes[i:i+2])] = struct{}{}
			}
		} else {
			out[w] = struct{}{}
		}
	}
	return out
}
func hasCJKRunes(runes []rune) bool {
	for _, r := range runes {
		if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) {
			return true
		}
	}
	return false
}
const (
	fnvOffset64 = 14695981039346656037
	fnvPrime64  = 1099511628211
)

func fnv1a64String(s string) uint64 {
	h := uint64(fnvOffset64)
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= fnvPrime64
	}
	return h
}

func fnv1a64RunePair(r0, r1 rune) uint64 {
	var buf [8]byte
	n := utf8.EncodeRune(buf[:], r0)
	if r1 != 0 {
		n += utf8.EncodeRune(buf[n:], r1)
	}
	h := uint64(fnvOffset64)
	for i := 0; i < n; i++ {
		h ^= uint64(buf[i])
		h *= fnvPrime64
	}
	return h
}

func textNgramHashes(s string) []uint64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	out := make([]uint64, 0, 32)
	out = appendTextNgramHashes(out, s)
	if len(out) <= 1 {
		return out
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func textNgramHashesPair(a, b string) []uint64 {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" {
		if b == "" {
			return nil
		}
		return textNgramHashes(b)
	}
	if b == "" {
		return textNgramHashes(a)
	}
	return textNgramHashesPairInto(make([]uint64, 0, 32), a, b)
}

func textNgramHashesPairInto(dst []uint64, a, b string) []uint64 {
	out := dst[:0]
	if a = strings.TrimSpace(a); a != "" {
		out = appendTextNgramHashes(out, a)
	}
	if b = strings.TrimSpace(b); b != "" {
		out = appendTextNgramHashes(out, b)
	}
	if len(out) <= 1 {
		return out
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func appendTextNgramHashes(out []uint64, s string) []uint64 {
	var runeScratch [32]rune
	var utf8Buf [4]byte
	i := 0
	n := len(s)
	for i < n {
		// Skip non-token characters.
		c := s[i]
		if c < utf8.RuneSelf {
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
				i++
				continue
			}
		} else {
			r, sz := utf8.DecodeRuneInString(s[i:])
			lr := unicode.ToLower(r)
			if !unicode.IsLetter(lr) && !unicode.IsNumber(lr) {
				i += sz
				continue
			}
		}

		// Accumulate one normalized word. Fast path: stay in ASCII hashing until a non-ASCII rune appears.
		h := uint64(fnvOffset64)
		wordStart := i
		hasNonASCII := false
		for i < n {
			b := s[i]
			if b < utf8.RuneSelf {
				if (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') {
					h ^= uint64(b)
					h *= fnvPrime64
					i++
					continue
				}
				if b >= 'A' && b <= 'Z' {
					h ^= uint64(b + ('a' - 'A'))
					h *= fnvPrime64
					i++
					continue
				}
				break
			}
			r, _ := utf8.DecodeRuneInString(s[i:])
			lr := unicode.ToLower(r)
			if !unicode.IsLetter(lr) && !unicode.IsNumber(lr) {
				break
			}
			hasNonASCII = true
			break
		}

		if !hasNonASCII {
			out = append(out, h)
			continue
		}

		// Non-ASCII word path: replay from wordStart into stack rune buffer.
		runes := runeScratch[:0]
		hasCJK := false
		for j := wordStart; j < n; {
			b := s[j]
			if b < utf8.RuneSelf {
				if (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') {
					runes = append(runes, rune(b))
					j++
					continue
				}
				if b >= 'A' && b <= 'Z' {
					runes = append(runes, rune(b+('a'-'A')))
					j++
					continue
				}
				i = j
				break
			}
			r, sz := utf8.DecodeRuneInString(s[j:])
			lr := unicode.ToLower(r)
			if !unicode.IsLetter(lr) && !unicode.IsNumber(lr) {
				i = j
				break
			}
			if (lr >= 0x4E00 && lr <= 0x9FFF) || (lr >= 0x3400 && lr <= 0x4DBF) {
				hasCJK = true
			}
			runes = append(runes, lr)
			j += sz
			i = j
		}
		if hasCJK {
			if len(runes) == 1 {
				out = append(out, fnv1a64RunePair(runes[0], 0))
			}
			for k := 0; k+2 <= len(runes); k++ {
				out = append(out, fnv1a64RunePair(runes[k], runes[k+1]))
			}
		} else {
			wh := uint64(fnvOffset64)
			for _, r := range runes {
				m := utf8.EncodeRune(utf8Buf[:], r)
				for bIdx := 0; bIdx < m; bIdx++ {
					wh ^= uint64(utf8Buf[bIdx])
					wh *= fnvPrime64
				}
			}
			out = append(out, wh)
		}
	}
	return out
}

func jaccardHashes(a, b []uint64) float64 {
	la, lb := len(a), len(b)
	if la == 0 || lb == 0 {
		return 0
	}
	inter := 0
	i, j := 0, 0
	for i < la && j < lb {
		va, vb := a[i], b[j]
		if va == vb {
			inter++
			i++
			j++
		} else if va < vb {
			i++
		} else {
			j++
		}
	}
	return float64(inter) / float64(la+lb-inter)
}

func jaccardSets(a, b map[string]struct{}) float64 {
	return jaccardSetsAtLeast(a, b, 0)
}
func jaccardSetsAtLeast(a, b map[string]struct{}, minSim float64) float64 {
	la, lb := len(a), len(b)
	if la == 0 || lb == 0 {
		return 0
	}
	small, large := a, b
	if la > lb {
		small, large = b, a
		la, lb = lb, la
	}
	if minSim > 0 && float64(la) < minSim*float64(lb) {
		return 0
	}
	inter := 0
	for k := range small {
		if _, ok := large[k]; ok {
			inter++
		}
	}
	return float64(inter) / float64(la+lb-inter)
}

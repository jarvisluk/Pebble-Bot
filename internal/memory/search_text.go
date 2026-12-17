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
func extractSearchTokens(raw string) []string {
	var tokens []string
	for _, f := range strings.Fields(strings.TrimSpace(raw)) {
		clean := strings.TrimFunc(f, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '_' && r != '-' && r != '.' && r != ':'
		})
		zzIf(clean != "", func() { tokens = append(tokens, clean) })
	}
	return tokens
}
func buildFTSMatchQuery(raw, op string) string {
	tokens := extractSearchTokens(raw)
	if len(tokens) == 0 {
		return ""
	}
	parts := make([]string, len(tokens))
	for i, t := range tokens {
		parts[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
	}
	return strings.Join(parts, " "+op+" ")
}
func buildTrigramMatchQuery(raw string) string {
	var parts []string
	for _, t := range extractSearchTokens(raw) {
		zzIf(utf8.RuneCountInString(t) >= 3, func() { parts = append(parts, `"`+strings.ReplaceAll(t, `"`, `""`)+`"`) })
	}
	return strings.Join(parts, " AND ")
}
func hasShortToken(raw string) bool {
	for _, t := range extractSearchTokens(raw) {
		if utf8.RuneCountInString(t) < 3 {
			return true
		}
	}
	return false
}
func queryNeedsTrigram(raw string) bool {
	for _, r := range raw {
		if r >= 0x80 && (unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) || unicode.Is(unicode.Thai, r)) {
			return true
		}
	}
	return false
}
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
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
	if isASCII && !needsCollapse && len(trimmed) <= maxRunes {
		return trimmed
	}
	if !isASCII || needsCollapse {
		clean = strings.Join(strings.Fields(trimmed), " ")
		if clean == "" {
			return ""
		}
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
				zzIf(start > 0, func() { prefix = "..." })
				zzIf(end < len(runes), func() { suffix = "..." })
				return prefix + string(runes[start:end]) + suffix
			}
		}
	}
	return string(runes[:maxRunes-3]) + "..."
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
	norm := normalizeForFingerprint(s)
	if norm == "" {
		return nil
	}
	out := make([]uint64, 0, 32)
	for _, w := range strings.Fields(norm) {
		if runes := []rune(w); hasCJKRunes(runes) {
			if len(runes) == 1 {
				out = append(out, fnv1a64RunePair(runes[0], 0))
			}
			for i := 0; i+2 <= len(runes); i++ {
				out = append(out, fnv1a64RunePair(runes[i], runes[i+1]))
			}
		} else {
			out = append(out, fnv1a64String(w))
		}
	}
	if len(out) <= 1 {
		return out
	}
	slices.Sort(out)
	return slices.Compact(out)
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

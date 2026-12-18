package push

import (
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"
)

func r15BuildAPNsHeadersBefore(authHeader string, pushType PushType, topic, priorityStr, collapseID string) http.Header {
	h := make(http.Header)
	h.Set("Authorization", authHeader)
	h.Set("Content-Type", "application/json")
	h.Set("apns-push-type", string(pushType))
	h.Set("apns-topic", topic)
	h.Set("apns-priority", priorityStr)
	if collapseID != "" {
		h.Set("apns-collapse-id", collapseID)
	}
	return h
}

func r15LatexToPlainBefore(expr string) string {
	if expr = strings.TrimSpace(expr); expr == "" {
		return ""
	}
	expr = truncateUTF8Bytes(expr, maxPreviewInputBytes)
	r := []rune(expr)
	if len(r) > maxLatexInputRunes {
		r = r[:maxLatexInputRunes]
	}
	var b strings.Builder
	b.Grow(min(len(expr), maxLatexOutputBytes))
	r15LatexToPlainSliceBefore(r, 0, &b, maxLatexOutputBytes)
	return strings.TrimSpace(b.String())
}

func r15ReadLatexGroupBoundsBefore(r []rune, pos int) (start, end, next int) {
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
			if e == pos+1 && e < len(r) {
				e++
			}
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

func r15LatexToPlainSliceBefore(r []rune, depth int, b *strings.Builder, maxOut int) {
	if b.Len() >= maxOut || len(r) == 0 {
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
				s1, e1, next1 := r15ReadLatexGroupBoundsBefore(r, i)
				s2, e2, next2 := r15ReadLatexGroupBoundsBefore(r, next1)
				i = next2
				var sb1, sb2 strings.Builder
				r15LatexToPlainSliceBefore(r[s1:e1], depth+1, &sb1, maxOut-b.Len())
				writeBoundedString(b, wrapMathArgIfComplex(strings.TrimSpace(sb1.String())), maxOut)
				writeBoundedRune(b, '/', maxOut)
				r15LatexToPlainSliceBefore(r[s2:e2], depth+1, &sb2, maxOut-b.Len())
				writeBoundedString(b, wrapMathArgIfComplex(strings.TrimSpace(sb2.String())), maxOut)
			case "sqrt":
				s1, e1, next := r15ReadLatexGroupBoundsBefore(r, i)
				i = next
				var sb strings.Builder
				r15LatexToPlainSliceBefore(r[s1:e1], depth+1, &sb, maxOut-b.Len())
				plainArg := strings.TrimSpace(sb.String())
				writeBoundedRune(b, '√', maxOut)
				if utf8.RuneCountInString(plainArg) <= 1 {
					writeBoundedString(b, plainArg, maxOut)
				} else {
					writeBoundedRune(b, '(', maxOut)
					writeBoundedString(b, plainArg, maxOut)
					writeBoundedRune(b, ')', maxOut)
				}
			case "text", "mathrm", "mathbf", "mathit", "mathsf", "mathtt", "boldsymbol", "operatorname", "hat", "bar", "vec", "tilde":
				s1, e1, next := r15ReadLatexGroupBoundsBefore(r, i)
				i = next
				r15LatexToPlainSliceBefore(r[s1:e1], depth+1, b, maxOut)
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
			s1, e1, next := r15ReadLatexGroupBoundsBefore(r, i+1)
			i = next
			writeBoundedRune(b, ch, maxOut)
			r15LatexToPlainSliceBefore(r[s1:e1], depth+1, b, maxOut)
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

func TestR15PushEquivalence(t *testing.T) {
	gotH := buildAPNsHeaders("bearer tok", PushTypeAlert, "com.pebble.app", "10", "bot-1")
	wantH := r15BuildAPNsHeadersBefore("bearer tok", PushTypeAlert, "com.pebble.app", "10", "bot-1")
	for k, wv := range wantH {
		gv := gotH[k]
		if len(gv) != len(wv) || gv[0] != wv[0] {
			t.Fatalf("header %q mismatch: got=%v want=%v", k, gv, wv)
		}
	}

	exprs := []string{
		`\frac{\alpha + \beta}{\sqrt{x^2 + y^2}} \leq \infty`,
		`\sum_{i=1}^{n} \Delta_i \cdot \pi \approx 3.14`,
		`\text{速度} = \frac{d}{t} \, \rightarrow \, \infty`,
	}
	for _, e := range exprs {
		got := latexToPlain(e)
		want := r15LatexToPlainBefore(e)
		if got != want {
			t.Fatalf("latexToPlain(%q) = %q, want %q", e, got, want)
		}
	}
}

func BenchmarkR15_BuildAPNsHeaders_Before(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = r15BuildAPNsHeadersBefore("bearer eyJhbGciOiJFUzI1NiJ9.payload.sig", PushTypeAlert, "com.pebble.app", "10", "bot-alpha")
	}
}

func BenchmarkR15_BuildAPNsHeaders_After(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = buildAPNsHeaders("bearer eyJhbGciOiJFUzI1NiJ9.payload.sig", PushTypeAlert, "com.pebble.app", "10", "bot-alpha")
	}
}

func BenchmarkR15_LatexToPlain_Before(b *testing.B) {
	expr := `\sum_{i=1}^{n} \frac{\alpha_i + \beta_i}{\sqrt{x^2 + y^2}} \leq \infty \implies \Delta \approx 0`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r15LatexToPlainBefore(expr)
	}
}

func BenchmarkR15_LatexToPlain_After(b *testing.B) {
	expr := `\sum_{i=1}^{n} \frac{\alpha_i + \beta_i}{\sqrt{x^2 + y^2}} \leq \infty \implies \Delta \approx 0`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = latexToPlain(expr)
	}
}

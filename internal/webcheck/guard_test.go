package webcheck

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not locate repo root containing go.mod")
		}
		dir = parent
	}
}

func collectFiles(t *testing.T, root string, ext string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ext) {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	sort.Strings(out)
	return out
}

func stripCSSComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	n := len(src)
	for i := 0; i < n; i++ {
		if i+1 < n && src[i] == '/' && src[i+1] == '*' {
			i += 2
			for i < n {
				if src[i] == '\n' {
					b.WriteByte('\n')
				}
				if i+1 < n && src[i] == '*' && src[i+1] == '/' {
					i++
					break
				}
				i++
			}
			continue
		}
		b.WriteByte(src[i])
	}
	return b.String()
}

func parseTokenBlock(src string, header string) map[string]string {
	idx := strings.Index(src, header)
	if idx < 0 {
		return nil
	}
	openIdx := strings.IndexByte(src[idx:], '{')
	if openIdx < 0 {
		return nil
	}
	start := idx + openIdx + 1
	depth := 1
	end := start
	for end < len(src) && depth > 0 {
		switch src[end] {
		case '{':
			depth++
		case '}':
			depth--
		}
		end++
	}
	body := src[start : end-1]
	tokens := map[string]string{}
	declRe := regexp.MustCompile(`(--[a-zA-Z0-9_-]+)\s*:\s*([^;]+);`)
	for _, m := range declRe.FindAllStringSubmatch(body, -1) {
		tokens[m[1]] = strings.TrimSpace(m[2])
	}
	return tokens
}

func parseHexColor(s string) (r, g, b float64, ok bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return float64((v>>16)&0xff) / 255.0, float64((v>>8)&0xff) / 255.0, float64(v&0xff) / 255.0, true
}

func relativeLuminance(r, g, b float64) float64 {
	lin := func(c float64) float64 {
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

func wcagContrast(hexA, hexB string) (float64, error) {
	r1, g1, b1, ok1 := parseHexColor(hexA)
	r2, g2, b2, ok2 := parseHexColor(hexB)
	if !ok1 || !ok2 {
		return 0, fmt.Errorf("invalid hex pair: %q vs %q", hexA, hexB)
	}
	l1 := relativeLuminance(r1, g1, b1)
	l2 := relativeLuminance(r2, g2, b2)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05), nil
}

func TestWebTokensWCAGContrast(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "web/src/styles/tokens.css"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	light := parseTokenBlock(src, ":root {")
	dark := parseTokenBlock(src, `html[data-theme="dark"] {`)
	if len(light) == 0 || len(dark) == 0 {
		t.Fatalf("failed to parse light (%d) or dark (%d) token blocks", len(light), len(dark))
	}

	pairs := [][2]string{
		{"--text", "--page"},
		{"--text", "--card"},
		{"--text-2", "--page"},
		{"--text-2", "--card"},
		{"--busy-ink", "--page"},
		{"--busy-ink", "--card"},
		{"--danger", "--page"},
		{"--danger", "--card"},
		{"--pink-ink", "--pink"},
		{"--lilac-ink", "--lilac"},
		{"--sage-ink", "--sage"},
		{"--accent-text", "--accent"},
		{"--on-accent-bad", "--danger"},
		{"--stage-text", "--stage"},
		{"--stage-text", "--stage-pill"},
		{"--stage-danger-ink", "--stage-danger-bg"},
	}

	for _, mode := range []struct {
		name string
		vars map[string]string
	}{
		{"light", light},
		{"dark", dark},
	} {
		for _, pair := range pairs {
			fg, okF := mode.vars[pair[0]]
			bg, okB := mode.vars[pair[1]]
			if !okF || !okB {
				t.Errorf("%s missing token pair %s / %s", mode.name, pair[0], pair[1])
				continue
			}
			ratio, err := wcagContrast(fg, bg)
			if err != nil {
				t.Errorf("%s %s/%s: %v", mode.name, pair[0], pair[1], err)
				continue
			}
			if ratio < 4.5 {
				t.Errorf("%s contrast %s (%s) on %s (%s) = %.2f < 4.50", mode.name, pair[0], fg, pair[1], bg, ratio)
			}
		}
	}
}

func checkUndefinedCSSVars(files map[string]string) []string {
	defRe := regexp.MustCompile(`(?:^|[;{\s])(--[a-zA-Z0-9_-]+)\s*:`)
	propRe := regexp.MustCompile(`@property\s+(--[a-zA-Z0-9_-]+)`)
	varRe := regexp.MustCompile(`var\(\s*(--[a-zA-Z0-9_-]+)\s*(,|\))`)

	defined := map[string]bool{
		"--side-w":              true,
		"--bot-accent":          true,
		"--bot-accent-text":     true,
		"--bot-accent-soft":     true,
		"--bot-collab-bg-mix":   true,
		"--bot-collab-ink-mix":  true,
		"--bot-collab-ink-base": true,
		"--wails-draggable":     true,
		"--scroll-fade-t":       true,
		"--scroll-fade-b":       true,
		"--composer-h":          true,
		"--composer-fade":       true,
		"--keyboard-h":          true,
		"--cset-dir":            true,
	}

	for _, src := range files {
		clean := stripCSSComments(src)
		for _, m := range defRe.FindAllStringSubmatch(clean, -1) {
			defined[m[1]] = true
		}
		for _, m := range propRe.FindAllStringSubmatch(clean, -1) {
			defined[m[1]] = true
		}
	}

	var violations []string
	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	for _, p := range paths {
		clean := stripCSSComments(files[p])
		lines := strings.Split(clean, "\n")
		for idx, line := range lines {
			if strings.Contains(files[p], "webcheck:allow") {
				origLines := strings.Split(files[p], "\n")
				if idx < len(origLines) && strings.Contains(origLines[idx], "webcheck:allow") {
					continue
				}
			}
			for _, m := range varRe.FindAllStringSubmatch(line, -1) {
				if m[2] == "," {
					continue
				}
				if !defined[m[1]] {
					violations = append(violations, fmt.Sprintf("%s:%d: undefined CSS var %s", p, idx+1, m[1]))
				}
			}
		}
	}
	return violations
}

func TestWebCSSNoUndefinedVars(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	cssPaths := collectFiles(t, filepath.Join(root, "web/src/styles"), ".css")
	files := map[string]string{}
	for _, p := range cssPaths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		files[rel] = string(b)
	}
	if v := checkUndefinedCSSVars(files); len(v) > 0 {
		t.Fatalf("undefined CSS variables:\n%s", strings.Join(v, "\n"))
	}
}

func checkCSSHardcodedHexAndPxFont(files map[string]string) []string {
	hexRe := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	pxFontRe := regexp.MustCompile(`font-size\s*:\s*\d+(?:\.\d+)?px\b`)
	busyTextRe := regexp.MustCompile(`(?:^|[;{])\s*color\s*:\s*(?:color-mix\([^;]*var\(--busy\)|var\(--busy\)\s*[;}])`)
	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var violations []string
	for _, p := range paths {
		if strings.HasSuffix(p, "tokens.css") {
			continue
		}
		origLines := strings.Split(files[p], "\n")
		cleanLines := strings.Split(stripCSSComments(files[p]), "\n")
		inMask := false
		for idx, line := range cleanLines {
			if idx < len(origLines) && strings.Contains(origLines[idx], "webcheck:allow") {
				continue
			}
			if strings.Contains(line, "mask-image") {
				inMask = true
			}
			if !(inMask && strings.Contains(line, "#000")) {
				if m := hexRe.FindString(line); m != "" {
					violations = append(violations, fmt.Sprintf("%s:%d: hardcoded hex %s", p, idx+1, m))
				}
			}
			if inMask && strings.Contains(line, ";") {
				inMask = false
			}
			if m := pxFontRe.FindString(line); m != "" {
				violations = append(violations, fmt.Sprintf("%s:%d: hardcoded pixel %s", p, idx+1, m))
			}
			if busyTextRe.MatchString(line) {
				violations = append(violations, fmt.Sprintf("%s:%d: text color uses var(--busy) instead of var(--busy-ink)", p, idx+1))
			}
		}
	}
	return violations
}

func TestWebCSSNoHardcodedHexOrPxFontSize(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	cssPaths := collectFiles(t, filepath.Join(root, "web/src/styles"), ".css")
	files := map[string]string{}
	for _, p := range cssPaths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		files[rel] = string(b)
	}
	if v := checkCSSHardcodedHexAndPxFont(files); len(v) > 0 {
		t.Fatalf("CSS token/typography violations:\n%s", strings.Join(v, "\n"))
	}
}

func checkTSXStaticInlineStyle(files map[string]string) []string {
	inlineRe := regexp.MustCompile(`style=\{\{([^}]*)\}\}`)
	hexRe := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	staticPropRe := regexp.MustCompile(`\b(?:fontSize|padding|margin)\s*:\s*(?:\d+|['"][^'"]+['"])`)

	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var violations []string
	for _, p := range paths {
		src := files[p]
		for _, m := range inlineRe.FindAllStringSubmatchIndex(src, -1) {
			ln := strings.Count(src[:m[0]], "\n") + 1
			lineStart := strings.LastIndexByte(src[:m[0]], '\n') + 1
			lineEnd := strings.IndexByte(src[m[0]:], '\n')
			if lineEnd < 0 {
				lineEnd = len(src)
			} else {
				lineEnd += m[0]
			}
			if strings.Contains(src[lineStart:lineEnd], "webcheck:allow") {
				continue
			}
			body := src[m[2]:m[3]]
			if hexRe.MatchString(body) || staticPropRe.MatchString(body) {
				violations = append(violations, fmt.Sprintf("%s:%d: static inline style literal %q", p, ln, strings.TrimSpace(body)))
			}
		}
	}
	return violations
}

func TestWebTSXNoStaticInlineLayoutStyle(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	tsxPaths := collectFiles(t, filepath.Join(root, "web/src"), ".tsx")
	files := map[string]string{}
	for _, p := range tsxPaths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		files[rel] = string(b)
	}
	if v := checkTSXStaticInlineStyle(files); len(v) > 0 {
		t.Fatalf("static TSX inline style violations:\n%s", strings.Join(v, "\n"))
	}
}

func checkCSSFocusAndMotion(files map[string]string) []string {
	var violations []string
	prim, ok := files["web/src/styles/primitives.css"]
	if !ok {
		for k, v := range files {
			if strings.HasSuffix(k, "primitives.css") {
				prim = v
				ok = true
				break
			}
		}
	}
	if ok {
		if !strings.Contains(prim, ":focus-visible") {
			violations = append(violations, "primitives.css missing global :focus-visible rule")
		}
		for _, req := range []string{"prefers-reduced-motion", ".shimmer", ".live-turn-dot", ".av .busy", ".msg.hit-flash"} {
			if !strings.Contains(prim, req) {
				violations = append(violations, fmt.Sprintf("primitives.css prefers-reduced-motion missing %s", req))
			}
		}
	}

	ruleRe := regexp.MustCompile(`([^{}@]+)\{([^{}]*)\}`)
	outlineNoneRe := regexp.MustCompile(`outline\s*:\s*(?:none|0)\b`)
	hasFocusSel := regexp.MustCompile(`:focus-visible`)

	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	for _, p := range paths {
		src := stripCSSComments(files[p])
		lines := strings.Split(files[p], "\n")
		for _, m := range ruleRe.FindAllStringSubmatchIndex(src, -1) {
			sel := strings.TrimSpace(src[m[2]:m[3]])
			body := src[m[4]:m[5]]
			if !outlineNoneRe.MatchString(body) {
				continue
			}
			ln := strings.Count(src[:m[0]], "\n") + 1
			if ln-1 < len(lines) && strings.Contains(lines[ln-1], "webcheck:allow") {
				continue
			}
			if strings.Contains(sel, ":not(:focus-visible)") || strings.Contains(sel, ":focus-visible") {
				continue
			}
			lastTok := sel
			if parts := strings.Fields(sel); len(parts) > 0 {
				lastTok = strings.Split(parts[len(parts)-1], ",")[0]
			}
			parentWrapped := false
			if hasFocusSel.MatchString(src) {
				for _, wrap := range []string{".composer:has(", ".chat-search-field:has(", ".search:has(", ".cset-search:has(", ".mpick:has(", ".d-type-pop:has(", ".stage-screen-tile:has("} {
					if strings.Contains(src, wrap) && strings.Contains(lastTok, "input") || strings.Contains(src, wrap) && (strings.Contains(sel, "textarea") || strings.Contains(sel, ".mpick-btn") || strings.Contains(sel, ".stage-screen-open")) {
						parentWrapped = true
						break
					}
				}
			}
			if !parentWrapped {
				violations = append(violations, fmt.Sprintf("%s:%d: selector %q sets outline: none without :focus-visible handling", p, ln, sel))
			}
		}
	}
	return violations
}

func TestWebCSSFocusVisibilityAndReducedMotion(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	cssPaths := collectFiles(t, filepath.Join(root, "web/src/styles"), ".css")
	files := map[string]string{}
	for _, p := range cssPaths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		files[rel] = string(b)
	}
	if v := checkCSSFocusAndMotion(files); len(v) > 0 {
		t.Fatalf("focus/reduced-motion violations:\n%s", strings.Join(v, "\n"))
	}
}

func checkWebTargetSizes(files map[string]string) []string {
	var violations []string
	prim := ""
	for k, v := range files {
		if strings.HasSuffix(k, "primitives.css") {
			prim = v
			break
		}
	}
	if prim != "" {
		if !strings.Contains(prim, "@media (max-width: 820px), (pointer: coarse)") || !strings.Contains(prim, "44px") {
			violations = append(violations, "primitives.css missing @media (max-width: 820px), (pointer: coarse) 44px touch targets")
		}
	}

	targetSels := []string{
		".att-rm",
		".chat-search-clear",
		".cset-search-clear",
		".stage-tab-close",
		".tree-toggle",
		".stage-icon-btn",
		".stage-tab-add",
		".btn",
		".icon-btn",
		".ghost",
		".send",
		".composer-plus",
		".jump-latest",
		".subchat-copy-btn",
		".stage-layout-seg button",
	}

	ruleRe := regexp.MustCompile(`([^{}@]+)\{([^{}]*)\}`)
	dimRe := regexp.MustCompile(`\b(?:width|height|min-width|min-height)\s*:\s*(\d+)px\b`)

	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	for _, p := range paths {
		clean := stripCSSComments(files[p])
		origLines := strings.Split(files[p], "\n")
		for _, m := range ruleRe.FindAllStringSubmatchIndex(clean, -1) {
			sel := strings.TrimSpace(clean[m[2]:m[3]])
			body := clean[m[4]:m[5]]
			if strings.Contains(sel, "svg") || strings.Contains(sel, "::before") || strings.Contains(sel, "::after") {
				continue
			}
			ln := strings.Count(clean[:m[0]], "\n") + 1
			if ln-1 < len(origLines) && strings.Contains(origLines[ln-1], "webcheck:allow") {
				continue
			}
			matchedTarget := false
			for _, sPart := range strings.Split(sel, ",") {
				sTrim := strings.TrimSpace(sPart)
				for _, ts := range targetSels {
					if sTrim == ts || strings.HasSuffix(sTrim, " "+ts) || strings.HasSuffix(sTrim, ">"+ts) {
						matchedTarget = true
						break
					}
				}
				if matchedTarget {
					break
				}
			}
			if !matchedTarget {
				continue
			}
			for _, dm := range dimRe.FindAllStringSubmatch(body, -1) {
				val, err := strconv.Atoi(dm[1])
				if err == nil && val > 0 && val < 24 {
					violations = append(violations, fmt.Sprintf("%s:%d: interactive target %q sets sub-24px size %spx", p, ln, sel, dm[1]))
				}
			}
		}
	}
	return violations
}

func TestWebInteractiveTargetSizes(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	cssPaths := collectFiles(t, filepath.Join(root, "web/src/styles"), ".css")
	files := map[string]string{}
	for _, p := range cssPaths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		files[rel] = string(b)
	}
	if v := checkWebTargetSizes(files); len(v) > 0 {
		t.Fatalf("interactive target size violations:\n%s", strings.Join(v, "\n"))
	}
}

type jsxTag struct {
	name        string
	attrs       string
	line        int
	isClose     bool
	selfClosing bool
}

func scanTSXTags(src string) []jsxTag {
	var tags []jsxTag
	n := len(src)
	i := 0
	line := 1
	inJSXText := false

	skipString := func(q byte) {
		i++
		for i < n {
			c := src[i]
			if c == '\n' {
				line++
			}
			if c == '\\' {
				i += 2
				continue
			}
			if c == q {
				i++
				return
			}
			i++
		}
	}

	skipComment := func() bool {
		if i+1 >= n {
			return false
		}
		if src[i] == '/' && src[i+1] == '/' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			return true
		}
		if src[i] == '/' && src[i+1] == '*' {
			i += 2
			for i < n {
				if src[i] == '\n' {
					line++
				}
				if i+1 < n && src[i] == '*' && src[i+1] == '/' {
					i += 2
					return true
				}
				i++
			}
			return true
		}
		return false
	}

	targetTags := map[string]bool{
		"button":   true,
		"div":      true,
		"input":    true,
		"textarea": true,
		"select":   true,
		"img":      true,
		"label":    true,
	}
	_ = inJSXText

	for i < n {
		c := src[i]
		if c == '\n' {
			line++
			i++
			continue
		}
		if c == '"' || c == '\'' || c == '`' {
			skipString(c)
			continue
		}
		if skipComment() {
			continue
		}
		if c != '<' {
			i++
			continue
		}

		if i+1 < n && src[i+1] == '/' {
			j := i + 2
			for j < n && ((src[j] >= 'a' && src[j] <= 'z') || (src[j] >= 'A' && src[j] <= 'Z') || (src[j] >= '0' && src[j] <= '9')) {
				j++
			}
			name := src[i+2 : j]
			if targetTags[name] && j < n && (src[j] == '>' || src[j] == ' ' || src[j] == '\t' || src[j] == '\n') {
				k := j
				for k < n && src[k] != '>' {
					if src[k] == '\n' {
						line++
					}
					k++
				}
				tags = append(tags, jsxTag{name: name, line: line, isClose: true})
				if k < n {
					i = k + 1
				} else {
					i = k
				}
				continue
			}
			i++
			continue
		}

		j := i + 1
		for j < n && ((src[j] >= 'a' && src[j] <= 'z') || (src[j] >= 'A' && src[j] <= 'Z') || (src[j] >= '0' && src[j] <= '9')) {
			j++
		}
		name := src[i+1 : j]
		if !targetTags[name] || j >= n || (src[j] != '>' && src[j] != ' ' && src[j] != '\t' && src[j] != '\n' && src[j] != '\r' && src[j] != '/') {
			i++
			continue
		}
		if i > 0 {
			prev := src[i-1]
			if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') || prev == '_' {
				i++
				continue
			}
		}

		startLine := line
		attrStart := j
		k := j
		braceDepth := 0
		for k < n {
			ch := src[k]
			if ch == '\n' {
				line++
				k++
				continue
			}
			if ch == '"' || ch == '\'' || ch == '`' {
				q := ch
				k++
				for k < n {
					if src[k] == '\n' {
						line++
					}
					if src[k] == '\\' {
						k += 2
						continue
					}
					if src[k] == q {
						k++
						break
					}
					k++
				}
				continue
			}
			if ch == '{' {
				braceDepth++
				k++
				continue
			}
			if ch == '}' {
				if braceDepth > 0 {
					braceDepth--
				}
				k++
				continue
			}
			if braceDepth == 0 && ch == '>' {
				selfClosing := k > attrStart && src[k-1] == '/'
				rawAttrs := src[attrStart:k]
				if selfClosing {
					rawAttrs = strings.TrimSuffix(rawAttrs, "/")
				}
				tags = append(tags, jsxTag{
					name:        name,
					attrs:       rawAttrs,
					line:        startLine,
					selfClosing: selfClosing,
				})
				i = k + 1
				break
			}
			k++
		}
		if k >= n {
			i = n
		}
	}
	return tags
}

func checkTSXSemanticsAndAria(files map[string]string) []string {
	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var violations []string
	for _, p := range paths {
		src := files[p]
		lines := strings.Split(src, "\n")
		tags := scanTSXTags(src)
		btnDepth := 0
		labelDepth := 0
		divStack := []bool{}

		for _, tg := range tags {
			if tg.line-1 >= 0 && tg.line-1 < len(lines) && strings.Contains(lines[tg.line-1], "webcheck:allow") {
				continue
			}
			switch tg.name {
			case "label":
				if tg.isClose {
					if labelDepth > 0 {
						labelDepth--
					}
				} else if !tg.selfClosing {
					labelDepth++
				}
			case "button":
				if tg.isClose {
					if btnDepth > 0 {
						btnDepth--
					}
				} else {
					if btnDepth > 0 {
						violations = append(violations, fmt.Sprintf("%s:%d: nested <button> inside <button>", p, tg.line))
					}
					for _, isRoleBtn := range divStack {
						if isRoleBtn {
							violations = append(violations, fmt.Sprintf("%s:%d: <button> nested inside <div role=\"button\">", p, tg.line))
							break
						}
					}
					if !tg.selfClosing {
						btnDepth++
					}
				}
			case "div":
				if tg.isClose {
					if len(divStack) > 0 {
						divStack = divStack[:len(divStack)-1]
					}
				} else {
					isRoleBtn := strings.Contains(tg.attrs, `role="button"`)
					if !tg.selfClosing {
						divStack = append(divStack, isRoleBtn)
					}
					if strings.Contains(tg.attrs, "dlg-wrap") || strings.Contains(tg.attrs, "img-lightbox") || strings.Contains(tg.attrs, "subchat-sheet-shade") {
						if !strings.Contains(tg.attrs, `role="dialog"`) {
							violations = append(violations, fmt.Sprintf("%s:%d: dialog container missing role=\"dialog\"", p, tg.line))
						}
						if !strings.Contains(tg.attrs, `aria-modal="true"`) {
							violations = append(violations, fmt.Sprintf("%s:%d: modal container missing aria-modal=\"true\"", p, tg.line))
						}
						if !strings.Contains(tg.attrs, "aria-label=") && !strings.Contains(tg.attrs, "aria-labelledby=") {
							violations = append(violations, fmt.Sprintf("%s:%d: modal container missing aria-label or aria-labelledby", p, tg.line))
						}
					}
				}
			case "input", "textarea", "select":
				if tg.isClose {
					continue
				}
				if strings.Contains(tg.attrs, `type="hidden"`) || regexp.MustCompile(`(?:\s|^)hidden(?:[\s=]|$)`).MatchString(tg.attrs) {
					continue
				}
				if labelDepth > 0 {
					continue
				}
				if strings.Contains(tg.attrs, "aria-label=") || strings.Contains(tg.attrs, "aria-labelledby=") || strings.Contains(tg.attrs, "id=") {
					continue
				}
				violations = append(violations, fmt.Sprintf("%s:%d: <%s> missing accessible name (aria-label, aria-labelledby, id, or enclosing <label>)", p, tg.line, tg.name))
			case "img":
				if tg.isClose {
					continue
				}
				if !strings.Contains(tg.attrs, "alt=") {
					violations = append(violations, fmt.Sprintf("%s:%d: <img> missing alt attribute", p, tg.line))
				}
			}
		}
	}
	return violations
}

func TestWebSemanticsAndAria(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	tsxPaths := collectFiles(t, filepath.Join(root, "web/src"), ".tsx")
	files := map[string]string{}
	for _, p := range tsxPaths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		files[rel] = string(b)
	}
	if v := checkTSXSemanticsAndAria(files); len(v) > 0 {
		t.Fatalf("HTML5/WAI-ARIA violations:\n%s", strings.Join(v, "\n"))
	}
}

func TestWebMacShellConsistency(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)

	macShellBytes, err := os.ReadFile(filepath.Join(root, "web/src/lib/macShell.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(macShellBytes), ".stage-topbar") {
		t.Error("web/src/lib/macShell.ts inBar selector missing .stage-topbar")
	}

	dragBarBytes, err := os.ReadFile(filepath.Join(root, "web/src/components/DragBar.tsx"))
	if err != nil {
		t.Fatal(err)
	}
	dragBar := string(dragBarBytes)
	if !strings.Contains(dragBar, "bothubDrag") {
		t.Error("web/src/components/DragBar.tsx missing bothubDrag fallback")
	}
	if !strings.Contains(dragBar, `aria-hidden="true"`) {
		t.Error("web/src/components/DragBar.tsx missing aria-hidden=\"true\"")
	}

	unboxBytes, err := os.ReadFile(filepath.Join(root, "web/src/styles/features/unbox.css"))
	if err != nil {
		t.Fatal(err)
	}
	unbox := string(unboxBytes)
	if strings.Contains(unbox, "left: 76px") || !strings.Contains(unbox, "left: 84px") {
		t.Error("web/src/styles/features/unbox.css .dsetup-drag must use left: 84px (not 76px)")
	}
	if !strings.Contains(unbox, "html:not(.mac-app) .dsetup-drag") {
		t.Error("web/src/styles/features/unbox.css must hide .dsetup-drag outside html.mac-app")
	}

	layoutBytes, err := os.ReadFile(filepath.Join(root, "web/src/styles/layout.css"))
	if err != nil {
		t.Fatal(err)
	}
	layout := string(layoutBytes)
	for _, req := range []string{"html.mac-app .dlg-wrap", "html.mac-app .dsetup-page", "html.mac-app .img-lightbox", "52px"} {
		if !strings.Contains(layout, req) {
			t.Errorf("web/src/styles/layout.css missing %q", req)
		}
	}

	themeInitBytes, err := os.ReadFile(filepath.Join(root, "web/public/assets/theme-init.js"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(themeInitBytes), "bothub.accent") {
		t.Error("web/public/assets/theme-init.js still reads dead bothub.accent")
	}
}

func TestWebCheckMatchersCatchRegressions(t *testing.T) {
	t.Parallel()

	if v := checkUndefinedCSSVars(map[string]string{
		"a.css": `.x { color: var(--not-defined); }`,
	}); len(v) == 0 {
		t.Error("expected undefined CSS var to fail")
	}

	if v := checkCSSHardcodedHexAndPxFont(map[string]string{
		"a.css": `.x { color: #123456; font-size: 11px; }`,
		"b.css": `.y { color: var(--busy); }`,
	}); len(v) < 3 {
		t.Errorf("expected hex, px font-size, and busy color violations, got: %v", v)
	}

	if v := checkTSXStaticInlineStyle(map[string]string{
		"A.tsx": `export const A = () => <div style={{ color: '#fff', fontSize: 12 }} />;`,
	}); len(v) == 0 {
		t.Error("expected static TSX inline style to fail")
	}

	if v := checkCSSFocusAndMotion(map[string]string{
		"a.css": `.btn-x { outline: none; }`,
	}); len(v) == 0 {
		t.Error("expected bare outline: none to fail")
	}

	if v := checkWebTargetSizes(map[string]string{
		"a.css": `.att-rm { width: 18px; height: 18px; }`,
	}); len(v) == 0 {
		t.Error("expected sub-24px target size to fail")
	}

	if v := checkTSXSemanticsAndAria(map[string]string{
		"NestedBtn.tsx":  `const A = () => <button type="button" onClick={() => 1}><button type="button">x</button></button>;`,
		"DivBtnNest.tsx": `const B = () => <div role="button"><button type="button">x</button></div>;`,
		"BadModal.tsx":   `const C = () => <div className="dlg-wrap open" onMouseDown={() => 1} />;`,
		"BadInput.tsx":   `const D = () => <input type="text" placeholder="name" />;`,
		"BadImg.tsx":     `const E = () => <img src="/x.png" />;`,
	}); len(v) < 5 {
		t.Errorf("expected all 5 TSX semantics checks to fail, got: %v", v)
	}
}

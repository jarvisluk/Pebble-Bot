package nativecheck

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	reAndroidInteractiveCtrl = regexp.MustCompile(`\b(?:FilledIconButton|OutlinedIconButton|FilledTonalIconButton|IconButton|OutlinedButton|FilledTonalButton|ElevatedButton|Button|TextButton|FilterChip|AssistChip|InputChip|SuggestionChip|SmallFloatingActionButton|FloatingActionButton|SegmentedButton)\s*\(`)
	reAndroidScaleShrink     = regexp.MustCompile(`\.scale\s*\(\s*(0\.[0-9]+)f?`)
	reAndroidLocalMinSize    = regexp.MustCompile(`\bLocalMinimumInteractiveComponentSize\b`)
	reAndroidClickChain      = regexp.MustCompile(`\.(?:clickable|combinedClickable|selectable)\b`)
	reAndroidDPDim           = regexp.MustCompile(`\.(?:size|width|height)\s*\(\s*([0-9]+(?:\.[0-9]+)?)\.dp`)
	reAndroidHeightInMin     = regexp.MustCompile(`\.heightIn\s*\(\s*min\s*=\s*([0-9]+(?:\.[0-9]+)?)\.dp`)
	reAndroidHexColor        = regexp.MustCompile(`\bColor\s*\(\s*0x[0-9a-fA-F]{6,8}\s*\)`)
	reAndroidAccentWhite     = regexp.MustCompile(`if\s*\([^)]*accent[^)]*\)\s*Color\.White\b`)
	reAndroidFABOrIconBtn    = regexp.MustCompile(`\b(?:FilledIconButton|OutlinedIconButton|FilledTonalIconButton|IconButton|SmallFloatingActionButton|FloatingActionButton)\s*\(`)
	reAndroidDeprecatedClip  = regexp.MustCompile(`\bLocalClipboardManager\b`)
	reAndroidDeprecatedDiv   = regexp.MustCompile(`(^|[^A-Za-z0-9_])Divider\s*\(`)
	reAndroidModalSheet      = regexp.MustCompile(`\bModalBottomSheet\s*\(`)
	reAndroidTextFieldCall   = regexp.MustCompile(`\b(?:Outlined|Basic)?TextField\s*\(`)
	reAndroidScaffoldCall    = regexp.MustCompile(`\bScaffold\s*\(`)
	reAndroidKtToken         = regexp.MustCompile(`^\s*(?:val\s+)?([a-zA-Z0-9_]+)(?:\s*:\s*Color)?\s*=\s*colorFromHex\s*\(\s*"(#[0-9a-fA-F]{6})"\s*\)`)
	reAndroidKtBotColors     = regexp.MustCompile(`val\s+BotColors\s*=\s*listOf\s*\(([^)]+)\)`)
	reAndroidKtPebbleHex     = regexp.MustCompile(`const\s+val\s+PEBBLE_COLOR_HEX\s*=\s*"(#[0-9a-fA-F]{6})"`)
)

func androidUIWalk(t *testing.T, root string) []string {
	t.Helper()
	files := walkSourceFiles(t, root, "apps/android/app/src/main/java/ai/pebble/android/ui", ".kt")
	files = append(files, walkSourceFiles(t, root, "apps/android/app/src/main/java/ai/pebble/android/voice", ".kt")...)
	return files
}
func checkAndroidNoShrunkenInteractiveControls(rel, src string) []string {
	if !strings.Contains(src, "LocalMinimumInteractiveComponentSize") && !strings.Contains(src, ".scale") && !strings.Contains(src, ".dp") {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	clean := strings.Join(lines, "\n")
	var violations []string
	for i, line := range lines {
		if strings.Contains(line, "LocalMinimumInteractiveComponentSize") && reAndroidLocalMinSize.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: forbidden LocalMinimumInteractiveComponentSize override: %s", rel, i+1, strings.TrimSpace(line)))
		}
		if strings.Contains(line, ".scale") && strings.Contains(line, "Modifier") {
			if m := reAndroidScaleShrink.FindStringSubmatch(line); len(m) == 2 {
				if v, err := strconv.ParseFloat(m[1], 64); err == nil && v < 1.0 {
					violations = append(violations, fmt.Sprintf("%s:%d: shrunken Modifier.scale(%.2f) below 1.0: %s", rel, i+1, v, strings.TrimSpace(line)))
				}
			}
		}
	}
	for _, loc := range reAndroidInteractiveCtrl.FindAllStringIndex(clean, -1) {
		openIdx := loc[1] - 1
		closeIdx := parenMatchEnd(clean, openIdx)
		if closeIdx == -1 {
			continue
		}
		call := clean[loc[0] : closeIdx+1]
		for _, m := range reAndroidDPDim.FindAllStringSubmatch(call, -1) {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil && v < 48 {
				lineNum := strings.Count(clean[:loc[0]], "\n") + 1
				violations = append(violations, fmt.Sprintf("%s:%d: Material 3 interactive control sized below 48.dp (%.0f.dp); allow M3 minimum touch target or size inner icon instead", rel, lineNum, v))
				break
			}
		}
	}
	return violations
}
func checkAndroidNoTinyClickableBox(rel, src string) []string {
	if !strings.Contains(src, "Modifier") || (!strings.Contains(src, "clickable") && !strings.Contains(src, "selectable")) {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !strings.Contains(line, "Modifier") {
			continue
		}
		chain := extractModifierChain(lines, i)
		if !reAndroidClickChain.MatchString(chain) {
			continue
		}
		for _, m := range reAndroidDPDim.FindAllStringSubmatch(chain, -1) {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil && v < 48 {
				violations = append(violations, fmt.Sprintf("%s:%d: clickable/selectable modifier constrained below 48.dp (%.0f.dp); wrap inner visual in 48.dp hit target", rel, i+1, v))
				break
			}
		}
		for _, m := range reAndroidHeightInMin.FindAllStringSubmatch(chain, -1) {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil && v < 48 {
				violations = append(violations, fmt.Sprintf("%s:%d: clickable/selectable modifier heightIn(min = %.0f.dp) below 48.dp; raise minimum touch target to >= 48.dp", rel, i+1, v))
				break
			}
		}
	}
	return violations
}
func extractModifierChain(lines []string, start int) string {
	var b strings.Builder
	b.WriteString(lines[start])
	for j := start + 1; j < len(lines) && j <= start+18; j++ {
		if tr := strings.TrimSpace(lines[j]); tr == "" || strings.HasPrefix(tr, ".") || strings.HasPrefix(tr, ")") || strings.HasPrefix(tr, "selected =") || strings.HasPrefix(tr, "role =") || strings.HasPrefix(tr, "onClick =") || strings.HasPrefix(tr, "indication =") || strings.HasPrefix(tr, "interactionSource =") {
			b.WriteByte('\n')
			b.WriteString(lines[j])
			continue
		}
		if strings.HasSuffix(strings.TrimSpace(lines[j-1]), "{") {
			if end := braceBlockEnd(lines, j-1); end > j-1 && end <= start+18 {
				for k := j; k <= end; k++ {
					b.WriteByte('\n')
					b.WriteString(lines[k])
				}
				j = end
				continue
			}
		}
		break
	}
	return b.String()
}
func checkAndroidNoHardcodedColorLiterals(rel, src string) []string {
	if !strings.Contains(src, "Color") {
		return nil
	}
	isThemeOrAvatar := rel == "apps/android/app/src/main/java/ai/pebble/android/ui/theme/Theme.kt" ||
		rel == "apps/android/app/src/main/java/ai/pebble/android/ui/theme/BotAvatar.kt" ||
		rel == "apps/android/app/src/main/java/ai/pebble/android/ui/theme/PebbleDesignTokens.kt"
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !isThemeOrAvatar && reAndroidHexColor.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: hardcoded Color(0x...) literal (use LocalPalette token from Theme.kt): %s", rel, i+1, strings.TrimSpace(line)))
		}
		if rel != "apps/android/app/src/main/java/ai/pebble/android/ui/theme/Theme.kt" && reAndroidAccentWhite.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: hardcoded Color.White over dynamic accentColor (compute luminance / contrastText): %s", rel, i+1, strings.TrimSpace(line)))
		}
	}
	return violations
}
func checkAndroidThemeWCAGContrast(themeSrc string) []string {
	lines := stripCommentsLineByLine(themeSrc)
	joined := strings.Join(lines, "\n")
	ifOf := strings.Index(joined, "fun of(dark: Boolean)")
	if ifOf == -1 {
		return []string{"failed to locate PebblePalette.of(dark: Boolean) in Theme.kt"}
	}
	elseIdx := strings.Index(joined[ifOf:], "} else {")
	if elseIdx == -1 {
		return []string{"failed to split dark/light branches in PebblePalette.of"}
	}
	darkPart := joined[ifOf : ifOf+elseIdx]
	lightPart := joined[ifOf+elseIdx:]
	if endComp := strings.Index(lightPart, "\n    }"); endComp != -1 {
		lightPart = lightPart[:endComp]
	}
	reDarkCoreRef := regexp.MustCompile(`\b(\w+)\s*=\s*PebbleDarkColors\.(\w+)`)
	parseTokens := func(part string) map[string]string {
		out := map[string]string{}
		for _, l := range strings.Split(part, "\n") {
			if m := reAndroidKtToken.FindStringSubmatch(l); len(m) == 3 {
				out[m[1]] = m[2]
			}
		}
		return out
	}
	coreDarkHex := map[string]string{}
	if coreIdx := strings.Index(joined, "object PebbleDarkColors"); coreIdx != -1 {
		coreDarkHex = parseTokens(joined[coreIdx:])
	}
	darkHex := parseTokens(darkPart)
	for _, l := range strings.Split(darkPart, "\n") {
		if m := reDarkCoreRef.FindStringSubmatch(l); len(m) == 3 {
			if hex := coreDarkHex[m[2]]; hex != "" {
				darkHex[m[1]] = hex
			}
		}
	}
	lightHex := parseTokens(lightPart)
	var violations []string
	pairs := [][3]string{{"onAccent", "accent", "primary button foreground/background"}, {"text", "page", "body text on page"}, {"text", "card", "body text on card"}, {"text", "formCard", "body text on formCard"}, {"text", "s1", "body text on s1"}, {"text2", "page", "secondary text on page"}, {"text2", "card", "secondary text on card"}, {"busyInk", "page", "busy status badge on page"}, {"busyInk", "card", "busy status badge on card"}, {"busyInk", "s1", "busy status badge on s1"}, {"stageText", "stagePill", "stage chrome text on stagePill"}, {"stageText", "stage", "stage chrome text on stage"}, {"danger", "page", "danger ink on page"}}
	for mode, pal := range map[string]map[string]string{"dark": darkHex, "light": lightHex} {
		for _, tok := range []string{"formCard", "busyInk"} {
			if pal[tok] == "" {
				violations = append(violations, fmt.Sprintf("Theme.kt %s palette missing required token %s", mode, tok))
			}
		}
		for _, pair := range pairs {
			fg, bg := pal[pair[0]], pal[pair[1]]
			if fg == "" || bg == "" {
				violations = append(violations, fmt.Sprintf("Theme.kt missing %s token for %s/%s", mode, pair[0], pair[1]))
				continue
			}
			if ratio := wcagContrastRatio(fg, bg); ratio < 4.5 {
				violations = append(violations, fmt.Sprintf("Theme.kt %s %s (%s on %s) contrast %.2f < 4.50 WCAG AA", mode, pair[2], fg, bg, ratio))
			}
		}
		if danger := pal["danger"]; danger == "" {
			violations = append(violations, fmt.Sprintf("Theme.kt missing %s danger", mode))
		} else if ratio := wcagContrastRatio("#ffffff", danger); ratio < 3.0 {
			violations = append(violations, fmt.Sprintf("Theme.kt %s destructive button (#ffffff on %s) contrast %.2f < 3.00", mode, danger, ratio))
		}
	}
	if fg := swiftContrastTextHex("#ffffff"); fg != "#171717" {
		violations = append(violations, fmt.Sprintf("contrastText(#ffffff) = %s, expected #171717", fg))
	}
	if fg := swiftContrastTextHex("#171717"); fg != "#ffffff" {
		violations = append(violations, fmt.Sprintf("contrastText(#171717) = %s, expected #ffffff", fg))
	}
	pebbleHex := ""
	if pm := reAndroidKtPebbleHex.FindStringSubmatch(joined); len(pm) == 2 {
		pebbleHex = pm[1]
	}
	if m := reAndroidKtBotColors.FindStringSubmatch(joined); len(m) == 2 {
		var resolved []string
		for _, part := range strings.Split(m[1], ",") {
			tok := strings.TrimSpace(part)
			if tok == "" {
				continue
			}
			if tok == "PEBBLE_COLOR_HEX" && pebbleHex != "" {
				resolved = append(resolved, pebbleHex)
				continue
			}
			if hm := reHexLiteral.FindStringSubmatch(tok); len(hm) == 2 {
				resolved = append(resolved, hm[1])
			}
		}
		if len(resolved) != 7 {
			violations = append(violations, fmt.Sprintf("Theme.kt expected 7 resolved BotColors, got %d (%v)", len(resolved), resolved))
		}
		for _, hex := range resolved {
			fg := swiftContrastTextHex(hex)
			if ratio := wcagContrastRatio(fg, hex); ratio < 2.9 {
				violations = append(violations, fmt.Sprintf("Theme.kt BotColor %s contrastText %s ratio %.2f < 2.90", hex, fg, ratio))
			}
		}
	} else {
		violations = append(violations, "failed to parse BotColors from Theme.kt")
	}
	return violations
}
func checkAndroidIconButtonsRequireLabel(rel, src string) []string {
	if !strings.Contains(src, "IconButton") && !strings.Contains(src, "FloatingActionButton") {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !reAndroidFABOrIconBtn.MatchString(line) {
			continue
		}
		startLine := i
		bodyStart := -1
		bodyCol := 0
		for k := i; k < len(lines) && k <= i+8; k++ {
			if idx := strings.LastIndex(lines[k], ") {"); idx != -1 {
				bodyStart = k
				bodyCol = idx + 2
				break
			}
			if tr := strings.TrimSpace(lines[k]); k > i && (tr == "{" || strings.HasSuffix(tr, "{")) {
				bodyStart = k
				bodyCol = strings.LastIndex(lines[k], "{")
				break
			}
		}
		if bodyStart == -1 {
			continue
		}
		end := braceBlockEndFromCol(lines, bodyStart, bodyCol)
		if end == -1 {
			continue
		}
		if blk := linesRange(lines, startLine, 0, end-startLine); strings.Contains(blk, "contentDescription = null") && !strings.Contains(blk, "Text(") && !strings.Contains(blk, "semantics") {
			countNull := strings.Count(blk, "contentDescription = null")
			if countAll := strings.Count(blk, "contentDescription ="); countNull >= countAll {
				violations = append(violations, fmt.Sprintf("%s:%d: IconButton/FAB has contentDescription = null with no localized TalkBack label", rel, i+1))
			}
		}
	}
	return violations
}
func checkAndroidEdgeToEdgeAndNoDeprecatedPrimitives(rel, src string) []string {
	if !strings.Contains(src, "LocalClipboardManager") && !strings.Contains(src, "Divider") && !strings.Contains(src, "Scaffold") && !strings.Contains(src, "ModalBottomSheet") {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if strings.Contains(line, "LocalClipboardManager") && reAndroidDeprecatedClip.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: deprecated LocalClipboardManager (use copyToClipboard(context, ...)): %s", rel, i+1, strings.TrimSpace(line)))
		}
		if strings.Contains(line, "Divider") && reAndroidDeprecatedDiv.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: deprecated M2 Divider(...) (use HorizontalDivider or CardDivider): %s", rel, i+1, strings.TrimSpace(line)))
		}
		if strings.Contains(line, "Scaffold") && reAndroidScaffoldCall.MatchString(line) {
			bodyStart := -1
			for k := i; k < len(lines) && k <= i+30; k++ {
				if strings.Contains(lines[k], "innerPadding ->") {
					bodyStart = k
					break
				}
			}
			if bodyStart != -1 {
				if end := braceBlockEnd(lines, bodyStart); end > bodyStart {
					if body := linesRange(lines, bodyStart, 0, end-bodyStart); strings.Contains(body, ".padding(innerPadding)") && strings.Contains(body, ".navigationBarsPadding()") && !strings.Contains(body, ".consumeWindowInsets(innerPadding)") {
						violations = append(violations, fmt.Sprintf("%s:%d: Scaffold combines .padding(innerPadding) and .navigationBarsPadding() without .consumeWindowInsets(innerPadding)", rel, bodyStart+1))
					}
				}
			}
		}
		if strings.Contains(line, "ModalBottomSheet") && reAndroidModalSheet.MatchString(line) {
			contentStart := -1
			contentCol := 0
			for k := i; k < len(lines) && k <= i+12; k++ {
				if idx := strings.LastIndex(lines[k], ") {"); idx != -1 {
					contentStart = k
					contentCol = idx + 2
					break
				}
				if tr := strings.TrimSpace(lines[k]); k > i && (tr == "{" || strings.HasSuffix(tr, "{")) {
					contentStart = k
					contentCol = strings.LastIndex(lines[k], "{")
					break
				}
			}
			if contentStart != -1 {
				if end := braceBlockEndFromCol(lines, contentStart, contentCol); end > contentStart {
					if body := linesRange(lines, contentStart, 0, end-contentStart); reAndroidTextFieldCall.MatchString(body) && !strings.Contains(body, "imePadding(") && !strings.Contains(body, "ConnectScreen(") && !strings.Contains(body, "CreateBotSheet(") && !strings.Contains(body, "BotInfoSheet(") && !strings.Contains(body, "BotDetailScreen(") {
						violations = append(violations, fmt.Sprintf("%s:%d: ModalBottomSheet with text input field missing .imePadding()", rel, i+1))
					}
				}
			}
		}
	}
	return violations
}
func TestAndroidNoShrunkenInteractiveControls(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range androidUIWalk(t, root) {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAndroidNoShrunkenInteractiveControls(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("Android M3 shrunken interactive control violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAndroidNoTinyClickableBox(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range androidUIWalk(t, root) {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAndroidNoTinyClickableBox(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("Android M3 tiny clickable Box violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAndroidNoHardcodedColorLiterals(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range androidUIWalk(t, root) {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAndroidNoHardcodedColorLiterals(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("Android hardcoded color violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAndroidPaletteWCAGContrast(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := readFileCached(filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/ui/theme/Theme.kt"))
	if err != nil {
		t.Fatalf("read Theme.kt: %v", err)
	}
	coreRaw, err := readFileCached(filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/ui/theme/PebbleThemeCore.kt"))
	if err != nil {
		t.Fatalf("read PebbleThemeCore.kt: %v", err)
	}
	if violations := checkAndroidThemeWCAGContrast(string(raw) + "\n" + string(coreRaw)); len(violations) > 0 {
		t.Fatalf("Android Theme WCAG contrast violations:\n%s", strings.Join(violations, "\n"))
	}
}
func TestAndroidIconButtonsRequireLabel(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range androidUIWalk(t, root) {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAndroidIconButtonsRequireLabel(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("Android TalkBack icon button label violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAndroidEdgeToEdgeAndNoDeprecatedPrimitives(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range androidUIWalk(t, root) {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAndroidEdgeToEdgeAndNoDeprecatedPrimitives(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("Android Edge-to-Edge / deprecated API violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAndroidM3MatchersCatchRegressions(t *testing.T) {
	t.Parallel()
	if got := checkAndroidNoShrunkenInteractiveControls("apps/android/.../Foo.kt", "OutlinedButton(onClick = {}, modifier = Modifier.height(30.dp)) { Text(\"Go\") }"); len(got) != 1 {
		t.Fatalf("expected shrunken OutlinedButton catch, got %v", got)
	}
	if got := checkAndroidNoShrunkenInteractiveControls("apps/android/.../Foo.kt", "CompositionLocalProvider(LocalMinimumInteractiveComponentSize provides 32.dp) {}"); len(got) != 1 {
		t.Fatalf("expected LocalMinimumInteractiveComponentSize catch, got %v", got)
	}
	if got := checkAndroidNoShrunkenInteractiveControls("apps/android/.../Foo.kt", "OutlinedButton(onClick = {}, contentPadding = PaddingValues(12.dp)) { Icon(painterResource(x), null, modifier = Modifier.size(16.dp)) }"); len(got) != 0 {
		t.Fatalf("expected valid OutlinedButton pass, got %v", got)
	}
	if got := checkAndroidNoTinyClickableBox("apps/android/.../Foo.kt", "Box(modifier = Modifier.size(28.dp).clickable { onClose() })"); len(got) != 1 {
		t.Fatalf("expected tiny clickable Box catch, got %v", got)
	}
	if got := checkAndroidNoTinyClickableBox("apps/android/.../Foo.kt", "Box(modifier = Modifier.size(48.dp).clickable { onClose() })"); len(got) != 0 {
		t.Fatalf("expected 48dp clickable Box pass, got %v", got)
	}
	if got := checkAndroidNoHardcodedColorLiterals("apps/android/app/src/main/java/ai/pebble/android/ui/desktop/Foo.kt", "val bg = Color(0xFF1F1D1B)"); len(got) != 1 {
		t.Fatalf("expected hardcoded Color(0x...) catch, got %v", got)
	}
	if got := checkAndroidNoHardcodedColorLiterals("apps/android/app/src/main/java/ai/pebble/android/ui/settings/Foo.kt", "val fg = if (accentColor != null) Color.White else p.onAccent"); len(got) != 1 {
		t.Fatalf("expected accentColor Color.White contrast catch, got %v", got)
	}
	if got := checkAndroidIconButtonsRequireLabel("apps/android/.../Foo.kt", "IconButton(onClick = {}) {\n  Icon(painterResource(x), contentDescription = null)\n}"); len(got) != 1 {
		t.Fatalf("expected null contentDescription catch, got %v", got)
	}
	if got := checkAndroidIconButtonsRequireLabel("apps/android/.../Foo.kt", "IconButton(onClick = {}) {\n  Icon(painterResource(x), contentDescription = store.t(\"removeBtn\"))\n}"); len(got) != 0 {
		t.Fatalf("expected labeled IconButton pass, got %v", got)
	}
	if got := checkAndroidEdgeToEdgeAndNoDeprecatedPrimitives("apps/android/.../Foo.kt", "val cb = LocalClipboardManager.current"); len(got) != 1 {
		t.Fatalf("expected LocalClipboardManager catch, got %v", got)
	}
	if got := checkAndroidEdgeToEdgeAndNoDeprecatedPrimitives("apps/android/.../Foo.kt", "Divider(color = p.s2)"); len(got) != 1 {
		t.Fatalf("expected deprecated Divider catch, got %v", got)
	}
	if got := checkAndroidEdgeToEdgeAndNoDeprecatedPrimitives("apps/android/.../Foo.kt", "Scaffold() { innerPadding ->\n  Column(Modifier.padding(innerPadding).navigationBarsPadding()) {\n  }\n}"); len(got) != 1 {
		t.Fatalf("expected Scaffold double navigationBarsPadding catch, got %v", got)
	}
	if got := checkAndroidEdgeToEdgeAndNoDeprecatedPrimitives("apps/android/.../Foo.kt", "ModalBottomSheet(onDismissRequest = {}) {\n  Column {\n    OutlinedTextField(value = x, onValueChange = {})\n  }\n}"); len(got) != 1 {
		t.Fatalf("expected ModalBottomSheet missing imePadding catch, got %v", got)
	}
}

package nativecheck

import (
	"fmt"
	"github.com/jarvisluk/pebble-kit/checkkit"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	reRawSmallMiniControlSize      = regexp.MustCompile(`\.controlSize\s*\(\s*\.(?:small|mini)\b`)
	reProgressViewContext          = regexp.MustCompile(`\bProgressView\s*\(`)
	reHandDrawnPrimaryStyle        = regexp.MustCompile(`\bHubPrimaryButtonStyle\b`)
	rePresentationDetentsCall      = regexp.MustCompile(`\.presentationDetents\s*\(`)
	rePresentationCornerRadiusCall = regexp.MustCompile(`\.presentationCornerRadius\s*\(`)
	rePresentationBackgroundCall   = regexp.MustCompile(`\.presentationBackground\s*\(`)
	reMediumDetent                 = regexp.MustCompile(`\.medium\b`)
	reCompactGuard                 = regexp.MustCompile(`(?i)compact|platformSheetDetents`)
	reBorderedProminent            = regexp.MustCompile(`\.buttonStyle\s*\(\s*\.borderedProminent\b`)
	reBorderedButtonStyle          = regexp.MustCompile(`\.buttonStyle\s*\(\s*\.bordered(?:Prominent)?\b`)
	reHubTouchTargetCall           = regexp.MustCompile(`\.hubTouchTarget\s*\(`)
	reSafeProminentContrast        = regexp.MustCompile(`\.hubProminentForeground\s*\(|\.foregroundStyle\s*\(|p\.danger|role:\s*\.destructive`)
	reSafeProminentTint            = regexp.MustCompile(`\.tint\s*\(`)
	reSwipeActionsCall             = regexp.MustCompile(`\.swipeActions\s*(?:\([^)]*\))?\s*\{`)
	reButtonCall                   = regexp.MustCompile(`\bButton\s*(?:\(|\{)`)
	reDestructiveRole              = regexp.MustCompile(`role:\s*\.destructive`)
	reTintExpr                     = regexp.MustCompile(`\.tint\s*\(([^)]*)\)`)
	reUnsafeSwipeTint              = regexp.MustCompile(`(?:\baccent\b|accentColor|\.white\b|\.clear\b)`)
	reSafeDestructiveTint          = regexp.MustCompile(`(?:\bdanger\b|\.red\b)`)
	reInteractiveStarter           = regexp.MustCompile(`(?:^|(?:=|return)\s+)(?:Button|Menu)(?:\s*\(|\s*\{)`)
	reFixedFrameDims               = regexp.MustCompile(`\.frame\s*\(([^)]*)\)`)
	reWidthOrHeightNum             = regexp.MustCompile(`\b(?:width|height)\s*:\s*([0-9]+(?:\.[0-9]+)?)`)
	reHitTargetGuard               = regexp.MustCompile(`platformMinHitTarget|\.hubTouchTarget\s*\(|\.hubCompactPillHitTarget\s*\(|min(?:Width|Height)\s*:\s*4[4-9]|min(?:Width|Height)\s*:\s*[5-9][0-9]`)
	reBannedPaletteHex             = regexp.MustCompile(`Color\s*\(\s*hex\s*:\s*"#[0-9a-fA-F]{3,8}"\s*\)`)
	reAndroidIconBtn               = regexp.MustCompile(`\b(?:Filled|Outlined|FilledTonal)?IconButton\s*\(`)
	reAndroidDPSize                = regexp.MustCompile(`\.(?:size|width|height)\s*\(\s*([0-9]+(?:\.[0-9]+)?)\.dp`)
	reThemeDarkInit                = regexp.MustCompile(`^\s*(?:self\.)?([a-zA-Z0-9_]+)\s*=.*dark\s*\?\s*(?:Color\s*\(\s*hex:\s*)?"(#[0-9a-fA-F]{6})"\s*\)?\s*:\s*(?:Color\s*\(\s*hex:\s*)?"(#[0-9a-fA-F]{6})"`)
	reThemeDarkCardInit            = regexp.MustCompile(`^\s*(?:self\.)?([a-zA-Z0-9_]+)\s*=.*dark\s*\?\s*(?:Color\s*\(\s*hex:\s*)?"(#[0-9a-fA-F]{6})"\s*\)?\s*:\s*card\b`)
	reThemeFixedInit               = regexp.MustCompile(`^\s*(?:self\.)?([a-zA-Z0-9_]+)\s*=\s*Color\s*\(\s*hex:\s*"(#[0-9a-fA-F]{6})"\s*\)`)
	reThemePebbleColor             = regexp.MustCompile(`let\s+pebbleColor\s*=\s*"(#[0-9a-fA-F]{6})"`)
	reThemeBotColors               = regexp.MustCompile(`botColors\s*(?::\s*\[String\])?\s*=\s*\[([^\]]+)\]`)
	reHexLiteral                   = regexp.MustCompile(`"(#[0-9a-fA-F]{6})"`)
	reHStackStarter                = regexp.MustCompile(`\bHStack(?:\s*\(|\s*\{)`)
	reSelectedListRowStyle         = regexp.MustCompile(`HubListRowButtonStyle\s*\([^)]*selected\s*:\s*[^,)\s]+`)
	reOuterSelectionFillBg         = regexp.MustCompile(`\.background\s*\([\s\S]*?RoundedRectangle[\s\S]*?\.fill\s*\(`)
	reTimerIntervalCall            = regexp.MustCompile(`Text\s*\(\s*timerInterval\s*:`)
	reTimerDateStyleCall           = regexp.MustCompile(`Text\s*\([^)]*style\s*:\s*\.(?:timer|relative)\b`)
	reAndroidChronometerTrue       = regexp.MustCompile(`setUsesChronometer\s*\(\s*true\s*\)`)
	reDistantFuture                = regexp.MustCompile(`\.distantFuture\b`)
	reFixedSizeCall                = regexp.MustCompile(`\.fixedSize\s*\(`)
)
var appleSmallControlExemptFiles = map[string]bool{"apps/apple/Pebble/HubPrimitives.swift": true, "apps/apple/Pebble/ComposerStyles.swift": true, "apps/apple/Pebble/Platform.swift": true}

func checkAppleNoRawSmallOrMiniControlSize(rel, src string) []string {
	if isApplePlatformOrShellFile(rel) || appleSmallControlExemptFiles[rel] {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !reRawSmallMiniControlSize.MatchString(line) {
			continue
		}
		if hasPatternInWindow(lines, i, 2, 1, reProgressViewContext) {
			continue
		}
		violations = append(violations, fmt.Sprintf("%s:%d: raw .controlSize(.small/.mini) in shared Apple view (use platformControlSize / platformSwitchControlSize / platformInlineProgressControlSize): %s", rel, i+1, strings.TrimSpace(line)))
	}
	return violations
}
func checkAppleNoHandDrawnPrimaryButtonStyle(rel, src string) []string {
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if reHandDrawnPrimaryStyle.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: banned HubPrimaryButtonStyle (use native .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()): %s", rel, i+1, strings.TrimSpace(line)))
		}
	}
	return violations
}
func checkAppleNoUnconditionalMediumDetents(rel, src string) []string {
	if isApplePlatformOrShellFile(rel) || rel == "apps/apple/Pebble/Platform.swift" {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !rePresentationDetentsCall.MatchString(line) {
			continue
		}
		if callWindow := linesRange(lines, i, 0, 4); !reMediumDetent.MatchString(callWindow) {
			continue
		}
		if guardWindow := linesRange(lines, i, 6, 4); reCompactGuard.MatchString(guardWindow) {
			continue
		}
		violations = append(violations, fmt.Sprintf("%s:%d: unconditional .presentationDetents([.medium, ...]) (use platformSheetDetents or guard with compact check): %s", rel, i+1, strings.TrimSpace(line)))
	}
	return violations
}
func checkAppleProminentButtonContrast(rel, src string) []string {
	if isApplePlatformOrShellFile(rel) && rel != "apps/apple/Pebble/MacSetupView.swift" {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !reBorderedProminent.MatchString(line) {
			continue
		}
		window := linesRange(lines, i, 12, 8)
		if !reSafeProminentTint.MatchString(window) {
			violations = append(violations, fmt.Sprintf("%s:%d: .borderedProminent button missing explicit .tint(...) or .destructive role: %s", rel, i+1, strings.TrimSpace(line)))
		}
		if !reSafeProminentContrast.MatchString(window) {
			violations = append(violations, fmt.Sprintf("%s:%d: .borderedProminent button missing explicit foreground contrast (.hubProminentForeground / .foregroundStyle / .destructive): %s", rel, i+1, strings.TrimSpace(line)))
		}
	}
	return violations
}
func checkAppleNoTinyFixedInteractiveFrames(rel, src string) []string {
	if isApplePlatformOrShellFile(rel) || appleSmallControlExemptFiles[rel] {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !reInteractiveStarter.MatchString(strings.TrimSpace(line)) {
			continue
		}
		end := braceBlockEnd(lines, i)
		if end == -1 {
			continue
		}
		end = advanceTrailingClosures(lines, end)
		chainEnd := modifierChainEnd(lines, end)
		fullBlock := linesRange(lines, i, 0, chainEnd-i)
		hasHitGuard := reHitTargetGuard.MatchString(fullBlock)
		for j := i; j <= chainEnd; j++ {
			m := reFixedFrameDims.FindStringSubmatch(lines[j])
			if len(m) < 2 {
				continue
			}
			isOuterChain := j > end
			for _, dm := range reWidthOrHeightNum.FindAllStringSubmatch(m[1], -1) {
				v, err := strconv.ParseFloat(dm[1], 64)
				if err != nil || v >= 44 {
					continue
				}
				if isOuterChain {
					if tail := linesRange(lines, j, 0, chainEnd-j); reHitTargetGuard.MatchString(tail) {
						continue
					}
					violations = append(violations, fmt.Sprintf("%s:%d: Button/Menu outer frame dim %.0fpt < 44pt (use platformMinHitTarget or .hubTouchTarget()): %s", rel, j+1, v, strings.TrimSpace(lines[j])))
					break
				}
				if v >= 8 && !hasHitGuard {
					violations = append(violations, fmt.Sprintf("%s:%d: Button/Menu inner frame dim %.0fpt < 44pt without hit-target guard: %s", rel, j+1, v, strings.TrimSpace(lines[j])))
					break
				}
			}
		}
	}
	return violations
}
func checkAppleNoBorderedLabelHubTouchTarget(rel, src string) []string {
	if isApplePlatformOrShellFile(rel) || rel == "apps/apple/Pebble/Platform.swift" || rel == "apps/apple/Pebble/HubPrimitives.swift" {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !reInteractiveStarter.MatchString(strings.TrimSpace(line)) {
			continue
		}
		end := braceBlockEnd(lines, i)
		if end == -1 {
			continue
		}
		end = advanceTrailingClosures(lines, end)
		hitLine := -1
		for j := i; j <= end; j++ {
			if reHubTouchTargetCall.MatchString(lines[j]) {
				hitLine = j
				break
			}
		}
		if hitLine == -1 {
			continue
		}
		chainEnd := modifierChainEnd(lines, end)
		bordered := false
		for k := end + 1; k <= chainEnd; k++ {
			if reBorderedButtonStyle.MatchString(lines[k]) {
				bordered = true
				break
			}
		}
		if !bordered {
			for k := chainEnd + 1; k < len(lines) && k <= chainEnd+6; k++ {
				if tr := strings.TrimSpace(lines[k]); tr == "" || tr == "}" || tr == ")" || strings.HasPrefix(tr, ".") {
					if reBorderedButtonStyle.MatchString(lines[k]) {
						bordered = true
						break
					}
					continue
				}
				break
			}
		}
		if bordered {
			violations = append(violations, fmt.Sprintf("%s:%d: .hubTouchTarget() inside .bordered/.borderedProminent button label inflates iOS 26 bordered capsule (remove from label)", rel, hitLine+1))
		}
	}
	return violations
}
func checkAppleNoNestedSelectionListRowStyle(rel, src string) []string {
	if isApplePlatformOrShellFile(rel) || rel == "apps/apple/Pebble/HubPrimitives.swift" {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !reHStackStarter.MatchString(line) || !strings.Contains(line, "{") {
			continue
		}
		end := braceBlockEnd(lines, i)
		if end == -1 || end-i > 80 {
			continue
		}
		if body := linesRange(lines, i, 0, end-i); !reSelectedListRowStyle.MatchString(body) {
			continue
		}
		tailEnd := end
		parenDepth := 0
		for k := end + 1; k < len(lines) && k <= end+16; k++ {
			if tr := strings.TrimSpace(lines[k]); parenDepth > 0 || tr == "" || strings.HasPrefix(tr, ".") || strings.HasPrefix(tr, ")") {
				tailEnd = k
				parenDepth += strings.Count(tr, "(") - strings.Count(tr, ")")
				if parenDepth < 0 {
					parenDepth = 0
				}
				continue
			}
			break
		}
		if chain := linesRange(lines, end, 0, tailEnd-end); reOuterSelectionFillBg.MatchString(chain) {
			violations = append(violations, fmt.Sprintf("%s:%d: HStack with RoundedRectangle background nests HubListRowButtonStyle(selected:), causing double-layered selection pill", rel, i+1))
		}
	}
	return violations
}
func checkAppleNoHardcodedPaletteHex(rel, src string) []string {
	if rel == "apps/apple/Pebble/Theme.swift" || rel == "apps/apple/Pebble/BotAvatar.swift" {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if reBannedPaletteHex.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: hardcoded palette hex literal (use Palette semantic token from Theme.swift): %s", rel, i+1, strings.TrimSpace(line)))
		}
	}
	return violations
}
func checkAndroidNoShrunkenIconButtons(rel, src string) []string {
	lines := stripCommentsLineByLine(src)
	clean := strings.Join(lines, "\n")
	var violations []string
	for _, loc := range reAndroidIconBtn.FindAllStringIndex(clean, -1) {
		openIdx := loc[1] - 1
		closeIdx := parenMatchEnd(clean, openIdx)
		if closeIdx == -1 {
			continue
		}
		call := clean[loc[0] : closeIdx+1]
		for _, m := range reAndroidDPSize.FindAllStringSubmatch(call, -1) {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil && v < 48 {
				lineNum := strings.Count(clean[:loc[0]], "\n") + 1
				violations = append(violations, fmt.Sprintf("%s:%d: Material 3 IconButton constrained below 48.dp (%.0f.dp); move visual sizing to inner child", rel, lineNum, v))
				break
			}
		}
	}
	return violations
}
func checkThemeWCAGContrast(themeSrc string) []string {
	lines := stripCommentsLineByLine(themeSrc)
	darkHex := map[string]string{}
	lightHex := map[string]string{}
	for _, line := range lines {
		if m := reThemeDarkInit.FindStringSubmatch(line); len(m) == 4 {
			darkHex[m[1]] = m[2]
			lightHex[m[1]] = m[3]
			continue
		}
		if m := reThemeDarkCardInit.FindStringSubmatch(line); len(m) == 3 {
			darkHex[m[1]] = m[2]
			continue
		}
		if m := reThemeFixedInit.FindStringSubmatch(line); len(m) == 3 {
			darkHex[m[1]] = m[2]
			lightHex[m[1]] = m[2]
		}
	}
	if lightHex["formCard"] = lightHex["card"]; darkHex["accent"] == "" || lightHex["accent"] == "" {
		return []string{"failed to parse Palette tokens from Theme.swift"}
	}
	var violations []string
	pairs := [][3]string{{"onAccent", "accent", "primary button foreground/background"}, {"text", "page", "body text on page"}, {"text", "card", "body text on card"}, {"text", "formCard", "body text on formCard"}, {"text2", "page", "secondary text on page"}, {"text2", "card", "secondary text on card"}, {"busyInk", "s1", "busy status badge on s1"}, {"busyInk", "card", "busy status badge on card"}, {"stageText", "stagePill", "stage chrome text on stagePill"}, {"stageText", "stage", "stage chrome text on stage"}, {"danger", "page", "danger ink on page"}}
	for mode, pal := range map[string]map[string]string{"dark": darkHex, "light": lightHex} {
		for _, pair := range pairs {
			fg := pal[pair[0]]
			bg := pal[pair[1]]
			if fg == "" || bg == "" {
				violations = append(violations, fmt.Sprintf("missing %s theme token in %s/%s", mode, pair[0], pair[1]))
				continue
			}
			if ratio := wcagContrastRatio(fg, bg); ratio < 4.5 {
				violations = append(violations, fmt.Sprintf("%s palette %s (%s on %s) contrast %.2f < 4.50 WCAG AA", mode, pair[2], fg, bg, ratio))
			}
		}
		if swipe := pal["swipePinTint"]; swipe == "" {
			violations = append(violations, fmt.Sprintf("missing %s swipePinTint", mode))
		} else if ratio := wcagContrastRatio("#ffffff", swipe); ratio < 4.5 {
			violations = append(violations, fmt.Sprintf("%s palette swipePinTint (#ffffff on %s) contrast %.2f < 4.50 WCAG AA", mode, swipe, ratio))
		}
		if swipeRead := pal["swipeReadTint"]; swipeRead == "" {
			violations = append(violations, fmt.Sprintf("missing %s swipeReadTint", mode))
		} else if ratio := wcagContrastRatio("#ffffff", swipeRead); ratio < 4.5 {
			violations = append(violations, fmt.Sprintf("%s palette swipeReadTint (#ffffff on %s) contrast %.2f < 4.50 WCAG AA", mode, swipeRead, ratio))
		}
		if danger := pal["danger"]; danger == "" {
			violations = append(violations, fmt.Sprintf("missing %s danger", mode))
		} else if ratio := wcagContrastRatio("#ffffff", danger); ratio < 3.0 {
			violations = append(violations, fmt.Sprintf("%s palette destructive button (#ffffff on %s) contrast %.2f < 3.00", mode, danger, ratio))
		}
	}
	if fg := swiftContrastTextHex("#ffffff"); fg != "#171717" {
		violations = append(violations, fmt.Sprintf("contrastText(#ffffff) = %s, expected #171717", fg))
	}
	if fg := swiftContrastTextHex("#171717"); fg != "#ffffff" {
		violations = append(violations, fmt.Sprintf("contrastText(#171717) = %s, expected #ffffff", fg))
	}
	joined := strings.Join(lines, "\n")
	pebbleHex := ""
	if pm := reThemePebbleColor.FindStringSubmatch(joined); len(pm) == 2 {
		pebbleHex = pm[1]
	}
	if m := reThemeBotColors.FindStringSubmatch(joined); len(m) == 2 {
		var resolved []string
		for _, part := range strings.Split(m[1], ",") {
			tok := strings.TrimSpace(part)
			if tok == "" {
				continue
			}
			if tok == "pebbleColor" && pebbleHex != "" {
				resolved = append(resolved, pebbleHex)
				continue
			}
			if hm := reHexLiteral.FindStringSubmatch(tok); len(hm) == 2 {
				resolved = append(resolved, hm[1])
			}
		}
		if len(resolved) != 7 {
			violations = append(violations, fmt.Sprintf("expected 7 resolved botColors, got %d (%v)", len(resolved), resolved))
		}
		for _, hex := range resolved {
			fg := swiftContrastTextHex(hex)
			if ratio := wcagContrastRatio(fg, hex); ratio < 2.9 {
				violations = append(violations, fmt.Sprintf("botColor %s contrastText %s ratio %.2f < 2.90", hex, fg, ratio))
			}
		}
	} else {
		violations = append(violations, "failed to parse botColors from Theme.swift")
	}
	return violations
}
func swiftContrastTextHex(hex string) string {
	r, g, b, _ := checkkit.ParseHexColor(hex)
	srgb := func(c uint8) float64 {
		v := float64(c) / 255.0
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	if lum := 0.2126*srgb(r) + 0.7152*srgb(g) + 0.0722*srgb(b); lum > 0.30 {
		return "#171717"
	}
	return "#ffffff"
}
func wcagContrastRatio(hexA, hexB string) float64 {
	ratio, _ := checkkit.WCAGContrast(hexA, hexB)
	return ratio
}
func advanceTrailingClosures(lines []string, end int) int {
	for end < len(lines) {
		cur := lines[end]
		if idx := strings.LastIndex(cur, "}"); idx != -1 && strings.Contains(cur[idx+1:], "{") {
			if next := braceBlockEndFromCol(lines, end, idx+1); next > end {
				end = next
				continue
			}
		}
		if end+1 < len(lines) && strings.Contains(lines[end+1], "label:") && strings.Contains(lines[end+1], "{") {
			if next := braceBlockEnd(lines, end+1); next > end {
				end = next
				continue
			}
		}
		break
	}
	return end
}
func braceBlockEndFromCol(lines []string, startLine, startCol int) int {
	depth := 0
	seen := false
	for i := startLine; i < len(lines); i++ {
		col := 0
		if i == startLine {
			col = startCol
		}
		line := lines[i]
		for ; col < len(line); col++ {
			if line[col] == '{' {
				depth++
				seen = true
			} else if line[col] == '}' && seen {
				depth--
				if depth == 0 {
					return i
				}
			}
		}
	}
	return -1
}
func modifierChainEnd(lines []string, blockEndLine int) int {
	end := blockEndLine
	for k := blockEndLine + 1; k < len(lines) && k <= blockEndLine+14; k++ {
		if tr := strings.TrimSpace(lines[k]); tr == "" || strings.HasPrefix(tr, ".") || strings.HasPrefix(tr, ")") {
			end = k
			continue
		}
		break
	}
	return end
}
func parenMatchEnd(src string, openIdx int) int {
	depth := 0
	inStr := false
	esc := false
	for i := openIdx; i < len(src); i++ {
		c := src[i]
		if esc {
			esc = false
			continue
		}
		if inStr {
			if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			continue
		}
		if c == '(' {
			depth++
		} else if c == ')' {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}
func linesRange(lines []string, center, before, after int) string {
	start := center - before
	if start < 0 {
		start = 0
	}
	end := center + after
	if end >= len(lines) {
		end = len(lines) - 1
	}
	return strings.Join(lines[start:end+1], "\n")
}
func hasPatternInWindow(lines []string, center, before, after int, re *regexp.Regexp) bool {
	return re.MatchString(linesRange(lines, center, before, after))
}
func TestAppleNoRawSmallOrMiniControlSize(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleNoRawSmallOrMiniControlSize(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("iOS HIG controlSize violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAppleNoHandDrawnPrimaryButtonStyle(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleNoHandDrawnPrimaryButtonStyle(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("banned HubPrimaryButtonStyle violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAppleNoUnconditionalMediumDetents(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleNoUnconditionalMediumDetents(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("unconditional medium detent violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAppleProminentButtonContrast(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleProminentButtonContrast(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("prominent button contrast violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAppleNoTinyFixedInteractiveFrames(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleNoTinyFixedInteractiveFrames(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("tiny fixed interactive frame violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAppleNoBorderedLabelHubTouchTarget(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleNoBorderedLabelHubTouchTarget(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("bordered button label .hubTouchTarget() violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAppleNoNestedSelectionListRowStyle(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleNoNestedSelectionListRowStyle(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("nested selection HubListRowButtonStyle violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAppleNoHardcodedPaletteHex(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleNoHardcodedPaletteHex(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("hardcoded palette hex violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAndroidNoShrunkenIconButtons(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/android/app/src/main/java/ai/pebble/android/ui", ".kt") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAndroidNoShrunkenIconButtons(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("Android Material 3 IconButton violations:\n%s", strings.Join(all, "\n"))
	}
}
func checkLiveActivityTimerLayout(rel, src string) []string {
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !reTimerIntervalCall.MatchString(line) && !reTimerDateStyleCall.MatchString(line) {
			continue
		}
		if reDistantFuture.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: unbounded Date.distantFuture in Live Activity Text(timerInterval:) (use a bounded range instead): %s", rel, i+1, strings.TrimSpace(line)))
		}
		if hasPatternInWindow(lines, i, 0, 8, reFixedSizeCall) {
			violations = append(violations, fmt.Sprintf("%s:%d: .fixedSize() applied to or wrapping Live Activity timer Text breaks WidgetKit Lock Screen rendering: %s", rel, i+1, strings.TrimSpace(line)))
		}
	}
	return violations
}
func checkLiveActivityNoElapsedTimer(rel, src string) []string {
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if reTimerIntervalCall.MatchString(line) || reTimerDateStyleCall.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: elapsed/1Hz timer text is disallowed in Live Activity UI (use 0Hz event-driven SF Symbol tool state): %s", rel, i+1, strings.TrimSpace(line)))
		}
	}
	return violations
}
func checkAndroidNoChronometer(rel, src string) []string {
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if reAndroidChronometerTrue.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: elapsed chronometer is disallowed in ongoing activity notification: %s", rel, i+1, strings.TrimSpace(line)))
		}
	}
	return violations
}
func TestLiveActivityTimerNoFixedSizeOrDistantFuture(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/PebbleLiveActivity", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkLiveActivityTimerLayout(filepath.ToSlash(rel), string(raw))...)
		all = append(all, checkLiveActivityNoElapsedTimer(filepath.ToSlash(rel), string(raw))...)
	}
	laPlistPath := filepath.Join(root, "apps/apple/PebbleLiveActivity/Info.plist")
	if raw, err := readFileCached(laPlistPath); err == nil && strings.Contains(string(raw), "UIAppFonts") {
		all = append(all, "apps/apple/PebbleLiveActivity/Info.plist: custom UIAppFonts timer-dot fonts are disallowed in Live Activity (use native SF Symbol tool state)")
	}
	notifPath := filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/notify/NotificationHelper.kt")
	if raw, err := readFileCached(notifPath); err == nil {
		all = append(all, checkAndroidNoChronometer("apps/android/app/src/main/java/ai/pebble/android/notify/NotificationHelper.kt", string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("Live Activity / ongoing notification timer violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestApplePaletteWCAGContrast(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := readFileCached(filepath.Join(root, "apps/apple/Pebble/Theme.swift"))
	if err != nil {
		t.Fatalf("read Theme.swift: %v", err)
	}
	if violations := checkThemeWCAGContrast(string(raw)); len(violations) > 0 {
		t.Fatalf("Apple Palette WCAG AA contrast violations:\n%s", strings.Join(violations, "\n"))
	}
}
func TestIOSHIGMatchersCatchRegressions(t *testing.T) {
	t.Parallel()
	if got := checkAppleNoRawSmallOrMiniControlSize("apps/apple/Pebble/Settings/Foo.swift", "Button(\"OK\") {}.controlSize(.small)"); len(got) != 1 {
		t.Fatalf("expected small controlSize catch, got %v", got)
	}
	if got := checkAppleNoRawSmallOrMiniControlSize("apps/apple/Pebble/Settings/Foo.swift", "ProgressView().controlSize(.small)"); len(got) != 0 {
		t.Fatalf("expected ProgressView exemption, got %v", got)
	}
	if got := checkAppleNoHandDrawnPrimaryButtonStyle("apps/apple/Pebble/Settings/Foo.swift", "Button(\"Go\") {}.buttonStyle(HubPrimaryButtonStyle(p: p))"); len(got) != 1 {
		t.Fatalf("expected HubPrimaryButtonStyle catch, got %v", got)
	}
	if got := checkAppleNoUnconditionalMediumDetents("apps/apple/Pebble/Settings/Foo.swift", "Text(\"Hi\").presentationDetents([.medium, .large])"); len(got) != 1 {
		t.Fatalf("expected medium detent catch, got %v", got)
	}
	if got := checkAppleNoUnconditionalMediumDetents("apps/apple/Pebble/Settings/Foo.swift", "if compact {\n .presentationDetents([.medium])\n}"); len(got) != 0 {
		t.Fatalf("expected compact medium detent exemption, got %v", got)
	}
	if got := checkAppleNoCustomSheetPresentationOverrides("apps/apple/Pebble/PlatformAttachmentPicker.swift", ".presentationCornerRadius(24)\n.presentationBackground(p.card)"); len(got) != 2 {
		t.Fatalf("expected custom sheet corner radius & background overrides catch, got %v", got)
	}
	if got := checkAppleNoCustomSheetPresentationOverrides("apps/apple/Pebble/PlatformAttachmentPicker.swift", ".presentationDragIndicator(.visible)"); len(got) != 0 {
		t.Fatalf("expected native sheet drag indicator pass, got %v", got)
	}
	if got := checkAppleProminentButtonContrast("apps/apple/Pebble/Settings/Foo.swift", "Button(\"Save\") {}\n.buttonStyle(.borderedProminent)\n.tint(p.accent)"); len(got) != 1 {
		t.Fatalf("expected missing prominent contrast catch, got %v", got)
	}
	if got := checkAppleProminentButtonContrast("apps/apple/Pebble/Settings/Foo.swift", "Button(\"Save\") {}\n.buttonStyle(.borderedProminent)\n.hubProminentForeground()"); len(got) != 1 {
		t.Fatalf("expected missing prominent .tint catch, got %v", got)
	}
	if got := checkAppleProminentButtonContrast("apps/apple/Pebble/MacSetupView.swift", "Button(\"Save\") {}\n.buttonStyle(.borderedProminent)\n.tint(p.accent)"); len(got) != 1 {
		t.Fatalf("expected MacSetupView no longer exempt from prominent contrast check, got %v", got)
	}
	if got := checkAppleProminentButtonContrast("apps/apple/Pebble/Settings/Foo.swift", "Button(\"Save\") {}\n.buttonStyle(.borderedProminent)\n.tint(p.accent)\n.hubProminentForeground()"); len(got) != 0 {
		t.Fatalf("expected hubProminentForeground pass, got %v", got)
	}
	if got := checkAppleProminentButtonContrast("apps/apple/Pebble/Settings/Foo.swift", "Button(\"Delete\", role: .destructive) {}\n.buttonStyle(.borderedProminent)"); len(got) != 1 {
		t.Fatalf("expected destructive borderedProminent without .tint catch, got %v", got)
	}
	if got := checkAppleSwipeActionsExplicitSafeTint("apps/apple/Pebble/BotListView.swift", ".swipeActions(edge: .trailing) {\n  Button(role: .destructive) { del() } label: { Label(\"Del\", systemImage: \"trash\") }\n}"); len(got) != 1 {
		t.Fatalf("expected swipeActions destructive missing .tint catch, got %v", got)
	}
	if got := checkAppleSwipeActionsExplicitSafeTint("apps/apple/Pebble/BotListView.swift", ".swipeActions(edge: .trailing) {\n  Button { read() } label: { Label(\"Read\", systemImage: \"envelope.open\") }.tint(p.accent)\n}"); len(got) != 1 {
		t.Fatalf("expected swipeActions monochrome accent .tint catch, got %v", got)
	}
	if got := checkAppleSwipeActionsExplicitSafeTint("apps/apple/Pebble/BotListView.swift", ".swipeActions(edge: .trailing) {\n  Button(role: .destructive) { del() } label: { Label(\"Del\", systemImage: \"trash\") }.tint(p.danger)\n  Button { read() } label: { Label(\"Read\", systemImage: \"envelope.open\") }.tint(p.swipeReadTint)\n}"); len(got) != 0 {
		t.Fatalf("expected safe swipeActions pass, got %v", got)
	}
	if got := checkAppleNoTinyFixedInteractiveFrames("apps/apple/Pebble/ChatView.swift", "Button {\n} label: {\n  Image(systemName: \"xmark\")\n}\n.frame(width: 28, height: 28)"); len(got) != 1 {
		t.Fatalf("expected tiny outer button frame catch, got %v", got)
	}
	if got := checkAppleNoTinyFixedInteractiveFrames("apps/apple/Pebble/ChatView.swift", "let btn = Button {\n  Image(systemName: \"xmark\")\n}\n.frame(width: 28, height: 28)"); len(got) != 1 {
		t.Fatalf("expected tiny let-bound button frame catch, got %v", got)
	}
	if got := checkAppleNoTinyFixedInteractiveFrames("apps/apple/Pebble/BotAvatar.swift", "Button {\n} label: {\n  Circle().frame(width: 28, height: 28)\n    .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)\n}"); len(got) != 0 {
		t.Fatalf("expected hit-guarded swatch pass, got %v", got)
	}
	if got := checkAppleNoBorderedLabelHubTouchTarget("apps/apple/Pebble/Stage/StageTaskView.swift", "Button {\n} label: {\n  Image(systemName: \"info.circle\").hubTouchTarget()\n}\n.buttonStyle(.bordered)"); len(got) != 1 {
		t.Fatalf("expected bordered label hubTouchTarget catch, got %v", got)
	}
	if got := checkAppleNoBorderedLabelHubTouchTarget("apps/apple/Pebble/Settings/SettingsRoutinesTab.swift", "FlowLayout {\n  Menu {\n  } label: {\n    Image(systemName: \"ellipsis.circle\").hubTouchTarget()\n  }\n  .fixedSize()\n}\n.buttonStyle(.bordered)"); len(got) != 1 {
		t.Fatalf("expected container-bordered label hubTouchTarget catch, got %v", got)
	}
	if got := checkAppleNoBorderedLabelHubTouchTarget("apps/apple/Pebble/ChatView.swift", "Button {\n} label: {\n  Image(systemName: \"xmark\").hubTouchTarget()\n}\n.buttonStyle(.plain)"); len(got) != 0 {
		t.Fatalf("expected plain icon button hubTouchTarget pass, got %v", got)
	}
	if got := checkAppleNoNestedSelectionListRowStyle("apps/apple/Pebble/Stage/StageTabBar.swift", "HStack(spacing: 0) {\n  Button { } label: { Text(\"Tab\") }\n  .buttonStyle(HubListRowButtonStyle(selected: active, cornerRadius: 10))\n}\n.background(\n  RoundedRectangle(cornerRadius: 10).fill(active ? p.s1 : Color.clear)\n)"); len(got) != 1 {
		t.Fatalf("expected nested selection list row style catch, got %v", got)
	}
	if got := checkAppleNoNestedSelectionListRowStyle("apps/apple/Pebble/Stage/StageTabBar.swift", "HStack(spacing: 0) {\n  Button { } label: { Text(\"Tab\") }\n  .buttonStyle(StageTabTriggerButtonStyle())\n}\n.background(\n  RoundedRectangle(cornerRadius: 10).fill(active ? p.s1 : Color.clear)\n)"); len(got) != 0 {
		t.Fatalf("expected single-layer tab background pass, got %v", got)
	}
	if got := checkAppleNoHardcodedPaletteHex("apps/apple/Pebble/Settings/Foo.swift", "Color(hex: \"#1c1c1e\")"); len(got) != 1 {
		t.Fatalf("expected hardcoded palette hex catch, got %v", got)
	}
	if got := checkAppleNoHardcodedPaletteHex("apps/apple/Pebble/ComposerStyles.swift", "Color(hex: \"#ffffff\")"); len(got) != 1 {
		t.Fatalf("expected hardcoded white literal hex catch, got %v", got)
	}
	if got := checkAndroidNoShrunkenIconButtons("apps/android/app/src/main/java/ai/pebble/android/ui/Foo.kt", "IconButton(onClick = {}, modifier = Modifier.size(32.dp)) { Icon(...) }"); len(got) != 1 {
		t.Fatalf("expected shrunken Android IconButton catch, got %v", got)
	}
	if got := checkAndroidNoShrunkenIconButtons("apps/android/app/src/main/java/ai/pebble/android/ui/Foo.kt", "IconButton(onClick = {}, modifier = Modifier.size(48.dp)) { Icon(...) }"); len(got) != 0 {
		t.Fatalf("expected 48dp IconButton pass, got %v", got)
	}
	if got := checkLiveActivityTimerLayout("apps/apple/PebbleLiveActivity/Foo.swift", "HStack {\n  Text(timerInterval: start...Date.distantFuture, countsDown: false)\n}\n.fixedSize()"); len(got) != 2 {
		t.Fatalf("expected distantFuture + fixedSize catches, got %v", got)
	}
	if got := checkLiveActivityTimerLayout("apps/apple/PebbleLiveActivity/Foo.swift", "HStack {\n  Text(timerInterval: model.timerRange, countsDown: false)\n    .frame(maxWidth: 64, alignment: .trailing)\n}"); len(got) != 0 {
		t.Fatalf("expected bounded Live Activity timer pass, got %v", got)
	}
	if got := checkLiveActivityNoElapsedTimer("apps/apple/PebbleLiveActivity/Foo.swift", "Text(timerInterval: range, countsDown: false)\nText(date, style: .timer)"); len(got) != 2 {
		t.Fatalf("expected Live Activity elapsed timer catches, got %v", got)
	}
	if got := checkLiveActivityNoElapsedTimer("apps/apple/PebbleLiveActivity/Foo.swift", "Text(date, style: .timer)\n  .font(.custom(\"PebbleDotsBright\", fixedSize: 10))"); len(got) != 1 {
		t.Fatalf("expected custom-font 1Hz timer in Live Activity to be rejected, got %v", got)
	}
	if got := checkAndroidNoChronometer("apps/android/app/src/main/java/ai/pebble/android/notify/NotificationHelper.kt", "builder.setUsesChronometer(true)"); len(got) != 1 {
		t.Fatalf("expected Android chronometer catch, got %v", got)
	}
	if got := checkAndroidNoChronometer("apps/android/app/src/main/java/ai/pebble/android/notify/NotificationHelper.kt", "builder.setUsesChronometer(false)"); len(got) != 0 {
		t.Fatalf("expected Android disabled chronometer pass, got %v", got)
	}
	if got := checkAppleInsetGroupedListNoDoubleMinHeight("apps/apple/Pebble/Settings/Foo.swift", "List {\n  Button {} label: {\n    Text(\"Row\").frame(maxWidth: .infinity, minHeight: platformMinHitTarget)\n  }\n}\n.hubColumnList(compact: true, page: p.page)"); len(got) != 1 {
		t.Fatalf("expected insetGrouped List minHeight double-inflation catch, got %v", got)
	}
	if got := checkAppleInsetGroupedListNoDoubleMinHeight("apps/apple/Pebble/Settings/Foo.swift", "List {\n  Button {} label: {\n    Text(\"Row\").frame(maxWidth: .infinity, alignment: .leading)\n  }\n}\n.hubColumnList(compact: true, page: p.page)"); len(got) != 0 {
		t.Fatalf("expected native insetGrouped List row pass, got %v", got)
	}
}
func checkAppleInsetGroupedListNoDoubleMinHeight(rel, src string) []string {
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if tr := strings.TrimSpace(line); tr != "List {" && !strings.HasPrefix(tr, "List(") {
			continue
		}
		end := braceBlockEnd(lines, i)
		if end == -1 {
			continue
		}
		chainEnd := modifierChainEnd(lines, end)
		if chain := linesRange(lines, end, 0, chainEnd-end); !strings.Contains(chain, ".hubColumnList(") && !strings.Contains(chain, ".listStyle(.insetGrouped)") {
			continue
		}
		if body := linesRange(lines, i, 0, end-i); strings.Contains(body, ".listRowInsets(") {
			continue
		}
		for j := i; j <= end; j++ {
			if strings.Contains(lines[j], "minHeight: platformMinHitTarget") {
				violations = append(violations, fmt.Sprintf("%s:%d: minHeight: platformMinHitTarget inside insetGrouped List stacks on top of system listRowInsets (~71pt rows); rely on native List row sizing instead", rel, j+1))
			}
		}
	}
	return violations
}
func TestAppleInsetGroupedListNoDoubleMinHeight(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleInsetGroupedListNoDoubleMinHeight(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("Apple insetGrouped List row height inflation violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAndroidTypographyMatchesMaterial3Scale(t *testing.T) {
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
	src := string(coreRaw) + "\n" + string(raw)
	required := []string{"val secondary = 14.sp", "val body = 16.sp", "val cardTitle = 16.sp", "labelLarge = TextStyle(fontSize = PebbleFont.secondary"}
	for _, needle := range required {
		if !strings.Contains(src, needle) {
			t.Fatalf("Theme.kt missing Material 3 typography token %q", needle)
		}
	}
}
func TestAppleNoNestedSettingsNavigationDestination(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, rel := range []string{"apps/apple/Pebble/BotListView.swift", "apps/apple/Pebble/Settings/SettingsSidebarView.swift"} {
		raw, err := readFileCached(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if strings.Contains(string(raw), ".navigationDestination(") {
			t.Fatalf("%s must not attach .navigationDestination(...) directly; compact Settings must use a dedicated NavigationStack(path:) to avoid SwiftUI NavigationSplitView infinite layout/update loops on iOS", rel)
		}
	}
}

func checkAppleSwipeActionsExplicitSafeTint(rel, src string) []string {
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		loc := reSwipeActionsCall.FindStringIndex(line)
		if loc == nil {
			continue
		}
		braceCol := strings.IndexByte(line[loc[0]:], '{')
		if braceCol == -1 {
			continue
		}
		end := braceBlockEndFromCol(lines, i, loc[0]+braceCol)
		if end == -1 {
			continue
		}
		for j := i; j <= end; j++ {
			bLoc := reButtonCall.FindStringIndex(lines[j])
			if bLoc == nil {
				continue
			}
			// Find button statement end (either matching brace or end of line chain).
			btnEnd := j
			if strings.Contains(lines[j][bLoc[0]:], "{") {
				if openOff := strings.IndexByte(lines[j][bLoc[0]:], '{'); openOff != -1 {
					if closeLine := braceBlockEndFromCol(lines, j, bLoc[0]+openOff); closeLine != -1 {
						btnEnd = advanceTrailingClosures(lines, closeLine)
					}
				}
			}
			// Inspect the button text + trailing modifiers up to its own line end or chain end.
			stmtEnd := modifierChainEnd(lines, btnEnd)
			if stmtEnd > end {
				stmtEnd = end
			}
			btnChunk := linesRange(lines, j, 0, stmtEnd-j)
			// For single-line statements with multiple buttons or closing braces, limit to the button's own slice.
			if btnEnd == j && j == stmtEnd {
				btnChunk = lines[j][bLoc[0]:]
			} else if strings.Contains(lines[j], ".swipeActions") && j == end {
				btnChunk = lines[j][bLoc[0]:]
			}
			tintMatch := reTintExpr.FindStringSubmatch(btnChunk)
			if len(tintMatch) < 2 {
				violations = append(violations, fmt.Sprintf("%s:%d: .swipeActions Button missing explicit safe .tint(...) (inherits monochrome accent #f3f1ee on dark iOS 26/27 Liquid Glass -> white-on-white): %s", rel, j+1, strings.TrimSpace(lines[j])))
				continue
			}
			tintArg := strings.TrimSpace(tintMatch[1])
			if reUnsafeSwipeTint.MatchString(tintArg) {
				violations = append(violations, fmt.Sprintf("%s:%d: .swipeActions Button uses unsafe monochrome/white .tint(%s) (causes white-on-white on dark Liquid Glass): %s", rel, j+1, tintArg, strings.TrimSpace(lines[j])))
				continue
			}
			if reDestructiveRole.MatchString(btnChunk) && !reSafeDestructiveTint.MatchString(tintArg) {
				violations = append(violations, fmt.Sprintf("%s:%d: destructive .swipeActions Button must use explicit .tint(p.danger) or .tint(.red), got .tint(%s): %s", rel, j+1, tintArg, strings.TrimSpace(lines[j])))
			}
		}
	}
	return violations
}

func TestAppleSwipeActionsExplicitSafeTint(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleSwipeActionsExplicitSafeTint(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("Apple .swipeActions explicit safe tint violations:\n%s", strings.Join(all, "\n"))
	}
}

func checkAppleNoCustomSheetPresentationOverrides(rel, src string) []string {
	lines := stripCommentsLineByLine(src)
	rawLines := strings.Split(src, "\n")
	var violations []string
	for i, line := range lines {
		if i < len(rawLines) && strings.Contains(rawLines[i], "nativecheck:allow") {
			continue
		}
		if rePresentationCornerRadiusCall.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: hardcoded .presentationCornerRadius(...) overrides iOS native concentric sheet corners (remove to use system native .sheet): %s", rel, i+1, strings.TrimSpace(line)))
		}
		if rePresentationBackgroundCall.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: .presentationBackground(...) overrides iOS native Liquid Glass sheet surface (remove to use system native .sheet): %s", rel, i+1, strings.TrimSpace(line)))
		}
	}
	return violations
}

func TestAppleNoCustomSheetPresentationOverrides(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleNoCustomSheetPresentationOverrides(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("Apple custom sheet presentation override violations:\n%s", strings.Join(all, "\n"))
	}
}

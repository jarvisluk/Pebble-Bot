package nativecheck

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	reSheetCall               = regexp.MustCompile(`\.sheet\s*\(`)
	rePopoverCall             = regexp.MustCompile(`\.popover\s*\(`)
	reHubSheetFrameCall       = regexp.MustCompile(`\.hubSheetFrame\s*\(`)
	reFramedSheetTargetView   = regexp.MustCompile(`\b(?:SheetHost|MediaPreviewSheet|CollabSheetView|ShareSheet|ProjectAddSheet|ProjectCloneSheet|ProjectAdoptSheet|ProjectRenameSheet|ProjectHistoryDiffSheet|ProjectBranchesSheet)\s*\(`)
	reRaw44FrameCall          = regexp.MustCompile(`\.frame\s*\([^)]*(?:minWidth|minHeight|width|height)\s*:\s*44(?:\.0)?\b`)
	reRawControlSizeGlobal    = regexp.MustCompile(`\.controlSize\s*\(\s*\.(?:small|mini|regular|large)\b`)
	reGlobalCapsuleFill       = regexp.MustCompile(`(?:in:\s*Capsule\s*\(|\.clipShape\s*\(\s*Capsule\s*\(|\bCapsule\s*\([^)]*\)\s*\.fill\s*\(|\bRoundedRectangle\s*\([^)]*\).*?\.fill\s*\(\s*p\.accent\b)`)
	reLabelClosureDecl        = regexp.MustCompile(`\}\s*label\s*:\s*\{`)
	reNonIconTextExpr         = regexp.MustCompile(`\bText\s*\(|\bLabel\s*\([^)]*"[^"]+"\s*,|\bLabel\s*\(\s*(?:hub\.)?t\s*\(|L\.t\s*\(|\bLabel\s*\{|(?:Button|Menu)\s*\(\s*(?:"[^"]+"|(?:hub\.)?t\s*\(|L\.t\s*\()|\btabLabel\s*\(`)
	reHasImageExpr            = regexp.MustCompile(`\bImage\s*\(|\bHubLoadingLabel\b|\.labelStyle\s*\(\s*\.iconOnly\s*\)`)
	reHasAccessibilityLabel   = regexp.MustCompile(`\.accessibilityLabel\s*\(`)
	reHasHelpModifier         = regexp.MustCompile(`\.help\s*\(`)
	rePopoverCompactAdaptCall    = regexp.MustCompile(`\.presentationCompactAdaptation\s*\(`)
	rePopoverCompactAdaptPopover = regexp.MustCompile(`\.presentationCompactAdaptation\s*\(\s*\.popover\s*\)`)
	reSheetPopoverContent        = regexp.MustCompile(`\b(?:CollabSheetView|ChatSettingsSheet|ModelPickerSheet|HubSheetScaffold)\s*\(`)
	reIfOSIOSOnly             = regexp.MustCompile(`^\s*#if\s+os\s*\(\s*iOS\s*\)`)
	reIfOSMacOnly             = regexp.MustCompile(`^\s*#(?:if|elseif)\s+os\s*\(\s*macOS\s*\)`)
	reViewThatFitsCall        = regexp.MustCompile(`\bViewThatFits\b`)
	reFixedSizeVerticalTrue   = regexp.MustCompile(`\.fixedSize\s*\(\s*horizontal\s*:\s*false\s*,\s*vertical\s*:\s*true\s*\)`)
	reMinHeightZeroFrame      = regexp.MustCompile(`\.frame\s*\([^)]*minHeight\s*:\s*0(?:\.0)?\b`)
)

func linesInIOSOnlyBranch(lines []string) []bool {
	inIOS := make([]bool, len(lines))
	type branchState struct {
		isIOS bool
	}
	var stack []branchState
	currentIOS := false
	for i, raw := range lines {
		tr := strings.TrimSpace(raw)
		if reDirectiveIf.MatchString(tr) {
			ios := reIfOSIOSOnly.MatchString(tr) || strings.Contains(tr, "!os(macOS)")
			stack = append(stack, branchState{isIOS: ios})
			currentIOS = false
			for _, s := range stack {
				if s.isIOS {
					currentIOS = true
					break
				}
			}
			continue
		}
		if reDirectiveElse.MatchString(tr) || strings.HasPrefix(tr, "#elseif") {
			if len(stack) > 0 {
				stack[len(stack)-1].isIOS = strings.Contains(tr, "os(iOS)")
			}
			currentIOS = false
			for _, s := range stack {
				if s.isIOS {
					currentIOS = true
					break
				}
			}
			continue
		}
		if reDirectiveEndif.MatchString(tr) {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			currentIOS = false
			for _, s := range stack {
				if s.isIOS {
					currentIOS = true
					break
				}
			}
			continue
		}
		inIOS[i] = currentIOS
	}
	return inIOS
}
func collectFramedSheetHelpers(src string) map[string]bool {
	helpers := map[string]bool{}
	lines := stripCommentsLineByLine(src)
	reFunc := regexp.MustCompile(`^\s*(?:private\s+|fileprivate\s+)?(?:@ViewBuilder\s+)?(?:private\s+)?(?:func|var)\s+([a-zA-Z0-9_]+)`)
	for i, line := range lines {
		if strings.Contains(line, "func ") || (strings.Contains(line, "var ") && strings.Contains(line, ": some View")) {
			m := reFunc.FindStringSubmatch(line)
			if len(m) < 2 {
				continue
			}
			if end := braceBlockEnd(lines, i); end > i {
				chainEnd := modifierChainEnd(lines, end)
				if body := linesRange(lines, i, 0, chainEnd-i); reHubSheetFrameCall.MatchString(body) {
					helpers[m[1]] = true
				}
			}
		}
	}
	return helpers
}
func checkAppleMacSheetsHaveFrame(rel, src string) []string {
	if rel == "apps/apple/Pebble/Platform.swift" || rel == "apps/apple/Pebble/HubPrimitives.swift" || rel == "apps/apple/Pebble/QRScannerView.swift" {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	iosOnly := linesInIOSOnlyBranch(lines)
	framedHelpers := collectFramedSheetHelpers(src)
	var violations []string
	for i, line := range lines {
		if iosOnly[i] || !reSheetCall.MatchString(line) {
			continue
		}
		end := braceBlockEnd(lines, i)
		if end == -1 {
			continue
		}
		end = advanceTrailingClosures(lines, end)
		block := linesRange(lines, i, 0, end-i)
		if reHubSheetFrameCall.MatchString(block) || reFramedSheetTargetView.MatchString(block) {
			continue
		}
		calledFramedHelper := false
		for helper := range framedHelpers {
			if strings.Contains(block, helper) {
				calledFramedHelper = true
				break
			}
		}
		if calledFramedHelper {
			continue
		}
		violations = append(violations, fmt.Sprintf("%s:%d: macOS-capable .sheet(...) missing .hubSheetFrame(width:height:): %s", rel, i+1, strings.TrimSpace(line)))
	}
	return violations
}
func checkAppleNoRaw44ptInSharedViews(rel, src string) []string {
	if rel == "apps/apple/Pebble/Platform.swift" || rel == "apps/apple/Pebble/QRScannerView.swift" {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	iosOnly := linesInIOSOnlyBranch(lines)
	var violations []string
	for i, line := range lines {
		if iosOnly[i] {
			continue
		}
		if reRaw44FrameCall.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: hardcoded 44pt .frame in shared view (use platformMinHitTarget / composerControlHeight): %s", rel, i+1, strings.TrimSpace(line)))
		}
	}
	return violations
}
func checkAppleNoRawControlSize(rel, src string) []string {
	if rel == "apps/apple/Pebble/Platform.swift" || rel == "apps/apple/Pebble/PebblePermissionDragGuidePanel.swift" {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !reRawControlSizeGlobal.MatchString(line) {
			continue
		}
		if strings.Contains(line, "platformIsTouch") {
			continue
		}
		violations = append(violations, fmt.Sprintf("%s:%d: raw .controlSize(.small/.mini/.regular/.large) (use platformControlSize / platformSwitchControlSize / platformProgressControlSize / platformInlineProgressControlSize): %s", rel, i+1, strings.TrimSpace(line)))
	}
	return violations
}
func advanceInteractiveClosures(lines []string, end int) int {
	for end < len(lines) {
		cur := lines[end]
		if idx := strings.LastIndex(cur, "}"); idx != -1 && strings.Contains(cur[idx+1:], "{") {
			if next := braceBlockEndFromCol(lines, end, idx+1); next > end {
				end = next
				continue
			}
		}
		if end+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[end+1]), "label:") && strings.Contains(lines[end+1], "{") {
			if next := braceBlockEnd(lines, end+1); next > end {
				end = next
				continue
			}
		}
		break
	}
	return end
}
func checkAppleNoHandDrawnCapsulePlainButtonsGlobal(rel, src string) []string {
	if rel == "apps/apple/Pebble/Platform.swift" {
		return nil
	}
	if (!strings.Contains(src, "Button") && !strings.Contains(src, "Menu")) ||
		!strings.Contains(src, ".plain") ||
		(!strings.Contains(src, "Capsule") && !strings.Contains(src, "RoundedRectangle")) {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !strings.Contains(line, "Button") && !strings.Contains(line, "Menu") {
			continue
		}
		if !reInteractiveStarter.MatchString(strings.TrimSpace(line)) {
			continue
		}
		end := braceBlockEnd(lines, i)
		if end == -1 {
			continue
		}
		end = advanceInteractiveClosures(lines, end)
		chainEnd := modifierChainEnd(lines, end)
		if fullBlock := linesRange(lines, i, 0, chainEnd-i); !rePlainButtonStyle.MatchString(fullBlock) {
			continue
		}
		if innerAndModifiers := linesRange(lines, i, 0, chainEnd-i); reGlobalCapsuleFill.MatchString(innerAndModifiers) {
			violations = append(violations, fmt.Sprintf("%s:%d: hand-drawn Capsule/pill Button with .buttonStyle(.plain) (use native .bordered/.borderedProminent): %s", rel, i+1, strings.TrimSpace(line)))
		}
	}
	return violations
}
func checkApplePopoversAdaptToCompact(rel, src string) []string {
	if rel == "apps/apple/Pebble/Platform.swift" || !strings.Contains(src, ".popover") {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !strings.Contains(line, ".popover") || !rePopoverCall.MatchString(line) {
			continue
		}
		end := braceBlockEnd(lines, i)
		if end == -1 {
			continue
		}
		block := linesRange(lines, i, 0, end-i)
		if reSheetPopoverContent.MatchString(block) {
			if rePopoverCompactAdaptPopover.MatchString(block) {
				violations = append(violations, fmt.Sprintf("%s:%d: sheet-style .popover(...) must not use .presentationCompactAdaptation(.popover) (use .sheet or omit so iOS Compact adapts to sheet): %s", rel, i+1, strings.TrimSpace(line)))
			}
			continue
		}
		if rePopoverCompactAdaptCall.MatchString(block) {
			continue
		}
		violations = append(violations, fmt.Sprintf("%s:%d: HUD .popover(...) missing explicit .presentationCompactAdaptation(.popover) for iOS/iPadOS Compact (sheet-like popovers should use .sheet or omit it): %s", rel, i+1, strings.TrimSpace(line)))
	}
	return violations
}
func checkAppleCommandsOnBothMacAndIPad(src string) []string {
	var violations []string
	if !strings.Contains(src, "struct HubAppCommands: Commands") {
		violations = append(violations, "PebbleApp.swift: missing shared HubAppCommands struct for iPadOS and macOS")
	}
	if !strings.Contains(src, "SidebarCommands()") {
		violations = append(violations, "PebbleApp.swift: HubAppCommands missing SidebarCommands()")
	}
	if strings.Contains(src, "CommandGroup(after: .newItem)") {
		violations = append(violations, "PebbleApp.swift: CommandGroup(after: .newItem) creates duplicate Cmd+N on macOS; use CommandGroup(replacing: .newItem)")
	}
	if !strings.Contains(src, "CommandGroup(replacing: .newItem)") {
		violations = append(violations, "PebbleApp.swift: missing CommandGroup(replacing: .newItem)")
	}
	if !strings.Contains(src, "CommandGroup(replacing: .appSettings)") {
		violations = append(violations, "PebbleApp.swift: missing CommandGroup(replacing: .appSettings)")
	}
	if !strings.Contains(src, ".hubOpenDesktop") {
		violations = append(violations, "PebbleApp.swift: HubAppCommands missing .hubOpenDesktop (Cmd+Shift+D)")
	}
	lines := strings.Split(src, "\n")
	iosCommands := false
	macCommands := false
	appStart := -1
	appEnd := len(lines) - 1
	for i, line := range lines {
		if strings.Contains(line, "struct PebbleApp: App") {
			appStart = i
			if end := braceBlockEnd(lines, i); end != -1 {
				appEnd = end
			}
			break
		}
	}
	if appStart != -1 {
		mode := ""
		depth := 0
		for i := appStart; i <= appEnd; i++ {
			tr := strings.TrimSpace(lines[i])
			if reDirectiveIf.MatchString(tr) {
				if depth == 0 && reIfOSIOSOnly.MatchString(tr) {
					mode = "ios"
				} else if depth > 0 {
					depth++
					continue
				}
				depth++
			} else if strings.HasPrefix(tr, "#elseif") && depth == 1 {
				if reIfOSMacOnly.MatchString(tr) {
					mode = "mac"
				} else {
					mode = ""
				}
			} else if reDirectiveElse.MatchString(tr) && depth == 1 {
				mode = ""
			} else if reDirectiveEndif.MatchString(tr) {
				if depth > 0 {
					depth--
				}
				if depth == 0 {
					mode = ""
				}
			}
			if strings.Contains(tr, "HubAppCommands(hub:") {
				if mode == "ios" {
					iosCommands = true
				} else if mode == "mac" {
					macCommands = true
				}
			}
		}
	}
	if !iosCommands {
		violations = append(violations, "PebbleApp.swift: #if os(iOS) scene must attach .commands { HubAppCommands(hub: hub) } for iPadOS keyboard shortcuts")
	}
	if !macCommands {
		violations = append(violations, "PebbleApp.swift: #elseif os(macOS) scene must attach .commands { HubAppCommands(hub: hub) }")
	}
	if rootIdx := strings.Index(src, "struct RootView:"); rootIdx == -1 {
		violations = append(violations, "PebbleApp.swift: missing RootView")
	} else {
		rootSrc := src[rootIdx:]
		if !strings.Contains(rootSrc, ".hubOpenSettings") {
			violations = append(violations, "PebbleApp.swift: RootView missing .onReceive for .hubOpenSettings (iPadOS Cmd+,)")
		}
		if !strings.Contains(rootSrc, ".hubNewBot") {
			violations = append(violations, "PebbleApp.swift: RootView missing .onReceive for .hubNewBot (iPadOS Cmd+N)")
		}
		if !strings.Contains(rootSrc, ".hubOpenDesktop") {
			violations = append(violations, "PebbleApp.swift: RootView missing .onReceive for .hubOpenDesktop (iPadOS Cmd+Shift+D)")
		}
	}
	return violations
}
func extractInteractiveLabelSlice(lines []string, starterLine, closureEnd int) string {
	for k := starterLine + 1; k <= closureEnd; k++ {
		if reLabelClosureDecl.MatchString(lines[k]) {
			if lblEnd := braceBlockEnd(lines, k); lblEnd != -1 && lblEnd <= closureEnd {
				return linesRange(lines, k, 0, lblEnd-k)
			}
		}
	}
	return linesRange(lines, starterLine, 0, closureEnd-starterLine)
}
func checkAppleIconButtonsHaveA11yAndHelp(rel, src string) []string {
	if rel == "apps/apple/Pebble/Platform.swift" || rel == "apps/apple/Pebble/QRScannerView.swift" || strings.HasPrefix(rel, "apps/apple/Pebble/Markdown/") {
		return nil
	}
	if !strings.Contains(src, "Button") && !strings.Contains(src, "Menu") {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	iosOnly := linesInIOSOnlyBranch(lines)
	var violations []string
	for i, line := range lines {
		if iosOnly[i] {
			continue
		}
		if !strings.Contains(line, "Button") && !strings.Contains(line, "Menu") {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if !reInteractiveStarter.MatchString(trimmed) {
			continue
		}
		firstEnd := braceBlockEnd(lines, i)
		if firstEnd == -1 {
			continue
		}
		fullEnd := advanceInteractiveClosures(lines, firstEnd)
		chainEnd := modifierChainEnd(lines, fullEnd)
		labelSlice := extractInteractiveLabelSlice(lines, i, fullEnd)
		modSlice := linesRange(lines, fullEnd, 0, chainEnd-fullEnd)
		combined := labelSlice + "\n" + modSlice
		hasIconOnly := reHasImageExpr.MatchString(labelSlice) && !reNonIconTextExpr.MatchString(labelSlice)
		if strings.Contains(combined, ".labelStyle(.iconOnly)") {
			hasIconOnly = true
		}
		if !hasIconOnly {
			continue
		}
		hasA11y := reHasAccessibilityLabel.MatchString(modSlice)
		hasHelp := reHasHelpModifier.MatchString(modSlice)
		if !hasA11y {
			violations = append(violations, fmt.Sprintf("%s:%d: icon-only control missing .accessibilityLabel(...): %s", rel, i+1, trimmed))
		}
		if !hasHelp {
			violations = append(violations, fmt.Sprintf("%s:%d: icon-only control missing .help(...) tooltip for macOS/iPadOS pointer hover: %s", rel, i+1, trimmed))
		}
	}
	return violations
}
func TestAppleMacSheetsHaveFrame(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleMacSheetsHaveFrame(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("macOS sheet sizing violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAppleNoRaw44ptInSharedViews(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleNoRaw44ptInSharedViews(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("hardcoded 44pt frame violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAppleNoRawControlSize(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleNoRawControlSize(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("raw .controlSize violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAppleNoHandDrawnCapsulePlainButtonsGlobal(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleNoHandDrawnCapsulePlainButtonsGlobal(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("hand-drawn Capsule + .plain button violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestApplePopoversAdaptToCompact(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkApplePopoversAdaptToCompact(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("popover compact adaptation violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAppleCommandsOnBothMacAndIPad(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := readFileCached(filepath.Join(root, "apps/apple/Pebble/PebbleApp.swift"))
	if err != nil {
		t.Fatalf("read PebbleApp.swift: %v", err)
	}
	if violations := checkAppleCommandsOnBothMacAndIPad(string(raw)); len(violations) > 0 {
		t.Fatalf("Apple Commands / iPadOS shortcuts violations:\n%s", strings.Join(violations, "\n"))
	}
}
func TestAppleIconButtonsHaveA11yAndHelp(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleIconButtonsHaveA11yAndHelp(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("Apple icon-only accessibility / help tooltip violations:\n%s", strings.Join(all, "\n"))
	}
}
func TestAppleMacComposerHidesPlaceholderDuringIMEComposition(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := readFileCached(filepath.Join(root, "apps/apple/Pebble/Platform.swift"))
	if err != nil {
		t.Fatalf("read Platform.swift: %v", err)
	}
	src := string(raw)
	if !strings.Contains(src, "if text.isEmpty && !hasMarkedText") {
		t.Fatalf("HubComposerTextView must hide placeholder while IME marked text is active")
	}
	if !strings.Contains(src, "override func setMarkedText(") || !strings.Contains(src, "override func unmarkText()") {
		t.Fatalf("HubNSComposerTextView must override setMarkedText and unmarkText to track IME composition")
	}
}
func checkAppleNoUnboundedFixedSizeInViewThatFits(rel, src string) []string {
	lines := stripCommentsLineByLine(src)
	var out []string
	for i := 0; i < len(lines); i++ {
		if !reViewThatFitsCall.MatchString(lines[i]) {
			continue
		}
		depth := 0
		started := false
		for j := i; j < len(lines) && j < i+60; j++ {
			if strings.Contains(lines[j], "{") {
				started = true
			}
			depth += strings.Count(lines[j], "{") - strings.Count(lines[j], "}")
			if reFixedSizeVerticalTrue.MatchString(lines[j]) {
				out = append(out, fmt.Sprintf("%s:%d: %s", rel, j+1, strings.TrimSpace(lines[j])))
			}
			if started && depth <= 0 {
				break
			}
		}
	}
	return out
}
func checkAppleRootSplitViewPanesClampMinHeight(src string) []string {
	lines := stripCommentsLineByLine(src)
	start := -1
	for i, line := range lines {
		if strings.Contains(line, "NavigationSplitView(") || strings.Contains(line, "NavigationSplitView {") {
			start = i
			break
		}
	}
	if start < 0 {
		return []string{"PebbleApp.swift: missing NavigationSplitView in RootView"}
	}
	end := min(len(lines), start+80)
	if block := strings.Join(lines[start:end], "\n"); len(reMinHeightZeroFrame.FindAllStringIndex(block, -1)) < 3 {
		return []string{"PebbleApp.swift: NavigationSplitView sidebar, detail, and inspector panes must each clamp .frame(...minHeight: 0) to prevent NSSplitView height inflation"}
	}
	return nil
}
func TestAppleNoUnboundedFixedSizeInViewThatFits(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var all []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, _ := filepath.Rel(root, abs)
		all = append(all, checkAppleNoUnboundedFixedSizeInViewThatFits(filepath.ToSlash(rel), string(raw))...)
	}
	if len(all) > 0 {
		t.Fatalf("ViewThatFits contains .fixedSize(horizontal: false, vertical: true), which explodes macOS NSSplitView minHeight on zero-width probing:\n%s", strings.Join(all, "\n"))
	}
}
func extractSwiftStructBlock(src, decl string) (string, bool) {
	lines := stripCommentsLineByLine(src)
	start := -1
	for i, line := range lines {
		if strings.Contains(line, decl) {
			start = i
			break
		}
	}
	if start < 0 {
		return "", false
	}
	depth := 0
	started := false
	for j := start; j < len(lines); j++ {
		if strings.Contains(lines[j], "{") {
			started = true
		}
		depth += strings.Count(lines[j], "{") - strings.Count(lines[j], "}")
		if started && depth <= 0 {
			return strings.Join(lines[start:j+1], "\n"), true
		}
	}
	return "", false
}
func checkAppleMacTopScrollFadeGuard(platformSrc, chatSrc, detailSrc string) []string {
	var out []string
	if toolbarBlock, ok := extractSwiftStructBlock(platformSrc, "struct MacSeamlessWindowToolbarModifier"); !ok {
		out = append(out, "Platform.swift: missing MacSeamlessWindowToolbarModifier")
	} else {
		if !strings.Contains(toolbarBlock, "#available(macOS 26.0") {
			out = append(out, "Platform.swift: MacSeamlessWindowToolbarModifier must keep native macOS 26+ windowToolbar for native top scroll-edge fade")
		}
	}
	if !strings.Contains(platformSrc, "func hubChatTopScrollEdge(") {
		out = append(out, "Platform.swift: missing hubChatTopScrollEdge")
	} else {
		if !strings.Contains(platformSrc, "#available(iOS 26.0, macOS 26.0") || !strings.Contains(platformSrc, ".scrollEdgeEffectStyle(.soft, for: .top)") {
			out = append(out, "Platform.swift: hubChatTopScrollEdge must use native .scrollEdgeEffectStyle(.soft, for: .top) on macOS 26+")
		}
	}
	if strings.Contains(platformSrc, ".scrollEdgeEffectHidden(true, for: .top)") {
		out = append(out, "Platform.swift: do not hide native macOS 26+ top scroll edge behind a custom black gradient")
	}
	if !strings.Contains(chatSrc, ".hubChatTopScrollEdge(") {
		out = append(out, "ChatView.swift: chat ScrollView must apply .hubChatTopScrollEdge(...)")
	}
	if !strings.Contains(detailSrc, ".hubChatTopScrollEdge(") {
		out = append(out, "BotDetailView.swift: inspector ScrollView must apply .hubChatTopScrollEdge(...)")
	}
	return out
}
func TestAppleMacTopScrollFadeGuard(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	platformRaw, err := readFileCached(filepath.Join(root, "apps/apple/Pebble/Platform.swift"))
	if err != nil {
		t.Fatalf("read Platform.swift: %v", err)
	}
	chatRaw, err := readFileCached(filepath.Join(root, "apps/apple/Pebble/ChatView.swift"))
	if err != nil {
		t.Fatalf("read ChatView.swift: %v", err)
	}
	detailRaw, err := readFileCached(filepath.Join(root, "apps/apple/Pebble/BotDetailView.swift"))
	if err != nil {
		t.Fatalf("read BotDetailView.swift: %v", err)
	}
	if violations := checkAppleMacTopScrollFadeGuard(string(platformRaw), string(chatRaw), string(detailRaw)); len(violations) > 0 {
		t.Fatalf("macOS top scroll-edge fade guard violations:\n%s", strings.Join(violations, "\n"))
	}
}
func checkAppleFloatingComposerBackdropGuard(primitivesSrc, settingsSrc string) []string {
	var out []string
	barBlock, ok := extractSwiftFuncBlock(primitivesSrc, "func hubFloatingComposerBar")
	if !ok {
		out = append(out, "HubPrimitives.swift: missing hubFloatingComposerBar")
	} else {
		if strings.Contains(barBlock, ".safeAreaBar(") {
			out = append(out, "HubPrimitives.swift: hubFloatingComposerBar must not use .safeAreaBar (causes full-width NSScrollPocket/BackdropView rectangular blur leak behind floating composer)")
		}
		if strings.Contains(barBlock, ".scrollEdgeEffectStyle(.soft, for: .bottom)") {
			out = append(out, "HubPrimitives.swift: hubFloatingComposerBar must not apply .scrollEdgeEffectStyle(.soft, for: .bottom)")
		}
		if strings.Contains(barBlock, "LinearGradient(") {
			out = append(out, "HubPrimitives.swift: hubFloatingComposerBar must not paint a full-width LinearGradient backdrop over composer/attachments")
		}
		if !strings.Contains(barBlock, ".safeAreaInset(edge: .bottom, spacing: 0)") {
			out = append(out, "HubPrimitives.swift: hubFloatingComposerBar must attach via .safeAreaInset(edge: .bottom, spacing: 0)")
		}
		if !strings.Contains(barBlock, ".scrollEdgeEffectHidden(true, for: .bottom)") {
			out = append(out, "HubPrimitives.swift: hubFloatingComposerBar must call .scrollEdgeEffectHidden(true, for: .bottom) on iOS/macOS 26+")
		}
		if !strings.Contains(barBlock, ".hubIgnoreUndockedKeyboard()") {
			out = append(out, "HubPrimitives.swift: hubFloatingComposerBar must keep .hubIgnoreUndockedKeyboard() on iOS")
		}
	}
	if !strings.Contains(primitivesSrc, "func hubSafeAreaBar<Bar: View>(isPresented: Bool = true") {
		out = append(out, "HubPrimitives.swift: hubSafeAreaBar must support isPresented: Bool = true to avoid mounting empty safeAreaBar pockets on macOS 26+")
	}
	if strings.Contains(settingsSrc, ".hubSafeAreaBar(edge: .top") {
		out = append(out, "SettingsView.swift: pass isPresented: hasSubTabs to .hubSafeAreaBar so tabs without sub-tabs do not mount an empty safeAreaBar pocket")
	}
	return out
}
func extractSwiftFuncBlock(src, signaturePrefix string) (string, bool) {
	idx := strings.Index(src, signaturePrefix)
	if idx < 0 {
		return "", false
	}
	openIdx := strings.IndexByte(src[idx:], '{')
	if openIdx < 0 {
		return "", false
	}
	depth := 0
	for i := idx + openIdx; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return src[idx : i+1], true
			}
		}
	}
	return "", false
}
func TestAppleFloatingComposerBackdropGuard(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	primitivesRaw, err := readFileCached(filepath.Join(root, "apps/apple/Pebble/HubPrimitives.swift"))
	if err != nil {
		t.Fatalf("read HubPrimitives.swift: %v", err)
	}
	settingsRaw, err := readFileCached(filepath.Join(root, "apps/apple/Pebble/Settings/SettingsView.swift"))
	if err != nil {
		t.Fatalf("read SettingsView.swift: %v", err)
	}
	if violations := checkAppleFloatingComposerBackdropGuard(string(primitivesRaw), string(settingsRaw)); len(violations) > 0 {
		t.Fatalf("floating composer backdrop guard violations:\n%s", strings.Join(violations, "\n"))
	}
	badPrimitives := `
    @ViewBuilder func hubSafeAreaBar<Bar: View>(edge: VerticalEdge, fadeColor: Color? = nil, @ViewBuilder content: () -> Bar) -> some View { self }
    @ViewBuilder func hubFloatingComposerBar<Bar: View>(isPresented: Bool = true, fadeColor: Color?, @ViewBuilder content: () -> Bar) -> some View {
        self.scrollEdgeEffectStyle(.soft, for: .bottom).safeAreaBar(edge: .bottom, spacing: 0) { content().background(LinearGradient(colors: [], startPoint: .top, endPoint: .bottom)) }
    }
`
	if got := checkAppleFloatingComposerBackdropGuard(badPrimitives, ".hubSafeAreaBar(edge: .top, fadeColor: p.page) { if hasSubTabs {} }"); len(got) != 8 {
		t.Fatalf("expected 8 floating composer backdrop guard violations, got %d: %v", len(got), got)
	}
}
func TestAppleChatThreadUsesEagerVStackWithScrollAnchor(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, rel := range []string{
		"apps/apple/Pebble/ChatView.swift",
		"apps/apple/Pebble/Stage/StageTaskView.swift",
	} {
		raw, err := readFileCached(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		src := string(raw)
		if !strings.Contains(src, ".hubChatScrollAnchor()") {
			continue
		}
		if strings.Contains(src, "LazyVStack(") {
			t.Fatalf("%s pairs LazyVStack with .hubChatScrollAnchor(); use eager VStack (bounded by ChatTimelineWindow) so iOS cold-start refresh cannot leave unrealized blank rows", rel)
		}
		if strings.Contains(src, ".transition(reduceMotion ? .opacity : .opacity.combined(with: .offset(y: 8)))") {
			t.Fatalf("%s applies opacity/offset entrance .transition to timeline rows, which can leave rows stuck at opacity 0 on non-animated cold-start refresh", rel)
		}
	}
}
func TestAppleRootSplitViewPanesClampMinHeight(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := readFileCached(filepath.Join(root, "apps/apple/Pebble/PebbleApp.swift"))
	if err != nil {
		t.Fatalf("read PebbleApp.swift: %v", err)
	}
	if violations := checkAppleRootSplitViewPanesClampMinHeight(string(raw)); len(violations) > 0 {
		t.Fatalf("RootView split-view minHeight guard violations:\n%s", strings.Join(violations, "\n"))
	}
}
func TestAppleDesktopIPadMatchersCatchRegressions(t *testing.T) {
	t.Parallel()
	if got := checkAppleMacSheetsHaveFrame("apps/apple/Pebble/Foo.swift", "VStack {}\n.sheet(isPresented: $open) {\n  MyCustomView()\n}"); len(got) != 1 {
		t.Fatalf("expected unframed sheet catch, got %v", got)
	}
	if got := checkAppleMacSheetsHaveFrame("apps/apple/Pebble/Foo.swift", "VStack {}\n.sheet(isPresented: $open) {\n  MyCustomView()\n  .hubSheetFrame(width: 480, height: 480)\n}"); len(got) != 0 {
		t.Fatalf("expected framed sheet pass, got %v", got)
	}
	if got := checkAppleNoRaw44ptInSharedViews("apps/apple/Pebble/BotListView.swift", "Row()\n.frame(minHeight: 44)"); len(got) != 1 {
		t.Fatalf("expected raw 44pt catch, got %v", got)
	}
	if got := checkAppleNoRaw44ptInSharedViews("apps/apple/Pebble/BotListView.swift", "#if os(iOS)\nRow().frame(minHeight: 44)\n#endif"); len(got) != 0 {
		t.Fatalf("expected iOS-only raw 44pt pass, got %v", got)
	}
	if got := checkAppleNoRawControlSize("apps/apple/Pebble/MacSetupView.swift", "Button(\"OK\") {}\n.controlSize(.large)"); len(got) != 1 {
		t.Fatalf("expected raw .large controlSize catch, got %v", got)
	}
	if got := checkAppleNoRawControlSize("apps/apple/Pebble/ConnectView.swift", "Button(\"OK\") {}\n.controlSize(platformIsTouch ? .large : .regular)"); len(got) != 0 {
		t.Fatalf("expected platform-guarded controlSize pass, got %v", got)
	}
	if got := checkAppleNoHandDrawnCapsulePlainButtonsGlobal("apps/apple/Pebble/MacSetupView.swift", "Button(\"Go\") {}\n.background(Capsule().fill(p.accent))\n.buttonStyle(.plain)"); len(got) != 1 {
		t.Fatalf("expected global hand-drawn Capsule plain button catch, got %v", got)
	}
	if got := checkApplePopoversAdaptToCompact("apps/apple/Pebble/Chat/Foo.swift", "Badge()\n.popover(isPresented: $open) {\n  SmallInfo()\n}"); len(got) != 1 {
		t.Fatalf("expected unadapted HUD popover catch, got %v", got)
	}
	if got := checkApplePopoversAdaptToCompact("apps/apple/Pebble/Chat/Foo.swift", "Badge()\n.popover(isPresented: $open) {\n  SmallInfo()\n  .presentationCompactAdaptation(.popover)\n}"); len(got) != 0 {
		t.Fatalf("expected adapted HUD popover pass, got %v", got)
	}
	for _, sheetCall := range []string{"CollabSheetView()", "ChatSettingsSheet()", "ModelPickerSheet()", "HubSheetScaffold()"} {
		badSheet := fmt.Sprintf("Badge()\n.popover(isPresented: $open) {\n  %s\n  .presentationCompactAdaptation(.popover)\n}", sheetCall)
		if got := checkApplePopoversAdaptToCompact("apps/apple/Pebble/Chat/Foo.swift", badSheet); len(got) != 1 {
			t.Fatalf("expected sheet-style popover with .presentationCompactAdaptation(.popover) catch for %s, got %v", sheetCall, got)
		}
		goodSheet := fmt.Sprintf("Badge()\n.popover(isPresented: $open) {\n  %s\n  .presentationCompactAdaptation(.sheet)\n}", sheetCall)
		if got := checkApplePopoversAdaptToCompact("apps/apple/Pebble/Chat/Foo.swift", goodSheet); len(got) != 0 {
			t.Fatalf("expected sheet-style popover with .presentationCompactAdaptation(.sheet) pass for %s, got %v", sheetCall, got)
		}
		omittedSheet := fmt.Sprintf("Badge()\n.popover(isPresented: $open) {\n  %s\n}", sheetCall)
		if got := checkApplePopoversAdaptToCompact("apps/apple/Pebble/Chat/Foo.swift", omittedSheet); len(got) != 0 {
			t.Fatalf("expected sheet-style popover without .presentationCompactAdaptation pass for %s, got %v", sheetCall, got)
		}
	}
	if got := checkAppleIconButtonsHaveA11yAndHelp("apps/apple/Pebble/Stage/Foo.swift", "Button {\n} label: {\n  Image(systemName: \"xmark\")\n}\n.accessibilityLabel(\"Close\")"); len(got) != 1 {
		t.Fatalf("expected missing .help tooltip catch, got %v", got)
	}
	if got := checkAppleIconButtonsHaveA11yAndHelp("apps/apple/Pebble/Stage/Foo.swift", "Button {\n} label: {\n  Image(systemName: \"xmark\")\n}\n.accessibilityLabel(\"Close\")\n.help(\"Close\")"); len(got) != 0 {
		t.Fatalf("expected a11y + help pass, got %v", got)
	}
	if got := checkAppleNoUnboundedFixedSizeInViewThatFits("apps/apple/Pebble/ChatView.swift", "ViewThatFits(in: .horizontal) {\n  HStack { label }\n  VStack { label.fixedSize(horizontal: false, vertical: true) }\n}"); len(got) != 1 {
		t.Fatalf("expected ViewThatFits fixedSize catch, got %v", got)
	}
	if got := checkAppleNoUnboundedFixedSizeInViewThatFits("apps/apple/Pebble/ChatView.swift", "ViewThatFits(in: .horizontal) {\n  HStack { label.lineLimit(2) }\n  VStack { label.lineLimit(4) }\n}"); len(got) != 0 {
		t.Fatalf("expected ViewThatFits lineLimit pass, got %v", got)
	}
	if got := checkAppleRootSplitViewPanesClampMinHeight("NavigationSplitView {\n  Sidebar()\n} detail: {\n  Detail()\n}"); len(got) != 1 {
		t.Fatalf("expected unclamped NavigationSplitView catch, got %v", got)
	}
	if got := checkAppleRootSplitViewPanesClampMinHeight("NavigationSplitView {\n  Sidebar().frame(minHeight: 0)\n} detail: {\n  NavigationStack { Detail().frame(minWidth: 0, minHeight: 0) }\n}.hubSplitInspector {\n  Inspector().frame(minHeight: 0)\n}"); len(got) != 0 {
		t.Fatalf("expected clamped NavigationSplitView pass, got %v", got)
	}
	badPlatform := `
private struct MacSeamlessWindowToolbarModifier: ViewModifier {
    func body(content: Content) -> some View {
        if #available(macOS 15.0, *) {
            content.toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
        }
    }
}
private struct MacTopScrollFadeModifier: ViewModifier {
    func body(content: Content) -> some View {
        content.scrollEdgeEffectHidden(true, for: .top)
    }
}
func hubChatTopScrollEdge(fadeColor: Color? = nil) -> some View { self }
`
	if got := checkAppleMacTopScrollFadeGuard(badPlatform, "ScrollView {}", "ScrollView {}"); len(got) != 5 {
		t.Fatalf("expected 5 macOS top scroll fade violations, got %d: %v", len(got), got)
	}
	goodPlatform := `
private struct MacSeamlessWindowToolbarModifier: ViewModifier {
    func body(content: Content) -> some View {
        if #available(macOS 26.0, *) {
            content.background(MacSeamlessTitlebarBridge())
        } else if #available(macOS 15.0, *) {
            content.toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
        }
    }
}
func hubChatTopScrollEdge(fadeColor: Color? = nil) -> some View {
    if #available(iOS 26.0, macOS 26.0, *) {
        self.scrollEdgeEffectStyle(.soft, for: .top)
    } else {
        self
    }
}
`
	if got := checkAppleMacTopScrollFadeGuard(goodPlatform, "ScrollView {}.hubChatTopScrollEdge(fadeColor: c)", "ScrollView {}.hubChatTopScrollEdge(fadeColor: c)"); len(got) != 0 {
		t.Fatalf("expected macOS top scroll fade guard pass, got %v", got)
	}
	if got := checkAppleNoBoxedStandaloneSegmentedSection("apps/apple/Pebble/Settings/Foo.swift", "Section {\n  HubSegmentedPicker(selection: $x, options: [])\n}"); len(got) != 1 {
		t.Fatalf("expected standalone boxed HubSegmentedPicker section catch, got %v", got)
	}
	if got := checkAppleNoBoxedStandaloneSegmentedSection("apps/apple/Pebble/Settings/Foo.swift", "Section {\n  HubSegmentedPicker(selection: $x, options: [])\n    .hubChromelessFormRow()\n}"); len(got) != 0 {
		t.Fatalf("expected chromeless HubSegmentedPicker section pass, got %v", got)
	}
	if got := checkAppleNoBoxedStandaloneSegmentedSection("apps/apple/Pebble/Settings/Foo.swift", "Section {\n  HubSegmentedPicker(selection: $x, options: [])\n  Toggle(\"A\", isOn: $a)\n}"); len(got) != 0 {
		t.Fatalf("expected multi-row section with HubSegmentedPicker pass, got %v", got)
	}
}

var reSectionOpenBrace = regexp.MustCompile(`^\s*(?:return\s+)?Section\b[^{]*\{\s*$`)

func checkAppleNoBoxedStandaloneSegmentedSection(rel, src string) []string {
	lines := stripCommentsLineByLine(src)
	var out []string
	for i, line := range lines {
		if !reSectionOpenBrace.MatchString(line) {
			continue
		}
		end := braceBlockEnd(lines, i)
		if end <= i {
			continue
		}
		inner := strings.TrimSpace(linesRange(lines, i+1, 0, end-i-2))
		if !strings.HasPrefix(inner, "HubSegmentedPicker") {
			continue
		}
		if strings.Contains(inner, ".hubChromelessFormRow()") {
			continue
		}
		extraStmt := false
		if pos := strings.Index(inner, "("); pos >= 0 {
			d := 0
			closeIdx := -1
			for idx := pos; idx < len(inner); idx++ {
				if inner[idx] == '(' {
					d++
				} else if inner[idx] == ')' {
					d--
					if d == 0 {
						closeIdx = idx
						break
					}
				}
			}
			if closeIdx >= 0 {
				tail := strings.TrimSpace(inner[closeIdx+1:])
				for _, tline := range strings.Split(tail, "\n") {
					if tr := strings.TrimSpace(tline); tr == "" || strings.HasPrefix(tr, ".") || tr == "}" {
						continue
					}
					extraStmt = true
					break
				}
			}
		}
		if !extraStmt {
			out = append(out, fmt.Sprintf("%s:%d: standalone Section wrapping only HubSegmentedPicker creates box-in-box; move to .hubSafeAreaBar(edge: .top) or add .hubChromelessFormRow()", rel, i+1))
		}
	}
	return out
}
func TestAppleNoBoxedStandaloneSegmentedSection(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var violations []string
	for _, f := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		rel, _ := filepath.Rel(root, f)
		violations = append(violations, checkAppleNoBoxedStandaloneSegmentedSection(filepath.ToSlash(rel), string(raw))...)
	}
	primRaw, err := readFileCached(filepath.Join(root, "apps/apple/Pebble/HubPrimitives.swift"))
	if err != nil {
		t.Fatalf("read HubPrimitives.swift: %v", err)
	}
	primSrc := string(primRaw)
	if idx := strings.Index(primSrc, "struct HubSegmentedPicker"); idx >= 0 {
		sub := primSrc[idx:]
		if end := strings.Index(sub, "\nstruct "); end > 0 {
			sub = sub[:end]
		}
		if !strings.Contains(sub, ".pickerStyle(.segmented)") || strings.Contains(sub, "#if os(iOS)") || strings.Contains(sub, ".buttonStyle(.plain)") {
			violations = append(violations, "apps/apple/Pebble/HubPrimitives.swift: HubSegmentedPicker must use native .pickerStyle(.segmented) across iOS, iPadOS, and macOS without hand-drawn fallback")
		}
	}
	if len(violations) > 0 {
		t.Fatalf("Apple segmented picker guard violations:\n%s", strings.Join(violations, "\n"))
	}
}
func TestAppleStageToolbarFullscreenAndKeyboardGuard(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	read := func(rel string) string {
		t.Helper()
		b, err := readFileCached(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(b)
	}
	var violations []string
	platformSrc := read("apps/apple/Pebble/Platform.swift")
	if idx := strings.Index(platformSrc, "static var hubStageTabs"); idx >= 0 {
		sub := platformSrc[idx:]
		if end := strings.Index(sub, "\n}"); end > 0 {
			sub = sub[:end]
		}
		if strings.Contains(sub, ".principal") {
			violations = append(violations, "apps/apple/Pebble/Platform.swift: hubStageTabs must stay leading-aligned (never .principal) so single/multi tabs do not jump between center and left")
		}
	} else {
		violations = append(violations, "apps/apple/Pebble/Platform.swift: missing hubStageTabs placement")
	}
	desktopSrc := read("apps/apple/Pebble/DesktopView.swift")
	if strings.Count(desktopSrc, ".hubStageFullscreenEdges(desktopFullscreen)") < 4 {
		violations = append(violations, "apps/apple/Pebble/DesktopView.swift: fullscreen stage branches and inner stageBody must apply .hubStageFullscreenEdges(desktopFullscreen) to avoid iPad bottom black bar")
	}
	if !strings.Contains(desktopSrc, ".hubRemoveSidebarToggle()") {
		violations = append(violations, "apps/apple/Pebble/DesktopView.swift: NavigationSplitView must call .hubRemoveSidebarToggle() so sidebar expand button keeps stable order")
	}
	if idx := strings.Index(desktopSrc, "private var sidebarStageToolbar"); idx >= 0 {
		sub := desktopSrc[idx:]
		if end := strings.Index(sub, "\n    @ToolbarContentBuilder"); end > 0 {
			sub = sub[:end]
		}
		if !strings.Contains(sub, "!isSidebarCollapsed") {
			violations = append(violations, "apps/apple/Pebble/DesktopView.swift: sidebarStageToolbar must guard visibility with `!isSidebarCollapsed` so macOS unified NSToolbar does not duplicate back/bot-switcher items when the chat sidebar is collapsed")
		}
		if !strings.Contains(sub, "stageToggleSidebar") {
			violations = append(violations, "apps/apple/Pebble/DesktopView.swift: sidebarStageToolbar must host the sidebar collapse button when expanded")
		}
		if strings.Contains(sub, "ToolbarItemGroup(") {
			violations = append(violations, "apps/apple/Pebble/DesktopView.swift: sidebarStageToolbar must not merge back, bot-switcher, and sidebar-toggle into a single ToolbarItemGroup (iPadOS 26 merges grouped items into one pill)")
		}
	}
	if !strings.Contains(desktopSrc, "hubDismissKeyboard()") {
		violations = append(violations, "apps/apple/Pebble/DesktopView.swift: DesktopView must dismiss keyboard on tab/bot switch and close")
	}
	if idx := strings.Index(desktopSrc, "private var stageTrailingActions"); idx >= 0 {
		sub := desktopSrc[idx:]
		if end := strings.Index(sub, "\n    private func"); end > 0 {
			sub = sub[:end]
		}
		if strings.Contains(sub, "activeTab.kind == .desktop") {
			violations = append(violations, "apps/apple/Pebble/DesktopView.swift: remote desktop actions belong inside StageDesktopCanvas, not shared stageTrailingActions")
		}
	}
	termSrc := read("apps/apple/Pebble/Stage/StageTerminalView.swift")
	if !strings.Contains(termSrc, ".hubIgnoreUndockedKeyboard()") {
		violations = append(violations, "apps/apple/Pebble/Stage/StageTerminalView.swift: terminal view must apply .hubIgnoreUndockedKeyboard() for iPad floating mini-keyboard")
	}
	if !strings.Contains(termSrc, "controller.blur()") {
		violations = append(violations, "apps/apple/Pebble/Stage/StageTerminalView.swift: terminal view must call controller.blur() on deactivation/disappear so keyboard dismisses when switching tabs")
	}
	tabBarSrc := read("apps/apple/Pebble/Stage/StageTabBar.swift")
	if strings.Contains(tabBarSrc, "if inToolbar {\n                    addButton") {
		violations = append(violations, "apps/apple/Pebble/Stage/StageTabBar.swift: addButton must live inside the tab strip HStack immediately after the last tab")
	}
	if strings.Contains(tabBarSrc, "glassEffect") || strings.Contains(tabBarSrc, "hubStageTabPillBackground") || strings.Contains(tabBarSrc, "hubStageAddTabBackground") {
		violations = append(violations, "apps/apple/Pebble/Stage/StageTabBar.swift: Stage tabs must keep unified custom RoundedRectangle tab styling across macOS, iPad, and iPhone instead of Liquid Glass capsules")
	}
	if len(violations) > 0 {
		t.Fatalf("Apple Stage toolbar/fullscreen/keyboard guard violations:\n%s", strings.Join(violations, "\n"))
	}
}
func checkAppleMacStageCloseDoesNotCrossFadeSplitViews(src string) []string {
	var violations []string
	if closeBlock, ok := extractSwiftStructBlock(src, "func closeStage()"); !ok {
		violations = append(violations, "PebbleApp.swift: missing Router.closeStage()")
	} else if strings.Contains(closeBlock, "withAnimation(") {
		violations = append(violations, "PebbleApp.swift: Router.closeStage() must not animate desktop = nil on macOS; cross-fading DesktopView's NavigationSplitView and RootView's NavigationSplitView breaks sidebar titlebar safe-area insets")
	}
	lines := stripCommentsLineByLine(src)
	macBranch := ""
	for i, line := range lines {
		idx := strings.Index(line, "else if macStage, let pres = router.desktop")
		if idx < 0 {
			continue
		}
		if openCol := strings.Index(line[idx:], "{"); openCol >= 0 {
			if end := braceBlockEndFromCol(lines, i, idx+openCol); end >= i {
				macBranch = linesRange(lines, i, 0, end-i)
			}
		}
		break
	}
	if macBranch == "" {
		violations = append(violations, "PebbleApp.swift: missing macStage DesktopView branch in RootView")
	} else if strings.Contains(macBranch, ".transition(") {
		violations = append(violations, "PebbleApp.swift: macStage DesktopView branch must not attach .transition(...) because overlapping NavigationSplitViews corrupt NSWindow toolbar and sidebar safe-area binding")
	}
	if rootIdx := strings.Index(src, "struct RootView:"); rootIdx < 0 {
		violations = append(violations, "PebbleApp.swift: missing RootView")
	} else {
		rootSrc := src[rootIdx:]
		if !strings.Contains(rootSrc, ".macRestoreWindowToolbar()") {
			violations = append(violations, "PebbleApp.swift: RootView must call .macRestoreWindowToolbar() on non-stage branches so returning from fullscreen desktop restores window toolbar visibility")
		}
		if !strings.Contains(rootSrc, "NavigationSplitView(columnVisibility:") {
			violations = append(violations, "PebbleApp.swift: RootView NavigationSplitView must bind columnVisibility so collapsing Stage chat sidebar does not collapse the main bot sidebar on return")
		}
	}
	return violations
}
func TestAppleMacStageCloseDoesNotCrossFadeSplitViews(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := readFileCached(filepath.Join(root, "apps/apple/Pebble/PebbleApp.swift"))
	if err != nil {
		t.Fatalf("read PebbleApp.swift: %v", err)
	}
	if violations := checkAppleMacStageCloseDoesNotCrossFadeSplitViews(string(raw)); len(violations) > 0 {
		t.Fatalf("macOS stage close split-view guard violations:\n%s", strings.Join(violations, "\n"))
	}
	bad := `
final class Router {
    func closeStage() {
        withAnimation(.easeInOut(duration: 0.22)) {
            desktop = nil
        }
    }
}
struct RootView: View {
    var body: some View {
        if showGate {
            EmptyView()
        } else if macStage, let pres = router.desktop {
            DesktopView()
                .transition(.opacity)
        } else {
            NavigationSplitView {} detail: {}
        }
    }
}
`
	if got := checkAppleMacStageCloseDoesNotCrossFadeSplitViews(bad); len(got) != 4 {
		t.Fatalf("expected 4 violations for bad macOS stage close snippet, got %d: %v", len(got), got)
	}
}
func checkAppleScrollViewAvoidsContainerRelativeFrame(rel, src string) []string {
	var violations []string
	for idx, line := range stripCommentsLineByLine(src) {
		if strings.Contains(line, ".containerRelativeFrame(.horizontal") {
			violations = append(violations, fmt.Sprintf("%s:%d: avoid .containerRelativeFrame(.horizontal) inside ScrollView (resolves stale/outer split-view width on macOS/iPadOS and clips chat under sidebar); use ChatThreadColumnLayout instead", rel, idx+1))
		}
	}
	return violations
}
func checkAppleInspectorBindingDoesNotCaptureStaleSelectedBot(src string) []string {
	var violations []string
	lines := stripCommentsLineByLine(src)
	for i, line := range lines {
		if !strings.Contains(line, "let inspectorPresented = Binding<Bool>(") {
			continue
		}
		if block := linesRange(lines, i, 0, 14); strings.Contains(block, "selectedBotId") {
			violations = append(violations, fmt.Sprintf("PebbleApp.swift:%d: inspectorPresented Binding must read router/hub dynamically instead of capturing local selectedBotId snapshot (cached stale nil collapses macOS .inspector immediately on open)", i+1))
		}
		break
	}
	return violations
}
func TestAppleScrollViewAvoidsContainerRelativeFrame(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	appleDir := filepath.Join(root, "apps", "apple", "Pebble")
	var violations []string
	if err := filepath.WalkDir(appleDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".swift") {
			return nil
		}
		raw, rerr := readFileCached(path)
		if rerr != nil {
			return rerr
		}
		rel, _ := filepath.Rel(root, path)
		if violations = append(violations, checkAppleScrollViewAvoidsContainerRelativeFrame(filepath.ToSlash(rel), string(raw))...); filepath.Base(path) == "PebbleApp.swift" {
			violations = append(violations, checkAppleInspectorBindingDoesNotCaptureStaleSelectedBot(string(raw))...)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk %s: %v", appleDir, err)
	}
	if len(violations) > 0 {
		t.Fatalf("Apple ScrollView/Inspector guard violations:\n%s", strings.Join(violations, "\n"))
	}
	bad := `
ScrollView(.vertical) {
    VStack { Text("hi") }
        .containerRelativeFrame(.horizontal, alignment: .center)
}
`
	if got := checkAppleScrollViewAvoidsContainerRelativeFrame("ChatView.swift", bad); len(got) != 1 {
		t.Fatalf("expected 1 violation for .containerRelativeFrame(.horizontal), got %d: %v", len(got), got)
	}
	badInspector := `
let inspectorPresented = Binding<Bool>(
    get: { selectedBotId != nil && router.detailOpen },
    set: { next in
        router.detailOpen = selectedBotId != nil ? next : false
    }
)
`
	if got := checkAppleInspectorBindingDoesNotCaptureStaleSelectedBot(badInspector); len(got) != 1 {
		t.Fatalf("expected 1 violation for stale selectedBotId capture in inspectorPresented, got %d: %v", len(got), got)
	}
}
func checkAppleChatLayoutUnconstrainedVerticalHeight(src string) []string {
	var violations []string
	lines := stripCommentsLineByLine(src)
	colIdx := -1
	bubIdx := -1
	for i, line := range lines {
		if strings.Contains(line, "struct ChatThreadColumnLayout: Layout") {
			colIdx = i
		}
		if strings.Contains(line, "struct ChatBubbleRowLayout: Layout") {
			bubIdx = i
		}
	}
	if colIdx >= 0 {
		end := len(lines)
		if bubIdx > colIdx {
			end = bubIdx
		}
		colBlock := strings.Join(lines[colIdx:end], "\n")
		if placePos := strings.Index(colBlock, "func placeSubviews"); placePos >= 0 {
			if placeBody := colBlock[placePos:]; !strings.Contains(placeBody, "height: nil") {
				violations = append(violations, "MessageBubble.swift: ChatThreadColumnLayout.placeSubviews must propose height: nil to its VStack child so SwiftUI never compresses tall message bubbles into overlap")
			}
		}
	}
	if bubIdx >= 0 {
		end := min(len(lines), bubIdx+130)
		if bubBlock := strings.Join(lines[bubIdx:end], "\n"); strings.Contains(bubBlock, "proposal.height") {
			violations = append(violations, "MessageBubble.swift: ChatBubbleRowLayout must not forward proposal.height in sizeThatFits (causes VStack constrained-height compression while placeSubviews draws full natural height)")
		}
	}
	return violations
}
func TestAppleChatLayoutUnconstrainedVerticalHeight(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := readFileCached(filepath.Join(root, "apps", "apple", "Pebble", "Chat", "MessageBubble.swift"))
	if err != nil {
		t.Fatalf("read MessageBubble.swift: %v", err)
	}
	if violations := checkAppleChatLayoutUnconstrainedVerticalHeight(string(raw)); len(violations) > 0 {
		t.Fatalf("Apple chat layout vertical height guard violations:\n%s", strings.Join(violations, "\n"))
	}
	bad := `
struct ChatThreadColumnLayout: Layout {
    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        child.place(at: .zero, anchor: .topLeading, proposal: ProposedViewSize(width: contentW, height: contentH))
    }
}
struct ChatBubbleRowLayout: Layout {
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout CacheData) -> CGSize {
        let resolved = resolvedBubbleSize(content: subviews[1], cappedW: cappedW, heightProposal: proposal.height, cache: &cache)
        return CGSize(width: containerW, height: resolved.height)
    }
}
`
	if got := checkAppleChatLayoutUnconstrainedVerticalHeight(bad); len(got) != 2 {
		t.Fatalf("expected 2 violations for constrained vertical height in chat layouts, got %d: %v", len(got), got)
	}
}

func checkApplePlatformControlSizeAccessible(src string) []string {
	lines := stripCommentsLineByLine(src)
	var violations []string
	inBlock := false
	depth := 0
	for i, line := range lines {
		if !inBlock && strings.Contains(line, "var platformControlSize: ControlSize") {
			inBlock = true
			depth = 0
		}
		if !inBlock {
			continue
		}
		depth += strings.Count(line, "{") - strings.Count(line, "}")
		if strings.Contains(line, "return .small") || strings.Contains(line, "return .mini") {
			violations = append(violations, fmt.Sprintf("Platform.swift:%d: platformControlSize must not return .small or .mini (shrinks macOS buttons to 20pt, below WCAG 2.2 AA 24pt and platformMinHitTarget 28pt)", i+1))
		}
		if depth <= 0 && strings.Contains(line, "}") {
			break
		}
	}
	return violations
}

func TestApplePlatformControlSizeAccessible(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := readFileCached(filepath.Join(root, "apps", "apple", "Pebble", "Platform.swift"))
	if err != nil {
		t.Fatalf("read Platform.swift: %v", err)
	}
	if violations := checkApplePlatformControlSizeAccessible(string(raw)); len(violations) > 0 {
		t.Fatalf("Apple platformControlSize accessibility violations:\n%s", strings.Join(violations, "\n"))
	}
	bad := "var platformControlSize: ControlSize {\n    #if os(macOS)\n    return .small\n    #else\n    return .regular\n    #endif\n}"
	if got := checkApplePlatformControlSizeAccessible(bad); len(got) != 1 {
		t.Fatalf("expected 1 violation for .small platformControlSize, got %d: %v", len(got), got)
	}
}

var reAppleVerticalAxisTextField = regexp.MustCompile(`\baxis\s*:\s*\.vertical\b`)

func checkAppleMultilineEditorsAvoidVerticalTextField(rel, src string) []string {
	rawLines := strings.Split(src, "\n")
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !reAppleVerticalAxisTextField.MatchString(line) {
			continue
		}
		if strings.Contains(rawLines[i], "nativecheck:allow") {
			continue
		}
		// Inline submit-on-Enter composer bars (e.g. Ripple steer bar) intentionally use TextField(..., axis: .vertical).
		if strings.Contains(line, ".onSubmit") {
			continue
		}
		violations = append(violations, fmt.Sprintf("%s:%d: multiline form editor must use HubMultilineTextEditor (TextEditor-backed) instead of TextField(..., axis: .vertical) so unfocused macOS/iOS long text scrolls without truncation", rel, i+1))
	}
	return violations
}

func TestAppleMultilineFormUsesScrollableTextEditor(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	hubFormRaw, err := readFileCached(filepath.Join(root, "apps", "apple", "Pebble", "HubForm.swift"))
	if err != nil {
		t.Fatalf("read HubForm.swift: %v", err)
	}
	hubFormSrc := string(hubFormRaw)
	for _, needle := range []string{
		"struct HubMultilineTextEditor: View",
		"TextEditor(text: $text)",
		".scrollContentBackground(.hidden)",
		".allowsHitTesting(false)",
		".frame(height: editorHeight)",
	} {
		if !strings.Contains(hubFormSrc, needle) {
			t.Fatalf("apps/apple/Pebble/HubForm.swift: HubMultilineTextEditor missing required invariant %q", needle)
		}
	}

	var violations []string
	for _, abs := range walkSourceFiles(t, root, filepath.Join("apps", "apple", "Pebble"), ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			rel = abs
		}
		violations = append(violations, checkAppleMultilineEditorsAvoidVerticalTextField(filepath.ToSlash(rel), string(raw))...)
	}
	if len(violations) > 0 {
		t.Fatalf("Apple multiline editor regressions:\n%s", strings.Join(violations, "\n"))
	}

	bad := `TextField("Prompt", text: $prompt, axis: .vertical).lineLimit(3...12)`
	if got := checkAppleMultilineEditorsAvoidVerticalTextField("Mock.swift", bad); len(got) != 1 {
		t.Fatalf("expected 1 violation for vertical axis TextField, got %d: %v", len(got), got)
	}
	okComposer := `TextField("Steer", text: $draft, axis: .vertical).lineLimit(1...4).onSubmit { send() }`
	if got := checkAppleMultilineEditorsAvoidVerticalTextField("Mock.swift", okComposer); len(got) != 0 {
		t.Fatalf("expected 0 violations for inline .onSubmit composer bar, got %d: %v", len(got), got)
	}
}

func TestAppleOptionGridGuards(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	read := func(rel string) string {
		t.Helper()
		b, err := readFileCached(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return strings.Join(stripCommentsLineByLine(string(b)), "\n")
	}

	primSrc := read("apps/apple/Pebble/HubPrimitives.swift")
	gridBlock, ok := extractSwiftStructBlock(primSrc, "struct HubOptionGrid")
	if !ok {
		t.Fatalf("apps/apple/Pebble/HubPrimitives.swift: missing struct HubOptionGrid")
	}
	for _, needle := range []string{
		"LazyVGrid(",
		".buttonStyle(.borderedProminent)",
		".buttonStyle(.bordered)",
		".hubProminentForeground()",
		".controlSize(platformControlSize)",
	} {
		if !strings.Contains(gridBlock, needle) {
			t.Errorf("HubOptionGrid missing required native primitive invariant %q", needle)
		}
	}
	for _, forbidden := range []string{".buttonStyle(.plain)", "#if os("} {
		if strings.Contains(gridBlock, forbidden) {
			t.Errorf("HubOptionGrid must not contain %q", forbidden)
		}
	}

	canvasSrc := read("apps/apple/Pebble/Stage/StageDesktopCanvas.swift")
	start := strings.Index(canvasSrc, "drawerContent:")
	end := strings.Index(canvasSrc, "private var targetSwitcherMenuContent")
	if start < 0 || end <= start {
		t.Fatalf("StageDesktopCanvas.swift: drawerContent slice not found")
	}
	drawerSrc := canvasSrc[start:end]
	if strings.Contains(drawerSrc, ".pickerStyle(.segmented)") {
		t.Errorf("StageDesktopCanvas.swift drawerContent must not use .pickerStyle(.segmented) inside the 320pt floating drawer (clips 5-option DesktopQualityPreset and wide Key Remap labels)")
	}
	if strings.Count(drawerSrc, "HubOptionGrid(") < 2 {
		t.Errorf("StageDesktopCanvas.swift drawerContent must use HubOptionGrid for both DesktopQualityPreset and Key Remap")
	}

	for _, check := range []struct {
		rel  string
		desc string
	}{
		{"apps/apple/Pebble/Settings/SettingsVaultTab.swift", "6-option Vault category filter"},
		{"apps/apple/Pebble/Settings/SettingsRoutinesTab.swift", "4-option Routines status filter"},
		{"apps/apple/Pebble/Chat/BotTasksView.swift", "4-option Bot tasks filter"},
	} {
		src := read(check.rel)
		if !strings.Contains(src, "HubOptionGrid(") {
			t.Errorf("%s: %s must use HubOptionGrid instead of single-row segmented picker", check.rel, check.desc)
		}
	}
}

func TestRemoteDesktopIOSTopPillHitTestingGuard(t *testing.T) {
	root := repoRoot(t)
	read := func(rel string) string {
		b, err := readFileCached(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(b)
	}

	h264Src := read("apps/apple/Pebble/H264StreamView.swift")
	if !strings.Contains(h264Src, "SampleBufferCanvasView") || !strings.Contains(h264Src, "isUserInteractionEnabled = false") {
		t.Errorf("H264StreamView.swift: SampleBufferCanvasView must disable isUserInteractionEnabled so the video display host never participates in UIKit hit-testing")
	}
	if strings.Contains(h264Src, "view.isExclusiveTouch = true") {
		t.Errorf("H264StreamView.swift: DesktopTouchControlUIView must not set isExclusiveTouch = true (blocks concurrent touches on floating HUD controls)")
	}
	if !strings.Contains(h264Src, "override func point(inside point: CGPoint, with event: UIEvent?) -> Bool") || !strings.Contains(h264Src, "DesktopTouchHitTestExclusion.shouldExclude") {
		t.Errorf("H264StreamView.swift: DesktopTouchControlUIView must override point(inside:with:) with DesktopTouchHitTestExclusion so touches on the iOS top pill never hit the UIKit touch canvas")
	}

	canvasSrc := read("apps/apple/Pebble/Stage/StageDesktopCanvas.swift")
	if !strings.Contains(canvasSrc, "DesktopTouchHitTestExclusion.excludedRects(") {
		t.Errorf("StageDesktopCanvas.swift: stageView must compute DesktopTouchHitTestExclusion rects for HubDesktopStageSurface")
	}
	if strings.Contains(canvasSrc, ".overlay(Capsule().strokeBorder(p.stageText.opacity(0.12), lineWidth: 0.5))") {
		t.Errorf("StageDesktopCanvas.swift: viewOnly banner strokeBorder overlay must include .allowsHitTesting(false) so Take Over Control remains clickable")
	}

	infoSrc := read("apps/apple/Pebble/Stage/DesktopInfoPanel.swift")
	if strings.Contains(infoSrc, ".strokeBorder(p.stageText.opacity(0.10), lineWidth: 0.5)\n        )") {
		t.Errorf("DesktopInfoPanel.swift: strokeBorder overlay must include .allowsHitTesting(false) so the telemetry pill remains clickable")
	}

	desktopSrc := read("apps/apple/Pebble/DesktopView.swift")
	if !regexp.MustCompile(`if desktopFullscreen \{\n[ \t]+stageBody\b`).MatchString(desktopSrc) {
		t.Errorf("DesktopView.swift: iOS standalone fullscreen desktop must render stageBody without NavigationStack so hidden UINavigationBar / iOS 26 _UIScrollPocket cannot block the top pill")
	}
	if strings.Count(desktopSrc, "if !isDesktopFullscreen {") < 3 {
		t.Errorf("DesktopView.swift: standaloneStageToolbar, detailStageToolbar, and compactStageToolbar must omit toolbar items when isDesktopFullscreen is true")
	}

	platSrc := read("apps/apple/Pebble/Platform.swift")
	if !strings.Contains(platSrc, ".toolbarVisibility((hidden || hideNavBar) ? .hidden : .visible, for: .navigationBar)") {
		t.Errorf("Platform.swift: hubDesktopChromeHidden must use .toolbarVisibility(..., for: .navigationBar) on iOS 18+")
	}
}

func TestAppleNoSiblingFullScreenCoversAndFlattenedStageViews(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	read := func(rel string) string {
		raw, err := readFileCached(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(raw)
	}

	rootSrc := read("apps/apple/Pebble/PebbleApp.swift")
	if got := strings.Count(rootSrc, ".fullScreenCover("); got > 1 {
		t.Errorf("PebbleApp.swift: expected at most 1 unified .fullScreenCover(...) on RootView to avoid iOS sibling cover conflicts and stack blowup, got %d", got)
	}

	desktopSrc := read("apps/apple/Pebble/DesktopView.swift")
	if got := strings.Count(desktopSrc, ".fullScreenCover("); got > 1 {
		t.Errorf("DesktopView.swift: expected at most 1 unified .fullScreenCover(...) on DesktopView, got %d", got)
	}
	if strings.Contains(desktopSrc, ".hubImageGalleryHost(") {
		t.Errorf("DesktopView.swift: must route imageGallery through unified DesktopStageOverlayCover instead of chaining a second .fullScreenCover via .hubImageGalleryHost")
	}
	if !strings.Contains(desktopSrc, "private struct DesktopStageBodyView: View") ||
		!strings.Contains(desktopSrc, "private struct DesktopCompactShell: View") ||
		!strings.Contains(desktopSrc, "private struct DesktopWideShell: View") {
		t.Errorf("DesktopView.swift: must keep layout shells and stage body extracted into concrete child View structs to keep Release -Osize stack frames small on physical iOS devices (1 MB main-thread stack)")
	}
}

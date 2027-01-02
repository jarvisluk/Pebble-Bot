package nativecheck

import (
	"crypto/sha256"
	"fmt"
	"github.com/jarvisluk/pebble-kit/checkkit"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
)

var (
	repoRootOnce sync.Once
	repoRootVal  string
	repoRootErr  error
	walkCache    sync.Map
	fileCache    sync.Map
	stripCache   sync.Map
)

type cachedWalk struct {
	once  sync.Once
	files []string
	err   error
}

type cachedFile struct {
	once sync.Once
	data []byte
	err  error
}

type cachedStrip struct {
	once  sync.Once
	lines []string
}

func repoRoot(t *testing.T) string {
	t.Helper()
	repoRootOnce.Do(func() {
		repoRootVal, repoRootErr = checkkit.FindRepoRoot(".")
	})
	if repoRootErr != nil {
		t.Fatal(repoRootErr)
	}
	return repoRootVal
}

func readFileCached(path string) ([]byte, error) {
	v, _ := fileCache.LoadOrStore(path, &cachedFile{})
	cf := v.(*cachedFile)
	cf.once.Do(func() {
		cf.data, cf.err = os.ReadFile(path)
	})
	return cf.data, cf.err
}

func stripCommentsLineByLine(src string) []string {
	key := sha256.Sum256([]byte(src))
	v, _ := stripCache.LoadOrStore(key, &cachedStrip{})
	cs := v.(*cachedStrip)
	cs.once.Do(func() {
		if strings.Contains(src, "nativecheck:allow") {
			lines := strings.Split(src, "\n")
			for i, line := range lines {
				if strings.Contains(line, "nativecheck:allow") {
					lines[i] = ""
				}
			}
			src = strings.Join(lines, "\n")
		}
		cs.lines = strings.Split(checkkit.StripCommentsLineByLine(src), "\n")
	})
	return cs.lines
}

func walkSourceFiles(t *testing.T, root, relDir, ext string) []string {
	t.Helper()
	key := root + "\x00" + relDir + "\x00" + ext
	v, _ := walkCache.LoadOrStore(key, &cachedWalk{})
	cw := v.(*cachedWalk)
	cw.once.Do(func() {
		absDir := filepath.Join(root, relDir)
		if _, err := os.Stat(absDir); os.IsNotExist(err) {
			return
		}
		var files []string
		err := filepath.WalkDir(absDir, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if base := d.Name(); base == ".git" || base == "build" || base == ".build" || base == "DerivedData" || base == ".gradle" || strings.HasSuffix(base, "Tests") {
					return filepath.SkipDir
				}
				return nil
			}
			if filepath.Ext(path) != ext || strings.HasSuffix(path, "Tests.swift") || strings.HasSuffix(path, "Test.kt") {
				return nil
			}
			files = append(files, path)
			return nil
		})
		cw.files = files
		cw.err = err
	})
	if cw.err != nil {
		t.Fatalf("walk %s: %v", relDir, cw.err)
	}
	return cw.files[:len(cw.files):len(cw.files)]
}

var applePlatformShellFiles = map[string]bool{"apps/apple/Pebble/API.swift": true, "apps/apple/Pebble/ComposerStyles.swift": true, "apps/apple/Pebble/DesktopHostManager.swift": true, "apps/apple/Pebble/DesktopView.swift": true, "apps/apple/Pebble/EnergyTelemetrySampler.swift": true, "apps/apple/Pebble/H264StreamView.swift": true, "apps/apple/Pebble/HubForm.swift": true, "apps/apple/Pebble/HubPrimitives.swift": true, "apps/apple/Pebble/KeyboardAvoidance.swift": true, "apps/apple/Pebble/LiveActivityManager.swift": true, "apps/apple/Pebble/MacMenuBar.swift": true, "apps/apple/Pebble/MacMenuBarRuntime.swift": true, "apps/apple/Pebble/MacSetupView.swift": true, "apps/apple/Pebble/MacSingleInstanceGuard.swift": true, "apps/apple/Pebble/Models.swift": true, "apps/apple/Pebble/PebbleApp.swift": true, "apps/apple/Pebble/PebbleDiagnosticsLogger.swift": true, "apps/apple/Pebble/PermissionsManager.swift": true, "apps/apple/Pebble/DesktopAudioClient.swift": true, "apps/apple/Pebble/PebbleDesktopPermissionsCoordinator.swift": true, "apps/apple/Pebble/PebblePermissionDragGuidePanel.swift": true, "apps/apple/Pebble/Platform.swift": true, "apps/apple/Pebble/PlatformAttachmentPicker.swift": true, "apps/apple/Pebble/PlatformMarkdownSelection.swift": true, "apps/apple/Pebble/PushManager.swift": true, "apps/apple/Pebble/QRScannerView.swift": true, "apps/apple/Pebble/Stage/PebbleConnectProgressView.swift": true, "apps/apple/Pebble/Stage/PebbleStageChromeLayout.swift": true, "apps/apple/Pebble/Store.swift": true, "apps/apple/Pebble/Strings.swift": true, "apps/apple/Pebble/Theme.swift": true, "apps/apple/Pebble/UnboxPermissionsView.swift": true}

func isApplePlatformOrShellFile(rel string) bool {
	if applePlatformShellFiles[rel] {
		return true
	}
	return strings.HasPrefix(rel, "apps/apple/Pebble/Store/")
}

var allowedBusinessViewOSCapabilitySymbols = map[string][]string{"apps/apple/Pebble/Chat/ChatComposerView.swift": {"PhotosUI", "PhotosPickerItem", ".photosPicker", "showPhotoPicker"}, "apps/apple/Pebble/Chat/MessageBubble.swift": {"ShareSheet", "NSSavePanel"}, "apps/apple/Pebble/Settings/SettingsGeneralTab.swift": {".ephemeral"}}
var (
	reIfOS             = regexp.MustCompile(`^\s*#(?:if|elseif)\b.*\bos\s*\(`)
	reDirectiveIf      = regexp.MustCompile(`^\s*#if\b`)
	reDirectiveEndif   = regexp.MustCompile(`^\s*#endif\b`)
	reDirectiveElse    = regexp.MustCompile(`^\s*#else\b`)
	reSidebarListStyle = regexp.MustCompile(`\.listStyle\s*\(\s*\.sidebar\b`)
	reSheetToolbar     = regexp.MustCompile(`\bSheetToolbar\b`)
	reSheetContainer   = regexp.MustCompile(`\.(?:sheet|inspector|popover)\s*\(`)
	reToolbarBlock     = regexp.MustCompile(`(?:\.toolbar\b|\bToolbarItem\b)`)
	reNavigationStack  = regexp.MustCompile(`\bNavigationStack\b`)
	rePlainButtonStyle = regexp.MustCompile(`\.buttonStyle\s*\(\s*\.plain\s*\)`)
	reCapsuleFill      = regexp.MustCompile(`(?:in:\s*Capsule\s*\(|\.clipShape\s*\(\s*Capsule\s*\()`)
	reSwiftFontSize    = regexp.MustCompile(`(?:\bFont\.|\.)(?:system|custom)\s*\([^)]*\bsize\s*:\s*([^,)\s]+)`)
	reSwiftKitFontSize = regexp.MustCompile(`\b(?:UI|NS)Font\.\w*[Ff]ont\s*\([^)]*\bofSize\s*:\s*([^,)\s]+)`)
	reAndroidFontSize  = regexp.MustCompile(`(?:\bfontSize\s*=\s*[0-9]+(?:\.[0-9]+)?\.sp\b|\bTextUnit\s*\(\s*[0-9]+(?:\.[0-9]+)?f?\s*,\s*TextUnitType\.Sp\b)`)
)

func checkAppleBusinessViewIfOS(rel, src string) []string {
	if isApplePlatformOrShellFile(rel) {
		return nil
	}
	if !strings.Contains(src, "os(") && !strings.Contains(src, "os (") {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	allowedSyms := allowedBusinessViewOSCapabilitySymbols[rel]
	var violations []string
	for i, line := range lines {
		if !reIfOS.MatchString(line) {
			continue
		}
		if blockLines := collectPreprocessorBranch(lines, i); matchesAnySymbol(blockLines, allowedSyms) {
			continue
		}
		violations = append(violations, fmt.Sprintf("%s:%d: %s", rel, i+1, strings.TrimSpace(line)))
	}
	return violations
}
func collectPreprocessorBranch(lines []string, startIdx int) string {
	depth := 0
	var b strings.Builder
	for j := startIdx + 1; j < len(lines); j++ {
		trimmed := strings.TrimSpace(lines[j])
		if reDirectiveIf.MatchString(trimmed) {
			depth++
			continue
		}
		if reDirectiveEndif.MatchString(trimmed) {
			if depth == 0 {
				break
			}
			depth--
			continue
		}
		if depth == 0 && reDirectiveElse.MatchString(trimmed) {
			break
		}
		b.WriteString(lines[j])
		b.WriteByte('\n')
	}
	return b.String()
}
func matchesAnySymbol(body string, syms []string) bool {
	for _, s := range syms {
		if strings.Contains(body, s) {
			return true
		}
	}
	return false
}
func checkAppleNoSidebarListStyle(rel, src string) []string {
	if !strings.Contains(src, ".sidebar") {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if reSidebarListStyle.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: %s", rel, i+1, strings.TrimSpace(line)))
		}
	}
	return violations
}
func braceBlockEnd(lines []string, startLine int) int {
	depth := 0
	opened := false
	for i := startLine; i < len(lines); i++ {
		line := lines[i]
		for j := 0; j < len(line); j++ {
			switch line[j] {
			case '{':
				depth++
				opened = true
			case '}':
				if opened {
					depth--
					if depth == 0 {
						return i
					}
				}
			}
		}
		if !opened && i-startLine >= 4 {
			return startLine
		}
	}
	return len(lines) - 1
}

var allowedLegacySheetNavigationStack = map[string]string{}

func checkAppleSheetAndToolbarPrimitives(rel, src string) []string {
	if !strings.Contains(src, "SheetToolbar") && !strings.Contains(src, ".sheet") && !strings.Contains(src, ".inspector") && !strings.Contains(src, ".popover") && !strings.Contains(src, ".toolbar") && !strings.Contains(src, "ToolbarItem") {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if reSheetToolbar.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: forbidden SheetToolbar: %s", rel, i+1, strings.TrimSpace(line)))
		}
	}
	if isApplePlatformOrShellFile(rel) {
		return violations
	}
	flaggedLines := make(map[int]bool)
	for i, line := range lines {
		if reSheetContainer.MatchString(line) {
			end := braceBlockEnd(lines, i)
			blockText := strings.Join(lines[i:end+1], "\n")
			legacySym := allowedLegacySheetNavigationStack[rel]
			for j := i; j <= end; j++ {
				if reNavigationStack.MatchString(lines[j]) {
					if legacySym != "" && strings.Contains(blockText, legacySym) {
						continue
					}
					if !flaggedLines[j] {
						flaggedLines[j] = true
						violations = append(violations, fmt.Sprintf("%s:%d: bare NavigationStack inside sheet/inspector/popover (use HubSheetScaffold): %s", rel, j+1, strings.TrimSpace(lines[j])))
					}
				}
			}
			violations = append(violations, findFakeCapsulePlainButtons(rel, lines, i, end, flaggedLines)...)
		}
		if reToolbarBlock.MatchString(line) {
			end := braceBlockEnd(lines, i)
			violations = append(violations, findFakeCapsulePlainButtons(rel, lines, i, end, flaggedLines)...)
		}
	}
	return violations
}
func findFakeCapsulePlainButtons(rel string, lines []string, start, end int, flagged map[int]bool) []string {
	var violations []string
	for j := start; j <= end; j++ {
		if !rePlainButtonStyle.MatchString(lines[j]) {
			continue
		}
		winStart := j - 6
		if winStart < start {
			winStart = start
		}
		winEnd := j + 3
		if winEnd > end {
			winEnd = end
		}
		if window := strings.Join(lines[winStart:winEnd+1], "\n"); reCapsuleFill.MatchString(window) && !flagged[j] {
			flagged[j] = true
			violations = append(violations, fmt.Sprintf("%s:%d: fake Capsule + .buttonStyle(.plain) toolbar/sheet button (use native .bordered/.borderedProminent or ToolbarItem): %s", rel, j+1, strings.TrimSpace(lines[j])))
		}
	}
	return violations
}

var appleFontSizeExemptFiles = map[string]bool{"apps/apple/Pebble/Platform.swift": true, "apps/apple/Pebble/PebblePermissionDragGuidePanel.swift": true, "apps/apple/Pebble/Theme.swift": true, "apps/apple/Pebble/Markdown/MarkdownMath.swift": true, "apps/apple/Pebble/Stage/PebbleStageChromeLayout.swift": true}

func checkAppleHardcodedFontSizes(rel, src string) []string {
	if appleFontSizeExemptFiles[rel] {
		return nil
	}
	if !strings.Contains(src, "size") && !strings.Contains(src, "ofSize") {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if strings.Contains(line, "size") {
			if m := reSwiftFontSize.FindStringSubmatch(line); len(m) >= 2 {
				if sizeVal, err := strconv.ParseFloat(m[1], 64); err == nil && sizeVal >= 24 && isPrecededBySFSymbolIcon(lines, i) {
					continue
				}
				violations = append(violations, fmt.Sprintf("%s:%d: fixed Apple font size %s (use AppFont.font(...) for Dynamic Type support): %s", rel, i+1, m[1], strings.TrimSpace(line)))
			}
		}
		if strings.Contains(line, "ofSize") {
			if m := reSwiftKitFontSize.FindStringSubmatch(line); len(m) >= 2 {
				if sizeVal, err := strconv.ParseFloat(m[1], 64); err == nil && sizeVal >= 24 && isPrecededBySFSymbolIcon(lines, i) {
					continue
				}
				violations = append(violations, fmt.Sprintf("%s:%d: fixed Apple font size %s (use AppFont.font(...) for Dynamic Type support): %s", rel, i+1, m[1], strings.TrimSpace(line)))
			}
		}
	}
	return violations
}
func isPrecededBySFSymbolIcon(lines []string, idx int) bool {
	start := idx - 2
	if start < 0 {
		start = 0
	}
	for j := start; j <= idx; j++ {
		if strings.Contains(lines[j], "Image(systemName:") {
			return true
		}
	}
	return false
}

var androidFontSizeExemptFiles = map[string]bool{"apps/android/app/src/main/java/ai/pebble/android/ui/theme/Theme.kt": true, "apps/android/app/src/main/java/ai/pebble/android/ui/theme/PebbleThemeCore.kt": true}

func checkAndroidHardcodedFontSizes(rel, src string) []string {
	if androidFontSizeExemptFiles[rel] {
		return nil
	}
	if !strings.Contains(src, "fontSize") && !strings.Contains(src, "TextUnit") {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		if !strings.Contains(line, "fontSize") && !strings.Contains(line, "TextUnit") {
			continue
		}
		if reAndroidFontSize.MatchString(line) {
			violations = append(violations, fmt.Sprintf("%s:%d: hardcoded Android font size (use PebbleFont constants): %s", rel, i+1, strings.TrimSpace(line)))
		}
	}
	return violations
}
func TestAppleBusinessViewsNoUIPlatformBranching(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := walkSourceFiles(t, root, "apps/apple/Pebble", ".swift")
	if len(files) == 0 {
		t.Fatal("expected Apple Swift files under apps/apple/Pebble")
	}
	var violations []string
	for _, abs := range files {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatal(err)
		}
		violations = append(violations, checkAppleBusinessViewIfOS(filepath.ToSlash(rel), string(raw))...)
	}
	if len(violations) > 0 {
		t.Fatalf("found UI-level #if os(...) in Apple business views (branch on hubCompact or move OS bridges to Platform.swift/HubPrimitives.swift):\n%s", strings.Join(violations, "\n"))
	}
}
func TestAppleNoSidebarListStyle(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := walkSourceFiles(t, root, "apps/apple/Pebble", ".swift")
	var violations []string
	for _, abs := range files {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatal(err)
		}
		violations = append(violations, checkAppleNoSidebarListStyle(filepath.ToSlash(rel), string(raw))...)
	}
	if len(violations) > 0 {
		t.Fatalf("found forbidden .listStyle(.sidebar) in Apple views (use unified ScrollView + LazyVStack 12pt sidebar):\n%s", strings.Join(violations, "\n"))
	}
}
func TestAppleSheetAndToolbarPrimitives(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := walkSourceFiles(t, root, "apps/apple/Pebble", ".swift")
	var violations []string
	for _, abs := range files {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatal(err)
		}
		violations = append(violations, checkAppleSheetAndToolbarPrimitives(filepath.ToSlash(rel), string(raw))...)
	}
	if len(violations) > 0 {
		t.Fatalf("found sheet/popover/toolbar primitive violations in Apple views:\n%s", strings.Join(violations, "\n"))
	}
}
func TestNativeNoHardcodedFontSizes(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var violations []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatal(err)
		}
		violations = append(violations, checkAppleHardcodedFontSizes(filepath.ToSlash(rel), string(raw))...)
	}
	androidFiles := walkSourceFiles(t, root, "apps/android/app/src/main/java/ai/pebble/android/ui", ".kt")
	if len(androidFiles) == 0 {
		t.Fatal("expected Android Kotlin UI files under apps/android/app/src/main/java/ai/pebble/android/ui")
	}
	for _, abs := range androidFiles {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatal(err)
		}
		violations = append(violations, checkAndroidHardcodedFontSizes(filepath.ToSlash(rel), string(raw))...)
	}
	if len(violations) > 0 {
		t.Fatalf("found hardcoded font sizes in native business views (use AppFont on Apple and PebbleFont on Android, or annotate intentional exceptions with nativecheck:allow):\n%s", strings.Join(violations, "\n"))
	}
}

var reAppleGlobalRepeatForever = regexp.MustCompile(`\bwithAnimation\s*\(.*\.repeatForever\b`)

func checkAppleNoGlobalRepeatForever(rel, src string) []string {
	if !strings.Contains(src, "repeatForever") {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var out []string
	for idx, line := range lines {
		if reAppleGlobalRepeatForever.MatchString(line) {
			out = append(out, fmt.Sprintf("%s:%d: %s", rel, idx+1, strings.TrimSpace(line)))
		}
	}
	return out
}
func TestAppleNoGlobalRepeatForeverAnimation(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := walkSourceFiles(t, root, "apps/apple/Pebble", ".swift")
	if len(files) == 0 {
		t.Fatal("expected Apple Swift files under apps/apple/Pebble")
	}
	var violations []string
	for _, abs := range files {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatal(err)
		}
		violations = append(violations, checkAppleNoGlobalRepeatForever(filepath.ToSlash(rel), string(raw))...)
	}
	if len(violations) > 0 {
		t.Fatalf("found global withAnimation(...repeatForever...) in Apple views (use scoped .animation(..., value:) or TimelineView to avoid polluting layout/toolbar transactions):\n%s", strings.Join(violations, "\n"))
	}
}
func TestNativeCheckMatchersCatchRegressions(t *testing.T) {
	t.Parallel()
	if got := checkAppleBusinessViewIfOS("apps/apple/Pebble/BotListView.swift", "#if os(macOS)\nText(\"mac\")\n#endif\n"); len(got) != 1 {
		t.Fatalf("expected 1 #if os violation in BotListView.swift, got %v", got)
	}
	if got := checkAppleBusinessViewIfOS("apps/apple/Pebble/Settings/SettingsGeneralTab.swift", "#if os(macOS)\nVStack {}\n#endif\n"); len(got) != 1 {
		t.Fatalf("expected UI-level #if os violation even in SettingsGeneralTab.swift, got %v", got)
	}
	if got := checkAppleBusinessViewIfOS("apps/apple/Pebble/Platform.swift", "#if os(macOS)\n#endif\n"); len(got) != 0 {
		t.Fatalf("expected Platform.swift exempt, got %v", got)
	}
	if got := checkAppleBusinessViewIfOS("apps/apple/Pebble/BotListView.swift", "#if os(macOS) // nativecheck:allow\nText(\"ok\")\n#endif\n"); len(got) != 0 {
		t.Fatalf("expected nativecheck:allow opt-in to pass, got %v", got)
	}
	if got := checkAppleNoSidebarListStyle("apps/apple/Pebble/BotListView.swift", "List { }.listStyle(.sidebar)\n"); len(got) != 1 {
		t.Fatalf("expected .listStyle(.sidebar) violation, got %v", got)
	}
	if got := checkAppleSheetAndToolbarPrimitives("apps/apple/Pebble/CreateBotView.swift", "SheetToolbar(title: \"x\")\n"); len(got) != 1 {
		t.Fatalf("expected SheetToolbar violation, got %v", got)
	}
	sheetNav := ".sheet(isPresented: $open) {\n  NavigationStack {\n    Text(\"hi\")\n  }\n}\n"
	if got := checkAppleSheetAndToolbarPrimitives("apps/apple/Pebble/CreateBotView.swift", sheetNav); len(got) != 1 {
		t.Fatalf("expected bare NavigationStack in sheet violation, got %v", got)
	}
	fakeToolbarBtn := ".toolbar {\n  ToolbarItem {\n    Button(\"Save\") {}\n      .background(Color.blue, in: Capsule())\n      .buttonStyle(.plain)\n  }\n}\n"
	if got := checkAppleSheetAndToolbarPrimitives("apps/apple/Pebble/CreateBotView.swift", fakeToolbarBtn); len(got) != 1 {
		t.Fatalf("expected fake capsule toolbar button violation, got %v", got)
	}
	if got := checkAppleHardcodedFontSizes("apps/apple/Pebble/BotListView.swift", "Text(\"hi\").font(.system(size: 14))\n"); len(got) != 1 {
		t.Fatalf("expected Apple hardcoded font size violation, got %v", got)
	}
	if got := checkAppleHardcodedFontSizes("apps/apple/Pebble/BotListView.swift", "Text(\"hi\").font(.system(size: AppFont.body))\n"); len(got) != 1 {
		t.Fatalf("expected Apple fixed-size AppFont.body violation (breaks Dynamic Type), got %v", got)
	}
	if got := checkAppleHardcodedFontSizes("apps/apple/Pebble/BotListView.swift", "Text(\"hi\").font(AppFont.font(.body))\n"); len(got) != 0 {
		t.Fatalf("expected dynamic AppFont.font(.body) allowed, got %v", got)
	}
	emptyIcon := "Image(systemName: \"tray\")\n  .font(.system(size: 28))\n"
	if got := checkAppleHardcodedFontSizes("apps/apple/Pebble/BotListView.swift", emptyIcon); len(got) != 0 {
		t.Fatalf("expected large empty-state SF symbol icon allowed, got %v", got)
	}
	if got := checkAndroidHardcodedFontSizes("apps/android/app/src/main/java/ai/pebble/android/ui/bots/BotListScreen.kt", "Text(\"hi\", fontSize = 14.sp, lineHeight = 20.sp)\n"); len(got) != 1 {
		t.Fatalf("expected Android hardcoded fontSize violation, got %v", got)
	}
	if got := checkAndroidHardcodedFontSizes("apps/android/app/src/main/java/ai/pebble/android/ui/bots/BotListScreen.kt", "Text(\"hi\", fontSize = PebbleFont.body, lineHeight = 22.sp)\n"); len(got) != 0 {
		t.Fatalf("expected PebbleFont + lineHeight.sp allowed, got %v", got)
	}
	if got := checkAppleNoGlobalRepeatForever("apps/apple/Pebble/BotAvatar.swift", "withAnimation(.easeInOut(duration: 0.6).repeatForever(autoreverses: true)) {\n  pulse = true\n}\n"); len(got) != 1 {
		t.Fatalf("expected global repeatForever violation, got %v", got)
	}
	if got := checkAppleNoGlobalRepeatForever("apps/apple/Pebble/BotAvatar.swift", ".animation(.easeInOut(duration: 0.6).repeatForever(autoreverses: true), value: pulse)\n"); len(got) != 0 {
		t.Fatalf("expected scoped .animation(...repeatForever..., value:) allowed, got %v", got)
	}
	staleEquatable := "struct StaleRow: View, Equatable {\n  let soft: Color\n  let id: String\n  static func == (lhs: Self, rhs: Self) -> Bool {\n    lhs.id == rhs.id\n  }\n  var body: some View { EmptyView() }\n}\n"
	if got := checkAppleEquatableViewsCompareThemeColors("apps/apple/Pebble/ChatView.swift", staleEquatable); len(got) != 1 {
		t.Fatalf("expected Equatable View omitting Color property in == to fail, got %v", got)
	}
	stalePaletteTuple := "struct StaleDock: View, Equatable {\n  let pal: (accent: Color, text: Color, soft: Color)\n  let id: String\n  static func == (lhs: Self, rhs: Self) -> Bool {\n    lhs.id == rhs.id\n  }\n  var body: some View { EmptyView() }\n}\n"
	if got := checkAppleEquatableViewsCompareThemeColors("apps/apple/Pebble/ChatView.swift", stalePaletteTuple); len(got) != 1 {
		t.Fatalf("expected Equatable View omitting palette tuple in == to fail, got %v", got)
	}
	freshEquatable := "struct FreshRow: View, Equatable {\n  let isDark: Bool\n  let soft: Color\n  let id: String\n  static func == (lhs: Self, rhs: Self) -> Bool {\n    lhs.id == rhs.id && lhs.isDark == rhs.isDark && lhs.soft == rhs.soft\n  }\n  var body: some View { EmptyView() }\n}\n"
	if got := checkAppleEquatableViewsCompareThemeColors("apps/apple/Pebble/ChatView.swift", freshEquatable); len(got) != 0 {
		t.Fatalf("expected Equatable View comparing Color/isDark in == to pass, got %v", got)
	}
}

func TestMacOSBuildNeverAutoBundlesCachedLegacyBotHostAndHoverOmitsButtonsSet(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	for _, rel := range []string{"scripts/build-macos-app.sh", "Makefile"} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		text := string(raw)
		if strings.Contains(text, ".cache/opencode-bot/bin/bot-host") {
			t.Fatalf("%s must not auto-bundle cached legacy bot-host (hijacks in-process CGEvent drag on macOS)", rel)
		}
		if !strings.Contains(text, `rm -f`) || !strings.Contains(text, `bot-host`) {
			t.Fatalf("%s must purge stale bundled bot-host when BOT_HOST_BIN is unset", rel)
		}
	}
	h264Raw, err := os.ReadFile(filepath.Join(root, "apps/apple/Pebble/H264StreamView.swift"))
	if err != nil {
		t.Fatalf("read H264StreamView.swift: %v", err)
	}
	h264Text := string(h264Raw)
	if strings.Contains(h264Text, `"kind": "move", "nx": pt.nx, "ny": pt.ny, "x": pt.x, "y": pt.y, "buttons": buttons, "buttonsSet": true`) {
		t.Fatalf("H264StreamView.swift must omit buttonsSet on zero-button hover moves")
	}
}

func TestAppleNoZeroContentAspectRatioGuard(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	reZeroAspect := regexp.MustCompile(`\.(?:contentAspectRatio|aspectRatio)\s*=\s*(?:\.zero|NSZeroSize|CGSize\.zero|NSSize\.zero)`)
	var violations []string
	for _, abs := range walkSourceFiles(t, root, "apps/apple/Pebble", ".swift") {
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatalf("read %s: %v", abs, err)
		}
		if !strings.Contains(string(raw), "contentAspectRatio") && !strings.Contains(string(raw), "aspectRatio") {
			continue
		}
		rel, _ := filepath.Rel(root, abs)
		rel = filepath.ToSlash(rel)
		for i, line := range strings.Split(string(raw), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") {
				continue
			}
			if reZeroAspect.MatchString(line) {
				violations = append(violations, fmt.Sprintf("%s:%d: use DesktopWindowSizing.clearContentAspectRatio(on:) (contentResizeIncrements = 1x1) instead of assigning .zero to contentAspectRatio (triggers NSWindow.m:1086 fullscreen exit freeze)", rel, i+1))
			}
		}
	}
	if len(violations) > 0 {
		t.Fatalf("Apple NSWindow contentAspectRatio=.zero violations:\n%s", strings.Join(violations, "\n"))
	}
}

var (
	reAppleEquatableViewStruct = regexp.MustCompile(`\bstruct\s+([A-Za-z_][A-Za-z0-9_]*)\s*(?:<[^>]+>)?\s*:\s*[^{]*\b(?:View\s*,\s*Equatable|Equatable\s*,\s*View)\b`)
	reAppleStoredColorProp     = regexp.MustCompile(`^\s*(?:private\s+|internal\s+|fileprivate\s+|public\s+)?(?:let|var)\s+([A-Za-z_][A-Za-z0-9_]*)\s*:\s*([^={]+)$`)
	reAppleStaticEqFunc        = regexp.MustCompile(`\bstatic\s+func\s+==\s*\(`)
)

func checkAppleEquatableViewsCompareThemeColors(rel, src string) []string {
	if !strings.Contains(src, "Equatable") || !strings.Contains(src, "static func ==") {
		return nil
	}
	lines := stripCommentsLineByLine(src)
	var violations []string
	for i, line := range lines {
		m := reAppleEquatableViewStruct.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		structName := m[1]
		end := braceBlockEnd(lines, i)
		eqStart := -1
		eqEnd := -1
		for j := i + 1; j <= end; j++ {
			if reAppleStaticEqFunc.MatchString(lines[j]) {
				eqStart = j
				eqEnd = braceBlockEnd(lines, j)
				break
			}
		}
		if eqStart == -1 {
			continue
		}
		eqBody := strings.Join(lines[eqStart:eqEnd+1], "\n")
		hasIsDarkInEq := strings.Contains(eqBody, ".isDark") || strings.Contains(eqBody, ".dark")
		// Scan top-level stored properties inside the struct (skip method/body blocks).
		depth := 0
		for j := i; j <= end; j++ {
			l := lines[j]
			if j > i && depth == 1 {
				pm := reAppleStoredColorProp.FindStringSubmatch(l)
				if pm != nil {
					propName := pm[1]
					propType := pm[2]
					if strings.Contains(propType, "Color") {
						comparedDirectly := strings.Contains(eqBody, "."+propName)
						isDerivedNeutralPaletteProp := hasIsDarkInEq && (propName == "textColor" || propName == "muteColor" || propName == "cardFill" || propName == "separatorColor")
						if !comparedDirectly && !isDerivedNeutralPaletteProp {
							violations = append(violations, fmt.Sprintf("%s:%d: Equatable View %s stores Color property %q (%s) but omits it from static func == (causes stale light/dark colors on theme switch)", rel, j+1, structName, propName, strings.TrimSpace(propType)))
						}
					}
				}
			}
			for k := 0; k < len(l); k++ {
				if l[k] == '{' {
					depth++
				} else if l[k] == '}' {
					depth--
				}
			}
		}
	}
	return violations
}

func TestAppleEquatableViewsCompareThemeColors(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := walkSourceFiles(t, root, "apps/apple/Pebble", ".swift")
	if len(files) == 0 {
		t.Fatal("expected Apple Swift files under apps/apple/Pebble")
	}
	var violations []string
	for _, abs := range files {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatal(err)
		}
		violations = append(violations, checkAppleEquatableViewsCompareThemeColors(filepath.ToSlash(rel), string(raw))...)
	}
	if len(violations) > 0 {
		t.Fatalf("found Apple Equatable Views omitting Color/palette properties in ==:\n%s", strings.Join(violations, "\n"))
	}
}

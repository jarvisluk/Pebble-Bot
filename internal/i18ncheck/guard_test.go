package i18ncheck

import (
	"bot-hub/internal/protocol"
	"bot-hub/internal/push"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"github.com/jarvisluk/pebble-kit/checkkit"
	"github.com/jarvisluk/pebble-kit/desktop/v2wire"
	"testing"
)

type localeClientSpec struct {
	Canonical  string
	WebFile    string
	WebExport  string
	AppleFile  string
	AndroidKt  string
	AndroidVal string
	AppleLproj string
	AndroidRes string
}

var allLocaleSpecs = []localeClientSpec{
	{Canonical: "en", WebFile: "en.ts", WebExport: "en", AppleFile: "strings-en.json", AndroidKt: "StringsEn.kt", AndroidVal: "enStrings", AppleLproj: "en", AndroidRes: "values"},
	{Canonical: "zh-CN", WebFile: "zh-CN.ts", WebExport: "zhCN", AppleFile: "strings-zh.json", AndroidKt: "StringsZh.kt", AndroidVal: "zhStrings", AppleLproj: "zh-Hans", AndroidRes: "values-zh"},
	{Canonical: "zh-TW", WebFile: "zh-TW.ts", WebExport: "zhTW", AppleFile: "strings-zh-TW.json", AndroidKt: "StringsZhTW.kt", AndroidVal: "zhTWStrings", AppleLproj: "zh-Hant", AndroidRes: "values-b+zh+Hant"},
	{Canonical: "ja", WebFile: "ja.ts", WebExport: "ja", AppleFile: "strings-ja.json", AndroidKt: "StringsJa.kt", AndroidVal: "jaStrings", AppleLproj: "ja", AndroidRes: "values-ja"},
	{Canonical: "ko", WebFile: "ko.ts", WebExport: "ko", AppleFile: "strings-ko.json", AndroidKt: "StringsKo.kt", AndroidVal: "koStrings", AppleLproj: "ko", AndroidRes: "values-ko"},
	{Canonical: "ru", WebFile: "ru.ts", WebExport: "ru", AppleFile: "strings-ru.json", AndroidKt: "StringsRu.kt", AndroidVal: "ruStrings", AppleLproj: "ru", AndroidRes: "values-ru"},
	{Canonical: "es", WebFile: "es.ts", WebExport: "es", AppleFile: "strings-es.json", AndroidKt: "StringsEs.kt", AndroidVal: "esStrings", AppleLproj: "es", AndroidRes: "values-es"},
	{Canonical: "fr", WebFile: "fr.ts", WebExport: "fr", AppleFile: "strings-fr.json", AndroidKt: "StringsFr.kt", AndroidVal: "frStrings", AppleLproj: "fr", AndroidRes: "values-fr"},
	{Canonical: "de", WebFile: "de.ts", WebExport: "de", AppleFile: "strings-de.json", AndroidKt: "StringsDe.kt", AndroidVal: "deStrings", AppleLproj: "de", AndroidRes: "values-de"},
}

var (
	repoRootOnce  sync.Once
	repoRootVal   string
	repoRootErr   error
	fileCache           sync.Map
	strippedCache       sync.Map
	strippedJoinedCache sync.Map
)

type cachedFile struct {
	once sync.Once
	data []byte
	err  error
}

type cachedStrip struct {
	once   sync.Once
	lines  []string
	joined string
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

func hasNonASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return true
		}
	}
	return false
}

func stripCommentsCached(path string, raw []byte, ext string) []string {
	v, _ := strippedCache.LoadOrStore(path, &cachedStrip{})
	cs := v.(*cachedStrip)
	cs.once.Do(func() {
		cs.lines = stripCommentsLineByLine(string(raw), ext)
	})
	return cs.lines
}

func stripCommentsJoinedCached(path string, raw []byte, ext string) string {
	v, _ := strippedJoinedCache.LoadOrStore(path, &cachedStrip{})
	cs := v.(*cachedStrip)
	cs.once.Do(func() {
		cs.joined = strings.Join(stripCommentsCached(path, raw, ext), "\n")
	})
	return cs.joined
}
func hasCJK(s string) bool {
	return checkkit.HasCJK(s)
}
func stripCommentsLineByLine(src, ext string) []string {
	lines := strings.Split(src, "\n")
	for i, line := range lines {
		if strings.Contains(line, "i18n:allow-cjk") {
			lines[i] = ""
		}
	}
	return strings.Split(checkkit.StripCommentsLineByLine(strings.Join(lines, "\n")), "\n")
}
func scanTreeForCJK(t *testing.T, root string, relDirs []string, exts map[string]bool, skipPath func(rel string) bool) []string {
	t.Helper()
	var violations []string
	for _, rd := range relDirs {
		absDir := filepath.Join(root, rd)
		if _, err := os.Stat(absDir); os.IsNotExist(err) {
			continue
		}
		if err := filepath.WalkDir(absDir, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			if rel = filepath.ToSlash(rel); d.IsDir() {
				if base := d.Name(); base == ".git" || base == "node_modules" || base == "dist" || base == "build" || base == ".build" || base == "DerivedData" || base == ".gradle" {
					return filepath.SkipDir
				}
				if skipPath != nil && skipPath(rel) {
					return filepath.SkipDir
				}
				return nil
			}
			ext := filepath.Ext(path)
			if !exts[ext] {
				return nil
			}
			if skipPath != nil && skipPath(rel) {
				return nil
			}
			raw, err := readFileCached(path)
			if err != nil {
				return err
			}
			if !hasNonASCII(raw) {
				return nil
			}
			stripped := stripCommentsCached(path, raw, ext)
			for i, line := range stripped {
				if hasCJK(line) {
					snippet := strings.TrimSpace(line)
					if len(snippet) > 140 {
						snippet = snippet[:140] + "..."
					}
					violations = append(violations, rel+":"+itoa(i+1)+": "+snippet)
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("walk %s: %v", rd, err)
		}
	}
	return violations
}
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
func TestNoBackendCJKLeaks(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	if violations := scanTreeForCJK(
		t,
		root,
		[]string{"cmd", "internal"},
		map[string]bool{".go": true},
		func(rel string) bool {
			return strings.HasSuffix(rel, "_test.go") ||
				rel == "internal/web/dist" ||
				strings.HasPrefix(rel, "internal/web/dist/")
		},
	); len(violations) > 0 {
		t.Fatalf("found hardcoded CJK in Go backend (use English or mark intentional legacy migration lines with i18n:allow-cjk):\n%s", strings.Join(violations, "\n"))
	}
}
func TestNoClientCodeCJKLeaks(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	if violations := scanTreeForCJK(
		t,
		root,
		[]string{"apps/apple", "apps/android/app/src/main", "web/src"},
		map[string]bool{".swift": true, ".kt": true, ".java": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true},
		func(rel string) bool {
			if strings.Contains(rel, "Tests/") ||
				strings.HasSuffix(rel, "Tests.swift") ||
				strings.Contains(rel, ".test.") {
				return true
			}
			if strings.HasPrefix(rel, "apps/android/app/src/main/java/ai/pebble/android/i18n/Strings") &&
				rel != "apps/android/app/src/main/java/ai/pebble/android/i18n/Strings.kt" {
				return true
			}
			if strings.HasPrefix(rel, "web/src/lib/i18n/") && strings.HasSuffix(rel, ".ts") {
				return true
			}
			return false
		},
	); len(violations) > 0 {
		t.Fatalf("found hardcoded CJK in client UI/logic code (move to i18n dictionaries or mark intentional language names with i18n:allow-cjk):\n%s", strings.Join(violations, "\n"))
	}
}
func TestEnglishResourcesNoCJK(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	candidates := []string{"i18n/en.json", "apps/apple/Pebble/strings-en.json", "apps/apple/Pebble/en.lproj/InfoPlist.strings", "apps/apple/Pebble/en.lproj/Localizable.strings", "apps/apple/PebbleLiveActivity/en.lproj/InfoPlist.strings", "apps/apple/PebbleLiveActivity/en.lproj/Localizable.strings", "apps/apple/PebbleNotificationService/en.lproj/Localizable.strings", "apps/apple/Info.plist", "apps/apple/Info-macOS.plist", "apps/apple/PebbleLiveActivity/Info.plist", "build/darwin/Info.plist", "build/darwin/en.lproj/InfoPlist.strings", "apps/android/app/src/main/res/values/strings.xml"}
	var violations []string
	for _, rel := range candidates {
		abs := filepath.Join(root, rel)
		raw, err := os.ReadFile(abs)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if hasCJK(line) {
				violations = append(violations, rel+":"+itoa(i+1)+": "+strings.TrimSpace(line))
			}
		}
	}
	ktPath := filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/i18n/StringsEn.kt")
	ktRaw, err := readFileCached(ktPath)
	if err != nil {
		t.Fatalf("read StringsEn.kt: %v", err)
	}
	ktEnBlock, ktStartLine := extractBlock(string(ktRaw), `internal val enStrings: Map<String, String> = mapOf(`, "\n)")
	if ktEnBlock == "" {
		t.Fatal("failed to locate enStrings block in StringsEn.kt")
	}
	for i, line := range strings.Split(ktEnBlock, "\n") {
		if hasCJK(line) {
			violations = append(violations, "StringsEn.kt:"+itoa(ktStartLine+i)+": "+strings.TrimSpace(line))
		}
	}
	tsPath := filepath.Join(root, "web/src/lib/i18n/en.ts")
	tsRaw, err := readFileCached(tsPath)
	if err != nil {
		t.Fatalf("read web/src/lib/i18n/en.ts: %v", err)
	}
	tsEnBlock, tsStartLine := extractBlock(string(tsRaw), "export const en: Record<string, string> = {", "\n};")
	if tsEnBlock == "" {
		t.Fatal("failed to locate en block in web/src/lib/i18n/en.ts")
	}
	for i, line := range strings.Split(tsEnBlock, "\n") {
		if hasCJK(line) {
			violations = append(violations, "web/src/lib/i18n/en.ts:"+itoa(tsStartLine+i)+": "+strings.TrimSpace(line))
		}
	}
	if len(violations) > 0 {
		t.Fatalf("found CJK characters inside English resources:\n%s", strings.Join(violations, "\n"))
	}
}
func TestI18nKeyParity(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	enSpec := allLocaleSpecs[0]
	enApple := readJSONKeys(t, filepath.Join(root, "apps/apple/Pebble", enSpec.AppleFile))
	ktKeyRe := regexp.MustCompile(`"([^"]+)"\s+to\s+"`)
	tsKeyRe := regexp.MustCompile(`(?m)^\s+([A-Za-z0-9_]+):`)

	readAndroidKeys := func(spec localeClientSpec) map[string]bool {
		raw, err := readFileCached(filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/i18n", spec.AndroidKt))
		if err != nil {
			t.Fatalf("read %s: %v", spec.AndroidKt, err)
		}
		block, _ := extractBlock(string(raw), `internal val `+spec.AndroidVal+`: Map<String, String> = mapOf(`, "\n)")
		if block == "" {
			t.Fatalf("failed to extract %s from %s", spec.AndroidVal, spec.AndroidKt)
		}
		return extractRegexKeys(ktKeyRe, block)
	}
	readWebKeys := func(spec localeClientSpec) map[string]bool {
		raw, err := readFileCached(filepath.Join(root, "web/src/lib/i18n", spec.WebFile))
		if err != nil {
			t.Fatalf("read web/src/lib/i18n/%s: %v", spec.WebFile, err)
		}
		block, _ := extractBlock(string(raw), "export const "+spec.WebExport+": Record<string, string> = {", "\n};")
		if block == "" {
			t.Fatalf("failed to extract %s block from web/src/lib/i18n/%s", spec.WebExport, spec.WebFile)
		}
		return extractRegexKeys(tsKeyRe, block)
	}

	enKt := readAndroidKeys(enSpec)
	enTs := readWebKeys(enSpec)
	for _, spec := range allLocaleSpecs[1:] {
		appleKeys := readJSONKeys(t, filepath.Join(root, "apps/apple/Pebble", spec.AppleFile))
		assertSameKeys(t, "Apple "+spec.AppleFile, appleKeys, "Apple "+enSpec.AppleFile, enApple)
		ktKeys := readAndroidKeys(spec)
		assertSameKeys(t, "Android "+spec.AndroidVal, ktKeys, "Android "+enSpec.AndroidVal, enKt)
		tsKeys := readWebKeys(spec)
		assertSameKeys(t, "Web "+spec.Canonical, tsKeys, "Web "+enSpec.Canonical, enTs)
	}
}
func extractBlock(src, startMarker, endMarker string) (string, int) {
	startIdx := strings.Index(src, startMarker)
	if startIdx < 0 {
		return "", 0
	}
	bodyStart := startIdx + len(startMarker)
	endRel := strings.Index(src[bodyStart:], endMarker)
	if endRel < 0 {
		return "", 0
	}
	startLine := 1 + strings.Count(src[:bodyStart], "\n")
	return src[bodyStart : bodyStart+endRel], startLine
}
func readJSONKeys(t *testing.T, path string) map[string]bool {
	t.Helper()
	raw, err := readFileCached(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}
func extractRegexKeys(re *regexp.Regexp, block string) map[string]bool {
	out := make(map[string]bool)
	for _, m := range re.FindAllStringSubmatch(block, -1) {
		if len(m) >= 2 {
			out[m[1]] = true
		}
	}
	return out
}
func assertSameKeys(t *testing.T, nameA string, a map[string]bool, nameB string, b map[string]bool) {
	t.Helper()
	var onlyA, onlyB []string
	for k := range a {
		if !b[k] {
			onlyA = append(onlyA, k)
		}
	}
	for k := range b {
		if !a[k] {
			onlyB = append(onlyB, k)
		}
	}
	sort.Strings(onlyA)
	sort.Strings(onlyB)
	if len(onlyA) > 0 || len(onlyB) > 0 {
		t.Fatalf("key mismatch between %s and %s:\n only in %s: %v\n only in %s: %v", nameA, nameB, nameA, onlyA, nameB, onlyB)
	}
}
func TestCanonicalI18nSync(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	pyBin, err := exec.LookPath("python3")
	if err != nil {
		if pyBin, err = exec.LookPath("python"); err != nil {
			t.Fatalf("python3 not found in PATH; required to verify canonical i18n sync")
		}
	}
	scriptPath := filepath.Join(root, "scripts/sync_i18n.py")
	canonicalFiles, err := filepath.Glob(filepath.Join(root, "i18n", "*.json"))
	if err != nil {
		t.Fatalf("glob canonical i18n files: %v", err)
	}
	var locales []string
	for _, p := range canonicalFiles {
		name := strings.TrimSuffix(filepath.Base(p), ".json")
		if name != "" {
			locales = append(locales, name)
		}
	}
	sort.Strings(locales)
	args := []string{scriptPath, "--check", "--root", root}
	if len(locales) > 0 {
		args = append(args, "--locales", strings.Join(locales, ","))
	}
	type pyRes struct {
		out []byte
		err error
	}
	pyCh := make(chan pyRes, 1)
	go func() {
		out, cmdErr := exec.Command(pyBin, args...).CombinedOutput()
		pyCh <- pyRes{out: out, err: cmdErr}
	}()
	enScopes := readCanonicalScopes(t, filepath.Join(root, "i18n/en.json"))
	for _, spec := range allLocaleSpecs[1:] {
		rel := "i18n/" + spec.Canonical + ".json"
		locScopes := readCanonicalScopes(t, filepath.Join(root, rel))
		for _, scope := range []string{"shared", "native", "web_apple", "web_android", "web", "apple", "android"} {
			assertSameKeys(t, "i18n/en.json:"+scope, enScopes[scope], rel+":"+scope, locScopes[scope])
		}
	}
	res := <-pyCh
	if res.err != nil {
		t.Fatalf("canonical i18n sync check failed (%v):\n%s", res.err, strings.TrimSpace(string(res.out)))
	}
}
func readCanonicalScopes(t *testing.T, path string) map[string]map[string]bool {
	t.Helper()
	raw, err := readFileCached(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc struct {
		Shared     map[string]string `json:"shared"`
		Native     map[string]string `json:"native"`
		WebApple   map[string]string `json:"web_apple"`
		WebAndroid map[string]string `json:"web_android"`
		Web        map[string]string `json:"web"`
		Apple      map[string]string `json:"apple"`
		Android    map[string]string `json:"android"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	toSet := func(m map[string]string) map[string]bool {
		out := make(map[string]bool, len(m))
		for k := range m {
			out[k] = true
		}
		return out
	}
	return map[string]map[string]bool{"shared": toSet(doc.Shared), "native": toSet(doc.Native), "web_apple": toSet(doc.WebApple), "web_android": toSet(doc.WebAndroid), "web": toSet(doc.Web), "apple": toSet(doc.Apple), "android": toSet(doc.Android)}
}

var (
	reSwiftTCall   = regexp.MustCompile(`\b(?:hub|L|store)\.t\(`)
	reKotlinTCall  = regexp.MustCompile(`\b(?:store|L|i18n)\.t\(`)
	reWebTCall     = regexp.MustCompile(`(^|[^A-Za-z0-9_$.])t\(`)
	reSingleKeyLit = regexp.MustCompile(`^\s*["']([A-Za-z0-9_.-]+)["']\s*$`)
	reBranchKeyLit = regexp.MustCompile(`(?:\?|:|\belse\b|\))\s*["']([A-Za-z0-9_.-]+)["']`)
)

func extractStaticI18nKeys(src string, callRe *regexp.Regexp) []string {
	var keys []string
	for _, loc := range callRe.FindAllStringIndex(src, -1) {
		i := loc[1]
		for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r') {
			i++
		}
		start := i
		depth := 0
		inQuote := byte(0)
		for i < len(src) {
			c := src[i]
			if inQuote != 0 {
				if c == '\\' && i+1 < len(src) {
					i += 2
					continue
				}
				if c == inQuote {
					inQuote = 0
				}
				i++
				continue
			}
			if c == '"' || c == '\'' {
				inQuote = c
				i++
				continue
			}
			if c == '(' || c == '[' || c == '{' {
				depth++
			} else if c == ')' || c == ']' || c == '}' {
				if depth == 0 {
					break
				}
				depth--
			} else if c == ',' && depth == 0 {
				break
			}
			i++
		}
		first := src[start:i]
		if m := reSingleKeyLit.FindStringSubmatch(first); len(m) == 2 {
			keys = append(keys, m[1])
			continue
		}
		if (strings.Contains(first, "?") && strings.Contains(first, ":")) || (strings.Contains(first, "if") && strings.Contains(first, "else")) {
			for _, m := range reBranchKeyLit.FindAllStringSubmatch(first, -1) {
				if len(m) == 2 {
					keys = append(keys, m[1])
				}
			}
		}
	}
	return keys
}
func scanMissingI18nRefs(t *testing.T, root, relDir string, exts map[string]bool, skipPath func(string) bool, callRe *regexp.Regexp, dict map[string]bool) []string {
	t.Helper()
	var missing []string
	absDir := filepath.Join(root, relDir)
	if err := filepath.WalkDir(absDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel = filepath.ToSlash(rel); d.IsDir() {
			if base := d.Name(); base == ".git" || base == "node_modules" || base == "dist" || base == "build" || base == ".build" {
				return filepath.SkipDir
			}
			if skipPath != nil && skipPath(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		ext := filepath.Ext(path)
		if !exts[ext] || (skipPath != nil && skipPath(rel)) {
			return nil
		}
		raw, err := readFileCached(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(raw, []byte("t(")) {
			return nil
		}
		stripped := stripCommentsJoinedCached(path, raw, ext)
		seen := map[string]bool{}
		for _, k := range extractStaticI18nKeys(stripped, callRe) {
			if !dict[k] && !seen[k] {
				seen[k] = true
				missing = append(missing, rel+": missing key "+k)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("walk %s: %v", relDir, err)
	}
	sort.Strings(missing)
	return missing
}
func TestReferencedI18nKeysExist(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	enApple := readJSONKeys(t, filepath.Join(root, "apps/apple/Pebble/strings-en.json"))
	enKtRawBytes, err := readFileCached(filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/i18n/StringsEn.kt"))
	if err != nil {
		t.Fatalf("read StringsEn.kt: %v", err)
	}
	enKtBlock, _ := extractBlock(string(enKtRawBytes), `internal val enStrings: Map<String, String> = mapOf(`, "\n)")
	enKt := extractRegexKeys(regexp.MustCompile(`"([^"]+)"\s+to\s+"`), enKtBlock)
	enTsRawBytes, err := readFileCached(filepath.Join(root, "web/src/lib/i18n/en.ts"))
	if err != nil {
		t.Fatalf("read web/src/lib/i18n/en.ts: %v", err)
	}
	enTsBlock, _ := extractBlock(string(enTsRawBytes), "export const en: Record<string, string> = {", "\n};")
	enTs := extractRegexKeys(regexp.MustCompile(`(?m)^\s+([A-Za-z0-9_]+):`), enTsBlock)
	results := make([][]string, 3)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		results[0] = scanMissingI18nRefs(t, root, "apps/apple/Pebble", map[string]bool{".swift": true}, nil, reSwiftTCall, enApple)
	}()
	go func() {
		defer wg.Done()
		results[1] = scanMissingI18nRefs(
			t, root, "apps/android/app/src/main/java",
			map[string]bool{".kt": true},
			func(rel string) bool { return strings.Contains(rel, "/i18n/") },
			reKotlinTCall, enKt,
		)
	}()
	go func() {
		defer wg.Done()
		results[2] = scanMissingI18nRefs(
			t, root, "web/src",
			map[string]bool{".ts": true, ".tsx": true},
			func(rel string) bool { return strings.Contains(rel, "/i18n/") || strings.Contains(rel, ".test.") },
			reWebTCall, enTs,
		)
	}()
	wg.Wait()
	var violations []string
	for _, r := range results {
		violations = append(violations, r...)
	}
	if len(violations) > 0 {
		t.Fatalf("found references to undefined i18n keys:\n%s", strings.Join(violations, "\n"))
	}
	if got := extractStaticI18nKeys(`hub.t("missingKey"); store.t(if (x) "a" else "b"); t('webKey', { n: 1 })`, reWebTCall); len(got) != 1 || got[0] != "webKey" {
		t.Fatalf("expected web extractor to catch webKey, got %v", got)
	}
	if gotSwift := extractStaticI18nKeys(`hub.t("missingKey"); L.t(ok ? "yesKey" : "noKey")`, reSwiftTCall); len(gotSwift) != 3 {
		t.Fatalf("expected swift extractor to catch 3 keys, got %v", gotSwift)
	}
	if gotKt := extractStaticI18nKeys(`store.t("missingKey"); store.t(if (ok) "yesKey" else "noKey")`, reKotlinTCall); len(gotKt) != 3 {
		t.Fatalf("expected kotlin extractor to catch 3 keys, got %v", gotKt)
	}
}

func TestBackendErrorCodeAndCapabilityConsistency(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)

	// 1. Verify every Desktop V2 structured error code has valid snake_case naming,
	//    exists in all client i18n dictionaries, and is mapped across Web/Apple/Android.
	enApple := readJSONKeys(t, filepath.Join(root, "apps/apple/Pebble/strings-en.json"))
	enKtRaw, err := readFileCached(filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/i18n/StringsEn.kt"))
	if err != nil {
		t.Fatalf("read StringsEn.kt: %v", err)
	}
	enKtBlock, _ := extractBlock(string(enKtRaw), `internal val enStrings: Map<String, String> = mapOf(`, "\n)")
	enKt := extractRegexKeys(regexp.MustCompile(`"([^"]+)"\s+to\s+"`), enKtBlock)

	enTsRaw, err := readFileCached(filepath.Join(root, "web/src/lib/i18n/en.ts"))
	if err != nil {
		t.Fatalf("read web/src/lib/i18n/en.ts: %v", err)
	}
	enTsBlock, _ := extractBlock(string(enTsRaw), "export const en: Record<string, string> = {", "\n};")
	enTs := extractRegexKeys(regexp.MustCompile(`(?m)^\s+([A-Za-z0-9_]+):`), enTsBlock)

	webProtoRaw, err := os.ReadFile(filepath.Join(root, "web/src/components/desktop/desktopV2Protocol.ts"))
	if err != nil {
		t.Fatalf("read desktopV2Protocol.ts: %v", err)
	}
	webWireCoreRaw, err := os.ReadFile(filepath.Join(root, "web/src/components/desktop/desktopV2WireCore.ts"))
	if err != nil {
		t.Fatalf("read desktopV2WireCore.ts: %v", err)
	}
	appleProtoRaw, err := os.ReadFile(filepath.Join(root, "apps/apple/Pebble/DesktopV2Protocol.swift"))
	if err != nil {
		t.Fatalf("read DesktopV2Protocol.swift: %v", err)
	}
	androidProtoRaw, err := os.ReadFile(filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/ui/desktop/DesktopV2Protocol.kt"))
	if err != nil {
		t.Fatalf("read DesktopV2Protocol.kt: %v", err)
	}
	androidWireCoreRaw, err := os.ReadFile(filepath.Join(root, "apps/android/app/src/main/java/ai/pebble/android/ui/desktop/DesktopV2WireCore.kt"))
	if err != nil {
		t.Fatalf("read DesktopV2WireCore.kt: %v", err)
	}
	webProto := string(webProtoRaw) + "\n" + string(webWireCoreRaw)
	appleProto := string(appleProtoRaw)
	androidProto := string(androidProtoRaw) + "\n" + string(androidWireCoreRaw)

	type v2ErrDesc struct {
		Code    string
		I18nKey string
	}
	var descriptors []v2ErrDesc
	for _, d := range v2wire.ErrorDescriptors() {
		if d.Code == v2wire.ErrCodeAudioUnavailable {
			continue
		}
		descriptors = append(descriptors, v2ErrDesc{Code: d.Code, I18nKey: d.I18nKey})
	}
	if len(descriptors) == 0 {
		t.Fatal("failed to load V2ErrorDescriptor entries from pebble-kit/desktop/v2wire")
	}

	reSnakeCode := regexp.MustCompile(`^[a-z][a-z0-9_]+$`)
	seenCodes := map[string]bool{}
	var violations []string
	for _, desc := range descriptors {
		if !reSnakeCode.MatchString(desc.Code) {
			violations = append(violations, "invalid V2 error code format: "+desc.Code)
		}
		if seenCodes[desc.Code] {
			violations = append(violations, "duplicate V2 error code: "+desc.Code)
		}
		seenCodes[desc.Code] = true
		if desc.I18nKey == "" {
			violations = append(violations, "missing I18nKey for V2 error code: "+desc.Code)
			continue
		}
		if !enApple[desc.I18nKey] {
			violations = append(violations, "Apple i18n missing key "+desc.I18nKey+" for error code "+desc.Code)
		}
		if !enKt[desc.I18nKey] {
			violations = append(violations, "Android i18n missing key "+desc.I18nKey+" for error code "+desc.Code)
		}
		if !enTs[desc.I18nKey] {
			violations = append(violations, "Web i18n missing key "+desc.I18nKey+" for error code "+desc.Code)
		}
		if !strings.Contains(webProto, desc.Code) {
			violations = append(violations, "Web desktopV2Protocol.ts missing error code "+desc.Code)
		}
		if !strings.Contains(appleProto, `"`+desc.Code+`"`) {
			violations = append(violations, "Apple DesktopV2Protocol.swift missing error code "+desc.Code)
		}
		if !strings.Contains(androidProto, `"`+desc.Code+`"`) {
			violations = append(violations, "Android DesktopV2Protocol.kt missing error code "+desc.Code)
		}
	}

	// 2. Verify protocol.go capability and ErrCode constants have valid naming and no duplicate values.
	protoPath := filepath.Join(root, "internal/protocol/protocol.go")
	fset := token.NewFileSet()
	protoFile, err := parser.ParseFile(fset, protoPath, nil, 0)
	if err != nil {
		t.Fatalf("parse internal/protocol/protocol.go: %v", err)
	}
	reCapKey := regexp.MustCompile(`^[a-z][a-z0-9._-]+$`)
	seenCaps := map[string]string{}
	seenProtoErrs := map[string]string{}
	for _, decl := range protoFile.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				val, err := strconv.Unquote(lit.Value)
				if err != nil {
					continue
				}
				if strings.HasPrefix(name.Name, "Cap") {
					if !reCapKey.MatchString(val) {
						violations = append(violations, "invalid capability key "+name.Name+"="+val)
					}
					if prev, dup := seenCaps[val]; dup {
						violations = append(violations, "duplicate capability value "+val+" in "+prev+" and "+name.Name)
					}
					seenCaps[val] = name.Name
				} else if strings.HasPrefix(name.Name, "ErrCode") {
					if !reSnakeCode.MatchString(val) {
						violations = append(violations, "invalid protocol ErrCode "+name.Name+"="+val)
					}
					if prev, dup := seenProtoErrs[val]; dup {
						violations = append(violations, "duplicate protocol ErrCode value "+val+" in "+prev+" and "+name.Name)
					}
					seenProtoErrs[val] = name.Name
				}
			}
		}
	}
	for _, capVal := range protocol.ServerCapabilitiesWithOptions(protocol.ServerCapabilitiesOptions{VirtualSupported: true, HEVCSupported: true}) {
		if _, ok := seenCaps[capVal]; !ok {
			violations = append(violations, "ServerCapabilitiesWithOptions returned undocumented capability "+capVal)
		}
	}
	for _, capVal := range protocol.DaemonCapabilities() {
		if _, ok := seenCaps[capVal]; !ok {
			violations = append(violations, "DaemonCapabilities returned undocumented capability "+capVal)
		}
	}
	if len(violations) > 0 {
		t.Fatalf("backend error code / capability consistency violations:\n%s", strings.Join(violations, "\n"))
	}
}

func TestInfoPlistStringsLocalizationParity(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	entryRE := regexp.MustCompile(`(?m)^\s*"([^"]+)"\s*=\s*"((?:\\.|[^"])*)"\s*;`)
	usageRE := regexp.MustCompile(`<key>([A-Za-z0-9_]+UsageDescription)</key>`)
	pbxUsageRE := regexp.MustCompile(`INFOPLIST_KEY_([A-Za-z0-9_]+UsageDescription)\s*=`)
	parseStrings := func(rel string) map[string]string {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		out := map[string]string{}
		for _, m := range entryRE.FindAllStringSubmatch(string(raw), -1) {
			out[m[1]] = m[2]
		}
		return out
	}

	pebbleInfoByLproj := map[string]map[string]string{}
	enPebbleInfo := parseStrings("apps/apple/Pebble/en.lproj/InfoPlist.strings")
	enPebbleLoc := parseStrings("apps/apple/Pebble/en.lproj/Localizable.strings")
	enDarwinInfo := parseStrings("build/darwin/en.lproj/InfoPlist.strings")
	pebbleInfoByLproj["en"] = enPebbleInfo

	for _, spec := range allLocaleSpecs[1:] {
		lp := spec.AppleLproj
		infoRel := "apps/apple/Pebble/" + lp + ".lproj/InfoPlist.strings"
		locRel := "apps/apple/Pebble/" + lp + ".lproj/Localizable.strings"
		darwinRel := "build/darwin/" + lp + ".lproj/InfoPlist.strings"
		infoMap := parseStrings(infoRel)
		locMap := parseStrings(locRel)
		darwinMap := parseStrings(darwinRel)
		pebbleInfoByLproj[lp] = infoMap

		for k := range enPebbleInfo {
			if v, ok := infoMap[k]; !ok || strings.TrimSpace(v) == "" {
				t.Errorf("%s missing or empty key %q", infoRel, k)
			}
		}
		for k := range infoMap {
			if _, ok := enPebbleInfo[k]; !ok {
				t.Errorf("%s has extra key %q missing from en.lproj", infoRel, k)
			}
		}
		for k := range enPebbleLoc {
			if v, ok := locMap[k]; !ok || strings.TrimSpace(v) == "" {
				t.Errorf("%s missing or empty key %q", locRel, k)
			}
		}
		for k := range locMap {
			if _, ok := enPebbleLoc[k]; !ok {
				t.Errorf("%s has extra key %q missing from en.lproj", locRel, k)
			}
		}
		for k := range enDarwinInfo {
			if v, ok := darwinMap[k]; !ok || strings.TrimSpace(v) == "" {
				t.Errorf("%s missing or empty key %q", darwinRel, k)
			}
		}
		for k := range darwinMap {
			if _, ok := enDarwinInfo[k]; !ok {
				t.Errorf("%s has extra key %q missing from build/darwin/en.lproj", darwinRel, k)
			}
		}
	}

	for _, rel := range []string{"apps/apple/Info.plist", "apps/apple/Info-macOS.plist"} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		src := string(raw)
		for _, m := range usageRE.FindAllStringSubmatch(src, -1) {
			k := m[1]
			for _, spec := range allLocaleSpecs {
				if _, ok := pebbleInfoByLproj[spec.AppleLproj][k]; !ok {
					t.Errorf("%s declares %s missing from %s.lproj/InfoPlist.strings", rel, k, spec.AppleLproj)
				}
			}
		}
	}
	if pbxRaw, err := os.ReadFile(filepath.Join(root, "apps/apple/Pebble.xcodeproj/project.pbxproj")); err == nil {
		for _, m := range pbxUsageRE.FindAllStringSubmatch(string(pbxRaw), -1) {
			k := m[1]
			for _, spec := range allLocaleSpecs {
				if _, ok := pebbleInfoByLproj[spec.AppleLproj][k]; !ok {
					t.Errorf("project.pbxproj declares %s missing from %s.lproj/InfoPlist.strings", k, spec.AppleLproj)
				}
			}
		}
	}
}

func TestCanonicalPlaceholderParity(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	phRE := regexp.MustCompile(`\{\{?[A-Za-z0-9_]+\}?\}|%[0-9]*\$?[@dfs]`)
	pluralRE := regexp.MustCompile(`\{([A-Za-z0-9_]+)\|([^{}]+)\}`)
	extract := func(s string) string {
		if strings.IndexByte(s, '{') < 0 && strings.IndexByte(s, '%') < 0 {
			return ""
		}
		m := phRE.FindAllString(s, -1)
		sort.Strings(m)
		return strings.Join(m, ",")
	}
	type canonicalDoc struct {
		Shared     map[string]string            `json:"shared"`
		Native     map[string]string            `json:"native"`
		WebApple   map[string]string            `json:"web_apple"`
		WebAndroid map[string]string            `json:"web_android"`
		Web        map[string]string            `json:"web"`
		Apple      map[string]string            `json:"apple"`
		Android    map[string]string            `json:"android"`
		Overrides  map[string]map[string]string `json:"overrides"`
	}
	loadDoc := func(rel string) (map[string]map[string]string, map[string]map[string]string) {
		raw, err := readFileCached(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		var doc canonicalDoc
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		return map[string]map[string]string{
			"shared": doc.Shared, "native": doc.Native, "web_apple": doc.WebApple,
			"web_android": doc.WebAndroid, "web": doc.Web, "apple": doc.Apple, "android": doc.Android,
		}, doc.Overrides
	}
	enScopes, _ := loadDoc("i18n/en.json")
	for _, spec := range allLocaleSpecs[1:] {
		rel := "i18n/" + spec.Canonical + ".json"
		locScopes, locOverrides := loadDoc(rel)
		for scope, enMap := range enScopes {
			locMap := locScopes[scope]
			for k, ev := range enMap {
				lv, ok := locMap[k]
				if !ok {
					continue
				}
				if strings.TrimSpace(ev) != "" && strings.TrimSpace(lv) == "" {
					t.Errorf("empty translation in %s %s.%s", rel, scope, k)
				}
				if eph, lph := extract(ev), extract(lv); eph != lph {
					t.Errorf("placeholder mismatch in %s %s.%s: en=[%s] %s=[%s]", rel, scope, k, eph, spec.Canonical, lph)
				}
				if strings.IndexByte(lv, '{') >= 0 {
					for _, pm := range pluralRE.FindAllStringSubmatch(lv, -1) {
						forms := strings.Split(pm[2], "|")
						if spec.Canonical == "ru" {
							if len(forms) != 4 {
								t.Errorf("Russian plural in %s %s.%s must have 4 forms (one|few|many|other), got %d: %q", rel, scope, k, len(forms), pm[0])
							}
						} else if len(forms) != 2 && len(forms) != 4 {
							t.Errorf("invalid plural form count (%d) in %s %s.%s: %q", len(forms), rel, scope, k, pm[0])
						}
					}
				}
			}
		}
		for plat, ovMap := range locOverrides {
			for k, lv := range ovMap {
				if strings.TrimSpace(lv) == "" {
					t.Errorf("empty override in %s overrides.%s.%s", rel, plat, k)
				}
			}
		}
	}
}

func TestLiveActivityStringsParityAndRefs(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	entryRE := regexp.MustCompile(`(?m)^\s*"([^"]+)"\s*=\s*"((?:\\.|[^"])*)"\s*;`)
	parseStrings := func(rel string) map[string]string {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		out := map[string]string{}
		for _, m := range entryRE.FindAllStringSubmatch(string(raw), -1) {
			out[m[1]] = m[2]
		}
		return out
	}
	en := parseStrings("apps/apple/PebbleLiveActivity/en.lproj/Localizable.strings")
	enInfo := parseStrings("apps/apple/PebbleLiveActivity/en.lproj/InfoPlist.strings")
	byLproj := map[string]map[string]string{"en": en}
	for _, spec := range allLocaleSpecs[1:] {
		lp := spec.AppleLproj
		locRel := "apps/apple/PebbleLiveActivity/" + lp + ".lproj/Localizable.strings"
		infoRel := "apps/apple/PebbleLiveActivity/" + lp + ".lproj/InfoPlist.strings"
		m := parseStrings(locRel)
		infoMap := parseStrings(infoRel)
		byLproj[lp] = m
		for k := range en {
			if v, ok := m[k]; !ok || strings.TrimSpace(v) == "" {
				t.Errorf("%s missing or empty key %q", locRel, k)
			}
		}
		for k := range m {
			if _, ok := en[k]; !ok {
				t.Errorf("%s has extra key %q missing from en.lproj", locRel, k)
			}
		}
		for k := range enInfo {
			if v, ok := infoMap[k]; !ok || strings.TrimSpace(v) == "" {
				t.Errorf("%s missing or empty key %q", infoRel, k)
			}
		}
	}
	laRefRE := regexp.MustCompile(`"(la\.[A-Za-z0-9_.]+)"`)
	if err := filepath.WalkDir(filepath.Join(root, "apps/apple"), func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if base := d.Name(); base == "Tests" || base == "DerivedData" || base == ".build" {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".swift" {
			return nil
		}
		raw, err := readFileCached(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(raw, []byte(`"la.`)) {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		for _, m := range laRefRE.FindAllStringSubmatch(string(raw), -1) {
			k := m[1]
			for _, spec := range allLocaleSpecs {
				if _, ok := byLproj[spec.AppleLproj][k]; !ok {
					t.Errorf("%s references %q missing from PebbleLiveActivity/%s.lproj/Localizable.strings", filepath.ToSlash(rel), k, spec.AppleLproj)
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("walk apps/apple: %v", err)
	}
}

func TestAppleLocalizationResourcesNotExcluded(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "apps/apple/Pebble.xcodeproj/project.pbxproj"))
	if err != nil {
		t.Fatalf("read project.pbxproj: %v", err)
	}
	pbxSrc := string(raw)
	excRE := regexp.MustCompile(`(?s)membershipExceptions\s*=\s*\((.*?)\);`)
	forbidden := []string{"Localizable.strings", "InfoPlist.strings"}
	for _, spec := range allLocaleSpecs {
		forbidden = append(forbidden, spec.AppleFile, spec.AppleLproj+".lproj")
	}
	for _, m := range excRE.FindAllStringSubmatch(pbxSrc, -1) {
		body := m[1]
		for _, f := range forbidden {
			if strings.Contains(body, f) {
				t.Errorf("project.pbxproj membershipExceptions excludes localization resource %q", f)
			}
		}
	}

	knownRE := regexp.MustCompile(`(?s)knownRegions\s*=\s*\((.*?)\);`)
	km := knownRE.FindStringSubmatch(pbxSrc)
	if len(km) < 2 {
		t.Fatal("failed to locate knownRegions in project.pbxproj")
	}
	knownBody := km[1]
	for _, spec := range allLocaleSpecs {
		lp := spec.AppleLproj
		if !strings.Contains(knownBody, lp) {
			t.Errorf("project.pbxproj knownRegions missing locale %q", lp)
		}
	}

	plistPaths := []string{
		"apps/apple/Info.plist",
		"apps/apple/Info-macOS.plist",
		"apps/apple/PebbleLiveActivity/Info.plist",
		"apps/apple/PebbleNotificationService/Info.plist",
		"build/darwin/Info.plist",
	}
	locArrRE := regexp.MustCompile(`(?s)<key>CFBundleLocalizations</key>\s*<array>(.*?)</array>`)
	for _, rel := range plistPaths {
		plistRaw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		lm := locArrRE.FindStringSubmatch(string(plistRaw))
		if len(lm) < 2 {
			t.Errorf("%s missing CFBundleLocalizations array", rel)
			continue
		}
		for _, spec := range allLocaleSpecs {
			wantTag := "<string>" + spec.AppleLproj + "</string>"
			if !strings.Contains(lm[1], wantTag) {
				t.Errorf("%s CFBundleLocalizations missing %s", rel, spec.AppleLproj)
			}
		}
	}
}

func TestAndroidStringsXMLParity(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	type xmlString struct {
		Name  string `xml:"name,attr"`
		Value string `xml:",chardata"`
	}
	type xmlResources struct {
		Strings []xmlString `xml:"string"`
	}
	parseXML := func(rel string) map[string]string {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		var doc xmlResources
		if err := xml.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		out := make(map[string]string, len(doc.Strings))
		for _, s := range doc.Strings {
			out[s.Name] = s.Value
		}
		return out
	}
	en := parseXML("apps/android/app/src/main/res/values/strings.xml")
	if len(en) == 0 {
		t.Fatal("apps/android/app/src/main/res/values/strings.xml has no <string> entries")
	}
	for _, spec := range allLocaleSpecs[1:] {
		rel := "apps/android/app/src/main/res/" + spec.AndroidRes + "/strings.xml"
		loc := parseXML(rel)
		for k, ev := range en {
			lv, ok := loc[k]
			if !ok {
				t.Errorf("%s missing key %q", rel, k)
			} else if strings.TrimSpace(ev) != "" && strings.TrimSpace(lv) == "" {
				t.Errorf("%s has empty value for key %q", rel, k)
			}
		}
		for k := range loc {
			if _, ok := en[k]; !ok {
				t.Errorf("%s has extra key %q missing from values/strings.xml", rel, k)
			}
		}
	}
}

func TestPushLocParity(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	specs := push.AllLocKeySpecs()
	if len(specs) == 0 {
		t.Fatal("push.AllLocKeySpecs() returned empty list")
	}

	specByKey := make(map[string]push.LocKeySpec, len(specs))
	for _, s := range specs {
		if _, dup := specByKey[s.Key]; dup {
			t.Fatalf("duplicate push loc key spec: %q", s.Key)
		}
		specByKey[s.Key] = s
	}

	entryRE := regexp.MustCompile(`(?m)^\s*"([^"]+)"\s*=\s*"((?:\\.|[^"])*)"\s*;`)
	phRE := regexp.MustCompile(`\{([0-9]+)\}`)

	parseStrings := func(rel string) map[string]string {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		out := make(map[string]string)
		for _, m := range entryRE.FindAllStringSubmatch(string(raw), -1) {
			unesc, err := strconv.Unquote(`"` + m[2] + `"`)
			if err != nil {
				unesc = m[2]
			}
			out[m[1]] = unesc
		}
		return out
	}

	type canonicalSharedDoc struct {
		Shared map[string]string `json:"shared"`
	}

	for _, locSpec := range allLocaleSpecs {
		canonRel := "i18n/" + locSpec.Canonical + ".json"
		raw, err := readFileCached(filepath.Join(root, canonRel))
		if err != nil {
			t.Fatalf("read %s: %v", canonRel, err)
		}
		var doc canonicalSharedDoc
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", canonRel, err)
		}

		nseRel := "apps/apple/PebbleNotificationService/" + locSpec.AppleLproj + ".lproj/Localizable.strings"
		nseMap := parseStrings(nseRel)

		for _, ks := range specs {
			canonVal, ok := doc.Shared[ks.Key]
			if !ok || strings.TrimSpace(canonVal) == "" {
				t.Errorf("%s missing or empty push key %q", canonRel, ks.Key)
				continue
			}
			var gotIdx []int
			for _, pm := range phRE.FindAllStringSubmatch(canonVal, -1) {
				idx, err := strconv.Atoi(pm[1])
				if err == nil {
					gotIdx = append(gotIdx, idx)
				}
			}
			sort.Ints(gotIdx)
			wantIdx := make([]int, ks.Args)
			for i := 0; i < ks.Args; i++ {
				wantIdx[i] = i
			}
			if len(gotIdx) != len(wantIdx) {
				t.Errorf("%s key %q placeholder count=%d, want %d (val=%q)", canonRel, ks.Key, len(gotIdx), len(wantIdx), canonVal)
			} else {
				for i := range wantIdx {
					if gotIdx[i] != wantIdx[i] {
						t.Errorf("%s key %q placeholders=%v, want %v (val=%q)", canonRel, ks.Key, gotIdx, wantIdx, canonVal)
						break
					}
				}
			}

			nseVal, ok := nseMap[ks.Key]
			if !ok || strings.TrimSpace(nseVal) == "" {
				t.Errorf("%s missing or empty push key %q", nseRel, ks.Key)
			} else if nseVal != canonVal {
				t.Errorf("%s key %q drifted from %s:\n  nse:   %q\n  canon: %q", nseRel, ks.Key, canonRel, nseVal, canonVal)
			}
		}

		for k := range nseMap {
			if _, ok := specByKey[k]; !ok {
				t.Errorf("%s has extra key %q not registered in push.AllLocKeySpecs()", nseRel, k)
			}
		}
	}
}

func TestNoDuplicateSectionPickerLabels(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	// Flag a Section whose header key matches a Picker title inside it when .labelsHidden() is omitted.
	reSecHead := regexp.MustCompile(`(?s)Section\s*\(\s*(?:header:\s*Text\()?\s*hub\.t\("([^"]+)"\)\s*\)?\s*\)?\s*\{`)
	reSecTail := regexp.MustCompile(`(?s)header:\s*\{\s*Text\(\s*hub\.t\("([^"]+)"\)\s*\)\s*\}`)
	rePicker := regexp.MustCompile(`(?s)\bPicker\s*\(\s*hub\.t\("([^"]+)"\)`)
	checkBlock := func(rel, headerKey, block string) {
		for _, pm := range rePicker.FindAllStringSubmatchIndex(block, -1) {
			pKey := block[pm[2]:pm[3]]
			if pKey != headerKey {
				continue
			}
			// Advance past the Picker(...) argument list before locating its content closure.
			parenPos := pm[1]
			pDepth := 1
			for parenPos < len(block) && pDepth > 0 {
				if block[parenPos] == '(' {
					pDepth++
				} else if block[parenPos] == ')' {
					pDepth--
				}
				parenPos++
			}
			braceStart := strings.IndexByte(block[parenPos:], '{')
			if braceStart < 0 {
				continue
			}
			pos := parenPos + braceStart
			depth := 0
			for pos < len(block) {
				if block[pos] == '{' {
					depth++
				} else if block[pos] == '}' {
					depth--
					if depth == 0 {
						pos++
						break
					}
				}
				pos++
			}
			modEnd := pos + 320
			if modEnd > len(block) {
				modEnd = len(block)
			}
			if !strings.Contains(block[pos:modEnd], ".labelsHidden()") {
				t.Errorf("%s: Section and Picker both use %q without .labelsHidden()", rel, headerKey)
			}
		}
	}
	if err := filepath.WalkDir(filepath.Join(root, "apps/apple/Pebble"), func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || filepath.Ext(path) != ".swift" {
			return walkErr
		}
		raw, err := readFileCached(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(raw, []byte("Section")) || !bytes.Contains(raw, []byte("Picker")) {
			return nil
		}
		src := string(raw)
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		for _, m := range reSecHead.FindAllStringSubmatchIndex(src, -1) {
			end := m[1] + 2000
			if end > len(src) {
				end = len(src)
			}
			checkBlock(rel, src[m[2]:m[3]], src[m[1]:end])
		}
		for _, m := range reSecTail.FindAllStringSubmatchIndex(src, -1) {
			start := m[0] - 2000
			if start < 0 {
				start = 0
			}
			checkBlock(rel, src[m[2]:m[3]], src[start:m[0]])
		}
		return nil
	}); err != nil {
		t.Fatalf("walk apps/apple/Pebble: %v", err)
	}
}

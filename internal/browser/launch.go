package browser

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type browserSearchEnv struct {
	goos           string
	goarch         string
	getenv         func(string) string
	lookPath       func(string) (string, error)
	stat           func(string) (os.FileInfo, error)
	readDir        func(string) ([]os.DirEntry, error)
	userHomeDir    func() (string, error)
	userCacheDir   func() (string, error)
	executablePath func() (string, error)
}

func defaultBrowserSearchEnv() browserSearchEnv {
	return browserSearchEnv{
		goos:           runtime.GOOS,
		goarch:         runtime.GOARCH,
		getenv:         os.Getenv,
		lookPath:       exec.LookPath,
		stat:           os.Stat,
		readDir:        os.ReadDir,
		userHomeDir:    os.UserHomeDir,
		userCacheDir:   os.UserCacheDir,
		executablePath: os.Executable,
	}
}

// FindBrowserExecutable locates a Chromium-based browser executable.
// Kept backwards-compatible for callers that do not distinguish headed vs headless mode;
// prefer FindBrowserExecutableForMode for managed browser launches.
func FindBrowserExecutable() (string, error) {
	return FindBrowserExecutableForMode(true)
}

// FindBrowserExecutableForMode locates a Chromium-based browser executable appropriate
// for the requested mode. On macOS in headless mode, it strongly prefers non-.app or
// distinct-bundle-ID binaries (chrome-headless-shell, Google Chrome for Testing,
// Chromium, Chrome Canary/Beta/Dev) and refuses to fall back to system Google Chrome.app
// so headless automation never hijacks the com.google.Chrome LaunchServices singleton.
const browserExeCacheTTL = 60 * time.Second

type browserExeCacheKey struct {
	headed bool
	pebble string
	chrome string
	agent  string
}

type browserExeCacheEntry struct {
	path     string
	err      error
	cachedAt time.Time
}

var (
	browserExeCacheMu sync.Mutex
	browserExeCache   = map[browserExeCacheKey]browserExeCacheEntry{}
)

func FindBrowserExecutableForMode(headed bool) (string, error) {
	key := browserExeCacheKey{
		headed: headed,
		pebble: strings.TrimSpace(os.Getenv("PEBBLE_BROWSER_EXECUTABLE_PATH")),
		chrome: strings.TrimSpace(os.Getenv("CHROME_PATH")),
		agent:  strings.TrimSpace(os.Getenv("AGENT_BROWSER_EXECUTABLE_PATH")),
	}
	now := time.Now()
	browserExeCacheMu.Lock()
	if ent, ok := browserExeCache[key]; ok && now.Sub(ent.cachedAt) < browserExeCacheTTL {
		browserExeCacheMu.Unlock()
		return ent.path, ent.err
	}
	browserExeCacheMu.Unlock()

	p, err := findBrowserExecutableWith(defaultBrowserSearchEnv(), headed)

	browserExeCacheMu.Lock()
	if len(browserExeCache) >= 16 {
		clear(browserExeCache)
	}
	browserExeCache[key] = browserExeCacheEntry{path: p, err: err, cachedAt: time.Now()}
	browserExeCacheMu.Unlock()
	return p, err
}

var darwinDailyBrowserBundles = []string{
	"google chrome.app",
	"microsoft edge.app",
	"brave browser.app",
	"arc.app",
	"dia.app",
	"vivaldi.app",
}

// IsDarwinDailyBrowserBundle reports whether p points into a daily-driver macOS
// Chromium .app bundle (Google Chrome, Microsoft Edge, Brave Browser, Arc, Dia,
// or Vivaldi) whose LaunchServices singleton could be hijacked by headless automation.
func IsDarwinDailyBrowserBundle(p string) bool {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(filepath.ToSlash(filepath.Clean(trimmed)))
	for _, bundle := range darwinDailyBrowserBundles {
		if strings.Contains(lower, "/"+bundle+"/") || strings.HasSuffix(lower, "/"+bundle) || lower == bundle {
			return true
		}
	}
	return false
}

func findBrowserExecutableWith(env browserSearchEnv, headed bool) (string, error) {
	for _, envKey := range []string{"PEBBLE_BROWSER_EXECUTABLE_PATH", "CHROME_PATH", "AGENT_BROWSER_EXECUTABLE_PATH"} {
		if p := strings.TrimSpace(env.getenv(envKey)); p != "" {
			isSharedEnv := envKey == "AGENT_BROWSER_EXECUTABLE_PATH" || envKey == "CHROME_PATH"
			if isSharedEnv {
				if env.goos == "darwin" && !headed && IsDarwinDailyBrowserBundle(p) {
					continue
				}
				if headed && isHeadlessShellExecutable(p) {
					continue
				}
			}
			if isExecutableFile(env, p) {
				return p, nil
			}
		}
	}

	switch env.goos {
	case "darwin":
		if !headed {
			return findDarwinHeadlessExecutable(env)
		}
		return findDarwinHeadedExecutable(env)
	case "windows":
		if !headed {
			if p, err := env.lookPath("chrome-headless-shell.exe"); err == nil && isExecutableFile(env, p) {
				return p, nil
			}
			if p := findPebbleCachedHeadlessShell(env, "chrome-headless-shell.exe", []string{"chrome-headless-shell-win64", "chrome-headless-shell-win32"}); p != "" {
				return p, nil
			}
		}
		var candidates []string
		pf, pf86, local := env.getenv("PROGRAMFILES"), env.getenv("PROGRAMFILES(X86)"), env.getenv("LOCALAPPDATA")
		for _, base := range []string{pf, pf86, local} {
			if base == "" {
				continue
			}
			candidates = append(candidates,
				filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"),
				filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(base, "BraveSoftware", "Brave-Browser", "Application", "brave.exe"),
				filepath.Join(base, "Chromium", "Application", "chrome.exe"),
			)
		}
		for _, p := range candidates {
			if isExecutableFile(env, p) {
				return p, nil
			}
		}
	default:
		if !headed {
			if p, err := env.lookPath("chrome-headless-shell"); err == nil && isExecutableFile(env, p) {
				return p, nil
			}
			if p := findPebbleCachedHeadlessShell(env, "chrome-headless-shell", linuxHeadlessArchOrder(env.goarch)); p != "" {
				return p, nil
			}
		}
		for _, bin := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "brave-browser", "microsoft-edge"} {
			if p, err := env.lookPath(bin); err == nil && isExecutableFile(env, p) {
				return p, nil
			}
		}
	}

	return "", errors.New("no Chromium-based browser found (install Chrome/Chromium/Edge or set PEBBLE_BROWSER_EXECUTABLE_PATH)")
}

func findDarwinHeadedExecutable(env browserSearchEnv) (string, error) {
	home, _ := env.userHomeDir()
	candidates := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
		"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		"/Applications/Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary",
	}
	if home != "" {
		candidates = append(candidates,
			filepath.Join(home, "Applications", "Google Chrome.app", "Contents", "MacOS", "Google Chrome"),
			filepath.Join(home, "Applications", "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing"),
			filepath.Join(home, "Applications", "Chromium.app", "Contents", "MacOS", "Chromium"),
			filepath.Join(home, "Applications", "Google Chrome Canary.app", "Contents", "MacOS", "Google Chrome Canary"),
		)
	}
	for _, p := range candidates {
		if isExecutableFile(env, p) {
			return p, nil
		}
	}
	return "", errors.New("no Chromium-based browser found (install Chrome/Chromium/Edge or set PEBBLE_BROWSER_EXECUTABLE_PATH)")
}

func findDarwinHeadlessExecutable(env browserSearchEnv) (string, error) {
	// 1. Prefer chrome-headless-shell (non-.app binary; never registers com.google.Chrome).
	if p := findDarwinHeadlessShell(env); p != "" {
		return p, nil
	}

	// 2. Prefer Google Chrome for Testing.app (distinct bundle ID com.google.chrome.for.testing).
	if p := findDarwinChromeForTesting(env); p != "" {
		return p, nil
	}

	// 3. Fall back to distinct-bundle-ID Chromium browsers (never com.google.Chrome).
	home, _ := env.userHomeDir()
	distinctApps := []string{
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
		"/Applications/Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary",
		"/Applications/Google Chrome Beta.app/Contents/MacOS/Google Chrome Beta",
		"/Applications/Google Chrome Dev.app/Contents/MacOS/Google Chrome Dev",
	}
	if home != "" {
		distinctApps = append(distinctApps,
			filepath.Join(home, "Applications", "Chromium.app", "Contents", "MacOS", "Chromium"),
			filepath.Join(home, "Applications", "Google Chrome Canary.app", "Contents", "MacOS", "Google Chrome Canary"),
			filepath.Join(home, "Applications", "Google Chrome Beta.app", "Contents", "MacOS", "Google Chrome Beta"),
			filepath.Join(home, "Applications", "Google Chrome Dev.app", "Contents", "MacOS", "Google Chrome Dev"),
		)
	}
	for _, p := range distinctApps {
		if isExecutableFile(env, p) {
			return p, nil
		}
	}

	// 4. Never silently launch system Google Chrome.app in headless mode on macOS:
	// doing so registers com.google.Chrome with LaunchServices and hijacks Dock/Spotlight
	// launches when normal Chrome is not running.
	if isExecutableFile(env, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome") {
		return "", errors.New("cannot launch system Google Chrome.app in headless mode on macOS because it can hijack the com.google.Chrome LaunchServices singleton; retry with '--headed' or '--auto-connect', or ask the user via send_card before running 'pebble browser install' to install chrome-headless-shell (or install Chromium via 'brew install --cask chromium' / set PEBBLE_BROWSER_EXECUTABLE_PATH)")
	}
	return "", errors.New("no headless-safe Chromium browser found on macOS; retry with '--headed' or '--auto-connect', or ask the user via send_card before running 'pebble browser install' to install chrome-headless-shell (or install Chromium via 'brew install --cask chromium' / set PEBBLE_BROWSER_EXECUTABLE_PATH)")
}

func findDarwinHeadlessShell(env browserSearchEnv) string {
	if p, err := env.lookPath("chrome-headless-shell"); err == nil && isExecutableFile(env, p) {
		return p
	}

	var direct []string
	direct = append(direct,
		"/opt/homebrew/bin/chrome-headless-shell",
		"/usr/local/bin/chrome-headless-shell",
	)
	if selfExe, err := env.executablePath(); err == nil && selfExe != "" {
		exeDir := filepath.Dir(selfExe)
		direct = append(direct,
			filepath.Join(exeDir, "chrome-headless-shell"),
			filepath.Join(exeDir, "..", "Resources", "bin", "chrome-headless-shell"),
		)
	}
	for _, p := range direct {
		if isExecutableFile(env, p) {
			return p
		}
	}

	home, _ := env.userHomeDir()
	archSubdirs := darwinArchOrder(env.goarch, "chrome-headless-shell-mac-arm64", "chrome-headless-shell-mac-x64", "chrome-headless-shell-mac")

	// Check Pebble caches.
	if p := findPebbleCachedHeadlessShell(env, "chrome-headless-shell", archSubdirs); p != "" {
		return p
	}

	// Check Playwright caches (chromium_headless_shell-*).
	for _, root := range playwrightCacheRoots(env, home) {
		if p := findNewestPlaywrightHeadlessShell(env, root, archSubdirs); p != "" {
			return p
		}
	}

	// Check Puppeteer caches (chrome-headless-shell/mac_arm-* or mac-*).
	if home != "" {
		for _, root := range []string{
			filepath.Join(home, ".cache", "puppeteer", "chrome-headless-shell"),
			filepath.Join(home, "Library", "Caches", "puppeteer", "chrome-headless-shell"),
		} {
			if p := findNewestHeadlessShellInDir(env, root, archSubdirs); p != "" {
				return p
			}
		}
	}

	// Check T3 / agent-browser tool caches (e.g. ~/.t3/tools/chrome-headless-shell/mac-arm64/<ver>/chrome-headless-shell).
	if home != "" {
		t3Root := filepath.Join(home, ".t3", "tools", "chrome-headless-shell")
		for _, archDir := range darwinArchOrder(env.goarch, "mac-arm64", "mac-x64", "mac") {
			if p := findNewestHeadlessShellInDir(env, filepath.Join(t3Root, archDir), archSubdirs); p != "" {
				return p
			}
		}
		if p := findNewestHeadlessShellInDir(env, filepath.Join(home, ".agent-browser", "browsers"), archSubdirs); p != "" {
			return p
		}
	}

	return ""
}

func findDarwinChromeForTesting(env browserSearchEnv) string {
	home, _ := env.userHomeDir()
	direct := []string{
		"/Applications/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing",
	}
	if home != "" {
		direct = append(direct, filepath.Join(home, "Applications", "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing"))
	}
	for _, p := range direct {
		if isExecutableFile(env, p) {
			return p
		}
	}

	archSubdirs := darwinArchOrder(env.goarch, "chrome-mac-arm64", "chrome-mac-x64", "chrome-mac")

	// Check Playwright caches (chromium-*).
	for _, root := range playwrightCacheRoots(env, home) {
		entries, err := env.readDir(root)
		if err != nil {
			continue
		}
		var dirs []string
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(e.Name(), "chromium-") {
				dirs = append(dirs, e.Name())
			}
		}
		sortVersionsDesc(dirs)
		for _, d := range dirs {
			base := filepath.Join(root, d)
			for _, sub := range archSubdirs {
				for _, rel := range []string{
					filepath.Join(sub, "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing"),
					filepath.Join(sub, "Chromium.app", "Contents", "MacOS", "Chromium"),
				} {
					p := filepath.Join(base, rel)
					if isExecutableFile(env, p) {
						return p
					}
				}
			}
		}
	}

	// Check Puppeteer caches (~/.cache/puppeteer/chrome/mac_arm-* or mac-*).
	if home != "" {
		for _, root := range []string{
			filepath.Join(home, ".cache", "puppeteer", "chrome"),
			filepath.Join(home, "Library", "Caches", "puppeteer", "chrome"),
		} {
			entries, err := env.readDir(root)
			if err != nil {
				continue
			}
			var dirs []string
			for _, e := range entries {
				if e.IsDir() {
					dirs = append(dirs, e.Name())
				}
			}
			sortDarwinArchVersionsDesc(env.goarch, dirs)
			for _, d := range dirs {
				base := filepath.Join(root, d)
				for _, sub := range archSubdirs {
					p := filepath.Join(base, sub, "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing")
					if isExecutableFile(env, p) {
						return p
					}
				}
			}
		}
	}

	return ""
}

func playwrightCacheRoots(env browserSearchEnv, home string) []string {
	var roots []string
	if custom := strings.TrimSpace(env.getenv("PLAYWRIGHT_BROWSERS_PATH")); custom != "" && custom != "0" {
		roots = append(roots, custom)
	}
	if home != "" {
		roots = append(roots,
			filepath.Join(home, "Library", "Caches", "ms-playwright"),
			filepath.Join(home, ".cache", "ms-playwright"),
		)
	}
	return roots
}

func findNewestPlaywrightHeadlessShell(env browserSearchEnv, root string, archSubdirs []string) string {
	entries, err := env.readDir(root)
	if err != nil {
		return ""
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "chromium_headless_shell-") {
			dirs = append(dirs, e.Name())
		}
	}
	sortVersionsDesc(dirs)
	for _, d := range dirs {
		base := filepath.Join(root, d)
		for _, sub := range archSubdirs {
			if p := filepath.Join(base, sub, "chrome-headless-shell"); isExecutableFile(env, p) {
				return p
			}
		}
		for _, legacy := range []string{
			filepath.Join(base, "chrome-mac", "headless_shell"),
			filepath.Join(base, "chrome-headless-shell"),
		} {
			if isExecutableFile(env, legacy) {
				return legacy
			}
		}
	}
	return ""
}

func findNewestHeadlessShellInDir(env browserSearchEnv, root string, archSubdirs []string) string {
	return findNewestHeadlessShellBinaryInDir(env, root, "chrome-headless-shell", archSubdirs)
}

func findNewestHeadlessShellBinaryInDir(env browserSearchEnv, root, binName string, archSubdirs []string) string {
	if direct := filepath.Join(root, binName); isExecutableFile(env, direct) {
		return direct
	}
	for _, sub := range archSubdirs {
		if direct := filepath.Join(root, sub, binName); isExecutableFile(env, direct) {
			return direct
		}
	}
	entries, err := env.readDir(root)
	if err != nil {
		return ""
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	sortDarwinArchVersionsDesc(env.goarch, dirs)
	for _, d := range dirs {
		base := filepath.Join(root, d)
		if direct := filepath.Join(base, binName); isExecutableFile(env, direct) {
			return direct
		}
		for _, sub := range archSubdirs {
			if p := filepath.Join(base, sub, binName); isExecutableFile(env, p) {
				return p
			}
		}
	}
	return ""
}

func pebbleHeadlessShellCacheDirs(env browserSearchEnv) []string {
	var dirs []string
	add := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" {
			return
		}
		clean := filepath.Clean(d)
		for _, existing := range dirs {
			if existing == clean {
				return
			}
		}
		dirs = append(dirs, clean)
	}
	if env.userCacheDir != nil {
		if cacheDir, err := env.userCacheDir(); err == nil && strings.TrimSpace(cacheDir) != "" {
			add(filepath.Join(cacheDir, "pebble", "chrome-headless-shell"))
		}
	}
	switch env.goos {
	case "darwin":
		if env.userHomeDir != nil {
			if home, err := env.userHomeDir(); err == nil && home != "" {
				add(filepath.Join(home, "Library", "Caches", "pebble", "chrome-headless-shell"))
				add(filepath.Join(home, ".cache", "pebble", "chrome-headless-shell"))
			}
		}
	case "windows":
		if local := strings.TrimSpace(env.getenv("LOCALAPPDATA")); local != "" {
			add(filepath.Join(local, "pebble", "chrome-headless-shell"))
		}
	default:
		if xdg := strings.TrimSpace(env.getenv("XDG_CACHE_HOME")); xdg != "" {
			add(filepath.Join(xdg, "pebble", "chrome-headless-shell"))
		}
		if env.userHomeDir != nil {
			if home, err := env.userHomeDir(); err == nil && home != "" {
				add(filepath.Join(home, ".cache", "pebble", "chrome-headless-shell"))
			}
		}
	}
	return dirs
}

func findPebbleCachedHeadlessShell(env browserSearchEnv, binName string, archSubdirs []string) string {
	for _, base := range pebbleHeadlessShellCacheDirs(env) {
		if p := findNewestHeadlessShellBinaryInDir(env, base, binName, archSubdirs); p != "" {
			return p
		}
	}
	return ""
}

func linuxHeadlessArchOrder(goarch string) []string {
	if goarch == "arm64" {
		return []string{"chrome-headless-shell-linux-arm64", "chrome-headless-shell-linux64"}
	}
	return []string{"chrome-headless-shell-linux64", "chrome-headless-shell-linux-arm64"}
}

func darwinArchOrder(goarch, arm64Name, x64Name, genericName string) []string {
	if goarch == "amd64" {
		return []string{x64Name, genericName, arm64Name}
	}
	return []string{arm64Name, genericName, x64Name}
}

func isExecutableFile(env browserSearchEnv, path string) bool {
	info, err := env.stat(path)
	if err != nil || info == nil || info.IsDir() {
		return false
	}
	if env.goos != "windows" && info.Mode()&0o111 == 0 {
		return false
	}
	return true
}

func isHeadlessShellExecutable(exe string) bool {
	base := strings.ToLower(filepath.Base(exe))
	return base == "chrome-headless-shell" || base == "chrome-headless-shell.exe" || base == "headless_shell" || base == "headless_shell.exe"
}

func sortVersionsDesc(names []string) {
	sort.Slice(names, func(i, j int) bool {
		return compareVersionStrings(names[i], names[j]) > 0
	})
}

func sortDarwinArchVersionsDesc(goarch string, names []string) {
	sort.Slice(names, func(i, j int) bool {
		pi, pj := darwinArchPriority(goarch, names[i]), darwinArchPriority(goarch, names[j])
		if pi != pj {
			return pi > pj
		}
		return compareVersionStrings(names[i], names[j]) > 0
	})
}

func darwinArchPriority(goarch, name string) int {
	lower := strings.ToLower(name)
	isArm := strings.Contains(lower, "arm64") || strings.Contains(lower, "mac_arm")
	isX64 := strings.Contains(lower, "x64") || strings.Contains(lower, "x86_64")
	if goarch == "amd64" {
		if isX64 {
			return 2
		}
		if !isArm {
			return 1
		}
		return 0
	}
	if isArm {
		return 2
	}
	if !isX64 {
		return 1
	}
	return 0
}

// compareVersionStrings compares strings containing version numbers naturally
// (e.g. "chromium_headless_shell-1208" > "chromium_headless_shell-999",
// "158.0.8127.88" > "158.0.8127.9").
func compareVersionStrings(a, b string) int {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		da, db := isASCIIDigit(a[ia]), isASCIIDigit(b[ib])
		if da && db {
			ja := ia
			for ja < len(a) && isASCIIDigit(a[ja]) {
				ja++
			}
			jb := ib
			for jb < len(b) && isASCIIDigit(b[jb]) {
				jb++
			}
			na, _ := strconv.ParseUint(a[ia:ja], 10, 64)
			nb, _ := strconv.ParseUint(b[ib:jb], 10, 64)
			if na != nb {
				if na > nb {
					return 1
				}
				return -1
			}
			ia, ib = ja, jb
			continue
		}
		if a[ia] != b[ib] {
			if a[ia] > b[ib] {
				return 1
			}
			return -1
		}
		ia++
		ib++
	}
	if len(a) != len(b) {
		if len(a) > len(b) {
			return 1
		}
		return -1
	}
	return 0
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func buildBrowserLaunchArgs(exe string, port int, profileDir string, headed bool, goos string, isRoot bool) []string {
	args := []string{
		fmt.Sprintf("--remote-debugging-port=%d", port),
		"--remote-debugging-address=" + loopbackIP,
		"--user-data-dir=" + profileDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-networking",
		"--disable-sync",
		"--disable-translate",
		"--metrics-recording-only",
		"--mute-audio",
		"--window-size=1440,900",
	}
	if !headed {
		if !isHeadlessShellExecutable(exe) {
			args = append(args, "--headless=new")
		}
		args = append(args, "--disable-gpu")
	}
	if goos == "linux" && isRoot {
		args = append(args, "--no-sandbox")
	}
	args = append(args, "about:blank")
	return args
}

func loopbackHTTPBases(port int) []string {
	return []string{
		loopbackHTTPBase(port),
		"http://[::1]:" + strconv.Itoa(port),
	}
}

func parseHTTPBasePort(httpBase string) int {
	u, err := url.Parse(strings.TrimSpace(httpBase))
	if err != nil || u.Host == "" {
		return 0
	}
	_, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return 0
	}
	return port
}

const devToolsListeningPrefix = "DevTools listening on "

func parseDevToolsListeningHTTPBase(line string) (string, bool) {
	idx := strings.Index(line, devToolsListeningPrefix)
	if idx < 0 {
		return "", false
	}
	rest := strings.TrimSpace(line[idx+len(devToolsListeningPrefix):])
	if rest == "" {
		return "", false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", false
	}
	rawWS := fields[0]
	u, err := url.Parse(rawWS)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "ws" && scheme != "wss") || u.Host == "" {
		return "", false
	}
	base := cdpHTTPBase(rawWS)
	if parseHTTPBasePort(base) <= 0 {
		return "", false
	}
	return base, true
}

func DiscoverRunningCDP(ctx context.Context) (string, error) {
	home, _ := os.UserHomeDir()
	var portFiles []string
	if home != "" {
		switch runtime.GOOS {
		case "darwin":
			portFiles = []string{filepath.Join(home, "Library", "Application Support", "Google", "Chrome", "DevToolsActivePort"), filepath.Join(home, "Library", "Application Support", "Chromium", "DevToolsActivePort"), filepath.Join(home, "Library", "Application Support", "BraveSoftware", "Brave-Browser", "DevToolsActivePort"), filepath.Join(home, "Library", "Application Support", "Microsoft Edge", "DevToolsActivePort")}
		case "windows":
			if local := os.Getenv("LOCALAPPDATA"); local != "" {
				portFiles = []string{filepath.Join(local, "Google", "Chrome", "User Data", "DevToolsActivePort"), filepath.Join(local, "Microsoft", "Edge", "User Data", "DevToolsActivePort"), filepath.Join(local, "BraveSoftware", "Brave-Browser", "User Data", "DevToolsActivePort")}
			}
		default:
			portFiles = []string{filepath.Join(home, ".config", "google-chrome", "DevToolsActivePort"), filepath.Join(home, ".config", "chromium", "DevToolsActivePort"), filepath.Join(home, ".config", "BraveSoftware", "Brave-Browser", "DevToolsActivePort")}
		}
	}
	for _, pf := range portFiles {
		raw, err := os.ReadFile(pf)
		if err != nil {
			continue
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) == 0 {
			continue
		}
		if port, err := strconv.Atoi(strings.TrimSpace(lines[0])); err == nil && port > 0 {
			for _, base := range loopbackHTTPBases(port) {
				if _, err := FetchCDPVersion(ctx, base); err == nil {
					return base, nil
				}
			}
		}
	}
	for _, port := range []int{9222, 9229} {
		for _, base := range loopbackHTTPBases(port) {
			if _, err := FetchCDPVersion(ctx, base); err == nil {
				return base, nil
			}
		}
	}
	return "", errors.New("no running Chromium CDP endpoint found (start Chrome with --remote-debugging-port=9222, or omit --auto-connect to launch a managed --headed browser and use request_secret/request_takeover if login is needed)")
}

const (
	defaultCDPReadyTimeout = 30 * time.Second
	browserStderrTailBytes = 8 * 1024
)

var cdpReadyTimeout = defaultCDPReadyTimeout

type boundedStderrBuffer struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

func (b *boundedStderrBuffer) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 {
		return len(p), nil
	}
	if len(p) >= b.limit {
		b.buf = append(b.buf[:0], p[len(p)-b.limit:]...)
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.limit {
		drop := len(b.buf) - b.limit
		copy(b.buf, b.buf[drop:])
		b.buf = b.buf[:b.limit]
	}
	return len(p), nil
}

func (b *boundedStderrBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.buf))
}

func formatBrowserLaunchError(base, stderrTail string) string {
	if stderrTail == "" {
		return base
	}
	return fmt.Sprintf("%s (stderr: %s)", base, stderrTail)
}

type cdpStderrCapture struct {
	tail     boundedStderrBuffer
	mu       sync.Mutex
	stopped  bool
	lineBuf  []byte
	httpBase string
	readyCh  chan struct{}
}

func newCDPStderrCapture(limit int) *cdpStderrCapture {
	return &cdpStderrCapture{
		tail:    boundedStderrBuffer{limit: limit},
		readyCh: make(chan struct{}, 1),
	}
}

func (c *cdpStderrCapture) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return len(p), nil
	}
	wantScan := c.httpBase == ""
	c.mu.Unlock()

	_, _ = c.tail.Write(p)
	if !wantScan {
		return len(p), nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped || c.httpBase != "" {
		return len(p), nil
	}
	const maxLineBytes = 4096
	for _, b := range p {
		if b == '\n' || b == '\r' {
			if len(c.lineBuf) > 0 {
				if base, ok := parseDevToolsListeningHTTPBase(string(c.lineBuf)); ok {
					c.httpBase = base
					c.lineBuf = nil
					select {
					case c.readyCh <- struct{}{}:
					default:
					}
					return len(p), nil
				}
				c.lineBuf = c.lineBuf[:0]
			}
			continue
		}
		if len(c.lineBuf) < maxLineBytes {
			c.lineBuf = append(c.lineBuf, b)
		}
	}
	return len(p), nil
}

func (c *cdpStderrCapture) DiscoveredHTTPBase() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.httpBase
}

func (c *cdpStderrCapture) String() string {
	return c.tail.String()
}

func (c *cdpStderrCapture) Stop() {
	c.mu.Lock()
	c.stopped = true
	c.lineBuf = nil
	c.mu.Unlock()
}

type activePortSnapshot struct {
	path    string
	existed bool
	modTime time.Time
	content string
}

func snapshotDevToolsActivePort(profileDir string) activePortSnapshot {
	if strings.TrimSpace(profileDir) == "" {
		return activePortSnapshot{}
	}
	p := filepath.Join(profileDir, "DevToolsActivePort")
	info, err := os.Stat(p)
	if err != nil {
		return activePortSnapshot{path: p}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return activePortSnapshot{path: p, existed: true, modTime: info.ModTime()}
	}
	return activePortSnapshot{path: p, existed: true, modTime: info.ModTime(), content: string(raw)}
}

func (s activePortSnapshot) readFreshPort() int {
	if s.path == "" {
		return 0
	}
	info, err := os.Stat(s.path)
	if err != nil {
		return 0
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return 0
	}
	content := string(raw)
	if s.existed && content == s.content && info.ModTime().Equal(s.modTime) {
		return 0
	}
	lines := strings.Split(strings.TrimSpace(content), "\n")
	if len(lines) == 0 {
		return 0
	}
	port, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil || port <= 0 || port > 65535 {
		return 0
	}
	return port
}

func startProcessAndWaitCDP(ctx context.Context, exe string, args []string, httpBase string, readyTimeout time.Duration, fetchVersion func(context.Context, string) (*VersionInfo, error)) (int, *VersionInfo, error) {
	pid, _, ver, err := startProcessAndWaitCDPWithDiscovery(ctx, exe, args, httpBase, "", readyTimeout, fetchVersion)
	return pid, ver, err
}

func startProcessAndWaitCDPWithDiscovery(ctx context.Context, exe string, args []string, httpBase string, profileDir string, readyTimeout time.Duration, fetchVersion func(context.Context, string) (*VersionInfo, error)) (int, string, *VersionInfo, error) {
	activePortSnap := snapshotDevToolsActivePort(profileDir)
	cmd := exec.Command(exe, args...)
	setDetachedProcAttr(cmd)
	stderrCap := newCDPStderrCapture(browserStderrTailBytes)
	defer stderrCap.Stop()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, stderrCap
	cmd.WaitDelay = 500 * time.Millisecond
	if err := cmd.Start(); err != nil {
		return 0, "", nil, fmt.Errorf("launch browser %s: %w", filepath.Base(exe), err)
	}
	pid := cmd.Process.Pid
	exitCh := make(chan error, 1)
	go func() {
		exitCh <- cmd.Wait()
	}()
	if readyTimeout <= 0 {
		readyTimeout = defaultCDPReadyTimeout
	}
	deadline := time.Now().Add(readyTimeout)
	timer := time.NewTimer(100 * time.Millisecond)
	defer timer.Stop()

	probeCandidates := func() []string {
		var bases []string
		add := func(b string) {
			b = strings.TrimSpace(b)
			if b == "" {
				return
			}
			for _, existing := range bases {
				if existing == b {
					return
				}
			}
			bases = append(bases, b)
		}
		if discovered := stderrCap.DiscoveredHTTPBase(); discovered != "" {
			add(discovered)
		}
		if strings.TrimSpace(httpBase) != "" {
			add(httpBase)
		}
		if len(bases) == 0 {
			if activePort := activePortSnap.readFreshPort(); activePort > 0 {
				for _, b := range loopbackHTTPBases(activePort) {
					add(b)
				}
			}
		}
		return bases
	}

	for {
		if ctx.Err() != nil {
			terminateProcess(pid)
			return 0, "", nil, errors.New(formatBrowserLaunchError(fmt.Sprintf("browser launch canceled before CDP endpoint became ready: %v", ctx.Err()), stderrCap.String()))
		}
		for _, candidate := range probeCandidates() {
			if v, err := fetchVersion(ctx, candidate); err == nil && v != nil && v.WebSocketDebuggerURL != "" {
				return pid, candidate, v, nil
			}
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			terminateProcess(pid)
			return 0, "", nil, errors.New(formatBrowserLaunchError("browser launched but CDP endpoint did not become ready in time", stderrCap.String()))
		}
		waitDur := 100 * time.Millisecond
		if remaining < waitDur {
			waitDur = remaining
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(waitDur)
		select {
		case waitErr := <-exitCh:
			if waitErr == nil {
				return 0, "", nil, errors.New(formatBrowserLaunchError("browser exited with status 0 before CDP endpoint became ready", stderrCap.String()))
			}
			return 0, "", nil, errors.New(formatBrowserLaunchError(fmt.Sprintf("browser exited before CDP endpoint became ready: %v", waitErr), stderrCap.String()))
		case <-ctx.Done():
			terminateProcess(pid)
			return 0, "", nil, errors.New(formatBrowserLaunchError(fmt.Sprintf("browser launch canceled before CDP endpoint became ready: %v", ctx.Err()), stderrCap.String()))
		case <-stderrCap.readyCh:
		case <-timer.C:
		}
	}
}

func launchManagedBrowser(ctx context.Context, opts Options) (*SessionState, error) {
	exe, err := FindBrowserExecutableForMode(opts.Headed)
	if err != nil {
		return nil, err
	}
	profileDir, tempProfile := strings.TrimSpace(opts.Profile), false
	if profileDir == "" {
		dir, err := os.MkdirTemp("", "pebble-browser-profile-*")
		if err != nil {
			return nil, fmt.Errorf("create temp browser profile: %w", err)
		}
		profileDir, tempProfile = dir, true
	} else {
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			return nil, fmt.Errorf("create browser profile dir: %w", err)
		}
	}
	cleanupProfile := tempProfile
	defer func() {
		if cleanupProfile {
			_ = os.RemoveAll(profileDir)
		}
	}()
	// Pass port 0 so Chromium atomically binds an ephemeral loopback port without a TOCTOU race.
	args := buildBrowserLaunchArgs(exe, 0, profileDir, opts.Headed, runtime.GOOS, os.Geteuid() == 0)
	pid, httpBase, ver, err := startProcessAndWaitCDPWithDiscovery(ctx, exe, args, "", profileDir, cdpReadyTimeout, FetchCDPVersion)
	if err != nil {
		return nil, err
	}
	port := parseHTTPBasePort(httpBase)
	if port <= 0 {
		port = parseHTTPBasePort(cdpHTTPBase(ver.WebSocketDebuggerURL))
	}
	cleanupProfile = false
	return &SessionState{Session: opts.Session, PID: pid, Owned: true, HTTPBase: httpBase, WSURL: ver.WebSocketDebuggerURL, DebugPort: port, UserDataDir: profileDir, TempProfile: tempProfile, Headed: opts.Headed, UpdatedAt: time.Now().UnixMilli()}, nil
}

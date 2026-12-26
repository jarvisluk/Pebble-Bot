package desktophost

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"cmp"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"github.com/jarvisluk/pebble-kit/paths"
	"time"
)

func DataDir() (string, error) {
	if custom := config.LookupEnv("PEBBLE_DATA_DIR", "BOT_HUB_DATA_DIR"); custom != "" {
		return custom, os.MkdirAll(custom, 0o700)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := resolveDefaultDataDir(base)
	return dir, os.MkdirAll(dir, 0o700)
}
func hasInitializedDataDir(dir string) bool {
	for _, rel := range []string{"desktop.json", filepath.Join("config", "bots.json"), filepath.Join("state", "hub.db")} {
		if info, err := os.Stat(filepath.Join(dir, rel)); err == nil && !info.IsDir() && info.Size() > 0 {
			return true
		}
	}
	return false
}
func resolveDefaultDataDir(base string) string {
	pebbleDir := filepath.Join(base, paths.AppPebble)
	legacyDir := filepath.Join(base, "bot-hub")
	// Score existing candidates by canonical authority (active hub.db/eventlog.db,
	// config/bots.json, mesh-identity.json) so a stub Pebble/ directory (e.g. a
	// 0-byte hub.db or small desktop.json) never hijacks an active legacy bot-hub/
	// installation during upgrades.
	if res := paths.ResolveCanonicalPebbleDirFromCandidates([]string{pebbleDir, legacyDir}); res.Score > 0 && res.CanonicalDir != "" {
		return res.CanonicalDir
	}
	if hasInitializedDataDir(pebbleDir) {
		return pebbleDir
	}
	if hasInitializedDataDir(legacyDir) {
		return legacyDir
	}
	if info, err := os.Stat(pebbleDir); err == nil && info.IsDir() {
		return pebbleDir
	}
	if info, err := os.Stat(legacyDir); err == nil && info.IsDir() {
		return legacyDir
	}
	return pebbleDir
}
func EnsureConfig(dir string) error {
	if _, err := os.Stat(filepath.Join(dir, "config", "bots.json")); err == nil {
		return nil
	}
	_, _, err := config.EnsureStarterConfig(dir, harness.PreferredInstalledHarness())
	return err
}
func ShellEnv() {
	if runtime.GOOS == "windows" {
		return
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		for _, cand := range []string{"/bin/zsh", "/bin/bash", "/bin/sh"} {
			if _, err := os.Stat(cand); err == nil {
				shell = cand
				break
			}
		}
	}
	if shell != "" {
		// Use a non-interactive login shell (-lc) instead of interactive (-ilc) so
		// cold start avoids 400ms+ of interactive prompt/plugin init (.zshrc) while
		// still loading login PATH and proxy exports (.zprofile / /etc/paths).
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		out, err := exec.CommandContext(ctx, shell, "-lc", "printf '\\n__ENV__\\n'; env").Output()
		cancel()
		if i := strings.LastIndex(string(out), "__ENV__\n"); err == nil && i >= 0 {
			for _, kv := range strings.Split(string(out[i+len("__ENV__\n"):]), "\n") {
				k, v, ok := strings.Cut(kv, "=")
				zzIf(ok && v != "" && (k == "PATH" || strings.HasSuffix(strings.ToLower(k), "_proxy")), func() { os.Setenv(k, v) })
			}
		}
	}
	extraBins := []string{"/opt/homebrew/bin", "/usr/local/bin"}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		extraBins = append(extraBins, filepath.Join(home, ".opencode", "bin"), filepath.Join(home, ".local", "bin"), filepath.Join(home, ".npm-global", "bin"), filepath.Join(home, ".qoder", "bin"), filepath.Join(home, ".grok", "bin"))
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		zzIf(filepath.Base(exeDir) == "bin" && strings.HasSuffix(filepath.Clean(exeDir), filepath.Join("Resources", "bin")), func() { extraBins = append(extraBins, exeDir) })
		resBin := filepath.Clean(filepath.Join(exeDir, "..", "Resources", "bin"))
		if info, err := os.Stat(resBin); err == nil && info.IsDir() {
			extraBins = append(extraBins, resBin)
		}
	}
	pathVal := os.Getenv("PATH")
	for _, dir := range extraBins {
		pathVal = AppendPathIfMissing(pathVal, dir)
	}
	os.Setenv("PATH", pathVal)
	// Intentionally do NOT auto-set AGENT_BROWSER_EXECUTABLE_PATH: pointing it at
	// chrome-headless-shell breaks --headed mode, while pointing it at system
	// Google Chrome.app hijacks com.google.Chrome in macOS LaunchServices.
	if strings.TrimSpace(os.Getenv("AGENT_BROWSER_IDLE_TIMEOUT_MS")) == "" {
		os.Setenv("AGENT_BROWSER_IDLE_TIMEOUT_MS", "900000")
	}
}
func AppendPathIfMissing(pathEnv, dir string) string {
	if dir = strings.TrimSpace(dir); dir == "" {
		return pathEnv
	}
	cleanDir := filepath.Clean(dir)
	var parts []string
	found := false
	for _, seg := range strings.Split(pathEnv, string(os.PathListSeparator)) {
		if seg == "" {
			continue
		}
		zzIf(filepath.Clean(seg) == cleanDir, func() { found = true })
		parts = append(parts, seg)
	}
	zzIf(!found, func() { parts = append(parts, cleanDir) })
	return strings.Join(parts, string(os.PathListSeparator))
}

var macChromiumApps = map[string]string{"com.microsoft.edgemac": "Microsoft Edge.app/Contents/MacOS/Microsoft Edge", "com.google.chrome": "Google Chrome.app/Contents/MacOS/Google Chrome", "com.google.chrome.canary": "Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary", "com.brave.browser": "Brave Browser.app/Contents/MacOS/Brave Browser", "company.thebrowser.browser": "Arc.app/Contents/MacOS/Arc", "company.thebrowser.dia": "Dia.app/Contents/MacOS/Dia", "com.vivaldi.vivaldi": "Vivaldi.app/Contents/MacOS/Vivaldi", "org.chromium.chromium": "Chromium.app/Contents/MacOS/Chromium"}
var macChromiumFallbackBundles = []string{"com.microsoft.edgemac", "com.google.chrome", "com.brave.browser"}

func DetectDefaultChromiumExecutable() string {
	home, _ := os.UserHomeDir()
	var plistJSON []byte
	if home != "" {
		plistPath := filepath.Join(home, "Library", "Preferences", "com.apple.LaunchServices", "com.apple.launchservices.secure.plist")
		if _, err := os.Stat(plistPath); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if out, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", plistPath).Output(); err == nil {
				plistJSON = out
			}
		}
	}
	return ChromiumExecutableFromHandlers(plistJSON, home, func(p string) bool {
		info, err := os.Stat(p)
		return err == nil && !info.IsDir()
	})
}
func ChromiumExecutableFromHandlers(plistJSON []byte, home string, exists func(string) bool) string {
	resolveBundle := func(bundleID string) string {
		rel, ok := macChromiumApps[strings.ToLower(strings.TrimSpace(bundleID))]
		if !ok {
			return ""
		}
		candidates := []string{filepath.Join("/Applications", rel)}
		zzIf(home != "", func() { candidates = append(candidates, filepath.Join(home, "Applications", rel)) })
		for _, c := range candidates {
			if exists(c) {
				return c
			}
		}
		return ""
	}
	if len(plistJSON) > 0 {
		var doc struct {
			LSHandlers []struct {
				RoleAll     string `json:"LSHandlerRoleAll"`
				URLScheme   string `json:"LSHandlerURLScheme"`
				ContentType string `json:"LSHandlerContentType"`
			} `json:"LSHandlers"`
		}
		if json.Unmarshal(plistJSON, &doc) == nil {
			var httpsBundle, browserBundle string
			for _, h := range doc.LSHandlers {
				switch strings.ToLower(strings.TrimSpace(h.URLScheme)) {
				case "https":
					httpsBundle = cmp.Or(httpsBundle, h.RoleAll)
				}
				zzIf(strings.EqualFold(strings.TrimSpace(h.ContentType), "com.apple.default-app.web-browser") && browserBundle == "", func() { browserBundle = h.RoleAll })
			}
			for _, b := range []string{httpsBundle, browserBundle} {
				if p := resolveBundle(b); p != "" {
					return p
				}
			}
		}
	}
	for _, b := range macChromiumFallbackBundles {
		if p := resolveBundle(b); p != "" {
			return p
		}
	}
	return ""
}

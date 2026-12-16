package browser

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func mustTouchFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func newIsolatedDarwinEnv(t *testing.T, home string, envMap map[string]string, existing map[string]bool, lookPathMap map[string]string) browserSearchEnv {
	t.Helper()
	return browserSearchEnv{
		goos:   "darwin",
		goarch: "arm64",
		getenv: func(k string) string {
			if envMap == nil {
				return ""
			}
			return envMap[k]
		},
		lookPath: func(bin string) (string, error) {
			if lookPathMap != nil {
				if p, ok := lookPathMap[bin]; ok {
					return p, nil
				}
			}
			return "", errors.New("not found")
		},
		stat: func(p string) (os.FileInfo, error) {
			if existing != nil {
				if ok, listed := existing[p]; listed {
					if !ok {
						return nil, os.ErrNotExist
					}
					// Use a real temp file stat for virtual paths.
					tmp := mustTouchFile(t, filepath.Join(t.TempDir(), "fake-bin"))
					return os.Stat(tmp)
				}
			}
			// Only allow real filesystem checks inside home or t.TempDir, never host /Applications or /opt.
			if home != "" && strings.HasPrefix(p, home) {
				return os.Stat(p)
			}
			return nil, os.ErrNotExist
		},
		readDir: func(p string) ([]os.DirEntry, error) {
			if home != "" && strings.HasPrefix(p, home) {
				return os.ReadDir(p)
			}
			return nil, os.ErrNotExist
		},
		userHomeDir: func() (string, error) {
			return home, nil
		},
		userCacheDir: func() (string, error) {
			return filepath.Join(home, "Library", "Caches"), nil
		},
		executablePath: func() (string, error) {
			return filepath.Join(home, "Pebble.app", "Contents", "MacOS", "pebble"), nil
		},
	}
}

func TestFindBrowserEnvOverridePrecedence(t *testing.T) {
	home := t.TempDir()
	pebbleExe := mustTouchFile(t, filepath.Join(home, "bin", "pebble-chrome"))
	chromeExe := mustTouchFile(t, filepath.Join(home, "bin", "chrome-path"))
	agentExe := mustTouchFile(t, filepath.Join(home, "bin", "agent-chrome"))

	// PEBBLE_BROWSER_EXECUTABLE_PATH beats CHROME_PATH and AGENT_BROWSER_EXECUTABLE_PATH.
	env := newIsolatedDarwinEnv(t, home, map[string]string{
		"PEBBLE_BROWSER_EXECUTABLE_PATH": pebbleExe,
		"CHROME_PATH":                    chromeExe,
		"AGENT_BROWSER_EXECUTABLE_PATH":  agentExe,
	}, nil, nil)
	got, err := findBrowserExecutableWith(env, false)
	tbFailIf(t, err != nil || got != pebbleExe, "got (%q, %v), want %q", got, err, pebbleExe)

	// Missing PEBBLE_BROWSER_EXECUTABLE_PATH falls through to CHROME_PATH.
	env.getenv = func(k string) string {
		switch k {
		case "PEBBLE_BROWSER_EXECUTABLE_PATH":
			return filepath.Join(home, "does-not-exist")
		case "CHROME_PATH":
			return chromeExe
		case "AGENT_BROWSER_EXECUTABLE_PATH":
			return agentExe
		}
		return ""
	}
	got, err = findBrowserExecutableWith(env, false)
	tbFailIf(t, err != nil || got != chromeExe, "got (%q, %v), want %q", got, err, chromeExe)

	// Directory in CHROME_PATH is ignored and falls through to AGENT_BROWSER_EXECUTABLE_PATH.
	env.getenv = func(k string) string {
		switch k {
		case "CHROME_PATH":
			return home
		case "AGENT_BROWSER_EXECUTABLE_PATH":
			return agentExe
		}
		return ""
	}
	got, err = findBrowserExecutableWith(env, false)
	tbFailIf(t, err != nil || got != agentExe, "got (%q, %v), want %q", got, err, agentExe)
}

func TestDarwinHeadlessPreferenceOrder(t *testing.T) {
	const (
		chromeApp     = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
		canaryApp     = "/Applications/Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary"
		chromiumApp   = "/Applications/Chromium.app/Contents/MacOS/Chromium"
		cftApp        = "/Applications/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"
		headlessShell = "/opt/homebrew/bin/chrome-headless-shell"
	)

	home := t.TempDir()

	// 1. chrome-headless-shell wins over everything else.
	env := newIsolatedDarwinEnv(t, home, nil, map[string]bool{
		chromeApp:     true,
		canaryApp:     true,
		chromiumApp:   true,
		cftApp:        true,
		headlessShell: true,
	}, nil)
	got, err := findBrowserExecutableWith(env, false)
	tbFailIf(t, err != nil || got != headlessShell, "expected chrome-headless-shell, got (%q, %v)", got, err)

	// 2. Without chrome-headless-shell, Chrome for Testing wins over Chromium/Canary/Chrome.
	env = newIsolatedDarwinEnv(t, home, nil, map[string]bool{
		chromeApp:   true,
		canaryApp:   true,
		chromiumApp: true,
		cftApp:      true,
	}, nil)
	got, err = findBrowserExecutableWith(env, false)
	tbFailIf(t, err != nil || got != cftApp, "expected Chrome for Testing, got (%q, %v)", got, err)

	// 3. Without headless-shell or CfT, Chromium wins over Canary/Chrome.
	env = newIsolatedDarwinEnv(t, home, nil, map[string]bool{
		chromeApp:   true,
		canaryApp:   true,
		chromiumApp: true,
	}, nil)
	got, err = findBrowserExecutableWith(env, false)
	tbFailIf(t, err != nil || got != chromiumApp, "expected Chromium, got (%q, %v)", got, err)

	// 4. Without Chromium, Chrome Canary wins over system Chrome.
	env = newIsolatedDarwinEnv(t, home, nil, map[string]bool{
		chromeApp: true,
		canaryApp: true,
	}, nil)
	got, err = findBrowserExecutableWith(env, false)
	tbFailIf(t, err != nil || got != canaryApp, "expected Chrome Canary, got (%q, %v)", got, err)

	// 5. With ONLY system Google Chrome.app, headless mode avoids hijacking com.google.Chrome and returns actionable recovery hints.
	env = newIsolatedDarwinEnv(t, home, nil, map[string]bool{
		chromeApp: true,
	}, nil)
	got, err = findBrowserExecutableWith(env, false)
	tbFailIf(t, err == nil || got != "", "expected error on Chrome.app-only macOS headless, got (%q, %v)", got, err)
	for _, wantSub := range []string{"com.google.Chrome", "--headed", "--auto-connect", "send_card", "pebble browser install", "chrome-headless-shell"} {
		tbFailIf(t, !strings.Contains(err.Error(), wantSub), "expected %q in headless fallback error: %v", wantSub, err)
	}

	// 6. Headed mode on the same Chrome.app-only machine still launches Google Chrome.app.
	got, err = findBrowserExecutableWith(env, true)
	tbFailIf(t, err != nil || got != chromeApp, "expected headed mode to allow Google Chrome.app, got (%q, %v)", got, err)
}

func TestDarwinCacheVersionDiscovery(t *testing.T) {
	t.Run("playwright headless shell picks newest numeric version", func(t *testing.T) {
		home := t.TempDir()
		oldBin := mustTouchFile(t, filepath.Join(home, "Library", "Caches", "ms-playwright", "chromium_headless_shell-999", "chrome-headless-shell-mac-arm64", "chrome-headless-shell"))
		newBin := mustTouchFile(t, filepath.Join(home, "Library", "Caches", "ms-playwright", "chromium_headless_shell-1208", "chrome-headless-shell-mac-arm64", "chrome-headless-shell"))
		_ = oldBin

		env := newIsolatedDarwinEnv(t, home, nil, nil, nil)
		got, err := findBrowserExecutableWith(env, false)
		tbFailIf(t, err != nil || got != newBin, "got (%q, %v), want %q", got, err, newBin)
	})

	t.Run("puppeteer headless shell prefers host arch and newest version", func(t *testing.T) {
		home := t.TempDir()
		_ = mustTouchFile(t, filepath.Join(home, ".cache", "puppeteer", "chrome-headless-shell", "mac_arm-134.0.6998.88", "chrome-headless-shell-mac-arm64", "chrome-headless-shell"))
		want := mustTouchFile(t, filepath.Join(home, ".cache", "puppeteer", "chrome-headless-shell", "mac_arm-134.0.6998.165", "chrome-headless-shell-mac-arm64", "chrome-headless-shell"))
		_ = mustTouchFile(t, filepath.Join(home, ".cache", "puppeteer", "chrome-headless-shell", "mac-140.0.0.1", "chrome-headless-shell-mac-x64", "chrome-headless-shell"))

		env := newIsolatedDarwinEnv(t, home, nil, nil, nil)
		got, err := findBrowserExecutableWith(env, false)
		tbFailIf(t, err != nil || got != want, "got (%q, %v), want %q", got, err, want)
	})

	t.Run("t3 tools chrome-headless-shell picks newest version", func(t *testing.T) {
		home := t.TempDir()
		_ = mustTouchFile(t, filepath.Join(home, ".t3", "tools", "chrome-headless-shell", "mac-arm64", "157.0.8000.1", "chrome-headless-shell"))
		want := mustTouchFile(t, filepath.Join(home, ".t3", "tools", "chrome-headless-shell", "mac-arm64", "158.0.8127.88", "chrome-headless-shell"))

		env := newIsolatedDarwinEnv(t, home, nil, nil, nil)
		got, err := findBrowserExecutableWith(env, false)
		tbFailIf(t, err != nil || got != want, "got (%q, %v), want %q", got, err, want)
	})

	t.Run("playwright chrome for testing fallback", func(t *testing.T) {
		home := t.TempDir()
		_ = mustTouchFile(t, filepath.Join(home, "Library", "Caches", "ms-playwright", "chromium-1140", "chrome-mac-arm64", "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing"))
		want := mustTouchFile(t, filepath.Join(home, "Library", "Caches", "ms-playwright", "chromium-1208", "chrome-mac-arm64", "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing"))

		env := newIsolatedDarwinEnv(t, home, nil, nil, nil)
		got, err := findBrowserExecutableWith(env, false)
		tbFailIf(t, err != nil || got != want, "got (%q, %v), want %q", got, err, want)
	})
}

func TestBuildBrowserLaunchArgs(t *testing.T) {
	// chrome-headless-shell is natively headless: omit --headless=new, keep --disable-gpu.
	shellArgs := buildBrowserLaunchArgs("/opt/homebrew/bin/chrome-headless-shell", 9222, "/tmp/prof", false, "darwin", false)
	tbFailIf(t, slices.Contains(shellArgs, "--headless=new"), "chrome-headless-shell should omit --headless=new: %v", shellArgs)
	tbFailIf(t, !slices.Contains(shellArgs, "--disable-gpu"), "chrome-headless-shell should include --disable-gpu: %v", shellArgs)
	tbFailIf(t, shellArgs[len(shellArgs)-1] != "about:blank", "expected trailing about:blank: %v", shellArgs)

	// Full Chromium/Chrome in headless mode includes --headless=new and --disable-gpu.
	chromeHeadless := buildBrowserLaunchArgs("/Applications/Chromium.app/Contents/MacOS/Chromium", 9222, "/tmp/prof", false, "darwin", false)
	tbFailIf(t, !slices.Contains(chromeHeadless, "--headless=new"), "full browser headless should include --headless=new: %v", chromeHeadless)
	tbFailIf(t, !slices.Contains(chromeHeadless, "--disable-gpu"), "full browser headless should include --disable-gpu: %v", chromeHeadless)

	// Headed mode omits both --headless=new and --disable-gpu.
	chromeHeaded := buildBrowserLaunchArgs("/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", 9222, "/tmp/prof", true, "darwin", false)
	tbFailIf(t, slices.Contains(chromeHeaded, "--headless=new") || slices.Contains(chromeHeaded, "--disable-gpu"), "headed mode should omit headless/disable-gpu flags: %v", chromeHeaded)

	// Linux root adds --no-sandbox.
	linuxRoot := buildBrowserLaunchArgs("/usr/bin/chromium", 9222, "/tmp/prof", false, "linux", true)
	tbFailIf(t, !slices.Contains(linuxRoot, "--no-sandbox"), "linux root should include --no-sandbox: %v", linuxRoot)
}

func TestIsDarwinDailyBrowserBundle(t *testing.T) {
	daily := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		"/Applications/Arc.app/Contents/MacOS/Arc",
		"/Applications/Dia.app/Contents/MacOS/Dia",
		"/Applications/Vivaldi.app/Contents/MacOS/Vivaldi",
		"/Users/alice/Applications/google chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Arc.app",
	}
	for _, p := range daily {
		tbFailIf(t, !IsDarwinDailyBrowserBundle(p), "IsDarwinDailyBrowserBundle(%q) = false, want true", p)
	}

	safe := []string{
		"",
		"/opt/homebrew/bin/chrome-headless-shell",
		"/Applications/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing",
		"/Applications/Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary",
		"/Applications/Google Chrome Beta.app/Contents/MacOS/Google Chrome Beta",
		"/Applications/Google Chrome Dev.app/Contents/MacOS/Google Chrome Dev",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
	}
	for _, p := range safe {
		tbFailIf(t, IsDarwinDailyBrowserBundle(p), "IsDarwinDailyBrowserBundle(%q) = true, want false", p)
	}
}

func TestDarwinDailyBrowserEnvGuards(t *testing.T) {
	home := t.TempDir()
	headlessShell := "/opt/homebrew/bin/chrome-headless-shell"
	dailyBrowsers := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		"/Applications/Arc.app/Contents/MacOS/Arc",
		"/Applications/Dia.app/Contents/MacOS/Dia",
		"/Applications/Vivaldi.app/Contents/MacOS/Vivaldi",
	}

	for _, envKey := range []string{"AGENT_BROWSER_EXECUTABLE_PATH", "CHROME_PATH"} {
		for _, daily := range dailyBrowsers {
			env := newIsolatedDarwinEnv(t, home, map[string]string{
				envKey: daily,
			}, map[string]bool{
				daily:         true,
				headlessShell: true,
			}, nil)
			got, err := findBrowserExecutableWith(env, false)
			tbFailIf(t, err != nil || got != headlessShell, "%s=%q headless got (%q, %v), want %q", envKey, daily, got, err, headlessShell)
		}
	}

	// PEBBLE_BROWSER_EXECUTABLE_PATH remains an explicit break-glass override.
	chromeApp := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	env := newIsolatedDarwinEnv(t, home, map[string]string{
		"PEBBLE_BROWSER_EXECUTABLE_PATH": chromeApp,
	}, map[string]bool{
		chromeApp:     true,
		headlessShell: true,
	}, nil)
	got, err := findBrowserExecutableWith(env, false)
	tbFailIf(t, err != nil || got != chromeApp, "PEBBLE_BROWSER_EXECUTABLE_PATH break-glass got (%q, %v), want %q", got, err, chromeApp)
}

func TestHeadedModeSkipsHeadlessShellEnv(t *testing.T) {
	home := t.TempDir()
	chromeApp := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	headlessShell := mustTouchFile(t, filepath.Join(home, "bin", "chrome-headless-shell"))

	for _, envKey := range []string{"AGENT_BROWSER_EXECUTABLE_PATH", "CHROME_PATH"} {
		env := newIsolatedDarwinEnv(t, home, map[string]string{
			envKey: headlessShell,
		}, map[string]bool{
			chromeApp: true,
		}, nil)
		got, err := findBrowserExecutableWith(env, true)
		tbFailIf(t, err != nil || got != chromeApp, "%s=%q headed got (%q, %v), want %q", envKey, headlessShell, got, err, chromeApp)
	}
}

func TestIsExecutableFileRequiresExecBitOnUnix(t *testing.T) {
	home := t.TempDir()
	nonExec := filepath.Join(home, "bin", "not-executable")
	if err := os.MkdirAll(filepath.Dir(nonExec), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(nonExec, []byte("plain file"), 0o644); err != nil {
		t.Fatalf("write nonExec: %v", err)
	}
	execBin := mustTouchFile(t, filepath.Join(home, "bin", "real-executable"))

	for _, goos := range []string{"darwin", "linux"} {
		env := browserSearchEnv{
			goos: goos,
			stat: os.Stat,
		}
		tbFailIf(t, isExecutableFile(env, nonExec), "%s: expected 0o644 file to be rejected", goos)
		tbFailIf(t, !isExecutableFile(env, execBin), "%s: expected 0o755 file to be accepted", goos)
	}

	// Windows does not use Unix execute permission bits.
	winEnv := browserSearchEnv{
		goos: "windows",
		stat: os.Stat,
	}
	tbFailIf(t, !isExecutableFile(winEnv, nonExec), "windows: expected regular file to be accepted")

	// End-to-end: non-executable CHROME_PATH is skipped in favor of executable AGENT_BROWSER_EXECUTABLE_PATH.
	darwinEnv := newIsolatedDarwinEnv(t, home, map[string]string{
		"CHROME_PATH":                   nonExec,
		"AGENT_BROWSER_EXECUTABLE_PATH": execBin,
	}, nil, nil)
	got, err := findBrowserExecutableWith(darwinEnv, false)
	tbFailIf(t, err != nil || got != execBin, "got (%q, %v), want %q", got, err, execBin)
}

func TestCrossPlatformPebbleCacheHeadlessDiscovery(t *testing.T) {
	t.Run("linux checks pebble cache before system chrome", func(t *testing.T) {
		cacheRoot := t.TempDir()
		cachedShell := mustTouchFile(t, filepath.Join(cacheRoot, "pebble", "chrome-headless-shell", "134.0.6998.165", "chrome-headless-shell-linux64", "chrome-headless-shell"))
		sysChrome := mustTouchFile(t, filepath.Join(cacheRoot, "usr-bin", "google-chrome"))

		env := browserSearchEnv{
			goos:   "linux",
			goarch: "amd64",
			getenv: func(string) string { return "" },
			lookPath: func(bin string) (string, error) {
				if bin == "google-chrome" {
					return sysChrome, nil
				}
				return "", errors.New("not found")
			},
			stat:         os.Stat,
			readDir:      os.ReadDir,
			userHomeDir:  func() (string, error) { return cacheRoot, nil },
			userCacheDir: func() (string, error) { return cacheRoot, nil },
		}
		got, err := findBrowserExecutableWith(env, false)
		tbFailIf(t, err != nil || got != cachedShell, "linux headless got (%q, %v), want %q", got, err, cachedShell)

		// Headed mode ignores pebble headless-shell cache and picks system chrome.
		got, err = findBrowserExecutableWith(env, true)
		tbFailIf(t, err != nil || got != sysChrome, "linux headed got (%q, %v), want %q", got, err, sysChrome)
	})

	t.Run("windows checks pebble cache before system chrome", func(t *testing.T) {
		cacheRoot := t.TempDir()
		cachedShell := mustTouchFile(t, filepath.Join(cacheRoot, "pebble", "chrome-headless-shell", "134.0.6998.165", "chrome-headless-shell-win64", "chrome-headless-shell.exe"))
		progFiles := filepath.Join(cacheRoot, "ProgramFiles")
		sysChrome := mustTouchFile(t, filepath.Join(progFiles, "Google", "Chrome", "Application", "chrome.exe"))

		env := browserSearchEnv{
			goos:   "windows",
			goarch: "amd64",
			getenv: func(k string) string {
				if k == "PROGRAMFILES" {
					return progFiles
				}
				return ""
			},
			lookPath:     func(string) (string, error) { return "", errors.New("not found") },
			stat:         os.Stat,
			readDir:      os.ReadDir,
			userHomeDir:  func() (string, error) { return cacheRoot, nil },
			userCacheDir: func() (string, error) { return cacheRoot, nil },
		}
		got, err := findBrowserExecutableWith(env, false)
		tbFailIf(t, err != nil || got != cachedShell, "windows headless got (%q, %v), want %q", got, err, cachedShell)

		got, err = findBrowserExecutableWith(env, true)
		tbFailIf(t, err != nil || got != sysChrome, "windows headed got (%q, %v), want %q", got, err, sysChrome)
	})
}

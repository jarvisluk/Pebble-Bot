package browser

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	AppWindowModeApp      = "app"
	AppWindowModeFallback = "fallback"
)

type AppWindowOptions struct {
	URL           string
	BrowserPath   string
	ForceFallback bool
}

type AppWindowResult struct {
	URL     string   `json:"url"`
	Mode    string   `json:"mode"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

func ValidateOpenURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("target URL is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid URL %q: %w", raw, err)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported URL scheme %q (expected http or https)", u.Scheme)
	}
	if strings.TrimSpace(u.Host) == "" {
		return "", fmt.Errorf("invalid URL %q: missing host", raw)
	}
	return u.String(), nil
}

func FindAppBrowser() (string, bool) {
	return findAppBrowserFor(runtime.GOOS, os.Getenv, os.Stat, exec.LookPath)
}

func findAppBrowserFor(
	goos string,
	getenv func(string) string,
	stat func(string) (os.FileInfo, error),
	lookPath func(string) (string, error),
) (string, bool) {
	if getenv != nil && stat != nil {
		for _, envKey := range []string{"PEBBLE_BROWSER_EXECUTABLE_PATH", "CHROME_PATH", "AGENT_BROWSER_EXECUTABLE_PATH"} {
			if p := strings.TrimSpace(getenv(envKey)); p != "" {
				if isHeadlessShellExecutable(p) {
					continue
				}
				if _, err := stat(p); err == nil {
					return p, true
				}
			}
		}
	}
	var candidates []string
	switch goos {
	case "darwin":
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
			"/Applications/Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary",
		}
	case "windows":
		if getenv != nil {
			for _, base := range []string{getenv("PROGRAMFILES"), getenv("PROGRAMFILES(X86)"), getenv("LOCALAPPDATA")} {
				if strings.TrimSpace(base) == "" {
					continue
				}
				candidates = append(candidates,
					filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"),
					filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"),
					filepath.Join(base, "BraveSoftware", "Brave-Browser", "Application", "brave.exe"),
					filepath.Join(base, "Chromium", "Application", "chrome.exe"),
				)
			}
		}
	default:
		if lookPath != nil {
			for _, bin := range []string{
				"google-chrome",
				"google-chrome-stable",
				"chromium",
				"chromium-browser",
				"microsoft-edge",
				"microsoft-edge-stable",
				"brave-browser",
			} {
				if p, err := lookPath(bin); err == nil && strings.TrimSpace(p) != "" {
					return p, true
				}
			}
		}
	}
	if stat != nil {
		for _, p := range candidates {
			if _, err := stat(p); err == nil {
				return p, true
			}
		}
	}
	return "", false
}

func buildAppWindowCommandFor(
	goos string,
	euid int,
	opts AppWindowOptions,
	getenv func(string) string,
	stat func(string) (os.FileInfo, error),
	lookPath func(string) (string, error),
) (AppWindowResult, error) {
	targetURL, err := ValidateOpenURL(opts.URL)
	if err != nil {
		return AppWindowResult{}, err
	}
	if !opts.ForceFallback {
		exe := strings.TrimSpace(opts.BrowserPath)
		if exe == "" {
			exe, _ = findAppBrowserFor(goos, getenv, stat, lookPath)
		}
		if exe != "" {
			args := []string{"--app=" + targetURL}
			if goos == "linux" && euid == 0 {
				args = append(args, "--no-sandbox")
			}
			return AppWindowResult{
				URL:     targetURL,
				Mode:    AppWindowModeApp,
				Command: exe,
				Args:    args,
			}, nil
		}
	}
	switch goos {
	case "darwin":
		return AppWindowResult{
			URL:     targetURL,
			Mode:    AppWindowModeFallback,
			Command: "open",
			Args:    []string{targetURL},
		}, nil
	case "windows":
		return AppWindowResult{
			URL:     targetURL,
			Mode:    AppWindowModeFallback,
			Command: "rundll32",
			Args:    []string{"url.dll,FileProtocolHandler", targetURL},
		}, nil
	default:
		opener := ""
		if lookPath != nil {
			if p, err := lookPath("xdg-open"); err == nil {
				opener = strings.TrimSpace(p)
			}
		}
		if opener == "" {
			return AppWindowResult{}, errors.New("no Chromium-based browser or xdg-open found (install Chrome/Chromium/Edge/Brave or xdg-utils)")
		}
		return AppWindowResult{
			URL:     targetURL,
			Mode:    AppWindowModeFallback,
			Command: opener,
			Args:    []string{targetURL},
		}, nil
	}
}

func OpenAppWindow(opts AppWindowOptions) (AppWindowResult, error) {
	res, err := buildAppWindowCommandFor(runtime.GOOS, os.Geteuid(), opts, os.Getenv, os.Stat, exec.LookPath)
	if err != nil {
		return AppWindowResult{}, err
	}
	cmd := exec.Command(res.Command, res.Args...)
	setDetachedProcAttr(cmd)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return AppWindowResult{}, fmt.Errorf("launch %s: %w", filepath.Base(res.Command), err)
	}
	_ = cmd.Process.Release()
	return res, nil
}

package browser

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// FindBrowserExecutable locates an installed Chromium-based browser binary.
func FindBrowserExecutable() (string, error) {
	for _, envKey := range []string{"PEBBLE_BROWSER_EXECUTABLE_PATH", "CHROME_PATH", "AGENT_BROWSER_EXECUTABLE_PATH"} {
		if p := strings.TrimSpace(os.Getenv(envKey)); p != "" {
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
	}

	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary",
		}
	case "windows":
		pf := os.Getenv("PROGRAMFILES")
		pf86 := os.Getenv("PROGRAMFILES(X86)")
		local := os.Getenv("LOCALAPPDATA")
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
	default:
		for _, bin := range []string{
			"google-chrome",
			"google-chrome-stable",
			"chromium",
			"chromium-browser",
			"brave-browser",
			"microsoft-edge",
		} {
			if p, err := exec.LookPath(bin); err == nil {
				return p, nil
			}
		}
	}

	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no Chromium-based browser found (install Chrome/Chromium/Edge or set PEBBLE_BROWSER_EXECUTABLE_PATH)")
}

func allocateLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort(loopbackIP, "0"))
	if err != nil {
		return 0, err
	}
	addr := ln.Addr().(*net.TCPAddr)
	port := addr.Port
	_ = ln.Close()
	return port, nil
}

// DiscoverRunningCDP attempts to find a running Chrome/Chromium CDP HTTP base URL
// by checking DevToolsActivePort files and default port 9222.
func DiscoverRunningCDP(ctx context.Context) (string, error) {
	home, _ := os.UserHomeDir()
	var portFiles []string
	if home != "" {
		switch runtime.GOOS {
		case "darwin":
			portFiles = []string{
				filepath.Join(home, "Library", "Application Support", "Google", "Chrome", "DevToolsActivePort"),
				filepath.Join(home, "Library", "Application Support", "Chromium", "DevToolsActivePort"),
				filepath.Join(home, "Library", "Application Support", "BraveSoftware", "Brave-Browser", "DevToolsActivePort"),
				filepath.Join(home, "Library", "Application Support", "Microsoft Edge", "DevToolsActivePort"),
			}
		case "windows":
			if local := os.Getenv("LOCALAPPDATA"); local != "" {
				portFiles = []string{
					filepath.Join(local, "Google", "Chrome", "User Data", "DevToolsActivePort"),
					filepath.Join(local, "Microsoft", "Edge", "User Data", "DevToolsActivePort"),
					filepath.Join(local, "BraveSoftware", "Brave-Browser", "User Data", "DevToolsActivePort"),
				}
			}
		default:
			portFiles = []string{
				filepath.Join(home, ".config", "google-chrome", "DevToolsActivePort"),
				filepath.Join(home, ".config", "chromium", "DevToolsActivePort"),
				filepath.Join(home, ".config", "BraveSoftware", "Brave-Browser", "DevToolsActivePort"),
			}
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
			base := loopbackHTTPBase(port)
			if _, err := FetchCDPVersion(ctx, base); err == nil {
				return base, nil
			}
		}
	}

	for _, port := range []int{9222, 9229} {
		base := loopbackHTTPBase(port)
		if _, err := FetchCDPVersion(ctx, base); err == nil {
			return base, nil
		}
	}
	return "", errors.New("no running Chromium CDP endpoint found (start Chrome with --remote-debugging-port=9222 or omit --auto-connect)")
}

func launchManagedBrowser(ctx context.Context, opts Options) (*SessionState, error) {
	exe, err := FindBrowserExecutable()
	if err != nil {
		return nil, err
	}
	port, err := allocateLoopbackPort()
	if err != nil {
		return nil, fmt.Errorf("allocate debug port: %w", err)
	}

	profileDir := strings.TrimSpace(opts.Profile)
	tempProfile := false
	if profileDir == "" {
		dir, err := os.MkdirTemp("", "pebble-browser-profile-*")
		if err != nil {
			return nil, fmt.Errorf("create temp browser profile: %w", err)
		}
		profileDir = dir
		tempProfile = true
	} else {
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			return nil, fmt.Errorf("create browser profile dir: %w", err)
		}
	}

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
	if !opts.Headed {
		args = append(args, "--headless=new", "--disable-gpu")
	}
	if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		args = append(args, "--no-sandbox")
	}
	args = append(args, "about:blank")

	cmd := exec.Command(exe, args...)
	setDetachedProcAttr(cmd)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil

	if err := cmd.Start(); err != nil {
		if tempProfile {
			_ = os.RemoveAll(profileDir)
		}
		return nil, fmt.Errorf("launch browser %s: %w", filepath.Base(exe), err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()

	httpBase := loopbackHTTPBase(port)
	deadline := time.Now().Add(10 * time.Second)
	var ver *VersionInfo
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			break
		}
		v, err := FetchCDPVersion(ctx, httpBase)
		if err == nil && v != nil && v.WebSocketDebuggerURL != "" {
			ver = v
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if ver == nil {
		terminateProcess(pid)
		if tempProfile {
			_ = os.RemoveAll(profileDir)
		}
		return nil, errors.New("browser launched but CDP endpoint did not become ready in time")
	}

	return &SessionState{
		Session:     opts.Session,
		PID:         pid,
		Owned:       true,
		HTTPBase:    httpBase,
		WSURL:       ver.WebSocketDebuggerURL,
		DebugPort:   port,
		UserDataDir: profileDir,
		TempProfile: tempProfile,
		Headed:      opts.Headed,
		UpdatedAt:   time.Now().UnixMilli(),
	}, nil
}

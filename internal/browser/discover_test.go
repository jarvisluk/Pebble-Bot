package browser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseDevToolsActivePort(t *testing.T) {
	t.Parallel()

	port, wsPath, ok := parseDevToolsActivePort([]byte("9222\n/devtools/browser/abc-123\n"))
	tbFailIf(t, !ok || port != 9222 || wsPath != "/devtools/browser/abc-123", "got (%d, %q, %v)", port, wsPath, ok)

	// Windows CRLF
	port, wsPath, ok = parseDevToolsActivePort([]byte("9333\r\n/devtools/browser/win-456\r\n"))
	tbFailIf(t, !ok || port != 9333 || wsPath != "/devtools/browser/win-456", "CRLF got (%d, %q, %v)", port, wsPath, ok)

	// Port only (no line 2)
	port, wsPath, ok = parseDevToolsActivePort([]byte("9225\n"))
	tbFailIf(t, !ok || port != 9225 || wsPath != "", "port-only got (%d, %q, %v)", port, wsPath, ok)

	// Invalid port
	_, _, ok = parseDevToolsActivePort([]byte("not-a-port\n/devtools/browser/x\n"))
	tbFailIf(t, ok, "expected invalid port to fail")
}

func TestParseProcessBrowserFlagsUnixAndWindows(t *testing.T) {
	t.Parallel()

	// macOS ps line with spaces in --user-data-dir
	macPS := parseUnixPSOutput([]byte(strings.Join([]string{
		"  1001 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome --remote-debugging-port=9222 --user-data-dir=/Users/alice/Library/Application Support/Google/Chrome --flag-switches-begin",
		"  1002 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome Helper (Renderer) --type=renderer --user-data-dir=/Users/alice/Library/Application Support/Google/Chrome",
		"  1003 /Users/alice/Applications/AdsPower.app/Contents/MacOS/SunBrowser --remote-debugging-port=54321 --user-data-dir=/Users/alice/.adspower/p1",
		"  1004 /opt/homebrew/bin/chrome-headless-shell --remote-debugging-port=9228 --user-data-dir=/tmp/pebble-browser-profile-999",
		"  1005 /usr/bin/custom-fp-browser --remote-debugging-port 9230 --user-data-dir /srv/profiles/fp1",
	}, "\n")))
	tbFailIf(t, len(macPS) != 5, "expected 5 parsed ps lines, got %d", len(macPS))

	info0, ok := parseProcessBrowserFlags(macPS[0])
	tbFailIf(t, !ok || info0.browser != "Google Chrome" || info0.debugPort != 9222 || info0.userDataDir != "/Users/alice/Library/Application Support/Google/Chrome", "mac chrome parsed: %+v ok=%v", info0, ok)

	// Helper subprocess (--type=renderer) must be skipped.
	_, ok = parseProcessBrowserFlags(macPS[1])
	tbFailIf(t, ok, "expected renderer helper process to be skipped")

	// Fingerprint browser (AdsPower / SunBrowser) must be recognized.
	info2, ok := parseProcessBrowserFlags(macPS[2])
	tbFailIf(t, !ok || info2.browser != "AdsPower" || info2.debugPort != 54321 || info2.userDataDir != "/Users/alice/.adspower/p1", "adspower parsed: %+v ok=%v", info2, ok)

	// chrome-headless-shell must be skipped.
	_, ok = parseProcessBrowserFlags(macPS[3])
	tbFailIf(t, ok, "expected chrome-headless-shell to be skipped")

	// Unknown binary with explicit --remote-debugging-port is still discovered.
	info4, ok := parseProcessBrowserFlags(macPS[4])
	tbFailIf(t, !ok || info4.debugPort != 9230 || info4.userDataDir != "/srv/profiles/fp1", "custom fp browser parsed: %+v ok=%v", info4, ok)

	// Windows Get-CimInstance JSON (array and single object)
	winJSON := `[
		{"ProcessId":2001,"Name":"msedge.exe","CommandLine":"\"C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe\" --remote-debugging-port=9224 --user-data-dir=\"C:\\Users\\Alice\\AppData\\Local\\Microsoft\\Edge\\User Data\""},
		{"ProcessId":2002,"Name":"msedge.exe","CommandLine":"\"C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe\" --type=gpu-process --user-data-dir=\"C:\\Users\\Alice\\AppData\\Local\\Microsoft\\Edge\\User Data\""}
	]`
	winProcs := parseWindowsProcessListJSON([]byte(winJSON))
	tbFailIf(t, len(winProcs) != 2, "expected 2 windows procs, got %d", len(winProcs))
	winInfo, ok := parseProcessBrowserFlags(winProcs[0])
	tbFailIf(t, !ok || winInfo.browser != "Microsoft Edge" || winInfo.debugPort != 9224 || winInfo.userDataDir != `C:\Users\Alice\AppData\Local\Microsoft\Edge\User Data`, "win edge parsed: %+v ok=%v", winInfo, ok)
	_, ok = parseProcessBrowserFlags(winProcs[1])
	tbFailIf(t, ok, "expected windows gpu-process helper to be skipped")

	singleWinJSON := `{"ProcessId":3001,"Name":"chrome.exe","CommandLine":"chrome.exe --remote-debugging-port=9226"}`
	singleProcs := parseWindowsProcessListJSON([]byte(singleWinJSON))
	tbFailIf(t, len(singleProcs) != 1 || singleProcs[0].PID != 3001, "single win proc parse failed: %+v", singleProcs)
}

func TestListLinuxProcFSProcesses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix procfs parser test")
	}
	t.Parallel()
	procRoot := t.TempDir()
	pidDir := filepath.Join(procRoot, "4242")
	tbMustf(t, os.MkdirAll(pidDir, 0o755), "mkdir pidDir: %v")
	cmdline := strings.Join([]string{
		"/usr/bin/microsoft-edge",
		"--remote-debugging-port=0",
		"--user-data-dir=/home/alice/Edge Profile",
	}, "\x00") + "\x00"
	tbMustf(t, os.WriteFile(filepath.Join(pidDir, "cmdline"), []byte(cmdline), 0o600), "write cmdline: %v")
	tbMustf(t, os.MkdirAll(filepath.Join(procRoot, "not-a-pid"), 0o755), "mkdir non-pid: %v")

	procs, ok := listLinuxProcFSProcesses(procRoot)
	tbFailIf(t, !ok || len(procs) != 1, "expected 1 proc from fake procfs, got ok=%v len=%d", ok, len(procs))
	info, parsed := parseProcessBrowserFlags(procs[0])
	tbFailIf(t, !parsed || info.browser != "Microsoft Edge" || info.userDataDir != "/home/alice/Edge Profile", "procfs parse mismatch: %+v ok=%v", info, parsed)
}

func TestDefaultDevToolsActivePortPathsCoverage(t *testing.T) {
	t.Parallel()

	hasSuffix := func(list []activePortCandidate, wantSuffix string) bool {
		want := filepath.FromSlash(wantSuffix)
		for _, item := range list {
			if strings.HasSuffix(item.path, want) {
				return true
			}
		}
		return false
	}

	darwinPaths := defaultDevToolsActivePortPaths(cdpDiscoverEnv{
		goos:        "darwin",
		userHomeDir: func() (string, error) { return "/Users/alice", nil },
	})
	for _, want := range []string{
		"Google/Chrome/DevToolsActivePort",
		"Google/Chrome Beta/DevToolsActivePort",
		"Google/Chrome Dev/DevToolsActivePort",
		"Google/Chrome Canary/DevToolsActivePort",
		"Chromium/DevToolsActivePort",
		"Microsoft Edge/DevToolsActivePort",
		"Microsoft Edge Canary/DevToolsActivePort",
		"BraveSoftware/Brave-Browser/DevToolsActivePort",
		"Arc/User Data/DevToolsActivePort",
		"Vivaldi/DevToolsActivePort",
		"com.operasoftware.Opera/DevToolsActivePort",
	} {
		tbFailIf(t, !hasSuffix(darwinPaths, want), "darwin paths missing %q", want)
	}

	linuxPaths := defaultDevToolsActivePortPaths(cdpDiscoverEnv{
		goos:        "linux",
		getenv:      func(k string) string { if k == "XDG_CONFIG_HOME" { return "/xdg-custom" }; return "" },
		userHomeDir: func() (string, error) { return "/home/alice", nil },
	})
	for _, want := range []string{
		"/xdg-custom/google-chrome/DevToolsActivePort",
		"/xdg-custom/microsoft-edge/DevToolsActivePort",
		"/home/alice/.config/microsoft-edge-beta/DevToolsActivePort",
		"/home/alice/.config/vivaldi/DevToolsActivePort",
		"/home/alice/.config/opera/DevToolsActivePort",
		"/home/alice/snap/chromium/common/chromium/DevToolsActivePort",
		"/home/alice/.var/app/com.google.Chrome/config/google-chrome/DevToolsActivePort",
		"/home/alice/.var/app/com.microsoft.Edge/config/microsoft-edge/DevToolsActivePort",
	} {
		tbFailIf(t, !hasSuffix(linuxPaths, want), "linux paths missing %q", want)
	}

	winPaths := defaultDevToolsActivePortPaths(cdpDiscoverEnv{
		goos:        "windows",
		getenv:      func(k string) string { if k == "LOCALAPPDATA" { return `C:\Users\Alice\AppData\Local` }; return "" },
		userHomeDir: func() (string, error) { return `C:\Users\Alice`, nil },
	})
	for _, want := range []string{
		"Google/Chrome/User Data/DevToolsActivePort",
		"Google/Chrome SxS/User Data/DevToolsActivePort",
		"Chromium/User Data/DevToolsActivePort",
		"Microsoft/Edge/User Data/DevToolsActivePort",
		"BraveSoftware/Brave-Browser/User Data/DevToolsActivePort",
		"Vivaldi/User Data/DevToolsActivePort",
	} {
		tbFailIf(t, !hasSuffix(winPaths, want), "windows paths missing %q", want)
	}
}

func TestDiscoverRunningCDPPriorityAndWSOnlyFallback(t *testing.T) {
	t.Parallel()

	procProfileDir := filepath.Join("/profiles", "custom-edge")
	procActivePort := filepath.Join(procProfileDir, "DevToolsActivePort")
	defaultChromePort := filepath.Join("/Users/alice", "Library", "Application Support", "Google", "Chrome", "DevToolsActivePort")

	files := map[string][]byte{
		// Tier 1: Process user-data-dir DevToolsActivePort -> WS-only (Chrome 136/144+)
		procActivePort: []byte("9444\n/devtools/browser/ws-only-edge\n"),
		// Tier 2: Default Chrome DevToolsActivePort -> HTTP endpoint
		defaultChromePort: []byte("9225\n/devtools/browser/http-chrome\n"),
	}

	env := cdpDiscoverEnv{
		goos:        "darwin",
		getenv:      func(string) string { return "" },
		userHomeDir: func() (string, error) { return "/Users/alice", nil },
		readFile: func(path string) ([]byte, error) {
			if raw, ok := files[filepath.Clean(path)]; ok {
				return raw, nil
			}
			return nil, os.ErrNotExist
		},
		listProcesses: func(context.Context) []runningBrowserProc {
			return []runningBrowserProc{
				{
					PID:         501,
					Name:        "Microsoft Edge",
					CommandLine: "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge --user-data-dir=" + procProfileDir,
				},
				{
					// Temp profile owned by pebble must be ignored.
					PID:         502,
					Name:        "Google Chrome",
					CommandLine: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome --remote-debugging-port=9229 --user-data-dir=/tmp/pebble-browser-profile-temp",
				},
			}
		},
		probeHTTP: func(_ context.Context, base string) (*VersionInfo, error) {
			switch base {
			case "http://127.0.0.1:9225":
				return &VersionInfo{
					Browser:              "Chrome/135.0.0.0",
					WebSocketDebuggerURL: "ws://127.0.0.1:9225/devtools/browser/http-chrome",
				}, nil
			case "http://127.0.0.1:9333":
				return &VersionInfo{
					Browser:              "Chromium/134.0.0.0",
					WebSocketDebuggerURL: "ws://127.0.0.1:9333/devtools/browser/scanned",
				}, nil
			default:
				return nil, errors.New("cdp /json/version returned 404")
			}
		},
		probeWS: func(_ context.Context, wsURL string) (*BrowserVersionInfo, error) {
			if wsURL == "ws://127.0.0.1:9444/devtools/browser/ws-only-edge" {
				return &BrowserVersionInfo{
					ProtocolVersion: "1.3",
					Product:         "Edg/144.0.0.0",
				}, nil
			}
			return nil, errors.New("connection refused")
		},
		scanPorts:        []int{9222, 9225, 9229, 9333},
		probeTimeout:     100 * time.Millisecond,
		scanProbeTimeout: 50 * time.Millisecond,
	}

	all := discoverRunningCDPCandidatesWith(context.Background(), env, false)
	tbFailIf(t, len(all) != 3, "expected 3 discovered endpoints, got %d: %+v", len(all), all)

	// 1st: Tier 1 process WS-only endpoint
	tbFailIf(t, !all[0].WSOnly || all[0].Port != 9444 || all[0].BrowserWSURL != "ws://127.0.0.1:9444/devtools/browser/ws-only-edge" || all[0].Source != "process-devtools-active-port" || all[0].Browser != "Edg/144.0.0.0", "unexpected 1st endpoint: %+v", all[0])

	// 2nd: Tier 2 default DevToolsActivePort HTTP endpoint
	tbFailIf(t, all[1].WSOnly || all[1].Port != 9225 || all[1].HTTPBase != "http://127.0.0.1:9225" || all[1].Source != "devtools-active-port", "unexpected 2nd endpoint: %+v", all[1])

	// 3rd: Tier 3 loopback port scan fallback (9225 deduplicated, 9229 skipped/unreachable, 9333 found)
	tbFailIf(t, all[2].WSOnly || all[2].Port != 9333 || all[2].HTTPBase != "http://127.0.0.1:9333" || all[2].Source != "port-scan", "unexpected 3rd endpoint: %+v", all[2])

	// firstOnly stops after Tier 1
	first := discoverRunningCDPCandidatesWith(context.Background(), env, true)
	tbFailIf(t, len(first) != 1 || first[0].Port != 9444 || !first[0].WSOnly, "expected firstOnly to return Tier 1 WS-only endpoint, got %+v", first)
}

func TestNoRunningCDPEndpointErrorGuidance(t *testing.T) {
	t.Parallel()
	msg := errNoRunningCDPEndpoint.Error()
	for _, want := range []string{
		"chrome://inspect/#remote-debugging",
		"--remote-debugging-port=9222",
		"--user-data-dir=",
		"ephemeral profile",
	} {
		tbFailIf(t, !strings.Contains(msg, want), "errNoRunningCDPEndpoint missing %q: %s", want, msg)
	}
}

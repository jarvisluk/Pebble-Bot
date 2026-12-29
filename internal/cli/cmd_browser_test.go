package cli

import (
	"bot-hub/internal/browser"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestParseBrowserCLIFlagsBeforeAndAfterSubcommand(t *testing.T) {
	t.Parallel()
	cfg1, help1, err := parseBrowserCLI([]string{"--session", "s1", "--auto-connect", "--pin-tab", "open", "https://example.com"})
	tbFailIf(t, err != nil || help1, "parseBrowserCLI(before): err=%v help=%v", err, help1)
	tbFailIf(t, cfg1.sub != "open" || cfg1.opts.Session != "s1" || !cfg1.opts.AutoConnect || !cfg1.opts.PinTab || len(cfg1.subArgs) != 1 || cfg1.subArgs[0] != "https://example.com", "unexpected cfg1: %+v", cfg1)
	cfg2, help2, err := parseBrowserCLI([]string{"snapshot", "-i", "-c", "--session=s2", "--headed", "--json"})
	tbFailIf(t, err != nil || help2, "parseBrowserCLI(after): err=%v help=%v", err, help2)
	tbFailIf(t, cfg2.sub != "snapshot" || cfg2.opts.Session != "s2" || !cfg2.opts.Headed || !cfg2.jsonOut || len(cfg2.subArgs) != 2, "unexpected cfg2: %+v", cfg2)
}

func TestBrowserCLIHelpAndPositionalHelp(t *testing.T) {
	t.Parallel()
	helpCases := [][]string{
		nil,
		{"--help"},
		{"-h"},
		{"help"},
		{"help", "open"},
		{"--session", "s1", "help"},
		{"open", "--help"},
		{"open", "-h"},
		{"goto", "--help"},
		{"snapshot", "--help"},
		{"tab", "--help"},
		{"tab", "new", "--help"},
		{"close", "-h"},
		{"install", "--help"},
		{"doctor", "--help"},
	}
	for _, args := range helpCases {
		_, showHelp, err := parseBrowserCLI(args)
		if err != nil || !showHelp {
			t.Fatalf("parseBrowserCLI(%v): got showHelp=%v err=%v, want showHelp=true err=nil", args, showHelp, err)
		}
	}

	// Positional "help" as text argument for subcommands should not trigger usage.
	cfgType, showHelp, err := parseBrowserCLI([]string{"type", "help"})
	tbFailIf(t, err != nil || showHelp || cfgType.sub != "type" || len(cfgType.subArgs) != 1 || cfgType.subArgs[0] != "help", "unexpected type help parse: cfg=%+v help=%v err=%v", cfgType, showHelp, err)

	// Literal "--help" after "--" separator stays positional for text commands.
	cfgLit, showHelp, err := parseBrowserCLI([]string{"type", "--", "--help"})
	tbFailIf(t, err != nil || showHelp || cfgLit.sub != "type" || len(cfgLit.subArgs) != 1 || cfgLit.subArgs[0] != "--help", "unexpected type -- --help parse: cfg=%+v help=%v err=%v", cfgLit, showHelp, err)
}

func TestRunBrowserMainHelpAndSessions(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("PEBBLE_BROWSER_STATE_DIR", stateDir)
	t.Setenv("PEBBLE_BROWSER_EXECUTABLE_PATH", "/nonexistent/pebble-test-browser")

	helpCases := [][]string{
		{"--help"},
		{"-h"},
		{"help"},
		{"open", "--help"},
		{"open", "-h"},
		{"snapshot", "--help"},
		{"tab", "new", "--help"},
		{"close", "-h"},
		{"install", "--help"},
		{"doctor", "--help"},
	}
	for _, args := range helpCases {
		var out, errBuf bytes.Buffer
		code := runBrowserMain(context.Background(), args, &out, &errBuf)
		if code != 0 || !strings.Contains(out.String(), "pebble browser") || errBuf.Len() != 0 {
			t.Fatalf("help %v failed: code=%d out=%q err=%q", args, code, out.String(), errBuf.String())
		}
	}
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", stateDir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no browser session state to be created for help invocations, found %d entries", len(entries))
	}

	var out, errBuf bytes.Buffer
	if code := runBrowserMain(context.Background(), []string{"sessions"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), `"sessions"`) {
		t.Fatalf("sessions failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
}

func TestBrowserCLIRejectsFlagLikeURLsWithoutLaunchingBrowser(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("PEBBLE_BROWSER_STATE_DIR", stateDir)
	t.Setenv("PEBBLE_BROWSER_EXECUTABLE_PATH", "/nonexistent/pebble-test-browser")

	badCases := [][]string{
		{"open", "--unknown-flag"},
		{"open", "-x"},
		{"open", "--", "--help"},
		{"open", "https://example.com", "--unknown-flag"},
		{"goto", "--bad"},
		{"navigate", "-v"},
		{"tab", "new", "--unknown-flag"},
		{"tab", "open", "-x"},
		{"tab", "new", "https://example.com", "--unknown-flag"},
		{"tab", "switch", "--bad"},
		{"tab", "close", "--bad"},
	}
	for _, args := range badCases {
		var out, errBuf bytes.Buffer
		code := runBrowserMain(context.Background(), args, &out, &errBuf)
		if code == 0 {
			t.Fatalf("expected non-zero exit for %v, got code=0 out=%q", args, out.String())
		}
		if !strings.Contains(errBuf.String(), "flag") {
			t.Fatalf("expected flag validation error for %v without launching browser, got err=%q", args, errBuf.String())
		}
	}
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", stateDir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no browser session state to be created for rejected flag args, found %d entries", len(entries))
	}
}

func TestBrowserCLIInstallAndDoctorHelpAndUnknownFlags(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("PEBBLE_BROWSER_STATE_DIR", stateDir)
	t.Setenv("PEBBLE_BROWSER_EXECUTABLE_PATH", "/nonexistent/pebble-test-browser")

	for _, args := range [][]string{{"install", "--help"}, {"doctor", "--help"}} {
		var out, errBuf bytes.Buffer
		code := runBrowserMain(context.Background(), args, &out, &errBuf)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("%v failed: code=%d out=%q err=%q", args, code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), "install [--force]") || !strings.Contains(out.String(), "doctor") {
			t.Fatalf("usage missing install/doctor documentation for %v: %q", args, out.String())
		}
	}

	for _, args := range [][]string{{"install", "--unknown-flag"}, {"install", "extra-arg"}, {"doctor", "--unknown-flag"}} {
		var out, errBuf bytes.Buffer
		code := runBrowserMain(context.Background(), args, &out, &errBuf)
		if code == 0 {
			t.Fatalf("expected non-zero exit for %v, got 0 out=%q", args, out.String())
		}
		if errBuf.Len() == 0 {
			t.Fatalf("expected error output for %v", args)
		}
	}

	entries, err := os.ReadDir(stateDir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", stateDir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no browser state created, found %d entries", len(entries))
	}
}

func TestBrowserCLIDoctorJSONAndTextReadOnly(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("PEBBLE_BROWSER_STATE_DIR", stateDir)
	t.Setenv("PEBBLE_BROWSER_EXECUTABLE_PATH", "")
	t.Setenv("CHROME_PATH", "")
	t.Setenv("AGENT_BROWSER_EXECUTABLE_PATH", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
	t.Setenv("PEBBLE_BROWSER_IDLE_TIMEOUT", "10m")

	var out, errBuf bytes.Buffer
	code := runBrowserMain(context.Background(), []string{"doctor", "--json"}, &out, &errBuf)
	if code != 0 || errBuf.Len() != 0 {
		t.Fatalf("doctor --json failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	var report browserDoctorReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("decode doctor --json: %v\nraw=%s", err, out.String())
	}
	if report.Sessions.StateDir != stateDir {
		t.Fatalf("sessions.stateDir = %q, want %q", report.Sessions.StateDir, stateDir)
	}
	if report.Sessions.ActiveSessions != 0 || report.Sessions.StaleSessions != 0 {
		t.Fatalf("expected 0 active/stale sessions in empty stateDir, got %+v", report.Sessions)
	}
	if report.IdleTimeout != "10m0s" {
		t.Fatalf("idleTimeout = %q, want 10m0s", report.IdleTimeout)
	}
	if report.Env["AGENT_BROWSER_EXECUTABLE_PATH"] != "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" {
		t.Fatalf("missing AGENT_BROWSER_EXECUTABLE_PATH in env map: %+v", report.Env)
	}
	hasDailyWarning := false
	for _, w := range report.Warnings {
		if strings.Contains(w, "AGENT_BROWSER_EXECUTABLE_PATH") && strings.Contains(w, "daily browser bundle") {
			hasDailyWarning = true
			break
		}
	}
	if !hasDailyWarning {
		t.Fatalf("expected warning for AGENT_BROWSER_EXECUTABLE_PATH daily browser bundle, got warnings=%v", report.Warnings)
	}

	// Verify human-readable text output also succeeds and exits 0.
	var textOut, textErr bytes.Buffer
	code = runBrowserMain(context.Background(), []string{"doctor"}, &textOut, &textErr)
	if code != 0 || textErr.Len() != 0 {
		t.Fatalf("doctor text failed: code=%d out=%q err=%q", code, textOut.String(), textErr.String())
	}
	if !strings.Contains(textOut.String(), "Pebble Browser Doctor") || !strings.Contains(textOut.String(), "Warnings:") {
		t.Fatalf("unexpected doctor text output: %q", textOut.String())
	}

	// Verify doctor is strictly read-only (no files created in stateDir).
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", stateDir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected doctor to remain read-only, found %d entries in stateDir", len(entries))
	}
}

func TestBrowserCLIDoctorReportsRunningCDPAndAutoConnectEnv(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("PEBBLE_BROWSER_STATE_DIR", stateDir)
	t.Setenv("PEBBLE_BROWSER_AUTO_CONNECT", "1")
	t.Setenv("PEBBLE_BROWSER_CDP", "ws://127.0.0.1:9222/devtools/browser/test")

	origDiscover := discoverBrowserCDPCandidatesFn
	t.Cleanup(func() { discoverBrowserCDPCandidatesFn = origDiscover })
	discoverBrowserCDPCandidatesFn = func(_ context.Context) []browser.DiscoveredCDP {
		return []browser.DiscoveredCDP{
			{
				HTTPBase:     "http://127.0.0.1:9222",
				BrowserWSURL: "ws://127.0.0.1:9222/devtools/browser/http-id",
				Port:         9222,
				Source:       "process-flag",
				Browser:      "Google Chrome",
				WSOnly:       false,
			},
			{
				BrowserWSURL: "ws://127.0.0.1:9333/devtools/browser/ws-only-id",
				Port:         9333,
				Source:       "devtools-active-port",
				Browser:      "Chrome/144.0.0.0",
				WSOnly:       true,
			},
		}
	}

	var out, errBuf bytes.Buffer
	code := runBrowserMain(context.Background(), []string{"doctor", "--json"}, &out, &errBuf)
	if code != 0 || errBuf.Len() != 0 {
		t.Fatalf("doctor --json failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	var report browserDoctorReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("decode doctor --json: %v\nraw=%s", err, out.String())
	}
	if len(report.RunningCDP) != 2 {
		t.Fatalf("expected 2 runningCDP endpoints, got %+v", report.RunningCDP)
	}
	if report.RunningCDP[0].HTTPBase != "http://127.0.0.1:9222" || report.RunningCDP[0].WSOnly || report.RunningCDP[0].Source != "process-flag" {
		t.Fatalf("unexpected runningCDP[0]: %+v", report.RunningCDP[0])
	}
	if report.RunningCDP[1].BrowserWSURL != "ws://127.0.0.1:9333/devtools/browser/ws-only-id" || !report.RunningCDP[1].WSOnly || report.RunningCDP[1].Browser != "Chrome/144.0.0.0" {
		t.Fatalf("unexpected runningCDP[1]: %+v", report.RunningCDP[1])
	}
	if report.Env["PEBBLE_BROWSER_AUTO_CONNECT"] != "1" {
		t.Fatalf("expected PEBBLE_BROWSER_AUTO_CONNECT in env, got %+v", report.Env)
	}
	if report.Env["PEBBLE_BROWSER_CDP"] != "ws://127.0.0.1:9222/devtools/browser/test" {
		t.Fatalf("expected PEBBLE_BROWSER_CDP in env, got %+v", report.Env)
	}

	var textOut, textErr bytes.Buffer
	code = runBrowserMain(context.Background(), []string{"doctor"}, &textOut, &textErr)
	if code != 0 || textErr.Len() != 0 {
		t.Fatalf("doctor text failed: code=%d out=%q err=%q", code, textOut.String(), textErr.String())
	}
	text := textOut.String()
	for _, want := range []string{
		"Running CDP:",
		"http://127.0.0.1:9222",
		"ws://127.0.0.1:9333/devtools/browser/ws-only-id",
		"wsOnly=true",
		"PEBBLE_BROWSER_AUTO_CONNECT=1",
		"PEBBLE_BROWSER_CDP=ws://127.0.0.1:9222/devtools/browser/test",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("doctor text missing %q:\n%s", want, text)
		}
	}
}

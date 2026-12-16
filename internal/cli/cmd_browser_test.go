package cli

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
)

func TestParseBrowserCLIFlagsBeforeAndAfterSubcommand(t *testing.T) {
	cfg1, help1, err := parseBrowserCLI([]string{"--session", "s1", "--auto-connect", "--pin-tab", "open", "https://example.com"})
	tbFailIf(t, err != nil || help1, "parseBrowserCLI(before): err=%v help=%v", err, help1)
	tbFailIf(t, cfg1.sub != "open" || cfg1.opts.Session != "s1" || !cfg1.opts.AutoConnect || !cfg1.opts.PinTab || len(cfg1.subArgs) != 1 || cfg1.subArgs[0] != "https://example.com", "unexpected cfg1: %+v", cfg1)
	cfg2, help2, err := parseBrowserCLI([]string{"snapshot", "-i", "-c", "--session=s2", "--headed", "--json"})
	tbFailIf(t, err != nil || help2, "parseBrowserCLI(after): err=%v help=%v", err, help2)
	tbFailIf(t, cfg2.sub != "snapshot" || cfg2.opts.Session != "s2" || !cfg2.opts.Headed || !cfg2.jsonOut || len(cfg2.subArgs) != 2, "unexpected cfg2: %+v", cfg2)
}

func TestBrowserCLIHelpAndPositionalHelp(t *testing.T) {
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

package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestParseBrowserCLIFlagsBeforeAndAfterSubcommand(t *testing.T) {
	cfg1, help1, err := parseBrowserCLI([]string{"--session", "s1", "--auto-connect", "--pin-tab", "open", "https://example.com"})
	if err != nil || help1 {
		t.Fatalf("parseBrowserCLI(before): err=%v help=%v", err, help1)
	}
	if cfg1.sub != "open" || cfg1.opts.Session != "s1" || !cfg1.opts.AutoConnect || !cfg1.opts.PinTab || len(cfg1.subArgs) != 1 || cfg1.subArgs[0] != "https://example.com" {
		t.Fatalf("unexpected cfg1: %+v", cfg1)
	}

	cfg2, help2, err := parseBrowserCLI([]string{"snapshot", "-i", "-c", "--session=s2", "--headed", "--json"})
	if err != nil || help2 {
		t.Fatalf("parseBrowserCLI(after): err=%v help=%v", err, help2)
	}
	if cfg2.sub != "snapshot" || cfg2.opts.Session != "s2" || !cfg2.opts.Headed || !cfg2.jsonOut || len(cfg2.subArgs) != 2 {
		t.Fatalf("unexpected cfg2: %+v", cfg2)
	}
}

func TestRunBrowserMainHelpAndSessions(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := runBrowserMain(context.Background(), []string{"--help"}, &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "pebble browser") {
		t.Fatalf("help failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	t.Setenv("PEBBLE_BROWSER_STATE_DIR", t.TempDir())
	out.Reset()
	errBuf.Reset()
	code = runBrowserMain(context.Background(), []string{"sessions"}, &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), `"sessions"`) {
		t.Fatalf("sessions failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
}

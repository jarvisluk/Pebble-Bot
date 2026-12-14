package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestParseGUICLIFlagsBeforeAndAfterSubcommand(t *testing.T) {
	cfg1, help1, err := parseGUICLI([]string{"--session", "g1", "--json", "snapshot", "--app", "Calculator", "-i", "-c"})
	if err != nil || help1 {
		t.Fatalf("parseGUICLI(before): err=%v help=%v", err, help1)
	}
	if cfg1.sub != "snapshot" || cfg1.session != "g1" || !cfg1.jsonOut || len(cfg1.subArgs) != 4 {
		t.Fatalf("unexpected cfg1: %+v", cfg1)
	}

	cfg2, help2, err := parseGUICLI([]string{"click", "@e3", "--session=g2"})
	if err != nil || help2 {
		t.Fatalf("parseGUICLI(after): err=%v help=%v", err, help2)
	}
	if cfg2.sub != "click" || cfg2.session != "g2" || len(cfg2.subArgs) != 1 || cfg2.subArgs[0] != "@e3" {
		t.Fatalf("unexpected cfg2: %+v", cfg2)
	}
}

func TestRunGUIMainHelp(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := runGUIMain(context.Background(), []string{"--help"}, &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "pebble gui") {
		t.Fatalf("help failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
}

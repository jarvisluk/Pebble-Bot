package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestParseGUICLIFlagsBeforeAndAfterSubcommand(t *testing.T) {
	t.Parallel()
	cfg1, help1, err := parseGUICLI([]string{"--session", "g1", "--json", "snapshot", "--app", "Calculator", "-i", "-c"})
	tbFailIf(t, err != nil || help1, "parseGUICLI(before): err=%v help=%v", err, help1)
	tbFailIf(t, cfg1.sub != "snapshot" || cfg1.session != "g1" || !cfg1.jsonOut || len(cfg1.subArgs) != 4, "unexpected cfg1: %+v", cfg1)
	cfg2, help2, err := parseGUICLI([]string{"click", "@e3", "--session=g2"})
	tbFailIf(t, err != nil || help2, "parseGUICLI(after): err=%v help=%v", err, help2)
	tbFailIf(t, cfg2.sub != "click" || cfg2.session != "g2" || len(cfg2.subArgs) != 1 || cfg2.subArgs[0] != "@e3", "unexpected cfg2: %+v", cfg2)
}
func TestRunGUIMainHelp(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	if code := runGUIMain(context.Background(), []string{"--help"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "pebble gui") {
		t.Fatalf("help failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
}

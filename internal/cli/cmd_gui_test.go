package cli

import (
	"bot-hub/internal/desktop"
	"bytes"
	"context"
	"encoding/json"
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

func TestParseGUIClickArgs(t *testing.T) {
	t.Parallel()
	target, opts, err := parseGUIClickArgs([]string{
		"420,310",
		"--coord-space", "screenshot_pixel",
		"--app", "Google Chrome",
		"--window-id", "w-99",
		"--image-width", "2560",
		"--image-height", "1600",
		"--no-focus",
	}, 1)
	tbFailIf(t, err != nil, "parseGUIClickArgs failed: %v", err)
	tbFailIf(t, target != "420,310", "target=%q", target)
	tbFailIf(t, opts.ClickCount != 1 || opts.CoordSpace != "screenshot_pixel" || opts.App != "Google Chrome" || opts.WindowID != 99 || opts.ImageWidth != 2560 || opts.ImageHeight != 1600, "unexpected opts: %+v", opts)
	tbFailIf(t, opts.FocusBeforeClick == nil || *opts.FocusBeforeClick, "expected FocusBeforeClick=false, got %v", opts.FocusBeforeClick)

	// Negative multi-monitor coordinates and = flag syntax with default focus enabled.
	target2, opts2, err := parseGUIClickArgs([]string{
		"--coord-space=window_logical",
		"--app=Safari",
		"--window-id=17",
		"--image-width=1440",
		"--image-height=900",
		"-200,150",
	}, 2)
	tbFailIf(t, err != nil, "parseGUIClickArgs(=) failed: %v", err)
	tbFailIf(t, target2 != "-200,150" || opts2.ClickCount != 2 || opts2.CoordSpace != "window_logical" || opts2.App != "Safari" || opts2.WindowID != 17 || opts2.ImageWidth != 1440 || opts2.ImageHeight != 900 || opts2.FocusBeforeClick != nil, "unexpected target2/opts2: %q %+v", target2, opts2)

	if _, _, err := parseGUIClickArgs([]string{"10,20", "--coord-space", "bogus"}, 1); err == nil {
		t.Fatal("expected error for invalid --coord-space")
	}
	if _, _, err := parseGUIClickArgs([]string{"--app", "Safari"}, 1); err == nil {
		t.Fatal("expected error when click target is missing")
	}
}

func TestParseGUIFocusArgs(t *testing.T) {
	t.Parallel()
	app, pid, wid, err := parseGUIFocusArgs([]string{"--app", "Chrome", "--pid", "1234", "--window-id", "w-42"})
	tbFailIf(t, err != nil || app != "Chrome" || pid != 1234 || wid != 42, "unexpected focus args: app=%q pid=%d wid=%d err=%v", app, pid, wid, err)

	app2, pid2, wid2, err := parseGUIFocusArgs([]string{"Safari"})
	tbFailIf(t, err != nil || app2 != "Safari" || pid2 != 0 || wid2 != 0, "unexpected positional focus args: app=%q pid=%d wid=%d err=%v", app2, pid2, wid2, err)

	if _, _, _, err := parseGUIFocusArgs(nil); err == nil {
		t.Fatal("expected error when focus has no target flags")
	}
}

func TestRunGUIMainHelp(t *testing.T) {
	t.Parallel()
	var out, errBuf bytes.Buffer
	if code := runGUIMain(context.Background(), []string{"--help"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "pebble gui") {
		t.Fatalf("help failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	for _, want := range []string{"focus [--app <App>]", "--coord-space", "--image-width", "--image-height", "--no-focus"} {
		tbFailIf(t, !strings.Contains(out.String(), want), "gui usage missing %q:\n%s", want, out.String())
	}
}

func TestRunGUIMainClickAndFocusDispatch(t *testing.T) {
	prevClick := desktop.AXClickWithOptions
	prevFocus := desktop.AXFocusWindow
	t.Cleanup(func() {
		desktop.AXClickWithOptions = prevClick
		desktop.AXFocusWindow = prevFocus
	})

	var gotSession, gotTarget string
	var gotOpts desktop.AXClickOptions
	desktop.AXClickWithOptions = func(_ context.Context, _, session, target string, opts desktop.AXClickOptions) error {
		gotSession, gotTarget, gotOpts = session, target, opts
		return nil
	}
	var gotFocusApp string
	var gotFocusPID int
	var gotFocusWID uint32
	desktop.AXFocusWindow = func(_ context.Context, app string, pid int, windowID uint32) error {
		gotFocusApp, gotFocusPID, gotFocusWID = app, pid, windowID
		return nil
	}

	var out, errBuf bytes.Buffer
	code := runGUIMain(context.Background(), []string{
		"--session", "s1", "dblclick", "500,300",
		"--coord-space", "screenshot_pixel",
		"--app", "Google Chrome",
		"--window-id", "77",
		"--image-width", "1920",
		"--image-height", "1080",
		"--no-focus",
	}, &out, &errBuf)
	tbFailIf(t, code != 0, "dblclick failed: code=%d err=%q", code, errBuf.String())
	tbFailIf(t, gotSession != "s1" || gotTarget != "500,300" || gotOpts.ClickCount != 2 || gotOpts.CoordSpace != "screenshot_pixel" || gotOpts.App != "Google Chrome" || gotOpts.WindowID != 77 || gotOpts.ImageWidth != 1920 || gotOpts.ImageHeight != 1080 || gotOpts.FocusBeforeClick == nil || *gotOpts.FocusBeforeClick, "unexpected click dispatch: sess=%q target=%q opts=%+v", gotSession, gotTarget, gotOpts)

	var clickResp map[string]any
	tbFailIf(t, json.Unmarshal(out.Bytes(), &clickResp) != nil || clickResp["action"] != "dblclick" || clickResp["coordSpace"] != "screenshot_pixel", "unexpected click JSON: %s", out.String())

	out.Reset()
	errBuf.Reset()
	code = runGUIMain(context.Background(), []string{"focus", "--app", "Safari", "--pid", "88", "--window-id", "w-12"}, &out, &errBuf)
	tbFailIf(t, code != 0, "focus failed: code=%d err=%q", code, errBuf.String())
	tbFailIf(t, gotFocusApp != "Safari" || gotFocusPID != 88 || gotFocusWID != 12, "unexpected focus dispatch: app=%q pid=%d wid=%d", gotFocusApp, gotFocusPID, gotFocusWID)
}

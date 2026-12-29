package cli

import (
	"bot-hub/internal/desktop"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

type guiCLIConfig struct {
	session string
	jsonOut bool
	sub     string
	subArgs []string
}

func guiUsageText() string {
	return `Usage:
  pebble gui [global-flags] <subcommand> [args...]
Global flags (accepted before or after subcommand):
  --session <name>       Session name for @eN snapshot refs (default: PEBBLE_GUI_SESSION or "default")
  --json                 Emit structured JSON output
Subcommands:
  apps                                          List running GUI applications
  windows [--app <App>]                         List visible desktop windows
  launch <App> [--cdp <port>]                   Launch an app (optionally with CDP debugging port)
  close-app <App>                               Gracefully close a running app
  focus [--app <App>] [--pid N] [--window-id N] Activate and focus an app or window
  snapshot [--app <App>] [--pid N] [--window-id N] [-i] [-c] [--max-depth N] [--max-nodes N]
                                                Capture compact native OS accessibility tree with @eN refs
  click <@eN | x,y> [--coord-space <logical|window_logical|screenshot_pixel>] [--app <App>] [--window-id N] [--image-width N] [--image-height N] [--no-focus]
                                                Headless AXPress on @eN or pointer click with HiDPI mapping
  dblclick <@eN | x,y> [--coord-space <logical|window_logical|screenshot_pixel>] [--app <App>] [--window-id N] [--image-width N] [--image-height N] [--no-focus]
                                                Double-click @eN or coordinate with HiDPI mapping
  set-value <@eN> <value>                       Headless AXValue write without stealing focus
  type [@eN] <text>                             Focus element (if given) and type Unicode text
  press <key-combo>                             Press key or shortcut (e.g. Enter, Command+c, Control+a)
  scroll [@eN | x,y] [up|down|left|right] [amount] [--dx N --dy N]
                                                Scroll at target or screen center
  screenshot [--app <App>] [--window-id N] [out.png] [--out path]
                                                Capture window or screen PNG`
}
func parseGUICLI(args []string) (*guiCLIConfig, bool, error) {
	cfg := &guiCLIConfig{}
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i+1:]...)
			break
		}
		if a == "-h" || a == "--help" || a == "help" {
			if cfg.sub == "" && len(rest) == 0 {
				return cfg, true, nil
			}
			rest = append(rest, a)
			continue
		}
		switch {
		case a == "--session" || a == "-s":
			if i+1 >= len(args) {
				return nil, false, fmt.Errorf("%s requires a value", a)
			}
			i++
			cfg.session = args[i]
		case strings.HasPrefix(a, "--session="):
			cfg.session = strings.TrimPrefix(a, "--session=")
		case a == "--json":
			cfg.jsonOut = true
		default:
			rest = append(rest, a)
		}
	}
	if len(rest) == 0 {
		return cfg, true, nil
	}
	cfg.sub, cfg.subArgs = strings.ToLower(strings.TrimSpace(rest[0])), rest[1:]
	return cfg, false, nil
}
func parseGUIClickArgs(args []string, clickCount int) (string, desktop.AXClickOptions, error) {
	opts := desktop.AXClickOptions{ClickCount: clickCount}
	var target string
	parseUint32 := func(flag, raw string) (uint32, error) {
		v, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(raw), "w-"), 10, 32)
		if err != nil {
			return 0, fmt.Errorf("invalid %s %q: %w", flag, raw, err)
		}
		return uint32(v), nil
	}
	parsePositiveInt := func(flag, raw string) (int, error) {
		v, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || v <= 0 {
			return 0, fmt.Errorf("invalid %s %q (expected positive integer)", flag, raw)
		}
		return v, nil
	}
	setCoordSpace := func(raw string) error {
		cs := strings.ToLower(strings.TrimSpace(raw))
		switch cs {
		case "logical", "window_logical", "screenshot_pixel":
			opts.CoordSpace = cs
			return nil
		default:
			return fmt.Errorf("invalid --coord-space %q (expected logical, window_logical, or screenshot_pixel)", raw)
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if i+1 < len(args) && target == "" {
				target = args[i+1]
				if i+2 < len(args) {
					return "", opts, fmt.Errorf("unexpected argument %q", args[i+2])
				}
			}
			break
		}
		switch {
		case a == "--coord-space":
			if i+1 >= len(args) {
				return "", opts, fmt.Errorf("--coord-space requires a value")
			}
			i++
			if err := setCoordSpace(args[i]); err != nil {
				return "", opts, err
			}
		case strings.HasPrefix(a, "--coord-space="):
			if err := setCoordSpace(strings.TrimPrefix(a, "--coord-space=")); err != nil {
				return "", opts, err
			}
		case a == "--app":
			if i+1 >= len(args) {
				return "", opts, fmt.Errorf("--app requires a value")
			}
			i++
			opts.App = args[i]
		case strings.HasPrefix(a, "--app="):
			opts.App = strings.TrimPrefix(a, "--app=")
		case a == "--window-id":
			if i+1 >= len(args) {
				return "", opts, fmt.Errorf("--window-id requires a value")
			}
			i++
			v, err := parseUint32("--window-id", args[i])
			if err != nil {
				return "", opts, err
			}
			opts.WindowID = v
		case strings.HasPrefix(a, "--window-id="):
			v, err := parseUint32("--window-id", strings.TrimPrefix(a, "--window-id="))
			if err != nil {
				return "", opts, err
			}
			opts.WindowID = v
		case a == "--image-width":
			if i+1 >= len(args) {
				return "", opts, fmt.Errorf("--image-width requires a value")
			}
			i++
			v, err := parsePositiveInt("--image-width", args[i])
			if err != nil {
				return "", opts, err
			}
			opts.ImageWidth = v
		case strings.HasPrefix(a, "--image-width="):
			v, err := parsePositiveInt("--image-width", strings.TrimPrefix(a, "--image-width="))
			if err != nil {
				return "", opts, err
			}
			opts.ImageWidth = v
		case a == "--image-height":
			if i+1 >= len(args) {
				return "", opts, fmt.Errorf("--image-height requires a value")
			}
			i++
			v, err := parsePositiveInt("--image-height", args[i])
			if err != nil {
				return "", opts, err
			}
			opts.ImageHeight = v
		case strings.HasPrefix(a, "--image-height="):
			v, err := parsePositiveInt("--image-height", strings.TrimPrefix(a, "--image-height="))
			if err != nil {
				return "", opts, err
			}
			opts.ImageHeight = v
		case a == "--no-focus":
			noFocus := false
			opts.FocusBeforeClick = &noFocus
		case !strings.HasPrefix(a, "-") || strings.Contains(a, ","):
			if target != "" {
				return "", opts, fmt.Errorf("unexpected argument %q", a)
			}
			target = a
		default:
			return "", opts, fmt.Errorf("unknown flag %q", a)
		}
	}
	if target == "" {
		action := "click"
		if clickCount == 2 {
			action = "dblclick"
		}
		return "", opts, fmt.Errorf("usage: pebble gui %s <@eN | x,y> [--coord-space <logical|window_logical|screenshot_pixel>] [--app <App>] [--window-id N] [--image-width N] [--image-height N] [--no-focus]", action)
	}
	return target, opts, nil
}

func parseGUIFocusArgs(args []string) (app string, pid int, windowID uint32, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--app":
			if i+1 >= len(args) {
				return "", 0, 0, fmt.Errorf("--app requires a value")
			}
			i++
			app = args[i]
		case strings.HasPrefix(a, "--app="):
			app = strings.TrimPrefix(a, "--app=")
		case a == "--pid":
			if i+1 >= len(args) {
				return "", 0, 0, fmt.Errorf("--pid requires a value")
			}
			i++
			v, perr := strconv.Atoi(strings.TrimSpace(args[i]))
			if perr != nil || v <= 0 {
				return "", 0, 0, fmt.Errorf("invalid --pid %q", args[i])
			}
			pid = v
		case strings.HasPrefix(a, "--pid="):
			raw := strings.TrimPrefix(a, "--pid=")
			v, perr := strconv.Atoi(strings.TrimSpace(raw))
			if perr != nil || v <= 0 {
				return "", 0, 0, fmt.Errorf("invalid --pid %q", raw)
			}
			pid = v
		case a == "--window-id":
			if i+1 >= len(args) {
				return "", 0, 0, fmt.Errorf("--window-id requires a value")
			}
			i++
			v, perr := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(args[i]), "w-"), 10, 32)
			if perr != nil {
				return "", 0, 0, fmt.Errorf("invalid --window-id %q", args[i])
			}
			windowID = uint32(v)
		case strings.HasPrefix(a, "--window-id="):
			raw := strings.TrimPrefix(a, "--window-id=")
			v, perr := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(raw), "w-"), 10, 32)
			if perr != nil {
				return "", 0, 0, fmt.Errorf("invalid --window-id %q", raw)
			}
			windowID = uint32(v)
		case !strings.HasPrefix(a, "-") && app == "":
			app = a
		default:
			return "", 0, 0, fmt.Errorf("unknown argument %q", a)
		}
	}
	if app == "" && pid == 0 && windowID == 0 {
		return "", 0, 0, fmt.Errorf("usage: pebble gui focus [--app <App>] [--pid N] [--window-id N]")
	}
	return app, pid, windowID, nil
}

func runGUIMain(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	cfg, showHelp, err := parseGUICLI(args)
	if err != nil {
		fmt.Fprintf(stderr, "gui error: %v\n", err)
		return 2
	}
	if showHelp {
		fmt.Fprintln(stdout, guiUsageText())
		return 0
	}
	writeJSON := func(v any) int {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(v); err != nil {
			fmt.Fprintf(stderr, "gui output error: %v\n", err)
			return 1
		}
		return 0
	}
	fail := func(err error) int {
		if cfg.jsonOut {
			_ = json.NewEncoder(stdout).Encode(map[string]any{"ok": false, "error": err.Error()})
		} else {
			fmt.Fprintf(stderr, "gui %s: %v\n", cfg.sub, err)
		}
		return 1
	}
	switch cfg.sub {
	case "apps", "list-apps":
		apps, err := desktop.AXListApps(ctx)
		if err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"apps": apps})
	case "windows", "list-windows":
		appFilter := ""
		for i := 0; i < len(cfg.subArgs); i++ {
			a := cfg.subArgs[i]
			switch {
			case a == "--app" && i+1 < len(cfg.subArgs):
				i++
				appFilter = cfg.subArgs[i]
			case strings.HasPrefix(a, "--app="):
				appFilter = strings.TrimPrefix(a, "--app=")
			case !strings.HasPrefix(a, "-") && appFilter == "":
				appFilter = a
			}
		}
		wins, err := desktop.AXListWindows(ctx, appFilter)
		if err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"windows": wins})
	case "launch":
		var app string
		var cdpPort int
		for i := 0; i < len(cfg.subArgs); i++ {
			a := cfg.subArgs[i]
			switch {
			case a == "--cdp" && i+1 < len(cfg.subArgs):
				i++
				cdpPort, _ = strconv.Atoi(cfg.subArgs[i])
			case a == "--cdp":
				cdpPort = 9222
			case strings.HasPrefix(a, "--cdp="):
				cdpPort, _ = strconv.Atoi(strings.TrimPrefix(a, "--cdp="))
			case a == "--app" && i+1 < len(cfg.subArgs):
				i++
				app = cfg.subArgs[i]
			case !strings.HasPrefix(a, "-") && app == "":
				app = a
			}
		}
		if app == "" {
			return fail(fmt.Errorf("usage: pebble gui launch <App> [--cdp <port>]"))
		}
		if err := desktop.AXLaunchApp(ctx, app, cdpPort); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "launch", "app": app, "cdpPort": cdpPort})
	case "close-app", "quit":
		app := ""
		for i := 0; i < len(cfg.subArgs); i++ {
			if a := cfg.subArgs[i]; a == "--app" && i+1 < len(cfg.subArgs) {
				i++
				app = cfg.subArgs[i]
			} else if !strings.HasPrefix(a, "-") && app == "" {
				app = a
			}
		}
		if app == "" {
			return fail(fmt.Errorf("usage: pebble gui close-app <App>"))
		}
		if err := desktop.AXCloseApp(ctx, app); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "close-app", "app": app})
	case "focus":
		app, pid, windowID, err := parseGUIFocusArgs(cfg.subArgs)
		if err != nil {
			return fail(err)
		}
		if err := desktop.AXFocusWindow(ctx, app, pid, windowID); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "focus", "app": app, "pid": pid, "windowId": windowID})
	case "snapshot", "snap":
		var opts desktop.AXSnapshotOptions
		for i := 0; i < len(cfg.subArgs); i++ {
			a := cfg.subArgs[i]
			switch {
			case a == "--app" && i+1 < len(cfg.subArgs):
				i++
				opts.App = cfg.subArgs[i]
			case strings.HasPrefix(a, "--app="):
				opts.App = strings.TrimPrefix(a, "--app=")
			case a == "--pid" && i+1 < len(cfg.subArgs):
				i++
				opts.PID, _ = strconv.Atoi(cfg.subArgs[i])
			case strings.HasPrefix(a, "--pid="):
				opts.PID, _ = strconv.Atoi(strings.TrimPrefix(a, "--pid="))
			case a == "--window-id" && i+1 < len(cfg.subArgs):
				i++
				v, _ := strconv.ParseUint(strings.TrimPrefix(cfg.subArgs[i], "w-"), 10, 32)
				opts.WindowID = uint32(v)
			case strings.HasPrefix(a, "--window-id="):
				v, _ := strconv.ParseUint(strings.TrimPrefix(strings.TrimPrefix(a, "--window-id="), "w-"), 10, 32)
				opts.WindowID = uint32(v)
			case a == "-i" || a == "--interactive":
				opts.InteractiveOnly = true
			case a == "-c" || a == "--compact":
				opts.Compact = true
			case a == "-ic" || a == "-ci":
				opts.InteractiveOnly, opts.Compact = true, true
			case a == "--max-depth" && i+1 < len(cfg.subArgs):
				i++
				opts.MaxDepth, _ = strconv.Atoi(cfg.subArgs[i])
			case a == "--max-nodes" && i+1 < len(cfg.subArgs):
				i++
				opts.MaxNodes, _ = strconv.Atoi(cfg.subArgs[i])
			}
		}
		res, err := desktop.AXSnapshot(ctx, cfg.session, opts)
		if err != nil {
			return fail(err)
		}
		if cfg.jsonOut {
			return writeJSON(res)
		}
		fmt.Fprintln(stdout, res.Tree)
		return 0
	case "click":
		target, opts, err := parseGUIClickArgs(cfg.subArgs, 1)
		if err != nil {
			return fail(err)
		}
		if err := desktop.AXClickWithOptions(ctx, "", cfg.session, target, opts); err != nil {
			return fail(err)
		}
		out := map[string]any{"ok": true, "action": "click", "target": target}
		if opts.CoordSpace != "" {
			out["coordSpace"] = opts.CoordSpace
		}
		return writeJSON(out)
	case "dblclick", "double-click":
		target, opts, err := parseGUIClickArgs(cfg.subArgs, 2)
		if err != nil {
			return fail(err)
		}
		if err := desktop.AXClickWithOptions(ctx, "", cfg.session, target, opts); err != nil {
			return fail(err)
		}
		out := map[string]any{"ok": true, "action": "dblclick", "target": target}
		if opts.CoordSpace != "" {
			out["coordSpace"] = opts.CoordSpace
		}
		return writeJSON(out)
	case "set-value", "fill":
		if len(cfg.subArgs) < 2 {
			return fail(fmt.Errorf("usage: pebble gui set-value <@eN> <value>"))
		}
		val := strings.Join(cfg.subArgs[1:], " ")
		if err := desktop.AXSetValue(ctx, "", cfg.session, cfg.subArgs[0], val); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "set-value", "target": cfg.subArgs[0]})
	case "type":
		if len(cfg.subArgs) < 1 {
			return fail(fmt.Errorf("usage: pebble gui type [@eN] <text>"))
		}
		target, text := "", cfg.subArgs[0]
		if len(cfg.subArgs) >= 2 && (strings.HasPrefix(cfg.subArgs[0], "@") || strings.HasPrefix(cfg.subArgs[0], "e")) {
			target, text = cfg.subArgs[0], strings.Join(cfg.subArgs[1:], " ")
		} else if len(cfg.subArgs) >= 2 {
			text = strings.Join(cfg.subArgs, " ")
		}
		if err := desktop.AXTypeText(ctx, "", cfg.session, target, text); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "type", "target": target})
	case "press", "key":
		if len(cfg.subArgs) < 1 {
			return fail(fmt.Errorf("usage: pebble gui press <key-combo>"))
		}
		if err := desktop.AXPressKey(ctx, cfg.subArgs[0]); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "press", "key": cfg.subArgs[0]})
	case "scroll":
		var dx, dy int
		var pos []string
		for i := 0; i < len(cfg.subArgs); i++ {
			a := cfg.subArgs[i]
			switch {
			case a == "--dx" && i+1 < len(cfg.subArgs):
				i++
				dx, _ = strconv.Atoi(cfg.subArgs[i])
			case a == "--dy" && i+1 < len(cfg.subArgs):
				i++
				dy, _ = strconv.Atoi(cfg.subArgs[i])
			default:
				pos = append(pos, a)
			}
		}
		target := ""
		if len(pos) > 0 && (strings.HasPrefix(pos[0], "@") || strings.Contains(pos[0], ",")) {
			target, pos = pos[0], pos[1:]
		}
		if dx == 0 && dy == 0 && len(pos) > 0 {
			amt := 300
			if len(pos) >= 2 {
				if v, err := strconv.Atoi(pos[1]); err == nil {
					amt = v
				}
			}
			switch strings.ToLower(pos[0]) {
			case "down":
				dy = amt
			case "up":
				dy = -amt
			case "right":
				dx = amt
			case "left":
				dx = -amt
			default:
				if v, err := strconv.Atoi(pos[0]); err == nil {
					dy = v
				}
			}
		}
		if dx == 0 && dy == 0 {
			dy = 300
		}
		if err := desktop.AXScroll(ctx, "", cfg.session, target, dx, dy); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "scroll", "target": target, "dx": dx, "dy": dy})
	case "screenshot", "shot":
		var app, outPath string
		var windowID uint32
		for i := 0; i < len(cfg.subArgs); i++ {
			a := cfg.subArgs[i]
			switch {
			case a == "--app" && i+1 < len(cfg.subArgs):
				i++
				app = cfg.subArgs[i]
			case strings.HasPrefix(a, "--app="):
				app = strings.TrimPrefix(a, "--app=")
			case a == "--window-id" && i+1 < len(cfg.subArgs):
				i++
				v, _ := strconv.ParseUint(strings.TrimPrefix(cfg.subArgs[i], "w-"), 10, 32)
				windowID = uint32(v)
			case strings.HasPrefix(a, "--window-id="):
				v, _ := strconv.ParseUint(strings.TrimPrefix(strings.TrimPrefix(a, "--window-id="), "w-"), 10, 32)
				windowID = uint32(v)
			case (a == "--out" || a == "-o") && i+1 < len(cfg.subArgs):
				i++
				outPath = cfg.subArgs[i]
			case strings.HasPrefix(a, "--out="):
				outPath = strings.TrimPrefix(a, "--out=")
			case !strings.HasPrefix(a, "-") && outPath == "":
				outPath = a
			}
		}
		res, err := desktop.AXScreenshot(ctx, app, windowID, outPath)
		if err != nil {
			return fail(err)
		}
		return writeJSON(res)
	default:
		return fail(fmt.Errorf("unknown gui subcommand %q (run 'pebble gui --help')", cfg.sub))
	}
}

package cli

import (
	"bot-hub/internal/browser"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

type browserCLIConfig struct {
	opts    browser.Options
	jsonOut bool
	sub     string
	subArgs []string
}

func browserUsageText() string {
	return `Usage:
  pebble browser [global-flags] <subcommand> [args...]

Global flags (accepted before or after subcommand):
  --session <name>       Session name (default: PEBBLE_BROWSER_SESSION / AGENT_BROWSER_SESSION / "default")
  --profile <dir>        Persistent browser user-data-dir (default: PEBBLE_BROWSER_PROFILE)
  --headed               Launch visible browser window instead of headless
  --auto-connect         Attach to an already-running Chromium/Chrome/Edge with remote debugging
  --cdp <port-or-url>    Connect to an explicit CDP port or endpoint
  --pin-tab              Pin session to a single tab
  --json                 Emit structured JSON output

Subcommands:
  open <url>                                    Navigate to URL (launches/connects session if needed)
  snapshot [-i] [-c] [--max-nodes N]            Compact accessibility tree with @eN refs
  click <ref-or-selector>                       Click element
  dblclick <ref-or-selector>                    Double-click element
  hover <ref-or-selector>                       Hover over element
  fill <ref-or-selector> <value>                Set input/textarea value (React/Vue compatible)
  type [ref-or-selector] <text>                 Insert text into focused or target element
  press <key-combo>                             Press key or combo (e.g. Enter, Control+a, Meta+l)
  scroll [up|down|left|right] [amount] [--x N --y N --dx N --dy N] Scroll page
  get <url|title|text|html> [ref-or-selector]   Read page or element metadata/content
  eval <js-expression>                          Evaluate JavaScript expression
  screenshot [out.png] [--out path] [--full]    Capture PNG screenshot
  wait [ms] [--ms N] [--selector CSS] [--text S] [--timeout SEC] Wait for time, selector, or text
  tab [list|new [url]|switch <id|idx>|close [id]] Manage browser tabs
  close [--all]                                 Close active browser session (or all sessions)
  sessions                                      List persisted browser sessions`
}
func parseBrowserCLI(args []string) (*browserCLIConfig, bool, error) {
	cfg := &browserCLIConfig{}
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i+1:]...)
			break
		}
		if a == "-h" || a == "--help" {
			return cfg, true, nil
		}
		if a == "help" && len(rest) == 0 {
			return cfg, true, nil
		}
		switch {
		case a == "--session" || a == "-s":
			if i+1 >= len(args) {
				return nil, false, fmt.Errorf("%s requires a value", a)
			}
			i++
			cfg.opts.Session = args[i]
		case strings.HasPrefix(a, "--session="):
			cfg.opts.Session = strings.TrimPrefix(a, "--session=")
		case a == "--profile":
			if i+1 >= len(args) {
				return nil, false, fmt.Errorf("%s requires a value", a)
			}
			i++
			cfg.opts.Profile = args[i]
		case strings.HasPrefix(a, "--profile="):
			cfg.opts.Profile = strings.TrimPrefix(a, "--profile=")
		case a == "--cdp":
			if i+1 >= len(args) {
				return nil, false, fmt.Errorf("%s requires a value", a)
			}
			i++
			cfg.opts.CDPEndpoint = args[i]
		case strings.HasPrefix(a, "--cdp="):
			cfg.opts.CDPEndpoint = strings.TrimPrefix(a, "--cdp=")
		case a == "--headed":
			cfg.opts.Headed = true
		case a == "--auto-connect":
			cfg.opts.AutoConnect = true
		case a == "--pin-tab":
			cfg.opts.PinTab = true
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
func runBrowserMain(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	cfg, showHelp, err := parseBrowserCLI(args)
	if err != nil {
		fmt.Fprintf(stderr, "browser error: %v\n", err)
		return 2
	}
	if showHelp {
		fmt.Fprintln(stdout, browserUsageText())
		return 0
	}
	opts := browser.ResolveOptions(cfg.opts)
	writeJSON := func(v any) int {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(v); err != nil {
			fmt.Fprintf(stderr, "browser output error: %v\n", err)
			return 1
		}
		return 0
	}
	fail := func(err error) int {
		if cfg.jsonOut {
			_ = json.NewEncoder(stdout).Encode(map[string]any{"ok": false, "error": err.Error()})
		} else {
			fmt.Fprintf(stderr, "browser %s: %v\n", cfg.sub, err)
		}
		return 1
	}
	switch cfg.sub {
	case "open", "goto", "navigate":
		if len(cfg.subArgs) < 1 {
			return fail(fmt.Errorf("usage: pebble browser open <url>"))
		}
		targetURL := strings.TrimSpace(cfg.subArgs[0])
		if targetURL == "" || strings.HasPrefix(targetURL, "-") {
			return fail(fmt.Errorf("invalid URL or unknown flag %q (usage: pebble browser open <url>)", cfg.subArgs[0]))
		}
		for _, extra := range cfg.subArgs[1:] {
			if strings.HasPrefix(strings.TrimSpace(extra), "-") {
				return fail(fmt.Errorf("unknown flag %q (usage: pebble browser open <url>)", extra))
			}
		}
		res, err := browser.Open(ctx, opts, targetURL)
		if err != nil {
			return fail(err)
		}
		return writeJSON(res)
	case "snapshot", "snap":
		var sopts browser.SnapshotOptions
		for i := 0; i < len(cfg.subArgs); i++ {
			a := cfg.subArgs[i]
			switch {
			case a == "-i" || a == "--interactive":
				sopts.InteractiveOnly = true
			case a == "-c" || a == "--compact":
				sopts.Compact = true
			case a == "-ic" || a == "-ci":
				sopts.InteractiveOnly, sopts.Compact = true, true
			case a == "--max-nodes" && i+1 < len(cfg.subArgs):
				i++
				n, _ := strconv.Atoi(cfg.subArgs[i])
				sopts.MaxNodes = n
			case strings.HasPrefix(a, "--max-nodes="):
				n, _ := strconv.Atoi(strings.TrimPrefix(a, "--max-nodes="))
				sopts.MaxNodes = n
			}
		}
		res, err := browser.Snapshot(ctx, opts, sopts)
		if err != nil {
			return fail(err)
		}
		if cfg.jsonOut {
			return writeJSON(res)
		}
		fmt.Fprintln(stdout, res.Tree)
		return 0
	case "click":
		if len(cfg.subArgs) < 1 {
			return fail(fmt.Errorf("usage: pebble browser click <ref-or-selector>"))
		}
		if err := browser.Click(ctx, opts, cfg.subArgs[0], 1); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "click", "target": cfg.subArgs[0]})
	case "dblclick", "double-click":
		if len(cfg.subArgs) < 1 {
			return fail(fmt.Errorf("usage: pebble browser dblclick <ref-or-selector>"))
		}
		if err := browser.Click(ctx, opts, cfg.subArgs[0], 2); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "dblclick", "target": cfg.subArgs[0]})
	case "hover":
		if len(cfg.subArgs) < 1 {
			return fail(fmt.Errorf("usage: pebble browser hover <ref-or-selector>"))
		}
		if err := browser.Hover(ctx, opts, cfg.subArgs[0]); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "hover", "target": cfg.subArgs[0]})
	case "fill":
		if len(cfg.subArgs) < 2 {
			return fail(fmt.Errorf("usage: pebble browser fill <ref-or-selector> <value>"))
		}
		val := strings.Join(cfg.subArgs[1:], " ")
		if err := browser.Fill(ctx, opts, cfg.subArgs[0], val); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "fill", "target": cfg.subArgs[0]})
	case "type":
		if len(cfg.subArgs) < 1 {
			return fail(fmt.Errorf("usage: pebble browser type [ref-or-selector] <text>"))
		}
		target, text := "", cfg.subArgs[0]
		if len(cfg.subArgs) >= 2 {
			target, text = cfg.subArgs[0], strings.Join(cfg.subArgs[1:], " ")
		}
		if err := browser.TypeText(ctx, opts, target, text); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "type", "target": target})
	case "press", "key":
		if len(cfg.subArgs) < 1 {
			return fail(fmt.Errorf("usage: pebble browser press <key-combo>"))
		}
		if err := browser.PressKey(ctx, opts, cfg.subArgs[0]); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "press", "key": cfg.subArgs[0]})
	case "scroll":
		var x, y, dx, dy float64
		var pos []string
		for i := 0; i < len(cfg.subArgs); i++ {
			a := cfg.subArgs[i]
			switch {
			case a == "--x" && i+1 < len(cfg.subArgs):
				i++
				x, _ = strconv.ParseFloat(cfg.subArgs[i], 64)
			case a == "--y" && i+1 < len(cfg.subArgs):
				i++
				y, _ = strconv.ParseFloat(cfg.subArgs[i], 64)
			case a == "--dx" && i+1 < len(cfg.subArgs):
				i++
				dx, _ = strconv.ParseFloat(cfg.subArgs[i], 64)
			case a == "--dy" && i+1 < len(cfg.subArgs):
				i++
				dy, _ = strconv.ParseFloat(cfg.subArgs[i], 64)
			default:
				pos = append(pos, a)
			}
		}
		if dx == 0 && dy == 0 && len(pos) > 0 {
			amt := 500.0
			if len(pos) >= 2 {
				if v, err := strconv.ParseFloat(pos[1], 64); err == nil {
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
				if v, err := strconv.ParseFloat(pos[0], 64); err == nil {
					dy = v
				}
			}
		}
		zzSet(dx == 0 && dy == 0, &dy, 500)
		if err := browser.Scroll(ctx, opts, x, y, dx, dy); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "scroll", "dx": dx, "dy": dy})
	case "get":
		if len(cfg.subArgs) < 1 {
			return fail(fmt.Errorf("usage: pebble browser get <url|title|text|html> [ref-or-selector]"))
		}
		target := ""
		if len(cfg.subArgs) >= 2 {
			target = cfg.subArgs[1]
		}
		val, err := browser.Get(ctx, opts, cfg.subArgs[0], target)
		if err != nil {
			return fail(err)
		}
		if cfg.jsonOut {
			return writeJSON(map[string]any{"field": cfg.subArgs[0], "value": val})
		}
		fmt.Fprintln(stdout, val)
		return 0
	case "eval", "js":
		if len(cfg.subArgs) < 1 {
			return fail(fmt.Errorf("usage: pebble browser eval <js-expression>"))
		}
		expr := strings.Join(cfg.subArgs, " ")
		val, err := browser.Eval(ctx, opts, expr)
		if err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"result": val})
	case "screenshot", "shot":
		var outPath string
		var fullPage bool
		for i := 0; i < len(cfg.subArgs); i++ {
			a := cfg.subArgs[i]
			switch {
			case a == "--full" || a == "--full-page":
				fullPage = true
			case (a == "--out" || a == "-o") && i+1 < len(cfg.subArgs):
				i++
				outPath = cfg.subArgs[i]
			case strings.HasPrefix(a, "--out="):
				outPath = strings.TrimPrefix(a, "--out=")
			case !strings.HasPrefix(a, "-") && outPath == "":
				outPath = a
			}
		}
		res, err := browser.Screenshot(ctx, opts, outPath, fullPage)
		if err != nil {
			return fail(err)
		}
		return writeJSON(res)
	case "wait":
		var ms int
		var selector, text string
		timeoutSec := 10
		for i := 0; i < len(cfg.subArgs); i++ {
			a := cfg.subArgs[i]
			switch {
			case a == "--ms" && i+1 < len(cfg.subArgs):
				i++
				ms, _ = strconv.Atoi(cfg.subArgs[i])
			case a == "--selector" && i+1 < len(cfg.subArgs):
				i++
				selector = cfg.subArgs[i]
			case a == "--text" && i+1 < len(cfg.subArgs):
				i++
				text = cfg.subArgs[i]
			case a == "--timeout" && i+1 < len(cfg.subArgs):
				i++
				timeoutSec, _ = strconv.Atoi(cfg.subArgs[i])
			case !strings.HasPrefix(a, "-") && ms == 0:
				ms, _ = strconv.Atoi(a)
			}
		}
		if err := browser.Wait(ctx, opts, ms, selector, text, time.Duration(timeoutSec)*time.Second); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "action": "wait"})
	case "tab", "tabs":
		action := "list"
		var tabArgs []string
		if len(cfg.subArgs) > 0 {
			action, tabArgs = strings.ToLower(strings.TrimSpace(cfg.subArgs[0])), cfg.subArgs[1:]
		}
		switch action {
		case "list", "ls":
			pages, activeID, err := browser.ListTabs(ctx, opts)
			if err != nil {
				return fail(err)
			}
			return writeJSON(map[string]any{"activeTargetId": activeID, "tabs": pages})
		case "new", "open":
			u := "about:blank"
			if len(tabArgs) > 0 {
				u = strings.TrimSpace(tabArgs[0])
				if u == "" || strings.HasPrefix(u, "-") {
					return fail(fmt.Errorf("invalid URL or unknown flag %q (usage: pebble browser tab new [url])", tabArgs[0]))
				}
				for _, extra := range tabArgs[1:] {
					if strings.HasPrefix(strings.TrimSpace(extra), "-") {
						return fail(fmt.Errorf("unknown flag %q (usage: pebble browser tab new [url])", extra))
					}
				}
			}
			t, err := browser.NewTab(ctx, opts, u)
			if err != nil {
				return fail(err)
			}
			return writeJSON(t)
		case "switch", "activate", "use":
			if len(tabArgs) < 1 {
				return fail(fmt.Errorf("usage: pebble browser tab switch <id-or-index>"))
			}
			if strings.HasPrefix(strings.TrimSpace(tabArgs[0]), "-") {
				return fail(fmt.Errorf("unknown flag %q (usage: pebble browser tab switch <id-or-index>)", tabArgs[0]))
			}
			t, err := browser.SwitchTab(ctx, opts, tabArgs[0])
			if err != nil {
				return fail(err)
			}
			return writeJSON(t)
		case "close":
			id := ""
			if len(tabArgs) > 0 {
				if strings.HasPrefix(strings.TrimSpace(tabArgs[0]), "-") {
					return fail(fmt.Errorf("unknown flag %q (usage: pebble browser tab close [id])", tabArgs[0]))
				}
				id = tabArgs[0]
			}
			if err := browser.CloseTab(ctx, opts, id); err != nil {
				return fail(err)
			}
			return writeJSON(map[string]any{"ok": true, "action": "tab close", "targetId": id})
		default:
			return fail(fmt.Errorf("unknown tab subcommand %q (expected list|new|switch|close)", action))
		}
	case "close":
		closeAll := false
		for _, a := range cfg.subArgs {
			zzSet(a == "--all" || a == "-a", &closeAll, true)
		}
		if closeAll {
			if err := browser.CloseAllSessions(ctx, opts.StateDir); err != nil {
				return fail(err)
			}
			return writeJSON(map[string]any{"ok": true, "closed": "all"})
		}
		if err := browser.CloseSessionInDir(ctx, opts.StateDir, opts.Session); err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"ok": true, "session": opts.Session})
	case "sessions":
		list, err := browser.ListSessions(opts.StateDir)
		if err != nil {
			return fail(err)
		}
		return writeJSON(map[string]any{"sessions": list})
	default:
		return fail(fmt.Errorf("unknown browser subcommand %q (run 'pebble browser --help')", cfg.sub))
	}
}

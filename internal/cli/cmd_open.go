package cli

import (
	"bot-hub/internal/browser"
	"bot-hub/internal/config"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/jarvisluk/pebble-kit/paths"
	"io"
	"strings"
)

const defaultOpenURL = paths.DefaultLocalPebbleURL

var openAppWindowFn = browser.OpenAppWindow

func openUsageText() string {
	return `Usage:
  pebble open [--url url] [--config path] [--browser path] [--no-app] [--json] [url]

Open the Pebble Web UI in a standalone Chromium --app window (no address bar),
falling back to the system default browser when no Chromium browser is installed.

Flags:
  --url <url>        Target Pebble Web UI URL (overrides config, PEBBLE_URL, and default http://127.0.0.1:3789)
  --config <path>    Path to bots.json config file used to resolve the local HTTP address
  --browser <path>   Explicit Chromium-based browser executable path
  --no-app           Open in the system default browser instead of Chromium --app mode
  --json             Emit structured JSON output`
}

func resolveOpenTargetURL(explicitURL, cfgFlag, cwd string) (string, error) {
	if u := strings.TrimSpace(explicitURL); u != "" {
		return browser.ValidateOpenURL(u)
	}
	if c := strings.TrimSpace(cfgFlag); c != "" {
		cfg, _, err := config.Load(cwd, c)
		if err != nil {
			return "", fmt.Errorf("load config %s: %w", c, err)
		}
		return browser.ValidateOpenURL(cfg.HTTP.BaseURL())
	}
	if envURL := strings.TrimSpace(config.LookupEnv("PEBBLE_URL", "BOT_HUB_URL")); envURL != "" {
		return browser.ValidateOpenURL(envURL)
	}
	if strings.TrimSpace(cwd) != "" {
		if cfgPath, err := config.ResolvePath(cwd, ""); err == nil && strings.TrimSpace(cfgPath) != "" {
			if cfg, _, err := config.Load(cwd, cfgPath); err == nil && cfg != nil {
				return browser.ValidateOpenURL(cfg.HTTP.BaseURL())
			}
		}
	}
	return defaultOpenURL, nil
}

func runOpenMain(args []string, cwd string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	fs.SetOutput(stderr)
	urlFlag := fs.String("url", "", "target Pebble Web UI URL")
	cfgFlag := fs.String("config", "", "path to bots.json config file")
	browserFlag := fs.String("browser", "", "explicit Chromium-based browser executable path")
	noAppFlag := fs.Bool("no-app", false, "open in system default browser instead of Chromium --app mode")
	jsonFlag := fs.Bool("json", false, "output launch details as JSON")
	fs.Usage = func() { fmt.Fprintln(stdout, openUsageText()) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	explicitURL := strings.TrimSpace(*urlFlag)
	if rest := fs.Args(); len(rest) > 0 {
		if explicitURL != "" || len(rest) > 1 {
			fmt.Fprintln(stderr, "open: expected at most one URL")
			return 2
		}
		explicitURL = rest[0]
	}
	targetURL, err := resolveOpenTargetURL(explicitURL, *cfgFlag, cwd)
	if err != nil {
		return writeOpenError(stdout, stderr, *jsonFlag, err)
	}
	res, err := openAppWindowFn(browser.AppWindowOptions{
		URL:           targetURL,
		BrowserPath:   strings.TrimSpace(*browserFlag),
		ForceFallback: *noAppFlag,
	})
	if err != nil {
		return writeOpenError(stdout, stderr, *jsonFlag, err)
	}
	if *jsonFlag {
		payload := struct {
			OK bool `json:"ok"`
			browser.AppWindowResult
		}{OK: true, AppWindowResult: res}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payload)
		return 0
	}
	fmt.Fprintf(stdout, "Opened %s (%s: %s)\n", res.URL, res.Mode, res.Command)
	return 0
}

func writeOpenError(stdout, stderr io.Writer, jsonOut bool, err error) int {
	if jsonOut {
		_ = json.NewEncoder(stdout).Encode(map[string]any{"ok": false, "error": err.Error()})
	} else {
		fmt.Fprintf(stderr, "open: %v\n", err)
	}
	return 1
}

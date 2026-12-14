package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"bot-hub/internal/pebbleapi"
)

func runSettingsCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble settings <get|models|set> [flags]")
	}
	action := args[0]
	rest := args[1:]
	var co connOpts

	switch action {
	case "get":
		fs := newSubFlagSet("settings get", stderr, &co)
		fresh := fs.Bool("fresh", false, "bypass cache and probe harnesses live")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.GetSettings(ctx, *fresh)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "models":
		fs := newSubFlagSet("settings models", stderr, &co)
		harnessName := fs.String("harness", "", "target harness ID (defaults to current bot's harness)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.ListModels(ctx, *harnessName)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "set":
		fs := newSubFlagSet("settings set", stderr, &co)
		primaryBot := fs.String("primary-bot", "", "primary bot ID (unique bot allowed to manage other bots in direct user turns)")
		defHarness := fs.String("default-harness", "", "hub-wide default harness")
		defModel := fs.String("default-model", "", "hub-wide default model")
		clearDefModel := fs.Bool("clear-default-model", false, "clear hub-wide default model")
		defRunningSendMode := fs.String("default-running-send-mode", "", "default send behavior while a bot is running (steer|queue)")
		var harnessModels multiStringFlag
		var clearHarnessModels multiStringFlag
		fs.Var(&harnessModels, "harness-model", "per-harness default model override in <harness>=<model> form (repeatable)")
		fs.Var(&clearHarnessModels, "clear-harness-model", "clear per-harness default model override for <harness> (repeatable)")
		deskHarness := fs.String("desktop-harness", "", "desktop worker harness")
		clearDeskHarness := fs.Bool("clear-desktop-harness", false, "clear desktop worker harness")
		deskModel := fs.String("desktop-model", "", "desktop worker model")
		clearDeskModel := fs.Bool("clear-desktop-model", false, "clear desktop worker model")
		bgProvider := fs.String("background-provider", "", "background task model provider (harness|openai)")
		bgHarness := fs.String("background-harness", "", "background task model harness")
		bgModel := fs.String("background-model", "", "background task model ID")
		clearBgModel := fs.Bool("clear-background-model", false, "clear background task model configuration")
		bgBaseURL := fs.String("background-base-url", "", "background task OpenAI-compatible API base URL")
		bgAPIKey := fs.String("background-api-key", "", "background task OpenAI-compatible API key")
		clearBgAPIKey := fs.Bool("clear-background-api-key", false, "clear background task OpenAI-compatible API key")
		sharedUserMD := fs.String("shared-user-md", "", "shared _shared/USER.md markdown content")
		sharedUserMDFile := fs.String("shared-user-md-file", "", "path to markdown file for _shared/USER.md")
		autoRotate := fs.Bool("auto-rotate", false, "enable cache-aware automatic session rotation")
		recentMessages := fs.Int("recent-messages", 16, "number of recent messages seeded into new sessions (0-100)")
		minRotateTokens := fs.Int("min-rotate-tokens", 24000, "minimum context tokens before auto-rotation triggers")
		seedMaxChars := fs.Int("seed-max-chars", 28000, "maximum seed characters carried into rotated sessions")
		fallbackTTLSec := fs.Int("fallback-ttl-sec", 300, "fallback cache TTL in seconds before a profile is learned")
		showContextStats := fs.Bool("show-context-stats", false, "show context cache hit rate and rotation stats in chat")
		contextWindow := fs.Int("context-window", 0, "working context window ceiling in tokens for fill-level and auto-compact (0 = auto/default 300K, or 16000-4000000)")
		autoCompact := fs.Bool("auto-compact", false, "automatically queue /compact after a turn when context usage crosses threshold")
		autoCompactThreshold := fs.Int("auto-compact-threshold", 75, "auto-compact trigger threshold percentage (50-95)")
		autoCompactHarnesses := fs.String("auto-compact-harnesses", "", "comma-separated target harnesses for auto-compact (e.g. agy,codex; empty disables all)")
		warmBloatRotate := fs.Bool("warm-bloat-rotate", false, "enable warm bloat rotation when /compact is unavailable or low-gain")
		harnessTTL := fs.String("harness-ttl", "", "comma-separated per-harness TTL overrides in seconds (e.g. claude=300,codex=3600; empty clears overrides)")
		dryRun := fs.Bool("dry-run", false, "validate and preview impact without applying changes")
		force := fs.Bool("force", false, "skip strict harness/model validation")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapSettingsMutate, "settings set"); err != nil {
			return err
		}

		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

		payload := map[string]any{}
		if visited["primary-bot"] {
			v := strings.TrimSpace(*primaryBot)
			if v == "" {
				return errors.New("--primary-bot cannot be empty")
			}
			payload["primaryBotId"] = v
		}
		if visited["default-harness"] {
			v := strings.TrimSpace(*defHarness)
			if v == "" {
				return errors.New("--default-harness cannot be empty")
			}
			payload["defaultHarness"] = v
		}

		if visited["default-model"] && *clearDefModel {
			return errors.New("cannot specify both --default-model and --clear-default-model")
		}
		if visited["default-model"] {
			v := strings.TrimSpace(*defModel)
			if v == "" {
				return errors.New("--default-model cannot be empty (use --clear-default-model to clear)")
			}
			payload["defaultModel"] = v
		} else if *clearDefModel {
			payload["defaultModel"] = ""
		}

		patch := map[string]string{}
		for _, entry := range harnessModels {
			h, m, ok := strings.Cut(entry, "=")
			h = strings.TrimSpace(h)
			m = strings.TrimSpace(m)
			if !ok || h == "" || m == "" {
				return fmt.Errorf("invalid --harness-model %q (expected <harness>=<model>; use --clear-harness-model <harness> to clear)", entry)
			}
			patch[h] = m
		}
		for _, rawH := range clearHarnessModels {
			h := strings.TrimSpace(rawH)
			if h == "" {
				return errors.New("--clear-harness-model cannot be empty")
			}
			if _, exists := patch[h]; exists {
				return fmt.Errorf("cannot both set and clear harness model for %q", h)
			}
			patch[h] = ""
		}
		if len(patch) > 0 {
			payload["defaultModelsPatch"] = patch
		}

		if visited["desktop-harness"] && *clearDeskHarness {
			return errors.New("cannot specify both --desktop-harness and --clear-desktop-harness")
		}
		if visited["desktop-harness"] {
			v := strings.TrimSpace(*deskHarness)
			if v == "" {
				return errors.New("--desktop-harness cannot be empty (use --clear-desktop-harness to clear)")
			}
			payload["desktopHarness"] = v
		} else if *clearDeskHarness {
			payload["desktopHarness"] = ""
		}

		if visited["desktop-model"] && *clearDeskModel {
			return errors.New("cannot specify both --desktop-model and --clear-desktop-model")
		}
		if visited["desktop-model"] {
			v := strings.TrimSpace(*deskModel)
			if v == "" {
				return errors.New("--desktop-model cannot be empty (use --clear-desktop-model to clear)")
			}
			payload["desktopModel"] = v
		} else if *clearDeskModel {
			payload["desktopModel"] = ""
		}

		bgPayload := map[string]any{}
		if *clearBgModel {
			bgPayload["provider"] = "harness"
			bgPayload["harness"] = ""
			bgPayload["model"] = ""
			bgPayload["baseUrl"] = ""
			bgPayload["clearApiKey"] = true
		} else {
			if visited["background-provider"] {
				bgPayload["provider"] = strings.TrimSpace(*bgProvider)
			}
			if visited["background-harness"] {
				bgPayload["harness"] = strings.TrimSpace(*bgHarness)
			}
			if visited["background-model"] {
				bgPayload["model"] = strings.TrimSpace(*bgModel)
			}
			if visited["background-base-url"] {
				bgPayload["baseUrl"] = strings.TrimSpace(*bgBaseURL)
			}
			if visited["background-api-key"] && *clearBgAPIKey {
				return errors.New("cannot specify both --background-api-key and --clear-background-api-key")
			}
			if visited["background-api-key"] {
				bgPayload["apiKey"] = strings.TrimSpace(*bgAPIKey)
			} else if *clearBgAPIKey {
				bgPayload["clearApiKey"] = true
			}
		}
		if len(bgPayload) > 0 {
			payload["backgroundModel"] = bgPayload
		}

		if visited["default-running-send-mode"] {
			v := strings.TrimSpace(*defRunningSendMode)
			if v == "" {
				return errors.New("--default-running-send-mode cannot be empty (expected steer|queue)")
			}
			payload["defaultRunningSendMode"] = v
		}

		userMD, hasUserMD, err := readTextInput(*sharedUserMD, *sharedUserMDFile, cwd, visited["shared-user-md"], visited["shared-user-md-file"], "shared-user-md")
		if err != nil {
			return err
		}
		if hasUserMD {
			payload["sharedUserMd"] = userMD
		}

		scPayload := map[string]any{}
		if visited["auto-rotate"] {
			scPayload["autoRotate"] = *autoRotate
		}
		if visited["recent-messages"] {
			scPayload["recentMessages"] = *recentMessages
		}
		if visited["min-rotate-tokens"] {
			scPayload["minRotateTokens"] = *minRotateTokens
		}
		if visited["seed-max-chars"] {
			scPayload["seedMaxChars"] = *seedMaxChars
		}
		if visited["fallback-ttl-sec"] {
			scPayload["fallbackTtlSec"] = *fallbackTTLSec
		}
		if visited["show-context-stats"] {
			scPayload["showContextStats"] = *showContextStats
		}
		if visited["context-window"] {
			scPayload["contextWindowTokens"] = *contextWindow
		}
		if visited["auto-compact"] {
			scPayload["autoCompact"] = *autoCompact
		}
		if visited["auto-compact-threshold"] {
			scPayload["autoCompactThresholdPct"] = *autoCompactThreshold
		}
		if visited["auto-compact-harnesses"] {
			raw := strings.TrimSpace(*autoCompactHarnesses)
			list := []string{}
			if raw != "" {
				for _, part := range strings.Split(raw, ",") {
					if item := strings.TrimSpace(part); item != "" {
						list = append(list, item)
					}
				}
			}
			scPayload["autoCompactHarnesses"] = list
		}
		if visited["warm-bloat-rotate"] {
			scPayload["warmBloatRotate"] = *warmBloatRotate
		}
		if visited["harness-ttl"] {
			raw := strings.TrimSpace(*harnessTTL)
			ttlMap := map[string]int{}
			if raw != "" {
				for _, part := range strings.Split(raw, ",") {
					k, v, ok := strings.Cut(part, "=")
					k = strings.TrimSpace(k)
					v = strings.TrimSpace(v)
					if !ok || k == "" || v == "" {
						return fmt.Errorf("invalid --harness-ttl entry %q (expected <harness>=<seconds>)", part)
					}
					var sec int
					if _, err := fmt.Sscanf(v, "%d", &sec); err != nil || sec < 30 {
						return fmt.Errorf("invalid TTL seconds in --harness-ttl entry %q", part)
					}
					ttlMap[k] = sec
				}
			}
			scPayload["harnessDefaultTtlSec"] = ttlMap
		}
		if len(scPayload) > 0 {
			payload["sessionContext"] = scPayload
		}

		if len(payload) == 0 {
			return errors.New("specify at least one setting to update")
		}

		body, err := c.UpdateSettings(ctx, payload, !*force, *dryRun)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	default:
		return fmt.Errorf("unknown settings action %q (expected get|models|set)", action)
	}
}

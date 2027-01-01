package cli

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

func runSettingsCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble settings <get|models|propose|set|snapshots|snapshot|diff|rollback> [flags]")
	}
	action, rest := args[0], args[1:]
	var co connOpts
	switch action {
	case "get":
		fs := newSubFlagSet("settings get", stderr, &co)
		fresh := fs.Bool("fresh", false, "bypass cache and probe harnesses live")
		host := fs.String("host", "", "target host ID or name to inspect host-local settings (e.g. local or mac-mini)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if h := strings.TrimSpace(*host); h != "" {
			body, err := c.GetHostSettings(ctx, h)
			if err != nil {
				return err
			}
			return writeJSONOut(stdout, body)
		}
		body, err := c.GetSettings(ctx, *fresh)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "propose":
		fs := newSubFlagSet("settings propose", stderr, &co)
		botID := fs.String("bot", "", "target bot ID (defaults to current bot)")
		scope := fs.String("scope", "", "setting scope (global|host|bot; auto-inferred when omitted)")
		host := fs.String("host", "", "target host ID or display name for host-scoped settings (e.g. local or mac-mini)")
		title := fs.String("title", "", "confirmation card title")
		description := fs.String("description", "", "optional explanation shown on the card")
		settingsJSON := fs.String("settings-json", "", "JSON array of Pebble setting items ([{key,value,target?,label?,harness?}])")
		wakeOnResolve := fs.Bool("wake-on-resolve", true, "wake the bot when the user confirms")
		continuePrompt := fs.String("continue-prompt", "", "optional instruction sent when waking the bot")
		var kvFlags multiStringFlag
		fs.Var(&kvFlags, "setting", "proposed setting in <key>=<value> form (repeatable; JSON literals parsed for bool/int/array)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		var items []pebbleapi.CardSetting
		if s := strings.TrimSpace(*settingsJSON); s != "" {
			if err := json.Unmarshal([]byte(s), &items); err != nil {
				return fmt.Errorf("invalid --settings-json: %w", err)
			}
		}
		for _, rawKV := range kvFlags {
			k, vRaw, ok := strings.Cut(rawKV, "=")
			k = strings.TrimSpace(k)
			if !ok || k == "" {
				return fmt.Errorf("invalid --setting %q (expected <key>=<value>)", rawKV)
			}
			var val any = vRaw
			trimmed := strings.TrimSpace(vRaw)
			if trimmed == "true" || trimmed == "false" || strings.HasPrefix(trimmed, "[") || (len(trimmed) > 0 && ((trimmed[0] >= '0' && trimmed[0] <= '9') || trimmed[0] == '-')) {
				var parsed any
				if json.Unmarshal([]byte(trimmed), &parsed) == nil {
					val = parsed
				}
			}
			items = append(items, pebbleapi.CardSetting{Key: k, Value: val})
		}
		if len(items) == 0 {
			return errors.New("specify at least one --setting <key>=<value> or --settings-json")
		}
		cardTitle := strings.TrimSpace(*title)
		if cardTitle == "" {
			if h := strings.TrimSpace(*host); h != "" {
				cardTitle = fmt.Sprintf("Update %s settings", h)
			} else {
				cardTitle = "Update Pebble settings"
			}
		}
		wake := *wakeOnResolve
		c := resolveClient(co, cwd)
		body, err := c.SendCard(ctx, pebbleapi.SendCardRequest{
			BotID:          strings.TrimSpace(*botID),
			Kind:           "settings",
			Title:          cardTitle,
			Description:    strings.TrimSpace(*description),
			Scope:          strings.TrimSpace(*scope),
			TargetHost:     strings.TrimSpace(*host),
			Settings:       items,
			WakeOnResolve:  &wake,
			ContinuePrompt: strings.TrimSpace(*continuePrompt),
		})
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
		primaryBot, defHarness, defModel, clearDefModel, defRunningSendMode := fs.String("primary-bot", "", "primary (Chief) bot ID (has admin-equivalent Hub permissions)"), fs.String("default-harness", "", "hub-wide default harness"), fs.String("default-model", "", "hub-wide default model"), fs.Bool("clear-default-model", false, "clear hub-wide default model"), fs.String("default-running-send-mode", "", "default send behavior while a bot is running (steer|queue)")
		var harnessModels multiStringFlag
		var clearHarnessModels multiStringFlag
		fs.Var(&harnessModels, "harness-model", "per-harness default model override in <harness>=<model> form (repeatable)")
		fs.Var(&clearHarnessModels, "clear-harness-model", "clear per-harness default model override for <harness> (repeatable)")
		deskHarness, clearDeskHarness, deskModel, clearDeskModel, bgProvider, bgHarness, bgModel, clearBgModel := fs.String("desktop-harness", "", "desktop worker harness"), fs.Bool("clear-desktop-harness", false, "clear desktop worker harness"), fs.String("desktop-model", "", "desktop worker model"), fs.Bool("clear-desktop-model", false, "clear desktop worker model"), fs.String("background-provider", "", "background task model provider (harness|openai)"), fs.String("background-harness", "", "background task model harness"), fs.String("background-model", "", "background task model ID"), fs.Bool("clear-background-model", false, "clear background task model configuration")
		bgBaseURL, bgAPIKey, clearBgAPIKey, sharedUserMD, sharedUserMDFile, autoRotate, recentMessages, minRotateTokens := fs.String("background-base-url", "", "background task OpenAI-compatible API base URL"), fs.String("background-api-key", "", "background task OpenAI-compatible API key"), fs.Bool("clear-background-api-key", false, "clear background task OpenAI-compatible API key"), fs.String("shared-user-md", "", "shared _shared/USER.md markdown content"), fs.String("shared-user-md-file", "", "path to markdown file for _shared/USER.md"), fs.Bool("auto-rotate", false, "enable cache-aware automatic session rotation on cache expiry"), fs.Int("recent-messages", 16, "number of recent messages seeded into new sessions (0-100)"), fs.Int("min-rotate-tokens", 24000, "minimum context tokens before auto-rotation triggers")
		seedMaxChars, fallbackTTLSec, showContextStats, contextWindow, autoCompactThreshold := fs.Int("seed-max-chars", 28000, "maximum seed characters carried into rotated sessions"), fs.Int("fallback-ttl-sec", 300, "fallback cache TTL in seconds before a profile is learned"), fs.Bool("show-context-stats", false, "show context cache hit rate and rotation stats in chat"), fs.Int("context-window", 0, "working context window ceiling in tokens for fill-level and auto-compact (0 = auto/default 200K, or 16000-4000000)"), fs.Int("auto-compact-threshold", 75, "auto-compact trigger threshold percentage (50-95)")
		harnessTTL, dryRun, force := fs.String("harness-ttl", "", "comma-separated per-harness TTL overrides in seconds (e.g. claude=300,codex=3600; empty clears overrides)"), fs.Bool("dry-run", false, "validate and preview impact without applying changes"), fs.Bool("force", false, "skip strict harness/model validation")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if *dryRun {
			if err := c.Check(pebbleapi.CapSettingsRead, "settings set --dry-run"); err != nil {
				return err
			}
		} else {
			if err := c.Check(pebbleapi.CapSettingsMutate, "settings set"); err != nil {
				return err
			}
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
			h, m = strings.TrimSpace(h), strings.TrimSpace(m)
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
			bgPayload["provider"], bgPayload["harness"], bgPayload["model"], bgPayload["baseUrl"], bgPayload["clearApiKey"] = "harness", "", "", "", true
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
		if visited["auto-compact-threshold"] {
			scPayload["autoCompactThresholdPct"] = *autoCompactThreshold
		}
		if visited["harness-ttl"] {
			raw, ttlMap := strings.TrimSpace(*harnessTTL), map[string]int{}
			if raw != "" {
				for _, part := range strings.Split(raw, ",") {
					k, v, ok := strings.Cut(part, "=")
					k, v = strings.TrimSpace(k), strings.TrimSpace(v)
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
		if hasUserMD && !*dryRun {
			var resp struct {
				SharedUserMDStats *struct {
					Chars           int  `json:"chars"`
					RecommendedMax  int  `json:"recommendedMax"`
					EstimatedTokens int  `json:"estimatedTokens"`
					OverLimit       bool `json:"overLimit"`
				} `json:"sharedUserMdStats"`
			}
			if json.Unmarshal(body, &resp) == nil && resp.SharedUserMDStats != nil && resp.SharedUserMDStats.OverLimit {
				fmt.Fprintf(stderr, "warning: _shared/USER.md is %d chars (recommended <= %d, ~%d tokens); full content is injected into every engine and subtask — consider trimming\n", resp.SharedUserMDStats.Chars, resp.SharedUserMDStats.RecommendedMax, resp.SharedUserMDStats.EstimatedTokens)
			}
		}
		return writeJSONOut(stdout, body)
	case "snapshots":
		fs := newSubFlagSet("settings snapshots", stderr, &co)
		limit := fs.Int("limit", 30, "maximum number of config snapshots to list")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.ListConfigSnapshots(ctx, *limit)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "snapshot":
		fs := newSubFlagSet("settings snapshot", stderr, &co)
		note := fs.String("note", "", "optional snapshot note for commit message")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.CreateConfigSnapshot(ctx, *note)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "diff":
		fs := newSubFlagSet("settings diff", stderr, &co)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: pebble settings diff <rev>")
		}
		c := resolveClient(co, cwd)
		body, err := c.DiffConfigSnapshot(ctx, fs.Arg(0))
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "rollback":
		fs := newSubFlagSet("settings rollback", stderr, &co)
		dryRun := fs.Bool("dry-run", false, "preview rollback diff without applying changes")
		var botIDs multiStringFlag
		fs.Var(&botIDs, "bot", "limit rollback to specific bot ID(s) (repeatable)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: pebble settings rollback <rev> [--dry-run] [--bot <id>]")
		}
		c := resolveClient(co, cwd)
		body, err := c.RollbackConfigSnapshot(ctx, fs.Arg(0), *dryRun, botIDs)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	default:
		return fmt.Errorf("unknown settings action %q (expected get|models|propose|set|snapshots|snapshot|diff|rollback)", action)
	}
}

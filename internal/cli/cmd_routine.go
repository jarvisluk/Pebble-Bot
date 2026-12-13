package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"bot-hub/internal/pebbleapi"
)

type routineFlagValues struct {
	botID              *string
	id                 *string
	name               *string
	everyMin           *int
	dailyAt            *string
	cronExpr           *string
	runAt              *string
	timezone           *string
	watchCommand       *string
	watchTimeoutSec    *int
	webhookTrigger     *bool
	webhookSecret      *string
	clearWebhookSecret *bool
	webhookURL         *string
	prompt             *string
	harness            *string
	model              *string
	delivery           *string
	permissionMode     *string
	enabled            *bool
}

func registerRoutineMutationFlags(fs *flag.FlagSet, includeClearSecret bool) routineFlagValues {
	v := routineFlagValues{
		botID:           fs.String("bot", "", "target bot ID (defaults to current bot)"),
		id:              fs.String("id", "", "routine ID"),
		name:            fs.String("name", "", "routine name"),
		everyMin:        fs.Int("every-minutes", 0, "run every N minutes"),
		dailyAt:         fs.String("daily-at", "", "run daily at HH:MM"),
		cronExpr:        fs.String("cron", "", "cron expression (5-field, 6-field with seconds, or @every)"),
		runAt:           fs.String("run-at", "", "one-shot timestamp (RFC3339 or YYYY-MM-DD HH:MM)"),
		timezone:        fs.String("timezone", "", "IANA timezone (e.g. Asia/Shanghai)"),
		watchCommand:    fs.String("watch-command", "", "shell probe command for zero-token change detection"),
		watchTimeoutSec: fs.Int("watch-timeout-sec", 0, "watch probe timeout in seconds (1..300, default 30)"),
		webhookTrigger:  fs.Bool("webhook-trigger", false, "allow inbound webhook trigger"),
		webhookSecret:   fs.String("webhook-secret", "", "optional webhook secret"),
		webhookURL:      fs.String("webhook-url", "", "optional outbound webhook URL"),
		prompt:          fs.String("prompt", "", "task prompt"),
		harness:         fs.String("harness", "", "optional harness override (empty follows bot)"),
		model:           fs.String("model", "", "optional model override"),
		delivery:        fs.String("main-delivery", "", "receipt|notify|none"),
		permissionMode:  fs.String("permission-mode", "", "optional routine permission mode (auto|plan)"),
		enabled:         fs.Bool("enabled", true, "whether routine is enabled"),
	}
	if includeClearSecret {
		v.clearWebhookSecret = fs.Bool("clear-webhook-secret", false, "clear stored webhook secret")
	}
	return v
}

func buildRoutinePayload(v routineFlagValues, visited map[string]bool, includeID bool) map[string]any {
	payload := map[string]any{}
	if includeID && visited["id"] {
		payload["id"] = strings.TrimSpace(*v.id)
	}
	if visited["name"] {
		payload["name"] = strings.TrimSpace(*v.name)
	}
	if visited["prompt"] {
		payload["prompt"] = *v.prompt
	}
	if visited["every-minutes"] {
		payload["everyMinutes"] = *v.everyMin
	}
	if visited["daily-at"] {
		payload["dailyAt"] = strings.TrimSpace(*v.dailyAt)
	}
	if visited["cron"] {
		payload["cron"] = strings.TrimSpace(*v.cronExpr)
	}
	if visited["run-at"] {
		payload["runAt"] = strings.TrimSpace(*v.runAt)
	}
	if visited["timezone"] {
		payload["timezone"] = strings.TrimSpace(*v.timezone)
	}
	if visited["watch-command"] {
		payload["watchCommand"] = strings.TrimSpace(*v.watchCommand)
	}
	if visited["watch-timeout-sec"] {
		payload["watchTimeoutSec"] = *v.watchTimeoutSec
	}
	if visited["webhook-trigger"] {
		payload["webhookTrigger"] = *v.webhookTrigger
	}
	if visited["webhook-secret"] {
		payload["webhookSecret"] = strings.TrimSpace(*v.webhookSecret)
	}
	if v.clearWebhookSecret != nil && visited["clear-webhook-secret"] {
		payload["clearWebhookSecret"] = *v.clearWebhookSecret
	}
	if visited["webhook-url"] {
		payload["webhookUrl"] = strings.TrimSpace(*v.webhookURL)
	}
	if visited["harness"] {
		payload["harness"] = strings.TrimSpace(*v.harness)
	}
	if visited["model"] {
		payload["model"] = strings.TrimSpace(*v.model)
	}
	if visited["main-delivery"] {
		payload["mainDelivery"] = strings.TrimSpace(*v.delivery)
	}
	if visited["permission-mode"] {
		payload["permissionMode"] = strings.TrimSpace(*v.permissionMode)
	}
	if visited["enabled"] {
		payload["enabled"] = *v.enabled
	}
	return payload
}

func runRoutineCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble routine <list|create|upsert|update|delete|run> [flags]")
	}
	action := args[0]
	rest := args[1:]
	var co connOpts

	switch action {
	case "list":
		fs := newSubFlagSet("routine list", stderr, &co)
		botID := fs.String("bot", "", "target bot ID (defaults to current bot)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.ListRoutines(ctx, *botID)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "create":
		fs := newSubFlagSet("routine create", stderr, &co)
		v := registerRoutineMutationFlags(fs, false)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapRoutineMutate, "routine create"); err != nil {
			return err
		}
		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
		if strings.TrimSpace(*v.name) == "" || strings.TrimSpace(*v.prompt) == "" {
			return errors.New("--name and --prompt are required")
		}
		target := c.ResolveBotID(*v.botID)
		if target == "" {
			return errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
		}
		payload := buildRoutinePayload(v, visited, true)
		body, err := c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/routines", payload)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "upsert":
		fs := newSubFlagSet("routine upsert", stderr, &co)
		v := registerRoutineMutationFlags(fs, false)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapRoutineMutate, "routine upsert"); err != nil {
			return err
		}
		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
		if strings.TrimSpace(*v.name) == "" || strings.TrimSpace(*v.prompt) == "" {
			return errors.New("--name and --prompt are required")
		}
		payload := buildRoutinePayload(v, visited, true)
		body, err := c.UpsertRoutine(ctx, *v.botID, payload)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "update":
		fs := newSubFlagSet("routine update", stderr, &co)
		v := registerRoutineMutationFlags(fs, true)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapRoutineMutate, "routine update"); err != nil {
			return err
		}
		rid := strings.TrimSpace(*v.id)
		if rid == "" && fs.NArg() > 0 {
			rid = strings.TrimSpace(fs.Arg(0))
		}
		if rid == "" {
			return errors.New("--id is required")
		}
		target := c.ResolveBotID(*v.botID)
		if target == "" {
			return errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
		}
		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
		payload := buildRoutinePayload(v, visited, false)
		if len(payload) == 0 {
			return errors.New("at least one field flag is required for routine update")
		}
		body, err := c.DoJSON(ctx, http.MethodPatch, "/api/bots/"+url.PathEscape(target)+"/routines/"+url.PathEscape(rid), payload)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "delete":
		fs := newSubFlagSet("routine delete", stderr, &co)
		botID := fs.String("bot", "", "target bot ID (defaults to current bot)")
		id := fs.String("id", "", "routine ID")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapRoutineMutate, "routine delete"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		if strings.TrimSpace(*id) == "" {
			return errors.New("--id is required")
		}
		body, err := c.DeleteRoutine(ctx, *botID, *id)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "run":
		fs := newSubFlagSet("routine run", stderr, &co)
		botID := fs.String("bot", "", "target bot ID (defaults to current bot)")
		id := fs.String("id", "", "routine ID")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapRoutineMutate, "routine run"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		if strings.TrimSpace(*id) == "" {
			return errors.New("--id is required")
		}
		body, err := c.RunRoutine(ctx, *botID, *id)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	default:
		return fmt.Errorf("unknown routine action %q (expected list|create|upsert|update|delete|run)", action)
	}
}

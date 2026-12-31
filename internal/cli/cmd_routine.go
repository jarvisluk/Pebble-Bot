package cli

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type routineFlagValues struct {
	botID, id, name                                              *string
	everyMin                                                     *int
	dailyAt, cronExpr, runAt, timezone, watchCommand             *string
	watchTimeoutSec                                              *int
	webhookTrigger                                               *bool
	webhookSecret                                                *string
	clearWebhookSecret                                           *bool
	webhookURL, prompt, harness, model, delivery, permissionMode *string
	targetDevice, failoverPolicy, onError, envRefs               *string
	requiresBins, setupCommand, workloadKey                      *string
	enabled                                                      *bool
}

func registerRoutineMutationFlags(fs *flag.FlagSet, includeClearSecret bool) routineFlagValues {
	v := routineFlagValues{botID: fs.String("bot", "", "target bot ID (defaults to current bot)"), id: fs.String("id", "", "routine ID"), name: fs.String("name", "", "routine name"), everyMin: fs.Int("every-minutes", 0, "run every N minutes"), dailyAt: fs.String("daily-at", "", "run daily at HH:MM"), cronExpr: fs.String("cron", "", "cron expression (5-field, 6-field with seconds, or @every)"), runAt: fs.String("run-at", "", "one-shot timestamp (RFC3339 or YYYY-MM-DD HH:MM)"), timezone: fs.String("timezone", "", "IANA timezone (e.g. Asia/Shanghai)"), watchCommand: fs.String("watch-command", "", "shell probe command for zero-token change detection (use synced scripts/ or _shared/scripts/ relative paths unless pinned to a host)"), watchTimeoutSec: fs.Int("watch-timeout-sec", 0, "watch probe timeout in seconds (1..300, default 30)"), webhookTrigger: fs.Bool("webhook-trigger", false, "allow inbound webhook trigger"), webhookSecret: fs.String("webhook-secret", "", "optional webhook secret"), webhookURL: fs.String("webhook-url", "", "optional outbound webhook URL"), prompt: fs.String("prompt", "", "task prompt"), harness: fs.String("harness", "", "optional harness override (empty follows bot)"), model: fs.String("model", "", "optional model override"), delivery: fs.String("main-delivery", "", "receipt|notify|none"), permissionMode: fs.String("permission-mode", "", "optional routine permission mode (auto|plan)"), targetDevice: fs.String("target-device", "", "optional pinned target device ID (empty or auto follows mesh device order; pinning defaults failover-policy to primary_only)"), failoverPolicy: fs.String("failover-policy", "", "behavior when target/primary device is offline (auto|primary_only; defaults to primary_only when target-device is pinned)"), onError: fs.String("on-error", "", "failure action (notify|triage|auto_heal)"), envRefs: fs.String("env-refs", "", "comma-separated Vault item IDs (vlt_...) or env var names injected at runtime"), requiresBins: fs.String("requires-bins", "", "comma-separated required executables (e.g. python3,ffmpeg)"), setupCommand: fs.String("setup-cmd", "", "setup command or 'auto' to bootstrap workspace dependencies (use synced relative paths unless pinned to a host)"), workloadKey: fs.String("workload-key", "", "stateful workload lease key for sticky host routing"), enabled: fs.Bool("enabled", true, "whether routine is enabled")}
	zzIf(includeClearSecret, func() { v.clearWebhookSecret = fs.Bool("clear-webhook-secret", false, "clear stored webhook secret") })
	return v
}
func buildRoutinePayload(v routineFlagValues, visited map[string]bool, includeID bool) map[string]any {
	payload := map[string]any{}
	zzIf(includeID && visited["id"], func() { payload["id"] = strings.TrimSpace(*v.id) })
	zzIf(visited["name"], func() { payload["name"] = strings.TrimSpace(*v.name) })
	zzIf(visited["prompt"], func() { payload["prompt"] = *v.prompt })
	zzIf(visited["every-minutes"], func() { payload["everyMinutes"] = *v.everyMin })
	zzIf(visited["daily-at"], func() { payload["dailyAt"] = strings.TrimSpace(*v.dailyAt) })
	zzIf(visited["cron"], func() { payload["cron"] = strings.TrimSpace(*v.cronExpr) })
	zzIf(visited["run-at"], func() { payload["runAt"] = strings.TrimSpace(*v.runAt) })
	zzIf(visited["timezone"], func() { payload["timezone"] = strings.TrimSpace(*v.timezone) })
	zzIf(visited["watch-command"], func() { payload["watchCommand"] = strings.TrimSpace(*v.watchCommand) })
	zzIf(visited["watch-timeout-sec"], func() { payload["watchTimeoutSec"] = *v.watchTimeoutSec })
	zzIf(visited["webhook-trigger"], func() { payload["webhookTrigger"] = *v.webhookTrigger })
	zzIf(visited["webhook-secret"], func() { payload["webhookSecret"] = strings.TrimSpace(*v.webhookSecret) })
	zzIf(v.clearWebhookSecret != nil && visited["clear-webhook-secret"], func() { payload["clearWebhookSecret"] = *v.clearWebhookSecret })
	zzIf(visited["webhook-url"], func() { payload["webhookUrl"] = strings.TrimSpace(*v.webhookURL) })
	zzIf(visited["harness"], func() { payload["harness"] = strings.TrimSpace(*v.harness) })
	zzIf(visited["model"], func() { payload["model"] = strings.TrimSpace(*v.model) })
	zzIf(visited["main-delivery"], func() { payload["mainDelivery"] = strings.TrimSpace(*v.delivery) })
	zzIf(visited["permission-mode"], func() { payload["permissionMode"] = strings.TrimSpace(*v.permissionMode) })
	zzIf(visited["target-device"], func() { payload["targetDevice"] = strings.TrimSpace(*v.targetDevice) })
	zzIf(visited["failover-policy"], func() { payload["failoverPolicy"] = strings.TrimSpace(*v.failoverPolicy) })
	zzIf(visited["on-error"], func() { payload["onError"] = strings.TrimSpace(*v.onError) })
	zzIf(visited["env-refs"], func() {
		payload["envRefs"] = splitCSVFlag(*v.envRefs)
	})
	zzIf(visited["requires-bins"], func() {
		payload["requiresBins"] = splitCSVFlag(*v.requiresBins)
	})
	zzIf(visited["setup-cmd"], func() { payload["setupCommand"] = strings.TrimSpace(*v.setupCommand) })
	zzIf(visited["workload-key"], func() { payload["workloadKey"] = strings.TrimSpace(*v.workloadKey) })
	zzIf(visited["enabled"], func() { payload["enabled"] = *v.enabled })
	return payload
}
func splitCSVFlag(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return []string{}
	}
	parts := strings.Split(trimmed, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}
func runRoutineCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble routine <list|create|upsert|update|delete|run|preflight> [flags]")
	}
	action, rest := args[0], args[1:]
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
		zzIf(rid == "" && fs.NArg() > 0, func() { rid = strings.TrimSpace(fs.Arg(0)) })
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
		botID, id := fs.String("bot", "", "target bot ID (defaults to current bot)"), fs.String("id", "", "routine ID")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapRoutineMutate, "routine delete"); err != nil {
			return err
		}
		zzIf(*id == "" && fs.NArg() > 0, func() { *id = fs.Arg(0) })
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
		botID, id := fs.String("bot", "", "target bot ID (defaults to current bot)"), fs.String("id", "", "routine ID")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapRoutineMutate, "routine run"); err != nil {
			return err
		}
		zzIf(*id == "" && fs.NArg() > 0, func() { *id = fs.Arg(0) })
		if strings.TrimSpace(*id) == "" {
			return errors.New("--id is required")
		}
		body, err := c.RunRoutine(ctx, *botID, *id)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "preflight":
		fs := newSubFlagSet("routine preflight", stderr, &co)
		botID, id := fs.String("bot", "", "target bot ID (defaults to current bot)"), fs.String("id", "", "routine ID")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapRoutineRead, "routine preflight"); err != nil {
			return err
		}
		zzIf(*id == "" && fs.NArg() > 0, func() { *id = fs.Arg(0) })
		rid := strings.TrimSpace(*id)
		if rid == "" {
			return errors.New("--id is required")
		}
		target := c.ResolveBotID(*botID)
		if target == "" {
			return errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
		}
		body, err := c.DoJSON(ctx, http.MethodGet, "/api/bots/"+url.PathEscape(target)+"/routines/"+url.PathEscape(rid)+"/preflight", nil)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	default:
		return fmt.Errorf("unknown routine action %q (expected list|create|upsert|update|delete|run|preflight)", action)
	}
}

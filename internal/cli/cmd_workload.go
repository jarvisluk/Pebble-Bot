package cli

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func runWorkloadCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble workload <list|claim|heartbeat|release> [flags]")
	}
	action, rest := args[0], args[1:]
	var co connOpts
	switch action {
	case "list":
		fs := newSubFlagSet("workload list", stderr, &co)
		botID := fs.String("bot", "", "optional bot ID filter")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapRoutineRead, "workload list"); err != nil {
			return err
		}
		endpoint := "/api/workloads"
		if b := strings.TrimSpace(*botID); b != "" {
			endpoint += "?botId=" + url.QueryEscape(b)
		}
		body, err := c.DoJSON(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "claim", "heartbeat":
		fs := newSubFlagSet("workload "+action, stderr, &co)
		key := fs.String("key", "", "workload key (e.g. live-audio-rec)")
		botID := fs.String("bot", "", "bot ID (defaults to current bot)")
		pid := fs.Int("pid", 0, "optional local OS process PID for liveness verification")
		ttl := fs.Int("ttl", 0, "lease TTL in seconds (default 600, max 86400)")
		summary := fs.String("summary", "", "optional human-readable workload summary")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *key == "" && fs.NArg() > 0 {
			*key = fs.Arg(0)
		}
		wk := strings.TrimSpace(*key)
		if wk == "" {
			return errors.New("--key is required")
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapRoutineRead, "workload "+action); err != nil {
			return err
		}
		payload := map[string]any{"key": wk}
		if target := c.ResolveBotID(*botID); target != "" {
			payload["botId"] = target
		}
		if *pid > 0 {
			payload["pid"] = *pid
		}
		if *ttl > 0 {
			payload["ttlSec"] = *ttl
		}
		if s := strings.TrimSpace(*summary); s != "" {
			payload["summary"] = s
		}
		body, err := c.DoJSON(ctx, http.MethodPost, "/api/workloads/"+action, payload)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "release":
		fs := newSubFlagSet("workload release", stderr, &co)
		key := fs.String("key", "", "workload key to release")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *key == "" && fs.NArg() > 0 {
			*key = fs.Arg(0)
		}
		wk := strings.TrimSpace(*key)
		if wk == "" {
			return errors.New("--key is required")
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapRoutineRead, "workload release"); err != nil {
			return err
		}
		body, err := c.DoJSON(ctx, http.MethodPost, "/api/workloads/release", map[string]any{"key": wk})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	default:
		return fmt.Errorf("unknown workload action %q (expected list|claim|heartbeat|release)", action)
	}
}

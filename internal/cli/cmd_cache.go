package cli

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func runCacheCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble cache <list|probe|cancel|delete|stats> [flags]")
	}
	action, rest := args[0], args[1:]
	var co connOpts
	switch action {
	case "list":
		fs := newSubFlagSet("cache list", stderr, &co)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.ListCacheWindows(ctx)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "probe":
		fs := newSubFlagSet("cache probe", stderr, &co)
		harnessKind, provider, model, botID := fs.String("harness", "", "target harness ID"), fs.String("provider", "", "optional upstream provider override"), fs.String("model", "", "optional model ID"), fs.String("bot", "", "optional bot ID to inherit harness/model/env from")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.StartCacheProbe(ctx, pebbleapi.CacheProbeRequest{Harness: *harnessKind, Provider: *provider, Model: *model, BotID: *botID})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "cancel":
		fs := newSubFlagSet("cache cancel", stderr, &co)
		profileFlag := fs.String("profile", "", "canonical profileKey")
		var positionalKey string
		flagArgs := rest
		zzIf(len(rest) > 0 && !strings.HasPrefix(rest[0], "-"), func() { positionalKey, flagArgs = rest[0], rest[1:] })
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapCacheMutate, "cache cancel"); err != nil {
			return err
		}
		key := strings.TrimSpace(*profileFlag)
		zzIf(key == "", func() { key = strings.TrimSpace(positionalKey) })
		zzIf(key == "" && fs.NArg() > 0, func() { key = strings.TrimSpace(fs.Arg(0)) })
		if key == "" {
			return errors.New("usage: pebble cache cancel <profileKey>")
		}
		body, err := c.CancelCacheProbe(ctx, key)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "delete":
		fs := newSubFlagSet("cache delete", stderr, &co)
		profileFlag := fs.String("profile", "", "canonical profileKey")
		var positionalKey string
		flagArgs := rest
		zzIf(len(rest) > 0 && !strings.HasPrefix(rest[0], "-"), func() { positionalKey, flagArgs = rest[0], rest[1:] })
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapCacheMutate, "cache delete"); err != nil {
			return err
		}
		key := strings.TrimSpace(*profileFlag)
		zzIf(key == "", func() { key = strings.TrimSpace(positionalKey) })
		zzIf(key == "" && fs.NArg() > 0, func() { key = strings.TrimSpace(fs.Arg(0)) })
		if key == "" {
			return errors.New("usage: pebble cache delete <profileKey>")
		}
		body, err := c.DeleteCacheProfile(ctx, key)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "stats":
		fs := newSubFlagSet("cache stats", stderr, &co)
		botID, days, limit := fs.String("bot", "", "filter stats to a specific bot ID"), fs.Int("days", 30, "number of days to include in summary"), fs.Int("limit", 20, "maximum number of recent rotations to return")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		q := url.Values{}
		if b := strings.TrimSpace(*botID); b != "" {
			q.Set("botId", b)
		}
		zzIf(*days > 0, func() { q.Set("days", strconv.Itoa(*days)) })
		zzIf(*limit > 0, func() { q.Set("limit", strconv.Itoa(*limit)) })
		path := "/api/context-stats"
		if enc := q.Encode(); enc != "" {
			path += "?" + enc
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapCacheRead, "cache stats"); err != nil {
			return err
		}
		body, err := c.DoJSON(ctx, http.MethodGet, path, nil)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	default:
		return fmt.Errorf("unknown cache action %q (expected list|probe|cancel|delete|stats)", action)
	}
}

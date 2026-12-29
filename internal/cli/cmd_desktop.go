package cli

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/pebbleapi"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

var runLocalDesktopSetup = defaultRunLocalDesktopSetup

func defaultRunLocalDesktopSetup(ctx context.Context, stdout io.Writer) error {
	eng := desktop.NewEngine()
	defer eng.Close()
	res, err := eng.Setup(ctx)
	if err != nil {
		return err
	}
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	if err := writeJSONOut(stdout, b); err != nil {
		return err
	}
	if res != nil && !res.OK {
		return errors.New(res.Error)
	}
	return nil
}
func runDesktopCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble desktop <task|takeover|setup|power|targets|focus|window> [flags]")
	}
	action, rest := args[0], args[1:]
	var co connOpts
	switch action {
	case "targets":
		fs := newSubFlagSet("desktop targets", stderr, &co)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.DesktopTargets(ctx)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "focus":
		fs := newSubFlagSet("desktop focus", stderr, &co)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.DesktopFocus(ctx)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "task":
		fs := newSubFlagSet("desktop task", stderr, &co)
		goal, mode, nodeID, app, timeout, async, delivery := fs.String("goal", "", "GUI or browser goal description"), fs.String("mode", "", "execution mode (desktop|browser)"), fs.String("node", "", "target desktop ('local' or node ID)"), fs.String("app", "", "optional application name"), fs.Int("timeout", 0, "optional timeout in seconds"), fs.Bool("async", false, "run desktop worker in background and wake parent session by default"), fs.String("delivery", "", "optional async delivery mode (wake|receipt|silent; default wake)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapDesktopTask, "desktop task"); err != nil {
			return err
		}
		if *goal == "" && fs.NArg() > 0 {
			*goal = strings.Join(fs.Args(), " ")
		}
		if strings.TrimSpace(*goal) == "" {
			return errors.New("--goal is required")
		}
		if c.SelfBotID() == "" {
			return errors.New("caller bot ID is unknown (--bot-id or PEBBLE_BOT_ID)")
		}
		body, err := c.DesktopTask(ctx, pebbleapi.DesktopTaskRequest{Goal: *goal, Mode: *mode, NodeID: *nodeID, App: *app, TimeoutSec: *timeout, Async: *async, Delivery: *delivery})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "takeover":
		if len(rest) > 0 && rest[0] == "revoke" {
			fs := newSubFlagSet("desktop takeover revoke", stderr, &co)
			instruction, taskID, takeoverID := fs.String("instruction", "", "new instruction to redirect the resumed task"), fs.String("task-id", "", "optional waiting_takeover task ID"), fs.String("takeover-id", "", "optional pending takeover ID")
			if err := fs.Parse(rest[1:]); err != nil {
				return err
			}
			if strings.TrimSpace(*instruction) == "" && fs.NArg() > 0 {
				*instruction = strings.Join(fs.Args(), " ")
			}
			if strings.TrimSpace(*instruction) == "" {
				return errors.New("--instruction is required")
			}
			c := resolveClient(co, cwd)
			body, err := c.DesktopTakeoverRevoke(ctx, pebbleapi.DesktopTakeoverRevokeRequest{Instruction: *instruction, TaskID: *taskID, TakeoverID: *takeoverID})
			if err != nil {
				return err
			}
			return writeJSONOut(stdout, body)
		}
		fs := newSubFlagSet("desktop takeover", stderr, &co)
		reason, nodeID, app, timeout := fs.String("reason", "", "explanation shown to the user"), fs.String("node", "", "target desktop ('local' or node ID)"), fs.String("app", "", "optional application name"), fs.Int("timeout", 0, "optional timeout in seconds")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *reason == "" && fs.NArg() > 0 {
			*reason = strings.Join(fs.Args(), " ")
		}
		if strings.TrimSpace(*reason) == "" {
			return errors.New("--reason is required")
		}
		c := resolveClient(co, cwd)
		body, err := c.DesktopTakeover(ctx, pebbleapi.DesktopTakeoverRequest{Reason: *reason, NodeID: *nodeID, App: *app, TimeoutSec: *timeout})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "setup":
		fs := newSubFlagSet("desktop setup", stderr, &co)
		nodeID := fs.String("node", "", "target desktop ('local' or node ID)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapDesktopAdmin, "desktop setup"); err != nil {
			return err
		}
		if c.Policy().ScopedToken {
			return errors.New("desktop setup requires admin credentials and cannot run with a scoped token; ask the user to run 'pebble desktop setup' or approve desktop setup in Pebble Settings")
		}
		target := strings.TrimSpace(*nodeID)
		if target == "" || strings.EqualFold(target, "local") {
			if c.SelfBotID() != "" {
				body, err := c.DesktopSetupRemote(ctx, "local")
				if err != nil {
					return err
				}
				return writeJSONOut(stdout, body)
			}
			return runLocalDesktopSetup(ctx, stdout)
		}
		body, err := c.DesktopSetupRemote(ctx, target)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "power":
		fs := newSubFlagSet("desktop power", stderr, &co)
		nodeID, powerAction := fs.String("node", "", "target desktop ('local' or node ID)"), fs.String("action", "", "power action: wake|freeze|stop|keep_awake|allow_sleep")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapDesktopAdmin, "desktop power"); err != nil {
			return err
		}
		if strings.TrimSpace(*powerAction) == "" && fs.NArg() > 0 {
			*powerAction = fs.Arg(0)
		}
		if strings.TrimSpace(*powerAction) == "" {
			return errors.New("--action is required (wake|freeze|stop|keep_awake|allow_sleep)")
		}
		body, err := c.DesktopPower(ctx, *nodeID, *powerAction)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "window":
		if len(rest) == 0 {
			return errors.New("usage: pebble desktop window <borrow|return|list> [flags]")
		}
		sub, subRest := rest[0], rest[1:]
		switch sub {
		case "borrow":
			fs := newSubFlagSet("desktop window borrow", stderr, &co)
			target, app, windowID := fs.String("target", "", "virtual display target (virtual:<slot>)"), fs.String("app", "", "application name or bundle ID"), fs.String("window-id", "", "optional CGWindowID (e.g. w-123 or 123)")
			if err := fs.Parse(subRest); err != nil {
				return err
			}
			c := resolveClient(co, cwd)
			body, err := c.DesktopWindowBorrow(ctx, *target, *app, *windowID)
			if err != nil {
				return err
			}
			return writeJSONOut(stdout, body)
		case "return":
			fs := newSubFlagSet("desktop window return", stderr, &co)
			target, id, all := fs.String("target", "", "virtual display target (virtual:<slot>)"), fs.String("id", "", "borrowed window ID"), fs.Bool("all", false, "return all borrowed windows on this virtual display")
			if err := fs.Parse(subRest); err != nil {
				return err
			}
			c := resolveClient(co, cwd)
			body, err := c.DesktopWindowReturn(ctx, *target, *id, *all)
			if err != nil {
				return err
			}
			return writeJSONOut(stdout, body)
		case "list":
			fs := newSubFlagSet("desktop window list", stderr, &co)
			target := fs.String("target", "", "virtual display target (virtual:<slot>)")
			if err := fs.Parse(subRest); err != nil {
				return err
			}
			c := resolveClient(co, cwd)
			body, err := c.DesktopWindowBorrowed(ctx, *target)
			if err != nil {
				return err
			}
			return writeJSONOut(stdout, body)
		default:
			return fmt.Errorf("unknown desktop window action %q (expected borrow|return|list)", sub)
		}
	default:
		return fmt.Errorf("unknown desktop action %q (expected task|takeover|setup|power|targets|focus|window)", action)
	}
}

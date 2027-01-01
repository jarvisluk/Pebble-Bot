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

func runCardCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble card <send> [flags]")
	}
	action, rest := args[0], args[1:]
	var co connOpts
	switch action {
	case "send":
		fs := newSubFlagSet("card send", stderr, &co)
		botID, kind, badge, title, description, scope, targetHost, hostAlias, fieldsJSON, settingsJSON, optionsJSON := fs.String("bot", "", "target bot ID (defaults to current bot)"), fs.String("kind", "", "card kind (settings|confirm|choice|config|info)"), fs.String("badge", "", "optional short category eyebrow"), fs.String("title", "", "card title"), fs.String("description", "", "optional description"), fs.String("scope", "", "optional settings scope (global|host|bot)"), fs.String("target-host", "", "optional target host ID or name for host-scoped settings"), fs.String("host", "", "alias for --target-host"), fs.String("fields-json", "", "JSON array of fields ([{label,value,mono?}])"), fs.String("settings-json", "", "JSON array of Pebble setting items ([{key,value,target?,label?,harness?}])"), fs.String("options-json", "", "JSON array of selectable options ([{id,label,description?,badge?,payload?}])")
		selectedOption, actionsJSON, wakeOnResolve, continuePrompt, rawJSON := fs.String("selected-option", "", "default selected option ID"), fs.String("actions-json", "", "JSON array of actions ([{id,label,style?,kind?,payload?}])"), fs.Bool("wake-on-resolve", true, "wake the bot as an internal turn when confirmed"), fs.String("continue-prompt", "", "instruction sent when waking the bot"), fs.String("json", "", "full JSON card payload object (flags override fields)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		var req pebbleapi.SendCardRequest
		if s := strings.TrimSpace(*rawJSON); s != "" {
			if err := json.Unmarshal([]byte(s), &req); err != nil {
				return fmt.Errorf("invalid --json: %w", err)
			}
		}
		if s := strings.TrimSpace(*botID); s != "" {
			req.BotID = s
		}
		if s := strings.TrimSpace(*kind); s != "" {
			req.Kind = s
		}
		if s := strings.TrimSpace(*badge); s != "" {
			req.Badge = s
		}
		if s := strings.TrimSpace(*title); s != "" {
			req.Title = s
		}
		if s := strings.TrimSpace(*description); s != "" {
			req.Description = s
		}
		if s := strings.TrimSpace(*scope); s != "" {
			req.Scope = s
		}
		if s := strings.TrimSpace(*targetHost); s != "" {
			req.TargetHost = s
		} else if s := strings.TrimSpace(*hostAlias); s != "" {
			req.TargetHost = s
		}
		if s := strings.TrimSpace(*fieldsJSON); s != "" {
			var fields []pebbleapi.CardField
			if err := json.Unmarshal([]byte(s), &fields); err != nil {
				return fmt.Errorf("invalid --fields-json: %w", err)
			}
			req.Fields = fields
		}
		if s := strings.TrimSpace(*settingsJSON); s != "" {
			var settings []pebbleapi.CardSetting
			if err := json.Unmarshal([]byte(s), &settings); err != nil {
				return fmt.Errorf("invalid --settings-json: %w", err)
			}
			req.Settings = settings
		}
		if s := strings.TrimSpace(*optionsJSON); s != "" {
			var options []pebbleapi.CardOption
			if err := json.Unmarshal([]byte(s), &options); err != nil {
				return fmt.Errorf("invalid --options-json: %w", err)
			}
			req.Options = options
		}
		if s := strings.TrimSpace(*selectedOption); s != "" {
			req.SelectedOption = s
		}
		if s := strings.TrimSpace(*actionsJSON); s != "" {
			var actions []pebbleapi.CardAction
			if err := json.Unmarshal([]byte(s), &actions); err != nil {
				return fmt.Errorf("invalid --actions-json: %w", err)
			}
			req.Actions = actions
		}
		wakeFlagExplicit := false
		fs.Visit(func(f *flag.Flag) {
			zzIf(f.Name == "wake-on-resolve", func() { wakeFlagExplicit = true })
		})
		if wakeFlagExplicit || req.WakeOnResolve == nil {
			v := *wakeOnResolve
			req.WakeOnResolve = &v
		}
		if s := strings.TrimSpace(*continuePrompt); s != "" {
			req.ContinuePrompt = s
		}
		if strings.TrimSpace(req.Title) == "" {
			return errors.New("--title is required (or pass --json with title)")
		}
		c := resolveClient(co, cwd)
		body, err := c.SendCard(ctx, req)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	default:
		return fmt.Errorf("unknown card action %q (expected send)", action)
	}
}

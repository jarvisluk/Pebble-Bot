package cli

import (
	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/protocol"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

func runStageCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble stage <open> [flags]")
	}
	action, rest := args[0], args[1:]
	var co connOpts
	switch action {
	case "open":
		fs, kindsHelp := newSubFlagSet("stage open", stderr, &co), strings.Join(protocol.StageKinds(), "|")
		botID, kind, filePath, taskID, rippleID, terminalID, title, subtitle := fs.String("bot", "", "target bot ID (defaults to current bot)"), fs.String("kind", "", "stage tab kind ("+kindsHelp+")"), fs.String("path", "", "workspace-relative file path (for kind=file or files)"), fs.String("task-id", "", "child BotTask ID (for kind=task)"), fs.String("ripple-id", "", "Ripple ID (for kind=ripple)"), fs.String("terminal-id", "", "Stage terminal session ID (for kind=terminal)"), fs.String("title", "", "optional custom tab title"), fs.String("subtitle", "", "optional short subtitle for the chat jump card")
		rawURL, target, autoOpen := fs.String("url", "", "optional URL (for kind=browser or artifact)"), fs.String("target", "", "optional desktop target ID (for kind=desktop)"), fs.Bool("auto-open", false, "immediately switch client into fullscreen Stage")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		zzIf(strings.TrimSpace(*kind) == "" && fs.NArg() > 0, func() { *kind = fs.Arg(0) })
		if strings.TrimSpace(*kind) == "" {
			return fmt.Errorf("--kind is required (%s)", kindsHelp)
		}
		c := resolveClient(co, cwd)
		body, err := c.OpenStage(ctx, pebbleapi.StageOpenRequest{BotID: *botID, Kind: *kind, Path: *filePath, TaskID: *taskID, RippleID: *rippleID, TerminalID: *terminalID, Title: *title, Subtitle: *subtitle, URL: *rawURL, Target: *target, AutoOpen: *autoOpen})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	default:
		return fmt.Errorf("unknown stage action %q (expected open)", action)
	}
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/protocol"
)

func runStageCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble stage <open> [flags]")
	}
	action := args[0]
	rest := args[1:]
	var co connOpts

	switch action {
	case "open":
		fs := newSubFlagSet("stage open", stderr, &co)
		kindsHelp := strings.Join(protocol.StageKinds(), "|")
		botID := fs.String("bot", "", "target bot ID (defaults to current bot)")
		kind := fs.String("kind", "", "stage tab kind ("+kindsHelp+")")
		filePath := fs.String("path", "", "workspace-relative file path (for kind=file or files)")
		taskID := fs.String("task-id", "", "child BotTask ID (for kind=task)")
		rippleID := fs.String("ripple-id", "", "Ripple ID (for kind=ripple)")
		terminalID := fs.String("terminal-id", "", "Stage terminal session ID (for kind=terminal)")
		title := fs.String("title", "", "optional custom tab title")
		subtitle := fs.String("subtitle", "", "optional short subtitle for the chat jump card")
		rawURL := fs.String("url", "", "optional URL (for kind=browser or artifact)")
		target := fs.String("target", "", "optional desktop target ID (for kind=desktop)")
		autoOpen := fs.Bool("auto-open", false, "immediately switch client into fullscreen Stage")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if strings.TrimSpace(*kind) == "" && fs.NArg() > 0 {
			*kind = fs.Arg(0)
		}
		if strings.TrimSpace(*kind) == "" {
			return fmt.Errorf("--kind is required (%s)", kindsHelp)
		}
		c := resolveClient(co, cwd)
		body, err := c.OpenStage(ctx, pebbleapi.StageOpenRequest{
			BotID:      *botID,
			Kind:       *kind,
			Path:       *filePath,
			TaskID:     *taskID,
			RippleID:   *rippleID,
			TerminalID: *terminalID,
			Title:      *title,
			Subtitle:   *subtitle,
			URL:        *rawURL,
			Target:     *target,
			AutoOpen:   *autoOpen,
		})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	default:
		return fmt.Errorf("unknown stage action %q (expected open)", action)
	}
}

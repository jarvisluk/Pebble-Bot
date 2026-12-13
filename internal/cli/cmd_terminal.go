package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

func runTerminalCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble terminal <list|read> [flags]")
	}
	action := args[0]
	rest := args[1:]
	var co connOpts

	switch action {
	case "list":
		fs := newSubFlagSet("terminal list", stderr, &co)
		botID := fs.String("bot", "", "target bot ID (defaults to current bot)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.ListTerminals(ctx, *botID)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "read":
		fs := newSubFlagSet("terminal read", stderr, &co)
		tail := fs.Int("tail", 120, "number of tail lines to return")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		termID := strings.TrimSpace(fs.Arg(0))
		if termID == "" {
			return errors.New("terminal ID is required")
		}
		c := resolveClient(co, cwd)
		body, err := c.ReadTerminal(ctx, termID, *tail)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	default:
		return fmt.Errorf("unknown terminal action %q (expected list|read)", action)
	}
}

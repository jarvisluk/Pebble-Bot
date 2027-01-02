package cli

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type connOpts struct {
	hubURL, botID, cfg, token string
}

func registerConnFlags(fs *flag.FlagSet, o *connOpts) {
	fs.StringVar(&o.hubURL, "hub-url", "", "running Pebble HTTP base URL")
	fs.StringVar(&o.botID, "bot-id", "", "caller bot ID")
	fs.StringVar(&o.cfg, "config", "", "path to bots.json config file")
	fs.StringVar(&o.token, "token", "", "pebble API token")
}
func APICommandGroups() []string {
	return []string{"bot", "stage", "terminal", "card", "secret", "vault", "settings", "session", "cache", "routine", "workload", "task", "ripple", "memory", "node", "project", "desktop", "health", "sync"}
}
func runCommand(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "missing command")
		return 1
	}
	sub, rest := args[0], args[1:]
	var err error
	switch sub {
	case "bot":
		err = runBotCmd(ctx, rest, cwd, stdout, stderr)
	case "stage":
		err = runStageCmd(ctx, rest, cwd, stdout, stderr)
	case "terminal":
		err = runTerminalCmd(ctx, rest, cwd, stdout, stderr)
	case "card":
		err = runCardCmd(ctx, rest, cwd, stdout, stderr)
	case "secret":
		err = runSecretCmd(ctx, rest, cwd, stdout, stderr)
	case "vault":
		err = runVaultCmd(ctx, rest, cwd, stdout, stderr)
	case "settings":
		err = runSettingsCmd(ctx, rest, cwd, stdout, stderr)
	case "session":
		err = runSessionCmd(ctx, rest, cwd, stdout, stderr)
	case "cache":
		err = runCacheCmd(ctx, rest, cwd, stdout, stderr)
	case "routine":
		err = runRoutineCmd(ctx, rest, cwd, stdout, stderr)
	case "workload":
		err = runWorkloadCmd(ctx, rest, cwd, stdout, stderr)
	case "task":
		err = runTaskCmd(ctx, rest, cwd, stdout, stderr)
	case "ripple":
		err = runRippleCmd(ctx, rest, cwd, stdout, stderr)
	case "memory":
		err = runMemoryCmd(ctx, rest, cwd, stdout, stderr)
	case "node":
		err = runNodeCmd(ctx, rest, cwd, stdout, stderr)
	case "project":
		err = runProjectCmd(ctx, rest, cwd, stdout, stderr)
	case "desktop":
		err = runDesktopCmd(ctx, rest, cwd, stdout, stderr)
	case "health":
		err = runHealthCmd(ctx, rest, cwd, stdout, stderr)
	case "sync":
		err = runSyncCmd(ctx, rest, cwd, stdout, stderr)
	case "update":
		err = runUpdateCmd(ctx, rest, cwd, stdout, stderr)
	default:
		err = fmt.Errorf("unknown command %q", sub)
	}
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(stderr, "error: %v\n", err)
			var httpErr *pebbleapi.HTTPStatusError
			if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusUnauthorized {
				fmt.Fprintln(stderr, "hint: authenticate with PEBBLE_API_TOKEN, --token, or --config <bots.json>")
			}
		}
		return 1
	}
	return 0
}
func resolveClient(o connOpts, cwd string) *pebbleapi.Client {
	return pebbleapi.NewClientFromWorkspace(pebbleapi.Options{HubURL: o.hubURL, BotID: o.botID, ConfigPath: o.cfg, Token: o.token}, cwd)
}
func newSubFlagSet(name string, stderr io.Writer, co *connOpts) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	registerConnFlags(fs, co)
	return fs
}
func writeJSONOut(w io.Writer, raw []byte) error {
	_, err := fmt.Fprintln(w, pebbleapi.PrettyJSON(raw))
	return err
}
func readTextInput(inline, filePath, cwd string, inlineSet, fileSet bool, flagBase string) (string, bool, error) {
	if inlineSet && fileSet {
		return "", false, fmt.Errorf("cannot specify both --%s and --%s-file", flagBase, flagBase)
	}
	if fileSet {
		p := strings.TrimSpace(filePath)
		if p == "" {
			return "", false, fmt.Errorf("--%s-file cannot be empty", flagBase)
		}
		zzSet(!filepath.IsAbs(p) && cwd != "", &p, filepath.Join(cwd, p))
		b, err := os.ReadFile(p)
		if err != nil {
			return "", false, fmt.Errorf("read %s file: %w", flagBase, err)
		}
		return string(b), true, nil
	}
	if inlineSet {
		return inline, true, nil
	}
	return "", false, nil
}

type multiStringFlag []string

func (m *multiStringFlag) String() string { return strings.Join(*m, ",") }
func (m *multiStringFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

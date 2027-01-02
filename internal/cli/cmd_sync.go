package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

type syncConflictDTO struct {
	ConflictID      string `json:"conflictId"`
	Path            string `json:"path"`
	LocalHost       string `json:"localHost,omitempty"`
	RemoteHost      string `json:"remoteHost,omitempty"`
	WinnerHost      string `json:"winnerHost,omitempty"`
	ConflictHost    string `json:"conflictHost,omitempty"`
	ConflictPath    string `json:"conflictPath"`
	Status          string `json:"status"`
	Resolution      string `json:"resolution,omitempty"`
	ResolvedBy      string `json:"resolvedBy,omitempty"`
	CreatedAt       string `json:"createdAt"`
	ResolvedAt      string `json:"resolvedAt,omitempty"`
	LocalMissing    bool   `json:"localMissing,omitempty"`
	ConflictMissing bool   `json:"conflictMissing,omitempty"`
}

func runSyncCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stderr, `Usage:
  pebble sync conflicts list [--all] [--diff] [--json]
  pebble sync conflicts resolve <id> --action <keep_local|keep_conflict|keep_both> [--json]`)
		if len(args) == 0 {
			return errors.New("missing sync subcommand (conflicts)")
		}
		return flag.ErrHelp
	}
	switch args[0] {
	case "conflicts":
		return runSyncConflictsCmd(ctx, args[1:], cwd, stdout, stderr)
	default:
		return fmt.Errorf("unknown sync subcommand %q (want conflicts)", args[0])
	}
}

func runSyncConflictsCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stderr, `Usage:
  pebble sync conflicts list [--all] [--diff] [--json]
  pebble sync conflicts resolve <id> --action <keep_local|keep_conflict|keep_both> [--json]`)
		if len(args) == 0 {
			return errors.New("missing sync conflicts subcommand (list|resolve)")
		}
		return flag.ErrHelp
	}
	switch args[0] {
	case "list":
		return runSyncConflictsList(ctx, args[1:], cwd, stdout, stderr)
	case "resolve":
		return runSyncConflictsResolve(ctx, args[1:], cwd, stdout, stderr)
	default:
		return fmt.Errorf("unknown sync conflicts subcommand %q (want list|resolve)", args[0])
	}
}

func runSyncConflictsList(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("sync conflicts list", stderr, &co)
	includeAll := fs.Bool("all", false, "include resolved conflicts")
	includeDiff := fs.Bool("diff", false, "include file content previews")
	jsonOut := fs.Bool("json", false, "print raw structured JSON output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	c := resolveClient(co, cwd)
	body, err := c.ListSyncConflicts(ctx, *includeAll, *includeDiff)
	if err != nil {
		return err
	}
	if *jsonOut {
		return writeJSONOut(stdout, body)
	}
	var resp struct {
		Items []syncConflictDTO `json:"items"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return fmt.Errorf("parse sync conflicts: %w", err)
	}
	if len(resp.Items) == 0 {
		_, err := fmt.Fprintln(stdout, "No sync conflicts.")
		return err
	}
	tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "ID\tSTATUS\tPATH\tWINNER\tCONFLICT_HOST\tCOPY\tCREATED_AT")
	for _, it := range resp.Items {
		status := it.Status
		if it.Resolution != "" {
			status = status + "(" + it.Resolution + ")"
		}
		winner := cmp.Or(strings.TrimSpace(it.WinnerHost), "-")
		conflictHost := cmp.Or(strings.TrimSpace(it.ConflictHost), strings.TrimSpace(it.RemoteHost), "-")
		copyState := cmp.Or(strings.TrimSpace(it.ConflictPath), "-")
		if it.ConflictMissing {
			copyState = "MISSING"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			it.ConflictID, status, it.Path, winner, conflictHost, copyState, it.CreatedAt)
	}
	return tw.Flush()
}

func runSyncConflictsResolve(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	var co connOpts
	fs := newSubFlagSet("sync conflicts resolve", stderr, &co)
	idFlag := fs.String("id", "", "conflict ID to resolve (optional if passed as positional argument)")
	action := fs.String("action", "", "resolution action: keep_local, keep_conflict, or keep_both")
	jsonOut := fs.Bool("json", false, "print raw structured JSON output")

	// Support positional <id> placed either before or after flags
	// (e.g. `pebble sync conflicts resolve cf_123 --action keep_local`).
	var leadingID string
	parseArgs := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		leadingID = strings.TrimSpace(args[0])
		parseArgs = args[1:]
	}
	if err := fs.Parse(parseArgs); err != nil {
		return err
	}
	conflictID := cmp.Or(strings.TrimSpace(*idFlag), leadingID)
	if fs.NArg() > 0 {
		if conflictID == "" && fs.NArg() == 1 {
			conflictID = strings.TrimSpace(fs.Arg(0))
		} else {
			return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
		}
	}
	if conflictID == "" {
		return errors.New("conflict ID is required (usage: pebble sync conflicts resolve <id> --action keep_local|keep_conflict|keep_both)")
	}
	act := strings.ToLower(strings.TrimSpace(*action))
	switch act {
	case "keep_local", "keep_conflict", "keep_both":
	default:
		return fmt.Errorf("--action is required and must be keep_local, keep_conflict, or keep_both (got %q)", *action)
	}
	c := resolveClient(co, cwd)
	body, err := c.ResolveSyncConflict(ctx, conflictID, act)
	if err != nil {
		return err
	}
	if *jsonOut {
		return writeJSONOut(stdout, body)
	}
	var resp struct {
		OK       bool            `json:"ok"`
		Conflict syncConflictDTO `json:"conflict"`
	}
	if err := json.Unmarshal(body, &resp); err == nil && resp.Conflict.ConflictID != "" {
		_, err = fmt.Fprintf(stdout, "Resolved %s (%s): %s\n", resp.Conflict.ConflictID, cmp.Or(resp.Conflict.Resolution, act), resp.Conflict.Path)
		return err
	}
	return writeJSONOut(stdout, body)
}

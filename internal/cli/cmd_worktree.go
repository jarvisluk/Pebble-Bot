package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"bot-hub/internal/pebbleapi"
)

// --- worktree ---

func runWorktreeMain(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) int {
	if err := runWorktreeCmd(ctx, args, cwd, stdout, stderr); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(stderr, "error: %v\n", err)
		}
		return 1
	}
	return 0
}

func runWorktreeCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble worktree <list|prune|remove> [flags]")
	}
	action := args[0]
	rest := args[1:]
	var co connOpts

	switch action {
	case "list":
		fs := newSubFlagSet("worktree list", stderr, &co)
		botID := fs.String("bot", "", "optional bot ID filter")
		repo := fs.String("repo", "", "optional git repository root filter")
		status := fs.String("status", "", "optional worktree state filter (active|waiting|terminal_clean|terminal_dirty|orphan)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.ListWorktrees(ctx, pebbleapi.WorktreeListRequest{
			BotID:    *botID,
			RepoRoot: *repo,
			Status:   *status,
		})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "prune":
		fs := newSubFlagSet("worktree prune", stderr, &co)
		botID := fs.String("bot", "", "optional bot ID filter")
		repo := fs.String("repo", "", "optional git repository root filter")
		dryRun := fs.Bool("dry-run", false, "preview worktrees that would be removed without deleting anything")
		includeDirty := fs.Bool("include-dirty", false, "also remove terminal worktrees that have uncommitted changes")
		olderThan := fs.Int("older-than", 0, "only prune terminal/orphan entries older than N hours")
		orphanOnly := fs.Bool("orphan-only", false, "only prune unreferenced orphan directories/branches")
		var taskIDs multiStringFlag
		fs.Var(&taskIDs, "task-id", "limit pruning to specific task IDs (repeatable or comma-separated)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		var parsedTaskIDs []string
		for _, item := range taskIDs {
			for _, part := range strings.Split(item, ",") {
				if p := strings.TrimSpace(part); p != "" {
					parsedTaskIDs = append(parsedTaskIDs, p)
				}
			}
		}
		c := resolveClient(co, cwd)
		body, err := c.PruneWorktrees(ctx, pebbleapi.WorktreePruneRequest{
			BotID:          *botID,
			RepoRoot:       *repo,
			DryRun:         *dryRun,
			IncludeDirty:   *includeDirty,
			OlderThanHours: *olderThan,
			TaskIDs:        parsedTaskIDs,
			OrphanOnly:     *orphanOnly,
		})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "remove":
		fs := newSubFlagSet("worktree remove", stderr, &co)
		id := fs.String("id", "", "worktree entry ID (taskId or orphan:... ID)")
		force := fs.Bool("force", false, "force remove even if uncommitted changes exist")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		wtID := strings.TrimSpace(*id)
		if wtID == "" {
			return errors.New("--id is required")
		}
		c := resolveClient(co, cwd)
		body, err := c.RemoveWorktree(ctx, wtID, *force)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	default:
		return fmt.Errorf("unknown worktree action %q (expected list|prune|remove)", action)
	}
}

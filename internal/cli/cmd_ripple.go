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

func runRippleCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble ripple <start|list|status|add|post|read|diff|model|land|retire|close|pause|resume> [flags]")
	}
	action, rest := args[0], args[1:]
	var co connOpts
	switch action {
	case "start":
		fs := newSubFlagSet("ripple start", stderr, &co)
		botID, title, goal, goalFile, workdir, device, projectID, workspaceID := fs.String("bot", "", "target bot ID (defaults to current bot)"), fs.String("title", "", "optional Ripple title"), fs.String("goal", "", "Ripple goal description"), fs.String("goal-file", "", "path to file containing goal"), fs.String("workdir", "", "project working directory for this Ripple"), fs.String("device", "", "optional target device ID (default local, or inherited from bot project focus)"), fs.String("project", "", "optional synced project ID"), fs.String("workspace-id", "", "optional workspace ID on the target device")
		targetBranch, landToMain, setupCmd, maxTurns, stallSec, noStage := fs.String("target-branch", "", "integration git branch for landing member worktrees (auto-generated as pebble/<slug>-<id> on git repos unless --land-to-main is set; prefer --land-to-main unless held for review)"), fs.Bool("land-to-main", false, "land verified worker edits directly onto the main checkout instead of creating an integration branch (recommended unless held for review)"), fs.String("setup-cmd", "", "optional shell command to bootstrap fresh member worktrees"), fs.Int("max-turns", 0, "optional max turns budget across members"), fs.Int("stall-sec", 0, "optional idle watchdog threshold in seconds"), fs.Bool("no-stage", false, "do not submit a Stage jump card")
		membersJSON, membersFile := fs.String("members-json", "", "optional JSON array of member specs to spawn immediately with the Ripple"), fs.String("members-file", "", "path to JSON file containing member specs array")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		gText, hasGoal, err := readTextInput(*goal, *goalFile, cwd, *goal != "", *goalFile != "", "goal")
		if err != nil {
			return err
		}
		if !hasGoal && fs.NArg() > 0 {
			gText = strings.Join(fs.Args(), " ")
			hasGoal = strings.TrimSpace(gText) != ""
		}
		if !hasGoal && strings.TrimSpace(*title) == "" {
			return errors.New("--goal (or --title) is required")
		}
		var members []pebbleapi.RippleAddMembersRequest
		mText, hasMembers, err := readTextInput(*membersJSON, *membersFile, cwd, *membersJSON != "", *membersFile != "", "members")
		if err != nil {
			return err
		}
		if hasMembers {
			if err := json.Unmarshal([]byte(mText), &members); err != nil {
				return fmt.Errorf("invalid --members-json/--members-file: %w", err)
			}
		}
		openStage, c := !*noStage, resolveClient(co, cwd)
		body, err := c.CreateRipple(ctx, pebbleapi.RippleCreateRequest{BotID: *botID, Title: *title, Goal: gText, Workdir: *workdir, DeviceID: *device, ProjectID: *projectID, WorkspaceID: *workspaceID, TargetBranch: *targetBranch, LandToMain: *landToMain, SetupCmd: *setupCmd, MaxTurns: *maxTurns, StallTimeoutSec: *stallSec, OpenStage: &openStage, Members: members})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "list":
		fs := newSubFlagSet("ripple list", stderr, &co)
		botID, all, status, limit := fs.String("bot", "", "target bot ID (defaults to current bot)"), fs.Bool("all", false, "list Ripples across all accessible bots"), fs.String("status", "", "optional status filter (active|paused|completed|cancelled)"), fs.Int("limit", 0, "max ripples to return")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.ListRipples(ctx, pebbleapi.RippleListRequest{BotID: *botID, All: *all, Status: *status, Limit: *limit})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "status", "get":
		fs := newSubFlagSet("ripple status", stderr, &co)
		id := fs.String("id", "", "ripple ID (defaults to PEBBLE_RIPPLE_ID)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		zzIf(*id == "" && fs.NArg() > 0, func() { *id = fs.Arg(0) })
		c := resolveClient(co, cwd)
		body, err := c.GetRipple(ctx, *id)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "add":
		fs := newSubFlagSet("ripple add", stderr, &co)
		id, alias, role, brief, briefFile, count := fs.String("id", "", "ripple ID (defaults to PEBBLE_RIPPLE_ID)"), fs.String("alias", "", "member alias (lowercase, e.g. parser, verifier)"), fs.String("role", "", "member role (worker|verifier|reviewer)"), fs.String("brief", "", "public assignment brief"), fs.String("brief-file", "", "path to file containing brief"), fs.Int("count", 1, "spawn N homogeneous copies (<alias>-1..<alias>-N)")
		var slices multiStringFlag
		fs.Var(&slices, "slice", "per-member slice task (repeatable; spawns <alias>-1..<alias>-K)")
		var dependsOn multiStringFlag
		fs.Var(&dependsOn, "depends-on", "upstream same-Ripple member alias(es) to wait for before running (repeatable or comma-separated)")
		harnessName, model, isolation, includeDirtyFlag, noDirty, branch, targetBranch, landToMainFlag, workdir, setupCmd := fs.String("harness", "", "optional harness override"), fs.String("model", "", "optional model override"), fs.String("isolation", "", "workspace isolation (current|worktree|temp_dir; workers default to worktree on git repos)"), fs.Bool("include-dirty", false, "copy uncommitted main workspace changes into worker worktree (default false: starts from clean HEAD)"), fs.Bool("no-dirty", false, "do not copy uncommitted main workspace changes into worktree (default behavior)"), fs.String("branch", "", "optional custom Git branch name for a single worker worktree"), fs.String("target-branch", "", "optional per-member integration branch override for cross-repo landing"), fs.Bool("land-to-main", false, "land this member onto its repository main checkout"), fs.String("workdir", "", "optional working directory"), fs.String("setup-cmd", "", "optional shell command to bootstrap fresh worktrees")
		device, workspaceID, projectID, fromRef, permMode, forkFrom, timeout := fs.String("device", "", "optional target device ID (default local)"), fs.String("workspace-id", "", "optional remote workspace ID"), fs.String("project", "", "optional synced project ID"), fs.String("from-ref", "", "optional starting Git ref for worktree handoff (e.g. refs/nodes/<node>/heads/<branch>)"), fs.String("permission-mode", "", "optional permission mode (auto|ask|plan)"), fs.String("fork-from", "", "optional source member alias or 'coordinator' to fork context from"), fs.Int("timeout", 0, "optional per-turn timeout in seconds")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		bText, hasBrief, err := readTextInput(*brief, *briefFile, cwd, *brief != "", *briefFile != "", "brief")
		if err != nil {
			return err
		}
		zzIf(!hasBrief && fs.NArg() > 0, func() { bText = strings.Join(fs.Args(), " ") })
		if strings.TrimSpace(*alias) == "" {
			return errors.New("--alias is required")
		}
		var includeDirty *bool
		if *noDirty {
			v := false
			includeDirty = &v
		} else {
			fs.Visit(func(f *flag.Flag) {
				if f.Name == "include-dirty" {
					v := *includeDirtyFlag
					includeDirty = &v
				}
			})
		}
		var landToMain *bool
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "land-to-main" {
				v := *landToMainFlag
				landToMain = &v
			}
		})
		c := resolveClient(co, cwd)
		body, err := c.AddRippleMembers(ctx, pebbleapi.RippleAddMembersRequest{RippleID: *id, Alias: *alias, Role: *role, Brief: bText, Count: *count, Tasks: slices, DependsOn: dependsOn, Harness: *harnessName, Model: *model, Isolation: *isolation, IncludeDirty: includeDirty, Workdir: *workdir, SetupCmd: *setupCmd, DeviceID: *device, WorkspaceID: *workspaceID, ProjectID: *projectID, FromRef: *fromRef, Branch: *branch, TargetBranch: *targetBranch, LandToMain: landToMain, PermissionMode: *permMode, ForkFrom: *forkFrom, TimeoutSec: *timeout})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "post":
		fs := newSubFlagSet("ripple post", stderr, &co)
		id, bodyText, bodyFile, kind, authorKind, authorAlias := fs.String("id", "", "ripple ID (defaults to PEBBLE_RIPPLE_ID)"), fs.String("body", "", "board post markdown body"), fs.String("body-file", "", "path to file containing body"), fs.String("kind", "", "post kind (brief|update|question|review|decision)"), fs.String("author-kind", "", "optional author kind override"), fs.String("author-alias", "", "optional author alias override")
		var mentions multiStringFlag
		fs.Var(&mentions, "mention", "explicit mention alias (repeatable)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		txt, hasTxt, err := readTextInput(*bodyText, *bodyFile, cwd, *bodyText != "", *bodyFile != "", "body")
		if err != nil {
			return err
		}
		zzIf(!hasTxt && fs.NArg() > 0, func() { txt = strings.Join(fs.Args(), " ") })
		if strings.TrimSpace(txt) == "" {
			return errors.New("--body is required")
		}
		c := resolveClient(co, cwd)
		resp, err := c.PostRippleBoard(ctx, pebbleapi.RipplePostRequest{RippleID: *id, AuthorKind: *authorKind, AuthorAlias: *authorAlias, Kind: *kind, Body: txt, Mentions: mentions})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, resp)
	case "read":
		fs := newSubFlagSet("ripple read", stderr, &co)
		id, afterSeq, limit, member := fs.String("id", "", "ripple ID (defaults to PEBBLE_RIPPLE_ID)"), fs.Int64("after-seq", 0, "return posts with seq > after-seq"), fs.Int("limit", 0, "max posts to return"), fs.String("member", "", "filter posts by author or @mention alias")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		zzIf(*id == "" && fs.NArg() > 0, func() { *id = fs.Arg(0) })
		c := resolveClient(co, cwd)
		resp, err := c.ReadRipple(ctx, pebbleapi.RippleReadRequest{RippleID: *id, AfterSeq: *afterSeq, Limit: *limit, Member: *member})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, resp)
	case "diff":
		fs := newSubFlagSet("ripple diff", stderr, &co)
		id, alias := fs.String("id", "", "ripple ID (defaults to PEBBLE_RIPPLE_ID)"), fs.String("alias", "", "member alias whose diff to inspect")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		zzIf(*alias == "" && fs.NArg() > 0, func() { *alias = fs.Arg(0) })
		c := resolveClient(co, cwd)
		resp, err := c.RippleMemberDiff(ctx, *id, *alias)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, resp)
	case "model":
		fs := newSubFlagSet("ripple model", stderr, &co)
		id, alias, harnessName, model, reason, noResume := fs.String("id", "", "ripple ID (defaults to PEBBLE_RIPPLE_ID)"), fs.String("alias", "", "target member alias"), fs.String("harness", "", "optional new harness"), fs.String("model", "", "optional new model"), fs.String("reason", "", "reason for switching model"), fs.Bool("no-resume", false, "do not immediately wake a paused member after switching")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		zzIf(*alias == "" && fs.NArg() > 0, func() { *alias = fs.Arg(0) })
		var resume *bool
		if *noResume {
			v := false
			resume = &v
		}
		c := resolveClient(co, cwd)
		resp, err := c.SwitchRippleMemberModel(ctx, pebbleapi.RippleModelSwitchRequest{RippleID: *id, Alias: *alias, Harness: *harnessName, Model: *model, Reason: *reason, Resume: resume})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, resp)
	case "land":
		fs := newSubFlagSet("ripple land", stderr, &co)
		id, alias, removeWorktree := fs.String("id", "", "ripple ID (defaults to PEBBLE_RIPPLE_ID)"), fs.String("alias", "", "member alias whose worktree to land"), fs.Bool("remove-worktree", false, "remove the member's worktree and branch after landing and complete the member (recommended when no further turns are needed)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		zzIf(*alias == "" && fs.NArg() > 0, func() { *alias = fs.Arg(0) })
		c := resolveClient(co, cwd)
		resp, err := c.LandRippleMember(ctx, *id, *alias, *removeWorktree)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, resp)
	case "retire":
		fs := newSubFlagSet("ripple retire", stderr, &co)
		id, alias, force := fs.String("id", "", "ripple ID (defaults to PEBBLE_RIPPLE_ID)"), fs.String("alias", "", "member alias to retire"), fs.Bool("force", false, "retire even if unlanded worktree edits exist")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		zzIf(*alias == "" && fs.NArg() > 0, func() { *alias = fs.Arg(0) })
		c := resolveClient(co, cwd)
		resp, err := c.RetireRippleMember(ctx, *id, *alias, *force)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, resp)
	case "close", "pause", "resume":
		fs := newSubFlagSet("ripple "+action, stderr, &co)
		id, status, summary, cleanupDefault := fs.String("id", "", "ripple ID (defaults to PEBBLE_RIPPLE_ID)"), fs.String("status", "", "target status (completed|cancelled|paused|active)"), fs.String("summary", "", "closing summary posted to board"), action == "close"
		cleanup, force := fs.Bool("cleanup-worktrees", cleanupDefault, "remove clean/landed member worktrees, temp_dirs, and hidden refs on close (default true for close; preserves dirty worktrees unless --force)"), fs.Bool("force", false, "also remove dirty member worktrees with unlanded changes when cleaning up")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		zzIf(*id == "" && fs.NArg() > 0, func() { *id = fs.Arg(0) })
		targetStatus := strings.TrimSpace(*status)
		if targetStatus == "" {
			switch action {
			case "pause":
				targetStatus = "paused"
			case "resume":
				targetStatus = "active"
			default:
				targetStatus = "completed"
			}
		}
		c := resolveClient(co, cwd)
		resp, err := c.UpdateRipple(ctx, pebbleapi.RippleUpdateRequest{RippleID: *id, Status: &targetStatus, Summary: *summary, CleanupWorktrees: *cleanup || *force, ForceCleanupWorktrees: *force})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, resp)
	default:
		return fmt.Errorf("unknown ripple action %q (expected start|list|status|add|post|read|diff|model|land|retire|close|pause|resume)", action)
	}
}

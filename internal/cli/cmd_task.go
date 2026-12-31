package cli

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

func runTaskCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble task <list|get|spawn|read|send|cancel|keep-waiting|approve|diff|rollback|land|update> [flags]")
	}
	action, rest := args[0], args[1:]
	var co connOpts
	switch action {
	case "list":
		fs := newSubFlagSet("task list", stderr, &co)
		botID, kind, status, rippleID, limit := fs.String("bot", "", "target bot ID (defaults to current bot)"), fs.String("kind", "", "filter by kind (worker|routine|desktop)"), fs.String("status", "", "filter by status"), fs.String("ripple", "", "filter by ripple ID"), fs.Int("limit", 0, "max tasks to return")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.ListTasks(ctx, pebbleapi.TaskListRequest{BotID: *botID, Kind: *kind, Status: *status, RippleID: *rippleID, Limit: *limit})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "get":
		fs := newSubFlagSet("task get", stderr, &co)
		id := fs.String("id", "", "task ID")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapTaskRead, "task get"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		tid := strings.TrimSpace(*id)
		if tid == "" {
			return errors.New("--id is required")
		}
		body, err := c.GetTask(ctx, tid)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "spawn":
		fs := newSubFlagSet("task spawn", stderr, &co)
		botID, title, prompt, promptFile, kind, device, workspaceID, projectID := fs.String("bot", "", "target bot ID (defaults to current bot)"), fs.String("title", "", "optional task title"), fs.String("prompt", "", "task prompt"), fs.String("prompt-file", "", "path to file containing prompt"), fs.String("kind", "", "task kind (worker|desktop)"), fs.String("device", "", "target device ID (default local)"), fs.String("workspace-id", "", "optional authorized workspace ID on a remote node"), fs.String("project", "", "optional synced project ID")
		fromRef, branch, isolation, includeDirty, setupCmd, harnessName, model, permMode := fs.String("from-ref", "", "optional starting Git ref for worktree handoff (e.g. refs/nodes/<node>/heads/<branch>)"), fs.String("branch", "", "optional custom Git branch name for isolated worktree (defaults to pebble/<slug>-<id>)"), fs.String("isolation", "", "optional code isolation mode (current|worktree|temp_dir; external Git repos default to worktree)"), fs.Bool("include-dirty", false, "copy uncommitted main workspace changes into isolated worktree (default false: starts from clean HEAD)"), fs.String("setup-cmd", "", "optional shell command to bootstrap a fresh isolated worktree"), fs.String("harness", "", "optional harness override"), fs.String("model", "", "optional model override"), fs.String("permission-mode", "", "optional permission mode (auto|ask|plan)")
		workdir, delivery, allowNonWake := fs.String("workdir", "", "optional working directory"), fs.String("delivery", "", "delivery mode (wake|receipt|silent; default wake; dev/worktree/project tasks enforce wake unless --allow-non-wake)"), fs.Bool("allow-non-wake", false, "explicitly allow receipt/silent delivery on dev/worktree/project tasks")
		var dependsOn multiStringFlag
		fs.Var(&dependsOn, "depends-on", "parent task ID dependency to wait for before auto-starting (repeatable or comma-separated; use to chain dependent tasks instead of verbal Wave plans)")
		parentTask, timeout := fs.String("parent-task", "", "optional parent task ID"), fs.Int("timeout", 0, "optional timeout in seconds")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		var includeDirtyPtr *bool
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "include-dirty" {
				v := *includeDirty
				includeDirtyPtr = &v
			}
		})
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapTaskMutate, "task spawn"); err != nil {
			return err
		}
		pText, hasPrompt, err := readTextInput(*prompt, *promptFile, cwd, *prompt != "", *promptFile != "", "prompt")
		if err != nil {
			return err
		}
		if !hasPrompt && fs.NArg() > 0 {
			pText = strings.Join(fs.Args(), " ")
			hasPrompt = strings.TrimSpace(pText) != ""
		}
		if !hasPrompt || strings.TrimSpace(pText) == "" {
			return errors.New("--prompt (or --prompt-file / positional text) is required")
		}
		if c.ResolveBotID(*botID) == "" {
			return errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
		}
		var deps []string
		for _, item := range dependsOn {
			for _, part := range strings.Split(item, ",") {
				if p := strings.TrimSpace(part); p != "" {
					deps = append(deps, p)
				}
			}
		}
		body, err := c.SpawnTask(ctx, pebbleapi.TaskSpawnRequest{BotID: *botID, Title: *title, Prompt: pText, Kind: *kind, DeviceID: *device, WorkspaceID: *workspaceID, ProjectID: *projectID, FromRef: *fromRef, Branch: *branch, Isolation: *isolation, IncludeDirty: includeDirtyPtr, SetupCmd: *setupCmd, Harness: *harnessName, Model: *model, PermissionMode: *permMode, Workdir: *workdir, Delivery: *delivery, AllowNonWake: *allowNonWake, DependsOn: deps, ParentTaskID: *parentTask, TimeoutSec: *timeout})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "read":
		fs := newSubFlagSet("task read", stderr, &co)
		id, afterSeq, limit := fs.String("id", "", "task ID"), fs.Int64("after-seq", 0, "return events with seq > after-seq"), fs.Int("limit", 200, "max events to return")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapTaskRead, "task read"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		tid := strings.TrimSpace(*id)
		if tid == "" {
			return errors.New("--id is required")
		}
		combined, err := c.ReadTask(ctx, pebbleapi.TaskReadRequest{TaskID: tid, AfterSeq: *afterSeq, Limit: *limit})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, combined)
	case "send":
		fs := newSubFlagSet("task send", stderr, &co)
		id, msg := fs.String("id", "", "task ID"), fs.String("message", "", "follow-up message")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapTaskMutate, "task send"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			if *id = fs.Arg(0); *msg == "" && fs.NArg() > 1 {
				*msg = strings.Join(fs.Args()[1:], " ")
			}
		} else if *msg == "" && fs.NArg() > 0 {
			*msg = strings.Join(fs.Args(), " ")
		}
		tid := strings.TrimSpace(*id)
		if tid == "" || strings.TrimSpace(*msg) == "" {
			return errors.New("--id and --message are required")
		}
		body, err := c.SendTask(ctx, tid, *msg)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "cancel":
		fs := newSubFlagSet("task cancel", stderr, &co)
		id := fs.String("id", "", "task ID")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapTaskMutate, "task cancel"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		tid := strings.TrimSpace(*id)
		if tid == "" {
			return errors.New("--id is required")
		}
		body, err := c.CancelTask(ctx, tid)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "keep-waiting":
		fs := newSubFlagSet("task keep-waiting", stderr, &co)
		id, extendMinutes, reason := fs.String("id", "", "task ID"), fs.Int("extend-minutes", 0, "optional minutes to extend stall monitoring window (default uses task phase threshold)"), fs.String("reason", "", "required verification evidence explaining what you inspected and why the task is still making progress")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapTaskMutate, "task keep-waiting"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		tid := strings.TrimSpace(*id)
		if tid == "" {
			return errors.New("--id is required")
		}
		if strings.TrimSpace(*reason) == "" {
			return errors.New("--reason is required: inspect task progress first (e.g. task_read, logs, workspace) and provide concrete verification evidence")
		}
		body, err := c.KeepWaitingTaskWithOptions(ctx, pebbleapi.TaskKeepWaitingRequest{
			TaskID:        tid,
			ExtendMinutes: *extendMinutes,
			Reason:        *reason,
		})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "approve":
		fs := newSubFlagSet("task approve", stderr, &co)
		id, decision, optionID, reason := fs.String("id", "", "approval ID"), fs.String("decision", "", "decision (allow_once|allow_always|reject)"), fs.String("option-id", "", "optional option ID"), fs.String("reason", "", "optional reason")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.CheckLive(ctx, pebbleapi.CapTaskApprove, "task approve"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		aid := strings.TrimSpace(*id)
		if aid == "" || strings.TrimSpace(*decision) == "" {
			return errors.New("--id and --decision are required")
		}
		body, err := c.ApproveTask(ctx, pebbleapi.TaskApproveRequest{ApprovalID: aid, Decision: *decision, OptionID: *optionID, Reason: *reason})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "diff":
		fs := newSubFlagSet("task diff", stderr, &co)
		id := fs.String("id", "", "task ID")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapTaskRead, "task diff"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		tid := strings.TrimSpace(*id)
		if tid == "" {
			return errors.New("--id is required")
		}
		body, err := c.TaskDiff(ctx, tid)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "rollback":
		fs := newSubFlagSet("task rollback", stderr, &co)
		id, removeWorktree := fs.String("id", "", "task ID"), fs.Bool("remove-worktree", false, "remove the isolated worktree and branch")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapTaskMutate, "task rollback"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		tid := strings.TrimSpace(*id)
		if tid == "" {
			return errors.New("--id is required")
		}
		body, err := c.TaskRollback(ctx, tid, *removeWorktree)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "land":
		fs := newSubFlagSet("task land", stderr, &co)
		id, removeWorktree, landToMain, commitMessage := fs.String("id", "", "task ID"), fs.Bool("remove-worktree", false, "remove the temporary worktree directory after landing cleanly (recommended once verified)"), fs.Bool("land-to-main", false, "apply verified changes directly onto the main checkout instead of leaving them on a standalone task branch (recommended unless held for review)"), fs.String("commit-message", "", "optional commit message when committing changes on the task/target branch")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapTaskMutate, "task land"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		tid := strings.TrimSpace(*id)
		if tid == "" {
			return errors.New("--id is required")
		}
		body, err := c.TaskLandWithOptions(ctx, tid, pebbleapi.TaskLandOptions{RemoveWorktree: *removeWorktree, LandToMain: *landToMain, CommitMessage: *commitMessage})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "update":
		fs := newSubFlagSet("task update", stderr, &co)
		id, harnessName, model, permMode := fs.String("id", "", "task ID"), fs.String("harness", "", "optional new harness"), fs.String("model", "", "optional new model"), fs.String("permission-mode", "", "optional new permission mode (auto|ask|plan)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapTaskMutate, "task update"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		tid := strings.TrimSpace(*id)
		if tid == "" {
			return errors.New("--id is required")
		}
		req := pebbleapi.TaskUpdateRequest{TaskID: tid}
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "harness":
				v := *harnessName
				req.Harness = &v
			case "model":
				v := *model
				req.Model = &v
			case "permission-mode":
				v := *permMode
				req.PermissionMode = &v
			}
		})
		if req.Harness == nil && req.Model == nil && req.PermissionMode == nil {
			return errors.New("at least one of --harness, --model, or --permission-mode is required")
		}
		body, err := c.TaskUpdate(ctx, req)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	default:
		return fmt.Errorf("unknown task action %q (expected list|get|spawn|read|send|cancel|keep-waiting|approve|diff|rollback|land|update)", action)
	}
}

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/project"
)

func runProjectCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble project <list|get|create|add|init|update|delete|remove|attach|checkout|sync|status|log|diff|context|focus> [flags]")
	}
	action := args[0]
	rest := args[1:]
	var co connOpts

	switch action {
	case "list":
		fs := newSubFlagSet("project list", stderr, &co)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.ListProjects(ctx)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "get":
		fs := newSubFlagSet("project get", stderr, &co)
		id := fs.String("id", "", "project ID")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapProjectRead, "project get"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		pid := strings.TrimSpace(*id)
		if pid == "" {
			return errors.New("--id is required")
		}
		body, err := c.GetProject(ctx, pid)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "create", "add", "init":
		fs := newSubFlagSet("project "+action, stderr, &co)
		id := fs.String("id", "", "unique project ID slug")
		name := fs.String("name", "", "display name")
		desc := fs.String("description", "", "project description")
		defaultBranch := fs.String("default-branch", "", "default branch name")
		upstreamURL := fs.String("upstream-url", "", "optional read-only upstream Git URL (no embedded credentials)")
		upstreamCredEnv := fs.String("upstream-cred-env", "", "optional env var name for upstream auth (e.g. GITHUB_TOKEN)")
		upstreamInterval := fs.Int("upstream-interval", 0, "optional upstream mirror fetch interval in seconds")
		mirrorFetch := fs.Bool("mirror-fetch", true, "enable periodic read-only upstream mirror fetch")
		relayMode := fs.String("relay-mode", "", "relay mode (hub_mirror|external)")
		relayURL := fs.String("relay-url", "", "external relay Git URL (required when relay-mode=external)")
		refNamespace := fs.String("ref-namespace", "", "custom ref namespace prefix (default refs/nodes)")
		relayCredEnv := fs.String("relay-cred-env", "", "optional env var name for external relay auth")
		autoPush := fs.Bool("auto-push", true, "enable automatic push on local ref changes")
		autoFetch := fs.Bool("auto-fetch", true, "enable automatic fetch on peer sync notifications")
		interval := fs.Int("interval", 0, "periodic sync interval in seconds")
		autoFF := fs.String("auto-ff", "", "auto fast-forward policy (off|non_current|clean_current)")
		shadowWIP := fs.Bool("shadow-wip", false, "enable opt-in tracked dirty WIP snapshot pushing")
		attachPath := fs.String("attach-path", "", "optional local or node repository path to attach initially")
		attachNode := fs.String("attach-node", "", "optional target node ID for initial mount (default local)")
		attachWorkspaceID := fs.String("attach-workspace-id", "", "optional workspace ID for initial mount")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapProjectRegister, "project "+action); err != nil {
			return err
		}
		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		pid := strings.TrimSpace(*id)
		hasMount := strings.TrimSpace(*attachPath) != "" || strings.TrimSpace(*attachWorkspaceID) != ""
		if pid == "" && strings.TrimSpace(*name) == "" && !hasMount {
			return errors.New("--id, --name, or --attach-path is required")
		}
		if visited["interval"] && *interval < 0 {
			return errors.New("--interval must be >= 0")
		}
		if visited["upstream-interval"] && *upstreamInterval < 0 {
			return errors.New("--upstream-interval must be >= 0")
		}

		req := pebbleapi.ProjectAddRequest{
			ID:            pid,
			Name:          *name,
			Description:   *desc,
			DefaultBranch: *defaultBranch,
		}
		if visited["relay-mode"] || visited["relay-url"] || visited["ref-namespace"] || visited["relay-cred-env"] {
			req.Relay = &project.RelayConfig{
				Mode:         *relayMode,
				URL:          *relayURL,
				RefNamespace: *refNamespace,
				CredEnvVar:   *relayCredEnv,
			}
		}
		if visited["upstream-url"] || visited["upstream-cred-env"] || visited["upstream-interval"] || visited["mirror-fetch"] {
			u := &project.UpstreamConfig{
				URL:        *upstreamURL,
				CredEnvVar: *upstreamCredEnv,
			}
			if visited["upstream-interval"] {
				u.IntervalSec = *upstreamInterval
			}
			if visited["mirror-fetch"] {
				v := *mirrorFetch
				u.MirrorFetch = &v
			}
			req.Upstream = u
		}
		if visited["auto-push"] || visited["auto-fetch"] || visited["interval"] || visited["auto-ff"] || visited["shadow-wip"] {
			s := &project.SyncPolicy{
				AutoFastForward: *autoFF,
			}
			if visited["auto-push"] {
				v := *autoPush
				s.AutoPush = &v
			}
			if visited["auto-fetch"] {
				v := *autoFetch
				s.AutoFetch = &v
			}
			if visited["interval"] {
				s.IntervalSec = *interval
			}
			if visited["shadow-wip"] {
				s.ShadowWIP = *shadowWIP
			}
			req.Sync = s
		}
		if visited["attach-path"] || visited["attach-node"] || visited["attach-workspace-id"] {
			nodeID := strings.TrimSpace(*attachNode)
			p := resolveLocalProjectPath(*attachPath, nodeID, cwd)
			req.InitialMount = &pebbleapi.ProjectInitialMount{
				NodeID:      nodeID,
				WorkspaceID: strings.TrimSpace(*attachWorkspaceID),
				Path:        p,
			}
		}

		body, err := c.AddProject(ctx, req)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "update":
		fs := newSubFlagSet("project update", stderr, &co)
		id := fs.String("id", "", "project ID")
		name := fs.String("name", "", "new display name")
		desc := fs.String("description", "", "new description")
		defaultBranch := fs.String("default-branch", "", "new default branch name")
		relayMode := fs.String("relay-mode", "", "relay mode (hub_mirror|external)")
		relayURL := fs.String("relay-url", "", "external relay Git URL")
		refNamespace := fs.String("ref-namespace", "", "custom ref namespace prefix")
		relayCredEnv := fs.String("relay-cred-env", "", "env var name for external relay auth")
		upstreamURL := fs.String("upstream-url", "", "read-only upstream Git URL")
		upstreamCredEnv := fs.String("upstream-cred-env", "", "env var name for upstream auth")
		upstreamInterval := fs.Int("upstream-interval", 0, "upstream mirror fetch interval in seconds")
		mirrorFetch := fs.Bool("mirror-fetch", true, "enable periodic read-only upstream mirror fetch")
		autoPush := fs.Bool("auto-push", true, "enable automatic push on local ref changes")
		autoFetch := fs.Bool("auto-fetch", true, "enable automatic fetch on peer sync notifications")
		interval := fs.Int("interval", 0, "periodic sync interval in seconds")
		autoFF := fs.String("auto-ff", "", "auto fast-forward policy (off|non_current|clean_current)")
		shadowWIP := fs.Bool("shadow-wip", false, "enable tracked dirty WIP snapshot pushing")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapProjectAdmin, "project update"); err != nil {
			return err
		}
		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		pid := strings.TrimSpace(*id)
		if pid == "" {
			return errors.New("--id is required")
		}
		if visited["interval"] && *interval < 0 {
			return errors.New("--interval must be >= 0")
		}
		if visited["upstream-interval"] && *upstreamInterval < 0 {
			return errors.New("--upstream-interval must be >= 0")
		}

		var req pebbleapi.ProjectUpdateRequest
		if visited["name"] {
			v := strings.TrimSpace(*name)
			req.Name = &v
		}
		if visited["description"] {
			v := strings.TrimSpace(*desc)
			req.Description = &v
		}
		if visited["default-branch"] {
			v := strings.TrimSpace(*defaultBranch)
			req.DefaultBranch = &v
		}
		if visited["relay-mode"] || visited["relay-url"] || visited["ref-namespace"] || visited["relay-cred-env"] {
			rp := &pebbleapi.ProjectRelayPatch{}
			if visited["relay-mode"] {
				v := strings.TrimSpace(*relayMode)
				rp.Mode = &v
			}
			if visited["relay-url"] {
				v := strings.TrimSpace(*relayURL)
				rp.URL = &v
			}
			if visited["ref-namespace"] {
				v := strings.TrimSpace(*refNamespace)
				rp.RefNamespace = &v
			}
			if visited["relay-cred-env"] {
				v := strings.TrimSpace(*relayCredEnv)
				rp.CredEnvVar = &v
			}
			req.Relay = rp
		}
		if visited["upstream-url"] || visited["upstream-cred-env"] || visited["upstream-interval"] || visited["mirror-fetch"] {
			up := &pebbleapi.ProjectUpstreamPatch{}
			if visited["upstream-url"] {
				v := strings.TrimSpace(*upstreamURL)
				up.URL = &v
			}
			if visited["upstream-cred-env"] {
				v := strings.TrimSpace(*upstreamCredEnv)
				up.CredEnvVar = &v
			}
			if visited["upstream-interval"] {
				v := *upstreamInterval
				up.IntervalSec = &v
			}
			if visited["mirror-fetch"] {
				v := *mirrorFetch
				up.MirrorFetch = &v
			}
			req.Upstream = up
		}
		if visited["auto-push"] || visited["auto-fetch"] || visited["interval"] || visited["auto-ff"] || visited["shadow-wip"] {
			sp := &pebbleapi.ProjectSyncPatch{}
			if visited["auto-push"] {
				v := *autoPush
				sp.AutoPush = &v
			}
			if visited["auto-fetch"] {
				v := *autoFetch
				sp.AutoFetch = &v
			}
			if visited["interval"] {
				v := *interval
				sp.IntervalSec = &v
			}
			if visited["auto-ff"] {
				v := strings.TrimSpace(*autoFF)
				sp.AutoFastForward = &v
			}
			if visited["shadow-wip"] {
				v := *shadowWIP
				sp.ShadowWIP = &v
			}
			req.Sync = sp
		}
		if req.IsEmpty() {
			return errors.New("specify at least one field to update (--name, --description, --default-branch, --relay-mode, --relay-url, --ref-namespace, --relay-cred-env, --upstream-url, --upstream-cred-env, --upstream-interval, --mirror-fetch, --auto-push, --auto-fetch, --interval, --auto-ff, --shadow-wip)")
		}
		body, err := c.UpdateProject(ctx, pid, req)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "delete", "remove":
		fs := newSubFlagSet("project "+action, stderr, &co)
		id := fs.String("id", "", "project ID to remove")
		deleteMirror := fs.Bool("delete-mirror", false, "also delete the Hub bare mirror on disk")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapProjectAdmin, "project "+action); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		pid := strings.TrimSpace(*id)
		if pid == "" {
			return errors.New("--id is required")
		}
		body, err := c.RemoveProject(ctx, pid, *deleteMirror)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "attach":
		fs := newSubFlagSet("project attach", stderr, &co)
		id := fs.String("id", "", "project ID")
		nodeID := fs.String("node", "", "target node ID (default local)")
		workspaceID := fs.String("workspace-id", "", "existing node workspace ID")
		path := fs.String("path", "", "repository directory path on the target node")
		syncEnabled := fs.Bool("sync-enabled", true, "enable automatic sync on this mount")
		autoFF := fs.String("auto-ff", "", "optional per-mount auto fast-forward override (off|non_current|clean_current)")
		shadowWIP := fs.Bool("shadow-wip", false, "optional per-mount shadow WIP override")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapProjectRegister, "project attach"); err != nil {
			return err
		}
		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		pid := strings.TrimSpace(*id)
		if pid == "" {
			return errors.New("--id is required")
		}
		nID := strings.TrimSpace(*nodeID)
		p := resolveLocalProjectPath(*path, nID, cwd)
		if strings.TrimSpace(*workspaceID) == "" && p == "" {
			return errors.New("--workspace-id or --path is required")
		}
		req := pebbleapi.ProjectAttachRequest{
			NodeID:          nID,
			WorkspaceID:     strings.TrimSpace(*workspaceID),
			Path:            p,
			AutoFastForward: strings.TrimSpace(*autoFF),
		}
		if visited["sync-enabled"] {
			v := *syncEnabled
			req.SyncEnabled = &v
		}
		if visited["shadow-wip"] {
			v := *shadowWIP
			req.ShadowWIP = &v
		}
		body, err := c.AttachProject(ctx, pid, req)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "checkout":
		fs := newSubFlagSet("project checkout", stderr, &co)
		id := fs.String("id", "", "project ID")
		dir := fs.String("dir", "", "target directory on Hub or remote node")
		nodeID := fs.String("node", "", "target node ID (default local)")
		workspaceName := fs.String("workspace-name", "", "optional registered workspace display name")
		fromRef := fs.String("from-ref", "", "optional ref to check out (e.g. refs/nodes/<node>/heads/<branch>)")
		branch := fs.String("branch", "", "optional local branch name to create/check out")
		noUpstream := fs.Bool("no-upstream", false, "skip cloning from upstream and clone directly from relay")
		noRegister := fs.Bool("no-register", false, "do not register the checked-out directory as a node workspace")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapProjectAdmin, "project checkout"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		pid := strings.TrimSpace(*id)
		if pid == "" {
			return errors.New("--id is required")
		}
		nID := strings.TrimSpace(*nodeID)
		targetDir := resolveLocalProjectPath(*dir, nID, cwd)
		if targetDir == "" {
			return errors.New("--dir is required")
		}
		allowUpstream := !*noUpstream
		registerWorkspace := !*noRegister
		body, err := c.CheckoutProject(ctx, pid, pebbleapi.ProjectCheckoutRequest{
			NodeID:            nID,
			TargetDir:         targetDir,
			WorkspaceName:     strings.TrimSpace(*workspaceName),
			FromRef:           strings.TrimSpace(*fromRef),
			Branch:            strings.TrimSpace(*branch),
			AllowUpstream:     &allowUpstream,
			RegisterWorkspace: &registerWorkspace,
		})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "sync":
		fs := newSubFlagSet("project sync", stderr, &co)
		id := fs.String("id", "", "project ID")
		var nodes multiStringFlag
		fs.Var(&nodes, "node", "target node ID to sync (repeatable or comma-separated; defaults to all online mounted nodes)")
		direction := fs.String("direction", "", "sync direction (both|push|fetch)")
		noUpstream := fs.Bool("no-upstream", false, "skip read-only upstream mirror fetch")
		autoFF := fs.String("auto-ff", "", "optional auto fast-forward override for this sync (off|non_current|clean_current)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapProjectSync, "project sync"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		pid := strings.TrimSpace(*id)
		if pid == "" {
			return errors.New("--id is required")
		}
		var nodeIDs []string
		for _, item := range nodes {
			for _, part := range strings.Split(item, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					nodeIDs = append(nodeIDs, trimmed)
				}
			}
		}
		fetchUpstream := !*noUpstream
		body, err := c.SyncProject(ctx, pid, pebbleapi.ProjectSyncRequest{
			NodeIDs:         nodeIDs,
			Direction:       strings.TrimSpace(*direction),
			FetchUpstream:   &fetchUpstream,
			AutoFastForward: strings.TrimSpace(*autoFF),
		})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "status":
		fs := newSubFlagSet("project status", stderr, &co)
		id := fs.String("id", "", "project ID")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapProjectRead, "project status"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		pid := strings.TrimSpace(*id)
		if pid == "" {
			return errors.New("--id is required")
		}
		body, err := c.GetProjectStatus(ctx, pid)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "log":
		fs := newSubFlagSet("project log", stderr, &co)
		id := fs.String("id", "", "project ID")
		ref := fs.String("ref", "", "full mirror ref (e.g. refs/nodes/<node>/heads/<branch> or refs/upstream/heads/main)")
		limit := fs.Int("limit", 0, "max commits to return (default 20)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapProjectRead, "project log"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		pid := strings.TrimSpace(*id)
		if pid == "" {
			return errors.New("--id is required")
		}
		if strings.TrimSpace(*ref) == "" {
			return errors.New("--ref is required")
		}
		if *limit < 0 {
			return errors.New("--limit must be >= 0")
		}
		body, err := c.GetProjectLog(ctx, pid, pebbleapi.ProjectLogRequest{
			Ref:   *ref,
			Limit: *limit,
		})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "diff":
		fs := newSubFlagSet("project diff", stderr, &co)
		id := fs.String("id", "", "project ID")
		from := fs.String("from", "", "base mirror ref")
		to := fs.String("to", "", "target mirror ref")
		maxBytes := fs.Int("max-bytes", 0, "maximum diff byte size (default 2097152)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapProjectRead, "project diff"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		pid := strings.TrimSpace(*id)
		if pid == "" {
			return errors.New("--id is required")
		}
		if strings.TrimSpace(*from) == "" || strings.TrimSpace(*to) == "" {
			return errors.New("--from and --to are required")
		}
		if *maxBytes < 0 {
			return errors.New("--max-bytes must be >= 0")
		}
		body, err := c.GetProjectDiff(ctx, pid, pebbleapi.ProjectDiffRequest{
			From:     *from,
			To:       *to,
			MaxBytes: *maxBytes,
		})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "context":
		fs := newSubFlagSet("project context", stderr, &co)
		id := fs.String("id", "", "project ID")
		nodeID := fs.String("node", "", "optional target node ID (default auto: local -> online node -> Hub mirror)")
		workspaceID := fs.String("workspace-id", "", "optional workspace ID on the target node")
		path := fs.String("path", "", "optional directory path on local host or target node")
		ref := fs.String("ref", "", "optional Git ref to read from Hub mirror (e.g. refs/nodes/<node>/heads/<branch>)")
		maxChars := fs.Int("max-chars", 0, "optional max instruction characters budget")
		format := fs.String("format", "markdown", "output format (markdown|json)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapProjectRead, "project context"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		pid := strings.TrimSpace(*id)
		nID := strings.TrimSpace(*nodeID)
		wsID := strings.TrimSpace(*workspaceID)
		p := resolveLocalProjectPath(*path, nID, cwd)
		if pid == "" && wsID == "" && p == "" {
			return errors.New("--id, --workspace-id, or --path is required")
		}
		if *maxChars < 0 {
			return errors.New("--max-chars must be >= 0")
		}
		fmtMode := strings.ToLower(strings.TrimSpace(*format))
		if fmtMode != "" && fmtMode != "markdown" && fmtMode != "md" && fmtMode != "json" {
			return fmt.Errorf("invalid --format %q (expected markdown or json)", *format)
		}
		body, err := c.GetProjectContext(ctx, pebbleapi.ProjectContextRequest{
			ProjectID:   pid,
			NodeID:      nID,
			WorkspaceID: wsID,
			Path:        p,
			Ref:         strings.TrimSpace(*ref),
			MaxChars:    *maxChars,
		})
		if err != nil {
			return err
		}
		if fmtMode == "json" {
			return writeJSONOut(stdout, body)
		}
		var pctx project.ProjectContext
		if err := json.Unmarshal(body, &pctx); err != nil {
			return writeJSONOut(stdout, body)
		}
		md := pctx.FormatForCoordinator()
		if md == "" {
			_, err = fmt.Fprintln(stdout, "(no project instructions, rules, skills, or key docs found)")
			return err
		}
		_, err = fmt.Fprintln(stdout, md)
		return err

	case "focus":
		fs := newSubFlagSet("project focus", stderr, &co)
		botID := fs.String("bot", "", "target bot ID (defaults to current bot context)")
		id := fs.String("id", "", "project ID or <projectId>@<nodeId> target")
		nodeID := fs.String("node", "", "optional target node ID")
		persist := fs.Bool("persist", false, "persist focus across sessions (sets bot.projectTarget; default is current session only)")
		scope := fs.String("scope", "", "focus scope (session|persistent|all)")
		off := fs.Bool("off", false, "clear focused project")
		noContext := fs.Bool("no-context", false, "skip returning project context markdown")
		maxChars := fs.Int("max-chars", 0, "optional max instruction characters budget")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		targetBot := strings.TrimSpace(*botID)
		if targetBot == "" {
			targetBot = strings.TrimSpace(c.SelfBotID())
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		rawTarget := strings.TrimSpace(*id)
		if strings.EqualFold(rawTarget, "off") || strings.EqualFold(rawTarget, "clear") || strings.EqualFold(rawTarget, "none") {
			*off = true
			rawTarget = ""
		}
		if !*off && rawTarget == "" {
			if err := c.Check(pebbleapi.CapProjectRead, "project focus"); err != nil {
				return err
			}
			body, err := c.GetBotProjectFocus(ctx, targetBot)
			if err != nil {
				return err
			}
			return writeJSONOut(stdout, body)
		}
		if err := c.Check(pebbleapi.CapProjectFocus, "project focus"); err != nil {
			return err
		}
		if *maxChars < 0 {
			return errors.New("--max-chars must be >= 0")
		}
		effScope := strings.ToLower(strings.TrimSpace(*scope))
		if effScope == "" {
			if *persist {
				effScope = "persistent"
			} else {
				effScope = "session"
			}
		} else if *persist && effScope == "session" {
			return errors.New("--persist conflicts with --scope session")
		}
		if !*off {
			nID := strings.TrimSpace(*nodeID)
			if nID != "" && !strings.Contains(rawTarget, "@") {
				rawTarget = rawTarget + "@" + nID
			}
		} else {
			rawTarget = ""
		}
		includeCtx := !*noContext && !*off
		body, err := c.SetBotProjectFocus(ctx, targetBot, pebbleapi.SetBotProjectFocusRequest{
			Target:         rawTarget,
			Scope:          effScope,
			IncludeContext: &includeCtx,
			MaxChars:       *maxChars,
		})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	default:
		return fmt.Errorf("unknown project action %q (expected list|get|create|add|init|update|delete|remove|attach|checkout|sync|status|log|diff|context|focus)", action)
	}
}

func resolveLocalProjectPath(rawPath, nodeID, cwd string) string {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return ""
	}
	if nodeID != "" && !strings.EqualFold(nodeID, "local") {
		return p
	}
	if !filepath.IsAbs(p) && !strings.HasPrefix(p, "~") && cwd != "" {
		return filepath.Join(cwd, p)
	}
	return p
}

package cli

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
)

func runBotCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble bot <list|get|create|update|delete|trash|restore|preflight|bootstrap|message|send> [flags]")
	}
	action, rest := args[0], args[1:]
	var co connOpts
	switch action {
	case "list":
		fs := newSubFlagSet("bot list", stderr, &co)
		roster := fs.Bool("roster", false, "return compact live bot roster (id, name, tag, description)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		var (
			body []byte
			err  error
		)
		if *roster {
			body, err = c.ListBotRoster(ctx)
		} else {
			body, err = c.ListBots(ctx)
		}
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "get":
		fs := newSubFlagSet("bot get", stderr, &co)
		id := fs.String("id", "", "bot ID (defaults to current bot)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		c := resolveClient(co, cwd)
		body, err := c.GetBot(ctx, *id)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "create":
		fs := newSubFlagSet("bot create", stderr, &co)
		id, name, tag, desc, avatar, color, instr, instrFile := fs.String("id", "", "unique bot ID"), fs.String("name", "", "display name"), fs.String("tag", "", "short display tag (e.g. Chief, Infra)"), fs.String("description", "", "bot description"), fs.String("avatar", "", "avatar shape (blob, pebble:<token>, or legacy pebble-1..pebble-7)"), fs.String("color", "", "avatar hex color (#rrggbb)"), fs.String("instructions", "", "AGENTS.md markdown content"), fs.String("instructions-file", "", "path to markdown file for AGENTS.md")
		model, harnessName, priv, deskTarget, projTarget, browserMode, permMode, workspaceSandbox := fs.String("model", "", "model override (omit to inherit hub default)"), fs.String("harness", "", "agent runtime override (omit to inherit hub default; opencode|codebuddy|qoder|codex|claude|grok|trae|pi|dsh|agy|copilot|kimi|qwen|minimax)"), fs.Bool("private-sessions", false, "enable private sessions"), fs.String("desktop-target", "", "bound desktop screen target (e.g. local, virtual:<slot>, <nodeId>, <nodeId>:virtual:<slot>)"), fs.String("project-target", "", "focused project target (e.g. <projectId> or <projectId>@<nodeId>)"), fs.String("browser-mode", "", "browser isolation mode (auto|isolated|attach)"), fs.String("permission-mode", "", "permission mode (auto|ask|plan)"), fs.Bool("workspace-sandbox", false, "opt into native CLI OS workspace sandbox (codex, claude)")
		envRefs, requiresBins, setupCommand := fs.String("env-refs", "", "comma-separated Vault item IDs (vlt_...) or env var names injected at runtime"), fs.String("requires-bins", "", "comma-separated required executables (e.g. python3,ffmpeg)"), fs.String("setup-cmd", "", "setup command or 'auto' to bootstrap workspace dependencies")
		force := fs.Bool("force", false, "skip strict harness/model validation")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapBotMutate, "bot create"); err != nil {
			return err
		}
		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
		if strings.TrimSpace(*id) == "" || strings.TrimSpace(*name) == "" {
			return errors.New("--id and --name are required")
		}
		instructions, hasInstr, err := readTextInput(*instr, *instrFile, cwd, visited["instructions"], visited["instructions-file"], "instructions")
		if err != nil {
			return err
		}
		payload := map[string]any{"id": strings.TrimSpace(*id), "name": strings.TrimSpace(*name)}
		if visited["tag"] {
			payload["tag"] = *tag
		}
		if visited["description"] {
			payload["description"] = *desc
		}
		if visited["avatar"] {
			payload["avatar"] = *avatar
		}
		if visited["color"] {
			payload["color"] = *color
		}
		if hasInstr {
			payload["instructions"] = instructions
		}
		if visited["model"] {
			payload["model"] = *model
		}
		if visited["harness"] {
			payload["harness"] = *harnessName
		}
		if visited["private-sessions"] {
			payload["privateSessions"] = *priv
		}
		if visited["desktop-target"] {
			payload["desktopTarget"] = *deskTarget
		}
		if visited["project-target"] {
			payload["projectTarget"] = *projTarget
		}
		if visited["browser-mode"] {
			payload["browserMode"] = *browserMode
		}
		if visited["permission-mode"] {
			payload["permissionMode"] = *permMode
		}
		if visited["workspace-sandbox"] {
			payload["workspaceSandbox"] = *workspaceSandbox
		}
		if visited["env-refs"] {
			payload["envRefs"] = splitCSVFlag(*envRefs)
		}
		if visited["requires-bins"] {
			payload["requiresBins"] = splitCSVFlag(*requiresBins)
		}
		if visited["setup-cmd"] {
			payload["setupCommand"] = strings.TrimSpace(*setupCommand)
		}
		body, err := c.CreateBot(ctx, payload, !*force)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "update":
		fs := newSubFlagSet("bot update", stderr, &co)
		id, name, tag, desc, avatar, color, instr, instrFile := fs.String("id", "", "bot ID (defaults to current bot)"), fs.String("name", "", "new display name"), fs.String("tag", "", "new short display tag (empty string clears)"), fs.String("description", "", "new description"), fs.String("avatar", "", "avatar shape (blob, pebble:<token>, or legacy pebble-1..pebble-7)"), fs.String("color", "", "avatar hex color (#rrggbb; empty string restores default)"), fs.String("instructions", "", "new AGENTS.md markdown content"), fs.String("instructions-file", "", "path to markdown file for AGENTS.md")
		model, inheritModel, harnessName, priv, deskTarget, projTarget, clearProjTarget, browserMode := fs.String("model", "", "model override (empty string inherits hub default)"), fs.Bool("inherit-model", false, "inherit hub default model (clears explicit model override)"), fs.String("harness", "", "agent runtime (opencode|codebuddy|qoder|codex|claude|grok|trae|pi|dsh|agy|copilot|kimi|qwen|minimax)"), fs.Bool("private-sessions", false, "enable private sessions"), fs.String("desktop-target", "", "bound desktop screen target (empty string follows default)"), fs.String("project-target", "", "focused project target (<projectId> or <projectId>@<nodeId>; empty string clears)"), fs.Bool("clear-project-target", false, "clear focused project target"), fs.String("browser-mode", "", "browser isolation mode (auto|isolated|attach)")
		permMode, workspaceSandbox, dryRun, force := fs.String("permission-mode", "", "permission mode (auto|ask|plan)"), fs.Bool("workspace-sandbox", false, "opt into native CLI OS workspace sandbox (codex, claude)"), fs.Bool("dry-run", false, "validate and preview update without applying changes"), fs.Bool("force", false, "skip strict harness/model validation")
		envRefs, requiresBins, setupCommand := fs.String("env-refs", "", "comma-separated Vault item IDs (vlt_...) or env var names injected at runtime"), fs.String("requires-bins", "", "comma-separated required executables (e.g. python3,ffmpeg)"), fs.String("setup-cmd", "", "setup command or 'auto' to bootstrap workspace dependencies")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapBotMutate, "bot update"); err != nil {
			return err
		}
		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
		if *inheritModel && visited["model"] && strings.TrimSpace(*model) != "" {
			return errors.New("cannot combine --inherit-model with a non-empty --model")
		}
		if *clearProjTarget && visited["project-target"] && strings.TrimSpace(*projTarget) != "" {
			return errors.New("cannot combine --clear-project-target with a non-empty --project-target")
		}
		instructions, hasInstr, err := readTextInput(*instr, *instrFile, cwd, visited["instructions"], visited["instructions-file"], "instructions")
		if err != nil {
			return err
		}
		payload := map[string]any{}
		if visited["name"] {
			payload["name"] = *name
		}
		if visited["tag"] {
			payload["tag"] = *tag
		}
		if visited["description"] {
			payload["description"] = *desc
		}
		if visited["avatar"] {
			payload["avatar"] = *avatar
		}
		if visited["color"] {
			payload["color"] = *color
		}
		if hasInstr {
			payload["instructions"] = instructions
		}
		if *inheritModel {
			payload["model"] = ""
		} else if visited["model"] {
			payload["model"] = *model
		}
		if visited["harness"] {
			payload["harness"] = *harnessName
		}
		if visited["private-sessions"] {
			payload["privateSessions"] = *priv
		}
		if visited["desktop-target"] {
			payload["desktopTarget"] = *deskTarget
		}
		if *clearProjTarget {
			payload["projectTarget"] = ""
		} else if visited["project-target"] {
			payload["projectTarget"] = *projTarget
		}
		if visited["browser-mode"] {
			payload["browserMode"] = *browserMode
		}
		if visited["permission-mode"] {
			payload["permissionMode"] = *permMode
		}
		if visited["workspace-sandbox"] {
			payload["workspaceSandbox"] = *workspaceSandbox
		}
		if visited["env-refs"] {
			payload["envRefs"] = splitCSVFlag(*envRefs)
		}
		if visited["requires-bins"] {
			payload["requiresBins"] = splitCSVFlag(*requiresBins)
		}
		if visited["setup-cmd"] {
			payload["setupCommand"] = strings.TrimSpace(*setupCommand)
		}
		if len(payload) == 0 {
			return errors.New("specify at least one field to update (--name, --tag, --description, --avatar, --color, --instructions, --instructions-file, --model, --inherit-model, --harness, --private-sessions, --desktop-target, --project-target, --clear-project-target, --browser-mode, --permission-mode, --workspace-sandbox, --env-refs, --requires-bins, --setup-cmd)")
		}
		body, err := c.UpdateBot(ctx, *id, payload, !*force, *dryRun)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "delete":
		fs := newSubFlagSet("bot delete", stderr, &co)
		id, confirmSelf := fs.String("id", "", "bot ID to delete"), fs.Bool("confirm-self", false, "confirm deleting the currently active bot")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapBotMutate, "bot delete"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		target := strings.TrimSpace(*id)
		if target == "" {
			return errors.New("--id is required")
		}
		if c.SelfBotID() != "" && target == c.SelfBotID() && !*confirmSelf {
			return fmt.Errorf("refusing to delete current bot %q without --confirm-self", target)
		}
		body, err := c.DeleteBot(ctx, target)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "trash":
		sub, subArgs := "list", rest
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			sub, subArgs = rest[0], rest[1:]
		}
		switch sub {
		case "list":
			fs := newSubFlagSet("bot trash list", stderr, &co)
			if err := fs.Parse(subArgs); err != nil {
				return err
			}
			c := resolveClient(co, cwd)
			body, err := c.ListTrashedBots(ctx)
			if err != nil {
				return err
			}
			return writeJSONOut(stdout, body)
		case "purge":
			fs := newSubFlagSet("bot trash purge", stderr, &co)
			id := fs.String("id", "", "trashed bot ID to permanently delete")
			if err := fs.Parse(subArgs); err != nil {
				return err
			}
			if *id == "" && fs.NArg() > 0 {
				*id = fs.Arg(0)
			}
			target := strings.TrimSpace(*id)
			if target == "" {
				return errors.New("--id is required")
			}
			c := resolveClient(co, cwd)
			body, err := c.PurgeTrashedBot(ctx, target)
			if err != nil {
				return err
			}
			return writeJSONOut(stdout, body)
		default:
			return fmt.Errorf("unknown bot trash subcommand %q (expected list or purge)", sub)
		}
	case "restore":
		fs := newSubFlagSet("bot restore", stderr, &co)
		id := fs.String("id", "", "trashed bot ID to restore")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		target := strings.TrimSpace(*id)
		if target == "" {
			return errors.New("--id is required")
		}
		c := resolveClient(co, cwd)
		body, err := c.RestoreTrashedBot(ctx, target)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "message":
		fs := newSubFlagSet("bot message", stderr, &co)
		id, msg, async, notifyUser, audience, mode, replyDelivery := fs.String("id", "", "target bot ID"), fs.String("message", "", "message text"), fs.Bool("async", false, "dispatch asynchronously as a background task"), fs.Bool("notify-user", false, "ensure target bot's response is delivered visibly to the user in chat"), fs.String("audience", "", "intended audience: peer (default, internal) or user (requires user notification/decision)"), fs.String("mode", "", "delivery mode when busy: queue (default) or steer"), fs.String("reply-delivery", "", "async/steer reply delivery: wake (default, wakes caller) or record (silent timeline log)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			if *id = fs.Arg(0); *msg == "" && fs.NArg() > 1 {
				*msg = strings.Join(fs.Args()[1:], " ")
			}
		}
		if strings.TrimSpace(*id) == "" || strings.TrimSpace(*msg) == "" {
			return errors.New("--id and --message are required")
		}
		c := resolveClient(co, cwd)
		body, err := c.MessageBot(ctx, pebbleapi.BotMessageRequest{BotID: *id, Message: *msg, Async: *async, NotifyUser: *notifyUser, Audience: *audience, Mode: *mode, ReplyDelivery: *replyDelivery})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "send":
		fs := newSubFlagSet("bot send", stderr, &co)
		id, text := fs.String("id", "", "bot ID (defaults to current bot)"), fs.String("text", "", "message text to send to user")
		var images multiStringFlag
		var files multiStringFlag
		fs.Var(&images, "image", "image file path to attach (repeatable)")
		fs.Var(&files, "file", "file path to attach (repeatable)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *text == "" && fs.NArg() > 0 {
			*text = strings.Join(fs.Args(), " ")
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapBotSend, "bot send"); err != nil {
			return err
		}
		if c.ResolveBotID(*id) == "" {
			return errors.New("bot ID is required (--id or PEBBLE_BOT_ID)")
		}
		if strings.TrimSpace(*text) == "" && len(images) == 0 && len(files) == 0 {
			return errors.New("--text (or positional text), --image, or --file is required")
		}
		resolvePath := func(p string) string {
			if p = strings.TrimSpace(p); p == "" {
				return ""
			}
			zzSet(!filepath.IsAbs(p) && cwd != "", &p, filepath.Join(cwd, p))
			return p
		}
		var imgList []pebbleapi.OutboundImage
		for _, p := range images {
			if rp := resolvePath(p); rp != "" {
				imgList = append(imgList, pebbleapi.OutboundImage{Path: rp})
			}
		}
		var fileList []pebbleapi.OutboundFile
		for _, p := range files {
			if rp := resolvePath(p); rp != "" {
				fileList = append(fileList, pebbleapi.OutboundFile{Path: rp})
			}
		}
		body, err := c.SendMessage(ctx, pebbleapi.SendMessageRequest{BotID: *id, Text: *text, Images: imgList, Files: fileList})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "preflight":
		fs := newSubFlagSet("bot preflight", stderr, &co)
		id := fs.String("id", "", "bot ID (defaults to current bot)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapBotRead, "bot preflight"); err != nil {
			return err
		}
		target := c.ResolveBotID(*id)
		if target == "" {
			return errors.New("bot ID is required (--id or PEBBLE_BOT_ID)")
		}
		body, err := c.DoJSON(ctx, http.MethodGet, "/api/bots/"+url.PathEscape(target)+"/preflight", nil)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "bootstrap":
		fs := newSubFlagSet("bot bootstrap", stderr, &co)
		id, force, setupCmd := fs.String("id", "", "bot ID (defaults to current bot)"), fs.Bool("force", false, "force re-run bootstrap even if fingerprint matches"), fs.String("setup-cmd", "", "optional override setup command")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if err := rejectSubBotTask("bot bootstrap"); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapBotRead, "bot bootstrap"); err != nil {
			return err
		}
		target := c.ResolveBotID(*id)
		if target == "" {
			return errors.New("bot ID is required (--id or PEBBLE_BOT_ID)")
		}
		payload := map[string]any{"force": *force}
		if s := strings.TrimSpace(*setupCmd); s != "" {
			payload["setupCommand"] = s
		}
		body, err := c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/bootstrap", payload)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	default:
		return fmt.Errorf("unknown bot action %q (expected list|get|create|update|delete|trash|restore|preflight|bootstrap|message|send)", action)
	}
}

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"bot-hub/internal/pebbleapi"
)

func runBotCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble bot <list|get|create|update|delete|trash|restore|message|send> [flags]")
	}
	action := args[0]
	rest := args[1:]
	var co connOpts

	switch action {
	case "list":
		fs := newSubFlagSet("bot list", stderr, &co)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.ListBots(ctx)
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
		id := fs.String("id", "", "unique bot ID")
		name := fs.String("name", "", "display name")
		tag := fs.String("tag", "", "short display tag (e.g. Chief, Infra)")
		desc := fs.String("description", "", "bot description")
		avatar := fs.String("avatar", "", "avatar shape (blob, pebble:<token>, or legacy pebble-1..pebble-7)")
		color := fs.String("color", "", "avatar hex color (#rrggbb)")
		instr := fs.String("instructions", "", "AGENTS.md markdown content")
		instrFile := fs.String("instructions-file", "", "path to markdown file for AGENTS.md")
		model := fs.String("model", "", "model override")
		harnessName := fs.String("harness", "", "agent runtime (opencode|codebuddy|qoder|codex|claude|grok|trae|pi|dsh|agy)")
		priv := fs.Bool("private-sessions", false, "enable private sessions")
		deskTarget := fs.String("desktop-target", "", "bound desktop screen target (e.g. local, virtual:<slot>, <nodeId>, <nodeId>:virtual:<slot>)")
		projTarget := fs.String("project-target", "", "focused project target (e.g. <projectId> or <projectId>@<nodeId>)")
		browserMode := fs.String("browser-mode", "", "browser isolation mode (auto|isolated|attach)")
		permMode := fs.String("permission-mode", "", "permission mode (auto|ask|plan)")
		workspaceSandbox := fs.Bool("workspace-sandbox", false, "opt into native CLI OS workspace sandbox (codex, claude)")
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
		payload := map[string]any{
			"id":   strings.TrimSpace(*id),
			"name": strings.TrimSpace(*name),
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
		body, err := c.CreateBot(ctx, payload, !*force)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "update":
		fs := newSubFlagSet("bot update", stderr, &co)
		id := fs.String("id", "", "bot ID (defaults to current bot)")
		name := fs.String("name", "", "new display name")
		tag := fs.String("tag", "", "new short display tag (empty string clears)")
		desc := fs.String("description", "", "new description")
		avatar := fs.String("avatar", "", "avatar shape (blob, pebble:<token>, or legacy pebble-1..pebble-7)")
		color := fs.String("color", "", "avatar hex color (#rrggbb; empty string restores default)")
		instr := fs.String("instructions", "", "new AGENTS.md markdown content")
		instrFile := fs.String("instructions-file", "", "path to markdown file for AGENTS.md")
		model := fs.String("model", "", "model override (empty string inherits hub default)")
		inheritModel := fs.Bool("inherit-model", false, "inherit hub default model (clears explicit model override)")
		harnessName := fs.String("harness", "", "agent runtime (opencode|codebuddy|qoder|codex|claude|grok|trae|pi|dsh|agy)")
		priv := fs.Bool("private-sessions", false, "enable private sessions")
		deskTarget := fs.String("desktop-target", "", "bound desktop screen target (empty string follows default)")
		projTarget := fs.String("project-target", "", "focused project target (<projectId> or <projectId>@<nodeId>; empty string clears)")
		clearProjTarget := fs.Bool("clear-project-target", false, "clear focused project target")
		browserMode := fs.String("browser-mode", "", "browser isolation mode (auto|isolated|attach)")
		permMode := fs.String("permission-mode", "", "permission mode (auto|ask|plan)")
		workspaceSandbox := fs.Bool("workspace-sandbox", false, "opt into native CLI OS workspace sandbox (codex, claude)")
		dryRun := fs.Bool("dry-run", false, "validate and preview update without applying changes")
		force := fs.Bool("force", false, "skip strict harness/model validation")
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
		if len(payload) == 0 {
			return errors.New("specify at least one field to update (--name, --tag, --description, --avatar, --color, --instructions, --instructions-file, --model, --inherit-model, --harness, --private-sessions, --desktop-target, --project-target, --clear-project-target, --browser-mode, --permission-mode, --workspace-sandbox)")
		}
		body, err := c.UpdateBot(ctx, *id, payload, !*force, *dryRun)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "delete":
		fs := newSubFlagSet("bot delete", stderr, &co)
		id := fs.String("id", "", "bot ID to delete")
		confirmSelf := fs.Bool("confirm-self", false, "confirm deleting the currently active bot")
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
		sub := "list"
		subArgs := rest
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			sub = rest[0]
			subArgs = rest[1:]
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
		id := fs.String("id", "", "target bot ID")
		msg := fs.String("message", "", "message text")
		async := fs.Bool("async", false, "dispatch asynchronously as a background task")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *id == "" && fs.NArg() > 0 {
			*id = fs.Arg(0)
			if *msg == "" && fs.NArg() > 1 {
				*msg = strings.Join(fs.Args()[1:], " ")
			}
		}
		if strings.TrimSpace(*id) == "" || strings.TrimSpace(*msg) == "" {
			return errors.New("--id and --message are required")
		}
		c := resolveClient(co, cwd)
		body, err := c.MessageBot(ctx, pebbleapi.BotMessageRequest{
			BotID:   *id,
			Message: *msg,
			Async:   *async,
		})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	case "send":
		fs := newSubFlagSet("bot send", stderr, &co)
		id := fs.String("id", "", "bot ID (defaults to current bot)")
		text := fs.String("text", "", "message text to send to user")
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
			p = strings.TrimSpace(p)
			if p == "" {
				return ""
			}
			if !filepath.IsAbs(p) && cwd != "" {
				p = filepath.Join(cwd, p)
			}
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
		body, err := c.SendMessage(ctx, pebbleapi.SendMessageRequest{
			BotID:  *id,
			Text:   *text,
			Images: imgList,
			Files:  fileList,
		})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)

	default:
		return fmt.Errorf("unknown bot action %q (expected list|get|create|update|delete|message|send)", action)
	}
}

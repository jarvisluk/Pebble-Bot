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

func runMemoryCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble memory <search|list|get|save|forget|status|dream|reindex|import-magpie|embed> [flags]")
	}
	action, rest := args[0], args[1:]
	var co connOpts
	switch action {
	case "search", "list":
		fs := newSubFlagSet("memory "+action, stderr, &co)
		query, scope, botID, projectID, kind := fs.String("query", "", "search query"), fs.String("scope", "", "scope: global, bot, project, or all"), fs.String("bot", "", "target bot ID"), fs.String("project", "", "target project ID"), fs.String("kind", "", "kind filter")
		var tags multiStringFlag
		fs.Var(&tags, "tags", "tag filter (comma-separated or repeatable)")
		status, includeSessions, includeDaily, compact, limit := fs.String("status", "", "status filter: active|candidate|superseded|archived|all"), fs.Bool("include-sessions", false, "include historical chat session matches"), fs.Bool("include-daily", false, "include daily log entries"), fs.Bool("compact", false, "return compact L1 snippets"), fs.Int("limit", 0, "max items to return")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		qStr := strings.TrimSpace(*query)
		zzIf(action == "search" && qStr == "" && fs.NArg() > 0, func() { qStr = strings.TrimSpace(strings.Join(fs.Args(), " ")) })
		c := resolveClient(co, cwd)
		body, err := c.SearchMemory(ctx, pebbleapi.MemorySearchRequest{Query: qStr, Scope: *scope, BotID: *botID, ProjectID: *projectID, Kind: *kind, Tags: flattenTagFlags(tags), Status: *status, IncludeSessions: *includeSessions, IncludeDaily: *includeDaily, Compact: *compact, Limit: *limit})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "get":
		fs := newSubFlagSet("memory get", stderr, &co)
		id, rawPath, scope, botID, projectID, startLine, endLine := fs.String("id", "", "memory item ID"), fs.String("path", "", "workspace-relative memory file path"), fs.String("scope", "", "scope for relative paths (global|bot|project)"), fs.String("bot", "", "target bot ID"), fs.String("project", "", "target project ID"), fs.Int("start-line", 0, "1-based start line"), fs.Int("end-line", 0, "1-based end line")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		itemID, filePath := strings.TrimSpace(*id), strings.TrimSpace(*rawPath)
		zzIf(itemID == "" && filePath == "" && fs.NArg() > 0, func() { itemID = strings.TrimSpace(fs.Arg(0)) })
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapMemoryRead, "memory get"); err != nil {
			return err
		}
		if itemID == "" && filePath == "" {
			return errors.New("--id or --path is required")
		}
		body, err := c.ReadMemory(ctx, pebbleapi.MemoryReadRequest{ID: itemID, Path: filePath, Scope: *scope, BotID: *botID, ProjectID: *projectID, StartLine: *startLine, EndLine: *endLine})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "save":
		fs := newSubFlagSet("memory save", stderr, &co)
		id, scope, botID, projectID, kind, title, text, textFile := fs.String("id", "", "existing memory ID to update"), fs.String("scope", "", "scope: project (default in project workers), bot (default when bot known), or global"), fs.String("bot", "", "target bot ID"), fs.String("project", "", "target project ID"), fs.String("kind", "", "kind: profile|preference|rule|lesson|fact|decision|procedure|reference|episode"), fs.String("title", "", "short title"), fs.String("text", "", "memory body text"), fs.String("text-file", "", "read memory body text from file")
		why := fs.String("why", "", "rationale or source context")
		var tags multiStringFlag
		fs.Var(&tags, "tags", "tags (comma-separated or repeatable)")
		pin, status, validFrom, validUntil, supersedes, daily, date := fs.Bool("pin", false, "pin memory item"), fs.String("status", "", "status: active|candidate"), fs.String("valid-from", "", "optional RFC3339 validFrom timestamp"), fs.String("valid-until", "", "optional RFC3339 validUntil timestamp"), fs.String("supersedes", "", "existing memory ID superseded by this item"), fs.Bool("daily", false, "append to daily log"), fs.String("date", "", "optional YYYY-MM-DD date for --daily")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapMemoryMutate, "memory save"); err != nil {
			return err
		}
		setFlags := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
		bodyText, hasText, err := readTextInput(*text, *textFile, cwd, setFlags["text"], setFlags["text-file"], "text")
		if err != nil {
			return err
		}
		if !hasText && fs.NArg() > 0 {
			bodyText = strings.Join(fs.Args(), " ")
			hasText = true
		}
		if !hasText || strings.TrimSpace(bodyText) == "" {
			return errors.New("--text or --text-file is required")
		}
		var pinPtr *bool
		if setFlags["pin"] {
			v := *pin
			pinPtr = &v
		}
		body, err := c.SaveMemory(ctx, pebbleapi.MemorySaveRequest{ID: *id, Scope: *scope, BotID: *botID, ProjectID: *projectID, Kind: *kind, Title: *title, Text: bodyText, Why: *why, Tags: flattenTagFlags(tags), Pin: pinPtr, Status: *status, ValidFrom: *validFrom, ValidUntil: *validUntil, Supersedes: *supersedes, Daily: *daily, Date: *date})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "forget":
		fs := newSubFlagSet("memory forget", stderr, &co)
		id, reason, hard, dismiss := fs.String("id", "", "memory item ID"), fs.String("reason", "", "optional retirement reason"), fs.Bool("hard", false, "permanently delete instead of soft-archiving"), fs.Bool("dismiss", false, "record dismissal fingerprint so Dream will not re-add")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapMemoryMutate, "memory forget"); err != nil {
			return err
		}
		itemID := strings.TrimSpace(*id)
		zzIf(itemID == "" && fs.NArg() > 0, func() { itemID = strings.TrimSpace(fs.Arg(0)) })
		if itemID == "" {
			return errors.New("--id is required")
		}
		body, err := c.ForgetMemory(ctx, pebbleapi.MemoryForgetRequest{ID: itemID, Reason: *reason, HardDelete: *hard, Dismiss: *dismiss})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "status":
		fs := newSubFlagSet("memory status", stderr, &co)
		botID := fs.String("bot", "", "optional bot ID filter")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.MemoryStatus(ctx, *botID)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "dream":
		fs := newSubFlagSet("memory dream", stderr, &co)
		botID := fs.String("bot", "", "optional single bot ID (omit for all bots)")
		projectID := fs.String("project", "", "optional single project ID to backfill/clean")
		force := fs.Bool("force", true, "run even if below minNewMessages threshold")
		days := fs.Int("days", 0, "lookback days for backfilling sub-bot/Ripple/routine troubleshooting lessons (e.g. 14)")
		clearCandidates := fs.Bool("clear-candidates", false, "migrate high-confidence candidates and archive stale/duplicate candidates")
		flushNotices := fs.Bool("flush-notices", false, "immediately flush pending global-rule morning notice cards")
		dryRun := fs.Bool("dry-run", false, "preview lookback lesson counts and candidate cleanup without mutating memory")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.MemoryDream(ctx, pebbleapi.MemoryDreamRequest{
			BotID:           *botID,
			ProjectID:       *projectID,
			Force:           *force,
			Days:            *days,
			ClearCandidates: *clearCandidates,
			FlushNotices:    *flushNotices,
			DryRun:          *dryRun,
		})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "reindex":
		fs := newSubFlagSet("memory reindex", stderr, &co)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.MemoryReindex(ctx)
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "import-magpie":
		fs := newSubFlagSet("memory import-magpie", stderr, &co)
		mode, botID, dryRun := fs.String("mode", "bots_only", "import mode: bots_only or all"), fs.String("bot", "", "optional single bot ID filter"), fs.Bool("dry-run", false, "preview import without writing files")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.MemoryImportMagpie(ctx, pebbleapi.MemoryImportMagpieRequest{Mode: *mode, BotID: *botID, DryRun: *dryRun})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "embed":
		if len(rest) == 0 {
			return errors.New("usage: pebble memory embed <status|install|cancel|uninstall|stop> [flags]")
		}
		sub, subArgs := strings.ToLower(strings.TrimSpace(rest[0])), rest[1:]
		switch sub {
		case "status":
			fs := newSubFlagSet("memory embed status", stderr, &co)
			if err := fs.Parse(subArgs); err != nil {
				return err
			}
			c := resolveClient(co, cwd)
			body, err := c.MemoryLocalEmbedStatus(ctx)
			if err != nil {
				return err
			}
			return writeJSONOut(stdout, body)
		case "install":
			fs := newSubFlagSet("memory embed install", stderr, &co)
			modelID, mirrorURL, activate := fs.String("model", "embeddinggemma-300m", "local GGUF model preset (embeddinggemma-300m or qwen3-embedding-0.6b)"), fs.String("mirror", "", "optional HuggingFace mirror URL"), fs.Bool("activate", true, "enable and index with this model once installed")
			if err := fs.Parse(subArgs); err != nil {
				return err
			}
			c := resolveClient(co, cwd)
			body, err := c.MemoryLocalEmbedInstall(ctx, pebbleapi.MemoryLocalEmbedInstallRequest{ModelID: *modelID, MirrorURL: *mirrorURL, Activate: *activate})
			if err != nil {
				return err
			}
			return writeJSONOut(stdout, body)
		case "cancel":
			fs := newSubFlagSet("memory embed cancel", stderr, &co)
			if err := fs.Parse(subArgs); err != nil {
				return err
			}
			c := resolveClient(co, cwd)
			body, err := c.MemoryLocalEmbedCancel(ctx)
			if err != nil {
				return err
			}
			return writeJSONOut(stdout, body)
		case "uninstall":
			fs := newSubFlagSet("memory embed uninstall", stderr, &co)
			modelID, removeRuntime := fs.String("model", "", "local GGUF model preset ID to remove"), fs.Bool("remove-runtime", false, "also remove the managed llama-server runtime")
			if err := fs.Parse(subArgs); err != nil {
				return err
			}
			c := resolveClient(co, cwd)
			body, err := c.MemoryLocalEmbedUninstall(ctx, pebbleapi.MemoryLocalEmbedUninstallRequest{ModelID: *modelID, RemoveRuntime: *removeRuntime})
			if err != nil {
				return err
			}
			return writeJSONOut(stdout, body)
		case "stop":
			fs := newSubFlagSet("memory embed stop", stderr, &co)
			if err := fs.Parse(subArgs); err != nil {
				return err
			}
			c := resolveClient(co, cwd)
			body, err := c.MemoryLocalEmbedStop(ctx)
			if err != nil {
				return err
			}
			return writeJSONOut(stdout, body)
		default:
			return fmt.Errorf("unknown memory embed action %q (expected status|install|cancel|uninstall|stop)", sub)
		}
	default:
		return fmt.Errorf("unknown memory action %q (expected search|list|get|save|forget|status|dream|reindex|import-magpie|embed)", action)
	}
}
func flattenTagFlags(tags multiStringFlag) []string {
	var out []string
	for _, entry := range tags {
		for _, part := range strings.Split(entry, ",") {
			if t := strings.TrimSpace(part); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

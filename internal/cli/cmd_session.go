package cli

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

func rejectSubBotTask(action string) error {
	if tid := strings.TrimSpace(os.Getenv("PEBBLE_TASK_ID")); tid != "" {
		return fmt.Errorf("%s is forbidden inside a sub-bot task (PEBBLE_TASK_ID=%s): sub-bot tasks cannot mutate parent bot sessions, bootstrap bot runtimes, or trigger host updates", action, tid)
	}
	return nil
}

func runSessionCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble session <list|recall|rotate|search> [flags]")
	}
	action, rest := args[0], args[1:]
	var co connOpts
	switch action {
	case "list":
		fs := newSubFlagSet("session list", stderr, &co)
		botID, query, limit := fs.String("bot", "", "target bot ID (defaults to current bot; '*' for all)"), fs.String("query", "", "keyword filter"), fs.Int("limit", 0, "max sessions to return")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.ListSessions(ctx, pebbleapi.SessionListRequest{BotID: *botID, Query: *query, Limit: *limit})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "recall":
		fs := newSubFlagSet("session recall", stderr, &co)
		sid, botID, tail, offset, limit, query, maxChars, msgID := fs.String("id", "previous", "session ID, 'previous', or 'active'"), fs.String("bot", "", "target bot ID"), fs.Int("tail", 0, "return last N messages"), fs.Int("offset", 0, "zero-based offset"), fs.Int("limit", 0, "page size"), fs.String("query", "", "keyword filter"), fs.Int("max-chars", 0, "per-message char limit"), fs.String("message-id", "", "single message ID to fetch untruncated")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.RecallSession(ctx, pebbleapi.SessionRecallRequest{SessionID: *sid, BotID: *botID, Tail: *tail, Offset: *offset, Limit: *limit, Query: *query, MaxChars: *maxChars, MessageID: *msgID})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "rotate":
		fs := newSubFlagSet("session rotate", stderr, &co)
		botID, handoff, deferRotate := fs.String("bot", "", "target bot ID (defaults to current bot)"), fs.String("handoff", "", "optional handoff note for next session"), fs.Bool("defer", true, "archive after current turn completes")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if err := rejectSubBotTask("session rotate"); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		body, err := c.RotateSession(ctx, pebbleapi.SessionRotateRequest{BotID: *botID, HandoffNote: *handoff, Defer: *deferRotate})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	case "reset":
		if err := rejectSubBotTask("session reset"); err != nil {
			return err
		}
		return fmt.Errorf("unknown session action %q (expected list|recall|rotate|search)", action)
	case "search":
		fs := newSubFlagSet("session search", stderr, &co)
		botID, limit, before, after, sessionID, maxChars, queryFlag := fs.String("bot", "", "target bot ID (defaults to current bot; '*' for all)"), fs.Int("limit", 0, "max hits to return"), fs.String("before", "", "only include messages before this ISO-8601 timestamp"), fs.String("after", "", "only include messages at or after this ISO-8601 timestamp"), fs.String("session", "", "optional session ID filter"), fs.Int("max-chars", 0, "max characters per excerpt"), fs.String("query", "", "search query")
		var positionalQuery string
		flagArgs := rest
		zzIf(len(rest) > 0 && !strings.HasPrefix(rest[0], "-"), func() { positionalQuery, flagArgs = rest[0], rest[1:] })
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		c := resolveClient(co, cwd)
		if err := c.Check(pebbleapi.CapSessionRead, "session search"); err != nil {
			return err
		}
		query := strings.TrimSpace(*queryFlag)
		zzIf(query == "", func() { query = strings.TrimSpace(positionalQuery) })
		zzIf(query == "" && fs.NArg() > 0, func() { query = strings.TrimSpace(strings.Join(fs.Args(), " ")) })
		if query == "" {
			return errors.New("usage: pebble session search <query> [--bot <id>] [--limit N] [--before ...] [--after ...] [--session ...]")
		}
		body, err := c.SearchHistory(ctx, pebbleapi.HistorySearchRequest{Query: query, BotID: *botID, SessionID: *sessionID, Before: *before, After: *after, Limit: *limit, MaxChars: *maxChars})
		if err != nil {
			return err
		}
		return writeJSONOut(stdout, body)
	default:
		return fmt.Errorf("unknown session action %q (expected list|recall|rotate|search)", action)
	}
}

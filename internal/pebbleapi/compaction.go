package pebbleapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type CheckpointSessionRequest struct {
	BotID              string   `json:"botId,omitempty"`
	Topic              string   `json:"topic,omitempty"`
	Goal               string   `json:"goal,omitempty"`
	Summary            string   `json:"summary,omitempty"`
	ConfirmedDecisions []string `json:"confirmedDecisions,omitempty"`
	KeyFiles           []string `json:"keyFiles,omitempty"`
	ActiveErrors       []string `json:"activeErrors,omitempty"`
	OpenTasks          []string `json:"openTasks,omitempty"`
	Timing             string   `json:"timing,omitempty"`
	Defer              *bool    `json:"defer,omitempty"`
}

type ExpandCompactedBlockRequest struct {
	BotID    string
	BlockID  string
	Mode     string
	Offset   int
	Limit    int
	MaxChars int
}

func (c *Client) CheckpointSession(ctx context.Context, req CheckpointSessionRequest) ([]byte, error) {
	if err := c.Check(CapSessionMutate, "checkpoint_session"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(req.BotID)
	if target == "" {
		return nil, errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
	}
	payload := map[string]any{}
	if topic := strings.TrimSpace(req.Topic); topic != "" {
		payload["topic"] = topic
	}
	if goal := strings.TrimSpace(req.Goal); goal != "" {
		payload["goal"] = goal
	}
	if summary := strings.TrimSpace(req.Summary); summary != "" {
		payload["summary"] = summary
	}
	if timing := strings.TrimSpace(req.Timing); timing != "" {
		payload["timing"] = timing
	}
	if req.Defer != nil {
		payload["defer"] = *req.Defer
	} else if strings.TrimSpace(req.Timing) == "" {
		payload["defer"] = true
	}
	zzIf(len(req.ConfirmedDecisions) > 0, func() { payload["confirmedDecisions"] = req.ConfirmedDecisions })
	zzIf(len(req.KeyFiles) > 0, func() { payload["keyFiles"] = req.KeyFiles })
	zzIf(len(req.ActiveErrors) > 0, func() { payload["activeErrors"] = req.ActiveErrors })
	zzIf(len(req.OpenTasks) > 0, func() { payload["openTasks"] = req.OpenTasks })
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/checkpoint", payload)
}

func (c *Client) ContextStatus(ctx context.Context, botID string) ([]byte, error) {
	if err := c.Check(CapSessionRead, "context_status"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(botID)
	if target == "" {
		return nil, errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/bots/"+url.PathEscape(target)+"/context-status", nil)
}

func (c *Client) ExpandCompactedBlock(ctx context.Context, req ExpandCompactedBlockRequest) ([]byte, error) {
	if err := c.Check(CapSessionRead, "expand_compacted_block"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(req.BotID)
	if target == "" {
		return nil, errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
	}
	blockID := strings.TrimSpace(req.BlockID)
	if blockID == "" {
		return nil, errors.New("blockId is required")
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	zzSet(mode == "", &mode, "file")
	if mode != "file" && mode != "inline" {
		return nil, errors.New("mode must be 'file' or 'inline'")
	}
	payload := map[string]any{"mode": mode}
	zzIf(req.Offset > 0, func() { payload["offset"] = req.Offset })
	zzIf(req.Limit > 0, func() { payload["limit"] = req.Limit })
	zzIf(req.MaxChars > 0, func() { payload["maxChars"] = req.MaxChars })
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/compaction-blocks/"+url.PathEscape(blockID)+"/expand", payload)
}

func (c *Client) ListCompactionBlocks(ctx context.Context, botID string, activeOnly bool, limit int) ([]byte, error) {
	if err := c.Check(CapSessionRead, "list_compaction_blocks"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(botID)
	if target == "" {
		return nil, errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
	}
	qb := newQueryPathBuilder("/api/bots/" + url.PathEscape(target) + "/compaction-blocks")
	if activeOnly {
		qb.Add("activeOnly", "true")
	} else {
		qb.Add("activeOnly", "false")
	}
	qb.AddInt("limit", limit)
	return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
}

func (c *Client) ContextReceipts(ctx context.Context, botID, sessionID string, limit int) ([]byte, error) {
	if err := c.Check(CapSessionRead, "context_receipts"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(botID)
	if target == "" {
		return nil, errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
	}
	qb := newQueryPathBuilder("/api/bots/" + url.PathEscape(target) + "/context-receipts")
	if sid := strings.TrimSpace(sessionID); sid != "" {
		qb.Add("sessionId", sid)
	}
	qb.AddInt("limit", limit)
	return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
}

func (c *Client) TaskContextReceipt(ctx context.Context, taskID string) ([]byte, error) {
	if err := c.Check(CapSessionRead, "task_context_receipt"); err != nil {
		return nil, err
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return nil, errors.New("task ID is required")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/tasks/"+url.PathEscape(tid)+"/context-receipt", nil)
}

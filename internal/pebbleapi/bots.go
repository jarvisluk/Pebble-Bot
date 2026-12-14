package pebbleapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type OutboundImage struct {
	Path string `json:"path"`
	Alt  string `json:"alt,omitempty"`
}

type OutboundFile struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

type SendMessageRequest struct {
	BotID  string
	Text   string
	Images []OutboundImage
	Files  []OutboundFile
}

type BotMessageRequest struct {
	BotID   string
	Message string
	Async   bool
	Mode    string
	Hop     *int
}

type StageOpenRequest struct {
	BotID      string
	Kind       string
	Path       string
	TaskID     string
	RippleID   string
	TerminalID string
	Title      string
	Subtitle   string
	URL        string
	Target     string
	AutoOpen   bool
}

func (c *Client) ListBots(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapBotRead, "bot list"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/bots", nil)
}

func (c *Client) GetBot(ctx context.Context, botID string) ([]byte, error) {
	if err := c.Check(CapBotRead, "bot get"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(botID)
	if target == "" {
		return nil, errors.New("bot ID is required (--id or PEBBLE_BOT_ID)")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/bots/"+url.PathEscape(target), nil)
}

func (c *Client) CreateBot(ctx context.Context, payload map[string]any, validate bool) ([]byte, error) {
	if err := c.Check(CapBotMutate, "bot create"); err != nil {
		return nil, err
	}
	path := AppendValidateDryRunQuery("/api/bots", validate, false)
	return c.DoJSON(ctx, http.MethodPost, path, payload)
}

func (c *Client) UpdateBot(ctx context.Context, botID string, payload map[string]any, validate, dryRun bool) ([]byte, error) {
	if err := c.Check(CapBotMutate, "bot update"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(botID)
	if target == "" {
		return nil, errors.New("bot ID is required (--id or PEBBLE_BOT_ID)")
	}
	path := AppendValidateDryRunQuery("/api/bots/"+url.PathEscape(target), validate, dryRun)
	return c.DoJSON(ctx, http.MethodPatch, path, payload)
}

func (c *Client) DeleteBot(ctx context.Context, botID string) ([]byte, error) {
	if err := c.Check(CapBotMutate, "bot delete"); err != nil {
		return nil, err
	}
	target := strings.TrimSpace(botID)
	if target == "" {
		return nil, errors.New("bot ID is required")
	}
	return c.DoJSON(ctx, http.MethodDelete, "/api/bots/"+url.PathEscape(target), nil)
}

func (c *Client) ListTrashedBots(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapBotMutate, "bot trash list"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/bots/trash", nil)
}

func (c *Client) RestoreTrashedBot(ctx context.Context, botID string) ([]byte, error) {
	if err := c.Check(CapBotMutate, "bot restore"); err != nil {
		return nil, err
	}
	target := strings.TrimSpace(botID)
	if target == "" {
		return nil, errors.New("bot ID is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/trash/"+url.PathEscape(target)+"/restore", nil)
}

func (c *Client) PurgeTrashedBot(ctx context.Context, botID string) ([]byte, error) {
	if err := c.Check(CapBotMutate, "bot trash purge"); err != nil {
		return nil, err
	}
	target := strings.TrimSpace(botID)
	if target == "" {
		return nil, errors.New("bot ID is required")
	}
	return c.DoJSON(ctx, http.MethodDelete, "/api/bots/trash/"+url.PathEscape(target), nil)
}

func (c *Client) MessageBot(ctx context.Context, req BotMessageRequest) ([]byte, error) {
	if err := c.Check(CapBotMessage, "message_bot"); err != nil {
		return nil, err
	}
	target := strings.TrimSpace(req.BotID)
	if target == "" || strings.TrimSpace(req.Message) == "" {
		return nil, errors.New("botId and message are required")
	}
	hop := c.hop
	if req.Hop != nil {
		hop = *req.Hop
	}
	payload := map[string]any{
		"message":   req.Message,
		"fromBotId": c.selfBotID,
		"hop":       hop,
	}
	if c.taskID != "" {
		payload["fromTaskId"] = c.taskID
	}
	if req.Async {
		payload["async"] = true
	}
	if mode := strings.ToLower(strings.TrimSpace(req.Mode)); mode != "" {
		payload["mode"] = mode
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/message", payload)
}

func (c *Client) SendMessage(ctx context.Context, req SendMessageRequest) ([]byte, error) {
	if err := c.Check(CapBotSend, "send_message"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(req.BotID)
	if target == "" {
		return nil, errors.New("caller bot ID is unknown")
	}
	if strings.TrimSpace(req.Text) == "" && len(req.Images) == 0 && len(req.Files) == 0 {
		return nil, errors.New("text, images, or files is required")
	}
	payload := map[string]any{
		"text": req.Text,
	}
	if len(req.Images) > 0 {
		payload["images"] = req.Images
	}
	if len(req.Files) > 0 {
		payload["files"] = req.Files
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/outbound", payload)
}

func (c *Client) OpenStage(ctx context.Context, req StageOpenRequest) ([]byte, error) {
	if err := c.Check(CapStageOpen, "open_stage"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(req.BotID)
	if target == "" {
		return nil, errors.New("caller bot ID is unknown")
	}
	kind := strings.TrimSpace(req.Kind)
	if kind == "" {
		return nil, errors.New("kind is required")
	}
	payload := map[string]any{
		"kind":       kind,
		"path":       strings.TrimSpace(req.Path),
		"taskId":     strings.TrimSpace(req.TaskID),
		"rippleId":   strings.TrimSpace(req.RippleID),
		"terminalId": strings.TrimSpace(req.TerminalID),
		"title":      strings.TrimSpace(req.Title),
		"subtitle":   strings.TrimSpace(req.Subtitle),
		"url":        strings.TrimSpace(req.URL),
		"target":     strings.TrimSpace(req.Target),
		"autoOpen":   req.AutoOpen,
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/stage", payload)
}

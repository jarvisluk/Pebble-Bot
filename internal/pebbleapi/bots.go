package pebbleapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
	BotID, Text string
	Images      []OutboundImage
	Files       []OutboundFile
}
type BotMessageRequest struct {
	BotID, Message string
	Async          bool
	NotifyUser     bool
	Audience       string
	Mode           string
	ReplyDelivery  string
	ClientMsgID    string
	Hop            *int
}
type StageOpenRequest struct {
	BotID, Kind, Path, TaskID, RippleID, TerminalID, Title, Subtitle, URL, Target string
	AutoOpen, Pin                                                                 bool
}

func (c *Client) ListBots(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapBotRead, "bot list"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/bots", nil)
}
func (c *Client) ListBotRoster(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapBotRead, "bot list"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/bots?view=roster", nil)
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
	zzIf(req.Hop != nil, func() { hop = *req.Hop })
	payload := map[string]any{"message": req.Message, "fromBotId": c.selfBotID, "hop": hop}
	zzIf(c.taskID != "", func() { payload["fromTaskId"] = c.taskID })
	zzIf(req.Async, func() { payload["async"] = true })
	zzIf(req.NotifyUser, func() { payload["notifyUser"] = true })
	if audience := strings.ToLower(strings.TrimSpace(req.Audience)); audience != "" {
		payload["audience"] = audience
	}
	if mode := strings.ToLower(strings.TrimSpace(req.Mode)); mode != "" {
		payload["mode"] = mode
	}
	if replyDelivery := strings.ToLower(strings.TrimSpace(req.ReplyDelivery)); replyDelivery != "" {
		payload["replyDelivery"] = replyDelivery
	}
	clientMsgID := strings.TrimSpace(req.ClientMsgID)
	if clientMsgID == "" {
		var rnd [12]byte
		if _, rerr := rand.Read(rnd[:]); rerr == nil {
			clientMsgID = "cb_" + hex.EncodeToString(rnd[:])
		}
	}
	if clientMsgID != "" {
		payload["clientMsgId"] = clientMsgID
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/message", payload)
}

// ChatBot sends a direct user/CLI message to a bot via the running Hub HTTP API.
func (c *Client) ChatBot(ctx context.Context, botID, message, source string) ([]byte, error) {
	if err := c.Check(CapBotMessage, "chat"); err != nil {
		return nil, err
	}
	target := strings.TrimSpace(botID)
	if target == "" || strings.TrimSpace(message) == "" {
		return nil, errors.New("botId and message are required")
	}
	src := strings.TrimSpace(source)
	if src == "" {
		src = "cli"
	}
	payload := map[string]any{"message": message, "source": src}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/message", payload)
}
func (c *Client) SendMessage(ctx context.Context, req SendMessageRequest) ([]byte, error) {
	if !c.CanSendOutboundMessage() {
		return nil, errors.New("send_message is unavailable in sub-bot sessions; reply directly in ordinary text or post updates via ripple_post")
	}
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
	payload := map[string]any{"text": req.Text}
	zzIf(len(req.Images) > 0, func() { payload["images"] = req.Images })
	zzIf(len(req.Files) > 0, func() { payload["files"] = req.Files })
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
	payload := map[string]any{"kind": kind, "path": strings.TrimSpace(req.Path), "taskId": strings.TrimSpace(req.TaskID), "rippleId": strings.TrimSpace(req.RippleID), "terminalId": strings.TrimSpace(req.TerminalID), "title": strings.TrimSpace(req.Title), "subtitle": strings.TrimSpace(req.Subtitle), "url": strings.TrimSpace(req.URL), "target": strings.TrimSpace(req.Target), "autoOpen": req.AutoOpen}
	zzIf(req.Pin, func() { payload["pin"] = true })
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/stage", payload)
}
func (c *Client) ListPinnedArtifacts(ctx context.Context, botID string) ([]byte, error) {
	if err := c.Check(CapStageOpen, "pin_artifact"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(botID)
	if target == "" {
		return nil, errors.New("caller bot ID is unknown")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/bots/"+url.PathEscape(target)+"/pinned-artifacts", nil)
}
func (c *Client) PinArtifact(ctx context.Context, botID, relPath, title string) ([]byte, error) {
	if err := c.Check(CapStageOpen, "pin_artifact"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(botID)
	if target == "" {
		return nil, errors.New("caller bot ID is unknown")
	}
	cleanPath := strings.TrimSpace(relPath)
	if cleanPath == "" {
		return nil, errors.New("path is required")
	}
	payload := map[string]any{"path": cleanPath, "pinnedBy": "bot"}
	zzIf(strings.TrimSpace(title) != "", func() { payload["title"] = strings.TrimSpace(title) })
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/pinned-artifacts", payload)
}
func (c *Client) UnpinArtifact(ctx context.Context, botID, relPath string) ([]byte, error) {
	if err := c.Check(CapStageOpen, "pin_artifact"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(botID)
	if target == "" {
		return nil, errors.New("caller bot ID is unknown")
	}
	cleanPath := strings.TrimSpace(relPath)
	if cleanPath == "" {
		return nil, errors.New("path is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/pinned-artifacts/unpin", map[string]any{"path": cleanPath})
}

package pebbleapi

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type SessionListRequest struct {
	BotID, Query string
	Limit        int
}
type SessionRecallRequest struct {
	SessionID, BotID    string
	Tail, Offset, Limit int
	Query               string
	MaxChars            int
	MessageID           string
}
type SessionRotateRequest struct {
	BotID, HandoffNote string
	Defer              bool
}
type HistorySearchRequest struct {
	Query, BotID, SessionID, Before, After string
	Limit, MaxChars                        int
}
type CacheProbeRequest struct {
	Harness, Provider, Model, BotID string
}

func (c *Client) ListSessions(ctx context.Context, req SessionListRequest) ([]byte, error) {
	if err := c.Check(CapSessionRead, "session list"); err != nil {
		return nil, err
	}
	qb := newQueryPathBuilder("/api/sessions")
	if target := strings.TrimSpace(req.BotID); target != "" {
		qb.Add("botId", target)
	}
	qb.Add("callerBotId", c.selfBotID)
	qb.AddInt("limit", req.Limit)
	qb.Add("query", strings.TrimSpace(req.Query))
	return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
}
func (c *Client) RecallSession(ctx context.Context, req SessionRecallRequest) ([]byte, error) {
	if err := c.Check(CapSessionRead, "recall_session"); err != nil {
		return nil, err
	}
	sid, targetBot := cmp.Or(strings.TrimSpace(req.SessionID), "previous"), strings.TrimSpace(req.BotID)
	zzIf(targetBot == "" && sid == "previous", func() { targetBot = c.selfBotID })
	qb := newQueryPathBuilder("/api/sessions/" + url.PathEscape(sid))
	qb.Add("botId", targetBot)
	qb.Add("callerBotId", c.selfBotID)
	if tid := strings.TrimSpace(c.taskID); tid != "" {
		qb.Add("callerTaskId", tid)
	}
	qb.AddInt("limit", req.Limit)
	qb.AddInt("maxChars", req.MaxChars)
	qb.Add("messageId", strings.TrimSpace(req.MessageID))
	qb.AddInt("offset", req.Offset)
	qb.Add("query", strings.TrimSpace(req.Query))
	qb.AddInt("tail", req.Tail)
	return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
}
func (c *Client) RotateSession(ctx context.Context, req SessionRotateRequest) ([]byte, error) {
	if err := c.Check(CapSessionMutate, "session rotate"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(req.BotID)
	if target == "" {
		return nil, errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/rotate", map[string]any{"handoffNote": req.HandoffNote, "defer": req.Defer})
}
func (c *Client) SearchHistory(ctx context.Context, req HistorySearchRequest) ([]byte, error) {
	if err := c.Check(CapSessionRead, "search_history"); err != nil {
		return nil, err
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return nil, errors.New("query is required")
	}
	targetBot := cmp.Or(strings.TrimSpace(req.BotID), c.selfBotID)
	var basePath string
	if targetBot != "" && targetBot != "*" {
		basePath = "/api/bots/" + url.PathEscape(targetBot) + "/history"
	} else {
		basePath = "/api/history"
	}
	qb := newQueryPathBuilder(basePath)
	qb.Add("after", strings.TrimSpace(req.After))
	qb.Add("before", strings.TrimSpace(req.Before))
	if targetBot == "*" {
		qb.Add("botId", "*")
	}
	qb.Add("callerBotId", c.selfBotID)
	if tid := strings.TrimSpace(c.taskID); tid != "" {
		qb.Add("callerTaskId", tid)
	}
	qb.AddInt("limit", req.Limit)
	qb.AddInt("maxChars", req.MaxChars)
	qb.Add("query", query)
	qb.Add("sessionId", strings.TrimSpace(req.SessionID))
	return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
}
func (c *Client) ListCacheWindows(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapCacheRead, "cache list"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/cache-windows", nil)
}
func (c *Client) StartCacheProbe(ctx context.Context, req CacheProbeRequest) ([]byte, error) {
	if err := c.Check(CapCacheMutate, "cache probe"); err != nil {
		return nil, err
	}
	hVal, bVal := strings.TrimSpace(req.Harness), strings.TrimSpace(req.BotID)
	if hVal == "" && bVal == "" {
		return nil, errors.New("--harness or --bot is required")
	}
	payload := map[string]any{}
	zzIf(hVal != "", func() { payload["harness"] = hVal })
	if pVal := strings.TrimSpace(req.Provider); pVal != "" {
		payload["provider"] = pVal
	}
	if mVal := strings.TrimSpace(req.Model); mVal != "" {
		payload["model"] = mVal
	}
	zzIf(bVal != "", func() { payload["botId"] = bVal })
	return c.DoJSON(ctx, http.MethodPost, "/api/cache-windows/probe", payload)
}
func (c *Client) CancelCacheProbe(ctx context.Context, profileKey string) ([]byte, error) {
	if err := c.Check(CapCacheMutate, "cache cancel"); err != nil {
		return nil, err
	}
	key := strings.TrimSpace(profileKey)
	if key == "" {
		return nil, errors.New("profileKey is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/cache-windows/probe/cancel", map[string]any{"profileKey": key})
}
func (c *Client) DeleteCacheProfile(ctx context.Context, profileKey string) ([]byte, error) {
	if err := c.Check(CapCacheMutate, "cache delete"); err != nil {
		return nil, err
	}
	key := strings.TrimSpace(profileKey)
	if key == "" {
		return nil, errors.New("profileKey is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/cache-windows/profile/delete", map[string]any{"profileKey": key})
}

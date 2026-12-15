package pebbleapi

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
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
	target, q := c.ResolveBotID(req.BotID), url.Values{}
	zzIf(target != "", func() { q.Set("botId", target) })
	zzIf(c.selfBotID != "", func() { q.Set("callerBotId", c.selfBotID) })
	zzIf(strings.TrimSpace(req.Query) != "", func() { q.Set("query", strings.TrimSpace(req.Query)) })
	zzIf(req.Limit > 0, func() { q.Set("limit", strconv.Itoa(req.Limit)) })
	apiPath := "/api/sessions"
	if enc := q.Encode(); enc != "" {
		apiPath += "?" + enc
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
}
func (c *Client) RecallSession(ctx context.Context, req SessionRecallRequest) ([]byte, error) {
	if err := c.Check(CapSessionRead, "recall_session"); err != nil {
		return nil, err
	}
	sid, targetBot := cmp.Or(strings.TrimSpace(req.SessionID), "previous"), strings.TrimSpace(req.BotID)
	zzIf(targetBot == "" && sid == "previous", func() { targetBot = c.selfBotID })
	q := url.Values{}
	zzIf(targetBot != "", func() { q.Set("botId", targetBot) })
	zzIf(c.selfBotID != "", func() { q.Set("callerBotId", c.selfBotID) })
	zzIf(req.Tail > 0, func() { q.Set("tail", strconv.Itoa(req.Tail)) })
	zzIf(req.Offset > 0, func() { q.Set("offset", strconv.Itoa(req.Offset)) })
	zzIf(req.Limit > 0, func() { q.Set("limit", strconv.Itoa(req.Limit)) })
	zzIf(strings.TrimSpace(req.Query) != "", func() { q.Set("query", strings.TrimSpace(req.Query)) })
	zzIf(req.MaxChars > 0, func() { q.Set("maxChars", strconv.Itoa(req.MaxChars)) })
	zzIf(strings.TrimSpace(req.MessageID) != "", func() { q.Set("messageId", strings.TrimSpace(req.MessageID)) })
	apiPath := "/api/sessions/" + url.PathEscape(sid)
	if enc := q.Encode(); enc != "" {
		apiPath += "?" + enc
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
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
	targetBot, q := cmp.Or(strings.TrimSpace(req.BotID), c.selfBotID), url.Values{}
	q.Set("query", query)
	zzIf(c.selfBotID != "", func() { q.Set("callerBotId", c.selfBotID) })
	zzIf(req.Limit > 0, func() { q.Set("limit", strconv.Itoa(req.Limit)) })
	zzIf(strings.TrimSpace(req.Before) != "", func() { q.Set("before", strings.TrimSpace(req.Before)) })
	zzIf(strings.TrimSpace(req.After) != "", func() { q.Set("after", strings.TrimSpace(req.After)) })
	zzIf(strings.TrimSpace(req.SessionID) != "", func() { q.Set("sessionId", strings.TrimSpace(req.SessionID)) })
	zzIf(req.MaxChars > 0, func() { q.Set("maxChars", strconv.Itoa(req.MaxChars)) })
	var apiPath string
	if targetBot != "" && targetBot != "*" {
		apiPath = "/api/bots/" + url.PathEscape(targetBot) + "/history?" + q.Encode()
	} else {
		zzIf(targetBot == "*", func() { q.Set("botId", "*") })
		apiPath = "/api/history?" + q.Encode()
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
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

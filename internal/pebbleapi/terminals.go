package pebbleapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func (c *Client) ListTerminals(ctx context.Context, botID string) ([]byte, error) {
	if err := c.Check(CapBotRead, "terminal list"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(botID)
	if target == "" {
		return nil, errors.New("bot ID is required (--bot or PEBBLE_BOT_ID)")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/bots/"+url.PathEscape(target)+"/terminals", nil)
}
func (c *Client) ReadTerminal(ctx context.Context, terminalID string, tail int) ([]byte, error) {
	if err := c.Check(CapBotRead, "terminal read"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(terminalID)
	if id == "" {
		return nil, errors.New("terminal ID is required")
	}
	path := "/api/terminals/" + url.PathEscape(id) + "/output"
	zzIf(tail > 0, func() { path = fmt.Sprintf("%s?tail=%d", path, tail) })
	return c.DoJSON(ctx, http.MethodGet, path, nil)
}

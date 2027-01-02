package pebbleapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func (c *Client) ListSyncConflicts(ctx context.Context, includeAll, includeDiff bool) ([]byte, error) {
	if err := c.Check(CapSyncRead, "sync conflicts list"); err != nil {
		return nil, err
	}
	qb := newQueryPathBuilder("/api/sync/conflicts")
	if includeAll {
		qb.Add("all", "1")
	}
	if includeDiff {
		qb.Add("diff", "1")
	}
	return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
}

func (c *Client) ResolveSyncConflict(ctx context.Context, conflictID, action string) ([]byte, error) {
	if err := c.Check(CapSyncMutate, "sync conflicts resolve"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(conflictID)
	if id == "" {
		return nil, errors.New("conflict ID is required")
	}
	act := strings.ToLower(strings.TrimSpace(action))
	switch act {
	case "keep_local", "keep_conflict", "keep_both":
	default:
		return nil, fmt.Errorf("invalid --action %q (want keep_local, keep_conflict, or keep_both)", action)
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/sync/conflicts/"+url.PathEscape(id)+"/resolve", map[string]any{
		"action": act,
	})
}

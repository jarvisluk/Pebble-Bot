package pebbleapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type WorktreeListRequest struct {
	BotID, RepoRoot, Status string
}
type WorktreePruneRequest struct {
	BotID, RepoRoot      string
	DryRun, IncludeDirty bool
	OlderThanHours       int
	TaskIDs              []string
	OrphanOnly           bool
}

func (c *Client) ListWorktrees(ctx context.Context, req WorktreeListRequest) ([]byte, error) {
	if err := c.Check(CapWorktreeRead, "worktree list"); err != nil {
		return nil, err
	}
	q := url.Values{}
	if b := strings.TrimSpace(req.BotID); b != "" {
		q.Set("botId", b)
	}
	if r := strings.TrimSpace(req.RepoRoot); r != "" {
		q.Set("repo", r)
	}
	if st := strings.TrimSpace(req.Status); st != "" {
		q.Set("status", st)
	}
	apiPath := "/api/worktrees"
	if enc := q.Encode(); enc != "" {
		apiPath += "?" + enc
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
}
func (c *Client) PruneWorktrees(ctx context.Context, req WorktreePruneRequest) ([]byte, error) {
	if err := c.Check(CapWorktreeMutate, "worktree prune"); err != nil {
		return nil, err
	}
	payload := map[string]any{}
	if b := strings.TrimSpace(req.BotID); b != "" {
		payload["botId"] = b
	}
	if r := strings.TrimSpace(req.RepoRoot); r != "" {
		payload["repoRoot"] = r
	}
	zzIf(req.DryRun, func() { payload["dryRun"] = true })
	zzIf(req.IncludeDirty, func() { payload["includeDirty"] = true })
	zzIf(req.OlderThanHours > 0, func() { payload["olderThanHours"] = req.OlderThanHours })
	zzIf(len(req.TaskIDs) > 0, func() { payload["taskIds"] = req.TaskIDs })
	zzIf(req.OrphanOnly, func() { payload["orphanOnly"] = true })
	return c.DoJSON(ctx, http.MethodPost, "/api/worktrees/prune", payload)
}
func (c *Client) RemoveWorktree(ctx context.Context, id string, force bool) ([]byte, error) {
	if err := c.Check(CapWorktreeMutate, "worktree remove"); err != nil {
		return nil, err
	}
	wtID := strings.TrimSpace(id)
	if wtID == "" {
		return nil, errors.New("worktree id is required")
	}
	segs := strings.Split(wtID, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	apiPath := "/api/worktrees/" + strings.Join(segs, "/")
	zzIf(force, func() { apiPath += "?force=1" })
	return c.DoJSON(ctx, http.MethodDelete, apiPath, nil)
}

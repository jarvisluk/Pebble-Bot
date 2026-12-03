package pebbleapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type WorktreeListRequest struct {
	BotID    string
	RepoRoot string
	Status   string
}

type WorktreePruneRequest struct {
	BotID          string
	RepoRoot       string
	DryRun         bool
	IncludeDirty   bool
	OlderThanHours int
	TaskIDs        []string
	OrphanOnly     bool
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
	if req.DryRun {
		payload["dryRun"] = true
	}
	if req.IncludeDirty {
		payload["includeDirty"] = true
	}
	if req.OlderThanHours > 0 {
		payload["olderThanHours"] = req.OlderThanHours
	}
	if len(req.TaskIDs) > 0 {
		payload["taskIds"] = req.TaskIDs
	}
	if req.OrphanOnly {
		payload["orphanOnly"] = true
	}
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
	// Encode each path segment individually so slash-containing orphan branch IDs
	// (e.g. orphan:branch:<repo>:pebble/<name>) match Go's /api/worktrees/{id...}
	// wildcard cleanly without percent-encoded slash rejections.
	segs := strings.Split(wtID, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	apiPath := "/api/worktrees/" + strings.Join(segs, "/")
	if force {
		apiPath += "?force=1"
	}
	return c.DoJSON(ctx, http.MethodDelete, apiPath, nil)
}

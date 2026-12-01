package channel

import (
	"bot-hub/internal/hub"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

func (s *HTTPServer) handleListWorktrees(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !ensureCoordinatorScoped(w, r, "listing worktrees") {
		return
	}
	p := authPrincipalFromRequest(r)
	q := r.URL.Query()
	botID := strings.TrimSpace(q.Get("botId"))
	repo := strings.TrimSpace(q.Get("repo"))
	status := strings.TrimSpace(q.Get("status"))

	if p.Kind == principalScoped {
		if botID != "" && botID != p.BotID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot list another bot's worktrees"})
			return
		}
		botID = p.BotID
	}

	entries, err := s.hub.ListWorktrees(r.Context(), botID, repo, status)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	if entries == nil {
		entries = []hub.WorktreeEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"worktrees": entries})
}

func (s *HTTPServer) handlePruneWorktrees(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !ensureCoordinatorScoped(w, r, "pruning worktrees") {
		return
	}
	var req hub.WorktreePruneRequest
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped {
		if strings.TrimSpace(req.BotID) != "" && strings.TrimSpace(req.BotID) != p.BotID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot prune another bot's worktrees"})
			return
		}
		req.BotID = p.BotID
	}

	res, err := s.hub.PruneWorktrees(r.Context(), req)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleRemoveWorktree(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !ensureCoordinatorScoped(w, r, "removing worktrees") {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "worktree id is required"})
		return
	}
	force := queryBool(r, "force")

	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		entries, err := s.hub.ListWorktrees(r.Context(), "", "", "")
		if err != nil {
			writeHubErr(w, err)
			return
		}
		var matched *hub.WorktreeEntry
		for i := range entries {
			if entries[i].ID == id || (entries[i].TaskID != "" && entries[i].TaskID == id) {
				cp := entries[i]
				matched = &cp
				break
			}
		}
		if matched == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": hub.ErrWorktreeNotFound.Error()})
			return
		}
		if matched.BotID == "" || matched.BotID != p.BotID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot remove another bot's or orphan worktree"})
			return
		}
	}

	entry, err := s.hub.RemoveWorktree(r.Context(), id, force)
	if err != nil {
		if errors.Is(err, hub.ErrWorktreeNotFound) {
			writeHubErr(w, err)
			return
		}
		msg := err.Error()
		switch {
		case strings.Contains(msg, "dirty file"):
			writeJSON(w, http.StatusConflict, map[string]any{
				"code":  "worktree_dirty",
				"error": msg,
			})
			return
		case strings.Contains(msg, "active task"), strings.Contains(msg, "waiting task"):
			writeJSON(w, http.StatusConflict, map[string]any{
				"code":  "worktree_busy",
				"error": msg,
			})
			return
		}
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"removed":  true,
		"worktree": entry,
	})
}

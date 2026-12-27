package hub

import (
	"bot-hub/internal/config"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const ProjectFocusScopeSession, ProjectFocusScopePersistent, ProjectFocusScopeAll = "session", "persistent", "all"

var ErrProjectForbidden = errors.New("project access forbidden")

type BotProjectFocus struct {
	BotID            string `json:"botId"`
	EffectiveTarget  string `json:"effectiveTarget,omitempty"`
	ActiveScope      string `json:"activeScope,omitempty"`
	PersistentTarget string `json:"persistentTarget,omitempty"`
	SessionTarget    string `json:"sessionTarget,omitempty"`
	SessionID        string `json:"sessionId,omitempty"`
	ContextDigest    string `json:"contextDigest,omitempty"`
	ContextMarkdown  string `json:"contextMarkdown,omitempty"`
}
type SetBotProjectFocusRequest struct {
	Target         string `json:"target,omitempty"`
	Scope          string `json:"scope,omitempty"`
	IncludeContext *bool  `json:"includeContext,omitempty"`
	MaxChars       int    `json:"maxChars,omitempty"`
}

func (l *botLane) clearSessionProjectFocus() {
	if l == nil {
		return
	}
	l.projCtxMu.Lock()
	l.sessionProjTarget, l.sessionProjSessID = "", ""
	l.projCtxMu.Unlock()
}
func (h *Hub) activeBotSessionID(botID string, lane *botLane) string {
	if lane != nil {
		lane.turnMu.Lock()
		active := strings.TrimSpace(lane.activeSessionID)
		lane.turnMu.Unlock()
		if active != "" {
			return active
		}
	}
	if h != nil && h.store != nil {
		if rec, ok := h.store.Get(botID); ok {
			if sid := strings.TrimSpace(rec.ID); sid != "" {
				return sid
			}
		}
	}
	return ""
}
func effectiveBotProjectTargetForSession(bot config.BotConfig, lane *botLane, sessID string) (effective, scope, persistent, session string) {
	if persistent = strings.TrimSpace(bot.ProjectTarget); lane != nil {
		lane.projCtxMu.Lock()
		st, ss := strings.TrimSpace(lane.sessionProjTarget), strings.TrimSpace(lane.sessionProjSessID)
		lane.projCtxMu.Unlock()
		zzIf(st != "" && (ss == "" || ss == strings.TrimSpace(sessID)), func() { session = st })
	}
	if session != "" {
		return session, ProjectFocusScopeSession, persistent, session
	}
	if persistent != "" {
		return persistent, ProjectFocusScopePersistent, persistent, ""
	}
	return "", "", "", ""
}
func (h *Hub) EffectiveBotProjectTarget(botID string) string {
	if h == nil {
		return ""
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	var bot config.BotConfig
	zzIf(ok, func() { bot = lane.bot })
	h.lanesMu.RUnlock()
	if !ok {
		return ""
	}
	sessID := h.activeBotSessionID(botID, lane)
	eff, _, _, _ := effectiveBotProjectTargetForSession(bot, lane, sessID)
	return eff
}
func (h *Hub) GetBotProjectFocus(botID string) (BotProjectFocus, error) {
	if h == nil {
		return BotProjectFocus{}, errors.New("hub unavailable")
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	var bot config.BotConfig
	zzIf(ok, func() { bot = lane.bot })
	h.lanesMu.RUnlock()
	if !ok {
		return BotProjectFocus{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	sessID := h.activeBotSessionID(botID, lane)
	eff, scope, persistent, session := effectiveBotProjectTargetForSession(bot, lane, sessID)
	return BotProjectFocus{BotID: botID, EffectiveTarget: eff, ActiveScope: scope, PersistentTarget: persistent, SessionTarget: session, SessionID: sessID}, nil
}
func normalizeProjectFocusScope(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ProjectFocusScopeSession:
		return ProjectFocusScopeSession, nil
	case ProjectFocusScopePersistent:
		return ProjectFocusScopePersistent, nil
	case ProjectFocusScopeAll:
		return ProjectFocusScopeAll, nil
	default:
		return "", fmt.Errorf("invalid project focus scope %q (expected session, persistent, or all)", raw)
	}
}
func isClearProjectTarget(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	return s == "" || s == "off" || s == "clear" || s == "none"
}
func (h *Hub) SetBotProjectFocus(ctx context.Context, botID string, req SetBotProjectFocusRequest) (BotProjectFocus, error) {
	if h == nil {
		return BotProjectFocus{}, errors.New("hub unavailable")
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	scope, err := normalizeProjectFocusScope(req.Scope)
	if err != nil {
		return BotProjectFocus{}, err
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	var bot config.BotConfig
	zzIf(ok, func() { bot = lane.bot })
	h.lanesMu.RUnlock()
	if !ok {
		return BotProjectFocus{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	if isClearProjectTarget(req.Target) {
		switch scope {
		case ProjectFocusScopeSession:
			lane.clearSessionProjectFocus()
		case ProjectFocusScopePersistent, ProjectFocusScopeAll:
			lane.clearSessionProjectFocus()
			empty := ""
			if _, err := h.UpdateBot(botID, BotUpdate{ProjectTarget: &empty}); err != nil {
				return BotProjectFocus{}, err
			}
		}
		return h.GetBotProjectFocus(botID)
	}
	if scope == ProjectFocusScopeAll {
		return BotProjectFocus{}, errors.New(`scope "all" is only valid when clearing project focus`)
	}
	norm, err := config.NormalizeProjectTarget(req.Target)
	if err != nil {
		return BotProjectFocus{}, err
	}
	projID, nodeID := config.ParseProjectTarget(norm)
	if err := h.authorizeProjectAccess(ctx, projID, ProjectOpRead); err != nil {
		return BotProjectFocus{}, err
	}
	if !bot.CanAccessProject(projID) {
		return BotProjectFocus{}, fmt.Errorf("bot %q is not allowed to access project %q: %w", botID, projID, ErrProjectForbidden)
	}
	if !h.ProjectExists(projID) {
		cfgs := h.snapshotProjectConfigs()
		if len(cfgs) == 0 {
			return BotProjectFocus{}, fmt.Errorf("project %q not found (no projects registered): %w", projID, ErrProjectNotFound)
		}
		ids := make([]string, 0, len(cfgs))
		for _, c := range cfgs {
			zzIf(bot.CanAccessProject(c.ID), func() { ids = append(ids, c.ID) })
		}
		if len(ids) == 0 {
			return BotProjectFocus{}, fmt.Errorf("project %q not found: %w", projID, ErrProjectNotFound)
		}
		return BotProjectFocus{}, fmt.Errorf("project %q not found (available: %s): %w", projID, strings.Join(ids, ", "), ErrProjectNotFound)
	}
	if nodeID != "" && !h.isLocalNodeTarget(nodeID) {
		knownNode := false
		if h.nodes != nil {
			if _, found := h.nodes.Get(nodeID); found {
				knownNode = true
			}
		}
		if !knownNode && !h.knownProjectNodes(projID)[nodeID] {
			return BotProjectFocus{}, fmt.Errorf("node %q is not known for project %q", nodeID, projID)
		}
	}
	if scope == ProjectFocusScopePersistent {
		lane.clearSessionProjectFocus()
		if _, err := h.UpdateBot(botID, BotUpdate{ProjectTarget: &norm}); err != nil {
			return BotProjectFocus{}, err
		}
	} else {
		sessID := h.activeBotSessionID(botID, lane)
		if sessID == "" && h.store != nil {
			if sess, sErr := h.store.EnsureActiveSession(botID, bot.Harness, bot.Model); sErr == nil {
				sessID = sess.ID
			}
		}
		lane.projCtxMu.Lock()
		lane.sessionProjTarget, lane.sessionProjSessID = norm, sessID
		lane.projCtxMu.Unlock()
	}
	res, err := h.GetBotProjectFocus(botID)
	if err != nil {
		return BotProjectFocus{}, err
	}
	if includeCtx := req.IncludeContext == nil || *req.IncludeContext; includeCtx {
		pctxCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		pctx, pErr := h.GetProjectContext(pctxCtx, ProjectContextRequest{ProjectID: projID, NodeID: nodeID, MaxChars: req.MaxChars})
		cancel()
		if pErr == nil && pctx != nil && !pctx.IsEmpty() {
			res.ContextDigest = pctx.Digest
			if res.ContextMarkdown = strings.TrimSpace(pctx.FormatForCoordinator()); lane.busy.Load() {
				lane.turnMu.Lock()
				inFlightSess := strings.TrimSpace(lane.activeSessionID)
				lane.turnMu.Unlock()
				if inFlightSess != "" {
					lane.projCtxMu.Lock()
					lane.lastProjSessID, lane.lastProjHarness, lane.lastProjTarget, lane.lastProjDigest = inFlightSess, bot.Harness, norm, pctx.Digest
					lane.projCtxMu.Unlock()
				}
			}
		}
	}
	return res, nil
}

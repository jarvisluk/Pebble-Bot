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

type MemorySearchRequest struct {
	Query, Scope, BotID, ProjectID, Kind   string
	Tags                                   []string
	Status                                 string
	IncludeSessions, IncludeDaily, Compact bool
	Limit                                  int
}
type MemoryReadRequest struct {
	ID, Path, Scope, BotID, ProjectID string
	StartLine, EndLine                int
}
type MemorySaveRequest struct {
	ID, Scope, BotID, ProjectID, Kind, Title, Text, Why string
	Tags                                                []string
	Pin                                                 *bool
	Status, ValidFrom, ValidUntil, Supersedes           string
	Daily                                               bool
	Date, SourceAuthor                                  string
}
type MemoryForgetRequest struct {
	ID, Reason          string
	HardDelete, Dismiss bool
}
type MemoryDreamRequest struct {
	BotID string
	Force bool
}
type MemoryImportMagpieRequest struct {
	Mode, BotID string
	DryRun      bool
}

func (c *Client) SearchMemory(ctx context.Context, req MemorySearchRequest) ([]byte, error) {
	if err := c.Check(CapMemoryRead, "recall_memory"); err != nil {
		return nil, err
	}
	scope, botID, projectID := strings.TrimSpace(req.Scope), strings.TrimSpace(req.BotID), strings.TrimSpace(req.ProjectID)
	zzIf(scope == "" && botID == "" && projectID != "", func() { scope = "project" })
	if scope == "" && botID == "" && projectID == "" {
		scope = "all"
		zzIf(c.projectID != "", func() { projectID = c.projectID })
	}
	zzIf(scope == "bot" && botID == "", func() { botID = c.selfBotID })
	zzIf(scope == "project" && projectID == "", func() { projectID = c.projectID })
	q := url.Values{}
	zzIf(scope != "", func() { q.Set("scope", scope) })
	zzIf(botID != "", func() { q.Set("botId", botID) })
	zzIf(projectID != "", func() { q.Set("projectId", projectID) })
	zzIf(c.selfBotID != "", func() { q.Set("callerBotId", c.selfBotID) })
	zzIf(strings.TrimSpace(req.Query) != "", func() { q.Set("query", strings.TrimSpace(req.Query)) })
	zzIf(strings.TrimSpace(req.Kind) != "", func() { q.Set("kind", strings.TrimSpace(req.Kind)) })
	zzIf(len(req.Tags) > 0, func() { q.Set("tags", strings.Join(req.Tags, ",")) })
	zzIf(strings.TrimSpace(req.Status) != "", func() { q.Set("status", strings.TrimSpace(req.Status)) })
	zzIf(req.IncludeSessions, func() { q.Set("includeSessions", "1") })
	zzIf(req.IncludeDaily, func() { q.Set("includeDaily", "1") })
	zzIf(req.Compact, func() { q.Set("compact", "1") })
	zzIf(req.Limit > 0, func() { q.Set("limit", strconv.Itoa(req.Limit)) })
	apiPath := "/api/memory"
	if enc := q.Encode(); enc != "" {
		apiPath += "?" + enc
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
}
func (c *Client) ReadMemory(ctx context.Context, req MemoryReadRequest) ([]byte, error) {
	if err := c.Check(CapMemoryRead, "read_memory"); err != nil {
		return nil, err
	}
	id, rawPath := strings.TrimSpace(req.ID), strings.TrimSpace(req.Path)
	if id == "" && rawPath == "" {
		return nil, errors.New("id or path is required")
	}
	seg := id
	seg = cmp.Or(seg, "_")
	q := url.Values{}
	zzIf(rawPath != "", func() { q.Set("path", rawPath) })
	scope, projectID := strings.TrimSpace(req.Scope), strings.TrimSpace(req.ProjectID)
	zzIf(scope == "" && projectID != "", func() { scope = "project" })
	zzIf(strings.EqualFold(scope, "project") && projectID == "", func() { projectID = c.projectID })
	zzIf(scope != "", func() { q.Set("scope", scope) })
	botID := strings.TrimSpace(req.BotID)
	zzIf(botID == "" && id == "" && projectID == "" && !strings.EqualFold(scope, "project") && !strings.EqualFold(scope, "global") && c.selfBotID != "", func() { botID = c.selfBotID })
	zzIf(botID != "", func() { q.Set("botId", botID) })
	zzIf(projectID != "", func() { q.Set("projectId", projectID) })
	zzIf(c.selfBotID != "", func() { q.Set("callerBotId", c.selfBotID) })
	zzIf(req.StartLine > 0, func() { q.Set("startLine", strconv.Itoa(req.StartLine)) })
	zzIf(req.EndLine > 0, func() { q.Set("endLine", strconv.Itoa(req.EndLine)) })
	apiPath := "/api/memory/" + url.PathEscape(seg)
	if enc := q.Encode(); enc != "" {
		apiPath += "?" + enc
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
}
func (c *Client) SaveMemory(ctx context.Context, req MemorySaveRequest) ([]byte, error) {
	if err := c.Check(CapMemoryMutate, "save_memory"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Text) == "" {
		return nil, errors.New("text is required")
	}
	scope, targetBot, projectID := strings.TrimSpace(req.Scope), strings.TrimSpace(req.BotID), strings.TrimSpace(req.ProjectID)
	if scope == "" {
		switch {
		case projectID != "":
			scope = "project"
		case targetBot == "" && c.projectID != "":
			scope, projectID = "project", c.projectID
		case targetBot != "" || c.selfBotID != "":
			scope = "bot"
		default:
			scope = "global"
		}
	}
	zzIf(strings.EqualFold(scope, "project") && projectID == "", func() { projectID = c.projectID })
	zzIf(strings.EqualFold(scope, "bot") && targetBot == "", func() { targetBot = c.selfBotID })
	author := cmp.Or(strings.TrimSpace(req.SourceAuthor), "agent")
	payload := map[string]any{"scope": scope, "text": req.Text, "sourceAuthor": author}
	zzIf(c.selfBotID != "", func() { payload["callerBotId"] = c.selfBotID })
	zzIf(targetBot != "" && strings.EqualFold(scope, "bot"), func() { payload["botId"] = targetBot })
	zzIf(projectID != "" && strings.EqualFold(scope, "project"), func() { payload["projectId"] = projectID })
	zzIf(strings.TrimSpace(req.ID) != "", func() { payload["id"] = strings.TrimSpace(req.ID) })
	zzIf(strings.TrimSpace(req.Kind) != "", func() { payload["kind"] = strings.TrimSpace(req.Kind) })
	zzIf(strings.TrimSpace(req.Title) != "", func() { payload["title"] = strings.TrimSpace(req.Title) })
	zzIf(strings.TrimSpace(req.Why) != "", func() { payload["why"] = strings.TrimSpace(req.Why) })
	zzIf(len(req.Tags) > 0, func() { payload["tags"] = req.Tags })
	zzIf(req.Pin != nil, func() { payload["pin"] = *req.Pin })
	zzIf(strings.TrimSpace(req.Status) != "", func() { payload["status"] = strings.TrimSpace(req.Status) })
	zzIf(strings.TrimSpace(req.ValidFrom) != "", func() { payload["validFrom"] = strings.TrimSpace(req.ValidFrom) })
	zzIf(strings.TrimSpace(req.ValidUntil) != "", func() { payload["validUntil"] = strings.TrimSpace(req.ValidUntil) })
	zzIf(strings.TrimSpace(req.Supersedes) != "", func() { payload["supersedes"] = strings.TrimSpace(req.Supersedes) })
	zzIf(req.Daily, func() { payload["daily"] = true })
	zzIf(strings.TrimSpace(req.Date) != "", func() { payload["date"] = strings.TrimSpace(req.Date) })
	return c.DoJSON(ctx, http.MethodPost, "/api/memory", payload)
}
func (c *Client) ForgetMemory(ctx context.Context, req MemoryForgetRequest) ([]byte, error) {
	if err := c.Check(CapMemoryMutate, "forget_memory"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		return nil, errors.New("id is required")
	}
	q := url.Values{}
	zzIf(c.selfBotID != "", func() { q.Set("callerBotId", c.selfBotID) })
	zzIf(strings.TrimSpace(req.Reason) != "", func() { q.Set("reason", strings.TrimSpace(req.Reason)) })
	zzIf(req.HardDelete, func() { q.Set("hard", "1") })
	zzIf(req.Dismiss, func() { q.Set("dismiss", "1") })
	apiPath := "/api/memory/" + url.PathEscape(id)
	if enc := q.Encode(); enc != "" {
		apiPath += "?" + enc
	}
	return c.DoJSON(ctx, http.MethodDelete, apiPath, nil)
}
func (c *Client) MemoryStatus(ctx context.Context, botID string) ([]byte, error) {
	if err := c.Check(CapMemoryRead, "memory status"); err != nil {
		return nil, err
	}
	q := url.Values{}
	if b := strings.TrimSpace(botID); b != "" {
		q.Set("botId", b)
	}
	zzIf(c.selfBotID != "", func() { q.Set("callerBotId", c.selfBotID) })
	apiPath := "/api/memory/status"
	if enc := q.Encode(); enc != "" {
		apiPath += "?" + enc
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
}
func (c *Client) MemoryDream(ctx context.Context, req MemoryDreamRequest) ([]byte, error) {
	if err := c.Check(CapMemoryMutate, "memory dream"); err != nil {
		return nil, err
	}
	payload := map[string]any{"force": req.Force}
	if b := strings.TrimSpace(req.BotID); b != "" {
		payload["botId"] = b
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/memory/dream", payload)
}
func (c *Client) MemoryReindex(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapMemoryMutate, "memory reindex"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/memory/reindex", map[string]any{})
}
func (c *Client) MemoryImportMagpie(ctx context.Context, req MemoryImportMagpieRequest) ([]byte, error) {
	if err := c.Check(CapMemoryMutate, "memory import-magpie"); err != nil {
		return nil, err
	}
	payload := map[string]any{"mode": strings.TrimSpace(req.Mode), "dryRun": req.DryRun}
	if b := strings.TrimSpace(req.BotID); b != "" {
		payload["botId"] = b
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/memory/import/magpie", payload)
}

type MemoryLocalEmbedInstallRequest struct {
	ModelID, MirrorURL string
	Activate           bool
}
type MemoryLocalEmbedUninstallRequest struct {
	ModelID       string
	RemoveRuntime bool
}

func (c *Client) MemoryLocalEmbedStatus(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapMemoryRead, "memory embed status"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/memory/local-embed", nil)
}
func (c *Client) MemoryLocalEmbedInstall(ctx context.Context, req MemoryLocalEmbedInstallRequest) ([]byte, error) {
	if err := c.Check(CapMemoryMutate, "memory embed install"); err != nil {
		return nil, err
	}
	payload := map[string]any{"activate": req.Activate}
	if m := strings.TrimSpace(req.ModelID); m != "" {
		payload["modelId"] = m
	}
	if u := strings.TrimSpace(req.MirrorURL); u != "" {
		payload["mirrorUrl"] = u
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/memory/local-embed/install", payload)
}
func (c *Client) MemoryLocalEmbedCancel(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapMemoryMutate, "memory embed cancel"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/memory/local-embed/cancel", map[string]any{})
}
func (c *Client) MemoryLocalEmbedUninstall(ctx context.Context, req MemoryLocalEmbedUninstallRequest) ([]byte, error) {
	if err := c.Check(CapMemoryMutate, "memory embed uninstall"); err != nil {
		return nil, err
	}
	payload := map[string]any{"removeRuntime": req.RemoveRuntime}
	if m := strings.TrimSpace(req.ModelID); m != "" {
		payload["modelId"] = m
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/memory/local-embed/uninstall", payload)
}
func (c *Client) MemoryLocalEmbedStop(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapMemoryMutate, "memory embed stop"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/memory/local-embed/stop", map[string]any{})
}

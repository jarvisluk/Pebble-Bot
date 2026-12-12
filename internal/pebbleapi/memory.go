package pebbleapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type MemorySearchRequest struct {
	Query           string
	Scope           string
	BotID           string
	ProjectID       string
	Kind            string
	Tags            []string
	Status          string
	IncludeSessions bool
	IncludeDaily    bool
	Compact         bool
	Limit           int
}

type MemoryReadRequest struct {
	ID        string
	Path      string
	Scope     string
	BotID     string
	ProjectID string
	StartLine int
	EndLine   int
}

type MemorySaveRequest struct {
	ID           string
	Scope        string
	BotID        string
	ProjectID    string
	Kind         string
	Title        string
	Text         string
	Why          string
	Tags         []string
	Pin          *bool
	Status       string
	ValidFrom    string
	ValidUntil   string
	Supersedes   string
	Daily        bool
	Date         string
	SourceAuthor string
}

type MemoryForgetRequest struct {
	ID         string
	Reason     string
	HardDelete bool
	Dismiss    bool
}

type MemoryDreamRequest struct {
	BotID string
	Force bool
}

type MemoryImportMagpieRequest struct {
	Mode   string
	BotID  string
	DryRun bool
}

func (c *Client) SearchMemory(ctx context.Context, req MemorySearchRequest) ([]byte, error) {
	if err := c.Check(CapMemoryRead, "recall_memory"); err != nil {
		return nil, err
	}
	scope := strings.TrimSpace(req.Scope)
	botID := strings.TrimSpace(req.BotID)
	projectID := strings.TrimSpace(req.ProjectID)
	if scope == "" && botID == "" && projectID != "" {
		scope = "project"
	}
	if scope == "" && botID == "" && projectID == "" {
		scope = "all"
		if c.projectID != "" {
			projectID = c.projectID
		}
	}
	if scope == "bot" && botID == "" {
		botID = c.selfBotID
	}
	if scope == "project" && projectID == "" {
		projectID = c.projectID
	}
	q := url.Values{}
	if scope != "" {
		q.Set("scope", scope)
	}
	if botID != "" {
		q.Set("botId", botID)
	}
	if projectID != "" {
		q.Set("projectId", projectID)
	}
	if c.selfBotID != "" {
		q.Set("callerBotId", c.selfBotID)
	}
	if strings.TrimSpace(req.Query) != "" {
		q.Set("query", strings.TrimSpace(req.Query))
	}
	if strings.TrimSpace(req.Kind) != "" {
		q.Set("kind", strings.TrimSpace(req.Kind))
	}
	if len(req.Tags) > 0 {
		q.Set("tags", strings.Join(req.Tags, ","))
	}
	if strings.TrimSpace(req.Status) != "" {
		q.Set("status", strings.TrimSpace(req.Status))
	}
	if req.IncludeSessions {
		q.Set("includeSessions", "1")
	}
	if req.IncludeDaily {
		q.Set("includeDaily", "1")
	}
	if req.Compact {
		q.Set("compact", "1")
	}
	if req.Limit > 0 {
		q.Set("limit", strconv.Itoa(req.Limit))
	}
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
	id := strings.TrimSpace(req.ID)
	rawPath := strings.TrimSpace(req.Path)
	if id == "" && rawPath == "" {
		return nil, errors.New("id or path is required")
	}
	seg := id
	if seg == "" {
		seg = "_"
	}
	q := url.Values{}
	if rawPath != "" {
		q.Set("path", rawPath)
	}
	scope := strings.TrimSpace(req.Scope)
	projectID := strings.TrimSpace(req.ProjectID)
	if scope == "" && projectID != "" {
		scope = "project"
	}
	if strings.EqualFold(scope, "project") && projectID == "" {
		projectID = c.projectID
	}
	if scope != "" {
		q.Set("scope", scope)
	}
	botID := strings.TrimSpace(req.BotID)
	if botID == "" && id == "" && projectID == "" && !strings.EqualFold(scope, "project") && !strings.EqualFold(scope, "global") && c.selfBotID != "" {
		botID = c.selfBotID
	}
	if botID != "" {
		q.Set("botId", botID)
	}
	if projectID != "" {
		q.Set("projectId", projectID)
	}
	if c.selfBotID != "" {
		q.Set("callerBotId", c.selfBotID)
	}
	if req.StartLine > 0 {
		q.Set("startLine", strconv.Itoa(req.StartLine))
	}
	if req.EndLine > 0 {
		q.Set("endLine", strconv.Itoa(req.EndLine))
	}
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
	scope := strings.TrimSpace(req.Scope)
	targetBot := strings.TrimSpace(req.BotID)
	projectID := strings.TrimSpace(req.ProjectID)
	if scope == "" {
		switch {
		case projectID != "":
			scope = "project"
		case targetBot == "" && c.projectID != "":
			scope = "project"
			projectID = c.projectID
		case targetBot != "" || c.selfBotID != "":
			scope = "bot"
		default:
			scope = "global"
		}
	}
	if strings.EqualFold(scope, "project") && projectID == "" {
		projectID = c.projectID
	}
	if strings.EqualFold(scope, "bot") && targetBot == "" {
		targetBot = c.selfBotID
	}
	author := strings.TrimSpace(req.SourceAuthor)
	if author == "" {
		author = "agent"
	}

	payload := map[string]any{
		"scope":        scope,
		"text":         req.Text,
		"sourceAuthor": author,
	}
	if c.selfBotID != "" {
		payload["callerBotId"] = c.selfBotID
	}
	if targetBot != "" && strings.EqualFold(scope, "bot") {
		payload["botId"] = targetBot
	}
	if projectID != "" && strings.EqualFold(scope, "project") {
		payload["projectId"] = projectID
	}
	if strings.TrimSpace(req.ID) != "" {
		payload["id"] = strings.TrimSpace(req.ID)
	}
	if strings.TrimSpace(req.Kind) != "" {
		payload["kind"] = strings.TrimSpace(req.Kind)
	}
	if strings.TrimSpace(req.Title) != "" {
		payload["title"] = strings.TrimSpace(req.Title)
	}
	if strings.TrimSpace(req.Why) != "" {
		payload["why"] = strings.TrimSpace(req.Why)
	}
	if len(req.Tags) > 0 {
		payload["tags"] = req.Tags
	}
	if req.Pin != nil {
		payload["pin"] = *req.Pin
	}
	if strings.TrimSpace(req.Status) != "" {
		payload["status"] = strings.TrimSpace(req.Status)
	}
	if strings.TrimSpace(req.ValidFrom) != "" {
		payload["validFrom"] = strings.TrimSpace(req.ValidFrom)
	}
	if strings.TrimSpace(req.ValidUntil) != "" {
		payload["validUntil"] = strings.TrimSpace(req.ValidUntil)
	}
	if strings.TrimSpace(req.Supersedes) != "" {
		payload["supersedes"] = strings.TrimSpace(req.Supersedes)
	}
	if req.Daily {
		payload["daily"] = true
	}
	if strings.TrimSpace(req.Date) != "" {
		payload["date"] = strings.TrimSpace(req.Date)
	}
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
	if c.selfBotID != "" {
		q.Set("callerBotId", c.selfBotID)
	}
	if strings.TrimSpace(req.Reason) != "" {
		q.Set("reason", strings.TrimSpace(req.Reason))
	}
	if req.HardDelete {
		q.Set("hard", "1")
	}
	if req.Dismiss {
		q.Set("dismiss", "1")
	}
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
	if c.selfBotID != "" {
		q.Set("callerBotId", c.selfBotID)
	}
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
	payload := map[string]any{
		"force": req.Force,
	}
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
	payload := map[string]any{
		"mode":   strings.TrimSpace(req.Mode),
		"dryRun": req.DryRun,
	}
	if b := strings.TrimSpace(req.BotID); b != "" {
		payload["botId"] = b
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/memory/import/magpie", payload)
}

type MemoryLocalEmbedInstallRequest struct {
	ModelID   string
	MirrorURL string
	Activate  bool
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
	payload := map[string]any{
		"activate": req.Activate,
	}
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
	payload := map[string]any{
		"removeRuntime": req.RemoveRuntime,
	}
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

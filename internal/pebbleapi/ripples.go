package pebbleapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type RippleCreateRequest struct {
	BotID           string
	Title           string
	Goal            string
	Workdir         string
	DeviceID        string
	ProjectID       string
	WorkspaceID     string
	TargetBranch    string
	LandToMain      bool
	SetupCmd        string
	MaxTurns        int
	StallTimeoutSec int
	OpenStage       *bool
}

type RippleListRequest struct {
	BotID  string
	Status string
	Limit  int
	All    bool
}

type RippleAddMembersRequest struct {
	RippleID       string
	Alias          string
	Role           string
	Brief          string
	Count          int
	Tasks          []string
	Harness        string
	Model          string
	Isolation      string
	IncludeDirty   *bool
	Workdir        string
	SetupCmd       string
	DeviceID       string
	WorkspaceID    string
	ProjectID      string `json:"projectId,omitempty"`
	FromRef        string `json:"fromRef,omitempty"`
	Branch         string `json:"branch,omitempty"`
	PermissionMode string
	ForkFrom       string
	TimeoutSec     int
}

type RipplePostRequest struct {
	RippleID    string
	AuthorKind  string
	AuthorID    string
	AuthorAlias string
	Kind        string
	Body        string
	Mentions    []string
}

type RippleReadRequest struct {
	RippleID string
	AfterSeq int64
	Limit    int
	Member   string
}

type RippleModelSwitchRequest struct {
	RippleID string
	Alias    string
	Harness  string
	Model    string
	Reason   string
	Resume   *bool
}

type RippleUpdateRequest struct {
	RippleID              string
	Title                 *string
	Goal                  *string
	Status                *string
	Summary               string
	CleanupWorktrees      bool
	ForceCleanupWorktrees bool
}

func (c *Client) ResolveRippleID(explicit string) string {
	if id := strings.TrimSpace(explicit); id != "" {
		return id
	}
	return c.rippleID
}

func (c *Client) CreateRipple(ctx context.Context, req RippleCreateRequest) ([]byte, error) {
	if err := c.Check(CapRippleMutate, "ripple start"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(req.BotID)
	if target == "" {
		return nil, errors.New("botId is required")
	}
	payload := map[string]any{}
	if strings.TrimSpace(req.Title) != "" {
		payload["title"] = strings.TrimSpace(req.Title)
	}
	if strings.TrimSpace(req.Goal) != "" {
		payload["goal"] = strings.TrimSpace(req.Goal)
	}
	if strings.TrimSpace(req.Workdir) != "" {
		payload["workdir"] = strings.TrimSpace(req.Workdir)
	}
	if strings.TrimSpace(req.DeviceID) != "" {
		payload["deviceId"] = strings.TrimSpace(req.DeviceID)
	}
	if strings.TrimSpace(req.ProjectID) != "" {
		payload["projectId"] = strings.TrimSpace(req.ProjectID)
	}
	if strings.TrimSpace(req.WorkspaceID) != "" {
		payload["workspaceId"] = strings.TrimSpace(req.WorkspaceID)
	}
	if strings.TrimSpace(req.TargetBranch) != "" {
		payload["targetBranch"] = strings.TrimSpace(req.TargetBranch)
	}
	if req.LandToMain {
		payload["landToMain"] = true
	}
	if strings.TrimSpace(req.SetupCmd) != "" {
		payload["setupCmd"] = strings.TrimSpace(req.SetupCmd)
	}
	if req.MaxTurns > 0 {
		payload["maxTurns"] = req.MaxTurns
	}
	if req.StallTimeoutSec > 0 {
		payload["stallTimeoutSec"] = req.StallTimeoutSec
	}
	if req.OpenStage != nil {
		payload["openStage"] = *req.OpenStage
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/ripples", payload)
}

func (c *Client) ListRipples(ctx context.Context, req RippleListRequest) ([]byte, error) {
	if err := c.Check(CapRippleRead, "ripple list"); err != nil {
		return nil, err
	}
	q := url.Values{}
	if strings.TrimSpace(req.Status) != "" {
		q.Set("status", strings.TrimSpace(req.Status))
	}
	if req.Limit > 0 {
		q.Set("limit", strconv.Itoa(req.Limit))
	}
	if req.All {
		if explicitBot := strings.TrimSpace(req.BotID); explicitBot != "" {
			q.Set("botId", explicitBot)
		}
		apiPath := "/api/ripples"
		if enc := q.Encode(); enc != "" {
			apiPath += "?" + enc
		}
		return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
	}
	target := c.ResolveBotID(req.BotID)
	if target == "" {
		return nil, errors.New("botId is required")
	}
	apiPath := "/api/bots/" + url.PathEscape(target) + "/ripples"
	if enc := q.Encode(); enc != "" {
		apiPath += "?" + enc
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
}

func (c *Client) GetRipple(ctx context.Context, rippleID string) ([]byte, error) {
	if err := c.Check(CapRippleRead, "ripple status"); err != nil {
		return nil, err
	}
	rid := c.ResolveRippleID(rippleID)
	if rid == "" {
		return nil, errors.New("rippleId is required")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/ripples/"+url.PathEscape(rid), nil)
}

func (c *Client) UpdateRipple(ctx context.Context, req RippleUpdateRequest) ([]byte, error) {
	if err := c.Check(CapRippleMutate, "ripple update"); err != nil {
		return nil, err
	}
	rid := c.ResolveRippleID(req.RippleID)
	if rid == "" {
		return nil, errors.New("rippleId is required")
	}
	payload := map[string]any{}
	if req.Title != nil {
		payload["title"] = *req.Title
	}
	if req.Goal != nil {
		payload["goal"] = *req.Goal
	}
	if req.Status != nil {
		payload["status"] = *req.Status
	}
	if strings.TrimSpace(req.Summary) != "" {
		payload["summary"] = strings.TrimSpace(req.Summary)
	}
	if req.CleanupWorktrees {
		payload["cleanupWorktrees"] = true
	}
	if req.ForceCleanupWorktrees {
		payload["forceCleanupWorktrees"] = true
	}
	return c.DoJSON(ctx, http.MethodPatch, "/api/ripples/"+url.PathEscape(rid), payload)
}

func (c *Client) AddRippleMembers(ctx context.Context, req RippleAddMembersRequest) ([]byte, error) {
	if err := c.Check(CapRippleMutate, "ripple add"); err != nil {
		return nil, err
	}
	rid := c.ResolveRippleID(req.RippleID)
	if rid == "" {
		return nil, errors.New("rippleId is required")
	}
	payload := map[string]any{
		"alias": strings.TrimSpace(req.Alias),
		"brief": req.Brief,
	}
	if strings.TrimSpace(req.Role) != "" {
		payload["role"] = strings.TrimSpace(req.Role)
	}
	if req.Count > 1 {
		payload["count"] = req.Count
	}
	if len(req.Tasks) > 0 {
		payload["tasks"] = req.Tasks
	}
	if strings.TrimSpace(req.Harness) != "" {
		payload["harness"] = strings.TrimSpace(req.Harness)
	}
	if strings.TrimSpace(req.Model) != "" {
		payload["model"] = strings.TrimSpace(req.Model)
	}
	if strings.TrimSpace(req.Isolation) != "" {
		payload["isolation"] = strings.TrimSpace(req.Isolation)
	}
	if req.IncludeDirty != nil {
		payload["includeDirty"] = *req.IncludeDirty
	}
	if strings.TrimSpace(req.Workdir) != "" {
		payload["workdir"] = strings.TrimSpace(req.Workdir)
	}
	if strings.TrimSpace(req.SetupCmd) != "" {
		payload["setupCmd"] = strings.TrimSpace(req.SetupCmd)
	}
	if strings.TrimSpace(req.DeviceID) != "" {
		payload["deviceId"] = strings.TrimSpace(req.DeviceID)
	}
	if strings.TrimSpace(req.WorkspaceID) != "" {
		payload["workspaceId"] = strings.TrimSpace(req.WorkspaceID)
	}
	if strings.TrimSpace(req.ProjectID) != "" {
		payload["projectId"] = strings.TrimSpace(req.ProjectID)
	}
	if strings.TrimSpace(req.FromRef) != "" {
		payload["fromRef"] = strings.TrimSpace(req.FromRef)
	}
	if strings.TrimSpace(req.Branch) != "" {
		payload["branch"] = strings.TrimSpace(req.Branch)
	}
	if strings.TrimSpace(req.PermissionMode) != "" {
		payload["permissionMode"] = strings.TrimSpace(req.PermissionMode)
	}
	if strings.TrimSpace(req.ForkFrom) != "" {
		payload["forkFrom"] = strings.TrimSpace(req.ForkFrom)
	}
	if req.TimeoutSec > 0 {
		payload["timeoutSec"] = req.TimeoutSec
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/ripples/"+url.PathEscape(rid)+"/members", payload)
}

func (c *Client) PostRippleBoard(ctx context.Context, req RipplePostRequest) ([]byte, error) {
	if err := c.Check(CapRippleMutate, "ripple post"); err != nil {
		return nil, err
	}
	rid := c.ResolveRippleID(req.RippleID)
	if rid == "" {
		return nil, errors.New("rippleId is required")
	}
	if strings.TrimSpace(req.Body) == "" {
		return nil, errors.New("body is required")
	}
	authorKind := strings.TrimSpace(req.AuthorKind)
	authorID := strings.TrimSpace(req.AuthorID)
	authorAlias := strings.TrimSpace(req.AuthorAlias)
	if authorID == "" && c.taskID != "" && c.rippleID == rid {
		authorID = c.taskID
		if authorKind == "" {
			authorKind = "worker"
		}
		if authorAlias == "" {
			authorAlias = c.rippleAlias
		}
	}
	if authorKind == "" && authorID == "" && authorAlias == "" {
		authorKind = "coordinator"
		authorID = "coordinator"
		authorAlias = "coordinator"
	}
	payload := map[string]any{
		"body": req.Body,
	}
	if authorKind != "" {
		payload["authorKind"] = authorKind
	}
	if authorID != "" {
		payload["authorId"] = authorID
	}
	if authorAlias != "" {
		payload["authorAlias"] = authorAlias
	}
	if strings.TrimSpace(req.Kind) != "" {
		payload["kind"] = strings.TrimSpace(req.Kind)
	}
	if len(req.Mentions) > 0 {
		payload["mentions"] = req.Mentions
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/ripples/"+url.PathEscape(rid)+"/posts", payload)
}

func (c *Client) ReadRipple(ctx context.Context, req RippleReadRequest) ([]byte, error) {
	if err := c.Check(CapRippleRead, "ripple read"); err != nil {
		return nil, err
	}
	rid := c.ResolveRippleID(req.RippleID)
	if rid == "" {
		return nil, errors.New("rippleId is required")
	}
	rippleBody, err := c.DoJSON(ctx, http.MethodGet, "/api/ripples/"+url.PathEscape(rid), nil)
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	if req.AfterSeq > 0 {
		q.Set("afterSeq", strconv.FormatInt(req.AfterSeq, 10))
	}
	if req.Limit > 0 {
		q.Set("limit", strconv.Itoa(req.Limit))
	}
	if strings.TrimSpace(req.Member) != "" {
		q.Set("member", strings.TrimSpace(req.Member))
	}
	postsPath := "/api/ripples/" + url.PathEscape(rid) + "/posts"
	if enc := q.Encode(); enc != "" {
		postsPath += "?" + enc
	}
	postsBody, err := c.DoJSON(ctx, http.MethodGet, postsPath, nil)
	if err != nil {
		return nil, err
	}
	var rippleObj any
	var postsDoc struct {
		Posts []any `json:"posts"`
	}
	_ = json.Unmarshal(rippleBody, &rippleObj)
	_ = json.Unmarshal(postsBody, &postsDoc)
	return json.Marshal(map[string]any{
		"ripple": rippleObj,
		"posts":  postsDoc.Posts,
	})
}

func (c *Client) SwitchRippleMemberModel(ctx context.Context, req RippleModelSwitchRequest) ([]byte, error) {
	if err := c.Check(CapRippleMutate, "ripple model"); err != nil {
		return nil, err
	}
	rid := c.ResolveRippleID(req.RippleID)
	if rid == "" {
		return nil, errors.New("rippleId is required")
	}
	alias := strings.TrimSpace(strings.TrimPrefix(req.Alias, "@"))
	if alias == "" {
		return nil, errors.New("alias is required")
	}
	payload := map[string]any{}
	if strings.TrimSpace(req.Harness) != "" {
		payload["harness"] = strings.TrimSpace(req.Harness)
	}
	if strings.TrimSpace(req.Model) != "" {
		payload["model"] = strings.TrimSpace(req.Model)
	}
	if strings.TrimSpace(req.Reason) != "" {
		payload["reason"] = strings.TrimSpace(req.Reason)
	}
	if req.Resume != nil {
		payload["resume"] = *req.Resume
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/ripples/"+url.PathEscape(rid)+"/members/"+url.PathEscape(alias)+"/model", payload)
}

func (c *Client) LandRippleMember(ctx context.Context, rippleID, alias string, removeWorktree bool) ([]byte, error) {
	if err := c.Check(CapRippleMutate, "ripple land"); err != nil {
		return nil, err
	}
	rid := c.ResolveRippleID(rippleID)
	if rid == "" {
		return nil, errors.New("rippleId is required")
	}
	al := strings.TrimSpace(strings.TrimPrefix(alias, "@"))
	if al == "" {
		return nil, errors.New("alias is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/ripples/"+url.PathEscape(rid)+"/members/"+url.PathEscape(al)+"/land", map[string]any{
		"removeWorktree": removeWorktree,
	})
}

func (c *Client) RetireRippleMember(ctx context.Context, rippleID, alias string, force bool) ([]byte, error) {
	if err := c.Check(CapRippleMutate, "ripple retire"); err != nil {
		return nil, err
	}
	rid := c.ResolveRippleID(rippleID)
	if rid == "" {
		return nil, errors.New("rippleId is required")
	}
	al := strings.TrimSpace(strings.TrimPrefix(alias, "@"))
	if al == "" {
		return nil, errors.New("alias is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/ripples/"+url.PathEscape(rid)+"/members/"+url.PathEscape(al)+"/retire", map[string]any{
		"force": force,
	})
}

func (c *Client) RippleMemberDiff(ctx context.Context, rippleID, alias string) ([]byte, error) {
	if err := c.Check(CapRippleRead, "ripple diff"); err != nil {
		return nil, err
	}
	rid := c.ResolveRippleID(rippleID)
	if rid == "" {
		return nil, errors.New("rippleId is required")
	}
	al := strings.TrimSpace(strings.TrimPrefix(alias, "@"))
	if al == "" {
		return nil, errors.New("alias is required")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/ripples/"+url.PathEscape(rid)+"/members/"+url.PathEscape(al)+"/diff", nil)
}

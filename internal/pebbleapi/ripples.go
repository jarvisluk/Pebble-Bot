package pebbleapi

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

type RippleCreateRequest struct {
	BotID, Title, Goal, Workdir, DeviceID, ProjectID, WorkspaceID, TargetBranch string
	LandToMain                                                                  bool
	SetupCmd                                                                    string
	MaxTurns, StallTimeoutSec                                                   int
	OpenStage                                                                   *bool
	Members                                                                     []RippleAddMembersRequest
}
type RippleListRequest struct {
	BotID, Status string
	Limit         int
	All           bool
}
type RippleAddMembersRequest struct {
	RippleID       string   `json:"rippleId,omitempty"`
	Alias          string   `json:"alias"`
	Role           string   `json:"role,omitempty"`
	Brief          string   `json:"brief,omitempty"`
	Count          int      `json:"count,omitempty"`
	Tasks          []string `json:"tasks,omitempty"`
	DependsOn      []string `json:"dependsOn,omitempty"`
	Harness        string   `json:"harness,omitempty"`
	Model          string   `json:"model,omitempty"`
	Isolation      string   `json:"isolation,omitempty"`
	IncludeDirty   *bool    `json:"includeDirty,omitempty"`
	Workdir        string   `json:"workdir,omitempty"`
	SetupCmd       string   `json:"setupCmd,omitempty"`
	DeviceID       string   `json:"deviceId,omitempty"`
	WorkspaceID    string   `json:"workspaceId,omitempty"`
	ProjectID      string   `json:"projectId,omitempty"`
	FromRef        string   `json:"fromRef,omitempty"`
	Branch         string   `json:"branch,omitempty"`
	TargetBranch   string   `json:"targetBranch,omitempty"`
	LandToMain     *bool    `json:"landToMain,omitempty"`
	PermissionMode string   `json:"permissionMode,omitempty"`
	ForkFrom       string   `json:"forkFrom,omitempty"`
	TimeoutSec     int      `json:"timeoutSec,omitempty"`
}
type RipplePostRequest struct {
	RippleID, AuthorKind, AuthorID, AuthorAlias, Kind, Body string
	Mentions                                                []string
}
type RippleReadRequest struct {
	RippleID string
	AfterSeq int64
	Limit    int
	Member   string
}
type RippleModelSwitchRequest struct {
	RippleID, Alias, Harness, Model, Reason string
	Resume                                  *bool
}
type RippleUpdateRequest struct {
	RippleID                                string
	Title, Goal, Status                     *string
	Summary                                 string
	CleanupWorktrees, ForceCleanupWorktrees bool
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
	zzIf(strings.TrimSpace(req.Title) != "", func() { payload["title"] = strings.TrimSpace(req.Title) })
	zzIf(strings.TrimSpace(req.Goal) != "", func() { payload["goal"] = strings.TrimSpace(req.Goal) })
	zzIf(strings.TrimSpace(req.Workdir) != "", func() { payload["workdir"] = strings.TrimSpace(req.Workdir) })
	zzIf(strings.TrimSpace(req.DeviceID) != "", func() { payload["deviceId"] = strings.TrimSpace(req.DeviceID) })
	zzIf(strings.TrimSpace(req.ProjectID) != "", func() { payload["projectId"] = strings.TrimSpace(req.ProjectID) })
	zzIf(strings.TrimSpace(req.WorkspaceID) != "", func() { payload["workspaceId"] = strings.TrimSpace(req.WorkspaceID) })
	zzIf(strings.TrimSpace(req.TargetBranch) != "", func() { payload["targetBranch"] = strings.TrimSpace(req.TargetBranch) })
	zzIf(req.LandToMain, func() { payload["landToMain"] = true })
	zzIf(strings.TrimSpace(req.SetupCmd) != "", func() { payload["setupCmd"] = strings.TrimSpace(req.SetupCmd) })
	zzIf(req.MaxTurns > 0, func() { payload["maxTurns"] = req.MaxTurns })
	zzIf(req.StallTimeoutSec > 0, func() { payload["stallTimeoutSec"] = req.StallTimeoutSec })
	zzIf(req.OpenStage != nil, func() { payload["openStage"] = *req.OpenStage })
	if len(req.Members) > 0 {
		members := make([]map[string]any, 0, len(req.Members))
		for _, m := range req.Members {
			members = append(members, rippleAddMemberPayload(m))
		}
		payload["members"] = members
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/ripples", payload)
}

func rippleAddMemberPayload(req RippleAddMembersRequest) map[string]any {
	payload := map[string]any{"alias": strings.TrimSpace(req.Alias), "brief": req.Brief}
	zzIf(strings.TrimSpace(req.Role) != "", func() { payload["role"] = strings.TrimSpace(req.Role) })
	zzIf(req.Count > 1, func() { payload["count"] = req.Count })
	zzIf(len(req.Tasks) > 0, func() { payload["tasks"] = req.Tasks })
	zzIf(len(req.DependsOn) > 0, func() { payload["dependsOn"] = req.DependsOn })
	zzIf(strings.TrimSpace(req.Harness) != "", func() { payload["harness"] = strings.TrimSpace(req.Harness) })
	zzIf(strings.TrimSpace(req.Model) != "", func() { payload["model"] = strings.TrimSpace(req.Model) })
	zzIf(strings.TrimSpace(req.Isolation) != "", func() { payload["isolation"] = strings.TrimSpace(req.Isolation) })
	zzIf(req.IncludeDirty != nil, func() { payload["includeDirty"] = *req.IncludeDirty })
	zzIf(strings.TrimSpace(req.Workdir) != "", func() { payload["workdir"] = strings.TrimSpace(req.Workdir) })
	zzIf(strings.TrimSpace(req.SetupCmd) != "", func() { payload["setupCmd"] = strings.TrimSpace(req.SetupCmd) })
	zzIf(strings.TrimSpace(req.DeviceID) != "", func() { payload["deviceId"] = strings.TrimSpace(req.DeviceID) })
	zzIf(strings.TrimSpace(req.WorkspaceID) != "", func() { payload["workspaceId"] = strings.TrimSpace(req.WorkspaceID) })
	zzIf(strings.TrimSpace(req.ProjectID) != "", func() { payload["projectId"] = strings.TrimSpace(req.ProjectID) })
	zzIf(strings.TrimSpace(req.FromRef) != "", func() { payload["fromRef"] = strings.TrimSpace(req.FromRef) })
	zzIf(strings.TrimSpace(req.Branch) != "", func() { payload["branch"] = strings.TrimSpace(req.Branch) })
	zzIf(strings.TrimSpace(req.TargetBranch) != "", func() { payload["targetBranch"] = strings.TrimSpace(req.TargetBranch) })
	zzIf(req.LandToMain != nil, func() { payload["landToMain"] = *req.LandToMain })
	zzIf(strings.TrimSpace(req.PermissionMode) != "", func() { payload["permissionMode"] = strings.TrimSpace(req.PermissionMode) })
	zzIf(strings.TrimSpace(req.ForkFrom) != "", func() { payload["forkFrom"] = strings.TrimSpace(req.ForkFrom) })
	zzIf(req.TimeoutSec > 0, func() { payload["timeoutSec"] = req.TimeoutSec })
	return payload
}
func (c *Client) ListRipples(ctx context.Context, req RippleListRequest) ([]byte, error) {
	if err := c.Check(CapRippleRead, "ripple list"); err != nil {
		return nil, err
	}
	status := strings.TrimSpace(req.Status)
	if req.All {
		qb := newQueryPathBuilder("/api/ripples")
		qb.Add("botId", strings.TrimSpace(req.BotID))
		qb.AddInt("limit", req.Limit)
		qb.Add("status", status)
		return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
	}
	target := c.ResolveBotID(req.BotID)
	if target == "" {
		return nil, errors.New("botId is required")
	}
	qb := newQueryPathBuilder("/api/bots/" + url.PathEscape(target) + "/ripples")
	qb.AddInt("limit", req.Limit)
	qb.Add("status", status)
	return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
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
	zzIf(req.Title != nil, func() { payload["title"] = *req.Title })
	zzIf(req.Goal != nil, func() { payload["goal"] = *req.Goal })
	zzIf(req.Status != nil, func() { payload["status"] = *req.Status })
	zzIf(strings.TrimSpace(req.Summary) != "", func() { payload["summary"] = strings.TrimSpace(req.Summary) })
	zzIf(req.CleanupWorktrees, func() { payload["cleanupWorktrees"] = true })
	zzIf(req.ForceCleanupWorktrees, func() { payload["forceCleanupWorktrees"] = true })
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
	return c.DoJSON(ctx, http.MethodPost, "/api/ripples/"+url.PathEscape(rid)+"/members", rippleAddMemberPayload(req))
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
	authorKind, authorID, authorAlias := strings.TrimSpace(req.AuthorKind), strings.TrimSpace(req.AuthorID), strings.TrimSpace(req.AuthorAlias)
	if authorID == "" && c.taskID != "" && c.rippleID == rid {
		authorID, authorKind, authorAlias = c.taskID, cmp.Or(authorKind, "worker"), cmp.Or(authorAlias, c.rippleAlias)
	}
	zzIf(authorKind == "" && authorID == "" && authorAlias == "", func() { authorKind, authorID, authorAlias = "coordinator", "coordinator", "coordinator" })
	payload := map[string]any{"body": req.Body}
	zzIf(authorKind != "", func() { payload["authorKind"] = authorKind })
	zzIf(authorID != "", func() { payload["authorId"] = authorID })
	zzIf(authorAlias != "", func() { payload["authorAlias"] = authorAlias })
	zzIf(strings.TrimSpace(req.Kind) != "", func() { payload["kind"] = strings.TrimSpace(req.Kind) })
	zzIf(len(req.Mentions) > 0, func() { payload["mentions"] = req.Mentions })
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
	escRid := url.PathEscape(rid)
	qb := newQueryPathBuilder("/api/ripples/" + escRid + "/posts")
	qb.AddInt64("afterSeq", req.AfterSeq)
	qb.AddInt("limit", req.Limit)
	qb.Add("member", strings.TrimSpace(req.Member))
	postsPath := qb.String()

	var (
		postsBody []byte
		postsErr  error
		wg        sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		postsBody, postsErr = c.DoJSON(ctx, http.MethodGet, postsPath, nil)
	}()
	rippleBody, rippleErr := c.DoJSON(ctx, http.MethodGet, "/api/ripples/"+escRid, nil)
	wg.Wait()
	if rippleErr != nil {
		return nil, rippleErr
	}
	if postsErr != nil {
		return nil, postsErr
	}
	rippleRaw := []byte("null")
	if trimmed := bytes.TrimSpace(rippleBody); len(trimmed) > 0 && json.Valid(trimmed) {
		rippleRaw = trimmed
	}
	var postsDoc struct {
		Posts json.RawMessage `json:"posts"`
	}
	_ = json.Unmarshal(postsBody, &postsDoc)
	postsRaw := bytes.TrimSpace(postsDoc.Posts)
	if len(postsRaw) == 0 {
		postsRaw = []byte("null")
	}
	out := make([]byte, 0, len(rippleRaw)+len(postsRaw)+24)
	out = append(out, `{"ripple":`...)
	out = append(out, rippleRaw...)
	out = append(out, `,"posts":`...)
	out = append(out, postsRaw...)
	out = append(out, '}')
	return out, nil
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
	zzIf(strings.TrimSpace(req.Harness) != "", func() { payload["harness"] = strings.TrimSpace(req.Harness) })
	zzIf(strings.TrimSpace(req.Model) != "", func() { payload["model"] = strings.TrimSpace(req.Model) })
	zzIf(strings.TrimSpace(req.Reason) != "", func() { payload["reason"] = strings.TrimSpace(req.Reason) })
	zzIf(req.Resume != nil, func() { payload["resume"] = *req.Resume })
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
	return c.DoJSON(ctx, http.MethodPost, "/api/ripples/"+url.PathEscape(rid)+"/members/"+url.PathEscape(al)+"/land", map[string]any{"removeWorktree": removeWorktree})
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
	return c.DoJSON(ctx, http.MethodPost, "/api/ripples/"+url.PathEscape(rid)+"/members/"+url.PathEscape(al)+"/retire", map[string]any{"force": force})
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

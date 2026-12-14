package pebbleapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"bot-hub/internal/project"
)

type ProjectInitialMount struct {
	NodeID      string `json:"nodeId,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Path        string `json:"path,omitempty"`
}

type ProjectAddRequest struct {
	ID            string                  `json:"id"`
	Name          string                  `json:"name,omitempty"`
	Description   string                  `json:"description,omitempty"`
	DefaultBranch string                  `json:"defaultBranch,omitempty"`
	Relay         *project.RelayConfig    `json:"relay,omitempty"`
	Upstream      *project.UpstreamConfig `json:"upstream,omitempty"`
	Sync          *project.SyncPolicy     `json:"sync,omitempty"`
	InitialMount  *ProjectInitialMount    `json:"initialMount,omitempty"`
}

type ProjectRelayPatch struct {
	Mode         *string `json:"mode,omitempty"`
	URL          *string `json:"url,omitempty"`
	RefNamespace *string `json:"refNamespace,omitempty"`
	CredEnvVar   *string `json:"credEnvVar,omitempty"`
}

func (p *ProjectRelayPatch) IsEmpty() bool {
	return p == nil || (p.Mode == nil && p.URL == nil && p.RefNamespace == nil && p.CredEnvVar == nil)
}

type ProjectUpstreamPatch struct {
	URL         *string `json:"url,omitempty"`
	MirrorFetch *bool   `json:"mirrorFetch,omitempty"`
	IntervalSec *int    `json:"intervalSec,omitempty"`
	CredEnvVar  *string `json:"credEnvVar,omitempty"`
}

func (p *ProjectUpstreamPatch) IsEmpty() bool {
	return p == nil || (p.URL == nil && p.MirrorFetch == nil && p.IntervalSec == nil && p.CredEnvVar == nil)
}

type ProjectSyncPatch struct {
	AutoPush        *bool   `json:"autoPush,omitempty"`
	AutoFetch       *bool   `json:"autoFetch,omitempty"`
	IntervalSec     *int    `json:"intervalSec,omitempty"`
	ShadowWIP       *bool   `json:"shadowWip,omitempty"`
	AutoFastForward *string `json:"autoFastForward,omitempty"`
}

func (p *ProjectSyncPatch) IsEmpty() bool {
	return p == nil || (p.AutoPush == nil && p.AutoFetch == nil && p.IntervalSec == nil && p.ShadowWIP == nil && p.AutoFastForward == nil)
}

type ProjectUpdateRequest struct {
	Name          *string               `json:"name,omitempty"`
	Description   *string               `json:"description,omitempty"`
	DefaultBranch *string               `json:"defaultBranch,omitempty"`
	Relay         *ProjectRelayPatch    `json:"relay,omitempty"`
	Upstream      *ProjectUpstreamPatch `json:"upstream,omitempty"`
	Sync          *ProjectSyncPatch     `json:"sync,omitempty"`
}

func (r ProjectUpdateRequest) IsEmpty() bool {
	return r.Name == nil &&
		r.Description == nil &&
		r.DefaultBranch == nil &&
		r.Relay.IsEmpty() &&
		r.Upstream.IsEmpty() &&
		r.Sync.IsEmpty()
}

type ProjectAttachRequest struct {
	NodeID          string `json:"nodeId,omitempty"`
	WorkspaceID     string `json:"workspaceId,omitempty"`
	Path            string `json:"path,omitempty"`
	SyncEnabled     *bool  `json:"syncEnabled,omitempty"`
	AutoFastForward string `json:"autoFastForward,omitempty"`
	ShadowWIP       *bool  `json:"shadowWip,omitempty"`
}

type ProjectCheckoutRequest struct {
	NodeID            string `json:"nodeId,omitempty"`
	TargetDir         string `json:"targetDir"`
	WorkspaceName     string `json:"workspaceName,omitempty"`
	FromRef           string `json:"fromRef,omitempty"`
	Branch            string `json:"branch,omitempty"`
	AllowUpstream     *bool  `json:"allowUpstream,omitempty"`
	RegisterWorkspace *bool  `json:"registerWorkspace,omitempty"`
}

type ProjectSyncRequest struct {
	NodeIDs         []string `json:"nodeIds,omitempty"`
	Direction       string   `json:"direction,omitempty"`
	FetchUpstream   *bool    `json:"fetchUpstream,omitempty"`
	AutoFastForward string   `json:"autoFastForward,omitempty"`
}

type ProjectLogRequest struct {
	Ref   string
	Limit int
}

type ProjectDiffRequest struct {
	From     string
	To       string
	MaxBytes int
}

type ProjectContextRequest struct {
	ProjectID   string
	NodeID      string
	WorkspaceID string
	Path        string
	Ref         string
	MaxChars    int
}

type ProjectMountView struct {
	NodeID        string `json:"nodeId"`
	NodeName      string `json:"nodeName,omitempty"`
	Online        bool   `json:"online"`
	WorkspaceID   string `json:"workspaceId,omitempty"`
	Path          string `json:"path,omitempty"`
	CurrentBranch string `json:"currentBranch,omitempty"`
	Dirty         bool   `json:"dirty,omitempty"`
	SyncEnabled   bool   `json:"syncEnabled"`
	LastSyncAt    string `json:"lastSyncAt,omitempty"`
	LastError     string `json:"lastError,omitempty"`
}

type ProjectView struct {
	Config project.ProjectConfig `json:"config"`
	Mounts []ProjectMountView    `json:"mounts"`
	Mirror *project.MirrorStatus `json:"mirror,omitempty"`
}

type ProjectListResponse struct {
	Projects []ProjectView `json:"projects"`
}

type ProjectCheckoutResponse struct {
	project.CheckoutResult
	WorkspaceID string `json:"workspaceId,omitempty"`
}

type ProjectNodeSyncResult struct {
	NodeID string               `json:"nodeId"`
	OK     bool                 `json:"ok"`
	Push   *project.PushResult  `json:"push,omitempty"`
	Fetch  *project.FetchResult `json:"fetch,omitempty"`
	Error  string               `json:"error,omitempty"`
}

type ProjectSyncResponse struct {
	ProjectID string                       `json:"projectId"`
	Upstream  *project.UpstreamFetchResult `json:"upstream,omitempty"`
	Nodes     []ProjectNodeSyncResult      `json:"nodes"`
}

type ProjectLogResponse struct {
	ProjectID string               `json:"projectId"`
	Ref       string               `json:"ref"`
	Commits   []project.CommitInfo `json:"commits"`
}

func (c *Client) ListProjects(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapProjectRead, "project list"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/projects", nil)
}

func (c *Client) GetProject(ctx context.Context, projectID string) ([]byte, error) {
	if err := c.Check(CapProjectRead, "project get"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		return nil, errors.New("project ID is required")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/projects/"+url.PathEscape(id), nil)
}

func (c *Client) AddProject(ctx context.Context, req ProjectAddRequest) ([]byte, error) {
	if err := c.Check(CapProjectRegister, "project add"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(req.ID)
	name := strings.TrimSpace(req.Name)
	hasMount := req.InitialMount != nil && (strings.TrimSpace(req.InitialMount.Path) != "" || strings.TrimSpace(req.InitialMount.WorkspaceID) != "")
	if id == "" && name == "" && !hasMount {
		return nil, errors.New("project ID, name, or initialMount is required")
	}
	payload := ProjectAddRequest{
		ID:            id,
		Name:          name,
		Description:   strings.TrimSpace(req.Description),
		DefaultBranch: strings.TrimSpace(req.DefaultBranch),
	}
	if req.Relay != nil {
		r := *req.Relay
		r.Mode = strings.TrimSpace(r.Mode)
		r.URL = strings.TrimSpace(r.URL)
		r.RefNamespace = strings.TrimSpace(r.RefNamespace)
		r.CredEnvVar = strings.TrimSpace(r.CredEnvVar)
		payload.Relay = &r
	}
	if req.Upstream != nil {
		u := *req.Upstream
		u.URL = strings.TrimSpace(u.URL)
		u.CredEnvVar = strings.TrimSpace(u.CredEnvVar)
		payload.Upstream = &u
	}
	if req.Sync != nil {
		s := *req.Sync
		s.AutoFastForward = strings.TrimSpace(s.AutoFastForward)
		payload.Sync = &s
	}
	if req.InitialMount != nil {
		m := ProjectInitialMount{
			NodeID:      strings.TrimSpace(req.InitialMount.NodeID),
			WorkspaceID: strings.TrimSpace(req.InitialMount.WorkspaceID),
			Path:        strings.TrimSpace(req.InitialMount.Path),
		}
		if m.NodeID != "" || m.WorkspaceID != "" || m.Path != "" {
			payload.InitialMount = &m
		}
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/projects", payload)
}

func (c *Client) UpdateProject(ctx context.Context, projectID string, req ProjectUpdateRequest) ([]byte, error) {
	if err := c.Check(CapProjectAdmin, "project update"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		return nil, errors.New("project ID is required")
	}
	if req.IsEmpty() {
		return nil, errors.New("at least one update field is required")
	}
	if req.Relay.IsEmpty() {
		req.Relay = nil
	}
	if req.Upstream.IsEmpty() {
		req.Upstream = nil
	}
	if req.Sync.IsEmpty() {
		req.Sync = nil
	}
	return c.DoJSON(ctx, http.MethodPatch, "/api/projects/"+url.PathEscape(id), req)
}

func (c *Client) RemoveProject(ctx context.Context, projectID string, deleteMirror bool) ([]byte, error) {
	if err := c.Check(CapProjectAdmin, "project remove"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		return nil, errors.New("project ID is required")
	}
	apiPath := "/api/projects/" + url.PathEscape(id)
	if deleteMirror {
		apiPath += "?deleteMirror=true"
	}
	return c.DoJSON(ctx, http.MethodDelete, apiPath, nil)
}

func (c *Client) AttachProject(ctx context.Context, projectID string, req ProjectAttachRequest) ([]byte, error) {
	if err := c.Check(CapProjectRegister, "project attach"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		return nil, errors.New("project ID is required")
	}
	payload := ProjectAttachRequest{
		NodeID:          strings.TrimSpace(req.NodeID),
		WorkspaceID:     strings.TrimSpace(req.WorkspaceID),
		Path:            strings.TrimSpace(req.Path),
		SyncEnabled:     req.SyncEnabled,
		AutoFastForward: strings.TrimSpace(req.AutoFastForward),
		ShadowWIP:       req.ShadowWIP,
	}
	if payload.WorkspaceID == "" && payload.Path == "" {
		return nil, errors.New("workspaceId or path is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/projects/"+url.PathEscape(id)+"/attach", payload)
}

func (c *Client) CheckoutProject(ctx context.Context, projectID string, req ProjectCheckoutRequest) ([]byte, error) {
	if err := c.Check(CapProjectAdmin, "project checkout"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		return nil, errors.New("project ID is required")
	}
	targetDir := strings.TrimSpace(req.TargetDir)
	if targetDir == "" {
		return nil, errors.New("targetDir is required")
	}
	payload := ProjectCheckoutRequest{
		NodeID:            strings.TrimSpace(req.NodeID),
		TargetDir:         targetDir,
		WorkspaceName:     strings.TrimSpace(req.WorkspaceName),
		FromRef:           strings.TrimSpace(req.FromRef),
		Branch:            strings.TrimSpace(req.Branch),
		AllowUpstream:     req.AllowUpstream,
		RegisterWorkspace: req.RegisterWorkspace,
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/projects/"+url.PathEscape(id)+"/checkout", payload)
}

func (c *Client) SyncProject(ctx context.Context, projectID string, req ProjectSyncRequest) ([]byte, error) {
	if err := c.Check(CapProjectSync, "project sync"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		return nil, errors.New("project ID is required")
	}
	dir := strings.ToLower(strings.TrimSpace(req.Direction))
	switch dir {
	case "", "both", "push", "fetch":
	default:
		return nil, fmt.Errorf("invalid direction %q (expected both, push, or fetch)", req.Direction)
	}
	autoFF := strings.TrimSpace(req.AutoFastForward)
	if autoFF != "" {
		if err := project.ValidateAutoFastForward(autoFF); err != nil {
			return nil, err
		}
	}
	var nodeIDs []string
	for _, n := range req.NodeIDs {
		if trimmed := strings.TrimSpace(n); trimmed != "" {
			nodeIDs = append(nodeIDs, trimmed)
		}
	}
	payload := ProjectSyncRequest{
		NodeIDs:         nodeIDs,
		Direction:       dir,
		FetchUpstream:   req.FetchUpstream,
		AutoFastForward: autoFF,
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/projects/"+url.PathEscape(id)+"/sync", payload)
}

func (c *Client) GetProjectStatus(ctx context.Context, projectID string) ([]byte, error) {
	if err := c.Check(CapProjectRead, "project status"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		return nil, errors.New("project ID is required")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/projects/"+url.PathEscape(id)+"/status", nil)
}

func (c *Client) GetProjectLog(ctx context.Context, projectID string, req ProjectLogRequest) ([]byte, error) {
	if err := c.Check(CapProjectRead, "project log"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		return nil, errors.New("project ID is required")
	}
	ref := strings.TrimSpace(req.Ref)
	if ref == "" {
		return nil, errors.New("ref is required")
	}
	q := url.Values{}
	q.Set("ref", ref)
	if req.Limit > 0 {
		q.Set("limit", strconv.Itoa(req.Limit))
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/projects/"+url.PathEscape(id)+"/log?"+q.Encode(), nil)
}

func (c *Client) GetProjectDiff(ctx context.Context, projectID string, req ProjectDiffRequest) ([]byte, error) {
	if err := c.Check(CapProjectRead, "project diff"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		return nil, errors.New("project ID is required")
	}
	fromRef := strings.TrimSpace(req.From)
	toRef := strings.TrimSpace(req.To)
	if fromRef == "" || toRef == "" {
		return nil, errors.New("from and to refs are required")
	}
	q := url.Values{}
	q.Set("from", fromRef)
	q.Set("to", toRef)
	if req.MaxBytes > 0 {
		q.Set("maxBytes", strconv.Itoa(req.MaxBytes))
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/projects/"+url.PathEscape(id)+"/diff?"+q.Encode(), nil)
}

func (c *Client) GetProjectContext(ctx context.Context, req ProjectContextRequest) ([]byte, error) {
	if err := c.Check(CapProjectRead, "project context"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(req.ProjectID)
	nodeID := strings.TrimSpace(req.NodeID)
	wsID := strings.TrimSpace(req.WorkspaceID)
	p := strings.TrimSpace(req.Path)
	ref := strings.TrimSpace(req.Ref)
	if id == "" && wsID == "" && p == "" {
		return nil, errors.New("project ID, workspace ID, or path is required")
	}
	q := url.Values{}
	if nodeID != "" {
		q.Set("node", nodeID)
	}
	if wsID != "" {
		q.Set("workspaceId", wsID)
	}
	if p != "" {
		q.Set("path", p)
	}
	if ref != "" {
		q.Set("ref", ref)
	}
	if req.MaxChars > 0 {
		q.Set("maxChars", strconv.Itoa(req.MaxChars))
	}
	apiPath := "/api/project-context"
	if id != "" {
		apiPath = "/api/projects/" + url.PathEscape(id) + "/context"
	}
	if enc := q.Encode(); enc != "" {
		apiPath += "?" + enc
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
}

type SetBotProjectFocusRequest struct {
	Target         string `json:"target,omitempty"`
	Scope          string `json:"scope,omitempty"`
	IncludeContext *bool  `json:"includeContext,omitempty"`
	MaxChars       int    `json:"maxChars,omitempty"`
}

func (c *Client) GetBotProjectFocus(ctx context.Context, botID string) ([]byte, error) {
	if err := c.Check(CapProjectRead, "project focus"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(botID)
	if id == "" {
		id = strings.TrimSpace(c.SelfBotID())
	}
	if id == "" {
		return nil, errors.New("bot ID is required")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/bots/"+url.PathEscape(id)+"/project-focus", nil)
}

func (c *Client) SetBotProjectFocus(ctx context.Context, botID string, req SetBotProjectFocusRequest) ([]byte, error) {
	if err := c.Check(CapProjectFocus, "project focus"); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(botID)
	if id == "" {
		id = strings.TrimSpace(c.SelfBotID())
	}
	if id == "" {
		return nil, errors.New("bot ID is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(id)+"/project-focus", req)
}

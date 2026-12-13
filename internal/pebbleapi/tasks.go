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

type TaskListRequest struct {
	BotID    string
	Kind     string
	Status   string
	RippleID string
	Limit    int
}

type TaskSpawnRequest struct {
	BotID          string
	Title          string
	Prompt         string
	Kind           string
	DeviceID       string
	WorkspaceID    string
	ProjectID      string `json:"projectId,omitempty"`
	FromRef        string `json:"fromRef,omitempty"`
	Branch         string `json:"branch,omitempty"`
	Isolation      string
	IncludeDirty   *bool
	SetupCmd       string
	Harness        string
	Model          string
	PermissionMode string
	Workdir        string
	Delivery       string
	DependsOn      []string
	ParentTaskID   string
	TimeoutSec     int
	Hop            *int
}

type TaskUpdateRequest struct {
	TaskID         string
	Harness        *string
	Model          *string
	PermissionMode *string
}

type TaskReadRequest struct {
	TaskID        string
	AfterSeq      int64
	Limit         int
	IncludeChunks bool
}

type TaskApproveRequest struct {
	ApprovalID string
	Decision   string
	OptionID   string
	Reason     string
}

func (c *Client) ListTasks(ctx context.Context, req TaskListRequest) ([]byte, error) {
	if err := c.Check(CapTaskRead, "task_status"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(req.BotID)
	if target == "" {
		return nil, errors.New("botId or taskId is required")
	}
	q := url.Values{}
	if strings.TrimSpace(req.Kind) != "" {
		q.Set("kind", strings.TrimSpace(req.Kind))
	}
	if strings.TrimSpace(req.Status) != "" {
		q.Set("status", strings.TrimSpace(req.Status))
	}
	if strings.TrimSpace(req.RippleID) != "" {
		q.Set("rippleId", strings.TrimSpace(req.RippleID))
	}
	if req.Limit > 0 {
		q.Set("limit", strconv.Itoa(req.Limit))
	}
	apiPath := "/api/bots/" + url.PathEscape(target) + "/tasks"
	if enc := q.Encode(); enc != "" {
		apiPath += "?" + enc
	}
	return c.DoJSON(ctx, http.MethodGet, apiPath, nil)
}

func (c *Client) GetTask(ctx context.Context, taskID string) ([]byte, error) {
	if err := c.Check(CapTaskRead, "task_status"); err != nil {
		return nil, err
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return nil, errors.New("taskId is required")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/tasks/"+url.PathEscape(tid), nil)
}

func (c *Client) SpawnTask(ctx context.Context, req TaskSpawnRequest) ([]byte, error) {
	if err := c.Check(CapTaskMutate, "task_spawn"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, errors.New("prompt is required")
	}
	target := c.ResolveBotID(req.BotID)
	if target == "" {
		return nil, errors.New("caller bot ID is unknown")
	}
	hop := c.hop
	if req.Hop != nil {
		hop = *req.Hop
	}
	parentTaskID := strings.TrimSpace(req.ParentTaskID)
	if parentTaskID == "" {
		parentTaskID = c.taskID
	}

	payload := map[string]any{
		"prompt": req.Prompt,
		"hop":    hop,
	}
	if strings.TrimSpace(req.Title) != "" {
		payload["title"] = strings.TrimSpace(req.Title)
	}
	if strings.TrimSpace(req.Kind) != "" {
		payload["kind"] = strings.TrimSpace(req.Kind)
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
	if strings.TrimSpace(req.Isolation) != "" {
		payload["isolation"] = strings.TrimSpace(req.Isolation)
	}
	if req.IncludeDirty != nil {
		payload["includeDirty"] = *req.IncludeDirty
	}
	if strings.TrimSpace(req.SetupCmd) != "" {
		payload["setupCmd"] = strings.TrimSpace(req.SetupCmd)
	}
	if strings.TrimSpace(req.Harness) != "" {
		payload["harness"] = strings.TrimSpace(req.Harness)
	}
	if strings.TrimSpace(req.Model) != "" {
		payload["model"] = strings.TrimSpace(req.Model)
	}
	if strings.TrimSpace(req.PermissionMode) != "" {
		payload["permissionMode"] = strings.TrimSpace(req.PermissionMode)
	}
	if strings.TrimSpace(req.Workdir) != "" {
		payload["workdir"] = strings.TrimSpace(req.Workdir)
	}
	if strings.TrimSpace(req.Delivery) != "" {
		payload["delivery"] = strings.TrimSpace(req.Delivery)
	}
	if len(req.DependsOn) > 0 {
		payload["dependsOn"] = req.DependsOn
	}
	if parentTaskID != "" {
		payload["parentTaskId"] = parentTaskID
	}
	if req.TimeoutSec > 0 {
		payload["timeoutSec"] = req.TimeoutSec
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/tasks", payload)
}

func (c *Client) ReadTask(ctx context.Context, req TaskReadRequest) ([]byte, error) {
	if err := c.Check(CapTaskRead, "task_read"); err != nil {
		return nil, err
	}
	tid := strings.TrimSpace(req.TaskID)
	if tid == "" {
		return nil, errors.New("taskId is required")
	}
	taskBody, err := c.DoJSON(ctx, http.MethodGet, "/api/tasks/"+url.PathEscape(tid), nil)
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
	if !req.IncludeChunks {
		q.Set("excludeChunks", "1")
	}
	evPath := "/api/tasks/" + url.PathEscape(tid) + "/events"
	if enc := q.Encode(); enc != "" {
		evPath += "?" + enc
	}
	evBody, err := c.DoJSON(ctx, http.MethodGet, evPath, nil)
	if err != nil {
		return nil, err
	}
	var evDoc struct {
		Events json.RawMessage `json:"events"`
	}
	_ = json.Unmarshal(evBody, &evDoc)
	return json.Marshal(map[string]any{
		"task":   json.RawMessage(taskBody),
		"events": evDoc.Events,
	})
}

func (c *Client) SendTask(ctx context.Context, taskID, message string) ([]byte, error) {
	return c.SendTaskWithMode(ctx, taskID, message, "")
}

func (c *Client) SendTaskWithMode(ctx context.Context, taskID, message, mode string) ([]byte, error) {
	if err := c.Check(CapTaskMutate, "task_send"); err != nil {
		return nil, err
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" || strings.TrimSpace(message) == "" {
		return nil, errors.New("taskId and message are required")
	}
	payload := map[string]any{
		"message": message,
	}
	if m := strings.ToLower(strings.TrimSpace(mode)); m != "" {
		payload["mode"] = m
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/tasks/"+url.PathEscape(tid)+"/send", payload)
}

func (c *Client) CancelTask(ctx context.Context, taskID string) ([]byte, error) {
	if err := c.Check(CapTaskMutate, "task_cancel"); err != nil {
		return nil, err
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return nil, errors.New("taskId is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/tasks/"+url.PathEscape(tid)+"/cancel", nil)
}

func (c *Client) ApproveTask(ctx context.Context, req TaskApproveRequest) ([]byte, error) {
	if err := c.CheckLive(ctx, CapTaskApprove, "task_approve"); err != nil {
		return nil, err
	}
	aid := strings.TrimSpace(req.ApprovalID)
	decision := strings.TrimSpace(req.Decision)
	if aid == "" || decision == "" {
		return nil, errors.New("approvalId and decision are required")
	}
	payload := map[string]any{
		"decision": decision,
	}
	if opt := strings.TrimSpace(req.OptionID); opt != "" {
		payload["optionId"] = opt
	}
	if reason := strings.TrimSpace(req.Reason); reason != "" {
		payload["reason"] = reason
	}
	if c.selfBotID != "" {
		payload["callerBotId"] = c.selfBotID
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/approvals/"+url.PathEscape(aid)+"/reply", payload)
}

func (c *Client) TaskDiff(ctx context.Context, taskID string) ([]byte, error) {
	if err := c.Check(CapTaskRead, "task diff"); err != nil {
		return nil, err
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return nil, errors.New("taskId is required")
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/tasks/"+url.PathEscape(tid)+"/diff", nil)
}

func (c *Client) TaskRollback(ctx context.Context, taskID string, removeWorktree bool) ([]byte, error) {
	if err := c.Check(CapTaskMutate, "task rollback"); err != nil {
		return nil, err
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return nil, errors.New("taskId is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/tasks/"+url.PathEscape(tid)+"/rollback", map[string]any{
		"removeWorktree": removeWorktree,
	})
}

type TaskLandOptions struct {
	RemoveWorktree bool
	LandToMain     bool
	CommitMessage  string
}

func (c *Client) TaskLand(ctx context.Context, taskID string, removeWorktree bool) ([]byte, error) {
	return c.TaskLandWithOptions(ctx, taskID, TaskLandOptions{RemoveWorktree: removeWorktree})
}

func (c *Client) TaskLandWithOptions(ctx context.Context, taskID string, opts TaskLandOptions) ([]byte, error) {
	if err := c.Check(CapTaskMutate, "task land"); err != nil {
		return nil, err
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return nil, errors.New("taskId is required")
	}
	payload := map[string]any{
		"removeWorktree": opts.RemoveWorktree,
	}
	if opts.LandToMain {
		payload["landToMain"] = true
	}
	if msg := strings.TrimSpace(opts.CommitMessage); msg != "" {
		payload["commitMessage"] = msg
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/tasks/"+url.PathEscape(tid)+"/land", payload)
}

func (c *Client) TaskUpdate(ctx context.Context, req TaskUpdateRequest) ([]byte, error) {
	if err := c.Check(CapTaskMutate, "task update"); err != nil {
		return nil, err
	}
	tid := strings.TrimSpace(req.TaskID)
	if tid == "" {
		return nil, errors.New("taskId is required")
	}
	payload := map[string]any{}
	if req.Harness != nil {
		payload["harness"] = strings.TrimSpace(*req.Harness)
	}
	if req.Model != nil {
		payload["model"] = strings.TrimSpace(*req.Model)
	}
	if req.PermissionMode != nil {
		payload["permissionMode"] = strings.TrimSpace(*req.PermissionMode)
	}
	if len(payload) == 0 {
		return nil, errors.New("at least one field (harness, model, permissionMode) is required")
	}
	return c.DoJSON(ctx, http.MethodPatch, "/api/tasks/"+url.PathEscape(tid), payload)
}

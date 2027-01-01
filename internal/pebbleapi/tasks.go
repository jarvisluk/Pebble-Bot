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

type TaskListRequest struct {
	BotID, Kind, Status, RippleID string
	Limit                         int
}
type TaskSpawnRequest struct {
	BotID, Title, Prompt, Kind, DeviceID, WorkspaceID           string
	ProjectID                                                   string `json:"projectId,omitempty"`
	FromRef                                                     string `json:"fromRef,omitempty"`
	Branch                                                      string `json:"branch,omitempty"`
	Isolation                                                   string
	IncludeDirty                                                *bool
	SetupCmd, Harness, Model, PermissionMode, Workdir, Delivery string
	AllowNonWake                                                bool
	DependsOn                                                   []string
	Requires                                                    []string `json:"requires,omitempty"`
	ParentTaskID                                                string
	TimeoutSec                                                  int
	Hop                                                         *int
}
type TaskUpdateRequest struct {
	TaskID                         string
	Harness, Model, PermissionMode *string
}
type TaskReadRequest struct {
	TaskID        string
	AfterSeq      int64
	Limit         int
	IncludeChunks bool
}
type TaskApproveRequest struct {
	ApprovalID, Decision, OptionID, Reason string
}
type TaskKeepWaitingRequest struct {
	TaskID        string
	ExtendMinutes int
	Reason        string
}

func (c *Client) ListTasks(ctx context.Context, req TaskListRequest) ([]byte, error) {
	if err := c.Check(CapTaskRead, "task_status"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(req.BotID)
	if target == "" {
		return nil, errors.New("botId or taskId is required")
	}
	qb := newQueryPathBuilder("/api/bots/" + url.PathEscape(target) + "/tasks")
	qb.Add("kind", strings.TrimSpace(req.Kind))
	qb.AddInt("limit", req.Limit)
	qb.Add("rippleId", strings.TrimSpace(req.RippleID))
	qb.Add("status", strings.TrimSpace(req.Status))
	return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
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
	zzIf(req.Hop != nil, func() { hop = *req.Hop })
	parentTaskID, payload := cmp.Or(strings.TrimSpace(req.ParentTaskID), c.taskID), map[string]any{"prompt": req.Prompt, "hop": hop}
	zzIf(strings.TrimSpace(req.Title) != "", func() { payload["title"] = strings.TrimSpace(req.Title) })
	zzIf(strings.TrimSpace(req.Kind) != "", func() { payload["kind"] = strings.TrimSpace(req.Kind) })
	zzIf(strings.TrimSpace(req.DeviceID) != "", func() { payload["deviceId"] = strings.TrimSpace(req.DeviceID) })
	zzIf(strings.TrimSpace(req.WorkspaceID) != "", func() { payload["workspaceId"] = strings.TrimSpace(req.WorkspaceID) })
	zzIf(strings.TrimSpace(req.ProjectID) != "", func() { payload["projectId"] = strings.TrimSpace(req.ProjectID) })
	zzIf(strings.TrimSpace(req.FromRef) != "", func() { payload["fromRef"] = strings.TrimSpace(req.FromRef) })
	zzIf(strings.TrimSpace(req.Branch) != "", func() { payload["branch"] = strings.TrimSpace(req.Branch) })
	zzIf(strings.TrimSpace(req.Isolation) != "", func() { payload["isolation"] = strings.TrimSpace(req.Isolation) })
	zzIf(req.IncludeDirty != nil, func() { payload["includeDirty"] = *req.IncludeDirty })
	zzIf(strings.TrimSpace(req.SetupCmd) != "", func() { payload["setupCmd"] = strings.TrimSpace(req.SetupCmd) })
	zzIf(strings.TrimSpace(req.Harness) != "", func() { payload["harness"] = strings.TrimSpace(req.Harness) })
	zzIf(strings.TrimSpace(req.Model) != "", func() { payload["model"] = strings.TrimSpace(req.Model) })
	zzIf(strings.TrimSpace(req.PermissionMode) != "", func() { payload["permissionMode"] = strings.TrimSpace(req.PermissionMode) })
	zzIf(strings.TrimSpace(req.Workdir) != "", func() { payload["workdir"] = strings.TrimSpace(req.Workdir) })
	zzIf(strings.TrimSpace(req.Delivery) != "", func() { payload["delivery"] = strings.TrimSpace(req.Delivery) })
	zzIf(req.AllowNonWake, func() { payload["allowNonWake"] = true })
	zzIf(len(req.DependsOn) > 0, func() { payload["dependsOn"] = req.DependsOn })
	zzIf(len(req.Requires) > 0, func() { payload["requires"] = req.Requires })
	zzIf(parentTaskID != "", func() { payload["parentTaskId"] = parentTaskID })
	zzIf(req.TimeoutSec > 0, func() { payload["timeoutSec"] = req.TimeoutSec })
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
	escTid := url.PathEscape(tid)
	qb := newQueryPathBuilder("/api/tasks/" + escTid + "/events")
	qb.AddInt64("afterSeq", req.AfterSeq)
	qb.AddBoolOne("excludeChunks", !req.IncludeChunks)
	qb.AddInt("limit", req.Limit)
	eventsPath := qb.String()

	var (
		evBody []byte
		evErr  error
		wg     sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		evBody, evErr = c.DoJSON(ctx, http.MethodGet, eventsPath, nil)
	}()
	taskBody, taskErr := c.DoJSON(ctx, http.MethodGet, "/api/tasks/"+escTid, nil)
	wg.Wait()
	if taskErr != nil {
		return nil, taskErr
	}
	if evErr != nil {
		return nil, evErr
	}
	var evDoc struct {
		Events json.RawMessage `json:"events"`
	}
	_ = json.Unmarshal(evBody, &evDoc)
	eventsRaw := bytes.TrimSpace(evDoc.Events)
	if len(eventsRaw) == 0 {
		eventsRaw = []byte("null")
	}
	taskRaw := bytes.TrimSpace(taskBody)
	if len(taskRaw) > 0 && json.Valid(taskRaw) {
		out := make([]byte, 0, len(taskRaw)+len(eventsRaw)+24)
		out = append(out, `{"task":`...)
		out = append(out, taskRaw...)
		out = append(out, `,"events":`...)
		out = append(out, eventsRaw...)
		out = append(out, '}')
		return out, nil
	}
	return json.Marshal(struct {
		Task   json.RawMessage `json:"task"`
		Events json.RawMessage `json:"events"`
	}{Task: json.RawMessage(taskBody), Events: json.RawMessage(eventsRaw)})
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
	payload := map[string]any{"message": message}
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
func (c *Client) KeepWaitingTask(ctx context.Context, taskID string) ([]byte, error) {
	return c.KeepWaitingTaskWithOptions(ctx, TaskKeepWaitingRequest{TaskID: taskID})
}
func (c *Client) KeepWaitingTaskWithOptions(ctx context.Context, req TaskKeepWaitingRequest) ([]byte, error) {
	if err := c.Check(CapTaskMutate, "task_keep_waiting"); err != nil {
		return nil, err
	}
	tid := strings.TrimSpace(req.TaskID)
	if tid == "" {
		return nil, errors.New("taskId is required")
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return nil, errors.New("reason is required: inspect task progress first and provide concrete verification evidence")
	}
	payload := map[string]any{"reason": reason}
	zzIf(req.ExtendMinutes > 0, func() { payload["extendMinutes"] = req.ExtendMinutes })
	return c.DoJSON(ctx, http.MethodPost, "/api/tasks/"+url.PathEscape(tid)+"/keep-waiting", payload)
}
func (c *Client) RedispatchTask(ctx context.Context, taskID string) ([]byte, error) {
	if err := c.Check(CapTaskMutate, "task_redispatch"); err != nil {
		return nil, err
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return nil, errors.New("taskId is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/tasks/"+url.PathEscape(tid)+"/redispatch", nil)
}
func (c *Client) ResumeTask(ctx context.Context, taskID string) ([]byte, error) {
	if err := c.Check(CapTaskMutate, "task_resume"); err != nil {
		return nil, err
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return nil, errors.New("taskId is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/tasks/"+url.PathEscape(tid)+"/resume", nil)
}
func (c *Client) ApproveTask(ctx context.Context, req TaskApproveRequest) ([]byte, error) {
	if err := c.CheckLive(ctx, CapTaskApprove, "task_approve"); err != nil {
		return nil, err
	}
	aid, decision := strings.TrimSpace(req.ApprovalID), strings.TrimSpace(req.Decision)
	if aid == "" || decision == "" {
		return nil, errors.New("approvalId and decision are required")
	}
	payload := map[string]any{"decision": decision}
	if opt := strings.TrimSpace(req.OptionID); opt != "" {
		payload["optionId"] = opt
	}
	if reason := strings.TrimSpace(req.Reason); reason != "" {
		payload["reason"] = reason
	}
	zzIf(c.selfBotID != "", func() { payload["callerBotId"] = c.selfBotID })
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
	return c.DoJSON(ctx, http.MethodPost, "/api/tasks/"+url.PathEscape(tid)+"/rollback", map[string]any{"removeWorktree": removeWorktree})
}

type TaskLandOptions struct {
	RemoveWorktree, LandToMain bool
	CommitMessage              string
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
	payload := map[string]any{"removeWorktree": opts.RemoveWorktree}
	zzIf(opts.LandToMain, func() { payload["landToMain"] = true })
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
	zzIf(req.Harness != nil, func() { payload["harness"] = strings.TrimSpace(*req.Harness) })
	zzIf(req.Model != nil, func() { payload["model"] = strings.TrimSpace(*req.Model) })
	zzIf(req.PermissionMode != nil, func() { payload["permissionMode"] = strings.TrimSpace(*req.PermissionMode) })
	if len(payload) == 0 {
		return nil, errors.New("at least one field (harness, model, permissionMode) is required")
	}
	return c.DoJSON(ctx, http.MethodPatch, "/api/tasks/"+url.PathEscape(tid), payload)
}

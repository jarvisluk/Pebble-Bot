package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (s *HTTPServer) tryForwardRemoteTaskRequest(w http.ResponseWriter, r *http.Request, taskID, method, endpointPath string, body any) bool {
	if s == nil || s.hub == nil || isPeerForwardedRequest(r) {
		return false
	}
	originHost, ok := s.hub.LookupRemoteTaskOrigin(taskID)
	if !ok {
		return false
	}
	writeUnavailable := func(msg string) bool {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error": msg,
			"code":  "remote_task_unavailable",
			"host":  originHost,
		})
		return true
	}
	peer, ok := s.findPeerHost(originHost)
	if !ok {
		log.Printf("[task-route] forward failed task=%s target=%s %s %s: peer host not found", taskID, originHost, method, endpointPath)
		return writeUnavailable(fmt.Sprintf("remote host %q for task %q is unavailable", originHost, taskID))
	}
	callCtx, cancel := context.WithTimeout(r.Context(), warmRouteControlTimeout)
	defer cancel()
	cli, base, tok, cleanup, err := s.dialPeerHTTP(callCtx, peer, warmRouteControlTimeout)
	if err != nil {
		log.Printf("[task-route] dial failed task=%s target=%s %s %s: %v", taskID, peer.ID, method, endpointPath, err)
		return writeUnavailable(fmt.Sprintf("failed to connect to remote host %q", peer.ID))
	}
	defer cleanup()
	var reader io.Reader
	if body != nil {
		b, merr := json.Marshal(body)
		if merr != nil {
			log.Printf("[task-route] marshal failed task=%s target=%s %s %s: %v", taskID, peer.ID, method, endpointPath, merr)
			return writeUnavailable("failed to encode remote task request")
		}
		reader = bytes.NewReader(b)
	}
	httpReq, err := http.NewRequestWithContext(callCtx, method, base+endpointPath, reader)
	if err != nil {
		log.Printf("[task-route] build request failed task=%s target=%s %s %s: %v", taskID, peer.ID, method, endpointPath, err)
		return writeUnavailable("failed to build remote task request")
	}
	httpReq.Header.Set(headerPeerForwarded, "1")
	if body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		httpReq.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := cli.Do(httpReq)
	if err != nil {
		log.Printf("[task-route] request failed task=%s target=%s %s %s: %v", taskID, peer.ID, method, endpointPath, err)
		return writeUnavailable(fmt.Sprintf("remote host %q unreachable for task %q", peer.ID, taskID))
	}
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	_ = resp.Body.Close()
	if rerr != nil {
		log.Printf("[task-route] read failed task=%s target=%s %s %s: %v", taskID, peer.ID, method, endpointPath, rerr)
		return writeUnavailable(fmt.Sprintf("failed reading response from remote host %q", peer.ID))
	}
	if resp.StatusCode >= 500 || isUpstreamAuthStatus(resp.StatusCode) {
		log.Printf("[task-route] target rejected task=%s target=%s %s %s status=%d", taskID, peer.ID, method, endpointPath, resp.StatusCode)
		return writeUnavailable(fmt.Sprintf("remote host %q rejected task request (status %d)", peer.ID, resp.StatusCode))
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set(headerWarmRoutedHost, peer.ID)
	w.WriteHeader(mapUpstreamStatusForClient(resp.StatusCode))
	_, _ = w.Write(raw)
	return true
}

func (s *HTTPServer) handleListBotTasks(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); s.isBotPrivateForPrincipal(botID, p) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot tasks are private"})
		return
	}
	rawQ, limit := r.URL.RawQuery, 50
	if raw := strings.TrimSpace(queryParamFast(rawQ, "limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	tasks, err := s.hub.ListTasks(botID, state.TaskListFilter{Kind: queryParamFast(rawQ, "kind"), Status: queryParamFast(rawQ, "status"), RippleID: queryParamFast(rawQ, "rippleId"), Limit: limit})
	if err != nil {
		writeHubErr(w, err)
		return
	}
	zzSet(tasks == nil, &tasks, []state.BotTask{})
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}
func (s *HTTPServer) handleSpawnTask(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	botID, p := r.PathValue("id"), authPrincipalFromRequest(r)
	if p.Kind == principalScoped {
		if p.BotID == "" || p.BotID != botID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot spawn tasks on another bot"})
			return
		}
	}
	if s.isBotPrivateForPrincipal(botID, p) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot tasks are private"})
		return
	}
	var req hub.TaskSpawnRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	req.BotID = botID
	if strings.EqualFold(strings.TrimSpace(req.Kind), state.TaskKindRoutine) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "routine tasks can only be created by the scheduler"})
		return
	}
	ctx := r.Context()
	if p.Kind == principalScoped {
		req.CallerBotID = p.BotID
		if ctx = hub.WithCallerBotID(ctx, p.BotID); p.TaskID != "" {
			if strings.EqualFold(strings.TrimSpace(req.Delivery), state.TaskDeliveryReceipt) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "sub-bots cannot spawn tasks with direct receipt delivery"})
				return
			}
			if ctx = hub.WithCallerTaskID(ctx, p.TaskID); strings.TrimSpace(req.ParentTaskID) == "" {
				req.ParentTaskID = p.TaskID
			}
			parentCeiling := config.PermissionModePlan
			if pt, ptErr := s.hub.GetTask(p.TaskID); ptErr == nil && pt != nil {
				if strings.TrimSpace(pt.PermissionMode) != "" {
					parentCeiling = pt.PermissionMode
				} else if b, ok := s.hub.GetBot(pt.BotID); ok {
					parentCeiling = b.EffectivePermissionMode()
				}
			}
			requestedMode := strings.TrimSpace(req.PermissionMode)
			if requestedMode != "" {
				norm, err := config.NormalizePermissionMode(requestedMode)
				if err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
					return
				}
				requestedMode = norm
			} else {
				requestedMode = parentCeiling
			}
			req.PermissionMode = node.IntersectPermissionMode(requestedMode, parentCeiling)
		}
	} else if req.CallerBotID != "" {
		ctx = hub.WithCallerBotID(ctx, req.CallerBotID)
	}
	task, err := s.hub.SpawnTask(ctx, req)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	s.hub.HydrateTaskPlacement(task)
	writeJSON(w, http.StatusCreated, task)
}
func (s *HTTPServer) ensureTaskAccessible(w http.ResponseWriter, r *http.Request, taskID string) bool {
	p := authPrincipalFromRequest(r)
	if p.Kind == principalAdmin || p.Kind == principalDevice && !p.isRestrictedDeviceToken() {
		return true
	}
	task, err := s.hub.GetTask(taskID)
	if err != nil {
		return true
	}
	if s.isBotPrivateForPrincipal(task.BotID, p) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot task is private"})
		return false
	}
	return true
}
func (s *HTTPServer) ensureTaskOwned(w http.ResponseWriter, r *http.Request, taskID string) bool {
	p := authPrincipalFromRequest(r)
	if p.Kind == principalAdmin || p.Kind == principalDevice && !p.isRestrictedDeviceToken() {
		return true
	}
	task, err := s.hub.GetTask(taskID)
	if err != nil {
		return true
	}
	if s.isBotPrivateForPrincipal(task.BotID, p) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot task is private"})
		return false
	}
	if p.Kind == principalScoped && (p.BotID == "" || task.BotID != p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot control another bot's task"})
		return false
	}
	return true
}
func (s *HTTPServer) handleGetTask(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	taskID := r.PathValue("taskId")
	task, err := s.hub.GetTask(taskID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	p := authPrincipalFromRequest(r)
	if !(p.Kind == principalAdmin || (p.Kind == principalDevice && !p.isRestrictedDeviceToken())) {
		if s.isBotPrivateForPrincipal(task.BotID, p) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot task is private"})
			return
		}
	}
	writeJSON(w, http.StatusOK, task)
}
func (s *HTTPServer) handleListTaskEvents(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskAccessible(w, r, taskID) {
		return
	}
	rawQ := r.URL.RawQuery
	var afterSeq int64
	if raw := strings.TrimSpace(queryParamFast(rawQ, "afterSeq")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid afterSeq"})
			return
		}
		afterSeq = v
	}
	limit := 200
	if raw := strings.TrimSpace(queryParamFast(rawQ, "limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	excludeChunks := false
	if v := strings.TrimSpace(queryParamFast(rawQ, "excludeChunks")); v == "1" || v == "true" {
		excludeChunks = true
	}
	events, err := s.hub.ListTaskEventsFiltered(taskID, afterSeq, limit, excludeChunks)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	zzSet(events == nil, &events, []state.BotTaskEvent{})
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}
func (s *HTTPServer) handleSendToTask(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskOwned(w, r, taskID) {
		return
	}
	var body struct {
		Message     string   `json:"message"`
		MediaIDs    []string `json:"mediaIds"`
		Mode        string   `json:"mode,omitempty"`
		ClientMsgID string   `json:"clientMsgId,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	clientMsgID, err := hub.NormalizeClientMsgID(body.ClientMsgID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	body.ClientMsgID = clientMsgID
	ctx := r.Context()
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		if p.BotID != "" {
			ctx = hub.WithCallerBotID(ctx, p.BotID)
		}
		if p.TaskID != "" {
			ctx = hub.WithCallerTaskID(ctx, p.TaskID)
		}
	}
	if s.tryForwardRemoteTaskRequest(w, r, taskID, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/send", body) {
		return
	}
	task, receipt, err := s.hub.SendToTaskWithReceipt(ctx, taskID, body.Message, hub.TaskSendOptions{MediaIDs: body.MediaIDs, Mode: body.Mode, ClientMsgID: body.ClientMsgID})
	if err != nil {
		if errors.Is(err, state.ErrTaskNotFound) {
			writeHubErr(w, err)
			return
		}
		if errors.Is(err, hub.ErrAttachmentExpired) {
			writeAttachmentErr(w, err)
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.hub.HydrateTaskPlacement(task)
	writeJSON(
		w, http.StatusOK,
		struct {
			*state.BotTask
			ClientMsgID  string `json:"clientMsgId,omitempty"`
			AppliedMode  string `json:"appliedMode,omitempty"`
			QueueItemID  int64  `json:"queueItemId,omitempty"`
			Deduplicated bool   `json:"deduplicated,omitempty"`
		}{BotTask: task, ClientMsgID: cmp.Or(receipt.ClientMsgID, body.ClientMsgID), AppliedMode: receipt.AppliedMode, QueueItemID: receipt.QueueItemID, Deduplicated: receipt.Deduplicated},
	)
}
func (s *HTTPServer) handleTaskQueueDelete(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskOwned(w, r, taskID) {
		return
	}
	itemID, err := strconv.ParseInt(r.PathValue("itemId"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid queue item id"})
		return
	}
	if s.tryForwardRemoteTaskRequest(w, r, taskID, http.MethodDelete, fmt.Sprintf("/api/tasks/%s/queue/%d", url.PathEscape(taskID), itemID), nil) {
		return
	}
	task, err := s.hub.DeleteTaskQueueItem(taskID, itemID)
	if err != nil {
		status := http.StatusBadRequest
		zzSet(errors.Is(err, state.ErrTaskNotFound) || errors.Is(err, hub.ErrQueueItemNotFound), &status, http.StatusNotFound)
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, task)
}
func (s *HTTPServer) handleTaskQueueUpdate(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskOwned(w, r, taskID) {
		return
	}
	itemID, err := strconv.ParseInt(r.PathValue("itemId"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid queue item id"})
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if s.tryForwardRemoteTaskRequest(w, r, taskID, http.MethodPatch, fmt.Sprintf("/api/tasks/%s/queue/%d", url.PathEscape(taskID), itemID), body) {
		return
	}
	task, item, err := s.hub.UpdateTaskQueueItem(taskID, itemID, body.Text)
	if err != nil {
		status, code := http.StatusBadRequest, ""
		if errors.Is(err, state.ErrTaskNotFound) || errors.Is(err, hub.ErrQueueItemNotFound) {
			status = http.StatusNotFound
		} else if errors.Is(err, hub.ErrQueueItemNotEditable) {
			status, code = http.StatusForbidden, "queue_item_not_editable"
		}
		resp := map[string]any{"error": err.Error()}
		if code != "" {
			resp["code"] = code
		}
		writeJSON(w, status, resp)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": task, "item": item})
}
func (s *HTTPServer) handleTaskQueueSteer(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskOwned(w, r, taskID) {
		return
	}
	itemID, err := strconv.ParseInt(r.PathValue("itemId"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid queue item id"})
		return
	}
	if s.tryForwardRemoteTaskRequest(w, r, taskID, http.MethodPost, fmt.Sprintf("/api/tasks/%s/queue/%d/steer", url.PathEscape(taskID), itemID), nil) {
		return
	}
	task, receipt, err := s.hub.SteerTaskQueueItem(r.Context(), taskID, itemID)
	if err != nil {
		status := http.StatusBadRequest
		zzSet(errors.Is(err, state.ErrTaskNotFound) || errors.Is(err, hub.ErrQueueItemNotFound), &status, http.StatusNotFound)
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(
		w, http.StatusOK,
		struct {
			*state.BotTask
			AppliedMode string `json:"appliedMode,omitempty"`
			QueueItemID int64  `json:"queueItemId,omitempty"`
		}{BotTask: task, AppliedMode: receipt.AppliedMode, QueueItemID: receipt.QueueItemID},
	)
}
func (s *HTTPServer) handleTaskQueueResume(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskOwned(w, r, taskID) {
		return
	}
	if s.tryForwardRemoteTaskRequest(w, r, taskID, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/queue/resume", nil) {
		return
	}
	task, err := s.hub.ResumeTaskQueue(r.Context(), taskID)
	if err != nil {
		status := http.StatusBadRequest
		zzSet(errors.Is(err, state.ErrTaskNotFound), &status, http.StatusNotFound)
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, task)
}
func (s *HTTPServer) handleUpdateTask(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !ensureCoordinatorScoped(w, r, "updating tasks") {
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskOwned(w, r, taskID) {
		return
	}
	var body struct {
		Harness        *string `json:"harness"`
		Model          *string `json:"model"`
		PermissionMode *string `json:"permissionMode"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if s.tryForwardRemoteTaskRequest(w, r, taskID, http.MethodPatch, "/api/tasks/"+url.PathEscape(taskID), body) {
		return
	}
	task, err := s.hub.UpdateTask(r.Context(), taskID, hub.TaskUpdate{Harness: body.Harness, Model: body.Model, PermissionMode: body.PermissionMode})
	if err != nil {
		if errors.Is(err, state.ErrTaskNotFound) {
			writeHubErr(w, err)
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.hub.HydrateTaskPlacement(task)
	writeJSON(w, http.StatusOK, task)
}
func (s *HTTPServer) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !ensureCoordinatorScoped(w, r, "cancelling tasks") {
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskOwned(w, r, taskID) {
		return
	}
	if s.tryForwardRemoteTaskRequest(w, r, taskID, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/cancel", nil) {
		return
	}
	task, err := s.hub.CancelTask(taskID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	s.hub.HydrateTaskPlacement(task)
	writeJSON(w, http.StatusOK, task)
}
func (s *HTTPServer) handleKeepWaitingTask(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !ensureCoordinatorScoped(w, r, "keeping task waiting") {
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskOwned(w, r, taskID) {
		return
	}
	if s.tryForwardRemoteTaskRequest(w, r, taskID, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/keep-waiting", nil) {
		return
	}
	task, err := s.hub.KeepWaitingTask(taskID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	s.hub.HydrateTaskPlacement(task)
	writeJSON(w, http.StatusOK, task)
}
func (s *HTTPServer) handleRedispatchTask(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !ensureCoordinatorScoped(w, r, "redispatching tasks") {
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskOwned(w, r, taskID) {
		return
	}
	if s.tryForwardRemoteTaskRequest(w, r, taskID, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/redispatch", nil) {
		return
	}
	task, err := s.hub.RedispatchTask(r.Context(), taskID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	s.hub.HydrateTaskPlacement(task)
	writeJSON(w, http.StatusCreated, task)
}
func (s *HTTPServer) handleResumeTask(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !ensureCoordinatorScoped(w, r, "resuming tasks") {
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskOwned(w, r, taskID) {
		return
	}
	if s.tryForwardRemoteTaskRequest(w, r, taskID, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/resume", nil) {
		return
	}
	task, err := s.hub.ResumeInterruptedTask(r.Context(), taskID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	s.hub.HydrateTaskPlacement(task)
	writeJSON(w, http.StatusOK, task)
}
func (s *HTTPServer) handleTaskDiff(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskAccessible(w, r, taskID) {
		return
	}
	if s.tryForwardRemoteTaskRequest(w, r, taskID, http.MethodGet, "/api/tasks/"+url.PathEscape(taskID)+"/diff", nil) {
		return
	}
	diff, err := s.hub.GetTaskDiff(r.Context(), taskID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, diff)
}
func (s *HTTPServer) handleTaskRollback(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !ensureCoordinatorScoped(w, r, "rolling back tasks") {
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskOwned(w, r, taskID) {
		return
	}
	var body struct {
		RemoveWorktree bool `json:"removeWorktree"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	zzSet(!body.RemoveWorktree && queryBool(r, "removeWorktree"), &body.RemoveWorktree, true)
	if s.tryForwardRemoteTaskRequest(w, r, taskID, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/rollback", body) {
		return
	}
	res, err := s.hub.RollbackTask(r.Context(), taskID, body.RemoveWorktree)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func writeLandConflictJSON(w http.ResponseWriter, res *hub.TaskLandResult) {
	writeJSON(
		w, http.StatusConflict,
		struct {
			Code string `json:"code"`
			*hub.TaskLandResult
		}{Code: "land_conflict", TaskLandResult: res},
	)
}
func (s *HTTPServer) handleTaskLand(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !ensureCoordinatorScoped(w, r, "landing tasks") {
		return
	}
	taskID := r.PathValue("taskId")
	if !s.ensureTaskOwned(w, r, taskID) {
		return
	}
	var body struct {
		RemoveWorktree bool   `json:"removeWorktree"`
		LandToMain     bool   `json:"landToMain"`
		CommitMessage  string `json:"commitMessage"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	zzSet(!body.RemoveWorktree && queryBool(r, "removeWorktree"), &body.RemoveWorktree, true)
	zzSet(!body.LandToMain && queryBool(r, "landToMain"), &body.LandToMain, true)
	if s.tryForwardRemoteTaskRequest(w, r, taskID, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/land", body) {
		return
	}
	res, err := s.hub.LandTaskWithOptions(r.Context(), taskID, hub.TaskLandOptions{RemoveWorktree: body.RemoveWorktree, LandToMain: body.LandToMain, CommitMessage: body.CommitMessage})
	if err != nil {
		if errors.Is(err, hub.ErrLandConflict) && res != nil {
			writeLandConflictJSON(w, res)
			return
		}
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

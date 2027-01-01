package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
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
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type remoteTaskForwardOptions struct {
	timeout                    time.Duration
	idempotent                 bool
	idempotencyKey             string
	fallbackLocalOnUnavailable bool
	fallbackLocalIfUnsent      bool
	fallbackLocalOn404         bool
	onSuccess                  func(status int, raw []byte)
}

func isIdempotentRemoteTaskEndpoint(method, endpointPath string, r *http.Request) bool {
	if isNaturallyIdempotentHTTPMethod(method) || requestIdempotencyKey(r) != "" {
		return true
	}
	upper := strings.ToUpper(strings.TrimSpace(method))
	if upper == http.MethodPatch {
		return true
	}
	if upper == http.MethodPost {
		switch {
		case strings.HasSuffix(endpointPath, "/steer"),
			strings.HasSuffix(endpointPath, "/queue/resume"),
			strings.HasSuffix(endpointPath, "/cancel"),
			strings.HasSuffix(endpointPath, "/keep-waiting"):
			return true
		}
	}
	return false
}

func (s *HTTPServer) tryForwardRemoteTaskRequest(w http.ResponseWriter, r *http.Request, taskID, method, endpointPath string, body any) bool {
	return s.tryForwardRemoteTaskRequestWithOptions(w, r, taskID, method, endpointPath, body, remoteTaskForwardOptions{
		idempotent:     isIdempotentRemoteTaskEndpoint(method, endpointPath, r),
		idempotencyKey: requestIdempotencyKey(r),
	})
}

func (s *HTTPServer) tryForwardRemoteTaskRequestWithOptions(w http.ResponseWriter, r *http.Request, taskID, method, endpointPath string, body any, opts remoteTaskForwardOptions) bool {
	if s == nil || s.hub == nil || isPeerForwardedRequest(r) {
		return false
	}
	originHost, ok := s.hub.LookupRemoteTaskOrigin(taskID)
	if !ok {
		return false
	}
	// If local ledger already transitioned this task to paused_offline (origin host
	// confirmed offline), handle directly on this surviving host instead of forwarding
	// to the offline peer.
	if opts.fallbackLocalOnUnavailable || opts.fallbackLocalIfUnsent {
		if localTask, gErr := s.hub.GetTask(taskID); gErr == nil && localTask != nil &&
			(localTask.Status == state.TaskStatusPausedOffline || localTask.RecoveryState == state.TaskRecoveryDeviceOffline) {
			return false
		}
	}
	writeUnavailable := func(msg string, sent bool) bool {
		if opts.fallbackLocalOnUnavailable || (opts.fallbackLocalIfUnsent && !sent) {
			return false
		}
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
		return writeUnavailable(fmt.Sprintf("remote host %q for task %q is unavailable", originHost, taskID), false)
	}
	var bodyBytes []byte
	if body != nil {
		b, merr := json.Marshal(body)
		if merr != nil {
			log.Printf("[task-route] marshal failed task=%s target=%s %s %s: %v", taskID, peer.ID, method, endpointPath, merr)
			return writeUnavailable("failed to encode remote task request", false)
		}
		bodyBytes = b
	}
	idemKey := strings.TrimSpace(opts.idempotencyKey)
	if idemKey == "" {
		idemKey = requestIdempotencyKey(r)
	}
	canConfirm := opts.idempotent || idemKey != "" || isNaturallyIdempotentHTTPMethod(method)
	timeout := opts.timeout
	if timeout <= 0 {
		timeout = s.warmControlTimeout()
	}

	doAttempt := func(attemptTimeout time.Duration) (status int, raw []byte, sent bool, callErr error) {
		callCtx, cancel := context.WithTimeout(r.Context(), attemptTimeout)
		defer cancel()
		cli, base, tok, cleanup, derr := s.dialPeerHTTP(callCtx, peer, attemptTimeout)
		if derr != nil {
			return 0, nil, false, derr
		}
		defer cleanup()
		var reader io.Reader
		if bodyBytes != nil {
			reader = bytes.NewReader(bodyBytes)
		}
		var wroteReq atomic.Bool
		trace := &httptrace.ClientTrace{
			WroteRequest: func(info httptrace.WroteRequestInfo) {
				if info.Err == nil {
					wroteReq.Store(true)
				}
			},
		}
		httpReq, rerr := http.NewRequestWithContext(httptrace.WithClientTrace(callCtx, trace), method, base+endpointPath, reader)
		if rerr != nil {
			return 0, nil, false, rerr
		}
		httpReq.Header.Set(headerPeerForwarded, "1")
		if bodyBytes != nil {
			httpReq.Header.Set("Content-Type", "application/json")
		}
		if idemKey != "" {
			httpReq.Header.Set(HeaderIdempotencyKey, idemKey)
		}
		if tok != "" {
			httpReq.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, herr := cli.Do(httpReq)
		if herr != nil {
			return 0, nil, wroteReq.Load(), herr
		}
		respBody, rerr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if rerr != nil {
			return resp.StatusCode, nil, true, rerr
		}
		return resp.StatusCode, respBody, true, nil
	}

	writeSuccess := func(status int, raw []byte) bool {
		if opts.fallbackLocalOn404 && status == http.StatusNotFound {
			return false
		}
		if opts.onSuccess != nil && status >= 200 && status < 300 {
			opts.onSuccess(status, raw)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(headerWarmRoutedHost, peer.ID)
		w.WriteHeader(mapUpstreamStatusForClient(status))
		_, _ = w.Write(raw)
		return true
	}

	retrySamePeer := func(maxAttempts int) bool {
		if r.Context().Err() != nil {
			return false
		}
		for attempt := 0; attempt < maxAttempts; attempt++ {
			s.evictPeerHTTP(peer)
			if attempt > 0 {
				backoff := s.warmConfirmBackoff()
				select {
				case <-r.Context().Done():
					return false
				case <-time.After(backoff):
				}
			}
			if r.Context().Err() != nil {
				return false
			}
			rStatus, rRaw, _, rErr := doAttempt(s.warmConfirmTimeout())
			if rErr == nil && rStatus < 500 && !isUpstreamAuthStatus(rStatus) {
				log.Printf("[task-route] idempotent confirm succeeded task=%s target=%s %s %s attempt=%d status=%d", taskID, peer.ID, method, endpointPath, attempt+1, rStatus)
				return writeSuccess(rStatus, rRaw)
			}
			if rErr == nil && isUpstreamAuthStatus(rStatus) {
				break
			}
		}
		return false
	}

	status, raw, sent, err := doAttempt(timeout)
	if err != nil {
		log.Printf("[task-route] request failed task=%s target=%s %s %s sent=%v: %v", taskID, peer.ID, method, endpointPath, sent, err)
		if !sent {
			if retrySamePeer(1) {
				return true
			}
		} else if canConfirm {
			if retrySamePeer(warmRouteAsyncConfirmMaxAttempts) {
				return true
			}
		}
		return writeUnavailable(fmt.Sprintf("remote host %q unreachable for task %q", peer.ID, taskID), sent)
	}
	if status >= 500 || isUpstreamAuthStatus(status) {
		log.Printf("[task-route] target rejected task=%s target=%s %s %s status=%d", taskID, peer.ID, method, endpointPath, status)
		if status >= 500 && canConfirm {
			if retrySamePeer(warmRouteAsyncConfirmMaxAttempts) {
				return true
			}
		}
		return writeUnavailable(fmt.Sprintf("remote host %q rejected task request (status %d)", peer.ID, status), sent)
	}
	return writeSuccess(status, raw)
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
		writeDecodeMessageBodyErr(w, err)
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
			clampedMode := node.IntersectPermissionMode(requestedMode, parentCeiling)
			req.PermissionMode = clampedMode
			if clampedMode != requestedMode {
				req.PermissionClamp = &state.PermissionClampInfo{
					RequestedMode: requestedMode,
					EffectiveMode: clampedMode,
					CeilingMode:   parentCeiling,
					Reason:        execplane.PermissionClampReasonParentCeiling,
				}
			}
		}
	} else if p.IsChief && p.BotID != "" && strings.TrimSpace(req.CallerBotID) == "" {
		req.CallerBotID = p.BotID
		ctx = hub.WithCallerBotID(ctx, p.BotID)
	} else if req.CallerBotID != "" {
		ctx = hub.WithCallerBotID(ctx, req.CallerBotID)
	}
	if p.Kind == principalScoped || s.hub.HasActiveCallerHop(cmp.Or(strings.TrimSpace(req.CallerBotID), botID), req.ParentTaskID) {
		req.Hop = 0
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
		writeDecodeMessageBodyErr(w, err)
		return
	}
	if strings.TrimSpace(body.ClientMsgID) == "" {
		if idemKey := requestIdempotencyKey(r); idemKey != "" {
			body.ClientMsgID = idemKey
		}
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
	if s.tryForwardRemoteTaskRequestWithOptions(w, r, taskID, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/send", body, remoteTaskForwardOptions{
		timeout:               s.warmAsyncTimeout(),
		idempotent:            body.ClientMsgID != "",
		idempotencyKey:        body.ClientMsgID,
		fallbackLocalIfUnsent: true,
	}) {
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
		writeDecodeMessageBodyErr(w, err)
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
	if s.tryForwardRemoteTaskRequestWithOptions(w, r, taskID, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/cancel", nil, remoteTaskForwardOptions{
		idempotent:                 true,
		idempotencyKey:             requestIdempotencyKey(r),
		fallbackLocalOnUnavailable: true,
	}) {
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
	var body hub.KeepWaitingOptions
	if r.Body != nil {
		raw, rErr := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		if rErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
			return
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &body); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
				return
			}
		}
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped || p.IsChief {
		// Bot/Coordinator tokens must never spoof source="user" to bypass verification evidence.
		body.Source = "coordinator"
	} else if strings.TrimSpace(body.Source) == "" {
		body.Source = "user"
	}
	if strings.ToLower(strings.TrimSpace(body.Source)) != "user" {
		if err := hub.ValidateKeepWaitingReason(body.Reason); err != nil {
			writeHubErr(w, err)
			return
		}
	}
	if s.tryForwardRemoteTaskRequestWithOptions(w, r, taskID, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/keep-waiting", body, remoteTaskForwardOptions{
		idempotent:     true,
		idempotencyKey: requestIdempotencyKey(r),
		onSuccess: func(_ int, raw []byte) {
			var updated state.BotTask
			if json.Unmarshal(raw, &updated) == nil && strings.TrimSpace(updated.ID) != "" {
				s.hub.ApplyForwardedKeepWaitingResult(updated, body)
			}
		},
	}) {
		return
	}
	task, err := s.hub.KeepWaitingTaskWithOptions(taskID, body)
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
	if s.tryForwardRemoteTaskRequestWithOptions(w, r, taskID, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/resume", nil, remoteTaskForwardOptions{
		idempotent:                 true,
		idempotencyKey:             requestIdempotencyKey(r),
		fallbackLocalOnUnavailable: true,
	}) {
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
	if s.tryForwardRemoteTaskRequestWithOptions(w, r, taskID, http.MethodGet, "/api/tasks/"+url.PathEscape(taskID)+"/diff", nil, remoteTaskForwardOptions{
		idempotent:                 true,
		idempotencyKey:             requestIdempotencyKey(r),
		fallbackLocalOnUnavailable: true,
	}) {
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
	if s.tryForwardRemoteTaskRequestWithOptions(w, r, taskID, http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/land", body, remoteTaskForwardOptions{
		idempotent:                 isIdempotentRemoteTaskEndpoint(http.MethodPost, "/api/tasks/"+url.PathEscape(taskID)+"/land", r),
		idempotencyKey:             requestIdempotencyKey(r),
		fallbackLocalOnUnavailable: true,
	}) {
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

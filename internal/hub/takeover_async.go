package hub

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
	ErrTakeoverNotFound            = errors.New("pending takeover not found")
	ErrTakeoverAmbiguous           = errors.New("multiple pending takeovers found; specify taskId or takeoverId")
	ErrTakeoverForbidden           = errors.New("cannot revoke takeover belonging to another bot")
	ErrTakeoverInstructionRequired = errors.New("instruction is required when redirecting a waiting task")
)

type TakeoverRevokeResult struct {
	OK         bool                      `json:"ok"`
	Revoked    bool                      `json:"revoked"`
	TakeoverID string                    `json:"takeoverId"`
	TaskID     string                    `json:"taskId,omitempty"`
	BotID      string                    `json:"botId,omitempty"`
	Target     string                    `json:"target,omitempty"`
	TargetName string                    `json:"targetName,omitempty"`
	Redirected bool                      `json:"redirected"`
	Items      []desktop.TakeoverRequest `json:"items"`
}

func (r *activeTaskRun) setActivePauseGroup(g *harness.TurnTimeoutPauseGroup) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.activePauseGroup = g
	r.mu.Unlock()
}
func (r *activeTaskRun) setActiveRunnerRunID(runID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.activeRunnerRunID = strings.TrimSpace(runID)
	r.mu.Unlock()
}
func (r *activeTaskRun) activeRunnerRunIDSnapshot() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	id := r.activeRunnerRunID
	r.mu.Unlock()
	return id
}
func (r *activeTaskRun) pauseActiveTurn() func() {
	if r == nil {
		return func() {}
	}
	r.mu.Lock()
	g := r.activePauseGroup
	r.mu.Unlock()
	if g == nil {
		return func() {}
	}
	return g.Pause()
}
func (h *Hub) pauseRunnerRunTimeout(runID string) func() {
	runID = strings.TrimSpace(runID)
	if h == nil || runID == "" {
		return func() {}
	}
	rc := h.RunnerClient()
	if rc == nil {
		return func() {}
	}
	pCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	err := rc.PauseRunTimeout(pCtx, runID)
	cancel()
	if err != nil {
		return func() {}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			rCtx, rCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = rc.ResumeRunTimeout(rCtx, runID)
			rCancel()
		})
	}
}
func (r *activeTaskRun) setPendingTakeover(h *desktop.TakeoverHandle) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.pendingTakeover = h
	r.mu.Unlock()
}
func (r *activeTaskRun) hasPendingTakeover() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	has := r.pendingTakeover != nil
	r.mu.Unlock()
	return has
}
func (r *activeTaskRun) takePendingTakeover() *desktop.TakeoverHandle {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	h := r.pendingTakeover
	r.pendingTakeover = nil
	r.mu.Unlock()
	return h
}
func (h *Hub) pauseBotLaneTurnTimeout(botID string) func() {
	if h == nil {
		return func() {}
	}
	bid := strings.TrimSpace(botID)
	if bid == "" {
		return func() {}
	}
	h.lanesMu.RLock()
	lane := h.lanes[bid]
	h.lanesMu.RUnlock()
	if lane == nil {
		return func() {}
	}
	lane.cancelMu.Lock()
	g := lane.activePauseGroup
	runID := lane.activeRunnerRunID
	lane.cancelMu.Unlock()
	var resumes []func()
	if g != nil {
		resumes = append(resumes, g.Pause())
	}
	if runID != "" {
		resumes = append(resumes, h.pauseRunnerRunTimeout(runID))
	}
	if len(resumes) == 0 {
		return func() {}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for i := len(resumes) - 1; i >= 0; i-- {
				resumes[i]()
			}
		})
	}
}
func (h *Hub) isManagedDeliveryTask(taskID string) bool {
	if h == nil {
		return false
	}
	run := h.lookupTaskRun(strings.TrimSpace(taskID))
	if run == nil {
		return false
	}
	return run.req.ManagedDelivery
}
func (h *Hub) PauseTurnTimeoutForTakeover(taskID, botID string) func() {
	if h == nil {
		return func() {}
	}
	var resumes []func()
	if tid := strings.TrimSpace(taskID); tid != "" {
		if run := h.lookupTaskRun(tid); run != nil {
			resumes = append(resumes, run.pauseActiveTurn())
			if runID := run.activeRunnerRunIDSnapshot(); runID != "" {
				resumes = append(resumes, h.pauseRunnerRunTimeout(runID))
			}
			if run.req.ManagedDelivery {
				resumes = append(resumes, h.pauseBotLaneTurnTimeout(run.botID))
			}
		}
	} else if bid := strings.TrimSpace(botID); bid != "" {
		resumes = append(resumes, h.pauseBotLaneTurnTimeout(bid))
	}
	if len(resumes) == 0 {
		return func() {}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for i := len(resumes) - 1; i >= 0; i-- {
				resumes[i]()
			}
		})
	}
}
func (h *Hub) normalizeTakeoverMeta(coordTarget, deviceID string) (string, string) {
	coordTarget = desktop.NormalizeTarget(coordTarget)
	devID := strings.TrimSpace(deviceID)
	selfHostID := strings.TrimSpace(h.HostID())
	spec := desktop.ParseTarget(coordTarget)
	if !spec.IsLocalFor(selfHostID) {
		devID = coordTarget
	} else if devID == "" || strings.EqualFold(devID, "local") {
		if selfHostID != "" {
			devID = selfHostID
		} else {
			devID = "local"
		}
	}
	targetName := h.ResolveDesktopTargetDisplayName(coordTarget, devID)
	return devID, targetName
}
func (h *Hub) BeginTaskTakeover(taskID, coordTarget, botID, botName, reason, app, deviceID string) (*desktop.TakeoverHandle, bool) {
	if h == nil || h.desktop == nil {
		return nil, false
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return nil, false
	}
	run := h.lookupTaskRun(tid)
	if run == nil {
		return nil, false
	}
	resolvedDeviceID, targetName := h.normalizeTakeoverMeta(coordTarget, deviceID)
	run.mu.Lock()
	if run.cancelled || run.finishing || (run.kind != state.TaskKindDesktop && run.kind != state.TaskKindWorker && run.kind != state.TaskKindRoutine) {
		run.mu.Unlock()
		return nil, false
	}
	handle := h.desktop.StartTakeoverWithMeta(desktop.TakeoverRequest{
		Target:       coordTarget,
		TargetName:   targetName,
		BotID:        botID,
		BotName:      botName,
		TaskID:       tid,
		DeviceID:     resolvedDeviceID,
		OriginHostID: h.HostID(),
		Reason:       reason,
		App:          app,
	})
	run.pendingTakeover = handle
	run.mu.Unlock()
	h.NotifyTaskTakeoverStarted(tid, coordTarget)
	return handle, true
}
func (h *Hub) BeginBotTakeover(botID, coordTarget, botName, reason, app, deviceID string) (*desktop.TakeoverHandle, bool) {
	if h == nil || h.desktop == nil {
		return nil, false
	}
	bid := strings.TrimSpace(botID)
	if bid == "" {
		return nil, false
	}
	if _, ok := h.GetBot(bid); !ok {
		return nil, false
	}
	resolvedDeviceID, targetName := h.normalizeTakeoverMeta(coordTarget, deviceID)
	handle := h.desktop.StartTakeoverWithMeta(desktop.TakeoverRequest{
		Target:       coordTarget,
		TargetName:   targetName,
		BotID:        bid,
		BotName:      botName,
		DeviceID:     resolvedDeviceID,
		OriginHostID: h.HostID(),
		Reason:       reason,
		App:          app,
	})
	if watched := func() {
		baseCtx := h.bgCtx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		select {
		case res, ok := <-handle.ResultCh:
			if !ok || res.Replaced || res.Revoked {
				return
			}
			prompt := buildMainBotTakeoverResumePrompt(handle.Req.Target, handle.Req.Reason, res.Note)
			_, _ = h.Send(baseCtx, bid, prompt, SendOptions{Source: "system:takeover"})
		case <-baseCtx.Done():
		}
	}; !h.GoBackground(watched) {
		h.desktop.CancelTakeoversByBot(bid)
		return nil, false
	}
	h.MarkBotUserOutbound(bid)
	return handle, true
}
func (h *Hub) matchTakeoverCandidate(items []desktop.TakeoverRequest, callerBotID, takeoverID, taskID string, allowAnyBot bool) (desktop.TakeoverRequest, error) {
	takeoverID = strings.TrimSpace(takeoverID)
	taskID = strings.TrimSpace(taskID)
	callerBotID = strings.TrimSpace(callerBotID)
	var matched []desktop.TakeoverRequest
	switch {
	case takeoverID != "":
		for _, it := range items {
			if it.ID == takeoverID {
				matched = append(matched, it)
			}
		}
	case taskID != "":
		for _, it := range items {
			if it.TaskID == taskID {
				matched = append(matched, it)
			}
		}
	default:
		if callerBotID != "" {
			for _, it := range items {
				if it.BotID == callerBotID {
					matched = append(matched, it)
				}
			}
			if len(matched) == 0 && allowAnyBot {
				matched = append(matched, items...)
			}
		} else {
			matched = append(matched, items...)
		}
	}
	if len(matched) == 0 {
		return desktop.TakeoverRequest{}, ErrTakeoverNotFound
	}
	if len(matched) > 1 {
		return desktop.TakeoverRequest{}, ErrTakeoverAmbiguous
	}
	cand := matched[0]
	if !allowAnyBot && callerBotID != "" && cand.BotID != "" && cand.BotID != callerBotID {
		return desktop.TakeoverRequest{}, ErrTakeoverForbidden
	}
	return cand, nil
}
func (h *Hub) MatchRemoteTakeoverForRevoke(callerBotID, takeoverID, taskID string, allowAnyBot bool) (desktop.TakeoverRequest, string, error) {
	if h == nil {
		return desktop.TakeoverRequest{}, "", ErrTakeoverNotFound
	}
	if !allowAnyBot && callerBotID != "" && h.IsPrimaryBot(callerBotID) {
		allowAnyBot = true
	}
	all := h.ListTakeovers()
	localIDs := map[string]bool{}
	if h.desktop != nil {
		for _, it := range h.desktop.ListTakeovers() {
			localIDs[it.ID] = true
		}
	}
	var remoteOnly []desktop.TakeoverRequest
	for _, it := range all {
		if !localIDs[it.ID] {
			remoteOnly = append(remoteOnly, it)
		}
	}
	cand, err := h.matchTakeoverCandidate(remoteOnly, callerBotID, takeoverID, taskID, allowAnyBot)
	if err != nil {
		return desktop.TakeoverRequest{}, "", err
	}
	origin := strings.TrimSpace(cand.OriginHostID)
	if origin == "" {
		if foundOrigin, ok := h.LookupRemoteTakeoverOrigin(cmp.Or(cand.ID, cand.TaskID, cand.BotID)); ok {
			origin = foundOrigin
		}
	}
	if origin == "" {
		return desktop.TakeoverRequest{}, "", ErrTakeoverNotFound
	}
	return cand, origin, nil
}
func (h *Hub) RevokeTakeoverAndRedirect(_ context.Context, callerBotID, takeoverID, taskID, instruction string) (TakeoverRevokeResult, error) {
	if h == nil || h.desktop == nil {
		return TakeoverRevokeResult{}, ErrTakeoverNotFound
	}
	callerBotID = strings.TrimSpace(callerBotID)
	takeoverID = strings.TrimSpace(takeoverID)
	taskID = strings.TrimSpace(taskID)
	instruction = strings.TrimSpace(instruction)
	allowAnyBot := callerBotID == "" || h.IsPrimaryBot(callerBotID)
	if taskID != "" && instruction == "" {
		return TakeoverRevokeResult{}, ErrTakeoverInstructionRequired
	}
	cand, err := h.matchTakeoverCandidate(h.desktop.ListTakeovers(), callerBotID, takeoverID, taskID, allowAnyBot)
	if err != nil {
		return TakeoverRevokeResult{}, err
	}
	if cand.TaskID != "" && instruction == "" {
		return TakeoverRevokeResult{}, ErrTakeoverInstructionRequired
	}
	var revoked desktop.TakeoverRequest
	var ok bool
	if cand.TaskID != "" {
		revoked, ok = h.desktop.RevokeTakeoverByTask(cand.TaskID, instruction)
	} else {
		var list []desktop.TakeoverRequest
		list, ok = h.desktop.RevokeTakeover(cand.ID, instruction)
		if ok && len(list) > 0 {
			revoked = list[0]
		}
	}
	if !ok {
		return TakeoverRevokeResult{}, ErrTakeoverNotFound
	}
	items := h.ListTakeovers()
	if items == nil {
		items = []desktop.TakeoverRequest{}
	}
	return TakeoverRevokeResult{
		OK:         true,
		Revoked:    true,
		TakeoverID: revoked.ID,
		TaskID:     revoked.TaskID,
		BotID:      revoked.BotID,
		Target:     revoked.Target,
		TargetName: revoked.TargetName,
		Redirected: revoked.TaskID != "",
		Items:      items,
	}, nil
}
func buildMainBotTakeoverResumePrompt(target, reason, note string) string {
	var lines []string
	if lines = append(lines, "[Human Takeover Completed]"); strings.TrimSpace(target) != "" {
		lines = append(lines, fmt.Sprintf("Target desktop: %s", strings.TrimSpace(target)))
	}
	if strings.TrimSpace(reason) != "" {
		lines = append(lines, fmt.Sprintf("Requested reason: %s", strings.TrimSpace(reason)))
	}
	if strings.TrimSpace(note) != "" {
		lines = append(lines, fmt.Sprintf("User note: %s", strings.TrimSpace(note)))
	}
	lines = append(lines, "The human user has finished the manual step and clicked 'Done & Resume AI'. Inspect the current state and continue your task.")
	return strings.Join(lines, "\n")
}
func buildTaskTakeoverResumePrompt(task state.BotTask, target, reason, note string) string {
	if task.Kind == state.TaskKindDesktop {
		var parts []string
		if orig := strings.TrimSpace(task.Prompt); orig != "" {
			parts = append(parts, orig)
		}
		if prevOut := strings.TrimSpace(task.Output); prevOut != "" {
			parts = append(parts, "[Progress Before Human Takeover]\n"+truncateRunes(prevOut, 2000))
		}
		var resumeLines []string
		if resumeLines = append(resumeLines, "[Human Takeover Completed]"); strings.TrimSpace(target) != "" {
			resumeLines = append(resumeLines, fmt.Sprintf("Target desktop: %s", strings.TrimSpace(target)))
		}
		if strings.TrimSpace(reason) != "" {
			resumeLines = append(resumeLines, fmt.Sprintf("Requested reason: %s", strings.TrimSpace(reason)))
		}
		if strings.TrimSpace(note) != "" {
			resumeLines = append(resumeLines, fmt.Sprintf("User note: %s", strings.TrimSpace(note)))
		}
		resumeLines = append(resumeLines, "The human user has completed the requested manual step and clicked 'Done & Resume AI'. Inspect the current screen/browser state and continue completing the goal above.")
		parts = append(parts, strings.Join(resumeLines, "\n"))
		return strings.Join(parts, "\n\n")
	}
	var lines []string
	if lines = append(lines, "[Human Takeover Completed]"); strings.TrimSpace(target) != "" {
		lines = append(lines, fmt.Sprintf("Target desktop: %s", strings.TrimSpace(target)))
	}
	if strings.TrimSpace(reason) != "" {
		lines = append(lines, fmt.Sprintf("Requested reason: %s", strings.TrimSpace(reason)))
	}
	if strings.TrimSpace(note) != "" {
		lines = append(lines, fmt.Sprintf("User note: %s", strings.TrimSpace(note)))
	}
	lines = append(lines, "The human user has completed the requested manual step and clicked 'Done & Resume AI'. Inspect the current state and continue.")
	return strings.Join(lines, "\n")
}
func buildTaskTakeoverRevokedRedirectPrompt(task state.BotTask, target, reason, instruction string) string {
	var redirectLines []string
	redirectLines = append(redirectLines, "[Manual Takeover Revoked — Redirect Instruction]")
	if strings.TrimSpace(target) != "" {
		redirectLines = append(redirectLines, fmt.Sprintf("Target desktop: %s", strings.TrimSpace(target)))
	}
	if strings.TrimSpace(reason) != "" {
		redirectLines = append(redirectLines, fmt.Sprintf("Previous takeover reason: %s", strings.TrimSpace(reason)))
	}
	if strings.TrimSpace(instruction) != "" {
		redirectLines = append(redirectLines, fmt.Sprintf("New instruction: %s", strings.TrimSpace(instruction)))
	}
	redirectLines = append(redirectLines, "Manual takeover was revoked by the user/coordinator. Do NOT restart or close the current browser/app session; inspect the current page/state and continue directly following the new instruction above.")
	if task.Kind == state.TaskKindDesktop {
		var parts []string
		if orig := strings.TrimSpace(task.Prompt); orig != "" {
			parts = append(parts, orig)
		}
		if prevOut := strings.TrimSpace(task.Output); prevOut != "" {
			parts = append(parts, "[Progress Before Takeover Revoked]\n"+truncateRunes(prevOut, 2000))
		}
		parts = append(parts, strings.Join(redirectLines, "\n"))
		return strings.Join(parts, "\n\n")
	}
	return strings.Join(redirectLines, "\n")
}
func buildDesktopFollowUpPrompt(task state.BotTask, userFollowUp string, hasAttachments bool) string {
	var parts []string
	if orig := strings.TrimSpace(task.Prompt); orig != "" {
		parts = append(parts, orig)
	}
	if prevOut := strings.TrimSpace(task.Output); prevOut != "" {
		parts = append(parts, "[Progress So Far]\n"+truncateRunes(prevOut, 2000))
	}
	var followLines []string
	followLines = append(followLines, "[User Follow-Up Instruction]")
	if msg := strings.TrimSpace(userFollowUp); msg != "" {
		followLines = append(followLines, msg)
	} else if hasAttachments {
		followLines = append(followLines, "The user attached new image/file(s) for you to inspect.")
	}
	followLines = append(followLines, "Incorporate this user instruction/feedback, inspect the current screen/browser state, and continue completing the goal above.")
	parts = append(parts, strings.Join(followLines, "\n"))
	return strings.Join(parts, "\n\n")
}
func (h *Hub) waitTaskTakeoverResume(ctx context.Context, run *activeTaskRun, task *state.BotTask, pending *desktop.TakeoverHandle) (string, string, string, bool, bool) {
	if h == nil || pending == nil || task == nil {
		return "", "", "", false, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if run != nil && run.req.ManagedDelivery {
		resumeLaneTimeout := h.pauseBotLaneTurnTimeout(task.BotID)
		defer resumeLaneTimeout()
	}
	cur := pending
	for {
		if isRemoteAgentTask(task.Kind, task.DeviceID) {
			h.markRemoteBridgeIdle(task.ID)
		}
		select {
		case res, ok := <-cur.ResultCh:
			if !ok {
				if h.desktop != nil {
					h.desktop.CancelTakeoversByTask(task.ID)
				}
				if h.store != nil {
					_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventTakeover, map[string]any{"target": cur.Req.Target, "state": "cancelled"})
				}
				return "", "", "", false, false
			}
			if res.Replaced {
				next := run.takePendingTakeover()
				if next == nil {
					return "", "", "", false, false
				}
				cur = next
				continue
			}
			eventState := "resolved"
			if res.Revoked {
				eventState = "revoked"
			}
			if h.store != nil {
				_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventTakeover, map[string]any{"target": cur.Req.Target, "state": eventState, "note": res.Note})
			}
			h.NotifyTaskTakeoverEnded(task.ID)
			return res.Note, cur.Req.Target, cur.Req.Reason, res.Revoked, true
		case <-ctx.Done():
			if h.desktop != nil {
				h.desktop.CancelTakeoversByTask(task.ID)
			}
			return "", "", "", false, false
		}
	}
}

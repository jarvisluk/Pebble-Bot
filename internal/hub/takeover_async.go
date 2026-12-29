package hub

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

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
	run.mu.Lock()
	if run.cancelled || run.finishing || (run.kind != state.TaskKindDesktop && run.kind != state.TaskKindWorker && run.kind != state.TaskKindRoutine) {
		run.mu.Unlock()
		return nil, false
	}
	handle := h.desktop.StartTakeover(coordTarget, botID, botName, reason, app, tid, deviceID, h.HostID())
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
	handle := h.desktop.StartTakeover(coordTarget, bid, botName, reason, app, "", deviceID, h.HostID())
	if watched := func() {
		baseCtx := h.bgCtx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		select {
		case res, ok := <-handle.ResultCh:
			if !ok || res.Replaced {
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
func (h *Hub) waitTaskTakeoverResume(ctx context.Context, run *activeTaskRun, task *state.BotTask, pending *desktop.TakeoverHandle) (string, string, string, bool) {
	if h == nil || pending == nil || task == nil {
		return "", "", "", false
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
				return "", "", "", false
			}
			if res.Replaced {
				next := run.takePendingTakeover()
				if next == nil {
					return "", "", "", false
				}
				cur = next
				continue
			}
			if h.store != nil {
				_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventTakeover, map[string]any{"target": cur.Req.Target, "state": "resolved", "note": res.Note})
			}
			h.NotifyTaskTakeoverEnded(task.ID)
			return res.Note, cur.Req.Target, cur.Req.Reason, true
		case <-ctx.Done():
			if h.desktop != nil {
				h.desktop.CancelTakeoversByTask(task.ID)
			}
			return "", "", "", false
		}
	}
}

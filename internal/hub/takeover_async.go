package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jarvisluk/pebble-kit/mesh"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const CardCodeTakeoverProgress = "takeover_progress"

type activeTakeoverCard struct {
	cardID         string
	botID          string
	taskID         string
	taskRequestSeq int
	createdAt      time.Time
	inFlight       bool
}

type takeoverCardResolution struct {
	status        string
	actionID      string
	resolvedLabel string
	summary       string
}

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
func (r *activeTaskRun) extendActiveTurn(extra time.Duration) {
	if r == nil || extra <= 0 {
		return
	}
	r.mu.Lock()
	g := r.activePauseGroup
	r.mu.Unlock()
	if g != nil {
		g.Extend(extra)
	}
}
func (h *Hub) extendRunnerRunTimeout(runID string, extra time.Duration) {
	runID = strings.TrimSpace(runID)
	if h == nil || runID == "" || extra <= 0 {
		return
	}
	rc := h.RunnerClient()
	if rc == nil {
		return
	}
	eCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_ = rc.ExtendRunTimeout(eCtx, runID, extra)
	cancel()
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
	h.supersedeTakeoverCards(botID, tid)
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
	h.appendTakeoverProgressCard(handle.Req)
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
	h.supersedeTakeoverCards(bid, "")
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
			if !ok {
				h.MarkTakeoverCardCancelled(handle.ID)
				return
			}
			if res.Replaced {
				h.MarkTakeoverCardSuperseded(handle.ID)
				return
			}
			if res.Revoked {
				h.MarkTakeoverCardRevoked(handle.ID)
				return
			}
			h.MarkTakeoverCardResolved(handle.ID)
			prompt := buildMainBotTakeoverResumePrompt(handle.Req.Target, handle.Req.Reason, res.Note)
			_, _ = h.Send(baseCtx, bid, prompt, SendOptions{Source: "system:takeover"})
		case <-baseCtx.Done():
			h.MarkTakeoverCardCancelled(handle.ID)
		}
	}; !h.GoBackground(watched) {
		h.desktop.CancelTakeoversByBot(bid)
		return nil, false
	}
	h.appendTakeoverProgressCard(handle.Req)
	h.MarkBotUserOutbound(bid)
	return handle, true
}
func (h *Hub) StartSyncTakeover(req desktop.TakeoverRequest) *desktop.TakeoverHandle {
	if h == nil || h.desktop == nil {
		return nil
	}
	h.supersedeTakeoverCards(req.BotID, req.TaskID)
	handle := h.desktop.StartTakeoverWithMeta(req)
	h.appendTakeoverProgressCard(handle.Req)
	return handle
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
	h.setTakeoverCardsInFlight([]string{cand.ID}, true)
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
		h.setTakeoverCardsInFlight([]string{cand.ID}, false)
		return TakeoverRevokeResult{}, ErrTakeoverNotFound
	}
	h.MarkTakeoverCardRevoked(revoked.ID)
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
	hasSession := strings.TrimSpace(task.RuntimeSessionID) != ""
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
	if hasSession {
		resumeLines = append(resumeLines, "The human user has completed the requested manual step and clicked 'Done & Resume AI'. Your previous session context and any already-fetched Vault credentials or temp files remain intact — do NOT re-fetch credentials or restart from step 1 unless the current page explicitly rejects them. Inspect the current screen/browser state and continue.")
		return strings.Join(resumeLines, "\n")
	}
	if task.Kind == state.TaskKindDesktop {
		var parts []string
		if orig := strings.TrimSpace(task.Prompt); orig != "" {
			parts = append(parts, orig)
		}
		if prevOut := strings.TrimSpace(task.Output); prevOut != "" {
			parts = append(parts, "[Progress Before Human Takeover]\n"+truncateRunes(prevOut, 2000))
		}
		resumeLines = append(resumeLines, "The human user has completed the requested manual step and clicked 'Done & Resume AI'. Inspect the current screen/browser state and continue completing the goal above.")
		parts = append(parts, strings.Join(resumeLines, "\n"))
		return strings.Join(parts, "\n\n")
	}
	resumeLines = append(resumeLines, "The human user has completed the requested manual step and clicked 'Done & Resume AI'. Inspect the current state and continue.")
	return strings.Join(resumeLines, "\n")
}
func buildTaskTakeoverRevokedRedirectPrompt(task state.BotTask, target, reason, instruction string) string {
	hasSession := strings.TrimSpace(task.RuntimeSessionID) != ""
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
	if hasSession {
		redirectLines = append(redirectLines, "Manual takeover was revoked by the user/coordinator. Your previous session context and any already-fetched Vault credentials or temp files remain intact — do NOT re-fetch credentials, restart from step 1, or close the current browser/app session unless the current page explicitly rejects them. Inspect the current page/state and continue directly following the new instruction above.")
		return strings.Join(redirectLines, "\n")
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
	hasSession := strings.TrimSpace(task.RuntimeSessionID) != ""
	var followLines []string
	followLines = append(followLines, "[User Follow-Up Instruction]")
	if msg := strings.TrimSpace(userFollowUp); msg != "" {
		followLines = append(followLines, msg)
	} else if hasAttachments {
		followLines = append(followLines, "The user attached new image/file(s) for you to inspect.")
	}
	if hasSession {
		followLines = append(followLines, "Your previous session context and any already-fetched Vault credentials or temp files remain intact — do NOT re-fetch credentials or restart from step 1 unless the current page explicitly rejects them. Incorporate this user instruction/feedback, inspect the current screen/browser state, and continue.")
		return strings.Join(followLines, "\n")
	}
	var parts []string
	if orig := strings.TrimSpace(task.Prompt); orig != "" {
		parts = append(parts, orig)
	}
	if prevOut := strings.TrimSpace(task.Output); prevOut != "" {
		parts = append(parts, "[Progress So Far]\n"+truncateRunes(prevOut, 2000))
	}
	followLines = append(followLines, "Incorporate this user instruction/feedback, inspect the current screen/browser state, and continue completing the goal above.")
	parts = append(parts, strings.Join(followLines, "\n"))
	return strings.Join(parts, "\n\n")
}
func (h *Hub) waitTaskTakeoverResume(ctx context.Context, run *activeTaskRun, task *state.BotTask, pending *desktop.TakeoverHandle) (string, string, string, bool, interactiveAbortReason, bool) {
	if h == nil || pending == nil || task == nil {
		return "", "", "", false, interactiveAbortReason{}, false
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
		if h.isRemoteBrainTask(task) {
			h.markRemoteBridgeIdle(task.ID)
		}
		select {
		case res, ok := <-cur.ResultCh:
			if !ok {
				isExited := ctx.Err() == nil && (run == nil || !run.isCancelled())
				eventState := "cancelled"
				abort := interactiveAbortReason{}
				if isExited {
					eventState = "exited"
					h.MarkTakeoverCardExited(cur.ID)
					abort = interactiveAbortReason{
						code:    state.TaskReasonTakeoverExited,
						message: "Takeover exited before completion",
					}
				} else {
					h.MarkTakeoverCardCancelled(cur.ID)
				}
				if h.desktop != nil {
					h.desktop.CancelTakeoversByTask(task.ID)
				}
				if h.store != nil {
					ev := map[string]any{"target": cur.Req.Target, "state": eventState}
					if isExited {
						ev["reason"] = "exited"
					}
					_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventTakeover, ev)
				}
				return "", "", "", false, abort, false
			}
			if res.Replaced {
				h.MarkTakeoverCardSuperseded(cur.ID)
				next := run.takePendingTakeover()
				if next == nil {
					return "", "", "", false, interactiveAbortReason{
						code:    state.TaskReasonTakeoverExited,
						message: "Takeover ended before replacement was ready",
					}, false
				}
				cur = next
				continue
			}
			eventState := "resolved"
			if res.Revoked {
				eventState = "revoked"
				h.MarkTakeoverCardRevoked(cur.ID)
			} else {
				h.MarkTakeoverCardResolved(cur.ID)
			}
			if h.store != nil {
				_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventTakeover, map[string]any{"target": cur.Req.Target, "state": eventState, "note": res.Note})
			}
			h.NotifyTaskTakeoverEnded(task.ID)
			return res.Note, cur.Req.Target, cur.Req.Reason, res.Revoked, interactiveAbortReason{}, true
		case <-ctx.Done():
			h.MarkTakeoverCardCancelled(cur.ID)
			if h.desktop != nil {
				h.desktop.CancelTakeoversByTask(task.ID)
			}
			return "", "", "", false, interactiveAbortReason{}, false
		}
	}
}

func (h *Hub) SetRemoteTakeoverResolveHook(fn func(ctx context.Context, originHost, takeoverID string, cancelled bool, note string) error) {
	if h == nil {
		return
	}
	h.remoteTakeoverHookMu.Lock()
	h.remoteTakeoverHook = fn
	h.remoteTakeoverHookMu.Unlock()
}

func (h *Hub) recordSettledTakeoverLocked(takeoverID string, res takeoverCardResolution) {
	if takeoverID == "" {
		return
	}
	if h.settledTakeoverCards == nil {
		h.settledTakeoverCards = make(map[string]takeoverCardResolution)
	}
	if len(h.settledTakeoverCards) >= 128 {
		for k := range h.settledTakeoverCards {
			delete(h.settledTakeoverCards, k)
			if len(h.settledTakeoverCards) < 96 {
				break
			}
		}
	}
	h.settledTakeoverCards[takeoverID] = res
}

func (h *Hub) setTakeoverCardsInFlight(ids []string, inFlight bool) {
	if h == nil || len(ids) == 0 {
		return
	}
	h.takeoverCardsMu.Lock()
	for _, id := range ids {
		if entry := h.activeTakeoverCards[id]; entry != nil {
			entry.inFlight = inFlight
		}
	}
	h.takeoverCardsMu.Unlock()
}

func (h *Hub) supersedeTakeoverCards(botID, taskID string) {
	if h == nil {
		return
	}
	botID = strings.TrimSpace(botID)
	taskID = strings.TrimSpace(taskID)
	var supersededCardIDs []string
	res := takeoverCardResolution{
		status:        state.ChatCardStatusDismissed,
		actionID:      "superseded",
		resolvedLabel: "Replaced by newer takeover",
		summary:       "Replaced by newer takeover",
	}
	h.takeoverCardsMu.Lock()
	for tid, entry := range h.activeTakeoverCards {
		if entry == nil {
			continue
		}
		sameTask := taskID != "" && entry.taskID == taskID
		sameUntaggedBot := taskID == "" && entry.taskID == "" && botID != "" && entry.botID == botID
		if sameTask || sameUntaggedBot {
			supersededCardIDs = append(supersededCardIDs, entry.cardID)
			delete(h.activeTakeoverCards, tid)
			h.recordSettledTakeoverLocked(tid, res)
		}
	}
	h.takeoverCardsMu.Unlock()
	for _, cardID := range supersededCardIDs {
		h.resolveTakeoverCardMessage(cardID, res.status, res.actionID, res.resolvedLabel, res.summary, true)
	}
}

func (h *Hub) appendTakeoverProgressCard(req desktop.TakeoverRequest) {
	if h == nil || h.store == nil {
		return
	}
	takeoverID := strings.TrimSpace(req.ID)
	botID := strings.TrimSpace(req.BotID)
	if takeoverID == "" || botID == "" {
		return
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	var botCfg config.BotConfig
	if ok && lane != nil {
		botCfg = lane.bot
	}
	h.lanesMu.RUnlock()
	if !ok {
		return
	}
	lane.turnMu.Lock()
	sessID, turn := lane.activeSessionID, lane.activeTurn
	lane.turnMu.Unlock()
	if sessID == "" {
		if sess, err := h.store.EnsureActiveSession(botID, botCfg.Harness, botCfg.Model); err == nil {
			h.onActiveSessionEnsured(botID, sess, botCfg.Harness, botCfg.Model)
			sessID, turn = sess.ID, sess.TurnCount
		}
	}
	targetName := cmp.Or(strings.TrimSpace(req.TargetName), strings.TrimSpace(req.Target))
	taskID := strings.TrimSpace(req.TaskID)
	var taskAlias, taskTitle, rippleID string
	taskReqSeq := 0
	if taskID != "" {
		taskAlias, taskTitle, rippleID = h.lookupTaskAttribution(taskID)
		taskReqSeq = h.nextTaskInteractionSeq(taskID)
	}
	fields := make([]state.ChatCardField, 0, 4)
	if targetName != "" {
		fields = append(fields, state.ChatCardField{Label: "Device", Value: targetName})
	}
	if taskID != "" {
		taskLabel := strings.TrimSpace(taskTitle)
		if taskLabel == "" && taskAlias != "" {
			taskLabel = "@" + strings.TrimPrefix(taskAlias, "@")
		}
		if taskLabel == "" {
			taskLabel = taskID
		}
		fields = append(fields, state.ChatCardField{Label: "Task", Value: taskLabel})
		if taskReqSeq > 0 {
			fields = append(fields, state.ChatCardField{Label: "Request", Value: fmt.Sprintf("#%d for this task", taskReqSeq)})
		}
	}
	if app := strings.TrimSpace(req.App); app != "" {
		fields = append(fields, state.ChatCardField{Label: "App", Value: app})
	}
	cardTarget := strings.TrimSpace(req.Target)
	if origin := strings.TrimSpace(req.OriginHostID); origin != "" && cardTarget != "" {
		if spec := desktop.ParseTarget(cardTarget); spec.IsLocalFor(origin) && spec.IsVirtualSlot() {
			cardTarget = desktop.CanonicalTarget(cardTarget, origin)
		}
	}
	cardID := "tko_" + takeoverID
	card := state.ChatCard{
		ID:          cardID,
		Kind:        "confirm",
		Code:        CardCodeTakeoverProgress,
		Badge:       targetName,
		Title:       "Human takeover required",
		Description: req.Reason,
		Fields:      fields,
		Actions: []state.ChatCardAction{
			{
				ID:    "open_desktop",
				Label: "Take over",
				Style: "primary",
				Kind:  "takeover_open_desktop",
				Payload: map[string]any{
					"target":       cardTarget,
					"deviceId":     req.DeviceID,
					"originHostId": req.OriginHostID,
					"botId":        botID,
					"takeoverId":   takeoverID,
					"taskId":       taskID,
				},
			},
			{
				ID:      "resolve",
				Label:   "Continue",
				Style:   "secondary",
				Kind:    "takeover_resolve",
				Payload: map[string]any{"takeoverId": takeoverID},
			},
			{
				ID:      "cancel",
				Label:   "Cancel",
				Style:   "danger",
				Kind:    "takeover_cancel",
				Payload: map[string]any{"takeoverId": takeoverID},
			},
		},
		Status:         state.ChatCardStatusPending,
		WakeOnResolve:  false,
		TaskID:         taskID,
		TaskAlias:      taskAlias,
		TaskTitle:      taskTitle,
		TaskRequestSeq: taskReqSeq,
		RippleID:       rippleID,
	}
	createdAt := h.now().UTC()
	if h.nowFunc.Load() == nil {
		if parsed := parseCreatedAtOrZero(req.CreatedAt); !parsed.IsZero() {
			createdAt = parsed
		}
	}
	h.takeoverCardsMu.Lock()
	settled, alreadySettled := h.settledTakeoverCards[takeoverID]
	if alreadySettled {
		card.Status = settled.status
		card.ResolvedActionID = settled.actionID
		card.ResolvedLabel = settled.resolvedLabel
		card.ResultSummary = settled.summary
		card.ResolvedAt = h.now().UTC().Format(time.RFC3339)
	} else {
		if h.activeTakeoverCards == nil {
			h.activeTakeoverCards = make(map[string]*activeTakeoverCard)
		}
		h.activeTakeoverCards[takeoverID] = &activeTakeoverCard{
			cardID:         cardID,
			botID:          botID,
			taskID:         taskID,
			taskRequestSeq: taskReqSeq,
			createdAt:      createdAt,
		}
	}
	h.takeoverCardsMu.Unlock()
	msg := state.ChatMessage{
		ID:        cardID,
		BotID:     botID,
		SessionID: sessID,
		Turn:      turn,
		Role:      "card",
		From:      "bot:" + botID,
		Text:      formatCardFallbackText(card),
		Card:      &card,
	}
	h.appendBoundaryMessageAndCheckpointWithPushAlert(botID, msg, true)
	if !alreadySettled {
		h.takeoverCardsMu.Lock()
		postSettled, nowSettled := h.settledTakeoverCards[takeoverID]
		h.takeoverCardsMu.Unlock()
		if nowSettled {
			h.resolveTakeoverCardMessage(cardID, postSettled.status, postSettled.actionID, postSettled.resolvedLabel, postSettled.summary, postSettled.actionID != "cancelled")
		}
	}
}

func (h *Hub) resolveTakeoverCardMessage(cardID, nextStatus, actionID, resolvedLabel, summary string, allowOverrideCancelled bool) {
	if h == nil || h.store == nil {
		return
	}
	cardID = strings.TrimSpace(cardID)
	if cardID == "" {
		return
	}
	if !allowOverrideCancelled {
		h.resolveTaskSystemCard(cardID, nextStatus, actionID, resolvedLabel, summary)
		return
	}
	msg, found, err := h.store.GetMessageByUID(cardID)
	if err != nil || !found || msg.Role != "card" || msg.Card == nil {
		return
	}
	card := *msg.Card
	if card.Status == state.ChatCardStatusConfirmed || card.Status == state.ChatCardStatusDismissed {
		if card.ResolvedActionID != "cancelled" {
			return
		}
	}
	card.Status = nextStatus
	card.ResolvedActionID = actionID
	card.ResolvedLabel = resolvedLabel
	card.ResultSummary = summary
	card.ErrorText = ""
	card.ResolvedAt = h.now().UTC().Format(time.RFC3339)
	if updated, ok, uerr := h.store.UpdateMessageCardWithBase(msg, card); uerr == nil && ok {
		h.publishUpdatedMessage(updated)
	}
}

func (h *Hub) markTakeoverCardTransition(takeoverID string, res takeoverCardResolution, allowOverrideCancelled bool) {
	if h == nil {
		return
	}
	takeoverID = strings.TrimSpace(takeoverID)
	if takeoverID == "" {
		return
	}
	cardID := "tko_" + takeoverID
	h.takeoverCardsMu.Lock()
	if entry := h.activeTakeoverCards[takeoverID]; entry != nil {
		cardID = entry.cardID
		delete(h.activeTakeoverCards, takeoverID)
	}
	if prev, hasPrev := h.settledTakeoverCards[takeoverID]; !hasPrev || (allowOverrideCancelled && prev.actionID == "cancelled") {
		h.recordSettledTakeoverLocked(takeoverID, res)
	}
	h.takeoverCardsMu.Unlock()
	h.resolveTakeoverCardMessage(cardID, res.status, res.actionID, res.resolvedLabel, res.summary, allowOverrideCancelled)
}

func (h *Hub) MarkTakeoverCardResolved(takeoverID string) {
	h.markTakeoverCardTransition(takeoverID, takeoverCardResolution{
		status:        state.ChatCardStatusConfirmed,
		actionID:      "resolved",
		resolvedLabel: "Continued",
		summary:       "Continued",
	}, true)
}

func (h *Hub) MarkTakeoverCardRevoked(takeoverID string) {
	h.markTakeoverCardTransition(takeoverID, takeoverCardResolution{
		status:        state.ChatCardStatusDismissed,
		actionID:      "revoked",
		resolvedLabel: "Revoked",
		summary:       "Revoked",
	}, true)
}

func (h *Hub) MarkTakeoverCardSuperseded(takeoverID string) {
	h.markTakeoverCardTransition(takeoverID, takeoverCardResolution{
		status:        state.ChatCardStatusDismissed,
		actionID:      "superseded",
		resolvedLabel: "Replaced by newer takeover",
		summary:       "Replaced by newer takeover",
	}, true)
}

func (h *Hub) MarkTakeoverCardCancelled(takeoverID string) {
	h.markTakeoverCardTransition(takeoverID, takeoverCardResolution{
		status:        state.ChatCardStatusDismissed,
		actionID:      "cancelled",
		resolvedLabel: "Cancelled",
		summary:       "Cancelled",
	}, false)
}

func (h *Hub) MarkTakeoverCardExited(takeoverID string) {
	h.markTakeoverCardTransition(takeoverID, takeoverCardResolution{
		status:        state.ChatCardStatusDismissed,
		actionID:      state.CardResolveReasonExited,
		resolvedLabel: "Exited",
		summary:       "Takeover exited before completion",
	}, false)
}

func (h *Hub) reconcileActiveTakeoverCards(items []desktop.TakeoverRequest) {
	if h == nil {
		return
	}
	activeSet := make(map[string]bool, len(items))
	for _, it := range items {
		if id := strings.TrimSpace(it.ID); id != "" {
			activeSet[id] = true
		}
	}
	cancelRes := takeoverCardResolution{
		status:        state.ChatCardStatusDismissed,
		actionID:      "cancelled",
		resolvedLabel: "Cancelled",
		summary:       "Cancelled",
	}
	var vanished []string
	h.takeoverCardsMu.Lock()
	for tid, entry := range h.activeTakeoverCards {
		if entry == nil || entry.inFlight || activeSet[tid] {
			continue
		}
		vanished = append(vanished, entry.cardID)
		delete(h.activeTakeoverCards, tid)
		if _, hasPrev := h.settledTakeoverCards[tid]; !hasPrev {
			h.recordSettledTakeoverLocked(tid, cancelRes)
		}
	}
	h.takeoverCardsMu.Unlock()
	for _, cardID := range vanished {
		h.resolveTaskSystemCard(cardID, cancelRes.status, cancelRes.actionID, cancelRes.resolvedLabel, cancelRes.summary)
	}
}

func (h *Hub) matchLocalTakeoversByKey(key string) []desktop.TakeoverRequest {
	if h == nil || h.desktop == nil {
		return nil
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	items := h.desktop.ListTakeovers()
	var matched []desktop.TakeoverRequest
	for _, it := range items {
		if it.ID == key {
			matched = append(matched, it)
		}
	}
	if len(matched) == 0 {
		for _, it := range items {
			if it.BotID == key {
				matched = append(matched, it)
			}
		}
	}
	return matched
}

func (h *Hub) ResolveLocalTakeover(key, note string) bool {
	if h == nil || h.desktop == nil {
		return false
	}
	matched := h.matchLocalTakeoversByKey(key)
	ids := make([]string, 0, len(matched))
	for _, it := range matched {
		if it.ID != "" {
			ids = append(ids, it.ID)
		}
	}
	h.setTakeoverCardsInFlight(ids, true)
	if !h.desktop.ResolveTakeover(key, note) {
		h.setTakeoverCardsInFlight(ids, false)
		return false
	}
	for _, id := range ids {
		h.MarkTakeoverCardResolved(id)
	}
	return true
}

func (h *Hub) CancelLocalTakeover(key string) bool {
	if h == nil || h.desktop == nil {
		return false
	}
	matched := h.matchLocalTakeoversByKey(key)
	if len(matched) == 0 {
		return false
	}
	ids := make([]string, 0, len(matched))
	for _, it := range matched {
		if it.ID != "" {
			ids = append(ids, it.ID)
		}
	}
	h.setTakeoverCardsInFlight(ids, true)
	for _, it := range matched {
		if tid := strings.TrimSpace(it.TaskID); tid != "" {
			h.desktop.CancelTakeoversByTask(tid)
		} else if bid := strings.TrimSpace(it.BotID); bid != "" {
			h.desktop.CancelMainSessionTakeoversByBot(bid)
		} else if it.ID != "" {
			_, _ = h.desktop.RevokeTakeover(it.ID, "cancelled")
		}
	}
	for _, id := range ids {
		h.MarkTakeoverCardCancelled(id)
	}
	return true
}

func (h *Hub) resolveTakeoverFromCard(ctx context.Context, takeoverID, originHost, note string) error {
	if h == nil {
		return ErrTakeoverNotFound
	}
	takeoverID = strings.TrimSpace(takeoverID)
	if takeoverID == "" {
		return ErrTakeoverNotFound
	}
	if h.desktop != nil {
		if matched := h.matchLocalTakeoversByKey(takeoverID); len(matched) > 0 {
			res := takeoverCardResolution{
				status:        state.ChatCardStatusConfirmed,
				actionID:      "resolved",
				resolvedLabel: "Continued",
				summary:       "Continued",
			}
			h.takeoverCardsMu.Lock()
			delete(h.activeTakeoverCards, takeoverID)
			h.recordSettledTakeoverLocked(takeoverID, res)
			h.takeoverCardsMu.Unlock()
			if h.desktop.ResolveTakeover(takeoverID, note) {
				return nil
			}
		}
	}
	remoteOrigin := strings.TrimSpace(originHost)
	if foundOrigin, ok := h.LookupRemoteTakeoverOrigin(takeoverID); ok && foundOrigin != "" {
		remoteOrigin = foundOrigin
	}
	if remoteOrigin != "" && !strings.EqualFold(remoteOrigin, h.HostID()) {
		return h.forwardRemoteTakeoverAction(ctx, remoteOrigin, takeoverID, false, note)
	}
	return ErrTakeoverNotFound
}

func (h *Hub) cancelTakeoverFromCard(ctx context.Context, takeoverID, originHost string) error {
	if h == nil {
		return ErrTakeoverNotFound
	}
	takeoverID = strings.TrimSpace(takeoverID)
	if takeoverID == "" {
		return ErrTakeoverNotFound
	}
	if h.desktop != nil {
		if matched := h.matchLocalTakeoversByKey(takeoverID); len(matched) > 0 {
			res := takeoverCardResolution{
				status:        state.ChatCardStatusDismissed,
				actionID:      "cancelled",
				resolvedLabel: "Cancelled",
				summary:       "Cancelled",
			}
			h.takeoverCardsMu.Lock()
			delete(h.activeTakeoverCards, takeoverID)
			h.recordSettledTakeoverLocked(takeoverID, res)
			h.takeoverCardsMu.Unlock()
			for _, it := range matched {
				if tid := strings.TrimSpace(it.TaskID); tid != "" {
					h.desktop.CancelTakeoversByTask(tid)
				} else if bid := strings.TrimSpace(it.BotID); bid != "" {
					h.desktop.CancelMainSessionTakeoversByBot(bid)
				} else if it.ID != "" {
					_, _ = h.desktop.RevokeTakeover(it.ID, "cancelled")
				}
			}
			return nil
		}
	}
	remoteOrigin := strings.TrimSpace(originHost)
	if foundOrigin, ok := h.LookupRemoteTakeoverOrigin(takeoverID); ok && foundOrigin != "" {
		remoteOrigin = foundOrigin
	}
	if remoteOrigin != "" && !strings.EqualFold(remoteOrigin, h.HostID()) {
		return h.forwardRemoteTakeoverAction(ctx, remoteOrigin, takeoverID, true, "")
	}
	return ErrTakeoverNotFound
}

func (h *Hub) lookupSyncPeerForHost(originHost string) (config.SyncPeerConfig, bool) {
	originHost = strings.TrimSpace(originHost)
	if h == nil || originHost == "" {
		return config.SyncPeerConfig{}, false
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil || h.cfg.Sync == nil {
		return config.SyncPeerConfig{}, false
	}
	for _, sp := range h.cfg.Sync.Peers {
		if strings.EqualFold(strings.TrimSpace(sp.ID), originHost) {
			return sp, true
		}
	}
	return config.SyncPeerConfig{}, false
}

func extractPeerTokenAndCleanURL(rawURL, cfgToken string) (string, string) {
	rawURL = strings.TrimSpace(rawURL)
	tok := strings.TrimSpace(cfgToken)
	if idx := strings.IndexByte(rawURL, '#'); idx >= 0 {
		frag := rawURL[idx+1:]
		rawURL = rawURL[:idx]
		if tok == "" {
			if vals, err := url.ParseQuery(frag); err == nil {
				if ft := strings.TrimSpace(vals.Get("token")); ft != "" {
					tok = ft
				}
			}
		}
	}
	return rawURL, tok
}

func (h *Hub) forwardRemoteTakeoverAction(ctx context.Context, originHost, takeoverID string, cancelled bool, note string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	h.remoteTakeoverHookMu.RLock()
	hook := h.remoteTakeoverHook
	h.remoteTakeoverHookMu.RUnlock()
	if hook != nil {
		if err := hook(ctx, originHost, takeoverID, cancelled, note); err != nil {
			return err
		}
		h.RemoveRemoteTakeover(takeoverID)
		return nil
	}
	payload, err := json.Marshal(map[string]any{
		"id":        takeoverID,
		"cancelled": cancelled,
		"note":      note,
	})
	if err != nil {
		return err
	}
	peerCfg, _ := h.lookupSyncPeerForHost(originHost)
	cleanURL, tok := extractPeerTokenAndCleanURL(peerCfg.URL, peerCfg.Token)
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var httpCli *http.Client
	var endpoint string
	var cleanup func()
	if mn := h.MeshNode(); mn != nil {
		var peerID mesh.PeerID
		if pid, ok := h.ResolveDeviceMeshPeer(originHost); ok && !pid.IsZero() {
			peerID = pid
		} else if cleanURL != "" {
			if parsed, perr := mesh.ParsePeerTargetFull(cleanURL); perr == nil && parsed.Peer != nil && !parsed.Peer.IsZero() {
				peerID = *parsed.Peer
			}
		}
		if !peerID.IsZero() {
			if mtr, merr := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{Node: mn, OwnsNode: false, StreamKind: mesh.StreamHTTP}); merr == nil {
				tr := &http.Transport{
					DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
						return mtr.DialPeer(dctx, peerID)
					},
				}
				httpCli = &http.Client{Transport: tr, Timeout: 15 * time.Second}
				endpoint = "http://mesh.local/api/desktop/takeover/resolve"
				cleanup = func() {
					tr.CloseIdleConnections()
					_ = mtr.Close()
				}
			}
		}
	}
	if httpCli == nil && (strings.HasPrefix(cleanURL, "http://") || strings.HasPrefix(cleanURL, "https://")) {
		httpCli = &http.Client{Timeout: 15 * time.Second}
		endpoint = strings.TrimRight(cleanURL, "/") + "/api/desktop/takeover/resolve"
	}
	if httpCli == nil || endpoint == "" {
		return fmt.Errorf("remote host %q is unreachable for takeover action", originHost)
	}
	if cleanup != nil {
		defer cleanup()
	}
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Pebble-Peer-Forwarded", "1")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := httpCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("remote host %q rejected takeover action (status %d)", originHost, resp.StatusCode)
	}
	h.RemoveRemoteTakeover(takeoverID)
	return nil
}

func (h *Hub) formatActiveTakeoversContextBlock(botID string) string {
	if h == nil {
		return ""
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return ""
	}
	all := h.ListTakeovers()
	if len(all) == 0 {
		return ""
	}
	var matched []desktop.TakeoverRequest
	for _, it := range all {
		if strings.TrimSpace(it.BotID) == botID {
			matched = append(matched, it)
		}
	}
	if len(matched) == 0 {
		return ""
	}
	lines := make([]string, 0, len(matched)+2)
	lines = append(lines, "[Active Human Takeover(s) — Live State]")
	lines = append(lines, "The following human takeover(s) are currently waiting for the user. If the user asks to skip takeover or change approach, call `revoke_takeover` with the taskId/takeoverId and the new instruction.")
	for _, it := range matched {
		parts := []string{fmt.Sprintf("takeoverId=%s", strings.TrimSpace(it.ID))}
		if tid := strings.TrimSpace(it.TaskID); tid != "" {
			parts = append(parts, fmt.Sprintf("taskId=%s", tid))
		}
		if tn := strings.TrimSpace(it.TargetName); tn != "" {
			parts = append(parts, fmt.Sprintf("targetName=%s", tn))
		}
		if t := strings.TrimSpace(it.Target); t != "" {
			parts = append(parts, fmt.Sprintf("target=%s", t))
		}
		if app := strings.TrimSpace(it.App); app != "" {
			parts = append(parts, fmt.Sprintf("app=%s", app))
		}
		line := "- " + strings.Join(parts, " | ")
		if reason := strings.TrimSpace(it.Reason); reason != "" {
			line += " | reason: " + reason
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

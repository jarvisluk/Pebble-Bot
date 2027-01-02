package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"bot-hub/internal/worktree"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

type TaskSpawnRequest struct {
	TaskID                                  string                `json:"-"`
	BotID                                   string                `json:"botId"`
	CallerBotID                             string                `json:"callerBotId,omitempty"`
	Kind                                    string                `json:"kind,omitempty"`
	Title                                   string                `json:"title,omitempty"`
	Prompt                                  string                `json:"prompt"`
	DeviceID                                string                `json:"deviceId,omitempty"`
	WorkspaceID                             string                `json:"workspaceId,omitempty"`
	ProjectID                               string                `json:"projectId,omitempty"`
	RelatedProjects                         []string              `json:"relatedProjects,omitempty"`
	PlacementTaskKind                       string                `json:"placementTaskKind,omitempty"`
	RequireTargetEnv                        bool                  `json:"requireTargetEnv,omitempty"`
	AllowHarnessFallback                    bool                  `json:"allowHarnessFallback,omitempty"`
	Requires                                []string              `json:"requires,omitempty"`
	FromRef                                 string                `json:"fromRef,omitempty"`
	Branch                                  string                `json:"branch,omitempty"`
	TargetBranch                            string                `json:"targetBranch,omitempty"`
	LandToMain                              bool                  `json:"landToMain,omitempty"`
	Isolation                               string                `json:"isolation,omitempty"`
	IncludeDirty                            bool                  `json:"includeDirty,omitempty"`
	SetupCmd                                string                `json:"setupCmd,omitempty"`
	RippleID                                string                `json:"rippleId,omitempty"`
	Alias                                   string                `json:"alias,omitempty"`
	Role                                    string                `json:"role,omitempty"`
	GroupName                               string                `json:"groupName,omitempty"`
	LastReadSeq                             int64                 `json:"lastReadSeq,omitempty"`
	ForkedFrom                              string                `json:"forkedFrom,omitempty"`
	Harness                                 string                `json:"harness,omitempty"`
	Model                                   string                `json:"model,omitempty"`
	PermissionMode                          string                     `json:"permissionMode,omitempty"`
	PermissionClamp                         *state.PermissionClampInfo `json:"-"`
	Workdir                                 string                `json:"workdir,omitempty"`
	Delivery                                string                `json:"delivery,omitempty"`
	AllowNonWake                            bool                  `json:"allowNonWake,omitempty"`
	ReplyToBotID                            string                `json:"replyToBotId,omitempty"`
	ReplyDelivery                           string                `json:"replyDelivery,omitempty"`
	DependsOn                               []string              `json:"dependsOn,omitempty"`
	ParentTaskID                            string                `json:"parentTaskId,omitempty"`
	RoutineID                               string                `json:"routineId,omitempty"`
	RoutineName                             string                `json:"routineName,omitempty"`
	Trigger                                 string                `json:"trigger,omitempty"`
	SlotKey                                 string                `json:"slotKey,omitempty"`
	MCPRole                                 string                `json:"mcpRole,omitempty"`
	TimeoutSec                              int                   `json:"timeoutSec,omitempty"`
	EnvRefs                                 []string              `json:"envRefs,omitempty"`
	RuntimeSetupCommand                     string                `json:"runtimeSetupCommand,omitempty"`
	ExtraEnv                                map[string]string     `json:"-"`
	Attachments                             []harness.Attachment  `json:"-"`
	Hop                                     int                   `json:"hop,omitempty"`
	hopResolved                             bool
	ManagedDelivery                         bool                  `json:"-"`
	OnFinished                              func(state.BotTask)   `json:"-"`
	beforeLaunch                            func(state.BotTask)
	OnToolUse                               func(toolName string) `json:"-"`
	OnText                                  func(chunk string)    `json:"-"`
	AttachRunID, InFlightRunID              string                `json:"-"`
	RecoveryCount                           int                   `json:"-"`
	OverridePrompt, RestoredScopedTokenHash string                `json:"-"`
}
type TaskSendOptions struct {
	MediaIDs    []string
	Source      string
	BoardSeq    int64
	Mode        string
	ClientMsgID string
	Hop         int
}
type taskDeliveryPayload struct {
	Text        string               `json:"text,omitempty"`
	Media       []state.MessageMedia `json:"media,omitempty"`
	Attachments []harness.Attachment `json:"attachments,omitempty"`
	EventSeq    int64                `json:"eventSeq,omitempty"`
	ClientMsgID string               `json:"clientMsgId,omitempty"`
}

func encodeTaskDeliveryPayload(p taskDeliveryPayload) string {
	b, err := json.Marshal(p)
	if err != nil {
		return "{}"
	}
	return string(b)
}
func decodeTaskDeliveryPayload(raw string) taskDeliveryPayload {
	if raw = strings.TrimSpace(raw); raw == "" || raw == "{}" || raw == "null" {
		return taskDeliveryPayload{}
	}
	var p taskDeliveryPayload
	if json.Unmarshal([]byte(raw), &p) != nil {
		return taskDeliveryPayload{}
	}
	return p
}

type TaskUpdate struct {
	Harness, Model, PermissionMode *string
}
type taskFollowUp struct {
	Text        string
	Attachments []harness.Attachment
	ClientMsgID string
}
type activeTaskRun struct {
	taskID, botID, kind, deviceID     string
	alias, title, rippleID            string
	replyToBotID                      string
	hop                           int
	cancel                        context.CancelFunc
	done                          chan struct{}
	mu                            sync.Mutex
	started, cancelled, finishing bool
	queued                        atomic.Bool
	followUps                     []taskFollowUp
	liveText                      string
	liveTextBuf                   strings.Builder
	liveTextDirty                 bool
	liveTools                     []string
	liveContextTokens             int
	liveContextWindowTokens       int
	lastUsageEmit                 time.Time
	lastProgressAt                time.Time
	lastHeartbeatAt               time.Time
	actionStartedAt               time.Time
	phase                         string
	openToolCount                 int
	activeTool                    string
	subagentDelegatedAt           time.Time
	subagentTool                  string
	reconnecting                  bool
	currentAction                 string
	stalledAt                     time.Time
	stallAlertCardID              string
	lastStallAlert                *state.TaskStallAlertView
	lastProgressPersist           time.Time
	stallSnoozedUntil             time.Time
	stallStage                    taskStallStage
	stallEpisodeSeq               uint64
	stallCheckWakeAt              time.Time
	stallCheckCount               int
	consecutiveStallCheckCount    int
	stallProgressEpoch            int
	keepWaitingCount              int
	lastKeepWaitingAt             time.Time
	keepWaitingHistory            []state.TaskKeepWaitingRecord
	hardStopDeadline              time.Time
	waitingUserSince              time.Time
	waitingUserPrevPhase          string
	req                           TaskSpawnRequest
	finishOnce, deliverOnce       sync.Once
	activePauseGroup              *harness.TurnTimeoutPauseGroup
	activeRunnerRunID             string
	pendingTakeover               *desktop.TakeoverHandle
	pendingSecret                 *taskSecretHandle
	pendingCard                   *taskCardHandle
	waitingCard                   *taskCardHandle
	steer                         activeSteerHandle
	pendingInitialEventSeqs       []int64
	pendingSteerEventSeqs         []int64
	ephemeralBrowserSession       string
	divergenceNotice              string
	divergenceInjected            bool
}

const maxTaskFrozenSysPrompts = 1024

type frozenTaskSysPrompt struct {
	harness                  string
	runtimeSessionID         string
	sysPromptAppend          string
	subagentContractIncluded bool
}

type taskRuntimeState struct {
	run                 *activeTaskRun
	frozenSysPrompt     *frozenTaskSysPrompt
	outboundSent        int
	cardSent            int
	autoRetryCount      int
	crashRecoveryCount  int
	interactionReqCount int
	queueHeld           bool
	waiters             []chan struct{}
	remoteBridge        *remoteTaskBridge
	op                  string
	opDone              chan struct{}
	clientMsgInFlight   map[string]chan struct{}
	emittedNotices      map[string]struct{}
}

func (s *taskRuntimeState) isEmpty() bool {
	return s == nil || (s.run == nil &&
		s.frozenSysPrompt == nil &&
		s.outboundSent == 0 &&
		s.cardSent == 0 &&
		s.autoRetryCount == 0 &&
		s.crashRecoveryCount == 0 &&
		s.interactionReqCount == 0 &&
		!s.queueHeld &&
		len(s.waiters) == 0 &&
		s.remoteBridge == nil &&
		s.op == "" &&
		s.opDone == nil &&
		len(s.clientMsgInFlight) == 0 &&
		len(s.emittedNotices) == 0)
}

func (h *Hub) taskStateLocked(taskID string) *taskRuntimeState {
	if h.tasks == nil {
		h.tasks = make(map[string]*taskRuntimeState)
	}
	st := h.tasks[taskID]
	if st == nil {
		st = &taskRuntimeState{}
		h.tasks[taskID] = st
	}
	return st
}

func (h *Hub) getTaskStateLocked(taskID string) *taskRuntimeState {
	if h.tasks == nil {
		return nil
	}
	return h.tasks[taskID]
}

func (h *Hub) gcTaskStateLocked(taskID string) {
	if h.tasks == nil {
		return
	}
	if st := h.tasks[taskID]; st != nil && st.isEmpty() {
		delete(h.tasks, taskID)
	}
}

func (h *Hub) activeTaskRunLocked(taskID string) *activeTaskRun {
	if st := h.getTaskStateLocked(taskID); st != nil {
		return st.run
	}
	return nil
}

func (h *Hub) clearTaskRunLocked(taskID string, run *activeTaskRun) bool {
	st := h.getTaskStateLocked(taskID)
	if st == nil || st.run == nil || (run != nil && st.run != run) {
		return false
	}
	st.run = nil
	h.gcTaskStateLocked(taskID)
	return true
}

func (h *Hub) setTaskFrozenSysPromptLocked(taskID string, frozen frozenTaskSysPrompt) {
	if taskID == "" {
		return
	}
	st := h.taskStateLocked(taskID)
	if st.frozenSysPrompt == nil {
		if h.frozenSysPromptCount >= maxTaskFrozenSysPrompts {
			h.pruneTaskFrozenSysPromptsLocked(taskID)
		}
		h.frozenSysPromptCount++
	}
	cp := frozen
	st.frozenSysPrompt = &cp
}

func (h *Hub) deleteTaskFrozenSysPromptLocked(taskID string) {
	if h.tasks == nil || taskID == "" {
		return
	}
	st := h.tasks[taskID]
	if st == nil || st.frozenSysPrompt == nil {
		return
	}
	st.frozenSysPrompt = nil
	if h.frozenSysPromptCount > 0 {
		h.frozenSysPromptCount--
	}
	h.gcTaskStateLocked(taskID)
}

func (h *Hub) pruneTaskFrozenSysPromptsLocked(keepTaskID string) {
	if h.frozenSysPromptCount < maxTaskFrozenSysPrompts {
		return
	}
	for id, st := range h.tasks {
		if h.frozenSysPromptCount < maxTaskFrozenSysPrompts {
			break
		}
		if id == keepTaskID || st == nil || st.frozenSysPrompt == nil {
			continue
		}
		if st.run != nil {
			continue
		}
		st.frozenSysPrompt = nil
		if h.frozenSysPromptCount > 0 {
			h.frozenSysPromptCount--
		}
		if st.isEmpty() {
			delete(h.tasks, id)
		}
	}
}

type taskSecretHandle struct {
	SecretID    string
	Item        PendingSecretRequest
	ResultCh    <-chan SecretRequestResult
	PostProcess func(context.Context, SecretRequestResult) SecretRequestResult
}

func newTaskSecretHandle(secretID string, item PendingSecretRequest, resultCh <-chan SecretRequestResult, postProcess func(context.Context, SecretRequestResult) SecretRequestResult) *taskSecretHandle {
	return &taskSecretHandle{SecretID: strings.TrimSpace(secretID), Item: item, ResultCh: resultCh, PostProcess: postProcess}
}
func (r *activeTaskRun) setPendingSecret(h *taskSecretHandle) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.pendingSecret = h
	r.mu.Unlock()
}
func (r *activeTaskRun) hasPendingSecret() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	has := r.pendingSecret != nil
	r.mu.Unlock()
	return has
}
func (r *activeTaskRun) takePendingSecret() *taskSecretHandle {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	h := r.pendingSecret
	r.pendingSecret = nil
	r.mu.Unlock()
	return h
}

type taskCardResolution struct {
	Prompt   string
	Replaced bool
}
type taskCardHandle struct {
	CardID   string
	ResultCh chan taskCardResolution
	once     sync.Once
}

func newTaskCardHandle(cardID string) *taskCardHandle {
	return &taskCardHandle{CardID: strings.TrimSpace(cardID), ResultCh: make(chan taskCardResolution, 1)}
}
func (h *taskCardHandle) resolve(res taskCardResolution) bool {
	if h == nil {
		return false
	}
	delivered := false
	h.once.Do(func() {
		h.ResultCh <- res
		delivered = true
	})
	return delivered
}
func (r *activeTaskRun) setPendingCard(h *taskCardHandle) {
	if r == nil {
		return
	}
	r.mu.Lock()
	prev := r.pendingCard
	r.pendingCard = h
	r.mu.Unlock()
	if prev != nil {
		prev.resolve(taskCardResolution{Replaced: true})
	}
}
func (r *activeTaskRun) hasPendingCard() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	has := r.pendingCard != nil || r.waitingCard != nil
	r.mu.Unlock()
	return has
}
func (r *activeTaskRun) takePendingCard() *taskCardHandle {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	h := r.pendingCard
	r.pendingCard = nil
	r.mu.Unlock()
	return h
}
func (r *activeTaskRun) setWaitingCard(h *taskCardHandle) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.waitingCard = h
	r.mu.Unlock()
}
func (r *activeTaskRun) clearWaitingCard(h *taskCardHandle) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.waitingCard == h {
		r.waitingCard = nil
	}
	r.mu.Unlock()
}
func (r *activeTaskRun) resolveCard(cardID, prompt string) bool {
	if r == nil {
		return false
	}
	cardID = strings.TrimSpace(cardID)
	r.mu.Lock()
	var target *taskCardHandle
	if r.waitingCard != nil && r.waitingCard.CardID == cardID {
		target = r.waitingCard
	} else if r.pendingCard != nil && r.pendingCard.CardID == cardID {
		target = r.pendingCard
	}
	r.mu.Unlock()
	if target == nil {
		return false
	}
	return target.resolve(taskCardResolution{Prompt: prompt})
}

func (r *activeTaskRun) addPendingInitialEvent(seq int64) {
	if r == nil || seq <= 0 {
		return
	}
	r.mu.Lock()
	r.pendingInitialEventSeqs = append(r.pendingInitialEventSeqs, seq)
	r.mu.Unlock()
}
func (r *activeTaskRun) takePendingInitialEvents() []int64 {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if len(r.pendingInitialEventSeqs) == 0 {
		r.mu.Unlock()
		return nil
	}
	out := r.pendingInitialEventSeqs
	r.pendingInitialEventSeqs = nil
	r.mu.Unlock()
	return out
}
func (r *activeTaskRun) addPendingSteerEvent(seq int64) {
	if r == nil || seq <= 0 {
		return
	}
	r.mu.Lock()
	r.pendingSteerEventSeqs = append(r.pendingSteerEventSeqs, seq)
	r.mu.Unlock()
}
func (r *activeTaskRun) takePendingSteerEvents() []int64 {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if len(r.pendingSteerEventSeqs) == 0 {
		r.mu.Unlock()
		return nil
	}
	out := r.pendingSteerEventSeqs
	r.pendingSteerEventSeqs = nil
	r.mu.Unlock()
	return out
}
func (r *activeTaskRun) clearPendingReads() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.pendingInitialEventSeqs = nil
	r.pendingSteerEventSeqs = nil
	r.mu.Unlock()
}
func (h *Hub) markTaskEventsBotRead(task *state.BotTask, seqs []int64) {
	if h == nil || task == nil || len(seqs) == 0 || h.store == nil {
		return
	}
	readAt := h.now().UTC().Format(state.FixedWidthUTCFormat)
	updated, err := h.store.MarkBotTaskEventsBotRead(task.ID, seqs, readAt)
	if err != nil || len(updated) == 0 {
		return
	}
	for _, ev := range updated {
		h.broadcast(Event{Type: "task_event", BotID: ev.BotID, Payload: ev})
	}
}
func (h *Hub) markTaskInitialRead(task *state.BotTask, run *activeTaskRun) {
	if h == nil || task == nil || run == nil {
		return
	}
	h.markTaskEventsBotRead(task, run.takePendingInitialEvents())
}
func (h *Hub) markTaskSteeredRead(task *state.BotTask, run *activeTaskRun) {
	if h == nil || task == nil || run == nil {
		return
	}
	h.markTaskEventsBotRead(task, run.takePendingSteerEvents())
}
func (h *Hub) markTaskAllPendingRead(task *state.BotTask, run *activeTaskRun) {
	if h == nil || task == nil || run == nil {
		return
	}
	seqs := append(run.takePendingInitialEvents(), run.takePendingSteerEvents()...)
	h.markTaskEventsBotRead(task, seqs)
}
func (r *activeTaskRun) setLiveState(text string, tools []string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.liveTextBuf = strings.Builder{}
	r.liveTextDirty = false
	if r.liveText = text; len(tools) > 0 {
		r.liveTools = append([]string(nil), tools...)
	} else {
		r.liveTools = nil
	}
	r.mu.Unlock()
}
func (r *activeTaskRun) setLiveText(text string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.liveTextBuf = strings.Builder{}
	r.liveTextDirty = false
	r.liveText = text
	r.mu.Unlock()
}
func (r *activeTaskRun) setLiveTools(tools []string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if len(tools) > 0 {
		r.liveTools = append([]string(nil), tools...)
	} else {
		r.liveTools = nil
	}
	r.mu.Unlock()
}
func (r *activeTaskRun) appendLiveText(chunk string, maxBytes int) (int, byte) {
	if r == nil || chunk == "" {
		return 0, 0
	}
	r.mu.Lock()
	if !r.liveTextDirty && r.liveText != "" && r.liveTextBuf.Len() == 0 {
		r.liveTextBuf.WriteString(r.liveText)
	}
	var writtenLen int
	var lastByte byte
	if rem := maxBytes - r.liveTextBuf.Len(); rem > 0 {
		toWrite := chunk
		if len(toWrite) > rem {
			toWrite = truncateUTF8(toWrite, rem)
		}
		if toWrite != "" {
			if r.liveTextBuf.Cap() == 0 {
				grow := max(liveTextInitialCap, len(toWrite))
				if grow > maxBytes {
					grow = maxBytes
				}
				r.liveTextBuf.Grow(grow)
			}
			r.liveTextBuf.WriteString(toWrite)
			r.liveTextDirty = true
			writtenLen = len(toWrite)
			lastByte = toWrite[len(toWrite)-1]
		}
	}
	r.mu.Unlock()
	return writtenLen, lastByte
}
func (r *activeTaskRun) clearLiveState() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.liveText, r.liveTools = "", nil
	r.liveTextBuf = strings.Builder{}
	r.liveTextDirty = false
	r.mu.Unlock()
}
func (r *activeTaskRun) liveSnapshot() (string, []string) {
	if r == nil {
		return "", nil
	}
	r.mu.Lock()
	if r.liveTextDirty {
		r.liveText = r.liveTextBuf.String()
		r.liveTextDirty = false
	}
	text := r.liveText
	var tools []string
	if len(r.liveTools) > 0 {
		tools = append([]string(nil), r.liveTools...)
	}
	r.mu.Unlock()
	return text, tools
}
func (r *activeTaskRun) updateLiveUsage(usedTokens, windowTokens int, now time.Time) (changed bool, shouldBroadcast bool) {
	if r == nil || usedTokens <= 0 {
		return false, false
	}
	r.mu.Lock()
	changed = r.liveContextTokens != usedTokens || (windowTokens > 0 && r.liveContextWindowTokens != windowTokens)
	if !changed {
		r.mu.Unlock()
		return false, false
	}
	r.liveContextTokens = usedTokens
	if windowTokens > 0 {
		r.liveContextWindowTokens = windowTokens
	}
	shouldBroadcast = r.lastUsageEmit.IsZero() || now.Sub(r.lastUsageEmit) >= 500*time.Millisecond
	if shouldBroadcast {
		r.lastUsageEmit = now
	}
	r.mu.Unlock()
	return true, shouldBroadcast
}
func (r *activeTaskRun) clearLiveUsage() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.liveContextTokens, r.liveContextWindowTokens, r.lastUsageEmit = 0, 0, time.Time{}
	r.mu.Unlock()
}
func (r *activeTaskRun) liveUsageSnapshot() (int, int) {
	if r == nil {
		return 0, 0
	}
	r.mu.Lock()
	used, win := r.liveContextTokens, r.liveContextWindowTokens
	r.mu.Unlock()
	return used, win
}
func (h *Hub) emitTaskLiveUsage(taskID string, usedTokens, windowTokens int) {
	if h == nil || strings.TrimSpace(taskID) == "" || usedTokens <= 0 {
		return
	}
	run := h.lookupTaskRun(taskID)
	if run == nil {
		return
	}
	_, shouldBroadcast := run.updateLiveUsage(usedTokens, windowTokens, h.now())
	if !shouldBroadcast || h.store == nil {
		return
	}
	h.recordTaskProgress(taskID, "")
	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil || !ok || state.IsTaskTerminalStatus(task.Status) {
		return
	}
	h.hydrateTaskLiveState(&task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
}
func (h *Hub) hydrateTaskContextWindow(t *state.BotTask) {
	if h == nil || t == nil {
		return
	}
	var sc *config.SessionContextConfig
	var botModel string
	h.lanesMu.RLock()
	if lane := h.lanes[t.BotID]; lane != nil {
		sc = lane.bot.EffectiveSessionContext(h.cfg)
		botModel = lane.bot.Model
	} else if h.cfg != nil {
		sc = h.cfg.SessionContext
	}
	h.lanesMu.RUnlock()
	modelForWindow := strings.TrimSpace(t.Model)
	if modelForWindow == "" {
		modelForWindow = strings.TrimSpace(botModel)
	}
	t.ContextWindowTokens = effectiveContextWindowTokensForModel(sc, modelForWindow, t.LastContextWindowTokens)
}
func (h *Hub) hydrateTasksContextWindow(tasks []state.BotTask) {
	if h == nil || len(tasks) == 0 {
		return
	}
	var lastBotID string
	var lastSC *config.SessionContextConfig
	var lastBotModel string
	hasLast := false
	h.lanesMu.RLock()
	for i := range tasks {
		t := &tasks[i]
		var sc *config.SessionContextConfig
		var botModel string
		if hasLast && t.BotID == lastBotID {
			sc = lastSC
			botModel = lastBotModel
		} else {
			if lane := h.lanes[t.BotID]; lane != nil {
				sc = lane.bot.EffectiveSessionContext(h.cfg)
				botModel = lane.bot.Model
			} else if h.cfg != nil {
				sc = h.cfg.SessionContext
			}
			lastBotID = t.BotID
			lastSC = sc
			lastBotModel = botModel
			hasLast = true
		}
		modelForWindow := strings.TrimSpace(t.Model)
		if modelForWindow == "" {
			modelForWindow = strings.TrimSpace(botModel)
		}
		t.ContextWindowTokens = effectiveContextWindowTokensForModel(sc, modelForWindow, t.LastContextWindowTokens)
	}
	h.lanesMu.RUnlock()
}
func (h *Hub) lookupTaskRun(taskID string) *activeTaskRun {
	if taskID == "" {
		return nil
	}
	h.tasksMu.RLock()
	run := h.activeTaskRunLocked(taskID)
	h.tasksMu.RUnlock()
	return run
}
func applyTaskLiveSnapshot(t *state.BotTask, run *activeTaskRun) {
	if t == nil || run == nil {
		return
	}
	liveText, liveTools := run.liveSnapshot()
	if liveText != "" {
		t.LiveText = liveText
	}
	if len(liveTools) > 0 {
		if len(t.Tools) == 0 {
			t.Tools = liveTools
		} else {
			merged := make([]string, 0, len(t.Tools)+len(liveTools))
			merged = append(merged, t.Tools...)
			merged = append(merged, liveTools...)
			t.Tools = merged
		}
	}
	if liveCtx, liveWin := run.liveUsageSnapshot(); liveCtx > 0 {
		t.LastContextTokens = liveCtx
		if liveWin > 0 {
			t.LastContextWindowTokens = liveWin
		}
	}
	lp, act, sa, cardID := run.progressSnapshot()
	if lp != "" {
		t.LastProgressAt = lp
	}
	if act != "" {
		t.CurrentAction = act
	}
	if sa != "" {
		t.StalledAt = sa
		if cardID != "" {
			t.StallAlertCardID = cardID
		}
	} else if t.Status == state.TaskStatusRunning {
		t.StalledAt = ""
	}
	if lastAlert := run.lastStallAlertSnapshot(); lastAlert != nil {
		t.StallAlert = lastAlert
	}
	if meta := run.stallMetaSnapshot(); meta != nil {
		t.StallMeta = mergeTaskStallMeta(t.StallMeta, meta)
	}
}
func applyRemoteTaskLiveSnapshot(t *state.BotTask, remote state.BotTask) {
	if t == nil {
		return
	}
	if remote.LiveText != "" {
		t.LiveText = remote.LiveText
	}
	if len(remote.Tools) > 0 {
		t.Tools = remote.Tools
	}
	if t.CurrentAction == "" && remote.CurrentAction != "" {
		t.CurrentAction = remote.CurrentAction
	}
	if remote.StartedAt > t.StartedAt {
		t.StartedAt = remote.StartedAt
	}
	if remote.LastProgressAt > t.LastProgressAt {
		t.LastProgressAt = remote.LastProgressAt
	}
	if remote.StallMeta != nil {
		t.StallMeta = mergeTaskStallMeta(t.StallMeta, remote.StallMeta)
	}
}
func (h *Hub) hydrateTaskLiveState(t *state.BotTask) {
	if t == nil {
		return
	}
	h.HydrateTaskPlacement(t)
	h.hydrateTaskQueueState(t)
	if !state.IsTaskTerminalStatus(t.Status) && t.Status != state.TaskStatusWaiting {
		if run := h.lookupTaskRun(t.ID); run != nil {
			applyTaskLiveSnapshot(t, run)
		} else if remote, ok := h.lookupRemoteLiveTask(t.ID); ok {
			applyRemoteTaskLiveSnapshot(t, remote)
		}
	}
	h.hydrateTaskStallAlert(t, false)
	h.hydrateTaskPendingSummary(t)
	h.hydrateTaskContextWindow(t)
	h.hydrateTaskWorktreeSync(t)
}
func (h *Hub) hydrateTasksLiveState(tasks []state.BotTask) {
	if len(tasks) == 0 {
		return
	}
	h.HydrateTasksPlacement(tasks)
	h.hydrateTasksQueueState(tasks)
	var localMatched map[int]bool
	h.tasksMu.RLock()
	if len(h.tasks) > 0 {
		var stackRuns [8]*activeTaskRun
		var stackIdxs [8]int
		runs := stackRuns[:0]
		idxs := stackIdxs[:0]
		for i := range tasks {
			if st := tasks[i].Status; state.IsTaskTerminalStatus(st) || st == state.TaskStatusWaiting {
				continue
			}
			if r := h.activeTaskRunLocked(tasks[i].ID); r != nil {
				runs, idxs = append(runs, r), append(idxs, i)
			}
		}
		h.tasksMu.RUnlock()
		if len(runs) > 0 {
			localMatched = make(map[int]bool, len(runs))
			for j, r := range runs {
				localMatched[idxs[j]] = true
				applyTaskLiveSnapshot(&tasks[idxs[j]], r)
			}
		}
	} else {
		h.tasksMu.RUnlock()
	}
	for i := range tasks {
		if localMatched[i] {
			continue
		}
		if st := tasks[i].Status; state.IsTaskTerminalStatus(st) || st == state.TaskStatusWaiting {
			continue
		}
		if remote, ok := h.lookupRemoteLiveTask(tasks[i].ID); ok {
			applyRemoteTaskLiveSnapshot(&tasks[i], remote)
		}
	}
	for i := range tasks {
		h.hydrateTaskStallAlert(&tasks[i], false)
	}
	h.hydrateTasksPendingSummary(tasks)
	h.hydrateTasksContextWindow(tasks)
	for i := range tasks {
		h.hydrateTaskWorktreeSync(&tasks[i])
	}
}
func (r *activeTaskRun) isCancelled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cancelled
}
func (r *activeTaskRun) isQueued() bool {
	return r != nil && r.queued.Load()
}
func (r *activeTaskRun) setQueued(v bool) {
	if r != nil {
		r.queued.Store(v)
	}
}
func (r *activeTaskRun) isFinishing() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.finishing
}
func (r *activeTaskRun) markFinishing() []taskFollowUp {
	r.mu.Lock()
	r.finishing = true
	dropped := r.followUps
	r.followUps = nil
	r.mu.Unlock()
	return dropped
}
func (r *activeTaskRun) setEphemeralBrowserSession(sess string) {
	if r == nil {
		return
	}
	sess = strings.TrimSpace(sess)
	if sess == "" {
		return
	}
	r.mu.Lock()
	r.ephemeralBrowserSession = sess
	r.mu.Unlock()
}
func (r *activeTaskRun) takeEphemeralBrowserSession() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	sess := r.ephemeralBrowserSession
	r.ephemeralBrowserSession = ""
	r.mu.Unlock()
	return sess
}
func (r *activeTaskRun) invokeOnFinished(task state.BotTask) {
	if r == nil || r.req.OnFinished == nil {
		return
	}
	r.finishOnce.Do(func() { r.req.OnFinished(task) })
}
func (h *Hub) notifyTaskWaiters(taskID string) {
	h.tasksMu.Lock()
	var waiters []chan struct{}
	if st := h.getTaskStateLocked(taskID); st != nil && len(st.waiters) > 0 {
		waiters = st.waiters
		st.waiters = nil
		h.gcTaskStateLocked(taskID)
	}
	h.tasksMu.Unlock()
	for _, ch := range waiters {
		close(ch)
	}
	if h.store != nil {
		if task, ok, err := h.store.GetBotTask(taskID); err == nil && ok && state.IsTaskTerminalStatus(task.Status) {
			h.onTaskSettled(task)
		}
	}
}
func (h *Hub) removeTaskWaiter(taskID string, target chan struct{}) {
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	st := h.getTaskStateLocked(taskID)
	if st == nil {
		return
	}
	for i, ch := range st.waiters {
		if ch == target {
			st.waiters = append(st.waiters[:i], st.waiters[i+1:]...)
			if len(st.waiters) == 0 {
				st.waiters = nil
				h.gcTaskStateLocked(taskID)
			}
			return
		}
	}
}
const (
	TaskDeliveryGuardrailReasonWorktreeOrBranch = "worktree_or_branch_task"
	TaskDeliveryGuardrailReasonWritableProject  = "writable_project_or_workdir_task"
	TaskDeliveryGuardrailReasonMultiStageChain  = "multistage_task_chain"
)

func shouldEnforceWakeDelivery(kind, rippleID, replyToBotID, isolation, resolvedProjectID, rawWorkspaceID, explicitBranch, effectiveFromRef, permMode string, explicitWorkdir, autoWorktree, managedDelivery, hasDeps bool) (bool, string) {
	if managedDelivery || kind != state.TaskKindWorker || strings.TrimSpace(rippleID) != "" || strings.TrimSpace(replyToBotID) != "" {
		return false, ""
	}
	if isolation == state.TaskIsolationWorktree || autoWorktree || strings.TrimSpace(explicitBranch) != "" || strings.TrimSpace(effectiveFromRef) != "" {
		return true, TaskDeliveryGuardrailReasonWorktreeOrBranch
	}
	if (strings.TrimSpace(resolvedProjectID) != "" || strings.TrimSpace(rawWorkspaceID) != "" || explicitWorkdir) && permMode != config.PermissionModePlan {
		return true, TaskDeliveryGuardrailReasonWritableProject
	}
	if hasDeps && permMode != config.PermissionModePlan {
		return true, TaskDeliveryGuardrailReasonMultiStageChain
	}
	return false, ""
}

func resolveWorkerScatterPlacement(kind, isolation, replyToBotID, rawProjectID, rawDeviceID string, resolveEligible func(string) ([]string, error)) (scatterMode bool, allowedPeers []string, err error) {
	isAutoDevice := rawDeviceID == "" || strings.EqualFold(rawDeviceID, "auto")
	isIsolatedWorker := kind == state.TaskKindWorker && (isolation == state.TaskIsolationWorktree || isolation == state.TaskIsolationTempDir || (isolation == "" && replyToBotID == ""))
	if !isIsolatedWorker || rawProjectID == "" || !isAutoDevice {
		return false, nil, nil
	}
	eligiblePeers, eligErr := resolveEligible(rawProjectID)
	if eligErr != nil {
		return false, nil, eligErr
	}
	if len(eligiblePeers) == 0 {
		return false, nil, nil
	}
	return true, eligiblePeers, nil
}

func (h *Hub) buildTaskPlacementRequest(kind, isolation, replyToBotID, rawProjectID, rawDeviceID, rawWorkspaceID, targetHarness, targetModel, placementTaskKind string, projectGitSynced bool, req TaskSpawnRequest) (execplane.PlacementRequest, bool, error) {
	scatterMode, allowedPeers, err := resolveWorkerScatterPlacement(kind, isolation, replyToBotID, rawProjectID, rawDeviceID, h.resolveProjectEligiblePeers)
	if err != nil {
		return execplane.PlacementRequest{}, false, err
	}
	placementTarget := ""
	if !scatterMode {
		placementTarget = h.resolvePlacementTargetDevice(kind, rawDeviceID)
	}
	return execplane.PlacementRequest{
		RequestedHarness:     targetHarness,
		RequestedModel:       targetModel,
		ExplicitDeviceID:     placementTarget,
		TargetWorkspaceID:    rawWorkspaceID,
		ProjectID:            rawProjectID,
		ProjectGitSynced:     projectGitSynced,
		TaskKind:             placementTaskKind,
		RequireTargetEnv:     req.RequireTargetEnv,
		AllowHarnessFallback: req.AllowHarnessFallback,
		ScatterMode:          scatterMode,
		AllowedPeers:         allowedPeers,
		RequiredCapabilities: req.Requires,
	}, scatterMode, nil
}

func (h *Hub) SpawnTask(ctx context.Context, req TaskSpawnRequest) (*state.BotTask, error) {
	if h.isClosed() {
		return nil, ErrHubClosed
	}
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	botID := strings.TrimSpace(req.BotID)
	if h.IsDraining() {
		return nil, ErrHubDraining
	}
	if botID == "" {
		return nil, fmt.Errorf("botId is required: %w", ErrBotNotFound)
	}
	bot, ok := h.GetBot(botID)
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return nil, errors.New("prompt is required")
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	zzSet(kind == "", &kind, state.TaskKindWorker)
	switch kind {
	case state.TaskKindWorker, state.TaskKindRoutine, state.TaskKindDesktop:
	default:
		return nil, fmt.Errorf("invalid task kind %q (expected worker, routine, or desktop)", req.Kind)
	}
	delivery := strings.ToLower(strings.TrimSpace(req.Delivery))
	if delivery == "" {
		if (kind == state.TaskKindWorker || (kind == state.TaskKindDesktop && !req.ManagedDelivery)) && strings.TrimSpace(req.RippleID) == "" && strings.TrimSpace(req.ReplyToBotID) == "" {
			delivery = state.TaskDeliveryWake
		} else {
			delivery = state.TaskDeliveryReceipt
		}
	}
	switch delivery {
	case state.TaskDeliveryWake, state.TaskDeliveryReceipt, state.TaskDeliverySilent:
	default:
		return nil, fmt.Errorf("invalid delivery %q (expected wake, receipt, or silent)", req.Delivery)
	}
	replyToBotID, replyDelivery := strings.TrimSpace(req.ReplyToBotID), strings.ToLower(strings.TrimSpace(req.ReplyDelivery))
	if replyToBotID != "" && replyDelivery == "" {
		replyDelivery = state.TaskReplyDeliveryWake
	}
	if replyDelivery != "" {
		var rdErr error
		replyDelivery, rdErr = NormalizeTaskReplyDelivery(replyDelivery)
		if rdErr != nil {
			return nil, rdErr
		}
	}
	isolation, err := normalizeTaskIsolation(req.Isolation)
	if err != nil {
		return nil, err
	}
	explicitBranch := strings.TrimSpace(req.Branch)
	if explicitBranch != "" {
		if isolation == state.TaskIsolationCurrent || isolation == state.TaskIsolationTempDir {
			return nil, fmt.Errorf("branch %q requires worktree isolation", explicitBranch)
		}
		zzSet(isolation == "", &isolation, state.TaskIsolationWorktree)
	}
	permMode := strings.TrimSpace(req.PermissionMode)
	if permMode != "" {
		norm, err := config.NormalizePermissionMode(permMode)
		if err != nil {
			return nil, err
		}
		permMode = norm
	} else {
		permMode = bot.EffectivePermissionMode()
	}
	rawDeviceID, rawProjectID, rawWorkdir, rawWorkspaceID := strings.TrimSpace(req.DeviceID), strings.TrimSpace(req.ProjectID), strings.TrimSpace(req.Workdir), strings.TrimSpace(req.WorkspaceID)
	if kind == state.TaskKindWorker && rawProjectID == "" && rawWorkdir == "" && rawWorkspaceID == "" && rawDeviceID == "" && strings.TrimSpace(req.RippleID) == "" && strings.TrimSpace(req.ReplyToBotID) == "" {
		if effTarget := h.EffectiveBotProjectTarget(bot.ID); effTarget != "" {
			if inheritedProj, inheritedNode := config.ParseProjectTarget(effTarget); inheritedProj != "" && h.ProjectExists(inheritedProj) {
				rawProjectID, req.ProjectID = inheritedProj, inheritedProj
				if inheritedNode != "" {
					rawDeviceID, req.DeviceID = inheritedNode, inheritedNode
				}
			}
		}
	}
	scatterMode, allowedPeers, scatterErr := resolveWorkerScatterPlacement(kind, isolation, replyToBotID, rawProjectID, rawDeviceID, h.resolveProjectEligiblePeers)
	if scatterErr != nil {
		return nil, scatterErr
	}
	if !scatterMode && kind == state.TaskKindWorker && rawProjectID != "" && rawDeviceID == "" {
		autoDev, autoErr := h.resolveProjectAutoDevice(rawProjectID, "")
		if autoErr != nil {
			return nil, autoErr
		}
		if autoDev != "" {
			rawDeviceID, req.DeviceID = autoDev, autoDev
		}
	}
	h.lanesMu.RLock()
	resolvedTarget := ResolveHarnessAndModel(h.cfg, ModelTargetOptions{
		Bot:                 &bot,
		RequestedHarness:    req.Harness,
		RequestedModel:      req.Model,
		UseSubagentDefaults: kind == state.TaskKindWorker,
	})
	h.lanesMu.RUnlock()
	targetHarness, targetModel := resolvedTarget.Harness, resolvedTarget.Model
	placementTarget := ""
	if !scatterMode {
		placementTarget = h.resolvePlacementTargetDevice(kind, rawDeviceID)
	}
	placementTaskKind := h.inferPlacementTaskKind(req, kind)
	projectGitSynced := h.isProjectGitSyncedForTask(rawProjectID, placementTarget, rawWorkspaceID)
	preferredPeerID := ""
	if placementTarget == "" && !scatterMode {
		if snap, ok := h.BotExecutionHostSnapshot(bot.ID); ok && strings.TrimSpace(snap.HostID) != "" {
			hostID := strings.TrimSpace(snap.HostID)
			if selfHost := strings.TrimSpace(h.HostID()); selfHost != "" && strings.EqualFold(hostID, selfHost) {
				preferredPeerID = "local"
			} else {
				preferredPeerID = hostID
			}
		}
	}
	decision, placeErr := h.DecideTaskPlacement(ctx, execplane.PlacementRequest{RequestedHarness: targetHarness, RequestedModel: targetModel, ExplicitDeviceID: placementTarget, PreferredPeerID: preferredPeerID, TargetWorkspaceID: rawWorkspaceID, ProjectID: rawProjectID, ProjectGitSynced: projectGitSynced, TaskKind: placementTaskKind, RequireTargetEnv: req.RequireTargetEnv, AllowHarnessFallback: req.AllowHarnessFallback, ScatterMode: scatterMode, AllowedPeers: allowedPeers, RequiredCapabilities: req.Requires})
	if placeErr != nil {
		var pe *execplane.PlacementError
		if kind == state.TaskKindDesktop && errors.As(placeErr, &pe) && pe.Code == execplane.ErrCodeTargetPeerNotFound {
			brainDecision, brainErr := h.DecideTaskPlacement(ctx, execplane.PlacementRequest{RequestedHarness: targetHarness, RequestedModel: targetModel, ExplicitDeviceID: "local", TaskKind: execplane.TaskKindGeneral, AllowHarnessFallback: req.AllowHarnessFallback})
			if brainErr != nil {
				return nil, brainErr
			}
			decision = brainDecision
			decision.Mode, decision.HandsPeerID, decision.HandsPeerName, decision.HandsIsLocal, decision.Reason, placeErr = execplane.ModeSplitRemoteTools, placementTarget, placementTarget, false, fmt.Sprintf("brain-hands split (%s): desktop target %q delegated to brain %s", execplane.ModeSplitRemoteTools, placementTarget, brainDecision.BrainPeerID), nil
		}
	}
	if placeErr != nil {
		return nil, placeErr
	}
	if scatterMode && decision.BrainPeerID != "" && h.ExecPlane() != nil && h.ExecPlane().Router() != nil {
		h.ExecPlane().Router().ReservePeer(decision.BrainPeerID, execplane.DefaultReservationTTL)
	}
	if decision.HarnessFallback && decision.SelectedHarness != "" {
		if !strings.EqualFold(decision.SelectedHarness, targetHarness) {
			h.lanesMu.RLock()
			fbTarget := ResolveHarnessAndModel(h.cfg, ModelTargetOptions{
				RequestedHarness: decision.SelectedHarness,
			})
			h.lanesMu.RUnlock()
			targetHarness, targetModel = fbTarget.Harness, fbTarget.Model
		}
	}
	if decision.Mode == execplane.ModeSplitGitSync && rawProjectID != "" && !h.peerHasProjectMount(decision.BrainPeerID, rawProjectID) {
		if canFetchViaMesh := decision.BrainIsLocal && h.MeshSync() != nil && h.HasRemoteMeshPeer(decision.HandsPeerID) && !req.RequireTargetEnv; !canFetchViaMesh {
			handsHasShell := false
			if decision.HandsIsLocal {
				handsHasShell = true
			} else if h.nodes != nil {
				if hi, ok := h.nodes.Get(decision.HandsPeerID); ok && hi.ToPeerCapability().HasShell {
					handsHasShell = true
				}
			}
			if handsHasShell {
				decision.Mode = execplane.ModeSplitRemoteShell
				decision.Reason += " (project not mounted on brain peer; downgraded split to pinned remote shell)"
			}
		}
	}
	placementRec := taskPlacementRecord{Decision: decision, ProjectID: rawProjectID, TargetDeviceID: rawDeviceID, TargetWorkspaceID: rawWorkspaceID, TargetWorkdir: rawWorkdir}
	if placementRec.TargetDeviceID == "" {
		placementRec.TargetDeviceID = decision.HandsPeerID
	}
	var deviceID string
	var remote bool
	if kind == state.TaskKindDesktop && decision.BrainIsLocal {
		deviceID = rawDeviceID
		zzSet(deviceID == "" || strings.EqualFold(deviceID, "local"), &deviceID, "local")
		remote = false
	} else if decision.BrainIsLocal {
		deviceID, remote = "local", false
	} else {
		deviceID, remote = decision.BrainPeerID, true
	}
	if remote {
		if _, err := h.validateRemoteAgentNode(deviceID); err != nil {
			return nil, err
		}
	} else {
		if _, err := h.registry.Get(targetHarness); err != nil {
			return nil, err
		}
	}
	callerBotID := strings.TrimSpace(req.CallerBotID)
	if callerBotID == "" {
		callerBotID = callerBotIDFromContext(ctx)
	}
	explicitWorkdir, workdir, resolvedProjectID := strings.TrimSpace(req.Workdir) != "", strings.TrimSpace(req.Workdir), strings.TrimSpace(req.ProjectID)
	effectiveFromRef := strings.TrimSpace(req.FromRef)
	var divergenceNotice string
	var projectHandoffDone bool
	var splitSnapshotUsed bool
	var splitBaseRef string
	var releaseSplitInFlight func()
	switch decision.Mode {
	case execplane.ModeSplitRemoteShell:
		req.WorkspaceID, workdir, explicitWorkdir = "", "", false
		zzSet(!remote && isolation == "", &isolation, state.TaskIsolationTempDir)
	case execplane.ModeSplitRemoteTools:
		if remote {
			req.WorkspaceID, workdir, explicitWorkdir = "", "", false
		}
	case execplane.ModeSplitGitSync:
		req.WorkspaceID, workdir, explicitWorkdir = "", "", false
		if !remote {
			if snapDir, snap, releaseFn, ok, snapErr := h.prepareSplitGitSyncSnapshot(ctx, placementRec, resolvedProjectID); ok {
				workdir, splitBaseRef, releaseSplitInFlight, splitSnapshotUsed = snapDir, snap.CommitSHA, releaseFn, true
			} else if snapErr != nil {
				log.Printf("[execplane] split git snapshot fetch failed project=%s hands=%s err=%v", resolvedProjectID, placementRec.TargetDeviceID, snapErr)
			}
		}
		if !splitSnapshotUsed && resolvedProjectID != "" {
			handoffRes, projErr := h.prepareTaskProjectHandoff(ctx, taskProjectHandoffRequest{
				ProjectID:    resolvedProjectID,
				FromRef:      req.FromRef,
				Branch:       explicitBranch,
				DeviceID:     deviceID,
				IncludeDirty: req.IncludeDirty,
				RippleID:     req.RippleID,
				ParentTaskID: req.ParentTaskID,
			})
			if projErr != nil {
				return nil, projErr
			}
			req.WorkspaceID, workdir, projectHandoffDone = handoffRes.WorkspaceID, handoffRes.Workdir, true
			if effectiveFromRef == "" && handoffRes.ResolvedFromRef != "" {
				effectiveFromRef = handoffRes.ResolvedFromRef
			}
			if handoffRes.DivergenceNotice != "" {
				divergenceNotice = handoffRes.DivergenceNotice
			}
		}
	default:
		if resolvedProjectID != "" {
			handoffRes, projErr := h.prepareTaskProjectHandoff(ctx, taskProjectHandoffRequest{
				ProjectID:    resolvedProjectID,
				FromRef:      req.FromRef,
				Branch:       explicitBranch,
				DeviceID:     deviceID,
				WorkspaceID:  req.WorkspaceID,
				Workdir:      workdir,
				IncludeDirty: req.IncludeDirty,
				RippleID:     req.RippleID,
				ParentTaskID: req.ParentTaskID,
			})
			if projErr != nil {
				return nil, projErr
			}
			req.WorkspaceID, workdir, projectHandoffDone = handoffRes.WorkspaceID, handoffRes.Workdir, true
			if effectiveFromRef == "" && handoffRes.ResolvedFromRef != "" {
				effectiveFromRef = handoffRes.ResolvedFromRef
			}
			if handoffRes.DivergenceNotice != "" {
				divergenceNotice = handoffRes.DivergenceNotice
			}
		}
	}
	cleanupSplitSnapshot := func() {
		if splitSnapshotUsed && workdir != "" {
			_ = os.RemoveAll(workdir)
		}
		if releaseSplitInFlight != nil {
			releaseSplitInFlight()
			releaseSplitInFlight = nil
		}
	}
	isComputerUseReq, hasTargetRepoRef := strings.EqualFold(strings.TrimSpace(req.MCPRole), "computer_use") || kind == state.TaskKindDesktop, rawProjectID != "" || rawWorkspaceID != "" || explicitWorkdir
	autoWorktree := !splitSnapshotUsed && kind == state.TaskKindWorker && !isComputerUseReq && decision.Mode != execplane.ModeSplitRemoteShell && isolation == "" && replyToBotID == "" && hasTargetRepoRef
	if remote && resolvedProjectID == "" && isManagedWorktreeDirHint(workdir) {
		if strings.TrimSpace(req.WorkspaceID) != "" {
			workdir = ""
		} else {
			cleanupSplitSnapshot()
			return nil, fmt.Errorf("remote task workdir %q is a host-local managed worktree path; pass projectId + deviceId instead of a local worktree path", workdir)
		}
	}
	if !remote {
		if workdir == "" {
			workdir = bot.Workspace
		} else if !filepath.IsAbs(workdir) && bot.Workspace != "" {
			workdir = filepath.Join(bot.Workspace, workdir)
		}
		if callerBotID != "" && explicitWorkdir {
			if err := h.checkPrivateBotWorkdirAccess(callerBotID, workdir); err != nil {
				cleanupSplitSnapshot()
				return nil, err
			}
		}
		if autoWorktree {
			if repoRoot, isGit := worktree.RepoTopLevel(ctx, workdir); isGit {
				if headSHA, herr := worktree.RunGit(ctx, repoRoot, nil, "rev-parse", "--verify", "HEAD"); herr == nil && headSHA != "" {
					isolation = state.TaskIsolationWorktree
				}
			}
		}
	}
	if resolvedProjectID == "" {
		if proj, _, ok := h.resolveProjectForMount(deviceID, req.WorkspaceID, workdir); ok {
			resolvedProjectID = proj.ID
		}
	}
	if !projectHandoffDone && resolvedProjectID != "" && !splitSnapshotUsed && decision.Mode != execplane.ModeSplitRemoteShell {
		if handoffRes, hErr := h.prepareTaskProjectHandoff(ctx, taskProjectHandoffRequest{
			ProjectID:    resolvedProjectID,
			FromRef:      req.FromRef,
			Branch:       explicitBranch,
			DeviceID:     deviceID,
			WorkspaceID:  req.WorkspaceID,
			Workdir:      workdir,
			IncludeDirty: req.IncludeDirty,
			RippleID:     req.RippleID,
			ParentTaskID: req.ParentTaskID,
		}); hErr == nil && handoffRes != nil {
			if effectiveFromRef == "" && handoffRes.ResolvedFromRef != "" {
				effectiveFromRef = handoffRes.ResolvedFromRef
			}
			if handoffRes.DivergenceNotice != "" {
				divergenceNotice = handoffRes.DivergenceNotice
			}
		}
	}
	zzSet(placementRec.ProjectID == "" && resolvedProjectID != "", &placementRec.ProjectID, resolvedProjectID)
	var deps []string
	hasUnmetDeps := false
	seenDeps := make(map[string]bool, len(req.DependsOn))
	for _, rawDep := range req.DependsOn {
		depID := strings.TrimSpace(rawDep)
		if depID == "" || seenDeps[depID] {
			continue
		}
		depTask, found, err := h.store.GetBotTask(depID)
		if err != nil {
			cleanupSplitSnapshot()
			return nil, err
		} else if !found {
			cleanupSplitSnapshot()
			return nil, fmt.Errorf("dependency task %q not found: %w", depID, state.ErrTaskNotFound)
		}
		if depTask.Status != state.TaskStatusCompleted {
			hasUnmetDeps = true
		}
		seenDeps[depID], deps = true, append(deps, depID)
	}
	title := state.CleanExplicitTitle(req.Title, callerBotID, replyToBotID)
	if title == "" {
		if strings.TrimSpace(req.RoutineName) != "" {
			title = strings.TrimSpace(req.RoutineName)
		} else {
			title = state.CleanAutoTitle(prompt, 80)
		}
	}
	if title == "" {
		title = firstLineSummary(req.Title, 80)
	}
	parentID := strings.TrimSpace(req.ParentTaskID)
	if parentID == "" {
		parentID = callerTaskIDFromContext(ctx)
	}
	hopBotID := callerBotID
	zzSet(hopBotID == "", &hopBotID, botID)
	var hop int
	if req.hopResolved {
		hop = req.Hop
	} else if callerBotID == "" && parentID == "" && req.Hop > 0 {
		hop = req.Hop
		if active := h.effectiveCallerHop(botID, "", 0); active > hop {
			hop = active
		}
	} else {
		hop = h.effectiveCallerHop(hopBotID, parentID, req.Hop)
	}
	if parentID != "" {
		parentHop, hasParentHop := h.activeTaskHop(parentID)
		if !hasParentHop {
			parentHop = h.effectiveCallerHop(hopBotID, parentID, 0)
		}
		zzSet(parentHop+1 > hop, &hop, parentHop+1)
		if hop > MaxBotHopDepth {
			cleanupSplitSnapshot()
			return nil, fmt.Errorf("task spawn hop depth limit (%d) exceeded", MaxBotHopDepth)
		}
	}
	var deliveryGuardrail *state.TaskDeliveryGuardrail
	if enforceWake, guardrailReason := shouldEnforceWakeDelivery(kind, req.RippleID, replyToBotID, isolation, resolvedProjectID, rawWorkspaceID, explicitBranch, effectiveFromRef, permMode, explicitWorkdir, autoWorktree, req.ManagedDelivery, len(deps) > 0); enforceWake && delivery != state.TaskDeliveryWake && !req.AllowNonWake {
		deliveryGuardrail = &state.TaskDeliveryGuardrail{
			RequestedDelivery: delivery,
			EffectiveDelivery: state.TaskDeliveryWake,
			Reason:            guardrailReason,
		}
		delivery = state.TaskDeliveryWake
	}
	if !h.tryAddTask() {
		cleanupSplitSnapshot()
		return nil, ErrHubClosed
	}
	initialAction := ""
	var initialReason *state.LocalizedNotice
	if hasUnmetDeps {
		initialAction = "waiting_deps"
		initialReason = state.NewLocalizedNotice(state.TaskReasonWaitingDeps, nil)
	}
	h.tasksMu.Lock()
	task, err := h.store.CreateBotTask(state.BotTask{ID: strings.TrimSpace(req.TaskID), BotID: botID, Kind: kind, Title: title, Prompt: prompt, Status: state.TaskStatusQueued, DeviceID: deviceID, Harness: targetHarness, Model: targetModel, PermissionMode: permMode, PermissionClamp: req.PermissionClamp, StatusReason: initialReason, Workdir: workdir, WorkspaceID: strings.TrimSpace(req.WorkspaceID), ProjectID: resolvedProjectID, Isolation: isolation, BaseRef: splitBaseRef, TargetBranch: strings.TrimSpace(req.TargetBranch), LandToMain: req.LandToMain, RippleID: strings.TrimSpace(req.RippleID), Alias: strings.TrimSpace(req.Alias), Role: strings.TrimSpace(req.Role), GroupName: strings.TrimSpace(req.GroupName), LastReadSeq: req.LastReadSeq, ForkedFrom: strings.TrimSpace(req.ForkedFrom), Delivery: delivery, DeliveryGuardrail: deliveryGuardrail, ReplyToBotID: replyToBotID, ReplyDelivery: replyDelivery, DependsOn: deps, ParentTaskID: parentID, RoutineID: strings.TrimSpace(req.RoutineID), RoutineName: strings.TrimSpace(req.RoutineName), Trigger: strings.TrimSpace(req.Trigger), SlotKey: strings.TrimSpace(req.SlotKey), CurrentAction: initialAction, TimeoutSec: req.TimeoutSec, OriginHost: h.selfCanonicalScheduleID()})
	if err != nil {
		h.tasksMu.Unlock()
		cleanupSplitSnapshot()
		h.taskWg.Done()
		return nil, err
	}
	run := h.registerTaskRunLocked(task, hop, req)
	run.mu.Lock()
	run.started = false
	run.mu.Unlock()
	run.divergenceNotice = divergenceNotice
	h.tasksMu.Unlock()
	if delivery == state.TaskDeliveryWake && replyToBotID == "" {
		h.markBotCrossBotUserHandled(botID)
	}
	h.notifyDrainState()
	setupCmd := strings.TrimSpace(req.SetupCmd)
	if setupCmd == "" && strings.TrimSpace(req.RippleID) != "" {
		if r, rOk, _ := h.store.GetRipple(strings.TrimSpace(req.RippleID)); rOk && strings.TrimSpace(r.SetupCmd) != "" {
			if strings.TrimSpace(r.RepoRoot) == "" || h.isSameRippleTargetRepo(ctx, task, r) {
				setupCmd = strings.TrimSpace(r.SetupCmd)
			}
		}
	}
	if err := h.prepareTaskIsolation(ctx, &task, autoWorktree, req.IncludeDirty, setupCmd, resolvedProjectID, effectiveFromRef, explicitBranch); err != nil {
		h.tasksMu.Lock()
		h.clearTaskRunLocked(task.ID, run)
		failedIsolation := false
		if cur, hasCur, _ := h.store.GetBotTask(task.ID); !hasCur || cur.Status != state.TaskStatusCancelled {
			zzSet(hasCur, &task, cur)
			task.Status, task.Error = state.TaskStatusFailed, err.Error()
			task.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
			_ = h.store.UpdateBotTask(task)
			failedIsolation = true
		}
		if h.activeTaskRunLocked(task.ID) == nil {
			h.deleteTaskFrozenSysPromptLocked(task.ID)
		}
		h.tasksMu.Unlock()
		if failedIsolation {
			h.LogDiag("error", "task", fmt.Sprintf("Task isolation failed: %v", err), map[string]string{
				"botId":   task.BotID,
				"taskId":  task.ID,
				"kind":    string(task.Kind),
				"harness": task.Harness,
				"err":     err.Error(),
			})
		}
		close(run.done)
		h.notifyTaskWaiters(task.ID)
		h.notifyDrainState()
		h.taskWg.Done()
		cleanupSplitSnapshot()
		return nil, err
	}
	h.tasksMu.Lock()
	cur, hasCur, gErr := h.store.GetBotTask(task.ID)
	if wasCancelled := run.isCancelled() || (gErr == nil && hasCur && cur.Status == state.TaskStatusCancelled); wasCancelled {
		h.clearTaskRunLocked(task.ID, run)
		if h.activeTaskRunLocked(task.ID) == nil {
			h.deleteTaskFrozenSysPromptLocked(task.ID)
		}
		h.tasksMu.Unlock()
		h.cleanupTaskIsolation(ctx, task)
		cleanupSplitSnapshot()
		_ = h.store.UpdateBotTaskWorktree(task.ID, "", "", "", "")
		close(run.done)
		h.notifyTaskWaiters(task.ID)
		h.notifyDrainState()
		h.taskWg.Done()
		return nil, context.Canceled
	}
	if task.WorktreePath != "" || task.WorktreeBranch != "" || task.BaseRef != "" || (gErr == nil && hasCur && (task.Isolation != cur.Isolation || task.Workdir != cur.Workdir)) {
		if gErr == nil && hasCur && (task.Isolation != cur.Isolation || task.Workdir != cur.Workdir) {
			cur.Isolation, cur.Workdir, cur.WorktreePath, cur.WorktreeBranch, cur.BaseRef, cur.CheckpointRef = task.Isolation, task.Workdir, task.WorktreePath, task.WorktreeBranch, task.BaseRef, task.CheckpointRef
			_ = h.store.UpdateBotTask(cur)
			task = cur
		} else {
			if _ = h.store.UpdateBotTaskWorktree(task.ID, task.WorktreePath, task.WorktreeBranch, task.BaseRef, task.CheckpointRef); gErr == nil && hasCur {
				cur.WorktreePath = task.WorktreePath
				cur.WorktreeBranch = task.WorktreeBranch
				cur.BaseRef = task.BaseRef
				cur.CheckpointRef = task.CheckpointRef
				task = cur
			}
		}
	}
	h.tasksMu.Unlock()
	if deliveryGuardrail != nil {
		cp := *deliveryGuardrail
		task.DeliveryGuardrail = &cp
	}
	h.cacheTaskPlacement(task.ID, placementRec)
	h.HydrateTaskPlacement(&task)
	h.recordDurableTaskCreatedAndPlaced(task, placementRec)
	queuedPayload := map[string]any{"status": state.TaskStatusQueued}
	if divergenceNotice != "" {
		queuedPayload["divergenceNotice"] = divergenceNotice
		h.LogDiag("warn", "project", divergenceNotice, map[string]string{
			"projectId": resolvedProjectID,
			"taskId":    task.ID,
			"deviceId":  task.DeviceID,
		})
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, queuedPayload)
	if task.DeliveryGuardrail != nil {
		guardrailMsg := fmt.Sprintf("Delivery upgraded from %s to %s (%s) to prevent stranding unlanded dev/merge work; pass allowNonWake=true to override.", task.DeliveryGuardrail.RequestedDelivery, task.DeliveryGuardrail.EffectiveDelivery, task.DeliveryGuardrail.Reason)
		if ev, evErr := h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventNotice, map[string]any{
			"kind":              "delivery_guardrail",
			"requestedDelivery": task.DeliveryGuardrail.RequestedDelivery,
			"effectiveDelivery": task.DeliveryGuardrail.EffectiveDelivery,
			"reason":            task.DeliveryGuardrail.Reason,
			"message":           guardrailMsg,
		}); evErr == nil {
			h.broadcast(Event{Type: "task_event", BotID: task.BotID, Payload: ev})
		}
		h.LogDiag("info", "task", guardrailMsg, map[string]string{
			"taskId":            task.ID,
			"botId":             task.BotID,
			"requestedDelivery": task.DeliveryGuardrail.RequestedDelivery,
			"effectiveDelivery": task.DeliveryGuardrail.EffectiveDelivery,
			"reason":            task.DeliveryGuardrail.Reason,
		})
	}
	if task.PermissionClamp != nil {
		if ev, evErr := h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventPermissionClamped, task.PermissionClamp); evErr == nil {
			h.broadcast(Event{Type: "task_event", BotID: task.BotID, Payload: ev})
		}
	}
	h.hydrateTaskLiveState(&task)
	if run.isCancelled() {
		h.tasksMu.Lock()
		h.clearTaskRunLocked(task.ID, run)
		if h.activeTaskRunLocked(task.ID) == nil {
			h.deleteTaskFrozenSysPromptLocked(task.ID)
		}
		h.tasksMu.Unlock()
		h.cleanupTaskIsolation(ctx, task)
		cleanupSplitSnapshot()
		_ = h.store.UpdateBotTaskWorktree(task.ID, "", "", "", "")
		close(run.done)
		h.notifyTaskWaiters(task.ID)
		h.notifyDrainState()
		h.taskWg.Done()
		return nil, context.Canceled
	}
	if shouldEmitTaskStageCard(task, req.ManagedDelivery) {
		h.appendTaskStageCard(task)
	}
	run.mu.Lock()
	run.started = true
	run.mu.Unlock()
	if isBackgroundTaskRelevantForPrediction(task.Kind, task.Delivery, task.ReplyToBotID) {
		h.clearComposerPredictionIfActive(task.BotID)
	}
	h.broadcast(Event{Type: "task_created", BotID: task.BotID, Payload: task})
	taskSnapshot := task
	if req.beforeLaunch != nil {
		req.beforeLaunch(taskSnapshot)
	}
	go func(t state.BotTask) {
		if releaseSplitInFlight != nil {
			defer releaseSplitInFlight()
		}
		h.runBotTask(run, t, prompt, req, false, false, 0)
	}(task)
	return &taskSnapshot, nil
}
func shouldEmitTaskStageCard(task state.BotTask, managedDelivery bool) bool {
	if strings.TrimSpace(task.ID) == "" || strings.TrimSpace(task.BotID) == "" {
		return false
	}
	if managedDelivery {
		return false
	}
	if strings.TrimSpace(task.RippleID) != "" || strings.TrimSpace(task.ReplyToBotID) != "" {
		return false
	}
	if task.Kind != state.TaskKindWorker && task.Kind != state.TaskKindDesktop {
		return false
	}
	return !(task.Delivery == state.TaskDeliverySilent)
}
func (h *Hub) appendTaskStageCard(task state.BotTask) {
	ref := TaskStageRef(task)
	if ref == nil {
		return
	}
	sessID, turn := h.currentMessageTurnContext(task.BotID)
	h.appendBoundaryMessageAndCheckpoint(task.BotID, state.ChatMessage{
		BotID:     task.BotID,
		SessionID: sessID,
		Turn:      turn,
		Role:      "stage",
		From:      "stage",
		Text:      ref.Title,
		Stage:     ref,
		CreatedAt: h.now().UTC().Format(time.RFC3339Nano),
	})
}
func (h *Hub) AcquireTaskOp(taskID, op string, requireNotRunning bool) (func(), error) {
	taskID = strings.TrimSpace(taskID)
	h.tasksMu.Lock()
	st := h.getTaskStateLocked(taskID)
	if requireNotRunning && st != nil && st.run != nil {
		h.tasksMu.Unlock()
		return nil, fmt.Errorf("cannot %s active task; cancel it first", op)
	}
	if st != nil && st.op != "" {
		existing := st.op
		h.tasksMu.Unlock()
		return nil, fmt.Errorf("task %s already has %s in progress", taskID, existing)
	}
	doneCh := make(chan struct{})
	st = h.taskStateLocked(taskID)
	st.op, st.opDone = op, doneCh
	h.tasksMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			h.tasksMu.Lock()
			if st := h.getTaskStateLocked(taskID); st != nil {
				if st.op == op {
					st.op = ""
				}
				if st.opDone == doneCh {
					st.opDone = nil
				}
				h.gcTaskStateLocked(taskID)
			}
			h.tasksMu.Unlock()
			close(doneCh)
		})
	}, nil
}
func (h *Hub) checkPrivateBotWorkdirAccess(callerBotID, workdir string) error {
	cleanDir := evalCleanPath(workdir)
	if cleanDir == "" {
		return nil
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg == nil {
		return nil
	}
	for _, b := range h.cfg.Bots {
		if !b.PrivateSessions || b.ID == callerBotID || strings.TrimSpace(b.Workspace) == "" {
			continue
		}
		if isPathWithinDir(evalCleanPath(b.Workspace), cleanDir) {
			return fmt.Errorf("workdir falls inside private bot %q workspace: %w", b.ID, ErrForbidden)
		}
	}
	return nil
}
func mergeExternalTaskFields(dst *state.BotTask, cur state.BotTask) {
	zzSet(cur.LastReadSeq > dst.LastReadSeq, &dst.LastReadSeq, cur.LastReadSeq)
	if cur.Harness != "" && cur.Harness != dst.Harness {
		dst.Harness, dst.RuntimeSessionID, dst.LastContextWindowTokens = cur.Harness, cur.RuntimeSessionID, cur.LastContextWindowTokens
	} else if dst.RuntimeSessionID == "" {
		dst.RuntimeSessionID = cur.RuntimeSessionID
	}
	zzSet(cur.Model != dst.Model, &dst.LastContextWindowTokens, cur.LastContextWindowTokens)
	if cur.ProjectID != "" && dst.ProjectID == "" {
		dst.ProjectID = cur.ProjectID
	}
	dst.Model, dst.PermissionMode, dst.WorktreePath, dst.WorktreeBranch, dst.BaseRef = cur.Model, cur.PermissionMode, cur.WorktreePath, cur.WorktreeBranch, cur.BaseRef
	if dst.CheckpointRef == "" {
		dst.CheckpointRef = cur.CheckpointRef
	}
	if cur.LastProgressAt != "" && (dst.LastProgressAt == "" || cur.LastProgressAt >= dst.LastProgressAt) {
		dst.LastProgressAt = cur.LastProgressAt
		if cur.CurrentAction != "" {
			dst.CurrentAction = cur.CurrentAction
		}
	} else if dst.CurrentAction == "" && cur.CurrentAction != "" {
		dst.CurrentAction = cur.CurrentAction
	}
	if dst.StalledAt == "" && cur.StalledAt != "" {
		dst.StalledAt = cur.StalledAt
	}
	if dst.StallAlertCardID == "" && cur.StallAlertCardID != "" {
		dst.StallAlertCardID = cur.StallAlertCardID
	}
	if dst.RecoveryState == "" && cur.RecoveryState != "" {
		dst.RecoveryState = cur.RecoveryState
	}
	if dst.TimeoutSec == 0 && cur.TimeoutSec > 0 {
		dst.TimeoutSec = cur.TimeoutSec
	}
	if dst.RecoverySummary == "" && cur.RecoverySummary != "" {
		dst.RecoverySummary = cur.RecoverySummary
	}
	if cur.StallMeta != nil {
		dst.StallMeta = mergeTaskStallMeta(dst.StallMeta, cur.StallMeta)
	}
}
func mergeRunProgressIntoTask(dst *state.BotTask, run *activeTaskRun) {
	if dst == nil || run == nil {
		return
	}
	lp, act, _, _ := run.progressSnapshot()
	if lp != "" && (dst.LastProgressAt == "" || lp >= dst.LastProgressAt) {
		dst.LastProgressAt = lp
		if act != "" {
			dst.CurrentAction = act
		}
	} else if dst.CurrentAction == "" && act != "" {
		dst.CurrentAction = act
	}
	if meta := run.stallMetaSnapshot(); meta != nil {
		dst.StallMeta = mergeTaskStallMeta(dst.StallMeta, meta)
	}
}
func (h *Hub) registerTaskRunLocked(task state.BotTask, hop int, req TaskSpawnRequest) *activeTaskRun {
	baseCtx := h.taskBaseCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	_, cancel := context.WithCancel(baseCtx)
	run := &activeTaskRun{
		taskID: task.ID, botID: task.BotID, kind: task.Kind, deviceID: task.DeviceID,
		alias: strings.TrimSpace(task.Alias), title: strings.TrimSpace(task.Title), rippleID: strings.TrimSpace(task.RippleID),
		replyToBotID: strings.TrimSpace(task.ReplyToBotID),
		hop: hop, cancel: cancel, done: make(chan struct{}), started: true, req: req,
	}
	run.setQueued(task.Status == state.TaskStatusQueued)
	if task.StallMeta != nil {
		run.stallCheckCount = task.StallMeta.CheckCount
		run.consecutiveStallCheckCount = task.StallMeta.ConsecutiveCheckCount
		run.stallProgressEpoch = task.StallMeta.ProgressEpoch
		run.keepWaitingCount = task.StallMeta.KeepWaitingCount
		if ts, ok := parseTimestamp(task.StallMeta.ActionStartedAt); ok {
			run.actionStartedAt = ts
		}
		if ts, ok := parseTimestamp(task.StallMeta.LastKeepWaitingAt); ok {
			run.lastKeepWaitingAt = ts
		}
		if ts, ok := parseTimestamp(task.StallMeta.SnoozedUntil); ok {
			run.stallSnoozedUntil = ts
		}
		if ts, ok := parseTimestamp(task.StallMeta.HardStopDeadline); ok {
			run.hardStopDeadline = ts
		}
		if len(task.StallMeta.KeepWaitingHistory) > 0 {
			run.keepWaitingHistory = append([]state.TaskKeepWaitingRecord(nil), task.StallMeta.KeepWaitingHistory...)
		}
	}
	h.taskStateLocked(task.ID).run = run
	delete(h.fencedTasks, task.ID)
	return run
}
func (h *Hub) SendToTask(ctx context.Context, taskID, message string) (*state.BotTask, error) {
	return h.SendToTaskWithOptions(ctx, taskID, message, TaskSendOptions{})
}
func (h *Hub) SendToTaskWithOptions(ctx context.Context, taskID, message string, opts TaskSendOptions) (*state.BotTask, error) {
	tk, _, err := h.SendToTaskWithReceipt(ctx, taskID, message, opts)
	return tk, err
}
func (h *Hub) acquireTaskClientMsgFlight(ctx context.Context, taskID, clientMsgID string) (func(), error) {
	if h == nil || taskID == "" || clientMsgID == "" {
		return func() {}, nil
	}
	for {
		h.tasksMu.Lock()
		if st := h.getTaskStateLocked(taskID); st != nil {
			if waitCh, busy := st.clientMsgInFlight[clientMsgID]; busy {
				h.tasksMu.Unlock()
				select {
				case <-waitCh:
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
		}
		st := h.taskStateLocked(taskID)
		if st.clientMsgInFlight == nil {
			st.clientMsgInFlight = make(map[string]chan struct{})
		}
		doneCh := make(chan struct{})
		st.clientMsgInFlight[clientMsgID] = doneCh
		h.tasksMu.Unlock()
		return func() {
			h.tasksMu.Lock()
			if st := h.getTaskStateLocked(taskID); st != nil && st.clientMsgInFlight[clientMsgID] == doneCh {
				delete(st.clientMsgInFlight, clientMsgID)
				if len(st.clientMsgInFlight) == 0 {
					st.clientMsgInFlight = nil
				}
				h.gcTaskStateLocked(taskID)
			}
			h.tasksMu.Unlock()
			close(doneCh)
		}, nil
	}
}

func (h *Hub) findExistingTaskClientMsg(taskID, clientMsgID string) (SendReceipt, bool) {
	if h == nil || taskID == "" || clientMsgID == "" {
		return SendReceipt{}, false
	}
	if h.store != nil {
		if d, ok := h.store.FindActiveDeliveryByClientMsgID(state.DeliveryTargetTask, taskID, clientMsgID); ok {
			p := decodeTaskDeliveryPayload(d.PayloadJSON)
			if p.EventSeq > 0 {
				return SendReceipt{ClientMsgID: clientMsgID, AppliedMode: AppliedDeliveryStarted, Deduplicated: true}, true
			}
			applied := AppliedDeliveryQueued
			if d.Mode == state.DeliveryModeQueuedFront {
				applied = AppliedDeliveryQueuedFront
			}
			return SendReceipt{ClientMsgID: clientMsgID, AppliedMode: applied, QueueItemID: d.ID, Deduplicated: true}, true
		}
		if ev, ok := h.store.FindTaskMessageEventByClientMsgID(taskID, clientMsgID); ok {
			applied := AppliedDeliveryStarted
			if m, ok := ev.Payload.(map[string]any); ok {
				if intent, _ := m["intent"].(string); intent == "steer" {
					applied = AppliedDeliverySteered
				}
			}
			return SendReceipt{ClientMsgID: clientMsgID, AppliedMode: applied, Deduplicated: true}, true
		}
	}
	return SendReceipt{}, false
}

type taskOpPolicy int

const (
	taskOpReject taskOpPolicy = iota
	taskOpWait
)

type taskWakeSpec struct {
	opPolicy                 taskOpPolicy
	hop                      int
	prompt                   string
	clientMsgID              string
	ignoreMissingOrNonWorker bool
	allowDesktopRunning      bool
	requirePendingOnIdle     bool
	enqueueBeforeIdleChecks  bool
	allowPausedQuotaEnqueue  bool
	rejectClosedEarly        bool
	cancelledRunningErr      string
	cancelledIdleErr         string
	trySteer                 func(ctx context.Context, run *activeTaskRun) (steered bool, task *state.BotTask, receipt SendReceipt, err error)
	enqueueRunning           func(taskID string) (receipt SendReceipt, broadcastTask bool, err error)
	prepareIdleWake          func(latest *state.BotTask) (firstClaimLimit int, postBroadcast func(), err error)
	rollbackEnqueued         func()
}

func buildWakeTaskSpawnRequest(latest state.BotTask, prompt string) TaskSpawnRequest {
	return TaskSpawnRequest{
		BotID: latest.BotID, Kind: latest.Kind, Title: latest.Title, Prompt: prompt,
		DeviceID: latest.DeviceID, WorkspaceID: latest.WorkspaceID, ProjectID: latest.ProjectID, Isolation: latest.Isolation,
		RippleID: latest.RippleID, Alias: latest.Alias, Role: latest.Role, GroupName: latest.GroupName,
		Harness: latest.Harness, Model: latest.Model, PermissionMode: latest.PermissionMode,
		Workdir: latest.Workdir, Delivery: latest.Delivery, ReplyToBotID: latest.ReplyToBotID,
		ReplyDelivery: latest.ReplyDelivery,
	}
}

func (h *Hub) wakeOrDeliverTask(ctx context.Context, taskID string, spec taskWakeSpec) (*state.BotTask, SendReceipt, error) {
	if spec.rejectClosedEarly && h.isClosed() {
		return nil, SendReceipt{}, ErrHubClosed
	}
	if h.store == nil {
		return nil, SendReceipt{}, errors.New("state store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, SendReceipt{}, state.ErrTaskNotFound
	}
	triedSteer := false
	checkedWTPath := ""
	keepEnqueued := false
	defer func() {
		if !keepEnqueued && spec.rollbackEnqueued != nil {
			spec.rollbackEnqueued()
		}
	}()

	rollbackRun := func(id string, run *activeTaskRun) {
		h.tasksMu.Lock()
		h.clearTaskRunLocked(id, run)
		h.tasksMu.Unlock()
		close(run.done)
		h.notifyTaskWaiters(id)
		h.taskWg.Done()
	}

	for {
		h.tasksMu.Lock()
		st := h.getTaskStateLocked(taskID)
		var activeOp string
		var opDone chan struct{}
		var activeRun *activeTaskRun
		if st != nil {
			activeOp, opDone, activeRun = st.op, st.opDone, st.run
		}
		if activeOp != "" {
			h.tasksMu.Unlock()
			if spec.opPolicy == taskOpReject {
				return nil, SendReceipt{}, fmt.Errorf("cannot send message while task %s is in progress", activeOp)
			}
			select {
			case <-opDone:
				continue
			case <-ctx.Done():
				return nil, SendReceipt{}, ctx.Err()
			}
		}
		if activeRun != nil {
			activeRun.mu.Lock()
			cancelled := activeRun.cancelled
			finishing := activeRun.finishing
			waitDone := activeRun.done
			activeRun.mu.Unlock()
			h.tasksMu.Unlock()

			if cancelled {
				_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, taskID)
				if spec.ignoreMissingOrNonWorker {
					return nil, SendReceipt{}, nil
				}
				return nil, SendReceipt{}, errors.New(spec.cancelledRunningErr)
			}
			if !finishing {
				if spec.trySteer != nil && !triedSteer {
					triedSteer = true
					steered, steeredTask, receipt, steerErr := spec.trySteer(ctx, activeRun)
					if steerErr != nil {
						return nil, SendReceipt{}, steerErr
					}
					if steered {
						keepEnqueued = true
						return steeredTask, receipt, nil
					}
					continue
				}
				var receipt SendReceipt
				var broadcastTask bool
				if spec.enqueueRunning != nil {
					var enqErr error
					receipt, broadcastTask, enqErr = spec.enqueueRunning(taskID)
					if enqErr != nil {
						return nil, SendReceipt{}, enqErr
					}
				}
				// Enqueue-then-recheck: verify activeRun did not enter finishing/exit during DB enqueue.
				h.tasksMu.Lock()
				stillRunning := false
				runCancelled := false
				if h.activeTaskRunLocked(taskID) == activeRun {
					activeRun.mu.Lock()
					runCancelled = activeRun.cancelled
					stillRunning = !activeRun.finishing && !activeRun.cancelled
					activeRun.mu.Unlock()
				} else {
					runCancelled = activeRun.isCancelled()
				}
				h.tasksMu.Unlock()
				if stillRunning {
					keepEnqueued = true
					latest, _, _ := h.store.GetBotTask(taskID)
					if broadcastTask {
						h.hydrateTaskLiveState(&latest)
						h.broadcast(Event{Type: "task_updated", BotID: latest.BotID, Payload: latest})
					}
					return &latest, receipt, nil
				}
				if runCancelled {
					_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, taskID)
					if spec.ignoreMissingOrNonWorker {
						return nil, SendReceipt{}, nil
					}
					return nil, SendReceipt{}, errors.New(spec.cancelledRunningErr)
				}
				select {
				case <-waitDone:
					continue
				case <-ctx.Done():
					return nil, SendReceipt{}, ctx.Err()
				}
			}
			if spec.allowPausedQuotaEnqueue {
				if cur, found, _ := h.store.GetBotTask(taskID); found && cur.Status == state.TaskStatusPausedQuota {
					if spec.enqueueRunning != nil {
						if _, _, enqErr := spec.enqueueRunning(taskID); enqErr != nil {
							return nil, SendReceipt{}, enqErr
						}
					}
					keepEnqueued = true
					return nil, SendReceipt{}, nil
				}
			}
			select {
			case <-waitDone:
				continue
			case <-ctx.Done():
				return nil, SendReceipt{}, ctx.Err()
			}
		}
		h.tasksMu.Unlock()

		// Idle path: perform all DB reads, remote node validation, and os.Stat outside tasksMu.
		latest, found, gerr := h.store.GetBotTask(taskID)
		if gerr != nil {
			return nil, SendReceipt{}, gerr
		}
		if !found {
			if spec.ignoreMissingOrNonWorker {
				return nil, SendReceipt{}, nil
			}
			return nil, SendReceipt{}, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
		}
		if latest.Kind != state.TaskKindWorker {
			if spec.ignoreMissingOrNonWorker {
				return nil, SendReceipt{}, nil
			}
			if spec.allowDesktopRunning && latest.Kind == state.TaskKindDesktop {
				return nil, SendReceipt{}, errors.New("cannot send follow-up message to finished desktop task (desktop tasks only accept messages while running)")
			}
			if spec.allowDesktopRunning {
				return nil, SendReceipt{}, fmt.Errorf("cannot send follow-up message to %s task (only worker tasks support follow-ups)", latest.Kind)
			}
			return nil, SendReceipt{}, fmt.Errorf("cannot wake %s task", latest.Kind)
		}
		if latest.Status == state.TaskStatusCancelled {
			_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, taskID)
			if spec.ignoreMissingOrNonWorker {
				return nil, SendReceipt{}, nil
			}
			return nil, SendReceipt{}, errors.New(spec.cancelledIdleErr)
		}
		if spec.ignoreMissingOrNonWorker && latest.Status == state.TaskStatusFailed {
			return nil, SendReceipt{}, nil
		}
		if spec.enqueueBeforeIdleChecks && spec.enqueueRunning != nil {
			if _, _, enqErr := spec.enqueueRunning(latest.ID); enqErr != nil {
				return nil, SendReceipt{}, enqErr
			}
		}
		if spec.allowPausedQuotaEnqueue && latest.Status == state.TaskStatusPausedQuota {
			keepEnqueued = true
			return nil, SendReceipt{}, nil
		}
		if spec.requirePendingOnIdle {
			pending, pErr := h.store.ListPendingDeliveries(state.DeliveryTargetTask, latest.ID, 1)
			if pErr != nil {
				return nil, SendReceipt{}, pErr
			}
			if len(pending) == 0 {
				return &latest, SendReceipt{}, nil
			}
		}
		if h.isClosed() {
			return nil, SendReceipt{}, ErrHubClosed
		}
		if isRemoteAgentTask(latest.Kind, latest.DeviceID) {
			info, err := h.validateRemoteAgentNodeWithContext(ctx, latest.DeviceID)
			if err != nil {
				return nil, SendReceipt{}, err
			}
			if latest.Isolation == state.TaskIsolationWorktree || latest.Isolation == state.TaskIsolationTempDir {
				if !info.HasCapability(protocol.CapNodeWorktrees) {
					return nil, SendReceipt{}, &protocol.UpgradeError{Code: protocol.ErrCodeNodeUpgradeRequired, RequiredCapability: protocol.CapNodeWorktrees, Message: fmt.Sprintf("remote node %q is outdated and does not support isolated worktrees", latest.DeviceID)}
				}
				if strings.TrimSpace(latest.WorktreePath) == "" {
					if spec.allowDesktopRunning {
						return nil, SendReceipt{}, errors.New("cannot send follow-up message to task whose isolated workspace was removed")
					}
					return nil, SendReceipt{}, errors.New("isolated task workspace was removed")
				}
			}
		}
		if !isRemoteAgentTask(latest.Kind, latest.DeviceID) && (latest.Isolation == state.TaskIsolationWorktree || latest.Isolation == state.TaskIsolationTempDir) {
			if strings.TrimSpace(latest.WorktreePath) == "" {
				if spec.allowDesktopRunning {
					return nil, SendReceipt{}, errors.New("cannot send follow-up message to task whose isolated workspace was removed")
				}
				return nil, SendReceipt{}, errors.New("isolated task workspace was removed")
			}
			if latest.WorktreePath != checkedWTPath {
				if info, statErr := os.Stat(latest.WorktreePath); statErr != nil || !info.IsDir() {
					if spec.allowDesktopRunning {
						return nil, SendReceipt{}, errors.New("cannot send follow-up message: isolated task workspace is missing")
					}
					return nil, SendReceipt{}, errors.New("isolated task workspace is missing")
				}
				checkedWTPath = latest.WorktreePath
			}
		}

		// Reserve the run slot atomically under tasksMu (zero I/O).
		h.tasksMu.Lock()
		if st := h.getTaskStateLocked(taskID); st != nil {
			if st.op != "" {
				op, opDone := st.op, st.opDone
				h.tasksMu.Unlock()
				if spec.opPolicy == taskOpReject {
					return nil, SendReceipt{}, fmt.Errorf("cannot send message while task %s is in progress", op)
				}
				select {
				case <-opDone:
					continue
				case <-ctx.Done():
					return nil, SendReceipt{}, ctx.Err()
				}
			}
			if st.run != nil {
				h.tasksMu.Unlock()
				continue
			}
		}
		if !h.tryAddTask() {
			h.tasksMu.Unlock()
			return nil, SendReceipt{}, ErrHubClosed
		}
		req := buildWakeTaskSpawnRequest(latest, spec.prompt)
		run := h.registerTaskRunLocked(latest, spec.hop, req)
		if st := h.getTaskStateLocked(latest.ID); st != nil {
			st.queueHeld = false
		}
		h.tasksMu.Unlock()

		// Re-verify DB state after reserving run slot (guards against CancelTask racing before reservation).
		fresh, freshFound, freshErr := h.store.GetBotTask(latest.ID)
		if freshErr != nil {
			rollbackRun(latest.ID, run)
			return nil, SendReceipt{}, freshErr
		}
		if !freshFound {
			rollbackRun(latest.ID, run)
			if spec.ignoreMissingOrNonWorker {
				return nil, SendReceipt{}, nil
			}
			return nil, SendReceipt{}, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
		}
		if run.isCancelled() || fresh.Status == state.TaskStatusCancelled {
			_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, latest.ID)
			rollbackRun(latest.ID, run)
			if spec.ignoreMissingOrNonWorker {
				return nil, SendReceipt{}, nil
			}
			return nil, SendReceipt{}, errors.New(spec.cancelledIdleErr)
		}
		if spec.ignoreMissingOrNonWorker && fresh.Status == state.TaskStatusFailed {
			rollbackRun(latest.ID, run)
			return nil, SendReceipt{}, nil
		}
		if spec.allowPausedQuotaEnqueue && fresh.Status == state.TaskStatusPausedQuota {
			keepEnqueued = true
			rollbackRun(latest.ID, run)
			return nil, SendReceipt{}, nil
		}
		if fresh.WorktreePath != latest.WorktreePath || fresh.DeviceID != latest.DeviceID {
			rollbackRun(latest.ID, run)
			continue
		}
		latest = fresh
		var firstClaimLimit int
		var postBroadcast func()
		if spec.prepareIdleWake != nil {
			if run.isCancelled() {
				_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, latest.ID)
				rollbackRun(latest.ID, run)
				if spec.ignoreMissingOrNonWorker {
					return nil, SendReceipt{}, nil
				}
				return nil, SendReceipt{}, errors.New(spec.cancelledIdleErr)
			}
			var pErr error
			firstClaimLimit, postBroadcast, pErr = spec.prepareIdleWake(&latest)
			if pErr != nil {
				rollbackRun(latest.ID, run)
				return nil, SendReceipt{}, pErr
			}
		}
		if run.isCancelled() {
			_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, latest.ID)
			rollbackRun(latest.ID, run)
			if spec.ignoreMissingOrNonWorker {
				return nil, SendReceipt{}, nil
			}
			return nil, SendReceipt{}, errors.New(spec.cancelledIdleErr)
		}
		latest.Status, latest.Error, latest.FinishedAt, latest.InjectedAt, latest.CheckpointRef, latest.StalledAt = state.TaskStatusQueued, "", "", "", "", ""
		if latest.CurrentAction == "host_offline" {
			latest.CurrentAction = ""
		}
		if latest.RecoveryState == state.TaskRecoveryDeviceOffline {
			latest.RecoveryState = ""
		}
		run.setQueued(true)
		updated, uerr := h.store.UpdateBotTaskIfNotCancelled(latest)
		if uerr != nil {
			rollbackRun(latest.ID, run)
			return nil, SendReceipt{}, uerr
		}
		if !updated {
			cur, foundAfter, _ := h.store.GetBotTask(latest.ID)
			rollbackRun(latest.ID, run)
			if !foundAfter {
				if spec.ignoreMissingOrNonWorker {
					return nil, SendReceipt{}, nil
				}
				return nil, SendReceipt{}, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
			}
			if cur.Status == state.TaskStatusCancelled || run.isCancelled() {
				_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, latest.ID)
				if spec.ignoreMissingOrNonWorker {
					return nil, SendReceipt{}, nil
				}
				return nil, SendReceipt{}, errors.New(spec.cancelledIdleErr)
			}
			return nil, SendReceipt{}, fmt.Errorf("task %q state changed during wake", taskID)
		}
		if run.isCancelled() {
			_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, latest.ID)
			rollbackRun(latest.ID, run)
			if spec.ignoreMissingOrNonWorker {
				return nil, SendReceipt{}, nil
			}
			return nil, SendReceipt{}, errors.New(spec.cancelledIdleErr)
		}
		keepEnqueued = true
		req = buildWakeTaskSpawnRequest(latest, spec.prompt)
		_, _ = h.store.AppendBotTaskEvent(latest.ID, latest.BotID, state.TaskEventStatus, map[string]any{"status": state.TaskStatusQueued})
		if postBroadcast != nil {
			postBroadcast()
		}
		h.notifyDrainState()
		h.hydrateTaskLiveState(&latest)
		h.broadcast(Event{Type: "task_updated", BotID: latest.BotID, Payload: latest})
		go h.runBotTask(run, latest, "", req, true, true, firstClaimLimit)
		return &latest, SendReceipt{ClientMsgID: spec.clientMsgID, AppliedMode: AppliedDeliveryStarted}, nil
	}
}

func (h *Hub) SendToTaskWithReceipt(ctx context.Context, taskID, message string, opts TaskSendOptions) (*state.BotTask, SendReceipt, error) {
	if h.isClosed() {
		return nil, SendReceipt{}, ErrHubClosed
	}
	if h.IsDraining() {
		return nil, SendReceipt{}, ErrHubDraining
	}
	if h.store == nil {
		return nil, SendReceipt{}, errors.New("state store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	clientMsgID, err := NormalizeClientMsgID(opts.ClientMsgID)
	if err != nil {
		return nil, SendReceipt{}, err
	}
	opts.ClientMsgID = clientMsgID
	taskID, message = strings.TrimSpace(taskID), strings.TrimSpace(message)
	if taskID == "" {
		return nil, SendReceipt{}, state.ErrTaskNotFound
	}
	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		return nil, SendReceipt{}, err
	}
	if !ok {
		return nil, SendReceipt{}, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	if clientMsgID != "" {
		releaseFlight, ferr := h.acquireTaskClientMsgFlight(ctx, task.ID, clientMsgID)
		if ferr != nil {
			return nil, SendReceipt{}, ferr
		}
		defer releaseFlight()
		if dupReceipt, dup := h.findExistingTaskClientMsg(task.ID, clientMsgID); dup {
			if latest, found, gerr := h.store.GetBotTask(task.ID); gerr == nil && found {
				task = latest
			}
			h.hydrateTaskLiveState(&task)
			return &task, dupReceipt, nil
		}
	}
	if task.Kind != state.TaskKindWorker && task.Kind != state.TaskKindDesktop {
		return nil, SendReceipt{}, fmt.Errorf("cannot send follow-up message to %s task (only worker tasks and active desktop tasks support follow-ups)", task.Kind)
	}
	if task.Status == state.TaskStatusCancelled {
		return nil, SendReceipt{}, errors.New("cannot send message to cancelled task")
	}
	media, atts, err := h.resolveInboundAttachments(opts.MediaIDs)
	if err != nil {
		return nil, SendReceipt{}, err
	}
	if message == "" && len(atts) == 0 {
		return nil, SendReceipt{}, errors.New("message or attachments is required")
	}
	if len(opts.MediaIDs) > 0 && len(atts) > 0 {
		h.commitInboundAttachments(opts.MediaIDs, "", "")
	}
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		hasWorktree := task.Isolation == state.TaskIsolationWorktree || strings.TrimSpace(task.WorktreeBranch) != ""
		offlinePaused := (task.Status == state.TaskStatusPausedOffline || task.RecoveryState == state.TaskRecoveryDeviceOffline) && !h.isPeerHostOnline(task.DeviceID)
		tryTakeover := func(origErr error) error {
			if !hasWorktree {
				if origErr != nil {
					return origErr
				}
				return fmt.Errorf("remote device %q is offline", task.DeviceID)
			}
			takeoverRes, tErr := h.TakeoverTaskWorktree(ctx, task.ID)
			if tErr != nil || takeoverRes == nil {
				if origErr != nil {
					return origErr
				}
				return tErr
			}
			if latest, found, gerr := h.store.GetBotTask(task.ID); gerr == nil && found {
				task = latest
			}
			if takeoverRes.WorktreeSync != nil && takeoverRes.WorktreeSync.Warning != "" {
				message = "[Worktree Failover Notice: " + takeoverRes.WorktreeSync.Warning + "]\n\n" + message
			}
			return nil
		}
		if offlinePaused {
			if tErr := tryTakeover(nil); tErr != nil {
				return nil, SendReceipt{}, tErr
			}
		} else {
			info, err := h.validateRemoteAgentNodeWithContext(ctx, task.DeviceID)
			if err != nil {
				if isOfflineNodeError(err) || task.Status == state.TaskStatusPausedOffline || task.RecoveryState == state.TaskRecoveryDeviceOffline {
					if tErr := tryTakeover(err); tErr != nil {
						return nil, SendReceipt{}, tErr
					}
				} else {
					return nil, SendReceipt{}, err
				}
			} else if task.Isolation == state.TaskIsolationWorktree || task.Isolation == state.TaskIsolationTempDir {
				if !info.HasCapability(protocol.CapNodeWorktrees) {
					return nil, SendReceipt{}, &protocol.UpgradeError{Code: protocol.ErrCodeNodeUpgradeRequired, RequiredCapability: protocol.CapNodeWorktrees, Message: fmt.Sprintf("remote node %q is outdated and does not support isolated worktrees", task.DeviceID)}
				}
				if strings.TrimSpace(task.WorktreePath) == "" {
					return nil, SendReceipt{}, errors.New("cannot send follow-up message to task whose isolated workspace was removed")
				}
			}
		}
	}
	callerTaskID, callerBotID := callerTaskIDFromContext(ctx), callerBotIDFromContext(ctx)
	hop := max(0, opts.Hop)
	if callerBotID != "" || callerTaskID != "" {
		hop = h.effectiveCallerHop(callerBotID, callerTaskID, hop)
	}
	userEventPayload := func(intent string) map[string]any {
		ev := map[string]any{"role": "user", "text": message}
		if len(media) > 0 {
			ev["media"] = media
		}
		if intent != "" {
			ev["intent"] = intent
		}
		if clientMsgID != "" {
			ev["clientMsgId"] = clientMsgID
		}
		return ev
	}
	source := strings.TrimSpace(opts.Source)
	zzSet(source == "", &source, "followup")
	reqMode := normalizeDeliveryMode(opts.Mode)
	if reqMode == DeliveryModeAuto {
		if callerBotID != "" || callerTaskID != "" || source == "ripple" || strings.HasPrefix(source, "bot:") {
			reqMode = DeliveryModeQueue
		} else {
			reqMode = h.DefaultRunningSendMode()
		}
	}
	slash := isSlashPrompt(message)
	wantsSteer := !slash && reqMode == DeliveryModeSteer
	if !isRemoteAgentTask(task.Kind, task.DeviceID) && (task.Isolation == state.TaskIsolationWorktree || task.Isolation == state.TaskIsolationTempDir) {
		if strings.TrimSpace(task.WorktreePath) == "" {
			if task.Isolation == state.TaskIsolationWorktree && strings.TrimSpace(task.WorktreeBranch) != "" {
				if takeoverRes, tErr := h.TakeoverTaskWorktree(ctx, task.ID); tErr == nil && takeoverRes != nil {
					if latest, found, gerr := h.store.GetBotTask(task.ID); gerr == nil && found {
						task = latest
					}
					if takeoverRes.WorktreeSync != nil && takeoverRes.WorktreeSync.Warning != "" {
						message = "[Worktree Failover Notice: " + takeoverRes.WorktreeSync.Warning + "]\n\n" + message
					}
				} else {
					return nil, SendReceipt{}, errors.New("cannot send follow-up message to task whose isolated workspace was removed")
				}
			} else {
				return nil, SendReceipt{}, errors.New("cannot send follow-up message to task whose isolated workspace was removed")
			}
		} else if info, statErr := os.Stat(task.WorktreePath); statErr != nil || !info.IsDir() {
			if task.Isolation == state.TaskIsolationWorktree {
				if takeoverRes, tErr := h.TakeoverTaskWorktree(ctx, task.ID); tErr == nil && takeoverRes != nil {
					if latest, found, gerr := h.store.GetBotTask(task.ID); gerr == nil && found {
						task = latest
					}
					if takeoverRes.WorktreeSync != nil && takeoverRes.WorktreeSync.Warning != "" {
						message = "[Worktree Failover Notice: " + takeoverRes.WorktreeSync.Warning + "]\n\n" + message
					}
				} else {
					return nil, SendReceipt{}, errors.New("cannot send follow-up message: isolated task workspace is missing")
				}
			} else {
				return nil, SendReceipt{}, errors.New("cannot send follow-up message: isolated task workspace is missing")
			}
		}
	}
	enqueued := false
	var enqueuedID int64
	var enqueuedReceipt SendReceipt
	return h.wakeOrDeliverTask(ctx, task.ID, taskWakeSpec{
		opPolicy:            taskOpReject,
		hop:                 hop,
		prompt:              message,
		clientMsgID:         clientMsgID,
		allowDesktopRunning: true,
		rejectClosedEarly:   true,
		cancelledRunningErr: "cannot send message to cancelled task",
		cancelledIdleErr:    "cannot send message to cancelled task",
		rollbackEnqueued: func() {
			if enqueuedID > 0 {
				_, _, _ = h.store.DeletePendingDelivery(state.DeliveryTargetTask, task.ID, enqueuedID)
				enqueuedID = 0
				enqueued = false
			}
		},
		trySteer: func(ctx context.Context, run *activeTaskRun) (bool, *state.BotTask, SendReceipt, error) {
			if !wantsSteer || !h.taskSupportsSteer(task) {
				return false, nil, SendReceipt{}, nil
			}
			steerAtts := atts
			if len(atts) > 0 {
				steerAtts, _ = h.MaterializeAttachmentsForTask(task.ID, atts)
			}
			if steered, _, _, _ := run.steer.trySteer(ctx, message, steerAtts); steered {
				ev, _ := h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventMessage, userEventPayload("steer"))
				if ev.Seq > 0 {
					run.addPendingSteerEvent(ev.Seq)
				}
				h.hydrateTaskLiveState(&task)
				h.broadcast(Event{Type: "task_event", BotID: task.BotID, Payload: ev})
				h.broadcast(Event{Type: "turn_steered", BotID: task.BotID, Payload: map[string]any{"botId": task.BotID, "taskId": task.ID, "text": message}})
				h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
				return true, &task, SendReceipt{ClientMsgID: clientMsgID, AppliedMode: AppliedDeliverySteered}, nil
			}
			wantsSteer = false
			return false, nil, SendReceipt{}, nil
		},
		enqueueRunning: func(targetID string) (SendReceipt, bool, error) {
			if enqueued {
				return enqueuedReceipt, true, nil
			}
			deliveryMode, appliedMode := state.DeliveryModeQueue, AppliedDeliveryQueued
			if reqMode == DeliveryModeSteer && !slash {
				deliveryMode, appliedMode = state.DeliveryModeQueuedFront, AppliedDeliveryQueuedFront
			}
			priority := deliveryPriorityForTask(source, deliveryMode)
			d, enqErr := h.store.EnqueueAgentDelivery(state.AgentDelivery{
				TargetKind:  state.DeliveryTargetTask,
				TargetID:    targetID,
				Source:      source,
				BoardSeq:    opts.BoardSeq,
				Priority:    priority,
				Mode:        deliveryMode,
				PayloadJSON: encodeTaskDeliveryPayload(taskDeliveryPayload{Text: message, Media: media, Attachments: atts, ClientMsgID: clientMsgID}),
			})
			if enqErr != nil {
				return SendReceipt{}, false, enqErr
			}
			enqueued = true
			enqueuedID = d.ID
			enqueuedReceipt = SendReceipt{ClientMsgID: clientMsgID, AppliedMode: appliedMode, QueueItemID: d.ID}
			return enqueuedReceipt, true, nil
		},
		prepareIdleWake: func(latest *state.BotTask) (int, func(), error) {
			if latest.CheckpointRef != "" {
				_ = h.store.UpdateBotTaskCheckpoint(latest.ID, "")
				latest.CheckpointRef = ""
			}
			if enqueued {
				return 0, nil, nil
			}
			priorPending, _ := h.store.ListPendingDeliveries(state.DeliveryTargetTask, latest.ID, 1000)
			priorCount := len(priorPending)
			userEv, _ := h.store.AppendBotTaskEvent(latest.ID, latest.BotID, state.TaskEventMessage, userEventPayload(""))
			d, enqErr := h.store.EnqueueAgentDelivery(state.AgentDelivery{
				TargetKind:  state.DeliveryTargetTask,
				TargetID:    latest.ID,
				Source:      source,
				BoardSeq:    opts.BoardSeq,
				Priority:    deliveryPriorityForTask(source, state.DeliveryModeQueue),
				Mode:        state.DeliveryModeQueue,
				PayloadJSON: encodeTaskDeliveryPayload(taskDeliveryPayload{Text: message, Media: media, Attachments: atts, EventSeq: userEv.Seq, ClientMsgID: clientMsgID}),
			})
			if enqErr != nil {
				return 0, nil, enqErr
			}
			enqueued = true
			enqueuedID = d.ID
			postBroadcast := func() {
				if userEv.Seq > 0 {
					h.broadcast(Event{Type: "task_event", BotID: latest.BotID, Payload: userEv})
				}
			}
			return priorCount, postBroadcast, nil
		},
	})
}
func (h *Hub) enqueueRippleTaskDeliveryAndWake(ctx context.Context, taskID, rippleID string, boardSeq int64) error {
	if h.store == nil {
		return errors.New("state store unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return state.ErrTaskNotFound
	}
	enqueued := false
	var enqueuedID int64
	enqueueOnce := func(targetID string) (SendReceipt, bool, error) {
		if enqueued {
			return SendReceipt{}, false, nil
		}
		d, err := h.store.EnqueueAgentDelivery(state.AgentDelivery{
			TargetKind:  state.DeliveryTargetTask,
			TargetID:    targetID,
			Source:      "ripple:" + strings.TrimSpace(rippleID),
			BoardSeq:    boardSeq,
			PayloadJSON: "{}",
		})
		if err != nil {
			return SendReceipt{}, false, err
		}
		enqueued = true
		enqueuedID = d.ID
		return SendReceipt{}, false, nil
	}
	_, _, err := h.wakeOrDeliverTask(ctx, taskID, taskWakeSpec{
		opPolicy:                 taskOpWait,
		ignoreMissingOrNonWorker: true,
		enqueueBeforeIdleChecks:  true,
		allowPausedQuotaEnqueue:  true,
		rollbackEnqueued: func() {
			if enqueuedID > 0 {
				_, _, _ = h.store.DeletePendingDelivery(state.DeliveryTargetTask, taskID, enqueuedID)
				enqueuedID = 0
				enqueued = false
			}
		},
		trySteer: func(ctx context.Context, run *activeTaskRun) (bool, *state.BotTask, SendReceipt, error) {
			if task, ok, _ := h.store.GetBotTask(taskID); ok && h.taskSupportsSteer(task) {
				if r, rok, _ := h.store.GetRipple(rippleID); rok {
					afterSeq := task.LastReadSeq
					zzSet(boardSeq > 0 && afterSeq >= boardSeq, &afterSeq, boardSeq-1)
					if digest, deliveredSeq := h.buildRippleUnreadDigestForMember(r, afterSeq, boardSeq, task.ID); strings.TrimSpace(digest) != "" {
						if steered, _, _, _ := run.steer.trySteer(ctx, digest, nil); steered {
							if deliveredSeq > task.LastReadSeq {
								_ = h.store.UpdateBotTaskLastReadSeq(task.ID, deliveredSeq)
								task.LastReadSeq = deliveredSeq
							}
							h.hydrateTaskLiveState(&task)
							h.broadcast(Event{Type: "turn_steered", BotID: task.BotID, Payload: map[string]any{"botId": task.BotID, "taskId": task.ID, "rippleId": rippleID, "boardSeq": boardSeq, "text": fmt.Sprintf("Board update #%d", boardSeq)}})
							h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
							return true, &task, SendReceipt{}, nil
						}
					}
				}
			}
			return false, nil, SendReceipt{}, nil
		},
		enqueueRunning: enqueueOnce,
	})
	return err
}
func (h *Hub) wakeTaskForDeliveries(ctx context.Context, taskID string) (*state.BotTask, error) {
	tk, _, err := h.wakeOrDeliverTask(ctx, taskID, taskWakeSpec{
		opPolicy:             taskOpWait,
		requirePendingOnIdle: true,
		rejectClosedEarly:    true,
		cancelledRunningErr:  "cannot wake cancelled task",
		cancelledIdleErr:     "cannot wake cancelled task",
	})
	return tk, err
}
func (h *Hub) startPendingDeliveryRecovery() {
	if h.store == nil {
		return
	}
	h.GoBackground(func() { h.recoverPendingTaskDeliveries() })
}
func (h *Hub) recoverPendingTaskDeliveries() {
	if h.store == nil || h.isClosed() || h.IsDraining() {
		return
	}
	tasks, err := h.store.ListBotTasks("", state.TaskListFilter{Kind: state.TaskKindWorker, Status: state.TaskStatusWaiting, Limit: 200})
	if err != nil || len(tasks) == 0 {
		return
	}
	for _, t := range tasks {
		if h.isClosed() || h.IsDraining() || (h.bgCtx != nil && h.bgCtx.Err() != nil) {
			return
		}
		if _, ok := h.GetBot(t.BotID); !ok {
			continue
		}
		if t.RippleID != "" {
			if r, found, rErr := h.store.GetRipple(t.RippleID); rErr != nil || !found || r.Status != state.RippleStatusActive {
				continue
			}
		}
		if pending, pErr := h.store.ListPendingDeliveries(state.DeliveryTargetTask, t.ID, 1); pErr != nil || len(pending) == 0 {
			continue
		}
		if _, wErr := h.wakeTaskForDeliveries(h.bgCtx, t.ID); wErr != nil && !errors.Is(wErr, ErrHubClosed) && !errors.Is(wErr, context.Canceled) {
			log.Printf("[tasks] startup delivery wakeup skipped task=%s: %v", t.ID, wErr)
		}
	}
}
func (h *Hub) switchTaskHarnessBinding(task *state.BotTask, prevHarness, prevModel, newHarness string) {
	if h.store == nil || task == nil {
		return
	}
	prevHarness, newHarness = strings.TrimSpace(prevHarness), strings.TrimSpace(newHarness)
	if newHarness == "" || newHarness == prevHarness {
		return
	}
	if prevHarness != "" {
		existingPrev, hasPrev, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerTask, task.ID, prevHarness)
		rtID := strings.TrimSpace(task.RuntimeSessionID)
		zzSet(rtID == "" && hasPrev, &rtID, strings.TrimSpace(existingPrev.RuntimeSessionID))
		allBindings, _ := h.store.ListHarnessBindings(state.HarnessBindingOwnerTask, task.ID)
		if isInitialHarness := len(allBindings) == 0; rtID != "" || hasPrev || isInitialHarness {
			syncedSeq, updatedAt := existingPrev.LastSyncedSeq, existingPrev.UpdatedAt
			if rtID != "" && (!hasPrev || strings.TrimSpace(existingPrev.RuntimeSessionID) != rtID) {
				if latestSeq, err := h.store.LatestBotTaskMessageEventSeq(task.ID); err == nil && latestSeq > syncedSeq {
					syncedSeq = latestSeq
				}
				updatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
			}
			if updatedAt == "" {
				updatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
			}
			modelToSave := strings.TrimSpace(prevModel)
			zzSet(modelToSave == "", &modelToSave, existingPrev.LastModel)
			savedCtx := task.LastContextTokens
			zzSet(savedCtx == 0 && hasPrev, &savedCtx, existingPrev.LastContextTokens)
			savedWin := task.LastContextWindowTokens
			zzSet(savedWin == 0 && hasPrev, &savedWin, existingPrev.LastContextWindowTokens)
			prevTarget, savedProvider := resolveDesiredModelTarget(prevHarness, modelToSave), existingPrev.LastProvider
			zzSet(savedProvider == "" && prevTarget.Provider != "" && prevTarget.Provider != "default", &savedProvider, prevTarget.Provider)
			_ = h.store.UpsertHarnessBinding(state.HarnessBinding{OwnerKind: state.HarnessBindingOwnerTask, OwnerID: task.ID, Harness: prevHarness, RuntimeSessionID: rtID, LastSyncedSeq: syncedSeq, LastProvider: savedProvider, LastModel: modelToSave, LastContextTokens: savedCtx, LastContextWindowTokens: savedWin, LastCacheTouchAt: existingPrev.LastCacheTouchAt, UpdatedAt: updatedAt})
		}
	}
	task.Harness, task.RuntimeSessionID, task.LastContextTokens, task.LastContextWindowTokens = newHarness, "", 0, 0
	if incoming, found, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerTask, task.ID, newHarness); err == nil && found {
		task.RuntimeSessionID, task.LastContextTokens, task.LastContextWindowTokens = strings.TrimSpace(incoming.RuntimeSessionID), incoming.LastContextTokens, incoming.LastContextWindowTokens
	}
}
func firstNonEmptyTrimmed(a, b string) string {
	if s := strings.TrimSpace(a); s != "" {
		return s
	}
	return strings.TrimSpace(b)
}
func (h *Hub) applyTaskSameHarnessModelSwitch(task *state.BotTask, prevModel, newModel string) {
	if task == nil || strings.TrimSpace(newModel) == strings.TrimSpace(prevModel) {
		return
	}
	if task.LastContextWindowTokens = 0; h.store == nil {
		return
	}
	harnessKind := strings.TrimSpace(task.Harness)
	if harnessKind == "" {
		harnessKind = h.resolveTaskHarness(*task)
	}
	if harnessKind == "" {
		return
	}
	binding, hasBinding, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerTask, task.ID, harnessKind)
	prevTarget, hasPrev := resolveLastExecutedTarget(harnessKind, harnessKind, binding.LastProvider, prevModel, binding, hasBinding)
	prevCtx := task.LastContextTokens
	zzSet(prevCtx == 0 && hasBinding, &prevCtx, binding.LastContextTokens)
	var sc *config.SessionContextConfig
	var botEnv map[string]string
	if bot, ok := h.GetBot(task.BotID); ok {
		h.lanesMu.RLock()
		sc, botEnv = bot.EffectiveSessionContext(h.cfg), bot.Env
		h.lanesMu.RUnlock()
	}
	if dec := evaluateModelSwitch(harnessKind, prevTarget, hasPrev, newModel, prevCtx, sc, botEnv); dec.ForceFreshRuntime {
		task.RuntimeSessionID, task.LastContextTokens = "", 0
		if hasBinding {
			binding.RuntimeSessionID, binding.LastSyncedSeq, binding.LastContextTokens, binding.LastContextWindowTokens, binding.LastCacheTouchAt = "", 0, 0, 0, ""
			binding.UpdatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
			_ = h.store.UpsertHarnessBinding(binding)
		}
	}
}
func (h *Hub) UpdateTask(_ context.Context, taskID string, patch TaskUpdate) (*state.BotTask, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return nil, state.ErrTaskNotFound
	}
	var requestedHarness string
	if patch.Harness != nil {
		requestedHarness = strings.TrimSpace(*patch.Harness)
	}
	var validatedPermMode string
	if patch.PermissionMode != nil {
		if rawMode := strings.TrimSpace(*patch.PermissionMode); rawMode != "" {
			norm, err := config.NormalizePermissionMode(rawMode)
			if err != nil || norm == "" {
				return nil, fmt.Errorf("invalid permission mode %q", rawMode)
			}
			validatedPermMode = norm
		}
	}
	h.tasksMu.Lock()
	if st := h.getTaskStateLocked(taskID); st != nil && st.op != "" {
		op := st.op
		h.tasksMu.Unlock()
		return nil, fmt.Errorf("cannot update task while %s is in progress", op)
	}
	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		h.tasksMu.Unlock()
		return nil, err
	}
	if !ok {
		h.tasksMu.Unlock()
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	if task.Status == state.TaskStatusCancelled {
		h.tasksMu.Unlock()
		return nil, errors.New("cannot update cancelled task")
	}
	remote, validatedHarness := isRemoteAgentTask(task.Kind, task.DeviceID), ""
	if requestedHarness != "" {
		if !remote {
			if _, err := h.registry.Get(requestedHarness); err != nil {
				h.tasksMu.Unlock()
				return nil, fmt.Errorf("harness %q unavailable: %w", requestedHarness, err)
			}
		}
		validatedHarness = requestedHarness
	}
	prevHarness, prevModel, changedModelOrHarness, harnessChanged := strings.TrimSpace(task.Harness), strings.TrimSpace(task.Model), false, false
	if validatedHarness != "" && validatedHarness != prevHarness {
		h.switchTaskHarnessBinding(&task, prevHarness, prevModel, validatedHarness)
		harnessChanged, changedModelOrHarness = true, true
	}
	if patch.Model != nil {
		if m := strings.TrimSpace(*patch.Model); m != strings.TrimSpace(task.Model) {
			if !harnessChanged {
				h.applyTaskSameHarnessModelSwitch(&task, prevModel, m)
			} else {
				task.LastContextWindowTokens = 0
			}
			task.Model, changedModelOrHarness = m, true
		}
	}
	if validatedPermMode != "" {
		task.PermissionMode = validatedPermMode
	}
	if changedModelOrHarness && task.Status == state.TaskStatusPausedQuota {
		task.Status, task.Error = state.TaskStatusWaiting, ""
	}
	if err := h.store.UpdateBotTask(task); err != nil {
		h.tasksMu.Unlock()
		return nil, err
	}
	h.tasksMu.Unlock()
	if remote && changedModelOrHarness {
		h.evictRemoteBridge(task.ID)
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{"status": task.Status, "harness": task.Harness, "model": task.Model, "permissionMode": task.PermissionMode})
	h.hydrateTaskLiveState(&task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	return &task, nil
}
type taskCancelOptions struct {
	suppressDelivery  bool
	reason            string
	reasonNotice      *state.LocalizedNotice
	cardSummary       string
	autoStopped       bool
	notifyCoordinator bool
	skipCardResolve   bool
}

func (h *Hub) CancelTask(taskID string) (*state.BotTask, error) {
	return h.cancelTaskWithOptions(taskID, taskCancelOptions{notifyCoordinator: true})
}
func (h *Hub) CancelTaskWithReason(taskID, reason string) (*state.BotTask, error) {
	return h.cancelTaskWithOptions(taskID, taskCancelOptions{
		reason:            strings.TrimSpace(reason),
		notifyCoordinator: true,
	})
}
func (h *Hub) cancelTask(taskID string, suppressDelivery bool) (*state.BotTask, error) {
	return h.cancelTaskWithOptions(taskID, taskCancelOptions{
		suppressDelivery:  suppressDelivery,
		notifyCoordinator: !suppressDelivery,
	})
}
func (h *Hub) cancelTaskWithOptions(taskID string, opts taskCancelOptions) (*state.BotTask, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	taskID = strings.TrimSpace(taskID)
	var cancelFn context.CancelFunc
	var run *activeTaskRun
	var managedDelivery bool
	var hop int
	startedBeforeCancel := true
	h.tasksMu.Lock()
	task, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		h.tasksMu.Unlock()
		return nil, err
	}
	if !ok {
		h.tasksMu.Unlock()
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	activeRun := h.activeTaskRunLocked(taskID)
	if state.IsTaskTerminalStatus(task.Status) && activeRun == nil {
		h.tasksMu.Unlock()
		return &task, nil
	}
	prevStatus := task.Status
	wasStalled := strings.TrimSpace(task.StalledAt) != ""
	if activeRun != nil {
		run = activeRun
		activeRun.mu.Lock()
		activeRun.cancelled = true
		startedBeforeCancel = activeRun.started
		if !activeRun.stalledAt.IsZero() {
			wasStalled = true
		}
		cancelFn = activeRun.cancel
		managedDelivery = activeRun.req.ManagedDelivery
		hop = activeRun.hop
		activeRun.mu.Unlock()
	} else {
		h.deleteTaskFrozenSysPromptLocked(taskID)
	}
	reason := strings.TrimSpace(opts.reason)
	reasonNotice := state.CloneLocalizedNotice(opts.reasonNotice)
	if reason == "" && !opts.suppressDelivery {
		if wasStalled {
			reason = "Cancelled by user (suspected stalled)"
			if !reasonNotice.HasContent() {
				reasonNotice = state.NewLocalizedNotice(state.TaskReasonCancelledStalled, nil)
			}
		} else {
			reason = "Cancelled by user"
			if !reasonNotice.HasContent() {
				reasonNotice = state.NewLocalizedNotice(state.TaskReasonCancelledByUser, nil)
			}
		}
	}
	now := h.now().UTC().Format(time.RFC3339Nano)
	oldAlertCardID := strings.TrimSpace(task.StallAlertCardID)
	if oldAlertCardID == "" && activeRun != nil {
		_, _, _, oldAlertCardID = activeRun.progressSnapshot()
	}
	mergeRunProgressIntoTask(&task, activeRun)
	task.Status = state.TaskStatusCancelled
	if reason != "" {
		task.Error = reason
	}
	if reasonNotice.HasContent() {
		task.StatusReason = reasonNotice
	}
	task.StalledAt = ""
	task.StallAlertCardID = ""
	zzSet(task.FinishedAt == "", &task.FinishedAt, now)
	_ = h.store.UpdateBotTask(task)
	_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, taskID)
	h.tasksMu.Unlock()
	var resolvedCardStatus, resolvedCardReason string
	cardSummary := strings.TrimSpace(opts.cardSummary)
	if cardSummary == "" {
		if reason != "" {
			cardSummary = reason
		} else {
			cardSummary = "Task stopped"
		}
	}
	cardStatus := state.ChatCardStatusConfirmed
	cardActionID, cardActionLabel := state.CardResolveReasonStop, "Stopped"
	if opts.autoStopped {
		cardStatus = state.ChatCardStatusDismissed
		cardActionID, cardActionLabel = state.CardResolveReasonAutoAborted, "Auto-aborted"
	}
	if oldAlertCardID != "" {
		resolvedCardStatus, resolvedCardReason = cardStatus, cardActionID
	}
	if !opts.skipCardResolve {
		if n := h.resolveAllPendingTaskStallCards(task.BotID, task.ID, oldAlertCardID, "", cardStatus, cardActionID, cardActionLabel, cardSummary); n > 0 && resolvedCardStatus == "" {
			resolvedCardStatus, resolvedCardReason = cardStatus, cardActionID
		}
	}
	if cancelFn != nil {
		cancelFn()
	}
	placementRec, hasPlacement := h.getTaskPlacementRecord(taskID)
	if isRemoteCancel := isRemoteAgentTask(task.Kind, task.DeviceID) || (hasPlacement && !placementRec.Decision.BrainIsLocal && placementRec.Decision.BrainPeerID != "" && !strings.EqualFold(placementRec.Decision.BrainPeerID, "local")); isRemoteCancel {
		brainID := task.DeviceID
		if hasPlacement && !placementRec.Decision.BrainIsLocal && placementRec.Decision.BrainPeerID != "" {
			brainID = placementRec.Decision.BrainPeerID
		}
		cctx, ccancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = h.remoteExecutorFor(brainID).CancelTurn(cctx, taskID, 0, firstNonEmptyTrimmed(reason, "task cancelled"))
		ccancel()
		h.removeRemoteBridge(taskID)
	} else if localExec, ok := h.ExecPlane().Get("local"); ok {
		cctx, ccancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = localExec.CancelTurn(cctx, taskID, 0, firstNonEmptyTrimmed(reason, "task cancelled"))
		ccancel()
	}
	h.CancelApprovalsByTask(taskID)
	h.CancelQuestionsByTask(taskID)
	h.CancelSecretsByTask(taskID)
	h.CancelVaultSaveProposalsByTask(taskID)
	h.cancelDurableTask(taskID, firstNonEmptyTrimmed(reason, "task cancelled"))
	h.clearTaskSessionAllow(task.BotID, taskID)
	if h.desktop != nil {
		h.desktop.CancelTakeoversByTask(taskID)
	}
	h.RemoveRemoteTakeoversByTask(taskID)
	statusPayload := map[string]any{"status": state.TaskStatusCancelled}
	if reason != "" {
		statusPayload["reason"] = reason
	}
	if task.StatusReason.HasContent() {
		statusPayload["reasonCode"] = task.StatusReason.Code
		if len(task.StatusReason.Params) > 0 {
			statusPayload["reasonParams"] = task.StatusReason.Params
		}
	}
	if opts.autoStopped {
		statusPayload["autoStopped"] = true
	}
	if prevStatus != "" && prevStatus != state.TaskStatusRunning {
		statusPayload["previousStatus"] = prevStatus
	}
	if oldAlertCardID != "" {
		statusPayload["stallCardId"] = oldAlertCardID
		statusPayload["stallCardStatus"] = resolvedCardStatus
		statusPayload["stallCardReason"] = resolvedCardReason
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, statusPayload)
	h.HydrateTaskPlacement(&task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
	h.broadcast(Event{Type: "task_completed", BotID: task.BotID, Payload: task})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	if run == nil && (task.Kind == state.TaskKindWorker || task.Kind == state.TaskKindRoutine) && task.ID != "" {
		if sess := "task-" + sanitizeTaskPathSegment(task.ID); h.isBrowserSessionTracked(sess) {
			go h.closeBrowserSession(sess)
		}
	}
	h.notifyTaskWaiters(task.ID)
	if !opts.suppressDelivery && !h.isClosed() && startedBeforeCancel {
		h.deliverTaskCancellationOutcome(run, task, hop, managedDelivery, prevStatus, opts)
	}
	return &task, nil
}
func (h *Hub) GetTask(taskID string) (*state.BotTask, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	t, ok, err := h.store.GetBotTask(taskID)
	if err != nil {
		return nil, err
	}
	if !ok {
		if remoteTask, ok := h.lookupRemoteLiveTask(taskID); ok {
			return &remoteTask, nil
		}
		if remote, ok := h.fetchRemoteMeshTaskTrace(context.Background(), MeshTaskTraceRequest{TaskID: taskID}); ok && remote.Task != nil {
			return remote.Task, nil
		}
		run, runOK, runErr := h.store.GetRoutineRun(taskID)
		if runErr != nil {
			return nil, runErr
		}
		if runOK {
			projected := h.routineRunToBotTask(run)
			return &projected, nil
		}
		return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
	}
	h.hydrateTaskLiveState(&t)
	h.hydrateTaskStallAlert(&t, true)
	return &t, nil
}
func (h *Hub) ListTasks(botID string, filter state.TaskListFilter) ([]state.BotTask, error) {
	if strings.TrimSpace(botID) != "" {
		if !h.hasBot(botID) {
			return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
	}
	if h.store == nil {
		return []state.BotTask{}, nil
	}
	tasks, err := h.store.ListBotTasks(botID, filter)
	if err != nil {
		return nil, err
	}
	h.hydrateTasksLiveState(tasks)
	tasks = h.mergeRemoteLiveTasks(tasks, botID, filter)
	return tasks, nil
}
func (h *Hub) ListTaskEvents(taskID string, afterSeq int64, limit int) ([]state.BotTaskEvent, error) {
	return h.ListTaskEventsFiltered(taskID, afterSeq, limit, false)
}
func (h *Hub) ListTaskEventsFiltered(taskID string, afterSeq int64, limit int, excludeChunks bool) ([]state.BotTaskEvent, error) {
	if h.store == nil {
		return []state.BotTaskEvent{}, nil
	}
	if _, ok, err := h.store.GetBotTask(taskID); err != nil {
		return nil, err
	} else if !ok {
		evs, evErr := h.store.ListBotTaskEventsFiltered(taskID, afterSeq, limit, excludeChunks)
		if evErr != nil {
			return nil, evErr
		}
		if len(evs) > 0 {
			return evs, nil
		}
		if remote, ok := h.fetchRemoteMeshTaskTrace(context.Background(), MeshTaskTraceRequest{TaskID: taskID, IncludeEvents: true, AfterSeq: afterSeq, Limit: limit, ExcludeChunks: excludeChunks}); ok && len(remote.Events) > 0 {
			return remote.Events, nil
		}
		run, runOK, runErr := h.store.GetRoutineRun(taskID)
		if runErr != nil {
			return nil, runErr
		}
		if !runOK {
			return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
		}
		return routineRunSyntheticEvents(run, afterSeq, limit), nil
	}
	return h.store.ListBotTaskEventsFiltered(taskID, afterSeq, limit, excludeChunks)
}
func (h *Hub) routineRunToBotTask(run state.RoutineRun) state.BotTask {
	status := state.TaskStatusCompleted
	switch strings.ToLower(strings.TrimSpace(run.Status)) {
	case "error", "failed":
		status = state.TaskStatusFailed
	case "cancelled":
		status = state.TaskStatusCancelled
	case "running":
		status = state.TaskStatusRunning
	}
	delivery := state.TaskDeliveryReceipt
	switch strings.ToLower(strings.TrimSpace(run.Delivery)) {
	case config.RoutineDeliveryNotify, state.TaskDeliveryWake:
		delivery = state.TaskDeliveryWake
	case config.RoutineDeliveryNone, state.TaskDeliverySilent:
		delivery = state.TaskDeliverySilent
	case config.RoutineDeliveryReceipt:
		delivery = state.TaskDeliveryReceipt
	}
	title := strings.TrimSpace(run.RoutineName)
	zzSet(title == "", &title, strings.TrimSpace(run.RoutineID))
	prompt := ""
	if h != nil && strings.TrimSpace(run.BotID) != "" && strings.TrimSpace(run.RoutineID) != "" {
		if bot, ok := h.GetBot(run.BotID); ok {
			for _, sc := range bot.Schedules {
				if sc.EffectiveID() == run.RoutineID {
					prompt = sc.Prompt
					zzSet(title == "", &title, strings.TrimSpace(sc.Name))
					break
				}
			}
		}
	}
	return state.BotTask{ID: run.ID, BotID: run.BotID, Kind: state.TaskKindRoutine, Title: title, Prompt: prompt, Status: status, Harness: run.Harness, Model: run.Model, Delivery: delivery, RoutineID: run.RoutineID, RoutineName: run.RoutineName, Trigger: run.Trigger, SlotKey: run.SlotKey, Output: run.Output, Error: run.Error, DurationMs: run.DurationMs, CostUSD: run.CostUSD, InputTokens: run.InputTokens, OutputTokens: run.OutputTokens, CreatedAt: run.StartedAt, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt, InjectedAt: run.InjectedAt}
}
func routineRunSyntheticEvents(run state.RoutineRun, afterSeq int64, limit int) []state.BotTaskEvent {
	ts := strings.TrimSpace(run.FinishedAt)
	zzSet(ts == "", &ts, strings.TrimSpace(run.StartedAt))
	var all []state.BotTaskEvent
	var seq int64
	if out := strings.TrimSpace(run.Output); out != "" {
		seq++
		all = append(all, state.BotTaskEvent{Seq: seq, TaskID: run.ID, BotID: run.BotID, EventType: state.TaskEventMessage, Payload: map[string]any{"role": "assistant", "text": out}, CreatedAt: ts})
	}
	if errMsg := strings.TrimSpace(run.Error); errMsg != "" {
		seq++
		all = append(all, state.BotTaskEvent{Seq: seq, TaskID: run.ID, BotID: run.BotID, EventType: state.TaskEventError, Payload: map[string]any{"error": errMsg}, CreatedAt: ts})
	}
	if len(all) == 0 {
		return []state.BotTaskEvent{}
	}
	filtered := make([]state.BotTaskEvent, 0, len(all))
	for _, ev := range all {
		if ev.Seq <= afterSeq {
			continue
		}
		if filtered = append(filtered, ev); limit > 0 && len(filtered) >= limit {
			break
		}
	}
	return filtered
}
func (h *Hub) WaitTask(ctx context.Context, taskID string) (*state.BotTask, error) {
	if h.store == nil {
		return nil, errors.New("state store unavailable")
	}
	for {
		ch := make(chan struct{})
		h.tasksMu.Lock()
		t, ok, err := h.store.GetBotTask(taskID)
		if err != nil {
			h.tasksMu.Unlock()
			return nil, err
		}
		if !ok {
			h.tasksMu.Unlock()
			return nil, fmt.Errorf("task %q not found: %w", taskID, state.ErrTaskNotFound)
		}
		active := h.activeTaskRunLocked(taskID) != nil
		if (state.IsTaskTerminalStatus(t.Status) || t.Status == state.TaskStatusPausedOffline || t.Status == state.TaskStatusPausedQuota) && !active {
			h.tasksMu.Unlock()
			return &t, nil
		}
		st := h.taskStateLocked(taskID)
		st.waiters = append(st.waiters, ch)
		h.tasksMu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			h.removeTaskWaiter(taskID, ch)
			return nil, ctx.Err()
		}
	}
}
func (h *Hub) cancelTasksByBot(botID string) int {
	h.tasksMu.Lock()
	var ids []string
	for id, st := range h.tasks {
		if st != nil && st.run != nil && st.run.botID == botID {
			ids = append(ids, id)
		}
	}
	h.tasksMu.Unlock()
	for _, id := range ids {
		_, _ = h.cancelTask(id, true)
	}
	return len(ids)
}
func (h *Hub) cancelDesktopTasksByBot(botID string) int {
	h.tasksMu.Lock()
	var ids []string
	for id, st := range h.tasks {
		if st != nil && st.run != nil && st.run.botID == botID && st.run.kind == state.TaskKindDesktop && st.run.req.ManagedDelivery {
			ids = append(ids, id)
		}
	}
	h.tasksMu.Unlock()
	for _, id := range ids {
		_, _ = h.cancelTask(id, true)
	}
	return len(ids)
}
func (h *Hub) setTaskWaitingState(taskID, botID, waitingStatus, eventType string, payload any) {
	if h.store == nil || taskID == "" {
		return
	}
	h.tasksMu.Lock()
	run := h.activeTaskRunLocked(taskID)
	if run != nil && run.isCancelled() {
		h.tasksMu.Unlock()
		return
	}
	t, ok, err := h.store.GetBotTask(taskID)
	if err != nil || !ok || state.IsTaskTerminalStatus(t.Status) {
		h.tasksMu.Unlock()
		return
	}
	t.Status = waitingStatus
	if run != nil {
		run.setQueued(false)
		if isTaskWaitingForUserStatus(waitingStatus) {
			run.enterWaitingUser(h.now().UTC())
		}
	}
	_ = h.store.UpdateBotTask(t)
	h.tasksMu.Unlock()
	if eventType != "" {
		_, _ = h.store.AppendBotTaskEvent(taskID, botID, eventType, payload)
	}
	_, _ = h.store.AppendBotTaskEvent(taskID, botID, state.TaskEventStatus, map[string]any{"status": waitingStatus})
	h.hydrateTaskLiveState(&t)
	if t.Placement == nil {
		h.HydrateTaskPlacement(&t)
	}
	h.broadcast(Event{Type: "task_updated", BotID: botID, Payload: t})
	h.notifyDrainState()
}
func (h *Hub) waitTaskRunStopped(taskID string, timeout time.Duration) {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return
	}
	h.tasksMu.RLock()
	run := h.activeTaskRunLocked(taskID)
	h.tasksMu.RUnlock()
	if run == nil {
		return
	}
	if timeout <= 0 {
		<-run.done
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-run.done:
	case <-timer.C:
	}
}
func (h *Hub) hasPendingTakeoverForTask(taskID string) bool {
	if taskID = strings.TrimSpace(taskID); taskID == "" || h.desktop == nil {
		return false
	}
	for _, item := range h.desktop.ListTakeovers() {
		if item.TaskID == taskID {
			return true
		}
	}
	return false
}
func (h *Hub) restoreTaskRunningState(taskID, botID, fromWaitingStatus string) {
	if h.store == nil || taskID == "" {
		return
	}
	nextStatus := state.TaskStatusRunning
	switch {
	case h.hasPendingApprovalForTask(taskID):
		nextStatus = state.TaskStatusWaitingApproval
	case h.hasPendingQuestionForTask(taskID) || h.hasPendingCardForTask(taskID):
		nextStatus = state.TaskStatusWaitingQuestion
	case h.hasPendingSecretForTask(taskID):
		nextStatus = state.TaskStatusWaitingSecret
	case h.hasPendingTakeoverForTask(taskID):
		nextStatus = state.TaskStatusWaitingTakeover
	}
	h.tasksMu.Lock()
	if run := h.activeTaskRunLocked(taskID); run != nil && run.isCancelled() {
		h.tasksMu.Unlock()
		return
	}
	t, ok, err := h.store.GetBotTask(taskID)
	if err != nil || !ok || t.Status != fromWaitingStatus || t.Status == nextStatus {
		h.tasksMu.Unlock()
		return
	}
	t.Status = nextStatus
	var oldStallCardID string
	if run := h.activeTaskRunLocked(taskID); run != nil {
		run.setQueued(false)
	}
	if nextStatus == state.TaskStatusRunning {
		now := h.now().UTC()
		t.LastProgressAt = now.Format(state.FixedWidthUTCFormat)
		t.StalledAt = ""
		oldStallCardID = strings.TrimSpace(t.StallAlertCardID)
		t.StallAlertCardID = ""
		if run := h.activeTaskRunLocked(taskID); run != nil {
			if runCard := run.exitWaitingUser(now); runCard != "" && oldStallCardID == "" {
				oldStallCardID = runCard
			}
		}
	}
	_ = h.store.UpdateBotTask(t)
	h.tasksMu.Unlock()
	if oldStallCardID != "" {
		h.resolveTaskSystemCard(oldStallCardID, state.ChatCardStatusDismissed, state.CardResolveReasonResumed, "Resumed", "Task resumed after user response")
	}
	evPayload := map[string]any{"status": nextStatus}
	if oldStallCardID != "" {
		evPayload["stallCardId"] = oldStallCardID
		evPayload["stallCardStatus"] = state.ChatCardStatusDismissed
		evPayload["stallCardReason"] = state.CardResolveReasonResumed
	}
	_, _ = h.store.AppendBotTaskEvent(taskID, botID, state.TaskEventStatus, evPayload)
	h.notifyDrainState()
	h.broadcast(Event{Type: "task_updated", BotID: botID, Payload: t})
}
func (h *Hub) NotifyTaskTakeoverStarted(taskID, target string) {
	if h.store == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	if t, ok, err := h.store.GetBotTask(taskID); err == nil && ok {
		var deviceID, targetName string
		if h.desktop != nil {
			for _, item := range h.desktop.ListTakeovers() {
				if item.TaskID == taskID {
					deviceID = strings.TrimSpace(item.DeviceID)
					targetName = strings.TrimSpace(item.TargetName)
					break
				}
			}
		}
		if deviceID == "" {
			spec := desktop.ParseTarget(target)
			if !spec.IsLocalFor(h.HostID()) {
				deviceID = desktop.NormalizeTarget(target)
			} else {
				deviceID = firstNonEmptyTrimmed(firstNonEmptyTrimmed(t.DeviceID, h.HostID()), "local")
			}
		}
		if targetName == "" {
			targetName = h.ResolveDesktopTargetDisplayName(target, deviceID)
		}
		evPayload := map[string]any{"target": target, "state": "requested"}
		if deviceID != "" {
			evPayload["deviceId"] = deviceID
		}
		if targetName != "" {
			evPayload["targetName"] = targetName
		}
		h.setTaskWaitingState(taskID, t.BotID, state.TaskStatusWaitingTakeover, state.TaskEventTakeover, evPayload)
	}
}
func (h *Hub) NotifyTaskTakeoverEnded(taskID string) {
	if h.store == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	if t, ok, err := h.store.GetBotTask(taskID); err == nil && ok {
		h.restoreTaskRunningState(taskID, t.BotID, state.TaskStatusWaitingTakeover)
	}
}
type taskDepError struct {
	msg    string
	reason *state.LocalizedNotice
}

func (e *taskDepError) Error() string { return e.msg }

func (h *Hub) waitForTaskDependencies(ctx context.Context, task state.BotTask) error {
	for _, depID := range task.DependsOn {
		pausedOfflineNotified := false
		for {
			ch := make(chan struct{})
			h.tasksMu.Lock()
			dep, ok, err := h.store.GetBotTask(depID)
			if err != nil {
				h.tasksMu.Unlock()
				return err
			}
			if !ok {
				h.tasksMu.Unlock()
				return &taskDepError{
					msg:    fmt.Sprintf("dependency task %s not found", depID),
					reason: state.NewLocalizedNotice(state.TaskReasonDepNotFound, map[string]string{"taskId": depID}),
				}
			}
			switch dep.Status {
			case state.TaskStatusCompleted:
				h.tasksMu.Unlock()
				if pausedOfflineNotified {
					if cur, found, gErr := h.store.GetBotTask(task.ID); gErr == nil && found && cur.Status == state.TaskStatusWaiting && cur.CurrentAction == "waiting_dep_offline" {
						cur.Status = state.TaskStatusQueued
						cur.CurrentAction = "waiting_deps"
						cur.RecoveryState = ""
						cur.RecoverySummary = ""
						if h.store.UpdateBotTask(cur) == nil {
							h.hydrateTaskLiveState(&cur)
							h.broadcast(Event{Type: "task_updated", BotID: cur.BotID, Payload: cur})
							if cur.RippleID != "" {
								h.broadcastRippleUpdated(cur.RippleID)
							}
						}
					}
				}
				goto nextDep
			case state.TaskStatusPausedOffline:
				st := h.taskStateLocked(depID)
				st.waiters = append(st.waiters, ch)
				h.tasksMu.Unlock()
				if !pausedOfflineNotified {
					pausedOfflineNotified = true
					h.markDependentTaskPausedOffline(task.ID, dep)
				}
			case state.TaskStatusFailed:
				if dep.RecoveryState == state.TaskRecoveryDeviceOffline {
					st := h.taskStateLocked(depID)
					st.waiters = append(st.waiters, ch)
					h.tasksMu.Unlock()
					if !pausedOfflineNotified {
						pausedOfflineNotified = true
						h.markDependentTaskPausedOffline(task.ID, dep)
					}
				} else {
					h.tasksMu.Unlock()
					if al := strings.TrimSpace(dep.Alias); al != "" {
						return &taskDepError{
							msg:    fmt.Sprintf("dependency @%s (%s) %s", al, depID, dep.Status),
							reason: state.NewLocalizedNotice(state.TaskReasonDepFailed, map[string]string{"dep": "@" + al, "taskId": depID}),
						}
					}
					return &taskDepError{
						msg:    fmt.Sprintf("dependency task %s %s", depID, dep.Status),
						reason: state.NewLocalizedNotice(state.TaskReasonDepFailed, map[string]string{"dep": depID, "taskId": depID}),
					}
				}
			case state.TaskStatusCancelled:
				h.tasksMu.Unlock()
				if al := strings.TrimSpace(dep.Alias); al != "" {
					return &taskDepError{
						msg:    fmt.Sprintf("dependency @%s (%s) %s", al, depID, dep.Status),
						reason: state.NewLocalizedNotice(state.TaskReasonDepCancelled, map[string]string{"dep": "@" + al, "taskId": depID}),
					}
				}
				return &taskDepError{
					msg:    fmt.Sprintf("dependency task %s %s", depID, dep.Status),
					reason: state.NewLocalizedNotice(state.TaskReasonDepCancelled, map[string]string{"dep": depID, "taskId": depID}),
				}
			default:
				st := h.taskStateLocked(depID)
				st.waiters = append(st.waiters, ch)
				h.tasksMu.Unlock()
			}
			select {
			case <-ch:
			case <-ctx.Done():
				h.removeTaskWaiter(depID, ch)
				return ctx.Err()
			}
		}
	nextDep:
	}
	return nil
}

func (h *Hub) markDependentTaskPausedOffline(taskID string, upstream state.BotTask) {
	if h == nil || h.store == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	cur, ok, err := h.store.GetBotTask(taskID)
	if err != nil || !ok || state.IsTaskTerminalStatus(cur.Status) {
		return
	}
	upLabel := firstNonEmptyTrimmed(upstream.Alias, firstNonEmptyTrimmed(upstream.Title, upstream.ID))
	if strings.TrimSpace(upstream.Alias) != "" && !strings.HasPrefix(upLabel, "@") {
		upLabel = "@" + upLabel
	}
	cur.Status = state.TaskStatusWaiting
	cur.CurrentAction = "waiting_dep_offline"
	cur.RecoveryState = state.TaskRecoveryDeviceOffline
	cur.RecoverySummary = fmt.Sprintf("Paused waiting on offline-interrupted upstream %s (%s); awaiting main bot decision", upLabel, upstream.ID)
	depOfflineParams := map[string]string{"upstream": upLabel, "taskId": upstream.ID}
	cur.StatusReason = state.NewLocalizedNotice(state.TaskReasonWaitingDepOffline, depOfflineParams)
	cur.UpdatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
	if h.store.UpdateBotTask(cur) != nil {
		return
	}
	if run := h.lookupTaskRun(taskID); run != nil {
		run.mu.Lock()
		run.currentAction = "waiting_dep_offline"
		run.mu.Unlock()
	}
	_, _ = h.store.AppendBotTaskEvent(cur.ID, cur.BotID, state.TaskEventStatus, map[string]any{
		"status":          state.TaskStatusWaiting,
		"currentAction":   "waiting_dep_offline",
		"recoveryState":   state.TaskRecoveryDeviceOffline,
		"reasonCode":      state.TaskReasonWaitingDepOffline,
		"reasonParams":    depOfflineParams,
		"blockedByTaskId": upstream.ID,
	})
	h.hydrateTaskLiveState(&cur)
	h.broadcast(Event{Type: "task_updated", BotID: cur.BotID, Payload: cur})
	if cur.RippleID != "" {
		h.broadcastRippleUpdated(cur.RippleID)
	}
}
func (h *Hub) coalesceTaskDeliveries(task state.BotTask, claimed []state.AgentDelivery) (prompt string, attachments []harness.Attachment, deliveredRippleSeq int64, excludeEventSeqs map[int64]bool) {
	if len(claimed) == 0 {
		return "", nil, 0, nil
	}
	var rippleID = strings.TrimSpace(task.RippleID)
	var minRippleBoardSeq, maxRippleBoardSeq int64
	var followUpTexts []string
	for _, d := range claimed {
		if strings.HasPrefix(d.Source, "ripple:") && d.BoardSeq > 0 {
			if rid := strings.TrimSpace(strings.TrimPrefix(d.Source, "ripple:")); rid != "" && rippleID == "" {
				rippleID = rid
			}
			zzSet(minRippleBoardSeq == 0 || d.BoardSeq < minRippleBoardSeq, &minRippleBoardSeq, d.BoardSeq)
			zzSet(d.BoardSeq > maxRippleBoardSeq, &maxRippleBoardSeq, d.BoardSeq)
		}
		p := decodeTaskDeliveryPayload(d.PayloadJSON)
		if p.EventSeq > 0 {
			if excludeEventSeqs == nil {
				excludeEventSeqs = make(map[int64]bool)
			}
			excludeEventSeqs[p.EventSeq] = true
		}
		if txt := strings.TrimSpace(p.Text); txt != "" {
			followUpTexts = append(followUpTexts, txt)
		}
		if len(p.Attachments) > 0 {
			attachments = append(attachments, p.Attachments...)
		}
	}
	var parts []string
	if maxRippleBoardSeq > 0 && rippleID != "" && h.store != nil {
		if r, ok, err := h.store.GetRipple(rippleID); err == nil && ok {
			afterSeq := task.LastReadSeq
			zzSet(minRippleBoardSeq > 0 && afterSeq >= minRippleBoardSeq, &afterSeq, minRippleBoardSeq-1)
			digest, seq := h.buildRippleUnreadDigestForMember(r, afterSeq, maxRippleBoardSeq, task.ID)
			if strings.TrimSpace(digest) != "" {
				parts = append(parts, digest)
			}
			zzSet(seq > deliveredRippleSeq, &deliveredRippleSeq, seq)
		}
	}
	if len(followUpTexts) == 1 {
		parts = append(parts, followUpTexts[0])
	} else if len(followUpTexts) > 1 {
		var lines []string
		lines = append(lines, fmt.Sprintf("[Coalesced follow-up messages (%d)]", len(followUpTexts)))
		for i, txt := range followUpTexts {
			lines = append(lines, fmt.Sprintf("%d. %s", i+1, txt))
		}
		parts = append(parts, strings.Join(lines, "\n\n"))
	}
	return strings.Join(parts, "\n\n"), attachments, deliveredRippleSeq, excludeEventSeqs
}
func (h *Hub) resolveTaskHarness(task state.BotTask) string {
	if hk := strings.TrimSpace(task.Harness); hk != "" {
		return hk
	}
	if bot, ok := h.GetBot(task.BotID); ok {
		return strings.TrimSpace(bot.Harness)
	}
	return ""
}
func taskSupportsPersistentSession(kind string) bool {
	return kind == state.TaskKindWorker || kind == state.TaskKindDesktop
}
func (h *Hub) cleanupTaskHarnessState(taskID string) {
	harness.CleanupOpenCodeTaskConfig(taskID)
	var stateRoot string
	if h != nil {
		h.lanesMu.RLock()
		cfg := h.cfg
		h.lanesMu.RUnlock()
		stateRoot = harness.ResolveHarnessStateRoot(cfg)
	}
	harness.CleanupTaskIsolatedState(stateRoot, taskID)
}
func (h *Hub) recordTaskHarnessBinding(task state.BotTask, harnessKind, provider, model, runtimeSessionID string, contextTokens, contextWindowTokens int, allowClearContext bool) {
	if h.store == nil || !taskSupportsPersistentSession(task.Kind) {
		return
	}
	if harnessKind = strings.TrimSpace(harnessKind); harnessKind == "" {
		harnessKind = h.resolveTaskHarness(task)
	}
	if harnessKind == "" {
		return
	}
	existing, hasExisting, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerTask, task.ID, harnessKind)
	rtID := strings.TrimSpace(runtimeSessionID)
	zzSet(rtID == "" && hasExisting, &rtID, strings.TrimSpace(existing.RuntimeSessionID))
	latestSeq, _ := h.store.LatestBotTaskMessageEventSeq(task.ID)
	if hasExisting && existing.LastSyncedSeq > latestSeq {
		latestSeq = existing.LastSyncedSeq
	}
	modelToSave := strings.TrimSpace(model)
	zzSet(modelToSave == "", &modelToSave, strings.TrimSpace(task.Model))
	zzSet(modelToSave == "" && hasExisting, &modelToSave, existing.LastModel)
	target := cachewindow.NormalizeTarget(harnessKind, provider, modelToSave, task.Model)
	if (target.Provider == "" || target.Provider == "default") && target.Model != "" && target.Model != "default" {
		if p := inferProviderForModelSwitch(harnessKind, target.Model); p != "" {
			target.Provider = p
		}
	}
	savedProvider := target.Provider
	zzSet(savedProvider == "default", &savedProvider, "")
	savedCtx := contextTokens
	zzSet(!allowClearContext && savedCtx <= 0 && hasExisting && rtID != "" && rtID == strings.TrimSpace(existing.RuntimeSessionID), &savedCtx, existing.LastContextTokens)
	savedWin := contextWindowTokens
	zzSet(savedWin <= 0 && hasExisting && rtID != "" && rtID == strings.TrimSpace(existing.RuntimeSessionID) && strings.EqualFold(modelToSave, existing.LastModel), &savedWin, existing.LastContextWindowTokens)
	_ = h.store.UpsertHarnessBinding(state.HarnessBinding{OwnerKind: state.HarnessBindingOwnerTask, OwnerID: task.ID, Harness: harnessKind, RuntimeSessionID: rtID, LastSyncedSeq: latestSeq, LastProvider: savedProvider, LastModel: modelToSave, LastContextTokens: savedCtx, LastContextWindowTokens: savedWin, LastCacheTouchAt: existing.LastCacheTouchAt, UpdatedAt: h.now().UTC().Format(state.FixedWidthUTCFormat)})
}
func (h *Hub) collectPendingDeliveryEventSeqs(taskID string, base map[int64]bool) map[int64]bool {
	out := make(map[int64]bool, len(base))
	for k, v := range base {
		if v {
			out[k] = true
		}
	}
	if h.store == nil {
		return out
	}
	if pend, err := h.store.ListPendingDeliveries(state.DeliveryTargetTask, taskID, 1000); err == nil {
		for _, d := range pend {
			if p := decodeTaskDeliveryPayload(d.PayloadJSON); p.EventSeq > 0 {
				out[p.EventSeq] = true
			}
		}
	}
	return out
}
func (h *Hub) buildTaskDeltaHandoff(ctx context.Context, task state.BotTask, harnessKind string, binding state.HarnessBinding, deltaEvents []state.BotTaskEvent, workdir string) string {
	var parts []string
	parts = append(parts, fmt.Sprintf("[System Note: Resuming your %s session on task %s. Another harness handled the following turns since your last turn; catch up from this delta without repeating completed work.]", harnessKind, task.ID))
	var msgLines []string
	for _, ev := range deltaEvents {
		m, ok := ev.Payload.(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		text, _ := m["text"].(string)
		if text = strings.TrimSpace(text); text == "" {
			continue
		}
		zzSet(role == "", &role, "message")
		msgLines = append(msgLines, fmt.Sprintf("- %s: %s", role, truncateRunes(text, 1000)))
	}
	if len(msgLines) > 0 {
		parts = append(parts, "[Delta turns since your last turn]\n"+strings.Join(msgLines, "\n"))
	}
	var since time.Time
	if t, ok := parseTimestamp(binding.UpdatedAt); ok {
		since = t
	} else if t, ok := parseTimestamp(binding.LastCacheTouchAt); ok {
		since = t
	}
	if wsNote := workspaceChangedFilesNote(ctx, workdir, since, true); wsNote != "" {
		parts = append(parts, wsNote)
	}
	return strings.Join(parts, "\n\n")
}
func (h *Hub) prepareTaskHarnessTurn(ctx context.Context, task *state.BotTask, bot config.BotConfig, prompt string, workdir string, excludeEventSeqs map[int64]bool) (effectiveSessionID string, handoffKind harnessHandoffKind, effectivePrompt string) {
	if effectivePrompt = prompt; !taskSupportsPersistentSession(task.Kind) {
		return "", handoffNone, prompt
	}
	harnessKind := strings.TrimSpace(bot.Harness)
	if h.store == nil || harnessKind == "" {
		return strings.TrimSpace(task.RuntimeSessionID), handoffNone, prompt
	}
	binding, hasBinding, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerTask, task.ID, harnessKind)
	if hasBinding {
		effectiveSessionID = strings.TrimSpace(binding.RuntimeSessionID)
	} else {
		effectiveSessionID = strings.TrimSpace(task.RuntimeSessionID)
	}
	if effectiveSessionID != "" && !h.isRemoteBrainTask(task) && h.registry != nil {
		checkBot := bot
		if strings.TrimSpace(workdir) != "" {
			checkBot.Workspace = workdir
		}
		checkOpts := harness.RunOptions{
			Bot:       checkBot,
			SessionID: effectiveSessionID,
			Ephemeral: !taskSupportsPersistentSession(task.Kind),
			ExtraEnv:  map[string]string{"PEBBLE_TASK_ID": task.ID},
		}
		if task.Kind == state.TaskKindDesktop {
			checkOpts.ExtraEnv["PEBBLE_MCP_ROLE"] = "computer_use"
			checkOpts.MCPEnv = map[string]string{"PEBBLE_MCP_ROLE": "computer_use", "PEBBLE_TASK_ID": task.ID}
		}
		if rn, rErr := h.registry.Get(harnessKind); rErr == nil && !harness.HasRuntimeSessionWithOpts(rn, checkOpts) {
			log.Printf("[tasks] runtime session %s for task=%s bot=%s harness=%s not found locally; clearing stale binding for fresh handoff", effectiveSessionID, task.ID, bot.ID, harnessKind)
			cleared := state.HarnessBinding{OwnerKind: state.HarnessBindingOwnerTask, OwnerID: task.ID, Harness: harnessKind, RuntimeSessionID: "", LastSyncedSeq: 0, LastModel: bot.Model, UpdatedAt: h.now().UTC().Format(state.FixedWidthUTCFormat)}
			_ = h.store.UpsertHarnessBinding(cleared)
			binding, hasBinding, task.RuntimeSessionID, effectiveSessionID = cleared, true, "", ""
		}
	}
	h.lanesMu.RLock()
	sc := bot.EffectiveSessionContext(h.cfg)
	h.lanesMu.RUnlock()
	prevCtx := task.LastContextTokens
	zzSet(prevCtx == 0 && hasBinding, &prevCtx, binding.LastContextTokens)
	prevWin := task.LastContextWindowTokens
	zzSet(prevWin == 0 && hasBinding, &prevWin, binding.LastContextWindowTokens)
	prevTarget, hasPrev := resolveLastExecutedTarget(harnessKind, harnessKind, binding.LastProvider, binding.LastModel, binding, hasBinding)
	modelSwitch := evaluateModelSwitch(harnessKind, prevTarget, hasPrev && effectiveSessionID != "", bot.Model, prevCtx, sc, bot.Env)
	zzSet(effectiveSessionID != "" && modelSwitch.ForceFreshRuntime, &effectiveSessionID, "")
	exclude := h.collectPendingDeliveryEventSeqs(task.ID, excludeEventSeqs)
	filterEvents := func(events []state.BotTaskEvent) []state.BotTaskEvent {
		if len(events) == 0 {
			return nil
		}
		var out []state.BotTaskEvent
		for _, ev := range events {
			if exclude[ev.Seq] {
				continue
			}
			out = append(out, ev)
		}
		return out
	}
	if hasBinding && effectiveSessionID != "" {
		rawDelta, _ := h.store.ListBotTaskMessageEventsAfter(task.ID, binding.LastSyncedSeq, 200)
		if deltaEvents := filterEvents(rawDelta); len(deltaEvents) > 0 {
			if exceedsResumeContextSafetyForModel(sc, bot.Model, prevCtx, prevWin) {
				effectiveSessionID = ""
			} else {
				handoff := h.buildTaskDeltaHandoff(ctx, *task, harnessKind, binding, deltaEvents, workdir)
				return effectiveSessionID, handoffDelta, handoff + "\n\n" + prompt
			}
		}
		if effectiveSessionID != "" {
			return effectiveSessionID, handoffNone, prompt
		}
	}
	if effectiveSessionID == "" {
		allBindings, _ := h.store.ListHarnessBindings(state.HarnessBindingOwnerTask, task.ID)
		var prevBinding state.HarnessBinding
		hasOtherBinding := false
		for _, b := range allBindings {
			if b.Harness != harnessKind {
				if !hasOtherBinding || b.UpdatedAt > prevBinding.UpdatedAt {
					prevBinding, hasOtherBinding = b, true
				}
			}
		}
		rawPrior, _ := h.store.ListBotTaskMessageEventsAfter(task.ID, 0, 200)
		priorEvents, needsSeed := filterEvents(rawPrior), modelSwitch.ForceFreshRuntime || exceedsResumeContextSafetyForModel(sc, bot.Model, prevCtx, prevWin)
		if !needsSeed {
			if !hasBinding {
				needsSeed = hasOtherBinding || len(priorEvents) > 0 || strings.TrimSpace(task.Output) != ""
			} else if binding.LastSyncedSeq == 0 {
				needsSeed = hasOtherBinding || len(priorEvents) > 0 || strings.TrimSpace(task.Output) != ""
			} else {
				rawUnseen, _ := h.store.ListBotTaskMessageEventsAfter(task.ID, binding.LastSyncedSeq, 200)
				needsSeed = len(filterEvents(rawUnseen)) > 0
			}
		}
		if needsSeed {
			header := fmt.Sprintf("Continued on harness %s (model=%s)", harnessKind, strings.TrimSpace(bot.Model))
			if hasOtherBinding {
				header = fmt.Sprintf("Continued on harness %s (model=%s) after switching from %s/%s", harnessKind, strings.TrimSpace(bot.Model), prevBinding.Harness, prevBinding.LastModel)
			}
			summary := h.buildTaskHandoffSummaryExcluding(*task, header, exclude)
			if wsNote := workspaceChangedFilesNote(ctx, workdir, time.Time{}, false); wsNote != "" {
				summary = summary + "\n\n" + wsNote
			}
			return "", handoffSeed, summary + "\n\n" + prompt
		}
	}
	return effectiveSessionID, handoffNone, prompt
}
type taskTurnFence struct {
	h           *Hub
	run         *activeTaskRun
	task        *state.BotTask
	req         TaskSpawnRequest
	durableRun  *durableTaskRunHandle
	dispatchSeq int64
}

type taskFenceCheckResult struct {
	fenced           bool
	shutdown         bool
	cancelled        bool
	alreadyCancelled bool
	latest           state.BotTask
	hasLatest        bool
}

type taskCancelExitOpts struct {
	persistTurnMetrics       bool
	countRippleTurn          bool
	turnCost                 float64
	cancelPendingInteractive bool
}

func (f *taskTurnFence) checkCancelOrFenced(taskCtx context.Context, hasClaimed bool, stage string) taskFenceCheckResult {
	f.h.tasksMu.Lock()
	var latest state.BotTask
	var hasLatest bool
	if f.h.store != nil {
		latest, hasLatest, _ = f.h.store.GetBotTaskFresh(f.task.ID)
	}
	if hasLatest && latest.DispatchSeq != f.dispatchSeq {
		if !state.IsTaskTerminalStatus(latest.Status) && latest.DispatchSeq > f.dispatchSeq {
			f.h.recordFencedTaskLocked(f.task.ID, latest.DispatchSeq)
		}
		f.h.tasksMu.Unlock()
		if hasClaimed && f.h.store != nil {
			_, _ = f.h.store.ReleaseInFlightDeliveries(state.DeliveryTargetTask, f.task.ID, f.dispatchSeq)
		}
		log.Printf("[tasks] fenced out %s task=%s dispatchSeq=%d currentSeq=%d", stage, f.task.ID, f.dispatchSeq, latest.DispatchSeq)
		f.h.LogDiag("warn", "task", "Task turn fenced out by newer dispatch sequence", map[string]string{
			"botId":       f.task.BotID,
			"taskId":      f.task.ID,
			"stage":       stage,
			"dispatchSeq": fmt.Sprintf("%d", f.dispatchSeq),
			"currentSeq":  fmt.Sprintf("%d", latest.DispatchSeq),
		})
		_ = f.run.markFinishing()
		return taskFenceCheckResult{fenced: true, latest: latest, hasLatest: hasLatest}
	}
	alreadyCancelled := hasLatest && latest.Status == state.TaskStatusCancelled
	runCancelled := f.run.isCancelled()
	ctxCancelled := taskCtx != nil && taskCtx.Err() != nil
	f.h.tasksMu.Unlock()
	if runCancelled || ctxCancelled || alreadyCancelled {
		if !runCancelled && !alreadyCancelled && (f.h.isClosed() || f.h.isDetaching()) {
			_ = f.run.markFinishing()
			return taskFenceCheckResult{shutdown: true, latest: latest, hasLatest: hasLatest}
		}
		return taskFenceCheckResult{cancelled: true, alreadyCancelled: alreadyCancelled, latest: latest, hasLatest: hasLatest}
	}
	return taskFenceCheckResult{latest: latest, hasLatest: hasLatest}
}

func (f *taskTurnFence) commitFenced(stage string, clearRunOnSuccess bool, hasClaimed bool, mutate func(cur state.BotTask, hasCur bool) bool) (committed bool, alreadyCancelled bool, latest state.BotTask) {
	f.h.tasksMu.Lock()
	var cur state.BotTask
	var hasCur bool
	if f.h.store != nil {
		cur, hasCur, _ = f.h.store.GetBotTaskFresh(f.task.ID)
	}
	if hasCur && cur.DispatchSeq != f.dispatchSeq {
		if !state.IsTaskTerminalStatus(cur.Status) && cur.DispatchSeq > f.dispatchSeq {
			f.h.recordFencedTaskLocked(f.task.ID, cur.DispatchSeq)
		}
		f.h.tasksMu.Unlock()
		if hasClaimed && f.h.store != nil {
			_, _ = f.h.store.ReleaseInFlightDeliveries(state.DeliveryTargetTask, f.task.ID, f.dispatchSeq)
		}
		log.Printf("[tasks] fenced out persisting %s task=%s dispatchSeq=%d currentSeq=%d", stage, f.task.ID, f.dispatchSeq, cur.DispatchSeq)
		f.h.LogDiag("warn", "task", "Task turn fenced out persisting state", map[string]string{
			"botId":       f.task.BotID,
			"taskId":      f.task.ID,
			"stage":       stage,
			"dispatchSeq": fmt.Sprintf("%d", f.dispatchSeq),
			"currentSeq":  fmt.Sprintf("%d", cur.DispatchSeq),
		})
		_ = f.run.markFinishing()
		return false, false, cur
	}
	if mutate != nil && !mutate(cur, hasCur) {
		f.h.tasksMu.Unlock()
		return false, hasCur && cur.Status == state.TaskStatusCancelled, cur
	}
	updated, uErr := f.h.store.UpdateBotTaskFenced(*f.task, f.dispatchSeq)
	if uErr == nil && updated && clearRunOnSuccess {
		f.h.clearTaskRunLocked(f.task.ID, f.run)
	}
	f.h.tasksMu.Unlock()
	if uErr != nil || !updated {
		if uErr == nil && !updated && f.h.store != nil {
			if cur2, ok2, _ := f.h.store.GetBotTaskFresh(f.task.ID); ok2 && !state.IsTaskTerminalStatus(cur2.Status) && cur2.DispatchSeq > f.dispatchSeq {
				f.h.recordFencedTask(f.task.ID, cur2.DispatchSeq)
			}
		}
		if hasClaimed && f.h.store != nil {
			_, _ = f.h.store.ReleaseInFlightDeliveries(state.DeliveryTargetTask, f.task.ID, f.dispatchSeq)
		}
		log.Printf("[tasks] fenced out persisting %s task=%s dispatchSeq=%d err=%v", stage, f.task.ID, f.dispatchSeq, uErr)
		_ = f.run.markFinishing()
		return false, false, cur
	}
	return true, false, cur
}

func (f *taskTurnFence) exitCancelled(res taskFenceCheckResult, opts taskCancelExitOpts) {
	_ = f.run.markFinishing()
	if opts.cancelPendingInteractive {
		if f.run.takePendingTakeover() != nil && f.h.desktop != nil {
			f.h.desktop.CancelTakeoversByTask(f.task.ID)
		}
		_ = f.run.takePendingCard()
	}
	if res.alreadyCancelled {
		if opts.persistTurnMetrics {
			committed, _, _ := f.commitFenced("cancelled", false, false, func(cur state.BotTask, hasCur bool) bool {
				if hasCur {
					mergeExternalTaskFields(f.task, cur)
					if cur.Error != "" && f.task.Error == "" {
						f.task.Error = cur.Error
					}
				}
				f.task.Status = state.TaskStatusCancelled
				f.task.StalledAt = ""
				f.task.StallAlertCardID = ""
				if hasCur && cur.FinishedAt != "" {
					f.task.FinishedAt = cur.FinishedAt
				} else if f.task.FinishedAt == "" {
					f.task.FinishedAt = f.h.now().UTC().Format(time.RFC3339Nano)
				}
				return true
			})
			if !committed {
				return
			}
		}
		if f.h.store != nil {
			_, _ = f.h.store.MarkDeliveriesDead(state.DeliveryTargetTask, f.task.ID)
		}
		if opts.countRippleTurn && f.task.RippleID != "" && f.h.store != nil {
			_ = f.h.store.IncrementRippleStats(f.task.RippleID, 1, opts.turnCost)
		}
		f.h.removeRemoteBridge(f.task.ID)
		f.h.CancelSecretsByTask(f.task.ID)
		f.h.CancelVaultSaveProposalsByTask(f.task.ID)
		f.h.cleanupTaskHarnessState(f.task.ID)
		if f.durableRun != nil {
			f.durableRun.finishCancelled("task cancelled")
		}
		if opts.persistTurnMetrics && f.task.RippleID != "" {
			f.h.broadcastRippleUpdated(f.task.RippleID)
		}
		if opts.persistTurnMetrics {
			f.run.invokeOnFinished(*f.task)
		} else {
			f.run.invokeOnFinished(res.latest)
		}
		return
	}
	if opts.countRippleTurn && f.task.RippleID != "" && f.h.store != nil {
		_ = f.h.store.IncrementRippleStats(f.task.RippleID, 1, opts.turnCost)
	}
	if f.durableRun != nil {
		f.durableRun.finishCancelled("task cancelled")
	}
	f.h.finalizeTaskCancelled(f.task, f.run, f.req, f.dispatchSeq)
}

func (h *Hub) runBotTask(run *activeTaskRun, task state.BotTask, initialPrompt string, req TaskSpawnRequest, isFollowUp bool, startFromMailbox bool, firstClaimLimit int) {
	if req.RecoveryCount > 0 {
		h.seedTaskCrashRecovery(task.ID, req.RecoveryCount)
	}
	var postCleanup []func()
	defer func() {
		for _, fn := range postCleanup {
			fn()
		}
		h.notifyDrainState()
		h.taskWg.Done()
	}()
	defer func() {
		if run.takePendingTakeover() != nil && h.desktop != nil {
			h.desktop.CancelTakeoversByTask(task.ID)
		}
		h.tasksMu.Lock()
		h.clearTaskRunLocked(task.ID, run)
		if !req.ManagedDelivery || isFollowUp {
			if st := h.getTaskStateLocked(task.ID); st != nil {
				st.outboundSent = 0
				h.gcTaskStateLocked(task.ID)
			}
		}
		h.tasksMu.Unlock()
		terminal := false
		cancelled := false
		if h.store != nil {
			if cur, ok, _ := h.store.GetBotTask(task.ID); ok {
				terminal = state.IsTaskTerminalStatus(cur.Status)
				cancelled = cur.Status == state.TaskStatusCancelled
			}
		} else {
			terminal = true
		}
		if cancelled {
			h.tasksMu.Lock()
			if h.activeTaskRunLocked(task.ID) == nil {
				h.deleteTaskFrozenSysPromptLocked(task.ID)
			}
			h.tasksMu.Unlock()
		}
		if sess := run.takeEphemeralBrowserSession(); sess != "" && terminal {
			go h.closeBrowserSession(sess)
		}
		close(run.done)
		h.notifyTaskWaiters(task.ID)
	}()
	baseCtx := h.taskBaseCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	if !isFollowUp {
		h.persistCachedTaskPlacement(task.ID, task.BotID)
	}
	fence := &taskTurnFence{h: h, run: run, task: &task, req: req, dispatchSeq: task.DispatchSeq}
	taskCtx, cancel := context.WithCancel(baseCtx)
	run.mu.Lock()
	if run.cancelled {
		run.finishing, run.followUps = true, nil
		run.mu.Unlock()
		cancel()
		chk := fence.checkCancelOrFenced(nil, false, "on early cancel")
		if chk.fenced {
			return
		}
		fence.exitCancelled(chk, taskCancelExitOpts{})
		return
	}
	oldCancel := run.cancel
	run.cancel = cancel
	run.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	defer cancel()
	durableRun := h.beginDurableTaskRun(taskCtx, task, isFollowUp)
	defer durableRun.close()
	fence.durableRun = durableRun
	if !isFollowUp && len(task.DependsOn) > 0 {
		h.recordTaskProgress(task.ID, "waiting_deps")
		if err := h.waitForTaskDependencies(taskCtx, task); err != nil {
			dropped := run.markFinishing()
			if run.isCancelled() || errors.Is(err, context.Canceled) {
				chk := fence.checkCancelOrFenced(taskCtx, false, "on dep cancel")
				if chk.fenced || chk.shutdown {
					return
				}
				fence.exitCancelled(chk, taskCancelExitOpts{})
				return
			}
			preserved := len(dropped)
			if h.store != nil {
				if pend, pErr := h.store.ListPendingDeliveries(state.DeliveryTargetTask, task.ID, 1000); pErr == nil {
					preserved += len(pend)
				}
			}
			errMsg := err.Error()
			if preserved > 0 {
				errMsg = fmt.Sprintf("%s (%d queued follow-up message(s) preserved)", errMsg, preserved)
			}
			var depErr *taskDepError
			var depReason *state.LocalizedNotice
			if errors.As(err, &depErr) && depErr.reason.HasContent() {
				depReason = depErr.reason
			}
			if h.settleTaskFailureFenced(&task, taskFailureSettleOpts{
				errMsg:             errMsg,
				statusReason:       depReason,
				cardSummary:        "Task ended with error",
				preservedFollowUps: preserved,
				dispatchSeq:        fence.dispatchSeq,
				logDiag:            true,
				run:                run,
				req:                req,
				hop:                run.hop,
				managedDelivery:    req.ManagedDelivery,
				notifyWaiters:      true,
			}) {
				durableRun.finishFailed(errMsg)
				if task.RippleID != "" {
					failedTask := task
					postCleanup = append(postCleanup, func() { h.notifyRippleWorkerFailed(failedTask, errMsg) })
				}
			}
			return
		}
		h.recordTaskProgress(task.ID, "")
		if strings.TrimSpace(task.ProjectID) != "" {
			if syncWarn := h.syncUpstreamDepsBeforeRun(taskCtx, task); syncWarn != "" {
				initialPrompt = initialPrompt + "\n\n" + syncWarn
			}
		}
		if task.RippleID != "" {
			if upstreamCtx := h.buildRippleUpstreamDepsContext(task.RippleID, task.DependsOn); upstreamCtx != "" {
				initialPrompt = initialPrompt + "\n\n" + upstreamCtx
			}
		}
	}
	prompt, turnAttachments, turnFollowUp, useMailbox := initialPrompt, req.Attachments, isFollowUp, startFromMailbox
	if useMailbox {
		prompt, turnAttachments = "", nil
	}
	for {
		var claimed []state.AgentDelivery
		var deliveredRippleSeq int64
		var excludeEventSeqs map[int64]bool
		chk := fence.checkCancelOrFenced(taskCtx, false, "before turn")
		if chk.fenced || chk.shutdown {
			return
		}
		if chk.cancelled {
			fence.exitCancelled(chk, taskCancelExitOpts{})
			return
		}
		if chk.hasLatest {
			zzSet(chk.latest.LastReadSeq > task.LastReadSeq, &task.LastReadSeq, chk.latest.LastReadSeq)
			if chk.latest.Harness != task.Harness && chk.latest.Harness != "" {
				task.Harness, task.RuntimeSessionID = chk.latest.Harness, chk.latest.RuntimeSessionID
			} else if task.RuntimeSessionID == "" && chk.latest.RuntimeSessionID != "" {
				task.RuntimeSessionID = chk.latest.RuntimeSessionID
			}
			task.Model, task.PermissionMode, task.BaseRef, task.ReplyToBotID, task.ReplyDelivery = chk.latest.Model, chk.latest.PermissionMode, chk.latest.BaseRef, chk.latest.ReplyToBotID, chk.latest.ReplyDelivery
		}
		fromMailbox := useMailbox
		h.tasksMu.Lock()
		if run.isCancelled() || taskCtx.Err() != nil {
			h.tasksMu.Unlock()
			chk := fence.checkCancelOrFenced(taskCtx, false, "before dispatch")
			if chk.fenced || chk.shutdown {
				return
			}
			fence.exitCancelled(chk, taskCancelExitOpts{})
			return
		}
		if fromMailbox && h.store != nil {
			if peek, _ := h.store.ListPendingDeliveries(state.DeliveryTargetTask, task.ID, 1); len(peek) == 0 {
				run.mu.Lock()
				run.finishing = true
				run.mu.Unlock()
				h.tasksMu.Unlock()
				break
			}
		}
		nextSeq, bumpErr := h.store.BumpBotTaskDispatchSeq(task.ID)
		if bumpErr != nil {
			h.tasksMu.Unlock()
			log.Printf("[tasks] failed to bump dispatch_seq task=%s: %v", task.ID, bumpErr)
			errMsg := fmt.Sprintf("failed to advance task dispatch sequence: %v", bumpErr)
			if h.finalizeTaskFailed(&task, errMsg, run, req, run.hop, fence.dispatchSeq, 0) {
				durableRun.finishFailed(errMsg)
			}
			_ = run.markFinishing()
			return
		}
		fence.dispatchSeq = nextSeq
		delete(h.fencedTasks, task.ID)
		if task.DispatchSeq = nextSeq; fromMailbox && h.store != nil {
			claimLimit := 100
			if firstClaimLimit > 0 {
				claimLimit, firstClaimLimit = firstClaimLimit, 0
			}
			var cErr error
			if claimed, cErr = h.store.ClaimPendingDeliveries(state.DeliveryTargetTask, task.ID, fence.dispatchSeq, claimLimit); cErr != nil {
				h.tasksMu.Unlock()
				log.Printf("[tasks] claim pending deliveries failed task=%s: %v", task.ID, cErr)
				errMsg := fmt.Sprintf("failed to claim pending task deliveries: %v", cErr)
				if h.finalizeTaskFailed(&task, errMsg, run, req, run.hop, fence.dispatchSeq, 0) {
					durableRun.finishFailed(errMsg)
				}
				_ = run.markFinishing()
				return
			}
			if len(claimed) == 0 {
				run.mu.Lock()
				run.finishing = true
				run.mu.Unlock()
				h.tasksMu.Unlock()
				break
			}
		}
		h.tasksMu.Unlock()
		cancelledInMutate := false
		var clearedStallCardID string
		committed, alreadyCancelled, curLatest := fence.commitFenced("running", false, len(claimed) > 0, func(cur state.BotTask, hasCur bool) bool {
			if (hasCur && cur.Status == state.TaskStatusCancelled) || run.isCancelled() {
				cancelledInMutate = true
				return false
			}
			now := h.now().UTC().Format(time.RFC3339Nano)
			if hasCur {
				mergeExternalTaskFields(&task, cur)
				if cid := strings.TrimSpace(cur.StallAlertCardID); cid != "" {
					clearedStallCardID = cid
				}
			}
			if clearedStallCardID == "" {
				clearedStallCardID = strings.TrimSpace(task.StallAlertCardID)
			}
			task.Status = state.TaskStatusRunning
			task.StatusReason = nil
			run.setQueued(false)
			zzSet(task.StartedAt == "", &task.StartedAt, now)
			task.LastProgressAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
			task.CurrentAction = "working"
			task.StalledAt = ""
			task.StallAlertCardID = ""
			task.CheckpointRef = ""
			run.mu.Lock()
			if clearedStallCardID == "" && run.stallAlertCardID != "" {
				clearedStallCardID = strings.TrimSpace(run.stallAlertCardID)
			}
			run.lastProgressAt = h.now().UTC()
			run.lastHeartbeatAt = run.lastProgressAt
			run.actionStartedAt = run.lastProgressAt
			run.phase = taskPhaseThinking
			run.openToolCount = 0
			run.activeTool = ""
			run.reconnecting = false
			run.currentAction = "working"
			run.stalledAt = time.Time{}
			run.stallAlertCardID = ""
			run.stallStage = taskStallStageNone
			run.stallEpisodeSeq++
			run.stallCheckWakeAt = time.Time{}
			run.stallSnoozedUntil = time.Time{}
			run.hardStopDeadline = time.Time{}
			run.waitingUserSince = time.Time{}
			run.waitingUserPrevPhase = ""
			run.lastProgressPersist = run.lastProgressAt
			run.mu.Unlock()
			return true
		})
		if committed && clearedStallCardID != "" {
			h.resolveTaskSystemCard(clearedStallCardID, state.ChatCardStatusDismissed, state.CardResolveReasonResumed, "Resumed", "Task resumed on follow-up")
		}
		if !committed {
			if cancelledInMutate {
				fence.exitCancelled(taskFenceCheckResult{
					cancelled:        true,
					alreadyCancelled: alreadyCancelled,
					latest:           curLatest,
					hasLatest:        curLatest.ID != "",
				}, taskCancelExitOpts{})
			}
			return
		}
		if len(claimed) > 0 {
			emittedUserEvent := false
			for _, d := range claimed {
				if p := decodeTaskDeliveryPayload(d.PayloadJSON); p.EventSeq == 0 && (strings.TrimSpace(p.Text) != "" || len(p.Media) > 0) && h.store != nil {
					evPayload := map[string]any{"role": "user", "text": strings.TrimSpace(p.Text)}
					if len(p.Media) > 0 {
						evPayload["media"] = p.Media
					}
					if strings.TrimSpace(p.ClientMsgID) != "" {
						evPayload["clientMsgId"] = strings.TrimSpace(p.ClientMsgID)
					}
					if ev, evErr := h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventMessage, evPayload); evErr == nil {
						if excludeEventSeqs == nil {
							excludeEventSeqs = make(map[int64]bool)
						}
						excludeEventSeqs[ev.Seq] = true
						h.broadcast(Event{Type: "task_event", BotID: task.BotID, Payload: ev})
						emittedUserEvent = true
					}
				}
			}
			if emittedUserEvent {
				h.hydrateTaskLiveState(&task)
				h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
			}
			var coalescedExclude map[int64]bool
			prompt, turnAttachments, deliveredRippleSeq, coalescedExclude = h.coalesceTaskDeliveries(task, claimed)
			for seq := range coalescedExclude {
				if excludeEventSeqs == nil {
					excludeEventSeqs = make(map[int64]bool)
				}
				excludeEventSeqs[seq] = true
			}
			if strings.TrimSpace(prompt) == "" && len(turnAttachments) == 0 {
				_, _ = h.store.AckDeliveriesByDispatch(state.DeliveryTargetTask, task.ID, fence.dispatchSeq)
				prompt, turnAttachments = "", nil
				continue
			}
			if task.Kind == state.TaskKindDesktop {
				prompt = buildDesktopFollowUpPrompt(task, prompt, len(turnAttachments) > 0)
			}
		}
		_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{"status": state.TaskStatusRunning})
		h.hydrateTaskLiveState(&task)
		h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
		if task.RippleID != "" {
			h.broadcastRippleUpdated(task.RippleID)
		}
		executedHarness, executedModel := h.resolveTaskHarness(task), strings.TrimSpace(task.Model)
		var turnStartBoardSeq int64
		if task.RippleID != "" && h.store != nil {
			if latestPost, lErr := h.store.LatestRipplePost(task.RippleID); lErr == nil && latestPost != nil {
				turnStartBoardSeq = latestPost.Seq
			}
		}
		turnStartedAt, started, durableStepSeq := time.Now().UTC(), time.Now(), durableRun.beginTurnStep("harness_turn", durableTurnStepInput{Harness: executedHarness, Model: executedModel, DeviceID: task.DeviceID, FollowUp: turnFollowUp})
		res, err := h.executeBotTaskTurn(taskCtx, &task, prompt, turnAttachments, req, run.hop, turnFollowUp, fence.dispatchSeq, excludeEventSeqs)
		req.AttachRunID, req.InFlightRunID, req.OverridePrompt = "", "", ""
		if errors.Is(err, runnerd.ErrRunDetached) || errors.Is(err, errTaskShutdownRecoverable) {
			_ = run.markFinishing()
			return
		}
		elapsedMs := time.Since(started).Milliseconds()
		durableRun.completeTurnStep(durableStepSeq, res, err)
		var turnCost float64
		var executedProvider string
		var turnContextTokens, turnContextWindowTokens int
		isManualCompact := strings.EqualFold(strings.TrimSpace(prompt), "/compact")
		run.clearLiveUsage()
		if res != nil {
			if res.SessionID != "" {
				task.RuntimeSessionID = res.SessionID
			}
			if len(res.Tools) > 0 {
				task.Tools = append(task.Tools, res.Tools...)
			}
			dur := res.DurationMs
			zzSet(dur <= 0, &dur, elapsedMs)
			task.DurationMs += dur
			zzSet((strings.TrimSpace(res.Provider)) != "", &executedProvider, strings.TrimSpace(res.Provider))
			zzSet((strings.TrimSpace(res.Model)) != "", &executedModel, strings.TrimSpace(res.Model))
			harness.EnsureUsageCost(executedModel, &res.Usage)
			turnCost = res.Usage.CostUSD
			task.CostUSD = roundCost(task.CostUSD + turnCost)
			task.InputTokens += res.Usage.InputTokens
			task.OutputTokens += res.Usage.OutputTokens
			if isManualCompact {
				if res.Usage.ContextUsedTokens > 0 {
					task.LastContextTokens, turnContextTokens = res.Usage.ContextUsedTokens, res.Usage.ContextUsedTokens
				} else if err == nil {
					task.LastContextTokens, turnContextTokens = 0, 0
				}
			} else if ctxTok := res.Usage.ContextTokens(); ctxTok > 0 {
				task.LastContextTokens, turnContextTokens = ctxTok, ctxTok
			}
			if res.Usage.ContextWindowTokens > 0 {
				task.LastContextWindowTokens, turnContextWindowTokens = res.Usage.ContextWindowTokens, res.Usage.ContextWindowTokens
			}
			if strings.TrimSpace(res.Text) != "" || err == nil {
				task.Output = res.Text
			}
		} else if err != nil {
			task.DurationMs += elapsedMs
		}
		turnRuntimeSessionID := strings.TrimSpace(task.RuntimeSessionID)
		afterChk := fence.checkCancelOrFenced(taskCtx, len(claimed) > 0, "after turn")
		if afterChk.fenced || afterChk.shutdown {
			return
		}
		if afterChk.cancelled {
			fence.exitCancelled(afterChk, taskCancelExitOpts{
				persistTurnMetrics:       true,
				countRippleTurn:          true,
				turnCost:                 turnCost,
				cancelPendingInteractive: true,
			})
			return
		}
		if task.RippleID != "" && h.store != nil {
			_ = h.store.IncrementRippleStats(task.RippleID, 1, turnCost)
		}
		if err != nil {
			if run.takePendingTakeover() != nil && h.desktop != nil {
				h.desktop.CancelTakeoversByTask(task.ID)
			}
			_ = run.takePendingCard()
			droppedMem := run.markFinishing()
			preserved := len(droppedMem)
			if task.Kind == state.TaskKindDesktop {
				if h.store != nil {
					_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, task.ID)
				}
				preserved = 0
			} else {
				if len(claimed) > 0 && h.store != nil {
					_, _ = h.store.ReleaseInFlightDeliveries(state.DeliveryTargetTask, task.ID, fence.dispatchSeq)
				}
				if h.store != nil {
					if pend, pErr := h.store.ListPendingDeliveries(state.DeliveryTargetTask, task.ID, 1000); pErr == nil {
						preserved += len(pend)
					}
				}
			}
			if kind := ClassifyModelFailureKind(err, false); kind != "" {
				h.RecordModelHarnessFailure(executedHarness, executedModel, kind, task.BotID, task.ID)
			}
			errMsg := err.Error()
			if preserved > 0 {
				errMsg = fmt.Sprintf("%s (%d queued follow-up message(s) preserved)", errMsg, preserved)
			}
			if task.Kind != state.TaskKindRoutine && !req.ManagedDelivery && isRippleQuotaError(err) {
				if notify := h.finalizeTaskPausedQuota(&task, errMsg, fence.dispatchSeq, preserved, run.hop); notify != nil {
					postCleanup = append(postCleanup, notify)
				}
				return
			}
			if isRemoteAgentTask(task.Kind, task.DeviceID) && isRemoteOfflineTaskError(errMsg) {
				hostID := firstNonEmptyTrimmed(task.DeviceID, firstNonEmptyTrimmed(task.OriginHost, "remote"))
				hostName := h.resolveDeviceDisplayName(hostID)
				paused, deps, changed := h.pauseTaskForOfflineHost(task, hostID, hostName)
				if changed {
					postCleanup = append(postCleanup, func() {
						if paused.Kind == state.TaskKindRoutine && strings.TrimSpace(paused.RoutineID) != "" {
							h.handleInterruptedRoutineForOfflineHost(paused, hostID, hostName)
						} else {
							h.wakeMainBotsForOfflineHost(hostID, hostName, []state.BotTask{paused}, deps)
						}
					})
					return
				}
				if paused.Status == state.TaskStatusPausedOffline {
					return
				}
			}
			var depErr *taskDepError
			var depReason *state.LocalizedNotice
			if errors.As(err, &depErr) && depErr.reason.HasContent() {
				depReason = depErr.reason
			}
			if h.settleTaskFailureFenced(&task, taskFailureSettleOpts{
				errMsg:             errMsg,
				statusReason:       depReason,
				cardSummary:        "Task ended with error",
				preservedFollowUps: preserved,
				dispatchSeq:        fence.dispatchSeq,
				logDiag:            true,
				run:                run,
				req:                req,
				hop:                run.hop,
				managedDelivery:    req.ManagedDelivery,
				notifyWaiters:      true,
			}) {
				durableRun.finishFailed(errMsg)
				if task.RippleID != "" {
					failedTask := task
					postCleanup = append(postCleanup, func() { h.notifyRippleWorkerFailed(failedTask, errMsg) })
				}
			}
			return
		}
		committed, alreadyCancelled, curAfter := fence.commitFenced("turn result", false, len(claimed) > 0, func(cur state.BotTask, hasCur bool) bool {
			if hasCur && cur.Status == state.TaskStatusCancelled {
				return false
			}
			if hasCur {
				mergeExternalTaskFields(&task, cur)
				zzSet(cur.LastReadSeq > task.LastReadSeq, &task.LastReadSeq, cur.LastReadSeq)
				if cur.Harness != executedHarness && cur.Harness != "" {
					task.Harness, task.RuntimeSessionID = cur.Harness, cur.RuntimeSessionID
				} else if task.RuntimeSessionID == "" && cur.RuntimeSessionID != "" {
					task.RuntimeSessionID = cur.RuntimeSessionID
				}
				task.Model, task.PermissionMode, task.ReplyToBotID, task.ReplyDelivery = cur.Model, cur.PermissionMode, cur.ReplyToBotID, cur.ReplyDelivery
			}
			zzSet(deliveredRippleSeq > task.LastReadSeq, &task.LastReadSeq, deliveredRippleSeq)
			if run.hasPendingTakeover() {
				task.Status = state.TaskStatusWaitingTakeover
			} else if run.hasPendingSecret() {
				task.Status = state.TaskStatusWaitingSecret
			} else if run.hasPendingCard() {
				task.Status = state.TaskStatusWaitingQuestion
			}
			return true
		})
		if alreadyCancelled {
			fence.exitCancelled(taskFenceCheckResult{cancelled: true, alreadyCancelled: true, latest: curAfter, hasLatest: true}, taskCancelExitOpts{})
			return
		}
		if !committed {
			return
		}
		if len(claimed) > 0 && h.store != nil {
			_, _ = h.store.AckDeliveriesByDispatch(state.DeliveryTargetTask, task.ID, fence.dispatchSeq)
		}
		if res != nil {
			_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventMessage, map[string]any{"role": "assistant", "text": res.Text, "runtimeSessionId": turnRuntimeSessionID})
		}
		if taskSupportsPersistentSession(task.Kind) && h.store != nil {
			h.recordTaskHarnessBinding(task, executedHarness, executedProvider, executedModel, turnRuntimeSessionID, turnContextTokens, turnContextWindowTokens, isManualCompact && turnContextTokens == 0)
		}
		if res != nil && task.RippleID != "" {
			h.maybeAutoPostRippleWorkerOutput(task, res.Text, turnStartedAt, turnStartBoardSeq)
		}
		pendingTakeover := run.takePendingTakeover()
		pendingSecret := run.takePendingSecret()
		pendingCard := run.takePendingCard()
		if pendingTakeover != nil || pendingSecret != nil || pendingCard != nil {
			var resumePrompt string
			var resumed bool
			var abortReason interactiveAbortReason
			switch {
			case pendingSecret != nil && pendingTakeover == nil && pendingCard == nil:
				resumePrompt, abortReason, resumed = h.waitTaskSecretResume(taskCtx, run, &task, pendingSecret)
			case pendingTakeover != nil && pendingSecret == nil && pendingCard == nil:
				note, target, reason, revoked, abort, ok := h.waitTaskTakeoverResume(taskCtx, run, &task, pendingTakeover)
				abortReason = abort
				if ok {
					if revoked {
						resumePrompt = buildTaskTakeoverRevokedRedirectPrompt(task, target, reason, note)
					} else {
						resumePrompt = buildTaskTakeoverResumePrompt(task, target, reason, note)
					}
					resumed = true
				}
			case pendingCard != nil && pendingTakeover == nil && pendingSecret == nil:
				cardPrompt, abort, ok := h.waitTaskCardResume(taskCtx, run, &task, pendingCard)
				abortReason = abort
				if ok {
					if task.Kind == state.TaskKindDesktop {
						resumePrompt = buildDesktopFollowUpPrompt(task, cardPrompt, false)
					} else {
						resumePrompt = cardPrompt
					}
					resumed = true
				}
			default:
				resumePrompt, abortReason, resumed = h.waitTaskInteractiveResume(taskCtx, run, &task, pendingTakeover, pendingSecret, pendingCard)
			}
			if !resumed {
				resumeChk := fence.checkCancelOrFenced(taskCtx, false, "on interactive resume")
				if resumeChk.fenced || resumeChk.shutdown {
					return
				}
				if !resumeChk.alreadyCancelled && abortReason.code != "" {
					task.Error = abortReason.message
					task.StatusReason = state.NewLocalizedNotice(abortReason.code, nil)
				}
				fence.exitCancelled(resumeChk, taskCancelExitOpts{})
				return
			}
			prompt = resumePrompt
			turnAttachments, turnFollowUp, useMailbox = nil, true, false
			continue
		}
		h.tasksMu.Lock()
		run.mu.Lock()
		hasMore := false
		if !run.cancelled {
			if h.store != nil {
				if pend, pErr := h.store.ListPendingDeliveries(state.DeliveryTargetTask, task.ID, 1); pErr == nil && len(pend) > 0 {
					hasMore = true
				}
			} else if len(run.followUps) > 0 {
				nextFU := run.followUps[0]
				run.followUps, prompt = run.followUps[1:], nextFU.Text
				if task.Kind == state.TaskKindDesktop {
					prompt = buildDesktopFollowUpPrompt(task, nextFU.Text, len(nextFU.Attachments) > 0)
				}
				turnAttachments, turnFollowUp, hasMore = nextFU.Attachments, true, true
			}
		}
		if hasMore {
			run.mu.Unlock()
			h.tasksMu.Unlock()
			if h.store != nil {
				prompt, turnAttachments, turnFollowUp, useMailbox = "", nil, true, true
			}
			continue
		}
		run.finishing = true
		run.mu.Unlock()
		h.tasksMu.Unlock()
		break
	}
	termChk := fence.checkCancelOrFenced(nil, false, "before terminal commit")
	if termChk.fenced {
		return
	}
	if termChk.cancelled {
		fence.exitCancelled(termChk, taskCancelExitOpts{persistTurnMetrics: true})
		return
	}
	applyExternalOnTerminal := func(cur state.BotTask, hasCur bool) bool {
		if hasCur && cur.Status == state.TaskStatusCancelled {
			return false
		}
		if hasCur {
			mergeExternalTaskFields(&task, cur)
			if cur.Harness != "" && cur.Harness != task.Harness {
				task.Harness, task.RuntimeSessionID = cur.Harness, cur.RuntimeSessionID
			} else if task.RuntimeSessionID == "" && cur.RuntimeSessionID != "" {
				task.RuntimeSessionID = cur.RuntimeSessionID
			}
			task.Model, task.PermissionMode, task.ReplyToBotID, task.ReplyDelivery = cur.Model, cur.PermissionMode, cur.ReplyToBotID, cur.ReplyDelivery
		}
		return true
	}
	if task.RippleID != "" && h.shouldRippleMemberWait(task.RippleID) {
		var waitingAlertCardID string
		committed, alreadyCancelled, cur := fence.commitFenced("waiting", true, false, func(cur state.BotTask, hasCur bool) bool {
			if !applyExternalOnTerminal(cur, hasCur) {
				return false
			}
			if hasCur && cur.StallAlertCardID != "" {
				waitingAlertCardID = cur.StallAlertCardID
			} else if task.StallAlertCardID != "" {
				waitingAlertCardID = task.StallAlertCardID
			} else if _, _, _, runCard := run.progressSnapshot(); runCard != "" {
				waitingAlertCardID = runCard
			}
			task.Status, task.Error = state.TaskStatusWaiting, ""
			task.StatusReason = nil
			task.StalledAt, task.StallAlertCardID = "", ""
			return true
		})
		if alreadyCancelled {
			fence.exitCancelled(taskFenceCheckResult{cancelled: true, alreadyCancelled: true, latest: cur, hasLatest: true}, taskCancelExitOpts{persistTurnMetrics: true})
			return
		}
		if !committed {
			return
		}
		if waitingAlertCardID != "" {
			h.resolveTaskSystemCard(waitingAlertCardID, state.ChatCardStatusDismissed, state.CardResolveReasonCompleted, "Completed", "Task turn completed")
		}
		if h.isRemoteBrainTask(&task) {
			h.markRemoteBridgeIdle(task.ID)
		}
		_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{"status": state.TaskStatusWaiting})
		h.hydrateTaskLiveState(&task)
		h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: task})
		h.broadcastRippleUpdated(task.RippleID)
		h.triggerBestEffortProjectPush(firstNonEmptyTrimmed(task.ProjectID, req.ProjectID), task.DeviceID, task.WorkspaceID, task.Workdir)
		run.invokeOnFinished(task)
		return
	}
	var completedAlertCardID string
	committed, alreadyCancelled, cur := fence.commitFenced("completed", true, false, func(cur state.BotTask, hasCur bool) bool {
		if !applyExternalOnTerminal(cur, hasCur) {
			return false
		}
		if hasCur && cur.StallAlertCardID != "" {
			completedAlertCardID = cur.StallAlertCardID
		} else if task.StallAlertCardID != "" {
			completedAlertCardID = task.StallAlertCardID
		} else if _, _, _, runCard := run.progressSnapshot(); runCard != "" {
			completedAlertCardID = runCard
		}
		task.Status, task.Error = state.TaskStatusCompleted, ""
		task.StatusReason = nil
		task.StalledAt, task.StallAlertCardID, task.CurrentAction = "", "", ""
		task.LastProgressAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
		task.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		return true
	})
	if alreadyCancelled {
		fence.exitCancelled(taskFenceCheckResult{cancelled: true, alreadyCancelled: true, latest: cur, hasLatest: true}, taskCancelExitOpts{persistTurnMetrics: true})
		return
	}
	if !committed {
		return
	}
	if completedAlertCardID != "" {
		h.resolveTaskSystemCard(completedAlertCardID, state.ChatCardStatusDismissed, state.CardResolveReasonCompleted, "Completed", "Task completed")
	}
	durableRun.finishCompleted(task.Output)
	h.CancelSecretsByTask(task.ID)
	h.cleanupTaskHarnessState(task.ID)
	if h.isRemoteBrainTask(&task) {
		if !taskSupportsPersistentSession(task.Kind) {
			h.removeRemoteBridge(task.ID)
		} else {
			h.markRemoteBridgeIdle(task.ID)
		}
	}
	completedPayload := map[string]any{"status": state.TaskStatusCompleted}
	if completedAlertCardID != "" {
		completedPayload["stallCardId"] = completedAlertCardID
		completedPayload["stallCardStatus"] = state.ChatCardStatusDismissed
		completedPayload["stallCardReason"] = state.CardResolveReasonCompleted
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, completedPayload)
	h.resetBotConsecutiveErrors(task.BotID)
	h.hydrateTaskLiveState(&task)
	h.broadcast(Event{Type: "task_completed", BotID: task.BotID, Payload: task})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	h.deliverTaskOutcomeOnce(run, task, run.hop, req.ManagedDelivery)
	h.triggerBestEffortProjectPush(firstNonEmptyTrimmed(task.ProjectID, req.ProjectID), task.DeviceID, task.WorkspaceID, task.Workdir)
	run.invokeOnFinished(task)
}
func (h *Hub) finalizeTaskCancelled(task *state.BotTask, run *activeTaskRun, req TaskSpawnRequest, dispatchSeq int64) {
	var cancelledAlertCardID string
	h.tasksMu.Lock()
	if cur, ok, _ := h.store.GetBotTaskFresh(task.ID); ok {
		if cur.DispatchSeq != dispatchSeq {
			if !state.IsTaskTerminalStatus(cur.Status) && cur.DispatchSeq > dispatchSeq {
				h.recordFencedTaskLocked(task.ID, cur.DispatchSeq)
			}
			h.tasksMu.Unlock()
			log.Printf("[tasks] fenced out persisting cancelled task=%s dispatchSeq=%d currentSeq=%d", task.ID, dispatchSeq, cur.DispatchSeq)
			return
		}
		mergeExternalTaskFields(task, cur)
		cancelledAlertCardID = strings.TrimSpace(cur.StallAlertCardID)
	}
	mergeRunProgressIntoTask(task, run)
	task.StalledAt, task.StallAlertCardID = "", ""
	if task.Status = state.TaskStatusCancelled; task.FinishedAt == "" {
		task.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	updated, uErr := h.store.UpdateBotTaskFenced(*task, dispatchSeq)
	h.tasksMu.Unlock()
	if uErr != nil || !updated {
		if uErr == nil && !updated && h.store != nil {
			if cur2, ok2, _ := h.store.GetBotTaskFresh(task.ID); ok2 && !state.IsTaskTerminalStatus(cur2.Status) && cur2.DispatchSeq > dispatchSeq {
				h.recordFencedTask(task.ID, cur2.DispatchSeq)
			}
		}
		log.Printf("[tasks] fenced out persisting cancelled task=%s dispatchSeq=%d err=%v", task.ID, dispatchSeq, uErr)
		return
	}
	if cancelledAlertCardID != "" {
		h.resolveTaskSystemCard(cancelledAlertCardID, state.ChatCardStatusConfirmed, state.CardResolveReasonStop, "Stopped", "Task stopped")
	}
	if h.store != nil {
		_, _ = h.store.MarkDeliveriesDead(state.DeliveryTargetTask, task.ID)
	}
	h.removeRemoteBridge(task.ID)
	h.cancelDurableTask(task.ID, "task cancelled")
	h.CancelSecretsByTask(task.ID)
	h.CancelVaultSaveProposalsByTask(task.ID)
	h.cleanupTaskHarnessState(task.ID)
	cancelEvPayload := map[string]any{"status": state.TaskStatusCancelled}
	if strings.TrimSpace(task.Error) != "" {
		cancelEvPayload["error"] = task.Error
	}
	if task.StatusReason.HasContent() {
		cancelEvPayload["reasonCode"] = task.StatusReason.Code
		if len(task.StatusReason.Params) > 0 {
			cancelEvPayload["reasonParams"] = task.StatusReason.Params
		}
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, cancelEvPayload)
	h.hydrateTaskLiveState(task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: *task})
	h.broadcast(Event{Type: "task_completed", BotID: task.BotID, Payload: *task})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	if !h.isClosed() {
		hop := req.Hop
		if run != nil {
			hop = run.hop
		}
		h.deliverTaskOutcomeOnce(run, *task, hop, req.ManagedDelivery)
	}
	if run != nil {
		run.invokeOnFinished(*task)
	} else if req.OnFinished != nil {
		req.OnFinished(*task)
	}
}
func (h *Hub) finalizeTaskPausedQuota(task *state.BotTask, errMsg string, dispatchSeq int64, preservedFollowUps int, hop int) func() {
	var quotaAlertCardID string
	h.tasksMu.Lock()
	if cur, ok, _ := h.store.GetBotTaskFresh(task.ID); ok {
		if cur.DispatchSeq != dispatchSeq {
			if !state.IsTaskTerminalStatus(cur.Status) && cur.DispatchSeq > dispatchSeq {
				h.recordFencedTaskLocked(task.ID, cur.DispatchSeq)
			}
			h.tasksMu.Unlock()
			log.Printf("[tasks] fenced out persisting paused_quota task=%s dispatchSeq=%d currentSeq=%d", task.ID, dispatchSeq, cur.DispatchSeq)
			return nil
		}
		if cur.Status == state.TaskStatusCancelled {
			h.tasksMu.Unlock()
			return nil
		}
		mergeExternalTaskFields(task, cur)
		quotaAlertCardID = strings.TrimSpace(cur.StallAlertCardID)
	}
	if quotaAlertCardID == "" {
		quotaAlertCardID = strings.TrimSpace(task.StallAlertCardID)
	}
	task.Status, task.Error = state.TaskStatusPausedQuota, errMsg
	quotaParams := map[string]string{"harness": strings.TrimSpace(task.Harness), "model": strings.TrimSpace(task.Model)}
	task.StatusReason = state.NewLocalizedNotice(state.TaskReasonQuotaPaused, quotaParams)
	task.StalledAt, task.StallAlertCardID = "", ""
	updated, uErr := h.store.UpdateBotTaskFenced(*task, dispatchSeq)
	h.tasksMu.Unlock()
	if uErr != nil || !updated {
		if uErr == nil && !updated && h.store != nil {
			if cur2, ok2, _ := h.store.GetBotTaskFresh(task.ID); ok2 && !state.IsTaskTerminalStatus(cur2.Status) && cur2.DispatchSeq > dispatchSeq {
				h.recordFencedTask(task.ID, cur2.DispatchSeq)
			}
		}
		log.Printf("[tasks] fenced out persisting paused_quota task=%s dispatchSeq=%d err=%v", task.ID, dispatchSeq, uErr)
		return nil
	}
	if quotaAlertCardID != "" {
		h.resolveTaskSystemCard(quotaAlertCardID, state.ChatCardStatusDismissed, state.CardResolveReasonFailed, "Failed", "Task paused due to model quota/rate limit")
	}
	if preservedFollowUps > 0 {
		_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventError, map[string]any{"error": errMsg, "preservedFollowUps": preservedFollowUps})
	}
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventError, map[string]any{"error": errMsg, "code": "quota_paused"})
	_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventStatus, map[string]any{"status": state.TaskStatusPausedQuota, "reasonCode": state.TaskReasonQuotaPaused, "reasonParams": quotaParams})
	h.hydrateTaskLiveState(task)
	h.broadcast(Event{Type: "task_updated", BotID: task.BotID, Payload: *task})
	h.broadcast(Event{Type: "task_paused_quota", BotID: task.BotID, Payload: map[string]any{
		"taskId":  task.ID,
		"botId":   task.BotID,
		"alias":   task.Alias,
		"title":   task.Title,
		"harness": task.Harness,
		"model":   task.Model,
		"error":   firstLineSummary(errMsg, 160),
	}})
	if task.RippleID != "" {
		h.broadcastRippleUpdated(task.RippleID)
	}
	h.notifyTaskWaiters(task.ID)
	h.SyncSystemAlerts()
	pausedTask := *task
	modelCtx := h.FormatModelHarnessFailureContext(pausedTask.Harness, pausedTask.Model, pausedTask.ID, errors.New(errMsg), false)
	if pausedTask.RippleID != "" {
		return func() {
			body := fmt.Sprintf("@coordinator Member @%s paused due to model quota/rate limit (`%s/%s`): %s\nSwitch its model or harness (`pebble ripple model --id %s --alias %s --model <model>`) to resume.", pausedTask.Alias, pausedTask.Harness, pausedTask.Model, firstLineSummary(errMsg, 180), pausedTask.RippleID, pausedTask.Alias)
			if modelCtx != "" {
				body += "\n" + modelCtx
			}
			_, _ = h.PostRippleBoard(context.Background(), pausedTask.RippleID, RipplePostRequest{AuthorKind: state.RippleAuthorSystem, AuthorID: "system", AuthorAlias: "system", Kind: state.RipplePostKindSystem, Mentions: []string{"coordinator"}, ExplicitMentionsOnly: true, Body: body})
		}
	}
	if strings.TrimSpace(pausedTask.ReplyToBotID) != "" || !h.hasBot(pausedTask.BotID) || hop >= MaxBotHopDepth {
		return nil
	}
	return func() {
		label := firstNonEmptyTrimmed(pausedTask.Title, pausedTask.ID)
		summary := fmt.Sprintf("[Task paused (quota limit): %s (id=%s, kind=%s)]\nModel: %s/%s\nError: %s", label, pausedTask.ID, pausedTask.Kind, pausedTask.Harness, pausedTask.Model, boundWakeOutput(errMsg, pausedTask.ID))
		if modelCtx != "" {
			summary += "\n" + modelCtx
		}
		summary += "\n\n[Coordinator action: this background task was gently paused in `paused_quota` due to a model quota/rate limit. Switch its model or harness (`task_update`) and resume it via `task_send`, or inform the user concisely in plain language. Reply with ONLY `NO_REPLY` to stay silent.]"
		h.enqueueTaskWakeCoalesced(pausedTask, summary, hop+1)
	}
}
func (h *Hub) finalizeTaskFailed(task *state.BotTask, errMsg string, run *activeTaskRun, req TaskSpawnRequest, hop int, dispatchSeq int64, preservedFollowUps int) bool {
	return h.settleTaskFailureFenced(task, taskFailureSettleOpts{
		errMsg:             errMsg,
		cardSummary:        "Task ended with error",
		preservedFollowUps: preservedFollowUps,
		dispatchSeq:        dispatchSeq,
		logDiag:            true,
		run:                run,
		req:                req,
		hop:                hop,
		managedDelivery:    req.ManagedDelivery,
	})
}
func isRemoteBrainPlacement(task *state.BotTask, placementRec taskPlacementRecord, hasPlacement bool) bool {
	if task == nil {
		return false
	}
	return isRemoteAgentTask(task.Kind, task.DeviceID) || (hasPlacement && !placementRec.Decision.BrainIsLocal && strings.TrimSpace(placementRec.Decision.BrainPeerID) != "" && !strings.EqualFold(placementRec.Decision.BrainPeerID, "local"))
}
func (h *Hub) isRemoteBrainTask(task *state.BotTask) bool {
	if task == nil {
		return false
	}
	if isRemoteAgentTask(task.Kind, task.DeviceID) {
		return true
	}
	if task.Placement != nil {
		agentID := strings.TrimSpace(task.Placement.AgentHostID)
		if agentID == "" || strings.EqualFold(agentID, "local") || task.Placement.Mode == string(execplane.ModeLocalSamePeer) {
			return false
		}
		return !h.isLocalNodeTarget(agentID)
	}
	placementRec, hasPlacement := h.getTaskPlacementRecord(task.ID)
	return isRemoteBrainPlacement(task, placementRec, hasPlacement)
}
func (h *Hub) executeBotTaskTurn(ctx context.Context, task *state.BotTask, prompt string, attachments []harness.Attachment, req TaskSpawnRequest, hop int, isFollowUp bool, dispatchSeq int64, excludeEventSeqs map[int64]bool) (*harness.TurnResult, error) {
	h.lanesMu.RLock()
	lane, ok := h.lanes[task.BotID]
	var bot config.BotConfig
	var hubURL, cfgPath string
	var mcpCmd []string
	if ok {
		bot = lane.bot
		hubURL = h.cfg.HTTP.BaseURL()
		cfgPath = h.cfg.ConfigPath
		mcpCmd = config.MCPCommand(h.cfg, bot.ID)
	}
	h.lanesMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", task.BotID, ErrBotNotFound)
	}
	if hk := strings.TrimSpace(task.Harness); hk != "" && hk != bot.Harness {
		if bot.Harness = hk; strings.TrimSpace(task.Model) == "" {
			h.lanesMu.RLock()
			bot.Model = h.cfg.DefaultModelFor(bot.Harness)
			h.lanesMu.RUnlock()
			bot.ModelInherited = true
		}
	}
	if m := strings.TrimSpace(task.Model); m != "" {
		bot.Model, bot.ModelInherited = m, false
	}
	if req.TimeoutSec > 0 {
		bot.TimeoutSec = req.TimeoutSec
	} else if task.Kind == state.TaskKindDesktop || task.Kind == state.TaskKindWorker {
		zzSet(bot.TimeoutSec <= 0 || bot.TimeoutSec == config.LegacyDefaultBotTimeoutSec || bot.TimeoutSec == config.DefaultBotTimeoutSec, &bot.TimeoutSec, 0)
	} else {
		bot.TimeoutSec = effectiveBotTurnTimeoutSec(bot.TimeoutSec)
	}
	permMode := bot.EffectivePermissionMode()
	if norm, err := config.NormalizePermissionMode(task.PermissionMode); err == nil && norm != "" {
		permMode, bot.PermissionMode, bot.AutoApprove = norm, norm, nil
	}
	h.recordTaskHop(bot.ID, task.ID, hop)
	defer h.clearTaskHop(bot.ID, task.ID)
	if run := h.lookupTaskRun(task.ID); run != nil {
		run.resetTurnDelegationState()
	}
	placementRec, hasPlacement := h.getTaskPlacementRecord(task.ID)
	isRemoteBrain, role := isRemoteBrainPlacement(task, placementRec, hasPlacement), strings.TrimSpace(req.MCPRole)
	isComputerUse, canApprove, scopedDeviceID := strings.EqualFold(role, "computer_use") || task.Kind == state.TaskKindDesktop, false, strings.TrimSpace(task.DeviceID)
	if hasPlacement && placementRec.Decision.IsSplit() {
		if tid := strings.TrimSpace(placementRec.TargetDeviceID); tid != "" {
			scopedDeviceID = tid
		} else if hid := strings.TrimSpace(placementRec.Decision.HandsPeerID); hid != "" {
			scopedDeviceID = hid
		}
	}
	scopedTok := h.IssueScopedToken(ScopedTokenClaims{BotID: bot.ID, TaskID: task.ID, TaskKind: task.Kind, DeviceID: scopedDeviceID, Role: role, CanApprove: canApprove})
	defer h.RevokeScopedToken(scopedTok)
	if isRemoteBrain {
		remoteEnv := make(map[string]string, len(req.ExtraEnv)+19)
		if session, _, _, _ := h.GetBotBrowserInfo(bot.ID); session != "" {
			remoteEnv["AGENT_BROWSER_SESSION"] = session
		}
		if bot.EffectiveBrowserMode() == "attach" && strings.TrimSpace(bot.Env["PEBBLE_BROWSER_AUTO_CONNECT"]) == "" {
			remoteEnv["PEBBLE_BROWSER_AUTO_CONNECT"] = "1"
		}
		for k, v := range req.ExtraEnv {
			if k != "" && v != "" {
				remoteEnv[k] = v
			}
		}
		if remoteEnv["PEBBLE_HOP"] = strconv.Itoa(hop); task.ID != "" {
			remoteEnv["PEBBLE_TASK_ID"] = task.ID
		}
		if task.Kind != "" {
			remoteEnv["PEBBLE_TASK_KIND"] = task.Kind
		}
		if replyTo := strings.TrimSpace(task.ReplyToBotID); replyTo != "" {
			remoteEnv["PEBBLE_REPLY_TO_BOT_ID"] = replyTo
		}
		if scopedDeviceID != "" {
			remoteEnv["PEBBLE_DEVICE_ID"] = scopedDeviceID
		} else if task.DeviceID != "" {
			remoteEnv["PEBBLE_DEVICE_ID"] = task.DeviceID
		}
		if hasPlacement {
			applySplitPlacementEnv(remoteEnv, placementRec)
		}
		effectiveProjectID := firstNonEmptyTrimmed(task.ProjectID, req.ProjectID)
		if effectiveProjectID != "" {
			remoteEnv["PEBBLE_PROJECT_ID"] = effectiveProjectID
		}
		if task.RippleID != "" {
			if remoteEnv["PEBBLE_RIPPLE_ID"] = task.RippleID; task.Alias != "" {
				remoteEnv["PEBBLE_RIPPLE_ALIAS"] = task.Alias
			}
			if task.Role != "" {
				remoteEnv["PEBBLE_RIPPLE_ROLE"] = task.Role
			}
		}
		if h.memoryDisableClaudeAutoMemory() {
			if _, overridden := bot.Env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"]; !overridden {
				if _, reqOverridden := req.ExtraEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"]; !reqOverridden {
					remoteEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] = "1"
				}
			}
		}
		if scopedTok != "" {
			remoteEnv["PEBBLE_API_TOKEN"] = scopedTok
		}
		if role != "" {
			remoteEnv["PEBBLE_MCP_ROLE"] = role
		}
		delete(remoteEnv, "PEBBLE_COORDINATOR_CAN_APPROVE")
		remoteAtts := h.EnsureAttachmentBlobs(ctx, attachments)
		brainNodeID := strings.TrimSpace(task.DeviceID)
		if hasPlacement && !placementRec.Decision.BrainIsLocal && strings.TrimSpace(placementRec.Decision.BrainPeerID) != "" {
			brainNodeID = strings.TrimSpace(placementRec.Decision.BrainPeerID)
		}
		var remoteRes *harness.TurnResult
		var remoteMeta remoteTaskReceiptMeta
		var remoteErr error
		remoteFollowUp := isFollowUp
		fatalSessionRetried := false
		remoteTransientRetries := 0
		maxRemoteAttempts := maxTransientTurnRetries + 2
		for attempt := 0; attempt < maxRemoteAttempts; attempt++ {
			remoteSessionID, remoteHandoffKind, remotePrompt := h.prepareTaskHarnessTurn(ctx, task, bot, prompt, "", excludeEventSeqs)
			if activeRun := h.lookupTaskRun(task.ID); activeRun != nil {
				activeRun.mu.Lock()
				if activeRun.divergenceNotice != "" && !activeRun.divergenceInjected {
					activeRun.divergenceInjected = true
					remotePrompt = activeRun.divergenceNotice + "\n\n" + remotePrompt
				}
				activeRun.mu.Unlock()
			}
			task.RuntimeSessionID = remoteSessionID
			remoteRes, remoteMeta, remoteErr = h.executeRemoteBotTaskTurn(ctx, task, bot, permMode, hubURL, remoteEnv, remotePrompt, remoteAtts, req, remoteFollowUp, dispatchSeq, excludeEventSeqs)
			if remoteErr != nil && !fatalSessionRetried && h.store != nil && (remoteHandoffKind == handoffDelta || isMissingRuntimeSessionError(remoteErr)) && remoteSessionID != "" && isFatalSessionError(remoteErr) {
				b, hasB, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerTask, task.ID, bot.Harness)
				if pt, hp := resolveLastExecutedTarget(bot.Harness, bot.Harness, b.LastProvider, b.LastModel, b, hasB); !evaluateModelSwitch(bot.Harness, pt, hp, bot.Model, 0, nil, bot.Env).ModelChanged {
					log.Printf("[tasks] remote runtime session %s for task=%s bot=%s harness=%s could not be resumed (%v); retrying in a fresh session with handoff context", remoteSessionID, task.ID, bot.ID, bot.Harness, remoteErr)
					fatalSessionRetried = true
					_ = h.store.UpsertHarnessBinding(state.HarnessBinding{OwnerKind: state.HarnessBindingOwnerTask, OwnerID: task.ID, Harness: bot.Harness, RuntimeSessionID: "", LastSyncedSeq: 0, LastModel: bot.Model, UpdatedAt: h.now().UTC().Format(state.FixedWidthUTCFormat)})
					task.RuntimeSessionID = ""
					h.evictRemoteExecutorTask(brainNodeID, task.ID)
					remoteFollowUp = false
					continue
				}
			}
			toolCount := 0
			if remoteRes != nil {
				toolCount = len(remoteRes.Tools)
			}
			if remoteErr != nil && remoteTransientRetries < maxTransientTurnRetries && !h.isClosed() && shouldRetryTransientTurn(ctx, remoteErr, toolCount, int64(h.TaskOutboundSentCount(task.ID))) {
				delay, classified := h.retryBackoffDuration(remoteTransientRetries), harness.ClassifyError(remoteErr, "")
				log.Printf("[tasks] transient remote error on task=%s bot=%s device=%s (attempt %d/%d, kind=%s): %v; retrying in %s", task.ID, bot.ID, brainNodeID, remoteTransientRetries+1, maxTransientTurnRetries+1, classified.Kind, remoteErr, delay)
				remoteTransientRetries++
				h.RecordTaskAutoRetry(task.ID)
				if kind := ClassifyModelFailureKind(remoteErr, false); kind != "" {
					h.RecordModelHarnessFailure(bot.Harness, bot.Model, kind, bot.ID, task.ID)
				}
				if sleepErr := sleepWithContext(ctx, delay); sleepErr != nil {
					remoteErr = sleepErr
					break
				}
				continue
			}
			break
		}
		if remoteRes != nil {
			harness.EnsureUsageCost(firstNonEmptyTrimmed(remoteRes.Model, bot.Model), &remoteRes.Usage)
		}
		if !errors.Is(remoteErr, runnerd.ErrRunDetached) && !errors.Is(remoteErr, errTaskShutdownRecoverable) {
			h.recordTaskContextReceipt(task, bot, hop, effectiveProjectID, len(req.RelatedProjects), remoteMeta.sysPromptAppend, remoteMeta.subagentContractIncluded, remoteMeta.projectMemoryInjected, false, true, remoteRes)
		}
		return remoteRes, remoteErr
	}
	origWorkspace := bot.Workspace
	bot.Workspace = h.effectiveTaskExecDir(*task, origWorkspace)
	inBotWorkspace := origWorkspace != "" && evalCleanPath(bot.Workspace) == evalCleanPath(origWorkspace)
	skipWorkspaceWrites := isComputerUse || task.Isolation == state.TaskIsolationWorktree || task.Isolation == state.TaskIsolationTempDir || !inBotWorkspace
	turnAttachments, readOnlyPaths := h.MaterializeAttachmentsForTask(task.ID, attachments)
	if len(readOnlyPaths) == 0 && h.taskSupportsSteer(*task) {
		if scopeDir := h.ensureRunAttachmentsScopeDir("task-" + task.ID); scopeDir != "" {
			readOnlyPaths = []string{scopeDir}
		}
	}
	if !inBotWorkspace && len(turnAttachments) > 0 {
		for i := range turnAttachments {
			if turnAttachments[i].Path != "" {
				turnAttachments[i].WorkspacePath = ""
			}
		}
	}
	localExec, hasLocalExec := h.ExecPlane().Get("local")
	if !hasLocalExec {
		return nil, errors.New("local executor unavailable")
	}
	runner, err := h.registry.Get(bot.Harness)
	if err != nil {
		return nil, err
	}
	h.activeEphemeralMu.Lock()
	h.activeEphemeral[bot.Harness]++
	h.activeEphemeralMu.Unlock()
	defer func() {
		h.activeEphemeralMu.Lock()
		if h.activeEphemeral[bot.Harness] > 0 {
			h.activeEphemeral[bot.Harness]--
		}
		h.activeEphemeralMu.Unlock()
		h.flushPendingReload(bot.Harness)
	}()
	var sysPromptAppend string
	var reusedFrozenSysPrompt bool
	var subagentContractIncluded bool
	var projectMemoryInjected bool
	var turnDivergenceNotice string
	activeRunForTurn := h.lookupTaskRun(task.ID)
	if activeRunForTurn != nil {
		activeRunForTurn.mu.Lock()
		if notice := strings.TrimSpace(activeRunForTurn.divergenceNotice); notice != "" && !activeRunForTurn.divergenceInjected {
			activeRunForTurn.divergenceInjected = true
			turnDivergenceNotice = notice
		}
		activeRunForTurn.mu.Unlock()
	}
	if !isComputerUse {
		curRuntimeSessID := strings.TrimSpace(task.RuntimeSessionID)
		reusedFrozen := false
		if task.ID != "" {
			h.tasksMu.Lock()
			if st := h.getTaskStateLocked(task.ID); st != nil && st.frozenSysPrompt != nil {
				frozen := st.frozenSysPrompt
				if frozen.harness == bot.Harness && curRuntimeSessID != "" && (frozen.runtimeSessionID == "" || frozen.runtimeSessionID == curRuntimeSessID) {
					if frozen.runtimeSessionID == "" {
						frozen.runtimeSessionID = curRuntimeSessID
					}
					sysPromptAppend = frozen.sysPromptAppend
					subagentContractIncluded = frozen.subagentContractIncluded
					reusedFrozen = true
					reusedFrozenSysPrompt = true
				}
			}
			h.tasksMu.Unlock()
		}
		if !reusedFrozen {
			var appendParts []string
			if plat := strings.TrimSpace(subtaskPlatformInstructions(*task)); plat != "" {
				appendParts = append(appendParts, plat)
			}
			if hasPlacement && placementRec.Decision.IsSplit() {
				if splitInstr := strings.TrimSpace(buildSplitPlacementInstructions(placementRec)); splitInstr != "" {
					appendParts = append(appendParts, splitInstr)
				}
			}
			if h.shouldInjectSharedUserMDInPrompt(bot.Harness, bot.Workspace, inBotWorkspace, skipWorkspaceWrites) {
				if userBlock := formatSharedUserRulesBlock(h.SharedUserMD()); userBlock != "" {
					appendParts = append(appendParts, userBlock)
				}
			}
			if !inBotWorkspace {
				if contract := extractSubagentContractSection(origWorkspace, maxSubagentContractRunes); contract != "" {
					appendParts = append(appendParts, contract)
					subagentContractIncluded = true
				}
				if task.Isolation != state.TaskIsolationTempDir && strings.TrimSpace(bot.Workspace) != "" {
					pctxCtx, pctxCancel := context.WithTimeout(ctx, 3*time.Second)
					pctx, pErr := project.CollectProjectContext(pctxCtx, bot.Workspace, project.ContextOptions{})
					pctxCancel()
					if pErr != nil {
						log.Printf("[project_ctx] collect failed task=%s bot=%s workspace=%q err=%v", task.ID, bot.ID, bot.Workspace, pErr)
					} else if pctx != nil {
						if supp := strings.TrimSpace(pctx.FormatForTurn("supplemental", bot.Harness)); supp != "" {
							appendParts = append(appendParts, supp)
						}
					}
				}
				if len(req.RelatedProjects) > 0 {
					if relBlock := h.buildRelatedProjectsRulesBlock(ctx, bot, firstNonEmptyTrimmed(task.ProjectID, req.ProjectID), req.RelatedProjects); relBlock != "" {
						appendParts = append(appendParts, relBlock)
					}
				}
			}
			sysPromptAppend = strings.Join(appendParts, "\n\n")
			if task.ID != "" {
				h.tasksMu.Lock()
				h.setTaskFrozenSysPromptLocked(task.ID, frozenTaskSysPrompt{
					harness:                  bot.Harness,
					runtimeSessionID:         curRuntimeSessID,
					sysPromptAppend:          sysPromptAppend,
					subagentContractIncluded: subagentContractIncluded,
				})
				h.tasksMu.Unlock()
			}
		}
	}
	skipBotProfile, extraEnv := isComputerUse && strings.TrimSpace(req.ExtraEnv["AGENT_BROWSER_SESSION"]) != "", make(map[string]string, len(req.ExtraEnv)+22)
	for k, v := range h.botBrowserEnv(bot) {
		if skipBotProfile && k == "AGENT_BROWSER_PROFILE" {
			continue
		}
		if k != "" && v != "" {
			extraEnv[k] = v
		}
	}
	for k, v := range req.ExtraEnv {
		if k != "" && v != "" {
			extraEnv[k] = v
		}
	}
	vaultEnv, missingRefs, vaultErr := h.ResolveExecutionVaultEnvForTarget(bot, req.EnvRefs, task.ID, h.HostID())
	if vaultErr != nil {
		details := map[string]any{}
		if len(missingRefs) > 0 {
			details["refs"] = missingRefs
		}
		h.emitTaskNotice(task.ID, task.BotID, protocol.NoticeVaultUnavailable, "Vault is unavailable; configured environment variable references could not be injected.", details)
	} else if len(missingRefs) > 0 {
		h.emitTaskNotice(task.ID, task.BotID, protocol.NoticeVaultEnvRefMissing, fmt.Sprintf("Some Vault environment variable references are missing or unauthorized: %s", strings.Join(missingRefs, ", ")), map[string]any{"refs": missingRefs})
	}
	var vaultSecrets []string
	for k, v := range vaultEnv {
		if config.IsBlockedVaultEnvKey(k) {
			continue
		}
		if _, hasLocalOverride := bot.Env[k]; hasLocalOverride {
			continue
		}
		if _, alreadySet := extraEnv[k]; alreadySet {
			continue
		}
		extraEnv[k] = v
		if v != "" {
			vaultSecrets = append(vaultSecrets, v)
		}
	}
	localSetupCmd := firstNonEmptyTrimmed(req.RuntimeSetupCommand, bot.SetupCommand)
	if task.Kind != state.TaskKindRoutine && localSetupCmd != "" {
		if _, bErr := h.EnsureBotRuntimeReady(ctx, bot.ID, req.RuntimeSetupCommand, req.EnvRefs, false); bErr != nil {
			log.Printf("[pebble] runtime bootstrap warning for task %s (bot %s): %v", task.ID, bot.ID, bErr)
		}
	}
	if (task.Kind == state.TaskKindWorker || task.Kind == state.TaskKindRoutine) && task.ID != "" {
		if strings.TrimSpace(bot.Env["AGENT_BROWSER_SESSION"]) == "" && strings.TrimSpace(req.ExtraEnv["AGENT_BROWSER_SESSION"]) == "" {
			taskBrowserSess := "task-" + sanitizeTaskPathSegment(task.ID)
			extraEnv["AGENT_BROWSER_SESSION"] = taskBrowserSess
			h.trackBrowserSession(taskBrowserSess)
			if activeRun := h.lookupTaskRun(task.ID); activeRun != nil {
				activeRun.setEphemeralBrowserSession(taskBrowserSess)
			}
		}
	}
	effectiveProjectID := firstNonEmptyTrimmed(task.ProjectID, req.ProjectID)
	extraEnv["PEBBLE_URL"], extraEnv["PEBBLE_BOT_ID"], extraEnv["PEBBLE_HOP"], extraEnv["PEBBLE_TASK_ID"], extraEnv["PEBBLE_TASK_KIND"], extraEnv["PEBBLE_DEVICE_ID"] = hubURL, bot.ID, strconv.Itoa(hop), task.ID, task.Kind, scopedDeviceID
	sharedDir := ""
	if h.cfg != nil {
		sharedDir = h.cfg.SharedDir
	}
	config.ApplyWorkspacePathEnv(extraEnv, bot.Workspace, sharedDir)
	if replyTo := strings.TrimSpace(task.ReplyToBotID); replyTo != "" {
		extraEnv["PEBBLE_REPLY_TO_BOT_ID"] = replyTo
	}
	if hasPlacement {
		applySplitPlacementEnv(extraEnv, placementRec)
	}
	if effectiveProjectID != "" {
		extraEnv["PEBBLE_PROJECT_ID"] = effectiveProjectID
	}
	if task.RippleID != "" {
		if extraEnv["PEBBLE_RIPPLE_ID"] = task.RippleID; task.Alias != "" {
			extraEnv["PEBBLE_RIPPLE_ALIAS"] = task.Alias
		}
		if task.Role != "" {
			extraEnv["PEBBLE_RIPPLE_ROLE"] = task.Role
		}
	}
	if h.memoryDisableClaudeAutoMemory() {
		if _, overridden := bot.Env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"]; !overridden {
			if _, reqOverridden := req.ExtraEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"]; !reqOverridden {
				extraEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] = "1"
			}
		}
	}
	if cfgPath != "" && !isComputerUse {
		extraEnv["PEBBLE_CONFIG"] = cfgPath
	} else {
		delete(extraEnv, "PEBBLE_CONFIG")
	}
	var mcpEnv map[string]string
	if scopedTok != "" {
		extraEnv["PEBBLE_API_TOKEN"], mcpEnv = scopedTok, map[string]string{"PEBBLE_API_TOKEN": scopedTok}
	}
	if role != "" {
		if extraEnv["PEBBLE_MCP_ROLE"] = role; mcpEnv == nil {
			mcpEnv = make(map[string]string, 1)
		}
		mcpEnv["PEBBLE_MCP_ROLE"] = role
	}
	if mcpEnv == nil {
		mcpEnv = make(map[string]string, 4)
	}
	mcpEnv["PEBBLE_TASK_ID"], mcpEnv["PEBBLE_TASK_KIND"] = task.ID, task.Kind
	if replyTo := strings.TrimSpace(task.ReplyToBotID); replyTo != "" {
		mcpEnv["PEBBLE_REPLY_TO_BOT_ID"] = replyTo
	}
	if scopedDeviceID != "" {
		mcpEnv["PEBBLE_DEVICE_ID"] = scopedDeviceID
	} else {
		mcpEnv["PEBBLE_DEVICE_ID"] = task.DeviceID
	}
	if effectiveProjectID != "" {
		mcpEnv["PEBBLE_PROJECT_ID"] = effectiveProjectID
	}
	if task.RippleID != "" {
		if mcpEnv["PEBBLE_RIPPLE_ID"] = task.RippleID; task.Alias != "" {
			mcpEnv["PEBBLE_RIPPLE_ALIAS"] = task.Alias
		}
		if task.Role != "" {
			mcpEnv["PEBBLE_RIPPLE_ROLE"] = task.Role
		}
	}
	if !strings.EqualFold(role, "computer_use") {
		gAllow, gDeny := h.globalMCPPolicy()
		mcpEnv = applyExternalMCPEnv(mcpEnv, mergeMCPPolicyLists(gAllow, bot.MCPAllow), mergeMCPPolicyLists(gDeny, bot.MCPDeny))
	}
	delete(extraEnv, "PEBBLE_COORDINATOR_CAN_APPROVE")
	ephemeral := !taskSupportsPersistentSession(task.Kind)
	var onQuestion func(context.Context, harness.QuestionRequest) (harness.QuestionResponse, error)
	var onPermission func(context.Context, harness.PermissionRequest) (harness.PermissionResponse, error)
	turnCtx, pauseGroup, turnCancel := prepareTaskTurnTimeout(ctx, req.TimeoutSec, permMode, task.Kind)
	defer turnCancel()
	if run := h.lookupTaskRun(task.ID); run != nil {
		run.setActivePauseGroup(pauseGroup)
		defer run.setActivePauseGroup(nil)
	}
	onQuestion = func(qCtx context.Context, qReq harness.QuestionRequest) (harness.QuestionResponse, error) {
		defer harness.PauseTurnTimeout(turnCtx)()
		return h.AskQuestionForTask(qCtx, bot, task.ID, task.DeviceID, qReq)
	}
	onPermission = func(pCtx context.Context, pReq harness.PermissionRequest) (harness.PermissionResponse, error) {
		defer harness.PauseTurnTimeout(turnCtx)()
		return h.RequestApprovalForTask(pCtx, bot, task.ID, task.DeviceID, permMode, pReq)
	}
	var res *harness.TurnResult
	var fatalSessionRetried, workerGuardrailChecked bool
	skillDedup := config.NewSessionSkillDedup()
	var transientRetries int
	var lastAttemptStart time.Time
	var lastTtftMs int64 = -1
	var lastUsedRunnerd bool
	var lastToolCalls int
	maxTotalAttempts := maxTransientTurnRetries + 2
	for attempt := 0; attempt < maxTotalAttempts; attempt++ {
		promptForTurn := prompt
		zzSet(strings.TrimSpace(req.OverridePrompt) != "", &promptForTurn, req.OverridePrompt)
		if strings.TrimSpace(promptForTurn) == "" && len(attachments) > 0 {
			promptForTurn = harness.DefaultAttachmentOnlyPrompt
		}
		sessionID, handoffKind, effectivePrompt := h.prepareTaskHarnessTurn(turnCtx, task, bot, promptForTurn, bot.Workspace, excludeEventSeqs)
		zzSet(ephemeral, &sessionID, "")
		if config.SkillInjectEnabled() && sessionID == "" && !isComputerUse {
			if matched := config.MatchSkillsForTurn1(promptForTurn, task.Role, nil); len(matched) > 0 {
				if _, pointerBlock := skillDedup.Filter(matched, config.SkillInjectMaxTokens); pointerBlock != "" {
					effectivePrompt = pointerBlock + "\n\n" + effectivePrompt
				}
			}
		}
		if !ephemeral && !isComputerUse && !workerGuardrailChecked && sessionID != "" && handoffKind != handoffSeed {
			workerGuardrailChecked = true
			h.lanesMu.RLock()
			sc := bot.EffectiveSessionContext(h.cfg)
			h.lanesMu.RUnlock()
			wCtx, wWin := task.LastContextTokens, task.LastContextWindowTokens
			if h.store != nil && (wCtx == 0 || wWin == 0) {
				if b, ok, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerTask, task.ID, bot.Harness); ok {
					zzSet(wCtx == 0, &wCtx, b.LastContextTokens)
					zzSet(wWin == 0, &wWin, b.LastContextWindowTokens)
				}
			}
			if exceedsResumeContextSafetyForModel(sc, bot.Model, wCtx, wWin) {
				compacted := false
				if harness.SupportsCompact(runner) {
					if compactRes, cErr := runner.RunTurn(turnCtx, harness.RunOptions{Bot: bot, Prompt: "/compact", SessionID: sessionID, Ephemeral: false, NoPool: true, SkipWorkspaceWrites: skipWorkspaceWrites, WorkspaceSandbox: bot.WorkspaceSandbox, PermissionMode: permMode, ConfigWorkspace: origWorkspace, SystemPromptAppend: sysPromptAppend, MCPCommand: mcpCmd, MCPEnv: mcpEnv, ExtraEnv: extraEnv}); cErr == nil {
						compacted = true
						afterCtx := 0
						if compactRes != nil && compactRes.Usage.ContextUsedTokens > 0 {
							afterCtx = compactRes.Usage.ContextUsedTokens
						}
						if task.LastContextTokens = afterCtx; compactRes != nil && compactRes.SessionID != "" {
							sessionID, task.RuntimeSessionID = compactRes.SessionID, compactRes.SessionID
						}
						if h.store != nil {
							if b, ok, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerTask, task.ID, bot.Harness); ok {
								b.RuntimeSessionID, b.LastContextTokens = sessionID, afterCtx
								b.UpdatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
								_ = h.store.UpsertHarnessBinding(b)
							}
						}
					}
				}
				if !compacted {
					task.RuntimeSessionID, task.LastContextTokens = "", 0
					if h.store != nil {
						if b, ok, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerTask, task.ID, bot.Harness); ok {
							b.RuntimeSessionID, b.LastSyncedSeq, b.LastContextTokens = "", 0, 0
							b.UpdatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
							_ = h.store.UpsertHarnessBinding(b)
						}
					}
					sessionID, handoffKind, effectivePrompt = h.prepareTaskHarnessTurn(turnCtx, task, bot, promptForTurn, bot.Workspace, excludeEventSeqs)
				}
			}
		}
		if turnDivergenceNotice != "" {
			effectivePrompt = turnDivergenceNotice + "\n\n" + effectivePrompt
		}
		if !isComputerUse && task.Kind == state.TaskKindWorker && effectiveProjectID != "" && ((sessionID == "" && !isFollowUp) || handoffKind == handoffSeed) {
			if projMemSnap := h.buildProjectMemorySnapshot(turnCtx, bot, effectiveProjectID, 0); projMemSnap != "" {
				effectivePrompt = projMemSnap + "\n\n" + effectivePrompt
				projectMemoryInjected = true
			}
		}
		streamer := h.newTaskLiveStreamer(task, "")
		var taskSteerCh <-chan harness.SteerRequest
		activeRun := h.lookupTaskRun(task.ID)
		if activeRun != nil {
			steerAllowed := (task.Kind == state.TaskKindWorker || task.Kind == state.TaskKindDesktop) && !isSlashPrompt(prompt) && harness.SupportsSteer(runner)
			activeRun.clearPendingReads()
			for seq := range excludeEventSeqs {
				activeRun.addPendingInitialEvent(seq)
			}
			taskSteerCh = activeRun.steer.begin(steerAllowed, sessionID, 0)
			defer activeRun.steer.end()
		}
		attachMode, trackInFlight, runID := strings.TrimSpace(req.AttachRunID) != "", h.store != nil && !req.ManagedDelivery && (task.Kind == state.TaskKindWorker || task.Kind == state.TaskKindDesktop), ""
		var progressTracker *inFlightProgressTracker
		if attachMode {
			runID = strings.TrimSpace(req.AttachRunID)
		} else if strings.TrimSpace(req.InFlightRunID) != "" {
			runID = strings.TrimSpace(req.InFlightRunID)
		} else {
			runID = makeTaskTurnRunID(task.ID, dispatchSeq)
		}
		if trackInFlight {
			inFlightTokHash := HashScopedTokenHex(scopedTok)
			if attachMode && strings.TrimSpace(req.RestoredScopedTokenHash) != "" {
				inFlightTokHash = strings.TrimSpace(req.RestoredScopedTokenHash)
			}
			_ = h.store.UpsertInFlightRun(serializeTaskInFlightRun(runID, *task, bot, sessionID, dispatchSeq, prompt, attachments, req, hop, isFollowUp, h.RunnerClient() != nil, req.RecoveryCount, inFlightTokHash, scopedDeviceID))
			progressTracker = newInFlightProgressTracker(h.store, runID)
		}
		var usedRunnerd bool
		attemptStart := h.now()
		lastAttemptStart = attemptStart
		var firstTokenOnce sync.Once
		var ttftMs atomic.Int64
		ttftMs.Store(-1)
		markFirstToken := func() {
			firstTokenOnce.Do(func() {
				ms := h.now().Sub(attemptStart).Milliseconds()
				if ms < 0 {
					ms = 0
				}
				ttftMs.Store(ms)
			})
		}
		var attemptToolCalls atomic.Int64
		h.lanesMu.RLock()
		taskSC := bot.EffectiveSessionContext(h.cfg)
		h.lanesMu.RUnlock()
		taskPrevWin := task.LastContextWindowTokens
		if taskPrevWin <= 0 && h.store != nil {
			if b, ok, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerTask, task.ID, bot.Harness); ok {
				taskPrevWin = b.LastContextWindowTokens
			}
		}
		taskModel := strings.TrimSpace(bot.Model)
		if m := strings.TrimSpace(task.Model); m != "" && (task.Harness == "" || task.Harness == bot.Harness) {
			taskModel = m
		}
		taskCtxWindow := effectiveContextWindowTokensForModel(taskSC, taskModel, taskPrevWin)
		taskAutoCompactPct := taskSC.EffectiveAutoCompactThresholdPct()
		onTaskUsage := func(usedTokens, windowTokens int) {
			harness.TouchTurnTimeout(turnCtx)
			h.emitTaskLiveUsage(task.ID, usedTokens, windowTokens)
		}
		onTaskToolState := func(openCount int, activeTool string) {
			harness.TouchTurnTimeout(turnCtx)
			h.recordTaskToolState(task.ID, openCount, normalizeHubToolName(activeTool))
		}
		if (h.RunnerClient() != nil && trackInFlight) || attachMode {
			taskTimeoutSec := 0
			zzSet(req.TimeoutSec > 0 && (permMode == config.PermissionModeAuto || task.Kind == state.TaskKindRoutine), &taskTimeoutSec, req.TimeoutSec)
			if activeRun != nil {
				activeRun.setActiveRunnerRunID(runID)
			}
			res, usedRunnerd, err = h.executeViaRunnerOrLocal(
				turnCtx,
				runID,
				state.InFlightOwnerTask,
				task.ID,
				attachMode,
				trackInFlight,
				bot.Harness,
				runner,
				harness.RunOptions{
					Bot: bot, Prompt: effectivePrompt, Attachments: turnAttachments, SessionID: sessionID, Ephemeral: ephemeral, NoPool: true, SkipWorkspaceWrites: skipWorkspaceWrites, WorkspaceSandbox: bot.WorkspaceSandbox, InheritHostConfig: !h.StrictHarnessIsolation(), ReadOnlyPaths: readOnlyPaths, PermissionMode: permMode, ConfigWorkspace: origWorkspace, SystemPromptAppend: sysPromptAppend, MCPCommand: mcpCmd, MCPEnv: mcpEnv, ExtraEnv: extraEnv, RedactSecrets: vaultSecrets, ContextWindowTokens: taskCtxWindow, AutoCompactThresholdPct: taskAutoCompactPct, SteerCh: taskSteerCh,
					OnText: func(chunk string) {
						harness.TouchTurnTimeout(turnCtx)
						if chunk != "" {
							markFirstToken()
							h.markTaskInitialRead(task, activeRun)
							streamer.AppendText(chunk)
						}
						if req.OnText != nil {
							req.OnText(chunk)
						}
					},
					OnThought: func(chunk string) {
						if chunk != "" {
							harness.TouchTurnTimeout(turnCtx)
							h.recordTaskProgress(task.ID, "")
						}
					},
					OnPlan: func(plan harness.PlanProgress) {
						harness.TouchTurnTimeout(turnCtx)
						h.recordTaskProgress(task.ID, plan.Current)
					},
					OnUsage: onTaskUsage,
					OnSteerConsumed: func() {
						h.markTaskSteeredRead(task, activeRun)
					},
					OnQuestion: onQuestion, OnPermission: onPermission,
					OnToolUse: func(toolName string) {
						toolName = normalizeHubToolName(toolName)
						if toolName == "" {
							return
						}
						harness.TouchTurnTimeout(turnCtx)
						markFirstToken()
						attemptToolCalls.Add(1)
						h.markTaskInitialRead(task, activeRun)
						streamer.RecordTool(toolName)
						if req.OnToolUse != nil {
							req.OnToolUse(toolName)
						}
					},
					OnToolState: onTaskToolState,
				},
				taskTimeoutSec,
				progressTracker,
			)
			if activeRun != nil {
				activeRun.setActiveRunnerRunID("")
			}
		} else {
			res, err = localExec.RunTurn(turnCtx, execplane.TurnRequest{
				TaskID: task.ID, DispatchSeq: dispatchSeq, Bot: bot, Prompt: effectivePrompt, Attachments: turnAttachments, SessionID: sessionID, Ephemeral: ephemeral, NoPool: true, SkipWorkspaceWrites: skipWorkspaceWrites, WorkspaceSandbox: bot.WorkspaceSandbox, ReadOnlyPaths: readOnlyPaths, PermissionMode: permMode, ConfigWorkspace: origWorkspace, SystemPromptAppend: sysPromptAppend, MCPCommand: mcpCmd, MCPEnv: mcpEnv, ExtraEnv: extraEnv, RedactSecrets: vaultSecrets, ContextWindowTokens: taskCtxWindow, AutoCompactThresholdPct: taskAutoCompactPct, SteerCh: taskSteerCh,
				OnText: func(chunk string) {
					harness.TouchTurnTimeout(turnCtx)
					if progressTracker != nil {
						progressTracker.onText(chunk)
					}
					if chunk != "" {
						markFirstToken()
						h.markTaskInitialRead(task, activeRun)
						streamer.AppendText(chunk)
					}
					if req.OnText != nil {
						req.OnText(chunk)
					}
				},
				OnThought: func(chunk string) {
					if chunk != "" {
						harness.TouchTurnTimeout(turnCtx)
						h.recordTaskProgress(task.ID, "")
					}
				},
				OnPlan: func(plan harness.PlanProgress) {
					harness.TouchTurnTimeout(turnCtx)
					h.recordTaskProgress(task.ID, plan.Current)
				},
				OnUsage: onTaskUsage,
				OnSteerConsumed: func() {
					h.markTaskSteeredRead(task, activeRun)
				},
				OnQuestion: onQuestion, OnPermission: onPermission,
				OnToolUse: func(toolName string) {
					toolName = normalizeHubToolName(toolName)
					if toolName == "" {
						return
					}
					harness.TouchTurnTimeout(turnCtx)
					if progressTracker != nil {
						progressTracker.onTool(toolName)
					}
					markFirstToken()
					attemptToolCalls.Add(1)
					h.markTaskInitialRead(task, activeRun)
					streamer.RecordTool(toolName)
					if req.OnToolUse != nil {
						req.OnToolUse(toolName)
					}
				},
				OnToolState: onTaskToolState,
			})
		}
		lastTtftMs = ttftMs.Load()
		lastUsedRunnerd = usedRunnerd
		lastToolCalls = int(attemptToolCalls.Load())
		if activeRun != nil {
			activeRun.steer.end()
			if err == nil {
				h.markTaskAllPendingRead(task, activeRun)
			} else {
				activeRun.clearPendingReads()
			}
		}
		tools := streamer.Close()
		if res != nil && len(res.Tools) == 0 && len(tools) > 0 {
			res.Tools = tools
		}
		if errors.Is(err, runnerd.ErrRunDetached) {
			progressTracker.flush(sessionID)
			return nil, runnerd.ErrRunDetached
		}
		if attachMode && errors.Is(err, runnerd.ErrRunNotFound) {
			if req.AttachRunID = ""; trackInFlight && h.shouldAutoRecoverShutdown(false, false, req.RecoveryCount) {
				if cnt, incErr := h.store.IncrementInFlightRunRecovery(runID); incErr == nil {
					req.RecoveryCount = cnt
				} else {
					req.RecoveryCount++
				}
				crashCnt := h.RecordTaskCrashRecovery(task.ID, req.RecoveryCount)
				h.RecordModelHarnessFailure(bot.Harness, bot.Model, ModelFailureKindCrash, bot.ID, task.ID)
				req.OverridePrompt = buildCrashRecoveryPromptWithCount(prompt, tools, "", crashCnt)
				req.InFlightRunID = runID
				continue
			}
		}
		if err != nil && trackInFlight && h.isClosed() && errors.Is(turnCtx.Err(), context.Canceled) {
			activeRun := h.lookupTaskRun(task.ID)
			if explicitCancel := activeRun != nil && activeRun.isCancelled(); !explicitCancel && h.shouldAutoRecoverShutdown(false, false, req.RecoveryCount) {
				rtID := sessionID
				if res != nil && strings.TrimSpace(res.SessionID) != "" {
					rtID = strings.TrimSpace(res.SessionID)
				}
				progressTracker.flush(rtID)
				return nil, errTaskShutdownRecoverable
			}
		}
		if trackInFlight || usedRunnerd {
			h.clearInFlightRun(runID, usedRunnerd)
		}
		req.AttachRunID, req.InFlightRunID = "", ""
		if err != nil && !fatalSessionRetried && !ephemeral && h.store != nil && (handoffKind == handoffDelta || isMissingRuntimeSessionError(err)) && sessionID != "" && isFatalSessionError(err) {
			b, hasB, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerTask, task.ID, bot.Harness)
			if pt, hp := resolveLastExecutedTarget(bot.Harness, bot.Harness, b.LastProvider, b.LastModel, b, hasB); !evaluateModelSwitch(bot.Harness, pt, hp, bot.Model, 0, nil, bot.Env).ModelChanged {
				log.Printf("[tasks] runtime session %s for task=%s bot=%s harness=%s could not be resumed (%v); retrying in a fresh session with handoff context", sessionID, task.ID, bot.ID, bot.Harness, err)
				fatalSessionRetried = true
				_ = h.store.UpsertHarnessBinding(state.HarnessBinding{OwnerKind: state.HarnessBindingOwnerTask, OwnerID: task.ID, Harness: bot.Harness, RuntimeSessionID: "", LastSyncedSeq: 0, LastModel: bot.Model, UpdatedAt: h.now().UTC().Format(state.FixedWidthUTCFormat)})
				task.RuntimeSessionID = ""
				continue
			}
		}
		toolCount := len(tools)
		if res != nil && len(res.Tools) > toolCount {
			toolCount = len(res.Tools)
		}
		if err != nil && transientRetries < maxTransientTurnRetries && !h.isClosed() && shouldRetryTransientTurn(turnCtx, err, toolCount, int64(h.TaskOutboundSentCount(task.ID))) {
			delay, classified := h.retryBackoffDuration(transientRetries), harness.ClassifyError(err, "")
			log.Printf("[tasks] transient error on task=%s bot=%s (attempt %d/%d, kind=%s): %v; retrying in %s", task.ID, bot.ID, transientRetries+1, maxTransientTurnRetries+1, classified.Kind, err, delay)
			transientRetries++
			h.RecordTaskAutoRetry(task.ID)
			if kind := ClassifyModelFailureKind(err, false); kind != "" {
				h.RecordModelHarnessFailure(bot.Harness, bot.Model, kind, bot.ID, task.ID)
			}
			if sleepErr := sleepWithContext(turnCtx, delay); sleepErr != nil {
				err = sleepErr
				break
			}
			continue
		}
		break
	}
	if res != nil {
		harness.EnsureUsageCost(firstNonEmptyTrimmed(res.Model, bot.Model), &res.Usage)
	}
	h.emitTaskTurnPerf(task, bot, res, err, turnCtx, lastAttemptStart, lastTtftMs, lastUsedRunnerd, lastToolCalls)
	if !errors.Is(err, runnerd.ErrRunDetached) && !errors.Is(err, errTaskShutdownRecoverable) {
		h.recordTaskContextReceipt(task, bot, hop, effectiveProjectID, len(req.RelatedProjects), sysPromptAppend, subagentContractIncluded, projectMemoryInjected, reusedFrozenSysPrompt, false, res)
	}
	ckptTimeout := 10 * time.Second
	zzSet(h.isClosed(), &ckptTimeout, 2*time.Second)
	ckptCtx, ckptCancel := detachedGitContext(ctx, ckptTimeout)
	_ = h.captureTaskCheckpoint(ckptCtx, task)
	ckptCancel()
	return res, err
}

func (h *Hub) recordTaskContextReceipt(
	task *state.BotTask,
	bot config.BotConfig,
	hop int,
	effectiveProjectID string,
	relatedProjectsCount int,
	sysPromptAppend string,
	subagentContractIncluded bool,
	projectMemoryInjected bool,
	reusedFrozenSysPrompt bool,
	remoteBrain bool,
	res *harness.TurnResult,
) {
	if h == nil || h.store == nil || task == nil || strings.TrimSpace(task.ID) == "" || strings.TrimSpace(bot.ID) == "" {
		return
	}
	prefixHash := computeContextPrefixHash(bot.Harness, effectiveProjectID, sysPromptAppend)
	var inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens, contextTokens int
	if res != nil {
		inputTokens = res.Usage.InputTokens
		outputTokens = res.Usage.OutputTokens
		cacheReadTokens = res.Usage.CacheReadTokens
		cacheWriteTokens = res.Usage.CacheWriteTokens
		contextTokens = res.Usage.ContextUsedTokens
	}
	warmHit := -1
	if inputTokens != 0 || cacheReadTokens != 0 {
		if cacheReadTokens > 0 {
			warmHit = 1
		} else {
			warmHit = 0
		}
	}
	receiptMeta := taskContextReceiptMeta{
		TaskKind:                 task.Kind,
		ProjectID:                effectiveProjectID,
		RelatedProjectsCount:     relatedProjectsCount,
		SubagentContractIncluded: subagentContractIncluded,
		ProjectMemoryInjected:    projectMemoryInjected,
		ReusedFrozenSysPrompt:    reusedFrozenSysPrompt,
		SysAppendBytes:           len(sysPromptAppend),
		PrivateSession:           bot.PrivateSessions,
		RemoteBrain:              remoteBrain,
		InputTokens:              inputTokens,
		OutputTokens:             outputTokens,
		CacheReadTokens:          cacheReadTokens,
		CacheWriteTokens:         cacheWriteTokens,
		ContextTokens:            contextTokens,
	}
	receiptJSON, _ := json.Marshal(receiptMeta)
	_ = h.store.InsertContextReceipt(state.ContextReceipt{
		OwnerKind:    "task",
		OwnerID:      task.ID,
		BotID:        bot.ID,
		SessionID:    task.RuntimeSessionID,
		Turn:         hop,
		Harness:      bot.Harness,
		PrefixHash:   prefixHash,
		WarmCacheHit: warmHit,
		ReceiptJSON:  string(receiptJSON),
		CreatedAt:    h.now().UTC().Format(state.FixedWidthUTCFormat),
	})
}

func (h *Hub) emitTaskTurnPerf(task *state.BotTask, bot config.BotConfig, res *harness.TurnResult, err error, turnCtx context.Context, attemptStart time.Time, ttftMs int64, usedRunnerd bool, toolCalls int) {
	if h == nil || task == nil {
		return
	}
	var durMs int64
	if !attemptStart.IsZero() {
		durMs = h.now().Sub(attemptStart).Milliseconds()
		if durMs < 0 {
			durMs = 0
		}
	}
	status := "ok"
	if err != nil {
		if errors.Is(err, context.Canceled) || (turnCtx != nil && errors.Is(turnCtx.Err(), context.Canceled)) {
			status = "cancelled"
		} else {
			status = "error"
		}
	}
	var pauseWaitMs int64
	if res != nil && res.Timing != nil && res.Timing.PauseWaitMs > 0 {
		pauseWaitMs = res.Timing.PauseWaitMs
	}
	activeDurMs := durMs - pauseWaitMs
	if activeDurMs < 0 {
		activeDurMs = 0
	}
	lvl := "info"
	if status != "ok" || ttftMs >= 5000 || activeDurMs >= 60000 {
		lvl = "warn"
	}
	modelName := strings.TrimSpace(bot.Model)
	if res != nil && strings.TrimSpace(res.Model) != "" {
		modelName = strings.TrimSpace(res.Model)
	}
	steps := 0
	if res != nil {
		steps = res.Usage.Steps
		if res.Timing != nil && res.Timing.ToolCalls > toolCalls {
			toolCalls = res.Timing.ToolCalls
		}
	}
	fields := map[string]string{
		"taskId":      task.ID,
		"botId":       bot.ID,
		"harness":     bot.Harness,
		"status":      status,
		"durationMs":  strconv.FormatInt(durMs, 10),
		"usedRunnerd": strconv.FormatBool(usedRunnerd),
		"steps":       strconv.Itoa(steps),
		"toolCalls":   strconv.Itoa(toolCalls),
	}
	if modelName != "" {
		fields["model"] = modelName
	}
	if ttftMs >= 0 {
		fields["ttftMs"] = strconv.FormatInt(ttftMs, 10)
	}
	if res != nil {
		firstTotal, firstCacheRead, firstCacheWrite, firstExact := res.Usage.FirstStepTelemetry()
		if firstExact && firstTotal > 0 && (firstCacheRead > 0 || firstCacheWrite > 0 || harnessSupportsCacheTelemetry(bot.Harness)) {
			rate := float64(firstCacheRead) / float64(firstTotal)
			if rate < 0 {
				rate = 0
			} else if rate > 1 {
				rate = 1
			}
			rounded := math.Round(rate*10000) / 10000
			fields["cacheHitRate"] = strconv.FormatFloat(rounded, 'f', 4, 64)
		}
		if cold := state.NormalizeColdReason(res.PoolColdReason); cold != state.ColdReasonNone {
			fields["coldReason"] = string(cold)
		}
		if res.Timing != nil {
			fields["poolReused"] = strconv.FormatBool(res.Timing.PoolReused)
			fields["acquireSpawnMs"] = strconv.FormatInt(res.Timing.AcquireSpawnMs, 10)
		}
	}
	h.LogDiag(lvl, "perf", fmt.Sprintf("task_turn_perf %s (%dms)", status, durMs), fields)
}

const maxWakeOutputRunes = 2000

func boundWakeOutput(text, taskID string) string {
	trimmed := strings.TrimSpace(text)
	total := utf8.RuneCountInString(trimmed)
	if total <= maxWakeOutputRunes {
		return trimmed
	}
	if tid := strings.TrimSpace(taskID); tid != "" {
		return fmt.Sprintf("%s\n[Output truncated to %d of %d chars; use `pebble task read %s` (`task_read`) or `recall_session` to inspect full output.]", truncateRunes(trimmed, maxWakeOutputRunes), maxWakeOutputRunes, total, tid)
	}
	return fmt.Sprintf("%s\n[Output truncated to %d of %d chars; use `recall_session` to inspect full output.]", truncateRunes(trimmed, maxWakeOutputRunes), maxWakeOutputRunes, total)
}
func (h *Hub) deliverTaskBotReply(task state.BotTask, hop int) {
	if h == nil {
		return
	}
	replyBotID := strings.TrimSpace(task.ReplyToBotID)
	if replyBotID == "" {
		return
	}
	if _, ok := h.GetBot(replyBotID); !ok {
		return
	}
	rawOutput := strings.TrimSpace(task.Output)
	if task.Status == state.TaskStatusCompleted && isNoReplyMarker(rawOutput) {
		if h.store != nil {
			_, _ = h.store.ClaimTaskReplyDelivery(task.ID)
		}
		return
	}
	replyText := rawOutput
	zzSet(replyText == "" && strings.TrimSpace(task.Error) != "", &replyText, "Error: "+strings.TrimSpace(task.Error))
	zzSet(replyText == "" && task.Status == state.TaskStatusFailed, &replyText, "Task failed")
	zzSet(replyText == "" && task.Status == state.TaskStatusCancelled, &replyText, "Task cancelled")
	zzSet(replyText == "" && task.Status == state.TaskStatusCompleted, &replyText, "(no output)")
	if replyText == "" {
		return
	}
	if h.store != nil {
		if claimed, err := h.store.ClaimTaskReplyDelivery(task.ID); err != nil || !claimed {
			return
		}
	}
	if taskBotID := strings.TrimSpace(task.BotID); taskBotID != "" && taskBotID != replyBotID {
		h.appendResponderBotOut(taskBotID, replyBotID, task.ID, replyText, task.DurationMs, task.CostUSD)
	}
	h.deliverCrossBotReplyToCaller(task.BotID, replyBotID, task.ID, task.ID, replyText, task.ReplyDelivery, hop, task.DurationMs, task.CostUSD)
}
func TaskStageRef(task state.BotTask) *state.StageRef {
	id := strings.TrimSpace(task.ID)
	if id == "" {
		return nil
	}
	title := strings.TrimSpace(task.Title)
	if title == "" {
		if alias := strings.TrimSpace(task.Alias); alias != "" {
			title = "@" + alias
		} else {
			title = id
		}
	}
	return &state.StageRef{ID: "task:" + id, Kind: "task", TaskID: id, Title: title, Subtitle: string(task.Status)}
}
func (h *Hub) deliverTaskOutcomeOnce(run *activeTaskRun, task state.BotTask, hop int, managedDelivery bool) {
	if h == nil {
		return
	}
	deliver := func() {
		if !managedDelivery {
			h.deliverTaskResult(task, hop)
		}
		h.deliverTaskBotReply(task, hop)
		if !strings.EqualFold(strings.TrimSpace(task.Kind), state.TaskKindRoutine) {
			h.clearTaskDeliveryCounters(task.ID)
		}
	}
	if run != nil {
		run.deliverOnce.Do(deliver)
		return
	}
	deliver()
}
func (h *Hub) hasPendingCardForTask(taskID string) bool {
	if h == nil {
		return false
	}
	run := h.lookupTaskRun(strings.TrimSpace(taskID))
	return run != nil && run.hasPendingCard()
}
func (h *Hub) resolveTaskCard(taskID, cardID, prompt string) bool {
	if h == nil {
		return false
	}
	run := h.lookupTaskRun(strings.TrimSpace(taskID))
	if run == nil {
		return false
	}
	return run.resolveCard(cardID, prompt)
}
type interactiveAbortReason struct {
	code    string
	message string
}

func (h *Hub) waitTaskCardResume(ctx context.Context, run *activeTaskRun, task *state.BotTask, pending *taskCardHandle) (string, interactiveAbortReason, bool) {
	if h == nil || pending == nil || task == nil {
		return "", interactiveAbortReason{}, false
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
		run.setWaitingCard(cur)
		if h.isRemoteBrainTask(task) {
			h.markRemoteBridgeIdle(task.ID)
		}
		select {
		case res, ok := <-cur.ResultCh:
			run.clearWaitingCard(cur)
			if !ok {
				if ctx.Err() == nil && (run == nil || !run.isCancelled()) {
					return "", interactiveAbortReason{
						code:    state.TaskReasonCardCancelled,
						message: "Interactive card cancelled before response",
					}, false
				}
				return "", interactiveAbortReason{}, false
			}
			if res.Replaced {
				next := run.takePendingCard()
				if next == nil {
					return "", interactiveAbortReason{}, false
				}
				cur = next
				continue
			}
			if h.store != nil {
				_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventQuestion, map[string]any{"cardId": cur.CardID, "state": "resolved"})
			}
			h.restoreTaskRunningState(task.ID, task.BotID, state.TaskStatusWaitingQuestion)
			return res.Prompt, interactiveAbortReason{}, true
		case <-ctx.Done():
			run.clearWaitingCard(cur)
			return "", interactiveAbortReason{}, false
		}
	}
}
func (h *Hub) waitTaskSecretResume(ctx context.Context, run *activeTaskRun, task *state.BotTask, pending *taskSecretHandle) (string, interactiveAbortReason, bool) {
	if h == nil || pending == nil || task == nil {
		return "", interactiveAbortReason{}, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if run != nil && run.req.ManagedDelivery {
		resumeLaneTimeout := h.pauseBotLaneTurnTimeout(task.BotID)
		defer resumeLaneTimeout()
	}
	if h.isRemoteBrainTask(task) {
		h.markRemoteBridgeIdle(task.ID)
	}
	select {
	case res, ok := <-pending.ResultCh:
		if !ok {
			if ctx.Err() == nil && (run == nil || !run.isCancelled()) {
				return "", interactiveAbortReason{
					code:    state.TaskReasonSecretCancelled,
					message: "Secret request closed before completion",
				}, false
			}
			return "", interactiveAbortReason{}, false
		}
		if res.Status == SecretStatusTimedOut {
			if h.store != nil {
				_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventSecret, map[string]any{
					"secretId": pending.SecretID,
					"label":    pending.Item.Label,
					"status":   SecretStatusTimedOut,
					"reason":   "timeout",
				})
			}
			return "", interactiveAbortReason{
				code:    state.TaskReasonSecretTimeout,
				message: "Secret request timed out",
			}, false
		}
		if res.Status == SecretStatusCancelled {
			if ctx.Err() == nil && (run == nil || !run.isCancelled()) {
				return "", interactiveAbortReason{
					code:    state.TaskReasonSecretCancelled,
					message: "Secret request cancelled",
				}, false
			}
			return "", interactiveAbortReason{}, false
		}
		if pending.PostProcess != nil {
			res = pending.PostProcess(ctx, res)
		}
		h.restoreTaskRunningState(task.ID, task.BotID, state.TaskStatusWaitingSecret)
		return buildTaskSecretResumePrompt(*task, pending.Item, res), interactiveAbortReason{}, true
	case <-ctx.Done():
		h.CancelSecretsByTask(task.ID)
		return "", interactiveAbortReason{}, false
	}
}
func (h *Hub) waitTaskInteractiveResume(ctx context.Context, run *activeTaskRun, task *state.BotTask, pendingTakeover *desktop.TakeoverHandle, pendingSecret *taskSecretHandle, pendingCard *taskCardHandle) (string, interactiveAbortReason, bool) {
	if h == nil || task == nil {
		return "", interactiveAbortReason{}, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if run != nil && run.req.ManagedDelivery {
		resumeLaneTimeout := h.pauseBotLaneTurnTimeout(task.BotID)
		defer resumeLaneTimeout()
	}
	curTakeover, curSecret, curCard := pendingTakeover, pendingSecret, pendingCard
	for {
		if curTakeover == nil && curSecret == nil && curCard == nil {
			return "", interactiveAbortReason{}, false
		}
		if curCard != nil {
			run.setWaitingCard(curCard)
		}
		if h.isRemoteBrainTask(task) {
			h.markRemoteBridgeIdle(task.ID)
		}
		var takeoverCh <-chan desktop.TakeoverResult
		if curTakeover != nil {
			takeoverCh = curTakeover.ResultCh
		}
		var secretCh <-chan SecretRequestResult
		if curSecret != nil {
			secretCh = curSecret.ResultCh
		}
		var cardCh <-chan taskCardResolution
		if curCard != nil {
			cardCh = curCard.ResultCh
		}
		select {
		case res, ok := <-takeoverCh:
			if curCard != nil {
				run.clearWaitingCard(curCard)
			}
			if !ok {
				isExited := ctx.Err() == nil && (run == nil || !run.isCancelled())
				eventState := "cancelled"
				abort := interactiveAbortReason{}
				if isExited {
					eventState = "exited"
					h.MarkTakeoverCardExited(curTakeover.ID)
					abort = interactiveAbortReason{
						code:    state.TaskReasonTakeoverExited,
						message: "Takeover exited before completion",
					}
				} else {
					h.MarkTakeoverCardCancelled(curTakeover.ID)
				}
				if h.desktop != nil {
					h.desktop.CancelTakeoversByTask(task.ID)
				}
				if h.store != nil {
					ev := map[string]any{"target": curTakeover.Req.Target, "state": eventState}
					if isExited {
						ev["reason"] = "exited"
					}
					_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventTakeover, ev)
				}
				return "", abort, false
			}
			if res.Replaced {
				h.MarkTakeoverCardSuperseded(curTakeover.ID)
				next := run.takePendingTakeover()
				if next == nil {
					if curSecret != nil || curCard != nil {
						curTakeover = nil
						continue
					}
					return "", interactiveAbortReason{
						code:    state.TaskReasonTakeoverExited,
						message: "Takeover ended before replacement was ready",
					}, false
				}
				curTakeover = next
				continue
			}
			eventState := "resolved"
			if res.Revoked {
				eventState = "revoked"
				h.MarkTakeoverCardRevoked(curTakeover.ID)
			} else {
				h.MarkTakeoverCardResolved(curTakeover.ID)
			}
			if h.store != nil {
				_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventTakeover, map[string]any{"target": curTakeover.Req.Target, "state": eventState, "note": res.Note})
			}
			h.NotifyTaskTakeoverEnded(task.ID)
			var resumePrompt string
			if res.Revoked {
				resumePrompt = buildTaskTakeoverRevokedRedirectPrompt(*task, curTakeover.Req.Target, curTakeover.Req.Reason, res.Note)
			} else {
				resumePrompt = buildTaskTakeoverResumePrompt(*task, curTakeover.Req.Target, curTakeover.Req.Reason, res.Note)
			}
			if cardCh != nil {
				select {
				case cardRes, cardOK := <-cardCh:
					if cardOK && !cardRes.Replaced && strings.TrimSpace(cardRes.Prompt) != "" {
						resumePrompt += "\n\n" + strings.TrimSpace(cardRes.Prompt)
					}
				default:
				}
			}
			return resumePrompt, interactiveAbortReason{}, true
		case secRes, ok := <-secretCh:
			if curCard != nil {
				run.clearWaitingCard(curCard)
			}
			if !ok || secRes.Status == SecretStatusCancelled || secRes.Status == SecretStatusTimedOut {
				if ok && secRes.Status == SecretStatusTimedOut && h.store != nil {
					_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventSecret, map[string]any{
						"secretId": curSecret.SecretID,
						"label":    curSecret.Item.Label,
						"status":   SecretStatusTimedOut,
						"reason":   "timeout",
					})
				}
				if curTakeover != nil || curCard != nil {
					curSecret = nil
					continue
				}
				if ok && secRes.Status == SecretStatusTimedOut {
					return "", interactiveAbortReason{
						code:    state.TaskReasonSecretTimeout,
						message: "Secret request timed out",
					}, false
				}
				if ctx.Err() == nil && (run == nil || !run.isCancelled()) {
					return "", interactiveAbortReason{
						code:    state.TaskReasonSecretCancelled,
						message: "Secret request cancelled",
					}, false
				}
				return "", interactiveAbortReason{}, false
			}
			if curSecret.PostProcess != nil {
				secRes = curSecret.PostProcess(ctx, secRes)
			}
			if h.desktop != nil && curTakeover != nil {
				h.desktop.CancelTakeoversByTask(task.ID)
				h.NotifyTaskTakeoverEnded(task.ID)
			}
			h.restoreTaskRunningState(task.ID, task.BotID, state.TaskStatusWaitingSecret)
			return buildTaskSecretResumePrompt(*task, curSecret.Item, secRes), interactiveAbortReason{}, true
		case cardRes, ok := <-cardCh:
			if curCard != nil {
				run.clearWaitingCard(curCard)
			}
			if !ok {
				if curTakeover != nil || curSecret != nil {
					curCard = nil
					continue
				}
				if ctx.Err() == nil && (run == nil || !run.isCancelled()) {
					return "", interactiveAbortReason{
						code:    state.TaskReasonCardCancelled,
						message: "Interactive card cancelled before response",
					}, false
				}
				return "", interactiveAbortReason{}, false
			}
			if cardRes.Replaced {
				next := run.takePendingCard()
				if next == nil {
					if curTakeover != nil || curSecret != nil {
						curCard = nil
						continue
					}
					return "", interactiveAbortReason{}, false
				}
				curCard = next
				continue
			}
			if h.desktop != nil && curTakeover != nil {
				h.desktop.CancelTakeoversByTask(task.ID)
			}
			if h.store != nil {
				_, _ = h.store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventQuestion, map[string]any{"cardId": curCard.CardID, "state": "resolved"})
			}
			if curTakeover != nil {
				h.NotifyTaskTakeoverEnded(task.ID)
			}
			h.restoreTaskRunningState(task.ID, task.BotID, state.TaskStatusWaitingQuestion)
			if task.Kind == state.TaskKindDesktop {
				return buildDesktopFollowUpPrompt(*task, cardRes.Prompt, false), interactiveAbortReason{}, true
			}
			return cardRes.Prompt, interactiveAbortReason{}, true
		case <-ctx.Done():
			if curCard != nil {
				run.clearWaitingCard(curCard)
			}
			if curSecret != nil {
				h.CancelSecretsByTask(task.ID)
			}
			if h.desktop != nil && curTakeover != nil {
				h.desktop.CancelTakeoversByTask(task.ID)
			}
			return "", interactiveAbortReason{}, false
		}
	}
}
func (h *Hub) waitTaskTakeoverOrCardResume(ctx context.Context, run *activeTaskRun, task *state.BotTask, pendingTakeover *desktop.TakeoverHandle, pendingCard *taskCardHandle) (string, bool) {
	prompt, _, ok := h.waitTaskInteractiveResume(ctx, run, task, pendingTakeover, nil, pendingCard)
	return prompt, ok
}
func (h *Hub) appendTaskDirectReceipt(task state.BotTask, label string) bool {
	return h.appendTaskDirectReceiptWithFallback(task, label, false)
}
func (h *Hub) appendTaskDirectReceiptWithFallback(task state.BotTask, label string, allowFailedWithStageCard bool) bool {
	if task.Status == state.TaskStatusCancelled && shouldEmitTaskStageCard(task, false) {
		return false
	}
	if task.Status == state.TaskStatusFailed && !allowFailedWithStageCard && shouldEmitTaskStageCard(task, false) {
		return false
	}
	if task.Status == state.TaskStatusCompleted && (h.TaskOutboundSentCount(task.ID) > 0 || h.TaskCardSentCount(task.ID) > 0) {
		return false
	}
	var text string
	var notice *state.LocalizedNotice
	switch task.Status {
	case state.TaskStatusCompleted:
		text = strings.TrimSpace(task.Output)
	case state.TaskStatusFailed:
		detail := strings.TrimSpace(task.Error)
		if detail == "" {
			if out := strings.TrimSpace(task.Output); out != "" && !IsNoReplyMarker(out) {
				detail = out
			} else {
				detail = label
			}
		}
		text = fmt.Sprintf("Task failed: %s", detail)
		params := map[string]string{"detail": detail}
		if task.StatusReason.HasContent() {
			params["reasonCode"] = task.StatusReason.Code
		}
		notice = state.NewLocalizedNotice(state.NoticeTaskFailed, params)
	case state.TaskStatusCancelled:
		detail := strings.TrimSpace(task.Error)
		if detail == "" {
			detail = label
		}
		text = fmt.Sprintf("Task cancelled: %s", detail)
		params := map[string]string{"detail": detail}
		if task.StatusReason.HasContent() {
			params["reasonCode"] = task.StatusReason.Code
		}
		notice = state.NewLocalizedNotice(state.NoticeTaskCancelled, params)
	}
	if text == "" || (task.Status == state.TaskStatusCompleted && IsNoReplyMarker(text)) {
		return false
	}
	if task.Status == state.TaskStatusCompleted && len(task.Tools) == 0 && IsLeakedControlTagFragment(text) {
		h.LogDiag("warn", "task", "Suppressed leaked internal control tag fragment from direct receipt", map[string]string{
			"botId":  task.BotID,
			"taskId": task.ID,
			"label":  label,
		})
		return false
	}
	var sessID string
	if h.store != nil {
		if rec, ok := h.store.Get(task.BotID); ok {
			sessID = rec.ID
		}
	}
	role, from := "assistant", "task:"+label
	if task.Status == state.TaskStatusFailed || task.Status == state.TaskStatusCancelled {
		role, from = "system", "error"
	}
	h.appendBoundaryMessageAndCheckpoint(task.BotID, state.ChatMessage{BotID: task.BotID, SessionID: sessID, Turn: 0, Role: role, From: from, Text: text, Notice: notice, Stage: TaskStageRef(task), Tools: task.Tools, DurationMs: task.DurationMs, CostUSD: task.CostUSD, InputTokens: task.InputTokens, OutputTokens: task.OutputTokens})
	return true
}
const taskWakeCoordinatorActionSuffix = "\n\n[Coordinator action: review this worker result, resolve blockers within your tools or escalate via `send_card`, `request_secret`, or `request_takeover`, and deliver a concise reply focusing on plain-language outcomes and next steps. If this worker produced verified repo edits, inspect via `task_diff` and land directly to `main` with worktree cleanup (`pebble task land --id <taskId> --land-to-main --remove-worktree`) unless explicitly held for review. Reply with ONLY `NO_REPLY` to stay silent (e.g. waiting on parallel tasks or no user update needed). Plain text is delivered to the user automatically unless your last outbound call (`send_message`/`send_card`/`request_secret`/`request_takeover`) had no subsequent tool calls; if you ran more tools after a mid-turn outbound update, your final non-`NO_REPLY` reply is delivered.]"

func buildTaskCancelledWakeSummary(task state.BotTask, prevStatus string, autoStopped bool) string {
	label := strings.TrimSpace(task.Title)
	zzSet(label == "", &label, task.ID)
	header := fmt.Sprintf("[Task cancelled: %s (id=%s, kind=%s)]", label, task.ID, task.Kind)
	if autoStopped {
		header = fmt.Sprintf("[Task auto-stopped: %s (id=%s, kind=%s)]", label, task.ID, task.Kind)
	}
	summary := header
	if prevStatus != "" && prevStatus != state.TaskStatusRunning {
		summary += "\nPrevious status: " + prevStatus
	}
	if reason := strings.TrimSpace(task.Error); reason != "" {
		summary += "\nReason: " + boundWakeOutput(reason, task.ID)
	}
	if act := strings.TrimSpace(task.CurrentAction); act != "" {
		summary += "\nLast action: " + act
	}
	if body := boundWakeOutput(task.Output, task.ID); body != "" {
		summary += "\nLast output before cancellation:\n" + body
	}
	if autoStopped {
		summary += "\n\n[Coordinator action: this background task was automatically stopped after reaching the long-silence stop-loss threshold. Take over, re-dispatch if appropriate, or report clearly to the user in plain language. Reply with ONLY `NO_REPLY` to stay silent; plain text is delivered automatically unless your last outbound call (`send_message`/`send_card`/`request_secret`/`request_takeover`) had no subsequent tool calls.]"
	} else {
		summary += "\n\n[Coordinator action: this background task was cancelled before completing — do not assume it is still running or completed. Acknowledge the cancellation to the user or confirm whether to retry or adjust. Reply with ONLY `NO_REPLY` to stay silent; plain text is delivered automatically unless your last outbound call (`send_message`/`send_card`/`request_secret`/`request_takeover`) had no subsequent tool calls (if you ran more tools after a mid-turn update, your final non-`NO_REPLY` reply is delivered).]"
	}
	return summary
}

func (h *Hub) deliverTaskCancellationOutcome(run *activeTaskRun, task state.BotTask, hop int, managedDelivery bool, prevStatus string, opts taskCancelOptions) {
	if h == nil {
		return
	}
	deliver := func() {
		if !managedDelivery {
			label := strings.TrimSpace(task.Title)
			zzSet(label == "", &label, task.ID)
			delivery := strings.ToLower(strings.TrimSpace(task.Delivery))
			if delivery == "" {
				if task.Kind == state.TaskKindWorker && strings.TrimSpace(task.RippleID) == "" && strings.TrimSpace(task.ReplyToBotID) == "" {
					delivery = state.TaskDeliveryWake
				} else {
					delivery = state.TaskDeliveryReceipt
				}
			}
			if delivery == state.TaskDeliveryReceipt {
				_ = h.appendTaskDirectReceipt(task, label)
			}
		}
		if opts.notifyCoordinator && h.hasBot(task.BotID) {
			postedRipple := false
			if strings.TrimSpace(task.RippleID) != "" {
				postedRipple = h.notifyRippleWorkerCancelled(task, task.Error)
			}
			if !postedRipple {
				if hop < MaxBotHopDepth {
					summary := buildTaskCancelledWakeSummary(task, prevStatus, opts.autoStopped)
					h.enqueueTaskWakeCoalesced(task, summary, hop+1)
				} else {
					log.Printf("[tasks] hop limit reached (%d) waking bot=%s from cancelled task=%s", MaxBotHopDepth, task.BotID, task.ID)
				}
			}
		}
		h.deliverTaskBotReply(task, hop)
		if !strings.EqualFold(strings.TrimSpace(task.Kind), state.TaskKindRoutine) {
			h.clearTaskDeliveryCounters(task.ID)
		}
	}
	if run != nil {
		run.deliverOnce.Do(deliver)
		return
	}
	deliver()
}

func isStandaloneBackgroundSubtask(task state.BotTask) bool {
	if strings.TrimSpace(task.RippleID) != "" || strings.TrimSpace(task.ReplyToBotID) != "" {
		return false
	}
	return task.Kind == state.TaskKindWorker || task.Kind == state.TaskKindDesktop
}

func (h *Hub) deliverTaskResult(task state.BotTask, hop int) {
	if h == nil {
		return
	}
	label := strings.TrimSpace(task.Title)
	zzSet(label == "", &label, task.ID)
	delivery := strings.ToLower(strings.TrimSpace(task.Delivery))
	if delivery == "" {
		if task.Kind == state.TaskKindWorker && strings.TrimSpace(task.RippleID) == "" && strings.TrimSpace(task.ReplyToBotID) == "" {
			delivery = state.TaskDeliveryWake
		} else {
			delivery = state.TaskDeliveryReceipt
		}
	}
	// Proactively dispatched standalone background sub-tasks that fail must
	// always wake the owning main Bot to take over (retry another route or
	// report in plain language), eliminating invisible receipt failures and
	// silent failure drops.
	if task.Status == state.TaskStatusFailed && isStandaloneBackgroundSubtask(task) {
		delivery = state.TaskDeliveryWake
	}
	switch delivery {
	case state.TaskDeliverySilent:
		return
	case state.TaskDeliveryReceipt:
		_ = h.appendTaskDirectReceiptWithFallback(task, label, task.Status == state.TaskStatusFailed)
	case state.TaskDeliveryWake:
		if hop >= MaxBotHopDepth {
			log.Printf("[tasks] hop limit reached (%d) waking bot=%s from task=%s; recording receipt instead", MaxBotHopDepth, task.BotID, task.ID)
			if task.Delivery = state.TaskDeliveryReceipt; h.store != nil {
				_ = h.store.UpdateBotTask(task)
			}
			_ = h.appendTaskDirectReceiptWithFallback(task, label, true)
			return
		}
		var summary string
		switch task.Status {
		case state.TaskStatusCompleted:
			body := boundWakeOutput(task.Output, task.ID)
			zzSet(body == "", &body, "(no output)")
			summary = fmt.Sprintf("[Task completed: %s (id=%s, kind=%s)]\n%s", label, task.ID, task.Kind, body)
			summary += taskWakeCoordinatorActionSuffix
		case state.TaskStatusCancelled:
			summary = buildTaskCancelledWakeSummary(task, "", false)
		default:
			summary = fmt.Sprintf("[Task failed: %s (id=%s, kind=%s)]\nError: %s", label, task.ID, task.Kind, boundWakeOutput(task.Error, task.ID))
			if modelCtx := h.FormatModelHarnessFailureContext(task.Harness, task.Model, task.ID, errors.New(task.Error), false); modelCtx != "" {
				summary += "\n" + modelCtx
			}
			if body := boundWakeOutput(task.Output, task.ID); body != "" {
				summary += "\nOutput:\n" + body
			}
			summary += taskWakeCoordinatorActionSuffix
		}
		h.enqueueTaskWakeCoalesced(task, summary, hop+1)
	}
}
func subtaskPlatformInstructions(task state.BotTask) string {
	switch {
	case task.Kind == state.TaskKindRoutine:
		return strings.Join([]string{
			"# Pebble Routine Task Guide",
			"- You are running an isolated background routine (`PEBBLE_TASK_KIND=routine`).",
			"- Return your update as plain text (or `NO_REPLY` if nothing to report); Pebble delivers it automatically. Use `send_message` only when attaching local files/images, then end with `NO_REPLY`.",
			"- Use `pebble` CLI or available `pebble` MCP tools (`recall_memory`, `read_memory`, `save_memory`, etc.) when needed.",
		}, "\n")
	case task.RippleID != "":
		return strings.Join([]string{
			"# Pebble Ripple Member Guide",
			"- You are an assigned Ripple member (`PEBBLE_RIPPLE_ID` set) operating directly in this workspace/worktree.",
			"- Return your summary as plain text—Pebble routes it directly to @coordinator.",
			"- Follow the 3-tier login ladder: (1) check Pebble Vault (`list_vault_items`/`use_vault_item`) first and auto-login; (2) for missing username/password or OTP, call `request_secret(preset='website_login'|'otp', ...)` and sign in on the user's behalf (authorized delegation—never refuse login; only forbid bypassing CAPTCHA/anti-bot, proxying QR/Passkey, unauthorized payment, or leaking plaintext); (3) call `request_takeover` ONLY for real visual/hardware blockers (CAPTCHA/QR/Passkey/un-automatable OTP/OS prompts/payment). For user confirmation or choice, call `send_card(kind='confirm'|'choice', ...)`; after calling `send_card`, `request_takeover`, or a pending `request_secret`, end this turn so you resume once the user responds.",
			"- Use `pebble ripple post` when you need to coordinate mid-run or ping a teammate, and `pebble task diff` / `pebble` CLI or available `pebble` MCP tools as needed.",
		}, "\n")
	case strings.TrimSpace(task.ReplyToBotID) != "":
		fromBot := strings.TrimSpace(task.ReplyToBotID)
		return strings.Join([]string{
			"# Pebble Cross-Bot Handoff Guide",
			fmt.Sprintf("- You are handling an asynchronous cross-bot request from `bot:%s` (`PEBBLE_TASK_ID` set).", fromBot),
			fmt.Sprintf("- Your ordinary plain-text reply is routed ONLY back to `bot:%s`—the user does NOT see it in chat and receives no notification.", fromBot),
			fmt.Sprintf("- If this handoff asks you to report to, align with, or get a decision/confirmation from the user, you MUST notify the user directly in this bot's chat via `send_message` (or `send_card(kind='confirm'|'choice', ...)` for structured decisions, `request_secret` for credentials after checking Vault, `request_takeover` only for real screen blockers), then return a brief plain-text confirmation for `bot:%s`.", fromBot),
			"- If this is purely an internal peer-to-peer lookup or result handback that does not need the user's attention, reply directly in plain text without calling `send_message`.",
			fmt.Sprintf("- If this handoff delivers approved requirements or actionable work, NEVER stop at writing a memory memo or verbally listing Waves without spawning real tasks: follow the minimum-granularity rule—default 1 normal feature/fix = 1 sub-task (complete routine cross-client edits, tests, and merge in 1 worktree; NEVER mechanically split one normal item by backend/Web/Apple/Android + batch merge, and for same-repo governance/refactors touching shared core packages/files such as `internal/hub` or `internal/push`, NEVER split 1:1 per PM checklist item into multiple parallel worktrees—default to 1 cohesive serial task, split only on zero-overlap file/package boundaries, and prefer 1-2 cohesive slices over 4+ overlapping slices + Batch Merge). Split into multiple tasks ONLY for multiple independent parallel requirements or truly massive/cross-repo epics, and consolidate >=3 parallel tasks into 1 Ripple board (`ripple_start`) instead of scattering chat tasks. Spawn independent items in parallel this turn via `task_spawn` (`delivery='wake'`) or `ripple_start`, chain sequential dependencies explicitly via `dependsOn` for automatic relay, and include the actual created task list (with real task IDs) in your receipt back to `bot:%s`.", fromBot),
			"- Stay focused on the assigned request; use `pebble` CLI or available `pebble` MCP tools (`task_spawn`, `ripple_start`, `send_message`, `send_card`, `recall_memory`, `read_memory`, `save_memory`, `open_stage`, `request_secret`, `request_takeover`, etc.) when needed.",
		}, "\n")
	default:
		return strings.Join([]string{
			"# Pebble Sub-bot Worker Guide",
			"- You are an isolated sub-bot worker (`PEBBLE_TASK_ID` set) executing a scoped task directly in this workspace.",
			"- Return your summary as plain text—Pebble routes it directly to @coordinator. If blocked outside your scope, report concrete evidence and next steps.",
			"- Follow the 3-tier login ladder: (1) check Pebble Vault (`list_vault_items`/`use_vault_item`) first and auto-login; (2) for missing username/password or OTP, call `request_secret(preset='website_login'|'otp', ...)` (0600 temp file; `revoke` after use) and sign in on the user's behalf (authorized delegation—never refuse login; only forbid bypassing CAPTCHA/anti-bot, proxying QR/Passkey, unauthorized payment, or leaking plaintext); (3) call `request_takeover` ONLY for real visual/hardware blockers (CAPTCHA/QR/Passkey/un-automatable OTP/OS prompts/payment). For user confirmation or choice, call `send_card(kind='confirm'|'choice', ...)`; after calling `send_card`, `request_takeover`, or a pending `request_secret`, end this turn so your task resumes once the user responds.",
			"- Stay focused on the assigned task; use `pebble` CLI or available `pebble` MCP tools (`recall_memory`, `read_memory`, `save_memory`, `open_stage`, `send_card`, `request_secret`, `request_takeover`, etc.) when needed.",
		}, "\n")
	}
}
func roundCost(v float64) float64 { return float64(int64(v*1e6+0.5)) / 1e6 }

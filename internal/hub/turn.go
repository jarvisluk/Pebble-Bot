package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/memory"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jarvisluk/pebble-kit/procutil"
)

var (
	errTurnUserStopped = errors.New("stopped by user")
	errTurnHubShutdown = errors.New("hub shutting down")
)

type turnRecoveryMeta struct {
	overridePrompt, attachRunID, inFlightRunID string
	recoveryCount                              int
	restoredScopedTokenHash                    string
	restoredMeta                               botInFlightMeta
	restoredTurnStart                          time.Time
	autoCompactDeadline                        time.Time
	autoCompactExpectedTurn                    int
}
type turnJob struct {
	ctx                        context.Context
	prompt, overridePrompt     string
	attachments                []harness.Attachment
	opts                       SendOptions
	userMsgID, queuedSessionID string
	queuedTurn                 int
	countsAsUserQueued         bool
	queuedHarness              string
	autoCompactBeforeTokens    int
	autoCompactDeadline        time.Time
	autoCompactExpectedTurn    int
	attachRunID, inFlightRunID string
	recoveryCount              int
	restoredScopedTokenHash    string
	restoredMeta               botInFlightMeta
	restoredTurnStart          time.Time
	onTurnDone                 func()
	respCh                     chan turnResponse
}
type turnResponse struct {
	res *harness.TurnResult
	err error
}

const botLaneQueueCap = 64

type botLane struct {
	bot                                                                                                                              config.BotConfig
	slots                                                                                                                            chan struct{}
	enqueueMu                                                                                                                        sync.Mutex
	stopping                                                                                                                         bool
	queueMu                                                                                                                          sync.Mutex
	pendingJobs                                                                                                                      []*queuedBotJob
	inFlightClientMsgs                                                                                                               map[string]chan struct{}
	nextMemSeq                                                                                                                       int64
	wakeCh                                                                                                                           chan struct{}
	queueHeld, stopRequested                                                                                                         atomic.Bool
	steer                                                                                                                            activeSteerHandle
	steerReadMu                                                                                                                      sync.Mutex
	hasPendingInitial, hasPendingSteers                                                                                              atomic.Bool
	pendingInitialIDs, pendingSteerIDs                                                                                               []string
	busy, directUserTurn, compacting, autoCompactQueued                                                                              atomic.Bool
	queued, queuedUser                                                                                                               atomic.Int64
	statusEmitMu                                                                                                                     sync.Mutex
	stopCh, stopped                                                                                                                  chan struct{}
	stopOnce                                                                                                                         sync.Once
	sessionGen                                                                                                                       atomic.Uint64
	turnSentCount                                                                                                                    atomic.Int64
	turnSteeredByUser                                                                                                                atomic.Bool
	turnSentAfterUserSteer                                                                                                           atomic.Int64
	turnWorkAfterSend                                                                                                                atomic.Bool
	lastTurnDurationSec                                                                                                              atomic.Int64
	turnMu                                                                                                                           sync.Mutex
	activeSessionID                                                                                                                  string
	activeTurn                                                                                                                       int
	turnLastMsgID                                                                                                                    string
	turnSentTexts                                                                                                                    []string
	liveMu                                                                                                                           sync.Mutex
	live                                                                                                                             *LiveTurnStatus
	inFlightSeedSessionID                                                                                                            string
	inFlightSeedTokens                                                                                                               int
	liveChunk                                                                                                                        []byte
	liveChunkDirty                                                                                                                   bool
	enabledRoutines                                                                                                                  []botRoutineRef
	liveTimer                                                                                                                        *time.Timer
	liveTimerActive                                                                                                                  bool
	liveTimerDueAt                                                                                                                   time.Time
	liveLastFlush                                                                                                                    time.Time
	rotateMu                                                                                                                         sync.Mutex
	pendingRotate                                                                                                                    bool
	pendingHandoff                                                                                                                   string
	pendingRotateStatus                                                                                                              string
	pendingRotateBeforeTokens                                                                                                        int
	onColdHandoffNote                                                                                                                string
	compactMu                                                                                                                        sync.Mutex
	lastCompactSessionID, lastCompactHarness                                                                                         string
	lastCompactTurn                                                                                                                  int
	lastCompactAt                                                                                                                    time.Time
	lastCompactAfterTokens, compactFailures                                                                                          int
	compactLowGain                                                                                                                   bool
	pendingCompactDividerID, pendingCompactSessionID, pendingCompactHarness                                                          string
	pendingCompactBeforeTok                                                                                                          int
	pendingCompactRecord                                                                                                             state.ContextRotationRecord
	preExpiryMu                                                                                                                      sync.Mutex
	preExpiryTimer                                                                                                                   hubTimer
	preExpirySessionID                                                                                                               string
	preExpirySeq                                                                                                                     uint64
	idleCompactMu                                                                                                                    sync.Mutex
	idleCompactTimer                                                                                                                 hubTimer
	idleCompactSessionID                                                                                                             string
	idleCompactSeq                                                                                                                   uint64
	cancelMu                                                                                                                         sync.Mutex
	cancel                                                                                                                           context.CancelCauseFunc
	activePauseGroup                                                                                                                 *harness.TurnTimeoutPauseGroup
	activeRunnerRunID                                                                                                                string
	projCtxMu                                                                                                                        sync.Mutex
	projCtxKey, projCtxDigest, lastProjSessID, lastProjHarness, lastProjTarget, lastProjDigest, sessionProjTarget, sessionProjSessID string
	lastAgentsSessID, lastAgentsHarness, lastAgentsDigest                                                                            string
}

type wsInstFileMeta struct {
	exists  bool
	size    int64
	modNano int64
}

type wsInstCacheEntry struct {
	agents wsInstFileMeta
	claude wsInstFileMeta
	digest string
}

var (
	wsInstCacheMu sync.RWMutex
	wsInstCache   = make(map[string]wsInstCacheEntry)
)

const maxWSInstCacheEntries = 256

func statWSInstFile(path string) (wsInstFileMeta, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return wsInstFileMeta{}, true
	}
	return wsInstFileMeta{exists: true, size: info.Size(), modNano: info.ModTime().UnixNano()}, time.Since(info.ModTime()) > 2*time.Second
}

func workspaceInstructionsDigest(workspace string) string {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return ""
	}
	agentsPath := filepath.Join(ws, "AGENTS.md")
	claudePath := filepath.Join(ws, "CLAUDE.md")
	agentsMeta, agentsStable := statWSInstFile(agentsPath)
	claudeMeta, claudeStable := statWSInstFile(claudePath)
	if agentsStable && claudeStable {
		wsInstCacheMu.RLock()
		entry, ok := wsInstCache[ws]
		wsInstCacheMu.RUnlock()
		if ok && entry.agents == agentsMeta && entry.claude == claudeMeta {
			return entry.digest
		}
	}
	h := sha256.New()
	found := false
	for _, f := range [2]struct {
		name string
		path string
		meta wsInstFileMeta
	}{
		{name: "AGENTS.md", path: agentsPath, meta: agentsMeta},
		{name: "CLAUDE.md", path: claudePath, meta: claudeMeta},
	} {
		if !f.meta.exists {
			continue
		}
		raw, err := os.ReadFile(f.path)
		if err != nil {
			continue
		}
		found = true
		_, _ = h.Write([]byte(f.name))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(raw)
		_, _ = h.Write([]byte{0})
	}
	digest := ""
	if found {
		digest = hex.EncodeToString(h.Sum(nil))
	}
	if agentsStable && claudeStable {
		wsInstCacheMu.Lock()
		if len(wsInstCache) >= maxWSInstCacheEntries {
			clear(wsInstCache)
		}
		wsInstCache[ws] = wsInstCacheEntry{agents: agentsMeta, claude: claudeMeta, digest: digest}
		wsInstCacheMu.Unlock()
	}
	return digest
}

func (l *botLane) clearInjectedProjectContext() {
	l.projCtxMu.Lock()
	l.lastProjSessID, l.lastProjHarness, l.lastProjTarget, l.lastProjDigest = "", "", "", ""
	l.projCtxMu.Unlock()
}
func projectsContextRuntimeKey(sessionID, harnessKind, runtimeSessionID string) string {
	return strings.TrimSpace(sessionID) + "|" + strings.TrimSpace(harnessKind) + "|" + strings.TrimSpace(runtimeSessionID)
}
func projectsContextDigest(projCtx string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(projCtx)))
	return hex.EncodeToString(sum[:])
}
func (l *botLane) recordProjectsContextInjected(sessionID, harnessKind, runtimeSessionID, projCtx string) {
	if l == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(runtimeSessionID) == "" {
		return
	}
	key, dig := projectsContextRuntimeKey(sessionID, harnessKind, runtimeSessionID), projectsContextDigest(projCtx)
	l.projCtxMu.Lock()
	l.projCtxKey, l.projCtxDigest = key, dig
	l.projCtxMu.Unlock()
}
func (l *botLane) projectsContextDeltaNeeded(sessionID, harnessKind, runtimeSessionID, projCtx string) bool {
	if l == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(runtimeSessionID) == "" {
		return false
	}
	key, dig := projectsContextRuntimeKey(sessionID, harnessKind, runtimeSessionID), projectsContextDigest(projCtx)
	l.projCtxMu.Lock()
	defer l.projCtxMu.Unlock()
	if l.projCtxKey != key || l.projCtxDigest == "" {
		return false
	}
	return l.projCtxDigest != dig
}
func (l *botLane) addPendingInitialRead(msgID string) {
	msgID = strings.TrimSpace(msgID)
	if l == nil || msgID == "" {
		return
	}
	l.steerReadMu.Lock()
	l.pendingInitialIDs = append(l.pendingInitialIDs, msgID)
	l.hasPendingInitial.Store(true)
	l.steerReadMu.Unlock()
}
func (l *botLane) takePendingInitialReads() []string {
	if l == nil || !l.hasPendingInitial.Load() {
		return nil
	}
	l.steerReadMu.Lock()
	defer l.steerReadMu.Unlock()
	if len(l.pendingInitialIDs) == 0 {
		l.hasPendingInitial.Store(false)
		return nil
	}
	out := l.pendingInitialIDs
	l.pendingInitialIDs = nil
	l.hasPendingInitial.Store(false)
	return out
}
func (l *botLane) addPendingSteerRead(msgID string) {
	msgID = strings.TrimSpace(msgID)
	if l == nil || msgID == "" {
		return
	}
	l.steerReadMu.Lock()
	l.pendingSteerIDs = append(l.pendingSteerIDs, msgID)
	l.hasPendingSteers.Store(true)
	l.steerReadMu.Unlock()
}
func (l *botLane) takePendingSteerReads() []string {
	if l == nil || !l.hasPendingSteers.Load() {
		return nil
	}
	l.steerReadMu.Lock()
	defer l.steerReadMu.Unlock()
	if len(l.pendingSteerIDs) == 0 {
		l.hasPendingSteers.Store(false)
		return nil
	}
	out := l.pendingSteerIDs
	l.pendingSteerIDs = nil
	l.hasPendingSteers.Store(false)
	return out
}
func (l *botLane) clearPendingReads() {
	if l == nil || (!l.hasPendingInitial.Load() && !l.hasPendingSteers.Load()) {
		return
	}
	l.steerReadMu.Lock()
	l.pendingInitialIDs = nil
	l.pendingSteerIDs = nil
	l.hasPendingInitial.Store(false)
	l.hasPendingSteers.Store(false)
	l.steerReadMu.Unlock()
}
func (h *Hub) markLaneMessagesBotRead(ids []string) {
	if h == nil || len(ids) == 0 || h.store == nil {
		return
	}
	readAt := h.now().UTC().Format(state.FixedWidthUTCFormat)
	updated, err := h.store.MarkMessagesBotRead(ids, readAt)
	if err != nil || len(updated) == 0 {
		return
	}
	localHost := strings.TrimSpace(h.HostID())
	var notifyID string
	var notifyCount int
	for _, msg := range updated {
		h.enqueueEventLogMessage(msg, false)
		h.broadcast(Event{Type: "message_updated", BotID: msg.BotID, Payload: msg})
		if strings.EqualFold(strings.TrimSpace(msg.OriginHost), localHost) {
			notifyID = msg.ID
			notifyCount++
		}
	}
	if notifyCount == 1 {
		h.notifyLocalSyncChange("messages", notifyID)
	} else if notifyCount > 1 {
		h.notifyLocalSyncChange("messages", "")
	}
}
func (h *Hub) markLaneInitialRead(lane *botLane) {
	if h == nil || lane == nil || !lane.hasPendingInitial.Load() {
		return
	}
	h.markLaneMessagesBotRead(lane.takePendingInitialReads())
}
func (h *Hub) markLaneSteeredRead(lane *botLane) {
	if h == nil || lane == nil || !lane.hasPendingSteers.Load() {
		return
	}
	h.markLaneMessagesBotRead(lane.takePendingSteerReads())
}
func (h *Hub) markLaneAllPendingRead(lane *botLane) {
	if h == nil || lane == nil || (!lane.hasPendingInitial.Load() && !lane.hasPendingSteers.Load()) {
		return
	}
	ids := append(lane.takePendingInitialReads(), lane.takePendingSteerReads()...)
	h.markLaneMessagesBotRead(ids)
}
func (l *botLane) cancelPreExpiryWarmTimer() (string, bool) {
	if l == nil {
		return "", false
	}
	l.preExpiryMu.Lock()
	l.preExpirySeq++
	t := l.preExpiryTimer
	sessID := l.preExpirySessionID
	l.preExpiryTimer = nil
	l.preExpirySessionID = ""
	l.preExpiryMu.Unlock()
	if t != nil {
		t.Stop()
		return sessID, true
	}
	return "", false
}
func (h *Hub) cancelPreExpiryWarmTimer(lane *botLane, reason string) bool {
	if lane == nil {
		return false
	}
	sessID, cancelled := lane.cancelPreExpiryWarmTimer()
	if cancelled && h != nil {
		h.logCacheDiag("info", "pre_expiry_warm_cancelled", map[string]string{
			"bot":     lane.bot.ID,
			"session": sessID,
			"reason":  reason,
		})
	}
	return cancelled
}
func (l *botLane) beginStop(cause error) {
	_, _ = l.cancelPreExpiryWarmTimer()
	_, _ = l.cancelIdleCompactTimer()
	l.enqueueMu.Lock()
	l.stopping = true
	l.stopOnce.Do(func() { close(l.stopCh) })
	l.enqueueMu.Unlock()
	l.steer.end()
	l.cancelMu.Lock()
	cancel := l.cancel
	l.cancelMu.Unlock()
	if cancel != nil {
		cancel(cause)
	}
}
func (l *botLane) waitStopped() {
	<-l.stopped
}
func (l *botLane) stop() {
	l.beginStop(errTurnHubShutdown)
	l.waitStopped()
}
func (h *Hub) startLaneLocked(bot config.BotConfig) {
	lane := &botLane{bot: bot, enabledRoutines: buildEnabledRoutines(bot.Schedules), slots: make(chan struct{}, botLaneQueueCap), wakeCh: make(chan struct{}, 1), stopCh: make(chan struct{}), stopped: make(chan struct{})}
	h.hydrateLanePendingFromStore(lane)
	h.lanes[bot.ID] = lane
	h.order = append(h.order, bot.ID)
	h.laneWG.Add(1)
	go h.runLane(lane)
}
func (h *Hub) emitStatus(lane *botLane) {
	lane.statusEmitMu.Lock()
	defer lane.statusEmitMu.Unlock()
	h.lanesMu.RLock()
	snap := h.snapshotLaneLocked(lane)
	h.lanesMu.RUnlock()
	st := h.buildBotStatus(snap)
	h.broadcast(Event{Type: "bot_status", BotID: st.ID, Payload: st})
}
func (h *Hub) drainQueuedLaneJobs(lane *botLane) {
	h.drainQueuedLaneJobsWithErr(lane, ErrHubClosed)
}
func (h *Hub) drainQueuedLaneJobsWithErr(lane *botLane, drainErr error) {
	lane.queueMu.Lock()
	rem := lane.pendingJobs
	lane.pendingJobs = nil
	lane.queued.Store(0)
	if !errors.Is(drainErr, ErrHubClosed) {
		lane.queueHeld.Store(false)
	}
	botID := lane.bot.ID
	lane.queueMu.Unlock()
	for _, qJob := range rem {
		job := qJob.job
		if !isSyntheticCompactSource(job.opts) && lane.slots != nil {
			select {
			case <-lane.slots:
			default:
			}
		}
		if isSyntheticCompactSource(job.opts) {
			lane.autoCompactQueued.Store(false)
		}
		if qJob.persisted && h.store != nil && !errors.Is(drainErr, ErrHubClosed) {
			_, _, _ = h.store.DeletePendingDelivery(state.DeliveryTargetBot, botID, qJob.id)
		}
		if job.respCh != nil {
			job.respCh <- turnResponse{err: drainErr}
		}
	}
}
func (h *Hub) runLane(lane *botLane) {
	defer func() {
		h.drainQueuedLaneJobs(lane)
		close(lane.stopped)
		h.laneWG.Done()
	}()
	for {
		select {
		case <-lane.stopCh:
			return
		default:
		}
		lane.queueMu.Lock()
		var qJob *queuedBotJob
		if len(lane.pendingJobs) > 0 && (!lane.queueHeld.Load() || lane.pendingJobs[0].job.attachRunID != "" || lane.pendingJobs[0].job.recoveryCount > 0) {
			qJob = lane.popNextQueuedLocked()
		}
		lane.queueMu.Unlock()
		if qJob == nil {
			select {
			case <-lane.stopCh:
				return
			case <-lane.wakeCh:
				continue
			}
		}
		job := qJob.job
		isSynthCompact := isSyntheticCompactSource(job.opts)
		if !isSynthCompact && lane.slots != nil {
			select {
			case <-lane.slots:
			default:
			}
		}
		if isSynthCompact {
			lane.autoCompactQueued.Store(false)
		} else {
			h.cancelPreExpiryWarmTimer(lane, "new_user_turn")
			h.cancelIdleCompactTimer(lane, "new_user_turn")
		}
		baseCtx := job.ctx
		if baseCtx == nil {
			baseCtx = h.TurnContext()
		}
		ctx, cancel := context.WithCancelCause(baseCtx)
		lane.cancelMu.Lock()
		select {
		case <-lane.stopCh:
			lane.cancelMu.Unlock()
			cancel(errTurnHubShutdown)
			if job.respCh != nil {
				job.respCh <- turnResponse{err: ErrHubClosed}
			}
			return
		default:
			lane.cancel = cancel
		}
		lane.cancelMu.Unlock()
		h.lanesMu.RLock()
		bot := lane.bot
		h.lanesMu.RUnlock()
		if qJob.persisted && h.store != nil {
			_, _, _ = h.store.ClaimDeliveryByID(state.DeliveryTargetBot, bot.ID, qJob.id, 1)
		}
		if !qJob.msgPersisted && !isSynthCompact {
			userMsg, sessID, internalWakeup := h.persistUserMessageForTurn(bot.ID, bot, job.prompt, qJob.media, job.opts, "", 0)
			if job.queuedSessionID == "" {
				job.queuedSessionID = sessID
			}
			if !internalWakeup {
				job.userMsgID, job.queuedTurn = userMsg.ID, userMsg.Turn
			}
			qJob.msgPersisted = true
		}
		lane.stopRequested.Store(false)
		if isSynthCompact {
			lane.compacting.Store(true)
		}
		h.ClearRemoteLiveBot(bot.ID)
		lane.busy.Store(true)
		h.emitStatus(lane)
		h.notifyDrainState()
		res, err := h.executeTurn(ctx, lane, bot, job.prompt, job.attachments, job.opts, job.userMsgID, job.queuedSessionID, job.queuedTurn, job.queuedHarness, job.autoCompactBeforeTokens, turnRecoveryMeta{overridePrompt: job.overridePrompt, attachRunID: job.attachRunID, inFlightRunID: job.inFlightRunID, recoveryCount: job.recoveryCount, restoredScopedTokenHash: job.restoredScopedTokenHash, restoredMeta: job.restoredMeta, restoredTurnStart: job.restoredTurnStart, autoCompactDeadline: job.autoCompactDeadline, autoCompactExpectedTurn: job.autoCompactExpectedTurn})
		if job.onTurnDone != nil {
			job.onTurnDone()
		}
		lane.cancelMu.Lock()
		lane.cancel = nil
		lane.cancelMu.Unlock()
		cancel(nil)
		lane.busy.Store(false)
		h.onBotTurnFinished(bot.ID, job.queuedSessionID, err)
		if isSynthCompact {
			lane.compacting.Store(false)
		}
		if qJob.persisted && h.store != nil {
			if detachedOrRecoverable := errors.Is(err, runnerd.ErrRunDetached) || (errors.Is(context.Cause(ctx), errTurnHubShutdown) && h.shouldAutoRecoverShutdown(isSynthCompact, isSlashPrompt(job.prompt), job.recoveryCount)); detachedOrRecoverable {
				_ = h.store.AckDeliveryByID(qJob.id)
			} else if errors.Is(context.Cause(ctx), errTurnHubShutdown) {
				_ = h.store.ReleaseDeliveryByID(qJob.id)
			} else {
				_ = h.store.AckDeliveryByID(qJob.id)
			}
		}
		h.flushPendingReload(bot.Harness)
		h.emitStatus(lane)
		h.notifyDrainState()
		if job.respCh != nil {
			job.respCh <- turnResponse{res: res, err: err}
		}
	}
}
func (h *Hub) platformInstructionsPath() string {
	h.lanesMu.RLock()
	sharedDir := h.cfg.SharedDir
	h.lanesMu.RUnlock()
	if sharedDir == "" {
		return ""
	}
	return filepath.Join(sharedDir, config.PlatformInstructionsFilename)
}
func (h *Hub) buildTurnPrompt(bot config.BotConfig, prompt string, isFirstTurn bool, platPath string, pendingReceipts []state.RoutineRun, memorySnapshot string) string {
	return h.buildTurnPromptForSession(context.Background(), bot, prompt, isFirstTurn, "", platPath, pendingReceipts, nil, memorySnapshot)
}
func (h *Hub) buildTurnPromptWithTasks(bot config.BotConfig, prompt string, isFirstTurn bool, platPath string, pendingReceipts []state.RoutineRun, pendingTasks []state.BotTask, memorySnapshot string) string {
	return h.buildTurnPromptForSession(context.Background(), bot, prompt, isFirstTurn, "", platPath, pendingReceipts, pendingTasks, memorySnapshot)
}
func (h *Hub) buildTurnPromptForSession(ctx context.Context, bot config.BotConfig, prompt string, isFirstTurn bool, excludeMsgID string, platPath string, pendingReceipts []state.RoutineRun, pendingTasks []state.BotTask, memorySnapshot string) string {
	return h.buildTurnPromptForSessionWithMetrics(ctx, bot, prompt, isFirstTurn, excludeMsgID, platPath, pendingReceipts, pendingTasks, memorySnapshot, nil)
}
func (h *Hub) buildTurnPromptForSessionWithMetrics(ctx context.Context, bot config.BotConfig, prompt string, isFirstTurn bool, excludeMsgID string, platPath string, pendingReceipts []state.RoutineRun, pendingTasks []state.BotTask, memorySnapshot string, metrics *turnBuildMetrics, volatileParts ...string) string {
	if strings.HasPrefix(strings.TrimSpace(prompt), "/") {
		return prompt
	}
	var prefixParts []string
	if isFirstTurn {
		if strings.TrimSpace(memorySnapshot) != "" {
			prefixParts = append(prefixParts, strings.TrimSpace(memorySnapshot))
		}
		if projCtx := strings.TrimSpace(h.BuildBotProjectsContext(bot.ID)); projCtx != "" {
			prefixParts = append(prefixParts, projCtx)
		}
		if h.store != nil {
			h.lanesMu.RLock()
			sc := bot.EffectiveSessionContext(h.cfg)
			h.lanesMu.RUnlock()
			recentLimit := sc.EffectiveRecentMessages()
			prev, hasPrev := h.store.LatestArchivedSession(bot.ID)
			allowRecentSeed := !hasPrev || prev.Status == "cache_rotated" || prev.Status == "harness_changed" || prev.Status == "model_switched" || prev.Status == "compacted"
			var recentMsgs []state.ChatMessage
			if recentLimit > 0 && allowRecentSeed {
				recentMsgs = h.loadRecentSeedMessages(bot.ID, recentLimit, excludeMsgID)
			}
			if activeBlocks, bErr := h.store.ListCompactionBlocks(bot.ID, true, 16); bErr == nil && len(activeBlocks) > 0 {
				if formattedBlocks := FormatCompactedBlocks(activeBlocks, maxCompactedBlocksPromptRunes); formattedBlocks != "" {
					prefixParts = append(prefixParts, formattedBlocks)
				}
			}
			if strings.ToLower(strings.TrimSpace(bot.Harness)) == "opencode" {
				prefixParts = append(prefixParts, pebbleCompactionSystemDoctrine)
			}
			if hasPrev {
				details := []string{fmt.Sprintf("%d turns", prev.TurnCount), "status=" + prev.Status}
				if prev.LastError != "" {
					details = append(details, fmt.Sprintf("lastError=%q", firstLineSummary(prev.LastError, 120)))
				}
				if handoffBlock := formatHandoffNoteBlock(prev.HandoffNote); len(recentMsgs) > 0 {
					prefixParts = append(prefixParts, fmt.Sprintf("[System Note: New session started. Previous session %s (%s) is archived. Recent messages are seeded below; use search_history to search older history. Use recall_session if you need prior context.]", prev.ID, strings.Join(details, ", ")))
					if handoffBlock != "" {
						prefixParts = append(prefixParts, handoffBlock)
					}
					var anchorFirst *state.ChatMessage
					totalBefore := 0
					if prev.Status == "cache_rotated" || prev.Status == "harness_changed" || prev.Status == "model_switched" || prev.Status == "compacted" {
						if firstMsg, ok, fErr := h.store.FirstSessionUserMessage(prev.ID, excludeMsgID); fErr == nil && ok {
							anchorFirst = &firstMsg
						}
						totalBefore, _ = h.store.CountSessionContextMessagesBefore(prev.ID, excludeMsgID)
					}
					if block, _ := selectAndFormatHandoffWindow(handoffWindowOpts{Header: "[Recent conversation window]", SessionID: prev.ID, AnchorFirst: anchorFirst, Messages: recentMsgs, TotalBefore: totalBefore, MaxChars: sc.EffectiveSeedMaxChars()}); block != "" {
						prefixParts = append(prefixParts, block)
					}
				} else {
					prefixParts = append(prefixParts, fmt.Sprintf("[System Note: New session started. Previous session %s (%s) is archived. Use search_history to search older history. Use recall_session if you need prior context.]", prev.ID, strings.Join(details, ", ")))
					if handoffBlock != "" {
						prefixParts = append(prefixParts, handoffBlock)
					}
				}
				if prev.Status == "cache_rotated" || prev.Status == "harness_changed" || prev.Status == "model_switched" || prev.Status == "compacted" {
					var since time.Time
					if t, ok := parseTimestamp(prev.CreatedAt); ok {
						since = t
					}
					cfStart := h.now()
					wsNote := h.botChangedFilesNote(ctx, bot, since, false)
					if metrics != nil {
						metrics.changedFilesDur += h.now().Sub(cfStart)
					}
					if strings.TrimSpace(wsNote) != "" {
						prefixParts = append(prefixParts, strings.TrimSpace(wsNote))
					}
					if preRecall := h.buildSemanticPreRecallBlock(ctx, bot.ID, prompt, recentMsgs); preRecall != "" {
						if metrics != nil {
							metrics.semanticRecall = true
						}
						prefixParts = append(prefixParts, preRecall)
					}
				}
			} else if len(recentMsgs) > 0 {
				prefixParts = append(prefixParts, "[System Note: Cross-host session handoff — fresh runtime session seeded with recent conversation. Search older history with search_history and expand sessions with recall_session.]")
				if block, _ := selectAndFormatHandoffWindow(handoffWindowOpts{Header: "[Recent conversation window]", Messages: recentMsgs, MaxChars: sc.EffectiveSeedMaxChars()}); block != "" {
					prefixParts = append(prefixParts, block)
				}
			}
		}
	}
	if len(pendingReceipts) > 0 {
		prefixParts = append(prefixParts, formatRoutineReceiptsPrefix(pendingReceipts))
	}
	if len(pendingTasks) > 0 {
		prefixParts = append(prefixParts, formatTaskReceiptsPrefix(pendingTasks))
	}
	for _, vp := range volatileParts {
		if trimmed := strings.TrimSpace(vp); trimmed != "" {
			prefixParts = append(prefixParts, trimmed)
		}
	}
	if len(prefixParts) == 0 {
		return prompt
	}
	return strings.Join(prefixParts, "\n\n") + "\n\n" + prompt
}
func (h *Hub) buildSemanticPreRecallBlock(ctx context.Context, botID, prompt string, recentMsgs []state.ChatMessage) string {
	if h == nil || h.memory == nil || !h.memory.EmbeddingReady() {
		return ""
	}
	trimmed := strings.TrimSpace(prompt)
	if utf8.RuneCountInString(trimmed) < 12 {
		return ""
	}
	excludeIDs := make(map[string]struct{}, len(recentMsgs))
	for _, m := range recentMsgs {
		if m.ID != "" {
			excludeIDs[m.ID] = struct{}{}
		}
	}
	searchCtx, cancel := context.WithTimeout(ctx, 120*time.Millisecond)
	defer cancel()
	hits, err := h.memory.SearchHistoryVector(searchCtx, memory.SessionVectorSearchOpts{Query: trimmed, BotID: botID, ExcludeMsgIDs: excludeIDs, Limit: 3, MinScore: memory.PreRecallMinScore()})
	if err != nil || len(hits) == 0 {
		return ""
	}
	lines := make([]string, 0, len(hits)+1)
	lines = append(lines, "[Related earlier history — auto-matched for this prompt; call recall_session(messageId=...) for full context]")
	for _, hit := range hits {
		ts := ""
		if parsed, ok := parseTimestamp(hit.CreatedAt); ok {
			ts = "[" + parsed.In(time.Local).Format("01-02 15:04") + "] "
		}
		lines = append(lines, fmt.Sprintf("- %s%s (session=%s, id=%s, score=%.2f)", ts, firstLineSummary(hit.Excerpt, 160), hit.SessionID, hit.MessageID, hit.Score))
	}
	return strings.Join(lines, "\n")
}
func isShortFollowUpPrompt(prompt string) bool {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" || strings.HasPrefix(trimmed, "/") {
		return false
	}
	return utf8.RuneCountInString(trimmed) <= 24
}

const (
	seedMessageMaxRunes     = 2500
	maxHandoffNoteSeedRunes = 4000
)

func formatHandoffNoteBlock(note string) string {
	note = strings.TrimSpace(note)
	if note == "" {
		return ""
	}
	truncated, body := utf8.RuneCountInString(note) > maxHandoffNoteSeedRunes, truncateRunes(note, maxHandoffNoteSeedRunes)
	if truncated {
		body += "\n[Handoff note truncated; use recall_session if you need full prior context.]"
	}
	return "[Previous session handoff note]\n" + body
}
func (h *Hub) loadRecentSeedMessages(botID string, limit int, excludeMsgID string) []state.ChatMessage {
	if h.store == nil || limit <= 0 {
		return nil
	}
	raw, err := h.store.RecentContextMessagesBefore(botID, limit, excludeMsgID)
	if err != nil || len(raw) == 0 {
		return nil
	}
	out := make([]state.ChatMessage, 0, len(raw))
	for _, m := range raw {
		if excludeMsgID != "" && m.ID == excludeMsgID {
			continue
		}
		out = append(out, m)
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}
func formatSeedMessageLine(m state.ChatMessage) string {
	var ts string
	if parsed, ok := parseTimestamp(m.CreatedAt); ok {
		ts = parsed.In(time.Local).Format("01-02 15:04")
	}
	speaker := m.Role
	switch m.Role {
	case "agent_reply":
		speaker = "assistant"
	case "bot_in":
		if m.From != "" {
			speaker = m.From
		}
	case "bot_out":
		if m.To != "" {
			speaker = "assistant->" + m.To
		}
	}
	toolsSuffix := ""
	if summary := formatCompactToolSummary(m.Tools); summary != "" {
		toolsSuffix = " [tools: " + summary + "]"
	}
	text := collapseLargeFencedBlocksForSeed(strings.TrimSpace(m.Text), seedFencedBlockMaxRunes)
	if strings.HasPrefix(strings.TrimSpace(m.From), "routine:") {
		text = compactRoutineTextForContext(text)
	} else {
		text = truncateRunes(text, seedMessageMaxRunes)
	}
	if ts != "" {
		return fmt.Sprintf("- [%s] %s%s: %s", ts, speaker, toolsSuffix, text)
	}
	return fmt.Sprintf("- %s%s: %s", speaker, toolsSuffix, text)
}

const (
	seedFencedBlockMaxRunes = 320
	seedToolLabelMaxRunes   = 48
	seedToolsMaxRunes       = 160
)

func collapseASCIIWhitespace(s string) string {
	s = strings.TrimSpace(s)
	needsCollapse := false
	prevSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' {
			if prevSpace {
				needsCollapse = true
				break
			}
			prevSpace = true
		} else if c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' || c >= 0x80 {
			// Non-ASCII whitespace requires strings.Fields for exact parity.
			needsCollapse = true
			break
		} else {
			prevSpace = false
		}
	}
	if needsCollapse {
		return strings.Join(strings.Fields(s), " ")
	}
	return s
}

func decimalDigitCount(n int) int {
	if n < 10 {
		return 1
	}
	if n < 100 {
		return 2
	}
	if n < 1000 {
		return 3
	}
	digits := 4
	for v := n / 10000; v > 0; v /= 10 {
		digits++
	}
	return digits
}

func writePlusSuffix(out *strings.Builder, n int) {
	var buf [20]byte
	out.WriteString(", +")
	out.Write(strconv.AppendInt(buf[:0], int64(n), 10))
}

func formatCompactToolSummary(tools []string) string {
	if len(tools) == 0 {
		return ""
	}
	labels := make([]string, 0, len(tools))
	seen := make(map[string]struct{}, len(tools))
	for _, raw := range tools {
		collapsed := collapseASCIIWhitespace(raw)
		if collapsed == "" {
			continue
		}
		label := truncateRunes(collapsed, seedToolLabelMaxRunes)
		if _, dup := seen[label]; dup {
			continue
		}
		seen[label] = struct{}{}
		labels = append(labels, label)
	}
	if len(labels) == 0 {
		return ""
	}
	var out strings.Builder
	used := 0
	included := 0
	for i, label := range labels {
		remainingAfter := len(labels) - i - 1
		sep := ""
		if included > 0 {
			sep = ", "
		}
		// Reserve space for potential ", +N" suffix if more labels follow.
		reserve := 0
		if remainingAfter > 0 {
			reserve = 3 + decimalDigitCount(remainingAfter)
		}
		need := len(sep) + utf8.RuneCountInString(label)
		if included > 0 && used+need+reserve > seedToolsMaxRunes {
			writePlusSuffix(&out, len(labels)-included)
			return out.String()
		}
		if included == 0 && need+reserve > seedToolsMaxRunes {
			budget := seedToolsMaxRunes - reserve
			if budget < 1 {
				budget = seedToolsMaxRunes
			}
			out.WriteString(truncateRunes(label, budget))
			included++
			if remainingAfter > 0 {
				writePlusSuffix(&out, remainingAfter)
			}
			return out.String()
		}
		out.WriteString(sep)
		out.WriteString(label)
		used += need
		included++
	}
	return out.String()
}

func collapseLargeFencedBlocksForSeed(s string, maxBlockRunes int) string {
	if maxBlockRunes <= 0 || !strings.Contains(s, "```") {
		return s
	}
	var out strings.Builder
	rest := s
	for {
		start := strings.Index(rest, "```")
		if start < 0 {
			out.WriteString(rest)
			break
		}
		out.WriteString(rest[:start])
		afterStart := rest[start+3:]
		nl := strings.IndexByte(afterStart, '\n')
		if nl < 0 {
			out.WriteString(rest[start:])
			break
		}
		lang := strings.TrimSpace(afterStart[:nl])
		body := afterStart[nl+1:]
		end := strings.Index(body, "```")
		if end < 0 {
			out.WriteString(rest[start:])
			break
		}
		blockContent := body[:end]
		if n := utf8.RuneCountInString(blockContent); n > maxBlockRunes {
			if lang != "" {
				fmt.Fprintf(&out, "```%s\n[omitted %d chars of output]\n```", lang, n)
			} else {
				fmt.Fprintf(&out, "```\n[omitted %d chars of output]\n```", n)
			}
		} else {
			out.WriteString(rest[start : start+3+nl+1+end+3])
		}
		rest = body[end+3:]
	}
	return out.String()
}
func formatRecentSeedMessages(msgs []state.ChatMessage, maxChars int) string {
	block, _ := formatRecentSeedMessagesWithCount(msgs, maxChars)
	return block
}
func formatRecentSeedMessagesWithCount(msgs []state.ChatMessage, maxChars int) (string, int) {
	return formatSeedWindowWithCount("[Recent conversation window]", msgs, maxChars)
}
func formatSeedWindowWithCount(header string, msgs []state.ChatMessage, maxChars int) (string, int) {
	if len(msgs) == 0 {
		return "", 0
	}
	if maxChars <= 0 {
		maxChars = config.DefaultSessionSeedMaxChars
	}
	budget := maxChars - utf8.RuneCountInString(header) - 1
	if budget <= 0 {
		return "", 0
	}
	var keptRev []string
	used := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		line := formatSeedMessageLine(msgs[i])
		need := utf8.RuneCountInString(line)
		if len(keptRev) > 0 {
			need++
		}
		if used+need > budget {
			if len(keptRev) == 0 {
				keptRev = append(keptRev, truncateRunes(line, budget))
			}
			break
		}
		keptRev = append(keptRev, line)
		used += need
	}
	if len(keptRev) == 0 {
		return "", 0
	}
	lines := make([]string, 0, len(keptRev)+1)
	lines = append(lines, header)
	for i := len(keptRev) - 1; i >= 0; i-- {
		lines = append(lines, keptRev[i])
	}
	return strings.Join(lines, "\n"), len(keptRev)
}

type harnessHandoffKind int

const (
	handoffNone harnessHandoffKind = iota
	handoffDelta
	handoffSeed
)

func (k harnessHandoffKind) String() string {
	switch k {
	case handoffDelta:
		return "delta"
	case handoffSeed:
		return "seed"
	default:
		return "none"
	}
}

func parseHandoffKind(raw string) harnessHandoffKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "delta":
		return handoffDelta
	case "seed":
		return handoffSeed
	default:
		return handoffNone
	}
}

func handoffKindMetaValue(k harnessHandoffKind) string {
	if k == handoffNone {
		return ""
	}
	return k.String()
}

type turnBuildMetrics struct {
	memorySnapshot        bool
	terminal              bool
	projectsDelta         bool
	focusedProject        bool
	focusedProjectCleared bool
	receipts              bool
	tasks                 bool
	semanticRecall        bool
	changedFilesDur       time.Duration
	// MCP + Skill control telemetry (metrics only; never mutates prompt or cache key).
	sysAppendBytes      int
	toolSchemaEstTokens int
	loadedSkillNames    []string
	discoverProxyCalls  int64
	docSearchCalls      int64
}

func (m *turnBuildMetrics) prefixFlagsString() string {
	if m == nil {
		return ""
	}
	var flags []string
	if m.memorySnapshot {
		flags = append(flags, "memory_snapshot")
	}
	if m.terminal {
		flags = append(flags, "terminal")
	}
	if m.projectsDelta {
		flags = append(flags, "projects_delta")
	}
	if m.focusedProject {
		flags = append(flags, "focused_project")
	}
	if m.focusedProjectCleared {
		flags = append(flags, "focused_project_cleared")
	}
	if m.receipts {
		flags = append(flags, "receipts")
	}
	if m.tasks {
		flags = append(flags, "tasks")
	}
	if m.semanticRecall {
		flags = append(flags, "semantic_recall")
	}
	return strings.Join(flags, ",")
}

func isUnexpectedColdReason(r state.ColdReason) bool {
	switch state.NormalizeColdReason(string(r)) {
	case state.ColdReasonProviderTTLExpired,
		state.ColdReasonPoolEnvDigestChanged,
		state.ColdReasonProcIdleReaped,
		state.ColdReasonResumeFailedFallback,
		state.ColdReasonMissingRuntimeSession:
		return true
	default:
		return false
	}
}

const (
	workspaceGitStatusTimeout       = 2 * time.Second
	workspaceModifiedMaxFiles       = 30
	workspaceWalkMaxDepth           = 4
	workspaceWalkMaxEntries         = 500
	workspaceGitStatusCacheTTL      = 3 * time.Second
	workspaceGitStatusCacheMax      = 128
	workspaceChangedParallelWorkers = 8
)

var workspaceMtimeSkipDirs = map[string]bool{".git": true, ".agents": true, ".claude": true, ".opencode": true, ".pebble": true, ".venv": true, ".cache": true, "memory": true, "state": true, "venv": true, "vendor": true, "node_modules": true, "dist": true, "build": true, "target": true, "__pycache__": true}

func isInternalWorkspaceNoisePath(relPath string) bool {
	p := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(relPath)), "./")
	if p == "" {
		return true
	}
	base := p[strings.LastIndexByte(p, '/')+1:]
	if strings.EqualFold(base, ".ds_store") || (len(base) >= 4 && strings.EqualFold(base[len(base)-4:], ".pyc")) {
		return true
	}
	for rem := p; rem != ""; {
		seg, next, found := strings.Cut(rem, "/")
		switch seg {
		case ".agents", ".pebble", "memory", "state", "__pycache__":
			return true
		}
		if !found {
			break
		}
		rem = next
	}
	return false
}

type gitWorkspaceStatKey struct {
	dirMtime   int64
	dirSize    int64
	headMtime  int64
	headSize   int64
	indexMtime int64
	indexSize  int64
}

type gitWorkspaceStatusCacheEntry struct {
	statKey    gitWorkspaceStatKey
	entries    []string
	paths      []string
	computedAt time.Time
}

type gitWorkspaceStatusFlight struct {
	done    chan struct{}
	entries []string
	paths   []string
}

var (
	wsGitStatusCacheMu      sync.RWMutex
	wsGitStatusCache        = make(map[string]gitWorkspaceStatusCacheEntry)
	wsGitStatusFlightMu     sync.Mutex
	wsGitStatusFlights      = make(map[string]*gitWorkspaceStatusFlight)
	wsGitStatusCacheTTLTest atomic.Int64 // 0 means use workspaceGitStatusCacheTTL
)

func effectiveWorkspaceGitStatusCacheTTL() time.Duration {
	if v := wsGitStatusCacheTTLTest.Load(); v > 0 {
		return time.Duration(v)
	}
	return workspaceGitStatusCacheTTL
}

func invalidateWorkspaceGitStatusCache(workspace string) {
	clean := strings.TrimSpace(workspace)
	wsGitStatusCacheMu.Lock()
	if clean == "" {
		clear(wsGitStatusCache)
	} else {
		if abs, err := filepath.Abs(clean); err == nil {
			delete(wsGitStatusCache, abs)
		}
		delete(wsGitStatusCache, clean)
	}
	wsGitStatusCacheMu.Unlock()
}

func findGitDirForWorkspace(absDir string) (string, bool) {
	cur := absDir
	for {
		dotGit := filepath.Join(cur, ".git")
		fi, err := os.Stat(dotGit)
		if err == nil {
			if fi.IsDir() {
				return dotGit, true
			}
			raw, rerr := os.ReadFile(dotGit)
			if rerr != nil {
				return "", false
			}
			line := strings.TrimSpace(string(raw))
			if !strings.HasPrefix(line, "gitdir:") {
				return "", false
			}
			target := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
			if target == "" {
				return "", false
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(cur, target)
			}
			return filepath.Clean(target), true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		cur = parent
	}
}

func statWorkspaceGitKey(absDir, gitDir string) gitWorkspaceStatKey {
	var k gitWorkspaceStatKey
	if fi, err := os.Stat(absDir); err == nil {
		k.dirMtime, k.dirSize = fi.ModTime().UnixNano(), fi.Size()
	}
	if fi, err := os.Stat(filepath.Join(gitDir, "HEAD")); err == nil {
		k.headMtime, k.headSize = fi.ModTime().UnixNano(), fi.Size()
	}
	if fi, err := os.Stat(filepath.Join(gitDir, "index")); err == nil {
		k.indexMtime, k.indexSize = fi.ModTime().UnixNano(), fi.Size()
	}
	return k
}

func cloneStrings(src []string) []string {
	if len(src) == 0 {
		return nil
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}

func gitChangedWorkspaceFilesUncached(ctx context.Context, workspace string) (entries []string, paths []string) {
	if ctx == nil {
		ctx = context.Background()
	}
	gitCtx, cancel := context.WithTimeout(ctx, workspaceGitStatusTimeout)
	defer cancel()
	cmd := exec.CommandContext(gitCtx, "git", "-C", workspace, "-c", "status.relativePaths=true", "status", "--short", "--untracked-files=normal", "--", ".")
	procutil.HideWindowNoConsole(cmd)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil, nil
	}
	for _, rawLine := range strings.Split(string(out), "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if len(line) < 4 {
			continue
		}
		status, pathPart := strings.TrimSpace(line[:2]), strings.TrimSpace(line[3:])
		if idx := strings.LastIndex(pathPart, " -> "); idx >= 0 {
			pathPart = strings.TrimSpace(pathPart[idx+4:])
		}
		pathPart = strings.Trim(pathPart, `"`)
		pathPart = filepath.ToSlash(pathPart)
		if pathPart == "" || isInternalWorkspaceNoisePath(pathPart) {
			continue
		}
		entry := pathPart
		if status != "" {
			entry = status + " " + pathPart
		}
		entries, paths = append(entries, entry), append(paths, pathPart)
	}
	return entries, paths
}

func gitChangedWorkspaceFiles(ctx context.Context, workspace string) (entries []string, paths []string) {
	if ctx == nil {
		ctx = context.Background()
	}
	absDir := strings.TrimSpace(workspace)
	if absDir == "" {
		return nil, nil
	}
	if a, err := filepath.Abs(absDir); err == nil {
		absDir = a
	}
	gitDir, isGit := findGitDirForWorkspace(absDir)
	if !isGit {
		return nil, nil
	}
	statKey := statWorkspaceGitKey(absDir, gitDir)
	ttl := effectiveWorkspaceGitStatusCacheTTL()
	now := time.Now()
	wsGitStatusCacheMu.RLock()
	if cached, ok := wsGitStatusCache[absDir]; ok && cached.statKey == statKey && now.Sub(cached.computedAt) < ttl {
		e, p := cloneStrings(cached.entries), cloneStrings(cached.paths)
		wsGitStatusCacheMu.RUnlock()
		return e, p
	}
	wsGitStatusCacheMu.RUnlock()

	wsGitStatusFlightMu.Lock()
	if flight, inFlight := wsGitStatusFlights[absDir]; inFlight {
		wsGitStatusFlightMu.Unlock()
		select {
		case <-flight.done:
			return cloneStrings(flight.entries), cloneStrings(flight.paths)
		case <-ctx.Done():
			return nil, nil
		}
	}
	flight := &gitWorkspaceStatusFlight{done: make(chan struct{})}
	wsGitStatusFlights[absDir] = flight
	wsGitStatusFlightMu.Unlock()

	e, p := gitChangedWorkspaceFilesUncached(ctx, absDir)
	computedAt := time.Now()

	if ctx == nil || ctx.Err() == nil {
		wsGitStatusCacheMu.Lock()
		if len(wsGitStatusCache) >= workspaceGitStatusCacheMax {
			clear(wsGitStatusCache)
		}
		wsGitStatusCache[absDir] = gitWorkspaceStatusCacheEntry{
			statKey:    statKey,
			entries:    e,
			paths:      p,
			computedAt: computedAt,
		}
		wsGitStatusCacheMu.Unlock()
	}

	wsGitStatusFlightMu.Lock()
	flight.entries, flight.paths = e, p
	delete(wsGitStatusFlights, absDir)
	close(flight.done)
	wsGitStatusFlightMu.Unlock()
	return cloneStrings(e), cloneStrings(p)
}
func mtimeModifiedWorkspaceFiles(workspace string, since time.Time) []string {
	if since.IsZero() {
		return nil
	}
	var modified []string
	inspected := 0
	_ = filepath.WalkDir(
		workspace,
		func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if p == workspace {
				return nil
			}
			inspected++
			if inspected > workspaceWalkMaxEntries {
				return fs.SkipAll
			}
			rel, relErr := filepath.Rel(workspace, p)
			if relErr != nil || rel == "." {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			if d.IsDir() {
				if workspaceMtimeSkipDirs[d.Name()] {
					return filepath.SkipDir
				}
				if strings.Count(relSlash, "/") >= workspaceWalkMaxDepth {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			info, infoErr := d.Info()
			if infoErr != nil {
				return nil
			}
			if isInternalWorkspaceNoisePath(relSlash) {
				return nil
			}
			if info.ModTime().After(since) {
				modified = append(modified, relSlash)
			}
			return nil
		},
	)
	sort.Strings(modified)
	return modified
}
func workspaceChangedFilesNote(ctx context.Context, workspace string, since time.Time, forResume bool) string {
	workspace = strings.TrimSpace(workspace)
	if workspace == "" {
		return ""
	}
	if info, err := os.Stat(workspace); err != nil || !info.IsDir() {
		return ""
	}
	var entries []string
	seenPaths := make(map[string]struct{})
	if gitEntries, gitPaths := gitChangedWorkspaceFiles(ctx, workspace); len(gitEntries) > 0 {
		for i, entry := range gitEntries {
			entries = append(entries, entry)
			if i < len(gitPaths) && gitPaths[i] != "" {
				seenPaths[gitPaths[i]] = struct{}{}
			}
		}
	}
	if !since.IsZero() {
		for _, rel := range mtimeModifiedWorkspaceFiles(workspace, since) {
			if _, dup := seenPaths[rel]; dup {
				continue
			}
			seenPaths[rel] = struct{}{}
			entries = append(entries, rel)
		}
	}
	if len(entries) == 0 {
		return ""
	}
	omitted := 0
	if len(entries) > workspaceModifiedMaxFiles {
		omitted, entries = len(entries)-workspaceModifiedMaxFiles, entries[:workspaceModifiedMaxFiles]
	}
	header := "[Workspace modified files]"
	if forResume {
		header = "[Workspace files modified since your last turn — re-read before editing or assuming prior contents]"
	}
	lines := make([]string, 0, len(entries)+2)
	lines = append(lines, header)
	for _, e := range entries {
		lines = append(lines, "- "+e)
	}
	if omitted > 0 {
		lines = append(lines, fmt.Sprintf("- ... and %d more files", omitted))
	}
	return strings.Join(lines, "\n")
}
func (h *Hub) botChangedFilesNote(ctx context.Context, bot config.BotConfig, since time.Time, forResume bool) string {
	if ctx == nil {
		ctx = context.Background()
	}
	type scanTarget struct {
		projID string // empty for bot.Workspace
		dir    string
	}
	seenDirs := make(map[string]struct{})
	workspace := strings.TrimSpace(bot.Workspace)
	hasBotWS := false
	var targets []scanTarget
	if workspace != "" {
		absWS := workspace
		if abs, err := filepath.Abs(workspace); err == nil {
			absWS = abs
		}
		seenDirs[absWS] = struct{}{}
		if info, err := os.Stat(workspace); err == nil && info.IsDir() {
			hasBotWS = true
			targets = append(targets, scanTarget{dir: workspace})
		}
	}
	if h != nil {
		localWorkspaces := h.snapshotLocalWorkspaces()
		sort.Slice(
			localWorkspaces,
			func(i, j int) bool {
				if localWorkspaces[i].ProjectID != localWorkspaces[j].ProjectID {
					return localWorkspaces[i].ProjectID < localWorkspaces[j].ProjectID
				}
				return localWorkspaces[i].Path < localWorkspaces[j].Path
			},
		)
		for _, ws := range localWorkspaces {
			projID, dir := strings.TrimSpace(ws.ProjectID), strings.TrimSpace(ws.Path)
			if projID == "" || dir == "" || !bot.CanAccessProject(projID) {
				continue
			}
			absDir := dir
			if a, err := filepath.Abs(dir); err == nil {
				absDir = a
			}
			if _, dup := seenDirs[absDir]; dup {
				continue
			}
			seenDirs[absDir] = struct{}{}
			if info, err := os.Stat(absDir); err != nil || !info.IsDir() {
				continue
			}
			targets = append(targets, scanTarget{projID: projID, dir: absDir})
		}
	}

	type scanResult struct {
		entries []string
		paths   []string
	}
	results := make([]scanResult, len(targets))
	var mtimeFiles []string

	needMtime := hasBotWS && !since.IsZero()
	if len(targets) == 1 && !needMtime {
		results[0].entries, results[0].paths = gitChangedWorkspaceFiles(ctx, targets[0].dir)
	} else if len(targets) > 0 || needMtime {
		var wg sync.WaitGroup
		if needMtime {
			wg.Add(1)
			go func() {
				defer wg.Done()
				mtimeFiles = mtimeModifiedWorkspaceFiles(workspace, since)
			}()
		}
		if len(targets) == 1 {
			results[0].entries, results[0].paths = gitChangedWorkspaceFiles(ctx, targets[0].dir)
		} else if len(targets) > 1 {
			workers := workspaceChangedParallelWorkers
			if len(targets) < workers {
				workers = len(targets)
			}
			jobs := make(chan int, len(targets))
			for i := range targets {
				jobs <- i
			}
			close(jobs)
			for w := 0; w < workers; w++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for idx := range jobs {
						results[idx].entries, results[idx].paths = gitChangedWorkspaceFiles(ctx, targets[idx].dir)
					}
				}()
			}
		}
		wg.Wait()
	}

	var entries []string
	seenPaths := make(map[string]struct{})
	startProjIdx := 0
	if hasBotWS {
		startProjIdx = 1
		for i, entry := range results[0].entries {
			entries = append(entries, entry)
			if i < len(results[0].paths) && results[0].paths[i] != "" {
				seenPaths[results[0].paths[i]] = struct{}{}
			}
		}
		for _, rel := range mtimeFiles {
			if _, dup := seenPaths[rel]; dup {
				continue
			}
			seenPaths[rel] = struct{}{}
			entries = append(entries, rel)
		}
	}
	for i := startProjIdx; i < len(targets); i++ {
		if len(results[i].entries) == 0 {
			continue
		}
		projID := targets[i].projID
		for _, entry := range results[i].entries {
			entries = append(entries, fmt.Sprintf("[project:%s] %s", projID, entry))
		}
	}
	if len(entries) == 0 {
		return ""
	}
	omitted := 0
	if len(entries) > workspaceModifiedMaxFiles {
		omitted, entries = len(entries)-workspaceModifiedMaxFiles, entries[:workspaceModifiedMaxFiles]
	}
	header := "[Workspace modified files]"
	if forResume {
		header = "[Workspace files modified since your last turn — re-read before editing or assuming prior contents]"
	}
	lines := make([]string, 0, len(entries)+2)
	lines = append(lines, header)
	for _, e := range entries {
		lines = append(lines, "- "+e)
	}
	if omitted > 0 {
		lines = append(lines, fmt.Sprintf("- ... and %d more files", omitted))
	}
	return strings.Join(lines, "\n")
}
func (h *Hub) buildDeltaHandoffPrompt(bot config.BotConfig, sessionID string, prompt string, deltaMsgs []state.ChatMessage, maxChars int, workspaceNote string, pendingReceipts []state.RoutineRun, pendingTasks []state.BotTask, volatileParts ...string) string {
	if strings.HasPrefix(strings.TrimSpace(prompt), "/") {
		return prompt
	}
	var prefixParts []string
	prefixParts = append(prefixParts, fmt.Sprintf("[System Note: Resuming your %s session on continuous logical session %s. Another harness handled the following turns since your last turn; catch up from this delta without repeating completed work.]", bot.Harness, sessionID))
	if block, _ := selectAndFormatHandoffWindow(handoffWindowOpts{Header: "[Delta conversation since your last turn]", SessionID: sessionID, Messages: deltaMsgs, MaxChars: maxChars}); block != "" {
		prefixParts = append(prefixParts, block)
	}
	if strings.TrimSpace(workspaceNote) != "" {
		prefixParts = append(prefixParts, strings.TrimSpace(workspaceNote))
	}
	if len(pendingReceipts) > 0 {
		prefixParts = append(prefixParts, formatRoutineReceiptsPrefix(pendingReceipts))
	}
	if len(pendingTasks) > 0 {
		prefixParts = append(prefixParts, formatTaskReceiptsPrefix(pendingTasks))
	}
	for _, vp := range volatileParts {
		if trimmed := strings.TrimSpace(vp); trimmed != "" {
			prefixParts = append(prefixParts, trimmed)
		}
	}
	return strings.Join(prefixParts, "\n\n") + "\n\n" + prompt
}
func (h *Hub) buildCrossHarnessSeedPrompt(bot config.BotConfig, sessionID string, prompt string, anchorFirst *state.ChatMessage, seedMsgs []state.ChatMessage, totalBefore int, maxChars int, workspaceNote string, platPath string, pendingReceipts []state.RoutineRun, pendingTasks []state.BotTask, memorySnapshot string, isModelSwitchOnly bool, volatileParts ...string) string {
	if strings.HasPrefix(strings.TrimSpace(prompt), "/") {
		return prompt
	}
	var prefixParts []string
	if strings.TrimSpace(memorySnapshot) != "" {
		prefixParts = append(prefixParts, strings.TrimSpace(memorySnapshot))
	}
	if projCtx := strings.TrimSpace(h.BuildBotProjectsContext(bot.ID)); projCtx != "" {
		prefixParts = append(prefixParts, projCtx)
	}
	if h.store != nil {
		if activeBlocks, bErr := h.store.ListCompactionBlocks(bot.ID, true, 16); bErr == nil && len(activeBlocks) > 0 {
			if formattedBlocks := FormatCompactedBlocks(activeBlocks, maxCompactedBlocksPromptRunes); formattedBlocks != "" {
				prefixParts = append(prefixParts, formattedBlocks)
			}
		}
	}
	if strings.ToLower(strings.TrimSpace(bot.Harness)) == "opencode" {
		prefixParts = append(prefixParts, pebbleCompactionSystemDoctrine)
	}
	if seedBlock, _ := selectAndFormatHandoffWindow(handoffWindowOpts{Header: "[Recent conversation window]", SessionID: sessionID, AnchorFirst: anchorFirst, Messages: seedMsgs, TotalBefore: totalBefore, MaxChars: maxChars}); isModelSwitchOnly {
		modelLabel := strings.TrimSpace(bot.Model)
		if modelLabel == "" {
			modelLabel = "default"
		}
		if seedBlock != "" {
			prefixParts = append(prefixParts, fmt.Sprintf("[System Note: Model switch handoff — continuing logical session %s on %s (model %s) in a fresh native session. Recent messages from this session are seeded below; use search_history or recall_session if you need earlier context.]", sessionID, bot.Harness, modelLabel))
			prefixParts = append(prefixParts, seedBlock)
		} else {
			prefixParts = append(prefixParts, fmt.Sprintf("[System Note: Model switch handoff — continuing logical session %s on %s (model %s) in a fresh native session. Use search_history or recall_session if you need earlier context.]", sessionID, bot.Harness, modelLabel))
		}
	} else if seedBlock != "" {
		prefixParts = append(prefixParts, fmt.Sprintf("[System Note: Cross-harness handoff — continuing logical session %s on %s in a fresh native session. Recent messages from this session are seeded below; use search_history or recall_session if you need earlier context.]", sessionID, bot.Harness))
		prefixParts = append(prefixParts, seedBlock)
	} else {
		prefixParts = append(prefixParts, fmt.Sprintf("[System Note: Cross-harness handoff — continuing logical session %s on %s in a fresh native session. Use search_history or recall_session if you need earlier context.]", sessionID, bot.Harness))
	}
	if strings.TrimSpace(workspaceNote) != "" {
		prefixParts = append(prefixParts, strings.TrimSpace(workspaceNote))
	}
	if len(pendingReceipts) > 0 {
		prefixParts = append(prefixParts, formatRoutineReceiptsPrefix(pendingReceipts))
	}
	if len(pendingTasks) > 0 {
		prefixParts = append(prefixParts, formatTaskReceiptsPrefix(pendingTasks))
	}
	for _, vp := range volatileParts {
		if trimmed := strings.TrimSpace(vp); trimmed != "" {
			prefixParts = append(prefixParts, trimmed)
		}
	}
	return strings.Join(prefixParts, "\n\n") + "\n\n" + prompt
}
func estimateColdResetSeedTokens(seedBlock, memSnapshot, prompt string) int {
	return estimateTextTokens(seedBlock) + estimateTextTokens(strings.TrimSpace(memSnapshot)) + estimateTextTokens(prompt)
}
func estimateTextTokens(s string) int {
	if s == "" {
		return 0
	}
	var asciiCount, nonASCIICount int
	for _, r := range s {
		if r < 0x80 {
			asciiCount++
		} else {
			nonASCIICount++
		}
	}
	est := float64(asciiCount)/3.6 + float64(nonASCIICount)*0.8
	return int(math.Ceil(est))
}
func harnessColdStartTokens(harnessKind string) int {
	switch strings.ToLower(strings.TrimSpace(harnessKind)) {
	case "pi", "dsh":
		return 7500
	case "opencode":
		return 9500
	case "claude":
		return 18000
	case "codex":
		return 12000
	case "agy":
		return 10000
	case "codebuddy", "qoder", "grok", "trae", "copilot", "kimi", "qwen", "minimax":
		return 12000
	default:
		return 10000
	}
}
func (h *Hub) estimateSeedTokens(bot config.BotConfig, sc *config.SessionContextConfig, memorySnapshot string, excludeMsgID string, currentPrompt string, platPath string, pendingReceipts []state.RoutineRun, pendingTasks []state.BotTask) (estTokens, seedMsgs, seedChars, memChars int) {
	base := 0
	if h.store != nil {
		base = h.store.EmpiricalColdStartBaseTokens(bot.ID, bot.Harness)
	}
	usedEmpiricalBase := base >= 3000
	if !usedEmpiricalBase {
		base = harnessColdStartTokens(bot.Harness)
		if bot.Workspace != "" {
			if raw, err := os.ReadFile(filepath.Join(bot.Workspace, "AGENTS.md")); err == nil && len(raw) > 0 {
				if len(raw) > 65536 {
					raw = raw[:65536]
				}
				base += estimateTextTokens(string(raw))
			}
		}
		if bot.Harness == "dsh" && platPath != "" {
			if raw, err := os.ReadFile(platPath); err == nil && len(raw) > 0 {
				base += estimateTextTokens(string(raw))
			}
		}
	}
	estTokens = base
	trimmedMem := strings.TrimSpace(memorySnapshot)
	memChars = utf8.RuneCountInString(trimmedMem)
	estTokens += estimateTextTokens(trimmedMem)
	if !usedEmpiricalBase {
		if projCtx := strings.TrimSpace(h.BuildBotProjectsContext(bot.ID)); projCtx != "" {
			estTokens += estimateTextTokens(projCtx)
		}
	}
	estTokens += estimateTextTokens(currentPrompt)
	if len(pendingReceipts) > 0 {
		estTokens += estimateTextTokens(formatRoutineReceiptsPrefix(pendingReceipts))
	}
	if len(pendingTasks) > 0 {
		estTokens += estimateTextTokens(formatTaskReceiptsPrefix(pendingTasks))
	}
	if h.store == nil || sc == nil {
		return estTokens, 0, 0, memChars
	}
	recentLimit := sc.EffectiveRecentMessages()
	if recentLimit <= 0 {
		return estTokens, 0, 0, memChars
	}
	msgs := h.loadRecentSeedMessages(bot.ID, recentLimit, excludeMsgID)
	if len(msgs) == 0 {
		return estTokens, 0, 0, memChars
	}
	preview, keptCount := formatRecentSeedMessagesWithCount(msgs, sc.EffectiveSeedMaxChars())
	seedMsgs = keptCount
	seedChars = utf8.RuneCountInString(preview)
	estTokens += estimateTextTokens(preview)
	return estTokens, seedMsgs, seedChars, memChars
}
func formatRoutineReceiptsPrefix(receipts []state.RoutineRun) string {
	var lines []string
	lines = append(lines, "[Background routine receipt — results from earlier background checks, for context only; no need to repeat]")
	for _, r := range receipts {
		name := r.RoutineName
		if name == "" {
			name = r.RoutineID
		}
		ts := r.FinishedAt
		if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			ts = parsed.In(time.Local).Format("01-02 15:04")
		} else if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
			ts = parsed.In(time.Local).Format("01-02 15:04")
		}
		excerpt := compactRoutineTextForContext(strings.TrimSpace(r.Output))
		lines = append(lines, fmt.Sprintf("- [%s @ %s]: %s", name, ts, excerpt))
	}
	return strings.Join(lines, "\n")
}

const (
	routineContextMaxRunes      = 300
	routineContextMaxLines      = 6
	routineContextTruncatedNote = "\n... [routine summary truncated; full text shown in chat]"
)

func compactRoutineTextForContext(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	truncated := false
	lineCount := 1
	end := len(s)
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			if lineCount >= routineContextMaxLines {
				end = i
				truncated = true
				break
			}
			lineCount++
		}
	}
	out := s[:end]
	if len(out) > routineContextMaxRunes && utf8.RuneCountInString(out) > routineContextMaxRunes {
		out = sliceFirstRunes(out, routineContextMaxRunes)
		truncated = true
	}
	if truncated {
		out = strings.TrimRight(out, " \t\r\n") + routineContextTruncatedNote
	}
	return out
}
func formatTaskReceiptsPrefix(tasks []state.BotTask) string {
	var lines []string
	lines = append(lines, "[Background task receipt — results from earlier background tasks, for context only; no need to repeat]")
	for _, t := range tasks {
		name := strings.TrimSpace(t.Title)
		if name == "" {
			name = t.ID
		}
		ts := t.FinishedAt
		if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			ts = parsed.In(time.Local).Format("01-02 15:04")
		} else if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
			ts = parsed.In(time.Local).Format("01-02 15:04")
		}
		excerpt := truncateRunes(strings.TrimSpace(t.Output), 1500)
		lines = append(lines, fmt.Sprintf("- [%s (%s) @ %s]: %s", name, t.ID, ts, excerpt))
	}
	return strings.Join(lines, "\n")
}
func sliceFirstRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	count := 0
	for i := range s {
		if count == max {
			return s[:i]
		}
		count++
	}
	return s
}
func truncateRunes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	count := 0
	cut := 0
	for i := range s {
		if count == max-1 {
			cut = i
		}
		if count == max {
			if max <= 1 {
				return s[:i]
			}
			return s[:cut] + "…"
		}
		count++
	}
	return s
}
func formatToolCounts(order []string, counts map[string]int) []string {
	if len(order) == 0 {
		return nil
	}
	out := make([]string, 0, len(order))
	for _, name := range order {
		if n := counts[name]; n > 1 {
			out = append(out, fmt.Sprintf("%s×%d", name, n))
		} else {
			out = append(out, name)
		}
	}
	return out
}

type sessionErrorKind int

const (
	sessionErrNone sessionErrorKind = iota
	sessionErrMissingRuntime
	sessionErrContextOverflow
	sessionErrCorruptHistory
)

func isMissingRuntimeSessionError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, harness.ErrSessionResumeUnavailable) {
		return true
	}
	s := strings.ToLower(err.Error())
	if strings.Contains(s, "timed out") || strings.Contains(s, "interrupted") {
		return false
	}
	switch harness.ClassifyError(err, "").Kind {
	case harness.ErrorKindAuthRequired, harness.ErrorKindUsageLimit, harness.ErrorKindTransient, harness.ErrorKindTimeout, harness.ErrorKindCancelled:
		return false
	}
	for _, p := range []string{"session not found", "no conversation found", "conversation not found", "invalid session", "failed to resume", "unable to resume", "no rollout found", "failed to read session"} {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}
func classifySessionError(err error) sessionErrorKind {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return sessionErrNone
	}
	if isMissingRuntimeSessionError(err) {
		return sessionErrMissingRuntime
	}
	switch harness.ClassifyError(err, "").Kind {
	case harness.ErrorKindAuthRequired, harness.ErrorKindUsageLimit, harness.ErrorKindTransient, harness.ErrorKindTimeout, harness.ErrorKindCancelled:
		return sessionErrNone
	}
	s := strings.ToLower(err.Error())
	if strings.Contains(s, "timed out") || strings.Contains(s, "interrupted") {
		return sessionErrNone
	}
	for _, p := range []string{"tokens per minute", "tpm", "rate limit", "quota"} {
		if strings.Contains(s, p) {
			return sessionErrNone
		}
	}
	for _, p := range []string{"context_length_exceeded", "context length exceeded", "maximum context length", "context window", "prompt is too long", "input is too long", "too many tokens"} {
		if strings.Contains(s, p) {
			return sessionErrContextOverflow
		}
	}
	if strings.Contains(s, "tool_use") && strings.Contains(s, "tool_result") {
		for _, p := range []string{"without a corresponding", "ids were found without", "must be followed by", "unexpected tool_use_id", "missing tool_result", "mismatch"} {
			if strings.Contains(s, p) {
				return sessionErrCorruptHistory
			}
		}
	}
	return sessionErrNone
}
func isFatalSessionError(err error) bool {
	return classifySessionError(err) != sessionErrNone
}

const maxTransientTurnRetries = 2

func defaultTurnRetryBackoff(retryIdx int) time.Duration {
	base := 2 * time.Second
	for i := 0; i < retryIdx; i++ {
		base *= 3
		if base > 30*time.Second {
			base = 30 * time.Second
			break
		}
	}
	maxJitter := base / 5
	if maxJitter <= 0 {
		return base
	}
	var b [2]byte
	if _, err := rand.Read(b[:]); err != nil {
		return base
	}
	n := int64(b[0])<<8 | int64(b[1])
	jitter := time.Duration((n * int64(maxJitter)) / 65536)
	return base + jitter
}
func (h *Hub) setTurnRetryBackoff(fn func(retryIdx int) time.Duration) {
	if h == nil {
		return
	}
	if fn == nil {
		h.turnRetryBackoff.Store(nil)
		return
	}
	h.turnRetryBackoff.Store(&fn)
}
func (h *Hub) retryBackoffDuration(retryIdx int) time.Duration {
	if h != nil {
		if fn := h.turnRetryBackoff.Load(); fn != nil && *fn != nil {
			return (*fn)(retryIdx)
		}
	}
	return defaultTurnRetryBackoff(retryIdx)
}
func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func shouldRetryTransientTurn(ctx context.Context, err error, toolCount int, sentCount int64) bool {
	if err == nil || toolCount > 0 || sentCount > 0 {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if isFatalSessionError(err) {
		return false
	}
	return harness.ClassifyError(err, "").IsTransientRetryable()
}
func formatCancelReason(ctx context.Context, err error) string {
	if errors.Is(context.Cause(ctx), errTurnHubShutdown) {
		return "interrupted by hub shutdown"
	}
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		return cause.Error()
	}
	if err != nil && strings.TrimSpace(err.Error()) != "" {
		return err.Error()
	}
	return "request canceled"
}
func firstLineSummary(s string, max int) string {
	s = collapseASCIIWhitespace(s)
	if max <= 0 || len(s) <= max {
		return s
	}
	count := 0
	cut := 0
	for i := range s {
		if count == max-1 {
			cut = i
		}
		if count == max {
			if max <= 1 {
				return s[:i]
			}
			return s[:cut] + "…"
		}
		count++
	}
	return s
}
func dividerTimestampBeforeUser(store *state.Store, userMsgID string, fallback time.Time) string {
	dividerTS := fallback.UTC().Add(-time.Millisecond)
	if store != nil && userMsgID != "" {
		if um, ok, _ := store.GetMessageByUID(userMsgID); ok {
			if parsed, pOk := parseTimestamp(um.CreatedAt); pOk {
				dividerTS = parsed.UTC().Add(-time.Millisecond)
			}
		}
	}
	return dividerTS.Format(state.FixedWidthUTCFormat)
}
func (h *Hub) reassignUserMessageSession(botID, msgID, sessionID string, turn int) {
	if h.store == nil || msgID == "" || sessionID == "" {
		return
	}
	if err := h.store.ReassignMessageSession(msgID, sessionID, turn); err != nil {
		return
	}
	h.InvalidateBotStatusCache(botID)
	if updated, ok, err := h.store.GetMessageByUID(msgID); err == nil && ok {
		h.publishUpdatedMessage(updated)
	}
}
func (h *Hub) publishCommittedMessages(res state.TurnOutcomeResult) {
	var notifyID string
	var notifyCount int
	if res.UpdatedMessage != nil {
		updated := *res.UpdatedMessage
		h.InvalidateBotStatusCache(updated.BotID)
		h.enqueueEventLogMessage(updated, false)
		h.broadcast(Event{Type: "message_updated", BotID: updated.BotID, Payload: updated})
		notifyID = updated.ID
		notifyCount++
	}
	localHost := strings.TrimSpace(h.HostID())
	for _, saved := range res.AppendedMessages {
		if saved.Role == "internal" {
			continue
		}
		h.onSessionMessageAppended(saved)
		h.enqueueEventLogMessage(saved, true)
		h.broadcast(Event{Type: "message", BotID: saved.BotID, Payload: saved})
		if strings.EqualFold(strings.TrimSpace(saved.OriginHost), localHost) {
			notifyID = saved.ID
			notifyCount++
		}
	}
	if notifyCount == 1 {
		h.notifyLocalSyncChange("messages", notifyID)
	} else if notifyCount > 1 {
		h.notifyLocalSyncChange("messages", "")
	}
}
func marshalTurnOutboxPayload(botID, sessionID, harnessKind string, turnNum int, coldReason state.ColdReason) string {
	b, err := json.Marshal(struct {
		BotID      string           `json:"botId"`
		SessionID  string           `json:"sessionId"`
		Harness    string           `json:"harness,omitempty"`
		Turn       int              `json:"turn,omitempty"`
		ColdReason state.ColdReason `json:"coldReason,omitempty"`
	}{
		BotID:      botID,
		SessionID:  sessionID,
		Harness:    harnessKind,
		Turn:       turnNum,
		ColdReason: coldReason,
	})
	if err != nil {
		return "{}"
	}
	return string(b)
}
func (h *Hub) executeTurn(ctx context.Context, lane *botLane, bot config.BotConfig, prompt string, attachments []harness.Attachment, opts SendOptions, userMsgID, queuedSessionID string, queuedTurn int, queuedHarness string, autoCompactBeforeTokens int, rec turnRecoveryMeta) (*harness.TurnResult, error) {
	runner, err := h.registry.Get(bot.Harness)
	if err != nil {
		return nil, err
	}
	if isAutoCompactSource(opts) {
		if queuedHarness != "" && bot.Harness != queuedHarness {
			return nil, fmt.Errorf("auto-compact skipped: harness switched from %s to %s", queuedHarness, bot.Harness)
		}
		if !harness.SupportsCompact(runner) {
			return nil, fmt.Errorf("auto-compact skipped: harness %s does not support /compact", bot.Harness)
		}
	}
	h.lanesMu.RLock()
	hubURL, cfgPath, mcpCmd, cfgCopy := h.cfg.HTTP.BaseURL(), h.cfg.ConfigPath, config.MCPCommand(h.cfg, bot.ID), *h.cfg
	h.lanesMu.RUnlock()
	scopedTok := h.GetOrIssueBotToken(bot.ID)
	if bot.Harness == "opencode" && bot.Workspace != "" && scopedTok != "" {
		if info, statErr := os.Stat(bot.Workspace); statErr == nil && info.IsDir() {
			_ = config.EnsureOpenCodeMCPConfig(&bot, &cfgCopy, scopedTok)
		}
	}
	platPath, extraEnv := h.platformInstructionsPath(), map[string]string{"PEBBLE_URL": hubURL, "PEBBLE_BOT_ID": bot.ID, "PEBBLE_HOP": strconv.Itoa(opts.Hop)}
	if cfgPath != "" {
		extraEnv["PEBBLE_CONFIG"] = cfgPath
	}
	if scopedTok != "" {
		extraEnv["PEBBLE_API_TOKEN"] = scopedTok
	}
	if effTarget := h.EffectiveBotProjectTarget(bot.ID); effTarget != "" {
		extraEnv["PEBBLE_PROJECT_TARGET"] = effTarget
	}
	if h.memoryDisableClaudeAutoMemory() {
		if _, overridden := bot.Env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"]; !overridden {
			extraEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] = "1"
		}
	}
	for k, v := range h.botBrowserEnv(bot) {
		if k != "" && v != "" {
			extraEnv[k] = v
		}
	}
	vaultSecrets := h.injectVaultEnv(bot, nil, "", extraEnv)
	if strings.TrimSpace(bot.SetupCommand) != "" {
		if _, bErr := h.EnsureBotRuntimeReady(ctx, bot.ID, "", nil, false); bErr != nil {
			log.Printf("[pebble] runtime bootstrap warning for bot %s: %v", bot.ID, bErr)
		}
	}
	h.hopsMu.Lock()
	h.hops[bot.ID] = opts.Hop
	h.hopsMu.Unlock()
	lane.directUserTurn.Store(isPrimaryBotManageSource(opts))
	defer func() {
		lane.clearInFlightSeedContext()
		lane.directUserTurn.Store(false)
		h.hopsMu.Lock()
		delete(h.hops, bot.ID)
		h.hopsMu.Unlock()
	}()
	var mcpEnv map[string]string
	if scopedTok != "" {
		mcpEnv = map[string]string{"PEBBLE_API_TOKEN": scopedTok}
	}
	if h.IsPrimaryBot(bot.ID) || h.canCoordinatorApprove(bot.ID) {
		extraEnv["PEBBLE_COORDINATOR_CAN_APPROVE"] = "1"
		if mcpEnv == nil {
			mcpEnv = make(map[string]string, 1)
		}
		mcpEnv["PEBBLE_COORDINATOR_CAN_APPROVE"] = "1"
	}
	gAllow, gDeny := h.globalMCPPolicy()
	mcpEnv = applyExternalMCPEnv(mcpEnv, mergeMCPPolicyLists(gAllow, bot.MCPAllow), mergeMCPPolicyLists(gDeny, bot.MCPDeny))
	isAutoCompact, isPebbleCompact := isAutoCompactSource(opts), isPebbleCompactSource(opts)
	isSynthCompact := isAutoCompact || isPebbleCompact
	if isPebbleCompact {
		if queuedHarness != "" && bot.Harness != queuedHarness {
			return nil, fmt.Errorf("pebble-compact skipped: harness switched from %s to %s", queuedHarness, bot.Harness)
		}
		if h.store == nil {
			return &harness.TurnResult{BotID: bot.ID}, nil
		}
	}
	fatalSessionRetried, transientRetries, maxTotalAttempts := false, 0, maxTransientTurnRetries+2
	var retryColdReason state.ColdReason
	for attempt := 0; attempt < maxTotalAttempts; attempt++ {
		if attempt > 0 {
			lane.clearInFlightSeedContext()
		}
		gen, isSlashCmd := lane.sessionGen.Load(), !isPebbleCompact && strings.HasPrefix(strings.TrimSpace(prompt), "/")
		var sess state.SessionRecord
		if h.store != nil {
			var sErr error
			sess, sErr = h.store.EnsureActiveSession(bot.ID, bot.Harness, bot.Model)
			if sErr != nil {
				return nil, sErr
			}
			h.onActiveSessionEnsured(bot.ID, sess, bot.Harness, bot.Model)
			if isPebbleCompact {
				if sess.ID == "" || (queuedSessionID != "" && sess.ID != queuedSessionID) {
					return &harness.TurnResult{BotID: bot.ID, SessionID: sess.ID}, nil
				}
				if rec.autoCompactExpectedTurn > 0 && sess.TurnCount > rec.autoCompactExpectedTurn {
					return &harness.TurnResult{BotID: bot.ID, SessionID: sess.ID}, nil
				}
			}
			if isAutoCompact {
				autoCompactRuntimeID := strings.TrimSpace(sess.RuntimeSessionID)
				if autoCompactRuntimeID == "" && sess.ID != "" && bot.Harness != "" {
					if b, hasB, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness); hasB && strings.TrimSpace(b.RuntimeSessionID) != "" {
						autoCompactRuntimeID = strings.TrimSpace(b.RuntimeSessionID)
					}
				}
				if sess.ID == "" || (queuedSessionID != "" && sess.ID != queuedSessionID) || autoCompactRuntimeID == "" {
					return &harness.TurnResult{BotID: bot.ID, SessionID: autoCompactRuntimeID}, nil
				}
			}
			if userMsgID != "" && (sess.ID != queuedSessionID || queuedTurn != sess.TurnCount+1) {
				targetTurn := sess.TurnCount + 1
				h.reassignUserMessageSession(bot.ID, userMsgID, sess.ID, targetTurn)
				queuedSessionID, queuedTurn = sess.ID, targetTurn
			}
		} else if isAutoCompact {
			return &harness.TurnResult{BotID: bot.ID}, nil
		}
		execStart := h.now()
		turnStart := execStart
		if rec.attachRunID != "" && attempt == 0 && !rec.restoredTurnStart.IsZero() {
			turnStart = rec.restoredTurnStart
		}
		var (
			sessionDbDur time.Duration
			memSnapDur   time.Duration
			projCtxDur   time.Duration
			attachDur    time.Duration
			buildMetrics turnBuildMetrics
			rotDec       cachewindow.RotationDecision
			rotDecRan    bool
			rotProfTTL   int
		)
		var prebuiltMemSnapshot string
		var hasPrebuiltMemSnapshot bool
		var rotatedPrevSessionID string
		var rotatedPrevTurns int
		if rec.attachRunID != "" && attempt == 0 {
			rotatedPrevSessionID = strings.TrimSpace(rec.restoredMeta.RotatedPrevSessionID)
			rotatedPrevTurns = rec.restoredMeta.RotatedPrevTurns
		}
		var pendingReceipts []state.RoutineRun
		var pendingTasks []state.BotTask
		if h.store != nil && !isSynthCompact {
			dbT0 := h.now()
			pendingReceipts, _ = h.store.ListPendingReceipts(bot.ID, 5)
			pendingTasks, _ = h.store.ListPendingTaskReceipts(bot.ID, 5)
			sessionDbDur += h.now().Sub(dbT0)
		}
		h.lanesMu.RLock()
		sc := bot.EffectiveSessionContext(h.cfg)
		h.lanesMu.RUnlock()
		var (
			binding                   state.HarnessBinding
			hasBinding                bool
			effectiveRuntimeSessionID string
			missingRuntimeCleared     bool
			crossHostSuperseded       bool
			pendingColdReason         state.ColdReason
		)
		if rec.attachRunID != "" && attempt == 0 {
			crossHostSuperseded = rec.restoredMeta.CrossHostSuperseded
			pendingColdReason = state.NormalizeColdReason(string(rec.restoredMeta.PendingColdReason))
		}
		localHost := strings.TrimSpace(h.HostID())
		if h.store != nil && sess.ID != "" && bot.Harness != "" {
			dbT0 := h.now()
			binding, hasBinding, _ = h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness)
			sessionDbDur += h.now().Sub(dbT0)
			if hasBinding {
				effectiveRuntimeSessionID = strings.TrimSpace(binding.RuntimeSessionID)
			} else if sess.RuntimeSessionID != "" && (sess.Harness == "" || sess.Harness == bot.Harness) {
				effectiveRuntimeSessionID = strings.TrimSpace(sess.RuntimeSessionID)
			}
		} else {
			effectiveRuntimeSessionID = strings.TrimSpace(sess.RuntimeSessionID)
		}
		hasOtherHarnessBinding := false
		if !hasBinding && h.store != nil && sess.ID != "" && bot.Harness != "" {
			if allBindings, bErr := h.store.ListHarnessBindings(state.HarnessBindingOwnerSession, sess.ID); bErr == nil {
				for _, ob := range allBindings {
					if ob.Harness != "" && !strings.EqualFold(strings.TrimSpace(ob.Harness), strings.TrimSpace(bot.Harness)) {
						hasOtherHarnessBinding = true
						break
					}
				}
			}
		}
		sameHarness := strings.TrimSpace(sess.Harness) == "" || strings.EqualFold(strings.TrimSpace(sess.Harness), strings.TrimSpace(bot.Harness))
		staleRemoteOwner := false
		var (
			warmHost        string
			warmExecAt      string
			warmCtx         int
			warmOK          bool
			queriedWarmTurn bool
		)
		if hasBinding && strings.TrimSpace(binding.HostID) != "" && localHost != "" && !strings.EqualFold(strings.TrimSpace(binding.HostID), localHost) {
			staleRemoteOwner = true
		} else if hasBinding && effectiveRuntimeSessionID != "" && h.store != nil && sess.ID != "" && localHost != "" {
			dbT0 := h.now()
			warmHost, warmExecAt, warmCtx, warmOK = h.store.LatestSessionWarmTurn(sess.ID)
			queriedWarmTurn = true
			sessionDbDur += h.now().Sub(dbT0)
			if warmOK && warmHost != "" && !strings.EqualFold(warmHost, localHost) {
				localTouch := state.NormalizeTimestampUTC(binding.LastCacheTouchAt)
				if localTouch == "" {
					localTouch = state.NormalizeTimestampUTC(binding.UpdatedAt)
				}
				if localTouch == "" || warmExecAt > localTouch {
					staleRemoteOwner = true
					log.Printf("[pebble] local harness binding for bot=%s session=%s harness=%s superseded by newer turn on host %s (local=%s localTouch=%s remoteExec=%s); clearing stale binding for fresh handoff", bot.ID, sess.ID, bot.Harness, warmHost, localHost, localTouch, warmExecAt)
				}
			}
		} else if !hasBinding && !hasOtherHarnessBinding && pendingColdReason != state.ColdReasonHarnessSwitched && sess.TurnCount > 0 && sameHarness && localHost != "" {
			remoteHost := ""
			if ownerHost := strings.TrimSpace(sess.OwnerHost); ownerHost != "" && !strings.EqualFold(ownerHost, localHost) {
				remoteHost = ownerHost
			} else if h.store != nil && sess.ID != "" {
				dbT0 := h.now()
				warmHost, warmExecAt, warmCtx, warmOK = h.store.LatestSessionWarmTurn(sess.ID)
				queriedWarmTurn = true
				sessionDbDur += h.now().Sub(dbT0)
				if warmOK && warmHost != "" && !strings.EqualFold(warmHost, localHost) {
					remoteHost = warmHost
				}
			}
			if remoteHost != "" {
				staleRemoteOwner = true
				log.Printf("[pebble] session without local harness binding for bot=%s session=%s harness=%s was last owned by host %s (local=%s); starting cross-host handoff", bot.ID, sess.ID, bot.Harness, remoteHost, localHost)
			}
		}
		preClearContextTokens := sess.LastContextTokens
		if preClearContextTokens == 0 && hasBinding {
			preClearContextTokens = binding.LastContextTokens
		}
		if staleRemoteOwner && h.store != nil && sess.ID != "" && (preClearContextTokens == 0 || (hasBinding && preClearContextTokens == binding.LastContextTokens)) {
			if !queriedWarmTurn {
				dbT0 := h.now()
				warmHost, warmExecAt, warmCtx, warmOK = h.store.LatestSessionWarmTurn(sess.ID)
				queriedWarmTurn = true
				sessionDbDur += h.now().Sub(dbT0)
			}
			if warmOK && warmHost != "" && (localHost == "" || !strings.EqualFold(warmHost, localHost)) && warmCtx > 0 {
				localTouch := ""
				if hasBinding && (strings.TrimSpace(binding.HostID) == "" || localHost == "" || strings.EqualFold(strings.TrimSpace(binding.HostID), localHost)) {
					localTouch = state.NormalizeTimestampUTC(binding.LastCacheTouchAt)
					if localTouch == "" {
						localTouch = state.NormalizeTimestampUTC(binding.UpdatedAt)
					}
				}
				if localTouch == "" || warmExecAt > localTouch {
					preClearContextTokens = warmCtx
				}
			}
		}
		clearedSessionContext := false
		if staleRemoteOwner {
			if strings.TrimSpace(binding.HostID) != "" && !strings.EqualFold(strings.TrimSpace(binding.HostID), localHost) {
				log.Printf("[pebble] harness binding for bot=%s session=%s harness=%s owned by host %s (local=%s); clearing stale binding for fresh handoff", bot.ID, sess.ID, bot.Harness, binding.HostID, localHost)
			}
			crossHostSuperseded = true
			if preClearContextTokens > 0 {
				clearedSessionContext = true
			}
			if h.store != nil && sess.ID != "" && bot.Harness != "" {
				dbT0 := h.now()
				_ = h.store.ClearSessionHarnessRuntimeWithReason(sess.ID, bot.Harness, state.ColdReasonCrossHostSuperseded)
				h.InvalidateBotStatusCache(bot.ID)
				binding, hasBinding, _ = h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness)
				if refreshed, ok := h.store.GetSessionByID(sess.ID); ok {
					sess = refreshed
				}
				sessionDbDur += h.now().Sub(dbT0)
			} else {
				sess.RuntimeSessionID, sess.LastContextTokens, sess.LastContextWindowTokens, sess.LastCacheTouchAt = "", 0, 0, ""
			}
			effectiveRuntimeSessionID = ""
		}
		if effectiveRuntimeSessionID != "" && !harness.HasRuntimeSession(runner, bot, effectiveRuntimeSessionID) {
			log.Printf("[pebble] runtime session %s for bot=%s harness=%s not found locally; clearing stale binding for fresh handoff", effectiveRuntimeSessionID, bot.ID, bot.Harness)
			missingRuntimeCleared = true
			if preClearContextTokens > 0 {
				clearedSessionContext = true
			}
			if h.store != nil && sess.ID != "" && bot.Harness != "" {
				dbT0 := h.now()
				_ = h.store.ClearSessionHarnessRuntimeWithReason(sess.ID, bot.Harness, state.ColdReasonMissingRuntimeSession)
				h.InvalidateBotStatusCache(bot.ID)
				binding, hasBinding, _ = h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness)
				if refreshed, ok := h.store.GetSessionByID(sess.ID); ok {
					sess = refreshed
				}
				sessionDbDur += h.now().Sub(dbT0)
			} else {
				sess.RuntimeSessionID, sess.LastContextTokens, sess.LastContextWindowTokens, sess.LastCacheTouchAt = "", 0, 0, ""
			}
			effectiveRuntimeSessionID = ""
		}
		if h.store != nil && sess.ID != "" && retryColdReason == state.ColdReasonNone {
			dbT0 := h.now()
			if pr, pErr := h.store.ConsumePendingColdReason(bot.ID, sess.ID); pErr == nil && pr != state.ColdReasonNone {
				// Always drain stale pending cold reasons when this turn is already forcing
				// a fresh cross-host/missing-runtime cold start so they cannot leak onto the next turn.
				if !crossHostSuperseded && !missingRuntimeCleared {
					pendingColdReason = pr
				}
			}
			sessionDbDur += h.now().Sub(dbT0)
		}
		if hasBinding && effectiveRuntimeSessionID == "" && !crossHostSuperseded && !missingRuntimeCleared && retryColdReason == state.ColdReasonNone {
			prevReason := state.NormalizeColdReason(string(binding.LastColdReason))
			if prevReason == state.ColdReasonCrossHostSuperseded {
				crossHostSuperseded = true
			} else if prevReason.IsExpectedFreshColdStart() && pendingColdReason == state.ColdReasonNone {
				pendingColdReason = prevReason
			}
		}
		prevExecutedTarget, hasPrevExecuted := resolveLastExecutedTarget(bot.Harness, sess.Harness, sess.Provider, sess.Model, binding, hasBinding)
		prevContextTokensForSwitch := sess.LastContextTokens
		if prevContextTokensForSwitch == 0 && hasBinding {
			prevContextTokensForSwitch = binding.LastContextTokens
		}
		prevContextWindowForSwitch := sess.LastContextWindowTokens
		if prevContextWindowForSwitch == 0 && hasBinding {
			prevContextWindowForSwitch = binding.LastContextWindowTokens
		}
		modelSwitch := evaluateModelSwitch(bot.Harness, prevExecutedTarget, hasPrevExecuted && sess.TurnCount > 0 && effectiveRuntimeSessionID != "", bot.Model, prevContextTokensForSwitch, sc, bot.Env)
		if !modelSwitch.ModelChanged && pendingColdReason == state.ColdReasonModelSwitched && sess.TurnCount > 0 && effectiveRuntimeSessionID != "" {
			minRotate := config.DefaultSessionMinRotateTokens
			if sc != nil {
				minRotate = sc.EffectiveMinRotateTokens()
			}
			modelSwitch.ModelChanged = true
			modelSwitch.ForceFreshRuntime = (prevContextTokensForSwitch > 0 && minRotate > 0 && prevContextTokensForSwitch >= minRotate) ||
				exceedsResumeContextSafetyForModel(sc, modelSwitch.NextTarget.Model, prevContextTokensForSwitch, 0)
		}
		effCtxWindow := effectiveContextWindowTokensForModel(sc, bot.Model, prevContextWindowForSwitch)
		compactThresholdPct := sc.EffectiveAutoCompactThresholdPct()
		runAutoCompactThresholdPct := compactThresholdPct
		if h.shouldSuppressNativeAutoCompact(sc) {
			runAutoCompactThresholdPct = 0
			if strings.EqualFold(bot.Harness, "claude") {
				extraEnv["DISABLE_AUTO_COMPACT"] = "1"
			}
		}
		compactRunOpts := harness.RunOptions{Bot: bot, ContextWindowTokens: effCtxWindow, AutoCompactThresholdPct: runAutoCompactThresholdPct}
		if !modelSwitch.ModelChanged && attempt == 0 && !isSlashCmd && !isSynthCompact && h.store != nil && sess.TurnCount >= 1 && effectiveRuntimeSessionID != "" {
			curCtx := sess.LastContextTokens
			if curCtx == 0 && hasBinding {
				curCtx = binding.LastContextTokens
			}
			target := cachewindow.NormalizeTarget(bot.Harness, sess.Provider, sess.Model, bot.Model)
			compactThresholdTokens := effCtxWindow * compactThresholdPct / 100
			sameHarnessSession := sess.Harness == "" || sess.Harness == bot.Harness
			hasCrossHarnessUnseen := false
			if hasBinding && effectiveRuntimeSessionID != "" {
				dbT0 := h.now()
				if unseen, qErr := h.store.SessionContextMessagesAfterSeq(sess.ID, binding.LastSyncedSeq, userMsgID); qErr == nil && len(unseen) > 0 {
					hasCrossHarnessUnseen = true
				}
				sessionDbDur += h.now().Sub(dbT0)
			}
			needsContextLimitFallback := sameHarnessSession && !hasCrossHarnessUnseen && !harness.HandlesNativeAutoCompact(runner, compactRunOpts) && !harness.SupportsCompact(runner) && compactThresholdTokens > 0 && curCtx >= compactThresholdTokens
			var dec cachewindow.RotationDecision
			var seedMsgs, seedChars, memChars, estSeedTokens int
			rotateCacheTouchAt := strings.TrimSpace(sess.LastCacheTouchAt)
			if rotateCacheTouchAt == "" && hasBinding {
				rotateCacheTouchAt = strings.TrimSpace(binding.LastCacheTouchAt)
			}
			if needsContextLimitFallback {
				msT0 := h.now()
				prebuiltMemSnapshot = h.buildMemorySnapshot(ctx, bot, 0)
				memSnapDur += h.now().Sub(msT0)
				hasPrebuiltMemSnapshot = true
				estSeedTokens, seedMsgs, seedChars, memChars = h.estimateSeedTokens(bot, sc, prebuiltMemSnapshot, userMsgID, prompt, platPath, pendingReceipts, pendingTasks)
				dec = cachewindow.RotationDecision{ShouldRotate: true, Reason: "context_limit_fallback"}
				rotDec, rotDecRan = dec, true
			} else if sc.IsAutoRotateForHarness(bot.Harness) && rotateCacheTouchAt != "" {
				if lastTouch, ok := parseTimestamp(rotateCacheTouchAt); ok {
					idleSec := int(turnStart.Sub(lastTouch).Seconds())
					var prof cachewindow.Profile
					dbT0 := h.now()
					if sp, found, err := h.store.GetCacheWindowProfile(target.Key()); err == nil && found {
						prof = stateProfileToCacheWindow(sp)
						rotProfTTL = prof.EstimatedTTLSec
					}
					sessionDbDur += h.now().Sub(dbT0)
					if curCtx >= sc.EffectiveMinRotateTokens() {
						msT0 := h.now()
						prebuiltMemSnapshot = h.buildMemorySnapshot(ctx, bot, 0)
						memSnapDur += h.now().Sub(msT0)
						hasPrebuiltMemSnapshot = true
					}
					estSeedTokens, seedMsgs, seedChars, memChars = h.estimateSeedTokens(bot, sc, prebuiltMemSnapshot, userMsgID, prompt, platPath, pendingReceipts, pendingTasks)
					sessionTTL := sess.LastCacheTTLSec
					if sessionTTL <= 0 && hasBinding {
						sessionTTL = binding.LastCacheTTLSec
					}
					dec = cachewindow.DecideRotation(cachewindow.RotationInput{
						Target: target, Profile: prof, IdleSec: idleSec, LastTurnDurationSec: int(lane.lastTurnDurationSec.Load()), CurrentContextTokens: curCtx, ContextWindowTokens: effCtxWindow, EstSeedTokens: estSeedTokens, MinRotateTokens: sc.EffectiveMinRotateTokens(), SessionCacheTTLSec: sessionTTL, ManualTTLSec: sc.EffectiveManualTTLForHarness(bot.Harness), FallbackTTLSec: sc.EffectiveFallbackTTLSec(), AutoRotateEnabled: true,
						ExplorationDue: h.shouldExploreCacheWindow(target.Key(), prof), ShortFollowUpGuard: isShortFollowUpPrompt(prompt), ActiveSubtasks: h.hasActiveBotSubtasks(bot.ID),
					})
					if dec.ShouldRotate && isRetiredWarmRotationReason(dec.Reason) {
						dec.ShouldRotate = false
						dec.Reason = "warm_rotation_retired"
					}
					rotDec, rotDecRan = dec, true
				}
			}
			if !dec.ShouldRotate {
				coldIdleSec := 0
				if rotateCacheTouchAt != "" {
					if lastTouch, ok := parseTimestamp(rotateCacheTouchAt); ok {
						coldIdleSec = int(turnStart.Sub(lastTouch).Seconds())
					}
				}
				coldPol := evaluateColdTurnOpportunisticCompaction(coldTurnPolicyInput{
					IdleSec:               coldIdleSec,
					ModelSwitchForceFresh: modelSwitch.ForceFreshRuntime,
					StaleRemoteOwner:      staleRemoteOwner,
					PrevContextTokens:     curCtx,
					AlreadyRotating:       dec.ShouldRotate,
				})
				if coldPol.ShouldCompactRotate && !modelSwitch.ForceFreshRuntime && !staleRemoteOwner {
					if !hasPrebuiltMemSnapshot {
						msT0 := h.now()
						prebuiltMemSnapshot = h.buildMemorySnapshot(ctx, bot, 0)
						memSnapDur += h.now().Sub(msT0)
						hasPrebuiltMemSnapshot = true
					}
					estSeedTokens, seedMsgs, seedChars, memChars = h.estimateSeedTokens(bot, sc, prebuiltMemSnapshot, userMsgID, prompt, platPath, pendingReceipts, pendingTasks)
					dec = cachewindow.RotationDecision{ShouldRotate: true, Reason: coldPol.Reason, IdleSec: coldIdleSec}
					rotDec, rotDecRan = dec, true
				}
			}
			if dec.ShouldRotate {
				prevSess := sess
				archiveStatus := "cache_rotated"
				archiveHandoff := ""
				if dec.Reason == "cold_turn_compact" {
					archiveStatus = "compacted"
					lane.rotateMu.Lock()
					archiveHandoff = lane.onColdHandoffNote
					lane.onColdHandoffNote = ""
					lane.rotateMu.Unlock()
				}
				if _, archived, _ := h.store.ArchiveSessionByID(prevSess.ID, archiveStatus, "", archiveHandoff); archived {
					h.InvalidateBotStatusCache(bot.ID)
					rotatedPrevSessionID, rotatedPrevTurns = prevSess.ID, prevSess.TurnCount
					h.clearSessionAllow(bot.ID)
					newSess, sErr := h.store.EnsureActiveSession(bot.ID, bot.Harness, bot.Model)
					if sErr != nil {
						return nil, sErr
					}
					h.InvalidateBotStatusCache(bot.ID)
					sess, binding, hasBinding, effectiveRuntimeSessionID, hasPrevExecuted = newSess, state.HarnessBinding{}, false, "", false
					modelSwitch = modelSwitchDecision{NextTarget: resolveDesiredModelTarget(bot.Harness, bot.Model, bot.Env)}
					if userMsgID != "" {
						targetTurn := sess.TurnCount + 1
						h.reassignUserMessageSession(bot.ID, userMsgID, sess.ID, targetTurn)
						queuedSessionID, queuedTurn = sess.ID, targetTurn
					}
					rotRec := state.ContextRotationRecord{ID: state.NewContextRotationID(), BotID: bot.ID, OldSessionID: prevSess.ID, NewSessionID: newSess.ID, Harness: target.Harness, Provider: target.Provider, Model: target.Model, Reason: dec.Reason, TTLSource: dec.TTLSource, IdleSec: dec.IdleSec, EffectiveTTLSec: dec.EffectiveTTLSec, HitProb: dec.HitProb, PrevContextTokens: curCtx, SeedMessages: seedMsgs, SeedChars: seedChars, MemorySnapshotChars: memChars, EstSeedTokens: estSeedTokens, CreatedAt: turnStart.UTC().Format(time.RFC3339Nano)}
					rotCopy := rotRec
					dividerMsg := h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: newSess.ID, Turn: 0, Role: "context_rotation", From: "system", Text: "", Rotation: &rotCopy, CreatedAt: dividerTimestampBeforeUser(h.store, userMsgID, turnStart)})
					rotRec.DividerMsgUID = dividerMsg.ID
					_, _ = h.store.InsertContextRotation(rotRec)
					lane.setInFlightSeedContext(newSess.ID, estSeedTokens)
					h.emitStatus(lane)
				}
			}
		}
		prevTurnCount, prevContextTokens, prevCacheTouchAt, turnNum := sess.TurnCount, sess.LastContextTokens, sess.LastCacheTouchAt, sess.TurnCount+1
		if prevCacheTouchAt == "" && hasBinding {
			prevCacheTouchAt = binding.LastCacheTouchAt
		}
		var (
			handoffKind          = handoffNone
			isModelSwitchHandoff bool
			deferHandoffSync     bool
			deltaMsgs            []state.ChatMessage
			seedMsgs             []state.ChatMessage
			anchorFirst          *state.ChatMessage
			totalBefore          int
			workspaceNote        string
		)
		if isAutoCompact && effectiveRuntimeSessionID == "" {
			return &harness.TurnResult{BotID: bot.ID}, nil
		}
		if isPebbleCompact && effectiveRuntimeSessionID == "" {
			parsed := h.fallbackPebbleCompactionSummary(ctx, bot, sess)
			target := cachewindow.NormalizeTarget(bot.Harness, sess.Provider, sess.Model, bot.Model)
			modelName := strings.TrimSpace(sess.Model)
			if modelName == "" {
				modelName = bot.Model
			}
			block, fErr := h.finalizePebbleCompaction(lane, bot, sess, target, modelName, autoCompactBeforeTokens, parsed, nil, false)
			if fErr != nil {
				return nil, fErr
			}
			return &harness.TurnResult{BotID: bot.ID, SessionID: sess.ID, Text: fmt.Sprintf("Session compacted into block %s (%s).", block.ID, block.Topic)}, nil
		}
		if h.store != nil && isSlashCmd && !isSynthCompact && sess.ID != "" {
			if hasBinding && effectiveRuntimeSessionID != "" {
				if unseen, qErr := h.store.SessionContextMessagesAfterSeq(sess.ID, binding.LastSyncedSeq, userMsgID); qErr == nil && len(unseen) > 0 {
					deferHandoffSync = true
				}
			} else if effectiveRuntimeSessionID == "" && sess.TurnCount > 0 {
				deferHandoffSync = true
			}
		}
		if h.store != nil && !isSlashCmd && !isSynthCompact && sess.ID != "" {
			if effectiveRuntimeSessionID != "" && sess.TurnCount > 0 && modelSwitch.ForceFreshRuntime {
				hasUnseenDelta := false
				if hasBinding {
					dbT0 := h.now()
					if unseen, qErr := h.store.SessionContextMessagesAfterSeq(sess.ID, binding.LastSyncedSeq, userMsgID); qErr == nil && len(unseen) > 0 {
						hasUnseenDelta = true
					}
					sessionDbDur += h.now().Sub(dbT0)
				}
				if h.store != nil && sess.ID != "" && bot.Harness != "" {
					dbT0 := h.now()
					_ = h.store.ClearSessionHarnessRuntimeWithReason(sess.ID, bot.Harness, state.ColdReasonNone)
					h.InvalidateBotStatusCache(bot.ID)
					binding, hasBinding, _ = h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness)
					if refreshed, ok := h.store.GetSessionByID(sess.ID); ok {
						sess = refreshed
					}
					sessionDbDur += h.now().Sub(dbT0)
				} else {
					sess.RuntimeSessionID, sess.LastContextTokens, sess.LastContextWindowTokens, sess.LastCacheTouchAt = "", 0, 0, ""
				}
				if preClearContextTokens > 0 {
					clearedSessionContext = true
				}
				effectiveRuntimeSessionID, isModelSwitchHandoff = "", !hasUnseenDelta
			}
			if hasBinding && effectiveRuntimeSessionID != "" {
				dbT0 := h.now()
				msgs, qErr := h.store.SessionContextMessagesAfterSeq(sess.ID, binding.LastSyncedSeq, userMsgID)
				sessionDbDur += h.now().Sub(dbT0)
				if qErr == nil && len(msgs) > 0 {
					if exceedsResumeContextSafetyForModel(sc, bot.Model, prevContextTokensForSwitch, prevContextWindowForSwitch) {
						effectiveRuntimeSessionID = ""
					} else {
						handoffKind, deltaMsgs = handoffDelta, msgs
						var since time.Time
						if t, ok := parseTimestamp(binding.UpdatedAt); ok {
							since = t
						} else if t, ok := parseTimestamp(binding.LastCacheTouchAt); ok {
							since = t
						}
						cfT0 := h.now()
						workspaceNote = h.botChangedFilesNote(ctx, bot, since, true)
						buildMetrics.changedFilesDur += h.now().Sub(cfT0)
					}
				}
			}
			if handoffKind == handoffNone && effectiveRuntimeSessionID == "" && sess.TurnCount > 0 {
				needsSeed := isModelSwitchHandoff || !hasBinding || binding.LastSyncedSeq == 0
				if !needsSeed {
					dbT0 := h.now()
					if unseen, qErr := h.store.SessionContextMessagesAfterSeq(sess.ID, binding.LastSyncedSeq, userMsgID); qErr == nil && len(unseen) > 0 {
						needsSeed = true
					}
					sessionDbDur += h.now().Sub(dbT0)
				}
				if needsSeed {
					handoffKind = handoffSeed
					if recentLimit := sc.EffectiveRecentMessages(); recentLimit > 0 {
						dbT0 := h.now()
						seedMsgs, _ = h.store.RecentSessionContextMessagesBefore(sess.ID, recentLimit, userMsgID)
						if firstMsg, ok, fErr := h.store.FirstSessionUserMessage(sess.ID, userMsgID); fErr == nil && ok {
							anchorFirst = &firstMsg
						}
						totalBefore, _ = h.store.CountSessionContextMessagesBefore(sess.ID, userMsgID)
						sessionDbDur += h.now().Sub(dbT0)
					}
					cfT0 := h.now()
					workspaceNote = h.botChangedFilesNote(ctx, bot, time.Time{}, false)
					buildMetrics.changedFilesDur += h.now().Sub(cfT0)
				}
			}
		}
		if rec.attachRunID != "" && attempt == 0 && handoffKind == handoffNone {
			if restoredHK := parseHandoffKind(rec.restoredMeta.HandoffKind); restoredHK != handoffNone {
				handoffKind = restoredHK
			}
		}
		isFreshSession := sess.TurnCount == 0 && effectiveRuntimeSessionID == ""
		var memSnapshot string
		if (isFreshSession || handoffKind == handoffSeed) && !isSlashCmd && !isSynthCompact {
			if hasPrebuiltMemSnapshot {
				memSnapshot = prebuiltMemSnapshot
			} else {
				msT0 := h.now()
				memSnapshot = h.buildMemorySnapshot(ctx, bot, 0)
				memSnapDur += h.now().Sub(msT0)
			}
			if strings.TrimSpace(memSnapshot) != "" {
				buildMetrics.memorySnapshot = true
			}
		}
		var coldResetRotRec state.ContextRotationRecord
		var coldResetDividerID string
		if attempt == 0 && !isSlashCmd && !isSynthCompact && h.store != nil && sess.TurnCount >= 1 && rotatedPrevSessionID == "" && (crossHostSuperseded || modelSwitch.ForceFreshRuntime || isModelSwitchHandoff) {
			if preClearContextTokens >= coldResetRotationRecordMinTokens {
				coldResetReason := "model_switched"
				if crossHostSuperseded {
					coldResetReason = "cross_host_superseded"
				}
				coldResetTarget := modelSwitch.NextTarget
				if coldResetTarget.Harness == "" {
					coldResetTarget = cachewindow.NormalizeTarget(bot.Harness, sess.Provider, sess.Model, bot.Model)
				}
				h.lanesMu.RLock()
				coldSC := bot.EffectiveSessionContext(h.cfg)
				h.lanesMu.RUnlock()
				seedBlock, seedCount := selectAndFormatHandoffWindow(handoffWindowOpts{
					Header:      "[Recent conversation window]",
					SessionID:   sess.ID,
					AnchorFirst: anchorFirst,
					Messages:    seedMsgs,
					TotalBefore: totalBefore,
					MaxChars:    coldSC.EffectiveSeedMaxChars(),
				})
				trimmedMem := strings.TrimSpace(memSnapshot)
				seedChars := utf8.RuneCountInString(seedBlock)
				memChars := utf8.RuneCountInString(trimmedMem)
				estBase := 0
				if h.store != nil {
					estBase = h.store.EmpiricalColdStartBaseTokens(bot.ID, coldResetTarget.Harness)
				}
				if estBase < 3000 {
					estBase = harnessColdStartTokens(coldResetTarget.Harness)
					if projCtx := strings.TrimSpace(h.BuildBotProjectsContext(bot.ID)); projCtx != "" {
						estBase += estimateTextTokens(projCtx)
					}
				}
				estSeed := estBase + estimateColdResetSeedTokens(seedBlock, trimmedMem, prompt)
				coldResetRotRec = state.ContextRotationRecord{
					ID:                  state.NewContextRotationID(),
					BotID:               bot.ID,
					OldSessionID:        sess.ID,
					NewSessionID:        sess.ID,
					Harness:             coldResetTarget.Harness,
					Provider:            coldResetTarget.Provider,
					Model:               coldResetTarget.Model,
					Reason:              coldResetReason,
					PrevContextTokens:   preClearContextTokens,
					SeedMessages:        seedCount,
					SeedChars:           seedChars,
					MemorySnapshotChars: memChars,
					EstSeedTokens:       estSeed,
					CreatedAt:           turnStart.UTC().Format(time.RFC3339Nano),
				}
				dividerCreatedAt := dividerTimestampBeforeUser(h.store, userMsgID, turnStart)
				rotCopy := coldResetRotRec
				dividerMsg := h.appendMessage(state.ChatMessage{
					BotID:     bot.ID,
					SessionID: sess.ID,
					Turn:      sess.TurnCount,
					Role:      "context_rotation",
					From:      "system",
					Text:      "",
					Rotation:  &rotCopy,
					CreatedAt: dividerCreatedAt,
				})
				coldResetDividerID = dividerMsg.ID
				coldResetRotRec.DividerMsgUID = dividerMsg.ID
				_, _ = h.store.InsertContextRotation(coldResetRotRec)
				lane.setInFlightSeedContext(sess.ID, estSeed)
				clearedSessionContext = false
				h.emitStatus(lane)
			}
		}
		if clearedSessionContext {
			lane.clearInFlightSeedContext()
			h.emitStatus(lane)
		}
		pcT0 := h.now()
		currentProjCtx, promptForModel := strings.TrimSpace(h.BuildBotProjectsContext(bot.ID)), prompt
		projCtxDur += h.now().Sub(pcT0)
		if strings.TrimSpace(rec.overridePrompt) != "" {
			promptForModel = rec.overridePrompt
		}
		if !isSlashCmd && !isSynthCompact && opts.ReplyTo != nil {
			promptForModel = h.formatPromptWithReplyTo(bot.ID, promptForModel, opts.ReplyTo)
		}
		if !isSlashCmd && !isSynthCompact {
			if len(pendingReceipts) > 0 {
				buildMetrics.receipts = true
			}
			if len(pendingTasks) > 0 {
				buildMetrics.tasks = true
			}
		}
		turnStartAgentsDigest := ""
		agentsInstructionsChanged := false
		if !isSlashCmd && !isSynthCompact && sess.ID != "" {
			turnStartAgentsDigest = workspaceInstructionsDigest(bot.Workspace)
			lane.projCtxMu.Lock()
			prevAgentsSess, prevAgentsHarness, prevAgentsDigest := lane.lastAgentsSessID, lane.lastAgentsHarness, lane.lastAgentsDigest
			lane.projCtxMu.Unlock()
			if prevAgentsDigest == "" && h.store != nil {
				if persisted, pErr := h.store.GetHarnessBindingAgentsDigest("session", sess.ID, bot.Harness); pErr == nil && persisted != "" {
					prevAgentsSess, prevAgentsHarness, prevAgentsDigest = sess.ID, bot.Harness, persisted
				}
			}
			if turnNum > 1 && prevTurnCount >= 1 && prevAgentsSess == sess.ID && prevAgentsHarness == bot.Harness && prevAgentsDigest != "" && prevAgentsDigest != turnStartAgentsDigest {
				agentsInstructionsChanged = true
			}
		}
		var (
			terminalCursors     map[string]int64
			termBlock           string
			projDeltaBlock      string
			focusedProjectBlock string
			projCtxTracked      bool
			projCtxTarget       string
			projCtxDigest       string
			projCtxCleared      bool
		)
		if !isSlashCmd && !isSynthCompact && !strings.HasPrefix(strings.TrimSpace(opts.Source), "terminal:") {
			termBlock, terminalCursors = h.peekTerminalContext(bot.ID, "")
			if termBlock != "" {
				buildMetrics.terminal = true
			}
		}
		if !isFreshSession && handoffKind != handoffSeed && !isSlashCmd && !isSynthCompact && effectiveRuntimeSessionID != "" {
			projDeltaNeeded := false
			if h.store != nil && hasBinding && strings.TrimSpace(binding.InjectedProjectsDigest) != "" {
				projDeltaNeeded = strings.TrimSpace(binding.InjectedProjectsDigest) != projectsContextDigest(currentProjCtx)
			} else {
				projDeltaNeeded = lane.projectsContextDeltaNeeded(sess.ID, bot.Harness, effectiveRuntimeSessionID, currentProjCtx)
			}
			if projDeltaNeeded {
				buildMetrics.projectsDelta = true
				if currentProjCtx != "" {
					projDeltaBlock = "[Projects context updated — reference only]\n" + currentProjCtx
				} else {
					projDeltaBlock = "[Projects context updated — reference only]\nNo projects are currently accessible to this bot."
				}
			}
		}
		if !isSlashCmd && !isSynthCompact {
			curTarget, _, _, _ := effectiveBotProjectTargetForSession(bot, lane, sess.ID)
			lane.projCtxMu.Lock()
			prevSessID, prevHarness, prevTarget, prevDigest := lane.lastProjSessID, lane.lastProjHarness, lane.lastProjTarget, lane.lastProjDigest
			lane.projCtxMu.Unlock()
			if h.store != nil && hasBinding && effectiveRuntimeSessionID != "" && (strings.TrimSpace(binding.InjectedProjectTarget) != "" || strings.TrimSpace(binding.InjectedProjectDigest) != "") {
				prevSessID, prevHarness, prevTarget, prevDigest = sess.ID, bot.Harness, strings.TrimSpace(binding.InjectedProjectTarget), strings.TrimSpace(binding.InjectedProjectDigest)
			}
			if curTarget != "" {
				projID, nodeID := config.ParseProjectTarget(curTarget)
				pctxCtx, pctxCancel := context.WithTimeout(ctx, 5*time.Second)
				pcT1 := h.now()
				pctx, pErr := h.GetProjectContext(pctxCtx, ProjectContextRequest{ProjectID: projID, NodeID: nodeID})
				projCtxDur += h.now().Sub(pcT1)
				pctxCancel()
				if sameSessionAndTarget := !isFreshSession && handoffKind != handoffSeed && prevSessID == sess.ID && prevHarness == bot.Harness && prevTarget == curTarget; pErr == nil && pctx != nil && !pctx.IsEmpty() {
					if !sameSessionAndTarget || (pctx.Digest != "" && prevDigest != pctx.Digest) {
						if block := strings.TrimSpace(pctx.FormatForCoordinator()); block != "" {
							focusedProjectBlock = block
							buildMetrics.focusedProject = true
						}
						projCtxTracked, projCtxTarget, projCtxDigest = true, curTarget, pctx.Digest
					}
				} else if pErr != nil && !sameSessionAndTarget {
					focusedProjectBlock = fmt.Sprintf("[Focused Project: %s — context currently unavailable: %v]", curTarget, pErr)
					projCtxTracked, projCtxTarget, projCtxDigest = true, curTarget, ""
					buildMetrics.focusedProject = true
				}
			} else if prevTarget != "" && prevSessID == sess.ID && prevHarness == bot.Harness && !isFreshSession {
				focusedProjectBlock = fmt.Sprintf("[Focused Project cleared — no longer bound to %s]", prevTarget)
				projCtxCleared = true
				buildMetrics.focusedProjectCleared = true
			}
		}
		// Strict static-to-volatile prefix ordering:
		// static (memorySnapshot -> BuildBotProjectsContext -> FormatCompactedBlocks) first,
		// followed by volatile (focusedProject -> projDelta -> termBlock -> userPrompt).
		var volatileParts []string
		if focusedProjectBlock != "" {
			volatileParts = append(volatileParts, focusedProjectBlock)
		}
		if projDeltaBlock != "" {
			volatileParts = append(volatileParts, projDeltaBlock)
		}
		if termBlock != "" {
			volatileParts = append(volatileParts, termBlock)
		}
		if agentsInstructionsChanged {
			volatileParts = append(volatileParts, "[Workspace rules updated: re-read changed AGENTS.md/CLAUDE.md before editing]")
		}
		var effectivePrompt string
		if isPebbleCompact {
			effectivePrompt = promptForModel
		} else {
			switch handoffKind {
			case handoffDelta:
				effectivePrompt = h.buildDeltaHandoffPrompt(bot, sess.ID, promptForModel, deltaMsgs, sc.EffectiveSeedMaxChars(), workspaceNote, pendingReceipts, pendingTasks, volatileParts...)
			case handoffSeed:
				effectivePrompt = h.buildCrossHarnessSeedPrompt(bot, sess.ID, promptForModel, anchorFirst, seedMsgs, totalBefore, sc.EffectiveSeedMaxChars(), workspaceNote, platPath, pendingReceipts, pendingTasks, memSnapshot, isModelSwitchHandoff, volatileParts...)
			default:
				effectivePrompt = h.buildTurnPromptForSessionWithMetrics(ctx, bot, promptForModel, isFreshSession, userMsgID, platPath, pendingReceipts, pendingTasks, memSnapshot, &buildMetrics, volatileParts...)
			}
		}
		if !isSlashCmd && !isSynthCompact && !isFreshSession && h.store != nil && sess.ID != "" && sc.EffectiveCompactionMode() != config.CompactionModeNative {
			gate := h.evaluateCompactionGateWithLane(lane, bot.Harness, sess, sc)
			if badge := formatContextBudgetBadge(gate.ContextTokens, gate.ContextWindowTokens); badge != "" {
				effectivePrompt = effectivePrompt + "\n\n" + badge
			}
		}
		var toolMu sync.Mutex
		var toolOrder []string
		toolCounts := make(map[string]int)
		var totalToolCalls int
		turnCtx, pauseGroup := harness.WithTurnTimeoutPauseGroup(ctx)
		lane.cancelMu.Lock()
		lane.activePauseGroup = pauseGroup
		lane.cancelMu.Unlock()
		clearPauseGroup := func() {
			lane.cancelMu.Lock()
			if lane.activePauseGroup == pauseGroup {
				lane.activePauseGroup = nil
			}
			lane.activeRunnerRunID = ""
			lane.cancelMu.Unlock()
		}
		var onQuestion func(context.Context, harness.QuestionRequest) (harness.QuestionResponse, error)
		var onPermission func(context.Context, harness.PermissionRequest) (harness.PermissionResponse, error)
		if isInteractiveQuestionSource(opts) {
			onQuestion = func(qCtx context.Context, req harness.QuestionRequest) (harness.QuestionResponse, error) {
				defer harness.PauseTurnTimeout(turnCtx)()
				return h.AskQuestion(qCtx, bot, req)
			}
			onPermission = func(pCtx context.Context, req harness.PermissionRequest) (harness.PermissionResponse, error) {
				defer harness.PauseTurnTimeout(turnCtx)()
				return h.RequestApproval(pCtx, bot, bot.EffectivePermissionMode(), req)
			}
		}
		lane.turnSentCount.Store(0)
		lane.turnSteeredByUser.Store(false)
		lane.turnSentAfterUserSteer.Store(0)
		lane.turnWorkAfterSend.Store(false)
		lane.turnMu.Lock()
		lane.activeSessionID, lane.activeTurn, lane.turnLastMsgID, lane.turnSentTexts = sess.ID, turnNum, "", nil
		lane.turnMu.Unlock()
		if liveStart := h.now(); !isSynthCompact && isUserDirectSource(opts) {
			h.startLiveTurn(lane, sess.ID, turnNum, liveStart)
			h.emitStatus(lane)
		}
		steerAllowed := !isSynthCompact && !isSlashPrompt(prompt) && harness.SupportsSteer(runner)
		lane.clearPendingReads()
		if !isSynthCompact && userMsgID != "" && opts.FromBotID == "" && !isInternalSystemWakeupSource(opts) {
			lane.addPendingInitialRead(userMsgID)
		}
		steerCh := lane.steer.begin(steerAllowed, sess.ID, turnNum)
		attT0 := h.now()
		turnAttachments, readOnlyPaths := h.MaterializeAttachmentsForBot(bot.ID, attachments)
		attachDur += h.now().Sub(attT0)
		attachMode, runID, trackInFlight := rec.attachRunID != "", "", !isSynthCompact && !isSlashCmd && h.store != nil
		var progressTracker *inFlightProgressTracker
		if attachMode {
			runID = rec.attachRunID
		} else if rec.inFlightRunID != "" {
			runID = rec.inFlightRunID
		} else {
			runID = makeBotTurnRunID(bot.ID, userMsgID)
		}
		if trackInFlight {
			inFlightTokHash := HashScopedTokenHex(scopedTok)
			if attachMode && strings.TrimSpace(rec.restoredScopedTokenHash) != "" {
				inFlightTokHash = strings.TrimSpace(rec.restoredScopedTokenHash)
			}
			turnStartAt := turnStart.UTC().Format(time.RFC3339Nano)
			if attachMode && attempt == 0 && rec.restoredTurnStart.IsZero() {
				turnStartAt = ""
			}
			inFlightMeta := botInFlightMeta{
				ScopedTokenHash:      inFlightTokHash,
				RotatedPrevSessionID: rotatedPrevSessionID,
				RotatedPrevTurns:     rotatedPrevTurns,
				CrossHostSuperseded:  crossHostSuperseded,
				PendingColdReason:    pendingColdReason,
				HandoffKind:          handoffKindMetaValue(handoffKind),
				TurnStartAt:          turnStartAt,
			}
			dbT0 := h.now()
			_ = h.store.UpsertInFlightRun(serializeBotInFlightRun(runID, bot, sess.ID, effectiveRuntimeSessionID, turnNum, userMsgID, prompt, attachments, opts, h.RunnerClient() != nil, rec.recoveryCount, inFlightMeta))
			sessionDbDur += h.now().Sub(dbT0)
			progressTracker = newInFlightProgressTracker(h.store, runID)
		}
		runBot := bot
		if !isSynthCompact {
			runBot.TimeoutSec = effectiveBotTurnTimeoutSec(runBot.TimeoutSec)
		}
		harnessStart := h.now()
		contextBuildMs := harnessStart.Sub(execStart).Milliseconds()
		if contextBuildMs < 0 {
			contextBuildMs = 0
		}
		if contextBuildMs >= 150 {
			h.LogDiag("warn", "perf", fmt.Sprintf("context_build_perf (%dms)", contextBuildMs), map[string]string{
				"runId":          runID,
				"botId":          bot.ID,
				"harness":        bot.Harness,
				"contextBuildMs": strconv.FormatInt(contextBuildMs, 10),
				"sessionDbMs":    strconv.FormatInt(max(int64(0), sessionDbDur.Milliseconds()), 10),
				"memSnapMs":      strconv.FormatInt(max(int64(0), memSnapDur.Milliseconds()), 10),
				"changedFilesMs": strconv.FormatInt(max(int64(0), buildMetrics.changedFilesDur.Milliseconds()), 10),
				"projCtxMs":      strconv.FormatInt(max(int64(0), projCtxDur.Milliseconds()), 10),
				"attachMs":       strconv.FormatInt(max(int64(0), attachDur.Milliseconds()), 10),
			})
		}
		var firstTokenOnce sync.Once
		var ttftMs atomic.Int64
		ttftMs.Store(-1)
		markFirstToken := func() {
			firstTokenOnce.Do(func() {
				ms := h.now().Sub(harnessStart).Milliseconds()
				if ms < 0 {
					ms = 0
				}
				ttftMs.Store(ms)
			})
		}
		emitTurnPerf := func(status, modelName string, res *harness.TurnResult, coldReason state.ColdReason, cacheHitRate *float64, usedRunnerd bool, toolCallCount int) {
			now := h.now()
			totalMs := now.Sub(turnStart).Milliseconds()
			harnessMs := now.Sub(harnessStart).Milliseconds()
			if totalMs < 0 {
				totalMs = 0
			}
			if harnessMs < 0 {
				harnessMs = 0
			}
			if attachMode && res != nil && res.DurationMs > 0 && harnessMs < res.DurationMs {
				harnessMs = res.DurationMs
			}
			var pauseWaitMs int64
			if res != nil && res.Timing != nil && res.Timing.PauseWaitMs > 0 {
				pauseWaitMs = res.Timing.PauseWaitMs
			}
			activeTotalMs := totalMs - pauseWaitMs
			if activeTotalMs < 0 {
				activeTotalMs = 0
			}
			ttft := ttftMs.Load()
			lvl := "info"
			if status != "ok" || ttft >= 5000 || activeTotalMs >= 60000 {
				lvl = "warn"
			}
			steps := 0
			if res != nil {
				steps = res.Usage.Steps
				if res.Timing != nil && res.Timing.ToolCalls > toolCallCount {
					toolCallCount = res.Timing.ToolCalls
				}
			}
			fields := map[string]string{
				"runId":          runID,
				"botId":          bot.ID,
				"sessionId":      sess.ID,
				"turn":           strconv.Itoa(turnNum),
				"harness":        bot.Harness,
				"status":         status,
				"usedRunnerd":    strconv.FormatBool(usedRunnerd),
				"steps":          strconv.Itoa(steps),
				"toolCalls":      strconv.Itoa(toolCallCount),
				"contextBuildMs": strconv.FormatInt(contextBuildMs, 10),
				"harnessMs":      strconv.FormatInt(harnessMs, 10),
				"totalMs":        strconv.FormatInt(totalMs, 10),
			}
			if modelName != "" {
				fields["model"] = modelName
			} else if bot.Model != "" {
				fields["model"] = bot.Model
			}
			if ttft >= 0 {
				fields["ttftMs"] = strconv.FormatInt(ttft, 10)
			}
			if cacheHitRate != nil {
				fields["cacheHitRate"] = strconv.FormatFloat(*cacheHitRate, 'f', 4, 64)
			}
			if coldReason != state.ColdReasonNone {
				fields["coldReason"] = string(coldReason)
			}
			if res != nil && res.Timing != nil {
				fields["poolReused"] = strconv.FormatBool(res.Timing.PoolReused)
				fields["acquireSpawnMs"] = strconv.FormatInt(res.Timing.AcquireSpawnMs, 10)
				fields["handshakeMs"] = strconv.FormatInt(res.Timing.HandshakeMs, 10)
				fields["sessionOpenMs"] = strconv.FormatInt(res.Timing.SessionOpenMs, 10)
				fields["toolMs"] = strconv.FormatInt(res.Timing.ToolMs, 10)
				fields["pauseWaitMs"] = strconv.FormatInt(res.Timing.PauseWaitMs, 10)
			}
			h.LogDiag(lvl, "perf", fmt.Sprintf("turn_perf %s (%dms)", status, totalMs), fields)
		}
		sysPromptAppend := h.buildMainTurnSystemPromptAppend(bot, platPath, isSlashCmd, isAutoCompact, isPebbleCompact)
		runOpts := harness.RunOptions{
			Bot: runBot, Prompt: effectivePrompt, Attachments: turnAttachments, SessionID: effectiveRuntimeSessionID, WorkspaceSandbox: bot.WorkspaceSandbox, InheritHostConfig: !h.StrictHarnessIsolation(), ReadOnlyPaths: readOnlyPaths, PermissionMode: bot.EffectivePermissionMode(), PlatformInstructionsPath: platPath, SystemPromptAppend: sysPromptAppend, MCPCommand: mcpCmd, MCPEnv: mcpEnv, ExtraEnv: extraEnv, RedactSecrets: vaultSecrets, ContextWindowTokens: effCtxWindow, AutoCompactThresholdPct: runAutoCompactThresholdPct, SteerCh: steerCh,
			OnText: func(chunk string) {
				if chunk != "" {
					markFirstToken()
					h.markLaneInitialRead(lane)
					h.liveAppendText(lane, chunk)
				}
				if opts.OnText != nil {
					opts.OnText(chunk)
				}
			},
			OnTextBreak: func() {
				h.liveSealProse(lane)
			},
			OnThought: func(chunk string) {
				if chunk != "" {
					markFirstToken()
					h.markLaneInitialRead(lane)
					h.liveAppendThought(lane, chunk)
				}
			},
			OnPlan: func(plan harness.PlanProgress) {
				h.emitLivePlan(lane, plan.Done, plan.Total, plan.Current)
			},
			OnUsage: func(usedTokens, windowTokens int) {
				if isAutoCompact || isSynthCompact || usedTokens <= 0 {
					return
				}
				h.emitLiveUsage(lane, sess.ID, usedTokens, windowTokens)
			},
			OnSteerConsumed: func() {
				h.markLaneSteeredRead(lane)
			},
			OnQuestion: onQuestion, OnPermission: onPermission,
			OnToolUse: func(toolName string) {
				toolName = normalizeHubToolName(toolName)
				if toolName == "" {
					return
				}
				markFirstToken()
				h.markLaneInitialRead(lane)
				toolMu.Lock()
				if toolCounts[toolName] == 0 {
					toolOrder = append(toolOrder, toolName)
				}
				toolCounts[toolName]++
				totalToolCalls++
				toolMu.Unlock()
				h.emitLiveToolStep(lane, bot.ID, toolName)
				if !isSendMessageToolName(toolName) && lane.turnSentCount.Load() > 0 {
					lane.turnWorkAfterSend.Store(true)
				}
				if opts.OnToolUse != nil {
					opts.OnToolUse(toolName)
				}
			},
		}
		if h.RunnerClient() != nil && (attachMode || trackInFlight) {
			lane.cancelMu.Lock()
			lane.activeRunnerRunID = runID
			lane.cancelMu.Unlock()
		}
		res, usedRunnerd, err := h.executeViaRunnerOrLocal(turnCtx, runID, state.InFlightOwnerBot, bot.ID, attachMode, trackInFlight, bot.Harness, runner, runOpts, 0, progressTracker)
		lane.steer.end()
		if err == nil {
			h.markLaneAllPendingRead(lane)
		} else {
			lane.clearPendingReads()
		}
		clearPauseGroup()
		lane.turnMu.Lock()
		lane.activeSessionID, lane.activeTurn = "", 0
		lane.turnMu.Unlock()
		liveSnap := h.endLiveTurn(lane)
		toolMu.Lock()
		tools := formatToolCounts(toolOrder, toolCounts)
		observedToolCalls := totalToolCalls
		toolMu.Unlock()
		if errors.Is(err, runnerd.ErrRunDetached) {
			progressTracker.flush(effectiveRuntimeSessionID)
			return nil, runnerd.ErrRunDetached
		}
		if attachMode && errors.Is(err, runnerd.ErrRunNotFound) {
			rec.attachRunID = ""
			if h.shouldAutoRecoverShutdown(isAutoCompact, isSlashCmd, rec.recoveryCount) {
				if h.store != nil {
					if cnt, incErr := h.store.IncrementInFlightRunRecovery(runID); incErr == nil {
						rec.recoveryCount = cnt
					} else {
						rec.recoveryCount++
					}
				} else {
					rec.recoveryCount++
				}
				rec.overridePrompt = buildCrashRecoveryPrompt(prompt, tools, "")
				rec.inFlightRunID = runID
				continue
			}
		}
		if err != nil {
			if errors.Is(context.Cause(ctx), errTurnHubShutdown) && h.shouldAutoRecoverShutdown(isAutoCompact, isSlashCmd, rec.recoveryCount) {
				rtID := effectiveRuntimeSessionID
				if res != nil && strings.TrimSpace(res.SessionID) != "" {
					rtID = strings.TrimSpace(res.SessionID)
				}
				progressTracker.flush(rtID)
				return nil, err
			}
			clearCurrentInFlight := func() {
				if trackInFlight || usedRunnerd {
					h.clearInFlightRun(runID, usedRunnerd)
				}
			}
			restorePendingColdReason := func() {
				if h.store != nil && sess.ID != "" && pendingColdReason != state.ColdReasonNone && gen == lane.sessionGen.Load() {
					_ = h.store.SetPendingColdReason(bot.ID, sess.ID, pendingColdReason)
				}
			}
			if isPebbleCompact {
				clearCurrentInFlight()
				if !errors.Is(ctx.Err(), context.Canceled) && gen == lane.sessionGen.Load() {
					classified := harness.ClassifyError(err, "")
					if classifySessionError(err) == sessionErrContextOverflow || classified.Kind == harness.ErrorKindRuntime {
						parsed := h.fallbackPebbleCompactionSummary(ctx, bot, sess)
						target := cachewindow.NormalizeTarget(bot.Harness, sess.Provider, sess.Model, bot.Model)
						modelName := strings.TrimSpace(sess.Model)
						if modelName == "" {
							modelName = bot.Model
						}
						if block, fErr := h.finalizePebbleCompaction(lane, bot, sess, target, modelName, autoCompactBeforeTokens, parsed, nil, false); fErr == nil {
							return &harness.TurnResult{BotID: bot.ID, SessionID: sess.ID, Text: fmt.Sprintf("Session compacted into block %s (%s).", block.ID, block.Topic)}, nil
						}
					}
					h.recordAutoCompactFailure(lane, sess.ID, bot.Harness, sess.TurnCount)
					h.LogDiag("warn", "turn", fmt.Sprintf("Pebble compaction failed: %v", err), map[string]string{
						"botId":     bot.ID,
						"sessionId": sess.ID,
						"harness":   bot.Harness,
						"err":       err.Error(),
					})
					if res != nil && strings.TrimSpace(res.Text) != "" {
						h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: sess.TurnCount, Tools: tools, From: "bot:" + bot.ID, Text: res.Text})
					}
				}
				restorePendingColdReason()
				return nil, err
			}
			if isAutoCompact {
				clearCurrentInFlight()
				if !errors.Is(ctx.Err(), context.Canceled) && gen == lane.sessionGen.Load() {
					h.recordAutoCompactFailure(lane, sess.ID, bot.Harness, sess.TurnCount)
					h.LogDiag("warn", "turn", fmt.Sprintf("Auto-compact failed: %v", err), map[string]string{
						"botId":     bot.ID,
						"sessionId": sess.ID,
						"harness":   bot.Harness,
						"err":       err.Error(),
					})
					if res != nil && strings.TrimSpace(res.Text) != "" {
						h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: sess.TurnCount, Tools: tools, From: "bot:" + bot.ID, Text: res.Text})
					}
				}
				restorePendingColdReason()
				return nil, err
			}
			userStopped := errors.Is(context.Cause(ctx), errTurnUserStopped)
			if resetMidFlight := gen != lane.sessionGen.Load(); resetMidFlight {
				if h.store != nil {
					commitIn := state.TurnOutcomeCommit{BotID: bot.ID, SessionID: sess.ID}
					if trackInFlight {
						commitIn.DeleteInFlightRunID = runID
					}
					if res != nil && res.SessionID != "" {
						switchedMidFlight := false
						if curSess, ok := h.store.GetSessionByID(sess.ID); ok && curSess.Status == "active" && curSess.Harness != "" && curSess.Harness != bot.Harness {
							switchedMidFlight = true
						}
						if !switchedMidFlight {
							commitIn.TurnUpdate = &state.TurnRecordUpdate{RuntimeSessionID: res.SessionID, Harness: bot.Harness, Model: bot.Model, PromptTitle: prompt}
						}
						if sess.ID != "" && bot.Harness != "" {
							b := binding
							b.OwnerKind, b.OwnerID, b.Harness, b.RuntimeSessionID, b.LastModel, b.HostID, b.UpdatedAt = state.HarnessBindingOwnerSession, sess.ID, bot.Harness, res.SessionID, bot.Model, localHost, h.now().UTC().Format(state.FixedWidthUTCFormat)
							commitIn.Binding = &b
							commitIn.AdvanceBindingSeq = effectiveRuntimeSessionID == ""
						}
					}
					if userStopped {
						commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "system", Text: "Stopped", OriginHost: localHost})
					} else if errors.Is(ctx.Err(), context.Canceled) {
						commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", formatCancelReason(ctx, err)), OriginHost: localHost})
					}
					if commitRes, cErr := h.store.CommitTurnOutcome(commitIn); cErr == nil {
						if commitIn.TurnUpdate != nil || commitIn.Binding != nil {
							h.InvalidateBotStatusCache(bot.ID)
						}
						h.publishCommittedMessages(commitRes)
					} else {
						clearCurrentInFlight()
					}
					if usedRunnerd {
						h.ackRunnerRun(runID)
					}
				} else {
					if userStopped {
						h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "system", Text: "Stopped"})
					} else if errors.Is(ctx.Err(), context.Canceled) {
						h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", formatCancelReason(ctx, err))})
					}
					clearCurrentInFlight()
				}
				return nil, err
			}
			if errors.Is(ctx.Err(), context.Canceled) {
				if h.store != nil {
					commitIn := state.TurnOutcomeCommit{BotID: bot.ID, SessionID: sess.ID}
					if trackInFlight {
						commitIn.DeleteInFlightRunID = runID
					}
					if res != nil && res.SessionID != "" && res.SessionID != effectiveRuntimeSessionID {
						commitIn.TurnUpdate = &state.TurnRecordUpdate{RuntimeSessionID: res.SessionID, Harness: bot.Harness, Model: bot.Model, PromptTitle: prompt}
						if sess.ID != "" && bot.Harness != "" {
							b := binding
							b.OwnerKind, b.OwnerID, b.Harness, b.RuntimeSessionID, b.LastModel, b.HostID, b.UpdatedAt = state.HarnessBindingOwnerSession, sess.ID, bot.Harness, res.SessionID, bot.Model, localHost, h.now().UTC().Format(state.FixedWidthUTCFormat)
							commitIn.Binding = &b
							commitIn.AdvanceBindingSeq = effectiveRuntimeSessionID == ""
						}
					}
					if res != nil && strings.TrimSpace(res.Text) != "" {
						commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "internal", From: "bot:" + bot.ID, Text: res.Text})
					}
					if userStopped {
						var iae *harness.InterruptedAfterError
						if errors.As(err, &iae) && strings.TrimSpace(iae.Cause) != "" {
							commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", iae.Cause), OriginHost: localHost})
						}
						commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "system", Text: "Stopped", OriginHost: localHost})
					} else {
						commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", formatCancelReason(ctx, err)), OriginHost: localHost})
					}
					if commitIn.Binding == nil && pendingColdReason != state.ColdReasonNone {
						commitIn.SetPendingColdReason = pendingColdReason
					}
					if commitRes, cErr := h.store.CommitTurnOutcome(commitIn); cErr == nil {
						if commitIn.TurnUpdate != nil || commitIn.Binding != nil {
							h.InvalidateBotStatusCache(bot.ID)
						}
						h.publishCommittedMessages(commitRes)
					} else {
						if commitIn.Binding == nil {
							restorePendingColdReason()
						}
						clearCurrentInFlight()
					}
					if usedRunnerd {
						h.ackRunnerRun(runID)
					}
				} else {
					if res != nil && strings.TrimSpace(res.Text) != "" {
						h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, From: "bot:" + bot.ID, Text: res.Text})
					}
					if userStopped {
						var iae *harness.InterruptedAfterError
						if errors.As(err, &iae) && strings.TrimSpace(iae.Cause) != "" {
							h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", iae.Cause)})
						}
						h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "system", Text: "Stopped"})
					} else {
						h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", formatCancelReason(ctx, err))})
					}
					clearCurrentInFlight()
				}
				if !userStopped {
					reason := formatCancelReason(ctx, err)
					h.LogDiag("warn", "turn", fmt.Sprintf("Turn execution cancelled: %s", reason), map[string]string{
						"botId":     bot.ID,
						"sessionId": sess.ID,
						"harness":   bot.Harness,
						"err":       reason,
					})
				}
				emitTurnPerf("cancelled", "", res, state.ColdReasonNone, nil, usedRunnerd, observedToolCalls)
				if !isAutoCompact && gen == lane.sessionGen.Load() {
					h.rearmPreExpiryWarmForSession(lane, bot, sess.ID, gen)
				}
				return nil, err
			}
			if !fatalSessionRetried && h.store != nil && (handoffKind == handoffDelta || isMissingRuntimeSessionError(err)) && !modelSwitch.ModelChanged && effectiveRuntimeSessionID != "" && isFatalSessionError(err) {
				fatalSessionRetried = true
				retryColdReason = state.ColdReasonResumeFailedFallback
				if res != nil && strings.TrimSpace(res.Text) != "" {
					h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, From: "bot:" + bot.ID, Text: res.Text})
				}
				_ = h.store.ClearSessionHarnessRuntimeWithReason(sess.ID, bot.Harness, state.ColdReasonResumeFailedFallback)
				h.InvalidateBotStatusCache(bot.ID)
				log.Printf("[pebble] runtime session %s for bot=%s harness=%s could not be resumed (%v); retrying in a fresh session with handoff context", effectiveRuntimeSessionID, bot.ID, bot.Harness, err)
				clearCurrentInFlight()
				rec.attachRunID, rec.inFlightRunID = "", ""
				h.emitStatus(lane)
				continue
			}
			if !fatalSessionRetried && h.store != nil && !modelSwitch.ModelChanged && effectiveRuntimeSessionID != "" && isFatalSessionError(err) {
				fatalSessionRetried = true
				retryColdReason = state.ColdReasonContextOverflowReset
				if res != nil && strings.TrimSpace(res.Text) != "" {
					h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, From: "bot:" + bot.ID, Text: res.Text})
				}
				errMsg := fmt.Sprintf("Execution failed: %v", err)
				if !isInternalSystemWakeupSource(opts) {
					summaryPrompt := prompt
					if strings.TrimSpace(opts.displayText) != "" {
						summaryPrompt = opts.displayText
					}
					errMsg = fmt.Sprintf("Execution failed (%s): %v", firstLineSummary(summaryPrompt, 80), err)
				}
				h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "error", Text: errMsg})
				h.LogDiag("warn", "harness", fmt.Sprintf("Session error detected; archiving session and retrying: %v", err), map[string]string{
					"botId":     bot.ID,
					"sessionId": sess.ID,
					"harness":   bot.Harness,
					"err":       err.Error(),
				})
				_, _, _ = h.store.ArchiveSessionByID(sess.ID, "error", err.Error(), "")
				h.InvalidateBotStatusCache(bot.ID)
				h.triggerSessionFlushAsync(bot.ID, sess.ID, "session_overflow")
				h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Role: "system", From: "system", Text: fmt.Sprintf("Session error detected; archived previous session (%s) and retrying in a new session.", sess.ID)})
				clearCurrentInFlight()
				rec.attachRunID, rec.inFlightRunID = "", ""
				h.emitStatus(lane)
				continue
			}
			toolCount := len(tools)
			if res != nil && len(res.Tools) > toolCount {
				toolCount = len(res.Tools)
			}
			if sentCount := lane.turnSentCount.Load(); transientRetries < maxTransientTurnRetries && !h.isClosed() && shouldRetryTransientTurn(ctx, err, toolCount, sentCount) {
				delay, classified := h.retryBackoffDuration(transientRetries), harness.ClassifyError(err, "")
				log.Printf("[pebble] transient error on bot=%s (attempt %d/%d, kind=%s): %v; retrying in %s", bot.ID, transientRetries+1, maxTransientTurnRetries+1, classified.Kind, err, delay)
				h.LogDiag("warn", "turn", fmt.Sprintf("transient_error_retry attempt=%d/%d kind=%s: %v", transientRetries+1, maxTransientTurnRetries+1, classified.Kind, err), map[string]string{
					"runId":     runID,
					"botId":     bot.ID,
					"sessionId": sess.ID,
					"harness":   bot.Harness,
					"attempt":   strconv.Itoa(transientRetries + 1),
					"kind":      string(classified.Kind),
					"delayMs":   strconv.FormatInt(delay.Milliseconds(), 10),
					"err":       err.Error(),
				})
				transientRetries++
				h.emitStatus(lane)
				if sleepErr := sleepWithContext(ctx, delay); sleepErr != nil {
					if errors.Is(context.Cause(ctx), errTurnHubShutdown) && h.shouldAutoRecoverShutdown(isAutoCompact, isSlashCmd, rec.recoveryCount) {
						return nil, sleepErr
					}
					if errors.Is(context.Cause(ctx), errTurnUserStopped) {
						h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %v", err)})
						h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "system", Text: "Stopped"})
						restorePendingColdReason()
						clearCurrentInFlight()
						return nil, sleepErr
					}
					h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", formatCancelReason(ctx, sleepErr))})
					restorePendingColdReason()
					clearCurrentInFlight()
					return nil, sleepErr
				}
				if gen != lane.sessionGen.Load() {
					h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %v", err)})
					clearCurrentInFlight()
					return nil, err
				}
				restorePendingColdReason()
				clearCurrentInFlight()
				rec.attachRunID, rec.inFlightRunID = "", ""
				continue
			}
			if h.store != nil {
				commitIn := state.TurnOutcomeCommit{BotID: bot.ID, SessionID: sess.ID}
				if trackInFlight {
					commitIn.DeleteInFlightRunID = runID
				}
				if !modelSwitch.ModelChanged && res != nil && res.SessionID != "" && res.SessionID != effectiveRuntimeSessionID {
					commitIn.TurnUpdate = &state.TurnRecordUpdate{RuntimeSessionID: res.SessionID, Harness: bot.Harness, Model: bot.Model, PromptTitle: prompt}
					if sess.ID != "" && bot.Harness != "" {
						b := binding
						b.OwnerKind, b.OwnerID, b.Harness, b.RuntimeSessionID, b.LastModel, b.HostID, b.UpdatedAt = state.HarnessBindingOwnerSession, sess.ID, bot.Harness, res.SessionID, bot.Model, localHost, h.now().UTC().Format(state.FixedWidthUTCFormat)
						commitIn.Binding = &b
						commitIn.AdvanceBindingSeq = effectiveRuntimeSessionID == ""
					}
				}
				if commitIn.Binding == nil && pendingColdReason != state.ColdReasonNone {
					commitIn.SetPendingColdReason = pendingColdReason
				}
				if res != nil && strings.TrimSpace(res.Text) != "" {
					commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "internal", From: "bot:" + bot.ID, Text: res.Text})
				}
				commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %v", err), OriginHost: localHost})
				if commitRes, cErr := h.store.CommitTurnOutcome(commitIn); cErr == nil {
					if commitIn.TurnUpdate != nil || commitIn.Binding != nil {
						h.InvalidateBotStatusCache(bot.ID)
					}
					h.publishCommittedMessages(commitRes)
				} else {
					if commitIn.Binding == nil {
						restorePendingColdReason()
					}
					clearCurrentInFlight()
				}
				if usedRunnerd {
					h.ackRunnerRun(runID)
				}
			} else {
				if res != nil && strings.TrimSpace(res.Text) != "" {
					h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, From: "bot:" + bot.ID, Text: res.Text})
				}
				h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %v", err)})
				clearCurrentInFlight()
			}
			h.LogDiag("error", "turn", fmt.Sprintf("Turn execution failed: %v", err), map[string]string{
				"botId":     bot.ID,
				"sessionId": sess.ID,
				"harness":   bot.Harness,
				"err":       err.Error(),
			})
			emitTurnPerf("error", "", res, state.ColdReasonNone, nil, usedRunnerd, observedToolCalls)
			if !isAutoCompact && gen == lane.sessionGen.Load() {
				h.rearmPreExpiryWarmForSession(lane, bot, sess.ID, gen)
			}
			return nil, err
		}
		genChanged := gen != lane.sessionGen.Load()
		if isSynthCompact && genChanged {
			h.InvalidateBotStatusCache(bot.ID)
			return res, nil
		}
		isCompactTurn, target := isSynthCompact || harness.IsCompactCommand(prompt), cachewindow.NormalizeTarget(bot.Harness, res.Provider, res.Model, bot.Model)
		actualContextTokens := res.Usage.ContextTokens()
		if isCompactTurn {
			if res.Usage.ContextUsedTokens > 0 {
				actualContextTokens = res.Usage.ContextUsedTokens
			} else {
				actualContextTokens = 0
			}
		}
		firstTotal, firstCacheRead, firstCacheWrite, firstExact := res.Usage.FirstStepTelemetry()
		firstStepContextTokens := res.Usage.FirstStepContextTokens()
		if isCompactTurn {
			firstStepContextTokens = 0
		}
		contextUnknown, modelToSave := !firstExact && actualContextTokens == 0, strings.TrimSpace(res.Model)
		if modelToSave == "" {
			modelToSave = bot.Model
		}
		harness.EnsureUsageCost(modelToSave, &res.Usage)
		touchAtTime := h.now().UTC()
		touchAtRFC3339, hasLLMUsage, harnessSwitchedMidFlight, modelSwitchedMidFlight := touchAtTime.Format(time.RFC3339), actualContextTokens > 0 || res.Usage.InputTokens > 0 || res.Usage.CacheReadTokens > 0 || res.Usage.CacheWriteTokens > 0, false, false
		if genChanged {
			h.lanesMu.RLock()
			curLaneBot := lane.bot
			h.lanesMu.RUnlock()
			if curLaneBot.Harness != bot.Harness {
				harnessSwitchedMidFlight = true
			} else if !sameConfiguredModelIdentity(bot.Harness, bot.Model, curLaneBot.Model, bot.Env) {
				modelSwitchedMidFlight = true
			}
			if !harnessSwitchedMidFlight && h.store != nil && sess.ID != "" {
				if curSess, ok := h.store.GetSessionByID(sess.ID); ok && curSess.Status == "active" && curSess.Harness != "" && curSess.Harness != bot.Harness {
					harnessSwitchedMidFlight = true
				}
			}
		}
		prevRawTarget, hasPrevRawTarget := resolveLastExecutedRawTarget(bot.Harness, sess.Harness, sess.Provider, sess.Model, binding, hasBinding)
		sameTarget := !modelSwitch.ModelChanged && !modelSwitch.ProviderChanged && handoffKind == handoffNone && hasPrevRawTarget &&
			(prevRawTarget.Key() == target.Key() || (prevRawTarget.Harness == target.Harness && prevRawTarget.Provider == target.Provider && sameModelIdentity(bot.Harness, prevRawTarget, target, modelToSave, bot.Env)))
		targetChanged := !sameTarget || modelSwitch.ModelChanged || modelSwitch.ProviderChanged
		bindingCacheTouchAt, bindingCacheTTLSec, detectedCacheTTLSec := binding.LastCacheTouchAt, binding.LastCacheTTLSec, 0
		if targetChanged {
			bindingCacheTTLSec = 0
		}
		if res.Usage.EffectiveCacheWrite1hTokens() >= cachewindow.MinCacheWrite1hTokens {
			detectedCacheTTLSec = 3600
		}
		if isCompactTurn || modelSwitchedMidFlight {
			bindingCacheTouchAt, bindingCacheTTLSec = "", 0
		} else if hasLLMUsage {
			bindingCacheTouchAt = touchAtRFC3339
			if detectedCacheTTLSec > 0 {
				bindingCacheTTLSec = detectedCacheTTLSec
			}
		}
		var turnUpd state.TurnRecordUpdate
		if h.store != nil && sess.ID != "" {
			turnUpd = state.TurnRecordUpdate{PromptTitle: prompt, CostUSD: res.Usage.CostUSD, TouchAt: touchAtRFC3339, IncrementTurn: !isAutoCompact}
			if !harnessSwitchedMidFlight {
				turnUpd.RuntimeSessionID, turnUpd.Harness, turnUpd.Provider, turnUpd.Model, turnUpd.InputTokens, turnUpd.CacheReadTokens, turnUpd.CacheWriteTokens, turnUpd.ContextTokens, turnUpd.ContextWindowTokens, turnUpd.ContextUnknown, turnUpd.CacheTTLSec = res.SessionID, bot.Harness, target.Provider, modelToSave, res.Usage.InputTokens, res.Usage.CacheReadTokens, res.Usage.CacheWriteTokens, actualContextTokens, res.Usage.ContextWindowTokens, contextUnknown, detectedCacheTTLSec
				if targetChanged && detectedCacheTTLSec <= 0 {
					turnUpd.ClearCacheTTLSec = true
				}
				if modelSwitch.ModelChanged && res.Usage.ContextWindowTokens <= 0 {
					turnUpd.ClearContextWindow = true
				}
				if modelSwitchedMidFlight {
					turnUpd.ContextWindowTokens, turnUpd.ClearContextWindow, turnUpd.ClearCacheTouchAt = 0, true, true
				}
				if isCompactTurn {
					turnUpd.ClearContextTokens, turnUpd.ClearCacheTouchAt = true, true
				}
			}
		}
		if isPebbleCompact {
			res.Tools = tools
			if strings.TrimSpace(res.Text) != "" {
				h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: sess.TurnCount, From: "bot:" + bot.ID, Text: res.Text, Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: res.GenerationDurationMs(), CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, ColdReason: state.ColdReasonAutoCompacted})
			}
			if usedRunnerd {
				h.ackRunnerRun(runID)
			}
			var compactWarmHit *bool
			if compactTelemetry := firstCacheRead > 0 || firstCacheWrite > 0 || (firstTotal > 0 && harnessSupportsCacheTelemetry(bot.Harness)); firstExact && compactTelemetry && firstTotal > 0 {
				hit := firstCacheRead >= cachewindow.MinClassifyCacheRead
				compactWarmHit = &hit
			}
			parsed := parsePebbleCompactOutput(res.Text)
			block, fErr := h.finalizePebbleCompaction(lane, bot, sess, target, modelToSave, autoCompactBeforeTokens, parsed, compactWarmHit, opts.pebbleCompactStageOnCold)
			if fErr != nil {
				return nil, fErr
			}
			return &harness.TurnResult{
				BotID:      bot.ID,
				SessionID:  sess.ID,
				Text:       fmt.Sprintf("Session compacted into block %s (%s).", block.ID, block.Topic),
				Tools:      tools,
				Usage:      res.Usage,
				DurationMs: res.DurationMs,
			}, nil
		}
		if isAutoCompact {
			res.Tools = tools
			if h.store != nil && sess.ID != "" {
				commitIn := state.TurnOutcomeCommit{
					BotID:                bot.ID,
					SessionID:            sess.ID,
					TurnUpdate:           &turnUpd,
					SetPendingColdReason: state.ColdReasonAutoCompacted,
					EmitOutboxKind:       "turn_committed",
					EmitOutboxPayload:    marshalTurnOutboxPayload(bot.ID, sess.ID, bot.Harness, sess.TurnCount, state.ColdReasonAutoCompacted),
				}
				if trackInFlight {
					commitIn.DeleteInFlightRunID = runID
				}
				if strings.TrimSpace(res.Text) != "" {
					commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: sess.TurnCount, Role: "internal", From: "bot:" + bot.ID, Text: res.Text, Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: res.GenerationDurationMs(), CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, ColdReason: state.ColdReasonAutoCompacted})
				}
				if bot.Harness != "" {
					boundRuntimeID := strings.TrimSpace(res.SessionID)
					if boundRuntimeID == "" {
						boundRuntimeID = effectiveRuntimeSessionID
					}
					compactWindow := res.Usage.ContextWindowTokens
					if compactWindow <= 0 {
						compactWindow = prevContextWindowForSwitch
					}
					nextBinding := binding
					nextBinding.OwnerKind = state.HarnessBindingOwnerSession
					nextBinding.OwnerID = sess.ID
					nextBinding.Harness = bot.Harness
					nextBinding.RuntimeSessionID = boundRuntimeID
					nextBinding.LastProvider = target.Provider
					nextBinding.LastModel = modelToSave
					nextBinding.LastContextTokens = actualContextTokens
					nextBinding.LastContextWindowTokens = compactWindow
					nextBinding.LastCacheTouchAt = bindingCacheTouchAt
					nextBinding.LastCacheTTLSec = bindingCacheTTLSec
					nextBinding.HostID = localHost
					nextBinding.LastColdReason = state.ColdReasonAutoCompacted
					nextBinding.UpdatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
					commitIn.Binding = &nextBinding
					commitIn.AdvanceBindingSeq = true
				}
				commitRes, saveErr := h.store.CommitTurnOutcome(commitIn)
				if saveErr != nil {
					return res, fmt.Errorf("turn succeeded but failed to persist session: %w", saveErr)
				}
				if harnessSwitchedMidFlight || modelSwitchedMidFlight {
					h.InvalidateBotStatusCache(bot.ID)
				} else if commitRes.Session != nil {
					h.updateCachedBotSession(bot.ID, *commitRes.Session, bot.Harness, bot.Model)
				}
				if usedRunnerd {
					h.ackRunnerRun(runID)
				}
			} else if strings.TrimSpace(res.Text) != "" {
				h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: sess.TurnCount, From: "bot:" + bot.ID, Text: res.Text, Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: res.GenerationDurationMs(), CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, ColdReason: state.ColdReasonAutoCompacted})
			}
			var compactWarmHit *bool
			if compactTelemetry := firstCacheRead > 0 || firstCacheWrite > 0 || (firstTotal > 0 && harnessSupportsCacheTelemetry(bot.Harness)); firstExact && compactTelemetry && firstTotal > 0 {
				hit := firstCacheRead >= cachewindow.MinClassifyCacheRead
				compactWarmHit = &hit
			}
			h.finishAutoCompact(lane, bot, sess, target, modelToSave, autoCompactBeforeTokens, actualContextTokens, compactWarmHit)
			return res, nil
		}
		telemetryPresent := firstCacheRead > 0 || firstCacheWrite > 0 || (firstTotal > 0 && harnessSupportsCacheTelemetry(bot.Harness))
		var cacheHitRate *float64
		coldFreshRuntime := effectiveRuntimeSessionID == "" || handoffKind == handoffSeed || modelSwitch.ForceFreshRuntime || fatalSessionRetried
		if !isCompactTurn && firstExact && telemetryPresent && firstTotal > 0 && (firstTotal >= cachewindow.MinClassifyContextTokens || turnNum > 1 || firstCacheRead > 0) {
			rate := float64(firstCacheRead) / float64(firstTotal)
			if rate < 0 {
				rate = 0
			} else if rate > 1 {
				rate = 1
			}
			rounded := math.Round(rate*10000) / 10000
			cacheHitRate = &rounded
		}
		turnIdleSec := -1
		if prevCacheTouchAt != "" {
			if lastTouch, ok := parseTimestamp(prevCacheTouchAt); ok {
				if sec := int(turnStart.Sub(lastTouch).Seconds()); sec >= 0 {
					turnIdleSec = sec
				}
			}
		}
		var resolvedTTL cachewindow.ResolvedTTL
		resolveCurrentTTL := func() cachewindow.ResolvedTTL {
			if resolvedTTL.TTLSec > 0 {
				return resolvedTTL
			}
			var prof cachewindow.Profile
			if h.store != nil {
				if sp, found, err := h.store.GetCacheWindowProfile(target.Key()); err == nil && found {
					prof = stateProfileToCacheWindow(sp)
				}
			}
			sessionTTL := sess.LastCacheTTLSec
			if sessionTTL <= 0 && hasBinding {
				sessionTTL = binding.LastCacheTTLSec
			}
			resolvedTTL = cachewindow.ResolveTTL(cachewindow.ResolveTTLInput{
				Target:             target,
				Profile:            prof,
				SessionCacheTTLSec: sessionTTL,
				ManualTTLSec:       sc.EffectiveManualTTLForHarness(bot.Harness),
				FallbackTTLSec:     sc.EffectiveFallbackTTLSec(),
			})
			return resolvedTTL
		}
		var coldReason state.ColdReason
		switch {
		case retryColdReason == state.ColdReasonResumeFailedFallback:
			coldReason = state.ColdReasonResumeFailedFallback
		case retryColdReason == state.ColdReasonContextOverflowReset:
			coldReason = state.ColdReasonContextOverflowReset
		case rotatedPrevSessionID != "":
			coldReason = state.ColdReasonAutoRotated
		case missingRuntimeCleared:
			coldReason = state.ColdReasonMissingRuntimeSession
		case crossHostSuperseded:
			coldReason = state.ColdReasonCrossHostSuperseded
		case pendingColdReason != state.ColdReasonNone:
			coldReason = pendingColdReason
		case modelSwitch.ForceFreshRuntime || isModelSwitchHandoff:
			coldReason = state.ColdReasonModelSwitched
		case handoffKind == handoffSeed:
			if hasOtherHarnessBinding || (sess.Harness != "" && !strings.EqualFold(strings.TrimSpace(sess.Harness), strings.TrimSpace(bot.Harness))) {
				coldReason = state.ColdReasonHarnessSwitched
			} else {
				coldReason = state.ColdReasonMissingRuntimeSession
			}
		case state.NormalizeColdReason(res.PoolColdReason) != state.ColdReasonNone && (cacheHitRate == nil || *cacheHitRate == 0.0):
			coldReason = state.NormalizeColdReason(res.PoolColdReason)
		case turnNum > 1 && coldFreshRuntime && cacheHitRate != nil && *cacheHitRate == 0.0:
			coldReason = state.ColdReasonMissingRuntimeSession
		case !coldFreshRuntime && agentsInstructionsChanged && cacheHitRate != nil && *cacheHitRate == 0.0:
			coldReason = state.ColdReasonInstructionsUpdated
		case !coldFreshRuntime && cacheHitRate != nil && *cacheHitRate == 0.0:
			ttl := resolveCurrentTTL()
			if turnIdleSec >= 0 && ttl.TTLSec > 0 && turnIdleSec < ttl.TTLSec && ttl.CacheMode != cachewindow.CacheModeExplicit {
				coldReason = state.ColdReasonImplicitCacheMiss
			} else {
				coldReason = state.ColdReasonProviderTTLExpired
			}
		case isFreshSession:
			coldReason = state.ColdReasonNewSession
		}
		if turnNum > 1 && !coldFreshRuntime && !isCompactTurn && turnIdleSec >= 0 && firstCacheRead == 0 && firstExact && telemetryPresent && firstTotal > 0 {
			if ttl := resolveCurrentTTL(); ttl.TTLSec > 0 && turnIdleSec < ttl.TTLSec {
				prevTurnCold := hasBinding && state.NormalizeColdReason(string(binding.LastColdReason)) != state.ColdReasonNone
				log.Printf("[pebble] acp_resume_diag bot=%s session=%s harness=%s model=%s reusedProc=%t prevTurnCold=%t poolColdReason=%s idleSec=%d ttlSec=%d firstStepContextTokens=%d turnCacheReadTokens=%d coldReason=%s",
					bot.ID, sess.ID, bot.Harness, modelToSave, res.PoolReused, prevTurnCold, strings.TrimSpace(res.PoolColdReason), turnIdleSec, ttl.TTLSec, firstStepContextTokens, res.Usage.CacheReadTokens, coldReason)
			}
		}
		if coldReason != state.ColdReasonNone {
			fields := map[string]string{
				"bot":             bot.ID,
				"session":         sess.ID,
				"harness":         bot.Harness,
				"model":           modelToSave,
				"reason":          string(coldReason),
				"idle_sec":        strconv.Itoa(turnIdleSec),
				"first_step_ctx":  strconv.Itoa(firstStepContextTokens),
				"turn_cache_read": strconv.Itoa(res.Usage.CacheReadTokens),
				"pool_reused":     strconv.FormatBool(res.PoolReused),
			}
			if detail := strings.TrimSpace(res.PoolEvictDetail); detail != "" {
				fields["detail"] = detail
			}
			h.logCacheDiag(coldTurnDiagLevel(coldReason), "cold_turn", fields)
		}
		if coldReason != state.ColdReasonNone && coldReason != state.ColdReasonNewSession {
			detail := strings.TrimSpace(res.PoolEvictDetail)
			if detail != "" {
				log.Printf("[pebble] cold turn bot=%s session=%s harness=%s reason=%s detail=%s", bot.ID, sess.ID, bot.Harness, coldReason, detail)
			} else {
				log.Printf("[pebble] cold turn bot=%s session=%s harness=%s reason=%s", bot.ID, sess.ID, bot.Harness, coldReason)
			}
			coldFields := map[string]string{
				"runId":      runID,
				"botId":      bot.ID,
				"sessionId":  sess.ID,
				"harness":    bot.Harness,
				"coldReason": string(coldReason),
			}
			if detail != "" {
				coldFields["poolEvictDetail"] = detail
			}
			coldLvl := "info"
			if isUnexpectedColdReason(coldReason) {
				coldLvl = "warn"
			}
			h.LogDiag(coldLvl, "cache", fmt.Sprintf("cold_turn %s", coldReason), coldFields)
		}
		var receiptIDs []string
		if h.store != nil && (len(pendingReceipts) > 0 || len(pendingTasks) > 0) {
			receiptIDs = make([]string, 0, len(pendingReceipts)+len(pendingTasks))
			for _, pr := range pendingReceipts {
				receiptIDs = append(receiptIDs, pr.ID)
			}
			for _, pt := range pendingTasks {
				receiptIDs = append(receiptIDs, pt.ID)
			}
		}
		res.Tools = tools
		genDurMs := res.GenerationDurationMs()
		var (
			updateTurnMetaID string
			updateTurnMeta   *state.MessageTurnMeta
			appendMsgs       []state.ChatMessage
		)
		if opts.FromBotID != "" {
			if strings.TrimSpace(res.Text) != "" {
				appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Role: "bot_out", From: "bot:" + bot.ID, To: "bot:" + opts.FromBotID, Text: res.Text, Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: genDurMs, CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, FirstStepContextTokens: firstStepContextTokens, CacheHitRate: cacheHitRate, ColdReason: coldReason, OriginHost: localHost})
			}
		} else {
			sentCount, steeredByUser := lane.turnSentCount.Load(), lane.turnSteeredByUser.Load()
			userVisibleTurn, sentForReply := isUserDirectSource(opts) || steeredByUser, sentCount
			if steeredByUser {
				sentForReply = lane.turnSentAfterUserSteer.Load()
			}
			lane.turnMu.Lock()
			lastMsgID, sentTexts := lane.turnLastMsgID, append([]string(nil), lane.turnSentTexts...)
			lane.turnMu.Unlock()
			trimmedText := strings.TrimSpace(res.Text)
			quietMarker := isNoReplyMarker(trimmedText)
			dupOfOutbound := false
			if trimmedText != "" && !quietMarker {
				for _, st := range sentTexts {
					if st == trimmedText {
						dupOfOutbound = true
						break
					}
				}
			}
			promotePostSendReply := false
			if userVisibleTurn && sentForReply > 0 && lane.turnWorkAfterSend.Load() && trimmedText != "" && !quietMarker && !dupOfOutbound {
				if previewFinal, _ := liveSnap.finalizeTurnTexts(res.Text); strings.TrimSpace(previewFinal) != "" && !isNoReplyMarker(previewFinal) {
					previewDup := false
					for _, st := range sentTexts {
						if st == strings.TrimSpace(previewFinal) {
							previewDup = true
							break
						}
					}
					promotePostSendReply = !previewDup
				}
			}
			agentReplyTools, agentReplyDurMs := tools, res.DurationMs
			if liveSnap != nil && liveSnap.hadSteerCheckpoint {
				agentReplyTools = append([]string(nil), liveSnap.Tools...)
				agentReplyDurMs = max(int64(0), h.now().UnixMilli()-liveSnap.StartedAt)
			}
			if !promotePostSendReply && sentCount > 0 && (sentForReply > 0 || !userVisibleTurn || trimmedText == "" || quietMarker) {
				updateTurnMetaID = lastMsgID
				updateTurnMeta = &state.MessageTurnMeta{Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: genDurMs, CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, FirstStepContextTokens: firstStepContextTokens, CacheHitRate: cacheHitRate, Stage: opts.Stage, ColdReason: coldReason}
			}
			newInternalAuditMsg := func() state.ChatMessage {
				msg := state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Role: "internal", From: "bot:" + bot.ID, Text: res.Text, Tools: tools, DurationMs: res.DurationMs}
				if updateTurnMeta == nil {
					msg.GenerationDurationMs = genDurMs
					msg.CostUSD = res.Usage.CostUSD
					msg.InputTokens = res.Usage.InputTokens
					msg.OutputTokens = res.Usage.OutputTokens
					msg.CacheReadTokens = res.Usage.CacheReadTokens
					msg.CacheWriteTokens = res.Usage.CacheWriteTokens
					msg.ContextTokens = actualContextTokens
					msg.FirstStepContextTokens = firstStepContextTokens
					msg.CacheHitRate = cacheHitRate
					msg.ColdReason = coldReason
				}
				return msg
			}
			if trimmedText != "" {
				if userVisibleTurn {
					if sentForReply > 0 && !promotePostSendReply {
						if quietMarker {
							appendMsgs = append(appendMsgs, newInternalAuditMsg())
						} else if !dupOfOutbound {
							msg := newInternalAuditMsg()
							msg.Tools = agentReplyTools
							msg.DurationMs = agentReplyDurMs
							msg.OriginHost = localHost
							appendMsgs = append(appendMsgs, msg)
						}
					} else {
						if finalText, processTrace := liveSnap.finalizeTurnTexts(res.Text); isNoReplyMarker(finalText) {
							appendMsgs = append(appendMsgs, newInternalAuditMsg())
							if (len(agentReplyTools) > 0 || processTrace != "") && !isSlashCmd {
								appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Role: "internal", From: "bot:" + bot.ID, Text: processTrace, Tools: agentReplyTools, DurationMs: agentReplyDurMs, OriginHost: localHost})
								appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Role: "system", From: "system", Text: "No response returned.", Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: genDurMs, CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, FirstStepContextTokens: firstStepContextTokens, CacheHitRate: cacheHitRate, ColdReason: coldReason, OriginHost: localHost})
							}
						} else {
							var nextSteps *state.NextStepCard
							if !isSlashCmd {
								finalText, nextSteps = extractNextStepCard(finalText)
								if processTrace != "" {
									processTrace, _ = extractNextStepCard(processTrace)
								}
							}
							if quietMarker || nextSteps != nil {
								res.Text = finalText
							}
							if len(agentReplyTools) > 0 || processTrace != "" {
								appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Role: "internal", From: "bot:" + bot.ID, Text: processTrace, Tools: agentReplyTools, DurationMs: agentReplyDurMs, OriginHost: localHost})
							}
							appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Role: "assistant", From: "bot:" + bot.ID, Text: finalText, NextSteps: nextSteps, Stage: opts.Stage, Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: genDurMs, CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, FirstStepContextTokens: firstStepContextTokens, CacheHitRate: cacheHitRate, ColdReason: coldReason, OriginHost: localHost})
						}
					}
				} else {
					if quietMarker {
						appendMsgs = append(appendMsgs, newInternalAuditMsg())
					} else {
						appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Role: "internal", From: "bot:" + bot.ID, Text: res.Text, Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: genDurMs, CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, FirstStepContextTokens: firstStepContextTokens, CacheHitRate: cacheHitRate, ColdReason: coldReason})
					}
				}
			} else if sentForReply == 0 && userVisibleTurn && !isSlashCmd {
				appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: turnNum, Role: "system", From: "system", Text: "No response returned.", Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: genDurMs, CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, FirstStepContextTokens: firstStepContextTokens, CacheHitRate: cacheHitRate, ColdReason: coldReason, OriginHost: localHost})
			}
		}
		if res.DurationMs > 0 {
			lane.lastTurnDurationSec.Store((res.DurationMs + 500) / 1000)
		}
		lane.rotateMu.Lock()
		doRotate, handoff, rotateStatus := lane.pendingRotate, lane.pendingHandoff, lane.pendingRotateStatus
		pendingRotateBeforeTok := lane.pendingRotateBeforeTokens
		lane.pendingRotate, lane.pendingHandoff, lane.pendingRotateStatus = false, "", ""
		lane.pendingRotateBeforeTokens = 0
		lane.rotateMu.Unlock()
		if rotateStatus == "" {
			rotateStatus = "reset"
		}
		willArchive := doRotate && h.store != nil && gen == lane.sessionGen.Load()
		boundRuntimeID := strings.TrimSpace(res.SessionID)
		if boundRuntimeID == "" {
			boundRuntimeID = effectiveRuntimeSessionID
		}
		var nextInjectedProjectTarget, nextInjectedProjectDigest, nextInjectedProjectsDigest string
		var prevCompactTurn, prevCompactAfterTokens, prevCompactFailures, prevCompactLowGain int
		var prevCompactAt string
		if hasBinding && !isFreshSession && handoffKind != handoffSeed && effectiveRuntimeSessionID != "" {
			nextInjectedProjectTarget = binding.InjectedProjectTarget
			nextInjectedProjectDigest = binding.InjectedProjectDigest
			nextInjectedProjectsDigest = binding.InjectedProjectsDigest
			prevCompactTurn = binding.LastCompactTurn
			prevCompactAt = binding.LastCompactAt
			prevCompactAfterTokens = binding.LastCompactAfterTokens
			prevCompactFailures = binding.CompactFailures
			prevCompactLowGain = binding.CompactLowGain
		}
		if projCtxTracked {
			nextInjectedProjectTarget = projCtxTarget
			nextInjectedProjectDigest = projCtxDigest
		} else if projCtxCleared {
			nextInjectedProjectTarget = ""
			nextInjectedProjectDigest = ""
		}
		if !isSlashCmd && !isAutoCompact && boundRuntimeID != "" {
			nextInjectedProjectsDigest = projectsContextDigest(currentProjCtx)
		}
		var commitRes state.TurnOutcomeResult
		if h.store != nil {
			commitIn := state.TurnOutcomeCommit{
				BotID:              bot.ID,
				SessionID:          sess.ID,
				UpdateTurnMetaID:   updateTurnMetaID,
				UpdateTurnMeta:     updateTurnMeta,
				AppendMessages:     appendMsgs,
				InjectedReceiptIDs: receiptIDs,
				EmitOutboxKind:     "turn_committed",
				EmitOutboxPayload:  marshalTurnOutboxPayload(bot.ID, sess.ID, bot.Harness, turnNum, coldReason),
			}
			if sess.ID != "" {
				commitIn.TurnUpdate = &turnUpd
			}
			if isCompactTurn && !willArchive && sess.ID != "" {
				commitIn.SetPendingColdReason = state.ColdReasonAutoCompacted
			}
			if !isCompactTurn && prevTurnCount == 0 && sess.ID != "" {
				postTok := firstStepContextTokens
				if postTok <= 0 {
					postTok = actualContextTokens
				}
				if postTok > 0 {
					commitIn.CompleteRotationNewSessionID = sess.ID
					commitIn.CompleteRotationActualTokens = postTok
				}
			}
			if sess.ID != "" && bot.Harness != "" {
				syncedSeq := int64(0)
				if hasBinding {
					syncedSeq = binding.LastSyncedSeq
				}
				savedWindow := res.Usage.ContextWindowTokens
				if savedWindow <= 0 && !modelSwitch.ModelChanged && !modelSwitchedMidFlight {
					savedWindow = prevContextWindowForSwitch
				}
				savedCtx := actualContextTokens
				if savedCtx == 0 && !isCompactTurn && contextUnknown && !modelSwitch.ForceFreshRuntime {
					savedCtx = prevContextTokensForSwitch
				}
				commitIn.Binding = &state.HarnessBinding{
					OwnerKind:               state.HarnessBindingOwnerSession,
					OwnerID:                 sess.ID,
					Harness:                 bot.Harness,
					RuntimeSessionID:        boundRuntimeID,
					LastSyncedSeq:           syncedSeq,
					LastProvider:            target.Provider,
					LastModel:               modelToSave,
					LastContextTokens:       savedCtx,
					LastContextWindowTokens: savedWindow,
					LastCacheTouchAt:        bindingCacheTouchAt,
					LastCacheTTLSec:         bindingCacheTTLSec,
					HostID:                  localHost,
					InjectedProjectTarget:   nextInjectedProjectTarget,
					InjectedProjectDigest:   nextInjectedProjectDigest,
					InjectedProjectsDigest:  nextInjectedProjectsDigest,
					LastColdReason:          coldReason,
					LastCompactTurn:         prevCompactTurn,
					LastCompactAt:           prevCompactAt,
					LastCompactAfterTokens:  prevCompactAfterTokens,
					CompactFailures:         prevCompactFailures,
					CompactLowGain:          prevCompactLowGain,
					UpdatedAt:               h.now().UTC().Format(state.FixedWidthUTCFormat),
				}
				commitIn.AdvanceBindingSeq = !deferHandoffSync
				commitIn.DeferHandoffSync = deferHandoffSync
			}
			if willArchive {
				commitIn.ArchiveAfterTurn = true
				commitIn.ArchiveStatus = rotateStatus
				commitIn.ArchiveHandoffNote = handoff
			}
			if trackInFlight {
				commitIn.DeleteInFlightRunID = runID
			}
			var saveErr error
			commitRes, saveErr = h.store.CommitTurnOutcome(commitIn)
			if saveErr != nil {
				return res, fmt.Errorf("turn succeeded but failed to persist session: %w", saveErr)
			}
			if commitRes.ArchivedSession != nil || harnessSwitchedMidFlight || modelSwitchedMidFlight {
				h.InvalidateBotStatusCache(bot.ID)
			} else if commitRes.Session != nil {
				h.updateCachedBotSession(bot.ID, *commitRes.Session, bot.Harness, bot.Model)
			}
			h.publishCommittedMessages(commitRes)
			if localHost != "" && !isAutoCompact && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(opts.Source)), "routine") {
				h.RecordBotExecutionHost(bot.ID, localHost, state.BotHostAffinitySourceTurn)
			}
			if commitRes.CompletedRotation != nil && commitRes.CompletedRotation.DividerMsgUID != "" {
				if updatedMsg, ok, uErr := h.store.UpdateMessageRotation(commitRes.CompletedRotation.DividerMsgUID, *commitRes.CompletedRotation); uErr == nil && ok {
					h.publishUpdatedMessage(updatedMsg)
				}
			}
			if usedRunnerd {
				h.ackRunnerRun(runID)
			}
		} else {
			if updateTurnMetaID != "" && updateTurnMeta != nil {
				h.updateMessageTurnMeta(updateTurnMetaID, *updateTurnMeta)
			}
			for _, m := range appendMsgs {
				if m.Role == "internal" {
					h.appendInternalMessage(m)
				} else {
					h.appendMessage(m)
				}
			}
			if trackInFlight || usedRunnerd {
				h.clearInFlightRun(runID, usedRunnerd)
			}
		}
		if rotatedPrevSessionID != "" {
			h.indexSessionTurnsAsync(bot.ID, rotatedPrevSessionID)
			if rotatedPrevTurns >= 3 {
				h.triggerSessionFlushAsync(bot.ID, rotatedPrevSessionID, "cache_rotate")
			}
		}
		if projCtxTracked {
			lane.projCtxMu.Lock()
			if lane.lastProjTarget == "" || lane.lastProjTarget == projCtxTarget {
				lane.lastProjSessID, lane.lastProjHarness, lane.lastProjTarget, lane.lastProjDigest = sess.ID, bot.Harness, projCtxTarget, projCtxDigest
			}
			lane.projCtxMu.Unlock()
		} else if projCtxCleared {
			lane.clearInjectedProjectContext()
		}
		if !isSlashCmd && !isAutoCompact && boundRuntimeID != "" {
			lane.recordProjectsContextInjected(sess.ID, bot.Harness, boundRuntimeID, currentProjCtx)
		}
		if !isSlashCmd && !isAutoCompact && sess.ID != "" {
			lane.projCtxMu.Lock()
			lane.lastAgentsSessID, lane.lastAgentsHarness, lane.lastAgentsDigest = sess.ID, bot.Harness, turnStartAgentsDigest
			lane.projCtxMu.Unlock()
			if h.store != nil && turnStartAgentsDigest != "" {
				_ = h.store.SetHarnessBindingAgentsDigest("session", sess.ID, bot.Harness, turnStartAgentsDigest)
			}
		}
		if !isCompactTurn {
			h.backfillPendingAutoCompact(lane, bot.ID, sess.ID, bot.Harness, firstStepContextTokens, actualContextTokens)
			if coldResetDividerID != "" && h.store != nil {
				postTok := firstStepContextTokens
				if postTok <= 0 {
					postTok = actualContextTokens
				}
				if postTok > 0 {
					coldResetRotRec.ActualFirstTurnContextTokens = postTok
					coldResetRotRec.SavedTokens = coldResetRotRec.PrevContextTokens - postTok
					coldResetRotRec.CompletedAt = h.now().UTC().Format(time.RFC3339Nano)
					if updatedMsg, ok, uErr := h.store.CompleteContextRotationAndDivider(coldResetRotRec.ID, coldResetDividerID, coldResetRotRec); uErr == nil && ok {
						h.publishUpdatedMessage(updatedMsg)
					}
				}
			}
			if commitRes.CompletedRotation == nil && !isSlashCmd && prevTurnCount == 0 && sess.ID != "" && h.store != nil {
				postTok := firstStepContextTokens
				if postTok <= 0 {
					postTok = actualContextTokens
				}
				if postTok > 0 {
					if updatedMsg, ok, uErr := h.store.BackfillPendingRotationAndDivider(bot.ID, sess.ID, postTok); uErr == nil && ok {
						h.publishUpdatedMessage(updatedMsg)
					}
				}
			}
		}
		rotateDecision := "none"
		if rotDecRan {
			if rotDec.ShouldRotate {
				rotateDecision = "rotated:" + rotDec.Reason
			} else {
				rotateDecision = "skip:" + rotDec.Reason
			}
		}
		passiveRecorded := false
		passiveSkipReason := ""
		switch {
		case h.store == nil:
			passiveSkipReason = "no_store"
		case isCompactTurn:
			passiveSkipReason = "compact_turn"
		case !firstExact:
			passiveSkipReason = "not_first_exact"
		case prevTurnCount < 1:
			passiveSkipReason = "first_turn"
		case coldFreshRuntime:
			passiveSkipReason = "cold_fresh_runtime"
		case attachMode && attempt == 0 && rec.restoredTurnStart.IsZero():
			passiveSkipReason = "reattached_unknown_start"
		case pendingColdReason != state.ColdReasonNone:
			passiveSkipReason = "pending_cold_reason"
		case coldReason == state.ColdReasonInstructionsUpdated:
			passiveSkipReason = "instructions_updated"
		case !sameTarget:
			passiveSkipReason = "target_changed"
		case prevContextTokens < cachewindow.MinClassifyContextTokens:
			passiveSkipReason = "low_context"
		case prevCacheTouchAt == "":
			passiveSkipReason = "no_prev_touch"
		default:
			lastTouch, ok := parseTimestamp(prevCacheTouchAt)
			if !ok {
				passiveSkipReason = "no_prev_touch"
			} else if idleSec := int(turnStart.Sub(lastTouch).Seconds()); idleSec < 0 {
				passiveSkipReason = "no_prev_touch"
			} else if usable, hit, _ := cachewindow.ClassifyHitWithPrior(cachewindow.LookupPrior(target), prevContextTokens, firstTotal, firstCacheRead, firstCacheWrite, telemetryPresent); usable {
				shortMissFloor := cachewindow.ImplicitShortMissFloorSec(target)
				if hit || shortMissFloor <= 0 || idleSec >= shortMissFloor {
					h.recordPassiveCacheObservation(bot.ID, sess.ID, target, idleSec, hit, firstTotal, firstCacheRead, firstCacheWrite, rotateDecision)
					passiveRecorded = true
				} else {
					passiveSkipReason = "implicit_short_idle_miss"
				}
			} else {
				passiveSkipReason = "unusable_classify"
			}
		}
		if !isSlashCmd && !isAutoCompact && sess.ID != "" && h.store != nil {
			var prefixHash string
			prefixHashCarriedForward := false
			if isFreshSession || handoffKind == handoffSeed {
				prefixHash = computeContextPrefixHash(bot.Harness, turnStartAgentsDigest, memSnapshot, currentProjCtx)
			} else if prev, _ := h.store.GetLatestContextReceipt("session", sess.ID); prev != nil && prev.Harness == bot.Harness && prev.PrefixHash != "" {
				prefixHash = prev.PrefixHash
				prefixHashCarriedForward = true
			} else {
				prefixHash = computeContextPrefixHash(bot.Harness, turnStartAgentsDigest, memSnapshot, currentProjCtx)
			}
			warmHit := -1
			if cacheHitRate != nil {
				if *cacheHitRate > 0 {
					warmHit = 1
				} else {
					warmHit = 0
				}
			}
			receiptMeta := sessionContextReceiptMeta{
				AgentsDigest:              turnStartAgentsDigest,
				AgentsInstructionsChanged: agentsInstructionsChanged,
				ProjectsDelta:             buildMetrics.projectsDelta,
				FocusedProject:            buildMetrics.focusedProject,
				Terminal:                  buildMetrics.terminal,
				ContextTokens:             actualContextTokens,
				FirstStepContextTokens:    firstStepContextTokens,
				PrefixHashCarriedForward:  prefixHashCarriedForward,
				PrivateSession:            bot.PrivateSessions,
				MemorySnapshot:            buildMetrics.memorySnapshot,
				MemSnapshotBytes:          len(memSnapshot),
				Receipts:                  buildMetrics.receipts,
				Tasks:                     buildMetrics.tasks,
				SemanticRecall:            buildMetrics.semanticRecall,
				SysAppendBytes:            buildMetrics.sysAppendBytes,
				ToolSchemaEstTokens:       buildMetrics.toolSchemaEstTokens,
				LoadedSkillsCount:         len(buildMetrics.loadedSkillNames),
				CacheReadTokens:           res.Usage.CacheReadTokens,
				CacheWriteTokens:          res.Usage.CacheWriteTokens,
				TurnIdleSec:               turnIdleSec,
				PassiveRecorded:           passiveRecorded,
				PassiveSkipReason:         passiveSkipReason,
				RotateDecision:            rotateDecision,
				CacheHitRate:              cacheHitRate,
			}
			receiptJSON, _ := json.Marshal(receiptMeta)
			_ = h.store.InsertContextReceipt(state.ContextReceipt{
				OwnerKind:    "session",
				OwnerID:      sess.ID,
				BotID:        bot.ID,
				SessionID:    sess.ID,
				Turn:         turnNum,
				Harness:      bot.Harness,
				PrefixHash:   prefixHash,
				WarmCacheHit: warmHit,
				ColdReason:   string(coldReason),
				ReceiptJSON:  string(receiptJSON),
				CreatedAt:    h.now().UTC().Format(state.FixedWidthUTCFormat),
			})
		}
		h.commitTerminalContext(terminalCursors)
		if !isSlashCmd && !isAutoCompact && sess.ID != "" {
			h.indexSessionTurnsAsync(bot.ID, sess.ID)
		}
		if willArchive {
			h.cancelPreExpiryWarmTimer(lane, "session_rotated")
			h.cancelIdleCompactTimer(lane, "session_rotated")
			if commitRes.ArchivedSession != nil {
				h.clearSessionAllow(bot.ID)
				beforeTok := pendingRotateBeforeTok
				if actualContextTokens > beforeTok {
					beforeTok = actualContextTokens
				}
				if commitRes.ArchivedSession.LastContextTokens > beforeTok {
					beforeTok = commitRes.ArchivedSession.LastContextTokens
				}
				rotReason := "manual"
				if rotateStatus == "compacted" {
					rotReason = "checkpoint_session"
				}
				nowStr := h.now().UTC().Format(time.RFC3339Nano)
				// Leave ActualFirstTurnContextTokens/SavedTokens/CompletedAt empty until the next
				// session's first turn reports real token usage.
				rotRec := state.ContextRotationRecord{
					ID:                state.NewContextRotationID(),
					BotID:             bot.ID,
					OldSessionID:      sess.ID,
					NewSessionID:      "",
					Harness:           target.Harness,
					Provider:          target.Provider,
					Model:             modelToSave,
					Reason:            rotReason,
					PrevContextTokens: beforeTok,
					CreatedAt:         nowStr,
				}
				rotCopy := rotRec
				dividerCreatedAt := postTurnDividerTimestamp(h.store, bot.ID, sess.ID, turnNum, h.now())
				dividerMsg := h.appendMessage(state.ChatMessage{
					BotID:     bot.ID,
					SessionID: sess.ID,
					Turn:      turnNum,
					Role:      "context_rotation",
					From:      "system",
					Text:      "",
					Rotation:  &rotCopy,
					CreatedAt: dividerCreatedAt,
				})
				rotRec.DividerMsgUID = dividerMsg.ID
				_, _ = h.store.InsertContextRotation(rotRec)
				if handoff == "" && turnNum >= 3 {
					h.triggerSessionFlushAsync(bot.ID, sess.ID, "session_rotate")
				}
			}
		} else if gen == lane.sessionGen.Load() {
			reportedWindow := res.Usage.ContextWindowTokens
			if reportedWindow <= 0 {
				reportedWindow = sess.LastContextWindowTokens
			}
			sessionTTLForWarm := bindingCacheTTLSec
			if sessionTTLForWarm <= 0 && !targetChanged && sessionMatchesTargetForTTL(sess, bot.Harness, target) {
				sessionTTLForWarm = sess.LastCacheTTLSec
			}
			postSess := sess
			if commitRes.Session != nil {
				postSess = *commitRes.Session
			} else {
				postSess.TurnCount = turnNum
				if actualContextTokens > 0 {
					postSess.LastContextTokens = actualContextTokens
				}
				if reportedWindow > 0 {
					postSess.LastContextWindowTokens = reportedWindow
				}
			}
			if !isSlashCmd || isCompactTurn || doRotate {
				if !h.maybeEnqueueAutoCompact(lane, bot, sc, sess.ID, boundRuntimeID, turnNum, actualContextTokens, reportedWindow, doRotate, isSlashCmd) {
					h.maybeHandlePostTurnUniversalCompact(lane, bot, sc, postSess, target, sessionTTLForWarm, gen, doRotate, isSlashCmd, isCompactTurn)
				}
			}
		}
		effectiveTTLSec := rotDec.EffectiveTTLSec
		if effectiveTTLSec <= 0 {
			switch {
			case detectedCacheTTLSec > 0:
				effectiveTTLSec = detectedCacheTTLSec
			case bindingCacheTTLSec > 0:
				effectiveTTLSec = bindingCacheTTLSec
			case !targetChanged && sessionMatchesTargetForTTL(sess, bot.Harness, target) && sess.LastCacheTTLSec > 0:
				effectiveTTLSec = sess.LastCacheTTLSec
			case rotProfTTL > 0:
				effectiveTTLSec = rotProfTTL
			}
		}
		cacheDiagFields := map[string]string{
			"runId":                     runID,
			"botId":                     bot.ID,
			"sessionId":                 sess.ID,
			"harness":                   bot.Harness,
			"model":                     target.Model,
			"turn":                      strconv.Itoa(turnNum),
			"handoffKind":               handoffKind.String(),
			"firstStepInputTokens":      strconv.Itoa(firstTotal),
			"firstStepCacheReadTokens":  strconv.Itoa(firstCacheRead),
			"firstStepCacheWriteTokens": strconv.Itoa(firstCacheWrite),
			"cacheWrite1hTokens":        strconv.Itoa(res.Usage.EffectiveCacheWrite1hTokens()),
			"passiveRecorded":           strconv.FormatBool(passiveRecorded),
			"rotateDecision":            rotateDecision,
		}
		if cacheHitRate != nil {
			cacheDiagFields["cacheHitRate"] = strconv.FormatFloat(*cacheHitRate, 'f', 4, 64)
		}
		if coldReason != state.ColdReasonNone {
			cacheDiagFields["coldReason"] = string(coldReason)
		}
		if detail := strings.TrimSpace(res.PoolEvictDetail); detail != "" {
			cacheDiagFields["poolEvictDetail"] = detail
		}
		if prevCacheTouchAt != "" {
			if lastTouch, ok := parseTimestamp(prevCacheTouchAt); ok {
				if idle := int(turnStart.Sub(lastTouch).Seconds()); idle >= 0 {
					cacheDiagFields["idleSec"] = strconv.Itoa(idle)
				}
			}
		}
		if effectiveTTLSec > 0 {
			cacheDiagFields["effectiveTtlSec"] = strconv.Itoa(effectiveTTLSec)
		}
		if flags := buildMetrics.prefixFlagsString(); flags != "" {
			cacheDiagFields["prefixFlags"] = flags
		}
		if passiveSkipReason != "" {
			cacheDiagFields["passiveSkipReason"] = passiveSkipReason
		}
		cacheDiagLvl := "info"
		if isUnexpectedColdReason(coldReason) {
			cacheDiagLvl = "warn"
		}
		cacheDiagMsg := fmt.Sprintf("cache_diag turn=%d", turnNum)
		if coldReason != state.ColdReasonNone {
			cacheDiagMsg = fmt.Sprintf("cache_diag turn=%d cold=%s", turnNum, coldReason)
		}
		h.LogDiag(cacheDiagLvl, "cache", cacheDiagMsg, cacheDiagFields)
		emitTurnPerf("ok", target.Model, res, coldReason, cacheHitRate, usedRunnerd, observedToolCalls)
		return res, nil
	}
	return nil, fmt.Errorf("bot %q exhausted retries", bot.ID)
}
func effectiveBotTurnTimeoutSec(timeoutSec int) int {
	if timeoutSec <= 0 || timeoutSec == config.LegacyDefaultBotTimeoutSec {
		return config.DefaultBotTimeoutSec
	}
	return timeoutSec
}

package hub

import (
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
	prevSessionLastActiveAt                    string
}
type turnJob struct {
	ctx                        context.Context
	prompt, overridePrompt     string
	attachments                []harness.Attachment
	opts                       SendOptions
	userMsgID, queuedSessionID string
	prevSessionLastActiveAt    string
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
	queued, queuedUser, consecutiveErrors                                                                                            atomic.Int64
	statusEmitMu                                                                                                                     sync.Mutex
	stopCh, stopped                                                                                                                  chan struct{}
	stopOnce                                                                                                                         sync.Once
	sessionGen                                                                                                                       atomic.Uint64
	turnSentCount                                                                                                                    atomic.Int64
	turnSteeredByUser                                                                                                                atomic.Bool
	turnSteeredNotifyUser                                                                                                            atomic.Bool
	turnUserOutbound                                                                                                                 atomic.Bool
	turnWorkAfterOutbound                                                                                                            atomic.Bool
	turnCrossBotUserHandled                                                                                                          atomic.Bool
	lastTurnDurationSec                                                                                                              atomic.Int64
	turnMu                                                                                                                           sync.Mutex
	activeSessionID                                                                                                                  string
	activeTurn                                                                                                                       int
	turnLastMsgID                                                                                                                    string
	turnSentTexts                                                                                                                    []string
	turnCrossBotReplies                                                                                                              []crossBotReplyTarget
	activeInFlightRunID                                                                                                              string
	activeInFlightMeta                                                                                                               botInFlightMeta
	liveMu                                                                                                                           sync.Mutex
	live                                                                                                                             *LiveTurnStatus
	mcpToolTelemetry                                                                                                                 []string
	inFlightSeedSessionID                                                                                                            string
	inFlightSeedTokens                                                                                                               int
	liveChunk                                                                                                                        []byte
	liveChunkDirty                                                                                                                   bool
	liveChunkTextOffset                                                                                                              int
	liveChunkInterimOffset                                                                                                           int
	liveChunkHasInterimOffset                                                                                                        bool
	enabledRoutines                                                                                                                  []botRoutineRef
	liveTimer                                                                                                                        *time.Timer
	liveTimerActive                                                                                                                  bool
	liveTimerDueAt                                                                                                                   time.Time
	liveLastFlush                                                                                                                    time.Time
	compact                                                                                                                          laneCompactState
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

func (l *botLane) resetTurnDeliveryState() {
	if l == nil {
		return
	}
	l.turnSentCount.Store(0)
	l.turnSteeredByUser.Store(false)
	l.turnUserOutbound.Store(false)
	l.turnWorkAfterOutbound.Store(false)
	l.turnCrossBotUserHandled.Store(false)
}
func (l *botLane) recordUserOutbound() {
	if l == nil {
		return
	}
	l.turnUserOutbound.Store(true)
	l.turnWorkAfterOutbound.Store(false)
}
func (l *botLane) recordWorkAfterOutbound() {
	if l == nil {
		return
	}
	if l.turnUserOutbound.Load() {
		l.turnWorkAfterOutbound.Store(true)
	}
}
func (l *botLane) resetOutboundOnUserSteer() {
	if l == nil {
		return
	}
	l.turnSteeredByUser.Store(true)
	l.turnUserOutbound.Store(false)
	l.turnWorkAfterOutbound.Store(false)
}
func (l *botLane) resetCrossBotSteerState(restored []crossBotReplyTarget, restoredNotifyUser bool) {
	if l == nil {
		return
	}
	l.turnMu.Lock()
	l.turnCrossBotReplies = nil
	notify := restoredNotifyUser
	for _, t := range restored {
		l.turnCrossBotReplies = mergeCrossBotReplyTarget(l.turnCrossBotReplies, t)
		if t.NotifyUser {
			notify = true
		}
	}
	l.activeInFlightRunID = ""
	l.activeInFlightMeta = botInFlightMeta{}
	l.turnMu.Unlock()
	l.turnSteeredNotifyUser.Store(notify)
}
func (l *botLane) clearCrossBotSteerState() {
	if l == nil {
		return
	}
	l.turnMu.Lock()
	l.turnCrossBotReplies = nil
	l.activeInFlightRunID = ""
	l.activeInFlightMeta = botInFlightMeta{}
	l.turnMu.Unlock()
	l.turnSteeredNotifyUser.Store(false)
}
func (l *botLane) recordCrossBotSteer(target crossBotReplyTarget) (string, botInFlightMeta, bool) {
	if l == nil {
		return "", botInFlightMeta{}, false
	}
	l.turnMu.Lock()
	l.turnCrossBotReplies = mergeCrossBotReplyTarget(l.turnCrossBotReplies, target)
	if target.NotifyUser {
		l.turnSteeredNotifyUser.Store(true)
	}
	runID := l.activeInFlightRunID
	var metaCopy botInFlightMeta
	if runID != "" {
		l.activeInFlightMeta.SteeredReplies = append([]crossBotReplyTarget(nil), l.turnCrossBotReplies...)
		l.activeInFlightMeta.SteeredNotifyUser = l.turnSteeredNotifyUser.Load()
		metaCopy = l.activeInFlightMeta
		metaCopy.SteeredReplies = append([]crossBotReplyTarget(nil), metaCopy.SteeredReplies...)
	}
	l.turnMu.Unlock()
	return runID, metaCopy, runID != ""
}
func (l *botLane) snapshotCrossBotSteerState() ([]crossBotReplyTarget, bool) {
	if l == nil {
		return nil, false
	}
	l.turnMu.Lock()
	cp := append([]crossBotReplyTarget(nil), l.turnCrossBotReplies...)
	l.turnMu.Unlock()
	return cp, l.turnSteeredNotifyUser.Load()
}
func (l *botLane) setActiveInFlightMeta(runID string, meta botInFlightMeta) {
	if l == nil {
		return
	}
	l.turnMu.Lock()
	l.activeInFlightRunID = runID
	meta.SteeredReplies = append([]crossBotReplyTarget(nil), l.turnCrossBotReplies...)
	meta.SteeredNotifyUser = l.turnSteeredNotifyUser.Load()
	l.activeInFlightMeta = meta
	l.turnMu.Unlock()
}
func (l *botLane) clearActiveInFlightMeta() {
	if l == nil {
		return
	}
	l.turnMu.Lock()
	l.activeInFlightRunID = ""
	l.activeInFlightMeta = botInFlightMeta{}
	l.turnMu.Unlock()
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
func (l *botLane) beginStop(cause error) {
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
	var rem, keep []*queuedBotJob
	for _, q := range lane.pendingJobs {
		if q.dequeuing {
			keep = append(keep, q)
			continue
		}
		rem = append(rem, q)
	}
	lane.pendingJobs = keep
	lane.queued.Store(int64(len(lane.pendingJobs)))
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
		} else if !errors.Is(drainErr, ErrHubClosed) && job.opts.asyncReply && strings.TrimSpace(job.opts.FromBotID) != "" {
			errText := "cancelled"
			if drainErr != nil && strings.TrimSpace(drainErr.Error()) != "" {
				errText = drainErr.Error()
			}
			h.deliverTurnCrossBotErrorReplies(botID, strconv.FormatInt(qJob.id, 10), job.opts, nil, errText)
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
		var needsPersist bool
		var dequeuedGen uint64
		if len(lane.pendingJobs) > 0 && (!lane.queueHeld.Load() || lane.pendingJobs[0].job.attachRunID != "" || lane.pendingJobs[0].job.recoveryCount > 0) {
			cand := lane.pendingJobs[0]
			dequeuedGen = lane.sessionGen.Load()
			if !cand.msgPersisted && !isSyntheticCompactSource(cand.job.opts) {
				// Keep qJob visible in pendingJobs (queuedItems) while persisting the durable
				// user message and broadcasting SSE so concurrent snapshots never see a gap.
				cand.dequeuing = true
				qJob = cand
				needsPersist = true
			} else {
				qJob = lane.popNextQueuedLocked()
			}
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
		if isSynthCompact {
			lane.autoCompactQueued.Store(false)
		} else {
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
			if needsPersist {
				lane.queueMu.Lock()
				qJob.dequeuing = false
				lane.removeQueuedLocked(qJob)
				lane.queueMu.Unlock()
			}
			if !isSynthCompact && lane.slots != nil {
				select {
				case <-lane.slots:
				default:
				}
			}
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
		abortStaleJob := func() {
			if needsPersist {
				lane.queueMu.Lock()
				qJob.dequeuing = false
				lane.removeQueuedLocked(qJob)
				lane.queueMu.Unlock()
			}
			if !isSynthCompact && lane.slots != nil {
				select {
				case <-lane.slots:
				default:
				}
			}
			if qJob.persisted && h.store != nil {
				_, _, _ = h.store.DeletePendingDelivery(state.DeliveryTargetBot, bot.ID, qJob.id)
			}
			if job.respCh != nil {
				job.respCh <- turnResponse{err: errTurnUserStopped}
			} else if job.opts.asyncReply && strings.TrimSpace(job.opts.FromBotID) != "" {
				h.deliverTurnCrossBotErrorReplies(bot.ID, strconv.FormatInt(qJob.id, 10), job.opts, nil, errTurnUserStopped.Error())
			}
		}
		if dequeuedGen != lane.sessionGen.Load() {
			lane.cancelMu.Lock()
			if lane.cancel != nil {
				lane.cancel = nil
			}
			lane.cancelMu.Unlock()
			cancel(errTurnUserStopped)
			abortStaleJob()
			continue
		}
		if qJob.persisted && h.store != nil {
			_, _, _ = h.store.ClaimDeliveryByID(state.DeliveryTargetBot, bot.ID, qJob.id, 1)
		}
		if needsPersist {
			var minCreatedAt time.Time
			if job.opts.rotateBeforeTurn {
				if divMsg, rErr := h.rotateSessionBeforeUserTurn(bot.ID, lane); rErr == nil && divMsg.CreatedAt != "" {
					if ts, ok := parseTimestamp(divMsg.CreatedAt); ok {
						minCreatedAt = ts
					}
				}
				job.opts.rotateBeforeTurn = false
				dequeuedGen = lane.sessionGen.Load()
			}
			if dequeuedGen != lane.sessionGen.Load() {
				lane.cancelMu.Lock()
				lane.cancel = nil
				lane.cancelMu.Unlock()
				cancel(errTurnUserStopped)
				abortStaleJob()
				continue
			}
			userMsg, sessID, prevLastActiveAt, internalWakeup := h.persistUserMessageForTurn(bot.ID, bot, job.prompt, qJob.media, job.opts, "", 0, minCreatedAt)
			if job.queuedSessionID == "" {
				job.queuedSessionID = sessID
			}
			if job.prevSessionLastActiveAt == "" {
				job.prevSessionLastActiveAt = prevLastActiveAt
			}
			if !internalWakeup {
				job.userMsgID, job.queuedTurn = userMsg.ID, userMsg.Turn
			}
			lane.queueMu.Lock()
			qJob.msgPersisted = true
			qJob.dequeuing = false
			lane.removeQueuedLocked(qJob)
			lane.queueMu.Unlock()
		}
		if dequeuedGen != lane.sessionGen.Load() {
			lane.cancelMu.Lock()
			lane.cancel = nil
			lane.cancelMu.Unlock()
			cancel(errTurnUserStopped)
			needsPersist = false
			abortStaleJob()
			continue
		}
		lane.stopRequested.Store(false)
		if isSynthCompact {
			lane.compacting.Store(true)
		}
		lane.busy.Store(true)
		h.emitStatus(lane)
		if !isSynthCompact && lane.slots != nil {
			select {
			case <-lane.slots:
			default:
			}
		}
		if !isSynthCompact && !isInternalSystemWakeupSource(job.opts) {
			h.ClearComposerPrediction(bot.ID)
		}
		h.ClearRemoteLiveBot(bot.ID)
		if job.opts.onTurnStart != nil {
			job.opts.onTurnStart()
		}
		h.notifyDrainState()
		var (
			res *harness.TurnResult
			err error
		)
		switch {
		case isAutoCompactSource(job.opts):
			res, err = h.runAutoCompactTurn(ctx, lane, bot, job)
		case isPebbleCompactSource(job.opts):
			res, err = h.runPebbleCompactTurn(ctx, lane, bot, job)
		default:
			res, err = h.executeTurn(ctx, lane, bot, job.prompt, job.attachments, job.opts, job.userMsgID, job.queuedSessionID, job.queuedTurn, turnRecoveryMeta{overridePrompt: job.overridePrompt, attachRunID: job.attachRunID, inFlightRunID: job.inFlightRunID, recoveryCount: job.recoveryCount, restoredScopedTokenHash: job.restoredScopedTokenHash, restoredMeta: job.restoredMeta, restoredTurnStart: job.restoredTurnStart, prevSessionLastActiveAt: job.prevSessionLastActiveAt})
		}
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
	return h.buildTurnPromptForSessionWithMetricsAndProjCtx(ctx, bot, prompt, isFirstTurn, excludeMsgID, platPath, pendingReceipts, pendingTasks, memorySnapshot, "", false, metrics, volatileParts...)
}
func (h *Hub) buildTurnPromptForSessionWithMetricsAndProjCtx(ctx context.Context, bot config.BotConfig, prompt string, isFirstTurn bool, excludeMsgID string, platPath string, pendingReceipts []state.RoutineRun, pendingTasks []state.BotTask, memorySnapshot string, prebuiltProjCtx string, hasPrebuiltProjCtx bool, metrics *turnBuildMetrics, volatileParts ...string) string {
	if strings.HasPrefix(strings.TrimSpace(prompt), "/") {
		return prompt
	}
	var prefixParts []string
	if isFirstTurn {
		if strings.TrimSpace(memorySnapshot) != "" {
			prefixParts = append(prefixParts, strings.TrimSpace(memorySnapshot))
		}
		projCtx := prebuiltProjCtx
		if !hasPrebuiltProjCtx {
			projCtx = strings.TrimSpace(h.BuildBotProjectsContext(bot.ID))
		}
		if projCtx != "" {
			prefixParts = append(prefixParts, projCtx)
		}
		if h.store != nil {
			h.lanesMu.RLock()
			sc := bot.EffectiveSessionContext(h.cfg)
			h.lanesMu.RUnlock()
			prev, hasPrev := h.store.LatestArchivedSession(bot.ID)
			isCompactedPrev := hasPrev && prev.Status == "compacted"
			recentLimit := sc.EffectiveRecentMessages()
			seedMaxChars := sc.EffectiveSeedMaxChars()
			if isCompactedPrev {
				recentLimit = sc.EffectiveCompactedRecentMessages()
				seedMaxChars = sc.EffectiveCompactedSeedMaxChars()
			}
			allowRecentSeed := !hasPrev || prev.Status == "cache_rotated" || prev.Status == "harness_changed" || prev.Status == "model_switched" || prev.Status == "compacted"
			var recentMsgs []state.ChatMessage
			if recentLimit > 0 && allowRecentSeed {
				recentMsgs = h.loadRecentSeedMessages(bot.ID, recentLimit, excludeMsgID)
			}
			formattedBlocks := ""
			if activeBlocks, bErr := h.store.ListCompactionBlocks(bot.ID, true, 16); bErr == nil && len(activeBlocks) > 0 {
				if formattedBlocks = FormatCompactedBlocks(activeBlocks, maxCompactedBlocksPromptRunes); formattedBlocks != "" {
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
				strippedHandoff := stripCarryoverBlock(prev.HandoffNote)
				handoffBlock := ""
				if remaining := filterUnrenderedCompactionHandoff(strippedHandoff, formattedBlocks); remaining != "" {
					handoffBlock = formatHandoffNoteBlock(remaining)
				}
				var carryoverBlock string
				if prev.Status != "cleared" {
					carryoverBlock = h.buildUnclosedDeliverablesCarryover(ctx, bot)
				}
				if len(recentMsgs) > 0 {
					prefixParts = append(prefixParts, fmt.Sprintf("[System Note: New session started. Previous session %s (%s) is archived. Recent messages are seeded below; use search_history to search older history. Use recall_session if you need prior context.]", prev.ID, strings.Join(details, ", ")))
					if handoffBlock != "" {
						prefixParts = append(prefixParts, handoffBlock)
					}
					if carryoverBlock != "" {
						prefixParts = append(prefixParts, carryoverBlock)
					}
					var anchorFirst *state.ChatMessage
					totalBefore := 0
					if prev.Status == "cache_rotated" || prev.Status == "harness_changed" || prev.Status == "model_switched" || prev.Status == "compacted" {
						if !isCompactedPrev || formattedBlocks == "" {
							if firstMsg, ok, fErr := h.store.FirstSessionUserMessage(prev.ID, excludeMsgID); fErr == nil && ok {
								anchorFirst = &firstMsg
							}
						}
						totalBefore, _ = h.store.CountSessionContextMessagesBefore(prev.ID, excludeMsgID)
					}
					if block, _ := selectAndFormatHandoffWindow(handoffWindowOpts{Header: "[Recent conversation window]", SessionID: prev.ID, AnchorFirst: anchorFirst, Messages: recentMsgs, TotalBefore: totalBefore, MaxChars: seedMaxChars, Loc: h.DefaultLocation(), AnnotateMessage: h.handoffMessageAnnotation}); block != "" {
						prefixParts = append(prefixParts, block)
					}
				} else {
					prefixParts = append(prefixParts, fmt.Sprintf("[System Note: New session started. Previous session %s (%s) is archived. Use search_history to search older history. Use recall_session if you need prior context.]", prev.ID, strings.Join(details, ", ")))
					if handoffBlock != "" {
						prefixParts = append(prefixParts, handoffBlock)
					}
					if carryoverBlock != "" {
						prefixParts = append(prefixParts, carryoverBlock)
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
				if block, _ := selectAndFormatHandoffWindow(handoffWindowOpts{Header: "[Recent conversation window]", Messages: recentMsgs, MaxChars: sc.EffectiveSeedMaxChars(), Loc: h.DefaultLocation(), AnnotateMessage: h.handoffMessageAnnotation}); block != "" {
					prefixParts = append(prefixParts, block)
				}
			}
		}
	}
	if len(pendingReceipts) > 0 {
		prefixParts = append(prefixParts, formatRoutineReceiptsPrefixInLocation(pendingReceipts, h.DefaultLocation()))
	}
	if len(pendingTasks) > 0 {
		prefixParts = append(prefixParts, formatTaskReceiptsPrefixInLocation(pendingTasks, h.DefaultLocation()))
	}
	if clusterCtx := h.BuildBotClusterContext(ctx); clusterCtx != "" {
		prefixParts = append(prefixParts, clusterCtx)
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
	loc := h.DefaultLocation()
	for _, hit := range hits {
		ts := ""
		if parsed, ok := parseTimestamp(hit.CreatedAt); ok {
			ts = "[" + formatMessageTimestamp(parsed, loc) + "] "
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

// compactionHandoffBlockID extracts the compaction block ID from a handoff note
// generated by formatCompactionHandoffNote so Turn-1 prompt assembly does not
// duplicate a block that is already rendered in FormatCompactedBlocks.
func compactionHandoffBlockID(note string) string {
	trimmed := strings.TrimSpace(note)
	if !strings.HasPrefix(trimmed, pebbleCompactOpenTagPrefix) || !strings.HasSuffix(trimmed, pebbleCompactCloseTag) {
		return ""
	}
	closeOpen := strings.IndexByte(trimmed, '>')
	if closeOpen < 0 || closeOpen+1 >= len(trimmed) {
		return ""
	}
	body := strings.TrimSpace(trimmed[closeOpen+1 : len(trimmed)-len(pebbleCompactCloseTag)])
	const prefix = "Compacted block "
	if !strings.HasPrefix(body, prefix) {
		return ""
	}
	rest := body[len(prefix):]
	end := strings.IndexAny(rest, " \t\r\n(")
	if end < 0 {
		end = len(rest)
	}
	id := strings.TrimSpace(rest[:end])
	if !isValidCompactionBlockID(id) {
		return ""
	}
	return id
}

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
func formatMessageTimestamp(t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	return t.In(loc).Format("01-02 15:04 MST")
}
func (h *Hub) handoffMessageAnnotation(m state.ChatMessage) string {
	if m.Role != "bot_in" {
		return ""
	}
	tid := strings.TrimSpace(m.TaskID)
	if tid == "" {
		return ""
	}
	if h != nil && h.store != nil {
		if tk, ok, err := h.store.GetBotTask(tid); err == nil && ok {
			if strings.EqualFold(strings.TrimSpace(tk.BotID), strings.TrimSpace(m.BotID)) {
				status := strings.TrimSpace(tk.Status)
				if status == "" {
					status = state.TaskStatusRunning
				}
				return fmt.Sprintf("[handled by async task %s (%s) — DO NOT re-accept or spawn duplicate tasks]", tid, status)
			}
			return fmt.Sprintf("[async reply, task=%s]", tid)
		}
		if h.store.HasPriorBotOutForTask(m.BotID, tid, m.CreatedAt) {
			return fmt.Sprintf("[async reply, task=%s]", tid)
		}
	}
	return fmt.Sprintf("[handled by async task %s — DO NOT re-accept or spawn duplicate tasks]", tid)
}

func formatSeedMessageLine(m state.ChatMessage) string {
	return formatSeedMessageLineInLocation(m, time.Local)
}
func formatSeedMessageLineInLocation(m state.ChatMessage, loc *time.Location) string {
	note := ""
	if m.Role == "bot_in" {
		if tid := strings.TrimSpace(m.TaskID); tid != "" {
			note = fmt.Sprintf("[handled by async task %s — DO NOT re-accept or spawn duplicate tasks]", tid)
		}
	}
	return formatSeedMessageLineWithNoteInLocation(m, loc, note)
}
func formatSeedMessageLineWithNoteInLocation(m state.ChatMessage, loc *time.Location, note string) string {
	var tsBuf [32]byte
	var tsBytes []byte
	if parsed, ok := parseTimestamp(m.CreatedAt); ok {
		if loc == nil {
			loc = time.Local
		}
		tsBytes = parsed.In(loc).AppendFormat(tsBuf[:0], "01-02 15:04 MST")
	}
	speaker := m.Role
	speakerPrefix := ""
	switch m.Role {
	case "agent_reply":
		speaker = "assistant"
	case "bot_in":
		if m.From != "" {
			speaker = m.From
		}
	case "bot_out":
		if m.To != "" {
			speakerPrefix = "assistant->"
			speaker = m.To
		}
	}
	note = strings.TrimSpace(note)
	toolSummary := formatCompactToolSummary(m.Tools)
	rawText := strings.TrimSpace(m.Text)
	if m.Role == "card" && m.Card != nil {
		rawText = formatCardSeedText(*m.Card, rawText)
	}
	text := collapseLargeFencedBlocksForSeed(rawText, seedFencedBlockMaxRunes)
	if strings.HasPrefix(strings.TrimSpace(m.From), "routine:") {
		text = compactRoutineTextForContext(text)
	} else {
		text = truncateRunes(text, seedMessageMaxRunes)
	}
	n := 4 + len(speakerPrefix) + len(speaker) + len(text)
	if len(tsBytes) > 0 {
		n += 3 + len(tsBytes)
	}
	if note != "" {
		n += 1 + len(note)
	}
	if toolSummary != "" {
		n += 10 + len(toolSummary)
	}
	var b strings.Builder
	b.Grow(n)
	b.WriteString("- ")
	if len(tsBytes) > 0 {
		b.WriteByte('[')
		b.Write(tsBytes)
		b.WriteString("] ")
	}
	if speakerPrefix != "" {
		b.WriteString(speakerPrefix)
	}
	b.WriteString(speaker)
	if note != "" {
		b.WriteByte(' ')
		b.WriteString(note)
	}
	if toolSummary != "" {
		b.WriteString(" [tools: ")
		b.WriteString(toolSummary)
		b.WriteByte(']')
	}
	b.WriteString(": ")
	b.WriteString(text)
	return b.String()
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
	var numBuf [20]byte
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
			out.WriteString("```")
			if lang != "" {
				out.WriteString(lang)
			}
			out.WriteString("\n[omitted ")
			out.Write(strconv.AppendInt(numBuf[:0], int64(n), 10))
			out.WriteString(" chars of output]\n```")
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
	totalBytes := len(header)
	for i := len(msgs) - 1; i >= 0; i-- {
		line := formatSeedMessageLine(msgs[i])
		need := utf8.RuneCountInString(line)
		if len(keptRev) > 0 {
			need++
		}
		if used+need > budget {
			if len(keptRev) == 0 {
				trunc := truncateRunes(line, budget)
				keptRev = append(keptRev, trunc)
				totalBytes += 1 + len(trunc)
			}
			break
		}
		keptRev = append(keptRev, line)
		totalBytes += 1 + len(line)
		used += need
	}
	if len(keptRev) == 0 {
		return "", 0
	}
	var b strings.Builder
	b.Grow(totalBytes)
	b.WriteString(header)
	for i := len(keptRev) - 1; i >= 0; i-- {
		b.WriteByte('\n')
		b.WriteString(keptRev[i])
	}
	return b.String(), len(keptRev)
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
	if block, _ := selectAndFormatHandoffWindow(handoffWindowOpts{Header: "[Delta conversation since your last turn]", SessionID: sessionID, Messages: deltaMsgs, MaxChars: maxChars, Loc: h.DefaultLocation(), AnnotateMessage: h.handoffMessageAnnotation}); block != "" {
		prefixParts = append(prefixParts, block)
	}
	if strings.TrimSpace(workspaceNote) != "" {
		prefixParts = append(prefixParts, strings.TrimSpace(workspaceNote))
	}
	if len(pendingReceipts) > 0 {
		prefixParts = append(prefixParts, formatRoutineReceiptsPrefixInLocation(pendingReceipts, h.DefaultLocation()))
	}
	if len(pendingTasks) > 0 {
		prefixParts = append(prefixParts, formatTaskReceiptsPrefixInLocation(pendingTasks, h.DefaultLocation()))
	}
	for _, vp := range volatileParts {
		if trimmed := strings.TrimSpace(vp); trimmed != "" {
			prefixParts = append(prefixParts, trimmed)
		}
	}
	return strings.Join(prefixParts, "\n\n") + "\n\n" + prompt
}
func (h *Hub) buildCrossHarnessSeedPrompt(bot config.BotConfig, sessionID string, prompt string, anchorFirst *state.ChatMessage, seedMsgs []state.ChatMessage, totalBefore int, maxChars int, workspaceNote string, platPath string, pendingReceipts []state.RoutineRun, pendingTasks []state.BotTask, memorySnapshot string, isModelSwitchOnly bool, volatileParts ...string) string {
	return h.buildCrossHarnessSeedPromptWithProjCtx(bot, sessionID, prompt, anchorFirst, seedMsgs, totalBefore, maxChars, workspaceNote, platPath, pendingReceipts, pendingTasks, memorySnapshot, isModelSwitchOnly, "", false, volatileParts...)
}
func (h *Hub) buildCrossHarnessSeedPromptWithProjCtx(bot config.BotConfig, sessionID string, prompt string, anchorFirst *state.ChatMessage, seedMsgs []state.ChatMessage, totalBefore int, maxChars int, workspaceNote string, platPath string, pendingReceipts []state.RoutineRun, pendingTasks []state.BotTask, memorySnapshot string, isModelSwitchOnly bool, prebuiltProjCtx string, hasPrebuiltProjCtx bool, volatileParts ...string) string {
	if strings.HasPrefix(strings.TrimSpace(prompt), "/") {
		return prompt
	}
	var prefixParts []string
	if strings.TrimSpace(memorySnapshot) != "" {
		prefixParts = append(prefixParts, strings.TrimSpace(memorySnapshot))
	}
	projCtx := prebuiltProjCtx
	if !hasPrebuiltProjCtx {
		projCtx = strings.TrimSpace(h.BuildBotProjectsContext(bot.ID))
	}
	if projCtx != "" {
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
	if seedBlock, _ := selectAndFormatHandoffWindow(handoffWindowOpts{Header: "[Recent conversation window]", SessionID: sessionID, AnchorFirst: anchorFirst, Messages: seedMsgs, TotalBefore: totalBefore, MaxChars: maxChars, Loc: h.DefaultLocation(), AnnotateMessage: h.handoffMessageAnnotation}); isModelSwitchOnly {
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
		prefixParts = append(prefixParts, formatRoutineReceiptsPrefixInLocation(pendingReceipts, h.DefaultLocation()))
	}
	if len(pendingTasks) > 0 {
		prefixParts = append(prefixParts, formatTaskReceiptsPrefixInLocation(pendingTasks, h.DefaultLocation()))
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
		estTokens += estimateTextTokens(formatRoutineReceiptsPrefixInLocation(pendingReceipts, h.DefaultLocation()))
	}
	if len(pendingTasks) > 0 {
		estTokens += estimateTextTokens(formatTaskReceiptsPrefixInLocation(pendingTasks, h.DefaultLocation()))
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
	return formatRoutineReceiptsPrefixInLocation(receipts, time.Local)
}
func formatRoutineReceiptsPrefixInLocation(receipts []state.RoutineRun, loc *time.Location) string {
	var lines []string
	lines = append(lines, "[Background routine receipt — results from earlier background checks, for context only; no need to repeat]")
	for _, r := range receipts {
		name := r.RoutineName
		if name == "" {
			name = r.RoutineID
		}
		ts := r.FinishedAt
		if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			ts = formatMessageTimestamp(parsed, loc)
		} else if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
			ts = formatMessageTimestamp(parsed, loc)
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
	return formatTaskReceiptsPrefixInLocation(tasks, time.Local)
}
func formatTaskReceiptsPrefixInLocation(tasks []state.BotTask, loc *time.Location) string {
	var lines []string
	lines = append(lines, "[Background task receipt — results from earlier background tasks, for context only; no need to repeat]")
	for _, t := range tasks {
		name := strings.TrimSpace(t.Title)
		if name == "" {
			name = t.ID
		}
		ts := t.FinishedAt
		if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			ts = formatMessageTimestamp(parsed, loc)
		} else if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
			ts = formatMessageTimestamp(parsed, loc)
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
			out = append(out, name+"×"+strconv.Itoa(n))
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
	h.publishCommittedMessagesWithPushAlert(res, false)
}
func (h *Hub) publishCommittedMessagesWithPushAlert(res state.TurnOutcomeResult, forceAssistantPushAlert bool) {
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
		mode := pushModeNormal
		if forceAssistantPushAlert && saved.Role == "assistant" {
			mode = pushModeForceAlert
		}
		h.broadcastInternalWithMode(Event{Type: "message", BotID: saved.BotID, Payload: saved}, mode)
		if strings.EqualFold(strings.TrimSpace(saved.OriginHost), localHost) {
			if isVisibleForPrediction(saved) {
				h.clearStaleComposerPredictionOnMessage(saved.BotID, saved.SessionID, saved.ID)
			}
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
func (h *Hub) executeTurn(ctx context.Context, lane *botLane, bot config.BotConfig, prompt string, attachments []harness.Attachment, opts SendOptions, userMsgID, queuedSessionID string, queuedTurn int, rec turnRecoveryMeta) (*harness.TurnResult, error) {
	lane.resetCrossBotSteerState(rec.restoredMeta.SteeredReplies, rec.restoredMeta.SteeredNotifyUser)
	defer lane.clearCrossBotSteerState()

	rtEnv, cleanup, err := h.buildTurnRuntimeEnv(ctx, lane, bot, opts)
	if err != nil {
		steered, _ := lane.snapshotCrossBotSteerState()
		h.deliverTurnCrossBotErrorReplies(bot.ID, userMsgID, opts, steered, err.Error())
		return nil, err
	}
	defer cleanup()

	var releaseProtectedSession func()
	defer func() {
		if releaseProtectedSession != nil {
			releaseProtectedSession()
		}
	}()
	protectSession := func(sessionID string) {
		if h.store == nil || strings.TrimSpace(sessionID) == "" {
			return
		}
		nextRelease := h.store.ProtectActiveSession(sessionID)
		prevRelease := releaseProtectedSession
		releaseProtectedSession = nextRelease
		if prevRelease != nil {
			prevRelease()
		}
	}
	retryState := &turnRetryState{
		userMsgID:       userMsgID,
		queuedSessionID: queuedSessionID,
		queuedTurn:      queuedTurn,
		rec:             rec,
		protectSession:  protectSession,
	}
	maxTotalAttempts := maxTransientTurnRetries + 2
	for attempt := 0; attempt < maxTotalAttempts; attempt++ {
		if attempt > 0 {
			lane.clearInFlightSeedContext()
		}
		pt, err := h.prepareTurnContext(ctx, lane, bot, rtEnv, prompt, attachments, opts, attempt, retryState)
		if err != nil {
			steered, _ := lane.snapshotCrossBotSteerState()
			h.deliverTurnCrossBotErrorReplies(bot.ID, userMsgID, opts, steered, err.Error())
			return nil, err
		}
		inv := h.invokeHarness(ctx, lane, bot, rtEnv, pt, retryState.userMsgID, opts)
		if inv.err != nil {
			retry, retErr := h.handleTurnError(ctx, lane, bot, pt, inv, opts, retryState)
			if retry {
				continue
			}
			recoverableShutdown := errors.Is(context.Cause(ctx), errTurnHubShutdown) && h.shouldAutoRecoverShutdown(false, pt.isSlashCmd, retryState.rec.recoveryCount)
			if !errors.Is(retErr, runnerd.ErrRunDetached) && !recoverableShutdown {
				steered, _ := lane.snapshotCrossBotSteerState()
				errMsg := retErr.Error()
				if errors.Is(context.Cause(ctx), errTurnUserStopped) {
					errMsg = "stopped by user"
				} else if errors.Is(ctx.Err(), context.Canceled) {
					errMsg = formatCancelReason(ctx, retErr)
				}
				h.deliverTurnCrossBotErrorReplies(bot.ID, pt.runID, opts, steered, errMsg)
			}
			return nil, retErr
		}
		steered, _ := lane.snapshotCrossBotSteerState()
		ct, err := h.commitTurnOutcome(lane, bot, pt, inv, opts)
		if err != nil {
			h.deliverTurnCrossBotErrorReplies(bot.ID, pt.runID, opts, steered, err.Error())
			return inv.res, err
		}
		h.deliverTurnCrossBotReplies(bot.ID, pt.runID, opts, steered, inv.res.Text, inv.res.DurationMs, inv.res.Usage.CostUSD)
		h.postTurnMaintenance(lane, bot, pt, inv, ct, retryState.rec)
		return inv.res, nil
	}
	exhaustedErr := fmt.Errorf("bot %q exhausted retries", bot.ID)
	steered, _ := lane.snapshotCrossBotSteerState()
	h.deliverTurnCrossBotErrorReplies(bot.ID, userMsgID, opts, steered, exhaustedErr.Error())
	return nil, exhaustedErr
}
func effectiveBotTurnTimeoutSec(timeoutSec int) int {
	if timeoutSec <= 0 || timeoutSec == config.LegacyDefaultBotTimeoutSec {
		return config.DefaultBotTimeoutSec
	}
	return timeoutSec
}

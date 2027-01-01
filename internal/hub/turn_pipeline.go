package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

type turnRuntimeEnv struct {
	runner       harness.Harness
	platPath     string
	mcpCmd       []string
	mcpEnv       map[string]string
	extraEnv     map[string]string
	vaultSecrets []string
	scopedTok    string
}

type turnRetryState struct {
	userMsgID           string
	queuedSessionID     string
	queuedTurn          int
	rec                 turnRecoveryMeta
	fatalSessionRetried bool
	transientRetries    int
	retryColdReason     state.ColdReason
	protectSession      func(string)
}

type preparedTurn struct {
	attempt                    int
	gen                        uint64
	prompt                     string
	isSlashCmd                 bool
	sess                       state.SessionRecord
	sc                         *config.SessionContextConfig
	binding                    state.HarnessBinding
	hasBinding                 bool
	hasOtherHarnessBinding     bool
	effectiveRuntimeSessionID  string
	missingRuntimeCleared      bool
	crossHostSuperseded        bool
	preTurnRotationID          string
	pendingColdReason          state.ColdReason
	retryColdReason            state.ColdReason
	fatalSessionRetried        bool
	prevContextTokensForSwitch int
	prevContextWindowForSwitch int
	modelSwitch                modelSwitchDecision
	effCtxWindow               int
	runAutoCompactThresholdPct int
	extraEnv                   map[string]string
	rotatedPrevSessionID       string
	rotatedPrevTurns           int
	pendingReceipts            []state.RoutineRun
	pendingTasks               []state.BotTask
	prevTurnCount              int
	prevContextTokens          int
	prevCacheTouchAt           string
	turnNum                    int
	handoffKind                harnessHandoffKind
	isModelSwitchHandoff       bool
	deferHandoffSync           bool
	isFreshSession             bool
	memSnapshot                string
	currentProjCtx             string
	turnStartAgentsDigest      string
	agentsInstructionsChanged  bool
	terminalCursors            map[string]int64
	projCtxTracked             bool
	projCtxTarget              string
	projCtxDigest              string
	projCtxCleared             bool
	effectivePrompt            string
	turnAttachments            []harness.Attachment
	readOnlyPaths              []string
	attachMode                 bool
	runID                      string
	trackInFlight              bool
	progressTracker            *inFlightProgressTracker
	execStart                  time.Time
	turnStart                  time.Time
	harnessStart               time.Time
	contextBuildMs             int64
	queueWaitMs                int64
	placementOutcome           string
	buildMetrics               turnBuildMetrics
	rotDec                     cachewindow.RotationDecision
	rotDecRan                  bool
	rotProfTTL                 int
	localHost                  string
	restoredTurnStartUnknown   bool
	turn1RotSeedChars          int
	turn1PromptVarEstTokens    int
	turn1PromptNoisy           bool
	sysPromptAppend            string
}

type turnInvocation struct {
	res               *harness.TurnResult
	usedRunnerd       bool
	err               error
	liveSnap          *LiveTurnStatus
	tools             []string
	observedToolCalls int
	ttftMs            int64
}

type committedTurn struct {
	commitRes              state.TurnOutcomeResult
	target                 cachewindow.Target
	modelToSave            string
	actualContextTokens    int
	firstStepContextTokens int
	firstTotal             int
	firstCacheRead         int
	firstCacheWrite        int
	firstExact             bool
	telemetryPresent       bool
	cacheHitRate           *float64
	coldReason             state.ColdReason
	coldFreshRuntime       bool
	sameTarget             bool
	targetChanged          bool
	isCompactTurn          bool
	bindingCacheTTLSec     int
	detectedCacheTTLSec    int
	turnIdleSec            int
	doRotate               bool
	willArchive            bool
	handoff                string
	rotateStatus           string
	pendingRotateBeforeTok int
	boundRuntimeID         string
	passiveHit             int
	passiveIdleSec         int
	passiveSkipReason      string
	rotateDecision         string
}

// buildTurnRuntimeEnv prepares the shared harness runner, MCP environment, vault secrets,
// workspace bootstrap, and hop tracking shared by executeTurn, runAutoCompactTurn, and
// runPebbleCompactTurn.
func (h *Hub) buildTurnRuntimeEnv(ctx context.Context, lane *botLane, bot config.BotConfig, opts SendOptions) (*turnRuntimeEnv, func(), error) {
	if h == nil || h.registry == nil {
		return nil, nil, errors.New("harness registry unavailable")
	}
	runner, err := h.registry.Get(bot.Harness)
	if err != nil {
		return nil, nil, err
	}
	if runner == nil {
		return nil, nil, fmt.Errorf("harness %q unavailable", bot.Harness)
	}
	needCfgCopy := bot.Harness == "opencode" && bot.Workspace != ""
	var hubURL, cfgPath, sharedDir string
	var mcpCmd []string
	var cfgCopy config.HubConfig
	h.lanesMu.RLock()
	if h.cfg != nil {
		hubURL, cfgPath, sharedDir, mcpCmd = h.cfg.HTTP.BaseURL(), h.cfg.ConfigPath, h.cfg.SharedDir, config.MCPCommand(h.cfg, bot.ID)
		if needCfgCopy {
			cfgCopy = *h.cfg
		}
	}
	h.lanesMu.RUnlock()
	scopedTok := h.GetOrIssueBotToken(bot.ID)
	if bot.Harness == "opencode" && bot.Workspace != "" && scopedTok != "" {
		if info, statErr := os.Stat(bot.Workspace); statErr == nil && info.IsDir() {
			_ = config.EnsureOpenCodeMCPConfig(&bot, &cfgCopy, scopedTok)
		}
	}
	platPath, extraEnv := h.platformInstructionsPath(), map[string]string{
		"PEBBLE_URL":    hubURL,
		"PEBBLE_BOT_ID": bot.ID,
	}
	config.ApplyWorkspacePathEnv(extraEnv, bot.Workspace, sharedDir)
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
	turnHop := max(0, opts.Hop)
	if isUserDirectSource(opts) {
		turnHop = 0
	}
	h.setActiveBotHop(bot.ID, turnHop)
	lane.directUserTurn.Store(isPrimaryBotManageSource(opts))
	cleanup := func() {
		lane.clearInFlightSeedContext()
		lane.directUserTurn.Store(false)
		h.clearActiveBotHop(bot.ID)
	}
	var mcpEnv map[string]string
	if scopedTok != "" {
		mcpEnv = map[string]string{"PEBBLE_API_TOKEN": scopedTok}
	}
	if h.canCoordinatorApprove(bot.ID) {
		extraEnv["PEBBLE_COORDINATOR_CAN_APPROVE"] = "1"
		if mcpEnv == nil {
			mcpEnv = make(map[string]string, 1)
		}
		mcpEnv["PEBBLE_COORDINATOR_CAN_APPROVE"] = "1"
	}
	gAllow, gDeny := h.globalMCPPolicy()
	mcpEnv = applyExternalMCPEnv(mcpEnv, mergeMCPPolicyLists(gAllow, bot.MCPAllow), mergeMCPPolicyLists(gDeny, bot.MCPDeny))
	return &turnRuntimeEnv{
		runner:       runner,
		platPath:     platPath,
		mcpCmd:       mcpCmd,
		mcpEnv:       mcpEnv,
		extraEnv:     extraEnv,
		vaultSecrets: vaultSecrets,
		scopedTok:    scopedTok,
	}, cleanup, nil
}

// Stage 1: prepareTurnContext resolves session/binding state, pre-turn rotations,
// handoff/seed/project/terminal context, attachments, and in-flight tracking metadata.
func (h *Hub) prepareTurnContext(ctx context.Context, lane *botLane, bot config.BotConfig, rtEnv *turnRuntimeEnv, prompt string, attachments []harness.Attachment, opts SendOptions, attempt int, retryState *turnRetryState) (*preparedTurn, error) {
	pt := &preparedTurn{
		attempt:             attempt,
		gen:                 lane.sessionGen.Load(),
		prompt:              prompt,
		isSlashCmd:          opts.ForwardedFrom == nil && strings.HasPrefix(strings.TrimSpace(prompt), "/"),
		retryColdReason:     retryState.retryColdReason,
		fatalSessionRetried: retryState.fatalSessionRetried,
		extraEnv:            maps.Clone(rtEnv.extraEnv),
		localHost:           strings.TrimSpace(h.HostID()),
	}
	rec := retryState.rec
	if h.store != nil {
		var sErr error
		pt.sess, sErr = h.store.EnsureActiveSession(bot.ID, bot.Harness, bot.Model)
		if sErr != nil {
			return nil, sErr
		}
		if retryState != nil && retryState.protectSession != nil {
			retryState.protectSession(pt.sess.ID)
		}
		h.onActiveSessionEnsured(bot.ID, pt.sess, bot.Harness, bot.Model)
		if retryState.userMsgID != "" && (pt.sess.ID != retryState.queuedSessionID || retryState.queuedTurn != pt.sess.TurnCount+1) {
			targetTurn := pt.sess.TurnCount + 1
			h.reassignUserMessageSession(bot.ID, retryState.userMsgID, pt.sess.ID, targetTurn)
			retryState.queuedSessionID, retryState.queuedTurn = pt.sess.ID, targetTurn
		}
	}
	pt.execStart = h.now()
	pt.turnStart = pt.execStart
	if !opts.EnqueuedAt.IsZero() {
		if qw := pt.execStart.Sub(opts.EnqueuedAt).Milliseconds(); qw > 0 {
			pt.queueWaitMs = qw
		}
	}
	pt.placementOutcome = strings.TrimSpace(opts.PlacementOutcome)
	if pt.placementOutcome == "" {
		pt.placementOutcome = "local"
	}
	if rec.attachRunID != "" && attempt == 0 {
		pt.restoredTurnStartUnknown = rec.restoredTurnStart.IsZero()
		if !rec.restoredTurnStart.IsZero() {
			pt.turnStart = rec.restoredTurnStart
		}
	}
	var (
		sessionDbDur           time.Duration
		memSnapDur             time.Duration
		projCtxDur             time.Duration
		attachDur              time.Duration
		prebuiltMemSnapshot    string
		hasPrebuiltMemSnapshot bool
	)
	if rec.attachRunID != "" && attempt == 0 {
		pt.rotatedPrevSessionID = strings.TrimSpace(rec.restoredMeta.RotatedPrevSessionID)
		pt.rotatedPrevTurns = rec.restoredMeta.RotatedPrevTurns
		pt.crossHostSuperseded = rec.restoredMeta.CrossHostSuperseded
		pt.pendingColdReason = state.NormalizeColdReason(string(rec.restoredMeta.PendingColdReason))
	}
	if h.store != nil {
		dbT0 := h.now()
		pt.pendingReceipts, _ = h.store.ListPendingReceipts(bot.ID, 5)
		pt.pendingTasks, _ = h.store.ListPendingTaskReceipts(bot.ID, 5)
		sessionDbDur += h.now().Sub(dbT0)
	}
	h.lanesMu.RLock()
	pt.sc = bot.EffectiveSessionContext(h.cfg)
	h.lanesMu.RUnlock()

	if h.store != nil && pt.sess.ID != "" && bot.Harness != "" {
		dbT0 := h.now()
		pt.binding, pt.hasBinding, _ = h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, pt.sess.ID, bot.Harness)
		sessionDbDur += h.now().Sub(dbT0)
		if pt.hasBinding {
			pt.effectiveRuntimeSessionID = strings.TrimSpace(pt.binding.RuntimeSessionID)
		} else if pt.sess.RuntimeSessionID != "" && (pt.sess.Harness == "" || pt.sess.Harness == bot.Harness) {
			pt.effectiveRuntimeSessionID = strings.TrimSpace(pt.sess.RuntimeSessionID)
		}
	} else {
		pt.effectiveRuntimeSessionID = strings.TrimSpace(pt.sess.RuntimeSessionID)
	}
	if !pt.hasBinding && h.store != nil && pt.sess.ID != "" && bot.Harness != "" {
		if allBindings, bErr := h.store.ListHarnessBindings(state.HarnessBindingOwnerSession, pt.sess.ID); bErr == nil {
			for _, ob := range allBindings {
				if ob.Harness != "" && !strings.EqualFold(strings.TrimSpace(ob.Harness), strings.TrimSpace(bot.Harness)) {
					pt.hasOtherHarnessBinding = true
					break
				}
			}
		}
	}
	sameHarness := strings.TrimSpace(pt.sess.Harness) == "" || strings.EqualFold(strings.TrimSpace(pt.sess.Harness), strings.TrimSpace(bot.Harness))
	staleRemoteOwner := false
	var (
		warmHost        string
		warmExecAt      string
		warmCtx         int
		warmOK          bool
		queriedWarmTurn bool
	)
	if pt.hasBinding && strings.TrimSpace(pt.binding.HostID) != "" && pt.localHost != "" && !strings.EqualFold(strings.TrimSpace(pt.binding.HostID), pt.localHost) {
		staleRemoteOwner = true
	} else if pt.hasBinding && pt.effectiveRuntimeSessionID != "" && h.store != nil && pt.sess.ID != "" && pt.localHost != "" {
		dbT0 := h.now()
		warmHost, warmExecAt, warmCtx, warmOK = h.store.LatestSessionWarmTurn(pt.sess.ID)
		queriedWarmTurn = true
		sessionDbDur += h.now().Sub(dbT0)
		if warmOK && warmHost != "" && !strings.EqualFold(warmHost, pt.localHost) {
			localTouch := state.NormalizeTimestampUTC(pt.binding.LastCacheTouchAt)
			if localTouch == "" {
				localTouch = state.NormalizeTimestampUTC(pt.binding.UpdatedAt)
			}
			if localTouch == "" || warmExecAt > localTouch {
				staleRemoteOwner = true
				log.Printf("[pebble] local harness binding for bot=%s session=%s harness=%s superseded by newer turn on host %s (local=%s localTouch=%s remoteExec=%s); clearing stale binding for fresh handoff", bot.ID, pt.sess.ID, bot.Harness, warmHost, pt.localHost, localTouch, warmExecAt)
			}
		}
	} else if !pt.hasBinding && !pt.hasOtherHarnessBinding && pt.pendingColdReason != state.ColdReasonHarnessSwitched && pt.sess.TurnCount > 0 && sameHarness && pt.localHost != "" {
		remoteHost := ""
		if ownerHost := strings.TrimSpace(pt.sess.OwnerHost); ownerHost != "" && !strings.EqualFold(ownerHost, pt.localHost) {
			remoteHost = ownerHost
		} else if h.store != nil && pt.sess.ID != "" {
			dbT0 := h.now()
			warmHost, warmExecAt, warmCtx, warmOK = h.store.LatestSessionWarmTurn(pt.sess.ID)
			queriedWarmTurn = true
			sessionDbDur += h.now().Sub(dbT0)
			if warmOK && warmHost != "" && !strings.EqualFold(warmHost, pt.localHost) {
				remoteHost = warmHost
			}
		}
		if remoteHost != "" {
			staleRemoteOwner = true
			log.Printf("[pebble] session without local harness binding for bot=%s session=%s harness=%s was last owned by host %s (local=%s); starting cross-host handoff", bot.ID, pt.sess.ID, bot.Harness, remoteHost, pt.localHost)
		}
	}
	preClearContextTokens := pt.sess.LastContextTokens
	if preClearContextTokens == 0 && pt.hasBinding {
		preClearContextTokens = pt.binding.LastContextTokens
	}
	if staleRemoteOwner && h.store != nil && pt.sess.ID != "" && (preClearContextTokens == 0 || (pt.hasBinding && preClearContextTokens == pt.binding.LastContextTokens)) {
		if !queriedWarmTurn {
			dbT0 := h.now()
			warmHost, warmExecAt, warmCtx, warmOK = h.store.LatestSessionWarmTurn(pt.sess.ID)
			queriedWarmTurn = true
			sessionDbDur += h.now().Sub(dbT0)
		}
		if warmOK && warmHost != "" && (pt.localHost == "" || !strings.EqualFold(warmHost, pt.localHost)) && warmCtx > 0 {
			localTouch := ""
			if pt.hasBinding && (strings.TrimSpace(pt.binding.HostID) == "" || pt.localHost == "" || strings.EqualFold(strings.TrimSpace(pt.binding.HostID), pt.localHost)) {
				localTouch = state.NormalizeTimestampUTC(pt.binding.LastCacheTouchAt)
				if localTouch == "" {
					localTouch = state.NormalizeTimestampUTC(pt.binding.UpdatedAt)
				}
			}
			if localTouch == "" || warmExecAt > localTouch {
				preClearContextTokens = warmCtx
			}
		}
	}
	clearedSessionContext := false
	if staleRemoteOwner {
		if strings.TrimSpace(pt.binding.HostID) != "" && !strings.EqualFold(strings.TrimSpace(pt.binding.HostID), pt.localHost) {
			log.Printf("[pebble] harness binding for bot=%s session=%s harness=%s owned by host %s (local=%s); clearing stale binding for fresh handoff", bot.ID, pt.sess.ID, bot.Harness, pt.binding.HostID, pt.localHost)
		}
		pt.crossHostSuperseded = true
		if preClearContextTokens > 0 {
			clearedSessionContext = true
		}
		if h.store != nil && pt.sess.ID != "" && bot.Harness != "" {
			dbT0 := h.now()
			_ = h.store.ClearSessionHarnessRuntimeWithReason(pt.sess.ID, bot.Harness, state.ColdReasonCrossHostSuperseded)
			h.InvalidateBotStatusCache(bot.ID)
			pt.binding, pt.hasBinding, _ = h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, pt.sess.ID, bot.Harness)
			if refreshed, ok := h.store.GetSessionByID(pt.sess.ID); ok {
				pt.sess = refreshed
			}
			sessionDbDur += h.now().Sub(dbT0)
		} else {
			pt.sess.RuntimeSessionID, pt.sess.LastContextTokens, pt.sess.LastContextWindowTokens, pt.sess.LastCacheTouchAt = "", 0, 0, ""
		}
		pt.effectiveRuntimeSessionID = ""
	}
	if pt.effectiveRuntimeSessionID != "" && !harness.HasRuntimeSession(rtEnv.runner, bot, pt.effectiveRuntimeSessionID) {
		log.Printf("[pebble] runtime session %s for bot=%s harness=%s not found locally; clearing stale binding for fresh handoff", pt.effectiveRuntimeSessionID, bot.ID, bot.Harness)
		pt.missingRuntimeCleared = true
		if preClearContextTokens > 0 {
			clearedSessionContext = true
		}
		if h.store != nil && pt.sess.ID != "" && bot.Harness != "" {
			dbT0 := h.now()
			_ = h.store.ClearSessionHarnessRuntimeWithReason(pt.sess.ID, bot.Harness, state.ColdReasonMissingRuntimeSession)
			h.InvalidateBotStatusCache(bot.ID)
			pt.binding, pt.hasBinding, _ = h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, pt.sess.ID, bot.Harness)
			if refreshed, ok := h.store.GetSessionByID(pt.sess.ID); ok {
				pt.sess = refreshed
			}
			sessionDbDur += h.now().Sub(dbT0)
		} else {
			pt.sess.RuntimeSessionID, pt.sess.LastContextTokens, pt.sess.LastContextWindowTokens, pt.sess.LastCacheTouchAt = "", 0, 0, ""
		}
		pt.effectiveRuntimeSessionID = ""
	}
	if h.store != nil && pt.sess.ID != "" && pt.retryColdReason == state.ColdReasonNone {
		dbT0 := h.now()
		if pr, pErr := h.store.ConsumePendingColdReason(bot.ID, pt.sess.ID); pErr == nil && pr != state.ColdReasonNone {
			if !pt.crossHostSuperseded && !pt.missingRuntimeCleared {
				pt.pendingColdReason = pr
			}
		}
		sessionDbDur += h.now().Sub(dbT0)
	}
	if pt.hasBinding && pt.effectiveRuntimeSessionID == "" && !pt.crossHostSuperseded && !pt.missingRuntimeCleared && pt.retryColdReason == state.ColdReasonNone {
		prevReason := state.NormalizeColdReason(string(pt.binding.LastColdReason))
		if prevReason == state.ColdReasonCrossHostSuperseded {
			pt.crossHostSuperseded = true
		} else if prevReason.IsExpectedFreshColdStart() && pt.pendingColdReason == state.ColdReasonNone {
			pt.pendingColdReason = prevReason
		}
	}
	prevExecutedTarget, hasPrevExecuted := resolveLastExecutedTarget(bot.Harness, pt.sess.Harness, pt.sess.Provider, pt.sess.Model, pt.binding, pt.hasBinding)
	pt.prevContextTokensForSwitch = pt.sess.LastContextTokens
	if pt.prevContextTokensForSwitch == 0 && pt.hasBinding {
		pt.prevContextTokensForSwitch = pt.binding.LastContextTokens
	}
	pt.prevContextWindowForSwitch = pt.sess.LastContextWindowTokens
	if pt.prevContextWindowForSwitch == 0 && pt.hasBinding {
		pt.prevContextWindowForSwitch = pt.binding.LastContextWindowTokens
	}
	pt.modelSwitch = evaluateModelSwitch(bot.Harness, prevExecutedTarget, hasPrevExecuted && pt.sess.TurnCount > 0 && pt.effectiveRuntimeSessionID != "", bot.Model, pt.prevContextTokensForSwitch, pt.sc, bot.Env)
	if !pt.modelSwitch.ModelChanged && pt.pendingColdReason == state.ColdReasonModelSwitched && pt.sess.TurnCount > 0 && pt.effectiveRuntimeSessionID != "" {
		minRotate := config.DefaultSessionMinRotateTokens
		if pt.sc != nil {
			minRotate = pt.sc.EffectiveMinRotateTokens()
		}
		pt.modelSwitch.ModelChanged = true
		pt.modelSwitch.ForceFreshRuntime = (pt.prevContextTokensForSwitch > 0 && minRotate > 0 && pt.prevContextTokensForSwitch >= minRotate) ||
			exceedsResumeContextSafetyForModel(pt.sc, pt.modelSwitch.NextTarget.Model, pt.prevContextTokensForSwitch, 0)
	}
	modelForWindow := strings.TrimSpace(bot.Model)
	if modelForWindow == "" && (pt.sess.Harness == "" || pt.sess.Harness == bot.Harness) {
		modelForWindow = strings.TrimSpace(pt.sess.Model)
	}
	if modelForWindow == "" && pt.hasBinding {
		modelForWindow = strings.TrimSpace(pt.binding.LastModel)
	}
	pt.effCtxWindow = effectiveContextWindowTokensForModel(pt.sc, modelForWindow, pt.prevContextWindowForSwitch)
	compactThresholdPct := pt.sc.EffectiveAutoCompactThresholdPct()
	pt.runAutoCompactThresholdPct = compactThresholdPct
	if h.shouldSuppressNativeAutoCompact(pt.sc) {
		pt.runAutoCompactThresholdPct = 0
		if strings.EqualFold(bot.Harness, "claude") {
			pt.extraEnv["DISABLE_AUTO_COMPACT"] = "1"
		}
	}
	compactRunOpts := harness.RunOptions{Bot: bot, ContextWindowTokens: pt.effCtxWindow, AutoCompactThresholdPct: pt.runAutoCompactThresholdPct}
	var (
		unseenCacheValid bool
		unseenCacheSess  string
		unseenCacheSeq   int64
		unseenCacheMsgs  []state.ChatMessage
		unseenCacheErr   error
	)
	getUnseenAfterSeq := func(sessID string, afterSeq int64) ([]state.ChatMessage, error) {
		if unseenCacheValid && unseenCacheSess == sessID && unseenCacheSeq == afterSeq {
			return unseenCacheMsgs, unseenCacheErr
		}
		dbT0 := h.now()
		msgs, err := h.store.SessionContextMessagesAfterSeq(sessID, afterSeq, retryState.userMsgID)
		sessionDbDur += h.now().Sub(dbT0)
		unseenCacheValid = true
		unseenCacheSess = sessID
		unseenCacheSeq = afterSeq
		unseenCacheMsgs = msgs
		unseenCacheErr = err
		return msgs, err
	}
	if !pt.modelSwitch.ModelChanged && attempt == 0 && !pt.isSlashCmd && h.store != nil && pt.sess.TurnCount >= 1 && pt.effectiveRuntimeSessionID != "" {
		curCtx := pt.sess.LastContextTokens
		if curCtx == 0 && pt.hasBinding {
			curCtx = pt.binding.LastContextTokens
		}
		target := cachewindow.NormalizeTarget(bot.Harness, pt.sess.Provider, pt.sess.Model, bot.Model)
		cliffModel := strings.TrimSpace(modelForWindow)
		if cliffModel == "" {
			cliffModel = strings.TrimSpace(target.Model)
		}
		compactThresholdTokens := effectiveAutoCompactThresholdTokens(pt.effCtxWindow, compactThresholdPct, cliffModel)
		sameHarnessSession := pt.sess.Harness == "" || pt.sess.Harness == bot.Harness
		hasCrossHarnessUnseen := false
		if pt.hasBinding && pt.effectiveRuntimeSessionID != "" {
			if unseen, qErr := getUnseenAfterSeq(pt.sess.ID, pt.binding.LastSyncedSeq); qErr == nil && len(unseen) > 0 {
				hasCrossHarnessUnseen = true
			}
		}
		needsContextLimitFallback := sameHarnessSession && !hasCrossHarnessUnseen && !harness.HandlesNativeAutoCompact(rtEnv.runner, compactRunOpts) && !harness.SupportsCompact(rtEnv.runner) && compactThresholdTokens > 0 && curCtx >= compactThresholdTokens
		var dec cachewindow.RotationDecision
		var seedMsgs, seedChars, memChars, estSeedTokens int
		rotateCacheTouchAt := strings.TrimSpace(pt.sess.LastCacheTouchAt)
		if rotateCacheTouchAt == "" && pt.hasBinding {
			rotateCacheTouchAt = strings.TrimSpace(pt.binding.LastCacheTouchAt)
		}
		var (
			lastTouchParsed bool
			lastTouch       time.Time
			lastTouchOK     bool
		)
		parseRotateTouch := func() (time.Time, bool) {
			if !lastTouchParsed {
				lastTouchParsed = true
				lastTouch, lastTouchOK = parseTimestamp(rotateCacheTouchAt)
			}
			return lastTouch, lastTouchOK
		}
		var (
			profLoaded bool
			cachedProf cachewindow.Profile
		)
		loadCacheProfile := func() cachewindow.Profile {
			if !profLoaded {
				profLoaded = true
				dbT0 := h.now()
				if sp, found, err := h.store.GetCacheWindowProfile(target.Key()); err == nil && found {
					cachedProf = stateProfileToCacheWindow(sp)
					pt.rotProfTTL = cachedProf.EstimatedTTLSec
				}
				sessionDbDur += h.now().Sub(dbT0)
			}
			return cachedProf
		}
		if needsContextLimitFallback {
			msT0 := h.now()
			prebuiltMemSnapshot = h.buildMemorySnapshot(ctx, bot, 0)
			memSnapDur += h.now().Sub(msT0)
			hasPrebuiltMemSnapshot = true
			estSeedTokens, seedMsgs, seedChars, memChars = h.estimateSeedTokens(bot, pt.sc, prebuiltMemSnapshot, retryState.userMsgID, prompt, rtEnv.platPath, pt.pendingReceipts, pt.pendingTasks)
			dec = cachewindow.RotationDecision{ShouldRotate: true, Reason: "context_limit_fallback"}
			pt.rotDec, pt.rotDecRan = dec, true
		} else if pt.sc.IsAutoRotateForHarness(bot.Harness) && rotateCacheTouchAt != "" {
			if lt, ok := parseRotateTouch(); ok {
				idleSec := int(pt.turnStart.Sub(lt).Seconds())
				prof := loadCacheProfile()
				minRotateTokens := pt.sc.EffectiveMinRotateTokens()
				// Skip expensive memory snapshot + seed estimation when DecideRotation
				// will unconditionally exit early on active_session or below_min_rotate_tokens.
				if idleSec > 0 && curCtx >= minRotateTokens {
					msT0 := h.now()
					prebuiltMemSnapshot = h.buildMemorySnapshot(ctx, bot, 0)
					memSnapDur += h.now().Sub(msT0)
					hasPrebuiltMemSnapshot = true
					estSeedTokens, seedMsgs, seedChars, memChars = h.estimateSeedTokens(bot, pt.sc, prebuiltMemSnapshot, retryState.userMsgID, prompt, rtEnv.platPath, pt.pendingReceipts, pt.pendingTasks)
				}
				sessionTTL := pt.sess.LastCacheTTLSec
				if sessionTTL <= 0 && pt.hasBinding {
					sessionTTL = pt.binding.LastCacheTTLSec
				}
				dec = cachewindow.DecideRotation(cachewindow.RotationInput{
					Target: target, Profile: prof, IdleSec: idleSec, LastTurnDurationSec: int(lane.lastTurnDurationSec.Load()), CurrentContextTokens: curCtx, ContextWindowTokens: pt.effCtxWindow, EstSeedTokens: estSeedTokens, MinRotateTokens: minRotateTokens, SessionCacheTTLSec: sessionTTL, ManualTTLSec: pt.sc.EffectiveManualTTLForHarness(bot.Harness), FallbackTTLSec: pt.sc.EffectiveFallbackTTLSec(), AutoRotateEnabled: true,
					ExplorationDue: h.shouldExploreCacheWindow(target.Key(), prof), ShortFollowUpGuard: isShortFollowUpPrompt(prompt), ActiveSubtasks: h.hasActiveBotSubtasks(bot.ID),
				})
				if dec.ShouldRotate && isRetiredWarmRotationReason(dec.Reason) {
					dec.ShouldRotate = false
					dec.Reason = "warm_rotation_retired"
				}
				pt.rotDec, pt.rotDecRan = dec, true
			}
		}
		if !dec.ShouldRotate {
			hasStagedOnCold := lane.compact.hasOnColdHandoffForSession(pt.sess.ID) || strings.TrimSpace(pt.sess.HandoffNote) != ""
			coldIdleSec := 0
			if rotateCacheTouchAt != "" {
				if lt, ok := parseRotateTouch(); ok {
					coldIdleSec = int(pt.turnStart.Sub(lt).Seconds())
				}
			} else {
				lastAct := strings.TrimSpace(pt.sess.LastActiveAt)
				if attempt == 0 && retryState != nil && retryState.rec.prevSessionLastActiveAt != "" && (retryState.queuedSessionID == "" || pt.sess.ID == retryState.queuedSessionID) {
					lastAct = strings.TrimSpace(retryState.rec.prevSessionLastActiveAt)
				}
				if lastAct != "" {
					if lt, ok := parseTimestamp(lastAct); ok {
						coldIdleSec = int(pt.turnStart.Sub(lt).Seconds())
					}
				}
			}
			if hasStagedOnCold && coldIdleSec > 0 && !pt.modelSwitch.ForceFreshRuntime && !staleRemoteOwner {
				sessionTTL := pt.sess.LastCacheTTLSec
				if sessionTTL <= 0 && pt.hasBinding {
					sessionTTL = pt.binding.LastCacheTTLSec
				}
				resolvedTTL := cachewindow.ResolveTTL(cachewindow.ResolveTTLInput{
					Target:             target,
					Profile:            loadCacheProfile(),
					SessionCacheTTLSec: sessionTTL,
					ManualTTLSec:       pt.sc.EffectiveManualTTLForHarness(bot.Harness),
					FallbackTTLSec:     pt.sc.EffectiveFallbackTTLSec(),
				})
				stagedDec := evaluateStagedOnColdRotation(stagedOnColdRotationInput{
					HasStagedOnCold:     true,
					IdleSec:             coldIdleSec,
					LastTurnDurationSec: int(lane.lastTurnDurationSec.Load()),
					ResolvedTTL:         resolvedTTL,
					AlreadyRotating:     dec.ShouldRotate,
				})
				if stagedDec.ShouldRotate {
					if !hasPrebuiltMemSnapshot {
						msT0 := h.now()
						prebuiltMemSnapshot = h.buildMemorySnapshot(ctx, bot, 0)
						memSnapDur += h.now().Sub(msT0)
						hasPrebuiltMemSnapshot = true
					}
					estSeedTokens, seedMsgs, seedChars, memChars = h.estimateSeedTokens(bot, pt.sc, prebuiltMemSnapshot, retryState.userMsgID, prompt, rtEnv.platPath, pt.pendingReceipts, pt.pendingTasks)
					dec = cachewindow.RotationDecision{
						ShouldRotate:    true,
						Reason:          "cold_turn_compact",
						IdleSec:         coldIdleSec,
						EffectiveTTLSec: stagedDec.EffectiveTTLSec,
						TTLSource:       stagedDec.TTLSource,
					}
					pt.rotDec, pt.rotDecRan = dec, true
				}
			}
			if !dec.ShouldRotate {
				coldPol := evaluateColdTurnOpportunisticCompaction(coldTurnPolicyInput{
					IdleSec:               coldIdleSec,
					ModelSwitchForceFresh: pt.modelSwitch.ForceFreshRuntime,
					StaleRemoteOwner:      staleRemoteOwner,
					PrevContextTokens:     curCtx,
					AlreadyRotating:       dec.ShouldRotate,
				})
				if coldPol.ShouldCompactRotate && !pt.modelSwitch.ForceFreshRuntime && !staleRemoteOwner {
					if !hasPrebuiltMemSnapshot {
						msT0 := h.now()
						prebuiltMemSnapshot = h.buildMemorySnapshot(ctx, bot, 0)
						memSnapDur += h.now().Sub(msT0)
						hasPrebuiltMemSnapshot = true
					}
					estSeedTokens, seedMsgs, seedChars, memChars = h.estimateSeedTokens(bot, pt.sc, prebuiltMemSnapshot, retryState.userMsgID, prompt, rtEnv.platPath, pt.pendingReceipts, pt.pendingTasks)
					dec = cachewindow.RotationDecision{ShouldRotate: true, Reason: coldPol.Reason, IdleSec: coldIdleSec}
					pt.rotDec, pt.rotDecRan = dec, true
				}
			}
		}
		if dec.ShouldRotate {
			prevSess := pt.sess
			archiveStatus := "cache_rotated"
			archiveHandoff := ""
			stagedHandoff := lane.compact.takeOnColdHandoffForSession(prevSess.ID)
			if stagedHandoff == "" {
				stagedHandoff = strings.TrimSpace(prevSess.HandoffNote)
			}
			if dec.Reason == "cold_turn_compact" || stagedHandoff != "" {
				archiveStatus = "compacted"
				archiveHandoff = stagedHandoff
			}
			archiveHandoff = appendCarryoverToHandoffNote(archiveHandoff, h.buildUnclosedDeliverablesCarryover(ctx, bot))
			if _, archived, _ := h.store.ArchiveSessionByID(prevSess.ID, archiveStatus, "", archiveHandoff); archived {
				h.InvalidateBotStatusCache(bot.ID)
				pt.rotatedPrevSessionID, pt.rotatedPrevTurns = prevSess.ID, prevSess.TurnCount
				h.clearSessionAllow(bot.ID)
				newSess, sErr := h.store.EnsureActiveSession(bot.ID, bot.Harness, bot.Model)
				if sErr != nil {
					return nil, sErr
				}
				if retryState != nil && retryState.protectSession != nil {
					retryState.protectSession(newSess.ID)
				}
				h.InvalidateBotStatusCache(bot.ID)
				pt.sess, pt.binding, pt.hasBinding, pt.effectiveRuntimeSessionID = newSess, state.HarnessBinding{}, false, ""
				pt.modelSwitch = modelSwitchDecision{NextTarget: resolveDesiredModelTarget(bot.Harness, bot.Model, bot.Env)}
				if retryState.userMsgID != "" {
					targetTurn := pt.sess.TurnCount + 1
					h.reassignUserMessageSession(bot.ID, retryState.userMsgID, pt.sess.ID, targetTurn)
					retryState.queuedSessionID, retryState.queuedTurn = pt.sess.ID, targetTurn
				}
				rotRec := state.ContextRotationRecord{
					ID:                  state.NewContextRotationID(),
					BotID:               bot.ID,
					OldSessionID:        prevSess.ID,
					NewSessionID:        newSess.ID,
					Harness:             target.Harness,
					Provider:            target.Provider,
					Model:               target.Model,
					Reason:              dec.Reason,
					TTLSource:           dec.TTLSource,
					IdleSec:             dec.IdleSec,
					EffectiveTTLSec:     dec.EffectiveTTLSec,
					HitProb:             dec.HitProb,
					PrevContextTokens:   curCtx,
					SeedMessages:        seedMsgs,
					SeedChars:           seedChars,
					MemorySnapshotChars: memChars,
					EstSeedTokens:       estSeedTokens,
					CreatedAt:           pt.turnStart.UTC().Format(time.RFC3339Nano),
				}
				h.rotationLedger().RecordPreTurnRotation(rotRec, newSess.ID, 0, retryState.userMsgID, pt.turnStart)
				pt.turn1RotSeedChars = seedChars
				lane.setInFlightSeedContext(newSess.ID, estSeedTokens)
				h.emitStatus(lane)
			}
		}
	}
	pt.prevTurnCount, pt.prevContextTokens, pt.prevCacheTouchAt, pt.turnNum = pt.sess.TurnCount, pt.sess.LastContextTokens, pt.sess.LastCacheTouchAt, pt.sess.TurnCount+1
	if pt.prevCacheTouchAt == "" && pt.hasBinding {
		pt.prevCacheTouchAt = pt.binding.LastCacheTouchAt
	}
	var (
		deltaMsgs     []state.ChatMessage
		seedMsgs      []state.ChatMessage
		anchorFirst   *state.ChatMessage
		totalBefore   int
		workspaceNote string
	)
	if h.store != nil && pt.isSlashCmd && pt.sess.ID != "" {
		if pt.hasBinding && pt.effectiveRuntimeSessionID != "" {
			if unseen, qErr := getUnseenAfterSeq(pt.sess.ID, pt.binding.LastSyncedSeq); qErr == nil && len(unseen) > 0 {
				pt.deferHandoffSync = true
			}
		} else if pt.effectiveRuntimeSessionID == "" && pt.sess.TurnCount > 0 {
			pt.deferHandoffSync = true
		}
	}
	if h.store != nil && !pt.isSlashCmd && pt.sess.ID != "" {
		if pt.effectiveRuntimeSessionID != "" && pt.sess.TurnCount > 0 && pt.modelSwitch.ForceFreshRuntime {
			hasUnseenDelta := false
			if pt.hasBinding {
				if unseen, qErr := getUnseenAfterSeq(pt.sess.ID, pt.binding.LastSyncedSeq); qErr == nil && len(unseen) > 0 {
					hasUnseenDelta = true
				}
			}
			if pt.sess.ID != "" && bot.Harness != "" {
				dbT0 := h.now()
				_ = h.store.ClearSessionHarnessRuntimeWithReason(pt.sess.ID, bot.Harness, state.ColdReasonNone)
				h.InvalidateBotStatusCache(bot.ID)
				pt.binding, pt.hasBinding, _ = h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, pt.sess.ID, bot.Harness)
				if refreshed, ok := h.store.GetSessionByID(pt.sess.ID); ok {
					pt.sess = refreshed
				}
				sessionDbDur += h.now().Sub(dbT0)
			} else {
				pt.sess.RuntimeSessionID, pt.sess.LastContextTokens, pt.sess.LastContextWindowTokens, pt.sess.LastCacheTouchAt = "", 0, 0, ""
			}
			if preClearContextTokens > 0 {
				clearedSessionContext = true
			}
			pt.effectiveRuntimeSessionID, pt.isModelSwitchHandoff = "", !hasUnseenDelta
		}
		if pt.hasBinding && pt.effectiveRuntimeSessionID != "" {
			msgs, qErr := getUnseenAfterSeq(pt.sess.ID, pt.binding.LastSyncedSeq)
			if qErr == nil && len(msgs) > 0 {
				if exceedsResumeContextSafetyForModel(pt.sc, bot.Model, pt.prevContextTokensForSwitch, pt.prevContextWindowForSwitch) {
					pt.effectiveRuntimeSessionID = ""
				} else {
					pt.handoffKind, deltaMsgs = handoffDelta, msgs
					var since time.Time
					if t, ok := parseTimestamp(pt.binding.UpdatedAt); ok {
						since = t
					} else if t, ok := parseTimestamp(pt.binding.LastCacheTouchAt); ok {
						since = t
					}
					cfT0 := h.now()
					workspaceNote = h.botChangedFilesNote(ctx, bot, since, true)
					pt.buildMetrics.changedFilesDur += h.now().Sub(cfT0)
				}
			}
		}
		if pt.handoffKind == handoffNone && pt.effectiveRuntimeSessionID == "" && pt.sess.TurnCount > 0 {
			needsSeed := pt.isModelSwitchHandoff || !pt.hasBinding || pt.binding.LastSyncedSeq == 0
			if !needsSeed {
				if unseen, qErr := getUnseenAfterSeq(pt.sess.ID, pt.binding.LastSyncedSeq); qErr == nil && len(unseen) > 0 {
					needsSeed = true
				}
			}
			if needsSeed {
				pt.handoffKind = handoffSeed
				if recentLimit := pt.sc.EffectiveRecentMessages(); recentLimit > 0 {
					dbT0 := h.now()
					seedMsgs, _ = h.store.RecentSessionContextMessagesBefore(pt.sess.ID, recentLimit, retryState.userMsgID)
					if firstMsg, ok, fErr := h.store.FirstSessionUserMessage(pt.sess.ID, retryState.userMsgID); fErr == nil && ok {
						anchorFirst = &firstMsg
					}
					totalBefore, _ = h.store.CountSessionContextMessagesBefore(pt.sess.ID, retryState.userMsgID)
					sessionDbDur += h.now().Sub(dbT0)
				}
				cfT0 := h.now()
				workspaceNote = h.botChangedFilesNote(ctx, bot, time.Time{}, false)
				pt.buildMetrics.changedFilesDur += h.now().Sub(cfT0)
			}
		}
	}
	if rec.attachRunID != "" && attempt == 0 && pt.handoffKind == handoffNone {
		if restoredHK := parseHandoffKind(rec.restoredMeta.HandoffKind); restoredHK != handoffNone {
			pt.handoffKind = restoredHK
		}
	}
	pt.isFreshSession = pt.sess.TurnCount == 0 && pt.effectiveRuntimeSessionID == ""
	if (pt.isFreshSession || pt.handoffKind == handoffSeed) && !pt.isSlashCmd {
		if hasPrebuiltMemSnapshot {
			pt.memSnapshot = prebuiltMemSnapshot
		} else {
			msT0 := h.now()
			pt.memSnapshot = h.buildMemorySnapshot(ctx, bot, 0)
			memSnapDur += h.now().Sub(msT0)
		}
		if strings.TrimSpace(pt.memSnapshot) != "" {
			pt.buildMetrics.memorySnapshot = true
		}
	}
	hasCurrentProjCtx := false
	isHarnessSwitch := pt.sess.Harness != "" && !strings.EqualFold(strings.TrimSpace(pt.sess.Harness), strings.TrimSpace(bot.Harness))
	if attempt == 0 && !pt.isSlashCmd && h.store != nil && pt.sess.TurnCount >= 1 && pt.rotatedPrevSessionID == "" && (isHarnessSwitch || pt.crossHostSuperseded || pt.modelSwitch.ForceFreshRuntime || pt.isModelSwitchHandoff) {
		if isHarnessSwitch || preClearContextTokens >= coldResetRotationRecordMinTokens {
			coldResetReason := "model_switched"
			if isHarnessSwitch {
				coldResetReason = "harness_switched"
			} else if pt.crossHostSuperseded {
				coldResetReason = "cross_host_superseded"
			}
			coldResetTarget := pt.modelSwitch.NextTarget
			if coldResetTarget.Harness == "" || isHarnessSwitch {
				coldResetTarget = cachewindow.NormalizeTarget(bot.Harness, pt.sess.Provider, pt.sess.Model, bot.Model)
			}
			coldSC := pt.sc
			seedBlock, seedCount := selectAndFormatHandoffWindow(handoffWindowOpts{
				Header:          "[Recent conversation window]",
				SessionID:       pt.sess.ID,
				AnchorFirst:     anchorFirst,
				Messages:        seedMsgs,
				TotalBefore:     totalBefore,
				MaxChars:        coldSC.EffectiveSeedMaxChars(),
				AnnotateMessage: h.handoffMessageAnnotation,
			})
			trimmedMem := strings.TrimSpace(pt.memSnapshot)
			seedChars := utf8.RuneCountInString(seedBlock)
			memChars := utf8.RuneCountInString(trimmedMem)
			estBase := h.store.EmpiricalColdStartBaseTokens(bot.ID, coldResetTarget.Harness)
			if estBase < 3000 {
				estBase = harnessColdStartTokens(coldResetTarget.Harness)
				pcT0 := h.now()
				pt.currentProjCtx = strings.TrimSpace(h.BuildBotProjectsContext(bot.ID))
				projCtxDur += h.now().Sub(pcT0)
				hasCurrentProjCtx = true
				if pt.currentProjCtx != "" {
					estBase += estimateTextTokens(pt.currentProjCtx)
				}
			}
			estSeed := estBase + estimateColdResetSeedTokens(seedBlock, trimmedMem, prompt)
			prevTokForDiv := preClearContextTokens
			if prevTokForDiv <= 0 {
				prevTokForDiv = pt.prevContextTokens
			}
			coldResetRotRec := state.ContextRotationRecord{
				ID:                  state.NewContextRotationID(),
				BotID:               bot.ID,
				OldSessionID:        pt.sess.ID,
				NewSessionID:        pt.sess.ID,
				Harness:             coldResetTarget.Harness,
				Provider:            coldResetTarget.Provider,
				Model:               coldResetTarget.Model,
				Reason:              coldResetReason,
				PrevContextTokens:   prevTokForDiv,
				SeedMessages:        seedCount,
				SeedChars:           seedChars,
				MemorySnapshotChars: memChars,
				EstSeedTokens:       estSeed,
				CreatedAt:           pt.turnStart.UTC().Format(time.RFC3339Nano),
			}
			if recordedRot, ok := h.rotationLedger().RecordOrReusePreTurnColdResetRotation(coldResetRotRec, pt.sess.ID, pt.sess.TurnCount, retryState.userMsgID, pt.turnStart); ok {
				pt.preTurnRotationID = recordedRot.ID
			}
			if pt.handoffKind == handoffSeed || clearedSessionContext {
				lane.setInFlightSeedContext(pt.sess.ID, estSeed)
				clearedSessionContext = false
			}
			h.emitStatus(lane)
		}
	}
	if clearedSessionContext {
		lane.clearInFlightSeedContext()
		h.emitStatus(lane)
	}
	if !hasCurrentProjCtx {
		pcT0 := h.now()
		pt.currentProjCtx = strings.TrimSpace(h.BuildBotProjectsContext(bot.ID))
		projCtxDur += h.now().Sub(pcT0)
	}
	promptForModel := prompt
	if strings.TrimSpace(rec.overridePrompt) != "" {
		promptForModel = rec.overridePrompt
	}
	if strings.TrimSpace(promptForModel) == "" && len(attachments) > 0 {
		promptForModel = harness.DefaultAttachmentOnlyPrompt
	}
	if !pt.isSlashCmd && opts.ReplyTo != nil {
		promptForModel = h.formatPromptWithReplyTo(bot.ID, promptForModel, opts.ReplyTo)
	}
	if !pt.isSlashCmd && opts.ForwardedFrom != nil {
		promptForModel = formatPromptWithForwardedFrom(promptForModel, opts.ForwardedFrom)
	}
	if !pt.isSlashCmd {
		if len(pt.pendingReceipts) > 0 {
			pt.buildMetrics.receipts = true
		}
		if len(pt.pendingTasks) > 0 {
			pt.buildMetrics.tasks = true
		}
	}
	if !pt.isSlashCmd && pt.sess.ID != "" {
		pt.turnStartAgentsDigest = workspaceInstructionsDigest(bot.Workspace)
		lane.projCtxMu.Lock()
		prevAgentsSess, prevAgentsHarness, prevAgentsDigest := lane.lastAgentsSessID, lane.lastAgentsHarness, lane.lastAgentsDigest
		lane.projCtxMu.Unlock()
		if prevAgentsDigest == "" && h.store != nil {
			if persisted, pErr := h.store.GetHarnessBindingAgentsDigest("session", pt.sess.ID, bot.Harness); pErr == nil && persisted != "" {
				prevAgentsSess, prevAgentsHarness, prevAgentsDigest = pt.sess.ID, bot.Harness, persisted
			}
		}
		if pt.turnNum > 1 && pt.prevTurnCount >= 1 && prevAgentsSess == pt.sess.ID && prevAgentsHarness == bot.Harness && prevAgentsDigest != "" && prevAgentsDigest != pt.turnStartAgentsDigest {
			pt.agentsInstructionsChanged = true
		}
	}
	var (
		termBlock           string
		projDeltaBlock      string
		focusedProjectBlock string
	)
	if !pt.isSlashCmd && !strings.HasPrefix(strings.TrimSpace(opts.Source), "terminal:") {
		termBlock, pt.terminalCursors = h.peekTerminalContext(bot.ID, "")
		if termBlock != "" {
			pt.buildMetrics.terminal = true
		}
	}
	if !pt.isFreshSession && pt.handoffKind != handoffSeed && !pt.isSlashCmd && pt.effectiveRuntimeSessionID != "" {
		projDeltaNeeded := false
		if h.store != nil && pt.hasBinding && strings.TrimSpace(pt.binding.InjectedProjectsDigest) != "" {
			projDeltaNeeded = strings.TrimSpace(pt.binding.InjectedProjectsDigest) != projectsContextDigest(pt.currentProjCtx)
		} else {
			projDeltaNeeded = lane.projectsContextDeltaNeeded(pt.sess.ID, bot.Harness, pt.effectiveRuntimeSessionID, pt.currentProjCtx)
		}
		if projDeltaNeeded {
			pt.buildMetrics.projectsDelta = true
			if pt.currentProjCtx != "" {
				projDeltaBlock = "[Projects context updated — reference only]\n" + pt.currentProjCtx
			} else {
				projDeltaBlock = "[Projects context updated — reference only]\nNo projects are currently accessible to this bot."
			}
		}
	}
	if !pt.isSlashCmd {
		curTarget, _, _, _ := effectiveBotProjectTargetForSession(bot, lane, pt.sess.ID)
		lane.projCtxMu.Lock()
		prevSessID, prevHarness, prevTarget, prevDigest := lane.lastProjSessID, lane.lastProjHarness, lane.lastProjTarget, lane.lastProjDigest
		lane.projCtxMu.Unlock()
		if h.store != nil && pt.hasBinding && pt.effectiveRuntimeSessionID != "" && (strings.TrimSpace(pt.binding.InjectedProjectTarget) != "" || strings.TrimSpace(pt.binding.InjectedProjectDigest) != "") {
			prevSessID, prevHarness, prevTarget, prevDigest = pt.sess.ID, bot.Harness, strings.TrimSpace(pt.binding.InjectedProjectTarget), strings.TrimSpace(pt.binding.InjectedProjectDigest)
		}
		if curTarget != "" {
			projID, nodeID := config.ParseProjectTarget(curTarget)
			pctxCtx, pctxCancel := context.WithTimeout(ctx, 5*time.Second)
			pcT1 := h.now()
			pctx, pErr := h.GetProjectContext(pctxCtx, ProjectContextRequest{ProjectID: projID, NodeID: nodeID})
			projCtxDur += h.now().Sub(pcT1)
			pctxCancel()
			if sameSessionAndTarget := !pt.isFreshSession && pt.handoffKind != handoffSeed && prevSessID == pt.sess.ID && prevHarness == bot.Harness && prevTarget == curTarget; pErr == nil && pctx != nil && !pctx.IsEmpty() {
				if !sameSessionAndTarget || (pctx.Digest != "" && prevDigest != pctx.Digest) {
					if block := strings.TrimSpace(pctx.FormatForCoordinator()); block != "" {
						focusedProjectBlock = block
						pt.buildMetrics.focusedProject = true
					}
					pt.projCtxTracked, pt.projCtxTarget, pt.projCtxDigest = true, curTarget, pctx.Digest
				}
			} else if pErr != nil && !sameSessionAndTarget {
				focusedProjectBlock = fmt.Sprintf("[Focused Project: %s — context currently unavailable: %v]", curTarget, pErr)
				pt.projCtxTracked, pt.projCtxTarget, pt.projCtxDigest = true, curTarget, ""
				pt.buildMetrics.focusedProject = true
			}
		} else if prevTarget != "" && prevSessID == pt.sess.ID && prevHarness == bot.Harness && !pt.isFreshSession {
			focusedProjectBlock = fmt.Sprintf("[Focused Project cleared — no longer bound to %s]", prevTarget)
			pt.projCtxCleared = true
			pt.buildMetrics.focusedProjectCleared = true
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
	if !pt.isSlashCmd {
		if takeoverBlock := h.formatActiveTakeoversContextBlock(bot.ID); takeoverBlock != "" {
			volatileParts = append(volatileParts, takeoverBlock)
		}
		if stallBlock := h.formatStallAlertsContextBlock(bot.ID, pt.sess.ID); stallBlock != "" {
			volatileParts = append(volatileParts, stallBlock)
		}
	}
	if pt.agentsInstructionsChanged {
		volatileParts = append(volatileParts, "[Workspace rules updated: re-read changed AGENTS.md/CLAUDE.md before editing]")
	}
	if !pt.isSlashCmd && (pt.handoffKind == handoffSeed || (!pt.isFreshSession && pt.pendingColdReason == state.ColdReasonAutoCompacted)) {
		if carryover := h.buildUnclosedDeliverablesCarryover(ctx, bot); carryover != "" {
			volatileParts = append(volatileParts, carryover)
		}
	}
	switch pt.handoffKind {
	case handoffDelta:
		pt.effectivePrompt = h.buildDeltaHandoffPrompt(bot, pt.sess.ID, promptForModel, deltaMsgs, pt.sc.EffectiveSeedMaxChars(), workspaceNote, pt.pendingReceipts, pt.pendingTasks, volatileParts...)
	case handoffSeed:
		pt.effectivePrompt = h.buildCrossHarnessSeedPromptWithProjCtx(bot, pt.sess.ID, promptForModel, anchorFirst, seedMsgs, totalBefore, pt.sc.EffectiveSeedMaxChars(), workspaceNote, rtEnv.platPath, pt.pendingReceipts, pt.pendingTasks, pt.memSnapshot, pt.isModelSwitchHandoff, pt.currentProjCtx, true, volatileParts...)
	default:
		pt.effectivePrompt = h.buildTurnPromptForSessionWithMetricsAndProjCtx(ctx, bot, promptForModel, pt.isFreshSession, retryState.userMsgID, rtEnv.platPath, pt.pendingReceipts, pt.pendingTasks, pt.memSnapshot, pt.currentProjCtx, true, &pt.buildMetrics, volatileParts...)
	}
	if !pt.isSlashCmd && !pt.isFreshSession && h.store != nil && pt.sess.ID != "" && pt.sc.EffectiveCompactionMode() != config.CompactionModeNative {
		gate := h.evaluateCompactionGateWithLane(lane, bot.Harness, pt.sess, pt.sc)
		badgeBudget := gate.EffectiveBudgetTokens
		if badgeBudget <= 0 {
			badgeBudget = gate.ContextWindowTokens
		}
		if badge := formatContextBudgetBadge(gate.ContextTokens, badgeBudget); badge != "" {
			pt.effectivePrompt = pt.effectivePrompt + "\n\n" + badge
		}
	}

	attT0 := h.now()
	pt.turnAttachments, pt.readOnlyPaths = h.MaterializeAttachmentsForBot(bot.ID, attachments)
	if len(pt.readOnlyPaths) == 0 && !pt.isSlashCmd && harness.SupportsSteer(rtEnv.runner) {
		if scopeDir := h.ensureRunAttachmentsScopeDir("bot-" + bot.ID); scopeDir != "" {
			pt.readOnlyPaths = []string{scopeDir}
		}
	}
	attachDur += h.now().Sub(attT0)

	if pt.turnNum == 1 && !pt.isSlashCmd {
		mediaCount := max(len(attachments), len(pt.turnAttachments))
		promptRunes := utf8.RuneCountInString(pt.prompt)
		pt.turn1PromptNoisy = mediaCount > 0 || promptRunes > state.ColdStartNoisyPromptMaxRunes
		varEst := state.EstimateMixedTextTokens(pt.prompt) + state.EstimateMixedTextTokens(strings.TrimSpace(pt.memSnapshot))
		if pt.turn1RotSeedChars > 0 {
			varEst += pt.turn1RotSeedChars / 3
		}
		if pt.turn1PromptNoisy {
			varEst += mediaCount * state.ColdStartMediaTokenEstimate
		}
		pt.turn1PromptVarEstTokens = varEst
	}

	pt.attachMode = rec.attachRunID != ""
	pt.trackInFlight = !pt.isSlashCmd && h.store != nil
	if pt.attachMode {
		pt.runID = rec.attachRunID
	} else if rec.inFlightRunID != "" {
		pt.runID = rec.inFlightRunID
	} else {
		pt.runID = makeBotTurnRunID(bot.ID, retryState.userMsgID)
	}
	if pt.trackInFlight {
		inFlightTokHash := HashScopedTokenHex(rtEnv.scopedTok)
		if pt.attachMode && strings.TrimSpace(rec.restoredScopedTokenHash) != "" {
			inFlightTokHash = strings.TrimSpace(rec.restoredScopedTokenHash)
		}
		turnStartAt := pt.turnStart.UTC().Format(time.RFC3339Nano)
		if pt.attachMode && attempt == 0 && rec.restoredTurnStart.IsZero() {
			turnStartAt = ""
		}
		steeredRepliesSnap, steeredNotifySnap := lane.snapshotCrossBotSteerState()
		inFlightMeta := botInFlightMeta{
			ScopedTokenHash:      inFlightTokHash,
			RotatedPrevSessionID: pt.rotatedPrevSessionID,
			RotatedPrevTurns:     pt.rotatedPrevTurns,
			CrossHostSuperseded:  pt.crossHostSuperseded,
			PendingColdReason:    pt.pendingColdReason,
			HandoffKind:          handoffKindMetaValue(pt.handoffKind),
			TurnStartAt:          turnStartAt,
			NotifyUser:           opts.NotifyUser,
			AsyncReply:           opts.asyncReply,
			ReplyDelivery:        opts.replyDelivery,
			SteeredReplies:       steeredRepliesSnap,
			SteeredNotifyUser:    steeredNotifySnap,
		}
		lane.setActiveInFlightMeta(pt.runID, inFlightMeta)
		dbT0 := h.now()
		_ = h.store.UpsertInFlightRun(serializeBotInFlightRun(pt.runID, bot, pt.sess.ID, pt.effectiveRuntimeSessionID, pt.turnNum, retryState.userMsgID, prompt, attachments, opts, h.RunnerClient() != nil, rec.recoveryCount, inFlightMeta))
		sessionDbDur += h.now().Sub(dbT0)
		pt.progressTracker = newInFlightProgressTracker(h.store, pt.runID)
	}
	pt.harnessStart = h.now()
	pt.contextBuildMs = max(int64(0), pt.harnessStart.Sub(pt.execStart).Milliseconds())
	if pt.contextBuildMs >= 150 {
		h.LogDiag("warn", "perf", fmt.Sprintf("context_build_perf (%dms)", pt.contextBuildMs), map[string]string{
			"runId":          pt.runID,
			"botId":          bot.ID,
			"harness":        bot.Harness,
			"contextBuildMs": strconv.FormatInt(pt.contextBuildMs, 10),
			"sessionDbMs":    strconv.FormatInt(max(int64(0), sessionDbDur.Milliseconds()), 10),
			"memSnapMs":      strconv.FormatInt(max(int64(0), memSnapDur.Milliseconds()), 10),
			"changedFilesMs": strconv.FormatInt(max(int64(0), pt.buildMetrics.changedFilesDur.Milliseconds()), 10),
			"projCtxMs":      strconv.FormatInt(max(int64(0), projCtxDur.Milliseconds()), 10),
			"attachMs":       strconv.FormatInt(max(int64(0), attachDur.Milliseconds()), 10),
		})
	}
	return pt, nil
}

// Stage 2: invokeHarness executes the turn through runnerd or the local harness with
// live streaming, steer channel, pauseable timeout, and tool accounting.
func (h *Hub) invokeHarness(ctx context.Context, lane *botLane, bot config.BotConfig, rtEnv *turnRuntimeEnv, pt *preparedTurn, userMsgID string, opts SendOptions) *turnInvocation {
	var toolMu sync.Mutex
	var toolOrder []string
	toolCounts := make(map[string]int)
	var totalToolCalls int
	lane.liveMu.Lock()
	lane.mcpToolTelemetry = nil
	lane.liveMu.Unlock()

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

	lane.resetTurnDeliveryState()
	lane.turnMu.Lock()
	lane.activeSessionID, lane.activeTurn, lane.turnLastMsgID, lane.turnSentTexts = pt.sess.ID, pt.turnNum, "", nil
	lane.turnMu.Unlock()
	if liveStart := h.now(); isUserDirectSource(opts) {
		h.startLiveTurn(lane, pt.sess.ID, pt.turnNum, liveStart)
		h.SetLiveTurnAfterMessageID(lane, userMsgID)
		h.emitStatus(lane)
	}
	steerAllowed := !isSlashPrompt(pt.prompt) && harness.SupportsSteer(rtEnv.runner)
	lane.clearPendingReads()
	if userMsgID != "" && opts.FromBotID == "" && !isInternalSystemWakeupSource(opts) {
		lane.addPendingInitialRead(userMsgID)
	}
	steerCh := lane.steer.begin(steerAllowed, pt.sess.ID, pt.turnNum)

	runBot := bot
	runBot.TimeoutSec = effectiveBotTurnTimeoutSec(runBot.TimeoutSec)

	var firstTokenOnce sync.Once
	var ttftMs atomic.Int64
	ttftMs.Store(-1)
	markFirstToken := func() {
		firstTokenOnce.Do(func() {
			ms := max(int64(0), h.now().Sub(pt.harnessStart).Milliseconds())
			ttftMs.Store(ms)
		})
	}

	sysPromptAppend := h.buildMainTurnSystemPromptAppend(bot, rtEnv.platPath, pt.isSlashCmd, false, false)
	pt.sysPromptAppend = sysPromptAppend
	runOpts := harness.RunOptions{
		Bot:                      runBot,
		Prompt:                   pt.effectivePrompt,
		Attachments:              pt.turnAttachments,
		SessionID:                pt.effectiveRuntimeSessionID,
		WorkspaceSandbox:         bot.WorkspaceSandbox,
		InheritHostConfig:        !h.StrictHarnessIsolation(),
		ReadOnlyPaths:            pt.readOnlyPaths,
		PermissionMode:           bot.EffectivePermissionMode(),
		PlatformInstructionsPath: rtEnv.platPath,
		SystemPromptAppend:       sysPromptAppend,
		MCPCommand:               rtEnv.mcpCmd,
		MCPEnv:                   rtEnv.mcpEnv,
		ExtraEnv:                 pt.extraEnv,
		RedactSecrets:            rtEnv.vaultSecrets,
		ContextWindowTokens:      pt.effCtxWindow,
		AutoCompactThresholdPct:  pt.runAutoCompactThresholdPct,
		SteerCh:                  steerCh,
		OnText: func(chunk string) {
			if chunk != "" {
				markFirstToken()
				h.markLaneInitialRead(lane)
				h.emitLiveRetry(lane, harness.RetryNotice{})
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
				h.emitLiveRetry(lane, harness.RetryNotice{})
				h.liveAppendThought(lane, chunk)
			}
		},
		OnPlan: func(plan harness.PlanProgress) {
			h.emitLivePlan(lane, plan.Done, plan.Total, plan.Current)
		},
		OnRetry: func(notice harness.RetryNotice) {
			h.emitLiveRetry(lane, notice)
		},
		OnUsage: func(usedTokens, windowTokens int) {
			if usedTokens <= 0 {
				return
			}
			h.emitLiveUsage(lane, pt.sess.ID, usedTokens, windowTokens)
		},
		OnSteerConsumed: func() {
			h.markLaneSteeredRead(lane)
		},
		OnQuestion:   onQuestion,
		OnPermission: onPermission,
		OnToolUse: func(toolName string) {
			toolName = normalizeHubToolName(toolName)
			if toolName == "" {
				return
			}
			markFirstToken()
			h.markLaneInitialRead(lane)
			h.emitLiveRetry(lane, harness.RetryNotice{})
			toolMu.Lock()
			if toolCounts[toolName] == 0 {
				toolOrder = append(toolOrder, toolName)
			}
			toolCounts[toolName]++
			totalToolCalls++
			toolMu.Unlock()
			h.emitLiveToolStep(lane, bot.ID, toolName)
			if !isUserOutboundToolName(toolName) {
				lane.recordWorkAfterOutbound()
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse(toolName)
			}
		},
	}
	if h.RunnerClient() != nil && (pt.attachMode || pt.trackInFlight) {
		lane.cancelMu.Lock()
		lane.activeRunnerRunID = pt.runID
		lane.cancelMu.Unlock()
	}

	res, usedRunnerd, err := h.executeViaRunnerOrLocal(turnCtx, pt.runID, state.InFlightOwnerBot, bot.ID, pt.attachMode, pt.trackInFlight, bot.Harness, rtEnv.runner, runOpts, 0, pt.progressTracker)
	lane.steer.end()
	lane.clearActiveInFlightMeta()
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
	lane.liveMu.Lock()
	mcpTel := lane.mcpToolTelemetry
	lane.mcpToolTelemetry = nil
	lane.liveMu.Unlock()
	toolMu.Lock()
	for _, label := range mcpTel {
		if toolCounts[label] == 0 {
			toolOrder = append(toolOrder, label)
		}
		toolCounts[label]++
	}
	tools := formatToolCounts(toolOrder, toolCounts)
	observedToolCalls := totalToolCalls
	toolMu.Unlock()

	return &turnInvocation{
		res:               res,
		usedRunnerd:       usedRunnerd,
		err:               err,
		liveSnap:          liveSnap,
		tools:             tools,
		observedToolCalls: observedToolCalls,
		ttftMs:            ttftMs.Load(),
	}
}

func (h *Hub) emitTurnPerf(bot config.BotConfig, pt *preparedTurn, inv *turnInvocation, status, modelName string, coldReason state.ColdReason, cacheHitRate *float64) {
	now := h.now()
	totalMs := max(int64(0), now.Sub(pt.turnStart).Milliseconds())
	harnessMs := max(int64(0), now.Sub(pt.harnessStart).Milliseconds())
	if pt.attachMode && inv.res != nil && inv.res.DurationMs > 0 && harnessMs < inv.res.DurationMs {
		harnessMs = inv.res.DurationMs
	}
	var pauseWaitMs int64
	if inv.res != nil && inv.res.Timing != nil && inv.res.Timing.PauseWaitMs > 0 {
		pauseWaitMs = inv.res.Timing.PauseWaitMs
	}
	activeTotalMs := max(int64(0), totalMs-pauseWaitMs)
	lvl := "info"
	if status != "ok" || inv.ttftMs >= 5000 || activeTotalMs >= 60000 {
		lvl = "warn"
	}
	steps := 0
	toolCallCount := inv.observedToolCalls
	if inv.res != nil {
		steps = inv.res.Usage.Steps
		if inv.res.Timing != nil && inv.res.Timing.ToolCalls > toolCallCount {
			toolCallCount = inv.res.Timing.ToolCalls
		}
	}
	fields := map[string]string{
		"runId":          pt.runID,
		"botId":          bot.ID,
		"sessionId":      pt.sess.ID,
		"turn":           strconv.Itoa(pt.turnNum),
		"harness":        bot.Harness,
		"status":         status,
		"usedRunnerd":    strconv.FormatBool(inv.usedRunnerd),
		"steps":          strconv.Itoa(steps),
		"toolCalls":      strconv.Itoa(toolCallCount),
		"contextBuildMs":   strconv.FormatInt(pt.contextBuildMs, 10),
		"queueWaitMs":      strconv.FormatInt(pt.queueWaitMs, 10),
		"placementOutcome": firstNonEmpty(strings.TrimSpace(pt.placementOutcome), "local"),
		"harnessMs":        strconv.FormatInt(harnessMs, 10),
		"totalMs":          strconv.FormatInt(totalMs, 10),
	}
	if modelName != "" {
		fields["model"] = modelName
	} else if bot.Model != "" {
		fields["model"] = bot.Model
	}
	if inv.ttftMs >= 0 {
		fields["ttftMs"] = strconv.FormatInt(inv.ttftMs, 10)
	}
	if cacheHitRate != nil {
		fields["cacheHitRate"] = strconv.FormatFloat(*cacheHitRate, 'f', 4, 64)
	}
	if coldReason != state.ColdReasonNone {
		fields["coldReason"] = string(coldReason)
	}
	if inv.res != nil && inv.res.Timing != nil {
		fields["poolReused"] = strconv.FormatBool(inv.res.Timing.PoolReused)
		fields["acquireSpawnMs"] = strconv.FormatInt(inv.res.Timing.AcquireSpawnMs, 10)
		fields["handshakeMs"] = strconv.FormatInt(inv.res.Timing.HandshakeMs, 10)
		fields["sessionOpenMs"] = strconv.FormatInt(inv.res.Timing.SessionOpenMs, 10)
		fields["toolMs"] = strconv.FormatInt(inv.res.Timing.ToolMs, 10)
		fields["pauseWaitMs"] = strconv.FormatInt(inv.res.Timing.PauseWaitMs, 10)
	}
	h.LogDiag(lvl, "perf", fmt.Sprintf("turn_perf %s (%dms)", status, totalMs), fields)
}

// resolveTurnErrorPartialMessage determines whether a cancelled/failed turn has
// partial text to persist and which role to use. When visible prose was already
// streamed to the user on a user-visible turn (and is neither NO_REPLY, a leaked
// control tag, nor a duplicate of an outbound message already sent), it is saved
// as a visible "assistant" message instead of a hidden "internal" record.
func classifyStreamInterruptedReason(err error) string {
	if err == nil {
		return "stream_interrupted"
	}
	if errors.Is(err, errTurnHubShutdown) {
		return "hub_restart"
	}
	if isRemoteOfflineTaskError(err.Error()) {
		return "host_offline"
	}
	return "stream_interrupted"
}

func resolveTurnErrorPartialMessage(opts SendOptions, lane *botLane, inv *turnInvocation) (text string, role string) {
	userVisibleTurn := opts.FromBotID == "" && (isUserDirectSource(opts) || (lane != nil && lane.turnSteeredByUser.Load()))
	var resText string
	if inv != nil && inv.res != nil {
		resText = strings.TrimSpace(inv.res.Text)
	}
	if userVisibleTurn && inv != nil && inv.liveSnap != nil && inv.liveSnap.hasStreamedProse {
		candidate := strings.TrimSpace(inv.liveSnap.activeProseFull)
		if candidate == "" {
			candidate = strings.TrimSpace(inv.liveSnap.lastSubstantiveProseFull)
		}
		if candidate == "" && resText != "" {
			finalText, _ := inv.liveSnap.finalizeTurnTexts(resText)
			candidate = strings.TrimSpace(finalText)
		}
		if candidate != "" && !isNoReplyMarker(candidate) && !IsLeakedControlTagFragment(candidate) {
			dupOfOutbound := false
			if lane != nil {
				lane.turnMu.Lock()
				for _, st := range lane.turnSentTexts {
					if st == candidate {
						dupOfOutbound = true
						break
					}
				}
				lane.turnMu.Unlock()
			}
			if !dupOfOutbound {
				return candidate, "assistant"
			}
		}
	}
	if resText != "" {
		return resText, "internal"
	}
	return "", ""
}

// Stage 3A: handleTurnError classifies runnerd detach/not-found, shutdown recovery,
// mid-flight reset, user/context cancellation, fatal session retries, transient retries,
// and terminal failure commits. Returns retry=true to continue the attempt loop.
func (h *Hub) handleTurnError(ctx context.Context, lane *botLane, bot config.BotConfig, pt *preparedTurn, inv *turnInvocation, opts SendOptions, retryState *turnRetryState) (bool, error) {
	err := inv.err
	res := inv.res
	tools := inv.tools

	if errors.Is(err, runnerd.ErrRunDetached) {
		if pt.attachMode && !h.isDetaching() {
			log.Printf("[pebble] attachMode received unexpected detach while hub is active; clearing inflight run bot=%s run=%s", bot.ID, pt.runID)
			h.clearInFlightRun(pt.runID, inv.usedRunnerd)
			retryState.rec.attachRunID, retryState.rec.inFlightRunID = "", ""
			h.releaseBotLaneForInFlight(bot.ID, pt.runID)
			return false, err
		}
		pt.progressTracker.flush(pt.effectiveRuntimeSessionID)
		return false, runnerd.ErrRunDetached
	}
	if pt.attachMode && errors.Is(err, runnerd.ErrRunNotFound) {
		retryState.rec.attachRunID = ""
		if h.shouldAutoRecoverShutdown(false, pt.isSlashCmd, retryState.rec.recoveryCount) {
			if h.store != nil {
				if cnt, incErr := h.store.IncrementInFlightRunRecovery(pt.runID); incErr == nil {
					retryState.rec.recoveryCount = cnt
				} else {
					retryState.rec.recoveryCount++
				}
			} else {
				retryState.rec.recoveryCount++
			}
			h.RecordModelHarnessFailure(bot.Harness, bot.Model, ModelFailureKindCrash, bot.ID, "")
			retryState.rec.overridePrompt = buildCrashRecoveryPromptWithCount(pt.prompt, tools, "", retryState.rec.recoveryCount)
			retryState.rec.inFlightRunID = pt.runID
			return true, nil
		}
	}
	if errors.Is(context.Cause(ctx), errTurnHubShutdown) && h.shouldAutoRecoverShutdown(false, pt.isSlashCmd, retryState.rec.recoveryCount) {
		if pt.attachMode && !h.isDetaching() && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded)) {
			log.Printf("[pebble] attachMode stream failed (%v) outside detach; clearing inflight run bot=%s run=%s", err, bot.ID, pt.runID)
			h.clearInFlightRun(pt.runID, inv.usedRunnerd)
			retryState.rec.attachRunID, retryState.rec.inFlightRunID = "", ""
			h.releaseBotLaneForInFlight(bot.ID, pt.runID)
			return false, err
		}
		rtID := pt.effectiveRuntimeSessionID
		if res != nil && strings.TrimSpace(res.SessionID) != "" {
			rtID = strings.TrimSpace(res.SessionID)
		}
		pt.progressTracker.flush(rtID)
		return false, err
	}
	clearCurrentInFlight := func() {
		if pt.trackInFlight || pt.attachMode || inv.usedRunnerd {
			h.clearInFlightRun(pt.runID, inv.usedRunnerd)
		}
		if pt.attachMode {
			retryState.rec.attachRunID, retryState.rec.inFlightRunID = "", ""
			h.releaseBotLaneForInFlight(bot.ID, pt.runID)
		}
	}
	restorePendingColdReason := func() {
		if h.store != nil && pt.sess.ID != "" && pt.pendingColdReason != state.ColdReasonNone && pt.gen == lane.sessionGen.Load() {
			_ = h.store.SetPendingColdReason(bot.ID, pt.sess.ID, pt.pendingColdReason)
		}
	}

	userStopped := errors.Is(context.Cause(ctx), errTurnUserStopped)
	if resetMidFlight := pt.gen != lane.sessionGen.Load(); resetMidFlight {
		if h.store != nil {
			commitIn := state.TurnOutcomeCommit{BotID: bot.ID, SessionID: pt.sess.ID}
			if pt.trackInFlight || pt.attachMode {
				commitIn.DeleteInFlightRunID = pt.runID
			}
			if res != nil && res.SessionID != "" {
				switchedMidFlight := false
				if curSess, ok := h.store.GetSessionByID(pt.sess.ID); ok && curSess.Status == "active" && curSess.Harness != "" && curSess.Harness != bot.Harness {
					switchedMidFlight = true
				}
				if !switchedMidFlight {
					commitIn.TurnUpdate = &state.TurnRecordUpdate{RuntimeSessionID: res.SessionID, Harness: bot.Harness, Model: bot.Model, PromptTitle: firstNonEmptyTrimmed(opts.displayText, pt.prompt)}
				}
				if pt.sess.ID != "" && bot.Harness != "" {
					b := pt.binding
					b.OwnerKind, b.OwnerID, b.Harness, b.RuntimeSessionID, b.LastModel, b.HostID, b.UpdatedAt = state.HarnessBindingOwnerSession, pt.sess.ID, bot.Harness, res.SessionID, bot.Model, pt.localHost, h.now().UTC().Format(state.FixedWidthUTCFormat)
					commitIn.Binding = &b
					commitIn.AdvanceBindingSeq = pt.effectiveRuntimeSessionID == ""
				}
			}
			if userStopped {
				commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "system", Text: "Stopped", Notice: state.NewLocalizedNotice(state.NoticeTurnStopped, nil), OriginHost: pt.localHost})
			} else if errors.Is(ctx.Err(), context.Canceled) {
				var cancelNotice *state.LocalizedNotice
				if errors.Is(context.Cause(ctx), errTurnHubShutdown) {
					cancelNotice = state.NewLocalizedNotice(state.NoticeExecutionInterruptedShutdown, nil)
				}
				commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", formatCancelReason(ctx, err)), Notice: cancelNotice, OriginHost: pt.localHost})
			}
			if commitRes, cErr := h.store.CommitTurnOutcome(commitIn); cErr == nil {
				if commitIn.TurnUpdate != nil || commitIn.Binding != nil {
					h.InvalidateBotStatusCache(bot.ID)
				}
				h.publishCommittedMessages(commitRes)
				if pt.attachMode {
					retryState.rec.attachRunID, retryState.rec.inFlightRunID = "", ""
					h.releaseBotLaneForInFlight(bot.ID, pt.runID)
				}
			} else {
				clearCurrentInFlight()
			}
			if inv.usedRunnerd {
				h.ackRunnerRun(pt.runID)
			}
		} else {
			if userStopped {
				h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "system", Text: "Stopped", Notice: state.NewLocalizedNotice(state.NoticeTurnStopped, nil)})
			} else if errors.Is(ctx.Err(), context.Canceled) {
				var cancelNotice *state.LocalizedNotice
				if errors.Is(context.Cause(ctx), errTurnHubShutdown) {
					cancelNotice = state.NewLocalizedNotice(state.NoticeExecutionInterruptedShutdown, nil)
				}
				h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", formatCancelReason(ctx, err)), Notice: cancelNotice})
			}
			clearCurrentInFlight()
		}
		return false, err
	}

	if errors.Is(ctx.Err(), context.Canceled) {
		if h.store != nil {
			commitIn := state.TurnOutcomeCommit{BotID: bot.ID, SessionID: pt.sess.ID}
			if pt.trackInFlight || pt.attachMode {
				commitIn.DeleteInFlightRunID = pt.runID
			}
			if res != nil && res.SessionID != "" && res.SessionID != pt.effectiveRuntimeSessionID {
				commitIn.TurnUpdate = &state.TurnRecordUpdate{RuntimeSessionID: res.SessionID, Harness: bot.Harness, Model: bot.Model, PromptTitle: firstNonEmptyTrimmed(opts.displayText, pt.prompt)}
				if pt.sess.ID != "" && bot.Harness != "" {
					b := pt.binding
					b.OwnerKind, b.OwnerID, b.Harness, b.RuntimeSessionID, b.LastModel, b.HostID, b.UpdatedAt = state.HarnessBindingOwnerSession, pt.sess.ID, bot.Harness, res.SessionID, bot.Model, pt.localHost, h.now().UTC().Format(state.FixedWidthUTCFormat)
					commitIn.Binding = &b
					commitIn.AdvanceBindingSeq = pt.effectiveRuntimeSessionID == ""
				}
			}
			if partialText, partialRole := resolveTurnErrorPartialMessage(opts, lane, inv); partialText != "" {
				partialMsg := state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: partialRole, From: "bot:" + bot.ID, Text: partialText}
				if partialRole == "assistant" {
					partialMsg.OriginHost = pt.localHost
					partialMsg.DurationMs = max(int64(0), h.now().Sub(pt.harnessStart).Milliseconds())
					partialMsg.Interrupted = true
					partialMsg.InterruptedReason = classifyStreamInterruptedReason(err)
				}
				commitIn.AppendMessages = append(commitIn.AppendMessages, partialMsg)
			}
			if userStopped {
				var iae *harness.InterruptedAfterError
				if errors.As(err, &iae) && strings.TrimSpace(iae.Cause) != "" {
					commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", iae.Cause), OriginHost: pt.localHost})
				}
				commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "system", Text: "Stopped", Notice: state.NewLocalizedNotice(state.NoticeTurnStopped, nil), OriginHost: pt.localHost})
			} else {
				var cancelNotice *state.LocalizedNotice
				if errors.Is(context.Cause(ctx), errTurnHubShutdown) {
					cancelNotice = state.NewLocalizedNotice(state.NoticeExecutionInterruptedShutdown, nil)
				}
				commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", formatCancelReason(ctx, err)), Notice: cancelNotice, OriginHost: pt.localHost})
			}
			if commitIn.Binding == nil && pt.pendingColdReason != state.ColdReasonNone {
				commitIn.SetPendingColdReason = pt.pendingColdReason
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
			if inv.usedRunnerd {
				h.ackRunnerRun(pt.runID)
			}
		} else {
			if partialText, partialRole := resolveTurnErrorPartialMessage(opts, lane, inv); partialText != "" {
				if partialRole == "assistant" {
					h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "assistant", From: "bot:" + bot.ID, Text: partialText, DurationMs: max(int64(0), h.now().Sub(pt.harnessStart).Milliseconds()), OriginHost: pt.localHost, Interrupted: true, InterruptedReason: classifyStreamInterruptedReason(err)})
				} else {
					h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, From: "bot:" + bot.ID, Text: partialText})
				}
			}
			if userStopped {
				var iae *harness.InterruptedAfterError
				if errors.As(err, &iae) && strings.TrimSpace(iae.Cause) != "" {
					h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", iae.Cause)})
				}
				h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "system", Text: "Stopped", Notice: state.NewLocalizedNotice(state.NoticeTurnStopped, nil)})
			} else {
				var cancelNotice *state.LocalizedNotice
				if errors.Is(context.Cause(ctx), errTurnHubShutdown) {
					cancelNotice = state.NewLocalizedNotice(state.NoticeExecutionInterruptedShutdown, nil)
				}
				h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", formatCancelReason(ctx, err)), Notice: cancelNotice})
			}
			clearCurrentInFlight()
		}
		if !userStopped {
			reason := formatCancelReason(ctx, err)
			h.LogDiag("warn", "turn", fmt.Sprintf("Turn execution cancelled: %s", reason), map[string]string{
				"botId":     bot.ID,
				"sessionId": pt.sess.ID,
				"harness":   bot.Harness,
				"err":       reason,
			})
		}
		h.emitTurnPerf(bot, pt, inv, "cancelled", "", state.ColdReasonNone, nil)
		return false, err
	}

	if !retryState.fatalSessionRetried && h.store != nil && (pt.handoffKind == handoffDelta || isMissingRuntimeSessionError(err)) && !pt.modelSwitch.ModelChanged && pt.effectiveRuntimeSessionID != "" && isFatalSessionError(err) {
		retryState.fatalSessionRetried = true
		retryState.retryColdReason = state.ColdReasonResumeFailedFallback
		if res != nil && strings.TrimSpace(res.Text) != "" {
			h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, From: "bot:" + bot.ID, Text: res.Text})
		}
		_ = h.store.ClearSessionHarnessRuntimeWithReason(pt.sess.ID, bot.Harness, state.ColdReasonResumeFailedFallback)
		h.InvalidateBotStatusCache(bot.ID)
		log.Printf("[pebble] runtime session %s for bot=%s harness=%s could not be resumed (%v); retrying in a fresh session with handoff context", pt.effectiveRuntimeSessionID, bot.ID, bot.Harness, err)
		clearCurrentInFlight()
		retryState.rec.attachRunID, retryState.rec.inFlightRunID = "", ""
		h.emitStatus(lane)
		return true, nil
	}

	if !retryState.fatalSessionRetried && h.store != nil && !pt.modelSwitch.ModelChanged && pt.effectiveRuntimeSessionID != "" && isFatalSessionError(err) {
		retryState.fatalSessionRetried = true
		retryState.retryColdReason = state.ColdReasonContextOverflowReset
		if res != nil && strings.TrimSpace(res.Text) != "" {
			h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, From: "bot:" + bot.ID, Text: res.Text})
		}
		errMsg := fmt.Sprintf("Execution failed: %v", err)
		if !isInternalSystemWakeupSource(opts) {
			summaryPrompt := pt.prompt
			if strings.TrimSpace(opts.displayText) != "" {
				summaryPrompt = opts.displayText
			}
			errMsg = fmt.Sprintf("Execution failed (%s): %v", state.CleanAutoTitle(summaryPrompt, 80), err)
		}
		h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "error", Text: errMsg})
		h.LogDiag("warn", "harness", fmt.Sprintf("Session error detected; archiving session and retrying: %v", err), map[string]string{
			"botId":     bot.ID,
			"sessionId": pt.sess.ID,
			"harness":   bot.Harness,
			"err":       err.Error(),
		})
		_, _, _ = h.store.ArchiveSessionByID(pt.sess.ID, "error", err.Error(), "")
		h.InvalidateBotStatusCache(bot.ID)
		h.triggerSessionFlushAsync(bot.ID, pt.sess.ID, "session_overflow")
		h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Role: "system", From: "system", Text: fmt.Sprintf("Session error detected; archived previous session (%s) and retrying in a new session.", pt.sess.ID), Notice: state.NewLocalizedNotice(state.NoticeSessionErrorArchived, map[string]string{"sessionId": pt.sess.ID})})
		clearCurrentInFlight()
		retryState.rec.attachRunID, retryState.rec.inFlightRunID = "", ""
		h.emitStatus(lane)
		return true, nil
	}

	toolCount := len(tools)
	if res != nil && len(res.Tools) > toolCount {
		toolCount = len(res.Tools)
	}
	if sentCount := lane.turnSentCount.Load(); retryState.transientRetries < maxTransientTurnRetries && !h.isClosed() && shouldRetryTransientTurn(ctx, err, toolCount, sentCount) {
		delay, classified := h.retryBackoffDuration(retryState.transientRetries), harness.ClassifyError(err, "")
		log.Printf("[pebble] transient error on bot=%s (attempt %d/%d, kind=%s): %v; retrying in %s", bot.ID, retryState.transientRetries+1, maxTransientTurnRetries+1, classified.Kind, err, delay)
		h.LogDiag("warn", "turn", fmt.Sprintf("transient_error_retry attempt=%d/%d kind=%s: %v", retryState.transientRetries+1, maxTransientTurnRetries+1, classified.Kind, err), map[string]string{
			"runId":     pt.runID,
			"botId":     bot.ID,
			"sessionId": pt.sess.ID,
			"harness":   bot.Harness,
			"attempt":   strconv.Itoa(retryState.transientRetries + 1),
			"kind":      string(classified.Kind),
			"delayMs":   strconv.FormatInt(delay.Milliseconds(), 10),
			"err":       err.Error(),
		})
		retryState.transientRetries++
		if kind := ClassifyModelFailureKind(err, false); kind != "" {
			h.RecordModelHarnessFailure(bot.Harness, bot.Model, kind, bot.ID, "")
		}
		h.emitStatus(lane)
		if sleepErr := sleepWithContext(ctx, delay); sleepErr != nil {
			if errors.Is(context.Cause(ctx), errTurnHubShutdown) && h.shouldAutoRecoverShutdown(false, pt.isSlashCmd, retryState.rec.recoveryCount) {
				if pt.attachMode && !h.isDetaching() {
					clearCurrentInFlight()
				}
				return false, sleepErr
			}
			if errors.Is(context.Cause(ctx), errTurnUserStopped) {
				h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %v", err)})
				h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "system", Text: "Stopped", Notice: state.NewLocalizedNotice(state.NoticeTurnStopped, nil)})
				restorePendingColdReason()
				clearCurrentInFlight()
				return false, sleepErr
			}
			var cancelNotice *state.LocalizedNotice
			if errors.Is(context.Cause(ctx), errTurnHubShutdown) {
				cancelNotice = state.NewLocalizedNotice(state.NoticeExecutionInterruptedShutdown, nil)
			}
			h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %s", formatCancelReason(ctx, sleepErr)), Notice: cancelNotice})
			restorePendingColdReason()
			clearCurrentInFlight()
			return false, sleepErr
		}
		if pt.gen != lane.sessionGen.Load() {
			h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "error", Text: fmt.Sprintf("Execution failed: %v", err)})
			clearCurrentInFlight()
			return false, err
		}
		restorePendingColdReason()
		clearCurrentInFlight()
		retryState.rec.attachRunID, retryState.rec.inFlightRunID = "", ""
		return true, nil
	}

	if kind := ClassifyModelFailureKind(err, false); kind != "" {
		h.RecordModelHarnessFailure(bot.Harness, bot.Model, kind, bot.ID, "")
	}
	h.recordBotConsecutiveError(bot.ID)
	errMsgText := fmt.Sprintf("Execution failed: %v", err)
	if modelCtx := h.FormatModelHarnessFailureContextWithCounts(bot.Harness, bot.Model, retryState.transientRetries, retryState.rec.recoveryCount, false, err, false); modelCtx != "" {
		errMsgText += "\n" + modelCtx
	}
	if h.store != nil {
		commitIn := state.TurnOutcomeCommit{BotID: bot.ID, SessionID: pt.sess.ID}
		if pt.trackInFlight || pt.attachMode {
			commitIn.DeleteInFlightRunID = pt.runID
		}
		if !pt.modelSwitch.ModelChanged && res != nil && res.SessionID != "" && res.SessionID != pt.effectiveRuntimeSessionID {
			commitIn.TurnUpdate = &state.TurnRecordUpdate{RuntimeSessionID: res.SessionID, Harness: bot.Harness, Model: bot.Model, PromptTitle: firstNonEmptyTrimmed(opts.displayText, pt.prompt)}
			if pt.sess.ID != "" && bot.Harness != "" {
				b := pt.binding
				b.OwnerKind, b.OwnerID, b.Harness, b.RuntimeSessionID, b.LastModel, b.HostID, b.UpdatedAt = state.HarnessBindingOwnerSession, pt.sess.ID, bot.Harness, res.SessionID, bot.Model, pt.localHost, h.now().UTC().Format(state.FixedWidthUTCFormat)
				commitIn.Binding = &b
				commitIn.AdvanceBindingSeq = pt.effectiveRuntimeSessionID == ""
			}
		}
		if commitIn.Binding == nil && pt.pendingColdReason != state.ColdReasonNone {
			commitIn.SetPendingColdReason = pt.pendingColdReason
		}
		if partialText, partialRole := resolveTurnErrorPartialMessage(opts, lane, inv); partialText != "" {
			partialMsg := state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: partialRole, From: "bot:" + bot.ID, Text: partialText}
			if partialRole == "assistant" {
				partialMsg.OriginHost = pt.localHost
				partialMsg.DurationMs = max(int64(0), h.now().Sub(pt.harnessStart).Milliseconds())
				partialMsg.Interrupted = true
				partialMsg.InterruptedReason = classifyStreamInterruptedReason(err)
			}
			commitIn.AppendMessages = append(commitIn.AppendMessages, partialMsg)
		}
		commitIn.AppendMessages = append(commitIn.AppendMessages, state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "error", Text: errMsgText, OriginHost: pt.localHost})
		if commitRes, cErr := h.store.CommitTurnOutcome(commitIn); cErr == nil {
			if commitIn.TurnUpdate != nil || commitIn.Binding != nil {
				h.InvalidateBotStatusCache(bot.ID)
			}
			h.publishCommittedMessages(commitRes)
			if pt.attachMode {
				retryState.rec.attachRunID, retryState.rec.inFlightRunID = "", ""
				h.releaseBotLaneForInFlight(bot.ID, pt.runID)
			}
		} else {
			if commitIn.Binding == nil {
				restorePendingColdReason()
			}
			clearCurrentInFlight()
		}
		if inv.usedRunnerd {
			h.ackRunnerRun(pt.runID)
		}
	} else {
		if partialText, partialRole := resolveTurnErrorPartialMessage(opts, lane, inv); partialText != "" {
			if partialRole == "assistant" {
				h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "assistant", From: "bot:" + bot.ID, Text: partialText, DurationMs: max(int64(0), h.now().Sub(pt.harnessStart).Milliseconds()), OriginHost: pt.localHost, Interrupted: true, InterruptedReason: classifyStreamInterruptedReason(err)})
			} else {
				h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, From: "bot:" + bot.ID, Text: partialText})
			}
		}
		h.appendMessage(state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Tools: tools, Role: "system", From: "error", Text: errMsgText})
		clearCurrentInFlight()
	}
	h.LogDiag("error", "turn", fmt.Sprintf("Turn execution failed: %v", err), map[string]string{
		"botId":     bot.ID,
		"sessionId": pt.sess.ID,
		"harness":   bot.Harness,
		"err":       err.Error(),
	})
	h.emitTurnPerf(bot, pt, inv, "error", "", state.ColdReasonNone, nil)
	return false, err
}

// Stage 3B: commitTurnOutcome computes usage/cache/cold-reason classification, builds the
// visible/internal reply messages, and commits session/binding/messages/in-flight/archive
// atomically via store.CommitTurnOutcome.
func (h *Hub) commitTurnOutcome(lane *botLane, bot config.BotConfig, pt *preparedTurn, inv *turnInvocation, opts SendOptions) (*committedTurn, error) {
	res := inv.res
	tools := inv.tools
	genChanged := pt.gen != lane.sessionGen.Load()
	isCompactTurn := harness.IsCompactCommand(pt.prompt)
	target := cachewindow.NormalizeTarget(bot.Harness, res.Provider, res.Model, bot.Model)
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
	touchAtRFC3339 := touchAtTime.Format(time.RFC3339)
	hasLLMUsage := actualContextTokens > 0 || res.Usage.InputTokens > 0 || res.Usage.CacheReadTokens > 0 || res.Usage.CacheWriteTokens > 0
	harnessSwitchedMidFlight, modelSwitchedMidFlight := false, false
	if genChanged {
		h.lanesMu.RLock()
		curLaneBot := lane.bot
		h.lanesMu.RUnlock()
		if curLaneBot.Harness != bot.Harness {
			harnessSwitchedMidFlight = true
		} else if !sameConfiguredModelIdentity(bot.Harness, bot.Model, curLaneBot.Model, bot.Env) {
			modelSwitchedMidFlight = true
		}
		if !harnessSwitchedMidFlight && h.store != nil && pt.sess.ID != "" {
			if curSess, ok := h.store.GetSessionByID(pt.sess.ID); ok && curSess.Status == "active" && curSess.Harness != "" && curSess.Harness != bot.Harness {
				harnessSwitchedMidFlight = true
			}
		}
	}
	prevRawTarget, hasPrevRawTarget := resolveLastExecutedRawTarget(bot.Harness, pt.sess.Harness, pt.sess.Provider, pt.sess.Model, pt.binding, pt.hasBinding)
	sameTarget := !pt.modelSwitch.ModelChanged && !pt.modelSwitch.ProviderChanged && pt.handoffKind == handoffNone && hasPrevRawTarget &&
		(prevRawTarget.Key() == target.Key() || (prevRawTarget.Harness == target.Harness && prevRawTarget.Provider == target.Provider && sameModelIdentity(bot.Harness, prevRawTarget, target, modelToSave, bot.Env)))
	targetChanged := !sameTarget || pt.modelSwitch.ModelChanged || pt.modelSwitch.ProviderChanged
	bindingCacheTouchAt, bindingCacheTTLSec, detectedCacheTTLSec := pt.binding.LastCacheTouchAt, pt.binding.LastCacheTTLSec, 0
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
	if h.store != nil && pt.sess.ID != "" {
		turnUpd = state.TurnRecordUpdate{PromptTitle: firstNonEmptyTrimmed(opts.displayText, pt.prompt), CostUSD: res.Usage.CostUSD, TouchAt: touchAtRFC3339, IncrementTurn: true}
		if !harnessSwitchedMidFlight {
			turnUpd.RuntimeSessionID, turnUpd.Harness, turnUpd.Provider, turnUpd.Model, turnUpd.InputTokens, turnUpd.CacheReadTokens, turnUpd.CacheWriteTokens, turnUpd.ContextTokens, turnUpd.ContextWindowTokens, turnUpd.ContextUnknown, turnUpd.CacheTTLSec = res.SessionID, bot.Harness, target.Provider, modelToSave, res.Usage.InputTokens, res.Usage.CacheReadTokens, res.Usage.CacheWriteTokens, actualContextTokens, res.Usage.ContextWindowTokens, contextUnknown, detectedCacheTTLSec
			if targetChanged && detectedCacheTTLSec <= 0 {
				turnUpd.ClearCacheTTLSec = true
			}
			if pt.modelSwitch.ModelChanged && res.Usage.ContextWindowTokens <= 0 {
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

	telemetryPresent := firstCacheRead > 0 || firstCacheWrite > 0 || (firstTotal > 0 && harnessSupportsCacheTelemetry(bot.Harness))
	var cacheHitRate *float64
	coldFreshRuntime := pt.effectiveRuntimeSessionID == "" || pt.handoffKind == handoffSeed || pt.modelSwitch.ForceFreshRuntime || pt.fatalSessionRetried
	if !isCompactTurn && firstExact && telemetryPresent && firstTotal > 0 && (firstTotal >= cachewindow.MinClassifyContextTokens || pt.turnNum > 1 || firstCacheRead > 0) {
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
	if pt.prevCacheTouchAt != "" {
		if lastTouch, ok := parseTimestamp(pt.prevCacheTouchAt); ok {
			if sec := int(pt.turnStart.Sub(lastTouch).Seconds()); sec >= 0 {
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
		sessionTTL := pt.sess.LastCacheTTLSec
		if sessionTTL <= 0 && pt.hasBinding {
			sessionTTL = pt.binding.LastCacheTTLSec
		}
		resolvedTTL = cachewindow.ResolveTTL(cachewindow.ResolveTTLInput{
			Target:             target,
			Profile:            prof,
			SessionCacheTTLSec: sessionTTL,
			ManualTTLSec:       pt.sc.EffectiveManualTTLForHarness(bot.Harness),
			FallbackTTLSec:     pt.sc.EffectiveFallbackTTLSec(),
		})
		return resolvedTTL
	}
	var coldReason state.ColdReason
	switch {
	case pt.retryColdReason == state.ColdReasonResumeFailedFallback:
		coldReason = state.ColdReasonResumeFailedFallback
	case pt.retryColdReason == state.ColdReasonContextOverflowReset:
		coldReason = state.ColdReasonContextOverflowReset
	case pt.rotatedPrevSessionID != "":
		coldReason = state.ColdReasonAutoRotated
	case pt.missingRuntimeCleared:
		coldReason = state.ColdReasonMissingRuntimeSession
	case pt.crossHostSuperseded:
		coldReason = state.ColdReasonCrossHostSuperseded
	case pt.pendingColdReason != state.ColdReasonNone:
		coldReason = pt.pendingColdReason
	case pt.modelSwitch.ForceFreshRuntime || pt.isModelSwitchHandoff:
		coldReason = state.ColdReasonModelSwitched
	case pt.handoffKind == handoffSeed:
		if pt.hasOtherHarnessBinding || (pt.sess.Harness != "" && !strings.EqualFold(strings.TrimSpace(pt.sess.Harness), strings.TrimSpace(bot.Harness))) {
			coldReason = state.ColdReasonHarnessSwitched
		} else {
			coldReason = state.ColdReasonMissingRuntimeSession
		}
	case state.NormalizeColdReason(res.PoolColdReason) != state.ColdReasonNone && (cacheHitRate == nil || *cacheHitRate == 0.0):
		coldReason = state.NormalizeColdReason(res.PoolColdReason)
	case pt.turnNum > 1 && coldFreshRuntime && cacheHitRate != nil && *cacheHitRate == 0.0:
		coldReason = state.ColdReasonMissingRuntimeSession
	case !coldFreshRuntime && pt.agentsInstructionsChanged && cacheHitRate != nil && *cacheHitRate == 0.0:
		coldReason = state.ColdReasonInstructionsUpdated
	case !coldFreshRuntime && cacheHitRate != nil && *cacheHitRate == 0.0:
		ttl := resolveCurrentTTL()
		if turnIdleSec >= 0 && ttl.TTLSec > 0 && turnIdleSec < ttl.TTLSec && ttl.CacheMode != cachewindow.CacheModeExplicit {
			coldReason = state.ColdReasonImplicitCacheMiss
		} else {
			coldReason = state.ColdReasonProviderTTLExpired
		}
	case pt.isFreshSession:
		coldReason = state.ColdReasonNewSession
	}
	if pt.turnNum > 1 && !coldFreshRuntime && !isCompactTurn && turnIdleSec >= 0 && firstCacheRead == 0 && firstExact && telemetryPresent && firstTotal > 0 {
		if ttl := resolveCurrentTTL(); ttl.TTLSec > 0 && turnIdleSec < ttl.TTLSec {
			prevTurnCold := pt.hasBinding && state.NormalizeColdReason(string(pt.binding.LastColdReason)) != state.ColdReasonNone
			log.Printf("[pebble] acp_resume_diag bot=%s session=%s harness=%s model=%s reusedProc=%t prevTurnCold=%t poolColdReason=%s idleSec=%d ttlSec=%d firstStepContextTokens=%d turnCacheReadTokens=%d coldReason=%s",
				bot.ID, pt.sess.ID, bot.Harness, modelToSave, res.PoolReused, prevTurnCold, strings.TrimSpace(res.PoolColdReason), turnIdleSec, ttl.TTLSec, firstStepContextTokens, res.Usage.CacheReadTokens, coldReason)
		}
	}
	if coldReason != state.ColdReasonNone {
		fields := map[string]string{
			"bot":             bot.ID,
			"session":         pt.sess.ID,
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
			log.Printf("[pebble] cold turn bot=%s session=%s harness=%s reason=%s detail=%s", bot.ID, pt.sess.ID, bot.Harness, coldReason, detail)
		} else {
			log.Printf("[pebble] cold turn bot=%s session=%s harness=%s reason=%s", bot.ID, pt.sess.ID, bot.Harness, coldReason)
		}
		coldFields := map[string]string{
			"runId":      pt.runID,
			"botId":      bot.ID,
			"sessionId":  pt.sess.ID,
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
	if h.store != nil && (len(pt.pendingReceipts) > 0 || len(pt.pendingTasks) > 0) {
		receiptIDs = make([]string, 0, len(pt.pendingReceipts)+len(pt.pendingTasks))
		for _, pr := range pt.pendingReceipts {
			receiptIDs = append(receiptIDs, pr.ID)
		}
		for _, task := range pt.pendingTasks {
			receiptIDs = append(receiptIDs, task.ID)
		}
	}
	res.Tools = tools
	genDurMs := res.GenerationDurationMs()
	var (
		updateTurnMetaID        string
		updateTurnMeta          *state.MessageTurnMeta
		appendMsgs              []state.ChatMessage
		forceAssistantPushAlert bool
	)
	sentCount, steeredByUser := lane.turnSentCount.Load(), lane.turnSteeredByUser.Load()
	steeredTargets, steeredNotifyUser := lane.snapshotCrossBotSteerState()
	isCrossBot := opts.FromBotID != ""
	crossBotUserHandoff := isCrossBot || steeredNotifyUser
	directUserTurn := (!isCrossBot && isUserDirectSource(opts)) || steeredByUser
	userFacing := isUserFacingTurn(opts, steeredByUser, steeredNotifyUser)
	lane.turnMu.Lock()
	lastMsgID, sentTexts := lane.turnLastMsgID, append([]string(nil), lane.turnSentTexts...)
	lane.turnMu.Unlock()
	trimmedText := strings.TrimSpace(res.Text)
	quietMarker := isNoReplyMarker(trimmedText)
	agentReplyTools, agentReplyDurMs := tools, res.DurationMs
	if inv.liveSnap != nil && inv.liveSnap.hadSteerCheckpoint {
		agentReplyTools = append([]string(nil), inv.liveSnap.Tools...)
		agentReplyDurMs = max(int64(0), h.now().UnixMilli()-inv.liveSnap.StartedAt)
	}
	botOutWritten := make(map[string]bool)
	if isCrossBot {
		if trimmedText != "" && !quietMarker {
			appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Role: "bot_out", From: "bot:" + bot.ID, To: "bot:" + opts.FromBotID, Text: res.Text, Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: genDurMs, CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, FirstStepContextTokens: firstStepContextTokens, CacheHitRate: cacheHitRate, ColdReason: coldReason, OriginHost: pt.localHost})
			botOutWritten[strings.TrimSpace(opts.FromBotID)] = true
		} else if quietMarker && trimmedText != "" {
			appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Role: "internal", From: "bot:" + bot.ID, Text: res.Text, Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: genDurMs, CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, FirstStepContextTokens: firstStepContextTokens, CacheHitRate: cacheHitRate, ColdReason: coldReason})
		}
	}
	if !quietMarker {
		asyncReplyTargets := mergeCrossBotReplyTargets(opts, pt.runID, steeredTargets)
		botOutText := res.Text
		if trimmedText == "" {
			botOutText = "(no output)"
		}
		for _, target := range asyncReplyTargets {
			if target.FromBotID == "" || target.FromBotID == bot.ID || botOutWritten[target.FromBotID] {
				continue
			}
			appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Role: "bot_out", From: "bot:" + bot.ID, To: "bot:" + target.FromBotID, Text: botOutText, Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: genDurMs, CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, FirstStepContextTokens: firstStepContextTokens, CacheHitRate: cacheHitRate, ColdReason: coldReason, OriginHost: pt.localHost})
			botOutWritten[target.FromBotID] = true
		}
	}
	if userFacing {
		dec := decideUserFacingDelivery(userFacingDeliveryInput{
			RawText:               res.Text,
			LiveSnap:              inv.liveSnap,
			DirectUserTurn:        directUserTurn,
			IsCrossBot:            isCrossBot || len(botOutWritten) > 0,
			IsSlashCmd:            pt.isSlashCmd,
			HasSentMessage:        sentCount > 0,
			HasUserOutbound:       lane.turnUserOutbound.Load(),
			HasWorkAfterOutbound:  lane.turnWorkAfterOutbound.Load(),
			SentTexts:             sentTexts,
			AgentReplyTools:       agentReplyTools,
			DelegatedToAsyncChild: !directUserTurn && crossBotUserHandoff && (lane.turnCrossBotUserHandled.Load() || hasCrossBotDelegationTool(tools)),
			SilentStallAllow:      !directUserTurn && h.isSilentTaskStallAllow(opts, tools),
		})
		if dec.SuppressedLeakedTag {
			h.LogDiag("warn", "turn", "Suppressed leaked internal control tag fragment from user-facing delivery", map[string]string{
				"botId":     bot.ID,
				"sessionId": pt.sess.ID,
				"source":    strings.TrimSpace(opts.Source),
			})
		}
		if !isCrossBot && dec.BackfillTurnMetaOnLast && sentCount > 0 {
			updateTurnMetaID = lastMsgID
			updateTurnMeta = &state.MessageTurnMeta{Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: genDurMs, CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, FirstStepContextTokens: firstStepContextTokens, CacheHitRate: cacheHitRate, Stage: opts.Stage, ModelFallback: state.CloneModelFallbackInfo(opts.ModelFallback), ColdReason: coldReason}
		}
		newInternalAuditMsg := func() state.ChatMessage {
			msg := state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Role: "internal", From: "bot:" + bot.ID, Text: res.Text, Tools: tools, DurationMs: res.DurationMs}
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
		switch dec.Action {
		case deliveryActionDeliverAssistant:
			if dec.NormalizedResText != "" && !isCrossBot {
				res.Text = dec.NormalizedResText
			}
			if !isCrossBot && (len(agentReplyTools) > 0 || dec.ProcessTrace != "") {
				appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Role: "internal", From: "bot:" + bot.ID, Text: dec.ProcessTrace, Tools: agentReplyTools, DurationMs: agentReplyDurMs, OriginHost: pt.localHost})
			}
			appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Role: "assistant", From: "bot:" + bot.ID, Text: dec.FinalText, NextSteps: dec.NextSteps, Stage: opts.Stage, ModelFallback: state.CloneModelFallbackInfo(opts.ModelFallback), Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: genDurMs, CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, FirstStepContextTokens: firstStepContextTokens, CacheHitRate: cacheHitRate, ColdReason: coldReason, OriginHost: pt.localHost})
			forceAssistantPushAlert = dec.ForcePushAlert
		case deliveryActionEmptyNoResponseNotice:
			if dec.RecordInternalAudit {
				appendMsgs = append(appendMsgs, newInternalAuditMsg())
			}
			if len(agentReplyTools) > 0 || dec.ProcessTrace != "" {
				appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Role: "internal", From: "bot:" + bot.ID, Text: dec.ProcessTrace, Tools: agentReplyTools, DurationMs: agentReplyDurMs, OriginHost: pt.localHost})
			}
			appendMsgs = append(appendMsgs, state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Role: "system", From: "system", Text: "No response returned.", Notice: state.NewLocalizedNotice(state.NoticeNoResponse, nil), Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: genDurMs, CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, FirstStepContextTokens: firstStepContextTokens, CacheHitRate: cacheHitRate, ColdReason: coldReason, OriginHost: pt.localHost})
		case deliveryActionSilent:
			if dec.RecordInternalAudit {
				msg := newInternalAuditMsg()
				if directUserTurn && !quietMarker {
					msg.Tools = agentReplyTools
					msg.DurationMs = agentReplyDurMs
					msg.OriginHost = pt.localHost
				}
				appendMsgs = append(appendMsgs, msg)
			}
		}
	} else if !isCrossBot {
		if sentCount > 0 {
			updateTurnMetaID = lastMsgID
			updateTurnMeta = &state.MessageTurnMeta{Tools: tools, DurationMs: res.DurationMs, GenerationDurationMs: genDurMs, CostUSD: res.Usage.CostUSD, InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CacheReadTokens: res.Usage.CacheReadTokens, CacheWriteTokens: res.Usage.CacheWriteTokens, ContextTokens: actualContextTokens, FirstStepContextTokens: firstStepContextTokens, CacheHitRate: cacheHitRate, Stage: opts.Stage, ModelFallback: state.CloneModelFallbackInfo(opts.ModelFallback), ColdReason: coldReason}
		}
		if trimmedText != "" {
			msg := state.ChatMessage{BotID: bot.ID, SessionID: pt.sess.ID, Turn: pt.turnNum, Role: "internal", From: "bot:" + bot.ID, Text: res.Text, Tools: tools, DurationMs: res.DurationMs}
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
			appendMsgs = append(appendMsgs, msg)
		}
	}
	if res.DurationMs > 0 {
		lane.lastTurnDurationSec.Store((res.DurationMs + 500) / 1000)
	}
	doRotate, handoff, rotateStatus, pendingRotateBeforeTok, pendingRotateSessID, pendingRotateBlockID := lane.compact.takePendingRotateWithBlock()
	pendingFinalizeBlockID := lane.compact.takePendingFinalizeBlock(pt.sess.ID)
	if rotateStatus == "" {
		rotateStatus = "reset"
	}
	willArchive := doRotate && h.store != nil && pt.gen == lane.sessionGen.Load()
	finalizeBlockID := ""
	if pt.gen == lane.sessionGen.Load() && pt.sess.ID != "" {
		if pendingRotateBlockID != "" && (pendingRotateSessID == "" || pendingRotateSessID == pt.sess.ID) {
			finalizeBlockID = pendingRotateBlockID
		} else if pendingFinalizeBlockID != "" {
			finalizeBlockID = pendingFinalizeBlockID
		}
	}
	boundRuntimeID := strings.TrimSpace(res.SessionID)
	if boundRuntimeID == "" {
		boundRuntimeID = pt.effectiveRuntimeSessionID
	}
	var nextInjectedProjectTarget, nextInjectedProjectDigest, nextInjectedProjectsDigest string
	var prevCompactTurn, prevCompactAfterTokens, prevCompactFailures, prevCompactLowGain int
	var prevCompactAt string
	if pt.hasBinding && !pt.isFreshSession && pt.handoffKind != handoffSeed && pt.effectiveRuntimeSessionID != "" {
		nextInjectedProjectTarget = pt.binding.InjectedProjectTarget
		nextInjectedProjectDigest = pt.binding.InjectedProjectDigest
		nextInjectedProjectsDigest = pt.binding.InjectedProjectsDigest
		prevCompactTurn = pt.binding.LastCompactTurn
		prevCompactAt = pt.binding.LastCompactAt
		prevCompactAfterTokens = pt.binding.LastCompactAfterTokens
		prevCompactFailures = pt.binding.CompactFailures
		prevCompactLowGain = pt.binding.CompactLowGain
	}
	if pt.projCtxTracked {
		nextInjectedProjectTarget = pt.projCtxTarget
		nextInjectedProjectDigest = pt.projCtxDigest
	} else if pt.projCtxCleared {
		nextInjectedProjectTarget = ""
		nextInjectedProjectDigest = ""
	}
	if !pt.isSlashCmd && boundRuntimeID != "" {
		nextInjectedProjectsDigest = projectsContextDigest(pt.currentProjCtx)
	}

	rotateDecision := "none"
	if pt.rotDecRan {
		if pt.rotDec.ShouldRotate {
			rotateDecision = "rotated:" + pt.rotDec.Reason
		} else {
			rotateDecision = "skip:" + pt.rotDec.Reason
		}
	}
	passiveHit := -1
	passiveIdleSec := turnIdleSec
	passiveSkipReason := ""
	switch {
	case h.store == nil:
		passiveSkipReason = "no_store"
	case isCompactTurn:
		passiveSkipReason = "compact_turn"
	case !firstExact:
		passiveSkipReason = "not_first_exact"
	case pt.prevTurnCount < 1:
		passiveSkipReason = "first_turn"
	case coldFreshRuntime:
		passiveSkipReason = "cold_fresh_runtime"
	case pt.attachMode && pt.attempt == 0 && pt.restoredTurnStartUnknown:
		passiveSkipReason = "reattached_unknown_start"
	case pt.pendingColdReason != state.ColdReasonNone:
		passiveSkipReason = "pending_cold_reason"
	case coldReason == state.ColdReasonInstructionsUpdated:
		passiveSkipReason = "instructions_updated"
	case !sameTarget:
		passiveSkipReason = "target_changed"
	case pt.prevContextTokens < cachewindow.MinClassifyContextTokens:
		passiveSkipReason = "low_context"
	case pt.prevCacheTouchAt == "":
		passiveSkipReason = "no_prev_touch"
	default:
		lastTouch, ok := parseTimestamp(pt.prevCacheTouchAt)
		if !ok {
			passiveSkipReason = "no_prev_touch"
		} else if idleSec := int(pt.turnStart.Sub(lastTouch).Seconds()); idleSec < 0 {
			passiveSkipReason = "no_prev_touch"
		} else if usable, hit, _ := cachewindow.ClassifyHitWithPrior(cachewindow.LookupPrior(target), pt.prevContextTokens, firstTotal, firstCacheRead, firstCacheWrite, telemetryPresent); usable {
			shortMissFloor := cachewindow.ImplicitShortMissFloorSec(target)
			if hit || shortMissFloor <= 0 || idleSec >= shortMissFloor {
				if hit {
					passiveHit = 1
				} else {
					passiveHit = 0
				}
				passiveIdleSec = idleSec
			} else {
				passiveSkipReason = "implicit_short_idle_miss"
			}
		} else {
			passiveSkipReason = "unusable_classify"
		}
	}

	var commitRes state.TurnOutcomeResult
	if h.store != nil {
		commitIn := state.TurnOutcomeCommit{
			BotID:              bot.ID,
			SessionID:          pt.sess.ID,
			UpdateTurnMetaID:   updateTurnMetaID,
			UpdateTurnMeta:     updateTurnMeta,
			AppendMessages:     appendMsgs,
			InjectedReceiptIDs: receiptIDs,
			EmitOutboxKind:     "turn_committed",
			EmitOutboxPayload:  marshalTurnOutboxPayload(bot.ID, pt.sess.ID, bot.Harness, pt.turnNum, coldReason),
		}
		if pt.sess.ID != "" {
			commitIn.TurnUpdate = &turnUpd
			if pt.turnNum > 0 {
				effTTLSec := resolveCurrentTTL().TTLSec
				if effTTLSec <= 0 {
					effTTLSec = bindingCacheTTLSec
				}
				hitRateVal := -1.0
				if cacheHitRate != nil {
					hitRateVal = *cacheHitRate
				}
				telIdleSec := turnIdleSec
				if passiveHit >= 0 {
					telIdleSec = passiveIdleSec
				}
				commitIn.TurnTelemetry = &state.TurnTelemetryRow{
					SessionID:              pt.sess.ID,
					Turn:                   pt.turnNum,
					BotID:                  bot.ID,
					Harness:                strings.ToLower(strings.TrimSpace(bot.Harness)),
					Provider:               target.Provider,
					Model:                  modelToSave,
					InputTokens:            res.Usage.InputTokens,
					OutputTokens:           res.Usage.OutputTokens,
					CacheReadTokens:        int64(res.Usage.CacheReadTokens),
					CacheWriteTokens:       int64(res.Usage.CacheWriteTokens),
					CacheWrite1hTokens:     int64(res.Usage.EffectiveCacheWrite1hTokens()),
					ContextTokens:          actualContextTokens,
					FirstStepContextTokens: firstStepContextTokens,
					CacheHitRate:           hitRateVal,
					PassiveHit:             passiveHit,
					IdleSec:                telIdleSec,
					EffectiveTTLSec:        effTTLSec,
					RotateDecision:         rotateDecision,
					ColdReason:             coldReason,
					HasTools:               len(tools) > 0,
					DurationMs:             res.DurationMs,
					PromptVarEstTokens:     pt.turn1PromptVarEstTokens,
					PromptNoisy:            pt.turn1PromptNoisy,
					OriginHost:             pt.localHost,
					CreatedAt:              touchAtTime.Format(state.FixedWidthUTCFormat),
				}
			}
		}
		if isCompactTurn && !willArchive && pt.sess.ID != "" {
			commitIn.SetPendingColdReason = state.ColdReasonAutoCompacted
		}
		if !isCompactTurn && pt.prevTurnCount == 0 && pt.sess.ID != "" {
			postTok := firstStepContextTokens
			if postTok <= 0 {
				postTok = actualContextTokens
			}
			if postTok > 0 {
				commitIn.CompleteRotationNewSessionID = pt.sess.ID
				commitIn.CompleteRotationActualTokens = postTok
			}
		}
		if pt.sess.ID != "" && bot.Harness != "" {
			syncedSeq := int64(0)
			if pt.hasBinding {
				syncedSeq = pt.binding.LastSyncedSeq
			}
			savedWindow := res.Usage.ContextWindowTokens
			if savedWindow <= 0 && !pt.modelSwitch.ModelChanged && !modelSwitchedMidFlight {
				savedWindow = pt.prevContextWindowForSwitch
			}
			savedCtx := actualContextTokens
			if savedCtx == 0 && !isCompactTurn && contextUnknown && !pt.modelSwitch.ForceFreshRuntime {
				savedCtx = pt.prevContextTokensForSwitch
			}
			commitIn.Binding = &state.HarnessBinding{
				OwnerKind:               state.HarnessBindingOwnerSession,
				OwnerID:                 pt.sess.ID,
				Harness:                 bot.Harness,
				RuntimeSessionID:        boundRuntimeID,
				LastSyncedSeq:           syncedSeq,
				LastProvider:            target.Provider,
				LastModel:               modelToSave,
				LastContextTokens:       savedCtx,
				LastContextWindowTokens: savedWindow,
				LastCacheTouchAt:        bindingCacheTouchAt,
				LastCacheTTLSec:         bindingCacheTTLSec,
				HostID:                  pt.localHost,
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
			commitIn.AdvanceBindingSeq = !pt.deferHandoffSync
			commitIn.DeferHandoffSync = pt.deferHandoffSync
		}
		if finalizeBlockID != "" && pt.sess.ID != "" {
			finalizeBeforeTok := max(actualContextTokens, pendingRotateBeforeTok, pt.sess.LastContextTokens)
			commitIn.FinalizeCompactionBlockID = finalizeBlockID
			commitIn.FinalizeCompactionTokenBefore = finalizeBeforeTok
		}
		if willArchive {
			commitIn.ArchiveAfterTurn = true
			commitIn.ArchiveStatus = rotateStatus
			commitIn.ArchiveHandoffNote = appendCarryoverToHandoffNote(handoff, h.buildUnclosedDeliverablesCarryover(context.Background(), bot))
		}
		if pt.trackInFlight {
			commitIn.DeleteInFlightRunID = pt.runID
		}
		var saveErr error
		commitRes, saveErr = h.store.CommitTurnOutcome(commitIn)
		if saveErr != nil {
			return nil, fmt.Errorf("turn succeeded but failed to persist session: %w", saveErr)
		}
		if commitRes.ArchivedSession != nil || harnessSwitchedMidFlight || modelSwitchedMidFlight {
			h.InvalidateBotStatusCache(bot.ID)
		} else if commitRes.Session != nil {
			h.updateCachedBotSession(bot.ID, *commitRes.Session, bot.Harness, bot.Model)
		}
		h.publishCommittedMessagesWithPushAlert(commitRes, forceAssistantPushAlert)
		if pt.localHost != "" && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(opts.Source)), "routine") {
			h.RecordBotExecutionHost(bot.ID, pt.localHost, state.BotHostAffinitySourceTurn)
		}
		if inv.usedRunnerd {
			h.ackRunnerRun(pt.runID)
		}
	} else {
		if updateTurnMetaID != "" && updateTurnMeta != nil {
			h.updateMessageTurnMeta(updateTurnMetaID, *updateTurnMeta)
		}
		for _, m := range appendMsgs {
			if m.Role == "internal" {
				h.appendInternalMessage(m)
			} else {
				h.appendMessageWithPushAlert(m, forceAssistantPushAlert && m.Role == "assistant")
			}
		}
		if pt.trackInFlight || inv.usedRunnerd {
			h.clearInFlightRun(pt.runID, inv.usedRunnerd)
		}
	}

	return &committedTurn{
		commitRes:              commitRes,
		target:                 target,
		modelToSave:            modelToSave,
		actualContextTokens:    actualContextTokens,
		firstStepContextTokens: firstStepContextTokens,
		firstTotal:             firstTotal,
		firstCacheRead:         firstCacheRead,
		firstCacheWrite:        firstCacheWrite,
		firstExact:             firstExact,
		telemetryPresent:       telemetryPresent,
		cacheHitRate:           cacheHitRate,
		coldReason:             coldReason,
		coldFreshRuntime:       coldFreshRuntime,
		sameTarget:             sameTarget,
		targetChanged:          targetChanged,
		isCompactTurn:          isCompactTurn,
		bindingCacheTTLSec:     bindingCacheTTLSec,
		detectedCacheTTLSec:    detectedCacheTTLSec,
		turnIdleSec:            turnIdleSec,
		doRotate:               doRotate,
		willArchive:            willArchive,
		handoff:                handoff,
		rotateStatus:           rotateStatus,
		pendingRotateBeforeTok: pendingRotateBeforeTok,
		boundRuntimeID:         boundRuntimeID,
		passiveHit:             passiveHit,
		passiveIdleSec:         passiveIdleSec,
		passiveSkipReason:      passiveSkipReason,
		rotateDecision:         rotateDecision,
	}, nil
}

// Stage 4: postTurnMaintenance reconciles divider backfills, passive cache window
// observations, context receipts, terminal cursor commits, post-turn archive/compaction
// scheduling, and turn diagnostics.
func (h *Hub) postTurnMaintenance(lane *botLane, bot config.BotConfig, pt *preparedTurn, inv *turnInvocation, ct *committedTurn, rec turnRecoveryMeta) {
	res := inv.res
	if pt.rotatedPrevSessionID != "" {
		h.indexSessionTurnsAsync(bot.ID, pt.rotatedPrevSessionID)
		if pt.rotatedPrevTurns >= 3 {
			h.triggerSessionFlushAsync(bot.ID, pt.rotatedPrevSessionID, "cache_rotate")
		}
	}
	if pt.projCtxTracked {
		lane.projCtxMu.Lock()
		if lane.lastProjTarget == "" || lane.lastProjTarget == pt.projCtxTarget {
			lane.lastProjSessID, lane.lastProjHarness, lane.lastProjTarget, lane.lastProjDigest = pt.sess.ID, bot.Harness, pt.projCtxTarget, pt.projCtxDigest
		}
		lane.projCtxMu.Unlock()
	} else if pt.projCtxCleared {
		lane.clearInjectedProjectContext()
	}
	if !pt.isSlashCmd && ct.boundRuntimeID != "" {
		lane.recordProjectsContextInjected(pt.sess.ID, bot.Harness, ct.boundRuntimeID, pt.currentProjCtx)
	}
	if !pt.isSlashCmd && pt.sess.ID != "" {
		lane.projCtxMu.Lock()
		lane.lastAgentsSessID, lane.lastAgentsHarness, lane.lastAgentsDigest = pt.sess.ID, bot.Harness, pt.turnStartAgentsDigest
		lane.projCtxMu.Unlock()
		if h.store != nil && pt.turnStartAgentsDigest != "" {
			_ = h.store.SetHarnessBindingAgentsDigest("session", pt.sess.ID, bot.Harness, pt.turnStartAgentsDigest)
		}
	}

	h.rotationLedger().BackfillOnTurn(lane, bot.ID, pt.sess.ID, bot.Harness, ct.isCompactTurn, pt.isSlashCmd, ct.commitRes.CompletedRotation, ct.firstStepContextTokens, ct.actualContextTokens, pt.preTurnRotationID, pt.crossHostSuperseded, pt.turnStart)

	rotateDecision := ct.rotateDecision
	passiveRecorded := false
	passiveSkipReason := ct.passiveSkipReason
	if ct.passiveHit >= 0 && h.store != nil {
		h.recordPassiveCacheObservation(bot.ID, pt.sess.ID, pt.turnNum, ct.target, ct.passiveIdleSec, ct.passiveHit != 0, ct.firstTotal, ct.firstCacheRead, ct.firstCacheWrite, rotateDecision)
		passiveRecorded = true
	}
	if !pt.isSlashCmd && pt.sess.ID != "" && h.store != nil {
		var prefixHash string
		prefixHashCarriedForward := false
		if pt.isFreshSession || pt.handoffKind == handoffSeed {
			prefixHash = computeContextPrefixHash(bot.Harness, pt.turnStartAgentsDigest, pt.memSnapshot, pt.currentProjCtx, pt.sysPromptAppend)
		} else if prev, _ := h.store.GetLatestContextReceipt("session", pt.sess.ID); prev != nil && prev.Harness == bot.Harness && prev.PrefixHash != "" {
			prefixHash = prev.PrefixHash
			prefixHashCarriedForward = true
		} else {
			prefixHash = computeContextPrefixHash(bot.Harness, pt.turnStartAgentsDigest, pt.memSnapshot, pt.currentProjCtx, pt.sysPromptAppend)
		}
		warmHit := -1
		if ct.cacheHitRate != nil {
			if *ct.cacheHitRate > 0 {
				warmHit = 1
			} else {
				warmHit = 0
			}
		}
		receiptMeta := sessionContextReceiptMeta{
			AgentsDigest:              pt.turnStartAgentsDigest,
			AgentsInstructionsChanged: pt.agentsInstructionsChanged,
			ProjectsDelta:             pt.buildMetrics.projectsDelta,
			FocusedProject:            pt.buildMetrics.focusedProject,
			Terminal:                  pt.buildMetrics.terminal,
			ContextTokens:             ct.actualContextTokens,
			FirstStepContextTokens:    ct.firstStepContextTokens,
			PrefixHashCarriedForward:  prefixHashCarriedForward,
			PrivateSession:            bot.PrivateSessions,
			MemorySnapshot:            pt.buildMetrics.memorySnapshot,
			MemSnapshotBytes:          len(pt.memSnapshot),
			Receipts:                  pt.buildMetrics.receipts,
			Tasks:                     pt.buildMetrics.tasks,
			SemanticRecall:            pt.buildMetrics.semanticRecall,
			SysAppendBytes:            pt.buildMetrics.sysAppendBytes,
			ToolSchemaEstTokens:       pt.buildMetrics.toolSchemaEstTokens,
			LoadedSkillsCount:         len(pt.buildMetrics.loadedSkillNames),
			CacheReadTokens:           res.Usage.CacheReadTokens,
			CacheWriteTokens:          res.Usage.CacheWriteTokens,
			TurnIdleSec:               ct.turnIdleSec,
			PassiveRecorded:           passiveRecorded,
			PassiveSkipReason:         passiveSkipReason,
			RotateDecision:            rotateDecision,
			CacheHitRate:              ct.cacheHitRate,
		}
		receiptJSON, _ := json.Marshal(receiptMeta)
		_ = h.store.InsertContextReceipt(state.ContextReceipt{
			OwnerKind:    "session",
			OwnerID:      pt.sess.ID,
			BotID:        bot.ID,
			SessionID:    pt.sess.ID,
			Turn:         pt.turnNum,
			Harness:      bot.Harness,
			PrefixHash:   prefixHash,
			WarmCacheHit: warmHit,
			ColdReason:   string(ct.coldReason),
			ReceiptJSON:  string(receiptJSON),
			CreatedAt:    h.now().UTC().Format(state.FixedWidthUTCFormat),
		})
	}
	h.resetBotConsecutiveErrors(bot.ID)
	h.commitTerminalContext(pt.terminalCursors)
	if !pt.isSlashCmd && pt.sess.ID != "" {
		h.indexSessionTurnsAsync(bot.ID, pt.sess.ID)
	}
	if ct.commitRes.UpdatedCompactionBlock != nil {
		h.expandedFileCache.evictBlock(ct.commitRes.UpdatedCompactionBlock.ID)
	}
	if ct.willArchive {
		if ct.commitRes.ArchivedSession != nil {
			h.cleanupArchivedMainSessionState(lane, bot.ID, "session_rotated")
			beforeTok := ct.pendingRotateBeforeTok
			if ct.actualContextTokens > beforeTok {
				beforeTok = ct.actualContextTokens
			}
			if ct.commitRes.ArchivedSession.LastContextTokens > beforeTok {
				beforeTok = ct.commitRes.ArchivedSession.LastContextTokens
			}
			rotReason := "manual"
			if ct.rotateStatus == "compacted" {
				rotReason = "checkpoint_session"
			}
			nowStr := h.now().UTC().Format(time.RFC3339Nano)
			// Leave ActualFirstTurnContextTokens/SavedTokens/CompletedAt empty until the next
			// session's first turn reports real token usage.
			rotRec := state.ContextRotationRecord{
				ID:                state.NewContextRotationID(),
				BotID:             bot.ID,
				OldSessionID:      pt.sess.ID,
				NewSessionID:      "",
				Harness:           ct.target.Harness,
				Provider:          ct.target.Provider,
				Model:             ct.modelToSave,
				Reason:            rotReason,
				PrevContextTokens: beforeTok,
				CreatedAt:         nowStr,
			}
			h.rotationLedger().RecordPostTurnRotation(rotRec, pt.sess.ID, pt.turnNum, h.now())
			if ct.handoff == "" && pt.turnNum >= 3 {
				h.triggerSessionFlushAsync(bot.ID, pt.sess.ID, "session_rotate")
			}
		} else {
			h.cancelIdleCompactTimer(lane, "session_rotated")
		}
	} else if pt.gen == lane.sessionGen.Load() {
		reportedWindow := res.Usage.ContextWindowTokens
		if reportedWindow <= 0 {
			reportedWindow = pt.sess.LastContextWindowTokens
		}
		sessionTTLForWarm := ct.bindingCacheTTLSec
		if sessionTTLForWarm <= 0 && !ct.targetChanged && sessionMatchesTargetForTTL(pt.sess, bot.Harness, ct.target) {
			sessionTTLForWarm = pt.sess.LastCacheTTLSec
		}
		postSess := pt.sess
		if ct.commitRes.Session != nil {
			postSess = *ct.commitRes.Session
		} else {
			postSess.TurnCount = pt.turnNum
			if ct.actualContextTokens > 0 {
				postSess.LastContextTokens = ct.actualContextTokens
			}
			if reportedWindow > 0 {
				postSess.LastContextWindowTokens = reportedWindow
			}
		}
		if !pt.isSlashCmd || ct.isCompactTurn || ct.doRotate {
			resolvedModel := firstNonEmpty(strings.TrimSpace(bot.Model), strings.TrimSpace(ct.target.Model), strings.TrimSpace(postSess.Model))
			if !h.maybeEnqueueAutoCompact(lane, bot, pt.sc, pt.sess.ID, ct.boundRuntimeID, pt.turnNum, ct.actualContextTokens, reportedWindow, ct.doRotate, pt.isSlashCmd, resolvedModel) {
				h.maybeHandlePostTurnUniversalCompact(lane, bot, pt.sc, postSess, ct.target, sessionTTLForWarm, pt.gen, ct.doRotate, pt.isSlashCmd, ct.isCompactTurn)
			}
		}
	}
	effectiveTTLSec := pt.rotDec.EffectiveTTLSec
	if effectiveTTLSec <= 0 {
		switch {
		case ct.detectedCacheTTLSec > 0:
			effectiveTTLSec = ct.detectedCacheTTLSec
		case ct.bindingCacheTTLSec > 0:
			effectiveTTLSec = ct.bindingCacheTTLSec
		case !ct.targetChanged && sessionMatchesTargetForTTL(pt.sess, bot.Harness, ct.target) && pt.sess.LastCacheTTLSec > 0:
			effectiveTTLSec = pt.sess.LastCacheTTLSec
		case pt.rotProfTTL > 0:
			effectiveTTLSec = pt.rotProfTTL
		}
	}
	cacheDiagFields := map[string]string{
		"runId":                     pt.runID,
		"botId":                     bot.ID,
		"sessionId":                 pt.sess.ID,
		"harness":                   bot.Harness,
		"model":                     ct.target.Model,
		"turn":                      strconv.Itoa(pt.turnNum),
		"handoffKind":               pt.handoffKind.String(),
		"firstStepInputTokens":      strconv.Itoa(ct.firstTotal),
		"firstStepCacheReadTokens":  strconv.Itoa(ct.firstCacheRead),
		"firstStepCacheWriteTokens": strconv.Itoa(ct.firstCacheWrite),
		"cacheWrite1hTokens":        strconv.Itoa(res.Usage.EffectiveCacheWrite1hTokens()),
		"passiveRecorded":           strconv.FormatBool(passiveRecorded),
		"rotateDecision":            rotateDecision,
	}
	if ct.cacheHitRate != nil {
		cacheDiagFields["cacheHitRate"] = strconv.FormatFloat(*ct.cacheHitRate, 'f', 4, 64)
	}
	if ct.coldReason != state.ColdReasonNone {
		cacheDiagFields["coldReason"] = string(ct.coldReason)
	}
	if detail := strings.TrimSpace(res.PoolEvictDetail); detail != "" {
		cacheDiagFields["poolEvictDetail"] = detail
	}
	if pt.prevCacheTouchAt != "" {
		if lastTouch, ok := parseTimestamp(pt.prevCacheTouchAt); ok {
			if idle := int(pt.turnStart.Sub(lastTouch).Seconds()); idle >= 0 {
				cacheDiagFields["idleSec"] = strconv.Itoa(idle)
			}
		}
	}
	if effectiveTTLSec > 0 {
		cacheDiagFields["effectiveTtlSec"] = strconv.Itoa(effectiveTTLSec)
	}
	if flags := pt.buildMetrics.prefixFlagsString(); flags != "" {
		cacheDiagFields["prefixFlags"] = flags
	}
	if passiveSkipReason != "" {
		cacheDiagFields["passiveSkipReason"] = passiveSkipReason
	}
	cacheDiagLvl := "info"
	if isUnexpectedColdReason(ct.coldReason) {
		cacheDiagLvl = "warn"
	}
	cacheDiagMsg := fmt.Sprintf("cache_diag turn=%d", pt.turnNum)
	if ct.coldReason != state.ColdReasonNone {
		cacheDiagMsg = fmt.Sprintf("cache_diag turn=%d cold=%s", pt.turnNum, ct.coldReason)
	}
	h.LogDiag(cacheDiagLvl, "cache", cacheDiagMsg, cacheDiagFields)
	h.emitTurnPerf(bot, pt, inv, "ok", ct.target.Model, ct.coldReason, ct.cacheHitRate)
}

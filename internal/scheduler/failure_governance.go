package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"cmp"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	RoutineFailureCodeAuthRequired          = "auth_required"
	RoutineFailureCodeModelUnavailable      = "model_unavailable"
	RoutineFailureCodeConfigInvalid         = "config_invalid"
	RoutineFailureCodeWatchExecFailed       = "watch_exec_failed"
	RoutineFailureCodeWebhookConfigError    = "webhook_config_error"
	RoutineFailureCodeWebhookDeliveryFailed = "webhook_delivery_failed"
	RoutineFailureCodeUsageLimit            = "usage_limit"
	RoutineFailureCodeTimeout               = "timeout"
	RoutineFailureCodeTransient             = "transient"
	RoutineFailureCodeRuntimeError          = "runtime_error"
	RoutineFailureCodeDreamError            = "memory_dream_error"
	RoutineFailureCodeDreamNoticeError      = "memory_dream_notice_error"

	ElectionVetoCodeSplitBrain        = "split_brain"
	ElectionVetoCodeUpgradeRequired   = "upgrade_required"
	ElectionVetoCodeConfigError       = "config_error"
	ElectionVetoCodeHandshakeMismatch = "handshake_mismatch"
	ElectionVetoCodeClockSkew         = "clock_skew"
	ElectionVetoCodeIsolatedIsland    = "isolated_island"
	ElectionVetoCodeGeneric           = "election_veto"

	routineWakeFoldCooldown = 6 * time.Hour
	electionVetoWakeKey     = "_system/election_veto"
)

type routineFailureOptions struct {
	SkipTriage  bool
	HardFailure bool
	FailureCode string
}

type classifiedRoutineFailure struct {
	Code        string
	HardFailure bool
	SkipTriage  bool
}

type routineWakeFoldState struct {
	lastFoldKey string
	lastAt      time.Time
	count       int
}

type electionVetoFailState struct {
	consecutive int
	firstAt     time.Time
	lastAt      time.Time
}

type webhookDeliveryError struct {
	Host       string
	StatusCode int
	Permanent  bool
	Err        error
}

func (e *webhookDeliveryError) Error() string {
	if e == nil {
		return "webhook delivery failed"
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("host %s returned HTTP %d", e.Host, e.StatusCode)
	}
	return fmt.Sprintf("post to %s failed", e.Host)
}

func (e *webhookDeliveryError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func classifyWebhookFailureOptions(werr error) routineFailureOptions {
	var wde *webhookDeliveryError
	if errors.As(werr, &wde) && wde != nil && wde.Permanent {
		if wde.StatusCode == http.StatusUnauthorized || wde.StatusCode == http.StatusForbidden {
			return routineFailureOptions{HardFailure: true, FailureCode: RoutineFailureCodeAuthRequired}
		}
		return routineFailureOptions{HardFailure: true, FailureCode: RoutineFailureCodeWebhookConfigError}
	}
	return routineFailureOptions{HardFailure: false, FailureCode: RoutineFailureCodeWebhookDeliveryFailed}
}

func classifyRoutineFailure(errText string, opts routineFailureOptions) classifiedRoutineFailure {
	trimmed := strings.TrimSpace(errText)
	runErr := errors.New(cmp.Or(trimmed, "execution failed"))
	hCls := harness.ClassifyError(runErr, "")

	res := classifiedRoutineFailure{
		Code:        strings.TrimSpace(opts.FailureCode),
		HardFailure: opts.HardFailure,
		SkipTriage:  opts.SkipTriage,
	}

	if res.Code == "" {
		switch hCls.Kind {
		case harness.ErrorKindAuthRequired:
			res.Code = RoutineFailureCodeAuthRequired
		case harness.ErrorKindUsageLimit:
			res.Code = RoutineFailureCodeUsageLimit
		case harness.ErrorKindTimeout:
			res.Code = RoutineFailureCodeTimeout
		case harness.ErrorKindTransient:
			res.Code = RoutineFailureCodeTransient
		default:
			res.Code = RoutineFailureCodeRuntimeError
		}
	}

	if hCls.Kind == harness.ErrorKindAuthRequired {
		if res.Code != RoutineFailureCodeWatchExecFailed && res.Code != RoutineFailureCodeWebhookConfigError {
			res.SkipTriage = true
		}
		res.Code = RoutineFailureCodeAuthRequired
		res.HardFailure = true
	}
	if res.Code == RoutineFailureCodeModelUnavailable || harness.IsModelUnavailableError(runErr, "") {
		res.Code = RoutineFailureCodeModelUnavailable
		res.HardFailure = true
		res.SkipTriage = true
	}

	return res
}

func classifySetupFailureOptions(err error) routineFailureOptions {
	if err == nil {
		return routineFailureOptions{}
	}
	cls := harness.ClassifyError(err, "")
	switch cls.Kind {
	case harness.ErrorKindTimeout, harness.ErrorKindTransient, harness.ErrorKindUsageLimit:
		return routineFailureOptions{HardFailure: false}
	case harness.ErrorKindAuthRequired:
		return routineFailureOptions{HardFailure: true, FailureCode: RoutineFailureCodeAuthRequired}
	default:
		return routineFailureOptions{HardFailure: true, FailureCode: RoutineFailureCodeConfigInvalid}
	}
}

var (
	reInternalIDToken = regexp.MustCompile(`\b(?:tsk|run|rpl|wkp|card)_[A-Za-z0-9_-]+\b`)
	reISO8601Token    = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\b`)
	reNumericToken    = regexp.MustCompile(`\b\d+\b`)
)

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func stripInternalIDsForSummary(text string) string {
	s := strings.TrimSpace(text)
	if s == "" {
		return ""
	}
	s = reInternalIDToken.ReplaceAllString(s, "[internal-id]")
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 240 {
		s = truncateUTF8Bytes(s, 240) + "..."
	}
	return s
}

func normalizeRoutineFailureFoldKey(failureCode, errText string) string {
	code := strings.ToLower(strings.TrimSpace(failureCode))
	code = cmp.Or(code, RoutineFailureCodeRuntimeError)
	switch code {
	case RoutineFailureCodeAuthRequired,
		RoutineFailureCodeModelUnavailable,
		RoutineFailureCodeWebhookConfigError,
		RoutineFailureCodeWebhookDeliveryFailed,
		RoutineFailureCodeUsageLimit,
		RoutineFailureCodeTimeout,
		RoutineFailureCodeTransient,
		RoutineFailureCodeDreamError,
		RoutineFailureCodeDreamNoticeError:
		return code
	}
	norm := strings.ToLower(strings.TrimSpace(errText))
	norm = reInternalIDToken.ReplaceAllString(norm, "#id")
	norm = reISO8601Token.ReplaceAllString(norm, "#ts")
	norm = reNumericToken.ReplaceAllString(norm, "#n")
	norm = strings.Join(strings.Fields(norm), " ")
	if len(norm) > 96 {
		norm = truncateUTF8Bytes(norm, 96)
	}
	return code + "|" + norm
}

func (s *Scheduler) allowMainBotWake(key, foldKey string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wakeFoldState == nil {
		s.wakeFoldState = make(map[string]routineWakeFoldState)
	}
	st := s.wakeFoldState[key]
	if !st.lastAt.IsZero() && st.lastFoldKey == foldKey && now.Sub(st.lastAt) < routineWakeFoldCooldown {
		return false
	}
	st.lastFoldKey = foldKey
	st.lastAt = now
	st.count++
	s.wakeFoldState[key] = st
	return true
}

func (s *Scheduler) tryAcquireTriageInFlight(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.triageInFlight == nil {
		s.triageInFlight = make(map[string]bool)
	}
	if s.triageInFlight[key] {
		return false
	}
	s.triageInFlight[key] = true
	return true
}

func (s *Scheduler) releaseTriageInFlight(key string) {
	s.mu.Lock()
	delete(s.triageInFlight, key)
	s.mu.Unlock()
}

func (s *Scheduler) isTriageInFlight(key string) bool {
	s.mu.Lock()
	v := s.triageInFlight[key]
	s.mu.Unlock()
	return v
}

func humanRoutineFailureCategory(code string) string {
	switch strings.TrimSpace(code) {
	case RoutineFailureCodeAuthRequired:
		return "authentication or permission expired"
	case RoutineFailureCodeModelUnavailable:
		return "configured AI model is unavailable"
	case RoutineFailureCodeConfigInvalid:
		return "configuration or environment dependency is invalid"
	case RoutineFailureCodeWatchExecFailed:
		return "watch probe command or script failed to execute"
	case RoutineFailureCodeWebhookConfigError:
		return "webhook destination rejected the request due to configuration or access error"
	case RoutineFailureCodeWebhookDeliveryFailed:
		return "webhook delivery keeps failing after retries"
	case RoutineFailureCodeUsageLimit:
		return "provider quota or rate limit exceeded"
	case RoutineFailureCodeTimeout:
		return "repeated execution timeouts"
	case RoutineFailureCodeTransient:
		return "persistent upstream or network failure"
	case RoutineFailureCodeDreamError:
		return "nightly memory consolidation failed"
	case RoutineFailureCodeDreamNoticeError:
		return "morning memory rule notice delivery failed"
	default:
		return "persistent execution failure"
	}
}

func buildRoutineFailureWakePrompt(routineName string, cls classifiedRoutineFailure, failCtx *hub.RoutineFailureContext, errText, triageSummary string) string {
	name := cmp.Or(strings.TrimSpace(routineName), "Scheduled task")
	var b strings.Builder
	fmt.Fprintf(&b, "[Background Failure Alert: %s]\n", name)
	fmt.Fprintf(&b, "Failure category: %s (%s)\n", humanRoutineFailureCategory(cls.Code), cls.Code)
	if summary := stripInternalIDsForSummary(errText); summary != "" {
		fmt.Fprintf(&b, "Observed issue: %s\n", summary)
	}
	if ctxBlock := hub.FormatRoutineFailureContext(failCtx); ctxBlock != "" {
		b.WriteString(ctxBlock)
		b.WriteByte('\n')
	}
	if ts := stripInternalIDsForSummary(triageSummary); ts != "" {
		fmt.Fprintf(&b, "\nAutomated investigation findings:\n%s\n", ts)
	}
	b.WriteString("\n[Coordinator instructions]\n")
	b.WriteString("- Automated retry/self-healing could not resolve this issue, or user action is required.\n")
	b.WriteString("- Send ONE concise, plain-language update to the user in their preferred language explaining what failed, the confirmed root cause, and what action (if any) they should take.\n")
	b.WriteString("- Do NOT expose raw HTTP/RPC error codes, stack traces, internal task/run/routine IDs, or raw JSON/system payloads in your reply to the user.\n")
	b.WriteString("- If you can verify and safely fix the issue right now without user input, fix it silently and reply with ONLY `NO_REPLY`.\n")
	b.WriteString("- Your single reply will be delivered to chat and pushed to the user's phone automatically.")
	return b.String()
}

func (s *Scheduler) wakeMainBotForRoutineFailure(botID, rid string, sched config.ScheduleConfig, run state.RoutineRun, cls classifiedRoutineFailure, failCtx *hub.RoutineFailureContext, triageSummary, triageTaskID string) bool {
	if s == nil || s.hub == nil || s.hub.IsDraining() || s.hub.IsClosed() {
		return false
	}
	targetBotID := strings.TrimSpace(botID)
	if targetBotID == "" || strings.HasPrefix(targetBotID, "_") {
		targetBotID = s.hub.ResolveSystemAlertTargetBot()
	}
	if targetBotID == "" {
		return false
	}
	errText := cmp.Or(strings.TrimSpace(run.Error), "execution failed")
	key := jobKey(cmp.Or(strings.TrimSpace(botID), targetBotID), rid)
	foldKey := normalizeRoutineFailureFoldKey(cls.Code, errText)
	if !s.allowMainBotWake(key, foldKey, s.currentTime()) {
		log.Printf("[scheduler] folded duplicate failure wake for %s (code=%s)", key, cls.Code)
		return false
	}
	routineName := cmp.Or(strings.TrimSpace(sched.Name), strings.TrimSpace(run.RoutineName), rid)
	wakeMsg := buildRoutineFailureWakePrompt(routineName, cls, failCtx, errText, triageSummary)
	var stage *state.StageRef
	stageTaskID := strings.TrimSpace(triageTaskID)
	if stageTaskID == "" && strings.HasPrefix(strings.TrimSpace(run.ID), "tsk_") {
		stageTaskID = strings.TrimSpace(run.ID)
	}
	if stageTaskID != "" {
		stage = &state.StageRef{Kind: "task", Title: routineName, TaskID: stageTaskID}
	}
	source := "routine:" + routineName
	if strings.HasPrefix(strings.TrimSpace(botID), "_") {
		source = "system:" + rid
	}
	if _, err := s.hub.SendAsync(targetBotID, wakeMsg, hub.SendOptions{Source: source, Stage: stage}); err != nil {
		log.Printf("[scheduler] failed to wake main bot %s for %s (%s): %v", targetBotID, key, cls.Code, err)
		s.hub.LogDiag("error", "scheduler", "Failed to wake main bot for background failure", map[string]string{
			"botId":     targetBotID,
			"routineId": rid,
			"code":      cls.Code,
			"err":       err.Error(),
		})
		return false
	}
	s.hub.LogDiag("warn", "scheduler", "Woke main bot for unresolved background failure", map[string]string{
		"botId":               targetBotID,
		"routineId":           rid,
		"code":                cls.Code,
		"consecutiveFailures": strconv.Itoa(failCtx.ConsecutiveFailures),
	})
	return true
}

func (s *Scheduler) notifySystemJobFailure(routineID, displayName string, run state.RoutineRun, defaultCode, errText string) {
	if s == nil || s.hub == nil || s.hub.IsDraining() || s.hub.IsClosed() {
		return
	}
	sig := cmp.Or(strings.TrimSpace(errText), strings.TrimSpace(run.Error), "execution failed")
	sched := config.ScheduleConfig{ID: routineID, Name: displayName}
	failCtx, shouldEscalate := s.recordRoutineFailureAndBuildContext(memoryDreamBotID, routineID, sched, run, sig)
	cls := classifyRoutineFailure(sig, routineFailureOptions{FailureCode: defaultCode, SkipTriage: true})
	if !shouldEscalate && !cls.HardFailure {
		s.hub.LogDiag("info", "scheduler", "Suppressed transient system job failure pending threshold", map[string]string{
			"routineId":           routineID,
			"code":                cls.Code,
			"consecutiveFailures": strconv.Itoa(failCtx.ConsecutiveFailures),
		})
		return
	}
	s.wakeMainBotForRoutineFailure(memoryDreamBotID, routineID, sched, run, cls, failCtx, "", "")
}

func isMeshElectionAnomalyReason(reason string) bool {
	r := strings.ToLower(strings.TrimSpace(reason))
	if r == "" {
		return false
	}
	for _, prefix := range []string{
		"split_brain_cluster_fingerprint_mismatch:",
		"split_brain_manifest_epoch_behind:",
		"upgrade_required:",
		"config_error:",
		"schema_version_too_new:",
		"unknown_schedule_field:",
		"handshake_mismatch:",
		"clock_skew:",
		"isolated_island:",
	} {
		if strings.HasPrefix(r, prefix) {
			return true
		}
	}
	return false
}

func isReevaluatableMeshVeto(reason string) bool {
	r := strings.ToLower(strings.TrimSpace(reason))
	for _, prefix := range []string{
		"config_error:",
		"schema_version_too_new:",
		"unknown_schedule_field:",
		"upgrade_required:",
		"split_brain_cluster_fingerprint_mismatch:",
		"split_brain_manifest_epoch_behind:",
		"isolated_island:",
	} {
		if strings.HasPrefix(r, prefix) {
			return true
		}
	}
	return false
}

func classifyElectionVetoCode(reason string) (code string, isHard bool) {
	r := strings.ToLower(strings.TrimSpace(reason))
	switch {
	case strings.HasPrefix(r, "split_brain_"):
		return ElectionVetoCodeSplitBrain, true
	case strings.HasPrefix(r, "upgrade_required:"):
		return ElectionVetoCodeUpgradeRequired, true
	case strings.HasPrefix(r, "config_error:"), strings.HasPrefix(r, "schema_version_too_new:"), strings.HasPrefix(r, "unknown_schedule_field:"):
		return ElectionVetoCodeConfigError, true
	case strings.HasPrefix(r, "handshake_mismatch:"):
		return ElectionVetoCodeHandshakeMismatch, true
	case strings.HasPrefix(r, "clock_skew:"):
		return ElectionVetoCodeClockSkew, true
	case strings.HasPrefix(r, "isolated_island:"):
		return ElectionVetoCodeIsolatedIsland, false
	default:
		return ElectionVetoCodeGeneric, true
	}
}

func humanElectionVetoDescription(code string) string {
	switch code {
	case ElectionVetoCodeSplitBrain:
		return "cluster configuration or manifest mismatch detected between hosts"
	case ElectionVetoCodeUpgradeRequired:
		return "this host is running an older version than a peer host and needs an upgrade"
	case ElectionVetoCodeConfigError:
		return "cluster schedule or peer configuration is invalid or unsupported on this host"
	case ElectionVetoCodeHandshakeMismatch:
		return "peer host is reachable over the network, but app authentication or handshake failed"
	case ElectionVetoCodeClockSkew:
		return "system clock differs too much from a peer host"
	case ElectionVetoCodeIsolatedIsland:
		return "this standby host lost connectivity to both peer hosts and the relay, so failover paused safely"
	default:
		return "multi-host schedule leader election blocked this host"
	}
}

func formatElectionVetoRunError(code, rawReason string) string {
	desc := humanElectionVetoDescription(code)
	detail := stripInternalIDsForSummary(rawReason)
	if detail == "" {
		return fmt.Sprintf("leader election blocked (%s): %s", code, desc)
	}
	return fmt.Sprintf("leader election blocked (%s): %s", code, detail)
}

func (s *Scheduler) recordElectionVetoBlocked(bot config.BotConfig, sched config.ScheduleConfig, vetoReason string) {
	if s == nil || s.hub == nil {
		return
	}
	vetoReason = strings.TrimSpace(vetoReason)
	if vetoReason == "" {
		return
	}
	vetoCode, isHard := classifyElectionVetoCode(vetoReason)
	now := s.currentTime().UTC()
	nowStr := now.Format(state.FixedWidthUTCFormat)
	rid := sched.EffectiveID()

	// Record deduplicated observable failure run per blocked routine without poisoning SlotKey.
	if botID := strings.TrimSpace(bot.ID); botID != "" && rid != "" {
		key := jobKey(botID, rid)
		s.mu.Lock()
		if s.lastVetoBlockByJob == nil {
			s.lastVetoBlockByJob = make(map[string]string)
		}
		alreadyRecorded := s.lastVetoBlockByJob[key] == vetoCode
		if !alreadyRecorded {
			s.lastVetoBlockByJob[key] = vetoCode
		}
		s.mu.Unlock()
		if !alreadyRecorded {
			harnessUsed, modelUsed := s.resolveRoutineTarget(bot, sched)
			run := state.RoutineRun{
				BotID:       botID,
				RoutineID:   rid,
				RoutineName: cmp.Or(strings.TrimSpace(sched.Name), rid),
				Trigger:     "schedule",
				Status:      "error",
				Delivery:    sched.EffectiveMainDelivery(),
				Harness:     harnessUsed,
				Model:       modelUsed,
				Error:       formatElectionVetoRunError(vetoCode, vetoReason),
				StartedAt:   nowStr,
				FinishedAt:  nowStr,
				SlotKey:     "",
			}
			if saved, err := s.hub.RecordRoutineRun(run); err == nil {
				run = saved
			}
			s.hub.BroadcastRoutineRun(run)
		}
	}

	// Track consecutive blocks per veto class and check escalation threshold for transient vetoes.
	s.mu.Lock()
	if s.electionVetoFailState == nil {
		s.electionVetoFailState = make(map[string]electionVetoFailState)
	}
	vst := s.electionVetoFailState[vetoCode]
	if vst.firstAt.IsZero() {
		vst.firstAt = now
	}
	vst.consecutive++
	vst.lastAt = now
	s.electionVetoFailState[vetoCode] = vst
	blockedRoutines := len(s.lastVetoBlockByJob)
	s.mu.Unlock()

	s.hub.LogDiag("warn", "scheduler", "Scheduled routine blocked by leader election veto", map[string]string{
		"botId":           strings.TrimSpace(bot.ID),
		"routineId":       rid,
		"code":            vetoCode,
		"blockedRoutines": strconv.Itoa(max(blockedRoutines, 1)),
		"reason":          stripInternalIDsForSummary(vetoReason),
	})

	if !isHard && vst.consecutive < routineEscalateCountFirst && now.Sub(vst.firstAt) < routineEscalateDuration {
		return
	}
	if s.hub.IsDraining() || s.hub.IsClosed() {
		return
	}
	targetBotID := s.hub.ResolveSystemAlertTargetBot()
	if targetBotID == "" && strings.TrimSpace(bot.ID) != "" && !strings.HasPrefix(strings.TrimSpace(bot.ID), "_") && !bot.PrivateSessions {
		targetBotID = strings.TrimSpace(bot.ID)
	}
	if targetBotID == "" {
		return
	}
	if !s.allowMainBotWake(electionVetoWakeKey, vetoCode, now) {
		return
	}

	hostLabel := strings.TrimSpace(s.hub.NodeSettings().Name)
	if hostLabel == "" {
		hostLabel = "this device"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Multi-Host Schedule Election Alert: %s]\n", hostLabel)
	fmt.Fprintf(&b, "Issue category: %s (%s)\n", humanElectionVetoDescription(vetoCode), vetoCode)
	fmt.Fprintf(&b, "Paused scheduled tasks on this host: %d\n", max(blockedRoutines, 1))
	fmt.Fprintf(&b, "Diagnostic detail: %s\n\n", stripInternalIDsForSummary(vetoReason))
	b.WriteString("[Coordinator instructions]\n")
	b.WriteString("- Scheduled tasks on this host are paused to prevent split-brain or inconsistent execution.\n")
	b.WriteString("- Send ONE concise, plain-language summary to the user explaining why scheduled tasks are paused on this device and the concrete fix (e.g., update the app, align system clock, or re-pair/fix host settings).\n")
	b.WriteString("- Do NOT expose raw internal error codes, peer/node hex IDs, or raw JSON/system payloads in your reply to the user.\n")
	b.WriteString("- Your single reply will be delivered to chat and pushed to the user's phone automatically.")

	if _, err := s.hub.SendAsync(targetBotID, b.String(), hub.SendOptions{Source: "system:scheduler_election"}); err != nil {
		log.Printf("[scheduler] failed to wake main bot %s for election veto (%s): %v", targetBotID, vetoCode, err)
	}
}

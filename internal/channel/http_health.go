package channel

import (
	"bot-hub/internal/browser"
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const defaultHealthStuckSec, minHealthStuckSec, healthQueueWarnLimit, minWatchStaleThreshold, healthSeverityError, healthSeverityWarn = 900, 60, 8, 5 * time.Minute, "error", "warn"
const defaultHealthCacheTTL = 3 * time.Second

type healthCacheKey struct {
	stuckSec       int
	checkHarnesses bool
	principalKind  principalKind
	principalBotID string
}

type healthCacheEntry struct {
	body     []byte
	cachedAt time.Time
}

type healthReportCacheState struct {
	mu      sync.Mutex
	entries map[healthCacheKey]healthCacheEntry
	sf      singleflightGroup[healthCacheKey, []byte]
}

type healthHTTPError struct {
	status int
	msg    string
}

func (e *healthHTTPError) Error() string { return e.msg }

type HealthIssue struct {
	Severity string `json:"severity"`
	Kind     string `json:"kind"`
	Code     string `json:"code"`
	BotID    string `json:"botId,omitempty"`
	TargetID string `json:"targetId,omitempty"`
	Message  string `json:"message"`
	Detail   string `json:"detail,omitempty"`
}
type HealthSummary struct {
	Bots             int `json:"bots"`
	HarnessesChecked int `json:"harnessesChecked"`
	ActiveTasks      int `json:"activeTasks"`
	EnabledRoutines  int `json:"enabledRoutines"`
	WatchRoutines    int `json:"watchRoutines"`
	Issues           int `json:"issues"`
	Errors           int `json:"errors"`
	Warnings         int `json:"warnings"`
}
type HealthDrain struct {
	ActiveTurns        int   `json:"activeTurns"`
	QueuedTurns        int   `json:"queuedTurns"`
	ActiveTasks        int   `json:"activeTasks"`
	PendingInputs      int   `json:"pendingInputs"`
	DetachedRunnerRuns int64 `json:"detachedRunnerRuns"`
	SafeToRestart      bool  `json:"safeToRestart"`
}
type HealthBrowser struct {
	HeadlessSafe       bool   `json:"headlessSafe"`
	HeadlessExecutable string `json:"headlessExecutable,omitempty"`
	ActiveSessions     int    `json:"activeSessions"`
	StaleSessions      int    `json:"staleSessions"`
	OrphanTempProfiles int    `json:"orphanTempProfiles"`
}
type HealthReport struct {
	Healthy         bool           `json:"healthy"`
	CheckedAt       string         `json:"checkedAt"`
	DefaultTimezone string         `json:"defaultTimezone,omitempty"`
	StuckSec        int            `json:"stuckSec"`
	Summary         HealthSummary  `json:"summary"`
	Drain           *HealthDrain   `json:"drain,omitempty"`
	Browser         *HealthBrowser `json:"browser,omitempty"`
	Runtime         *HealthRuntime `json:"runtime,omitempty"`
	Issues          []HealthIssue  `json:"issues"`
}

func (s *HTTPServer) healthNow() time.Time {
	if s != nil && s.healthNowFn != nil {
		return s.healthNowFn().UTC()
	}
	return time.Now().UTC()
}
func (s *HTTPServer) healthUptime(now time.Time) time.Duration {
	if s == nil || s.startedAt.IsZero() || now.Before(s.startedAt) {
		return 0
	}
	return now.Sub(s.startedAt)
}
func (s *HTTPServer) listHealthHarnesses(ctx context.Context) []hub.HarnessInfo {
	if s != nil && s.healthHarnessesFn != nil {
		return s.healthHarnessesFn(ctx)
	}
	return s.hub.Harnesses(ctx)
}
func parseHealthStuckSec(raw string) int {
	if raw = strings.TrimSpace(raw); raw == "" {
		return defaultHealthStuckSec
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return defaultHealthStuckSec
	}
	if n < minHealthStuckSec {
		return minHealthStuckSec
	}
	return n
}
func parseHealthCheckHarnesses(raw string) bool {
	if v := strings.TrimSpace(raw); v == "0" || strings.EqualFold(v, "false") {
		return false
	}
	return true
}
func parseHealthFresh(raw string) bool {
	v := strings.TrimSpace(raw)
	return v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
}
func (s *HTTPServer) getCachedHealthBody(key healthCacheKey, ttl time.Duration, now time.Time) ([]byte, bool) {
	if ttl <= 0 {
		return nil, false
	}
	s.healthCache.mu.Lock()
	defer s.healthCache.mu.Unlock()
	ent, ok := s.healthCache.entries[key]
	if !ok || ent.cachedAt.IsZero() || now.Sub(ent.cachedAt) >= ttl {
		return nil, false
	}
	return ent.body, true
}
func (s *HTTPServer) storeCachedHealthBody(key healthCacheKey, ttl time.Duration, body []byte) {
	if ttl <= 0 || len(body) == 0 {
		return
	}
	now := time.Now()
	s.healthCache.mu.Lock()
	if s.healthCache.entries == nil {
		s.healthCache.entries = make(map[healthCacheKey]healthCacheEntry, 8)
	} else if len(s.healthCache.entries) >= 64 {
		for k, ent := range s.healthCache.entries {
			if now.Sub(ent.cachedAt) >= ttl {
				delete(s.healthCache.entries, k)
			}
		}
		if len(s.healthCache.entries) >= 64 {
			clear(s.healthCache.entries)
		}
	}
	s.healthCache.entries[key] = healthCacheEntry{body: body, cachedAt: now}
	s.healthCache.mu.Unlock()
}
func (s *HTTPServer) SetHealthCacheTTL(ttl time.Duration) { s.healthCacheTTL = ttl }
func parseHealthQuery(r *http.Request) (stuckSec int, checkHarnesses, fresh bool) {
	raw := ""
	if r != nil && r.URL != nil {
		raw = r.URL.RawQuery
	}
	if raw == "" {
		return defaultHealthStuckSec, true, false
	}
	return parseHealthStuckSec(queryParamFast(raw, "stuckSec")),
		parseHealthCheckHarnesses(queryParamFast(raw, "checkHarnesses")),
		parseHealthFresh(queryParamFast(raw, "fresh"))
}
func writeHealthJSONBytes(w http.ResponseWriter, body []byte) {
	w.Header()[canonicalHeaderContentType] = headerValJSONUTF8
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
func (s *HTTPServer) handleAPIHealth(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	stuckSec, checkHarnesses, fresh := parseHealthQuery(r)
	principal := authPrincipalFromRequest(r)
	ttl := s.healthCacheTTL
	key := healthCacheKey{
		stuckSec:       stuckSec,
		checkHarnesses: checkHarnesses,
		principalKind:  principal.Kind,
		principalBotID: principal.BotID,
	}
	if !fresh && ttl > 0 {
		if body, ok := s.getCachedHealthBody(key, ttl, time.Now()); ok {
			writeHealthJSONBytes(w, body)
			return
		}
	}
	compute := func(ctx context.Context) ([]byte, error) {
		report, herr := s.computeHealthReport(ctx, stuckSec, checkHarnesses, principal)
		if herr != nil {
			return nil, herr
		}
		body, err := json.Marshal(report)
		if err != nil {
			return nil, &healthHTTPError{status: http.StatusInternalServerError, msg: err.Error()}
		}
		return body, nil
	}
	var (
		body []byte
		err  error
	)
	if fresh || ttl <= 0 {
		body, err = compute(r.Context())
		if err == nil && ttl > 0 {
			s.storeCachedHealthBody(key, ttl, body)
		}
	} else {
		body, err, _ = s.healthCache.sf.Do(r.Context(), key, func() ([]byte, error) {
			sfCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 20*time.Second)
			defer cancel()
			res, cerr := compute(sfCtx)
			if cerr == nil {
				s.storeCachedHealthBody(key, ttl, res)
			}
			return res, cerr
		})
	}
	if err != nil {
		if he, ok := err.(*healthHTTPError); ok {
			writeJSON(w, he.status, map[string]any{"error": he.msg})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeHealthJSONBytes(w, body)
}
func (s *HTTPServer) computeHealthReport(ctx context.Context, stuckSec int, checkHarnesses bool, principal authPrincipal) (HealthReport, error) {
	stuckThreshold, now := time.Duration(stuckSec)*time.Second, s.healthNow()
	statuses, err := s.hub.Status("")
	if err != nil {
		return HealthReport{}, &healthHTTPError{status: http.StatusInternalServerError, msg: err.Error()}
	}
	report, usedSet := HealthReport{CheckedAt: now.Format(time.RFC3339), DefaultTimezone: s.hub.DefaultTimezone(), StuckSec: stuckSec, Summary: HealthSummary{Bots: len(statuses)}, Issues: []HealthIssue{}}, make(map[string]struct{}, len(statuses))
	veto := s.hub.ElectionVetoReason()
	if veto != "" {
		report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityWarn, Kind: "cluster", Code: "scheduler_election_vetoed", Message: "local node is vetoed from leader election and scheduled routines", Detail: sanitizeHealthSingleLine(veto, 240)})
	}
	for _, st := range statuses {
		hk := strings.TrimSpace(st.Harness)
		if hk == "" {
			hk = strings.TrimSpace(s.hub.DefaultHarness())
		}
		if hk != "" {
			usedSet[hk] = struct{}{}
		}
	}
	if checkHarnesses && len(usedSet) > 0 {
		usedHarnesses := make([]string, 0, len(usedSet))
		for hk := range usedSet {
			usedHarnesses = append(usedHarnesses, hk)
		}
		sort.Strings(usedHarnesses)
		hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		harnesses := s.listHealthHarnesses(hctx)
		cancel()
		byID := make(map[string]hub.HarnessInfo, len(harnesses))
		for _, hi := range harnesses {
			byID[hi.ID] = hi
		}
		report.Summary.HarnessesChecked = len(usedHarnesses)
		for _, hk := range usedHarnesses {
			hi, ok := byID[hk]
			if !ok || !hi.Installed {
				report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityError, Kind: "harness", Code: "harness_not_installed", TargetID: hk, Message: fmt.Sprintf("harness %s is not installed", hk)})
				continue
			}
			if hi.AuthStatus == "needs_login" {
				report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityError, Kind: "harness", Code: "harness_needs_login", TargetID: hk, Message: fmt.Sprintf("harness %s requires login", hk), Detail: sanitizeHealthSingleLine(hi.AuthDetail, 160)})
			}
		}
	}
	for _, st := range statuses {
		isPrivate := s.isBotPrivateForPrincipal(st.ID, principal)
		if st.Busy && st.LiveTurn != nil && st.LiveTurn.StartedAt > 0 {
			if started := time.UnixMilli(st.LiveTurn.StartedAt).UTC(); now.Sub(started) > stuckThreshold {
				detail := ""
				if !isPrivate {
					detail = "startedAt=" + started.Format(time.RFC3339)
				}
				report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityError, Kind: "bot", Code: "lane_stuck", BotID: st.ID, Message: fmt.Sprintf("main lane busy longer than %ds", stuckSec), Detail: detail})
			}
		}
		if st.Queued >= healthQueueWarnLimit {
			detail := ""
			if !isPrivate {
				detail = fmt.Sprintf("%d queued", st.Queued)
			}
			report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityWarn, Kind: "bot", Code: "queue_backlog", BotID: st.ID, Message: fmt.Sprintf("main lane queue backlog (>= %d)", healthQueueWarnLimit), Detail: detail})
		}
	}
	pendingApprovalSince := make(map[string]time.Time)
	for _, ap := range s.hub.ListApprovals("") {
		if ap.TaskID == "" {
			continue
		}
		if ts, ok := parseHealthTimestamp(ap.CreatedAt); ok {
			if cur, exists := pendingApprovalSince[ap.TaskID]; !exists || ts.Before(cur) {
				pendingApprovalSince[ap.TaskID] = ts
			}
		}
	}
	pendingQuestionSince := make(map[string]time.Time)
	for _, qItem := range s.hub.ListQuestions("") {
		if qItem.TaskID == "" {
			continue
		}
		if ts, ok := parseHealthTimestamp(qItem.CreatedAt); ok {
			if cur, exists := pendingQuestionSince[qItem.TaskID]; !exists || ts.Before(cur) {
				pendingQuestionSince[qItem.TaskID] = ts
			}
		}
	}
	pendingSecretSince := make(map[string]time.Time)
	for _, sItem := range s.hub.ListSecrets("") {
		if sItem.TaskID == "" {
			continue
		}
		if ts, ok := parseHealthTimestamp(sItem.CreatedAt); ok {
			if cur, exists := pendingSecretSince[sItem.TaskID]; !exists || ts.Before(cur) {
				pendingSecretSince[sItem.TaskID] = ts
			}
		}
	}
	seenTasks, taskStatuses := make(map[string]struct{}), []string{state.TaskStatusPausedQuota, state.TaskStatusRunning, state.TaskStatusWaitingApproval, state.TaskStatusWaitingQuestion, state.TaskStatusWaitingSecret, state.TaskStatusWaitingTakeover}
	tasks, err := s.hub.ListTasks("", state.TaskListFilter{Statuses: taskStatuses, Limit: 200})
	if err != nil {
		return HealthReport{}, &healthHTTPError{status: http.StatusInternalServerError, msg: err.Error()}
	}
	for _, task := range tasks {
		if _, dup := seenTasks[task.ID]; dup {
			continue
		}
		seenTasks[task.ID] = struct{}{}
		report.Summary.ActiveTasks++
		isPrivate, title := s.isBotPrivateForPrincipal(task.BotID, principal), ""
		if !isPrivate {
			title = sanitizeHealthSingleLine(task.Title, 80)
		}
		switch task.Status {
		case state.TaskStatusPausedQuota:
			msg := "task paused due to quota"
			if title != "" {
				msg = fmt.Sprintf("task %q paused due to quota", title)
			}
			detail := ""
			if !isPrivate {
				detail = sanitizeHealthSingleLine(task.Error, 200)
			}
			report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityError, Kind: "task", Code: "task_paused_quota", BotID: task.BotID, TargetID: task.ID, Message: msg, Detail: detail})
		case state.TaskStatusRunning:
			if started, rawTS, ok := healthTaskRunningSince(task); ok && now.Sub(started) > stuckThreshold {
				msg := fmt.Sprintf("task running longer than %ds", stuckSec)
				if title != "" {
					msg = fmt.Sprintf("task %q running longer than %ds", title, stuckSec)
				}
				detail := ""
				if !isPrivate {
					var dParts []string
					if rawTS != "" {
						dParts = append(dParts, "startedAt="+rawTS)
					}
					if task.LastProgressAt != "" {
						dParts = append(dParts, "lastProgressAt="+task.LastProgressAt)
					}
					if task.StallMeta != nil {
						if task.StallMeta.CheckCount > 0 {
							dParts = append(dParts, fmt.Sprintf("stallChecks=%d", task.StallMeta.CheckCount))
						}
						if task.StallMeta.KeepWaitingCount > 0 {
							dParts = append(dParts, fmt.Sprintf("keepWaiting=%d", task.StallMeta.KeepWaitingCount))
						}
					}
					detail = strings.Join(dParts, " ")
				}
				report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityError, Kind: "task", Code: "task_stalled", BotID: task.BotID, TargetID: task.ID, Message: msg, Detail: detail})
			}
		case state.TaskStatusWaitingApproval, state.TaskStatusWaitingQuestion, state.TaskStatusWaitingSecret, state.TaskStatusWaitingTakeover:
			if waitingSince, rawTS, ok := s.healthTaskWaitingSince(task, pendingApprovalSince, pendingQuestionSince, pendingSecretSince); ok && now.Sub(waitingSince) > stuckThreshold {
				msg := fmt.Sprintf("task %s longer than %ds", task.Status, stuckSec)
				if title != "" {
					msg = fmt.Sprintf("task %q %s longer than %ds", title, task.Status, stuckSec)
				}
				detail := ""
				zzSet(!isPrivate && rawTS != "", &detail, "waitingSince="+rawTS)
				report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityWarn, Kind: "task", Code: "task_waiting_stale", BotID: task.BotID, TargetID: task.ID, Message: msg, Detail: detail})
			}
		}
	}
	watchCtx := hub.WithExecPlanePeersSnapshot(ctx)
	for _, bot := range s.hub.Bots() {
		if len(bot.Schedules) == 0 {
			continue
		}
		isPrivate, rt := s.isBotPrivateForPrincipal(bot.ID, principal), s.routineStatusMap(bot.ID)
		for _, sc := range bot.Schedules {
			if !sc.IsEnabled() {
				continue
			}
			report.Summary.EnabledRoutines++
			rid := sc.EffectiveID()
			rtState, hasRT := rt[rid]
			var lastRun *state.RoutineRun
			if hasRT && rtState.LastRun != nil {
				lastRun = rtState.LastRun
			} else if latest, ok := s.hub.LatestRoutineRun(bot.ID, rid); ok {
				cp := latest
				lastRun = &cp
			}
			if lastRun != nil && lastRun.Status == "error" {
				msg := "last routine run failed"
				if !isPrivate {
					if errText := sanitizeHealthSingleLine(lastRun.Error, 160); errText != "" {
						msg = "last routine run failed: " + errText
					}
				}
				report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityError, Kind: "routine", Code: "routine_error", BotID: bot.ID, TargetID: rid, Message: msg})
			}
			if strings.TrimSpace(sc.WatchCommand) == "" {
				continue
			}
			report.Summary.WatchRoutines++
			if !s.shouldCheckLocalWatchHealth(watchCtx, bot, sc, veto) {
				continue
			}
			ws, hasWS := s.hub.GetRoutineWatchState(bot.ID, rid)
			if hasWS && ws.LastExitCode != 0 && !state.IsWatchErrorSupersededByRun(&ws, lastRun) {
				report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityError, Kind: "watch", Code: "watch_probe_failed", BotID: bot.ID, TargetID: rid, Message: fmt.Sprintf("watch probe exited with code %d", ws.LastExitCode)})
			}
			if hasRT && rtState.Running {
				continue
			}
			refTime := now
			var lastChecked time.Time
			hasLastChecked := false
			if hasWS && strings.TrimSpace(ws.LastCheckedAt) != "" {
				if ts, ok := parseHealthTimestamp(ws.LastCheckedAt); ok {
					lastChecked, hasLastChecked, refTime = ts, true, ts
				}
			}
			effInterval := routineEffectiveIntervalWithDefault(sc, refTime, s.hub.DefaultLocation())
			if effInterval <= 0 {
				continue
			}
			staleThreshold := 2 * effInterval
			if staleThreshold = max(staleThreshold, minWatchStaleThreshold); hasLastChecked {
				if now.Sub(lastChecked) > staleThreshold {
					detail := ""
					if !isPrivate {
						detail = "lastCheckedAt=" + strings.TrimSpace(ws.LastCheckedAt)
					}
					report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityError, Kind: "watch", Code: "watch_probe_stale", BotID: bot.ID, TargetID: rid, Message: "watch probe is stale (scheduler tick overdue)", Detail: detail})
				}
			} else if s.healthUptime(now) >= staleThreshold {
				armedForFuture := false
				if hasRT {
					if nextAt, ok := parseHealthTimestamp(rtState.NextRunAt); ok && nextAt.After(now) {
						armedForFuture = true
					}
				}
				if !armedForFuture {
					report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityError, Kind: "watch", Code: "watch_probe_stale", BotID: bot.ID, TargetID: rid, Message: "watch probe has never run (scheduler tick overdue)"})
				}
			}
		}
	}
	if memCfg := s.hub.MemoryConfig(); memCfg.Enabled && memCfg.Dream.Enabled {
		if lastDream, ok := s.hub.LatestRoutineRun("_system", "memory_dream"); ok && lastDream.Status == "error" {
			msg := "last memory dream run failed"
			if principal.Kind != principalScoped {
				if errText := sanitizeHealthSingleLine(lastDream.Error, 160); errText != "" {
					msg = "last memory dream run failed: " + errText
				}
			}
			report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityError, Kind: "routine", Code: "memory_dream_error", BotID: "_system", TargetID: "memory_dream", Message: msg})
		}
		if lastNotice, ok := s.hub.LatestRoutineRun("_system", "memory_dream_notice"); ok && lastNotice.Status == "error" {
			msg := "last memory dream morning notice run failed"
			if principal.Kind != principalScoped {
				if errText := sanitizeHealthSingleLine(lastNotice.Error, 160); errText != "" {
					msg = "last memory dream morning notice run failed: " + errText
				}
			}
			report.Issues = append(report.Issues, HealthIssue{Severity: healthSeverityError, Kind: "routine", Code: "memory_dream_notice_error", BotID: "_system", TargetID: "memory_dream_notice", Message: msg})
		}
	}
	report.Issues = append(report.Issues, s.collectIncidentHealthGuards(now, stuckThreshold, stuckSec, principal)...)
	if hr, rtIssues := s.collectRuntimeHealthSummary(principal); hr != nil || len(rtIssues) > 0 {
		report.Runtime = hr
		report.Issues = append(report.Issues, rtIssues...)
	}
	sortHealthIssues(report.Issues)
	for _, iss := range report.Issues {
		report.Summary.Issues++
		switch iss.Severity {
		case healthSeverityError:
			report.Summary.Errors++
		case healthSeverityWarn:
			report.Summary.Warnings++
		}
	}
	report.Healthy = len(report.Issues) == 0
	act := s.hub.DrainActivity()
	report.Drain = &HealthDrain{
		ActiveTurns:        act.ActiveTurns,
		QueuedTurns:        act.QueuedTurns,
		ActiveTasks:        act.ActiveTasks,
		PendingInputs:      act.PendingInputs,
		DetachedRunnerRuns: s.hub.DetachedRunnerRuns(),
		SafeToRestart:      act.Total() == 0 || s.hub.HasOnlyDetachedRunnerActivity(act),
	}
	browserDiag := browser.InspectSessions("", browser.ResolveIdleTimeout())
	headlessExe, headlessErr := browser.FindBrowserExecutableForMode(false)
	report.Browser = &HealthBrowser{
		HeadlessSafe:       headlessErr == nil && strings.TrimSpace(headlessExe) != "",
		HeadlessExecutable: strings.TrimSpace(headlessExe),
		ActiveSessions:     browserDiag.ActiveSessions,
		StaleSessions:      browserDiag.StaleSessions,
		OrphanTempProfiles: browserDiag.OrphanTempProfiles,
	}
	return report, nil
}

func (s *HTTPServer) shouldCheckLocalWatchHealth(ctx context.Context, bot config.BotConfig, sc config.ScheduleConfig, veto string) bool {
	if s == nil || s.hub == nil {
		return true
	}
	if veto != "" {
		return false
	}
	targetDev := strings.TrimSpace(sc.TargetDevice)
	isAutoTarget := targetDev == "" || strings.EqualFold(targetDev, "auto")
	if !isAutoTarget {
		if isLocal, isOnline, _ := s.hub.ResolveRoutineTargetDevice(ctx, targetDev); !isLocal && (isOnline || sc.EffectiveFailoverPolicy() != config.RoutineFailoverAuto) {
			return false
		}
	}
	if s.hub.MeshNode() != nil {
		if isAutoTarget && !s.hub.IsHighestConfiguredScheduleDevice() && sc.EffectiveFailoverPolicy() != config.RoutineFailoverAuto {
			return false
		}
		var reqBins []string
		if len(bot.RequiresBins) > 0 || len(sc.RequiresBins) > 0 {
			seen := make(map[string]struct{}, len(bot.RequiresBins)+len(sc.RequiresBins))
			reqBins = make([]string, 0, len(bot.RequiresBins)+len(sc.RequiresBins))
			for _, list := range [][]string{bot.RequiresBins, sc.RequiresBins} {
				for _, raw := range list {
					bin := strings.TrimSpace(raw)
					if bin == "" {
						continue
					}
					if _, ok := seen[bin]; ok {
						continue
					}
					seen[bin] = struct{}{}
					reqBins = append(reqBins, bin)
				}
			}
		}
		if isLeader, _, _ := s.hub.IsMeshScheduleLeaderFor(ctx, hub.ScheduleLeaderOptions{RequiresBins: reqBins}); !isLeader {
			return false
		}
	}
	return true
}
func healthSeverityRank(sev string) int {
	switch sev {
	case healthSeverityError:
		return 0
	case healthSeverityWarn:
		return 1
	default:
		return 2
	}
}
func sortHealthIssues(issues []HealthIssue) {
	sort.Slice(issues, func(i, j int) bool {
		a, b := issues[i], issues[j]
		if ra, rb := healthSeverityRank(a.Severity), healthSeverityRank(b.Severity); ra != rb {
			return ra < rb
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.BotID != b.BotID {
			return a.BotID < b.BotID
		}
		if a.TargetID != b.TargetID {
			return a.TargetID < b.TargetID
		}
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		return a.Message < b.Message
	})
}
func parseHealthTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return ts.UTC(), true
	}
	if ts, err := time.Parse(time.RFC3339, s); err == nil {
		return ts.UTC(), true
	}
	return time.Time{}, false
}
func healthTaskRunningSince(task state.BotTask) (time.Time, string, bool) {
	if raw := strings.TrimSpace(task.StartedAt); raw != "" {
		if ts, ok := parseHealthTimestamp(raw); ok {
			return ts, ts.Format(time.RFC3339), true
		}
	}
	if raw := strings.TrimSpace(task.CreatedAt); raw != "" {
		if ts, ok := parseHealthTimestamp(raw); ok {
			return ts, ts.Format(time.RFC3339), true
		}
	}
	return time.Time{}, "", false
}
func (s *HTTPServer) healthTaskWaitingSince(task state.BotTask, approvalSince, questionSince, secretSince map[string]time.Time) (time.Time, string, bool) {
	switch task.Status {
	case state.TaskStatusWaitingApproval:
		if ts, ok := approvalSince[task.ID]; ok {
			return ts, ts.Format(time.RFC3339), true
		}
	case state.TaskStatusWaitingQuestion:
		if ts, ok := questionSince[task.ID]; ok {
			return ts, ts.Format(time.RFC3339), true
		}
	case state.TaskStatusWaitingSecret:
		if ts, ok := secretSince[task.ID]; ok {
			return ts, ts.Format(time.RFC3339), true
		}
	}
	wantEvent := ""
	switch task.Status {
	case state.TaskStatusWaitingApproval:
		wantEvent = state.TaskEventApproval
	case state.TaskStatusWaitingQuestion:
		wantEvent = state.TaskEventQuestion
	case state.TaskStatusWaitingSecret:
		wantEvent = state.TaskEventSecret
	case state.TaskStatusWaitingTakeover:
		wantEvent = state.TaskEventTakeover
	}
	if wantEvent != "" {
		if events, err := s.hub.ListTaskEventsFiltered(task.ID, 0, 1000, true); err == nil {
			for i := len(events) - 1; i >= 0; i-- {
				if events[i].EventType == wantEvent {
					if ts, ok := parseHealthTimestamp(events[i].CreatedAt); ok {
						return ts, ts.Format(time.RFC3339), true
					}
					break
				}
			}
		}
	}
	return healthTaskRunningSince(task)
}
func routineEffectiveInterval(sc config.ScheduleConfig, ref time.Time) time.Duration {
	return routineEffectiveIntervalWithDefault(sc, ref, time.Local)
}
func routineEffectiveIntervalWithDefault(sc config.ScheduleConfig, ref time.Time, defaultLoc *time.Location) time.Duration {
	if defaultLoc == nil {
		defaultLoc = time.Local
	}
	var minInterval time.Duration
	consider := func(d time.Duration) {
		if d <= 0 {
			return
		}
		zzSet(minInterval == 0 || d < minInterval, &minInterval, d)
	}
	if sc.EveryMinutes > 0 {
		consider(time.Duration(sc.EveryMinutes) * time.Minute)
	}
	if strings.TrimSpace(sc.DailyAt) != "" {
		consider(24 * time.Hour)
	}
	if expr := strings.TrimSpace(sc.Cron); expr != "" {
		if cs, err := config.ParseCron(expr); err == nil {
			var loc *time.Location
			if strings.TrimSpace(sc.Timezone) != "" {
				if resolved, lerr := config.ResolveLocation(sc.Timezone); lerr == nil && resolved != nil {
					loc = resolved
				}
			}
			if loc == nil {
				loc = defaultLoc
			}
			base := ref.In(loc)
			if next1 := cs.Next(base); !next1.IsZero() {
				d := next1.Sub(base)
				if next2 := cs.Next(next1); !next2.IsZero() {
					if gap2 := next2.Sub(next1); gap2 > d {
						d = gap2
					}
				}
				consider(d)
			}
		}
	}
	return minInterval
}
func sanitizeHealthSingleLine(raw string, maxBytes int) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if s == "" || maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut]) + "..."
}

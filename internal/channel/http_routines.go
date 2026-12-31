package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/scheduler"
	"bot-hub/internal/state"
	"bytes"
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type asyncRoutineScheduler interface {
	StartRunNowAsync(ctx context.Context, botID, routineID string) error
	StartWebhookAsync(ctx context.Context, botID, routineID, payload string) error
}
type routineDTO struct {
	ID               string                   `json:"id"`
	BotID            string                   `json:"botId,omitempty"`
	BotName          string                   `json:"botName,omitempty"`
	Name             string                   `json:"name"`
	EveryMinutes     int                      `json:"everyMinutes,omitempty"`
	DailyAt          string                   `json:"dailyAt,omitempty"`
	Cron             string                   `json:"cron,omitempty"`
	RunAt            string                   `json:"runAt,omitempty"`
	Timezone         string                   `json:"timezone,omitempty"`
	WebhookTrigger   bool                     `json:"webhookTrigger,omitempty"`
	WebhookPath      string                   `json:"webhookPath,omitempty"`
	WebhookSecretSet bool                     `json:"webhookSecretSet,omitempty"`
	WebhookURL       string                   `json:"webhookUrl,omitempty"`
	WatchCommand     string                   `json:"watchCommand,omitempty"`
	WatchTimeoutSec  int                      `json:"watchTimeoutSec,omitempty"`
	Prompt           string                   `json:"prompt"`
	Harness          string                   `json:"harness,omitempty"`
	Model            string                   `json:"model,omitempty"`
	PermissionMode   string                   `json:"permissionMode,omitempty"`
	MainDelivery     string                   `json:"mainDelivery"`
	TargetDevice        string                           `json:"targetDevice,omitempty"`
	TargetDeviceName    string                           `json:"targetDeviceName,omitempty"`
	TargetDeviceOffline bool                             `json:"targetDeviceOffline,omitempty"`
	FailoverPolicy      string                           `json:"failoverPolicy,omitempty"`
	PortabilityWarnings []config.RoutinePortabilityIssue `json:"portabilityWarnings,omitempty"`
	OnError          string                   `json:"onError,omitempty"`
	EnvRefs          []string                 `json:"envRefs,omitempty"`
	RequiresBins     []string                 `json:"requiresBins,omitempty"`
	SetupCommand     string                   `json:"setupCommand,omitempty"`
	WorkloadKey      string                   `json:"workloadKey,omitempty"`
	ActiveWorkload   *hub.WorkloadLease       `json:"activeWorkload,omitempty"`
	Enabled          bool                     `json:"enabled"`
	Running          bool                     `json:"running"`
	HasActiveError   bool                     `json:"hasActiveError"`
	ErrorAcked       bool                     `json:"errorAcked,omitempty"`
	ErrorAckedAt     string                   `json:"errorAckedAt,omitempty"`
	NextRunAt        string                   `json:"nextRunAt,omitempty"`
	LastRun          *state.RoutineRun        `json:"lastRun,omitempty"`
	WatchState       *state.RoutineWatchState `json:"watchState,omitempty"`
}

type routineDTOBatch struct {
	latestRuns  map[string]map[string]state.RoutineRun
	watchStates map[string]map[string]state.RoutineWatchState
	errorAcks   map[string]map[string]state.RoutineErrorAck
}

func (s *HTTPServer) buildRoutineDTO(botID string, sc config.ScheduleConfig, rt map[string]scheduler.RoutineRuntimeStatus) routineDTO {
	botName := ""
	if b, ok := s.hub.GetBot(botID); ok {
		botName = cmp.Or(strings.TrimSpace(b.Name), b.ID)
	}
	return s.buildRoutineDTOWithBotName(botID, botName, sc, rt, nil)
}
func (s *HTTPServer) buildRoutineDTOWithBotName(botID, botName string, sc config.ScheduleConfig, rt map[string]scheduler.RoutineRuntimeStatus, batch *routineDTOBatch) routineDTO {
	rid := sc.EffectiveID()
	dto := routineDTO{ID: rid, BotID: botID, BotName: botName, Name: sc.Name, EveryMinutes: sc.EveryMinutes, DailyAt: sc.DailyAt, Cron: sc.Cron, RunAt: sc.RunAt, Timezone: sc.Timezone, WebhookTrigger: sc.WebhookTrigger, WebhookSecretSet: strings.TrimSpace(sc.WebhookSecret) != "", WebhookURL: sc.WebhookURL, WatchCommand: sc.WatchCommand, WatchTimeoutSec: sc.WatchTimeoutSec, Prompt: sc.Prompt, Harness: sc.Harness, Model: sc.Model, PermissionMode: sc.PermissionMode, MainDelivery: sc.EffectiveMainDelivery(), TargetDevice: strings.TrimSpace(sc.TargetDevice), FailoverPolicy: sc.EffectiveFailoverPolicy(), OnError: sc.EffectiveOnError(), EnvRefs: config.CloneEnvRefs(sc.EnvRefs), RequiresBins: config.CloneStringSlice(sc.RequiresBins), SetupCommand: strings.TrimSpace(sc.SetupCommand), WorkloadKey: strings.TrimSpace(sc.WorkloadKey), Enabled: sc.IsEnabled()}
	if dto.TargetDevice != "" && !strings.EqualFold(dto.TargetDevice, "auto") && s.hub != nil {
		isLocal, isOnline, canonicalID, displayName := s.hub.ResolveRoutineTargetDeviceInfo(context.Background(), dto.TargetDevice)
		dto.TargetDeviceName = cmp.Or(strings.TrimSpace(displayName), canonicalID)
		dto.TargetDeviceOffline = !isLocal && !isOnline
	}
	if portWarnings := config.CheckRoutinePortability(sc); len(portWarnings) > 0 {
		dto.PortabilityWarnings = portWarnings
	}
	if dto.WorkloadKey != "" && s.hub != nil {
		if lease, _, ok := s.hub.ResolveWorkloadOwner(context.Background(), dto.WorkloadKey); ok && lease != nil {
			copyLease := *lease
			dto.ActiveWorkload = &copyLease
		}
	}
	if sc.WebhookTrigger {
		dto.WebhookPath = fmt.Sprintf("/hooks/%s/routines/%s", botID, rid)
	}
	if st, ok := rt[rid]; ok {
		dto.Running, dto.NextRunAt, dto.LastRun = st.Running, st.NextRunAt, st.LastRun
	} else if batch != nil && batch.latestRuns != nil {
		if last, ok := batch.latestRuns[botID][rid]; ok {
			copyLast := last
			dto.LastRun = &copyLast
		}
	} else if last, ok := s.hub.LatestRoutineRun(botID, rid); ok {
		copyLast := last
		dto.LastRun = &copyLast
	}
	if strings.TrimSpace(sc.WatchCommand) != "" {
		if batch != nil && batch.watchStates != nil {
			if ws, ok := batch.watchStates[botID][rid]; ok {
				copyWS := ws
				dto.WatchState = &copyWS
			}
		} else if ws, ok := s.hub.GetRoutineWatchState(botID, rid); ok {
			copyWS := ws
			dto.WatchState = &copyWS
		}
	}
	runErr := dto.LastRun != nil && dto.LastRun.Status == "error"
	watchErr := dto.WatchState != nil && dto.WatchState.LastExitCode != 0 && !state.IsWatchErrorSupersededByRun(dto.WatchState, dto.LastRun)
	if runErr || watchErr {
		var ack state.RoutineErrorAck
		var hasAck bool
		if batch != nil && batch.errorAcks != nil {
			ack, hasAck = batch.errorAcks[botID][rid]
		} else {
			ack, hasAck = s.hub.GetRoutineErrorAck(botID, rid)
		}
		runUnacked, watchUnacked := runErr && (!hasAck || ack.AckedRunID == "" || ack.AckedRunID != dto.LastRun.ID), watchErr && (!hasAck || !state.IsWatchErrorAcked(ack, dto.WatchState.LastCheckedAt))
		if runUnacked || watchUnacked {
			dto.HasActiveError = true
		} else {
			dto.ErrorAcked, dto.ErrorAckedAt = true, ack.AckedAt
		}
	}
	return dto
}
func (s *HTTPServer) routineStatusMap(botID string) map[string]scheduler.RoutineRuntimeStatus {
	if sched := s.scheduler(); sched != nil {
		return sched.Status(botID)
	}
	return nil
}
func (s *HTTPServer) handleListAllRoutines(w http.ResponseWriter, r *http.Request) {
	p, rawQ := authPrincipalFromRequest(r), r.URL.RawQuery
	filterBotID, filterStatus := strings.TrimSpace(queryParamFast(rawQ, "botId")), strings.ToLower(strings.TrimSpace(queryParamFast(rawQ, "status")))
	if filterBotID != "" {
		if p.Kind == principalScoped && s.hub.IsPrivateFor(filterBotID, p.BotID) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot routines are private"})
			return
		}
		if _, ok := s.hub.GetBot(filterBotID); !ok {
			writeHubErr(w, fmt.Errorf("bot %q not found: %w", filterBotID, hub.ErrBotNotFound))
			return
		}
	}
	bots, out := s.hub.Bots(), make([]routineDTO, 0)
	visibleBots := make([]config.BotConfig, 0, len(bots))
	botIDs := make([]string, 0, len(bots))
	hasWatchCmd := false
	for _, bot := range bots {
		if filterBotID != "" && bot.ID != filterBotID {
			continue
		}
		if p.Kind == principalScoped && s.hub.IsPrivateFor(bot.ID, p.BotID) {
			continue
		}
		if len(bot.Schedules) == 0 {
			continue
		}
		visibleBots = append(visibleBots, bot)
		botIDs = append(botIDs, bot.ID)
		if !hasWatchCmd {
			for _, sc := range bot.Schedules {
				if strings.TrimSpace(sc.WatchCommand) != "" {
					hasWatchCmd = true
					break
				}
			}
		}
	}
	var batch *routineDTOBatch
	if len(botIDs) > 0 && s.hub != nil {
		batch = &routineDTOBatch{
			latestRuns: s.hub.LatestRoutineRunsBatch(botIDs),
			errorAcks:  s.hub.RoutineErrorAcksBatch(botIDs),
		}
		if hasWatchCmd {
			batch.watchStates = s.hub.RoutineWatchStatesBatch(botIDs)
		} else {
			batch.watchStates = map[string]map[string]state.RoutineWatchState{}
		}
	}
	for _, bot := range visibleBots {
		botName := cmp.Or(strings.TrimSpace(bot.Name), bot.ID)
		rt := s.routineStatusMap(bot.ID)
		for _, sc := range bot.Schedules {
			dto := s.buildRoutineDTOWithBotName(bot.ID, botName, sc, rt, batch)
			if !matchesRoutineStatusFilter(dto, filterStatus) {
				continue
			}
			out = append(out, dto)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"routines": out})
}
func matchesRoutineStatusFilter(dto routineDTO, filter string) bool {
	switch filter {
	case "", "all":
		return true
	case "enabled":
		return dto.Enabled
	case "disabled":
		return !dto.Enabled
	case "running":
		return dto.Running
	case "error":
		if dto.Running {
			return false
		}
		return dto.HasActiveError
	default:
		return true
	}
}
func (s *HTTPServer) rejectPrivateBotRoutines(w http.ResponseWriter, r *http.Request, botID string) bool {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub != nil && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot routines are private"})
		return true
	}
	return false
}
func (s *HTTPServer) handleListRoutines(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if s.rejectPrivateBotRoutines(w, r, botID) {
		return
	}
	list, err := s.hub.ListRoutines(botID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	botName := ""
	if b, ok := s.hub.GetBot(botID); ok {
		botName = cmp.Or(strings.TrimSpace(b.Name), b.ID)
	}
	rt, out := s.routineStatusMap(botID), make([]routineDTO, 0, len(list))
	for _, sc := range list {
		out = append(out, s.buildRoutineDTOWithBotName(botID, botName, sc, rt, nil))
	}
	writeJSON(w, http.StatusOK, map[string]any{"routines": out})
}
func (s *HTTPServer) handleCreateRoutine(w http.ResponseWriter, r *http.Request) {
	if !ensureCoordinatorScoped(w, r, "creating routines") {
		return
	}
	botID := r.PathValue("id")
	if s.rejectPrivateBotRoutines(w, r, botID) {
		return
	}
	var req config.ScheduleConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		if targetBot, ok := s.hub.GetBot(botID); ok {
			targetName := cmp.Or(strings.TrimSpace(targetBot.Name), botID)
			rLabel := cmp.Or(strings.TrimSpace(req.Name), strings.TrimSpace(req.ID), "routine")
			if !s.requireCrossBotApproval(w, r, p, botID, "create_routine", fmt.Sprintf("Create routine on %q", targetName), fmt.Sprintf("Bot %q requests permission to create routine %q on bot %q.", p.BotID, rLabel, targetName), map[string]any{"routineId": req.ID, "name": req.Name}, true) {
				return
			}
		}
	}
	upsert := queryParamFast(r.URL.RawQuery, "upsert") == "1"
	var saved config.ScheduleConfig
	var err error
	if upsert {
		saved, err = s.hub.UpsertRoutine(botID, req)
	} else {
		saved, err = s.hub.CreateRoutine(botID, req)
	}
	if err != nil {
		writeHubErr(w, err)
		return
	}
	dto, status := s.buildRoutineDTO(botID, saved, s.routineStatusMap(botID)), http.StatusCreated
	zzSet(upsert, &status, http.StatusOK)
	writeJSON(w, status, dto)
}
func (s *HTTPServer) handleUpdateRoutine(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	p := authPrincipalFromRequest(r)
	isRoutineScoped := false
	if p.Kind == principalScoped && p.TaskID != "" {
		if !isRoutineEnabledTogglePrincipal(p, botID) {
			writeForbidden(w, "coordinator_only", "updating routines is restricted to the coordinator session; sub-task tokens cannot perform this action")
			return
		}
		isRoutineScoped = true
	}
	if s.rejectPrivateBotRoutines(w, r, botID) {
		return
	}
	routineID := r.PathValue("routineId")
	if r.Body == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	var patch hub.RoutinePatch
	dec := json.NewDecoder(bytes.NewReader(rawBody))
	if isRoutineScoped {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(&patch); err != nil {
		if isRoutineScoped && strings.HasPrefix(err.Error(), "json: unknown field ") {
			writeForbidden(w, "routine_patch_forbidden", "routine task tokens may only toggle the enabled field of same-bot routines")
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if isRoutineScoped {
		var trailing any
		if err := dec.Decode(&trailing); err != io.EOF {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
		var rawFields map[string]json.RawMessage
		if err := json.Unmarshal(rawBody, &rawFields); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
		if _, hasEnabled := rawFields["enabled"]; !hasEnabled || len(rawFields) != 1 || !patch.IsEnabledOnly() {
			writeForbidden(w, "routine_patch_forbidden", "routine task tokens may only toggle the enabled field of same-bot routines")
			return
		}
	}
	if p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		if targetBot, ok := s.hub.GetBot(botID); ok {
			targetName := cmp.Or(strings.TrimSpace(targetBot.Name), botID)
			if !s.requireCrossBotApproval(w, r, p, botID, "update_routine", fmt.Sprintf("Update routine on %q", targetName), fmt.Sprintf("Bot %q requests permission to update routine %q on bot %q.", p.BotID, routineID, targetName), map[string]any{"routineId": routineID}, true) {
				return
			}
		}
	}
	saved, err := s.hub.UpdateRoutine(botID, routineID, patch)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	dto := s.buildRoutineDTO(botID, saved, s.routineStatusMap(botID))
	writeJSON(w, http.StatusOK, dto)
}
func (s *HTTPServer) handleDeleteRoutine(w http.ResponseWriter, r *http.Request) {
	if !ensureCoordinatorScoped(w, r, "deleting routines") {
		return
	}
	botID := r.PathValue("id")
	if s.rejectPrivateBotRoutines(w, r, botID) {
		return
	}
	routineID := r.PathValue("routineId")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		if targetBot, ok := s.hub.GetBot(botID); ok {
			targetName := cmp.Or(strings.TrimSpace(targetBot.Name), botID)
			if !s.requireCrossBotApproval(w, r, p, botID, "delete_routine", fmt.Sprintf("Delete routine on %q", targetName), fmt.Sprintf("Bot %q requests permission to delete routine %q on bot %q.", p.BotID, routineID, targetName), map[string]any{"routineId": routineID}, false) {
				return
			}
		}
	}
	if err := s.hub.DeleteRoutine(botID, routineID); err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handleAckRoutineError(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if s.rejectPrivateBotRoutines(w, r, botID) {
		return
	}
	routineID := r.PathValue("routineId")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		if targetBot, ok := s.hub.GetBot(botID); ok {
			targetName := cmp.Or(strings.TrimSpace(targetBot.Name), botID)
			if !s.requireCrossBotApproval(w, r, p, botID, "ack_routine_error", fmt.Sprintf("Acknowledge routine error on %q", targetName), fmt.Sprintf("Bot %q requests permission to update routine error state for %q on bot %q.", p.BotID, routineID, targetName), map[string]any{"routineId": routineID}, true) {
				return
			}
		}
	}
	var body struct {
		Clear bool `json:"clear"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)
	}
	if body.Clear {
		if err := s.hub.ClearRoutineErrorAck(botID, routineID); err != nil {
			writeHubErr(w, err)
			return
		}
	} else {
		if _, err := s.hub.AckRoutineError(botID, routineID); err != nil {
			writeHubErr(w, err)
			return
		}
	}
	list, err := s.hub.ListRoutines(botID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	rt := s.routineStatusMap(botID)
	for _, sc := range list {
		if sc.EffectiveID() == routineID {
			writeJSON(w, http.StatusOK, s.buildRoutineDTO(botID, sc, rt))
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handleAckAllRoutineErrors(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if s.rejectPrivateBotRoutines(w, r, botID) {
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		if targetBot, ok := s.hub.GetBot(botID); ok {
			targetName := cmp.Or(strings.TrimSpace(targetBot.Name), botID)
			if !s.requireCrossBotApproval(w, r, p, botID, "ack_routine_error", fmt.Sprintf("Acknowledge routine errors on %q", targetName), fmt.Sprintf("Bot %q requests permission to acknowledge routine errors on bot %q.", p.BotID, targetName), nil, true) {
				return
			}
		}
	}
	acked, err := s.hub.AckAllRoutineErrors(botID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	list, err := s.hub.ListRoutines(botID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	rt, out := s.routineStatusMap(botID), make([]routineDTO, 0, len(list))
	for _, sc := range list {
		out = append(out, s.buildRoutineDTO(botID, sc, rt))
	}
	writeJSON(w, http.StatusOK, map[string]any{"acked": acked, "routines": out})
}
func (s *HTTPServer) handleRunRoutine(w http.ResponseWriter, r *http.Request) {
	if !ensureCoordinatorScoped(w, r, "running routines") {
		return
	}
	botID := r.PathValue("id")
	if s.rejectPrivateBotRoutines(w, r, botID) {
		return
	}
	sched := s.scheduler()
	if sched == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "scheduler is not running"})
		return
	}
	routineID := r.PathValue("routineId")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		if targetBot, ok := s.hub.GetBot(botID); ok {
			targetName := cmp.Or(strings.TrimSpace(targetBot.Name), botID)
			if !s.requireCrossBotApproval(w, r, p, botID, "run_routine", fmt.Sprintf("Run routine on %q", targetName), fmt.Sprintf("Bot %q requests permission to trigger routine %q on bot %q.", p.BotID, routineID, targetName), map[string]any{"routineId": routineID}, true) {
				return
			}
		}
	}
	if s.maybeForwardRoutineRun(w, r, botID, routineID) {
		return
	}
	if r.URL.Query().Get("async") == "1" {
		if as, ok := sched.(asyncRoutineScheduler); ok {
			if err := as.StartRunNowAsync(s.hub.TurnContext(), botID, routineID); err != nil {
				if errors.Is(err, hub.ErrHubClosed) {
					writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
					return
				}
				writeHubErr(w, err)
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]any{"started": true, "botId": botID, "routineId": routineID})
			return
		}
		list, err := s.hub.ListRoutines(botID)
		if err != nil {
			writeHubErr(w, err)
			return
		}
		found := false
		for _, sc := range list {
			if sc.EffectiveID() == routineID {
				found = true
				break
			}
		}
		if !found {
			writeHubErr(w, fmt.Errorf("routine %q not found: %w", routineID, hub.ErrRoutineNotFound))
			return
		}
		if rt := sched.Status(botID); rt[routineID].Running {
			writeHubErr(w, scheduler.ErrRoutineAlreadyRunning)
			return
		}
		if !s.hub.GoBackground(func() { _, _ = sched.RunNow(s.hub.TurnContext(), botID, routineID) }) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": hub.ErrHubClosed.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"started": true, "botId": botID, "routineId": routineID})
		return
	}
	run, err, disconnected := runDetached(s.hub, r.Context(), s.hub.TurnContext(), func(ctx context.Context) (*state.RoutineRun, error) { return sched.RunNow(ctx, botID, routineID) })
	if disconnected {
		return
	}
	if err != nil {
		if errors.Is(err, hub.ErrBotNotFound) || errors.Is(err, hub.ErrRoutineNotFound) || errors.Is(err, scheduler.ErrRoutineAlreadyRunning) {
			writeHubErr(w, err)
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "run": run})
		return
	}
	writeJSON(w, http.StatusOK, run)
}
func (s *HTTPServer) handleListRoutineRuns(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot routine runs are private"})
		return
	}
	q, limit := r.URL.Query(), 20
	if raw := q.Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	runs, err := s.hub.ListRoutineRuns(botID, q.Get("routineId"), limit)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}
func (s *HTTPServer) handleRoutineWebhook(w http.ResponseWriter, r *http.Request) {
	sched := s.scheduler()
	if sched == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "scheduler is not running"})
		return
	}
	botID, routineID := r.PathValue("id"), r.PathValue("routineId")
	list, err := s.hub.ListRoutines(botID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	var target *config.ScheduleConfig
	for i := range list {
		if list[i].EffectiveID() == routineID {
			sc := list[i]
			target = &sc
			break
		}
	}
	if target == nil {
		writeHubErr(w, fmt.Errorf("routine %q not found: %w", routineID, hub.ErrRoutineNotFound))
		return
	}
	if !target.IsEnabled() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "routine is disabled"})
		return
	}
	if !target.WebhookTrigger {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "webhook trigger is not enabled for this routine"})
		return
	}
	expectedSecret := strings.TrimSpace(target.WebhookSecret)
	if expectedSecret == "" {
		expectedSecret = s.webhookSecret()
	}
	if expectedSecret == "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "webhook secret must be configured before accepting routine webhook requests", "code": "webhook_secret_required"})
		return
	}
	got := r.Header.Get("X-Webhook-Secret")
	if got == "" {
		got = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(expectedSecret)) != 1 {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid webhook secret"})
		return
	}
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "failed to read webhook payload"})
		return
	}
	payloadText := ""
	if trimmed := bytes.TrimSpace(rawBody); len(trimmed) > 0 {
		var formatted bytes.Buffer
		if json.Indent(&formatted, trimmed, "", "  ") == nil {
			payloadText = "```json\n" + formatted.String() + "\n```"
		} else {
			payloadText = string(trimmed)
		}
	}
	if target.IsHardPinnedHost() && s.hub != nil {
		isLocal, isOnline, canonicalID, displayName := s.hub.ResolveRoutineTargetDeviceInfo(r.Context(), target.TargetDevice)
		if !isLocal && !isOnline {
			targetLabel := cmp.Or(strings.TrimSpace(displayName), canonicalID, strings.TrimSpace(target.TargetDevice))
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("target device %q is offline or unavailable", targetLabel), "code": "target_device_offline", "targetDevice": canonicalID})
			return
		}
	}
	if r.URL.Query().Get("async") == "1" {
		if as, ok := sched.(asyncRoutineScheduler); ok {
			if err := as.StartWebhookAsync(s.hub.TurnContext(), botID, routineID, payloadText); err != nil {
				if errors.Is(err, hub.ErrHubClosed) {
					writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
					return
				}
				writeHubErr(w, err)
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]any{"started": true, "botId": botID, "routineId": routineID})
			return
		}
		if rt := sched.Status(botID); rt[routineID].Running {
			writeHubErr(w, scheduler.ErrRoutineAlreadyRunning)
			return
		}
		if !s.hub.GoBackground(func() {
			_, _ = sched.TriggerWebhook(s.hub.TurnContext(), botID, routineID, payloadText)
		}) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": hub.ErrHubClosed.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"started": true, "botId": botID, "routineId": routineID})
		return
	}
	run, err, disconnected := runDetached(s.hub, r.Context(), s.hub.TurnContext(), func(ctx context.Context) (*state.RoutineRun, error) {
		return sched.TriggerWebhook(ctx, botID, routineID, payloadText)
	})
	if disconnected {
		return
	}
	if err != nil {
		if errors.Is(err, hub.ErrBotNotFound) || errors.Is(err, hub.ErrRoutineNotFound) || errors.Is(err, scheduler.ErrRoutineAlreadyRunning) {
			writeHubErr(w, err)
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "run": run})
		return
	}
	writeJSON(w, http.StatusOK, run)
}
func (s *HTTPServer) handleRoutinePreflight(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if s.rejectPrivateBotRoutines(w, r, botID) {
		return
	}
	routineID := r.PathValue("routineId")
	res, err := s.hub.PreflightRoutine(botID, routineID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) maybeForwardRoutineRun(w http.ResponseWriter, r *http.Request, botID, routineID string) bool {
	if s == nil || s.hub == nil || isPeerForwardedRequest(r) {
		return false
	}
	list, err := s.hub.ListRoutines(botID)
	if err != nil {
		return false
	}
	var spec *config.ScheduleConfig
	for i := range list {
		if list[i].EffectiveID() == routineID {
			sc := list[i]
			spec = &sc
			break
		}
	}
	if spec == nil {
		return false
	}
	if wk := strings.TrimSpace(spec.WorkloadKey); wk != "" {
		if lease, isLocal, ok := s.hub.ResolveWorkloadOwner(r.Context(), wk); ok {
			if isLocal {
				return false
			}
			if peer, found := s.findPeerHost(lease.OwnerHostID); found {
				return s.forwardRoutineRunToPeer(w, r, peer, lease.OwnerHostID, botID, routineID, config.RoutineFailoverAuto)
			}
			log.Printf("[routine-route] workload owner peer not found bot=%s routine=%s workload=%s owner=%s; falling back locally", botID, routineID, wk, lease.OwnerHostID)
			return false
		}
	}
	targetDev := strings.TrimSpace(spec.TargetDevice)
	if targetDev == "" || strings.EqualFold(targetDev, "auto") {
		return false
	}
	isLocal, _, canonicalID := s.hub.ResolveRoutineTargetDevice(r.Context(), targetDev)
	if isLocal {
		return false
	}
	peer, ok := s.findPeerHost(canonicalID)
	if !ok {
		peer, ok = s.findPeerHost(targetDev)
	}
	if !ok {
		if spec.EffectiveFailoverPolicy() != config.RoutineFailoverAuto {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("target device %q is offline or unavailable", canonicalID), "code": "target_device_offline", "targetDevice": canonicalID})
			return true
		}
		log.Printf("[routine-route] target device peer not found bot=%s routine=%s target=%s canonical=%s; failover=auto falling back locally", botID, routineID, targetDev, canonicalID)
		return false
	}
	return s.forwardRoutineRunToPeer(w, r, peer, canonicalID, botID, routineID, spec.EffectiveFailoverPolicy())
}
func (s *HTTPServer) forwardRoutineRunToPeer(w http.ResponseWriter, r *http.Request, peer config.SyncPeerConfig, canonicalID, botID, routineID, failoverPolicy string) bool {
	asyncMode := r.URL.Query().Get("async") == "1"
	timeout := 10 * time.Minute
	if asyncMode {
		timeout = 12 * time.Second
	}
	fctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	cli, base, tok, cleanup, err := s.dialPeerHTTP(fctx, peer, timeout)
	if err != nil {
		if failoverPolicy != config.RoutineFailoverAuto {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("target device %q is offline: %v", canonicalID, err), "code": "target_device_offline", "targetDevice": canonicalID})
			return true
		}
		log.Printf("[routine-route] dial failed bot=%s routine=%s target=%s failover=%s: %v; falling back locally", botID, routineID, canonicalID, failoverPolicy, err)
		return false
	}
	defer cleanup()
	endpoint := base + "/api/bots/" + url.PathEscape(botID) + "/routines/" + url.PathEscape(routineID) + "/run"
	if asyncMode {
		endpoint += "?async=1"
	}
	req, err := http.NewRequestWithContext(fctx, http.MethodPost, endpoint, nil)
	if err != nil {
		log.Printf("[routine-route] build request failed bot=%s routine=%s target=%s: %v; falling back locally", botID, routineID, canonicalID, err)
		return false
	}
	req.Header.Set(headerPeerForwarded, "1")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := cli.Do(req)
	if err != nil {
		if failoverPolicy != config.RoutineFailoverAuto {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("target device %q unreachable: %v", canonicalID, err), "code": "target_device_offline", "targetDevice": canonicalID})
			return true
		}
		log.Printf("[routine-route] forward failed bot=%s routine=%s target=%s failover=%s: %v; falling back locally", botID, routineID, canonicalID, failoverPolicy, err)
		return false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if isUpstreamAuthStatus(resp.StatusCode) {
		writePeerUnauthorizedJSON(w, fmt.Sprintf("target device %q rejected routine request (http %d)", canonicalID, resp.StatusCode))
		return true
	}
	if ct := strings.TrimSpace(resp.Header.Get("Content-Type")); ct != "" {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(mapUpstreamStatusForClient(resp.StatusCode))
	_, _ = w.Write(body)
	return true
}

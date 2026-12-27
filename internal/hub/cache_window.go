package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const maxConcurrentCacheProbes = 2

var ErrTooManyActiveProbes = errors.New("too many active cache probes running")

type activeHubProbe struct {
	cancel  context.CancelFunc
	done    chan struct{}
	deleted atomic.Bool
	harness string
}
type CacheProbeJob struct {
	ProfileKey    string `json:"profileKey"`
	Harness       string `json:"harness"`
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	Phase         string `json:"phase"`
	Step          int    `json:"step"`
	LowerBoundSec int    `json:"lowerBoundSec"`
	UpperBoundSec int    `json:"upperBoundSec"`
	StartedAt     string `json:"startedAt"`
	Message       string `json:"message,omitempty"`
	Error         string `json:"error,omitempty"`
}
type CacheWindowsResponse struct {
	Profiles     []state.CacheWindowProfile `json:"profiles"`
	ActiveProbes []CacheProbeJob            `json:"activeProbes"`
}
type StartCacheProbeRequest struct {
	Harness            string `json:"harness"`
	Provider           string `json:"provider,omitempty"`
	Model              string `json:"model"`
	BotID              string `json:"botId,omitempty"`
	ForceDeterministic bool   `json:"forceDeterministic,omitempty"`
}
type probeRunMeta struct {
	mu                    sync.Mutex
	harnessKind, rawModel string
	botEnv, sessionDirs   map[string]string
	sessionIDs            map[string]struct{}
	extraDirs             []string
}

func (m *probeRunMeta) cleanup(runner harness.Harness) {
	m.mu.Lock()
	dirs := make([]string, 0, len(m.sessionDirs)+len(m.extraDirs))
	for _, d := range m.sessionDirs {
		if d != "" {
			dirs = append(dirs, d)
		}
	}
	dirs, m.sessionDirs, m.extraDirs = append(dirs, m.extraDirs...), make(map[string]string), nil
	sids := make([]string, 0, len(m.sessionIDs))
	for sid := range m.sessionIDs {
		if sid != "" {
			sids = append(sids, sid)
		}
	}
	m.sessionIDs = make(map[string]struct{})
	m.mu.Unlock()
	if cleaner, ok := runner.(harness.SessionCleaner); ok && len(sids) > 0 {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, sid := range sids {
			_ = cleaner.CleanupSession(cleanCtx, sid)
		}
	}
	for _, dir := range dirs {
		_ = os.RemoveAll(dir)
	}
}

type hubProbeRunner struct {
	hub  *Hub
	mu   sync.Mutex
	meta map[string]*probeRunMeta
}

func newHubProbeRunner(h *Hub) *hubProbeRunner {
	return &hubProbeRunner{hub: h, meta: make(map[string]*probeRunMeta)}
}
func (r *hubProbeRunner) registerRun(profileKey string, meta *probeRunMeta) {
	r.mu.Lock()
	r.meta[profileKey] = meta
	r.mu.Unlock()
}
func (r *hubProbeRunner) unregisterRun(profileKey string, expected *probeRunMeta) bool {
	r.mu.Lock()
	removed := false
	if cur, ok := r.meta[profileKey]; ok && cur == expected {
		delete(r.meta, profileKey)
		removed = true
	}
	r.mu.Unlock()
	return removed
}
func (r *hubProbeRunner) getRun(profileKey string) *probeRunMeta {
	r.mu.Lock()
	m := r.meta[profileKey]
	r.mu.Unlock()
	return m
}
func (r *hubProbeRunner) RunProbeTurn(ctx context.Context, in cachewindow.ProbeTurnInput) (cachewindow.ProbeTurnOutput, error) {
	runner, err := r.hub.registry.Get(in.Target.Harness)
	if err != nil {
		return cachewindow.ProbeTurnOutput{}, err
	}
	meta := r.getRun(in.Target.Key())
	var workDir string
	var isFollowUp = strings.TrimSpace(in.SessionID) != ""
	var createdTempDir bool
	var rawModel = in.Target.Model
	var envCopy map[string]string
	zzSet(rawModel == "default", &rawModel, "")
	if meta != nil {
		meta.mu.Lock()
		if rawModel = meta.rawModel; len(meta.botEnv) > 0 {
			envCopy = make(map[string]string, len(meta.botEnv))
			for k, v := range meta.botEnv {
				envCopy[k] = v
			}
		}
		if isFollowUp {
			workDir = meta.sessionDirs[in.SessionID]
		}
		meta.mu.Unlock()
	}
	if workDir == "" {
		dir, mkErr := os.MkdirTemp("", "pebble-cache-probe-*")
		if mkErr != nil {
			return cachewindow.ProbeTurnOutput{}, fmt.Errorf("create probe workspace: %w", mkErr)
		}
		workDir, createdTempDir = dir, true
	}
	cleanupOnExit := func() {
		if createdTempDir && workDir != "" {
			_ = os.RemoveAll(workDir)
		}
	}
	bot := config.BotConfig{ID: "cache-probe", Name: "Cache Probe", Workspace: workDir, Harness: in.Target.Harness, Model: rawModel, PermissionMode: config.PermissionModePlan, TimeoutSec: 120, Env: envCopy}
	res, err := runner.RunTurn(ctx, harness.RunOptions{Bot: bot, Prompt: in.Prompt, SessionID: in.SessionID, NoPool: true, ProbeMode: true, PermissionMode: config.PermissionModePlan})
	if err != nil {
		if isFollowUp {
			r.releaseSession(runner, meta, in.SessionID)
		} else if res != nil && strings.TrimSpace(res.SessionID) != "" {
			r.releaseSession(runner, meta, res.SessionID)
		}
		cleanupOnExit()
		return cachewindow.ProbeTurnOutput{}, err
	}
	sessID := strings.TrimSpace(res.SessionID)
	zzSet(sessID == "", &sessID, strings.TrimSpace(in.SessionID))
	if !isFollowUp {
		if meta != nil && sessID != "" {
			meta.mu.Lock()
			meta.sessionDirs[sessID], meta.sessionIDs[sessID] = workDir, struct{}{}
			meta.mu.Unlock()
			createdTempDir = false
		} else if meta != nil && createdTempDir {
			meta.mu.Lock()
			meta.extraDirs = append(meta.extraDirs, workDir)
			meta.mu.Unlock()
			createdTempDir = false
		}
	} else {
		r.releaseSession(runner, meta, sessID)
		if sessID != in.SessionID {
			r.releaseSession(runner, meta, in.SessionID)
		}
		cleanupOnExit()
	}
	totalInput, cacheRead, cacheWrite, exact := res.Usage.FirstStepTelemetry()
	telemetryPresent := exact && (cacheRead > 0 || cacheWrite > 0 || (totalInput > 0 && harnessSupportsCacheTelemetry(in.Target.Harness)))
	return cachewindow.ProbeTurnOutput{SessionID: sessID, TotalInputTokens: totalInput, CacheReadTokens: cacheRead, CacheWriteTokens: cacheWrite, TelemetryPresent: telemetryPresent, AggregatedOnly: !exact}, nil
}
func (r *hubProbeRunner) releaseSession(runner harness.Harness, meta *probeRunMeta, sessionID string) {
	if sessionID = strings.TrimSpace(sessionID); sessionID == "" {
		return
	}
	var dir string
	if meta != nil {
		meta.mu.Lock()
		dir = meta.sessionDirs[sessionID]
		delete(meta.sessionDirs, sessionID)
		delete(meta.sessionIDs, sessionID)
		meta.mu.Unlock()
	}
	if cleaner, ok := runner.(harness.SessionCleaner); ok {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = cleaner.CleanupSession(cleanCtx, sessionID)
		cancel()
	}
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}
func (h *Hub) setNowFunc(fn func() time.Time) {
	if h == nil {
		return
	}
	if fn == nil {
		h.nowFunc.Store(nil)
		return
	}
	h.nowFunc.Store(&fn)
}
func (h *Hub) now() time.Time {
	if h != nil {
		if fn := h.nowFunc.Load(); fn != nil && *fn != nil {
			return (*fn)()
		}
	}
	return time.Now()
}
func (h *Hub) ContextStats(botID string, days, limit int) (*state.ContextStatsSummary, error) {
	zzSet(days <= 0, &days, 30)
	zzSet(limit <= 0, &limit, 20)
	botID = strings.TrimSpace(botID)
	platText := config.PlatformInstructionsText()
	platChars := utf8.RuneCountInString(platText)
	platEstTokens := estimateTextTokens(platText)
	if h.store == nil {
		return &state.ContextStatsSummary{Days: days, BotID: botID, PlatformPromptChars: platChars, PlatformPromptEstTokens: platEstTokens, HarnessEvaluations: []state.HarnessCacheEval{}, RecentRotations: []state.ContextRotationRecord{}}, nil
	}
	res, err := h.store.GetContextStats(botID, days, limit)
	if err != nil {
		return nil, err
	}
	res.PlatformPromptChars, res.PlatformPromptEstTokens = platChars, platEstTokens
	return res, nil
}
func (h *Hub) ListCacheWindows() (CacheWindowsResponse, error) {
	resp := CacheWindowsResponse{Profiles: []state.CacheWindowProfile{}, ActiveProbes: []CacheProbeJob{}}
	if h.store != nil {
		profiles, err := h.store.ListCacheWindowProfiles()
		if err != nil {
			return resp, err
		}
		if profiles != nil {
			resp.Profiles = profiles
		}
	}
	h.probeJobsMu.Lock()
	for _, job := range h.probeJobs {
		resp.ActiveProbes = append(resp.ActiveProbes, job)
	}
	h.probeJobsMu.Unlock()
	sort.Slice(resp.ActiveProbes, func(i, j int) bool {
		return resp.ActiveProbes[i].ProfileKey < resp.ActiveProbes[j].ProfileKey
	})
	return resp, nil
}
func (h *Hub) StartCacheWindowProbe(req StartCacheProbeRequest) (CacheProbeJob, error) {
	harnessKind, provider, rawModel, botID := strings.TrimSpace(req.Harness), strings.TrimSpace(req.Provider), strings.TrimSpace(req.Model), strings.TrimSpace(req.BotID)
	var botEnv map[string]string
	if botID != "" {
		bot, ok := h.GetBot(botID)
		if !ok {
			return CacheProbeJob{}, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
		harnessKind, rawModel = cmp.Or(harnessKind, bot.Harness), cmp.Or(rawModel, bot.Model)
		if len(bot.Env) > 0 {
			botEnv = make(map[string]string, len(bot.Env))
			for k, v := range bot.Env {
				botEnv[k] = v
			}
		}
	}
	if harnessKind == "" {
		return CacheProbeJob{}, errors.New("harness is required")
	}
	runner, err := h.registry.Get(harnessKind)
	if err != nil {
		return CacheProbeJob{}, err
	}
	if err := config.ValidateModelID(rawModel); err != nil {
		return CacheProbeJob{}, err
	}
	if rawModel == "" {
		h.lanesMu.RLock()
		if h.cfg != nil {
			rawModel = h.cfg.DefaultModelFor(harnessKind)
		}
		h.lanesMu.RUnlock()
	}
	if provider == "" {
		if derived := harness.ProviderFromEnv(harnessKind, botEnv); derived != "" {
			provider = derived
		}
	}
	target := cachewindow.NormalizeTarget(harnessKind, provider, "", rawModel)
	profileKey, execModel, startedAt := target.Key(), resolveProbeModelArg(target.Harness, provider, rawModel), h.now().UTC().Format(time.RFC3339)
	initialJob := CacheProbeJob{ProfileKey: profileKey, Harness: target.Harness, Provider: target.Provider, Model: target.Model, Phase: "smoke", Step: 0, StartedAt: startedAt, Message: "starting probe"}
	h.closeMu.Lock()
	if h.closed || h.bgCtx == nil {
		h.closeMu.Unlock()
		return CacheProbeJob{}, errors.New("hub is shutting down")
	}
	bgCtx := h.bgCtx
	h.probeJobsMu.Lock()
	if _, exists := h.probeJobs[profileKey]; exists {
		h.probeJobsMu.Unlock()
		h.closeMu.Unlock()
		return CacheProbeJob{}, cachewindow.ErrProbeAlreadyRunning
	}
	if len(h.probeJobs) >= maxConcurrentCacheProbes {
		h.probeJobsMu.Unlock()
		h.closeMu.Unlock()
		return CacheProbeJob{}, ErrTooManyActiveProbes
	}
	probeCtx, probeCancel := context.WithCancel(bgCtx)
	runHandle := &activeHubProbe{cancel: probeCancel, done: make(chan struct{}), harness: target.Harness}
	if h.probeJobs[profileKey] = initialJob; h.probeRuns == nil {
		h.probeRuns = make(map[string]*activeHubProbe)
	}
	h.probeRuns[profileKey] = runHandle
	h.probeJobsMu.Unlock()
	h.activeEphemeralMu.Lock()
	h.activeEphemeral[target.Harness]++
	h.activeEphemeralMu.Unlock()
	h.bgWG.Add(1)
	h.closeMu.Unlock()
	meta := &probeRunMeta{harnessKind: target.Harness, rawModel: execModel, botEnv: botEnv, sessionDirs: make(map[string]string), sessionIDs: make(map[string]struct{})}
	h.probeRunner.registerRun(profileKey, meta)
	var opts cachewindow.ProbeOptions
	if h.probeOptsOverride != nil {
		opts = h.probeOptsOverride()
	}
	if req.ForceDeterministic {
		opts.ForceDeterministic = true
	}
	var savedObsMu sync.Mutex
	var savedObs int
	opts.OnProgress = func(prog cachewindow.ProbeProgress) {
		if runHandle.deleted.Load() {
			return
		}
		if prog.LatestObservation != nil && h.store != nil {
			h.appendProbeObservation(target, *prog.LatestObservation)
			savedObsMu.Lock()
			savedObs++
			savedObsMu.Unlock()
		}
		phase := mapProbePhase(prog.Phase)
		if isTerminalProbePhase(phase) {
			return
		}
		job := CacheProbeJob{ProfileKey: profileKey, Harness: target.Harness, Provider: target.Provider, Model: target.Model, Phase: phase, Step: prog.Step, LowerBoundSec: prog.LowerBoundSec, UpperBoundSec: prog.UpperBoundSec, StartedAt: startedAt, Message: prog.Message}
		h.probeJobsMu.Lock()
		if cur, ok := h.probeRuns[profileKey]; ok && cur == runHandle {
			h.probeJobs[profileKey] = job
		}
		h.probeJobsMu.Unlock()
		h.broadcast(Event{Type: "cache_probe_updated", Payload: job})
	}
	h.broadcast(Event{Type: "cache_probe_updated", Payload: initialJob})
	go func() {
		var cleanupOnce sync.Once
		cleanupMeta := func() {
			cleanupOnce.Do(func() {
				h.probeRunner.unregisterRun(profileKey, meta)
				meta.cleanup(runner)
			})
		}
		defer h.bgWG.Done()
		defer close(runHandle.done)
		defer probeCancel()
		defer func() {
			h.activeEphemeralMu.Lock()
			if h.activeEphemeral[target.Harness] > 0 {
				h.activeEphemeral[target.Harness]--
			}
			h.activeEphemeralMu.Unlock()
			h.flushPendingReload(target.Harness)
		}()
		defer cleanupMeta()
		res, runErr := h.cacheProber.StartProbe(probeCtx, target, opts)
		if !runHandle.deleted.Load() && h.store != nil && res != nil {
			savedObsMu.Lock()
			already := savedObs
			savedObsMu.Unlock()
			if len(res.Observations) > already {
				for _, o := range res.Observations[already:] {
					h.appendProbeObservation(target, o)
				}
			}
			if now := h.now().UTC(); res.Profile.Status == cachewindow.StatusUnsupported {
				_ = h.store.UpsertCacheWindowProfile(cacheWindowProfileToState(res.Profile, now))
				h.InvalidateBotStatusCache("")
			} else if len(res.Observations) > 0 {
				h.recomputeAndUpsertProfile(target, runErr == nil && !res.Cancelled, now)
			}
		}
		cleanupMeta()
		h.probeJobsMu.Lock()
		lastJob := h.probeJobs[profileKey]
		if cur, ok := h.probeRuns[profileKey]; ok && cur == runHandle {
			delete(h.probeJobs, profileKey)
			delete(h.probeRuns, profileKey)
		}
		h.probeJobsMu.Unlock()
		finalJob := CacheProbeJob{ProfileKey: profileKey, Harness: target.Harness, Provider: target.Provider, Model: target.Model, Step: lastJob.Step, LowerBoundSec: lastJob.LowerBoundSec, UpperBoundSec: lastJob.UpperBoundSec, StartedAt: startedAt}
		if res != nil {
			if res.Profile.LowerBoundSec > 0 || res.Profile.UpperBoundSec > 0 {
				finalJob.LowerBoundSec, finalJob.UpperBoundSec = res.Profile.LowerBoundSec, res.Profile.UpperBoundSec
			}
		}
		switch {
		case res != nil && res.Cancelled:
			finalJob.Phase, finalJob.Message = "cancelled", "probe cancelled"
		case runErr != nil && errors.Is(runErr, context.Canceled):
			finalJob.Phase, finalJob.Message = "cancelled", "probe cancelled"
		case runErr != nil:
			finalJob.Phase, finalJob.Error, finalJob.Message = "error", runErr.Error(), runErr.Error()
		case res != nil && res.Profile.Status == cachewindow.StatusUnsupported:
			finalJob.Phase, finalJob.Message = "done", "prompt cache unsupported"
		default:
			finalJob.Phase, finalJob.Message = "done", "probe completed"
		}
		h.broadcast(Event{Type: "cache_probe_updated", Payload: finalJob})
	}()
	return initialJob, nil
}
func (h *Hub) CancelCacheWindowProbe(profileKey string) bool {
	if profileKey = strings.TrimSpace(profileKey); profileKey == "" {
		return false
	}
	cancelled := false
	h.probeJobsMu.Lock()
	if run, ok := h.probeRuns[profileKey]; ok {
		run.cancel()
		cancelled = true
	}
	h.probeJobsMu.Unlock()
	zzSet(h.cacheProber != nil && h.cacheProber.CancelProbe(profileKey), &cancelled, true)
	return cancelled
}
func (h *Hub) cancelAllCacheProbes() {
	h.probeJobsMu.Lock()
	for _, run := range h.probeRuns {
		run.cancel()
	}
	h.probeJobsMu.Unlock()
	if h.cacheProber == nil {
		return
	}
	for _, p := range h.cacheProber.ActiveProbes() {
		h.cacheProber.CancelProbe(p.ProfileKey)
	}
}
func (h *Hub) DeleteCacheWindowProfile(profileKey string) error {
	if profileKey = strings.TrimSpace(profileKey); profileKey == "" {
		return errors.New("profileKey is required")
	}
	var waitDone chan struct{}
	h.probeJobsMu.Lock()
	if run, ok := h.probeRuns[profileKey]; ok {
		run.deleted.Store(true)
		run.cancel()
		waitDone = run.done
	}
	h.probeJobsMu.Unlock()
	if h.cacheProber != nil {
		h.cacheProber.CancelProbe(profileKey)
	}
	if waitDone != nil {
		select {
		case <-waitDone:
		case <-time.After(5 * time.Second):
		}
	}
	if h.store == nil {
		return nil
	}
	err := h.store.DeleteCacheWindowProfile(profileKey)
	if err == nil {
		h.InvalidateBotStatusCache("")
	}
	return err
}
func (h *Hub) appendProbeObservation(target cachewindow.Target, o cachewindow.Observation) {
	if h.store == nil {
		return
	}
	ts := o.ObservedAt
	if ts.IsZero() {
		ts = h.now().UTC()
	}
	_, _ = h.store.AppendCacheWindowObservation(state.CacheWindowObservation{ProfileKey: target.Key(), Harness: target.Harness, Provider: target.Provider, Model: target.Model, Source: cachewindow.SourceProbe, IdleSec: o.IdleSec, Hit: o.Hit, ContextTokens: o.ContextTokens, CacheReadTokens: o.CacheReadTokens, CacheWriteTokens: o.CacheWriteTokens, CreatedAt: ts.UTC().Format(time.RFC3339Nano)})
}
func (h *Hub) shouldExploreCacheWindow(profileKey string, prof cachewindow.Profile) bool {
	if profileKey == "" || prof.Status == cachewindow.StatusProbed || prof.Status == cachewindow.StatusUnsupported || prof.UpperBoundSec > 0 {
		return false
	}
	h.cacheExploreMu.Lock()
	defer h.cacheExploreMu.Unlock()
	if h.cacheExploreCounts == nil {
		h.cacheExploreCounts = make(map[string]int)
	}
	h.cacheExploreCounts[profileKey]++
	return h.cacheExploreCounts[profileKey]%cachewindow.ExplorationCadence == 0
}
func (h *Hub) hasActiveBotSubtasks(botID string) bool {
	if h == nil || botID == "" {
		return false
	}
	h.tasksMu.Lock()
	defer h.tasksMu.Unlock()
	for _, st := range h.tasks {
		if st != nil && st.run != nil && st.run.botID == botID {
			return true
		}
	}
	return false
}
func (h *Hub) indexSessionTurnsAsync(botID, sessionID string) {
	if h == nil || h.memory == nil || !h.memory.EmbeddingReady() {
		return
	}
	botID, sessionID = strings.TrimSpace(botID), strings.TrimSpace(sessionID)
	if botID == "" || sessionID == "" {
		return
	}
	h.closeMu.Lock()
	if h.closed || h.bgCtx == nil {
		h.closeMu.Unlock()
		return
	}
	baseCtx := h.bgCtx
	h.bgWG.Add(1)
	h.closeMu.Unlock()
	go func() {
		defer h.bgWG.Done()
		idxCtx, cancel := context.WithTimeout(baseCtx, 60*time.Second)
		defer cancel()
		_, _ = h.memory.IndexSessionTurns(idxCtx, botID, sessionID, 32)
	}()
}
func (h *Hub) recordPassiveCacheObservation(botID, sessionID string, target cachewindow.Target, idleSec int, hit bool, contextTokens, cacheRead, cacheWrite int, rotateDecision string) {
	if h.store == nil {
		return
	}
	now := h.now().UTC()
	if _, err := h.store.AppendCacheWindowObservation(state.CacheWindowObservation{ProfileKey: target.Key(), BotID: botID, SessionID: sessionID, Harness: target.Harness, Provider: target.Provider, Model: target.Model, Source: cachewindow.SourcePassive, IdleSec: idleSec, Hit: hit, ContextTokens: contextTokens, CacheReadTokens: cacheRead, CacheWriteTokens: cacheWrite, RotateDecision: rotateDecision, CreatedAt: now.Format(time.RFC3339Nano)}); err != nil {
		return
	}
	h.recomputeAndUpsertProfile(target, false, now)
}
func (h *Hub) recomputeAndUpsertProfile(target cachewindow.Target, markProbed bool, now time.Time) {
	if h.store == nil {
		return
	}
	rows, err := h.store.ListCacheWindowObservations(target.Key(), 0)
	if err != nil {
		return
	}
	obs := make([]cachewindow.Observation, 0, len(rows))
	for _, row := range rows {
		obs = append(obs, stateObsToCacheWindow(row))
	}
	prof := cachewindow.RecomputeProfileForTarget(target, obs, now)
	if markProbed && prof.Status != cachewindow.StatusUnsupported && prof.LowerBoundSec > 0 {
		if prof.Status = cachewindow.StatusProbed; prof.LastProbedAt.IsZero() {
			prof.LastProbedAt = now
		}
	}
	_ = h.store.UpsertCacheWindowProfile(cacheWindowProfileToState(prof, now))
	h.InvalidateBotStatusCache("")
}
func (h *Hub) recomputeAllCacheWindowProfiles() {
	if h == nil || h.store == nil {
		return
	}
	profiles, err := h.store.ListCacheWindowProfiles()
	if err != nil || len(profiles) == 0 {
		return
	}
	now := h.now().UTC()
	updatedAny := false
	for _, sp := range profiles {
		target := cachewindow.NormalizeTarget(sp.Harness, sp.Provider, sp.Model, "")
		if target.Key() == "" {
			continue
		}
		rows, err := h.store.ListCacheWindowObservations(sp.ProfileKey, 0)
		if err != nil || len(rows) == 0 {
			continue
		}
		obs := make([]cachewindow.Observation, 0, len(rows))
		for _, row := range rows {
			obs = append(obs, stateObsToCacheWindow(row))
		}
		prof := cachewindow.RecomputeProfileForTarget(target, obs, now)
		prof.Key = sp.ProfileKey
		if sp.Status == cachewindow.StatusProbed && prof.Status != cachewindow.StatusUnsupported && prof.LowerBoundSec > 0 {
			prof.Status = cachewindow.StatusProbed
			if prof.LastProbedAt.IsZero() && strings.TrimSpace(sp.LastProbedAt) != "" {
				if ts, ok := parseTimestamp(sp.LastProbedAt); ok {
					prof.LastProbedAt = ts
				}
			}
		}
		next := cacheWindowProfileToState(prof, now)
		if next.Status == sp.Status &&
			next.LowerBoundSec == sp.LowerBoundSec &&
			next.UpperBoundSec == sp.UpperBoundSec &&
			next.EstimatedTTLSec == sp.EstimatedTTLSec &&
			next.SampleCount == sp.SampleCount &&
			math.Abs(next.Confidence-sp.Confidence) < 1e-6 {
			continue
		}
		if err := h.store.UpsertCacheWindowProfile(next); err == nil {
			updatedAny = true
		}
	}
	if updatedAny {
		h.InvalidateBotStatusCache("")
	}
}
func resolveProbeModelArg(harnessKind, provider, rawModel string) string {
	rawModel, provider = strings.TrimSpace(rawModel), strings.TrimSpace(provider)
	if rawModel == "" || strings.EqualFold(rawModel, "default") {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(harnessKind)) {
	case "pi", "opencode":
		if provider != "" && !strings.EqualFold(provider, "default") && !strings.Contains(rawModel, "/") {
			return provider + "/" + rawModel
		}
		if provider != "" && !strings.EqualFold(provider, "default") && !strings.HasPrefix(strings.ToLower(rawModel), strings.ToLower(provider)+"/") {
			return provider + "/" + rawModel
		}
	}
	return rawModel
}
func harnessSupportsCacheTelemetry(harnessKind string) bool {
	switch strings.ToLower(strings.TrimSpace(harnessKind)) {
	case "claude", "pi", "opencode", "codex", "agy", "dsh":
		return true
	default:
		return false
	}
}
func mapProbePhase(phase string) string {
	switch phase {
	case cachewindow.ProbePhaseStarting, cachewindow.ProbePhaseSmoke:
		return "smoke"
	case cachewindow.ProbePhaseBracketing:
		return "bracketing"
	case cachewindow.ProbePhaseBinarySearch:
		return "binary_search"
	case cachewindow.ProbePhaseCompleted, cachewindow.ProbePhaseUnsupported:
		return "done"
	case cachewindow.ProbePhaseCancelled:
		return "cancelled"
	case cachewindow.ProbePhaseFailed:
		return "error"
	default:
		return "smoke"
	}
}
func isTerminalProbePhase(phase string) bool {
	return phase == "done" || phase == "error" || phase == "cancelled"
}
func parseTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}
func stateProfileToCacheWindow(sp state.CacheWindowProfile) cachewindow.Profile {
	p := cachewindow.Profile{Key: sp.ProfileKey, Harness: sp.Harness, Provider: sp.Provider, Model: sp.Model, Status: sp.Status, LowerBoundSec: sp.LowerBoundSec, UpperBoundSec: sp.UpperBoundSec, EstimatedTTLSec: sp.EstimatedTTLSec, Confidence: sp.Confidence, SampleCount: sp.SampleCount}
	if t, ok := parseTimestamp(sp.LastProbedAt); ok {
		p.LastProbedAt = t
	}
	if t, ok := parseTimestamp(sp.LastObservedAt); ok {
		p.LastObservedAt = t
	}
	return p
}
func cacheWindowProfileToState(p cachewindow.Profile, now time.Time) state.CacheWindowProfile {
	sp := state.CacheWindowProfile{ProfileKey: p.Key, Harness: p.Harness, Provider: p.Provider, Model: p.Model, Status: p.Status, LowerBoundSec: p.LowerBoundSec, UpperBoundSec: p.UpperBoundSec, EstimatedTTLSec: p.EstimatedTTLSec, Confidence: p.Confidence, SampleCount: p.SampleCount, UpdatedAt: now.UTC().Format(time.RFC3339)}
	if !p.LastProbedAt.IsZero() {
		sp.LastProbedAt = p.LastProbedAt.UTC().Format(time.RFC3339)
	}
	if !p.LastObservedAt.IsZero() {
		sp.LastObservedAt = p.LastObservedAt.UTC().Format(time.RFC3339)
	}
	return sp
}
func stateObsToCacheWindow(row state.CacheWindowObservation) cachewindow.Observation {
	obs := cachewindow.Observation{Source: row.Source, SessionID: row.SessionID, IdleSec: row.IdleSec, Hit: row.Hit, ContextTokens: row.ContextTokens, CacheReadTokens: row.CacheReadTokens, CacheWriteTokens: row.CacheWriteTokens}
	if t, ok := parseTimestamp(row.CreatedAt); ok {
		obs.ObservedAt = t
	}
	return obs
}

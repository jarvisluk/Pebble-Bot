package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/robfig/cron/v3"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var ErrRoutineAlreadyRunning = errors.New("routine is already running")
var ErrTargetDeviceOffline = errors.New("target device is offline")

type RoutineRuntimeStatus struct {
	Running   bool              `json:"running"`
	NextRunAt string            `json:"nextRunAt,omitempty"`
	LastRun   *state.RoutineRun `json:"lastRun,omitempty"`
}
type scheduledJob struct {
	key, botID  string
	effectiveTZ string
	spec        config.ScheduleConfig
	cancel      context.CancelFunc
	mu          sync.Mutex
	nextAt      time.Time
}

func (j *scheduledJob) setNext(t time.Time) {
	j.mu.Lock()
	j.nextAt = t
	j.mu.Unlock()
}
func (j *scheduledJob) getNext() time.Time {
	j.mu.Lock()
	t := j.nextAt
	j.mu.Unlock()
	return t
}

type Scheduler struct {
	hub                                *hub.Hub
	syncMu                             sync.Mutex
	mu                                 sync.Mutex
	ctx                                context.Context
	jobs                               map[string]*scheduledJob
	dreamJob                           *dreamScheduledJob
	dreamNoticeJob                     *dreamScheduledJob
	active                             map[string]bool
	watchFailState                     map[string]watchFailBackoff
	failureState                       map[string]state.RoutineFailureState
	wakeFoldState                      map[string]routineWakeFoldState
	triageInFlight                     map[string]bool
	lastVetoBlockByJob                 map[string]string
	electionVetoFailState              map[string]electionVetoFailState
	lastChatErrByJob                   map[string]string
	lastFallbackNoticeByJob            map[string]string
	lastOfflineSkipByJob               map[string]string
	triageState                        map[string]routineTriageState
	wg                                 sync.WaitGroup
	probeMu                            sync.Mutex
	primaryProbe                       func(context.Context) bool
	peerProbe                          func(context.Context, string) bool
	tailscaleDial                      func(context.Context, string) (net.Conn, error)
	firstUnreachableAt                 map[string]time.Time
	electionVetoReason                 string
	probeInterval                      time.Duration
	nowFn                              func() time.Time
	standbyGraceStep                   time.Duration
	standbyWaitFn                      func(context.Context, time.Duration) bool
	standbyIslandCheck                 func(context.Context) (bool, string)
	webhookBackoffs, watchFailBackoffs []time.Duration
}

func New(h *hub.Hub) *Scheduler {
	s := &Scheduler{
		hub:                   h,
		jobs:                  make(map[string]*scheduledJob),
		active:                make(map[string]bool),
		watchFailState:        make(map[string]watchFailBackoff),
		failureState:          make(map[string]state.RoutineFailureState),
		wakeFoldState:         make(map[string]routineWakeFoldState),
		triageInFlight:        make(map[string]bool),
		lastVetoBlockByJob:    make(map[string]string),
		electionVetoFailState: make(map[string]electionVetoFailState),
		lastChatErrByJob:      make(map[string]string),
		lastFallbackNoticeByJob: make(map[string]string),
		lastOfflineSkipByJob:  make(map[string]string),
		triageState:           make(map[string]routineTriageState),
		firstUnreachableAt:    make(map[string]time.Time),
		nowFn:                 time.Now,
	}
	if h != nil {
		h.SetRoutineRunNowHook(func(ctx context.Context, botID, routineID string) error {
			return s.StartRunNowAsync(ctx, botID, routineID)
		})
	}
	return s
}
func (s *Scheduler) SetPrimaryProbe(fn func(context.Context) bool) {
	s.probeMu.Lock()
	s.primaryProbe, s.firstUnreachableAt = fn, make(map[string]time.Time)
	s.probeMu.Unlock()
}
func (s *Scheduler) SetPeerProbe(fn func(context.Context, string) bool) {
	s.probeMu.Lock()
	s.peerProbe, s.firstUnreachableAt = fn, make(map[string]time.Time)
	s.probeMu.Unlock()
}
func (s *Scheduler) SetTailscaleDialer(fn func(context.Context, string) (net.Conn, error)) {
	s.probeMu.Lock()
	s.tailscaleDial = fn
	s.probeMu.Unlock()
}
func (s *Scheduler) SetStandbyIslandCheck(fn func(context.Context) (bool, string)) {
	s.probeMu.Lock()
	s.standbyIslandCheck = fn
	s.probeMu.Unlock()
}
func (s *Scheduler) ElectionVetoReason() string {
	s.probeMu.Lock()
	r := s.electionVetoReason
	s.probeMu.Unlock()
	return r
}
func (s *Scheduler) setElectionVeto(reason string) {
	reason = strings.TrimSpace(reason)
	s.probeMu.Lock()
	prev := s.electionVetoReason
	s.electionVetoReason = reason
	s.probeMu.Unlock()
	if reason == "" && prev != "" {
		s.mu.Lock()
		clear(s.lastVetoBlockByJob)
		clear(s.electionVetoFailState)
		delete(s.wakeFoldState, electionVetoWakeKey)
		s.mu.Unlock()
	}
	if s.hub != nil {
		s.hub.SetElectionVetoReason(reason)
	}
	if reason != "" && reason != prev {
		log.Printf("[scheduler] ALERT: local node vetoed from leader election and scheduled routines (%s)", reason)
		if s.hub != nil {
			code, _ := classifyElectionVetoCode(reason)
			s.hub.LogDiag("error", "scheduler", "Local node vetoed from routine leader election", map[string]string{
				"code":   code,
				"reason": stripInternalIDsForSummary(reason),
			})
		}
	} else if reason == "" && prev != "" {
		log.Printf("[scheduler] recovered: local node election veto cleared (was: %s)", prev)
		if s.hub != nil {
			s.hub.LogDiag("info", "scheduler", "Local node routine leader election veto cleared", map[string]string{
				"previousReason": stripInternalIDsForSummary(prev),
			})
		}
	}
}
func (s *Scheduler) currentTime() time.Time {
	s.probeMu.Lock()
	fn := s.nowFn
	s.probeMu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}
func (s *Scheduler) rootCtx() context.Context {
	s.mu.Lock()
	ctx := s.ctx
	s.mu.Unlock()
	if ctx != nil {
		return ctx
	}
	if s.hub != nil {
		return s.hub.TurnContext()
	}
	return context.Background()
}
func (s *Scheduler) effectiveWebhookBackoffs() []time.Duration {
	s.probeMu.Lock()
	b := s.webhookBackoffs
	s.probeMu.Unlock()
	if b != nil {
		return b
	}
	return defaultWebhookRetryBackoff
}
func jobKey(botID, routineID string) string { return botID + "/" + routineID }
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	alreadyRunning := s.ctx != nil && s.ctx.Err() == nil
	s.ctx = ctx
	s.mu.Unlock()
	if !alreadyRunning && ctx != nil {
		s.wg.Add(1)
		go s.runHeartbeatLoop(ctx)
	}
	s.Sync()
}
func (s *Scheduler) Sync() {
	s.syncMu.Lock()
	syncUnlocked := false
	unlockSync := func() {
		if !syncUnlocked {
			syncUnlocked = true
			s.syncMu.Unlock()
		}
	}
	defer unlockSync()
	s.mu.Lock()
	rootCtx := s.ctx
	s.mu.Unlock()
	if rootCtx == nil || rootCtx.Err() != nil {
		return
	}
	type wantEntry struct {
		key         string
		botID       string
		spec        config.ScheduleConfig
		effectiveTZ string
		loc         *time.Location
		hasDaily    bool
		cronSched   cron.Schedule
		hasRunAt    bool
		runAtTarget time.Time
	}
	defaultTZ := s.defaultTimezone()
	bots := s.hub.Bots()
	estCap := 0
	for i := range bots {
		estCap += len(bots[i].Schedules)
	}
	desired := make(map[string]wantEntry, estCap)
	for i := range bots {
		bot := &bots[i]
		for _, sched := range bot.Schedules {
			if !sched.IsEnabled() {
				continue
			}
			hasInterval := sched.EveryMinutes > 0
			hasDaily := parseDailyAt(sched.DailyAt)
			var cronSched cron.Schedule
			hasCron := false
			if strings.TrimSpace(sched.Cron) != "" {
				if cs, err := parseCronCached(sched.Cron); err == nil {
					cronSched = cs
					hasCron = true
				}
			}
			var loc *time.Location
			hasRunAt := false
			var runAtTarget time.Time
			if strings.TrimSpace(sched.RunAt) != "" {
				loc = scheduleLocationWithDefault(sched.Timezone, defaultTZ)
				if target, err := config.ParseRunAt(sched.RunAt, loc); err == nil {
					runAtTarget = target
					hasRunAt = true
				}
			}
			if !hasInterval && !hasDaily && !hasCron && !hasRunAt {
				continue
			}
			effTZ := strings.TrimSpace(sched.Timezone)
			if effTZ == "" {
				effTZ = defaultTZ
			}
			key := jobKey(bot.ID, sched.EffectiveID())
			desired[key] = wantEntry{
				key:         key,
				botID:       bot.ID,
				spec:        sched,
				effectiveTZ: effTZ,
				loc:         loc,
				hasDaily:    hasDaily,
				cronSched:   cronSched,
				hasRunAt:    hasRunAt,
				runAtTarget: runAtTarget,
			}
		}
	}
	memCfg := s.hub.MemoryConfig()
	var toArm []wantEntry
	s.mu.Lock()
	if s.ctx == nil || s.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	for key, job := range s.jobs {
		if want, ok := desired[key]; !ok || !scheduleConfigsEqual(job.spec, want.spec) || job.effectiveTZ != want.effectiveTZ {
			job.cancel()
			delete(s.jobs, key)
			delete(s.watchFailState, key)
			delete(s.wakeFoldState, key)
			delete(s.lastVetoBlockByJob, key)
			delete(s.lastChatErrByJob, key)
			delete(s.lastFallbackNoticeByJob, key)
			delete(s.lastOfflineSkipByJob, key)
			log.Printf("[scheduler] unarmed %s", key)
		}
	}
	for key, want := range desired {
		if _, exists := s.jobs[key]; !exists {
			toArm = append(toArm, want)
		}
	}
	s.mu.Unlock()

	type armedJob struct {
		want         wantEntry
		initInterval time.Time
		initDaily    time.Time
		initCron     time.Time
		initOnce     time.Time
		initNext     time.Time
	}
	var completedOnceToDisable []wantEntry
	var readyToArm []armedJob
	if len(toArm) > 0 {
		now := s.currentTime()
		readyToArm = make([]armedJob, 0, len(toArm))
		for _, want := range toArm {
			initInterval, initDaily, initCron, initOnce, initNext := s.computeNextWithParsed(want.botID, want.spec, now, want.loc, want.hasDaily, want.cronSched, want.hasRunAt, want.runAtTarget)
			if initNext.IsZero() {
				if isPureOneShot(want.spec) {
					completedOnceToDisable = append(completedOnceToDisable, want)
				}
				continue
			}
			readyToArm = append(readyToArm, armedJob{
				want:         want,
				initInterval: initInterval,
				initDaily:    initDaily,
				initCron:     initCron,
				initOnce:     initOnce,
				initNext:     initNext,
			})
		}
	}

	s.mu.Lock()
	if s.ctx == nil || s.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	started := 0
	for _, item := range readyToArm {
		want := item.want
		if _, exists := s.jobs[want.key]; exists {
			continue
		}
		jctx, cancel := context.WithCancel(s.ctx)
		job := &scheduledJob{key: want.key, botID: want.botID, effectiveTZ: want.effectiveTZ, spec: want.spec, cancel: cancel, nextAt: item.initNext}
		s.jobs[want.key] = job
		s.wg.Add(1)
		go s.runJobWithParsed(jctx, job, want.loc, want.hasDaily, want.cronSched, item.initInterval, item.initDaily, item.initCron, item.initOnce, item.initNext)
		started++
		log.Printf("[scheduler] armed %s (%s)", want.key, describeSchedule(want.spec))
	}
	s.syncDreamJobLocked(memCfg.Enabled && memCfg.Dream.Enabled, memCfg.Dream.DailyAt)
	s.syncDreamNoticeJobLocked(memCfg.Enabled && memCfg.Dream.Enabled, hub.DefaultDreamMorningNoticeTime)
	total, dreamArmed := len(s.jobs), s.dreamJob != nil
	s.mu.Unlock()
	// Release syncMu before disableOneShotRoutine, which calls Hub.UpdateRoutine
	// -> notifySchedulesChanged -> Scheduler.Sync() re-entrantly.
	unlockSync()
	for _, item := range completedOnceToDisable {
		s.disableOneShotRoutine(item.botID, item.spec.EffectiveID(), item.spec)
	}
	if total == 0 && started == 0 && !dreamArmed {
		log.Printf("[scheduler] no active schedules configured")
	}
}
func (s *Scheduler) Wait() { s.wg.Wait() }
func (s *Scheduler) Status(botID string) map[string]RoutineRuntimeStatus {
	out := make(map[string]RoutineRuntimeStatus)
	bot, ok := s.hub.GetBot(botID)
	if !ok {
		return out
	}
	s.mu.Lock()
	for _, sc := range bot.Schedules {
		rid := sc.EffectiveID()
		key := jobKey(botID, rid)
		st := RoutineRuntimeStatus{Running: s.active[key]}
		if job := s.jobs[key]; job != nil {
			if nt := job.getNext(); !nt.IsZero() {
				st.NextRunAt = nt.UTC().Format(time.RFC3339)
			}
		}
		out[rid] = st
	}
	s.mu.Unlock()
	for rid, st := range out {
		if last, ok := s.hub.LatestRoutineRun(botID, rid); ok {
			copyLast := last
			st.LastRun = &copyLast
			out[rid] = st
		}
	}
	return out
}
func (s *Scheduler) RunNow(ctx context.Context, botID, routineID string) (*state.RoutineRun, error) {
	return s.trigger(ctx, botID, routineID, "manual", "")
}
func (s *Scheduler) TriggerWebhook(ctx context.Context, botID, routineID, payload string) (*state.RoutineRun, error) {
	return s.trigger(ctx, botID, routineID, "webhook", payload)
}
func (s *Scheduler) StartRunNowAsync(ctx context.Context, botID, routineID string) error {
	return s.startTriggerAsync(ctx, botID, routineID, "manual", "")
}
func (s *Scheduler) StartWebhookAsync(ctx context.Context, botID, routineID, payload string) error {
	return s.startTriggerAsync(ctx, botID, routineID, "webhook", payload)
}
func (s *Scheduler) startTriggerAsync(ctx context.Context, botID, routineID, triggerName, webhookPayload string) error {
	if s.hub.IsDraining() {
		return hub.ErrHubDraining
	}
	bot, ok := s.hub.GetBot(botID)
	if !ok {
		return fmt.Errorf("bot %q not found: %w", botID, hub.ErrBotNotFound)
	}
	var target *config.ScheduleConfig
	for i := range bot.Schedules {
		if bot.Schedules[i].EffectiveID() == routineID {
			sc := bot.Schedules[i]
			target = &sc
			break
		}
	}
	if target == nil {
		return fmt.Errorf("routine %q not found: %w", routineID, hub.ErrRoutineNotFound)
	}
	rid := target.EffectiveID()
	key := jobKey(botID, rid)
	if !s.tryStartRun(key) {
		return ErrRoutineAlreadyRunning
	}
	s.wg.Add(1)
	if started := s.hub.GoBackground(func() {
		defer s.wg.Done()
		defer s.finishRun(key)
		_, _ = s.executeReserved(ctx, botID, *target, triggerName, webhookPayload, time.Time{}, "")
	}); !started {
		s.wg.Done()
		s.finishRun(key)
		return hub.ErrHubClosed
	}
	return nil
}
func (s *Scheduler) trigger(ctx context.Context, botID, routineID, triggerName, webhookPayload string) (*state.RoutineRun, error) {
	bot, ok := s.hub.GetBot(botID)
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", botID, hub.ErrBotNotFound)
	}
	var target *config.ScheduleConfig
	for i := range bot.Schedules {
		if bot.Schedules[i].EffectiveID() == routineID {
			sc := bot.Schedules[i]
			target = &sc
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("routine %q not found: %w", routineID, hub.ErrRoutineNotFound)
	}
	return s.execute(ctx, botID, *target, triggerName, webhookPayload)
}
var (
	schedLocCacheMu sync.RWMutex
	schedLocCache   = make(map[string]*time.Location)
)

func (s *Scheduler) defaultTimezone() string {
	if s == nil || s.hub == nil {
		return ""
	}
	return s.hub.DefaultTimezone()
}
func (s *Scheduler) defaultLocation() *time.Location {
	if s == nil || s.hub == nil {
		return time.Local
	}
	return s.hub.DefaultLocation()
}
func scheduleLocation(tz string) *time.Location {
	return scheduleLocationWithDefault(tz, "")
}
func scheduleLocationWithDefault(tz, defaultTZ string) *time.Location {
	tz = strings.TrimSpace(tz)
	fallbackTZ := strings.TrimSpace(defaultTZ)
	if tz == "" {
		tz = fallbackTZ
	}
	if tz == "" {
		return time.Local
	}
	schedLocCacheMu.RLock()
	if loc, ok := schedLocCache[tz]; ok {
		schedLocCacheMu.RUnlock()
		return loc
	}
	schedLocCacheMu.RUnlock()

	loc, err := config.ResolveLocation(tz)
	if err != nil || loc == nil {
		fallbackLoc := time.Local
		fallbackName := "Local"
		if fallbackTZ != "" && fallbackTZ != tz {
			if fl, ferr := config.ResolveLocation(fallbackTZ); ferr == nil && fl != nil {
				fallbackLoc = fl
				fallbackName = fallbackTZ
			}
		}
		log.Printf("[scheduler] WARN: invalid timezone %q (%v); falling back to %s", tz, err, fallbackName)
		return fallbackLoc
	}
	schedLocCacheMu.Lock()
	if len(schedLocCache) >= 128 {
		clear(schedLocCache)
	}
	schedLocCache[tz] = loc
	schedLocCacheMu.Unlock()
	return loc
}
func boolPtrEqual(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func stringSliceDeepEqual(a, b []string) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return slices.Equal(a, b)
}

func scheduleConfigsEqual(a, b config.ScheduleConfig) bool {
	return a.ID == b.ID &&
		a.Name == b.Name &&
		a.EveryMinutes == b.EveryMinutes &&
		a.DailyAt == b.DailyAt &&
		a.Cron == b.Cron &&
		a.RunAt == b.RunAt &&
		a.WebhookTrigger == b.WebhookTrigger &&
		a.WebhookSecret == b.WebhookSecret &&
		a.WebhookURL == b.WebhookURL &&
		a.WatchCommand == b.WatchCommand &&
		a.WatchTimeoutSec == b.WatchTimeoutSec &&
		a.Prompt == b.Prompt &&
		a.Harness == b.Harness &&
		a.Model == b.Model &&
		a.MainDelivery == b.MainDelivery &&
		a.TargetDevice == b.TargetDevice &&
		a.FailoverPolicy == b.FailoverPolicy &&
		a.OfflinePolicy == b.OfflinePolicy &&
		a.OnError == b.OnError &&
		a.Timezone == b.Timezone &&
		a.PermissionMode == b.PermissionMode &&
		a.SetupCommand == b.SetupCommand &&
		a.WorkloadKey == b.WorkloadKey &&
		boolPtrEqual(a.Enabled, b.Enabled) &&
		stringSliceDeepEqual(a.EnvRefs, b.EnvRefs) &&
		stringSliceDeepEqual(a.RequiresBins, b.RequiresBins)
}

func formatDateYYYYMMDD(t time.Time) string {
	y, m, d := t.Date()
	if y < 0 || y > 9999 {
		return t.Format("2006-01-02")
	}
	var buf [10]byte
	buf[0] = byte('0' + (y/1000)%10)
	buf[1] = byte('0' + (y/100)%10)
	buf[2] = byte('0' + (y/10)%10)
	buf[3] = byte('0' + y%10)
	buf[4] = '-'
	buf[5] = byte('0' + int(m)/10)
	buf[6] = byte('0' + int(m)%10)
	buf[7] = '-'
	buf[8] = byte('0' + d/10)
	buf[9] = byte('0' + d%10)
	return string(buf[:])
}

func isPureOneShot(spec config.ScheduleConfig) bool {
	return strings.TrimSpace(spec.RunAt) != "" && spec.EveryMinutes <= 0 && !parseDailyAt(spec.DailyAt) && strings.TrimSpace(spec.Cron) == ""
}
func (s *Scheduler) computeNext(botID string, spec config.ScheduleConfig, now time.Time) (intervalNext, dailyNext, cronNext, onceNext, next time.Time) {
	loc := scheduleLocationWithDefault(spec.Timezone, s.defaultTimezone())
	hasDaily := parseDailyAt(spec.DailyAt)
	var cronSched cron.Schedule
	if strings.TrimSpace(spec.Cron) != "" {
		if cs, err := parseCronCached(spec.Cron); err == nil {
			cronSched = cs
		}
	}
	hasRunAt := false
	var runAtTarget time.Time
	if strings.TrimSpace(spec.RunAt) != "" {
		if target, err := config.ParseRunAt(spec.RunAt, loc); err == nil {
			runAtTarget = target
			hasRunAt = true
		}
	}
	return s.computeNextWithParsed(botID, spec, now, loc, hasDaily, cronSched, hasRunAt, runAtTarget)
}

func (s *Scheduler) computeNextWithParsed(botID string, spec config.ScheduleConfig, now time.Time, loc *time.Location, hasDaily bool, cronSched cron.Schedule, hasRunAt bool, runAtTarget time.Time) (intervalNext, dailyNext, cronNext, onceNext, next time.Time) {
	if loc == nil {
		loc = scheduleLocationWithDefault(spec.Timezone, s.defaultTimezone())
	}
	if spec.EveryMinutes > 0 {
		intervalNext = nextAlignedInterval(now, spec.EveryMinutes)
	}
	if hasDaily {
		ranToday := s.hub.HasDailyRunOnDateInLocation(botID, spec.EffectiveID(), formatDateYYYYMMDD(now.In(loc)), loc)
		dailyNext = nextDailyTimeInLocation(now, spec.DailyAt, ranToday, loc)
	}
	if cronSched != nil {
		cronNext = cronSched.Next(now.In(loc))
	}
	if hasRunAt {
		onceSlotKey := buildRoutineSlotKey(botID, spec.EffectiveID(), spec, runAtTarget, "once")
		zzSet(!s.hub.HasCompletedRoutineSlotKey(onceSlotKey), &onceNext, runAtTarget)
	}
	return intervalNext, dailyNext, cronNext, onceNext, earliestNonZero(intervalNext, dailyNext, cronNext, onceNext)
}

const maxScheduleSleepStep, defaultProbeInterval = 30 * time.Second, 15 * time.Second
const maxPeriodicCatchupLag = 5 * time.Minute
const StaleOneShotScheduleThreshold = 24 * time.Hour

func isStaleOneShotSchedule(slotKind string, scheduledAt, now time.Time) bool {
	if slotKind != "once" || scheduledAt.IsZero() {
		return false
	}
	return now.Sub(scheduledAt) > StaleOneShotScheduleThreshold
}

func (s *Scheduler) handleStaleOneShotRoutine(ctx context.Context, botID string, spec config.ScheduleConfig, scheduledAt time.Time) {
	if s == nil || s.hub == nil || s.hub.IsClosed() || s.hub.IsDraining() {
		return
	}
	if !s.hub.IsClusterSyncReady() {
		if !s.hub.WaitClusterSyncReady(ctx) {
			return
		}
	}
	rid := spec.EffectiveID()
	slotKey := buildRoutineSlotKeyInTZ(botID, rid, spec, scheduledAt, "once", s.defaultTimezone())
	if s.hub.HasCompletedRoutineSlotKey(slotKey) || s.hub.HasMeshRoutineSlotKey(slotKey, true) {
		s.disableOneShotRoutine(botID, rid, spec)
		return
	}
	if bot, ok := s.hub.GetBot(botID); ok {
		if !s.shouldRunScheduled(ctx, bot, spec, slotKey, "once") {
			return
		}
	}
	s.disableOneShotRoutine(botID, rid, spec)
	now := time.Now().UTC()
	if s.nowFn != nil {
		now = s.nowFn().UTC()
	}
	nowStr := now.Format(state.FixedWidthUTCFormat)
	loc := scheduleLocationWithDefault(spec.Timezone, s.defaultTimezone())
	name := cmp.Or(strings.TrimSpace(spec.Name), rid)
	if savedRun, err := s.hub.RecordRoutineRun(state.RoutineRun{
		BotID:       botID,
		RoutineID:   rid,
		RoutineName: name,
		Trigger:     "schedule",
		Status:      "stale_confirm_pending",
		Delivery:    "none",
		SlotKey:     slotKey,
		StartedAt:   nowStr,
		FinishedAt:  nowStr,
	}); err == nil {
		s.hub.BroadcastRoutineRun(savedRun)
	}
	fields := []state.ChatCardField{
		{Label: "Routine", Value: name},
		{Label: "Scheduled at", Value: scheduledAt.In(loc).Format("2006-01-02 15:04")},
	}
	if summary := state.CleanAutoTitle(spec.Prompt, 140); summary != "" {
		fields = append(fields, state.ChatCardField{Label: "Prompt", Value: summary})
	}
	wakeFalse := false
	_, _ = s.hub.CreateChatCard(botID, hub.ChatCardCreateRequest{
		Kind:          "confirm",
		Code:          hub.CardCodeStaleScheduleConfirm,
		Badge:         "Overdue > 24h",
		Title:         "Overdue one-time schedule",
		Description:   "This one-time scheduled routine is more than 24 hours past its scheduled time. Choose whether to run it now or cancel it.",
		Fields:        fields,
		WakeOnResolve: &wakeFalse,
		ClientMsgID:   "stale_schedule_confirm:" + botID + ":" + rid + ":" + scheduledAt.UTC().Format(time.RFC3339),
		Actions: []state.ChatCardAction{
			{ID: "cancel", Label: "Cancel", Style: "secondary", Kind: "stale_routine_cancel", Payload: map[string]any{"botId": botID, "routineId": rid}},
			{ID: "run_now", Label: "Run now", Style: "primary", Kind: "stale_routine_run", Payload: map[string]any{"botId": botID, "routineId": rid}},
		},
	})
	log.Printf("[scheduler] stale one-shot routine >24h asked for confirmation %s/%s (scheduledAt=%s)", botID, rid, scheduledAt.UTC().Format(time.RFC3339))
}

func isMissedPeriodicWindow(slotKind string, scheduledAt, now time.Time) bool {
	if scheduledAt.IsZero() {
		return false
	}
	switch slotKind {
	case "daily", "interval", "cron":
		return now.Sub(scheduledAt) > maxPeriodicCatchupLag
	default:
		return false
	}
}

func sleepUntilScheduled(ctx context.Context, target time.Time, nowFn func() time.Time) (time.Time, bool) {
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		now := nowFn()
		wait := target.Sub(now)
		if wait <= 0 {
			return now, true
		}
		step := min(wait, maxScheduleSleepStep)
		if timer == nil {
			timer = time.NewTimer(step)
		} else {
			timer.Reset(step)
		}
		select {
		case <-ctx.Done():
			return time.Time{}, false
		case <-timer.C:
			if cur := nowFn(); !cur.Before(target) {
				return cur, true
			}
		}
	}
}
func (s *Scheduler) runJob(ctx context.Context, job *scheduledJob, intervalNext, dailyNext, cronNext, onceNext, next time.Time) {
	loc := scheduleLocationWithDefault(job.spec.Timezone, s.defaultTimezone())
	hasDaily := parseDailyAt(job.spec.DailyAt)
	var cronSched cron.Schedule
	if strings.TrimSpace(job.spec.Cron) != "" {
		if cs, err := parseCronCached(job.spec.Cron); err == nil {
			cronSched = cs
		}
	}
	s.runJobWithParsed(ctx, job, loc, hasDaily, cronSched, intervalNext, dailyNext, cronNext, onceNext, next)
}

func (s *Scheduler) runJobWithParsed(ctx context.Context, job *scheduledJob, loc *time.Location, hasDaily bool, cronSched cron.Schedule, intervalNext, dailyNext, cronNext, onceNext, next time.Time) {
	defer s.wg.Done()
	if loc == nil {
		loc = scheduleLocationWithDefault(job.spec.Timezone, s.defaultTimezone())
	}
	lastDailyDate := ""
	if hasDaily {
		today := formatDateYYYYMMDD(s.currentTime().In(loc))
		zzSet(s.hub.HasDailyRunOnDateInLocation(job.botID, job.spec.EffectiveID(), today, loc), &lastDailyDate, today)
	}
	for {
		if next.IsZero() {
			job.setNext(time.Time{})
			return
		}
		job.setNext(next)
		firedAt, ok := sleepUntilScheduled(ctx, next, s.currentTime)
		if !ok {
			return
		}
		advanceBase := firedAt
		zzSet(advanceBase.Before(next), &advanceBase, next)
		firedOnce, firedInterval, firedDaily, firedCron := !onceNext.IsZero() && !advanceBase.Before(onceNext), !intervalNext.IsZero() && !advanceBase.Before(intervalNext), !dailyNext.IsZero() && !advanceBase.Before(dailyNext), cronSched != nil && !cronNext.IsZero() && !advanceBase.Before(cronNext)
		zzSet(firedOnce, &onceNext, time.Time{})
		if firedInterval {
			intervalNext = nextAlignedInterval(advanceBase, job.spec.EveryMinutes)
		}
		if firedDaily {
			lastDailyDate = formatDateYYYYMMDD(advanceBase.In(loc))
		}
		if firedCron {
			cronNext = cronSched.Next(advanceBase.In(loc))
		}
		slotKind := "schedule"
		switch {
		case firedOnce:
			slotKind = "once"
		case firedDaily:
			slotKind = "daily"
		case firedInterval:
			slotKind = "interval"
		case firedCron:
			slotKind = "cron"
		}
		execCtx, scheduledAt := s.rootCtx(), next
		if isMissedPeriodicWindow(slotKind, scheduledAt, firedAt) {
			log.Printf("[scheduler] skipped missed periodic window %s/%s (kind=%s scheduledAt=%s firedAt=%s lag=%s)", job.botID, job.spec.EffectiveID(), slotKind, scheduledAt.UTC().Format(time.RFC3339), firedAt.UTC().Format(time.RFC3339), firedAt.Sub(scheduledAt).Round(time.Second))
		} else if isStaleOneShotSchedule(slotKind, scheduledAt, firedAt) {
			s.wg.Add(1)
			go func(spec config.ScheduleConfig, schedAt time.Time) {
				defer s.wg.Done()
				s.handleStaleOneShotRoutine(execCtx, job.botID, spec, schedAt)
			}(job.spec, scheduledAt)
		} else {
			s.wg.Add(1)
			go func(spec config.ScheduleConfig, schedAt time.Time, kind string) {
				defer s.wg.Done()
				if _, err := s.executeWithSlotKind(execCtx, job.botID, spec, "schedule", "", schedAt, kind); err != nil && !errors.Is(err, ErrRoutineAlreadyRunning) && !errors.Is(err, hub.ErrHubDraining) && execCtx.Err() == nil {
					log.Printf("[scheduler] failed %s/%s: %v", job.botID, spec.EffectiveID(), err)
				}
			}(job.spec, scheduledAt, slotKind)
		}
		now := s.currentTime()
		zzSet(now.Before(advanceBase), &now, advanceBase)
		dailyNext = time.Time{}
		if hasDaily {
			today := formatDateYYYYMMDD(now.In(loc))
			ranToday := lastDailyDate == today || s.hub.HasDailyRunOnDateInLocation(job.botID, job.spec.EffectiveID(), today, loc)
			zzSet(ranToday, &lastDailyDate, today)
			dailyNext = nextDailyTimeInLocation(now, job.spec.DailyAt, ranToday, loc)
		}
		next = earliestNonZero(intervalNext, dailyNext, cronNext, onceNext)
	}
}
func (s *Scheduler) tryStartRun(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[key] {
		return false
	}
	s.active[key] = true
	return true
}
const (
	routineEscalateCountFirst  = 3
	routineEscalateCountSecond = 10
	routineEscalateCountStep   = 25
	routineEscalateDuration    = 2 * time.Hour
	routineEscalateRepeatGap   = 4 * time.Hour
)

func (s *Scheduler) normalizeRoutineHostBucket(targetDevice string) string {
	td := strings.TrimSpace(targetDevice)
	if td == "" || strings.EqualFold(td, "auto") || strings.EqualFold(td, "local") {
		return "local"
	}
	if s.hub != nil {
		if selfHost := strings.TrimSpace(s.hub.HostID()); selfHost != "" && strings.EqualFold(td, selfHost) {
			return "local"
		}
	}
	return strings.ToLower(td)
}

func (s *Scheduler) countSameHostFailingRoutines(currentBotID, currentRID string, sched config.ScheduleConfig) (otherFailing, totalFailing int) {
	if s.hub == nil {
		return 0, 1
	}
	targetBucket := s.normalizeRoutineHostBucket(sched.TargetDevice)
	schedByKey := make(map[string]config.ScheduleConfig)
	for _, b := range s.hub.Bots() {
		for _, sc := range b.Schedules {
			if !sc.IsEnabled() {
				continue
			}
			schedByKey[jobKey(b.ID, sc.EffectiveID())] = sc
		}
	}
	failingKeys := make(map[string]bool)
	if persisted, err := s.hub.ListFailingRoutineStates(); err == nil {
		for _, st := range persisted {
			if st.ConsecutiveFailures > 0 {
				failingKeys[jobKey(st.BotID, st.RoutineID)] = true
			}
		}
	}
	s.mu.Lock()
	for k, st := range s.failureState {
		if st.ConsecutiveFailures > 0 {
			failingKeys[k] = true
		}
	}
	s.mu.Unlock()
	curKey := jobKey(currentBotID, currentRID)
	failingKeys[curKey] = true
	for k := range failingKeys {
		if k == curKey {
			totalFailing++
			continue
		}
		sc, ok := schedByKey[k]
		if !ok {
			continue
		}
		if s.normalizeRoutineHostBucket(sc.TargetDevice) == targetBucket {
			otherFailing++
			totalFailing++
		}
	}
	return otherFailing, totalFailing
}

func (s *Scheduler) recordRoutineFailureAndBuildContext(botID, rid string, sched config.ScheduleConfig, run state.RoutineRun, sig string) (*hub.RoutineFailureContext, bool) {
	now := s.currentTime().UTC()
	nowStr := now.Format(state.FixedWidthUTCFormat)
	key := jobKey(botID, rid)

	var prev state.RoutineFailureState
	var hasPrev bool
	if s.hub != nil {
		prev, hasPrev = s.hub.GetRoutineFailureState(botID, rid)
	}
	s.mu.Lock()
	if !hasPrev {
		if mem, ok := s.failureState[key]; ok {
			prev, hasPrev = mem, true
		}
	} else if mem, ok := s.failureState[key]; ok && mem.ConsecutiveFailures > prev.ConsecutiveFailures {
		prev = mem
	}
	st := prev
	if !hasPrev || st.ConsecutiveFailures <= 0 {
		st = state.RoutineFailureState{
			BotID:         botID,
			RoutineID:     rid,
			FirstFailedAt: nowStr,
		}
	}
	if strings.TrimSpace(st.FirstFailedAt) == "" {
		st.FirstFailedAt = nowStr
	}
	st.ConsecutiveFailures++
	st.LastFailedAt = nowStr
	st.LastErrorSig = sig

	firstFailedAt := now
	if parsed, err := time.Parse(time.RFC3339Nano, st.FirstFailedAt); err == nil {
		firstFailedAt = parsed.UTC()
	} else if parsed, err := time.Parse(time.RFC3339, st.FirstFailedAt); err == nil {
		firstFailedAt = parsed.UTC()
	}
	failingDur := max(now.Sub(firstFailedAt), time.Duration(0))

	var lastEscAt time.Time
	if strings.TrimSpace(st.LastEscalatedAt) != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, st.LastEscalatedAt); err == nil {
			lastEscAt = parsed.UTC()
		} else if parsed, err := time.Parse(time.RFC3339, st.LastEscalatedAt); err == nil {
			lastEscAt = parsed.UTC()
		}
	}

	escalationReason := ""
	switch {
	case st.ConsecutiveFailures >= routineEscalateCountFirst && st.LastEscalatedCount < routineEscalateCountFirst:
		escalationReason = fmt.Sprintf("%d consecutive failures", st.ConsecutiveFailures)
	case st.ConsecutiveFailures >= routineEscalateCountSecond && st.LastEscalatedCount < routineEscalateCountSecond:
		escalationReason = fmt.Sprintf("%d consecutive failures", st.ConsecutiveFailures)
	case failingDur >= routineEscalateDuration && (lastEscAt.IsZero() || lastEscAt.Sub(firstFailedAt) < routineEscalateDuration):
		escalationReason = fmt.Sprintf("failing continuously for %s (>= 2h)", failingDur.Round(time.Minute))
	case st.LastEscalatedCount >= routineEscalateCountSecond && st.ConsecutiveFailures-st.LastEscalatedCount >= routineEscalateCountStep:
		escalationReason = fmt.Sprintf("%d consecutive failures", st.ConsecutiveFailures)
	case !lastEscAt.IsZero() && failingDur >= routineEscalateDuration && now.Sub(lastEscAt) >= routineEscalateRepeatGap:
		escalationReason = fmt.Sprintf("still failing after %s (%d consecutive failures)", failingDur.Round(time.Minute), st.ConsecutiveFailures)
	}
	shouldEscalate := escalationReason != ""
	if shouldEscalate {
		st.LastEscalatedCount = st.ConsecutiveFailures
		st.LastEscalatedAt = nowStr
	}

	if s.failureState == nil {
		s.failureState = make(map[string]state.RoutineFailureState)
	}
	s.failureState[key] = st

	inBackoff := false
	var backoffUntil, nextRunAt time.Time
	if wf, ok := s.watchFailState[key]; ok && now.Before(wf.nextRetryAt) {
		inBackoff = true
		backoffUntil = wf.nextRetryAt.UTC()
	}
	if job := s.jobs[key]; job != nil {
		if nt := job.getNext(); !nt.IsZero() {
			nextRunAt = nt.UTC()
		}
	}
	s.mu.Unlock()

	if s.hub != nil {
		_ = s.hub.UpsertRoutineFailureState(st)
	}
	otherFailing, totalFailing := s.countSameHostFailingRoutines(botID, rid, sched)
	var modelFailCtx string
	if s.hub != nil && sig != "" {
		runErr := errors.New(sig)
		taskID := ""
		if strings.HasPrefix(strings.TrimSpace(run.ID), "tsk_") {
			taskID = strings.TrimSpace(run.ID)
		} else if kind := hub.ClassifyModelFailureKind(runErr, false); kind != "" {
			s.hub.RecordModelHarnessFailure(run.Harness, run.Model, kind, botID, run.ID)
		}
		modelFailCtx = s.hub.FormatModelHarnessFailureContext(run.Harness, run.Model, taskID, runErr, false)
	}
	failCtx := &hub.RoutineFailureContext{
		ConsecutiveFailures:  st.ConsecutiveFailures,
		FirstFailedAt:        firstFailedAt,
		FailingDuration:      failingDur,
		InBackoff:            inBackoff,
		BackoffUntil:         backoffUntil,
		NextRunAt:            nextRunAt,
		SameHostOtherFailing: otherFailing,
		SameHostTotalFailing: totalFailing,
		EscalationReason:     escalationReason,
		ModelFailureContext:  modelFailCtx,
	}
	return failCtx, shouldEscalate
}

func (s *Scheduler) notifyRoutineFailure(botID, rid string, sched config.ScheduleConfig, run state.RoutineRun, trigger string) {
	s.notifyRoutineFailureWithOpts(botID, rid, sched, run, trigger, routineFailureOptions{})
}
func (s *Scheduler) notifyRoutineFailureWithOptions(botID, rid string, sched config.ScheduleConfig, run state.RoutineRun, trigger string, skipTriage bool) {
	s.notifyRoutineFailureWithOpts(botID, rid, sched, run, trigger, routineFailureOptions{SkipTriage: skipTriage})
}
func (s *Scheduler) notifyRoutineFailureWithOpts(botID, rid string, sched config.ScheduleConfig, run state.RoutineRun, trigger string, opts routineFailureOptions) {
	if s.hub == nil {
		return
	}
	sig := strings.TrimSpace(run.Error)
	sig = cmp.Or(sig, "execution failed")
	failCtx, shouldEscalate := s.recordRoutineFailureAndBuildContext(botID, rid, sched, run, sig)
	cls := classifyRoutineFailure(sig, opts)

	// Tier 1: Single / transient failure stays completely silent (history + diag only).
	if !shouldEscalate && !cls.HardFailure {
		s.hub.LogDiag("info", "routine", "Suppressed transient routine failure pending retry/threshold", map[string]string{
			"botId":               botID,
			"routineId":           rid,
			"code":                cls.Code,
			"consecutiveFailures": strconv.Itoa(failCtx.ConsecutiveFailures),
		})
		return
	}

	// Tier 2: Persistent failure (>= threshold) or hard failure triggers silent investigation / safe auto-heal.
	if !cls.SkipTriage && trigger != routineTriageTriggerMarker {
		triageMode := config.RoutineOnErrorTriage
		if sched.EffectiveOnError() == config.RoutineOnErrorAutoHeal {
			triageMode = config.RoutineOnErrorAutoHeal
		}
		started, inFlight := s.startRoutineTriageAndEscalate(botID, rid, sched, run, trigger, triageMode, cls, failCtx)
		if started || inFlight {
			return
		}
	}

	// Tier 3: Fallback wake main Bot to send one plain-language summary + phone push (strongly folded).
	s.wakeMainBotForRoutineFailure(botID, rid, sched, run, cls, failCtx, "", "")
}
func (s *Scheduler) clearRoutineFailureState(botID, rid string) {
	key := jobKey(botID, rid)
	s.mu.Lock()
	delete(s.watchFailState, key)
	delete(s.failureState, key)
	delete(s.wakeFoldState, key)
	delete(s.lastVetoBlockByJob, key)
	delete(s.lastChatErrByJob, key)
	delete(s.lastOfflineSkipByJob, key)
	s.mu.Unlock()
	if s.hub != nil {
		_ = s.hub.DeleteRoutineFailureState(botID, rid)
	}
}
func (s *Scheduler) recordTargetDeviceOfflineSkip(ctx context.Context, bot config.BotConfig, sched config.ScheduleConfig, trigger, canonicalID, displayName string) *state.RoutineRun {
	if s == nil || s.hub == nil {
		return nil
	}
	rid := sched.EffectiveID()
	targetLabel := cmp.Or(strings.TrimSpace(displayName), strings.TrimSpace(canonicalID), strings.TrimSpace(sched.TargetDevice))
	sig := strings.ToLower(cmp.Or(strings.TrimSpace(canonicalID), targetLabel))
	if trigger == "schedule" {
		if isLeader, _, _ := s.hub.IsMeshScheduleLeader(ctx); !isLeader {
			return nil
		}
		key := jobKey(bot.ID, rid)
		s.mu.Lock()
		alreadyNoted := s.lastOfflineSkipByJob[key] == sig
		s.mu.Unlock()
		if alreadyNoted {
			return nil
		}
		if latest, ok := s.hub.LatestRoutineRun(bot.ID, rid); ok && latest.Status == "skipped" && strings.Contains(latest.Output, targetLabel) {
			s.mu.Lock()
			if s.lastOfflineSkipByJob == nil {
				s.lastOfflineSkipByJob = make(map[string]string)
			}
			s.lastOfflineSkipByJob[key] = sig
			s.mu.Unlock()
			return nil
		}
		s.mu.Lock()
		if s.lastOfflineSkipByJob == nil {
			s.lastOfflineSkipByJob = make(map[string]string)
		}
		s.lastOfflineSkipByJob[key] = sig
		s.mu.Unlock()
	}
	now := s.currentTime().UTC().Format(state.FixedWidthUTCFormat)
	harnessUsed, modelUsed := s.resolveRoutineTarget(bot, sched)
	msg := fmt.Sprintf("Target device %s is offline; skipped run.", targetLabel)
	run := state.RoutineRun{
		BotID:       bot.ID,
		RoutineID:   rid,
		RoutineName: sched.Name,
		Trigger:     cmp.Or(strings.TrimSpace(trigger), "schedule"),
		Status:      "skipped",
		Delivery:    sched.EffectiveMainDelivery(),
		Harness:     harnessUsed,
		Model:       modelUsed,
		Output:      msg,
		StartedAt:   now,
		FinishedAt:  now,
	}
	if saved, err := s.hub.RecordRoutineRun(run); err == nil {
		run = saved
	}
	s.hub.BroadcastRoutineRun(run)
	return &run
}
func (s *Scheduler) finishRun(key string) {
	s.mu.Lock()
	delete(s.active, key)
	s.mu.Unlock()
}
func (s *Scheduler) execute(ctx context.Context, botID string, sched config.ScheduleConfig, trigger, webhookPayload string) (*state.RoutineRun, error) {
	return s.executeWithSlotKind(ctx, botID, sched, trigger, webhookPayload, time.Time{}, "")
}
func (s *Scheduler) executeWithSlot(ctx context.Context, botID string, sched config.ScheduleConfig, trigger, webhookPayload string, scheduledAt time.Time) (*state.RoutineRun, error) {
	return s.executeWithSlotKind(ctx, botID, sched, trigger, webhookPayload, scheduledAt, "")
}
var (
	cronSchedMu        sync.RWMutex
	cronSchedCache     = make(map[string]cron.Schedule)
	subMinuteCronMu    sync.RWMutex
	subMinuteCronCache = make(map[string]bool)
)

func parseCronCached(expr string) (cron.Schedule, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return config.ParseCron(expr)
	}
	cronSchedMu.RLock()
	if cs, ok := cronSchedCache[trimmed]; ok {
		cronSchedMu.RUnlock()
		return cs, nil
	}
	cronSchedMu.RUnlock()
	cs, err := config.ParseCron(trimmed)
	if err != nil {
		return nil, err
	}
	cronSchedMu.Lock()
	if len(cronSchedCache) >= 256 {
		clear(cronSchedCache)
	}
	cronSchedCache[trimmed] = cs
	cronSchedMu.Unlock()
	return cs, nil
}

func isSubMinuteCron(expr string) bool {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return false
	}
	subMinuteCronMu.RLock()
	if v, ok := subMinuteCronCache[expr]; ok {
		subMinuteCronMu.RUnlock()
		return v
	}
	subMinuteCronMu.RUnlock()

	cs, err := parseCronCached(expr)
	if err != nil {
		return false
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := cs.Next(base)
	t2 := cs.Next(t1)
	res := !t1.IsZero() && !t2.IsZero() && t2.Sub(t1) < time.Minute
	subMinuteCronMu.Lock()
	if len(subMinuteCronCache) >= 256 {
		clear(subMinuteCronCache)
	}
	subMinuteCronCache[expr] = res
	subMinuteCronMu.Unlock()
	return res
}
func inferSlotKind(sched config.ScheduleConfig, slotKind string) string {
	if kind := strings.TrimSpace(slotKind); kind != "" {
		return kind
	}
	hasDaily, hasInterval, hasCron, hasRunAt := parseDailyAt(sched.DailyAt), sched.EveryMinutes > 0, strings.TrimSpace(sched.Cron) != "", strings.TrimSpace(sched.RunAt) != ""
	switch {
	case hasRunAt && !hasDaily && !hasInterval && !hasCron:
		return "once"
	case hasDaily && !hasInterval && !hasCron:
		return "daily"
	case hasInterval && !hasDaily:
		return "interval"
	case hasCron && !hasDaily:
		return "cron"
	default:
		return ""
	}
}
func nextAlignedInterval(now time.Time, everyMinutes int) time.Time {
	d := time.Duration(everyMinutes) * time.Minute
	if d <= 0 {
		return now
	}
	return now.UTC().Truncate(d).Add(d)
}
func buildRoutineSlotKey(botID, rid string, sched config.ScheduleConfig, slotAt time.Time, slotKind string) string {
	return buildRoutineSlotKeyInTZ(botID, rid, sched, slotAt, slotKind, "")
}
func buildRoutineSlotKeyInTZ(botID, rid string, sched config.ScheduleConfig, slotAt time.Time, slotKind, defaultTZ string) string {
	kind := inferSlotKind(sched, slotKind)
	var tsBuf [24]byte
	var stamp []byte
	if kind == "daily" {
		loc := scheduleLocationWithDefault(sched.Timezone, defaultTZ)
		stamp = slotAt.In(loc).AppendFormat(tsBuf[:0], "2006-01-02")
	} else {
		tsFmt := "2006-01-02T15:04"
		zzSet(kind == "once" || (kind == "cron" && isSubMinuteCron(sched.Cron)), &tsFmt, "2006-01-02T15:04:05")
		if kind == "interval" && sched.EveryMinutes > 0 {
			slotAt = slotAt.UTC().Truncate(time.Duration(sched.EveryMinutes) * time.Minute)
		}
		stamp = slotAt.UTC().AppendFormat(tsBuf[:0], tsFmt)
	}
	hasKind := kind == "once" || kind == "daily" || kind == "interval" || kind == "cron"
	total := len(botID) + 1 + len(rid) + 1 + len(stamp)
	if hasKind {
		total += len(kind) + 1
	}
	var b strings.Builder
	b.Grow(total)
	b.WriteString(botID)
	b.WriteByte(':')
	b.WriteString(rid)
	if hasKind {
		b.WriteByte(':')
		b.WriteString(kind)
	}
	b.WriteByte(':')
	b.Write(stamp)
	return b.String()
}
func isCancelledError(ctx context.Context, err error) bool {
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, hub.ErrHubDraining)
}
func (s *Scheduler) disableOneShotRoutine(botID, rid string, sched config.ScheduleConfig) {
	if !isPureOneShot(sched) {
		return
	}
	list, err := s.hub.ListRoutines(botID)
	if err != nil {
		return
	}
	matched := false
	for _, cur := range list {
		if cur.EffectiveID() == rid {
			if !cur.IsEnabled() || strings.TrimSpace(cur.RunAt) != strings.TrimSpace(sched.RunAt) {
				return
			}
			matched = true
			break
		}
	}
	if !matched {
		return
	}
	disabled := false
	if _, err := s.hub.UpdateRoutine(botID, rid, hub.RoutinePatch{Enabled: &disabled}); err != nil {
		log.Printf("[scheduler] failed to auto-disable one-shot routine %s/%s: %v", botID, rid, err)
		return
	}
	log.Printf("[scheduler] auto-disabled completed one-shot routine %s/%s", botID, rid)
}
func (s *Scheduler) executeWithSlotKind(ctx context.Context, botID string, sched config.ScheduleConfig, trigger, webhookPayload string, scheduledAt time.Time, slotKind string) (*state.RoutineRun, error) {
	if s.hub.IsDraining() {
		return nil, hub.ErrHubDraining
	}
	rid := sched.EffectiveID()
	key := jobKey(botID, rid)
	if !s.tryStartRun(key) {
		return nil, ErrRoutineAlreadyRunning
	}
	defer s.finishRun(key)
	return s.executeReserved(ctx, botID, sched, trigger, webhookPayload, scheduledAt, slotKind)
}
func (s *Scheduler) executeReserved(ctx context.Context, botID string, sched config.ScheduleConfig, trigger, webhookPayload string, scheduledAt time.Time, slotKind string) (*state.RoutineRun, error) {
	if s.hub.IsDraining() {
		return nil, hub.ErrHubDraining
	}
	rid := sched.EffectiveID()
	bot, ok := s.hub.GetBot(botID)
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", botID, hub.ErrBotNotFound)
	}
	effectiveSlotKind, slotAt := inferSlotKind(sched, slotKind), scheduledAt
	if slotAt.IsZero() {
		slotAt = s.currentTime()
	}
	slotKey := ""
	if trigger == "schedule" {
		slotKey = buildRoutineSlotKeyInTZ(botID, rid, sched, slotAt, effectiveSlotKind, s.defaultTimezone())
		if !s.shouldRunScheduled(ctx, bot, sched, slotKey, effectiveSlotKind) {
			return nil, nil
		}
	} else if sched.IsHardPinnedHost() {
		isLocal, isOnline, canonicalID, displayName := s.hub.ResolveRoutineTargetDeviceInfo(ctx, sched.TargetDevice)
		if !isLocal && !isOnline {
			targetLabel := cmp.Or(strings.TrimSpace(displayName), strings.TrimSpace(canonicalID), strings.TrimSpace(sched.TargetDevice))
			skipRun := s.recordTargetDeviceOfflineSkip(ctx, bot, sched, trigger, canonicalID, displayName)
			return skipRun, fmt.Errorf("%w: %s", ErrTargetDeviceOffline, targetLabel)
		}
	}
	finishRoutine := s.hub.BeginRoutineExecution()
	defer finishRoutine()
	delivery, taskDelivery := sched.EffectiveMainDelivery(), state.TaskDeliveryReceipt
	switch delivery {
	case config.RoutineDeliveryNotify:
		taskDelivery = state.TaskDeliveryWake
	case config.RoutineDeliveryNone:
		taskDelivery = state.TaskDeliverySilent
	}
	harnessUsed, modelUsed := s.resolveRoutineTarget(bot, sched)
	if strings.TrimSpace(sched.SetupCommand) != "" || strings.TrimSpace(bot.SetupCommand) != "" {
		bootStart := s.currentTime()
		if _, bErr := s.hub.EnsureBotRuntimeReady(ctx, botID, sched.SetupCommand, sched.EnvRefs, false); bErr != nil {
			finished := s.currentTime()
			run := state.RoutineRun{BotID: botID, RoutineID: rid, RoutineName: sched.Name, Trigger: trigger, Status: "error", Delivery: delivery, Harness: harnessUsed, Model: modelUsed, Error: bErr.Error(), DurationMs: finished.Sub(bootStart).Milliseconds(), StartedAt: bootStart.UTC().Format(state.FixedWidthUTCFormat), FinishedAt: finished.UTC().Format(state.FixedWidthUTCFormat)}
			saved, recErr := s.hub.RecordRoutineRun(run)
			zzSet(recErr == nil, &run, saved)
			s.notifyRoutineFailureWithOpts(botID, rid, sched, run, trigger, classifySetupFailureOptions(bErr))
			s.hub.BroadcastRoutineRun(run)
			return &run, bErr
		}
	}
	if pf := s.hub.PreflightSchedule(bot, sched); len(pf.MissingBins) > 0 {
		pfErr := fmt.Errorf("missing required binaries: %s", strings.Join(pf.MissingBins, ", "))
		now := s.currentTime()
		run := state.RoutineRun{BotID: botID, RoutineID: rid, RoutineName: sched.Name, Trigger: trigger, Status: "error", Delivery: delivery, Harness: harnessUsed, Model: modelUsed, Error: pfErr.Error(), StartedAt: now.UTC().Format(state.FixedWidthUTCFormat), FinishedAt: now.UTC().Format(state.FixedWidthUTCFormat)}
		saved, recErr := s.hub.RecordRoutineRun(run)
		zzSet(recErr == nil, &run, saved)
		s.notifyRoutineFailureWithOpts(botID, rid, sched, run, trigger, routineFailureOptions{HardFailure: true, FailureCode: RoutineFailureCodeConfigInvalid})
		s.hub.BroadcastRoutineRun(run)
		return &run, pfErr
	}
	if hErr := s.hub.ValidateRoutineHarnessReady(ctx, harnessUsed); hErr != nil {
		now := s.currentTime()
		run := state.RoutineRun{BotID: botID, RoutineID: rid, RoutineName: sched.Name, Trigger: trigger, Status: "error", Delivery: delivery, Harness: harnessUsed, Model: modelUsed, Error: hErr.Error(), StartedAt: now.UTC().Format(state.FixedWidthUTCFormat), FinishedAt: now.UTC().Format(state.FixedWidthUTCFormat)}
		saved, recErr := s.hub.RecordRoutineRun(run)
		zzSet(recErr == nil, &run, saved)
		s.notifyRoutineFailureWithOpts(botID, rid, sched, run, trigger, routineFailureOptions{HardFailure: true, SkipTriage: true, FailureCode: RoutineFailureCodeConfigInvalid})
		s.hub.BroadcastRoutineRun(run)
		return &run, hErr
	}
	watchOut, watchErr := s.prepareWatchProbe(ctx, bot, sched, trigger)
	if watchErr != nil {
		return nil, watchErr
	}
	if watchOut.fatalErr != nil {
		return watchOut.skippedRun, watchOut.fatalErr
	}
	if watchOut.skip {
		if trigger == "schedule" && effectiveSlotKind == "once" {
			s.disableOneShotRoutine(botID, rid, sched)
		}
		return watchOut.skippedRun, nil
	}
	log.Printf("[scheduler] firing %s/%s (%s)", botID, rid, trigger)
	prompt := fmt.Sprintf("[Scheduled Routine: %s]\n"+"You are running inside an isolated, ephemeral routine turn (separate from the main chat session) with your AGENTS.md and memory/.\n"+"- Use recall_session(sessionId=\"active\") if you need recent context from the main chat session.\n"+"- Your final text reply is delivered automatically; do NOT call `send_message` for text summaries (only for attaching local images/files, then end with ONLY `NO_REPLY`).\n"+"- If there is nothing noteworthy to report or no action is needed, reply with ONLY `NO_REPLY`.\n"+"- Otherwise write a concise, actionable update.\n\n%s", sched.Name, sched.Prompt)
	if strings.TrimSpace(webhookPayload) != "" {
		prompt += "\n\n[Webhook Payload]\n" + strings.TrimSpace(webhookPayload)
	}
	if watchOut.promptSuffix != "" {
		prompt += watchOut.promptSuffix
	}
	started := s.currentTime()
	if trigger == "schedule" && slotKey != "" {
		s.hub.RecordMeshRoutineSlotStarted(botID, rid, slotKey)
		stopLease := s.hub.StartMeshRoutineSlotLeaseLoop(ctx, botID, rid, slotKey)
		defer stopLease()
	}
	outcome := s.executeRoutineWithModelFallback(ctx, bot, sched, prompt, taskDelivery, trigger, slotKey)
	selHarness := firstNonEmptyString(outcome.Selected.Harness, harnessUsed)
	selModel := strings.TrimSpace(outcome.Selected.Model)
	zzSet(selModel == "" && strings.TrimSpace(outcome.Selected.Harness) == "", &selModel, modelUsed)

	if outcome.PreflightErr != nil {
		finished, recSlotKey := s.currentTime(), slotKey
		zzSet(effectiveSlotKind == "once", &recSlotKey, "")
		errText := formatRoutineFallbackFailureError(outcome, outcome.PreflightErr.Error())
		run := state.RoutineRun{BotID: botID, RoutineID: rid, RoutineName: sched.Name, Trigger: trigger, Status: "error", Delivery: delivery, Harness: selHarness, Model: selModel, Error: errText, DurationMs: max(finished.Sub(started).Milliseconds(), 0), StartedAt: started.UTC().Format(state.FixedWidthUTCFormat), FinishedAt: finished.UTC().Format(state.FixedWidthUTCFormat), SlotKey: recSlotKey}
		saved, recErr := s.hub.RecordRoutineRun(run)
		zzSet(recErr == nil, &run, saved)
		if ctx == nil || ctx.Err() == nil {
			if trigger == "schedule" && watchOut.probeHash != "" {
				s.recordWatchFailure(botID, rid, watchOut.probeHash)
			}
			s.notifyRoutineFailureWithOpts(botID, rid, sched, run, trigger, routineFailureOptions{HardFailure: true, SkipTriage: true, FailureCode: RoutineFailureCodeModelUnavailable})
		}
		s.hub.BroadcastRoutineRun(run)
		return &run, errors.New(errText)
	}
	if outcome.SpawnErr != nil {
		if errors.Is(outcome.SpawnErr, hub.ErrHubDraining) {
			return nil, outcome.SpawnErr
		}
		finished, recSlotKey := s.currentTime(), slotKey
		zzSet(isCancelledError(ctx, outcome.SpawnErr) || effectiveSlotKind == "once", &recSlotKey, "")
		errText := formatRoutineFallbackFailureError(outcome, outcome.SpawnErr.Error())
		run := state.RoutineRun{BotID: botID, RoutineID: rid, RoutineName: sched.Name, Trigger: trigger, Status: "error", Delivery: delivery, Harness: selHarness, Model: selModel, Error: errText, DurationMs: max(finished.Sub(started).Milliseconds(), 0), StartedAt: started.UTC().Format(state.FixedWidthUTCFormat), FinishedAt: finished.UTC().Format(state.FixedWidthUTCFormat), SlotKey: recSlotKey}
		saved, recErr := s.hub.RecordRoutineRun(run)
		zzSet(recErr == nil, &run, saved)
		if ctx == nil || ctx.Err() == nil {
			if !errors.Is(outcome.SpawnErr, hub.ErrHubDraining) {
				if trigger == "schedule" && watchOut.probeHash != "" {
					s.recordWatchFailure(botID, rid, watchOut.probeHash)
				}
				failOpts := routineFailureOptions{HardFailure: outcome.ModelExhausted, SkipTriage: outcome.ModelExhausted}
				if outcome.ModelExhausted {
					failOpts.FailureCode = RoutineFailureCodeModelUnavailable
				}
				s.notifyRoutineFailureWithOpts(botID, rid, sched, run, trigger, failOpts)
			}
		}
		s.hub.BroadcastRoutineRun(run)
		if errText != outcome.SpawnErr.Error() {
			return &run, errors.New(errText)
		}
		return &run, outcome.SpawnErr
	}
	task := outcome.Task
	runHarness, runModel := firstNonEmptyString(task.Harness, selHarness), strings.TrimSpace(task.Model)
	zzSet(runModel == "" && strings.TrimSpace(task.Harness) == "", &runModel, selModel)
	if outcome.WaitErr != nil {
		_, _ = s.hub.CancelTask(task.ID)
		_ = s.hub.ConsumeTaskOutboundSent(task.ID)
		finished, recSlotKey := s.currentTime(), slotKey
		zzSet(isCancelledError(ctx, outcome.WaitErr) || effectiveSlotKind == "once", &recSlotKey, "")
		errMsg := outcome.WaitErr.Error()
		if isCancelledError(ctx, outcome.WaitErr) && (s.hub.IsDraining() || s.hub.IsClosed()) {
			errMsg = "interrupted by hub shutdown"
		} else {
			errMsg = formatRoutineFallbackFailureError(outcome, errMsg)
		}
		run := state.RoutineRun{ID: task.ID, BotID: botID, RoutineID: rid, RoutineName: sched.Name, Trigger: trigger, Status: "error", Delivery: delivery, Harness: runHarness, Model: runModel, Error: errMsg, DurationMs: max(finished.Sub(started).Milliseconds(), 0), StartedAt: started.UTC().Format(state.FixedWidthUTCFormat), FinishedAt: finished.UTC().Format(state.FixedWidthUTCFormat), SlotKey: recSlotKey}
		saved, recErr := s.hub.RecordRoutineRun(run)
		zzSet(recErr == nil, &run, saved)
		if ctx == nil || ctx.Err() == nil {
			if !errors.Is(outcome.WaitErr, hub.ErrHubDraining) {
				if trigger == "schedule" && watchOut.probeHash != "" {
					s.recordWatchFailure(botID, rid, watchOut.probeHash)
				}
				failOpts := routineFailureOptions{HardFailure: outcome.ModelExhausted, SkipTriage: outcome.ModelExhausted}
				if outcome.ModelExhausted {
					failOpts.FailureCode = RoutineFailureCodeModelUnavailable
				}
				s.notifyRoutineFailureWithOpts(botID, rid, sched, run, trigger, failOpts)
			}
		}
		s.hub.BroadcastRoutineRun(run)
		return &run, outcome.WaitErr
	}
	finishedTask := outcome.FinishedTask
	finHarness, finModel := firstNonEmptyString(finishedTask.Harness, runHarness), strings.TrimSpace(finishedTask.Model)
	zzSet(finModel == "" && strings.TrimSpace(finishedTask.Harness) == "", &finModel, runModel)
	finished, runStartedAt := s.currentTime(), started.UTC().Format(state.FixedWidthUTCFormat)
	runFinishedAt, durMs := finished.UTC().Format(state.FixedWidthUTCFormat), finishedTask.DurationMs
	if durMs <= 0 {
		durMs = finished.Sub(started).Milliseconds()
	}
	durMs = max(durMs, 0)
	run := state.RoutineRun{ID: finishedTask.ID, BotID: botID, RoutineID: rid, RoutineName: sched.Name, Trigger: trigger, Delivery: delivery, Harness: finHarness, Model: finModel, DurationMs: durMs, CostUSD: finishedTask.CostUSD, InputTokens: finishedTask.InputTokens, OutputTokens: finishedTask.OutputTokens, StartedAt: runStartedAt, FinishedAt: runFinishedAt, SlotKey: slotKey}
	if finishedTask.Status != state.TaskStatusCompleted {
		rawErrText := finishedTask.Error
		zzSet(rawErrText == "", &rawErrText, "routine "+finishedTask.Status)
		errText := formatRoutineFallbackFailureError(outcome, rawErrText)
		run.Status, run.Error, run.Output = "error", errText, strings.TrimSpace(finishedTask.Output)
		if finishedTask.Status == state.TaskStatusCancelled || (ctx != nil && ctx.Err() != nil) || effectiveSlotKind == "once" {
			run.SlotKey = ""
		}
		saved, recErr := s.hub.RecordRoutineRun(run)
		zzSet(recErr == nil, &run, saved)
		if finishedTask.Status != state.TaskStatusCancelled && (ctx == nil || ctx.Err() == nil) {
			if trigger == "schedule" && watchOut.probeHash != "" {
				s.recordWatchFailure(botID, rid, watchOut.probeHash)
			}
			failOpts := routineFailureOptions{HardFailure: outcome.ModelExhausted, SkipTriage: outcome.ModelExhausted}
			if outcome.ModelExhausted {
				failOpts.FailureCode = RoutineFailureCodeModelUnavailable
			}
			s.notifyRoutineFailureWithOpts(botID, rid, sched, run, trigger, failOpts)
		}
		s.hub.BroadcastRoutineRun(run)
		return &run, errors.New(errText)
	}
	var fallbackInfo *state.ModelFallbackInfo
	if outcome.FellBack {
		fallbackInfo = s.buildRoutineModelFallbackInfo(ctx, outcome.Primary, outcome.Selected, finHarness, finModel, sched.Name)
		run.ModelFallback = state.CloneModelFallbackInfo(fallbackInfo)
		origRef := formatRoutineModelRef(outcome.Primary.Harness, outcome.Primary.Model, finHarness)
		usedRef := formatRoutineModelRef(finHarness, finModel, outcome.Primary.Harness)
		s.hub.LogDiag("warn", "routine", fmt.Sprintf("Routine %q fell back from unavailable model %q to %q", cmp.Or(strings.TrimSpace(sched.Name), rid), origRef, usedRef), map[string]string{
			"botId":           botID,
			"routineId":       rid,
			"runId":           finishedTask.ID,
			"configuredModel": origRef,
			"fallbackModel":   usedRef,
			"fallbackTier":    string(outcome.Selected.Tier),
		})
	} else {
		s.clearRoutineFallbackNoticeState(botID, rid)
	}
	outboundSent := outcome.OutboundSent
	leakedTagFragment := outboundSent == 0 && len(finishedTask.Tools) == 0 && hub.IsLeakedControlTagFragment(finishedTask.Output)
	if isSilentOutput(finishedTask.Output) || leakedTagFragment {
		if leakedTagFragment {
			s.hub.LogDiag("warn", "routine", fmt.Sprintf("Routine %q suppressed leaked internal control tag fragment", cmp.Or(strings.TrimSpace(sched.Name), rid)), map[string]string{
				"botId":     botID,
				"routineId": rid,
				"runId":     finishedTask.ID,
				"model":     finModel,
			})
			log.Printf("[scheduler] suppressed leaked control tag fragment %s/%s in %dms (model=%s, len=%d)", botID, rid, run.DurationMs, finModel, len(strings.TrimSpace(finishedTask.Output)))
		}
		if watchOut.pendingState != nil && watchOut.pendingState.LastExitCode != 0 {
			errText := watchOut.probeError
			if errText == "" {
				errText = fmt.Sprintf("watch probe failed (exit %d)", watchOut.pendingState.LastExitCode)
			}
			run.Status, run.Error = "error", errText
			if effectiveSlotKind == "once" {
				run.SlotKey = ""
			}
			saved, recErr := s.hub.RecordRoutineRun(run)
			zzSet(recErr == nil, &run, saved)
			s.commitWatchState(watchOut.pendingState)
			s.notifyRoutineFailure(botID, rid, sched, run, trigger)
			s.hub.BroadcastRoutineRun(run)
			log.Printf("[scheduler] watch probe error not suppressed by silent reply %s/%s in %dms: %s", botID, rid, run.DurationMs, errText)
			return &run, errors.New(errText)
		}
		if outboundSent > 0 {
			run.Status = "ok"
		} else {
			run.Status = "silent"
		}
		var webhookErr error
		if outboundSent > 0 && strings.TrimSpace(sched.WebhookURL) != "" {
			if werr := postWebhookWithBackoffs(ctx, bot, sched, run, s.effectiveWebhookBackoffs()); werr != nil {
				webhookErr = fmt.Errorf("webhook delivery failed: %w", werr)
				log.Printf("[scheduler] webhook post failed %s/%s: %v", botID, rid, werr)
				run.Status = "error"
				run.Error = webhookErr.Error()
				if effectiveSlotKind == "once" {
					run.SlotKey = ""
				}
			}
		}
		saved, recErr := s.hub.RecordRoutineRun(run)
		zzSet(recErr == nil, &run, saved)
		if fallbackInfo != nil && delivery != config.RoutineDeliveryNone {
			s.notifyRoutineModelFallback(botID, rid, sched, run, fallbackInfo, trigger)
		}
		s.commitWatchState(watchOut.pendingState)
		if webhookErr != nil {
			s.clearWatchFailureBackoff(botID, rid)
			s.notifyRoutineFailureWithOpts(botID, rid, sched, run, trigger, classifyWebhookFailureOptions(webhookErr))
			s.hub.BroadcastRoutineRun(run)
			s.hub.TriggerPostExecutionSync(botID)
			return &run, webhookErr
		}
		s.clearRoutineFailureState(botID, rid)
		if trigger == "schedule" && effectiveSlotKind == "once" {
			s.disableOneShotRoutine(botID, rid, sched)
		}
		s.hub.BroadcastRoutineRun(run)
		s.hub.TriggerPostExecutionSync(botID)
		log.Printf("[scheduler] %s %s/%s in %dms (outboundSent=%d)", run.Status, botID, rid, run.DurationMs, outboundSent)
		return &run, nil
	}
	run.Status, run.Output = "ok", strings.TrimSpace(finishedTask.Output)
	var taskStage *state.StageRef
	if finishedTask != nil {
		taskStage = hub.TaskStageRef(*finishedTask)
	}
	effectiveDelivery := delivery
	if outboundSent == 0 && delivery == config.RoutineDeliveryNotify {
		msg := fmt.Sprintf("[Routine notification: %s]\n%s\n\n[Coordinator note: background routine notification. Reply with ONLY `NO_REPLY` to stay silent. Plain text is delivered to the user automatically unless your last outbound call (`send_message`/`send_card`/`request_secret`/`request_takeover`) had no subsequent tool calls; if you ran more tools after a mid-turn update, your final non-`NO_REPLY` reply is delivered.]", sched.Name, run.Output)
		if _, sendErr := s.hub.Send(ctx, botID, msg, hub.SendOptions{Source: "routine:" + sched.Name, Stage: taskStage, ModelFallback: state.CloneModelFallbackInfo(fallbackInfo)}); sendErr != nil {
			log.Printf("[scheduler] main notify failed %s/%s, falling back to receipt: %v", botID, rid, sendErr)
			effectiveDelivery, run.Delivery, run.InjectedAt = config.RoutineDeliveryReceipt, config.RoutineDeliveryReceipt, ""
		} else {
			run.InjectedAt = s.currentTime().UTC().Format(time.RFC3339)
		}
	}
	var webhookErr error
	if strings.TrimSpace(sched.WebhookURL) != "" {
		if werr := postWebhookWithBackoffs(ctx, bot, sched, run, s.effectiveWebhookBackoffs()); werr != nil {
			webhookErr = fmt.Errorf("webhook delivery failed: %w", werr)
			log.Printf("[scheduler] webhook post failed %s/%s: %v", botID, rid, werr)
			run.Status = "error"
			run.Error = webhookErr.Error()
			if effectiveSlotKind == "once" {
				run.SlotKey = ""
			}
		}
	}
	saved, recErr := s.hub.RecordRoutineRun(run)
	zzSet(recErr == nil, &run, saved)
	if outboundSent == 0 && effectiveDelivery == config.RoutineDeliveryReceipt {
		s.hub.AppendRoutineReceiptWithMeta(botID, sched.Name, run.Output, run.DurationMs, run.CostUSD, run.InputTokens, run.OutputTokens, taskStage, fallbackInfo)
	} else if outboundSent > 0 && fallbackInfo != nil && delivery != config.RoutineDeliveryNone {
		s.notifyRoutineModelFallback(botID, rid, sched, run, fallbackInfo, trigger)
	}
	s.commitWatchState(watchOut.pendingState)
	if webhookErr != nil {
		s.clearWatchFailureBackoff(botID, rid)
		s.notifyRoutineFailureWithOpts(botID, rid, sched, run, trigger, classifyWebhookFailureOptions(webhookErr))
		s.hub.BroadcastRoutineRun(run)
		s.hub.TriggerPostExecutionSync(botID)
		return &run, webhookErr
	}
	if trigger == "schedule" && effectiveSlotKind == "once" {
		s.disableOneShotRoutine(botID, rid, sched)
	}
	s.hub.BroadcastRoutineRun(run)
	s.hub.TriggerPostExecutionSync(botID)
	if outboundSent > 0 {
		log.Printf("[scheduler] done %s/%s in %dms (delivery=%s, suppressed duplicate after %d direct send_message call(s))", botID, rid, run.DurationMs, effectiveDelivery, outboundSent)
	} else {
		log.Printf("[scheduler] done %s/%s in %dms (delivery=%s)", botID, rid, run.DurationMs, effectiveDelivery)
	}
	s.clearRoutineFailureState(botID, rid)
	return &run, nil
}
func (s *Scheduler) resolveRoutineTarget(bot config.BotConfig, sched config.ScheduleConfig) (string, string) {
	harnessUsed, modelUsed := firstNonEmptyString(sched.Harness, bot.Harness), strings.TrimSpace(sched.Model)
	if modelUsed == "" {
		if harnessUsed == strings.TrimSpace(bot.Harness) {
			modelUsed = strings.TrimSpace(bot.Model)
		} else if s != nil && s.hub != nil {
			modelUsed = strings.TrimSpace(s.hub.DefaultModelForHarness(harnessUsed))
		}
	}
	return harnessUsed, modelUsed
}
func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
func higherPeerTargets(cfg *config.HubConfig) []string {
	if cfg == nil || cfg.Sync == nil {
		return nil
	}
	if higherPeers := cfg.Sync.HigherPriorityPeers(); len(higherPeers) > 0 {
		targets := make([]string, 0, len(higherPeers))
		for _, p := range higherPeers {
			if u := strings.TrimRight(strings.TrimSpace(p.URL), "/"); u != "" {
				targets = append(targets, u)
			}
		}
		if len(targets) > 0 {
			return targets
		}
	}
	if cfg.Sync.EffectiveRole() == "standby" {
		if u := strings.TrimRight(strings.TrimSpace(cfg.Sync.PeerURL), "/"); u != "" {
			return []string{u}
		}
		return []string{"__primary__"}
	}
	return nil
}
func (s *Scheduler) hasConcreteHigherTargets() bool {
	cfg := s.hub.Config()
	if cfg == nil || cfg.Sync == nil {
		return false
	}
	if len(cfg.Sync.HigherPriorityPeers()) > 0 {
		return true
	}
	if cfg.Sync.EffectiveRole() != "standby" {
		return false
	}
	if strings.TrimSpace(cfg.Sync.PeerURL) != "" {
		return true
	}
	s.probeMu.Lock()
	hasCustom := s.primaryProbe != nil || s.peerProbe != nil
	s.probeMu.Unlock()
	return hasCustom
}
func (s *Scheduler) runHeartbeatLoop(ctx context.Context) {
	defer s.wg.Done()
	if s.hasConcreteHigherTargets() {
		s.probeHigherPeersOnce(ctx)
	}
	for {
		s.probeMu.Lock()
		interval := s.probeInterval
		s.probeMu.Unlock()
		zzSet(interval <= 0, &interval, defaultProbeInterval)
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			if s.hasConcreteHigherTargets() {
				s.probeHigherPeersOnce(ctx)
			}
		}
	}
}
type probeStatus uint8

const (
	probeOK probeStatus = iota
	probeUnreachable
	probeConfigError
	probeMismatch
)

type probeResult struct {
	status probeStatus
	detail string
}

type parsedPeerTarget struct {
	cleanLink string
	scheme    string
	addr      string
}

func classifyPeerTarget(raw string) (parsedPeerTarget, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return parsedPeerTarget{}, errors.New("empty peer target URL")
	}
	cleanLink, _ := tunnel.ExtractTokenFromLink(trimmed)
	cleanLink = strings.TrimSpace(cleanLink)
	if tunnel.IsMeshURL(cleanLink) {
		return parsedPeerTarget{cleanLink: cleanLink, scheme: "mesh"}, nil
	}
	u, err := url.Parse(cleanLink)
	if err != nil || strings.TrimSpace(u.Scheme) == "" {
		return parsedPeerTarget{}, fmt.Errorf("invalid peer target URL %q", cleanLink)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	switch scheme {
	case "tailcat":
		return parsedPeerTarget{cleanLink: cleanLink, scheme: "tailcat"}, nil
	case "tailscale":
		addr, serr := tunnel.ParseTailscaleLink(cleanLink)
		if serr != nil {
			return parsedPeerTarget{}, fmt.Errorf("invalid tailscale peer URL %q: %w", cleanLink, serr)
		}
		return parsedPeerTarget{cleanLink: cleanLink, scheme: "tailscale", addr: addr}, nil
	case "http", "https":
		host := strings.TrimSpace(u.Host)
		if host == "" {
			return parsedPeerTarget{}, fmt.Errorf("invalid %s peer URL %q: missing host", scheme, cleanLink)
		}
		addr := host
		if _, _, splitErr := net.SplitHostPort(host); splitErr != nil {
			if scheme == "https" {
				addr = net.JoinHostPort(host, "443")
			} else {
				addr = net.JoinHostPort(host, "80")
			}
		}
		return parsedPeerTarget{cleanLink: cleanLink, scheme: scheme, addr: addr}, nil
	default:
		return parsedPeerTarget{}, fmt.Errorf("unsupported peer URL scheme %q in %q", scheme, cleanLink)
	}
}

func checkHigherPeerConfigVeto(cfg *config.HubConfig) string {
	if cfg == nil {
		return ""
	}
	if veto := strings.TrimSpace(cfg.ConfigVetoReason); veto != "" {
		return veto
	}
	if cfg.Sync == nil {
		return ""
	}
	for _, p := range cfg.Sync.HigherPriorityPeers() {
		if p.ProtocolVersion > protocol.CurrentProtocol {
			return fmt.Sprintf("upgrade_required: higher-priority peer %q advertises protocolVersion %d > %d", cmp.Or(p.ID, p.URL), p.ProtocolVersion, protocol.CurrentProtocol)
		}
		if minVer := strings.TrimSpace(p.MinSupportedVersion); minVer != "" && protocol.IsVersionNewer(minVer, protocol.AppVersion) {
			return fmt.Sprintf("upgrade_required: higher-priority peer %q requires minSupportedVersion %s > %s", cmp.Or(p.ID, p.URL), minVer, protocol.AppVersion)
		}
		if _, err := classifyPeerTarget(p.URL); err != nil {
			return fmt.Sprintf("config_error: %s", err.Error())
		}
	}
	return ""
}

func (s *Scheduler) probeHigherPeersOnce(ctx context.Context) (anyAlive bool, minUnreachable time.Duration, hasTargets bool) {
	cfg := s.hub.Config()
	if cfg == nil || cfg.Sync == nil {
		return false, 0, false
	}
	targets := higherPeerTargets(cfg)
	if len(targets) == 0 {
		return false, 0, false
	}
	if veto := checkHigherPeerConfigVeto(cfg); veto != "" {
		s.probeMu.Lock()
		for _, t := range targets {
			delete(s.firstUnreachableAt, t)
		}
		s.probeMu.Unlock()
		s.setElectionVeto(veto)
		return true, 0, true
	}
	if ctx != nil && ctx.Err() != nil {
		return true, 0, true
	}
	s.probeMu.Lock()
	peerProbe, primaryProbe, tsDial := s.peerProbe, s.primaryProbe, s.tailscaleDial
	s.probeMu.Unlock()
	var meshNode *mesh.Node
	if s.hub != nil {
		meshNode = s.hub.MeshNode()
	}
	probeOne := func(peerURL string) probeResult {
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		switch {
		case peerProbe != nil && peerURL != "__primary__":
			if peerProbe(pctx, peerURL) {
				return probeResult{status: probeOK}
			}
			return probeResult{status: probeUnreachable}
		case primaryProbe != nil:
			if primaryProbe(pctx) {
				return probeResult{status: probeOK}
			}
			return probeResult{status: probeUnreachable}
		case peerURL != "__primary__":
			return probeHealthzWithMeshStatus(pctx, peerURL, tsDial, meshNode)
		default:
			return probeResult{status: probeUnreachable}
		}
	}
	results := make([]probeResult, len(targets))
	if len(targets) == 1 {
		results[0] = probeOne(targets[0])
	} else {
		var wg sync.WaitGroup
		for i, target := range targets {
			wg.Add(1)
			go func(idx int, peerURL string) {
				defer wg.Done()
				results[idx] = probeOne(peerURL)
			}(i, target)
		}
		wg.Wait()
	}
	if ctx != nil && ctx.Err() != nil {
		return true, 0, true
	}
	now, targetSet := s.currentTime(), make(map[string]struct{}, len(targets))
	for _, t := range targets {
		targetSet[t] = struct{}{}
	}
	s.probeMu.Lock()
	if s.firstUnreachableAt == nil {
		s.firstUnreachableAt = make(map[string]time.Time)
	}
	for k := range s.firstUnreachableAt {
		if _, ok := targetSet[k]; !ok {
			delete(s.firstUnreachableAt, k)
		}
	}
	firstMin := true
	vetoReason := ""
	for i, target := range targets {
		switch results[i].status {
		case probeOK:
			delete(s.firstUnreachableAt, target)
			anyAlive = true
		case probeConfigError, probeMismatch:
			delete(s.firstUnreachableAt, target)
			anyAlive = true
			if vetoReason == "" {
				vetoReason = results[i].detail
				if vetoReason == "" {
					if results[i].status == probeConfigError {
						vetoReason = fmt.Sprintf("config_error: invalid higher-priority peer target %q", target)
					} else {
						vetoReason = fmt.Sprintf("handshake_mismatch: higher-priority peer %q transport alive but app handshake failed", target)
					}
				}
			}
		default:
			t0, ok := s.firstUnreachableAt[target]
			if !ok || t0.IsZero() || now.Before(t0) {
				t0 = now
				s.firstUnreachableAt[target] = t0
			}
			if unreach := now.Sub(t0); firstMin || unreach < minUnreachable {
				minUnreachable, firstMin = unreach, false
			}
		}
	}
	s.probeMu.Unlock()
	s.setElectionVeto(vetoReason)
	return anyAlive, minUnreachable, true
}
func isMeshPeerTarget(raw string) bool {
	clean, _ := tunnel.ExtractTokenFromLink(strings.TrimSpace(raw))
	return tunnel.IsMeshURL(clean)
}
func hasOnlyMeshTargets(targets []string) bool {
	if len(targets) == 0 {
		return false
	}
	for _, t := range targets {
		if !isMeshPeerTarget(t) {
			return false
		}
	}
	return true
}
func combinedRoutineRequiresBins(bot config.BotConfig, sched config.ScheduleConfig) []string {
	if len(bot.RequiresBins) == 0 && len(sched.RequiresBins) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(bot.RequiresBins)+len(sched.RequiresBins))
	out := make([]string, 0, len(bot.RequiresBins)+len(sched.RequiresBins))
	for _, list := range [][]string{bot.RequiresBins, sched.RequiresBins} {
		for _, raw := range list {
			b := strings.TrimSpace(raw)
			if b == "" {
				continue
			}
			if _, dup := seen[b]; dup {
				continue
			}
			seen[b] = struct{}{}
			out = append(out, b)
		}
	}
	return out
}
func (s *Scheduler) shouldRunScheduled(ctx context.Context, bot config.BotConfig, sched config.ScheduleConfig, slotKey, slotKind string) bool {
	if s.hub != nil && !s.hub.IsClusterSyncReady() {
		if !s.hub.WaitClusterSyncReady(ctx) {
			log.Printf("[scheduler] skipped %s (waiting for initial cluster sync cancelled)", sched.EffectiveID())
			return false
		}
	}
	if slotKey != "" {
		if s.hub.HasMeshRoutineSlotKey(slotKey, slotKind == "once") {
			log.Printf("[scheduler] skipped %s (slotKey=%s already recorded)", sched.EffectiveID(), slotKey)
			return false
		}
	}
	pinnedFallback := false
	if wk := strings.TrimSpace(sched.WorkloadKey); wk != "" {
		if lease, isLocal, isOnline := s.hub.ResolveWorkloadOwner(ctx, wk); lease != nil {
			if isLocal {
				if s.hub.IsLocalPeerClientOnly() {
					log.Printf("[scheduler] skipped %s (local workload %s owner is client_only)", sched.EffectiveID(), wk)
					return false
				}
				return true
			}
			if isOnline {
				log.Printf("[scheduler] yielded %s to active workload %s owner %s", sched.EffectiveID(), wk, lease.OwnerHostID)
				return false
			}
			pinnedFallback = true
			log.Printf("[scheduler] workload %s owner %s offline for %s; falling back", wk, lease.OwnerHostID, sched.EffectiveID())
		}
	}
	if targetDev := strings.TrimSpace(sched.TargetDevice); targetDev != "" && !strings.EqualFold(targetDev, "auto") {
		isLocal, isOnline, canonicalID, displayName := s.hub.ResolveRoutineTargetDeviceInfo(ctx, targetDev)
		if isLocal {
			if s.hub.IsLocalPeerClientOnly() {
				log.Printf("[scheduler] skipped %s (local target device is client_only)", sched.EffectiveID())
				return false
			}
			return true
		}
		if isOnline {
			log.Printf("[scheduler] yielded %s to target device %s", sched.EffectiveID(), canonicalID)
			return false
		}
		if sched.EffectiveFailoverPolicy() != config.RoutineFailoverAuto {
			log.Printf("[scheduler] skipped %s (target device %s offline, failoverPolicy=%s)", sched.EffectiveID(), canonicalID, sched.EffectiveFailoverPolicy())
			s.recordTargetDeviceOfflineSkip(ctx, bot, sched, "schedule", canonicalID, displayName)
			return false
		}
		pinnedFallback = true
		log.Printf("[scheduler] target device %s offline for %s; falling back via failoverPolicy=auto", canonicalID, sched.EffectiveID())
	}
	cfg := s.hub.Config()
	if cfg == nil {
		return true
	}
	targets := higherPeerTargets(cfg)
	useMeshLeader := len(targets) == 0 || (s.hub.MeshNode() != nil && hasOnlyMeshTargets(targets))
	if veto := checkHigherPeerConfigVeto(cfg); veto != "" {
		s.setElectionVeto(veto)
		s.recordElectionVetoBlocked(bot, sched, veto)
		log.Printf("[scheduler] blocked %s (local node vetoed: %s)", sched.EffectiveID(), veto)
		return false
	}
	if veto := s.ElectionVetoReason(); veto != "" {
		if useMeshLeader && isReevaluatableMeshVeto(veto) {
			// Re-evaluate via live mesh leader / island check below before clearing or re-recording.
		} else if !useMeshLeader {
			anyHigherAlive, minUnreachable, hasTargets := s.probeHigherPeersOnce(ctx)
			if v2 := s.ElectionVetoReason(); v2 != "" {
				s.recordElectionVetoBlocked(bot, sched, v2)
				log.Printf("[scheduler] blocked %s (local node vetoed: %s)", sched.EffectiveID(), v2)
				return false
			}
			if !hasTargets {
				return true
			}
			if anyHigherAlive || minUnreachable < cfg.Sync.EffectiveFailoverTimeout() {
				return false
			}
		} else {
			s.recordElectionVetoBlocked(bot, sched, veto)
			log.Printf("[scheduler] blocked %s (local node vetoed: %s)", sched.EffectiveID(), veto)
			return false
		}
	}
	if useMeshLeader {
		isAutoTarget := strings.TrimSpace(sched.TargetDevice) == "" || strings.EqualFold(strings.TrimSpace(sched.TargetDevice), "auto")
		if isAutoTarget && !s.hub.IsHighestConfiguredScheduleDevice() && sched.EffectiveFailoverPolicy() != config.RoutineFailoverAuto {
			log.Printf("[scheduler] standby skipped %s (failoverPolicy=%s)", sched.EffectiveID(), sched.EffectiveFailoverPolicy())
			return false
		}
		reqBins := combinedRoutineRequiresBins(bot, sched)
		isLeader, leaderID, reason := s.hub.IsMeshScheduleLeaderFor(ctx, hub.ScheduleLeaderOptions{RequiresBins: reqBins})
		if !isLeader {
			if isMeshElectionAnomalyReason(reason) {
				s.setElectionVeto(reason)
				s.recordElectionVetoBlocked(bot, sched, reason)
				log.Printf("[scheduler] blocked %s (mesh election anomaly: %s)", sched.EffectiveID(), reason)
			} else {
				if curVeto := s.ElectionVetoReason(); curVeto != "" && isReevaluatableMeshVeto(curVeto) {
					s.setElectionVeto("")
				}
				log.Printf("[scheduler] yielded %s to mesh leader %s (%s)", sched.EffectiveID(), leaderID, reason)
			}
			return false
		}
		higherCount := s.hub.MeshScheduleHigherDeviceCount()
		if pinnedFallback && higherCount == 0 {
			higherCount = 1
		}
		if higherCount > 0 {
			if grace := s.effectiveMeshStandbyGrace(cfg, higherCount); grace > 0 {
				log.Printf("[scheduler] standby waiting %s before taking over %s (higherPeers=%d, slotKey=%s)", grace, sched.EffectiveID(), higherCount, slotKey)
				if !s.waitStandbyGrace(ctx, grace) {
					return false
				}
				if slotKey != "" && s.hub.HasMeshRoutineSlotKey(slotKey, slotKind == "once") {
					log.Printf("[scheduler] skipped %s after standby grace (slotKey=%s already claimed)", sched.EffectiveID(), slotKey)
					return false
				}
				if wk := strings.TrimSpace(sched.WorkloadKey); wk != "" {
					if lease, isLocal, isOnline := s.hub.ResolveWorkloadOwner(ctx, wk); lease != nil && !isLocal && isOnline {
						log.Printf("[scheduler] yielded %s after standby grace to workload %s owner %s", sched.EffectiveID(), wk, lease.OwnerHostID)
						return false
					}
				}
				if targetDev := strings.TrimSpace(sched.TargetDevice); targetDev != "" && !strings.EqualFold(targetDev, "auto") {
					if isLocal, isOnline, canonicalID := s.hub.ResolveRoutineTargetDevice(ctx, targetDev); !isLocal && isOnline {
						log.Printf("[scheduler] yielded %s after standby grace to target device %s", sched.EffectiveID(), canonicalID)
						return false
					}
				}
				isLeader, leaderID, reason = s.hub.IsMeshScheduleLeaderFor(ctx, hub.ScheduleLeaderOptions{RequiresBins: reqBins})
				if !isLeader {
					if isMeshElectionAnomalyReason(reason) {
						s.setElectionVeto(reason)
						s.recordElectionVetoBlocked(bot, sched, reason)
						log.Printf("[scheduler] blocked %s after standby grace (mesh election anomaly: %s)", sched.EffectiveID(), reason)
					} else {
						if curVeto := s.ElectionVetoReason(); curVeto != "" && isReevaluatableMeshVeto(curVeto) {
							s.setElectionVeto("")
						}
						log.Printf("[scheduler] yielded %s after standby grace to mesh leader %s (%s)", sched.EffectiveID(), leaderID, reason)
					}
					return false
				}
				if reason == hub.MeshLeaderReasonIsolatedStandby || (pinnedFallback && reason == "standalone") {
					if isolated, islandReason := s.checkStandbyIsolatedIsland(ctx, cfg); isolated {
						veto := "isolated_island: " + strings.TrimSpace(islandReason)
						s.setElectionVeto(veto)
						s.recordElectionVetoBlocked(bot, sched, veto)
						log.Printf("[scheduler] standby skipped takeover for %s (isolated island: %s)", sched.EffectiveID(), islandReason)
						return false
					}
				}
				log.Printf("[scheduler] standby taking over %s after %s grace (higherPeers=%d)", sched.EffectiveID(), grace, higherCount)
			}
		}
		if curVeto := s.ElectionVetoReason(); curVeto != "" && isReevaluatableMeshVeto(curVeto) {
			s.setElectionVeto("")
		}
		return true
	}
	if sched.EffectiveFailoverPolicy() != config.RoutineFailoverAuto {
		log.Printf("[scheduler] standby skipped %s (failoverPolicy=%s)", sched.EffectiveID(), sched.EffectiveFailoverPolicy())
		return false
	}
	anyHigherAlive, minUnreachable, hasTargets := s.probeHigherPeersOnce(ctx)
	if !hasTargets {
		return true
	}
	if anyHigherAlive {
		if veto := s.ElectionVetoReason(); veto != "" {
			s.recordElectionVetoBlocked(bot, sched, veto)
		}
		return false
	}
	if minUnreachable < cfg.Sync.EffectiveFailoverTimeout() {
		log.Printf("[scheduler] standby waiting for failover timeout before taking over %s (unreachable %s < %s)", sched.EffectiveID(), minUnreachable.Round(time.Second), cfg.Sync.EffectiveFailoverTimeout())
		return false
	}
	if veto := s.ElectionVetoReason(); veto != "" {
		s.recordElectionVetoBlocked(bot, sched, veto)
		log.Printf("[scheduler] blocked takeover for %s (%s)", sched.EffectiveID(), veto)
		return false
	}
	log.Printf("[scheduler] host taking over routine %s (higher-priority peers unreachable for %s)", sched.EffectiveID(), minUnreachable.Round(time.Second))
	return true
}
func (s *Scheduler) effectiveMeshStandbyGrace(cfg *config.HubConfig, higherCount int) time.Duration {
	if higherCount <= 0 {
		return 0
	}
	step := s.standbyGraceStep
	if step <= 0 {
		step = 15 * time.Second
	}
	grace := time.Duration(higherCount) * step
	const maxDefaultGrace = 45 * time.Second
	if s.standbyGraceStep <= 0 && grace > maxDefaultGrace {
		grace = maxDefaultGrace
	}
	if cfg != nil && cfg.Sync != nil && cfg.Sync.FailoverTimeoutSec > 0 {
		if capDur := cfg.Sync.EffectiveFailoverTimeout(); capDur < grace {
			grace = capDur
		}
	}
	return grace
}
func (s *Scheduler) waitStandbyGrace(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	if s.standbyWaitFn != nil {
		return s.standbyWaitFn(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
func parseRelayTCPProbeTarget(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.Contains(trimmed, "://") {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	var defaultPort string
	switch scheme {
	case "https", "wss":
		defaultPort = "443"
	case "http", "ws":
		defaultPort = "80"
	default:
		return "", false
	}
	host := strings.TrimSpace(u.Host)
	if host == "" {
		return "", false
	}
	if _, _, splitErr := net.SplitHostPort(host); splitErr != nil {
		host = net.JoinHostPort(strings.Trim(host, "[]"), defaultPort)
	}
	return host, true
}
func isLoopbackListenAddr(listenAddr string) bool {
	trimmed := strings.TrimSpace(listenAddr)
	if trimmed == "" {
		return false
	}
	host, _, err := net.SplitHostPort(trimmed)
	if err != nil {
		host = trimmed
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
func (s *Scheduler) checkStandbyIsolatedIsland(ctx context.Context, cfg *config.HubConfig) (bool, string) {
	s.probeMu.Lock()
	custom := s.standbyIslandCheck
	s.probeMu.Unlock()
	if custom != nil {
		return custom(ctx)
	}
	if cfg == nil || cfg.Mesh == nil {
		return false, ""
	}
	if relayAddr := cfg.Mesh.EffectiveRelayAddr(); relayAddr != "" {
		if target, ok := parseRelayTCPProbeTarget(relayAddr); ok {
			dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			var d net.Dialer
			conn, err := d.DialContext(dctx, "tcp", target)
			if err != nil {
				return true, fmt.Sprintf("mesh relay %s unreachable", target)
			}
			_ = conn.Close()
			return false, ""
		}
	}
	if !isLoopbackListenAddr(cfg.Mesh.ListenAddr) {
		if len(mesh.CollectLANIPv4s()) == 0 && len(mesh.CollectPublicIPv6s()) == 0 {
			return true, "no active non-loopback network interface"
		}
	}
	return false, ""
}
func probeHealthz(ctx context.Context, peerURL string) bool {
	return probeHealthzWithMeshStatus(ctx, peerURL, nil, nil).status == probeOK
}
func probeHealthzWithDialer(ctx context.Context, peerURL string, tsDial func(context.Context, string) (net.Conn, error)) bool {
	return probeHealthzWithMeshStatus(ctx, peerURL, tsDial, nil).status == probeOK
}
func probeHealthzWithMesh(ctx context.Context, peerURL string, tsDial func(context.Context, string) (net.Conn, error), meshNode *mesh.Node) bool {
	return probeHealthzWithMeshStatus(ctx, peerURL, tsDial, meshNode).status == probeOK
}
func checkTransportAlive(ctx context.Context, target parsedPeerTarget, tsDial func(context.Context, string) (net.Conn, error), meshNode *mesh.Node) bool {
	dctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	switch target.scheme {
	case "http", "https":
		var d net.Dialer
		conn, err := d.DialContext(dctx, "tcp", target.addr)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	case "tailscale":
		var conn net.Conn
		var err error
		if tsDial != nil {
			conn, err = tsDial(dctx, target.addr)
		} else {
			var d net.Dialer
			conn, err = d.DialContext(dctx, "tcp", target.addr)
		}
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	case "mesh":
		if meshNode == nil {
			return false
		}
		pid, _, err := tunnel.ParseMeshLink(target.cleanLink)
		if err != nil || pid == nil || pid.IsZero() {
			return false
		}
		for _, connected := range meshNode.ConnectedPeers() {
			if connected == *pid {
				return true
			}
		}
		return false
	case "tailcat":
		dial, closeClient, err := tunnel.Connect(dctx, target.cleanLink)
		if err != nil {
			return false
		}
		defer func() { _ = closeClient() }()
		conn, err := dial(dctx)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	default:
		return false
	}
}
func isProbeTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
func isTransientProbeError(err error) bool {
	if err == nil {
		return false
	}
	if isProbeTimeoutError(err) || errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "canceled by remote") ||
		strings.Contains(msg, "error code 1028") ||
		strings.Contains(msg, "http2: stream closed") ||
		strings.Contains(msg, "connection reset by peer")
}
var directHealthProbeClient = &http.Client{
	Timeout: 3 * time.Second,
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   2 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   3 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	},
}

func probeHealthzWithMeshStatus(ctx context.Context, peerURL string, tsDial func(context.Context, string) (net.Conn, error), meshNode *mesh.Node) probeResult {
	target, err := classifyPeerTarget(peerURL)
	if err != nil {
		return probeResult{status: probeConfigError, detail: fmt.Sprintf("config_error: %s", err.Error())}
	}
	cli, healthURL := directHealthProbeClient, strings.TrimRight(target.cleanLink, "/")+"/healthz"
	switch target.scheme {
	case "mesh":
		if meshNode == nil {
			return probeResult{status: probeConfigError, detail: fmt.Sprintf("config_error: local node lacks mesh runtime to probe %q", target.cleanLink)}
		}
		mtr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{Node: meshNode, OwnsNode: false, StreamKind: mesh.StreamHTTP})
		if err != nil {
			return probeResult{status: probeConfigError, detail: fmt.Sprintf("config_error: mesh transport init failed for %q: %v", target.cleanLink, err)}
		}
		defer func() { _ = mtr.Close() }()
		tr := &http.Transport{DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return mtr.Dial(dctx, target.cleanLink) }}
		defer tr.CloseIdleConnections()
		cli, healthURL = &http.Client{Timeout: 5 * time.Second, Transport: tr}, "http://mesh.local/healthz"
	case "tailcat":
		dial, closeClient, err := tunnel.Connect(ctx, target.cleanLink)
		if err != nil {
			return probeResult{status: probeUnreachable}
		}
		defer func() { _ = closeClient() }()
		tr := &http.Transport{DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) }}
		defer tr.CloseIdleConnections()
		cli, healthURL = &http.Client{Timeout: 3 * time.Second, Transport: tr}, "http://tailcat.local/healthz"
	case "tailscale":
		tr := &http.Transport{}
		if tsDial != nil {
			targetAddr := target.addr
			tr.DialContext = func(dctx context.Context, _, _ string) (net.Conn, error) { return tsDial(dctx, targetAddr) }
		}
		defer tr.CloseIdleConnections()
		cli, healthURL = &http.Client{Timeout: 3 * time.Second, Transport: tr}, "http://"+target.addr+"/healthz"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return probeResult{status: probeConfigError, detail: fmt.Sprintf("config_error: failed to build probe request for %q: %v", target.cleanLink, err)}
	}
	resp, err := cli.Do(req)
	if err != nil {
		if !isTransientProbeError(err) && checkTransportAlive(ctx, target, tsDial, meshNode) {
			return probeResult{status: probeMismatch, detail: fmt.Sprintf("handshake_mismatch: higher-priority peer %q transport alive but health probe failed: %v", target.cleanLink, err)}
		}
		return probeResult{status: probeUnreachable}
	}
	// Drain small response bodies so net/http returns keep-alive connections to the pool.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if protoHdr := strings.TrimSpace(resp.Header.Get(protocol.HeaderProtocol)); protoHdr != "" {
		if remoteProto, perr := strconv.Atoi(protoHdr); perr == nil && remoteProto > protocol.CurrentProtocol {
			return probeResult{status: probeMismatch, detail: fmt.Sprintf("upgrade_required: higher-priority peer %q advertises protocol %d > %d", target.cleanLink, remoteProto, protocol.CurrentProtocol)}
		}
	}
	if verHdr := strings.TrimSpace(resp.Header.Get(protocol.HeaderVersion)); verHdr != "" && protocol.IsVersionNewer(verHdr, protocol.AppVersion) {
		return probeResult{status: probeMismatch, detail: fmt.Sprintf("upgrade_required: higher-priority peer %q advertises version %s > %s", target.cleanLink, verHdr, protocol.AppVersion)}
	}
	if dateHdr := strings.TrimSpace(resp.Header.Get("Date")); dateHdr != "" {
		if remoteTime, derr := http.ParseTime(dateHdr); derr == nil {
			skew := time.Since(remoteTime)
			if skew < 0 {
				skew = -skew
			}
			const maxAllowedClockSkew = 60 * time.Second
			if skew > maxAllowedClockSkew {
				return probeResult{status: probeMismatch, detail: fmt.Sprintf("clock_skew: higher-priority peer %q clock differs by %s (> %s)", target.cleanLink, skew.Round(time.Second), maxAllowedClockSkew)}
			}
		}
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return probeResult{status: probeOK}
	case http.StatusUpgradeRequired:
		return probeResult{status: probeMismatch, detail: fmt.Sprintf("upgrade_required: higher-priority peer %q returned HTTP 426", target.cleanLink)}
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed:
		return probeResult{status: probeMismatch, detail: fmt.Sprintf("handshake_mismatch: higher-priority peer %q transport alive but returned HTTP %d", target.cleanLink, resp.StatusCode)}
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return probeResult{status: probeUnreachable}
	default:
		if checkTransportAlive(ctx, target, tsDial, meshNode) {
			return probeResult{status: probeMismatch, detail: fmt.Sprintf("handshake_mismatch: higher-priority peer %q transport alive but returned HTTP %d", target.cleanLink, resp.StatusCode)}
		}
		return probeResult{status: probeUnreachable}
	}
}
func isSilentOutput(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return true
	}
	return hub.IsNoReplyMarker(trimmed)
}
func parseDailyAtParts(v string) (int, int, bool) {
	if len(v) != 5 || v[2] != ':' {
		return 0, 0, false
	}
	h1, h2, m1, m2 := v[0], v[1], v[3], v[4]
	if h1 < '0' || h1 > '9' || h2 < '0' || h2 > '9' || m1 < '0' || m1 > '9' || m2 < '0' || m2 > '9' {
		return 0, 0, false
	}
	hh := int(h1-'0')*10 + int(h2-'0')
	mm := int(m1-'0')*10 + int(m2-'0')
	if hh > 23 || mm > 59 {
		return 0, 0, false
	}
	return hh, mm, true
}
func parseDailyAt(v string) bool {
	_, _, ok := parseDailyAtParts(v)
	return ok
}
func nextDailyTime(now time.Time, hhmm string, ranToday bool) time.Time {
	return nextDailyTimeInLocation(now, hhmm, ranToday, time.Local)
}
func nextDailyTimeInLocation(now time.Time, hhmm string, ranToday bool, loc *time.Location) time.Time {
	zzSet(loc == nil, &loc, time.Local)
	hh, mm, valid := parseDailyAtParts(hhmm)
	if !valid {
		hh, _ = strconv.Atoi(hhmm[:2])
		mm, _ = strconv.Atoi(hhmm[3:])
	}
	locNow := now.In(loc)
	if !ranToday {
		if valid {
			if locNow.Hour() == hh && locNow.Minute() == mm {
				return now
			}
		} else if locNow.Format("15:04") == hhmm {
			return now
		}
	}
	todayTarget := time.Date(locNow.Year(), locNow.Month(), locNow.Day(), hh, mm, 0, 0, loc)
	if !ranToday && locNow.Before(todayTarget) {
		return todayTarget
	}
	return todayTarget.AddDate(0, 0, 1)
}
func earliestNonZero(times ...time.Time) time.Time {
	var earliest time.Time
	for _, t := range times {
		if t.IsZero() {
			continue
		}
		zzSet(earliest.IsZero() || t.Before(earliest), &earliest, t)
	}
	return earliest
}
func describeSchedule(spec config.ScheduleConfig) string {
	var parts []string
	if spec.EveryMinutes > 0 {
		parts = append(parts, fmt.Sprintf("every %dm", spec.EveryMinutes))
	}
	if spec.DailyAt != "" {
		parts = append(parts, "daily at "+spec.DailyAt)
	}
	if strings.TrimSpace(spec.Cron) != "" {
		parts = append(parts, "cron "+strings.TrimSpace(spec.Cron))
	}
	if strings.TrimSpace(spec.RunAt) != "" {
		parts = append(parts, "once "+strings.TrimSpace(spec.RunAt))
	}
	if strings.TrimSpace(spec.Timezone) != "" {
		parts = append(parts, "tz "+strings.TrimSpace(spec.Timezone))
	}
	if strings.TrimSpace(spec.WatchCommand) != "" {
		parts = append(parts, "watch")
	}
	if spec.WebhookTrigger {
		parts = append(parts, "webhook")
	}
	return strings.Join(parts, ", ")
}

var webhookHTTPClient, defaultWebhookRetryBackoff = &http.Client{Timeout: 15 * time.Second}, []time.Duration{1 * time.Second, 3 * time.Second}

func postWebhook(ctx context.Context, bot config.BotConfig, sched config.ScheduleConfig, run state.RoutineRun) error {
	return postWebhookWithBackoffs(ctx, bot, sched, run, defaultWebhookRetryBackoff)
}
func postWebhookWithBackoffs(ctx context.Context, bot config.BotConfig, sched config.ScheduleConfig, run state.RoutineRun, backoffs []time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	rawURL := strings.TrimSpace(sched.WebhookURL)
	if rawURL == "" {
		return nil
	}
	parsed, err := url.Parse(rawURL)
	host := rawURL
	if err == nil && parsed.Host != "" {
		host = parsed.Host
	}
	payload := map[string]any{"event": "routine.completed", "botId": bot.ID, "botName": bot.Name, "routineId": sched.EffectiveID(), "routineName": sched.Name, "trigger": run.Trigger, "output": run.Output, "text": fmt.Sprintf("[%s]\n%s", sched.Name, run.Output), "durationMs": run.DurationMs, "finishedAt": run.FinishedAt}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	zzSet(backoffs == nil, &backoffs, defaultWebhookRetryBackoff)
	maxAttempts := len(backoffs) + 1
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if ctx != nil && ctx.Err() != nil {
			return fmt.Errorf("post to %s: %w", host, ctx.Err())
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("build request to %s: %w", host, err)
		}
		req.Header.Set("Content-Type", "application/json")
		if resp, err := webhookHTTPClient.Do(req); err != nil {
			lastErr = &webhookDeliveryError{Host: host, Err: fmt.Errorf("post to %s: %w", host, err)}
			if ctx != nil && ctx.Err() != nil {
				return lastErr
			}
		} else {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode < 300 {
				return nil
			}
			permanent := resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusRequestTimeout
			lastErr = &webhookDeliveryError{Host: host, StatusCode: resp.StatusCode, Permanent: permanent}
			if permanent {
				return lastErr
			}
		}
		if attempt < maxAttempts-1 {
			if delay := backoffs[attempt]; delay > 0 {
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return fmt.Errorf("post to %s: %w", host, ctx.Err())
				case <-timer.C:
				}
			}
		}
	}
	return lastErr
}

package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

const memoryDreamBotID, memoryDreamRoutineID, memoryDreamJobKey = "_system", "memory_dream", "_system/memory_dream"

type dreamScheduledJob struct {
	dailyAt  string
	timezone string
	cancel   context.CancelFunc
	mu       sync.Mutex
	nextAt   time.Time
}

func (j *dreamScheduledJob) setNext(t time.Time) {
	j.mu.Lock()
	j.nextAt = t
	j.mu.Unlock()
}
func (j *dreamScheduledJob) getNext() time.Time {
	j.mu.Lock()
	t := j.nextAt
	j.mu.Unlock()
	return t
}
func (s *Scheduler) syncDreamJobLocked(memCfgEnabled bool, dailyAt string) {
	wantDream := memCfgEnabled && parseDailyAt(dailyAt)
	effTZ := s.defaultTimezone()
	if s.dreamJob != nil && (!wantDream || s.dreamJob.dailyAt != dailyAt || s.dreamJob.timezone != effTZ) {
		s.dreamJob.cancel()
		s.dreamJob = nil
		log.Printf("[scheduler] unarmed memory dream")
	}
	if !wantDream || s.dreamJob != nil {
		return
	}
	dctx, cancel := context.WithCancel(s.ctx)
	now := s.currentTime()
	loc := s.defaultLocation()
	today := now.In(loc).Format("2006-01-02")
	ranToday := s.hub.HasDailyRunOnDateInLocation(memoryDreamBotID, memoryDreamRoutineID, today, loc)
	initNext := nextDailyTimeInLocation(now, dailyAt, ranToday, loc)
	dj := &dreamScheduledJob{dailyAt: dailyAt, timezone: effTZ, cancel: cancel, nextAt: initNext}
	s.dreamJob = dj
	s.wg.Add(1)
	go s.runDreamJob(dctx, dj, initNext)
	log.Printf("[scheduler] armed memory dream (daily at %s)", dailyAt)
}
func (s *Scheduler) DreamNextRunAt() time.Time {
	s.mu.Lock()
	dj := s.dreamJob
	s.mu.Unlock()
	if dj == nil {
		return time.Time{}
	}
	return dj.getNext()
}
func (s *Scheduler) runDreamJob(ctx context.Context, dj *dreamScheduledJob, next time.Time) {
	defer s.wg.Done()
	loc := s.defaultLocation()
	lastDailyDate, today := "", s.currentTime().In(loc).Format("2006-01-02")
	zzSet(s.hub.HasDailyRunOnDateInLocation(memoryDreamBotID, memoryDreamRoutineID, today, loc), &lastDailyDate, today)
	for {
		if next.IsZero() {
			return
		}
		dj.setNext(next)
		firedAt, ok := sleepUntilScheduled(ctx, next, s.currentTime)
		if !ok {
			return
		}
		advanceBase := firedAt
		zzSet(advanceBase.Before(next), &advanceBase, next)
		lastDailyDate = advanceBase.In(loc).Format("2006-01-02")
		scheduledAt, execCtx := next, s.rootCtx()
		s.wg.Add(1)
		go func(schedAt time.Time) {
			defer s.wg.Done()
			if _, err := s.executeMemoryDream(execCtx, schedAt); err != nil && !errors.Is(err, ErrRoutineAlreadyRunning) && !errors.Is(err, hub.ErrHubDraining) && execCtx.Err() == nil {
				log.Printf("[scheduler] memory dream failed: %v", err)
			}
		}(scheduledAt)
		now := s.currentTime()
		zzSet(now.Before(advanceBase), &now, advanceBase)
		curDay := now.In(loc).Format("2006-01-02")
		ranToday := lastDailyDate == curDay || s.hub.HasDailyRunOnDateInLocation(memoryDreamBotID, memoryDreamRoutineID, curDay, loc)
		zzSet(ranToday, &lastDailyDate, curDay)
		next = nextDailyTimeInLocation(now, dj.dailyAt, ranToday, loc)
	}
}
func (s *Scheduler) executeMemoryDream(ctx context.Context, scheduledAt time.Time) (bool, error) {
	if s.hub.IsDraining() {
		return false, hub.ErrHubDraining
	}
	if !s.tryStartRun(memoryDreamJobKey) {
		return false, ErrRoutineAlreadyRunning
	}
	defer s.finishRun(memoryDreamJobKey)
	memCfg := s.hub.MemoryConfig()
	if !memCfg.Enabled || !memCfg.Dream.Enabled {
		return false, nil
	}
	bgModelLabel, slotAt := s.hub.BackgroundModelEffectiveLabel(), scheduledAt
	if slotAt.IsZero() {
		slotAt = s.currentTime()
	}
	slotKey, dreamSched := fmt.Sprintf("%s:%s:daily:%s", memoryDreamBotID, memoryDreamRoutineID, slotAt.In(s.defaultLocation()).Format("2006-01-02")), config.ScheduleConfig{ID: memoryDreamRoutineID, Name: "Memory Dream", DailyAt: memCfg.Dream.DailyAt, FailoverPolicy: config.RoutineFailoverAuto}
	if !s.shouldRunScheduled(ctx, config.BotConfig{}, dreamSched, slotKey, "daily") {
		return false, nil
	}
	log.Printf("[scheduler] firing system memory dream")
	s.hub.RecordMeshRoutineSlotStarted(memoryDreamBotID, memoryDreamRoutineID, slotKey)
	started := s.currentTime()
	results, err := s.hub.RunMemoryDream(ctx, "", false)
	finished := s.currentTime()
	var summaries, errMsgs []string
	for _, r := range results {
		label := r.BotID
		if label == "" && r.Scope != "" {
			label = r.Scope
		}
		if r.Error != "" {
			errMsgs = append(errMsgs, fmt.Sprintf("%s: %s", label, r.Error))
		} else if !r.Skipped && r.Summary != "" {
			summaries = append(summaries, fmt.Sprintf("%s: %s", label, r.Summary))
		}
	}
	status, errStr, recSlotKey := "ok", "", slotKey
	if err != nil {
		status, errStr = "error", err.Error()
		zzSet(isCancelledError(ctx, err), &recSlotKey, "")
	} else if len(errMsgs) > 0 {
		status, errStr = "error", strings.Join(errMsgs, "; ")
	}
	if savedDream, recErr := s.hub.RecordRoutineRun(state.RoutineRun{BotID: memoryDreamBotID, RoutineID: memoryDreamRoutineID, RoutineName: "Memory Dream", Trigger: "schedule", Status: status, Delivery: config.RoutineDeliveryNone, Model: bgModelLabel, Output: strings.Join(summaries, "\n"), Error: errStr, DurationMs: finished.Sub(started).Milliseconds(), StartedAt: started.UTC().Format(state.FixedWidthUTCFormat), FinishedAt: finished.UTC().Format(state.FixedWidthUTCFormat), SlotKey: recSlotKey}); recErr == nil {
		s.hub.BroadcastRoutineRun(savedDream)
	}
	return true, err
}

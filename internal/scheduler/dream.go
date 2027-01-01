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
const memoryDreamNoticeRoutineID, memoryDreamNoticeJobKey = "memory_dream_notice", "_system/memory_dream_notice"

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
func (s *Scheduler) syncDreamNoticeJobLocked(memCfgEnabled bool, noticeAt string) {
	if strings.TrimSpace(noticeAt) == "" {
		noticeAt = hub.DefaultDreamMorningNoticeTime
	}
	wantNotice := memCfgEnabled && parseDailyAt(noticeAt)
	effTZ := s.defaultTimezone()
	if s.dreamNoticeJob != nil && (!wantNotice || s.dreamNoticeJob.dailyAt != noticeAt || s.dreamNoticeJob.timezone != effTZ) {
		s.dreamNoticeJob.cancel()
		s.dreamNoticeJob = nil
		log.Printf("[scheduler] unarmed memory dream morning notice")
	}
	if !wantNotice || s.dreamNoticeJob != nil {
		return
	}
	dctx, cancel := context.WithCancel(s.ctx)
	now := s.currentTime()
	loc := s.defaultLocation()
	today := now.In(loc).Format("2006-01-02")
	ranToday := s.hub.HasDailyRunOnDateInLocation(memoryDreamBotID, memoryDreamNoticeRoutineID, today, loc)
	initNext := nextDailyTimeInLocation(now, noticeAt, ranToday, loc)
	dj := &dreamScheduledJob{dailyAt: noticeAt, timezone: effTZ, cancel: cancel, nextAt: initNext}
	s.dreamNoticeJob = dj
	s.wg.Add(1)
	go s.runDreamNoticeJob(dctx, dj, initNext)
	log.Printf("[scheduler] armed memory dream morning notice (daily at %s)", noticeAt)
}
func (s *Scheduler) DreamNoticeNextRunAt() time.Time {
	s.mu.Lock()
	dj := s.dreamNoticeJob
	s.mu.Unlock()
	if dj == nil {
		return time.Time{}
	}
	return dj.getNext()
}
func (s *Scheduler) runDreamNoticeJob(ctx context.Context, dj *dreamScheduledJob, next time.Time) {
	defer s.wg.Done()
	loc := s.defaultLocation()
	lastDailyDate, today := "", s.currentTime().In(loc).Format("2006-01-02")
	zzSet(s.hub.HasDailyRunOnDateInLocation(memoryDreamBotID, memoryDreamNoticeRoutineID, today, loc), &lastDailyDate, today)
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
			if _, err := s.executeMemoryDreamNotice(execCtx, schedAt); err != nil && !errors.Is(err, ErrRoutineAlreadyRunning) && !errors.Is(err, hub.ErrHubDraining) && execCtx.Err() == nil {
				log.Printf("[scheduler] memory dream morning notice failed: %v", err)
			}
		}(scheduledAt)
		now := s.currentTime()
		zzSet(now.Before(advanceBase), &now, advanceBase)
		curDay := now.In(loc).Format("2006-01-02")
		ranToday := lastDailyDate == curDay || s.hub.HasDailyRunOnDateInLocation(memoryDreamBotID, memoryDreamNoticeRoutineID, curDay, loc)
		zzSet(ranToday, &lastDailyDate, curDay)
		next = nextDailyTimeInLocation(now, dj.dailyAt, ranToday, loc)
	}
}
func (s *Scheduler) executeMemoryDreamNotice(ctx context.Context, scheduledAt time.Time) (bool, error) {
	if s.hub.IsDraining() {
		return false, hub.ErrHubDraining
	}
	if !s.tryStartRun(memoryDreamNoticeJobKey) {
		return false, ErrRoutineAlreadyRunning
	}
	defer s.finishRun(memoryDreamNoticeJobKey)
	memCfg := s.hub.MemoryConfig()
	if !memCfg.Enabled || !memCfg.Dream.Enabled {
		return false, nil
	}
	if len(s.hub.ListPendingDreamGlobalNotices()) == 0 {
		return false, nil
	}
	slotAt := scheduledAt
	if slotAt.IsZero() {
		slotAt = s.currentTime()
	}
	slotKey := fmt.Sprintf("%s:%s:daily:%s", memoryDreamBotID, memoryDreamNoticeRoutineID, slotAt.In(s.defaultLocation()).Format("2006-01-02"))
	noticeSched := config.ScheduleConfig{ID: memoryDreamNoticeRoutineID, Name: "Dream Morning Notice", DailyAt: hub.DefaultDreamMorningNoticeTime, FailoverPolicy: config.RoutineFailoverAuto}
	if !s.shouldRunScheduled(ctx, config.BotConfig{ID: memoryDreamBotID}, noticeSched, slotKey, "daily") {
		return false, nil
	}
	s.hub.RecordMeshRoutineSlotStarted(memoryDreamBotID, memoryDreamNoticeRoutineID, slotKey)
	started := s.currentTime()
	flushed, err := s.hub.FlushPendingDreamGlobalNotices(ctx, started)
	finished := s.currentTime()
	if flushed == 0 && err == nil {
		return false, nil
	}
	status, errStr, recSlotKey := "ok", "", slotKey
	if err != nil {
		status, errStr = "error", err.Error()
		zzSet(isCancelledError(ctx, err), &recSlotKey, "")
	}
	savedRun := state.RoutineRun{
		BotID:       memoryDreamBotID,
		RoutineID:   memoryDreamNoticeRoutineID,
		RoutineName: "Dream Morning Notice",
		Trigger:     "schedule",
		Status:      status,
		Delivery:    config.RoutineDeliveryNone,
		Output:      fmt.Sprintf("Delivered %d auto-activated global rule notice(s)", flushed),
		Error:       errStr,
		DurationMs:  finished.Sub(started).Milliseconds(),
		StartedAt:   started.UTC().Format(state.FixedWidthUTCFormat),
		FinishedAt:  finished.UTC().Format(state.FixedWidthUTCFormat),
		SlotKey:     recSlotKey,
	}
	if saved, recErr := s.hub.RecordRoutineRun(savedRun); recErr == nil {
		savedRun = saved
		s.hub.BroadcastRoutineRun(saved)
	}
	if status == "ok" {
		s.clearRoutineFailureState(memoryDreamBotID, memoryDreamNoticeRoutineID)
	} else if !isCancelledError(ctx, err) {
		s.notifySystemJobFailure(memoryDreamNoticeRoutineID, "Dream Morning Notice", savedRun, RoutineFailureCodeDreamNoticeError, errStr)
	}
	return flushed > 0, err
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
	if !s.shouldRunScheduled(ctx, config.BotConfig{ID: memoryDreamBotID}, dreamSched, slotKey, "daily") {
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
		for _, pr := range r.ProjectResults {
			projLabel := strings.TrimSpace(pr.ProjectID)
			switch {
			case label != "" && projLabel != "":
				projLabel = fmt.Sprintf("%s/project:%s", label, projLabel)
			case projLabel != "":
				projLabel = "project:" + projLabel
			default:
				projLabel = label
			}
			if pr.Error != "" {
				errMsgs = append(errMsgs, fmt.Sprintf("%s: %s", projLabel, pr.Error))
			} else if !pr.Skipped && pr.Summary != "" {
				summaries = append(summaries, fmt.Sprintf("%s: %s", projLabel, pr.Summary))
			}
		}
	}
	status, errStr, recSlotKey := "ok", "", slotKey
	if err != nil {
		status, errStr = "error", err.Error()
		zzSet(isCancelledError(ctx, err), &recSlotKey, "")
	} else if len(errMsgs) > 0 {
		status, errStr = "error", strings.Join(errMsgs, "; ")
		err = errors.New(errStr)
	}
	savedDream := state.RoutineRun{
		BotID:       memoryDreamBotID,
		RoutineID:   memoryDreamRoutineID,
		RoutineName: "Memory Dream",
		Trigger:     "schedule",
		Status:      status,
		Delivery:    config.RoutineDeliveryNone,
		Model:       bgModelLabel,
		Output:      strings.Join(summaries, "\n"),
		Error:       errStr,
		DurationMs:  finished.Sub(started).Milliseconds(),
		StartedAt:   started.UTC().Format(state.FixedWidthUTCFormat),
		FinishedAt:  finished.UTC().Format(state.FixedWidthUTCFormat),
		SlotKey:     recSlotKey,
	}
	if saved, recErr := s.hub.RecordRoutineRun(savedDream); recErr == nil {
		savedDream = saved
		s.hub.BroadcastRoutineRun(saved)
	}
	if status == "ok" {
		s.clearRoutineFailureState(memoryDreamBotID, memoryDreamRoutineID)
	} else if !isCancelledError(ctx, err) {
		s.notifySystemJobFailure(memoryDreamRoutineID, "Memory Dream", savedDream, RoutineFailureCodeDreamError, errStr)
	}
	return true, err
}

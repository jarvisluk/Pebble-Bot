package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"context"
	"fmt"
	"io"
	"log"
	"testing"
	"time"
)

func silenceSchedulerLogs(b *testing.B) func() {
	b.Helper()
	prev := log.Writer()
	log.SetOutput(io.Discard)
	return func() { log.SetOutput(prev) }
}

func newPerf20270101aScheduler(numBots, schedsPerBot int) (*Scheduler, context.CancelFunc) {
	bots := make([]config.BotConfig, 0, numBots)
	for b := 0; b < numBots; b++ {
		scheds := make([]config.ScheduleConfig, 0, schedsPerBot)
		for i := 0; i < schedsPerBot; i++ {
			id := fmt.Sprintf("r-%d-%d", b, i)
			switch i % 3 {
			case 0:
				scheds = append(scheds, config.ScheduleConfig{
					ID:           id,
					Name:         id,
					EveryMinutes: 15,
					Prompt:       "ping",
					Timezone:     "UTC",
				})
			case 1:
				scheds = append(scheds, config.ScheduleConfig{
					ID:       id,
					Name:     id,
					DailyAt:  "09:30",
					Prompt:   "daily",
					Timezone: "Asia/Tokyo",
				})
			default:
				scheds = append(scheds, config.ScheduleConfig{
					ID:       id,
					Name:     id,
					Cron:     "*/5 * * * *",
					Prompt:   "cron",
					Timezone: "UTC",
				})
			}
		}
		bots = append(bots, config.BotConfig{
			ID:        fmt.Sprintf("bot-%d", b),
			Name:      fmt.Sprintf("Bot %d", b),
			Schedules: scheds,
		})
	}
	cfg := &config.HubConfig{Bots: bots}
	h := hub.New(cfg, nil, nil, nil)
	s := New(h)
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.ctx = ctx
	s.mu.Unlock()
	return s, func() {
		cancel()
		s.Wait()
		h.Close()
	}
}

func BenchmarkPerf20270101aSchedulerSyncSteady(b *testing.B) {
	defer silenceSchedulerLogs(b)()
	s, cleanup := newPerf20270101aScheduler(8, 6)
	defer cleanup()
	// Warm up armed jobs.
	s.Sync()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Sync()
	}
}

func BenchmarkPerf20270101aSchedulerSyncCold(b *testing.B) {
	defer silenceSchedulerLogs(b)()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		s, cleanup := newPerf20270101aScheduler(4, 5)
		b.StartTimer()
		s.Sync()
		b.StopTimer()
		cleanup()
		b.StartTimer()
	}
}

func BenchmarkPerf20270101aSchedulerComputeNext(b *testing.B) {
	defer silenceSchedulerLogs(b)()
	s, cleanup := newPerf20270101aScheduler(1, 1)
	defer cleanup()
	spec := config.ScheduleConfig{
		ID:           "r-cron",
		EveryMinutes: 15,
		DailyAt:      "09:30",
		Cron:         "*/5 * * * *",
		Timezone:     "Asia/Tokyo",
	}
	now := time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, _, next := s.computeNext("bot-0", spec, now)
		if next.IsZero() {
			b.Fatal("expected non-zero next time")
		}
	}
}

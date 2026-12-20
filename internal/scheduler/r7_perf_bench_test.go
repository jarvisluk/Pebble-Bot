package scheduler

import (
	"bot-hub/internal/config"
	"testing"
	"time"
)

func BenchmarkR7ParseDailyAt(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !parseDailyAt("09:30") {
			b.Fatal("expected true")
		}
	}
}

func BenchmarkR7NextDailyTimeInLocation(b *testing.B) {
	loc := scheduleLocation("Asia/Tokyo")
	now := time.Date(2026, 12, 18, 9, 29, 45, 0, loc)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		nt := nextDailyTimeInLocation(now, "09:30", false, loc)
		if nt.IsZero() {
			b.Fatal("expected non-zero")
		}
	}
}

func BenchmarkR7BuildRoutineSlotKey(b *testing.B) {
	sched := config.ScheduleConfig{
		ID:           "morning-digest",
		Cron:         "*/5 * * * *",
		EveryMinutes: 15,
	}
	slotAt := time.Date(2026, 12, 18, 9, 30, 12, 0, time.UTC)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		k := buildRoutineSlotKey("bot-alpha", "morning-digest", sched, slotAt, "cron")
		if k == "" {
			b.Fatal("expected non-empty key")
		}
	}
}

func BenchmarkR7ComputeNextCron(b *testing.B) {
	s := &Scheduler{nowFn: time.Now}
	sched := config.ScheduleConfig{
		ID:           "hourly-check",
		Cron:         "15 */2 * * 1-5",
		EveryMinutes: 30,
		Timezone:     "Asia/Tokyo",
	}
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, _, next := s.computeNext("bot-alpha", sched, now)
		if next.IsZero() {
			b.Fatal("expected non-zero next")
		}
	}
}

func TestR7DailyAtAndSlotKeyEdgeCases(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		v    string
		want bool
	}{
		{"00:00", true},
		{"09:30", true},
		{"23:59", true},
		{"24:00", false},
		{"12:60", false},
		{"9:30", false},
		{"-1:00", false},
		{"ab:cd", false},
	} {
		if got := parseDailyAt(tc.v); got != tc.want {
			t.Errorf("parseDailyAt(%q) = %v, want %v", tc.v, got, tc.want)
		}
	}
	now := time.Date(2026, 12, 18, 9, 30, 15, 0, time.UTC)
	if got := nextDailyTimeInLocation(now, "09:30", false, time.UTC); !got.Equal(now) {
		t.Errorf("expected immediate match at 09:30, got %v", got)
	}
	if got := nextDailyTimeInLocation(now, "09:30", true, time.UTC); !got.Equal(time.Date(2026, 12, 19, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("expected next day when ranToday=true, got %v", got)
	}
	key := buildRoutineSlotKey("bot-1", "r-1", config.ScheduleConfig{Cron: "*/5 * * * *"}, now, "cron")
	if key != "bot-1:r-1:cron:2026-12-18T09:30" {
		t.Errorf("unexpected slot key: %q", key)
	}
}

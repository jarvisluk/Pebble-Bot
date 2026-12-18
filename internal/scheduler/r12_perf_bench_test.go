package scheduler

import (
	"bot-hub/internal/config"
	"testing"
	"time"
)

func BenchmarkR12_ScheduleConfigEqual(b *testing.B) {
	en := true
	a := config.ScheduleConfig{
		ID:           "daily-check",
		Name:         "Daily Check",
		DailyAt:      "09:00",
		Cron:         "0 9 * * *",
		Prompt:       "Summarize updates",
		Harness:      "claude",
		Model:        "sonnet",
		Timezone:     "Asia/Tokyo",
		EnvRefs:      []string{"GH_TOKEN", "OPENAI_API_KEY"},
		RequiresBins: []string{"git", "gh"},
		Enabled:      &en,
	}
	en2 := true
	c := a
	c.Enabled = &en2
	c.EnvRefs = []string{"GH_TOKEN", "OPENAI_API_KEY"}
	c.RequiresBins = []string{"git", "gh"}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !scheduleConfigsEqual(a, c) {
			b.Fatal("expected equal")
		}
	}
}

func BenchmarkR12_FormatDateYYYYMMDD(b *testing.B) {
	now := time.Date(2026, 12, 18, 11, 30, 0, 0, time.UTC)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := formatDateYYYYMMDD(now)
		if len(s) != 10 {
			b.Fatal("unexpected date")
		}
	}
}

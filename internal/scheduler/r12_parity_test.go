package scheduler

import (
	"bot-hub/internal/config"
	"reflect"
	"testing"
	"time"
)

func TestR12_ScheduleHelpersParity(t *testing.T) {
	t.Parallel()
	enT, enF := true, false
	base := config.ScheduleConfig{
		ID:           "r1",
		Name:         "Routine",
		DailyAt:      "09:00",
		EnvRefs:      []string{"A", "B"},
		RequiresBins: []string{"git"},
		Enabled:      &enT,
	}
	same := base
	enT2 := true
	same.Enabled = &enT2
	same.EnvRefs = []string{"A", "B"}
	same.RequiresBins = []string{"git"}

	diffEnabled := base
	diffEnabled.Enabled = &enF

	diffNilSlice := base
	diffNilSlice.EnvRefs = nil

	for i, other := range []config.ScheduleConfig{same, diffEnabled, diffNilSlice} {
		got := scheduleConfigsEqual(base, other)
		want := reflect.DeepEqual(base, other)
		if got != want {
			t.Fatalf("case %d: got %v, want %v", i, got, want)
		}
	}

	dates := []time.Time{
		time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC),
		time.Date(1999, 10, 10, 12, 0, 0, 0, time.UTC),
	}
	for _, d := range dates {
		if got, want := formatDateYYYYMMDD(d), d.Format("2006-01-02"); got != want {
			t.Fatalf("formatDateYYYYMMDD(%v) = %q, want %q", d, got, want)
		}
	}
}

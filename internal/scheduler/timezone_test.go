package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDailySlotKeyLocalDateAcrossTimezoneShift(t *testing.T) {
	t.Parallel()
	// 2026-12-20 01:00 UTC is 2026-12-20 09:00 CST in Asia/Shanghai,
	// and 2026-12-20 17:00 UTC is 2026-12-20 09:00 PST in America/Los_Angeles.
	// Both are the SAME local calendar date (2026-12-20), so a mid-day travel
	// switch must produce the exact same daily slotKey (no double-fire).
	sched := config.ScheduleConfig{ID: "morning", Name: "Morning", DailyAt: "09:00"}

	slotShanghai := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	slotLA := time.Date(2026, 12, 20, 17, 0, 0, 0, time.UTC)

	keySH := buildRoutineSlotKeyInTZ("ops", "morning", sched, slotShanghai, "daily", "Asia/Shanghai")
	keyLA := buildRoutineSlotKeyInTZ("ops", "morning", sched, slotLA, "daily", "America/Los_Angeles")
	want := "ops:morning:daily:2026-12-20"
	if keySH != want {
		t.Fatalf("Shanghai daily slotKey = %q, want %q", keySH, want)
	}
	if keyLA != want {
		t.Fatalf("LA daily slotKey = %q, want %q", keyLA, want)
	}

	// Explicit routine timezone overrides defaultTimezone.
	schedTokyo := config.ScheduleConfig{ID: "morning", Name: "Morning", DailyAt: "09:00", Timezone: "Asia/Tokyo"}
	// 2026-12-19 23:30 UTC is already 2026-12-20 08:30 JST in Tokyo.
	keyTYO := buildRoutineSlotKeyInTZ("ops", "morning", schedTokyo, time.Date(2026, 12, 19, 23, 30, 0, 0, time.UTC), "daily", "America/Los_Angeles")
	if keyTYO != want {
		t.Fatalf("Tokyo override daily slotKey = %q, want %q", keyTYO, want)
	}

	// Interval and once remain keyed on UTC instants.
	intSched := config.ScheduleConfig{ID: "poll", EveryMinutes: 15}
	if got := buildRoutineSlotKeyInTZ("ops", "poll", intSched, time.Date(2026, 12, 20, 1, 7, 30, 0, time.UTC), "interval", "Asia/Shanghai"); got != "ops:poll:interval:2026-12-20T01:00" {
		t.Fatalf("interval slotKey = %q, want UTC instant ops:poll:interval:2026-12-20T01:00", got)
	}
	onceSched := config.ScheduleConfig{ID: "once1", RunAt: "2026-12-20T09:00:00+08:00"}
	if got := buildRoutineSlotKeyInTZ("ops", "once1", onceSched, time.Date(2026, 12, 20, 1, 0, 5, 0, time.UTC), "once", "Asia/Shanghai"); got != "ops:once1:once:2026-12-20T01:00:05" {
		t.Fatalf("once slotKey = %q, want UTC instant ops:once1:once:2026-12-20T01:00:05", got)
	}
}

func TestScheduleLocationFallbackAndWarning(t *testing.T) {
	// Empty routine TZ with empty defaultTZ must safely fall back to node local timezone (time.Local).
	if got := scheduleLocationWithDefault("", ""); got != time.Local {
		t.Fatalf("empty/empty scheduleLocationWithDefault = %v, want time.Local", got)
	}
	if got := scheduleLocationWithDefault("", "Asia/Shanghai"); got.String() != "Asia/Shanghai" {
		t.Fatalf("empty/default scheduleLocationWithDefault = %v, want Asia/Shanghai", got)
	}

	var buf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(origOut)

	got := scheduleLocationWithDefault("Mars/Olympus", "Asia/Shanghai")
	if got.String() != "Asia/Shanghai" {
		t.Fatalf("invalid tz fallback = %v, want Asia/Shanghai", got)
	}
	if !strings.Contains(buf.String(), "WARN") || !strings.Contains(buf.String(), "Mars/Olympus") {
		t.Fatalf("expected WARN log for invalid schedule timezone, got %q", buf.String())
	}

	gotLocal := scheduleLocationWithDefault("Mars/Olympus", "")
	if gotLocal != time.Local {
		t.Fatalf("invalid tz with empty default fallback = %v, want time.Local", gotLocal)
	}
}

func TestSchedulerRearmsInheritedRoutineOnDefaultTimezoneChange(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatalf("open state: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := &config.HubConfig{
		ProjectRoot:     tmp,
		SharedDir:       filepath.Join(tmp, "_shared"),
		StateFile:       filepath.Join(tmp, "hub.db"),
		DefaultTimezone: "Asia/Shanghai",
		Bots: []config.BotConfig{{
			ID:        "ops",
			Name:      "Ops",
			Workspace: filepath.Join(tmp, "ops"),
			Harness:   "opencode",
			Schedules: []config.ScheduleConfig{
				{ID: "inherit-morning", Name: "Morning", DailyAt: "09:00", Prompt: "hello"},
				{ID: "pinned-tokyo", Name: "Tokyo", DailyAt: "09:00", Timezone: "Asia/Tokyo", Prompt: "tokyo"},
			},
		}},
	}
	h := hub.New(cfg, st, nil, harness.NewDefaultRegistry(cfg))
	s := New(h)
	fixedNow := time.Date(2026, 12, 20, 0, 30, 0, 0, time.UTC) // 08:30 CST, 09:30 JST, 16:30 PST (Dec 19)
	s.nowFn = func() time.Time { return fixedNow }
	h.SetOnSchedulesChanged(s.Sync)

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	s.Start(ctx)

	shLoc, _ := time.LoadLocation("Asia/Shanghai")
	laLoc, _ := time.LoadLocation("America/Los_Angeles")
	tyoLoc, _ := time.LoadLocation("Asia/Tokyo")

	statusBefore := s.Status("ops")
	inheritNext1, err := time.Parse(time.RFC3339, statusBefore["inherit-morning"].NextRunAt)
	if err != nil {
		t.Fatalf("parse inherit next1: %v", err)
	}
	if inheritNext1.In(shLoc).Format("2006-01-02 15:04") != "2026-12-20 09:00" {
		t.Fatalf("inherit-morning next1 in Shanghai = %s, want 2026-12-20 09:00", inheritNext1.In(shLoc).Format("2006-01-02 15:04"))
	}
	pinnedNext1, err := time.Parse(time.RFC3339, statusBefore["pinned-tokyo"].NextRunAt)
	if err != nil {
		t.Fatalf("parse pinned next1: %v", err)
	}
	if pinnedNext1.In(tyoLoc).Format("15:04") != "09:00" {
		t.Fatalf("pinned-tokyo next1 in Tokyo = %s, want 09:00", pinnedNext1.In(tyoLoc).Format("15:04"))
	}

	// Switch cluster defaultTimezone to America/Los_Angeles -> inherit-morning must re-arm automatically!
	if err := h.SetDefaultTimezone("America/Los_Angeles"); err != nil {
		t.Fatalf("SetDefaultTimezone: %v", err)
	}

	statusAfter := s.Status("ops")
	inheritNext2, err := time.Parse(time.RFC3339, statusAfter["inherit-morning"].NextRunAt)
	if err != nil {
		t.Fatalf("parse inherit next2: %v", err)
	}
	if inheritNext2.In(laLoc).Format("2006-01-02 15:04") != "2026-12-20 09:00" {
		t.Fatalf("inherit-morning next2 in LA = %s, want 2026-12-20 09:00", inheritNext2.In(laLoc).Format("2006-01-02 15:04"))
	}
	if inheritNext2.Equal(inheritNext1) {
		t.Fatalf("expected inherit-morning NextRunAt to change after defaultTimezone update")
	}

	// Pinned routine must remain anchored to Tokyo.
	pinnedNext2, err := time.Parse(time.RFC3339, statusAfter["pinned-tokyo"].NextRunAt)
	if err != nil {
		t.Fatalf("parse pinned next2: %v", err)
	}
	if !pinnedNext2.Equal(pinnedNext1) {
		t.Fatalf("pinned-tokyo NextRunAt changed unexpectedly: %v -> %v", pinnedNext1, pinnedNext2)
	}
}

func TestAllowRoutineTriageUsesDefaultLocation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatalf("open state: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{
		ProjectRoot:     tmp,
		SharedDir:       filepath.Join(tmp, "_shared"),
		StateFile:       filepath.Join(tmp, "hub.db"),
		DefaultTimezone: "UTC",
		Bots:            []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}},
	}
	h := hub.New(cfg, st, nil, harness.NewDefaultRegistry(cfg))
	s := New(h)
	day1Late := time.Date(2026, 12, 20, 23, 30, 0, 0, time.UTC)
	day2Early := time.Date(2026, 12, 21, 0, 30, 0, 0, time.UTC)
	if !s.allowRoutineTriage("bot/r", "err1", day1Late) {
		t.Fatal("first triage on day1 should be allowed")
	}
	if !s.allowRoutineTriage("bot/r", "err2", day1Late) {
		t.Fatal("second triage on day1 should be allowed")
	}
	if s.allowRoutineTriage("bot/r", "err3", day1Late) {
		t.Fatal("third triage on day1 should be blocked by daily cap")
	}
	if !s.allowRoutineTriage("bot/r", "err3", day2Early) {
		t.Fatal("first triage on day2 UTC should be allowed after daily cap reset")
	}
}

package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMessageTimestampFormattingWithDefaultTimezone(t *testing.T) {
	shLoc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("LoadLocation Asia/Shanghai: %v", err)
	}
	laLoc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatalf("LoadLocation America/Los_Angeles: %v", err)
	}

	routineReceipts := []state.RoutineRun{{
		RoutineID:   "r1",
		RoutineName: "Digest",
		FinishedAt:  "2026-12-20T01:00:00Z",
		Output:      "ok",
	}}
	gotSH := formatRoutineReceiptsPrefixInLocation(routineReceipts, shLoc)
	if !strings.Contains(gotSH, "[Digest @ 12-20 09:00 CST]") {
		t.Fatalf("expected Shanghai CST receipt timestamp, got:\n%s", gotSH)
	}
	gotLA := formatRoutineReceiptsPrefixInLocation(routineReceipts, laLoc)
	if !strings.Contains(gotLA, "[Digest @ 12-19 17:00 PST]") {
		t.Fatalf("expected LA PST receipt timestamp, got:\n%s", gotLA)
	}

	taskReceipts := []state.BotTask{{
		ID:         "tsk_1",
		Title:      "Audit",
		FinishedAt: "2026-12-20T01:00:00Z",
		Output:     "done",
	}}
	gotTask := formatTaskReceiptsPrefixInLocation(taskReceipts, shLoc)
	if !strings.Contains(gotTask, "[Audit (tsk_1) @ 12-20 09:00 CST]") {
		t.Fatalf("expected Shanghai CST task receipt timestamp, got:\n%s", gotTask)
	}

	seedLine := formatSeedMessageLineInLocation(state.ChatMessage{
		Role:      "user",
		Text:      "hello",
		CreatedAt: "2026-12-20T01:00:00Z",
	}, shLoc)
	if !strings.Contains(seedLine, "[12-20 09:00 CST]") {
		t.Fatalf("expected Shanghai CST seed timestamp, got %q", seedLine)
	}
}

func TestSetDefaultTimezoneSyncAndMigratePinnedRoutines(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "bots.json")
	cfg := &config.HubConfig{
		ProjectRoot:     tmp,
		ConfigPath:      cfgPath,
		SharedDir:       filepath.Join(tmp, "_shared"),
		StateFile:       filepath.Join(tmp, "hub.db"),
		DefaultTimezone: "Asia/Shanghai",
		Bots: []config.BotConfig{{
			ID:        "ops",
			Name:      "Ops",
			Workspace: filepath.Join(tmp, "ops"),
			Harness:   "opencode",
			Schedules: []config.ScheduleConfig{
				{ID: "inherit-daily", Name: "Inherit", DailyAt: "09:00", Prompt: "a"},
				{ID: "sh-daily", Name: "SH Daily", DailyAt: "10:00", Timezone: "Asia/Shanghai", Prompt: "b"},
				{ID: "tp-cron", Name: "TP Cron", Cron: "0 11 * * *", Timezone: "Asia/Taipei", Prompt: "c"},
				{ID: "ny-daily", Name: "NY Daily", DailyAt: "08:00", Timezone: "America/New_York", Prompt: "d"},
				{ID: "interval-only", Name: "Interval", EveryMinutes: 30, Timezone: "Asia/Shanghai", Prompt: "e"},
			},
		}},
	}
	rawBytes, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("marshal cfg: %v", err)
	}
	if err := os.WriteFile(cfgPath, rawBytes, 0o600); err != nil {
		t.Fatalf("write cfg: %v", err)
	}
	st, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatalf("open state: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := New(cfg, st, nil, harness.NewDefaultRegistry(cfg))
	t.Cleanup(func() { _ = h.FlushConfigPersistNoSync() })

	var schedChanges atomic.Int32
	h.SetOnSchedulesChanged(func() { schedChanges.Add(1) })

	// Verify initial routine timezone summary.
	summary := h.RoutineTimezoneSummary()
	if summary.TotalClockRoutines != 4 || summary.InheritCount != 1 || len(summary.Pinned) != 3 {
		t.Fatalf("unexpected initial summary: %+v", summary)
	}

	// Switch defaultTimezone to Asia/Tokyo and migrate pinned UTC+8 routines to inherit ("").
	if err := h.SetDefaultTimezone("Asia/Tokyo"); err != nil {
		t.Fatalf("SetDefaultTimezone: %v", err)
	}
	if h.DefaultTimezone() != "Asia/Tokyo" || h.DefaultTimezoneUpdatedAt() == "" {
		t.Fatalf("unexpected defaultTimezone after set: tz=%q at=%q", h.DefaultTimezone(), h.DefaultTimezoneUpdatedAt())
	}
	if schedChanges.Load() < 1 {
		t.Fatal("expected SetDefaultTimezone to notify schedules changed")
	}

	migrated, err := h.MigratePinnedRoutineTimezones("Asia/Shanghai", "Asia/Tokyo", config.RoutineTimezoneSyncInherit)
	if err != nil {
		t.Fatalf("MigratePinnedRoutineTimezones inherit: %v", err)
	}
	if migrated != 2 {
		t.Fatalf("migrated = %d, want 2 (sh-daily + tp-cron)", migrated)
	}

	routines, err := h.ListRoutines("ops")
	if err != nil {
		t.Fatalf("ListRoutines: %v", err)
	}
	byID := make(map[string]config.ScheduleConfig, len(routines))
	for _, r := range routines {
		byID[r.EffectiveID()] = r
	}
	if byID["sh-daily"].Timezone != "" {
		t.Fatalf("sh-daily timezone = %q, want empty (inherit)", byID["sh-daily"].Timezone)
	}
	if byID["tp-cron"].Timezone != "" {
		t.Fatalf("tp-cron timezone = %q, want empty (inherit)", byID["tp-cron"].Timezone)
	}
	if byID["ny-daily"].Timezone != "America/New_York" {
		t.Fatalf("ny-daily timezone = %q, want America/New_York unchanged", byID["ny-daily"].Timezone)
	}
	if byID["interval-only"].Timezone != "Asia/Shanghai" {
		t.Fatalf("interval-only timezone = %q, want unchanged (not clock-based)", byID["interval-only"].Timezone)
	}

	// Verify summary after migration.
	summary2 := h.RoutineTimezoneSummary()
	if summary2.InheritCount != 3 || len(summary2.Pinned) != 1 || summary2.Pinned[0].Timezone != "America/New_York" {
		t.Fatalf("unexpected summary after inherit migration: %+v", summary2)
	}

	// Verify "set" mode migrates NY routine to America/Los_Angeles.
	migrated2, err := h.MigratePinnedRoutineTimezones("America/New_York", "America/Los_Angeles", config.RoutineTimezoneSyncSet)
	if err != nil {
		t.Fatalf("MigratePinnedRoutineTimezones set: %v", err)
	}
	if migrated2 != 1 {
		t.Fatalf("migrated2 = %d, want 1", migrated2)
	}
	routines, _ = h.ListRoutines("ops")
	for _, r := range routines {
		if r.EffectiveID() == "ny-daily" && r.Timezone != "America/Los_Angeles" {
			t.Fatalf("ny-daily timezone = %q, want America/Los_Angeles", r.Timezone)
		}
	}

	// Verify disk persistence.
	_ = h.FlushConfigPersistNoSync()
	diskRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read bots.json: %v", err)
	}
	var diskCfg config.HubConfig
	if err := json.Unmarshal(diskRaw, &diskCfg); err != nil {
		t.Fatalf("unmarshal bots.json: %v", err)
	}
	if diskCfg.DefaultTimezone != "Asia/Tokyo" {
		t.Fatalf("disk defaultTimezone = %q, want Asia/Tokyo", diskCfg.DefaultTimezone)
	}

	// Verify portable settings sync to a peer hub notifies schedules changed.
	tmp2 := t.TempDir()
	st2, err := state.NewStore(filepath.Join(tmp2, "hub.db"))
	if err != nil {
		t.Fatalf("open state2: %v", err)
	}
	t.Cleanup(func() { _ = st2.Close() })
	cfg2 := &config.HubConfig{
		ProjectRoot: tmp2,
		SharedDir:   filepath.Join(tmp2, "_shared"),
		StateFile:   filepath.Join(tmp2, "hub.db"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp2, "ops"), Harness: "opencode"}},
	}
	h2 := New(cfg2, st2, nil, harness.NewDefaultRegistry(cfg2))
	var peerSchedChanges atomic.Int32
	h2.SetOnSchedulesChanged(func() { peerSchedChanges.Add(1) })
	bundle := h.ExportPortableSettingsBundle("node-a")
	res, _, err := h2.ApplyPortableBundleWithOptions(bundle, config.PortableApplyOptions{LocalHost: "node-b", SkipDiskPersist: true})
	if err != nil || !res.Changed {
		t.Fatalf("peer ApplyPortableBundleWithOptions failed: res=%+v err=%v", res, err)
	}
	if h2.DefaultTimezone() != "Asia/Tokyo" {
		t.Fatalf("peer DefaultTimezone = %q, want Asia/Tokyo", h2.DefaultTimezone())
	}
	if peerSchedChanges.Load() < 1 {
		t.Fatal("expected peer portable defaultTimezone sync to notify schedules changed")
	}
}

package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsDefaultTimezoneAndRoutineMigrationHTTP(t *testing.T) {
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
				{ID: "r-inherit", Name: "Inherit", DailyAt: "09:00", Prompt: "a"},
				{ID: "r-sh", Name: "SH", DailyAt: "10:00", Timezone: "Asia/Shanghai", Prompt: "b"},
				{ID: "r-tp", Name: "TP", Cron: "0 8 * * *", Timezone: "Asia/Taipei", Prompt: "c"},
				{ID: "r-ny", Name: "NY", DailyAt: "08:00", Timezone: "America/New_York", Prompt: "d"},
			},
		}},
	}
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatalf("write bots.json: %v", err)
	}
	st, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatalf("open state: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := hub.New(cfg, st, nil, harness.NewDefaultRegistry(cfg))
	t.Cleanup(func() { _ = h.FlushConfigPersistNoSync() })
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 0})

	// 1. GET /api/settings returns defaultTimezone + routineTimezones summary.
	req := httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	rec := httptest.NewRecorder()
	srv.handleSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings status=%d body=%s", rec.Code, rec.Body.String())
	}
	var snap struct {
		DefaultTimezone          string                     `json:"defaultTimezone"`
		DefaultTimezoneUpdatedAt string                     `json:"defaultTimezoneUpdatedAt"`
		RoutineTimezones         hub.RoutineTimezoneSummary `json:"routineTimezones"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode GET /api/settings: %v", err)
	}
	if snap.DefaultTimezone != "Asia/Shanghai" {
		t.Fatalf("defaultTimezone = %q, want Asia/Shanghai", snap.DefaultTimezone)
	}
	if snap.RoutineTimezones.InheritCount != 1 || snap.RoutineTimezones.TotalClockRoutines != 4 || len(snap.RoutineTimezones.Pinned) != 3 {
		t.Fatalf("unexpected routineTimezones: %+v", snap.RoutineTimezones)
	}

	// 2. Invalid timezone returns 400 and does not mutate.
	badBody := bytes.NewBufferString(`{"defaultTimezone":"Mars/Olympus"}`)
	badReq := httptest.NewRequest(http.MethodPut, "/api/settings", badBody)
	badRec := httptest.NewRecorder()
	srv.handlePutSettings(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid timezone, got %d", badRec.Code)
	}
	if h.DefaultTimezone() != "Asia/Shanghai" {
		t.Fatalf("defaultTimezone mutated after invalid PUT: %q", h.DefaultTimezone())
	}

	// 3. Invalid syncPinnedRoutines returns 400 and does not mutate defaultTimezone.
	badModeReq := httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"defaultTimezone":"Asia/Tokyo","syncPinnedRoutines":"bogus"}`))
	badModeRec := httptest.NewRecorder()
	srv.handlePutSettings(badModeRec, badModeReq)
	if badModeRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid syncPinnedRoutines, got %d", badModeRec.Code)
	}
	if h.DefaultTimezone() != "Asia/Shanghai" {
		t.Fatalf("defaultTimezone mutated after invalid syncPinnedRoutines: %q", h.DefaultTimezone())
	}

	// 4. PUT /api/settings with defaultTimezone + syncPinnedRoutines="inherit" updates default and migrates UTC+8 pinned routines.
	putReq := httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"defaultTimezone":"Asia/Tokyo","migrateFromTimezone":"Asia/Shanghai","syncPinnedRoutines":"inherit"}`))
	putRec := httptest.NewRecorder()
	srv.handlePutSettings(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings status=%d body=%s", putRec.Code, putRec.Body.String())
	}
	if err := json.Unmarshal(putRec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode PUT /api/settings: %v", err)
	}
	if snap.DefaultTimezone != "Asia/Tokyo" || snap.DefaultTimezoneUpdatedAt == "" {
		t.Fatalf("unexpected defaultTimezone after PUT: %+v", snap)
	}
	if snap.RoutineTimezones.InheritCount != 3 || len(snap.RoutineTimezones.Pinned) != 1 || snap.RoutineTimezones.Pinned[0].Timezone != "America/New_York" {
		t.Fatalf("unexpected routineTimezones after inherit migration: %+v", snap.RoutineTimezones)
	}

	// 5. GET /api/health exposes defaultTimezone.
	hReq := httptest.NewRequest(http.MethodGet, "/api/health?checkHarnesses=0&fresh=1", nil)
	hRec := httptest.NewRecorder()
	srv.handleAPIHealth(hRec, hReq)
	if hRec.Code != http.StatusOK {
		t.Fatalf("GET /api/health status=%d body=%s", hRec.Code, hRec.Body.String())
	}
	var health HealthReport
	if err := json.Unmarshal(hRec.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if health.DefaultTimezone != "Asia/Tokyo" {
		t.Fatalf("health.DefaultTimezone = %q, want Asia/Tokyo", health.DefaultTimezone)
	}
}

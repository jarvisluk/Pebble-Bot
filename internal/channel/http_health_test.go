package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/scheduler"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type stubHealthScheduler struct {
	status map[string]map[string]scheduler.RoutineRuntimeStatus
}

func (s *stubHealthScheduler) Status(botID string) map[string]scheduler.RoutineRuntimeStatus {
	if s == nil || s.status == nil {
		return nil
	}
	return s.status[botID]
}
func (s *stubHealthScheduler) RunNow(context.Context, string, string) (*state.RoutineRun, error) {
	return nil, nil
}
func (s *stubHealthScheduler) TriggerWebhook(context.Context, string, string, string) (*state.RoutineRun, error) {
	return nil, nil
}
func doHealthGET(t *testing.T, srv *HTTPServer, path, authHeader string) (*httptest.ResponseRecorder, HealthReport) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if req.Host = "127.0.0.1:3789"; authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	var report HealthReport
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
			t.Fatalf("unmarshal health report (%s): %v\nbody=%s", path, err, rec.Body.String())
		}
	}
	return rec, report
}
func TestHealthEndpointHealthyAndQueryParams(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	now, srv := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC), NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(context.Background())
	var harnessCalls atomic.Int32
	srv.startedAt = now.Add(-10 * time.Minute)
	srv.healthNowFn = func() time.Time { return now }
	srv.healthHarnessesFn = func(context.Context) []hub.HarnessInfo {
		harnessCalls.Add(1)
		return []hub.HarnessInfo{{ID: "opencode", Installed: true, AuthStatus: "ready"}}
	}
	rec, report := doHealthGET(t, srv, "/api/health", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/health status=%d body=%s", rec.Code, rec.Body.String())
	}
	tbFailIf(t, !report.Healthy || len(report.Issues) != 0, "expected healthy report with 0 issues, got %+v", report)
	tbFailIf(t, report.StuckSec != 900 || report.Summary.Bots != 1 || report.Summary.HarnessesChecked != 1, "unexpected report defaults/summary: %+v", report)
	if !strings.Contains(rec.Body.String(), `"issues":[]`) {
		t.Fatalf("expected non-null empty issues array, got: %s", rec.Body.String())
	}
	if harnessCalls.Load() != 1 {
		t.Fatalf("expected 1 harness check call, got %d", harnessCalls.Load())
	}
	rec, report = doHealthGET(t, srv, "/api/health?stuckSec=10&checkHarnesses=0", "")
	tbFailIf(t, rec.Code != http.StatusOK || report.StuckSec != 60 || report.Summary.HarnessesChecked != 0, "unexpected clamped/skipped health report: code=%d report=%+v", rec.Code, report)
	if harnessCalls.Load() != 1 {
		t.Fatalf("expected checkHarnesses=0 to skip harness check, got %d calls", harnessCalls.Load())
	}
	rec, report = doHealthGET(t, srv, "/api/health?stuckSec=-5&checkHarnesses=false", "")
	tbFailIf(t, rec.Code != http.StatusOK || report.StuckSec != 900 || report.Summary.HarnessesChecked != 0, "unexpected fallback health report: code=%d report=%+v", rec.Code, report)
	if harnessCalls.Load() != 1 {
		t.Fatalf("expected checkHarnesses=false to skip harness check, got %d calls", harnessCalls.Load())
	}
}
func TestHealthEndpointHarnessesUsedByBots(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	reg.Register(noopHarness{kind: "claude"})
	reg.Register(noopHarness{kind: "codex"})
	reg.Register(noopHarness{kind: "agy"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "b1", Name: "B1", Workspace: filepath.Join(tmp, "b1"), Harness: "opencode"}, {ID: "b2", Name: "B2", Workspace: filepath.Join(tmp, "b2"), Harness: "claude"}, {ID: "b3", Name: "B3", Workspace: filepath.Join(tmp, "b3"), Harness: "codex"}, {ID: "b4", Name: "B4", Workspace: filepath.Join(tmp, "b4"), Harness: "agy"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(context.Background())
	srv.healthHarnessesFn = func(context.Context) []hub.HarnessInfo {
		return []hub.HarnessInfo{{ID: "opencode", Installed: true, AuthStatus: "ready"}, {ID: "claude", Installed: false, AuthStatus: "unknown"}, {ID: "codex", Installed: true, AuthStatus: "needs_login", AuthDetail: "Sign in to ChatGPT account"}, {ID: "agy", Installed: true, AuthStatus: "unknown"}, {ID: "grok", Installed: false, AuthStatus: "unknown"}}
	}
	rec, report := doHealthGET(t, srv, "/api/health", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	tbFailIf(t, report.Healthy || report.Summary.HarnessesChecked != 4 || report.Summary.Errors != 2 || len(report.Issues) != 2, "unexpected harness health report: %+v", report)
	tbFailIf(t, report.Issues[0].TargetID != "claude" || report.Issues[0].Code != "harness_not_installed" || report.Issues[0].Severity != "error", "unexpected issue[0]: %+v", report.Issues[0])
	tbFailIf(t, report.Issues[1].TargetID != "codex" || report.Issues[1].Code != "harness_needs_login" || report.Issues[1].Severity != "error", "unexpected issue[1]: %+v", report.Issues[1])
}
func TestHealthEndpointStuckLaneAndQueueBacklog(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	bh, reg := &blockingTestHarness{kind: "opencode", started: make(chan struct{}, 20), release: make(chan struct{}, 20), done: make(chan error, 20)}, harness.NewRegistry()
	reg.Register(bh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "mercury", Name: "Mercury", Workspace: filepath.Join(tmp, "mercury"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _, _ = h.Send(ctx, "mercury", "first", hub.SendOptions{}) }()
	select {
	case <-bh.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for blocking turn to start")
	}
	for i := 0; i < 8; i++ {
		go func() { _, _ = h.Send(ctx, "mercury", "queued", hub.SendOptions{}) }()
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sts, _ := h.Status("mercury"); len(sts) == 1 && sts[0].Busy && sts[0].LiveTurn != nil && sts[0].Queued >= 8 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(context.Background())
	srv.healthNowFn = func() time.Time { return time.Now().UTC() }
	rec, report := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	tbFailIf(t, report.Healthy || len(report.Issues) != 1 || report.Issues[0].Code != "queue_backlog" || report.Issues[0].Severity != "warn", "expected only queue_backlog warn, got %+v", report)
	srv.healthNowFn = func() time.Time { return time.Now().UTC().Add(20 * time.Minute) }
	if rec, report = doHealthGET(t, srv, "/api/health?checkHarnesses=0", ""); rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	tbFailIf(t, report.Healthy || len(report.Issues) != 2 || report.Summary.Errors != 1 || report.Summary.Warnings != 1, "expected 1 error + 1 warn, got %+v", report)
	tbFailIf(t, report.Issues[0].Code != "lane_stuck" || report.Issues[0].Severity != "error" || report.Issues[0].BotID != "mercury", "unexpected issue[0]: %+v", report.Issues[0])
	tbFailIf(t, report.Issues[1].Code != "queue_backlog" || report.Issues[1].Severity != "warn" || report.Issues[1].BotID != "mercury", "unexpected issue[1]: %+v", report.Issues[1])
	cancel()
	close(bh.release)
}
func TestHealthEndpointTasks(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	now := time.Now().UTC()
	oldTS, freshTS := now.Add(-20*time.Minute).Format(state.FixedWidthUTCFormat), now.Add(-2*time.Minute).Format(state.FixedWidthUTCFormat)
	tasksToSeed := []state.BotTask{{ID: "tsk_quota", BotID: "ops", Title: "Quota Task", Prompt: "p", Status: state.TaskStatusPausedQuota, Error: "HTTP 429 rate limit", StartedAt: freshTS, CreatedAt: freshTS}, {ID: "tsk_run_old", BotID: "ops", Title: "Stuck Run", Prompt: "p", Status: state.TaskStatusRunning, StartedAt: oldTS, CreatedAt: oldTS}, {ID: "tsk_run_fresh", BotID: "ops", Title: "Fresh Run", Prompt: "p", Status: state.TaskStatusRunning, StartedAt: freshTS, CreatedAt: freshTS}, {ID: "tsk_wait_ap_old", BotID: "ops", Title: "Old Approval", Prompt: "p", Status: state.TaskStatusWaitingApproval, StartedAt: oldTS, CreatedAt: oldTS}, {ID: "tsk_wait_q_old", BotID: "ops", Title: "Old Question", Prompt: "p", Status: state.TaskStatusWaitingQuestion, StartedAt: oldTS, CreatedAt: oldTS}, {ID: "tsk_wait_to_old", BotID: "ops", Title: "Old Takeover", Prompt: "p", Status: state.TaskStatusWaitingTakeover, StartedAt: oldTS, CreatedAt: oldTS}, {ID: "tsk_wait_ap_fresh", BotID: "ops", Title: "Fresh Approval", Prompt: "p", Status: state.TaskStatusWaitingApproval, StartedAt: oldTS, CreatedAt: oldTS}, {ID: "tsk_done", BotID: "ops", Title: "Done", Prompt: "p", Status: state.TaskStatusCompleted, StartedAt: oldTS, CreatedAt: oldTS}}
	for _, tk := range tasksToSeed {
		tbMust(t, tbDrop1(store.CreateBotTask(tk)))
	}
	tbMust(t, tbDrop1(store.AppendBotTaskEvent("tsk_wait_ap_fresh", "ops", state.TaskEventApproval, map[string]any{"approvalId": "ap1"})))
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(context.Background())
	srv.healthNowFn = func() time.Time { return now }
	rec, report := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	tbFailIf(t, report.Healthy, "expected unhealthy report, got %+v", report)
	tbFailIf(t, report.Summary.ActiveTasks != 7, "expected 7 activeTasks, got %d (%+v)", report.Summary.ActiveTasks, report.Summary)
	tbFailIf(t, report.Summary.Errors != 2 || report.Summary.Warnings != 3 || len(report.Issues) != 5, "expected 2 errors + 3 warnings, got %+v", report)
	wantTargets := []struct {
		sev, target, code string
	}{{"error", "tsk_quota", "task_paused_quota"}, {"error", "tsk_run_old", "task_stalled"}, {"warn", "tsk_wait_ap_old", "task_waiting_stale"}, {"warn", "tsk_wait_q_old", "task_waiting_stale"}, {"warn", "tsk_wait_to_old", "task_waiting_stale"}}
	for i, w := range wantTargets {
		got := report.Issues[i]
		tbFailIf(t, got.Severity != w.sev || got.TargetID != w.target || got.Code != w.code, "issue[%d] = %+v, want %+v", i, got, w)
	}
}
func TestHealthEndpointRoutinesAndWatchProbes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	disabled, reg := false, harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "mercury", Name: "Mercury", Workspace: filepath.Join(tmp, "mercury"), Harness: "opencode", Schedules: []config.ScheduleConfig{{ID: "rt-err", Name: "Err Routine", EveryMinutes: 15, Prompt: "check"}, {ID: "rt-disabled", Name: "Disabled", EveryMinutes: 5, WatchCommand: "false", Prompt: "check", Enabled: &disabled}, {ID: "watch-fail", Name: "Watch Fail", EveryMinutes: 5, WatchCommand: "exit 2", Prompt: "check"}, {ID: "watch-stale", Name: "Watch Stale", EveryMinutes: 5, WatchCommand: "echo ok", Prompt: "check"}, {ID: "watch-fast-ok", Name: "Watch Fast OK", EveryMinutes: 1, WatchCommand: "echo ok", Prompt: "check"}, {ID: "watch-brand-new", Name: "Watch Brand New", EveryMinutes: 15, WatchCommand: "echo ok", Prompt: "check"}, {ID: "watch-self-running", Name: "Watch Self Running", EveryMinutes: 5, WatchCommand: "pebble health --only-issues", Prompt: "check"}, {ID: "watch-weekday", Name: "Watch Weekday", Cron: "0 9 * * 1-5", Timezone: "UTC", WatchCommand: "echo ok", Prompt: "check"}}}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	tbMust(t, tbDrop1(store.RecordRoutineRun(state.RoutineRun{BotID: "mercury", RoutineID: "rt-err", Status: "error", Error: "upstream timeout\ndetail line 2"})))
	tbMust(t, tbDrop1(store.RecordRoutineRun(state.RoutineRun{BotID: "mercury", RoutineID: "rt-disabled", Status: "error", Error: "should be ignored"})))
	tbMust(t, store.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "mercury", RoutineID: "rt-disabled", LastExitCode: 2, LastCheckedAt: now.Add(-2 * time.Hour).Format(state.FixedWidthUTCFormat)}))
	tbMust(t, store.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "mercury", RoutineID: "watch-fail", LastExitCode: 2, LastCheckedAt: now.Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat)}))
	tbMust(t, store.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "mercury", RoutineID: "watch-stale", LastExitCode: 0, LastCheckedAt: now.Add(-12 * time.Minute).Format(state.FixedWidthUTCFormat)}))
	tbMust(t, store.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "mercury", RoutineID: "watch-fast-ok", LastExitCode: 0, LastCheckedAt: now.Add(-4 * time.Minute).Format(state.FixedWidthUTCFormat)}))
	tbMust(t, store.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "mercury", RoutineID: "watch-self-running", LastExitCode: 0, LastCheckedAt: now.Add(-2 * time.Hour).Format(state.FixedWidthUTCFormat)}))
	tbMust(t, store.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "mercury", RoutineID: "watch-weekday", LastExitCode: 0, LastCheckedAt: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC).Format(state.FixedWidthUTCFormat)}))
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(context.Background())
	srv.SetScheduler(&stubHealthScheduler{status: map[string]map[string]scheduler.RoutineRuntimeStatus{"mercury": {"watch-self-running": {Running: true}}}})
	srv.startedAt = now.Add(-10 * time.Minute)
	srv.healthNowFn = func() time.Time { return now }
	rec, report := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	tbFailIf(t, report.Healthy || report.Summary.EnabledRoutines != 7 || report.Summary.WatchRoutines != 6, "unexpected routine summary: %+v", report)
	if len(report.Issues) != 3 {
		t.Fatalf("expected 3 issues (rt-err, watch-fail, watch-stale), got %d: %+v", len(report.Issues), report.Issues)
	}
	tbFailIf(t, report.Issues[0].Code != "routine_error" || report.Issues[0].TargetID != "rt-err" || !strings.Contains(report.Issues[0].Message, "upstream timeout detail line 2"), "unexpected issue[0]: %+v", report.Issues[0])
	tbFailIf(t, report.Issues[1].Code != "watch_probe_failed" || report.Issues[1].TargetID != "watch-fail", "unexpected issue[1]: %+v", report.Issues[1])
	tbFailIf(t, report.Issues[2].Code != "watch_probe_stale" || report.Issues[2].TargetID != "watch-stale", "unexpected issue[2]: %+v", report.Issues[2])
	srv.startedAt = now.Add(-45 * time.Minute)
	if rec, report = doHealthGET(t, srv, "/api/health?checkHarnesses=0", ""); rec.Code != http.StatusOK || len(report.Issues) != 4 {
		t.Fatalf("expected watch-brand-new to flag once uptime >= 30m without future timer, got %+v", report.Issues)
	}
	foundBrandNew := false
	for _, iss := range report.Issues {
		zzSet(iss.TargetID == "watch-brand-new" && iss.Code == "watch_probe_stale", &foundBrandNew, true)
	}
	if !foundBrandNew {
		t.Fatalf("missing watch-brand-new stale issue: %+v", report.Issues)
	}
	srv.SetScheduler(&stubHealthScheduler{status: map[string]map[string]scheduler.RoutineRuntimeStatus{"mercury": {"watch-self-running": {Running: true}, "watch-brand-new": {NextRunAt: now.Add(5 * time.Minute).Format(time.RFC3339)}}}})
	if rec, report = doHealthGET(t, srv, "/api/health?checkHarnesses=0", ""); rec.Code != http.StatusOK || len(report.Issues) != 3 {
		t.Fatalf("expected newly armed future watch routine not to false-alarm, got %+v", report.Issues)
	}
}
func TestHealthEndpointScopedAuthAndPrivateRedaction(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}, {ID: "secret", Name: "Secret", Workspace: filepath.Join(tmp, "secret"), Harness: "opencode", PrivateSessions: true, Schedules: []config.ScheduleConfig{{ID: "priv-job", Name: "Private Job", EveryMinutes: 10, Prompt: "run"}}}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	tbMust(t, tbDrop1(store.CreateBotTask(state.BotTask{ID: "tsk_priv", BotID: "secret", Title: "Confidential M&A Plan", Prompt: "p", Status: state.TaskStatusPausedQuota, Error: "secret-account-9999 quota hit", CreatedAt: now.Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat)})))
	tbMust(t, tbDrop1(store.RecordRoutineRun(state.RoutineRun{BotID: "secret", RoutineID: "priv-job", Status: "error", Error: "private-broker-key failed"})))
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-secret-tok"})
	defer srv.Shutdown(context.Background())
	srv.healthNowFn = func() time.Time { return now }
	hzReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	hzReq.Host = "127.0.0.1:3789"
	hzRec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(hzRec, hzReq)
	if hzRec.Code != http.StatusOK || !strings.Contains(hzRec.Body.String(), `"ok":true`) {
		t.Fatalf("GET /healthz regressed: %d %s", hzRec.Code, hzRec.Body.String())
	}
	unauthRec, _ := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
	tbFailIf(t, unauthRec.Code != http.StatusUnauthorized, "expected 401 unauthenticated /api/health, got %d", unauthRec.Code)
	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "computer_use"})
	defer h.RevokeScopedToken(cuTok)
	cuRec, _ := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "Bearer "+cuTok)
	tbFailIf(t, cuRec.Code != http.StatusForbidden, "expected 403 for computer_use token on /api/health, got %d", cuRec.Code)
	opsTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"})
	defer h.RevokeScopedToken(opsTok)
	opsRec, opsReport := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "Bearer "+opsTok)
	if opsRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for bot-scoped token, got %d %s", opsRec.Code, opsRec.Body.String())
	}
	tbFailIf(t, opsReport.Healthy || len(opsReport.Issues) != 2, "expected 2 flagged issues for private bot, got %+v", opsReport)
	rawBody := opsRec.Body.String()
	for _, secretStr := range []string{"Confidential M&A Plan", "secret-account-9999", "private-broker-key"} {
		tbFailIf(t, strings.Contains(rawBody, secretStr), "private bot content %q leaked to peer bot scoped token: %s", secretStr, rawBody)
	}
	tbFailIf(t, opsReport.Issues[0].Kind != "routine" || opsReport.Issues[0].Code != "routine_error" || opsReport.Issues[0].BotID != "secret", "unexpected redacted routine issue: %+v", opsReport.Issues[0])
	tbFailIf(t, opsReport.Issues[1].Kind != "task" || opsReport.Issues[1].Code != "task_paused_quota" || opsReport.Issues[1].BotID != "secret", "unexpected redacted task issue: %+v", opsReport.Issues[1])
	selfTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "secret"})
	defer h.RevokeScopedToken(selfTok)
	selfRec, selfReport := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "Bearer "+selfTok)
	tbFailIf(t, selfRec.Code != http.StatusOK || len(selfReport.Issues) != 2 || !strings.Contains(selfReport.Issues[0].Message, "private-broker-key") || !strings.Contains(selfReport.Issues[1].Message, "Confidential M&A Plan") || !strings.Contains(selfReport.Issues[1].Detail, "secret-account-9999"), "expected private bot self-token to see own details: %d %+v", selfRec.Code, selfReport)
	admRec, admReport := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "Bearer master-secret-tok")
	tbFailIf(t, admRec.Code != http.StatusOK || len(admReport.Issues) != 2 || !strings.Contains(admReport.Issues[0].Message, "private-broker-key") || !strings.Contains(admReport.Issues[1].Message, "Confidential M&A Plan") || !strings.Contains(admReport.Issues[1].Detail, "secret-account-9999"), "expected admin token to see full details: %d %+v", admRec.Code, admReport)
}
func TestHealthEndpointDeterministicSorting(t *testing.T) {
	t.Parallel()
	issues := []HealthIssue{{Severity: "warn", Kind: "bot", BotID: "z", Code: "queue_backlog", Message: "m"}, {Severity: "error", Kind: "watch", BotID: "a", TargetID: "w2", Code: "watch_probe_stale", Message: "m"}, {Severity: "error", Kind: "watch", BotID: "a", TargetID: "w2", Code: "watch_probe_failed", Message: "m"}, {Severity: "error", Kind: "harness", TargetID: "codex", Code: "harness_needs_login", Message: "m"}, {Severity: "error", Kind: "harness", TargetID: "claude", Code: "harness_not_installed", Message: "m"}, {Severity: "warn", Kind: "task", BotID: "a", TargetID: "t1", Code: "task_waiting_stale", Message: "m"}, {Severity: "error", Kind: "routine", BotID: "b", TargetID: "r1", Code: "routine_error", Message: "m"}, {Severity: "error", Kind: "routine", BotID: "a", TargetID: "r2", Code: "routine_error", Message: "m"}}
	sortHealthIssues(issues)
	got := make([]string, 0, len(issues))
	for _, iss := range issues {
		got = append(got, iss.Severity+"|"+iss.Kind+"|"+iss.BotID+"|"+iss.TargetID+"|"+iss.Code)
	}
	if want := []string{"error|harness||claude|harness_not_installed", "error|harness||codex|harness_needs_login", "error|routine|a|r2|routine_error", "error|routine|b|r1|routine_error", "error|watch|a|w2|watch_probe_failed", "error|watch|a|w2|watch_probe_stale", "warn|bot|z||queue_backlog", "warn|task|a|t1|task_waiting_stale"}; strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("unexpected sort order:\ngot:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
func TestHealthEndpointFlagsMemoryDreamError(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	dreamEnabled, memEnabled := true, true
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), HTTP: config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-secret-tok"}, Memory: &config.MemoryConfig{Enabled: &memEnabled, Dream: &config.MemoryDreamConfig{Enabled: &dreamEnabled, DailyAt: "03:30"}}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	now := time.Date(2026, 12, 14, 4, 0, 0, 0, time.UTC)
	tbMust(t, tbDrop1(store.RecordRoutineRun(state.RoutineRun{BotID: "_system", RoutineID: "memory_dream", RoutineName: "Memory Dream", Trigger: "schedule", Status: "error", Error: "secret-bot: background model timeout", StartedAt: now.Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat), FinishedAt: now.Add(-1 * time.Minute).Format(state.FixedWidthUTCFormat)})))
	srv := NewHTTPServer(h, cfg.HTTP)
	defer srv.Shutdown(context.Background())
	srv.startedAt = now.Add(-10 * time.Minute)
	srv.healthNowFn = func() time.Time { return now }
	admRec, admReport := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "Bearer master-secret-tok")
	tbFailIf(t, admRec.Code != http.StatusOK || admReport.Healthy || len(admReport.Issues) != 1, "expected 1 memory_dream_error issue for admin, got code=%d report=%+v", admRec.Code, admReport)
	iss := admReport.Issues[0]
	tbFailIf(t, iss.Code != "memory_dream_error" || iss.BotID != "_system" || iss.TargetID != "memory_dream" || !strings.Contains(iss.Message, "background model timeout"), "unexpected memory dream issue: %+v", iss)
	botTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"})
	defer h.RevokeScopedToken(botTok)
	botRec, botReport := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "Bearer "+botTok)
	tbFailIf(t, botRec.Code != http.StatusOK || len(botReport.Issues) != 1, "expected 1 redacted memory_dream_error issue for scoped bot, got code=%d report=%+v", botRec.Code, botReport)
	if strings.Contains(botReport.Issues[0].Message, "secret-bot") {
		t.Fatalf("scoped bot token should not see raw memory dream error details: %+v", botReport.Issues[0])
	}
	tbMust(t, tbDrop1(store.RecordRoutineRun(state.RoutineRun{BotID: "_system", RoutineID: "memory_dream", RoutineName: "Memory Dream", Trigger: "schedule", Status: "ok", StartedAt: now.Add(-30 * time.Second).Format(state.FixedWidthUTCFormat), FinishedAt: now.Format(state.FixedWidthUTCFormat)})))
	_, recovReport := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "Bearer master-secret-tok")
	tbFailIf(t, !recovReport.Healthy || len(recovReport.Issues) != 0, "expected memory_dream_error to clear after ok run, got %+v", recovReport)
}

type blockingHealthHarness struct {
	started chan struct{}
	release chan struct{}
}

func (b *blockingHealthHarness) Kind() string  { return "opencode" }
func (b *blockingHealthHarness) Label() string { return "OpenCode" }
func (b *blockingHealthHarness) RunTurn(ctx context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
	select {
	case b.started <- struct{}{}:
	default:
	}
	select {
	case <-b.release:
		return &harness.TurnResult{Text: "done"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (b *blockingHealthHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (b *blockingHealthHarness) Close()                                   {}

func TestHealthEndpointReportsDrainActivityAndSafeToRestart(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	bh := &blockingHealthHarness{started: make(chan struct{}, 1), release: make(chan struct{})}
	reg := harness.NewRegistry()
	reg.Register(bh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(context.Background())

	rec, idleReport := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
	tbFailIf(t, rec.Code != http.StatusOK || idleReport.Drain == nil || !idleReport.Drain.SafeToRestart || idleReport.Drain.ActiveTurns != 0, "expected idle drain safeToRestart=true, got %+v", idleReport.Drain)

	done := make(chan error, 1)
	go func() {
		_, err := h.HandleInput(context.Background(), "ops", "hello", hub.SendOptions{Source: "test"})
		done <- err
	}()
	select {
	case <-bh.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for blocking turn to start")
	}

	rec, busyReport := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
	tbFailIf(t, rec.Code != http.StatusOK || busyReport.Drain == nil || busyReport.Drain.SafeToRestart || busyReport.Drain.ActiveTurns != 1, "expected busy drain safeToRestart=false activeTurns=1, got %+v", busyReport.Drain)

	close(bh.release)
	select {
	case err := <-done:
		tbMustf(t, err, "turn failed: %v")
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for blocking turn to finish")
	}

	rec, afterReport := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
	tbFailIf(t, rec.Code != http.StatusOK || afterReport.Drain == nil || !afterReport.Drain.SafeToRestart || afterReport.Drain.ActiveTurns != 0, "expected post-turn drain safeToRestart=true, got %+v", afterReport.Drain)
}
func TestHealthEndpointUnsafeToRestartDuringRoutineEvenWithRunnerd(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile, runnerDir := filepath.Join(tmp, "state", "sessions.json"), filepath.Join(tmp, "runner")
	routineStarted, routineRelease := make(chan struct{}), make(chan struct{})
	workerStarted, workerRelease := make(chan struct{}), make(chan struct{})
	rh := &healthRoutineTestHarness{
		kind: "healthrtfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if strings.Contains(opts.Prompt, "worker-run") {
				close(workerStarted)
				select {
				case <-workerRelease:
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "worker-done"}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			close(routineStarted)
			select {
			case <-routineRelease:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "routine-done"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	runnerReg := harness.NewRegistry()
	runnerReg.Register(rh)
	rsrv := tbVal(runnerd.NewServer(runnerd.ServerOptions{StateDir: runnerDir, Version: "0.2.151", Commit: "hc1", Registry: runnerReg}))(t, "NewServer: %v")
	rsrvCtx, rsrvCancel := context.WithCancel(context.Background())
	rsrvDone := make(chan error, 1)
	go func() { rsrvDone <- rsrv.Serve(rsrvCtx) }()
	defer func() {
		rsrvCancel()
		rsrv.Close()
		<-rsrvDone
	}()
	meta := rsrv.Meta()
	store, reg := tbVal(state.NewStore(stateFile))(t), harness.NewRegistry()
	defer store.Close()
	reg.Register(rh)
	cfg, rc := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: stateFile, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: rh.Kind()}}}, runnerd.NewClient(runnerd.ClientOptions{StateDir: runnerDir, MetaOverride: &meta})
	h := hub.NewWithOptions(cfg, store, nil, reg, hub.HubOptions{RunnerClient: rc})
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(context.Background())

	_ = tbVal(h.SpawnTask(context.Background(), hub.TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: "Worker", Prompt: "worker-run"}))(t)
	<-workerStarted
	rec, workerOnly := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
	tbFailIf(t, rec.Code != http.StatusOK || workerOnly.Drain == nil || !workerOnly.Drain.SafeToRestart || workerOnly.Drain.ActiveTasks != 1 || workerOnly.Drain.DetachedRunnerRuns != 1, "detachable worker alone should be safeToRestart=true, got %+v", workerOnly.Drain)

	_ = tbVal(h.SpawnTask(context.Background(), hub.TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindRoutine, Title: "Routine", Prompt: "routine-run", ManagedDelivery: true}))(t)
	<-routineStarted
	rec, mixed := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
	tbFailIf(t, rec.Code != http.StatusOK || mixed.Drain == nil || mixed.Drain.SafeToRestart || mixed.Drain.ActiveTasks != 2 || mixed.Drain.DetachedRunnerRuns != 1, "active routine alongside runnerd worker must report safeToRestart=false, got %+v", mixed.Drain)

	close(routineRelease)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, cur := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
		if cur.Drain != nil && cur.Drain.ActiveTasks == 1 && cur.Drain.SafeToRestart {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	rec, afterRoutine := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
	tbFailIf(t, rec.Code != http.StatusOK || afterRoutine.Drain == nil || !afterRoutine.Drain.SafeToRestart || afterRoutine.Drain.ActiveTasks != 1 || afterRoutine.Drain.DetachedRunnerRuns != 1, "after routine finishes, remaining runnerd worker should return safeToRestart=true, got %+v", afterRoutine.Drain)
	close(workerRelease)
}

type healthRoutineTestHarness struct {
	kind string
	fn   func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (h *healthRoutineTestHarness) Kind() string                             { return h.kind }
func (h *healthRoutineTestHarness) Label() string                            { return h.kind }
func (h *healthRoutineTestHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (h *healthRoutineTestHarness) Close()                                   {}
func (h *healthRoutineTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return h.fn(ctx, opts)
}

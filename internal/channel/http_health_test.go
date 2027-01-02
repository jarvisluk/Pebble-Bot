package channel

import (
	"bot-hub/internal/browser"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/scheduler"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	srv.healthCacheTTL = 0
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
	srv.healthCacheTTL = 0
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
	srv.healthCacheTTL = 0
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

	// Morning notice failures also surface cleanly in health and clear upon ok run.
	tbMust(t, tbDrop1(store.RecordRoutineRun(state.RoutineRun{BotID: "_system", RoutineID: "memory_dream_notice", RoutineName: "Dream Morning Notice", Trigger: "schedule", Status: "error", Error: "card delivery failed", StartedAt: now.Add(-20 * time.Second).Format(state.FixedWidthUTCFormat), FinishedAt: now.Add(-15 * time.Second).Format(state.FixedWidthUTCFormat)})))
	_, noticeErrReport := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "Bearer master-secret-tok")
	tbFailIf(t, noticeErrReport.Healthy || len(noticeErrReport.Issues) != 1 || noticeErrReport.Issues[0].Code != "memory_dream_notice_error", "expected memory_dream_notice_error issue, got %+v", noticeErrReport)
	tbMust(t, tbDrop1(store.RecordRoutineRun(state.RoutineRun{BotID: "_system", RoutineID: "memory_dream_notice", RoutineName: "Dream Morning Notice", Trigger: "schedule", Status: "ok", StartedAt: now.Add(-5 * time.Second).Format(state.FixedWidthUTCFormat), FinishedAt: now.Format(state.FixedWidthUTCFormat)})))
	_, noticeRecov := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "Bearer master-secret-tok")
	tbFailIf(t, !noticeRecov.Healthy || len(noticeRecov.Issues) != 0, "expected memory_dream_notice_error to clear after ok run, got %+v", noticeRecov)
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
	srv.healthCacheTTL = 0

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
	srv.healthCacheTTL = 0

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

func TestHealthEndpointBrowserReadOnlyDoesNotFlipHealthy(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("PEBBLE_BROWSER_STATE_DIR", stateDir)

	// Seed one live session (current PID) and one stale session (dead PID) to verify read-only inspection.
	tbMust(t, browser.SaveSessionState(stateDir, &browser.SessionState{
		Session: "live-sess",
		PID:     os.Getpid(),
		Owned:   true,
	}))
	tbMust(t, browser.SaveSessionState(stateDir, &browser.SessionState{
		Session: "stale-sess",
		PID:     999999,
		Owned:   true,
	}))
	stalePath := filepath.Join(stateDir, "stale-sess.json")

	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(context.Background())

	rec, report := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/health status=%d body=%s", rec.Code, rec.Body.String())
	}
	tbFailIf(t, !report.Healthy || len(report.Issues) != 0, "browser diagnostics must not flip healthy=false or add issues: %+v", report)
	if report.Browser == nil {
		t.Fatalf("expected Browser field in health report, got nil (body=%s)", rec.Body.String())
	}
	if report.Browser.ActiveSessions != 1 || report.Browser.StaleSessions != 1 {
		t.Fatalf("expected active=1 stale=1 in Browser field, got %+v", report.Browser)
	}
	// Strictly read-only: stale session file must NOT be removed by GET /api/health.
	if _, err := os.Stat(stalePath); err != nil {
		t.Fatalf("expected GET /api/health to be strictly read-only and preserve %s, stat err=%v", stalePath, err)
	}
}

func TestNodeCallPreservesScopedEphemeralBrowserSession(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(t, `{
		"http":{"host":"127.0.0.1","port":3789,"apiToken":"master-tok"},
		"bots":[{"id":"alpha","name":"Alpha","browserMode":"isolated","desktopTarget":"node-a:virtual:slot-alpha"}]
	}`)
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		h.Nodes().ServeWSWithAuth(r.Context(), conn, node.NodeAuth{})
	}))
	defer wsSrv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http")
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	tbMustf(t, err, "dial ws: %v")
	defer conn.CloseNow()
	helloFrame, _ := json.Marshal(node.WSFrame{
		Type: node.FrameHello,
		Payload: mustMarshalChannelJSON(node.WSHelloPayload{
			ID:           "node-a",
			OS:           "darwin",
			Permissions:  []string{node.PermExec, node.PermDesktop},
			Capabilities: []string{protocol.CapNodeWS, protocol.CapNodeExecEnv, protocol.CapNodeBrowserProfile, protocol.CapNodeVirtualSlots},
		}),
	})
	tbMustf(t, conn.Write(ctx, websocket.MessageText, helloFrame), "write hello: %v")
	_, _, err = conn.Read(ctx)
	tbMustf(t, err, "read hello_ack: %v")

	gotArgsCh := make(chan map[string]any, 4)
	go func() {
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var f node.WSFrame
			if json.Unmarshal(data, &f) != nil || f.Type != node.FrameRPCCall {
				continue
			}
			var cmd node.Command
			_ = json.Unmarshal(f.Payload, &cmd)
			var m map[string]any
			_ = json.Unmarshal(cmd.Args, &m)
			gotArgsCh <- m
			resFrame, _ := json.Marshal(node.WSFrame{Type: node.FrameRPCResult, Payload: mustMarshalChannelJSON(node.Result{CallID: cmd.CallID, NodeID: "node-a", OK: true, Output: "ok"})})
			_ = conn.Write(ctx, websocket.MessageText, resFrame)
		}
	}()

	// 1. Computer-use scoped token with bot-alpha-<hex> ephemeral session preserves session and skips browserProfileBotId.
	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_1", DeviceID: "node:node-a", Role: "computer_use"})
	defer h.RevokeScopedToken(cuTok)
	req1 := httptest.NewRequest(http.MethodPost, "/api/nodes/node-a/call", strings.NewReader(`{
		"action":"exec",
		"args":{"command":"pebble browser open https://example.com","env":{"AGENT_BROWSER_SESSION":"bot-alpha-deadbeef"}}
	}`))
	req1.Host = "127.0.0.1:3789"
	req1.Header.Set("Authorization", "Bearer "+cuTok)
	rec1 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("ephemeral browser call status=%d body=%s", rec1.Code, rec1.Body.String())
	}
	got1 := <-gotArgsCh
	env1, _ := got1["env"].(map[string]any)
	tbFailIf(t, env1["AGENT_BROWSER_SESSION"] != "bot-alpha-deadbeef", "expected preserved ephemeral session, got %#v", env1)
	if _, hasProf := got1["browserProfileBotId"]; hasProf {
		t.Fatalf("expected browserProfileBotId omitted for ephemeral browser task, got %#v", got1)
	}

	// 2. Worker scoped token with matching task-<id> session preserves session and skips browserProfileBotId.
	workerTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_42"})
	defer h.RevokeScopedToken(workerTok)
	req2 := httptest.NewRequest(http.MethodPost, "/api/nodes/node-a/call", strings.NewReader(`{
		"action":"exec",
		"args":{"command":"pebble browser open https://example.com","env":{"AGENT_BROWSER_SESSION":"task-tsk_42"}}
	}`))
	req2.Host = "127.0.0.1:3789"
	req2.Header.Set("Authorization", "Bearer "+workerTok)
	rec2 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("worker task session call status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	got2 := <-gotArgsCh
	env2, _ := got2["env"].(map[string]any)
	tbFailIf(t, env2["AGENT_BROWSER_SESSION"] != "task-tsk_42", "expected preserved task session, got %#v", env2)
	if _, hasProf := got2["browserProfileBotId"]; hasProf {
		t.Fatalf("expected browserProfileBotId omitted for task ephemeral session, got %#v", got2)
	}

	// 3. Spoofed cross-bot ephemeral session (bot-victim-deadbeef) must be overwritten with bot-alpha + browserProfileBotId=alpha.
	req3 := httptest.NewRequest(http.MethodPost, "/api/nodes/node-a/call", strings.NewReader(`{
		"action":"exec",
		"args":{"command":"echo hi","env":{"AGENT_BROWSER_SESSION":"bot-victim-deadbeef"}}
	}`))
	req3.Host = "127.0.0.1:3789"
	req3.Header.Set("Authorization", "Bearer "+workerTok)
	rec3 := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("spoofed session call status=%d body=%s", rec3.Code, rec3.Body.String())
	}
	got3 := <-gotArgsCh
	env3, _ := got3["env"].(map[string]any)
	tbFailIf(t, env3["AGENT_BROWSER_SESSION"] != "bot-alpha" || got3["browserProfileBotId"] != "alpha", "expected spoofed session overwritten with bot-alpha & browserProfileBotId=alpha, got %#v", got3)
}

func TestHealthEndpointSkipsNonLocalAndVetoedWatchProbes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{{
			ID:        "mercury",
			Name:      "Mercury",
			Workspace: filepath.Join(tmp, "mercury"),
			Harness:   "opencode",
			Schedules: []config.ScheduleConfig{
				{ID: "watch-remote-pinned", Name: "Remote Watch", EveryMinutes: 5, WatchCommand: "echo ok", Prompt: "check", TargetDevice: "predator-a0c1", FailoverPolicy: config.RoutineFailoverManual},
				{ID: "watch-local", Name: "Local Watch", EveryMinutes: 5, WatchCommand: "echo ok", Prompt: "check"},
			},
		}},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	staleAt := now.Add(-48 * time.Hour).Format(state.FixedWidthUTCFormat)
	tbMust(t, store.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "mercury", RoutineID: "watch-remote-pinned", LastExitCode: 0, LastCheckedAt: staleAt}))
	tbMust(t, store.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "mercury", RoutineID: "watch-local", LastExitCode: 0, LastCheckedAt: staleAt}))
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(context.Background())
	srv.healthCacheTTL = 0
	srv.startedAt = now.Add(-1 * time.Hour)
	srv.healthNowFn = func() time.Time { return now }

	// 1. Remote-pinned watch with non-auto failover must be skipped; local watch still flags stale.
	rec, report := doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
	tbFailIf(t, rec.Code != http.StatusOK, "status=%d body=%s", rec.Code, rec.Body.String())
	tbFailIf(t, report.Summary.WatchRoutines != 2, "expected 2 watchRoutines, got %+v", report.Summary)
	tbFailIf(t, len(report.Issues) != 1 || report.Issues[0].Code != "watch_probe_stale" || report.Issues[0].TargetID != "watch-local", "expected only watch-local stale, got %+v", report.Issues)

	// 2. When local node is vetoed from leader election, do not emit cascading watch_probe_stale errors.
	h.SetElectionVetoReason("handshake_mismatch: higher-priority peer unreachable")
	rec, report = doHealthGET(t, srv, "/api/health?checkHarnesses=0", "")
	tbFailIf(t, rec.Code != http.StatusOK, "status=%d body=%s", rec.Code, rec.Body.String())
	tbFailIf(t, report.Summary.WatchRoutines != 2, "expected 2 watchRoutines, got %+v", report.Summary)
	tbFailIf(t, report.Summary.Errors != 0 || report.Summary.Warnings != 1 || len(report.Issues) != 1 || report.Issues[0].Code != "scheduler_election_vetoed", "expected only scheduler_election_vetoed warning, got %+v", report.Issues)
}

func TestHealthEndpointCacheSingleflightAndFresh(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-secret-tok"},
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"},
			{ID: "secret", Name: "Secret", Workspace: filepath.Join(tmp, "secret"), Harness: "opencode", PrivateSessions: true},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	tbMust(t, tbDrop1(store.CreateBotTask(state.BotTask{
		ID: "tsk_priv_cache", BotID: "secret", Title: "Confidential Cache Test", Prompt: "p",
		Status: state.TaskStatusPausedQuota, Error: "priv-err-secret",
		CreatedAt: now.Add(-time.Minute).Format(state.FixedWidthUTCFormat),
	})))

	srv := NewHTTPServer(h, cfg.HTTP)
	defer srv.Shutdown(context.Background())
	srv.startedAt = now.Add(-10 * time.Minute)
	srv.healthNowFn = func() time.Time { return now }
	var harnessCalls atomic.Int32
	started := make(chan struct{}, 1)
	gate := make(chan struct{})
	srv.healthHarnessesFn = func(context.Context) []hub.HarnessInfo {
		if harnessCalls.Add(1) == 1 {
			select {
			case started <- struct{}{}:
			default:
			}
			<-gate
		}
		return []hub.HarnessInfo{{ID: "opencode", Installed: true, AuthStatus: "ready"}}
	}

	// 1. Concurrent cold callers coalesce into a single probe via singleflight.
	const callers = 8
	var wg sync.WaitGroup
	errs := make(chan string, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
			req.Host = "127.0.0.1:3789"
			req.Header.Set("Authorization", "Bearer master-secret-tok")
			rec := httptest.NewRecorder()
			srv.srv.Handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				errs <- rec.Body.String()
			}
		}()
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		close(gate)
		t.Fatal("timed out waiting for first health harness probe")
	}
	close(gate)
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent /api/health failed: %s", e)
	}
	tbFailIf(t, harnessCalls.Load() != 1, "expected 1 coalesced harness probe, got %d", harnessCalls.Load())

	// 2. Repeated call within TTL hits cache.
	rec, report := doHealthGET(t, srv, "/api/health", "Bearer master-secret-tok")
	tbFailIf(t, rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Confidential Cache Test"), "unexpected cached admin report: %d %+v", rec.Code, report)
	tbFailIf(t, harnessCalls.Load() != 1, "expected cache hit with 1 total probe, got %d", harnessCalls.Load())

	// 3. Scoped bot token uses a distinct cache key and does not receive admin's unredacted body.
	opsTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"})
	defer h.RevokeScopedToken(opsTok)
	opsRec, _ := doHealthGET(t, srv, "/api/health", "Bearer "+opsTok)
	tbFailIf(t, opsRec.Code != http.StatusOK, "scoped token status=%d body=%s", opsRec.Code, opsRec.Body.String())
	tbFailIf(t, strings.Contains(opsRec.Body.String(), "Confidential Cache Test") || strings.Contains(opsRec.Body.String(), "priv-err-secret"), "scoped token leaked cached private detail: %s", opsRec.Body.String())
	tbFailIf(t, harnessCalls.Load() != 2, "expected distinct cache entry for scoped token (2 probes), got %d", harnessCalls.Load())

	// 4. ?fresh=1 forces refresh and bypasses cache.
	freshRec, _ := doHealthGET(t, srv, "/api/health?fresh=1", "Bearer master-secret-tok")
	tbFailIf(t, freshRec.Code != http.StatusOK, "fresh=1 status=%d body=%s", freshRec.Code, freshRec.Body.String())
	tbFailIf(t, harnessCalls.Load() != 3, "expected fresh=1 to force probe (3 probes), got %d", harnessCalls.Load())
}

func TestHealthEndpointMultiStatusListTasksAggregation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	now := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	for _, tk := range []state.BotTask{
		{ID: "t_run", BotID: "ops", Title: "r", Prompt: "p", Status: state.TaskStatusRunning, CreatedAt: now},
		{ID: "t_quota", BotID: "ops", Title: "q", Prompt: "p", Status: state.TaskStatusPausedQuota, CreatedAt: now},
		{ID: "t_wait", BotID: "ops", Title: "w", Prompt: "p", Status: state.TaskStatusWaitingSecret, CreatedAt: now},
		{ID: "t_done", BotID: "ops", Title: "d", Prompt: "p", Status: state.TaskStatusCompleted, CreatedAt: now},
	} {
		tbMust(t, tbDrop1(store.CreateBotTask(tk)))
	}
	got, err := store.ListBotTasks("", state.TaskListFilter{
		Statuses: []string{state.TaskStatusRunning, state.TaskStatusPausedQuota, state.TaskStatusWaitingSecret, state.TaskStatusRunning},
		Limit:    50,
	})
	tbMust(t, err)
	tbFailIf(t, len(got) != 3, "expected 3 active tasks from IN query, got %d: %+v", len(got), got)
	for _, tk := range got {
		tbFailIf(t, tk.Status == state.TaskStatusCompleted, "completed task should not be returned: %+v", tk)
	}
}

func TestHealthEndpointReportsUnresolvedSyncConflicts(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(context.Background())

	cf1, err := store.RecordSyncConflict(state.SyncConflict{
		Path:         "workspaces/ops/a.md",
		LocalHost:    "host-a",
		RemoteHost:   "host-b",
		WinnerHost:   "host-b",
		ConflictHost: "host-a",
		WinnerSHA:    "w1",
		ConflictSHA:  "c1",
		ConflictPath: "workspaces/ops/a.conflict-host-a.md",
	})
	tbMust(t, err)
	cf2, err := store.RecordSyncConflict(state.SyncConflict{
		Path:         "workspaces/ops/b.md",
		LocalHost:    "host-a",
		RemoteHost:   "host-b",
		WinnerHost:   "host-a",
		ConflictHost: "host-b",
		WinnerSHA:    "w2",
		ConflictSHA:  "c2",
		ConflictPath: "workspaces/ops/b.conflict-host-b.md",
	})
	tbMust(t, err)

	rec, report := doHealthGET(t, srv, "/api/health?checkHarnesses=0&fresh=1", "")
	tbFailIf(t, rec.Code != http.StatusOK, "GET /api/health status=%d body=%s", rec.Code, rec.Body.String())
	tbFailIf(t, report.Healthy, "expected Healthy=false when unresolved sync conflicts exist")
	tbFailIf(t, report.Runtime == nil || report.Runtime.SyncUnresolvedConflicts != 2, "expected runtime.syncUnresolvedConflicts=2, got %+v", report.Runtime)
	found := false
	for _, iss := range report.Issues {
		if iss.Code == "sync_unresolved_conflicts" && iss.Severity == healthSeverityWarn && iss.Kind == "sync" {
			found = true
			break
		}
	}
	tbFailIf(t, !found, "expected warn issue sync_unresolved_conflicts, got %+v", report.Issues)

	// Resolving both clears the warning and restores Healthy=true.
	_, err = store.ResolveSyncConflictBy(cf1.ConflictID, "keep_local", "host-a")
	tbMust(t, err)
	_, err = store.ResolveSyncConflictBy(cf2.ConflictID, "keep_local", "host-a")
	tbMust(t, err)

	rec, report = doHealthGET(t, srv, "/api/health?checkHarnesses=0&fresh=1", "")
	tbFailIf(t, rec.Code != http.StatusOK, "GET /api/health after resolve status=%d body=%s", rec.Code, rec.Body.String())
	tbFailIf(t, !report.Healthy || len(report.Issues) != 0, "expected healthy with 0 issues after resolving conflicts, got %+v", report)
	tbFailIf(t, report.Runtime == nil || report.Runtime.SyncUnresolvedConflicts != 0, "expected runtime.syncUnresolvedConflicts=0, got %+v", report.Runtime)
}

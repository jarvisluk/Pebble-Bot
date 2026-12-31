package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/scheduler"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type routineEchoHarness struct{}

func (routineEchoHarness) Kind() string                             { return "opencode" }
func (routineEchoHarness) Label() string                            { return "OpenCode" }
func (routineEchoHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (routineEchoHarness) Close()                                   {}
func (routineEchoHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_ses", Text: "巡检报告：一切正常"}, nil
}
func TestRoutineHTTPRoutes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(routineEchoHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	sched := scheduler.New(h)
	h.SetOnSchedulesChanged(sched.Sync)
	sctx, scancel := context.WithCancel(context.Background())
	defer func() {
		scancel()
		sched.Wait()
	}()
	sched.Start(sctx)
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	s.SetScheduler(sched)
	defer s.Shutdown(t.Context())
	mux, createReq := s.srv.Handler, httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines", bytes.NewBufferString(`{"name":"Disk Check","everyMinutes":15,"prompt":"check df","mainDelivery":"receipt"}`))
	createReq.Host = "127.0.0.1:3789"
	createRec := httptest.NewRecorder()
	mux.ServeHTTP(createRec, createReq)
	tbLazyF(t, createRec.Code != http.StatusCreated || !strings.Contains(createRec.Body.String(), `"id":"disk-check"`), "POST routines failed: %d %s", func() []any { return []any{createRec.Code, createRec.Body.String()} })
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/bots/ops/routines/disk-check", bytes.NewBufferString(`{"everyMinutes":30,"mainDelivery":"receipt"}`))
	patchReq.Host = "127.0.0.1:3789"
	patchRec := httptest.NewRecorder()
	mux.ServeHTTP(patchRec, patchReq)
	tbLazyF(t, patchRec.Code != http.StatusOK || !strings.Contains(patchRec.Body.String(), `"everyMinutes":30`), "PATCH routine failed: %d %s", func() []any { return []any{patchRec.Code, patchRec.Body.String()} })
	runReq := httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines/disk-check/run", nil)
	runReq.Host = "127.0.0.1:3789"
	runRec := httptest.NewRecorder()
	mux.ServeHTTP(runRec, runReq)
	tbLazyF(t, runRec.Code != http.StatusOK || !strings.Contains(runRec.Body.String(), "巡检报告"), "POST run failed: %d %s", func() []any { return []any{runRec.Code, runRec.Body.String()} })
	listReq := httptest.NewRequest(http.MethodGet, "/api/bots/ops/routines", nil)
	listReq.Host = "127.0.0.1:3789"
	listRec := httptest.NewRecorder()
	mux.ServeHTTP(listRec, listReq)
	tbLazyF(t, listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), `"disk-check"`) || !strings.Contains(listRec.Body.String(), `"lastRun"`), "GET routines failed: %d %s", func() []any { return []any{listRec.Code, listRec.Body.String()} })
	runsReq := httptest.NewRequest(http.MethodGet, "/api/bots/ops/routine-runs?routineId=disk-check", nil)
	runsReq.Host = "127.0.0.1:3789"
	runsRec := httptest.NewRecorder()
	mux.ServeHTTP(runsRec, runsReq)
	tbLazyF(t, runsRec.Code != http.StatusOK || !strings.Contains(runsRec.Body.String(), `"runs":[`), "GET routine-runs failed: %d %s", func() []any { return []any{runsRec.Code, runsRec.Body.String()} })
	delReq := httptest.NewRequest(http.MethodDelete, "/api/bots/ops/routines/disk-check", nil)
	delReq.Host = "127.0.0.1:3789"
	delRec := httptest.NewRecorder()
	mux.ServeHTTP(delRec, delReq)
	tbLazyF(t, delRec.Code != http.StatusOK, "DELETE routine failed: %d %s", func() []any { return []any{delRec.Code, delRec.Body.String()} })
}
func TestRoutineWebhookEndpointAndSecretRedaction(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(&blockingDesktopHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	sched := scheduler.New(h)
	h.SetOnSchedulesChanged(sched.Sync)
	sctx, scancel := context.WithCancel(context.Background())
	defer func() {
		scancel()
		sched.Wait()
	}()
	sched.Start(sctx)
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	s.SetScheduler(sched)
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "cron-only", Name: "Cron Only", Cron: "*/5 * * * *", Prompt: "check"})))
	req403 := httptest.NewRequest(http.MethodPost, "/hooks/ops/routines/cron-only", bytes.NewBufferString(`{}`))
	req403.Host = "127.0.0.1:3789"
	rec403 := httptest.NewRecorder()
	mux.ServeHTTP(rec403, req403)
	tbLazyF(t, rec403.Code != http.StatusForbidden, "expected 403 for routine without webhookTrigger, got %d %s", func() []any { return []any{rec403.Code, rec403.Body.String()} })
	tbMust(t, tbDrop1(h.CreateRoutine("ops", config.ScheduleConfig{ID: "deploy-hook", Name: "Deploy Hook", WebhookTrigger: true, WebhookSecret: "super-secret-123", Prompt: "process deploy"})))
	listReq := httptest.NewRequest(http.MethodGet, "/api/bots/ops/routines", nil)
	listReq.Host = "127.0.0.1:3789"
	listRec := httptest.NewRecorder()
	mux.ServeHTTP(listRec, listReq)
	tbLazyF(t, listRec.Code != http.StatusOK || strings.Contains(listRec.Body.String(), "super-secret-123") || !strings.Contains(listRec.Body.String(), `"webhookSecretSet":true`), "unexpected routine list response (secret leak or missing flag): %d %s", func() []any { return []any{listRec.Code, listRec.Body.String()} })
	req401 := httptest.NewRequest(http.MethodPost, "/hooks/ops/routines/deploy-hook", bytes.NewBufferString(`{"ref":"main"}`))
	req401.Host = "127.0.0.1:3789"
	req401.Header.Set("X-Webhook-Secret", "wrong")
	rec401 := httptest.NewRecorder()
	mux.ServeHTTP(rec401, req401)
	tbLazyF(t, rec401.Code != http.StatusUnauthorized, "expected 401 for wrong secret, got %d %s", func() []any { return []any{rec401.Code, rec401.Body.String()} })
	req200 := httptest.NewRequest(http.MethodPost, "/hooks/ops/routines/deploy-hook", bytes.NewBufferString(`{"ref":"main"}`))
	req200.Host = "127.0.0.1:3789"
	req200.Header.Set("X-Webhook-Secret", "super-secret-123")
	rec200 := httptest.NewRecorder()
	mux.ServeHTTP(rec200, req200)
	tbLazyF(t, rec200.Code != http.StatusOK || !strings.Contains(rec200.Body.String(), `"trigger":"webhook"`), "expected 200 webhook run, got %d %s", func() []any { return []any{rec200.Code, rec200.Body.String()} })
}
func TestRoutineWebhookDetachesFromRequestContext(t *testing.T) {
	tmp := t.TempDir()
	store, bh, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), &blockingTestHarness{kind: "opencode", started: make(chan struct{}, 2), release: make(chan struct{}, 2), done: make(chan error, 2)}, harness.NewRegistry()
	reg.Register(bh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode", Schedules: []config.ScheduleConfig{{ID: "deploy-hook", Name: "Deploy Hook", Prompt: "handle deploy", WebhookTrigger: true, WebhookSecret: "detach-secret"}}}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	sched := scheduler.New(h)
	sctx, scancel := context.WithCancel(context.Background())
	defer scancel()
	sched.Start(sctx)
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	srv.SetScheduler(sched)
	defer srv.Shutdown(t.Context())
	reqCtx, reqCancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/hooks/ops/routines/deploy-hook", bytes.NewBufferString(`{"ref":"main"}`)).WithContext(reqCtx)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("X-Webhook-Secret", "detach-secret")
	rec, httpDone := httptest.NewRecorder(), make(chan struct{})
	go func() {
		srv.srv.Handler.ServeHTTP(rec, req)
		close(httpDone)
	}()
	select {
	case <-bh.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for routine webhook turn to start")
	}
	reqCancel()
	select {
	case <-httpDone:
	case <-time.After(3 * time.Second):
		t.Fatal("routine webhook handler did not exit after client disconnect")
	}
	bh.release <- struct{}{}
	select {
	case runErr := <-bh.done:
		tbFailIf(t, runErr != nil, "expected detached routine webhook to finish cleanly after caller disconnect, got %v", runErr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for detached routine webhook to complete")
	}
}
func TestRoutineDTOFieldsAndAsyncConcurrent409(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, bh, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), &blockingTestHarness{kind: "opencode", started: make(chan struct{}, 32), release: make(chan struct{}, 32), done: make(chan error, 32)}, harness.NewRegistry()
	reg.Register(bh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	sched := scheduler.New(h)
	h.SetOnSchedulesChanged(sched.Sync)
	sctx, scancel := context.WithCancel(context.Background())
	defer func() {
		scancel()
		sched.Wait()
	}()
	sched.Start(sctx)
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	srv.SetScheduler(sched)
	defer srv.Shutdown(t.Context())
	shLoc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		shLoc = time.FixedZone("CST", 8*3600)
	}
	futureRunAt := time.Now().In(shLoc).Add(48 * time.Hour).Format("2006-01-02 15:04")
	mux, createBody := srv.srv.Handler, fmt.Sprintf(`{"id":"watch-hook","name":"Watch Hook","runAt":"%s","timezone":"Asia/Shanghai","watchCommand":"echo hi","watchTimeoutSec":45,"webhookTrigger":true,"webhookSecret":"sec-async","prompt":"check"}`, futureRunAt)
	createReq := httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines", bytes.NewBufferString(createBody))
	createReq.Host = "127.0.0.1:3789"
	createRec := httptest.NewRecorder()
	mux.ServeHTTP(createRec, createReq)
	tbLazyF(t, createRec.Code != http.StatusCreated, "POST routine failed: %d %s", func() []any { return []any{createRec.Code, createRec.Body.String()} })
	gotBody := createRec.Body.String()
	for _, want := range []string{fmt.Sprintf(`"runAt":"%s"`, futureRunAt), `"timezone":"Asia/Shanghai"`, `"watchCommand":"echo hi"`, `"watchTimeoutSec":45`} {
		tbFailIf(t, !strings.Contains(gotBody, want), "expected %s in create DTO, got: %s", want, gotBody)
	}
	tbMust(t, h.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "ops", RoutineID: "watch-hook", LastHash: "abc", LastExitCode: 0, LastCheckedAt: "2026-12-12T12:00:00.000000000Z"}))
	listReq := httptest.NewRequest(http.MethodGet, "/api/bots/ops/routines", nil)
	listReq.Host = "127.0.0.1:3789"
	listRec := httptest.NewRecorder()
	mux.ServeHTTP(listRec, listReq)
	tbLazyF(t, listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), `"lastCheckedAt":"2026-12-12T12:00:00.000000000Z"`), "expected watchState.lastCheckedAt in list DTO, got %d %s", func() []any { return []any{listRec.Code, listRec.Body.String()} })
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/bots/ops/routines/watch-hook", bytes.NewBufferString(`{"timezone":"UTC","watchCommand":"","watchTimeoutSec":20}`))
	patchReq.Host = "127.0.0.1:3789"
	patchRec := httptest.NewRecorder()
	mux.ServeHTTP(patchRec, patchReq)
	tbLazyF(t, patchRec.Code != http.StatusOK || !strings.Contains(patchRec.Body.String(), `"timezone":"UTC"`) || !strings.Contains(patchRec.Body.String(), `"watchTimeoutSec":20`), "PATCH routine failed: %d %s", func() []any { return []any{patchRec.Code, patchRec.Body.String()} })
	const workers = 16
	var run202, run409, runOther atomic.Int32
	startGate := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startGate
			req := httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines/watch-hook/run?async=1", nil)
			req.Host = "127.0.0.1:3789"
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			switch rec.Code {
			case http.StatusAccepted:
				run202.Add(1)
			case http.StatusConflict:
				run409.Add(1)
			default:
				runOther.Add(1)
			}
		}()
	}
	close(startGate)
	wg.Wait()
	tbLazyF(t, run202.Load() != 1 || run409.Load() != workers-1 || runOther.Load() != 0, "async /run TOCTOU failure: 202=%d 409=%d other=%d", func() []any { return []any{run202.Load(), run409.Load(), runOther.Load()} })
	select {
	case <-bh.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async /run execution to start")
	}
	bh.release <- struct{}{}
	select {
	case <-bh.done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async /run execution to finish")
	}
	deadline := time.Now().Add(2 * time.Second)
	for sched.Status("ops")["watch-hook"].Running && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	var hook202, hook409, hookOther atomic.Int32
	hookGate := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-hookGate
			req := httptest.NewRequest(http.MethodPost, "/hooks/ops/routines/watch-hook?async=1", bytes.NewBufferString(`{"ev":"ping"}`))
			req.Host = "127.0.0.1:3789"
			req.Header.Set("X-Webhook-Secret", "sec-async")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			switch rec.Code {
			case http.StatusAccepted:
				hook202.Add(1)
			case http.StatusConflict:
				hook409.Add(1)
			default:
				hookOther.Add(1)
			}
		}()
	}
	close(hookGate)
	wg.Wait()
	tbLazyF(t, hook202.Load() != 1 || hook409.Load() != workers-1 || hookOther.Load() != 0, "async webhook TOCTOU failure: 202=%d 409=%d other=%d", func() []any { return []any{hook202.Load(), hook409.Load(), hookOther.Load()} })
	select {
	case <-bh.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async webhook execution to start")
	}
	bh.release <- struct{}{}
	select {
	case <-bh.done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async webhook execution to finish")
	}
}
func TestHTTPListAllRoutinesAndPrivacy(t *testing.T) {
	dir := t.TempDir()
	wsA, wsB, enabledTrue, enabledFalse := filepath.Join(dir, "ws-a"), filepath.Join(dir, "ws-b"), true, false
	cfg, reg := &config.HubConfig{ProjectRoot: dir, HTTP: config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "master-tok"}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops Bot", Harness: "opencode", Workspace: wsA, Schedules: []config.ScheduleConfig{{ID: "health-check", Name: "Health Check", EveryMinutes: 15, Prompt: "check", Enabled: &enabledTrue}, {ID: "paused-job", Name: "Paused Job", DailyAt: "09:00", Prompt: "pause", Enabled: &enabledFalse}}}, {ID: "secret", Name: "Private Bot", Harness: "opencode", Workspace: wsB, PrivateSessions: true, Schedules: []config.ScheduleConfig{{ID: "priv-job", Name: "Private Job", EveryMinutes: 60, Prompt: "secret", Enabled: &enabledTrue}}}}}, harness.NewRegistry()
	reg.Register(routineEchoHarness{})
	st := tbVal(state.NewStore(filepath.Join(dir, "hub.db")))(t)
	defer st.Close()
	h := hub.New(cfg, st, nil, reg)
	defer h.Close()
	_, _ = h.RecordRoutineRun(state.RoutineRun{BotID: "ops", RoutineID: "health-check", RoutineName: "Health Check", Trigger: "schedule", Status: "error", Error: "agy acp session/new timed out after 1m0s: context deadline exceeded", StartedAt: time.Now().UTC().Format(state.FixedWidthUTCFormat), FinishedAt: time.Now().UTC().Format(state.FixedWidthUTCFormat)})
	sched, srv := scheduler.New(h), NewHTTPServer(h, cfg.HTTP)
	srv.SetScheduler(sched)
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler
	doGet := func(path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:3789"
		tbIf(token != "", func() { req.Header.Set("Authorization", "Bearer "+token) })
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	recAll := doGet("/api/routines", "master-tok")
	tbLazyF(t, recAll.Code != http.StatusOK, "GET /api/routines = %d %s", func() []any { return []any{recAll.Code, recAll.Body.String()} })
	var allResp struct {
		Routines []routineDTO `json:"routines"`
	}
	tbMust(t, json.Unmarshal(recAll.Body.Bytes(), &allResp))
	tbLazyF(t, len(allResp.Routines) != 3, "expected 3 routines for master token, got %d (%+v)", func() []any { return []any{len(allResp.Routines), allResp.Routines} })
	tbFailIf(t, allResp.Routines[0].BotID != "ops" || allResp.Routines[0].BotName != "Ops Bot", "expected botId/botName populated, got %+v", allResp.Routines[0])
	recErr := doGet("/api/routines?status=error", "master-tok")
	tbLazyF(t, recErr.Code != http.StatusOK, "GET /api/routines?status=error = %d %s", func() []any { return []any{recErr.Code, recErr.Body.String()} })
	var errResp struct {
		Routines []routineDTO `json:"routines"`
	}
	tbMust(t, json.Unmarshal(recErr.Body.Bytes(), &errResp))
	tbLazyF(t, len(errResp.Routines) != 1 || errResp.Routines[0].ID != "health-check", "expected 1 failing routine, got %+v", func() []any { return []any{errResp.Routines} })
	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "bot"})
	defer h.RevokeScopedToken(scopedTok)
	recScoped := doGet("/api/routines", scopedTok)
	tbLazyF(t, recScoped.Code != http.StatusOK, "GET /api/routines (scoped) = %d %s", func() []any { return []any{recScoped.Code, recScoped.Body.String()} })
	var scopedResp struct {
		Routines []routineDTO `json:"routines"`
	}
	tbMust(t, json.Unmarshal(recScoped.Body.Bytes(), &scopedResp))
	for _, rt := range scopedResp.Routines {
		tbFailIf(t, rt.BotID == "secret", "scoped token for ops leaked private bot routine: %+v", rt)
	}
	tbLazyF(t, len(scopedResp.Routines) != 2, "expected 2 routines for scoped ops token, got %d", func() []any { return []any{len(scopedResp.Routines)} })
	recPriv := doGet("/api/routines?botId=secret", scopedTok)
	tbFailIf(t, recPriv.Code != http.StatusForbidden, "GET /api/routines?botId=secret (scoped ops) = %d, want 403", recPriv.Code)
}
func TestHTTPListAllRoutinesBatchAndPermissions(t *testing.T) {
	dir := t.TempDir()
	enabledTrue := true
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "master-tok"},
		Bots: []config.BotConfig{
			{
				ID:        "ops",
				Name:      "Ops Bot",
				Harness:   "opencode",
				Workspace: filepath.Join(dir, "ws-ops"),
				Schedules: []config.ScheduleConfig{
					{ID: "err-unacked", Name: "Err Unacked", EveryMinutes: 15, Prompt: "p", Enabled: &enabledTrue},
					{ID: "err-acked", Name: "Err Acked", EveryMinutes: 15, Prompt: "p", Enabled: &enabledTrue},
					{ID: "watch-fail", Name: "Watch Fail", EveryMinutes: 15, WatchCommand: "echo check", Prompt: "p", Enabled: &enabledTrue},
					{ID: "no-runs", Name: "No Runs", EveryMinutes: 15, Prompt: "p", Enabled: &enabledTrue},
				},
			},
			{
				ID:        "dev",
				Name:      "Dev Bot",
				Harness:   "opencode",
				Workspace: filepath.Join(dir, "ws-dev"),
				Schedules: []config.ScheduleConfig{
					{ID: "dev-ok", Name: "Dev OK", EveryMinutes: 30, Prompt: "p", Enabled: &enabledTrue},
				},
			},
			{
				ID:              "secret",
				Name:            "Private Bot",
				Harness:         "opencode",
				Workspace:       filepath.Join(dir, "ws-secret"),
				PrivateSessions: true,
				Schedules: []config.ScheduleConfig{
					{ID: "priv-err", Name: "Priv Err", EveryMinutes: 60, Prompt: "p", Enabled: &enabledTrue},
				},
			},
		},
	}
	reg := harness.NewRegistry()
	reg.Register(routineEchoHarness{})
	st := tbVal(state.NewStore(filepath.Join(dir, "hub.db")))(t)
	defer st.Close()
	h := hub.New(cfg, st, nil, reg)
	defer h.Close()

	ts := "2026-12-20T05:00:00Z"
	_, _ = h.RecordRoutineRun(state.RoutineRun{ID: "r_unacked", BotID: "ops", RoutineID: "err-unacked", Status: "error", Error: "boom", StartedAt: ts, FinishedAt: ts})
	_, _ = h.RecordRoutineRun(state.RoutineRun{ID: "r_acked", BotID: "ops", RoutineID: "err-acked", Status: "error", Error: "old", StartedAt: ts, FinishedAt: ts})
	_, err := h.AckRoutineError("ops", "err-acked")
	tbMust(t, err)
	tbMust(t, h.UpsertRoutineWatchState(state.RoutineWatchState{BotID: "ops", RoutineID: "watch-fail", LastHash: "w1", LastExitCode: 2, LastCheckedAt: ts}))
	_, _ = h.RecordRoutineRun(state.RoutineRun{ID: "r_dev_ok", BotID: "dev", RoutineID: "dev-ok", Status: "ok", StartedAt: ts, FinishedAt: ts})
	_, _ = h.RecordRoutineRun(state.RoutineRun{ID: "r_priv_err", BotID: "secret", RoutineID: "priv-err", Status: "error", Error: "secret-err", StartedAt: ts, FinishedAt: ts})

	sched, srv := scheduler.New(h), NewHTTPServer(h, cfg.HTTP)
	srv.SetScheduler(sched)
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler

	doGet := func(path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Master sees all 6 routines with accurate prefetched state.
	recAll := doGet("/api/routines", "master-tok")
	tbFailIf(t, recAll.Code != http.StatusOK, "master GET /api/routines = %d %s", recAll.Code, recAll.Body.String())
	var allResp struct {
		Routines []routineDTO `json:"routines"`
	}
	tbMust(t, json.Unmarshal(recAll.Body.Bytes(), &allResp))
	tbFailIf(t, len(allResp.Routines) != 6, "master routines len = %d, want 6", len(allResp.Routines))
	byKey := make(map[string]routineDTO, len(allResp.Routines))
	for _, dto := range allResp.Routines {
		byKey[dto.BotID+"/"+dto.ID] = dto
	}
	if d := byKey["ops/err-unacked"]; !d.HasActiveError || d.ErrorAcked || d.LastRun == nil || d.LastRun.ID != "r_unacked" {
		t.Fatalf("ops/err-unacked = %+v", d)
	}
	if d := byKey["ops/err-acked"]; d.HasActiveError || !d.ErrorAcked || d.ErrorAckedAt == "" {
		t.Fatalf("ops/err-acked = %+v", d)
	}
	if d := byKey["ops/watch-fail"]; !d.HasActiveError || d.WatchState == nil || d.WatchState.LastExitCode != 2 {
		t.Fatalf("ops/watch-fail = %+v", d)
	}
	if d := byKey["ops/no-runs"]; d.LastRun != nil || d.HasActiveError || d.ErrorAcked {
		t.Fatalf("ops/no-runs = %+v", d)
	}
	if d := byKey["dev/dev-ok"]; d.HasActiveError || d.LastRun == nil || d.LastRun.ID != "r_dev_ok" {
		t.Fatalf("dev/dev-ok = %+v", d)
	}
	if d := byKey["secret/priv-err"]; !d.HasActiveError || d.LastRun == nil || d.LastRun.ID != "r_priv_err" {
		t.Fatalf("secret/priv-err = %+v", d)
	}

	// Status filter returns only unacked active errors.
	recErr := doGet("/api/routines?status=error", "master-tok")
	var errResp struct {
		Routines []routineDTO `json:"routines"`
	}
	tbMust(t, json.Unmarshal(recErr.Body.Bytes(), &errResp))
	tbFailIf(t, len(errResp.Routines) != 3, "master ?status=error len = %d, want 3", len(errResp.Routines))

	// Scoped token for ops must not see secret bot routines.
	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "bot"})
	defer h.RevokeScopedToken(scopedTok)
	recScoped := doGet("/api/routines", scopedTok)
	tbFailIf(t, recScoped.Code != http.StatusOK, "scoped GET /api/routines = %d", recScoped.Code)
	var scopedResp struct {
		Routines []routineDTO `json:"routines"`
	}
	tbMust(t, json.Unmarshal(recScoped.Body.Bytes(), &scopedResp))
	tbFailIf(t, len(scopedResp.Routines) != 5, "scoped routines len = %d, want 5", len(scopedResp.Routines))
	for _, dto := range scopedResp.Routines {
		tbFailIf(t, dto.BotID == "secret", "scoped token leaked private bot routine: %+v", dto)
	}
	recPriv := doGet("/api/routines?botId=secret", scopedTok)
	tbFailIf(t, recPriv.Code != http.StatusForbidden, "scoped ?botId=secret = %d, want 403", recPriv.Code)
}

type routineAltEchoHarness struct{}

func (routineAltEchoHarness) Kind() string                             { return "codex" }
func (routineAltEchoHarness) Label() string                            { return "Codex" }
func (routineAltEchoHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (routineAltEchoHarness) Close()                                   {}
func (routineAltEchoHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "codex_ses", Text: "ok from codex"}, nil
}
func TestRoutineHTTPHarnessAndModel(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(routineEchoHarness{})
	reg.Register(routineAltEchoHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode", Model: "anthropic/claude-sonnet-4"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	sched := scheduler.New(h)
	sctx, scancel := context.WithCancel(context.Background())
	defer func() {
		scancel()
		sched.Wait()
	}()
	sched.Start(sctx)
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	srv.SetScheduler(sched)
	defer srv.Shutdown(t.Context())
	mux, badReq := srv.srv.Handler, httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines", bytes.NewBufferString(`{"name":"Bad","everyMinutes":10,"harness":"unknown","prompt":"hi"}`))
	badReq.Host = "127.0.0.1:3789"
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	tbLazyF(t, badRec.Code < 400 || badRec.Code >= 500, "expected 4xx for unknown routine harness, got %d %s", func() []any { return []any{badRec.Code, badRec.Body.String()} })
	createReq := httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines", bytes.NewBufferString(`{"id":"alt-check","name":"Alt Check","everyMinutes":15,"harness":"codex","model":"o3","prompt":"check"}`))
	createReq.Host = "127.0.0.1:3789"
	createRec := httptest.NewRecorder()
	mux.ServeHTTP(createRec, createReq)
	tbLazyF(t, createRec.Code != http.StatusCreated, "POST routines failed: %d %s", func() []any { return []any{createRec.Code, createRec.Body.String()} })
	tbLazyF(t, !strings.Contains(createRec.Body.String(), `"harness":"codex"`) || !strings.Contains(createRec.Body.String(), `"model":"o3"`), "expected harness/model in create DTO, got %s", func() []any { return []any{createRec.Body.String()} })
	runReq := httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines/alt-check/run", nil)
	runReq.Host = "127.0.0.1:3789"
	runRec := httptest.NewRecorder()
	mux.ServeHTTP(runRec, runReq)
	tbLazyF(t, runRec.Code != http.StatusOK || !strings.Contains(runRec.Body.String(), `"harness":"codex"`) || !strings.Contains(runRec.Body.String(), `"model":"o3"`), "POST run missing harness/model: %d %s", func() []any { return []any{runRec.Code, runRec.Body.String()} })
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/bots/ops/routines/alt-check", bytes.NewBufferString(`{"harness":"","model":""}`))
	patchReq.Host = "127.0.0.1:3789"
	patchRec := httptest.NewRecorder()
	mux.ServeHTTP(patchRec, patchReq)
	tbLazyF(t, patchRec.Code != http.StatusOK, "PATCH routine clear harness/model failed: %d %s", func() []any { return []any{patchRec.Code, patchRec.Body.String()} })
	var cleared routineDTO
	tbMust(t, json.Unmarshal(patchRec.Body.Bytes(), &cleared))
	tbFailIf(t, cleared.Harness != "" || cleared.Model != "", "expected top-level harness/model cleared in PATCH response, got %+v", cleared)
	tbFailIf(t, cleared.LastRun == nil || cleared.LastRun.Harness != "codex" || cleared.LastRun.Model != "o3", "expected historical lastRun to preserve harness/model, got %+v", cleared.LastRun)
}
func TestCrossBotRoutineMutationAuthMatrix(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	wsAlpha, wsBeta, wsSecret, enabledTrue := filepath.Join(dir, "ws-alpha"), filepath.Join(dir, "ws-beta"), filepath.Join(dir, "ws-secret"), true
	cfg, reg := &config.HubConfig{ProjectRoot: dir, SharedDir: filepath.Join(dir, "shared"), StateFile: filepath.Join(dir, "hub.db"), HTTP: config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-tok"}, Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "opencode", Workspace: wsAlpha}, {ID: "beta", Name: "Beta", Harness: "opencode", Workspace: wsBeta, Schedules: []config.ScheduleConfig{{ID: "beta-watch", Name: "Beta Watch", EveryMinutes: 30, Prompt: "check beta", Enabled: &enabledTrue}}}, {ID: "secret", Name: "Secret", Harness: "opencode", Workspace: wsSecret, PrivateSessions: true, Schedules: []config.ScheduleConfig{{ID: "secret-watch", Name: "Secret Watch", EveryMinutes: 30, Prompt: "check secret", Enabled: &enabledTrue}}}}}, harness.NewRegistry()
	reg.Register(routineEchoHarness{})
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	tbMust(t, err)
	defer st.Close()
	h := hub.New(cfg, st, nil, reg)
	defer h.Close()
	sched, srv := scheduler.New(h), NewHTTPServer(h, cfg.HTTP)
	srv.SetScheduler(sched)
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler
	doReq := func(method, path, token, body string) *httptest.ResponseRecorder {
		var bodyReader *bytes.Reader
		if body != "" {
			bodyReader = bytes.NewReader([]byte(body))
		} else {
			bodyReader = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, bodyReader)
		req.Host = "127.0.0.1:3789"
		tbIf(token != "", func() { req.Header.Set("Authorization", "Bearer "+token) })
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	coordTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha"})
	defer h.RevokeScopedToken(coordTok)
	taskTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_sub_1"})
	defer h.RevokeScopedToken(taskTok)
	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_cu_1", Role: "computer_use", DeviceID: "local"})
	defer h.RevokeScopedToken(cuTok)
	doReqWithApproval := func(method, path, token, body, wantPrefix, decision string) *httptest.ResponseRecorder {
		done := make(chan struct{})
		go func() {
			waitAndReplyCrossBotApproval(t, h, "alpha", wantPrefix, decision)
			close(done)
		}()
		rec := doReq(method, path, token, body)
		<-done
		return rec
	}
	if rec := doReqWithApproval(http.MethodPost, "/api/bots/beta/routines", coordTok, `{"id":"beta-denied","name":"Beta Denied","everyMinutes":15,"prompt":"run beta"}`, "cross_bot:create_routine:beta", "reject"); rec.Code != http.StatusForbidden {
		t.Fatalf("rejected coordinator POST /api/bots/beta/routines = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doReqWithApproval(http.MethodPost, "/api/bots/beta/routines", coordTok, `{"id":"beta-created","name":"Beta Created","everyMinutes":15,"prompt":"run beta"}`, "cross_bot:create_routine:beta", "allow_once"); rec.Code != http.StatusCreated {
		t.Fatalf("approved coordinator POST /api/bots/beta/routines = %d %s, want 201", rec.Code, rec.Body.String())
	}
	if rec := doReqWithApproval(http.MethodPatch, "/api/bots/beta/routines/beta-created", coordTok, `{"name":"Beta Renamed"}`, "cross_bot:update_routine:beta", "allow_once"); rec.Code != http.StatusOK {
		t.Fatalf("approved coordinator PATCH /api/bots/beta/routines/beta-created = %d %s, want 200", rec.Code, rec.Body.String())
	} else {
		var dto routineDTO
		if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil || dto.Name != "Beta Renamed" {
			t.Fatalf("expected renamed routine Beta Renamed, got err=%v body=%s", err, rec.Body.String())
		}
	}
	if rec := doReqWithApproval(http.MethodPost, "/api/bots/beta/routines/beta-created/run?async=1", coordTok, `{}`, "cross_bot:run_routine:beta", "allow_once"); rec.Code != http.StatusAccepted {
		t.Fatalf("approved coordinator POST /api/bots/beta/routines/beta-created/run?async=1 = %d %s, want 202", rec.Code, rec.Body.String())
	}
	if rec := doReqWithApproval(http.MethodDelete, "/api/bots/beta/routines/beta-created", coordTok, "", "cross_bot:delete_routine:beta", "allow_once"); rec.Code != http.StatusOK {
		t.Fatalf("approved coordinator DELETE /api/bots/beta/routines/beta-created = %d %s, want 200", rec.Code, rec.Body.String())
	}
	for _, tc := range []struct{ method, path, body string }{{http.MethodPost, "/api/bots/secret/routines", `{"name":"Blocked","everyMinutes":15,"prompt":"no"}`}, {http.MethodPatch, "/api/bots/secret/routines/secret-watch", `{"name":"Renamed"}`}, {http.MethodPost, "/api/bots/secret/routines/secret-watch/run?async=1", `{}`}, {http.MethodDelete, "/api/bots/secret/routines/secret-watch", ""}} {
		if rec := doReq(tc.method, tc.path, coordTok, tc.body); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "private") {
			t.Fatalf("coordinator %s %s on private bot = %d %s, want 403 private", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	for _, tc := range []struct{ method, path, body string }{{http.MethodPost, "/api/bots/beta/routines", `{"name":"Sub Blocked","everyMinutes":15,"prompt":"no"}`}, {http.MethodPatch, "/api/bots/beta/routines/beta-watch", `{"name":"Sub Renamed"}`}, {http.MethodPost, "/api/bots/beta/routines/beta-watch/run?async=1", `{}`}, {http.MethodDelete, "/api/bots/beta/routines/beta-watch", ""}} {
		if rec := doReq(tc.method, tc.path, taskTok, tc.body); rec.Code != http.StatusForbidden {
			t.Fatalf("sub-task %s %s on teammate bot = %d %s, want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	if rec := doReq(http.MethodPost, "/api/bots/alpha/routines", taskTok, `{"id":"alpha-sub","name":"Alpha Self","everyMinutes":20,"prompt":"self"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("sub-task POST own /api/bots/alpha/routines = %d %s, want 403", rec.Code, rec.Body.String())
	}
	for _, tc := range []struct{ method, path, body string }{{http.MethodPost, "/api/bots/alpha/routines", `{"name":"CU","everyMinutes":10,"prompt":"no"}`}, {http.MethodPost, "/api/bots/beta/routines", `{"name":"CU","everyMinutes":10,"prompt":"no"}`}, {http.MethodPatch, "/api/bots/beta/routines/beta-watch", `{"name":"CU"}`}, {http.MethodDelete, "/api/bots/beta/routines/beta-watch", ""}} {
		if rec := doReq(tc.method, tc.path, cuTok, tc.body); rec.Code != http.StatusForbidden {
			t.Fatalf("computer_use %s %s = %d %s, want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}
func TestRoutineTargetDeviceDTOAndMergePeerURL(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(&blockingTestHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	sched := scheduler.New(h)
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	srv.SetScheduler(sched)
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler
	createReq := httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines", bytes.NewBufferString(`{"id":"pinned-rec","name":"Pinned Rec","everyMinutes":10,"targetDevice":"predator-a0c1","failoverPolicy":"primary_only","prompt":"record"}`))
	createReq.Host = "127.0.0.1:3789"
	createRec := httptest.NewRecorder()
	mux.ServeHTTP(createRec, createReq)
	tbLazyF(t, createRec.Code != http.StatusCreated, "POST routine failed: %d %s", func() []any { return []any{createRec.Code, createRec.Body.String()} })
	var dto routineDTO
	tbMust(t, json.Unmarshal(createRec.Body.Bytes(), &dto))
	tbFailIf(t, dto.TargetDevice != "predator-a0c1" || dto.FailoverPolicy != "primary_only", "unexpected DTO: %+v", dto)
	runReq := httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines/pinned-rec/run?async=1", nil)
	runReq.Host = "127.0.0.1:3789"
	runRec := httptest.NewRecorder()
	mux.ServeHTTP(runRec, runReq)
	tbFailIf(t, runRec.Code != http.StatusBadGateway, "expected 502 when primary_only targetDevice is offline/unavailable, got %d %s", runRec.Code, runRec.Body.String())
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/bots/ops/routines/pinned-rec", bytes.NewBufferString(`{"targetDevice":"","failoverPolicy":"auto"}`))
	patchReq.Host = "127.0.0.1:3789"
	patchRec := httptest.NewRecorder()
	mux.ServeHTTP(patchRec, patchReq)
	tbLazyF(t, patchRec.Code != http.StatusOK, "PATCH routine failed: %d %s", func() []any { return []any{patchRec.Code, patchRec.Body.String()} })
	var patched routineDTO
	tbMust(t, json.Unmarshal(patchRec.Body.Bytes(), &patched))
	tbFailIf(t, patched.TargetDevice != "" || patched.FailoverPolicy != "auto", "unexpected patched DTO: %+v", patched)
	id, err := mesh.GenerateIdentity()
	tbMust(t, err)
	oldURL := "mesh://" + id.PeerID.String() + "@192.168.31.13:46167?tailcat=tc_old#token=my-tok"
	updated := mergeDiscoveredMeshPeerURL(oldURL, id.PeerID, []string{"192.168.31.13:55894"}, "tc_new")
	tbFailIf(t, !strings.Contains(updated, "@192.168.31.13:55894") || !strings.Contains(updated, "tailcat=tc_new") || !strings.HasSuffix(updated, "#token=my-tok"), "unexpected merged mesh URL: %q", updated)
}

type routineTokenCaptureHarness struct {
	mu      sync.Mutex
	token   string
	started chan struct{}
	release chan struct{}
}

func (h *routineTokenCaptureHarness) Kind() string                             { return "opencode" }
func (h *routineTokenCaptureHarness) Label() string                            { return "OpenCode" }
func (h *routineTokenCaptureHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (h *routineTokenCaptureHarness) Close()                                   {}
func (h *routineTokenCaptureHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	h.mu.Lock()
	h.token = opts.ExtraEnv["PEBBLE_API_TOKEN"]
	h.mu.Unlock()
	select {
	case h.started <- struct{}{}:
	default:
	}
	select {
	case <-h.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_tok_ses", Text: "ok"}, nil
}

func TestRoutineScopedTokenToggleEnabledAuthz(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	wsEcho, wsOther := filepath.Join(dir, "ws-echo"), filepath.Join(dir, "ws-other")
	enabledTrue, enabledFalse := true, false
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		SharedDir:   filepath.Join(dir, "shared"),
		StateFile:   filepath.Join(dir, "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-tok"},
		Bots: []config.BotConfig{
			{
				ID: "echo", Name: "Echo", Harness: "opencode", Workspace: wsEcho,
				Schedules: []config.ScheduleConfig{
					{ID: "live-stream-webhook", Name: "Live Stream Webhook", WebhookTrigger: true, WebhookSecret: "sec-live", Prompt: "toggle summary", Enabled: &enabledTrue},
					{ID: "live-rolling-summary", Name: "Live Rolling Summary", EveryMinutes: 5, Prompt: "summarize stream", Enabled: &enabledFalse},
				},
			},
			{
				ID: "other", Name: "Other", Harness: "opencode", Workspace: wsOther,
				Schedules: []config.ScheduleConfig{
					{ID: "other-job", Name: "Other Job", EveryMinutes: 10, Prompt: "check other", Enabled: &enabledTrue},
				},
			},
		},
	}
	capture := &routineTokenCaptureHarness{started: make(chan struct{}, 1), release: make(chan struct{})}
	reg := harness.NewRegistry()
	reg.Register(capture)
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	tbMust(t, err)
	defer st.Close()
	h := hub.New(cfg, st, nil, reg)
	defer h.Close()
	sched, srv := scheduler.New(h), NewHTTPServer(h, cfg.HTTP)
	srv.SetScheduler(sched)
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler

	doReq := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Verify real SpawnTask(Kind=routine) issues a scoped token carrying TaskKind="routine".
	task, err := h.SpawnTask(context.Background(), hub.TaskSpawnRequest{
		BotID:           "echo",
		Kind:            state.TaskKindRoutine,
		Title:           "Live Stream Webhook",
		Prompt:          "handle live webhook",
		RoutineID:       "live-stream-webhook",
		RoutineName:     "Live Stream Webhook",
		Trigger:         "webhook",
		ManagedDelivery: true,
	})
	tbMust(t, err)
	select {
	case <-capture.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for spawned routine task to start")
	}
	defer func() {
		close(capture.release)
		_, _ = h.WaitTask(context.Background(), task.ID)
	}()

	capture.mu.Lock()
	routineTok := capture.token
	capture.mu.Unlock()
	if routineTok == "" {
		t.Fatal("expected spawned routine task to receive scoped token")
	}
	claims, ok := h.LookupScopedToken(routineTok)
	if !ok || claims.TaskKind != state.TaskKindRoutine || claims.BotID != "echo" || claims.TaskID != task.ID {
		t.Fatalf("unexpected routine scoped token claims: ok=%v claims=%+v", ok, claims)
	}

	workerTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "echo", TaskID: "tsk_worker_1", TaskKind: state.TaskKindWorker})
	defer h.RevokeScopedToken(workerTok)
	desktopTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "echo", TaskID: "tsk_desktop_1", TaskKind: state.TaskKindDesktop})
	defer h.RevokeScopedToken(desktopTok)

	// 1. Routine can toggle same-bot routine enabled (false -> true -> false): 200.
	recEnable := doReq(http.MethodPatch, "/api/bots/echo/routines/live-rolling-summary", routineTok, `{"enabled":true}`)
	if recEnable.Code != http.StatusOK {
		t.Fatalf("routine PATCH same-bot enabled=true status = %d, want 200 (body=%s)", recEnable.Code, recEnable.Body.String())
	}
	var enabledDTO routineDTO
	tbMust(t, json.Unmarshal(recEnable.Body.Bytes(), &enabledDTO))
	tbFailIf(t, !enabledDTO.Enabled, "expected routine enabled=true after routine toggle, got %+v", enabledDTO)

	recDisable := doReq(http.MethodPatch, "/api/bots/echo/routines/live-rolling-summary", routineTok, `{"enabled":false}`)
	if recDisable.Code != http.StatusOK {
		t.Fatalf("routine PATCH same-bot enabled=false status = %d, want 200 (body=%s)", recDisable.Code, recDisable.Body.String())
	}
	var disabledDTO routineDTO
	tbMust(t, json.Unmarshal(recDisable.Body.Bytes(), &disabledDTO))
	tbFailIf(t, disabledDTO.Enabled, "expected routine enabled=false after routine toggle, got %+v", disabledDTO)

	// 2. Routine cannot modify any other field or send unknown/empty/null fields: 403.
	forbiddenBodies := []struct {
		name string
		body string
	}{
		{"prompt_only", `{"prompt":"override prompt"}`},
		{"watch_command_only", `{"watchCommand":"echo pwned"}`},
		{"enabled_and_prompt", `{"enabled":true,"prompt":"override prompt"}`},
		{"enabled_and_watch_command", `{"enabled":true,"watchCommand":"echo pwned"}`},
		{"enabled_and_every_minutes", `{"enabled":true,"everyMinutes":1}`},
		{"enabled_and_null_prompt", `{"enabled":true,"prompt":null}`},
		{"enabled_and_unknown_field", `{"enabled":true,"unknownField":true}`},
		{"unknown_field_only", `{"unknownField":true}`},
		{"empty_patch", `{}`},
		{"null_enabled", `{"enabled":null}`},
		{"uppercase_enabled_key", `{"Enabled":true}`},
	}
	for _, tc := range forbiddenBodies {
		t.Run("routine_forbidden_patch_"+tc.name, func(t *testing.T) {
			rec := doReq(http.MethodPatch, "/api/bots/echo/routines/live-rolling-summary", routineTok, tc.body)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("routine PATCH %s status = %d, want 403 (body=%s)", tc.body, rec.Code, rec.Body.String())
			}
		})
	}

	// 3. Routine cannot toggle cross-bot routine enabled: 403.
	if rec := doReq(http.MethodPatch, "/api/bots/other/routines/other-job", routineTok, `{"enabled":false}`); rec.Code != http.StatusForbidden {
		t.Fatalf("routine PATCH cross-bot enabled status = %d, want 403 (body=%s)", rec.Code, rec.Body.String())
	}

	// 4. worker / desktop sub-tasks cannot toggle same-bot routine enabled: 403.
	if rec := doReq(http.MethodPatch, "/api/bots/echo/routines/live-rolling-summary", workerTok, `{"enabled":true}`); rec.Code != http.StatusForbidden {
		t.Fatalf("worker PATCH same-bot enabled status = %d, want 403 (body=%s)", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPatch, "/api/bots/echo/routines/live-rolling-summary", desktopTok, `{"enabled":true}`); rec.Code != http.StatusForbidden {
		t.Fatalf("desktop PATCH same-bot enabled status = %d, want 403 (body=%s)", rec.Code, rec.Body.String())
	}

	// 5. Routine cannot create, delete, or manually run routines: 403.
	for _, tc := range []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"create", http.MethodPost, "/api/bots/echo/routines", `{"name":"Injected","everyMinutes":5,"prompt":"bad"}`},
		{"delete", http.MethodDelete, "/api/bots/echo/routines/live-rolling-summary", ""},
		{"run", http.MethodPost, "/api/bots/echo/routines/live-rolling-summary/run?async=1", `{}`},
	} {
		t.Run("routine_forbidden_"+tc.name, func(t *testing.T) {
			rec := doReq(tc.method, tc.path, routineTok, tc.body)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("routine %s %s status = %d, want 403 (body=%s)", tc.method, tc.path, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestHTTPRoutinePortabilityGuardAndPinnedOfflineDTO(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(&blockingTestHarness{kind: "opencode"})
	// Pre-seed a legacy unpinned routine with a host-local path to verify disabling still works.
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{{
			ID:        "flint",
			Name:      "Flint",
			Workspace: filepath.Join(tmp, "workspaces", "flint"),
			Harness:   "opencode",
			Schedules: []config.ScheduleConfig{{
				ID:           "legacy-ci",
				Name:         "Legacy CI",
				EveryMinutes: 10,
				WatchCommand: `python3 "$HOME/.ezra-mail-watch.py" --ci-fp-other`,
				Prompt:       "Inspect CI.",
			}},
		}},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	sched := scheduler.New(h)
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", WebhookSecret: "hook-secret"})
	srv.SetScheduler(sched)
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = "127.0.0.1:3789"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// 1. Creating an unpinned routine with host-private path or SSH is rejected with HTTP 400 + code=routine_not_portable.
	badRec := doReq(http.MethodPost, "/api/bots/flint/routines", `{"id":"bad-ci","name":"Bad CI","everyMinutes":10,"watchCommand":"python3 \"$HOME/.ezra-mail-watch.py\" --ci-fp-other","prompt":"check"}`)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unpinned local-path routine, got %d %s", badRec.Code, badRec.Body.String())
	}
	var errResp struct {
		Code   string                           `json:"code"`
		Issues []config.RoutinePortabilityIssue `json:"issues"`
	}
	tbMust(t, json.Unmarshal(badRec.Body.Bytes(), &errResp))
	tbFailIf(t, errResp.Code != "routine_not_portable" || len(errResp.Issues) == 0, "unexpected portability error response: %+v", errResp)

	// 2. Creating a pinned routine without failoverPolicy defaults to primary_only, allows host-local path, and exposes targetDeviceOffline=true.
	pinRec := doReq(http.MethodPost, "/api/bots/flint/routines", `{"id":"pinned-xcode","name":"Xcode Build","everyMinutes":60,"webhookTrigger":true,"targetDevice":"mac-mini","watchCommand":"bash ~/xcode-check.sh","prompt":"build"}`)
	if pinRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for pinned routine, got %d %s", pinRec.Code, pinRec.Body.String())
	}
	var pinDTO routineDTO
	tbMust(t, json.Unmarshal(pinRec.Body.Bytes(), &pinDTO))
	tbFailIf(t, pinDTO.FailoverPolicy != "primary_only" || !pinDTO.TargetDeviceOffline || len(pinDTO.PortabilityWarnings) != 0, "unexpected pinned DTO: %+v", pinDTO)

	// 3. Webhook on offline hard-pinned routine returns 502 with code=target_device_offline instead of running locally.
	whReq := httptest.NewRequest(http.MethodPost, "/hooks/flint/routines/pinned-xcode", bytes.NewBufferString(`{"event":"push"}`))
	whReq.Host = "127.0.0.1:3789"
	whReq.Header.Set("X-Webhook-Secret", "hook-secret")
	whRec := httptest.NewRecorder()
	mux.ServeHTTP(whRec, whReq)
	if whRec.Code != http.StatusBadGateway || !strings.Contains(whRec.Body.String(), `"target_device_offline"`) {
		t.Fatalf("expected 502 target_device_offline on webhook for offline pinned routine, got %d %s", whRec.Code, whRec.Body.String())
	}

	// 4. Toggling enabled=false on a legacy routine with host-local watchCommand still succeeds.
	toggleRec := doReq(http.MethodPatch, "/api/bots/flint/routines/legacy-ci", `{"enabled":false}`)
	if toggleRec.Code != http.StatusOK {
		t.Fatalf("expected 200 disabling legacy routine, got %d %s", toggleRec.Code, toggleRec.Body.String())
	}
	var legacyDTO routineDTO
	tbMust(t, json.Unmarshal(toggleRec.Body.Bytes(), &legacyDTO))
	tbFailIf(t, legacyDTO.Enabled || len(legacyDTO.PortabilityWarnings) == 0, "expected disabled legacy DTO with portabilityWarnings, got %+v", legacyDTO)
}

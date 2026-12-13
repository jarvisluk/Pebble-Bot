package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/scheduler"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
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

func (routineEchoHarness) Kind() string { return "opencode" }

func (routineEchoHarness) Label() string { return "OpenCode" }

func (routineEchoHarness) Models(context.Context) ([]string, error) { return nil, nil }

func (routineEchoHarness) Close() {}

func (routineEchoHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_ses", Text: "巡检报告：一切正常"}, nil
}

func TestRoutineHTTPRoutes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(routineEchoHarness{})

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"},
		},
	}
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

	createReq := httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines", bytes.NewBufferString(`{"name":"Disk Check","everyMinutes":15,"prompt":"check df","mainDelivery":"receipt"}`))
	createReq.Host = "127.0.0.1:3789"
	createRec := httptest.NewRecorder()
	mux.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated || !strings.Contains(createRec.Body.String(), `"id":"disk-check"`) {
		t.Fatalf("POST routines failed: %d %s", createRec.Code, createRec.Body.String())
	}

	patchReq := httptest.NewRequest(http.MethodPatch, "/api/bots/ops/routines/disk-check", bytes.NewBufferString(`{"everyMinutes":30,"mainDelivery":"receipt"}`))
	patchReq.Host = "127.0.0.1:3789"
	patchRec := httptest.NewRecorder()
	mux.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK || !strings.Contains(patchRec.Body.String(), `"everyMinutes":30`) {
		t.Fatalf("PATCH routine failed: %d %s", patchRec.Code, patchRec.Body.String())
	}

	runReq := httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines/disk-check/run", nil)
	runReq.Host = "127.0.0.1:3789"
	runRec := httptest.NewRecorder()
	mux.ServeHTTP(runRec, runReq)
	if runRec.Code != http.StatusOK || !strings.Contains(runRec.Body.String(), "巡检报告") {
		t.Fatalf("POST run failed: %d %s", runRec.Code, runRec.Body.String())
	}

	listReq := httptest.NewRequest(http.MethodGet, "/api/bots/ops/routines", nil)
	listReq.Host = "127.0.0.1:3789"
	listRec := httptest.NewRecorder()
	mux.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), `"disk-check"`) || !strings.Contains(listRec.Body.String(), `"lastRun"`) {
		t.Fatalf("GET routines failed: %d %s", listRec.Code, listRec.Body.String())
	}

	runsReq := httptest.NewRequest(http.MethodGet, "/api/bots/ops/routine-runs?routineId=disk-check", nil)
	runsReq.Host = "127.0.0.1:3789"
	runsRec := httptest.NewRecorder()
	mux.ServeHTTP(runsRec, runsReq)
	if runsRec.Code != http.StatusOK || !strings.Contains(runsRec.Body.String(), `"runs":[`) {
		t.Fatalf("GET routine-runs failed: %d %s", runsRec.Code, runsRec.Body.String())
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/bots/ops/routines/disk-check", nil)
	delReq.Host = "127.0.0.1:3789"
	delRec := httptest.NewRecorder()
	mux.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE routine failed: %d %s", delRec.Code, delRec.Body.String())
	}
}

func TestRoutineWebhookEndpointAndSecretRedaction(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&blockingDesktopHarness{})

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"},
		},
	}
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

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:     "cron-only",
		Name:   "Cron Only",
		Cron:   "*/5 * * * *",
		Prompt: "check",
	}); err != nil {
		t.Fatal(err)
	}
	req403 := httptest.NewRequest(http.MethodPost, "/hooks/ops/routines/cron-only", bytes.NewBufferString(`{}`))
	req403.Host = "127.0.0.1:3789"
	rec403 := httptest.NewRecorder()
	mux.ServeHTTP(rec403, req403)
	if rec403.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for routine without webhookTrigger, got %d %s", rec403.Code, rec403.Body.String())
	}

	if _, err := h.CreateRoutine("ops", config.ScheduleConfig{
		ID:             "deploy-hook",
		Name:           "Deploy Hook",
		WebhookTrigger: true,
		WebhookSecret:  "super-secret-123",
		Prompt:         "process deploy",
	}); err != nil {
		t.Fatal(err)
	}
	listReq := httptest.NewRequest(http.MethodGet, "/api/bots/ops/routines", nil)
	listReq.Host = "127.0.0.1:3789"
	listRec := httptest.NewRecorder()
	mux.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK || strings.Contains(listRec.Body.String(), "super-secret-123") || !strings.Contains(listRec.Body.String(), `"webhookSecretSet":true`) {
		t.Fatalf("unexpected routine list response (secret leak or missing flag): %d %s", listRec.Code, listRec.Body.String())
	}

	req401 := httptest.NewRequest(http.MethodPost, "/hooks/ops/routines/deploy-hook", bytes.NewBufferString(`{"ref":"main"}`))
	req401.Host = "127.0.0.1:3789"
	req401.Header.Set("X-Webhook-Secret", "wrong")
	rec401 := httptest.NewRecorder()
	mux.ServeHTTP(rec401, req401)
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong secret, got %d %s", rec401.Code, rec401.Body.String())
	}

	req200 := httptest.NewRequest(http.MethodPost, "/hooks/ops/routines/deploy-hook", bytes.NewBufferString(`{"ref":"main"}`))
	req200.Host = "127.0.0.1:3789"
	req200.Header.Set("X-Webhook-Secret", "super-secret-123")
	rec200 := httptest.NewRecorder()
	mux.ServeHTTP(rec200, req200)
	if rec200.Code != http.StatusOK || !strings.Contains(rec200.Body.String(), `"trigger":"webhook"`) {
		t.Fatalf("expected 200 webhook run, got %d %s", rec200.Code, rec200.Body.String())
	}
}

func TestRoutineWebhookDetachesFromRequestContext(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	bh := &blockingTestHarness{
		kind:    "opencode",
		started: make(chan struct{}, 2),
		release: make(chan struct{}, 2),
		done:    make(chan error, 2),
	}
	reg := harness.NewRegistry()
	reg.Register(bh)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{
				ID:        "ops",
				Name:      "Ops",
				Workspace: filepath.Join(tmp, "workspaces", "ops"),
				Harness:   "opencode",
				Schedules: []config.ScheduleConfig{
					{
						ID:             "deploy-hook",
						Name:           "Deploy Hook",
						Prompt:         "handle deploy",
						WebhookTrigger: true,
						WebhookSecret:  "detach-secret",
					},
				},
			},
		},
	}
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
	rec := httptest.NewRecorder()
	httpDone := make(chan struct{})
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
		if runErr != nil {
			t.Fatalf("expected detached routine webhook to finish cleanly after caller disconnect, got %v", runErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for detached routine webhook to complete")
	}
}

func TestRoutineDTOFieldsAndAsyncConcurrent409(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	bh := &blockingTestHarness{
		kind:    "opencode",
		started: make(chan struct{}, 32),
		release: make(chan struct{}, 32),
		done:    make(chan error, 32),
	}
	reg := harness.NewRegistry()
	reg.Register(bh)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"},
		},
	}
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
	mux := srv.srv.Handler

	createBody := `{"id":"watch-hook","name":"Watch Hook","runAt":"2026-12-20 08:30","timezone":"Asia/Shanghai","watchCommand":"echo hi","watchTimeoutSec":45,"webhookTrigger":true,"webhookSecret":"sec-async","prompt":"check"}`
	createReq := httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines", bytes.NewBufferString(createBody))
	createReq.Host = "127.0.0.1:3789"
	createRec := httptest.NewRecorder()
	mux.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("POST routine failed: %d %s", createRec.Code, createRec.Body.String())
	}
	gotBody := createRec.Body.String()
	for _, want := range []string{`"runAt":"2026-12-20 08:30"`, `"timezone":"Asia/Shanghai"`, `"watchCommand":"echo hi"`, `"watchTimeoutSec":45`} {
		if !strings.Contains(gotBody, want) {
			t.Fatalf("expected %s in create DTO, got: %s", want, gotBody)
		}
	}

	if err := h.UpsertRoutineWatchState(state.RoutineWatchState{
		BotID:         "ops",
		RoutineID:     "watch-hook",
		LastHash:      "abc",
		LastExitCode:  0,
		LastCheckedAt: "2026-12-12T12:00:00.000000000Z",
	}); err != nil {
		t.Fatal(err)
	}
	listReq := httptest.NewRequest(http.MethodGet, "/api/bots/ops/routines", nil)
	listReq.Host = "127.0.0.1:3789"
	listRec := httptest.NewRecorder()
	mux.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), `"lastCheckedAt":"2026-12-12T12:00:00.000000000Z"`) {
		t.Fatalf("expected watchState.lastCheckedAt in list DTO, got %d %s", listRec.Code, listRec.Body.String())
	}

	patchReq := httptest.NewRequest(http.MethodPatch, "/api/bots/ops/routines/watch-hook", bytes.NewBufferString(`{"timezone":"UTC","watchCommand":"","watchTimeoutSec":20}`))
	patchReq.Host = "127.0.0.1:3789"
	patchRec := httptest.NewRecorder()
	mux.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK || !strings.Contains(patchRec.Body.String(), `"timezone":"UTC"`) || !strings.Contains(patchRec.Body.String(), `"watchTimeoutSec":20`) {
		t.Fatalf("PATCH routine failed: %d %s", patchRec.Code, patchRec.Body.String())
	}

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
	if run202.Load() != 1 || run409.Load() != workers-1 || runOther.Load() != 0 {
		t.Fatalf("async /run TOCTOU failure: 202=%d 409=%d other=%d", run202.Load(), run409.Load(), runOther.Load())
	}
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
	if hook202.Load() != 1 || hook409.Load() != workers-1 || hookOther.Load() != 0 {
		t.Fatalf("async webhook TOCTOU failure: 202=%d 409=%d other=%d", hook202.Load(), hook409.Load(), hookOther.Load())
	}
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
	wsA := filepath.Join(dir, "ws-a")
	wsB := filepath.Join(dir, "ws-b")
	enabledTrue := true
	enabledFalse := false
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "master-tok"},
		Bots: []config.BotConfig{
			{
				ID:        "ops",
				Name:      "Ops Bot",
				Harness:   "opencode",
				Workspace: wsA,
				Schedules: []config.ScheduleConfig{
					{ID: "health-check", Name: "Health Check", EveryMinutes: 15, Prompt: "check", Enabled: &enabledTrue},
					{ID: "paused-job", Name: "Paused Job", DailyAt: "09:00", Prompt: "pause", Enabled: &enabledFalse},
				},
			},
			{
				ID:              "secret",
				Name:            "Private Bot",
				Harness:         "opencode",
				Workspace:       wsB,
				PrivateSessions: true,
				Schedules: []config.ScheduleConfig{
					{ID: "priv-job", Name: "Private Job", EveryMinutes: 60, Prompt: "secret", Enabled: &enabledTrue},
				},
			},
		},
	}
	reg := harness.NewRegistry()
	reg.Register(routineEchoHarness{})
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := hub.New(cfg, st, nil, reg)
	defer h.Close()

	_, _ = h.RecordRoutineRun(state.RoutineRun{
		BotID:       "ops",
		RoutineID:   "health-check",
		RoutineName: "Health Check",
		Trigger:     "schedule",
		Status:      "error",
		Error:       "agy acp session/new timed out after 1m0s: context deadline exceeded",
		StartedAt:   time.Now().UTC().Format(state.FixedWidthUTCFormat),
		FinishedAt:  time.Now().UTC().Format(state.FixedWidthUTCFormat),
	})

	sched := scheduler.New(h)
	srv := NewHTTPServer(h, cfg.HTTP)
	srv.SetScheduler(sched)
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler

	doGet := func(path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:3789"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	recAll := doGet("/api/routines", "master-tok")
	if recAll.Code != http.StatusOK {
		t.Fatalf("GET /api/routines = %d %s", recAll.Code, recAll.Body.String())
	}
	var allResp struct {
		Routines []routineDTO `json:"routines"`
	}
	if err := json.Unmarshal(recAll.Body.Bytes(), &allResp); err != nil {
		t.Fatal(err)
	}
	if len(allResp.Routines) != 3 {
		t.Fatalf("expected 3 routines for master token, got %d (%+v)", len(allResp.Routines), allResp.Routines)
	}
	if allResp.Routines[0].BotID != "ops" || allResp.Routines[0].BotName != "Ops Bot" {
		t.Fatalf("expected botId/botName populated, got %+v", allResp.Routines[0])
	}

	recErr := doGet("/api/routines?status=error", "master-tok")
	if recErr.Code != http.StatusOK {
		t.Fatalf("GET /api/routines?status=error = %d %s", recErr.Code, recErr.Body.String())
	}
	var errResp struct {
		Routines []routineDTO `json:"routines"`
	}
	if err := json.Unmarshal(recErr.Body.Bytes(), &errResp); err != nil {
		t.Fatal(err)
	}
	if len(errResp.Routines) != 1 || errResp.Routines[0].ID != "health-check" {
		t.Fatalf("expected 1 failing routine, got %+v", errResp.Routines)
	}

	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "bot"})
	defer h.RevokeScopedToken(scopedTok)
	recScoped := doGet("/api/routines", scopedTok)
	if recScoped.Code != http.StatusOK {
		t.Fatalf("GET /api/routines (scoped) = %d %s", recScoped.Code, recScoped.Body.String())
	}
	var scopedResp struct {
		Routines []routineDTO `json:"routines"`
	}
	if err := json.Unmarshal(recScoped.Body.Bytes(), &scopedResp); err != nil {
		t.Fatal(err)
	}
	for _, rt := range scopedResp.Routines {
		if rt.BotID == "secret" {
			t.Fatalf("scoped token for ops leaked private bot routine: %+v", rt)
		}
	}
	if len(scopedResp.Routines) != 2 {
		t.Fatalf("expected 2 routines for scoped ops token, got %d", len(scopedResp.Routines))
	}

	recPriv := doGet("/api/routines?botId=secret", scopedTok)
	if recPriv.Code != http.StatusForbidden {
		t.Fatalf("GET /api/routines?botId=secret (scoped ops) = %d, want 403", recPriv.Code)
	}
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
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(routineEchoHarness{})
	reg.Register(routineAltEchoHarness{})

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode", Model: "anthropic/claude-sonnet-4"},
		},
	}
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
	mux := srv.srv.Handler

	badReq := httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines", bytes.NewBufferString(`{"name":"Bad","everyMinutes":10,"harness":"unknown","prompt":"hi"}`))
	badReq.Host = "127.0.0.1:3789"
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code < 400 || badRec.Code >= 500 {
		t.Fatalf("expected 4xx for unknown routine harness, got %d %s", badRec.Code, badRec.Body.String())
	}

	createReq := httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines", bytes.NewBufferString(`{"id":"alt-check","name":"Alt Check","everyMinutes":15,"harness":"codex","model":"o3","prompt":"check"}`))
	createReq.Host = "127.0.0.1:3789"
	createRec := httptest.NewRecorder()
	mux.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("POST routines failed: %d %s", createRec.Code, createRec.Body.String())
	}
	if !strings.Contains(createRec.Body.String(), `"harness":"codex"`) || !strings.Contains(createRec.Body.String(), `"model":"o3"`) {
		t.Fatalf("expected harness/model in create DTO, got %s", createRec.Body.String())
	}

	runReq := httptest.NewRequest(http.MethodPost, "/api/bots/ops/routines/alt-check/run", nil)
	runReq.Host = "127.0.0.1:3789"
	runRec := httptest.NewRecorder()
	mux.ServeHTTP(runRec, runReq)
	if runRec.Code != http.StatusOK || !strings.Contains(runRec.Body.String(), `"harness":"codex"`) || !strings.Contains(runRec.Body.String(), `"model":"o3"`) {
		t.Fatalf("POST run missing harness/model: %d %s", runRec.Code, runRec.Body.String())
	}

	patchReq := httptest.NewRequest(http.MethodPatch, "/api/bots/ops/routines/alt-check", bytes.NewBufferString(`{"harness":"","model":""}`))
	patchReq.Host = "127.0.0.1:3789"
	patchRec := httptest.NewRecorder()
	mux.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH routine clear harness/model failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	var cleared routineDTO
	if err := json.Unmarshal(patchRec.Body.Bytes(), &cleared); err != nil {
		t.Fatal(err)
	}
	if cleared.Harness != "" || cleared.Model != "" {
		t.Fatalf("expected top-level harness/model cleared in PATCH response, got %+v", cleared)
	}
	if cleared.LastRun == nil || cleared.LastRun.Harness != "codex" || cleared.LastRun.Model != "o3" {
		t.Fatalf("expected historical lastRun to preserve harness/model, got %+v", cleared.LastRun)
	}
}

func TestCrossBotRoutineMutationAuthMatrix(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	wsAlpha := filepath.Join(dir, "ws-alpha")
	wsBeta := filepath.Join(dir, "ws-beta")
	wsSecret := filepath.Join(dir, "ws-secret")
	enabledTrue := true
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		SharedDir:   filepath.Join(dir, "shared"),
		StateFile:   filepath.Join(dir, "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-tok"},
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Harness: "opencode", Workspace: wsAlpha},
			{
				ID:        "beta",
				Name:      "Beta",
				Harness:   "opencode",
				Workspace: wsBeta,
				Schedules: []config.ScheduleConfig{
					{ID: "beta-watch", Name: "Beta Watch", EveryMinutes: 30, Prompt: "check beta", Enabled: &enabledTrue},
				},
			},
			{
				ID:              "secret",
				Name:            "Secret",
				Harness:         "opencode",
				Workspace:       wsSecret,
				PrivateSessions: true,
				Schedules: []config.ScheduleConfig{
					{ID: "secret-watch", Name: "Secret Watch", EveryMinutes: 30, Prompt: "check secret", Enabled: &enabledTrue},
				},
			},
		},
	}
	reg := harness.NewRegistry()
	reg.Register(routineEchoHarness{})
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := hub.New(cfg, st, nil, reg)
	defer h.Close()

	sched := scheduler.New(h)
	srv := NewHTTPServer(h, cfg.HTTP)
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

	coordTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha"})
	defer h.RevokeScopedToken(coordTok)
	taskTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_sub_1"})
	defer h.RevokeScopedToken(taskTok)
	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_cu_1", Role: "computer_use", DeviceID: "local"})
	defer h.RevokeScopedToken(cuTok)

	if rec := doReq(http.MethodPost, "/api/bots/beta/routines", coordTok, `{"id":"beta-created","name":"Beta Created","everyMinutes":15,"prompt":"run beta"}`); rec.Code != http.StatusCreated {
		t.Fatalf("coordinator POST /api/bots/beta/routines = %d %s, want 201", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPatch, "/api/bots/beta/routines/beta-created", coordTok, `{"name":"Beta Renamed"}`); rec.Code != http.StatusOK {
		t.Fatalf("coordinator PATCH /api/bots/beta/routines/beta-created = %d %s, want 200", rec.Code, rec.Body.String())
	} else {
		var dto routineDTO
		if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil || dto.Name != "Beta Renamed" {
			t.Fatalf("expected renamed routine Beta Renamed, got err=%v body=%s", err, rec.Body.String())
		}
	}
	if rec := doReq(http.MethodPost, "/api/bots/beta/routines/beta-created/run?async=1", coordTok, `{}`); rec.Code != http.StatusAccepted {
		t.Fatalf("coordinator POST /api/bots/beta/routines/beta-created/run?async=1 = %d %s, want 202", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodDelete, "/api/bots/beta/routines/beta-created", coordTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("coordinator DELETE /api/bots/beta/routines/beta-created = %d %s, want 200", rec.Code, rec.Body.String())
	}

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/bots/secret/routines", `{"name":"Blocked","everyMinutes":15,"prompt":"no"}`},
		{http.MethodPatch, "/api/bots/secret/routines/secret-watch", `{"name":"Renamed"}`},
		{http.MethodPost, "/api/bots/secret/routines/secret-watch/run?async=1", `{}`},
		{http.MethodDelete, "/api/bots/secret/routines/secret-watch", ""},
	} {
		if rec := doReq(tc.method, tc.path, coordTok, tc.body); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "private") {
			t.Fatalf("coordinator %s %s on private bot = %d %s, want 403 private", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/bots/beta/routines", `{"name":"Sub Blocked","everyMinutes":15,"prompt":"no"}`},
		{http.MethodPatch, "/api/bots/beta/routines/beta-watch", `{"name":"Sub Renamed"}`},
		{http.MethodPost, "/api/bots/beta/routines/beta-watch/run?async=1", `{}`},
		{http.MethodDelete, "/api/bots/beta/routines/beta-watch", ""},
	} {
		if rec := doReq(tc.method, tc.path, taskTok, tc.body); rec.Code != http.StatusForbidden {
			t.Fatalf("sub-task %s %s on teammate bot = %d %s, want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	if rec := doReq(http.MethodPost, "/api/bots/alpha/routines", taskTok, `{"id":"alpha-sub","name":"Alpha Self","everyMinutes":20,"prompt":"self"}`); rec.Code != http.StatusCreated {
		t.Fatalf("sub-task POST own /api/bots/alpha/routines = %d %s, want 201", rec.Code, rec.Body.String())
	}

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/bots/alpha/routines", `{"name":"CU","everyMinutes":10,"prompt":"no"}`},
		{http.MethodPost, "/api/bots/beta/routines", `{"name":"CU","everyMinutes":10,"prompt":"no"}`},
		{http.MethodPatch, "/api/bots/beta/routines/beta-watch", `{"name":"CU"}`},
		{http.MethodDelete, "/api/bots/beta/routines/beta-watch", ""},
	} {
		if rec := doReq(tc.method, tc.path, cuTok, tc.body); rec.Code != http.StatusForbidden {
			t.Fatalf("computer_use %s %s = %d %s, want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

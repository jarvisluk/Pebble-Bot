package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type taskHTTPHarness struct {
	mu               sync.Mutex
	started, release chan struct{}
	fn               func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (h *taskHTTPHarness) Kind() string                             { return "opencode" }
func (h *taskHTTPHarness) Label() string                            { return "OpenCode" }
func (h *taskHTTPHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (h *taskHTTPHarness) Close()                                   {}
func (h *taskHTTPHarness) PermissionCapabilities() harness.PermissionCapabilities {
	return harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk}, InteractiveApproval: true, SupportsAllowAlways: true}
}
func (h *taskHTTPHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if h.fn != nil {
		return h.fn(ctx, opts)
	}
	tbIf(opts.OnText != nil, func() { opts.OnText("part1:") })
	tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read_file") })
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "http_rt_1", Text: "done:" + opts.Prompt}, nil
}
func TestHTTPTaskLifecycleAndCoordinatorApproval(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	th := &taskHTTPHarness{
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Prompt == "wait-approval" && opts.OnPermission != nil {
				resp, err := opts.OnPermission(ctx, harness.PermissionRequest{ID: "p1", ToolName: "bash", Kind: "shell", Summary: "ls"})
				if err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_apr", Text: "perm:" + resp.Decision}, nil
			}
			if opts.Prompt == "block-cancel" {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			tbIf(opts.OnText != nil, func() { opts.OnText("hello-chunk") })
			tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("grep") })
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_http_1", Text: "ok:" + opts.Prompt}, nil
		},
	}
	reg.Register(th)
	allowCoord := false
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode", PermissionMode: config.PermissionModeAsk, CoordinatorCanApprove: &allowCoord}, {ID: "helper", Name: "Helper", Workspace: filepath.Join(tmp, "helper"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler
	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	spawnRec := doJSON(http.MethodPost, "/api/bots/ops/tasks", `{"title":"Inspect","prompt":"check logs","delivery":"silent"}`)
	tbLazyF(t, spawnRec.Code != http.StatusCreated, "POST /api/bots/ops/tasks failed: %d %s", func() []any { return []any{spawnRec.Code, spawnRec.Body.String()} })
	var spawned state.BotTask
	_ = json.Unmarshal(spawnRec.Body.Bytes(), &spawned)
	tbFailIf(t, spawned.ID == "" || spawned.BotID != "ops", "unexpected spawned task: %+v", spawned)
	deadline := time.Now().Add(2 * time.Second)
	var got state.BotTask
	for time.Now().Before(deadline) {
		getRec := doJSON(http.MethodGet, "/api/tasks/"+spawned.ID, "")
		tbFailIf(t, getRec.Code != http.StatusOK, "GET /api/tasks/{id} failed: %d", getRec.Code)
		if _ = json.Unmarshal(getRec.Body.Bytes(), &got); got.Status == state.TaskStatusCompleted {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailIf(t, got.Status != state.TaskStatusCompleted || got.Output != "ok:check logs", "expected completed task, got %+v", got)
	if evRec := doJSON(http.MethodGet, "/api/tasks/"+spawned.ID+"/events", ""); evRec.Code != http.StatusOK || !strings.Contains(evRec.Body.String(), "hello-chunk") || !strings.Contains(evRec.Body.String(), "grep") {
		t.Fatalf("GET events failed: %d %s", evRec.Code, evRec.Body.String())
	}
	if listRec := doJSON(http.MethodGet, "/api/bots/ops/tasks?kind=worker", ""); listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), spawned.ID) {
		t.Fatalf("GET bot tasks failed: %d %s", listRec.Code, listRec.Body.String())
	}
	if sendRec := doJSON(http.MethodPost, "/api/tasks/"+spawned.ID+"/send", `{"message":"follow-up"}`); sendRec.Code != http.StatusOK {
		t.Fatalf("POST /api/tasks/{id}/send failed: %d %s", sendRec.Code, sendRec.Body.String())
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _ = json.Unmarshal(doJSON(http.MethodGet, "/api/tasks/"+spawned.ID, "").Body.Bytes(), &got); got.Status == state.TaskStatusCompleted && got.Output == "ok:follow-up" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailIf(t, got.Output != "ok:follow-up", "expected follow-up completion, got %+v", got)
	cRec := doJSON(http.MethodPost, "/api/bots/ops/tasks", `{"prompt":"block-cancel","delivery":"silent"}`)
	var cTask state.BotTask
	_ = json.Unmarshal(cRec.Body.Bytes(), &cTask)
	if cancelRec := doJSON(http.MethodPost, "/api/tasks/"+cTask.ID+"/cancel", ""); cancelRec.Code != http.StatusOK || !strings.Contains(cancelRec.Body.String(), `"status":"cancelled"`) {
		t.Fatalf("POST cancel failed: %d %s", cancelRec.Code, cancelRec.Body.String())
	}
	aprSpawn := doJSON(http.MethodPost, "/api/bots/ops/tasks", `{"prompt":"wait-approval","delivery":"silent"}`)
	var aprTask state.BotTask
	_ = json.Unmarshal(aprSpawn.Body.Bytes(), &aprTask)
	var aprID string
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListApprovals("ops"); len(items) == 1 {
			aprID = items[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailNowIf(t, aprID == "", "expected pending approval for wait-approval task")
	if forbRec := doJSON(http.MethodPost, "/api/approvals/"+aprID+"/reply", `{"decision":"allow_once","callerBotId":"ops"}`); forbRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when coordinatorCanApprove=false, got %d %s", forbRec.Code, forbRec.Body.String())
	}
	trueVal := true
	tbMust(t, tbDrop1(h.UpdateBot("ops", hub.BotUpdate{CoordinatorCanApprove: &trueVal})))
	if okRec := doJSON(http.MethodPost, "/api/approvals/"+aprID+"/reply", `{"decision":"allow_once","callerBotId":"ops"}`); okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 after enabling coordinatorCanApprove, got %d %s", okRec.Code, okRec.Body.String())
	}
	if asyncRec := doJSON(http.MethodPost, "/api/bots/helper/message", `{"fromBotId":"ops","message":"ping","async":true}`); asyncRec.Code != http.StatusAccepted || !strings.Contains(asyncRec.Body.String(), `"async":true`) || !strings.Contains(asyncRec.Body.String(), `"replyDelivery":"wake"`) {
		t.Fatalf("expected 202 async message response with default replyDelivery=wake, got %d %s", asyncRec.Code, asyncRec.Body.String())
	}
	if recOnly := doJSON(http.MethodPost, "/api/bots/helper/message", `{"fromBotId":"ops","message":"ping-record","async":true,"replyDelivery":"record"}`); recOnly.Code != http.StatusAccepted || !strings.Contains(recOnly.Body.String(), `"replyDelivery":"record"`) {
		t.Fatalf("expected 202 async message response with replyDelivery=record, got %d %s", recOnly.Code, recOnly.Body.String())
	}
	if badRD := doJSON(http.MethodPost, "/api/bots/helper/message", `{"fromBotId":"ops","message":"ping-bad","async":true,"replyDelivery":"bogus"}`); badRD.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid replyDelivery, got %d %s", badRD.Code, badRD.Body.String())
	}
	if badSteerRD := doJSON(http.MethodPost, "/api/bots/helper/message", `{"fromBotId":"ops","message":"steer-bad","mode":"steer","replyDelivery":"bogus"}`); badSteerRD.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid steer replyDelivery, got %d %s", badSteerRD.Code, badSteerRD.Body.String())
	}
	if okSteer := doJSON(http.MethodPost, "/api/bots/helper/message", `{"fromBotId":"ops","message":"steer-ok","mode":"steer","replyDelivery":"record"}`); okSteer.Code != http.StatusAccepted || !strings.Contains(okSteer.Body.String(), `"accepted":true`) {
		t.Fatalf("expected 202 for steer with replyDelivery=record, got %d %s", okSteer.Code, okSteer.Body.String())
	}
}
func TestSSEMonotonicSeqAndSinceReplay(t *testing.T) {
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(&taskHTTPHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	ctx1, cancel1 := context.WithCancel(context.Background())
	req1, _ := http.NewRequestWithContext(ctx1, http.MethodGet, ts.URL+"/api/events", nil)
	resp1 := tbVal(http.DefaultClient.Do(req1))(t)
	defer resp1.Body.Close()
	b, _ := json.Marshal(hub.TaskSpawnRequest{Prompt: "sse-1", Delivery: state.TaskDeliverySilent})
	postResp := tbVal(http.Post(ts.URL+"/api/bots/ops/tasks", "application/json", bytes.NewReader(b)))(t)
	var t1 state.BotTask
	_ = json.NewDecoder(postResp.Body).Decode(&t1)
	_ = postResp.Body.Close()
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), t1.ID)))
	sc1 := bufio.NewScanner(resp1.Body)
	var firstSeq, curID, curEvent string
	for sc1.Scan() {
		if line := sc1.Text(); strings.HasPrefix(line, "id: ") {
			curID = strings.TrimPrefix(line, "id: ")
		} else if strings.HasPrefix(line, "event: ") {
			curEvent = strings.TrimPrefix(line, "event: ")
		} else if line == "" && curEvent != "" && curEvent != "ready" && curID != "" {
			firstSeq = curID
			break
		}
	}
	cancel1()
	tbFailNowIf(t, firstSeq == "", "expected SSE event with non-empty id: <seq>")
	b2, _ := json.Marshal(hub.TaskSpawnRequest{Prompt: "sse-2", Delivery: state.TaskDeliverySilent})
	postResp2 := tbVal(http.Post(ts.URL+"/api/bots/ops/tasks", "application/json", bytes.NewReader(b2)))(t)
	var t2 state.BotTask
	_ = json.NewDecoder(postResp2.Body).Decode(&t2)
	_ = postResp2.Body.Close()
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), t2.ID)))
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	req2, _ := http.NewRequestWithContext(ctx2, http.MethodGet, ts.URL+"/api/events?since="+firstSeq, nil)
	resp2 := tbVal(http.DefaultClient.Do(req2))(t)
	defer resp2.Body.Close()
	sc2 := bufio.NewScanner(resp2.Body)
	var replayed []string
	var sawT2Completed bool
	for sc2.Scan() {
		if line := sc2.Text(); strings.HasPrefix(line, "data: ") {
			data := strings.TrimPrefix(line, "data: ")
			if replayed = append(replayed, data); strings.Contains(data, t2.ID) && strings.Contains(data, `"task_completed"`) {
				sawT2Completed = true
				break
			}
		}
	}
	tbLazyF(t, !sawT2Completed, "expected ?since=%s replay to include task_completed for %s, got %v", func() []any { return []any{firstSeq, t2.ID, replayed} })
}
func TestHTTPTaskDiffAndRollback(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	tbMust(t, os.MkdirAll(repo, 0o755))
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	git("init")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.com")
	tbMust(t, os.WriteFile(filepath.Join(repo, "app.txt"), []byte("v1\n"), 0o644))
	git("add", "app.txt")
	git("commit", "--no-verify", "-m", "chore: initial commit")
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(&taskHTTPHarness{
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "app.txt"), []byte("v2\n"), 0o644); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-wt", Text: "edited"}, nil
		},
	})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: repo, Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler
	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	spawnRec := doJSON(http.MethodPost, "/api/bots/ops/tasks", `{"prompt":"edit","isolation":"worktree","delivery":"silent"}`)
	tbLazyF(t, spawnRec.Code != http.StatusCreated, "spawn failed: %d %s", func() []any { return []any{spawnRec.Code, spawnRec.Body.String()} })
	var tk state.BotTask
	_ = json.Unmarshal(spawnRec.Body.Bytes(), &tk)
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))
	if diffRec := doJSON(http.MethodGet, "/api/tasks/"+tk.ID+"/diff", ""); diffRec.Code != http.StatusOK || !strings.Contains(diffRec.Body.String(), "app.txt") || !strings.Contains(diffRec.Body.String(), "+v2") {
		t.Fatalf("GET diff failed: %d %s", diffRec.Code, diffRec.Body.String())
	}
	if rbRec := doJSON(http.MethodPost, "/api/tasks/"+tk.ID+"/rollback", `{"removeWorktree":true}`); rbRec.Code != http.StatusOK || !strings.Contains(rbRec.Body.String(), `"removedWorktree":true`) {
		t.Fatalf("POST rollback failed: %d %s", rbRec.Code, rbRec.Body.String())
	}
}
func TestHTTPTaskUpdateAndSendWithMedia(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	var seenHarness, seenModel, seenPerm string
	var seenAtts []harness.Attachment
	var turnCount int
	reg := harness.NewRegistry()
	reg.Register(&taskHTTPHarness{
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			turnCount++
			seenHarness, seenModel, seenPerm, seenAtts = opts.Bot.Harness, opts.Bot.Model, opts.Bot.PermissionMode, append([]harness.Attachment(nil), opts.Attachments...)
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_task_1", Text: "ack"}, nil
		},
	})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: ws, Harness: "opencode", Model: "model-a"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler
	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	spawnRec := doJSON(http.MethodPost, "/api/bots/ops/tasks", `{"prompt":"initial","delivery":"silent"}`)
	tbLazyF(t, spawnRec.Code != http.StatusCreated, "spawn failed: %d %s", func() []any { return []any{spawnRec.Code, spawnRec.Body.String()} })
	var tk state.BotTask
	tbMust(t, json.Unmarshal(spawnRec.Body.Bytes(), &tk))
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))
	patchRec := doJSON(http.MethodPatch, "/api/tasks/"+tk.ID, `{"model":"model-b","permissionMode":"plan"}`)
	tbLazyF(t, patchRec.Code != http.StatusOK, "PATCH task failed: %d %s", func() []any { return []any{patchRec.Code, patchRec.Body.String()} })
	var updated state.BotTask
	tbMust(t, json.Unmarshal(patchRec.Body.Bytes(), &updated))
	tbFailIf(t, updated.Model != "model-b" || updated.PermissionMode != "plan", "expected model-b / plan, got %+v", updated)
	var uploadBody bytes.Buffer
	boundary := "pebbletestboundary"
	uploadBody.WriteString("--" + boundary + "\r\n")
	uploadBody.WriteString(`Content-Disposition: form-data; name="file"; filename="spec.txt"` + "\r\n")
	uploadBody.WriteString("Content-Type: text/plain\r\n\r\n")
	uploadBody.WriteString("attachment payload\n")
	uploadBody.WriteString("\r\n--" + boundary + "--\r\n")
	upReq := httptest.NewRequest(http.MethodPost, "/api/bots/ops/attachments", &uploadBody)
	upReq.Host = "127.0.0.1:3789"
	upReq.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	upRec := httptest.NewRecorder()
	mux.ServeHTTP(upRec, upReq)
	tbLazyF(t, upRec.Code != http.StatusOK && upRec.Code != http.StatusCreated, "upload attachment failed: %d %s", func() []any { return []any{upRec.Code, upRec.Body.String()} })
	var uploaded struct {
		Media struct {
			ID string `json:"id"`
		} `json:"media"`
	}
	if err := json.Unmarshal(upRec.Body.Bytes(), &uploaded); err != nil || uploaded.Media.ID == "" {
		t.Fatalf("bad upload response: %s", upRec.Body.String())
	}
	if sendRec := doJSON(http.MethodPost, "/api/tasks/"+tk.ID+"/send", `{"message":"","mediaIds":["`+uploaded.Media.ID+`"]}`); sendRec.Code != http.StatusOK {
		t.Fatalf("POST send with media failed: %d %s", sendRec.Code, sendRec.Body.String())
	}
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tk.ID)))
	tbFailIf(t, turnCount != 2, "expected 2 turns, got %d", turnCount)
	tbFailIf(t, seenHarness != "opencode" || seenModel != "model-b" || seenPerm != "plan", "expected patched runtime opencode/model-b/plan, got %s/%s/%s", seenHarness, seenModel, seenPerm)
	tbFailIf(t, len(seenAtts) != 1 || seenAtts[0].Name != "spec.txt", "expected spec.txt attachment passed to harness, got %+v", seenAtts)
	if evRec := doJSON(http.MethodGet, "/api/tasks/"+tk.ID+"/events", ""); evRec.Code != http.StatusOK || !strings.Contains(evRec.Body.String(), `"spec.txt"`) {
		t.Fatalf("expected media metadata in task events, got %d %s", evRec.Code, evRec.Body.String())
	}
}
func TestHTTPSpawnTaskDownwardPermissionClampAndPrivateDeviceToken(t *testing.T) {
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(&taskHTTPHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode", PermissionMode: config.PermissionModeAuto}, {ID: "secret", Name: "Secret", Workspace: filepath.Join(tmp, "secret"), Harness: "opencode", PrivateSessions: true}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-secret", DeviceTokens: []config.DeviceTokenConfig{{ID: "mcp-dev", Token: "dev-mcp-tok", Scopes: []string{"mcp"}}}})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler
	doReq := func(method, path, tok, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	planParentRec := doReq(http.MethodPost, "/api/bots/ops/tasks", "master-secret", `{"prompt":"parent plan","permissionMode":"plan","delivery":"silent"}`)
	tbLazyF(t, planParentRec.Code != http.StatusCreated, "spawn plan parent = %d %s", func() []any { return []any{planParentRec.Code, planParentRec.Body.String()} })
	var planParent state.BotTask
	_ = json.Unmarshal(planParentRec.Body.Bytes(), &planParent)
	_, _ = h.WaitTask(context.Background(), planParent.ID)
	planWorkerTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", TaskID: planParent.ID})
	defer h.RevokeScopedToken(planWorkerTok)
	childRec := doReq(http.MethodPost, "/api/bots/ops/tasks", planWorkerTok, `{"prompt":"child attempt","permissionMode":"auto","delivery":"silent"}`)
	tbLazyF(t, childRec.Code != http.StatusCreated, "plan worker spawn child = %d %s", func() []any { return []any{childRec.Code, childRec.Body.String()} })
	var child state.BotTask
	_ = json.Unmarshal(childRec.Body.Bytes(), &child)
	tbFailIf(t, child.PermissionMode != config.PermissionModePlan, "expected child permissionMode clamped to plan, got %q", child.PermissionMode)
	_, _ = h.WaitTask(context.Background(), child.ID)
	askParentRec := doReq(http.MethodPost, "/api/bots/ops/tasks", "master-secret", `{"prompt":"parent ask","permissionMode":"ask","delivery":"silent"}`)
	var askParent state.BotTask
	_ = json.Unmarshal(askParentRec.Body.Bytes(), &askParent)
	_, _ = h.WaitTask(context.Background(), askParent.ID)
	askWorkerTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", TaskID: askParent.ID})
	defer h.RevokeScopedToken(askWorkerTok)
	askChildRec := doReq(http.MethodPost, "/api/bots/ops/tasks", askWorkerTok, `{"prompt":"ask child","permissionMode":"auto","delivery":"silent"}`)
	tbLazyF(t, askChildRec.Code != http.StatusCreated, "ask worker spawn child = %d %s", func() []any { return []any{askChildRec.Code, askChildRec.Body.String()} })
	var askChild state.BotTask
	_ = json.Unmarshal(askChildRec.Body.Bytes(), &askChild)
	tbFailIf(t, askChild.PermissionMode != config.PermissionModeAsk, "expected ask child permissionMode clamped to ask, got %q", askChild.PermissionMode)
	_, _ = h.WaitTask(context.Background(), askChild.ID)
	secRec := doReq(http.MethodPost, "/api/bots/secret/tasks", "master-secret", `{"prompt":"secret task","delivery":"silent"}`)
	var secTask state.BotTask
	_ = json.Unmarshal(secRec.Body.Bytes(), &secTask)
	_, _ = h.WaitTask(context.Background(), secTask.ID)
	for _, tc := range []struct {
		method, path, body string
	}{{http.MethodGet, "/api/bots/secret/tasks", ""}, {http.MethodGet, "/api/tasks/" + secTask.ID, ""}, {http.MethodPost, "/api/bots/secret/tasks", `{"prompt":"snooping"}`}} {
		if rec := doReq(tc.method, tc.path, "dev-mcp-tok", tc.body); rec.Code != http.StatusForbidden {
			t.Fatalf("restricted device token %s %s = %d (%s), want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestHTTPSpawnTaskDeliveryGuardrailAndOverride(t *testing.T) {
	tmp := t.TempDir()
	projDir := filepath.Join(tmp, "proj")
	tbMust(t, os.MkdirAll(projDir, 0o755))
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(&taskHTTPHarness{})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode", PermissionMode: config.PermissionModeAuto}},
	}
	tbMust(t, os.MkdirAll(cfg.Bots[0].Workspace, 0o755))
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-secret"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler

	doPost := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/bots/ops/tasks", strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer master-secret")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// 1. Writable workdir task with accidental receipt delivery -> upgraded to wake with deliveryGuardrail in response JSON.
	payload1, _ := json.Marshal(map[string]any{
		"prompt":   "fix bug",
		"workdir":  projDir,
		"delivery": "receipt",
	})
	rec1 := doPost(string(payload1))
	tbLazyF(t, rec1.Code != http.StatusCreated, "spawn writable workdir receipt = %d %s", func() []any { return []any{rec1.Code, rec1.Body.String()} })
	var tk1 state.BotTask
	tbMust(t, json.Unmarshal(rec1.Body.Bytes(), &tk1))
	tbFailIf(t, tk1.Delivery != state.TaskDeliveryWake || tk1.DeliveryGuardrail == nil || tk1.DeliveryGuardrail.RequestedDelivery != state.TaskDeliveryReceipt || tk1.DeliveryGuardrail.EffectiveDelivery != state.TaskDeliveryWake, "expected HTTP response delivery upgraded to wake with guardrail, got %+v", tk1)
	_, _ = h.WaitTask(context.Background(), tk1.ID)

	// 2. Same request with allowNonWake=true -> honors silent without guardrail.
	payload2, _ := json.Marshal(map[string]any{
		"prompt":       "silent override",
		"workdir":      projDir,
		"delivery":     "silent",
		"allowNonWake": true,
	})
	rec2 := doPost(string(payload2))
	tbLazyF(t, rec2.Code != http.StatusCreated, "spawn allowNonWake = %d %s", func() []any { return []any{rec2.Code, rec2.Body.String()} })
	var tk2 state.BotTask
	tbMust(t, json.Unmarshal(rec2.Body.Bytes(), &tk2))
	tbFailIf(t, tk2.Delivery != state.TaskDeliverySilent || tk2.DeliveryGuardrail != nil, "expected allowNonWake=true to keep silent, got %+v", tk2)
	_, _ = h.WaitTask(context.Background(), tk2.ID)
}

func TestHTTPKeepWaitingTaskOptionsAndScopedAccess(t *testing.T) {
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	started := make(chan struct{})
	release := make(chan struct{})
	reg.Register(&taskHTTPHarness{
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			select {
			case <-started:
			default:
				close(started)
			}
			select {
			case <-release:
				return &harness.TurnResult{Text: "ok"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode", PermissionMode: config.PermissionModeAuto}},
	}
	tbMust(t, os.MkdirAll(cfg.Bots[0].Workspace, 0o755))
	h := hub.New(cfg, store, nil, reg)
	defer func() {
		close(release)
		h.Close()
	}()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-secret"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler

	tk, err := h.SpawnTask(context.Background(), hub.TaskSpawnRequest{BotID: "ops", Title: "Slow Build", Prompt: "build", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	<-started

	doReq := func(tok, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/tasks/"+tk.ID+"/keep-waiting", strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// 1. Sub-task scoped token MUST be rejected (403).
	subTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", TaskID: tk.ID})
	defer h.RevokeScopedToken(subTok)
	if rec := doReq(subTok, `{"extendMinutes":20}`); rec.Code != http.StatusForbidden {
		t.Fatalf("sub-task keep-waiting = %d %s, want 403", rec.Code, rec.Body.String())
	}

	// 2. Coordinator scoped token WITHOUT verification evidence MUST be rejected (400),
	// even if it tries to spoof source="user" or pass generic boilerplate.
	coordTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"})
	defer h.RevokeScopedToken(coordTok)
	for _, badBody := range []string{
		`{"extendMinutes":25}`,
		`{"extendMinutes":25,"reason":"keep waiting"}`,
		`{"source":"user"}`,
	} {
		recBad := doReq(coordTok, badBody)
		if recBad.Code != http.StatusBadRequest || !strings.Contains(recBad.Body.String(), "keep_waiting_reason_required") {
			t.Fatalf("coordinator blind keep-waiting (%s) = %d %s, want 400 keep_waiting_reason_required", badBody, recBad.Code, recBad.Body.String())
		}
	}

	// 3. Coordinator scoped token succeeds with concrete verification reason.
	rec1 := doReq(coordTok, `{"extendMinutes":25,"reason":"compiling cleanly"}`)
	tbLazyF(t, rec1.Code != http.StatusOK, "coordinator keep-waiting = %d %s", func() []any { return []any{rec1.Code, rec1.Body.String()} })

	// 4. Empty body still works for human user/master token (Web/Apple/Android UI compatibility).
	rec2 := doReq("master-secret", "")
	tbLazyF(t, rec2.Code != http.StatusOK, "empty body keep-waiting = %d %s", func() []any { return []any{rec2.Code, rec2.Body.String()} })

	evs, err := h.ListTaskEvents(tk.ID, 0, 50)
	tbMust(t, err)
	var sawCoordKeep bool
	for _, ev := range evs {
		if m, ok := ev.Payload.(map[string]any); ok && m["action"] == state.CardResolveReasonKeepWaiting && m["source"] == "coordinator" && m["reason"] == "compiling cleanly" {
			sawCoordKeep = true
			break
		}
	}
	tbFailIf(t, !sawCoordKeep, "expected keep_waiting event with coordinator source & reason, got %+v", evs)
}

func TestHandleKeepWaitingAndStallCardForwardToRemoteOriginAndSyncLocal(t *testing.T) {
	// 1. Remote origin host ("predator-a0c1") running the task and exposing real HTTP API.
	originDir := t.TempDir()
	originStore, err := state.NewStore(filepath.Join(originDir, "sessions.json"))
	tbMust(t, err)
	defer originStore.Close()
	originHostID := originStore.GetOrCreateHostID("predator")
	originMsgStore, err := state.NewMessageStore(filepath.Join(originDir, "messages"))
	tbMust(t, err)
	started := make(chan struct{})
	release := make(chan struct{})
	originReg := harness.NewRegistry()
	originReg.Register(&taskHTTPHarness{
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			select {
			case <-started:
			default:
				close(started)
			}
			select {
			case <-release:
				return &harness.TurnResult{Text: "ok"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	})
	originCfg := &config.HubConfig{
		ProjectRoot: originDir,
		SharedDir:   filepath.Join(originDir, "workspaces", "_shared"),
		StateFile:   filepath.Join(originDir, "sessions.json"),
		MessagesDir: filepath.Join(originDir, "messages"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(originDir, "ops"), Harness: "opencode"}},
	}
	tbMust(t, os.MkdirAll(originCfg.Bots[0].Workspace, 0o755))
	originHub := hub.New(originCfg, originStore, originMsgStore, originReg)
	defer func() {
		close(release)
		originHub.Close()
	}()
	originSrv := NewHTTPServer(originHub, config.HTTPConfig{Host: "127.0.0.1", APIToken: "peer-tok"})
	defer originSrv.Shutdown(t.Context())
	originTS := httptest.NewServer(originSrv.srv.Handler)
	defer originTS.Close()

	tk, err := originHub.SpawnTask(context.Background(), hub.TaskSpawnRequest{
		BotID:    "ops",
		Kind:     state.TaskKindRoutine,
		Title:    "CI Run Watch",
		Prompt:   "gh run watch",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	<-started

	// 2. Local non-owner host ("mbp") with synced task and 2 pending stall cards.
	localDir := t.TempDir()
	localStore, err := state.NewStore(filepath.Join(localDir, "sessions.json"))
	tbMust(t, err)
	defer localStore.Close()
	localMsgStore, err := state.NewMessageStore(filepath.Join(localDir, "messages"))
	tbMust(t, err)
	localReg := harness.NewRegistry()
	localReg.Register(noopHarness{kind: "opencode"})
	localCfg := &config.HubConfig{
		ProjectRoot: localDir,
		SharedDir:   filepath.Join(localDir, "workspaces", "_shared"),
		StateFile:   filepath.Join(localDir, "sessions.json"),
		MessagesDir: filepath.Join(localDir, "messages"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(localDir, "ops"), Harness: "opencode"}},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{{ID: originHostID, URL: originTS.URL, Token: "peer-tok"}},
		},
	}
	tbMust(t, os.MkdirAll(localCfg.Bots[0].Workspace, 0o755))
	localHub := hub.New(localCfg, localStore, localMsgStore, localReg)
	defer localHub.Close()
	localSrv := NewHTTPServer(localHub, config.HTTPConfig{Host: "127.0.0.1", APIToken: "local-admin"})
	defer localSrv.Shutdown(t.Context())
	localMux := localSrv.srv.Handler

	syncedTask := *tk
	syncedTask.Status = state.TaskStatusRunning
	syncedTask.OriginHost = originHostID
	syncedTask.StalledAt = time.Now().UTC().Format(state.FixedWidthUTCFormat)
	_, err = localStore.UpsertSyncedBotTask(syncedTask)
	tbMust(t, err)

	wakeFalse := false
	card1, err := localHub.CreateChatCard("ops", hub.ChatCardCreateRequest{
		Kind:          "confirm",
		Code:          hub.CardCodeTaskStalled,
		Title:         "Sub-bot has no new progress",
		TaskID:        tk.ID,
		WakeOnResolve: &wakeFalse,
		Actions: []state.ChatCardAction{
			{ID: "keep_waiting", Label: "Keep waiting", Kind: "task_keep_waiting", Payload: map[string]any{"taskId": tk.ID}},
		},
	})
	tbMust(t, err)
	card2, err := localHub.CreateChatCard("ops", hub.ChatCardCreateRequest{
		Kind:          "confirm",
		Code:          hub.CardCodeTaskStalled,
		Title:         "Sub-bot has no new progress (dup)",
		TaskID:        tk.ID,
		WakeOnResolve: &wakeFalse,
		Actions: []state.ChatCardAction{
			{ID: "keep_waiting", Label: "Keep waiting", Kind: "task_keep_waiting", Payload: map[string]any{"taskId": tk.ID}},
		},
	})
	tbMust(t, err)

	// Coordinator calls POST /api/tasks/{id}/keep-waiting on local host -> forwarded to predator-a0c1!
	coordTok := localHub.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"})
	defer localHub.RevokeScopedToken(coordTok)
	req := httptest.NewRequest(http.MethodPost, "/api/tasks/"+tk.ID+"/keep-waiting", strings.NewReader(`{"extendMinutes":15,"reason":"verified gh run watch job running"}`))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer "+coordTok)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	localMux.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "forwarded keep-waiting = %d %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	tbFailIf(t, rec.Header().Get(headerWarmRoutedHost) != originHostID, "expected routed host %s, got %q", originHostID, rec.Header().Get(headerWarmRoutedHost))

	// Both origin AND local store must immediately reflect KeepWaitingCount == 1 and cleared stalledAt!
	originAfter, err := originHub.GetTask(tk.ID)
	tbMust(t, err)
	tbFailIf(t, originAfter.StallMeta == nil || originAfter.StallMeta.KeepWaitingCount != 1, "origin KeepWaitingCount=%+v, want 1", originAfter.StallMeta)
	localAfter, ok, err := localStore.GetBotTaskFresh(tk.ID)
	tbMust(t, err)
	tbFailIf(t, !ok || localAfter.StallMeta == nil || localAfter.StallMeta.KeepWaitingCount != 1, "local KeepWaitingCount=%+v, want 1", localAfter.StallMeta)
	tbFailIf(t, localAfter.StalledAt != "", "expected local StalledAt cleared, got %q", localAfter.StalledAt)

	// Both local pending stall cards must be immediately resolved!
	for _, cid := range []string{card1.Card.ID, card2.Card.ID} {
		msg, found, gErr := localStore.GetMessageByUID(cid)
		tbMust(t, gErr)
		tbFailIf(t, !found || msg.Card == nil || msg.Card.Status != state.ChatCardStatusConfirmed, "expected card %s confirmed, got %+v", cid, msg.Card)
	}

	// Also verify clicking Keep waiting on a stall card synced from origin forwards to originHost!
	originCard, err := originHub.CreateChatCard("ops", hub.ChatCardCreateRequest{
		Kind:          "confirm",
		Code:          hub.CardCodeTaskStalled,
		Title:         "Sub-bot has no new progress",
		TaskID:        tk.ID,
		WakeOnResolve: &wakeFalse,
		Actions: []state.ChatCardAction{
			{ID: "keep_waiting", Label: "Keep waiting", Kind: "task_keep_waiting", Payload: map[string]any{"taskId": tk.ID}},
		},
	})
	tbMust(t, err)
	_, err = localStore.AppendMessage(originCard)
	tbMust(t, err)

	cardReq := httptest.NewRequest(http.MethodPost, "/api/cards/"+originCard.Card.ID+"/respond", strings.NewReader(`{"actionId":"keep_waiting"}`))
	cardReq.Host = "127.0.0.1:3789"
	cardReq.Header.Set("Authorization", "Bearer local-admin")
	cardReq.Header.Set("Content-Type", "application/json")
	cardRec := httptest.NewRecorder()
	localMux.ServeHTTP(cardRec, cardReq)
	tbLazyF(t, cardRec.Code != http.StatusOK, "forwarded card respond = %d %s", func() []any { return []any{cardRec.Code, cardRec.Body.String()} })
	tbFailIf(t, cardRec.Header().Get(headerWarmRoutedHost) != originHostID, "expected card respond routed to %s, got %q", originHostID, cardRec.Header().Get(headerWarmRoutedHost))

	originAfter2, err := originHub.GetTask(tk.ID)
	tbMust(t, err)
	tbFailIf(t, originAfter2.StallMeta == nil || originAfter2.StallMeta.KeepWaitingCount != 2, "origin KeepWaitingCount after card click = %+v, want 2", originAfter2.StallMeta)
	localCardAfter, found, err := localStore.GetMessageByUID(originCard.Card.ID)
	tbMust(t, err)
	tbFailIf(t, !found || localCardAfter.Card == nil || localCardAfter.Card.Status != state.ChatCardStatusConfirmed, "expected local copy of origin card confirmed, got %+v", localCardAfter.Card)
}

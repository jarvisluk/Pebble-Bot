package pebbleapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPolicyDynamicEnvAndLiveCoordinatorApprove(t *testing.T) {
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	t.Setenv("PEBBLE_API_TOKEN", "")
	t.Setenv("PEBBLE_TASK_ID", "")

	// 1. PolicyFromEnv and AllowsCapability.
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_tok123")
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	pEnv := PolicyFromEnv("ops")
	if !pEnv.ScopedToken || !pEnv.CoordinatorCanApprove || !pEnv.AllowsCapability(CapTaskApprove) {
		t.Fatalf("unexpected PolicyFromEnv: %+v", pEnv)
	}
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")
	t.Setenv("PEBBLE_API_TOKEN", "")

	// 2. Client.Policy() reflects runtime env updates when Options.CoordinatorCanApprove is nil.
	cEnv := NewClient(Options{HubURL: "http://127.0.0.1:1", BotID: "ops"})
	if cEnv.Policy().CoordinatorCanApprove {
		t.Fatal("expected initial CoordinatorCanApprove=false")
	}
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	if !cEnv.Policy().CoordinatorCanApprove {
		t.Fatal("expected Policy() to reflect updated PEBBLE_COORDINATOR_CAN_APPROVE=1 without stale caching")
	}
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")

	// 3. Explicit Options.CoordinatorCanApprove pins value regardless of env.
	explicitTrue := true
	cPinned := NewClient(Options{HubURL: "http://127.0.0.1:1", BotID: "ops", CoordinatorCanApprove: &explicitTrue})
	if !cPinned.Policy().CoordinatorCanApprove || !cPinned.LiveCoordinatorCanApprove(context.Background()) {
		t.Fatal("expected explicit CoordinatorCanApprove=true to stay pinned")
	}

	// 4. LiveCoordinatorCanApprove & CheckLive query Hub GET /api/bots/{id}.
	var hubAllow atomic.Bool
	var omitField atomic.Bool
	var botHits atomic.Int32
	var replyHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/coord":
			botHits.Add(1)
			if omitField.Load() {
				_, _ = w.Write([]byte(`{"id":"coord"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":                    "coord",
				"coordinatorCanApprove": hubAllow.Load(),
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/approvals/apr_1/reply":
			replyHits.Add(1)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cLive := NewClient(Options{HubURL: srv.URL, BotID: "coord", Token: "pbl_s_coord"})
	if cLive.LiveCoordinatorCanApprove(context.Background()) {
		t.Fatal("expected live approve=false initially")
	}
	if _, err := cLive.ApproveTask(context.Background(), TaskApproveRequest{ApprovalID: "apr_1", Decision: "allow_once"}); err == nil {
		t.Fatal("expected ApproveTask rejected when Hub returns coordinatorCanApprove=false")
	}
	if replyHits.Load() != 0 {
		t.Fatal("rejected ApproveTask must not hit /api/approvals/apr_1/reply")
	}

	// Flip live Hub toggle to true -> ApproveTask succeeds on same Client without changing env.
	hubAllow.Store(true)
	if !cLive.LiveCoordinatorCanApprove(context.Background()) {
		t.Fatal("expected live approve=true after Hub toggle")
	}
	if _, err := cLive.ApproveTask(context.Background(), TaskApproveRequest{
		ApprovalID: "apr_1",
		Decision:   "allow_once",
		OptionID:   "opt1",
		Reason:     "looks safe",
	}); err != nil {
		t.Fatalf("ApproveTask after live toggle failed: %v", err)
	}
	if replyHits.Load() != 1 {
		t.Fatalf("expected 1 approval reply call, got %d", replyHits.Load())
	}

	// When Hub omits coordinatorCanApprove (inherited default), falls back to live env.
	omitField.Store(true)
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	if !cLive.LiveCoordinatorCanApprove(context.Background()) {
		t.Fatal("expected fallback to live env=1 when Hub omits coordinatorCanApprove")
	}
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")

	// computer_use role always returns false without making HTTP calls.
	hitsBefore := botHits.Load()
	cCU := NewClient(Options{HubURL: srv.URL, BotID: "coord", Role: RoleComputerUse})
	if cCU.LiveCoordinatorCanApprove(context.Background()) {
		t.Fatal("computer_use must never be allowed to approve")
	}
	if err := cCU.CheckLive(context.Background(), CapTaskApprove, "task_approve"); err == nil {
		t.Fatal("computer_use CheckLive(CapTaskApprove) must fail")
	}
	if botHits.Load() != hitsBefore {
		t.Fatal("computer_use LiveCoordinatorCanApprove must not make HTTP calls")
	}

	// Admin CLI (no SelfBotID, non-scoped token) is permitted CapTaskApprove without querying bot detail.
	cAdmin := NewClient(Options{HubURL: srv.URL, Token: "master-tok"})
	if err := cAdmin.CheckLive(context.Background(), CapTaskApprove, "task_approve"); err != nil {
		t.Fatalf("admin CheckLive(CapTaskApprove) failed: %v", err)
	}
}

func TestClientDoJSON401RefreshAndHelpers(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"fresh-secret"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var authSeen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authSeen = append(authSeen, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/retry":
			if r.Header.Get("Authorization") != "Bearer fresh-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"stale token"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/plain-err":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream down"))
		case "/json-err":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"forbidden action"}`))
		}
	}))
	defer srv.Close()

	// Admin client with stale token refreshes from configPath on 401.
	c := NewClient(Options{HubURL: srv.URL, ConfigPath: cfgPath, Token: "old-secret"})
	body, err := c.DoJSON(context.Background(), http.MethodGet, "/retry", nil)
	if err != nil || !strings.Contains(string(body), `"ok":true`) {
		t.Fatalf("expected 401 retry with fresh config token to succeed, body=%s err=%v", body, err)
	}
	if len(authSeen) != 2 || authSeen[0] != "Bearer old-secret" || authSeen[1] != "Bearer fresh-secret" {
		t.Fatalf("unexpected auth sequence: %v", authSeen)
	}

	// Plain-text and JSON HTTPStatusError formatting.
	_, err = c.DoJSON(context.Background(), http.MethodGet, "/plain-err", nil)
	var httpErr *HTTPStatusError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusBadGateway || !strings.Contains(httpErr.Error(), "upstream down") {
		t.Fatalf("unexpected plain-err: %v", err)
	}
	_, err = c.DoJSON(context.Background(), http.MethodGet, "/json-err", nil)
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusForbidden || httpErr.Error() != "forbidden action" {
		t.Fatalf("unexpected json-err: %v", err)
	}
	if got := (&HTTPStatusError{StatusCode: 500}).Error(); got != "HTTP 500" {
		t.Fatalf("empty message HTTPStatusError = %q", got)
	}

	// PrettyJSON and AppendValidateDryRunQuery.
	if got := PrettyJSON([]byte(`{"a":1}`)); !strings.Contains(got, "\n  \"a\": 1\n") {
		t.Fatalf("unexpected PrettyJSON valid output: %q", got)
	}
	if got := PrettyJSON([]byte("not-json")); got != "not-json" {
		t.Fatalf("unexpected PrettyJSON invalid output: %q", got)
	}
	if got := AppendValidateDryRunQuery("/api/settings", true, true); got != "/api/settings?dryRun=1&validate=1" {
		t.Fatalf("unexpected AppendValidateDryRunQuery: %q", got)
	}
	if got := AppendValidateDryRunQuery("/api/settings", false, false); got != "/api/settings" {
		t.Fatalf("unexpected AppendValidateDryRunQuery empty: %q", got)
	}
}

func TestClientBotsMemoryOpsSessionsTasksMethods(t *testing.T) {
	t.Setenv("PEBBLE_MCP_ROLE", "")
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")

	var lastMethod, lastPath string
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		lastPath = r.URL.RequestURI()
		lastBody = nil
		if r.Body != nil {
			var m map[string]any
			if json.NewDecoder(r.Body).Decode(&m) == nil {
				lastBody = m
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/ops":
			_, _ = w.Write([]byte(`{"id":"ops","harness":"claude"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/settings":
			_, _ = w.Write([]byte(`{"defaultHarness":"codex"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/models":
			_, _ = w.Write([]byte(`{"models":["m1","m2"]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/tasks/tsk_1/events":
			_, _ = w.Write([]byte(`{"events":[{"seq":1,"text":"hi"}]}`))
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/nodes/"):
			action, _ := lastBody["action"].(string)
			switch action {
			case "exec":
				_, _ = w.Write([]byte(`{"ok":true,"nodeId":"mac","exitCode":0,"output":"hello"}`))
			case "file_read":
				_, _ = w.Write([]byte(`{"ok":true,"nodeId":"mac","output":"file-data"}`))
			case "file_write":
				_, _ = w.Write([]byte(`{"ok":true,"nodeId":"mac","savedPath":"/tmp/a.txt","output":"wrote"}`))
			case "file_list":
				_, _ = w.Write([]byte(`{"ok":false,"nodeId":"mac","error":"permission denied"}`))
			default:
				_, _ = w.Write([]byte(`{"ok":true,"nodeId":"mac"}`))
			}
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	hop := 2
	c := NewClient(Options{
		HubURL:   srv.URL,
		BotID:    "ops",
		Token:    "tok-admin",
		Hop:      &hop,
		TaskID:   "",
		DeviceID: "dev-1",
	})

	// --- bots.go ---
	if _, err := c.ListBots(ctx); err != nil || lastPath != "/api/bots" {
		t.Fatalf("ListBots failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.GetBot(ctx, ""); err != nil || lastPath != "/api/bots/ops" {
		t.Fatalf("GetBot failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.CreateBot(ctx, map[string]any{"id": "b2"}, true); err != nil || lastPath != "/api/bots?validate=1" {
		t.Fatalf("CreateBot failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.UpdateBot(ctx, "b2", map[string]any{"name": "B2"}, true, true); err != nil || lastPath != "/api/bots/b2?dryRun=1&validate=1" {
		t.Fatalf("UpdateBot failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.DeleteBot(ctx, "b2"); err != nil || lastMethod != http.MethodDelete || lastPath != "/api/bots/b2" {
		t.Fatalf("DeleteBot failed: method=%q path=%q err=%v", lastMethod, lastPath, err)
	}
	if _, err := c.DeleteBot(ctx, ""); err == nil {
		t.Fatal("expected DeleteBot empty id error")
	}
	if _, err := c.MessageBot(ctx, BotMessageRequest{BotID: "peer", Message: "ping", Async: true}); err != nil || lastBody["async"] != true {
		t.Fatalf("MessageBot failed: body=%#v err=%v", lastBody, err)
	}
	if _, err := c.MessageBot(ctx, BotMessageRequest{}); err == nil {
		t.Fatal("expected MessageBot validation error")
	}
	if _, err := c.SendMessage(ctx, SendMessageRequest{
		Text:   "hi",
		Images: []OutboundImage{{Path: "a.png", Alt: "img"}},
		Files:  []OutboundFile{{Path: "b.txt", Name: "b"}},
	}); err != nil || lastPath != "/api/bots/ops/outbound" {
		t.Fatalf("SendMessage failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.SendMessage(ctx, SendMessageRequest{}); err == nil {
		t.Fatal("expected SendMessage empty payload error")
	}
	if _, err := c.OpenStage(ctx, StageOpenRequest{Kind: "markdown", Path: "README.md", AutoOpen: true}); err != nil || lastPath != "/api/bots/ops/stage" {
		t.Fatalf("OpenStage failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.OpenStage(ctx, StageOpenRequest{}); err == nil {
		t.Fatal("expected OpenStage missing kind error")
	}

	// --- memory.go ---
	if _, err := c.SearchMemory(ctx, MemorySearchRequest{
		Query:           "deploy",
		Scope:           "bot",
		Kind:            "fact",
		Tags:            []string{"ops", "prod"},
		Status:          "active",
		IncludeSessions: true,
		IncludeDaily:    true,
		Compact:         true,
		Limit:           5,
	}); err != nil || !strings.Contains(lastPath, "botId=ops") || !strings.Contains(lastPath, "tags=ops%2Cprod") {
		t.Fatalf("SearchMemory failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.ReadMemory(ctx, MemoryReadRequest{Path: "notes.md", Scope: "bot", StartLine: 1, EndLine: 20}); err != nil || !strings.HasPrefix(lastPath, "/api/memory/_?") {
		t.Fatalf("ReadMemory failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.ReadMemory(ctx, MemoryReadRequest{}); err == nil {
		t.Fatal("expected ReadMemory missing id/path error")
	}
	pin := true
	if _, err := c.SaveMemory(ctx, MemorySaveRequest{
		ID: "mem_1", Text: "remember", Kind: "fact", Title: "T", Why: "W",
		Tags: []string{"t1"}, Pin: &pin, Status: "active", ValidFrom: "2026-01-01",
		ValidUntil: "2027-01-01", Supersedes: "mem_0", Daily: true, Date: "2026-01-02",
	}); err != nil || lastPath != "/api/memory" || lastBody["pin"] != true {
		t.Fatalf("SaveMemory failed: path=%q body=%#v err=%v", lastPath, lastBody, err)
	}
	if _, err := c.SaveMemory(ctx, MemorySaveRequest{}); err == nil {
		t.Fatal("expected SaveMemory missing text error")
	}
	if _, err := c.ForgetMemory(ctx, MemoryForgetRequest{ID: "mem_1", Reason: "stale", HardDelete: true, Dismiss: true}); err != nil || !strings.Contains(lastPath, "hard=1") {
		t.Fatalf("ForgetMemory failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.ForgetMemory(ctx, MemoryForgetRequest{}); err == nil {
		t.Fatal("expected ForgetMemory missing id error")
	}
	if _, err := c.MemoryStatus(ctx, "ops"); err != nil || !strings.Contains(lastPath, "/api/memory/status") {
		t.Fatalf("MemoryStatus failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.MemoryDream(ctx, MemoryDreamRequest{BotID: "ops", Force: true}); err != nil || lastPath != "/api/memory/dream" {
		t.Fatalf("MemoryDream failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.MemoryReindex(ctx); err != nil || lastPath != "/api/memory/reindex" {
		t.Fatalf("MemoryReindex failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.MemoryImportMagpie(ctx, MemoryImportMagpieRequest{Mode: "incremental", BotID: "ops", DryRun: true}); err != nil || lastPath != "/api/memory/import/magpie" {
		t.Fatalf("MemoryImportMagpie failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.MemoryLocalEmbedStatus(ctx); err != nil || lastPath != "/api/memory/local-embed" {
		t.Fatalf("MemoryLocalEmbedStatus failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.MemoryLocalEmbedInstall(ctx, MemoryLocalEmbedInstallRequest{ModelID: "bge", MirrorURL: "https://m", Activate: true}); err != nil || lastPath != "/api/memory/local-embed/install" {
		t.Fatalf("MemoryLocalEmbedInstall failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.MemoryLocalEmbedCancel(ctx); err != nil || lastPath != "/api/memory/local-embed/cancel" {
		t.Fatalf("MemoryLocalEmbedCancel failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.MemoryLocalEmbedUninstall(ctx, MemoryLocalEmbedUninstallRequest{ModelID: "bge", RemoveRuntime: true}); err != nil || lastPath != "/api/memory/local-embed/uninstall" {
		t.Fatalf("MemoryLocalEmbedUninstall failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.MemoryLocalEmbedStop(ctx); err != nil || lastPath != "/api/memory/local-embed/stop" {
		t.Fatalf("MemoryLocalEmbedStop failed: path=%q err=%v", lastPath, err)
	}

	// --- ops.go ---
	if _, err := c.GetSettings(ctx, true); err != nil || lastPath != "/api/settings?fresh=1" {
		t.Fatalf("GetSettings failed: path=%q err=%v", lastPath, err)
	}
	if modelsOut, err := c.ListModels(ctx, ""); err != nil || !strings.Contains(string(modelsOut), `"harness":"claude"`) {
		t.Fatalf("ListModels (from bot harness) failed: out=%s err=%v", modelsOut, err)
	}
	cNoBot := NewClient(Options{HubURL: srv.URL, Token: "tok-admin"})
	if modelsOut, err := cNoBot.ListModels(ctx, ""); err != nil || !strings.Contains(string(modelsOut), `"harness":"codex"`) {
		t.Fatalf("ListModels (from settings defaultHarness) failed: out=%s err=%v", modelsOut, err)
	}
	if _, err := c.UpdateSettings(ctx, map[string]any{"defaultModel": "m1"}, true, false); err != nil || lastPath != "/api/settings?validate=1" {
		t.Fatalf("UpdateSettings failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.ListRoutines(ctx, ""); err != nil || lastPath != "/api/bots/ops/routines" {
		t.Fatalf("ListRoutines failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.UpsertRoutine(ctx, "", map[string]any{"id": "r1"}); err != nil || lastPath != "/api/bots/ops/routines?upsert=1" {
		t.Fatalf("UpsertRoutine failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.DeleteRoutine(ctx, "", "r1"); err != nil || lastMethod != http.MethodDelete {
		t.Fatalf("DeleteRoutine failed: method=%q err=%v", lastMethod, err)
	}
	if _, err := c.DeleteRoutine(ctx, "ops", ""); err == nil {
		t.Fatal("expected DeleteRoutine empty routineID error")
	}
	if _, err := c.RunRoutine(ctx, "", "r1"); err != nil || lastPath != "/api/bots/ops/routines/r1/run" {
		t.Fatalf("RunRoutine failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.RunRoutine(ctx, "ops", ""); err == nil {
		t.Fatal("expected RunRoutine empty routineID error")
	}
	if _, err := c.ListNodes(ctx); err != nil || lastPath != "/api/nodes" {
		t.Fatalf("ListNodes failed: path=%q err=%v", lastPath, err)
	}
	if out, isErr := c.NodeExec(ctx, NodeExecRequest{Command: "echo hi", Cwd: "/tmp", TimeoutSec: 10}); isErr || !strings.Contains(out, "[node:mac exit=0]") {
		t.Fatalf("NodeExec failed: isErr=%v out=%q", isErr, out)
	}
	if _, isErr := c.NodeExec(ctx, NodeExecRequest{}); !isErr {
		t.Fatal("expected NodeExec missing command error")
	}
	if out, isErr := c.NodeFile(ctx, NodeFileRequest{NodeID: "mac", Op: "read", Path: "/tmp/a"}); isErr || out != "file-data" {
		t.Fatalf("NodeFile read failed: isErr=%v out=%q", isErr, out)
	}
	if out, isErr := c.NodeFile(ctx, NodeFileRequest{NodeID: "mac", Op: "write", Path: "/tmp/a", Content: "x", Append: true}); isErr || !strings.Contains(out, "saved=/tmp/a.txt") {
		t.Fatalf("NodeFile write failed: isErr=%v out=%q", isErr, out)
	}
	if out, isErr := c.NodeFile(ctx, NodeFileRequest{NodeID: "mac", Op: "list", Path: "/tmp"}); !isErr || !strings.Contains(out, "permission denied") {
		t.Fatalf("NodeFile list failure formatting: isErr=%v out=%q", isErr, out)
	}
	if _, isErr := c.NodeFile(ctx, NodeFileRequest{Op: "invalid", Path: "/tmp"}); !isErr {
		t.Fatal("expected NodeFile invalid op error")
	}
	if _, isErr := c.NodeFile(ctx, NodeFileRequest{Op: "read"}); !isErr {
		t.Fatal("expected NodeFile empty path error")
	}
	if _, err := c.DesktopTargets(ctx); err != nil || lastPath != "/api/desktop/targets?botId=ops" {
		t.Fatalf("DesktopTargets failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.DesktopTask(ctx, DesktopTaskRequest{Goal: "open app", NodeID: "local", App: "Notes", TimeoutSec: 30}); err != nil || lastPath != "/api/desktop/task" {
		t.Fatalf("DesktopTask failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.DesktopTask(ctx, DesktopTaskRequest{}); err == nil {
		t.Fatal("expected DesktopTask empty goal error")
	}
	if _, err := c.DesktopSetupRemote(ctx, "mac"); err != nil || lastPath != "/api/desktop/setup" {
		t.Fatalf("DesktopSetupRemote failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.DesktopPower(ctx, "mac", "wake"); err != nil || lastPath != "/api/desktop/power" {
		t.Fatalf("DesktopPower failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.DesktopPower(ctx, "mac", ""); err == nil {
		t.Fatal("expected DesktopPower empty action error")
	}
	if _, err := c.PatchUpdateConfig(ctx, map[string]any{"channel": "beta"}); err != nil || lastPath != "/api/update/config" {
		t.Fatalf("PatchUpdateConfig failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.GetUpdateStatus(ctx); err != nil || lastPath != "/api/update" {
		t.Fatalf("GetUpdateStatus failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.ApplyUpdate(ctx, map[string]any{"force": true}); err != nil || lastPath != "/api/update/apply" {
		t.Fatalf("ApplyUpdate failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.CancelUpdate(ctx); err != nil || lastPath != "/api/update/cancel" {
		t.Fatalf("CancelUpdate failed: path=%q err=%v", lastPath, err)
	}

	// --- sessions.go ---
	if _, err := c.ListSessions(ctx, SessionListRequest{Query: "audit", Limit: 10}); err != nil || !strings.Contains(lastPath, "/api/sessions?") {
		t.Fatalf("ListSessions failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.RecallSession(ctx, SessionRecallRequest{Tail: 5, Offset: 1, Limit: 20, Query: "q", MaxChars: 1000, MessageID: "m1"}); err != nil || !strings.HasPrefix(lastPath, "/api/sessions/previous?") {
		t.Fatalf("RecallSession failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.RotateSession(ctx, SessionRotateRequest{HandoffNote: "next", Defer: true}); err != nil || lastPath != "/api/bots/ops/rotate" {
		t.Fatalf("RotateSession failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.ListCacheWindows(ctx); err != nil || lastPath != "/api/cache-windows" {
		t.Fatalf("ListCacheWindows failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.StartCacheProbe(ctx, CacheProbeRequest{Harness: "claude", Provider: "anthropic", Model: "m1", BotID: "ops"}); err != nil || lastPath != "/api/cache-windows/probe" {
		t.Fatalf("StartCacheProbe failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.StartCacheProbe(ctx, CacheProbeRequest{}); err == nil {
		t.Fatal("expected StartCacheProbe empty harness/bot error")
	}
	if _, err := c.CancelCacheProbe(ctx, "prof1"); err != nil || lastPath != "/api/cache-windows/probe/cancel" {
		t.Fatalf("CancelCacheProbe failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.CancelCacheProbe(ctx, ""); err == nil {
		t.Fatal("expected CancelCacheProbe empty key error")
	}
	if _, err := c.DeleteCacheProfile(ctx, "prof1"); err != nil || lastPath != "/api/cache-windows/profile/delete" {
		t.Fatalf("DeleteCacheProfile failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.DeleteCacheProfile(ctx, ""); err == nil {
		t.Fatal("expected DeleteCacheProfile empty key error")
	}

	// --- tasks.go ---
	if _, err := c.ListTasks(ctx, TaskListRequest{Kind: "worker", Status: "running", Limit: 5}); err != nil || !strings.HasPrefix(lastPath, "/api/bots/ops/tasks?") {
		t.Fatalf("ListTasks failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.GetTask(ctx, "tsk_1"); err != nil || lastPath != "/api/tasks/tsk_1" {
		t.Fatalf("GetTask failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.GetTask(ctx, ""); err == nil {
		t.Fatal("expected GetTask empty taskID error")
	}
	if _, err := c.SpawnTask(ctx, TaskSpawnRequest{
		Title: "T", Prompt: "run", Kind: "worker", DeviceID: "mac", WorkspaceID: "w1",
		Isolation: "worktree", Harness: "claude", Model: "m1", PermissionMode: "auto",
		Workdir: "/tmp", Delivery: "wake", DependsOn: []string{"tsk_0"}, ParentTaskID: "tsk_p",
		TimeoutSec: 60,
	}); err != nil || lastPath != "/api/bots/ops/tasks" {
		t.Fatalf("SpawnTask failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.SpawnTask(ctx, TaskSpawnRequest{}); err == nil {
		t.Fatal("expected SpawnTask empty prompt error")
	}
	if readOut, err := c.ReadTask(ctx, TaskReadRequest{TaskID: "tsk_1", AfterSeq: 2, Limit: 50}); err != nil || !strings.Contains(string(readOut), `"events"`) {
		t.Fatalf("ReadTask failed: out=%s err=%v", readOut, err)
	}
	if _, err := c.ReadTask(ctx, TaskReadRequest{}); err == nil {
		t.Fatal("expected ReadTask empty taskID error")
	}
	if _, err := c.SendTask(ctx, "tsk_1", "continue"); err != nil || lastPath != "/api/tasks/tsk_1/send" {
		t.Fatalf("SendTask failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.SendTask(ctx, "tsk_1", ""); err == nil {
		t.Fatal("expected SendTask empty message error")
	}
	if _, err := c.CancelTask(ctx, "tsk_1"); err != nil || lastPath != "/api/tasks/tsk_1/cancel" {
		t.Fatalf("CancelTask failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.CancelTask(ctx, ""); err == nil {
		t.Fatal("expected CancelTask empty taskID error")
	}
	if _, err := c.TaskDiff(ctx, "tsk_1"); err != nil || lastPath != "/api/tasks/tsk_1/diff" {
		t.Fatalf("TaskDiff failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.TaskDiff(ctx, ""); err == nil {
		t.Fatal("expected TaskDiff empty taskID error")
	}
	if _, err := c.TaskRollback(ctx, "tsk_1", true); err != nil || lastPath != "/api/tasks/tsk_1/rollback" {
		t.Fatalf("TaskRollback failed: path=%q err=%v", lastPath, err)
	}
	if _, err := c.TaskRollback(ctx, "", false); err == nil {
		t.Fatal("expected TaskRollback empty taskID error")
	}
}

func TestClientWave2StructuredErrorsRipplesTasksAndWorktrees(t *testing.T) {
	t.Setenv("PEBBLE_MCP_ROLE", "")
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")

	var lastMethod, lastPath string
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		lastPath = r.URL.RequestURI()
		lastBody = nil
		if r.Body != nil {
			var m map[string]any
			if json.NewDecoder(r.Body).Decode(&m) == nil {
				lastBody = m
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/tasks/tsk_conflict/land":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":"land_conflict","error":"worktree changes conflict with main workspace","branch":"pebble/t1","conflicts":["a.go","b.go"]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/ripples/rip_1/members/w1/retire":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":"worktree_unlanded_changes","error":"member has unlanded changes","alias":"w1","branch":"pebble/w1","files":["x.go"]}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	c := NewClient(Options{HubURL: srv.URL, BotID: "ops", Token: "master-tok"})

	// 1. Structured 409 APIError / HTTPStatusError parsing & formatting.
	_, err := c.TaskLand(ctx, "tsk_conflict", false)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusConflict || apiErr.Code != "land_conflict" ||
		apiErr.Branch != "pebble/t1" || len(apiErr.Conflicts) != 2 || len(apiErr.RawBody) == 0 {
		t.Fatalf("unexpected land_conflict APIError: %#v err=%v", apiErr, err)
	}
	if !strings.Contains(apiErr.Error(), "land_conflict") || !strings.Contains(apiErr.Error(), "a.go") {
		t.Fatalf("expected structured details in Error(), got %q", apiErr.Error())
	}

	_, err = c.RetireRippleMember(ctx, "rip_1", "w1", false)
	apiErr = nil
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusConflict || apiErr.Code != "worktree_unlanded_changes" ||
		len(apiErr.Files) != 1 || apiErr.Files[0] != "x.go" {
		t.Fatalf("unexpected retire 409 APIError: %#v err=%v", apiErr, err)
	}

	// 2. TaskUpdate, ListTasks(RippleID), SpawnTask(IncludeDirty, SetupCmd).
	if _, err := c.ListTasks(ctx, TaskListRequest{RippleID: "rip_1"}); err != nil || lastPath != "/api/bots/ops/tasks?rippleId=rip_1" {
		t.Fatalf("ListTasks(RippleID) path=%q err=%v", lastPath, err)
	}
	falseVal := false
	if _, err := c.SpawnTask(ctx, TaskSpawnRequest{
		Prompt:       "build",
		Isolation:    "worktree",
		IncludeDirty: &falseVal,
		SetupCmd:     "npm ci",
	}); err != nil || lastBody["includeDirty"] != false || lastBody["setupCmd"] != "npm ci" {
		t.Fatalf("SpawnTask payload=%#v err=%v", lastBody, err)
	}
	hName, mName, pMode := "codex", "gpt-5", "plan"
	if _, err := c.TaskUpdate(ctx, TaskUpdateRequest{
		TaskID:         "tsk_1",
		Harness:        &hName,
		Model:          &mName,
		PermissionMode: &pMode,
	}); err != nil || lastMethod != http.MethodPatch || lastPath != "/api/tasks/tsk_1" ||
		lastBody["harness"] != "codex" || lastBody["model"] != "gpt-5" || lastBody["permissionMode"] != "plan" {
		t.Fatalf("TaskUpdate method=%s path=%s body=%#v err=%v", lastMethod, lastPath, lastBody, err)
	}

	// 3. RippleCreateRequest(Workdir, TargetBranch, SetupCmd), ListRipples(All), AddRippleMembers(SetupCmd), RippleMemberDiff.
	if _, err := c.CreateRipple(ctx, RippleCreateRequest{
		Title:        "Proj",
		Workdir:      "/repo",
		TargetBranch: "feat/x",
		SetupCmd:     "go mod download",
	}); err != nil || lastBody["workdir"] != "/repo" || lastBody["targetBranch"] != "feat/x" || lastBody["setupCmd"] != "go mod download" {
		t.Fatalf("CreateRipple body=%#v err=%v", lastBody, err)
	}
	if _, err := c.ListRipples(ctx, RippleListRequest{All: true, Status: "active", Limit: 10}); err != nil || lastPath != "/api/ripples?limit=10&status=active" {
		t.Fatalf("ListRipples(All) path=%q err=%v", lastPath, err)
	}
	if _, err := c.AddRippleMembers(ctx, RippleAddMembersRequest{
		RippleID: "rip_1",
		Alias:    "w1",
		Brief:    "work",
		SetupCmd: "make init",
	}); err != nil || lastBody["setupCmd"] != "make init" {
		t.Fatalf("AddRippleMembers body=%#v err=%v", lastBody, err)
	}
	if _, err := c.RippleMemberDiff(ctx, "rip_1", "@w1"); err != nil || lastMethod != http.MethodGet || lastPath != "/api/ripples/rip_1/members/w1/diff" {
		t.Fatalf("RippleMemberDiff method=%s path=%q err=%v", lastMethod, lastPath, err)
	}

	// 4. Worktrees methods including slash-containing orphan branch ID and computer_use policy block.
	if _, err := c.ListWorktrees(ctx, WorktreeListRequest{BotID: "ops", RepoRoot: "/repo", Status: "orphan"}); err != nil ||
		!strings.HasPrefix(lastPath, "/api/worktrees?") || !strings.Contains(lastPath, "status=orphan") {
		t.Fatalf("ListWorktrees path=%q err=%v", lastPath, err)
	}
	if _, err := c.PruneWorktrees(ctx, WorktreePruneRequest{
		BotID:          "ops",
		RepoRoot:       "/repo",
		DryRun:         true,
		IncludeDirty:   true,
		OlderThanHours: 12,
		OrphanOnly:     true,
		TaskIDs:        []string{"tsk_1"},
	}); err != nil || lastMethod != http.MethodPost || lastPath != "/api/worktrees/prune" || lastBody["olderThanHours"] != float64(12) {
		t.Fatalf("PruneWorktrees method=%s path=%q body=%#v err=%v", lastMethod, lastPath, lastBody, err)
	}
	if _, err := c.RemoveWorktree(ctx, "orphan:branch:tag:pebble/foo", true); err != nil ||
		lastMethod != http.MethodDelete || lastPath != "/api/worktrees/orphan:branch:tag:pebble/foo?force=1" {
		t.Fatalf("RemoveWorktree method=%s path=%q err=%v", lastMethod, lastPath, err)
	}

	cuClient := NewClient(Options{HubURL: srv.URL, BotID: "ops", Role: RoleComputerUse})
	if _, err := cuClient.ListWorktrees(ctx, WorktreeListRequest{}); err == nil {
		t.Fatal("expected computer_use to reject ListWorktrees")
	}
	if _, err := cuClient.PruneWorktrees(ctx, WorktreePruneRequest{}); err == nil {
		t.Fatal("expected computer_use to reject PruneWorktrees")
	}
	if _, err := cuClient.RemoveWorktree(ctx, "tsk_1", false); err == nil {
		t.Fatal("expected computer_use to reject RemoveWorktree")
	}
}

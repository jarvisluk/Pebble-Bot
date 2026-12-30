package pebbleapi

import (
	"bot-hub/internal/config"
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
	"time"
)

func TestResolveOptionsPrecedence(t *testing.T) {
	ws := t.TempDir()
	ocDoc := `{
		"mcp": {
			"servers": {
				"pebble": {
					"type": "local",
					"command": ["/usr/local/bin/pebble", "mcp", "--hub-url", "http://legacy:1111", "--bot-id", "legacy-bot", "--config", "/legacy/bots.json"],
					"environment": {"PEBBLE_API_TOKEN": "tok-legacy"}
				}
			}
		}
	}`
	tbMust(t, os.WriteFile(filepath.Join(ws, "opencode.json"), []byte(ocDoc), 0o600))
	tbMust(t, os.MkdirAll(filepath.Join(ws, config.WorkspaceContextDir), 0o700))
	ctxDoc := `{"version":1,"hubUrl":"http://ctx:2222","botId":"ctx-bot","configPath":"/ctx/bots.json","apiToken":"tok-ctx"}`
	tbMust(t, os.WriteFile(filepath.Join(ws, config.WorkspaceContextDir, config.WorkspaceContextFile), []byte(ctxDoc), 0o600))
	t.Setenv("PEBBLE_URL", "")
	t.Setenv("BOT_HUB_URL", "")
	t.Setenv("PEBBLE_BOT_ID", "")
	t.Setenv("BOT_HUB_BOT_ID", "")
	t.Setenv("PEBBLE_CONFIG", "")
	t.Setenv("BOT_HUB_CONFIG", "")
	t.Setenv("PEBBLE_API_TOKEN", "")
	t.Setenv("BOT_HUB_API_TOKEN", "")
	opts := ResolveOptions(Options{}, ws)
	tbFailIf(t, opts.HubURL != "http://ctx:2222" || opts.BotID != "ctx-bot" || opts.ConfigPath != "/ctx/bots.json" || opts.Token != "tok-ctx", "expected .pebble/context.json to win over legacy MCP config, got %+v", opts)
	t.Setenv("PEBBLE_URL", "http://env:3333/")
	t.Setenv("PEBBLE_BOT_ID", "env-bot")
	t.Setenv("PEBBLE_API_TOKEN", "tok-env")
	opts = ResolveOptions(Options{}, ws)
	tbFailIf(t, opts.HubURL != "http://env:3333" || opts.BotID != "env-bot" || opts.Token != "tok-env" || opts.ConfigPath != "/ctx/bots.json", "expected env to override .pebble/context.json selectively, got %+v", opts)
	opts = ResolveOptions(Options{HubURL: "http://flag:4444/", BotID: "flag-bot", Token: "tok-flag"}, ws)
	tbFailIf(t, opts.HubURL != "http://flag:4444" || opts.BotID != "flag-bot" || opts.Token != "tok-flag", "expected explicit flags to win over env, got %+v", opts)
	sub := filepath.Join(ws, "projects", "app")
	tbMust(t, os.MkdirAll(sub, 0o755))
	t.Setenv("PEBBLE_URL", "")
	t.Setenv("PEBBLE_BOT_ID", "")
	t.Setenv("PEBBLE_API_TOKEN", "")
	opts = ResolveOptions(Options{}, sub)
	tbFailIf(t, opts.HubURL != "http://ctx:2222" || opts.BotID != "ctx-bot" || opts.Token != "tok-ctx", "expected ancestor .pebble/context.json discovery from subdir, got %+v", opts)
	legacyOnly := t.TempDir()
	tbMust(t, os.WriteFile(filepath.Join(legacyOnly, "opencode.json"), []byte(ocDoc), 0o600))
	opts = ResolveOptions(Options{}, legacyOnly)
	tbFailIf(t, opts.HubURL != "http://legacy:1111" || opts.BotID != "legacy-bot" || opts.Token != "tok-legacy", "expected legacy fallback when .pebble/context.json missing, got %+v", opts)
}
func TestUnifiedPolicyAllowlistAndCoordinatorApprove(t *testing.T) {
	t.Parallel()
	cu, allowed := Policy{Role: RoleComputerUse, CoordinatorCanApprove: true, SelfBotID: "assistant"}, map[Capability]bool{}
	for _, cap := range ComputerUseCapabilities() {
		allowed[cap] = true
		tbMustf(t, cu.Check(cap, string(cap)), "expected computer_use to allow %s, got %v", cap)
	}
	tbLazyF(t, len(allowed) != 10 || !allowed[CapNodeExec] || !allowed[CapNodeFile] || !allowed[CapDesktopTakeover] || !allowed[CapSecretRequest] || !allowed[CapCardSend] || !allowed[CapVaultList] || !allowed[CapVaultUse] || !allowed[CapVaultPasskey] || !allowed[CapVaultOTP] || !allowed[CapVaultPropose], "unexpected ComputerUseCapabilities: %+v", func() []any { return []any{ComputerUseCapabilities()} })
	blocked := []Capability{CapBotRead, CapBotMutate, CapBotMessage, CapBotSend, CapSettingsRead, CapSettingsMutate, CapSessionRead, CapSessionMutate, CapCacheRead, CapCacheMutate, CapRoutineRead, CapRoutineMutate, CapTaskRead, CapTaskMutate, CapTaskApprove, CapMemoryRead, CapMemoryMutate, CapNodeList, CapProjectRead, CapProjectSync, CapProjectRegister, CapProjectAdmin, CapDesktopRead, CapDesktopTask, CapDesktopAdmin, CapStageOpen, CapUpdate, CapVaultAdmin}
	for _, cap := range blocked {
		tbFailIf(t, (cu.Check(cap, string(cap))) == nil, "expected computer_use to block %s", cap)
	}
	botNoApprove := Policy{SelfBotID: "assistant", CoordinatorCanApprove: false}
	tbFailIf(t, botNoApprove.Check(CapTaskApprove, "task_approve") == nil, "expected bot without PEBBLE_COORDINATOR_CAN_APPROVE=1 to be blocked from CapTaskApprove")
	botCanApprove := Policy{SelfBotID: "assistant", CoordinatorCanApprove: true}
	tbMustf(t, botCanApprove.Check(CapTaskApprove, "task_approve"), "expected bot with CoordinatorCanApprove=true to be allowed: %v")
	adminCLI := Policy{SelfBotID: "", CoordinatorCanApprove: false}
	tbMustf(t, adminCLI.Check(CapTaskApprove, "task approve"), "expected admin CLI (empty SelfBotID) to be allowed CapTaskApprove: %v")
}
func TestTypedClientRequestsAndDefenseInDepth(t *testing.T) {
	t.Parallel()
	var gotMsgBody, gotStageBody, gotTakeoverBody map[string]any
	var gotHistURL, gotFocusURL string
	var authRetries atomic.Int32
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"tok-fresh"},"bots":[{"id":"assistant"}]}`), 0o600))
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-fresh" {
			authRetries.Add(1)
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/worker/message":
			gotMsgBody = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotMsgBody)
			_, _ = w.Write([]byte(`{"async":true,"task":{"id":"tsk_async"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/assistant/stage":
			gotStageBody = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotStageBody)
			_, _ = w.Write([]byte(`{"ok":true,"kind":"file"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/assistant/cards":
			gotCardBody := map[string]any{}
			if _ = json.NewDecoder(r.Body).Decode(&gotCardBody); gotCardBody["title"] != "Pick model" {
				http.Error(w, `{"error":"bad title"}`, http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"card":{"id":"card_1","title":"Pick model","status":"pending"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/desktop/takeover/request":
			gotTakeoverBody = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotTakeoverBody)
			_, _ = w.Write([]byte(`{"ok":true,"note":"done"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/assistant/history":
			gotHistURL = r.URL.String()
			_, _ = w.Write([]byte(`{"hits":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/desktop/viewer":
			gotFocusURL = r.URL.String()
			_, _ = w.Write([]byte(`{"target":"local"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/approvals/apr_1/reply":
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	hop, canApprove := 2, false
	client := NewClient(Options{HubURL: api.URL, BotID: "assistant", ConfigPath: cfgPath, Token: "tok-stale", Hop: &hop, TaskID: "tsk_parent", DeviceID: "mac-mini", CoordinatorCanApprove: &canApprove})
	tbMustf(t, tbDrop1(client.MessageBot(context.Background(), BotMessageRequest{BotID: "worker", Message: "run tests", Async: true, NotifyUser: true, Audience: "user"})), "MessageBot failed: %v")
	tbLazyF(t, authRetries.Load() != 1, "expected 1 401 retry before caching fresh token, got %d", func() []any { return []any{authRetries.Load()} })
	tbFailIf(t, gotMsgBody["async"] != true || gotMsgBody["fromBotId"] != "assistant" || gotMsgBody["hop"] != float64(2) || gotMsgBody["notifyUser"] != true || gotMsgBody["audience"] != "user", "unexpected MessageBot payload: %#v", gotMsgBody)
	tbMustf(t, tbDrop1(client.OpenStage(context.Background(), StageOpenRequest{Kind: "file", Path: "README.md", Title: "Readme", AutoOpen: true})), "OpenStage failed: %v")
	tbFailIf(t, gotStageBody["kind"] != "file" || gotStageBody["path"] != "README.md" || gotStageBody["autoOpen"] != true, "unexpected OpenStage payload: %#v", gotStageBody)
	if cardRaw, err := client.SendCard(context.Background(), SendCardRequest{Kind: "config", Title: "Pick model"}); err != nil || !strings.Contains(string(cardRaw), `"card_1"`) {
		t.Fatalf("SendCard failed: raw=%s err=%v", string(cardRaw), err)
	}
	tbMustf(t, tbDrop1(client.DesktopTakeover(context.Background(), DesktopTakeoverRequest{Reason: "scan QR", NodeID: "local", TimeoutSec: 120})), "DesktopTakeover failed: %v")
	tbFailIf(t, gotTakeoverBody["taskId"] != "tsk_parent" || gotTakeoverBody["deviceId"] != "mac-mini" || gotTakeoverBody["botId"] != "assistant" || gotTakeoverBody["timeoutSec"] != float64(120), "unexpected DesktopTakeover payload: %#v", gotTakeoverBody)
	tbMustf(t, tbDrop1(client.SearchHistory(context.Background(), HistorySearchRequest{Query: "deploy", Limit: 5})), "SearchHistory failed: %v")
	tbFailIf(t, !strings.Contains(gotHistURL, "query=deploy") || !strings.Contains(gotHistURL, "callerBotId=assistant"), "unexpected SearchHistory URL: %q", gotHistURL)
	tbMustf(t, tbDrop1(client.DesktopFocus(context.Background())), "DesktopFocus failed: %v")
	tbFailIf(t, gotFocusURL != "/api/desktop/viewer?botId=assistant", "unexpected DesktopFocus URL: %q", gotFocusURL)
	tbFailIf(t, tbDrop1(client.ApproveTask(context.Background(), TaskApproveRequest{ApprovalID: "apr_1", Decision: "allow_once"})) == nil, "expected ApproveTask to be rejected without CoordinatorCanApprove")
	cuClient := NewClient(Options{HubURL: api.URL, BotID: "assistant", Token: "tok-fresh", Role: RoleComputerUse})
	tbFailIf(t, tbDrop1(cuClient.OpenStage(context.Background(), StageOpenRequest{Kind: "files"})) == nil, "expected computer_use to reject OpenStage")
	tbMustf(t, tbDrop1(cuClient.SendCard(context.Background(), SendCardRequest{Title: "Pick model"})), "expected computer_use to allow SendCard, got %v")
	tbFailIf(t, tbDrop1(cuClient.MessageBot(context.Background(), BotMessageRequest{BotID: "worker", Message: "hi"})) == nil, "expected computer_use to reject MessageBot")
	tbFailIf(t, tbDrop1(cuClient.DesktopFocus(context.Background())) == nil, "expected computer_use to reject DesktopFocus")
	tbMustf(t, tbDrop1(cuClient.DesktopTakeover(context.Background(), DesktopTakeoverRequest{Reason: "2fa"})), "expected computer_use to allow DesktopTakeover, got %v")
}
func TestLongRunningEndpointsBypassCRUDTimeoutCeiling(t *testing.T) {
	t.Parallel()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(120 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/nodes/_default/call":
			_, _ = w.Write([]byte(`{"callId":"1","nodeId":"n1","ok":true,"exitCode":0,"output":"slow-exec"}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer api.Close()
	client := NewClient(Options{HubURL: api.URL, BotID: "assistant"})
	tbFailIf(t, client.httpClient.Timeout <= 0, "expected bounded CRUD httpClient timeout, got %v", client.httpClient.Timeout)
	tbFailIf(t, client.longHTTPClient.Timeout != 0, "expected Timeout=0 on longHTTPClient, got %v", client.longHTTPClient.Timeout)
	lt, ok := client.longHTTPClient.Transport.(*http.Transport)
	tbLazyF(t, !ok || lt == nil, "expected *http.Transport on longHTTPClient, got %T", func() []any { return []any{client.longHTTPClient.Transport} })
	tbFailIf(t, lt.TLSHandshakeTimeout <= 0 || lt.ExpectContinueTimeout <= 0 || lt.ResponseHeaderTimeout != 0, "unexpected longHTTPClient transport timeouts: tls=%v expect=%v header=%v", lt.TLSHandshakeTimeout, lt.ExpectContinueTimeout, lt.ResponseHeaderTimeout)
	longCases := []struct{ method, path string }{{http.MethodPost, "/api/bots/worker/message"}, {http.MethodPost, "/api/bots/assistant/secrets"}, {http.MethodPost, "/api/bots/assistant/tasks"}, {http.MethodPost, "/api/bots/assistant/ripples"}, {http.MethodPost, "/api/ripples/rip_1/members"}, {http.MethodPost, "/api/tasks/tsk_1/land"}, {http.MethodPost, "/api/ripples/rip_1/members/w1/land"}, {http.MethodPost, "/api/projects"}, {http.MethodPost, "/api/desktop/task"}, {http.MethodPost, "/api/desktop/takeover/request"}, {http.MethodPost, "/api/nodes/_default/call"}, {http.MethodGet, "/api/tasks/tsk_1/wait"}, {http.MethodGet, "/api/tasks/tsk_1?wait=1"}, {http.MethodPost, "/api/bots/assistant/routines/r1/run"}, {http.MethodPatch, "/api/bots/worker"}, {http.MethodDelete, "/api/bots/worker"}, {http.MethodPost, "/api/bots/worker/routines"}, {http.MethodPost, "/api/memory"}}
	for _, tc := range longCases {
		tbFailIf(t, (client.clientForRequest(tc.method, tc.path)) != client.longHTTPClient, "expected longHTTPClient for %s %s", tc.method, tc.path)
	}
	crudCases := []struct{ method, path string }{{http.MethodGet, "/api/bots"}, {http.MethodGet, "/api/settings"}, {http.MethodGet, "/api/tasks/tsk_1"}, {http.MethodPost, "/api/bots/assistant/outbound"}, {http.MethodPatch, "/api/bots/assistant"}}
	for _, tc := range crudCases {
		tbFailIf(t, (client.clientForRequest(tc.method, tc.path)) != client.httpClient, "expected CRUD httpClient for %s %s", tc.method, tc.path)
	}
	client.httpClient.Timeout = 40 * time.Millisecond
	tbFailNowIf(t, tbDrop1(client.ListBots(context.Background())) == nil, "expected fast CRUD ListBots to time out under 40ms CRUD ceiling")
	tbMustf(t, tbDrop1(client.DesktopTask(context.Background(), DesktopTaskRequest{Goal: "long desktop task"})), "expected DesktopTask to bypass CRUD ceiling, got %v")
	tbMustf(t, tbDrop1(client.DesktopTakeover(context.Background(), DesktopTakeoverRequest{Reason: "2FA"})), "expected DesktopTakeover to bypass CRUD ceiling, got %v")
	tbMustf(t, tbDrop1(client.RequestSecret(context.Background(), SecretRequest{Label: "Portal Login", Preset: "website_login"})), "expected RequestSecret to bypass CRUD ceiling, got %v")
	tbMustf(t, tbDrop1(client.MessageBot(context.Background(), BotMessageRequest{BotID: "worker", Message: "long turn"})), "expected MessageBot to bypass CRUD ceiling, got %v")
	if out, isErr := client.NodeExec(context.Background(), NodeExecRequest{Command: "sleep 1"}); isErr || !strings.Contains(out, "slow-exec") {
		t.Fatalf("expected NodeExec to bypass CRUD ceiling, got out=%q isErr=%v", out, isErr)
	}
	tbMustf(t, tbDrop1(client.DoJSON(context.Background(), http.MethodGet, "/api/tasks/tsk_1/wait", nil)), "expected wait endpoint to bypass CRUD ceiling, got %v")
	cancelCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := client.DesktopTask(cancelCtx, DesktopTaskRequest{Goal: "cancel me"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded when caller ctx expires, got %v", err)
	}
}
func TestClientHealthQueryAndPolicy(t *testing.T) {
	t.Parallel()
	var gotPath, gotQuery, gotAuth string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"healthy":true,"issues":[]}`))
	}))
	defer api.Close()
	c := NewClient(Options{HubURL: api.URL, BotID: "ops", Token: "pbl_s_health_tok"})
	if body, err := c.Health(context.Background(), HealthOptions{}); err != nil || !strings.Contains(string(body), `"healthy":true`) {
		t.Fatalf("Health default failed: err=%v body=%s", err, string(body))
	}
	tbFailIf(t, gotPath != "/api/health" || gotQuery != "" || gotAuth != "Bearer pbl_s_health_tok", "unexpected default Health request: path=%q query=%q auth=%q", gotPath, gotQuery, gotAuth)
	skipHarnesses := false
	tbMustf(t, tbDrop1(c.Health(context.Background(), HealthOptions{StuckSec: 300, CheckHarnesses: &skipHarnesses})), "Health with opts failed: %v")
	tbFailIf(t, gotPath != "/api/health" || gotQuery != "checkHarnesses=0&stuckSec=300", "unexpected Health query: path=%q query=%q", gotPath, gotQuery)
	cu := NewClient(Options{HubURL: api.URL, BotID: "ops", Role: RoleComputerUse})
	if _, err := cu.Health(context.Background(), HealthOptions{}); err == nil || !strings.Contains(err.Error(), "computer-use") {
		t.Fatalf("expected computer_use role to reject Health, got %v", err)
	}
}

func TestRequestSecretComputerUseCoercesDeliveryToFile(t *testing.T) {
	t.Parallel()
	var gotBody map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/bots/ops/secrets" {
			gotBody = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"saved","file":"/tmp/sec"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()
	cu := NewClient(Options{HubURL: api.URL, BotID: "ops", Token: "tok-cu", Role: RoleComputerUse})
	raw, err := cu.RequestSecret(context.Background(), SecretRequest{
		Label:    "Portal Login",
		Delivery: "secretRef",
		Fields: []SecretFieldInput{
			{Name: "username", Label: "Username", Kind: "username", Value: "octocat"},
			{Name: "email", Label: "Email", Kind: "email", DefaultValue: "octo@example.com"},
		},
	})
	tbMustf(t, err, "expected computer_use RequestSecret to coerce delivery=file instead of failing: %v")
	tbFailIf(t, !strings.Contains(string(raw), `"saved"`), "unexpected response: %s", string(raw))
	tbFailIf(t, gotBody["delivery"] != "file", "expected coerced delivery=file in payload, got %#v", gotBody)
	gotFields, _ := gotBody["fields"].([]any)
	tbFailIf(t, len(gotFields) != 2, "expected 2 fields in payload, got %#v", gotBody["fields"])
	f0, _ := gotFields[0].(map[string]any)
	f1, _ := gotFields[1].(map[string]any)
	tbFailIf(t, f0["value"] != "octocat" || f1["defaultValue"] != "octo@example.com", "expected field value/defaultValue serialized, got %#v", gotFields)
}

func TestClientTokenFileCachingAnd401Rotation(t *testing.T) {
	dir := t.TempDir()
	tokPath := filepath.Join(dir, "bot.token")
	tbMust(t, os.WriteFile(tokPath, []byte("pbl_s_tok_v1\n"), 0o600))

	var activeToken atomic.Value
	activeToken.Store("pbl_s_tok_v1")
	var hits atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		want := "Bearer " + activeToken.Load().(string)
		if r.Header.Get("Authorization") != want {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer api.Close()

	t.Setenv("PEBBLE_API_TOKEN", "")
	t.Setenv("BOT_HUB_API_TOKEN", "")
	t.Setenv("PEBBLE_API_TOKEN_FILE", tokPath)

	c := NewClient(Options{HubURL: api.URL, BotID: "ops"})
	tbFailIf(t, !c.Policy().ScopedToken, "expected ScopedToken=true when PEBBLE_API_TOKEN_FILE holds pbl_s_* token")
	tbMustf(t, tbDrop1(c.DoJSON(context.Background(), http.MethodGet, "/api/bots", nil)), "initial request failed: %v")

	// Rotate token on disk with a different size & mtime; next call picks it up via mtime/size check.
	activeToken.Store("pbl_s_tok_v2_rotated")
	tbMust(t, os.WriteFile(tokPath, []byte("pbl_s_tok_v2_rotated\n"), 0o600))
	future := time.Now().Add(2 * time.Second)
	tbMust(t, os.Chtimes(tokPath, future, future))
	tbMustf(t, tbDrop1(c.DoJSON(context.Background(), http.MethodGet, "/api/bots", nil)), "post-rotation request failed: %v")

	// Simulate same-mtime/same-size rotation so mtime/size cache hits first -> 401 -> force-reload retry succeeds.
	infoBefore, err := os.Stat(tokPath)
	tbMust(t, err)
	activeToken.Store("pbl_s_tok_v3_samelen")
	tbMust(t, os.WriteFile(tokPath, []byte("pbl_s_tok_v3_samelen\n"), 0o600))
	tbMust(t, os.Chtimes(tokPath, infoBefore.ModTime(), infoBefore.ModTime()))
	hitsBefore := hits.Load()
	tbMustf(t, tbDrop1(c.DoJSON(context.Background(), http.MethodGet, "/api/bots", nil)), "401 force-reload retry failed: %v")
	tbFailIf(t, hits.Load()-hitsBefore != 2, "expected 2 HTTP attempts (401 + retry), got %d", hits.Load()-hitsBefore)

	// Workspace opencode.json PEBBLE_API_TOKEN_FILE discovery respects computer_use & task isolation.
	t.Setenv("PEBBLE_API_TOKEN_FILE", "")
	ws := t.TempDir()
	ocDoc := `{"mcp":{"servers":{"pebble":{"type":"local","command":["pebble","mcp","--hub-url","` + api.URL + `","--bot-id","ops"],"environment":{"PEBBLE_API_TOKEN_FILE":"` + tokPath + `"}}}}}`
	tbMust(t, os.WriteFile(filepath.Join(ws, "opencode.json"), []byte(ocDoc), 0o600))
	wsOpts := ResolveOptions(Options{}, ws)
	tbFailIf(t, wsOpts.TokenFile != tokPath, "expected workspace TokenFile=%q, got %q", tokPath, wsOpts.TokenFile)
	cuOpts := ResolveOptions(Options{Role: RoleComputerUse}, ws)
	tbFailIf(t, cuOpts.TokenFile != "", "computer_use must not inherit workspace TokenFile, got %q", cuOpts.TokenFile)
	taskOpts := ResolveOptions(Options{TaskID: "tsk_1"}, ws)
	tbFailIf(t, taskOpts.TokenFile != "", "task worker must not inherit workspace TokenFile, got %q", taskOpts.TokenFile)
}

func TestDesktopTakeoverRevokePolicyAndClient(t *testing.T) {
	t.Parallel()
	var gotBody map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/desktop/takeover/revoke" {
			gotBody = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"revoked":true,"items":[]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	// Denied for sub-task, computer_use, and watch_probe.
	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"sub_task", Options{HubURL: api.URL, BotID: "ops", TaskID: "tsk_1"}},
		{"computer_use", Options{HubURL: api.URL, BotID: "ops", Role: RoleComputerUse}},
		{"watch_probe", Options{HubURL: api.URL, BotID: "ops", Role: "watch_probe"}},
	} {
		cli := NewClient(tc.opts)
		if _, err := cli.DesktopTakeoverRevoke(context.Background(), DesktopTakeoverRevokeRequest{Instruction: "skip", TaskID: "tsk_1"}); err == nil {
			t.Fatalf("%s: expected DesktopTakeoverRevoke to be denied", tc.name)
		}
	}
	if err := (Policy{TaskID: "tsk_1"}).Check(CapDesktopTakeoverRevoke, "revoke_takeover"); err == nil {
		t.Fatal("expected Policy{TaskID}.Check(CapDesktopTakeoverRevoke) to fail")
	}
	if err := (Policy{Role: "watch_probe"}).Check(CapDesktopTakeoverRevoke, "revoke_takeover"); err == nil {
		t.Fatal("expected Policy{Role:watch_probe}.Check(CapDesktopTakeoverRevoke) to fail")
	}

	// Allowed for main bot coordinator.
	mainCli := NewClient(Options{HubURL: api.URL, BotID: "ops"})
	if _, err := mainCli.DesktopTakeoverRevoke(context.Background(), DesktopTakeoverRevokeRequest{Instruction: "  "}); err == nil {
		t.Fatal("expected empty instruction error")
	}
	raw, err := mainCli.DesktopTakeoverRevoke(context.Background(), DesktopTakeoverRevokeRequest{Instruction: "Use password card", TaskID: "tsk_1", TakeoverID: "tk_1"})
	tbMustf(t, err, "main DesktopTakeoverRevoke failed: %v")
	tbFailIf(t, !strings.Contains(string(raw), `"revoked":true`), "unexpected response: %s", string(raw))
	tbFailIf(t, gotBody["instruction"] != "Use password card" || gotBody["taskId"] != "tsk_1" || gotBody["takeoverId"] != "tk_1", "unexpected payload: %#v", gotBody)
}


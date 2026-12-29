package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDesktopSetupScopedTokenAndBotContextGuards(t *testing.T) {
	t.Setenv("PEBBLE_API_TOKEN", "")
	t.Setenv("BOT_HUB_API_TOKEN", "")
	t.Setenv("PEBBLE_BOT_ID", "")
	t.Setenv("BOT_HUB_BOT_ID", "")
	t.Setenv("PEBBLE_TASK_ID", "")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	t.Setenv("BOT_HUB_MCP_ROLE", "")
	t.Setenv("PEBBLE_URL", "")
	t.Setenv("BOT_HUB_URL", "")
	var localSetupCalls atomic.Int32
	origLocalSetup := runLocalDesktopSetup
	runLocalDesktopSetup = func(ctx context.Context, stdout io.Writer) error {
		localSetupCalls.Add(1)
		return writeJSONOut(stdout, []byte(`{"ok":true,"mode":"local"}`))
	}
	t.Cleanup(func() { runLocalDesktopSetup = origLocalSetup })
	var remoteTargets []string
	var remoteStatus atomic.Int32
	remoteStatus.Store(http.StatusOK)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/desktop/setup" {
			var body struct {
				Target string `json:"target"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			remoteTargets = append(remoteTargets, body.Target)
			code := int(remoteStatus.Load())
			w.WriteHeader(code)
			if code >= 400 {
				_, _ = w.Write([]byte(`{"error":"admin credentials required"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"target":"` + body.Target + `"}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/desktop/power" {
			_, _ = w.Write([]byte(`{"ok":true,"action":"wake"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()
	runIn := func(dir string, args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), args, dir, &out, &errBuf)
		return out.String(), errBuf.String(), code
	}
	plainDir := t.TempDir()
	t.Setenv("PEBBLE_URL", api.URL)
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_bot_scoped")
	t.Setenv("PEBBLE_BOT_ID", "ops")
	_, errOut, code := runIn(plainDir, "desktop", "setup", "--node", "local")
	tbFailIf(t, code == 0 || !strings.Contains(errOut, "scoped token") || !strings.Contains(errOut, "ask the user to run 'pebble desktop setup' or approve desktop setup in Pebble Settings"), "expected scoped token rejected with actionable guidance on desktop setup --node local, code=%d err=%q", code, errOut)
	_, errOut, code = runIn(plainDir, "desktop", "setup")
	tbFailIf(t, code == 0 || !strings.Contains(errOut, "scoped token"), "expected scoped token rejected on desktop setup, code=%d err=%q", code, errOut)
	tbLazyF(t, localSetupCalls.Load() != 0 || len(remoteTargets) != 0, "scoped token bypassed guard: localCalls=%d remoteTargets=%v", func() []any { return []any{localSetupCalls.Load(), remoteTargets} })
	t.Setenv("PEBBLE_API_TOKEN", "")
	t.Setenv("PEBBLE_TASK_ID", "tsk_worker_1")
	_, errOut, code = runIn(plainDir, "desktop", "setup", "--node", "local")
	tbFailIf(t, code == 0 || !strings.Contains(errOut, "scoped token"), "expected PEBBLE_TASK_ID rejected on desktop setup --node local, code=%d err=%q", code, errOut)
	tbFailNowIf(t, localSetupCalls.Load() != 0, "task worker must not run offline local desktop setup")
	t.Setenv("PEBBLE_TASK_ID", "")
	t.Setenv("PEBBLE_BOT_ID", "")
	botWS := t.TempDir()
	tbMust(t, os.MkdirAll(filepath.Join(botWS, ".pebble"), 0o700))
	ctxBytes, _ := json.Marshal(map[string]any{"version": 1, "hubUrl": api.URL, "botId": "ops"})
	tbMust(t, os.WriteFile(filepath.Join(botWS, ".pebble", "context.json"), ctxBytes, 0o600))
	remoteStatus.Store(http.StatusForbidden)
	_, errOut, code = runIn(botWS, "desktop", "setup", "--node", "local")
	tbFailIf(t, code == 0 || !strings.Contains(errOut, "admin credentials required"), "expected bot workspace desktop setup --node local to route to Hub 403, code=%d err=%q", code, errOut)
	tbFailNowIf(t, localSetupCalls.Load() != 0, "bot workspace must never fall back to offline local desktop setup")
	tbFailIf(t, len(remoteTargets) != 1 || remoteTargets[0] != "local", "expected Hub /api/desktop/setup called with target=local, got %v", remoteTargets)
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	_, errOut, code = runIn(plainDir, "desktop", "setup", "--node", "local")
	tbFailIf(t, code == 0 || !strings.Contains(errOut, "computer-use"), "expected computer_use rejected on desktop setup, code=%d err=%q", code, errOut)
	t.Setenv("PEBBLE_MCP_ROLE", "")
	t.Setenv("PEBBLE_API_TOKEN", "master-admin-tok")
	remoteStatus.Store(http.StatusOK)
	out, errOut, code := runIn(plainDir, "desktop", "setup", "--node", "local")
	tbLazyF(t, code != 0 || !strings.Contains(out, `"mode": "local"`) || localSetupCalls.Load() != 1, "expected operator local setup to succeed: code=%d localCalls=%d out=%q err=%q", func() []any { return []any{code, localSetupCalls.Load(), out, errOut} })
	out, errOut, code = runIn(plainDir, "desktop", "setup", "--node", "mac-studio")
	tbFailIf(t, code != 0 || !strings.Contains(out, `"target": "mac-studio"`), "expected operator remote setup to succeed: code=%d out=%q err=%q", code, out, errOut)
	out, errOut, code = runIn(plainDir, "desktop", "power", "--node", "mac-studio", "wake")
	tbFailIf(t, code != 0 || !strings.Contains(out, `"action": "wake"`), "expected desktop power positional action to succeed: code=%d out=%q err=%q", code, out, errOut)
	for _, bad := range [][]string{{"desktop"}, {"desktop", "unknown"}, {"desktop", "power"}, {"desktop", "task"}, {"desktop", "takeover"}} {
		if _, _, c := runIn(plainDir, bad...); c == 0 {
			t.Fatalf("expected error for %v", bad)
		}
	}
}
func TestTaskApproveLiveToggleAndCLICoveragePaths(t *testing.T) {
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	t.Setenv("PEBBLE_API_TOKEN", "")
	t.Setenv("PEBBLE_TASK_ID", "")
	var canApprove atomic.Bool
	var replyHits atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/coord":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "coord", "coordinatorCanApprove": canApprove.Load()})
		case r.Method == http.MethodPost && r.URL.Path == "/api/approvals/apr_cli/reply":
			replyHits.Add(1)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/update/cancel":
			_, _ = w.Write([]byte(`{"state":"idle"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/update":
			_, _ = w.Write([]byte(`{"state":"idle","currentVersion":"0.1.0","config":{"channel":"stable","autoCheck":true,"interval":"6h"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/nodes":
			_, _ = w.Write([]byte(`{"nodes":[{"id":"n1"}]}`))
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/nodes/"):
			_, _ = w.Write([]byte(`{"ok":true,"nodeId":"n1","exitCode":0,"output":"done"}`))
		case strings.HasPrefix(r.URL.Path, "/api/memory/"):
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	dir := t.TempDir()
	t.Setenv("PEBBLE_URL", api.URL)
	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), args, dir, &out, &errBuf)
		return out.String(), errBuf.String(), code
	}
	t.Setenv("PEBBLE_BOT_ID", "coord")
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_coord")
	if _, _, code := run("task", "approve", "--id", "apr_cli", "--decision", "allow_once"); code == 0 || replyHits.Load() != 0 {
		t.Fatalf("expected task approve rejected when Hub returns false, code=%d hits=%d", code, replyHits.Load())
	}
	canApprove.Store(true)
	if out, errOut, code := run("task", "approve", "--decision", "allow_once", "--reason", "ok", "apr_cli"); code != 0 || replyHits.Load() != 1 {
		t.Fatalf("expected task approve to succeed after Hub enables toggle: code=%d hits=%d out=%q err=%q", code, replyHits.Load(), out, errOut)
	}
	t.Setenv("PEBBLE_BOT_ID", "")
	t.Setenv("PEBBLE_API_TOKEN", "admin-tok")
	if out, errOut, code := run("update", "cancel"); code != 0 || !strings.Contains(out, "Update cancelled") {
		t.Fatalf("update cancel failed: code=%d out=%q err=%q", code, out, errOut)
	}
	if out, errOut, code := run("update", "cancel", "--json"); code != 0 || !strings.Contains(out, `"state": "idle"`) {
		t.Fatalf("update cancel --json failed: code=%d out=%q err=%q", code, out, errOut)
	}
	if out, errOut, code := run("update", "status", "--json"); code != 0 || !strings.Contains(out, `"channel": "stable"`) {
		t.Fatalf("update status --json failed: code=%d out=%q err=%q", code, out, errOut)
	}
	var ints intSliceFlag
	if err := ints.Set("42"); err != nil || ints.String() != "[42]" {
		t.Fatalf("intSliceFlag valid failed: %v %q", err, ints.String())
	}
	tbFailNowIf(t, ints.Set("abc") == nil, "expected intSliceFlag invalid int error")
	opts, err := parseMCPServerOptions([]string{"--hub-url", "http://127.0.0.1:9999", "--bot-id", "b1", "--config", "/tmp/c.json", "--token", "t1", "--toolset", "full"}, dir, &bytes.Buffer{})
	tbFailIf(t, err != nil || opts.HubURL != "http://127.0.0.1:9999" || opts.SelfBotID != "b1" || opts.Toolset != "full", "parseMCPServerOptions failed: opts=%+v err=%v", opts, err)
	contentFile := filepath.Join(dir, "payload.txt")
	tbMust(t, os.WriteFile(contentFile, []byte("hello-node"), 0o644))
	if out, errOut, code := run("node", "list"); code != 0 || !strings.Contains(out, `"n1"`) {
		t.Fatalf("node list failed: code=%d out=%q err=%q", code, out, errOut)
	}
	if out, errOut, code := run("node", "exec", "--node", "n1", "echo", "hi"); code != 0 || !strings.Contains(out, "done") {
		t.Fatalf("node exec positional failed: code=%d out=%q err=%q", code, out, errOut)
	}
	if out, errOut, code := run("node", "file", "--node", "n1", "--op", "write", "--path", "/tmp/x", "--content-file", "payload.txt"); code != 0 || !strings.Contains(out, "done") {
		t.Fatalf("node file --content-file failed: code=%d out=%q err=%q", code, out, errOut)
	}
	for _, memCmd := range [][]string{{"memory", "embed", "status"}, {"memory", "embed", "install", "--model", "bge", "--activate"}, {"memory", "embed", "cancel"}, {"memory", "embed", "uninstall", "--model", "bge", "--remove-runtime"}, {"memory", "embed", "stop"}, {"memory", "dream", "--force"}, {"memory", "reindex"}, {"memory", "import-magpie", "--dry-run"}} {
		if _, errOut, code := run(memCmd...); code != 0 {
			t.Fatalf("%v failed: code=%d err=%q", memCmd, code, errOut)
		}
	}
	for _, bad := range [][]string{{"bot"}, {"bot", "nope"}, {"bot", "delete"}, {"bot", "message"}, {"bot", "send"}, {"cache"}, {"cache", "nope"}, {"cache", "probe"}, {"cache", "cancel"}, {"cache", "delete"}, {"memory"}, {"memory", "nope"}, {"memory", "read"}, {"memory", "save"}, {"memory", "forget"}, {"memory", "embed"}, {"memory", "embed", "nope"}, {"node"}, {"node", "nope"}, {"node", "exec"}, {"node", "file"}, {"routine"}, {"routine", "nope"}, {"routine", "delete"}, {"routine", "run"}, {"session"}, {"session", "nope"}, {"session", "search"}, {"settings"}, {"settings", "nope"}, {"stage"}, {"stage", "nope"}, {"stage", "open"}, {"task"}, {"task", "nope"}, {"task", "get"}, {"task", "spawn"}, {"task", "read"}, {"task", "send"}, {"task", "cancel"}, {"task", "approve"}, {"task", "diff"}, {"task", "rollback"}, {"update", "nope"}} {
		if _, _, code := run(bad...); code == 0 {
			t.Fatalf("expected non-zero exit code for %v", bad)
		}
	}
	wrapped := wrapVaultCheckoutError(errors.New("credential not found"))
	tbFailIf(t, wrapped == nil || !strings.Contains(wrapped.Error(), "pebble secret request") || !strings.Contains(wrapped.Error(), "--force-prompt"), "unexpected wrapped vault checkout error: %v", wrapped)
}

func TestCLIDesktopTakeoverRevokeCommand(t *testing.T) {
	var gotBody map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/desktop/takeover/revoke" {
			gotBody = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"revoked":true,"redirected":true,"taskId":"tsk_cli_1","items":[]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	dir := t.TempDir()
	t.Setenv("PEBBLE_URL", api.URL)
	t.Setenv("PEBBLE_BOT_ID", "ops")
	t.Setenv("PEBBLE_TASK_ID", "")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), args, dir, &out, &errBuf)
		return out.String(), errBuf.String(), code
	}

	if _, _, code := run("desktop", "takeover", "revoke"); code == 0 {
		t.Fatal("expected error when --instruction is missing")
	}
	out, errOut, code := run("desktop", "takeover", "revoke", "--instruction", "Use Vault credentials", "--task-id", "tsk_cli_1", "--takeover-id", "tk_cli_1")
	if code != 0 || !strings.Contains(out, `"revoked": true`) {
		t.Fatalf("desktop takeover revoke failed: code=%d out=%q err=%q", code, out, errOut)
	}
	if gotBody["instruction"] != "Use Vault credentials" || gotBody["taskId"] != "tsk_cli_1" || gotBody["takeoverId"] != "tk_cli_1" {
		t.Fatalf("unexpected CLI revoke payload: %#v", gotBody)
	}

	t.Setenv("PEBBLE_TASK_ID", "tsk_sub_blocked")
	if _, errOut2, code2 := run("desktop", "takeover", "revoke", "--instruction", "self-revoke"); code2 == 0 || !strings.Contains(errOut2, "main bot coordinator") {
		t.Fatalf("expected sub-task CLI revoke to be blocked, code=%d err=%q", code2, errOut2)
	}
}

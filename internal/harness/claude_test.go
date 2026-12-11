package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/config"
)

func TestClaudePermissionModesAndControlRequests(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	argsLog := filepath.Join(tmp, "claude-args.log")
	respLog := filepath.Join(tmp, "claude-resp.log")
	fakeClaude := filepath.Join(tmp, "claude")

	script := `#!/bin/sh
echo "ARGS:$*" >> "` + argsLog + `"
while IFS= read -r line; do
  case "$line" in
    *'"type":"user"'*)
      if printf '%s' "$line" | grep -q "case_allow_once"; then
        printf '{"type":"control_request","request_id":"req-1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls -la","secret":"s3cr3t"}}}\n'
        IFS= read -r cres
        echo "CRES1:$cres" >> "` + respLog + `"
      elif printf '%s' "$line" | grep -q "case_allow_always"; then
        printf '{"type":"control_request","request_id":"req-2","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"git status"},"permission_suggestions":[{"type":"addRules","behavior":"allow","toolName":"Bash"}]}}\n'
        IFS= read -r cres
        echo "CRES2:$cres" >> "` + respLog + `"
      elif printf '%s' "$line" | grep -q "case_deny"; then
        printf '{"type":"control_request","request_id":"req-3","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"rm -rf /"}}}\n'
        IFS= read -r cres
        echo "CRES3:$cres" >> "` + respLog + `"
      elif printf '%s' "$line" | grep -q "case_plan_write"; then
        printf '{"type":"control_request","request_id":"req-4","request":{"subtype":"can_use_tool","tool_name":"Edit","input":{"file_path":"` + ws + `/a.txt"}}}\n'
        IFS= read -r cres
        echo "CRES4:$cres" >> "` + respLog + `"
      elif printf '%s' "$line" | grep -q "case_edit_inside"; then
        printf '{"type":"control_request","request_id":"req-5","request":{"subtype":"can_use_tool","tool_name":"Write","input":{"file_path":"` + ws + `/b.txt"}}}\n'
        IFS= read -r cres
        echo "CRES5:$cres" >> "` + respLog + `"
      fi
      printf '{"type":"result","session_id":"claude-s1","is_error":false,"result":"done","usage":{"input_tokens":5,"output_tokens":3},"modelUsage":{"claude-sonnet-4":{"contextWindow":200000}}}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &ClaudeHarness{
		binary:   fakeClaude,
		cmdCache: make(map[string][]SlashCommand),
	}
	defer h.Close()

	// 1. auto mode uses bypassPermissions and omits --permission-prompt-tool stdio.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Prompt: "plain",
	}); err != nil {
		t.Fatalf("auto RunTurn failed: %v", err)
	}

	// 2. ask mode: allow_once + redaction check.
	var gotReq PermissionRequest
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: config.PermissionModeAsk},
		Prompt: "case_allow_once",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			gotReq = req
			return PermissionResponse{Decision: "allow_once"}, nil
		},
	}); err != nil {
		t.Fatalf("allow_once RunTurn failed: %v", err)
	}
	if gotReq.RawInput["secret"] != "[REDACTED]" {
		t.Fatalf("expected secret redacted, got %+v", gotReq.RawInput)
	}

	// modelUsage contextWindow capture for auto-compact math.
	resAuto, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Prompt: "plain",
	})
	if err != nil {
		t.Fatalf("context window probe RunTurn failed: %v", err)
	}
	if resAuto.Usage.ContextWindowTokens != 200000 {
		t.Fatalf("expected context window 200000 from modelUsage, got %d", resAuto.Usage.ContextWindowTokens)
	}

	// 3. ask mode: allow_always passes updatedPermissions.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: config.PermissionModeAsk},
		Prompt: "case_allow_always",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			return PermissionResponse{Decision: "allow_always"}, nil
		},
	}); err != nil {
		t.Fatalf("allow_always RunTurn failed: %v", err)
	}

	// 4. ask mode: unattended (OnPermission == nil) auto-denies.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: config.PermissionModeAsk},
		Prompt: "case_deny",
	}); err != nil {
		t.Fatalf("unattended deny RunTurn failed: %v", err)
	}

	// 5. plan mode: Edit rejected without prompting.
	called := false
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: config.PermissionModePlan},
		Prompt: "case_plan_write",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			called = true
			return PermissionResponse{Decision: "allow_once"}, nil
		},
	}); err != nil {
		t.Fatalf("plan RunTurn failed: %v", err)
	}
	if called {
		t.Fatal("expected plan mode to auto-deny Edit without invoking OnPermission")
	}

	// 6. legacy "edit" mode normalizes to "ask": prompts OnPermission and uses default CLI mode.
	var promptedLegacyEdit bool
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: "edit"},
		Prompt: "case_edit_inside",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			promptedLegacyEdit = true
			return PermissionResponse{Decision: "allow_once"}, nil
		},
	}); err != nil {
		t.Fatalf("legacy edit RunTurn failed: %v", err)
	}
	if !promptedLegacyEdit {
		t.Fatal("expected legacy edit mode normalized to ask to invoke OnPermission")
	}

	rawArgs, _ := os.ReadFile(argsLog)
	sArgs := string(rawArgs)
	for _, want := range []string{
		"--permission-mode bypassPermissions",
		"--permission-mode default --permission-prompt-tool stdio",
		"--permission-mode plan --permission-prompt-tool stdio",
	} {
		if !strings.Contains(sArgs, want) {
			t.Fatalf("expected args to contain %q:\n%s", want, sArgs)
		}
	}
	if strings.Contains(sArgs, "acceptEdits") {
		t.Fatalf("unexpected acceptEdits flag in unified 3-tier mode:\n%s", sArgs)
	}

	rawResp, _ := os.ReadFile(respLog)
	respLines := strings.Split(strings.TrimSpace(string(rawResp)), "\n")
	if len(respLines) != 5 {
		t.Fatalf("expected 5 control_responses, got %d:\n%s", len(respLines), rawResp)
	}
	assertLine := func(idx int, prefix string, wants ...string) {
		t.Helper()
		if !strings.HasPrefix(respLines[idx], prefix) {
			t.Fatalf("line %d = %q, want prefix %q", idx, respLines[idx], prefix)
		}
		for _, w := range wants {
			if !strings.Contains(respLines[idx], w) {
				t.Fatalf("line %d missing %q: %s", idx, w, respLines[idx])
			}
		}
	}
	assertLine(0, "CRES1:", `"request_id":"req-1"`, `"behavior":"allow"`, `"secret":"s3cr3t"`)
	assertLine(1, "CRES2:", `"request_id":"req-2"`, `"behavior":"allow"`, `"updatedPermissions":[{"behavior":"allow","toolName":"Bash","type":"addRules"}]`)
	assertLine(2, "CRES3:", `"request_id":"req-3"`, `"behavior":"deny"`)
	assertLine(3, "CRES4:", `"request_id":"req-4"`, `"behavior":"deny"`)
	assertLine(4, "CRES5:", `"request_id":"req-5"`, `"behavior":"allow"`)
}

func TestClaudeInterruptCancelsPendingApproval(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	fakeClaude := filepath.Join(tmp, "claude")
	script := `#!/bin/sh
while IFS= read -r line; do
  printf '{"type":"control_request","request_id":"req-hang","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"sleep 10"}}}\n'
  sleep 10
done
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	unblocked := make(chan struct{})
	permStarted := make(chan struct{})
	go func() {
		<-permStarted
		cancel()
	}()
	_, err := h.RunTurn(ctx, RunOptions{
		Bot:    config.BotConfig{ID: "c2", Workspace: ws, PermissionMode: config.PermissionModeAsk},
		Prompt: "hang",
		OnPermission: func(pCtx context.Context, _ PermissionRequest) (PermissionResponse, error) {
			close(permStarted)
			<-pCtx.Done()
			close(unblocked)
			return PermissionResponse{Decision: "cancelled"}, pCtx.Err()
		},
	})
	if err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("expected interrupted error, got %v", err)
	}
	select {
	case <-unblocked:
	case <-time.After(time.Second):
		t.Fatal("OnPermission was not cancelled on turn interrupt")
	}
}

func TestClaudeSkipsSubagentContentAndEnforcesPoolHygiene(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws1 := filepath.Join(tmp, "ws1")
	ws2 := filepath.Join(tmp, "ws2")
	_ = os.MkdirAll(ws1, 0o755)
	_ = os.MkdirAll(ws2, 0o755)
	pidLog := filepath.Join(tmp, "claude-pids.log")
	stdinLog := filepath.Join(tmp, "claude-stdin.log")
	fakeClaude := filepath.Join(tmp, "claude")

	script := `#!/bin/sh
echo "$$:$PWD" >> "` + pidLog + `"
while IFS= read -r line; do
  echo "$line" >> "` + stdinLog + `"
  case "$line" in
    *'"type":"user"'*)
      if printf '%s' "$line" | grep -q "subagent_leak"; then
        printf '{"type":"assistant","session_id":"cl-s1","parent_tool_use_id":"toolu_sub","isSidechain":true,"message":{"id":"m-sub","model":"claude-haiku-4-5","content":[{"type":"text","text":"SECRET_SUBAGENT_TEXT"},{"type":"tool_use","name":"SubTool"}]}}\n'
        printf '{"type":"assistant","session_id":"cl-s1","message":{"id":"m-main","model":"claude-opus-4","content":[{"type":"text","text":"main reply"}]}}\n'
        printf '{"type":"result","session_id":"cl-s1","is_error":false,"result":""}\n'
      elif printf '%s' "$line" | grep -q "stale_perm"; then
        # Emit control_request and finish turn immediately before OnPermission answers.
        printf '{"type":"control_request","request_id":"req-stale","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"echo hi"}}}\n'
        printf '{"type":"result","session_id":"cl-s1","is_error":false,"result":"finished early"}\n'
      elif printf '%s' "$line" | grep -q "err_turn"; then
        printf '{"type":"result","session_id":"cl-s1","is_error":true,"result":"rate limited"}\n'
      else
        printf '{"type":"result","session_id":"cl-s1","is_error":false,"result":"ok"}\n'
      fi
      ;;
  esac
done
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()

	// 1. Subagent assistant content (text & tool_use) must NOT leak to OnText, result.Text, or OnToolUse.
	var streamed strings.Builder
	var tools []string
	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "c-hyg", Workspace: ws1, PermissionMode: config.PermissionModeAsk},
		Prompt:    "subagent_leak",
		OnText:    func(s string) { streamed.WriteString(s) },
		OnToolUse: func(n string) { tools = append(tools, n) },
	})
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if strings.Contains(res1.Text, "SECRET_SUBAGENT_TEXT") || strings.Contains(streamed.String(), "SECRET_SUBAGENT_TEXT") {
		t.Fatalf("subagent text leaked: result=%q streamed=%q", res1.Text, streamed.String())
	}
	if res1.Text != "main reply" || len(tools) != 0 {
		t.Fatalf("unexpected result=%q tools=%+v", res1.Text, tools)
	}

	// 2. Turn ending with a pending control_request must suppress stale control_response writes into the pooled proc.
	permCancelled := make(chan struct{})
	res2, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "c-hyg", Workspace: ws1, PermissionMode: config.PermissionModeAsk},
		SessionID: res1.SessionID,
		Prompt:    "stale_perm",
		OnPermission: func(pCtx context.Context, _ PermissionRequest) (PermissionResponse, error) {
			<-pCtx.Done()
			close(permCancelled)
			return PermissionResponse{Decision: "cancelled"}, pCtx.Err()
		},
	})
	if err != nil || res2.Text != "finished early" {
		t.Fatalf("turn 2 failed: res=%+v err=%v", res2, err)
	}
	select {
	case <-permCancelled:
	case <-time.After(time.Second):
		t.Fatal("expected pending OnPermission cancelled on turn end")
	}
	time.Sleep(60 * time.Millisecond)
	stdinRaw, _ := os.ReadFile(stdinLog)
	if strings.Contains(string(stdinRaw), `"request_id":"req-stale"`) {
		t.Fatalf("stale control_response was written into live pooled claude proc:\n%s", stdinRaw)
	}

	// 3. Result with is_error=true must drop the pooled proc so the next turn starts fresh.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "c-hyg", Workspace: ws1, PermissionMode: config.PermissionModeAsk},
		SessionID: res1.SessionID,
		Prompt:    "err_turn",
	}); err == nil || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("expected err_turn to fail with rate limited, got %v", err)
	}

	// 4. Next turn after err_turn spawns PID #2; changing workspace spawns PID #3; empty SessionID spawns PID #4.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "c-hyg", Workspace: ws1, PermissionMode: config.PermissionModeAsk},
		SessionID: res1.SessionID,
		Prompt:    "after_err",
	}); err != nil {
		t.Fatalf("after_err failed: %v", err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "c-hyg", Workspace: ws2, PermissionMode: config.PermissionModeAsk},
		SessionID: res1.SessionID,
		Prompt:    "new_ws",
	}); err != nil {
		t.Fatalf("new_ws failed: %v", err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "c-hyg", Workspace: ws2, PermissionMode: config.PermissionModeAsk},
		Prompt: "fresh_empty_sid",
	}); err != nil {
		t.Fatalf("fresh_empty_sid failed: %v", err)
	}

	rawPids, err := os.ReadFile(pidLog)
	if err != nil {
		t.Fatal(err)
	}
	pidLines := strings.Split(strings.TrimSpace(string(rawPids)), "\n")
	// Turn 1 & 2 share PID #1; Turn 3 fails and drops PID #1; Turn 4 = PID #2; Turn 5 (ws2) = PID #3; Turn 6 (empty sid) = PID #4.
	if len(pidLines) != 4 {
		t.Fatalf("expected 4 distinct claude launches (1+2 shared, drop on IsError, workspace change, empty SessionID), got %d:\n%s", len(pidLines), rawPids)
	}
}

func TestClaudeExternalAndIsolatedZeroPollution(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	argsLog := filepath.Join(tmp, "args.log")
	instPath := filepath.Join(tmp, "PEBBLE.md")
	if err := os.WriteFile(instPath, []byte("# Pebble Guide\nUse ripple_post.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	emptyInstPath := filepath.Join(tmp, "EMPTY.md")
	if err := os.WriteFile(emptyInstPath, []byte("   \n\t\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeClaude := filepath.Join(tmp, "claude")
	script := `#!/bin/sh
echo "LAUNCH:$*" >> "` + argsLog + `"
while IFS= read -r line; do
  case "$line" in
    *'"type":"user"'*)
      printf '{"type":"result","session_id":"cl-iso","is_error":false,"result":"ok"}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()

	cfgWS := filepath.Join(tmp, "bot-home")
	if err := os.MkdirAll(cfgWS, 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		noPool    bool
		ephemeral bool
		cfgWS     string
		instPath  string
		wantInst  bool
	}{
		{name: "nopool", noPool: true, instPath: instPath, wantInst: true},
		{name: "ephemeral", ephemeral: true, instPath: instPath, wantInst: true},
		{name: "external-config-ws", cfgWS: cfgWS, instPath: instPath, wantInst: true},
		{name: "empty-instructions", noPool: true, instPath: emptyInstPath, wantInst: false},
		{name: "missing-instructions", noPool: true, instPath: filepath.Join(tmp, "missing.md"), wantInst: false},
	}

	for _, tc := range cases {
		extWS := filepath.Join(tmp, "ext-"+tc.name)
		if err := os.MkdirAll(extWS, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(argsLog)

		res, err := h.RunTurn(context.Background(), RunOptions{
			Bot:                      config.BotConfig{ID: "c-" + tc.name, Workspace: extWS, PermissionMode: config.PermissionModeAuto},
			Prompt:                   "hello",
			NoPool:                   tc.noPool,
			Ephemeral:                tc.ephemeral,
			ConfigWorkspace:          tc.cfgWS,
			PlatformInstructionsPath: tc.instPath,
			MCPCommand:               []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "c-" + tc.name},
			MCPEnv:                   map[string]string{"PEBBLE_API_TOKEN": "pbl_s_" + tc.name},
		})
		if err != nil || res.Text != "ok" {
			t.Fatalf("%s RunTurn failed: res=%+v err=%v", tc.name, res, err)
		}
		if _, err := os.Stat(filepath.Join(extWS, "CLAUDE.md")); !os.IsNotExist(err) {
			t.Fatalf("%s polluted workspace with CLAUDE.md (err=%v)", tc.name, err)
		}
		if _, err := os.Stat(filepath.Join(extWS, ".claude")); !os.IsNotExist(err) {
			t.Fatalf("%s polluted workspace with .claude/ (err=%v)", tc.name, err)
		}
		rawArgs, err := os.ReadFile(argsLog)
		if err != nil {
			t.Fatalf("%s read argsLog: %v", tc.name, err)
		}
		argsStr := string(rawArgs)
		if !strings.Contains(argsStr, "--mcp-config") || !strings.Contains(argsStr, "pbl_s_"+tc.name) {
			t.Fatalf("%s missing scoped --mcp-config:\n%s", tc.name, argsStr)
		}
		if tc.wantInst {
			if !strings.Contains(argsStr, "--append-system-prompt") || !strings.Contains(argsStr, "Use ripple_post.") {
				t.Fatalf("%s missing --append-system-prompt platform instructions:\n%s", tc.name, argsStr)
			}
		} else {
			if strings.Contains(argsStr, "--append-system-prompt") {
				t.Fatalf("%s should omit --append-system-prompt when instructions file is empty/missing:\n%s", tc.name, argsStr)
			}
		}
	}

	// Normal main-lane turn (same workspace, pooled) still writes CLAUDE.md bridge.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                      config.BotConfig{ID: "c-main", Workspace: cfgWS, PermissionMode: config.PermissionModeAuto},
		Prompt:                   "main",
		ConfigWorkspace:          cfgWS,
		PlatformInstructionsPath: instPath,
	}); err != nil {
		t.Fatalf("main-lane RunTurn failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfgWS, "CLAUDE.md")); err != nil {
		t.Fatalf("expected main-lane turn to create CLAUDE.md in bot workspace, got err=%v", err)
	}
}

func TestClaudeSkipWorkspaceWritesAndTextOnlyIsolation(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	argsLog := filepath.Join(tmp, "claude-args.log")
	fakeClaude := filepath.Join(tmp, "claude")

	script := `#!/bin/sh
{
  printf 'RUN:'
  for a in "$@"; do
    printf '[%s] ' "$a"
  done
  printf '\n'
} >> "` + argsLog + `"
while IFS= read -r line; do
  case "$line" in
    *'"type":"user"'*)
      printf '{"type":"result","session_id":"cl-iso-1","is_error":false,"result":"ok"}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	platFile := filepath.Join(tmp, "PEBBLE.md")
	if err := os.WriteFile(platFile, []byte("# Platform Guide From File\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()

	assertCleanDir := func(t *testing.T, dir string) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(dir, "CLAUDE.md")); !os.IsNotExist(err) {
			t.Fatalf("expected no CLAUDE.md in %s, stat err=%v", dir, err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".claude")); !os.IsNotExist(err) {
			t.Fatalf("expected no .claude dir in %s, stat err=%v", dir, err)
		}
	}

	// 1. SkipWorkspaceWrites + SystemPromptAppend -> clean worktree, passes --append-system-prompt + MCP.
	wsWT := filepath.Join(tmp, "wt")
	_ = os.MkdirAll(wsWT, 0o755)
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                 config.BotConfig{ID: "c-iso", Workspace: wsWT, PermissionMode: config.PermissionModeAuto},
		Prompt:              "work in worktree",
		NoPool:              true,
		SkipWorkspaceWrites: true,
		SystemPromptAppend:  "# Slim Worker Guide",
		MCPCommand:          []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "c-iso"},
		MCPEnv:              map[string]string{"PEBBLE_TASK_ID": "tsk_1"},
	}); err != nil {
		t.Fatalf("worktree RunTurn failed: %v", err)
	}
	assertCleanDir(t, wsWT)

	// 2. SkipWorkspaceWrites + PlatformInstructionsPath fallback -> clean dir, reads file into --append-system-prompt.
	wsFallback := filepath.Join(tmp, "fallback")
	_ = os.MkdirAll(wsFallback, 0o755)
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                      config.BotConfig{ID: "c-iso", Workspace: wsFallback, PermissionMode: config.PermissionModeAuto},
		Prompt:                   "fallback prompt",
		NoPool:                   true,
		SkipWorkspaceWrites:      true,
		PlatformInstructionsPath: platFile,
	}); err != nil {
		t.Fatalf("fallback RunTurn failed: %v", err)
	}
	assertCleanDir(t, wsFallback)

	// 3. computer_use role (even without SkipWorkspaceWrites) -> clean dir, no --append-system-prompt from PEBBLE.md.
	wsCU := filepath.Join(tmp, "cu")
	_ = os.MkdirAll(wsCU, 0o755)
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                      config.BotConfig{ID: "c-iso", Workspace: wsCU, PermissionMode: config.PermissionModeAuto},
		Prompt:                   "desktop goal",
		Ephemeral:                true,
		NoPool:                   true,
		PlatformInstructionsPath: platFile,
		MCPEnv:                   map[string]string{"PEBBLE_MCP_ROLE": "computer_use"},
	}); err != nil {
		t.Fatalf("computer_use RunTurn failed: %v", err)
	}
	assertCleanDir(t, wsCU)

	// 4. TextOnly + Ephemeral (memory_dream / memory_flush) -> clean dir, no tools, strict empty MCP, no prompt tool, no probeSessions entry.
	wsText := filepath.Join(tmp, "textonly")
	_ = os.MkdirAll(wsText, 0o755)
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                      config.BotConfig{ID: "c-iso", Workspace: wsText, PermissionMode: config.PermissionModePlan},
		Prompt:                   "summarize",
		Ephemeral:                true,
		NoPool:                   true,
		TextOnly:                 true,
		PlatformInstructionsPath: platFile,
		SystemPromptAppend:       "must-be-ignored",
		MCPCommand:               []string{"/usr/local/bin/pebble", "mcp"},
	}); err != nil {
		t.Fatalf("TextOnly RunTurn failed: %v", err)
	}
	assertCleanDir(t, wsText)
	h.mu.Lock()
	probeLen := len(h.probeSessions)
	h.mu.Unlock()
	if probeLen != 0 {
		t.Fatalf("TextOnly must not record into probeSessions, got %d", probeLen)
	}

	rawArgs, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 claude runs, got %d:\n%s", len(lines), rawArgs)
	}
	if !strings.Contains(lines[0], "[--append-system-prompt] [# Slim Worker Guide]") || !strings.Contains(lines[0], "[--mcp-config]") {
		t.Fatalf("run 1 missing expected --append-system-prompt or --mcp-config:\n%s", lines[0])
	}
	if !strings.Contains(lines[1], "[--append-system-prompt] [# Platform Guide From File]") {
		t.Fatalf("run 2 missing PlatformInstructionsPath fallback in --append-system-prompt:\n%s", lines[1])
	}
	if strings.Contains(lines[2], "--append-system-prompt") {
		t.Fatalf("computer_use run must not inject PEBBLE.md via --append-system-prompt:\n%s", lines[2])
	}
	for _, want := range []string{`[--no-session-persistence]`, `[--mcp-config] [{"mcpServers":{}}]`, `[--strict-mcp-config]`, `[--tools] []`} {
		if !strings.Contains(lines[3], want) {
			t.Fatalf("TextOnly run missing %s:\n%s", want, lines[3])
		}
	}
	for _, forbidden := range []string{"--permission-prompt-tool", "--append-system-prompt", "must-be-ignored"} {
		if strings.Contains(lines[3], forbidden) {
			t.Fatalf("TextOnly run must not contain %q:\n%s", forbidden, lines[3])
		}
	}
	if !strings.Contains(lines[0], "[--include-partial-messages]") {
		t.Fatalf("normal run should include --include-partial-messages:\n%s", lines[0])
	}
	if strings.Contains(lines[3], "--include-partial-messages") {
		t.Fatalf("TextOnly run must omit --include-partial-messages:\n%s", lines[3])
	}
}

func TestClaudePartialMessagesStreamEventsAndDedup(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	argsLog := filepath.Join(tmp, "args.log")
	fakeClaude := filepath.Join(tmp, "claude")
	script := `#!/bin/sh
echo "ARGS:$*" >> "` + argsLog + `"
while IFS= read -r line; do
  case "$line" in
    *'"type":"user"'*)
      # Sidechain stream_event must be completely ignored.
      printf '{"type":"stream_event","session_id":"cl-p1","parent_tool_use_id":"toolu_sub","isSidechain":true,"event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"LEAK"}}}\n'
      printf '{"type":"stream_event","session_id":"cl-p1","parent_tool_use_id":"toolu_sub","isSidechain":true,"event":{"type":"content_block_start","content_block":{"type":"tool_use","id":"toolu_sub_t","name":"SubSecretTool"}}}\n'
      # Step 1: stream text deltas then tool_use, followed by complete assistant snapshot.
      printf '{"type":"stream_event","session_id":"cl-p1","event":{"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-4-5"}}}\n'
      printf '{"type":"stream_event","session_id":"cl-p1","event":{"type":"content_block_start","content_block":{"type":"text","text":""}}}\n'
      printf '{"type":"stream_event","session_id":"cl-p1","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Check "}}}\n'
      printf '{"type":"stream_event","session_id":"cl-p1","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"file."}}}\n'
      printf '{"type":"stream_event","session_id":"cl-p1","event":{"type":"content_block_start","content_block":{"type":"tool_use","id":"toolu_1","name":"Read"}}}\n'
      printf '{"type":"assistant","session_id":"cl-p1","message":{"id":"msg_1","model":"claude-sonnet-4-5","content":[{"type":"text","text":"Check file."},{"type":"tool_use","id":"toolu_1","name":"Read"}],"usage":{"input_tokens":100,"output_tokens":20}}}\n'
      # Step 2: assistant-only fallback (no stream_event emitted for msg_2) still emits OnText and OnToolUse.
      printf '{"type":"assistant","session_id":"cl-p1","message":{"id":"msg_2","model":"claude-sonnet-4-5","content":[{"type":"tool_use","id":"toolu_2","name":"Edit"},{"type":"text","text":"Done!"}],"usage":{"input_tokens":150,"output_tokens":10}}}\n'
      printf '{"type":"result","session_id":"cl-p1","is_error":false,"result":"Done!","usage":{"input_tokens":250,"output_tokens":30}}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()

	var events []string
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "c-stream", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Prompt: "go",
		OnText: func(chunk string) {
			events = append(events, "text:"+chunk)
		},
		OnToolUse: func(tool string) {
			events = append(events, "tool:"+tool)
		},
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Text != "Done!" || res.Model != "claude-sonnet-4-5" {
		t.Fatalf("unexpected TurnResult: %+v", res)
	}
	want := "text:Check |text:file.|tool:Read|tool:Edit|text:Done!"
	if got := strings.Join(events, "|"); got != want {
		t.Fatalf("streamed callback sequence = %q, want %q", got, want)
	}
	rawArgs, _ := os.ReadFile(argsLog)
	if !strings.Contains(string(rawArgs), "--include-partial-messages") {
		t.Fatalf("expected --include-partial-messages in args: %s", string(rawArgs))
	}
}

func TestExtractClaudeContextWindowDeterministic(t *testing.T) {
	t.Parallel()
	usage := map[string]any{
		"claude-opus-4-6[1m]": map[string]any{
			"contextWindow":        float64(1000000),
			"inputTokens":          float64(50000),
			"cacheReadInputTokens": float64(120000),
		},
		"claude-haiku-4-5-20251001": map[string]any{
			"contextWindow":        float64(200000),
			"inputTokens":          float64(1200),
			"cacheReadInputTokens": float64(0),
		},
	}
	for i := 0; i < 100; i++ {
		if got := extractClaudeContextWindow(usage, "claude-opus-4-6[1m]", ""); got != 1000000 {
			t.Fatalf("iter %d: exact runtime model match = %d, want 1000000", i, got)
		}
		if got := extractClaudeContextWindow(usage, "claude-opus-4-6", ""); got != 1000000 {
			t.Fatalf("iter %d: bracket-stripped runtime model match = %d, want 1000000", i, got)
		}
		if got := extractClaudeContextWindow(usage, "", "claude-haiku-4-5-20251001"); got != 200000 {
			t.Fatalf("iter %d: configured bot model fallback = %d, want 200000", i, got)
		}
		if got := extractClaudeContextWindow(usage, "", ""); got != 1000000 {
			t.Fatalf("iter %d: highest token activity fallback = %d, want 1000000", i, got)
		}
	}
}

func TestClaudePoolEnvDigestRestartsOnTokenAndBotEnvChanges(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	pidLog := filepath.Join(tmp, "claude-env-pids.log")
	fakeClaude := filepath.Join(tmp, "claude")
	script := `#!/bin/sh
printf 'PID=%d\n' "$$" >> "` + pidLog + `"
while IFS= read -r line; do
  case "$line" in
    *'"type":"user"'*)
      printf '{"type":"result","session_id":"cl-env-1","is_error":false,"result":"ok"}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()

	// Turn 1: initial pooled proc.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cl-env", Workspace: ws, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"ANTHROPIC_BASE_URL": "https://a.example"}},
		SessionID: "cl-env-1",
		Prompt:    "t1",
		ExtraEnv:  map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-1"},
		MCPEnv:    map[string]string{"PEBBLE_API_TOKEN": "tok-1"},
	}); err != nil {
		t.Fatalf("t1 failed: %v", err)
	}
	// Turn 2: PEBBLE_HOP changed only -> reuses PID #1.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cl-env", Workspace: ws, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"ANTHROPIC_BASE_URL": "https://a.example"}},
		SessionID: "cl-env-1",
		Prompt:    "t2",
		ExtraEnv:  map[string]string{"PEBBLE_HOP": "2", "PEBBLE_API_TOKEN": "tok-1"},
		MCPEnv:    map[string]string{"PEBBLE_API_TOKEN": "tok-1"},
	}); err != nil {
		t.Fatalf("t2 failed: %v", err)
	}
	// Turn 3: token rotated -> spawns PID #2.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cl-env", Workspace: ws, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"ANTHROPIC_BASE_URL": "https://a.example"}},
		SessionID: "cl-env-1",
		Prompt:    "t3",
		ExtraEnv:  map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-2"},
		MCPEnv:    map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
	}); err != nil {
		t.Fatalf("t3 failed: %v", err)
	}
	// Turn 4: Bot.Env updated -> spawns PID #3.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cl-env", Workspace: ws, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"ANTHROPIC_BASE_URL": "https://b.example"}},
		SessionID: "cl-env-1",
		Prompt:    "t4",
		ExtraEnv:  map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-2"},
		MCPEnv:    map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
	}); err != nil {
		t.Fatalf("t4 failed: %v", err)
	}

	raw, _ := os.ReadFile(pidLog)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 claude spawns (reuse on PEBBLE_HOP, restart on token + Bot.Env), got %d:\n%s", len(lines), raw)
	}
}

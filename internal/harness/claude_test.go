package harness

import (
	"bot-hub/internal/config"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClaudePermissionModesAndControlRequests(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	argsLog, respLog, fakeClaude := filepath.Join(tmp, "claude-args.log"), filepath.Join(tmp, "claude-resp.log"), filepath.Join(tmp, "claude")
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
	tbMust(t, os.WriteFile(fakeClaude, []byte(script), 0o755))
	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: config.PermissionModeAuto}, Prompt: "plain"})), "auto RunTurn failed: %v")
	var gotReq PermissionRequest
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: config.PermissionModeAsk}, Prompt: "case_allow_once",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			gotReq = req
			return PermissionResponse{Decision: "allow_once"}, nil
		},
	}); err != nil {
		t.Fatalf("allow_once RunTurn failed: %v", err)
	}
	tbFailIf(t, gotReq.RawInput["secret"] != "[REDACTED]", "expected secret redacted, got %+v", gotReq.RawInput)
	resAuto, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: config.PermissionModeAuto}, Prompt: "plain"})
	tbFailIf(t, err != nil, "context window probe RunTurn failed: %v", err)
	tbFailIf(t, resAuto.Usage.ContextWindowTokens != 200000, "expected context window 200000 from modelUsage, got %d", resAuto.Usage.ContextWindowTokens)
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: config.PermissionModeAsk}, Prompt: "case_allow_always",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			return PermissionResponse{Decision: "allow_always"}, nil
		},
	}); err != nil {
		t.Fatalf("allow_always RunTurn failed: %v", err)
	}
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: config.PermissionModeAsk}, Prompt: "case_deny"})), "unattended deny RunTurn failed: %v")
	called := false
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: config.PermissionModePlan}, Prompt: "case_plan_write",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			called = true
			return PermissionResponse{Decision: "allow_once"}, nil
		},
	}); err != nil {
		t.Fatalf("plan RunTurn failed: %v", err)
	}
	tbFailNowIf(t, called, "expected plan mode to auto-deny Edit without invoking OnPermission")
	var promptedLegacyEdit bool
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "c1", Workspace: ws, PermissionMode: "edit"}, Prompt: "case_edit_inside",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			promptedLegacyEdit = true
			return PermissionResponse{Decision: "allow_once"}, nil
		},
	}); err != nil {
		t.Fatalf("legacy edit RunTurn failed: %v", err)
	}
	tbFailNowIf(t, !promptedLegacyEdit, "expected legacy edit mode normalized to ask to invoke OnPermission")
	rawArgs, _ := os.ReadFile(argsLog)
	sArgs := string(rawArgs)
	for _, want := range []string{"--permission-mode bypassPermissions", "--permission-mode default --permission-prompt-tool stdio", "--permission-mode plan --permission-prompt-tool stdio"} {
		tbFailIf(t, !strings.Contains(sArgs, want), "expected args to contain %q:\n%s", want, sArgs)
	}
	tbFailIf(t, strings.Contains(sArgs, "acceptEdits"), "unexpected acceptEdits flag in unified 3-tier mode:\n%s", sArgs)
	rawResp, _ := os.ReadFile(respLog)
	respLines := strings.Split(strings.TrimSpace(string(rawResp)), "\n")
	tbFailIf(t, len(respLines) != 5, "expected 5 control_responses, got %d:\n%s", len(respLines), rawResp)
	assertLine := func(idx int, prefix string, wants ...string) {
		t.Helper()
		tbLazyF(t, !strings.HasPrefix(respLines[idx], prefix), "line %d = %q, want prefix %q", func() []any { return []any{idx, respLines[idx], prefix} })
		for _, w := range wants {
			tbLazyF(t, !strings.Contains(respLines[idx], w), "line %d missing %q: %s", func() []any { return []any{idx, w, respLines[idx]} })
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
	tbMust(t, os.WriteFile(fakeClaude, []byte(script), 0o755))
	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	unblocked, permStarted := make(chan struct{}), make(chan struct{})
	go func() {
		<-permStarted
		cancel()
	}()
	_, err := h.RunTurn(ctx, RunOptions{
		Bot: config.BotConfig{ID: "c2", Workspace: ws, PermissionMode: config.PermissionModeAsk}, Prompt: "hang",
		OnPermission: func(pCtx context.Context, _ PermissionRequest) (PermissionResponse, error) {
			close(permStarted)
			<-pCtx.Done()
			close(unblocked)
			return PermissionResponse{Decision: "cancelled"}, pCtx.Err()
		},
	})
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), "interrupted"), "expected interrupted error, got %v", err)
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
	ws1, ws2 := filepath.Join(tmp, "ws1"), filepath.Join(tmp, "ws2")
	_ = os.MkdirAll(ws1, 0o755)
	_ = os.MkdirAll(ws2, 0o755)
	pidLog, stdinLog, fakeClaude := filepath.Join(tmp, "claude-pids.log"), filepath.Join(tmp, "claude-stdin.log"), filepath.Join(tmp, "claude")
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
	tbMust(t, os.WriteFile(fakeClaude, []byte(script), 0o755))
	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()
	var streamed strings.Builder
	var tools []string
	res1, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c-hyg", Workspace: ws1, PermissionMode: config.PermissionModeAsk}, Prompt: "subagent_leak", OnText: func(s string) { streamed.WriteString(s) }, OnToolUse: func(n string) { tools = append(tools, n) }})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tbLazyF(t, strings.Contains(res1.Text, "SECRET_SUBAGENT_TEXT") || strings.Contains(streamed.String(), "SECRET_SUBAGENT_TEXT"), "subagent text leaked: result=%q streamed=%q", func() []any { return []any{res1.Text, streamed.String()} })
	tbFailIf(t, res1.Text != "main reply" || len(tools) != 0, "unexpected result=%q tools=%+v", res1.Text, tools)
	permCancelled := make(chan struct{})
	res2, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "c-hyg", Workspace: ws1, PermissionMode: config.PermissionModeAsk}, SessionID: res1.SessionID, Prompt: "stale_perm",
		OnPermission: func(pCtx context.Context, _ PermissionRequest) (PermissionResponse, error) {
			<-pCtx.Done()
			close(permCancelled)
			return PermissionResponse{Decision: "cancelled"}, pCtx.Err()
		},
	})
	tbFailIf(t, err != nil || res2.Text != "finished early", "turn 2 failed: res=%+v err=%v", res2, err)
	select {
	case <-permCancelled:
	case <-time.After(time.Second):
		t.Fatal("expected pending OnPermission cancelled on turn end")
	}
	time.Sleep(60 * time.Millisecond)
	stdinRaw, _ := os.ReadFile(stdinLog)
	tbFailIf(t, strings.Contains(string(stdinRaw), `"request_id":"req-stale"`), "stale control_response was written into live pooled claude proc:\n%s", stdinRaw)
	if _, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c-hyg", Workspace: ws1, PermissionMode: config.PermissionModeAsk}, SessionID: res1.SessionID, Prompt: "err_turn"}); err == nil || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("expected err_turn to fail with rate limited, got %v", err)
	}
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c-hyg", Workspace: ws1, PermissionMode: config.PermissionModeAsk}, SessionID: res1.SessionID, Prompt: "after_err"})), "after_err failed: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c-hyg", Workspace: ws2, PermissionMode: config.PermissionModeAsk}, SessionID: res1.SessionID, Prompt: "new_ws"})), "new_ws failed: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c-hyg", Workspace: ws2, PermissionMode: config.PermissionModeAsk}, Prompt: "fresh_empty_sid"})), "fresh_empty_sid failed: %v")
	rawPids := tbVal(os.ReadFile(pidLog))(t)
	pidLines := strings.Split(strings.TrimSpace(string(rawPids)), "\n")
	tbFailIf(t, len(pidLines) != 4, "expected 4 distinct claude launches (1+2 shared, drop on IsError, workspace change, empty SessionID), got %d:\n%s", len(pidLines), rawPids)
}
func TestClaudeExternalAndIsolatedZeroPollution(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	argsLog, instPath := filepath.Join(tmp, "args.log"), filepath.Join(tmp, "PEBBLE.md")
	tbMust(t, os.WriteFile(instPath, []byte("# Pebble Guide\nUse ripple_post.\n"), 0o644))
	emptyInstPath := filepath.Join(tmp, "EMPTY.md")
	tbMust(t, os.WriteFile(emptyInstPath, []byte("   \n\t\n"), 0o644))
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
	tbMust(t, os.WriteFile(fakeClaude, []byte(script), 0o755))
	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()
	cfgWS := filepath.Join(tmp, "bot-home")
	tbMust(t, os.MkdirAll(cfgWS, 0o755))
	cases := []struct {
		name              string
		noPool, ephemeral bool
		cfgWS, instPath   string
		wantInst          bool
	}{{name: "nopool", noPool: true, instPath: instPath, wantInst: true}, {name: "ephemeral", ephemeral: true, instPath: instPath, wantInst: true}, {name: "external-config-ws", cfgWS: cfgWS, instPath: instPath, wantInst: true}, {name: "empty-instructions", noPool: true, instPath: emptyInstPath, wantInst: false}, {name: "missing-instructions", noPool: true, instPath: filepath.Join(tmp, "missing.md"), wantInst: false}}
	for _, tc := range cases {
		extWS := filepath.Join(tmp, "ext-"+tc.name)
		tbMust(t, os.MkdirAll(extWS, 0o755))
		_ = os.Remove(argsLog)
		res, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c-" + tc.name, Workspace: extWS, PermissionMode: config.PermissionModeAuto}, Prompt: "hello", NoPool: tc.noPool, Ephemeral: tc.ephemeral, ConfigWorkspace: tc.cfgWS, PlatformInstructionsPath: tc.instPath, MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "c-" + tc.name}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_" + tc.name}})
		tbLazyF(t, err != nil || res.Text != "ok", "%s RunTurn failed: res=%+v err=%v", func() []any { return []any{tc.name, res, err} })
		if _, err := os.Stat(filepath.Join(extWS, "CLAUDE.md")); !os.IsNotExist(err) {
			t.Fatalf("%s polluted workspace with CLAUDE.md (err=%v)", tc.name, err)
		}
		if _, err := os.Stat(filepath.Join(extWS, ".claude")); !os.IsNotExist(err) {
			t.Fatalf("%s polluted workspace with .claude/ (err=%v)", tc.name, err)
		}
		rawArgs, err := os.ReadFile(argsLog)
		tbLazyF(t, err != nil, "%s read argsLog: %v", func() []any { return []any{tc.name, err} })
		argsStr := string(rawArgs)
		tbLazyF(t, !strings.Contains(argsStr, "--mcp-config") || !strings.Contains(argsStr, "pbl_s_"+tc.name), "%s missing scoped --mcp-config:\n%s", func() []any { return []any{tc.name, argsStr} })
		if tc.wantInst {
			tbLazyF(t, !strings.Contains(argsStr, "--append-system-prompt") || !strings.Contains(argsStr, "Use ripple_post."), "%s missing --append-system-prompt platform instructions:\n%s", func() []any { return []any{tc.name, argsStr} })
		} else {
			tbLazyF(t, strings.Contains(argsStr, "--append-system-prompt"), "%s should omit --append-system-prompt when instructions file is empty/missing:\n%s", func() []any { return []any{tc.name, argsStr} })
		}
	}
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c-main", Workspace: cfgWS, PermissionMode: config.PermissionModeAuto}, Prompt: "main", ConfigWorkspace: cfgWS, PlatformInstructionsPath: instPath})), "main-lane RunTurn failed: %v")
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(cfgWS, "CLAUDE.md"))), "expected main-lane turn to create CLAUDE.md in bot workspace, got err=%v")
}
func TestClaudeSkipWorkspaceWritesAndTextOnlyIsolation(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	argsLog, fakeClaude := filepath.Join(tmp, "claude-args.log"), filepath.Join(tmp, "claude")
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
	tbMust(t, os.WriteFile(fakeClaude, []byte(script), 0o755))
	platFile := filepath.Join(tmp, "PEBBLE.md")
	tbMust(t, os.WriteFile(platFile, []byte("# Platform Guide From File\n"), 0o644))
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
	wsWT := filepath.Join(tmp, "wt")
	_ = os.MkdirAll(wsWT, 0o755)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c-iso", Workspace: wsWT, PermissionMode: config.PermissionModeAuto}, Prompt: "work in worktree", NoPool: true, SkipWorkspaceWrites: true, SystemPromptAppend: "# Slim Worker Guide", MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "c-iso"}, MCPEnv: map[string]string{"PEBBLE_TASK_ID": "tsk_1"}})), "worktree RunTurn failed: %v")
	assertCleanDir(t, wsWT)
	wsFallback := filepath.Join(tmp, "fallback")
	_ = os.MkdirAll(wsFallback, 0o755)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c-iso", Workspace: wsFallback, PermissionMode: config.PermissionModeAuto}, Prompt: "fallback prompt", NoPool: true, SkipWorkspaceWrites: true, PlatformInstructionsPath: platFile})), "fallback RunTurn failed: %v")
	assertCleanDir(t, wsFallback)
	wsCU := filepath.Join(tmp, "cu")
	_ = os.MkdirAll(wsCU, 0o755)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c-iso", Workspace: wsCU, PermissionMode: config.PermissionModeAuto}, Prompt: "desktop goal", Ephemeral: true, NoPool: true, PlatformInstructionsPath: platFile, MCPEnv: map[string]string{"PEBBLE_MCP_ROLE": "computer_use"}})), "computer_use RunTurn failed: %v")
	assertCleanDir(t, wsCU)
	wsText := filepath.Join(tmp, "textonly")
	_ = os.MkdirAll(wsText, 0o755)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c-iso", Workspace: wsText, PermissionMode: config.PermissionModePlan}, Prompt: "summarize", Ephemeral: true, NoPool: true, TextOnly: true, PlatformInstructionsPath: platFile, SystemPromptAppend: "must-be-ignored", MCPCommand: []string{"/usr/local/bin/pebble", "mcp"}})), "TextOnly RunTurn failed: %v")
	assertCleanDir(t, wsText)
	h.mu.Lock()
	probeLen := len(h.probeSessions)
	h.mu.Unlock()
	tbFailIf(t, probeLen != 0, "TextOnly must not record into probeSessions, got %d", probeLen)
	rawArgs := tbVal(os.ReadFile(argsLog))(t)
	lines := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")
	tbFailIf(t, len(lines) != 4, "expected 4 claude runs, got %d:\n%s", len(lines), rawArgs)
	tbLazyF(t, !strings.Contains(lines[0], "[--append-system-prompt] [# Slim Worker Guide]") || !strings.Contains(lines[0], "[--mcp-config]"), "run 1 missing expected --append-system-prompt or --mcp-config:\n%s", func() []any { return []any{lines[0]} })
	tbLazyF(t, !strings.Contains(lines[1], "[--append-system-prompt] [# Platform Guide From File]"), "run 2 missing PlatformInstructionsPath fallback in --append-system-prompt:\n%s", func() []any { return []any{lines[1]} })
	tbLazyF(t, strings.Contains(lines[2], "--append-system-prompt"), "computer_use run must not inject PEBBLE.md via --append-system-prompt:\n%s", func() []any { return []any{lines[2]} })
	for _, want := range []string{`[--no-session-persistence]`, `[--mcp-config] [{"mcpServers":{}}]`, `[--strict-mcp-config]`, `[--tools] []`} {
		tbLazyF(t, !strings.Contains(lines[3], want), "TextOnly run missing %s:\n%s", func() []any { return []any{want, lines[3]} })
	}
	for _, forbidden := range []string{"--permission-prompt-tool", "--append-system-prompt", "must-be-ignored"} {
		tbLazyF(t, strings.Contains(lines[3], forbidden), "TextOnly run must not contain %q:\n%s", func() []any { return []any{forbidden, lines[3]} })
	}
	tbLazyF(t, !strings.Contains(lines[0], "[--include-partial-messages]"), "normal run should include --include-partial-messages:\n%s", func() []any { return []any{lines[0]} })
	tbLazyF(t, strings.Contains(lines[3], "--include-partial-messages"), "TextOnly run must omit --include-partial-messages:\n%s", func() []any { return []any{lines[3]} })
}
func TestClaudePartialMessagesStreamEventsAndDedup(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	argsLog, fakeClaude := filepath.Join(tmp, "args.log"), filepath.Join(tmp, "claude")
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
	tbMust(t, os.WriteFile(fakeClaude, []byte(script), 0o755))
	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()
	var events []string
	res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "c-stream", Workspace: ws, PermissionMode: config.PermissionModeAuto}, Prompt: "go", OnText: func(chunk string) { events = append(events, "text:"+chunk) }, OnToolUse: func(tool string) { events = append(events, "tool:"+tool) }}))(t, "RunTurn failed: %v")
	tbFailIf(t, res.Text != "Done!" || res.Model != "claude-sonnet-4-5", "unexpected TurnResult: %+v", res)
	want := "text:Check |text:file.|tool:Read|tool:Edit|text:Done!"
	if got := strings.Join(events, "|"); got != want {
		t.Fatalf("streamed callback sequence = %q, want %q", got, want)
	}
	rawArgs, _ := os.ReadFile(argsLog)
	tbFailIf(t, !strings.Contains(string(rawArgs), "--include-partial-messages"), "expected --include-partial-messages in args: %s", string(rawArgs))
}
func TestExtractClaudeContextWindowDeterministic(t *testing.T) {
	t.Parallel()
	usage := map[string]any{"claude-opus-4-6[1m]": map[string]any{"contextWindow": float64(1000000), "inputTokens": float64(50000), "cacheReadInputTokens": float64(120000)}, "claude-haiku-4-5-20251001": map[string]any{"contextWindow": float64(200000), "inputTokens": float64(1200), "cacheReadInputTokens": float64(0)}}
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
	pidLog, fakeClaude := filepath.Join(tmp, "claude-env-pids.log"), filepath.Join(tmp, "claude")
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
	tbMust(t, os.WriteFile(fakeClaude, []byte(script), 0o755))
	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cl-env", Workspace: ws, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"ANTHROPIC_BASE_URL": "https://a.example"}}, SessionID: "cl-env-1", Prompt: "t1", ExtraEnv: map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1"}})), "t1 failed: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cl-env", Workspace: ws, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"ANTHROPIC_BASE_URL": "https://a.example"}}, SessionID: "cl-env-1", Prompt: "t2", ExtraEnv: map[string]string{"PEBBLE_HOP": "2", "PEBBLE_API_TOKEN": "tok-1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1"}})), "t2 failed: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cl-env", Workspace: ws, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"ANTHROPIC_BASE_URL": "https://a.example"}}, SessionID: "cl-env-1", Prompt: "t3", ExtraEnv: map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-2"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2"}})), "t3 failed: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cl-env", Workspace: ws, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"ANTHROPIC_BASE_URL": "https://b.example"}}, SessionID: "cl-env-1", Prompt: "t4", ExtraEnv: map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-2"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2"}})), "t4 failed: %v")
	raw, _ := os.ReadFile(pidLog)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	tbFailIf(t, len(lines) != 3, "expected 3 claude spawns (reuse on PEBBLE_HOP, restart on token + Bot.Env), got %d:\n%s", len(lines), raw)
}
func TestClaudeAutoModePromptToolFallbackQuestionAndCancelledPerm(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	argsLog, inLog, fakeClaude := filepath.Join(tmp, "args.log"), filepath.Join(tmp, "in.log"), filepath.Join(tmp, "claude")
	script := `#!/bin/sh
printf 'PID=%d ARGS=%s\n' "$$" "$*" >> "` + argsLog + `"
while IFS= read -r line; do
  printf '%s\n' "$line" >> "` + inLog + `"
  case "$line" in
    *'"ask_fallback"'*)
      printf '{"type":"control_request","request_id":"req-q1","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"prompt":"Which branch should I target?"}}}\n'
      ;;
    *'"req-q1"'*)
      printf '{"type":"result","session_id":"cl-npr-1","is_error":false,"result":"question-ok"}\n'
      ;;
    *'"cancel_perm"'*)
      printf '{"type":"control_request","request_id":"req-p1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"echo hi"}}}\n'
      ;;
    *'"req-p1"'*)
      printf '{"type":"result","session_id":"cl-npr-2","is_error":false,"result":"perm-cancel-ok"}\n'
      ;;
    *'"type":"user"'*)
      printf '{"type":"result","session_id":"cl-npr-1","is_error":false,"result":"plain-ok"}\n'
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakeClaude, []byte(script), 0o755))
	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()

	// Turn 1: auto mode without OnQuestion -> already passes --permission-prompt-tool stdio so warm process is reused on interactive turns.
	res0, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cl-npr", Workspace: ws, PermissionMode: config.PermissionModeAuto}, SessionID: "cl-npr-1", Prompt: "plain"})
	tbFailIf(t, err != nil || res0.Text != "plain-ok", "turn 1 failed: res=%+v err=%v", res0, err)

	// Turn 2: auto mode WITH OnQuestion -> reuses warm process (no prompt_tool_changed eviction) and handles unparsed AskUserQuestion schema.
	var gotQ QuestionRequest
	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "cl-npr", Workspace: ws, PermissionMode: config.PermissionModeAuto}, SessionID: "cl-npr-1", Prompt: "ask_fallback",
		OnQuestion: func(_ context.Context, req QuestionRequest) (QuestionResponse, error) {
			gotQ = req
			return QuestionResponse{Answers: map[string]any{"answer": "main"}}, nil
		},
	})
	tbFailIf(t, err != nil || res1.Text != "question-ok", "turn 2 failed: res=%+v err=%v", res1, err)
	tbFailIf(t, !res1.PoolReused, "turn 2 with OnQuestion in auto mode must reuse warm process without prompt_tool_changed eviction")
	tbFailIf(t, len(gotQ.Fields) != 1 || gotQ.Fields[0].Type != "text" || gotQ.Fields[0].Title != "Which branch should I target?", "unexpected fallback QuestionRequest: %+v", gotQ)

	// Turn 2b: auto mode WITHOUT OnQuestion receiving AskUserQuestion -> reuses warm process and safely denies non-interactively.
	res1b, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "cl-npr", Workspace: ws, PermissionMode: config.PermissionModeAuto}, SessionID: "cl-npr-1", Prompt: "ask_fallback",
	})
	tbFailIf(t, err != nil || res1b.Text != "question-ok", "turn 2b failed: res=%+v err=%v", res1b, err)
	tbFailIf(t, !res1b.PoolReused, "turn 2b without OnQuestion in auto mode must reuse warm process")

	// Turn 3: ask mode with cancelled permission -> must not report "User denied permission"
	res2, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "cl-npr-ask", Workspace: ws, PermissionMode: config.PermissionModeAsk}, SessionID: "cl-npr-2", Prompt: "cancel_perm",
		OnPermission: func(_ context.Context, _ PermissionRequest) (PermissionResponse, error) {
			return PermissionResponse{Decision: "cancelled", Reason: "card expired"}, nil
		},
	})
	tbFailIf(t, err != nil || res2.Text != "perm-cancel-ok", "turn 3 failed: res=%+v err=%v", res2, err)

	argsRaw, _ := os.ReadFile(argsLog)
	argsLines := strings.Split(strings.TrimSpace(string(argsRaw)), "\n")
	tbFailIf(t, len(argsLines) != 2, "expected exactly 2 spawns (1 reused cl-npr + 1 cl-npr-ask), got %d:\n%s", len(argsLines), argsRaw)
	tbFailIf(t, !strings.Contains(argsLines[0], "--permission-prompt-tool stdio"), "turn 1 in auto mode must pre-enable --permission-prompt-tool stdio: %s", argsLines[0])

	inRaw, _ := os.ReadFile(inLog)
	tbFailIf(t, !strings.Contains(string(inRaw), `"answers":{"answer":"main"}`), "expected fallback answer in stdin log, got:\n%s", inRaw)
	tbFailIf(t, !strings.Contains(string(inRaw), "Interactive user questions are unavailable"), "expected non-interactive AskUserQuestion deny fallback in stdin log, got:\n%s", inRaw)
	tbFailIf(t, strings.Contains(string(inRaw), "User denied permission"), "cancelled permission must not claim User denied permission:\n%s", inRaw)
	tbFailIf(t, !strings.Contains(string(inRaw), "transient interruption"), "expected transient interruption guidance in stdin log:\n%s", inRaw)
}

func TestClaudeModelsAndDisplayNames(t *testing.T) {
	t.Parallel()
	h := NewClaudeHarness()
	models, err := h.Models(context.Background())
	tbFailIf(t, err != nil, "Models() error: %v", err)
	wantModels := []string{"sonnet", "opus", "haiku", "fable"}
	tbFailIf(t, len(models) != len(wantModels), "Models() = %v, want %v", models, wantModels)
	for i, w := range wantModels {
		tbFailIf(t, models[i] != w, "Models()[%d] = %q, want %q", i, models[i], w)
	}
	names := h.ModelDisplayNames(context.Background())
	for id, want := range map[string]string{
		"sonnet": "Claude Sonnet",
		"opus":   "Claude Opus",
		"haiku":  "Claude Haiku",
		"fable":  "Claude Fable",
	} {
		tbFailIf(t, names[id] != want, "ModelDisplayNames[%q] = %q, want %q", id, names[id], want)
	}
}

func TestClaudeInjectsMCPToolTimeoutDefault(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	envLog, fakeClaude := filepath.Join(tmp, "env.log"), filepath.Join(tmp, "claude")
	script := `#!/bin/sh
printf 'MCP_TOOL_TIMEOUT=%s\n' "$MCP_TOOL_TIMEOUT" >> "` + envLog + `"
while IFS= read -r line; do
  printf '{"type":"result","subtype":"success","session_id":"cl-to-1","result":"ok"}\n'
done
`
	tbMust(t, os.WriteFile(fakeClaude, []byte(script), 0o755))
	h := NewClaudeHarness()
	h.binary = fakeClaude
	defer h.Close()

	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "cl-to", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Prompt:     "hi",
		MCPCommand: []string{"pebble", "mcp", "--bot-id", "cl-to"},
		NoPool:     true,
	})
	tbFailIf(t, err != nil || res.Text != "ok", "turn 1 failed: res=%+v err=%v", res, err)

	res2, err := h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "cl-to-custom", Workspace: ws, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"MCP_TOOL_TIMEOUT": "123456"}},
		Prompt:     "hi",
		MCPCommand: []string{"pebble", "mcp", "--bot-id", "cl-to-custom"},
		NoPool:     true,
	})
	tbFailIf(t, err != nil || res2.Text != "ok", "turn 2 failed: res=%+v err=%v", res2, err)

	raw, err := os.ReadFile(envLog)
	tbMustf(t, err, "read envLog: %v")
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 env lines, got %q", string(raw))
	}
	tbFailIf(t, lines[0] != "MCP_TOOL_TIMEOUT=86400000", "expected default MCP_TOOL_TIMEOUT=86400000, got %q", lines[0])
	tbFailIf(t, lines[1] != "MCP_TOOL_TIMEOUT=123456", "expected explicit override preserved, got %q", lines[1])
}



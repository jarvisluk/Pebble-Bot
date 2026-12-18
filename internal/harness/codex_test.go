package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCodexHarnessRunTurn(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	script, argsLog := filepath.Join(dir, "mock-codex"), filepath.Join(dir, "args.txt")
	body := `#!/bin/sh
echo "$*" >> "` + argsLog + `"
cat >/dev/null
echo '{"type":"thread.started","thread_id":"th-123"}'
echo '{"type":"item.completed","item":{"id":"i1","type":"command_execution","command":"ls"}}'
echo '{"type":"item.updated","item":{"id":"i2","type":"agent_message","text":"hello "}}'
echo '{"type":"item.completed","item":{"id":"i2","type":"agent_message","text":"hello codex"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":5,"cached_input_tokens":2}}'
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: false}}
	var streamed strings.Builder
	var tools []string
	res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, Model: "gpt-5.4"}, Prompt: "ping", SessionID: "th-prev", OnText: func(c string) { streamed.WriteString(c) }, OnToolUse: func(n string) { tools = append(tools, n) }}))(t, "RunTurn error: %v")
	tbFailIf(t, res.SessionID != "th-123", "SessionID = %q, want th-123", res.SessionID)
	tbFailIf(t, res.Text != "hello codex", "Text = %q, want 'hello codex'", res.Text)
	tbLazyF(t, streamed.String() != "hello codex", "streamed = %q, want 'hello codex'", func() []any { return []any{streamed.String()} })
	tbFailIf(t, len(tools) != 1 || tools[0] != "shell", "tools = %v, want [shell]", tools)
	tbFailIf(t, res.Usage.InputTokens != 10 || res.Usage.OutputTokens != 5 || res.Usage.CacheReadTokens != 2, "usage = %+v", res.Usage)
	rawArgs, _ := os.ReadFile(argsLog)
	tbFailIf(t, !strings.Contains(string(rawArgs), "exec resume th-prev --json --sandbox workspace-write --model gpt-5.4 -"), "unexpected args: %q", string(rawArgs))
}
func TestCodexEphemeralAndBotEnv(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	script, argsLog, envLog := filepath.Join(dir, "mock-codex"), filepath.Join(dir, "args.txt"), filepath.Join(dir, "env.txt")
	body := `#!/bin/sh
echo "$*" >> "` + argsLog + `"
echo "$BOT_ONLY_VAR" > "` + envLog + `"
cat >/dev/null
echo '{"type":"thread.started","thread_id":"th-eph"}'
echo '{"type":"item.completed","item":{"id":"i1","type":"agent_message","text":"done"}}'
echo '{"type":"turn.completed"}'
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: false}}
	res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, Env: map[string]string{"BOT_ONLY_VAR": "from-bot"}}, Prompt: "ping", SessionID: "th-prev", Ephemeral: true}))(t)
	tbFailIf(t, res.Text != "done", "Text = %q, want done", res.Text)
	rawArgs, _ := os.ReadFile(argsLog)
	tbFailIf(t, strings.Contains(string(rawArgs), "resume"), "ephemeral codex run must not resume session, got %q", string(rawArgs))
	rawEnv, _ := os.ReadFile(envLog)
	tbFailIf(t, strings.TrimSpace(string(rawEnv)) != "from-bot", "expected BOT_ONLY_VAR=from-bot, got %q", string(rawEnv))
}
func TestCodexListCommandsAndAgents(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()
	tbMust(t, os.MkdirAll(filepath.Join(ws, ".codex", "prompts"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(ws, ".codex", "prompts", "audit.md"), []byte("---\ndescription: 安全审计\n---\n"), 0o644))
	tbMust(t, os.MkdirAll(filepath.Join(ws, ".codex", "agents"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(ws, ".codex", "agents", "rev.toml"), []byte("name = \"reviewer\"\ndescription = \"评审\"\n"), 0o644))
	h, bot := NewCodexHarness(), config.BotConfig{ID: "b1", Workspace: ws}
	cmds := tbVal(h.ListCommands(context.Background(), bot))(t)
	assertHasCommand(t, cmds, "compact")
	assertHasCommand(t, cmds, "review")
	assertHasCommand(t, cmds, "audit")
	agents := tbVal(h.ListAgents(context.Background(), bot))(t)
	assertHasAgent(t, agents, "reviewer")
}
func TestCodexAppServerApprovalAndModes(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	outsideDir := filepath.Join(dir, "outside")
	_ = os.MkdirAll(outsideDir, 0o755)
	script, logFile, pidLog := filepath.Join(dir, "mock-codex"), filepath.Join(dir, "app.log"), filepath.Join(dir, "pids.log")
	body := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
echo "PID:$$" >> "` + pidLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"initialized"'*)
      echo "INITIALIZED" >> "` + logFile + `"
      ;;
    *'"method":"thread/start"'*)
      echo "THREAD_START:$line" >> "` + logFile + `"
      printf '{"id":%s,"result":{"thread":{"id":"th-app-1"}}}\n' "$id"
      ;;
    *'"method":"thread/resume"'*)
      echo "THREAD_RESUME:$line" >> "` + logFile + `"
      printf '{"id":%s,"result":{"thread":{"id":"th-app-1"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      echo "TURN_START:$line" >> "` + logFile + `"
      printf '{"id":%s,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}\n' "$id"
      if printf '%s' "$line" | grep -q "cmd_approve"; then
        printf '{"id":"srv-cmd","method":"item/commandExecution/requestApproval","params":{"itemId":"i1","command":"uname -a","cwd":"` + ws + `"}}\n'
        IFS= read -r a1
        echo "CMD_DECISION:$a1" >> "` + logFile + `"
        printf '{"id":"srv-perm","method":"item/permissions/requestApproval","params":{"itemId":"i2","cwd":"` + ws + `","reason":"net access","permissions":{"network":true}}}\n'
        IFS= read -r a2
        echo "PERM_DECISION:$a2" >> "` + logFile + `"
        printf '{"id":"srv-ui","method":"item/tool/requestUserInput","params":{"questions":[{"id":"q1","header":"Env","question":"Select env","options":[{"label":"prod","description":"Production"}]}]}}\n'
        IFS= read -r a3
        echo "UI_ANS:$a3" >> "` + logFile + `"
      elif printf '%s' "$line" | grep -q "file_outside"; then
        printf '{"id":"srv-fc","method":"item/fileChange/requestApproval","params":{"itemId":"f1","grantRoot":"` + outsideDir + `","reason":"write outside workspace"}}\n'
        IFS= read -r a1
        echo "FC_DECISION:$a1" >> "` + logFile + `"
      elif printf '%s' "$line" | grep -q "hang_turn"; then
        printf '{"id":"srv-hang","method":"item/commandExecution/requestApproval","params":{"itemId":"h1","command":"sleep 10"}}\n'
        while IFS= read -r extra; do
          echo "AFTER_HANG:$extra" >> "` + logFile + `"
          if printf '%s' "$extra" | grep -q '"method":"turn/interrupt"'; then
            printf '{"method":"turn/completed","params":{"threadId":"th-app-1","turn":{"id":"turn-1","status":"interrupted"}}}\n'
            break
          fi
        done
        continue
      fi
      printf '{"method":"item/started","params":{"threadId":"th-app-1","turnId":"turn-1","item":{"id":"i1","type":"commandExecution","command":"uname -a"}}}\n'
      printf '{"method":"item/agentMessage/delta","params":{"threadId":"th-app-1","turnId":"turn-1","itemId":"m1","delta":"hello "}}\n'
      printf '{"method":"item/agentMessage/delta","params":{"threadId":"th-app-1","turnId":"turn-1","itemId":"m1","delta":"app-server"}}\n'
      printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"th-app-1","turnId":"turn-1","tokenUsage":{"last":{"inputTokens":20,"cachedInputTokens":5,"outputTokens":7}}}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-app-1","turnId":"turn-1","turn":{"id":"turn-1","status":"completed"}}}\n'
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := NewCodexHarness()
	h.binary, h.appServerSupported = script, map[string]bool{script: true}
	defer h.Close()
	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "cx1", Workspace: ws, Model: "gpt-5.4", PermissionMode: config.PermissionModeAsk}, Prompt: "cmd_approve",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			if req.ToolName == "permissions" {
				return PermissionResponse{Decision: "allow_always"}, nil
			}
			return PermissionResponse{Decision: "allow_once"}, nil
		},
		OnQuestion: func(_ context.Context, req QuestionRequest) (QuestionResponse, error) {
			return QuestionResponse{Answers: map[string]any{"q1": "prod"}}, nil
		},
	})
	tbFailIf(t, err != nil, "Turn 1 error: %v", err)
	tbFailIf(t, res1.SessionID != "th-app-1" || res1.Text != "hello app-server", "unexpected Turn 1 result: %+v", res1)
	tbFailIf(t, res1.Usage.InputTokens != 20 || res1.Usage.OutputTokens != 7 || res1.Usage.CacheReadTokens != 5, "unexpected Turn 1 usage: %+v", res1.Usage)
	var promptedOutside bool
	res2, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "cx1", Workspace: ws, PermissionMode: "edit"}, SessionID: res1.SessionID, Prompt: "file_outside",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			promptedOutside = true
			return PermissionResponse{Decision: "reject"}, nil
		},
	})
	tbFailIf(t, err != nil, "Turn 2 error: %v", err)
	tbFailNowIf(t, !promptedOutside, "expected legacy edit mode (normalized to ask) file_change with outside grantRoot to prompt user")
	tbFailIf(t, res2.SessionID != "th-app-1", "unexpected Turn 2 session: %+v", res2)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx1", Workspace: ws, PermissionMode: config.PermissionModePlan}, SessionID: res1.SessionID, Prompt: "read only plan"})), "Turn 3 error: %v")
	pidRaw, _ := os.ReadFile(pidLog)
	if lines := strings.Split(strings.TrimSpace(string(pidRaw)), "\n"); len(lines) != 2 {
		t.Fatalf("expected 2 pooled codex app-servers (1 reused across ask->legacy edit, recycled on ->plan), got %d:\n%s", len(lines), pidRaw)
	}
	ctx, cancel := context.WithCancel(context.Background())
	permStarted := make(chan struct{})
	go func() {
		<-permStarted
		cancel()
	}()
	_, intErr := h.RunTurn(ctx, RunOptions{
		Bot: config.BotConfig{ID: "cx1", Workspace: ws, PermissionMode: config.PermissionModeAsk}, SessionID: res1.SessionID, Prompt: "hang_turn",
		OnPermission: func(pCtx context.Context, _ PermissionRequest) (PermissionResponse, error) {
			close(permStarted)
			<-pCtx.Done()
			return PermissionResponse{Decision: "cancelled"}, pCtx.Err()
		},
	})
	tbFailIf(t, intErr == nil || !strings.Contains(intErr.Error(), "interrupted"), "expected interrupted error, got %v", intErr)
	logRaw, _ := os.ReadFile(logFile)
	sLog := string(logRaw)
	for _, want := range []string{"INITIALIZED", `CMD_DECISION:{"id":"srv-cmd","jsonrpc":"2.0","result":{"decision":"accept"}}`, `"scope":"session"`, `"answers":{"q1":{"answers":["prod"]}}`, `FC_DECISION:{"id":"srv-fc","jsonrpc":"2.0","result":{"decision":"decline"}}`, `"approvalPolicy":"on-request"`, `"sandboxPolicy":{"type":"workspaceWrite"}`, `"approvalPolicy":"never"`, `"sandboxPolicy":{"type":"readOnly"}`, `"excludeTurns":true`, `"method":"turn/interrupt"`} {
		tbFailIf(t, !strings.Contains(sLog, want), "app-server log missing %q:\n%s", want, sLog)
	}
	tbFailIf(t, strings.Contains(sLog, `"approvalPolicy":"untrusted"`), "unexpected retired untrusted approvalPolicy in log:\n%s", sLog)
}
func TestCodexCompactPassthroughAndWindow(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	script, logFile := filepath.Join(dir, "mock-codex"), filepath.Join(dir, "app.log")
	body := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '{"id":%s,"result":{"thread":{"id":"th-c"}}}\n' "$id"
      ;;
    *'"method":"thread/compact/start"'*)
      echo "COMPACT:$line" >> "` + logFile + `"
      printf '{"id":%s,"result":{}}\n' "$id"
      printf '{"method":"turn/started","params":{"threadId":"other-thread","turn":{"id":"stale-turn","status":"inProgress"}}}\n'
      printf '{"method":"turn/started","params":{"threadId":"th-c","turn":{"id":"c-turn-1","status":"inProgress"}}}\n'
      printf '{"method":"item/started","params":{"threadId":"th-c","item":{"id":"cc1","type":"contextCompaction"}}}\n'
      printf '{"method":"item/completed","params":{"threadId":"th-c","item":{"id":"cc1","type":"contextCompaction"}}}\n'
      printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"other-thread","tokenUsage":{"modelContextWindow":999999,"total":{"inputTokens":999,"cachedInputTokens":0,"outputTokens":0}}}}\n'
      printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"th-c","tokenUsage":{"modelContextWindow":272000,"total":{"inputTokens":0,"cachedInputTokens":0,"outputTokens":0}}}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"other-thread","turn":{"id":"stale-turn","status":"failed","error":{"message":"wrong thread"}}}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-c","turn":{"id":"c-turn-1","status":"completed"}}}\n'
      ;;
    *'"method":"turn/start"'*)
      printf '{"id":%s,"result":{"turn":{"id":"t1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"item/completed","params":{"threadId":"th-c","item":{"id":"m1","type":"agentMessage","text":"done"}}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-c","turn":{"id":"t1","status":"completed"}}}\n'
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := NewCodexHarness()
	h.binary, h.appServerSupported = script, map[string]bool{script: true}
	defer h.Close()
	res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx", Workspace: ws}, Prompt: "/compact focus on the bugfix"}))(t, "compact error: %v")
	tbFailIf(t, res.Text != "Session context compacted.", "expected fallback compact text, got %q", res.Text)
	tbFailIf(t, res.Usage.ContextWindowTokens != 272000, "expected context window 272000, got %d", res.Usage.ContextWindowTokens)
	tbFailIf(t, res.Usage.ContextUsedTokens != 0, "expected no context used tokens from compact, got %d", res.Usage.ContextUsedTokens)
	logRaw, _ := os.ReadFile(logFile)
	sLog := string(logRaw)
	tbFailIf(t, !strings.Contains(sLog, `"method":"thread/compact/start"`), "compact log missing thread/compact/start:\n%s", sLog)
	res2 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx", Workspace: ws}, SessionID: res.SessionID, Prompt: "hello"}))(t, "post-compact turn error: %v")
	tbFailIf(t, res2.Text != "done", "unexpected post-compact text: %q", res2.Text)
}
func TestCodexCompactFailureAndInterruptUseTurnStartedID(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	t.Run("turn failed after contextCompaction item returns error", func(t *testing.T) {
		script := filepath.Join(dir, "mock-codex-fail")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '{"id":%s,"result":{"thread":{"id":"th-fail"}}}\n' "$id"
      ;;
    *'"method":"thread/compact/start"'*)
      printf '{"id":%s,"result":{}}\n' "$id"
      printf '{"method":"turn/started","params":{"threadId":"th-fail","turn":{"id":"c-fail-1","status":"inProgress"}}}\n'
      printf '{"method":"item/started","params":{"threadId":"th-fail","item":{"id":"cc1","type":"contextCompaction"}}}\n'
      printf '{"method":"item/completed","params":{"threadId":"th-fail","item":{"id":"cc1","type":"contextCompaction"}}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-fail","turn":{"id":"c-fail-1","status":"failed","error":{"message":"compact provider rejected"}}}}\n'
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewCodexHarness()
		h.binary, h.appServerSupported = script, map[string]bool{script: true}
		defer h.Close()
		_, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-fail", Workspace: ws}, Prompt: "/compact"})
		tbFailIf(t, err == nil || !strings.Contains(err.Error(), "compact provider rejected"), "expected compact failure error, got %v", err)
	})
	t.Run("ctx cancel during compact sends turn/interrupt with turn/started id", func(t *testing.T) {
		logFile, readyFile, script := filepath.Join(dir, "interrupt.log"), filepath.Join(dir, "compact-started"), filepath.Join(dir, "mock-codex-int")
		body := `#!/bin/sh
while IFS= read -r line; do
  echo "$line" >> "` + logFile + `"
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '{"id":%s,"result":{"thread":{"id":"th-int"}}}\n' "$id"
      ;;
    *'"method":"thread/compact/start"'*)
      printf '{"id":%s,"result":{}}\n' "$id"
      printf '{"method":"turn/started","params":{"threadId":"th-int","turn":{"id":"c-int-99","status":"inProgress"}}}\n'
      : > "` + readyFile + `"
      ;;
    *'"method":"turn/interrupt"'*)
      printf '{"id":%s,"result":{}}\n' "$id"
      printf '{"method":"turn/completed","params":{"threadId":"th-int","turn":{"id":"c-int-99","status":"interrupted"}}}\n'
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewCodexHarness()
		h.binary, h.appServerSupported = script, map[string]bool{script: true}
		defer h.Close()
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(readyFile); err == nil {
					time.Sleep(40 * time.Millisecond)
					cancel()
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			cancel()
		}()
		_, err := h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "cx-int", Workspace: ws}, Prompt: "/compact"})
		tbFailIf(t, err == nil || !strings.Contains(err.Error(), "interrupted"), "expected interrupted error, got %v", err)
		if raw, _ := os.ReadFile(logFile); !strings.Contains(string(raw), `"method":"turn/interrupt"`) || !strings.Contains(string(raw), `"turnId":"c-int-99"`) {
			t.Fatalf("expected turn/interrupt with turn/started turnId c-int-99, got:\n%s", raw)
		}
	})
}
func TestCodexCompactRequiresAppServer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	script := filepath.Join(dir, "mock-codex")
	body := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  exit 1
fi
exit 0
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := NewCodexHarness()
	h.binary, h.appServerSupported = script, map[string]bool{script: false}
	defer h.Close()
	_, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx", Workspace: dir}, Prompt: "/compact"})
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), "requires codex app-server mode"), "expected requires app-server error, got %v", err)
}
func TestCodexExecFallbackModes(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	argsLog, script := filepath.Join(dir, "args.log"), filepath.Join(dir, "old-codex")
	body := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "unknown subcommand" >&2
  exit 2
fi
echo "$*" >> "` + argsLog + `"
cat >/dev/null
echo '{"type":"thread.started","thread_id":"th-old"}'
echo '{"type":"item.completed","item":{"id":"m1","type":"agent_message","text":"exec ok"}}'
echo '{"type":"turn.completed"}'
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := NewCodexHarness()
	h.binary = script
	defer h.Close()
	for _, mode := range []string{config.PermissionModeAuto, "edit", config.PermissionModeAsk, config.PermissionModePlan} {
		if _, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-old", Workspace: dir, PermissionMode: mode}, Prompt: "hi"}); err != nil {
			t.Fatalf("mode %s fallback failed: %v", mode, err)
		}
	}
	raw, _ := os.ReadFile(argsLog)
	s := string(raw)
	for _, want := range []string{"exec --json --sandbox workspace-write -", "exec --json --sandbox read-only -"} {
		tbFailIf(t, !strings.Contains(s, want), "exec fallback args missing %q:\n%s", want, s)
	}
	tbFailIf(t, strings.Contains(s, "--full-auto"), "unexpected removed --full-auto flag:\n%s", s)
	tbFailIf(t, strings.Contains(s, "--approve-for-me"), "unexpected legacy --approve-for-me flag:\n%s", s)
	if count := strings.Count(s, "exec --json --sandbox workspace-write -"); count != 3 {
		t.Fatalf("expected auto, legacy edit, and ask to all emit workspace-write (count=3), got %d:\n%s", count, s)
	}
}
func TestCodexAppServerFailClosedWithoutActiveTurn(t *testing.T) {
	t.Parallel()
	var out nopWriteCloser
	p := &codexAppProc{lineProc: &lineProc{stdin: &out, done: make(chan struct{})}}
	p.handleServerRequest(rpcMessage{ID: json.RawMessage(`"cmd-before"`), Method: "item/commandExecution/requestApproval", Params: json.RawMessage(`{"itemId":"i1","command":"rm -rf /tmp/x"}`)})
	tbLazyF(t, !strings.Contains(out.String(), `"decision":"decline"`) || strings.Contains(out.String(), `"accept"`), "expected decline before setTurn, got: %s", func() []any { return []any{out.String()} })
	out.Reset()
	p.setTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-fc", PermissionMode: config.PermissionModeAuto}})
	p.clearTurn()
	p.handleServerRequest(rpcMessage{ID: json.RawMessage(`"fc-after"`), Method: "item/fileChange/requestApproval", Params: json.RawMessage(`{"itemId":"f1","reason":"write"}`)})
	p.handleServerRequest(rpcMessage{ID: json.RawMessage(`"perm-after"`), Method: "item/permissions/requestApproval", Params: json.RawMessage(`{"itemId":"p1","permissions":{"network":true}}`)})
	p.handleServerRequest(rpcMessage{ID: json.RawMessage(`"ui-after"`), Method: "item/tool/requestUserInput", Params: json.RawMessage(`{"questions":[{"id":"q1","question":"Name?"}]}`)})
	got := out.String()
	tbFailIf(t, !strings.Contains(got, `"decision":"decline"`) || strings.Contains(got, `"accept"`), "expected decline after clearTurn, got: %s", got)
	tbFailIf(t, !strings.Contains(got, `"permissions":{}`), "expected empty permissions grant after clearTurn, got: %s", got)
	tbFailIf(t, !strings.Contains(got, `"answers":{}`), "expected empty answers for user input after clearTurn, got: %s", got)
}
func TestCodexTransientCancelAndTimeoutDoNotPoisonAppServerCache(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	t.Run("initialize ctx cancel does not cache false or fall back to exec", func(t *testing.T) {
		dir := t.TempDir()
		execMarker, initStarted, attemptFile, script := filepath.Join(dir, "exec-called"), filepath.Join(dir, "init-started"), filepath.Join(dir, "attempt"), filepath.Join(dir, "mock-codex-cancel")
		body := `#!/bin/sh
if [ "$1" = "exec" ]; then
  : > "` + execMarker + `"
  exit 1
fi
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
n=0
if [ -f "` + attemptFile + `" ]; then n=$(cat "` + attemptFile + `"); fi
n=$((n + 1))
echo "$n" > "` + attemptFile + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      if [ "$n" = "1" ]; then
        : > "` + initStarted + `"
        sleep 30
      fi
      printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '{"id":%s,"result":{"thread":{"id":"th-ok"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      printf '{"id":%s,"result":{"turn":{"id":"t1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"item/agentMessage/delta","params":{"delta":"app-server ok"}}\n'
      printf '{"method":"turn/completed","params":{"turn":{"id":"t1","status":"completed"}}}\n'
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewCodexHarness()
		h.binary = script
		defer h.Close()
		ctx1, cancel1 := context.WithCancel(context.Background())
		go func() {
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(initStarted); err == nil {
					cancel1()
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			cancel1()
		}()
		_, err1 := h.RunTurn(ctx1, RunOptions{Bot: config.BotConfig{ID: "cx-c", Workspace: dir, PermissionMode: config.PermissionModeAsk}, Prompt: "hi"})
		tbFailIf(t, err1 == nil || !strings.Contains(err1.Error(), "interrupted"), "expected interrupted error on cancelled initialize, got %v", err1)
		if _, err := os.Stat(execMarker); !os.IsNotExist(err) {
			t.Fatal("cancelled app-server initialize must never fall back to codex exec")
		}
		h.probeMu.Lock()
		cachedVal, cached := h.appServerSupported[script]
		h.probeMu.Unlock()
		tbFailNowIf(t, cached && !cachedVal, "cancelled app-server initialize poisoned appServerSupported cache with false")
		res2, err2 := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-c", Workspace: dir, PermissionMode: config.PermissionModeAsk}, Prompt: "second"})
		tbFailIf(t, err2 != nil || res2.Text != "app-server ok", "expected Turn 2 to still use app-server, got res=%+v err=%v", res2, err2)
	})
	t.Run("initialize timeout and probe timeout do not poison cache", func(t *testing.T) {
		dir := t.TempDir()
		execMarker, script := filepath.Join(dir, "exec-called"), filepath.Join(dir, "mock-codex-slow")
		body := `#!/bin/sh
if [ "$1" = "exec" ]; then
  : > "` + execMarker + `"
  exit 1
fi
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  sleep 2
  exit 0
fi
# Hang initialize until initTimeout expires.
sleep 30
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewCodexHarness()
		h.binary, h.probeTimeout, h.initTimeout = script, 80*time.Millisecond, 100*time.Millisecond
		defer h.Close()
		_, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-to", Workspace: dir, PermissionMode: config.PermissionModeAsk}, Prompt: "hi"})
		tbFailNowIf(t, err == nil, "expected timeout error from slow initialize")
		if _, statErr := os.Stat(execMarker); !os.IsNotExist(statErr) {
			t.Fatal("initialize/probe timeout must never fall back to non-interactive codex exec")
		}
		h.probeMu.Lock()
		cachedVal, cached := h.appServerSupported[script]
		h.probeMu.Unlock()
		tbFailNowIf(t, cached && !cachedVal, "transient probe/init timeout poisoned appServerSupported cache with false")
	})
}
func TestCodexTransientErrorRecoveryAndInterruptedUsageBaseline(t *testing.T) {
	t.Parallel()
	t.Run("app-server recovers after transient error and updates usage baseline on interrupted turn", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		script := filepath.Join(dir, "mock-codex-p1-10")
		body := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"thread/start"'*|*'"method":"thread/resume"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"thread":{"id":"thr-p1-10","model":"gpt-5.4","modelProvider":"openai"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      if printf '%s' "$line" | grep -q "case_retry_recover"; then
        printf '{"jsonrpc":"2.0","id":%s,"result":{"turn":{"id":"turn-1"}}}\n' "$id"
        printf '{"jsonrpc":"2.0","method":"error","params":{"message":"Reconnecting... 1/5","willRetry":true}}\n'
        printf '{"jsonrpc":"2.0","method":"error","params":{"message":"transient upstream blip"}}\n'
        printf '{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"delta":"recovered answer"}}\n'
        printf '{"jsonrpc":"2.0","method":"thread/tokenUsage/updated","params":{"tokenUsage":{"last":{"inputTokens":100,"outputTokens":20,"cachedInputTokens":50},"total":{"inputTokens":100,"outputTokens":20,"cachedInputTokens":50}}}}\n'
        printf '{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"id":"turn-1","status":"completed"}}}\n'
      elif printf '%s' "$line" | grep -q "case_interrupted"; then
        printf '{"jsonrpc":"2.0","id":%s,"result":{"turn":{"id":"turn-2"}}}\n' "$id"
        printf '{"jsonrpc":"2.0","method":"thread/tokenUsage/updated","params":{"tokenUsage":{"last":{"inputTokens":400,"outputTokens":80,"cachedInputTokens":150},"total":{"inputTokens":500,"outputTokens":100,"cachedInputTokens":200}}}}\n'
        printf '{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"id":"turn-2","status":"interrupted"}}}\n'
      else
        printf '{"jsonrpc":"2.0","id":%s,"result":{"turn":{"id":"turn-3"}}}\n' "$id"
        printf '{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"delta":"turn 3 ok"}}\n'
        printf '{"jsonrpc":"2.0","method":"thread/tokenUsage/updated","params":{"tokenUsage":{"last":{"inputTokens":200,"outputTokens":50,"cachedInputTokens":50},"total":{"inputTokens":700,"outputTokens":150,"cachedInputTokens":250}}}}\n'
        printf '{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"id":"turn-3","status":"completed"}}}\n'
      fi
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewCodexHarness()
		h.binary = script
		defer h.Close()
		bot := config.BotConfig{ID: "cx-p1-10", Workspace: dir, PermissionMode: config.PermissionModeAuto}
		res1, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "case_retry_recover"})
		tbFailIf(t, err != nil, "Turn 1 after transient retry errors failed: %v", err)
		tbFailIf(t, res1.Text != "recovered answer" || res1.Usage.InputTokens != 100 || res1.Usage.OutputTokens != 20, "unexpected Turn 1 result: %+v", res1)
		if _, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "case_interrupted"}); err == nil || !strings.Contains(err.Error(), "interrupted") {
			t.Fatalf("Turn 2 expected interrupted error, got %v", err)
		}
		res3 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "case_after_interrupt"}))(t, "Turn 3 failed: %v")
		tbFailIf(t, res3.Usage.InputTokens != 200 || res3.Usage.OutputTokens != 50 || res3.Usage.CacheReadTokens != 50, "Turn 3 double-charged interrupted turn tokens: got %+v, want in=200 out=50 cached=50", res3.Usage)
	})
	t.Run("exec fallback recovers after transient retry error", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		script := filepath.Join(dir, "mock-codex-exec-retry")
		body := `#!/bin/sh
if [ "$1" = "app-server" ]; then
  exit 1
fi
cat >/dev/null
printf '{"type":"thread.started","thread_id":"thr-exec-1"}\n'
printf '{"type":"error","message":"Reconnecting... 1/5","willRetry":true}\n'
printf '{"type":"error","message":"temporary glitch"}\n'
printf '{"type":"item.completed","item":{"id":"i1","type":"agent_message","text":"exec recovered"}}\n'
printf '{"type":"turn.completed","usage":{"input_tokens":40,"output_tokens":10,"cached_input_tokens":5}}\n'
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewCodexHarness()
		h.binary = script
		defer h.Close()
		res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-exec-r", Workspace: dir, PermissionMode: config.PermissionModeAuto}, Prompt: "hi"}))(t, "exec turn after transient retry error failed: %v")
		tbFailIf(t, res.Text != "exec recovered" || res.Usage.InputTokens != 40 || res.Usage.OutputTokens != 10, "unexpected exec recovery result: %+v", res)
	})
}
func TestCodexTransientInitializeDoesNotPoisonAndDuplicateUsageNotInflated(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	failOnce := filepath.Join(dir, "fail-once")
	tbMust(t, os.WriteFile(failOnce, []byte("1"), 0o644))
	script := filepath.Join(dir, "fake-codex-p2.sh")
	body := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
if [ "$1" = "app-server" ]; then
  while IFS= read -r line; do
    id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
    case "$line" in
      *'"method":"initialize"'*)
        if [ -f "` + failOnce + `" ]; then
          rm -f "` + failOnce + `"
          printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"temporary busy"}}\n' "$id"
          exit 1
        fi
        printf '{"jsonrpc":"2.0","id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
        ;;
      *'"method":"thread/start"'*)
        printf '{"jsonrpc":"2.0","id":%s,"result":{"thread":{"id":"th-p2"}}}\n' "$id"
        ;;
      *'"method":"turn/start"'*)
        printf '{"jsonrpc":"2.0","id":%s,"result":{"turn":{"id":"tu-p2"}}}\n' "$id"
        printf '{"method":"item/agentMessage/delta","params":{"delta":"ok"}}\n'
        printf '{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"total":{"inputTokens":100,"cachedInputTokens":20,"outputTokens":30},"last":{"inputTokens":100,"cachedInputTokens":20,"outputTokens":30}}}}\n'
        printf '{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"total":{"inputTokens":100,"cachedInputTokens":20,"outputTokens":30},"last":{"inputTokens":100,"cachedInputTokens":20,"outputTokens":30}}}}\n'
        printf '{"method":"turn/completed","params":{"turn":{"status":"completed"}}}\n'
        ;;
    esac
  done
  exit 0
fi
echo "EXEC_SHOULD_NOT_RUN" >&2
exit 1
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := NewCodexHarness()
	h.binary = script
	defer h.Close()
	tbFailNowIf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-p2", Workspace: dir, PermissionMode: config.PermissionModeAuto}, Prompt: "first"})) == nil, "expected first turn to fail on transient initialize error")
	if ok, supErr := h.supportsAppServer(context.Background(), script); !ok || supErr != nil {
		t.Fatalf("transient initialize error poisoned appServerSupported=false: ok=%v err=%v", ok, supErr)
	}
	res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-p2", Workspace: dir, PermissionMode: config.PermissionModeAuto}, Prompt: "second"}))(t, "second turn failed: %v")
	tbFailIf(t, res.Text != "ok", "res.Text = %q, want ok", res.Text)
	tbFailIf(t, res.Usage.Steps != 1, "duplicate tokenUsage notification inflated Steps=%d, want 1 (usage=%+v)", res.Usage.Steps, res.Usage)
	tbFailIf(t, res.Usage.InputTokens != 100 || res.Usage.OutputTokens != 30, "duplicate tokenUsage inflated tokens: %+v", res.Usage)
}
func TestCodexAppServerPoolRecyclesOnEnvAndPermissionChange(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog, envLog, script := filepath.Join(dir, "pids.log"), filepath.Join(dir, "env.log"), filepath.Join(dir, "mock-codex-pool")
	body := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
echo "$$" >> "` + pidLog + `"
echo "TOK=$PEBBLE_API_TOKEN ROLE=$PEBBLE_MCP_ROLE CUSTOM=$BOT_CUSTOM" >> "` + envLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*|*'"method":"thread/resume"'*)
      printf '{"id":%s,"result":{"thread":{"id":"th-pool-1"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      printf '{"id":%s,"result":{"turn":{"id":"t1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"item/agentMessage/delta","params":{"threadId":"th-pool-1","delta":"ok"}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-pool-1","turn":{"id":"t1","status":"completed"}}}\n'
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := NewCodexHarness()
	h.binary, h.appServerSupported = script, map[string]bool{script: true}
	defer h.Close()
	bot := config.BotConfig{ID: "cx-pool", Workspace: dir, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"BOT_CUSTOM": "v1"}}
	res1 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "turn 1", ExtraEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1", "PEBBLE_HOP": "0"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1"}}))(t, "turn 1: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "turn 2 same pool", ExtraEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1", "PEBBLE_HOP": "2"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1"}})), "turn 2: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "turn 3 rotated token", ExtraEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2"}})), "turn 3: %v")
	botAsk := bot
	botAsk.PermissionMode = config.PermissionModeAsk
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: botAsk, SessionID: res1.SessionID, Prompt: "turn 4 ask mode", ExtraEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2"}})), "turn 4: %v")
	botEnv2 := botAsk
	botEnv2.Env = map[string]string{"BOT_CUSTOM": "v2"}
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: botEnv2, SessionID: res1.SessionID, Prompt: "turn 5 env v2", ExtraEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2"}})), "turn 5: %v")
	pidRaw, _ := os.ReadFile(pidLog)
	pids := strings.Split(strings.TrimSpace(string(pidRaw)), "\n")
	tbFailIf(t, len(pids) != 4, "expected 4 codex app-server starts (reuse on PEBBLE_HOP, recycle on token/perm/env), got %d:\n%s", len(pids), pidRaw)
	envRaw, _ := os.ReadFile(envLog)
	tbFailIf(t, !strings.Contains(string(envRaw), "TOK=tok-2") || !strings.Contains(string(envRaw), "CUSTOM=v2"), "recycled codex app-server missing updated env:\n%s", envRaw)
}
func TestCodexSystemPromptAppendAndPlatformInstructions(t *testing.T) {
	t.Parallel()
	t.Run("app-server injects SystemPromptAppend on Turn 1 only and honors PlatformInstructionsPath fallback", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		platPath := filepath.Join(dir, "PEBBLE.md")
		tbMust(t, os.WriteFile(platPath, []byte("# Main Platform Guide\n"), 0o644))
		promptLog, script := filepath.Join(dir, "prompts.log"), filepath.Join(dir, "mock-codex-inst")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '{"id":%s,"result":{"thread":{"id":"th-inst-1"}}}\n' "$id"
      ;;
    *'"method":"thread/resume"'*)
      printf '{"id":%s,"result":{"thread":{"id":"th-inst-1"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      printf '%s\n' "$line" >> "` + promptLog + `"
      printf '{"id":%s,"result":{"turn":{"id":"t1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"item/agentMessage/delta","params":{"threadId":"th-inst-1","delta":"ok"}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-inst-1","turn":{"id":"t1","status":"completed"}}}\n'
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewCodexHarness()
		h.binary, h.appServerSupported = script, map[string]bool{script: true}
		defer h.Close()
		bot := config.BotConfig{ID: "cx-inst", Workspace: dir, PermissionMode: config.PermissionModeAuto}
		res1 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "worker turn 1", SystemPromptAppend: "# Pebble Sub-bot Worker Guide", PlatformInstructionsPath: platPath}))(t, "turn 1: %v")
		tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "worker turn 2", SystemPromptAppend: "# Pebble Sub-bot Worker Guide", PlatformInstructionsPath: platPath})), "turn 2: %v")
		tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "main turn 1", PlatformInstructionsPath: platPath})), "main turn 1: %v")
		tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "text only turn", TextOnly: true, SystemPromptAppend: "MUST_NOT_INJECT", PlatformInstructionsPath: platPath})), "text only turn: %v")
		tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "cu turn", Ephemeral: true, PlatformInstructionsPath: platPath, MCPEnv: map[string]string{"PEBBLE_MCP_ROLE": "computer_use"}})), "computer_use turn: %v")
		raw := tbVal(os.ReadFile(promptLog))(t)
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		tbFailIf(t, len(lines) != 5, "expected 5 turn/start lines, got %d:\n%s", len(lines), raw)
		tbLazyF(t, !strings.Contains(lines[0], "[Pebble Platform Instructions]") || !strings.Contains(lines[0], "# Pebble Sub-bot Worker Guide") || strings.Contains(lines[0], "Main Platform Guide"), "turn 1 should inject SystemPromptAppend only:\n%s", func() []any { return []any{lines[0]} })
		tbLazyF(t, strings.Contains(lines[1], "[Pebble Platform Instructions]"), "turn 2 must not duplicate instructions:\n%s", func() []any { return []any{lines[1]} })
		tbLazyF(t, !strings.Contains(lines[2], "[Pebble Platform Instructions]") || !strings.Contains(lines[2], "# Main Platform Guide"), "main turn 1 missing PlatformInstructionsPath fallback:\n%s", func() []any { return []any{lines[2]} })
		tbLazyF(t, strings.Contains(lines[3], "MUST_NOT_INJECT") || strings.Contains(lines[3], "Main Platform Guide"), "TextOnly turn leaked instructions:\n%s", func() []any { return []any{lines[3]} })
		tbLazyF(t, strings.Contains(lines[4], "Main Platform Guide"), "computer_use turn leaked PlatformInstructionsPath:\n%s", func() []any { return []any{lines[4]} })
	})
	t.Run("exec fallback injects on fresh/ephemeral turns only", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		stdinLog, script := filepath.Join(dir, "stdin.log"), filepath.Join(dir, "mock-codex-exec-inst")
		body := `#!/bin/sh
echo "===TURN===" >> "` + stdinLog + `"
cat >> "` + stdinLog + `"
echo "" >> "` + stdinLog + `"
echo '{"type":"thread.started","thread_id":"th-exec-inst"}'
echo '{"type":"item.completed","item":{"id":"m1","type":"agent_message","text":"ok"}}'
echo '{"type":"turn.completed"}'
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h, bot := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: false}}, config.BotConfig{ID: "cx-ex", Workspace: dir}
		res1 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "exec fresh", SystemPromptAppend: "# Subtask Exec Guide"}))(t, "exec turn 1: %v")
		tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "exec resumed", SystemPromptAppend: "# Subtask Exec Guide"})), "exec turn 2: %v")
		raw := tbVal(os.ReadFile(stdinLog))(t)
		sections := strings.Split(string(raw), "===TURN===")
		tbFailIf(t, len(sections) != 3, "expected 2 exec turns, got:\n%s", raw)
		tbLazyF(t, !strings.Contains(sections[1], "[Pebble Platform Instructions]") || !strings.Contains(sections[1], "# Subtask Exec Guide"), "exec turn 1 missing SystemPromptAppend:\n%s", func() []any { return []any{sections[1]} })
		tbLazyF(t, strings.Contains(sections[2], "[Pebble Platform Instructions]"), "exec resumed turn 2 duplicated instructions:\n%s", func() []any { return []any{sections[2]} })
	})
}

func TestCodexAppServerNoAddDirAndSandboxPolicyRoots(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	ws, ro1, ro2 := filepath.Join(dir, "ws"), filepath.Join(dir, "ro1"), filepath.Join(dir, "ro2")
	for _, d := range []string{ws, ro1, ro2} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	argsLog, rpcLog, script := filepath.Join(dir, "args.log"), filepath.Join(dir, "rpc.log"), filepath.Join(dir, "mock-codex-roots")
	body := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
for arg in "$@"; do
  if [ "$arg" = "--add-dir" ]; then
    echo "error: unexpected argument '--add-dir' found" >&2
    exit 2
  fi
done
echo "$*" >> "` + argsLog + `"
while IFS= read -r line; do
  printf '%s\n' "$line" >> "` + rpcLog + `"
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"serverInfo":{"name":"codex","version":"0.162.0"}}}\n' "$id"
      ;;
    *'"method":"thread/start"'*|*'"method":"thread/resume"'*)
      printf '{"id":%s,"result":{"thread":{"id":"th-roots-1"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      printf '{"id":%s,"result":{"turn":{"id":"t1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"item/agentMessage/delta","params":{"threadId":"th-roots-1","delta":"ok"}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-roots-1","turn":{"id":"t1","status":"completed"}}}\n'
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := NewCodexHarness()
	h.binary, h.appServerSupported = script, map[string]bool{script: true}
	defer h.Close()

	// Ask mode -> workspaceWrite with writableRoots
	res1 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:           config.BotConfig{ID: "cx-r", Workspace: ws, PermissionMode: config.PermissionModeAsk},
		ReadOnlyPaths: []string{ro1, ro2},
		Prompt:        "turn ask",
	}))(t, "ask turn error: %v")
	// Plan mode -> readOnly with readOnlyAccess.readableRoots + thread/resume excludeTurns:true
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{
		Bot:           config.BotConfig{ID: "cx-r", Workspace: ws, PermissionMode: config.PermissionModePlan},
		SessionID:     res1.SessionID,
		ReadOnlyPaths: []string{ro1},
		Prompt:        "turn plan",
	})), "plan turn error: %v")

	argsRaw, _ := os.ReadFile(argsLog)
	tbFailIf(t, strings.Contains(string(argsRaw), "--add-dir"), "app-server argv must not pass --add-dir:\n%s", argsRaw)

	rpcRaw, _ := os.ReadFile(rpcLog)
	rpcStr := string(rpcRaw)
	tbFailIf(t, !strings.Contains(rpcStr, `"writableRoots":[`), "workspaceWrite turn/start missing writableRoots:\n%s", rpcStr)
	tbFailIf(t, !strings.Contains(rpcStr, `"readOnlyAccess":{"readableRoots":[`), "readOnly turn/start missing readOnlyAccess.readableRoots:\n%s", rpcStr)
	tbFailIf(t, !strings.Contains(rpcStr, `"excludeTurns":true`), "thread/resume missing excludeTurns:true:\n%s", rpcStr)
}

func TestCodexModelsAndDisplayNames(t *testing.T) {
	t.Parallel()

	t.Run("static fallback when app-server unavailable", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		script := filepath.Join(t.TempDir(), "codex-no-appserver")
		tbMust(t, os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o755))
		h := NewCodexHarness()
		h.binary, h.appServerSupported = script, map[string]bool{script: false}
		models, err := h.Models(context.Background())
		tbFailIf(t, err != nil, "Models() error: %v", err)
		want := []string{"gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.1-sol", "gpt-5.4", "o3"}
		tbFailIf(t, len(models) != len(want), "Models() = %v, want %v", models, want)
		for i, w := range want {
			tbFailIf(t, models[i] != w, "Models()[%d] = %q, want %q", i, models[i], w)
		}
		names := h.ModelDisplayNames(context.Background())
		tbFailIf(t, names["gpt-6.3-astra"] != "GPT-6.3 Astra", "displayName = %q", names["gpt-6.3-astra"])
		tbFailIf(t, names["gpt-6.2-sol"] != "GPT-6.2 Sol", "displayName = %q", names["gpt-6.2-sol"])
		tbFailIf(t, names["gpt-6.1-sol"] != "GPT-6.1 Sol", "displayName = %q", names["gpt-6.1-sol"])
	})

	t.Run("dynamic model/list RPC with TTL cache", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		callLog, script := filepath.Join(dir, "calls.log"), filepath.Join(dir, "mock-codex-models")
		body := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
echo "SPAWN" >> "` + callLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"serverInfo":{"name":"codex","version":"0.162.0"}}}\n' "$id"
      ;;
    *'"method":"model/list"'*)
      printf '{"id":%s,"result":{"data":[{"id":"gpt-6.3-astra","model":"gpt-6.3-astra","displayName":"GPT-6.3 Astra","hidden":false},{"id":"secret-hidden","model":"secret-hidden","displayName":"Hidden","hidden":true},{"id":"gpt-6.2-sol","model":"gpt-6.2-sol","displayName":"GPT-6.2 Sol","hidden":false}]}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewCodexHarness()
		h.binary, h.appServerSupported = script, map[string]bool{script: true}
		m1, err := h.Models(context.Background())
		tbFailIf(t, err != nil, "first Models() error: %v", err)
		tbFailIf(t, len(m1) != 2 || m1[0] != "gpt-6.3-astra" || m1[1] != "gpt-6.2-sol", "unexpected models: %v", m1)
		m2, err := h.Models(context.Background())
		tbFailIf(t, err != nil, "second Models() error: %v", err)
		tbFailIf(t, len(m2) != 2 || m2[0] != "gpt-6.3-astra", "unexpected cached models: %v", m2)
		rawCalls, _ := os.ReadFile(callLog)
		lines := strings.Split(strings.TrimSpace(string(rawCalls)), "\n")
		tbFailIf(t, len(lines) != 1, "expected 1 spawn due to TTL cache, got %d", len(lines))
		names := h.ModelDisplayNames(context.Background())
		tbFailIf(t, names["gpt-6.3-astra"] != "GPT-6.3 Astra", "missing displayName: %+v", names)
	})

	t.Run("RPC failure falls back without poisoning cache", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		script := filepath.Join(dir, "mock-codex-models-fail")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"serverInfo":{"name":"codex","version":"0.162.0"}}}\n' "$id"
      ;;
    *'"method":"model/list"'*)
      printf '{"id":%s,"error":{"code":-32601,"message":"not supported"}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewCodexHarness()
		h.binary, h.appServerSupported = script, map[string]bool{script: true}
		models, err := h.Models(context.Background())
		tbFailIf(t, err != nil, "Models() should fall back without error, got %v", err)
		tbFailIf(t, len(models) != len(codexFallbackModels) || models[0] != "gpt-6.3-astra", "unexpected fallback models: %v", models)
		_, cached := h.modelsCache.peek()
		tbFailIf(t, cached, "failed model/list must not poison modelsCache")
	})
}

func TestCodexAppServerMCPElicitationRequest(t *testing.T) {
	t.Parallel()

	t.Run("declines cleanly when non-interactive or no active turn", func(t *testing.T) {
		t.Parallel()
		var out nopWriteCloser
		p := &codexAppProc{lineProc: &lineProc{stdin: &out, done: make(chan struct{})}}
		p.handleServerRequest(rpcMessage{
			ID:     json.RawMessage(`"elicit-1"`),
			Method: "mcpServer/elicitation/request",
			Params: json.RawMessage(`{"serverName":"github","threadId":"th-1","mode":"form","message":"Enter token","requestedSchema":{"type":"object","properties":{"token":{"type":"string"}},"required":["token"]}}`),
		})
		got := out.String()
		tbFailIf(t, !strings.Contains(got, `"action":"decline"`) || !strings.Contains(got, `"content":null`), "expected decline with null content, got: %s", got)
	})

	t.Run("routes form elicitation to OnQuestion with type coercion", func(t *testing.T) {
		t.Parallel()
		var out nopWriteCloser
		p := &codexAppProc{lineProc: &lineProc{stdin: &out, done: make(chan struct{})}}
		var captured QuestionRequest
		p.setTurn(context.Background(), RunOptions{
			Bot: config.BotConfig{ID: "cx-elicit"},
			OnQuestion: func(_ context.Context, req QuestionRequest) (QuestionResponse, error) {
				captured = req
				return QuestionResponse{Answers: map[string]any{"confirm": "true", "count": "3", "name": "pebble"}}, nil
			},
		})
		defer p.clearTurn()
		p.handleServerRequest(rpcMessage{
			ID:     json.RawMessage(`"elicit-form"`),
			Method: "mcpServer/elicitation/request",
			Params: json.RawMessage(`{"serverName":"deploy-mcp","threadId":"th-1","mode":"form","message":"Confirm deploy","requestedSchema":{"type":"object","properties":{"confirm":{"type":"boolean","title":"Confirm"},"count":{"type":"integer","title":"Replicas"},"name":{"type":"string","title":"Service"}},"required":["name"]}}`),
		})
		tbFailIf(t, captured.Title != "deploy-mcp" || len(captured.Fields) != 3, "unexpected QuestionRequest: %+v", captured)
		var resp struct {
			ID     string `json:"id"`
			Result struct {
				Action  string         `json:"action"`
				Content map[string]any `json:"content"`
			} `json:"result"`
		}
		tbFailIf(t, json.Unmarshal([]byte(strings.TrimSpace(out.String())), &resp) != nil, "invalid JSON reply: %s", out.String())
		tbFailIf(t, resp.Result.Action != "accept", "action = %q, want accept", resp.Result.Action)
		tbFailIf(t, resp.Result.Content["confirm"] != true, "confirm = %#v, want true", resp.Result.Content["confirm"])
		tbFailIf(t, resp.Result.Content["count"] != float64(3), "count = %#v, want 3", resp.Result.Content["count"])
		tbFailIf(t, resp.Result.Content["name"] != "pebble", "name = %#v, want pebble", resp.Result.Content["name"])
	})

	t.Run("routes url elicitation to OnQuestion", func(t *testing.T) {
		t.Parallel()
		var out nopWriteCloser
		p := &codexAppProc{lineProc: &lineProc{stdin: &out, done: make(chan struct{})}}
		p.setTurn(context.Background(), RunOptions{
			Bot: config.BotConfig{ID: "cx-elicit-url"},
			OnQuestion: func(_ context.Context, req QuestionRequest) (QuestionResponse, error) {
				tbFailIf(t, len(req.Fields) != 1 || !strings.Contains(req.Fields[0].Description, "https://auth.example.com"), "unexpected url field: %+v", req.Fields)
				return QuestionResponse{Answers: map[string]any{"action": "accept"}}, nil
			},
		})
		defer p.clearTurn()
		p.handleServerRequest(rpcMessage{
			ID:     json.RawMessage(`"elicit-url"`),
			Method: "mcpServer/elicitation/request",
			Params: json.RawMessage(`{"serverName":"oauth-mcp","threadId":"th-1","mode":"url","elicitationId":"e1","message":"Sign in","url":"https://auth.example.com/login"}`),
		})
		got := out.String()
		tbFailIf(t, !strings.Contains(got, `"action":"accept"`) || !strings.Contains(got, `"content":null`), "expected url accept with null content, got: %s", got)
	})
}


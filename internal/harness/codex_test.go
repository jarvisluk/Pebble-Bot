package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/config"
)

func TestCodexHarnessRunTurn(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "mock-codex")
	argsLog := filepath.Join(dir, "args.txt")
	body := `#!/bin/sh
echo "$*" >> "` + argsLog + `"
cat >/dev/null
echo '{"type":"thread.started","thread_id":"th-123"}'
echo '{"type":"item.completed","item":{"id":"i1","type":"command_execution","command":"ls"}}'
echo '{"type":"item.updated","item":{"id":"i2","type":"agent_message","text":"hello "}}'
echo '{"type":"item.completed","item":{"id":"i2","type":"agent_message","text":"hello codex"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":5,"cached_input_tokens":2}}'
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: false}}
	var streamed strings.Builder
	var tools []string
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "b1", Workspace: dir, Model: "gpt-5.4"},
		Prompt:    "ping",
		SessionID: "th-prev",
		OnText:    func(c string) { streamed.WriteString(c) },
		OnToolUse: func(n string) { tools = append(tools, n) },
	})
	if err != nil {
		t.Fatalf("RunTurn error: %v", err)
	}
	if res.SessionID != "th-123" {
		t.Fatalf("SessionID = %q, want th-123", res.SessionID)
	}
	if res.Text != "hello codex" {
		t.Fatalf("Text = %q, want 'hello codex'", res.Text)
	}
	if streamed.String() != "hello codex" {
		t.Fatalf("streamed = %q, want 'hello codex'", streamed.String())
	}
	if len(tools) != 1 || tools[0] != "shell" {
		t.Fatalf("tools = %v, want [shell]", tools)
	}
	if res.Usage.InputTokens != 10 || res.Usage.OutputTokens != 5 || res.Usage.CacheReadTokens != 2 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	rawArgs, _ := os.ReadFile(argsLog)
	if !strings.Contains(string(rawArgs), "exec resume th-prev --json --full-auto --model gpt-5.4 -") {
		t.Fatalf("unexpected args: %q", string(rawArgs))
	}
}

func TestCodexEphemeralAndBotEnv(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "mock-codex")
	argsLog := filepath.Join(dir, "args.txt")
	envLog := filepath.Join(dir, "env.txt")
	body := `#!/bin/sh
echo "$*" >> "` + argsLog + `"
echo "$BOT_ONLY_VAR" > "` + envLog + `"
cat >/dev/null
echo '{"type":"thread.started","thread_id":"th-eph"}'
echo '{"type":"item.completed","item":{"id":"i1","type":"agent_message","text":"done"}}'
echo '{"type":"turn.completed"}'
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: false}}
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:        "b1",
			Workspace: dir,
			Env:       map[string]string{"BOT_ONLY_VAR": "from-bot"},
		},
		Prompt:    "ping",
		SessionID: "th-prev",
		Ephemeral: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "done" {
		t.Fatalf("Text = %q, want done", res.Text)
	}
	rawArgs, _ := os.ReadFile(argsLog)
	if strings.Contains(string(rawArgs), "resume") {
		t.Fatalf("ephemeral codex run must not resume session, got %q", string(rawArgs))
	}
	rawEnv, _ := os.ReadFile(envLog)
	if strings.TrimSpace(string(rawEnv)) != "from-bot" {
		t.Fatalf("expected BOT_ONLY_VAR=from-bot, got %q", string(rawEnv))
	}
}

func TestCodexListCommandsAndAgents(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()

	if err := os.MkdirAll(filepath.Join(ws, ".codex", "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".codex", "prompts", "audit.md"), []byte("---\ndescription: 安全审计\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".codex", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".codex", "agents", "rev.toml"), []byte("name = \"reviewer\"\ndescription = \"评审\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := NewCodexHarness()
	bot := config.BotConfig{ID: "b1", Workspace: ws}
	cmds, err := h.ListCommands(context.Background(), bot)
	if err != nil {
		t.Fatal(err)
	}
	assertHasCommand(t, cmds, "compact")
	assertHasCommand(t, cmds, "review")
	assertHasCommand(t, cmds, "audit")

	agents, err := h.ListAgents(context.Background(), bot)
	if err != nil {
		t.Fatal(err)
	}
	assertHasAgent(t, agents, "reviewer")
}

func TestCodexAppServerApprovalAndModes(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideDir := filepath.Join(dir, "outside")
	_ = os.MkdirAll(outsideDir, 0o755)

	script := filepath.Join(dir, "mock-codex")
	logFile := filepath.Join(dir, "app.log")
	pidLog := filepath.Join(dir, "pids.log")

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
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewCodexHarness()
	h.binary = script
	h.appServerSupported = map[string]bool{script: true}
	defer h.Close()

	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "cx1", Workspace: ws, Model: "gpt-5.4", PermissionMode: config.PermissionModeAsk},
		Prompt: "cmd_approve",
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
	if err != nil {
		t.Fatalf("Turn 1 error: %v", err)
	}
	if res1.SessionID != "th-app-1" || res1.Text != "hello app-server" {
		t.Fatalf("unexpected Turn 1 result: %+v", res1)
	}
	if res1.Usage.InputTokens != 20 || res1.Usage.OutputTokens != 7 || res1.Usage.CacheReadTokens != 5 {
		t.Fatalf("unexpected Turn 1 usage: %+v", res1.Usage)
	}

	var promptedOutside bool
	res2, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cx1", Workspace: ws, PermissionMode: "edit"},
		SessionID: res1.SessionID,
		Prompt:    "file_outside",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			promptedOutside = true
			return PermissionResponse{Decision: "reject"}, nil
		},
	})
	if err != nil {
		t.Fatalf("Turn 2 error: %v", err)
	}
	if !promptedOutside {
		t.Fatal("expected legacy edit mode (normalized to ask) file_change with outside grantRoot to prompt user")
	}
	if res2.SessionID != "th-app-1" {
		t.Fatalf("unexpected Turn 2 session: %+v", res2)
	}

	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cx1", Workspace: ws, PermissionMode: config.PermissionModePlan},
		SessionID: res1.SessionID,
		Prompt:    "read only plan",
	}); err != nil {
		t.Fatalf("Turn 3 error: %v", err)
	}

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
		Bot:       config.BotConfig{ID: "cx1", Workspace: ws, PermissionMode: config.PermissionModeAsk},
		SessionID: res1.SessionID,
		Prompt:    "hang_turn",
		OnPermission: func(pCtx context.Context, _ PermissionRequest) (PermissionResponse, error) {
			close(permStarted)
			<-pCtx.Done()
			return PermissionResponse{Decision: "cancelled"}, pCtx.Err()
		},
	})
	if intErr == nil || !strings.Contains(intErr.Error(), "interrupted") {
		t.Fatalf("expected interrupted error, got %v", intErr)
	}

	logRaw, _ := os.ReadFile(logFile)
	sLog := string(logRaw)
	for _, want := range []string{
		"INITIALIZED",
		`CMD_DECISION:{"id":"srv-cmd","jsonrpc":"2.0","result":{"decision":"accept"}}`,
		`"scope":"session"`,
		`"answers":{"q1":{"answers":["prod"]}}`,
		`FC_DECISION:{"id":"srv-fc","jsonrpc":"2.0","result":{"decision":"decline"}}`,
		`"approvalPolicy":"untrusted"`,
		`"sandboxPolicy":{"type":"workspaceWrite"}`,
		`"approvalPolicy":"never"`,
		`"sandboxPolicy":{"type":"readOnly"}`,
		`"method":"turn/interrupt"`,
	} {
		if !strings.Contains(sLog, want) {
			t.Fatalf("app-server log missing %q:\n%s", want, sLog)
		}
	}
	if strings.Contains(sLog, `"approvalPolicy":"on-request"`) {
		t.Fatalf("unexpected legacy on-request approvalPolicy in log:\n%s", sLog)
	}
}

func TestCodexCompactPassthroughAndWindow(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "mock-codex")
	logFile := filepath.Join(dir, "app.log")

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
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewCodexHarness()
	h.binary = script
	h.appServerSupported = map[string]bool{script: true}
	defer h.Close()

	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "cx", Workspace: ws},
		Prompt: "/compact focus on the bugfix",
	})
	if err != nil {
		t.Fatalf("compact error: %v", err)
	}
	if res.Text != "Session context compacted." {
		t.Fatalf("expected fallback compact text, got %q", res.Text)
	}
	if res.Usage.ContextWindowTokens != 272000 {
		t.Fatalf("expected context window 272000, got %d", res.Usage.ContextWindowTokens)
	}
	if res.Usage.ContextUsedTokens != 0 {
		t.Fatalf("expected no context used tokens from compact, got %d", res.Usage.ContextUsedTokens)
	}

	logRaw, _ := os.ReadFile(logFile)
	sLog := string(logRaw)
	if !strings.Contains(sLog, `"method":"thread/compact/start"`) {
		t.Fatalf("compact log missing thread/compact/start:\n%s", sLog)
	}

	res2, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cx", Workspace: ws},
		SessionID: res.SessionID,
		Prompt:    "hello",
	})
	if err != nil {
		t.Fatalf("post-compact turn error: %v", err)
	}
	if res2.Text != "done" {
		t.Fatalf("unexpected post-compact text: %q", res2.Text)
	}
}

func TestCodexCompactFailureAndInterruptUseTurnStartedID(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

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
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		h := NewCodexHarness()
		h.binary = script
		h.appServerSupported = map[string]bool{script: true}
		defer h.Close()

		_, err := h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "cx-fail", Workspace: ws},
			Prompt: "/compact",
		})
		if err == nil || !strings.Contains(err.Error(), "compact provider rejected") {
			t.Fatalf("expected compact failure error, got %v", err)
		}
	})

	t.Run("ctx cancel during compact sends turn/interrupt with turn/started id", func(t *testing.T) {
		logFile := filepath.Join(dir, "interrupt.log")
		readyFile := filepath.Join(dir, "compact-started")
		script := filepath.Join(dir, "mock-codex-int")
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
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		h := NewCodexHarness()
		h.binary = script
		h.appServerSupported = map[string]bool{script: true}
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

		_, err := h.RunTurn(ctx, RunOptions{
			Bot:    config.BotConfig{ID: "cx-int", Workspace: ws},
			Prompt: "/compact",
		})
		if err == nil || !strings.Contains(err.Error(), "interrupted") {
			t.Fatalf("expected interrupted error, got %v", err)
		}
		raw, _ := os.ReadFile(logFile)
		if !strings.Contains(string(raw), `"method":"turn/interrupt"`) || !strings.Contains(string(raw), `"turnId":"c-int-99"`) {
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
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewCodexHarness()
	h.binary = script
	h.appServerSupported = map[string]bool{script: false}
	defer h.Close()
	_, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "cx", Workspace: dir},
		Prompt: "/compact",
	})
	if err == nil || !strings.Contains(err.Error(), "requires codex app-server mode") {
		t.Fatalf("expected requires app-server error, got %v", err)
	}
}

func TestCodexExecFallbackModes(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.log")
	script := filepath.Join(dir, "old-codex")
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
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewCodexHarness()
	h.binary = script
	defer h.Close()

	for _, mode := range []string{
		config.PermissionModeAuto,
		"edit",
		config.PermissionModeAsk,
		config.PermissionModePlan,
	} {
		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "cx-old", Workspace: dir, PermissionMode: mode},
			Prompt: "hi",
		}); err != nil {
			t.Fatalf("mode %s fallback failed: %v", mode, err)
		}
	}

	raw, _ := os.ReadFile(argsLog)
	s := string(raw)
	for _, want := range []string{
		"exec --json --full-auto -",
		"exec --json --sandbox workspace-write -",
		"exec --json --sandbox read-only -",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("exec fallback args missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "--approve-for-me") {
		t.Fatalf("unexpected legacy --approve-for-me flag:\n%s", s)
	}
	if count := strings.Count(s, "exec --json --sandbox workspace-write -"); count != 2 {
		t.Fatalf("expected legacy edit and ask to both emit workspace-write (count=2), got %d:\n%s", count, s)
	}
}

func TestCodexAppServerFailClosedWithoutActiveTurn(t *testing.T) {
	t.Parallel()
	var out nopWriteCloser
	p := &codexAppProc{
		lineProc: &lineProc{
			stdin: &out,
			done:  make(chan struct{}),
		},
	}

	p.handleServerRequest(rpcMessage{
		ID:     json.RawMessage(`"cmd-before"`),
		Method: "item/commandExecution/requestApproval",
		Params: json.RawMessage(`{"itemId":"i1","command":"rm -rf /tmp/x"}`),
	})
	if !strings.Contains(out.String(), `"decision":"decline"`) || strings.Contains(out.String(), `"accept"`) {
		t.Fatalf("expected decline before setTurn, got: %s", out.String())
	}

	out.Reset()
	p.setTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "cx-fc", PermissionMode: config.PermissionModeAuto},
	})
	p.clearTurn()

	p.handleServerRequest(rpcMessage{
		ID:     json.RawMessage(`"fc-after"`),
		Method: "item/fileChange/requestApproval",
		Params: json.RawMessage(`{"itemId":"f1","reason":"write"}`),
	})
	p.handleServerRequest(rpcMessage{
		ID:     json.RawMessage(`"perm-after"`),
		Method: "item/permissions/requestApproval",
		Params: json.RawMessage(`{"itemId":"p1","permissions":{"network":true}}`),
	})
	p.handleServerRequest(rpcMessage{
		ID:     json.RawMessage(`"ui-after"`),
		Method: "item/tool/requestUserInput",
		Params: json.RawMessage(`{"questions":[{"id":"q1","question":"Name?"}]}`),
	})

	got := out.String()
	if !strings.Contains(got, `"decision":"decline"`) || strings.Contains(got, `"accept"`) {
		t.Fatalf("expected decline after clearTurn, got: %s", got)
	}
	if !strings.Contains(got, `"permissions":{}`) {
		t.Fatalf("expected empty permissions grant after clearTurn, got: %s", got)
	}
	if !strings.Contains(got, `"answers":{}`) {
		t.Fatalf("expected empty answers for user input after clearTurn, got: %s", got)
	}
}

func TestCodexTransientCancelAndTimeoutDoNotPoisonAppServerCache(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)

	t.Run("initialize ctx cancel does not cache false or fall back to exec", func(t *testing.T) {
		dir := t.TempDir()
		execMarker := filepath.Join(dir, "exec-called")
		initStarted := filepath.Join(dir, "init-started")
		attemptFile := filepath.Join(dir, "attempt")
		script := filepath.Join(dir, "mock-codex-cancel")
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
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}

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

		_, err1 := h.RunTurn(ctx1, RunOptions{
			Bot:    config.BotConfig{ID: "cx-c", Workspace: dir, PermissionMode: config.PermissionModeAsk},
			Prompt: "hi",
		})
		if err1 == nil || !strings.Contains(err1.Error(), "interrupted") {
			t.Fatalf("expected interrupted error on cancelled initialize, got %v", err1)
		}
		if _, err := os.Stat(execMarker); !os.IsNotExist(err) {
			t.Fatal("cancelled app-server initialize must never fall back to codex exec")
		}

		h.probeMu.Lock()
		cachedVal, cached := h.appServerSupported[script]
		h.probeMu.Unlock()
		if cached && !cachedVal {
			t.Fatal("cancelled app-server initialize poisoned appServerSupported cache with false")
		}

		res2, err2 := h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "cx-c", Workspace: dir, PermissionMode: config.PermissionModeAsk},
			Prompt: "second",
		})
		if err2 != nil || res2.Text != "app-server ok" {
			t.Fatalf("expected Turn 2 to still use app-server, got res=%+v err=%v", res2, err2)
		}
	})

	t.Run("initialize timeout and probe timeout do not poison cache", func(t *testing.T) {
		dir := t.TempDir()
		execMarker := filepath.Join(dir, "exec-called")
		script := filepath.Join(dir, "mock-codex-slow")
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
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}

		h := NewCodexHarness()
		h.binary = script
		h.probeTimeout = 80 * time.Millisecond
		h.initTimeout = 100 * time.Millisecond
		defer h.Close()

		_, err := h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "cx-to", Workspace: dir, PermissionMode: config.PermissionModeAsk},
			Prompt: "hi",
		})
		if err == nil {
			t.Fatal("expected timeout error from slow initialize")
		}
		if _, statErr := os.Stat(execMarker); !os.IsNotExist(statErr) {
			t.Fatal("initialize/probe timeout must never fall back to non-interactive codex exec")
		}
		h.probeMu.Lock()
		cachedVal, cached := h.appServerSupported[script]
		h.probeMu.Unlock()
		if cached && !cachedVal {
			t.Fatal("transient probe/init timeout poisoned appServerSupported cache with false")
		}
	})
}

func TestCodexTransientErrorRecoveryAndInterruptedUsageBaseline(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)

	t.Run("app-server recovers after transient error and updates usage baseline on interrupted turn", func(t *testing.T) {
		t.Parallel()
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
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}

		h := NewCodexHarness()
		h.binary = script
		defer h.Close()

		bot := config.BotConfig{ID: "cx-p1-10", Workspace: dir, PermissionMode: config.PermissionModeAuto}

		res1, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "case_retry_recover"})
		if err != nil {
			t.Fatalf("Turn 1 after transient retry errors failed: %v", err)
		}
		if res1.Text != "recovered answer" || res1.Usage.InputTokens != 100 || res1.Usage.OutputTokens != 20 {
			t.Fatalf("unexpected Turn 1 result: %+v", res1)
		}

		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:       bot,
			SessionID: res1.SessionID,
			Prompt:    "case_interrupted",
		}); err == nil || !strings.Contains(err.Error(), "interrupted") {
			t.Fatalf("Turn 2 expected interrupted error, got %v", err)
		}

		res3, err := h.RunTurn(context.Background(), RunOptions{
			Bot:       bot,
			SessionID: res1.SessionID,
			Prompt:    "case_after_interrupt",
		})
		if err != nil {
			t.Fatalf("Turn 3 failed: %v", err)
		}
		if res3.Usage.InputTokens != 200 || res3.Usage.OutputTokens != 50 || res3.Usage.CacheReadTokens != 50 {
			t.Fatalf("Turn 3 double-charged interrupted turn tokens: got %+v, want in=200 out=50 cached=50", res3.Usage)
		}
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
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}

		h := NewCodexHarness()
		h.binary = script
		defer h.Close()

		res, err := h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "cx-exec-r", Workspace: dir, PermissionMode: config.PermissionModeAuto},
			Prompt: "hi",
		})
		if err != nil {
			t.Fatalf("exec turn after transient retry error failed: %v", err)
		}
		if res.Text != "exec recovered" || res.Usage.InputTokens != 40 || res.Usage.OutputTokens != 10 {
			t.Fatalf("unexpected exec recovery result: %+v", res)
		}
	})
}

func TestCodexTransientInitializeDoesNotPoisonAndDuplicateUsageNotInflated(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)

	dir := t.TempDir()
	failOnce := filepath.Join(dir, "fail-once")
	if err := os.WriteFile(failOnce, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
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
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewCodexHarness()
	h.binary = script
	defer h.Close()

	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "cx-p2", Workspace: dir, PermissionMode: config.PermissionModeAuto},
		Prompt: "first",
	}); err == nil {
		t.Fatal("expected first turn to fail on transient initialize error")
	}
	if ok, supErr := h.supportsAppServer(context.Background(), script); !ok || supErr != nil {
		t.Fatalf("transient initialize error poisoned appServerSupported=false: ok=%v err=%v", ok, supErr)
	}

	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "cx-p2", Workspace: dir, PermissionMode: config.PermissionModeAuto},
		Prompt: "second",
	})
	if err != nil {
		t.Fatalf("second turn failed: %v", err)
	}
	if res.Text != "ok" {
		t.Fatalf("res.Text = %q, want ok", res.Text)
	}
	if res.Usage.Steps != 1 {
		t.Fatalf("duplicate tokenUsage notification inflated Steps=%d, want 1 (usage=%+v)", res.Usage.Steps, res.Usage)
	}
	if res.Usage.InputTokens != 100 || res.Usage.OutputTokens != 30 {
		t.Fatalf("duplicate tokenUsage inflated tokens: %+v", res.Usage)
	}
}

func TestCodexAppServerPoolRecyclesOnEnvAndPermissionChange(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog := filepath.Join(dir, "pids.log")
	envLog := filepath.Join(dir, "env.log")
	script := filepath.Join(dir, "mock-codex-pool")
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
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewCodexHarness()
	h.binary = script
	h.appServerSupported = map[string]bool{script: true}
	defer h.Close()

	bot := config.BotConfig{
		ID:             "cx-pool",
		Workspace:      dir,
		PermissionMode: config.PermissionModeAuto,
		Env:            map[string]string{"BOT_CUSTOM": "v1"},
	}
	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot:      bot,
		Prompt:   "turn 1",
		ExtraEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1", "PEBBLE_HOP": "0"},
		MCPEnv:   map[string]string{"PEBBLE_API_TOKEN": "tok-1"},
	})
	if err != nil {
		t.Fatalf("turn 1: %v", err)
	}

	// Changing only transient PEBBLE_HOP must reuse pooled proc (still 1 PID).
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       bot,
		SessionID: res1.SessionID,
		Prompt:    "turn 2 same pool",
		ExtraEnv:  map[string]string{"PEBBLE_API_TOKEN": "tok-1", "PEBBLE_HOP": "2"},
		MCPEnv:    map[string]string{"PEBBLE_API_TOKEN": "tok-1"},
	}); err != nil {
		t.Fatalf("turn 2: %v", err)
	}

	// Rotating scoped token must recycle pooled proc (2 PIDs).
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       bot,
		SessionID: res1.SessionID,
		Prompt:    "turn 3 rotated token",
		ExtraEnv:  map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
		MCPEnv:    map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
	}); err != nil {
		t.Fatalf("turn 3: %v", err)
	}

	// Changing permission mode must recycle pooled proc (3 PIDs).
	botAsk := bot
	botAsk.PermissionMode = config.PermissionModeAsk
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       botAsk,
		SessionID: res1.SessionID,
		Prompt:    "turn 4 ask mode",
		ExtraEnv:  map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
		MCPEnv:    map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
	}); err != nil {
		t.Fatalf("turn 4: %v", err)
	}

	// Changing Bot.Env must recycle pooled proc (4 PIDs).
	botEnv2 := botAsk
	botEnv2.Env = map[string]string{"BOT_CUSTOM": "v2"}
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       botEnv2,
		SessionID: res1.SessionID,
		Prompt:    "turn 5 env v2",
		ExtraEnv:  map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
		MCPEnv:    map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
	}); err != nil {
		t.Fatalf("turn 5: %v", err)
	}

	pidRaw, _ := os.ReadFile(pidLog)
	pids := strings.Split(strings.TrimSpace(string(pidRaw)), "\n")
	if len(pids) != 4 {
		t.Fatalf("expected 4 codex app-server starts (reuse on PEBBLE_HOP, recycle on token/perm/env), got %d:\n%s", len(pids), pidRaw)
	}
	envRaw, _ := os.ReadFile(envLog)
	if !strings.Contains(string(envRaw), "TOK=tok-2") || !strings.Contains(string(envRaw), "CUSTOM=v2") {
		t.Fatalf("recycled codex app-server missing updated env:\n%s", envRaw)
	}
}

func TestCodexSystemPromptAppendAndPlatformInstructions(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)

	t.Run("app-server injects SystemPromptAppend on Turn 1 only and honors PlatformInstructionsPath fallback", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		platPath := filepath.Join(dir, "PEBBLE.md")
		if err := os.WriteFile(platPath, []byte("# Main Platform Guide\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		promptLog := filepath.Join(dir, "prompts.log")
		script := filepath.Join(dir, "mock-codex-inst")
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
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}

		h := NewCodexHarness()
		h.binary = script
		h.appServerSupported = map[string]bool{script: true}
		defer h.Close()

		bot := config.BotConfig{ID: "cx-inst", Workspace: dir, PermissionMode: config.PermissionModeAuto}

		// Turn 1 with SystemPromptAppend must inject SystemPromptAppend (NOT PlatformInstructionsPath).
		res1, err := h.RunTurn(context.Background(), RunOptions{
			Bot:                      bot,
			Prompt:                   "worker turn 1",
			SystemPromptAppend:       "# Pebble Sub-bot Worker Guide",
			PlatformInstructionsPath: platPath,
		})
		if err != nil {
			t.Fatalf("turn 1: %v", err)
		}
		// Turn 2 on same session must NOT duplicate instructions.
		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:                      bot,
			SessionID:                res1.SessionID,
			Prompt:                   "worker turn 2",
			SystemPromptAppend:       "# Pebble Sub-bot Worker Guide",
			PlatformInstructionsPath: platPath,
		}); err != nil {
			t.Fatalf("turn 2: %v", err)
		}
		// Fresh main-bot turn with PlatformInstructionsPath only falls back to PEBBLE.md.
		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:                      bot,
			Prompt:                   "main turn 1",
			PlatformInstructionsPath: platPath,
		}); err != nil {
			t.Fatalf("main turn 1: %v", err)
		}
		// TextOnly turn must NOT inject either SystemPromptAppend or PlatformInstructionsPath.
		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:                      bot,
			Prompt:                   "text only turn",
			TextOnly:                 true,
			SystemPromptAppend:       "MUST_NOT_INJECT",
			PlatformInstructionsPath: platPath,
		}); err != nil {
			t.Fatalf("text only turn: %v", err)
		}
		// computer_use turn must NOT fall back to PlatformInstructionsPath.
		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:                      bot,
			Prompt:                   "cu turn",
			Ephemeral:                true,
			PlatformInstructionsPath: platPath,
			MCPEnv:                   map[string]string{"PEBBLE_MCP_ROLE": "computer_use"},
		}); err != nil {
			t.Fatalf("computer_use turn: %v", err)
		}

		raw, err := os.ReadFile(promptLog)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) != 5 {
			t.Fatalf("expected 5 turn/start lines, got %d:\n%s", len(lines), raw)
		}
		if !strings.Contains(lines[0], "[Pebble Platform Instructions]") || !strings.Contains(lines[0], "# Pebble Sub-bot Worker Guide") || strings.Contains(lines[0], "Main Platform Guide") {
			t.Fatalf("turn 1 should inject SystemPromptAppend only:\n%s", lines[0])
		}
		if strings.Contains(lines[1], "[Pebble Platform Instructions]") {
			t.Fatalf("turn 2 must not duplicate instructions:\n%s", lines[1])
		}
		if !strings.Contains(lines[2], "[Pebble Platform Instructions]") || !strings.Contains(lines[2], "# Main Platform Guide") {
			t.Fatalf("main turn 1 missing PlatformInstructionsPath fallback:\n%s", lines[2])
		}
		if strings.Contains(lines[3], "MUST_NOT_INJECT") || strings.Contains(lines[3], "Main Platform Guide") {
			t.Fatalf("TextOnly turn leaked instructions:\n%s", lines[3])
		}
		if strings.Contains(lines[4], "Main Platform Guide") {
			t.Fatalf("computer_use turn leaked PlatformInstructionsPath:\n%s", lines[4])
		}
	})

	t.Run("exec fallback injects on fresh/ephemeral turns only", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		stdinLog := filepath.Join(dir, "stdin.log")
		script := filepath.Join(dir, "mock-codex-exec-inst")
		body := `#!/bin/sh
echo "===TURN===" >> "` + stdinLog + `"
cat >> "` + stdinLog + `"
echo "" >> "` + stdinLog + `"
echo '{"type":"thread.started","thread_id":"th-exec-inst"}'
echo '{"type":"item.completed","item":{"id":"m1","type":"agent_message","text":"ok"}}'
echo '{"type":"turn.completed"}'
`
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}

		h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: false}}
		bot := config.BotConfig{ID: "cx-ex", Workspace: dir}

		res1, err := h.RunTurn(context.Background(), RunOptions{
			Bot:                bot,
			Prompt:             "exec fresh",
			SystemPromptAppend: "# Subtask Exec Guide",
		})
		if err != nil {
			t.Fatalf("exec turn 1: %v", err)
		}
		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:                bot,
			SessionID:          res1.SessionID,
			Prompt:             "exec resumed",
			SystemPromptAppend: "# Subtask Exec Guide",
		}); err != nil {
			t.Fatalf("exec turn 2: %v", err)
		}

		raw, err := os.ReadFile(stdinLog)
		if err != nil {
			t.Fatal(err)
		}
		sections := strings.Split(string(raw), "===TURN===")
		if len(sections) != 3 {
			t.Fatalf("expected 2 exec turns, got:\n%s", raw)
		}
		if !strings.Contains(sections[1], "[Pebble Platform Instructions]") || !strings.Contains(sections[1], "# Subtask Exec Guide") {
			t.Fatalf("exec turn 1 missing SystemPromptAppend:\n%s", sections[1])
		}
		if strings.Contains(sections[2], "[Pebble Platform Instructions]") {
			t.Fatalf("exec resumed turn 2 duplicated instructions:\n%s", sections[2])
		}
	})
}

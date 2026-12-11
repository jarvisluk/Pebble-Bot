package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/config"
)

func TestWritePiMCPConfigPreservesExistingServers(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	piDir := filepath.Join(ws, ".pi")
	if err := os.MkdirAll(piDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mcpPath := filepath.Join(piDir, "mcp.json")
	if err := os.WriteFile(mcpPath, []byte(`{"mcpServers":{"keep":{"command":"echo","args":["hi"]},"bot-hub":{"command":"/old/bot-hub"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	h := &PiHarness{}
	err := h.writePiMCPConfig(ws, RunOptions{
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "pi-bot"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "tok-pi"},
	})
	if err != nil {
		t.Fatalf("writePiMCPConfig failed: %v", err)
	}

	info, err := os.Stat(mcpPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on .pi/mcp.json, got %v (err=%v)", info.Mode().Perm(), err)
	}
	raw, err := os.ReadFile(mcpPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.MCPServers["keep"] == nil || doc.MCPServers["pebble"] == nil || doc.MCPServers["bot-hub"] != nil {
		t.Fatalf("expected keep and pebble (and no legacy bot-hub) in .pi/mcp.json: %s", raw)
	}
}

func TestPiExtensionUIRequestQuestionFlow(t *testing.T) {
	dir := t.TempDir()
	outLog := filepath.Join(dir, "stdin.log")
	script := filepath.Join(dir, "fake-pi.sh")
	sh := `#!/bin/sh
while IFS= read -r line; do
  printf '%s\n' "$line" >> "` + outLog + `"
  case "$line" in
    *'"type":"prompt"'*)
      id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"extension_ui_request","id":"ui-1","method":"select","title":"Pick drink","options":["tea","coffee"]}\n'
      ;;
    *'"type":"extension_ui_response"'*)
      if printf '%s' "$line" | grep -q '"id":"ui-1"'; then
        printf '{"type":"extension_ui_request","id":"ui-2","method":"confirm","title":"Sure?","message":"Confirm tea?"}\n'
      elif printf '%s' "$line" | grep -q '"confirmed":true'; then
        printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"confirmed tea"}]}}\n'
        printf '{"type":"agent_settled"}\n'
      fi
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PI_BIN", script)
	h := NewPiHarness()
	defer h.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var seen []QuestionRequest
	res, err := h.RunTurn(ctx, RunOptions{
		Bot:       config.BotConfig{ID: "pi-bot", Workspace: dir},
		Ephemeral: true,
		Prompt:    "hi",
		OnQuestion: func(_ context.Context, req QuestionRequest) (QuestionResponse, error) {
			seen = append(seen, req)
			if len(seen) == 1 {
				return QuestionResponse{Answers: map[string]any{"value": "tea"}}, nil
			}
			return QuestionResponse{Answers: map[string]any{"value": true}}, nil
		},
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Text != "confirmed tea" {
		t.Fatalf("unexpected text: %q", res.Text)
	}
	if len(seen) != 2 || seen[0].Fields[0].Type != "string" || len(seen[0].Fields[0].Options) != 2 || seen[1].Fields[0].Type != "boolean" {
		t.Fatalf("unexpected questions seen: %+v", seen)
	}
	logged, _ := os.ReadFile(outLog)
	if !strings.Contains(string(logged), `"value":"tea"`) || !strings.Contains(string(logged), `"confirmed":true`) {
		t.Fatalf("expected extension_ui_response in stdin log, got:\n%s", logged)
	}
}

func TestPiGetCommandsAndCompact(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	outLog := filepath.Join(dir, "stdin.log")
	script := filepath.Join(dir, "fake-pi.sh")
	sh := fmt.Sprintf(`#!/bin/sh
LOG=%q
while IFS= read -r line; do
  printf '%%s\n' "$line" >> "$LOG"
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%%s","command":"get_commands","success":true,"data":{"commands":[{"name":"hello","description":"say hi","source":"extension"}]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%%s","command":"get_state","success":true,"data":{}}\n' "$id"
      ;;
    *'"type":"compact"'*)
      printf '{"type":"response","id":"%%s","command":"compact","success":true,"data":{"summary":"compacted summary"}}\n' "$id"
      ;;
    *'"type":"get_session_stats"'*)
      printf '{"type":"response","id":"%%s","command":"get_session_stats","success":true,"data":{"tokens":{"input":10,"output":2},"contextUsage":{"tokens":null,"contextWindow":200000,"percent":null}}}\n' "$id"
      ;;
  esac
done
`, outLog)
	if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bot := config.BotConfig{ID: "pi-cmd", Workspace: dir}

	res, err := h.RunTurn(ctx, RunOptions{
		Bot:    bot,
		Prompt: "/compact keep decisions",
	})
	if err != nil {
		t.Fatalf("compact RunTurn failed: %v", err)
	}
	if res.Text != "compacted summary" {
		t.Fatalf("unexpected compact text: %q", res.Text)
	}
	if res.Usage.ContextWindowTokens != 200000 {
		t.Fatalf("expected context window 200000 after compact, got %d", res.Usage.ContextWindowTokens)
	}

	cmds, err := h.ListCommands(ctx, bot)
	if err != nil {
		t.Fatal(err)
	}
	var foundHello bool
	for _, c := range cmds {
		if c.Name == "hello" {
			foundHello = true
		}
	}
	if !foundHello {
		t.Fatalf("expected cached get_commands result, got %+v", cmds)
	}
}

func TestPiModelsReadsStderrAndFallback(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	t.Run("stderr table with leading warning (pi 0.7x takeOverStdout)", func(t *testing.T) {
		dir := t.TempDir()
		script := filepath.Join(dir, "fake-pi.sh")
		sh := `#!/bin/sh
if [ "$1" = "--list-models" ]; then
  printf '\033[33mWarning: minor config notice\033[0m\n' >&2
  printf 'provider  model                         context  max-out  thinking  images\n' >&2
  printf 'magpie    acer/auto/gemini-4-neon       300K     65.5K    yes       yes\n' >&2
  printf 'magpie    acer/auto/claude-opus-5-5     300K     64K      yes       yes\n' >&2
  printf 'magpie    acer/auto/gemini-4-neon       300K     65.5K    yes       yes\n' >&2
  exit 0
fi
`
		if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
			t.Fatal(err)
		}
		h := &PiHarness{binary: script}
		models, err := h.Models(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(models) != 2 || models[0] != "magpie/acer/auto/gemini-4-neon" || models[1] != "magpie/acer/auto/claude-opus-5-5" {
			t.Fatalf("unexpected models from stderr: %#v", models)
		}
	})

	t.Run("falls back without --offline", func(t *testing.T) {
		dir := t.TempDir()
		script := filepath.Join(dir, "fake-pi-old.sh")
		sh := `#!/bin/sh
if [ "$2" = "--offline" ]; then
  echo "Error: unknown option --offline" >&2
  exit 1
fi
printf 'provider  model\n'
printf 'openai    gpt-5.4\n'
`
		if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
			t.Fatal(err)
		}
		h := &PiHarness{binary: script}
		models, err := h.Models(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(models) != 1 || models[0] != "openai/gpt-5.4" {
			t.Fatalf("unexpected fallback models: %#v", models)
		}
	})
}

func TestPiPreservesUpstreamErrorWhenInterruptedDuringRetry(t *testing.T) {
	dir := t.TempDir()
	readyFile := filepath.Join(dir, "retry-started")
	script := filepath.Join(dir, "fake-pi-retry.sh")
	sh := fmt.Sprintf(`#!/bin/sh
READY=%q
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"HTTP 429 rate limit","content":[]}}\n'
      printf '{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"delayMs":15000,"errorMessage":"HTTP 429 rate limit"}\n'
      : > "$READY"
      ;;
    *'"type":"abort"'*)
      printf '{"type":"response","id":"%%s","command":"abort","success":true}\n' "$id"
      printf '{"type":"agent_settled","aborted":true}\n'
      ;;
  esac
done
`, readyFile)
	if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(readyFile); err == nil {
				// Give PiHarness loop a brief moment to read the retry lines before abort.
				time.Sleep(50 * time.Millisecond)
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()

	_, err := h.RunTurn(ctx, RunOptions{
		Bot:       config.BotConfig{ID: "pi-retry", Workspace: dir},
		Ephemeral: true,
		Prompt:    "hi",
	})
	if err == nil {
		t.Fatal("expected error when interrupted during retry")
	}
	var iae *InterruptedAfterError
	if !errors.As(err, &iae) || !strings.Contains(iae.Cause, "HTTP 429 rate limit") {
		t.Fatalf("expected InterruptedAfterError preserving upstream cause, got %T: %v", err, err)
	}
}

func TestPiEmptyErrorMessageStillFails(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-pi-empty-err.sh")
	sh := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"","content":[]}}\n'
      printf '{"type":"agent_settled","aborted":false}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := h.RunTurn(ctx, RunOptions{
		Bot:       config.BotConfig{ID: "pi-empty-err", Workspace: dir},
		Ephemeral: true,
		Prompt:    "hi",
	})
	if err == nil || !strings.Contains(err.Error(), "stopReason=error") {
		t.Fatalf("expected fallback error when stopReason=error has empty errorMessage, got %v", err)
	}
}

type nopWriteCloser struct {
	bytes.Buffer
}

func (n *nopWriteCloser) Close() error { return nil }

func TestPiCallSkipsWriteWhenCtxCancelledAndDropsProcOnCancelOrError(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)

	// 1. call() checks ctx.Err() BEFORE writing to stdin.
	var buf nopWriteCloser
	p := &piProc{
		lineProc: &lineProc{
			stdin: &buf,
			lines: make(chan []byte, 1),
			done:  make(chan struct{}),
		},
	}
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	hUnit := &PiHarness{}
	if _, err := hUnit.call(cancelledCtx, p, map[string]any{"type": "prompt", "message": "should not send"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from call(), got %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("call() wrote to stdin despite cancelled ctx: %q", buf.String())
	}

	// 2. Cancelling while waiting for prompt response drops pooled proc instead of returning desynced proc to pool.
	dir := t.TempDir()
	pidLog := filepath.Join(dir, "pids.log")
	hangStarted := filepath.Join(dir, "hang-started")
	script := filepath.Join(dir, "fake-pi-drop.sh")
	sh := fmt.Sprintf(`#!/bin/sh
echo "PID:$$" >> %q
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%%s","command":"get_state","success":true,"data":{"model":{"contextWindow":200000}}}\n' "$id"
      ;;
    *'"type":"compact"'*)
      printf '{"type":"response","id":"%%s","command":"compact","success":false,"error":"compact failed"}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      if printf '%%s' "$line" | grep -q "hang_prompt"; then
        : > %q
        sleep 30
      else
        printf '{"type":"response","id":"%%s","command":"prompt","success":true}\n' "$id"
        printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"fresh ok"}]}}\n'
        printf '{"type":"agent_settled"}\n'
      fi
      ;;
  esac
done
`, pidLog, hangStarted)
	if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()
	bot := config.BotConfig{ID: "pi-drop", Workspace: dir}

	// Turn 1: cancel inside h.call(prompt).
	ctx1, cancel1 := context.WithCancel(context.Background())
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(hangStarted); err == nil {
				time.Sleep(30 * time.Millisecond)
				cancel1()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel1()
	}()
	if _, err := h.RunTurn(ctx1, RunOptions{Bot: bot, SessionID: "s-pi-1", Prompt: "hang_prompt"}); err == nil {
		t.Fatal("expected cancelled prompt to fail")
	}

	// Turn 2 with same sessionID must spawn a fresh process (Turn 1 proc was dropped).
	res2, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "s-pi-1", Prompt: "ok"})
	if err != nil || res2.Text != "fresh ok" {
		t.Fatalf("Turn 2 after dropped proc failed: res=%+v err=%v", res2, err)
	}

	// Turn 3: compact error must also drop the pooled proc so Turn 4 starts fresh.
	if _, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "s-pi-1", Prompt: "/compact"}); err == nil {
		t.Fatal("expected compact error")
	}
	res4, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "s-pi-1", Prompt: "after-compact-err"})
	if err != nil || res4.Text != "fresh ok" {
		t.Fatalf("Turn 4 after compact error failed: res=%+v err=%v", res4, err)
	}

	raw, err := os.ReadFile(pidLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 distinct pi processes (dropped after prompt cancel and compact error), got %d:\n%s", len(lines), raw)
	}
}

func TestPiEphemeralAndNoPoolDoNotOverwriteSharedMCPConfig(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	envLog := filepath.Join(dir, "env.log")
	script := filepath.Join(dir, "fake-pi-mcp.sh")
	sh := fmt.Sprintf(`#!/bin/sh
printf 'TOK=%%s ROLE=%%s\n' "$PEBBLE_API_TOKEN" "$PEBBLE_MCP_ROLE" >> %q
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%%s","command":"get_state","success":true,"data":{}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`, envLog)
	if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()

	// Seed shared .pi/mcp.json with the main bot's persistent token.
	bot := config.BotConfig{ID: "pi-r4", Workspace: dir}
	if err := h.writePiMCPConfig(dir, RunOptions{
		Bot:        bot,
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "pi-r4"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "main-bot-token"},
	}); err != nil {
		t.Fatal(err)
	}
	mcpPath := filepath.Join(dir, ".pi", "mcp.json")
	beforeBytes, err := os.ReadFile(mcpPath)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name      string
		ephemeral bool
		noPool    bool
		tok       string
	}{
		{name: "ephemeral", ephemeral: true, tok: "pbl_s_ephemeral_cu"},
		{name: "nopool", noPool: true, tok: "pbl_s_worker_tok"},
	} {
		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:        bot,
			Prompt:     tc.name,
			Ephemeral:  tc.ephemeral,
			NoPool:     tc.noPool,
			MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "pi-r4"},
			MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": tc.tok, "PEBBLE_MCP_ROLE": "computer_use"},
		}); err != nil {
			t.Fatalf("%s RunTurn failed: %v", tc.name, err)
		}
	}

	afterBytes, err := os.ReadFile(mcpPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatalf("Ephemeral/NoPool clobbered shared .pi/mcp.json:\nbefore:\n%s\nafter:\n%s", beforeBytes, afterBytes)
	}
	envRaw, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatal(err)
	}
	envStr := string(envRaw)
	if !strings.Contains(envStr, "TOK=pbl_s_ephemeral_cu ROLE=computer_use") ||
		!strings.Contains(envStr, "TOK=pbl_s_worker_tok ROLE=computer_use") {
		t.Fatalf("expected isolated MCPEnv passed to child process env, got:\n%s", envStr)
	}
}

func TestPiWorkspacePoolKeyAndStaleUIReplySuppressed(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	ws1 := filepath.Join(dir, "ws1")
	ws2 := filepath.Join(dir, "ws2")
	for _, d := range []string{ws1, ws2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	rxLog := filepath.Join(dir, "rx.log")
	script := filepath.Join(dir, "fake-pi-p2.sh")
	sh := fmt.Sprintf(`#!/bin/sh
printf 'SPAWN PWD=%%s\n' "$PWD" >> %q
while IFS= read -r line; do
  printf 'RX:%%s\n' "$line" >> %q
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%%s","command":"get_state","success":true,"data":{}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%%s","command":"prompt","success":true}\n' "$id"
      case "$line" in
        *'"message":"hi"'*)
          printf '{"type":"extension_ui_request","id":"ui-1","method":"confirm","title":"Confirm?"}\n'
          sleep 0.05
          ;;
      esac
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"settled"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`, rxLog, rxLog)
	if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()

	// 1. Stale UI reply must be suppressed when agent_settled cancels qCtx before handler returns.
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "pi-p2", Workspace: ws1},
		SessionID: "sess-p2",
		Prompt:    "hi",
		OnQuestion: func(qctx context.Context, req QuestionRequest) (QuestionResponse, error) {
			<-qctx.Done()
			return QuestionResponse{Cancelled: true}, nil
		},
	})
	if err != nil || res.Text != "settled" {
		t.Fatalf("RunTurn ws1 failed: res=%+v err=%v", res, err)
	}

	// 2. Switching workspace with same bot ID + sessionID must spawn a new process in ws2.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "pi-p2", Workspace: ws2},
		SessionID: "sess-p2",
		Prompt:    "hi2",
	}); err != nil {
		t.Fatalf("RunTurn ws2 failed: %v", err)
	}

	raw, err := os.ReadFile(rxLog)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if strings.Contains(s, `"extension_ui_response"`) {
		t.Fatalf("stale extension_ui_response should have been suppressed after agent_settled, got:\n%s", s)
	}
	if !strings.Contains(s, "SPAWN PWD="+ws1) || !strings.Contains(s, "SPAWN PWD="+ws2) {
		t.Fatalf("expected separate pi spawns for ws1 and ws2, got:\n%s", s)
	}
}

func TestPiIsolatedExternalWorktreeZeroPollutionAndMCP(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()

	// Seed a synthetic user global ~/.pi/agent directory.
	baseAgentDir := filepath.Join(tmp, "pi-agent")
	if err := os.MkdirAll(filepath.Join(baseAgentDir, "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseAgentDir, "auth.json"), []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseAgentDir, "models.json"), []byte(`{"models":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	globalMCP := `{"autoEnableCodemode":true,"mcpServers":{"global-srv":{"command":"echo","args":["global"]},"pebble":{"command":"old","env":{"PEBBLE_API_TOKEN":"old-global"}}}}`
	if err := os.WriteFile(filepath.Join(baseAgentDir, "mcp.json"), []byte(globalMCP), 0o600); err != nil {
		t.Fatal(err)
	}

	// Seed bot home ConfigWorkspace with .pi/mcp.json containing main token + bot-home server.
	cfgWS := filepath.Join(tmp, "bot-home")
	if err := os.MkdirAll(filepath.Join(cfgWS, ".pi"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgMCP := `{"mcpServers":{"bot-home-srv":{"command":"echo","args":["home"]},"pebble":{"command":"pebble","args":["mcp"],"env":{"PEBBLE_API_TOKEN":"main-bot-token"}}}}`
	if err := os.WriteFile(filepath.Join(cfgWS, ".pi", "mcp.json"), []byte(cfgMCP), 0o600); err != nil {
		t.Fatal(err)
	}

	instPath := filepath.Join(tmp, "PEBBLE.md")
	if err := os.WriteFile(instPath, []byte("# Pebble Guide\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	extWS := filepath.Join(tmp, "ext-repo")
	if err := os.MkdirAll(extWS, 0o755); err != nil {
		t.Fatal(err)
	}

	captureFile := filepath.Join(tmp, "capture.txt")
	mcpDumpFile := filepath.Join(tmp, "iso-mcp.json")
	script := filepath.Join(tmp, "fake-pi-iso.sh")
	sh := fmt.Sprintf(`#!/bin/sh
CAPTURE=%q
MCPDUMP=%q
printf 'ARGS=%%s\nAGENT_DIR=%%s\nHAS_AUTH=%%s\nHAS_SESSIONS=%%s\n' "$*" "$PI_CODING_AGENT_DIR" "$(test -e "$PI_CODING_AGENT_DIR/auth.json" && echo yes || echo no)" "$(test -L "$PI_CODING_AGENT_DIR/sessions" && echo yes || echo no)" > "$CAPTURE"
if [ -f "$PI_CODING_AGENT_DIR/mcp.json" ]; then
  cp "$PI_CODING_AGENT_DIR/mcp.json" "$MCPDUMP"
fi
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%%s","command":"get_state","success":true,"data":{}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"ext pi ok"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`, captureFile, mcpDumpFile)
	if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()

	// 1. External project worktree with NoPool: zero .pi/ creation, isolated PI_CODING_AGENT_DIR with scoped pebble + inherited servers.
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:        "pi-ext",
			Workspace: extWS,
			Env:       map[string]string{"PI_CODING_AGENT_DIR": baseAgentDir},
		},
		ConfigWorkspace:          cfgWS,
		NoPool:                   true,
		Prompt:                   "work on external repo",
		PlatformInstructionsPath: instPath,
		MCPCommand:               []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "pi-ext"},
		MCPEnv:                   map[string]string{"PEBBLE_API_TOKEN": "pbl_s_pi_worker", "PEBBLE_RIPPLE_ID": "rip-pi"},
	})
	if err != nil || res.Text != "ext pi ok" {
		t.Fatalf("external Pi RunTurn failed: res=%+v err=%v", res, err)
	}

	if _, err := os.Stat(filepath.Join(extWS, ".pi")); !os.IsNotExist(err) {
		t.Fatalf("Pi NoPool polluted external workspace with .pi/ (err=%v)", err)
	}
	if afterGlobal, err := os.ReadFile(filepath.Join(baseAgentDir, "mcp.json")); err != nil || string(afterGlobal) != globalMCP {
		t.Fatalf("baseAgentDir/mcp.json was modified: err=%v content=%s", err, afterGlobal)
	}
	if afterCfg, err := os.ReadFile(filepath.Join(cfgWS, ".pi", "mcp.json")); err != nil || string(afterCfg) != cfgMCP {
		t.Fatalf("ConfigWorkspace/.pi/mcp.json was modified: err=%v content=%s", err, afterCfg)
	}

	capRaw, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	capStr := string(capRaw)
	if !strings.Contains(capStr, "--approve") || !strings.Contains(capStr, "--append-system-prompt "+instPath) {
		t.Fatalf("unexpected CLI args for external worktree:\n%s", capStr)
	}
	if !strings.Contains(capStr, "HAS_AUTH=yes") || !strings.Contains(capStr, "HAS_SESSIONS=yes") {
		t.Fatalf("isolated PI_CODING_AGENT_DIR missing auth/sessions symlinks:\n%s", capStr)
	}
	var isoDir string
	for _, line := range strings.Split(capStr, "\n") {
		if strings.HasPrefix(line, "AGENT_DIR=") {
			isoDir = strings.TrimPrefix(line, "AGENT_DIR=")
		}
	}
	if isoDir == "" || isoDir == baseAgentDir {
		t.Fatalf("expected isolated temp PI_CODING_AGENT_DIR != %q, got %q", baseAgentDir, isoDir)
	}
	if _, err := os.Stat(isoDir); !os.IsNotExist(err) {
		t.Fatalf("expected isolated PI_CODING_AGENT_DIR %q cleaned up after RunTurn, err=%v", isoDir, err)
	}

	mcpDump, err := os.ReadFile(mcpDumpFile)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		AutoEnableCodemode bool                      `json:"autoEnableCodemode"`
		MCPServers         map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(mcpDump, &parsed); err != nil {
		t.Fatalf("parse isolated mcp.json: %v\n%s", err, mcpDump)
	}
	if !parsed.AutoEnableCodemode {
		t.Fatalf("expected top-level global setting preserved: %s", mcpDump)
	}
	if parsed.MCPServers["global-srv"] == nil || parsed.MCPServers["bot-home-srv"] == nil || parsed.MCPServers["pebble"] == nil {
		t.Fatalf("expected global-srv, bot-home-srv, and pebble in isolated mcp.json:\n%s", mcpDump)
	}
	if strings.Contains(string(mcpDump), "main-bot-token") || strings.Contains(string(mcpDump), "old-global") {
		t.Fatalf("isolated mcp.json leaked old/main token:\n%s", mcpDump)
	}
	if !strings.Contains(string(mcpDump), "pbl_s_pi_worker") || !strings.Contains(string(mcpDump), "rip-pi") {
		t.Fatalf("isolated mcp.json missing scoped MCPEnv:\n%s", mcpDump)
	}

	// 2. When Bot.Workspace already defines pebble in .pi/mcp.json (e.g. main bot workspace),
	// NoPool passes --no-approve so project .pi/mcp.json cannot override the scoped pebble server.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:        "pi-same",
			Workspace: cfgWS,
			Env:       map[string]string{"PI_CODING_AGENT_DIR": baseAgentDir},
		},
		NoPool:     true,
		Prompt:     "worker in main ws",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "pi-same"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "pbl_s_scoped_override"},
	}); err != nil {
		t.Fatalf("main-ws NoPool RunTurn failed: %v", err)
	}
	capRaw2, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(capRaw2), "--no-approve") {
		t.Fatalf("expected --no-approve when workspace .pi/mcp.json defines pebble, got:\n%s", capRaw2)
	}
}

func TestPiContextWindowFromGetStateAndSetModel(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-pi-window.sh")
	sh := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{"model":{"provider":"anthropic","id":"claude-sonnet-4-5","contextWindow":200000}}}\n' "$id"
      ;;
    *'"type":"set_model"'*)
      printf '{"type":"response","id":"%s","command":"set_model","success":true,"data":{"provider":"google","id":"gemini-3-pro","contextWindow":1000000}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-4-5","usage":{"input":1000,"output":50,"cacheRead":0,"cacheWrite":0,"totalTokens":1050},"content":[{"type":"text","text":"hi"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Turn 1: fresh proc with default model learns contextWindow=200000 via get_state before any /compact.
	res1, err := h.RunTurn(ctx, RunOptions{
		Bot:       config.BotConfig{ID: "pi-win", Workspace: dir},
		SessionID: "sess-win",
		Prompt:    "hello",
	})
	if err != nil {
		t.Fatalf("Turn 1 failed: %v", err)
	}
	if res1.Usage.ContextWindowTokens != 200000 {
		t.Fatalf("expected Turn 1 ContextWindowTokens=200000 from get_state, got %d", res1.Usage.ContextWindowTokens)
	}

	// Turn 2: switching model captures updated contextWindow=1000000 from set_model response.
	res2, err := h.RunTurn(ctx, RunOptions{
		Bot:       config.BotConfig{ID: "pi-win", Workspace: dir, Model: "google/gemini-3-pro"},
		SessionID: "sess-win",
		Prompt:    "second turn",
	})
	if err != nil {
		t.Fatalf("Turn 2 failed: %v", err)
	}
	if res2.Usage.ContextWindowTokens != 1000000 {
		t.Fatalf("expected Turn 2 ContextWindowTokens=1000000 from set_model, got %d", res2.Usage.ContextWindowTokens)
	}
}

func TestPiPoolEnvDigestAndOnQuestionTurnTimeout(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog := filepath.Join(dir, "pi-env-pids.log")
	script := filepath.Join(dir, "fake-pi-env.sh")
	sh := fmt.Sprintf(`#!/bin/sh
printf 'PID=%%d\n' "$$" >> %q
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%%s","command":"get_state","success":true,"data":{}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%%s","command":"prompt","success":true}\n' "$id"
      if printf '%%s' "$line" | grep -q "ask_q"; then
        printf '{"type":"extension_ui_request","id":"ui-t1","method":"confirm","title":"Proceed?"}\n'
      else
        printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]}}\n'
        printf '{"type":"agent_settled"}\n'
      fi
      ;;
    *'"type":"extension_ui_response"'*)
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"answered"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`, pidLog)
	if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()

	// 1. OnQuestion extends Bot.TimeoutSec=30 to at least approvalTurnMinTimeoutSec (900s) via withTurnTimeout.
	var remaining time.Duration
	resQ, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "pi-env", Workspace: dir, TimeoutSec: 30, Env: map[string]string{"FOO": "1"}},
		SessionID: "pi-s1",
		Prompt:    "ask_q",
		ExtraEnv:  map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-1"},
		MCPEnv:    map[string]string{"PEBBLE_API_TOKEN": "tok-1"},
		OnQuestion: func(qCtx context.Context, _ QuestionRequest) (QuestionResponse, error) {
			if dl, ok := qCtx.Deadline(); ok {
				remaining = time.Until(dl)
			}
			return QuestionResponse{Answers: map[string]any{"value": true}}, nil
		},
	})
	if err != nil || resQ.Text != "answered" {
		t.Fatalf("question turn failed: res=%+v err=%v", resQ, err)
	}
	if remaining < 890*time.Second {
		t.Fatalf("expected PiHarness OnQuestion turn timeout extended to >= 900s, got remaining=%v", remaining)
	}

	// 2. PEBBLE_HOP change only -> reuses PID #1.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "pi-env", Workspace: dir, Env: map[string]string{"FOO": "1"}},
		SessionID: "pi-s1",
		Prompt:    "t2",
		ExtraEnv:  map[string]string{"PEBBLE_HOP": "2", "PEBBLE_API_TOKEN": "tok-1"},
		MCPEnv:    map[string]string{"PEBBLE_API_TOKEN": "tok-1"},
	}); err != nil {
		t.Fatalf("t2 failed: %v", err)
	}

	// 3. Token rotated -> spawns PID #2.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "pi-env", Workspace: dir, Env: map[string]string{"FOO": "1"}},
		SessionID: "pi-s1",
		Prompt:    "t3",
		ExtraEnv:  map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-2"},
		MCPEnv:    map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
	}); err != nil {
		t.Fatalf("t3 failed: %v", err)
	}

	// 4. Bot.Env updated -> spawns PID #3.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "pi-env", Workspace: dir, Env: map[string]string{"FOO": "2"}},
		SessionID: "pi-s1",
		Prompt:    "t4",
		ExtraEnv:  map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-2"},
		MCPEnv:    map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
	}); err != nil {
		t.Fatalf("t4 failed: %v", err)
	}

	raw, _ := os.ReadFile(pidLog)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 pi spawns (reuse on PEBBLE_HOP, restart on token + Bot.Env), got %d:\n%s", len(lines), raw)
	}
}

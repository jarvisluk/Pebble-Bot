package harness

import (
	"bot-hub/internal/config"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsDefaultContextWindowConvergence(t *testing.T) {
	t.Parallel()
	base := RunOptions{
		Bot:                     config.BotConfig{ID: "b1"},
		ContextWindowTokens:     config.DefaultSessionContextWindowTokens,
		AutoCompactThresholdPct: 75,
	}
	fpDefault := computePoolEnvFingerprint(base, poolDigestBase|poolDigestIncludeWindow|poolDigestIncludeMCP)

	opt128k := base
	opt128k.ContextWindowTokens = 128000
	fp128k := computePoolEnvFingerprint(opt128k, poolDigestBase|poolDigestIncludeWindow|poolDigestIncludeMCP)

	if ok, diff := isDefaultContextWindowConvergence(fpDefault, fp128k, config.DefaultSessionContextWindowTokens, 128000, false); !ok || len(diff) != 1 || diff[0] != "context_window" {
		t.Fatalf("expected 200k->128k first convergence to be allowed, got ok=%v diff=%v", ok, diff)
	}
	if ok, _ := isDefaultContextWindowConvergence(fpDefault, fp128k, config.DefaultSessionContextWindowTokens, 128000, true); ok {
		t.Fatalf("already-converged process must not skip eviction again")
	}

	opt500k := base
	opt500k.ContextWindowTokens = 500000
	fp500k := computePoolEnvFingerprint(opt500k, poolDigestBase|poolDigestIncludeWindow|poolDigestIncludeMCP)
	if ok, _ := isDefaultContextWindowConvergence(fpDefault, fp500k, config.DefaultSessionContextWindowTokens, 500000, false); ok {
		t.Fatalf("200k->500k explicit upward override must evict")
	}

	optPctChanged := opt128k
	optPctChanged.AutoCompactThresholdPct = 85
	fpPctChanged := computePoolEnvFingerprint(optPctChanged, poolDigestBase|poolDigestIncludeWindow|poolDigestIncludeMCP)
	if ok, diff := isDefaultContextWindowConvergence(fpDefault, fpPctChanged, config.DefaultSessionContextWindowTokens, 128000, false); ok || len(diff) != 2 {
		t.Fatalf("simultaneous compact_pct change must evict, got ok=%v diff=%v", ok, diff)
	}

	optEnvChanged := opt128k
	optEnvChanged.ExtraEnv = map[string]string{"FOO": "bar"}
	fpEnvChanged := computePoolEnvFingerprint(optEnvChanged, poolDigestBase|poolDigestIncludeWindow|poolDigestIncludeMCP)
	if ok, _ := isDefaultContextWindowConvergence(fpDefault, fpEnvChanged, config.DefaultSessionContextWindowTokens, 128000, false); ok {
		t.Fatalf("simultaneous env change must evict")
	}
}

func TestClaudePoolReusesOnDefaultWindowConvergence(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	spawnLog, fakeClaude := filepath.Join(tmp, "spawn.log"), filepath.Join(tmp, "claude")
	script := `#!/bin/sh
if [ "$1" = "--help" ]; then
  echo "  --autocompact <auto|tokens>"
  exit 0
fi
printf 'PID=%d\n' "$$" >> "` + spawnLog + `"
while IFS= read -r line; do
  case "$line" in
    *'"type":"user"'*)
      printf '{"type":"result","session_id":"cl-win-1","is_error":false,"result":"ok"}\n'
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakeClaude, []byte(script), 0o755))
	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()

	// Turn 1: default fallback 200000
	r1, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                     config.BotConfig{ID: "cl-win", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		SessionID:               "cl-win-1",
		Prompt:                  "turn 1",
		ContextWindowTokens:     config.DefaultSessionContextWindowTokens,
		AutoCompactThresholdPct: 75,
	})
	tbFailIf(t, err != nil || r1.Text != "ok", "turn 1 failed: res=%+v err=%v", r1, err)

	// Turn 2: converges to model's real 128000 window -> must reuse warm process
	r2, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                     config.BotConfig{ID: "cl-win", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		SessionID:               "cl-win-1",
		Prompt:                  "turn 2",
		ContextWindowTokens:     128000,
		AutoCompactThresholdPct: 75,
	})
	tbFailIf(t, err != nil || r2.Text != "ok", "turn 2 failed: res=%+v err=%v", r2, err)
	tbFailIf(t, !r2.PoolReused, "expected warm process reuse on 200k->128k natural convergence, got coldReason=%q detail=%q", r2.PoolColdReason, r2.PoolEvictDetail)

	// Turn 3: stays at 128000 -> still reused
	r3, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                     config.BotConfig{ID: "cl-win", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		SessionID:               "cl-win-1",
		Prompt:                  "turn 3",
		ContextWindowTokens:     128000,
		AutoCompactThresholdPct: 75,
	})
	tbFailIf(t, err != nil || !r3.PoolReused, "turn 3 must stay reused: res=%+v err=%v", r3, err)

	// Turn 4: explicit change to 100000 -> must evict and respawn
	r4, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                     config.BotConfig{ID: "cl-win", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		SessionID:               "cl-win-1",
		Prompt:                  "turn 4",
		ContextWindowTokens:     100000,
		AutoCompactThresholdPct: 75,
	})
	tbFailIf(t, err != nil || r4.PoolReused, "explicit window change 128k->100k must evict: res=%+v err=%v", r4, err)

	raw, _ := os.ReadFile(spawnLog)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	tbFailIf(t, len(lines) != 2, "expected exactly 2 spawns (turn 1 + turn 4), got %d:\n%s", len(lines), raw)
}

func TestCodexPoolReusesOnDefaultWindowConvergence(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	spawnLog, fakeCodex := filepath.Join(tmp, "spawn.log"), filepath.Join(tmp, "codex")
	script := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "app-server"
  exit 0
fi
printf 'PID=%d\n' "$$" >> "` + spawnLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"serverInfo":{"name":"codex","version":"1.0"}}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"thread":{"id":"cx-win-1","model":"gpt-5.4","modelProvider":"openai"}}}\n' "$id"
      ;;
    *'"method":"thread/resume"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"thread":{"id":"cx-win-1","model":"gpt-5.4","modelProvider":"openai"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"turn":{"id":"t1"}}}\n' "$id"
      printf '{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"delta":"ok"}}\n'
      printf '{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"id":"t1","status":"completed"}}}\n'
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakeCodex, []byte(script), 0o755))
	h := &CodexHarness{binary: fakeCodex, appServerSupported: map[string]bool{fakeCodex: true}}
	defer h.Close()

	r1, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                     config.BotConfig{ID: "cx-win", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Prompt:                  "turn 1",
		ContextWindowTokens:     config.DefaultSessionContextWindowTokens,
		AutoCompactThresholdPct: 75,
	})
	tbFailIf(t, err != nil || r1.Text != "ok", "turn 1 failed: res=%+v err=%v", r1, err)

	r2, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                     config.BotConfig{ID: "cx-win", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		SessionID:               r1.SessionID,
		Prompt:                  "turn 2",
		ContextWindowTokens:     128000,
		AutoCompactThresholdPct: 75,
	})
	tbFailIf(t, err != nil || r2.Text != "ok", "turn 2 failed: res=%+v err=%v", r2, err)
	tbFailIf(t, !r2.PoolReused, "expected codex warm process reuse on 200k->128k natural convergence, got coldReason=%q detail=%q", r2.PoolColdReason, r2.PoolEvictDetail)

	r3, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                     config.BotConfig{ID: "cx-win", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		SessionID:               r1.SessionID,
		Prompt:                  "turn 3",
		ContextWindowTokens:     100000,
		AutoCompactThresholdPct: 75,
	})
	tbFailIf(t, err != nil || r3.PoolReused, "explicit codex window change 128k->100k must evict: res=%+v err=%v", r3, err)

	raw, _ := os.ReadFile(spawnLog)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	tbFailIf(t, len(lines) != 2, "expected exactly 2 codex spawns (turn 1 + turn 3), got %d:\n%s", len(lines), raw)
}

func TestWrapClaudeResumeErrorDoesNotOverwrapRuntimeErrors(t *testing.T) {
	t.Parallel()
	opts := RunOptions{Bot: config.BotConfig{ID: "c1"}, SessionID: "sess-valid-1"}

	nonResumeCases := []string{
		"HTTP 500 Internal Server Error",
		"unexpected EOF while reading response",
		"proxy connect tcp 127.0.0.1:7890: i/o timeout",
		"MCP server pebble exited with status 1",
		"exit status 1",
	}
	for _, detail := range nonResumeCases {
		baseErr := fmt.Errorf("claude failed for bot %q: %s", opts.Bot.ID, detail)
		got := wrapClaudeResumeError(opts, false, false, baseErr, detail)
		if errors.Is(got, ErrSessionResumeUnavailable) {
			t.Fatalf("non-resume runtime error %q must NOT be wrapped as ErrSessionResumeUnavailable", detail)
		}
	}

	resumeCases := []string{
		"No conversation found with session ID: sess-valid-1",
		"Error: session not found",
		"invalid session id: sess-valid-1",
		"could not find session sess-valid-1",
		"unknown session sess-valid-1",
	}
	for _, detail := range resumeCases {
		baseErr := fmt.Errorf("claude failed for bot %q: %s", opts.Bot.ID, detail)
		got := wrapClaudeResumeError(opts, false, false, baseErr, detail)
		if !errors.Is(got, ErrSessionResumeUnavailable) {
			t.Fatalf("explicit resume error %q MUST be wrapped as ErrSessionResumeUnavailable, got %v", detail, got)
		}
	}
}

func TestCodexThreadResumeErrorClassification(t *testing.T) {
	t.Parallel()

	// Process crash / EOF during thread/resume must NOT wipe valid session ID.
	crashErr := errors.New("codex app-server exited: exit status 1: unexpected EOF")
	if got := classifyCodexThreadResumeError("th-1", crashErr, "unexpected EOF"); errors.Is(got, ErrSessionResumeUnavailable) {
		t.Fatalf("process crash during thread/resume must not wrap ErrSessionResumeUnavailable: %v", got)
	}

	// Non-thread-missing JSON-RPC error (e.g. internal server error / MCP error) must NOT wipe valid session ID.
	internalRPC := &acpRPCError{prefix: "codex", method: "thread/resume", code: -32000, message: "internal server error: mcp bridge failed"}
	if got := classifyCodexThreadResumeError("th-1", internalRPC, ""); errors.Is(got, ErrSessionResumeUnavailable) {
		t.Fatalf("generic RPC error must not wrap ErrSessionResumeUnavailable: %v", got)
	}

	// Explicit missing/invalid thread JSON-RPC errors MUST wrap ErrSessionResumeUnavailable.
	for _, msg := range []string{"thread not found", "no rollout found for thread", "invalid threadId", "session does not exist"} {
		rpcErr := &acpRPCError{prefix: "codex", method: "thread/resume", code: -32000, message: msg}
		if got := classifyCodexThreadResumeError("th-1", rpcErr, ""); !errors.Is(got, ErrSessionResumeUnavailable) {
			t.Fatalf("RPC error %q must wrap ErrSessionResumeUnavailable, got %v", msg, got)
		}
	}

	// End-to-end: codex app-server crashing immediately on thread/resume must NOT return ErrSessionResumeUnavailable.
	acquireShellSlot(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "mock-codex-crash")
	body := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "app-server"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"serverInfo":{"name":"codex","version":"1.0"}}}\n' "$id"
      ;;
    *'"method":"thread/resume"'*)
      echo "fatal: upstream proxy closed connection" >&2
      exit 1
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: true}}
	defer h.Close()
	_, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cx-crash", Workspace: dir},
		SessionID: "th-good-1",
		Prompt:    "hello",
	})
	if err == nil {
		t.Fatalf("expected error on app-server crash")
	}
	if errors.Is(err, ErrSessionResumeUnavailable) {
		t.Fatalf("app-server crash during thread/resume must NOT return ErrSessionResumeUnavailable: %v", err)
	}
}

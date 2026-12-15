package harness

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/config"
)

func TestLineProcExitDetailIncludesExitStatusAndRedactsSecrets(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell test")
	}

	t.Run("non-zero exit without stderr preserves exit status", func(t *testing.T) {
		cmd := exec.Command("sh", "-c", "exit 42")
		lp, err := startLineProc(cmd)
		if err != nil {
			t.Fatalf("startLineProc: %v", err)
		}
		<-lp.done
		detail := lp.exitDetail()
		if !strings.Contains(detail, "42") {
			t.Fatalf("expected exitDetail to contain exit status 42, got %q", detail)
		}
	})

	t.Run("stderr secrets are redacted alongside exit status", func(t *testing.T) {
		cmd := exec.Command("sh", "-c", "echo 'auth failed Bearer sk-topsecret123 api_key=mysecretval' >&2; exit 7")
		lp, err := startLineProc(cmd)
		if err != nil {
			t.Fatalf("startLineProc: %v", err)
		}
		<-lp.done
		detail := lp.exitDetail()
		if !strings.Contains(detail, "7") {
			t.Fatalf("expected exitDetail to include exit status 7, got %q", detail)
		}
		if strings.Contains(detail, "sk-topsecret123") || strings.Contains(detail, "mysecretval") {
			t.Fatalf("expected secrets to be redacted in exitDetail, got %q", detail)
		}
		if !strings.Contains(detail, "[REDACTED]") {
			t.Fatalf("expected [REDACTED] marker in exitDetail, got %q", detail)
		}
	})
}

func TestReadOnlyMCPToolAllowedInPlanAndUnattendedAsk(t *testing.T) {
	// Antigravity often reports MCP tools with kind="execute" (normalized to "shell").
	if !IsReadOnlyTool(NormalizeToolKind("execute", "mcp__pebble__recall_memory"), "mcp__pebble__recall_memory") {
		t.Fatal("expected mcp__pebble__recall_memory to be classified as read-only even when rawKind=execute")
	}
	if !IsReadOnlyTool("shell", "pebble.task_read") {
		t.Fatal("expected pebble.task_read to be classified as read-only")
	}
	if IsReadOnlyTool("shell", "mcp__pebble__node_exec") {
		t.Fatal("expected mcp__pebble__node_exec NOT to be classified as read-only")
	}

	// Plan mode should allow read-only MCP tool, reject mutating MCP tool.
	planOpts := RunOptions{
		Bot:            config.BotConfig{ID: "b1", PermissionMode: config.PermissionModePlan},
		PermissionMode: config.PermissionModePlan,
	}
	if resp := ResolveApprovalDecision(context.Background(), planOpts, PermissionRequest{
		ToolName: "mcp__pebble__recall_memory",
		Kind:     "shell",
	}); resp.Decision != "allow_once" {
		t.Fatalf("expected plan mode to allow read-only MCP tool, got %+v", resp)
	}
	if resp := ResolveApprovalDecision(context.Background(), planOpts, PermissionRequest{
		ToolName: "mcp__pebble__node_exec",
		Kind:     "shell",
	}); resp.Decision != "reject" {
		t.Fatalf("expected plan mode to reject mutating MCP tool, got %+v", resp)
	}

	// Unattended ask mode (OnPermission == nil) should allow read-only MCP tool and reject mutating tools.
	unattendedAsk := RunOptions{
		Bot:            config.BotConfig{ID: "b1", PermissionMode: config.PermissionModeAsk},
		PermissionMode: config.PermissionModeAsk,
		OnPermission:   nil,
	}
	if resp := ResolveApprovalDecision(context.Background(), unattendedAsk, PermissionRequest{
		ToolName: "mcp__pebble__recall_session",
		Kind:     "shell",
	}); resp.Decision != "allow_once" {
		t.Fatalf("expected unattended ask mode to allow read-only MCP tool, got %+v", resp)
	}
	if resp := ResolveApprovalDecision(context.Background(), unattendedAsk, PermissionRequest{
		ToolName: "run_command",
		Kind:     "shell",
	}); resp.Decision != "reject" {
		t.Fatalf("expected unattended ask mode to reject run_command, got %+v", resp)
	}
}

func TestACPV2NegotiationAndStateDrivenPromptLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell fake acp server")
	}
	tmp := t.TempDir()
	logFile := filepath.Join(tmp, "v2.log")
	fakeBin := filepath.Join(tmp, "fake-acp-v2")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf 'INIT %s\n' "$line" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":2,"info":{"name":"fake-v2","version":"2.0.0"},"capabilities":{"session":{"prompt":{"image":{}}}}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-v2-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf 'PROMPT %s\n' "$line" >> "` + logFile + `"
      # In ACP v2, session/prompt returns messageId immediately (acceptance), NOT end of turn.
      printf '{"jsonrpc":"2.0","id":%s,"result":{"messageId":"msg-user-1"}}\n' "$id"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-v2-1","update":{"sessionUpdate":"state_update","state":"running"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-v2-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1","title":"read_file","status":"in_progress"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-v2-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1","status":"completed"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-v2-1","update":{"sessionUpdate":"agent_message","messageId":"m-1","content":{"type":"text","text":"hello from acp v2"}}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-v2-1","update":{"sessionUpdate":"state_update","state":"idle","stopReason":"end_turn"}}}\n'
      ;;
    *'"method":"session/close"'*)
      printf 'CLOSE %s\n' "$line" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewACPHarness(ACPOptions{
		Kind:     "fake-v2",
		Binaries: []string{fakeBin},
	})
	defer h.Close()

	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "bot-v2", Workspace: tmp, TimeoutSec: 15},
		Prompt: "ping v2",
	})
	if err != nil {
		t.Fatalf("RunTurn v2 failed: %v", err)
	}
	if res.Text != "hello from acp v2" {
		t.Fatalf("expected v2 text %q, got %q", "hello from acp v2", res.Text)
	}
	if len(res.Tools) != 1 || res.Tools[0] != "read_file" {
		t.Fatalf("expected tool [read_file], got %+v", res.Tools)
	}

	if err := h.CleanupSession(context.Background(), res.SessionID); err != nil {
		t.Fatalf("CleanupSession: %v", err)
	}

	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(rawLog)
	if !strings.Contains(logStr, `"protocolVersion":2`) {
		t.Fatalf("expected initialize to negotiate protocolVersion 2, got:\n%s", logStr)
	}
	if !strings.Contains(logStr, `"idempotencyKey":"`) {
		t.Fatalf("expected v2 session/prompt to carry idempotencyKey, got:\n%s", logStr)
	}
	if !strings.Contains(logStr, "CLOSE ") {
		t.Fatalf("expected v2 baseline session/close to be invoked on cleanup, got:\n%s", logStr)
	}
}

func TestACPV2FallbackToV1OnUnsupportedProtocolError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell fake acp server")
	}
	tmp := t.TempDir()
	logFile := filepath.Join(tmp, "fallback.log")
	fakeBin := filepath.Join(tmp, "fake-acp-strict-v1")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf 'INIT %s\n' "$line" >> "` + logFile + `"
      case "$line" in
        *'"protocolVersion":2'*)
          printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32022,"message":"unsupported protocol version"}}\n' "$id"
          ;;
        *)
          printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":false}}}\n' "$id"
          ;;
      esac
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-v1-fallback"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-v1-fallback","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"fallback v1 ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewACPHarness(ACPOptions{
		Kind:     "fake-strict-v1",
		Binaries: []string{fakeBin},
	})
	defer h.Close()

	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "bot-v1-fb", Workspace: tmp, TimeoutSec: 15},
		Prompt: "ping v1",
	})
	if err != nil {
		t.Fatalf("RunTurn v1 fallback failed: %v", err)
	}
	if res.Text != "fallback v1 ok" {
		t.Fatalf("expected %q, got %q", "fallback v1 ok", res.Text)
	}

	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(rawLog)
	if !strings.Contains(logStr, `"protocolVersion":2`) || !strings.Contains(logStr, `"protocolVersion":1`) {
		t.Fatalf("expected v2 attempt followed by v1 fallback, got:\n%s", logStr)
	}
}

func TestDshACPV2AndSilentSettle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell fake dsh server")
	}
	oldGrace := acpSilentSettleGrace
	acpSilentSettleGrace = 120 * time.Millisecond
	defer func() { acpSilentSettleGrace = oldGrace }()

	tmp := t.TempDir()
	fakeDsh := filepath.Join(tmp, "fake-dsh-v2")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":2,"info":{"name":"dsh","version":"2.0.0"},"capabilities":{"session":{}}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"dsh-v2-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"messageId":"msg-1"}}\n' "$id"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"dsh-v2-1","update":{"sessionUpdate":"state_update","state":"running"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"dsh-v2-1","update":{"sessionUpdate":"agent_message","messageId":"m-1","content":{"type":"text","text":"NO_REPLY"}}}}\n'
      # Deliberately omit state_update: idle to verify ephemeral silent-settle fallback in v2 mode.
      sleep 5
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &DshHarness{binary: fakeDsh}
	defer h.Close()

	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "dsh-v2-bot", Workspace: tmp, TimeoutSec: 5},
		Prompt:    "routine check",
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("expected dsh v2 ephemeral NO_REPLY to settle cleanly, got: %v", err)
	}
	if strings.TrimSpace(res.Text) != "NO_REPLY" {
		t.Fatalf("expected NO_REPLY, got %q", res.Text)
	}
}

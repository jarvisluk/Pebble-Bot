package harness

import (
	"bot-hub/internal/config"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLineProcExitDetailIncludesExitStatusAndRedactsSecrets(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell test")
	}
	t.Run("non-zero exit without stderr preserves exit status", func(t *testing.T) {
		cmd := exec.Command("sh", "-c", "exit 42")
		lp := tbVal(startLineProc(cmd))(t, "startLineProc: %v")
		<-lp.done
		detail := lp.exitDetail()
		tbFailIf(t, !strings.Contains(detail, "42"), "expected exitDetail to contain exit status 42, got %q", detail)
	})
	t.Run("stderr secrets are redacted alongside exit status", func(t *testing.T) {
		cmd := exec.Command("sh", "-c", "echo 'auth failed Bearer sk-topsecret123 api_key=mysecretval' >&2; exit 7")
		lp := tbVal(startLineProc(cmd))(t, "startLineProc: %v")
		<-lp.done
		detail := lp.exitDetail()
		tbFailIf(t, !strings.Contains(detail, "7"), "expected exitDetail to include exit status 7, got %q", detail)
		tbFailIf(t, strings.Contains(detail, "sk-topsecret123") || strings.Contains(detail, "mysecretval"), "expected secrets to be redacted in exitDetail, got %q", detail)
		tbFailIf(t, !strings.Contains(detail, "[REDACTED]"), "expected [REDACTED] marker in exitDetail, got %q", detail)
	})
}
func TestReadOnlyMCPToolAllowedInPlanAndUnattendedAsk(t *testing.T) {
	tbFailNowIf(t, !IsReadOnlyTool(NormalizeToolKind("execute", "mcp__pebble__recall_memory"), "mcp__pebble__recall_memory"), "expected mcp__pebble__recall_memory to be classified as read-only even when rawKind=execute")
	tbFailNowIf(t, !IsReadOnlyTool("shell", "pebble.task_read"), "expected pebble.task_read to be classified as read-only")
	tbFailNowIf(t, IsReadOnlyTool("shell", "mcp__pebble__node_exec"), "expected mcp__pebble__node_exec NOT to be classified as read-only")
	planOpts := RunOptions{Bot: config.BotConfig{ID: "b1", PermissionMode: config.PermissionModePlan}, PermissionMode: config.PermissionModePlan}
	if resp := ResolveApprovalDecision(context.Background(), planOpts, PermissionRequest{ToolName: "mcp__pebble__recall_memory", Kind: "shell"}); resp.Decision != "allow_once" {
		t.Fatalf("expected plan mode to allow read-only MCP tool, got %+v", resp)
	}
	if resp := ResolveApprovalDecision(context.Background(), planOpts, PermissionRequest{ToolName: "mcp__pebble__node_exec", Kind: "shell"}); resp.Decision != "reject" {
		t.Fatalf("expected plan mode to reject mutating MCP tool, got %+v", resp)
	}
	unattendedAsk := RunOptions{Bot: config.BotConfig{ID: "b1", PermissionMode: config.PermissionModeAsk}, PermissionMode: config.PermissionModeAsk, OnPermission: nil}
	if resp := ResolveApprovalDecision(context.Background(), unattendedAsk, PermissionRequest{ToolName: "mcp__pebble__recall_session", Kind: "shell"}); resp.Decision != "allow_once" {
		t.Fatalf("expected unattended ask mode to allow read-only MCP tool, got %+v", resp)
	}
	if resp := ResolveApprovalDecision(context.Background(), unattendedAsk, PermissionRequest{ToolName: "run_command", Kind: "shell"}); resp.Decision != "reject" {
		t.Fatalf("expected unattended ask mode to reject run_command, got %+v", resp)
	}
	for _, tool := range []string{
		"web_search", "web_fetch", "webfetch", "websearch", "search_web", "read_url_content",
		"mcp__pebble__vault_list", "list_vault_items", "desktop_targets", "desktop_focus",
		"bot_list", "list_intranet_services", "task_status", "task_read", "ripple_status", "ripple_read",
		"send_card", "mcp__pebble__secret_request", "request_secret", "desktop_takeover", "request_takeover", "AskUserQuestion",
	} {
		tbFailIf(t, !IsReadOnlyTool("", tool), "expected %q to be allowed by IsReadOnlyTool", tool)
		if resp := ResolveApprovalDecision(context.Background(), planOpts, PermissionRequest{ToolName: tool}); resp.Decision != "allow_once" {
			t.Fatalf("expected plan mode to allow %q, got %+v", tool, resp)
		}
		if resp := ResolveApprovalDecision(context.Background(), unattendedAsk, PermissionRequest{ToolName: tool}); resp.Decision != "allow_once" {
			t.Fatalf("expected unattended ask mode to allow %q, got %+v", tool, resp)
		}
	}
}
func TestACPV2NegotiationAndStateDrivenPromptLifecycle(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("unix shell fake acp server")
	}
	tmp := t.TempDir()
	logFile, fakeBin := filepath.Join(tmp, "v2.log"), filepath.Join(tmp, "fake-acp-v2")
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
	tbMust(t, os.WriteFile(fakeBin, []byte(script), 0o755))
	h := NewACPHarness(ACPOptions{Kind: "fake-v2", Binaries: []string{fakeBin}})
	defer h.Close()
	res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "bot-v2", Workspace: tmp, TimeoutSec: 15}, Prompt: "ping v2"}))(t, "RunTurn v2 failed: %v")
	tbFailIf(t, res.Text != "hello from acp v2", "expected v2 text %q, got %q", "hello from acp v2", res.Text)
	if len(res.Tools) != 1 || res.Tools[0] != "read_file" {
		t.Fatalf("expected tool [read_file], got %+v", res.Tools)
	}
	tbMustf(t, h.CleanupSession(context.Background(), res.SessionID), "CleanupSession: %v")
	rawLog := tbVal(os.ReadFile(logFile))(t)
	logStr := string(rawLog)
	tbFailIf(t, !strings.Contains(logStr, `"protocolVersion":2`), "expected initialize to negotiate protocolVersion 2, got:\n%s", logStr)
	tbFailIf(t, !strings.Contains(logStr, `"idempotencyKey":"`), "expected v2 session/prompt to carry idempotencyKey, got:\n%s", logStr)
	tbFailIf(t, !strings.Contains(logStr, "CLOSE "), "expected v2 baseline session/close to be invoked on cleanup, got:\n%s", logStr)
}
func TestACPV2FallbackToV1OnUnsupportedProtocolError(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("unix shell fake acp server")
	}
	tmp := t.TempDir()
	logFile, fakeBin := filepath.Join(tmp, "fallback.log"), filepath.Join(tmp, "fake-acp-strict-v1")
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
	tbMust(t, os.WriteFile(fakeBin, []byte(script), 0o755))
	h := NewACPHarness(ACPOptions{Kind: "fake-strict-v1", Binaries: []string{fakeBin}})
	defer h.Close()
	res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "bot-v1-fb", Workspace: tmp, TimeoutSec: 15}, Prompt: "ping v1"}))(t, "RunTurn v1 fallback failed: %v")
	tbFailIf(t, res.Text != "fallback v1 ok", "expected %q, got %q", "fallback v1 ok", res.Text)
	rawLog := tbVal(os.ReadFile(logFile))(t)
	logStr := string(rawLog)
	tbFailIf(t, !strings.Contains(logStr, `"protocolVersion":2`) || !strings.Contains(logStr, `"protocolVersion":1`), "expected v2 attempt followed by v1 fallback, got:\n%s", logStr)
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
	tbMust(t, os.WriteFile(fakeDsh, []byte(script), 0o755))
	h := &DshHarness{binary: fakeDsh}
	defer h.Close()
	if res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dsh-v2-bot", Workspace: tmp, TimeoutSec: 5}, Prompt: "routine check", Ephemeral: true}))(t, "expected dsh v2 ephemeral NO_REPLY to settle cleanly, got: %v"); strings.TrimSpace(res.Text) != "NO_REPLY" {
		t.Fatalf("expected NO_REPLY, got %q", res.Text)
	}
}

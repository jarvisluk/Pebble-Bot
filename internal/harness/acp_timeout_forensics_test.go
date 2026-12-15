package harness

import (
	"bot-hub/internal/config"
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAgyACPEphemeralSilentReplySettleFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh")
	}
	origGrace := acpSilentSettleGrace
	acpSilentSettleGrace = 120 * time.Millisecond
	t.Cleanup(func() { acpSilentSettleGrace = origGrace })

	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	fakeBin := filepath.Join(tmp, "fake-agy.sh")
	script := `#!/bin/sh
gemini_dir=""
while [ $# -gt 0 ]; do
  case "$1" in
    --gemini-dir) gemini_dir="$2"; shift 2 ;;
    *) shift ;;
  esac
done
if [ -n "$gemini_dir" ]; then
  mkdir -p "$gemini_dir/pebble-acp/log"
  printf 'I1215 09:01:17.100 agy_acp] streaming NO_REPLY with Bearer secret-token-123\n' > "$gemini_dir/pebble-acp/log/acp-server-test.log"
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-hang-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-hang-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1","title":"pebble routine list","status":"in_progress"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-hang-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1","title":"pebble routine list","status":"completed"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-hang-1","update":{"sessionUpdate":"agent_message_chunk","messageId":"m-1","content":{"type":"text","text":"NO_REPLY"}}}}\n'
      # Simulate post-output ACP hang: never emit session/prompt JSON-RPC response.
      sleep 30
      ;;
    *'"method":"session/cancel"'*)
      exit 0
      ;;
  esac
done
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	origWriter := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origWriter) })

	h := NewAgyHarness()
	h.binary = fakeBin
	h.acpSupported = map[string]bool{fakeBin: true}
	defer h.Close()

	start := time.Now()
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:             "pebble",
			Workspace:      ws,
			PermissionMode: config.PermissionModeAuto,
			TimeoutSec:     5,
		},
		Prompt:    "morning inspection",
		Ephemeral: true,
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected silent settle fallback to succeed, got err=%v (elapsed=%s)", err, elapsed)
	}
	if res == nil || strings.TrimSpace(res.Text) != "NO_REPLY" {
		t.Fatalf("expected NO_REPLY result, got %+v", res)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected quick silent settle (<2s), took %s", elapsed)
	}
	logged := logBuf.String()
	if !strings.Contains(logged, "silent_settle_fallback") {
		t.Fatalf("expected silent_settle_fallback diagnostic log, got:\n%s", logged)
	}
	if !strings.Contains(logged, "acp-server-test.log") {
		t.Fatalf("expected agy acp log tail captured before temp cleanup, got:\n%s", logged)
	}
	if strings.Contains(logged, "secret-token-123") {
		t.Fatalf("expected bearer token redacted in log output, got:\n%s", logged)
	}
}

func TestACPSilentSettleDoesNotTriggerWithOpenToolCall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh")
	}
	origGrace := acpSilentSettleGrace
	acpSilentSettleGrace = 80 * time.Millisecond
	t.Cleanup(func() { acpSilentSettleGrace = origGrace })

	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	fakeBin := filepath.Join(tmp, "fake-acp.sh")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-open-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-open-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-open","title":"slow_probe","status":"in_progress"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-open-1","update":{"sessionUpdate":"agent_message_chunk","messageId":"m-1","content":{"type":"text","text":"NO_REPLY"}}}}\n'
      sleep 0.25
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-open-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-open","title":"slow_probe","status":"completed"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-open-1","update":{"sessionUpdate":"agent_message_chunk","messageId":"m-2","content":{"type":"text","text":"Actual alert"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewACPHarness(ACPOptions{Kind: "fake-acp", Label: "Fake ACP", Binaries: []string{fakeBin}})
	defer h.Close()

	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:             "ops",
			Workspace:      ws,
			PermissionMode: config.PermissionModeAuto,
			TimeoutSec:     5,
		},
		Prompt:    "check",
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res == nil || strings.TrimSpace(res.Text) != "Actual alert" {
		t.Fatalf("expected full reply after open tool completed, got %+v", res)
	}
}

func TestAgyACPTimeoutCapturesForensicsBeforeTempCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test uses POSIX sh")
	}
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	fakeBin := filepath.Join(tmp, "fake-agy-timeout.sh")
	script := `#!/bin/sh
gemini_dir=""
while [ $# -gt 0 ]; do
  case "$1" in
    --gemini-dir) gemini_dir="$2"; shift 2 ;;
    *) shift ;;
  esac
done
if [ -n "$gemini_dir" ]; then
  mkdir -p "$gemini_dir/pebble-acp/log"
  printf 'E1215 09:01:17.200 rpc] waiting on upstream mcp response\n' > "$gemini_dir/pebble-acp/log/acp-server-timeout.log"
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-to-forensics"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-to-forensics","update":{"sessionUpdate":"tool_call","toolCallId":"tc-slow","title":"slow_mcp_tool","status":"in_progress"}}}\n'
      echo "stderr hint: mcp transport stalled" >&2
      sleep 10
      ;;
  esac
done
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	origWriter := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origWriter) })

	h := NewAgyHarness()
	h.binary = fakeBin
	h.acpSupported = map[string]bool{fakeBin: true}
	defer h.Close()

	_, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:             "pebble",
			Workspace:      ws,
			PermissionMode: config.PermissionModeAuto,
			TimeoutSec:     1,
		},
		Prompt:    "check timeout forensics",
		Ephemeral: true,
	})
	if err == nil || !strings.Contains(err.Error(), `timed out after 1s`) {
		t.Fatalf("expected 1s timeout error, got %v", err)
	}
	logged := logBuf.String()
	for _, want := range []string{
		"prompt timeout",
		"openTools=[slow_mcp_tool]",
		"lastUpdate=tool_call",
		"mcp transport stalled",
		"acp-server-timeout.log",
		"waiting on upstream mcp response",
	} {
		if !strings.Contains(logged, want) {
			t.Fatalf("expected %q in timeout forensic log, got:\n%s", want, logged)
		}
	}
}

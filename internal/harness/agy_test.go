package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAgyHarnessRunTurnAndWorkspaceFiles(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(filepath.Join(ws, ".agents"), 0o755))
	tbMust(t, os.MkdirAll(filepath.Join(ws, ".agents", "rules"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(ws, ".agents", "mcp_config.json"), []byte(`{"mcpServers":{"keep":{"command":"echo"},"bot-hub":{"command":"/old/bot-hub"}}}`), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(ws, ".agents", "rules", "bot-hub.md"), []byte("legacy rule"), 0o644))
	instPath := filepath.Join(tmp, "PEBBLE.md")
	tbMust(t, os.WriteFile(instPath, []byte("# Pebble Platform Guide\n- Stay focused.\n"), 0o644))
	fakeAgy := filepath.Join(tmp, "agy")
	script := `#!/bin/sh
if [ "$1" = "models" ]; then
  echo "Fetching available models..."
  echo "gemini-4-neon-medium	Gemini 4 Neon (Medium)"
  echo "claude-sonnet-5-5-medium	Claude Sonnet 5.5 (Medium)"
  exit 0
fi
echo '{"event":"init","conversation_id":"conv-agy-1","init":{"cwd":"."}}'
turn=0
while IFS= read -r line; do
  turn=$((turn + 1))
  if [ "$turn" = "1" ]; then
    echo '{"event":"step_update","step_update":{"conversation_id":"conv-agy-1","step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"run_command"}}'
    echo '{"event":"step_update","step_update":{"conversation_id":"conv-agy-1","step_index":1,"state":"DONE","step_type":"tool","tool_name":"run_command"}}'
    echo '{"event":"step_update","step_update":{"conversation_id":"conv-agy-1","step_index":2,"state":"ACTIVE","step_type":"agent_response","text_delta":"Hel"}}'
    echo '{"event":"step_update","step_update":{"conversation_id":"conv-agy-1","step_index":2,"state":"DONE","step_type":"agent_response","text_delta":"lo"}}'
    echo '{"event":"result","result":{"conversation_id":"conv-agy-1","status":"SUCCESS","response":"Hello","usage":{"input_tokens":100,"output_tokens":20,"cache_read_tokens":50}}}'
  else
    echo '{"event":"step_update","step_update":{"conversation_id":"conv-agy-1","step_index":3,"state":"DONE","step_type":"agent_response","text_delta":"World"}}'
    echo '{"event":"result","result":{"conversation_id":"conv-agy-1","status":"SUCCESS","response":"World","usage":{"input_tokens":130,"output_tokens":35,"cache_read_tokens":120}}}'
  fi
done
`
	tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
	t.Setenv("AGY_BIN", fakeAgy)
	h := NewAgyHarness()
	h.acpSupported = map[string]bool{fakeAgy: false}
	t.Cleanup(h.Close)
	models, err := h.Models(context.Background())
	tbMust(t, err)
	tbFailIf(t, len(models) != 2 || models[0] != "gemini-4-neon-medium" || models[1] != "claude-sonnet-5-5-medium", "unexpected models: %+v", models)
	var streamed strings.Builder
	var tools []string
	res1, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws, Model: "gemini-4-neon-medium"}, Prompt: "hi", PlatformInstructionsPath: instPath, MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "dev"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-123"}, OnText: func(c string) { streamed.WriteString(c) }, OnToolUse: func(name string) { tools = append(tools, name) }})
	tbMust(t, err)
	if res1.SessionID != "conv-agy-1" || res1.Text != "Hello" || streamed.String() != "Hello" {
		t.Fatalf("unexpected turn 1 result: %+v streamed=%q", res1, streamed.String())
	}
	tbFailIf(t, len(tools) != 1 || tools[0] != "run_command", "expected tool run_command once, got %+v", tools)
	tbFailIf(t, res1.Usage.InputTokens != 100 || res1.Usage.OutputTokens != 20 || res1.Usage.CacheReadTokens != 50, "unexpected turn 1 usage: %+v", res1.Usage)
	res2, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws, Model: "gemini-4-neon-medium"}, SessionID: res1.SessionID, Prompt: "next", MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "dev"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-123"}})
	tbMust(t, err)
	tbFailIf(t, res2.Text != "World" || res2.Usage.InputTokens != 30 || res2.Usage.OutputTokens != 15 || res2.Usage.CacheReadTokens != 70, "unexpected turn 2 result: %+v", res2)
	mcpRaw, err := os.ReadFile(filepath.Join(ws, ".agents", "mcp_config.json"))
	tbMust(t, err)
	info, err := os.Stat(filepath.Join(ws, ".agents", "mcp_config.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on mcp_config.json, got %v (err=%v)", info.Mode().Perm(), err)
	}
	var mcpDoc map[string]map[string]any
	tbMust(t, json.Unmarshal(mcpRaw, &mcpDoc))
	tbFailIf(t, mcpDoc["mcpServers"]["keep"] == nil || mcpDoc["mcpServers"]["pebble"] == nil || mcpDoc["mcpServers"]["bot-hub"] != nil, "unexpected mcp_config.json: %s", mcpRaw)
	ruleRaw, err := os.ReadFile(filepath.Join(ws, ".agents", "rules", "pebble.md"))
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(string(ruleRaw), "trigger: always_on") || !strings.Contains(string(ruleRaw), "Stay focused."), "unexpected rule file:\n%s", ruleRaw)
	if _, err := os.Stat(filepath.Join(ws, ".agents", "rules", "bot-hub.md")); !os.IsNotExist(err) {
		t.Fatalf("expected legacy .agents/rules/bot-hub.md removed, got err=%v", err)
	}
}
func TestAgyHarnessResolvesBinaryOnDemand(t *testing.T) {
	t.Setenv("AGY_BIN", "")
	h := NewAgyHarnessWithStateDir(t.TempDir())
	if h.binary != "agy" {
		t.Fatalf("expected NewAgyHarnessWithStateDir to store uncached binary name %q when AGY_BIN is unset, got %q", "agy", h.binary)
	}
	binDir := t.TempDir()
	fakeAgy := filepath.Join(binDir, "agy-new")
	tbMust(t, os.WriteFile(fakeAgy, []byte("#!/bin/sh\nexit 0\n"), 0o755))
	t.Setenv("AGY_BIN", fakeAgy)
	if got := h.effectiveBinary(); got != fakeAgy {
		t.Fatalf("expected effectiveBinary() to pick up updated AGY_BIN %q on demand, got %q", fakeAgy, got)
	}
}

func TestAgyModelsStripsSpinner(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	fakeAgy, script := filepath.Join(tmp, "agy"), "#!/bin/sh\n"+"printf '\\r⠋ Fetching available models...\\r⠙ Fetching available models...\\rgemini-4-neon-high             Gemini 4 Neon (High)\\n'\n"+"printf 'claude-opus-5-5-high           Claude Opus 5.5 (High)\\n'\n"
	tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
	h := &AgyHarness{binary: fakeAgy}
	models := tbVal(h.Models(context.Background()))(t)
	tbFailIf(t, len(models) != 2 || models[0] != "gemini-4-neon-high" || models[1] != "claude-opus-5-5-high", "unexpected parsed agy models: %#v", models)
	names := h.ModelDisplayNames(context.Background())
	tbFailIf(t, names["gemini-4-neon-high"] != "Gemini 4 Neon (High)" || names["claude-opus-5-5-high"] != "Claude Opus 5.5 (High)", "unexpected parsed agy display names: %#v", names)
}
func TestAgyEphemeralDoesNotReuseOrPollutePool(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	pidLog, fakeAgy := filepath.Join(tmp, "pids.log"), filepath.Join(tmp, "agy")
	script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  exit 1
fi
echo "$$:$*" >> ` + pidLog + `
while IFS= read -r line; do
  echo '{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","response":"ok"}}'
done
`
	tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
	h := &AgyHarness{binary: fakeAgy, acpSupported: map[string]bool{fakeAgy: false}}
	defer h.Close()
	tbMust(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws}, SessionID: "conv-1", Prompt: "main"})))
	tbMust(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws}, SessionID: "conv-1", Ephemeral: true, Prompt: "routine"})))
	tbMust(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws}, SessionID: "conv-1", Prompt: "main2"})))
	raw := tbVal(os.ReadFile(pidLog))(t)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	tbFailIf(t, len(lines) != 2, "expected 2 process launches (1 persistent + 1 ephemeral), got %d:\n%s", len(lines), raw)
	if !strings.Contains(lines[0], "--conversation conv-1") {
		t.Fatalf("expected persistent launch to include --conversation, got %q", lines[0])
	}
	if strings.Contains(lines[1], "--conversation") {
		t.Fatalf("expected ephemeral launch to omit --conversation, got %q", lines[1])
	}
}
func TestAgyACPPermissionModesAndApproval(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	logFile, pidLog, fakeAgy := filepath.Join(tmp, "acp-events.log"), filepath.Join(tmp, "acp-pids.log"), filepath.Join(tmp, "agy")
	script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Start the Agent Client Protocol (ACP) stdio server"
  exit 0
fi
echo "PID:$$ ARGS:$*" >> "` + pidLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      echo "RESUME:$line" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"not found"}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      echo "NEW:$line" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-acp-1","modes":{"currentModeId":"default","availableModes":[{"id":"default"},{"id":"accept-edits"},{"id":"auto"},{"id":"plan"}]},"models":{"currentModelId":"gemini-4-neon-medium"}}}\n' "$id"
      ;;
    *'"method":"session/set_mode"'*)
      echo "SET_MODE:$line" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      echo "SET_MODEL:$line" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/cancel"'*)
      echo "CANCEL:$line" >> "` + logFile + `"
      ;;
    *'"method":"session/prompt"'*)
      echo "PROMPT:$line" >> "` + logFile + `"
      if printf '%s' "$line" | grep -q "trigger_perm"; then
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"audit","description":"Audit code"}]}}}\n'
        printf '{"jsonrpc":"2.0","id":"perm-str-1","method":"session/request_permission","params":{"sessionId":"agy-acp-1","options":[{"optionId":"allow","kind":"allow_once","name":"Allow"},{"optionId":"deny","kind":"reject_once","name":"Deny"}],"toolCall":{"toolCallId":"tc-1","name":"run_command","kind":"execute","title":"Run shell","args":{"command":"echo ok","api_key":"secret-val"}}}}\n'
        IFS= read -r permResp
        echo "PERM_RESP:$permResp" >> "` + logFile + `"
      fi
      if printf '%s' "$line" | grep -q "trigger_hang"; then
        printf '{"jsonrpc":"2.0","id":"perm-hang","method":"session/request_permission","params":{"sessionId":"agy-acp-1","options":[{"optionId":"allow","kind":"allow_once","name":"Allow"}],"toolCall":{"toolCallId":"tc-2","name":"run_command","kind":"execute","args":{"command":"sleep 10"}}}}\n'
        while IFS= read -r extra; do
          echo "AFTER_HANG:$extra" >> "` + logFile + `"
          if printf '%s' "$extra" | grep -q '"method":"session/cancel"'; then
            printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"cancelled"}}\n' "$id"
            exit 0
          fi
        done
      fi
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"tool_call","kind":"execute","title":"run_command"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"acp ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","usage":{"inputTokens":12,"outputTokens":8,"cachedReadTokens":4}}}\n' "$id"
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
	h := NewAgyHarness()
	h.binary, h.acpSupported = fakeAgy, map[string]bool{fakeAgy: true}
	defer h.Close()
	caps := h.PermissionCapabilities()
	tbFailIf(t, !caps.InteractiveApproval || !caps.SupportsAllowAlways || len(caps.Modes) != 3, "unexpected PermissionCapabilities: %+v", caps)
	imgPath := filepath.Join(tmp, "tiny.png")
	tbMust(t, os.WriteFile(imgPath, []byte("\x89PNG\r\n\x1a\n"), 0o644))
	res1, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws, Model: "gemini-4-neon-medium", PermissionMode: "edit"}, Prompt: "first", Attachments: []Attachment{{ID: "img1", Kind: "image", Name: "tiny.png", MimeType: "image/png", Path: imgPath}}})
	tbFailIf(t, err != nil, "turn 1 error: %v", err)
	tbFailIf(t, res1.SessionID != "agy-acp-1" || res1.Usage.InputTokens != 12 || res1.Usage.OutputTokens != 8 || res1.Usage.CacheReadTokens != 4, "unexpected turn 1 result: %+v", res1)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws, Model: "gemini-4-neon-medium", PermissionMode: config.PermissionModePlan}, SessionID: res1.SessionID, Prompt: "plan step"})), "turn 2 error: %v")
	var gotReq PermissionRequest
	res3, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "dev", Workspace: ws, Model: "gemini-4-neon-medium", PermissionMode: config.PermissionModeAsk}, SessionID: res1.SessionID, Prompt: "trigger_perm",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			gotReq = req
			return PermissionResponse{Decision: "allow_once"}, nil
		},
	})
	tbFailIf(t, err != nil, "turn 3 error: %v", err)
	tbFailIf(t, res3.Text != "acp ok" || gotReq.Kind != "shell" || gotReq.RawInput["api_key"] != "[REDACTED]", "unexpected turn 3 result/perm: res=%+v req=%+v", res3, gotReq)
	cmds := tbVal(h.ListCommands(context.Background(), config.BotConfig{ID: "dev", Workspace: ws}))(t)
	assertHasCommand(t, cmds, "audit")
	pidRaw := tbVal(os.ReadFile(pidLog))(t)
	pidLines := strings.Split(strings.TrimSpace(string(pidRaw)), "\n")
	tbFailIf(t, len(pidLines) != 1, "expected 1 pooled ACP process across legacy edit->plan->ask switches, got %d:\n%s", len(pidLines), pidRaw)
	if strings.Contains(pidLines[0], "--dangerously-skip-permissions") {
		t.Fatalf("non-auto ACP launch must not pass --dangerously-skip-permissions: %s", pidLines[0])
	}
	evtRaw, _ := os.ReadFile(logFile)
	evtStr := string(evtRaw)
	for _, want := range []string{`"type":"image"`, `"modeId":"default"`, `"modeId":"plan"`, `"id":"perm-str-1"`, `"optionId":"allow"`} {
		tbFailIf(t, !strings.Contains(evtStr, want), "expected %q in ACP log, got:\n%s", want, evtStr)
	}
	tbFailIf(t, strings.Contains(evtStr, `"modeId":"accept-edits"`), "unexpected legacy accept-edits modeId in ACP log:\n%s", evtStr)
	turnCtx, cancelTurn := context.WithCancel(context.Background())
	permStarted := make(chan struct{})
	go func() {
		<-permStarted
		cancelTurn()
	}()
	_, intErr := h.RunTurn(turnCtx, RunOptions{
		Bot: config.BotConfig{ID: "dev", Workspace: ws, PermissionMode: config.PermissionModeAsk}, SessionID: res1.SessionID, Prompt: "trigger_hang",
		OnPermission: func(pCtx context.Context, _ PermissionRequest) (PermissionResponse, error) {
			close(permStarted)
			<-pCtx.Done()
			return PermissionResponse{Decision: "cancelled"}, pCtx.Err()
		},
	})
	tbFailIf(t, intErr == nil || !strings.Contains(intErr.Error(), "interrupted"), "expected interrupted error, got %v", intErr)
}
func TestAgyACPSetsModelAndIsolatesEphemeral(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	fakeAgy, logFile := filepath.Join(tmp, "agy"), filepath.Join(tmp, "acp.log")
	agyScript := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Agent Client Protocol"
  exit 0
fi
echo "LAUNCH:$*" >> "` + logFile + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      echo "NEW" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-1"}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      echo "RESUME" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-1"}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      echo "SET_MODEL:$line" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"via acp"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakeAgy, []byte(agyScript), 0o755))
	h := NewAgyHarness()
	h.binary, h.acpSupported = fakeAgy, map[string]bool{fakeAgy: true}
	defer h.Close()
	res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws, Model: "claude-opus", PermissionMode: config.PermissionModeAuto}, Prompt: "hi"}))(t, "acp RunTurn failed: %v")
	tbFailIf(t, res.Text != "via acp", "unexpected text: %q", res.Text)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws, Model: "claude-opus", PermissionMode: config.PermissionModeAuto}, SessionID: "acp-1", Ephemeral: true, Prompt: "routine"})), "ephemeral Turn failed: %v")
	raw, _ := os.ReadFile(logFile)
	s := string(raw)
	tbFailIf(t, !strings.Contains(s, "SET_MODEL:"), "expected session/set_model to be called:\n%s", s)
	tbFailIf(t, !strings.Contains(s, "LAUNCH:acp --dangerously-skip-permissions"), "expected direct agy acp launch with --dangerously-skip-permissions:\n%s", s)
	tbFailIf(t, strings.Contains(s, "RESUME"), "ephemeral turn must not call session/resume:\n%s", s)
}
func TestAgyStreamJSONFallback(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	argsLog, fakeAgy := filepath.Join(tmp, "args.log"), filepath.Join(tmp, "agy")
	script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "agy acp"
  exit 0
fi
echo "ARGS:$*" >> "` + argsLog + `"
echo '{"event":"init","conversation_id":"fallback-1"}'
while IFS= read -r line; do
  echo '{"event":"result","result":{"conversation_id":"fallback-1","status":"SUCCESS","response":"fallback ok"}}'
done
`
	tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
	h := NewAgyHarness()
	h.binary = fakeAgy
	defer h.Close()
	editRes, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws, PermissionMode: "edit"}, Prompt: "hi"})
	if err != nil {
		t.Fatalf("expected legacy stream-json fallback to degrade edit/ask mode safely without hard-aborting, got err=%v", err)
	}
	tbFailIf(t, editRes.Text != "fallback ok", "unexpected edit fallback result: %+v", editRes)
	if raw, _ := os.ReadFile(argsLog); strings.Contains(string(raw), "--mode auto") || strings.Contains(string(raw), "--dangerously-skip-permissions") {
		t.Fatalf("legacy stream-json must never map ask/edit to --mode auto or bypass, got:\n%s", raw)
	}
	res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws, PermissionMode: config.PermissionModePlan}, Prompt: "hi"}))(t, "fallback plan RunTurn failed: %v")
	tbFailIf(t, res.Text != "fallback ok" || res.SessionID != "fallback-1", "unexpected fallback result: %+v", res)
	raw, _ := os.ReadFile(argsLog)
	tbFailIf(t, !strings.Contains(string(raw), "--mode plan"), "expected fallback stream-json for plan mode to pass --mode plan, got:\n%s", raw)
	tbFailIf(t, strings.Contains(string(raw), "accept-edits") || strings.Contains(string(raw), "--mode auto"), "unexpected auto/accept-edits flag in plan fallback:\n%s", raw)
}
func TestAgyTransientProbeTimeoutAndCancelDoNotPoisonACPCache(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	t.Run(
		"probe ctx cancel does not cache false or fall back to stream-json",
		func(t *testing.T) {
			tmp := t.TempDir()
			ws := filepath.Join(tmp, "ws")
			tbMust(t, os.MkdirAll(ws, 0o755))
			streamMarker, fakeAgy := filepath.Join(tmp, "stream-called"), filepath.Join(tmp, "agy-cancel")
			script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  sleep 5
  echo "Agent Client Protocol"
  exit 0
fi
: > "` + streamMarker + `"
exit 1
`
			tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
			h := NewAgyHarness()
			h.binary = fakeAgy
			defer h.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
			defer cancel()
			tbFailNowIf(t, tbDrop1(h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws, PermissionMode: config.PermissionModeAsk}, Prompt: "hi"})) == nil, "expected error when ctx cancels during ACP probe")
			if _, err := os.Stat(streamMarker); !os.IsNotExist(err) {
				t.Fatal("cancelled ACP probe must never fall back to legacy stream-json")
			}
			h.acpProbeMu.Lock()
			val, cached := h.acpSupported[fakeAgy]
			h.acpProbeMu.Unlock()
			tbFailNowIf(t, cached && !val, "cancelled ACP probe poisoned acpSupported cache with false")
		},
	)
	t.Run(
		"probe timeout still attempts ACP and caches true on success",
		func(t *testing.T) {
			tmp := t.TempDir()
			ws := filepath.Join(tmp, "ws")
			tbMust(t, os.MkdirAll(ws, 0o755))
			fakeAgy := filepath.Join(tmp, "agy-slow-help")
			script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  sleep 2
  echo "Agent Client Protocol"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-to-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"acp survived"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
			tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
			h := NewAgyHarness()
			h.binary, h.probeTimeout = fakeAgy, 80*time.Millisecond
			defer h.Close()
			res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws, PermissionMode: config.PermissionModeAuto}, Prompt: "hi"}))(t, "expected ACP turn to succeed after probe timeout, got %v")
			tbFailIf(t, res.Text != "acp survived", "res.Text = %q, want 'acp survived'", res.Text)
			h.acpProbeMu.Lock()
			val, cached := h.acpSupported[fakeAgy]
			h.acpProbeMu.Unlock()
			tbFailIf(t, !cached || !val, "expected acpSupported[fakeAgy]=true after successful ACP init, got cached=%v val=%v", cached, val)
		},
	)
}
func TestAgyEphemeralAndNoPoolDoNotOverwriteSharedMCPConfig(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	bot := config.BotConfig{ID: "agy-r4", Workspace: ws}
	tbMust(t, writeAgyWorkspaceFiles(ws, RunOptions{Bot: bot, MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "agy-r4"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "main-agy-token"}}))
	mcpPath := filepath.Join(ws, ".agents", "mcp_config.json")
	beforeRaw, acpLog, fakeACP := tbVal(os.ReadFile(mcpPath))(t), filepath.Join(tmp, "acp-mcp.log"), filepath.Join(tmp, "agy-acp")
	acpScript := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Agent Client Protocol"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      echo "$line" >> "` + acpLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-iso-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakeACP, []byte(acpScript), 0o755))
	hACP := &AgyHarness{binary: fakeACP, acpSupported: map[string]bool{fakeACP: true}}
	defer hACP.Close()
	for _, tc := range []struct {
		ephemeral, noPool bool
		tok               string
	}{
		{ephemeral: true, tok: "pbl_s_acp_eph"}, {noPool: true, tok: "pbl_s_acp_wrk"},
	} {
		tbMustf(t, tbDrop1(hACP.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "hi", Ephemeral: tc.ephemeral, NoPool: tc.noPool, MCPCommand: []string{"/usr/local/bin/pebble", "mcp"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": tc.tok, "PEBBLE_MCP_ROLE": "computer_use"}})), "agy ACP isolated turn failed: %v")
	}
	streamLog, fakeStream := filepath.Join(tmp, "stream-env.log"), filepath.Join(tmp, "agy-stream")
	streamScript := `#!/bin/sh
printf 'TOK=%s ROLE=%s\n' "$PEBBLE_API_TOKEN" "$PEBBLE_MCP_ROLE" >> "` + streamLog + `"
while IFS= read -r line; do
  echo '{"event":"result","result":{"conversation_id":"conv-iso","status":"SUCCESS","response":"ok"}}'
done
`
	tbMust(t, os.WriteFile(fakeStream, []byte(streamScript), 0o755))
	hStream := &AgyHarness{binary: fakeStream, acpSupported: map[string]bool{fakeStream: false}}
	defer hStream.Close()
	for _, tc := range []struct {
		ephemeral, noPool bool
		tok               string
	}{
		{ephemeral: true, tok: "pbl_s_stream_eph"}, {noPool: true, tok: "pbl_s_stream_wrk"},
	} {
		tbMustf(t, tbDrop1(hStream.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "hi", Ephemeral: tc.ephemeral, NoPool: tc.noPool, MCPCommand: []string{"/usr/local/bin/pebble", "mcp"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": tc.tok, "PEBBLE_MCP_ROLE": "computer_use"}})), "agy stream isolated turn failed: %v")
	}
	afterRaw := tbVal(os.ReadFile(mcpPath))(t)
	tbFailIf(t, string(beforeRaw) != string(afterRaw), "Ephemeral/NoPool clobbered shared .agents/mcp_config.json:\nbefore:\n%s\nafter:\n%s", beforeRaw, afterRaw)
	acpRaw, _ := os.ReadFile(acpLog)
	tbFailIf(t, !strings.Contains(string(acpRaw), "pbl_s_acp_eph") || !strings.Contains(string(acpRaw), "pbl_s_acp_wrk"), "expected ACP session/new mcpServers to carry per-run tokens, got:\n%s", acpRaw)
	streamRaw, _ := os.ReadFile(streamLog)
	tbFailIf(t, !strings.Contains(string(streamRaw), "TOK=pbl_s_stream_eph ROLE=computer_use") || !strings.Contains(string(streamRaw), "TOK=pbl_s_stream_wrk ROLE=computer_use"), "expected legacy stream-json child env to carry per-run MCPEnv, got:\n%s", streamRaw)
}
func TestAgyStreamPermissionModeMappingAndPoolKeys(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	for _, tc := range []struct {
		mode, want string
		wantErr    bool
	}{
		{mode: "", want: "--dangerously-skip-permissions"}, {mode: config.PermissionModeAuto, want: "--dangerously-skip-permissions"}, {mode: config.PermissionModePlan, want: "--mode plan"}, {mode: config.PermissionModeAsk, want: "--mode plan"}, {mode: "edit", want: "--mode plan"},
	} {
		args, err := agyStreamModeArgs(tc.mode)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("agyStreamModeArgs(%q) = %v, want error", tc.mode, args)
			}
			continue
		}
		if err != nil {
			t.Fatalf("agyStreamModeArgs(%q) unexpected err: %v", tc.mode, err)
		}
		if got := strings.Join(args, " "); got != tc.want {
			t.Fatalf("agyStreamModeArgs(%q) = %q, want %q", tc.mode, got, tc.want)
		}
	}
	tmp := t.TempDir()
	ws1, ws2 := filepath.Join(tmp, "ws1"), filepath.Join(tmp, "ws2")
	for _, d := range []string{ws1, ws2} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	pwdLog, fakeStream := filepath.Join(tmp, "pwd.log"), filepath.Join(tmp, "agy-pool")
	script := `#!/bin/sh
printf 'PID=%d PWD=%s\n' "$$" "$PWD" >> "` + pwdLog + `"
while IFS= read -r line; do
  echo '{"event":"result","result":{"conversation_id":"conv-shared","status":"SUCCESS","response":"ok"}}'
done
`
	tbMust(t, os.WriteFile(fakeStream, []byte(script), 0o755))
	h := &AgyHarness{binary: fakeStream, acpSupported: map[string]bool{fakeStream: false}}
	defer h.Close()
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws1, PermissionMode: config.PermissionModeAuto}, SessionID: "conv-shared", Prompt: "hi"})), "ws1 turn failed: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws2, PermissionMode: config.PermissionModeAuto}, SessionID: "conv-shared", Prompt: "hi"})), "ws2 turn failed: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws2, PermissionMode: config.PermissionModeAuto}, Prompt: "fresh"})), "empty-session turn failed: %v")
	raw, _ := os.ReadFile(pwdLog)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	tbFailIf(t, len(lines) != 3, "expected 3 separate process spawns across workspace/session boundaries, got %d:\n%s", len(lines), raw)
	tbFailIf(t, !strings.Contains(lines[0], ws1) || !strings.Contains(lines[1], ws2), "expected spawns in ws1 then ws2, got:\n%s", raw)
}
func TestAgyACPSetModelDeMorganFix(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	runCase := func(t *testing.T, setModelResp, setConfigResp string) (error, string) {
		t.Helper()
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		tbMust(t, os.MkdirAll(ws, 0o755))
		fakeAgy := filepath.Join(tmp, "agy-model")
		script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Agent Client Protocol"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"sid-1"}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      printf '{"jsonrpc":"2.0","id":%s,%s}\n' "$id" '` + setModelResp + `'
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%s,%s}\n' "$id" '` + setConfigResp + `'
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
		h := NewAgyHarness()
		h.binary = fakeAgy
		defer h.Close()
		p := tbVal(h.startACPProc(context.Background(), fakeAgy, RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}}, true))(t, "startACPProc failed: %v")
		defer p.kill()
		setErr := p.setModel(context.Background(), "claude-opus-4-6")
		return setErr, p.appliedModel
	}
	t.Run(
		"set_model unsupported + set_config_option real error must return error",
		func(t *testing.T) {
			err, applied := runCase(t, `"error":{"code":-32601,"message":"Method not found"}`, `"error":{"code":-32602,"message":"invalid model option"}`)
			tbFailIf(t, err == nil || !strings.Contains(err.Error(), "invalid model option"), "expected set_config_option error to propagate, got err=%v", err)
			tbFailIf(t, applied != "", "appliedModel must remain empty on error, got %q", applied)
		},
	)
	t.Run(
		"set_model real error + set_config_option unsupported must return set_model error",
		func(t *testing.T) {
			err, applied := runCase(t, `"error":{"code":-32000,"message":"unknown model"}`, `"error":{"code":-32601,"message":"Method not found"}`)
			tbFailIf(t, err == nil || !strings.Contains(err.Error(), "unknown model"), "expected set_model error to propagate, got err=%v", err)
			tbFailIf(t, applied != "", "appliedModel must remain empty on error, got %q", applied)
		},
	)
	t.Run(
		"both unsupported returns nil without caching appliedModel",
		func(t *testing.T) {
			err, applied := runCase(t, `"error":{"code":-32601,"message":"Method not found"}`, `"error":{"code":-32601,"message":"Method not found"}`)
			tbFailIf(t, err != nil, "expected nil when both methods unsupported, got %v", err)
			tbFailIf(t, applied != "", "appliedModel must not be cached when model was not applied, got %q", applied)
		},
	)
	t.Run(
		"set_model unsupported + set_config_option succeeds caches appliedModel",
		func(t *testing.T) {
			err, applied := runCase(t, `"error":{"code":-32601,"message":"Method not found"}`, `"result":{"ok":true}`)
			tbFailIf(t, err != nil, "expected nil when set_config_option succeeds, got %v", err)
			tbFailIf(t, applied != "claude-opus-4-6", "appliedModel = %q, want claude-opus-4-6", applied)
		},
	)
}
func TestResolveACPConfigModel(t *testing.T) {
	t.Parallel()
	avail := map[string]bool{"gemini-4-neon-high": true, "gemini-4-neon-medium": true, "gemini-4-neon-low": true, "gemini-4-neon": true, "deepseek-r1": true}
	if got := resolveACPConfigModel("gemini-4-neon-high", "gemini-4-neon", "medium", avail); got != "gemini-4-neon-medium" {
		t.Fatalf("composite update = %q, want gemini-4-neon-medium", got)
	}
	if got := resolveACPConfigModel("gemini-4-neon-medium", "gemini-4-neon", "", avail); got != "gemini-4-neon-medium" {
		t.Fatalf("base-only update must not downgrade composite = %q, want gemini-4-neon-medium", got)
	}
	if got := resolveACPConfigModel("gemini-4-neon-medium", "", "low", avail); got != "gemini-4-neon-low" {
		t.Fatalf("thought-only update = %q, want gemini-4-neon-low", got)
	}
	if got := resolveACPConfigModel("gemini-4-neon-medium", "deepseek-r1", "", avail); got != "deepseek-r1" {
		t.Fatalf("plain model switch = %q, want deepseek-r1", got)
	}
	c := &acpClient{appliedModel: "gemini-4-neon-medium", appliedThoughtLevel: "high", availableModels: avail}
	c.applyConfigOptions([]acpConfigOptionEntry{{ID: "model", Category: "model", CurrentValue: "gemini-4-neon"}})
	tbFailIf(t, c.appliedModel != "gemini-4-neon-medium", "stale appliedThoughtLevel must not override appliedModel = %q, want gemini-4-neon-medium", c.appliedModel)
	if got := resolveACPConfigModel("gemini-4-neon-medium", "gemini-4-neon", "", nil); got != "gemini-4-neon-medium" {
		t.Fatalf("base-only update with nil available must preserve composite = %q, want gemini-4-neon-medium", got)
	}
	if got := resolveACPConfigModel("gemini-4-neon-medium", "gemini-4-neon", "", map[string]bool{}); got != "gemini-4-neon-medium" {
		t.Fatalf("base-only update with empty available must preserve composite = %q, want gemini-4-neon-medium", got)
	}
	if got := resolveACPConfigModel("gemini-4-neon-medium", "deepseek-r1", "", nil); got != "deepseek-r1" {
		t.Fatalf("plain model switch with nil available = %q, want deepseek-r1", got)
	}
	cEmpty := &acpClient{appliedModel: "gemini-4-neon-medium"}
	cEmpty.applyConfigOptions([]acpConfigOptionEntry{{ID: "model", Category: "model", CurrentValue: "gemini-4-neon"}})
	tbFailIf(t, cEmpty.appliedModel != "gemini-4-neon-medium", "empty availableModels must preserve appliedModel = %q, want gemini-4-neon-medium", cEmpty.appliedModel)
}
func TestAgyACPConfigOptionUpdatePreservesCompositeModel(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-agy-composite.sh")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-comp-1","modes":{"currentModeId":"default","availableModes":[{"id":"default"}]},"models":{"currentModelId":"gemini-4-neon-high","availableModels":[{"modelId":"gemini-4-neon-high"},{"modelId":"gemini-4-neon-medium"},{"modelId":"gemini-4-neon-low"}]},"configOptions":[{"id":"model","category":"model","currentValue":"gemini-4-neon","options":[{"value":"gemini-4-neon"}]},{"id":"thought_level","category":"thought_level","currentValue":"high","options":[{"value":"high"},{"value":"medium"},{"value":"low"}]}]}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-comp-1","update":{"sessionUpdate":"config_option_update","configOptions":[{"id":"model","category":"model","currentValue":"gemini-4-neon"},{"id":"thought_level","category":"thought_level","currentValue":"medium"}]}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-comp-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := NewAgyHarness()
	h.binary, h.acpSupported = script, map[string]bool{script: true}
	defer h.Close()
	res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b-comp", Workspace: dir, Model: "gemini-4-neon-medium", PermissionMode: config.PermissionModeAuto}, Prompt: "hello"}))(t, "RunTurn failed: %v")
	tbFailIf(t, res.Model != "gemini-4-neon-medium", "res.Model = %q, want gemini-4-neon-medium", res.Model)
}
func TestAgyExternalAndIsolatedZeroPollutionAndWiring(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	instPath := filepath.Join(tmp, "PEBBLE.md")
	tbMust(t, os.WriteFile(instPath, []byte("# Pebble Guide\nAlways use ripple_post.\n"), 0o644))
	cfgWS := filepath.Join(tmp, "bot-home")
	tbMust(t, os.MkdirAll(cfgWS, 0o755))
	acpLog, fakeACP := filepath.Join(tmp, "acp-ext.log"), filepath.Join(tmp, "agy-acp-ext")
	acpScript := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Agent Client Protocol"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      printf 'RESUME:%s\n' "$line" >> "` + acpLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-ext-1"}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf 'NEW:%s\n' "$line" >> "` + acpLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-ext-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf 'PROMPT:%s\n' "$line" >> "` + acpLog + `"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"acp ext ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakeACP, []byte(acpScript), 0o755))
	hACP := &AgyHarness{binary: fakeACP, acpSupported: map[string]bool{fakeACP: true}}
	defer hACP.Close()
	extACP := filepath.Join(tmp, "ext-acp")
	tbMust(t, os.MkdirAll(extACP, 0o755))
	res1, err := hACP.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "agy-ext", Workspace: extACP, PermissionMode: config.PermissionModeAuto}, ConfigWorkspace: cfgWS, NoPool: true, Prompt: "implement feature", PlatformInstructionsPath: instPath, MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "agy-ext"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_agy_ext_1", "PEBBLE_RIPPLE_ID": "rip-1"}})
	tbFailIf(t, err != nil || res1.Text != "acp ext ok", "ACP Turn 1 failed: res=%+v err=%v", res1, err)
	if _, err := os.Stat(filepath.Join(extACP, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("ACP NoPool polluted external workspace with .agents/ (err=%v)", err)
	}
	tbMustf(t, tbDrop1(hACP.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "agy-ext", Workspace: extACP, PermissionMode: config.PermissionModeAuto}, ConfigWorkspace: cfgWS, NoPool: true, SessionID: res1.SessionID, Prompt: "follow-up turn", PlatformInstructionsPath: instPath, MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "agy-ext"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_agy_ext_2"}})), "ACP Turn 2 failed: %v")
	if _, err := os.Stat(filepath.Join(extACP, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("ACP Turn 2 polluted external workspace with .agents/ (err=%v)", err)
	}
	rawACP, err := os.ReadFile(acpLog)
	tbMust(t, err)
	acpLines := strings.Split(strings.TrimSpace(string(rawACP)), "\n")
	var promptLines []string
	var sawNewMCP, sawResumeMCP bool
	for _, ln := range acpLines {
		if strings.HasPrefix(ln, "NEW:") && strings.Contains(ln, "pbl_s_agy_ext_1") && strings.Contains(ln, `"PEBBLE_RIPPLE_ID"`) {
			sawNewMCP = true
		}
		if strings.HasPrefix(ln, "RESUME:") && strings.Contains(ln, "pbl_s_agy_ext_2") {
			sawResumeMCP = true
		}
		if strings.HasPrefix(ln, "PROMPT:") {
			promptLines = append(promptLines, ln)
		}
	}
	tbFailIf(t, !sawNewMCP || !sawResumeMCP, "expected ACP session/new and session/resume to carry scoped mcpServers:\n%s", rawACP)
	tbFailIf(t, len(promptLines) != 2, "expected 2 ACP prompts, got %d:\n%s", len(promptLines), rawACP)
	if !strings.Contains(promptLines[0], "Always use ripple_post.") || !strings.Contains(promptLines[0], "implement feature") {
		t.Fatalf("Turn 1 prompt missing injected platform instructions:\n%s", promptLines[0])
	}
	if strings.Contains(promptLines[1], "Always use ripple_post.") {
		t.Fatalf("Turn 2 follow-up prompt should not duplicate platform instructions:\n%s", promptLines[1])
	}
	streamLog, fakeStream := filepath.Join(tmp, "stream-ext.log"), filepath.Join(tmp, "agy-stream-ext")
	streamScript := `#!/bin/sh
printf 'ENV:%s\n' "$PEBBLE_API_TOKEN" >> "` + streamLog + `"
while IFS= read -r line; do
  printf 'IN:%s\n' "$line" >> "` + streamLog + `"
  echo '{"event":"result","result":{"conversation_id":"conv-ext","status":"SUCCESS","response":"stream ext ok"}}'
done
`
	tbMust(t, os.WriteFile(fakeStream, []byte(streamScript), 0o755))
	hStream := &AgyHarness{binary: fakeStream, acpSupported: map[string]bool{fakeStream: false}}
	defer hStream.Close()
	extStream := filepath.Join(tmp, "ext-stream")
	tbMust(t, os.MkdirAll(extStream, 0o755))
	resS, err := hStream.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "agy-ext-s", Workspace: extStream, PermissionMode: config.PermissionModeAuto}, ConfigWorkspace: cfgWS, Ephemeral: true, SessionID: "ignored-for-ephemeral", Prompt: "check repo", PlatformInstructionsPath: instPath, MCPCommand: []string{"/usr/local/bin/pebble", "mcp"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_stream_ext"}})
	tbFailIf(t, err != nil || resS.Text != "stream ext ok", "stream-json Turn failed: res=%+v err=%v", resS, err)
	if _, err := os.Stat(filepath.Join(extStream, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("stream-json Ephemeral polluted external workspace with .agents/ (err=%v)", err)
	}
	rawStream := tbVal(os.ReadFile(streamLog))(t)
	sStream := string(rawStream)
	tbFailIf(t, !strings.Contains(sStream, "ENV:pbl_s_stream_ext") || !strings.Contains(sStream, "Always use ripple_post."), "expected stream-json env and injected platform instructions:\n%s", sStream)
}
func TestAgyACPSessionResumeErrorsAndUnsupportedFallback(t *testing.T) {
	t.Parallel()
	t.Run(
		"missing session returns fatal failed-to-resume error without session/new",
		func(t *testing.T) {
			t.Parallel()
			acquireShellSlot(t)
			tmp := t.TempDir()
			ws := filepath.Join(tmp, "ws")
			tbMust(t, os.MkdirAll(ws, 0o755))
			logFile, fakeAgy := filepath.Join(tmp, "acp.log"), filepath.Join(tmp, "agy")
			script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Agent Client Protocol"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      echo "RESUME" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"conversation not found"}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      echo "NEW" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"unexpected-new"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
			tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
			h := &AgyHarness{binary: fakeAgy, acpSupported: map[string]bool{fakeAgy: true}}
			defer h.Close()
			_, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws, PermissionMode: config.PermissionModeAuto}, SessionID: "conv-gone-99", Prompt: "hi"})
			tbFailIf(t, err == nil || !strings.Contains(err.Error(), `failed to resume session "conv-gone-99"`), "expected explicit failed to resume error, got %v", err)
			raw, _ := os.ReadFile(logFile)
			tbFailIf(t, strings.Contains(string(raw), "NEW"), "missing session must not silently fall back to session/new:\n%s", raw)
		},
	)
	t.Run(
		"unsupported resume (-32601) falls back to session/new",
		func(t *testing.T) {
			t.Parallel()
			acquireShellSlot(t)
			tmp := t.TempDir()
			ws := filepath.Join(tmp, "ws")
			tbMust(t, os.MkdirAll(ws, 0o755))
			logFile, fakeAgy := filepath.Join(tmp, "acp.log"), filepath.Join(tmp, "agy")
			script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Agent Client Protocol"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      echo "RESUME" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"Method not found"}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      echo "NEW" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-new-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"fallback ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
			tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
			h := &AgyHarness{binary: fakeAgy, acpSupported: map[string]bool{fakeAgy: true}}
			defer h.Close()
			res, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dev", Workspace: ws, PermissionMode: config.PermissionModeAuto}, SessionID: "old-sess", Prompt: "hi"})
			tbFailIf(t, !errors.Is(err, ErrSessionResumeUnavailable), "expected -32601 resume without LoadSession to return SessionResumeUnavailable, got res=%+v err=%v", res, err)
			raw, _ := os.ReadFile(logFile)
			tbFailIf(t, !strings.Contains(string(raw), "RESUME") || strings.Contains(string(raw), "NEW"), "expected RESUME without silent NEW fallback, got:\n%s", raw)
		},
	)
}
func TestAgySystemPromptAppendAndTextOnlyIsolation(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	platPath := filepath.Join(tmp, "PEBBLE.md")
	tbMust(t, os.WriteFile(platPath, []byte("# Main Bot Platform Guide\nDo not leak to text-only or computer_use.\n"), 0o644))
	acpLog, fakeACP := filepath.Join(tmp, "acp-sys.log"), filepath.Join(tmp, "agy-acp-sys")
	acpScript := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Agent Client Protocol"
  exit 0
fi
printf 'START PID=%d TOK=%s\n' "$$" "$PEBBLE_API_TOKEN" >> "` + acpLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      printf 'RESUME:%s\n' "$line" >> "` + acpLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"wt-sess-1"}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf 'NEW:%s\n' "$line" >> "` + acpLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"wt-sess-1"}}\n' "$id"
      ;;
    *'"method":"session/set_mode"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf 'PROMPT:%s\n' "$line" >> "` + acpLog + `"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakeACP, []byte(acpScript), 0o755))
	hACP := &AgyHarness{binary: fakeACP, acpSupported: map[string]bool{fakeACP: true}}
	defer hACP.Close()
	wtDir := filepath.Join(tmp, "wt")
	_ = os.MkdirAll(wtDir, 0o755)
	tbMustf(t, tbDrop1(hACP.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "worker", Workspace: wtDir, PermissionMode: config.PermissionModeAuto}, Prompt: "implement change", NoPool: true, SkipWorkspaceWrites: true, SystemPromptAppend: "# Pebble Sub-bot Worker Guide", MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "worker"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-wt"}})), "worktree turn 1 failed: %v")
	if _, err := os.Stat(filepath.Join(wtDir, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("SkipWorkspaceWrites polluted worktree with .agents/ (err=%v)", err)
	}
	tbMustf(t, tbDrop1(hACP.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "worker", Workspace: wtDir, PermissionMode: config.PermissionModeAuto}, SessionID: "wt-sess-1", Prompt: "follow-up", NoPool: true, SkipWorkspaceWrites: true, SystemPromptAppend: "# Pebble Sub-bot Worker Guide"})), "worktree turn 2 failed: %v")
	cuDir := filepath.Join(tmp, "cu")
	_ = os.MkdirAll(cuDir, 0o755)
	tbMustf(t, tbDrop1(hACP.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cu", Workspace: cuDir, PermissionMode: config.PermissionModeAuto}, Prompt: "click button", Ephemeral: true, NoPool: true, PlatformInstructionsPath: platPath, MCPEnv: map[string]string{"PEBBLE_MCP_ROLE": "computer_use"}})), "computer_use turn failed: %v")
	if _, err := os.Stat(filepath.Join(cuDir, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("computer_use polluted workspace with .agents/ (err=%v)", err)
	}
	for _, tc := range []struct {
		name                string
		probeMode, textOnly bool
	}{
		{name: "textonly", textOnly: true}, {name: "probemode", probeMode: true},
	} {
		dir := filepath.Join(tmp, tc.name)
		_ = os.MkdirAll(dir, 0o755)
		if _, err := hACP.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "iso-" + tc.name, Workspace: dir, PermissionMode: config.PermissionModePlan}, Prompt: "summarize-" + tc.name, ProbeMode: tc.probeMode, TextOnly: tc.textOnly, PlatformInstructionsPath: platPath, SystemPromptAppend: "MUST_NOT_INJECT", MCPCommand: []string{"/usr/local/bin/pebble", "mcp"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-must-not-leak-" + tc.name}}); err != nil {
			t.Fatalf("%s turn failed: %v", tc.name, err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".agents")); !os.IsNotExist(err) {
			t.Fatalf("%s polluted workspace with .agents/ (err=%v)", tc.name, err)
		}
	}
	rawACP, err := os.ReadFile(acpLog)
	tbMust(t, err)
	lines := strings.Split(strings.TrimSpace(string(rawACP)), "\n")
	var prompts, newCalls []string
	for _, ln := range lines {
		if strings.HasPrefix(ln, "PROMPT:") {
			prompts = append(prompts, ln)
		}
		if strings.HasPrefix(ln, "NEW:") {
			newCalls = append(newCalls, ln)
		}
	}
	tbFailIf(t, len(prompts) != 5, "expected 5 ACP prompts, got %d:\n%s", len(prompts), rawACP)
	if !strings.Contains(prompts[0], "# Pebble Sub-bot Worker Guide") {
		t.Fatalf("worktree turn 1 missing SystemPromptAppend:\n%s", prompts[0])
	}
	if strings.Contains(prompts[1], "# Pebble Sub-bot Worker Guide") {
		t.Fatalf("worktree turn 2 must not duplicate SystemPromptAppend:\n%s", prompts[1])
	}
	if strings.Contains(prompts[2], "Main Bot Platform Guide") {
		t.Fatalf("computer_use prompt must not inject PEBBLE.md:\n%s", prompts[2])
	}
	for idx := 3; idx <= 4; idx++ {
		if strings.Contains(prompts[idx], "MUST_NOT_INJECT") || strings.Contains(prompts[idx], "Main Bot Platform Guide") {
			t.Fatalf("text-only/probe prompt[%d] leaked instructions:\n%s", idx, prompts[idx])
		}
	}
	tbFailIf(t, strings.Contains(string(rawACP), "tok-must-not-leak-"), "text-only/probe leaked MCPEnv token into ACP process or session/new:\n%s", rawACP)
	tbFailIf(t, len(newCalls) < 2, "expected session/new calls, got:\n%s", rawACP)
	for _, nc := range newCalls[len(newCalls)-2:] {
		tbFailIf(t, !strings.Contains(nc, `"mcpServers":[]`), "text-only/probe session/new must disable MCP cleanly with mcpServers:[], got:\n%s", nc)
	}
	streamLog, fakeStream := filepath.Join(tmp, "stream-sys.log"), filepath.Join(tmp, "agy-stream-sys")
	streamScript := `#!/bin/sh
printf 'ENV_TOK=%s\n' "$PEBBLE_API_TOKEN" >> "` + streamLog + `"
while IFS= read -r line; do
  printf 'IN:%s\n' "$line" >> "` + streamLog + `"
  echo '{"event":"result","result":{"conversation_id":"conv-s","status":"SUCCESS","response":"ok"}}'
done
`
	tbMust(t, os.WriteFile(fakeStream, []byte(streamScript), 0o755))
	hStream := &AgyHarness{binary: fakeStream, acpSupported: map[string]bool{fakeStream: false}}
	defer hStream.Close()
	rtDir := filepath.Join(tmp, "stream-rt")
	_ = os.MkdirAll(rtDir, 0o755)
	tbMustf(t, tbDrop1(hStream.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "rt", Workspace: rtDir, PermissionMode: config.PermissionModeAuto}, Prompt: "check alerts", Ephemeral: true, NoPool: true, SystemPromptAppend: "# Pebble Routine Task Guide"})), "stream routine turn failed: %v")
	textDir := filepath.Join(tmp, "stream-text")
	_ = os.MkdirAll(textDir, 0o755)
	tbMustf(t, tbDrop1(hStream.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "rt", Workspace: textDir, PermissionMode: config.PermissionModePlan}, Prompt: "consolidate", TextOnly: true, SystemPromptAppend: "MUST_NOT_INJECT_STREAM", MCPCommand: []string{"/usr/local/bin/pebble", "mcp"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-stream-secret"}})), "stream text-only turn failed: %v")
	if _, err := os.Stat(filepath.Join(textDir, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("stream TextOnly polluted workspace with .agents/ (err=%v)", err)
	}
	rawStream, _ := os.ReadFile(streamLog)
	sStream := string(rawStream)
	tbFailIf(t, !strings.Contains(sStream, "# Pebble Routine Task Guide"), "stream routine missing SystemPromptAppend:\n%s", sStream)
	tbFailIf(t, strings.Contains(sStream, "MUST_NOT_INJECT_STREAM") || strings.Contains(sStream, "tok-stream-secret"), "stream TextOnly leaked instructions or MCPEnv token:\n%s", sStream)
}
func TestAgyModelsHydrogenNeonAndProviderInference(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	rawOutput := "\r\x1b[2K⠋ Fetching available models...\r\x1b[2Kgemini-4-hydrogen-medium       Gemini 4 Hydrogen (Medium)\n" + "\x1b[32mgemini-4-hydrogen-high\x1b[0m         Gemini 4 Hydrogen (High)\n" + "gemini-4-neon-high             Gemini 4 Neon (High)\n" + "gemini-4-neon-high             Gemini 4 Neon (High)\n" + "gemini-pro-orchestrator-neon   Orchestrator (Neon)\n" + "claude-opus-5-5-high           Claude Opus 5.5 (High)\n" + "Warning: ignored notice\n" + "⠋ standalone spinner line\n"
	models, names := parseAgyModelList(rawOutput)
	wantModels := []string{"gemini-4-hydrogen-medium", "gemini-4-hydrogen-high", "gemini-4-neon-high", "gemini-pro-orchestrator-neon", "claude-opus-5-5-high"}
	tbFailIf(t, strings.Join(models, ",") != strings.Join(wantModels, ","), "parseAgyModelList models = %#v, want %#v", models, wantModels)
	tbFailIf(t, names["gemini-4-hydrogen-medium"] != "Gemini 4 Hydrogen (Medium)" || names["gemini-4-neon-high"] != "Gemini 4 Neon (High)" || names["gemini-pro-orchestrator-neon"] != "Orchestrator (Neon)", "unexpected model display names: %#v", names)
	for model, wantProv := range map[string]string{"gemini-4-hydrogen-medium": "google", "gemini-4-neon-high": "google", "hydrogen": "google", "hydrogen-low": "google", "neon": "google", "neon-xhigh": "google", "carbon-medium": "google", "argon": "google", "google/gemini-4-hydrogen-low": "google", "anthropic/claude-opus-5-5": "anthropic", "claude-sonnet-5-5-medium": "anthropic"} {
		if got := inferAgyProvider(model); got != wantProv {
			t.Fatalf("inferAgyProvider(%q) = %q, want %q", model, got, wantProv)
		}
	}
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	logFile, fakeAgy := filepath.Join(tmp, "switch.log"), filepath.Join(tmp, "agy-switch")
	script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Agent Client Protocol"
  exit 0
fi
printf 'PID=%d\n' "$$" >> "` + logFile + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"sw-1","models":{"currentModelId":"gemini-4-hydrogen-medium"}}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      printf 'SET_MODEL:%s\n' "$line" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
	h := &AgyHarness{binary: fakeAgy, acpSupported: map[string]bool{fakeAgy: true}}
	defer h.Close()
	r1, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "sw", Workspace: ws, Model: "gemini-4-hydrogen-medium", PermissionMode: config.PermissionModeAuto}, Prompt: "t1"})
	tbFailIf(t, err != nil || r1.Model != "gemini-4-hydrogen-medium" || r1.Provider != "google", "turn 1 unexpected: res=%+v err=%v", r1, err)
	r2, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "sw", Workspace: ws, Model: "gemini-4-neon-high", PermissionMode: config.PermissionModeAuto}, SessionID: r1.SessionID, Prompt: "t2"})
	tbFailIf(t, err != nil || r2.Model != "gemini-4-neon-high" || r2.Provider != "google", "turn 2 unexpected: res=%+v err=%v", r2, err)
	r3, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "sw", Workspace: ws, Model: "claude-sonnet-5-5-medium", PermissionMode: config.PermissionModeAuto}, SessionID: r1.SessionID, Prompt: "t3"})
	tbFailIf(t, err != nil || r3.Model != "claude-sonnet-5-5-medium" || r3.Provider != "anthropic", "turn 3 unexpected: res=%+v err=%v", r3, err)
	rawLog, _ := os.ReadFile(logFile)
	sLog := string(rawLog)
	tbFailIf(t, strings.Count(sLog, "PID=") != 1, "expected 1 pooled ACP process across model switches, got:\n%s", sLog)
	tbFailIf(t, !strings.Contains(sLog, `"modelId":"gemini-4-neon-high"`) || !strings.Contains(sLog, `"modelId":"claude-sonnet-5-5-medium"`), "expected set_model RPCs for neon and claude, got:\n%s", sLog)
}
func TestAgyPoolReuseEnvDigest(t *testing.T) {
	t.Parallel()
	t.Run(
		"ACP pool reuses on PEBBLE_HOP change and restarts on token/role/env changes",
		func(t *testing.T) {
			t.Parallel()
			acquireShellSlot(t)
			tmp := t.TempDir()
			ws := filepath.Join(tmp, "ws")
			_ = os.MkdirAll(ws, 0o755)
			pidLog, fakeACP := filepath.Join(tmp, "acp-env-pids.log"), filepath.Join(tmp, "agy-acp-env")
			script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Agent Client Protocol"
  exit 0
fi
printf 'PID=%d\n' "$$" >> "` + pidLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*|*'"method":"session/resume"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"env-s1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
			tbMust(t, os.WriteFile(fakeACP, []byte(script), 0o755))
			h := &AgyHarness{binary: fakeACP, acpSupported: map[string]bool{fakeACP: true}}
			defer h.Close()
			tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "env-acp", Workspace: ws, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"FOO": "1"}}, SessionID: "env-s1", Prompt: "t1", ExtraEnv: map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1", "PEBBLE_MCP_ROLE": "default"}})), "t1 failed: %v")
			tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "env-acp", Workspace: ws, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"FOO": "1"}}, SessionID: "env-s1", Prompt: "t2", ExtraEnv: map[string]string{"PEBBLE_HOP": "2", "PEBBLE_API_TOKEN": "tok-1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1", "PEBBLE_MCP_ROLE": "default"}})), "t2 failed: %v")
			tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "env-acp", Workspace: ws, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"FOO": "1"}}, SessionID: "env-s1", Prompt: "t3", ExtraEnv: map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-2"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2", "PEBBLE_MCP_ROLE": "default"}})), "t3 failed: %v")
			tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "env-acp", Workspace: ws, PermissionMode: config.PermissionModeAuto, Env: map[string]string{"FOO": "2"}}, SessionID: "env-s1", Prompt: "t4", ExtraEnv: map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-2"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2", "PEBBLE_MCP_ROLE": "default"}})), "t4 failed: %v")
			raw, _ := os.ReadFile(pidLog)
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			tbFailIf(t, len(lines) != 3, "expected 3 ACP spawns (reuse on PEBBLE_HOP, restart on token + Bot.Env), got %d:\n%s", len(lines), raw)
		},
	)
	t.Run(
		"stream-json pool restarts on token/env change and reuses on PEBBLE_HOP change",
		func(t *testing.T) {
			t.Parallel()
			acquireShellSlot(t)
			tmp := t.TempDir()
			ws := filepath.Join(tmp, "ws")
			_ = os.MkdirAll(ws, 0o755)
			pidLog, fakeStream := filepath.Join(tmp, "stream-env-pids.log"), filepath.Join(tmp, "agy-stream-env")
			script := `#!/bin/sh
printf 'PID=%d\n' "$$" >> "` + pidLog + `"
while IFS= read -r line; do
  echo '{"event":"result","result":{"conversation_id":"s-env-1","status":"SUCCESS","response":"ok"}}'
done
`
			tbMust(t, os.WriteFile(fakeStream, []byte(script), 0o755))
			h := &AgyHarness{binary: fakeStream, acpSupported: map[string]bool{fakeStream: false}}
			defer h.Close()
			tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "env-str", Workspace: ws, PermissionMode: config.PermissionModeAuto}, SessionID: "s-env-1", Prompt: "t1", ExtraEnv: map[string]string{"PEBBLE_HOP": "0", "AGENT_BROWSER_SESSION": "b1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-a"}})), "t1 failed: %v")
			tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "env-str", Workspace: ws, PermissionMode: config.PermissionModeAuto}, SessionID: "s-env-1", Prompt: "t2", ExtraEnv: map[string]string{"PEBBLE_HOP": "1", "AGENT_BROWSER_SESSION": "b1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-a"}})), "t2 failed: %v")
			tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "env-str", Workspace: ws, PermissionMode: config.PermissionModeAuto}, SessionID: "s-env-1", Prompt: "t3", ExtraEnv: map[string]string{"PEBBLE_HOP": "0", "AGENT_BROWSER_SESSION": "b2"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-a"}})), "t3 failed: %v")
			raw, _ := os.ReadFile(pidLog)
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			tbFailIf(t, len(lines) != 2, "expected 2 stream-json spawns (reuse on PEBBLE_HOP, restart on AGENT_BROWSER_SESSION), got %d:\n%s", len(lines), raw)
		},
	)
}
func TestAgyACPAutoModeSkipsSandboxedAutoAndRecoversPlanDrift(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	rpcLog, fakeAgy := filepath.Join(tmp, "acp-auto.log"), filepath.Join(tmp, "agy-auto")
	script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Agent Client Protocol"
  exit 0
fi
turn=0
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-auto-1","modes":{"currentModeId":"default","availableModes":[{"id":"default"},{"id":"accept-edits"},{"id":"auto"},{"id":"plan"}]}}}\n' "$id"
      ;;
    *'"method":"session/set_mode"'*)
      echo "SET_MODE:$line" >> "` + rpcLog + `"
      if printf '%s' "$line" | grep -q '"modeId":"auto"'; then
        printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"Auto mode is not available: it needs the OS terminal sandbox and may not be rolled out to you yet"}}\n' "$id"
      else
        printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      fi
      ;;
    *'"method":"session/prompt"'*)
      turn=$((turn + 1))
      if [ "$turn" -eq 1 ]; then
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-auto-1","update":{"sessionUpdate":"current_mode_update","currentModeId":"plan"}}}\n'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-auto-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"turn-1"}}}}\n'
      else
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-auto-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"turn-2"}}}}\n'
      fi
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
	h := NewAgyHarness()
	h.binary, h.acpSupported = fakeAgy, map[string]bool{fakeAgy: true}
	defer h.Close()
	bot := config.BotConfig{ID: "forge", Workspace: ws, PermissionMode: config.PermissionModeAuto}
	res1 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "first"}))(t, "turn 1 failed: %v")
	tbFailIf(t, res1.Text != "turn-1", "turn 1 text = %q, want turn-1", res1.Text)
	res2 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "second"}))(t, "turn 2 failed: %v")
	tbFailIf(t, res2.Text != "turn-2", "turn 2 text = %q, want turn-2", res2.Text)
	raw, _ := os.ReadFile(rpcLog)
	logStr := string(raw)
	tbFailIf(t, strings.Contains(logStr, `"modeId":"auto"`), "must never call session/set_mode with modeId=auto when skipPerms is active:\n%s", logStr)
	tbFailIf(t, !strings.Contains(logStr, `"modeId":"default"`), "expected plan drift recovery to call session/set_mode(default):\n%s", logStr)
}
func TestAgyACPStripsWorkspacePebbleMCPAndKeepsStableNameAcrossReconnect(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(filepath.Join(ws, ".agents", "rules"), 0o755))
	mcpPath := filepath.Join(ws, ".agents", "mcp_config.json")
	tbMust(t, os.WriteFile(mcpPath, []byte(`{"mcpServers":{"keep":{"command":"echo"},"pebble":{"command":"/old/pebble"},"bot-hub":{"command":"/old/bot-hub"}}}`), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(ws, ".agents", "rules", "bot-hub.md"), []byte("legacy rule"), 0o644))
	instPath := filepath.Join(tmp, "PEBBLE.md")
	tbMust(t, os.WriteFile(instPath, []byte("# Pebble Guide\n- Stable MCP.\n"), 0o644))
	rpcLog, fakeAgy := filepath.Join(tmp, "acp-rpc.log"), filepath.Join(tmp, "agy-acp")
	script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Agent Client Protocol"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"resume":{},"load":{}}}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      echo "NEW:$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-stable-1"}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      echo "RESUME:$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-stable-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-stable-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
	stateDir := filepath.Join(tmp, "state", "harnesses", "agy")
	h := NewAgyHarnessWithStateDir(stateDir)
	h.binary, h.acpSupported = fakeAgy, map[string]bool{fakeAgy: true}
	defer h.Close()

	bot := config.BotConfig{ID: "forge", Workspace: ws, PermissionMode: config.PermissionModeAuto}
	res1 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:                      bot,
		Prompt:                   "turn 1",
		PlatformInstructionsPath: instPath,
		MCPCommand:               []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "forge"},
		MCPEnv:                   map[string]string{"PEBBLE_API_TOKEN": "tok-turn-1"},
	}))(t, "turn 1 failed: %v")
	tbFailIf(t, res1.SessionID != "agy-stable-1", "unexpected sessionID %q", res1.SessionID)

	// Workspace .agents/mcp_config.json must have stripped pebble & bot-hub while keeping user servers.
	mcpRaw := tbVal(os.ReadFile(mcpPath))(t)
	var mcpDoc map[string]map[string]any
	tbMust(t, json.Unmarshal(mcpRaw, &mcpDoc))
	tbFailIf(t, mcpDoc["mcpServers"]["keep"] == nil, "expected user MCP server 'keep' preserved: %s", mcpRaw)
	tbFailIf(t, mcpDoc["mcpServers"]["pebble"] != nil || mcpDoc["mcpServers"]["bot-hub"] != nil, "expected ACP mode to strip pebble/bot-hub from .agents/mcp_config.json: %s", mcpRaw)
	ruleRaw := tbVal(os.ReadFile(filepath.Join(ws, ".agents", "rules", "pebble.md")))(t)
	tbFailIf(t, !strings.Contains(string(ruleRaw), "Stable MCP."), "expected .agents/rules/pebble.md written: %s", ruleRaw)
	if _, err := os.Stat(filepath.Join(ws, ".agents", "rules", "bot-hub.md")); !os.IsNotExist(err) {
		t.Fatalf("expected legacy .agents/rules/bot-hub.md removed, got err=%v", err)
	}

	// Force reconnect with rotated token; ACP session/resume must keep exact "name":"pebble".
	h.acpPool.clear()
	res2 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:                      bot,
		SessionID:                res1.SessionID,
		Prompt:                   "turn 2",
		PlatformInstructionsPath: instPath,
		MCPCommand:               []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "forge"},
		MCPEnv:                   map[string]string{"PEBBLE_API_TOKEN": "tok-turn-2"},
	}))(t, "turn 2 failed: %v")
	tbFailIf(t, res2.SessionID != "agy-stable-1", "unexpected turn 2 sessionID %q", res2.SessionID)

	rawLog := string(tbVal(os.ReadFile(rpcLog))(t))
	var newLine, resumeLine string
	for _, line := range strings.Split(strings.TrimSpace(rawLog), "\n") {
		if strings.HasPrefix(line, "NEW:") {
			newLine = line
		} else if strings.HasPrefix(line, "RESUME:") {
			resumeLine = line
		}
	}
	tbFailIf(t, !strings.Contains(newLine, `"name":"pebble"`) || !strings.Contains(newLine, "tok-turn-1"), "session/new missing stable pebble MCP name or tok-turn-1:\n%s", rawLog)
	tbFailIf(t, !strings.Contains(resumeLine, `"name":"pebble"`) || !strings.Contains(resumeLine, "tok-turn-2"), "session/resume missing stable pebble MCP name or tok-turn-2:\n%s", rawLog)
}
func TestAgyACPReusesWarmProcessOnMCPEnvOnlyChange(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	rpcLog, fakeAgy := filepath.Join(tmp, "acp-warm.log"), filepath.Join(tmp, "agy-warm")
	script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Agent Client Protocol"
  exit 0
fi
printf 'PID=%d\n' "$$" >> "` + rpcLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"resume":{},"load":{}}}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf 'NEW:%s\n' "$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"warm-s1"}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      printf 'RESUME:%s\n' "$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"warm-s1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"warm-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
	h := NewAgyHarnessWithStateDir(filepath.Join(tmp, "state", "harnesses", "agy"))
	h.binary, h.acpSupported = fakeAgy, map[string]bool{fakeAgy: true}
	defer h.Close()

	bot := config.BotConfig{ID: "warm-bot", Workspace: ws, PermissionMode: config.PermissionModeAuto}
	// Turn 1: cold start
	res1 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:        bot,
		Prompt:     "t1",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "warm-bot"},
		ExtraEnv:   map[string]string{"PEBBLE_API_TOKEN": "bot-tok-1"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "mcp-tok-1"},
	}))(t, "t1 failed: %v")

	// Turn 2: ONLY MCPEnv changes -> must reuse warm ACP process (same PID) and refresh session/resume in-place.
	res2 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:        bot,
		SessionID:  res1.SessionID,
		Prompt:     "t2",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "warm-bot"},
		ExtraEnv:   map[string]string{"PEBBLE_API_TOKEN": "bot-tok-1"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "mcp-tok-2", "PEBBLE_RIPPLE_ID": "rip-2"},
	}))(t, "t2 failed: %v")
	tbFailIf(t, !res2.PoolReused, "expected warm ACP process reuse on MCPEnv-only change, got PoolReused=false (coldReason=%q)", res2.PoolColdReason)

	// Turn 3: ExtraEnv PEBBLE_API_TOKEN rotates -> must restart OS process for security isolation.
	res3 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:        bot,
		SessionID:  res1.SessionID,
		Prompt:     "t3",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "warm-bot"},
		ExtraEnv:   map[string]string{"PEBBLE_API_TOKEN": "bot-tok-2"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "mcp-tok-2"},
	}))(t, "t3 failed: %v")
	tbFailIf(t, res3.PoolReused, "expected ACP process restart when ExtraEnv PEBBLE_API_TOKEN rotated")

	raw := string(tbVal(os.ReadFile(rpcLog))(t))
	tbFailIf(t, strings.Count(raw, "PID=") != 2, "expected exactly 2 ACP spawns (reuse on MCPEnv-only change, restart on ExtraEnv token rotation), got:\n%s", raw)
	tbFailIf(t, !strings.Contains(raw, `"PEBBLE_RIPPLE_ID"`) || !strings.Contains(raw, `"mcp-tok-2"`), "expected in-place session/resume to carry updated MCPEnv:\n%s", raw)
}

func TestAgyUsageBuiltinAndStreamEffortFlag(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))

	// 1. Verify "usage" builtin command is present.
	h := NewAgyHarness()
	cmds := tbVal(h.ListCommands(context.Background(), config.BotConfig{ID: "agy-cmd", Workspace: ws}))(t)
	var foundUsage bool
	for _, c := range cmds {
		if c.Name == "usage" && c.Source == "harness" && c.Description == "Show session context usage and account quota" {
			foundUsage = true
		}
	}
	tbFailIf(t, !foundUsage, "expected usage builtin in AgyHarness.ListCommands, got: %+v", cmds)

	// 2. Verify legacy stream-json fallback forwards --effort for valid effort/thought_level values and ignores invalid ones.
	argsLog := filepath.Join(tmp, "stream-args.log")
	fakeStream := filepath.Join(tmp, "agy-stream-effort")
	script := `#!/bin/sh
printf 'ARGS:%s\n' "$*" >> "` + argsLog + `"
while IFS= read -r line; do
  echo '{"event":"result","result":{"conversation_id":"conv-effort-1","status":"SUCCESS","response":"effort-ok"}}'
done
`
	tbMust(t, os.WriteFile(fakeStream, []byte(script), 0o755))
	hs := NewAgyHarness()
	hs.binary, hs.acpSupported = fakeStream, map[string]bool{fakeStream: false}
	defer hs.Close()

	res1 := tbVal(hs.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "agy-eff", Workspace: ws, ModelOptions: map[string]string{ModelOptionIDEffort: "xhigh"}},
		Prompt: "t1",
	}))(t, "turn 1 failed: %v")
	tbFailIf(t, res1.Text != "effort-ok", "unexpected res1: %+v", res1)

	res2 := tbVal(hs.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "agy-eff", Workspace: ws, ModelOptions: map[string]string{ModelOptionIDThoughtLevel: "max"}},
		SessionID: res1.SessionID,
		Prompt:    "t2",
	}))(t, "turn 2 failed: %v")
	tbFailIf(t, res2.PoolReused, "expected stream-json pool restart when effort changed from xhigh to max")

	_ = tbVal(hs.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "agy-eff", Workspace: ws, ModelOptions: map[string]string{ModelOptionIDEffort: "bogus"}},
		Ephemeral: true,
		Prompt:    "t3",
	}))(t, "turn 3 failed: %v")

	lines := strings.Split(strings.TrimSpace(string(tbVal(os.ReadFile(argsLog))(t))), "\n")
	tbFailIf(t, len(lines) != 3, "expected 3 stream-json invocations, got %d:\n%v", len(lines), lines)
	tbFailIf(t, !strings.Contains(lines[0], "--effort xhigh"), "run 1 missing --effort xhigh: %s", lines[0])
	tbFailIf(t, !strings.Contains(lines[1], "--effort max"), "run 2 missing --effort max: %s", lines[1])
	tbFailIf(t, strings.Contains(lines[2], "--effort"), "run 3 with invalid effort must omit --effort: %s", lines[2])
}

func TestWriteAgyRulesFileSyncsAndCleansSharedUserMD(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	sharedDir := filepath.Join(tmp, "_shared")
	tbMust(t, os.MkdirAll(sharedDir, 0o755))
	platPath := filepath.Join(sharedDir, "PEBBLE.md")
	userPath := filepath.Join(sharedDir, "USER.md")
	tbMust(t, os.WriteFile(platPath, []byte("# Pebble Guide\nKeep it brief.\n"), 0o644))
	tbMust(t, os.WriteFile(userPath, []byte("Reply in short natural sentences.\n"), 0o644))

	agentsDir := filepath.Join(tmp, "ws", ".agents")
	opts := RunOptions{PlatformInstructionsPath: platPath}
	tbMust(t, writeAgyRulesFile(agentsDir, opts))

	pebbleRule := filepath.Join(agentsDir, "rules", "pebble.md")
	userRule := filepath.Join(agentsDir, "rules", "user-prefs.md")
	gotPebble := string(tbVal(os.ReadFile(pebbleRule))(t))
	tbFailIf(t, !strings.Contains(gotPebble, "trigger: always_on") || !strings.Contains(gotPebble, "Keep it brief."), "unexpected pebble.md:\n%s", gotPebble)
	gotUser := string(tbVal(os.ReadFile(userRule))(t))
	tbFailIf(t, !strings.Contains(gotUser, "trigger: always_on") || !strings.Contains(gotUser, "Shared user preferences and reply style (_shared/USER.md)") || !strings.Contains(gotUser, "Reply in short natural sentences."), "unexpected user-prefs.md:\n%s", gotUser)

	// Re-running with unchanged USER.md must not rewrite the file.
	infoBefore := tbVal(os.Stat(userRule))(t)
	tbMust(t, writeAgyRulesFile(agentsDir, opts))
	infoAfter := tbVal(os.Stat(userRule))(t)
	tbFailIf(t, !infoBefore.ModTime().Equal(infoAfter.ModTime()), "expected unchanged user-prefs.md not to be rewritten")

	// Empty USER.md removes stale user-prefs.md.
	tbMust(t, os.WriteFile(userPath, []byte("   \n\t\n"), 0o644))
	tbMust(t, writeAgyRulesFile(agentsDir, opts))
	if _, err := os.Stat(userRule); !os.IsNotExist(err) {
		t.Fatalf("expected stale user-prefs.md removed when USER.md is empty, got err=%v", err)
	}

	// Missing USER.md also leaves user-prefs.md absent.
	tbMust(t, os.WriteFile(userPath, []byte("temp prefs\n"), 0o644))
	tbMust(t, writeAgyRulesFile(agentsDir, opts))
	tbMust(t, os.Remove(userPath))
	tbMust(t, writeAgyRulesFile(agentsDir, opts))
	if _, err := os.Stat(userRule); !os.IsNotExist(err) {
		t.Fatalf("expected stale user-prefs.md removed when USER.md is missing, got err=%v", err)
	}
}

func TestAgyACPSetModelResolutionAndFallback(t *testing.T) {
	t.Parallel()
	t.Run("resolves display name to canonical modelId", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		rpcLog := filepath.Join(dir, "rpc.log")
		script := filepath.Join(dir, "fake-agy-name.sh")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-name-1","models":{"currentModelId":"gemini-4-neon-high","availableModels":[{"modelId":"gemini-4-neon-high","name":"Gemini Neon (High)"},{"modelId":"gemini-4-neon-medium","name":"Gemini Neon (Medium)"}]}}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      printf 'SET_MODEL:%s\n' "$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewAgyHarness()
		h.binary, h.acpSupported = script, map[string]bool{script: true}
		defer h.Close()
		res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b-name", Workspace: dir, Model: "Gemini Neon (Medium)", PermissionMode: config.PermissionModeAuto}, Prompt: "hi"}))(t, "RunTurn failed: %v")
		tbFailIf(t, res.Model != "gemini-4-neon-medium", "res.Model = %q, want gemini-4-neon-medium", res.Model)
		raw := string(tbVal(os.ReadFile(rpcLog))(t))
		tbFailIf(t, !strings.Contains(raw, `"modelId":"gemini-4-neon-medium"`), "expected canonical modelId in set_model:\n%s", raw)
	})
	t.Run("splits composite model into model and thought_level on set_config_option fallback", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		rpcLog := filepath.Join(dir, "rpc.log")
		script := filepath.Join(dir, "fake-agy-split.sh")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-split-1","configOptions":[{"id":"model","category":"model","currentValue":"gemini-4-hydrogen","options":[{"value":"gemini-4-hydrogen","name":"Gemini Hydrogen"},{"value":"gemini-4-neon","name":"Gemini Neon"}]},{"id":"thought_level","category":"thought_level","currentValue":"low","options":[{"value":"low"},{"value":"medium"},{"value":"high"}]}]}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"Method not found"}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      printf 'SET_CFG:%s\n' "$line" >> "` + rpcLog + `"
      case "$line" in
        *'"value":"gemini-4-neon-high"'*)
          printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"Unknown model ID: gemini-4-neon-high"}}\n' "$id"
          ;;
        *)
          printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
          ;;
      esac
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"split-ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewAgyHarness()
		h.binary, h.acpSupported = script, map[string]bool{script: true}
		defer h.Close()
		res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b-split", Workspace: dir, Model: "gemini-4-neon-high", PermissionMode: config.PermissionModeAuto}, Prompt: "hi"}))(t, "RunTurn failed: %v")
		tbFailIf(t, res.Text != "split-ok" || res.Model != "gemini-4-neon-high", "unexpected result: %+v", res)
		raw := string(tbVal(os.ReadFile(rpcLog))(t))
		tbFailIf(t, !strings.Contains(raw, `"configId":"model"`) || !strings.Contains(raw, `"value":"gemini-4-neon"`), "expected base model in set_config_option:\n%s", raw)
		tbFailIf(t, !strings.Contains(raw, `"configId":"thought_level"`) || !strings.Contains(raw, `"value":"high"`), "expected thought_level in set_config_option:\n%s", raw)
	})
	t.Run("falls back to closest same-family tier when requested tier is unavailable", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		rpcLog := filepath.Join(dir, "rpc.log")
		script := filepath.Join(dir, "fake-agy-family.sh")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-fam-1","models":{"currentModelId":"gemini-4-hydrogen-medium","availableModels":[{"modelId":"gemini-4-hydrogen-medium"},{"modelId":"gemini-4-neon-medium"},{"modelId":"gemini-4-neon-low"}]}}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      printf 'SET_MODEL:%s\n' "$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"fam-ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewAgyHarness()
		h.binary, h.acpSupported = script, map[string]bool{script: true}
		defer h.Close()
		res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b-fam", Workspace: dir, Model: "gemini-4-neon-high", PermissionMode: config.PermissionModeAuto}, Prompt: "hi"}))(t, "RunTurn failed: %v")
		tbFailIf(t, res.Model != "gemini-4-neon-medium", "res.Model = %q, want gemini-4-neon-medium", res.Model)
		raw := string(tbVal(os.ReadFile(rpcLog))(t))
		tbFailIf(t, !strings.Contains(raw, `"modelId":"gemini-4-neon-medium"`), "expected same-family fallback modelId:\n%s", raw)
	})
	t.Run("keeps advertised session default when cross-node model is absent from availableModels", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		rpcLog := filepath.Join(dir, "rpc.log")
		script := filepath.Join(dir, "fake-agy-fallback.sh")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-fb-1","models":{"currentModelId":"gemini-4-hydrogen-high","availableModels":[{"modelId":"gemini-4-hydrogen-high","name":"Gemini Hydrogen (High)"},{"modelId":"gemini-4-hydrogen-medium","name":"Gemini Hydrogen (Medium)"}]}}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*|*'"method":"session/set_config_option"'*)
      printf 'UNEXPECTED:%s\n' "$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"Unknown model ID: gemini-4-neon-high"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"fallback-ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewAgyHarness()
		h.binary, h.acpSupported = script, map[string]bool{script: true}
		defer h.Close()
		res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b-fb", Workspace: dir, Model: "gemini-4-neon-high", PermissionMode: config.PermissionModeAuto}, Prompt: "hi"}))(t, "RunTurn failed: %v")
		tbFailIf(t, res.Text != "fallback-ok" || res.Model != "gemini-4-hydrogen-high", "unexpected result: %+v", res)
		if raw, _ := os.ReadFile(rpcLog); strings.Contains(string(raw), "UNEXPECTED:") {
			t.Fatalf("must not send unknown model ID when advertised availableModels excludes it:\n%s", raw)
		}
	})
}

func TestAgyACPOpenSessionNetworkAuthErrorVsRealAuthError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script test")
	}
	t.Parallel()

	t.Run("rewrites misleading -32000 Authentication required when agy cli log shows network EOF", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		script := filepath.Join(dir, "fake-agy-net-auth.sh")
		body := `#!/bin/sh
gemini_dir=""
app_dir=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "--gemini-dir" ]; then gemini_dir="$arg"; fi
  if [ "$prev" = "--app-data-dir" ]; then app_dir="$arg"; fi
  prev="$arg"
done
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      if [ -n "$gemini_dir" ] && [ -n "$app_dir" ]; then
        mkdir -p "$gemini_dir/$app_dir/log"
        printf 'keyringAuth: loaded token, expired=true\ntoken refresh failed due to network error: Post "https://oauth2.googleapis.com/token": EOF (secret=top-secret-refresh-token-12345)\n' > "$gemini_dir/$app_dir/log/cli-20261230_023612.log"
      fi
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"Authentication required"}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewAgyHarness()
		h.binary, h.acpSupported = script, map[string]bool{script: true}
		defer h.Close()

		_, err := h.RunTurn(context.Background(), RunOptions{
			Bot:           config.BotConfig{ID: "forge", Workspace: dir, PermissionMode: config.PermissionModeAuto},
			Prompt:        "check",
			Ephemeral:     true,
			RedactSecrets: []string{"top-secret-refresh-token-12345"},
		})
		tbFailIf(t, err == nil, "expected error")
		msg := err.Error()
		tbFailIf(t, !strings.Contains(msg, "network error during auth/token refresh"), "expected network auth error explanation, got %q", msg)
		tbFailIf(t, !strings.Contains(msg, "oauth2.googleapis.com/token"), "expected underlying token refresh clue in %q", msg)
		tbFailIf(t, strings.Contains(msg, "Authentication required"), "must not retain misleading Authentication required substring: %q", msg)
		tbFailIf(t, strings.Contains(msg, "top-secret-refresh-token-12345"), "secret leaked into error: %q", msg)
		ce := ClassifyError(err, "")
		tbFailIf(t, ce.Kind != ErrorKindTransient || !ce.Retryable, "expected ErrorKindTransient (retryable=true), got %+v", ce)
	})

	t.Run("preserves ErrorKindAuthRequired when genuinely unauthenticated without network error", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		script := filepath.Join(dir, "fake-agy-real-auth.sh")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf 'no credentials stored in keyring\n' >&2
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"Authentication required"}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewAgyHarness()
		h.binary, h.acpSupported = script, map[string]bool{script: true}
		defer h.Close()

		_, err := h.RunTurn(context.Background(), RunOptions{
			Bot:       config.BotConfig{ID: "forge", Workspace: dir, PermissionMode: config.PermissionModeAuto},
			Prompt:    "check",
			Ephemeral: true,
		})
		tbFailIf(t, err == nil, "expected error")
		msg := err.Error()
		tbFailIf(t, !strings.Contains(msg, "Authentication required") || !strings.Contains(msg, "no credentials stored in keyring"), "expected auth error with stderr detail, got %q", msg)
		ce := ClassifyError(err, "")
		tbFailIf(t, ce.Kind != ErrorKindAuthRequired || ce.Retryable, "expected ErrorKindAuthRequired (retryable=false), got %+v", ce)
	})

	t.Run("generic ACP harness also enriches session/new network-masked auth error", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		script := filepath.Join(dir, "fake-acp-net-auth.sh")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf 'Post "https://auth.example.com/token": dial tcp 10.0.0.1:443: i/o timeout\n' >&2
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"Authentication required"}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewACPHarness(ACPOptions{Kind: "qoder", Label: "Qoder", Binaries: []string{script}})
		defer h.Close()

		_, err := h.RunTurn(context.Background(), RunOptions{
			Bot:       config.BotConfig{ID: "forge", Workspace: dir, PermissionMode: config.PermissionModeAuto},
			Prompt:    "check",
			Ephemeral: true,
		})
		tbFailIf(t, err == nil, "expected error")
		msg := err.Error()
		tbFailIf(t, !strings.Contains(msg, "network error during auth/token refresh") || !strings.Contains(msg, "i/o timeout"), "expected enriched network auth error, got %q", msg)
		ce := ClassifyError(err, "")
		tbFailIf(t, ce.Kind != ErrorKindTransient || !ce.Retryable, "expected ErrorKindTransient, got %+v", ce)
	})
}

func TestAgyACPEmptyCatalogTransientErrorAndRetry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script test")
	}
	t.Parallel()

	t.Run("recovers automatically via bounded retry when attempt 1 hits TLS handshake timeout and empty catalog", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		attemptsFile := filepath.Join(dir, "attempts.log")
		setModelLog := filepath.Join(dir, "set_model.log")
		script := filepath.Join(dir, "fake-agy-empty-catalog-recover.sh")
		body := `#!/bin/sh
gemini_dir=""
app_dir=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "--gemini-dir" ]; then gemini_dir="$arg"; fi
  if [ "$prev" = "--app-data-dir" ]; then app_dir="$arg"; fi
  prev="$arg"
done
echo "attempt" >> "` + attemptsFile + `"
attempt=$(wc -l < "` + attemptsFile + `" | tr -d ' ')
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      if [ "$attempt" -eq 1 ]; then
        if [ -n "$gemini_dir" ] && [ -n "$app_dir" ]; then
          mkdir -p "$gemini_dir/$app_dir/log"
          printf 'W1230 19:00:10.000 server.go:896] failed to get model config: Post "https://daily-cloudcode-pa.googleapis.com/v1internal:loadCodeAssist": net/http: TLS handshake timeout\n' > "$gemini_dir/$app_dir/log/acp-server-20261230_190000-1.log"
        fi
        printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-empty-1"}}\n' "$id"
      else
        printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-ok-2","models":{"currentModelId":"gemini-4-neon-high","availableModels":[{"modelId":"gemini-4-neon-high","name":"Gemini Neon (High)"},{"modelId":"gemini-4-neon-medium","name":"Gemini Neon (Medium)"}]}}}\n' "$id"
      fi
      ;;
    *'"method":"session/set_model"'*)
      echo "SET_MODEL:$attempt:$line" >> "` + setModelLog + `"
      if [ "$attempt" -eq 1 ]; then
        printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"Unknown model ID: gemini-4-neon-medium"}}\n' "$id"
      else
        printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      fi
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"recovered-ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewAgyHarness()
		h.binary, h.acpSupported = script, map[string]bool{script: true}
		h.catalogRetryBackoff = func(int) time.Duration { return time.Millisecond }
		defer h.Close()

		res, err := h.RunTurn(context.Background(), RunOptions{
			Bot:       config.BotConfig{ID: "pebble", Workspace: dir, Model: "gemini-4-neon-medium", PermissionMode: config.PermissionModeAuto},
			Prompt:    "evening closure",
			Ephemeral: true,
		})
		tbFailIf(t, err != nil, "expected automatic recovery, got err=%v", err)
		tbFailIf(t, res.Text != "recovered-ok" || res.Model != "gemini-4-neon-medium", "unexpected result: %+v", res)

		rawAttempts := strings.TrimSpace(string(tbVal(os.ReadFile(attemptsFile))(t)))
		tbFailIf(t, len(strings.Split(rawAttempts, "\n")) != 2, "expected exactly 2 attempts, got:\n%s", rawAttempts)
		rawSetModel := string(tbVal(os.ReadFile(setModelLog))(t))
		tbFailIf(t, strings.Contains(rawSetModel, "SET_MODEL:1:"), "must not blindly send set_model on degraded empty catalog attempt 1:\n%s", rawSetModel)
		tbFailIf(t, !strings.Contains(rawSetModel, `SET_MODEL:2:`), "expected set_model on attempt 2:\n%s", rawSetModel)

		// Live session models should also be recorded back into AgyHarness.
		models, err := h.Models(context.Background())
		tbFailIf(t, err != nil || len(models) != 2, "expected recorded live models, got models=%v err=%v", models, err)
	})

	t.Run("reads ephemeral acp-server log before tempDir cleanup on late set_model failure and never reports Unknown model ID", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		attemptsFile := filepath.Join(dir, "attempts.log")
		script := filepath.Join(dir, "fake-agy-late-log-tls.sh")
		body := `#!/bin/sh
gemini_dir=""
app_dir=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "--gemini-dir" ]; then gemini_dir="$arg"; fi
  if [ "$prev" = "--app-data-dir" ]; then app_dir="$arg"; fi
  prev="$arg"
done
echo "attempt" >> "` + attemptsFile + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-late-1"}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*|*'"method":"session/set_config_option"'*)
      if [ -n "$gemini_dir" ] && [ -n "$app_dir" ]; then
        mkdir -p "$gemini_dir/$app_dir/log"
        printf 'Cache(availableModels) failed: Post "https://daily-cloudcode-pa.googleapis.com/v1internal:loadCodeAssist": net/http: TLS handshake timeout (tok=super-secret-oauth-token)\n' > "$gemini_dir/$app_dir/log/acp-server-20261230_190001-2.log"
      fi
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"Unknown model ID: gemini-4-neon-medium"}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewAgyHarness()
		h.binary, h.acpSupported = script, map[string]bool{script: true}
		h.catalogMaxRetries = 2
		h.catalogRetryBackoff = func(int) time.Duration { return time.Millisecond }
		defer h.Close()

		_, err := h.RunTurn(context.Background(), RunOptions{
			Bot:           config.BotConfig{ID: "pebble", Workspace: dir, Model: "gemini-4-neon-medium", PermissionMode: config.PermissionModeAuto},
			Prompt:        "evening closure",
			Ephemeral:     true,
			RedactSecrets: []string{"super-secret-oauth-token"},
		})
		tbFailIf(t, err == nil, "expected error after retries exhausted")
		msg := err.Error()
		tbFailIf(t, !strings.Contains(msg, "failed to load model catalog"), "expected transient catalog diagnostic, got %q", msg)
		tbFailIf(t, !strings.Contains(msg, "TLS handshake timeout"), "expected TLS handshake timeout clue from ephemeral log before cleanup, got %q", msg)
		tbFailIf(t, strings.Contains(msg, "Unknown model ID"), "must not retain misleading Unknown model ID substring: %q", msg)
		tbFailIf(t, strings.Contains(msg, "super-secret-oauth-token"), "secret leaked into error: %q", msg)
		ce := ClassifyError(err, "")
		tbFailIf(t, ce.Kind != ErrorKindTransient || !ce.Retryable || !ce.IsTransientRetryable(), "expected ErrorKindTransient retryable, got %+v", ce)

		rawAttempts := strings.TrimSpace(string(tbVal(os.ReadFile(attemptsFile))(t)))
		tbFailIf(t, len(strings.Split(rawAttempts, "\n")) != 3, "expected 3 total attempts (1 initial + 2 retries), got:\n%s", rawAttempts)
	})

	t.Run("classifies empty-catalog Unknown model ID as transient when model is already known in cached catalog", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		script := filepath.Join(dir, "fake-agy-known-empty.sh")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-known-empty-1"}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*|*'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"Unknown model ID: gemini-4-neon-medium"}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewAgyHarness()
		h.binary, h.acpSupported = script, map[string]bool{script: true}
		h.catalogMaxRetries = -1 // single attempt to assert classification directly
		h.models = []string{"gemini-4-neon-medium", "gemini-4-neon-high"}
		defer h.Close()

		_, err := h.RunTurn(context.Background(), RunOptions{
			Bot:       config.BotConfig{ID: "pebble", Workspace: dir, Model: "gemini-4-neon-medium", PermissionMode: config.PermissionModeAuto},
			Prompt:    "check",
			Ephemeral: true,
		})
		tbFailIf(t, err == nil, "expected error")
		tbFailIf(t, strings.Contains(err.Error(), "Unknown model ID"), "must not report Unknown model ID for known model on empty catalog: %q", err.Error())
		ce := ClassifyError(err, "")
		tbFailIf(t, ce.Kind != ErrorKindTransient || !ce.Retryable, "expected ErrorKindTransient, got %+v", ce)
	})

	t.Run("preserves non-retryable ErrorKindRuntime for genuinely unknown model without network error", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		attemptsFile := filepath.Join(dir, "attempts.log")
		script := filepath.Join(dir, "fake-agy-real-unknown.sh")
		body := `#!/bin/sh
echo "attempt" >> "` + attemptsFile + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-real-unknown-1"}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*|*'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"Unknown model ID: totally-bogus-model"}}\n' "$id"
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewAgyHarness()
		h.binary, h.acpSupported = script, map[string]bool{script: true}
		h.models = []string{"gemini-4-neon-medium"}
		h.catalogRetryBackoff = func(int) time.Duration { return time.Millisecond }
		defer h.Close()

		_, err := h.RunTurn(context.Background(), RunOptions{
			Bot:       config.BotConfig{ID: "pebble", Workspace: dir, Model: "totally-bogus-model", PermissionMode: config.PermissionModeAuto},
			Prompt:    "check",
			Ephemeral: true,
		})
		tbFailIf(t, err == nil, "expected error")
		tbFailIf(t, !strings.Contains(err.Error(), "Unknown model ID: totally-bogus-model"), "expected original Unknown model ID error, got %q", err.Error())
		ce := ClassifyError(err, "")
		tbFailIf(t, ce.Kind != ErrorKindRuntime || ce.Retryable, "expected non-retryable ErrorKindRuntime, got %+v", ce)
		rawAttempts := strings.TrimSpace(string(tbVal(os.ReadFile(attemptsFile))(t)))
		tbFailIf(t, len(strings.Split(rawAttempts, "\n")) != 1, "must not retry genuinely unknown model, got:\n%s", rawAttempts)
	})
}

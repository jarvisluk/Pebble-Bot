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

func TestAgyHarnessRunTurnAndWorkspaceFiles(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(filepath.Join(ws, ".agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Existing third-party server should be preserved while legacy bot-hub server/rule migrate.
	if err := os.MkdirAll(filepath.Join(ws, ".agents", "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".agents", "mcp_config.json"), []byte(`{"mcpServers":{"keep":{"command":"echo"},"bot-hub":{"command":"/old/bot-hub"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".agents", "rules", "bot-hub.md"), []byte("legacy rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	instPath := filepath.Join(tmp, "PEBBLE.md")
	if err := os.WriteFile(instPath, []byte("# Pebble Platform Guide\n- Stay focused.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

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
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("AGY_BIN", fakeAgy)

	h := NewAgyHarness()
	h.acpSupported = map[string]bool{fakeAgy: false}
	t.Cleanup(h.Close)

	models, err := h.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0] != "gemini-4-neon-medium" || models[1] != "claude-sonnet-5-5-medium" {
		t.Fatalf("unexpected models: %+v", models)
	}

	var streamed strings.Builder
	var tools []string
	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                      config.BotConfig{ID: "dev", Workspace: ws, Model: "gemini-4-neon-medium"},
		Prompt:                   "hi",
		PlatformInstructionsPath: instPath,
		MCPCommand:               []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "dev"},
		MCPEnv:                   map[string]string{"PEBBLE_API_TOKEN": "tok-123"},
		OnText:                   func(c string) { streamed.WriteString(c) },
		OnToolUse:                func(name string) { tools = append(tools, name) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if res1.SessionID != "conv-agy-1" || res1.Text != "Hello" || streamed.String() != "Hello" {
		t.Fatalf("unexpected turn 1 result: %+v streamed=%q", res1, streamed.String())
	}
	if len(tools) != 1 || tools[0] != "run_command" {
		t.Fatalf("expected tool run_command once, got %+v", tools)
	}
	if res1.Usage.InputTokens != 100 || res1.Usage.OutputTokens != 20 || res1.Usage.CacheReadTokens != 50 {
		t.Fatalf("unexpected turn 1 usage: %+v", res1.Usage)
	}

	// Second turn reuses the same process and computes delta usage from cumulative counters.
	res2, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "dev", Workspace: ws, Model: "gemini-4-neon-medium"},
		SessionID: res1.SessionID,
		Prompt:    "next",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Text != "World" || res2.Usage.InputTokens != 30 || res2.Usage.OutputTokens != 15 || res2.Usage.CacheReadTokens != 70 {
		t.Fatalf("unexpected turn 2 result: %+v", res2)
	}

	// Verify .agents/mcp_config.json and .agents/rules/pebble.md (and legacy bot-hub removal)
	mcpRaw, err := os.ReadFile(filepath.Join(ws, ".agents", "mcp_config.json"))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(ws, ".agents", "mcp_config.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on mcp_config.json, got %v (err=%v)", info.Mode().Perm(), err)
	}
	var mcpDoc map[string]map[string]any
	if err := json.Unmarshal(mcpRaw, &mcpDoc); err != nil {
		t.Fatal(err)
	}
	if mcpDoc["mcpServers"]["keep"] == nil || mcpDoc["mcpServers"]["pebble"] == nil || mcpDoc["mcpServers"]["bot-hub"] != nil {
		t.Fatalf("unexpected mcp_config.json: %s", mcpRaw)
	}

	ruleRaw, err := os.ReadFile(filepath.Join(ws, ".agents", "rules", "pebble.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ruleRaw), "trigger: always_on") || !strings.Contains(string(ruleRaw), "Stay focused.") {
		t.Fatalf("unexpected rule file:\n%s", ruleRaw)
	}
	if _, err := os.Stat(filepath.Join(ws, ".agents", "rules", "bot-hub.md")); !os.IsNotExist(err) {
		t.Fatalf("expected legacy .agents/rules/bot-hub.md removed, got err=%v", err)
	}
}

func TestAgyModelsStripsSpinner(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	fakeAgy := filepath.Join(tmp, "agy")
	script := "#!/bin/sh\n" +
		"printf '\\r⠋ Fetching available models...\\r⠙ Fetching available models...\\rgemini-4-neon-high             Gemini 4 Neon (High)\\n'\n" +
		"printf 'claude-opus-5-5-high           Claude Opus 5.5 (High)\\n'\n"
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &AgyHarness{binary: fakeAgy}
	models, err := h.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0] != "gemini-4-neon-high" || models[1] != "claude-opus-5-5-high" {
		t.Fatalf("unexpected parsed agy models: %#v", models)
	}
	names := h.ModelDisplayNames(context.Background())
	if names["gemini-4-neon-high"] != "Gemini 4 Neon (High)" || names["claude-opus-5-5-high"] != "Claude Opus 5.5 (High)" {
		t.Fatalf("unexpected parsed agy display names: %#v", names)
	}
}

func TestAgyEphemeralDoesNotReuseOrPollutePool(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	pidLog := filepath.Join(tmp, "pids.log")
	fakeAgy := filepath.Join(tmp, "agy")
	script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  exit 1
fi
echo "$$:$*" >> ` + pidLog + `
while IFS= read -r line; do
  echo '{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","response":"ok"}}'
done
`
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &AgyHarness{binary: fakeAgy, acpSupported: map[string]bool{fakeAgy: false}}
	defer h.Close()

	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "dev", Workspace: ws},
		SessionID: "conv-1",
		Prompt:    "main",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "dev", Workspace: ws},
		SessionID: "conv-1",
		Ephemeral: true,
		Prompt:    "routine",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "dev", Workspace: ws},
		SessionID: "conv-1",
		Prompt:    "main2",
	}); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(pidLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 process launches (1 persistent + 1 ephemeral), got %d:\n%s", len(lines), raw)
	}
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
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(tmp, "acp-events.log")
	pidLog := filepath.Join(tmp, "acp-pids.log")
	fakeAgy := filepath.Join(tmp, "agy")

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
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewAgyHarness()
	h.binary = fakeAgy
	h.acpSupported = map[string]bool{fakeAgy: true}
	defer h.Close()

	caps := h.PermissionCapabilities()
	if !caps.InteractiveApproval || !caps.SupportsAllowAlways || len(caps.Modes) != 3 {
		t.Fatalf("unexpected PermissionCapabilities: %+v", caps)
	}

	// Create tiny 1x1 PNG attachment to verify ACP image block generation.
	imgPath := filepath.Join(tmp, "tiny.png")
	if err := os.WriteFile(imgPath, []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Turn 1: legacy "edit" mode normalizes to "ask" (stays on initial "default" ACP mode, never sends "accept-edits").
	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:             "dev",
			Workspace:      ws,
			Model:          "gemini-4-neon-medium",
			PermissionMode: "edit",
		},
		Prompt:      "first",
		Attachments: []Attachment{{ID: "img1", Kind: "image", Name: "tiny.png", MimeType: "image/png", Path: imgPath}},
	})
	if err != nil {
		t.Fatalf("turn 1 error: %v", err)
	}
	if res1.SessionID != "agy-acp-1" || res1.Usage.InputTokens != 12 || res1.Usage.OutputTokens != 8 || res1.Usage.CacheReadTokens != 4 {
		t.Fatalf("unexpected turn 1 result: %+v", res1)
	}

	// Turn 2: switch to plan mode (hot set_mode without restarting process).
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:             "dev",
			Workspace:      ws,
			Model:          "gemini-4-neon-medium",
			PermissionMode: config.PermissionModePlan,
		},
		SessionID: res1.SessionID,
		Prompt:    "plan step",
	}); err != nil {
		t.Fatalf("turn 2 error: %v", err)
	}

	// Turn 3: switch back to ask mode ("default") on the same pooled process and trigger permission.
	var gotReq PermissionRequest
	res3, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:             "dev",
			Workspace:      ws,
			Model:          "gemini-4-neon-medium",
			PermissionMode: config.PermissionModeAsk,
		},
		SessionID: res1.SessionID,
		Prompt:    "trigger_perm",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			gotReq = req
			return PermissionResponse{Decision: "allow_once"}, nil
		},
	})
	if err != nil {
		t.Fatalf("turn 3 error: %v", err)
	}
	if res3.Text != "acp ok" || gotReq.Kind != "shell" || gotReq.RawInput["api_key"] != "[REDACTED]" {
		t.Fatalf("unexpected turn 3 result/perm: res=%+v req=%+v", res3, gotReq)
	}

	// Verify available_commands_update cached into ListCommands.
	cmds, err := h.ListCommands(context.Background(), config.BotConfig{ID: "dev", Workspace: ws})
	if err != nil {
		t.Fatal(err)
	}
	assertHasCommand(t, cmds, "audit")

	pidRaw, err := os.ReadFile(pidLog)
	if err != nil {
		t.Fatal(err)
	}
	pidLines := strings.Split(strings.TrimSpace(string(pidRaw)), "\n")
	if len(pidLines) != 1 {
		t.Fatalf("expected 1 pooled ACP process across legacy edit->plan->ask switches, got %d:\n%s", len(pidLines), pidRaw)
	}
	if strings.Contains(pidLines[0], "--dangerously-skip-permissions") {
		t.Fatalf("non-auto ACP launch must not pass --dangerously-skip-permissions: %s", pidLines[0])
	}

	evtRaw, _ := os.ReadFile(logFile)
	evtStr := string(evtRaw)
	for _, want := range []string{
		`"type":"image"`,
		`"modeId":"default"`,
		`"modeId":"plan"`,
		`"id":"perm-str-1"`,
		`"optionId":"allow"`,
	} {
		if !strings.Contains(evtStr, want) {
			t.Fatalf("expected %q in ACP log, got:\n%s", want, evtStr)
		}
	}
	if strings.Contains(evtStr, `"modeId":"accept-edits"`) {
		t.Fatalf("unexpected legacy accept-edits modeId in ACP log:\n%s", evtStr)
	}

	// Turn 4: Interrupt during pending permission sends session/cancel and returns interrupted.
	turnCtx, cancelTurn := context.WithCancel(context.Background())
	permStarted := make(chan struct{})
	go func() {
		<-permStarted
		cancelTurn()
	}()
	_, intErr := h.RunTurn(turnCtx, RunOptions{
		Bot: config.BotConfig{
			ID:             "dev",
			Workspace:      ws,
			PermissionMode: config.PermissionModeAsk,
		},
		SessionID: res1.SessionID,
		Prompt:    "trigger_hang",
		OnPermission: func(pCtx context.Context, _ PermissionRequest) (PermissionResponse, error) {
			close(permStarted)
			<-pCtx.Done()
			return PermissionResponse{Decision: "cancelled"}, pCtx.Err()
		},
	})
	if intErr == nil || !strings.Contains(intErr.Error(), "interrupted") {
		t.Fatalf("expected interrupted error, got %v", intErr)
	}
}

func TestAgyACPSetsModelAndIsolatesEphemeral(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeAgy := filepath.Join(tmp, "agy")
	logFile := filepath.Join(tmp, "acp.log")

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
	if err := os.WriteFile(fakeAgy, []byte(agyScript), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewAgyHarness()
	h.binary = fakeAgy
	h.acpSupported = map[string]bool{fakeAgy: true}
	defer h.Close()

	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:             "dev",
			Workspace:      ws,
			Model:          "claude-opus",
			PermissionMode: config.PermissionModeAuto,
		},
		Prompt: "hi",
	})
	if err != nil {
		t.Fatalf("acp RunTurn failed: %v", err)
	}
	if res.Text != "via acp" {
		t.Fatalf("unexpected text: %q", res.Text)
	}

	// Ephemeral turn launches separately without session/resume.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:             "dev",
			Workspace:      ws,
			Model:          "claude-opus",
			PermissionMode: config.PermissionModeAuto,
		},
		SessionID: "acp-1",
		Ephemeral: true,
		Prompt:    "routine",
	}); err != nil {
		t.Fatalf("ephemeral Turn failed: %v", err)
	}

	raw, _ := os.ReadFile(logFile)
	s := string(raw)
	if !strings.Contains(s, "SET_MODEL:") {
		t.Fatalf("expected session/set_model to be called:\n%s", s)
	}
	if !strings.Contains(s, "LAUNCH:acp --dangerously-skip-permissions") {
		t.Fatalf("expected direct agy acp launch with --dangerously-skip-permissions:\n%s", s)
	}
	if strings.Contains(s, "RESUME") {
		t.Fatalf("ephemeral turn must not call session/resume:\n%s", s)
	}
}

func TestAgyStreamJSONFallback(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	argsLog := filepath.Join(tmp, "args.log")
	fakeAgy := filepath.Join(tmp, "agy")
	// Binary pretends to support ACP on --help, then emits stream-json init line so harness falls back.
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
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewAgyHarness()
	h.binary = fakeAgy
	defer h.Close()

	// 1. Legacy stream-json fallback must fail closed for ask/edit mode (never silently map to --mode auto).
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:             "dev",
			Workspace:      ws,
			PermissionMode: "edit",
		},
		Prompt: "hi",
	}); err == nil || !strings.Contains(err.Error(), "ask permission mode") {
		t.Fatalf("expected legacy stream-json fallback to reject edit/ask mode fail-closed, got err=%v", err)
	}
	if raw, _ := os.ReadFile(argsLog); strings.Contains(string(raw), "--mode auto") {
		t.Fatalf("legacy stream-json must never map ask/edit to --mode auto, got:\n%s", raw)
	}

	// 2. Plan mode succeeds via stream-json fallback with --mode plan.
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:             "dev",
			Workspace:      ws,
			PermissionMode: config.PermissionModePlan,
		},
		Prompt: "hi",
	})
	if err != nil {
		t.Fatalf("fallback plan RunTurn failed: %v", err)
	}
	if res.Text != "fallback ok" || res.SessionID != "fallback-1" {
		t.Fatalf("unexpected fallback result: %+v", res)
	}
	raw, _ := os.ReadFile(argsLog)
	if !strings.Contains(string(raw), "--mode plan") {
		t.Fatalf("expected fallback stream-json for plan mode to pass --mode plan, got:\n%s", raw)
	}
	if strings.Contains(string(raw), "accept-edits") || strings.Contains(string(raw), "--mode auto") {
		t.Fatalf("unexpected auto/accept-edits flag in plan fallback:\n%s", raw)
	}
}

func TestAgyTransientProbeTimeoutAndCancelDoNotPoisonACPCache(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)

	t.Run("probe ctx cancel does not cache false or fall back to stream-json", func(t *testing.T) {
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		streamMarker := filepath.Join(tmp, "stream-called")
		fakeAgy := filepath.Join(tmp, "agy-cancel")
		script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  sleep 5
  echo "Agent Client Protocol"
  exit 0
fi
: > "` + streamMarker + `"
exit 1
`
		if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}

		h := NewAgyHarness()
		h.binary = fakeAgy
		defer h.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
		defer cancel()
		if _, err := h.RunTurn(ctx, RunOptions{
			Bot:    config.BotConfig{ID: "dev", Workspace: ws, PermissionMode: config.PermissionModeAsk},
			Prompt: "hi",
		}); err == nil {
			t.Fatal("expected error when ctx cancels during ACP probe")
		}
		if _, err := os.Stat(streamMarker); !os.IsNotExist(err) {
			t.Fatal("cancelled ACP probe must never fall back to legacy stream-json")
		}
		h.acpProbeMu.Lock()
		val, cached := h.acpSupported[fakeAgy]
		h.acpProbeMu.Unlock()
		if cached && !val {
			t.Fatal("cancelled ACP probe poisoned acpSupported cache with false")
		}
	})

	t.Run("probe timeout still attempts ACP and caches true on success", func(t *testing.T) {
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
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
		if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}

		h := NewAgyHarness()
		h.binary = fakeAgy
		h.probeTimeout = 80 * time.Millisecond
		defer h.Close()

		res, err := h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "dev", Workspace: ws, PermissionMode: config.PermissionModeAuto},
			Prompt: "hi",
		})
		if err != nil {
			t.Fatalf("expected ACP turn to succeed after probe timeout, got %v", err)
		}
		if res.Text != "acp survived" {
			t.Fatalf("res.Text = %q, want 'acp survived'", res.Text)
		}
		h.acpProbeMu.Lock()
		val, cached := h.acpSupported[fakeAgy]
		h.acpProbeMu.Unlock()
		if !cached || !val {
			t.Fatalf("expected acpSupported[fakeAgy]=true after successful ACP init, got cached=%v val=%v", cached, val)
		}
	})
}

func TestAgyEphemeralAndNoPoolDoNotOverwriteSharedMCPConfig(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	bot := config.BotConfig{ID: "agy-r4", Workspace: ws}
	if err := writeAgyWorkspaceFiles(ws, RunOptions{
		Bot:        bot,
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "agy-r4"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "main-agy-token"},
	}); err != nil {
		t.Fatal(err)
	}
	mcpPath := filepath.Join(ws, ".agents", "mcp_config.json")
	beforeRaw, err := os.ReadFile(mcpPath)
	if err != nil {
		t.Fatal(err)
	}

	// 1. ACP mode: ephemeral & NoPool must pass per-run mcpServers via ACP without overwriting .agents/mcp_config.json.
	acpLog := filepath.Join(tmp, "acp-mcp.log")
	fakeACP := filepath.Join(tmp, "agy-acp")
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
	if err := os.WriteFile(fakeACP, []byte(acpScript), 0o755); err != nil {
		t.Fatal(err)
	}
	hACP := &AgyHarness{binary: fakeACP, acpSupported: map[string]bool{fakeACP: true}}
	defer hACP.Close()

	for _, tc := range []struct {
		ephemeral bool
		noPool    bool
		tok       string
	}{
		{ephemeral: true, tok: "pbl_s_acp_eph"},
		{noPool: true, tok: "pbl_s_acp_wrk"},
	} {
		if _, err := hACP.RunTurn(context.Background(), RunOptions{
			Bot:        bot,
			Prompt:     "hi",
			Ephemeral:  tc.ephemeral,
			NoPool:     tc.noPool,
			MCPCommand: []string{"/usr/local/bin/pebble", "mcp"},
			MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": tc.tok, "PEBBLE_MCP_ROLE": "computer_use"},
		}); err != nil {
			t.Fatalf("agy ACP isolated turn failed: %v", err)
		}
	}

	// 2. Legacy stream-json mode: ephemeral & NoPool must pass MCPEnv via env without overwriting .agents/mcp_config.json.
	streamLog := filepath.Join(tmp, "stream-env.log")
	fakeStream := filepath.Join(tmp, "agy-stream")
	streamScript := `#!/bin/sh
printf 'TOK=%s ROLE=%s\n' "$PEBBLE_API_TOKEN" "$PEBBLE_MCP_ROLE" >> "` + streamLog + `"
while IFS= read -r line; do
  echo '{"event":"result","result":{"conversation_id":"conv-iso","status":"SUCCESS","response":"ok"}}'
done
`
	if err := os.WriteFile(fakeStream, []byte(streamScript), 0o755); err != nil {
		t.Fatal(err)
	}
	hStream := &AgyHarness{binary: fakeStream, acpSupported: map[string]bool{fakeStream: false}}
	defer hStream.Close()

	for _, tc := range []struct {
		ephemeral bool
		noPool    bool
		tok       string
	}{
		{ephemeral: true, tok: "pbl_s_stream_eph"},
		{noPool: true, tok: "pbl_s_stream_wrk"},
	} {
		if _, err := hStream.RunTurn(context.Background(), RunOptions{
			Bot:        bot,
			Prompt:     "hi",
			Ephemeral:  tc.ephemeral,
			NoPool:     tc.noPool,
			MCPCommand: []string{"/usr/local/bin/pebble", "mcp"},
			MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": tc.tok, "PEBBLE_MCP_ROLE": "computer_use"},
		}); err != nil {
			t.Fatalf("agy stream isolated turn failed: %v", err)
		}
	}

	afterRaw, err := os.ReadFile(mcpPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(beforeRaw) != string(afterRaw) {
		t.Fatalf("Ephemeral/NoPool clobbered shared .agents/mcp_config.json:\nbefore:\n%s\nafter:\n%s", beforeRaw, afterRaw)
	}
	acpRaw, _ := os.ReadFile(acpLog)
	if !strings.Contains(string(acpRaw), "pbl_s_acp_eph") || !strings.Contains(string(acpRaw), "pbl_s_acp_wrk") {
		t.Fatalf("expected ACP session/new mcpServers to carry per-run tokens, got:\n%s", acpRaw)
	}
	streamRaw, _ := os.ReadFile(streamLog)
	if !strings.Contains(string(streamRaw), "TOK=pbl_s_stream_eph ROLE=computer_use") ||
		!strings.Contains(string(streamRaw), "TOK=pbl_s_stream_wrk ROLE=computer_use") {
		t.Fatalf("expected legacy stream-json child env to carry per-run MCPEnv, got:\n%s", streamRaw)
	}
}

func TestAgyStreamPermissionModeMappingAndPoolKeys(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)

	// 1. Unit-check agyStreamModeArgs mapping for every permission mode.
	for _, tc := range []struct {
		mode    string
		want    string
		wantErr bool
	}{
		{mode: "", want: "--dangerously-skip-permissions"},
		{mode: config.PermissionModeAuto, want: "--dangerously-skip-permissions"},
		{mode: config.PermissionModePlan, want: "--mode plan"},
		{mode: config.PermissionModeAsk, wantErr: true},
		{mode: "edit", wantErr: true},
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

	// 2. Pool key must separate processes by workspace and must not reuse across empty SessionID.
	tmp := t.TempDir()
	ws1 := filepath.Join(tmp, "ws1")
	ws2 := filepath.Join(tmp, "ws2")
	for _, d := range []string{ws1, ws2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pwdLog := filepath.Join(tmp, "pwd.log")
	fakeStream := filepath.Join(tmp, "agy-pool")
	script := `#!/bin/sh
printf 'PID=%d PWD=%s\n' "$$" "$PWD" >> "` + pwdLog + `"
while IFS= read -r line; do
  echo '{"event":"result","result":{"conversation_id":"conv-shared","status":"SUCCESS","response":"ok"}}'
done
`
	if err := os.WriteFile(fakeStream, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &AgyHarness{binary: fakeStream, acpSupported: map[string]bool{fakeStream: false}}
	defer h.Close()

	// Turn 1 in ws1 with sessionID "conv-shared".
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "b1", Workspace: ws1, PermissionMode: config.PermissionModeAuto},
		SessionID: "conv-shared",
		Prompt:    "hi",
	}); err != nil {
		t.Fatalf("ws1 turn failed: %v", err)
	}
	// Turn 2 with same bot ID + same sessionID but different workspace must spawn a fresh proc in ws2.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "b1", Workspace: ws2, PermissionMode: config.PermissionModeAuto},
		SessionID: "conv-shared",
		Prompt:    "hi",
	}); err != nil {
		t.Fatalf("ws2 turn failed: %v", err)
	}
	// Turn 3 with empty SessionID must spawn a fresh proc (never reuse pooled proc with non-empty sessionID).
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "b1", Workspace: ws2, PermissionMode: config.PermissionModeAuto},
		Prompt: "fresh",
	}); err != nil {
		t.Fatalf("empty-session turn failed: %v", err)
	}

	raw, _ := os.ReadFile(pwdLog)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 separate process spawns across workspace/session boundaries, got %d:\n%s", len(lines), raw)
	}
	if !strings.Contains(lines[0], ws1) || !strings.Contains(lines[1], ws2) {
		t.Fatalf("expected spawns in ws1 then ws2, got:\n%s", raw)
	}
}

func TestAgyACPSetModelDeMorganFix(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)

	runCase := func(t *testing.T, setModelResp, setConfigResp string) (error, string) {
		t.Helper()
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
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
		if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		h := NewAgyHarness()
		h.binary = fakeAgy
		defer h.Close()

		p, err := h.startACPProc(context.Background(), fakeAgy, RunOptions{
			Bot: config.BotConfig{ID: "b1", Workspace: ws},
		}, true)
		if err != nil {
			t.Fatalf("startACPProc failed: %v", err)
		}
		defer p.kill()
		setErr := p.setModel(context.Background(), "claude-opus-4-6")
		return setErr, p.appliedModel
	}

	t.Run("set_model unsupported + set_config_option real error must return error", func(t *testing.T) {
		err, applied := runCase(t,
			`"error":{"code":-32601,"message":"Method not found"}`,
			`"error":{"code":-32602,"message":"invalid model option"}`,
		)
		if err == nil || !strings.Contains(err.Error(), "invalid model option") {
			t.Fatalf("expected set_config_option error to propagate, got err=%v", err)
		}
		if applied != "" {
			t.Fatalf("appliedModel must remain empty on error, got %q", applied)
		}
	})

	t.Run("set_model real error + set_config_option unsupported must return set_model error", func(t *testing.T) {
		err, applied := runCase(t,
			`"error":{"code":-32000,"message":"unknown model"}`,
			`"error":{"code":-32601,"message":"Method not found"}`,
		)
		if err == nil || !strings.Contains(err.Error(), "unknown model") {
			t.Fatalf("expected set_model error to propagate, got err=%v", err)
		}
		if applied != "" {
			t.Fatalf("appliedModel must remain empty on error, got %q", applied)
		}
	})

	t.Run("both unsupported returns nil without caching appliedModel", func(t *testing.T) {
		err, applied := runCase(t,
			`"error":{"code":-32601,"message":"Method not found"}`,
			`"error":{"code":-32601,"message":"Method not found"}`,
		)
		if err != nil {
			t.Fatalf("expected nil when both methods unsupported, got %v", err)
		}
		if applied != "" {
			t.Fatalf("appliedModel must not be cached when model was not applied, got %q", applied)
		}
	})

	t.Run("set_model unsupported + set_config_option succeeds caches appliedModel", func(t *testing.T) {
		err, applied := runCase(t,
			`"error":{"code":-32601,"message":"Method not found"}`,
			`"result":{"ok":true}`,
		)
		if err != nil {
			t.Fatalf("expected nil when set_config_option succeeds, got %v", err)
		}
		if applied != "claude-opus-4-6" {
			t.Fatalf("appliedModel = %q, want claude-opus-4-6", applied)
		}
	})
}

func TestAgyExternalAndIsolatedZeroPollutionAndWiring(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	instPath := filepath.Join(tmp, "PEBBLE.md")
	if err := os.WriteFile(instPath, []byte("# Pebble Guide\nAlways use ripple_post.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgWS := filepath.Join(tmp, "bot-home")
	if err := os.MkdirAll(cfgWS, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. ACP mode: NoPool, Ephemeral, and ConfigWorkspace!=Bot.Workspace never create .agents/,
	// while still sending mcpServers in session/new and injecting platform instructions on fresh sessions.
	acpLog := filepath.Join(tmp, "acp-ext.log")
	fakeACP := filepath.Join(tmp, "agy-acp-ext")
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
	if err := os.WriteFile(fakeACP, []byte(acpScript), 0o755); err != nil {
		t.Fatal(err)
	}
	hACP := &AgyHarness{binary: fakeACP, acpSupported: map[string]bool{fakeACP: true}}
	defer hACP.Close()

	extACP := filepath.Join(tmp, "ext-acp")
	if err := os.MkdirAll(extACP, 0o755); err != nil {
		t.Fatal(err)
	}

	// Turn 1: NoPool fresh session in external project worktree.
	res1, err := hACP.RunTurn(context.Background(), RunOptions{
		Bot:                      config.BotConfig{ID: "agy-ext", Workspace: extACP, PermissionMode: config.PermissionModeAuto},
		ConfigWorkspace:          cfgWS,
		NoPool:                   true,
		Prompt:                   "implement feature",
		PlatformInstructionsPath: instPath,
		MCPCommand:               []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "agy-ext"},
		MCPEnv:                   map[string]string{"PEBBLE_API_TOKEN": "pbl_s_agy_ext_1", "PEBBLE_RIPPLE_ID": "rip-1"},
	})
	if err != nil || res1.Text != "acp ext ok" {
		t.Fatalf("ACP Turn 1 failed: res=%+v err=%v", res1, err)
	}
	if _, err := os.Stat(filepath.Join(extACP, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("ACP NoPool polluted external workspace with .agents/ (err=%v)", err)
	}

	// Turn 2: NoPool follow-up with SessionID should NOT duplicate platform instructions or create .agents/.
	if _, err := hACP.RunTurn(context.Background(), RunOptions{
		Bot:                      config.BotConfig{ID: "agy-ext", Workspace: extACP, PermissionMode: config.PermissionModeAuto},
		ConfigWorkspace:          cfgWS,
		NoPool:                   true,
		SessionID:                res1.SessionID,
		Prompt:                   "follow-up turn",
		PlatformInstructionsPath: instPath,
		MCPCommand:               []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "agy-ext"},
		MCPEnv:                   map[string]string{"PEBBLE_API_TOKEN": "pbl_s_agy_ext_2"},
	}); err != nil {
		t.Fatalf("ACP Turn 2 failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(extACP, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("ACP Turn 2 polluted external workspace with .agents/ (err=%v)", err)
	}

	rawACP, err := os.ReadFile(acpLog)
	if err != nil {
		t.Fatal(err)
	}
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
	if !sawNewMCP || !sawResumeMCP {
		t.Fatalf("expected ACP session/new and session/resume to carry scoped mcpServers:\n%s", rawACP)
	}
	if len(promptLines) != 2 {
		t.Fatalf("expected 2 ACP prompts, got %d:\n%s", len(promptLines), rawACP)
	}
	if !strings.Contains(promptLines[0], "Always use ripple_post.") || !strings.Contains(promptLines[0], "implement feature") {
		t.Fatalf("Turn 1 prompt missing injected platform instructions:\n%s", promptLines[0])
	}
	if strings.Contains(promptLines[1], "Always use ripple_post.") {
		t.Fatalf("Turn 2 follow-up prompt should not duplicate platform instructions:\n%s", promptLines[1])
	}

	// 2. Legacy stream-json mode: zero workspace mutation + prompt instructions + MCPEnv.
	streamLog := filepath.Join(tmp, "stream-ext.log")
	fakeStream := filepath.Join(tmp, "agy-stream-ext")
	streamScript := `#!/bin/sh
printf 'ENV:%s\n' "$PEBBLE_API_TOKEN" >> "` + streamLog + `"
while IFS= read -r line; do
  printf 'IN:%s\n' "$line" >> "` + streamLog + `"
  echo '{"event":"result","result":{"conversation_id":"conv-ext","status":"SUCCESS","response":"stream ext ok"}}'
done
`
	if err := os.WriteFile(fakeStream, []byte(streamScript), 0o755); err != nil {
		t.Fatal(err)
	}
	hStream := &AgyHarness{binary: fakeStream, acpSupported: map[string]bool{fakeStream: false}}
	defer hStream.Close()

	extStream := filepath.Join(tmp, "ext-stream")
	if err := os.MkdirAll(extStream, 0o755); err != nil {
		t.Fatal(err)
	}
	resS, err := hStream.RunTurn(context.Background(), RunOptions{
		Bot:                      config.BotConfig{ID: "agy-ext-s", Workspace: extStream, PermissionMode: config.PermissionModeAuto},
		ConfigWorkspace:          cfgWS,
		Ephemeral:                true,
		SessionID:                "ignored-for-ephemeral",
		Prompt:                   "check repo",
		PlatformInstructionsPath: instPath,
		MCPCommand:               []string{"/usr/local/bin/pebble", "mcp"},
		MCPEnv:                   map[string]string{"PEBBLE_API_TOKEN": "pbl_s_stream_ext"},
	})
	if err != nil || resS.Text != "stream ext ok" {
		t.Fatalf("stream-json Turn failed: res=%+v err=%v", resS, err)
	}
	if _, err := os.Stat(filepath.Join(extStream, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("stream-json Ephemeral polluted external workspace with .agents/ (err=%v)", err)
	}
	rawStream, err := os.ReadFile(streamLog)
	if err != nil {
		t.Fatal(err)
	}
	sStream := string(rawStream)
	if !strings.Contains(sStream, "ENV:pbl_s_stream_ext") || !strings.Contains(sStream, "Always use ripple_post.") {
		t.Fatalf("expected stream-json env and injected platform instructions:\n%s", sStream)
	}
}

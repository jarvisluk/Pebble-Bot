package harness

import (
	"bot-hub/internal/config"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWritePiMCPConfigPreservesExistingServers(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	piDir := filepath.Join(ws, ".pi")
	tbMust(t, os.MkdirAll(piDir, 0o755))
	mcpPath := filepath.Join(piDir, "mcp.json")
	tbMust(t, os.WriteFile(mcpPath, []byte(`{"mcpServers":{"keep":{"command":"echo","args":["hi"]},"bot-hub":{"command":"/old/bot-hub"}}}`), 0o644))
	h := &PiHarness{}
	err := h.writePiMCPConfig(ws, RunOptions{MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "pi-bot"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-pi"}})
	tbFailIf(t, err != nil, "writePiMCPConfig failed: %v", err)
	if info, err := os.Stat(mcpPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on .pi/mcp.json, got %v (err=%v)", info.Mode().Perm(), err)
	}
	raw := tbVal(os.ReadFile(mcpPath))(t)
	var doc struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	tbMust(t, json.Unmarshal(raw, &doc))
	tbFailIf(t, doc.MCPServers["keep"] == nil || doc.MCPServers["pebble"] == nil || doc.MCPServers["bot-hub"] != nil, "expected keep and pebble (and no legacy bot-hub) in .pi/mcp.json: %s", raw)
}
func TestPiExtensionUIRequestQuestionFlow(t *testing.T) {
	dir := t.TempDir()
	outLog, script := filepath.Join(dir, "stdin.log"), filepath.Join(dir, "fake-pi.sh")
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
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	t.Setenv("PI_BIN", script)
	h := NewPiHarness()
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var seen []QuestionRequest
	res, err := h.RunTurn(ctx, RunOptions{
		Bot: config.BotConfig{ID: "pi-bot", Workspace: dir}, Ephemeral: true, Prompt: "hi",
		OnQuestion: func(_ context.Context, req QuestionRequest) (QuestionResponse, error) {
			if seen = append(seen, req); len(seen) == 1 {
				return QuestionResponse{Answers: map[string]any{"value": "tea"}}, nil
			}
			return QuestionResponse{Answers: map[string]any{"value": true}}, nil
		},
	})
	tbFailIf(t, err != nil, "RunTurn failed: %v", err)
	tbFailIf(t, res.Text != "confirmed tea", "unexpected text: %q", res.Text)
	tbFailIf(t, len(seen) != 2 || seen[0].Fields[0].Type != "string" || len(seen[0].Fields[0].Options) != 2 || seen[1].Fields[0].Type != "boolean", "unexpected questions seen: %+v", seen)
	if logged, _ := os.ReadFile(outLog); !strings.Contains(string(logged), `"value":"tea"`) || !strings.Contains(string(logged), `"confirmed":true`) {
		t.Fatalf("expected extension_ui_response in stdin log, got:\n%s", logged)
	}
}
func TestPiGetCommandsAndCompact(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	outLog, script := filepath.Join(dir, "stdin.log"), filepath.Join(dir, "fake-pi.sh")
	sh := fmt.Sprintf(
		`#!/bin/sh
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
`,
		outLog,
	)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bot := config.BotConfig{ID: "pi-cmd", Workspace: dir}
	res := tbVal(h.RunTurn(ctx, RunOptions{Bot: bot, Prompt: "/compact keep decisions"}))(t, "compact RunTurn failed: %v")
	tbFailIf(t, res.Text != "compacted summary", "unexpected compact text: %q", res.Text)
	tbFailIf(t, res.Usage.ContextWindowTokens != 200000, "expected context window 200000 after compact, got %d", res.Usage.ContextWindowTokens)
	cmds := tbVal(h.ListCommands(ctx, bot))(t)
	var foundHello bool
	for _, c := range cmds {
		tbIf(c.Name == "hello", func() { foundHello = true })
	}
	tbFailIf(t, !foundHello, "expected cached get_commands result, got %+v", cmds)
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
		tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
		h := &PiHarness{binary: script}
		models := tbVal(h.Models(context.Background()))(t)
		tbFailIf(t, len(models) != 2 || models[0] != "magpie/acer/auto/gemini-4-neon" || models[1] != "magpie/acer/auto/claude-opus-5-5", "unexpected models from stderr: %#v", models)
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
		tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
		h := &PiHarness{binary: script}
		models := tbVal(h.Models(context.Background()))(t)
		tbFailIf(t, len(models) != 1 || models[0] != "openai/gpt-5.4", "unexpected fallback models: %#v", models)
	})
}
func TestPiModelsFromRPCAvailableModels(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-pi-rpc-models.sh")
	sh := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_available_models"'*)
      printf '{"type":"response","id":"%s","command":"get_available_models","success":true,"data":{"models":[{"provider":"google-ai-ultra","id":"gemini-4-carbon","name":"Gemini 4 Carbon","reasoning":true,"thinkingLevelMap":{"off":null,"minimal":null,"low":"low","medium":"medium","high":"high","xhigh":null,"max":null}},{"provider":"magpie","id":"acer/auto/gemma-4-31b-it","name":"Gemma 4 31B IT","reasoning":true},{"provider":"magpie","id":"acer/auto/glm-5.3-flash","name":"GLM-5.3-Flash","reasoning":true,"thinkingLevelMap":{"off":null,"minimal":null,"low":"low","medium":null,"high":"high","xhigh":null,"max":"max"}},{"provider":"magpie","id":"acer/auto/hy4free","name":"Hy4","reasoning":false},{"provider":"custom","id":"single-level","name":"Single Level","reasoning":true,"thinkingLevelMap":{"off":null,"minimal":null,"low":null,"medium":null,"high":"high","xhigh":null,"max":null}}]}}\n' "$id"
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	h := &PiHarness{binary: script}
	models := tbVal(h.Models(context.Background()))(t)
	want := []string{
		"google-ai-ultra/gemini-4-carbon:low",
		"google-ai-ultra/gemini-4-carbon:medium",
		"google-ai-ultra/gemini-4-carbon:high",
		"magpie/acer/auto/gemma-4-31b-it:off",
		"magpie/acer/auto/gemma-4-31b-it:minimal",
		"magpie/acer/auto/gemma-4-31b-it:low",
		"magpie/acer/auto/gemma-4-31b-it:medium",
		"magpie/acer/auto/gemma-4-31b-it:high",
		"magpie/acer/auto/glm-5.3-flash:low",
		"magpie/acer/auto/glm-5.3-flash:high",
		"magpie/acer/auto/glm-5.3-flash:max",
		"magpie/acer/auto/hy4free",
		"custom/single-level",
	}
	tbFailIf(t, len(models) != len(want), "unexpected models (%d vs %d): %#v", len(models), len(want), models)
	for i := range want {
		tbFailIf(t, models[i] != want[i], "models[%d]=%q want %q (all=%#v)", i, models[i], want[i], models)
	}
	names := h.ModelDisplayNames(context.Background())
	tbFailIf(t, names["google-ai-ultra/gemini-4-carbon:high"] != "Gemini 4 Carbon" || names["magpie/acer/auto/gemma-4-31b-it:medium"] != "Gemma 4 31B IT" || names["magpie/acer/auto/hy4free"] != "Hy4", "unexpected display names: %#v", names)
}

func TestPiModelThinkingWiring(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	argsLog, stdinLog := filepath.Join(dir, "args.log"), filepath.Join(dir, "stdin.log")
	script := filepath.Join(dir, "fake-pi-thinking.sh")
	sh := fmt.Sprintf(
		`#!/bin/sh
printf '%%s\n' "$*" >> %q
while IFS= read -r line; do
  printf '%%s\n' "$line" >> %q
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%%s","command":"get_state","success":true,"data":{"model":{"contextWindow":200000}}}\n' "$id"
      ;;
    *'"type":"set_model"'*)
      printf '{"type":"response","id":"%%s","command":"set_model","success":true,"data":{"contextWindow":1000000}}\n' "$id"
      ;;
    *'"type":"set_thinking_level"'*)
      printf '{"type":"response","id":"%%s","command":"set_thinking_level","success":true}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","provider":"google-ai-ultra","model":"gemini-4-carbon","content":[{"type":"text","text":"ok"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`,
		argsLog, stdinLog,
	)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	stateDir := filepath.Join(dir, "pi-state")
	tbMust(t, os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700))
	tbMust(t, os.WriteFile(filepath.Join(stateDir, "sessions", "sess-think.jsonl"), []byte("{}\n"), 0o600))
	h := &PiHarness{binary: script, stateDir: stateDir, commands: make(map[string][]SlashCommand)}
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bot := config.BotConfig{ID: "pi-think", Workspace: dir, Model: "google-ai-ultra/gemini-4-carbon:high"}
	res1 := tbVal(h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: "sess-think", Prompt: "first"}))(t, "turn 1 failed: %v")
	tbFailIf(t, res1.Text != "ok", "unexpected turn 1 text: %q", res1.Text)
	bot.Model = "google-ai-ultra/gemini-4-carbon:low"
	res2 := tbVal(h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: "sess-think", Prompt: "second"}))(t, "turn 2 failed: %v")
	tbFailIf(t, res2.Text != "ok", "unexpected turn 2 result: %+v", res2)
	bot.Model = "google-ai-ultra/gemini-4-neon:xhigh"
	res3 := tbVal(h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: "sess-think", Prompt: "third"}))(t, "turn 3 failed: %v")
	tbFailIf(t, res3.Text != "ok" || res3.Usage.ContextWindowTokens != 1000000, "unexpected turn 3 result: %+v", res3)
	bot.Model = "google-ai-ultra/gemini-4-neon"
	res4 := tbVal(h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: "sess-think", Prompt: "fourth"}))(t, "turn 4 failed: %v")
	tbFailIf(t, res4.Text != "ok", "unexpected turn 4 text: %q", res4.Text)
	argsRaw := tbVal(os.ReadFile(argsLog))(t)
	argsLines := strings.Split(strings.TrimSpace(string(argsRaw)), "\n")
	tbFailIf(t, len(argsLines) != 1, "expected one spawned process, got %d:\n%s", len(argsLines), argsRaw)
	tbFailIf(t, !strings.Contains(argsLines[0], "--model google-ai-ultra/gemini-4-carbon --thinking high") || strings.Contains(argsLines[0], "gemini-4-carbon:high"), "expected base --model with --thinking high, got args: %s", argsLines[0])
	stdinRaw := tbVal(os.ReadFile(stdinLog))(t)
	log := string(stdinRaw)
	tbFailIf(t, strings.Count(log, `"type":"set_model"`) != 1, "expected exactly 1 set_model (only when base model changed), got:\n%s", log)
	tbFailIf(t, !strings.Contains(log, `"modelId":"gemini-4-neon"`) || strings.Contains(log, `"modelId":"gemini-4-neon:xhigh"`), "expected base modelId in set_model, got:\n%s", log)
	tbFailIf(t, !strings.Contains(log, `"level":"low"`) || !strings.Contains(log, `"level":"xhigh"`) || !strings.Contains(log, `"level":"medium"`), "expected set_thinking_level low, xhigh, and medium reset, got:\n%s", log)
}

func TestPiPermissionModesAndCapabilities(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	caps := NewPiHarness().PermissionCapabilities()
	tbFailIf(t, !caps.InteractiveApproval || !caps.SupportsAllowAlways || caps.SupportsNativeSandbox || len(caps.Modes) != 3, "unexpected PermissionCapabilities: %+v", caps)
	dir := t.TempDir()
	argsLog, stdinLog := filepath.Join(dir, "args.log"), filepath.Join(dir, "stdin.log")
	script := filepath.Join(dir, "fake-pi-perm.sh")
	sh := fmt.Sprintf(
		`#!/bin/sh
printf '%%s\n' "$*" >> %q
while IFS= read -r line; do
  printf '%%s\n' "$line" >> %q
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
      if printf '%%s' "$line" | grep -q "ask_flow"; then
        printf '%%s\n' '{"type":"extension_ui_request","id":"perm-read","method":"select","title":"__pebble_perm__:{\"toolName\":\"read\",\"toolCallId\":\"tc1\",\"input\":{\"path\":\"README.md\"}}","options":["allow_once","allow_always","reject"]}'
      elif printf '%%s' "$line" | grep -q "plan_flow"; then
        printf '%%s\n' '{"type":"extension_ui_request","id":"perm-plan-read","method":"select","title":"__pebble_perm__:{\"toolName\":\"read\",\"toolCallId\":\"tc1\",\"input\":{\"path\":\"README.md\"}}","options":["allow_once","allow_always","reject"]}'
      else
        printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"auto ok"}]}}\n'
        printf '{"type":"agent_settled"}\n'
      fi
      ;;
    *'"type":"extension_ui_response"'*)
      if printf '%%s' "$line" | grep -q '"id":"perm-read"'; then
        printf '%%s\n' '{"type":"extension_ui_request","id":"perm-bash-1","method":"select","title":"__pebble_perm__:{\"toolName\":\"bash\",\"toolCallId\":\"tc2\",\"input\":{\"command\":\"ls\"}}","options":["allow_once","allow_always","reject"]}'
      elif printf '%%s' "$line" | grep -q '"id":"perm-bash-1"'; then
        printf '%%s\n' '{"type":"extension_ui_request","id":"perm-bash-2","method":"select","title":"__pebble_perm__:{\"toolName\":\"bash\",\"toolCallId\":\"tc3\",\"input\":{\"command\":\"pwd\"}}","options":["allow_once","allow_always","reject"]}'
      elif printf '%%s' "$line" | grep -q '"id":"perm-bash-2"'; then
        printf '%%s\n' '{"type":"extension_ui_request","id":"perm-write","method":"select","title":"__pebble_perm__:{\"toolName\":\"write\",\"toolCallId\":\"tc4\",\"input\":{\"path\":\"a.txt\"}}","options":["allow_once","allow_always","reject"]}'
      elif printf '%%s' "$line" | grep -q '"id":"perm-write"'; then
        printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"ask ok"}]}}\n'
        printf '{"type":"agent_settled"}\n'
      elif printf '%%s' "$line" | grep -q '"id":"perm-plan-read"'; then
        printf '%%s\n' '{"type":"extension_ui_request","id":"perm-plan-bash","method":"select","title":"__pebble_perm__:{\"toolName\":\"bash\",\"toolCallId\":\"tc5\",\"input\":{\"command\":\"rm -rf /\"}}","options":["allow_once","allow_always","reject"]}'
      elif printf '%%s' "$line" | grep -q '"id":"perm-plan-bash"'; then
        printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"plan ok"}]}}\n'
        printf '{"type":"agent_settled"}\n'
      fi
      ;;
  esac
done
`,
		argsLog, stdinLog,
	)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	stateDir := filepath.Join(dir, "pi-state")
	tbMust(t, os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700))
	tbMust(t, os.WriteFile(filepath.Join(stateDir, "sessions", "sess-perm.jsonl"), []byte("{}\n"), 0o600))
	h := &PiHarness{binary: script, stateDir: stateDir, commands: make(map[string][]SlashCommand)}
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resAuto := tbVal(h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "pi-perm", Workspace: dir, PermissionMode: config.PermissionModeAuto}, SessionID: "sess-perm", Prompt: "auto_flow"}))(t)
	tbFailIf(t, resAuto.Text != "auto ok", "unexpected auto result: %+v", resAuto)

	var prompted []string
	resAsk := tbVal(h.RunTurn(ctx, RunOptions{
		Bot:            config.BotConfig{ID: "pi-perm", Workspace: dir, PermissionMode: config.PermissionModeAsk},
		SessionID:      "sess-perm",
		PermissionMode: config.PermissionModeAsk,
		Prompt:         "ask_flow",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			prompted = append(prompted, req.ToolName)
			if req.ToolName == "bash" {
				return PermissionResponse{Decision: "allow_always"}, nil
			}
			return PermissionResponse{Decision: "reject", Reason: "no writes"}, nil
		},
	}))(t)
	tbFailIf(t, resAsk.Text != "ask ok", "unexpected ask result: %+v", resAsk)
	tbFailIf(t, len(prompted) != 2 || prompted[0] != "bash" || prompted[1] != "write", "expected read auto-allowed and bash allow_always cached, prompted=%v", prompted)

	planPrompts := 0
	resPlan := tbVal(h.RunTurn(ctx, RunOptions{
		Bot:            config.BotConfig{ID: "pi-perm", Workspace: dir, PermissionMode: config.PermissionModePlan},
		SessionID:      "sess-perm",
		PermissionMode: config.PermissionModePlan,
		Prompt:         "plan_flow",
		OnPermission: func(_ context.Context, _ PermissionRequest) (PermissionResponse, error) {
			planPrompts++
			return PermissionResponse{Decision: "allow_once"}, nil
		},
	}))(t)
	tbFailIf(t, resPlan.Text != "plan ok" || planPrompts != 0, "expected plan mode to resolve without prompting, res=%+v prompts=%d", resPlan, planPrompts)

	argsLines := strings.Split(strings.TrimSpace(string(tbVal(os.ReadFile(argsLog))(t))), "\n")
	tbFailIf(t, len(argsLines) != 3, "expected 3 isolated procs across auto/ask/plan, got %d:\n%v", len(argsLines), argsLines)
	tbFailIf(t, strings.Contains(argsLines[0], "--extension"), "auto mode should not attach permission extension: %s", argsLines[0])
	tbFailIf(t, !strings.Contains(argsLines[1], "--extension") || !strings.Contains(argsLines[1], "pebble-permission-gate.js"), "ask mode should attach permission extension: %s", argsLines[1])
	tbFailIf(t, !strings.Contains(argsLines[2], "--extension") || !strings.Contains(argsLines[2], "pebble-permission-gate.js"), "plan mode should attach permission extension: %s", argsLines[2])

	stdinText := string(tbVal(os.ReadFile(stdinLog))(t))
	tbFailIf(t, !strings.Contains(stdinText, `"id":"perm-read"`) || !strings.Contains(stdinText, `"value":"allow_once"`), "expected read auto-allowed in ask mode:\n%s", stdinText)
	tbFailIf(t, !strings.Contains(stdinText, `"id":"perm-bash-1"`) || !strings.Contains(stdinText, `"value":"allow_always"`), "expected bash-1 allow_always:\n%s", stdinText)
	tbFailIf(t, !strings.Contains(stdinText, `"id":"perm-write"`) || !strings.Contains(stdinText, `"value":"reject:no writes"`), "expected write rejected:\n%s", stdinText)
	tbFailIf(t, !strings.Contains(stdinText, `"id":"perm-plan-bash"`) || !strings.Contains(stdinText, `Plan mode only allows read-only analysis`), "expected plan bash rejected:\n%s", stdinText)
}

func TestPiPreservesUpstreamErrorWhenInterruptedDuringRetry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	readyFile, script := filepath.Join(dir, "retry-started"), filepath.Join(dir, "fake-pi-retry.sh")
	sh := fmt.Sprintf(
		`#!/bin/sh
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
`,
		readyFile,
	)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(readyFile); err == nil {
				time.Sleep(50 * time.Millisecond)
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	_, err := h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "pi-retry", Workspace: dir}, Ephemeral: true, Prompt: "hi"})
	tbFailNowIf(t, err == nil, "expected error when interrupted during retry")
	var iae *InterruptedAfterError
	tbFailIf(t, !errors.As(err, &iae) || !strings.Contains(iae.Cause, "HTTP 429 rate limit"), "expected InterruptedAfterError preserving upstream cause, got %T: %v", err, err)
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
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "pi-empty-err", Workspace: dir}, Ephemeral: true, Prompt: "hi"})
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), "stopReason=error"), "expected fallback error when stopReason=error has empty errorMessage, got %v", err)
}

type nopWriteCloser struct {
	bytes.Buffer
}

func (n *nopWriteCloser) Close() error { return nil }
func TestPiCallSkipsWriteWhenCtxCancelledAndDropsProcOnCancelOrError(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	var buf nopWriteCloser
	p := &piProc{lineProc: &lineProc{stdin: &buf, lines: make(chan []byte, 1), done: make(chan struct{})}}
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	hUnit := &PiHarness{}
	if _, err := hUnit.call(cancelledCtx, p, map[string]any{"type": "prompt", "message": "should not send"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from call(), got %v", err)
	}
	tbLazyF(t, buf.Len() != 0, "call() wrote to stdin despite cancelled ctx: %q", func() []any { return []any{buf.String()} })
	dir := t.TempDir()
	pidLog, hangStarted, script := filepath.Join(dir, "pids.log"), filepath.Join(dir, "hang-started"), filepath.Join(dir, "fake-pi-drop.sh")
	sh := fmt.Sprintf(
		`#!/bin/sh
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
`,
		pidLog, hangStarted,
	)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()
	bot := config.BotConfig{ID: "pi-drop", Workspace: dir}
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
	stateDir := filepath.Join(dir, "pi-state")
	tbMust(t, os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700))
	tbMust(t, os.WriteFile(filepath.Join(stateDir, "sessions", "s-pi-1.jsonl"), []byte("{}\n"), 0o600))
	h.stateDir = stateDir
	tbFailNowIf(t, tbDrop1(h.RunTurn(ctx1, RunOptions{Bot: bot, SessionID: "s-pi-1", Prompt: "hang_prompt"})) == nil, "expected cancelled prompt to fail")
	res2, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "s-pi-1", Prompt: "ok"})
	tbFailIf(t, err != nil || res2.Text != "fresh ok", "Turn 2 after dropped proc failed: res=%+v err=%v", res2, err)
	tbFailNowIf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "s-pi-1", Prompt: "/compact"})) == nil, "expected compact error")
	res4, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "s-pi-1", Prompt: "after-compact-err"})
	tbFailIf(t, err != nil || res4.Text != "fresh ok", "Turn 4 after compact error failed: res=%+v err=%v", res4, err)
	raw := tbVal(os.ReadFile(pidLog))(t)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	tbFailIf(t, len(lines) != 3, "expected 3 distinct pi processes (dropped after prompt cancel and compact error), got %d:\n%s", len(lines), raw)
}
func TestPiEphemeralAndNoPoolDoNotOverwriteSharedMCPConfig(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	envLog, script := filepath.Join(dir, "env.log"), filepath.Join(dir, "fake-pi-mcp.sh")
	sh := fmt.Sprintf(
		`#!/bin/sh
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
`,
		envLog,
	)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()
	bot := config.BotConfig{ID: "pi-r4", Workspace: dir}
	tbMust(t, h.writePiMCPConfig(dir, RunOptions{Bot: bot, MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "pi-r4"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "main-bot-token"}}))
	mcpPath := filepath.Join(dir, ".pi", "mcp.json")
	beforeBytes, err := os.ReadFile(mcpPath)
	tbMust(t, err)
	for _, tc := range []struct {
		name              string
		ephemeral, noPool bool
		tok               string
	}{{name: "ephemeral", ephemeral: true, tok: "pbl_s_ephemeral_cu"}, {name: "nopool", noPool: true, tok: "pbl_s_worker_tok"}} {
		if _, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: tc.name, Ephemeral: tc.ephemeral, NoPool: tc.noPool, MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "pi-r4"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": tc.tok, "PEBBLE_MCP_ROLE": "computer_use"}}); err != nil {
			t.Fatalf("%s RunTurn failed: %v", tc.name, err)
		}
	}
	afterBytes := tbVal(os.ReadFile(mcpPath))(t)
	tbFailIf(t, !bytes.Equal(beforeBytes, afterBytes), "Ephemeral/NoPool clobbered shared .pi/mcp.json:\nbefore:\n%s\nafter:\n%s", beforeBytes, afterBytes)
	envRaw := tbVal(os.ReadFile(envLog))(t)
	envStr := string(envRaw)
	tbFailIf(t, !strings.Contains(envStr, "TOK=pbl_s_ephemeral_cu ROLE=computer_use") || !strings.Contains(envStr, "TOK=pbl_s_worker_tok ROLE=computer_use"), "expected isolated MCPEnv passed to child process env, got:\n%s", envStr)
}
func TestPiWorkspacePoolKeyAndStaleUIReplySuppressed(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	ws1, ws2 := filepath.Join(dir, "ws1"), filepath.Join(dir, "ws2")
	for _, d := range []string{ws1, ws2} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	rxLog, script := filepath.Join(dir, "rx.log"), filepath.Join(dir, "fake-pi-p2.sh")
	sh := fmt.Sprintf(
		`#!/bin/sh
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
`,
		rxLog, rxLog,
	)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	stateDir := filepath.Join(dir, "pi-state")
	tbMust(t, os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700))
	tbMust(t, os.WriteFile(filepath.Join(stateDir, "sessions", "sess-p2.jsonl"), []byte("{}\n"), 0o600))
	h := &PiHarness{binary: script, stateDir: stateDir, commands: make(map[string][]SlashCommand)}
	defer h.Close()
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "pi-p2", Workspace: ws1}, SessionID: "sess-p2", Prompt: "hi",
		OnQuestion: func(qctx context.Context, req QuestionRequest) (QuestionResponse, error) {
			<-qctx.Done()
			return QuestionResponse{Cancelled: true}, nil
		},
	})
	tbFailIf(t, err != nil || res.Text != "settled", "RunTurn ws1 failed: res=%+v err=%v", res, err)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "pi-p2", Workspace: ws2}, SessionID: "sess-p2", Prompt: "hi2"})), "RunTurn ws2 failed: %v")
	raw := tbVal(os.ReadFile(rxLog))(t)
	s := string(raw)
	tbFailIf(t, strings.Contains(s, `"extension_ui_response"`), "stale extension_ui_response should have been suppressed after agent_settled, got:\n%s", s)
	tbFailIf(t, !strings.Contains(s, "SPAWN PWD="+ws1) || !strings.Contains(s, "SPAWN PWD="+ws2), "expected separate pi spawns for ws1 and ws2, got:\n%s", s)
}
func TestPiIsolatedExternalWorktreeZeroPollutionAndMCP(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	baseAgentDir := filepath.Join(tmp, "pi-agent")
	tbMust(t, os.MkdirAll(filepath.Join(baseAgentDir, "sessions"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(baseAgentDir, "auth.json"), []byte(`{"ok":true}`), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(baseAgentDir, "models.json"), []byte(`{"models":[]}`), 0o644))
	globalMCP := `{"autoEnableCodemode":true,"mcpServers":{"global-srv":{"command":"echo","args":["global"]},"pebble":{"command":"old","env":{"PEBBLE_API_TOKEN":"old-global"}}}}`
	tbMust(t, os.WriteFile(filepath.Join(baseAgentDir, "mcp.json"), []byte(globalMCP), 0o600))
	cfgWS := filepath.Join(tmp, "bot-home")
	tbMust(t, os.MkdirAll(filepath.Join(cfgWS, ".pi"), 0o755))
	cfgMCP := `{"mcpServers":{"bot-home-srv":{"command":"echo","args":["home"]},"pebble":{"command":"pebble","args":["mcp"],"env":{"PEBBLE_API_TOKEN":"main-bot-token"}}}}`
	tbMust(t, os.WriteFile(filepath.Join(cfgWS, ".pi", "mcp.json"), []byte(cfgMCP), 0o600))
	instPath := filepath.Join(tmp, "PEBBLE.md")
	tbMust(t, os.WriteFile(instPath, []byte("# Pebble Guide\n"), 0o644))
	extWS := filepath.Join(tmp, "ext-repo")
	tbMust(t, os.MkdirAll(extWS, 0o755))
	captureFile, mcpDumpFile, script := filepath.Join(tmp, "capture.txt"), filepath.Join(tmp, "iso-mcp.json"), filepath.Join(tmp, "fake-pi-iso.sh")
	sh := fmt.Sprintf(
		`#!/bin/sh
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
`,
		captureFile, mcpDumpFile,
	)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()
	res, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "pi-ext", Workspace: extWS, Env: map[string]string{"PI_CODING_AGENT_DIR": baseAgentDir}}, ConfigWorkspace: cfgWS, NoPool: true, Prompt: "work on external repo", PlatformInstructionsPath: instPath, MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "pi-ext"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_pi_worker", "PEBBLE_RIPPLE_ID": "rip-pi"}})
	tbFailIf(t, err != nil || res.Text != "ext pi ok", "external Pi RunTurn failed: res=%+v err=%v", res, err)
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
	tbMust(t, err)
	capStr := string(capRaw)
	tbFailIf(t, !strings.Contains(capStr, "--approve") || !strings.Contains(capStr, "--append-system-prompt # Pebble Guide") || strings.Contains(capStr, instPath), "unexpected CLI args for external worktree:\n%s", capStr)
	tbFailIf(t, !strings.Contains(capStr, "HAS_AUTH=yes") || !strings.Contains(capStr, "HAS_SESSIONS=no"), "isolated PI_CODING_AGENT_DIR must link auth only and not symlink host sessions:\n%s", capStr)
	var isoDir string
	for _, line := range strings.Split(capStr, "\n") {
		tbIf(strings.HasPrefix(line, "AGENT_DIR="), func() { isoDir = strings.TrimPrefix(line, "AGENT_DIR=") })
	}
	tbFailIf(t, isoDir == "" || isoDir == baseAgentDir, "expected isolated temp PI_CODING_AGENT_DIR != %q, got %q", baseAgentDir, isoDir)
	if _, err := os.Stat(isoDir); !os.IsNotExist(err) {
		t.Fatalf("expected isolated PI_CODING_AGENT_DIR %q cleaned up after RunTurn, err=%v", isoDir, err)
	}
	mcpDump, err := os.ReadFile(mcpDumpFile)
	tbMust(t, err)
	var parsed struct {
		AutoEnableCodemode bool                      `json:"autoEnableCodemode"`
		MCPServers         map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(mcpDump, &parsed); err != nil {
		t.Fatalf("parse isolated mcp.json: %v\n%s", err, mcpDump)
	}
	tbFailIf(t, parsed.AutoEnableCodemode, "expected host global mcp.json settings excluded under strict default isolation: %s", mcpDump)
	tbFailIf(t, parsed.MCPServers["global-srv"] != nil || parsed.MCPServers["bot-home-srv"] == nil || parsed.MCPServers["pebble"] == nil, "expected bot-home-srv and pebble (and no host global-srv) in isolated mcp.json:\n%s", mcpDump)
	tbFailIf(t, strings.Contains(string(mcpDump), "main-bot-token") || strings.Contains(string(mcpDump), "old-global"), "isolated mcp.json leaked old/main token:\n%s", mcpDump)
	tbFailIf(t, !strings.Contains(string(mcpDump), "pbl_s_pi_worker") || !strings.Contains(string(mcpDump), "rip-pi"), "isolated mcp.json missing scoped MCPEnv:\n%s", mcpDump)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "pi-same", Workspace: cfgWS, Env: map[string]string{"PI_CODING_AGENT_DIR": baseAgentDir}}, NoPool: true, Prompt: "worker in main ws", MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "pi-same"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_scoped_override"}})), "main-ws NoPool RunTurn failed: %v")
	capRaw2 := tbVal(os.ReadFile(captureFile))(t)
	tbFailIf(t, !strings.Contains(string(capRaw2), "--no-approve"), "expected --no-approve when workspace .pi/mcp.json defines pebble, got:\n%s", capRaw2)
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
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	stateDir := filepath.Join(dir, "pi-state")
	tbMust(t, os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700))
	tbMust(t, os.WriteFile(filepath.Join(stateDir, "sessions", "sess-win.jsonl"), []byte("{}\n"), 0o600))
	h := &PiHarness{binary: script, stateDir: stateDir, commands: make(map[string][]SlashCommand)}
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res1 := tbVal(h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "pi-win", Workspace: dir}, SessionID: "sess-win", Prompt: "hello"}))(t, "Turn 1 failed: %v")
	tbFailIf(t, res1.Usage.ContextWindowTokens != 200000, "expected Turn 1 ContextWindowTokens=200000 from get_state, got %d", res1.Usage.ContextWindowTokens)
	res2 := tbVal(h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "pi-win", Workspace: dir, Model: "google/gemini-3-pro"}, SessionID: "sess-win", Prompt: "second turn"}))(t, "Turn 2 failed: %v")
	tbFailIf(t, res2.Usage.ContextWindowTokens != 1000000, "expected Turn 2 ContextWindowTokens=1000000 from set_model, got %d", res2.Usage.ContextWindowTokens)
}
func TestPiPoolEnvDigestAndOnQuestionTurnTimeout(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog, script := filepath.Join(dir, "pi-env-pids.log"), filepath.Join(dir, "fake-pi-env.sh")
	sh := fmt.Sprintf(
		`#!/bin/sh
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
`,
		pidLog,
	)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	stateDir := filepath.Join(dir, "pi-state")
	tbMust(t, os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700))
	tbMust(t, os.WriteFile(filepath.Join(stateDir, "sessions", "pi-s1.jsonl"), []byte("{}\n"), 0o600))
	h := &PiHarness{binary: script, stateDir: stateDir, commands: make(map[string][]SlashCommand)}
	defer h.Close()
	var remaining time.Duration
	resQ, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "pi-env", Workspace: dir, TimeoutSec: 30, Env: map[string]string{"FOO": "1"}}, SessionID: "pi-s1", Prompt: "ask_q", ExtraEnv: map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1"},
		OnQuestion: func(qCtx context.Context, _ QuestionRequest) (QuestionResponse, error) {
			if dl, ok := qCtx.Deadline(); ok {
				remaining = time.Until(dl)
			}
			return QuestionResponse{Answers: map[string]any{"value": true}}, nil
		},
	})
	tbFailIf(t, err != nil || resQ.Text != "answered", "question turn failed: res=%+v err=%v", resQ, err)
	tbFailIf(t, remaining < 890*time.Second, "expected PiHarness OnQuestion turn timeout extended to >= 900s, got remaining=%v", remaining)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "pi-env", Workspace: dir, Env: map[string]string{"FOO": "1"}}, SessionID: "pi-s1", Prompt: "t2", ExtraEnv: map[string]string{"PEBBLE_HOP": "2", "PEBBLE_API_TOKEN": "tok-1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1"}})), "t2 failed: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "pi-env", Workspace: dir, Env: map[string]string{"FOO": "1"}}, SessionID: "pi-s1", Prompt: "t3", ExtraEnv: map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-2"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2"}})), "t3 failed: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "pi-env", Workspace: dir, Env: map[string]string{"FOO": "2"}}, SessionID: "pi-s1", Prompt: "t4", ExtraEnv: map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-2"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2"}})), "t4 failed: %v")
	raw, _ := os.ReadFile(pidLog)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	tbFailIf(t, len(lines) != 3, "expected 3 pi spawns (reuse on PEBBLE_HOP, restart on token + Bot.Env), got %d:\n%s", len(lines), raw)
}

func TestResolveLocalModelIDAndPiCrossNodeAlias(t *testing.T) {
	t.Parallel()
	localCatalog := []string{
		"magpie/auto/deepseek-v4.1-flash",
		"magpie/auto/glm-5.3-flash",
		"google-ai-ultra/gemini-4-carbon",
	}
	proxyCatalog := []string{
		"magpie/acer/auto/deepseek-v4.1-flash",
		"magpie/acer/auto/glm-5.3-flash",
	}
	ambiguousCatalog := []string{
		"magpie/acer/auto/deepseek-v4.1-flash",
		"magpie/mini/auto/deepseek-v4.1-flash",
	}
	cases := []struct {
		name  string
		req   string
		avail []string
		want  string
	}{
		{name: "exact match", req: "magpie/auto/deepseek-v4.1-flash", avail: localCatalog, want: "magpie/auto/deepseek-v4.1-flash"},
		{name: "strip remote host prefix", req: "magpie/acer/auto/deepseek-v4.1-flash", avail: localCatalog, want: "magpie/auto/deepseek-v4.1-flash"},
		{name: "insert unique host prefix", req: "magpie/auto/deepseek-v4.1-flash", avail: proxyCatalog, want: "magpie/acer/auto/deepseek-v4.1-flash"},
		{name: "do not guess ambiguous host prefix", req: "magpie/auto/deepseek-v4.1-flash", avail: ambiguousCatalog, want: "magpie/auto/deepseek-v4.1-flash"},
		{name: "never cross providers", req: "other/acer/auto/deepseek-v4.1-flash", avail: localCatalog, want: "other/acer/auto/deepseek-v4.1-flash"},
	}
	for _, tc := range cases {
		if got := resolveLocalModelID(tc.req, tc.avail); got != tc.want {
			t.Errorf("%s: resolveLocalModelID(%q) = %q, want %q", tc.name, tc.req, got, tc.want)
		}
	}

	dir := t.TempDir()
	agentDir := filepath.Join(dir, "pi-agent")
	tbMust(t, os.MkdirAll(agentDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(agentDir, "models.json"), []byte(`{"providers":{"magpie":{"models":[{"id":"auto/deepseek-v4.1-flash"}]}}}`), 0o644))
	h := &PiHarness{}
	opts := RunOptions{Bot: config.BotConfig{Env: map[string]string{"PI_CODING_AGENT_DIR": agentDir}}}
	if got := h.resolveLocalModel(opts, "magpie/acer/auto/deepseek-v4.1-flash"); got != "magpie/auto/deepseek-v4.1-flash" {
		t.Fatalf("resolveLocalModel without thinking = %q, want magpie/auto/deepseek-v4.1-flash", got)
	}
	if got := h.resolveLocalModel(opts, "magpie/acer/auto/deepseek-v4.1-flash:high"); got != "magpie/auto/deepseek-v4.1-flash:high" {
		t.Fatalf("resolveLocalModel with thinking = %q, want magpie/auto/deepseek-v4.1-flash:high", got)
	}
}
func TestPiCancelledPermissionSendsCancelledTrue(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	inLog, fakePi := filepath.Join(dir, "pi-cancel.log"), filepath.Join(dir, "fake-pi-cancel")
	script := `#!/bin/sh
while IFS= read -r line; do
  printf '%s\n' "$line" >> "` + inLog + `"
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{"sessionId":"pi-cancel-1"}}\n' "$id"
      ;;
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '%s\n' '{"type":"extension_ui_request","id":"perm-c1","method":"select","title":"__pebble_perm__:{\"toolName\":\"bash\",\"toolCallId\":\"tc1\",\"input\":{\"command\":\"ls\"}}","options":["allow_once","allow_always","reject"]}'
      ;;
    *'"type":"extension_ui_response"'*)
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"done-after-cancel"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakePi, []byte(script), 0o755))
	h := &PiHarness{binary: fakePi}
	defer h.Close()
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "pi-cancel", Workspace: dir, PermissionMode: config.PermissionModeAsk},
		Prompt: "run",
		OnPermission: func(_ context.Context, _ PermissionRequest) (PermissionResponse, error) {
			return PermissionResponse{Decision: "cancelled", Reason: "card interrupted"}, nil
		},
	})
	tbFailIf(t, err != nil || res.Text != "done-after-cancel", "RunTurn failed: res=%+v err=%v", res, err)
	raw, _ := os.ReadFile(inLog)
	tbFailIf(t, !strings.Contains(string(raw), `"cancelled":true`), "expected cancelled:true extension_ui_response, got:\n%s", raw)
	tbFailIf(t, strings.Contains(string(raw), `"reject:`), "cancelled permission must not send reject: response, got:\n%s", raw)
}

func TestPiAgentPromptInjectionNoAgentFlagAndMaxThinkingDescriptor(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)

	// 1. Verify "max" thinking level is advertised in ModelOptionDescriptors.
	descs := NewPiHarness().ModelOptionDescriptors()
	var foundMax bool
	for _, d := range descs {
		if d.ID != ModelOptionIDEffort {
			continue
		}
		for _, opt := range d.Options {
			if opt.Value == "max" && opt.Label == "Max" {
				foundMax = true
			}
		}
	}
	tbFailIf(t, !foundMax, "expected {Value: max, Label: Max} in PiHarness.ModelOptionDescriptors(), got: %+v", descs)

	// 2. Verify bot.Agent never passes --agent and injects .pi/agents/<name>.md body via --append-system-prompt.
	dir := t.TempDir()
	agentsDir := filepath.Join(dir, ".pi", "agents")
	tbMust(t, os.MkdirAll(agentsDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(agentsDir, "reviewer.md"), []byte("---\nname: reviewer\ndescription: Security reviewer\n---\nAlways review security boundaries first.\n"), 0o644))
	platPath := filepath.Join(dir, "PEBBLE.md")
	tbMust(t, os.WriteFile(platPath, []byte("# Platform Guide\nUse ripple_post."), 0o644))

	argsLog := filepath.Join(dir, "args.log")
	fakePi := filepath.Join(dir, "fake-pi-agent.sh")
	script := `#!/bin/sh
{
  printf 'RUN:'
  for a in "$@"; do
    printf '[%s] ' "$a"
  done
  printf '\n'
} >> "` + argsLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{"sessionId":"pi-agent-1"}}\n' "$id"
      ;;
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"agent-ok"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakePi, []byte(script), 0o755))
	h := &PiHarness{binary: fakePi}
	defer h.Close()

	// Run 1: Agent file exists, no platform instructions.
	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "pi-ag-1", Workspace: dir, Agent: "reviewer"},
		Prompt:    "check",
		Ephemeral: true,
	})
	tbFailIf(t, err != nil || res1.Text != "agent-ok", "run 1 failed: res=%+v err=%v", res1, err)

	// Run 2: Agent file + PlatformInstructionsPath combined into --append-system-prompt.
	res2, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                      config.BotConfig{ID: "pi-ag-2", Workspace: dir, Agent: "reviewer"},
		Prompt:                   "check 2",
		Ephemeral:                true,
		PlatformInstructionsPath: platPath,
	})
	tbFailIf(t, err != nil || res2.Text != "agent-ok", "run 2 failed: res=%+v err=%v", res2, err)

	// Run 3: Missing agent file -> still succeeds without passing --agent.
	res3, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "pi-ag-3", Workspace: dir, Agent: "nonexistent-agent"},
		Prompt:    "check 3",
		Ephemeral: true,
	})
	tbFailIf(t, err != nil || res3.Text != "agent-ok", "run 3 failed: res=%+v err=%v", res3, err)

	rawArgs := string(tbVal(os.ReadFile(argsLog))(t))
	tbFailIf(t, strings.Contains(rawArgs, "[--agent]"), "pi must never receive --agent CLI flag, got:\n%s", rawArgs)
	parts := strings.Split(rawArgs, "RUN:")
	var runs []string
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			runs = append(runs, s)
		}
	}
	tbFailIf(t, len(runs) != 3, "expected 3 runs, got %d:\n%s", len(runs), rawArgs)
	tbFailIf(t, !strings.Contains(runs[0], "[--append-system-prompt] [Always review security boundaries first.]"), "run 1 missing agent prompt body:\n%s", runs[0])
	tbFailIf(t, strings.Contains(runs[0], "description: Security reviewer"), "run 1 should strip frontmatter:\n%s", runs[0])
	tbFailIf(t, !strings.Contains(runs[1], "[--append-system-prompt]") || !strings.Contains(runs[1], "Use ripple_post.") || !strings.Contains(runs[1], "Always review security boundaries first."), "run 2 missing combined platform + agent prompt:\n%s", runs[1])
	tbFailIf(t, strings.Contains(runs[2], "[--append-system-prompt]"), "run 3 with missing agent should omit --append-system-prompt:\n%s", runs[2])
}



func TestPiFirstResponseTimeoutAndBypass(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()

	// 1. Subprocess acknowledges prompt, then hangs silently (0 tokens, 0 tool calls).
	hangAfterAck := filepath.Join(dir, "fake-pi-hang-after-ack.sh")
	tbMust(t, os.WriteFile(hangAfterAck, []byte(`#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{"sessionId":"pi-hang-1"}}\n' "$id"
      ;;
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      sleep 10
      ;;
  esac
done
`), 0o755))

	h1 := &PiHarness{binary: hangAfterAck, firstResponseTimeout: 150 * time.Millisecond}
	defer h1.Close()
	start := time.Now()
	_, err := h1.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "pi-hang-ack", Workspace: dir, TimeoutSec: 10},
		Prompt:    "ping",
		Ephemeral: true,
	})
	elapsed := time.Since(start)
	tbFailIf(t, err == nil, "expected first-response timeout error after prompt ack, got nil")
	tbFailIf(t, !strings.Contains(err.Error(), "first-response timed out"), "unexpected error: %v", err)
	tbFailIf(t, elapsed > 3*time.Second, "expected fast timeout, took %s", elapsed)

	// 2. Subprocess hangs before responding to prompt RPC.
	hangBeforeAck := filepath.Join(dir, "fake-pi-hang-before-ack.sh")
	tbMust(t, os.WriteFile(hangBeforeAck, []byte(`#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{"sessionId":"pi-hang-2"}}\n' "$id"
      ;;
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      sleep 10
      ;;
  esac
done
`), 0o755))

	h2 := &PiHarness{binary: hangBeforeAck, firstResponseTimeout: 150 * time.Millisecond}
	defer h2.Close()
	start = time.Now()
	_, err = h2.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "pi-hang-rpc", Workspace: dir, TimeoutSec: 10},
		Prompt:    "ping",
		Ephemeral: true,
	})
	elapsed = time.Since(start)
	tbFailIf(t, err == nil, "expected first-response timeout error on prompt RPC, got nil")
	tbFailIf(t, !strings.Contains(err.Error(), "first-response timed out"), "unexpected error: %v", err)
	tbFailIf(t, elapsed > 3*time.Second, "expected fast timeout, took %s", elapsed)

	// 3. Healthy run emits a tool/token event before the timeout, then completes after it.
	healthySlow := filepath.Join(dir, "fake-pi-healthy-slow.sh")
	tbMust(t, os.WriteFile(healthySlow, []byte(`#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{"sessionId":"pi-ok-1"}}\n' "$id"
      ;;
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"tool_execution_start","toolCallId":"tc-1","toolName":"bash"}\n'
      sleep 0.55
      printf '{"type":"tool_execution_end","toolCallId":"tc-1"}\n'
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"healthy-done"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`), 0o755))

	h3 := &PiHarness{binary: healthySlow, firstResponseTimeout: 300 * time.Millisecond}
	defer h3.Close()
	res, err := h3.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "pi-healthy", Workspace: dir, TimeoutSec: 10},
		Prompt:    "ping",
		Ephemeral: true,
	})
	tbFailIf(t, err != nil, "expected healthy run to bypass first-response timeout, got: %v", err)
	tbFailIf(t, res.Text != "healthy-done", "unexpected text: %q", res.Text)
}

func TestPiAppendSystemPromptTextOnly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	instPath := filepath.Join(dir, "PEBBLE.md")
	tbMust(t, os.WriteFile(instPath, []byte("# Guide v1\nFollow rules.\n"), 0o644))

	opts := RunOptions{PlatformInstructionsPath: instPath}
	got1 := effectivePiAppendSystemPrompt(opts)
	tbFailIf(t, got1 == instPath || strings.Contains(got1, instPath), "expected pure text, never filesystem path, got %q", got1)
	tbFailIf(t, !strings.Contains(got1, "Guide v1"), "expected file text content in prompt, got %q", got1)
	d1 := stringDigest(got1)

	tbMust(t, os.WriteFile(instPath, []byte("# Guide v2\nUpdated rules.\n"), 0o644))
	got2 := effectivePiAppendSystemPrompt(opts)
	d2 := stringDigest(got2)
	tbFailIf(t, d1 == d2, "expected content edit to change digest (%q)", d1)
	tbFailIf(t, !strings.Contains(got2, "Guide v2"), "expected updated file text content in prompt, got %q", got2)
}

func TestPiFirstResponseTimeoutDiagnosticContextAndRedaction(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script test")
	}
	t.Parallel()
	dir := t.TempDir()

	// Emit diagnostic stderr + secret value, then hang after prompt ack.
	hangWithDiag := filepath.Join(dir, "fake-pi-hang-diag.sh")
	tbMust(t, os.WriteFile(hangWithDiag, []byte(`#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{"sessionId":"pi-diag-1"}}\n' "$id"
      ;;
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"set_model"'*)
      printf '{"type":"response","id":"%s","command":"set_model","success":true}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf 'upstream dial tcp 100.119.227.117:3425: i/o timeout token=sk-supersecret-999999999999\n' >&2
      sleep 10
      ;;
  esac
done
`), 0o755))

	h := &PiHarness{binary: hangWithDiag, firstResponseTimeout: 150 * time.Millisecond}
	defer h.Close()
	_, err := h.RunTurn(context.Background(), RunOptions{
		Bot:           config.BotConfig{ID: "amber", Workspace: dir, Model: "openai/deepseek-v4.1-flash", TimeoutSec: 10},
		Prompt:        "check",
		Ephemeral:     true,
		RedactSecrets: []string{"sk-supersecret-999999999999"},
	})
	tbFailIf(t, err == nil, "expected timeout error")
	msg := err.Error()
	tbFailIf(t, !strings.Contains(msg, "pi first-response timed out"), "missing base timeout message: %q", msg)
	tbFailIf(t, !strings.Contains(msg, "phase=first_event"), "expected phase=first_event in %q", msg)
	tbFailIf(t, !strings.Contains(msg, "model=openai/deepseek-v4.1-flash"), "expected model context in %q", msg)
	tbFailIf(t, !strings.Contains(msg, "i/o timeout"), "expected stderr diagnostic clue in %q", msg)
	tbFailIf(t, strings.Contains(msg, "sk-supersecret-999999999999"), "secret leaked into timeout error: %q", msg)

	// Unit check for piFirstResponseTimeoutErr with lastErr + Bearer secret redaction.
	err2 := piFirstResponseTimeoutErr("amber", 90*time.Second, "prompt_ack", "deepseek-v4.1-flash", "Authorization: Bearer secret-jwt-token-abcdef123456 upstream 504", "stderr dial failed", []string{"secret-jwt-token-abcdef123456"})
	msg2 := err2.Error()
	tbFailIf(t, !strings.Contains(msg2, "phase=prompt_ack") || !strings.Contains(msg2, "lastErr=") || !strings.Contains(msg2, "stderr=stderr dial failed"), "unexpected formatted error: %q", msg2)
	tbFailIf(t, strings.Contains(msg2, "secret-jwt-token-abcdef123456"), "bearer secret leaked into error: %q", msg2)
}

package harness

import (
	"bot-hub/internal/config"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSupportsSteerCapabilities(t *testing.T) {
	t.Parallel()
	tbFailNowIf(t, !SupportsSteer(NewPiHarness()), "pi should support mid-turn steering")
	tbFailNowIf(t, !SupportsSteer(NewCodexHarness()), "codex should support mid-turn steering")
	tbFailNowIf(t, !SupportsSteer(NewClaudeHarness()), "claude should support mid-turn steering")
	tbFailNowIf(t, !SupportsSteer(NewDshHarness()), "dsh should support mid-turn steering")
	tbFailNowIf(t, !SupportsSteer(NewCodeBuddyHarness()), "generic ACP harness should support mid-turn steering")
	tbFailNowIf(t, !SupportsSteer(NewAgyHarness()), "agy should support mid-turn steering")

	dir := t.TempDir()
	fakeLegacy := filepath.Join(dir, "legacy-agy")
	fakeACP := filepath.Join(dir, "acp-agy")
	tbMust(t, os.WriteFile(fakeLegacy, []byte("#!/bin/sh\nexit 0\n"), 0o755))
	tbMust(t, os.WriteFile(fakeACP, []byte("#!/bin/sh\nexit 0\n"), 0o755))
	agyLegacy := &AgyHarness{binary: fakeLegacy, acpSupported: map[string]bool{fakeLegacy: false}}
	tbFailNowIf(t, SupportsSteer(agyLegacy), "agy in legacy stream-json fallback must report SupportsSteer=false")
	agyACP := &AgyHarness{binary: fakeACP, acpSupported: map[string]bool{fakeACP: true}}
	tbFailNowIf(t, !SupportsSteer(agyACP), "agy with ACP supported must report SupportsSteer=true")
}
func TestPiHarnessMidTurnSteer(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	stdinLog, bin := filepath.Join(dir, "pi-stdin.log"), filepath.Join(dir, "fake-pi")
	script := `#!/bin/sh
if [ "$1" = "--list-models" ]; then exit 0; fi
while IFS= read -r line; do
  printf '%s\n' "$line" >> "` + stdinLog + `"
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  if printf '%s' "$line" | grep -q '"type":"get_commands"'; then
    printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
  elif printf '%s' "$line" | grep -q '"type":"get_state"'; then
    printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{}}\n' "$id"
  elif printf '%s' "$line" | grep -q '"type":"prompt"'; then
    printf '{"type":"response","id":"%s","command":"prompt","success":true,"data":{"disposition":"started"}}\n' "$id"
    printf '{"type":"tool_execution_start","toolName":"bash"}\n'
  elif printf '%s' "$line" | grep -q '"type":"steer"'; then
    printf '{"type":"response","id":"%s","command":"steer","success":true,"data":{"disposition":"queued"}}\n' "$id"
    printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"steered ok"}],"stopReason":"stop"}}\n'
    printf '{"type":"agent_settled"}\n'
  fi
done
`
	tbMust(t, os.WriteFile(bin, []byte(script), 0o755))
	h := NewPiHarnessWithStateDir(filepath.Join(dir, "state"))
	h.binary = bin
	defer h.Close()
	toolStarted, steerCh, doneCh := make(chan struct{}, 1), make(chan SteerRequest, 1), make(chan struct{})
	var (
		res *TurnResult
		err error
	)
	go func() {
		defer close(doneCh)
		res, err = h.RunTurn(context.Background(), RunOptions{
			Bot: config.BotConfig{ID: "pi-steer", Workspace: dir, Harness: "pi"}, Prompt: "start work", SteerCh: steerCh,
			OnToolUse: func(string) {
				select {
				case toolStarted <- struct{}{}:
				default:
				}
			},
		})
	}()
	select {
	case <-toolStarted:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for pi tool start")
	}
	resCh := make(chan error, 1)
	steerCh <- SteerRequest{Prompt: "pivot to blue", ResultCh: resCh}
	select {
	case sErr := <-resCh:
		tbFailIf(t, sErr != nil, "expected steer accepted, got %v", sErr)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for pi steer response")
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for pi turn completion")
	}
	tbFailIf(t, err != nil, "RunTurn failed: %v", err)
	tbFailIf(t, res == nil || res.Text != "steered ok", "unexpected result: %+v", res)
	raw, _ := os.ReadFile(stdinLog)
	tbFailIf(t, !strings.Contains(string(raw), `"type":"steer"`) || !strings.Contains(string(raw), `"pivot to blue"`), "expected steer command in stdin log, got:\n%s", string(raw))
}
func TestCodexHarnessMidTurnSteer(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	stdinLog, bin := filepath.Join(dir, "codex-stdin.log"), filepath.Join(dir, "fake-codex")
	script := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
while IFS= read -r line; do
  printf '%s\n' "$line" >> "` + stdinLog + `"
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
  if printf '%s' "$line" | grep -q '"method":"initialize"'; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
  elif printf '%s' "$line" | grep -q '"method":"thread/start"'; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{"thread":{"id":"th-steer-1","model":"gpt-5"}}}\n' "$id"
  elif printf '%s' "$line" | grep -q '"method":"turn/start"'; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{"turn":{"id":"turn-1"}}}\n' "$id"
    printf '{"jsonrpc":"2.0","method":"turn/started","params":{"threadId":"th-steer-1","turn":{"id":"turn-1"}}}\n'
    printf '{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"th-steer-1","item":{"id":"i1","type":"commandExecution","command":"sleep 1"}}}\n'
  elif printf '%s' "$line" | grep -q '"method":"turn/steer"'; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{"turnId":"turn-1"}}\n' "$id"
    printf '{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"th-steer-1","delta":"codex steered"}}\n'
    printf '{"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"th-steer-1","turn":{"id":"turn-1","status":"completed"}}}\n'
  fi
done
`
	tbMust(t, os.WriteFile(bin, []byte(script), 0o755))
	h := NewCodexHarnessWithStateDir(filepath.Join(dir, "state"))
	h.binary = bin
	defer h.Close()
	toolStarted, steerCh, doneCh := make(chan struct{}, 1), make(chan SteerRequest, 1), make(chan struct{})
	var (
		res *TurnResult
		err error
	)
	go func() {
		defer close(doneCh)
		res, err = h.RunTurn(context.Background(), RunOptions{
			Bot: config.BotConfig{ID: "codex-steer", Workspace: dir, Harness: "codex"}, Prompt: "initial task", SteerCh: steerCh,
			OnToolUse: func(string) {
				select {
				case toolStarted <- struct{}{}:
				default:
				}
			},
		})
	}()
	select {
	case <-toolStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for codex tool start")
	}
	resCh := make(chan error, 1)
	steerCh <- SteerRequest{Prompt: "change target", ResultCh: resCh}
	select {
	case sErr := <-resCh:
		tbFailIf(t, sErr != nil, "expected codex steer accepted, got %v", sErr)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for codex steer response")
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for codex turn completion")
	}
	tbFailIf(t, err != nil, "RunTurn failed: %v", err)
	tbFailIf(t, res == nil || res.Text != "codex steered", "unexpected result: %+v", res)
	raw, _ := os.ReadFile(stdinLog)
	tbFailIf(t, !strings.Contains(string(raw), `"method":"turn/steer"`) || !strings.Contains(string(raw), `"expectedTurnId":"turn-1"`), "expected turn/steer with expectedTurnId in stdin log, got:\n%s", string(raw))
}
func TestClaudeHarnessMidTurnSteer(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	stdinLog, bin := filepath.Join(dir, "claude-stdin.log"), filepath.Join(dir, "fake-claude")
	script := `#!/bin/sh
count=0
while IFS= read -r line; do
  printf '%s\n' "$line" >> "` + stdinLog + `"
  count=$((count + 1))
  if [ "$count" -eq 1 ]; then
    printf '{"type":"assistant","session_id":"cl-s1","message":{"id":"m1","content":[{"type":"tool_use","id":"tu1","name":"Bash"}]}}\n'
  else
    printf '{"type":"result","session_id":"cl-s1","result":"claude steered","is_error":false}\n'
  fi
done
`
	tbMust(t, os.WriteFile(bin, []byte(script), 0o755))
	h := NewClaudeHarness()
	h.binary = bin
	defer h.Close()
	toolStarted, steerCh, doneCh := make(chan struct{}, 1), make(chan SteerRequest, 1), make(chan struct{})
	var (
		res *TurnResult
		err error
	)
	go func() {
		defer close(doneCh)
		res, err = h.RunTurn(context.Background(), RunOptions{
			Bot: config.BotConfig{ID: "claude-steer", Workspace: dir, Harness: "claude"}, Prompt: "start claude", SteerCh: steerCh,
			OnToolUse: func(string) {
				select {
				case toolStarted <- struct{}{}:
				default:
				}
			},
		})
	}()
	select {
	case <-toolStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for claude tool start")
	}
	resCh := make(chan error, 1)
	steerCh <- SteerRequest{Prompt: "use green instead", ResultCh: resCh}
	select {
	case sErr := <-resCh:
		tbFailIf(t, sErr != nil, "expected claude steer accepted, got %v", sErr)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for claude steer response")
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for claude turn completion")
	}
	tbFailIf(t, err != nil, "RunTurn failed: %v", err)
	tbFailIf(t, res == nil || res.Text != "claude steered", "unexpected result: %+v", res)
	raw, _ := os.ReadFile(stdinLog)
	tbFailIf(t, !strings.Contains(string(raw), `"use green instead"`), "expected steered prompt in claude stdin log, got:\n%s", string(raw))
}
func TestAgyHarnessMidTurnSteer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stdinLog, bin := filepath.Join(dir, "agy-stdin.log"), filepath.Join(dir, "fake-agy")
	script := `#!/bin/sh
if [ "$2" = "--help" ] || [ "$1" = "--help" ]; then
  echo "Usage: agy acp"
  exit 0
fi
prompt_count=0
first_id=""
while IFS= read -r line; do
  printf '%s\n' "$line" >> "` + stdinLog + `"
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
  if printf '%s' "$line" | grep -q '"method":"initialize"'; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
  elif printf '%s' "$line" | grep -q '"method":"session/new"'; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"agy-s1","modes":{"currentModeId":"auto","availableModes":[{"id":"auto"}]},"models":{"currentModelId":"gemini-4-neon-high"}}}\n' "$id"
  elif printf '%s' "$line" | grep -q '"method":"session/prompt"'; then
    prompt_count=$((prompt_count + 1))
    if [ "$prompt_count" -eq 1 ]; then
      first_id="$id"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"pre-steer interim"}}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1","status":"in_progress","title":"sleep 4"}}}\n'
    elif [ "$prompt_count" -eq 2 ]; then
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","usage":{"inputTokens":1000,"outputTokens":20,"totalTokens":1020}}}\n' "$first_id"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1","status":"completed","title":"sleep 4"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"agy steered ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","usage":{"inputTokens":200,"outputTokens":30,"cachedReadTokens":900,"totalTokens":1130}}}\n' "$id"
    else
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"follow-up reused pool"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","usage":{"inputTokens":50,"outputTokens":10,"totalTokens":60}}}\n' "$id"
    fi
  fi
done
`
	tbMust(t, os.WriteFile(bin, []byte(script), 0o755))
	h := NewAgyHarnessWithStateDir(filepath.Join(dir, "state"))
	h.binary = bin
	defer h.Close()
	toolStarted, steerCh, doneCh := make(chan struct{}, 1), make(chan SteerRequest, 1), make(chan struct{})
	var (
		res *TurnResult
		err error
	)
	go func() {
		defer close(doneCh)
		res, err = h.RunTurn(context.Background(), RunOptions{
			Bot: config.BotConfig{ID: "agy-steer", Workspace: dir, Harness: "agy", Model: "gemini-4-neon-high", PermissionMode: config.PermissionModeAuto}, Prompt: "start agy work", SteerCh: steerCh,
			OnToolUse: func(string) {
				select {
				case toolStarted <- struct{}{}:
				default:
				}
			},
		})
	}()
	select {
	case <-toolStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for agy tool start")
	}
	resCh := make(chan error, 1)
	steerCh <- SteerRequest{Prompt: "pivot agy direction", ResultCh: resCh}
	select {
	case sErr := <-resCh:
		tbFailIf(t, sErr != nil, "expected agy steer accepted, got %v", sErr)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for agy steer response")
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for agy turn completion")
	}
	tbFailIf(t, err != nil, "RunTurn failed: %v", err)
	tbFailIf(t, res == nil || res.Text != "agy steered ok", "unexpected steered result: %+v", res)
	tbFailIf(t, res.Usage.InputTokens != 1200 || res.Usage.OutputTokens != 50 || res.Usage.CacheReadTokens != 900, "expected accumulated usage across superseded+steered prompts, got %+v", res.Usage)
	raw, _ := os.ReadFile(stdinLog)
	tbFailIf(t, !strings.Contains(string(raw), `"pivot agy direction"`), "expected steered prompt in agy stdin log, got:\n%s", string(raw))
	res2 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "agy-steer", Workspace: dir, Harness: "agy", Model: "gemini-4-neon-high", PermissionMode: config.PermissionModeAuto}, SessionID: res.SessionID, Prompt: "second turn"}))(t, "follow-up RunTurn failed: %v")
	tbFailIf(t, res2 == nil || res2.Text != "follow-up reused pool", "unexpected follow-up result: %+v", res2)
}

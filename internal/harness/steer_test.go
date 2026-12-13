package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/config"
)

func TestSupportsSteerCapabilities(t *testing.T) {
	t.Parallel()
	if !SupportsSteer(NewPiHarness()) {
		t.Fatal("pi should support mid-turn steering")
	}
	if !SupportsSteer(NewCodexHarness()) {
		t.Fatal("codex should support mid-turn steering")
	}
	if !SupportsSteer(NewClaudeHarness()) {
		t.Fatal("claude should support mid-turn steering")
	}
	if SupportsSteer(NewDshHarness()) {
		t.Fatal("dsh should not advertise native mid-turn steering")
	}
	if SupportsSteer(NewAgyHarness()) {
		t.Fatal("agy should not advertise native mid-turn steering")
	}
}

func TestPiHarnessMidTurnSteer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stdinLog := filepath.Join(dir, "pi-stdin.log")
	bin := filepath.Join(dir, "fake-pi")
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
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewPiHarnessWithStateDir(filepath.Join(dir, "state"))
	h.binary = bin
	defer h.Close()

	toolStarted := make(chan struct{}, 1)
	steerCh := make(chan SteerRequest, 1)
	doneCh := make(chan struct{})

	var (
		res *TurnResult
		err error
	)
	go func() {
		defer close(doneCh)
		res, err = h.RunTurn(context.Background(), RunOptions{
			Bot: config.BotConfig{
				ID:        "pi-steer",
				Workspace: dir,
				Harness:   "pi",
			},
			Prompt:  "start work",
			SteerCh: steerCh,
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
		t.Fatal("timed out waiting for pi tool start")
	}

	resCh := make(chan error, 1)
	steerCh <- SteerRequest{Prompt: "pivot to blue", ResultCh: resCh}

	select {
	case sErr := <-resCh:
		if sErr != nil {
			t.Fatalf("expected steer accepted, got %v", sErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for pi steer response")
	}

	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for pi turn completion")
	}
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res == nil || res.Text != "steered ok" {
		t.Fatalf("unexpected result: %+v", res)
	}
	raw, _ := os.ReadFile(stdinLog)
	if !strings.Contains(string(raw), `"type":"steer"`) || !strings.Contains(string(raw), `"pivot to blue"`) {
		t.Fatalf("expected steer command in stdin log, got:\n%s", string(raw))
	}
}

func TestCodexHarnessMidTurnSteer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stdinLog := filepath.Join(dir, "codex-stdin.log")
	bin := filepath.Join(dir, "fake-codex")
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
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewCodexHarnessWithStateDir(filepath.Join(dir, "state"))
	h.binary = bin
	defer h.Close()

	toolStarted := make(chan struct{}, 1)
	steerCh := make(chan SteerRequest, 1)
	doneCh := make(chan struct{})

	var (
		res *TurnResult
		err error
	)
	go func() {
		defer close(doneCh)
		res, err = h.RunTurn(context.Background(), RunOptions{
			Bot: config.BotConfig{
				ID:        "codex-steer",
				Workspace: dir,
				Harness:   "codex",
			},
			Prompt:  "initial task",
			SteerCh: steerCh,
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
		if sErr != nil {
			t.Fatalf("expected codex steer accepted, got %v", sErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for codex steer response")
	}

	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for codex turn completion")
	}
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res == nil || res.Text != "codex steered" {
		t.Fatalf("unexpected result: %+v", res)
	}
	raw, _ := os.ReadFile(stdinLog)
	if !strings.Contains(string(raw), `"method":"turn/steer"`) || !strings.Contains(string(raw), `"expectedTurnId":"turn-1"`) {
		t.Fatalf("expected turn/steer with expectedTurnId in stdin log, got:\n%s", string(raw))
	}
}

func TestClaudeHarnessMidTurnSteer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stdinLog := filepath.Join(dir, "claude-stdin.log")
	bin := filepath.Join(dir, "fake-claude")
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
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewClaudeHarness()
	h.binary = bin
	defer h.Close()

	toolStarted := make(chan struct{}, 1)
	steerCh := make(chan SteerRequest, 1)
	doneCh := make(chan struct{})

	var (
		res *TurnResult
		err error
	)
	go func() {
		defer close(doneCh)
		res, err = h.RunTurn(context.Background(), RunOptions{
			Bot: config.BotConfig{
				ID:        "claude-steer",
				Workspace: dir,
				Harness:   "claude",
			},
			Prompt:  "start claude",
			SteerCh: steerCh,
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
		if sErr != nil {
			t.Fatalf("expected claude steer accepted, got %v", sErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for claude steer response")
	}

	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for claude turn completion")
	}
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res == nil || res.Text != "claude steered" {
		t.Fatalf("unexpected result: %+v", res)
	}
	raw, _ := os.ReadFile(stdinLog)
	if !strings.Contains(string(raw), `"use green instead"`) {
		t.Fatalf("expected steered prompt in claude stdin log, got:\n%s", string(raw))
	}
}

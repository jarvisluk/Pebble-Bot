package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSteerReadTrackerBoundaries(t *testing.T) {
	t.Parallel()
	var consumed int
	cb := func() { consumed++ }

	var tr steerReadTracker
	tr.begin([]string{"tc-7"}, "m-1")
	tr.onAgentActivity("m-1", cb)
	tr.onAgentActivity("m-2", cb)
	tr.markStepBoundary()
	tr.onAgentActivity("m-2", cb)
	if consumed != 0 {
		t.Fatalf("expected 0 consumed while pre-steer tool tc-7 is still open, got %d", consumed)
	}
	tr.markToolClosed("tc-7")
	if consumed != 0 {
		t.Fatalf("expected 0 consumed immediately on tool close before next model step, got %d", consumed)
	}
	tr.onAgentActivity("m-3", cb)
	if consumed != 1 {
		t.Fatalf("expected 1 consumed on next step after tool close, got %d", consumed)
	}
	tr.onAgentActivity("m-4", cb)
	if consumed != 1 {
		t.Fatalf("expected single fire per steer wait, got %d", consumed)
	}

	consumed = 0
	tr.begin(nil, "m-10")
	tr.onAgentActivity("m-10", cb)
	tr.onAgentActivity("", cb)
	if consumed != 0 {
		t.Fatalf("expected 0 consumed during same-step chunks, got %d", consumed)
	}
	tr.markStepBoundary()
	tr.onAgentActivity("", cb)
	if consumed != 1 {
		t.Fatalf("expected 1 consumed after step boundary, got %d", consumed)
	}
}

func TestACPTurnAccumulatorSteerConsumption(t *testing.T) {
	t.Parallel()
	var consumed atomic.Int32
	acc := &acpTurnAccumulator{
		opts: RunOptions{
			OnSteerConsumed: func() { consumed.Add(1) },
		},
	}
	acc.applyUpdate(acpSessionUpdate{SessionUpdate: "tool_call", ToolCallID: "tc-1", Status: "in_progress", Title: "shell"})
	acc.beginSteerWait()
	acc.applyUpdate(acpSessionUpdate{SessionUpdate: "agent_thought_chunk", Content: json.RawMessage(`{"type":"text","text":"old thought"}`)})
	acc.applyUpdate(acpSessionUpdate{SessionUpdate: "tool_call_update", ToolCallID: "tc-1", Status: "in_progress", Title: "shell"})
	if consumed.Load() != 0 {
		t.Fatalf("expected no steer consumed during pre-steer tool/thought, got %d", consumed.Load())
	}
	acc.applyUpdate(acpSessionUpdate{SessionUpdate: "tool_call_update", ToolCallID: "tc-1", Status: "completed", Title: "shell"})
	if consumed.Load() != 0 {
		t.Fatalf("expected no steer consumed on tool completion before next model step, got %d", consumed.Load())
	}
	acc.applyUpdate(acpSessionUpdate{SessionUpdate: "agent_thought_chunk", Content: json.RawMessage(`{"type":"text","text":"now handling steer"}`)})
	if consumed.Load() != 1 {
		t.Fatalf("expected steer consumed on post-tool thought chunk, got %d", consumed.Load())
	}

	acc.beginSteerWait()
	acc.applyUpdate(acpSessionUpdate{SessionUpdate: "user_message_chunk", Content: json.RawMessage(`{"type":"text","text":"steered"}`)})
	if consumed.Load() != 2 {
		t.Fatalf("expected immediate steer consumed on user_message_chunk, got %d", consumed.Load())
	}
}

func TestCodexHarnessSteerConsumedOnUserMessage(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	script := filepath.Join(dir, "mock-codex-steer-read")
	body := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
  if printf '%s' "$line" | grep -q '"method":"initialize"'; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
  elif printf '%s' "$line" | grep -q '"method":"thread/start"'; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{"thread":{"id":"th-sr-1","model":"gpt-5"}}}\n' "$id"
  elif printf '%s' "$line" | grep -q '"method":"turn/start"'; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{"turn":{"id":"turn-1"}}}\n' "$id"
    printf '{"jsonrpc":"2.0","method":"turn/started","params":{"threadId":"th-sr-1","turn":{"id":"turn-1"}}}\n'
    printf '{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"th-sr-1","item":{"id":"cmd-1","type":"commandExecution","command":"sleep 1"}}}\n'
  elif printf '%s' "$line" | grep -q '"method":"turn/steer"'; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{"turnId":"turn-1"}}\n' "$id"
    printf '{"jsonrpc":"2.0","method":"item/reasoning/summaryTextDelta","params":{"threadId":"th-sr-1","delta":"pre-steer thought"}}\n'
    printf '{"jsonrpc":"2.0","method":"item/completed","params":{"threadId":"th-sr-1","item":{"id":"cmd-1","type":"commandExecution"}}}\n'
    printf '{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"th-sr-1","item":{"id":"um-2","type":"userMessage"}}}\n'
    printf '{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"th-sr-1","itemId":"am-2","delta":"after steer"}}\n'
    printf '{"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"th-sr-1","turn":{"id":"turn-1","status":"completed"}}}\n'
  fi
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewCodexHarnessWithStateDir(filepath.Join(dir, "state"))
	h.binary = script
	defer h.Close()

	toolStarted, steerCh := make(chan struct{}, 1), make(chan SteerRequest, 1)
	var consumedBeforeThought, consumedTotal atomic.Int32
	var sawPreThought atomic.Bool
	done := make(chan error, 1)
	go func() {
		_, err := h.RunTurn(context.Background(), RunOptions{
			Bot:     config.BotConfig{ID: "cx-sr", Workspace: dir, Harness: "codex"},
			Prompt:  "start",
			SteerCh: steerCh,
			OnToolUse: func(string) {
				select {
				case toolStarted <- struct{}{}:
				default:
				}
			},
			OnThought: func(chunk string) {
				if strings.Contains(chunk, "pre-steer") {
					sawPreThought.Store(true)
					consumedBeforeThought.Store(consumedTotal.Load())
				}
			},
			OnSteerConsumed: func() { consumedTotal.Add(1) },
		})
		done <- err
	}()
	select {
	case <-toolStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for codex tool start")
	}
	resCh := make(chan error, 1)
	steerCh <- SteerRequest{Prompt: "cache hit", ResultCh: resCh}
	if err := <-resCh; err != nil {
		t.Fatalf("steer failed: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if !sawPreThought.Load() || consumedBeforeThought.Load() != 0 {
		t.Fatalf("expected pre-steer thought not to consume steer (saw=%v consumedAtThought=%d)", sawPreThought.Load(), consumedBeforeThought.Load())
	}
	if consumedTotal.Load() != 1 {
		t.Fatalf("expected OnSteerConsumed called once, got %d", consumedTotal.Load())
	}
}

func TestClaudeHarnessSteerConsumedOnNextStep(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	script := filepath.Join(dir, "mock-claude-steer-read")
	body := `#!/bin/sh
n=0
while IFS= read -r line; do
  n=$((n+1))
  if [ "$n" -eq 1 ]; then
    printf '{"type":"system","subtype":"init","session_id":"cl-sr-1","model":"claude-sonnet-4-6"}\n'
    printf '{"type":"stream_event","session_id":"cl-sr-1","event":{"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-4-6"}}}\n'
    printf '{"type":"stream_event","session_id":"cl-sr-1","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu_1","name":"Bash"}}}\n'
  else
    printf '{"type":"stream_event","session_id":"cl-sr-1","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"same-step-thought"}}}\n'
    printf '{"type":"stream_event","session_id":"cl-sr-1","event":{"type":"message_stop"}}\n'
    printf '{"type":"stream_event","session_id":"cl-sr-1","event":{"type":"message_start","message":{"id":"msg_2","model":"claude-sonnet-4-6"}}}\n'
    printf '{"type":"stream_event","session_id":"cl-sr-1","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"steered ok"}}}\n'
    printf '{"type":"result","session_id":"cl-sr-1","result":"steered ok","is_error":false}\n'
  fi
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewClaudeHarness()
	h.binary = script
	defer h.Close()

	toolStarted, steerCh := make(chan struct{}, 1), make(chan SteerRequest, 1)
	var consumedAtSameStep, consumedTotal atomic.Int32
	done := make(chan error, 1)
	go func() {
		_, err := h.RunTurn(context.Background(), RunOptions{
			Bot:     config.BotConfig{ID: "cl-sr", Workspace: dir, Harness: "claude"},
			Prompt:  "start",
			SteerCh: steerCh,
			OnToolUse: func(string) {
				select {
				case toolStarted <- struct{}{}:
				default:
				}
			},
			OnThought: func(string) {
				consumedAtSameStep.Store(consumedTotal.Load())
			},
			OnSteerConsumed: func() { consumedTotal.Add(1) },
		})
		done <- err
	}()
	select {
	case <-toolStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for claude tool start")
	}
	resCh := make(chan error, 1)
	steerCh <- SteerRequest{Prompt: "cache hit", ResultCh: resCh}
	if err := <-resCh; err != nil {
		t.Fatalf("steer failed: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if consumedAtSameStep.Load() != 0 {
		t.Fatalf("expected same-step thinking delta not to trigger steer consumed, got %d", consumedAtSameStep.Load())
	}
	if consumedTotal.Load() != 1 {
		t.Fatalf("expected OnSteerConsumed once on msg_2, got %d", consumedTotal.Load())
	}
}

func TestPiHarnessSteerConsumedOnUserMessageStart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	script := filepath.Join(dir, "mock-pi-steer-read")
	body := `#!/bin/sh
if [ "$1" = "--list-models" ]; then exit 0; fi
while IFS= read -r line; do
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
    printf '{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"pre-steer"}}\n'
    printf '{"type":"tool_execution_end","toolName":"bash"}\n'
    printf '{"type":"message_start","message":{"role":"user","content":"cache hit"}}\n'
    printf '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"steered pi"}}\n'
    printf '{"type":"agent_settled"}\n'
  fi
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewPiHarnessWithStateDir(filepath.Join(dir, "state"))
	h.binary = script
	defer h.Close()

	toolStarted, steerCh := make(chan struct{}, 1), make(chan SteerRequest, 1)
	var consumedAtPreThought, consumedTotal atomic.Int32
	done := make(chan error, 1)
	go func() {
		_, err := h.RunTurn(context.Background(), RunOptions{
			Bot:     config.BotConfig{ID: "pi-sr", Workspace: dir, Harness: "pi"},
			Prompt:  "start",
			SteerCh: steerCh,
			OnToolUse: func(string) {
				select {
				case toolStarted <- struct{}{}:
				default:
				}
			},
			OnThought: func(string) {
				consumedAtPreThought.Store(consumedTotal.Load())
			},
			OnSteerConsumed: func() { consumedTotal.Add(1) },
		})
		done <- err
	}()
	select {
	case <-toolStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pi tool start")
	}
	resCh := make(chan error, 1)
	steerCh <- SteerRequest{Prompt: "cache hit", ResultCh: resCh}
	if err := <-resCh; err != nil {
		t.Fatalf("steer failed: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if consumedAtPreThought.Load() != 0 {
		t.Fatalf("expected pre-steer thought not to consume steer, got %d", consumedAtPreThought.Load())
	}
	if consumedTotal.Load() != 1 {
		t.Fatalf("expected OnSteerConsumed once, got %d", consumedTotal.Load())
	}
}

func TestOpenCodeHarnessSteerConsumedAfterStepBoundary(t *testing.T) {
	t.Parallel()
	sseCh := make(chan string, 16)
	steerDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/health":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\"}\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-sseCh:
					_, _ = w.Write([]byte("data: " + msg + "\n\n"))
					if flusher != nil {
						flusher.Flush()
					}
				}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":{"id":"oc-sr-1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/oc-sr-1/prompt":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"executionID":"ex-sr-1"}`))
			if txt, _ := body["text"].(string); strings.Contains(txt, "cache hit") {
				close(steerDone)
			} else {
				go func() {
					sseCh <- `{"type":"session.tool.input.started","data":{"sessionID":"oc-sr-1","executionID":"ex-sr-1","name":"bash"}}`
					<-steerDone
					sseCh <- `{"type":"session.reasoning.delta","data":{"sessionID":"oc-sr-1","executionID":"ex-sr-1","delta":"pre-steer-thought"}}`
					sseCh <- `{"type":"session.step.ended","data":{"sessionID":"oc-sr-1","executionID":"ex-sr-1"}}`
					sseCh <- `{"type":"session.text.delta","data":{"sessionID":"oc-sr-1","executionID":"ex-sr-1","delta":"post-steer-reply"}}`
					sseCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"oc-sr-1","executionID":"ex-sr-1"}}`
				}()
			}
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	h := NewOpenCodeHarnessWithDB(srv.URL, "")
	defer h.Close()
	toolStarted, steerCh := make(chan struct{}, 1), make(chan SteerRequest, 1)
	var consumedAtPreThought, consumedTotal atomic.Int32
	done := make(chan error, 1)
	go func() {
		_, err := h.RunTurn(context.Background(), RunOptions{
			Bot:     config.BotConfig{ID: "oc-sr", Workspace: t.TempDir(), Harness: "opencode"},
			Prompt:  "start",
			SteerCh: steerCh,
			OnToolUse: func(string) {
				select {
				case toolStarted <- struct{}{}:
				default:
				}
			},
			OnThought: func(string) {
				consumedAtPreThought.Store(consumedTotal.Load())
			},
			OnSteerConsumed: func() { consumedTotal.Add(1) },
		})
		done <- err
	}()
	select {
	case <-toolStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for opencode tool start")
	}
	resCh := make(chan error, 1)
	steerCh <- SteerRequest{Prompt: "cache hit", ResultCh: resCh}
	if err := <-resCh; err != nil {
		t.Fatalf("steer failed: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if consumedAtPreThought.Load() != 0 {
		t.Fatalf("expected pre-steer reasoning delta not to consume steer, got %d", consumedAtPreThought.Load())
	}
	if consumedTotal.Load() != 1 {
		t.Fatalf("expected OnSteerConsumed once after step boundary, got %d", consumedTotal.Load())
	}
}

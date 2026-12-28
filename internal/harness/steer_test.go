package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

func TestOpenCodeSteerDoesNotBlockEventStreamAndTimesOutFast(t *testing.T) {
	t.Parallel()
	sseCh := make(chan string, 16)
	steerHit := make(chan struct{})
	releaseSlowSteer := make(chan struct{})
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
			_, _ = w.Write([]byte(`{"data":{"id":"oc-nb-1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/oc-nb-1/prompt":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if txt, _ := body["text"].(string); strings.Contains(txt, "slow-steer") {
				close(steerHit)
				select {
				case <-releaseSlowSteer:
				case <-r.Context().Done():
					return
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"executionID":"ex-nb-1"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"executionID":"ex-nb-1"}`))
			go func() {
				sseCh <- `{"type":"session.tool.input.started","data":{"sessionID":"oc-nb-1","executionID":"ex-nb-1","name":"bash"}}`
				<-steerHit
				// Must be received immediately while slow-steer HTTP POST is still hanging!
				sseCh <- `{"type":"session.text.delta","data":{"sessionID":"oc-nb-1","executionID":"ex-nb-1","delta":"live-while-steering"}}`
				sseCh <- `{"type":"session.text.ended","data":{"sessionID":"oc-nb-1","executionID":"ex-nb-1","text":"live-while-steering"}}`
			}()
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	defer close(releaseSlowSteer)

	h := NewOpenCodeHarnessWithDB(srv.URL, "")
	h.steerTimeout = 250 * time.Millisecond
	defer h.Close()

	toolStarted, deltaSeen, steerCh, doneCh := make(chan struct{}, 1), make(chan struct{}, 1), make(chan SteerRequest, 1), make(chan struct{})
	var (
		res *TurnResult
		err error
	)
	go func() {
		defer close(doneCh)
		res, err = h.RunTurn(context.Background(), RunOptions{
			Bot:     config.BotConfig{ID: "oc-nb", Workspace: t.TempDir(), Harness: "opencode"},
			Prompt:  "start",
			SteerCh: steerCh,
			OnToolUse: func(string) {
				select {
				case toolStarted <- struct{}{}:
				default:
				}
			},
			OnText: func(c string) {
				if strings.Contains(c, "live-while-steering") {
					select {
					case deltaSeen <- struct{}{}:
					default:
					}
				}
			},
		})
	}()
	select {
	case <-toolStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for opencode tool start")
	}

	resCh := make(chan error, 1)
	steerCh <- SteerRequest{Prompt: "slow-steer", ResultCh: resCh}
	select {
	case <-deltaSeen:
	case <-time.After(2 * time.Second):
		t.Fatal("event stream starved while steer HTTP POST was in flight")
	}
	select {
	case sErr := <-resCh:
		tbFailIf(t, !errors.Is(sErr, ErrSteerTurnInactive), "expected ErrSteerTurnInactive on steer timeout, got %v", sErr)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for fast opencode steer timeout")
	}
	sseCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"oc-nb-1","executionID":"ex-nb-1"}}`
	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for opencode turn finish")
	}
	tbFailIf(t, err != nil, "RunTurn failed: %v", err)
	tbFailIf(t, res == nil || res.Text != "live-while-steering", "unexpected result: %+v", res)
}

func TestACPSteerRejectionPreservesRunningPromptAndPool(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog, script := filepath.Join(dir, "acp-reject-pid.log"), filepath.Join(dir, "mock-acp-reject")
	body := `#!/bin/sh
echo "$$" >> "` + pidLog + `"
prompt_count=0
first_id=""
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-rej-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      prompt_count=$((prompt_count + 1))
      if [ "$prompt_count" -eq 1 ]; then
        first_id="$id"
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-rej-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1","title":"bash"}}}\n'
      elif [ "$prompt_count" -eq 2 ]; then
        # Simulate strict ACP agent rejecting concurrent prompt while original turn is still running.
        printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"session busy: prompt already in progress"}}\n' "$id"
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-rej-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1","status":"completed","title":"bash"}}}\n'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-rej-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"original prompt completed intact"}}}}\n'
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$first_id"
      else
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-rej-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"pooled follow-up ok"}}}}\n'
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      fi
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_REJ_TEST"})
	defer h.Close()

	toolStarted, steerCh, doneCh := make(chan struct{}, 1), make(chan SteerRequest, 1), make(chan struct{})
	var (
		res *TurnResult
		err error
	)
	go func() {
		defer close(doneCh)
		res, err = h.RunTurn(context.Background(), RunOptions{
			Bot:     config.BotConfig{ID: "b-acp-rej", Workspace: dir},
			Prompt:  "start original",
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
		t.Fatal("timed out waiting for ACP tool start")
	}
	resCh := make(chan error, 1)
	steerCh <- SteerRequest{Prompt: "rejected steer", ResultCh: resCh}
	select {
	case sErr := <-resCh:
		tbFailIf(t, sErr == nil || !strings.Contains(sErr.Error(), "session busy"), "expected session busy steer rejection error, got %v", sErr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for ACP steer rejection")
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for original ACP prompt completion")
	}
	tbFailIf(t, err != nil, "original ACP RunTurn must survive steer rejection, got err=%v", err)
	tbFailIf(t, res == nil || res.Text != "original prompt completed intact", "unexpected original result: %+v", res)

	// Verify pooled process was NOT dropped after steer rejection.
	res2, err2 := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "b-acp-rej", Workspace: dir},
		SessionID: res.SessionID,
		Prompt:    "queued follow-up",
	})
	tbFailIf(t, err2 != nil || res2 == nil || res2.Text != "pooled follow-up ok", "follow-up failed: res=%+v err=%v", res2, err2)
	rawPids, _ := os.ReadFile(pidLog)
	pids := strings.Fields(string(rawPids))
	tbFailIf(t, len(pids) != 1, "expected 1 reused ACP PID (no dropProc on steer rejection), got %v", pids)
}

func TestClaudeSteerClosingPhaseRejectsAndPreSteerResultDoesNotPollutePool(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog, bin := filepath.Join(dir, "claude-pool-pid.log"), filepath.Join(dir, "fake-claude-guard")
	script := `#!/bin/sh
echo "$$" >> "` + pidLog + `"
while IFS= read -r line; do
  case "$line" in
    *'closing_phase'*)
      printf '{"type":"stream_event","session_id":"cl-g1","event":{"type":"message_start","message":{"id":"msg_close","model":"claude-sonnet-4-6"}}}\n'
      printf '{"type":"stream_event","session_id":"cl-g1","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"final answer"}}}\n'
      printf '{"type":"stream_event","session_id":"cl-g1","event":{"type":"message_stop"}}\n'
      printf '{"type":"assistant","session_id":"cl-g1","message":{"id":"msg_close","content":[{"type":"text","text":"final answer"}],"usage":{"input_tokens":100,"output_tokens":20}}}\n'
      sleep 0.4
      printf '{"type":"result","session_id":"cl-g1","result":"final answer","is_error":false}\n'
      ;;
    *'race_two_results'*)
      printf '{"type":"stream_event","session_id":"cl-g1","event":{"type":"message_start","message":{"id":"msg_r1","model":"claude-sonnet-4-6"}}}\n'
      printf '{"type":"stream_event","session_id":"cl-g1","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"part1"}}}\n'
      IFS= read -r steer_line
      printf '{"type":"stream_event","session_id":"cl-g1","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":" tail"}}}\n'
      printf '{"type":"assistant","session_id":"cl-g1","message":{"id":"msg_r1","content":[{"type":"text","text":"part1 tail"}]}}\n'
      printf '{"type":"result","session_id":"cl-g1","result":"part1 tail","total_cost_usd":0.01,"is_error":false}\n'
      printf '{"type":"stream_event","session_id":"cl-g1","event":{"type":"message_start","message":{"id":"msg_r2","model":"claude-sonnet-4-6"}}}\n'
      printf '{"type":"stream_event","session_id":"cl-g1","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"steered turn2"}}}\n'
      printf '{"type":"assistant","session_id":"cl-g1","message":{"id":"msg_r2","content":[{"type":"text","text":"steered turn2"}]}}\n'
      printf '{"type":"result","session_id":"cl-g1","result":"steered turn2","total_cost_usd":0.02,"is_error":false}\n'
      ;;
    *)
      printf '{"type":"assistant","session_id":"cl-g1","message":{"id":"msg_next","content":[{"type":"text","text":"clean pooled turn"}]}}\n'
      printf '{"type":"result","session_id":"cl-g1","result":"clean pooled turn","is_error":false}\n'
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(bin, []byte(script), 0o755))
	h := NewClaudeHarness()
	h.binary = bin
	defer h.Close()

	// 1. Closing phase rejects steer with ErrSteerTurnInactive.
	inClosingPhase, steerCh1, done1 := make(chan struct{}, 1), make(chan SteerRequest, 1), make(chan struct{})
	var res1 *TurnResult
	var err1 error
	go func() {
		defer close(done1)
		res1, err1 = h.RunTurn(context.Background(), RunOptions{
			Bot:     config.BotConfig{ID: "cl-guard", Workspace: dir, Harness: "claude"},
			Prompt:  "closing_phase",
			SteerCh: steerCh1,
			OnUsage: func(int, int) {
				// Fires on the assistant message after message_stop has already entered closing phase.
				select {
				case inClosingPhase <- struct{}{}:
				default:
				}
			},
		})
	}()
	select {
	case <-inClosingPhase:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for claude closing phase")
	}
	resCh1 := make(chan error, 1)
	steerCh1 <- SteerRequest{Prompt: "late steer", ResultCh: resCh1}
	select {
	case steerErr1 := <-resCh1:
		tbFailIf(t, !errors.Is(steerErr1, ErrSteerTurnInactive), "expected ErrSteerTurnInactive in closing phase, got %v", steerErr1)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for claude closing phase steer rejection")
	}
	select {
	case <-done1:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for claude closing turn completion")
	}
	tbFailIf(t, err1 != nil || res1 == nil || res1.Text != "final answer", "closing turn failed: res=%+v err=%v", res1, err1)

	// 2. Steer injected mid-stream when turn 1 emits its own result before turn 2 must NOT exit early & pollute pool.
	gotPart1, steerCh2, done2 := make(chan struct{}, 1), make(chan SteerRequest, 1), make(chan struct{})
	var res2 *TurnResult
	var err2 error
	go func() {
		defer close(done2)
		res2, err2 = h.RunTurn(context.Background(), RunOptions{
			Bot:       config.BotConfig{ID: "cl-guard", Workspace: dir, Harness: "claude"},
			SessionID: res1.SessionID,
			Prompt:    "race_two_results",
			SteerCh:   steerCh2,
			OnText: func(c string) {
				if c == "part1" {
					select {
					case gotPart1 <- struct{}{}:
					default:
					}
				}
			},
		})
	}()
	select {
	case <-gotPart1:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for part1")
	}
	resCh2 := make(chan error, 1)
	steerCh2 <- SteerRequest{Prompt: "steer mid-stream", ResultCh: resCh2}
	tbMustf(t, <-resCh2, "steer2 failed: %v")
	select {
	case <-done2:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for claude race_two_results turn")
	}
	tbFailIf(t, err2 != nil || res2 == nil || res2.Text != "steered turn2", "expected steered turn2 after skipping pre-steer result, got res=%+v err=%v", res2, err2)
	tbFailIf(t, res2.Usage.CostUSD < 0.029 || res2.Usage.CostUSD > 0.031, "expected accumulated cost 0.03, got %v", res2.Usage.CostUSD)

	// 3. Pooled process remains completely clean for the next turn.
	res3, err3 := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cl-guard", Workspace: dir, Harness: "claude"},
		SessionID: res1.SessionID,
		Prompt:    "normal_next",
	})
	tbFailIf(t, err3 != nil || res3 == nil || res3.Text != "clean pooled turn", "next pooled turn failed: res=%+v err=%v", res3, err3)
	rawPids, _ := os.ReadFile(pidLog)
	pids := strings.Fields(string(rawPids))
	tbFailIf(t, len(pids) != 1, "expected 1 reused claude PID across all turns, got %v", pids)
}

func TestCodexAndPiSteerHandshakeTimeoutFast(t *testing.T) {
	t.Parallel()
	t.Run("codex_steer_timeout", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		bin := filepath.Join(dir, "fake-codex-slow-steer")
		script := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
  if printf '%s' "$line" | grep -q '"method":"initialize"'; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
  elif printf '%s' "$line" | grep -q '"method":"thread/start"'; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{"thread":{"id":"th-to-1","model":"gpt-5"}}}\n' "$id"
  elif printf '%s' "$line" | grep -q '"method":"turn/start"'; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{"turn":{"id":"turn-1"}}}\n' "$id"
    printf '{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"th-to-1","item":{"id":"i1","type":"commandExecution","command":"sleep 1"}}}\n'
  elif printf '%s' "$line" | grep -q '"method":"turn/steer"'; then
    # Never answer turn/steer; finish original turn after timeout fires.
    sleep 0.4
    printf '{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"th-to-1","delta":"codex survived timeout"}}\n'
    printf '{"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"th-to-1","turn":{"id":"turn-1","status":"completed"}}}\n'
  fi
done
`
		tbMust(t, os.WriteFile(bin, []byte(script), 0o755))
		h := NewCodexHarnessWithStateDir(filepath.Join(dir, "state"))
		h.binary = bin
		h.steerTimeout = 150 * time.Millisecond
		defer h.Close()

		toolStarted, steerCh, doneCh := make(chan struct{}, 1), make(chan SteerRequest, 1), make(chan struct{})
		var res *TurnResult
		var err error
		go func() {
			defer close(doneCh)
			res, err = h.RunTurn(context.Background(), RunOptions{
				Bot:     config.BotConfig{ID: "cx-to", Workspace: dir, Harness: "codex"},
				Prompt:  "start",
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
		steerCh <- SteerRequest{Prompt: "hang steer", ResultCh: resCh}
		select {
		case sErr := <-resCh:
			tbFailIf(t, !errors.Is(sErr, ErrSteerTurnInactive), "expected ErrSteerTurnInactive on codex steer timeout, got %v", sErr)
		case <-time.After(2 * time.Second):
			t.Fatal("codex steer did not time out fast")
		}
		select {
		case <-doneCh:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for codex turn completion")
		}
		tbFailIf(t, err != nil || res == nil || res.Text != "codex survived timeout", "unexpected codex result: res=%+v err=%v", res, err)
	})

	t.Run("pi_steer_timeout", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		bin := filepath.Join(dir, "fake-pi-slow-steer")
		script := `#!/bin/sh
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
    # Ignore steer response; finish original turn after timeout fires.
    sleep 0.4
    printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"pi survived timeout"}],"stopReason":"stop"}}\n'
    printf '{"type":"agent_settled"}\n'
  fi
done
`
		tbMust(t, os.WriteFile(bin, []byte(script), 0o755))
		h := NewPiHarnessWithStateDir(filepath.Join(dir, "state"))
		h.binary = bin
		h.steerTimeout = 150 * time.Millisecond
		defer h.Close()

		toolStarted, steerCh, doneCh := make(chan struct{}, 1), make(chan SteerRequest, 1), make(chan struct{})
		var res *TurnResult
		var err error
		var mu sync.Mutex
		go func() {
			defer close(doneCh)
			r, e := h.RunTurn(context.Background(), RunOptions{
				Bot:     config.BotConfig{ID: "pi-to", Workspace: dir, Harness: "pi"},
				Prompt:  "start",
				SteerCh: steerCh,
				OnToolUse: func(string) {
					select {
					case toolStarted <- struct{}{}:
					default:
					}
				},
			})
			mu.Lock()
			res, err = r, e
			mu.Unlock()
		}()
		select {
		case <-toolStarted:
		case <-time.After(15 * time.Second):
			t.Fatal("timed out waiting for pi tool start")
		}
		resCh := make(chan error, 1)
		steerCh <- SteerRequest{Prompt: "hang pi steer", ResultCh: resCh}
		select {
		case sErr := <-resCh:
			tbFailIf(t, !errors.Is(sErr, ErrSteerTurnInactive), "expected ErrSteerTurnInactive on pi steer timeout, got %v", sErr)
		case <-time.After(2 * time.Second):
			t.Fatal("pi steer did not time out fast")
		}
		select {
		case <-doneCh:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for pi turn completion")
		}
		mu.Lock()
		defer mu.Unlock()
		tbFailIf(t, err != nil || res == nil || res.Text != "pi survived timeout", "unexpected pi result: res=%+v err=%v", res, err)
	})
}

package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDshDrainsFinalTextChunksToOnText(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	fakeDsh := filepath.Join(tmp, "dsh")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-dsh-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-dsh-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Hel"}}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-dsh-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"lo"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &DshHarness{binary: fakeDsh}
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var streamed strings.Builder
	res, err := h.RunTurn(ctx, RunOptions{
		Bot:    config.BotConfig{ID: "dsh-bot", Workspace: tmp},
		Prompt: "hi",
		OnText: func(chunk string) { streamed.WriteString(chunk) },
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Text != "Hello" {
		t.Fatalf("expected res.Text=Hello, got %q", res.Text)
	}
	if streamed.String() != "Hello" {
		t.Fatalf("expected all chunks streamed to OnText, got %q", streamed.String())
	}
}
func TestDshConcurrentApprovalDoesNotBlockReadLoop(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	fakeDsh := filepath.Join(tmp, "dsh")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-%s"}}\n' "$id" "$id"
      ;;
    *'"method":"session/prompt"'*)
      if printf '%s' "$line" | grep -q "botA_slow"; then
        sid=$(printf '%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p')
        printf '{"jsonrpc":"2.0","id":9001,"method":"session/request_permission","params":{"sessionId":"%s","options":[{"optionId":"ok","kind":"allow_once"}],"toolCall":{"toolCallId":"tc-a","name":"Bash","args":{"command":"echo a"}}}}\n' "$sid"
        # Save prompt request id for later completion without blocking shell loop cleanly in python/subshell? Wait for permission reply, then answer!
        printf '%s:%s\n' "$id" "$sid" > "` + tmp + `/pending_a"
      elif printf '%s' "$line" | grep -q "botB_fast"; then
        sid=$(printf '%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p')
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"B-done"}}}}\n' "$sid"
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      fi
      ;;
    *'"id":9001'*)
      meta=$(cat "` + tmp + `/pending_a")
      pid_a=${meta%%:*}
      sid_a=${meta#*:}
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"A-done"}}}}\n' "$sid_a"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$pid_a"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &DshHarness{binary: fakeDsh}
	defer h.Close()
	enteredA := make(chan struct{})
	releaseA := make(chan struct{})
	resACh := make(chan string, 1)
	errACh := make(chan error, 1)
	go func() {
		res, err := h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "bot-a", Workspace: tmp, PermissionMode: config.PermissionModeAsk},
			Prompt: "botA_slow",
			OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
				close(enteredA)
				<-releaseA
				return PermissionResponse{Decision: "allow_once"}, nil
			},
		})
		if res != nil {
			resACh <- res.Text
		} else {
			resACh <- ""
		}
		errACh <- err
	}()
	<-enteredA
	ctxB, cancelB := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelB()
	if resB, errB := h.RunTurn(ctxB, RunOptions{Bot: config.BotConfig{ID: "bot-b", Workspace: tmp, PermissionMode: config.PermissionModeAuto}, Prompt: "botB_fast"}); errB != nil || resB.Text != "B-done" {
		t.Fatalf("bot B blocked or failed while bot A awaited approval: res=%+v err=%v", resB, errB)
	}
	close(releaseA)
	if errA := <-errACh; errA != nil {
		t.Fatalf("bot A failed: %v", errA)
	}
	if got := <-resACh; got != "A-done" {
		t.Fatalf("bot A text = %q, want A-done", got)
	}
}
func TestDshEnsureDoesNotPublishFailedInitialize(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	attemptFile := filepath.Join(tmp, "attempts")
	fakeDsh := filepath.Join(tmp, "dsh")
	script := `#!/bin/sh
n=0
if [ -f "` + attemptFile + `" ]; then n=$(cat "` + attemptFile + `"); fi
n=$((n + 1))
echo "$n" > "` + attemptFile + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      if [ "$n" = "1" ]; then
        printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"boot failure"}}\n' "$id"
        sleep 5
        exit 1
      fi
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-ok"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-ok","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"recovered"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &DshHarness{binary: fakeDsh}
	defer h.Close()
	if _, err := h.ensure(context.Background()); err == nil {
		t.Fatal("expected first ensure to fail on initialize error")
	}
	h.mu.Lock()
	published := h.conn
	h.mu.Unlock()
	if published != nil {
		t.Fatal("ensure must not publish h.conn when initialize fails")
	}
	res, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dsh-rec", Workspace: tmp}, Prompt: "hi"})
	if err != nil {
		t.Fatalf("second RunTurn after failed init failed: %v", err)
	}
	if res.Text != "recovered" {
		t.Fatalf("res.Text = %q, want recovered", res.Text)
	}
}
func TestDshOldReadLoopExitDoesNotWipeNewerConnPendingOrNilPanic(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	h := &DshHarness{}
	lp1, err := startLineProc(exec.Command("/bin/sh", "-c", "sleep 30"))
	if err != nil {
		t.Fatal(err)
	}
	defer lp1.kill()
	lp2, err := startLineProc(exec.Command("/bin/sh", "-c", "sleep 30"))
	if err != nil {
		t.Fatal(err)
	}
	defer lp2.kill()
	c1 := newDshConn(lp1)
	c2 := newDshConn(lp2)
	ch1 := make(chan acpResponse, 1)
	c1.pending[1] = ch1
	ch2 := make(chan acpResponse, 1)
	c2.pending[1] = ch2
	h.mu.Lock()
	h.conn = c2
	h.mu.Unlock()
	loop1Done := make(chan struct{})
	go func() {
		h.readLoop(c1)
		close(loop1Done)
	}()
	lp1.kill()
	select {
	case <-loop1Done:
	case <-time.After(3 * time.Second):
		t.Fatal("c1 readLoop did not exit after kill")
	}
	select {
	case res := <-ch1:
		if res.Err == nil {
			t.Fatal("expected error for c1 pending request")
		}
	default:
		t.Fatal("expected c1 pending request to be failed on c1 exit")
	}
	select {
	case res := <-ch2:
		t.Fatalf("old c1 readLoop must not fail newer c2 pending request: %+v", res)
	default:
	}
	c2.mu.Lock()
	_, c2StillPending := c2.pending[1]
	c2.mu.Unlock()
	if !c2StillPending {
		t.Fatal("old c1 readLoop deleted newer c2 pending entry")
	}
	h.mu.Lock()
	cur := h.conn
	h.mu.Unlock()
	if cur != c2 {
		t.Fatal("old c1 readLoop cleared newer h.conn")
	}
}
func TestDshReloadDuringTurnDoesNotNilPanicAndPermFailsClosed(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	permLog := filepath.Join(tmp, "dsh-perm.log")
	fakeDsh := filepath.Join(tmp, "dsh")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-fc"}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      # Permission arriving during set_config_option (before setTurn!) must fail closed.
      printf '{"jsonrpc":"2.0","id":"p-early","method":"session/request_permission","params":{"sessionId":"ses-fc","options":[{"optionId":"allow","kind":"allow_once"},{"optionId":"deny","kind":"reject_once"}],"toolCall":{"name":"Bash","args":{"command":"whoami"}}}}\n'
      IFS= read -r presp
      echo "$presp" > "` + permLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &DshHarness{binary: fakeDsh}
	defer h.Close()
	if _, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dsh-fc", Workspace: tmp, Model: "deepseek-official/deepseek-v4-flash", PermissionMode: config.PermissionModeAsk}, Prompt: "hi"}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	raw, err := os.ReadFile(permLog)
	if err != nil {
		t.Fatalf("read permLog: %v", err)
	}
	var msg rpcMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("unmarshal perm response %q: %v", raw, err)
	}
	if !strings.Contains(string(raw), `"optionId":"deny"`) || strings.Contains(string(raw), `"allow"`) {
		t.Fatalf("expected early dsh permission before setTurn to fail closed with deny, got: %s", raw)
	}
	h.Reload()
	if _, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dsh-fc", Workspace: tmp}, Prompt: "after-reload"}); err != nil {
		t.Fatalf("RunTurn after Reload failed: %v", err)
	}
}
func TestDshCancelDeadlineRecyclesWedgedConnAndClearsSessionToBot(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	pidLog := filepath.Join(tmp, "dsh-pids.log")
	promptStarted := filepath.Join(tmp, "prompt-started")
	fakeDsh := filepath.Join(tmp, "dsh-wedge")
	script := `#!/bin/sh
echo "$$" >> "` + pidLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-wedge-%s"}}\n' "$id" "$$"
      ;;
    *'"method":"session/prompt"'*)
      if printf '%s' "$line" | grep -q "wedge_me"; then
        : > "` + promptStarted + `"
        # Ignore session/cancel and hang forever until killed.
        sleep 30
      else
        sid=$(printf '%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p')
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"recovered"}}}}\n' "$sid"
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      fi
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &DshHarness{binary: fakeDsh, cancelWait: 80 * time.Millisecond}
	defer h.Close()
	ctx1, cancel1 := context.WithCancel(context.Background())
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(promptStarted); err == nil {
				cancel1()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel1()
	}()
	partial, err := h.RunTurn(ctx1, RunOptions{Bot: config.BotConfig{ID: "b-wedge", Workspace: tmp}, Prompt: "wedge_me"})
	if err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("expected interrupted error on cancelDeadline, got %v", err)
	}
	h.mu.Lock()
	connAfter := h.conn
	_, staleMap := h.sessionToBot[partial.SessionID]
	h.mu.Unlock()
	if connAfter != nil {
		t.Fatal("expected h.conn cleared after cancelDeadline killed wedged process")
	}
	if staleMap {
		t.Fatalf("expected sessionToBot[%q] deleted after cancelDeadline", partial.SessionID)
	}
	res2, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b-wedge", Workspace: tmp}, Prompt: "fresh_ok"})
	if err != nil || res2.Text != "recovered" {
		t.Fatalf("expected recovery turn after wedged conn kill to succeed, got res=%+v err=%v", res2, err)
	}
	rawPids, err := os.ReadFile(pidLog)
	if err != nil {
		t.Fatal(err)
	}
	if pids := strings.Split(strings.TrimSpace(string(rawPids)), "\n"); len(pids) != 2 || pids[0] == pids[1] {
		t.Fatalf("expected 2 distinct dsh PIDs after recycling wedged conn, got %q", string(rawPids))
	}
}
func TestDshCloseAndReloadAbortInFlightEnsure(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"close", "reload"} {
		action := action
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			acquireShellSlot(t)
			tmp := t.TempDir()
			initEntered := filepath.Join(tmp, "init-entered")
			unblockFlag := filepath.Join(tmp, "unblock")
			fakeDsh := filepath.Join(tmp, "dsh-hang-init")
			script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      : > "` + initEntered + `"
      if [ -f "` + unblockFlag + `" ]; then
        printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      else
        sleep 30
      fi
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-after-reload"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
			if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			h := &DshHarness{binary: fakeDsh}
			defer h.Close()
			ensureDone := make(chan error, 1)
			go func() {
				_, err := h.ensure(context.Background())
				ensureDone <- err
			}()
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(initEntered); err == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if action == "close" {
				h.Close()
			} else {
				h.Reload()
			}
			select {
			case err := <-ensureDone:
				if err == nil {
					t.Fatalf("expected ensure() to abort on %s()", action)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("ensure() hung after %s()", action)
			}
			h.mu.Lock()
			gotConn := h.conn
			h.mu.Unlock()
			if gotConn != nil {
				t.Fatalf("expected h.conn == nil after %s() aborted ensure()", action)
			}
			if action == "reload" {
				if err := os.WriteFile(unblockFlag, []byte("1"), 0o644); err != nil {
					t.Fatal(err)
				}
				if _, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b-reload", Workspace: tmp}, Prompt: "ok"}); err != nil {
					t.Fatalf("expected RunTurn after Reload() to succeed, got %v", err)
				}
			}
		})
	}
}
func TestDshEarlyAvailableCommandsAndSessionToBotCleanup(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	fakeDsh := filepath.Join(tmp, "dsh-early-cmds")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-early","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"audit","description":"run audit"}]}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-early"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-early","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"early ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &DshHarness{binary: fakeDsh}
	defer h.Close()
	bot := config.BotConfig{ID: "b-early", Workspace: tmp}
	res, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "hi"})
	if err != nil || res.Text != "early ok" {
		t.Fatalf("RunTurn failed: res=%+v err=%v", res, err)
	}
	cmds, err := h.ListCommands(context.Background(), bot)
	if err != nil {
		t.Fatalf("ListCommands failed: %v", err)
	}
	foundAudit := false
	for _, c := range cmds {
		if c.Name == "audit" {
			foundAudit = true
			break
		}
	}
	if !foundAudit {
		t.Fatalf("expected early available_commands_update 'audit' to be retained, got %+v", cmds)
	}
	h.Reload()
	h.mu.Lock()
	left := len(h.sessionToBot)
	h.mu.Unlock()
	if left != 0 {
		t.Fatalf("expected sessionToBot empty after Reload(), got %d entries", left)
	}
}
func TestDshToolCallFallbackDedupAndDrain(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	fakeDsh := filepath.Join(tmp, "dsh-tools")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-tools"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      # 1. tool_call with empty title falls back to toolName.
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-tools","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1","title":"","toolName":"read_file"}}}\n'
      # 2. tool_call with empty metadata followed by tool_call_update carrying title (must emit once).
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-tools","update":{"sessionUpdate":"tool_call","toolCallId":"tc-2"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-tools","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-2","title":"edit_file"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-tools","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-2","title":"edit_file"}}}\n'
      # 3. tool_call with only kind emitted immediately before prompt completion (covered even during drain).
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-tools","update":{"sessionUpdate":"tool_call","toolCallId":"tc-3","kind":"execute"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-tools","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"all done"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &DshHarness{binary: fakeDsh}
	defer h.Close()
	var tools []string
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "dsh-tools-bot", Workspace: tmp},
		Prompt:    "run tools",
		OnToolUse: func(name string) { tools = append(tools, name) },
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Text != "all done" {
		t.Fatalf("res.Text = %q, want all done", res.Text)
	}
	want := "read_file,edit_file,execute"
	if got := strings.Join(tools, ","); got != want {
		t.Fatalf("OnToolUse = %q, want %q", got, want)
	}
}
func TestDshCancelDeadlinePreservesSharedProcWhenSiblingActive(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	pidLog := filepath.Join(tmp, "dsh-shared-pids.log")
	botAStarted := filepath.Join(tmp, "bot-a-started")
	botBStarted := filepath.Join(tmp, "bot-b-started")
	releaseBotB := filepath.Join(tmp, "release-b")
	fakeDsh := filepath.Join(tmp, "dsh-shared")
	script := `#!/bin/sh
echo "$$" >> "` + pidLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-shared-%s"}}\n' "$id" "$id"
      ;;
    *'"method":"session/prompt"'*)
      sid=$(printf '%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p')
      if printf '%s' "$line" | grep -q "botA_wedge"; then
        : > "` + botAStarted + `"
        # Intentionally never answer this prompt id (simulates ignored session/cancel).
      elif printf '%s' "$line" | grep -q "botB_active"; then
        : > "` + botBStarted + `"
        (
          while [ ! -f "` + releaseBotB + `" ]; do
            sleep 0.02
          done
          printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"B-survived"}}}}\n' "$sid"
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
        ) &
      fi
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &DshHarness{binary: fakeDsh, cancelWait: 80 * time.Millisecond}
	defer h.Close()
	waitForFile := func(path string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(path); err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", path)
	}
	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	type turnOut struct {
		res *TurnResult
		err error
	}
	resACh := make(chan turnOut, 1)
	go func() {
		r, err := h.RunTurn(ctxA, RunOptions{Bot: config.BotConfig{ID: "bot-a", Workspace: tmp}, Prompt: "botA_wedge"})
		resACh <- turnOut{r, err}
	}()
	waitForFile(botAStarted)
	resBCh := make(chan turnOut, 1)
	go func() {
		r, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "bot-b", Workspace: tmp}, Prompt: "botB_active"})
		resBCh <- turnOut{r, err}
	}()
	waitForFile(botBStarted)
	cancelA()
	outA := <-resACh
	if outA.err == nil || !strings.Contains(outA.err.Error(), "interrupted") {
		t.Fatalf("expected Bot A interrupted error on cancelDeadline, got %+v", outA)
	}
	h.mu.Lock()
	conn := h.conn
	_, botAStillMapped := h.sessionToBot[outA.res.SessionID]
	h.mu.Unlock()
	if conn == nil || !conn.proc.alive() {
		t.Fatal("Bot A cancelDeadline killed shared dsh process while sibling Bot B was active")
	}
	if botAStillMapped {
		t.Fatalf("expected Bot A session %q removed from sessionToBot", outA.res.SessionID)
	}
	if err := os.WriteFile(releaseBotB, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case outB := <-resBCh:
		if outB.err != nil || outB.res == nil || outB.res.Text != "B-survived" {
			t.Fatalf("sibling Bot B failed after Bot A cancelDeadline: %+v", outB)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("sibling Bot B hung after Bot A cancelDeadline")
	}
	conn.mu.Lock()
	pendingLeft := len(conn.pending)
	conn.mu.Unlock()
	if pendingLeft != 0 {
		t.Fatalf("expected 0 leaked pending entries after both turns finished, got %d", pendingLeft)
	}
	rawPids, err := os.ReadFile(pidLog)
	if err != nil {
		t.Fatal(err)
	}
	if pids := strings.Split(strings.TrimSpace(string(rawPids)), "\n"); len(pids) != 1 {
		t.Fatalf("expected exactly 1 shared dsh process PID (never killed/restarted), got %d:\n%s", len(pids), rawPids)
	}
}
func TestDshSessionResumeErrorVsUnsupportedFallback(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name,
		resumeErr string
		wantFallback bool
	}{{name: "missing session returns failed-to-resume without silent session/new", resumeErr: `{"code":-32000,"message":"session not found"}`, wantFallback: false}, {name: "unsupported -32601 returns failed-to-resume without silent session/new", resumeErr: `{"code":-32601,"message":"Method not found"}`, wantFallback: false}} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			acquireShellSlot(t)
			tmp := t.TempDir()
			logFile := filepath.Join(tmp, "dsh-resume.log")
			fakeDsh := filepath.Join(tmp, "dsh-res")
			script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      echo "RESUME" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"error":` + tc.resumeErr + `}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      echo "NEW" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"dsh-new-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"dsh-new-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
			if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			h := &DshHarness{binary: fakeDsh}
			defer h.Close()
			res, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "dsh-r", Workspace: tmp}, SessionID: "missing-dsh-1", Prompt: "hi"})
			rawLog, _ := os.ReadFile(logFile)
			if tc.wantFallback {
				if err != nil || res.SessionID != "dsh-new-1" {
					t.Fatalf("expected fallback to session/new, res=%+v err=%v", res, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), `failed to resume session "missing-dsh-1"`) {
				t.Fatalf("expected explicit failed to resume error, got res=%+v err=%v", res, err)
			}
			if strings.Contains(string(rawLog), "NEW") {
				t.Fatalf("dsh missing session must not fall back to session/new:\n%s", rawLog)
			}
		})
	}
}
func TestSameDshModelIDRespectsExplicitProvider(t *testing.T) {
	t.Parallel()
	if !sameDshModelID("deepseek/deepseek-chat", "deepseek/deepseek-chat") {
		t.Fatal("exact provider/model should match")
	}
	if sameDshModelID("deepseek/deepseek-chat", "openrouter/deepseek-chat") {
		t.Fatal("different explicit providers must not match")
	}
	if !sameDshModelID("deepseek/deepseek-chat", "deepseek-chat") {
		t.Fatal("bare requested model should match same bare model")
	}
}
func TestDshSettleTimerDoesNotKillActivePermission(t *testing.T) {
	origGrace := acpSilentSettleGrace
	acpSilentSettleGrace = 60 * time.Millisecond
	t.Cleanup(func() { acpSilentSettleGrace = origGrace })

	tmp := t.TempDir()
	fakeDsh := filepath.Join(tmp, "fake-dsh-settle-perm")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"dsh-sp-1","modes":{"currentModeId":"default","availableModes":[{"id":"default"}]}}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      # Emit settled silent text first so settleTimer arms, then request permission
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"dsh-sp-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"NO_REPLY"}}}}\n'
      printf '{"jsonrpc":"2.0","id":9001,"method":"session/request_permission","params":{"sessionId":"dsh-sp-1","toolCall":{"toolCallId":"tc-1","title":"bash","kind":"execute"},"options":[{"optionId":"allow_once","kind":"allow_once","name":"Allow"}]}}\n'
      prompt_id="$id"
      ;;
    *'"id":9001'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"dsh-sp-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" approved-done"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$prompt_id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &DshHarness{binary: fakeDsh}
	defer h.Close()

	var permCancelled bool
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "dsh-sp", Workspace: tmp, PermissionMode: config.PermissionModeAsk},
		Prompt: "run something",
		OnPermission: func(pCtx context.Context, _ PermissionRequest) (PermissionResponse, error) {
			select {
			case <-pCtx.Done():
				permCancelled = true
				return PermissionResponse{Decision: "cancelled"}, pCtx.Err()
			case <-time.After(150 * time.Millisecond):
				return PermissionResponse{Decision: "allow_once"}, nil
			}
		},
	})
	if err != nil {
		t.Fatalf("dsh RunTurn failed: %v", err)
	}
	if permCancelled {
		t.Fatal("settleTimer cancelled active OnPermission request")
	}
	if !strings.Contains(res.Text, "approved-done") {
		t.Fatalf("expected approved-done in response text, got %q", res.Text)
	}
}

func TestDshPlatformInstructionsPath(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	platPath := filepath.Join(tmp, "PEBBLE.md")
	if err := os.WriteFile(platPath, []byte("# Main Platform Guide\nUse pebble-next when helpful."), 0o644); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(tmp, "prompts.log")
	fakeDsh := filepath.Join(tmp, "dsh")
	script := `#!/bin/sh
seq=0
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      seq=$((seq + 1))
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-inst-%s"}}\n' "$id" "$seq"
      ;;
    *'"method":"session/prompt"'*)
      printf '%s\n' "$line" >> "` + logPath + `"
      sid=$(printf '%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p')
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n' "$sid"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &DshHarness{binary: fakeDsh}
	defer h.Close()
	bot := config.BotConfig{ID: "dsh-inst", Workspace: tmp}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. New session with PlatformInstructionsPath -> injected.
	res1, err := h.RunTurn(ctx, RunOptions{Bot: bot, Prompt: "main turn 1", PlatformInstructionsPath: platPath})
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	// 2. Follow-up on same session -> NOT re-injected.
	if _, err := h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "main turn 2", PlatformInstructionsPath: platPath}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	// 3. TextOnly -> NOT injected.
	if _, err := h.RunTurn(ctx, RunOptions{Bot: bot, Prompt: "text only", TextOnly: true, Ephemeral: true, PlatformInstructionsPath: platPath}); err != nil {
		t.Fatalf("text only failed: %v", err)
	}
	// 4. computer_use role -> NOT injected.
	if _, err := h.RunTurn(ctx, RunOptions{Bot: bot, Prompt: "cu turn", Ephemeral: true, PlatformInstructionsPath: platPath, MCPEnv: map[string]string{"PEBBLE_MCP_ROLE": "computer_use"}}); err != nil {
		t.Fatalf("computer_use turn failed: %v", err)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 prompt lines, got %d:\n%s", len(lines), string(raw))
	}
	if !strings.Contains(lines[0], "[Pebble Platform Instructions]") || !strings.Contains(lines[0], "# Main Platform Guide") {
		t.Fatalf("turn 1 missing PlatformInstructionsPath injection:\n%s", lines[0])
	}
	if strings.Contains(lines[1], "[Pebble Platform Instructions]") {
		t.Fatalf("turn 2 should not re-inject instructions:\n%s", lines[1])
	}
	if strings.Contains(lines[2], "# Main Platform Guide") {
		t.Fatalf("TextOnly turn leaked PlatformInstructionsPath:\n%s", lines[2])
	}
	if strings.Contains(lines[3], "# Main Platform Guide") {
		t.Fatalf("computer_use turn leaked PlatformInstructionsPath:\n%s", lines[3])
	}
}

func TestDshModelSwitchRefreshesConfigOptionsAndAppliesEffort(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	rpcLog := filepath.Join(tmp, "rpc.log")
	fakeDsh := filepath.Join(tmp, "dsh")
	script := `#!/bin/sh
turn=0
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-opt-1","configOptions":[{"id":"model","category":"model","currentValue":"[\\"deepseek-account\\",\\"deepseek-flash\\"]","options":[{"value":"[\\"deepseek-account\\",\\"deepseek-flash\\"]","name":"DeepSeek Flash"},{"value":"[\\"deepseek-account\\",\\"deepseek-v4-pro\\"]","name":"DeepSeek V4 Pro"}]}]}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      printf 'SET:%s\n' "$line" >> "` + rpcLog + `"
      case "$line" in
        *'"configId":"model"'*)
          printf '{"jsonrpc":"2.0","id":%s,"result":{"configOptions":[{"id":"model","category":"model","currentValue":"[\\"deepseek-account\\",\\"deepseek-v4-pro\\"]"},{"id":"reasoning_effort","name":"Reasoning Effort","category":"thought_level","currentValue":"medium","options":[{"value":"low","name":"Low"},{"value":"medium","name":"Medium"},{"value":"high","name":"High"}]}]}}\n' "$id"
          ;;
        *)
          printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
          ;;
      esac
      ;;
    *'"method":"session/prompt"'*)
      turn=$((turn + 1))
      if [ "$turn" -eq 2 ]; then
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-opt-1","update":{"sessionUpdate":"config_option_update","configOptions":[{"id":"model","category":"model","currentValue":"[\\"deepseek-account\\",\\"deepseek-v4-pro\\"]"},{"id":"reasoning_effort","name":"Reasoning Effort","category":"thought_level","currentValue":"low","options":[{"value":"low","name":"Low"},{"value":"medium","name":"Medium"},{"value":"high","name":"High"}]}]}}}\n'
      fi
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-opt-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &DshHarness{binary: fakeDsh}
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Turn 1: initial model has no reasoning_effort option.
	res1, err := h.RunTurn(ctx, RunOptions{
		Bot:    config.BotConfig{ID: "dsh-opt", Workspace: tmp, Model: "deepseek-account/deepseek-flash"},
		Prompt: "t1",
	})
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if len(h.ModelOptionDescriptors()) != 0 {
		t.Fatalf("expected no optionDescriptors for flash model, got %+v", h.ModelOptionDescriptors())
	}

	// Turn 2: mid-session switch to v4-pro with effort=high; response advertises reasoning_effort -> must refresh and apply high.
	if _, err := h.RunTurn(ctx, RunOptions{
		Bot: config.BotConfig{
			ID:           "dsh-opt",
			Workspace:    tmp,
			Model:        "deepseek-account/deepseek-v4-pro",
			ModelOptions: map[string]string{ModelOptionIDEffort: "high"},
		},
		SessionID: res1.SessionID,
		Prompt:    "t2",
	}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	descs := h.ModelOptionDescriptors()
	if len(descs) != 1 || descs[0].ID != "reasoning_effort" {
		t.Fatalf("expected refreshed reasoning_effort descriptor after model switch, got %+v", descs)
	}

	// Turn 3: Turn 2 emitted config_option_update resetting reasoning_effort to "low"; requesting "high" again must re-send set_config_option.
	if _, err := h.RunTurn(ctx, RunOptions{
		Bot: config.BotConfig{
			ID:           "dsh-opt",
			Workspace:    tmp,
			Model:        "deepseek-account/deepseek-v4-pro",
			ModelOptions: map[string]string{ModelOptionIDEffort: "high"},
		},
		SessionID: res1.SessionID,
		Prompt:    "t3",
	}); err != nil {
		t.Fatalf("turn 3 failed: %v", err)
	}

	raw, err := os.ReadFile(rpcLog)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(raw)
	if strings.Count(logStr, `"configId":"model"`) != 1 {
		t.Fatalf("expected 1 model set_config_option call, got:\n%s", logStr)
	}
	if strings.Count(logStr, `"configId":"reasoning_effort"`) != 2 || strings.Count(logStr, `"value":"high"`) != 2 {
		t.Fatalf("expected 2 reasoning_effort=high calls (after model switch and after config_option_update), got:\n%s", logStr)
	}
}

func TestDshPermissionCapabilitiesAndFallbackModels(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	h := NewDshHarness()
	caps := h.PermissionCapabilities()
	if caps.SupportsMode(config.PermissionModePlan) {
		t.Fatalf("expected DshHarness.PermissionCapabilities() to omit plan mode, got %+v", caps)
	}
	if !caps.SupportsMode(config.PermissionModeAuto) || !caps.SupportsMode(config.PermissionModeAsk) {
		t.Fatalf("expected DshHarness.PermissionCapabilities() to support auto and ask, got %+v", caps)
	}
	models, err := h.Models(context.Background())
	if err != nil {
		t.Fatalf("Models failed: %v", err)
	}
	foundOfficialFlash := false
	for _, m := range models {
		if m == "deepseek-official/deepseek-flash" {
			foundOfficialFlash = true
		}
	}
	if !foundOfficialFlash {
		t.Fatalf("expected deepseek-official/deepseek-flash in fallback models, got %v", models)
	}
	if names := h.ModelDisplayNames(context.Background()); names["deepseek-official/deepseek-flash"] == "" {
		t.Fatalf("expected display name for deepseek-official/deepseek-flash, got %v", names)
	}

	tmp := t.TempDir()
	fakeDsh := filepath.Join(tmp, "dsh-no-modes")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-plan-1"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	hPlan := &DshHarness{binary: fakeDsh}
	defer hPlan.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = hPlan.RunTurn(ctx, RunOptions{
		Bot:    config.BotConfig{ID: "dsh-plan", Workspace: tmp, PermissionMode: config.PermissionModePlan},
		Prompt: "plan please",
	})
	if err == nil || !strings.Contains(err.Error(), "does not support permission mode") {
		t.Fatalf("expected clear unsupported plan mode error when dsh advertises no modes, got err=%v", err)
	}
}

func TestDshUnknownModelKeepsAdvertisedSessionDefault(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	rpcLog := filepath.Join(tmp, "rpc.log")
	fakeDsh := filepath.Join(tmp, "fake-dsh-fallback")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-fb-1","configOptions":[{"id":"model","category":"model","currentValue":"[\\"deepseek-account\\",\\"deepseek-flash\\"]","options":[{"value":"[\\"deepseek-account\\",\\"deepseek-flash\\"]","name":"DeepSeek Flash"}]}]}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      printf 'UNEXPECTED:%s\n' "$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"Unknown model"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-fb-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"dsh-fb-ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &DshHarness{binary: fakeDsh}
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := h.RunTurn(ctx, RunOptions{
		Bot:    config.BotConfig{ID: "dsh-fb", Workspace: tmp, Model: "stale-provider/nonexistent-model"},
		Prompt: "hi",
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Text != "dsh-fb-ok" || res.Model != "deepseek-flash" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if raw, _ := os.ReadFile(rpcLog); strings.Contains(string(raw), "UNEXPECTED:") {
		t.Fatalf("must not send unavailable model to dsh set_config_option:\n%s", raw)
	}
}




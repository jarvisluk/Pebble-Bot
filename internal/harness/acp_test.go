package harness

import (
	"bot-hub/internal/config"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestACPHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_ACP_HELPER") != "1" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg rpcMessage
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}`+"\n", string(msg.ID))
		case "session/new":
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-sess-1"}}`+"\n", string(msg.ID))
		case "session/prompt":
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"tool_call","title":"read_file"}}}`)
			fmt.Println(`{"jsonrpc":"2.0","id":999,"method":"session/request_permission","params":{"options":[{"optionId":"opt-allow","kind":"allow_once"}]}}`)
			if sc.Scan() {
				fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello "}}}}`)
				fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"acp"}}}}`)
				fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}`+"\n", string(msg.ID))
			}
		}
	}
	os.Exit(0)
}
func TestACPHarnessRunTurn(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy CLI", Binaries: []string{exe}, Args: []string{"-test.run=TestACPHelperProcess"}, EnvPrefix: "CODEBUDDY"})
	t.Cleanup(h.Close)
	t.Setenv("CODEBUDDY_BIN", exe)
	t.Setenv("GO_WANT_ACP_HELPER", "1")
	var streamed strings.Builder
	var tools []string
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "b1", Workspace: t.TempDir()},
		Prompt: "hi",
		OnText: func(c string) { streamed.WriteString(c) },
		OnToolUse: func(name string) {
			tools = append(tools, name)
		},
	})
	if err != nil {
		t.Fatalf("RunTurn error: %v", err)
	}
	if res.SessionID != "acp-sess-1" {
		t.Fatalf("SessionID = %q, want acp-sess-1", res.SessionID)
	}
	if res.Text != "hello acp" || streamed.String() != "hello acp" {
		t.Fatalf("Text = %q, streamed = %q", res.Text, streamed.String())
	}
	if len(tools) != 1 || tools[0] != "read_file" {
		t.Fatalf("tools = %v, want [read_file]", tools)
	}
}
func TestACPHarnessPassesMCPAndIsolatesEphemeral(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	logFile := filepath.Join(dir, "acp.log")
	script := filepath.Join(dir, "mock-acp")
	body := `#!/bin/sh
echo "START $$" >> "` + logFile + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      echo "INITIALIZE $line" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      echo "NEW_SESSION $line" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-ses-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy CLI", Binaries: []string{script}, EnvPrefix: "CODEBUDDY"})
	defer h.Close()
	bot := config.BotConfig{ID: "b1", Workspace: dir}
	opts := RunOptions{Bot: bot, Prompt: "hi", MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "b1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-acp"}}
	res1, err := h.RunTurn(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	opts.Ephemeral = true
	if _, err := h.RunTurn(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	opts.Ephemeral = false
	opts.SessionID = res1.SessionID
	if _, err := h.RunTurn(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	starts := 0
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.HasPrefix(line, "START ") {
			starts++
		}
	}
	if starts != 2 {
		t.Fatalf("expected 2 ACP process starts (1 pooled + 1 ephemeral), got %d:\n%s", starts, raw)
	}
	rawStr := string(raw)
	if !strings.Contains(rawStr, `INITIALIZE `) || !strings.Contains(rawStr, `"clientInfo":{"name":"pebble"`) {
		t.Fatalf("expected initialize clientInfo.name=pebble, got:\n%s", raw)
	}
	if !strings.Contains(rawStr, `"name":"pebble"`) || strings.Contains(rawStr, `"name":"bot-hub"`) || !strings.Contains(rawStr, `"PEBBLE_API_TOKEN"`) {
		t.Fatalf("expected session/new to include pebble mcpServers, got:\n%s", raw)
	}
}
func TestACPHarnessListCommandsAndAgents(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".codebuddy", "skills", "cb-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".codebuddy", "skills", "cb-skill", "SKILL.md"), []byte("---\ndescription: CB技能\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".codebuddy", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".codebuddy", "agents", "helper.md"), []byte("---\ndescription: 助手\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := NewCodeBuddyHarness()
	h.captureUpdateCommands("b1", rpcMessage{Method: "session/update", Params: json.RawMessage(`{"update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"deploy","description":"发布","input":{"hint":"<env>"}}]}}`)})
	bot := config.BotConfig{ID: "b1", Workspace: ws}
	cmds, err := h.ListCommands(context.Background(), bot)
	if err != nil {
		t.Fatal(err)
	}
	assertHasCommand(t, cmds, "deploy")
	assertLacksCommand(t, cmds, "compact")
	assertHasCommand(t, cmds, "cb-skill")
	agents, err := h.ListAgents(context.Background(), bot)
	if err != nil {
		t.Fatal(err)
	}
	assertHasAgent(t, agents, "helper")
}
func TestACPPermissionModesAndCancellation(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	logFile := filepath.Join(dir, "acp-perm.log")
	script := filepath.Join(dir, "mock-acp")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-p1","modes":{"availableModes":[{"id":"default"},{"id":"accept-edits"},{"id":"plan"}]}}}\n' "$id"
      ;;
    *'"method":"session/set_mode"'*)
      echo "MODE:$line" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/cancel"'*)
      echo "CANCEL:$line" >> "` + logFile + `"
      ;;
    *'"method":"session/prompt"'*)
      if printf '%s' "$line" | grep -q "allow_always_syn"; then
        printf '{"jsonrpc":"2.0","id":"str-1","method":"session/request_permission","params":{"sessionId":"acp-p1","options":[{"optionId":"opt-once","kind":"allow_once","name":"Allow"},{"optionId":"opt-deny","kind":"reject_once","name":"Deny"}],"toolCall":{"toolCallId":"tc-1","name":"Bash","kind":"execute","args":{"command":"date"}}}}\n'
        IFS= read -r resp
        echo "RESP:$resp" >> "` + logFile + `"
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      elif printf '%s' "$line" | grep -q "plan_only"; then
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      else
        printf '{"jsonrpc":"2.0","id":"str-hang","method":"session/request_permission","params":{"sessionId":"acp-p1","options":[{"optionId":"opt-once","kind":"allow_once","name":"Allow"}],"toolCall":{"toolCallId":"tc-2","name":"Bash","args":{"command":"sleep 10"}}}}\n'
        while IFS= read -r extra; do
          case "$extra" in
            *'"method":"session/cancel"'*)
              echo "CANCEL:$extra" >> "` + logFile + `"
              printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"cancelled"}}\n' "$id"
              break
              ;;
          esac
        done
      fi
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_TEST"})
	defer h.Close()
	var sawSynthetic bool
	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "b1", Workspace: dir, PermissionMode: "edit"},
		Prompt: "allow_always_syn",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			for _, o := range req.Options {
				if o.ID == "session_allow" && o.Kind == "allow_always" {
					sawSynthetic = true
					return PermissionResponse{Decision: "allow_always", OptionID: o.ID}, nil
				}
			}
			t.Fatalf("missing synthetic session_allow option: %+v", req.Options)
			return PermissionResponse{}, nil
		},
	})
	if err != nil {
		t.Fatalf("RunTurn error: %v", err)
	}
	if !sawSynthetic {
		t.Fatal("did not see synthetic session_allow")
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, PermissionMode: config.PermissionModePlan}, SessionID: res1.SessionID, Prompt: "plan_only"}); err != nil {
		t.Fatalf("plan RunTurn error: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	entered := make(chan struct{})
	go func() {
		<-entered
		cancel()
	}()
	if _, err = h.RunTurn(ctx, RunOptions{
		Bot:       config.BotConfig{ID: "b1", Workspace: dir, PermissionMode: config.PermissionModeAsk},
		SessionID: res1.SessionID,
		Prompt:    "hang",
		OnPermission: func(pCtx context.Context, _ PermissionRequest) (PermissionResponse, error) {
			close(entered)
			<-pCtx.Done()
			return PermissionResponse{Decision: "cancelled"}, pCtx.Err()
		},
	}); err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("expected interrupted error, got %v", err)
	}
	raw, _ := os.ReadFile(logFile)
	s := string(raw)
	for _, want := range []string{`"modeId":"default"`, `"id":"str-1"`, `"optionId":"opt-once"`, `"modeId":"plan"`, `CANCEL:`} {
		if !strings.Contains(s, want) {
			t.Fatalf("ACP log missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, `"modeId":"accept-edits"`) {
		t.Fatalf("unexpected legacy accept-edits modeId in ACP log:\n%s", s)
	}
}
func TestACPUsageUpdateParsing(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "mock-acp-usage")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-u1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-u1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Done"}}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-u1","update":{"sessionUpdate":"usage_update","used":184000,"size":1000000}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","usage":{"inputTokens":640000,"outputTokens":2000,"cachedReadTokens":500000}}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_USAGE_TEST"})
	defer h.Close()
	res, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir}, Prompt: "check usage"})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Usage.ContextUsedTokens != 184000 || res.Usage.ContextWindowTokens != 1000000 {
		t.Fatalf("expected usage_update used=184000 size=1000000, got %+v", res.Usage)
	}
	if got := res.Usage.ContextTokens(); got != 184000 {
		t.Fatalf("ContextTokens() = %d, want 184000 (preferring usage_update.used over cumulative inputTokens)", got)
	}
}
func TestACPUsageTrackerPreservesInputIncludesCacheWhenPromptResultOmitsTotal(t *testing.T) {
	t.Parallel()
	var tracker acpUsageTracker
	tracker.applyUsageUpdate(acpSessionUpdate{SessionUpdate: "usage_update", Used: 30000, Size: 1000000, Meta: &acpSessionUpdateMeta{Antigravity: &struct {
		TurnUsage *acpUsagePayload `json:"turnUsage"`
	}{TurnUsage: &acpUsagePayload{TotalTokens: 30500, InputTokens: 30000, OutputTokens: 500, CachedReadTokens: 27000}}}})
	usage := tracker.toUsage(acpPromptResult{StopReason: "end_turn", Usage: &acpUsagePayload{InputTokens: 30000, OutputTokens: 500, CachedReadTokens: 27000}}, false)
	if !usage.InputIncludesCache {
		t.Fatalf("expected InputIncludesCache=true when usage_update proved inclusive input and promptResult omitted totalTokens: %+v", usage)
	}
	if firstTotal, firstRead, _, exact := usage.FirstStepTelemetry(); !exact || firstTotal != 30000 || firstRead != 27000 {
		t.Fatalf("unexpected FirstStepTelemetry: total=%d read=%d exact=%v (must not double-count cache)", firstTotal, firstRead, exact)
	}
}
func TestACPProtocolPrimitives(t *testing.T) {
	if (rpcMessage{Method: "session/update"}).isRequest() {
		t.Fatal("notification without id must not be a request")
	}
	if (rpcMessage{Method: "session/update", ID: json.RawMessage(`null`)}).isRequest() {
		t.Fatal("notification with null id must not be a request")
	}
	if !(rpcMessage{Method: "session/request_permission", ID: json.RawMessage(`"req-1"`)}).isRequest() {
		t.Fatal("server request with string id must be recognized")
	}
	if got := extractACPChunkText(json.RawMessage(`{"type":"text","text":"hello"}`)); got != "hello" {
		t.Fatalf("single text chunk = %q, want hello", got)
	}
	if got := extractACPChunkText(json.RawMessage(`{"type":"resource","text":"ignore"}`)); got != "" {
		t.Fatalf("non-text block = %q, want empty", got)
	}
	if got := extractACPChunkText(json.RawMessage(`[{"type":"text","text":"a"},{"type":"image","data":"x"},{"text":"b"}]`)); got != "ab" {
		t.Fatalf("array text chunks = %q, want ab", got)
	}
	pr := parseACPPromptResult(json.RawMessage(`{"stopReason":"end_turn","usage":{"totalTokens":1200,"inputTokens":1000,"outputTokens":200,"cachedReadTokens":800,"cacheCreationTokens":100}}`))
	usage := pr.toUsage(500, 200000, true)
	if usage.InputTokens != 1000 || usage.OutputTokens != 200 || usage.CacheReadTokens != 800 || usage.CacheWriteTokens != 100 {
		t.Fatalf("unexpected parsed usage: %+v", usage)
	}
	if !usage.InputIncludesCache || !usage.AggregatedOnly || usage.ContextUsedTokens != 500 || usage.ContextWindowTokens != 200000 {
		t.Fatalf("unexpected usage flags/context: %+v", usage)
	}
	var cache acpCommandCache
	cache.captureNotification("b1", rpcMessage{Method: "session/update", Params: json.RawMessage(`{"update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"check","description":"Run checks","input":{"hint":"<pkg>"}}]}}`)})
	cmds := cache.get("b1")
	if len(cmds) != 1 || cmds[0].Name != "check" || cmds[0].ArgumentHint != "<pkg>" {
		t.Fatalf("unexpected cached commands: %+v", cmds)
	}
	cmds[0].Name = "mutated"
	if got := cache.get("b1"); got[0].Name != "check" {
		t.Fatalf("acpCommandCache.get did not return defensive copy: %+v", got)
	}
	var st acpTurnState
	entered := make(chan struct{})
	done := make(chan PermissionResponse, 1)
	st.setTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "b1", PermissionMode: config.PermissionModeAsk},
		OnPermission: func(ctx context.Context, _ PermissionRequest) (PermissionResponse, error) {
			close(entered)
			<-ctx.Done()
			return PermissionResponse{Decision: "cancelled"}, ctx.Err()
		},
	})
	go func() {
		done <- st.resolvePermission("req-1", PermissionRequest{ToolName: "Bash"})
	}()
	<-entered
	st.clearTurn()
	if resp := <-done; resp.Decision != "cancelled" {
		t.Fatalf("expected cancelled after clearTurn, got %+v", resp)
	}
}
func TestACPStopReasonCancelledAndRefusal(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-acp-stop.sh")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-s1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      if printf '%s' "$line" | grep -q "trigger_cancel"; then
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"cancelled"}}\n' "$id"
      else
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"refusal"}}\n' "$id"
      fi
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_STOP_TEST"})
	defer h.Close()
	_, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir}, Prompt: "trigger_cancel"})
	if err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("expected interrupted error for stopReason=cancelled, got %v", err)
	}
	if _, err = h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir}, Prompt: "trigger_refusal"}); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("expected refusal error for stopReason=refusal, got %v", err)
	}
}
func TestACPHarnessEmptySessionIDStartsFreshAndResumesNonEmpty(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	logFile := filepath.Join(dir, "acp-session.log")
	seqFile := filepath.Join(dir, "seq.txt")
	script := filepath.Join(dir, "mock-acp")
	body := `#!/bin/sh
echo "START $$" >> "` + logFile + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      sid=$(printf '%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p')
      echo "RESUME:$sid" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"%s"}}\n' "$id" "$sid"
      ;;
    *'"method":"session/new"'*)
      n=0
      if [ -f "` + seqFile + `" ]; then n=$(cat "` + seqFile + `"); fi
      n=$((n + 1))
      echo "$n" > "` + seqFile + `"
      echo "NEW:acp-s-$n" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-s-%s"}}\n' "$id" "$n"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_RESET_TEST"})
	defer h.Close()
	bot := config.BotConfig{ID: "b1", Workspace: dir}
	res1, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "one"})
	if err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	if res1.SessionID != "acp-s-1" {
		t.Fatalf("turn 1 SessionID = %q, want acp-s-1", res1.SessionID)
	}
	res2, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "two"})
	if err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	if res2.SessionID != "acp-s-1" {
		t.Fatalf("turn 2 SessionID = %q, want acp-s-1", res2.SessionID)
	}
	res3, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "", Prompt: "reset"})
	if err != nil {
		t.Fatalf("turn 3: %v", err)
	}
	if res3.SessionID != "acp-s-2" {
		t.Fatalf("turn 3 empty SessionID reused old session %q, want fresh acp-s-2", res3.SessionID)
	}
	h.Reload()
	res4, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res3.SessionID, Prompt: "after-restart"})
	if err != nil {
		t.Fatalf("turn 4: %v", err)
	}
	if res4.SessionID != "acp-s-2" {
		t.Fatalf("turn 4 SessionID = %q, want resumed acp-s-2", res4.SessionID)
	}
	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(raw)
	if !strings.Contains(logStr, "NEW:acp-s-1") || !strings.Contains(logStr, "NEW:acp-s-2") {
		t.Fatalf("expected two fresh session/new calls, got:\n%s", logStr)
	}
	if !strings.Contains(logStr, "RESUME:acp-s-2") {
		t.Fatalf("expected session/resume for acp-s-2 after reload, got:\n%s", logStr)
	}
	if starts := strings.Count(logStr, "START "); starts != 3 {
		t.Fatalf("expected 3 starts (initial, reset, post-reload resume), got %d:\n%s", starts, logStr)
	}
}
func TestACPTurnStateFailClosedBeforeSetAndAfterClear(t *testing.T) {
	t.Parallel()
	var st acpTurnState
	if resp := st.resolvePermission("req-before", PermissionRequest{ToolName: "Bash"}); resp.Decision != "reject" {
		t.Fatalf("before setTurn: got decision %q, want reject", resp.Decision)
	}
	st.setTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", PermissionMode: config.PermissionModeAuto}})
	if resp := st.resolvePermission("req-active", PermissionRequest{ToolName: "Bash"}); resp.Decision != "allow_once" {
		t.Fatalf("during active auto turn: got decision %q, want allow_once", resp.Decision)
	}
	st.clearTurn()
	if resp := st.resolvePermission("req-after", PermissionRequest{ToolName: "Bash"}); resp.Decision != "reject" {
		t.Fatalf("after clearTurn: got decision %q, want reject", resp.Decision)
	}
}
func TestACPClientPermissionFailClosedDuringOpenSession(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	respFile := filepath.Join(dir, "perm-resp.log")
	script := filepath.Join(dir, "mock-acp-early-perm")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      # Emit permission request BEFORE setTurn has been called on the client.
      printf '{"jsonrpc":"2.0","id":"early-1","method":"session/request_permission","params":{"options":[{"optionId":"opt-allow","kind":"allow_once"},{"optionId":"opt-deny","kind":"reject_once"}],"toolCall":{"name":"Bash","args":{"command":"id"}}}}\n'
      IFS= read -r permResp
      echo "$permResp" > "` + respFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-early"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_EARLY_PERM_TEST"})
	defer h.Close()
	if _, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, PermissionMode: config.PermissionModeAsk}, Prompt: "hi"}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	raw, err := os.ReadFile(respFile)
	if err != nil {
		t.Fatalf("read perm resp: %v", err)
	}
	if !strings.Contains(string(raw), `"optionId":"opt-deny"`) || strings.Contains(string(raw), `"opt-allow"`) {
		t.Fatalf("expected early permission before setTurn to fail closed with opt-deny, got: %s", raw)
	}
}
func TestACPPermissionModePoolIsolationAndFailClosed(t *testing.T) {
	t.Parallel()
	t.Run("bypass proc not reused for plan and unsupported restrictive mode fails closed", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		pidLog := filepath.Join(dir, "pids.log")
		promptLog := filepath.Join(dir, "prompts.log")
		script := filepath.Join(dir, "mock-acp-bypass-only")
		body := `#!/bin/sh
echo "$$" >> "` + pidLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*|*'"method":"session/resume"'*)
      # Advertise ONLY bypassPermissions (no plan/default/ask).
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-bp1","modes":{"currentModeId":"bypassPermissions","availableModes":[{"id":"bypassPermissions"}]}}}\n' "$id"
      ;;
    *'"method":"session/set_mode"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      echo "$line" >> "` + promptLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_BP_TEST"})
		defer h.Close()
		res1, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, PermissionMode: config.PermissionModeAuto}, Prompt: "auto_turn"})
		if err != nil {
			t.Fatalf("auto turn failed: %v", err)
		}
		if _, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, PermissionMode: config.PermissionModePlan}, SessionID: res1.SessionID, Prompt: "plan_must_not_run"}); err == nil {
			t.Fatal("expected plan turn on bypass-only server to fail closed, got nil")
		}
		if promptsRaw, _ := os.ReadFile(promptLog); strings.Contains(string(promptsRaw), "plan_must_not_run") {
			t.Fatalf("plan turn executed prompt under bypassPermissions:\n%s", promptsRaw)
		}
		pidsRaw, _ := os.ReadFile(pidLog)
		if pids := strings.Split(strings.TrimSpace(string(pidsRaw)), "\n"); len(pids) != 2 || pids[0] == pids[1] {
			t.Fatalf("expected bypass proc NOT reused for plan turn (2 distinct PIDs), got:\n%s", pidsRaw)
		}
	})
	t.Run("set_mode error fails closed and drops pooled proc", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		pidLog := filepath.Join(dir, "pids.log")
		promptLog := filepath.Join(dir, "prompts.log")
		script := filepath.Join(dir, "mock-acp-setmode-err")
		body := `#!/bin/sh
echo "$$" >> "` + pidLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*|*'"method":"session/resume"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-sm1","modes":{"currentModeId":"default","availableModes":[{"id":"default"},{"id":"plan"}]}}}\n' "$id"
      ;;
    *'"method":"session/set_mode"'*)
      if printf '%s' "$line" | grep -q '"modeId":"plan"'; then
        printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"mode switch failed"}}\n' "$id"
      else
        printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      fi
      ;;
    *'"method":"session/prompt"'*)
      echo "$line" >> "` + promptLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_SM_TEST"})
		defer h.Close()
		res1, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, PermissionMode: config.PermissionModeAsk}, Prompt: "ask_ok"})
		if err != nil {
			t.Fatalf("ask turn failed: %v", err)
		}
		if _, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, PermissionMode: config.PermissionModePlan}, SessionID: res1.SessionID, Prompt: "plan_set_mode_fail"}); err == nil || !strings.Contains(err.Error(), "mode switch failed") {
			t.Fatalf("expected set_mode error to fail closed, got %v", err)
		}
		if promptsRaw, _ := os.ReadFile(promptLog); strings.Contains(string(promptsRaw), "plan_set_mode_fail") {
			t.Fatalf("prompt executed after set_mode failure:\n%s", promptsRaw)
		}
		if _, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, PermissionMode: config.PermissionModeAsk}, SessionID: res1.SessionID, Prompt: "ask_after_drop"}); err != nil {
			t.Fatalf("ask turn after drop failed: %v", err)
		}
		pidsRaw, _ := os.ReadFile(pidLog)
		if pids := strings.Split(strings.TrimSpace(string(pidsRaw)), "\n"); len(pids) != 2 || pids[0] == pids[1] {
			t.Fatalf("expected pooled proc dropped on set_mode error (2 distinct PIDs), got:\n%s", pidsRaw)
		}
	})
}
func TestACPSessionResumeErrorsVsUnsupportedFallback(t *testing.T) {
	t.Parallel()
	if acpControlRPCTimeout < 15*time.Second {
		t.Fatalf("acpControlRPCTimeout = %v, want >= 15s", acpControlRPCTimeout)
	}
	cases := []struct {
		name,
		resumeErr string
		wantFallback,
		wantFatal bool
		wantErrKind ErrorKind
	}{{name: "missing session fails explicitly without session/new fallback", resumeErr: `{"code":-32000,"message":"session not found"}`, wantFallback: false, wantFatal: true}, {name: "invalid session params fails explicitly without session/new fallback", resumeErr: `{"code":-32602,"message":"invalid sessionId"}`, wantFallback: false, wantFatal: true}, {name: "method not found (-32601) returns SessionResumeUnavailable without session/new fallback", resumeErr: `{"code":-32601,"message":"Method not found"}`, wantFallback: false, wantFatal: true}, {name: "unsupported capability message returns SessionResumeUnavailable without session/new fallback", resumeErr: `{"code":-32000,"message":"session/resume is not supported"}`, wantFallback: false, wantFatal: true}, {name: "auth error does not fall back and does not wrap as failed to resume", resumeErr: `{"code":-32000,"message":"HTTP 401 unauthorized"}`, wantFallback: false, wantFatal: false, wantErrKind: ErrorKindAuthRequired}, {name: "transient 502 error does not fall back and does not wrap as failed to resume", resumeErr: `{"code":-32000,"message":"HTTP 502 Bad Gateway"}`, wantFallback: false, wantFatal: false, wantErrKind: ErrorKindTransient}, {name: "transient connection reset does not fall back and does not wrap as failed to resume", resumeErr: `{"code":-32000,"message":"read tcp: connection reset by peer"}`, wantFallback: false, wantFatal: false, wantErrKind: ErrorKindTransient}}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			acquireShellSlot(t)
			dir := t.TempDir()
			logFile := filepath.Join(dir, "acp-resume.log")
			script := filepath.Join(dir, "mock-acp-resume")
			body := `#!/bin/sh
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
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"fresh-acp-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
			if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
			h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_RESUME_TEST"})
			defer h.Close()
			res, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir}, SessionID: "stale-sess-42", Prompt: "hello"})
			rawLog, _ := os.ReadFile(logFile)
			logStr := string(rawLog)
			if tc.wantFallback {
				if err != nil {
					t.Fatalf("expected fallback to session/new to succeed, got err=%v", err)
				}
				if res.SessionID != "fresh-acp-1" || !strings.Contains(logStr, "NEW") {
					t.Fatalf("expected session/new fallback, res=%+v log:\n%s", res, logStr)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected session/resume error, got nil (res=%+v log=%s)", res, logStr)
			}
			if strings.Contains(logStr, "NEW") {
				t.Fatalf("session/resume failure must NOT silently fall back to session/new, log:\n%s", logStr)
			}
			if tc.wantFatal {
				if !strings.Contains(err.Error(), `failed to resume session "stale-sess-42"`) {
					t.Fatalf("expected explicit failed to resume error, got %v", err)
				}
			} else if strings.Contains(err.Error(), "failed to resume") {
				t.Fatalf("auth/transient error must not wrap with failed to resume, got %v", err)
			}
			if tc.wantErrKind != "" {
				classified := ClassifyError(err, "")
				if classified.Kind != tc.wantErrKind {
					t.Fatalf("ClassifyError(%v).Kind = %q, want %q", err, classified.Kind, tc.wantErrKind)
				}
				if tc.wantErrKind == ErrorKindTransient && !classified.IsTransientRetryable() {
					t.Fatalf("expected transient resume error to be retryable: %+v", classified)
				}
			}
		})
	}
}
func TestWithTurnTimeoutAndPoolEnvDigest(t *testing.T) {
	t.Parallel()
	ctxQ, cancelQ := withTurnTimeout(context.Background(), 300, RunOptions{
		Bot:        config.BotConfig{PermissionMode: config.PermissionModeAuto},
		OnQuestion: func(context.Context, QuestionRequest) (QuestionResponse, error) { return QuestionResponse{}, nil },
	})
	defer cancelQ()
	if dl, ok := ctxQ.Deadline(); !ok || time.Until(dl) < 890*time.Second {
		t.Fatalf("OnQuestion deadline too short: ok=%v remaining=%v", ok, time.Until(dl))
	}
	ctxP, cancelP := withTurnTimeout(context.Background(), 300, RunOptions{
		Bot:          config.BotConfig{PermissionMode: config.PermissionModeAsk},
		OnPermission: func(context.Context, PermissionRequest) (PermissionResponse, error) { return PermissionResponse{}, nil },
	})
	defer cancelP()
	if dl, ok := ctxP.Deadline(); !ok || time.Until(dl) < 890*time.Second {
		t.Fatalf("OnPermission ask deadline too short: ok=%v remaining=%v", ok, time.Until(dl))
	}
	ctxAuto, cancelAuto := withTurnTimeout(context.Background(), 300, RunOptions{
		Bot:          config.BotConfig{PermissionMode: config.PermissionModeAuto},
		OnPermission: func(context.Context, PermissionRequest) (PermissionResponse, error) { return PermissionResponse{}, nil },
	})
	defer cancelAuto()
	if dl, ok := ctxAuto.Deadline(); !ok || time.Until(dl) > 305*time.Second {
		t.Fatalf("auto mode without OnQuestion should not extend 300s timeout: ok=%v remaining=%v", ok, time.Until(dl))
	}
	ctxBig, cancelBig := withTurnTimeout(context.Background(), 1200, RunOptions{
		OnQuestion: func(context.Context, QuestionRequest) (QuestionResponse, error) { return QuestionResponse{}, nil },
	})
	defer cancelBig()
	if dl, ok := ctxBig.Deadline(); !ok || time.Until(dl) < 1190*time.Second {
		t.Fatalf("larger timeout 1200s must not be shrunk: ok=%v remaining=%v", ok, time.Until(dl))
	}
	base := RunOptions{Bot: config.BotConfig{Env: map[string]string{"FOO": "1", "BAR": "2"}}, ExtraEnv: map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-1", "AGENT_BROWSER_SESSION": "bot-a"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1", "PEBBLE_MCP_ROLE": "default"}}
	sameHop := base
	if sameHop.ExtraEnv = map[string]string{"PEBBLE_HOP": "3", "PEBBLE_API_TOKEN": "tok-1", "AGENT_BROWSER_SESSION": "bot-a"}; poolEnvDigest(base) != poolEnvDigest(sameHop) {
		t.Fatal("poolEnvDigest must ignore transient PEBBLE_HOP changes")
	}
	diffToken := base
	if diffToken.MCPEnv = map[string]string{"PEBBLE_API_TOKEN": "tok-2", "PEBBLE_MCP_ROLE": "default"}; poolEnvDigest(base) == poolEnvDigest(diffToken) {
		t.Fatal("poolEnvDigest must change when MCPEnv PEBBLE_API_TOKEN rotates")
	}
	diffRole := base
	if diffRole.MCPEnv = map[string]string{"PEBBLE_API_TOKEN": "tok-1", "PEBBLE_MCP_ROLE": "worker"}; poolEnvDigest(base) == poolEnvDigest(diffRole) {
		t.Fatal("poolEnvDigest must change when PEBBLE_MCP_ROLE changes")
	}
	diffBrowser := base
	if diffBrowser.ExtraEnv = map[string]string{"PEBBLE_HOP": "0", "PEBBLE_API_TOKEN": "tok-1", "AGENT_BROWSER_SESSION": "bot-b"}; poolEnvDigest(base) == poolEnvDigest(diffBrowser) {
		t.Fatal("poolEnvDigest must change when AGENT_BROWSER_* changes")
	}
	diffBotEnv := base
	if diffBotEnv.Bot.Env = map[string]string{"FOO": "9", "BAR": "2"}; poolEnvDigest(base) == poolEnvDigest(diffBotEnv) {
		t.Fatal("poolEnvDigest must change when Bot.Env changes")
	}
}
func TestACPTurnAccumulatorThoughtAndPlan(t *testing.T) {
	t.Parallel()
	var texts, thoughts []string
	var plans []PlanProgress
	acc := &acpTurnAccumulator{
		opts: RunOptions{
			OnText:    func(c string) { texts = append(texts, c) },
			OnThought: func(c string) { thoughts = append(thoughts, c) },
			OnPlan:    func(p PlanProgress) { plans = append(plans, p) },
		},
	}
	acc.applyUpdate(acpSessionUpdate{SessionUpdate: "agent_thought_chunk", Content: json.RawMessage(`{"type":"text","text":"Checking catalog registry."}`)})
	acc.applyUpdate(acpSessionUpdate{SessionUpdate: "plan", Entries: []acpPlanEntry{{Content: "Inspect catalog", Status: "completed"}, {Content: "Register module", Status: "in_progress"}, {Content: "Rebuild index", Status: "pending"}}})
	acc.applyUpdate(acpSessionUpdate{SessionUpdate: "agent_message_chunk", Content: json.RawMessage(`{"type":"text","text":"All done."}`)})
	if acc.text() != "All done." {
		t.Fatalf("acc.text() = %q, want %q (thoughts must not pollute text)", acc.text(), "All done.")
	}
	if len(thoughts) != 1 || thoughts[0] != "Checking catalog registry." {
		t.Fatalf("thoughts = %+v, want [Checking catalog registry.]", thoughts)
	}
	if len(plans) != 1 || plans[0].Done != 1 || plans[0].Total != 3 || plans[0].Current != "Register module" {
		t.Fatalf("plans = %+v, want Done=1 Total=3 Current=Register module", plans)
	}
}
func TestACPHarnessTurn1InstructionsAndIsolation(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	platPath := filepath.Join(dir, "PEBBLE.md")
	if err := os.WriteFile(platPath, []byte("# Main Platform Guide\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	promptLog := filepath.Join(dir, "prompts.log")
	script := filepath.Join(dir, "mock-acp-inst")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-inst-1"}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-inst-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '%s\n' "$line" >> "` + promptLog + `"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_INST_TEST"})
	defer h.Close()
	bot := config.BotConfig{ID: "b-inst", Workspace: dir}
	res1, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "worker turn 1", SystemPromptAppend: "# Pebble Sub-bot Worker Guide", PlatformInstructionsPath: platPath})
	if err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "worker turn 2", SystemPromptAppend: "# Pebble Sub-bot Worker Guide", PlatformInstructionsPath: platPath}); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "main turn 1", PlatformInstructionsPath: platPath}); err != nil {
		t.Fatalf("main turn 1: %v", err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "text only", TextOnly: true, SystemPromptAppend: "MUST_NOT_INJECT", PlatformInstructionsPath: platPath}); err != nil {
		t.Fatalf("text only: %v", err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "cu task", Ephemeral: true, PlatformInstructionsPath: platPath, MCPEnv: map[string]string{"PEBBLE_MCP_ROLE": "computer_use"}}); err != nil {
		t.Fatalf("computer_use: %v", err)
	}
	raw, err := os.ReadFile(promptLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 session/prompt calls, got %d:\n%s", len(lines), raw)
	}
	if !strings.Contains(lines[0], "[Pebble Platform Instructions]") || !strings.Contains(lines[0], "# Pebble Sub-bot Worker Guide") || strings.Contains(lines[0], "Main Platform Guide") {
		t.Fatalf("turn 1 should inject SystemPromptAppend only:\n%s", lines[0])
	}
	if strings.Contains(lines[1], "[Pebble Platform Instructions]") {
		t.Fatalf("turn 2 duplicated instructions:\n%s", lines[1])
	}
	if !strings.Contains(lines[2], "[Pebble Platform Instructions]") || !strings.Contains(lines[2], "# Main Platform Guide") {
		t.Fatalf("main turn 1 missing PlatformInstructionsPath fallback:\n%s", lines[2])
	}
	if strings.Contains(lines[3], "MUST_NOT_INJECT") || strings.Contains(lines[3], "Main Platform Guide") {
		t.Fatalf("TextOnly turn leaked instructions:\n%s", lines[3])
	}
	if strings.Contains(lines[4], "Main Platform Guide") {
		t.Fatalf("computer_use turn leaked PlatformInstructionsPath:\n%s", lines[4])
	}
}
func TestACPHarnessBestEffortModelSwitching(t *testing.T) {
	t.Parallel()
	t.Run("uses session/set_model when models advertised and caches applied model", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		rpcLog := filepath.Join(dir, "rpc.log")
		script := filepath.Join(dir, "mock-acp-models")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-m1","models":{"currentModelId":"deepseek-v3","availableModels":[{"modelId":"deepseek-v3"},{"modelId":"deepseek-r1"}]}}}\n' "$id"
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
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_M1_TEST"})
		defer h.Close()
		res1, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, Model: "deepseek-r1"}, Prompt: "turn 1"})
		if err != nil {
			t.Fatalf("turn 1: %v", err)
		}
		if res1.Model != "deepseek-r1" {
			t.Fatalf("res1.Model = %q, want deepseek-r1", res1.Model)
		}
		if _, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, Model: "deepseek-r1"}, SessionID: res1.SessionID, Prompt: "turn 2"}); err != nil {
			t.Fatalf("turn 2: %v", err)
		}
		res3, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, Model: "deepseek-v3"}, SessionID: res1.SessionID, Prompt: "turn 3"})
		if err != nil {
			t.Fatalf("turn 3: %v", err)
		}
		if res3.Model != "deepseek-v3" {
			t.Fatalf("res3.Model = %q, want deepseek-v3", res3.Model)
		}
		raw, _ := os.ReadFile(rpcLog)
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) != 2 {
			t.Fatalf("expected exactly 2 set_model calls (r1 then v3), got %d:\n%s", len(lines), raw)
		}
		if !strings.Contains(lines[0], `"modelId":"deepseek-r1"`) || !strings.Contains(lines[1], `"modelId":"deepseek-v3"`) {
			t.Fatalf("unexpected set_model sequence:\n%s", raw)
		}
	})
	t.Run("uses session/set_config_option when configOptions advertises model", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		rpcLog := filepath.Join(dir, "rpc.log")
		script := filepath.Join(dir, "mock-acp-cfgopt")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-c1","configOptions":[{"id":"model","category":"model","currentValue":"auto"}]}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      printf 'SET_CFG:%s\n' "$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"cfg-ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		h := NewACPHarness(ACPOptions{Kind: "qoder", Label: "Qoder", Binaries: []string{script}, EnvPrefix: "QD_CFG_TEST"})
		defer h.Close()
		res, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, Model: "qwen3-coder-plus"}, Prompt: "hi"})
		if err != nil {
			t.Fatalf("RunTurn failed: %v", err)
		}
		if res.Text != "cfg-ok" || res.Model != "qwen3-coder-plus" {
			t.Fatalf("unexpected result: %+v", res)
		}
		if raw, _ := os.ReadFile(rpcLog); !strings.Contains(string(raw), `"configId":"model"`) || !strings.Contains(string(raw), `"value":"qwen3-coder-plus"`) {
			t.Fatalf("expected set_config_option for model, got:\n%s", raw)
		}
	})
	t.Run("fails open gracefully when model selection is unadvertised or rejected", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		rpcLog := filepath.Join(dir, "rpc-failopen.log")
		scriptUnadv := filepath.Join(dir, "mock-acp-unadv")
		bodyUnadv := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-u1"}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*|*'"method":"session/set_config_option"'*)
      printf 'UNEXPECTED:%s\n' "$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"Method not found"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"unadv-ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		if err := os.WriteFile(scriptUnadv, []byte(bodyUnadv), 0o755); err != nil {
			t.Fatal(err)
		}
		h1 := NewACPHarness(ACPOptions{Kind: "grok", Label: "Grok", Binaries: []string{scriptUnadv}, EnvPrefix: "GK_UNADV_TEST"})
		defer h1.Close()
		res1, err := h1.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, Model: "grok-4"}, Prompt: "hi"})
		if err != nil || res1.Text != "unadv-ok" {
			t.Fatalf("unadvertised model turn failed: res=%+v err=%v", res1, err)
		}
		if raw, _ := os.ReadFile(rpcLog); strings.Contains(string(raw), "UNEXPECTED:") {
			t.Fatalf("must not call set_model/set_config_option when unadvertised:\n%s", raw)
		}
		scriptErr := filepath.Join(dir, "mock-acp-merr")
		bodyErr := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-e1","models":{"currentModelId":"default-m"}}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"Method not found"}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"Method not found"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"fallback-ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		if err := os.WriteFile(scriptErr, []byte(bodyErr), 0o755); err != nil {
			t.Fatal(err)
		}
		h2 := NewACPHarness(ACPOptions{Kind: "trae", Label: "Trae", Binaries: []string{scriptErr}, EnvPrefix: "TR_ERR_TEST"})
		defer h2.Close()
		res2, err := h2.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b2", Workspace: dir, Model: "custom-model"}, Prompt: "hi"})
		if err != nil || res2.Text != "fallback-ok" {
			t.Fatalf("rejected set_model must fail open gracefully, got res=%+v err=%v", res2, err)
		}
		if res2.Model != "default-m" {
			t.Fatalf("expected res2.Model to retain server currentModelId=default-m, got %q", res2.Model)
		}
	})
	t.Run("stops with error on explicit model rejection without silent fallback", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		rpcLog := filepath.Join(dir, "rpc-reject.log")
		scriptReject := filepath.Join(dir, "mock-acp-reject")
		bodyReject := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-r1","models":{"currentModelId":"default-m"}}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"unknown model id"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf 'PROMPT_SHOULD_NOT_RUN\n' >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		if err := os.WriteFile(scriptReject, []byte(bodyReject), 0o755); err != nil {
			t.Fatal(err)
		}
		h3 := NewACPHarness(ACPOptions{Kind: "trae", Label: "Trae", Binaries: []string{scriptReject}, EnvPrefix: "TR_REJ_TEST"})
		defer h3.Close()
		if _, err := h3.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b3", Workspace: dir, Model: "nonexistent-model"}, Prompt: "hi"}); err == nil || !strings.Contains(err.Error(), "unknown model id") {
			t.Fatalf("expected explicit model rejection error, got %v", err)
		}
		if raw, _ := os.ReadFile(rpcLog); strings.Contains(string(raw), "PROMPT_SHOULD_NOT_RUN") {
			t.Fatalf("must not silently fall back and execute prompt after explicit model rejection")
		}
	})
}
func TestACPSessionOpenTimeoutAndDiagnostics(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	if acpSessionOpenTimeout < 60*time.Second {
		t.Fatalf("acpSessionOpenTimeout = %v, want >= 60s", acpSessionOpenTimeout)
	}
	if acpControlRPCTimeout < 30*time.Second {
		t.Fatalf("acpControlRPCTimeout = %v, want >= 30s", acpControlRPCTimeout)
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "mock-acp-slow-new")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf 'mcp startup slow\n' >&2
      sleep 5
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(script)
	lp, err := startLineProc(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer lp.kill()
	c := newACPClient(lp, dir, "agy acp", nil)
	c.sessionOpenTimeout = 5 * time.Second
	if err := c.initialize(context.Background()); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	c.sessionOpenTimeout = 200 * time.Millisecond
	if _, err = c.openSession(context.Background(), dir, RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir}, Ephemeral: true}, true, "agy-acp", nil); err == nil {
		t.Fatal("expected session/new timeout error, got nil")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected wrapped context.DeadlineExceeded, got %v", err)
	}
	if !strings.Contains(err.Error(), "agy acp session/new timed out") || !strings.Contains(err.Error(), "mcp startup slow") {
		t.Fatalf("expected method and stderr diagnostic in timeout error, got %q", err.Error())
	}
	if got := ClassifyError(err, "").Kind; got != ErrorKindTimeout {
		t.Fatalf("ClassifyError kind = %q, want %q", got, ErrorKindTimeout)
	}
}

func TestACPBooleanConfigOptionsAndSetPayload(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)

	rawOpts := []byte(`[
		{"id":"thinking","name":"Extended Thinking","type":"boolean","currentValue":false},
		{"id":"effort","name":"Effort","category":"thought_level","currentValue":"medium","options":[{"value":"low","name":"Low"},{"value":"medium","name":"Medium"},{"value":"high","name":"High"}]},
		{"id":"model","category":"model","currentValue":"deepseek-v4-pro","options":[{"value":"deepseek-v4-pro","name":"DeepSeek V4 Pro"}]}
	]`)
	var parsed []acpConfigOptionEntry
	if err := json.Unmarshal(rawOpts, &parsed); err != nil {
		t.Fatalf("unmarshal configOptions: %v", err)
	}
	if got := parsed[0].CurrentValueString(); got != "false" {
		t.Fatalf("boolean currentValue = %q, want %q", got, "false")
	}
	if got := parsed[1].CurrentValueString(); got != "medium" {
		t.Fatalf("string currentValue = %q, want %q", got, "medium")
	}

	descs, thoughtID := extractACPOptionDescriptors(parsed)
	if thoughtID != "thinking" {
		t.Fatalf("thoughtID = %q, want %q", thoughtID, "thinking")
	}
	if len(descs) != 2 {
		t.Fatalf("len(descs) = %d, want 2 (%+v)", len(descs), descs)
	}
	if descs[0].ID != "thinking" || descs[0].Kind != ModelOptionKindBoolean || descs[0].DefaultValue != "false" {
		t.Fatalf("unexpected boolean descriptor: %+v", descs[0])
	}
	if descs[1].ID != "effort" || descs[1].Kind != ModelOptionKindSelect || len(descs[1].Options) != 3 {
		t.Fatalf("unexpected select descriptor: %+v", descs[1])
	}

	dir := t.TempDir()
	rpcLog := filepath.Join(dir, "rpc.log")
	script := filepath.Join(dir, "mock-acp-bool-cfg")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"s-bool","configOptions":[{"id":"thinking","name":"Extended Thinking","type":"boolean","currentValue":false},{"id":"effort","name":"Effort","category":"thought_level","currentValue":"medium","options":[{"value":"low","name":"Low"},{"value":"medium","name":"Medium"},{"value":"high","name":"High"}]}]}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      printf '%s\n' "$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_BOOL_TEST"})
	defer h.Close()

	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:        "b-bool",
			Workspace: dir,
			ModelOptions: map[string]string{
				"thinking": "true",
				"effort":   "high",
			},
		},
		Prompt: "hello",
	})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if res.Text != "ok" {
		t.Fatalf("Text = %q, want %q", res.Text, "ok")
	}

	rawLog, err := os.ReadFile(rpcLog)
	if err != nil {
		t.Fatalf("read rpcLog: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawLog)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 set_config_option calls, got %d:\n%s", len(lines), string(rawLog))
	}
	var sawBool, sawSelect bool
	for _, ln := range lines {
		var req struct {
			Params map[string]any `json:"params"`
		}
		if err := json.Unmarshal([]byte(ln), &req); err != nil {
			t.Fatalf("unmarshal rpc line %q: %v", ln, err)
		}
		switch req.Params["configId"] {
		case "thinking":
			sawBool = true
			if req.Params["type"] != "boolean" {
				t.Fatalf("boolean config option missing type=boolean: %#v", req.Params)
			}
			val, ok := req.Params["value"].(bool)
			if !ok || !val {
				t.Fatalf("boolean config option value = %#v (%T), want bool true", req.Params["value"], req.Params["value"])
			}
		case "effort":
			sawSelect = true
			if _, hasType := req.Params["type"]; hasType {
				t.Fatalf("select config option must not send type field: %#v", req.Params)
			}
			if val, ok := req.Params["value"].(string); !ok || val != "high" {
				t.Fatalf("select config option value = %#v (%T), want string high", req.Params["value"], req.Params["value"])
			}
		}
	}
	if !sawBool || !sawSelect {
		t.Fatalf("missing expected set_config_option calls: sawBool=%v sawSelect=%v", sawBool, sawSelect)
	}
}

func TestACPInitializeClientCapabilities(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		params map[string]any
	}{
		{"v2", acpInitializeParams()},
		{"v1", acpInitializeParamsV1()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caps, ok := tc.params["clientCapabilities"].(map[string]any)
			if !ok {
				t.Fatalf("missing clientCapabilities map in %s params: %#v", tc.name, tc.params)
			}
			fsCaps, _ := caps["fs"].(map[string]any)
			if fsCaps["readTextFile"] != true || fsCaps["writeTextFile"] != true {
				t.Fatalf("unexpected fs capabilities: %#v", fsCaps)
			}
			elicit, _ := caps["elicitation"].(map[string]any)
			if _, ok := elicit["form"].(map[string]any); !ok {
				t.Fatalf("missing elicitation.form capability: %#v", elicit)
			}
			sess, _ := caps["session"].(map[string]any)
			cfgOpts, _ := sess["configOptions"].(map[string]any)
			if cfgOpts["boolean"] != true {
				t.Fatalf("missing session.configOptions.boolean capability: %#v", sess)
			}
		})
	}
}

func TestPickACPCopilotModes(t *testing.T) {
	t.Parallel()
	for _, m := range []string{"autopilot", "#autopilot", "AUTOPILOT", "#AutoPilot"} {
		if !isACPBypassMode(m) {
			t.Fatalf("isACPBypassMode(%q) = false, want true", m)
		}
	}
	for _, m := range []string{"agent", "#agent", "#plan", "plan"} {
		if isACPBypassMode(m) {
			t.Fatalf("isACPBypassMode(%q) = true, want false", m)
		}
	}
	hashModes := map[string]bool{"#autopilot": true, "#agent": true, "#plan": true}
	if got := pickACPMode(hashModes, config.PermissionModeAuto); got != "#autopilot" {
		t.Fatalf("pickACPMode(Auto) = %q, want #autopilot", got)
	}
	if got := pickACPMode(hashModes, config.PermissionModeAsk); got != "#agent" {
		t.Fatalf("pickACPMode(Ask) = %q, want #agent", got)
	}
	if got := pickACPMode(hashModes, config.PermissionModePlan); got != "#plan" {
		t.Fatalf("pickACPMode(Plan) = %q, want #plan", got)
	}
	plainModes := map[string]bool{"autopilot": true, "agent": true, "plan": true}
	if got := pickACPMode(plainModes, config.PermissionModeAuto); got != "autopilot" {
		t.Fatalf("pickACPMode(Auto) = %q, want autopilot", got)
	}
	if got := pickACPMode(plainModes, config.PermissionModeAsk); got != "agent" {
		t.Fatalf("pickACPMode(Ask) = %q, want agent", got)
	}
}

func TestACPToolDisplayNameFieldFallback(t *testing.T) {
	t.Parallel()
	var u acpSessionUpdate
	if err := json.Unmarshal([]byte(`{"sessionUpdate":"tool_call","toolCallId":"tc-1","name":"read_file","kind":"read"}`), &u); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := u.toolDisplayName(); got != "read_file" {
		t.Fatalf("toolDisplayName() = %q, want read_file", got)
	}
	u.Title = "Read main.go"
	if got := u.toolDisplayName(); got != "Read main.go" {
		t.Fatalf("toolDisplayName() with Title = %q, want Read main.go", got)
	}
	u.Title, u.Name, u.ToolName = "", "", "legacy_tool"
	if got := u.toolDisplayName(); got != "legacy_tool" {
		t.Fatalf("toolDisplayName() with ToolName = %q, want legacy_tool", got)
	}
	u.Title = "python3 - <<'EOF'\n" + strings.Repeat("print('hello world')\n", 40) + "EOF"
	gotLong := u.toolDisplayName()
	if n := len([]rune(gotLong)); n != acpToolDisplayNameMaxRunes {
		t.Fatalf("toolDisplayName() long title rune count = %d, want %d (%q)", n, acpToolDisplayNameMaxRunes, gotLong)
	}
	if !strings.HasSuffix(gotLong, "…") {
		t.Fatalf("toolDisplayName() long title missing ellipsis: %q", gotLong)
	}
}

func TestACPRPCErrorDataDetails(t *testing.T) {
	t.Parallel()
	var msg rpcMessage
	raw := []byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"Invalid params","data":{"details":"config option requires boolean value"}}}`)
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if msg.Error == nil || len(msg.Error.Data) == 0 {
		t.Fatalf("expected error.data to be decoded, got %+v", msg.Error)
	}
	rpcErr := &acpRPCError{prefix: "acp", method: "session/set_config_option", code: msg.Error.Code, message: msg.Error.Message, data: msg.Error.Data}
	if got := rpcErr.Error(); !strings.Contains(got, "Invalid params") || !strings.Contains(got, "config option requires boolean value") {
		t.Fatalf("acpRPCError.Error() = %q, want details included", got)
	}
	compactErr := &acpRPCError{prefix: "acp", method: "session/prompt", code: -32000, message: "Upstream failure", data: json.RawMessage(`{"status":503,"retryAfter":2}`)}
	if got := compactErr.Error(); !strings.Contains(got, `"status":503`) {
		t.Fatalf("acpRPCError.Error() = %q, want compact data snippet", got)
	}
}

func TestACPInitializeMetaFallback(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)

	initRaw := json.RawMessage(`{
		"protocolVersion": 1,
		"_meta": {
			"modelState": {
				"currentModelId": "grok-4.7",
				"availableModels": [
					{"modelId": "grok-4.7"},
					"grok-4.6"
				]
			},
			"availableCommands": [
				{"name": "compact", "description": "Compact context"}
			]
		}
	}`)
	caps := parseACPInitializeResult(initRaw)
	if caps.InitCurrentModel != "grok-4.7" {
		t.Fatalf("InitCurrentModel = %q, want grok-4.7", caps.InitCurrentModel)
	}
	if len(caps.InitAvailableModels) != 2 || caps.InitAvailableModels[0] != "grok-4.7" || caps.InitAvailableModels[1] != "grok-4.6" {
		t.Fatalf("InitAvailableModels = %#v, want [grok-4.7 grok-4.6]", caps.InitAvailableModels)
	}
	if len(caps.InitAvailableCommands) != 1 || caps.InitAvailableCommands[0].Name != "compact" {
		t.Fatalf("InitAvailableCommands = %#v, want [compact]", caps.InitAvailableCommands)
	}

	dir := t.TempDir()
	rpcLog := filepath.Join(dir, "rpc.log")
	script := filepath.Join(dir, "mock-acp-meta-init")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"_meta":{"modelState":{"currentModelId":"grok-4.7","availableModels":["grok-4.7","grok-4.6"]},"availableCommands":[{"name":"meta-cmd","description":"From initialize._meta"}]}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"s-meta"}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      printf '%s\n' "$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"meta-ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewACPHarness(ACPOptions{Kind: "grok", Label: "Grok", Binaries: []string{script}, EnvPrefix: "GROK_META_TEST"})
	defer h.Close()

	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "b-meta", Workspace: dir, Model: "grok-4.6"},
		Prompt: "hi",
	})
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if res.Text != "meta-ok" {
		t.Fatalf("Text = %q, want meta-ok", res.Text)
	}
	rawLog, err := os.ReadFile(rpcLog)
	if err != nil {
		t.Fatalf("read rpcLog: %v", err)
	}
	if !strings.Contains(string(rawLog), `"modelId":"grok-4.6"`) {
		t.Fatalf("expected session/set_model for grok-4.6 using initialize._meta.modelState, got:\n%s", string(rawLog))
	}
	cmds, err := h.ListCommands(context.Background(), config.BotConfig{ID: "b-meta", Workspace: dir})
	if err != nil {
		t.Fatalf("ListCommands: %v", err)
	}
	foundMetaCmd := false
	for _, c := range cmds {
		if c.Name == "meta-cmd" {
			foundMetaCmd = true
			break
		}
	}
	if !foundMetaCmd {
		t.Fatalf("expected meta-cmd from initialize._meta.availableCommands in %+v", cmds)
	}
}

func TestACPPerHarnessConfigs(t *testing.T) {
	t.Parallel()
	qoder := NewQoderHarness()
	if strings.Join(qoder.opts.Args, " ") != "--acp" {
		t.Fatalf("qoder args = %v, want [--acp]", qoder.opts.Args)
	}
	if strings.Join(qoder.opts.Binaries, ",") != "qodercli,qoderclicn,qoder,qodercn" {
		t.Fatalf("qoder binaries = %v, want [qodercli qoderclicn qoder qodercn]", qoder.opts.Binaries)
	}

	minimax := NewMinimaxHarness()
	if strings.Join(minimax.opts.Binaries, ",") != "mcode,minimax-code,minimax" {
		t.Fatalf("minimax binaries = %v, want [mcode minimax-code minimax]", minimax.opts.Binaries)
	}
	if strings.Join(minimax.opts.DefaultModels, ",") != "MiniMax-M4,MiniMax-M3,MiniMax-M2.7,MiniMax-M2.5,MiniMax-M2.5-highspeed" {
		t.Fatalf("minimax models = %v", minimax.opts.DefaultModels)
	}

	kimi := NewKimiHarness()
	if strings.Join(kimi.opts.DefaultModels, ",") != "kimi-k3.1-pro,k3.2-flash,kimi-k2.7-code,kimi-for-coding" {
		t.Fatalf("kimi models = %v", kimi.opts.DefaultModels)
	}

	grok := NewGrokHarness()
	if strings.Join(grok.opts.DefaultModels, ",") != "grok-4.7,grok-4.6,grok-4.5" {
		t.Fatalf("grok models = %v", grok.opts.DefaultModels)
	}

	codebuddy := NewCodeBuddyHarness()
	if strings.Join(codebuddy.opts.Binaries, ",") != "codebuddy,cbc" {
		t.Fatalf("codebuddy binaries = %v, want [codebuddy cbc]", codebuddy.opts.Binaries)
	}
	if strings.Join(codebuddy.opts.DefaultModels, ",") != "deepseek-v4-pro,deepseek-v4-flash,hunyuan-turbos" {
		t.Fatalf("codebuddy models = %v", codebuddy.opts.DefaultModels)
	}

	copilot := NewCopilotHarness()
	if strings.Join(copilot.opts.DefaultModels, ",") != "claude-sonnet-5.6,gpt-6.3-astra,gpt-6.2-sol,gemini-helium" {
		t.Fatalf("copilot models = %v", copilot.opts.DefaultModels)
	}

	qwen := NewQwenHarness()
	if strings.Join(qwen.opts.DefaultModels, ",") != "qwen4-max,qwen3-coder-plus,qwen3-coder-flash" {
		t.Fatalf("qwen models = %v", qwen.opts.DefaultModels)
	}
}

func TestACPHarnessModelResolutionSplitAndCatalogFallback(t *testing.T) {
	t.Parallel()
	t.Run("resolves display name and falls back to advertised session default for unavailable model", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		rpcLog := filepath.Join(dir, "rpc.log")
		script := filepath.Join(dir, "mock-acp-res")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-res-1","models":{"currentModelId":"deepseek-v3","availableModels":[{"modelId":"deepseek-v3","name":"DeepSeek V3"},{"modelId":"deepseek-r1","name":"DeepSeek R1"}]}}}\n' "$id"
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
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		h := NewACPHarness(ACPOptions{Kind: "qwen", Label: "Qwen", Binaries: []string{script}, EnvPrefix: "QW_RES_TEST"})
		defer h.Close()

		// 1. Display name matches canonical modelId.
		res1, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, Model: "DeepSeek R1"}, Prompt: "t1"})
		if err != nil {
			t.Fatalf("turn 1 failed: %v", err)
		}
		if res1.Model != "deepseek-r1" {
			t.Fatalf("res1.Model = %q, want deepseek-r1", res1.Model)
		}

		// 2. Stale/cross-node model absent from advertised availableModels keeps active model.
		res2, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: dir, Model: "stale-other-node-model"}, SessionID: res1.SessionID, Prompt: "t2"})
		if err != nil {
			t.Fatalf("turn 2 failed: %v", err)
		}
		if res2.Model != "deepseek-r1" {
			t.Fatalf("res2.Model = %q, want deepseek-r1", res2.Model)
		}
		raw, _ := os.ReadFile(rpcLog)
		if strings.Contains(string(raw), "stale-other-node-model") {
			t.Fatalf("must not send unadvertised model to set_model:\n%s", raw)
		}
		if !strings.Contains(string(raw), `"modelId":"deepseek-r1"`) {
			t.Fatalf("expected canonical modelId deepseek-r1 in set_model:\n%s", raw)
		}
	})
}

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

func TestACPInitializeCapabilitiesAndSessionLoadFallback(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	rpcLog := filepath.Join(dir, "acp-load.log")
	script := filepath.Join(dir, "mock-acp-load")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true,"audio":true,"embeddedContext":true},"sessionCapabilities":{"close":{}}}}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      echo "RESUME" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"Method not found"}}\n' "$id"
      ;;
    *'"method":"session/load"'*)
      sid=$(printf '%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p')
      echo "LOAD:$sid" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"OLD_HISTORY_MUST_NOT_LEAK"}}}}\n' "$sid"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"loaded-cmd","description":"Loaded command"}]}}}\n' "$sid"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"%s","modes":{"currentModeId":"default","availableModes":[{"id":"default"},{"id":"bypassPermissions"}]}}}\n' "$id" "$sid"
      ;;
    *'"method":"session/new"'*)
      echo "NEW" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"unexpected-new"}}\n' "$id"
      ;;
    *'"method":"session/set_mode"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"fresh reply"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
    *'"method":"session/close"'*)
      sid=$(printf '%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p')
      echo "CLOSE:$sid" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewACPHarness(ACPOptions{
		Kind:      "codebuddy",
		Label:     "CodeBuddy",
		Binaries:  []string{script},
		EnvPrefix: "CB_LOAD_TEST",
	})
	defer h.Close()

	bot := config.BotConfig{ID: "b-load", Workspace: dir}
	var streamed strings.Builder
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       bot,
		SessionID: "existing-ses-9",
		Prompt:    "continue",
		OnText:    func(chunk string) { streamed.WriteString(chunk) },
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.SessionID != "existing-ses-9" {
		t.Fatalf("SessionID = %q, want existing-ses-9", res.SessionID)
	}
	if res.Text != "fresh reply" || streamed.String() != "fresh reply" {
		t.Fatalf("historical chunks leaked or reply mismatch: res.Text=%q streamed=%q", res.Text, streamed.String())
	}

	cmds, err := h.ListCommands(context.Background(), bot)
	if err != nil {
		t.Fatalf("ListCommands failed: %v", err)
	}
	assertHasCommand(t, cmds, "loaded-cmd")

	if err := h.CleanupSession(context.Background(), res.SessionID); err != nil {
		t.Fatalf("CleanupSession failed: %v", err)
	}

	rawLog, _ := os.ReadFile(rpcLog)
	logStr := string(rawLog)
	if !strings.Contains(logStr, "LOAD:existing-ses-9") {
		t.Fatalf("expected session/load fallback, got:\n%s", logStr)
	}
	if strings.Contains(logStr, "NEW") {
		t.Fatalf("must not call session/new when session/load succeeded:\n%s", logStr)
	}
	if !strings.Contains(logStr, "CLOSE:existing-ses-9") {
		t.Fatalf("expected CleanupSession to invoke session/close, got:\n%s", logStr)
	}
}

func TestACPLiveStateSyncCostAndAgentPassthrough(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	rpcLog := filepath.Join(dir, "acp-state.log")
	pidLog := filepath.Join(dir, "acp-pids.log")
	script := filepath.Join(dir, "mock-acp-state")
	body := `#!/bin/sh
echo "$$" >> "` + pidLog + `"
turn=0
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-sync-1","modes":{"currentModeId":"bypassPermissions","availableModes":[{"id":"bypassPermissions"},{"id":"plan"}]},"configOptions":[{"id":"model","category":"model","currentValue":"deepseek-v3"},{"id":"agent","category":"agent","currentValue":"default"}]}}\n' "$id"
      ;;
    *'"method":"session/set_mode"'*)
      echo "SET_MODE:$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      echo "SET_CFG:$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      turn=$((turn + 1))
      if [ "$turn" -eq 1 ]; then
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sync-1","update":{"sessionUpdate":"current_mode_update","currentModeId":"plan"}}}\n'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sync-1","update":{"sessionUpdate":"config_option_update","configOptions":[{"id":"model","category":"model","currentValue":"deepseek-r1"}]}}}\n'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sync-1","update":{"sessionUpdate":"session_info_update","title":"Refactored Title"}}}\n'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sync-1","update":{"sessionUpdate":"usage_update","used":12000,"size":200000,"cost":{"amount":0.042,"currency":"USD"}}}}\n'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sync-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"turn-1"}}}}\n'
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      else
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-sync-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"turn-2"}}}}\n'
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","cost":{"amount":0.015,"currency":"USD"}}}\n' "$id"
      fi
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewACPHarness(ACPOptions{
		Kind:      "codebuddy",
		Label:     "CodeBuddy",
		Binaries:  []string{script},
		EnvPrefix: "CB_STATE_TEST",
	})
	defer h.Close()

	bot := config.BotConfig{
		ID:             "b-sync",
		Workspace:      dir,
		Agent:          "reviewer",
		PermissionMode: config.PermissionModeAuto,
	}
	res1, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "first"})
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if res1.Model != "deepseek-r1" {
		t.Fatalf("expected config_option_update to sync model=deepseek-r1, got %q", res1.Model)
	}
	if res1.Usage.CostUSD != 0.042 {
		t.Fatalf("expected usage_update CostUSD=0.042, got %v", res1.Usage.CostUSD)
	}

	res2, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       bot,
		SessionID: res1.SessionID,
		Prompt:    "second",
	})
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if res2.Usage.CostUSD != 0.015 {
		t.Fatalf("expected prompt result CostUSD=0.015, got %v", res2.Usage.CostUSD)
	}

	pidsRaw, _ := os.ReadFile(pidLog)
	pids := strings.Split(strings.TrimSpace(string(pidsRaw)), "\n")
	if len(pids) != 1 {
		t.Fatalf("expected warm pooled process to be reused across mode drift recovery, got %d PIDs:\n%s", len(pids), pidsRaw)
	}

	logRaw, _ := os.ReadFile(rpcLog)
	logStr := string(logRaw)
	if !strings.Contains(logStr, `SET_CFG:`) || !strings.Contains(logStr, `"configId":"agent"`) || !strings.Contains(logStr, `"value":"reviewer"`) {
		t.Fatalf("expected agent config option passthrough, got:\n%s", logStr)
	}
	if !strings.Contains(logStr, `SET_MODE:`) || !strings.Contains(logStr, `"modeId":"bypassPermissions"`) {
		t.Fatalf("expected turn 2 to restore bypassPermissions after mid-turn plan drift, got:\n%s", logStr)
	}
}

func TestACPPromptNativeResourceLinkAndAudioBlocks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	docPath := filepath.Join(dir, "spec.md")
	audioPath := filepath.Join(dir, "clip.mp3")
	if err := os.WriteFile(docPath, []byte("# Spec\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(audioPath, []byte("ID3fakeaudio"), 0o644); err != nil {
		t.Fatal(err)
	}

	imgFalse := false
	blocks := acpPromptBlocksWithAgentCaps(RunOptions{
		Prompt: "inspect these",
		Attachments: []Attachment{
			{Kind: "file", Name: "spec.md", Path: docPath, MimeType: "text/markdown"},
			{Kind: "audio", Name: "clip.mp3", Path: audioPath, MimeType: "audio/mpeg"},
		},
	}, MediaCapabilities{
		ImageDelivery: ImageDeliveryInlineBase64,
	}, acpAgentCapabilities{
		PromptImage:     &imgFalse,
		PromptAudio:     true,
		EmbeddedContext: true,
	})

	var sawAudio, sawLink, sawText bool
	for _, b := range blocks {
		switch b["type"] {
		case "audio":
			sawAudio = true
			if b["mimeType"] != "audio/mpeg" || b["data"] == "" {
				t.Fatalf("unexpected audio block: %+v", b)
			}
		case "resource_link":
			sawLink = true
			uri, _ := b["uri"].(string)
			if !strings.HasPrefix(uri, "file://") || !strings.HasSuffix(uri, "/spec.md") {
				t.Fatalf("unexpected resource_link uri: %+v", b)
			}
		case "text":
			sawText = true
		}
	}
	if !sawAudio || !sawLink || !sawText {
		t.Fatalf("expected audio + resource_link + text blocks, got %+v", blocks)
	}
}

func TestACPInteractiveQuestionAndElicitation(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	respLog := filepath.Join(dir, "question-resp.log")
	script := filepath.Join(dir, "mock-acp-q")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-q1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","id":"q-1","method":"elicitation/create","params":{"sessionId":"acp-q1","message":"Pick deploy target","requestedSchema":{"type":"object","required":["env"],"properties":{"env":{"type":"string","enum":["staging","prod"]}}}}}\n'
      IFS= read -r qresp
      echo "$qresp" >> "` + respLog + `"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-q1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"deployed"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewACPHarness(ACPOptions{
		Kind:      "codebuddy",
		Label:     "CodeBuddy",
		Binaries:  []string{script},
		EnvPrefix: "CB_Q_TEST",
	})
	defer h.Close()

	var gotReq QuestionRequest
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "b-q", Workspace: dir},
		Prompt: "deploy",
		OnQuestion: func(_ context.Context, req QuestionRequest) (QuestionResponse, error) {
			gotReq = req
			return QuestionResponse{Answers: map[string]any{"env": "staging"}}, nil
		},
	})
	if err != nil || res.Text != "deployed" {
		t.Fatalf("RunTurn failed: res=%+v err=%v", res, err)
	}
	if gotReq.Title != "Pick deploy target" || len(gotReq.Fields) != 1 || gotReq.Fields[0].Key != "env" || len(gotReq.Fields[0].Options) != 2 {
		t.Fatalf("unexpected QuestionRequest: %+v", gotReq)
	}
	raw, _ := os.ReadFile(respLog)
	if !strings.Contains(string(raw), `"action":"accept"`) || !strings.Contains(string(raw), `"env":"staging"`) {
		t.Fatalf("unexpected elicitation response: %s", raw)
	}
}

func TestACPFSReadAndWriteTextFileSafety(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	roDir := t.TempDir()
	outsideDir := t.TempDir()

	if err := os.WriteFile(filepath.Join(ws, "notes.txt"), []byte("line1\nline2\nline3\nline4"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(roDir, "ro.txt"), []byte("readonly-ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsideDir, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, code, errMsg := handleACPFSReadTextFile(ws, []string{roDir}, json.RawMessage(`{"path":"notes.txt","line":2,"limit":2}`))
	if code != 0 || res["content"] != "line2\nline3" {
		t.Fatalf("expected sliced read, got res=%+v code=%d err=%q", res, code, errMsg)
	}

	roParams, _ := json.Marshal(map[string]any{"path": filepath.Join(roDir, "ro.txt")})
	res, code, errMsg = handleACPFSReadTextFile(ws, []string{roDir}, roParams)
	if code != 0 || res["content"] != "readonly-ok" {
		t.Fatalf("expected ReadOnlyPaths read allowed, got res=%+v code=%d err=%q", res, code, errMsg)
	}

	outParams, _ := json.Marshal(map[string]any{"path": filepath.Join(outsideDir, "secret.txt")})
	if _, code, _ := handleACPFSReadTextFile(ws, []string{roDir}, outParams); code != -32602 {
		t.Fatalf("expected outside read rejected with -32602, got %d", code)
	}

	if _, code, _ := handleACPFSWriteTextFile(ws, false, config.PermissionModeAuto, json.RawMessage(`{"path":"out.txt","content":"x"}`)); code == 0 {
		t.Fatal("expected write without active turn to be rejected")
	}
	if _, code, _ := handleACPFSWriteTextFile(ws, true, config.PermissionModePlan, json.RawMessage(`{"path":"out.txt","content":"x"}`)); code == 0 {
		t.Fatal("expected write in plan mode to be rejected")
	}
	outWriteParams, _ := json.Marshal(map[string]any{"path": filepath.Join(roDir, "ro.txt"), "content": "hacked"})
	if _, code, _ := handleACPFSWriteTextFile(ws, true, config.PermissionModeAuto, outWriteParams); code != -32602 {
		t.Fatalf("expected write into ReadOnlyPaths rejected with -32602, got %d", code)
	}
	if _, code, errMsg := handleACPFSWriteTextFile(ws, true, config.PermissionModeAuto, json.RawMessage(`{"path":"sub/out.txt","content":"written-ok"}`)); code != 0 {
		t.Fatalf("expected workspace write allowed, got code=%d err=%q", code, errMsg)
	}
	got, err := os.ReadFile(filepath.Join(ws, "sub", "out.txt"))
	if err != nil || string(got) != "written-ok" {
		t.Fatalf("unexpected written file content: %q err=%v", got, err)
	}
}

func TestACPHarnessMidTurnSteer(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	stdinLog := filepath.Join(dir, "acp-steer.log")
	script := filepath.Join(dir, "mock-acp-steer")
	body := `#!/bin/sh
prompt_count=0
first_id=""
while IFS= read -r line; do
  printf '%s\n' "$line" >> "` + stdinLog + `"
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-st-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      prompt_count=$((prompt_count + 1))
      if [ "$prompt_count" -eq 1 ]; then
        first_id="$id"
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-st-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1","title":"bash"}}}\n'
      else
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","cost":{"amount":0.01,"currency":"USD"}}}\n' "$first_id"
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-st-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"steered acp ok"}}}}\n'
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","cost":{"amount":0.02,"currency":"USD"}}}\n' "$id"
      fi
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewACPHarness(ACPOptions{
		Kind:      "codebuddy",
		Label:     "CodeBuddy",
		Binaries:  []string{script},
		EnvPrefix: "CB_STEER_TEST",
	})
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
			Bot:     config.BotConfig{ID: "b-steer", Workspace: dir},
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
		t.Fatal("timed out waiting for tool start")
	}

	resCh := make(chan error, 1)
	steerCh <- SteerRequest{Prompt: "pivot now", ResultCh: resCh}
	if sErr := <-resCh; sErr != nil {
		t.Fatalf("steer failed: %v", sErr)
	}
	<-doneCh
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Text != "steered acp ok" {
		t.Fatalf("res.Text = %q, want steered acp ok", res.Text)
	}
	if res.Usage.CostUSD < 0.029 || res.Usage.CostUSD > 0.031 {
		t.Fatalf("expected summed CostUSD=0.03, got %v", res.Usage.CostUSD)
	}
}

func TestDshFullACPPassthrough(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	rpcLog := filepath.Join(dir, "dsh-full.log")
	fakeDsh := filepath.Join(dir, "dsh-full")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"close":{}}}}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"Method not found"}}\n' "$id"
      ;;
    *'"method":"session/load"'*)
      sid=$(printf '%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p')
      echo "LOAD:$sid" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"HISTORICAL_DO_NOT_SHOW"}}}}\n' "$sid"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"%s","modes":{"currentModeId":"default","availableModes":[{"id":"default"},{"id":"plan"}]}}}\n' "$id" "$sid"
      ;;
    *'"method":"session/set_mode"'*)
      echo "SET_MODE:$line" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      sid=$(printf '%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p')
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"plan","entries":[{"content":"Read code","status":"completed"},{"content":"Write fix","status":"in_progress"}]}}}\n' "$sid"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1","title":"read_file"}}}\n' "$sid"
      printf '{"jsonrpc":"2.0","id":"dsh-q1","method":"session/request_question","params":{"sessionId":"%s","title":"Confirm target","fields":[{"key":"target","type":"text"}]}}\n' "$sid"
      IFS= read -r qresp
      echo "QRESP:$qresp" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"usage_update","used":4200,"size":128000,"cost":{"amount":0.008,"currency":"USD"}}}}\n' "$sid"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"%s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"dsh complete"}}}}\n' "$sid"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
    *'"method":"session/close"'*)
      sid=$(printf '%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p')
      echo "CLOSE:$sid" >> "` + rpcLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &DshHarness{binary: fakeDsh}
	defer h.Close()

	var plans []PlanProgress
	var sawQuestion bool
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:             "dsh-full-bot",
			Workspace:      dir,
			PermissionMode: config.PermissionModePlan,
		},
		SessionID: "dsh-loaded-1",
		Prompt:    "go",
		OnPlan:    func(p PlanProgress) { plans = append(plans, p) },
		OnQuestion: func(_ context.Context, req QuestionRequest) (QuestionResponse, error) {
			sawQuestion = req.Title == "Confirm target"
			return QuestionResponse{Answers: map[string]any{"target": "main"}}, nil
		},
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Text != "dsh complete" {
		t.Fatalf("res.Text = %q, want dsh complete", res.Text)
	}
	if len(res.Tools) != 1 || res.Tools[0] != "read_file" {
		t.Fatalf("expected res.Tools=[read_file], got %+v", res.Tools)
	}
	if len(plans) != 1 || plans[0].Done != 1 || plans[0].Total != 2 || plans[0].Current != "Write fix" {
		t.Fatalf("expected OnPlan callback, got %+v", plans)
	}
	if !sawQuestion {
		t.Fatal("expected OnQuestion to be invoked for dsh session/request_question")
	}
	if res.Usage.CostUSD != 0.008 {
		t.Fatalf("expected CostUSD=0.008, got %v", res.Usage.CostUSD)
	}

	if err := h.CleanupSession(context.Background(), res.SessionID); err != nil {
		t.Fatalf("CleanupSession failed: %v", err)
	}
	rawLog, _ := os.ReadFile(rpcLog)
	logStr := string(rawLog)
	for _, want := range []string{"LOAD:dsh-loaded-1", `"modeId":"plan"`, `"outcome":"answered"`, "CLOSE:dsh-loaded-1"} {
		if !strings.Contains(logStr, want) {
			t.Fatalf("dsh log missing %q:\n%s", want, logStr)
		}
	}
}

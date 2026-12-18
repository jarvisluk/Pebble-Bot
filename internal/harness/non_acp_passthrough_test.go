package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestClaudeNonACPPassthrough(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog, argsLog, inLog, script := filepath.Join(dir, "pids.log"), filepath.Join(dir, "args.log"), filepath.Join(dir, "in.log"), filepath.Join(dir, "mock-claude-passthrough")
	body := `#!/bin/sh
echo "$$" >> "` + pidLog + `"
echo "$*" >> "` + argsLog + `"
while IFS= read -r line; do
  printf '%s\n' "$line" >> "` + inLog + `"
  case "$line" in
    *'"subtype":"interrupt"'*)
      req_id=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p')
      printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s"}}\n' "$req_id"
      printf '{"type":"result","subtype":"error_during_execution","session_id":"cl-sess-1","result":"interrupted cleanly"}\n'
      ;;
    *'"type":"control_response"'*)
      # Answer received for AskUserQuestion; finish turn.
      printf '{"type":"assistant","session_id":"cl-sess-1","message":{"model":"claude-sonnet-4-6","content":[{"type":"tool_use","id":"tu-todo-1","name":"TodoWrite","input":{"todos":[{"content":"Audit","status":"completed"},{"content":"Fix","status":"in_progress","activeForm":"Fixing harness"}]}},{"type":"tool_use","id":"tu-task-1","name":"TaskCreate","input":{"subject":"Verify tests"}},{"type":"tool_use","id":"tu-task-2","name":"TaskUpdate","input":{"taskId":"1","status":"in_progress","activeForm":"Running tests"}},{"type":"text","text":"all done"}]}}\n'
      printf '{"type":"result","subtype":"success","session_id":"cl-sess-1","result":"all done"}\n'
      ;;
    *'trigger_full'*)
      printf '{"type":"stream_event","session_id":"cl-sess-1","event":{"type":"content_block_start","content_block":{"type":"tool_use","id":"tu-bash-1","name":"Bash"}}}\n'
      printf '{"type":"stream_event","session_id":"cl-sess-1","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"first "}}}\n'
      printf '{"type":"control_request","request_id":"ask-1","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"question":"Which env?","header":"Env","options":[{"label":"staging","description":"Staging env"},{"label":"prod","description":"Production env"}]}]}}}\n'
      ;;
    *'trigger_interrupt'*)
      printf '{"type":"stream_event","session_id":"cl-sess-1","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"working..."}}}\n'
      ;;
    *'trigger_steer'*)
      printf '{"type":"stream_event","session_id":"cl-sess-1","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"before"}}}\n'
      IFS= read -r steer_line
      printf '%s\n' "$steer_line" >> "` + inLog + `"
      printf '{"type":"stream_event","session_id":"cl-sess-1","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"after"}}}\n'
      printf '{"type":"assistant","session_id":"cl-sess-1","message":{"content":[{"type":"text","text":"after"}]}}\n'
      printf '{"type":"result","subtype":"success","session_id":"cl-sess-1","result":"after"}\n'
      ;;
    *)
      printf '{"type":"assistant","session_id":"cl-sess-1","message":{"content":[{"type":"text","text":"ok"}]}}\n'
      printf '{"type":"result","subtype":"success","session_id":"cl-sess-1","result":"ok"}\n'
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := NewClaudeHarness()
	h.binary, h.interruptWait = script, 2*time.Second
	defer h.Close()
	var plans []PlanProgress
	var askedTitle string
	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "cl-p1", Workspace: dir, Agent: "architect"}, Prompt: "trigger_full", OnPlan: func(p PlanProgress) { plans = append(plans, p) },
		OnQuestion: func(_ context.Context, req QuestionRequest) (QuestionResponse, error) {
			tbIf(len(req.Fields) > 0, func() { askedTitle = req.Fields[0].Title })
			return QuestionResponse{Answers: map[string]any{"Which env?": "prod"}}, nil
		},
	})
	tbFailIf(t, err != nil, "turn 1 error: %v", err)
	tbFailIf(t, askedTitle != "Env", "OnQuestion title = %q, want Env", askedTitle)
	tbLazyF(t, len(res1.Tools) < 4 || res1.Tools[0] != "Bash", "TurnResult.Tools = %v, want Bash + TodoWrite + TaskCreate + TaskUpdate", func() []any { return []any{res1.Tools} })
	tbFailIf(t, len(plans) < 2, "expected >= 2 OnPlan updates, got %+v", plans)
	tbFailIf(t, plans[0].Done != 1 || plans[0].Total != 2 || plans[0].Current != "Fixing harness", "first plan = %+v, want done=1 total=2 current='Fixing harness'", plans[0])
	ctxInt, cancelInt := context.WithCancel(context.Background())
	gotChunk := make(chan struct{})
	go func() {
		<-gotChunk
		cancelInt()
	}()
	_, intErr := h.RunTurn(ctxInt, RunOptions{
		Bot: config.BotConfig{ID: "cl-p1", Workspace: dir, Agent: "architect"}, SessionID: res1.SessionID, Prompt: "trigger_interrupt",
		OnText: func(c string) {
			select {
			case <-gotChunk:
			default:
				close(gotChunk)
			}
		},
	})
	tbFailNowIf(t, intErr == nil, "expected error on interrupted claude turn")
	steerCh := make(chan SteerRequest, 1)
	var textBreaks int
	var sentSteer atomic.Bool
	res3, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "cl-p1", Workspace: dir, Agent: "architect"}, SessionID: res1.SessionID, Prompt: "trigger_steer", SteerCh: steerCh, OnTextBreak: func() { textBreaks++ },
		OnText: func(c string) {
			if c == "before" && sentSteer.CompareAndSwap(false, true) {
				resCh := make(chan error, 1)
				steerCh <- SteerRequest{Prompt: "pivot now", ResultCh: resCh}
			}
		},
	})
	tbFailIf(t, err != nil, "turn 3 steer error: %v", err)
	tbFailIf(t, res3.Text != "after", "turn 3 text = %q, want after", res3.Text)
	tbFailNowIf(t, textBreaks == 0, "expected OnTextBreak after mid-turn steer")
	pidLines := nonEmptyLines(t, pidLog)
	tbFailIf(t, len(pidLines) != 1, "expected 1 pooled claude PID across graceful interrupt + steer, got %d: %v", len(pidLines), pidLines)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cl-p1", Workspace: dir, Agent: "reviewer"}, SessionID: res1.SessionID, Prompt: "hello"})), "turn 4 agent switch error: %v")
	pidLines = nonEmptyLines(t, pidLog)
	tbFailIf(t, len(pidLines) != 2, "expected 2 claude PIDs after agent change, got %d: %v", len(pidLines), pidLines)
	tbMustf(t, h.CleanupSession(context.Background(), res1.SessionID), "CleanupSession error: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cl-p1", Workspace: dir, Agent: "reviewer"}, SessionID: res1.SessionID, Prompt: "after cleanup"})), "turn 5 after cleanup error: %v")
	pidLines = nonEmptyLines(t, pidLog)
	tbFailIf(t, len(pidLines) != 3, "expected 3 claude PIDs after CleanupSession, got %d: %v", len(pidLines), pidLines)
	if argsRaw, _ := os.ReadFile(argsLog); !strings.Contains(string(argsRaw), "--agent architect") || !strings.Contains(string(argsRaw), "--agent reviewer") {
		t.Fatalf("expected --agent flags in args log, got:\n%s", argsRaw)
	}
	inRaw, _ := os.ReadFile(inLog)
	tbFailIf(t, !strings.Contains(string(inRaw), `"answers":{"Which env?":"prod"}`), "expected AskUserQuestion answers in stdin log, got:\n%s", inRaw)
	tbFailIf(t, !strings.Contains(string(inRaw), `"subtype":"interrupt"`), "expected graceful interrupt control_request in stdin log, got:\n%s", inRaw)
}
func TestCodexNonACPPassthrough(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	ws, ro1, ro2 := filepath.Join(dir, "ws"), filepath.Join(dir, "ro1"), filepath.Join(dir, "ro2")
	for _, d := range []string{ws, ro1, ro2} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	pidLog, argsLog, rpcLog, script := filepath.Join(dir, "pids.log"), filepath.Join(dir, "args.log"), filepath.Join(dir, "rpc.log"), filepath.Join(dir, "mock-codex-passthrough")
	body := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
echo "$$" >> "` + pidLog + `"
echo "$*" >> "` + argsLog + `"
while IFS= read -r line; do
  printf '%s\n' "$line" >> "` + rpcLog + `"
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"serverInfo":{"name":"codex-srv","version":"2.0.0"}}}\n' "$id"
      ;;
    *'"method":"thread/start"'*|*'"method":"thread/resume"'*)
      printf '{"id":%s,"result":{"thread":{"id":"th-pass-1"}}}\n' "$id"
      ;;
    *'"method":"thread/archive"'*)
      printf '{"id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      printf '{"id":%s,"result":{"turn":{"id":"t1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"turn/started","params":{"threadId":"th-pass-1","turn":{"id":"t1","model":"gpt-5.4-mini"}}}\n'
      printf '{"method":"item/agentMessage/delta","params":{"threadId":"th-pass-1","delta":"ok"}}\n'
      printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"th-pass-1","tokenUsage":{"costUsd":0.125,"last":{"inputTokens":10,"outputTokens":4,"cachedInputTokens":6},"total":{"inputTokens":10,"outputTokens":4,"cachedInputTokens":6}}}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-pass-1","turn":{"id":"t1","status":"completed"}}}\n'
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := NewCodexHarness()
	h.binary, h.appServerSupported = script, map[string]bool{script: true}
	defer h.Close()
	res1 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-p", Workspace: ws, Model: "gpt-5.4", Agent: "coder", PermissionMode: config.PermissionModeAsk}, ReadOnlyPaths: []string{ro1, ro2}, Prompt: "turn 1"}))(t, "turn 1 error: %v")
	tbFailIf(t, res1.Usage.CostUSD != 0.125, "CostUSD = %v, want 0.125", res1.Usage.CostUSD)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-p", Workspace: ws, Model: "gpt-5.4", Agent: "coder", PermissionMode: config.PermissionModeAsk}, SessionID: res1.SessionID, ReadOnlyPaths: []string{ro1}, Prompt: "turn 2 subset ro"})), "turn 2 error: %v")
	if pids := nonEmptyLines(t, pidLog); len(pids) != 1 {
		t.Fatalf("expected 1 pooled codex PID for subset ReadOnlyPaths, got %d: %v", len(pids), pids)
	}
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-p", Workspace: ws, Model: "default", Agent: "coder", PermissionMode: config.PermissionModeAsk}, SessionID: res1.SessionID, ReadOnlyPaths: []string{ro1}, Prompt: "turn 3 default model"})), "turn 3 error: %v")
	if pids := nonEmptyLines(t, pidLog); len(pids) != 2 {
		t.Fatalf("expected 2 codex PIDs after explicit default model reset, got %d: %v", len(pids), pids)
	}
	tbMustf(t, h.CleanupSession(context.Background(), res1.SessionID), "CleanupSession error: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-p", Workspace: ws, Agent: "coder", PermissionMode: config.PermissionModeAsk}, SessionID: res1.SessionID, ReadOnlyPaths: []string{ro1}, Prompt: "turn 4 after cleanup"})), "turn 4 error: %v")
	if pids := nonEmptyLines(t, pidLog); len(pids) != 3 {
		t.Fatalf("expected 3 codex PIDs after CleanupSession, got %d: %v", len(pids), pids)
	}
	argsRaw, _ := os.ReadFile(argsLog)
	tbFailIf(t, strings.Contains(string(argsRaw), "--add-dir"), "unexpected --add-dir flag in codex app-server args log:\n%s", argsRaw)
	rpcRaw, _ := os.ReadFile(rpcLog)
	for _, want := range []string{`"agent":"coder"`, `"writableRoots":[`, ro1, ro2, `"method":"thread/archive"`} {
		tbFailIf(t, !strings.Contains(string(rpcRaw), want), "rpc log missing %q:\n%s", want, rpcRaw)
	}
}
func TestCodexExecNonACPPassthrough(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	roDir := filepath.Join(dir, "ro")
	tbMust(t, os.MkdirAll(roDir, 0o755))
	argsLog, script := filepath.Join(dir, "args.log"), filepath.Join(dir, "mock-codex-exec-pass")
	body := `#!/bin/sh
echo "$*" >> "` + argsLog + `"
cat >/dev/null
echo '{"type":"thread.started","thread_id":"th-ex-1"}'
echo '{"type":"turn.plan.updated","plan":[{"step":"Inspect","status":"completed"},{"step":"Patch","status":"inProgress"}]}'
echo '{"type":"item.completed","item":{"id":"f1","type":"file_change"}}'
echo '{"type":"item.completed","item":{"id":"m1","type":"agent_message","text":"exec pass ok"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":12,"output_tokens":6,"cached_input_tokens":4,"cost_usd":0.05}}'
`
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: false}}
	var plans []PlanProgress
	res := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-ex", Workspace: dir, Agent: "auditor"}, ReadOnlyPaths: []string{roDir}, Prompt: "check", OnPlan: func(p PlanProgress) { plans = append(plans, p) }}))(t, "exec RunTurn error: %v")
	tbLazyF(t, len(res.Tools) != 1 || res.Tools[0] != "file_change", "Tools = %v, want [file_change]", func() []any { return []any{res.Tools} })
	tbFailIf(t, res.Usage.CostUSD != 0.05, "CostUSD = %v, want 0.05", res.Usage.CostUSD)
	tbFailIf(t, len(plans) != 1 || plans[0].Done != 1 || plans[0].Total != 2 || plans[0].Current != "Patch", "plans = %+v, want done=1 total=2 current=Patch", plans)
	if argsRaw, _ := os.ReadFile(argsLog); !strings.Contains(string(argsRaw), "--add-dir "+roDir) || !strings.Contains(string(argsRaw), `agent="auditor"`) {
		t.Fatalf("exec args missing --add-dir or agent config:\n%s", argsRaw)
	}
}
func TestPiNonACPPassthrough(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog, argsLog, script := filepath.Join(dir, "pids.log"), filepath.Join(dir, "args.log"), filepath.Join(dir, "mock-pi-pass")
	body := `#!/bin/sh
echo "$$" >> "` + pidLog + `"
echo "$*" >> "` + argsLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","success":true,"data":{"model":{"contextWindow":200000}}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","success":true}\n' "$id"
      printf '{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"deep thought"}}\n'
      printf '{"type":"plan_update","plan":[{"content":"Read","status":"completed"},{"content":"Edit","status":"in_progress","activeForm":"Editing file"}]}\n'
      printf '{"type":"tool_execution_start","toolName":"bash"}\n'
      printf '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"part1"}}\n'
      if printf '%s' "$line" | grep -q "with_steer"; then
        IFS= read -r sline
        sid=$(printf '%s' "$sline" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
        printf '{"type":"response","id":"%s","success":true}\n' "$sid"
        printf '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"part2"}}\n'
      fi
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"done pi"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`
	tbMust(t, os.MkdirAll(filepath.Join(dir, ".pi", "agents"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(dir, ".pi", "agents", "planner.md"), []byte("---\nname: planner\n---\nPlan carefully before editing.\n"), 0o644))
	tbMust(t, os.WriteFile(script, []byte(body), 0o755))
	h := NewPiHarnessWithStateDir(filepath.Join(dir, "state"))
	h.binary = script
	defer h.Close()
	steerCh := make(chan SteerRequest, 1)
	var thoughts []string
	var plans []PlanProgress
	var textBreaks int
	var sentSteer atomic.Bool
	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "pi-p1", Workspace: dir, Model: "openai/gpt-5", Agent: "planner"}, Prompt: "with_steer", SteerCh: steerCh, OnThought: func(c string) { thoughts = append(thoughts, c) }, OnPlan: func(p PlanProgress) { plans = append(plans, p) }, OnTextBreak: func() { textBreaks++ },
		OnText: func(c string) {
			tbIf(c == "part1" && sentSteer.CompareAndSwap(false, true), func() { steerCh <- SteerRequest{Prompt: "adjust", ResultCh: make(chan error, 1)} })
		},
	})
	tbFailIf(t, err != nil, "pi turn 1 error: %v", err)
	tbLazyF(t, len(res1.Tools) != 1 || res1.Tools[0] != "bash", "pi Tools = %v, want [bash]", func() []any { return []any{res1.Tools} })
	tbFailIf(t, strings.Join(thoughts, "") != "deep thought", "pi thoughts = %v, want ['deep thought']", thoughts)
	tbFailIf(t, len(plans) != 1 || plans[0].Done != 1 || plans[0].Total != 2 || plans[0].Current != "Editing file", "pi plans = %+v", plans)
	tbFailNowIf(t, textBreaks == 0, "expected OnTextBreak after mid-turn steer in Pi")
	tbMust(t, os.MkdirAll(filepath.Join(dir, "state", "sessions"), 0o700))
	tbMust(t, os.WriteFile(filepath.Join(dir, "state", "sessions", res1.SessionID+".jsonl"), []byte("{}\n"), 0o600))
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "pi-p1", Workspace: dir, Model: "", Agent: "planner"}, SessionID: res1.SessionID, Prompt: "reset model"})), "pi turn 2 error: %v")
	if pids := nonEmptyLines(t, pidLog); len(pids) != 2 {
		t.Fatalf("expected 2 pi PIDs after clearing model, got %d: %v", len(pids), pids)
	}
	tbMustf(t, h.CleanupSession(context.Background(), res1.SessionID), "pi CleanupSession error: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "pi-p1", Workspace: dir, Model: "", Agent: "planner"}, SessionID: res1.SessionID, Prompt: "after cleanup"})), "pi turn 3 error: %v")
	if pids := nonEmptyLines(t, pidLog); len(pids) != 3 {
		t.Fatalf("expected 3 pi PIDs after CleanupSession, got %d: %v", len(pids), pids)
	}
	argsRaw, _ := os.ReadFile(argsLog)
	tbFailIf(t, strings.Contains(string(argsRaw), "--agent"), "unexpected --agent flag in pi args:\n%s", argsRaw)
	tbFailIf(t, !strings.Contains(string(argsRaw), "--append-system-prompt"), "expected --append-system-prompt for pi agent profile in args:\n%s", argsRaw)
}
func TestOpenCodeNonACPPassthrough(t *testing.T) {
	t.Parallel()
	idleH := NewOpenCodeHarness("")
	idleH.binary = "/nonexistent-opencode-bin"
	tbMustf(t, idleH.CleanupSession(context.Background(), "sess-idle"), "idle CleanupSession should be no-op, got: %v")
	ws, ro1, ro2 := t.TempDir(), t.TempDir(), t.TempDir()
	tbMust(t, os.WriteFile(filepath.Join(ws, "opencode.json"), []byte(fmt.Sprintf(`{"permission":{"external_directory":{%q:"deny"}}}`, ro1)), 0o644))
	tmpDir, _, cfgJSON, err := buildIsolatedOpenCodeConfig(RunOptions{Bot: config.BotConfig{ID: "oc-ro", Workspace: ws}, ReadOnlyPaths: []string{ro1, ro2}})
	tbFailIf(t, err != nil, "buildIsolatedOpenCodeConfig error: %v", err)
	defer os.RemoveAll(tmpDir)
	var parsedCfg map[string]any
	tbMust(t, json.Unmarshal(cfgJSON, &parsedCfg))
	extDir := parsedCfg["permission"].(map[string]any)["external_directory"].(map[string]any)
	tbFailIf(t, extDir[ro1] != "deny", "existing permission for ro1 overwritten: got %v, want deny", extDir[ro1])
	tbFailIf(t, extDir[ro2] != "allow", "ReadOnlyPaths ro2 not allowed: got %v, want allow", extDir[ro2])
	var mu sync.Mutex
	var promptTexts []string
	var sseCh = make(chan string, 32)
	var steerDone = make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\"}\n\n"))
			tbIf(flusher != nil, func() { flusher.Flush() })
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-sseCh:
					_, _ = w.Write([]byte("data: " + msg + "\n\n"))
					tbIf(flusher != nil, func() { flusher.Flush() })
				}
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/agent":
			_, _ = w.Write([]byte(`{"data":[{"name":"remote-builder","description":"Builds code"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/model":
			_, _ = w.Write([]byte(`{"data":[{"providerID":"anthropic","id":"claude-sonnet-4-6","limit":{"context":200000}}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"oc-s1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/oc-s1/prompt":
			var body struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			promptTexts = append(promptTexts, body.Text)
			callNum := len(promptTexts)
			mu.Unlock()
			if _, _ = w.Write([]byte(`{"executionID":"ex-1"}`)); callNum == 1 {
				go func() {
					sseCh <- `{"type":"session.tool.input.started","data":{"sessionID":"oc-s1","executionID":"ex-1","name":"read"}}`
					sseCh <- `{"type":"todo.updated","data":{"sessionID":"oc-s1","executionID":"ex-1","todos":[{"content":"Step 1","status":"completed"},{"content":"Step 2","status":"in_progress","activeForm":"Working step 2"}]}}`
					sseCh <- `{"type":"session.text.delta","data":{"sessionID":"oc-s1","executionID":"ex-1","delta":"hello "}}`
					sseCh <- `{"type":"session.text.ended","data":{"sessionID":"oc-s1","executionID":"ex-1","text":"hello"}}`
					<-steerDone
					sseCh <- `{"type":"session.text.delta","data":{"sessionID":"oc-s1","executionID":"ex-1","delta":"steered"}}`
					sseCh <- `{"type":"session.text.ended","data":{"sessionID":"oc-s1","executionID":"ex-1","text":"steered"}}`
					sseCh <- `{"type":"session.step.ended","data":{"sessionID":"oc-s1","executionID":"ex-1","providerID":"anthropic","modelID":"claude-sonnet-4-6","cost":0.042,"tokens":{"input":100,"output":25,"cache":{"read":80,"write":10}}}}`
					sseCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"oc-s1","executionID":"ex-1"}}`
				}()
			} else {
				close(steerDone)
			}
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()
	tbFailNowIf(t, !SupportsSteer(h), "expected OpenCodeHarness.SupportsSteer() == true")
	agents, err := h.ListAgents(context.Background(), config.BotConfig{ID: "oc1", Workspace: ws})
	tbFailIf(t, err != nil, "ListAgents error: %v", err)
	assertHasAgent(t, agents, "remote-builder")
	tbMustf(t, tbDrop1(h.Models(context.Background())), "Models error: %v")
	steerCh := make(chan SteerRequest, 1)
	var plans []PlanProgress
	var textBreaks int
	var sentSteer atomic.Bool
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "oc1", Workspace: ws, Model: "anthropic/claude-sonnet-4-6"}, Prompt: "start work", SteerCh: steerCh, OnPlan: func(p PlanProgress) { plans = append(plans, p) }, OnTextBreak: func() { textBreaks++ },
		OnText: func(c string) {
			tbIf(c == "hello " && sentSteer.CompareAndSwap(false, true), func() { steerCh <- SteerRequest{Prompt: "change direction", ResultCh: make(chan error, 1)} })
		},
	})
	tbFailIf(t, err != nil, "OpenCode RunTurn error: %v", err)
	tbLazyF(t, len(res.Tools) != 1 || res.Tools[0] != "read", "OpenCode Tools = %v, want [read]", func() []any { return []any{res.Tools} })
	tbFailIf(t, res.Usage.CostUSD != 0.042, "OpenCode CostUSD = %v, want 0.042", res.Usage.CostUSD)
	tbFailIf(t, res.Usage.ContextWindowTokens != 200000, "OpenCode ContextWindowTokens = %d, want 200000", res.Usage.ContextWindowTokens)
	tbFailIf(t, len(plans) != 1 || plans[0].Done != 1 || plans[0].Total != 2 || plans[0].Current != "Working step 2", "OpenCode plans = %+v", plans)
	tbFailNowIf(t, textBreaks == 0, "expected OnTextBreak after mid-turn steer in OpenCode")
	mu.Lock()
	defer mu.Unlock()
	tbFailIf(t, len(promptTexts) != 2 || promptTexts[1] != "change direction", "expected 2 prompts with steer 'change direction', got %v", promptTexts)
}
func nonEmptyLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	tbFailIf(t, err != nil, "read %s: %v", path, err)
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if s := strings.TrimSpace(line); s != "" {
			out = append(out, s)
		}
	}
	return out
}

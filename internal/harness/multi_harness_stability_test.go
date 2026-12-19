package harness

import (
	"bot-hub/internal/config"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestClaudeResumeMCPNonblockingAndToolSearchAutoGuard(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	envLog := filepath.Join(dir, "env.log")
	script := filepath.Join(dir, "fake-claude.sh")
	sh := fmt.Sprintf(`#!/bin/sh
printf 'NONBLOCK=%%s TOOLSEARCH=%%s ARGS=%%s\n' "${MCP_CONNECTION_NONBLOCKING:-<unset>}" "${ENABLE_TOOL_SEARCH:-<unset>}" "$*" >> %q
while IFS= read -r line; do
  printf '{"type":"system","subtype":"init","session_id":"cl-sess-1"}\n'
  printf '{"type":"result","subtype":"success","session_id":"cl-sess-1","result":"ok"}\n'
done
`, envLog)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))

	cfgDir := filepath.Join(dir, "claude-cfg")
	tbMust(t, os.MkdirAll(cfgDir, 0o700))
	tbMust(t, os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte(`{"env":{"ENABLE_TOOL_SEARCH":"auto"}}`), 0o600))

	h := &ClaudeHarness{binary: script}
	defer h.Close()

	// 1. Resume sets MCP_CONNECTION_NONBLOCKING=0 and overrides settings.json ENABLE_TOOL_SEARCH=auto -> true.
	res1 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cl-1", Workspace: dir, Env: map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}},
		SessionID: "cl-sess-1",
		Prompt:    "hi",
		NoPool:    true,
	}))(t)
	tbFailIf(t, res1.Text != "ok", "unexpected text: %q", res1.Text)

	// 2. Explicit MCP_CONNECTION_NONBLOCKING=1 and ENABLE_TOOL_SEARCH=auto:0 are preserved.
	res2 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "cl-2", Workspace: dir, Env: map[string]string{
			"CLAUDE_CONFIG_DIR":          cfgDir,
			"MCP_CONNECTION_NONBLOCKING": "1",
			"ENABLE_TOOL_SEARCH":         "auto:0",
		}},
		SessionID: "cl-sess-1",
		Prompt:    "hi",
		NoPool:    true,
	}))(t)
	tbFailIf(t, res2.Text != "ok", "unexpected text: %q", res2.Text)

	// 3. Explicit ENABLE_TOOL_SEARCH=auto in env -> overridden to true; false / auto:100 preserved.
	if !shouldOverrideClaudeToolSearchAuto(RunOptions{}, []string{"ENABLE_TOOL_SEARCH=auto"}) {
		t.Fatal("expected env ENABLE_TOOL_SEARCH=auto to be overridden")
	}
	for _, keep := range []string{"false", "auto:0", "auto:100", "true"} {
		if shouldOverrideClaudeToolSearchAuto(RunOptions{}, []string{"ENABLE_TOOL_SEARCH=" + keep}) {
			t.Fatalf("expected explicit ENABLE_TOOL_SEARCH=%q to be preserved", keep)
		}
	}

	raw := string(tbVal(os.ReadFile(envLog))(t))
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 spawns, got %d:\n%s", len(lines), raw)
	}
	tbFailIf(t, !strings.Contains(lines[0], "NONBLOCK=0 TOOLSEARCH=true"), "turn 1 env mismatch: %s", lines[0])
	tbFailIf(t, !strings.Contains(lines[1], "NONBLOCK=1 TOOLSEARCH=auto:0"), "turn 2 env mismatch: %s", lines[1])
}

func TestClaudeAppendSystemPromptPoolReuseKey(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog := filepath.Join(dir, "pids.log")
	script := filepath.Join(dir, "fake-claude-pool.sh")
	sh := fmt.Sprintf(`#!/bin/sh
echo "$$" >> %q
while IFS= read -r line; do
  printf '{"type":"system","subtype":"init","session_id":"cl-pool-1"}\n'
  printf '{"type":"result","subtype":"success","session_id":"cl-pool-1","result":"ok"}\n'
done
`, pidLog)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))

	h := &ClaudeHarness{binary: script}
	defer h.Close()
	bot := config.BotConfig{ID: "cl-sp", Workspace: dir}

	r1 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "cl-pool-1", SystemPromptAppend: "guide A", Prompt: "t1"}))(t)
	tbFailIf(t, r1.PoolReused, "expected cold start on turn 1")

	r2 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "cl-pool-1", SystemPromptAppend: "guide A", Prompt: "t2"}))(t)
	tbFailIf(t, !r2.PoolReused, "expected warm reuse when SystemPromptAppend unchanged")

	r3 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "cl-pool-1", SystemPromptAppend: "guide B", Prompt: "t3"}))(t)
	tbFailIf(t, r3.PoolReused || r3.PoolColdReason != "system_prompt_changed", "expected eviction on SystemPromptAppend change, got reused=%v reason=%q", r3.PoolReused, r3.PoolColdReason)

	pids := nonEmptyLines(t, pidLog)
	tbFailIf(t, len(pids) != 2, "expected 2 spawns, got %d: %v", len(pids), pids)
}

func TestCodexTurn1NoDoublePlatformInstructions(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	// Direct idempotency check.
	once := prependPlatformInstructions("hello", "guide")
	twice := prependPlatformInstructions(once, "guide")
	tbFailIf(t, twice != once, "prependPlatformInstructions should be idempotent:\n%s", twice)

	dir := t.TempDir()
	promptLog := filepath.Join(dir, "prompt.log")
	script := filepath.Join(dir, "fake-codex-inst.sh")
	sh := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '{"id":%%s,"result":{"thread":{"id":"th-inst-1"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      printf '%%s\n' "$line" >> %q
      printf '{"id":%%s,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"ok"}}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-inst-1","turn":{"id":"turn-1","status":"completed"}}}\n'
      ;;
  esac
done
`, promptLog)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))

	h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: true}}
	defer h.Close()

	res := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:                config.BotConfig{ID: "cx-double", Workspace: dir},
		SystemPromptAppend: "unique-doctrine-line",
		Prompt:             "hello codex",
		NoPool:             true,
	}))(t)
	tbFailIf(t, res.Text != "ok", "unexpected text: %q", res.Text)
	raw := string(tbVal(os.ReadFile(promptLog))(t))
	tbFailIf(t, strings.Count(raw, "[Pebble Platform Instructions]") != 1, "expected exactly 1 [Pebble Platform Instructions] block, got %d:\n%s", strings.Count(raw, "[Pebble Platform Instructions]"), raw)
}

func TestCodexWarmProcKeptAliveOnCleanInterrupt(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog := filepath.Join(dir, "pids.log")
	startedFlag := filepath.Join(dir, "started")
	script := filepath.Join(dir, "fake-codex-int.sh")
	sh := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
echo "$$" >> %q
turn=0
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*|*'"method":"thread/resume"'*)
      printf '{"id":%%s,"result":{"thread":{"id":"th-int-1"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      turn=$((turn + 1))
      printf '{"id":%%s,"result":{"turn":{"id":"turn-%%d","status":"inProgress"}}}\n' "$id" "$turn"
      if [ "$turn" = "1" ]; then
        : > %q
      else
        printf '{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"recovered"}}}\n'
        printf '{"method":"turn/completed","params":{"threadId":"th-int-1","turn":{"id":"turn-%%d","status":"completed"}}}\n' "$turn"
      fi
      ;;
    *'"method":"turn/interrupt"'*)
      printf '{"id":%%s,"result":{}}\n' "$id"
      printf '{"method":"turn/completed","params":{"threadId":"th-int-1","turn":{"id":"turn-1","status":"interrupted"}}}\n'
      ;;
  esac
done
`, pidLog, startedFlag)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))

	h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: true}}
	defer h.Close()

	ctx1, cancel1 := context.WithCancel(context.Background())
	go func() {
		deadline := time.Now().Add(10 * time.Second)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for time.Now().Before(deadline) {
			if _, err := os.Stat(startedFlag); err == nil {
				cancel1()
				return
			}
			<-tick.C
		}
		cancel1()
	}()
	_, err1 := h.RunTurn(ctx1, RunOptions{Bot: config.BotConfig{ID: "cx-int", Workspace: dir}, Prompt: "slow"})
	tbFailIf(t, err1 == nil, "expected cancelled turn 1 to return error")

	res2 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-int", Workspace: dir}, SessionID: "th-int-1", Prompt: "next"}))(t)
	tbFailIf(t, !res2.PoolReused || res2.Text != "recovered", "expected warm proc reuse after clean interrupt, got reused=%v text=%q", res2.PoolReused, res2.Text)
	pids := nonEmptyLines(t, pidLog)
	tbFailIf(t, len(pids) != 1, "expected 1 codex PID (warm proc kept alive), got %d: %v", len(pids), pids)
}

func TestCodexCostUSDDeltaAndColdResumeTokens(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-codex-cost.sh")
	sh := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
turn=0
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '{"id":%s,"result":{"thread":{"id":"th-cost-1"}}}\n' "$id"
      ;;
    *'"method":"thread/resume"'*)
      case "$line" in
        *'"threadId":"th-cold-nobase"'*)
          printf '{"id":%s,"result":{"thread":{"id":"th-cold-nobase"}}}\n' "$id"
          ;;
        *'"threadId":"th-cold-withbase"'*)
          printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"th-cold-withbase","tokenUsage":{"costUsd":0.10,"total":{"inputTokens":10000,"cachedInputTokens":5000,"outputTokens":200}}}}\n'
          printf '{"id":%s,"result":{"thread":{"id":"th-cold-withbase"}}}\n' "$id"
          ;;
      esac
      ;;
    *'"method":"turn/start"'*)
      turn=$((turn + 1))
      printf '{"id":%s,"result":{"turn":{"id":"turn-%d","status":"inProgress"}}}\n' "$id" "$turn"
      case "$line" in
        *'"threadId":"th-cold-nobase"'*)
          printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"th-cold-nobase","tokenUsage":{"total":{"inputTokens":90000,"cachedInputTokens":40000,"outputTokens":1000}}}}\n'
          printf '{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"cold-nobase"}}}\n'
          printf '{"method":"turn/completed","params":{"threadId":"th-cold-nobase","turn":{"id":"turn-%d","status":"completed"}}}\n' "$turn"
          ;;
        *'"threadId":"th-cold-withbase"'*)
          printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"th-cold-withbase","tokenUsage":{"costUsd":0.14,"total":{"inputTokens":12500,"cachedInputTokens":6000,"outputTokens":250}}}}\n'
          printf '{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"cold-withbase"}}}\n'
          printf '{"method":"turn/completed","params":{"threadId":"th-cold-withbase","turn":{"id":"turn-%d","status":"completed"}}}\n' "$turn"
          ;;
        *)
          if [ "$turn" = "1" ]; then
            printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"th-cost-1","tokenUsage":{"costUsd":0.05,"last":{"inputTokens":1000,"cachedInputTokens":0,"outputTokens":50},"total":{"inputTokens":1000,"cachedInputTokens":0,"outputTokens":50}}}}\n'
          elif [ "$turn" = "2" ]; then
            printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"th-cost-1","tokenUsage":{"costUsd":0.08,"last":{"inputTokens":1200,"cachedInputTokens":800,"outputTokens":60},"total":{"inputTokens":2200,"cachedInputTokens":800,"outputTokens":110}}}}\n'
          else
            printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"th-cost-1","tokenUsage":{"costUsd":0.02,"last":{"inputTokens":500,"cachedInputTokens":200,"outputTokens":20},"total":{"inputTokens":2700,"cachedInputTokens":1000,"outputTokens":130}}}}\n'
          fi
          printf '{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"ok"}}}\n'
          printf '{"method":"turn/completed","params":{"threadId":"th-cost-1","turn":{"id":"turn-%d","status":"completed"}}}\n' "$turn"
          ;;
      esac
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))
	h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: true}}
	defer h.Close()

	bot := config.BotConfig{ID: "cx-cost", Workspace: dir}
	r1 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "t1"}))(t)
	tbFailIf(t, math.Abs(r1.Usage.CostUSD-0.05) > 1e-9, "turn 1 cost = %v, want 0.05", r1.Usage.CostUSD)

	r2 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: r1.SessionID, Prompt: "t2"}))(t)
	tbFailIf(t, math.Abs(r2.Usage.CostUSD-0.03) > 1e-9, "turn 2 cost delta = %v, want 0.03", r2.Usage.CostUSD)

	r3 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: r1.SessionID, Prompt: "t3"}))(t)
	tbFailIf(t, r3.Usage.CostUSD != 0, "turn 3 rewound cost should clamp to 0, got %v", r3.Usage.CostUSD)

	// Cold resume without baseline and without Last must not misreport cumulative total as turn delta.
	rColdNoBase := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "th-cold-nobase", Prompt: "c1", NoPool: true}))(t)
	tbFailIf(t, rColdNoBase.Usage.InputTokens != 0 || !rColdNoBase.Usage.AggregatedOnly, "expected 0 InputTokens + AggregatedOnly on cold resume without baseline/Last, got %+v", rColdNoBase.Usage)

	// Cold resume WITH baseline from thread/resume computes exact delta.
	rColdWithBase := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "th-cold-withbase", Prompt: "c2", NoPool: true}))(t)
	tbFailIf(t, rColdWithBase.Usage.InputTokens != 2500 || rColdWithBase.Usage.CacheReadTokens != 1000 || math.Abs(rColdWithBase.Usage.CostUSD-0.04) > 1e-9, "expected exact cold-resume delta (2500 in, 1000 cache, $0.04), got %+v", rColdWithBase.Usage)
}

func TestOpenCodePoolReusedTokenAccountingAndIsoReaper(t *testing.T) {
	t.Parallel()
	// 1. Provider-aware InputIncludesCache + CacheWrite1hTokens.
	tbFailIf(t, !openCodeTokensInputIncludesCache("openai", "gpt-5.4", 0, 20000, 100, 15000, 0, 0), "expected openai with input>=cacheRead to set InputIncludesCache=true")
	tbFailIf(t, openCodeTokensInputIncludesCache("anthropic", "claude-opus-4-6", 0, 20000, 100, 15000, 0, 0), "expected anthropic to keep InputIncludesCache=false")
	tbFailIf(t, openCodeTokensInputIncludesCache("openai", "gpt-5.4", 0, 500, 100, 15000, 0, 0), "expected input<cacheRead to keep InputIncludesCache=false")
	tbFailIf(t, !openCodeTokensInputIncludesCache("custom", "x", 20100, 20000, 100, 15000, 0, 0), "expected total=input+output to infer InputIncludesCache=true")
	tbFailIf(t, clampCacheWrite1h(1000, 0, 800) != 800, "expected write_1h=800")
	tbFailIf(t, clampCacheWrite1h(500, 900) != 500, "expected write1h clamped to cacheWrite=500")

	// 2. PoolReused preserved in finishSuccess + step tokens with write_1h & InputIncludesCache.
	evCh := make(chan string, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/health" || r.URL.Path == "/api/info"):
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
			if fl != nil {
				fl.Flush()
			}
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-evCh:
					_, _ = w.Write([]byte(msg))
					if fl != nil {
						fl.Flush()
					}
				}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"oc-s1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/oc-s1/prompt":
			_, _ = w.Write([]byte(`{"data":{"executionID":"exec-1"}}`))
			go func() {
				evCh <- "data: {\"type\":\"session.step.ended\",\"data\":{\"sessionID\":\"oc-s1\",\"executionID\":\"exec-1\",\"providerID\":\"openai\",\"modelID\":\"gpt-5.4\",\"tokens\":{\"input\":10000,\"output\":200,\"cache\":{\"read\":8000,\"write\":1000,\"write_1h\":600}}}}\n\n"
				evCh <- "data: {\"type\":\"session.text.ended\",\"data\":{\"sessionID\":\"oc-s1\",\"executionID\":\"exec-1\",\"text\":\"done\"}}\n\n"
				evCh <- "data: {\"type\":\"session.execution.succeeded\",\"data\":{\"sessionID\":\"oc-s1\",\"executionID\":\"exec-1\"}}\n\n"
			}()
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()
	dir := t.TempDir()
	res1 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "oc-1", Workspace: dir}, Prompt: "first"}))(t)
	tbFailIf(t, !res1.Usage.InputIncludesCache || res1.Usage.CacheWrite1hTokens != 600, "unexpected OpenCode usage: %+v", res1.Usage)
	res2 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "oc-1", Workspace: dir}, SessionID: res1.SessionID, Prompt: "second"}))(t)
	tbFailIf(t, !res2.PoolReused, "expected PoolReused=true on warm OpenCode server reuse")

	// 3. isoPool idle reaper reaps idle servers and spares active ones.
	ttl := 50 * time.Millisecond
	isoH := NewOpenCodeHarness("")
	isoH.isoIdleTTL = &ttl
	defer isoH.Close()
	idleSrv := &ocServer{down: make(chan struct{}), inUse: 0, lastUsed: time.Now().Add(-time.Second)}
	busySrv := &ocServer{down: make(chan struct{}), inUse: 1, lastUsed: time.Now().Add(-time.Second)}
	isoH.isoPool["idle-bot"] = idleSrv
	isoH.isoPool["busy-bot"] = busySrv
	isoH.isolated[idleSrv] = struct{}{}
	isoH.isolated[busySrv] = struct{}{}

	isoH.reapIdleIsolated(time.Now())
	isoH.mu.Lock()
	_, idleStillPresent := isoH.isoPool["idle-bot"]
	_, busyStillPresent := isoH.isoPool["busy-bot"]
	isoH.mu.Unlock()
	tbFailIf(t, idleStillPresent || !idleSrv.isDown(), "expected idle isoPool server to be reaped")
	tbFailIf(t, !busyStillPresent || busySrv.isDown(), "expected active isoPool server to be spared")
}

func TestPiEmptySessionDirAndOver512ScanAndWarmEffortAndSystemPrompt(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()

	// 1. Empty session dir returns SessionResumeUnavailable (no silent cold fallback).
	emptyState := filepath.Join(dir, "empty-state")
	tbMust(t, os.MkdirAll(filepath.Join(emptyState, "sessions"), 0o700))
	hEmpty := NewPiHarnessWithStateDir(emptyState)
	hEmpty.binary = "/bin/echo"
	defer hEmpty.Close()
	_, err := hEmpty.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "pi-empty", Workspace: dir},
		SessionID: "nonexistent-sid",
		Prompt:    "hi",
	})
	tbFailIf(t, !errors.Is(err, ErrSessionResumeUnavailable), "expected SessionResumeUnavailable on empty session dir, got %v", err)

	// 2. Scan finds session beyond 512 files (both in subdir and root).
	bigDir := filepath.Join(dir, "big-sessions")
	subDir := filepath.Join(bigDir, "bucket")
	tbMust(t, os.MkdirAll(subDir, 0o700))
	for i := 0; i < 600; i++ {
		name := fmt.Sprintf("sess-%04d.jsonl", i)
		tbMust(t, os.WriteFile(filepath.Join(subDir, name), []byte("{}\n"), 0o600))
	}
	hasAny, found := piSessionScan(bigDir, "sess-0599")
	tbFailIf(t, !hasAny || !found, "expected piSessionScan to find file #600 without 512 cap, got hasAny=%v found=%v", hasAny, found)

	// 3. Warm proc honors effort change with same Model AND evicts on --append-system-prompt change.
	pidLog := filepath.Join(dir, "pi-pids.log")
	stdinLog := filepath.Join(dir, "pi-stdin.log")
	script := filepath.Join(dir, "fake-pi-warm.sh")
	sh := fmt.Sprintf(`#!/bin/sh
echo "$$" >> %q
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
    *'"type":"set_thinking_level"'*)
      printf '{"type":"response","id":"%%s","command":"set_thinking_level","success":true}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","provider":"anthropic","model":"claude-opus-4-6","content":[{"type":"text","text":"ok"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`, pidLog, stdinLog)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))

	stateDir := filepath.Join(dir, "pi-warm-state")
	tbMust(t, os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700))
	tbMust(t, os.WriteFile(filepath.Join(stateDir, "sessions", "sess-warm.jsonl"), []byte("{}\n"), 0o600))
	h := NewPiHarnessWithStateDir(stateDir)
	h.binary = script
	defer h.Close()

	bot := config.BotConfig{ID: "pi-warm", Workspace: dir, Model: "anthropic/claude-opus-4-6", ModelOptions: map[string]string{ModelOptionIDEffort: "low"}}
	r1 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "sess-warm", SystemPromptAppend: "sys A", Prompt: "t1"}))(t)
	tbFailIf(t, r1.PoolReused, "expected cold start on turn 1")

	// Same model, changed effort -> warm reuse + set_thinking_level RPC!
	bot.ModelOptions = map[string]string{ModelOptionIDEffort: "high"}
	r2 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "sess-warm", SystemPromptAppend: "sys A", Prompt: "t2"}))(t)
	tbFailIf(t, !r2.PoolReused, "expected warm reuse when only effort changed")
	stdinRaw := string(tbVal(os.ReadFile(stdinLog))(t))
	tbFailIf(t, !strings.Contains(stdinRaw, `"type":"set_thinking_level"`) || !strings.Contains(stdinRaw, `"level":"high"`), "expected set_thinking_level=high on warm proc:\n%s", stdinRaw)

	// Changed SystemPromptAppend -> pool eviction!
	r3 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: "sess-warm", SystemPromptAppend: "sys B", Prompt: "t3"}))(t)
	tbFailIf(t, r3.PoolReused || r3.PoolColdReason != "system_prompt_changed", "expected eviction on SystemPromptAppend change, got reused=%v reason=%q", r3.PoolReused, r3.PoolColdReason)
	pids := nonEmptyLines(t, pidLog)
	tbFailIf(t, len(pids) != 2, "expected 2 pi PIDs, got %d: %v", len(pids), pids)
}

func TestACPMCPOnlyPoolGuardNoDoubleInstructionsAndCleanInterrupt(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog := filepath.Join(dir, "acp-pids.log")
	promptLog := filepath.Join(dir, "acp-prompts.log")
	hangFlag := filepath.Join(dir, "acp-hang")
	script := filepath.Join(dir, "fake-acp-stab.sh")
	sh := fmt.Sprintf(`#!/bin/sh
echo "$$" >> %q
pending_id=""
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"sessionId":"acp-s1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '%%s\n' "$line" >> %q
      case "$line" in
        *hang_turn*)
          pending_id="$id"
          : > %q
          ;;
        *)
          printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
          printf '{"jsonrpc":"2.0","id":%%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          ;;
      esac
      ;;
    *'"method":"session/cancel"'*)
      if [ -n "$pending_id" ]; then
        printf '{"jsonrpc":"2.0","id":%%s,"result":{"stopReason":"cancelled"}}\n' "$pending_id"
        pending_id=""
      fi
      ;;
  esac
done
`, pidLog, promptLog, hangFlag)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))

	h := NewACPHarness(ACPOptions{Kind: "testacp", Label: "TestACP", Binaries: []string{script}})
	defer h.Close()

	bot := config.BotConfig{ID: "acp-1", Workspace: dir}
	r1 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:                bot,
		SystemPromptAppend: "acp-doctrine",
		MCPEnv:             map[string]string{"PEBBLE_API_TOKEN": "tok-1"},
		Prompt:             "first",
	}))(t)
	tbFailIf(t, r1.Text != "ok", "unexpected turn 1 text: %q", r1.Text)
	prompts := string(tbVal(os.ReadFile(promptLog))(t))
	tbFailIf(t, strings.Count(prompts, "[Pebble Platform Instructions]") != 1, "expected exactly 1 platform instructions block, got %d:\n%s", strings.Count(prompts, "[Pebble Platform Instructions]"), prompts)

	// MCPEnv-only change must NOT evict warm ACP proc.
	r2 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:       bot,
		SessionID: r1.SessionID,
		MCPEnv:    map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
		Prompt:    "second",
	}))(t)
	tbFailIf(t, !r2.PoolReused, "expected warm proc reuse on MCPEnv-only diff")

	// Clean interrupt keeps warm proc alive!
	ctx3, cancel3 := context.WithCancel(context.Background())
	go func() {
		deadline := time.Now().Add(10 * time.Second)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for time.Now().Before(deadline) {
			if _, err := os.Stat(hangFlag); err == nil {
				cancel3()
				return
			}
			<-tick.C
		}
		cancel3()
	}()
	_, err3 := h.RunTurn(ctx3, RunOptions{Bot: bot, SessionID: r1.SessionID, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2"}, Prompt: "hang_turn"})
	tbFailIf(t, err3 == nil, "expected cancelled turn 3 error")

	r4 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: r1.SessionID, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-2"}, Prompt: "after_cancel"}))(t)
	tbFailIf(t, !r4.PoolReused || r4.Text != "ok", "expected warm proc reuse after clean cancel, got reused=%v text=%q", r4.PoolReused, r4.Text)
	pids := nonEmptyLines(t, pidLog)
	tbFailIf(t, len(pids) != 1, "expected 1 ACP PID across all 4 turns, got %d: %v", len(pids), pids)
}

func TestACPAndDshDeterministicModelOptionsSorting(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	optLog := filepath.Join(dir, "opts.log")
	script := filepath.Join(dir, "fake-acp-opts.sh")
	sh := fmt.Sprintf(`#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"sessionId":"opt-s1","configOptions":[{"id":"a_opt","name":"A","type":"select","currentValue":"0","options":[{"value":"0"},{"value":"1"}]},{"id":"m_opt","name":"M","type":"select","currentValue":"0","options":[{"value":"0"},{"value":"1"}]},{"id":"z_opt","name":"Z","type":"select","currentValue":"0","options":[{"value":"0"},{"value":"1"}]}]}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      cfg=$(printf '%%s' "$line" | sed -n 's/.*"configId":"\([^"]*\)".*/\1/p')
      echo "$cfg" >> %q
      printf '{"jsonrpc":"2.0","id":%%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"opt-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`, optLog)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))

	want := []string{"a_opt", "m_opt", "z_opt"}
	optsMap := map[string]string{"z_opt": "1", "a_opt": "1", "m_opt": "1"}

	// Generic ACP
	acpH := NewACPHarness(ACPOptions{Kind: "testopt", Label: "TestOpt", Binaries: []string{script}})
	defer acpH.Close()
	_ = tbVal(acpH.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b-opt", Workspace: dir, ModelOptions: optsMap}, Prompt: "go"}))(t)
	gotACP := nonEmptyLines(t, optLog)
	tbFailIf(t, !reflect.DeepEqual(gotACP, want), "ACP config option order = %v, want %v", gotACP, want)

	// DSH
	tbMust(t, os.WriteFile(optLog, nil, 0o600))
	dshH := &DshHarness{binary: script}
	defer dshH.Close()
	_ = tbVal(dshH.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "d-opt", Workspace: dir, ModelOptions: optsMap}, Prompt: "go"}))(t)
	gotDSH := nonEmptyLines(t, optLog)
	tbFailIf(t, !reflect.DeepEqual(gotDSH, want), "DSH config option order = %v, want %v", gotDSH, want)
}

func TestDshBotEnvIsolationAndMCPEnvPropagation(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog := filepath.Join(dir, "dsh-pids.log")
	rpcLog := filepath.Join(dir, "dsh-rpc.log")
	script := filepath.Join(dir, "fake-dsh-env.sh")
	sh := fmt.Sprintf(`#!/bin/sh
printf 'PID=%%s CUSTOM=%%s\n' "$$" "${DSH_CUSTOM:-<unset>}" >> %q
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf 'NEW %%s\n' "$line" >> %q
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"sessionId":"dsh-s1"}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      printf 'RESUME %%s\n' "$line" >> %q
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"sessionId":"dsh-s1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"dsh-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`, pidLog, rpcLog, rpcLog)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))

	h := &DshHarness{binary: script}
	defer h.Close()

	// Turn 1: Bot.Env DSH_CUSTOM=v1, MCPEnv tok-1
	r1 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "dsh-1", Workspace: dir, Env: map[string]string{"DSH_CUSTOM": "v1"}},
		MCPCommand: []string{"pebble", "mcp"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "tok-1"},
		Prompt:     "t1",
	}))(t)
	tbFailIf(t, r1.SessionID != "dsh-s1", "unexpected sid: %q", r1.SessionID)

	// Turn 2: Same Bot.Env, rotated MCPEnv tok-2 -> re-opens session via session/resume on SAME conn with tok-2!
	r2 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "dsh-1", Workspace: dir, Env: map[string]string{"DSH_CUSTOM": "v1"}},
		SessionID:  r1.SessionID,
		MCPCommand: []string{"pebble", "mcp"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
		Prompt:     "t2",
	}))(t)
	tbFailIf(t, !r2.PoolReused, "expected same dshConn for same Bot.Env")

	// Turn 3: Different Bot.Env DSH_CUSTOM=v2 -> separate dshConn with DSH_CUSTOM=v2!
	_ = tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "dsh-2", Workspace: dir, Env: map[string]string{"DSH_CUSTOM": "v2"}},
		MCPCommand: []string{"pebble", "mcp"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
		Prompt:     "t3",
	}))(t)

	pidLines := nonEmptyLines(t, pidLog)
	tbFailIf(t, len(pidLines) != 2, "expected 2 dsh processes (one per Bot.Env), got %d:\n%v", len(pidLines), pidLines)
	tbFailIf(t, !strings.Contains(pidLines[0], "CUSTOM=v1") || !strings.Contains(pidLines[1], "CUSTOM=v2"), "Bot.Env not propagated to dsh processes: %v", pidLines)

	rpcRaw := string(tbVal(os.ReadFile(rpcLog))(t))
	tbFailIf(t, !strings.Contains(rpcRaw, "RESUME") || !strings.Contains(rpcRaw, "tok-2"), "expected MCPEnv update (tok-2) to propagate via session/resume:\n%s", rpcRaw)
}

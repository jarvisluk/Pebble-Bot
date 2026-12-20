package harness

import (
	"bot-hub/internal/config"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClaudeTurn1MCPNonblocking(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	envLog := filepath.Join(dir, "env.log")
	script := filepath.Join(dir, "fake-claude.sh")
	sh := fmt.Sprintf(`#!/bin/sh
printf 'NONBLOCK=%%s\n' "${MCP_CONNECTION_NONBLOCKING:-<unset>}" >> %q
while IFS= read -r line; do
  printf '{"type":"system","subtype":"init","session_id":"cl-t1"}\n'
  printf '{"type":"result","subtype":"success","session_id":"cl-t1","result":"ok"}\n'
done
`, envLog)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))

	h := &ClaudeHarness{binary: script}
	defer h.Close()

	// 1. Turn 1 with MCPCommand must set MCP_CONNECTION_NONBLOCKING=0 even when SessionID=="".
	res1 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "cl-t1-mcp", Workspace: dir},
		Prompt:     "hello",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp"},
		NoPool:     true,
	}))(t)
	tbFailIf(t, res1.Text != "ok", "unexpected turn 1 text: %q", res1.Text)

	// 2. TextOnly turn must NOT set MCP_CONNECTION_NONBLOCKING=0.
	res2 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "cl-t1-text", Workspace: dir},
		Prompt:     "hello",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp"},
		TextOnly:   true,
		NoPool:     true,
	}))(t)
	tbFailIf(t, res2.Text != "ok", "unexpected textOnly text: %q", res2.Text)

	// 3. Explicit MCP_CONNECTION_NONBLOCKING=1 is preserved on Turn 1.
	res3 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "cl-t1-explicit", Workspace: dir, Env: map[string]string{"MCP_CONNECTION_NONBLOCKING": "1"}},
		Prompt:     "hello",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp"},
		NoPool:     true,
	}))(t)
	tbFailIf(t, res3.Text != "ok", "unexpected explicit text: %q", res3.Text)

	lines := nonEmptyLines(t, envLog)
	if len(lines) != 3 {
		t.Fatalf("expected 3 env log lines, got %d: %v", len(lines), lines)
	}
	tbGotEq(t, lines[0], "NONBLOCK=0", "turn 1 with MCPCommand")
	tbGotEq(t, lines[1], "NONBLOCK=<unset>", "textOnly turn")
	tbGotEq(t, lines[2], "NONBLOCK=1", "explicit MCP_CONNECTION_NONBLOCKING=1")
}

func TestPiUsageInputIncludesCacheAnd1hWrite(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()

	// OpenAI model: input includes cached tokens.
	openaiScript := filepath.Join(dir, "fake-pi-openai.sh")
	tbMust(t, os.WriteFile(openaiScript, []byte(`#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*) printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id" ;;
    *'"type":"get_state"'*) printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{}}\n' "$id" ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","provider":"openai","model":"gpt-5.4","stopReason":"end_turn","content":[{"type":"text","text":"openai ok"}],"usage":{"input":20000,"output":150,"cacheRead":15000,"cacheWrite":0}}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`), 0o755))

	h1 := NewPiHarnessWithStateDir(filepath.Join(dir, "state1"))
	h1.binary = openaiScript
	defer h1.Close()
	r1 := tbVal(h1.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "pi-oai", Workspace: dir},
		Prompt: "hi",
		NoPool: true,
	}))(t)
	tbFailIf(t, !r1.Usage.InputIncludesCache, "expected openai pi usage InputIncludesCache=true, got %+v", r1.Usage)
	tbGotEq(t, r1.Usage.TotalInputTokens(), 20000, "openai TotalInputTokens")

	// Anthropic model: InputIncludesCache=false and 1h cache write parsed.
	claudeScript := filepath.Join(dir, "fake-pi-claude.sh")
	tbMust(t, os.WriteFile(claudeScript, []byte(`#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*) printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id" ;;
    *'"type":"get_state"'*) printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{}}\n' "$id" ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","provider":"anthropic","model":"claude-opus-4-6","stopReason":"end_turn","content":[{"type":"text","text":"claude ok"}],"usage":{"input":500,"output":100,"cacheRead":10000,"cacheWrite":4000,"cache_creation":{"ephemeral_1h_input_tokens":3000}}}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`), 0o755))

	h2 := NewPiHarnessWithStateDir(filepath.Join(dir, "state2"))
	h2.binary = claudeScript
	defer h2.Close()
	r2 := tbVal(h2.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "pi-ant", Workspace: dir},
		Prompt: "hi",
		NoPool: true,
	}))(t)
	tbFailIf(t, r2.Usage.InputIncludesCache, "expected anthropic pi usage InputIncludesCache=false, got %+v", r2.Usage)
	tbGotEq(t, r2.Usage.CacheWriteTokens, 4000, "anthropic CacheWriteTokens")
	tbGotEq(t, r2.Usage.CacheWrite1hTokens, 3000, "anthropic CacheWrite1hTokens")
	tbFailIf(t, r2.Usage.FirstStep == nil || r2.Usage.FirstStep.CacheWrite1hTokens != 3000, "expected FirstStep.CacheWrite1hTokens=3000, got %+v", r2.Usage.FirstStep)
}

func TestOpenCodeVariantPreservedOnSlashFallbackAndSteer(t *testing.T) {
	t.Parallel()
	// Unit check of applyOpenCodeVariant helper.
	body := map[string]any{"text": "hi"}
	applyOpenCodeVariant(body, config.BotConfig{ModelOptions: map[string]string{ModelOptionIDEffort: "HIGH"}})
	tbGotEq(t, body["variant"], any("high"), "applyOpenCodeVariant")

	// End-to-end check on slash fallback (404 on /command -> /prompt) AND mid-turn steer.
	var mu sync.Mutex
	var promptBodies []map[string]any
	eventCh := make(chan string, 16)
	firstPromptSent := make(chan struct{}, 1)
	steerReceived := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			_, _ = fmt.Fprint(w, "data: {\"type\":\"server.connected\",\"data\":{}}\n\n")
			if fl != nil {
				fl.Flush()
			}
			for {
				select {
				case <-r.Context().Done():
					return
				case ev := <-eventCh:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", ev)
					if fl != nil {
						fl.Flush()
					}
				}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"id":"oc-var-1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/oc-var-1/command":
			http.Error(w, "unknown command", http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/oc-var-1/prompt":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			promptBodies = append(promptBodies, b)
			n := len(promptBodies)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"executionId":"exec-1"}}`))
			if n == 1 {
				select {
				case firstPromptSent <- struct{}{}:
				default:
				}
			}
			if n == 2 {
				select {
				case steerReceived <- struct{}{}:
				default:
				}
				go func() {
					eventCh <- `{"type":"session.text.ended","data":{"sessionID":"oc-var-1","text":"done"}}`
					eventCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"oc-var-1"}}`
				}()
			}
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()

	steerCh := make(chan SteerRequest, 1)
	go func() {
		// Wait for initial slash fallback prompt to be sent, then send steer.
		select {
		case <-firstPromptSent:
		case <-time.After(3 * time.Second):
			return
		}
		resCh := make(chan error, 1)
		steerCh <- SteerRequest{Prompt: "steer msg", ResultCh: resCh}
		<-resCh
	}()

	res := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:           "oc-var",
			Workspace:    t.TempDir(),
			ModelOptions: map[string]string{ModelOptionIDEffort: "high"},
		},
		Prompt:  "/customslash arg",
		SteerCh: steerCh,
	}))(t)
	tbGotEq(t, res.Text, "done", "opencode slash+steer response")

	mu.Lock()
	defer mu.Unlock()
	if len(promptBodies) != 2 {
		t.Fatalf("expected 2 /prompt calls (slash fallback + steer), got %d", len(promptBodies))
	}
	tbGotEq(t, promptBodies[0]["variant"], any("high"), "slash fallback prompt variant")
	tbGotEq(t, promptBodies[1]["variant"], any("high"), "mid-turn steer prompt variant")
}

func TestCodexAppProcEffortSyncedAcrossTurns(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog := filepath.Join(dir, "pids.log")
	script := filepath.Join(dir, "mock-codex-effort")
	sh := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
echo "$$" >> %q
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*|*'"method":"thread/resume"'*)
      printf '{"id":%%s,"result":{"thread":{"id":"th-eff-1"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      printf '{"id":%%s,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"item/completed","params":{"threadId":"th-eff-1","item":{"type":"agentMessage","text":"ok"}}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-eff-1","turn":{"id":"turn-1","status":"completed"}}}\n'
      ;;
  esac
done
`, pidLog)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))

	h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: true}}
	defer h.Close()

	// Turn 1: empty effort
	r1 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "cx-eff", Workspace: dir, Model: "gpt-5.4"},
		Prompt: "t1",
	}))(t)
	tbFailIf(t, r1.PoolReused, "expected cold start on turn 1")

	// Turn 2: set effort=high -> reuses proc and syncs p.effort="high"
	r2 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cx-eff", Workspace: dir, Model: "gpt-5.4", ModelOptions: map[string]string{ModelOptionIDEffort: "high"}},
		SessionID: r1.SessionID,
		Prompt:    "t2",
	}))(t)
	tbFailIf(t, !r2.PoolReused, "expected warm proc reuse when upgrading effort to high")

	// Turn 3: clear effort ("") -> must evict proc instead of reusing stale high-effort proc!
	r3 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cx-eff", Workspace: dir, Model: "gpt-5.4"},
		SessionID: r1.SessionID,
		Prompt:    "t3",
	}))(t)
	tbFailIf(t, r3.PoolReused, "expected proc eviction when clearing effort after Turn 2 set effort=high")
	pids := nonEmptyLines(t, pidLog)
	tbFailIf(t, len(pids) != 2, "expected 2 codex PIDs (turn 1+2, then turn 3 respawn), got %d: %v", len(pids), pids)
}

func TestDeterministicIsolatedConfigAndPiExtensionPaths(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	cfgWS := t.TempDir()

	// OpenCode non-ephemeral isolated config uses deterministic dir across respawns.
	ocOpts := RunOptions{
		Bot:                config.BotConfig{ID: "oc-det", Workspace: ws},
		ConfigWorkspace:    cfgWS,
		SystemPromptAppend: "stable system instructions",
	}
	dir1, cfg1, _, err := buildIsolatedOpenCodeConfig(ocOpts)
	tbMust(t, err)
	defer os.RemoveAll(dir1)
	dir2, cfg2, _, err := buildIsolatedOpenCodeConfig(ocOpts)
	tbMust(t, err)
	tbGotEq(t, dir1, dir2, "deterministic opencode iso dir")
	tbGotEq(t, cfg1, cfg2, "deterministic opencode cfg path")
	tbFailIf(t, strings.Contains(filepath.Base(dir1), "pebble-oc-iso-"), "expected deterministic path without random MkdirTemp suffix, got %q", dir1)

	// Pi non-ephemeral pooled isolated agent dir uses deterministic dir and removeDir=false.
	piState := t.TempDir()
	piOpts := RunOptions{
		Bot:             config.BotConfig{ID: "pi-det", Workspace: ws},
		ConfigWorkspace: cfgWS,
		MCPCommand:      []string{"/usr/local/bin/pebble", "mcp"},
	}
	pDir1, _, rem1, err := buildIsolatedPiAgentDir(piOpts, false, false, piState)
	tbMust(t, err)
	pDir2, _, rem2, err := buildIsolatedPiAgentDir(piOpts, false, false, piState)
	tbMust(t, err)
	tbGotEq(t, pDir1, pDir2, "deterministic pi iso agent dir")
	tbFailIf(t, rem1 || rem2, "expected removeDir=false for pooled deterministic pi iso dir")
	tbFailIf(t, strings.Contains(filepath.Base(pDir1), "pebble-pi-iso-"), "expected deterministic pi iso dir, got %q", pDir1)
}

func TestPiAvoidMutationWithoutMCPPassesSessionDir(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	extWS := filepath.Join(dir, "ext-ws")
	cfgWS := filepath.Join(dir, "cfg-ws")
	stateDir := filepath.Join(dir, "state")
	tbMust(t, os.MkdirAll(extWS, 0o755))
	tbMust(t, os.MkdirAll(cfgWS, 0o755))
	argsLog := filepath.Join(dir, "args.log")
	script := filepath.Join(dir, "fake-pi-sess.sh")
	sh := fmt.Sprintf(`#!/bin/sh
echo "ARGS:$*" >> %q
sess_dir=""
sess_id=""
prev=""
for a in "$@"; do
  if [ "$prev" = "--session-dir" ]; then sess_dir="$a"; fi
  if [ "$prev" = "--session-id" ]; then sess_id="$a"; fi
  prev="$a"
done
if [ -n "$sess_dir" ] && [ -n "$sess_id" ]; then
  mkdir -p "$sess_dir"
  : > "$sess_dir/$sess_id.jsonl"
fi
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*) printf '{"type":"response","id":"%%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id" ;;
    *'"type":"get_state"'*) printf '{"type":"response","id":"%%s","command":"get_state","success":true,"data":{}}\n' "$id" ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`, argsLog)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))

	h := NewPiHarnessWithStateDir(stateDir)
	h.binary = script
	defer h.Close()

	// avoidMutation=true (external workspace != cfgWS), !strict, len(MCPCommand)==0
	r1 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:             config.BotConfig{ID: "pi-nomcp", Workspace: extWS},
		ConfigWorkspace: cfgWS,
		Prompt:          "turn 1",
		NoPool:          true,
	}))(t)
	tbGotEq(t, r1.Text, "ok", "turn 1 text")

	// Turn 2 cold resume must find session file in resolveSessionDir and NOT return SessionResumeUnavailable.
	r2 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:             config.BotConfig{ID: "pi-nomcp", Workspace: extWS},
		ConfigWorkspace: cfgWS,
		SessionID:       r1.SessionID,
		Prompt:          "turn 2",
		NoPool:          true,
	}))(t)
	tbGotEq(t, r2.Text, "ok", "turn 2 text")

	rawArgs := string(tbVal(os.ReadFile(argsLog))(t))
	tbFailIf(t, !strings.Contains(rawArgs, "--session-dir "+filepath.Join(stateDir, "sessions")), "expected --session-dir in pi args:\n%s", rawArgs)
}

func TestMCPEnvTransientKeysFilteredAndACPEnvFPAligned(t *testing.T) {
	t.Parallel()
	base := RunOptions{
		Bot:    config.BotConfig{ID: "b1", Workspace: "/tmp/ws"},
		MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1", "PEBBLE_HOP": "1", "PEBBLE_PROJECT_TARGET": "proj-a"},
	}
	next := RunOptions{
		Bot:    config.BotConfig{ID: "b1", Workspace: "/tmp/ws"},
		MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1", "PEBBLE_HOP": "2", "PEBBLE_PROJECT_TARGET": "proj-b"},
	}
	fp1 := computePoolEnvFingerprint(base, poolDigestBase|poolDigestIncludeMCP)
	fp2 := computePoolEnvFingerprint(next, poolDigestBase|poolDigestIncludeMCP)
	tbGotEq(t, fp1.Digest, fp2.Digest, "transient MCPEnv keys must not change pool env fingerprint")

	// ACPHarness refreshes session once on genuine MCPEnv change and aligns p.envFP.
	acquireShellSlot(t)
	dir := t.TempDir()
	resumeLog := filepath.Join(dir, "resume.log")
	script := filepath.Join(dir, "fake-acp-mcp.sh")
	sh := fmt.Sprintf(`#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"sessionId":"acp-mcp-1"}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      echo "RESUME" >> %q
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"sessionId":"acp-mcp-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`, resumeLog)
	tbMust(t, os.WriteFile(script, []byte(sh), 0o755))

	h := NewACPHarness(ACPOptions{Kind: "testacpmcp", Label: "TestACPMCP", Binaries: []string{script}})
	defer h.Close()

	bot := config.BotConfig{ID: "acp-mcp", Workspace: dir}
	r1 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:        bot,
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "tok-1"},
		Prompt:     "t1",
	}))(t)
	// Turn 2: genuine MCPEnv diff -> reuses proc, refreshes session once, updates p.envFP.
	r2 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:        bot,
		SessionID:  r1.SessionID,
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
		Prompt:     "t2",
	}))(t)
	tbFailIf(t, !r2.PoolReused, "expected warm proc reuse on MCPEnv diff")
	// Turn 3: same tok-2 -> p.envFP is already aligned, so NO second session/resume!
	r3 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:        bot,
		SessionID:  r1.SessionID,
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "tok-2"},
		Prompt:     "t3",
	}))(t)
	tbFailIf(t, !r3.PoolReused, "expected warm proc reuse on turn 3")
	resumes := nonEmptyLines(t, resumeLog)
	tbFailIf(t, len(resumes) != 1, "expected exactly 1 session/resume refresh, got %d", len(resumes))
}

func TestCacheTelemetryAnd1hWritePricing(t *testing.T) {
	t.Parallel()

	// 8a. acpInputIncludesCacheWithModel fallback when totalTokens==0 + 1h cache write parsing.
	tbFailIf(t, !acpInputIncludesCacheWithModel("openai", "gpt-5.4", 0, 20000, 100, 15000, 0, 0), "expected openai fallback InputIncludesCache=true when totalTokens=0")
	tbFailIf(t, acpInputIncludesCacheWithModel("anthropic", "claude-opus-4-6", 0, 20000, 100, 15000, 0, 0), "expected anthropic fallback InputIncludesCache=false when totalTokens=0")
	pr := parseACPPromptResult(json.RawMessage(`{"stopReason":"end_turn","usage":{"inputTokens":20000,"outputTokens":200,"cachedReadTokens":15000,"cachedWriteTokens":4000,"ephemeral_1h_input_tokens":3000}}`))
	uOAI := pr.toUsageForModel(0, 0, false, "openai", "gpt-5.4")
	tbFailIf(t, !uOAI.InputIncludesCache, "expected toUsageForModel openai InputIncludesCache=true")
	tbGotEq(t, uOAI.CacheWrite1hTokens, 3000, "acp CacheWrite1hTokens")

	// 8b. EstimateUsageCostUSD bills 1h cache writes at 2x input rate on Anthropic.
	// claude-opus-4.6: Input=5, Output=25, CacheRead=0.50, CacheWrite5m=6.25, CacheWrite1h=10.00
	costMixed := EstimateUsageCostUSD("claude-opus-4.6", Usage{
		InputTokens:        1_000_000,
		CacheWriteTokens:   1_000_000,
		CacheWrite1hTokens: 400_000, // 600k @ 6.25 + 400k @ 10.00 = 3.75 + 4.00 = 7.75; + 1M input @ 5 = 12.75
	})
	if math.Abs(costMixed-12.75) > 1e-9 {
		t.Fatalf("EstimateUsageCostUSD mixed 5m+1h = %.6f, want 12.75", costMixed)
	}
	costAll1h := EstimateUsageCostUSD("claude-opus-4.6", Usage{
		CacheWriteTokens:   1_000_000,
		CacheWrite1hTokens: 1_000_000, // 1M @ 10.00
	})
	if math.Abs(costAll1h-10.0) > 1e-9 {
		t.Fatalf("EstimateUsageCostUSD all 1h = %.6f, want 10.0", costAll1h)
	}

	// 8c. Agy stream-json: infers InputIncludesCache and guards cold resume without baseline.
	acquireShellSlot(t)
	dir := t.TempDir()
	agyScript := filepath.Join(dir, "fake-agy-stream.sh")
	tbMust(t, os.WriteFile(agyScript, []byte(`#!/bin/sh
n=0
while IFS= read -r line; do
  n=$((n+1))
  if [ "$n" -eq 1 ]; then
    echo '{"event":"result","result":{"conversation_id":"conv-agy-1","status":"SUCCESS","model":"gemini-3-pro","response":"t1","usage":{"input_tokens":10000,"output_tokens":100,"cache_read_tokens":8000,"cache_write_tokens":0}}}'
  else
    echo '{"event":"result","result":{"conversation_id":"conv-agy-1","status":"SUCCESS","model":"gemini-3-pro","response":"t2","usage":{"input_tokens":15000,"output_tokens":150,"cache_read_tokens":12000,"cache_write_tokens":0}}}'
  fi
done
`), 0o755))
	ah := &AgyHarness{binary: agyScript, acpSupported: map[string]bool{agyScript: false}}
	defer ah.Close()

	// Fresh turn: InputIncludesCache=true for gemini with input>=cacheRead
	ar1 := tbVal(ah.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "agy-t1", Workspace: dir, Model: "gemini-3-pro"},
		Prompt: "hi",
		NoPool: true,
	}))(t)
	tbFailIf(t, !ar1.Usage.InputIncludesCache, "expected agy gemini InputIncludesCache=true, got %+v", ar1.Usage)
	tbGotEq(t, ar1.Usage.TotalInputTokens(), 10000, "agy gemini TotalInputTokens")

	// Cold resume without baseline: guarded (AggregatedOnly=true, tokens zeroed, baseline seeded for next turn)
	arCold := tbVal(ah.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "agy-cold", Workspace: dir, Model: "gemini-3-pro"},
		SessionID: "conv-agy-1",
		Prompt:    "resume",
	}))(t)
	tbFailIf(t, !arCold.Usage.AggregatedOnly || arCold.Usage.InputTokens != 0 || arCold.Usage.CacheReadTokens != 0, "expected cold resume without baseline to zero cumulative tokens, got %+v", arCold.Usage)
	// Next warm turn on same proc uses seeded baseline -> delta = (5000, 50, 4000)
	arWarm := tbVal(ah.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "agy-cold", Workspace: dir, Model: "gemini-3-pro"},
		SessionID: "conv-agy-1",
		Prompt:    "next",
	}))(t)
	tbFailIf(t, arWarm.Usage.InputTokens != 5000 || arWarm.Usage.CacheReadTokens != 4000 || !arWarm.Usage.InputIncludesCache, "expected warm turn delta after cold resume, got %+v", arWarm.Usage)

	// 8d. Codex cold resume with Last==nil and multiple Total updates preserves cumulative delta.
	cxScript := filepath.Join(dir, "mock-codex-cold")
	tbMust(t, os.WriteFile(cxScript, []byte(`#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*) printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id" ;;
    *'"method":"thread/resume"'*) printf '{"id":%s,"result":{"thread":{"id":"th-cold-1"}}}\n' "$id" ;;
    *'"method":"turn/start"'*)
      printf '{"id":%s,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"total":{"inputTokens":20000,"cachedInputTokens":15000,"outputTokens":400}}}}\n'
      printf '{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"total":{"inputTokens":26000,"cachedInputTokens":20000,"outputTokens":550}}}}\n'
      printf '{"method":"item/completed","params":{"threadId":"th-cold-1","item":{"type":"agentMessage","text":"ok"}}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-cold-1","turn":{"id":"turn-1","status":"completed"}}}\n'
      ;;
  esac
done
`), 0o755))
	ch := &CodexHarness{binary: cxScript, appServerSupported: map[string]bool{cxScript: true}}
	defer ch.Close()
	cxRes := tbVal(ch.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cx-cold", Workspace: dir, Model: "gpt-5.4"},
		SessionID: "th-cold-1",
		Prompt:    "resume",
		NoPool:    true,
	}))(t)
	tbFailIf(t, cxRes.Usage.InputTokens != 6000 || cxRes.Usage.OutputTokens != 150 || cxRes.Usage.CacheReadTokens != 5000, "expected codex cold-resume cumulative delta (6000,150,5000), got %+v", cxRes.Usage)

	// 8e. Claude sidechain/subagent usage does not make turn totals inconsistent with main-thread steps.
	clScript := filepath.Join(dir, "mock-claude-sidechain")
	tbMust(t, os.WriteFile(clScript, []byte(`#!/bin/sh
while IFS= read -r line; do
  case "$line" in
    *'"type":"user"'*)
      printf '{"type":"assistant","session_id":"cl-sc","message":{"id":"m1","model":"claude-opus-4-6","content":[{"type":"tool_use","name":"Agent"}],"usage":{"input_tokens":500,"output_tokens":100,"cache_read_input_tokens":80000,"cache_creation_input_tokens":500}}}\n'
      printf '{"type":"assistant","session_id":"cl-sc","parent_tool_use_id":"toolu_1","isSidechain":true,"message":{"id":"sub1","model":"claude-haiku-4-5","content":[{"type":"text","text":"sub"}],"usage":{"input_tokens":200,"output_tokens":50,"cache_read_input_tokens":7000,"cache_creation_input_tokens":100}}}\n'
      printf '{"type":"assistant","session_id":"cl-sc","message":{"id":"m2","model":"claude-opus-4-6","content":[{"type":"text","text":"done"}],"usage":{"input_tokens":300,"output_tokens":120,"cache_read_input_tokens":82000,"cache_creation_input_tokens":700}}}\n'
      printf '{"type":"result","session_id":"cl-sc","is_error":false,"result":"done","total_cost_usd":0.10,"usage":{"input_tokens":1000,"output_tokens":270,"cache_read_input_tokens":169000,"cache_creation_input_tokens":1300}}\n'
      ;;
  esac
done
`), 0o755))
	clH := &ClaudeHarness{binary: clScript}
	defer clH.Close()
	clRes := tbVal(clH.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "cl-sc", Workspace: dir, Model: "opus"},
		Prompt: "go",
		NoPool: true,
	}))(t)
	tbFailIf(t, clRes.Usage.InputTokens != 800 || clRes.Usage.OutputTokens != 220 || clRes.Usage.CacheReadTokens != 162000 || clRes.Usage.CacheWriteTokens != 1200, "expected claude turn usage consistent with main-thread steps (800,220,162000,1200), got %+v", clRes.Usage)
}

func TestOpenCodeSeedsAppliedModelAndAgentFromSessionGet(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	modelPosts, agentPosts := 0, 0
	eventCh := make(chan string, 8)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			_, _ = fmt.Fprint(w, "data: {\"type\":\"server.connected\",\"data\":{}}\n\n")
			if fl != nil {
				fl.Flush()
			}
			for {
				select {
				case <-r.Context().Done():
					return
				case ev := <-eventCh:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", ev)
					if fl != nil {
						fl.Flush()
					}
				}
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/oc-restart-1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"id":"oc-restart-1","model":{"providerID":"anthropic","modelID":"claude-sonnet-4-5"},"agent":"plan"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/oc-restart-1/model":
			mu.Lock()
			modelPosts++
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/oc-restart-1/agent":
			mu.Lock()
			agentPosts++
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/oc-restart-1/prompt":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"executionId":"e1"}}`))
			go func() {
				eventCh <- `{"type":"session.text.ended","data":{"sessionID":"oc-restart-1","text":"resumed"}}`
				eventCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"oc-restart-1"}}`
			}()
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	// Fresh harness (simulating hub restart with empty h.applied / h.appliedAgent)
	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()

	res := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:        "oc-seed",
			Workspace: t.TempDir(),
			Model:     "anthropic/claude-sonnet-4-5",
			Agent:     "plan",
		},
		SessionID: "oc-restart-1",
		Prompt:    "continue",
	}))(t)
	tbGotEq(t, res.Text, "resumed", "resumed text")

	mu.Lock()
	defer mu.Unlock()
	tbGotEq(t, modelPosts, 0, "redundant /model POSTs after hub restart")
	tbGotEq(t, agentPosts, 0, "redundant /agent POSTs after hub restart")
}

func TestACPPoolChecksBinaryAndReadOnlyPaths(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	pidLog := filepath.Join(dir, "pids.log")
	mkScript := func(name string) string {
		p := filepath.Join(dir, name)
		sh := fmt.Sprintf(`#!/bin/sh
echo "%s:$$" >> %q
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*) printf '{"jsonrpc":"2.0","id":%%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}\n' "$id" ;;
    *'"method":"session/new"'*|*'"method":"session/resume"'*) printf '{"jsonrpc":"2.0","id":%%s,"result":{"sessionId":"acp-bin-1"}}\n' "$id" ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`, name, pidLog)
		tbMust(t, os.WriteFile(p, []byte(sh), 0o755))
		return p
	}
	bin1 := mkScript("acp-bin-1.sh")
	bin2 := mkScript("acp-bin-2.sh")
	ro1 := filepath.Join(dir, "ro1")
	ro2 := filepath.Join(dir, "ro2")
	tbMust(t, os.MkdirAll(ro1, 0o755))
	tbMust(t, os.MkdirAll(ro2, 0o755))

	h := NewACPHarness(ACPOptions{Kind: "testacpbin", Label: "TestACPBin", Binaries: []string{bin1}})
	defer h.Close()

	bot := config.BotConfig{ID: "acp-b", Workspace: dir}
	r1 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:           bot,
		ReadOnlyPaths: []string{ro1},
		Prompt:        "t1",
	}))(t)
	// Same binary and subset ReadOnlyPaths -> reuses pooled proc.
	r2 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:           bot,
		SessionID:     r1.SessionID,
		ReadOnlyPaths: []string{ro1},
		Prompt:        "t2",
	}))(t)
	tbFailIf(t, !r2.PoolReused, "expected reuse with same binary and ReadOnlyPaths")

	// Ungranted ReadOnlyPath -> must evict!
	r3 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:           bot,
		SessionID:     r1.SessionID,
		ReadOnlyPaths: []string{ro1, ro2},
		Prompt:        "t3",
	}))(t)
	tbFailIf(t, r3.PoolReused, "expected eviction when ReadOnlyPaths expands")

	// Different binary -> must evict!
	h.opts.Binaries = []string{bin2}
	r4 := tbVal(h.RunTurn(context.Background(), RunOptions{
		Bot:           bot,
		SessionID:     r1.SessionID,
		ReadOnlyPaths: []string{ro1, ro2},
		Prompt:        "t4",
	}))(t)
	tbFailIf(t, r4.PoolReused, "expected eviction when ACP binary changes")

	pids := nonEmptyLines(t, pidLog)
	tbFailIf(t, len(pids) != 3, "expected 3 ACP spawns (initial, ro2 change, bin2 change), got %d: %v", len(pids), pids)
	tbFailIf(t, !strings.HasPrefix(pids[2], "acp-bin-2.sh:"), "expected 3rd spawn to use bin2, got %q", pids[2])
}

func TestPromptAndPoolFingerprintDeterminism(t *testing.T) {
	t.Parallel()

	makeShuffledMap := func(rng *rand.Rand, pairs [][2]string) map[string]string {
		perm := append([][2]string(nil), pairs...)
		rng.Shuffle(len(perm), func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })
		out := make(map[string]string, len(perm))
		for _, kv := range perm {
			out[kv[0]] = kv[1]
		}
		return out
	}

	botPairs := [][2]string{
		{"ALPHA", "1"}, {"BETA", "two"}, {"GAMMA", "3"}, {"DELTA", "four"}, {"ZETA", "6"},
	}
	mcpPairs := [][2]string{
		{"PEBBLE_API_TOKEN", "tok-stable"}, {"PEBBLE_MCP_ROLE", "coordinator"}, {"PEBBLE_BOT_ID", "eval-bot"},
	}
	extraPairs := [][2]string{
		{"CUSTOM_A", "x"}, {"CUSTOM_B", "y"}, {"CUSTOM_C", "z"},
	}

	baseOpts := RunOptions{
		Bot: config.BotConfig{
			ID:        "det-bot",
			Workspace: "/tmp/det-ws",
			Env:       makeShuffledMap(rand.New(rand.NewSource(1)), botPairs),
		},
		MCPEnv:                  makeShuffledMap(rand.New(rand.NewSource(2)), mcpPairs),
		ExtraEnv:                makeShuffledMap(rand.New(rand.NewSource(3)), extraPairs),
		ContextWindowTokens:     200000,
		AutoCompactThresholdPct: 75,
	}
	scope := poolDigestBase | poolDigestIncludeWindow | poolDigestIncludeMCP
	baseFP := computePoolEnvFingerprint(baseOpts, scope)

	for seed := int64(10); seed < 25; seed++ {
		rng := rand.New(rand.NewSource(seed))
		opts := baseOpts
		opts.Bot.Env = makeShuffledMap(rng, botPairs)
		opts.MCPEnv = makeShuffledMap(rng, mcpPairs)
		opts.ExtraEnv = makeShuffledMap(rng, extraPairs)
		gotFP := computePoolEnvFingerprint(opts, scope)
		tbGotEq(t, gotFP.Digest, baseFP.Digest, "pool env fingerprint digest under randomized map insertion order")
	}

	// Deterministic isolated OpenCode config JSON bytes must match across repeated builds
	// and contain zero volatile RFC3339 timestamps or UUIDs.
	ws := t.TempDir()
	cfgWS := t.TempDir()
	ocOpts := RunOptions{
		Bot:                config.BotConfig{ID: "oc-prefix-det", Workspace: ws},
		ConfigWorkspace:    cfgWS,
		SystemPromptAppend: "stable system prefix rules",
		MCPCommand:         []string{"/usr/local/bin/pebble", "mcp"},
		MCPEnv:             makeShuffledMap(rand.New(rand.NewSource(7)), mcpPairs),
	}
	dir1, cfg1, _, err := buildIsolatedOpenCodeConfig(ocOpts)
	tbMust(t, err)
	defer os.RemoveAll(dir1)
	raw1 := tbVal(os.ReadFile(cfg1))(t)

	ocOpts2 := ocOpts
	ocOpts2.MCPEnv = makeShuffledMap(rand.New(rand.NewSource(99)), mcpPairs)
	dir2, cfg2, _, err := buildIsolatedOpenCodeConfig(ocOpts2)
	tbMust(t, err)
	raw2 := tbVal(os.ReadFile(cfg2))(t)

	tbGotEq(t, dir1, dir2, "deterministic opencode dir")
	tbGotEq(t, cfg1, cfg2, "deterministic opencode config path")
	tbFailIf(t, !bytes.Equal(raw1, raw2), "opencode isolated config bytes diverged across shuffled MCPEnv:\nrun1:\n%s\nrun2:\n%s", raw1, raw2)

	rfc3339 := regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})`)
	uuidRe := regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\b`)
	tbFailIf(t, rfc3339.Match(raw1), "unexpected RFC3339 timestamp in opencode isolated config: %s", raw1)
	tbFailIf(t, uuidRe.Match(raw1), "unexpected UUID in opencode isolated config: %s", raw1)
}

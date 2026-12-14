package harness

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/config"
)

func TestUsageTotalInputTokens(t *testing.T) {
	t.Parallel()
	uExclusive := Usage{
		InputTokens:      1200,
		CacheReadTokens:  18000,
		CacheWriteTokens: 4000,
	}
	if got := uExclusive.TotalInputTokens(); got != 23200 {
		t.Fatalf("exclusive TotalInputTokens = %d, want 23200", got)
	}

	uInclusive := Usage{
		InputTokens:        20000,
		CacheReadTokens:    16000,
		InputIncludesCache: true,
	}
	if got := uInclusive.TotalInputTokens(); got != 20000 {
		t.Fatalf("inclusive TotalInputTokens = %d, want 20000", got)
	}

	uInclusiveClamp := Usage{
		InputTokens:        500,
		CacheReadTokens:    800,
		InputIncludesCache: true,
	}
	if got := uInclusiveClamp.TotalInputTokens(); got != 800 {
		t.Fatalf("inclusive clamped TotalInputTokens = %d, want 800", got)
	}
}

func TestClassifyToolKindSearchHistory(t *testing.T) {
	t.Parallel()
	if got := ClassifyToolKind("search_history"); got != "read" {
		t.Fatalf("ClassifyToolKind(search_history) = %q, want read", got)
	}
}

func TestClaudeTelemetryProviderAndNoPoolTwoTurnProbe(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	argsLog := filepath.Join(tmp, "args.log")
	fakeClaude := filepath.Join(tmp, "claude")
	script := `#!/bin/sh
echo "ARGS:$*" >> "` + argsLog + `"
while IFS= read -r line; do
  case "$line" in
    *'"type":"user"'*)
      printf '{"type":"system","subtype":"init","session_id":"cl-probe-1","model":"claude-sonnet-4-5-20250929"}\n'
      printf '{"type":"assistant","session_id":"cl-probe-1","message":{"model":"claude-sonnet-4-5-20250929","content":[{"type":"text","text":"OK"}]}}\n'
      printf '{"type":"result","session_id":"cl-probe-1","is_error":false,"result":"OK","total_cost_usd":0.02,"usage":{"input_tokens":400,"output_tokens":10,"cache_read_input_tokens":3800,"cache_creation_input_tokens":600}}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()

	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:        "probe-claude",
			Workspace: ws,
			Model:     "sonnet",
			Env:       map[string]string{"ANTHROPIC_BASE_URL": "https://relay.example.com:8443/v1"},
		},
		Prompt: "warm",
		NoPool: true,
	})
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if res1.Provider != "relay.example.com:8443" {
		t.Fatalf("Provider = %q, want relay.example.com:8443", res1.Provider)
	}
	if res1.Model != "claude-sonnet-4-5-20250929" {
		t.Fatalf("Model = %q, want claude-sonnet-4-5-20250929", res1.Model)
	}
	if res1.Usage.CacheReadTokens != 3800 || res1.Usage.CacheWriteTokens != 600 || res1.Usage.InputIncludesCache {
		t.Fatalf("unexpected usage: %+v", res1.Usage)
	}
	if res1.Usage.TotalInputTokens() != 4800 {
		t.Fatalf("TotalInputTokens = %d, want 4800", res1.Usage.TotalInputTokens())
	}

	res2, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:        "probe-claude",
			Workspace: ws,
			Model:     "sonnet",
		},
		SessionID: res1.SessionID,
		Prompt:    "check",
		NoPool:    true,
	})
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if res2.Provider != "anthropic" {
		t.Fatalf("default Provider = %q, want anthropic", res2.Provider)
	}

	h.pool.mu.Lock()
	poolLen := len(h.pool.entries)
	h.pool.mu.Unlock()
	if poolLen != 0 {
		t.Fatalf("expected NoPool turns to leave pool empty, got %d entries", poolLen)
	}

	rawArgs, _ := os.ReadFile(argsLog)
	argsText := string(rawArgs)
	if strings.Contains(argsText, "--no-session-persistence") {
		t.Fatalf("NoPool probe must not disable session persistence:\n%s", argsText)
	}
	if !strings.Contains(argsText, "--resume cl-probe-1") {
		t.Fatalf("expected turn 2 to pass --resume cl-probe-1:\n%s", argsText)
	}
}

func TestPiMultiProviderTelemetryAndNoPool(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.log")
	script := filepath.Join(dir, "fake-pi.sh")
	sh := `#!/bin/sh
echo "ARGS:$*" >> "` + argsLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      if printf '%s' "$line" | grep -q "via_openrouter"; then
        printf '{"type":"message_end","message":{"role":"assistant","provider":"openrouter","model":"anthropic/claude-sonnet-4-5","content":[{"type":"text","text":"OK"}],"usage":{"input":200,"output":8,"cacheRead":4100,"cacheWrite":300,"cost":{"total":0.005}}}}\n'
      else
        printf '{"type":"message_end","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-4-5","content":[{"type":"text","text":"OK"}],"usage":{"input":150,"output":6,"cacheRead":0,"cacheWrite":4300,"cost":{"total":0.012}}}}\n'
      fi
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
	defer h.Close()

	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "pi-probe", Workspace: dir, Model: "openrouter/anthropic/claude-sonnet-4-5"},
		Prompt: "via_openrouter",
		NoPool: true,
	})
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if res1.Provider != "openrouter" || res1.Model != "anthropic/claude-sonnet-4-5" {
		t.Fatalf("unexpected provider/model: %q / %q", res1.Provider, res1.Model)
	}
	if res1.Usage.CacheReadTokens != 4100 || res1.Usage.CacheWriteTokens != 300 || res1.Usage.TotalInputTokens() != 4600 {
		t.Fatalf("unexpected usage: %+v", res1.Usage)
	}
	if res1.SessionID == "" {
		t.Fatalf("expected non-empty SessionID for NoPool turn")
	}

	res2, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "pi-probe", Workspace: dir, Model: "anthropic/claude-sonnet-4-5"},
		SessionID: res1.SessionID,
		Prompt:    "via_anthropic",
		NoPool:    true,
	})
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if res2.Provider != "anthropic" || res2.Model != "claude-sonnet-4-5" || res2.Usage.CacheWriteTokens != 4300 {
		t.Fatalf("unexpected turn 2 result: %+v", res2)
	}

	h.pool.mu.Lock()
	poolLen := len(h.pool.entries)
	h.pool.mu.Unlock()
	if poolLen != 0 {
		t.Fatalf("expected empty pi pool after NoPool turns, got %d", poolLen)
	}

	rawArgs, _ := os.ReadFile(argsLog)
	if strings.Contains(string(rawArgs), "--no-session") || !strings.Contains(string(rawArgs), "--session-id "+res1.SessionID) {
		t.Fatalf("unexpected pi NoPool args:\n%s", rawArgs)
	}
}

func TestOpenCodeCacheWriteProviderAndCleanupSession(t *testing.T) {
	t.Parallel()
	evCh := make(chan string, 16)
	var (
		mu      sync.Mutex
		deleted []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = fmt.Fprintf(w, "data: {\"type\":\"server.connected\",\"data\":{}}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-evCh:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
					if flusher != nil {
						flusher.Flush()
					}
				}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_probe_1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_probe_1/prompt":
			_, _ = w.Write([]byte(`{}`))
			evCh <- `{"type":"session.step.ended","data":{"sessionID":"ses_probe_1","providerID":"openrouter","modelID":"anthropic/claude-sonnet-4-5","cost":0.01,"tokens":{"input":300,"output":15,"cache":{"read":3200,"write":900}}}}`
			evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_probe_1","text":"OK"}}`
			evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_probe_1"}}`
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_probe_1":
			mu.Lock()
			deleted = append(deleted, r.URL.Path)
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()

	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "oc-1", Workspace: t.TempDir(), Model: "anthropic/claude-sonnet-4-5"},
		Prompt: "ping",
		NoPool: true,
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Provider != "openrouter" || res.Model != "anthropic/claude-sonnet-4-5" {
		t.Fatalf("unexpected provider/model: %q / %q", res.Provider, res.Model)
	}
	if res.Usage.CacheReadTokens != 3200 || res.Usage.CacheWriteTokens != 900 || res.Usage.TotalInputTokens() != 4400 {
		t.Fatalf("unexpected usage: %+v", res.Usage)
	}

	if err := h.CleanupSession(context.Background(), res.SessionID); err != nil {
		t.Fatalf("CleanupSession failed: %v", err)
	}
	mu.Lock()
	delCount := len(deleted)
	mu.Unlock()
	if delCount != 1 {
		t.Fatalf("expected 1 DELETE call, got %d", delCount)
	}
}

func TestCodexInputIncludesCacheAndProvider(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "mock-codex")
	body := `#!/bin/sh
cat >/dev/null
echo '{"type":"thread.started","thread_id":"th-cache-1","model":"gpt-5.4"}'
echo '{"type":"item.completed","item":{"id":"i1","type":"agent_message","text":"OK"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":5000,"output_tokens":12,"cached_input_tokens":4200}}'
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: false}}
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:        "cx-1",
			Workspace: dir,
			Model:     "gpt-5.4",
		},
		Prompt: "ping",
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if !res.Usage.InputIncludesCache {
		t.Fatalf("expected Codex InputIncludesCache == true")
	}
	if res.Usage.TotalInputTokens() != 5000 {
		t.Fatalf("TotalInputTokens = %d, want 5000", res.Usage.TotalInputTokens())
	}
	if res.Provider != "openai" || res.Model != "gpt-5.4" {
		t.Fatalf("unexpected provider/model: %q / %q", res.Provider, res.Model)
	}
}

func TestAgyAndDshTelemetryAndCleanup(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	fakeAgy := filepath.Join(tmp, "agy")
	agyScript := `#!/bin/sh
while IFS= read -r line; do
  echo '{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","model":"gemini-4-neon-high","response":"OK","usage":{"input_tokens":300,"output_tokens":10,"cache_read_tokens":2000,"cache_write_tokens":500}}}'
done
`
	if err := os.WriteFile(fakeAgy, []byte(agyScript), 0o755); err != nil {
		t.Fatal(err)
	}
	ah := &AgyHarness{binary: fakeAgy, acpSupported: map[string]bool{fakeAgy: false}}
	defer ah.Close()

	ares, err := ah.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "agy-p", Workspace: ws, Model: "gemini-4-neon-high"},
		Prompt: "hi",
		NoPool: true,
	})
	if err != nil {
		t.Fatalf("Agy RunTurn failed: %v", err)
	}
	if ares.Provider != "google" || ares.Model != "gemini-4-neon-high" || ares.Usage.InputIncludesCache ||
		ares.Usage.CacheReadTokens != 2000 || ares.Usage.CacheWriteTokens != 500 || ares.Usage.TotalInputTokens() != 2800 {
		t.Fatalf("unexpected agy result: %+v", ares)
	}

	fakeAgyClaude := filepath.Join(tmp, "agy-claude")
	agyClaudeScript := `#!/bin/sh
while IFS= read -r line; do
  echo '{"event":"result","result":{"conversation_id":"conv-2","status":"SUCCESS","model":"claude-opus-4-6","response":"OK","usage":{"input_tokens":200,"output_tokens":10,"cache_read_tokens":1500,"cache_write_tokens":300}}}'
done
`
	if err := os.WriteFile(fakeAgyClaude, []byte(agyClaudeScript), 0o755); err != nil {
		t.Fatal(err)
	}
	ahClaude := &AgyHarness{binary: fakeAgyClaude, acpSupported: map[string]bool{fakeAgyClaude: false}}
	defer ahClaude.Close()
	acRes, err := ahClaude.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "agy-c", Workspace: ws, Model: "claude-opus-4-6"},
		Prompt: "hi",
		NoPool: true,
	})
	if err != nil {
		t.Fatalf("Agy claude RunTurn failed: %v", err)
	}
	if acRes.Provider != "anthropic" || acRes.Model != "claude-opus-4-6" {
		t.Fatalf("expected agy claude provider=anthropic model=claude-opus-4-6, got %q / %q", acRes.Provider, acRes.Model)
	}
	for model, wantProv := range map[string]string{
		"claude-sonnet-4-5": "anthropic",
		"gpt-5.4":           "openai",
		"o3-mini":           "openai",
		"deepseek-v3":       "deepseek",
		"grok-4":            "xai",
		"gemini-2.5-pro":    "google",
		"":                  "google",
	} {
		if got := inferAgyProvider(model); got != wantProv {
			t.Fatalf("inferAgyProvider(%q) = %q, want %q", model, got, wantProv)
		}
	}

	fakeDsh := filepath.Join(tmp, "dsh")
	dshScript := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-dsh-probe"}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-dsh-probe","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"OK"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","usage":{"inputTokens":200,"outputTokens":5,"cachedReadTokens":1800,"cachedWriteTokens":400}}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDsh, []byte(dshScript), 0o755); err != nil {
		t.Fatal(err)
	}
	dh := &DshHarness{binary: fakeDsh}
	defer dh.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dres, err := dh.RunTurn(ctx, RunOptions{
		Bot:    config.BotConfig{ID: "dsh-p", Workspace: ws, Model: "deepseek-official/deepseek-v4-flash"},
		Prompt: "hi",
	})
	if err != nil {
		t.Fatalf("Dsh RunTurn failed: %v", err)
	}
	if dres.Provider != "deepseek-official" || dres.Model != "deepseek-v4-flash" ||
		dres.Usage.CacheReadTokens != 1800 || dres.Usage.CacheWriteTokens != 400 {
		t.Fatalf("unexpected dsh result: %+v", dres)
	}
	if err := dh.CleanupSession(ctx, dres.SessionID); err != nil {
		t.Fatalf("Dsh CleanupSession failed: %v", err)
	}
	if dh.hasOpenSession(dres.SessionID) {
		t.Fatalf("expected CleanupSession to remove dsh open session entry")
	}
}

func TestUsageMultiStepContextAndFirstStepTelemetry(t *testing.T) {
	t.Parallel()
	var u Usage
	u.RecordStep(500, 100, 0, 20000)
	u.RecordStep(200, 120, 20600, 900)
	u.RecordStep(150, 200, 21700, 800)

	if u.Steps != 3 {
		t.Fatalf("Steps = %d, want 3", u.Steps)
	}
	if u.TotalInputTokens() != 64850 {
		t.Fatalf("cumulative TotalInputTokens = %d, want 64850", u.TotalInputTokens())
	}
	if u.ContextTokens() != 22650 {
		t.Fatalf("ContextTokens (Step 3) = %d, want 22650", u.ContextTokens())
	}
	firstTotal, firstRead, firstWrite, exact := u.FirstStepTelemetry()
	if !exact || firstTotal != 20500 || firstRead != 0 || firstWrite != 20000 {
		t.Fatalf("FirstStepTelemetry = (%d, %d, %d, %v), want (20500, 0, 20000, true)", firstTotal, firstRead, firstWrite, exact)
	}

	agg := Usage{
		InputTokens:     50000,
		CacheReadTokens: 35000,
		AggregatedOnly:  true,
	}
	if _, _, _, ok := agg.FirstStepTelemetry(); ok {
		t.Fatalf("expected AggregatedOnly Usage to return exact=false")
	}
	if got := agg.ContextTokens(); got != 0 {
		t.Fatalf("AggregatedOnly ContextTokens() = %d, want 0", got)
	}
}

func TestMultiStepToolCallTelemetryAcrossHarnesses(t *testing.T) {
	t.Run("opencode", func(t *testing.T) {
		t.Parallel()
		evCh := make(chan string, 16)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/info":
				_, _ = w.Write([]byte(`{"ok":true}`))
			case r.Method == http.MethodGet && r.URL.Path == "/api/event":
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				_, _ = fmt.Fprintf(w, "data: {\"type\":\"server.connected\",\"data\":{}}\n\n")
				if flusher != nil {
					flusher.Flush()
				}
				for {
					select {
					case <-r.Context().Done():
						return
					case msg := <-evCh:
						_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
						if flusher != nil {
							flusher.Flush()
						}
					}
				}
			case r.Method == http.MethodPost && r.URL.Path == "/api/session":
				_, _ = w.Write([]byte(`{"data":{"id":"ses_multi_oc"}}`))
			case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_multi_oc/prompt":
				_, _ = w.Write([]byte(`{}`))
				evCh <- `{"type":"session.step.ended","data":{"sessionID":"ses_multi_oc","providerID":"anthropic","modelID":"claude-sonnet-4-5","cost":0.02,"tokens":{"input":400,"output":50,"cache":{"read":0,"write":20000}}}}`
				evCh <- `{"type":"session.step.ended","data":{"sessionID":"ses_multi_oc","providerID":"anthropic","modelID":"claude-sonnet-4-5","cost":0.01,"tokens":{"input":200,"output":60,"cache":{"read":20450,"write":1000}}}}`
				evCh <- `{"type":"session.step.ended","data":{"sessionID":"ses_multi_oc","providerID":"anthropic","modelID":"claude-sonnet-4-5","cost":0.01,"tokens":{"input":100,"output":80,"cache":{"read":21650,"write":500}}}}`
				evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_multi_oc","text":"Done"}}`
				evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_multi_oc"}}`
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		h := NewOpenCodeHarness(srv.URL)
		defer h.Close()
		res, err := h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "oc-m", Workspace: t.TempDir(), Model: "anthropic/claude-sonnet-4-5"},
			Prompt: "run tools",
			NoPool: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Usage.Steps != 3 {
			t.Fatalf("Steps = %d, want 3", res.Usage.Steps)
		}
		if res.Usage.ContextTokens() != 22250 {
			t.Fatalf("ContextTokens = %d, want 22250 (not sum %d)", res.Usage.ContextTokens(), res.Usage.TotalInputTokens())
		}
		ft, fr, fw, exact := res.Usage.FirstStepTelemetry()
		if !exact || ft != 20400 || fr != 0 || fw != 20000 {
			t.Fatalf("FirstStepTelemetry = (%d, %d, %d, %v), want (20400, 0, 20000, true)", ft, fr, fw, exact)
		}
	})

	t.Run("pi", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		script := filepath.Join(dir, "fake-pi.sh")
		sh := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-4-5","content":[{"type":"text","text":"step1"}],"usage":{"input":300,"output":40,"cacheRead":0,"cacheWrite":18000,"cost":{"total":0.02}}}}\n'
      printf '{"type":"message_end","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-4-5","content":[{"type":"text","text":"step2"}],"usage":{"input":150,"output":70,"cacheRead":18340,"cacheWrite":900,"cost":{"total":0.008}}}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`
		if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
			t.Fatal(err)
		}
		h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
		defer h.Close()
		res, err := h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "pi-m", Workspace: dir, Model: "anthropic/claude-sonnet-4-5"},
			Prompt: "tools",
			NoPool: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Usage.Steps != 2 || res.Usage.ContextTokens() != 19390 {
			t.Fatalf("unexpected pi multi-step usage: %+v ctx=%d", res.Usage, res.Usage.ContextTokens())
		}
		ft, fr, fw, exact := res.Usage.FirstStepTelemetry()
		if !exact || ft != 18300 || fr != 0 || fw != 18000 {
			t.Fatalf("FirstStepTelemetry = (%d, %d, %d, %v)", ft, fr, fw, exact)
		}
	})

	t.Run("claude_dedup_and_fallback", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		_ = os.MkdirAll(ws, 0o755)
		fakeClaude := filepath.Join(tmp, "claude")
		script := `#!/bin/sh
while IFS= read -r line; do
  case "$line" in
    *'"type":"user"'*)
      if printf '%s' "$line" | grep -q "no_step_usage"; then
        printf '{"type":"assistant","session_id":"cl-m2","message":{"id":"m1","model":"claude-sonnet-4-5","content":[{"type":"tool_use","name":"Read"}]}}\n'
        printf '{"type":"assistant","session_id":"cl-m2","message":{"id":"m2","model":"claude-sonnet-4-5","content":[{"type":"text","text":"OK"}]}}\n'
        printf '{"type":"result","session_id":"cl-m2","is_error":false,"result":"OK","total_cost_usd":0.05,"usage":{"input_tokens":1000,"output_tokens":200,"cache_read_input_tokens":60000,"cache_creation_input_tokens":20000}}\n'
      else
        printf '{"type":"assistant","session_id":"cl-m1","message":{"id":"msg_s1","model":"claude-sonnet-4-5","content":[{"type":"tool_use","name":"Read"}],"usage":{"input_tokens":200,"output_tokens":10,"cache_read_input_tokens":0,"cache_creation_input_tokens":25000}}}\n'
        printf '{"type":"assistant","session_id":"cl-m1","message":{"id":"msg_s1","model":"claude-sonnet-4-5","content":[{"type":"tool_use","name":"Bash"}],"usage":{"input_tokens":200,"output_tokens":55,"cache_read_input_tokens":0,"cache_creation_input_tokens":25000}}}\n'
        printf '{"type":"assistant","session_id":"cl-m1","message":{"id":"msg_s2","model":"claude-sonnet-4-5","content":[{"type":"text","text":"All done"}],"usage":{"input_tokens":150,"output_tokens":90,"cache_read_input_tokens":25255,"cache_creation_input_tokens":1200}}}\n'
        printf '{"type":"result","session_id":"cl-m1","is_error":false,"result":"All done","total_cost_usd":0.04,"usage":{"input_tokens":350,"output_tokens":145,"cache_read_input_tokens":25255,"cache_creation_input_tokens":26200}}\n'
      fi
      ;;
  esac
done
`
		if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
		defer h.Close()

		res, err := h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "cl-m", Workspace: ws, Model: "sonnet"},
			Prompt: "multi step",
			NoPool: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Usage.Steps != 2 {
			t.Fatalf("expected deduplicated Steps=2, got %d", res.Usage.Steps)
		}
		if res.Usage.FirstStep == nil || res.Usage.FirstStep.OutputTokens != 55 || res.Usage.FirstStep.CacheReadTokens != 0 {
			t.Fatalf("unexpected FirstStep: %+v", res.Usage.FirstStep)
		}
		if res.Usage.ContextTokens() != 26605 {
			t.Fatalf("ContextTokens = %d, want 26605 (cumulative %d)", res.Usage.ContextTokens(), res.Usage.TotalInputTokens())
		}
		if res.Usage.TotalInputTokens() != 51805 {
			t.Fatalf("expected cumulative TotalInputTokens=51805 from result event, got %d", res.Usage.TotalInputTokens())
		}
		ft, fr, fw, exact := res.Usage.FirstStepTelemetry()
		if !exact || ft != 25200 || fr != 0 || fw != 25000 {
			t.Fatalf("FirstStepTelemetry = (%d, %d, %d, %v)", ft, fr, fw, exact)
		}

		resAgg, err := h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "cl-m", Workspace: ws, Model: "sonnet"},
			Prompt: "no_step_usage",
			NoPool: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !resAgg.Usage.AggregatedOnly {
			t.Fatalf("expected AggregatedOnly=true when tools invoked with zero per-step usages")
		}
		if _, _, _, ok := resAgg.Usage.FirstStepTelemetry(); ok {
			t.Fatalf("expected FirstStepTelemetry exact=false for AggregatedOnly claude turn")
		}
	})

	t.Run("codex_app_server_and_exec", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		ws := filepath.Join(dir, "ws")
		_ = os.MkdirAll(ws, 0o755)
		appScript := filepath.Join(dir, "mock-codex-app")
		appBody := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '{"id":%s,"result":{"thread":{"id":"th-ms-1"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      printf '{"id":%s,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"total":{"inputTokens":20000,"cachedInputTokens":0,"outputTokens":40},"last":{"inputTokens":20000,"cachedInputTokens":0,"outputTokens":40}}}}\n'
      printf '{"method":"item/started","params":{"item":{"type":"commandExecution"}}}\n'
      printf '{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"total":{"inputTokens":42000,"cachedInputTokens":20000,"outputTokens":110},"last":{"inputTokens":22000,"cachedInputTokens":20000,"outputTokens":70}}}}\n'
      printf '{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"Done"}}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-ms-1","turn":{"id":"turn-1","status":"completed"}}}\n'
      ;;
  esac
done
`
		if err := os.WriteFile(appScript, []byte(appBody), 0o755); err != nil {
			t.Fatal(err)
		}
		ch := &CodexHarness{binary: appScript, appServerSupported: map[string]bool{appScript: true}}
		defer ch.Close()
		res, err := ch.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "cx-app", Workspace: ws, Model: "gpt-5.4"},
			Prompt: "check",
			NoPool: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Usage.Steps != 2 || res.Usage.InputTokens != 42000 || res.Usage.ContextTokens() != 22000 {
			t.Fatalf("unexpected codex app-server usage: %+v ctx=%d", res.Usage, res.Usage.ContextTokens())
		}
		ft, fr, _, exact := res.Usage.FirstStepTelemetry()
		if !exact || ft != 20000 || fr != 0 {
			t.Fatalf("codex app-server FirstStepTelemetry = (%d, %d, %v), want (20000, 0, true)", ft, fr, exact)
		}

		execScript := filepath.Join(dir, "mock-codex-exec")
		execBody := `#!/bin/sh
cat >/dev/null
echo '{"type":"thread.started","thread_id":"th-ex-1","model":"gpt-5.4"}'
echo '{"type":"item.completed","item":{"id":"i1","type":"command_execution","command":"ls"}}'
echo '{"type":"item.completed","item":{"id":"i2","type":"agent_message","text":"OK"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":42000,"output_tokens":100,"cached_input_tokens":20000}}'
`
		if err := os.WriteFile(execScript, []byte(execBody), 0o755); err != nil {
			t.Fatal(err)
		}
		chExec := &CodexHarness{binary: execScript, appServerSupported: map[string]bool{execScript: false}}
		resExec, err := chExec.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "cx-ex", Workspace: ws, Model: "gpt-5.4"},
			Prompt: "ls",
		})
		if err != nil {
			t.Fatal(err)
		}
		if !resExec.Usage.AggregatedOnly {
			t.Fatalf("expected codex exec with tools to set AggregatedOnly=true")
		}
		if _, _, _, ok := resExec.Usage.FirstStepTelemetry(); ok {
			t.Fatalf("expected codex exec AggregatedOnly FirstStepTelemetry exact=false")
		}
	})

	t.Run("agy_stream_and_acp_tools", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		_ = os.MkdirAll(ws, 0o755)

		streamAgy := filepath.Join(tmp, "agy-stream")
		streamScript := `#!/bin/sh
while IFS= read -r line; do
  echo '{"event":"step_update","step_update":{"step_index":1,"step_type":"tool","tool_name":"read_file"}}'
  echo '{"event":"result","result":{"conversation_id":"conv-t1","status":"SUCCESS","model":"claude-opus-4-6","response":"OK","usage":{"input_tokens":1000,"output_tokens":100,"cache_read_tokens":25000,"cache_write_tokens":20000}}}'
done
`
		if err := os.WriteFile(streamAgy, []byte(streamScript), 0o755); err != nil {
			t.Fatal(err)
		}
		ah := &AgyHarness{binary: streamAgy, acpSupported: map[string]bool{streamAgy: false}}
		defer ah.Close()
		sres, err := ah.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "agy-s", Workspace: ws, Model: "claude-opus-4-6"},
			Prompt: "read",
			NoPool: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !sres.Usage.AggregatedOnly {
			t.Fatalf("expected agy stream with tool call to set AggregatedOnly=true")
		}
		if _, _, _, ok := sres.Usage.FirstStepTelemetry(); ok {
			t.Fatalf("expected agy stream AggregatedOnly FirstStepTelemetry exact=false")
		}

		acpAgy := filepath.Join(tmp, "agy-acp")
		acpScript := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-acp-t1"}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-acp-t1","update":{"sessionUpdate":"tool_call","toolName":"grep"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-acp-t1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"OK"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","usage":{"inputTokens":800,"outputTokens":80,"cachedReadTokens":30000,"cachedWriteTokens":15000}}}\n' "$id"
      ;;
  esac
done
`
		if err := os.WriteFile(acpAgy, []byte(acpScript), 0o755); err != nil {
			t.Fatal(err)
		}
		ahACP := &AgyHarness{binary: acpAgy, acpSupported: map[string]bool{acpAgy: true}}
		defer ahACP.Close()
		ares, err := ahACP.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "agy-a", Workspace: ws, Model: "claude-opus-4-6"},
			Prompt: "grep",
			NoPool: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !ares.Usage.AggregatedOnly {
			t.Fatalf("expected agy acp with tool call to set AggregatedOnly=true")
		}
		if _, _, _, ok := ares.Usage.FirstStepTelemetry(); ok {
			t.Fatalf("expected agy acp AggregatedOnly FirstStepTelemetry exact=false")
		}
		if got := ares.Usage.ContextTokens(); got != 0 {
			t.Fatalf("expected agy acp AggregatedOnly ContextTokens()=0, got %d", got)
		}
	})
}

func TestHarnessAuditFixes(t *testing.T) {
	t.Run("provider_from_env_bedrock_vertex_settings_codex_toml", func(t *testing.T) {
		cfgDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte(`{"env":{"ANTHROPIC_BASE_URL":"https://proxy.local:8443/v1"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)

		if got := ProviderFromEnv("claude", nil); got != "proxy.local:8443" {
			t.Fatalf("claude settings.json provider = %q, want proxy.local:8443", got)
		}
		if got := ProviderFromEnv("claude", map[string]string{"CLAUDE_CODE_USE_BEDROCK": "1"}); got != "bedrock" {
			t.Fatalf("bedrock provider = %q, want bedrock", got)
		}
		if got := ProviderFromEnv("claude", map[string]string{"CLAUDE_CODE_USE_VERTEX": "true"}); got != "vertex" {
			t.Fatalf("vertex provider = %q, want vertex", got)
		}

		codexDir := t.TempDir()
		tomlBody := "model_provider = \"relay\"\n\n[model_providers.relay]\nbase_url = \"https://codex-relay.example.com/v1\"\n"
		if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte(tomlBody), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("CODEX_HOME", codexDir)
		if got := ProviderFromEnv("codex", nil); got != "codex-relay.example.com" {
			t.Fatalf("codex config.toml provider = %q, want codex-relay.example.com", got)
		}
	})

	t.Run("claude_ignores_subagent_events_and_isolates_probe_mode", func(t *testing.T) {
		t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "pebble-cache-probe-123")
		_ = os.MkdirAll(ws, 0o755)
		argsLog := filepath.Join(tmp, "args.log")
		fakeClaude := filepath.Join(tmp, "claude")
		script := `#!/bin/sh
echo "ARGS:$*" >> "` + argsLog + `"
while IFS= read -r line; do
  case "$line" in
    *'"type":"user"'*)
      printf '{"type":"assistant","session_id":"cl-sub-1","message":{"id":"main_1","model":"claude-opus-4-6","content":[{"type":"tool_use","name":"Agent"}],"usage":{"input_tokens":500,"output_tokens":100,"cache_read_input_tokens":80000,"cache_creation_input_tokens":500}}}\n'
      printf '{"type":"assistant","session_id":"cl-sub-1","parent_tool_use_id":"toolu_123","isSidechain":true,"message":{"id":"sub_1","model":"claude-haiku-4-5","content":[{"type":"text","text":"sub"}],"usage":{"input_tokens":200,"output_tokens":50,"cache_read_input_tokens":7000,"cache_creation_input_tokens":100}}}\n'
      printf '{"type":"assistant","session_id":"cl-sub-1","message":{"id":"main_2","model":"claude-opus-4-6","content":[{"type":"text","text":"Final"}],"usage":{"input_tokens":300,"output_tokens":120,"cache_read_input_tokens":82000,"cache_creation_input_tokens":700}}}\n'
      printf '{"type":"result","session_id":"cl-sub-1","is_error":false,"result":"Final","total_cost_usd":0.10,"usage":{"input_tokens":1000,"output_tokens":270,"cache_read_input_tokens":169000,"cache_creation_input_tokens":1300}}\n'
      ;;
  esac
done
`
		if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
		defer h.Close()

		res, err := h.RunTurn(context.Background(), RunOptions{
			Bot:       config.BotConfig{ID: "cl-sub", Workspace: ws, Model: "opus"},
			Prompt:    "check",
			NoPool:    true,
			ProbeMode: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Model != "claude-opus-4-6" {
			t.Fatalf("subagent overwrote model: got %q, want claude-opus-4-6", res.Model)
		}
		if res.Usage.Steps != 2 || res.Usage.ContextTokens() != 83000 {
			t.Fatalf("subagent polluted steps/context: steps=%d ctx=%d", res.Usage.Steps, res.Usage.ContextTokens())
		}
		rawArgs, _ := os.ReadFile(argsLog)
		if !strings.Contains(string(rawArgs), "--strict-mcp-config") || !strings.Contains(string(rawArgs), "--tools") {
			t.Fatalf("expected ProbeMode flags in claude args: %s", string(rawArgs))
		}
		if _, err := os.Stat(filepath.Join(ws, "CLAUDE.md")); err == nil {
			t.Fatalf("ProbeMode must not write CLAUDE.md in probe workspace")
		}
	})

	t.Run("pi_ignores_error_zero_step_and_isolates_probe_mode", func(t *testing.T) {
		dir := t.TempDir()
		argsLog := filepath.Join(dir, "args.log")
		script := filepath.Join(dir, "fake-pi.sh")
		sh := `#!/bin/sh
echo "ARGS:$*" >> "` + argsLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-4-5","stopReason":"stop","content":[{"type":"text","text":"OK"}],"usage":{"input":300,"output":20,"cacheRead":18000,"cacheWrite":500,"cost":{"total":0.01}}}}\n'
      printf '{"type":"message_end","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-4-5","stopReason":"aborted","content":[],"usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"cost":{"total":0}}}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`
		if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
			t.Fatal(err)
		}
		h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
		defer h.Close()

		res, err := h.RunTurn(context.Background(), RunOptions{
			Bot:       config.BotConfig{ID: "pi-probe-mode", Workspace: dir, Model: "anthropic/claude-sonnet-4-5"},
			Prompt:    "ok",
			NoPool:    true,
			ProbeMode: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Usage.Steps != 1 || res.Usage.ContextTokens() != 18800 {
			t.Fatalf("aborted zero step polluted usage: steps=%d ctx=%d", res.Usage.Steps, res.Usage.ContextTokens())
		}
		rawArgs, _ := os.ReadFile(argsLog)
		if !strings.Contains(string(rawArgs), "--no-tools") || !strings.Contains(string(rawArgs), "--no-mcp") || !strings.Contains(string(rawArgs), "--session-dir") {
			t.Fatalf("expected Pi ProbeMode isolation flags, got: %s", string(rawArgs))
		}
	})

	t.Run("codex_app_server_diffs_lifetime_total_across_turns", func(t *testing.T) {
		t.Setenv("CODEX_HOME", t.TempDir())
		dir := t.TempDir()
		ws := filepath.Join(dir, "ws")
		_ = os.MkdirAll(ws, 0o755)
		appScript := filepath.Join(dir, "mock-codex-multi-turn")
		appBody := `#!/bin/sh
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
      printf '{"id":%s,"result":{"thread":{"id":"th-diff-1"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      turn=$((turn + 1))
      printf '{"id":%s,"result":{"turn":{"id":"turn-%d","status":"inProgress"}}}\n' "$id" "$turn"
      if [ "$turn" = "1" ]; then
        printf '{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"total":{"inputTokens":20000,"cachedInputTokens":0,"outputTokens":40},"last":{"inputTokens":20000,"cachedInputTokens":0,"outputTokens":40}}}}\n'
      else
        printf '{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"total":{"inputTokens":41000,"cachedInputTokens":19500,"outputTokens":95},"last":{"inputTokens":21000,"cachedInputTokens":19500,"outputTokens":55}}}}\n'
      fi
      printf '{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"OK"}}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-diff-1","turn":{"id":"turn-%d","status":"completed"}}}\n' "$turn"
      ;;
  esac
done
`
		if err := os.WriteFile(appScript, []byte(appBody), 0o755); err != nil {
			t.Fatal(err)
		}
		ch := &CodexHarness{binary: appScript, appServerSupported: map[string]bool{appScript: true}}
		defer ch.Close()

		r1, err := ch.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "cx-diff", Workspace: ws, Model: "gpt-5.4"},
			Prompt: "turn 1",
		})
		if err != nil {
			t.Fatal(err)
		}
		r2, err := ch.RunTurn(context.Background(), RunOptions{
			Bot:       config.BotConfig{ID: "cx-diff", Workspace: ws, Model: "gpt-5.4"},
			SessionID: r1.SessionID,
			Prompt:    "turn 2",
		})
		if err != nil {
			t.Fatal(err)
		}
		if r2.Usage.InputTokens != 21000 || r2.Usage.CacheReadTokens != 19500 || r2.Usage.OutputTokens != 55 {
			t.Fatalf("expected turn-2 delta usage (21000/19500/55), got %+v", r2.Usage)
		}
	})

	t.Run("dsh_tool_call_sets_aggregated_only_and_acp_inclusive_detection", func(t *testing.T) {
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		_ = os.MkdirAll(ws, 0o755)
		fakeDsh := filepath.Join(tmp, "dsh")
		dshScript := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"dsh-t1"}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"dsh-t1","update":{"sessionUpdate":"tool_call","title":"send_message"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"dsh-t1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"OK"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","usage":{"totalTokens":21050,"inputTokens":21000,"outputTokens":50,"cachedReadTokens":20000}}}\n' "$id"
      ;;
  esac
done
`
		if err := os.WriteFile(fakeDsh, []byte(dshScript), 0o755); err != nil {
			t.Fatal(err)
		}
		dh := &DshHarness{binary: fakeDsh}
		defer dh.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		res, err := dh.RunTurn(ctx, RunOptions{
			Bot:    config.BotConfig{ID: "dsh-tool", Workspace: ws, Model: "deepseek/deepseek-chat"},
			Prompt: "hi",
		})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Usage.AggregatedOnly {
			t.Fatalf("expected dsh tool_call turn to set AggregatedOnly=true")
		}
		if !res.Usage.InputIncludesCache || res.Usage.TotalInputTokens() != 21000 {
			t.Fatalf("expected ACP totalTokens=input+output to infer InputIncludesCache=true, got %+v", res.Usage)
		}
		if got := res.Usage.ContextTokens(); got != 0 {
			t.Fatalf("expected dsh AggregatedOnly ContextTokens=0, got %d", got)
		}
	})
}

func TestACPInputIncludesCacheColdCacheWriteAndThoughtTokens(t *testing.T) {
	t.Parallel()

	if !acpInputIncludesCache(10500, 10000, 500, 0, 8000, 0) {
		t.Fatal("expected acpInputIncludesCache=true when cachedRead=0, cachedWrite=8000, total=input+output")
	}

	if !acpInputIncludesCache(10800, 10000, 500, 4000, 1000, 300) {
		t.Fatal("expected acpInputIncludesCache=true when total=input+output+thought")
	}

	if acpInputIncludesCache(7500, 2000, 500, 4000, 1000, 0) {
		t.Fatal("expected acpInputIncludesCache=false when total includes cache tokens on top of input")
	}

	if acpInputIncludesCache(2500, 2000, 500, 0, 0, 0) {
		t.Fatal("expected acpInputIncludesCache=false when no cache tokens reported")
	}

	if acpInputIncludesCache(13000, 5000, 6000, 2000, 0, 5000) {
		t.Fatal("expected acpInputIncludesCache=false when outputTokens already includes thoughtTokens and thoughtTokens > cachedRead")
	}

	var acc acpTurnAccumulator
	acc.applyUpdate(acpSessionUpdate{SessionUpdate: "tool_call", ToolCallID: "tc-1", Title: "Bash"})
	acc.applyUpdate(acpSessionUpdate{SessionUpdate: "tool_call_update", ToolCallID: "tc-1", Title: "Bash"})
	acc.applyUpdate(acpSessionUpdate{SessionUpdate: "tool_call_update", ToolCallID: "tc-2", Title: "Read"})
	if len(acc.tools) != 2 || acc.tools[0] != "Bash" || acc.tools[1] != "Read" {
		t.Fatalf("expected deduplicated tools [Bash Read], got %v", acc.tools)
	}
}

func TestAgyACPMultiStepTurnUsageAndFirstStepTelemetry(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	acpAgy := filepath.Join(tmp, "agy-acp-steps")
	acpScript := `#!/bin/sh
turn=0
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses-agy-steps"}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      turn=$((turn + 1))
      if [ "$turn" -eq 1 ]; then
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-agy-steps","update":{"sessionUpdate":"usage_update","used":0,"size":1048576}}}\n'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-agy-steps","update":{"sessionUpdate":"usage_update","used":18200,"size":1048576,"_meta":{"antigravity":{"turnUsage":{"inputTokens":18000,"outputTokens":200,"cachedReadTokens":0,"cachedWriteTokens":0,"thoughtTokens":120,"totalTokens":18200}}}}}}\n'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-agy-steps","update":{"sessionUpdate":"tool_call","toolCallId":"c1","toolName":"read_file"}}}\n'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-agy-steps","update":{"sessionUpdate":"usage_update","used":108000,"size":1048576,"_meta":{"antigravity":{"turnUsage":{"inputTokens":112000,"outputTokens":350,"cachedReadTokens":13850,"cachedWriteTokens":0,"thoughtTokens":200,"totalTokens":126200}}}}}}\n'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-agy-steps","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"DONE1"}}}}\n'
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","usage":{"inputTokens":112000,"outputTokens":350,"cachedReadTokens":13850,"cachedWriteTokens":0,"thoughtTokens":200,"totalTokens":126200}}}\n' "$id"
      else
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-agy-steps","update":{"sessionUpdate":"usage_update","used":109000,"size":1048576,"_meta":{"antigravity":{"turnUsage":{"inputTokens":9000,"outputTokens":160,"cachedReadTokens":99840,"cachedWriteTokens":0,"thoughtTokens":90,"totalTokens":109000}}}}}}\n'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-agy-steps","update":{"sessionUpdate":"tool_call","toolCallId":"c2","toolName":"grep"}}}\n'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-agy-steps","update":{"sessionUpdate":"usage_update","used":115000,"size":1048576,"_meta":{"antigravity":{"turnUsage":{"inputTokens":19000,"outputTokens":260,"cachedReadTokens":204740,"cachedWriteTokens":0,"thoughtTokens":120,"totalTokens":224000}}}}}}\n'
        printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses-agy-steps","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"DONE2"}}}}\n'
        printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","usage":{"inputTokens":19000,"outputTokens":260,"cachedReadTokens":204740,"cachedWriteTokens":0,"thoughtTokens":120,"totalTokens":224000}}}\n' "$id"
      fi
      ;;
  esac
done
`
	if err := os.WriteFile(acpAgy, []byte(acpScript), 0o755); err != nil {
		t.Fatal(err)
	}
	ah := &AgyHarness{binary: acpAgy, acpSupported: map[string]bool{acpAgy: true}}
	defer ah.Close()

	res1, err := ah.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "agy-steps", Workspace: ws, Model: "gemini-3-pro"},
		Prompt: "read huge file",
	})
	if err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	if res1.Usage.AggregatedOnly {
		t.Fatalf("expected turn 1 with per-step turnUsage to have AggregatedOnly=false")
	}
	if res1.Usage.Steps != 2 {
		t.Fatalf("expected turn 1 Steps=2, got %d", res1.Usage.Steps)
	}
	if got := res1.Usage.ContextTokens(); got != 108000 {
		t.Fatalf("turn 1 ContextTokens() = %d, want 108000", got)
	}
	if got := res1.Usage.FirstStepContextTokens(); got != 18000 {
		t.Fatalf("turn 1 FirstStepContextTokens() = %d, want 18000", got)
	}
	ft1, fr1, fw1, exact1 := res1.Usage.FirstStepTelemetry()
	if !exact1 || ft1 != 18000 || fr1 != 0 || fw1 != 0 {
		t.Fatalf("turn 1 FirstStepTelemetry = (%d, %d, %d, %v), want (18000, 0, 0, true)", ft1, fr1, fw1, exact1)
	}

	res2, err := ah.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "agy-steps", Workspace: ws, Model: "gemini-3-pro"},
		SessionID: res1.SessionID,
		Prompt:    "grep symbol",
	})
	if err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	if res2.Usage.AggregatedOnly {
		t.Fatalf("expected turn 2 with per-step turnUsage to have AggregatedOnly=false")
	}
	ft2, fr2, fw2, exact2 := res2.Usage.FirstStepTelemetry()
	if !exact2 || ft2 != 108840 || fr2 != 99840 || fw2 != 0 {
		t.Fatalf("turn 2 FirstStepTelemetry = (%d, %d, %d, %v), want (108840, 99840, 0, true)", ft2, fr2, fw2, exact2)
	}
	if got := res2.Usage.ContextTokens(); got != 115000 {
		t.Fatalf("turn 2 ContextTokens() = %d, want 115000", got)
	}

	var plainTracker acpUsageTracker
	plainTracker.applyUsageUpdate(acpSessionUpdate{SessionUpdate: "usage_update", Used: 0, Size: 200000})
	plainTracker.applyUsageUpdate(acpSessionUpdate{SessionUpdate: "usage_update", Used: 18500, Size: 200000})
	plainTracker.applyUsageUpdate(acpSessionUpdate{SessionUpdate: "usage_update", Used: 95000, Size: 200000})
	plainUsage := plainTracker.toUsage(acpPromptResult{
		StopReason: "end_turn",
		Usage:      &acpUsagePayload{InputTokens: 113500, OutputTokens: 500},
	}, true)
	if !plainUsage.AggregatedOnly {
		t.Fatalf("expected plain ACP multi-step without turnUsage to keep AggregatedOnly=true")
	}
	if _, _, _, ok := plainUsage.FirstStepTelemetry(); ok {
		t.Fatalf("expected plain ACP multi-step FirstStepTelemetry exact=false")
	}
	if got := plainUsage.ContextTokens(); got != 95000 {
		t.Fatalf("plain ACP ContextTokens() = %d, want 95000", got)
	}
	if got := plainUsage.FirstStepContextTokens(); got != 18500 {
		t.Fatalf("plain ACP FirstStepContextTokens() = %d, want 18500", got)
	}
}

func TestAllHarnessesZeroInputStepAndTotalOnlyMultiStepGuards(t *testing.T) {
	t.Parallel()

	t.Run("claude_skips_zero_usage_placeholder_step", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "ws")
		_ = os.MkdirAll(ws, 0o755)
		fakeClaude := filepath.Join(tmp, "claude")
		script := `#!/bin/sh
while IFS= read -r line; do
  case "$line" in
    *'"type":"user"'*)
      printf '{"type":"assistant","session_id":"cl-z1","message":{"id":"m0","model":"claude-sonnet-4-5","content":[{"type":"text","text":"thinking"}],"usage":{"input_tokens":0,"output_tokens":5,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}\n'
      printf '{"type":"assistant","session_id":"cl-z1","message":{"id":"m1","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":300,"output_tokens":40,"cache_read_input_tokens":0,"cache_creation_input_tokens":19700}}}\n'
      printf '{"type":"result","session_id":"cl-z1","is_error":false,"result":"ok","usage":{"input_tokens":300,"output_tokens":45,"cache_read_input_tokens":0,"cache_creation_input_tokens":19700}}\n'
      ;;
  esac
done
`
		if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
		defer h.Close()
		res, err := h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "cl-z", Workspace: ws, Model: "sonnet"},
			Prompt: "hi",
			NoPool: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Usage.FirstStepContextTokens(); got != 20000 {
			t.Fatalf("claude FirstStepContextTokens() = %d, want 20000", got)
		}
	})

	t.Run("codex_total_only_multi_step_marks_aggregated_only", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		ws := filepath.Join(dir, "ws")
		_ = os.MkdirAll(ws, 0o755)
		appScript := filepath.Join(dir, "mock-codex-total-only")
		appBody := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '{"id":%s,"result":{"thread":{"id":"th-tot-1"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      printf '{"id":%s,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"item/started","params":{"item":{"type":"commandExecution"}}}\n'
      printf '{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"total":{"inputTokens":55000,"cachedInputTokens":30000,"outputTokens":120}}}}\n'
      printf '{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"Done"}}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-tot-1","turn":{"id":"turn-1","status":"completed"}}}\n'
      ;;
  esac
done
`
		if err := os.WriteFile(appScript, []byte(appBody), 0o755); err != nil {
			t.Fatal(err)
		}
		ch := &CodexHarness{binary: appScript, appServerSupported: map[string]bool{appScript: true}}
		defer ch.Close()
		res, err := ch.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "cx-tot", Workspace: ws, Model: "gpt-5.4"},
			Prompt: "check",
			NoPool: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Usage.AggregatedOnly {
			t.Fatalf("expected codex total-only multi-step turn to set AggregatedOnly=true, got %+v", res.Usage)
		}
		if got := res.Usage.FirstStepContextTokens(); got != 0 {
			t.Fatalf("expected codex total-only multi-step FirstStepContextTokens=0, got %d", got)
		}
	})

	t.Run("opencode_fetched_meta_with_tools_marks_aggregated_only", func(t *testing.T) {
		t.Parallel()
		var u Usage
		applyFetchedOpenCodeMeta(&TurnResult{}, &u, ocFetchedMessage{
			hasTokens:    true,
			inputTokens:  400,
			outputTokens: 80,
			cacheRead:    25000,
		}, true)
		if !u.AggregatedOnly || u.FirstStep != nil {
			t.Fatalf("expected opencode fetched meta with tools to set AggregatedOnly=true and nil FirstStep, got %+v", u)
		}
		var uSingle Usage
		applyFetchedOpenCodeMeta(&TurnResult{}, &uSingle, ocFetchedMessage{
			hasTokens:    true,
			inputTokens:  400,
			outputTokens: 80,
			cacheRead:    25000,
		}, false)
		if uSingle.AggregatedOnly || uSingle.FirstStepContextTokens() != 25400 {
			t.Fatalf("expected opencode single-step fetched meta to record FirstStep=25400, got %+v", uSingle)
		}
	})

	t.Run("pi_skips_output_only_zero_input_step", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		script := filepath.Join(dir, "fake-pi-zero.sh")
		sh := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-4-5","content":[{"type":"text","text":"placeholder"}],"usage":{"input":0,"output":12,"cacheRead":0,"cacheWrite":0}}}\n'
      printf '{"type":"message_end","message":{"role":"assistant","provider":"anthropic","model":"claude-sonnet-4-5","content":[{"type":"text","text":"real"}],"usage":{"input":500,"output":60,"cacheRead":0,"cacheWrite":17500}}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`
		if err := os.WriteFile(script, []byte(sh), 0o755); err != nil {
			t.Fatal(err)
		}
		h := &PiHarness{binary: script, commands: make(map[string][]SlashCommand)}
		defer h.Close()
		res, err := h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "pi-z", Workspace: dir, Model: "anthropic/claude-sonnet-4-5"},
			Prompt: "hi",
			NoPool: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Usage.FirstStepContextTokens(); got != 18000 {
			t.Fatalf("pi FirstStepContextTokens() = %d, want 18000", got)
		}
	})
}

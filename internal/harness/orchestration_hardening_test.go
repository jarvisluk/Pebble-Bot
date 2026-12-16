package harness

import (
	"bot-hub/internal/config"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPoolEnvFingerprintDiffAndTransience(t *testing.T) {
	t.Parallel()
	base := RunOptions{
		Bot:                     config.BotConfig{ID: "b1", Env: map[string]string{"BOT_KEY": "v1"}},
		ExtraEnv:                map[string]string{"PEBBLE_HOP": "0", "PEBBLE_PROJECT_TARGET": "proj-a", "API_SECRET": "top-secret-1"},
		MCPEnv:                  map[string]string{"PEBBLE_API_TOKEN": "tok-1"},
		WorkspaceSandbox:        true,
		ContextWindowTokens:     128000,
		AutoCompactThresholdPct: 80,
	}
	transientOnly := base
	transientOnly.ExtraEnv = map[string]string{"PEBBLE_HOP": "3", "PEBBLE_PROJECT_TARGET": "proj-b", "API_SECRET": "top-secret-1"}

	fpBaseFull := computePoolEnvFingerprint(base, poolDigestBase|poolDigestIncludeWindow|poolDigestIncludeMCP)
	fpTransFull := computePoolEnvFingerprint(transientOnly, poolDigestBase|poolDigestIncludeWindow|poolDigestIncludeMCP)
	if fpBaseFull.Digest != fpTransFull.Digest {
		t.Fatalf("transient keys PEBBLE_HOP / PEBBLE_PROJECT_TARGET must not change digest")
	}
	if diff := diffPoolEnvFingerprint(fpBaseFull, fpTransFull); len(diff) != 0 {
		t.Fatalf("expected empty diff for transient keys, got %v", diff)
	}

	// Non-window scope ignores ContextWindowTokens & AutoCompactThresholdPct.
	windowChanged := base
	windowChanged.ContextWindowTokens = 200000
	windowChanged.AutoCompactThresholdPct = 90
	fpNoWinA := computePoolEnvFingerprint(base, poolDigestBase|poolDigestIncludeMCP)
	fpNoWinB := computePoolEnvFingerprint(windowChanged, poolDigestBase|poolDigestIncludeMCP)
	if fpNoWinA.Digest != fpNoWinB.Digest {
		t.Fatalf("non-window scope must ignore ContextWindowTokens/AutoCompactThresholdPct")
	}
	fpWinB := computePoolEnvFingerprint(windowChanged, poolDigestBase|poolDigestIncludeWindow|poolDigestIncludeMCP)
	if fpBaseFull.Digest == fpWinB.Digest {
		t.Fatalf("window scope must include ContextWindowTokens/AutoCompactThresholdPct")
	}
	winDiff := strings.Join(diffPoolEnvFingerprint(fpBaseFull, fpWinB), ",")
	if winDiff != "compact_pct,context_window" {
		t.Fatalf("unexpected window diff: %q", winDiff)
	}

	// Diff reports sorted changed keys and NEVER leaks raw secret values.
	secretChanged := base
	secretChanged.ExtraEnv = map[string]string{"API_SECRET": "ultra-secret-value-2"}
	secretChanged.MCPEnv = map[string]string{"PEBBLE_API_TOKEN": "tok-secret-2"}
	fpSecret := computePoolEnvFingerprint(secretChanged, poolDigestBase|poolDigestIncludeMCP)
	changed := diffPoolEnvFingerprint(fpNoWinA, fpSecret)
	joined := strings.Join(changed, ",")
	if joined != "extra:API_SECRET,mcp:PEBBLE_API_TOKEN" {
		t.Fatalf("unexpected secret diff: %q", joined)
	}
	if strings.Contains(joined, "ultra-secret") || strings.Contains(joined, "tok-secret") {
		t.Fatalf("diff leaked raw secret values: %q", joined)
	}
}

type observedFakePoolProc struct {
	isAlive atomic.Bool
	killed  atomic.Bool
	tag     string
}

func (f *observedFakePoolProc) alive() bool { return f.isAlive.Load() }
func (f *observedFakePoolProc) kill() {
	f.isAlive.Store(false)
	f.killed.Store(true)
}

func TestProcPoolObservedEvictionAndIdleReap(t *testing.T) {
	t.Parallel()
	ttl := 50 * time.Millisecond
	pool := &procPool[*observedFakePoolProc]{idleTTL: &ttl}
	defer pool.close()

	newProc := func(tag string) func() (*observedFakePoolProc, error) {
		return func() (*observedFakePoolProc, error) {
			p := &observedFakePoolProc{tag: tag}
			p.isAlive.Store(true)
			return p, nil
		}
	}

	// 1. Cold start
	p1, rel1, info1, err := pool.acquireObserved("b1", nil, newProc("v1"))
	if err != nil {
		t.Fatalf("acquire 1: %v", err)
	}
	if info1.Reused || info1.ColdReason != "" {
		t.Fatalf("unexpected cold acquire info: %+v", info1)
	}

	// 2. Concurrent acquire while inUse > 0 -> pool_busy_unpooled
	pBusy, relBusy, infoBusy, err := pool.acquireObserved("b1", nil, newProc("busy"))
	if err != nil {
		t.Fatalf("acquire busy: %v", err)
	}
	if infoBusy.Reused || infoBusy.ColdReason != "pool_busy_unpooled" {
		t.Fatalf("expected pool_busy_unpooled, got %+v", infoBusy)
	}
	relBusy()
	if !pBusy.killed.Load() {
		t.Fatalf("expected unpooled busy proc to be killed on release")
	}
	rel1()

	// 3. Warm reuse
	pReuse, relReuse, infoReuse, err := pool.acquireObserved("b1", func(p *observedFakePoolProc) (bool, string, string) {
		return p.tag == "v1", "mismatch", ""
	}, newProc("unused"))
	if err != nil {
		t.Fatalf("acquire reuse: %v", err)
	}
	if !infoReuse.Reused || pReuse != p1 {
		t.Fatalf("expected warm reuse of p1, got info=%+v", infoReuse)
	}
	relReuse()

	// 4. Evict due to pool_env_digest_changed
	p2, rel2, info2, err := pool.acquireObserved("b1", func(p *observedFakePoolProc) (bool, string, string) {
		return false, "pool_env_digest_changed", "extra:FOO"
	}, newProc("v2"))
	if err != nil {
		t.Fatalf("acquire evict: %v", err)
	}
	if info2.Reused || info2.ColdReason != "pool_env_digest_changed" || info2.EvictDetail != "extra:FOO" {
		t.Fatalf("unexpected evict info: %+v", info2)
	}
	if !p1.killed.Load() {
		t.Fatalf("expected evicted p1 to be killed")
	}
	rel2()

	// 5. Dead proc -> proc_dead
	p2.isAlive.Store(false)
	p3, rel3, info3, err := pool.acquireObserved("b1", nil, newProc("v3"))
	if err != nil {
		t.Fatalf("acquire dead: %v", err)
	}
	if info3.Reused || info3.ColdReason != "proc_dead" {
		t.Fatalf("expected proc_dead, got %+v", info3)
	}
	rel3()

	// 6. Idle reap -> proc_idle_reaped
	pool.reapIdle(time.Now().Add(time.Second))
	if !p3.killed.Load() {
		t.Fatalf("expected p3 to be killed by reapIdle")
	}
	_, rel4, info4, err := pool.acquireObserved("b1", nil, newProc("v4"))
	if err != nil {
		t.Fatalf("acquire after reap: %v", err)
	}
	if info4.Reused || info4.ColdReason != "proc_idle_reaped" {
		t.Fatalf("expected proc_idle_reaped, got %+v", info4)
	}
	rel4()
}

func TestNonWindowHarnessDoesNotEvictOnContextWindowChange(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	startLog := filepath.Join(dir, "starts.log")
	script := filepath.Join(dir, "mock-acp-win")
	body := `#!/bin/sh
echo "START" >> "` + startLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-win-1"}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-win-1"}}\n' "$id"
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
	h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_WIN_TEST"})
	defer h.Close()

	bot := config.BotConfig{ID: "b-win", Workspace: dir}
	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                     bot,
		Prompt:                  "turn 1",
		ContextWindowTokens:     128000,
		AutoCompactThresholdPct: 80,
		ExtraEnv:                map[string]string{"PEBBLE_PROJECT_TARGET": "proj-1"},
	})
	if err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	// Turn 2: change ContextWindowTokens, AutoCompactThresholdPct, and PEBBLE_PROJECT_TARGET -> MUST reuse warm proc!
	res2, err := h.RunTurn(context.Background(), RunOptions{
		Bot:                     bot,
		SessionID:               res1.SessionID,
		Prompt:                  "turn 2",
		ContextWindowTokens:     256000,
		AutoCompactThresholdPct: 90,
		ExtraEnv:                map[string]string{"PEBBLE_PROJECT_TARGET": "proj-2"},
	})
	if err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	if res2.PoolColdReason != "" {
		t.Fatalf("expected warm reuse on turn 2, got PoolColdReason=%q", res2.PoolColdReason)
	}
	rawStarts, _ := os.ReadFile(startLog)
	if n := strings.Count(string(rawStarts), "START"); n != 1 {
		t.Fatalf("expected 1 process start across turn 1 & 2, got %d", n)
	}

	// Turn 3: change a real non-transient secret env -> evicts warm proc and reports key name without value!
	res3, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       bot,
		SessionID: res1.SessionID,
		Prompt:    "turn 3",
		ExtraEnv:  map[string]string{"MY_SECRET_KEY": "super-secret-val"},
	})
	if err != nil {
		t.Fatalf("turn 3: %v", err)
	}
	if res3.PoolColdReason != "pool_env_digest_changed" || res3.PoolEvictDetail != "extra:MY_SECRET_KEY" {
		t.Fatalf("unexpected eviction observability: reason=%q detail=%q", res3.PoolColdReason, res3.PoolEvictDetail)
	}
	if strings.Contains(res3.PoolEvictDetail, "super-secret-val") {
		t.Fatalf("PoolEvictDetail leaked raw secret: %q", res3.PoolEvictDetail)
	}
}

func TestOpenCodeAll404SitesReturnSessionResumeUnavailable(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		failPath  string
		botModel  string
		botAgent  string
		preSeeded bool
	}{
		{name: "GET session 404", failPath: "/api/session/ses_gone", preSeeded: false},
		{name: "POST model 404", failPath: "/api/session/ses_gone/model", botModel: "openai/gpt-5", preSeeded: true},
		{name: "POST agent 404", failPath: "/api/session/ses_gone/agent", botAgent: "plan", preSeeded: true},
		{name: "POST prompt 404", failPath: "/api/session/ses_gone/prompt", preSeeded: true},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var createCount atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/info":
					_, _ = w.Write([]byte(`{"ok":true}`))
				case r.URL.Path == "/api/event":
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
					if f, ok := w.(http.Flusher); ok {
						f.Flush()
					}
					<-r.Context().Done()
				case r.Method == http.MethodPost && r.URL.Path == "/api/session":
					createCount.Add(1)
					_, _ = w.Write([]byte(`{"data":{"id":"ses_new"}}`))
				case r.URL.Path == tc.failPath:
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(`{"message":"not found"}`))
				default:
					_, _ = w.Write([]byte(`{}`))
				}
			}))
			defer srv.Close()
			h := NewOpenCodeHarness(srv.URL)
			defer h.Close()
			if tc.preSeeded {
				h.applied.Store("ses_gone", "anthropic/claude")
			}
			_, err := h.RunTurn(context.Background(), RunOptions{
				Bot:       config.BotConfig{ID: "b1", Workspace: t.TempDir(), Model: tc.botModel, Agent: tc.botAgent},
				SessionID: "ses_gone",
				Prompt:    "hello",
			})
			if !errors.Is(err, ErrSessionResumeUnavailable) {
				t.Fatalf("expected ErrSessionResumeUnavailable, got %v", err)
			}
			if createCount.Load() != 0 {
				t.Fatalf("404 must not silently create a new session, got %d creates", createCount.Load())
			}
		})
	}
}

func TestOpenCodeIsolatedPoolSupersetReadOnlyPathsAndWindowScope(t *testing.T) {
	t.Parallel()
	optsA := RunOptions{
		Bot:                     config.BotConfig{ID: "oc1", Workspace: "/tmp/ws"},
		ReadOnlyPaths:           []string{"/tmp/ro1", "/tmp/ro2"},
		ContextWindowTokens:     128000,
		AutoCompactThresholdPct: 75,
	}
	optsB := RunOptions{
		Bot:                     config.BotConfig{ID: "oc1", Workspace: "/tmp/ws"},
		ReadOnlyPaths:           []string{"/tmp/ro1"},
		ContextWindowTokens:     256000,
		AutoCompactThresholdPct: 90,
	}
	if opencodeIsolatedPoolKey(optsA) != opencodeIsolatedPoolKey(optsB) {
		t.Fatalf("opencodeIsolatedPoolKey must ignore ContextWindowTokens, AutoCompactThresholdPct, and ReadOnlyPaths")
	}
	srv := &ocServer{readOnlyPaths: map[string]struct{}{"/tmp/ro1": {}, "/tmp/ro2": {}}}
	if !srv.coversReadOnlyPaths([]string{"/tmp/ro1"}) {
		t.Fatalf("expected superset readOnlyPaths to cover subset")
	}
	if srv.coversReadOnlyPaths([]string{"/tmp/ro1", "/tmp/ro3"}) {
		t.Fatalf("expected ungranted readOnlyPath to fail coversReadOnlyPaths")
	}
}

func TestPiSessionFileNotFoundReturnsResumeUnavailable(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sessDir := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Seed an existing session file so the session dir is initialized.
	if err := os.WriteFile(filepath.Join(sessDir, "other-session.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := NewPiHarness()
	defer h.Close()
	bot := config.BotConfig{ID: "pi-1", Workspace: dir, Env: map[string]string{"PI_CODING_AGENT_SESSION_DIR": sessDir}}
	_, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       bot,
		SessionID: "missing-pi-sid",
		Prompt:    "hello",
	})
	if !errors.Is(err, ErrSessionResumeUnavailable) {
		t.Fatalf("expected ErrSessionResumeUnavailable for missing pi session file, got %v", err)
	}
}

func TestClaudeResumeFailureWrapsSessionResumeUnavailable(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "mock-claude-resume-fail")
	body := `#!/bin/sh
echo "No conversation found with session ID: stale-claude-1" >&2
exit 1
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &ClaudeHarness{binary: script}
	defer h.Close()
	_, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "c1", Workspace: dir},
		SessionID: "stale-claude-1",
		Prompt:    "hello",
	})
	if !errors.Is(err, ErrSessionResumeUnavailable) {
		t.Fatalf("expected ErrSessionResumeUnavailable for claude resume failure, got %v", err)
	}
}

func TestCodexThreadResumeFailureDoesNotFallback(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	logFile := filepath.Join(dir, "codex.log")
	script := filepath.Join(dir, "mock-codex-resume-fail")
	body := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "app-server"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"serverInfo":{"name":"codex","version":"1.0"}}}\n' "$id"
      ;;
    *'"method":"thread/resume"'*)
      echo "RESUME" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"thread not found"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      echo "START" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"thread":{"id":"th-new"}}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: true}}
	defer h.Close()
	_, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cx1", Workspace: dir},
		SessionID: "th-missing",
		Prompt:    "hello",
	})
	if !errors.Is(err, ErrSessionResumeUnavailable) {
		t.Fatalf("expected ErrSessionResumeUnavailable for codex thread/resume failure, got %v", err)
	}
	rawLog, _ := os.ReadFile(logFile)
	if strings.Contains(string(rawLog), "START") {
		t.Fatalf("codex thread/resume failure must not fall back to thread/start:\n%s", rawLog)
	}
}

func TestACPSkipResumeWhenExplicitlyUnsupported(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	logFile := filepath.Join(dir, "acp-skip.log")
	script := filepath.Join(dir, "mock-acp-skip")
	body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":false,"sessionCapabilities":{"resume":false}}}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      echo "RESUME" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"Method not found"}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      echo "NEW" >> "` + logFile + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"new-1"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewACPHarness(ACPOptions{Kind: "codebuddy", Label: "CodeBuddy", Binaries: []string{script}, EnvPrefix: "CB_SKIP_TEST"})
	defer h.Close()
	_, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "b1", Workspace: dir},
		SessionID: "old-sid",
		Prompt:    "hello",
	})
	if !errors.Is(err, ErrSessionResumeUnavailable) {
		t.Fatalf("expected ErrSessionResumeUnavailable when agent advertises resume=false & loadSession=false, got %v", err)
	}
	rawLog, _ := os.ReadFile(logFile)
	if strings.Contains(string(rawLog), "RESUME") || strings.Contains(string(rawLog), "NEW") {
		t.Fatalf("expected neither session/resume nor session/new to be called, got:\n%s", rawLog)
	}
}

func TestHasRuntimeSessionAcrossHarnesses(t *testing.T) {
	t.Parallel()

	t.Run("claude", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "claude-cfg")
		ws := filepath.Join(tmp, "ws")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		encoded := strings.NewReplacer("/", "-", "\\", "-", ".", "-").Replace(filepath.Clean(ws))
		projDir := filepath.Join(cfgDir, "projects", encoded)
		if err := os.MkdirAll(projDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(projDir, "ses-present.jsonl"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		h := NewClaudeHarness()
		bot := config.BotConfig{ID: "c1", Workspace: ws, Env: map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}}
		if !h.HasRuntimeSession(bot, "ses-present") {
			t.Fatal("expected claude HasRuntimeSession=true for existing jsonl")
		}
		if h.HasRuntimeSession(bot, "ses-missing") {
			t.Fatal("expected claude HasRuntimeSession=false for missing jsonl")
		}
	})

	t.Run("codex", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		codexHome := filepath.Join(tmp, "codex-home")
		h := NewCodexHarness()
		bot := config.BotConfig{ID: "cx1", Workspace: tmp, Env: map[string]string{"CODEX_HOME": codexHome}}
		// Before sessions/ exists -> safe true
		if !h.HasRuntimeSession(bot, "th-any") {
			t.Fatal("expected codex HasRuntimeSession=true when sessions/ does not exist")
		}
		sessDir := filepath.Join(codexHome, "sessions", "2026", "12", "15")
		if err := os.MkdirAll(sessDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sessDir, "rollout-2026-12-15-th-present.jsonl"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if !h.HasRuntimeSession(bot, "th-present") {
			t.Fatal("expected codex HasRuntimeSession=true for existing rollout jsonl")
		}
		if h.HasRuntimeSession(bot, "th-missing") {
			t.Fatal("expected codex HasRuntimeSession=false for missing rollout jsonl")
		}
	})

	t.Run("pi", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		sessDir := filepath.Join(tmp, "pi-sessions")
		if err := os.MkdirAll(sessDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sessDir, "pi-present.jsonl"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		h := NewPiHarness()
		bot := config.BotConfig{ID: "p1", Workspace: tmp, Env: map[string]string{"PI_CODING_AGENT_SESSION_DIR": sessDir}}
		if !h.HasRuntimeSession(bot, "pi-present") {
			t.Fatal("expected pi HasRuntimeSession=true for existing jsonl")
		}
		if h.HasRuntimeSession(bot, "pi-missing") {
			t.Fatal("expected pi HasRuntimeSession=false for missing jsonl")
		}
	})

	t.Run("opencode", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		dbPath := filepath.Join(tmp, "opencode.db")
		h := NewOpenCodeHarnessWithDB("", dbPath)
		bot := config.BotConfig{ID: "oc1", Workspace: tmp}
		// Before DB exists -> safe true
		if !h.HasRuntimeSession(bot, "ses_any") {
			t.Fatal("expected opencode HasRuntimeSession=true when DB does not exist")
		}
		db, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`CREATE TABLE session (id TEXT PRIMARY KEY); INSERT INTO session(id) VALUES ('ses_present');`); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
		_ = db.Close()
		if !h.HasRuntimeSession(bot, "ses_present") {
			t.Fatal("expected opencode HasRuntimeSession=true for existing row")
		}
		if h.HasRuntimeSession(bot, "ses_missing") {
			t.Fatal("expected opencode HasRuntimeSession=false for missing row")
		}
	})
}

func TestSessionResumeErrorFormattingAndUnwrap(t *testing.T) {
	t.Parallel()
	cause := fmt.Errorf("underlying boom")
	err := WrapSessionResumeUnavailable("codex", "th-42", "thread_resume_failed", cause)
	if !errors.Is(err, ErrSessionResumeUnavailable) {
		t.Fatalf("expected errors.Is(err, ErrSessionResumeUnavailable)")
	}
	if !errors.Is(err, cause) {
		t.Fatalf("expected errors.Is(err, cause)")
	}
	var sre *SessionResumeError
	if !errors.As(err, &sre) || sre.Harness != "codex" || sre.SessionID != "th-42" || sre.Reason != "thread_resume_failed" {
		t.Fatalf("unexpected SessionResumeError: %+v", sre)
	}
}

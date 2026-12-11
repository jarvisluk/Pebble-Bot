package cli

import (
	"bot-hub/internal/channel"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type cliHealthNoopHarness struct{ kind string }

func (n cliHealthNoopHarness) Kind() string                             { return n.kind }
func (n cliHealthNoopHarness) Label() string                            { return n.kind }
func (n cliHealthNoopHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (n cliHealthNoopHarness) Close()                                   {}
func (n cliHealthNoopHarness) RunTurn(context.Context, harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{}, nil
}

func TestHealthCLIDefaultAndOnlyIssuesModes(t *testing.T) {
	var tick atomic.Int32
	var healthy atomic.Bool
	healthy.Store(true)

	var lastQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			http.NotFound(w, r)
			return
		}
		lastQuery = r.URL.RawQuery
		n := tick.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if healthy.Load() {
			_, _ = fmt.Fprintf(w, `{"healthy":true,"checkedAt":"2026-12-12T12:%02d:00Z","stuckSec":900,"summary":{"bots":2,"issues":0},"issues":[]}`, n%60)
			return
		}
		// Return intentionally unsorted issues with changing checkedAt timestamps to verify
		// CLI deterministic sorting and timestamp-free output for watchCommand SHA-256 dedup.
		_, _ = fmt.Fprintf(w, `{
			"healthy": false,
			"checkedAt": "2026-12-12T12:%02d:00Z",
			"stuckSec": 900,
			"summary": {"bots": 2, "issues": 3, "errors": 2, "warnings": 1},
			"issues": [
				{"severity":"warn","kind":"bot","code":"queue_backlog","botId":"mercury","message":"main lane queue backlog (>= 8)","detail":"9 queued"},
				{"severity":"error","kind":"routine","code":"routine_error","botId":"mercury","targetId":"copytrade-watch","message":"last routine run failed: upstream 502"},
				{"severity":"error","kind":"harness","code":"harness_needs_login","targetId":"claude","message":"harness claude requires login","detail":"Sign in to Claude account"}
			]
		}`, n%60)
	}))
	defer srv.Close()

	t.Setenv("PEBBLE_URL", srv.URL)
	t.Setenv("PEBBLE_BOT_ID", "ops")
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_test_tok")
	t.Setenv("PEBBLE_MCP_ROLE", "")

	cwd := t.TempDir()
	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runMain(args, cwd, strings.NewReader(""), &out, &errBuf)
		return out.String(), errBuf.String(), code
	}

	// 1. Default JSON output when healthy + query parameter forwarding.
	out, errOut, code := run("health", "--stuck-sec", "120", "--no-harnesses")
	if code != 0 || errOut != "" {
		t.Fatalf("pebble health default failed: code=%d err=%q out=%q", code, errOut, out)
	}
	if lastQuery != "checkHarnesses=0&stuckSec=120" {
		t.Fatalf("unexpected query: %q", lastQuery)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(out), &parsed); err != nil || parsed["healthy"] != true {
		t.Fatalf("expected valid JSON health report, err=%v out=%s", err, out)
	}

	// 2. --only-issues when healthy MUST print completely empty stdout and exit 0.
	out, errOut, code = run("health", "--only-issues")
	if code != 0 || errOut != "" || out != "" {
		t.Fatalf("expected empty stdout & exit 0 when healthy with --only-issues, got code=%d out=%q err=%q", code, out, errOut)
	}

	// 3. --only-issues when unhealthy prints deterministic, sorted, timestamp-free lines & exits 0.
	healthy.Store(false)
	out1, errOut1, code1 := run("health", "--only-issues")
	if code1 != 0 || errOut1 != "" {
		t.Fatalf("pebble health --only-issues unhealthy failed: code=%d err=%q out=%q", code1, errOut1, out1)
	}
	out2, errOut2, code2 := run("health", "--only-issues")
	if code2 != 0 || errOut2 != "" {
		t.Fatalf("second pebble health --only-issues failed: code=%d err=%q out=%q", code2, errOut2, out2)
	}
	if out1 != out2 {
		t.Fatalf("expected byte-identical output across ticks with different checkedAt:\nout1:\n%s\nout2:\n%s", out1, out2)
	}
	wantLines := strings.Join([]string{
		"[error] harness_needs_login target=claude: harness claude requires login",
		"[error] routine_error bot=mercury target=copytrade-watch: last routine run failed: upstream 502",
		"[warn] queue_backlog bot=mercury: main lane queue backlog (>= 8)",
	}, "\n") + "\n"
	if out1 != wantLines {
		t.Fatalf("unexpected --only-issues output:\ngot:\n%s\nwant:\n%s", out1, wantLines)
	}
	if strings.Contains(out1, "2026-12-12") {
		t.Fatalf("--only-issues output must not contain timestamps: %q", out1)
	}

	// 4. --json explicitly prints full structured report even when unhealthy.
	outJSON, errJSON, codeJSON := run("health", "--json")
	if codeJSON != 0 || errJSON != "" || !strings.Contains(outJSON, `"checkedAt"`) || !strings.Contains(outJSON, `"issues"`) {
		t.Fatalf("pebble health --json failed: code=%d err=%q out=%q", codeJSON, errJSON, outJSON)
	}

	// 5. Validation errors: negative --stuck-sec and unexpected positional args.
	if _, errBad, codeBad := run("health", "--stuck-sec", "-1"); codeBad == 0 || !strings.Contains(errBad, "--stuck-sec") {
		t.Fatalf("expected error on negative --stuck-sec, got code=%d err=%q", codeBad, errBad)
	}
	if _, errBad, codeBad := run("health", "extra-arg"); codeBad == 0 || !strings.Contains(errBad, "unexpected arguments") {
		t.Fatalf("expected error on positional args, got code=%d err=%q", codeBad, errBad)
	}

	// 6. computer_use role is blocked.
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	if _, errCU, codeCU := run("health", "--only-issues"); codeCU == 0 || !strings.Contains(errCU, "computer-use") {
		t.Fatalf("expected computer_use rejection, got code=%d err=%q", codeCU, errCU)
	}
}

func TestHealthCLIWorkspaceScopedTokenEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(cliHealthNoopHarness{kind: "opencode"})
	wsOps := filepath.Join(tmp, "workspaces", "ops")
	wsPriv := filepath.Join(tmp, "workspaces", "priv")
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: wsOps, Harness: "opencode"},
			{
				ID:              "priv",
				Name:            "Private",
				Workspace:       wsPriv,
				Harness:         "opencode",
				PrivateSessions: true,
				Schedules: []config.ScheduleConfig{
					{ID: "sync", Name: "Sync", EveryMinutes: 15, Prompt: "sync"},
				},
			},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	httpSrv := channel.NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: port, APIToken: "master-only-secret"})
	startErr := make(chan error, 1)
	go func() {
		startErr <- httpSrv.Start()
	}()
	defer func() {
		_ = httpSrv.Shutdown(context.Background())
		<-startErr
	}()

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	ready := false
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if resp, gerr := http.Get(baseURL + "/healthz"); gerr == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("timed out waiting for HTTPServer on %s", baseURL)
	}

	// Provision bot workspace using EnsureWorkspaceWithToken (writes .pebble/context.json
	// without master token + opencode.json with ONLY a hub-issued bot-scoped pbl_s_ token).
	cfg.HTTP = config.HTTPConfig{Host: "127.0.0.1", Port: port, APIToken: "master-only-secret"}
	opsTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"})
	defer h.RevokeScopedToken(opsTok)
	opsBot := cfg.Bots[0]
	if err := config.EnsureWorkspaceWithToken(&opsBot, cfg, "", opsTok); err != nil {
		t.Fatal(err)
	}
	// Verify master token is never written to workspace files.
	ctxRaw, err := os.ReadFile(filepath.Join(wsOps, config.WorkspaceContextDir, config.WorkspaceContextFile))
	if err != nil {
		t.Fatal(err)
	}
	ocRaw, err := os.ReadFile(filepath.Join(wsOps, "opencode.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ctxRaw), "master-only-secret") || strings.Contains(string(ocRaw), "master-only-secret") {
		t.Fatalf("master token leaked into workspace files")
	}

	// Scrub env vars just like watchCommand does.
	t.Setenv("PEBBLE_URL", "")
	t.Setenv("BOT_HUB_URL", "")
	t.Setenv("PEBBLE_BOT_ID", "")
	t.Setenv("BOT_HUB_BOT_ID", "")
	t.Setenv("PEBBLE_API_TOKEN", "")
	t.Setenv("BOT_HUB_API_TOKEN", "")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	t.Setenv("PEBBLE_TASK_ID", "")

	// Healthy fleet -> empty stdout, exit 0.
	var out, errBuf bytes.Buffer
	code := runCommand(context.Background(), []string{"health", "--only-issues", "--no-harnesses"}, wsOps, &out, &errBuf)
	if code != 0 || errBuf.Len() != 0 || out.Len() != 0 {
		t.Fatalf("expected healthy empty stdout via workspace scoped token, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// Inject private bot routine error -> flagged cleanly without leaking private error string.
	if _, err := store.RecordRoutineRun(state.RoutineRun{
		BotID:     "priv",
		RoutineID: "sync",
		Status:    "error",
		Error:     "super-secret-credentials-expired",
	}); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errBuf.Reset()
	code = runCommand(context.Background(), []string{"health", "--only-issues", "--no-harnesses"}, wsOps, &out, &errBuf)
	if code != 0 || errBuf.Len() != 0 {
		t.Fatalf("expected unhealthy exit 0 via workspace scoped token, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	wantLine := "[error] routine_error bot=priv target=sync: last routine run failed\n"
	if out.String() != wantLine {
		t.Fatalf("unexpected redacted line:\ngot:  %q\nwant: %q", out.String(), wantLine)
	}
	if strings.Contains(out.String(), "super-secret-credentials-expired") {
		t.Fatalf("private bot error leaked via CLI: %q", out.String())
	}
}

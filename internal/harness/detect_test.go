package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDetectHarnessAndPreference(t *testing.T) {
	origLookPath := lookPathFunc
	origExtraDirs := extraBinDirsFunc
	t.Cleanup(func() {
		lookPathFunc = origLookPath
		extraBinDirsFunc = origExtraDirs
	})

	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("AGY_BIN", "")
	extraBinDirsFunc = func() []string {
		return []string{
			filepath.Join(fakeHome, ".opencode", "bin"),
			filepath.Join(fakeHome, ".local", "bin"),
			filepath.Join(fakeHome, ".qoder", "bin"),
			filepath.Join(fakeHome, ".grok", "bin"),
		}
	}

	lookPathFunc = func(string) (string, error) {
		return "", errors.New("not found")
	}
	for _, kind := range []string{"opencode", "codebuddy", "qoder", "codex", "claude", "grok", "trae", "pi", "dsh", "agy"} {
		if ok, p := DetectHarness(kind); ok || p != "" {
			t.Fatalf("expected %s not installed, got ok=%v path=%q", kind, ok, p)
		}
	}
	if got := PreferredInstalledHarness(); got != "" {
		t.Fatalf("PreferredInstalledHarness = %q, want empty", got)
	}

	localBin := filepath.Join(fakeHome, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}
	agyBin := filepath.Join(localBin, "agy")
	if err := os.WriteFile(agyBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, p := DetectHarness("agy"); !ok || p != agyBin {
		t.Fatalf("DetectHarness(agy) fallback = (%v, %q), want %q", ok, p, agyBin)
	}
	if got := PreferredInstalledHarness(); got != "agy" {
		t.Fatalf("PreferredInstalledHarness = %q, want agy", got)
	}

	lookPathFunc = func(bin string) (string, error) {
		switch bin {
		case "claude":
			return "/usr/local/bin/claude", nil
		case "pi":
			return "/usr/local/bin/pi", nil
		default:
			return "", errors.New("not found")
		}
	}
	if ok, p := DetectHarness("claude"); !ok || p != "/usr/local/bin/claude" {
		t.Fatalf("DetectHarness(claude) = (%v, %q)", ok, p)
	}
	if got := PreferredInstalledHarness(); got != "claude" {
		t.Fatalf("PreferredInstalledHarness = %q, want claude", got)
	}

	qoderDir := filepath.Join(fakeHome, ".qoder", "bin")
	if err := os.MkdirAll(qoderDir, 0o755); err != nil {
		t.Fatal(err)
	}
	qoderBin := filepath.Join(qoderDir, "qoder")
	if err := os.WriteFile(qoderBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, p := DetectHarness("qoder"); !ok || p != qoderBin {
		t.Fatalf("DetectHarness(qoder) = (%v, %q), want %q", ok, p, qoderBin)
	}
	if got := PreferredInstalledHarness(); got != "qoder" {
		t.Fatalf("PreferredInstalledHarness = %q, want qoder", got)
	}

	ocDir := filepath.Join(fakeHome, ".opencode", "bin")
	if err := os.MkdirAll(ocDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ocBin := filepath.Join(ocDir, "opencode")
	if err := os.WriteFile(ocBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, p := DetectHarness("opencode"); !ok || p != ocBin {
		t.Fatalf("DetectHarness(opencode) fallback = (%v, %q), want %q", ok, p, ocBin)
	}
	if got := PreferredInstalledHarness(); got != "opencode" {
		t.Fatalf("PreferredInstalledHarness = %q, want opencode", got)
	}
}

func TestDetectHarnessAuth(t *testing.T) {
	origLookPath := lookPathFunc
	origAuthCheck := runAuthCheckFunc
	t.Cleanup(func() {
		lookPathFunc = origLookPath
		runAuthCheckFunc = origAuthCheck
	})

	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("CODEBUDDY_API_KEY", "")
	t.Setenv("QODER_API_KEY", "")
	t.Setenv("XAI_API_KEY", "")

	lookPathFunc = func(bin string) (string, error) {
		return "/usr/local/bin/" + bin, nil
	}
	runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) {
		return 1, "not logged in", errors.New("exit 1")
	}

	if st, _ := DetectHarnessAuth(context.Background(), "opencode"); st != "ready" {
		t.Fatalf("opencode auth = %q, want ready", st)
	}

	if st, _ := DetectHarnessAuth(context.Background(), "codex"); st != "needs_login" {
		t.Fatalf("codex auth = %q, want needs_login", st)
	}

	codexDir := filepath.Join(fakeHome, ".codex")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexDir, "auth.json"), []byte(`{"token":"abc"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, _ := DetectHarnessAuth(context.Background(), "codex"); st != "ready" {
		t.Fatalf("codex auth with auth.json = %q, want ready", st)
	}

	if st, _ := DetectHarnessAuth(context.Background(), "codebuddy"); st != "needs_login" {
		t.Fatalf("codebuddy auth = %q, want needs_login", st)
	}
	cbDir := filepath.Join(fakeHome, ".codebuddy")
	if err := os.MkdirAll(cbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cbDir, "auth.json"), []byte(`{"uid":"1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, _ := DetectHarnessAuth(context.Background(), "codebuddy"); st != "ready" {
		t.Fatalf("codebuddy auth with auth.json = %q, want ready", st)
	}

	runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) {
		return 0, `{"loggedIn":true}`, nil
	}
	if st, _ := DetectHarnessAuth(context.Background(), "claude"); st != "ready" {
		t.Fatalf("claude auth = %q, want ready", st)
	}

	if st, _ := DetectHarnessAuth(context.Background(), "grok"); st != "needs_login" {
		t.Fatalf("grok auth = %q, want needs_login", st)
	}
	grokDir := filepath.Join(fakeHome, ".grok")
	if err := os.MkdirAll(grokDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(grokDir, "auth.json"), []byte(`{"token":"xai"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, _ := DetectHarnessAuth(context.Background(), "grok"); st != "ready" {
		t.Fatalf("grok auth with auth.json = %q, want ready", st)
	}
}

func TestDetectHarnessAuthClaudeLoggedInFalse(t *testing.T) {
	origLookPath := lookPathFunc
	origAuthCheck := runAuthCheckFunc
	t.Cleanup(func() {
		lookPathFunc = origLookPath
		runAuthCheckFunc = origAuthCheck
	})

	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("ANTHROPIC_API_KEY", "")
	lookPathFunc = func(bin string) (string, error) {
		return "/usr/local/bin/" + bin, nil
	}

	cases := []struct {
		name string
		out  string
		want string
	}{
		{name: "pretty JSON false", out: `{"loggedIn": false}`, want: "needs_login"},
		{name: "compact JSON false", out: `{"loggedIn":false}`, want: "needs_login"},
		{name: "extra whitespace JSON false", out: `{ "loggedIn" : false, "authMethod": "none" }`, want: "needs_login"},
		{name: "prefixed text false", out: `Status: {"loggedIn": false}`, want: "needs_login"},
		{name: "plain text not logged in", out: "Not logged in", want: "needs_login"},
		{name: "JSON true", out: `{"loggedIn": true}`, want: "ready"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) {
				return 0, tc.out, nil
			}
			got, _ := DetectHarnessAuth(context.Background(), "claude")
			if got != tc.want {
				t.Fatalf("DetectHarnessAuth(claude) for %q = %q, want %q", tc.out, got, tc.want)
			}
		})
	}
}

func TestDetectHarnessAuthCachedTimeoutDoesNotCacheNeedsLogin(t *testing.T) {
	origLookPath := lookPathFunc
	origAuthCheck := runAuthCheckFunc
	t.Cleanup(func() {
		lookPathFunc = origLookPath
		runAuthCheckFunc = origAuthCheck
		InvalidateAuthCache()
	})

	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("CODEX_HOME", "")
	InvalidateAuthCache()

	lookPathFunc = func(bin string) (string, error) {
		return "/usr/local/bin/" + bin, nil
	}

	calls := 0
	runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) {
		calls++
		if calls == 1 {
			return -1, "", context.DeadlineExceeded
		}
		if calls == 2 {
			return -1, "", context.Canceled
		}
		return 0, `{"loggedIn":true}`, nil
	}

	st, _ := DetectHarnessAuthCached(context.Background(), "claude")
	if st != "unknown" {
		t.Fatalf("first DetectHarnessAuthCached on timeout = %q, want unknown", st)
	}

	st, _ = DetectHarnessAuthCached(context.Background(), "claude")
	if st != "unknown" || calls != 1 {
		t.Fatalf("second DetectHarnessAuthCached during unknown backoff = (%q, calls=%d), want (unknown, 1)", st, calls)
	}

	InvalidateAuthCache()
	st, _ = DetectHarnessAuthCached(context.Background(), "claude")
	if st != "unknown" {
		t.Fatalf("DetectHarnessAuthCached on cancel after invalidate = %q, want unknown", st)
	}

	InvalidateAuthCache()
	st, _ = DetectHarnessAuthCached(context.Background(), "claude")
	if st != "ready" {
		t.Fatalf("third DetectHarnessAuthCached after recovery = %q, want ready", st)
	}
	if calls != 3 {
		t.Fatalf("expected 3 probes across invalidations, got %d", calls)
	}
	st, _ = DetectHarnessAuthCached(context.Background(), "claude")
	if st != "ready" || calls != 3 {
		t.Fatalf("expected cached ready without extra probe, got st=%q calls=%d", st, calls)
	}
}

func TestDetectHarnessAuthCachedSingleflight(t *testing.T) {
	origLookPath := lookPathFunc
	origAuthCheck := runAuthCheckFunc
	t.Cleanup(func() {
		lookPathFunc = origLookPath
		runAuthCheckFunc = origAuthCheck
		InvalidateAuthCache()
	})

	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("QODER_API_KEY", "")
	InvalidateAuthCache()

	lookPathFunc = func(bin string) (string, error) {
		return "/usr/local/bin/" + bin, nil
	}

	var calls atomic.Int32
	gate := make(chan struct{})
	runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) {
		calls.Add(1)
		<-gate
		return -1, "", context.DeadlineExceeded
	}

	const workers = 10
	var wg sync.WaitGroup
	results := make([]string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			st, _ := DetectHarnessAuthCached(context.Background(), "qoder")
			results[idx] = st
		}(i)
	}

	time.Sleep(30 * time.Millisecond)
	close(gate)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("concurrent DetectHarnessAuthCached triggered %d probes, want 1", got)
	}
	for i, st := range results {
		if st != "unknown" {
			t.Fatalf("worker %d got %q, want unknown", i, st)
		}
	}
}

func TestDetectHarnessHonorsBinAndConfigDirEnvOverrides(t *testing.T) {
	origLookPath := lookPathFunc
	origAuthCheck := runAuthCheckFunc
	t.Cleanup(func() {
		lookPathFunc = origLookPath
		runAuthCheckFunc = origAuthCheck
	})

	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("ANTHROPIC_API_KEY", "")

	customBin := filepath.Join(fakeHome, "custom-claude")
	if err := os.WriteFile(customBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_BIN", customBin)
	lookPathFunc = func(string) (string, error) {
		return "", errors.New("not found")
	}
	if ok, p := DetectHarness("claude"); !ok || p != customBin {
		t.Fatalf("DetectHarness(claude) with CLAUDE_BIN = (%v, %q), want (true, %q)", ok, p, customBin)
	}

	customCodexHome := filepath.Join(fakeHome, "alt-codex")
	if err := os.MkdirAll(customCodexHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(customCodexHome, "auth.json"), []byte(`{"token":"ok"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", customCodexHome)
	lookPathFunc = func(bin string) (string, error) {
		return "/usr/local/bin/" + bin, nil
	}
	runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) {
		return 1, "not logged in", errors.New("exit 1")
	}
	if st, _ := DetectHarnessAuth(context.Background(), "codex"); st != "ready" {
		t.Fatalf("DetectHarnessAuth(codex) with CODEX_HOME = %q, want ready", st)
	}
}

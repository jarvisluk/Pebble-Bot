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
	origLookPath, origExtraDirs := lookPathFunc, extraBinDirsFunc
	t.Cleanup(func() { lookPathFunc, extraBinDirsFunc = origLookPath, origExtraDirs })
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("AGY_BIN", "")
	extraBinDirsFunc = func() []string {
		return []string{filepath.Join(fakeHome, ".opencode", "bin"), filepath.Join(fakeHome, ".local", "bin"), filepath.Join(fakeHome, ".qoder", "bin"), filepath.Join(fakeHome, ".grok", "bin")}
	}
	lookPathFunc = func(string) (string, error) { return "", errors.New("not found") }
	for _, kind := range []string{"opencode", "codebuddy", "qoder", "codex", "claude", "grok", "trae", "pi", "dsh", "agy"} {
		if ok, p := DetectHarness(kind); ok || p != "" {
			t.Fatalf("expected %s not installed, got ok=%v path=%q", kind, ok, p)
		}
	}
	tbGotEq(t, PreferredInstalledHarness(), "", "PreferredInstalledHarness = %q, want empty")
	localBin := filepath.Join(fakeHome, ".local", "bin")
	tbMust(t, os.MkdirAll(localBin, 0o755))
	agyBin := filepath.Join(localBin, "agy")
	tbMust(t, os.WriteFile(agyBin, []byte("#!/bin/sh\n"), 0o755))
	if ok, p := DetectHarness("agy"); !ok || p != agyBin {
		t.Fatalf("DetectHarness(agy) fallback = (%v, %q), want %q", ok, p, agyBin)
	}
	tbGotEq(t, PreferredInstalledHarness(), "agy", "PreferredInstalledHarness = %q, want agy")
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
	tbGotEq(t, PreferredInstalledHarness(), "claude", "PreferredInstalledHarness = %q, want claude")
	qoderDir := filepath.Join(fakeHome, ".qoder", "bin")
	tbMust(t, os.MkdirAll(qoderDir, 0o755))
	qoderBin := filepath.Join(qoderDir, "qoder")
	tbMust(t, os.WriteFile(qoderBin, []byte("#!/bin/sh\n"), 0o755))
	if ok, p := DetectHarness("qoder"); !ok || p != qoderBin {
		t.Fatalf("DetectHarness(qoder) = (%v, %q), want %q", ok, p, qoderBin)
	}
	tbGotEq(t, PreferredInstalledHarness(), "qoder", "PreferredInstalledHarness = %q, want qoder")
	ocDir := filepath.Join(fakeHome, ".opencode", "bin")
	tbMust(t, os.MkdirAll(ocDir, 0o755))
	ocBin := filepath.Join(ocDir, "opencode")
	tbMust(t, os.WriteFile(ocBin, []byte("#!/bin/sh\n"), 0o755))
	if ok, p := DetectHarness("opencode"); !ok || p != ocBin {
		t.Fatalf("DetectHarness(opencode) fallback = (%v, %q), want %q", ok, p, ocBin)
	}
	tbGotEq(t, PreferredInstalledHarness(), "opencode", "PreferredInstalledHarness = %q, want opencode")
}
func TestDetectHarnessAuth(t *testing.T) {
	origLookPath, origAuthCheck := lookPathFunc, runAuthCheckFunc
	t.Cleanup(func() { lookPathFunc, runAuthCheckFunc = origLookPath, origAuthCheck })
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("CODEBUDDY_API_KEY", "")
	t.Setenv("QODER_API_KEY", "")
	t.Setenv("XAI_API_KEY", "")
	lookPathFunc = func(bin string) (string, error) { return "/usr/local/bin/" + bin, nil }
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
	tbMust(t, os.MkdirAll(codexDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(codexDir, "auth.json"), []byte(`{"token":"abc"}`), 0o600))
	if st, _ := DetectHarnessAuth(context.Background(), "codex"); st != "ready" {
		t.Fatalf("codex auth with auth.json = %q, want ready", st)
	}
	if st, _ := DetectHarnessAuth(context.Background(), "codebuddy"); st != "needs_login" {
		t.Fatalf("codebuddy auth = %q, want needs_login", st)
	}
	cbDir := filepath.Join(fakeHome, ".codebuddy")
	tbMust(t, os.MkdirAll(cbDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(cbDir, "auth.json"), []byte(`{"uid":"1"}`), 0o600))
	if st, _ := DetectHarnessAuth(context.Background(), "codebuddy"); st != "ready" {
		t.Fatalf("codebuddy auth with auth.json = %q, want ready", st)
	}
	runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) { return 0, `{"loggedIn":true}`, nil }
	if st, _ := DetectHarnessAuth(context.Background(), "claude"); st != "ready" {
		t.Fatalf("claude auth = %q, want ready", st)
	}
	if st, _ := DetectHarnessAuth(context.Background(), "grok"); st != "needs_login" {
		t.Fatalf("grok auth = %q, want needs_login", st)
	}
	grokDir := filepath.Join(fakeHome, ".grok")
	tbMust(t, os.MkdirAll(grokDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(grokDir, "auth.json"), []byte(`{"token":"xai"}`), 0o600))
	if st, _ := DetectHarnessAuth(context.Background(), "grok"); st != "ready" {
		t.Fatalf("grok auth with auth.json = %q, want ready", st)
	}
}
func TestDetectHarnessAuthClaudeLoggedInFalse(t *testing.T) {
	origLookPath, origAuthCheck := lookPathFunc, runAuthCheckFunc
	t.Cleanup(func() { lookPathFunc, runAuthCheckFunc = origLookPath, origAuthCheck })
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("ANTHROPIC_API_KEY", "")
	lookPathFunc = func(bin string) (string, error) { return "/usr/local/bin/" + bin, nil }
	cases := []struct {
		name, out, want string
	}{{name: "pretty JSON false", out: `{"loggedIn": false}`, want: "needs_login"}, {name: "compact JSON false", out: `{"loggedIn":false}`, want: "needs_login"}, {name: "extra whitespace JSON false", out: `{ "loggedIn" : false, "authMethod": "none" }`, want: "needs_login"}, {name: "prefixed text false", out: `Status: {"loggedIn": false}`, want: "needs_login"}, {name: "plain text not logged in", out: "Not logged in", want: "needs_login"}, {name: "JSON true", out: `{"loggedIn": true}`, want: "ready"}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) { return 0, tc.out, nil }
			got, _ := DetectHarnessAuth(context.Background(), "claude")
			tbFailIf(t, got != tc.want, "DetectHarnessAuth(claude) for %q = %q, want %q", tc.out, got, tc.want)
		})
	}
}
func TestDetectHarnessAuthCachedTimeoutDoesNotCacheNeedsLogin(t *testing.T) {
	origLookPath, origAuthCheck := lookPathFunc, runAuthCheckFunc
	t.Cleanup(func() {
		lookPathFunc, runAuthCheckFunc = origLookPath, origAuthCheck
		InvalidateAuthCache()
	})
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("CODEX_HOME", "")
	InvalidateAuthCache()
	lookPathFunc = func(bin string) (string, error) { return "/usr/local/bin/" + bin, nil }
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
	tbFailIf(t, st != "unknown", "first DetectHarnessAuthCached on timeout = %q, want unknown", st)
	st, _ = DetectHarnessAuthCached(context.Background(), "claude")
	tbFailIf(t, st != "unknown" || calls != 1, "second DetectHarnessAuthCached during unknown backoff = (%q, calls=%d), want (unknown, 1)", st, calls)
	InvalidateAuthCache()
	st, _ = DetectHarnessAuthCached(context.Background(), "claude")
	tbFailIf(t, st != "unknown", "DetectHarnessAuthCached on cancel after invalidate = %q, want unknown", st)
	InvalidateAuthCache()
	st, _ = DetectHarnessAuthCached(context.Background(), "claude")
	tbFailIf(t, st != "ready", "third DetectHarnessAuthCached after recovery = %q, want ready", st)
	tbFailIf(t, calls != 3, "expected 3 probes across invalidations, got %d", calls)
	st, _ = DetectHarnessAuthCached(context.Background(), "claude")
	tbFailIf(t, st != "ready" || calls != 3, "expected cached ready without extra probe, got st=%q calls=%d", st, calls)
}
func TestDetectHarnessAuthCachedSingleflight(t *testing.T) {
	origLookPath, origAuthCheck := lookPathFunc, runAuthCheckFunc
	t.Cleanup(func() {
		lookPathFunc, runAuthCheckFunc = origLookPath, origAuthCheck
		InvalidateAuthCache()
	})
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("QODER_API_KEY", "")
	InvalidateAuthCache()
	lookPathFunc = func(bin string) (string, error) { return "/usr/local/bin/" + bin, nil }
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
	tbGotEq(t, calls.Load(), 1, "concurrent DetectHarnessAuthCached triggered %d probes, want 1")
	for i, st := range results {
		tbFailIf(t, st != "unknown", "worker %d got %q, want unknown", i, st)
	}
}
func TestDetectHarnessHonorsBinAndConfigDirEnvOverrides(t *testing.T) {
	origLookPath, origAuthCheck := lookPathFunc, runAuthCheckFunc
	t.Cleanup(func() { lookPathFunc, runAuthCheckFunc = origLookPath, origAuthCheck })
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	customBin := filepath.Join(fakeHome, "custom-claude")
	tbMust(t, os.WriteFile(customBin, []byte("#!/bin/sh\n"), 0o755))
	t.Setenv("CLAUDE_BIN", customBin)
	lookPathFunc = func(string) (string, error) { return "", errors.New("not found") }
	if ok, p := DetectHarness("claude"); !ok || p != customBin {
		t.Fatalf("DetectHarness(claude) with CLAUDE_BIN = (%v, %q), want (true, %q)", ok, p, customBin)
	}
	customCodexHome := filepath.Join(fakeHome, "alt-codex")
	tbMust(t, os.MkdirAll(customCodexHome, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(customCodexHome, "auth.json"), []byte(`{"token":"ok"}`), 0o600))
	t.Setenv("CODEX_HOME", customCodexHome)
	lookPathFunc = func(bin string) (string, error) { return "/usr/local/bin/" + bin, nil }
	runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) {
		return 1, "not logged in", errors.New("exit 1")
	}
	if st, _ := DetectHarnessAuth(context.Background(), "codex"); st != "ready" {
		t.Fatalf("DetectHarnessAuth(codex) with CODEX_HOME = %q, want ready", st)
	}
}
func TestDetectHarnessAuthCachedStaleWhileRevalidate(t *testing.T) {
	origLookPath, origAuthCheck := lookPathFunc, runAuthCheckFunc
	t.Cleanup(func() { lookPathFunc, runAuthCheckFunc = origLookPath, origAuthCheck; InvalidateAuthCache() })
	InvalidateAuthCache()
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("ANTHROPIC_API_KEY", "")
	lookPathFunc = func(bin string) (string, error) { return "/usr/local/bin/" + bin, nil }
	var calls atomic.Int32
	refreshGate := make(chan struct{})
	runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) {
		n := calls.Add(1)
		if n == 1 {
			return 1, `{"loggedIn":false}`, errors.New("exit 1")
		}
		<-refreshGate
		return 0, `{"loggedIn":true}`, nil
	}
	st, _ := DetectHarnessAuthCached(context.Background(), "claude")
	tbFailIf(t, st != "needs_login", "initial status = %q, want needs_login", st)

	// Expire the cached entry artificially so the next call exercises SWR.
	authCacheMu.Lock()
	ent := authCache["claude"]
	ent.fetched = time.Now().Add(-10 * time.Minute)
	authCache["claude"] = ent
	authCacheMu.Unlock()

	t0 := time.Now()
	st, _ = DetectHarnessAuthCached(context.Background(), "claude")
	elapsed := time.Since(t0)
	tbFailIf(t, st != "needs_login", "stale-while-revalidate status = %q, want needs_login", st)
	tbFailIf(t, elapsed > 100*time.Millisecond, "stale-while-revalidate blocked for %v", elapsed)

	close(refreshGate)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cur, _ := DetectHarnessAuthCached(context.Background(), "claude"); cur == "ready" {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("background SWR refresh did not update cache to ready (calls=%d)", calls.Load())
}
func TestDetectHarnessAuthCachedColdBootNonBlockingAndFreshSync(t *testing.T) {
	origLookPath, origAuthCheck, origWait := lookPathFunc, runAuthCheckFunc, authColdWaitTimeout
	t.Cleanup(func() {
		lookPathFunc, runAuthCheckFunc, authColdWaitTimeout = origLookPath, origAuthCheck, origWait
		InvalidateAuthCache()
	})
	authColdWaitTimeout = 35 * time.Millisecond
	// Simulate a cold process boot (empty cache, never explicitly invalidated).
	authCacheMu.Lock()
	clear(authCache)
	clear(authInflight)
	authSyncAll = false
	clear(authSyncDone)
	authCacheMu.Unlock()
	InvalidateDetectCache()

	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	lookPathFunc = func(bin string) (string, error) { return "/usr/local/bin/" + bin, nil }

	var calls atomic.Int32
	gate := make(chan struct{})
	runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) {
		n := calls.Add(1)
		if n == 1 {
			<-gate
			return 1, `{"loggedIn":false}`, errors.New("exit 1")
		}
		time.Sleep(60 * time.Millisecond)
		return 0, `{"loggedIn":true}`, nil
	}

	t0 := time.Now()
	st, _ := DetectHarnessAuthCached(context.Background(), "claude")
	elapsed := time.Since(t0)
	tbFailIf(t, st != "unknown", "cold-boot slow probe status = %q, want unknown", st)
	tbFailIf(t, elapsed > 180*time.Millisecond, "cold-boot slow probe blocked for %v, want <= 180ms", elapsed)

	// Unblock background probe and verify cache populates with real status without a second probe.
	close(gate)
	deadline := time.Now().Add(2 * time.Second)
	populated := false
	for time.Now().Before(deadline) {
		if cur, _ := DetectHarnessAuthCached(context.Background(), "claude"); cur == "needs_login" {
			populated = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailIf(t, !populated, "cold-boot background probe did not populate cache to needs_login (calls=%d)", calls.Load())
	tbGotEq(t, calls.Load(), 1, "expected 1 probe during cold boot, got %d")

	// Explicit invalidation (?fresh=1) must remain synchronous even when slower than authColdWaitTimeout.
	InvalidateAuthCache()
	st, _ = DetectHarnessAuthCached(context.Background(), "claude")
	tbFailIf(t, st != "ready", "fresh probe after InvalidateAuthCache = %q, want ready", st)
	tbGotEq(t, calls.Load(), 2, "expected 2 probes total after fresh refresh, got %d")
}

func TestDetectHarnessAuthCached_InvalidateDropsStaleInflight(t *testing.T) {
	origLookPath, origAuthCheck, origColdWait := lookPathFunc, runAuthCheckFunc, authColdWaitTimeout
	t.Cleanup(func() {
		lookPathFunc, runAuthCheckFunc, authColdWaitTimeout = origLookPath, origAuthCheck, origColdWait
		InvalidateAuthCache()
	})
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_BIN", "")
	lookPathFunc = func(bin string) (string, error) {
		if bin == "claude" {
			return "/usr/local/bin/claude", nil
		}
		return "", errors.New("not found")
	}
	authColdWaitTimeout = 20 * time.Millisecond

	var calls atomic.Int32
	staleEntered := make(chan struct{})
	releaseStale := make(chan struct{})
	runAuthCheckFunc = func(ctx context.Context, bin string, args ...string) (int, string, error) {
		n := calls.Add(1)
		if n == 1 {
			close(staleEntered)
			<-releaseStale
			return 1, `{"loggedIn":false}`, errors.New("exit 1")
		}
		return 0, `{"loggedIn":true}`, nil
	}

	InvalidateAuthCache()
	// Start probe #1 in a goroutine (InvalidateAuthCache sets authSyncAll=true, so a synchronous
	// caller waits on call.done until probe #1 finishes).
	probe1Done := make(chan struct{})
	go func() {
		defer close(probe1Done)
		_, _ = DetectHarnessAuthCached(context.Background(), "claude")
	}()
	select {
	case <-staleEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for probe #1 to start")
	}

	authCacheMu.Lock()
	staleCall := authInflight["claude"]
	authCacheMu.Unlock()
	tbFailIf(t, staleCall == nil, "expected inflight probe #1")

	// Invalidate while probe #1 is still in flight.
	InvalidateAuthCache()

	// Next call must start probe #2 and return "ready", not wait on/reuse stale probe #1.
	st, _ := DetectHarnessAuthCached(context.Background(), "claude")
	tbFailIf(t, st != "ready", "expected ready from fresh probe #2, got %q", st)
	tbGotEq(t, calls.Load(), 2, "expected 2 probes after invalidation during inflight, got %d")

	// Release stale probe #1, wait for its goroutine to finish, and verify it does NOT poison "ready".
	close(releaseStale)
	select {
	case <-staleCall.done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for stale probe #1 to finish")
	}
	select {
	case <-probe1Done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for probe #1 caller to return")
	}
	authCacheMu.Lock()
	ent := authCache["claude"]
	authCacheMu.Unlock()
	tbFailIf(t, ent.status != "ready", "stale inflight probe poisoned authCache: got %q, want ready", ent.status)
}

func TestDetectCacheStatsHitsMissesInvalidationsAndConcurrency(t *testing.T) {
	origLookPath, origExtraDirs := lookPathFunc, extraBinDirsFunc
	t.Cleanup(func() {
		lookPathFunc, extraBinDirsFunc = origLookPath, origExtraDirs
		InvalidateDetectCache()
		ResetDetectCacheStatsForTest()
	})
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("CLAUDE_BIN", "")
	extraBinDirsFunc = func() []string { return nil }
	lookPathFunc = func(bin string) (string, error) {
		if bin == "claude" {
			return "/usr/local/bin/claude", nil
		}
		return "", errors.New("not found")
	}

	InvalidateDetectCache()
	ResetDetectCacheStatsForTest()

	if st := DetectCacheStats(); st.Hits != 0 || st.Misses != 0 || st.Invalidations != 0 {
		t.Fatalf("initial DetectCacheStats = %+v, want all zero", st)
	}

	if ok, p := DetectHarnessCached("claude"); !ok || p != "/usr/local/bin/claude" {
		t.Fatalf("first DetectHarnessCached(claude) = (%v, %q), want (true, /usr/local/bin/claude)", ok, p)
	}
	if st := DetectCacheStats(); st.Misses != 1 || st.Hits != 0 || st.Invalidations != 0 {
		t.Fatalf("after first miss DetectCacheStats = %+v, want Misses=1 Hits=0 Invalidations=0", st)
	}

	if ok, p := DetectHarnessCached("claude"); !ok || p != "/usr/local/bin/claude" {
		t.Fatalf("second DetectHarnessCached(claude) = (%v, %q), want (true, /usr/local/bin/claude)", ok, p)
	}
	if st := DetectCacheStats(); st.Misses != 1 || st.Hits != 1 || st.Invalidations != 0 {
		t.Fatalf("after first hit DetectCacheStats = %+v, want Misses=1 Hits=1 Invalidations=0", st)
	}

	const workers = 8
	const iters = 15
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iters {
				DetectHarnessCached("claude")
			}
		}()
	}
	wg.Wait()

	wantHits := int64(1 + workers*iters)
	if st := DetectCacheStats(); st.Hits != wantHits || st.Misses != 1 || st.Invalidations != 0 {
		t.Fatalf("after concurrent calls DetectCacheStats = %+v, want Hits=%d Misses=1 Invalidations=0", st, wantHits)
	}

	InvalidateDetectCache()
	if st := DetectCacheStats(); st.Invalidations != 1 {
		t.Fatalf("after InvalidateDetectCache stats = %+v, want Invalidations=1", st)
	}

	DetectHarnessCached("claude")
	if st := DetectCacheStats(); st.Misses != 2 || st.Hits != wantHits || st.Invalidations != 1 {
		t.Fatalf("after post-invalidation call DetectCacheStats = %+v, want Misses=2 Hits=%d Invalidations=1", st, wantHits)
	}
}

func TestDetectHarnessInstallMetaAndExtraDirs(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	InvalidateDetectCache()
	t.Cleanup(InvalidateDetectCache)

	mm := HarnessInstallMeta("minimax")
	tbFailIf(t, mm.Binary != "mcode" || !mm.CanAutoInstall || !mm.RequiresLogin, "unexpected minimax meta: %+v", mm)
	tbFailIf(t, len(mm.Binaries) != 3 || mm.Binaries[0] != "mcode" || mm.Binaries[1] != "minimax-code" || mm.Binaries[2] != "minimax", "unexpected minimax binaries: %v", mm.Binaries)
	tbFailIf(t, mm.Command != "curl -fsSL https://filecdn.minimax.chat/public/install.sh | bash", "unexpected minimax command: %q", mm.Command)
	tbFailIf(t, mm.URL != "https://github.com/MiniMax-AI/minimax-code", "unexpected minimax URL: %q", mm.URL)

	qoder := HarnessInstallMeta("qoder")
	tbFailIf(t, len(qoder.Binaries) != 4 || qoder.Binaries[0] != "qodercli" || qoder.Binaries[1] != "qoderclicn" || qoder.Binaries[2] != "qoder" || qoder.Binaries[3] != "qodercn", "unexpected qoder binaries: %v", qoder.Binaries)

	kimi := HarnessInstallMeta("kimi")
	tbFailIf(t, !kimi.CanAutoInstall || kimi.Command != "curl -fsSL https://code.kimi.com/kimi-code/install.sh | bash", "unexpected kimi meta: %+v", kimi)

	trae := HarnessInstallMeta("trae")
	tbFailIf(t, !trae.RequiresLogin, "expected trae RequiresLogin=true")

	dirs, _ := defaultExtraBinDirsCached()
	wantMiniMax := filepath.Join(fakeHome, ".minimax-code", "bin")
	wantQoderCN := filepath.Join(fakeHome, ".qoder-cn", "bin")
	var hasMiniMax, hasQoderCN bool
	for _, d := range dirs {
		if d == wantMiniMax {
			hasMiniMax = true
		}
		if d == wantQoderCN {
			hasQoderCN = true
		}
	}
	tbFailIf(t, !hasMiniMax, "expected %q in defaultExtraBinDirsCached()", wantMiniMax)
	tbFailIf(t, !hasQoderCN, "expected %q in defaultExtraBinDirsCached()", wantQoderCN)
}

func TestDetectHarnessAuthExtendedHarnesses(t *testing.T) {
	origLookPath, origAuthCheck := lookPathFunc, runAuthCheckFunc
	t.Cleanup(func() { lookPathFunc, runAuthCheckFunc = origLookPath, origAuthCheck })
	lookPathFunc = func(bin string) (string, error) { return "/usr/local/bin/" + bin, nil }

	t.Run("minimax env and data dirs", func(t *testing.T) {
		fakeHome := t.TempDir()
		t.Setenv("HOME", fakeHome)
		t.Setenv("MINIMAX_API_KEY", "")
		t.Setenv("MCODE_PROVIDER_API_KEY", "")
		t.Setenv("MINIMAX_DATA_DIR", "")
		t.Setenv("MAVIS_DATA_DIR", "")

		if st, _ := DetectHarnessAuth(context.Background(), "minimax"); st != "needs_login" {
			t.Fatalf("minimax empty = %q, want needs_login", st)
		}

		mavisDir := filepath.Join(fakeHome, "mavis-data")
		tbMust(t, os.MkdirAll(mavisDir, 0o755))
		tbMust(t, os.WriteFile(filepath.Join(mavisDir, "auth.json"), []byte(`{"token":"m"}`), 0o600))
		t.Setenv("MAVIS_DATA_DIR", mavisDir)
		if st, _ := DetectHarnessAuth(context.Background(), "minimax"); st != "ready" {
			t.Fatalf("minimax with MAVIS_DATA_DIR = %q, want ready", st)
		}

		mmDir := filepath.Join(fakeHome, "mm-data")
		tbMust(t, os.MkdirAll(mmDir, 0o755))
		t.Setenv("MINIMAX_DATA_DIR", mmDir)
		if st, _ := DetectHarnessAuth(context.Background(), "minimax"); st != "needs_login" {
			t.Fatalf("minimax with empty MINIMAX_DATA_DIR overriding MAVIS_DATA_DIR = %q, want needs_login", st)
		}
		tbMust(t, os.WriteFile(filepath.Join(mmDir, "credentials.json"), []byte(`{"token":"x"}`), 0o600))
		if st, _ := DetectHarnessAuth(context.Background(), "minimax"); st != "ready" {
			t.Fatalf("minimax with MINIMAX_DATA_DIR auth = %q, want ready", st)
		}

		t.Setenv("MINIMAX_DATA_DIR", filepath.Join(fakeHome, "missing"))
		t.Setenv("MCODE_PROVIDER_API_KEY", "sk-mcode-test")
		if st, det := DetectHarnessAuth(context.Background(), "minimax"); st != "ready" || det != "API Key" {
			t.Fatalf("minimax with MCODE_PROVIDER_API_KEY = (%q, %q), want (ready, API Key)", st, det)
		}
	})

	t.Run("qoder config dirs and status json with fallback", func(t *testing.T) {
		fakeHome := t.TempDir()
		t.Setenv("HOME", fakeHome)
		t.Setenv("QODER_API_KEY", "")
		t.Setenv("QODER_CONFIG_DIR", "")
		t.Setenv("QODERCN_CONFIG_DIR", "")

		var calls [][]string
		runAuthCheckFunc = func(_ context.Context, _ string, args ...string) (int, string, error) {
			calls = append(calls, append([]string(nil), args...))
			if len(args) >= 3 && args[0] == "status" && args[1] == "-o" && args[2] == "json" {
				return 0, `{"logged_in": true, "user": "alice"}`, nil
			}
			return 1, "not logged in", errors.New("exit 1")
		}
		if st, _ := DetectHarnessAuth(context.Background(), "qoder"); st != "ready" {
			t.Fatalf("qoder status -o json true = %q, want ready", st)
		}
		tbFailIf(t, len(calls) != 1 || calls[0][0] != "status", "expected single status -o json call, got %v", calls)

		calls = nil
		runAuthCheckFunc = func(_ context.Context, _ string, args ...string) (int, string, error) {
			calls = append(calls, append([]string(nil), args...))
			if len(args) >= 1 && args[0] == "status" {
				return 0, `{"logged_in": false}`, nil
			}
			return 0, "logged in", nil
		}
		if st, _ := DetectHarnessAuth(context.Background(), "qoder"); st != "needs_login" {
			t.Fatalf("qoder status -o json false = %q, want needs_login", st)
		}
		tbFailIf(t, len(calls) != 1, "expected authoritative logged_in:false without fallback, got %v", calls)

		calls = nil
		runAuthCheckFunc = func(_ context.Context, _ string, args ...string) (int, string, error) {
			calls = append(calls, append([]string(nil), args...))
			if len(args) >= 1 && args[0] == "status" {
				return 1, "unknown command", errors.New("exit 1")
			}
			return 0, "Authenticated as bob", nil
		}
		if st, _ := DetectHarnessAuth(context.Background(), "qoder"); st != "ready" {
			t.Fatalf("qoder fallback to auth status = %q, want ready", st)
		}
		tbFailIf(t, len(calls) != 2 || calls[1][0] != "auth", "expected fallback to auth status, got %v", calls)

		runAuthCheckFunc = func(context.Context, string, ...string) (int, string, error) {
			return 1, "not logged in", errors.New("exit 1")
		}
		qoderCN := filepath.Join(fakeHome, ".qoder-cn")
		tbMust(t, os.MkdirAll(qoderCN, 0o755))
		tbMust(t, os.WriteFile(filepath.Join(qoderCN, "auth.json"), []byte(`{"token":"cn"}`), 0o600))
		if st, _ := DetectHarnessAuth(context.Background(), "qoder"); st != "ready" {
			t.Fatalf("qoder with ~/.qoder-cn auth = %q, want ready", st)
		}

		customCN := filepath.Join(fakeHome, "custom-qoder-cn")
		tbMust(t, os.MkdirAll(customCN, 0o755))
		t.Setenv("QODERCN_CONFIG_DIR", customCN)
		if st, _ := DetectHarnessAuth(context.Background(), "qoder"); st != "needs_login" {
			t.Fatalf("qoder with empty QODERCN_CONFIG_DIR = %q, want needs_login", st)
		}
		tbMust(t, os.WriteFile(filepath.Join(customCN, "session.json"), []byte(`{"id":"1"}`), 0o600))
		if st, _ := DetectHarnessAuth(context.Background(), "qoder"); st != "ready" {
			t.Fatalf("qoder with QODERCN_CONFIG_DIR auth = %q, want ready", st)
		}
	})

	t.Run("kimi KIMI_CODE_HOME", func(t *testing.T) {
		fakeHome := t.TempDir()
		t.Setenv("HOME", fakeHome)
		t.Setenv("KIMI_API_KEY", "")
		t.Setenv("MOONSHOT_API_KEY", "")
		kimiHome := filepath.Join(fakeHome, "custom-kimi")
		tbMust(t, os.MkdirAll(kimiHome, 0o755))
		t.Setenv("KIMI_CODE_HOME", kimiHome)
		if st, _ := DetectHarnessAuth(context.Background(), "kimi"); st != "needs_login" {
			t.Fatalf("kimi empty KIMI_CODE_HOME = %q, want needs_login", st)
		}
		tbMust(t, os.WriteFile(filepath.Join(kimiHome, "config.toml"), []byte("model = \"kimi-for-coding\"\n"), 0o600))
		if st, _ := DetectHarnessAuth(context.Background(), "kimi"); st != "ready" {
			t.Fatalf("kimi with KIMI_CODE_HOME config.toml = %q, want ready", st)
		}
	})

	t.Run("copilot BYOK env vars", func(t *testing.T) {
		for _, envKey := range []string{"COPILOT_PROVIDERS_CONFIG", "COPILOT_PROVIDER_API_KEY", "COPILOT_PROVIDER_TYPE"} {
			t.Run(envKey, func(t *testing.T) {
				fakeHome := t.TempDir()
				t.Setenv("HOME", fakeHome)
				t.Setenv("COPILOT_GITHUB_TOKEN", "")
				t.Setenv("GITHUB_TOKEN", "")
				t.Setenv("GH_TOKEN", "")
				t.Setenv("COPILOT_PROVIDERS_CONFIG", "")
				t.Setenv("COPILOT_PROVIDER_API_KEY", "")
				t.Setenv("COPILOT_PROVIDER_TYPE", "")
				t.Setenv(envKey, "configured")
				st, det := DetectHarnessAuth(context.Background(), "copilot")
				tbFailIf(t, st != "ready" || det != "BYOK", "copilot with %s = (%q, %q), want (ready, BYOK)", envKey, st, det)
			})
		}
	})

	t.Run("trae auth files", func(t *testing.T) {
		fakeHome := t.TempDir()
		t.Setenv("HOME", fakeHome)
		if st, _ := DetectHarnessAuth(context.Background(), "trae"); st != "needs_login" {
			t.Fatalf("trae empty = %q, want needs_login", st)
		}
		traeDir := filepath.Join(fakeHome, ".trae")
		tbMust(t, os.MkdirAll(traeDir, 0o755))
		tbMust(t, os.WriteFile(filepath.Join(traeDir, "auth.json"), []byte(`{"token":"t"}`), 0o600))
		if st, _ := DetectHarnessAuth(context.Background(), "trae"); st != "ready" {
			t.Fatalf("trae with ~/.trae/auth.json = %q, want ready", st)
		}
	})
}

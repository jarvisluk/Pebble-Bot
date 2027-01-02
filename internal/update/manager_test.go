package update

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestManagerCheckConfigAndPersistence(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/jarvisluk/Pebble-Bot/releases/latest" {
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.5.0", "name": "v0.5.0", "body": "New release body", "html_url": "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v0.5.0", "published_at": "2026-11-26T01:00:00Z"})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	stateDir := t.TempDir()
	var mu sync.Mutex
	var events []Status
	mgr := NewManager(Options{
		StateDir: stateDir, CurrentVersion: "0.1.0", APIBase: srv.URL, InitialDelay: 10 * time.Millisecond,
		OnChange: func(s Status) {
			mu.Lock()
			events = append(events, s)
			mu.Unlock()
		},
	})
	st := mgr.CheckNow(context.Background(), "", "")
	tbFailIf(t, st.State != StateAvailable || !st.HasUpdate || st.Latest == nil || st.Latest.Version != "0.5.0", "unexpected check status: %+v", st)
	autoOff, iv1h := false, "1h"
	updated := tbVal(mgr.UpdateConfig(ConfigPatch{AutoCheck: &autoOff, Interval: &iv1h}))(t, "UpdateConfig failed: %v")
	tbFailIf(t, updated.Config.AutoCheck || updated.Config.Interval != "1h", "unexpected updated config: %+v", updated.Config)
	badIv := "5m"
	tbFailNowIf(t, tbDrop1(mgr.UpdateConfig(ConfigPatch{Interval: &badIv})) == nil, "expected error for invalid interval 5m")
	mgr2 := NewManager(Options{StateDir: stateDir, CurrentVersion: "0.1.0", APIBase: srv.URL})
	st2 := mgr2.Status()
	tbFailIf(t, st2.Config.AutoCheck || st2.Config.Interval != "1h", "persisted config mismatch: %+v", st2.Config)
	tbFailIf(t, !st2.HasUpdate || st2.Latest == nil || st2.Latest.Version != "0.5.0", "persisted latest mismatch: %+v", st2)
	mu.Lock()
	evCount := len(events)
	mu.Unlock()
	tbFailIf(t, evCount < 2, "expected OnChange callbacks, got %d", evCount)
}
func TestManagerBackgroundStartAndStop(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.2.0", "html_url": "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v0.2.0"})
	}))
	defer srv.Close()
	done := make(chan Status, 4)
	mgr := NewManager(Options{
		StateDir: t.TempDir(), CurrentVersion: "0.1.0", APIBase: srv.URL, InitialDelay: 10 * time.Millisecond,
		OnChange: func(s Status) {
			if s.State == StateAvailable {
				select {
				case done <- s:
				default:
				}
			}
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	mgr.Start(ctx)
	select {
	case s := <-done:
		tbFailIf(t, s.Latest == nil || s.Latest.Version != "0.2.0", "unexpected background status: %+v", s)
	case <-time.After(2 * time.Second):
		cancel()
		mgr.Wait()
		t.Fatal("timed out waiting for background update check")
	}
	cancel()
	mgr.Wait()
}
func TestManagerCheckNowCoalescesConcurrentRequests(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	gate := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		<-gate
		_ = json.NewEncoder(w).Encode(Manifest{SchemaVersion: 1, Channels: map[string]*ReleaseInfo{ChannelStable: {Version: "0.9.0", Tag: "v0.9.0", URL: "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v0.9.0"}}})
	}))
	defer srv.Close()
	mgr := NewManager(Options{StateDir: t.TempDir(), CurrentVersion: "0.1.0", ManifestURL: srv.URL + "/update.json"})
	const callers = 12
	results := make([]Status, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = mgr.CheckNow(context.Background(), "", "")
		}(i)
	}
	time.Sleep(40 * time.Millisecond)
	close(gate)
	wg.Wait()
	if got := hits.Load(); got != 1 {
		t.Fatalf("expected 1 upstream request for %d concurrent CheckNow calls, got %d", callers, got)
	}
	for i, st := range results {
		tbFailIf(t, !st.HasUpdate || st.Latest == nil || st.Latest.Version != "0.9.0", "caller %d got unexpected status: %+v", i, st)
	}
}

func TestManagerAutoUpdateDefaultsAndLegacyCompat(t *testing.T) {
	t.Parallel()

	// 1. Fresh node without update.json defaults to autoCheck=true, autoApply=true, autoFollowPeers=true.
	freshDir := t.TempDir()
	fresh := NewManager(Options{StateDir: freshDir, CurrentVersion: "0.3.0"})
	cfg := fresh.Status().Config
	tbFailIf(t, !cfg.AutoCheck || !cfg.AutoApply || !cfg.AutoFollowPeers, "expected fresh defaults all true, got %+v", cfg)

	// 2. Legacy update.json omitting all boolean toggles defaults all three to true.
	legacyDir := t.TempDir()
	tbMust(t, os.WriteFile(filepath.Join(legacyDir, "update.json"), []byte(`{"config":{"interval":"1h","channel":"stable"}}`), 0o600))
	legacyMgr := NewManager(Options{StateDir: legacyDir, CurrentVersion: "0.3.0"})
	legacyCfg := legacyMgr.Status().Config
	tbFailIf(t, !legacyCfg.AutoCheck || !legacyCfg.AutoApply || !legacyCfg.AutoFollowPeers || legacyCfg.Interval != "1h", "expected legacy omitted toggles to default true, got %+v", legacyCfg)

	// 3. Explicit false values in update.json are preserved and never overwritten on reload.
	explicitOffDir := t.TempDir()
	tbMust(t, os.WriteFile(filepath.Join(explicitOffDir, "update.json"), []byte(`{"config":{"autoCheck":false,"autoApply":false,"autoFollowPeers":false,"interval":"6h","channel":"stable"}}`), 0o600))
	offMgr := NewManager(Options{StateDir: explicitOffDir, CurrentVersion: "0.3.0"})
	offCfg := offMgr.Status().Config
	tbFailIf(t, offCfg.AutoCheck || offCfg.AutoApply || offCfg.AutoFollowPeers, "expected explicit false toggles preserved, got %+v", offCfg)

	// 4. Explicit false set via UpdateConfig persists across reload; toggling back to true also persists.
	f := false
	stOff := tbVal(fresh.UpdateConfig(ConfigPatch{AutoCheck: &f, AutoApply: &f, AutoFollowPeers: &f}))(t, "UpdateConfig off: %v")
	tbFailIf(t, stOff.Config.AutoCheck || stOff.Config.AutoApply || stOff.Config.AutoFollowPeers, "expected explicit off in memory: %+v", stOff.Config)
	reloadedOff := NewManager(Options{StateDir: freshDir, CurrentVersion: "0.3.0"}).Status().Config
	tbFailIf(t, reloadedOff.AutoCheck || reloadedOff.AutoApply || reloadedOff.AutoFollowPeers, "expected explicit off persisted across reload: %+v", reloadedOff)

	tr := true
	stOn := tbVal(fresh.UpdateConfig(ConfigPatch{AutoApply: &tr}))(t, "UpdateConfig on: %v")
	tbFailIf(t, stOn.Config.AutoCheck || !stOn.Config.AutoApply || stOn.Config.AutoFollowPeers, "expected only autoApply re-enabled: %+v", stOn.Config)
	reloadedMixed := NewManager(Options{StateDir: freshDir, CurrentVersion: "0.3.0"}).Status().Config
	tbFailIf(t, reloadedMixed.AutoCheck || !reloadedMixed.AutoApply || reloadedMixed.AutoFollowPeers, "expected mixed config persisted across reload: %+v", reloadedMixed)
}

func TestManagerAutoApplyRunLoopDefaultAndExplicitDisable(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("in-place binary self-update is unix-only") })
	t.Parallel()

	newScript := "#!/bin/sh\necho '{\"version\":\"0.5.0\"}'\n"
	archiveBytes, archiveSHA := buildFakeBinaryTarGz(t, "0.5.0", newScript)
	assetName := fmt.Sprintf("pebble_0.5.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	sumsBody := fmt.Sprintf("%s  %s\n", archiveSHA, assetName)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/jarvisluk/Pebble-Bot/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":     "v0.5.0",
				"name":         "v0.5.0",
				"html_url":     "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v0.5.0",
				"published_at": "2027-01-01T00:00:00Z",
			})
		case "/jarvisluk/Pebble-Bot/releases/download/v0.5.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumsBody))
		case "/jarvisluk/Pebble-Bot/releases/download/v0.5.0/" + assetName:
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(archiveBytes)))
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Case A: Default config auto-applies when idle without manual confirmation.
	tmpA, err := filepath.EvalSymlinks(t.TempDir())
	tbFailIf(t, err != nil, "resolve temp dir: %v", err)
	binA := filepath.Join(tmpA, "pebble")
	tbMust(t, os.WriteFile(binA, []byte("#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"), 0o755))

	restartChA := make(chan RestartRequest, 1)
	mgrA := NewManager(Options{
		StateDir:          filepath.Join(tmpA, "state"),
		CurrentVersion:    "0.1.0",
		APIBase:           srv.URL,
		WebBase:           srv.URL,
		AllowPrivateHosts: true,
		InstallTargetPath: binA,
		InitialDelay:      10 * time.Millisecond,
		RestartGrace:      time.Millisecond,
		Drain: &DrainHooks{
			BeginDrain:  func(string) DrainStatus { return DrainStatus{} },
			EndDrain:    func() {},
			WaitDrained: func(context.Context, func(DrainStatus)) error { return nil },
			WaitIdle:    func(context.Context, time.Duration, func(DrainStatus)) error { return nil },
		},
		OnRestart: func(req RestartRequest) { restartChA <- req },
	})
	mgrA.mu.Lock()
	mgrA.autoApplyIdleWait = 10 * time.Millisecond
	mgrA.mu.Unlock()

	ctxA, cancelA := context.WithCancel(context.Background())
	mgrA.Start(ctxA)
	select {
	case req := <-restartChA:
		tbFailIf(t, req.NewVersion != "0.5.0", "expected auto-apply restart into 0.5.0, got %+v", req)
	case <-time.After(5 * time.Second):
		cancelA()
		mgrA.Wait()
		t.Fatalf("timed out waiting for default auto-apply restart; status=%+v", mgrA.Status())
	}
	cancelA()
	mgrA.Wait()
	gotBinA, err := os.ReadFile(binA)
	tbFailIf(t, err != nil || !strings.Contains(string(gotBinA), "0.5.0"), "expected binary swapped to 0.5.0, got %q err=%v", string(gotBinA), err)

	// Case B: Explicit autoApply=false skips auto-apply on check; toggling it back on triggers immediate idle apply.
	tmpB, err := filepath.EvalSymlinks(t.TempDir())
	tbFailIf(t, err != nil, "resolve temp dir: %v", err)
	binB := filepath.Join(tmpB, "pebble")
	tbMust(t, os.WriteFile(binB, []byte("#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"), 0o755))

	availChB := make(chan Status, 4)
	restartChB := make(chan RestartRequest, 1)
	mgrB := NewManager(Options{
		StateDir:          filepath.Join(tmpB, "state"),
		CurrentVersion:    "0.1.0",
		APIBase:           srv.URL,
		WebBase:           srv.URL,
		AllowPrivateHosts: true,
		InstallTargetPath: binB,
		InitialDelay:      10 * time.Millisecond,
		RestartGrace:      time.Millisecond,
		Drain: &DrainHooks{
			BeginDrain:  func(string) DrainStatus { return DrainStatus{} },
			EndDrain:    func() {},
			WaitDrained: func(context.Context, func(DrainStatus)) error { return nil },
			WaitIdle:    func(context.Context, time.Duration, func(DrainStatus)) error { return nil },
		},
		OnRestart: func(req RestartRequest) { restartChB <- req },
		OnChange: func(s Status) {
			if s.State == StateAvailable {
				select {
				case availChB <- s:
				default:
				}
			}
		},
	})
	mgrB.mu.Lock()
	mgrB.autoApplyIdleWait = 10 * time.Millisecond
	mgrB.mu.Unlock()
	off := false
	tbMustf(t, tbDrop1(mgrB.UpdateConfig(ConfigPatch{AutoApply: &off})), "disable autoApply: %v")

	ctxB, cancelB := context.WithCancel(context.Background())
	mgrB.Start(ctxB)
	select {
	case st := <-availChB:
		tbFailIf(t, !st.HasUpdate || st.Latest == nil || st.Latest.Version != "0.5.0", "expected available 0.5.0, got %+v", st)
	case <-time.After(3 * time.Second):
		cancelB()
		mgrB.Wait()
		t.Fatal("timed out waiting for available update with autoApply=false")
	}
	select {
	case req := <-restartChB:
		cancelB()
		mgrB.Wait()
		t.Fatalf("did not expect auto-apply restart when autoApply=false, got %+v", req)
	case <-time.After(150 * time.Millisecond):
	}
	tbFailIf(t, IsApplyingState(mgrB.Status().State), "expected non-applying state when autoApply=false, got %+v", mgrB.Status())

	on := true
	tbMustf(t, tbDrop1(mgrB.UpdateConfig(ConfigPatch{AutoApply: &on})), "re-enable autoApply: %v")
	select {
	case req := <-restartChB:
		tbFailIf(t, req.NewVersion != "0.5.0", "expected restart after enabling autoApply, got %+v", req)
	case <-time.After(5 * time.Second):
		cancelB()
		mgrB.Wait()
		t.Fatalf("timed out waiting for auto-apply after toggling autoApply=true; status=%+v", mgrB.Status())
	}
	cancelB()
	mgrB.Wait()
}

package memory

import (
	"archive/tar"
	"bot-hub/internal/state"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestFakeLlamaServerHelper(t *testing.T) {
	if os.Getenv("GO_WANT_FAKE_LLAMA_HELPER") != "1" {
		return
	}
	var args []string
	for i, a := range os.Args {
		if a == "--" {
			args = os.Args[i+1:]
			break
		}
	}
	port := ""
	for i, a := range args {
		tbIf(a == "--port" && i+1 < len(args), func() { port = args[i+1] })
	}
	if argsLog := os.Getenv("FAKE_LLAMA_ARGS_FILE"); argsLog != "" {
		_ = os.WriteFile(argsLog, []byte(strings.Join(args, "\n")), 0o600)
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, os.Interrupt)
	go func() {
		<-sigCh
		os.Exit(0)
	}()
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		if _, _ = w.Write([]byte(`{"status":"ok"}`)); os.Getenv("FAKE_LLAMA_EXIT_AFTER_HEALTH") == "1" {
			go func() {
				time.Sleep(10 * time.Millisecond)
				os.Exit(0)
			}()
		}
	})
	mux.HandleFunc("/v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input any `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var inputs []string
		switch v := req.Input.(type) {
		case string:
			inputs = []string{v}
		case []any:
			for _, item := range v {
				if s, ok := item.(string); ok {
					inputs = append(inputs, s)
				}
			}
		}
		type item struct {
			Object    string    `json:"object"`
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		}
		data := make([]item, 0, len(inputs))
		for idx, txt := range inputs {
			low, v0 := strings.ToLower(txt), 0.1
			tbIf(strings.Contains(low, "quantum") || strings.Contains(low, "physics"), func() { v0 = 1.0 })
			v1 := 0.1
			tbIf(strings.Contains(low, "recipe") || strings.Contains(low, "pasta"), func() { v1 = 1.0 })
			data = append(data, item{Object: "embedding", Index: idx, Embedding: []float64{v0, v1, 0.5, 0.25}})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
	})
	_ = http.ListenAndServe("127.0.0.1:"+port, mux)
	os.Exit(0)
}
func buildFakeLlamaServerScript(t *testing.T) []byte {
	t.Helper()
	exe := tbVal(os.Executable())(t)
	escaped := strings.ReplaceAll(exe, "'", `'\''`)
	return []byte("#!/bin/sh\nexec '" + escaped + "' -test.run=^TestFakeLlamaServerHelper$ -- \"$@\"\n")
}
func makeFakeRuntimeTarGz(t *testing.T, script []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	entries := []struct {
		name string
		body []byte
		mode int64
	}{{"llama-" + LlamaCppReleaseTag + "/llama-server", script, 0o755}, {"llama-" + LlamaCppReleaseTag + "/libggml.dylib", []byte("fake-dylib"), 0o644}, {"../../evil-traversal.dylib", []byte("must-be-ignored"), 0o644}, {"llama-" + LlamaCppReleaseTag + "/README.md", []byte("ignored-doc"), 0o644}}
	for _, e := range entries {
		tbMust(t, tw.WriteHeader(&tar.Header{Name: e.name, Size: int64(len(e.body)), Mode: e.mode, Typeflag: tar.TypeReg}))
		tbMust(t, tbDrop1(tw.Write(e.body)))
	}
	tbMust(t, tw.Close())
	tbMust(t, gz.Close())
	return buf.Bytes()
}
func TestLocalLlamaInstallLazyStartEmbedIdleUnloadAndUninstall(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("sh shebang fake llama-server test is unix-only") })
	root := t.TempDir()
	wsDir, embedDir, argsFile := filepath.Join(root, "workspaces"), filepath.Join(root, "local-embed"), filepath.Join(root, "llama-args.txt")
	t.Setenv("GO_WANT_FAKE_LLAMA_HELPER", "1")
	t.Setenv("FAKE_LLAMA_ARGS_FILE", argsFile)
	archiveBytes, modelBytes := makeFakeRuntimeTarGz(t, buildFakeLlamaServerScript(t)), []byte("GGUF-fake-qwen3-weights-content")
	var primaryHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/runtime.tar.gz":
			_, _ = w.Write(archiveBytes)
		case "/model-primary.gguf":
			primaryHits.Add(1)
			http.Error(w, "upstream 503", http.StatusServiceUnavailable)
		case "/model-mirror.gguf":
			_, _ = w.Write(modelBytes)
		case "/model-bad.gguf":
			_, _ = w.Write([]byte("corrupted"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	st, err := state.NewStore(filepath.Join(root, "state.db"))
	tbMust(t, err)
	defer st.Close()
	store, err := NewStore(wsDir, st, Config{LocalEmbedDir: embedDir, Semantic: EmbeddingConfig{Enabled: true, Provider: EmbedProviderLocal, LocalModel: "qwen3-embedding-0.6b", IdleTimeoutSec: 1}})
	tbMust(t, err)
	defer store.Close()
	mgr := store.LocalLlama()
	tbFailNowIf(t, mgr == nil, "expected non-nil LocalLlamaManager")
	mgr.platformKeyOverride, mgr.allowPrivateHosts, mgr.skipRuntimeSHA, mgr.skipModelSHA = "darwin/arm64", true, true, true
	mgr.runtimeURLsFor = func(_ llamaRuntimeAsset, _ string) []string { return []string{srv.URL + "/runtime.tar.gz"} }
	mgr.modelURLsFor = func(_ LocalEmbedPreset, _ string) []string {
		return []string{srv.URL + "/model-primary.gguf", srv.URL + "/model-mirror.gguf"}
	}
	if stBefore := store.semanticStatus(context.Background()); stBefore.ModelReady || stBefore.Local.Running {
		t.Fatalf("expected ModelReady=false and Running=false before install, got %+v", stBefore)
	}
	doneCh := make(chan error, 1)
	_, err = mgr.StartInstall(context.Background(), "qwen3-embedding-0.6b", "", func(_ string, installErr error) { doneCh <- installErr })
	tbFailIf(t, err != nil, "StartInstall failed: %v", err)
	select {
	case installErr := <-doneCh:
		tbFailIf(t, installErr != nil, "install returned error: %v", installErr)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for install")
	}
	tbLazyF(t, primaryHits.Load() != 1, "expected mirror fallback after 1 failed primary attempt, got %d", func() []any { return []any{primaryHits.Load()} })
	if _, err := os.Stat(filepath.Join(root, "evil-traversal.dylib")); !os.IsNotExist(err) {
		t.Fatalf("zip-slip file must not be extracted outside runtime dir")
	}
	tbFailNowIf(t, !mgr.IsModelInstalled("qwen3-embedding-0.6b"), "expected qwen3-embedding-0.6b to be installed")
	if stAfter := mgr.Status("qwen3-embedding-0.6b"); stAfter.Running || !stAfter.RuntimeInstalled {
		t.Fatalf("expected runtime installed and server still sleeping (0 RAM), got %+v", stAfter)
	}
	tbMust(t, tbDrop1(store.Save(context.Background(), SaveReq{Scope: ScopeGlobal, Kind: KindFact, Title: "Quantum note", Text: "Quantum physics entanglement experiments"})))
	tbMust(t, tbDrop1(store.Save(context.Background(), SaveReq{Scope: ScopeGlobal, Kind: KindFact, Title: "Pasta recipe", Text: "Boil salted water for pasta recipe"})))
	mgr.mu.Lock()
	mgr.idleTimeout = 200 * time.Millisecond
	mgr.mu.Unlock()
	n, err := store.SyncEmbeddings(context.Background())
	tbFailIf(t, err != nil || n < 2, "SyncEmbeddings = (%d, %v), want >= 2", n, err)
	tbFailNowIf(t, !mgr.Status("qwen3-embedding-0.6b").Running, "expected llama-server to be running immediately after lazy embed")
	rawArgs, err := os.ReadFile(argsFile)
	tbFailIf(t, err != nil, "read fake llama args: %v", err)
	if argStr := string(rawArgs); !strings.Contains(argStr, "--embeddings") || !strings.Contains(argStr, "--pooling\nlast") {
		t.Fatalf("expected --embeddings and --pooling last for qwen3-embedding-0.6b, got:\n%s", argStr)
	}
	res, err := store.Search(context.Background(), SearchOpts{Scope: ScopeGlobal, Query: "physics", Limit: 5})
	tbFailIf(t, err != nil || res == nil || len(res.Items) == 0 || !strings.Contains(res.Items[0].Title, "Quantum"), "unexpected semantic search result: %+v err=%v", res, err)
	tbFailIf(t, res.Semantic == nil || !res.Semantic.Active || res.Semantic.Provider != EmbedProviderLocal, "expected active local semantic status, got %+v", res.Semantic)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if !mgr.Status("qwen3-embedding-0.6b").Running {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tbFailNowIf(t, mgr.Status("qwen3-embedding-0.6b").Running, "expected llama-server to auto-unload after idle timeout")
	stUn := tbVal(mgr.Uninstall("qwen3-embedding-0.6b", false))(t, "Uninstall failed: %v")
	tbFailIf(t, stUn.RuntimeInstalled || mgr.IsModelInstalled("qwen3-embedding-0.6b"), "expected model and runtime removed after uninstalling last model, got %+v", stUn)
}
func TestLocalLlamaDownloadVerifiesSHA256AndRejectsMismatch(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	mgr := NewLocalLlamaManager(root)
	mgr.allowPrivateHosts = true
	defer mgr.Close()
	payload := []byte("valid-gguf-payload")
	sum := sha256.Sum256(payload)
	validSHA, srv := hex.EncodeToString(sum[:]), httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(payload) }))
	defer srv.Close()
	badDest := filepath.Join(root, "bad.part")
	if err := mgr.downloadFile(context.Background(), srv.URL+"/file", badDest, int64(len(payload)), "0000000000000000000000000000000000000000000000000000000000000000"); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch error, got %v", err)
	}
	goodDest := filepath.Join(root, "good.part")
	tbMustf(t, mgr.downloadFile(context.Background(), srv.URL+"/file", goodDest, int64(len(payload)), validSHA), "expected valid sha256 download to succeed, got %v")
}
func seedFakeInstalledLocalLlama(t *testing.T, modelID string) *LocalLlamaManager {
	t.Helper()
	root := t.TempDir()
	mgr := NewLocalLlamaManager(root)
	mgr.platformKeyOverride = "darwin/arm64"
	t.Cleanup(func() { mgr.Close() })
	tbMust(t, os.MkdirAll(mgr.runtimeDir(), 0o755))
	tbMust(t, os.MkdirAll(mgr.modelsDir(), 0o755))
	tbMust(t, os.WriteFile(mgr.runtimeBinaryPath(), buildFakeLlamaServerScript(t), 0o755))
	preset, ok := FindLocalEmbedPreset(modelID)
	tbFailIf(t, !ok, "unknown preset %s", modelID)
	tbMust(t, os.WriteFile(mgr.modelFilePath(preset), []byte("fake-gguf"), 0o644))
	return mgr
}
func TestLocalLlamaIdleTimerGenerationActiveLeaseAndElapsedGuard(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("sh shebang fake llama-server test is unix-only") })
	t.Setenv("GO_WANT_FAKE_LLAMA_HELPER", "1")
	const modelID = "qwen3-embedding-0.6b"
	mgr := seedFakeInstalledLocalLlama(t, modelID)
	mgr.mu.Lock()
	mgr.idleTimeout = 150 * time.Millisecond
	mgr.mu.Unlock()
	ep, release, err := mgr.AcquireEndpoint(context.Background(), modelID)
	tbFailIf(t, err != nil, "AcquireEndpoint failed: %v", err)
	mgr.mu.Lock()
	gen1, timerGen1 := mgr.procGen, mgr.idleTimerGen
	mgr.mu.Unlock()
	mgr.onIdleTimerFired(gen1, timerGen1)
	time.Sleep(240 * time.Millisecond)
	tbFailNowIf(t, !mgr.Status(modelID).Running, "server stopped while active request lease was held")
	resp, err := http.Get(ep + "/health")
	tbFailIf(t, err != nil || resp.StatusCode != http.StatusOK, "expected server healthy during active lease, got resp=%v err=%v", resp, err)
	_ = resp.Body.Close()
	release()
	mgr.mu.Lock()
	curGen, curTimerGen := mgr.procGen, mgr.idleTimerGen
	mgr.mu.Unlock()
	mgr.onIdleTimerFired(curGen-1, curTimerGen)
	mgr.onIdleTimerFired(curGen, curTimerGen-1)
	tbFailNowIf(t, !mgr.Status(modelID).Running, "stale generation timer callback stopped active server")
	mgr.mu.Lock()
	mgr.idleTimeout = 200 * time.Millisecond
	mgr.lastUsedAt = time.Now()
	curTimerGen = mgr.idleTimerGen
	mgr.mu.Unlock()
	mgr.onIdleTimerFired(curGen, curTimerGen)
	tbFailNowIf(t, !mgr.Status(modelID).Running, "idle callback stopped server before idleTimeout actually elapsed")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !mgr.Status(modelID).Running {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tbFailNowIf(t, mgr.Status(modelID).Running, "expected server to auto-unload once lease released and idleTimeout elapsed")
}
func TestLocalLlamaStartupExitRaceNeverPublishesDeadCmd(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("sh shebang fake llama-server test is unix-only") })
	t.Setenv("GO_WANT_FAKE_LLAMA_HELPER", "1")
	t.Setenv("FAKE_LLAMA_EXIT_AFTER_HEALTH", "1")
	const modelID = "qwen3-embedding-0.6b"
	mgr := seedFakeInstalledLocalLlama(t, modelID)
	mgr.afterHealthHook = func(done <-chan struct{}) {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Errorf("fake llama-server did not exit after /health")
		}
	}
	_, release, err := mgr.AcquireEndpoint(context.Background(), modelID)
	tbIf(release != nil, func() { release() })
	tbFailNowIf(t, err == nil, "expected AcquireEndpoint to fail when process exited during startup window")
	if st := mgr.Status(modelID); st.Running {
		t.Fatalf("dead process was published with Running=true: %+v", st)
	}
}
func TestLocalLlamaUninstallLockPreventsConcurrentInstallAndLaunchTOCTOU(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("sh shebang fake llama-server test is unix-only") })
	t.Setenv("GO_WANT_FAKE_LLAMA_HELPER", "1")
	const modelID = "qwen3-embedding-0.6b"
	mgr, inUninstall, resumeUninstall := seedFakeInstalledLocalLlama(t, modelID), make(chan struct{}), make(chan struct{})
	mgr.beforeRemoveHook = func() {
		close(inUninstall)
		<-resumeUninstall
	}
	unDone := make(chan error, 1)
	go func() {
		_, err := mgr.Uninstall(modelID, false)
		unDone <- err
	}()
	select {
	case <-inUninstall:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Uninstall to enter removal critical section")
	}
	if _, err := mgr.StartInstall(context.Background(), modelID, "", nil); !errors.Is(err, ErrLocalEmbedBusy) {
		close(resumeUninstall)
		t.Fatalf("expected ErrLocalEmbedBusy from StartInstall during Uninstall, got %v", err)
	}
	acqDone := make(chan error, 1)
	go func() {
		_, rel, err := mgr.AcquireEndpoint(context.Background(), modelID)
		tbIf(rel != nil, func() { rel() })
		acqDone <- err
	}()
	time.Sleep(50 * time.Millisecond)
	select {
	case err := <-acqDone:
		close(resumeUninstall)
		t.Fatalf("AcquireEndpoint bypassed procMu during Uninstall: err=%v", err)
	default:
	}
	close(resumeUninstall)
	tbMustf(t, <-unDone, "Uninstall failed: %v")
	select {
	case err := <-acqDone:
		tbFailIf(t, !errors.Is(err, ErrLocalEmbedNotReady), "expected ErrLocalEmbedNotReady after Uninstall completed, got %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for AcquireEndpoint after Uninstall")
	}
	tbFailNowIf(t, mgr.Status(modelID).Running, "expected server not running after Uninstall")
}

func TestLocalLlamaAcquireEndpointSkipsColdStartOnShortDeadline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh shebang fake llama-server test is unix-only")
	}
	t.Setenv("GO_WANT_FAKE_LLAMA_HELPER", "1")

	const modelID = "qwen3-embedding-0.6b"
	mgr := seedFakeInstalledLocalLlama(t, modelID)

	shortCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, rel, err := mgr.AcquireEndpoint(shortCtx, modelID)
	if rel != nil {
		rel()
	}
	if !errors.Is(err, ErrLocalEmbedColdStartBudget) {
		t.Fatalf("expected ErrLocalEmbedColdStartBudget on cold short deadline, got %v", err)
	}
	if mgr.Status(modelID).Running {
		t.Fatal("expected llama-server not to be spawned when cold-start budget is insufficient")
	}

	ep, rel2, err := mgr.AcquireEndpoint(context.Background(), modelID)
	if err != nil {
		t.Fatalf("warm AcquireEndpoint failed: %v", err)
	}
	rel2()

	shortWarmCtx, cancelWarm := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancelWarm()
	ep2, rel3, err := mgr.AcquireEndpoint(shortWarmCtx, modelID)
	if err != nil {
		t.Fatalf("expected warm AcquireEndpoint to succeed on short deadline, got %v", err)
	}
	rel3()
	if ep2 != ep {
		t.Fatalf("expected reused warm endpoint %q, got %q", ep, ep2)
	}
}

func TestLocalEmbeddingClientEmbedQueryReturnsWarmingAndWarmsAsync(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh shebang fake llama-server test is unix-only")
	}
	t.Setenv("GO_WANT_FAKE_LLAMA_HELPER", "1")

	const modelID = "qwen3-embedding-0.6b"
	mgr := seedFakeInstalledLocalLlama(t, modelID)
	client := NewLocalEmbeddingClient(mgr, EmbeddingConfig{Enabled: true, Provider: EmbedProviderLocal, LocalModel: modelID})

	if mgr.IsModelRunning(modelID) {
		t.Fatal("expected manager to start cold")
	}
	if _, err := client.EmbedQuery(context.Background(), "hello world"); !errors.Is(err, ErrLocalEmbedWarming) {
		t.Fatalf("expected ErrLocalEmbedWarming on cold EmbedQuery, got %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for !mgr.IsModelRunning(modelID) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for background WarmAsync to bring local llama-server online")
		}
		<-ticker.C
	}
}

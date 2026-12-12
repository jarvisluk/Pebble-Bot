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
		if a == "--port" && i+1 < len(args) {
			port = args[i+1]
		}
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
		_, _ = w.Write([]byte(`{"status":"ok"}`))
		if os.Getenv("FAKE_LLAMA_EXIT_AFTER_HEALTH") == "1" {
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
			low := strings.ToLower(txt)
			v0 := 0.1
			if strings.Contains(low, "quantum") || strings.Contains(low, "physics") {
				v0 = 1.0
			}
			v1 := 0.1
			if strings.Contains(low, "recipe") || strings.Contains(low, "pasta") {
				v1 = 1.0
			}
			data = append(data, item{
				Object:    "embedding",
				Index:     idx,
				Embedding: []float64{v0, v1, 0.5, 0.25},
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data":   data,
		})
	})

	_ = http.ListenAndServe("127.0.0.1:"+port, mux)
	os.Exit(0)
}

func buildFakeLlamaServerScript(t *testing.T) []byte {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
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
	}{
		{"llama-" + LlamaCppReleaseTag + "/llama-server", script, 0o755},
		{"llama-" + LlamaCppReleaseTag + "/libggml.dylib", []byte("fake-dylib"), 0o644},
		{"../../evil-traversal.dylib", []byte("must-be-ignored"), 0o644},
		{"llama-" + LlamaCppReleaseTag + "/README.md", []byte("ignored-doc"), 0o644},
	}
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{
			Name:     e.name,
			Size:     int64(len(e.body)),
			Mode:     e.mode,
			Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLocalLlamaInstallLazyStartEmbedIdleUnloadAndUninstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh shebang fake llama-server test is unix-only")
	}

	root := t.TempDir()
	wsDir := filepath.Join(root, "workspaces")
	embedDir := filepath.Join(root, "local-embed")
	argsFile := filepath.Join(root, "llama-args.txt")
	t.Setenv("GO_WANT_FAKE_LLAMA_HELPER", "1")
	t.Setenv("FAKE_LLAMA_ARGS_FILE", argsFile)

	archiveBytes := makeFakeRuntimeTarGz(t, buildFakeLlamaServerScript(t))
	modelBytes := []byte("GGUF-fake-qwen3-weights-content")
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
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	store, err := NewStore(wsDir, st, Config{
		LocalEmbedDir: embedDir,
		Semantic: EmbeddingConfig{
			Enabled:        true,
			Provider:       EmbedProviderLocal,
			LocalModel:     "qwen3-embedding-0.6b",
			IdleTimeoutSec: 1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	mgr := store.LocalLlama()
	if mgr == nil {
		t.Fatal("expected non-nil LocalLlamaManager")
	}
	mgr.platformKeyOverride = "darwin/arm64"
	mgr.allowPrivateHosts = true
	mgr.skipRuntimeSHA = true
	mgr.skipModelSHA = true
	mgr.runtimeURLsFor = func(_ llamaRuntimeAsset, _ string) []string {
		return []string{srv.URL + "/runtime.tar.gz"}
	}
	mgr.modelURLsFor = func(_ LocalEmbedPreset, _ string) []string {
		return []string{srv.URL + "/model-primary.gguf", srv.URL + "/model-mirror.gguf"}
	}

	if stBefore := store.semanticStatus(context.Background()); stBefore.ModelReady || stBefore.Local.Running {
		t.Fatalf("expected ModelReady=false and Running=false before install, got %+v", stBefore)
	}

	doneCh := make(chan error, 1)
	_, err = mgr.StartInstall(context.Background(), "qwen3-embedding-0.6b", "", func(_ string, installErr error) {
		doneCh <- installErr
	})
	if err != nil {
		t.Fatalf("StartInstall failed: %v", err)
	}
	select {
	case installErr := <-doneCh:
		if installErr != nil {
			t.Fatalf("install returned error: %v", installErr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for install")
	}

	if primaryHits.Load() != 1 {
		t.Fatalf("expected mirror fallback after 1 failed primary attempt, got %d", primaryHits.Load())
	}
	if _, err := os.Stat(filepath.Join(root, "evil-traversal.dylib")); !os.IsNotExist(err) {
		t.Fatalf("zip-slip file must not be extracted outside runtime dir")
	}
	if !mgr.IsModelInstalled("qwen3-embedding-0.6b") {
		t.Fatal("expected qwen3-embedding-0.6b to be installed")
	}
	if stAfter := mgr.Status("qwen3-embedding-0.6b"); stAfter.Running || !stAfter.RuntimeInstalled {
		t.Fatalf("expected runtime installed and server still sleeping (0 RAM), got %+v", stAfter)
	}

	if _, err := store.Save(context.Background(), SaveReq{
		Scope: ScopeGlobal,
		Kind:  KindFact,
		Title: "Quantum note",
		Text:  "Quantum physics entanglement experiments",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save(context.Background(), SaveReq{
		Scope: ScopeGlobal,
		Kind:  KindFact,
		Title: "Pasta recipe",
		Text:  "Boil salted water for pasta recipe",
	}); err != nil {
		t.Fatal(err)
	}

	mgr.mu.Lock()
	mgr.idleTimeout = 200 * time.Millisecond
	mgr.mu.Unlock()

	n, err := store.SyncEmbeddings(context.Background())
	if err != nil || n < 2 {
		t.Fatalf("SyncEmbeddings = (%d, %v), want >= 2", n, err)
	}
	if !mgr.Status("qwen3-embedding-0.6b").Running {
		t.Fatal("expected llama-server to be running immediately after lazy embed")
	}
	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read fake llama args: %v", err)
	}
	argStr := string(rawArgs)
	if !strings.Contains(argStr, "--embeddings") || !strings.Contains(argStr, "--pooling\nlast") {
		t.Fatalf("expected --embeddings and --pooling last for qwen3-embedding-0.6b, got:\n%s", argStr)
	}

	res, err := store.Search(context.Background(), SearchOpts{
		Scope: ScopeGlobal,
		Query: "physics",
		Limit: 5,
	})
	if err != nil || res == nil || len(res.Items) == 0 || !strings.Contains(res.Items[0].Title, "Quantum") {
		t.Fatalf("unexpected semantic search result: %+v err=%v", res, err)
	}
	if res.Semantic == nil || !res.Semantic.Active || res.Semantic.Provider != EmbedProviderLocal {
		t.Fatalf("expected active local semantic status, got %+v", res.Semantic)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if !mgr.Status("qwen3-embedding-0.6b").Running {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if mgr.Status("qwen3-embedding-0.6b").Running {
		t.Fatal("expected llama-server to auto-unload after idle timeout")
	}

	stUn, err := mgr.Uninstall("qwen3-embedding-0.6b", false)
	if err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	if stUn.RuntimeInstalled || mgr.IsModelInstalled("qwen3-embedding-0.6b") {
		t.Fatalf("expected model and runtime removed after uninstalling last model, got %+v", stUn)
	}
}

func TestLocalLlamaDownloadVerifiesSHA256AndRejectsMismatch(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	mgr := NewLocalLlamaManager(root)
	mgr.allowPrivateHosts = true
	defer mgr.Close()

	payload := []byte("valid-gguf-payload")
	sum := sha256.Sum256(payload)
	validSHA := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	badDest := filepath.Join(root, "bad.part")
	if err := mgr.downloadFile(context.Background(), srv.URL+"/file", badDest, int64(len(payload)), "0000000000000000000000000000000000000000000000000000000000000000"); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch error, got %v", err)
	}
	goodDest := filepath.Join(root, "good.part")
	if err := mgr.downloadFile(context.Background(), srv.URL+"/file", goodDest, int64(len(payload)), validSHA); err != nil {
		t.Fatalf("expected valid sha256 download to succeed, got %v", err)
	}
}

func seedFakeInstalledLocalLlama(t *testing.T, modelID string) *LocalLlamaManager {
	t.Helper()
	root := t.TempDir()
	mgr := NewLocalLlamaManager(root)
	mgr.platformKeyOverride = "darwin/arm64"
	t.Cleanup(func() { mgr.Close() })

	if err := os.MkdirAll(mgr.runtimeDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(mgr.modelsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mgr.runtimeBinaryPath(), buildFakeLlamaServerScript(t), 0o755); err != nil {
		t.Fatal(err)
	}
	preset, ok := FindLocalEmbedPreset(modelID)
	if !ok {
		t.Fatalf("unknown preset %s", modelID)
	}
	if err := os.WriteFile(mgr.modelFilePath(preset), []byte("fake-gguf"), 0o644); err != nil {
		t.Fatal(err)
	}
	return mgr
}

func TestLocalLlamaIdleTimerGenerationActiveLeaseAndElapsedGuard(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh shebang fake llama-server test is unix-only")
	}
	t.Setenv("GO_WANT_FAKE_LLAMA_HELPER", "1")

	const modelID = "qwen3-embedding-0.6b"
	mgr := seedFakeInstalledLocalLlama(t, modelID)
	mgr.mu.Lock()
	mgr.idleTimeout = 150 * time.Millisecond
	mgr.mu.Unlock()

	ep, release, err := mgr.AcquireEndpoint(context.Background(), modelID)
	if err != nil {
		t.Fatalf("AcquireEndpoint failed: %v", err)
	}
	mgr.mu.Lock()
	gen1 := mgr.procGen
	timerGen1 := mgr.idleTimerGen
	mgr.mu.Unlock()

	mgr.onIdleTimerFired(gen1, timerGen1)
	time.Sleep(240 * time.Millisecond)
	if !mgr.Status(modelID).Running {
		t.Fatal("server stopped while active request lease was held")
	}
	resp, err := http.Get(ep + "/health")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected server healthy during active lease, got resp=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()

	release()
	mgr.mu.Lock()
	curGen := mgr.procGen
	curTimerGen := mgr.idleTimerGen
	mgr.mu.Unlock()

	mgr.onIdleTimerFired(curGen-1, curTimerGen)
	mgr.onIdleTimerFired(curGen, curTimerGen-1)
	if !mgr.Status(modelID).Running {
		t.Fatal("stale generation timer callback stopped active server")
	}

	mgr.mu.Lock()
	mgr.idleTimeout = 200 * time.Millisecond
	mgr.lastUsedAt = time.Now()
	curTimerGen = mgr.idleTimerGen
	mgr.mu.Unlock()
	mgr.onIdleTimerFired(curGen, curTimerGen)
	if !mgr.Status(modelID).Running {
		t.Fatal("idle callback stopped server before idleTimeout actually elapsed")
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !mgr.Status(modelID).Running {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if mgr.Status(modelID).Running {
		t.Fatal("expected server to auto-unload once lease released and idleTimeout elapsed")
	}
}

func TestLocalLlamaStartupExitRaceNeverPublishesDeadCmd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh shebang fake llama-server test is unix-only")
	}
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
	if release != nil {
		release()
	}
	if err == nil {
		t.Fatal("expected AcquireEndpoint to fail when process exited during startup window")
	}
	if st := mgr.Status(modelID); st.Running {
		t.Fatalf("dead process was published with Running=true: %+v", st)
	}
}

func TestLocalLlamaUninstallLockPreventsConcurrentInstallAndLaunchTOCTOU(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh shebang fake llama-server test is unix-only")
	}
	t.Setenv("GO_WANT_FAKE_LLAMA_HELPER", "1")

	const modelID = "qwen3-embedding-0.6b"
	mgr := seedFakeInstalledLocalLlama(t, modelID)

	inUninstall := make(chan struct{})
	resumeUninstall := make(chan struct{})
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
		if rel != nil {
			rel()
		}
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
	if err := <-unDone; err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	select {
	case err := <-acqDone:
		if !errors.Is(err, ErrLocalEmbedNotReady) {
			t.Fatalf("expected ErrLocalEmbedNotReady after Uninstall completed, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for AcquireEndpoint after Uninstall")
	}
	if mgr.Status(modelID).Running {
		t.Fatal("expected server not running after Uninstall")
	}
}

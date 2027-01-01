package memory

import (
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLocalLlamaColdStartCrashCircuitBreakerAndRecovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake llama-server test is unix-only")
	}
	t.Parallel()
	dir := t.TempDir()
	mgr := NewLocalLlamaManager(dir)
	defer mgr.Close()

	var clockMu sync.Mutex
	curTime := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	mgr.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	mgr.circuitThreshold = 3
	mgr.circuitBaseCooldown = 30 * time.Second
	mgr.circuitMaxCooldown = 2 * time.Minute
	mgr.startupTimeout = 2 * time.Second

	preset, ok := FindLocalEmbedPreset(DefaultLocalEmbedModelID)
	if !ok {
		t.Fatal("missing default preset")
	}
	if err := os.MkdirAll(mgr.runtimeDir(), 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	if err := os.MkdirAll(mgr.modelsDir(), 0o755); err != nil {
		t.Fatalf("mkdir models: %v", err)
	}
	if err := os.WriteFile(mgr.modelFilePath(preset), []byte("fake-gguf"), 0o644); err != nil {
		t.Fatalf("write model: %v", err)
	}

	spawnCountFile := filepath.Join(dir, "spawns.log")
	binPath := mgr.runtimeBinaryPath()
	crashScript := fmt.Sprintf("#!/bin/sh\necho x >> %q\necho 'segfault on cold start' >&2\nexit 1\n", spawnCountFile)
	if err := os.WriteFile(binPath, []byte(crashScript), 0o755); err != nil {
		t.Fatalf("write crashing fake llama-server: %v", err)
	}

	readSpawns := func() int {
		raw, err := os.ReadFile(spawnCountFile)
		if err != nil {
			return 0
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) == 1 && lines[0] == "" {
			return 0
		}
		return len(lines)
	}

	// 1. Three consecutive cold-start crashes open the circuit breaker.
	for i := 1; i <= 3; i++ {
		_, _, err := mgr.AcquireEndpoint(context.Background(), preset.ID)
		if err == nil {
			t.Fatalf("attempt %d unexpectedly succeeded", i)
		}
		if errors.Is(err, ErrLocalEmbedCircuitOpen) {
			t.Fatalf("attempt %d opened circuit too early: %v", i, err)
		}
	}
	if got := readSpawns(); got != 3 {
		t.Fatalf("expected 3 spawns before circuit opens, got %d", got)
	}
	st := mgr.Status(preset.ID)
	if st.ConsecutiveFailures != 3 || st.CircuitOpenUntil == "" || st.LastError == "" {
		t.Fatalf("expected circuit open metadata in Status(), got %+v", st)
	}

	// 2. Fourth attempt during cooldown must fail fast with ErrLocalEmbedCircuitOpen
	// WITHOUT spawning another crashing process.
	_, _, err := mgr.AcquireEndpoint(context.Background(), preset.ID)
	if !errors.Is(err, ErrLocalEmbedCircuitOpen) {
		t.Fatalf("expected ErrLocalEmbedCircuitOpen during cooldown, got %v", err)
	}
	if got := readSpawns(); got != 3 {
		t.Fatalf("expected NO extra process spawn while circuit open, got %d", got)
	}

	// 3. Advance clock past cooldown and verify a healthy start resets the circuit.
	healthySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer healthySrv.Close()

	// Replace fake llama-server with a tiny script that listens on the passed --port.
	healthyScript := fmt.Sprintf(`#!/bin/sh
echo x >> %q
PORT=""
while [ "$#" -gt 0 ]; do
  if [ "$1" = "--port" ]; then PORT="$2"; shift 2; continue; fi
  shift
done
exec python3 -c "
import http.server, socketserver, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200); self.end_headers()
    def log_message(self, *a): pass
socketserver.TCPServer(('127.0.0.1', int(sys.argv[1])), H).serve_forever()
" "$PORT"
`, spawnCountFile)
	if err := os.WriteFile(binPath, []byte(healthyScript), 0o755); err != nil {
		t.Fatalf("write healthy fake llama-server: %v", err)
	}

	clockMu.Lock()
	curTime = curTime.Add(35 * time.Second)
	clockMu.Unlock()

	ep, release, err := mgr.AcquireEndpoint(context.Background(), preset.ID)
	if err != nil {
		t.Fatalf("expected recovery after cooldown, got %v", err)
	}
	defer release()
	if ep == "" {
		t.Fatal("expected non-empty endpoint after recovery")
	}
	if got := readSpawns(); got != 4 {
		t.Fatalf("expected 4th spawn after cooldown recovery, got %d", got)
	}
	stAfter := mgr.Status(preset.ID)
	if stAfter.ConsecutiveFailures != 0 || stAfter.CircuitOpenUntil != "" || stAfter.LastError != "" || !stAfter.Running {
		t.Fatalf("expected circuit reset and running after recovery, got %+v", stAfter)
	}
}

func TestBackgroundEmbedBackfillRecordsAndClearsError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := state.NewStore(":memory:")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	var shouldFail atomicBool
	shouldFail.set(true)
	embedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if shouldFail.get() {
			http.Error(w, "embed upstream unavailable", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[0.1,0.2,0.3]}]}`))
	}))
	defer embedSrv.Close()

	ms, err := NewStore(dir, st, Config{
		Semantic: EmbeddingConfig{
			Enabled:  true,
			Provider: EmbedProviderCustom,
			BaseURL:  embedSrv.URL,
			Model:    "test-embed",
		},
	})
	if err != nil {
		t.Fatalf("NewStore memory: %v", err)
	}
	defer ms.Close()

	if _, err := ms.Save(context.Background(), SaveReq{
		Scope: ScopeGlobal,
		Kind:  KindFact,
		Title: "Backfill Error Test",
		Text:  "Verify background backfill records failure instead of silently swallowing.",
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	ms.TriggerEmbedBackfill()
	errDeadline := time.NewTimer(3 * time.Second)
	defer errDeadline.Stop()
	errTick := time.NewTicker(10 * time.Millisecond)
	defer errTick.Stop()
	for {
		if errMsg, ts := ms.LastEmbedBackfillError(); errMsg != "" && !ts.IsZero() {
			sem := ms.semanticStatus(context.Background())
			if sem.Error == "" {
				t.Fatalf("expected SemanticStatus.Error populated from backfill failure, got %+v", sem)
			}
			break
		}
		select {
		case <-errDeadline.C:
			t.Fatal("expected non-empty LastEmbedBackfillError after failing backfill")
		case <-errTick.C:
		}
	}

	// Recover upstream and re-trigger backfill: error must clear.
	shouldFail.set(false)
	ms.TriggerEmbedBackfill()
	okDeadline := time.NewTimer(3 * time.Second)
	defer okDeadline.Stop()
	okTick := time.NewTicker(10 * time.Millisecond)
	defer okTick.Stop()
	for {
		errMsg, _ := ms.LastEmbedBackfillError()
		sem := ms.semanticStatus(context.Background())
		if errMsg == "" && sem.EmbeddedChunks > 0 {
			return
		}
		select {
		case <-okDeadline.C:
			t.Fatalf("expected LastEmbedBackfillError cleared after recovery, still=%q (embedded=%s)", errMsg, strconv.Itoa(ms.semanticStatus(context.Background()).EmbeddedChunks))
		case <-okTick.C:
		}
	}
}

type atomicBool struct {
	mu sync.Mutex
	v  bool
}

func (b *atomicBool) set(v bool) { b.mu.Lock(); b.v = v; b.mu.Unlock() }
func (b *atomicBool) get() bool  { b.mu.Lock(); defer b.mu.Unlock(); return b.v }

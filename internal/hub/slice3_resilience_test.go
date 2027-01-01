package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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

	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestConfigPersistFlusherLogsRetriesAndRecovers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	// Replace config path with a directory first so UpdateRaw fails!
	if err := os.MkdirAll(cfgPath, 0o755); err != nil {
		t.Fatalf("mkdir blocking dir: %v", err)
	}

	errCh := make(chan error, 8)
	flusher := newConfigPersistFlusher()
	flusher.coalesceDelay = 15 * time.Millisecond
	flusher.maxRetries = 10
	flusher.maxRetryDelay = 40 * time.Millisecond
	flusher.setOnError(func(err error) {
		select {
		case errCh <- err:
		default:
		}
	})
	defer func() { _ = flusher.closeAndFlush() }()

	flusher.enqueue(cfgPath, dir, "default_harness", func(raw *config.HubConfig) error {
		raw.DefaultHarness = "codex"
		return nil
	})

	// 1. Wait for first background flush failure to be reported via onError.
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected non-nil persist error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for background config persist error")
	}
	lastErr, errCount := flusher.lastError()
	if lastErr == nil || errCount == 0 {
		t.Fatalf("expected lastError and errorCount > 0, got err=%v count=%d", lastErr, errCount)
	}

	// 2. Restore a valid bots.json file; background retry must persist the queued mutation!
	if err := os.RemoveAll(cfgPath); err != nil {
		t.Fatalf("remove blocking dir: %v", err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"defaultHarness":"opencode","bots":[]}`), 0o600); err != nil {
		t.Fatalf("write bots.json: %v", err)
	}

	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	for {
		raw, rerr := os.ReadFile(cfgPath)
		if rerr == nil && strings.Contains(string(raw), `"codex"`) {
			if le, _ := flusher.lastError(); le == nil {
				return
			}
		}
		select {
		case <-deadline.C:
			raw, _ := os.ReadFile(cfgPath)
			le, _ := flusher.lastError()
			t.Fatalf("expected background retry to recover config persist; content=%s lastErr=%v", string(raw), le)
		case <-tick.C:
		}
	}
}

func TestAttachmentSavePropagatesDBAndBlobErrorsAndCleansUp(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state", "hub.db")
	st, err := state.NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := &config.HubConfig{
		ProjectRoot:    dir,
		StateFile:      dbPath,
		DefaultHarness: "opencode",
		Bots:           []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: dir, Harness: "opencode"}},
	}
	h := New(cfg, st, nil, harness.NewDefaultRegistry(cfg))
	defer h.Close()

	// 1. Open EventLog, then close it so cross-host blob storage fails.
	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	evLog, err := h.OpenEventLog(filepath.Join(dir, "state", "eventlog.db"), id.PrivateKey)
	if err != nil {
		t.Fatalf("OpenEventLog: %v", err)
	}
	_ = evLog.Close()

	_, err = h.SaveInboundAttachment("alpha", "broken-blob.txt", []byte("must not fake success"))
	if !errors.Is(err, ErrAttachmentStorageFailed) {
		t.Fatalf("expected ErrAttachmentStorageFailed when eventlog blob store fails, got %v", err)
	}
	if entries, rerr := os.ReadDir(h.mediaDir); rerr == nil && len(entries) != 0 {
		t.Fatalf("expected orphaned media file cleaned up on blob failure, got %d file(s)", len(entries))
	}

	// Detach closed eventlog so we can test SQLite DB UpsertAttachment failure independently.
	h.durableMu.Lock()
	h.durableEventLog = nil
	h.durableMu.Unlock()

	// 2. Close state store so UpsertAttachment fails.
	_ = st.Close()
	_, err = h.SaveInboundAttachment("alpha", "broken-db.txt", []byte("must not fake success"))
	if !errors.Is(err, ErrAttachmentStorageFailed) {
		t.Fatalf("expected ErrAttachmentStorageFailed when DB upsert fails, got %v", err)
	}
	if entries, rerr := os.ReadDir(h.mediaDir); rerr == nil && len(entries) != 0 {
		t.Fatalf("expected orphaned media file cleaned up on DB failure, got %d file(s)", len(entries))
	}
	h.inboundAttsMu.Lock()
	cachedCount := len(h.inboundAtts)
	h.inboundAttsMu.Unlock()
	if cachedCount != 0 {
		t.Fatalf("expected 0 cached inbound attachments after failed persist, got %d", cachedCount)
	}
}

func TestLocalWhisperCrashClearsRunningStateAndInstallIntegrityAndActivationError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake whisper-server test is unix-only")
	}
	t.Parallel()
	dir := t.TempDir()
	mgr := NewLocalWhisperManager(dir)
	defer mgr.Close()
	mgr.startupTimeout = 5 * time.Second

	preset, ok := FindLocalASRPreset("whisper-small-q5")
	if !ok {
		t.Fatal("missing whisper-small-q5 preset")
	}

	// 1. Download integrity check: invalid GGML magic must be rejected.
	badMagicSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>not a whisper model</html>"))
	}))
	defer badMagicSrv.Close()
	mgr.modelURLsFor = func(_ LocalASRPreset, _ string) []string { return []string{badMagicSrv.URL + "/bad.bin"} }

	doneErrCh := make(chan error, 1)
	if _, err := mgr.StartInstall(context.Background(), preset.ID, "", func(_ string, err error) error {
		doneErrCh <- err
		return nil
	}); err != nil {
		t.Fatalf("StartInstall bad magic: %v", err)
	}
	select {
	case err := <-doneErrCh:
		if err == nil || !strings.Contains(err.Error(), "integrity check") {
			t.Fatalf("expected integrity check failure, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for bad-magic install result")
	}

	// 2. Download integrity check: valid GGML magic + matching SHA256 succeeds,
	// AND activation error returned from onDone MUST NOT be swallowed!
	validPayload := append([]byte("lmgg"), []byte("valid-whisper-ggml-body-bytes")...)
	sum := sha256.Sum256(validPayload)
	goodSHA := hex.EncodeToString(sum[:])
	goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Linked-Etag", `"`+goodSHA+`"`)
		_, _ = w.Write(validPayload)
	}))
	defer goodSrv.Close()
	mgr.modelURLsFor = func(_ LocalASRPreset, _ string) []string { return []string{goodSrv.URL + "/good.bin"} }

	statusErrCh := make(chan LocalASRStatus, 8)
	mgr.SetOnChange(func(st LocalASRStatus) {
		select {
		case statusErrCh <- st:
		default:
		}
	})
	if _, err := mgr.StartInstall(context.Background(), preset.ID, "", func(_ string, err error) error {
		if err != nil {
			return nil
		}
		return errors.New("activation config write rejected")
	}); err != nil {
		t.Fatalf("StartInstall activation fail: %v", err)
	}
	deadline := time.After(3 * time.Second)
	for {
		select {
		case st := <-statusErrCh:
			if st.Install != nil && st.Install.Stage == "error" && strings.Contains(st.Install.Error, "activation config write rejected") {
				goto verifiedActivationErr
			}
		case <-deadline:
			t.Fatalf("timed out waiting for activation error status; status=%+v", mgr.Status(""))
		}
	}
verifiedActivationErr:

	// 3. Process crash must immediately clear Running/IsWarm state and next request must restart.
	if err := os.MkdirAll(filepath.Join(dir, "runtime"), 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	fakeBin := filepath.Join(dir, "runtime", "whisper-server")
	script := `#!/bin/sh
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
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake whisper-server: %v", err)
	}

	ep1, release1, err := mgr.acquireEndpoint(context.Background(), preset.ID)
	if err != nil {
		t.Fatalf("acquireEndpoint 1: %v", err)
	}
	release1()
	if !mgr.IsWarm(preset.ID) || !mgr.Status(preset.ID).Running {
		t.Fatalf("expected whisper-server warm & running, got %+v", mgr.Status(preset.ID))
	}

	// Kill the running process directly to simulate an unexpected crash.
	mgr.mu.Lock()
	proc := mgr.cmd.Process
	mgr.mu.Unlock()
	if proc == nil {
		t.Fatal("expected live process handle")
	}
	_ = proc.Kill()

	crashDeadline := time.NewTimer(3 * time.Second)
	defer crashDeadline.Stop()
	crashTick := time.NewTicker(10 * time.Millisecond)
	defer crashTick.Stop()
	for mgr.IsWarm(preset.ID) || mgr.Status(preset.ID).Running {
		select {
		case <-crashDeadline.C:
			t.Fatalf("expected crash to clear running state, still=%+v", mgr.Status(preset.ID))
		case <-crashTick.C:
		}
	}

	// Next acquireEndpoint must spawn a fresh server instead of routing to dead ep1.
	ep2, release2, err := mgr.acquireEndpoint(context.Background(), preset.ID)
	if err != nil {
		t.Fatalf("acquireEndpoint 2 after crash: %v", err)
	}
	defer release2()
	if ep2 == "" || ep2 == ep1 {
		t.Fatalf("expected fresh restarted endpoint != %q, got %q", ep1, ep2)
	}
}

func TestMeshStartBootRelayFailureBackoffRetrySelfHeals(t *testing.T) {
	origDial := meshDialRelayFn
	origInit := meshStartRetryInitialDelay
	origMax := meshStartRetryMaxDelay
	defer func() {
		meshDialRelayFn = origDial
		meshStartRetryInitialDelay = origInit
		meshStartRetryMaxDelay = origMax
	}()
	meshStartRetryInitialDelay = 20 * time.Millisecond
	meshStartRetryMaxDelay = 60 * time.Millisecond

	var dialAttempts atomic.Int32
	meshDialRelayFn = func(ctx context.Context, localPeer mesh.PeerID, rawSpec, authToken string) (mesh.RelayTransport, error) {
		if dialAttempts.Add(1) <= 2 {
			return nil, errors.New("relay dial refused at boot")
		}
		return nil, nil
	}

	dir := t.TempDir()
	enabled := true
	cfg := &config.HubConfig{
		ProjectRoot:    dir,
		StateFile:      filepath.Join(dir, "state", "hub.db"),
		DefaultHarness: "opencode",
		Mesh: &config.MeshConfig{
			Enabled:    &enabled,
			ListenAddr: "127.0.0.1:0",
			RelayAddr:  "wss://relay.example.invalid/relay",
		},
		Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: dir, Harness: "opencode"}},
	}
	st, err := state.NewStore(":memory:")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	h := New(cfg, st, nil, harness.NewDefaultRegistry(cfg))
	defer h.Close()

	readyCh := make(chan struct{}, 1)
	h.OnMeshReady(func(_ *mesh.Node) {
		select {
		case readyCh <- struct{}{}:
		default:
		}
	})

	select {
	case <-readyCh:
	case <-time.After(4 * time.Second):
		t.Fatalf("timed out waiting for Mesh background retry self-heal; attempts=%d status=%+v", dialAttempts.Load(), h.MeshStatus())
	}
	if h.MeshNode() == nil || dialAttempts.Load() < 3 {
		t.Fatalf("expected live MeshNode after >=3 attempts, node=%v attempts=%d", h.MeshNode(), dialAttempts.Load())
	}
}

func TestThinNodeOfflineCoalescesWakeAndTakesOverRoutine(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := state.NewStore(":memory:")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	var wakeMu sync.Mutex
	var wakePrompts []string
	fakeH := &countingWakeHarness{
		onRun: func(prompt string) {
			wakeMu.Lock()
			wakePrompts = append(wakePrompts, prompt)
			wakeMu.Unlock()
		},
	}
	reg := harness.NewRegistry()
	reg.Register(fakeH)
	cfg := &config.HubConfig{
		ProjectRoot:    dir,
		DefaultHarness: "fake",
		Bots: []config.BotConfig{{
			ID:        "ops",
			Name:      "Ops",
			Workspace: dir,
			Harness:   "fake",
			Schedules: []config.ScheduleConfig{{
				ID:           "health-check",
				Name:         "Health Check",
				EveryMinutes: 15,
				Prompt:       "check health",
			}},
		}},
	}
	h := New(cfg, st, nil, reg)
	defer h.Close()

	routineTakenOver := make(chan string, 2)
	h.SetRoutineRunNowHook(func(ctx context.Context, botID, routineID string) error {
		routineTakenOver <- botID + "/" + routineID
		return nil
	})

	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	for _, tk := range []state.BotTask{
		{ID: "tsk-thin-1", BotID: "ops", Kind: state.TaskKindWorker, Title: "Build A", Prompt: "build a", DeviceID: "thin-mac", Status: state.TaskStatusRunning, CreatedAt: nowStr, UpdatedAt: nowStr},
		{ID: "tsk-thin-2", BotID: "ops", Kind: state.TaskKindWorker, Title: "Build B", Prompt: "build b", DeviceID: "thin-mac", Status: state.TaskStatusRunning, CreatedAt: nowStr, UpdatedAt: nowStr},
		{ID: "tsk-thin-routine", BotID: "ops", Kind: state.TaskKindRoutine, RoutineID: "health-check", RoutineName: "Health Check", Title: "Health Check", Prompt: "check health", DeviceID: "thin-mac", Status: state.TaskStatusRunning, CreatedAt: nowStr, UpdatedAt: nowStr},
	} {
		if _, err := st.CreateBotTask(tk); err != nil {
			t.Fatalf("CreateBotTask %s: %v", tk.ID, err)
		}
	}

	// Simulate thin-node long-poll disconnect triggering OnNodeOffline -> handleRemoteNodeOffline.
	h.Nodes().SetPollOfflineTimeout(60 * time.Millisecond)
	pctx, pcancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	_, _ = h.Nodes().Poll(pctx, node.PollRequest{
		ID:          "thin-mac",
		Name:        "Thin Mac",
		Permissions: []string{node.PermAgent},
	}, 15*time.Millisecond)
	pcancel()

	// 1. Portable routine must be seamlessly taken over on surviving online host.
	select {
	case got := <-routineTakenOver:
		if got != "ops/health-check" {
			t.Fatalf("routine takeover = %q, want ops/health-check", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for routine takeover after thin-node disconnect")
	}

	// 2. Both non-routine worker tasks must transition to paused_offline AND
	// produce a SINGLE coalesced wake containing BOTH tasks!
	wakeDeadline := time.NewTimer(3 * time.Second)
	defer wakeDeadline.Stop()
	wakeTick := time.NewTicker(15 * time.Millisecond)
	defer wakeTick.Stop()
	for {
		wakeMu.Lock()
		n := len(wakePrompts)
		var first string
		if n > 0 {
			first = wakePrompts[0]
		}
		wakeMu.Unlock()
		if n >= 1 && strings.Contains(first, "tsk-thin-1") && strings.Contains(first, "tsk-thin-2") {
			break
		}
		select {
		case <-wakeDeadline.C:
			t.Fatalf("timed out waiting for coalesced wake containing both tasks; got=%d", n)
		case <-wakeTick.C:
		}
	}
	// Wait for ops lane to become idle so any potential duplicate wake would have executed.
	idleDeadline := time.NewTimer(2 * time.Second)
	defer idleDeadline.Stop()
	idleTick := time.NewTicker(10 * time.Millisecond)
	defer idleTick.Stop()
	for {
		sts, _ := h.Status("ops")
		if len(sts) == 0 || !sts[0].Busy {
			break
		}
		select {
		case <-idleDeadline.C:
			t.Fatal("timed out waiting for ops lane idle")
		case <-idleTick.C:
		}
	}
	wakeMu.Lock()
	gotWakes := append([]string(nil), wakePrompts...)
	wakeMu.Unlock()
	if len(gotWakes) != 1 {
		t.Fatalf("expected exactly 1 coalesced main-bot wake for 2 tasks, got %d: %v", len(gotWakes), gotWakes)
	}
	if !strings.Contains(gotWakes[0], "tsk-thin-1") || !strings.Contains(gotWakes[0], "tsk-thin-2") {
		t.Fatalf("coalesced wake missing task IDs: %s", gotWakes[0])
	}
	for _, tid := range []string{"tsk-thin-1", "tsk-thin-2", "tsk-thin-routine"} {
		tk, ok, err := st.GetBotTaskFresh(tid)
		if err != nil || !ok || tk.Status != state.TaskStatusPausedOffline {
			t.Fatalf("expected task %s paused_offline, got ok=%v status=%q err=%v", tid, ok, tk.Status, err)
		}
	}
}

type countingWakeHarness struct {
	onRun func(prompt string)
}

func (c *countingWakeHarness) Kind() string                                         { return "fake" }
func (c *countingWakeHarness) Label() string                                        { return "Fake" }
func (c *countingWakeHarness) Models(_ context.Context) ([]string, error)           { return []string{"fake-1"}, nil }
func (c *countingWakeHarness) Close()                                               {}
func (c *countingWakeHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if c.onRun != nil {
		c.onRun(opts.Prompt)
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-fake", Text: "NO_REPLY"}, nil
}

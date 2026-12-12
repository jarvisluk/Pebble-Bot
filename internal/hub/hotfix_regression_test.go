package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
)

func TestCreateBotAndSetAPITokenWriteScopedTokenOnly(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"http":{"host":"127.0.0.1","port":3789,"apiToken":"master-tok-1"},"bots":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&envCaptureHarness{})
	cfg := &config.HubConfig{
		ProjectRoot:    root,
		ConfigPath:     cfgPath,
		SharedDir:      filepath.Join(root, "workspaces", "_shared"),
		StateFile:      filepath.Join(root, "state", "sessions.json"),
		DefaultHarness: "fake",
		HTTP:           config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "master-tok-1"},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	st, err := h.CreateBot(CreateBotRequest{ID: "alpha", Name: "Alpha", Harness: "fake"})
	if err != nil {
		t.Fatalf("CreateBot failed: %v", err)
	}

	ctxRaw, err := os.ReadFile(filepath.Join(st.Workspace, config.WorkspaceContextRelPath))
	if err != nil {
		t.Fatalf("read context.json: %v", err)
	}
	if strings.Contains(string(ctxRaw), "master-tok-1") || strings.Contains(string(ctxRaw), "apiToken") {
		t.Fatalf(".pebble/context.json leaked apiToken:\n%s", string(ctxRaw))
	}

	tok1 := h.GetOrIssueBotToken("alpha")
	if !strings.HasPrefix(tok1, ScopedTokenPrefix) {
		t.Fatalf("expected scoped bot token, got %q", tok1)
	}
	ocRaw1, err := os.ReadFile(filepath.Join(st.Workspace, "opencode.json"))
	if err != nil || !strings.Contains(string(ocRaw1), tok1) || strings.Contains(string(ocRaw1), "master-tok-1") {
		t.Fatalf("opencode.json must contain scoped bot token %q and never master token: err=%v\n%s", tok1, err, string(ocRaw1))
	}

	h.SetAPIToken("master-tok-2")
	tok2 := h.GetOrIssueBotToken("alpha")
	if tok2 == "" || tok2 == tok1 || tok2 == "master-tok-2" || !strings.HasPrefix(tok2, ScopedTokenPrefix) {
		t.Fatalf("expected rotated scoped token, tok1=%q tok2=%q", tok1, tok2)
	}
	if _, valid := h.LookupScopedToken(tok1); valid {
		t.Fatal("expected previous bot scoped token to be revoked after SetAPIToken")
	}
	ocRaw2, err := os.ReadFile(filepath.Join(st.Workspace, "opencode.json"))
	if err != nil || !strings.Contains(string(ocRaw2), tok2) || strings.Contains(string(ocRaw2), "master-tok-2") {
		t.Fatalf("opencode.json after rotation must contain %q and never master-tok-2:\n%s", tok2, string(ocRaw2))
	}
}

func TestCollectRecentDailyLogsBlocksSymlinkEscape(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	wsDir := filepath.Join(root, "workspaces")
	dailyDir := filepath.Join(wsDir, "alpha", "memory", "daily")
	if err := os.MkdirAll(dailyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secretPath := filepath.Join(root, "bots.json")
	if err := os.WriteFile(secretPath, []byte(`{"apiToken":"super-secret-host-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dailyDir, "2026-12-01.md"), []byte("legit daily note"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretPath, filepath.Join(dailyDir, "2026-12-02.md")); err != nil {
		t.Fatal(err)
	}

	store, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := &config.HubConfig{
		ProjectRoot: root,
		SharedDir:   filepath.Join(wsDir, "_shared"),
		StateFile:   filepath.Join(root, "state", "sessions.json"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(wsDir, "alpha"), Harness: "fake"}},
	}
	reg := harness.NewRegistry()
	reg.Register(&envCaptureHarness{})
	h := New(cfg, store, nil, reg)
	defer h.Close()

	logs, latest := h.collectRecentDailyLogs("alpha", "")
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "legit daily note") {
		t.Fatalf("expected regular daily note to be read, got %v", logs)
	}
	if strings.Contains(joined, "super-secret-host-token") {
		t.Fatalf("collectRecentDailyLogs leaked symlinked secret outside memory/: %s", joined)
	}
	if latest != "2026-12-01" {
		t.Fatalf("latestDate = %q, want 2026-12-01 (symlinked date must not advance cursor)", latest)
	}
}

func TestMemorySettingsNoEnvExfilAndDefaultModelsPreservesEnvRefs(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := `{
  "defaultModel": "${HOST_DEF_MODEL}",
  "defaultModels": {"fake": "${HOST_FAKE_MODEL}"},
  "bots": [{"id": "alpha", "name": "Alpha", "harness": "fake"}]
}`
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOST_SECRET_EXFIL", "leaked-host-env-secret")
	t.Setenv("HOST_DEF_MODEL", "model-default")
	t.Setenv("HOST_FAKE_MODEL", "model-fake")

	loaded, _, err := config.Load(root, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&envCaptureHarness{})
	h := New(loaded, store, nil, reg)
	defer h.Close()

	exfilRef := "${HOST_SECRET_EXFIL}"
	if err := h.SetMemoryConfig(MemoryConfigPatch{
		Dream: &MemoryDreamConfigPatch{Model: &exfilRef},
		Embedding: &MemoryEmbedConfigPatch{
			Model: &exfilRef,
		},
	}); err != nil {
		t.Fatalf("SetMemoryConfig failed: %v", err)
	}
	redacted := h.MemoryConfig()
	if strings.Contains(redacted.Dream.Model, "leaked-host-env-secret") || strings.Contains(redacted.Embedding.Model, "leaked-host-env-secret") {
		t.Fatalf("SetMemoryConfig expanded host env secret into readable config: %+v", redacted)
	}
	if err := h.SetMemoryConfig(MemoryConfigPatch{
		Embedding: &MemoryEmbedConfigPatch{APIKey: &exfilRef},
	}); err == nil {
		t.Fatal("expected SetMemoryConfig to reject ${VAR} env ref in Embedding.APIKey")
	}

	if err := h.SetDefaultModels("model-default", map[string]string{"fake": "model-fake"}); err != nil {
		t.Fatalf("SetDefaultModels failed: %v", err)
	}
	disk, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(disk), "${HOST_DEF_MODEL}") || !strings.Contains(string(disk), "${HOST_FAKE_MODEL}") {
		t.Fatalf("SetDefaultModels clobbered ${VAR} references on disk:\n%s", string(disk))
	}
}

func TestCaptureCheckpointAndRemoteStatusDoNotResurrectCancelledTask(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	repoDir := filepath.Join(root, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(context.Background(), repoDir, nil, "init"); err != nil {
		t.Skipf("git not available: %v", err)
	}
	_, _ = runGit(context.Background(), repoDir, nil, "config", "user.name", "Test")
	_, _ = runGit(context.Background(), repoDir, nil, "config", "user.email", "test@local")
	if err := os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(context.Background(), repoDir, nil, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(context.Background(), repoDir, nil, "commit", "--no-verify", "-m", "chore: init"); err != nil {
		t.Fatal(err)
	}

	store, err := state.NewStore(filepath.Join(root, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := &config.HubConfig{
		ProjectRoot: root,
		SharedDir:   filepath.Join(root, "workspaces", "_shared"),
		StateFile:   filepath.Join(root, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: repoDir, Harness: "fake"}},
	}
	reg := harness.NewRegistry()
	reg.Register(&envCaptureHarness{})
	h := New(cfg, store, nil, reg)
	defer h.Close()

	task, err := store.CreateBotTask(state.BotTask{
		BotID:     "alpha",
		Kind:      state.TaskKindWorker,
		Status:    state.TaskStatusRunning,
		Workdir:   repoDir,
		Isolation: state.TaskIsolationCurrent,
	})
	if err != nil {
		t.Fatal(err)
	}
	staleCopy := task
	staleCopy.Status = state.TaskStatusRunning

	cancelledTask := task
	cancelledTask.Status = state.TaskStatusCancelled
	cancelledTask.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := store.UpdateBotTask(cancelledTask); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := h.captureTaskCheckpoint(context.Background(), &staleCopy); err != nil {
		t.Fatalf("captureTaskCheckpoint failed: %v", err)
	}
	after, ok, err := store.GetBotTask(task.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTask failed: ok=%v err=%v", ok, err)
	}
	if after.Status != state.TaskStatusCancelled {
		t.Fatalf("captureTaskCheckpoint resurrected cancelled task to %q", after.Status)
	}

	h.settleOrphanedRemoteTask(task.ID, "remote device offline")
	afterOrphan, _, _ := store.GetBotTask(task.ID)
	if afterOrphan.Status != state.TaskStatusCancelled {
		t.Fatalf("settleOrphanedRemoteTask overwrote cancelled task to %q", afterOrphan.Status)
	}

	activeTask, err := store.CreateBotTask(state.BotTask{
		BotID:    "alpha",
		Kind:     state.TaskKindWorker,
		Status:   state.TaskStatusRunning,
		DeviceID: "remote-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.tasksMu.Lock()
	h.taskRuns[activeTask.ID] = &activeTaskRun{}
	h.tasksMu.Unlock()
	h.settleOrphanedRemoteTask(activeTask.ID, "remote device offline")
	h.tasksMu.Lock()
	delete(h.taskRuns, activeTask.ID)
	h.tasksMu.Unlock()
	gotActive, _, _ := store.GetBotTask(activeTask.ID)
	if gotActive.Status != state.TaskStatusRunning {
		t.Fatalf("settleOrphanedRemoteTask clobbered active running task to %q", gotActive.Status)
	}
}

func TestRemoteTaskFollowUpPassesFreshScopedToken(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store, err := state.NewStore(filepath.Join(root, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := &config.HubConfig{
		ProjectRoot: root,
		SharedDir:   filepath.Join(root, "workspaces", "_shared"),
		StateFile:   filepath.Join(root, "sessions.json"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "master-secret"},
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(root, "workspaces", "alpha"), Harness: "fake"}},
	}
	reg := harness.NewRegistry()
	reg.Register(&envCaptureHarness{})
	h := New(cfg, store, nil, reg)
	defer h.Close()

	capH := &envCaptureHarness{}
	nodeReg := harness.NewRegistry()
	nodeReg.Register(capH)

	var mu sync.Mutex
	var startTok, sendTok string
	var sawValidSendTok bool

	done1 := make(chan struct{})
	done2 := make(chan struct{})
	wsSrv := newTestRemoteNodeWS(t, h.Nodes(), "remote-mac", func(kind string, startReq *node.AgentStartRequest, sendReq *node.AgentSendRequest, emit func(node.AgentEvent)) {
		if kind == "start" && startReq != nil {
			tok := startReq.ExtraEnv["PEBBLE_API_TOKEN"]
			_, valid := h.LookupScopedToken(tok)
			mu.Lock()
			startTok = tok
			mu.Unlock()
			if !valid {
				emit(node.AgentEvent{TaskID: startReq.TaskID, Type: node.AgentEventError, Error: "invalid turn1 token"})
				return
			}
			emit(node.AgentEvent{TaskID: startReq.TaskID, Type: node.AgentEventStatus, Status: "running"})
			emit(node.AgentEvent{TaskID: startReq.TaskID, Type: node.AgentEventDone, Text: "turn1 ok", SessionID: "rs-1"})
			close(done1)
		}
		if kind == "send" && sendReq != nil {
			tok := sendReq.ExtraEnv["PEBBLE_API_TOKEN"]
			_, valid := h.LookupScopedToken(tok)
			mu.Lock()
			sendTok = tok
			sawValidSendTok = valid
			mu.Unlock()
			emit(node.AgentEvent{TaskID: sendReq.TaskID, Type: node.AgentEventDone, Text: "turn2 ok", SessionID: "rs-1"})
			close(done2)
		}
	})
	defer wsSrv()

	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "alpha",
		Kind:     state.TaskKindWorker,
		DeviceID: "remote-mac",
		Prompt:   "first turn",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask failed: %v", err)
	}
	if _, err := h.WaitTask(context.Background(), task.ID); err != nil {
		t.Fatalf("WaitTask turn 1 failed: %v", err)
	}
	<-done1

	mu.Lock()
	tok1 := startTok
	mu.Unlock()
	if _, stillValid := h.LookupScopedToken(tok1); stillValid {
		t.Fatal("expected Turn 1 scoped token to be revoked after Turn 1")
	}

	if _, err := h.SendToTask(context.Background(), task.ID, "second turn"); err != nil {
		t.Fatalf("SendToTask failed: %v", err)
	}
	if _, err := h.WaitTask(context.Background(), task.ID); err != nil {
		t.Fatalf("WaitTask turn 2 failed: %v", err)
	}
	<-done2

	mu.Lock()
	tok2 := sendTok
	valid2 := sawValidSendTok
	mu.Unlock()
	if !valid2 || tok2 == "" || tok2 == tok1 || !strings.HasPrefix(tok2, ScopedTokenPrefix) {
		t.Fatalf("expected fresh valid Turn-2 scoped token != Turn-1 token: tok1=%q tok2=%q valid2=%v", tok1, tok2, valid2)
	}
}

func newTestRemoteNodeWS(
	t *testing.T,
	reg *node.Registry,
	nodeID string,
	onFrame func(kind string, startReq *node.AgentStartRequest, sendReq *node.AgentSendRequest, emit func(node.AgentEvent)),
) func() {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		reg.ServeWSWithAuth(r.Context(), conn, node.NodeAuth{})
	}))

	ctx, cancel := context.WithCancel(context.Background())
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		cancel()
		srv.Close()
		t.Fatal(err)
	}

	var writeMu sync.Mutex
	writeFrame := func(frameType string, payload any) {
		b, _ := json.Marshal(payload)
		raw, _ := json.Marshal(node.WSFrame{Type: frameType, Payload: b})
		writeMu.Lock()
		_ = conn.Write(ctx, websocket.MessageText, raw)
		writeMu.Unlock()
	}

	writeFrame(node.FrameHello, node.WSHelloPayload{
		ID:          nodeID,
		Name:        nodeID,
		OS:          "darwin",
		Permissions: []string{node.PermAgent},
		Harnesses:   []node.NodeHarnessInfo{{Kind: "fake", Installed: true, AuthStatus: "ready"}},
	})
	if _, _, err := conn.Read(ctx); err != nil {
		conn.CloseNow()
		cancel()
		srv.Close()
		t.Fatal(err)
	}

	go func() {
		for {
			_, raw, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var f node.WSFrame
			if json.Unmarshal(raw, &f) != nil {
				continue
			}
			emit := func(evt node.AgentEvent) {
				writeFrame(node.FrameAgentEvent, evt)
			}
			switch f.Type {
			case node.FrameAgentStart:
				var req node.AgentStartRequest
				if json.Unmarshal(f.Payload, &req) == nil {
					go onFrame("start", &req, nil, emit)
				}
			case node.FrameAgentSend:
				var req node.AgentSendRequest
				if json.Unmarshal(f.Payload, &req) == nil {
					go onFrame("send", nil, &req, emit)
				}
			}
		}
	}()

	return func() {
		cancel()
		conn.CloseNow()
		srv.Close()
	}
}

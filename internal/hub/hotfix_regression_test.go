package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCreateBotAndSetAPITokenWriteScopedTokenOnly(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"http":{"host":"127.0.0.1","port":3789,"apiToken":"master-tok-1"},"bots":[]}`), 0o600))
	store, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&envCaptureHarness{})
	cfg := &config.HubConfig{ProjectRoot: root, ConfigPath: cfgPath, SharedDir: filepath.Join(root, "workspaces", "_shared"), StateFile: filepath.Join(root, "state", "sessions.json"), DefaultHarness: "fake", HTTP: config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "master-tok-1"}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	st, err := h.CreateBot(CreateBotRequest{ID: "alpha", Name: "Alpha", Harness: "fake"})
	tbFailIf(t, err != nil, "CreateBot failed: %v", err)
	ctxRaw, err := os.ReadFile(filepath.Join(st.Workspace, config.WorkspaceContextRelPath))
	tbFailIf(t, err != nil, "read context.json: %v", err)
	tbFailIf(t, strings.Contains(string(ctxRaw), "master-tok-1") || strings.Contains(string(ctxRaw), "apiToken"), ".pebble/context.json leaked apiToken:\n%s", string(ctxRaw))
	tok1 := h.GetOrIssueBotToken("alpha")
	tbFailIf(t, !strings.HasPrefix(tok1, ScopedTokenPrefix), "expected scoped bot token, got %q", tok1)
	ocRaw1, err := os.ReadFile(filepath.Join(st.Workspace, "opencode.json"))
	tbFailIf(t, err != nil || !strings.Contains(string(ocRaw1), tok1) || strings.Contains(string(ocRaw1), "master-tok-1"), "opencode.json must contain scoped bot token %q and never master token: err=%v\n%s", tok1, err, string(ocRaw1))
	h.SetAPIToken("master-tok-2")
	tok2 := h.GetOrIssueBotToken("alpha")
	tbFailIf(t, tok2 == "" || tok2 == tok1 || tok2 == "master-tok-2" || !strings.HasPrefix(tok2, ScopedTokenPrefix), "expected rotated scoped token, tok1=%q tok2=%q", tok1, tok2)
	if _, valid := h.LookupScopedToken(tok1); valid {
		t.Fatal("expected previous bot scoped token to be revoked after SetAPIToken")
	}
	ocRaw2, err := os.ReadFile(filepath.Join(st.Workspace, "opencode.json"))
	tbFailIf(t, err != nil || !strings.Contains(string(ocRaw2), tok2) || strings.Contains(string(ocRaw2), "master-tok-2"), "opencode.json after rotation must contain %q and never master-tok-2:\n%s", tok2, string(ocRaw2))
}
func TestCollectRecentDailyLogsBlocksSymlinkEscape(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	wsDir := filepath.Join(root, "workspaces")
	dailyDir := filepath.Join(wsDir, "alpha", "memory", "daily")
	tbMust(t, os.MkdirAll(dailyDir, 0o755))
	secretPath := filepath.Join(root, "bots.json")
	tbMust(t, os.WriteFile(secretPath, []byte(`{"apiToken":"super-secret-host-token"}`), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(dailyDir, "2026-12-01.md"), []byte("legit daily note"), 0o644))
	tbMust(t, os.Symlink(secretPath, filepath.Join(dailyDir, "2026-12-02.md")))
	store := tbVal(state.NewStore(filepath.Join(root, "state", "sessions.json")))(t)
	defer store.Close()
	cfg, reg := &config.HubConfig{ProjectRoot: root, SharedDir: filepath.Join(wsDir, "_shared"), StateFile: filepath.Join(root, "state", "sessions.json"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(wsDir, "alpha"), Harness: "fake"}}}, harness.NewRegistry()
	reg.Register(&envCaptureHarness{})
	h := New(cfg, store, nil, reg)
	defer h.Close()
	logs, latest := h.collectRecentDailyLogs("alpha", "")
	joined := strings.Join(logs, "\n")
	tbFailIf(t, !strings.Contains(joined, "legit daily note"), "expected regular daily note to be read, got %v", logs)
	tbFailIf(t, strings.Contains(joined, "super-secret-host-token"), "collectRecentDailyLogs leaked symlinked secret outside memory/: %s", joined)
	tbFailIf(t, latest != "2026-12-01", "latestDate = %q, want 2026-12-01 (symlinked date must not advance cursor)", latest)
}
func TestMemorySettingsNoEnvExfilAndDefaultModelsPreservesEnvRefs(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	initial := `{
  "defaultModel": "${HOST_DEF_MODEL}",
  "defaultModels": {"fake": "${HOST_FAKE_MODEL}"},
  "bots": [{"id": "alpha", "name": "Alpha", "harness": "fake"}]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(initial), 0o600))
	t.Setenv("HOST_SECRET_EXFIL", "leaked-host-env-secret")
	t.Setenv("HOST_DEF_MODEL", "model-default")
	t.Setenv("HOST_FAKE_MODEL", "model-fake")
	loaded, _ := tbVal2(config.Load(root, cfgPath))(t)
	store := tbVal(state.NewStore(filepath.Join(root, "state", "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&envCaptureHarness{})
	h := New(loaded, store, nil, reg)
	defer h.Close()
	exfilRef := "${HOST_SECRET_EXFIL}"
	tbMustf(t, h.SetMemoryConfig(MemoryConfigPatch{Dream: &MemoryDreamConfigPatch{Model: &exfilRef}, Embedding: &MemoryEmbedConfigPatch{Model: &exfilRef}}), "SetMemoryConfig failed: %v")
	redacted := h.MemoryConfig()
	tbFailIf(t, strings.Contains(redacted.Dream.Model, "leaked-host-env-secret") || strings.Contains(redacted.Embedding.Model, "leaked-host-env-secret"), "SetMemoryConfig expanded host env secret into readable config: %+v", redacted)
	tbFailNowIf(t, h.SetMemoryConfig(MemoryConfigPatch{Embedding: &MemoryEmbedConfigPatch{APIKey: &exfilRef}}) == nil, "expected SetMemoryConfig to reject ${VAR} env ref in Embedding.APIKey")
	tbMustf(t, h.SetDefaultModels("model-default", map[string]string{"fake": "model-fake"}), "SetDefaultModels failed: %v")
	if disk := tbVal(os.ReadFile(cfgPath))(t); !strings.Contains(string(disk), "${HOST_DEF_MODEL}") || !strings.Contains(string(disk), "${HOST_FAKE_MODEL}") {
		t.Fatalf("SetDefaultModels clobbered ${VAR} references on disk:\n%s", string(disk))
	}
}
func TestCaptureCheckpointAndRemoteStatusDoNotResurrectCancelledTask(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	repoDir := filepath.Join(root, "repo")
	tbMust(t, os.MkdirAll(repoDir, 0o755))
	if _, err := runGit(context.Background(), repoDir, nil, "init"); err != nil {
		t.Skipf("git not available: %v", err)
	}
	_, _ = runGit(context.Background(), repoDir, nil, "config", "user.name", "Test")
	_, _ = runGit(context.Background(), repoDir, nil, "config", "user.email", "test@local")
	tbMust(t, os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("v1\n"), 0o644))
	tbMust(t, tbDrop1(runGit(context.Background(), repoDir, nil, "add", "-A")))
	tbMust(t, tbDrop1(runGit(context.Background(), repoDir, nil, "commit", "--no-verify", "-m", "chore: init")))
	store, err := state.NewStore(filepath.Join(root, "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	cfg, reg := &config.HubConfig{ProjectRoot: root, SharedDir: filepath.Join(root, "workspaces", "_shared"), StateFile: filepath.Join(root, "sessions.json"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: repoDir, Harness: "fake"}}}, harness.NewRegistry()
	reg.Register(&envCaptureHarness{})
	h := New(cfg, store, nil, reg)
	defer h.Close()
	task, err := store.CreateBotTask(state.BotTask{BotID: "alpha", Kind: state.TaskKindWorker, Status: state.TaskStatusRunning, Workdir: repoDir, Isolation: state.TaskIsolationCurrent})
	tbMust(t, err)
	staleCopy := task
	staleCopy.Status = state.TaskStatusRunning
	cancelledTask := task
	cancelledTask.Status = state.TaskStatusCancelled
	cancelledTask.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	tbMust(t, store.UpdateBotTask(cancelledTask))
	tbMust(t, os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("v2\n"), 0o644))
	tbMustf(t, h.captureTaskCheckpoint(context.Background(), &staleCopy), "captureTaskCheckpoint failed: %v")
	after, ok, err := store.GetBotTask(task.ID)
	tbFailIf(t, err != nil || !ok, "GetBotTask failed: ok=%v err=%v", ok, err)
	tbFailIf(t, after.Status != state.TaskStatusCancelled, "captureTaskCheckpoint resurrected cancelled task to %q", after.Status)
	h.settleOrphanedRemoteTask(task.ID, "remote device offline")
	afterOrphan, _, _ := store.GetBotTask(task.ID)
	tbFailIf(t, afterOrphan.Status != state.TaskStatusCancelled, "settleOrphanedRemoteTask overwrote cancelled task to %q", afterOrphan.Status)
	activeTask := tbVal(store.CreateBotTask(state.BotTask{BotID: "alpha", Kind: state.TaskKindWorker, Status: state.TaskStatusRunning, DeviceID: "remote-1"}))(t)
	activeRun := &activeTaskRun{}
	h.tasksMu.Lock()
	h.taskStateLocked(activeTask.ID).run = activeRun
	h.tasksMu.Unlock()
	h.settleOrphanedRemoteTask(activeTask.ID, "remote device offline")
	h.tasksMu.Lock()
	h.clearTaskRunLocked(activeTask.ID, activeRun)
	h.tasksMu.Unlock()
	gotActive, _, _ := store.GetBotTask(activeTask.ID)
	tbFailIf(t, gotActive.Status != state.TaskStatusRunning, "settleOrphanedRemoteTask clobbered active running task to %q", gotActive.Status)
}
func TestRemoteTaskFollowUpPassesFreshScopedToken(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(root, "sessions.json")))(t)
	defer store.Close()
	cfg, reg := &config.HubConfig{ProjectRoot: root, SharedDir: filepath.Join(root, "workspaces", "_shared"), StateFile: filepath.Join(root, "sessions.json"), HTTP: config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "master-secret"}, Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(root, "workspaces", "alpha"), Harness: "fake"}}}, harness.NewRegistry()
	reg.Register(&envCaptureHarness{})
	h := New(cfg, store, nil, reg)
	defer h.Close()
	capH, nodeReg := &envCaptureHarness{}, harness.NewRegistry()
	nodeReg.Register(capH)
	var mu sync.Mutex
	var startTok, sendTok string
	var sawValidSendTok bool
	done1, done2 := make(chan struct{}), make(chan struct{})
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
			sendTok, sawValidSendTok = tok, valid
			mu.Unlock()
			emit(node.AgentEvent{TaskID: sendReq.TaskID, Type: node.AgentEventDone, Text: "turn2 ok", SessionID: "rs-1"})
			close(done2)
		}
	})
	defer wsSrv()
	task := tbVal(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "alpha", Kind: state.TaskKindWorker, DeviceID: "remote-mac", Prompt: "first turn", Delivery: state.TaskDeliverySilent}))(t, "SpawnTask failed: %v")
	tbMustf(t, tbDrop1(h.WaitTask(context.Background(), task.ID)), "WaitTask turn 1 failed: %v")
	<-done1
	mu.Lock()
	tok1 := startTok
	mu.Unlock()
	if _, stillValid := h.LookupScopedToken(tok1); stillValid {
		t.Fatal("expected Turn 1 scoped token to be revoked after Turn 1")
	}
	tbMustf(t, tbDrop1(h.SendToTask(context.Background(), task.ID, "second turn")), "SendToTask failed: %v")
	tbMustf(t, tbDrop1(h.WaitTask(context.Background(), task.ID)), "WaitTask turn 2 failed: %v")
	<-done2
	mu.Lock()
	tok2, valid2 := sendTok, sawValidSendTok
	mu.Unlock()
	tbFailIf(t, !valid2 || tok2 == "" || tok2 == tok1 || !strings.HasPrefix(tok2, ScopedTokenPrefix), "expected fresh valid Turn-2 scoped token != Turn-1 token: tok1=%q tok2=%q valid2=%v", tok1, tok2, valid2)
}
func newTestRemoteNodeWS(t *testing.T, reg *node.Registry, nodeID string, onFrame func(kind string, startReq *node.AgentStartRequest, sendReq *node.AgentSendRequest, emit func(node.AgentEvent))) func() {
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
	writeFrame(node.FrameHello, node.WSHelloPayload{ID: nodeID, Name: nodeID, OS: "darwin", Permissions: []string{node.PermAgent}, Harnesses: []node.NodeHarnessInfo{{Kind: "fake", Installed: true, AuthStatus: "ready"}}})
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
			emit := func(evt node.AgentEvent) { writeFrame(node.FrameAgentEvent, evt) }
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

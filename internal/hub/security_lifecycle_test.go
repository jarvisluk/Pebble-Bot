package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestWorkerTaskPassesNoPoolAndScopedToken(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	capH := &envCaptureHarness{}
	reg := harness.NewRegistry()
	reg.Register(capH)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "master-secret"},
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "fake"},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "alpha",
		Kind:     state.TaskKindWorker,
		Prompt:   "run isolated worker",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask failed: %v", err)
	}
	finished, err := h.WaitTask(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("WaitTask failed: %v", err)
	}
	if finished.Status != state.TaskStatusCompleted {
		t.Fatalf("status = %q, want completed (err=%q)", finished.Status, finished.Error)
	}

	capH.mu.Lock()
	opts := capH.lastOpts
	capH.mu.Unlock()

	if !opts.NoPool {
		t.Fatal("expected TaskKindWorker RunOptions.NoPool to be true")
	}
	tok := opts.ExtraEnv["PEBBLE_API_TOKEN"]
	if tok == "" || tok == "master-secret" || !strings.HasPrefix(tok, ScopedTokenPrefix) {
		t.Fatalf("expected ephemeral scoped token, got %q", tok)
	}
	if opts.MCPEnv["PEBBLE_API_TOKEN"] != tok {
		t.Fatalf("expected MCPEnv token %q to match ExtraEnv %q", opts.MCPEnv["PEBBLE_API_TOKEN"], tok)
	}
	if _, stillValid := h.LookupScopedToken(tok); stillValid {
		t.Fatal("expected ephemeral task token to be revoked after task completion")
	}
}

func TestSaveOutboundAttachmentWorkspaceContainment(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "alpha")
	if err := os.MkdirAll(filepath.Join(ws, "_remote"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".pebble"), 0o755); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(tmp, "host-secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("API_KEY=secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".pebble", "context.json"), []byte(`{"token":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "ok.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	remoteImg := filepath.Join(ws, "_remote", "shot.txt")
	if err := os.WriteFile(remoteImg, []byte("shot"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(ws, "escape-link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(ws, ".pebble", "context.json"), filepath.Join(ws, "pebble-link.txt")); err != nil {
		t.Fatal(err)
	}

	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	h := New(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: ws, Harness: "fake"}},
	}, store, nil, harness.NewRegistry())
	defer h.Close()

	blocked := []string{
		outsideFile,
		"../../host-secret.txt",
		"escape-link.txt",
		"pebble-link.txt",
		".env",
		".pebble/context.json",
		filepath.Join(ws, ".env"),
	}
	for _, p := range blocked {
		if _, err := h.SaveOutboundAttachment(ws, OutboundAttachment{Path: p}, false); !errors.Is(err, ErrWorkspacePathBlocked) {
			t.Fatalf("SaveOutboundAttachment(%q) err = %v, want ErrWorkspacePathBlocked", p, err)
		}
	}

	for _, allowed := range []string{"ok.txt", remoteImg} {
		att, err := h.SaveOutboundAttachment(ws, OutboundAttachment{Path: allowed}, false)
		if err != nil || att.ID == "" {
			t.Fatalf("SaveOutboundAttachment(%q) failed: att=%+v err=%v", allowed, att, err)
		}
	}
}

func TestWorkspaceSensitivePathsAndUTF8Truncation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "alpha")
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(ws, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("opencode.json", `{"mcp":{}}`)
	mustWrite(".agents/mcp_config.json", `{"mcp":{}}`)
	mustWrite(".agents/skills/demo/SKILL.md", "# Demo Skill\n")
	mustWrite(".pi/mcp.json", `{"mcp":{}}`)
	mustWrite(".ENV", "TOKEN=1")
	mustWrite(".PEBBLE/context.json", `{"token":"1"}`)
	mustWrite(".GIT/config", "[core]\n")
	if err := os.Symlink(filepath.Join(ws, "opencode.json"), filepath.Join(ws, "public-link.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(ws, ".agents", "mcp_config.json"), filepath.Join(ws, "agents-link.json")); err != nil {
		t.Fatal(err)
	}

	cjkUnit := string([]rune{0x4e2d, 0x6587})
	mustWrite("notes.txt", "a"+strings.Repeat(cjkUnit, 30))

	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	h := New(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: ws, Harness: "fake"}},
	}, store, nil, harness.NewRegistry())
	defer h.Close()

	blockedPaths := []string{
		"opencode.json",
		"OpenCode.JSON",
		".agents/mcp_config.json",
		".AGENTS/MCP_CONFIG.JSON",
		".pi/mcp.json",
		".ENV",
		".PEBBLE/context.json",
		".GIT/config",
		"public-link.json",
		"agents-link.json",
	}
	for _, rel := range blockedPaths {
		if _, _, _, err := h.ResolveWorkspacePath("alpha", rel); !errors.Is(err, ErrWorkspacePathBlocked) {
			t.Fatalf("ResolveWorkspacePath(%q) err = %v, want ErrWorkspacePathBlocked", rel, err)
		}
	}

	if _, _, _, err := h.ResolveWorkspacePath("alpha", ".agents/skills/demo/SKILL.md"); err != nil {
		t.Fatalf("expected .agents/skills/demo/SKILL.md to be allowed, got %v", err)
	}

	listing, err := h.ListWorkspaceFiles("alpha", "", true)
	if err != nil {
		t.Fatalf("ListWorkspaceFiles failed: %v", err)
	}
	for _, entry := range listing.Entries {
		switch strings.ToLower(entry.Name) {
		case "opencode.json", ".env", ".pebble", ".git", "public-link.json", "agents-link.json":
			t.Fatalf("sensitive entry %q leaked in workspace listing", entry.Name)
		}
	}

	fileRes, err := h.ReadWorkspaceFile("alpha", "notes.txt", 100)
	if err != nil {
		t.Fatalf("ReadWorkspaceFile failed: %v", err)
	}
	if fileRes.Kind != "text" || !fileRes.Truncated {
		t.Fatalf("expected truncated text file, got kind=%q truncated=%v", fileRes.Kind, fileRes.Truncated)
	}
	if !utf8.ValidString(fileRes.Content) {
		t.Fatal("truncated UTF-8 content is invalid UTF-8")
	}
}

type blockingLifecycleHarness struct {
	started chan string
	release chan struct{}
}

func (b *blockingLifecycleHarness) Kind() string                             { return "block" }
func (b *blockingLifecycleHarness) Label() string                            { return "Block" }
func (b *blockingLifecycleHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (b *blockingLifecycleHarness) Close()                                   {}
func (b *blockingLifecycleHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	select {
	case b.started <- opts.Bot.ID:
	default:
	}
	select {
	case <-ctx.Done():
		return &harness.TurnResult{BotID: opts.Bot.ID}, ctx.Err()
	case <-b.release:
		return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
	}
}

func TestHubCloseAndDeleteBotNoDeadlock(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	bh := &blockingLifecycleHarness{
		started: make(chan string, 8),
		release: make(chan struct{}),
	}
	reg := harness.NewRegistry()
	reg.Register(bh)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "block"},
			{ID: "beta", Name: "Beta", Workspace: filepath.Join(tmp, "workspaces", "beta"), Harness: "block"},
		},
	}
	h := New(cfg, store, nil, reg)

	send1Err := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "beta", "turn-1", SendOptions{})
		send1Err <- err
	}()
	select {
	case <-bh.started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for beta turn to start")
	}
	send2Err := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "beta", "turn-2-queued", SendOptions{})
		send2Err <- err
	}()
	time.Sleep(40 * time.Millisecond)

	delDone := make(chan error, 1)
	go func() {
		delDone <- h.DeleteBot("beta")
	}()
	select {
	case err := <-delDone:
		if err != nil {
			t.Fatalf("DeleteBot failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("DeleteBot deadlocked with active+queued turns")
	}
	select {
	case err := <-send2Err:
		if err == nil {
			t.Fatal("expected queued Send on deleted bot to fail")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued Send did not unblock on DeleteBot")
	}

	alphaSend1 := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "alpha", "turn-1", SendOptions{})
		alphaSend1 <- err
	}()
	select {
	case <-bh.started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for alpha turn to start")
	}
	alphaSend2 := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "alpha", "turn-2-queued", SendOptions{})
		alphaSend2 <- err
	}()
	qDone := make(chan error, 1)
	go func() {
		bot, _ := h.GetBot("alpha")
		_, err := h.AskQuestion(context.Background(), bot, harness.QuestionRequest{
			Title:  "Q",
			Fields: []harness.QuestionField{{Key: "ok", Title: "Continue?", Type: "text"}},
		})
		qDone <- err
	}()
	time.Sleep(50 * time.Millisecond)

	closeDone := make(chan struct{})
	go func() {
		h.Close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Hub.Close() deadlocked")
	}
	select {
	case <-qDone:
	case <-time.After(2 * time.Second):
		t.Fatal("AskQuestion did not unblock on Hub.Close()")
	}
	select {
	case err := <-alphaSend2:
		if !errors.Is(err, ErrHubClosed) {
			t.Fatalf("queued Send err = %v, want ErrHubClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued Send did not unblock on Hub.Close()")
	}

	if h.GoBackground(func() {}) {
		t.Fatal("expected GoBackground to return false after Close")
	}
	if _, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "alpha", Prompt: "x"}); !errors.Is(err, ErrHubClosed) {
		t.Fatalf("SpawnTask after Close err = %v, want ErrHubClosed", err)
	}
	if _, _, _, err := h.HandleInputAsync("alpha", "hi", SendOptions{}); !errors.Is(err, ErrHubClosed) {
		t.Fatalf("HandleInputAsync after Close err = %v, want ErrHubClosed", err)
	}
}

type cycleCollabHarness struct {
	hubMu sync.Mutex
	h     *Hub
	mode  string
	count atomic.Int32
}

func (c *cycleCollabHarness) Kind() string                             { return "collab" }
func (c *cycleCollabHarness) Label() string                            { return "Collab" }
func (c *cycleCollabHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (c *cycleCollabHarness) Close()                                   {}
func (c *cycleCollabHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	c.hubMu.Lock()
	h := c.h
	mode := c.mode
	c.hubMu.Unlock()

	switch mode {
	case "cycle2":
		if opts.Bot.ID == "a" {
			_, err := h.MessageBot(ctx, "a", "b", "ping", 0)
			if err != nil {
				return nil, err
			}
		} else if opts.Bot.ID == "b" {
			_, err := h.MessageBot(ctx, "b", "a", "pong", 0)
			if err != nil {
				return nil, err
			}
		}
	case "cycle3":
		next := map[string]string{"a": "b", "b": "c", "c": "a"}[opts.Bot.ID]
		if _, err := h.MessageBot(ctx, opts.Bot.ID, next, "hop", 0); err != nil {
			return nil, err
		}
	case "async_pingpong":
		c.count.Add(1)
		next := "b"
		if opts.Bot.ID == "b" {
			next = "a"
		}
		taskCtx := WithCallerTaskID(ctx, opts.ExtraEnv["PEBBLE_TASK_ID"])
		task, err := h.MessageBotAsync(taskCtx, opts.Bot.ID, next, "ping", 0)
		if err != nil {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "stopped: " + err.Error()}, nil
		}
		_, _ = h.WaitTask(ctx, task.ID)
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
}

func TestMessageBotCycleDetectionAndAsyncHopLimit(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ch := &cycleCollabHarness{mode: "cycle2"}
	reg := harness.NewRegistry()
	reg.Register(ch)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "a", Name: "A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "collab"},
			{ID: "b", Name: "B", Workspace: filepath.Join(tmp, "workspaces", "b"), Harness: "collab"},
			{ID: "c", Name: "C", Workspace: filepath.Join(tmp, "workspaces", "c"), Harness: "collab"},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	ch.hubMu.Lock()
	ch.h = h
	ch.hubMu.Unlock()

	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel2()
	if _, err := h.MessageBot(ctx2, "a", "b", "start", 0); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected AB-BA cycle error, got %v", err)
	}

	ch.hubMu.Lock()
	ch.mode = "cycle3"
	ch.hubMu.Unlock()
	ctx3, cancel3 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel3()
	if _, err := h.MessageBot(ctx3, "a", "b", "start3", 0); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected A->B->C->A cycle error, got %v", err)
	}

	ch.hubMu.Lock()
	ch.mode = "async_pingpong"
	ch.hubMu.Unlock()
	ch.count.Store(0)
	ctxA, cancelA := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelA()
	firstTask, err := h.MessageBotAsync(ctxA, "a", "b", "ping0", 0)
	if err != nil {
		t.Fatalf("MessageBotAsync initial failed: %v", err)
	}
	if _, err := h.WaitTask(ctxA, firstTask.ID); err != nil {
		t.Fatalf("WaitTask failed: %v", err)
	}
	if got := ch.count.Load(); got > MaxBotHopDepth {
		t.Fatalf("async ping-pong ran %d turns, exceeded MaxBotHopDepth=%d", got, MaxBotHopDepth)
	}
}

type atomicTaskHarness struct {
	running    atomic.Int32
	maxRunning atomic.Int32
	calls      atomic.Int32
	started    chan struct{}
	release    chan struct{}
}

func (a *atomicTaskHarness) Kind() string                             { return "atomtask" }
func (a *atomicTaskHarness) Label() string                            { return "AtomTask" }
func (a *atomicTaskHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (a *atomicTaskHarness) Close()                                   {}
func (a *atomicTaskHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	a.calls.Add(1)
	cur := a.running.Add(1)
	for {
		prev := a.maxRunning.Load()
		if cur <= prev || a.maxRunning.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer a.running.Add(-1)

	if a.started != nil {
		select {
		case a.started <- struct{}{}:
		default:
		}
	}
	if a.release != nil {
		select {
		case <-ctx.Done():
			return &harness.TurnResult{BotID: opts.Bot.ID}, ctx.Err()
		case <-a.release:
		}
	} else {
		time.Sleep(40 * time.Millisecond)
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok", SessionID: "ses_1"}, nil
}

func TestSendToTaskAtomicAndCancelStateTransitions(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ah := &atomicTaskHarness{}
	reg := harness.NewRegistry()
	reg.Register(ah)

	h := New(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "atomtask"}},
	}, store, nil, reg)
	defer h.Close()

	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "initial",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = h.SendToTask(context.Background(), task.ID, "followup")
		}()
	}
	wg.Wait()
	if _, err := h.WaitTask(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	if ah.maxRunning.Load() > 1 {
		t.Fatalf("SendToTask allowed %d concurrent runs on the same task", ah.maxRunning.Load())
	}

	bh := &atomicTaskHarness{
		started: make(chan struct{}, 2),
		release: make(chan struct{}),
	}
	reg.Register(&namedWrapHarness{kind: "blockdep", inner: bh})
	if _, err := h.UpdateBot("ops", BotUpdate{Harness: strPtr("blockdep")}); err != nil {
		t.Fatal(err)
	}
	depTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "dep-blocking",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-bh.started:
	case <-time.After(2 * time.Second):
		t.Fatal("depTask did not start")
	}

	onFinCh := make(chan state.BotTask, 2)
	child, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:      "ops",
		Prompt:     "waits on dep",
		DependsOn:  []string{depTask.ID},
		Delivery:   state.TaskDeliverySilent,
		OnFinished: func(bt state.BotTask) { onFinCh <- bt },
	})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)

	if _, err := h.CancelTask(child.ID); err != nil {
		t.Fatalf("CancelTask(child) failed: %v", err)
	}
	select {
	case fin := <-onFinCh:
		if fin.Status != state.TaskStatusCancelled {
			t.Fatalf("OnFinished status = %q, want cancelled", fin.Status)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OnFinished was not invoked on pre-start cancellation")
	}

	close(bh.release)
	_, _ = h.WaitTask(context.Background(), depTask.ID)
	gotChild, err := h.GetTask(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotChild.Status != state.TaskStatusCancelled {
		t.Fatalf("cancelled child resurrected to status %q", gotChild.Status)
	}
}

type namedWrapHarness struct {
	kind  string
	inner harness.Harness
}

func (n *namedWrapHarness) Kind() string                             { return n.kind }
func (n *namedWrapHarness) Label() string                            { return n.kind }
func (n *namedWrapHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (n *namedWrapHarness) Close()                                   {}
func (n *namedWrapHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return n.inner.RunTurn(ctx, opts)
}

func strPtr(s string) *string { return &s }

func TestPortableSyncClusterConfigLockedAndRoutineSSERedaction(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{
  "bots": [{"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "fake"}],
  "sync": {"priority": 10, "peers": [{"id": "peer-1", "label": "Peer 1", "url": "http://peer1.local:3789", "priority": 20}]}
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&envCaptureHarness{})

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		ConfigPath:     cfgPath,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DefaultHarness: "fake",
		Bots:           []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "fake"}},
		Sync: &config.SyncConfig{
			Priority: 10,
			Peers:    []config.SyncPeerConfig{{ID: "peer-1", Label: "Peer 1", URL: "http://peer1.local:3789", Priority: 20}},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	if _, err := h.CreateRoutine("alpha", config.ScheduleConfig{
		ID:             "deploy",
		Name:           "Deploy",
		Prompt:         "deploy",
		WebhookTrigger: true,
		WebhookSecret:  "super-secret-hook-value",
	}); err != nil {
		t.Fatalf("CreateRoutine failed: %v", err)
	}
	sawRoutineEvt := false
	deadline := time.After(2 * time.Second)
	for !sawRoutineEvt {
		select {
		case evt := <-subCh:
			if evt.Type == "routine_updated" {
				sawRoutineEvt = true
				m, _ := evt.Payload.(map[string]any)
				if r, ok := m["routine"].(config.ScheduleConfig); ok {
					if r.WebhookSecret != "" {
						t.Fatalf("routine_updated leaked WebhookSecret: %q", r.WebhookSecret)
					}
				}
				if set, _ := m["webhookSecretSet"].(bool); !set {
					t.Fatalf("expected webhookSecretSet=true in routine_updated payload, got %+v", m)
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for routine_updated event")
		}
	}

	changed, added, _, cfgSnap, err := h.ApplyPortableBundle(config.PortableBundle{
		Version: 1,
		Bots: []config.PortableBotConfig{
			{ID: "alpha", Name: "Alpha Updated"},
			{ID: "gamma", Name: "Gamma"},
		},
	})
	if err != nil || !changed || len(added) != 1 || added[0] != "gamma" || cfgSnap == nil {
		t.Fatalf("ApplyPortableBundle failed: changed=%v added=%v snap=%v err=%v", changed, added, cfgSnap, err)
	}
	if _, ok := h.GetBot("gamma"); !ok {
		t.Fatal("expected ApplyPortableBundle to start lane for added bot gamma")
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			_ = h.ExportPortableBundle("self")
			_, _, _, _ = h.ClusterSyncSnapshot()
		}
	}()
	go func() {
		defer wg.Done()
		if err := h.ReorderClusterHosts("self", []string{"peer-1", "self"}); err != nil {
			t.Errorf("ReorderClusterHosts failed: %v", err)
		}
	}()
	wg.Wait()

	prio, peers, _, _ := h.ClusterSyncSnapshot()
	if prio != 20 || len(peers) != 1 || peers[0].Priority != 10 {
		t.Fatalf("unexpected cluster priorities after reorder: self=%d peers=%+v", prio, peers)
	}
	if err := h.RemoveClusterHost("peer-1"); err != nil {
		t.Fatalf("RemoveClusterHost failed: %v", err)
	}
	_, peers, _, _ = h.ClusterSyncSnapshot()
	if len(peers) != 0 {
		t.Fatalf("expected peer-1 removed, got %+v", peers)
	}
}

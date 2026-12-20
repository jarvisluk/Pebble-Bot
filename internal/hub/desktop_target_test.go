package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestHubForDesktop(t *testing.T) *Hub {
	t.Helper()
	tmp := t.TempDir()
	store, msgStore, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t), harness.NewRegistry()
	reg.Register(&fakeHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: filepath.Join(tmp, "workspaces", "assistant"), Harness: "fake"}}}
	h := New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	return h
}
func startFakeNodePoll(t *testing.T, h *Hub, id, name string, perms []string) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	go func() {
		close(ready)
		_, _ = h.Nodes().Poll(ctx, node.PollRequest{ID: id, Name: name, OS: "darwin", Arch: "arm64", Permissions: perms}, 2*time.Second)
	}()
	<-ready
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		for _, n := range h.Nodes().List() {
			if n.ID == id && n.Connected {
				return cancel
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("node %s did not connect in time", id)
	return cancel
}
func TestActiveDesktopTargetLifecycle(t *testing.T) {
	t.Parallel()
	h := newTestHubForDesktop(t)
	cancelFilesOnly := startFakeNodePoll(t, h, "macbook-ro", "MacBook RO", []string{node.PermFiles, node.PermExec})
	defer cancelFilesOnly()
	wantSelfTarget := "host:" + h.HostID()
	if got := h.ActiveDesktopTarget(); got.Target != wantSelfTarget || got.Temporary {
		t.Fatalf("expected default self target %s, got %+v", wantSelfTarget, got)
	}
	tbFailIf(t, tbDrop1(h.SetActiveDesktopTarget("macbook-ro", time.Minute)) == nil, "expected error switching to node without desktop permission")
	cancelMB := startFakeNodePoll(t, h, "macbook", "MacBook Pro", []string{node.PermFiles, node.PermExec, node.PermDesktop})
	defer cancelMB()
	snap := tbVal(h.SetActiveDesktopTarget("macbook", 120*time.Millisecond))(t, "SetActiveDesktopTarget(macbook) error: %v")
	tbFailIf(t, snap.Target != "macbook" || !snap.Temporary || snap.Name != "MacBook Pro" || snap.ExpiresAt == "", "unexpected active target snapshot: %+v", snap)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if h.ActiveDesktopTarget().Target == wantSelfTarget {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := h.ActiveDesktopTarget(); got.Target != wantSelfTarget || got.Temporary {
		t.Fatalf("expected fallback to %s after TTL, got %+v", wantSelfTarget, got)
	}
	tbMustf(t, tbDrop1(h.SetActiveDesktopTarget("macbook", time.Minute)), "SetActiveDesktopTarget(macbook) error: %v")
	cancelMB()
	h.Nodes().Disconnect("macbook")
	if got := h.ActiveDesktopTarget(); got.Target != wantSelfTarget || got.Temporary {
		t.Fatalf("expected fallback to %s after disconnect, got %+v", wantSelfTarget, got)
	}
}

type desktopTestHarness struct {
	mu              sync.Mutex
	prompts         []string
	envs            []map[string]string
	delay           time.Duration
	active, maxConc atomic.Int32
	enterCh, holdCh chan struct{}
}

func (f *desktopTestHarness) Kind() string                             { return "desktest" }
func (f *desktopTestHarness) Label() string                            { return "DeskTest" }
func (f *desktopTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *desktopTestHarness) Close()                                   {}
func (f *desktopTestHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	cur := f.active.Add(1)
	for {
		if prev := f.maxConc.Load(); cur <= prev || f.maxConc.CompareAndSwap(prev, cur) {
			break
		}
	}
	f.mu.Lock()
	f.prompts = append(f.prompts, opts.Prompt)
	cp := make(map[string]string, len(opts.ExtraEnv))
	for k, v := range opts.ExtraEnv {
		cp[k] = v
	}
	f.envs = append(f.envs, cp)
	f.mu.Unlock()
	tbIf(f.enterCh != nil, func() { f.enterCh <- struct{}{} })
	tbIf(f.holdCh != nil, func() { <-f.holdCh })
	tbIf(f.delay > 0, func() { time.Sleep(f.delay) })
	f.active.Add(-1)
	return &harness.TurnResult{Text: "ok"}, nil
}
func TestPerBotDesktopBindingOfflineProtectionAndConcurrency(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	dh, reg := &desktopTestHarness{delay: 60 * time.Millisecond, enterCh: make(chan struct{}, 4), holdCh: make(chan struct{})}, harness.NewRegistry()
	reg.Register(dh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), DesktopHarness: "desktest", DesktopModel: "desk-fast", Bots: []config.BotConfig{{ID: "bot-a", Name: "Bot A", Workspace: filepath.Join(tmp, "workspaces", "bot-a"), Harness: "desktest", DesktopTarget: "node-a"}, {ID: "bot-b", Name: "Bot B", Workspace: filepath.Join(tmp, "workspaces", "bot-b"), Harness: "desktest", DesktopTarget: "node-b"}}}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()
	if _, err := h.ResolveBotDesktopTarget("bot-a", ""); !errors.Is(err, ErrBoundDesktopOffline) {
		t.Fatalf("expected ErrBoundDesktopOffline for offline bound node, got %v", err)
	}
	if _, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "bot-a", Goal: "open app"}); !errors.Is(err, ErrBoundDesktopOffline) {
		t.Fatalf("expected RunDesktopTask to fail with ErrBoundDesktopOffline, got %v", err)
	}
	cancelA := startFakeNodePoll(t, h, "node-a", "Node A", []string{node.PermDesktop})
	defer cancelA()
	cancelB := startFakeNodePoll(t, h, "node-b", "Node B", []string{node.PermDesktop})
	defer cancelB()
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "bot-a", Goal: "task A"})
		errs <- err
	}()
	go func() {
		defer wg.Done()
		_, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "bot-b", Goal: "task B"})
		errs <- err
	}()
	enteredBoth := true
	for i := 0; i < 2; i++ {
		select {
		case <-dh.enterCh:
		case <-time.After(5 * time.Second):
			enteredBoth = false
		}
	}
	close(dh.holdCh)
	wg.Wait()
	close(errs)
	for e := range errs {
		tbFailIf(t, e != nil, "concurrent RunDesktopTask failed: %v", e)
	}
	tbFailNowIf(t, !enteredBoth, "expected bot-a and bot-b on different bound nodes to enter desktop turns concurrently")
	tbLazyF(t, dh.maxConc.Load() < 2, "expected bot-a and bot-b on different bound nodes to run concurrently, maxConc=%d", func() []any { return []any{dh.maxConc.Load()} })
	doneFirst := make(chan error, 1)
	go func() {
		_, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "bot-a", Goal: "hold"})
		doneFirst <- err
	}()
	time.Sleep(15 * time.Millisecond)
	if _, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "bot-a", Goal: "collide"}); !errors.Is(err, ErrDesktopTaskBusy) {
		t.Fatalf("expected ErrDesktopTaskBusy on same bound target, got %v", err)
	}
	tbMust(t, <-doneFirst)
}
func TestPerBotBrowserEnvIsolation(t *testing.T) {
	t.Parallel()
	h := newTestHubForDesktop(t)
	envAuto := h.botBrowserEnv(config.BotConfig{ID: "alpha"})
	tbFailIf(t, envAuto["AGENT_BROWSER_SESSION"] != "bot-alpha", "expected AGENT_BROWSER_SESSION=bot-alpha, got %+v", envAuto)
	if _, hasProf := envAuto["AGENT_BROWSER_PROFILE"]; hasProf {
		t.Fatalf("did not expect AGENT_BROWSER_PROFILE in auto mode: %+v", envAuto)
	}
	envIso := h.botBrowserEnv(config.BotConfig{ID: "beta", BrowserMode: "isolated"})
	tbFailIf(t, envIso["AGENT_BROWSER_SESSION"] != "bot-beta", "expected AGENT_BROWSER_SESSION=bot-beta, got %+v", envIso)
	wantProf := h.BrowserProfileDir("beta")
	tbFailIf(t, envIso["AGENT_BROWSER_PROFILE"] != wantProf, "expected AGENT_BROWSER_PROFILE=%q, got %q", wantProf, envIso["AGENT_BROWSER_PROFILE"])
	envCustom := h.botBrowserEnv(config.BotConfig{ID: "gamma", BrowserMode: "isolated", Env: map[string]string{"AGENT_BROWSER_SESSION": "custom-sess", "AGENT_BROWSER_PROFILE": "/tmp/custom-prof"}})
	if _, exists := envCustom["AGENT_BROWSER_SESSION"]; exists {
		t.Fatalf("expected explicit AGENT_BROWSER_SESSION override to prevent extraEnv overwrite, got %+v", envCustom)
	}
	if _, exists := envCustom["AGENT_BROWSER_PROFILE"]; exists {
		t.Fatalf("expected explicit AGENT_BROWSER_PROFILE override to prevent extraEnv overwrite, got %+v", envCustom)
	}
}
func TestLegacyLinuxNodeRejectsVirtualSlotWithoutFallback(t *testing.T) {
	t.Parallel()
	h := newTestHubForDesktop(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _ = h.Nodes().Poll(ctx, node.PollRequest{ID: "legacy-linux", Name: "Legacy Linux", OS: "linux", Arch: "amd64", Permissions: []string{node.PermDesktop}}, 2*time.Second)
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if n, ok := h.Nodes().Get("legacy-linux"); ok && n.Connected {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := h.SetActiveDesktopTarget("legacy-linux:virtual:assistant", time.Minute); !errors.Is(err, ErrNodeUpgradeRequired) {
		t.Fatalf("expected ErrNodeUpgradeRequired on SetActiveDesktopTarget, got %v", err)
	}
	if _, err := h.ResolveBotDesktopTarget("assistant", "legacy-linux:virtual:assistant"); !errors.Is(err, ErrNodeUpgradeRequired) {
		t.Fatalf("expected ErrNodeUpgradeRequired on ResolveBotDesktopTarget, got %v", err)
	}
}

func TestMeshPeerDesktopTargetRoutingAndPermissions(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	dh, reg := &desktopTestHarness{}, harness.NewRegistry()
	reg.Register(dh)
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		MessagesDir:    filepath.Join(tmp, "messages"),
		DesktopHarness: "desktest",
		DesktopModel:   "desk-fast",
		Bots: []config.BotConfig{
			{ID: "mesh-bot", Name: "Mesh Bot", Workspace: filepath.Join(tmp, "workspaces", "mesh-bot"), Harness: "desktest", DesktopTarget: "host:peer-mbp"},
		},
	}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()

	// Ensure legacy pebble node registry is completely empty.
	if got := h.Nodes().List(); len(got) != 0 {
		t.Fatalf("expected empty legacy node list, got %d nodes", len(got))
	}

	boolPtr := func(b bool) *bool { return &b }

	// 1. Online Mesh peer with allowPeerView=true and allowPeerControl=true succeeds.
	h.SetDeviceMeshCapability("peer-mbp", execplane.PeerCapability{
		PeerID:           "peer-mbp",
		Name:             "Workstation Pro",
		Online:           true,
		PriorityTier:     protocol.PeerPriorityStandard,
		HasDesktop:       true,
		AllowPeerView:    boolPtr(true),
		AllowPeerControl: boolPtr(true),
	})
	for _, query := range []string{"", "host:peer-mbp", "peer-mbp", "workstation pro"} {
		resolved, err := h.ResolveBotDesktopTarget("mesh-bot", query)
		if err != nil {
			t.Fatalf("ResolveBotDesktopTarget(%q) unexpected error: %v", query, err)
		}
		if resolved != "host:peer-mbp" {
			t.Fatalf("ResolveBotDesktopTarget(%q) = %q, want host:peer-mbp", query, resolved)
		}
	}
	if _, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "mesh-bot", Goal: "open app on mesh peer"}); err != nil {
		t.Fatalf("RunDesktopTask against online permitted mesh peer failed: %v", err)
	}
	snap, err := h.SetActiveDesktopTarget("host:peer-mbp", time.Minute)
	if err != nil {
		t.Fatalf("SetActiveDesktopTarget(host:peer-mbp) failed: %v", err)
	}
	if snap.Target != "host:peer-mbp" || !snap.Temporary || snap.Name != "Workstation Pro" {
		t.Fatalf("unexpected active target snapshot: %+v", snap)
	}
	if got := h.ActiveDesktopTarget(); got.Target != "host:peer-mbp" {
		t.Fatalf("ActiveDesktopTarget() = %+v, want host:peer-mbp", got)
	}

	// 2. Clean rejection when allowPeerControl=false.
	h.SetDeviceMeshCapability("peer-ro", execplane.PeerCapability{
		PeerID:           "peer-ro",
		Name:             "ReadOnly Peer",
		Online:           true,
		PriorityTier:     protocol.PeerPriorityStandard,
		HasDesktop:       false,
		AllowPeerView:    boolPtr(true),
		AllowPeerControl: boolPtr(false),
	})
	if _, err := h.ResolveBotDesktopTarget("mesh-bot", "host:peer-ro"); !errors.Is(err, ErrBoundDesktopOffline) {
		t.Fatalf("expected ErrBoundDesktopOffline for allowPeerControl=false, got %v", err)
	} else if !strings.Contains(err.Error(), "allowPeerControl") || strings.Contains(err.Error(), "pebble node list") {
		t.Fatalf("expected Mesh-aware allowPeerControl error, got %v", err)
	}

	// 3. Clean rejection when allowPeerView=false.
	h.SetDeviceMeshCapability("peer-noview", execplane.PeerCapability{
		PeerID:           "peer-noview",
		Name:             "NoView Peer",
		Online:           true,
		PriorityTier:     protocol.PeerPriorityStandard,
		HasDesktop:       false,
		AllowPeerView:    boolPtr(false),
		AllowPeerControl: boolPtr(false),
	})
	if _, err := h.ResolveBotDesktopTarget("mesh-bot", "host:peer-noview"); !errors.Is(err, ErrBoundDesktopOffline) {
		t.Fatalf("expected ErrBoundDesktopOffline for allowPeerView=false, got %v", err)
	} else if !strings.Contains(err.Error(), "allowPeerView") {
		t.Fatalf("expected Mesh-aware allowPeerView error, got %v", err)
	}

	// 4. Clean rejection when Mesh peer is offline.
	h.SetDeviceMeshCapability("peer-offline", execplane.PeerCapability{
		PeerID:           "peer-offline",
		Name:             "Offline Peer",
		Online:           false,
		PriorityTier:     protocol.PeerPriorityStandard,
		HasDesktop:       true,
		AllowPeerView:    boolPtr(true),
		AllowPeerControl: boolPtr(true),
	})
	if _, err := h.RunDesktopTask(context.Background(), DesktopTaskRequest{BotID: "mesh-bot", Target: "host:peer-offline", Goal: "should fail"}); !errors.Is(err, ErrBoundDesktopOffline) {
		t.Fatalf("expected ErrBoundDesktopOffline for offline mesh peer, got %v", err)
	} else if !strings.Contains(err.Error(), "offline") || strings.Contains(err.Error(), "pebble node list") {
		t.Fatalf("expected Mesh-aware offline error, got %v", err)
	}

	// 5. Clean rejection when priorityTier is client_only.
	h.SetDeviceMeshCapability("peer-client", execplane.PeerCapability{
		PeerID:           "peer-client",
		Name:             "Phone Client",
		Online:           true,
		PriorityTier:     protocol.PeerPriorityClientOnly,
		HasDesktop:       false,
		AllowPeerView:    boolPtr(true),
		AllowPeerControl: boolPtr(true),
	})
	if _, err := h.ResolveBotDesktopTarget("mesh-bot", "host:peer-client"); !errors.Is(err, ErrBoundDesktopOffline) {
		t.Fatalf("expected ErrBoundDesktopOffline for client_only mesh peer, got %v", err)
	} else if !strings.Contains(err.Error(), protocol.PeerPriorityClientOnly) {
		t.Fatalf("expected Mesh-aware client_only error, got %v", err)
	}
}

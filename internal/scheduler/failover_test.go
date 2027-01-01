package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeSchedHarness struct{}

func (f *fakeSchedHarness) Kind() string                             { return "fake" }
func (f *fakeSchedHarness) Label() string                            { return "Fake" }
func (f *fakeSchedHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *fakeSchedHarness) Close()                                   {}
func (f *fakeSchedHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_sched", Text: "ok"}, nil
}
func newTestFailoverHub(t *testing.T, role string, timeoutSec int, mutators ...func(*config.HubConfig)) *hub.Hub {
	t.Helper()
	tmp := t.TempDir()
	store, msgStore, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t), harness.NewRegistry()
	reg.Register(&fakeSchedHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Sync: &config.SyncConfig{Role: role, FailoverTimeoutSec: timeoutSec}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "fake"}}}
	for _, fn := range mutators {
		if fn != nil {
			fn(cfg)
		}
	}
	h := hub.New(cfg, store, msgStore, reg)
	h.SignalClusterReconciled()
	t.Cleanup(func() { h.Close() })
	return h
}
func TestStandbyFailoverPolicyAndSlotDedupe(t *testing.T) {
	t.Parallel()
	h := newTestFailoverHub(t, "standby", 60)
	s, now := New(h), time.Date(2026, 11, 24, 2, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	primaryAlive := true
	s.SetPrimaryProbe(func(context.Context) bool { return primaryAlive })
	autoSched, primaryOnlySched := config.ScheduleConfig{ID: "check", Name: "Health Check", EveryMinutes: 5, Prompt: "check", FailoverPolicy: config.RoutineFailoverAuto}, config.ScheduleConfig{ID: "billing", Name: "Billing Report", EveryMinutes: 5, Prompt: "report", FailoverPolicy: config.RoutineFailoverPrimaryOnly}
	run, err := s.execute(context.Background(), "ops", autoSched, "schedule", "")
	tbFailIf(t, err != nil || run != nil, "expected skip when primary alive, got run=%+v err=%v", run, err)
	primaryAlive = false
	now = now.Add(30 * time.Second)
	run, err = s.execute(context.Background(), "ops", autoSched, "schedule", "")
	tbFailIf(t, err != nil || run != nil, "expected wait on first unreachable probe, got run=%+v err=%v", run, err)
	now = now.Add(35 * time.Second)
	run, err = s.execute(context.Background(), "ops", autoSched, "schedule", "")
	tbFailIf(t, err != nil || run != nil, "expected wait before failover timeout (35s < 60s), got run=%+v err=%v", run, err)
	now = now.Add(30 * time.Second)
	run, err = s.execute(context.Background(), "ops", primaryOnlySched, "schedule", "")
	tbFailIf(t, err != nil || run != nil, "expected primary_only skipped on standby, got run=%+v err=%v", run, err)
	run, err = s.execute(context.Background(), "ops", autoSched, "schedule", "")
	tbFailIf(t, err != nil || run == nil || run.SlotKey == "", "expected standby to take over auto routine with slotKey, got run=%+v err=%v", run, err)
	run2, err := s.execute(context.Background(), "ops", autoSched, "schedule", "")
	tbFailIf(t, err != nil || run2 != nil, "expected duplicate slot skipped, got run=%+v err=%v", run2, err)
}
func TestThreeNodePriorityLadderFailover(t *testing.T) {
	t.Parallel()
	h := newTestFailoverHub(t, "standby", 60, func(cfg *config.HubConfig) {
		cfg.Sync.Priority = 30
		cfg.Sync.Peers = []config.SyncPeerConfig{{ID: "mac-mini", URL: "http://p10", Priority: 10}, {ID: "macbook", URL: "http://p20", Priority: 20}}
	})
	s, now := New(h), time.Date(2026, 11, 24, 3, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	alive := map[string]bool{"http://p10": false, "http://p20": true}
	s.SetPeerProbe(func(_ context.Context, peerURL string) bool { return alive[peerURL] })
	sched := config.ScheduleConfig{ID: "sync-check", Name: "Sync Check", EveryMinutes: 5, Prompt: "check", FailoverPolicy: config.RoutineFailoverAuto}
	run, err := s.executeWithSlot(context.Background(), "ops", sched, "schedule", "", now)
	tbFailIf(t, err != nil || run != nil, "expected P30 to defer to P20, got run=%+v err=%v", run, err)
	alive["http://p20"] = false
	_, _ = s.executeWithSlot(context.Background(), "ops", sched, "schedule", "", now)
	now = now.Add(65 * time.Second)
	run, err = s.executeWithSlot(context.Background(), "ops", sched, "schedule", "", now)
	tbFailIf(t, err != nil || run == nil, "expected P30 to take over when P10 and P20 are down, got run=%+v err=%v", run, err)
}
func TestStandbyTransientBlipImmunityAndDailyFailoverViaHeartbeat(t *testing.T) {
	t.Parallel()
	h := newTestFailoverHub(t, "standby", 90)
	s := New(h)
	var clockMu sync.Mutex
	curTime := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	setTime := func(ts time.Time) {
		clockMu.Lock()
		curTime = ts
		clockMu.Unlock()
	}
	var primaryAlive atomic.Bool
	primaryAlive.Store(true)
	var probeCalls atomic.Int32
	s.SetPrimaryProbe(func(context.Context) bool {
		probeCalls.Add(1)
		return primaryAlive.Load()
	})
	s.probeMu.Lock()
	s.probeInterval = 10 * time.Millisecond
	s.probeMu.Unlock()
	dailySched := config.ScheduleConfig{ID: "daily-brief", Name: "Daily Brief", DailyAt: "09:00", Prompt: "brief", FailoverPolicy: config.RoutineFailoverAuto}
	run, err := s.executeWithSlotKind(context.Background(), "ops", dailySched, "schedule", "", curTime, "daily")
	tbFailIf(t, err != nil || run != nil, "expected skip while primary alive, got run=%+v err=%v", run, err)
	setTime(curTime.Add(9 * time.Hour))
	primaryAlive.Store(false)
	run, err = s.executeWithSlotKind(context.Background(), "ops", dailySched, "schedule", "", curTime, "daily")
	tbFailIf(t, err != nil || run != nil, "single transient probe blip must not trigger instant duplicate run: run=%+v err=%v", run, err)
	primaryAlive.Store(true)
	s.probeHigherPeersOnce(context.Background())
	setTime(curTime.Add(2 * time.Hour))
	primaryAlive.Store(false)
	run, err = s.executeWithSlotKind(context.Background(), "ops", dailySched, "schedule", "", curTime, "daily")
	tbFailIf(t, err != nil || run != nil, "expected cleared firstUnreachableAt to prevent instant fire on new blip: run=%+v err=%v", run, err)
	primaryAlive.Store(true)
	s.probeHigherPeersOnce(context.Background())
	setTime(time.Date(2026, 11, 25, 2, 0, 0, 0, time.UTC))
	primaryAlive.Store(false)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	beforeProbes := probeCalls.Load()
	s.Start(ctx)
	deadline := time.Now().Add(2 * time.Second)
	for probeCalls.Load() <= beforeProbes && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	tbFailNowIf(t, probeCalls.Load() <= beforeProbes, "expected background heartbeat loop to probe higher-priority peer")
	setTime(time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC))
	run, err = s.executeWithSlotKind(context.Background(), "ops", dailySched, "schedule", "", curTime, "daily")
	tbFailIf(t, err != nil || run == nil, "expected daily routine failover to succeed after heartbeat detected downtime, got run=%+v err=%v", run, err)
}
func TestConcurrentPeerProbeNotStarvedByBlackholedHigherPeer(t *testing.T) {
	t.Parallel()
	h := newTestFailoverHub(t, "standby", 60, func(cfg *config.HubConfig) {
		cfg.Sync.Priority = 30
		cfg.Sync.Peers = []config.SyncPeerConfig{{ID: "p10-blackhole", URL: "http://p10", Priority: 10}, {ID: "p20-healthy", URL: "http://p20", Priority: 20}}
	})
	s := New(h)
	s.SetPeerProbe(func(ctx context.Context, peerURL string) bool {
		if peerURL == "http://p10" {
			select {
			case <-time.After(150 * time.Millisecond):
				return false
			case <-ctx.Done():
				return false
			}
		}
		return true
	})
	anyAlive, _, hasTargets := s.probeHigherPeersOnce(context.Background())
	tbFailIf(t, !hasTargets || !anyAlive, "expected P20 healthy probe to succeed concurrently with blackholed P10, got anyAlive=%v hasTargets=%v", anyAlive, hasTargets)
}
func TestEveryMinutesDoesNotSuppressDailyAtAndCancelledRunDoesNotPoisonSlotKey(t *testing.T) {
	t.Parallel()
	fh := &fakeRoutineHarness{reply: "ok", blockCh: make(chan struct{}), started: make(chan struct{})}
	h, store := newTestSchedulerHub(t, fh)
	s, wall := New(h), time.Now().In(time.Local)
	now := time.Date(wall.Year(), wall.Month(), wall.Day(), 8, 30, 0, 0, time.Local)
	s.nowFn = func() time.Time { return now }
	combined := config.ScheduleConfig{ID: "combo", Name: "Combo Routine", EveryMinutes: 30, DailyAt: "09:00", Prompt: "check"}
	close(fh.blockCh)
	fh.blockCh = nil
	tbMustf(t, tbDrop1(s.executeWithSlotKind(context.Background(), "ops", combined, "schedule", "", now, "interval")), "interval run failed: %v")
	today := wall.Format("2006-01-02")
	tbFailNowIf(t, store.HasDailyRunOnDate("ops", "combo", today), "interval run must NOT cause HasDailyRunOnDate to suppress DailyAt")
	dailyAt := time.Date(wall.Year(), wall.Month(), wall.Day(), 9, 0, 0, 0, time.Local)
	tbMustf(t, tbDrop1(s.executeWithSlotKind(context.Background(), "ops", combined, "schedule", "", dailyAt, "daily")), "daily run failed: %v")
	tbFailNowIf(t, !store.HasDailyRunOnDate("ops", "combo", today), "expected HasDailyRunOnDate=true after daily run")
	fh.mu.Lock()
	fh.blockCh, fh.started = make(chan struct{}), make(chan struct{})
	fh.mu.Unlock()
	cancelCtx, cancel := context.WithCancel(context.Background())
	slotAt := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	slotKey, errCh := buildRoutineSlotKey("ops", "combo", combined, slotAt, "interval"), make(chan error, 1)
	go func() {
		_, err := s.executeWithSlotKind(cancelCtx, "ops", combined, "schedule", "", slotAt, "interval")
		errCh <- err
	}()
	<-fh.started
	cancel()
	tbFailNowIf(t, <-errCh == nil, "expected cancelled run to return error")
	tbFailIf(t, store.HasRoutineSlotKey(slotKey), "cancelled run must NOT poison slot_key %q", slotKey)
	var stepMu sync.Mutex
	base := time.Date(2026, 11, 25, 11, 0, 0, 0, time.UTC)
	target, calls := base.Add(40*time.Millisecond), 0
	mockNow := func() time.Time {
		stepMu.Lock()
		defer stepMu.Unlock()
		calls++
		switch calls {
		case 1:
			return base
		case 2:
			return base.Add(-20 * time.Millisecond)
		case 3:
			return base.Add(10 * time.Millisecond)
		default:
			return target.Add(5 * time.Millisecond)
		}
	}
	firedAt, ok := sleepUntilScheduled(context.Background(), target, mockNow)
	tbFailIf(t, !ok || firedAt.Before(target), "expected sleepUntilScheduled to wait past target after NTP backward step, ok=%v firedAt=%v target=%v", ok, firedAt, target)
}
func TestTailscaleFailoverProbeWithDialerAndFallback(t *testing.T) {
	t.Parallel()
	var healthy atomic.Bool
	healthy.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" && healthy.Load() {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	directLink := "tailscale://" + srv.Listener.Addr().String() + "#token=secret-tok"
	tbFailIf(t, !probeHealthz(context.Background(), directLink), "expected probeHealthz fallback to succeed for %q", directLink)
	tbFailNowIf(t, probeHealthz(context.Background(), "tailscale://"), "expected invalid tailscale:// link to fail probe")
	h := newTestFailoverHub(t, "standby", 60, func(cfg *config.HubConfig) {
		cfg.Sync.Priority = 20
		cfg.Sync.Peers = []config.SyncPeerConfig{{ID: "mac-mini", URL: "tailscale://mac-mini.tail123.ts.net:3789#token=secret", Priority: 10}}
	})
	s := New(h)
	var dialedAddr atomic.Value
	s.SetTailscaleDialer(func(ctx context.Context, addr string) (net.Conn, error) {
		dialedAddr.Store(addr)
		var d net.Dialer
		return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
	})
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	anyAlive, _, hasTargets := s.probeHigherPeersOnce(context.Background())
	tbFailIf(t, !hasTargets || !anyAlive, "expected tailscale primary probe alive, got anyAlive=%v hasTargets=%v", anyAlive, hasTargets)
	if got, _ := dialedAddr.Load().(string); got != "mac-mini.tail123.ts.net:3789" {
		t.Fatalf("expected injected tailscale dialer target mac-mini.tail123.ts.net:3789, got %q", got)
	}
	sched := config.ScheduleConfig{ID: "ts-check", Name: "TS Check", EveryMinutes: 5, Prompt: "check", FailoverPolicy: config.RoutineFailoverAuto}
	if run, err := s.executeWithSlot(context.Background(), "ops", sched, "schedule", "", now); err != nil || run != nil {
		t.Fatalf("expected standby to defer to healthy tailscale primary, got run=%+v err=%v", run, err)
	}
	healthy.Store(false)
	_, _, _ = s.probeHigherPeersOnce(context.Background())
	now = now.Add(65 * time.Second)
	if run, err := s.executeWithSlot(context.Background(), "ops", sched, "schedule", "", now); err != nil || run == nil {
		t.Fatalf("expected standby failover after tailscale primary down >60s, got run=%+v err=%v", run, err)
	}
}
func TestMeshPeerScheduleLeaderAndTargetDevicePinning(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	tmpA, tmpB := t.TempDir(), t.TempDir()
	storeA, err := state.NewStore(filepath.Join(tmpA, "sessions.json"))
	tbMust(t, err)
	storeB, err := state.NewStore(filepath.Join(tmpB, "sessions.json"))
	tbMust(t, err)
	regA, regB := harness.NewRegistry(), harness.NewRegistry()
	regA.Register(&fakeSchedHarness{})
	regB.Register(&fakeSchedHarness{})
	cfgB := &config.HubConfig{ProjectRoot: tmpB, SharedDir: filepath.Join(tmpB, "workspaces", "_shared"), StateFile: filepath.Join(tmpB, "sessions.json"), Mesh: &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}, Node: &config.NodeConfig{ID: "predator-a0c1", Name: "predator", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 1000}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmpB, "workspaces", "ops"), Harness: "fake"}}}
	hubB := hub.New(cfgB, storeB, nil, regB)
	defer hubB.Close()
	mnB := hubB.MeshNode()
	tbFailNowIf(t, mnB == nil, "expected hubB mesh node")
	cfgA := &config.HubConfig{ProjectRoot: tmpA, SharedDir: filepath.Join(tmpA, "workspaces", "_shared"), StateFile: filepath.Join(tmpA, "sessions.json"), Mesh: &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0", DeviceOrder: []string{"predator-a0c1", "macbook-local"}}, Node: &config.NodeConfig{ID: "macbook-local", Name: "MacBook", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 999}, Sync: &config.SyncConfig{Priority: 20, FailoverTimeoutSec: 5, Peers: []config.SyncPeerConfig{{ID: "predator-a0c1", Label: "predator", URL: "mesh://" + mnB.PeerID().String() + "@" + mnB.LocalAddr().String(), Priority: 10}}}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmpA, "workspaces", "ops"), Harness: "fake"}}}
	hubA := hub.New(cfgA, storeA, nil, regA)
	hubA.SignalClusterReconciled()
	defer hubA.Close()
	hubA.SetLocalBatteryHook(func() bool { return false })
	hubA.RegisterDeviceMeshPeer("predator-a0c1", mnB.PeerID(), mnB.LocalAddr().String())
	hubA.SetDeviceMeshCapability("predator-a0c1", execplane.PeerCapability{PeerID: "predator-a0c1", Name: "predator", Online: true, PriorityTier: execplane.PriorityPrimary, PriorityWeight: 1000})
	s := New(hubA)
	s.standbyWaitFn = func(context.Context, time.Duration) bool { return true }
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	globalSched := config.ScheduleConfig{ID: "global-check", Name: "Global Check", EveryMinutes: 10, Prompt: "check", FailoverPolicy: config.RoutineFailoverAuto}
	run, err := s.executeWithSlot(context.Background(), "ops", globalSched, "schedule", "", now)
	tbFailIf(t, err != nil || run != nil, "mesh:// higher peer must yield via IsMeshScheduleLeader instead of failing legacy HTTP probe, got run=%+v err=%v", run, err)
	now = now.Add(10 * time.Minute)
	run, err = s.executeWithSlot(context.Background(), "ops", globalSched, "schedule", "", now)
	tbFailIf(t, err != nil || run != nil, "mesh:// online higher peer must NOT be falsely taken over after failoverTimeout, got run=%+v err=%v", run, err)
	localPinned := config.ScheduleConfig{ID: "local-pinned", Name: "Local Pinned", EveryMinutes: 10, Prompt: "check", TargetDevice: "macbook-local", FailoverPolicy: config.RoutineFailoverPrimaryOnly}
	run, err = s.executeWithSlot(context.Background(), "ops", localPinned, "schedule", "", now)
	tbFailIf(t, err != nil || run == nil, "routine pinned to local device must run locally even when another mesh peer is higher leader, got run=%+v err=%v", run, err)
	remotePinnedSkip := config.ScheduleConfig{ID: "remote-pinned-skip", Name: "Remote Pinned Skip", EveryMinutes: 10, Prompt: "check", TargetDevice: "predator-a0c1", FailoverPolicy: config.RoutineFailoverPrimaryOnly}
	remotePinnedAuto := config.ScheduleConfig{ID: "remote-pinned-auto", Name: "Remote Pinned Auto", EveryMinutes: 10, Prompt: "check", TargetDevice: "predator-a0c1", FailoverPolicy: config.RoutineFailoverAuto}
	run, err = s.executeWithSlot(context.Background(), "ops", remotePinnedAuto, "schedule", "", now)
	tbFailIf(t, err != nil || run != nil, "routine pinned to online remote device must yield, got run=%+v err=%v", run, err)
	hubA.SetDeviceMeshCapability("predator-a0c1", execplane.PeerCapability{PeerID: "predator-a0c1", Name: "predator", Online: false, PriorityTier: execplane.PriorityPrimary, PriorityWeight: 1000})
	run, err = s.executeWithSlot(context.Background(), "ops", remotePinnedSkip, "schedule", "", now)
	tbFailIf(t, err != nil || run != nil, "routine pinned to offline remote device with failoverPolicy=primary_only must skip, got run=%+v err=%v", run, err)
	run, err = s.executeWithSlot(context.Background(), "ops", remotePinnedAuto, "schedule", "", now)
	tbFailIf(t, err != nil || run == nil, "routine pinned to offline remote device with failoverPolicy=auto must fail over to next leader, got run=%+v err=%v", run, err)
}
type envCaptureHarness struct {
	fakeSchedHarness
	seenEnv map[string]string
}
func (e *envCaptureHarness) Kind() string { return "envcap" }
func (e *envCaptureHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	e.seenEnv = make(map[string]string, len(opts.ExtraEnv))
	for k, v := range opts.ExtraEnv {
		e.seenEnv[k] = v
	}
	return &harness.TurnResult{Text: "ok"}, nil
}
func TestVaultEnvRefsInjectedIntoWatchCommandAndRoutineTask(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "echo")
	tbMust(t, os.MkdirAll(ws, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	capH := &envCaptureHarness{}
	reg := harness.NewRegistry()
	reg.Register(capH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Node: &config.NodeConfig{ID: "predator-a0c1", Name: "predator"}, Bots: []config.BotConfig{{ID: "echo", Name: "Echo", Workspace: ws, Harness: "envcap", EnvRefs: []string{"BOT_VAULT_KEY"}}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	svc, err := h.EnsureVault()
	tbMust(t, err)
	_, err = svc.UpsertItem(vault.UpsertInput{Kind: vault.KindSystemKey, Subkind: vault.SubkindAPIEnv, Title: "BotKey", Env: map[string]string{"BOT_VAULT_KEY": "sk-bot-secret-1111"}})
	tbMust(t, err)
	rtItem, err := svc.UpsertItem(vault.UpsertInput{Kind: vault.KindSystemKey, Subkind: vault.SubkindAPIEnv, Title: "RoutineKey", Env: map[string]string{"SILICONFLOW_API_KEY": "sk-sf-secret-9999"}})
	tbMust(t, err)
	s := New(h)
	sched := config.ScheduleConfig{ID: "live-summary", Name: "Live Summary", EveryMinutes: 10, WatchCommand: "printf 'key=%s' \"$SILICONFLOW_API_KEY\"", Prompt: "summarize", EnvRefs: []string{rtItem.ID}}
	run, err := s.executeWithSlot(context.Background(), "echo", sched, "manual", "", time.Now())
	tbMust(t, err)
	if run == nil || run.Status != "ok" {
		t.Fatalf("expected routine run ok, got %+v", run)
	}
	tbFailIf(t, capH.seenEnv["BOT_VAULT_KEY"] != "sk-bot-secret-1111", "expected bot EnvRefs decrypted into harness ExtraEnv, got %+v", capH.seenEnv)
	tbFailIf(t, capH.seenEnv["SILICONFLOW_API_KEY"] != "sk-sf-secret-9999", "expected routine EnvRefs decrypted into harness ExtraEnv, got %+v", capH.seenEnv)
	watchProbeRes, err := runWatchProbe(context.Background(), cfg.Bots[0], "", "", "", "printf 'secret=%s' \"$SILICONFLOW_API_KEY\"", 5*time.Second, map[string]string{"SILICONFLOW_API_KEY": "sk-sf-secret-9999"})
	tbMust(t, err)
	tbFailIf(t, watchProbeRes.Stdout != "secret=sk-sf-secret-9999", "expected watchCommand to see vault env, got %q", watchProbeRes.Stdout)
	redacted := redactVaultValues(watchProbeRes.Stdout, map[string]string{"SILICONFLOW_API_KEY": "sk-sf-secret-9999"})
	tbFailIf(t, redacted != "secret=[REDACTED]", "expected watch output secret redaction, got %q", redacted)
}
func TestRoutineAutoBootstrapPreflightAndWorkloadAffinity(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "echo")
	tbMust(t, os.MkdirAll(ws, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)

	capH := &envCaptureHarness{}
	reg := harness.NewRegistry()
	reg.Register(capH)

	meshEnabled := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Node:        &config.NodeConfig{ID: "macbook-01", Name: "MacBook"},
		Mesh:        &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"},
		Bots: []config.BotConfig{{
			ID:        "echo",
			Name:      "Echo",
			Workspace: ws,
			Harness:   "envcap",
			Schedules: []config.ScheduleConfig{
				{
					ID:           "boot-ok",
					Name:         "Boot OK",
					EveryMinutes: 15,
					SetupCommand: `mkdir -p .venv/bin && printf '#!/bin/sh\necho ready\n' > .venv/bin/demo-rt-bin && chmod +x .venv/bin/demo-rt-bin`,
					RequiresBins: []string{"demo-rt-bin"},
					Prompt:       "Run summary",
				},
				{
					ID:           "missing-bin",
					Name:         "Missing Bin",
					EveryMinutes: 15,
					RequiresBins: []string{"definitely-not-installed-bin-xyz"},
					Prompt:       "Should fail preflight",
				},
			},
		}},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	var syncFlushed bool
	h.SetPostExecutionSyncHook(func(botID string) {
		if botID == "echo" {
			syncFlushed = true
		}
	})

	sched := New(h)
	runOK, err := sched.RunNow(context.Background(), "echo", "boot-ok")
	tbMust(t, err)
	tbFailIf(t, runOK == nil || runOK.Status != "ok", "expected boot-ok routine to succeed after bootstrap, got %+v", runOK)
	tbFailIf(t, !syncFlushed, "expected post-execution sync flush after routine completion")

	_, err = sched.RunNow(context.Background(), "echo", "missing-bin")
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), "definitely-not-installed-bin-xyz"), "expected missing-bin preflight failure, got %v", err)

	idB, err := mesh.GenerateIdentity()
	tbMust(t, err)
	h.RegisterDeviceMeshPeer("predator-a0c1", idB.PeerID)
	h.SetDeviceMeshCapability("predator-a0c1", execplane.PeerCapability{PeerID: "predator-a0c1", Name: "Predator", Online: true, PriorityTier: execplane.PriorityPrimary, PriorityWeight: 1000})

	_, err = h.ClaimWorkload(context.Background(), hub.ClaimWorkloadRequest{Key: "live-audio", BotID: "echo", TTLSec: 120})
	tbMust(t, err)
	wkSched := config.ScheduleConfig{ID: "audio-digest", Name: "Audio Digest", EveryMinutes: 15, WorkloadKey: "live-audio", Prompt: "Digest"}
	tbFailIf(t, !sched.shouldRunScheduled(context.Background(), cfg.Bots[0], wkSched, "", "interval"), "expected local workload owner to run scheduled routine even when higher-priority peer exists")
}

func TestMeshStandbyGracePreventsSplitBrainAndClaimsInFlightSlot(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(&fakeSchedHarness{})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh: &config.MeshConfig{
			Enabled:     &meshEnabled,
			ListenAddr:  "127.0.0.1:0",
			DeviceOrder: []string{"predator-a0c1", "mac-mini", "macbook-local"},
		},
		Node: &config.NodeConfig{ID: "macbook-local", Name: "MacBook", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 998},
		Bots: []config.BotConfig{{ID: "tide", Name: "Tide", Workspace: filepath.Join(tmp, "workspaces", "tide"), Harness: "fake"}},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	h.SetLocalBatteryHook(func() bool { return false })

	idPred, err := mesh.GenerateIdentity()
	tbMust(t, err)
	h.RegisterDeviceMeshPeer("predator-a0c1", idPred.PeerID)
	h.SetDeviceMeshCapability("predator-a0c1", execplane.PeerCapability{PeerID: "predator-a0c1", Name: "predator", Online: false, PriorityTier: execplane.PriorityPrimary, PriorityWeight: 1000})
	_, err = h.SetMeshDeviceSchedule([]string{"predator-a0c1", "mac-mini", h.HostID()}, nil)
	tbMust(t, err)

	s := New(h)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	sched := config.ScheduleConfig{ID: "daily-mail-digest", Name: "Daily Digest", DailyAt: "18:00", Timezone: "Asia/Shanghai", Prompt: "digest", FailoverPolicy: config.RoutineFailoverAuto}

	// Case 1: Higher peer reconnects during the 30s standby grace window -> standby yields cleanly.
	var waited time.Duration
	s.standbyWaitFn = func(_ context.Context, d time.Duration) bool {
		waited = d
		h.SetDeviceMeshCapability("predator-a0c1", execplane.PeerCapability{PeerID: "predator-a0c1", Name: "predator", Online: true, PriorityTier: execplane.PriorityPrimary, PriorityWeight: 1000})
		return true
	}
	run, err := s.executeWithSlotKind(context.Background(), "tide", sched, "schedule", "", now, "daily")
	tbFailIf(t, err != nil || run != nil, "expected standby to yield when higher peer reconnects during grace, got run=%+v err=%v", run, err)
	tbFailIf(t, waited != 30*time.Second, "expected rank-2 standby grace of 30s, got %s", waited)

	// Case 2: Higher peer stays offline, but in-flight running slot claim arrives during grace -> standby skips cleanly.
	h.SetDeviceMeshCapability("predator-a0c1", execplane.PeerCapability{PeerID: "predator-a0c1", Name: "predator", Online: false, PriorityTier: execplane.PriorityPrimary, PriorityWeight: 1000})
	slotKey := "tide:daily-mail-digest:daily:2026-12-17"
	s.standbyWaitFn = func(_ context.Context, d time.Duration) bool {
		waited = d
		h.RecordMeshRoutineSlotStarted("tide", "daily-mail-digest", slotKey)
		return true
	}
	run, err = s.executeWithSlotKind(context.Background(), "tide", sched, "schedule", "", now, "daily")
	tbFailIf(t, err != nil || run != nil, "expected standby to skip when in-flight slot claim arrives during grace, got run=%+v err=%v", run, err)
	tbFailIf(t, !h.HasMeshRoutineSlotKey(slotKey, false), "expected running slot claim to be visible in HasMeshRoutineSlotKey")

	// Case 3: Higher peers remain offline AND no slot claim arrives -> standby takes over cleanly.
	nextDay := now.Add(24 * time.Hour)
	s.standbyWaitFn = func(_ context.Context, d time.Duration) bool {
		waited = d
		return true
	}
	run, err = s.executeWithSlotKind(context.Background(), "tide", sched, "schedule", "", nextDay, "daily")
	tbFailIf(t, err != nil || run == nil || run.Status != "ok", "expected standby takeover when higher peers stay offline after grace, got run=%+v err=%v", run, err)
	tbFailIf(t, waited != 30*time.Second, "expected 30s grace wait before takeover, got %s", waited)
}

func TestMeshHardeningIntervalAlignmentOnDemandAndOnceRunningSlot(t *testing.T) {
	t.Parallel()
	// 1. Interval routines align to deterministic UTC buckets across staggered node boot times.
	sched := config.ScheduleConfig{ID: "live-rolling-summary", EveryMinutes: 10}
	tA := time.Date(2026, 12, 17, 9, 54, 55, 0, time.UTC)
	tB := time.Date(2026, 12, 17, 9, 55, 25, 0, time.UTC)
	nextA := nextAlignedInterval(tA, 10)
	nextB := nextAlignedInterval(tB, 10)
	tbFailIf(t, !nextA.Equal(nextB) || nextA.Minute() != 0 || nextA.Hour() != 10, "expected staggered 10m intervals to align to 10:00 UTC, got nextA=%s nextB=%s", nextA, nextB)
	slotA := buildRoutineSlotKey("echo", "live-rolling-summary", sched, tA, "interval")
	slotB := buildRoutineSlotKey("echo", "live-rolling-summary", sched, tB, "interval")
	tbFailIf(t, slotA != slotB || slotA != "echo:live-rolling-summary:interval:2026-12-17T09:50", "expected identical UTC bucket slotKey, got slotA=%s slotB=%s", slotA, slotB)

	// 2. Unlisted / on_demand node gets higherCount > 0 (never 0) and once routines respect active running claims.
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	meshEnabled := true
	h := hub.New(&config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: filepath.Join(tmp, "sessions.json"), Mesh: &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}}, store, nil, harness.NewRegistry())
	defer h.Close()
	tbFailIf(t, h.StartMesh() != nil, "start mesh")
	onDemand := []string{h.HostID()}
	_, schedErr := h.SetMeshDeviceSchedule([]string{"predator-a0c1", "mac-mini"}, &onDemand)
	tbFailIf(t, schedErr != nil, "set mesh schedule: %v", schedErr)
	tbFailIf(t, h.MeshScheduleHigherDeviceCount() != 2, "expected on_demand node to see 2 higher devices, got %d", h.MeshScheduleHigherDeviceCount())
	tbFailIf(t, h.IsHighestConfiguredScheduleDevice(), "on_demand node must not be highest configured schedule device")

	onceSlot := "ops:one-shot:once:2026-12-17T12:00:00"
	h.RecordMeshRoutineSlotStarted("ops", "one-shot", onceSlot)
	tbFailIf(t, !h.HasMeshRoutineSlotKey(onceSlot, true), "expected active running claim to block completedOnly once-slot check")
	_, _ = h.RecordRoutineRun(state.RoutineRun{BotID: "ops", RoutineID: "one-shot", Status: "error", SlotKey: onceSlot})
	tbFailIf(t, h.HasMeshRoutineSlotKey(onceSlot, true), "expected terminal error status to unblock once-slot retry")

	// 3. Shared IsNoReplyMarker handles markdown/punctuation variants uniformly.
	for _, sample := range []string{"NO_REPLY", " `NO_REPLY` ", "**NO_REPLY**", "no_reply.", "\"NO_REPLY\"!"} {
		tbFailIf(t, !hub.IsNoReplyMarker(sample), "expected IsNoReplyMarker(%q) == true", sample)
	}
	tbFailIf(t, hub.IsNoReplyMarker("NO_REPLY please check this"), "unexpected match on non-marker text")
}

func TestStandbyIsolatedIslandBlocksTakeoverWithoutBreakingStandalone(t *testing.T) {
	t.Parallel()
	meshEnabled := true

	// 1. Standalone node (no higher devices) must still run even if an island check would report isolated.
	tmpStandalone := t.TempDir()
	storeS, err := state.NewStore(filepath.Join(tmpStandalone, "sessions.json"))
	tbMust(t, err)
	regS := harness.NewRegistry()
	regS.Register(&fakeSchedHarness{})
	hubS := hub.New(&config.HubConfig{
		ProjectRoot: tmpStandalone,
		SharedDir:   filepath.Join(tmpStandalone, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmpStandalone, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"},
		Node:        &config.NodeConfig{ID: "solo-host", Name: "Solo", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 1000},
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmpStandalone, "workspaces", "ops"), Harness: "fake"}},
	}, storeS, nil, regS)
	defer hubS.Close()
	schedS := New(hubS)
	schedS.SetStandbyIslandCheck(func(context.Context) (bool, string) { return true, "simulated offline" })
	now := time.Date(2026, 12, 30, 3, 0, 0, 0, time.UTC)
	schedS.nowFn = func() time.Time { return now }
	autoSpec := config.ScheduleConfig{ID: "patrol", Name: "Patrol", EveryMinutes: 15, Prompt: "check", FailoverPolicy: config.RoutineFailoverAuto}
	run, err := schedS.executeWithSlotKind(context.Background(), "ops", autoSpec, "schedule", "", now, "interval")
	tbFailIf(t, err != nil || run == nil || run.Status != "ok", "standalone node must not be blocked by standby island guard, got run=%+v err=%v", run, err)

	// 2. Configured standby with 0 online mesh peers and isolated island -> must abort takeover.
	tmpB := t.TempDir()
	storeB, err := state.NewStore(filepath.Join(tmpB, "sessions.json"))
	tbMust(t, err)
	regB := harness.NewRegistry()
	regB.Register(&fakeSchedHarness{})
	// Grab an immediately closed TCP port to simulate an unreachable WSS relay without external network calls.
	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	deadRelayAddr := closedLn.Addr().String()
	_ = closedLn.Close()
	hubB := hub.New(&config.HubConfig{
		ProjectRoot: tmpB,
		SharedDir:   filepath.Join(tmpB, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmpB, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0", RelayAddr: "wss://" + deadRelayAddr + "/relay", DeviceOrder: []string{"predator-a0c1", "standby-mini"}},
		Node:        &config.NodeConfig{ID: "standby-mini", Name: "Mac mini", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 999},
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmpB, "workspaces", "ops"), Harness: "fake"}},
	}, storeB, nil, regB)
	defer hubB.Close()
	hubB.SetLocalBatteryHook(func() bool { return false })
	_, err = hubB.SetMeshDeviceSchedule([]string{"predator-a0c1", hubB.HostID()}, nil)
	tbMust(t, err)
	schedB := New(hubB)
	schedB.nowFn = func() time.Time { return now }
	schedB.standbyWaitFn = func(context.Context, time.Duration) bool { return true }

	run, err = schedB.executeWithSlotKind(context.Background(), "ops", autoSpec, "schedule", "", now, "interval")
	tbFailIf(t, err != nil || run != nil, "isolated standby with unreachable relay must NOT take over auto routine, got run=%+v err=%v", run, err)

	// 3. When relay IS reachable (primary truly crashed, standby has connectivity), standby takes over cleanly.
	liveLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	defer liveLn.Close()
	go func() {
		for {
			c, aErr := liveLn.Accept()
			if aErr != nil {
				return
			}
			_ = c.Close()
		}
	}()
	hubB.Config().Mesh.RelayAddr = "wss://" + liveLn.Addr().String() + "/relay"
	run, err = schedB.executeWithSlotKind(context.Background(), "ops", autoSpec, "schedule", "", now.Add(15*time.Minute), "interval")
	tbFailIf(t, err != nil || run == nil || run.Status != "ok", "healthy standby with reachable relay must take over when primary is down, got run=%+v err=%v", run, err)
}


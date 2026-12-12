package scheduler

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
)

type fakeSchedHarness struct{}

func (f *fakeSchedHarness) Kind() string                             { return "fake" }
func (f *fakeSchedHarness) Label() string                            { return "Fake" }
func (f *fakeSchedHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *fakeSchedHarness) Close()                                   {}
func (f *fakeSchedHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "ses_sched",
		Text:      "ok",
	}, nil
}

func newTestFailoverHub(t *testing.T, role string, timeoutSec int) *hub.Hub {
	t.Helper()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&fakeSchedHarness{})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Sync: &config.SyncConfig{
			Role:               role,
			FailoverTimeoutSec: timeoutSec,
		},
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "fake"},
		},
	}
	h := hub.New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	return h
}

func TestStandbyFailoverPolicyAndSlotDedupe(t *testing.T) {
	t.Parallel()
	h := newTestFailoverHub(t, "standby", 60)
	s := New(h)

	now := time.Date(2026, 11, 24, 2, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }

	primaryAlive := true
	s.SetPrimaryProbe(func(context.Context) bool { return primaryAlive })

	autoSched := config.ScheduleConfig{
		ID:             "check",
		Name:           "Health Check",
		EveryMinutes:   5,
		Prompt:         "check",
		FailoverPolicy: config.RoutineFailoverAuto,
	}
	primaryOnlySched := config.ScheduleConfig{
		ID:             "billing",
		Name:           "Billing Report",
		EveryMinutes:   5,
		Prompt:         "report",
		FailoverPolicy: config.RoutineFailoverPrimaryOnly,
	}

	run, err := s.execute(context.Background(), "ops", autoSched, "schedule", "")
	if err != nil || run != nil {
		t.Fatalf("expected skip when primary alive, got run=%+v err=%v", run, err)
	}

	primaryAlive = false
	now = now.Add(30 * time.Second)
	run, err = s.execute(context.Background(), "ops", autoSched, "schedule", "")
	if err != nil || run != nil {
		t.Fatalf("expected wait on first unreachable probe, got run=%+v err=%v", run, err)
	}
	now = now.Add(35 * time.Second)
	run, err = s.execute(context.Background(), "ops", autoSched, "schedule", "")
	if err != nil || run != nil {
		t.Fatalf("expected wait before failover timeout (35s < 60s), got run=%+v err=%v", run, err)
	}

	now = now.Add(30 * time.Second)
	run, err = s.execute(context.Background(), "ops", primaryOnlySched, "schedule", "")
	if err != nil || run != nil {
		t.Fatalf("expected primary_only skipped on standby, got run=%+v err=%v", run, err)
	}

	run, err = s.execute(context.Background(), "ops", autoSched, "schedule", "")
	if err != nil || run == nil || run.SlotKey == "" {
		t.Fatalf("expected standby to take over auto routine with slotKey, got run=%+v err=%v", run, err)
	}

	run2, err := s.execute(context.Background(), "ops", autoSched, "schedule", "")
	if err != nil || run2 != nil {
		t.Fatalf("expected duplicate slot skipped, got run=%+v err=%v", run2, err)
	}
}

func TestThreeNodePriorityLadderFailover(t *testing.T) {
	t.Parallel()
	h := newTestFailoverHub(t, "standby", 60)
	h.Config().Sync.Priority = 30
	h.Config().Sync.Peers = []config.SyncPeerConfig{
		{ID: "mac-mini", URL: "http://p10", Priority: 10},
		{ID: "macbook", URL: "http://p20", Priority: 20},
	}

	s := New(h)
	now := time.Date(2026, 11, 24, 3, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }

	alive := map[string]bool{"http://p10": false, "http://p20": true}
	s.SetPeerProbe(func(_ context.Context, peerURL string) bool {
		return alive[peerURL]
	})

	sched := config.ScheduleConfig{
		ID:             "sync-check",
		Name:           "Sync Check",
		EveryMinutes:   5,
		Prompt:         "check",
		FailoverPolicy: config.RoutineFailoverAuto,
	}

	run, err := s.executeWithSlot(context.Background(), "ops", sched, "schedule", "", now)
	if err != nil || run != nil {
		t.Fatalf("expected P30 to defer to P20, got run=%+v err=%v", run, err)
	}

	alive["http://p20"] = false
	_, _ = s.executeWithSlot(context.Background(), "ops", sched, "schedule", "", now)
	now = now.Add(65 * time.Second)
	run, err = s.executeWithSlot(context.Background(), "ops", sched, "schedule", "", now)
	if err != nil || run == nil {
		t.Fatalf("expected P30 to take over when P10 and P20 are down, got run=%+v err=%v", run, err)
	}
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

	dailySched := config.ScheduleConfig{
		ID:             "daily-brief",
		Name:           "Daily Brief",
		DailyAt:        "09:00",
		Prompt:         "brief",
		FailoverPolicy: config.RoutineFailoverAuto,
	}

	run, err := s.executeWithSlotKind(context.Background(), "ops", dailySched, "schedule", "", curTime, "daily")
	if err != nil || run != nil {
		t.Fatalf("expected skip while primary alive, got run=%+v err=%v", run, err)
	}

	setTime(curTime.Add(9 * time.Hour))
	primaryAlive.Store(false)
	run, err = s.executeWithSlotKind(context.Background(), "ops", dailySched, "schedule", "", curTime, "daily")
	if err != nil || run != nil {
		t.Fatalf("single transient probe blip must not trigger instant duplicate run: run=%+v err=%v", run, err)
	}

	primaryAlive.Store(true)
	s.probeHigherPeersOnce(context.Background())
	setTime(curTime.Add(2 * time.Hour))
	primaryAlive.Store(false)
	run, err = s.executeWithSlotKind(context.Background(), "ops", dailySched, "schedule", "", curTime, "daily")
	if err != nil || run != nil {
		t.Fatalf("expected cleared firstUnreachableAt to prevent instant fire on new blip: run=%+v err=%v", run, err)
	}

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
	if probeCalls.Load() <= beforeProbes {
		t.Fatal("expected background heartbeat loop to probe higher-priority peer")
	}

	setTime(time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC))
	run, err = s.executeWithSlotKind(context.Background(), "ops", dailySched, "schedule", "", curTime, "daily")
	if err != nil || run == nil {
		t.Fatalf("expected daily routine failover to succeed after heartbeat detected downtime, got run=%+v err=%v", run, err)
	}
}

func TestConcurrentPeerProbeNotStarvedByBlackholedHigherPeer(t *testing.T) {
	t.Parallel()
	h := newTestFailoverHub(t, "standby", 60)
	h.Config().Sync.Priority = 30
	h.Config().Sync.Peers = []config.SyncPeerConfig{
		{ID: "p10-blackhole", URL: "http://p10", Priority: 10},
		{ID: "p20-healthy", URL: "http://p20", Priority: 20},
	}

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
	if !hasTargets || !anyAlive {
		t.Fatalf("expected P20 healthy probe to succeed concurrently with blackholed P10, got anyAlive=%v hasTargets=%v", anyAlive, hasTargets)
	}
}

func TestEveryMinutesDoesNotSuppressDailyAtAndCancelledRunDoesNotPoisonSlotKey(t *testing.T) {
	t.Parallel()
	fh := &fakeRoutineHarness{
		reply:   "ok",
		blockCh: make(chan struct{}),
		started: make(chan struct{}),
	}
	h, store := newTestSchedulerHub(t, fh)
	s := New(h)

	wall := time.Now().In(time.Local)
	now := time.Date(wall.Year(), wall.Month(), wall.Day(), 8, 30, 0, 0, time.Local)
	s.nowFn = func() time.Time { return now }

	combined := config.ScheduleConfig{
		ID:           "combo",
		Name:         "Combo Routine",
		EveryMinutes: 30,
		DailyAt:      "09:00",
		Prompt:       "check",
	}

	close(fh.blockCh)
	fh.blockCh = nil
	if _, err := s.executeWithSlotKind(context.Background(), "ops", combined, "schedule", "", now, "interval"); err != nil {
		t.Fatalf("interval run failed: %v", err)
	}
	today := wall.Format("2006-01-02")
	if store.HasDailyRunOnDate("ops", "combo", today) {
		t.Fatal("interval run must NOT cause HasDailyRunOnDate to suppress DailyAt")
	}

	dailyAt := time.Date(wall.Year(), wall.Month(), wall.Day(), 9, 0, 0, 0, time.Local)
	if _, err := s.executeWithSlotKind(context.Background(), "ops", combined, "schedule", "", dailyAt, "daily"); err != nil {
		t.Fatalf("daily run failed: %v", err)
	}
	if !store.HasDailyRunOnDate("ops", "combo", today) {
		t.Fatal("expected HasDailyRunOnDate=true after daily run")
	}

	fh.mu.Lock()
	fh.blockCh = make(chan struct{})
	fh.started = make(chan struct{})
	fh.mu.Unlock()

	cancelCtx, cancel := context.WithCancel(context.Background())
	slotAt := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	slotKey := buildRoutineSlotKey("ops", "combo", combined, slotAt, "interval")
	errCh := make(chan error, 1)
	go func() {
		_, err := s.executeWithSlotKind(cancelCtx, "ops", combined, "schedule", "", slotAt, "interval")
		errCh <- err
	}()
	<-fh.started
	cancel()
	if err := <-errCh; err == nil {
		t.Fatal("expected cancelled run to return error")
	}
	if store.HasRoutineSlotKey(slotKey) {
		t.Fatalf("cancelled run must NOT poison slot_key %q", slotKey)
	}

	var stepMu sync.Mutex
	base := time.Date(2026, 11, 25, 11, 0, 0, 0, time.UTC)
	target := base.Add(40 * time.Millisecond)
	calls := 0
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
	if !ok || firedAt.Before(target) {
		t.Fatalf("expected sleepUntilScheduled to wait past target after NTP backward step, ok=%v firedAt=%v target=%v", ok, firedAt, target)
	}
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

	// 1. Direct fallback without injected dialer: tailscale://<host:port>#token=...
	directLink := "tailscale://" + srv.Listener.Addr().String() + "#token=secret-tok"
	if !probeHealthz(context.Background(), directLink) {
		t.Fatalf("expected probeHealthz fallback to succeed for %q", directLink)
	}
	if probeHealthz(context.Background(), "tailscale://") {
		t.Fatal("expected invalid tailscale:// link to fail probe")
	}

	// 2. Scheduler with injected Tailscale dialer routing virtual MagicDNS hostname to srv.
	h := newTestFailoverHub(t, "standby", 60)
	h.Config().Sync.Priority = 20
	h.Config().Sync.Peers = []config.SyncPeerConfig{
		{ID: "mac-mini", URL: "tailscale://mac-mini.tail123.ts.net:3789#token=secret", Priority: 10},
	}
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
	if !hasTargets || !anyAlive {
		t.Fatalf("expected tailscale primary probe alive, got anyAlive=%v hasTargets=%v", anyAlive, hasTargets)
	}
	if got, _ := dialedAddr.Load().(string); got != "mac-mini.tail123.ts.net:3789" {
		t.Fatalf("expected injected tailscale dialer target mac-mini.tail123.ts.net:3789, got %q", got)
	}

	// Standby must NOT fail over while tailscale primary is healthy.
	sched := config.ScheduleConfig{
		ID:             "ts-check",
		Name:           "TS Check",
		EveryMinutes:   5,
		Prompt:         "check",
		FailoverPolicy: config.RoutineFailoverAuto,
	}
	if run, err := s.executeWithSlot(context.Background(), "ops", sched, "schedule", "", now); err != nil || run != nil {
		t.Fatalf("expected standby to defer to healthy tailscale primary, got run=%+v err=%v", run, err)
	}

	// When tailscale primary becomes unhealthy past failover timeout, standby takes over.
	healthy.Store(false)
	_, _, _ = s.probeHigherPeersOnce(context.Background())
	now = now.Add(65 * time.Second)
	if run, err := s.executeWithSlot(context.Background(), "ops", sched, "schedule", "", now); err != nil || run == nil {
		t.Fatalf("expected standby failover after tailscale primary down >60s, got run=%+v err=%v", run, err)
	}
}

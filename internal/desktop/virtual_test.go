package desktop

import (
	"context"
	"sync"
	"testing"
	"time"
)

type mockVirtualBackend struct {
	mu                                sync.Mutex
	probe                             ProbeInfo
	started, frozen, resumed, stopped int
	hasWindows                        bool
	installHits                       int
	env                               []string
}

func (m *mockVirtualBackend) Probe() ProbeInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.probe
}
func (m *mockVirtualBackend) Start(context.Context, string) error {
	m.mu.Lock()
	m.started++
	m.env = []string{"DISPLAY=:99"}
	m.mu.Unlock()
	return nil
}
func (m *mockVirtualBackend) Freeze() error {
	m.mu.Lock()
	m.frozen++
	m.mu.Unlock()
	return nil
}
func (m *mockVirtualBackend) Resume() error {
	m.mu.Lock()
	m.resumed++
	m.mu.Unlock()
	return nil
}
func (m *mockVirtualBackend) Stop() error {
	m.mu.Lock()
	m.stopped++
	m.env = nil
	m.mu.Unlock()
	return nil
}
func (m *mockVirtualBackend) Env() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.env...)
}
func (m *mockVirtualBackend) HasWindows(context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hasWindows, nil
}
func (m *mockVirtualBackend) Install(context.Context) (*SetupResult, error) {
	m.mu.Lock()
	m.installHits++
	m.probe.VirtualReady, m.probe.MissingDeps = true, nil
	m.mu.Unlock()
	return &SetupResult{OK: true, Installed: true}, nil
}
func TestVirtualManagerAutoNativeNeverSleeps(t *testing.T) {
	t.Parallel()
	mb := &mockVirtualBackend{probe: ProbeInfo{HasNativeDisplay: true, DisplayServer: "x11", VirtualSupported: true, VirtualReady: true}}
	vm := newVirtualManager(VirtualConfig{Mode: "auto"}, mb)
	defer vm.Close()
	st := vm.Status()
	tbFailIf(t, st.Virtual || !st.UsingNative, "expected native mode, got %+v", st)
	used, err := vm.EnsureAwake(context.Background())
	tbFailIf(t, err != nil || used, "expected EnsureAwake no-op for native display, got used=%v err=%v", used, err)
	tbFailIf(t, mb.started != 0, "native mode should not start virtual display")
	tbFailIf(t, vm.Power(context.Background(), "freeze") == nil, "expected freeze to fail on native display")
}
func TestVirtualManagerHeadlessLifecycleAndLeases(t *testing.T) {
	t.Parallel()
	now, mb := time.Unix(1_700_000_000, 0), &mockVirtualBackend{probe: ProbeInfo{HasNativeDisplay: false, DisplayServer: "none", VirtualSupported: true, VirtualReady: true}, hasWindows: true}
	vm := newVirtualManager(VirtualConfig{Mode: "auto", IdleFreeze: 5 * time.Minute, IdleStop: 30 * time.Minute, StopOnlyWhenNoWindows: true}, mb)
	vm.now = func() time.Time { return now }
	defer vm.Close()
	if st := vm.Status(); !st.Virtual || st.PowerState != PowerStopped || mb.started != 0 {
		t.Fatalf("expected stopped virtual desktop on Status(), got %+v started=%d", st, mb.started)
	}
	used, err := vm.EnsureAwake(context.Background())
	tbFailIf(t, err != nil || !used, "EnsureAwake failed: used=%v err=%v", used, err)
	tbLazyF(t, vm.Status().PowerState != PowerRunning || mb.started != 1, "expected running after EnsureAwake, state=%s started=%d", func() []any { return []any{vm.Status().PowerState, mb.started} })
	tbLazyF(t, len(vm.Env()) == 0 || vm.Env()[0] != "DISPLAY=:99", "expected DISPLAY=:99 env, got %v", func() []any { return []any{vm.Env()} })
	release := vm.AcquireLease()
	now = now.Add(6 * time.Minute)
	vm.CheckIdle(context.Background())
	tbLazyF(t, vm.Status().PowerState != PowerRunning, "expected lease to prevent freeze, got %s", func() []any { return []any{vm.Status().PowerState} })
	release()
	takeoverActive := true
	vm.SetHasTakeover(func() bool { return takeoverActive })
	now = now.Add(6 * time.Minute)
	vm.CheckIdle(context.Background())
	tbLazyF(t, vm.Status().PowerState != PowerRunning, "expected takeover to prevent freeze, got %s", func() []any { return []any{vm.Status().PowerState} })
	takeoverActive = false
	tbMust(t, vm.Power(context.Background(), "keep_awake"))
	now = now.Add(6 * time.Minute)
	vm.CheckIdle(context.Background())
	tbLazyF(t, vm.Status().PowerState != PowerRunning, "expected keep_awake to prevent freeze, got %s", func() []any { return []any{vm.Status().PowerState} })
	_ = vm.Power(context.Background(), "allow_sleep")
	now = now.Add(6 * time.Minute)
	vm.CheckIdle(context.Background())
	tbLazyF(t, vm.Status().PowerState != PowerFrozen || mb.frozen != 1, "expected frozen state, got %s frozen=%d", func() []any { return []any{vm.Status().PowerState, mb.frozen} })
	now = now.Add(31 * time.Minute)
	vm.CheckIdle(context.Background())
	tbLazyF(t, vm.Status().PowerState != PowerFrozen || mb.stopped != 0, "expected to stay frozen while windows exist, got %s stopped=%d", func() []any { return []any{vm.Status().PowerState, mb.stopped} })
	mb.mu.Lock()
	mb.hasWindows = false
	mb.mu.Unlock()
	vm.CheckIdle(context.Background())
	tbLazyF(t, vm.Status().PowerState != PowerStopped || mb.stopped != 1, "expected stopped state when no windows remain, got %s stopped=%d", func() []any { return []any{vm.Status().PowerState, mb.stopped} })
	tbMust(t, tbDrop1(vm.EnsureAwake(context.Background())))
	tbLazyF(t, vm.Status().PowerState != PowerRunning || mb.started != 2, "expected restart from stopped, state=%s started=%d", func() []any { return []any{vm.Status().PowerState, mb.started} })
	tbMust(t, vm.Power(context.Background(), "freeze"))
	tbMust(t, tbDrop1(vm.EnsureAwake(context.Background())))
	tbFailIf(t, mb.resumed == 0 || mb.started != 2, "expected resume from frozen without restart, resumed=%d started=%d", mb.resumed, mb.started)
}
func TestVirtualManagerForcedVirtualOverNativeAndSetup(t *testing.T) {
	t.Parallel()
	mb := &mockVirtualBackend{probe: ProbeInfo{HasNativeDisplay: true, DisplayServer: "x11", VirtualSupported: true, VirtualReady: false, Installable: true, MissingDeps: []string{"Xvfb", "openbox"}, InstallCommand: "sudo apt-get install -y xvfb openbox"}}
	vm := newVirtualManager(VirtualConfig{Mode: "virtual"}, mb)
	defer vm.Close()
	st := vm.Status()
	tbFailIf(t, !st.Virtual || !st.Installable || len(st.MissingDeps) != 2, "expected virtual mode reporting missing deps, got %+v", st)
	tbFailIf(t, tbDrop1(vm.EnsureAwake(context.Background())) == nil, "expected EnsureAwake error when deps are missing")
	res, err := vm.Setup(context.Background())
	tbFailIf(t, err != nil || !res.OK || !res.Installed, "expected Setup to succeed, got res=%+v err=%v", res, err)
	tbMustf(t, tbDrop1(vm.EnsureAwake(context.Background())), "expected EnsureAwake to succeed after Setup, got %v")
	tbFailIf(t, mb.started != 1, "expected virtual display started once, got %d", mb.started)
}
func TestEnginePoolMultiSlotLifecycle(t *testing.T) {
	t.Parallel()
	var seq int
	var mu sync.Mutex
	factory := func() virtualBackend {
		mu.Lock()
		seq++
		disp := ":10" + string(rune('0'+seq))
		mu.Unlock()
		return &mockVirtualBackendWithDisp{disp: disp, probe: ProbeInfo{HasNativeDisplay: false, DisplayServer: "none", VirtualSupported: true, VirtualReady: true}}
	}
	pool := NewEnginePoolWithFactory(VirtualConfig{}, factory)
	defer pool.Close()
	tbFailNowIf(t, !pool.VirtualSupported(), "expected VirtualSupported=true")
	engA, engB := tbVal(pool.ForSlot("bot-a"))(t), tbVal(pool.ForSlot("bot-b"))(t)
	tbFailNowIf(t, engA == engB || engA == pool.Default(), "expected distinct engine instances per slot")
	tbMust(t, engA.PrepareForTask(context.Background()))
	tbMust(t, engB.PrepareForTask(context.Background()))
	envA, envB := pool.SlotEnv("bot-a"), pool.SlotEnv("bot-b")
	tbFailIf(t, len(envA) == 0 || len(envB) == 0 || envA[0] == envB[0], "expected distinct slot DISPLAY envs, got envA=%v envB=%v", envA, envB)
	slots := pool.ListSlots()
	tbFailIf(t, len(slots) != 2 || slots[0].Target != "virtual:bot-a" || slots[1].Target != "virtual:bot-b", "unexpected slot snapshots: %+v", slots)
	pool.RemoveSlot("bot-a")
	tbFailNowIf(t, pool.PeekSlot("bot-a") != nil, "expected bot-a slot removed")
	unsupportedPool := NewEnginePoolWithFactory(VirtualConfig{}, func() virtualBackend {
		return &mockVirtualBackend{probe: ProbeInfo{VirtualSupported: false}}
	})
	defer unsupportedPool.Close()
	tbFailNowIf(t, tbDrop1(unsupportedPool.ForSlot("bot-x")) == nil, "expected error for virtual slot on unsupported host")
}

type mockVirtualBackendWithDisp struct {
	mu      sync.Mutex
	disp    string
	probe   ProbeInfo
	started bool
}

func (m *mockVirtualBackendWithDisp) Probe() ProbeInfo { return m.probe }
func (m *mockVirtualBackendWithDisp) Start(context.Context, string) error {
	m.mu.Lock()
	m.started = true
	m.mu.Unlock()
	return nil
}
func (m *mockVirtualBackendWithDisp) Freeze() error { return nil }
func (m *mockVirtualBackendWithDisp) Resume() error { return nil }
func (m *mockVirtualBackendWithDisp) Stop() error {
	m.mu.Lock()
	m.started = false
	m.mu.Unlock()
	return nil
}
func (m *mockVirtualBackendWithDisp) Env() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.started {
		return nil
	}
	return []string{"DISPLAY=" + m.disp}
}
func (m *mockVirtualBackendWithDisp) HasWindows(context.Context) (bool, error) { return false, nil }
func (m *mockVirtualBackendWithDisp) Install(context.Context) (*SetupResult, error) {
	return &SetupResult{OK: true}, nil
}

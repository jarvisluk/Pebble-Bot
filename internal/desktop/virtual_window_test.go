package desktop

import (
	"context"
	"fmt"
	"testing"
)

type fakeBorrowerBackend struct {
	started               bool
	startCount, stopCount int
	displayID             uint32
	ephemeral             bool
	borrowed              map[string]BorrowedWindow
	returned              []string
}

func (f *fakeBorrowerBackend) Probe() ProbeInfo {
	return ProbeInfo{HasNativeDisplay: true, DisplayServer: "quartz", VirtualSupported: true, VirtualReady: true}
}
func (f *fakeBorrowerBackend) Start(_ context.Context, _ string) error {
	f.started = true
	f.startCount++
	zzSet(f.displayID == 0, &f.displayID, 4242)
	return nil
}
func (f *fakeBorrowerBackend) Freeze() error { return nil }
func (f *fakeBorrowerBackend) Resume() error { return nil }
func (f *fakeBorrowerBackend) Stop() error {
	_ = f.ReturnAllWindows(context.Background())
	f.started = false
	f.stopCount++
	f.displayID = 0
	return nil
}
func (f *fakeBorrowerBackend) Ephemeral() bool { return f.ephemeral }
func (f *fakeBorrowerBackend) Env() []string {
	if !f.started || f.displayID == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%s=%d", EnvVirtualDisplayID, f.displayID), fmt.Sprintf("%s=1512,0,1440,900", EnvVirtualDisplayBounds)}
}
func (f *fakeBorrowerBackend) HasWindows(_ context.Context) (bool, error) {
	return len(f.borrowed) > 0, nil
}
func (f *fakeBorrowerBackend) Install(_ context.Context) (*SetupResult, error) {
	return &SetupResult{OK: true, AlreadyReady: true}, nil
}
func (f *fakeBorrowerBackend) DisplayID() uint32 { return f.displayID }
func (f *fakeBorrowerBackend) BorrowWindow(_ context.Context, app string, windowID uint32) (*BorrowedWindow, error) {
	if f.borrowed == nil {
		f.borrowed = make(map[string]BorrowedWindow)
	}
	zzSet(windowID == 0, &windowID, 9001)
	id := fmt.Sprintf("w-%d", windowID)
	rec := BorrowedWindow{ID: id, PID: 1234, WindowID: windowID, App: app, DisplayID: f.displayID, OrigX: 100, OrigY: 120, OrigWidth: 1000, OrigHeight: 700, X: 1732, Y: 100, Width: 1000, Height: 700}
	f.borrowed[id] = rec
	cp := rec
	return &cp, nil
}
func (f *fakeBorrowerBackend) ReturnWindow(_ context.Context, id string) error {
	if _, ok := f.borrowed[id]; !ok {
		return fmt.Errorf("borrowed window %q not found", id)
	}
	delete(f.borrowed, id)
	f.returned = append(f.returned, id)
	return nil
}
func (f *fakeBorrowerBackend) ReturnAllWindows(_ context.Context) error {
	for id := range f.borrowed {
		f.returned = append(f.returned, id)
	}
	f.borrowed = make(map[string]BorrowedWindow)
	return nil
}
func (f *fakeBorrowerBackend) BorrowedWindows() []BorrowedWindow {
	out := make([]BorrowedWindow, 0, len(f.borrowed))
	for _, rec := range f.borrowed {
		out = append(out, rec)
	}
	return out
}
func TestEngineWindowBorrowAndReturnLifecycle(t *testing.T) {
	t.Parallel()
	fb := &fakeBorrowerBackend{ephemeral: true}
	eng := NewEngineWithBackend(VirtualConfig{Mode: "virtual"}, fb)
	defer eng.Close()
	ctx := context.Background()
	bw1 := tbVal(eng.BorrowWindow(ctx, "Safari", "w-777"))(t, "BorrowWindow(Safari) failed: %v")
	if !fb.started || eng.VirtualDisplayID() != 4242 {
		t.Fatalf("expected virtual display started with id=4242, got started=%v id=%d", fb.started, eng.VirtualDisplayID())
	}
	tbFailIf(t, bw1.ID != "w-777" || bw1.App != "Safari" || bw1.DisplayID != 4242, "unexpected borrowed window: %+v", bw1)
	tbMustf(t, tbDrop1(eng.BorrowWindow(ctx, "Notes", "w-888")), "BorrowWindow(Notes) failed: %v")
	tbGotEq(t, len(eng.BorrowedWindows()), 2, "BorrowedWindows len = %d, want 2")
	tbMustf(t, eng.ReturnWindow(ctx, "w-777"), "ReturnWindow(w-777) failed: %v")
	tbFailIf(t, !fb.started || eng.VirtualDisplayID() != 4242, "expected virtual display to remain active while 1 window is still borrowed")
	tbMustf(t, eng.ReturnWindow(ctx, "w-888"), "ReturnWindow(w-888) failed: %v")
	if fb.started || eng.VirtualDisplayID() != 0 || eng.VirtualStatus().PowerState != PowerStopped {
		t.Fatalf("expected ephemeral virtual display stopped immediately after last window returned, got started=%v id=%d state=%s", fb.started, eng.VirtualDisplayID(), eng.VirtualStatus().PowerState)
	}
	tbMustf(t, tbDrop1(eng.BorrowWindow(ctx, "Mail", "")), "re-borrow failed: %v")
	tbFailIf(t, !fb.started || fb.startCount != 2, "expected second start on re-borrow, got started=%v startCount=%d", fb.started, fb.startCount)
	eng.Close()
	tbGotEq(t, len(eng.BorrowedWindows()), 0, "expected Close() to auto-return all borrowed windows, got %d")
	tbFailNowIf(t, fb.started, "expected virtual display stopped after Close()")
	if len(fb.returned) != 3 {
		t.Fatalf("expected 3 total returns, got %v", fb.returned)
	}
}
func TestEphemeralVirtualDisplayLeaseAndPoolPruning(t *testing.T) {
	t.Parallel()
	var backends []*fakeBorrowerBackend
	pool := NewEnginePoolWithFactory(VirtualConfig{}, func() virtualBackend {
		fb := &fakeBorrowerBackend{ephemeral: true}
		backends = append(backends, fb)
		return fb
	})
	defer pool.Close()
	ctx, eng := context.Background(), tbVal(pool.ForSlot("task-1"))(t, "ForSlot(task-1): %v")
	releaseLease := eng.AcquireTaskLease()
	tbMustf(t, tbDrop1(eng.BorrowWindow(ctx, "Safari", "w-101")), "BorrowWindow: %v")
	if slots := pool.ListSlots(); len(slots) != 1 {
		t.Fatalf("expected 1 active slot, got %d", len(slots))
	}
	tbMustf(t, eng.ReturnAllWindows(ctx), "ReturnAllWindows: %v")
	tbFailNowIf(t, eng.VirtualDisplayID() == 0 || pool.PeekSlot("task-1") == nil, "expected virtual display and slot to stay alive while task lease is held")
	releaseLease()
	if eng.VirtualDisplayID() != 0 || eng.VirtualStatus().PowerState != PowerStopped {
		t.Fatalf("expected virtual display stopped on lease release, got id=%d state=%s", eng.VirtualDisplayID(), eng.VirtualStatus().PowerState)
	}
	if pool.PeekSlot("task-1") != nil || len(pool.ListSlots()) != 0 {
		t.Fatalf("expected ephemeral slot pruned from pool after auto-stop, got slots=%+v", pool.ListSlots())
	}
	eng2 := tbVal(pool.ForSlot("task-2"))(t, "ForSlot(task-2): %v")
	tbMustf(t, tbDrop1(eng2.BorrowWindow(ctx, "Notes", "w-202")), "BorrowWindow(task-2): %v")
	tbMustf(t, eng2.ReturnWindow(ctx, "w-202"), "ReturnWindow(task-2): %v")
	if len(pool.ListSlots()) != 0 {
		t.Fatalf("expected 0 slots after returning all windows, got %+v", pool.ListSlots())
	}
	for i, fb := range backends {
		tbFailIf(t, fb.started, "backend %d still started after return; leaked virtual display", i)
	}
}
func TestNonEphemeralVirtualDisplayReapsEmptyAndPrunesSlot(t *testing.T) {
	t.Parallel()
	var created []*mockVirtualBackend
	pool := NewEnginePoolWithFactory(VirtualConfig{}, func() virtualBackend {
		mb := &mockVirtualBackend{probe: ProbeInfo{HasNativeDisplay: false, DisplayServer: "none", VirtualSupported: true, VirtualReady: true}, hasWindows: true}
		created = append(created, mb)
		return mb
	})
	defer pool.Close()
	ctx, eng := context.Background(), tbVal(pool.ForSlot("linux-worker"))(t, "ForSlot(linux-worker): %v")
	release := eng.AcquireTaskLease()
	tbMustf(t, eng.PrepareForTask(ctx), "PrepareForTask: %v")
	release()
	tbFailIf(t, eng.VirtualStatus().PowerState != PowerRunning || pool.PeekSlot("linux-worker") == nil, "expected Xvfb with active windows to stay running after lease release")
	mb := created[len(created)-1]
	mb.mu.Lock()
	mb.hasWindows = false
	mb.mu.Unlock()
	release2 := eng.AcquireTaskLease()
	release2()
	if eng.VirtualStatus().PowerState != PowerStopped || pool.PeekSlot("linux-worker") != nil || len(pool.ListSlots()) != 0 {
		t.Fatalf("expected empty Xvfb stopped and pruned from pool, got state=%s slots=%+v", eng.VirtualStatus().PowerState, pool.ListSlots())
	}
}
func TestVirtualDisplayHelpers(t *testing.T) {
	t.Parallel()
	tbGotEq(t, parseWindowIDUint32("w-12345"), 12345, "parseWindowIDUint32(w-12345) = %d, want 12345")
	tbGotEq(t, parseWindowIDUint32("99"), 99, "parseWindowIDUint32(99) = %d, want 99")
	tbGotEq(t, virtualDisplayIDFromEnv([]string{"FOO=1", EnvVirtualDisplayID + "=888"}), 888, "virtualDisplayIDFromEnv = %d, want 888")
	ctx := withNativeDisplayID(context.Background(), 555)
	tbGotEq(t, nativeDisplayIDFromContext(ctx), 555, "nativeDisplayIDFromContext = %d, want 555")
}

package desktop

import (
	"context"
	"fmt"
	"testing"
)

type fakeBorrowerBackend struct {
	started     bool
	startCount  int
	stopCount   int
	displayID   uint32
	ephemeral   bool
	borrowed    map[string]BorrowedWindow
	returned    []string
}

func (f *fakeBorrowerBackend) Probe() ProbeInfo {
	return ProbeInfo{
		HasNativeDisplay: true,
		DisplayServer:    "quartz",
		VirtualSupported: true,
		VirtualReady:     true,
	}
}

func (f *fakeBorrowerBackend) Start(_ context.Context, _ string) error {
	f.started = true
	f.startCount++
	if f.displayID == 0 {
		f.displayID = 4242
	}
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

func (f *fakeBorrowerBackend) Ephemeral() bool {
	return f.ephemeral
}

func (f *fakeBorrowerBackend) Env() []string {
	if !f.started || f.displayID == 0 {
		return nil
	}
	return []string{
		fmt.Sprintf("%s=%d", EnvVirtualDisplayID, f.displayID),
		fmt.Sprintf("%s=1512,0,1440,900", EnvVirtualDisplayBounds),
	}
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
	if windowID == 0 {
		windowID = 9001
	}
	id := fmt.Sprintf("w-%d", windowID)
	rec := BorrowedWindow{
		ID:         id,
		PID:        1234,
		WindowID:   windowID,
		App:        app,
		DisplayID:  f.displayID,
		OrigX:      100,
		OrigY:      120,
		OrigWidth:  1000,
		OrigHeight: 700,
		X:          1732,
		Y:          100,
		Width:      1000,
		Height:     700,
	}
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
	bw1, err := eng.BorrowWindow(ctx, "Safari", "w-777")
	if err != nil {
		t.Fatalf("BorrowWindow(Safari) failed: %v", err)
	}
	if !fb.started || eng.VirtualDisplayID() != 4242 {
		t.Fatalf("expected virtual display started with id=4242, got started=%v id=%d", fb.started, eng.VirtualDisplayID())
	}
	if bw1.ID != "w-777" || bw1.App != "Safari" || bw1.DisplayID != 4242 {
		t.Fatalf("unexpected borrowed window: %+v", bw1)
	}

	if _, err := eng.BorrowWindow(ctx, "Notes", "w-888"); err != nil {
		t.Fatalf("BorrowWindow(Notes) failed: %v", err)
	}
	if got := len(eng.BorrowedWindows()); got != 2 {
		t.Fatalf("BorrowedWindows len = %d, want 2", got)
	}

	// Returning the first window must keep the virtual display alive while w-888 is still borrowed.
	if err := eng.ReturnWindow(ctx, "w-777"); err != nil {
		t.Fatalf("ReturnWindow(w-777) failed: %v", err)
	}
	if !fb.started || eng.VirtualDisplayID() != 4242 {
		t.Fatalf("expected virtual display to remain active while 1 window is still borrowed")
	}

	// Returning the last borrowed window must immediately destroy the ephemeral virtual display.
	if err := eng.ReturnWindow(ctx, "w-888"); err != nil {
		t.Fatalf("ReturnWindow(w-888) failed: %v", err)
	}
	if fb.started || eng.VirtualDisplayID() != 0 || eng.VirtualStatus().PowerState != PowerStopped {
		t.Fatalf("expected ephemeral virtual display stopped immediately after last window returned, got started=%v id=%d state=%s", fb.started, eng.VirtualDisplayID(), eng.VirtualStatus().PowerState)
	}

	// Re-borrowing spins up a fresh virtual display, and Close() auto-returns and destroys it.
	if _, err := eng.BorrowWindow(ctx, "Mail", ""); err != nil {
		t.Fatalf("re-borrow failed: %v", err)
	}
	if !fb.started || fb.startCount != 2 {
		t.Fatalf("expected second start on re-borrow, got started=%v startCount=%d", fb.started, fb.startCount)
	}
	eng.Close()
	if got := len(eng.BorrowedWindows()); got != 0 {
		t.Fatalf("expected Close() to auto-return all borrowed windows, got %d", got)
	}
	if fb.started {
		t.Fatal("expected virtual display stopped after Close()")
	}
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

	ctx := context.Background()
	eng, err := pool.ForSlot("task-1")
	if err != nil {
		t.Fatalf("ForSlot(task-1): %v", err)
	}
	releaseLease := eng.AcquireTaskLease()
	if _, err := eng.BorrowWindow(ctx, "Safari", "w-101"); err != nil {
		t.Fatalf("BorrowWindow: %v", err)
	}
	if slots := pool.ListSlots(); len(slots) != 1 {
		t.Fatalf("expected 1 active slot, got %d", len(slots))
	}

	// Returning the window while the task lease is still held keeps the virtual display alive.
	if err := eng.ReturnAllWindows(ctx); err != nil {
		t.Fatalf("ReturnAllWindows: %v", err)
	}
	if eng.VirtualDisplayID() == 0 || pool.PeekSlot("task-1") == nil {
		t.Fatal("expected virtual display and slot to stay alive while task lease is held")
	}

	// Releasing the task lease immediately destroys the virtual display and prunes the slot.
	releaseLease()
	if eng.VirtualDisplayID() != 0 || eng.VirtualStatus().PowerState != PowerStopped {
		t.Fatalf("expected virtual display stopped on lease release, got id=%d state=%s", eng.VirtualDisplayID(), eng.VirtualStatus().PowerState)
	}
	if pool.PeekSlot("task-1") != nil || len(pool.ListSlots()) != 0 {
		t.Fatalf("expected ephemeral slot pruned from pool after auto-stop, got slots=%+v", pool.ListSlots())
	}

	// Sequential borrow/return on a new slot leaves 0 idle virtual displays and 0 stale slots.
	eng2, err := pool.ForSlot("task-2")
	if err != nil {
		t.Fatalf("ForSlot(task-2): %v", err)
	}
	if _, err := eng2.BorrowWindow(ctx, "Notes", "w-202"); err != nil {
		t.Fatalf("BorrowWindow(task-2): %v", err)
	}
	if err := eng2.ReturnWindow(ctx, "w-202"); err != nil {
		t.Fatalf("ReturnWindow(task-2): %v", err)
	}
	if len(pool.ListSlots()) != 0 {
		t.Fatalf("expected 0 slots after returning all windows, got %+v", pool.ListSlots())
	}
	for i, fb := range backends {
		if fb.started {
			t.Fatalf("backend %d still started after return; leaked virtual display", i)
		}
	}
}

func TestNonEphemeralVirtualDisplayReapsEmptyAndPrunesSlot(t *testing.T) {
	t.Parallel()

	var created []*mockVirtualBackend
	pool := NewEnginePoolWithFactory(VirtualConfig{}, func() virtualBackend {
		mb := &mockVirtualBackend{
			probe: ProbeInfo{
				HasNativeDisplay: false,
				DisplayServer:    "none",
				VirtualSupported: true,
				VirtualReady:     true,
			},
			hasWindows: true,
		}
		created = append(created, mb)
		return mb
	})
	defer pool.Close()

	ctx := context.Background()
	eng, err := pool.ForSlot("linux-worker")
	if err != nil {
		t.Fatalf("ForSlot(linux-worker): %v", err)
	}
	release := eng.AcquireTaskLease()
	if err := eng.PrepareForTask(ctx); err != nil {
		t.Fatalf("PrepareForTask: %v", err)
	}

	// While windows are still open inside Xvfb, releasing the lease keeps it running.
	release()
	if eng.VirtualStatus().PowerState != PowerRunning || pool.PeekSlot("linux-worker") == nil {
		t.Fatalf("expected Xvfb with active windows to stay running after lease release")
	}

	// Once windows are gone, a subsequent lease release immediately stops Xvfb and prunes the slot.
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

	if got := parseWindowIDUint32("w-12345"); got != 12345 {
		t.Fatalf("parseWindowIDUint32(w-12345) = %d, want 12345", got)
	}
	if got := parseWindowIDUint32("99"); got != 99 {
		t.Fatalf("parseWindowIDUint32(99) = %d, want 99", got)
	}
	if got := virtualDisplayIDFromEnv([]string{"FOO=1", EnvVirtualDisplayID + "=888"}); got != 888 {
		t.Fatalf("virtualDisplayIDFromEnv = %d, want 888", got)
	}
	ctx := withNativeDisplayID(context.Background(), 555)
	if got := nativeDisplayIDFromContext(ctx); got != 555 {
		t.Fatalf("nativeDisplayIDFromContext = %d, want 555", got)
	}
}

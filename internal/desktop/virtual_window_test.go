package desktop

import (
	"context"
	"fmt"
	"testing"
)

type fakeBorrowerBackend struct {
	started   bool
	displayID uint32
	borrowed  map[string]BorrowedWindow
	returned  []string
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
	f.displayID = 0
	return nil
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

	fb := &fakeBorrowerBackend{}
	eng := NewEngineWithBackend(VirtualConfig{Mode: "virtual"}, fb)
	defer eng.Close()

	ctx := context.Background()
	bw, err := eng.BorrowWindow(ctx, "Safari", "w-777")
	if err != nil {
		t.Fatalf("BorrowWindow failed: %v", err)
	}
	if !fb.started || eng.VirtualDisplayID() != 4242 {
		t.Fatalf("expected virtual display started with id=4242, got started=%v id=%d", fb.started, eng.VirtualDisplayID())
	}
	if bw.ID != "w-777" || bw.App != "Safari" || bw.DisplayID != 4242 {
		t.Fatalf("unexpected borrowed window: %+v", bw)
	}
	if got := len(eng.BorrowedWindows()); got != 1 {
		t.Fatalf("BorrowedWindows len = %d, want 1", got)
	}

	if err := eng.ReturnWindow(ctx, "w-777"); err != nil {
		t.Fatalf("ReturnWindow failed: %v", err)
	}
	if got := len(eng.BorrowedWindows()); got != 0 {
		t.Fatalf("expected 0 borrowed windows after return, got %d", got)
	}

	if _, err := eng.BorrowWindow(ctx, "Notes", ""); err != nil {
		t.Fatalf("second BorrowWindow failed: %v", err)
	}
	eng.Close()
	if got := len(eng.BorrowedWindows()); got != 0 {
		t.Fatalf("expected Close() to auto-return all borrowed windows, got %d", got)
	}
	if len(fb.returned) != 2 {
		t.Fatalf("expected 2 total returns, got %v", fb.returned)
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

//go:build darwin && cgo

package desktop

import (
	"context"
	"strings"
	"testing"
)

func TestDarwinVirtualBackendProbeAndAutoModeStaysNative(t *testing.T) {
	b := newPlatformVirtualBackend()
	probe := b.Probe()
	if !probe.HasNativeDisplay {
		t.Fatalf("expected HasNativeDisplay=true on darwin")
	}
	if probe.DisplayServer != "quartz" {
		t.Fatalf("DisplayServer = %q, want quartz", probe.DisplayServer)
	}
	if !probe.VirtualSupported || !probe.VirtualReady {
		t.Skip("CGVirtualDisplay unavailable in this macOS session")
	}

	eng := NewEngineWithConfig(VirtualConfig{Mode: "auto"})
	defer eng.Close()
	st := eng.VirtualStatus()
	if st.Virtual {
		t.Fatalf("default auto mode on darwin with native display must stay native, got Virtual=true")
	}
	if !st.UsingNative {
		t.Fatalf("expected UsingNative=true in auto mode on darwin")
	}
}

func TestDarwinVirtualDisplayCreateMetricsAndDestroy(t *testing.T) {
	b := newPlatformVirtualBackend().(*darwinVirtualBackend)
	if !b.Probe().VirtualSupported {
		t.Skip("CGVirtualDisplay unavailable in this macOS session")
	}

	ctx := context.Background()
	if err := b.Start(ctx, "1280x800"); err != nil {
		t.Fatalf("Start virtual display failed: %v", err)
	}
	defer func() {
		if err := b.Stop(); err != nil {
			t.Errorf("Stop virtual display failed: %v", err)
		}
	}()

	did := b.DisplayID()
	if did == 0 {
		t.Fatal("expected non-zero CGDirectDisplayID after Start")
	}

	env := b.Env()
	if got := virtualDisplayIDFromEnv(env); got != did {
		t.Fatalf("virtualDisplayIDFromEnv(%v) = %d, want %d", env, got, did)
	}
	boundsStr := envLookup(env, EnvVirtualDisplayBounds)
	if boundsStr == "" || strings.Count(boundsStr, ",") != 3 {
		t.Fatalf("expected valid %s in env %v, got %q", EnvVirtualDisplayBounds, env, boundsStr)
	}

	pw, ph, bounds, ok := mainDisplayMetricsWithEnv(ctx, env)
	if !ok {
		t.Fatal("mainDisplayMetricsWithEnv returned ok=false for active virtual display")
	}
	if pw != 1280 || ph != 800 || bounds.Width != 1280 || bounds.Height != 800 {
		t.Fatalf("virtual display metrics = %dx%d bounds=%+v, want 1280x800", pw, ph, bounds)
	}

	if err := b.Stop(); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if b.DisplayID() != 0 {
		t.Fatalf("expected DisplayID=0 after Stop, got %d", b.DisplayID())
	}
	if len(b.Env()) != 0 {
		t.Fatalf("expected empty Env after Stop, got %v", b.Env())
	}
}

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
	tbFailIf(t, !probe.HasNativeDisplay, "expected HasNativeDisplay=true on darwin")
	tbFailIf(t, probe.DisplayServer != "quartz", "DisplayServer = %q, want quartz", probe.DisplayServer)
	if !probe.VirtualSupported || !probe.VirtualReady {
		t.Skip("CGVirtualDisplay unavailable in this macOS session")
	}
	eng := NewEngineWithConfig(VirtualConfig{Mode: "auto"})
	defer eng.Close()
	st := eng.VirtualStatus()
	tbFailIf(t, st.Virtual, "default auto mode on darwin with native display must stay native, got Virtual=true")
	tbFailIf(t, !st.UsingNative, "expected UsingNative=true in auto mode on darwin")
}
func TestDarwinVirtualDisplayCreateMetricsAndDestroy(t *testing.T) {
	b := newPlatformVirtualBackend().(*darwinVirtualBackend)
	if !b.Probe().VirtualSupported {
		t.Skip("CGVirtualDisplay unavailable in this macOS session")
	}
	ctx := context.Background()
	tbMustf(t, b.Start(ctx, "1280x800"), "Start virtual display failed: %v")
	defer func() {
		if err := b.Stop(); err != nil {
			t.Errorf("Stop virtual display failed: %v", err)
		}
	}()
	did := b.DisplayID()
	tbFailNowIf(t, did == 0, "expected non-zero CGDirectDisplayID after Start")
	env := b.Env()
	if got := virtualDisplayIDFromEnv(env); got != did {
		t.Fatalf("virtualDisplayIDFromEnv(%v) = %d, want %d", env, got, did)
	}
	boundsStr := envLookup(env, EnvVirtualDisplayBounds)
	tbFailIf(t, boundsStr == "" || strings.Count(boundsStr, ",") != 3, "expected valid %s in env %v, got %q", EnvVirtualDisplayBounds, env, boundsStr)
	pw, ph, bounds, ok := mainDisplayMetricsWithEnv(ctx, env)
	tbFailNowIf(t, !ok, "mainDisplayMetricsWithEnv returned ok=false for active virtual display")
	tbFailIf(t, pw != 1280 || ph != 800 || bounds.Width != 1280 || bounds.Height != 800, "virtual display metrics = %dx%d bounds=%+v, want 1280x800", pw, ph, bounds)
	tbMustf(t, b.Stop(), "Stop failed: %v")
	if b.DisplayID() != 0 {
		t.Fatalf("expected DisplayID=0 after Stop, got %d", b.DisplayID())
	}
	if len(b.Env()) != 0 {
		t.Fatalf("expected empty Env after Stop, got %v", b.Env())
	}
}

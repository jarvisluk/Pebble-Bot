package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestPermissionsPreservesEngineCacheAndResetClears(t *testing.T) {
	eng := NewEngine()
	defer eng.Close()

	checkedAt := time.Now()
	eng.permMu.Lock()
	eng.srDenied, eng.srChecked = true, checkedAt
	eng.permMu.Unlock()

	if _, err := eng.Permissions(context.Background()); err != nil {
		t.Fatalf("Permissions() error = %v", err)
	}
	eng.permMu.Lock()
	stillDenied, stillChecked := eng.srDenied, eng.srChecked
	eng.permMu.Unlock()
	if !stillDenied || !stillChecked.Equal(checkedAt) {
		t.Fatalf("expected Permissions() to preserve srDenied/srChecked, got denied=%v checked=%v", stillDenied, stillChecked)
	}

	eng.resetPermissionCache()
	eng.permMu.Lock()
	cleared := !eng.srDenied && eng.srChecked.IsZero()
	eng.permMu.Unlock()
	if !cleared {
		t.Fatalf("expected resetPermissionCache() to clear srDenied/srChecked")
	}
}

func TestCaptureFallbackFrameFastFailsWhenScreenRecordingDenied(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin-specific screencapture preflight test")
	}
	orig := screenRecordingGrantedFn
	screenRecordingGrantedFn = func() (bool, bool) { return false, true }
	t.Cleanup(func() { screenRecordingGrantedFn = orig })

	start := time.Now()
	_, err := captureFallbackFrame(context.Background(), nil, "", 1280, 75)
	elapsed := time.Since(start)
	if !errors.Is(err, ErrScreenRecordingDenied) {
		t.Fatalf("expected ErrScreenRecordingDenied, got %v", err)
	}
	if elapsed > 200*time.Millisecond {
		t.Fatalf("expected fast-fail (<200ms), took %v", elapsed)
	}
}

func TestResolveBotHostCacheRespectsEnvChange(t *testing.T) {
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "bot-host")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write fake bot-host: %v", err)
	}
	t.Setenv("BOT_HOST_BIN", fakeBin)
	got1 := ResolveBotHost()
	if got1 != fakeBin {
		t.Fatalf("ResolveBotHost() = %q, want %q", got1, fakeBin)
	}
	got2 := ResolveBotHost()
	if got2 != fakeBin {
		t.Fatalf("cached ResolveBotHost() = %q, want %q", got2, fakeBin)
	}
	fakeBin2 := filepath.Join(dir, "bot-host-2")
	if err := os.WriteFile(fakeBin2, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write fake bot-host-2: %v", err)
	}
	t.Setenv("BOT_HOST_BIN", fakeBin2)
	got3 := ResolveBotHost()
	if got3 != fakeBin2 {
		t.Fatalf("ResolveBotHost() after env change = %q, want %q", got3, fakeBin2)
	}
}

//go:build darwin && cgo

package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestMacPermissionProbeRoundTripAndBundleDetection(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	tbGotEq(t, RunPermissionProbe(&buf), 0, "RunPermissionProbe returned %d")
	parsed, ok := parsePermissionProbeOutput(buf.Bytes())
	tbLazyF(t, !ok, "failed to parse probe output %q", func() []any { return []any{buf.String()} })
	_ = parsed.ScreenRecording
	_ = parsed.Accessibility
	noisy := append([]byte("warn: noisy line\n"), buf.Bytes()...)
	if _, ok := parsePermissionProbeOutput(noisy); !ok {
		t.Fatalf("expected noisy probe output to parse: %q", string(noisy))
	}
	tmp := t.TempDir()
	appDir := filepath.Join(tmp, "Pebble.app")
	sidecar := filepath.Join(appDir, "Contents", "Resources", "bin", "pebble")
	tbMust(t, os.MkdirAll(filepath.Dir(sidecar), 0o755))
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key>
  <string>ai.pebble.custom</string>
</dict></plist>`
	tbMust(t, os.WriteFile(filepath.Join(appDir, "Contents", "Info.plist"), []byte(plist), 0o644))
	tbMust(t, os.WriteFile(sidecar, []byte(""), 0o755))
	info := detectMacAppBundleInfoFromPath(sidecar)
	tbFailIf(t, info.BundleID != "ai.pebble.custom", "BundleID = %q, want ai.pebble.custom", info.BundleID)
	tbFailIf(t, info.Translocated, "expected non-translocated path for %q", sidecar)
	tbFailNowIf(t, !isTranslocatedOrReadOnlyVolumePath("/Volumes/Pebble/Pebble.app/Contents/MacOS/Pebble"), "expected /Volumes/... to be flagged as translocated/read-only volume")
	tbFailNowIf(t, !isTranslocatedOrReadOnlyVolumePath("/private/var/folders/xx/yy/T/AppTranslocation/1234/d/Pebble.app"), "expected AppTranslocation path to be flagged")
	tbFailNowIf(t, isTranslocatedOrReadOnlyVolumePath("/Applications/Pebble.app"), "did not expect /Applications/Pebble.app to be flagged")
}
func TestFirstPendingRemotePermissionIDAndTCCServices(t *testing.T) {
	t.Parallel()
	items := []PermissionItem{{ID: "screen_recording", Status: "granted"}, {ID: "accessibility", Status: "denied"}, {ID: "automation", Status: "not_determined"}, {ID: "full_disk_access", Status: "denied"}}
	tbGotEq(t, firstPendingRemotePermissionID(items), "accessibility", "firstPendingRemotePermissionID = %q, want accessibility")
	allGranted := []PermissionItem{{ID: "screen_recording", Status: "granted"}, {ID: "accessibility", Status: "granted"}, {ID: "automation", Status: "granted"}, {ID: "full_disk_access", Status: "denied"}}
	tbGotEq(t, firstPendingRemotePermissionID(allGranted), "", "firstPendingRemotePermissionID(allGranted) = %q, want empty")
	tbGotEq(t, tccServiceForPermissionID("accessibility"), "Accessibility", "tccServiceForPermissionID(accessibility) = %q")
	tbGotEq(t, tccServiceForPermissionID("screen_recording"), "ScreenCapture", "tccServiceForPermissionID(screen_recording) = %q")
	tbGotEq(t, tccServiceForPermissionID("automation"), "AppleEvents", "tccServiceForPermissionID(automation) = %q")
}

func BenchmarkPlatformPermissionsResponse(b *testing.B) {
	ctx := b.Context()
	// Warm up once
	_ = platformPermissionsResponse(ctx)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = platformPermissionsResponse(ctx)
	}
}

func BenchmarkDetectCurrentMacAppBundleInfo(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = detectCurrentMacAppBundleInfo()
	}
}

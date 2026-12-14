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
	if code := RunPermissionProbe(&buf); code != 0 {
		t.Fatalf("RunPermissionProbe returned %d", code)
	}
	parsed, ok := parsePermissionProbeOutput(buf.Bytes())
	if !ok {
		t.Fatalf("failed to parse probe output %q", buf.String())
	}
	_ = parsed.ScreenRecording
	_ = parsed.Accessibility

	// Leading noise before JSON line should still parse cleanly.
	noisy := append([]byte("warn: noisy line\n"), buf.Bytes()...)
	if _, ok := parsePermissionProbeOutput(noisy); !ok {
		t.Fatalf("expected noisy probe output to parse: %q", string(noisy))
	}

	tmp := t.TempDir()
	appDir := filepath.Join(tmp, "Pebble.app")
	sidecar := filepath.Join(appDir, "Contents", "Resources", "bin", "pebble")
	if err := os.MkdirAll(filepath.Dir(sidecar), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key>
  <string>ai.pebble.custom</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(appDir, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sidecar, []byte(""), 0o755); err != nil {
		t.Fatal(err)
	}

	info := detectMacAppBundleInfoFromPath(sidecar)
	if info.BundleID != "ai.pebble.custom" {
		t.Fatalf("BundleID = %q, want ai.pebble.custom", info.BundleID)
	}
	if info.Translocated {
		t.Fatalf("expected non-translocated path for %q", sidecar)
	}

	if !isTranslocatedOrReadOnlyVolumePath("/Volumes/Pebble/Pebble.app/Contents/MacOS/Pebble") {
		t.Fatal("expected /Volumes/... to be flagged as translocated/read-only volume")
	}
	if !isTranslocatedOrReadOnlyVolumePath("/private/var/folders/xx/yy/T/AppTranslocation/1234/d/Pebble.app") {
		t.Fatal("expected AppTranslocation path to be flagged")
	}
	if isTranslocatedOrReadOnlyVolumePath("/Applications/Pebble.app") {
		t.Fatal("did not expect /Applications/Pebble.app to be flagged")
	}
}

func TestFirstPendingRemotePermissionIDAndTCCServices(t *testing.T) {
	t.Parallel()

	items := []PermissionItem{
		{ID: "screen_recording", Status: "granted"},
		{ID: "accessibility", Status: "denied"},
		{ID: "automation", Status: "not_determined"},
		{ID: "full_disk_access", Status: "denied"},
	}
	if got := firstPendingRemotePermissionID(items); got != "accessibility" {
		t.Fatalf("firstPendingRemotePermissionID = %q, want accessibility", got)
	}
	allGranted := []PermissionItem{
		{ID: "screen_recording", Status: "granted"},
		{ID: "accessibility", Status: "granted"},
		{ID: "automation", Status: "granted"},
		{ID: "full_disk_access", Status: "denied"},
	}
	if got := firstPendingRemotePermissionID(allGranted); got != "" {
		t.Fatalf("firstPendingRemotePermissionID(allGranted) = %q, want empty", got)
	}

	if svc := tccServiceForPermissionID("accessibility"); svc != "Accessibility" {
		t.Fatalf("tccServiceForPermissionID(accessibility) = %q", svc)
	}
	if svc := tccServiceForPermissionID("screen_recording"); svc != "ScreenCapture" {
		t.Fatalf("tccServiceForPermissionID(screen_recording) = %q", svc)
	}
	if svc := tccServiceForPermissionID("automation"); svc != "AppleEvents" {
		t.Fatalf("tccServiceForPermissionID(automation) = %q", svc)
	}
}

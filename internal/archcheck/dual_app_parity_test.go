package archcheck

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jarvisluk/pebble-kit/checkkit"
)

func TestPlatformCapabilityManifest(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	caps := checkkit.DefaultDualAppCapabilities()

	var lines []string
	for _, spec := range []struct {
		rel   string
		isIOS bool
	}{
		{"apps/apple/Info.plist", true},
		{"apps/apple/Info-macOS.plist", false},
	} {
		findings, err := checkkit.CheckAppleInfoPlistCapabilities(filepath.Join(root, spec.rel), caps.Apple, spec.isIOS)
		if err != nil {
			t.Fatalf("check %s: %v", spec.rel, err)
		}
		for _, f := range findings {
			lines = append(lines, f.String())
		}
	}

	mFindings, err := checkkit.CheckAndroidManifestCapabilities(
		filepath.Join(root, "apps/android/app/src/main/AndroidManifest.xml"),
		caps.Android,
	)
	if err != nil {
		t.Fatalf("check AndroidManifest.xml: %v", err)
	}
	for _, f := range mFindings {
		lines = append(lines, f.String())
	}

	if len(lines) > 0 {
		t.Fatalf("dual-app platform capability violations:\n%s", strings.Join(lines, "\n"))
	}
}

func TestNoDriftedKitCopies(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	var lines []string
	for _, spec := range []struct {
		relDir string
		imp    string
		exts   []string
	}{
		{"internal/desktop", "github.com/jarvisluk/pebble-kit/desktop", []string{".go", ".h", ".m"}},
		{"internal/vault", "github.com/jarvisluk/pebble-kit/vault", []string{".go"}},
	} {
		findings, err := checkkit.CheckKitAliasDir(filepath.Join(root, spec.relDir), spec.imp, spec.exts)
		if err != nil {
			t.Fatalf("check %s: %v", spec.relDir, err)
		}
		for _, f := range findings {
			lines = append(lines, f.String())
		}
	}
	if len(lines) > 0 {
		t.Fatalf("drifted pebble-kit copies detected:\n%s", strings.Join(lines, "\n"))
	}
}

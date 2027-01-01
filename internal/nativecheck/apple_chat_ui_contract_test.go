package nativecheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAppleChatUIAndComposerGhostContract locks key Apple chat UI accessibility IDs,
// composer ghost prediction safe-area clamping helpers, and offline StubHubServer wiring
// so refactors cannot silently break UI regression coverage.
func TestAppleChatUIAndComposerGhostContract(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)

	// 1. Bubble collapse/expand toggle ID must stay wired between UI test and production source.
	foldTestPath := filepath.Join(root, "apps", "apple", "PebbleUITests", "PebbleBubbleFoldUITests.swift")
	foldTestSrc, err := os.ReadFile(foldTestPath)
	if err != nil {
		t.Fatalf("read %s: %v", foldTestPath, err)
	}
	if !strings.Contains(string(foldTestSrc), `"chat.bubble.expandToggle"`) {
		t.Fatalf("%s must assert chat.bubble.expandToggle", foldTestPath)
	}

	// 2. Composer ghost prediction clamping & accessibility IDs in Platform.swift.
	platformPath := filepath.Join(root, "apps", "apple", "Pebble", "Platform.swift")
	platformSrc, err := os.ReadFile(platformPath)
	if err != nil {
		t.Fatalf("read %s: %v", platformPath, err)
	}
	pText := string(platformSrc)
	for _, needle := range []string{
		"static let ghostMaxLines",
		"static func ghostButtonsTopInset(",
		`"chat.composer.ghost"`,
		`"chat.composer.ghostAccept"`,
		`"chat.composer.ghostDismiss"`,
	} {
		if !strings.Contains(pText, needle) {
			t.Fatalf("apps/apple/Pebble/Platform.swift missing required ghost prediction contract token: %s", needle)
		}
	}

	// 3. Offline StubHubServer must exist for deterministic XCUITests.
	stubPath := filepath.Join(root, "apps", "apple", "PebbleUITests", "StubHubServer.swift")
	if _, err := os.Stat(stubPath); err != nil {
		t.Fatalf("expected deterministic offline UI test stub %s: %v", stubPath, err)
	}
}

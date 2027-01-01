package webcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsCaptionMaximizeRestoreIconVisibility(t *testing.T) {
	cssPath := filepath.Join(repoRoot(t), "web", "src", "styles", "layout.css")
	raw, err := os.ReadFile(cssPath)
	if err != nil {
		t.Fatalf("read %s: %v", cssPath, err)
	}
	css := string(raw)

	// .win-caption-btn svg sets display: block with specificity (0,1,1), so the
	// maximize/restore toggle rules must use at least (0,2,0) to prevent both
	// icons from rendering overlapping in the top-right corner on Windows.
	required := []string{
		".win-titlebar {",
		"--win-titlebar-h: 32px;",
		".win-titlebar-drag {",
		".win-caption-btn {",
		".win-caption-btn .win-icon-restore { display: none; }",
		"html.win-maximized .win-caption-btn .win-icon-max { display: none; }",
		"html.win-maximized .win-caption-btn .win-icon-restore { display: block; }",
	}
	for _, rule := range required {
		if !strings.Contains(css, rule) {
			t.Errorf("layout.css missing required canonical Windows caption rule: %s", rule)
		}
	}

	// Guard against drifted legacy .win-cap-* selectors or old right-padding header avoidance returning in layout.css.
	forbidden := []string{
		".win-cap-btn",
		".win-cap-close",
		".win-cap-max",
		".win-cap-restore",
		"padding-right: 146px",
	}
	for _, sel := range forbidden {
		if strings.Contains(css, sel) {
			t.Errorf("layout.css must use dedicated .win-titlebar and canonical .win-caption-* selectors without right-avoidance hacks, found legacy %s", sel)
		}
	}
}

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

	// .win-cap-btn svg sets display: block with specificity (0,1,1), so the
	// maximize/restore toggle rules must use at least (0,2,0) to prevent both
	// icons from rendering overlapping in the top-right corner on Windows.
	required := []string{
		".win-cap-btn .win-cap-restore { display: none; }",
		"html.win-maximized .win-cap-btn .win-cap-max { display: none; }",
		"html.win-maximized .win-cap-btn .win-cap-restore { display: block; }",
	}
	for _, rule := range required {
		if !strings.Contains(css, rule) {
			t.Errorf("layout.css missing required Windows caption icon toggle rule: %s", rule)
		}
	}
}

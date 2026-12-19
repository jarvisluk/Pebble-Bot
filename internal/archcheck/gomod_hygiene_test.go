package archcheck

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Temporary Expand→Migrate→Contract allowlist for pre-existing sibling replace.
// Remove once all CI/release workflows configure GOPRIVATE + deploy-key SSH insteadOf
// and verify zero-sibling-checkout builds.
var legacyRelativeGoModReplaces = map[string]bool{
	"github.com/jarvisluk/pebble-kit => ../pebble-kit": true,
}

func checkGoModRelativeReplaces(content string, strict bool) []string {
	var violations []string
	inReplaceBlock := false
	for idx, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if hash := strings.Index(line, "//"); hash >= 0 {
			line = strings.TrimSpace(line[:hash])
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "replace (") || line == "replace(" {
			inReplaceBlock = true
			continue
		}
		if inReplaceBlock && line == ")" {
			inReplaceBlock = false
			continue
		}
		var directive string
		if strings.HasPrefix(line, "replace ") {
			directive = strings.TrimSpace(strings.TrimPrefix(line, "replace "))
		} else if inReplaceBlock {
			directive = line
		} else {
			continue
		}
		parts := strings.SplitN(directive, "=>", 2)
		if len(parts) != 2 {
			continue
		}
		target := strings.TrimSpace(parts[1])
		if strings.HasPrefix(target, "../") || strings.HasPrefix(target, "./") || target == ".." || target == "." {
			canonical := strings.TrimSpace(parts[0]) + " => " + target
			if !strict && legacyRelativeGoModReplaces[canonical] {
				continue
			}
			violations = append(violations, fmt.Sprintf("go.mod:%d: forbidden relative replace directive %q (use go.work for local cross-repo dev)", idx+1, canonical))
		}
	}
	return violations
}

func TestGoModNoNewRelativeReplace(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	strict := os.Getenv("PEBBLE_STRICT_GOMOD") == "1"
	if violations := checkGoModRelativeReplaces(string(raw), strict); len(violations) > 0 {
		t.Fatalf("go.mod relative replace check failed (strict=%v):\n%s", strict, strings.Join(violations, "\n"))
	}
}

func TestGoModRelativeReplaceMatcher(t *testing.T) {
	t.Parallel()
	sample := `module example.com/app
replace github.com/jarvisluk/pebble-kit => ../pebble-kit
replace (
	example.com/other => ../other-repo
)
`
	if got := checkGoModRelativeReplaces(sample, false); len(got) != 1 {
		t.Fatalf("expected 1 non-allowlisted violation, got %v", got)
	}
	if got := checkGoModRelativeReplaces(sample, true); len(got) != 2 {
		t.Fatalf("expected 2 violations in strict mode, got %v", got)
	}
}

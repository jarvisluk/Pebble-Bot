package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bot-hub/internal/config"
	"bot-hub/internal/mcp"
	"bot-hub/internal/pebbleapi"
)

func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not locate repo root containing go.mod")
		}
		dir = parent
	}
}

func TestDocsAndToolSurfaceConsistency(t *testing.T) {
	root := findRepoRoot(t)
	readmeENBytes, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	readmeZHBytes, err := os.ReadFile(filepath.Join(root, "README.zh-CN.md"))
	if err != nil {
		t.Fatalf("read README.zh-CN.md: %v", err)
	}

	docs := map[string]string{
		"PEBBLE.md":    config.PlatformInstructionsText(),
		"SKILL.md":     config.PebbleSetupSkillText(),
		"README.md":    string(readmeENBytes),
		"README.zh-CN": string(readmeZHBytes),
	}

	coreTools := mcp.CoreToolNames()
	if len(coreTools) == 0 {
		t.Fatal("mcp.CoreToolNames() must not be empty")
	}
	for _, tool := range coreTools {
		for docName, body := range docs {
			if !strings.Contains(body, tool) {
				t.Errorf("%s is missing core MCP tool %q", docName, tool)
			}
		}
	}

	usage := usageText()
	for _, group := range APICommandGroups() {
		needle := "pebble " + group
		if !strings.Contains(usage, needle) {
			t.Errorf("usageText() is missing CLI group %q", needle)
		}
		if !strings.Contains(docs["PEBBLE.md"], needle) {
			t.Errorf("PEBBLE.md is missing CLI group %q", needle)
		}
		if !strings.Contains(docs["SKILL.md"], needle) {
			t.Errorf("SKILL.md is missing CLI group %q", needle)
		}
	}

	toolToCap := map[string]pebbleapi.Capability{
		"node_exec":        pebbleapi.CapNodeExec,
		"node_file":        pebbleapi.CapNodeFile,
		"request_takeover": pebbleapi.CapDesktopTakeover,
		"request_secret":   pebbleapi.CapSecretRequest,
	}
	cuTools := mcp.ComputerUseToolNames()
	cuCaps := pebbleapi.ComputerUseCapabilities()
	if len(cuTools) != len(cuCaps) {
		t.Fatalf("computer_use allowlist drift: MCP tools=%v vs pebbleapi caps=%v", cuTools, cuCaps)
	}
	capSet := make(map[pebbleapi.Capability]bool, len(cuCaps))
	for _, c := range cuCaps {
		capSet[c] = true
	}
	for _, tool := range cuTools {
		capKind, ok := toolToCap[tool]
		if !ok || !capSet[capKind] {
			t.Fatalf("MCP computer_use tool %q has no matching pebbleapi capability in %v", tool, cuCaps)
		}
	}

	for docName, body := range docs {
		if strings.Contains(body, "node_desktop") {
			t.Errorf("%s still contains stale reference to node_desktop", docName)
		}
	}

	const maxPebbleMDChars = 4500
	if got := len(docs["PEBBLE.md"]); got > maxPebbleMDChars {
		t.Errorf("PEBBLE.md grew to %d chars (budget <= %d); keep detailed flags in `pebble --help`", got, maxPebbleMDChars)
	}
	const maxSetupSkillChars = 10000
	if got := len(docs["SKILL.md"]); got > maxSetupSkillChars {
		t.Errorf("pebble-setup SKILL.md grew to %d chars (budget <= %d); keep detailed flags in `pebble --help`", got, maxSetupSkillChars)
	}
}

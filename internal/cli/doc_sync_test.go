package cli

import (
	"bot-hub/internal/config"
	"bot-hub/internal/mcp"
	"bot-hub/internal/pebbleapi"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	tbFailIf(t, err != nil, "getwd: %v", err)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		tbFailNowIf(t, parent == dir, "could not locate repo root containing go.mod")
		dir = parent
	}
}
func TestDocsAndToolSurfaceConsistency(t *testing.T) {
	root := findRepoRoot(t)
	readmeENBytes, readmeZHBytes := tbVal(os.ReadFile(filepath.Join(root, "README.md")))(t, "read README.md: %v"), tbVal(os.ReadFile(filepath.Join(root, "README.zh-CN.md")))(t, "read README.zh-CN.md: %v")
	docs, coreTools := map[string]string{"PEBBLE.md": config.PlatformInstructionsText(), "SKILL.md": config.PebbleSetupSkillText(), "README.md": string(readmeENBytes), "README.zh-CN": string(readmeZHBytes)}, mcp.CoreToolNames()
	tbFailNowIf(t, len(coreTools) == 0, "mcp.CoreToolNames() must not be empty")
	for _, tool := range coreTools {
		for docName, body := range docs {
			tbErrIf(t, !strings.Contains(body, tool), "%s is missing core MCP tool %q", docName, tool)
		}
	}
	usage := usageText()
	for _, group := range APICommandGroups() {
		needle := "pebble " + group
		tbErrIf(t, !strings.Contains(usage, needle), "usageText() is missing CLI group %q", needle)
		tbErrIf(t, !strings.Contains(docs["PEBBLE.md"], needle), "PEBBLE.md is missing CLI group %q", needle)
		tbErrIf(t, !strings.Contains(docs["SKILL.md"], needle), "SKILL.md is missing CLI group %q", needle)
	}
	toolToCap, cuTools, cuCaps := map[string]pebbleapi.Capability{"node_exec": pebbleapi.CapNodeExec, "node_file": pebbleapi.CapNodeFile, "request_takeover": pebbleapi.CapDesktopTakeover, "request_secret": pebbleapi.CapSecretRequest, "send_card": pebbleapi.CapCardSend}, mcp.ComputerUseToolNames(), pebbleapi.ComputerUseCapabilities()
	tbFailIf(t, len(cuTools) != len(cuCaps), "computer_use allowlist drift: MCP tools=%v vs pebbleapi caps=%v", cuTools, cuCaps)
	capSet := make(map[pebbleapi.Capability]bool, len(cuCaps))
	for _, c := range cuCaps {
		capSet[c] = true
	}
	for _, tool := range cuTools {
		capKind, ok := toolToCap[tool]
		tbFailIf(t, !ok || !capSet[capKind], "MCP computer_use tool %q has no matching pebbleapi capability in %v", tool, cuCaps)
	}
	for docName, body := range docs {
		tbErrIf(t, strings.Contains(body, "node_desktop"), "%s still contains stale reference to node_desktop", docName)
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

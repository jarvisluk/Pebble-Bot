package cli

import (
	"bot-hub/internal/config"
	"bot-hub/internal/mcp"
	"bot-hub/internal/pebbleapi"
	"github.com/jarvisluk/pebble-kit/checkkit"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var refModuleLinkRe = regexp.MustCompile(`references/[a-zA-Z0-9._-]+\.md`)

func findRepoRoot(t *testing.T) string {
	t.Helper()
	root, err := checkkit.FindRepoRoot(".")
	tbFailIf(t, err != nil, "find repo root: %v", err)
	return root
}

func TestDocsAndToolSurfaceConsistency(t *testing.T) {
	t.Parallel()
	root := findRepoRoot(t)
	readmeENBytes, readmeZHBytes := tbVal(os.ReadFile(filepath.Join(root, "README.md")))(t, "read README.md: %v"), tbVal(os.ReadFile(filepath.Join(root, "README.zh-CN.md")))(t, "read README.zh-CN.md: %v")

	pebbleCore := config.PlatformInstructionsText()
	setupCore := config.PebbleSetupSkillText()
	refFiles := config.PebbleSetupReferenceFiles()
	setupCorpus := config.PebbleSetupDocsText()
	pebbleCorpus := pebbleCore + "\n" + setupCorpus

	// Verify referenced modules exist on disk, embed cleanly, and have no orphans.
	tbFailNowIf(t, len(refFiles) == 0, "expected embedded pebble-setup reference modules")
	refsDir := filepath.Join(root, "internal", "config", "skills", "pebble-setup", "references")
	diskEntries := tbVal(os.ReadDir(refsDir))(t, "read references dir: %v")
	diskSet := map[string]bool{}
	for _, entry := range diskEntries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		rel := "references/" + entry.Name()
		diskSet[rel] = true
		_, embedded := refFiles[rel]
		tbErrIf(t, !embedded, "reference module %s exists on disk but is not embedded by config.PebbleSetupReferenceFiles()", rel)
	}
	for rel := range refFiles {
		tbErrIf(t, !diskSet[rel], "embedded reference module %s is missing on disk at %s", rel, filepath.Join(refsDir, filepath.Base(rel)))
	}
	linkedRefs := map[string]bool{}
	for _, match := range refModuleLinkRe.FindAllString(setupCore, -1) {
		linkedRefs[match] = true
		_, ok := refFiles[match]
		tbErrIf(t, !ok, "pebble-setup SKILL.md links to missing reference module %q", match)
	}
	for rel := range refFiles {
		tbErrIf(t, !linkedRefs[rel], "embedded reference module %q is not linked from pebble-setup SKILL.md", rel)
	}

	// Tool-surface consistency runs across core routers + referenced modules.
	docs, coreTools := map[string]string{
		"PEBBLE.md+refs": pebbleCorpus,
		"SKILL.md+refs":  setupCorpus,
		"README.md":      string(readmeENBytes),
		"README.zh-CN":   string(readmeZHBytes),
	}, mcp.CoreToolNames()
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
		tbErrIf(t, !strings.Contains(pebbleCorpus, needle), "PEBBLE.md (+ referenced modules) is missing CLI group %q", needle)
		tbErrIf(t, !strings.Contains(setupCorpus, needle), "pebble-setup SKILL.md (+ referenced modules) is missing CLI group %q", needle)
	}
	toolToCap, cuTools, cuCaps := map[string]pebbleapi.Capability{
		"node_exec":         pebbleapi.CapNodeExec,
		"node_file":         pebbleapi.CapNodeFile,
		"request_takeover":  pebbleapi.CapDesktopTakeover,
		"request_secret":    pebbleapi.CapSecretRequest,
		"send_card":         pebbleapi.CapCardSend,
		"list_vault_items":  pebbleapi.CapVaultList,
		"use_vault_item":    pebbleapi.CapVaultUse,
		"use_vault_passkey":  pebbleapi.CapVaultPasskey,
		"get_vault_otp":      pebbleapi.CapVaultOTP,
		"propose_vault_save": pebbleapi.CapVaultPropose,
	}, mcp.ComputerUseToolNames(), pebbleapi.ComputerUseCapabilities()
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
	for rel, body := range refFiles {
		tbErrIf(t, strings.Contains(body, "node_desktop"), "pebble-setup %s still contains stale reference to node_desktop", rel)
	}

	// Core routers stay lean within budget.
	const maxPebbleMDChars = 4500
	if got := len(pebbleCore); got > maxPebbleMDChars {
		t.Errorf("PEBBLE.md grew to %d chars (budget <= %d); move detail into pebble-setup/references/*.md or `pebble --help`", got, maxPebbleMDChars)
	}
	const maxSetupSkillChars = 10000
	if got := len(setupCore); got > maxSetupSkillChars {
		t.Errorf("pebble-setup SKILL.md grew to %d chars (budget <= %d); move detail into references/*.md or `pebble --help`", got, maxSetupSkillChars)
	}
}

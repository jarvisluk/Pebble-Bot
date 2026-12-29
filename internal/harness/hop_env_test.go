package harness

import (
	"bot-hub/internal/config"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func envSliceMap(env []string) map[string]string {
	out := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

func TestPooledHarnessEnvStripsHopVarsAcrossAllSpawnHelpers(t *testing.T) {
	t.Setenv("PEBBLE_HOP", "4")
	t.Setenv("BOT_HUB_HOP", "3")

	ws := t.TempDir()
	pooledOpts := RunOptions{
		Bot: config.BotConfig{
			ID:        "prism",
			Workspace: ws,
			Env:       map[string]string{"PEBBLE_HOP": "4", "BOT_HUB_HOP": "4", "CUSTOM_KEEP": "yes"},
		},
		ExtraEnv: map[string]string{
			"PEBBLE_URL":    "http://127.0.0.1:3789",
			"PEBBLE_BOT_ID": "prism",
			"PEBBLE_HOP":    "4",
			"BOT_HUB_HOP":   "4",
		},
		MCPCommand: []string{"pebble", "mcp"},
		MCPEnv: map[string]string{
			"PEBBLE_API_TOKEN": "tok-1",
			"PEBBLE_HOP":       "4",
			"BOT_HUB_HOP":      "4",
		},
	}

	// 1. procEnv (used by claude, codex, pi, dsh, agy, and all ACP harnesses) must strip hop vars for pooled runs.
	cmd := exec.Command("true")
	gotPooled := envSliceMap(procEnv(cmd, pooledOpts))
	if _, ok := gotPooled["PEBBLE_HOP"]; ok {
		t.Fatalf("pooled procEnv leaked PEBBLE_HOP=%q", gotPooled["PEBBLE_HOP"])
	}
	if _, ok := gotPooled["BOT_HUB_HOP"]; ok {
		t.Fatalf("pooled procEnv leaked BOT_HUB_HOP=%q", gotPooled["BOT_HUB_HOP"])
	}
	if gotPooled["CUSTOM_KEEP"] != "yes" || gotPooled["PEBBLE_BOT_ID"] != "prism" {
		t.Fatalf("pooled procEnv dropped non-hop vars: %+v", gotPooled)
	}

	// 2. effectiveMCPEnv + acpMCPServers + codexMCPConfigArgs + writeMCPConfigFile must strip hop vars for pooled runs.
	effMCP := effectiveMCPEnv(pooledOpts)
	if _, ok := effMCP["PEBBLE_HOP"]; ok {
		t.Fatalf("effectiveMCPEnv leaked PEBBLE_HOP=%q", effMCP["PEBBLE_HOP"])
	}
	if _, ok := effMCP["BOT_HUB_HOP"]; ok {
		t.Fatalf("effectiveMCPEnv leaked BOT_HUB_HOP=%q", effMCP["BOT_HUB_HOP"])
	}
	if effMCP["PEBBLE_API_TOKEN"] != "tok-1" {
		t.Fatalf("effectiveMCPEnv dropped PEBBLE_API_TOKEN: %+v", effMCP)
	}

	acpServers := acpMCPServers(pooledOpts)
	rawACP, _ := json.Marshal(acpServers)
	if strings.Contains(string(rawACP), "PEBBLE_HOP") || strings.Contains(string(rawACP), "BOT_HUB_HOP") {
		t.Fatalf("acpMCPServers leaked hop env into pooled MCP config: %s", rawACP)
	}

	_, codexKeys := codexMCPConfigArgs(pooledOpts)
	for _, k := range codexKeys {
		if isHopEnvKey(k) {
			t.Fatalf("codexMCPConfigArgs leaked hop env key %q into pooled MCP config", k)
		}
	}

	mcpCfgPath := filepath.Join(ws, "mcp.json")
	if err := upsertMCPConfigWithTimeout(mcpCfgPath, pooledOpts, 0); err != nil {
		t.Fatalf("upsertMCPConfigWithTimeout: %v", err)
	}
	rawMCPCfg, err := os.ReadFile(mcpCfgPath)
	if err != nil {
		t.Fatalf("read mcp.json: %v", err)
	}
	if strings.Contains(string(rawMCPCfg), "PEBBLE_HOP") || strings.Contains(string(rawMCPCfg), "BOT_HUB_HOP") {
		t.Fatalf("upsertMCPConfigWithTimeout leaked hop env into pooled MCP config: %s", rawMCPCfg)
	}

	// 3. OpenCode shared/pooled env + config JSON must strip hop vars.
	oc := NewOpenCodeHarnessWithDB("", filepath.Join(ws, "opencode.db"))
	defer oc.Close()
	gotOC := envSliceMap(oc.opencodeEnv(nil))
	if _, ok := gotOC["PEBBLE_HOP"]; ok {
		t.Fatalf("opencodeEnv leaked PEBBLE_HOP=%q", gotOC["PEBBLE_HOP"])
	}
	if _, ok := gotOC["BOT_HUB_HOP"]; ok {
		t.Fatalf("opencodeEnv leaked BOT_HUB_HOP=%q", gotOC["BOT_HUB_HOP"])
	}
	ocTmpDir, _, ocCfgBytes, err := buildIsolatedOpenCodeConfig(pooledOpts)
	if err != nil {
		t.Fatalf("buildIsolatedOpenCodeConfig: %v", err)
	}
	if ocTmpDir != "" {
		defer os.RemoveAll(ocTmpDir)
	}
	if strings.Contains(string(ocCfgBytes), "PEBBLE_HOP") || strings.Contains(string(ocCfgBytes), "BOT_HUB_HOP") {
		t.Fatalf("buildIsolatedOpenCodeConfig leaked hop env: %s", ocCfgBytes)
	}

	// 4. Isolated single-task (NoPool / Ephemeral) runs MUST keep PEBBLE_HOP for that task.
	taskOpts := pooledOpts
	taskOpts.NoPool = true
	gotTask := envSliceMap(procEnv(exec.Command("true"), taskOpts))
	if gotTask["PEBBLE_HOP"] != "4" {
		t.Fatalf("expected isolated task procEnv PEBBLE_HOP=4, got %q", gotTask["PEBBLE_HOP"])
	}
	if effectiveMCPEnv(taskOpts)["PEBBLE_HOP"] != "4" {
		t.Fatalf("expected isolated task effectiveMCPEnv PEBBLE_HOP=4, got %q", effectiveMCPEnv(taskOpts)["PEBBLE_HOP"])
	}

	// 5. Pool env digest must ignore both PEBBLE_HOP and BOT_HUB_HOP.
	otherHop := pooledOpts
	otherHop.ExtraEnv = map[string]string{
		"PEBBLE_URL":    "http://127.0.0.1:3789",
		"PEBBLE_BOT_ID": "prism",
		"PEBBLE_HOP":    "0",
		"BOT_HUB_HOP":   "0",
	}
	otherHop.MCPEnv = map[string]string{
		"PEBBLE_API_TOKEN": "tok-1",
		"PEBBLE_HOP":       "0",
		"BOT_HUB_HOP":      "0",
	}
	if poolEnvDigest(pooledOpts) != poolEnvDigest(otherHop) {
		t.Fatal("poolEnvDigest must treat PEBBLE_HOP and BOT_HUB_HOP as transient")
	}
}

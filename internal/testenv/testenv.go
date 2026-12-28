package testenv

import (
	"os"
	"strings"
)

func isHelperSubprocess() bool {
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || strings.TrimSpace(v) == "" {
			continue
		}
		if strings.HasPrefix(k, "PEBBLE_TEST_") && strings.HasSuffix(k, "_HELPER") {
			return true
		}
	}
	return false
}

// ScrubHostEnv unsets proxy and live Pebble Hub/Bot/Task runtime environment
// variables that unit tests can inherit when invoked by a running Pebble bot
// or sub-bot, preventing tests from hitting a live Hub (e.g. 127.0.0.1:3789)
// or mutating live bot sessions.
//
// When invoked inside a Go test re-exec helper subprocess (indicated by any
// non-empty PEBBLE_TEST_*_HELPER env var), scrubbing is skipped so the helper
// preserves the exact scoped environment deliberately injected by its parent test.
func ScrubHostEnv() {
	if isHelperSubprocess() {
		return
	}
	for _, k := range []string{
		"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY",
		"http_proxy", "https_proxy", "all_proxy",
		"PEBBLE_URL", "BOT_HUB_URL", "PEBBLE_HUB_URL",
		"PEBBLE_BOT_ID", "BOT_HUB_BOT_ID",
		"PEBBLE_CONFIG", "BOT_HUB_CONFIG",
		"PEBBLE_API_TOKEN", "BOT_HUB_API_TOKEN",
		"PEBBLE_API_TOKEN_FILE", "BOT_HUB_API_TOKEN_FILE",
		"PEBBLE_MCP_ROLE", "BOT_HUB_MCP_ROLE",
		"PEBBLE_MCP_TOOLSET", "BOT_HUB_MCP_TOOLSET",
		"PEBBLE_COORDINATOR_CAN_APPROVE",
		"PEBBLE_HOP", "BOT_HUB_HOP",
		"PEBBLE_TASK_ID", "PEBBLE_TASK_KIND", "PEBBLE_REPLY_TO_BOT_ID",
		"PEBBLE_PROJECT_ID", "PEBBLE_DEVICE_ID",
		"PEBBLE_RIPPLE_ID", "PEBBLE_RIPPLE_ALIAS", "PEBBLE_RIPPLE_ROLE",
		"PEBBLE_STAGE_TERMINAL", "PEBBLE_STAGE_BOT_ID", "PEBBLE_STAGE_TASK_ID",
		"PEBBLE_PROJECT_TARGET",
		"PEBBLE_PLACEMENT_MODE", "PEBBLE_BRAIN_PEER_ID", "PEBBLE_HANDS_PEER_ID",
		"PEBBLE_TARGET_DEVICE_ID", "PEBBLE_TARGET_WORKSPACE_ID", "PEBBLE_TARGET_WORKDIR",
		"PEBBLE_REMOTE_DESKTOP_URL", "PEBBLE_REMOTE_DESKTOP_TOKEN_FILE",
		"PEBBLE_RELAY_TOKEN", "PEBBLE_WEBHOOK_SECRET", "BOT_HUB_WEBHOOK_SECRET",
		"PEBBLE_GITHUB_TOKEN",
		"PEBBLE_AGENT_VAULT_TOKEN_FILE",
		"PEBBLE_MCP_CALL_NONCE", "PEBBLE_MCP_HOP_COUNT",
		"PEBBLE_MCP_EXTERNAL_ALLOW", "PEBBLE_MCP_EXTERNAL_DENY",
		"PEBBLE_MCP_EXTERNAL_STRICT", "PEBBLE_MCP_HOST_CONFIG",
		"PEBBLE_MCP_EXTERNAL_EAGER",
		"PEBBLE_DATA_DIR", "BOT_HUB_DATA_DIR",
		"PEBBLE_AGY_GEMINI_DIR", "PEBBLE_WEB_DIST_DIR",
		"PEBBLE_SKILL_INJECT", "BOT_HUB_SKILL_INJECT",
		"PEBBLE_HARNESS_IDLE_MINUTES", "BOT_HUB_HARNESS_IDLE_MINUTES",
		"PEBBLE_DESKTOP_V2",
		"PEBBLE_LLAMA_SERVER_BIN", "PEBBLE_LLAMA_DOWNLOAD_URL",
		"PEBBLE_BROWSER_CDP", "PEBBLE_BROWSER_DIALOG",
		"PEBBLE_BROWSER_EXECUTABLE_PATH", "PEBBLE_BROWSER_IDLE_TIMEOUT",
		"PEBBLE_BROWSER_PROFILE", "PEBBLE_BROWSER_SESSION", "PEBBLE_BROWSER_STATE_DIR",
		"PEBBLE_UPDATE_REPO", "PEBBLE_UPDATE_MANIFEST_URL", "PEBBLE_UPDATE_WEB_URL",
		"PEBBLE_UPDATE_API_URL", "PEBBLE_UPDATE_DOWNLOAD_BASE",
		"PEBBLE_UPDATE_MANIFEST_PUBKEYS", "PEBBLE_UPDATE_REQUIRE_SIGNATURE",
		"PEBBLE_UPDATE_DISABLE_AUTO", "PEBBLE_UPDATE_STATE_DIR",
		"PEBBLE_SELF_UPDATE_TARGET",
	} {
		_ = os.Unsetenv(k)
	}
	_ = os.Setenv("NO_PROXY", "*")
	_ = os.Setenv("no_proxy", "*")
	_ = os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	_ = os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
}

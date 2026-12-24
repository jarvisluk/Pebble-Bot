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
		"PEBBLE_TASK_ID", "PEBBLE_TASK_KIND",
		"PEBBLE_PROJECT_ID", "PEBBLE_DEVICE_ID",
		"PEBBLE_RIPPLE_ID", "PEBBLE_RIPPLE_ALIAS",
		"PEBBLE_AGENT_VAULT_TOKEN_FILE",
	} {
		_ = os.Unsetenv(k)
	}
	_ = os.Setenv("NO_PROXY", "*")
	_ = os.Setenv("no_proxy", "*")
}

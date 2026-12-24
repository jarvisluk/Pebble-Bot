package testenv

import (
	"os"
	"testing"
)

func TestScrubHostEnvClearsLivePebbleVarsAndPreservesTestFlags(t *testing.T) {
	t.Setenv("PEBBLE_URL", "http://127.0.0.1:3789")
	t.Setenv("PEBBLE_BOT_ID", "forge")
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_live")
	t.Setenv("PEBBLE_TASK_ID", "tsk_live")
	t.Setenv("BOT_HUB_URL", "http://127.0.0.1:3789")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:7890")
	t.Setenv("PEBBLE_RIPPLE_ROLE", "coordinator")
	t.Setenv("PEBBLE_STAGE_TERMINAL", "1")
	t.Setenv("PEBBLE_PLACEMENT_MODE", "remote")
	t.Setenv("PEBBLE_REMOTE_DESKTOP_URL", "http://127.0.0.1:9999")
	t.Setenv("PEBBLE_MCP_CALL_NONCE", "nonce-1")
	t.Setenv("PEBBLE_DATA_DIR", "/tmp/live-data")
	t.Setenv("PEBBLE_BROWSER_CDP", "http://127.0.0.1:9222")
	t.Setenv("PEBBLE_UPDATE_REPO", "evil/repo")
	t.Setenv("PEBBLE_GITHUB_TOKEN", "ghp_live")
	t.Setenv("BOT_HUB_WEBHOOK_SECRET", "whsec_live")
	t.Setenv("PEBBLE_TEST_CUSTOM_FLAG", "keep-me")
	t.Setenv("PEBBLE_REQUIRE_WEB_DIST", "1")

	ScrubHostEnv()

	for _, k := range []string{
		"PEBBLE_URL", "PEBBLE_BOT_ID", "PEBBLE_API_TOKEN", "PEBBLE_TASK_ID",
		"BOT_HUB_URL", "HTTP_PROXY",
		"PEBBLE_RIPPLE_ROLE", "PEBBLE_STAGE_TERMINAL", "PEBBLE_PLACEMENT_MODE",
		"PEBBLE_REMOTE_DESKTOP_URL", "PEBBLE_MCP_CALL_NONCE", "PEBBLE_DATA_DIR",
		"PEBBLE_BROWSER_CDP", "PEBBLE_UPDATE_REPO", "PEBBLE_GITHUB_TOKEN",
		"BOT_HUB_WEBHOOK_SECRET",
	} {
		if got := os.Getenv(k); got != "" {
			t.Fatalf("expected %s cleared by ScrubHostEnv, got %q", k, got)
		}
	}
	if got := os.Getenv("PEBBLE_TEST_CUSTOM_FLAG"); got != "keep-me" {
		t.Fatalf("expected PEBBLE_TEST_CUSTOM_FLAG preserved, got %q", got)
	}
	if got := os.Getenv("PEBBLE_REQUIRE_WEB_DIST"); got != "1" {
		t.Fatalf("expected PEBBLE_REQUIRE_WEB_DIST preserved, got %q", got)
	}
	if got := os.Getenv("NO_PROXY"); got != "*" {
		t.Fatalf("expected NO_PROXY=*, got %q", got)
	}
	if got := os.Getenv("GIT_CONFIG_NOSYSTEM"); got != "1" {
		t.Fatalf("expected GIT_CONFIG_NOSYSTEM=1, got %q", got)
	}
	if got := os.Getenv("GIT_CONFIG_GLOBAL"); got != os.DevNull {
		t.Fatalf("expected GIT_CONFIG_GLOBAL=%q, got %q", os.DevNull, got)
	}
}

func TestScrubHostEnvSkipsHelperSubprocess(t *testing.T) {
	t.Setenv("PEBBLE_TEST_OC_HELPER", "1")
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_cu_scoped")
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")

	ScrubHostEnv()

	if got := os.Getenv("PEBBLE_API_TOKEN"); got != "pbl_s_cu_scoped" {
		t.Fatalf("expected helper subprocess PEBBLE_API_TOKEN preserved, got %q", got)
	}
	if got := os.Getenv("PEBBLE_MCP_ROLE"); got != "computer_use" {
		t.Fatalf("expected helper subprocess PEBBLE_MCP_ROLE preserved, got %q", got)
	}
}

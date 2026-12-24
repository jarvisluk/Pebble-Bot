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
	t.Setenv("PEBBLE_TEST_CUSTOM_FLAG", "keep-me")

	ScrubHostEnv()

	for _, k := range []string{"PEBBLE_URL", "PEBBLE_BOT_ID", "PEBBLE_API_TOKEN", "PEBBLE_TASK_ID", "BOT_HUB_URL", "HTTP_PROXY"} {
		if got := os.Getenv(k); got != "" {
			t.Fatalf("expected %s cleared by ScrubHostEnv, got %q", k, got)
		}
	}
	if got := os.Getenv("PEBBLE_TEST_CUSTOM_FLAG"); got != "keep-me" {
		t.Fatalf("expected PEBBLE_TEST_CUSTOM_FLAG preserved, got %q", got)
	}
	if got := os.Getenv("NO_PROXY"); got != "*" {
		t.Fatalf("expected NO_PROXY=*, got %q", got)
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

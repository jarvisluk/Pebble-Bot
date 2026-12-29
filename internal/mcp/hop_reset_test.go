package mcp

import (
	"testing"
)

func TestPersistentMainBotMCPServerIgnoresStaleEnvHop(t *testing.T) {
	t.Setenv("PEBBLE_HOP", "4")
	t.Setenv("BOT_HUB_HOP", "4")
	t.Setenv("PEBBLE_TASK_ID", "")

	srv := NewServerWithOptions(ServerOptions{
		HubURL:           "http://127.0.0.1:3789",
		SelfBotID:        "prism",
		Token:            "pbl_s_test_tok",
		DisableRemoteMCP: true,
	})
	defer srv.Close()

	if got := srv.client.Hop(); got != 0 {
		t.Fatalf("main-bot persistent MCP server froze PEBBLE_HOP=%d, want 0", got)
	}
}

func TestSubBotTaskMCPServerPreservesTaskEnvHop(t *testing.T) {
	t.Setenv("PEBBLE_HOP", "2")
	t.Setenv("PEBBLE_TASK_ID", "tsk_worker_123")

	srv := NewServerWithOptions(ServerOptions{
		HubURL:           "http://127.0.0.1:3789",
		SelfBotID:        "prism",
		Token:            "pbl_s_task_tok",
		DisableRemoteMCP: true,
	})
	defer srv.Close()

	if got := srv.client.Hop(); got != 2 {
		t.Fatalf("sub-bot task MCP server Hop()=%d, want 2", got)
	}
}

package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCrossBotWorkerAllowsSendMessageAndForwardsNotifyUser(t *testing.T) {
	var (
		gotOutboundBody map[string]any
		gotMessageBody  map[string]any
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/prism/outbound":
			_ = json.NewDecoder(r.Body).Decode(&gotOutboundBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"msg_out_1","media":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/prism/message":
			_ = json.NewDecoder(r.Body).Decode(&gotMessageBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"async":true,"task":{"id":"tsk_cb_1"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	// 1. Cross-bot worker (PEBBLE_TASK_ID + PEBBLE_TASK_KIND=worker + PEBBLE_REPLY_TO_BOT_ID set) MUST expose and allow send_message.
	t.Run("cross_bot_worker_allows_send_message", func(t *testing.T) {
		t.Setenv("PEBBLE_TASK_ID", "tsk_cb_worker")
		t.Setenv("PEBBLE_TASK_KIND", "worker")
		t.Setenv("PEBBLE_REPLY_TO_BOT_ID", "flint")
		t.Setenv("PEBBLE_RIPPLE_ID", "")
		cbSrv := NewServerWithOptions(ServerOptions{HubURL: ts.URL, SelfBotID: "prism", Toolset: ToolsetSlim, Cwd: t.TempDir()})
		if !cbSrv.isToolAllowedForDiscovery(context.Background(), "send_message") {
			t.Fatalf("expected send_message discoverable for cross-bot handoff worker")
		}
		vis := cbSrv.visibleTools(context.Background())
		foundSend := false
		for _, def := range vis {
			if def["name"] == "send_message" {
				foundSend = true
				break
			}
		}
		if !foundSend {
			t.Fatalf("expected send_message visible in tools/list for cross-bot handoff worker")
		}
		out, isErr := cbSrv.callTool(context.Background(), "send_message", json.RawMessage(`{"text":"请 Junrong 拍板"}`))
		if isErr || !strings.Contains(out, "msg_out_1") {
			t.Fatalf("cross-bot worker send_message failed: isErr=%v out=%q", isErr, out)
		}
		if gotOutboundBody["text"] != "请 Junrong 拍板" {
			t.Fatalf("unexpected outbound body: %#v", gotOutboundBody)
		}
	})

	// 2. Normal sub-bot worker (PEBBLE_REPLY_TO_BOT_ID == "") MUST still hide and block send_message.
	t.Run("normal_worker_blocks_send_message", func(t *testing.T) {
		t.Setenv("PEBBLE_TASK_ID", "tsk_norm_worker")
		t.Setenv("PEBBLE_TASK_KIND", "worker")
		t.Setenv("PEBBLE_REPLY_TO_BOT_ID", "")
		t.Setenv("PEBBLE_RIPPLE_ID", "")
		normSrv := NewServerWithOptions(ServerOptions{HubURL: ts.URL, SelfBotID: "prism", Toolset: ToolsetSlim, Cwd: t.TempDir()})
		if normSrv.isToolAllowedForDiscovery(context.Background(), "send_message") {
			t.Fatalf("normal sub-bot worker must NOT discover send_message")
		}
		if _, isErr := normSrv.callTool(context.Background(), "send_message", json.RawMessage(`{"text":"nope"}`)); !isErr {
			t.Fatalf("normal sub-bot worker must NOT be allowed to call send_message")
		}
	})

	// 3. Ripple member MUST still hide and block send_message even if PEBBLE_REPLY_TO_BOT_ID is set.
	t.Run("ripple_worker_blocks_send_message", func(t *testing.T) {
		t.Setenv("PEBBLE_TASK_ID", "tsk_rip_worker")
		t.Setenv("PEBBLE_TASK_KIND", "worker")
		t.Setenv("PEBBLE_REPLY_TO_BOT_ID", "flint")
		t.Setenv("PEBBLE_RIPPLE_ID", "rpl_1")
		ripSrv := NewServerWithOptions(ServerOptions{HubURL: ts.URL, SelfBotID: "prism", Toolset: ToolsetSlim, Cwd: t.TempDir()})
		if ripSrv.isToolAllowedForDiscovery(context.Background(), "send_message") {
			t.Fatalf("ripple worker must NOT discover send_message")
		}
		if _, isErr := ripSrv.callTool(context.Background(), "send_message", json.RawMessage(`{"text":"nope"}`)); !isErr {
			t.Fatalf("ripple worker must NOT be allowed to call send_message")
		}
	})

	// 4. message_bot forwards notifyUser=true to HTTP API.
	t.Run("message_bot_forwards_notify_user", func(t *testing.T) {
		t.Setenv("PEBBLE_TASK_ID", "")
		t.Setenv("PEBBLE_TASK_KIND", "")
		t.Setenv("PEBBLE_REPLY_TO_BOT_ID", "")
		t.Setenv("PEBBLE_RIPPLE_ID", "")
		mainSrv := NewServerWithOptions(ServerOptions{HubURL: ts.URL, SelfBotID: "flint", Toolset: ToolsetCore, Cwd: t.TempDir()})
		if _, isErr := mainSrv.callTool(context.Background(), "message_bot", json.RawMessage(`{"botId":"prism","message":"请找 Junrong 拍板","async":true,"notifyUser":true}`)); isErr {
			t.Fatalf("message_bot with notifyUser=true failed")
		}
		if gotMessageBody["notifyUser"] != true || gotMessageBody["async"] != true {
			t.Fatalf("expected notifyUser=true and async=true in HTTP payload, got %#v", gotMessageBody)
		}
	})
}

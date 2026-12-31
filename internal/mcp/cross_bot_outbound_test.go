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

	// 4. message_bot forwards notifyUser, mode, and replyDelivery to HTTP API and advertises replyDelivery in schema.
	t.Run("message_bot_forwards_notify_user_and_reply_delivery", func(t *testing.T) {
		t.Setenv("PEBBLE_TASK_ID", "")
		t.Setenv("PEBBLE_TASK_KIND", "")
		t.Setenv("PEBBLE_REPLY_TO_BOT_ID", "")
		t.Setenv("PEBBLE_RIPPLE_ID", "")
		mainSrv := NewServerWithOptions(ServerOptions{HubURL: ts.URL, SelfBotID: "flint", Toolset: ToolsetCore, Cwd: t.TempDir()})
		foundSchema := false
		for _, def := range toolDefinitions() {
			if def["name"] != "message_bot" {
				continue
			}
			schema, _ := def["inputSchema"].(map[string]any)
			props, _ := schema["properties"].(map[string]any)
			rdProp, ok := props["replyDelivery"].(map[string]any)
			if !ok {
				t.Fatalf("message_bot schema missing replyDelivery property: %#v", props)
			}
			enumVals, _ := rdProp["enum"].([]string)
			if len(enumVals) != 2 || enumVals[0] != "wake" || enumVals[1] != "record" {
				t.Fatalf("unexpected replyDelivery enum: %#v", rdProp["enum"])
			}
			foundSchema = true
		}
		if !foundSchema {
			t.Fatalf("message_bot schema not found in toolDefinitions()")
		}
		gotMessageBody = nil
		if _, isErr := mainSrv.callTool(context.Background(), "message_bot", json.RawMessage(`{"botId":"prism","message":"请找 Junrong 拍板","async":true,"notifyUser":true,"replyDelivery":"record"}`)); isErr {
			t.Fatalf("message_bot with notifyUser=true and replyDelivery=record failed")
		}
		if gotMessageBody["notifyUser"] != true || gotMessageBody["async"] != true || gotMessageBody["replyDelivery"] != "record" {
			t.Fatalf("expected notifyUser=true, async=true, replyDelivery=record in HTTP payload, got %#v", gotMessageBody)
		}
		if autoID, _ := gotMessageBody["clientMsgId"].(string); !strings.HasPrefix(autoID, "cb_") {
			t.Fatalf("expected auto-generated cb_ clientMsgId in HTTP payload, got %#v", gotMessageBody["clientMsgId"])
		}
		gotMessageBody = nil
		if _, isErr := mainSrv.callTool(context.Background(), "message_bot", json.RawMessage(`{"botId":"prism","message":"插话确认状态","mode":"steer","replyDelivery":"wake","clientMsgId":"explicit-idem-42"}`)); isErr {
			t.Fatalf("message_bot with mode=steer and replyDelivery=wake failed")
		}
		if gotMessageBody["mode"] != "steer" || gotMessageBody["replyDelivery"] != "wake" || gotMessageBody["clientMsgId"] != "explicit-idem-42" {
			t.Fatalf("expected mode=steer, replyDelivery=wake, clientMsgId=explicit-idem-42 in HTTP payload, got %#v", gotMessageBody)
		}
	})
}

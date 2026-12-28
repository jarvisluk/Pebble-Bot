package harness

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestPerf20261228e_ACPCommandCacheCaptureNotification(t *testing.T) {
	var cache acpCommandCache

	// Non-session/update notification must be ignored.
	cache.captureNotification("bot-a", rpcMessage{
		Method: "other/method",
		Params: json.RawMessage(`{"sessionId":"s1","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"help","description":"Show help"}]}}`),
	})
	if got := cache.get("bot-a"); len(got) != 0 {
		t.Fatalf("expected no commands for non-session/update, got %v", got)
	}

	// Regular streaming chunk must be skipped quickly without capturing.
	cache.captureNotification("bot-a", rpcMessage{
		Method: "session/update",
		Params: json.RawMessage(`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello world"}}}`),
	})
	if got := cache.get("bot-a"); len(got) != 0 {
		t.Fatalf("expected no commands for agent_message_chunk, got %v", got)
	}

	// Plain available_commands_update must be captured.
	cache.captureNotification("bot-a", rpcMessage{
		Method: "session/update",
		Params: json.RawMessage(`{"sessionId":"s1","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact","description":"Compact context"}]}}`),
	})
	if got := cache.get("bot-a"); len(got) != 1 || got[0].Name != "compact" {
		t.Fatalf("expected captured command 'compact', got %v", got)
	}

	// Unicode-escaped sessionUpdate must still fall back and be captured.
	cache.captureNotification("bot-b", rpcMessage{
		Method: "session/update",
		Params: json.RawMessage(`{"sessionId":"s2","update":{"sessionUpdate":"available\u005fcommands\u005fupdate","availableCommands":[{"name":"status","description":"Show status"}]}}`),
	})
	if got := cache.get("bot-b"); len(got) != 1 || got[0].Name != "status" {
		t.Fatalf("expected unicode-escaped command 'status', got %v", got)
	}
}

func TestPerf20261228e_ParsePiAvailableModelsEdgeCases(t *testing.T) {
	// All invalid entries should return nil, nil.
	list, names := parsePiAvailableModels([]byte(`{"models":[{"provider":"","id":"x"},{"provider":"openai","id":"   "}]}`))
	if list != nil || names != nil {
		t.Fatalf("expected nil, nil for all-invalid models, got %v, %v", list, names)
	}

	// Reasoning model with thinkingLevelMap (null disables a level, xhigh enables xhigh) + duplicate.
	raw := []byte(`{"models":[
		{"provider":"openai","id":"gpt-5","name":"GPT 5","reasoning":true,"thinkingLevelMap":{"low":null,"xhigh":{}}},
		{"provider":"openai","id":"gpt-5","name":"GPT 5","reasoning":true,"thinkingLevelMap":{"low":null,"xhigh":{}}},
		{"provider":"anthropic","id":"claude-haiku","name":"","reasoning":false}
	]}`)
	list, names = parsePiAvailableModels(raw)
	want := []string{
		"openai/gpt-5:off",
		"openai/gpt-5:minimal",
		"openai/gpt-5:medium",
		"openai/gpt-5:high",
		"openai/gpt-5:xhigh",
		"anthropic/claude-haiku",
	}
	if !slices.Equal(list, want) {
		t.Fatalf("parsePiAvailableModels list mismatch:\n got: %v\nwant: %v", list, want)
	}
	if names["openai/gpt-5:high"] != "GPT 5" {
		t.Fatalf("expected display name 'GPT 5', got %q", names["openai/gpt-5:high"])
	}
	if _, ok := names["anthropic/claude-haiku"]; ok {
		t.Fatalf("did not expect empty display name in names map")
	}
}

func BenchmarkPerf20261228e_ACPCommandCacheCaptureNotification_NonCommand(b *testing.B) {
	var cache acpCommandCache
	msg := rpcMessage{
		Method: "session/update",
		Params: json.RawMessage(`{"sessionId":"sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"streaming token chunk payload with normal text content"}}}`),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cache.captureNotification("bot-a", msg)
	}
}

func BenchmarkPerf20261228e_ACPCommandCacheCaptureNotification_LegacyUnmarshal(b *testing.B) {
	var cache acpCommandCache
	msg := rpcMessage{
		Method: "session/update",
		Params: json.RawMessage(`{"sessionId":"sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"streaming token chunk payload with normal text content"}}}`),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if params, ok := parseACPSessionUpdate(msg); ok && params.Update.SessionUpdate == "available_commands_update" {
			cache.set("bot-a", parseACPCommands(params.Update.AvailableCommands))
		}
	}
}

package harness

import (
	"strings"
	"testing"
)

func TestUnpackCallToolApprovalAndRedaction(t *testing.T) {
	scope1, sum1 := UnpackCallToolApproval("mcp__pebble__call_tool", map[string]any{
		"name":       "ext__linear__get_issue",
		"nodeId":     "mac-mini",
		"serverId":   "linear",
		"identityId": "work",
		"arguments": map[string]any{
			"id":        "LIN-42",
			"api_token": "secret-should-be-redacted",
		},
	})
	if scope1 != "call_tool:mac-mini:linear:work:get_issue" {
		t.Fatalf("unexpected scope1: %q", scope1)
	}
	if strings.Contains(sum1, "secret-should-be-redacted") || !strings.Contains(sum1, "[REDACTED]") {
		t.Fatalf("summary leaked secret or missed redaction: %q", sum1)
	}
	if !strings.Contains(sum1, "mac-mini/linear (work) -> get_issue") {
		t.Fatalf("summary missing unpacked target metadata: %q", sum1)
	}

	// Different identity must produce a distinct session approval scope key.
	scope2, _ := UnpackCallToolApproval("mcp__pebble__call_tool", map[string]any{
		"name":       "ext__linear__get_issue",
		"nodeId":     "mac-mini",
		"serverId":   "linear",
		"identityId": "personal",
	})
	if scope1 == scope2 {
		t.Fatalf("different identities must not share the same approval scope key: %q", scope1)
	}

	// Malformed payload must safely fall back without panicking.
	scopeBad, sumBad := UnpackCallToolApproval("mcp__pebble__call_tool", map[string]any{
		"name":      12345,
		"arguments": []any{"unexpected"},
	})
	if scopeBad != "mcp__pebble__call_tool" || sumBad != "" {
		t.Fatalf("unexpected fallback for malformed input: (%q, %q)", scopeBad, sumBad)
	}

	// call_tool must never be auto-treated as read-only.
	if IsReadOnlyTool(ClassifyToolKind("mcp__pebble__call_tool"), "mcp__pebble__call_tool") {
		t.Fatalf("mcp__pebble__call_tool must NOT be classified as read-only")
	}

	// SummarizeToolCall wires UnpackCallToolApproval automatically.
	title, summary := SummarizeToolCall("mcp__pebble__call_tool", map[string]any{
		"name":   "ext__github__create_issue",
		"nodeId": "predator",
	})
	if title != "call_tool:predator:github:default:create_issue" || !strings.Contains(summary, "predator/github") {
		t.Fatalf("SummarizeToolCall did not unpack call_tool: title=%q summary=%q", title, summary)
	}
}

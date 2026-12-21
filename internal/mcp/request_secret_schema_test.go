package mcp

import (
	"strings"
	"testing"
)

func TestRequestSecretSchemaExposesVaultItemIDAndForcePrompt(t *testing.T) {
	t.Parallel()
	var found map[string]any
	for _, def := range toolDefinitions() {
		if name, _ := def["name"].(string); name == "request_secret" {
			found = def
			break
		}
	}
	if found == nil {
		t.Fatal("request_secret tool definition not found")
	}
	desc, _ := found["description"].(string)
	if !strings.Contains(desc, "vaultItemId") || !strings.Contains(desc, "forcePrompt") {
		t.Fatalf("request_secret description should mention vaultItemId and forcePrompt, got %q", desc)
	}
	schema, _ := found["inputSchema"].(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	if props == nil {
		t.Fatalf("request_secret inputSchema missing properties: %#v", found)
	}
	if p, ok := props["vaultItemId"].(map[string]any); !ok || p["type"] != "string" {
		t.Fatalf("expected vaultItemId string property, got %#v", props["vaultItemId"])
	}
	if p, ok := props["forcePrompt"].(map[string]any); !ok || p["type"] != "boolean" {
		t.Fatalf("expected forcePrompt boolean property, got %#v", props["forcePrompt"])
	}
	fieldsProp, _ := props["fields"].(map[string]any)
	items, _ := fieldsProp["items"].(map[string]any)
	itemProps, _ := items["properties"].(map[string]any)
	secretProp, _ := itemProps["secret"].(map[string]any)
	secretDesc, _ := secretProp["description"].(string)
	if !strings.Contains(secretDesc, "username/email/text") || !strings.Contains(secretDesc, "password/otp/token") {
		t.Fatalf("expected fields.items.properties.secret description to document kind defaults, got %q", secretDesc)
	}
}

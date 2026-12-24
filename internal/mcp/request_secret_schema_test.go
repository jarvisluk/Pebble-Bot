package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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
	if _, hasTimeout := props["timeoutSec"]; hasTimeout {
		t.Fatalf("request_secret must not advertise timeoutSec in MCP schema: %#v", props["timeoutSec"])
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
	if p, ok := itemProps["value"].(map[string]any); !ok || p["type"] != "string" {
		t.Fatalf("expected fields.items.properties.value string property, got %#v", itemProps["value"])
	}
	if p, ok := itemProps["defaultValue"].(map[string]any); !ok || p["type"] != "string" {
		t.Fatalf("expected fields.items.properties.defaultValue string property, got %#v", itemProps["defaultValue"])
	}
}

func TestMCPRequestSecretAndVaultCheckoutForceAsyncAndIgnoreTimeoutSec(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	got := map[string]map[string]any{}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		got[r.URL.Path] = body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"pending","async":true,"secretId":"sec_1"}`))
	}))
	defer api.Close()

	botSrv := NewServer(api.URL, "lark")
	calls := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"request_secret","arguments":{"label":"X Login","timeoutSec":180,"fields":[{"name":"username","label":"Username","kind":"username","value":"alice"},{"name":"email","label":"Email","kind":"email","defaultValue":"alice@example.com"},{"name":"password","label":"Password","kind":"password"}]}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"use_vault_item","arguments":{"itemId":"vlt_1234","timeoutSec":180}}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := botSrv.ServeStdio(context.Background(), strings.NewReader(calls), &out); err != nil {
		t.Fatalf("ServeStdio(bot): %v", err)
	}

	mu.Lock()
	secBody := got["/api/bots/lark/secrets"]
	vaultBotBody := got["/api/vault/checkout"]
	delete(got, "/api/vault/checkout")
	mu.Unlock()

	if secBody == nil {
		t.Fatalf("expected POST /api/bots/lark/secrets call, got %#v", got)
	}
	if secBody["async"] != true {
		t.Fatalf("expected request_secret MCP call to set async=true, got %#v", secBody)
	}
	if ts, exists := secBody["timeoutSec"]; exists && ts != float64(0) {
		t.Fatalf("expected request_secret MCP call to strip timeoutSec, got %#v", secBody)
	}
	rawFields, _ := secBody["fields"].([]any)
	if len(rawFields) != 3 {
		t.Fatalf("expected 3 forwarded fields, got %#v", secBody["fields"])
	}
	f0, _ := rawFields[0].(map[string]any)
	f1, _ := rawFields[1].(map[string]any)
	if f0["value"] != "alice" || f1["defaultValue"] != "alice@example.com" {
		t.Fatalf("expected field value/defaultValue forwarded intact, got f0=%#v f1=%#v", f0, f1)
	}
	if vaultBotBody == nil || vaultBotBody["async"] != true {
		t.Fatalf("expected bot use_vault_item MCP call to set async=true, got %#v", vaultBotBody)
	}
	if ts, exists := vaultBotBody["timeoutSec"]; exists && ts != float64(0) {
		t.Fatalf("expected bot use_vault_item MCP call to strip timeoutSec, got %#v", vaultBotBody)
	}

	// External vault agent (no SelfBotID) must remain synchronous.
	extSrv := NewServerWithOptions(ServerOptions{HubURL: api.URL, Toolset: ToolsetVault})
	var extOut bytes.Buffer
	if err := extSrv.ServeStdio(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"use_vault_item","arguments":{"itemId":"vlt_1234","timeoutSec":180}}}`+"\n"), &extOut); err != nil {
		t.Fatalf("ServeStdio(ext): %v", err)
	}
	mu.Lock()
	vaultExtBody := got["/api/vault/checkout"]
	mu.Unlock()
	if vaultExtBody == nil {
		t.Fatal("expected external use_vault_item POST /api/vault/checkout")
	}
	if vaultExtBody["async"] == true {
		t.Fatalf("expected external agent use_vault_item to stay sync (async=false), got %#v", vaultExtBody)
	}
	if ts, exists := vaultExtBody["timeoutSec"]; exists && ts != float64(0) {
		t.Fatalf("expected external use_vault_item to strip timeoutSec, got %#v", vaultExtBody)
	}
}

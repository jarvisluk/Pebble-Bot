package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMCPVaultToolsetPasskeyAndOTP(t *testing.T) {
	t.Parallel()
	var sawPasskeyReq, sawOTPReq bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/vault/passkey/assert":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if body["rpId"] == "github.com" && body["origin"] == "https://github.com" && body["challenge"] == "Y2hhbGxlbmdl" {
				sawPasskeyReq = true
			}
			_, _ = w.Write([]byte(`{"itemId":"vlt_pk1","rpId":"github.com","credentialId":"cred_1","userHandle":"uh_1","authenticatorData":"authDataB64","clientDataJSON":"cdB64","signature":"sigB64","signCount":1}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/vault/otp":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if body["domain"] == "github.com" && body["username"] == "alice" {
				sawOTPReq = true
			}
			_, _ = w.Write([]byte(`{"itemId":"vlt_1","title":"GitHub","otpType":"totp","code":"123456","nextCode":"654321","remainingSec":18,"period":30,"recoveryCodesCount":4}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"use_vault_passkey","arguments":{"rpId":"github.com","origin":"https://github.com","challenge":"Y2hhbGxlbmdl"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_vault_otp","arguments":{"domain":"github.com","username":"alice"}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "ops", Toolset: ToolsetVault})
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	byID, _ := responsesByID(t, out.String())
	assertToolSetEquals(t, parseListedToolNames(t, byID["1"]), []string{"list_vault_items", "use_vault_item", "use_vault_passkey", "get_vault_otp"})

	if !sawPasskeyReq {
		t.Fatalf("expected use_vault_passkey to call /api/vault/passkey/assert")
	}
	if !strings.Contains(byID["2"], "sigB64") || strings.Contains(byID["2"], `"isError":true`) {
		t.Fatalf("unexpected use_vault_passkey response: %s", byID["2"])
	}
	if !sawOTPReq {
		t.Fatalf("expected get_vault_otp to call /api/vault/otp")
	}
	if !strings.Contains(byID["3"], "123456") || !strings.Contains(byID["3"], "654321") || strings.Contains(byID["3"], `"isError":true`) {
		t.Fatalf("unexpected get_vault_otp response: %s", byID["3"])
	}
}

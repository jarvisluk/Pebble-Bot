package mcp

import (
	"bot-hub/internal/pebbleapi"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
)

const ToolsetVault = "vault"

func VaultToolNames() []string {
	return []string{"list_vault_items", "use_vault_item", "use_vault_passkey", "get_vault_otp", "propose_vault_save"}
}

func vaultToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "list_vault_items",
			"description": "Tier 1 login: check Pebble Vault first on logged-out sites/apps (redacted metadata only, no plaintext secrets: itemId, title, kind, hosts, username, envKeys, sshHost, passkeyRpId, otpType). If unmatched, call request_secret.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"all", "system_key", "ssh_key", "website_login", "passkey", "personal_info"},
						"description": "Credential kind filter.",
					},
					"query": map[string]any{
						"type":        "string",
						"description": "Search keyword (domain, title, env key, host, RP ID).",
					},
				},
			},
		},
		{
			"name":        "use_vault_item",
			"description": "Tier 1 login checkout: fetch an authorized Pebble Vault credential into ephemeral 0600 files (or an ephemeral SSH_AUTH_SOCK for SSH keys) without exposing plaintext in LLM context and sign in automatically on the user's behalf. Returns live OTP metadata and matching passkey summaries for website logins. Revoke the returned secretId when finished. If no matching item is found or checkout is unavailable, call request_secret (or use forcePrompt=true for stale credentials).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"itemId": map[string]any{
						"type":        "string",
						"description": "Vault item ID (vlt_...) or title from list_vault_items.",
					},
					"query": map[string]any{
						"type":        "string",
						"description": "Optional search query or environment variable name if itemId is omitted.",
					},
					"url": map[string]any{
						"type":        "string",
						"description": "Optional target website login URL.",
					},
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"system_key", "ssh_key", "website_login", "passkey", "personal_info"},
						"description": "Optional credential kind filter.",
					},
					"nodeId": map[string]any{
						"type":        "string",
						"description": "Optional target node ID where ephemeral files should be written.",
					},
					"useSshAgent": map[string]any{
						"type":        "boolean",
						"description": "When true for local ssh_key items, start an in-memory SSH_AUTH_SOCK instead of writing a private key temp file.",
					},
					"forcePrompt": map[string]any{
						"type":        "boolean",
						"description": "Set to true if a previous login attempt failed so the user is prompted to update a stale password.",
					},
					"ttlSec": map[string]any{
						"type":        "integer",
						"description": "Optional TTL in seconds for ephemeral files/socket (default 1800).",
					},
				},
			},
		},
		{
			"name":        "use_vault_passkey",
			"description": "Sign a WebAuthn/FIDO2 passkey assertion using a Pebble Vault passkey without ever exposing the passkey private key. Returns base64url-encoded authenticatorData, clientDataJSON, signature, credentialId, userHandle, and incremented signCount.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"itemId": map[string]any{
						"type":        "string",
						"description": "Optional vault item ID (vlt_...) of the passkey.",
					},
					"rpId": map[string]any{
						"type":        "string",
						"description": "Optional Relying Party ID (e.g. github.com).",
					},
					"credentialId": map[string]any{
						"type":        "string",
						"description": "Optional base64url credential ID.",
					},
					"origin": map[string]any{
						"type":        "string",
						"description": "WebAuthn origin URL (e.g. https://github.com).",
					},
					"challenge": map[string]any{
						"type":        "string",
						"description": "WebAuthn base64url challenge string from the relying party.",
					},
					"userVerification": map[string]any{
						"type":        "string",
						"enum":        []string{"required", "preferred", "discouraged"},
						"description": "Optional WebAuthn user verification preference (default preferred).",
					},
				},
				"required": []string{"origin", "challenge"},
			},
		},
		{
			"name":        "get_vault_otp",
			"description": "Generate a live TOTP, HOTP, or Steam Guard one-time password from an authorized Pebble Vault item without exposing the underlying OTP seed secret. Returns code, nextCode, remainingSec, period, counter, and recoveryCodesCount.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"itemId": map[string]any{
						"type":        "string",
						"description": "Optional vault item ID (vlt_...) or title.",
					},
					"url": map[string]any{
						"type":        "string",
						"description": "Optional website URL to match.",
					},
					"domain": map[string]any{
						"type":        "string",
						"description": "Optional domain name to match (e.g. github.com).",
					},
					"username": map[string]any{
						"type":        "string",
						"description": "Optional username filter when multiple accounts exist for the same domain.",
					},
					"advanceCounter": map[string]any{
						"type":        "boolean",
						"description": "For HOTP items, advance and persist the counter after generating the code.",
					},
				},
			},
		},
		{
			"name":        "propose_vault_save",
			"description": "Propose saving or rotating a credential in Pebble Vault via an interactive user confirmation card (zero plaintext in chat/card/logs). Available to all bots and sub-tasks; never writes silently. Automatically checks for existing Vault entries and highlights overwrites. After calling, stop calling tools and end this turn so you resume once the user approves or rejects.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title": map[string]any{
						"type":        "string",
						"description": "Human-readable credential title (e.g. 'OpenAI Production Key' or 'GitHub Work').",
					},
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"website_login", "system_key", "ssh_key", "personal_info"},
						"description": "Vault credential kind (use system_key with subkind=api_env for API keys/tokens).",
					},
					"subkind": map[string]any{
						"type":        "string",
						"enum":        []string{"api_env", "os_password"},
						"description": "Subkind when kind=system_key (defaults to api_env).",
					},
					"reason": map[string]any{
						"type":        "string",
						"description": "Why this credential should be saved or updated (shown on the confirmation card).",
					},
					"source": map[string]any{
						"type":        "string",
						"description": "Where this credential came from (e.g. service name, script, or setup step).",
					},
					"targetItemId": map[string]any{
						"type":        "string",
						"description": "Optional existing Vault item ID (vlt_...) to explicitly rotate/overwrite.",
					},
					"targetNodeId": map[string]any{
						"type":        "string",
						"description": "Optional bound target node ID.",
					},
					"url": map[string]any{
						"type":        "string",
						"description": "Website login URL (for kind=website_login).",
					},
					"username": map[string]any{
						"type":        "string",
						"description": "Account username or email.",
					},
					"password": map[string]any{
						"type":        "string",
						"description": "Password secret (never echoed in chat or card).",
					},
					"env": map[string]any{
						"type":                 "object",
						"additionalProperties": map[string]any{"type": "string"},
						"description":          "Environment variable KEY->VALUE map for kind=system_key (subkind=api_env).",
					},
					"envFile": map[string]any{
						"type":        "string",
						"description": "Optional local 0600 KEY=VALUE file path to read env secrets from instead of passing inline.",
					},
					"privateKey": map[string]any{
						"type":        "string",
						"description": "OpenSSH private key PEM content (for kind=ssh_key).",
					},
					"privateKeyFile": map[string]any{
						"type":        "string",
						"description": "Optional local 0600 private key file path to read instead of passing inline.",
					},
					"passphrase": map[string]any{
						"type":        "string",
						"description": "Optional SSH private key passphrase.",
					},
					"sshHost": map[string]any{
						"type":        "string",
						"description": "Optional default SSH host.",
					},
					"sshPort": map[string]any{
						"type":        "integer",
						"description": "Optional default SSH port (default 22).",
					},
					"totpSecret": map[string]any{
						"type":        "string",
						"description": "Optional Base32 TOTP secret or otpauth:// URI.",
					},
					"customFields": map[string]any{
						"type":                 "object",
						"additionalProperties": map[string]any{"type": "string"},
						"description":          "Optional custom key-value fields.",
					},
					"note": map[string]any{
						"type":        "string",
						"description": "Optional encrypted note.",
					},
					"tags": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Optional Vault tags.",
					},
					"clientRequestId": map[string]any{
						"type":        "string",
						"description": "Optional idempotency key to avoid duplicate confirmation cards on retry.",
					},
					"wakeOnResolve": map[string]any{
						"type":        "boolean",
						"description": "Wake this bot/task when the user approves or rejects (default true).",
					},
					"ttlSec": map[string]any{
						"type":        "integer",
						"description": "Optional proposal expiry in seconds (60..3600, default 1800).",
					},
				},
				"required": []string{"title", "kind"},
			},
		},
	}
}

func (s *Server) handleVaultTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool, bool) {
	switch name {
	case "list_vault_items":
		var args struct {
			Kind  string `json:"kind"`
			Query string `json:"query"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid list_vault_items arguments: " + err.Error(), true, true
			}
		}
		body, err := s.client.ListVaultItems(ctx, args.Kind, args.Query)
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	case "use_vault_item":
		var args pebbleapi.VaultCheckoutRequest
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid use_vault_item arguments: " + err.Error(), true, true
			}
		}
		args.TimeoutSec = 0
		if s.client != nil && s.client.SelfBotID() != "" {
			args.Async = true
		}
		if args.CallerCwd == "" {
			if wd, err := os.Getwd(); err == nil {
				args.CallerCwd = wd
			}
		}
		if args.CallerProcess == "" {
			args.CallerProcess = filepath.Base(os.Args[0])
		}
		body, err := s.client.CheckoutVault(ctx, args)
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	case "use_vault_passkey":
		var args pebbleapi.VaultPasskeyAssertRequest
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid use_vault_passkey arguments: " + err.Error(), true, true
			}
		}
		if args.CallerCwd == "" {
			if wd, err := os.Getwd(); err == nil {
				args.CallerCwd = wd
			}
		}
		if args.CallerProcess == "" {
			args.CallerProcess = filepath.Base(os.Args[0])
		}
		body, err := s.client.AssertVaultPasskey(ctx, args)
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	case "get_vault_otp":
		var args pebbleapi.VaultOTPRequest
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid get_vault_otp arguments: " + err.Error(), true, true
			}
		}
		if args.CallerCwd == "" {
			if wd, err := os.Getwd(); err == nil {
				args.CallerCwd = wd
			}
		}
		if args.CallerProcess == "" {
			args.CallerProcess = filepath.Base(os.Args[0])
		}
		body, err := s.client.GetVaultOTP(ctx, args)
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	case "propose_vault_save":
		var args struct {
			BotID string `json:"botId"`
			pebbleapi.VaultSaveProposalRequest
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid propose_vault_save arguments: " + err.Error(), true, true
			}
		}
		botID := args.BotID
		if botID == "" && s.client != nil {
			botID = s.client.SelfBotID()
		}
		if botID == "" {
			return "botId is required when self bot context is unavailable", true, true
		}
		body, err := s.client.ProposeVaultSave(ctx, botID, args.VaultSaveProposalRequest)
		if err != nil {
			return err.Error(), true, true
		}
		return pebbleapi.PrettyJSON(body), false, true
	}
	return "", false, false
}

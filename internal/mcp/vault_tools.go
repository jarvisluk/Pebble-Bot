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
	return []string{
		"list_vault_items",
		"use_vault_item",
	}
}

func vaultToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "list_vault_items",
			"description": "List available credentials stored in Pebble Vault (returns redacted metadata only: itemId, title, kind, subkind, hosts, username, envKeys, sshHost, targetNodeId; never plaintext secrets).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"all", "system_key", "ssh_key", "website_login"},
						"description": "Optional credential kind filter.",
					},
					"query": map[string]any{
						"type":        "string",
						"description": "Optional search keyword (domain, title, env key name, SSH host, or node ID).",
					},
				},
			},
		},
		{
			"name":        "use_vault_item",
			"description": "Check out an authorized Pebble Vault credential into ephemeral 0600 files (or an ephemeral SSH_AUTH_SOCK for SSH keys) without exposing plaintext in LLM context. Always revoke the returned secretId when finished.",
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
						"enum":        []string{"system_key", "ssh_key", "website_login"},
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
	}
	return "", false, false
}

package pebbleapi

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type VaultCheckoutRequest struct {
	ItemID        string `json:"itemId,omitempty"`
	Query         string `json:"query,omitempty"`
	Kind          string `json:"kind,omitempty"`
	URL           string `json:"url,omitempty"`
	NodeID        string `json:"nodeId,omitempty"`
	TaskID        string `json:"taskId,omitempty"`
	CallerProcess string `json:"callerProcess,omitempty"`
	CallerCwd     string `json:"callerCwd,omitempty"`
	TTLSec        int    `json:"ttlSec,omitempty"`
	TimeoutSec    int    `json:"timeoutSec,omitempty"`
	UseSSHAgent   bool   `json:"useSshAgent,omitempty"`
	ForcePrompt   bool   `json:"forcePrompt,omitempty"`
}

type VaultPasskeyAssertRequest struct {
	ItemID           string `json:"itemId,omitempty"`
	RPID             string `json:"rpId,omitempty"`
	CredentialID     string `json:"credentialId,omitempty"`
	Origin           string `json:"origin,omitempty"`
	Challenge        string `json:"challenge,omitempty"`
	ClientDataHash   string `json:"clientDataHash,omitempty"`
	UserVerification string `json:"userVerification,omitempty"`
	CallerProcess    string `json:"callerProcess,omitempty"`
	CallerCwd        string `json:"callerCwd,omitempty"`
}

type VaultOTPRequest struct {
	ItemID         string `json:"itemId,omitempty"`
	URL            string `json:"url,omitempty"`
	Domain         string `json:"domain,omitempty"`
	Username       string `json:"username,omitempty"`
	AdvanceCounter bool   `json:"advanceCounter,omitempty"`
	CallerProcess  string `json:"callerProcess,omitempty"`
	CallerCwd      string `json:"callerCwd,omitempty"`
}

func (c *Client) VaultStatus(ctx context.Context) ([]byte, error) {
	return c.DoJSON(ctx, http.MethodGet, "/api/vault/status", nil)
}
func (c *Client) UpdateVaultConfig(ctx context.Context, externalAgentEnabled, sshAgentSockEnabled *bool) ([]byte, error) {
	body := map[string]any{}
	if externalAgentEnabled != nil {
		body["externalAgentEnabled"] = *externalAgentEnabled
	}
	if sshAgentSockEnabled != nil {
		body["sshAgentSockEnabled"] = *sshAgentSockEnabled
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/config", body)
}
func (c *Client) ListVaultItems(ctx context.Context, kind, query string) ([]byte, error) {
	v := url.Values{}
	if strings.TrimSpace(kind) != "" {
		v.Set("kind", strings.TrimSpace(kind))
	}
	if strings.TrimSpace(query) != "" {
		v.Set("q", strings.TrimSpace(query))
	}
	path := "/api/vault/items"
	if enc := v.Encode(); enc != "" {
		path += "?" + enc
	}
	return c.DoJSON(ctx, http.MethodGet, path, nil)
}
func (c *Client) CreateVaultItem(ctx context.Context, body any) ([]byte, error) {
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/items", body)
}
func (c *Client) UpdateVaultItem(ctx context.Context, id string, body any) ([]byte, error) {
	return c.DoJSON(ctx, http.MethodPatch, "/api/vault/items/"+url.PathEscape(strings.TrimSpace(id)), body)
}
func (c *Client) DeleteVaultItem(ctx context.Context, id string) ([]byte, error) {
	return c.DoJSON(ctx, http.MethodDelete, "/api/vault/items/"+url.PathEscape(strings.TrimSpace(id)), nil)
}
func (c *Client) RevealVaultItem(ctx context.Context, id string) ([]byte, error) {
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/items/"+url.PathEscape(strings.TrimSpace(id))+"/reveal", map[string]any{})
}
func (c *Client) CheckoutVault(ctx context.Context, req VaultCheckoutRequest) ([]byte, error) {
	if req.TaskID = cmp.Or(req.TaskID, c.taskID); c.Policy().IsComputerUse() {
		req.UseSSHAgent = false
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/checkout", req)
}
func (c *Client) AssertVaultPasskey(ctx context.Context, req VaultPasskeyAssertRequest) ([]byte, error) {
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/passkey/assert", req)
}
func (c *Client) GetVaultOTP(ctx context.Context, req VaultOTPRequest) ([]byte, error) {
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/otp", req)
}
func (c *Client) ImportVault(ctx context.Context, body any) ([]byte, error) {
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/import", body)
}
func (c *Client) ExportVault(ctx context.Context, body any) ([]byte, error) {
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/export", body)
}
func (c *Client) InstallExternalVaultAgent(ctx context.Context, homeDir, pebbleBin string) ([]byte, error) {
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/install-agent", map[string]any{"homeDir": strings.TrimSpace(homeDir), "pebbleBin": strings.TrimSpace(pebbleBin)})
}
func readLocalExternalAgentToken() string {
	if envPath := strings.TrimSpace(os.Getenv("PEBBLE_AGENT_VAULT_TOKEN_FILE")); envPath != "" {
		if raw, err := os.ReadFile(envPath); err == nil {
			if tok := strings.TrimSpace(string(raw)); tok != "" {
				return tok
			}
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(home, ".pebble", "agent-vault.token"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

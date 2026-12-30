package pebbleapi

import (
	"cmp"
	"context"
	"github.com/jarvisluk/pebble-kit/paths"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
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
	Async         bool   `json:"async,omitempty"`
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

type VaultSaveProposalRequest struct {
	Title           string            `json:"title"`
	Kind            string            `json:"kind"`
	Subkind         string            `json:"subkind,omitempty"`
	Reason          string            `json:"reason,omitempty"`
	Source          string            `json:"source,omitempty"`
	TargetItemID    string            `json:"targetItemId,omitempty"`
	TargetNodeID    string            `json:"targetNodeId,omitempty"`
	URL             string            `json:"url,omitempty"`
	Username        string            `json:"username,omitempty"`
	Password        string            `json:"password,omitempty"`
	Env             map[string]string `json:"env,omitempty"`
	PrivateKey      string            `json:"privateKey,omitempty"`
	PrivateKeyFile  string            `json:"privateKeyFile,omitempty"`
	EnvFile         string            `json:"envFile,omitempty"`
	Passphrase      string            `json:"passphrase,omitempty"`
	SSHHost         string            `json:"sshHost,omitempty"`
	SSHPort         int               `json:"sshPort,omitempty"`
	TOTPSecret      string            `json:"totpSecret,omitempty"`
	CustomFields    map[string]string `json:"customFields,omitempty"`
	Note            string            `json:"note,omitempty"`
	Tags            []string          `json:"tags,omitempty"`
	AutoApprove     *bool             `json:"autoApprove,omitempty"`
	AllowedBots     []string          `json:"allowedBots,omitempty"`
	ClientRequestID string            `json:"clientRequestId,omitempty"`
	TaskID          string            `json:"taskId,omitempty"`
	WakeOnResolve   *bool             `json:"wakeOnResolve,omitempty"`
	TTLSec          int               `json:"ttlSec,omitempty"`
}

func (c *Client) VaultStatus(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault status"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/vault/status", nil)
}
func (c *Client) UpdateVaultConfig(ctx context.Context, externalAgentEnabled, sshAgentSockEnabled *bool) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault config"); err != nil {
		return nil, err
	}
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
	if err := c.Check(CapVaultList, "list_vault_items"); err != nil {
		return nil, err
	}
	qb := newQueryPathBuilder("/api/vault/items")
	qb.Add("kind", strings.TrimSpace(kind))
	qb.Add("q", strings.TrimSpace(query))
	return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
}
func (c *Client) CreateVaultItem(ctx context.Context, body any) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault create"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/items", body)
}
func (c *Client) UpdateVaultItem(ctx context.Context, id string, body any) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault update"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPatch, "/api/vault/items/"+url.PathEscape(strings.TrimSpace(id)), body)
}
func (c *Client) DeleteVaultItem(ctx context.Context, id string) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault delete"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodDelete, "/api/vault/items/"+url.PathEscape(strings.TrimSpace(id)), nil)
}
func (c *Client) RevealVaultItem(ctx context.Context, id string) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault reveal"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/items/"+url.PathEscape(strings.TrimSpace(id))+"/reveal", map[string]any{})
}
func (c *Client) CheckoutVault(ctx context.Context, req VaultCheckoutRequest) ([]byte, error) {
	if err := c.Check(CapVaultUse, "use_vault_item"); err != nil {
		return nil, err
	}
	if req.TaskID = cmp.Or(req.TaskID, c.taskID); c.Policy().IsComputerUse() {
		req.UseSSHAgent = false
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/checkout", req)
}
func (c *Client) AssertVaultPasskey(ctx context.Context, req VaultPasskeyAssertRequest) ([]byte, error) {
	if err := c.Check(CapVaultPasskey, "use_vault_passkey"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/passkey/assert", req)
}
func (c *Client) GetVaultOTP(ctx context.Context, req VaultOTPRequest) ([]byte, error) {
	if err := c.Check(CapVaultOTP, "get_vault_otp"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/otp", req)
}
func (c *Client) ProposeVaultSave(ctx context.Context, botID string, req VaultSaveProposalRequest) ([]byte, error) {
	if err := c.Check(CapVaultPropose, "propose_vault_save"); err != nil {
		return nil, err
	}
	targetBot := strings.TrimSpace(cmp.Or(botID, c.SelfBotID()))
	if targetBot == "" {
		return nil, os.ErrInvalid
	}
	if req.TaskID = cmp.Or(strings.TrimSpace(req.TaskID), c.taskID); req.TaskID == "" {
		req.TaskID = strings.TrimSpace(c.TaskID())
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(targetBot)+"/vault-proposals", req)
}
func (c *Client) ImportVault(ctx context.Context, body any) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault import"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/import", body)
}
func (c *Client) ExportVault(ctx context.Context, body any) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault export"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/export", body)
}
func (c *Client) InstallExternalVaultAgent(ctx context.Context, homeDir, pebbleBin string) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault install-agent"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/install-agent", map[string]any{"homeDir": strings.TrimSpace(homeDir), "pebbleBin": strings.TrimSpace(pebbleBin)})
}
func (c *Client) VaultDedupScan(ctx context.Context, body any) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault dedup scan"); err != nil {
		return nil, err
	}
	if body == nil {
		body = map[string]any{}
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/dedup/scan", body)
}
func (c *Client) VaultDedupPreview(ctx context.Context, body any) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault dedup preview"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/dedup/preview", body)
}
func (c *Client) VaultDedupMerge(ctx context.Context, body any) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault dedup merge"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/dedup/merge", body)
}
func (c *Client) VaultDedupListIgnores(ctx context.Context) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault dedup ignores"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodGet, "/api/vault/dedup/ignores", nil)
}
func (c *Client) VaultDedupIgnore(ctx context.Context, body any) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault dedup ignore"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/dedup/ignores", body)
}
func (c *Client) VaultDedupUnignore(ctx context.Context, body any) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault dedup unignore"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodDelete, "/api/vault/dedup/ignores", body)
}
func (c *Client) VaultCheckDuplicate(ctx context.Context, body any) ([]byte, error) {
	if err := c.Check(CapVaultAdmin, "vault check duplicate"); err != nil {
		return nil, err
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/vault/items/check-duplicate", body)
}
type cachedTokenFile struct {
	path      string
	mtimeNano int64
	size      int64
	token     string
}

var (
	extAgentTokenCacheMu sync.RWMutex
	extAgentTokenCache   cachedTokenFile
)

func readCachedTokenFile(path string, forceRefresh bool) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	mtimeNano, size := info.ModTime().UnixNano(), info.Size()
	if !forceRefresh {
		extAgentTokenCacheMu.RLock()
		if extAgentTokenCache.path == path && extAgentTokenCache.mtimeNano == mtimeNano && extAgentTokenCache.size == size {
			tok := extAgentTokenCache.token
			extAgentTokenCacheMu.RUnlock()
			return tok
		}
		extAgentTokenCacheMu.RUnlock()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	tok := strings.TrimSpace(string(raw))
	extAgentTokenCacheMu.Lock()
	extAgentTokenCache = cachedTokenFile{path: path, mtimeNano: mtimeNano, size: size, token: tok}
	extAgentTokenCacheMu.Unlock()
	return tok
}

func readLocalExternalAgentToken() string {
	return readLocalExternalAgentTokenWithRefresh(false)
}

func readLocalExternalAgentTokenWithRefresh(forceRefresh bool) string {
	if envPath := strings.TrimSpace(os.Getenv("PEBBLE_AGENT_VAULT_TOKEN_FILE")); envPath != "" {
		if tok := readCachedTokenFile(envPath, forceRefresh); tok != "" {
			return tok
		}
	}
	return readCachedTokenFile(paths.AgentVaultTokenPath(), forceRefresh)
}

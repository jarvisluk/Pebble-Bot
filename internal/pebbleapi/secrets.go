package pebbleapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type SecretFieldInput struct {
	Name         string `json:"name"`
	Label        string `json:"label"`
	Kind         string `json:"kind,omitempty"`
	Secret       *bool  `json:"secret,omitempty"`
	Placeholder  string `json:"placeholder,omitempty"`
	Value        string `json:"value,omitempty"`
	DefaultValue string `json:"defaultValue,omitempty"`
	Required     *bool  `json:"required,omitempty"`
}
type SecretRequest struct {
	BotID           string             `json:"-"`
	TaskID          string             `json:"taskId,omitempty"`
	Label           string             `json:"label"`
	Reason          string             `json:"reason,omitempty"`
	Preset          string             `json:"preset,omitempty"`
	Delivery        string             `json:"delivery,omitempty"`
	NodeID          string             `json:"nodeId,omitempty"`
	URL             string             `json:"url,omitempty"`
	Placeholder     string             `json:"placeholder,omitempty"`
	Multiline       bool               `json:"multiline,omitempty"`
	Fields          []SecretFieldInput `json:"fields,omitempty"`
	TTLSec          int                `json:"ttlSec,omitempty"`
	TimeoutSec      int                `json:"timeoutSec,omitempty"`
	Value           string             `json:"value,omitempty"`
	Values          map[string]string  `json:"values,omitempty"`
	ClientRequestID string             `json:"clientRequestId,omitempty"`
	AllowTakeover   *bool              `json:"allowTakeover,omitempty"`
	VaultSave       string             `json:"vaultSave,omitempty"`
	VaultItemID     string             `json:"vaultItemId,omitempty"`
	ForcePrompt     bool               `json:"forcePrompt,omitempty"`
	Async           bool               `json:"async,omitempty"`
}

func (c *Client) RequestSecret(ctx context.Context, req SecretRequest) ([]byte, error) {
	if err := c.Check(CapSecretRequest, "request_secret"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(req.BotID)
	if target == "" {
		return nil, errors.New("caller bot ID is unknown")
	}
	if strings.TrimSpace(req.Label) == "" && req.Value == "" && len(req.Values) == 0 {
		return nil, errors.New("label is required")
	}
	if c.Policy().IsComputerUse() {
		req.Delivery = "file"
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/secrets", req)
}
func (c *Client) RevokeSecret(ctx context.Context, secretID string) ([]byte, error) {
	if err := c.Check(CapSecretRequest, "secret revoke"); err != nil {
		return nil, err
	}
	if secretID = strings.TrimSpace(secretID); secretID == "" {
		return nil, errors.New("secretId is required")
	}
	return c.DoJSON(ctx, http.MethodDelete, "/api/secrets/"+url.PathEscape(secretID), nil)
}

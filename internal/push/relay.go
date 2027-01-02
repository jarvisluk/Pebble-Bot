package push

import (
	"bot-hub/internal/fetchutil"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type relaySendEnvelope struct {
	Platform   string      `json:"platform"`
	Env        string      `json:"env"`
	BundleID   string      `json:"bundleId"`
	PushType   PushType    `json:"pushType"`
	Topic      string      `json:"topic"`
	Token      string      `json:"token"`
	Priority   int         `json:"priority"`
	CollapseID string   `json:"collapseId"`
	Payload    any      `json:"payload"`
}

type RelaySender struct {
	endpoint string
	client   *http.Client
}

func NewRelaySender(relayURL string, client *http.Client) (*RelaySender, error) {
	u := strings.TrimSpace(relayURL)
	if u == "" {
		return nil, ErrNotConfigured
	}
	allowPrivate := client != nil
	parsed, err := fetchutil.ValidateRemoteURL(u, allowPrivate)
	if err != nil {
		return nil, fmt.Errorf("invalid push relay URL: %w", err)
	}
	if !allowPrivate && !strings.EqualFold(parsed.Scheme, "https") {
		return nil, errors.New("push relay URL must use https")
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second, Transport: fetchutil.WrapSafeTransport(nil, false), CheckRedirect: fetchutil.SafeCheckRedirect(false, nil)}
	}
	return &RelaySender{endpoint: u, client: client}, nil
}
func (s *RelaySender) Mode() string                 { return "relay" }
func (s *RelaySender) SupportsPlatform(string) bool { return true }
func (s *RelaySender) Send(ctx context.Context, req SendRequest) error {
	if strings.TrimSpace(req.Token) == "" {
		return errors.New("device token is required")
	}
	enc, body, err := encodePushJSONPooled(relaySendEnvelope{
		Platform:   req.Platform,
		Env:        req.Env,
		BundleID:   req.BundleID,
		PushType:   req.PushType,
		Topic:      req.Topic,
		Token:      req.Token,
		Priority:   req.Priority,
		CollapseID: req.CollapseID,
		Payload:    req.Payload,
	})
	if err != nil {
		return err
	}
	defer releasePushJSONEncoder(enc)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusGone || strings.Contains(string(respBody), "BadDeviceToken") || strings.Contains(string(respBody), "Unregistered") {
		return fmt.Errorf("%w: relay status=%d", ErrInvalidToken, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return &DeliveryError{
			Code:     "relay_auth_failed",
			Provider: "relay",
			Message:  fmt.Sprintf("push relay status=%d: %s", resp.StatusCode, strings.TrimSpace(string(respBody))),
		}
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return &DeliveryError{
			Code:     "relay_unavailable",
			Provider: "relay",
			Message:  fmt.Sprintf("push relay status=%d: %s", resp.StatusCode, strings.TrimSpace(string(respBody))),
			Err:      ErrTransient,
		}
	}
	return &DeliveryError{
		Code:     "relay_error",
		Provider: "relay",
		Message:  fmt.Sprintf("push relay status=%d: %s", resp.StatusCode, strings.TrimSpace(string(respBody))),
	}
}

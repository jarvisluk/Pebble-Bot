package push

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	apnsProdBaseURL     = "https://api.push.apple.com"
	apnsSandboxBaseURL  = "https://api.sandbox.push.apple.com"
	jwtCacheTTL         = 50 * time.Minute
	apnsMaxPayloadBytes = 4096
	apnsMaxCollapseID   = 64
	apnsMaxTokenHexLen  = 512
)

type APNsSenderOptions struct {
	KeyPath        string
	KeyPEM         string
	KeyID          string
	TeamID         string
	DefaultBundle  string
	DefaultEnv     string
	BaseURLProd    string
	BaseURLSandbox string
	HTTPClient     *http.Client
}

type APNsSender struct {
	key            *ecdsa.PrivateKey
	keyID          string
	teamID         string
	defaultBundle  string
	defaultEnv     string
	baseURLProd    string
	baseURLSandbox string
	client         *http.Client
	nowFn          func() time.Time

	jwtMu         sync.Mutex
	jwtToken      string
	jwtIssuedUnix int64
}

func NewAPNsSender(opts APNsSenderOptions) (*APNsSender, error) {
	pemBytes := []byte(strings.TrimSpace(opts.KeyPEM))
	if len(pemBytes) == 0 && strings.TrimSpace(opts.KeyPath) != "" {
		b, err := os.ReadFile(strings.TrimSpace(opts.KeyPath))
		if err != nil {
			return nil, fmt.Errorf("read apns key %s: %w", opts.KeyPath, err)
		}
		pemBytes = b
	}
	if len(pemBytes) == 0 || strings.TrimSpace(opts.KeyID) == "" || strings.TrimSpace(opts.TeamID) == "" {
		return nil, ErrNotConfigured
	}
	key, err := parseP8PrivateKey(pemBytes)
	if err != nil {
		return nil, err
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	prodURL := strings.TrimRight(strings.TrimSpace(opts.BaseURLProd), "/")
	if prodURL == "" {
		prodURL = apnsProdBaseURL
	}
	sandboxURL := strings.TrimRight(strings.TrimSpace(opts.BaseURLSandbox), "/")
	if sandboxURL == "" {
		sandboxURL = apnsSandboxBaseURL
	}
	defaultEnv := strings.ToLower(strings.TrimSpace(opts.DefaultEnv))
	if defaultEnv != "sandbox" {
		defaultEnv = "production"
	}
	return &APNsSender{
		key:            key,
		keyID:          strings.TrimSpace(opts.KeyID),
		teamID:         strings.TrimSpace(opts.TeamID),
		defaultBundle:  strings.TrimSpace(opts.DefaultBundle),
		defaultEnv:     defaultEnv,
		baseURLProd:    prodURL,
		baseURLSandbox: sandboxURL,
		client:         client,
		nowFn:          time.Now,
	}, nil
}

func (s *APNsSender) Mode() string { return "direct" }

func (s *APNsSender) SupportsPlatform(platform string) bool {
	return isApplePlatform(platform)
}

func isApplePlatform(platform string) bool {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "ios", "ipados", "macos", "apple":
		return true
	default:
		return false
	}
}

func isValidAPNsHexToken(tok string) bool {
	if len(tok) == 0 || len(tok) > apnsMaxTokenHexLen {
		return false
	}
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func normalizeAPNsCollapseID(raw string) string {
	cid := strings.TrimSpace(raw)
	if cid == "" {
		return ""
	}
	if len(cid) <= apnsMaxCollapseID {
		return cid
	}
	sum := sha256.Sum256([]byte(cid))
	return hex.EncodeToString(sum[:])
}

func (s *APNsSender) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *APNsSender) Send(ctx context.Context, req SendRequest) error {
	if plat := strings.TrimSpace(req.Platform); plat != "" && !s.SupportsPlatform(plat) {
		return fmt.Errorf("%w: %s", ErrUnsupportedPlatform, plat)
	}
	tok := strings.TrimSpace(req.Token)
	if tok == "" {
		return errors.New("device token is required")
	}
	if !isValidAPNsHexToken(tok) {
		return errors.New("invalid APNs device token format")
	}
	bundleID := strings.TrimSpace(req.BundleID)
	if bundleID == "" {
		bundleID = s.defaultBundle
	}
	topic := strings.TrimSpace(req.Topic)
	if topic == "" {
		if bundleID == "" {
			return errors.New("bundleId or topic is required")
		}
		if req.PushType == PushTypeLiveActivity {
			topic = bundleID + ".push-type.liveactivity"
		} else {
			topic = bundleID
		}
	}

	env := strings.ToLower(strings.TrimSpace(req.Env))
	if env == "" {
		env = s.defaultEnv
	}
	baseURL := s.baseURLProd
	if env == "sandbox" {
		baseURL = s.baseURLSandbox
	}

	body, err := json.Marshal(req.Payload)
	if err != nil {
		return err
	}
	if len(body) > apnsMaxPayloadBytes {
		return fmt.Errorf("apns payload exceeds %d bytes (%d)", apnsMaxPayloadBytes, len(body))
	}

	endpoint := fmt.Sprintf("%s/3/device/%s", baseURL, tok)
	pushType := req.PushType
	if pushType == "" {
		pushType = PushTypeAlert
	}
	priority := req.Priority
	if priority == 0 {
		priority = 10
	}
	collapseID := normalizeAPNsCollapseID(req.CollapseID)

	for attempt := 0; attempt < 2; attempt++ {
		jwtStr, err := s.bearerJWT()
		if err != nil {
			return err
		}

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return err
		}
		httpReq.Header.Set("Authorization", "bearer "+jwtStr)
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("apns-push-type", string(pushType))
		httpReq.Header.Set("apns-topic", topic)
		httpReq.Header.Set("apns-priority", fmt.Sprintf("%d", priority))
		if collapseID != "" {
			httpReq.Header.Set("apns-collapse-id", collapseID)
		}

		resp, err := s.client.Do(httpReq)
		if err != nil {
			return err
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			return nil
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()

		var apnsErr struct {
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(respBody, &apnsErr)
		if resp.StatusCode == http.StatusForbidden &&
			(apnsErr.Reason == "ExpiredProviderToken" || apnsErr.Reason == "InvalidProviderToken") {
			s.invalidateJWT(jwtStr)
			if attempt == 0 {
				continue
			}
		}
		if resp.StatusCode == http.StatusGone ||
			apnsErr.Reason == "BadDeviceToken" ||
			apnsErr.Reason == "Unregistered" ||
			apnsErr.Reason == "DeviceTokenNotForTopic" {
			return fmt.Errorf("%w: status=%d reason=%s", ErrInvalidToken, resp.StatusCode, apnsErr.Reason)
		}
		return fmt.Errorf("apns error status=%d reason=%s", resp.StatusCode, apnsErr.Reason)
	}
	return errors.New("apns request failed after token refresh")
}

func (s *APNsSender) invalidateJWT(stale string) {
	s.jwtMu.Lock()
	if s.jwtToken == stale {
		s.jwtToken = ""
		s.jwtIssuedUnix = 0
	}
	s.jwtMu.Unlock()
}

func (s *APNsSender) bearerJWT() (string, error) {
	s.jwtMu.Lock()
	defer s.jwtMu.Unlock()
	nowUnix := s.now().Unix()
	age := nowUnix - s.jwtIssuedUnix
	if s.jwtToken != "" && age >= 0 && age < int64(jwtCacheTTL/time.Second) {
		return s.jwtToken, nil
	}
	tok, err := signES256JWT(s.key, s.keyID, s.teamID, nowUnix)
	if err != nil {
		return "", err
	}
	s.jwtToken = tok
	s.jwtIssuedUnix = nowUnix
	return tok, nil
}

func signES256JWT(key *ecdsa.PrivateKey, keyID, teamID string, iat int64) (string, error) {
	if key == nil || key.Curve != elliptic.P256() {
		return "", errors.New("APNs signing key must use P-256 curve")
	}
	headerJSON, _ := json.Marshal(map[string]string{
		"alg": "ES256",
		"kid": keyID,
	})
	claimsJSON, _ := json.Marshal(map[string]any{
		"iss": teamID,
		"iat": iat,
	})
	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." +
		base64.RawURLEncoding.EncodeToString(claimsJSON)

	sum := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	sig, err := encodeP1363(r, s, 32)
	if err != nil {
		return "", err
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func encodeP1363(r, s *big.Int, coordLen int) ([]byte, error) {
	rb := r.Bytes()
	sb := s.Bytes()
	if len(rb) > coordLen || len(sb) > coordLen {
		return nil, fmt.Errorf("ECDSA signature coordinate exceeds %d bytes", coordLen)
	}
	out := make([]byte, coordLen*2)
	copy(out[coordLen-len(rb):coordLen], rb)
	copy(out[coordLen*2-len(sb):], sb)
	return out, nil
}

func parseP8PrivateKey(pemBytes []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("invalid APNs .p8 PEM")
	}
	var ec *ecdsa.PrivateKey
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		ecKey, ecErr := x509.ParseECPrivateKey(block.Bytes)
		if ecErr != nil {
			return nil, fmt.Errorf("parse APNs private key: %w", err)
		}
		ec = ecKey
	} else {
		ok := false
		ec, ok = parsed.(*ecdsa.PrivateKey)
		if !ok {
			return nil, errors.New("APNs key is not ECDSA")
		}
	}
	if ec.Curve != elliptic.P256() {
		curveName := "unknown"
		if ec.Curve != nil && ec.Curve.Params() != nil && ec.Curve.Params().Name != "" {
			curveName = ec.Curve.Params().Name
		}
		return nil, fmt.Errorf("APNs key must use P-256 curve (got %s)", curveName)
	}
	return ec, nil
}

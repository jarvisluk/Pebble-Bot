package push

import (
	"bytes"
	"cmp"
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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type pooledPushJSONEncoder struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var pushJSONEncPool = sync.Pool{
	New: func() any {
		p := &pooledPushJSONEncoder{}
		p.buf.Grow(512)
		p.enc = json.NewEncoder(&p.buf)
		return p
	},
}

func encodePushJSONPooled(v any) (*pooledPushJSONEncoder, []byte, error) {
	p := pushJSONEncPool.Get().(*pooledPushJSONEncoder)
	p.buf.Reset()
	if err := p.enc.Encode(v); err != nil {
		return nil, nil, err
	}
	b := p.buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return p, b, nil
}

func releasePushJSONEncoder(p *pooledPushJSONEncoder) {
	if p != nil && p.buf.Cap() <= 64<<10 {
		p.buf.Reset()
		pushJSONEncPool.Put(p)
	}
}

func apnsPriorityString(priority int) string {
	switch priority {
	case 10:
		return "10"
	case 5:
		return "5"
	case 1:
		return "1"
	default:
		return strconv.Itoa(priority)
	}
}

const apnsProdBaseURL, apnsSandboxBaseURL, jwtCacheTTL, apnsMaxPayloadBytes, apnsMaxCollapseID, apnsMaxTokenHexLen = "https://api.push.apple.com", "https://api.sandbox.push.apple.com", 50 * time.Minute, 4096, 64, 512

type APNsSenderOptions struct {
	KeyPath, KeyPEM, KeyID, TeamID, DefaultBundle, DefaultEnv, BaseURLProd, BaseURLSandbox string
	HTTPClient                                                                             *http.Client
}
type apnsJWTCache struct {
	token      string
	authHeader string
	issuedUnix int64
}

type APNsSender struct {
	key                                                                   *ecdsa.PrivateKey
	keyID, teamID, defaultBundle, defaultEnv, baseURLProd, baseURLSandbox string
	client                                                                *http.Client
	nowFn                                                                 func() time.Time
	jwtMu                                                                 sync.Mutex
	jwtCache                                                              atomic.Pointer[apnsJWTCache]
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
	zzIf(client == nil, func() { client = &http.Client{Timeout: 15 * time.Second} })
	prodURL := strings.TrimRight(strings.TrimSpace(opts.BaseURLProd), "/")
	prodURL = cmp.Or(prodURL, apnsProdBaseURL)
	sandboxURL := strings.TrimRight(strings.TrimSpace(opts.BaseURLSandbox), "/")
	sandboxURL = cmp.Or(sandboxURL, apnsSandboxBaseURL)
	defaultEnv := strings.ToLower(strings.TrimSpace(opts.DefaultEnv))
	zzIf(defaultEnv != "sandbox", func() { defaultEnv = "production" })
	return &APNsSender{key: key, keyID: strings.TrimSpace(opts.KeyID), teamID: strings.TrimSpace(opts.TeamID), defaultBundle: strings.TrimSpace(opts.DefaultBundle), defaultEnv: defaultEnv, baseURLProd: prodURL, baseURLSandbox: sandboxURL, client: client, nowFn: time.Now}, nil
}
func (s *APNsSender) Mode() string                          { return "direct" }
func (s *APNsSender) SupportsPlatform(platform string) bool { return isApplePlatform(platform) }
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
		if c := tok[i]; !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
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
	bundleID, topic := cmp.Or(strings.TrimSpace(req.BundleID), s.defaultBundle), strings.TrimSpace(req.Topic)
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
	env = cmp.Or(env, s.defaultEnv)
	baseURL := s.baseURLProd
	zzIf(env == "sandbox", func() { baseURL = s.baseURLSandbox })
	enc, body, err := encodePushJSONPooled(req.Payload)
	if err != nil {
		return err
	}
	defer releasePushJSONEncoder(enc)
	if len(body) > apnsMaxPayloadBytes {
		return fmt.Errorf("apns payload exceeds %d bytes (%d)", apnsMaxPayloadBytes, len(body))
	}
	endpoint, pushType := baseURL+"/3/device/"+tok, req.PushType
	pushType = cmp.Or(pushType, PushTypeAlert)
	priority := req.Priority
	zzIf(priority == 0, func() { priority = 10 })
	collapseID := normalizeAPNsCollapseID(req.CollapseID)
	priorityStr := apnsPriorityString(priority)
	for attempt := 0; attempt < 2; attempt++ {
		jwtStr, authHeader, err := s.bearerJWTWithHeader()
		if err != nil {
			return err
		}
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return err
		}
		httpReq.Header.Set("Authorization", authHeader)
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("apns-push-type", string(pushType))
		httpReq.Header.Set("apns-topic", topic)
		httpReq.Header.Set("apns-priority", priorityStr)
		zzIf(collapseID != "", func() { httpReq.Header.Set("apns-collapse-id", collapseID) })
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
		if _ = json.Unmarshal(respBody, &apnsErr); resp.StatusCode == http.StatusForbidden && (apnsErr.Reason == "ExpiredProviderToken" || apnsErr.Reason == "InvalidProviderToken") {
			s.invalidateJWT(jwtStr)
			if attempt == 0 {
				continue
			}
		}
		if resp.StatusCode == http.StatusGone || apnsErr.Reason == "BadDeviceToken" || apnsErr.Reason == "Unregistered" || apnsErr.Reason == "DeviceTokenNotForTopic" {
			return fmt.Errorf("%w: status=%d reason=%s", ErrInvalidToken, resp.StatusCode, apnsErr.Reason)
		}
		return fmt.Errorf("apns error status=%d reason=%s", resp.StatusCode, apnsErr.Reason)
	}
	return errors.New("apns request failed after token refresh")
}
func (s *APNsSender) invalidateJWT(stale string) {
	s.jwtMu.Lock()
	if cur := s.jwtCache.Load(); cur != nil && cur.token == stale {
		s.jwtCache.Store(nil)
	}
	s.jwtMu.Unlock()
}
func (s *APNsSender) bearerJWT() (string, error) {
	tok, _, err := s.bearerJWTWithHeader()
	return tok, err
}
func (s *APNsSender) bearerJWTWithHeader() (string, string, error) {
	nowUnix := s.now().Unix()
	if cur := s.jwtCache.Load(); cur != nil {
		if age := nowUnix - cur.issuedUnix; cur.token != "" && age >= 0 && age < int64(jwtCacheTTL/time.Second) {
			return cur.token, cur.authHeader, nil
		}
	}
	s.jwtMu.Lock()
	defer s.jwtMu.Unlock()
	nowUnix = s.now().Unix()
	if cur := s.jwtCache.Load(); cur != nil {
		if age := nowUnix - cur.issuedUnix; cur.token != "" && age >= 0 && age < int64(jwtCacheTTL/time.Second) {
			return cur.token, cur.authHeader, nil
		}
	}
	tok, err := signES256JWT(s.key, s.keyID, s.teamID, nowUnix)
	if err != nil {
		return "", "", err
	}
	authHdr := "bearer " + tok
	s.jwtCache.Store(&apnsJWTCache{token: tok, authHeader: authHdr, issuedUnix: nowUnix})
	return tok, authHdr, nil
}
func signES256JWT(key *ecdsa.PrivateKey, keyID, teamID string, iat int64) (string, error) {
	if key == nil || key.Curve != elliptic.P256() {
		return "", errors.New("APNs signing key must use P-256 curve")
	}
	type jwtHeader struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	type jwtClaims struct {
		Iss string `json:"iss"`
		Iat int64  `json:"iat"`
	}
	headerJSON, _ := json.Marshal(jwtHeader{Alg: "ES256", Kid: keyID})
	claimsJSON, _ := json.Marshal(jwtClaims{Iss: teamID, Iat: iat})
	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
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
	rb, sb := r.Bytes(), s.Bytes()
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
	if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err != nil {
		ecKey, ecErr := x509.ParseECPrivateKey(block.Bytes)
		if ecErr != nil {
			return nil, fmt.Errorf("parse APNs private key: %w", err)
		}
		ec = ecKey
	} else {
		ok := false
		if ec, ok = parsed.(*ecdsa.PrivateKey); !ok {
			return nil, errors.New("APNs key is not ECDSA")
		}
	}
	if ec.Curve != elliptic.P256() {
		curveName := "unknown"
		zzIf(ec.Curve != nil && ec.Curve.Params() != nil && ec.Curve.Params().Name != "", func() { curveName = ec.Curve.Params().Name })
		return nil, fmt.Errorf("APNs key must use P-256 curve (got %s)", curveName)
	}
	return ec, nil
}

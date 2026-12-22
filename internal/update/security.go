package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
)

const (
	ErrCodeSignatureInvalid = "signature_invalid"
	ErrCodeDowngradeBlocked = "downgrade_blocked"
	ErrCodeYanked           = "release_yanked"
	maxSignatureBytes       = 4096
)

type CompatInfo struct {
	MinClientVersion string `json:"minClientVersion,omitempty"`
	MinHubVersion    string `json:"minHubVersion,omitempty"`
	HardGate         bool   `json:"hardGate,omitempty"`
}

func compatInfoEqual(a, b *CompatInfo) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ParseEd25519PublicKey decodes a 32-byte Ed25519 public key encoded in base64 or hex.
func ParseEd25519PublicKey(raw string) (ed25519.PublicKey, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("empty Ed25519 public key")
	}
	if len(s) == ed25519.PublicKeySize*2 && isHexString(strings.ToLower(s)) {
		b, err := hex.DecodeString(s)
		if err == nil && len(b) == ed25519.PublicKeySize {
			return ed25519.PublicKey(b), nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		b, err := enc.DecodeString(s)
		if err == nil && len(b) == ed25519.PublicKeySize {
			return ed25519.PublicKey(b), nil
		}
	}
	return nil, fmt.Errorf("invalid Ed25519 public key (expected %d bytes base64 or hex)", ed25519.PublicKeySize)
}

// ParseManifestPublicKeys parses a list of pinned Ed25519 public keys, ignoring blanks.
func ParseManifestPublicKeys(raw []string) ([]ed25519.PublicKey, error) {
	var keys []ed25519.PublicKey
	for _, entry := range raw {
		for _, part := range strings.Split(entry, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			k, err := ParseEd25519PublicKey(part)
			if err != nil {
				return nil, err
			}
			keys = append(keys, k)
		}
	}
	return keys, nil
}

func decodeEd25519Signature(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("empty signature")
	}
	if len(s) == ed25519.SignatureSize*2 && isHexString(strings.ToLower(s)) {
		b, err := hex.DecodeString(s)
		if err == nil && len(b) == ed25519.SignatureSize {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		b, err := enc.DecodeString(s)
		if err == nil && len(b) == ed25519.SignatureSize {
			return b, nil
		}
	}
	return nil, fmt.Errorf("invalid Ed25519 signature (expected %d bytes base64 or hex)", ed25519.SignatureSize)
}

// VerifyManifestSignature verifies raw manifest bytes against a signature string
// using any of the provided pinned Ed25519 public keys.
func VerifyManifestSignature(body []byte, sigRaw string, keys []ed25519.PublicKey) error {
	if len(keys) == 0 {
		return &CheckError{Code: ErrCodeSignatureInvalid, Message: "no pinned Ed25519 manifest public keys configured"}
	}
	sig, err := decodeEd25519Signature(sigRaw)
	if err != nil {
		return &CheckError{Code: ErrCodeSignatureInvalid, Message: fmt.Sprintf("invalid manifest signature: %v", err), Err: err}
	}
	for _, pub := range keys {
		if len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, body, sig) {
			return nil
		}
	}
	return &CheckError{Code: ErrCodeSignatureInvalid, Message: "manifest signature did not verify against any pinned public key"}
}

// IsDowngrade reports whether candidateBuild is strictly older than currentBuild
// when both build numbers are known (> 0).
func IsDowngrade(candidateBuild, currentBuild int64) bool {
	return candidateBuild > 0 && currentBuild > 0 && candidateBuild < currentBuild
}

// IsRolloutEligible deterministically buckets an installation for staged rollouts.
// Values <= 0 or >= 100 mean 100% eligible (full rollout).
func IsRolloutEligible(installID, version string, rolloutPercent int) bool {
	if rolloutPercent <= 0 || rolloutPercent >= 100 {
		return true
	}
	seed := strings.TrimSpace(installID) + ":" + strings.TrimSpace(version)
	sum := sha256.Sum256([]byte(seed))
	bucket := int(binary.BigEndian.Uint32(sum[:4]) % 100)
	return bucket < rolloutPercent
}

func (c *Checker) effectiveManifestPublicKeys() ([]ed25519.PublicKey, error) {
	if len(c.ManifestPublicKeys) > 0 {
		return ParseManifestPublicKeys(c.ManifestPublicKeys)
	}
	if envKeys := strings.TrimSpace(os.Getenv("PEBBLE_UPDATE_MANIFEST_PUBKEYS")); envKeys != "" {
		return ParseManifestPublicKeys([]string{envKeys})
	}
	return nil, nil
}

func (c *Checker) effectiveRequireSignature() bool {
	if c.RequireManifestSignature {
		return true
	}
	v := strings.ToLower(strings.TrimSpace(os.Getenv("PEBBLE_UPDATE_REQUIRE_SIGNATURE")))
	return v == "1" || v == "true" || v == "yes"
}

func (c *Checker) verifyManifestSignatureIfConfigured(ctx context.Context, client *http.Client, manifestURL string, body []byte) error {
	strict := c.effectiveRequireSignature()
	keys, err := c.effectiveManifestPublicKeys()
	if err != nil {
		return &CheckError{Code: ErrCodeSignatureInvalid, Message: err.Error(), Err: err}
	}
	if len(keys) == 0 {
		if strict {
			return &CheckError{Code: ErrCodeSignatureInvalid, Message: "manifest signature required but no pinned public keys configured"}
		}
		return nil
	}
	sigURL := manifestURL + ".sig"
	sigRaw, statusCode, fetchErr := c.streamURLToBytes(ctx, client, sigURL, "", "text/plain, application/octet-stream", maxSignatureBytes)
	if fetchErr != nil {
		if statusCode == http.StatusNotFound && !strict {
			return nil
		}
		return &CheckError{Code: ErrCodeSignatureInvalid, Message: fmt.Sprintf("unable to fetch manifest signature: %v", fetchErr), Err: fetchErr}
	}
	return VerifyManifestSignature(body, string(sigRaw), keys)
}

func sanitizeFallbackURLs(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, entry := range raw {
		s := strings.TrimSpace(entry)
		if s == "" || !isHTTPSURL(s) {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (c *Checker) candidateDownloadURLs(repo, tag, assetName string, fallbackURLs []string) []string {
	primary := c.releaseDownloadURL(repo, tag, assetName)
	candidates := []string{primary}
	seen := map[string]struct{}{primary: {}}
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		if !c.AllowPrivateHosts && !isHTTPSURL(u) {
			return
		}
		if _, dup := seen[u]; dup {
			return
		}
		seen[u] = struct{}{}
		candidates = append(candidates, u)
	}
	allFallbacks := make([]string, 0, len(fallbackURLs)+len(c.FallbackURLs))
	allFallbacks = append(allFallbacks, fallbackURLs...)
	allFallbacks = append(allFallbacks, c.FallbackURLs...)
	escTag, escAsset := url.PathEscape(tag), url.PathEscape(assetName)
	for _, raw := range allFallbacks {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if strings.Contains(s, "{tag}") || strings.Contains(s, "{asset}") || strings.Contains(s, "{repo}") {
			r := strings.NewReplacer("{repo}", repo, "{tag}", escTag, "{asset}", escAsset)
			add(r.Replace(s))
			continue
		}
		trimmed := strings.TrimRight(s, "/")
		if strings.HasSuffix(trimmed, "/"+assetName) || strings.HasSuffix(trimmed, "/"+escAsset) {
			add(trimmed)
			continue
		}
		add(fmt.Sprintf("%s/%s/%s", trimmed, escTag, escAsset))
	}
	return candidates
}

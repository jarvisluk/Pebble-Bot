package vault

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type TOTPConfig struct {
	Secret []byte
	Digits int
	Period int
	Alg    string
}

func ParseTOTPSecret(raw string) (TOTPConfig, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return TOTPConfig{}, errors.New("empty TOTP secret")
	}
	cfg := TOTPConfig{
		Digits: 6,
		Period: 30,
		Alg:    "SHA1",
	}

	secretB32 := s
	if strings.HasPrefix(strings.ToLower(s), "otpauth://") {
		u, err := url.Parse(s)
		if err != nil {
			return TOTPConfig{}, fmt.Errorf("invalid otpauth URI: %w", err)
		}
		q := u.Query()
		secretB32 = q.Get("secret")
		if dStr := strings.TrimSpace(q.Get("digits")); dStr != "" {
			if d, err := strconv.Atoi(dStr); err == nil && (d == 6 || d == 7 || d == 8) {
				cfg.Digits = d
			}
		}
		if pStr := strings.TrimSpace(q.Get("period")); pStr != "" {
			if p, err := strconv.Atoi(pStr); err == nil && p > 0 && p <= 300 {
				cfg.Period = p
			}
		}
		if alg := strings.ToUpper(strings.TrimSpace(q.Get("algorithm"))); alg != "" {
			switch alg {
			case "SHA1", "SHA256", "SHA512":
				cfg.Alg = alg
			}
		}
	}

	cleaned := strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "=", "").Replace(strings.TrimSpace(secretB32)))
	if cleaned == "" {
		return TOTPConfig{}, errors.New("missing TOTP Base32 secret")
	}
	dec, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(cleaned)
	if err != nil || len(dec) == 0 {
		return TOTPConfig{}, fmt.Errorf("invalid Base32 TOTP secret: %w", err)
	}
	cfg.Secret = dec
	return cfg, nil
}

func GenerateTOTP(rawSecret string, now time.Time) (code string, remainingSec int, err error) {
	cfg, err := ParseTOTPSecret(rawSecret)
	if err != nil {
		return "", 0, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	unixSec := now.Unix()
	if unixSec < 0 {
		unixSec = 0
	}
	period := int64(cfg.Period)
	counter := uint64(unixSec / period)
	rem := int(period - (unixSec % period))

	var hFn func() hash.Hash
	switch cfg.Alg {
	case "SHA256":
		hFn = sha256.New
	case "SHA512":
		hFn = sha512.New
	default:
		hFn = sha1.New
	}

	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	mac := hmac.New(hFn, cfg.Secret)
	_, _ = mac.Write(buf[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	binCode := (int(sum[offset])&0x7f)<<24 |
		(int(sum[offset+1])&0xff)<<16 |
		(int(sum[offset+2])&0xff)<<8 |
		(int(sum[offset+3]) & 0xff)

	mod := int(math.Pow10(cfg.Digits))
	otp := binCode % mod
	return fmt.Sprintf("%0*d", cfg.Digits, otp), rem, nil
}

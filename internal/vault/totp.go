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
	"net/url"
	"strconv"
	"strings"
	"time"
)

const steamAlphabet = "23456789BCDFGHJKMNPQRTVWXY"

var totpSecretReplacer = strings.NewReplacer(" ", "", "-", "", "=", "")

type TOTPConfig struct {
	Type    string
	Secret  []byte
	Digits  int
	Period  int
	Alg     string
	Counter uint64
	Issuer  string
	Account string
}

type OTPRequest struct {
	ItemID         string `json:"itemId,omitempty"`
	URL            string `json:"url,omitempty"`
	Domain         string `json:"domain,omitempty"`
	Username       string `json:"username,omitempty"`
	AdvanceCounter bool   `json:"advanceCounter,omitempty"`
}

type OTPResult struct {
	ItemID             string `json:"itemId"`
	Title              string `json:"title"`
	OTPType            string `json:"otpType"`
	Code               string `json:"code"`
	NextCode           string `json:"nextCode,omitempty"`
	RemainingSec       int    `json:"remainingSec,omitempty"`
	Period             int    `json:"period,omitempty"`
	Counter            uint64 `json:"counter,omitempty"`
	RecoveryCodesCount int    `json:"recoveryCodesCount"`
}

func NormalizeOTPType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case OTPTypeHOTP:
		return OTPTypeHOTP
	case OTPTypeSteam:
		return OTPTypeSteam
	default:
		return OTPTypeTOTP
	}
}

func ParseTOTPSecret(raw string) (TOTPConfig, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return TOTPConfig{}, errors.New("empty OTP secret")
	}
	cfg := TOTPConfig{Type: OTPTypeTOTP, Digits: 6, Period: 30, Alg: "SHA1"}
	secretB32 := s
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "steam://") {
		cfg.Type = OTPTypeSteam
		cfg.Digits = 5
		secretB32 = strings.TrimSpace(s[len("steam://"):])
		if idx := strings.IndexByte(secretB32, '?'); idx >= 0 {
			if u, err := url.Parse(s); err == nil {
				if sec := u.Query().Get("secret"); sec != "" {
					secretB32 = sec
				}
			}
		}
	} else if strings.HasPrefix(lower, "otpauth://") {
		u, err := url.Parse(s)
		if err != nil {
			return TOTPConfig{}, fmt.Errorf("invalid otpauth URI: %w", err)
		}
		hostType := strings.ToLower(strings.TrimSpace(u.Host))
		switch hostType {
		case OTPTypeHOTP:
			cfg.Type = OTPTypeHOTP
		case OTPTypeSteam:
			cfg.Type = OTPTypeSteam
			cfg.Digits = 5
		default:
			cfg.Type = OTPTypeTOTP
		}
		label := strings.TrimPrefix(u.Path, "/")
		if iss, acct, ok := strings.Cut(label, ":"); ok {
			cfg.Issuer = strings.TrimSpace(iss)
			cfg.Account = strings.TrimSpace(acct)
		} else {
			cfg.Account = strings.TrimSpace(label)
		}
		q := u.Query()
		secretB32 = q.Get("secret")
		if iss := strings.TrimSpace(q.Get("issuer")); iss != "" {
			cfg.Issuer = iss
		}
		if strings.EqualFold(strings.TrimSpace(q.Get("encoder")), "steam") {
			cfg.Type = OTPTypeSteam
			cfg.Digits = 5
		}
		if dStr := strings.TrimSpace(q.Get("digits")); dStr != "" {
			if d, err := strconv.Atoi(dStr); err == nil && (d == 5 || d == 6 || d == 7 || d == 8) {
				cfg.Digits = d
			}
		}
		if pStr := strings.TrimSpace(q.Get("period")); pStr != "" {
			if p, err := strconv.Atoi(pStr); err == nil && p > 0 && p <= 300 {
				cfg.Period = p
			}
		}
		if cStr := strings.TrimSpace(q.Get("counter")); cStr != "" {
			if c, err := strconv.ParseUint(cStr, 10, 64); err == nil {
				cfg.Counter = c
			}
		}
		if alg := strings.ToUpper(strings.TrimSpace(q.Get("algorithm"))); alg != "" {
			switch alg {
			case "SHA1", "SHA256", "SHA512":
				cfg.Alg = alg
			}
		}
	}
	cleaned := strings.ToUpper(totpSecretReplacer.Replace(strings.TrimSpace(secretB32)))
	if cleaned == "" {
		return TOTPConfig{}, errors.New("missing OTP Base32 secret")
	}
	dec, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(cleaned)
	if err != nil || len(dec) == 0 {
		return TOTPConfig{}, fmt.Errorf("invalid Base32 OTP secret: %w", err)
	}
	cfg.Secret = dec
	if cfg.Type == OTPTypeSteam && cfg.Digits <= 0 {
		cfg.Digits = 5
	}
	return cfg, nil
}

func computeHOTPRaw(secret []byte, counter uint64, alg string) int {
	var hFn func() hash.Hash
	switch strings.ToUpper(strings.TrimSpace(alg)) {
	case "SHA256":
		hFn = sha256.New
	case "SHA512":
		hFn = sha512.New
	default:
		hFn = sha1.New
	}
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	mac := hmac.New(hFn, secret)
	_, _ = mac.Write(buf[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	return (int(sum[offset])&0x7f)<<24 |
		(int(sum[offset+1])&0xff)<<16 |
		(int(sum[offset+2])&0xff)<<8 |
		(int(sum[offset+3]) & 0xff)
}

func formatOTPCode(binCode int, otpType string, digits int) string {
	if otpType == OTPTypeSteam {
		if digits <= 0 {
			digits = 5
		}
		var buf [16]byte
		out := buf[:0]
		if digits > len(buf) {
			out = make([]byte, 0, digits)
		}
		val := binCode
		const base = len(steamAlphabet)
		for i := 0; i < digits; i++ {
			out = append(out, steamAlphabet[val%base])
			val /= base
		}
		return string(out)
	}
	if digits < 6 || digits > 8 {
		digits = 6
	}
	var buf [8]byte
	val := binCode
	for i := digits - 1; i >= 0; i-- {
		buf[i] = byte('0' + val%10)
		val /= 10
	}
	return string(buf[:digits])
}

func GenerateTOTP(rawSecret string, now time.Time) (code string, remainingSec int, err error) {
	res, err := GenerateOTP(rawSecret, "", 0, "", 0, 0, now)
	if err != nil {
		return "", 0, err
	}
	return res.Code, res.RemainingSec, nil
}

func GenerateOTP(rawSecret, otpType string, counter uint64, alg string, digits, period int, now time.Time) (OTPResult, error) {
	cfg, err := ParseTOTPSecret(rawSecret)
	if err != nil {
		return OTPResult{}, err
	}
	if strings.TrimSpace(otpType) != "" {
		cfg.Type = NormalizeOTPType(otpType)
	}
	if strings.TrimSpace(alg) != "" {
		switch strings.ToUpper(strings.TrimSpace(alg)) {
		case "SHA1", "SHA256", "SHA512":
			cfg.Alg = strings.ToUpper(strings.TrimSpace(alg))
		}
	}
	if digits > 0 {
		if cfg.Type == OTPTypeSteam || (digits >= 6 && digits <= 8) {
			cfg.Digits = digits
		}
	} else if cfg.Type == OTPTypeSteam {
		cfg.Digits = 5
	}
	if period > 0 && period <= 300 {
		cfg.Period = period
	}
	if counter > 0 || cfg.Type == OTPTypeHOTP {
		if counter > cfg.Counter {
			cfg.Counter = counter
		}
	}
	if cfg.Type == OTPTypeHOTP {
		code := formatOTPCode(computeHOTPRaw(cfg.Secret, cfg.Counter, cfg.Alg), OTPTypeHOTP, cfg.Digits)
		nextCode := formatOTPCode(computeHOTPRaw(cfg.Secret, cfg.Counter+1, cfg.Alg), OTPTypeHOTP, cfg.Digits)
		return OTPResult{
			OTPType:  OTPTypeHOTP,
			Code:     code,
			NextCode: nextCode,
			Counter:  cfg.Counter,
		}, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	unixSec := max(now.Unix(), 0)
	p := int64(cfg.Period)
	if p <= 0 {
		p = 30
	}
	step := uint64(unixSec / p)
	rem := int(p - (unixSec % p))
	code := formatOTPCode(computeHOTPRaw(cfg.Secret, step, cfg.Alg), cfg.Type, cfg.Digits)
	nextCode := formatOTPCode(computeHOTPRaw(cfg.Secret, step+1, cfg.Alg), cfg.Type, cfg.Digits)
	return OTPResult{
		OTPType:      cfg.Type,
		Code:         code,
		NextCode:     nextCode,
		RemainingSec: rem,
		Period:       int(p),
	}, nil
}

func NormalizeRecoveryCodes(codes []string) []string {
	if len(codes) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(codes))
	out := make([]string, 0, len(codes))
	for _, raw := range codes {
		c := strings.TrimSpace(raw)
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}

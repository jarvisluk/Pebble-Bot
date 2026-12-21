package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// IsPercentageQuotaHarness reports whether a harness participates in the V1
// percentage-based quota alert state machine.
// Credit-only harnesses (grok, dsh) are explicitly excluded.
func IsPercentageQuotaHarness(harnessID string) bool {
	switch strings.ToLower(strings.TrimSpace(harnessID)) {
	case "", "grok", "dsh":
		return false
	default:
		return true
	}
}

// LooksLikeEmail returns true only when raw is clearly an email address
// (non-empty local part, single '@', domain containing a dot, no whitespace).
func LooksLikeEmail(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	at := strings.IndexByte(s, '@')
	if at <= 0 || at != strings.LastIndexByte(s, '@') {
		return false
	}
	domain := s[at+1:]
	dot := strings.IndexByte(domain, '.')
	return dot > 0 && dot < len(domain)-1
}

// SHA256Hex16 returns the first 16 lowercase hex characters of the SHA-256 hash of s.
func SHA256Hex16(s string) string {
	sum := sha256.Sum256([]byte(s))
	var out [16]byte
	hex.Encode(out[:], sum[:8])
	return string(out[:])
}

// NormalizeAccountKey computes a stable, privacy-preserving account dedup key and
// a human-readable display label (never exposing raw "host:<peerId>" as display text).
//
// Rules (per red/blue security review):
//  1. Only when rawAccount is clearly an email, lowercase+trim and emit
//     "acct:<harnessId>:id:<sha256_16>".
//  2. When rawAccount is empty, consult accountAliases["<peerId>:<harnessId>"].
//     If set, emit "acct:<harnessId>:alias:<sha256_16>" so users sharing an account
//     across hosts can deduplicate by giving them the same label.
//  3. Otherwise fall back to "acct:<harnessId>:host:<peerId>".
func NormalizeAccountKey(harnessID, peerID, rawAccount string, aliases map[string]string) (accountKey, displayLabel string) {
	hID := strings.ToLower(strings.TrimSpace(harnessID))
	pID := strings.TrimSpace(peerID)
	acct := strings.TrimSpace(rawAccount)
	aliasKey := pID + ":" + hID
	alias := ""
	if aliases != nil {
		alias = strings.TrimSpace(aliases[aliasKey])
		if alias == "" && pID != "" && strings.TrimSpace(harnessID) != "" {
			alias = strings.TrimSpace(aliases[pID+":"+strings.TrimSpace(harnessID)])
		}
	}

	if LooksLikeEmail(acct) {
		norm := strings.ToLower(acct)
		key := "acct:" + hID + ":id:" + SHA256Hex16(norm)
		if alias != "" {
			return key, alias
		}
		return key, norm
	}

	if acct == "" && alias != "" {
		return "acct:" + hID + ":alias:" + SHA256Hex16(strings.ToLower(alias)), alias
	}

	key := "acct:" + hID + ":host:" + pID
	if alias != "" {
		return key, alias
	}
	return key, ""
}

// QuotaCollapseID builds a short, stable APNs/FCM collapse identifier (<= 64 chars)
// formatted as "quota-<16hex>".
func QuotaCollapseID(accountKey, bucketID, kind string) string {
	return "quota-" + SHA256Hex16(strings.TrimSpace(accountKey)+"|"+strings.TrimSpace(bucketID)+"|"+strings.TrimSpace(kind))
}

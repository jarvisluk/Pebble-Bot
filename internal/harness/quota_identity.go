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
	if s == "" || strings.ContainsAny(s, " \t\r\n") || LooksLikeQuotaSecretToken(s) {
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

// LooksLikeQuotaSecretToken reports whether raw resembles an API key or bearer token
// and must never be stored, displayed, or hashed as an account identifier.
func LooksLikeQuotaSecretToken(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	if low == "" {
		return false
	}
	return strings.HasPrefix(low, "sk-") ||
		strings.HasPrefix(low, "xai-") ||
		strings.HasPrefix(low, "pk-") ||
		strings.HasPrefix(low, "rk-") ||
		strings.HasPrefix(low, "ghp_") ||
		strings.HasPrefix(low, "gho_") ||
		strings.HasPrefix(low, "gsk_") ||
		strings.HasPrefix(low, "aiza") ||
		strings.HasPrefix(low, "bearer ")
}

// LooksLikeGrokTeamAccount returns the canonical "team:<lower-id>" identifier when raw
// is a valid xAI team tag ("team:<non-empty-id>" with no whitespace).
func LooksLikeGrokTeamAccount(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if len(s) <= len("team:") || strings.ContainsAny(s, " \t\r\n") {
		return "", false
	}
	if !strings.EqualFold(s[:len("team:")], "team:") {
		return "", false
	}
	id := strings.TrimSpace(s[len("team:"):])
	if id == "" {
		return "", false
	}
	return "team:" + strings.ToLower(id), true
}

func lookupAccountAlias(aliases map[string]string, peerID, rawHarnessID, normHarnessID string) string {
	if len(aliases) == 0 || peerID == "" {
		return ""
	}
	if v := strings.TrimSpace(aliases[peerID+":"+normHarnessID]); v != "" {
		return v
	}
	if rawH := strings.TrimSpace(rawHarnessID); rawH != "" && rawH != normHarnessID {
		if v := strings.TrimSpace(aliases[peerID+":"+rawH]); v != "" {
			return v
		}
	}
	barePeer := peerID
	if strings.HasPrefix(strings.ToLower(barePeer), "host:") {
		barePeer = strings.TrimSpace(barePeer[len("host:"):])
		if barePeer != "" {
			if v := strings.TrimSpace(aliases[barePeer+":"+normHarnessID]); v != "" {
				return v
			}
		}
	}
	wantLower := strings.ToLower(barePeer) + ":" + normHarnessID
	bestKey := ""
	bestVal := ""
	for k, v := range aliases {
		tv := strings.TrimSpace(v)
		if tv == "" {
			continue
		}
		ck := strings.ToLower(strings.TrimSpace(k))
		if strings.HasPrefix(ck, "host:") {
			ck = strings.TrimSpace(ck[len("host:"):])
		}
		if ck == wantLower && (bestKey == "" || k < bestKey) {
			bestKey = k
			bestVal = tv
		}
	}
	return bestVal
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
//  1. When rawAccount is clearly an email (agy, codex, etc.), lowercase+trim and emit
//     "acct:<harnessId>:id:<sha256_16>".
//  2. When harnessID is "grok" and rawAccount is a valid "team:<id>" identifier,
//     lowercase+trim and emit "acct:grok:id:<sha256_16>".
//  3. For harnesses/entries without an email/team identifier (claude, dsh, or empty/non-email
//     accounts), consult accountAliases["<peerId>:<harnessId>"]. If set, emit
//     "acct:<harnessId>:alias:<sha256_16>" so users sharing an account across hosts
//     can deduplicate by giving them the same label.
//  4. Otherwise fall back to "acct:<harnessId>:host:<peerId>" so unaliased hosts are
//     kept separate and arbitrary non-email strings (e.g. API keys) are never hashed.
func NormalizeAccountKey(harnessID, peerID, rawAccount string, aliases map[string]string) (accountKey, displayLabel string) {
	hID := strings.ToLower(strings.TrimSpace(harnessID))
	pID := strings.TrimSpace(peerID)
	acct := strings.TrimSpace(rawAccount)
	alias := lookupAccountAlias(aliases, pID, harnessID, hID)

	if LooksLikeEmail(acct) {
		norm := strings.ToLower(acct)
		key := "acct:" + hID + ":id:" + SHA256Hex16(norm)
		if alias != "" {
			return key, alias
		}
		return key, norm
	}

	if hID == "grok" {
		if teamNorm, ok := LooksLikeGrokTeamAccount(acct); ok {
			key := "acct:" + hID + ":id:" + SHA256Hex16(teamNorm)
			if alias != "" {
				return key, alias
			}
			return key, teamNorm
		}
	}

	if alias != "" {
		return "acct:" + hID + ":alias:" + SHA256Hex16(strings.ToLower(alias)), alias
	}

	return "acct:" + hID + ":host:" + pID, ""
}

// QuotaCollapseID builds a short, stable APNs/FCM collapse identifier (<= 64 chars)
// formatted as "quota-<16hex>".
func QuotaCollapseID(accountKey, bucketID, kind string) string {
	return "quota-" + SHA256Hex16(strings.TrimSpace(accountKey)+"|"+strings.TrimSpace(bucketID)+"|"+strings.TrimSpace(kind))
}

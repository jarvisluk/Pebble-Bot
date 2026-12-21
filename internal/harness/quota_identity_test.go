package harness

import (
	"strings"
	"testing"
)

func TestIsPercentageQuotaHarness(t *testing.T) {
	t.Parallel()
	cases := []struct {
		id   string
		want bool
	}{
		{"claude", true},
		{"codex", true},
		{"agy", true},
		{"CLAUDE", true},
		{"grok", false},
		{"GROK", false},
		{"dsh", false},
		{"dsh ", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := IsPercentageQuotaHarness(tc.id); got != tc.want {
			t.Errorf("IsPercentageQuotaHarness(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}
}

func TestNormalizeAccountKey(t *testing.T) {
	t.Parallel()

	// Email normalization: case and whitespace insensitive across peers.
	k1, lbl1 := NormalizeAccountKey("codex", "peer-a", "  User@Example.COM ", nil)
	k2, lbl2 := NormalizeAccountKey("codex", "peer-b", "user@example.com", nil)
	if k1 != k2 {
		t.Fatalf("expected identical email key across peers: %q vs %q", k1, k2)
	}
	if !strings.HasPrefix(k1, "acct:codex:id:") || len(strings.TrimPrefix(k1, "acct:codex:id:")) != 16 {
		t.Fatalf("unexpected email account key format: %q", k1)
	}
	if lbl1 != "user@example.com" || lbl2 != "user@example.com" {
		t.Fatalf("unexpected email display labels: %q, %q", lbl1, lbl2)
	}

	// Empty account with alias deduplicates across peers with the same alias.
	aliases := map[string]string{
		"peer-a:agy": "Work Google",
		"peer-b:agy": "work google",
	}
	ak1, al1 := NormalizeAccountKey("agy", "peer-a", "", aliases)
	ak2, al2 := NormalizeAccountKey("agy", "peer-b", "", aliases)
	if ak1 != ak2 {
		t.Fatalf("expected matching alias keys: %q vs %q", ak1, ak2)
	}
	if !strings.HasPrefix(ak1, "acct:agy:alias:") {
		t.Fatalf("expected alias prefix, got %q", ak1)
	}
	if al1 != "Work Google" || al2 != "work google" {
		t.Fatalf("unexpected alias display labels: %q, %q", al1, al2)
	}

	// Fallback when empty and no alias: host:<peerId>, display label never exposes host:<peerId>.
	fk, flbl := NormalizeAccountKey("agy", "mbp-1", "", nil)
	if fk != "acct:agy:host:mbp-1" {
		t.Fatalf("unexpected fallback key: %q", fk)
	}
	if flbl != "" || strings.Contains(flbl, "host:") {
		t.Fatalf("fallback display label must not expose host prefix, got %q", flbl)
	}

	// Non-email raw account must NOT be hashed directly into :id: (never hash API keys / tokens).
	nk, _ := NormalizeAccountKey("codex", "mbp-1", "sk-not-an-email-secret", nil)
	if nk != "acct:codex:host:mbp-1" {
		t.Fatalf("non-email account should fall back to host key, got %q", nk)
	}
}

func TestQuotaCollapseID(t *testing.T) {
	t.Parallel()
	c1 := QuotaCollapseID("acct:codex:id:0123456789abcdef", "primary_5h", "quota_warn")
	c2 := QuotaCollapseID("acct:codex:id:0123456789abcdef", "primary_5h", "quota_warn")
	c3 := QuotaCollapseID("acct:codex:id:0123456789abcdef", "primary_5h", "quota_critical")
	if c1 != c2 {
		t.Fatalf("expected deterministic collapse ID: %q vs %q", c1, c2)
	}
	if c1 == c3 {
		t.Fatalf("expected distinct collapse IDs for distinct kinds: %q", c1)
	}
	if !strings.HasPrefix(c1, "quota-") || len(c1) > 64 {
		t.Fatalf("invalid collapse ID format/length: %q (len=%d)", c1, len(c1))
	}
}

package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func TestComputeContextPrefixHashMatchesLegacy(t *testing.T) {
	cases := [][]string{
		{"claude", "abc123", strings.Repeat("m", 2500), strings.Repeat("p", 3100)},
		{"codex", "proj-1", ""},
		{"", "", ""},
	}
	for _, parts := range cases {
		sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
		want := hex.EncodeToString(sum[:8])
		got := computeContextPrefixHash(parts...)
		if got != want {
			t.Fatalf("computeContextPrefixHash(%d parts) = %q, want %q", len(parts), got, want)
		}
	}
}

func TestSessionContextReceiptMetaCacheHitRateOmittedWhenNil(t *testing.T) {
	raw, err := json.Marshal(sessionContextReceiptMeta{AgentsDigest: "d1"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), "cacheHitRate") {
		t.Fatalf("expected cacheHitRate to be omitted when nil, got %s", raw)
	}
	rate := 0.5
	rawWith, err := json.Marshal(sessionContextReceiptMeta{AgentsDigest: "d1", CacheHitRate: &rate})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(rawWith), `"cacheHitRate":0.5`) {
		t.Fatalf("expected cacheHitRate:0.5 when non-nil, got %s", rawWith)
	}
}

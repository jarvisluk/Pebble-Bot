package config

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestExportPortableDeviceTokensStripsPlaintextAndSorts(t *testing.T) {
	rawTok := "pbd_super_secret_token_value"
	sum := sha256.Sum256([]byte(rawTok))
	wantHash := "sha256:" + hex.EncodeToString(sum[:])

	exported := ExportPortableDeviceTokens([]DeviceTokenConfig{
		{ID: "dev_b", DeviceName: "iPhone Air", Platform: "ios", Token: rawTok, Scopes: []string{"api"}},
		{ID: "dev_a", DeviceName: "iPad Pro", Platform: "ipados", TokenHash: stringsToUpper(wantHash), Scopes: []string{"api"}},
		{ID: "", Token: "ignored-no-id"},
		{ID: "dev_invalid", TokenHash: "not-a-valid-hash"},
	})
	if len(exported) != 2 {
		t.Fatalf("exported len = %d, want 2: %+v", len(exported), exported)
	}
	if exported[0].ID != "dev_a" || exported[1].ID != "dev_b" {
		t.Fatalf("expected deterministic ID sort, got [%s, %s]", exported[0].ID, exported[1].ID)
	}
	for _, dt := range exported {
		if dt.Token != "" {
			t.Fatalf("exported device token %s leaked plaintext token %q", dt.ID, dt.Token)
		}
		if dt.TokenHash != wantHash {
			t.Fatalf("exported device token %s hash = %q, want %q", dt.ID, dt.TokenHash, wantHash)
		}
	}
}

func TestMergePortableDeviceTokensAdoptsHashesAndPropagatesRevocationMonotonically(t *testing.T) {
	sumA := sha256.Sum256([]byte("tok-a"))
	hashA := "sha256:" + hex.EncodeToString(sumA[:])
	sumB := sha256.Sum256([]byte("tok-b"))
	hashB := "sha256:" + hex.EncodeToString(sumB[:])

	local := []DeviceTokenConfig{
		{ID: "dev_a", DeviceName: "Local Laptop", Token: "tok-a", Scopes: []string{"api"}},
	}
	remote := []DeviceTokenConfig{
		{ID: "dev_a", TokenHash: hashA, Platform: "macos", Revoked: false},
		{ID: "dev_b", DeviceName: "iPhone Air", Platform: "ios", Token: "leaked-should-strip", TokenHash: hashB, Scopes: []string{"api"}},
	}

	merged, changed := MergePortableDeviceTokens(local, remote)
	if !changed || len(merged) != 2 {
		t.Fatalf("MergePortableDeviceTokens changed=%v len=%d, want true, 2", changed, len(merged))
	}
	// Local plaintext token preserved; metadata backfilled.
	if merged[0].Token != "tok-a" || merged[0].Platform != "macos" {
		t.Fatalf("expected local token preserved and platform backfilled, got %+v", merged[0])
	}
	// Remote token adopted hash-only (plaintext stripped).
	if merged[1].ID != "dev_b" || merged[1].Token != "" || merged[1].TokenHash != hashB {
		t.Fatalf("expected remote token adopted hash-only, got %+v", merged[1])
	}

	// Idempotent second merge.
	if _, changed2 := MergePortableDeviceTokens(merged, remote); changed2 {
		t.Fatal("expected idempotent second merge to report changed=false")
	}

	// Monotonic revocation: revoking on remote marks local revoked, and un-revoked remote cannot un-revoke.
	revokedRemote := []DeviceTokenConfig{
		{ID: "dev_b", TokenHash: hashB, Revoked: true},
	}
	mergedRevoked, changedRev := MergePortableDeviceTokens(merged, revokedRemote)
	if !changedRev || !mergedRevoked[1].Revoked {
		t.Fatalf("expected revocation to propagate, changed=%v revoked=%v", changedRev, mergedRevoked[1].Revoked)
	}
	mergedAfterStale, changedStale := MergePortableDeviceTokens(mergedRevoked, remote)
	if changedStale || !mergedAfterStale[1].Revoked {
		t.Fatalf("stale non-revoked remote must not un-revoke token: changed=%v revoked=%v", changedStale, mergedAfterStale[1].Revoked)
	}
}

func stringsToUpper(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'a' && b[i] <= 'z' {
			b[i] -= 'a' - 'A'
		}
	}
	return string(b)
}

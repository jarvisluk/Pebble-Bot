package vault

import (
	"testing"
)

func BenchmarkR9RecordTranscriptV3(b *testing.B) {
	rec := StoredRecord{
		ID:            "vlt_0123456789abcdef",
		Kind:          KindSSHKey,
		Subkind:       "ed25519",
		KeyID:         "vk_20261218_abcdef",
		SaltHex:       "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		NonceHex:      "0123456789abcdef0123456789abcdef0123456789abcdef",
		CiphertextB64: "SGVsbG8gd29ybGQgdGhpcyBpcyBhIHJlYWxpc3RpYyBjaXBoZXJ0ZXh0IHBheWxvYWQ=",
		UpdatedAt:     "2026-12-18T00:00:00Z",
		OriginHost:    "mac-mini",
		OriginPeerID:  "peer_1234567890",
		Title:         "Production Bastion SSH Key",
		URL:           "ssh://bastion.example.com:22",
		Hosts:         []string{"bastion.example.com", "prod.internal"},
		EnvKeys:       []string{"SSH_AUTH_SOCK"},
		AllowedBots:   []string{"bot-main", "bot-ops"},
		TargetNodeID:  "node-1",
		AutoApprove:   true,
		SSHHost:       "bastion.example.com",
		SSHPort:       22,
		Username:      "deploy",
		SSHPublicKey:  "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMockKeyDataForBenchmarkingOnly",
		Tags:          []string{"prod", "ssh", "infra"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := recordTranscriptV3(rec)
		if len(out) != 64 {
			b.Fatalf("expected 64 bytes, got %d", len(out))
		}
	}
}

func BenchmarkR9DecryptPayload(b *testing.B) {
	kr, err := NewMemoryKeyring()
	if err != nil {
		b.Fatal(err)
	}
	payload := SecretPayload{
		Password: "super-secret-password-value-12345",
		Note:     "production login credential",
	}
	keyID, saltHex, nonceHex, ctB64, err := kr.EncryptPayload("vlt_bench", KindWebsiteLogin, "", payload)
	if err != nil {
		b.Fatal(err)
	}
	rec := StoredRecord{
		ID:            "vlt_bench",
		Kind:          KindWebsiteLogin,
		KeyID:         keyID,
		SaltHex:       saltHex,
		NonceHex:      nonceHex,
		CiphertextB64: ctB64,
	}
	// Warm up AEAD cache
	if _, err := kr.DecryptPayload(rec); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := kr.DecryptPayload(rec)
		if err != nil || got.Password != payload.Password {
			b.Fatalf("DecryptPayload failed: %v", err)
		}
	}
}

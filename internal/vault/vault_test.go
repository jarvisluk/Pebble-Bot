package vault

import (
	"testing"
	"time"
)

func TestReexportConstantsAndErrors(t *testing.T) {
	if ArchiveMagicV1 == "" {
		t.Fatal("ArchiveMagicV1 is empty")
	}
	if KindWebsiteLogin == "" || KindSSHKey == "" || KindPasskey == "" {
		t.Fatal("kind constants must be non-empty")
	}
	if OTPTypeTOTP == "" || OTPTypeHOTP == "" || OTPTypeSteam == "" {
		t.Fatal("OTP type constants must be non-empty")
	}
	if ErrItemNotFound == nil || ErrInvalidInput == nil || ErrDecryptFailed == nil {
		t.Fatal("sentinel errors must be non-nil")
	}
	if ErrItemNotFound == ErrInvalidInput {
		t.Fatal("sentinel errors must be distinct")
	}
}

func TestHostAndKindHelpers(t *testing.T) {
	if got := ExtractHost("https://WWW.Example.COM:8443/login"); got != "www.example.com" && got != "example.com" {
		t.Fatalf("unexpected ExtractHost result: %q", got)
	}
	if got := NormalizeLoginHost("https://www.Example.COM/path"); got != "example.com" {
		t.Fatalf("NormalizeLoginHost got %q, want %q", got, "example.com")
	}
	if !HostsMatch(NormalizeLoginHost("https://www.example.com/a"), "example.com") {
		t.Fatal("expected matching hosts")
	}
	if HostsMatch("example.com", "other.com") {
		t.Fatal("expected non-matching hosts")
	}
	if !IsInternalKind(KindDedupIgnore) {
		t.Fatalf("expected %q to be internal kind", KindDedupIgnore)
	}
	if !IsInternalKind(KindSyncConflict) {
		t.Fatalf("expected %q to be internal kind", KindSyncConflict)
	}
	if IsInternalKind(KindWebsiteLogin) {
		t.Fatalf("expected %q not to be internal kind", KindWebsiteLogin)
	}
}

func TestValidationAndMemoryHelpers(t *testing.T) {
	if err := ValidateEnvVarName("API_TOKEN"); err != nil {
		t.Fatalf("valid env var rejected: %v", err)
	}
	for _, blocked := range []string{"LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "PATH", "1BAD", ""} {
		if err := ValidateEnvVarName(blocked); err == nil {
			t.Fatalf("expected env var %q to be rejected", blocked)
		}
	}

	port, err := ValidateSSHPort(0)
	if err != nil || port != 22 {
		t.Fatalf("ValidateSSHPort(0) = (%d, %v), want (22, nil)", port, err)
	}
	if _, err := ValidateSSHPort(2222); err != nil {
		t.Fatalf("ValidateSSHPort(2222) unexpected error: %v", err)
	}
	if _, err := ValidateSSHPort(70000); err == nil {
		t.Fatal("expected out-of-range port to fail")
	}

	buf := []byte("super-secret-value")
	ZeroBytes(buf)
	for i, b := range buf {
		if b != 0 {
			t.Fatalf("ZeroBytes left non-zero byte at index %d: %d", i, b)
		}
	}

	id1, id2 := NewItemID(), NewItemID()
	if id1 == "" || id2 == "" || id1 == id2 {
		t.Fatalf("expected distinct non-empty item IDs, got %q and %q", id1, id2)
	}
	k1, k2 := NewKeyID(), NewKeyID()
	if k1 == "" || k2 == "" || k1 == k2 {
		t.Fatalf("expected distinct non-empty key IDs, got %q and %q", k1, k2)
	}
}

func TestOTPAndMemoryKeyring(t *testing.T) {
	cfg, err := ParseTOTPSecret("JBSWY3DPEHPK3PXP")
	if err != nil {
		t.Fatalf("ParseTOTPSecret failed: %v", err)
	}
	if len(cfg.Secret) == 0 {
		t.Fatal("expected non-empty normalized TOTP secret")
	}
	res, err := ComputeOTP(OTPSpec{
		Type:   OTPTypeTOTP,
		Secret: cfg.Secret,
		Digits: 6,
		Period: 30,
	}, time.Unix(1700000000, 0).UTC())
	if err != nil {
		t.Fatalf("ComputeOTP failed: %v", err)
	}
	if len(res.Code) != 6 {
		t.Fatalf("expected 6-digit OTP code, got %q", res.Code)
	}

	kr, err := NewMemoryKeyring()
	if err != nil || kr == nil {
		t.Fatalf("NewMemoryKeyring = (%v, %v), want non-nil keyring and nil error", kr, err)
	}
}

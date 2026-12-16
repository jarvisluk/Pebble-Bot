package vault

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPrimaryVaultOTPVariantsAndRecoveryCodes(t *testing.T) {
	t.Parallel()
	ts := time.Unix(1700000000, 0).UTC()

	// TOTP with nextCode & remainingSec
	totpRes, err := GenerateOTP("otpauth://totp/GitHub:alice?secret=JBSWY3DPEHPK3PXP&period=30&digits=6&algorithm=SHA1", "", 0, "", 0, 0, ts)
	if err != nil {
		t.Fatalf("GenerateOTP totp: %v", err)
	}
	if totpRes.OTPType != OTPTypeTOTP || len(totpRes.Code) != 6 || len(totpRes.NextCode) != 6 || totpRes.Code == totpRes.NextCode {
		t.Fatalf("unexpected TOTP result: %+v", totpRes)
	}
	if totpRes.Period != 30 || totpRes.RemainingSec <= 0 || totpRes.RemainingSec > 30 {
		t.Fatalf("unexpected TOTP timing: %+v", totpRes)
	}

	// HOTP RFC 4226 test vector: secret "12345678901234567890" = Base32 GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ
	hotp0, err := GenerateOTP("otpauth://hotp/Test:alice?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&counter=0", "", 0, "", 0, 0, ts)
	if err != nil {
		t.Fatalf("GenerateOTP hotp0: %v", err)
	}
	if hotp0.OTPType != OTPTypeHOTP || hotp0.Code != "755224" || hotp0.NextCode != "287082" || hotp0.Counter != 0 {
		t.Fatalf("unexpected HOTP counter=0 result: %+v", hotp0)
	}
	hotp1, err := GenerateOTP("otpauth://hotp/Test:alice?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&counter=0", OTPTypeHOTP, 1, "", 0, 0, ts)
	if err != nil {
		t.Fatalf("GenerateOTP hotp1: %v", err)
	}
	if hotp1.Code != "287082" || hotp1.Counter != 1 {
		t.Fatalf("unexpected HOTP counter=1 result: %+v", hotp1)
	}

	// Steam Guard 5-char code
	steamRes, err := GenerateOTP("steam://JBSWY3DPEHPK3PXP", "", 0, "", 0, 0, ts)
	if err != nil {
		t.Fatalf("GenerateOTP steam: %v", err)
	}
	if steamRes.OTPType != OTPTypeSteam || len(steamRes.Code) != 5 || len(steamRes.NextCode) != 5 {
		t.Fatalf("unexpected Steam result: %+v", steamRes)
	}
	for _, ch := range steamRes.Code {
		if !strings.ContainsRune(steamAlphabet, ch) {
			t.Fatalf("invalid Steam character %q in %q", ch, steamRes.Code)
		}
	}

	// Recovery codes normalization
	rc := NormalizeRecoveryCodes([]string{"  AAAA-1111 ", "", "BBBB-2222", "AAAA-1111"})
	if len(rc) != 2 || rc[0] != "AAAA-1111" || rc[1] != "BBBB-2222" {
		t.Fatalf("unexpected normalized recovery codes: %v", rc)
	}
}

func TestPasskeyGenerationAndWebAuthnAssertion(t *testing.T) {
	t.Parallel()
	for _, alg := range []int{COSEAlgES256, COSEAlgEdDSA} {
		mat, err := GeneratePasskey("github.com", "GitHub", "alice", "Alice", alg)
		if err != nil {
			t.Fatalf("GeneratePasskey alg=%d: %v", alg, err)
		}
		rec := StoredRecord{
			ID:                    NewItemID(),
			Kind:                  KindPasskey,
			Title:                 "GitHub Passkey",
			Username:              mat.Username,
			PasskeyRPID:           mat.RPID,
			PasskeyRPName:         mat.RPName,
			PasskeyCredentialID:   mat.CredentialID,
			PasskeyUserHandle:     mat.UserHandle,
			PasskeyAlgorithm:      mat.Algorithm,
			PasskeySignCount:      4,
			PasskeyTransports:     mat.Transports,
			PasskeyBackupEligible: true,
			PasskeyBackupState:    true,
		}
		sec := SecretPayload{PasskeyPrivateKey: mat.PrivateKeyPEM}
		challenge := base64.RawURLEncoding.EncodeToString([]byte("test-challenge-123456"))

		// Reject mismatched origin
		if _, _, err := BuildPasskeyAssertion(rec, sec, PasskeyAssertRequest{
			RPID:      "github.com",
			Origin:    "https://evil.example.com",
			Challenge: challenge,
		}); err == nil {
			t.Fatalf("expected origin mismatch error for alg=%d", alg)
		}

		// Valid assertion
		resp, nextCount, err := BuildPasskeyAssertion(rec, sec, PasskeyAssertRequest{
			RPID:      "github.com",
			Origin:    "https://gist.github.com",
			Challenge: challenge,
		})
		if err != nil {
			t.Fatalf("BuildPasskeyAssertion alg=%d: %v", alg, err)
		}
		if nextCount != 5 || resp.SignCount != 5 {
			t.Fatalf("expected signCount=5, got next=%d resp=%d", nextCount, resp.SignCount)
		}
		authData, err := base64.RawURLEncoding.DecodeString(resp.AuthenticatorData)
		if err != nil || len(authData) != 37 {
			t.Fatalf("invalid authenticatorData: len=%d err=%v", len(authData), err)
		}
		if binary.BigEndian.Uint32(authData[33:37]) != 5 {
			t.Fatalf("authenticatorData signCount mismatch: %d", binary.BigEndian.Uint32(authData[33:37]))
		}
		clientData, err := base64.RawURLEncoding.DecodeString(resp.ClientDataJSON)
		if err != nil {
			t.Fatalf("decode clientDataJSON: %v", err)
		}
		var cd webAuthnClientData
		if err := json.Unmarshal(clientData, &cd); err != nil || cd.Type != "webauthn.get" || cd.Challenge != challenge || cd.Origin != "https://gist.github.com" {
			t.Fatalf("unexpected clientDataJSON: %+v err=%v", cd, err)
		}
		sig, err := base64.RawURLEncoding.DecodeString(resp.Signature)
		if err != nil {
			t.Fatalf("decode signature: %v", err)
		}
		cdHash := sha256.Sum256(clientData)
		signed := append(authData, cdHash[:]...)
		signer, _, err := ParsePasskeyPrivateKey(mat.PrivateKeyPEM)
		if err != nil {
			t.Fatalf("ParsePasskeyPrivateKey: %v", err)
		}
		switch k := signer.(type) {
		case *ecdsa.PrivateKey:
			digest := sha256.Sum256(signed)
			if !ecdsa.VerifyASN1(&k.PublicKey, digest[:], sig) {
				t.Fatalf("ECDSA WebAuthn signature verification failed")
			}
		case ed25519.PrivateKey:
			pub := k.Public().(ed25519.PublicKey)
			if !ed25519.Verify(pub, signed, sig) {
				t.Fatalf("Ed25519 WebAuthn signature verification failed")
			}
		default:
			t.Fatalf("unexpected signer type %T", signer)
		}
	}
}

func TestCXFRoundTripAndMultiSourceMerge(t *testing.T) {
	t.Parallel()
	st := newMemVaultBackend()
	svc, err := NewService(ServiceOptions{StateDir: t.TempDir(), Store: st})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close()

	// Create a login + passkey and export to CXF
	pw := "s3cr3t-pass"
	totp := "JBSWY3DPEHPK3PXP"
	if _, err := svc.UpsertItem(UpsertInput{
		Kind:          KindWebsiteLogin,
		Title:         "GitHub",
		URL:           "https://github.com/login",
		Username:      "alice",
		Password:      &pw,
		TOTPSecret:    &totp,
		RecoveryCodes: []string{"RC-001", "RC-002"},
	}); err != nil {
		t.Fatalf("UpsertItem login: %v", err)
	}
	if _, err := svc.UpsertItem(UpsertInput{
		Kind:            KindPasskey,
		Title:           "GitHub Passkey",
		Username:        "alice",
		PasskeyRPID:     "github.com",
		GeneratePasskey: true,
	}); err != nil {
		t.Fatalf("UpsertItem passkey: %v", err)
	}

	exp, err := svc.Export(ExportRequest{Format: ExportFormatCXF})
	if err != nil {
		t.Fatalf("Export CXF: %v", err)
	}
	if exp.Format != ExportFormatCXF || exp.Count != 2 {
		t.Fatalf("unexpected CXF export: %+v", exp)
	}

	// Import CXF into a fresh vault with auto-format detection
	st2 := newMemVaultBackend()
	svc2, err := NewService(ServiceOptions{StateDir: t.TempDir(), Store: st2})
	if err != nil {
		t.Fatalf("NewService 2: %v", err)
	}
	defer svc2.Close()

	impRes, err := svc2.Import(ImportRequest{
		Format:     ImportFormatAuto,
		Filename:   exp.Filename,
		Content:    exp.Content,
		OnConflict: ConflictMerge,
	})
	if err != nil {
		t.Fatalf("Import CXF: %v", err)
	}
	if impRes.DetectedFormat != ImportFormatCXF || impRes.Added != 2 {
		t.Fatalf("unexpected CXF import result: %+v", impRes)
	}

	// Verify re-importing the same CXF marks both identical and skips them
	reImp, err := svc2.Import(ImportRequest{
		Format:     ImportFormatCXF,
		Content:    exp.Content,
		OnConflict: ConflictMerge,
	})
	if err != nil {
		t.Fatalf("Re-import CXF: %v", err)
	}
	if reImp.Identical != 2 || reImp.Skipped != 2 || reImp.Added != 0 || reImp.Updated != 0 {
		t.Fatalf("expected 2 identical skipped on re-import, got %+v", reImp)
	}
}

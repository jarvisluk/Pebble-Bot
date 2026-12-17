package vault

import "testing"

func TestKEMFingerprintMatchesPublic(t *testing.T) {
	kr, err := NewMemoryKeyring()
	if err != nil {
		t.Fatal(err)
	}
	want := kr.KEMPublic().Fingerprint()
	if got := kr.KEMFingerprint(); got != want || got == "" {
		t.Fatalf("KEMFingerprint() = %q, want %q", got, want)
	}
}

func BenchmarkKEMPublicFingerprint(b *testing.B) {
	kr, err := NewMemoryKeyring()
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fp := kr.KEMPublic().Fingerprint()
		if fp == "" {
			b.Fatal("expected fingerprint")
		}
	}
}

func BenchmarkKEMFingerprint(b *testing.B) {
	kr, err := NewMemoryKeyring()
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fp := kr.KEMFingerprint()
		if fp == "" {
			b.Fatal("expected fingerprint")
		}
	}
}

package eventlog

import (
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
)

func r15BaselineParseBlobHash(s string) ([32]byte, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(s))
	if err != nil || len(raw) != 32 {
		return [32]byte{}, ErrInvalidBlobHash
	}
	var out [32]byte
	copy(out[:], raw)
	return out, nil
}

func r15BaselineBlobPath(blobDir string, hash [32]byte) string {
	h := hex.EncodeToString(hash[:])
	return filepath.Join(blobDir, h[:2], h)
}

func TestR15BlobHashAndPathParity(t *testing.T) {
	hexStr := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	wantH, err := r15BaselineParseBlobHash("  " + hexStr + "\n")
	if err != nil {
		t.Fatal(err)
	}
	gotH, err := ParseBlobHash("  " + hexStr + "\n")
	if err != nil || gotH != wantH {
		t.Fatalf("ParseBlobHash mismatch: got %x err=%v, want %x", gotH, err, wantH)
	}
	if _, err := ParseBlobHash("short"); err == nil {
		t.Fatal("expected error on short hash")
	}
	l := &Log{blobDir: "/tmp/pebble/blobs"}
	if got, want := l.BlobPath(gotH), r15BaselineBlobPath(l.blobDir, gotH); got != want {
		t.Fatalf("BlobPath = %q, want %q", got, want)
	}
}

func BenchmarkR15ParseBlobHash_Baseline(b *testing.B) {
	hexStr := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r15BaselineParseBlobHash(hexStr); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15ParseBlobHash_Optimized(b *testing.B) {
	hexStr := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ParseBlobHash(hexStr); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15BlobPath_Baseline(b *testing.B) {
	var h [32]byte
	for i := range h {
		h[i] = byte(i * 7)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r15BaselineBlobPath("/tmp/pebble/blobs", h)
	}
}

func BenchmarkR15BlobPath_Optimized(b *testing.B) {
	var h [32]byte
	for i := range h {
		h[i] = byte(i * 7)
	}
	l := &Log{blobDir: "/tmp/pebble/blobs"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = l.BlobPath(h)
	}
}

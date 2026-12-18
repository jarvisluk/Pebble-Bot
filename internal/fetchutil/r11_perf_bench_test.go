package fetchutil

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkR11ValidateRemoteURL_Hostname(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ValidateRemoteURL("https://api.github.com/repos/jarvisluk/pebble/releases/latest", false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR11ValidateRemoteURL_PublicIP(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ValidateRemoteURL("https://1.1.1.1/download/pebble.tar.gz", false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR11CleanArchivePath_AlreadyClean(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, ok := CleanArchivePath("pebble-0.2.296/bin/pebble")
		if !ok || p == "" {
			b.Fatal("expected valid path")
		}
	}
}

func BenchmarkR11ExtractSingleFromTarGz(b *testing.B) {
	dir := b.TempDir()
	archivePath := filepath.Join(dir, "sample.tar.gz")
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	payload := bytes.Repeat([]byte("pebble-binary-data-"), 512)
	if err := tw.WriteHeader(&tar.Header{Name: "pebble-0.2.296/pebble", Mode: 0o755, Size: int64(len(payload))}); err != nil {
		b.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		b.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		b.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(archivePath, buf.Bytes(), 0o644); err != nil {
		b.Fatal(err)
	}
	destPath := filepath.Join(dir, "pebble")
	opts := ExtractOptions{
		Filter: func(_, base string) bool { return base == "pebble" },
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := ExtractSingleFromTarGz(archivePath, destPath, opts); err != nil {
			b.Fatal(err)
		}
	}
}

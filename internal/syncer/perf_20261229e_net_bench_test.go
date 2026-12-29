package syncer

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
)

func makePerf20261229eManifest(n int) *Manifest {
	files := make([]FileEntry, n)
	for i := range files {
		sum := sha256.Sum256([]byte(fmt.Sprintf("file-%d", i)))
		files[i] = FileEntry{
			Path:        fmt.Sprintf("workspaces/bot-%d/notes/item-%03d.md", i%8, i),
			Size:        int64(1024 + i*13),
			ModTimeUnix: 1735459200 + int64(i),
			SHA256:      hex.EncodeToString(sum[:]),
			VC:          VectorClock{"host-a": uint64(i + 1), "host-b": uint64(i%5 + 1)},
		}
	}
	return &Manifest{
		HostID:      "host-macbook-pro",
		GeneratedAt: "2026-12-29T07:00:00Z",
		Files:       files,
	}
}

func BenchmarkPerf20261229e_ComputeManifestETag(b *testing.B) {
	m := makePerf20261229eManifest(128)
	b.ReportAllocs()
	b.ResetTimer()
	var etag string
	for i := 0; i < b.N; i++ {
		etag = ComputeManifestETag(m)
	}
	if etag == "" {
		b.Fatal("empty etag")
	}
}

func BenchmarkPerf20261229e_FetchAndVerifyRemoteData(b *testing.B) {
	data := make([]byte, 4096)
	for i := range data {
		data[i] = byte(i)
	}
	sum := sha256.Sum256(data)
	entry := FileEntry{
		Path:   "workspaces/bot-0/doc.md",
		Size:   int64(len(data)),
		SHA256: hex.EncodeToString(sum[:]),
	}
	fetch := func() ([]byte, error) { return data, nil }
	b.ReportAllocs()
	b.ResetTimer()
	var sha string
	for i := 0; i < b.N; i++ {
		_, gotSHA, err := fetchAndVerifyRemoteData(entry, fetch, "")
		if err != nil {
			b.Fatal(err)
		}
		sha = gotSHA
	}
	if sha == "" {
		b.Fatal("empty sha")
	}
}

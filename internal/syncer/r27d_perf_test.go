package syncer

import (
	"bytes"
	"compress/gzip"
	"io"
	"math/rand"
	"net/http"
	"testing"
)

func TestDefaultSyncHTTPClient_Pooling(t *testing.T) {
	tr, ok := defaultSyncHTTPClient.Transport.(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("expected *http.Transport, got %T", defaultSyncHTTPClient.Transport)
	}
	if tr.MaxIdleConnsPerHost < 16 {
		t.Fatalf("expected MaxIdleConnsPerHost >= 16, got %d", tr.MaxIdleConnsPerHost)
	}
	if tr.MaxIdleConns < 64 {
		t.Fatalf("expected MaxIdleConns >= 64, got %d", tr.MaxIdleConns)
	}
}

func TestMaybeGzipBytes_RoundTripAndIncompressible(t *testing.T) {
	compressible := bytes.Repeat([]byte(`{"path":"workspaces/demo.txt","size":1234}`), 120)
	gz, ok := maybeGzipBytes(compressible)
	if !ok {
		t.Fatalf("expected compressible payload to be gzipped")
	}
	if len(gz) >= len(compressible) {
		t.Fatalf("expected compressed len %d < raw len %d", len(gz), len(compressible))
	}
	gr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	got, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil || !bytes.Equal(got, compressible) {
		t.Fatalf("gzip roundtrip mismatch: err=%v len=%d want=%d", err, len(got), len(compressible))
	}

	rng := rand.New(rand.NewSource(42))
	incompressible := make([]byte, 64<<10)
	rng.Read(incompressible)
	out, ok := maybeGzipBytes(incompressible)
	if ok {
		t.Fatalf("expected random incompressible payload not to be gzipped")
	}
	if len(out) != len(incompressible) || &out[0] != &incompressible[0] {
		t.Fatalf("expected original slice to be returned untouched")
	}
}

func BenchmarkMaybeGzipBytes_Incompressible64KB(b *testing.B) {
	rng := rand.New(rand.NewSource(42))
	payload := make([]byte, 64<<10)
	rng.Read(payload)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out, ok := maybeGzipBytes(payload)
		if ok || len(out) != len(payload) {
			b.Fatalf("unexpected result: ok=%v len=%d", ok, len(out))
		}
	}
}

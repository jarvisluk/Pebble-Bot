package intranet

import (
	"io"
	"testing"
)

type noopRWC struct{}

func (noopRWC) Read([]byte) (int, error)  { return 0, io.EOF }
func (noopRWC) Write(p []byte) (int, error) { return len(p), nil }
func (noopRWC) Close() error              { return nil }

func BenchmarkPerf20261230aSpliceConns(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		SpliceConns(noopRWC{}, noopRWC{})
	}
}

func BenchmarkPerf20261230aWriteStreamRespServices(b *testing.B) {
	resp := StreamResponse{
		OK: true,
		Services: []DiscoveredService{
			{Port: 3000, Scheme: "http", Title: "Vite Dev"},
			{Port: 8080, Scheme: "http", Title: "API Server"},
			{Port: 5173, Scheme: "http", Title: "Frontend"},
		},
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := writeStreamResp(io.Discard, resp); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerf20261230aWriteStreamRespError(b *testing.B) {
	resp := StreamResponse{
		OK:    false,
		Code:  ErrCodePortBlocked,
		Error: "requested port is blocked by host policy",
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := writeStreamResp(io.Discard, resp); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerf20261230aStreamNetConnRemoteAddr(b *testing.B) {
	c := &streamNetConn{port: 8443}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = c.RemoteAddr()
	}
}

func TestPerf20261230aWriteStreamRespFormat(t *testing.T) {
	t.Parallel()
	var buf []byte
	w := &sliceWriter{dst: &buf}
	if err := writeStreamResp(w, StreamResponse{OK: true}); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "{\"ok\":true}\n" {
		t.Fatalf("unexpected ok response: %q", string(buf))
	}

	buf = buf[:0]
	if err := writeStreamResp(w, StreamResponse{OK: false, Code: ErrCodeInvalidPort, Error: "invalid port"}); err != nil {
		t.Fatal(err)
	}
	want := "{\"ok\":false,\"code\":\"invalid_port\",\"error\":\"invalid port\"}\n"
	if string(buf) != want {
		t.Fatalf("got %q, want %q", string(buf), want)
	}
}

type sliceWriter struct{ dst *[]byte }

func (w *sliceWriter) Write(p []byte) (int, error) {
	*w.dst = append(*w.dst, p...)
	return len(p), nil
}

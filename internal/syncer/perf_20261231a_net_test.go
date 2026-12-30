package syncer

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func BenchmarkDoJSONRequestGzipped(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	cli := srv.Client()
	ctx := context.Background()
	payload := map[string]any{
		"hostId": "predator",
		"items":  strings.Repeat("sync-entry-payload-data-0123456789abcdef,", 256),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := doJSONRequestWithOptions(ctx, cli, http.MethodPost, srv.URL, "tok", payload, nil, true, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPushPeerFileGzipped(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	cli := srv.Client()
	ctx := context.Background()
	data := []byte(strings.Repeat("workspace file line for gzipped sync benchmark 0123456789\n", 512))
	entry := FileEntry{
		Path:        "workspaces/demo/readme.md",
		Size:        int64(len(data)),
		ModTimeUnix: 1700000000,
		SHA256:      "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := pushPeerFileWithGzip(ctx, cli, srv.URL, "tok", "predator", entry, data, true); err != nil {
			b.Fatal(err)
		}
	}
}

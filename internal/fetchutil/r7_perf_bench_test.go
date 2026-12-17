package fetchutil

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func BenchmarkR7CleanArchivePath(b *testing.B) {
	paths := []string{
		"pebble-v1.0.0/bin/pebble",
		"release/assets/icons/app-icon.png",
		"./nested/dir/sub/file.txt",
		"windows\\style\\path\\binary.exe",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, p := range paths {
			if _, ok := CleanArchivePath(p); !ok {
				b.Fatalf("unexpected reject for %q", p)
			}
		}
	}
}

type noopRoundTripper struct{}

func (noopRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader("")),
		Header:     make(http.Header),
	}, nil
}

func BenchmarkR7SafeRoundTripper(b *testing.B) {
	rt := &safeRoundTripper{rt: noopRoundTripper{}, allowPrivate: false}
	req, err := http.NewRequest(http.MethodGet, "https://github.com/jarvisluk/pebble-bot/releases/download/v1.0.0/pebble.tar.gz", nil)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp, err := rt.RoundTrip(req)
		if err != nil {
			b.Fatal(err)
		}
		_ = resp.Body.Close()
	}
}

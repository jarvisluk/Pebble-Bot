package intranet

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func BenchmarkR11IsNoisePortOrProcess(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = IsNoisePortOrProcess(3000, "node")
		_ = IsNoisePortOrProcess(5000, "ControlCenter")
		_ = IsNoisePortOrProcess(8080, "vite")
	}
}

func BenchmarkR11WriteStreamResp_OK(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := writeStreamResp(io.Discard, StreamResponse{OK: true}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR11SessionCookieAuth(b *testing.B) {
	tok := "0123456789abcdef0123456789abcdef"
	tokBytes := []byte(tok)
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:43210/api/ping", nil)
	req.Header.Set("Cookie", "theme=dark; __pebble_intranet_tok="+tok+"; session=xyz")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !hasValidSessionCookie(req, sessionCookieName, tokBytes) {
			b.Fatal("cookie mismatch")
		}
	}
}

func TestR11HasValidSessionCookie(t *testing.T) {
	tok := "0123456789abcdef0123456789abcdef"
	tokBytes := []byte(tok)
	cases := []struct {
		name    string
		headers []string
		want    bool
	}{
		{"single", []string{sessionCookieName + "=" + tok}, true},
		{"middle", []string{"theme=dark; " + sessionCookieName + "=" + tok + "; session=xyz"}, true},
		{"quoted", []string{sessionCookieName + `="` + tok + `"`}, true},
		{"multi_header", []string{"a=1", "b=2; " + sessionCookieName + "=" + tok}, true},
		{"wrong_val", []string{sessionCookieName + "=wrong"}, false},
		{"prefix_name", []string{"x" + sessionCookieName + "=" + tok}, false},
		{"missing", []string{"theme=dark; session=xyz"}, false},
		{"empty", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:43210/api/ping", nil)
			for _, h := range tc.headers {
				req.Header.Add("Cookie", h)
			}
			if got := hasValidSessionCookie(req, sessionCookieName, tokBytes); got != tc.want {
				t.Fatalf("hasValidSessionCookie(%q) = %v, want %v", tc.headers, got, tc.want)
			}
		})
	}
}

package intranet

import (
	"net/http"
	"strings"
	"testing"
)

func BenchmarkR7ExtractHTMLTitle(b *testing.B) {
	raw := []byte("HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" +
		"<!doctype html><html><head><meta charset=\"utf-8\">" +
		strings.Repeat("<link rel=\"stylesheet\" href=\"/assets/app.css\">", 120) +
		"<title data-rh=\"true\">  Pebble &amp; Dev   Dashboard  </title></head><body>" +
		strings.Repeat("<div>content</div>", 200) +
		"</body></html>")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got := ExtractHTMLTitle(raw)
		if got != "Pebble & Dev Dashboard" {
			b.Fatalf("got %q", got)
		}
	}
}

func BenchmarkR7StripInternalCookies_NoInternal(b *testing.B) {
	req, _ := http.NewRequest(http.MethodGet, "http://localhost:3000/", nil)
	cookieVal := "session_id=abc123; theme=dark; sidebar=open; csrftoken=xyz987"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req.Header.Set("Cookie", cookieVal)
		stripInternalCookies(req)
	}
}

func BenchmarkR7StripInternalCookies_WithInternal(b *testing.B) {
	req, _ := http.NewRequest(http.MethodGet, "http://localhost:3000/", nil)
	cookieVal := "session_id=abc123; __pebble_intranet_tok=deadbeef; theme=dark; bot_hub_token=secret"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req.Header.Set("Cookie", cookieVal)
		stripInternalCookies(req)
	}
}

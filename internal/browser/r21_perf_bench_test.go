package browser

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkR21_ValidateBrowserOpenURL(b *testing.B) {
	u := "https://example.com/docs/getting-started?lang=en#install"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		got, err := validateBrowserOpenURL(u)
		if err != nil || got != u {
			b.Fatalf("unexpected: %q %v", got, err)
		}
	}
}

func makeRealisticNonDocCDPResponse(extraBytes int) []byte {
	var b strings.Builder
	b.WriteString(`{"requestId":"1234.56","loaderId":"loader-1","timestamp":12345.678,"type":"Script","frameId":"frame-main","response":{"url":"https://cdn.example.com/assets/app.bundle.js","status":200,"statusText":"OK","mimeType":"application/javascript","headers":{`)
	for i := 0; b.Len() < extraBytes; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `"x-header-%d":"value-padding-payload-%d-abcdef0123456789"`, i, i)
	}
	b.WriteString(`},"timing":{"requestTime":12345.0,"dnsStart":0,"dnsEnd":1,"connectStart":1,"connectEnd":2}}}`)
	return []byte(b.String())
}

func BenchmarkR21_ExtractDocumentResponseStatus_NonDoc12KB(b *testing.B) {
	raw := makeRealisticNonDocCDPResponse(12 * 1024)
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, ok := extractDocumentResponseStatus(raw, "frame-main"); ok {
			b.Fatal("expected non-document event to return false")
		}
	}
}

func TestR21_ExtractDocumentResponseStatusParity(t *testing.T) {
	nonDoc := makeRealisticNonDocCDPResponse(8 * 1024)
	if status, ok := extractDocumentResponseStatus(nonDoc, "frame-main"); ok || status != 0 {
		t.Fatalf("expected non-doc false, got (%d, %v)", status, ok)
	}
	doc := []byte(`{"frameId":"frame-main","type":"Document","response":{"status":204,"url":"https://example.com"}}`)
	if status, ok := extractDocumentResponseStatus(doc, "frame-main"); !ok || status != 204 {
		t.Fatalf("expected (204, true), got (%d, %v)", status, ok)
	}
	docWrongFrame := []byte(`{"frameId":"other","type":"Document","response":{"status":200,"url":"https://example.com"}}`)
	if _, ok := extractDocumentResponseStatus(docWrongFrame, "frame-main"); ok {
		t.Fatal("expected wrong frame to return false")
	}
	docEscaped := []byte(`{"frameId":"frame-main","type":"\u0044ocument","response":{"status":201,"url":"https://example.com"}}`)
	if status, ok := extractDocumentResponseStatus(docEscaped, "frame-main"); !ok || status != 201 {
		t.Fatalf("expected escaped Document (201, true), got (%d, %v)", status, ok)
	}
	docEmptyFrame := []byte(`{"frameId":"any","type":"document","response":{"status":404,"url":"https://example.com"}}`)
	if status, ok := extractDocumentResponseStatus(docEmptyFrame, ""); !ok || status != 404 {
		t.Fatalf("expected empty wantFrameID (404, true), got (%d, %v)", status, ok)
	}
}

func TestR21_ValidateBrowserOpenURLSecurityAndParity(t *testing.T) {
	okCases := map[string]string{
		"about:blank":                 "about:blank",
		"ABOUT:BLANK":                 "about:blank",
		"https://example.com/path?a=1": "https://example.com/path?a=1",
		"http://127.0.0.1:8080/health": "http://127.0.0.1:8080/health",
		"example.com":                 "https://example.com",
		"localhost:3000/app":          "https://localhost:3000/app",
	}
	for in, want := range okCases {
		got, err := validateBrowserOpenURL(in)
		if err != nil || got != want {
			t.Fatalf("validateBrowserOpenURL(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}
	badCases := []string{
		"",
		"   ",
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"file:///etc/passwd",
		"ftp://example.com/file",
		"https:///missing-host",
		"http://",
		"https://example.com\nX-Injected: 1",
	}
	for _, in := range badCases {
		if got, err := validateBrowserOpenURL(in); err == nil {
			t.Fatalf("validateBrowserOpenURL(%q) succeeded with %q, expected error", in, got)
		}
	}
}

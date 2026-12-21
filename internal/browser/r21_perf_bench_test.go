package browser

import "testing"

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

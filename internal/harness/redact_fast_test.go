package harness

import (
	"regexp"
	"testing"
)

func TestRedactACPSecretsFastMatchesLegacyRegex(t *testing.T) {
	legacyRE := regexp.MustCompile(`(?i)(bearer\s+[A-Za-z0-9._~+/=-]+|(?:api[_-]?key|token|secret|password|authorization)\s*[:=]\s*[^\s,;'"}\]]+)`)
	cases := []string{
		"",
		"normal error without secrets",
		"Bearer sk-abc123.def_~+/=-",
		"bearer\tmyToken123, next",
		"BEARER   !invalid-no-token-chars",
		"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.foo.bar",
		"authorization = basic_cred; done",
		"api_key=sk-1234567890",
		"api-key: \"secretval\"",
		"apikey=abc123",
		"token: tok_xyz, secret=s3cr3t; password=pw!}",
		`{"api_key":"abc","token":'xyz',"secret":val}]`,
		"prefix token=1 middle Bearer tok2 suffix api_key: k3",
		"key=val without matching prefix",
		"bearer",
		"token=",
		"password:   ",
	}
	for _, tc := range cases {
		want := legacyRE.ReplaceAllString(tc, "[REDACTED]")
		got := redactACPSecretsFast(tc)
		if got != want {
			t.Errorf("redactACPSecretsFast(%q) = %q, want %q", tc, got, want)
		}
	}
}

package project

import (
	"errors"
	"strings"
	"testing"
)

func TestHTTPInsteadOfOverride(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw     string
		wantOK  bool
		wantKey string
		wantVal string
	}{
		{"https://github.com/org/repo.git", true, "url.https://github.com/.insteadOf", "https://github.com/"},
		{"http://127.0.0.1:8080/org/repo.git", true, "url.http://127.0.0.1:8080/.insteadOf", "http://127.0.0.1:8080/"},
		{"git@github.com:org/repo.git", false, "", ""},
		{"ssh://git@github.com/org/repo.git", false, "", ""},
		{"", false, "", ""},
	}
	for _, tc := range cases {
		k, v, ok := httpInsteadOfOverride(tc.raw)
		if ok != tc.wantOK || k != tc.wantKey || v != tc.wantVal {
			t.Errorf("httpInsteadOfOverride(%q) = (%q, %q, %v), want (%q, %q, %v)", tc.raw, k, v, ok, tc.wantKey, tc.wantVal, tc.wantOK)
		}
	}
}

func TestIsLikelySSHRewriteError(t *testing.T) {
	t.Parallel()
	positive := []string{
		"Connection closed by 20.6.7.17 port 22",
		"Connection to github.com closed by remote host.",
		"git@github.com: Permission denied (publickey).",
		"Host key verification failed.",
		"kex_exchange_identification: read: Connection reset by peer",
	}
	for _, msg := range positive {
		if !isLikelySSHRewriteError(errors.New(msg)) {
			t.Errorf("expected SSH rewrite error for %q", msg)
		}
	}
	negative := []string{
		"fatal: could not read Username for 'https://github.com': terminal prompts disabled",
		"fatal: repository 'https://github.com/org/missing.git/' not found",
		"LibreSSL SSL_connect: SSL_ERROR_SYSCALL in connection to github.com:443",
	}
	for _, msg := range negative {
		if isLikelySSHRewriteError(errors.New(msg)) {
			t.Errorf("did not expect SSH rewrite error for %q", msg)
		}
	}
}

func TestPrepareGitAuthForceHTTPURL(t *testing.T) {
	t.Parallel()
	env, err := prepareGitAuth(gitAuthConfig{ForceHTTPURL: "https://github.com/jarvisluk/repo.git"})
	if err != nil {
		t.Fatalf("prepareGitAuth failed: %v", err)
	}
	defer env.cleanup()

	joined := strings.Join(env.extraEnv, "\n")
	if !strings.Contains(joined, "GIT_CONFIG_COUNT=1") {
		t.Fatalf("expected GIT_CONFIG_COUNT=1, got:\n%s", joined)
	}
	if !strings.Contains(joined, "GIT_CONFIG_KEY_0=url.https://github.com/.insteadOf") {
		t.Fatalf("expected insteadOf key, got:\n%s", joined)
	}
	if !strings.Contains(joined, "GIT_CONFIG_VALUE_0=https://github.com/") {
		t.Fatalf("expected insteadOf value, got:\n%s", joined)
	}
}

package project

import (
	"strings"
	"testing"
)

func TestValidateProjectID(t *testing.T) {
	t.Parallel()
	valid := []string{"a", "pebble", "my-app_01", "repo.v2", "App-123"}
	for _, id := range valid {
		if err := ValidateProjectID(id); err != nil {
			t.Errorf("ValidateProjectID(%q) unexpected error: %v", id, err)
		}
	}
	invalid := []string{"", " ", " leading", "trailing ", "..", "../evil", "a/b", `a\b`, ".hidden", "foo.", "foo..bar", "repo.git", "repo.GIT", "repo.lock", "-dash", strings.Repeat("a", 65), "bad name"}
	for _, id := range invalid {
		err := ValidateProjectID(id)
		if err == nil {
			t.Errorf("ValidateProjectID(%q) expected error, got nil", id)
			continue
		}
		if ErrorCode(err) != ErrCodeInvalidProjectID {
			t.Errorf("ValidateProjectID(%q) error code = %q, want %q", id, ErrorCode(err), ErrCodeInvalidProjectID)
		}
	}
}
func TestSlugifyProjectID(t *testing.T) {
	t.Parallel()
	cases := map[string]string{"My Awesome App": "my-awesome-app", "pebble.git": "pebble", "  Hello__World ": "hello-world", "///": "project"}
	for in, want := range cases {
		if got := SlugifyProjectID(in); got != want {
			t.Errorf("SlugifyProjectID(%q) = %q, want %q", in, got, want)
		}
	}
}
func TestNormalizeRefNamespace(t *testing.T) {
	t.Parallel()
	if got, err := NormalizeRefNamespace(""); err != nil || got != DefaultRefNamespace {
		t.Fatalf("NormalizeRefNamespace(\"\") = (%q, %v), want (%q, nil)", got, err, DefaultRefNamespace)
	}
	valid := []string{"refs/nodes", "refs/nodes/", "refs/heads/pebble", "refs/pebble/sync"}
	for _, ns := range valid {
		if _, err := NormalizeRefNamespace(ns); err != nil {
			t.Errorf("NormalizeRefNamespace(%q) unexpected error: %v", ns, err)
		}
	}
	invalid := []string{"nodes", "refs", "refs/", "refs/upstream", "refs/upstream/sub", "refs/UPSTREAM", "refs/heads", "refs/HEADS", "refs/tags", "refs/TAGS", "refs/tags/pebble", "refs/remotes", "refs/REMOTES", "refs/remotes/pebble", "refs/Notes", "refs/nodes/../upstream", "refs/nodes/bad ref", "-refs/nodes", "refs/nodes/a.lock"}
	for _, ns := range invalid {
		if _, err := NormalizeRefNamespace(ns); err == nil {
			t.Errorf("NormalizeRefNamespace(%q) expected error, got nil", ns)
		}
	}
}
func TestValidateRemoteURL(t *testing.T) {
	t.Parallel()
	valid := []string{"https://github.com/org/repo.git", "http://127.0.0.1:3789/api/git/demo.git", "ssh://git@github.com:22/org/repo.git", "git@github.com:org/repo.git", "file:///tmp/bare.git", "/tmp/bare.git"}
	for _, u := range valid {
		if err := ValidateRemoteURL(u); err != nil {
			t.Errorf("ValidateRemoteURL(%q) unexpected error: %v", u, err)
		}
	}
	invalid := []string{"", "--upload-pack=evil", "https://user:secret@github.com/org/repo.git", "https://ghp_token123@github.com/org/repo.git", "http://token@127.0.0.1:3789/api/git/demo.git", "ssh://git:password@github.com/org/repo.git", "ext::sh -c touch% /tmp/pwned", "fd::0/repo", "https://github.com/org/repo.git\nmalicious", "ftp://example.com/repo.git"}
	for _, u := range invalid {
		tbErrIf(t, (ValidateRemoteURL(u)) == nil, "ValidateRemoteURL(%q) expected error, got nil", u)
	}
}
func TestCanonicalOriginURL(t *testing.T) {
	t.Parallel()
	want, equivalents := "github.com/org/pebble", []string{"git@github.com:Org/Pebble.git", "https://github.com/org/pebble", "https://github.com/org/pebble.git", "https://github.com:443/Org/Pebble.git/", "ssh://git@github.com:22/Org/Pebble.git", "https://alice@github.com/Org/Pebble.git"}
	for _, u := range equivalents {
		if got := CanonicalOriginURL(u); got != want {
			t.Errorf("CanonicalOriginURL(%q) = %q, want %q", u, got, want)
		}
	}
	if got := CanonicalOriginURL("https://gitea.example.com:8443/Team/Repo.git"); got != "gitea.example.com:8443/team/repo" {
		t.Errorf("non-default port canonical = %q", got)
	}
}
func TestValidateRemoteNameAndCredEnv(t *testing.T) {
	t.Parallel()
	if err := ValidateRemoteName("origin"); err == nil {
		t.Fatal("ValidateRemoteName(\"origin\") must fail")
	}
	if err := ValidateRemoteName("pebble"); err != nil {
		t.Fatalf("ValidateRemoteName(\"pebble\") unexpected error: %v", err)
	}
	if err := ValidateCredEnvVar("GITHUB_TOKEN"); err != nil {
		t.Fatalf("ValidateCredEnvVar(\"GITHUB_TOKEN\") unexpected error: %v", err)
	}
	for _, bad := range []string{"ghp_lowercase", "TOKEN=secret", "123BAD", "A B", "$(evil)"} {
		tbErrIf(t, (ValidateCredEnvVar(bad)) == nil, "ValidateCredEnvVar(%q) expected error", bad)
	}
}
func TestIsSensitiveGitPath(t *testing.T) {
	t.Parallel()
	sensitive := []string{".env", "././.env", "a/../.env", ".env.local", "services/api/.env.production", ".pebble/token", "sub/.pebble/state.json", "config/bots.json", "nested/config/bots.json", "opencode.json", "nested/opencode.json", ".agents/mcp_config.json", ".pi/mcp.json", "certs/server.pem", "secrets/private.key", "ssh/id_ed25519", ".npmrc", ".netrc"}
	for _, p := range sensitive {
		if !IsSensitiveGitPath(p) {
			t.Errorf("IsSensitiveGitPath(%q) = false, want true", p)
		}
	}
	safe := []string{"README.md", "cmd/main.go", "internal/project/repo.go", "docs/env-guide.md"}
	for _, p := range safe {
		if IsSensitiveGitPath(p) {
			t.Errorf("IsSensitiveGitPath(%q) = true, want false", p)
		}
	}
}
func TestProjectConfigValidate(t *testing.T) {
	t.Parallel()
	valid := ProjectConfig{ID: "demo-proj", DefaultBranch: "main", Relay: RelayConfig{Mode: RelayModeHubMirror}, Upstream: &UpstreamConfig{URL: "https://github.com/org/demo.git", CredEnvVar: "GITHUB_TOKEN"}, Sync: SyncPolicy{IntervalSec: 60, AutoFastForward: AutoFFNonCurrent}}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid config failed: %v", err)
	}
	badExternal := ProjectConfig{ID: "demo-proj", Relay: RelayConfig{Mode: RelayModeExternal}}
	if err := badExternal.Validate(); err == nil {
		t.Fatal("expected error for external relay without url")
	}
	badFF := ProjectConfig{ID: "demo-proj", Sync: SyncPolicy{AutoFastForward: "force_reset"}}
	if err := badFF.Validate(); err == nil {
		t.Fatal("expected error for invalid autoFastForward")
	}
	badBranch := ProjectConfig{ID: "demo-proj", DefaultBranch: "-evil"}
	if err := badBranch.Validate(); err == nil {
		t.Fatal("expected error for leading-dash defaultBranch")
	}
	withPeers := ProjectConfig{ID: "demo-proj", BackupPeers: []string{" mac-mini ", "predator", "mac-mini"}}
	if err := withPeers.Validate(); err != nil {
		t.Fatalf("valid backupPeers failed: %v", err)
	}
	normPeers := withPeers.NormalizedBackupPeers()
	if len(normPeers) != 2 || normPeers[0] != "mac-mini" || normPeers[1] != "predator" {
		t.Fatalf("NormalizedBackupPeers() = %v, want [mac-mini predator]", normPeers)
	}
	for _, badPeers := range [][]string{{""}, {"   "}, {"../evil"}, {"bad peer"}, {"node.lock"}} {
		cfg := ProjectConfig{ID: "demo-proj", BackupPeers: badPeers}
		if err := cfg.Validate(); err == nil {
			t.Errorf("expected error for invalid backupPeers %v", badPeers)
		} else if ErrorCode(err) != ErrCodeInvalidNodeID {
			t.Errorf("backupPeers %v error code = %q, want %q", badPeers, ErrorCode(err), ErrCodeInvalidNodeID)
		}
	}
	var defaultPolicy SyncPolicy
	if !defaultPolicy.IsShadowWIPUntracked() {
		t.Fatal("SyncPolicy.IsShadowWIPUntracked() should default to true when nil")
	}
	falseVal := false
	offPolicy := SyncPolicy{ShadowWIPUntracked: &falseVal}
	if offPolicy.IsShadowWIPUntracked() {
		t.Fatal("SyncPolicy.IsShadowWIPUntracked() should return false when explicitly false")
	}
}
func TestCredentialSanitizationAndAuthHygiene(t *testing.T) {
	if got := SanitizeURL("user:supersecret@host:org/repo.git"); got != "user@host:org/repo.git" {
		t.Errorf("SanitizeURL SCP = %q, want user@host:org/repo.git", got)
	}
	if got := SanitizeURL(":supersecret@host:org/repo.git"); got != "host:org/repo.git" {
		t.Errorf("SanitizeURL SCP empty user = %q, want host:org/repo.git", got)
	}
	if err := ValidateRemoteURL("user:supersecret@host:org/repo.git"); err == nil {
		t.Fatal("expected SCP password rejection")
	} else if strings.Contains(err.Error(), "supersecret") {
		t.Fatalf("ValidateRemoteURL leaked SCP password: %v", err)
	}
	if err := ValidateRemoteURL("https://user:supersecret@bad host/repo.git"); err == nil {
		t.Fatal("expected malformed URL rejection")
	} else {
		if strings.Contains(err.Error(), "supersecret") {
			t.Fatalf("ValidateRemoteURL leaked malformed URL password: %v", err)
		}
		if pe, ok := err.(*Error); ok && pe.Err != nil {
			t.Fatalf("ValidateRemoteURL must not wrap raw *url.Error: %v", pe.Err)
		}
	}
	if _, err := prepareGitAuth(gitAuthConfig{BearerToken: "tok\r\nX-Injected: 1"}); err == nil {
		t.Fatal("prepareGitAuth must reject CRLF in BearerToken")
	}
	t.Setenv("TEST_PAT_USER_PASS", "ghp_secretUserToken999:x-oauth-basic")
	authEnv, err := prepareGitAuth(gitAuthConfig{CredEnvVar: "TEST_PAT_USER_PASS"})
	if err != nil {
		t.Fatalf("prepareGitAuth: %v", err)
	}
	defer authEnv.cleanup()
	if redacted := redactSecrets("fatal: auth failed for ghp_secretUserToken999", authEnv.secrets); strings.Contains(redacted, "ghp_secretUserToken999") {
		t.Fatalf("redactSecrets failed to redact secret username token: %q", redacted)
	}
}

package project

import (
	"regexp"
	"strings"
	"testing"
)

var (
	r18BaselineIdentRe   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	r18BaselineCredRe    = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,127}$`)
	r18BaselineHexSHARe  = regexp.MustCompile(`^([0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`)
)

func baselineValidateProjectIDR18(id string) bool {
	if id == "" || id != strings.TrimSpace(id) {
		return false
	}
	if !r18BaselineIdentRe.MatchString(id) {
		return false
	}
	if strings.Contains(id, "..") || strings.HasSuffix(id, ".") || strings.HasSuffix(strings.ToLower(id), ".git") || strings.HasSuffix(strings.ToLower(id), ".lock") {
		return false
	}
	return true
}

func baselineValidateRefNameR18(ref string) bool {
	if ref == "" || strings.HasPrefix(ref, "-") || strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") || strings.HasSuffix(ref, ".") {
		return false
	}
	if strings.Contains(ref, "..") || strings.Contains(ref, "//") || strings.Contains(ref, "@{") || ref == "@" {
		return false
	}
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if c <= 0x20 || c == 0x7f {
			return false
		}
		switch c {
		case '~', '^', ':', '?', '*', '[', '\\':
			return false
		}
	}
	for _, seg := range strings.Split(ref, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") || strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, ".lock") {
			return false
		}
	}
	return true
}

func TestR18ValidatorsParity(t *testing.T) {
	t.Parallel()
	projectIDs := []string{"pebble-bot", "bot_hub.v2", "bad..id", "repo.GIT", "repo.Lock", "-bad", "", " valid", strings.Repeat("a", 65)}
	for _, id := range projectIDs {
		got := ValidateProjectID(id) == nil
		want := baselineValidateProjectIDR18(id)
		if got != want {
			t.Fatalf("ValidateProjectID(%q) ok=%v, want %v", id, got, want)
		}
	}
	refs := []string{"refs/heads/main", "refs/heads/feat/perf-100x", "refs/heads/.hidden", "refs/heads/main.lock", "refs/heads/a..b", "@", ""}
	for _, ref := range refs {
		got := ValidateRefName(ref) == nil
		want := baselineValidateRefNameR18(ref)
		if got != want {
			t.Fatalf("ValidateRefName(%q) ok=%v, want %v", ref, got, want)
		}
	}
	for _, env := range []string{"GITHUB_TOKEN", "_API_KEY_2", "lower_case", "1BAD"} {
		got := ValidateCredEnvVar(env) == nil
		want := r18BaselineCredRe.MatchString(env)
		if got != want {
			t.Fatalf("ValidateCredEnvVar(%q) ok=%v, want %v", env, got, want)
		}
	}
	for _, sha := range []string{strings.Repeat("a1", 20), strings.Repeat("F0", 32), "deadbeef", strings.Repeat("z", 40)} {
		got := ValidateRootCommit(sha) == nil
		want := r18BaselineHexSHARe.MatchString(sha)
		if got != want {
			t.Fatalf("ValidateRootCommit(%q) ok=%v, want %v", sha, got, want)
		}
	}
}

func BenchmarkR18Validators(b *testing.B) {
	const (
		pid = "pebble-bot-hub-prod"
		ref = "refs/heads/feat/perf-100x-r18-go-hub"
		sha = "0123456789abcdef0123456789abcdef01234567"
		env = "GITHUB_ACTIONS_DEPLOY_TOKEN"
	)
	b.Run("Baseline_RegexpAndSplit", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if !baselineValidateProjectIDR18(pid) || !baselineValidateRefNameR18(ref) || !r18BaselineHexSHARe.MatchString(sha) || !r18BaselineCredRe.MatchString(env) {
				b.Fatal("expected valid")
			}
		}
	})
	b.Run("Optimized_ZeroAllocASCII", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if ValidateProjectID(pid) != nil || ValidateRefName(ref) != nil || ValidateRootCommit(sha) != nil || ValidateCredEnvVar(env) != nil {
				b.Fatal("expected valid")
			}
		}
	})
}

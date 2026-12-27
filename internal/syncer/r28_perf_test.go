package syncer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestR28MergePlanSuggestionAndLowerTrimParity(t *testing.T) {
	idCases := []string{"proj-a", `weird"id`, "proj\\slash", ""}
	for _, id := range idCases {
		want := fmt.Sprintf("Project ID %q refers to different git repositories on local and remote hosts; rename one before merging.", id)
		if got := formatIDCollisionSuggestion(id); got != want {
			t.Fatalf("formatIDCollisionSuggestion(%q) = %q, want %q", id, got, want)
		}
	}

	repoCases := [][3]string{
		{"local-1", "remote-1", "abcdef0123456789"},
		{`a"b`, "c\\d", "1234"},
		{"", "", ""},
	}
	for _, c := range repoCases {
		want := fmt.Sprintf("Unify local project %q with remote project %q (same rootCommit %s).", c[0], c[1], c[2])
		if got := formatSameRepoSuggestion(c[0], c[1], c[2]); got != want {
			t.Fatalf("formatSameRepoSuggestion(%q,%q,%q) = %q, want %q", c[0], c[1], c[2], got, want)
		}
	}

	trimCases := []string{
		"",
		"  abcdef1234  ",
		"ABCDEF1234",
		"  AbCdEf  ",
		"abc\t\n",
		"ÜBER",
	}
	for _, s := range trimCases {
		want := strings.ToLower(strings.TrimSpace(s))
		if got := lowerTrimASCII(s); got != want {
			t.Fatalf("lowerTrimASCII(%q) = %q, want %q", s, got, want)
		}
	}
	if got := lowerTrimASCII("  ABCDEF  "); got != "abcdef" {
		t.Fatalf("lowerTrimASCII uppercase = %q, want abcdef", got)
	}
	if got := lowerTrimASCII("  abcdef  "); got != "abcdef" {
		t.Fatalf("lowerTrimASCII lowercase = %q, want abcdef", got)
	}
	if got := lowerTrimASCII("ÜBER"); got != "über" {
		t.Fatalf("lowerTrimASCII unicode = %q, want über", got)
	}
}

func TestR28RejectSymlinkComponentsStatVerifiedDirs(t *testing.T) {
	root := t.TempDir()
	rel := "workspaces/bot-1/sub/file.txt"
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	verified := make(map[string]bool)
	abs1, fi1, statErr1, err1 := rejectSymlinkComponentsStat(root, rel, verified)
	if err1 != nil || statErr1 != nil || fi1 == nil || abs1 != full {
		t.Fatalf("first call = (%q, %v, %v, %v), want %q", abs1, fi1, statErr1, err1, full)
	}
	// Cached prefix lookup path
	abs2, fi2, statErr2, err2 := rejectSymlinkComponentsStat(root, rel, verified)
	if err2 != nil || statErr2 != nil || fi2 == nil || abs2 != full {
		t.Fatalf("second call = (%q, %v, %v, %v), want %q", abs2, fi2, statErr2, err2, full)
	}
	if len(verified) != 3 {
		t.Fatalf("expected 3 verified dirs, got %d: %v", len(verified), verified)
	}
}

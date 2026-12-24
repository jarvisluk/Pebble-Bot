package harness

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNormalizeToolDisplayName(t *testing.T) {
	t.Parallel()
	if got := NormalizeToolDisplayName("   \n\t  "); got != "" {
		t.Fatalf("expected empty string for whitespace input, got %q", got)
	}
	if got := NormalizeToolDisplayName("read\n  file\t\tnow"); got != "read file now" {
		t.Fatalf("got %q, want %q", got, "read file now")
	}
	long := strings.Repeat("x", 150)
	got := NormalizeToolDisplayName(long)
	if n := utf8.RuneCountInString(got); n != acpToolDisplayNameMaxRunes {
		t.Fatalf("rune count = %d, want %d", n, acpToolDisplayNameMaxRunes)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected ellipsis suffix, got %q", got)
	}
}

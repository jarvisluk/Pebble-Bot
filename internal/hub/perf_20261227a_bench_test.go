package hub

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

var testRefCompactFilePathRe = regexp.MustCompile(`(?:[A-Za-z0-9_.-]+/)+[A-Za-z0-9_.-]+\.[A-Za-z0-9]{1,10}`)

func TestAppendCompactFilePathsParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
	}{
		{"empty", ""},
		{"no_path", "just some words without paths"},
		{"simple_path", "edit internal/hub/universal_compact.go now"},
		{"multi_paths", "a/b/c.go, internal/harness/acp_protocol.go; cmd/bot-hub/main.go"},
		{"double_slash", "foo//bar/baz.go and a/b.txt"},
		{"leading_slash", "/Users/junrong/codespace/bot-hub/internal/hub/turn.go"},
		{"tar_gz", "dist/pebble-linux-arm64.tar.gz"},
		{"long_ext_truncate", "dir/file.abcdefghijklmno rest"},
		{"trailing_dot", "dir/sub/file. next"},
		{"dot_only_file", "dir/.hidden"},
		{"mixed_separators", "path/to/a.b/c_d-e.json5 and x/y.1"},
	}
	for _, tc := range cases {
		want := testRefCompactFilePathRe.FindAllString(tc.in, 16)
		got := appendCompactFilePaths(nil, tc.in, 16, 24)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("case %q: got %v, want %v", tc.name, got, want)
		}
	}
}

func TestTruncateRunesParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		s    string
		max  int
		want string
	}{
		{"", 10, ""},
		{"hello", 10, "hello"},
		{"hello", 5, "hello"},
		{"hello", 4, "hel…"},
		{"hello", 1, "h"},
		{"hello", 0, "hello"},
		{"你好世界", 10, "你好世界"},
		{"你好世界", 4, "你好世界"},
		{"你好世界", 3, "你好…"},
		{"你好世界", 1, "你"},
	}
	for _, tc := range cases {
		if got := truncateRunes(tc.s, tc.max); got != tc.want {
			t.Errorf("truncateRunes(%q, %d) = %q, want %q", tc.s, tc.max, got, tc.want)
		}
	}
}

func BenchmarkTruncateRunes_NoTruncate(b *testing.B) {
	s := strings.Repeat("a", 180)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = truncateRunes(s, 240)
	}
}

func BenchmarkTruncateRunes_TruncateASCII(b *testing.B) {
	s := strings.Repeat("a", 300)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = truncateRunes(s, 240)
	}
}

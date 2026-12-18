package memory

import (
	"strings"
	"testing"
)

func BenchmarkR13_TokenizeUnicode61_ASCII(b *testing.B) {
	text := strings.Repeat("The quick brown fox jumps over the lazy dog in Go_1_27 performance tuning! ", 16)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		toks := tokenizeUnicode61(text)
		if len(toks) == 0 {
			b.Fatal("expected tokens")
		}
	}
}


func TestR13_TokenizeUnicode61AndFastLowerASCIIParity(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"hello_world 123", []string{"hello_world", "123"}},
		{"The Quick Brown Fox Go_1_27!", []string{"the", "quick", "brown", "fox", "go_1_27"}},
		{"Café résumé naïve", []string{"cafe", "resume", "naive"}},
		{"中文测试 FooBar_99", []string{"中文测试", "foobar_99"}},
	}
	for _, tc := range cases {
		got := tokenizeUnicode61(tc.in)
		if len(got) != len(tc.want) {
			t.Fatalf("tokenizeUnicode61(%q) = %v, want %v", tc.in, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("tokenizeUnicode61(%q)[%d] = %q, want %q", tc.in, i, got[i], tc.want[i])
			}
		}
	}
	for _, s := range []string{"", "already-lower_123", "HasUpper", "Mixed_Case/Path", "Café"} {
		if got, want := toLowerFastASCII(s), strings.ToLower(s); got != want {
			t.Fatalf("toLowerFastASCII(%q) = %q, want %q", s, got, want)
		}
	}
}

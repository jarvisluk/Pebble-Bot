package harness

import (
	"encoding/json"
	"testing"
)

func TestJSONEscapeInnerParity27d(t *testing.T) {
	t.Parallel()
	cases := []string{
		"",
		"plain-secret-12345",
		`quote"and\backslash`,
		"html<tag>&amp;value",
		"ctrl\n\r\t\x00\x08\x0c\x1fend",
		"sep\u2028and\u2029end",
		"unicode你好世界🔑",
		"invalid\xffbyte",
	}
	for _, in := range cases {
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("json.Marshal(%q): %v", in, err)
		}
		want := string(raw[1 : len(raw)-1])
		if got := jsonEscapeInner(in); got != want {
			t.Errorf("jsonEscapeInner(%q) = %q, want %q", in, got, want)
		}
	}
}

func BenchmarkJSONEscapeInner_Escaped(b *testing.B) {
	in := `sk-test-token<abc>&"def"\ghi` + "\n"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = jsonEscapeInner(in)
	}
}

func BenchmarkJSONEscapeInner_Plain(b *testing.B) {
	in := "sk-proj-1234567890abcdefghijklmnopqrstuvwxyz"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = jsonEscapeInner(in)
	}
}

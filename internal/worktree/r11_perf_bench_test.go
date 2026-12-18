package worktree

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func BenchmarkR11SanitizeSegment_Clean(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := SanitizeSegment("tsk_01j9abc12345"); got != "tsk_01j9abc12345" {
			b.Fatalf("unexpected %q", got)
		}
	}
}

func BenchmarkR11BuildReadableSlug_LongGoal(b *testing.B) {
	goal := "Refactor Authentication Middleware and Add Zero-Copy Session Validation\n" + strings.Repeat("Detailed acceptance criteria and rollout notes for multi-region deployment. ", 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := BuildReadableSlug(goal, 32); got == "" {
			b.Fatal("empty slug")
		}
	}
}

func BenchmarkR11ParseRawNumstatZ(b *testing.B) {
	var raw bytes.Buffer
	for i := 0; i < 100; i++ {
		p := fmt.Sprintf("internal/pkg%02d/file_%03d.go", i%10, i)
		fmt.Fprintf(&raw, ":100644 100644 %040x %040x M\x00%s\x00", i+1, i+2, p)
	}
	for i := 0; i < 100; i++ {
		p := fmt.Sprintf("internal/pkg%02d/file_%03d.go", i%10, i)
		fmt.Fprintf(&raw, "%d\t%d\t%s\x00", (i%50)+1, i%20, p)
	}
	data := raw.Bytes()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		files, _ := ParseRawNumstatZ(data)
		if len(files) != 100 {
			b.Fatalf("expected 100 files, got %d", len(files))
		}
	}
}

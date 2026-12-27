package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"
)

func BenchmarkPerf20261228aNormalizeAndFingerprint(b *testing.B) {
	title := "  User prefers   concise technical  summaries with citations  "
	text := "#### Summary\n- Always verify benchmarks before and after.\n- Avoid unnecessary allocations in hot loops.\n- Keep cache hit rates untouched across all harnesses."
	tags := []string{"perf", "Benchmark", "Memory", "go"}
	b.ReportAllocs()
	for b.Loop() {
		_, _ = NormalizeScopeWithProject("global", "", "")
		_ = NormalizeKind("preference")
		_ = NormalizeStatus("active")
		_ = NormalizeAuthor("agent")
		_ = NormalizeCoexistence("auto")
		_ = NormalizeTags(tags)
		_ = Slugify(title)
		_ = DeriveTitle("", text)
		_ = Fingerprint("global", "bot-alpha", title, text)
	}
}

func BenchmarkPerf20261228aDedupeTrimmedAndTitleKey(b *testing.B) {
	in := []string{"bot-a", "bot-b", "bot-a", "bot-c", "  bot-d  "}
	title := "  Deploy   Checklist   for Production  "
	b.ReportAllocs()
	for b.Loop() {
		_ = dedupeTrimmed(in, DreamMaxEvidenceEntries)
		_ = candidateTitleKey("bot", "bot-a", title)
	}
}

func BenchmarkPerf20261228aTruncateRunes(b *testing.B) {
	ascii := strings.Repeat("abcdefghij", 12)
	cjk := strings.Repeat("性能优化与基准测试", 15)
	b.ReportAllocs()
	for b.Loop() {
		_ = truncateRunes(ascii, 96)
		_ = truncateRunes(ascii, 64)
		_ = truncateRunes(cjk, 96)
		_ = truncateRunes(cjk, 32)
	}
}

func TestPerf20261228aMemoryEquivalence(t *testing.T) {
	refFingerprint := func(scope, botID, title, text string) string {
		norm := normalizeForFingerprint(title + " " + text)
		h := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(scope)) + "|" + strings.TrimSpace(botID) + "|" + norm))
		return hex.EncodeToString(h[:16])
	}
	fpCases := [][4]string{
		{"GLOBAL", " bot-1 ", "Hello World!", "Body text 123"},
		{"", "", "", "  only body  "},
		{"bot", "a", "   ", "   "},
		{"project", "p1", "中文标题 测试", "第二行 内容!@#ABC"},
		{"global", "b2", strings.Repeat("long-word ", 40), strings.Repeat("内容片段 ", 40)},
	}
	for _, tc := range fpCases {
		got := Fingerprint(tc[0], tc[1], tc[2], tc[3])
		want := refFingerprint(tc[0], tc[1], tc[2], tc[3])
		if got != want {
			t.Fatalf("Fingerprint(%q,%q,%q,%q) = %q, want %q", tc[0], tc[1], tc[2], tc[3], got, want)
		}
	}

	if got := NormalizeTags([]string{"#Foo", " foo ", "Bar", "", "#BAR", "baz"}); !reflect.DeepEqual(got, []string{"Foo", "Bar", "baz"}) {
		t.Fatalf("NormalizeTags mismatch: %v", got)
	}
	if got := NormalizeTags([]string{"#  ", ""}); got != nil {
		t.Fatalf("NormalizeTags empty mismatch: %v", got)
	}

	if got := dedupeTrimmed([]string{" a ", "b", "a", "", "c"}, 2); !reflect.DeepEqual(got, []string{"b", "c"}) {
		t.Fatalf("dedupeTrimmed mismatch: %v", got)
	}
	if got := candidateTitleKey(" BOT ", " Bot-A ", "  Deploy   Checklist  "); got != "bot|bot-a|deploy checklist" {
		t.Fatalf("candidateTitleKey mismatch: %q", got)
	}
	if got := candidateTitleKey("bot", "a", "short"); got != "" {
		t.Fatalf("candidateTitleKey short mismatch: %q", got)
	}

	if got := Slugify("  Hello, World!! 2026  "); got != "hello-world-2026" {
		t.Fatalf("Slugify mismatch: %q", got)
	}
	if got := DeriveTitle("", "\n\n###  First   Line\tHere \nSecond"); got != "First Line Here" {
		t.Fatalf("DeriveTitle mismatch: %q", got)
	}
	if got := truncateRunes("abcdef", 4); got != "abc..." {
		t.Fatalf("truncateRunes ascii mismatch: %q", got)
	}
	if got := truncateRunes("性能优化与基准测试", 5); got != "性能优化..." {
		t.Fatalf("truncateRunes cjk mismatch: %q", got)
	}
	if got := truncateRunes("ab", 1); got != "a" {
		t.Fatalf("truncateRunes max=1 mismatch: %q", got)
	}
}

package hub

import (
	"bot-hub/internal/state"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func BenchmarkPerf20261228f_RecordProgressNoPersist(b *testing.B) {
	run := &activeTaskRun{}
	base := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	run.recordProgress(base, "read_file", defaultTaskProgressPersistInterval)
	now := base.Add(time.Second)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		run.recordProgress(now, "", defaultTaskProgressPersistInterval)
	}
}

func BenchmarkPerf20261228f_RecordProgressPersist(b *testing.B) {
	run := &activeTaskRun{}
	base := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	run.recordProgress(base, "read_file", defaultTaskProgressPersistInterval)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now := base.Add(time.Duration(i+1) * defaultTaskProgressPersistInterval)
		_, _, _, _, _, _, _, _ = run.recordProgress(now, "bash", defaultTaskProgressPersistInterval)
	}
}

func BenchmarkPerf20261228f_ClassifyTaskRecoveryRisk(b *testing.B) {
	task := state.BotTask{
		Title:  "Investigate API latency",
		Prompt: "Please inspect the repository, run benchmarks, and summarize the findings without modifying production.",
		Tools:  []string{"read_file", "grep", "bash", "write_file"},
	}
	extra := []string{"bash", "git_status", "go_test"}
	partial := "Running unit tests and checking allocation profiles."

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = classifyTaskRecoveryRisk(task, extra, partial)
	}
}

func BenchmarkPerf20261228f_StripMatchingOuterQuotes(b *testing.B) {
	inputs := []string{
		"Continue with option A",
		`"Continue with option A"`,
		"\u300c继续执行方案 A\u300d",
		"检查一下测试结果",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = stripMatchingOuterQuotes(inputs[i&3])
	}
}

func BenchmarkPerf20261228f_CollapseWhitespace(b *testing.B) {
	inputs := []string{
		"Continue with option A",
		"Please run go test -race on internal/hub and report back",
		"  too   many\t\tspaces\n\nhere  ",
		"继续执行当前分支的单元测试并汇报结果",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = collapseWhitespace(inputs[i&3])
	}
}

func TestPerf20261228f_ContainsWordOrPhraseUTF8Boundary(t *testing.T) {
	// U+4E35 ('丵') encodes to E4 B8 B5 in UTF-8. Trailing byte 0xB5 is 'µ' in Latin-1,
	// where unicode.IsLetter(rune(0xB5)) == true. Proper UTF-8 decoding must treat it
	// as a non-ASCII boundary or letter accurately without corrupting continuation bytes.
	if !containsWordOrPhrase("请丵deploy to production", "deploy to production") {
		t.Fatalf("expected UTF-8 continuation byte 0xB5 before ASCII phrase not to break match")
	}
	if containsWordOrPhrase("mydeploy to production", "deploy to production") {
		t.Fatalf("expected ASCII letter before phrase to fail word boundary check")
	}
	if containsWordOrPhrase("minute", "mint") {
		t.Fatalf("expected substring inside ASCII word not to match")
	}
}

func TestPerf20261228f_InFlightProgressTrackerUTF8Truncation(t *testing.T) {
	p := newInFlightProgressTracker(nil, "run-utf8")
	// Build a string > 12000 bytes containing multi-byte CJK runes so len-8000 lands mid-rune.
	chunk := strings.Repeat("中", 4100) // 12300 bytes (3 bytes each)
	p.onText("a" + chunk)              // 12301 bytes -> 12301 - 8000 = 4301, lands inside a 3-byte rune
	_, got, _ := p.snapshotLocked()
	if !utf8.ValidString(got) {
		t.Fatalf("inFlightProgressTracker.onText produced invalid UTF-8 after truncation (len=%d, firstBytes=%x)", len(got), got[:min(8, len(got))])
	}
}

func TestPerf20261228f_ComposerPredictionHelpers(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"Continue with option A", "Continue with option A"},
		{`"Continue with option A"`, "Continue with option A"},
		{"\u300c继续\u300d", "继续"},
		{"\u300e方案B\u300f", "方案B"},
		{"\u201cquoted\u201d", "quoted"},
		{"\u2018single\u2019", "single"},
		{"'single'", "single"},
		{"`code`", "code"},
		{`"mismatched'`, `"mismatched'`},
		{"a", "a"},
	}
	for _, tc := range cases {
		if got := stripMatchingOuterQuotes(tc.in); got != tc.want {
			t.Fatalf("stripMatchingOuterQuotes(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	wsCases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   \t\n  ", ""},
		{"clean single line", "clean single line"},
		{"  leading", "leading"},
		{"trailing  ", "trailing"},
		{"two  spaces", "two spaces"},
		{"line1\nline2\tline3", "line1 line2 line3"},
		{"中文\u00a0空格", "中文 空格"},
		{"继续执行当前分支的单元测试", "继续执行当前分支的单元测试"},
	}
	for _, tc := range wsCases {
		if got := collapseWhitespace(tc.in); got != tc.want {
			t.Fatalf("collapseWhitespace(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

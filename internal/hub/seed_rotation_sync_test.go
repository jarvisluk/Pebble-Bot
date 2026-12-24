package hub

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"bot-hub/internal/state"
)

func TestFormatSeedMessageLineCompactsToolsAndCapsSuffix(t *testing.T) {
	t.Parallel()

	hugeCmd := "run_command: python3 - <<'EOF'\n" + strings.Repeat("print('line of output')\n", 120) + "EOF"
	tools := []string{
		hugeCmd,
		hugeCmd, // duplicate after truncation/collapse must be deduped
		"read_file   /tmp/a.go",
		"read_file /tmp/a.go", // duplicate after whitespace collapse
		"edit_file /tmp/b.go",
		"batch_search pattern=foo bar baz",
		"apply_edits internal/hub/turn.go",
		"go test ./internal/hub/...",
		"git status --short",
	}
	msg := state.ChatMessage{
		ID:        "m1",
		Role:      "assistant",
		Text:      "Done.",
		Tools:     tools,
		CreatedAt: "2026-12-24T04:00:00Z",
	}
	line := formatSeedMessageLine(msg)
	if strings.Contains(line, "\n") {
		t.Fatalf("expected single-line tools suffix with no newlines, got:\n%s", line)
	}
	if !strings.Contains(line, "[tools: ") {
		t.Fatalf("expected [tools: ...] suffix, got: %s", line)
	}
	start := strings.Index(line, "[tools: ") + len("[tools: ")
	end := strings.Index(line[start:], "]")
	if end < 0 {
		t.Fatalf("missing closing bracket in tools suffix: %s", line)
	}
	summary := line[start : start+end]
	if n := utf8.RuneCountInString(summary); n > seedToolsMaxRunes {
		t.Fatalf("tools summary exceeded max %d runes: got %d (%q)", seedToolsMaxRunes, n, summary)
	}
	if !strings.Contains(summary, ", +") {
		t.Fatalf("expected truncation indicator ', +N' in summary, got: %q", summary)
	}
	if strings.Count(summary, "read_file /tmp/a.go") != 1 {
		t.Fatalf("expected deduplicated read_file label, got: %q", summary)
	}

	// Verify sibling formatter formatOmittedHandoffCatalog also compacts m.Tools.
	cat := formatOmittedHandoffCatalog("ses_1", 1, []state.ChatMessage{msg}, []string{"m1"}, 1200)
	if strings.Contains(cat, "print('line of output')\n") {
		t.Fatalf("expected formatOmittedHandoffCatalog to compact multiline tool payloads, got:\n%s", cat)
	}
	if strings.Count(cat, "read_file /tmp/a.go") != 1 {
		t.Fatalf("expected deduplicated read_file label in catalog, got:\n%s", cat)
	}
}

func TestFormatCompactToolSummarySingleLongEntry(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 500)
	got := formatCompactToolSummary([]string{long, "  \n\t  "})
	if n := utf8.RuneCountInString(got); n != seedToolLabelMaxRunes {
		t.Fatalf("single long label rune count = %d, want %d (%q)", n, seedToolLabelMaxRunes, got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected ellipsis suffix on truncated label, got %q", got)
	}
}

func TestFormatCompactToolSummaryExactFitNoPlus(t *testing.T) {
	t.Parallel()
	got := formatCompactToolSummary([]string{"Read", "Edit", "Bash"})
	if got != "Read, Edit, Bash" {
		t.Fatalf("got %q, want %q", got, "Read, Edit, Bash")
	}
}

func TestFormatCompactToolSummaryManyLabelsShowsRemainder(t *testing.T) {
	t.Parallel()
	var many []string
	for i := 0; i < 20; i++ {
		many = append(many, fmt.Sprintf("tool_entry_number_%02d", i))
	}
	got := formatCompactToolSummary(many)
	if n := utf8.RuneCountInString(got); n > seedToolsMaxRunes {
		t.Fatalf("summary rune count %d exceeds %d: %q", n, seedToolsMaxRunes, got)
	}
	if !strings.Contains(got, ", +") {
		t.Fatalf("expected remainder marker ', +N' in %q", got)
	}
}

func TestEstimateTextTokensCJKWeighting(t *testing.T) {
	t.Parallel()
	cjk := strings.Repeat("中文", 50) // 100 CJK runes
	got := estimateTextTokens(cjk)
	if got != 80 {
		t.Fatalf("estimateTextTokens(100 CJK runes) = %d, want 80 (0.8 tok/char)", got)
	}
	ascii := strings.Repeat("a", 360)
	if gotASCII := estimateTextTokens(ascii); gotASCII != 100 {
		t.Fatalf("estimateTextTokens(360 ASCII chars) = %d, want 100 (1/3.6 tok/char)", gotASCII)
	}
}

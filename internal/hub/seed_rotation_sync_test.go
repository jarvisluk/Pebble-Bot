package hub

import (
	"fmt"
	"strings"
	"testing"
	"time"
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

func TestIsInternalWorkspaceNoisePath(t *testing.T) {
	t.Parallel()
	noise := []string{
		".agents/rules/pebble.md",
		".pebble/context.json",
		"memory/daily/2026-12-24.md",
		"state/hub.db",
		"foo/__pycache__/bar.cpython-312.pyc",
		"nested/cache.pyc",
		".DS_Store",
		"sub/.DS_Store",
	}
	for _, p := range noise {
		if !isInternalWorkspaceNoisePath(p) {
			t.Fatalf("expected %q to be filtered as internal workspace noise", p)
		}
	}
	real := []string{
		"internal/hub/turn.go",
		"README.md",
		"notes/2026-summary.md",
		"src/main.py",
	}
	for _, p := range real {
		if isInternalWorkspaceNoisePath(p) {
			t.Fatalf("expected real project file %q NOT to be filtered", p)
		}
	}
}

func TestHarnessColdStartTokensAgySlimmed(t *testing.T) {
	t.Parallel()
	if got := harnessColdStartTokens("agy"); got != 10000 {
		t.Fatalf("harnessColdStartTokens(\"agy\") = %d, want 10000", got)
	}
}

func TestBuildCrashRecoveryPromptCompactsLongTools(t *testing.T) {
	t.Parallel()
	huge := "run_command: python3 - <<'EOF'\n" + strings.Repeat("print('x')\n", 100) + "EOF"
	out := buildCrashRecoveryPrompt("Finish task", []string{huge, huge, "read_file /tmp/a.go"}, "")
	if strings.Contains(out, "print('x')\n") {
		t.Fatalf("expected crash recovery prompt to compact multiline tool payloads, got:\n%s", out)
	}
	if strings.Count(out, "read_file /tmp/a.go") != 1 {
		t.Fatalf("expected compact tool summary in crash recovery prompt, got:\n%s", out)
	}
}

func TestDividerTimestampBeforeUserFixedWidthUTC(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(t.TempDir() + "/pebble.db"))(t)
	defer store.Close()

	u, err := store.AppendMessage(state.ChatMessage{
		BotID: "b1", SessionID: "s2", Turn: 1, Role: "user", From: "user",
		Text: "hello", CreatedAt: "2026-12-24T04:00:00.5Z",
	})
	if err != nil {
		t.Fatalf("append user: %v", err)
	}
	fallback, err := time.Parse(time.RFC3339Nano, "2026-12-24T04:00:05Z")
	if err != nil {
		t.Fatalf("parse fallback: %v", err)
	}
	got := dividerTimestampBeforeUser(store, u.ID, fallback)
	if want := "2026-12-24T04:00:00.499000000Z"; got != want {
		t.Fatalf("dividerTimestampBeforeUser = %q, want %q", got, want)
	}
	if got >= state.NormalizeTimestampUTC(u.CreatedAt) {
		t.Fatalf("expected divider timestamp %q < user timestamp %q", got, state.NormalizeTimestampUTC(u.CreatedAt))
	}
}

func TestRoutineContextTruncationInSeedAndReceipts(t *testing.T) {
	t.Parallel()

	shortBody := "All checks green.\nNo action needed."
	longByLines := strings.Join([]string{"Line 1", "Line 2", "Line 3", "Line 4", "Line 5", "Line 6", "Line 7", "Line 8"}, "\n")
	longByRunes := strings.Repeat("a", 450)

	// Short routine message passes verbatim in both seed and receipt prefix.
	shortSeed := formatSeedMessageLine(state.ChatMessage{Role: "assistant", From: "routine:daily", Text: shortBody})
	if !strings.Contains(shortSeed, shortBody) || strings.Contains(shortSeed, routineContextTruncatedNote) {
		t.Fatalf("expected short routine seed verbatim, got:\n%s", shortSeed)
	}
	shortReceipt := formatRoutineReceiptsPrefix([]state.RoutineRun{{RoutineName: "daily", Output: shortBody, FinishedAt: "2026-12-24T04:00:00Z"}})
	if !strings.Contains(shortReceipt, shortBody) || strings.Contains(shortReceipt, routineContextTruncatedNote) {
		t.Fatalf("expected short routine receipt verbatim, got:\n%s", shortReceipt)
	}

	// Long routine message by line count truncates cleanly with note.
	lineSeed := formatSeedMessageLine(state.ChatMessage{Role: "assistant", From: "routine:daily", Text: longByLines})
	if strings.Contains(lineSeed, "Line 7") || !strings.Contains(lineSeed, routineContextTruncatedNote) {
		t.Fatalf("expected line-truncated routine seed, got:\n%s", lineSeed)
	}
	lineReceipt := formatRoutineReceiptsPrefix([]state.RoutineRun{{RoutineName: "daily", Output: longByLines, FinishedAt: "2026-12-24T04:00:00Z"}})
	if strings.Contains(lineReceipt, "Line 7") || !strings.Contains(lineReceipt, routineContextTruncatedNote) {
		t.Fatalf("expected line-truncated routine receipt, got:\n%s", lineReceipt)
	}

	// Long routine message by rune count truncates cleanly with note.
	runeSeed := formatSeedMessageLine(state.ChatMessage{Role: "assistant", From: "routine:daily", Text: longByRunes})
	if strings.Contains(runeSeed, strings.Repeat("a", 350)) || !strings.Contains(runeSeed, routineContextTruncatedNote) {
		t.Fatalf("expected rune-truncated routine seed, got:\n%s", runeSeed)
	}
	runeReceipt := formatRoutineReceiptsPrefix([]state.RoutineRun{{RoutineName: "daily", Output: longByRunes, FinishedAt: "2026-12-24T04:00:00Z"}})
	if strings.Contains(runeReceipt, strings.Repeat("a", 350)) || !strings.Contains(runeReceipt, routineContextTruncatedNote) {
		t.Fatalf("expected rune-truncated routine receipt, got:\n%s", runeReceipt)
	}

	// Regular non-routine assistant message is unaffected by the 6-line routine cap.
	normalSeed := formatSeedMessageLine(state.ChatMessage{Role: "assistant", From: "bot:coder", Text: longByLines})
	if !strings.Contains(normalSeed, "Line 8") || strings.Contains(normalSeed, routineContextTruncatedNote) {
		t.Fatalf("expected normal assistant seed unaffected by routine cap, got:\n%s", normalSeed)
	}
}


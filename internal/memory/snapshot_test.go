package memory

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSnapshotBudgetNormalization_NoTailTruncation(t *testing.T) {
	t.Parallel()
	ms, _, wsDir := newFileBackedTestStore(t, Config{})
	ctx := context.Background()
	fixedNow := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	ms.clock = func() time.Time { return fixedNow }

	// Populate all 5 snapshot sections with large content to stress budget allocation.
	longBody := func(tag string, n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString("- " + tag + " line entry padding for budget overflow testing.\n")
		}
		return b.String()
	}

	userPath := filepath.Join(wsDir, "_shared", "USER.md")
	tbMust(t, os.MkdirAll(filepath.Dir(userPath), 0o755))
	tbMust(t, os.WriteFile(userPath, []byte(longBody("USER_PROFILE", 80)), 0o644))

	_, err := ms.WriteIndex(ctx, ScopeGlobal, "", "# Global\n"+longBody("GLOBAL_MEM", 80))
	tbMust(t, err)
	_, err = ms.WriteIndexFor(ctx, ScopeProject, "", "pebble", "# Project\n"+longBody("PROJECT_MEM", 80))
	tbMust(t, err)
	_, err = ms.WriteIndex(ctx, ScopeBot, "alpha", "# Bot\n"+longBody("BOT_MEM", 80))
	tbMust(t, err)

	dailyPath := filepath.Join(wsDir, "alpha", "memory", "daily", "2026-12-24.md")
	tbMust(t, AtomicWriteFile(dailyPath, []byte("# Daily Log 2026-12-24\n\n## DAILY_TAIL_HEADING_SENTINEL\nDetails.\n"), 0o644))
	tbMust(t, os.Chtimes(dailyPath, fixedNow, fixedNow))

	for _, maxChars := range []int{2000, 4000, 8000} {
		// Verify normalized allocations never exceed bodyBudget.
		g, p, b, d := allocateSnapshotBudgets(maxChars, true)
		if sum := g + p + b + d; sum > maxChars {
			t.Fatalf("with project maxChars=%d: budget sum %d > %d", maxChars, sum, maxChars)
		}
		g2, p2, b2, d2 := allocateSnapshotBudgets(maxChars, false)
		if p2 != 0 {
			t.Fatalf("without project expected projectBudget=0, got %d", p2)
		}
		if sum := g2 + p2 + b2 + d2; sum > maxChars {
			t.Fatalf("without project maxChars=%d: budget sum %d > %d", maxChars, sum, maxChars)
		}

		snap, err := ms.BuildSnapshot(ctx, SnapshotOpts{
			BotID:     "alpha",
			ProjectID: "pebble",
			MaxChars:  maxChars,
			Now:       fixedNow,
		})
		tbMust(t, err)
		if len([]rune(snap)) > maxChars {
			t.Fatalf("maxChars=%d: snapshot len %d exceeds maxChars", maxChars, len([]rune(snap)))
		}
		if strings.Contains(snap, "## User Profile") {
			t.Fatalf("maxChars=%d: snapshot must not inject or truncate _shared/USER.md:\n%s", maxChars, snap)
		}
		for _, want := range []string{
			"## Global Memory",
			"## Project Memory (pebble)",
			"## Bot Memory (alpha)",
			"## Recent Daily Logs (48h)",
			"DAILY_TAIL_HEADING_SENTINEL",
		} {
			if !strings.Contains(snap, want) {
				t.Fatalf("maxChars=%d: snapshot missing %q:\n%s", maxChars, want, snap)
			}
		}
	}
}

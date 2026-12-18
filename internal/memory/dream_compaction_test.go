package memory

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestBuildDreamPromptCompactionBlocksAndCursor(t *testing.T) {
	t.Parallel()

	withoutBlocks := BuildDreamPrompt(DreamPromptInput{
		Scope: ScopeBot,
		BotID: "dev",
	})
	if strings.Contains(withoutBlocks, "## Compaction Blocks (Session Milestones)") {
		t.Fatalf("expected compaction blocks section to be omitted when empty:\n%s", withoutBlocks)
	}

	withBlocks := BuildDreamPrompt(DreamPromptInput{
		Scope: ScopeBot,
		BotID: "dev",
		CompactionBlocks: []DreamCompactionBlock{
			{
				ID:        "cmp_alpha01",
				SessionID: "ses_101",
				Tier:      1,
				Topic:     "SQLite WAL tuning",
				Summary:   "Switched journal mode to WAL and standardized busy_timeout to 5000ms.",
				KeyFiles:  []string{"internal/state/db.go"},
				OpenTasks: []string{"Monitor lock contention under load"},
				CreatedAt: "2026-12-18T02:00:00.000000000Z",
			},
		},
	})
	for _, want := range []string{
		"## Compaction Blocks (Session Milestones)",
		"durable decisions, architecture facts, preferences, and resolved open questions",
		"[2026-12-18T02:00:00.000000000Z] (T1 cmp_alpha01 session=ses_101) SQLite WAL tuning",
		"Summary: Switched journal mode to WAL and standardized busy_timeout to 5000ms.",
		"Key files: internal/state/db.go",
		"Open tasks: Monitor lock contention under load",
	} {
		if !strings.Contains(withBlocks, want) {
			t.Fatalf("BuildDreamPrompt missing %q:\n%s", want, withBlocks)
		}
	}

	ms, _, _ := newTestStore(t, Config{})
	now := time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	wantCur := DreamCursor{
		LastRunAt:             now.Format(time.RFC3339),
		LastMessageRowID:      7,
		LastDailyDate:         "2026-12-18",
		LastCompactionBlockAt: "2026-12-18T02:00:00.000000000Z",
		RunCount:              2,
	}
	raw, err := json.Marshal(wantCur)
	if err != nil {
		t.Fatalf("json.Marshal(DreamCursor): %v", err)
	}
	if !strings.Contains(string(raw), `"lastCompactionBlockAt":"2026-12-18T02:00:00.000000000Z"`) {
		t.Fatalf("unexpected DreamCursor JSON: %s", string(raw))
	}
	tbMustf(t, ms.SetDreamCursor(ScopeBot, "dev", wantCur), "SetDreamCursor failed: %v")
	gotCur := ms.GetDreamCursor(ScopeBot, "dev")
	if gotCur != wantCur {
		t.Fatalf("DreamCursor mismatch: got %+v want %+v", gotCur, wantCur)
	}
}

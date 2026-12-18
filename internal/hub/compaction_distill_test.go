package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"context"
	"strings"
	"testing"
	"time"
)

func TestRunMemoryDreamDistillsCompactionBlocksBelowMinMessages(t *testing.T) {
	capH := &memoryCaptureHarness{
		dreamOut: `{"summary":"distilled compaction milestone","operations":[{"action":"ADD","kind":"decision","title":"Use WAL mode","text":"Keep SQLite in WAL mode with 5s busy_timeout."}]}`,
	}
	h, _ := newMemoryTestHub(t, capH, []config.BotConfig{
		{ID: "a", Name: "A", Harness: "memcap"},
		{ID: "b", Name: "B", Harness: "memcap"},
	})
	minMsgs := 10
	tbMust(t, h.SetMemoryConfig(MemoryConfigPatch{
		Dream: &MemoryDreamConfigPatch{MinNewMessages: &minMsgs},
	}))

	// No messages and no compaction blocks: non-forced dream must skip.
	resSkip0, err := h.RunMemoryDream(context.Background(), "a", false)
	tbFailIf(t, err != nil || len(resSkip0) != 1 || !resSkip0[0].Skipped, "expected initial dream to skip, got %+v err=%v", resSkip0, err)

	base := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	blk1, err := h.store.CreateCompactionBlock(state.CompactionBlock{
		ID:        "cmp_distill1",
		BotID:     "a",
		SessionID: "ses_a_1",
		Tier:      1,
		Topic:     "SQLite concurrency design",
		Summary:   "Decided to enable WAL mode and keep busy_timeout at 5000ms.",
		KeyFiles:  []string{"internal/state/db.go"},
		OpenTasks: []string{"Verify race tests under parallel load"},
		CreatedAt: base.Format(time.RFC3339Nano),
	})
	tbMust(t, err)
	blk2, err := h.store.CreateCompactionBlock(state.CompactionBlock{
		ID:        "cmp_distill2",
		BotID:     "a",
		SessionID: "ses_a_2",
		Tier:      2,
		Topic:     "Compaction distillation milestone",
		Summary:   "Resolved open question: reuse RunMemoryDream instead of adding a duplicate scheduler.",
		CreatedAt: base.Add(10 * time.Minute).Format(time.RFC3339Nano),
	})
	tbMust(t, err)
	_, err = h.store.CreateCompactionBlock(state.CompactionBlock{
		ID:        "cmp_otherbot",
		BotID:     "b",
		SessionID: "ses_b_1",
		Tier:      1,
		Topic:     "Other bot private topic",
		Summary:   "Must not appear in bot a dream prompt.",
		CreatedAt: base.Add(5 * time.Minute).Format(time.RFC3339Nano),
	})
	tbMust(t, err)

	// Zero raw messages (< minNew=10), but 2 undistilled compaction blocks exist -> dream must trigger.
	resRun1, err := h.RunMemoryDream(context.Background(), "a", false)
	tbFailIf(t, err != nil || len(resRun1) != 1 || resRun1[0].Skipped || resRun1[0].Error != "" || resRun1[0].Applied == nil || resRun1[0].Applied.Added != 1, "expected dream to distill compaction blocks below minNew, got %+v err=%v", resRun1, err)

	capH.mu.Lock()
	var firstPrompt string
	for _, c := range capH.calls {
		if c.Ephemeral && strings.Contains(c.Prompt, "Dream memory consolidation engine") {
			firstPrompt = c.Prompt
		}
	}
	capH.mu.Unlock()
	for _, want := range []string{
		"## Compaction Blocks (Session Milestones)",
		blk1.Topic,
		blk1.Summary,
		blk2.Topic,
		blk2.Summary,
	} {
		tbFailIf(t, !strings.Contains(firstPrompt, want), "first dream prompt missing %q:\n%s", want, firstPrompt)
	}
	tbFailIf(t, strings.Contains(firstPrompt, "Other bot private topic"), "bot b compaction block leaked into bot a dream prompt:\n%s", firstPrompt)

	cur1 := h.memory.GetDreamCursor(memory.ScopeBot, "a")
	tbFailIf(t, cur1.LastCompactionBlockAt != blk2.CreatedAt, "expected LastCompactionBlockAt=%q, got %q", blk2.CreatedAt, cur1.LastCompactionBlockAt)

	// Immediate second run with no new blocks or messages must skip (idempotent cursor).
	resSkip1, err := h.RunMemoryDream(context.Background(), "a", false)
	tbFailIf(t, err != nil || len(resSkip1) != 1 || !resSkip1[0].Skipped, "expected second dream run to skip after cursor advanced, got %+v err=%v", resSkip1, err)

	// Adding a newer compaction block triggers distillation again with only the new block.
	capH.mu.Lock()
	capH.dreamOut = `{"summary":"distilled follow-up block","operations":[{"action":"NOOP"}]}`
	callsBeforeRun2 := len(capH.calls)
	capH.mu.Unlock()

	blk3, err := h.store.CreateCompactionBlock(state.CompactionBlock{
		ID:        "cmp_distill3",
		BotID:     "a",
		SessionID: "ses_a_3",
		Tier:      1,
		Topic:     "Cursor follow-up milestone",
		Summary:   "Confirmed idempotent distillation advances cursor cleanly.",
		CreatedAt: base.Add(20 * time.Minute).Format(time.RFC3339Nano),
	})
	tbMust(t, err)

	resRun2, err := h.RunMemoryDream(context.Background(), "a", false)
	tbFailIf(t, err != nil || len(resRun2) != 1 || resRun2[0].Skipped || resRun2[0].Error != "", "expected dream to trigger on new compaction block, got %+v err=%v", resRun2, err)

	capH.mu.Lock()
	var secondPrompt string
	for _, c := range capH.calls[callsBeforeRun2:] {
		if c.Ephemeral && strings.Contains(c.Prompt, "Dream memory consolidation engine") {
			secondPrompt = c.Prompt
		}
	}
	capH.mu.Unlock()
	tbFailIf(t, !strings.Contains(secondPrompt, blk3.Topic), "second dream prompt missing new block %q:\n%s", blk3.Topic, secondPrompt)
	tbFailIf(t, strings.Contains(secondPrompt, blk1.Topic) || strings.Contains(secondPrompt, blk2.Topic), "second dream prompt should not re-include already distilled blocks:\n%s", secondPrompt)

	cur2 := h.memory.GetDreamCursor(memory.ScopeBot, "a")
	tbFailIf(t, cur2.LastCompactionBlockAt != blk3.CreatedAt, "expected LastCompactionBlockAt=%q, got %q", blk3.CreatedAt, cur2.LastCompactionBlockAt)
}

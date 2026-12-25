package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPromptCachePrefixStability_WarmTurns(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	agentsPath := filepath.Join(ws, "AGENTS.md")
	if err := os.WriteFile(agentsPath, []byte("# Rules v1\nFollow repo conventions.\n"), 0o600); err != nil {
		t.Fatalf("write AGENTS.md v1: %v", err)
	}

	fh := newWakeupTestHarness()
	h, store := newWakeupTestHub(t, fh,
		config.BotConfig{
			ID:        "cachebot",
			Name:      "CacheBot",
			Harness:   fh.Kind(),
			Workspace: ws,
		},
	)

	// Turn 1: initial turn establishes injected_agents_digest and emits ContextReceipt.
	if _, err := h.HandleInput(context.Background(), "cachebot", "hello turn 1", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	sess, ok := store.Get("cachebot")
	if !ok || sess.ID == "" {
		t.Fatalf("expected active session after turn 1")
	}
	receipts1, err := h.ListBotContextReceipts("cachebot", sess.ID, 10)
	if err != nil || len(receipts1) == 0 {
		t.Fatalf("expected ContextReceipt after turn 1, got len=%d err=%v", len(receipts1), err)
	}
	prefix1 := receipts1[0].PrefixHash
	if prefix1 == "" {
		t.Fatalf("expected non-empty prefixHash on turn 1 receipt")
	}

	// Turn 2: warm turn with identical workspace rules keeps identical static prefixHash.
	if _, err := h.HandleInput(context.Background(), "cachebot", "hello turn 2", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	receipts2, err := h.ListBotContextReceipts("cachebot", sess.ID, 10)
	if err != nil || len(receipts2) < 2 {
		t.Fatalf("expected 2 ContextReceipts after turn 2, got len=%d err=%v", len(receipts2), err)
	}
	if receipts2[0].PrefixHash != prefix1 {
		t.Fatalf("static prefix hash drifted on warm turn 2: got %q, want %q", receipts2[0].PrefixHash, prefix1)
	}

	// Mutate AGENTS.md before turn 3: static prefix hash must remain invariant,
	// and delta notice must be emitted in the volatile tail.
	if err := os.WriteFile(agentsPath, []byte("# Rules v2\nStrict new rule added.\n"), 0o600); err != nil {
		t.Fatalf("write AGENTS.md v2: %v", err)
	}
	if _, err := h.HandleInput(context.Background(), "cachebot", "hello turn 3", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("turn 3 failed: %v", err)
	}
	receipts3, err := h.ListBotContextReceipts("cachebot", sess.ID, 10)
	if err != nil || len(receipts3) < 3 {
		t.Fatalf("expected 3 ContextReceipts after turn 3, got len=%d err=%v", len(receipts3), err)
	}
	if receipts3[0].PrefixHash != prefix1 {
		t.Fatalf("static prefix hash changed after AGENTS.md edit: got %q, want %q", receipts3[0].PrefixHash, prefix1)
	}
	fh.mu.Lock()
	prompts := append([]string(nil), fh.prompts["cachebot"]...)
	fh.mu.Unlock()
	if len(prompts) < 3 {
		t.Fatalf("expected 3 captured prompts, got %d", len(prompts))
	}
	if !strings.Contains(prompts[2], "[Workspace rules updated: re-read changed AGENTS.md/CLAUDE.md before editing]") {
		t.Fatalf("expected volatile-tail workspace rules updated notice on turn 3, got prompt:\n%s", prompts[2])
	}

	// Verify ContextReceipt ring buffer and /clear creates zero-handoff cleared status.
	for i := 0; i < 60; i++ {
		_ = store.InsertContextReceipt(state.ContextReceipt{
			OwnerKind:   "session",
			OwnerID:     sess.ID,
			BotID:       "cachebot",
			SessionID:   sess.ID,
			Turn:        100 + i,
			Harness:     fh.Kind(),
			ReceiptJSON: "{}",
		})
	}
	capped, err := h.ListBotContextReceipts("cachebot", sess.ID, 100)
	if err != nil {
		t.Fatalf("ListBotContextReceipts: %v", err)
	}
	if len(capped) != 50 {
		t.Fatalf("expected ring buffer cap of 50 receipts, got %d", len(capped))
	}

	// Verify /clear archives active session with status='cleared' and zero handoff.
	clearRes, err := h.HandleInput(context.Background(), "cachebot", "/clear", SendOptions{Source: "web"})
	if err != nil {
		t.Fatalf("/clear failed: %v", err)
	}
	if !strings.Contains(clearRes.Text, "Session cleared") {
		t.Fatalf("unexpected /clear response: %q", clearRes.Text)
	}
	archived, ok := store.LatestArchivedSession("cachebot")
	if !ok || archived.Status != "cleared" || archived.HandoffNote != "" {
		t.Fatalf("expected archived cleared session with empty handoff, got ok=%v status=%q handoff=%q", ok, archived.Status, archived.HandoffNote)
	}
}

func TestOpenCodeTurn1DoctrineAlwaysIncluded(t *testing.T) {
	t.Parallel()
	fh := newWakeupTestHarness()
	h, _ := newWakeupTestHub(t, fh,
		config.BotConfig{
			ID:      "ocbot",
			Name:    "OpenCodeBot",
			Harness: "opencode",
		},
	)
	h.registry.Register(harnessAlias{base: fh, kind: "opencode"})
	h.lanesMu.RLock()
	lane := h.lanes["ocbot"]
	h.lanesMu.RUnlock()
	if lane == nil {
		t.Fatalf("expected ocbot lane")
	}
	prompt := h.buildTurnPromptForSessionWithMetrics(
		context.Background(),
		lane.bot,
		"first message",
		true,
		"",
		"",
		nil,
		nil,
		"",
		nil,
	)
	if !strings.Contains(prompt, pebbleCompactionSystemDoctrine) {
		t.Fatalf("expected OpenCode turn-1 prompt to always contain pebbleCompactionSystemDoctrine even with 0 compaction blocks")
	}
}

type harnessAlias struct {
	base harness.Harness
	kind string
}

func (a harnessAlias) Kind() string                             { return a.kind }
func (a harnessAlias) Label() string                            { return a.kind }
func (a harnessAlias) Models(ctx context.Context) ([]string, error) { return a.base.Models(ctx) }
func (a harnessAlias) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return a.base.RunTurn(ctx, opts)
}
func (a harnessAlias) Close() {}

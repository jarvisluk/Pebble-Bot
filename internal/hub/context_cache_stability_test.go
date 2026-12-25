package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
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

func TestSessionContextReceipt_DistinctPrefixAndEnrichedFields(t *testing.T) {
	t.Parallel()
	wsAlpha := t.TempDir()
	wsBeta := t.TempDir()
	if err := os.WriteFile(filepath.Join(wsAlpha, "AGENTS.md"), []byte("# Alpha Rules\nUse Go idioms.\n"), 0o600); err != nil {
		t.Fatalf("write alpha AGENTS.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsBeta, "AGENTS.md"), []byte("# Beta Rules\nUse TypeScript strict mode.\n"), 0o600); err != nil {
		t.Fatalf("write beta AGENTS.md: %v", err)
	}

	fh := newWakeupTestHarness()
	h, store := newWakeupTestHub(t, fh,
		config.BotConfig{
			ID:              "alpha",
			Name:            "Alpha",
			Harness:         fh.Kind(),
			Workspace:       wsAlpha,
			PrivateSessions: true,
		},
		config.BotConfig{
			ID:              "beta",
			Name:            "Beta",
			Harness:         fh.Kind(),
			Workspace:       wsBeta,
			PrivateSessions: false,
		},
	)

	// Turn 1 (cold) for both bots.
	if _, err := h.HandleInput(context.Background(), "alpha", "hello alpha 1", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("alpha turn 1 failed: %v", err)
	}
	if _, err := h.HandleInput(context.Background(), "beta", "hello beta 1", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("beta turn 1 failed: %v", err)
	}

	sessAlpha, ok := store.Get("alpha")
	if !ok || sessAlpha.ID == "" {
		t.Fatalf("expected active session for alpha")
	}
	sessBeta, ok := store.Get("beta")
	if !ok || sessBeta.ID == "" {
		t.Fatalf("expected active session for beta")
	}

	alphaR1, err := h.ListBotContextReceipts("alpha", sessAlpha.ID, 10)
	if err != nil || len(alphaR1) != 1 {
		t.Fatalf("expected 1 receipt for alpha turn 1, got len=%d err=%v", len(alphaR1), err)
	}
	betaR1, err := h.ListBotContextReceipts("beta", sessBeta.ID, 10)
	if err != nil || len(betaR1) != 1 {
		t.Fatalf("expected 1 receipt for beta turn 1, got len=%d err=%v", len(betaR1), err)
	}

	if alphaR1[0].PrefixHash == "" || betaR1[0].PrefixHash == "" {
		t.Fatalf("expected non-empty prefix hashes on turn 1: alpha=%q beta=%q", alphaR1[0].PrefixHash, betaR1[0].PrefixHash)
	}
	if alphaR1[0].PrefixHash == betaR1[0].PrefixHash {
		t.Fatalf("expected distinct cold turn 1 prefix hashes for different AGENTS.md digests, both got %q", alphaR1[0].PrefixHash)
	}

	// Turn 2 (warm) for both bots.
	if _, err := h.HandleInput(context.Background(), "alpha", "hello alpha 2", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("alpha turn 2 failed: %v", err)
	}
	if _, err := h.HandleInput(context.Background(), "beta", "hello beta 2", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("beta turn 2 failed: %v", err)
	}

	alphaR2, err := h.ListBotContextReceipts("alpha", sessAlpha.ID, 10)
	if err != nil || len(alphaR2) < 2 {
		t.Fatalf("expected >=2 receipts for alpha turn 2, got len=%d err=%v", len(alphaR2), err)
	}
	betaR2, err := h.ListBotContextReceipts("beta", sessBeta.ID, 10)
	if err != nil || len(betaR2) < 2 {
		t.Fatalf("expected >=2 receipts for beta turn 2, got len=%d err=%v", len(betaR2), err)
	}

	if alphaR2[0].PrefixHash != alphaR1[0].PrefixHash {
		t.Fatalf("alpha warm turn 2 prefix hash drifted: got %q, want %q", alphaR2[0].PrefixHash, alphaR1[0].PrefixHash)
	}
	if betaR2[0].PrefixHash != betaR1[0].PrefixHash {
		t.Fatalf("beta warm turn 2 prefix hash drifted: got %q, want %q", betaR2[0].PrefixHash, betaR1[0].PrefixHash)
	}
	if alphaR2[0].PrefixHash == betaR2[0].PrefixHash {
		t.Fatalf("expected distinct warm turn 2 prefix hashes, both got %q", alphaR2[0].PrefixHash)
	}

	// Verify enriched receipt_json keys and values on alpha turn 1 and turn 2.
	var meta1, meta2 map[string]any
	if err := json.Unmarshal([]byte(alphaR1[0].ReceiptJSON), &meta1); err != nil {
		t.Fatalf("unmarshal alpha turn 1 receipt_json: %v", err)
	}
	if err := json.Unmarshal([]byte(alphaR2[0].ReceiptJSON), &meta2); err != nil {
		t.Fatalf("unmarshal alpha turn 2 receipt_json: %v", err)
	}

	requiredKeys := []string{
		// Original 7 keys
		"agentsDigest",
		"agentsInstructionsChanged",
		"projectsDelta",
		"focusedProject",
		"terminal",
		"contextTokens",
		"firstStepContextTokens",
		// Additive scalar keys
		"prefixHashCarriedForward",
		"privateSession",
		"memorySnapshot",
		"memSnapshotBytes",
		"receipts",
		"tasks",
		"semanticRecall",
		"sysAppendBytes",
		"toolSchemaEstTokens",
		"loadedSkillsCount",
		"cacheReadTokens",
		"cacheWriteTokens",
		"turnIdleSec",
		"passiveRecorded",
		"passiveSkipReason",
		"rotateDecision",
	}
	for _, k := range requiredKeys {
		if _, exists := meta2[k]; !exists {
			t.Fatalf("alpha turn 2 receipt_json missing key %q: %s", k, alphaR2[0].ReceiptJSON)
		}
	}
	if got, _ := meta1["prefixHashCarriedForward"].(bool); got {
		t.Fatalf("expected turn 1 prefixHashCarriedForward=false, got true")
	}
	if got, _ := meta2["prefixHashCarriedForward"].(bool); !got {
		t.Fatalf("expected warm turn 2 prefixHashCarriedForward=true, got false")
	}
	if got, _ := meta2["privateSession"].(bool); !got {
		t.Fatalf("expected alpha privateSession=true, got %v", meta2["privateSession"])
	}
	var betaMeta2 map[string]any
	if err := json.Unmarshal([]byte(betaR2[0].ReceiptJSON), &betaMeta2); err != nil {
		t.Fatalf("unmarshal beta turn 2 receipt_json: %v", err)
	}
	if got, _ := betaMeta2["privateSession"].(bool); got {
		t.Fatalf("expected beta privateSession=false, got %v", betaMeta2["privateSession"])
	}
}

func TestSessionContextReceipt_HarnessChangeDoesNotCarryForwardPrefixHash(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "AGENTS.md"), []byte("# Shared Rules\nKeep caches stable.\n"), 0o600); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}

	fh := newWakeupTestHarness()
	h, store := newWakeupTestHub(t, fh,
		config.BotConfig{
			ID:        "switchbot",
			Name:      "SwitchBot",
			Harness:   fh.Kind(),
			Workspace: ws,
		},
	)
	h.registry.Register(harnessAlias{base: fh, kind: "alt-harness"})

	// Turn 1 on initial harness.
	if _, err := h.HandleInput(context.Background(), "switchbot", "turn 1 on initial harness", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	sess, ok := store.Get("switchbot")
	if !ok || sess.ID == "" {
		t.Fatalf("expected active session after turn 1")
	}
	r1, err := h.ListBotContextReceipts("switchbot", sess.ID, 10)
	if err != nil || len(r1) != 1 {
		t.Fatalf("expected 1 receipt after turn 1, got len=%d err=%v", len(r1), err)
	}
	hash1 := r1[0].PrefixHash
	if hash1 == "" {
		t.Fatalf("expected non-empty prefix_hash on turn 1")
	}

	// Switch harness mid-session.
	h.lanesMu.RLock()
	lane := h.lanes["switchbot"]
	h.lanesMu.RUnlock()
	if lane == nil {
		t.Fatalf("expected switchbot lane")
	}
	lane.bot.Harness = "alt-harness"

	// Turn 2 on alt-harness must NOT carry forward hash1.
	if _, err := h.HandleInput(context.Background(), "switchbot", "turn 2 on alt harness", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	r2, err := h.ListBotContextReceipts("switchbot", sess.ID, 10)
	if err != nil || len(r2) < 2 {
		t.Fatalf("expected >=2 receipts after turn 2, got len=%d err=%v", len(r2), err)
	}
	if r2[0].Harness != "alt-harness" {
		t.Fatalf("expected turn 2 receipt harness=%q, got %q", "alt-harness", r2[0].Harness)
	}
	if r2[0].PrefixHash == hash1 {
		t.Fatalf("mid-session harness change must NOT carry forward old prefix_hash %q", hash1)
	}
	var meta2 map[string]any
	if err := json.Unmarshal([]byte(r2[0].ReceiptJSON), &meta2); err != nil {
		t.Fatalf("unmarshal turn 2 receipt_json: %v", err)
	}
	if got, _ := meta2["prefixHashCarriedForward"].(bool); got {
		t.Fatalf("expected prefixHashCarriedForward=false after harness change, got true")
	}
}

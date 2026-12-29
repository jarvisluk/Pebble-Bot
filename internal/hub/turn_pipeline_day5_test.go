package hub

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
)

func TestContextLimitFallback_RespectsPricingCliffCap(t *testing.T) {
	t.Parallel()

	boolFalse := false
	cases := []struct {
		name         string
		botModel     string
		turn1Model   string
		wantFallback bool
	}{
		{
			name:         "bot_model_haiku_triggers_fallback",
			botModel:     "claude-haiku-5.5",
			turn1Model:   "claude-haiku-5.5",
			wantFallback: true,
		},
		{
			name:         "sess_model_haiku_triggers_fallback",
			botModel:     "",
			turn1Model:   "claude-haiku-5.5",
			wantFallback: true,
		},
		{
			name:         "non_cliff_sonnet_no_fallback",
			botModel:     "claude-sonnet-5.5",
			turn1Model:   "claude-sonnet-5.5",
			wantFallback: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			th := &cacheTestHarness{
				kind:              "dsh",
				noCompact:         true,
				nativeAutoCompact: false,
				nextSpecs: []cacheTestTurnSpec{
					{
						model: tc.turn1Model,
						text:  "turn 1 ok",
						usage: harness.Usage{ContextUsedTokens: 95000, ContextWindowTokens: 200000},
					},
					{
						model: tc.turn1Model,
						text:  "turn 2 ok",
						usage: harness.Usage{ContextUsedTokens: 12000, ContextWindowTokens: 200000},
					},
				},
			}
			sc := &config.SessionContextConfig{
				AutoRotate:              &boolFalse,
				ContextWindowTokens:     200000,
				AutoCompactThresholdPct: 75,
			}
			h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
				{ID: "coder", Name: "Coder", Harness: "dsh", Model: tc.botModel},
			}, sc)
			defer h.Close()

			if _, err := h.HandleInput(context.Background(), "coder", "first", SendOptions{Source: "web"}); err != nil {
				t.Fatalf("turn 1 failed: %v", err)
			}
			if _, err := h.HandleInput(context.Background(), "coder", "second", SendOptions{Source: "web"}); err != nil {
				t.Fatalf("turn 2 failed: %v", err)
			}

			calls := th.getCalls()
			if len(calls) != 2 {
				t.Fatalf("expected 2 calls, got %d", len(calls))
			}
			stats, err := h.store.GetContextStats("coder", 30, 10)
			if err != nil {
				t.Fatalf("GetContextStats failed: %v", err)
			}

			if tc.wantFallback {
				if calls[1].SessionID != "" {
					t.Fatalf("expected context_limit_fallback to start fresh runtime session, got %q", calls[1].SessionID)
				}
				if len(stats.RecentRotations) != 1 || stats.RecentRotations[0].Reason != "context_limit_fallback" {
					t.Fatalf("expected context_limit_fallback rotation record, got %+v", stats.RecentRotations)
				}
			} else {
				if calls[1].SessionID == "" {
					t.Fatalf("expected non-cliff model to reuse warm session, got empty SessionID")
				}
				if len(stats.RecentRotations) != 0 {
					t.Fatalf("expected no rotation for non-cliff model, got %+v", stats.RecentRotations)
				}
			}
		})
	}
}

func TestSessionContextReceipt_FreshPrefixHashIncludesSysPromptAppend(t *testing.T) {
	t.Parallel()

	agentsContent := []byte("# Shared Rules\nKeep caches stable.\n")
	setupHub := func(t *testing.T, userMD string) (*Hub, *cacheTestHarness, string) {
		t.Helper()
		ws := t.TempDir()
		if err := os.WriteFile(filepath.Join(ws, "AGENTS.md"), agentsContent, 0o600); err != nil {
			t.Fatalf("write AGENTS.md: %v", err)
		}
		th := &cacheTestHarness{kind: "dsh"}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
			{
				ID:        "alpha",
				Name:      "Alpha",
				Harness:   th.Kind(),
				Workspace: ws,
			},
		}, nil)
		t.Cleanup(h.Close)

		sharedDir := h.cfg.SharedDir
		if sharedDir == "" {
			sharedDir = filepath.Join(filepath.Dir(ws), "_shared")
			h.cfg.SharedDir = sharedDir
		}
		if err := os.MkdirAll(sharedDir, 0o700); err != nil {
			t.Fatalf("mkdir SharedDir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(sharedDir, "USER.md"), []byte(userMD), 0o600); err != nil {
			t.Fatalf("write USER.md: %v", err)
		}
		return h, th, sharedDir
	}

	h1, th1, sharedDir1 := setupHub(t, "User preference set A: terse bullet points.")
	h2, th2, _ := setupHub(t, "User preference set B: detailed tables and examples.")

	if _, err := h1.HandleInput(context.Background(), "alpha", "turn 1 A", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("h1 turn 1 failed: %v", err)
	}
	if _, err := h2.HandleInput(context.Background(), "alpha", "turn 1 B", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("h2 turn 1 failed: %v", err)
	}

	sess1, ok := h1.store.Get("alpha")
	if !ok || sess1.ID == "" {
		t.Fatalf("expected active session for h1")
	}
	sess2, ok := h2.store.Get("alpha")
	if !ok || sess2.ID == "" {
		t.Fatalf("expected active session for h2")
	}

	r1, err := h1.ListBotContextReceipts("alpha", sess1.ID, 10)
	if err != nil || len(r1) != 1 {
		t.Fatalf("expected 1 receipt for h1 turn 1, got len=%d err=%v", len(r1), err)
	}
	r2, err := h2.ListBotContextReceipts("alpha", sess2.ID, 10)
	if err != nil || len(r2) != 1 {
		t.Fatalf("expected 1 receipt for h2 turn 1, got len=%d err=%v", len(r2), err)
	}

	var meta1, meta2 map[string]any
	if err := json.Unmarshal([]byte(r1[0].ReceiptJSON), &meta1); err != nil {
		t.Fatalf("unmarshal r1 receipt_json: %v", err)
	}
	if err := json.Unmarshal([]byte(r2[0].ReceiptJSON), &meta2); err != nil {
		t.Fatalf("unmarshal r2 receipt_json: %v", err)
	}

	agentsDigest1, _ := meta1["agentsDigest"].(string)
	agentsDigest2, _ := meta2["agentsDigest"].(string)
	if agentsDigest1 != agentsDigest2 {
		t.Fatalf("expected identical AGENTS.md digest, got %q vs %q", agentsDigest1, agentsDigest2)
	}

	calls1 := th1.getCalls()
	calls2 := th2.getCalls()
	if len(calls1) != 1 || len(calls2) != 1 {
		t.Fatalf("expected 1 call each, got %d and %d", len(calls1), len(calls2))
	}
	sysAppend1 := calls1[0].SystemPromptAppend
	sysAppend2 := calls2[0].SystemPromptAppend
	if sysAppend1 == "" || sysAppend2 == "" || sysAppend1 == sysAppend2 {
		t.Fatalf("expected non-empty distinct SystemPromptAppend values, got len1=%d len2=%d", len(sysAppend1), len(sysAppend2))
	}

	wantHash1 := computeContextPrefixHash(th1.Kind(), agentsDigest1, "", "", sysAppend1)
	wantHash2 := computeContextPrefixHash(th2.Kind(), agentsDigest2, "", "", sysAppend2)
	if len(calls1) == 1 && len(calls2) == 1 {
		if memBytes, _ := meta1["memSnapshotBytes"].(float64); memBytes > 0 {
			t.Logf("note: memSnapshotBytes=%v", memBytes)
		}
		if projDelta, _ := meta1["projectsDelta"].(string); projDelta != "" {
			t.Logf("note: projectsDelta=%q", projDelta)
		}
	}
	bot1 := h1.cfg.Bots[0]
	bot2 := h2.cfg.Bots[0]
	memSnap1 := h1.buildMemorySnapshot(context.Background(), bot1, 0)
	memSnap2 := h2.buildMemorySnapshot(context.Background(), bot2, 0)
	wantHash1 = computeContextPrefixHash(th1.Kind(), agentsDigest1, memSnap1, "", sysAppend1)
	wantHash2 = computeContextPrefixHash(th2.Kind(), agentsDigest2, memSnap2, "", sysAppend2)
	if r1[0].PrefixHash != wantHash1 {
		t.Fatalf("h1 turn 1 PrefixHash = %q, want %q", r1[0].PrefixHash, wantHash1)
	}
	if r2[0].PrefixHash != wantHash2 {
		t.Fatalf("h2 turn 1 PrefixHash = %q, want %q", r2[0].PrefixHash, wantHash2)
	}
	if r1[0].PrefixHash == r2[0].PrefixHash {
		t.Fatalf("expected distinct fresh PrefixHash when _shared/USER.md differs, both got %q", r1[0].PrefixHash)
	}

	// Change _shared/USER.md mid-session and send a warm follow-up turn.
	if err := os.WriteFile(filepath.Join(sharedDir1, "USER.md"), []byte("User preference set C: completely changed mid-session with longer content."), 0o600); err != nil {
		t.Fatalf("update USER.md mid-session: %v", err)
	}
	if _, err := h1.HandleInput(context.Background(), "alpha", "turn 2 warm", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("h1 turn 2 failed: %v", err)
	}
	r1After, err := h1.ListBotContextReceipts("alpha", sess1.ID, 10)
	if err != nil || len(r1After) < 2 {
		t.Fatalf("expected >=2 receipts for h1 turn 2, got len=%d err=%v", len(r1After), err)
	}
	if r1After[0].PrefixHash != r1[0].PrefixHash {
		t.Fatalf("expected warm turn 2 to carry forward turn 1 PrefixHash %q, got %q", r1[0].PrefixHash, r1After[0].PrefixHash)
	}
	var meta1Warm map[string]any
	if err := json.Unmarshal([]byte(r1After[0].ReceiptJSON), &meta1Warm); err != nil {
		t.Fatalf("unmarshal warm turn 2 receipt_json: %v", err)
	}
	if got, _ := meta1Warm["prefixHashCarriedForward"].(bool); !got {
		t.Fatalf("expected warm turn 2 prefixHashCarriedForward=true, got %v", meta1Warm["prefixHashCarriedForward"])
	}
}

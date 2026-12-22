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

func TestWorkspaceInstructionsDigestColdReasonClassification(t *testing.T) {
	t.Parallel()

	findAssistantByText := func(t *testing.T, h *Hub, botID, needle string) state.ChatMessage {
		t.Helper()
		msgs, err := h.store.ListMessages(botID, 30)
		tbMust(t, err)
		for _, m := range msgs {
			if m.Role == "assistant" && strings.Contains(m.Text, needle) {
				return m
			}
		}
		t.Fatalf("assistant message containing %q not found", needle)
		return state.ChatMessage{}
	}

	findCacheDiagForTurn := func(t *testing.T, h *Hub, botID, turn string) map[string]string {
		t.Helper()
		entries := findDiagEntries(h, "cache", "cache_diag")
		for i := len(entries) - 1; i >= 0; i-- {
			e := entries[i]
			if e.Fields["botId"] == botID && e.Fields["turn"] == turn {
				return e.Fields
			}
		}
		t.Fatalf("cache_diag entry for bot=%s turn=%s not found", botID, turn)
		return nil
	}

	t.Run("mid-turn AGENTS.md edit classifies next turn 0% miss as instructions_updated and skips passive", func(t *testing.T) {
		ws := t.TempDir()
		agentsPath := filepath.Join(ws, "AGENTS.md")
		tbMust(t, os.WriteFile(agentsPath, []byte("# Team v1\n"), 0o644))

		th := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{
					sessionID: "rt-1",
					provider:  "google",
					model:     "gemini-4-neon-medium",
					text:      "turn1 created bot",
					usage: harness.Usage{
						ContextUsedTokens: 20000,
						InputTokens:       2000,
						CacheWriteTokens:  18000,
						FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 18000},
					},
					onRun: func(opts harness.RunOptions) {
						// Simulate bot editing AGENTS.md mid-turn.
						_ = os.WriteFile(agentsPath, []byte("# Team v2 (Compass added)\n"), 0o644)
					},
				},
				{
					sessionID: "rt-1",
					provider:  "google",
					model:     "gemini-4-neon-medium",
					text:      "turn2 after reload",
					usage: harness.Usage{
						ContextUsedTokens: 22000,
						InputTokens:       22000,
						CacheReadTokens:   0,
						CacheWriteTokens:  22000,
						FirstStep:         &harness.StepUsage{InputTokens: 22000, CacheReadTokens: 0, CacheWriteTokens: 22000},
					},
				},
			},
		}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "pebble", Name: "Pebble", Harness: "agy", Model: "gemini-4-neon-medium", Workspace: ws}}, nil)

		_, err := h.HandleInput(context.Background(), "pebble", "create compass bot", SendOptions{Source: "web"})
		tbMust(t, err)
		_, err = h.HandleInput(context.Background(), "pebble", "follow up", SendOptions{Source: "web"})
		tbMust(t, err)

		m2 := findAssistantByText(t, h, "pebble", "turn2 after reload")
		tbGotEq(t, m2.ColdReason, state.ColdReasonInstructionsUpdated, "turn2 coldReason = %q, want %q")

		diag := findCacheDiagForTurn(t, h, "pebble", "2")
		tbFailIf(t, diag["passiveRecorded"] != "false" || diag["passiveSkipReason"] != "instructions_updated",
			"expected passiveRecorded=false passiveSkipReason=instructions_updated, got %+v", diag)
	})

	t.Run("external AGENTS.md edit between turns classifies next turn 0% miss as instructions_updated", func(t *testing.T) {
		ws := t.TempDir()
		agentsPath := filepath.Join(ws, "AGENTS.md")
		tbMust(t, os.WriteFile(agentsPath, []byte("# Rules v1\n"), 0o644))

		th := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{
					sessionID: "rt-2",
					provider:  "google",
					model:     "gemini-4-neon-medium",
					text:      "ext turn1",
					usage: harness.Usage{
						ContextUsedTokens: 20000,
						InputTokens:       2000,
						CacheWriteTokens:  18000,
						FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 18000},
					},
				},
				{
					sessionID: "rt-2",
					provider:  "google",
					model:     "gemini-4-neon-medium",
					text:      "ext turn2",
					usage: harness.Usage{
						ContextUsedTokens: 22000,
						InputTokens:       22000,
						CacheWriteTokens:  22000,
						FirstStep:         &harness.StepUsage{InputTokens: 22000, CacheReadTokens: 0, CacheWriteTokens: 22000},
					},
				},
			},
		}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "pebble", Name: "Pebble", Harness: "agy", Model: "gemini-4-neon-medium", Workspace: ws}}, nil)

		_, err := h.HandleInput(context.Background(), "pebble", "hello", SendOptions{Source: "web"})
		tbMust(t, err)
		tbMust(t, os.WriteFile(agentsPath, []byte("# Rules v2 external\n"), 0o644))
		_, err = h.HandleInput(context.Background(), "pebble", "next", SendOptions{Source: "web"})
		tbMust(t, err)

		m2 := findAssistantByText(t, h, "pebble", "ext turn2")
		tbGotEq(t, m2.ColdReason, state.ColdReasonInstructionsUpdated, "turn2 coldReason = %q, want %q")

		diag := findCacheDiagForTurn(t, h, "pebble", "2")
		tbFailIf(t, diag["passiveRecorded"] != "false" || diag["passiveSkipReason"] != "instructions_updated",
			"expected passiveRecorded=false passiveSkipReason=instructions_updated, got %+v", diag)
	})

	t.Run("AGENTS.md edit with cache hit does not mislabel instructions_updated", func(t *testing.T) {
		ws := t.TempDir()
		agentsPath := filepath.Join(ws, "AGENTS.md")
		tbMust(t, os.WriteFile(agentsPath, []byte("# Rules v1\n"), 0o644))

		th := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{
					sessionID: "rt-3",
					provider:  "google",
					model:     "gemini-4-neon-medium",
					text:      "hit turn1",
					usage: harness.Usage{
						ContextUsedTokens: 20000,
						InputTokens:       2000,
						CacheWriteTokens:  18000,
						FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 18000},
					},
				},
				{
					sessionID: "rt-3",
					provider:  "google",
					model:     "gemini-4-neon-medium",
					text:      "hit turn2",
					usage: harness.Usage{
						ContextUsedTokens: 22000,
						InputTokens:       2000,
						CacheReadTokens:   20000,
						FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheReadTokens: 20000},
					},
				},
			},
		}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "pebble", Name: "Pebble", Harness: "agy", Model: "gemini-4-neon-medium", Workspace: ws}}, nil)

		_, err := h.HandleInput(context.Background(), "pebble", "hello", SendOptions{Source: "web"})
		tbMust(t, err)
		tbMust(t, os.WriteFile(agentsPath, []byte("# Rules v2 still warm\n"), 0o644))
		_, err = h.HandleInput(context.Background(), "pebble", "next", SendOptions{Source: "web"})
		tbMust(t, err)

		m2 := findAssistantByText(t, h, "pebble", "hit turn2")
		tbFailIf(t, m2.ColdReason == state.ColdReasonInstructionsUpdated,
			"warm cache hit must not be labeled instructions_updated, got %q", m2.ColdReason)
	})

	t.Run("unchanged AGENTS.md preserves implicit_cache_miss classification", func(t *testing.T) {
		ws := t.TempDir()
		agentsPath := filepath.Join(ws, "AGENTS.md")
		tbMust(t, os.WriteFile(agentsPath, []byte("# Rules stable\n"), 0o644))

		th := &cacheTestHarness{
			kind: "agy",
			nextSpecs: []cacheTestTurnSpec{
				{
					sessionID: "rt-4",
					provider:  "google",
					model:     "gemini-4-neon-medium",
					text:      "stable turn1",
					usage: harness.Usage{
						ContextUsedTokens: 20000,
						InputTokens:       2000,
						CacheWriteTokens:  18000,
						FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 18000},
					},
				},
				{
					sessionID: "rt-4",
					provider:  "google",
					model:     "gemini-4-neon-medium",
					text:      "stable turn2",
					usage: harness.Usage{
						ContextUsedTokens: 22000,
						InputTokens:       22000,
						CacheWriteTokens:  22000,
						FirstStep:         &harness.StepUsage{InputTokens: 22000, CacheReadTokens: 0, CacheWriteTokens: 22000},
					},
				},
			},
		}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "pebble", Name: "Pebble", Harness: "agy", Model: "gemini-4-neon-medium", Workspace: ws}}, nil)

		_, err := h.HandleInput(context.Background(), "pebble", "hello", SendOptions{Source: "web"})
		tbMust(t, err)
		_, err = h.HandleInput(context.Background(), "pebble", "next", SendOptions{Source: "web"})
		tbMust(t, err)

		m2 := findAssistantByText(t, h, "pebble", "stable turn2")
		tbGotEq(t, m2.ColdReason, state.ColdReasonImplicitCacheMiss, "turn2 coldReason = %q, want %q")
	})
}

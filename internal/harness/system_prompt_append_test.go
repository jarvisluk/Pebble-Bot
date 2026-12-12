package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bot-hub/internal/config"
)

func TestPrependFirstTurnSystemPrompt(t *testing.T) {
	t.Parallel()

	base := RunOptions{
		Prompt:             "fix the bug",
		SystemPromptAppend: "# Worker Guide\nUse make test.",
	}
	got := prependFirstTurnSystemPrompt(base)
	if !strings.Contains(got.Prompt, "[Pebble Platform Instructions]") ||
		!strings.Contains(got.Prompt, "# Worker Guide") ||
		!strings.HasSuffix(got.Prompt, "fix the bug") {
		t.Fatalf("unexpected first-turn prompt: %q", got.Prompt)
	}

	// Idempotent if called twice on same prompt.
	again := prependFirstTurnSystemPrompt(got)
	if again.Prompt != got.Prompt {
		t.Fatalf("expected idempotent prepend, got %q", again.Prompt)
	}

	// Skipped on resumed non-ephemeral sessions.
	resumed := base
	resumed.SessionID = "sess-123"
	if out := prependFirstTurnSystemPrompt(resumed); out.Prompt != base.Prompt {
		t.Fatalf("resumed turn should not re-prepend, got %q", out.Prompt)
	}

	// Still injected on ephemeral turns even if SessionID is non-empty.
	eph := resumed
	eph.Ephemeral = true
	if out := prependFirstTurnSystemPrompt(eph); !strings.Contains(out.Prompt, "# Worker Guide") {
		t.Fatalf("ephemeral turn should inject SystemPromptAppend, got %q", out.Prompt)
	}

	// Skipped on text-only and slash commands.
	textOnly := base
	textOnly.TextOnly = true
	if out := prependFirstTurnSystemPrompt(textOnly); out.Prompt != base.Prompt {
		t.Fatalf("text-only turn should not prepend, got %q", out.Prompt)
	}
	slash := base
	slash.Prompt = "/compact"
	if out := prependFirstTurnSystemPrompt(slash); out.Prompt != "/compact" {
		t.Fatalf("slash command should not prepend, got %q", out.Prompt)
	}
}

func TestBuildIsolatedOpenCodeConfigSystemPromptAppend(t *testing.T) {
	t.Parallel()

	ws := t.TempDir()
	tmpDir, _, cfgJSON, err := buildIsolatedOpenCodeConfig(RunOptions{
		Bot: config.BotConfig{
			ID:        "coder",
			Workspace: ws,
		},
		SystemPromptAppend: "# Supplemental Project Context\nFollow AGENTS.md.",
	})
	if err != nil {
		t.Fatalf("buildIsolatedOpenCodeConfig: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	var doc map[string]any
	if err := json.Unmarshal(cfgJSON, &doc); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	rawInstr, ok := doc["instructions"].([]any)
	if !ok || len(rawInstr) == 0 {
		t.Fatalf("expected instructions entry in opencode config, got %#v", doc["instructions"])
	}
	appendFile := filepath.Join(tmpDir, "system-append.md")
	found := false
	for _, it := range rawInstr {
		if s, _ := it.(string); s == appendFile {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected %q in instructions %v", appendFile, rawInstr)
	}
	body, err := os.ReadFile(appendFile)
	if err != nil {
		t.Fatalf("read system-append.md: %v", err)
	}
	if !strings.Contains(string(body), "Follow AGENTS.md.") {
		t.Fatalf("unexpected system-append.md content: %q", string(body))
	}

	// TextOnly must not include system-append.md.
	tmp2, _, cfg2, err := buildIsolatedOpenCodeConfig(RunOptions{
		Bot:                config.BotConfig{ID: "coder", Workspace: ws},
		TextOnly:           true,
		SystemPromptAppend: "MUST_NOT_INCLUDE",
	})
	if err != nil {
		t.Fatalf("buildIsolatedOpenCodeConfig textOnly: %v", err)
	}
	defer os.RemoveAll(tmp2)
	if strings.Contains(string(cfg2), "system-append.md") {
		t.Fatalf("textOnly config must not reference system-append.md: %s", string(cfg2))
	}
}

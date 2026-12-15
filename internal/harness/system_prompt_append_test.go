package harness

import (
	"bot-hub/internal/config"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrependFirstTurnSystemPrompt(t *testing.T) {
	t.Parallel()
	base := RunOptions{Prompt: "fix the bug", SystemPromptAppend: "# Worker Guide\nUse make test."}
	got := prependFirstTurnSystemPrompt(base)
	tbLazyF(t, !strings.Contains(got.Prompt, "[Pebble Platform Instructions]") || !strings.Contains(got.Prompt, "# Worker Guide") || !strings.HasSuffix(got.Prompt, "fix the bug"), "unexpected first-turn prompt: %q", func() []any { return []any{got.Prompt} })
	again := prependFirstTurnSystemPrompt(got)
	tbFailIf(t, again.Prompt != got.Prompt, "expected idempotent prepend, got %q", again.Prompt)
	resumed := base
	resumed.SessionID = "sess-123"
	if out := prependFirstTurnSystemPrompt(resumed); out.Prompt != base.Prompt {
		t.Fatalf("resumed turn should not re-prepend, got %q", out.Prompt)
	}
	eph := resumed
	eph.Ephemeral = true
	if out := prependFirstTurnSystemPrompt(eph); !strings.Contains(out.Prompt, "# Worker Guide") {
		t.Fatalf("ephemeral turn should inject SystemPromptAppend, got %q", out.Prompt)
	}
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
	tmpDir, _, cfgJSON, err := buildIsolatedOpenCodeConfig(RunOptions{Bot: config.BotConfig{ID: "coder", Workspace: ws}, SystemPromptAppend: "# Supplemental Project Context\nFollow AGENTS.md."})
	tbFailIf(t, err != nil, "buildIsolatedOpenCodeConfig: %v", err)
	defer os.RemoveAll(tmpDir)
	var doc map[string]any
	tbMustf(t, json.Unmarshal(cfgJSON, &doc), "unmarshal config: %v")
	rawInstr, ok := doc["instructions"].([]any)
	tbLazyF(t, !ok || len(rawInstr) == 0, "expected instructions entry in opencode config, got %#v", func() []any { return []any{doc["instructions"]} })
	appendFile, found := filepath.Join(tmpDir, "instructions.md"), false
	for _, it := range rawInstr {
		if s, _ := it.(string); s == appendFile {
			found = true
			break
		}
	}
	tbFailIf(t, !found, "expected %q in instructions %v", appendFile, rawInstr)
	body, err := os.ReadFile(appendFile)
	tbFailIf(t, err != nil, "read instructions.md: %v", err)
	tbFailIf(t, !strings.Contains(string(body), "Follow AGENTS.md."), "unexpected instructions.md content: %q", string(body))
	tmp2, _, cfg2, err := buildIsolatedOpenCodeConfig(RunOptions{Bot: config.BotConfig{ID: "coder", Workspace: ws}, TextOnly: true, SystemPromptAppend: "MUST_NOT_INCLUDE"})
	tbFailIf(t, err != nil, "buildIsolatedOpenCodeConfig textOnly: %v", err)
	defer os.RemoveAll(tmp2)
	tbFailIf(t, strings.Contains(string(cfg2), "instructions.md"), "textOnly config must not reference instructions.md: %s", string(cfg2))
}

package harness

import (
	"bot-hub/internal/config"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeNativeAutoCompactPassthrough(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.txt")
	envFile := filepath.Join(dir, "env.txt")
	bin := filepath.Join(dir, "fake-claude")
	script := `#!/bin/sh
if [ "$1" = "--help" ]; then
  echo "  --autocompact <auto|tokens>   Auto-compact window size (auto, or at least 100k tokens)"
  exit 0
fi
printf '%s\n' "$@" > "` + argsFile + `"
printf '%s\n' "$CLAUDE_AUTOCOMPACT_PCT_OVERRIDE" > "` + envFile + `"
read line
printf '{"type":"system","subtype":"init","session_id":"sess-ac"}\n'
printf '{"type":"result","subtype":"success","session_id":"sess-ac","result":"ok","usage":{"input_tokens":100,"output_tokens":10}}\n'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &ClaudeHarness{binary: bin}
	defer h.Close()

	opts := RunOptions{
		Bot:                     config.BotConfig{ID: "b1", Workspace: dir, PermissionMode: config.PermissionModeAuto},
		Prompt:                  "hello",
		ContextWindowTokens:     400000,
		AutoCompactThresholdPct: 75,
	}
	if !HandlesNativeAutoCompact(h, opts) {
		t.Fatalf("expected ClaudeHarness to handle native auto-compact for 400K window")
	}
	if HandlesNativeAutoCompact(h, RunOptions{Bot: opts.Bot, ContextWindowTokens: 64000, AutoCompactThresholdPct: 75}) {
		t.Fatalf("expected ClaudeHarness to decline native auto-compact below 100K window")
	}

	res, err := h.RunTurn(context.Background(), opts)
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Text != "ok" {
		t.Fatalf("unexpected text: %q", res.Text)
	}
	argsRaw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(argsRaw), "--autocompact\n400000\n") {
		t.Fatalf("expected --autocompact 400000 in args, got:\n%s", string(argsRaw))
	}
	envRaw, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(envRaw)) != "75" {
		t.Fatalf("expected CLAUDE_AUTOCOMPACT_PCT_OVERRIDE=75, got %q", strings.TrimSpace(string(envRaw)))
	}
}

func TestClaudeNativeAutoCompactOmittedWhenThresholdZero(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.txt")
	envFile := filepath.Join(dir, "env.txt")
	bin := filepath.Join(dir, "fake-claude")
	script := `#!/bin/sh
if [ "$1" = "--help" ]; then
  echo "  --autocompact <auto|tokens>   Auto-compact window size (auto, or at least 100k tokens)"
  exit 0
fi
printf '%s\n' "$@" > "` + argsFile + `"
printf '%s\n' "$CLAUDE_AUTOCOMPACT_PCT_OVERRIDE" > "` + envFile + `"
read line
printf '{"type":"system","subtype":"init","session_id":"sess-ac-zero"}\n'
printf '{"type":"result","subtype":"success","session_id":"sess-ac-zero","result":"ok","usage":{"input_tokens":100,"output_tokens":10}}\n'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &ClaudeHarness{binary: bin}
	defer h.Close()

	opts := RunOptions{
		Bot:                     config.BotConfig{ID: "b1", Workspace: dir, PermissionMode: config.PermissionModeAuto},
		Prompt:                  "hello",
		ContextWindowTokens:     400000,
		AutoCompactThresholdPct: 0,
	}
	if HandlesNativeAutoCompact(h, opts) {
		t.Fatalf("expected ClaudeHarness to decline native auto-compact when AutoCompactThresholdPct == 0")
	}

	res, err := h.RunTurn(context.Background(), opts)
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Text != "ok" {
		t.Fatalf("unexpected text: %q", res.Text)
	}
	argsRaw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(argsRaw), "--autocompact") {
		t.Fatalf("did not expect --autocompact when AutoCompactThresholdPct == 0, got:\n%s", string(argsRaw))
	}
	envRaw, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(envRaw)) != "" {
		t.Fatalf("expected empty CLAUDE_AUTOCOMPACT_PCT_OVERRIDE, got %q", strings.TrimSpace(string(envRaw)))
	}
}

func TestCodexAutoCompactConfigArgsAndDigest(t *testing.T) {
	t.Parallel()
	opts := RunOptions{
		ContextWindowTokens:     400000,
		AutoCompactThresholdPct: 75,
	}
	h := NewCodexHarness()
	if !HandlesNativeAutoCompact(h, opts) {
		t.Fatalf("expected CodexHarness to handle native auto-compact")
	}
	args := codexAutoCompactConfigArgs(opts)
	if len(args) != 2 || args[0] != "-c" || args[1] != "model_auto_compact_token_limit=300000" {
		t.Fatalf("unexpected codex auto-compact args: %+v", args)
	}
	if d1, d2 := poolEnvDigest(opts), poolEnvDigest(RunOptions{ContextWindowTokens: 400000, AutoCompactThresholdPct: 80}); d1 == d2 {
		t.Fatalf("poolEnvDigest must vary when autoCompactThresholdPct changes")
	}
}

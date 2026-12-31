package harness

import (
	"bot-hub/internal/config"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEffectiveAutoCompactThresholdTokensCliffCap(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		model  string
		window int
		pct    int
		want   int
	}{
		{
			name:   "claude-haiku-5.5 100K cliff capped to 90K on 200K @ 75%",
			model:  "claude-haiku-5.5",
			window: 200000,
			pct:    75,
			want:   90000,
		},
		{
			name:   "gpt-5.4 272K cliff capped to 244800 on 400K @ 75%",
			model:  "gpt-5.4",
			window: 400000,
			pct:    75,
			want:   244800,
		},
		{
			name:   "gpt-5.4 below cliff unchanged on 200K @ 75%",
			model:  "gpt-5.4",
			window: 200000,
			pct:    75,
			want:   150000,
		},
		{
			name:   "empty model uses raw threshold",
			model:  "",
			window: 200000,
			pct:    75,
			want:   150000,
		},
		{
			name:   "non-cliff model uses raw threshold",
			model:  "claude-sonnet-4-6",
			window: 200000,
			pct:    75,
			want:   150000,
		},
		{
			name:   "zero threshold pct returns 0",
			model:  "claude-haiku-5.5",
			window: 200000,
			pct:    0,
			want:   0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			opts := RunOptions{
				Bot:                     config.BotConfig{Model: tc.model},
				ContextWindowTokens:     tc.window,
				AutoCompactThresholdPct: tc.pct,
			}
			got := EffectiveAutoCompactThresholdTokens(opts)
			if got != tc.want {
				t.Fatalf("EffectiveAutoCompactThresholdTokens(%q, %d, %d) = %d, want %d",
					tc.model, tc.window, tc.pct, got, tc.want)
			}
		})
	}
}

func TestClaudeAutoCompactPctOverrideCliffCapped(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		model   string
		window  int
		pct     int
		wantPct string
	}{
		{
			name:    "claude-haiku-5.5 capped to 45 on 200K @ 75%",
			model:   "claude-haiku-5.5",
			window:  200000,
			pct:     75,
			wantPct: "45",
		},
		{
			name:    "claude-sonnet-4-6 non-cliff stays 75 on 200K @ 75%",
			model:   "claude-sonnet-4-6",
			window:  200000,
			pct:     75,
			wantPct: "75",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			envFile := filepath.Join(dir, "env.txt")
			bin := filepath.Join(dir, "fake-claude")
			script := `#!/bin/sh
if [ "$1" = "--help" ]; then
  echo "  --autocompact <auto|tokens>   Auto-compact window size (auto, or at least 100k tokens)"
  exit 0
fi
printf '%s\n' "$CLAUDE_AUTOCOMPACT_PCT_OVERRIDE" > "` + envFile + `"
read line
printf '{"type":"system","subtype":"init","session_id":"sess-cliff"}\n'
printf '{"type":"result","subtype":"success","session_id":"sess-cliff","result":"ok","usage":{"input_tokens":100,"output_tokens":10}}\n'
`
			if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}

			h := &ClaudeHarness{binary: bin}
			defer h.Close()

			opts := RunOptions{
				Bot: config.BotConfig{
					ID:             "b1",
					Workspace:      dir,
					Model:          tc.model,
					PermissionMode: config.PermissionModeAuto,
				},
				Prompt:                  "hello",
				ContextWindowTokens:     tc.window,
				AutoCompactThresholdPct: tc.pct,
			}

			res, err := h.RunTurn(context.Background(), opts)
			if err != nil {
				t.Fatalf("RunTurn failed: %v", err)
			}
			if res.Text != "ok" {
				t.Fatalf("unexpected text: %q", res.Text)
			}
			envRaw, err := os.ReadFile(envFile)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.TrimSpace(string(envRaw))
			if got != tc.wantPct {
				t.Fatalf("expected CLAUDE_AUTOCOMPACT_PCT_OVERRIDE=%s for %s, got %q", tc.wantPct, tc.model, got)
			}
		})
	}
}

package harness

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestResolveModelTable(t *testing.T) {
	t.Parallel()

	acpCatalog := []string{
		"gemini-4-neon-high",
		"gemini-4-neon-medium",
		"gemini-4-neon-low",
		"magpie/auto/deepseek-v4.1-flash",
		"magpie/acer/auto/claude-sonnet-4",
		"anthropic/claude-opus-4-6",
	}
	displayNames := map[string]string{
		"gemini neon (high)": "gemini-4-neon-high",
	}

	cases := []struct {
		name               string
		req                string
		opts               ResolveModelOptions
		wantModelID        string
		wantBase           string
		wantThought        string
		wantConfigModel    string
		wantConfigThought  string
		wantMatched        bool
		wantFallbackUsed   bool
		wantKeepDefault    bool
	}{
		{
			name:        "exact_match",
			req:         "gemini-4-neon-high",
			opts:        ResolveModelOptions{Available: acpCatalog, ThoughtSeparators: "-:", Fallback: ModelFallbackSameFamilyOrKeepCurrent},
			wantModelID: "gemini-4-neon-high",
			wantBase:    "gemini-4-neon",
			wantThought: "high",
			wantMatched: true,
		},
		{
			name:        "case_insensitive_match",
			req:         "GEMINI-4-NEON-MEDIUM",
			opts:        ResolveModelOptions{Available: acpCatalog, ThoughtSeparators: "-:", Fallback: ModelFallbackPassThrough},
			wantModelID: "gemini-4-neon-medium",
			wantBase:    "gemini-4-neon",
			wantThought: "medium",
			wantMatched: true,
		},
		{
			name:        "federated_remote_to_local",
			req:         "magpie/acer/auto/deepseek-v4.1-flash",
			opts:        ResolveModelOptions{Available: acpCatalog, Fallback: ModelFallbackPassThrough},
			wantModelID: "magpie/auto/deepseek-v4.1-flash",
			wantBase:    "magpie/auto/deepseek-v4.1-flash",
			wantMatched: true,
		},
		{
			name:        "federated_local_to_remote_unique",
			req:         "magpie/auto/claude-sonnet-4",
			opts:        ResolveModelOptions{Available: acpCatalog, Fallback: ModelFallbackPassThrough},
			wantModelID: "magpie/acer/auto/claude-sonnet-4",
			wantBase:    "magpie/acer/auto/claude-sonnet-4",
			wantMatched: true,
		},
		{
			name:        "provider_boundary_not_crossed",
			req:         "otherprov/acer/auto/deepseek-v4.1-flash",
			opts:        ResolveModelOptions{Available: acpCatalog, Fallback: ModelFallbackPassThrough},
			wantModelID: "otherprov/acer/auto/deepseek-v4.1-flash",
			wantBase:    "otherprov/acer/auto/deepseek-v4.1-flash",
			wantMatched: false,
		},
		{
			name:        "provider_strip_enabled",
			req:         "google/gemini-4-neon-high",
			opts:        ResolveModelOptions{Available: acpCatalog, AllowProviderStrip: true, ThoughtSeparators: "-:", Fallback: ModelFallbackPassThrough},
			wantModelID: "gemini-4-neon-high",
			wantBase:    "gemini-4-neon",
			wantThought: "high",
			wantMatched: true,
		},
		{
			name:        "provider_strip_disabled",
			req:         "google/gemini-4-neon-high",
			opts:        ResolveModelOptions{Available: acpCatalog, AllowProviderStrip: false, Fallback: ModelFallbackPassThrough},
			wantModelID: "google/gemini-4-neon-high",
			wantBase:    "google/gemini-4-neon-high",
			wantMatched: false,
		},
		{
			name:        "display_name_match",
			req:         "Gemini Neon (High)",
			opts:        ResolveModelOptions{Available: acpCatalog, DisplayNames: displayNames, ThoughtSeparators: "-:", Fallback: ModelFallbackPassThrough},
			wantModelID: "gemini-4-neon-high",
			wantBase:    "gemini-4-neon",
			wantThought: "high",
			wantMatched: true,
		},
		{
			name:              "config_split_base_and_thought",
			req:               "gemini-4-neon-xhigh",
			opts:              ResolveModelOptions{Available: acpCatalog, ConfigModelValues: []string{"gemini-4-neon"}, ConfigThoughtValues: []string{"low", "medium", "high", "xhigh"}, ThoughtSeparators: "-:", Fallback: ModelFallbackSameFamilyOrKeepCurrent},
			wantModelID:       "gemini-4-neon-xhigh",
			wantBase:          "gemini-4-neon",
			wantThought:       "xhigh",
			wantConfigModel:   "gemini-4-neon",
			wantConfigThought: "xhigh",
			wantMatched:       true,
		},
		{
			name:             "fallback_same_family_tier",
			req:              "gemini-4-neon-xhigh",
			opts:             ResolveModelOptions{Available: acpCatalog, ThoughtSeparators: "-:", Fallback: ModelFallbackSameFamilyOrKeepCurrent},
			wantModelID:      "gemini-4-neon-high",
			wantBase:         "gemini-4-neon",
			wantThought:      "high",
			wantMatched:      true,
			wantFallbackUsed: true,
		},
		{
			name:             "fallback_keep_current",
			req:              "unknown-model-v9",
			opts:             ResolveModelOptions{Available: acpCatalog, CurrentModel: "gemini-4-neon-medium", Fallback: ModelFallbackKeepCurrent},
			wantFallbackUsed: true,
			wantKeepDefault:  true,
		},
		{
			name:        "fallback_passthrough",
			req:         "unknown-model-v9",
			opts:        ResolveModelOptions{Available: acpCatalog, CurrentModel: "gemini-4-neon-medium", Fallback: ModelFallbackPassThrough},
			wantModelID: "unknown-model-v9",
			wantBase:    "unknown-model-v9",
		},
		{
			name:        "pi_preserve_colon_thought_with_federated_prefix",
			req:         "magpie/acer/auto/deepseek-v4.1-flash:high",
			opts:        ResolveModelOptions{Available: acpCatalog, ThoughtSeparators: ":", AllowedThoughtSuffixes: piThinkingLevelSet, PreserveThoughtSeparator: ":", Fallback: ModelFallbackPassThrough},
			wantModelID: "magpie/auto/deepseek-v4.1-flash:high",
			wantBase:    "magpie/auto/deepseek-v4.1-flash",
			wantThought: "high",
			wantMatched: true,
		},
		{
			name:        "dsh_same_id_bare_match",
			req:         "claude-opus-4-6",
			opts:        ResolveModelOptions{Available: acpCatalog, CurrentModel: "magpie/auto/deepseek-v4.1-flash", Fallback: ModelFallbackKeepCurrent, SameID: sameDshModelID},
			wantModelID: "anthropic/claude-opus-4-6",
			wantBase:    "anthropic/claude-opus-4-6",
			wantMatched: true,
		},
		{
			name:        "claude_codex_effort_split_no_catalog",
			req:         "claude-sonnet-4-6-xhigh",
			opts:        ResolveModelOptions{ThoughtSeparators: "-:", AllowedThoughtSuffixes: claudeAllowedEffort, Fallback: ModelFallbackPassThrough},
			wantModelID: "claude-sonnet-4-6-xhigh",
			wantBase:    "claude-sonnet-4-6",
			wantThought: "xhigh",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ResolveModel(tc.req, tc.opts)
			if got.ModelID != tc.wantModelID {
				t.Errorf("ModelID = %q, want %q", got.ModelID, tc.wantModelID)
			}
			if got.BaseModel != tc.wantBase {
				t.Errorf("BaseModel = %q, want %q", got.BaseModel, tc.wantBase)
			}
			if got.ThoughtLevel != tc.wantThought {
				t.Errorf("ThoughtLevel = %q, want %q", got.ThoughtLevel, tc.wantThought)
			}
			if got.ConfigModelValue != tc.wantConfigModel {
				t.Errorf("ConfigModelValue = %q, want %q", got.ConfigModelValue, tc.wantConfigModel)
			}
			if got.ConfigThoughtValue != tc.wantConfigThought {
				t.Errorf("ConfigThoughtValue = %q, want %q", got.ConfigThoughtValue, tc.wantConfigThought)
			}
			if got.Matched != tc.wantMatched {
				t.Errorf("Matched = %v, want %v", got.Matched, tc.wantMatched)
			}
			if got.FallbackUsed != tc.wantFallbackUsed {
				t.Errorf("FallbackUsed = %v, want %v", got.FallbackUsed, tc.wantFallbackUsed)
			}
			if got.KeepSessionDefault != tc.wantKeepDefault {
				t.Errorf("KeepSessionDefault = %v, want %v", got.KeepSessionDefault, tc.wantKeepDefault)
			}
		})
	}
}

func TestRPCMuxInitProbeRaceFree(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	// Emit a legacy stream-json line immediately on startup before reading stdin,
	// verifying SetInitProbe installed before mux.Start() catches it with zero race.
	cmd := exec.Command("/bin/sh", "-c", `printf '{"event":"init","session_id":"legacy-1"}\n'; sleep 2`)
	lp, err := startLineProc(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer lp.kill()

	c := newACPClient(lp, t.TempDir(), "agy acp", probeLegacyStreamJSON)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err = c.initialize(ctx)
	if !errors.Is(err, errLegacyStreamJSON) {
		t.Fatalf("expected errLegacyStreamJSON from first-line init probe, got: %v", err)
	}
}

func TestACPClientSetModelTimeoutErrorFormat(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	// Mock server that never answers session/set_model so controlRPCTimeout fires.
	cmd := exec.Command("/bin/sh", "-c", `while IFS= read -r line; do sleep 5; done`)
	lp, err := startLineProc(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer lp.kill()

	c := newACPClient(lp, t.TempDir(), "acp", nil)
	c.sessionID = "sess-1"
	c.advertisesModels = true
	c.controlRPCTimeout = 80 * time.Millisecond

	err = c.setModel(context.Background(), "gemini-4-neon-high")
	if err == nil {
		t.Fatal("expected timeout error from setModel")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded wrapped error, got: %v", err)
	}
	if !strings.Contains(err.Error(), "session/set_model timed out after") {
		t.Fatalf("expected formatACPTimeoutError message, got: %v", err)
	}
}

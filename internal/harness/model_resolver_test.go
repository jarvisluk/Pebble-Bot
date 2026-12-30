package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

func TestValidateModelInCatalogAcrossHarnesses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		kind         string
		model        string
		available    []string
		displayNames map[string]string
		want         bool
	}{
		{name: "agy_exact", kind: "agy", model: "gemini-4-neon-medium", available: []string{"gemini-4-neon-medium"}, want: true},
		{name: "agy_display_name", kind: "agy", model: "Gemini Neon (Medium)", available: []string{"gemini-4-neon-medium"}, displayNames: map[string]string{"gemini-4-neon-medium": "Gemini Neon (Medium)"}, want: true},
		{name: "agy_provider_strip", kind: "agy", model: "google/gemini-4-neon-medium", available: []string{"gemini-4-neon-medium"}, want: true},
		{name: "agy_nonexistent", kind: "agy", model: "nonexistent-v9", available: []string{"gemini-4-neon-medium"}, want: false},
		{name: "claude_alias_with_effort", kind: "claude", model: "sonnet-high", available: []string{"sonnet", "opus"}, want: true},
		{name: "claude_display_name", kind: "claude", model: "Claude Opus", available: []string{"sonnet", "opus"}, displayNames: map[string]string{"opus": "Claude Opus"}, want: true},
		{name: "claude_nonexistent", kind: "claude", model: "m1", available: []string{"sonnet", "opus"}, want: false},
		{name: "codex_with_effort", kind: "codex", model: "gpt-5.4-high", available: []string{"gpt-5.4", "o3"}, want: true},
		{name: "codex_provider_stripped_with_effort", kind: "codex", model: "openai/gpt-5.4:xhigh", available: []string{"gpt-5.4", "o3"}, want: true},
		{name: "codex_nonexistent", kind: "codex", model: "gpt-99-unknown", available: []string{"gpt-5.4", "o3"}, want: false},
		{name: "pi_federated_prefix_and_thinking", kind: "pi", model: "magpie/acer/auto/deepseek-v4.1-flash:high", available: []string{"magpie/auto/deepseek-v4.1-flash"}, want: true},
		{name: "pi_provider_boundary_respected", kind: "pi", model: "other/acer/auto/deepseek-v4.1-flash:high", available: []string{"magpie/auto/deepseek-v4.1-flash"}, want: false},
		{name: "opencode_federated_prefix", kind: "opencode", model: "magpie/acer/auto/deepseek-v4.1-flash", available: []string{"magpie/auto/deepseek-v4.1-flash"}, want: true},
		{name: "opencode_nonexistent", kind: "opencode", model: "nonexistent", available: []string{"m1", "m2"}, want: false},
		{name: "dsh_bare_match", kind: "dsh", model: "deepseek-flash", available: []string{"deepseek-account/deepseek-flash"}, want: true},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := ValidateModelInCatalog(tc.kind, tc.model, tc.available, tc.displayNames); got != tc.want {
				t.Errorf("ValidateModelInCatalog(%q, %q) = %v, want %v", tc.kind, tc.model, got, tc.want)
			}
		})
	}
}

func TestHarnessModelCatalogConsolidation(t *testing.T) {
	t.Parallel()

	t.Run("codex resolves against cached model/list catalog", func(t *testing.T) {
		t.Parallel()
		h := NewCodexHarness()
		h.modelsCache.set(codexModelCatalog{
			ids:          []string{"gpt-5.4", "o3"},
			displayNames: map[string]string{"gpt-5.4": "GPT-5.4"},
		})
		m, eff, _ := h.resolveModelOptions(config.BotConfig{Model: "GPT-5.4"})
		if m != "gpt-5.4" || eff != "" {
			t.Fatalf("display name resolve = (%q, %q), want (gpt-5.4, \"\")", m, eff)
		}
		m2, eff2, _ := h.resolveModelOptions(config.BotConfig{Model: "openai/gpt-5.4-high"})
		if m2 != "gpt-5.4" || eff2 != "high" {
			t.Fatalf("provider+effort resolve = (%q, %q), want (gpt-5.4, high)", m2, eff2)
		}
	})

	t.Run("claude resolves display names and provider-prefixed aliases while keeping full IDs", func(t *testing.T) {
		t.Parallel()
		m, eff, _ := resolveClaudeModelOptions(config.BotConfig{Model: "Claude Sonnet"})
		if m != "sonnet" || eff != "" {
			t.Fatalf("display name = (%q, %q), want (sonnet, \"\")", m, eff)
		}
		m2, eff2, _ := resolveClaudeModelOptions(config.BotConfig{Model: "anthropic/opus-high"})
		if m2 != "opus" || eff2 != "high" {
			t.Fatalf("provider+effort = (%q, %q), want (opus, high)", m2, eff2)
		}
		m3, eff3, _ := resolveClaudeModelOptions(config.BotConfig{Model: "claude-sonnet-4-6-xhigh"})
		if m3 != "claude-sonnet-4-6" || eff3 != "xhigh" {
			t.Fatalf("full ID pass-through = (%q, %q), want (claude-sonnet-4-6, xhigh)", m3, eff3)
		}
	})

	t.Run("agy stream resolves display name and same-family tier from cached catalog", func(t *testing.T) {
		t.Parallel()
		h := NewAgyHarness()
		h.models = []string{"gemini-4-neon-medium", "gemini-4-neon-low"}
		h.modelNames = map[string]string{"gemini-4-neon-medium": "Gemini Neon (Medium)"}
		if got := h.resolveStreamModel("Gemini Neon (Medium)"); got != "gemini-4-neon-medium" {
			t.Fatalf("resolveStreamModel display name = %q, want gemini-4-neon-medium", got)
		}
		if got := h.resolveStreamModel("google/gemini-4-neon-high"); got != "gemini-4-neon-medium" {
			t.Fatalf("resolveStreamModel same-family = %q, want gemini-4-neon-medium", got)
		}
	})

	t.Run("generic ACP writes live session models back to Models and ModelDisplayNames", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("shell script test")
		}
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		script := filepath.Join(dir, "fake-acp-catalog.sh")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"live-1","models":{"currentModelId":"live-model-a","availableModels":[{"modelId":"live-model-a","name":"Live Model A"},{"modelId":"live-model-b","name":"Live Model B"}]}}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		h := NewACPHarness(ACPOptions{Kind: "qoder", Label: "Qoder", Binaries: []string{script}, DefaultModels: []string{"static-default"}})
		defer h.Close()

		before, _ := h.Models(context.Background())
		if len(before) != 1 || before[0] != "static-default" {
			t.Fatalf("before turn Models() = %v, want [static-default]", before)
		}
		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:       config.BotConfig{ID: "b1", Workspace: dir, PermissionMode: config.PermissionModeAuto},
			Prompt:    "hi",
			Ephemeral: true,
		}); err != nil {
			t.Fatalf("RunTurn failed: %v", err)
		}
		after, _ := h.Models(context.Background())
		if len(after) != 2 || after[0] != "live-model-a" || after[1] != "live-model-b" {
			t.Fatalf("after turn Models() = %v, want [live-model-a live-model-b]", after)
		}
		names := h.ModelDisplayNames(context.Background())
		if names["live-model-a"] != "Live Model A" {
			t.Fatalf("ModelDisplayNames = %+v, want Live Model A", names)
		}
		h.Reload()
		reloaded, _ := h.Models(context.Background())
		if len(reloaded) != 1 || reloaded[0] != "static-default" {
			t.Fatalf("after Reload Models() = %v, want [static-default]", reloaded)
		}
	})

	t.Run("opencode warms cold modelsCache and normalizes federated cross-node model on first turn", func(t *testing.T) {
		t.Parallel()
		var gotModel map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/info":
				_, _ = w.Write([]byte(`{"ok":true}`))
			case "/api/event":
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
				<-r.Context().Done()
			case "/api/model":
				_, _ = w.Write([]byte(`{"data":[{"id":"auto/deepseek-v4.1-flash","providerID":"magpie"}]}`))
			case "/api/session":
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				if m, ok := body["model"].(map[string]any); ok {
					gotModel = m
				}
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"stop after capture"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		h := NewOpenCodeHarness(srv.URL)
		defer h.Close()
		_, _ = h.RunTurn(context.Background(), RunOptions{
			Bot:    config.BotConfig{ID: "b-oc", Workspace: t.TempDir(), Model: "magpie/acer/auto/deepseek-v4.1-flash"},
			Prompt: "hi",
		})
		if gotModel == nil || gotModel["providerID"] != "magpie" || gotModel["id"] != "auto/deepseek-v4.1-flash" {
			t.Fatalf("expected cold-start federated model normalized to magpie/auto/deepseek-v4.1-flash, got %+v", gotModel)
		}
	})

	t.Run("generic ACP empty catalog with TLS handshake timeout classifies as transient", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("shell script test")
		}
		t.Parallel()
		acquireShellSlot(t)
		dir := t.TempDir()
		script := filepath.Join(dir, "fake-acp-empty-tls.sh")
		body := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf 'Post "https://api.example.com/v1/models": net/http: TLS handshake timeout\n' >&2
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"empty-tls-1","models":{"availableModels":[]}}}\n' "$id"
      ;;
    *'"method":"session/set_model"'*|*'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"Unknown model ID: qwen3-coder-plus"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		h := NewACPHarness(ACPOptions{Kind: "qoder", Label: "Qoder", Binaries: []string{script}})
		defer h.Close()
		_, err := h.RunTurn(context.Background(), RunOptions{
			Bot:       config.BotConfig{ID: "b1", Workspace: dir, Model: "qwen3-coder-plus", PermissionMode: config.PermissionModeAuto},
			Prompt:    "hi",
			Ephemeral: true,
		})
		if err == nil {
			t.Fatal("expected error")
		}
		if !strings.Contains(err.Error(), "TLS handshake timeout") || strings.Contains(err.Error(), "Unknown model ID") {
			t.Fatalf("unexpected error: %v", err)
		}
		ce := ClassifyError(err, "")
		if ce.Kind != ErrorKindTransient || !ce.Retryable {
			t.Fatalf("expected ErrorKindTransient retryable, got %+v", ce)
		}
	})

	t.Run("pi resolveLocalModel handles display names and federated prefixes", func(t *testing.T) {
		t.Parallel()
		h := NewPiHarness()
		h.models = []string{"magpie/auto/deepseek-v4.1-flash", "anthropic/claude-opus-4-6"}
		h.modelNames = map[string]string{"anthropic/claude-opus-4-6": "Claude Opus 4.6"}
		if got := h.resolveLocalModel(RunOptions{}, "Claude Opus 4.6"); got != "anthropic/claude-opus-4-6" {
			t.Fatalf("display name resolve = %q, want anthropic/claude-opus-4-6", got)
		}
		if got := h.resolveLocalModel(RunOptions{}, "magpie/acer/auto/deepseek-v4.1-flash:high"); got != "magpie/auto/deepseek-v4.1-flash:high" {
			t.Fatalf("federated resolve = %q, want magpie/auto/deepseek-v4.1-flash:high", got)
		}
	})
}

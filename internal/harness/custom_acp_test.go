package harness

import (
	"bot-hub/internal/config"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestBuiltinNewHarnesses(t *testing.T) {
	reg := NewDefaultRegistry(&config.HubConfig{})
	t.Cleanup(reg.Close)

	expectedNew := []struct {
		id         string
		label      string
		rank       int
		wantModels []string
		installCmd string
		loginArgs  []string
		authEnvKey string
		authDir    string
		authFile   string
	}{
		{
			id:         "copilot",
			label:      "GitHub Copilot CLI",
			rank:       11,
			wantModels: []string{"claude-sonnet-5.6", "gpt-6.3-astra", "gpt-6.2-sol", "gemini-helium"},
			installCmd: "@github/copilot",
			loginArgs:  []string{"login"},
			authEnvKey: "GITHUB_TOKEN",
			authDir:    ".copilot",
			authFile:   "auth.json",
		},
		{
			id:         "kimi",
			label:      "Kimi Code CLI",
			rank:       12,
			wantModels: []string{"kimi-k3.1-pro", "k3.2-flash", "kimi-k2.7-code", "kimi-for-coding"},
			loginArgs:  []string{"login"},
			authEnvKey: "MOONSHOT_API_KEY",
			authDir:    ".kimi",
			authFile:   "config.toml",
		},
		{
			id:         "qwen",
			label:      "Qwen Code",
			rank:       13,
			wantModels: []string{"qwen4-max", "qwen3-coder-plus", "qwen3-coder-flash"},
			installCmd: "@qwen-code/qwen-code",
			loginArgs:  []string{"auth"},
			authEnvKey: "DASHSCOPE_API_KEY",
			authDir:    ".qwen",
			authFile:   "oauth_creds.json",
		},
		{
			id:         "minimax",
			label:      "MiniMax Code",
			rank:       14,
			wantModels: []string{"MiniMax-M4", "MiniMax-M3", "MiniMax-M2.7", "MiniMax-M2.5", "MiniMax-M2.5-highspeed"},
			loginArgs:  []string{"login"},
			authEnvKey: "MINIMAX_API_KEY",
			authDir:    ".minimax",
			authFile:   "auth.json",
		},
	}

	builtins := BuiltinHarnessIDs()
	if len(builtins) != 14 {
		t.Fatalf("BuiltinHarnessIDs() count = %d, want 14 (%v)", len(builtins), builtins)
	}
	if builtins["gemini"] || IsBuiltinHarness("gemini") {
		t.Fatalf("gemini must NOT be a built-in harness")
	}

	// Verify ordering and presence in registry.
	all := reg.All()
	allIDs := make([]string, len(all))
	for i, h := range all {
		allIDs[i] = h.Kind()
	}

	binDir := t.TempDir()
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("PATH", binDir)
	InvalidateDetectCache()
	t.Cleanup(InvalidateDetectCache)

	for _, tc := range expectedNew {
		t.Run(tc.id, func(t *testing.T) {
			if !IsBuiltinHarness(tc.id) || !builtins[tc.id] {
				t.Fatalf("expected %q to be a built-in harness", tc.id)
			}
			if got := harnessOrder[tc.id]; got != tc.rank {
				t.Fatalf("harnessOrder[%q] = %d, want %d", tc.id, got, tc.rank)
			}
			h, err := reg.Get(tc.id)
			if err != nil {
				t.Fatalf("harness %q not registered in NewDefaultRegistry (err=%v, all=%v)", tc.id, err, allIDs)
			}
			if h.Label() != tc.label {
				t.Fatalf("Label() = %q, want %q", h.Label(), tc.label)
			}
			models, err := h.Models(context.Background())
			if err != nil {
				t.Fatalf("Models() error: %v", err)
			}
			for _, m := range tc.wantModels {
				if !slices.Contains(models, m) {
					t.Fatalf("Models() = %v, missing %q", models, m)
				}
			}

			// Verify install metadata exists.
			meta := HarnessInstallMeta(tc.id)
			if meta.Binary == "" || meta.Summary == "" {
				t.Fatalf("HarnessInstallMeta(%q) incomplete: %+v", tc.id, meta)
			}
			if tc.installCmd != "" {
				cmd, err := installCommandForTarget(tc.id)
				if err != nil {
					t.Fatalf("installCommandForTarget(%q) error: %v", tc.id, err)
				}
				if !strings.Contains(strings.Join(cmd, " "), tc.installCmd) {
					t.Fatalf("installCommandForTarget(%q) = %v, want substring %q", tc.id, cmd, tc.installCmd)
				}
			}
			if len(tc.loginArgs) > 0 {
				fakeBin := filepath.Join(binDir, tc.id)
				if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
					t.Fatal(err)
				}
				InvalidateDetectCache()
				cmd, err := loginCommandForTarget(tc.id)
				if err != nil {
					t.Fatalf("loginCommandForTarget(%q) error: %v", tc.id, err)
				}
				if len(cmd) < 2 || cmd[1] != tc.loginArgs[0] {
					t.Fatalf("loginCommandForTarget(%q) = %v, want arg %q", tc.id, cmd, tc.loginArgs[0])
				}
			} else {
				fakeBin := filepath.Join(binDir, tc.id)
				if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
					t.Fatal(err)
				}
				InvalidateDetectCache()
			}

			// Verify detection via PATH.
			installed, binPath := DetectHarness(tc.id)
			if !installed || binPath == "" {
				t.Fatalf("DetectHarness(%q) = (%v, %q), want installed", tc.id, installed, binPath)
			}

			// Verify auth detection: initially needs_login, then ready via env var, then ready via dot-dir file.
			t.Setenv(tc.authEnvKey, "")
			if st, _ := DetectHarnessAuth(context.Background(), tc.id); st != "needs_login" {
				t.Fatalf("DetectHarnessAuth(%q) without creds = %q, want needs_login", tc.id, st)
			}
			t.Setenv(tc.authEnvKey, "test-secret-key")
			if st, _ := DetectHarnessAuth(context.Background(), tc.id); st != "ready" {
				t.Fatalf("DetectHarnessAuth(%q) with env %s = %q, want ready", tc.id, tc.authEnvKey, st)
			}
			t.Setenv(tc.authEnvKey, "")
			authPath := filepath.Join(homeDir, tc.authDir, tc.authFile)
			if err := os.MkdirAll(filepath.Dir(authPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(authPath, []byte(`{"token":"abc"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if st, _ := DetectHarnessAuth(context.Background(), tc.id); st != "ready" {
				t.Fatalf("DetectHarnessAuth(%q) with file %s = %q, want ready", tc.id, authPath, st)
			}

			// Verify quota returns clean unsupported status.
			q := QueryHarnessQuota(context.Background(), tc.id, tc.label, true)
			if q.Status != "unsupported" || q.ErrorCode != "quota_unsupported" {
				t.Fatalf("QueryHarnessQuota(%q) = {Status:%q ErrorCode:%q}, want unsupported/quota_unsupported", tc.id, q.Status, q.ErrorCode)
			}
		})
	}

	// Verify unknown/custom harness quota also returns clean unsupported status.
	qUnknown := QueryHarnessQuota(context.Background(), "my-custom-acp", "My Custom ACP", true)
	if qUnknown.Status != "unsupported" || qUnknown.ErrorCode != "quota_unsupported" {
		t.Fatalf("QueryHarnessQuota(unknown) = {Status:%q ErrorCode:%q}, want unsupported/quota_unsupported", qUnknown.Status, qUnknown.ErrorCode)
	}
}

func TestCustomACPRuntimeEnvAndConfigDirIsolation(t *testing.T) {
	acquireShellSlot(t)
	dir := t.TempDir()
	homeDir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	wsDir := filepath.Join(dir, "workspace")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)

	// Seed a safe auth file in $HOME/.myacp/auth.json and an unsafe extra file.
	srcCfgDir := filepath.Join(homeDir, ".myacp")
	if err := os.MkdirAll(srcCfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcCfgDir, "auth.json"), []byte(`{"token":"secret-123"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcCfgDir, "notes.txt"), []byte(`ignore-me`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Mock ACP binary that echoes CLI args, env vars, and whether auth.json exists inside --config-dir.
	script := filepath.Join(dir, "mock-custom-acp")
	body := `#!/bin/sh
CFG_DIR=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "--config-dir" ]; then
    CFG_DIR="$arg"
    prev=""
  elif [ "$arg" = "--config-dir" ]; then
    prev="--config-dir"
  fi
done
HAS_AUTH="no"
if [ -n "$CFG_DIR" ] && [ -e "$CFG_DIR/auth.json" ]; then
  HAS_AUTH="yes"
fi
HAS_NOTES="no"
if [ -n "$CFG_DIR" ] && [ -e "$CFG_DIR/notes.txt" ]; then
  HAS_NOTES="yes"
fi
INFO="BASE=${BASE_VAR:-}|OVER=${OVERRIDE_VAR:-}|CFG=${CFG_DIR}|AUTH=${HAS_AUTH}|NOTES=${HAS_NOTES}|ARGS=$*"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"custom-ses-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"%s"}}}}\n' "$INFO"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	h := NewCustomACPHarness(config.CustomHarnessConfig{
		ID:            "my-acp",
		Label:         "My Custom ACP",
		Command:       script,
		Args:          []string{"--acp"},
		Env:           map[string]string{"BASE_VAR": "from-harness", "OVERRIDE_VAR": "from-harness"},
		ConfigDirFlag: "--config-dir",
		ConfigDir:     ".myacp",
		DefaultModels: []string{"my-model-1"},
		Summary:       "Custom ACP agent",
	}, stateDir)
	defer h.Close()

	if !h.IsCustom() {
		t.Fatalf("expected IsCustom() = true")
	}
	if installed, binPath := h.DetectBinary(); !installed || binPath != script {
		t.Fatalf("DetectBinary() = (%v, %q), want (true, %q)", installed, binPath, script)
	}

	// 1. Pooled non-strict turn: Env injected, Bot.Env overrides harness Env, isolated configDir created with auth.json copied/symlinked.
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{
			ID:        "bot1",
			Workspace: wsDir,
			Env:       map[string]string{"OVERRIDE_VAR": "from-bot"},
		},
		Prompt: "hello",
	})
	if err != nil {
		t.Fatalf("RunTurn (pooled) error: %v", err)
	}
	if !strings.Contains(res.Text, "BASE=from-harness|") {
		t.Fatalf("expected BASE_VAR from harness env, got %q", res.Text)
	}
	if !strings.Contains(res.Text, "OVER=from-bot|") {
		t.Fatalf("expected Bot.Env to override harness env, got %q", res.Text)
	}
	if !strings.Contains(res.Text, "AUTH=yes|") {
		t.Fatalf("expected safe auth.json copied into isolated config dir, got %q", res.Text)
	}
	if !strings.Contains(res.Text, "NOTES=no|") {
		t.Fatalf("expected non-auth notes.txt NOT copied into isolated config dir, got %q", res.Text)
	}
	if !strings.Contains(res.Text, "--config-dir ") || !strings.Contains(res.Text, "--acp") {
		t.Fatalf("expected --config-dir and --acp args, got %q", res.Text)
	}

	// 2. Ephemeral turn: allocates a temp isolated config dir and cleans it up after kill().
	resEph, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "bot1", Workspace: wsDir},
		Prompt:    "ephemeral",
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("RunTurn (ephemeral) error: %v", err)
	}
	var ephCfgDir string
	for _, part := range strings.Split(resEph.Text, "|") {
		if strings.HasPrefix(part, "CFG=") {
			ephCfgDir = strings.TrimPrefix(part, "CFG=")
		}
	}
	if ephCfgDir == "" {
		t.Fatalf("missing CFG path in ephemeral output: %q", resEph.Text)
	}
	if _, err := os.Stat(ephCfgDir); !os.IsNotExist(err) {
		t.Fatalf("expected ephemeral isolated config dir %q to be cleaned up, stat err=%v", ephCfgDir, err)
	}

	// 3. Quota check via QueryAllHarnessQuotas on a registry containing this custom harness.
	reg := NewRegistry()
	reg.SyncCustomHarnesses([]config.CustomHarnessConfig{{
		ID:      "my-acp",
		Label:   "My Custom ACP",
		Command: script,
	}}, stateDir)
	defer reg.Close()

	quotas := QueryAllHarnessQuotas(context.Background(), reg, true)
	if len(quotas) != 1 {
		t.Fatalf("QueryAllHarnessQuotas len = %d, want 1", len(quotas))
	}
	if quotas[0].HarnessID != "my-acp" || !quotas[0].Installed || quotas[0].Status != "unsupported" || quotas[0].ErrorCode != "quota_unsupported" {
		t.Fatalf("unexpected custom harness quota: %+v", quotas[0])
	}
}

func TestCustomACPRegistrySyncAndConcurrency(t *testing.T) {
	stateDir := t.TempDir()
	binDir := t.TempDir()
	fakeBin := filepath.Join(binDir, "custom-agent")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	reg := NewDefaultRegistry(&config.HubConfig{
		StateFile: filepath.Join(stateDir, "sessions.json"),
		CustomHarnesses: []config.CustomHarnessConfig{
			{ID: "alpha-acp", Label: "Alpha ACP", Command: fakeBin, Args: []string{"--acp"}},
		},
	})
	defer reg.Close()

	if h, err := reg.Get("alpha-acp"); err != nil || h.Label() != "Alpha ACP" {
		t.Fatalf("expected alpha-acp registered from HubConfig, got err=%v h=%v", err, h)
	}

	// Concurrent reads while syncing add/update/remove must be race-free.
	var wg sync.WaitGroup
	done := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
					_ = reg.All()
					_, _ = reg.Get("alpha-acp")
					_, _ = reg.Get("beta-acp")
				}
			}
		}()
	}

	// Update alpha-acp and add beta-acp.
	reg.SyncCustomHarnesses([]config.CustomHarnessConfig{
		{ID: "alpha-acp", Label: "Alpha ACP v2", Command: fakeBin, Args: []string{"--acp", "--v2"}},
		{ID: "beta-acp", Label: "Beta ACP", Command: fakeBin, Args: []string{"acp"}},
	}, stateDir)

	if h, err := reg.Get("alpha-acp"); err != nil || h.Label() != "Alpha ACP v2" {
		t.Fatalf("expected updated alpha-acp, got err=%v h=%v", err, h)
	}
	if h, err := reg.Get("beta-acp"); err != nil || h.Label() != "Beta ACP" {
		t.Fatalf("expected beta-acp added, got err=%v h=%v", err, h)
	}

	// Built-in collision is atomically rejected by SyncCustomHarnesses (built-in untouched).
	reg.SyncCustomHarnesses([]config.CustomHarnessConfig{
		{ID: "copilot", Label: "Hijack Copilot", Command: fakeBin},
		{ID: "beta-acp", Label: "Beta ACP", Command: fakeBin, Args: []string{"acp"}},
	}, stateDir)
	if h, err := reg.Get("copilot"); err != nil || h.Label() != "GitHub Copilot CLI" {
		t.Fatalf("built-in copilot was overwritten: err=%v label=%q", err, h.Label())
	}

	// Valid sync removing alpha-acp while keeping beta-acp.
	reg.SyncCustomHarnesses([]config.CustomHarnessConfig{
		{ID: "beta-acp", Label: "Beta ACP", Command: fakeBin, Args: []string{"acp"}},
	}, stateDir)
	if _, err := reg.Get("alpha-acp"); err == nil {
		t.Fatalf("expected alpha-acp removed after sync")
	}

	// Remove all custom harnesses.
	reg.SyncCustomHarnesses(nil, stateDir)
	close(done)
	wg.Wait()

	if _, err := reg.Get("beta-acp"); err == nil {
		t.Fatalf("expected beta-acp removed")
	}
}

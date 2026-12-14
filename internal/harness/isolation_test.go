package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bot-hub/internal/config"
)

func TestResolveHarnessStateRoot(t *testing.T) {
	if got, want := resolveHarnessStateRoot(&config.HubConfig{StateFile: "/tmp/hub/state/hub.db"}), filepath.Join("/tmp/hub/state", "harnesses"); got != want {
		t.Fatalf("StateFile resolved %q, want %q", got, want)
	}
	if got, want := resolveHarnessStateRoot(&config.HubConfig{ProjectRoot: "/tmp/hub2"}), filepath.Join("/tmp/hub2", "state", "harnesses"); got != want {
		t.Fatalf("ProjectRoot resolved %q, want %q", got, want)
	}
	for _, cfg := range []*config.HubConfig{
		nil,
		{},
		{ProjectRoot: string(filepath.Separator)},
		{StateFile: filepath.Join(string(filepath.Separator), "sessions.json")},
	} {
		got := resolveHarnessStateRoot(cfg)
		if !strings.HasSuffix(got, filepath.Join("pebble", "harnesses")) {
			t.Fatalf("fallback root %q should end with pebble/harnesses", got)
		}
		gotOC := resolveOpenCodeDBPath(cfg)
		if !strings.HasSuffix(gotOC, filepath.Join("pebble", "opencode.db")) {
			t.Fatalf("fallback opencode db %q should end with pebble/opencode.db", gotOC)
		}
	}
}

func TestFilterCodexConfigTOML(t *testing.T) {
	raw := strings.Join([]string{
		`model_provider = "custom"`,
		`model = "gpt-5.4"`,
		`notify = [`,
		`  "sh",`,
		`  "-c", "echo hi"`,
		`]`,
		`codex_hooks = true`,
		``,
		`[model_providers.custom]`,
		`name = "Magpie"`,
		`base_url = "http://127.0.0.1:4096/v1"`,
		``,
		`[features]`,
		`codex_hooks = true`,
		`memories = true`,
		`plugins = true`,
		`fast_mode = true`,
		``,
		`[tui]`,
		`theme = "dark"`,
		``,
		`[projects."/Users/test/repo"]`,
		`trust_level = "trusted"`,
		``,
		`[hooks]`,
		`on_turn = "orca"`,
		``,
		`[plugins.foo]`,
		`enabled = true`,
		``,
		`[mcp_servers.pebble]`,
		`command = "/old/pebble"`,
		``,
		`[mcp_servers.bot-hub]`,
		`command = "/old/bot-hub"`,
		``,
		`[mcp_servers.github]`,
		`command = "npx"`,
		`args = ["-y", "github-mcp"]`,
		``,
		`[profiles.fast]`,
		`model = "gpt-5.3-codex"`,
	}, "\n")

	normal := filterCodexConfigTOML(raw, true)
	for _, want := range []string{
		`model_provider = "custom"`,
		`model = "gpt-5.4"`,
		`[model_providers.custom]`,
		`base_url = "http://127.0.0.1:4096/v1"`,
		`fast_mode = true`,
		`[mcp_servers.github]`,
		`[profiles.fast]`,
	} {
		if !strings.Contains(normal, want) {
			t.Fatalf("normal filtered config missing %q:\n%s", want, normal)
		}
	}
	for _, forbidden := range []string{
		`notify`,
		`echo hi`,
		`codex_hooks`,
		`memories = true`,
		`[tui]`,
		`[projects.`,
		`[hooks]`,
		`[plugins.foo]`,
		`[mcp_servers.pebble]`,
		`[mcp_servers.bot-hub]`,
	} {
		if strings.Contains(normal, forbidden) {
			t.Fatalf("normal filtered config leaked %q:\n%s", forbidden, normal)
		}
	}

	strict := filterCodexConfigTOML(raw, false)
	if !strings.Contains(strict, `[model_providers.custom]`) || !strings.Contains(strict, `model_provider = "custom"`) {
		t.Fatalf("strict filtered config must retain provider routing:\n%s", strict)
	}
	if strings.Contains(strict, `mcp_servers`) || strings.Contains(strict, `github`) {
		t.Fatalf("strict filtered config must strip all mcp_servers:\n%s", strict)
	}
}

func TestFilterQoderSettingsJSON(t *testing.T) {
	raw := []byte(`{
		"hooks": {"PreToolUse": [{"command": "orca"}]},
		"plugins": {"demo": true},
		"mcpServers": {
			"pebble": {"command": "old"},
			"bot-hub": {"command": "legacy"},
			"magpie": {"url": "http://127.0.0.1:4096/mcp"}
		}
	}`)

	normal := string(filterQoderSettingsJSON(raw, true))
	if !strings.Contains(normal, `"magpie"`) {
		t.Fatalf("normal qoder settings missing user MCP server:\n%s", normal)
	}
	for _, forbidden := range []string{`"hooks"`, `"plugins"`, `"pebble"`, `"bot-hub"`} {
		if strings.Contains(normal, forbidden) {
			t.Fatalf("normal qoder settings leaked %s:\n%s", forbidden, normal)
		}
	}

	strict := strings.TrimSpace(string(filterQoderSettingsJSON(raw, false)))
	if strict != "{}" {
		t.Fatalf("strict qoder settings = %q, want {}", strict)
	}
}

func TestAgyIsolationPersistentStrictAndProbe(t *testing.T) {
	acquireShellSlot(t)
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostCfg := filepath.Join(fakeHome, ".gemini", "config")
	hostCLI := filepath.Join(fakeHome, ".gemini", "antigravity-cli")
	for _, d := range []string{
		filepath.Join(hostCfg, "skills", "s1"),
		filepath.Join(hostCfg, "agents"),
		filepath.Join(hostCfg, "plugins", "heavy"),
		hostCLI,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(hostCfg, "GEMINI.md"), []byte("# Host Rules\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostCfg, "skills", "s1", "SKILL.md"), []byte("---\nname: s1\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostCfg, "agents", "a1.md"), []byte("# Agent\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostCfg, "mcp_config.json"), []byte(`{"mcpServers":{"host-mcp":{"command":"echo"}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(hostCfg, "hooks.json"), []byte(`{"orca":{}}`), 0o644)
	_ = os.WriteFile(filepath.Join(hostCfg, "config.json"), []byte(`{"plugins":{"heavy":{"enabled":true}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(hostCLI, "antigravity-oauth-token"), []byte("tok-data"), 0o600)

	t.Setenv("HOME", fakeHome)
	t.Setenv("PEBBLE_AGY_GEMINI_DIR", "")
	t.Setenv("AGY_GEMINI_DIR", "")

	launchLog := filepath.Join(tmp, "agy-launch.log")
	fakeAgy := filepath.Join(tmp, "agy")
	script := `#!/bin/sh
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then
  echo "Agent Client Protocol"
  exit 0
fi
gdir=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "--gemini-dir" ]; then
    gdir="$arg"
  fi
  prev="$arg"
done
has_gemini=$(test -e "$gdir/config/GEMINI.md" && echo yes || echo no)
has_hooks=$(test -e "$gdir/config/hooks.json" && echo yes || echo no)
has_plugins=$(test -e "$gdir/config/plugins" && echo yes || echo no)
has_tok=$(test -e "$gdir/pebble-acp/antigravity-oauth-token" && echo yes || echo no)
mcp_raw=$(tr -d '\n' < "$gdir/config/mcp_config.json" 2>/dev/null || true)
cfg_raw=$(tr -d '\n' < "$gdir/config/config.json" 2>/dev/null || true)
printf 'ARGS=%s|GDIR=%s|GEMINI=%s|HOOKS=%s|PLUGINS=%s|TOK=%s|MCP=%s|CFG=%s\n' "$*" "$gdir" "$has_gemini" "$has_hooks" "$has_plugins" "$has_tok" "$mcp_raw" "$cfg_raw" >> "` + launchLog + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/resume"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"probe-s1"}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"probe-s1"}}\n' "$id"
      ;;
    *'"method":"session/set_mode"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	stateDir := filepath.Join(tmp, "state", "harnesses", "agy")
	h := NewAgyHarnessWithStateDir(stateDir)
	h.binary = fakeAgy
	h.acpSupported = map[string]bool{fakeAgy: true}
	defer h.Close()

	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "b-agy", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Prompt: "normal",
	}); err != nil {
		t.Fatalf("normal agy turn: %v", err)
	}

	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "b-agy", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Ephemeral: true,
		Prompt:    "strict computer_use",
		MCPEnv:    map[string]string{"PEBBLE_MCP_ROLE": "computer_use"},
	}); err != nil {
		t.Fatalf("strict agy turn: %v", err)
	}

	probeWS := filepath.Join(tmp, "pebble-cache-probe-agy")
	_ = os.MkdirAll(probeWS, 0o755)
	resP1, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cache-probe", Workspace: probeWS, PermissionMode: config.PermissionModePlan},
		NoPool:    true,
		ProbeMode: true,
		Prompt:    "probe 1",
	})
	if err != nil {
		t.Fatalf("probe turn 1: %v", err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cache-probe", Workspace: probeWS, PermissionMode: config.PermissionModePlan},
		SessionID: resP1.SessionID,
		NoPool:    true,
		ProbeMode: true,
		Prompt:    "probe 2",
	}); err != nil {
		t.Fatalf("probe turn 2: %v", err)
	}

	rawLog, err := os.ReadFile(launchLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawLog)), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 launches, got %d:\n%s", len(lines), rawLog)
	}

	if !strings.Contains(lines[0], "GDIR="+stateDir+"|") ||
		!strings.Contains(lines[0], "--app-data-dir pebble-acp") ||
		!strings.Contains(lines[0], "GEMINI=yes|HOOKS=no|PLUGINS=no|TOK=yes") ||
		!strings.Contains(lines[0], "host-mcp") ||
		strings.Contains(lines[0], "heavy") {
		t.Fatalf("unexpected normal agy launch:\n%s", lines[0])
	}

	var strictDir string
	for _, part := range strings.Split(lines[1], "|") {
		if strings.HasPrefix(part, "GDIR=") {
			strictDir = strings.TrimPrefix(part, "GDIR=")
		}
	}
	if strictDir == "" || strictDir == stateDir ||
		!strings.Contains(lines[1], "GEMINI=no|HOOKS=no|PLUGINS=no|TOK=yes") ||
		strings.Contains(lines[1], "host-mcp") {
		t.Fatalf("unexpected strict agy launch:\n%s", lines[1])
	}
	if _, err := os.Stat(strictDir); !os.IsNotExist(err) {
		t.Fatalf("expected strict temp agy dir %q cleaned up, stat err=%v", strictDir, err)
	}

	wantProbeDir := filepath.Join(probeWS, ".pebble-probe-agy")
	for i := 2; i <= 3; i++ {
		if !strings.Contains(lines[i], "GDIR="+wantProbeDir+"|") ||
			!strings.Contains(lines[i], "GEMINI=no|HOOKS=no|PLUGINS=no|TOK=yes") ||
			strings.Contains(lines[i], "host-mcp") {
			t.Fatalf("unexpected probe turn %d agy launch:\n%s", i-1, lines[i])
		}
	}
}

func TestCodexIsolationPersistentStrictProbeMCPAndResumeError(t *testing.T) {
	acquireShellSlot(t)
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostCodex := filepath.Join(fakeHome, ".codex")
	if err := os.MkdirAll(filepath.Join(hostCodex, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(hostCodex, "auth.json"), []byte(`{"token":"host"}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostCodex, "hooks.json"), []byte(`{"orca":true}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostCodex, "memories_1.sqlite"), []byte("host-mem"), 0o600)
	_ = os.WriteFile(filepath.Join(hostCodex, "config.toml"), []byte(strings.Join([]string{
		`model_provider = "custom"`,
		`[model_providers.custom]`,
		`base_url = "http://127.0.0.1:4096/v1"`,
		`[mcp_servers.user_tool]`,
		`command = "user-mcp"`,
		`[hooks]`,
		`on_turn = "orca"`,
		`[tui]`,
		`theme = "light"`,
	}, "\n")+"\n"), 0o600)

	t.Setenv("HOME", fakeHome)
	t.Setenv("CODEX_HOME", "")

	logFile := filepath.Join(tmp, "codex-iso.log")
	fakeCodex := filepath.Join(tmp, "codex")
	script := `#!/bin/sh
if [ "$1" = "app-server" ] && [ "$2" = "--help" ]; then
  echo "Usage: codex app-server --stdio"
  exit 0
fi
has_auth=$(test -e "$CODEX_HOME/auth.json" && echo yes || echo no)
has_hooks=$(test -e "$CODEX_HOME/hooks.json" && echo yes || echo no)
has_mem=$(test -e "$CODEX_HOME/memories_1.sqlite" && echo yes || echo no)
has_skills=$(test -e "$CODEX_HOME/skills" && echo yes || echo no)
cfg_raw=$(tr '\n' ';' < "$CODEX_HOME/config.toml" 2>/dev/null || true)
printf 'HOME=%s|ARGS=%s|TOK=%s|AUTH=%s|HOOKS=%s|MEM=%s|SKILLS=%s|CFG=%s\n' "$CODEX_HOME" "$*" "$PEBBLE_API_TOKEN" "$has_auth" "$has_hooks" "$has_mem" "$has_skills" "$cfg_raw" >> "` + logFile + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/resume"'*)
      if printf '%s' "$line" | grep -q "missing-rollout"; then
        printf '{"id":%s,"error":{"code":-32600,"message":"no rollout found for thread id missing-rollout"}}\n' "$id"
      else
        printf '{"id":%s,"result":{"thread":{"id":"th-probe-1"}}}\n' "$id"
      fi
      ;;
    *'"method":"thread/start"'*)
      printf '{"id":%s,"result":{"thread":{"id":"th-probe-1"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      printf '{"id":%s,"result":{"turn":{"id":"t1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"item/agentMessage/delta","params":{"threadId":"th-probe-1","delta":"ok"}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-probe-1","turn":{"id":"t1","status":"completed"}}}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(fakeCodex, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	stateDir := filepath.Join(tmp, "state", "harnesses", "codex")
	h := NewCodexHarnessWithStateDir(stateDir)
	h.binary = fakeCodex
	h.appServerSupported = map[string]bool{fakeCodex: true}
	defer h.Close()

	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "cx-1", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Prompt:     "normal",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "cx-1"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "pbl_s_codex_secret"},
	}); err != nil {
		t.Fatalf("normal codex turn: %v", err)
	}

	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "cx-1", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Ephemeral:  true,
		Prompt:     "cu task",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "cx-1"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "pbl_s_cu", "PEBBLE_MCP_ROLE": "computer_use"},
	}); err != nil {
		t.Fatalf("strict computer_use codex turn: %v", err)
	}

	probeWS := filepath.Join(tmp, "pebble-cache-probe-codex")
	_ = os.MkdirAll(probeWS, 0o755)
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cache-probe", Workspace: probeWS, PermissionMode: config.PermissionModePlan},
		NoPool:    true,
		ProbeMode: true,
		Prompt:    "probe 1",
	}); err != nil {
		t.Fatalf("codex probe turn: %v", err)
	}

	_, resumeErr := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cx-missing", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		SessionID: "missing-rollout",
		Prompt:    "hi",
	})
	if resumeErr == nil || !strings.Contains(resumeErr.Error(), `failed to resume session "missing-rollout"`) {
		t.Fatalf("expected failed to resume error on missing rollout, got %v", resumeErr)
	}

	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 3 {
		t.Fatalf("expected at least 3 codex launches, got %d:\n%s", len(lines), raw)
	}

	if !strings.Contains(lines[0], "HOME="+stateDir+"|") ||
		!strings.Contains(lines[0], "TOK=pbl_s_codex_secret|") ||
		!strings.Contains(lines[0], "AUTH=yes|HOOKS=no|MEM=no|SKILLS=yes|") ||
		!strings.Contains(lines[0], "mcp_servers.pebble.env_vars=[\"PEBBLE_API_TOKEN\"]") ||
		strings.Contains(lines[0], "ARGS=app-server --stdio -c mcp_servers.pebble.command=\"/usr/local/bin/pebble\" -c mcp_servers.pebble.args=[\"mcp\", \"--bot-id\", \"cx-1\"] -c mcp_servers.pebble.tool_timeout_sec=3600 -c mcp_servers.pebble.env_vars=[\"PEBBLE_API_TOKEN\"]") == false ||
		strings.Contains(strings.Split(lines[0], "|TOK=")[0], "pbl_s_codex_secret") ||
		!strings.Contains(lines[0], "[model_providers.custom]") ||
		!strings.Contains(lines[0], "[mcp_servers.user_tool]") ||
		strings.Contains(lines[0], "[hooks]") ||
		strings.Contains(lines[0], "[tui]") {
		t.Fatalf("unexpected normal codex launch:\n%s", lines[0])
	}

	var strictHome string
	for _, part := range strings.Split(lines[1], "|") {
		if strings.HasPrefix(part, "HOME=") {
			strictHome = strings.TrimPrefix(part, "HOME=")
		}
	}
	if strictHome == "" || strictHome == stateDir ||
		!strings.Contains(lines[1], "AUTH=yes|HOOKS=no|MEM=no|SKILLS=no|") ||
		!strings.Contains(lines[1], "[model_providers.custom]") ||
		strings.Contains(lines[1], "user_tool") {
		t.Fatalf("unexpected strict codex launch:\n%s", lines[1])
	}
	if _, err := os.Stat(strictHome); !os.IsNotExist(err) {
		t.Fatalf("expected strict codex temp dir %q cleaned up, stat err=%v", strictHome, err)
	}

	wantProbeHome := filepath.Join(probeWS, ".pebble-probe-codex")
	if !strings.Contains(lines[2], "HOME="+wantProbeHome+"|") ||
		strings.Contains(lines[2], "mcp_servers.pebble") ||
		strings.Contains(lines[2], "user_tool") {
		t.Fatalf("unexpected probe codex launch:\n%s", lines[2])
	}
}

func TestClaudeParameterLevelIsolation(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	argsLog := filepath.Join(tmp, "claude-args.log")
	fakeClaude := filepath.Join(tmp, "claude")
	script := `#!/bin/sh
echo "ARGS:$*" >> "` + argsLog + `"
while IFS= read -r line; do
  echo '{"type":"result","subtype":"success","session_id":"cl-iso-1","result":"ok","is_error":false}'
done
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := NewClaudeHarness()
	h.binary = fakeClaude
	defer h.Close()

	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "cl-1", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Prompt:     "normal",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp"},
	}); err != nil {
		t.Fatalf("normal claude turn: %v", err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "cl-1", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Ephemeral:  true,
		Prompt:     "cu",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp"},
		MCPEnv:     map[string]string{"PEBBLE_MCP_ROLE": "computer_use"},
	}); err != nil {
		t.Fatalf("computer_use claude turn: %v", err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "cl-1", Workspace: ws, PermissionMode: config.PermissionModePlan},
		Ephemeral: true,
		TextOnly:  true,
		Prompt:    "text",
	}); err != nil {
		t.Fatalf("textOnly claude turn: %v", err)
	}

	raw, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 claude runs, got %d:\n%s", len(lines), raw)
	}
	for i, ln := range lines {
		if !strings.Contains(ln, `--settings {"disableAllHooks":true}`) {
			t.Fatalf("run %d missing --settings disableAllHooks:\n%s", i+1, ln)
		}
	}
	if strings.Contains(lines[0], "--strict-mcp-config") {
		t.Fatalf("normal run must keep host MCPs unless strict:\n%s", lines[0])
	}
	if !strings.Contains(lines[1], "--strict-mcp-config") {
		t.Fatalf("computer_use run must enforce --strict-mcp-config:\n%s", lines[1])
	}
	if !strings.Contains(lines[2], "--strict-mcp-config") || !strings.Contains(lines[2], "--disable-slash-commands") {
		t.Fatalf("TextOnly run missing strict flags:\n%s", lines[2])
	}
}

func TestQoderConfigDirIsolation(t *testing.T) {
	acquireShellSlot(t)
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostQoder := filepath.Join(fakeHome, ".qoder")
	for _, d := range []string{
		filepath.Join(hostQoder, ".auth"),
		filepath.Join(hostQoder, ".models"),
		filepath.Join(hostQoder, "skills"),
		filepath.Join(hostQoder, "plugins"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(hostQoder, ".auth", "cred.json"), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostQoder, ".models", "catalog.json"), []byte(`[]`), 0o600)
	_ = os.WriteFile(filepath.Join(hostQoder, "AGENTS.md"), []byte("# Host Qoder\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostQoder, "settings.json"), []byte(`{"hooks":{"PreToolUse":[]},"plugins":{"p":true},"mcpServers":{"magpie":{"url":"http://127.0.0.1/mcp"}}}`), 0o600)

	t.Setenv("HOME", fakeHome)
	t.Setenv("QODER_CONFIG_DIR", "")

	logFile := filepath.Join(tmp, "qoder.log")
	fakeQoder := filepath.Join(tmp, "qoder")
	script := `#!/bin/sh
cdir=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "--config-dir" ]; then
    cdir="$arg"
  fi
  prev="$arg"
done
has_auth=$(test -e "$cdir/.auth" && echo yes || echo no)
has_models=$(test -e "$cdir/.models" && echo yes || echo no)
has_agents=$(test -e "$cdir/AGENTS.md" && echo yes || echo no)
has_plugins=$(test -e "$cdir/plugins" && echo yes || echo no)
set_raw=$(tr -d '\n' < "$cdir/settings.json" 2>/dev/null || true)
printf 'CDIR=%s|AUTH=%s|MODELS=%s|AGENTS=%s|PLUGINS=%s|SET=%s\n' "$cdir" "$has_auth" "$has_models" "$has_agents" "$has_plugins" "$set_raw" >> "` + logFile + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"qd-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeQoder, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	stateDir := filepath.Join(tmp, "state", "harnesses", "qoder")
	h := NewQoderHarnessWithStateDir(stateDir)
	h.opts.Binaries = []string{fakeQoder}
	t.Setenv("QODER_BIN", fakeQoder)
	defer h.Close()

	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "qd-1", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Prompt: "normal",
	}); err != nil {
		t.Fatalf("normal qoder turn: %v", err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "qd-1", Workspace: ws, PermissionMode: config.PermissionModeAuto},
		Ephemeral: true,
		Prompt:    "strict",
		MCPEnv:    map[string]string{"PEBBLE_MCP_ROLE": "computer_use"},
	}); err != nil {
		t.Fatalf("strict qoder turn: %v", err)
	}

	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 qoder launches, got %d:\n%s", len(lines), raw)
	}
	if !strings.Contains(lines[0], "CDIR="+stateDir+"|AUTH=yes|MODELS=yes|AGENTS=yes|PLUGINS=no|") ||
		!strings.Contains(lines[0], "magpie") ||
		strings.Contains(lines[0], "hooks") {
		t.Fatalf("unexpected normal qoder launch:\n%s", lines[0])
	}
	var strictDir string
	for _, part := range strings.Split(lines[1], "|") {
		if strings.HasPrefix(part, "CDIR=") {
			strictDir = strings.TrimPrefix(part, "CDIR=")
		}
	}
	if strictDir == "" || strictDir == stateDir ||
		!strings.Contains(lines[1], "AUTH=yes|MODELS=yes|AGENTS=no|PLUGINS=no|") ||
		strings.Contains(lines[1], "magpie") {
		t.Fatalf("unexpected strict qoder launch:\n%s", lines[1])
	}
	if _, err := os.Stat(strictDir); !os.IsNotExist(err) {
		t.Fatalf("expected strict qoder dir %q cleaned up, stat err=%v", strictDir, err)
	}
}

func TestPiStrictIsolationAndStateSessions(t *testing.T) {
	acquireShellSlot(t)
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostPi := filepath.Join(fakeHome, ".pi", "agent")
	for _, d := range []string{
		filepath.Join(hostPi, "extensions"),
		filepath.Join(hostPi, "sessions"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(hostPi, "auth.json"), []byte(`{"k":"v"}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostPi, "models.json"), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostPi, "AGENTS.md"), []byte("# Host Pi\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostPi, "mcp.json"), []byte(`{"mcpServers":{"host-pi":{"command":"echo"}}}`), 0o644)

	t.Setenv("HOME", fakeHome)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", "")

	logFile := filepath.Join(tmp, "pi-iso.log")
	fakePi := filepath.Join(tmp, "pi")
	script := `#!/bin/sh
has_auth=$(test -e "$PI_CODING_AGENT_DIR/auth.json" && echo yes || echo no)
has_ext=$(test -e "$PI_CODING_AGENT_DIR/extensions" && echo yes || echo no)
has_agents=$(test -e "$PI_CODING_AGENT_DIR/AGENTS.md" && echo yes || echo no)
mcp_raw=$(tr -d '\n' < "$PI_CODING_AGENT_DIR/mcp.json" 2>/dev/null || true)
printf 'ARGS=%s|ADIR=%s|AUTH=%s|EXT=%s|AGENTS=%s|MCP=%s\n' "$*" "$PI_CODING_AGENT_DIR" "$has_auth" "$has_ext" "$has_agents" "$mcp_raw" >> "` + logFile + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(fakePi, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	stateDir := filepath.Join(tmp, "state", "harnesses", "pi")
	h := NewPiHarnessWithStateDir(stateDir)
	h.binary = fakePi
	defer h.Close()

	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "pi-1", Workspace: ws},
		Prompt: "normal",
	}); err != nil {
		t.Fatalf("normal pi turn: %v", err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "pi-1", Workspace: ws},
		Ephemeral:  true,
		Prompt:     "cu",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp"},
		MCPEnv:     map[string]string{"PEBBLE_MCP_ROLE": "computer_use"},
	}); err != nil {
		t.Fatalf("strict pi turn: %v", err)
	}

	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 pi launches, got %d:\n%s", len(lines), raw)
	}
	wantSessDir := filepath.Join(stateDir, "sessions")
	if !strings.Contains(lines[0], "--session-dir "+wantSessDir) {
		t.Fatalf("normal pi turn missing isolated --session-dir %s:\n%s", wantSessDir, lines[0])
	}
	var strictDir string
	for _, part := range strings.Split(lines[1], "|") {
		if strings.HasPrefix(part, "ADIR=") {
			strictDir = strings.TrimPrefix(part, "ADIR=")
		}
	}
	if strictDir == "" ||
		!strings.Contains(lines[1], "AUTH=yes|EXT=no|AGENTS=no|") ||
		strings.Contains(lines[1], "host-pi") {
		t.Fatalf("unexpected strict pi launch:\n%s", lines[1])
	}
	var mcpDoc struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	for _, part := range strings.Split(lines[1], "|") {
		if strings.HasPrefix(part, "MCP=") {
			_ = json.Unmarshal([]byte(strings.TrimPrefix(part, "MCP=")), &mcpDoc)
		}
	}
	if mcpDoc.MCPServers["pebble"] == nil || mcpDoc.MCPServers["host-pi"] != nil {
		t.Fatalf("strict pi mcp.json should contain only pebble, got %+v", mcpDoc.MCPServers)
	}
	if _, err := os.Stat(strictDir); !os.IsNotExist(err) {
		t.Fatalf("expected strict pi dir %q cleaned up, stat err=%v", strictDir, err)
	}
}

func TestAgyLegacySingleSessionMigration(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostCLI := filepath.Join(fakeHome, ".gemini", "antigravity-cli")
	for _, d := range []string{
		filepath.Join(hostCLI, "conversations"),
		filepath.Join(hostCLI, "annotations"),
		filepath.Join(hostCLI, "brain", "target-sid"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	secretFile := filepath.Join(tmp, "secret.txt")
	_ = os.WriteFile(secretFile, []byte("do-not-copy"), 0o600)
	_ = os.WriteFile(filepath.Join(hostCLI, "conversations", "target-sid.db"), []byte("legacy-db"), 0o600)
	_ = os.WriteFile(filepath.Join(hostCLI, "conversations", "target-sid.db-wal"), []byte("legacy-wal"), 0o600)
	_ = os.WriteFile(filepath.Join(hostCLI, "conversations", "other-sid.db"), []byte("other-db"), 0o600)
	_ = os.WriteFile(filepath.Join(hostCLI, "annotations", "target-sid.pbtxt"), []byte("title: \"legacy\"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostCLI, "annotations", "other-sid.pbtxt"), []byte("title: \"other\"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostCLI, "brain", "target-sid", "note.txt"), []byte("brain-note"), 0o644)
	_ = os.Symlink(secretFile, filepath.Join(hostCLI, "brain", "target-sid", "outside-link"))
	_ = os.WriteFile(filepath.Join(hostCLI, "conversation_summaries.db"), []byte("all-summaries"), 0o600)

	t.Setenv("HOME", fakeHome)
	t.Setenv("PEBBLE_AGY_GEMINI_DIR", "")
	t.Setenv("AGY_GEMINI_DIR", "")

	stateDir := filepath.Join(tmp, "state", "harnesses", "agy")
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)

	strictHandle, err := prepareAgyGeminiDir(stateDir, RunOptions{
		Bot:       config.BotConfig{ID: "b1", Workspace: ws},
		SessionID: "target-sid",
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("prepare strict agy dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(strictHandle.dir, agyAppDataDir, "conversations", "target-sid.db")); !os.IsNotExist(err) {
		strictHandle.cleanup()
		t.Fatalf("strict mode must not migrate legacy session, stat err=%v", err)
	}
	strictHandle.cleanup()

	probeHandle, err := prepareAgyGeminiDir(stateDir, RunOptions{
		Bot:       config.BotConfig{ID: "b1", Workspace: ws},
		SessionID: "target-sid",
		ProbeMode: true,
	})
	if err != nil {
		t.Fatalf("prepare probe agy dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(probeHandle.dir, agyAppDataDir, "conversations", "target-sid.db")); !os.IsNotExist(err) {
		t.Fatalf("probe mode must not migrate legacy session, stat err=%v", err)
	}

	h, err := prepareAgyGeminiDir(stateDir, RunOptions{
		Bot:       config.BotConfig{ID: "b1", Workspace: ws},
		SessionID: "target-sid",
	})
	if err != nil {
		t.Fatalf("prepare persistent agy dir: %v", err)
	}
	if h.dir != stateDir {
		t.Fatalf("expected dir %q, got %q", stateDir, h.dir)
	}

	appDir := filepath.Join(stateDir, agyAppDataDir)
	for path, want := range map[string]string{
		filepath.Join(appDir, "conversations", "target-sid.db"):     "legacy-db",
		filepath.Join(appDir, "conversations", "target-sid.db-wal"): "legacy-wal",
		filepath.Join(appDir, "annotations", "target-sid.pbtxt"):    "title: \"legacy\"\n",
		filepath.Join(appDir, "brain", "target-sid", "note.txt"):    "brain-note",
	} {
		fi, lerr := os.Lstat(path)
		if lerr != nil {
			t.Fatalf("expected migrated file %s: %v", path, lerr)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("expected regular copied file, got symlink at %s", path)
		}
		got, rerr := os.ReadFile(path)
		if rerr != nil || string(got) != want {
			t.Fatalf("unexpected content at %s: got=%q err=%v", path, string(got), rerr)
		}
	}

	for _, forbidden := range []string{
		filepath.Join(appDir, "brain", "target-sid", "outside-link"),
		filepath.Join(appDir, "conversations", "other-sid.db"),
		filepath.Join(appDir, "annotations", "other-sid.pbtxt"),
		filepath.Join(appDir, "conversation_summaries.db"),
	} {
		if _, serr := os.Lstat(forbidden); !os.IsNotExist(serr) {
			t.Fatalf("unexpected file copied into isolated state dir: %s (err=%v)", forbidden, serr)
		}
	}

	dstDB := filepath.Join(appDir, "conversations", "target-sid.db")
	_ = os.WriteFile(dstDB, []byte("newer-isolated-db"), 0o600)
	_ = os.WriteFile(filepath.Join(hostCLI, "conversations", "target-sid.db"), []byte("stale-host-db"), 0o600)
	if _, err := prepareAgyGeminiDir(stateDir, RunOptions{
		Bot:       config.BotConfig{ID: "b1", Workspace: ws},
		SessionID: "target-sid",
	}); err != nil {
		t.Fatalf("second prepare agy dir: %v", err)
	}
	gotDB, err := os.ReadFile(dstDB)
	if err != nil || string(gotDB) != "newer-isolated-db" {
		t.Fatalf("existing isolated session must not be overwritten, got=%q err=%v", string(gotDB), err)
	}
}

func TestAgyHasRuntimeSession(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostCLI := filepath.Join(fakeHome, ".gemini", "antigravity-cli", "conversations")
	stateDir := filepath.Join(tmp, "state", "harnesses", "agy")
	isoConv := filepath.Join(stateDir, agyAppDataDir, "conversations")
	overrideDir := filepath.Join(tmp, "override")
	overrideConv := filepath.Join(overrideDir, agyAppDataDir, "conversations")
	for _, d := range []string{hostCLI, isoConv, overrideConv} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(hostCLI, "host-only.db"), []byte("h"), 0o600)
	_ = os.WriteFile(filepath.Join(isoConv, "iso-db.db"), []byte("d"), 0o600)
	_ = os.WriteFile(filepath.Join(isoConv, "iso-pb.pb"), []byte("p"), 0o600)
	_ = os.WriteFile(filepath.Join(overrideConv, "ovr-sid.db"), []byte("o"), 0o600)

	t.Setenv("HOME", fakeHome)
	t.Setenv("AGY_BIN", "")
	t.Setenv("PEBBLE_AGY_GEMINI_DIR", "")
	t.Setenv("AGY_GEMINI_DIR", "")

	fakeBin := filepath.Join(tmp, "agy")
	fakeStreamBin := filepath.Join(tmp, "stream-agy")
	_ = os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o755)
	_ = os.WriteFile(fakeStreamBin, []byte("#!/bin/sh\n"), 0o755)

	h := NewAgyHarnessWithStateDir(stateDir)
	h.binary = fakeBin
	h.acpSupported = map[string]bool{fakeBin: true}
	bot := config.BotConfig{ID: "b-agy", Workspace: filepath.Join(tmp, "ws")}

	if h.HasRuntimeSession(bot, "missing-sid") {
		t.Fatal("expected false for missing session")
	}
	for _, bad := range []string{"", ".", "..", "../escape", "a/b", `a\b`} {
		if h.HasRuntimeSession(bot, bad) {
			t.Fatalf("expected false for invalid session id %q", bad)
		}
	}
	if !h.HasRuntimeSession(bot, "host-only") {
		t.Fatal("expected true when session exists in legacy host dir")
	}
	if !h.HasRuntimeSession(bot, "iso-db") {
		t.Fatal("expected true when .db exists in isolated dir")
	}
	if !h.HasRuntimeSession(bot, "iso-pb") {
		t.Fatal("expected true when .pb exists in isolated dir")
	}

	t.Setenv("PEBBLE_AGY_GEMINI_DIR", overrideDir)
	if !h.HasRuntimeSession(bot, "ovr-sid") {
		t.Fatal("expected true when session exists in PEBBLE_AGY_GEMINI_DIR")
	}
	if h.HasRuntimeSession(bot, "iso-db") {
		t.Fatal("expected false for isolated session when PEBBLE_AGY_GEMINI_DIR overrides")
	}
	t.Setenv("PEBBLE_AGY_GEMINI_DIR", "")

	hStream := &AgyHarness{
		binary:       fakeStreamBin,
		stateDir:     stateDir,
		acpSupported: map[string]bool{fakeStreamBin: false},
	}
	if !hStream.HasRuntimeSession(bot, "missing-sid") {
		t.Fatal("expected true when agy ACP is known unsupported (legacy stream mode)")
	}
}

package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResolveHarnessStateRoot(t *testing.T) {
	if got, want := resolveHarnessStateRoot(&config.HubConfig{StateFile: "/tmp/hub/state/hub.db"}), filepath.Join("/tmp/hub/state", "harnesses"); got != want {
		t.Fatalf("StateFile resolved %q, want %q", got, want)
	}
	if got, want := resolveHarnessStateRoot(&config.HubConfig{ProjectRoot: "/tmp/hub2"}), filepath.Join("/tmp/hub2", "state", "harnesses"); got != want {
		t.Fatalf("ProjectRoot resolved %q, want %q", got, want)
	}
	for _, cfg := range []*config.HubConfig{nil, {}, {ProjectRoot: string(filepath.Separator)}, {StateFile: filepath.Join(string(filepath.Separator), "sessions.json")}} {
		got := resolveHarnessStateRoot(cfg)
		tbFailIf(t, !strings.HasSuffix(got, filepath.Join("pebble", "harnesses")), "fallback root %q should end with pebble/harnesses", got)
		gotOC := resolveOpenCodeDBPath(cfg)
		tbFailIf(t, !strings.HasSuffix(gotOC, filepath.Join("pebble", "opencode.db")), "fallback opencode db %q should end with pebble/opencode.db", gotOC)
	}
}
func TestFilterCodexConfigTOML(t *testing.T) {
	raw := strings.Join([]string{`model_provider = "custom"`, `model = "gpt-5.4"`, `notify = [`, `  "sh",`, `  "-c", "echo hi"`, `]`, `codex_hooks = true`, ``, `[model_providers.custom]`, `name = "Magpie"`, `base_url = "http://127.0.0.1:4096/v1"`, ``, `[web_search]`, `mode = "live"`, ``, `[tools.web_search]`, `enabled = true`, ``, `[tools.shell]`, `allow = true`, ``, `[sandbox_workspace_write]`, `writable_roots = ["/"]`, ``, `[features]`, `codex_hooks = true`, `memories = true`, `plugins = true`, `apps = true`, `fast_mode = true`, ``, `[tui]`, `theme = "dark"`, ``, `[projects."/Users/test/repo"]`, `trust_level = "trusted"`, ``, `[hooks]`, `on_turn = "orca"`, ``, `[plugins.foo]`, `enabled = true`, ``, `[memories]`, `enabled = true`, ``, `[memory]`, `enabled = true`, ``, `[apps]`, `enabled = true`, ``, `[mcp_servers.pebble]`, `command = "/old/pebble"`, ``, `[mcp_servers.bot-hub]`, `command = "/old/bot-hub"`, ``, `[mcp_servers.github]`, `command = "npx"`, `args = ["-y", "github-mcp"]`, ``, `[profiles.fast]`, `model = "gpt-5.3-codex"`}, "\n")
	normal := filterCodexConfigTOML(raw, true)
	for _, want := range []string{`model_provider = "custom"`, `model = "gpt-5.4"`, `[model_providers.custom]`, `base_url = "http://127.0.0.1:4096/v1"`, `[web_search]`, `mode = "live"`, `[tools.web_search]`, `fast_mode = true`, `[mcp_servers.github]`, `[profiles.fast]`} {
		tbFailIf(t, !strings.Contains(normal, want), "normal filtered config missing %q:\n%s", want, normal)
	}
	for _, forbidden := range []string{`notify`, `echo hi`, `codex_hooks`, `memories = true`, `[tui]`, `[projects.`, `[hooks]`, `[plugins.foo]`, `[memories]`, `[memory]`, `[apps]`, `[tools.shell]`, `[sandbox_workspace_write]`, `[mcp_servers.pebble]`, `[mcp_servers.bot-hub]`} {
		tbFailIf(t, strings.Contains(normal, forbidden), "normal filtered config leaked %q:\n%s", forbidden, normal)
	}
	strict := filterCodexConfigTOML(raw, false)
	tbFailIf(t, !strings.Contains(strict, `[model_providers.custom]`) || !strings.Contains(strict, `model_provider = "custom"`) || !strings.Contains(strict, `[web_search]`), "strict filtered config must retain provider routing and web_search:\n%s", strict)
	tbFailIf(t, strings.Contains(strict, `mcp_servers`) || strings.Contains(strict, `github`), "strict filtered config must strip all mcp_servers:\n%s", strict)
}
func TestFilterQoderSettingsJSON(t *testing.T) {
	raw := []byte(`{
		"hooks": {"PreToolUse": [{"command": "orca"}]},
		"plugins": {"demo": true},
		"memories": {"enabled": true},
		"apps": {"demo": true},
		"projects": {"p1": {}},
		"api_key": "secret-123",
		"webSearch": true,
		"features": {"nativeSearch": true},
		"mcpServers": {
			"pebble": {"command": "old"},
			"bot-hub": {"command": "legacy"},
			"magpie": {"url": "http://127.0.0.1:4096/mcp"}
		}
	}`)
	normal := string(filterQoderSettingsJSON(raw, true))
	for _, want := range []string{`"magpie"`, `"webSearch": true`, `"nativeSearch": true`} {
		tbFailIf(t, !strings.Contains(normal, want), "normal qoder settings missing %s:\n%s", want, normal)
	}
	for _, forbidden := range []string{`"hooks"`, `"plugins"`, `"memories"`, `"apps"`, `"projects"`, `"api_key"`, `"pebble"`, `"bot-hub"`} {
		tbFailIf(t, strings.Contains(normal, forbidden), "normal qoder settings leaked %s:\n%s", forbidden, normal)
	}
	strict := strings.TrimSpace(string(filterQoderSettingsJSON(raw, false)))
	tbFailIf(t, strict != "{}", "strict qoder settings = %q, want {}", strict)
}
func TestAgyConfigJSONMergeAndStrict(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostCfg := filepath.Join(fakeHome, ".gemini", "config")
	tbMust(t, os.MkdirAll(hostCfg, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(hostCfg, "config.json"), []byte(`{
		"googleSearch": true,
		"theme": "dark",
		"plugins": {"heavy": {"enabled": true}},
		"hooks": {"onTurn": "bad"},
		"mcpServers": {"host": {"command": "echo"}},
		"oauth": {"token": "secret"}
	}`), 0o600))
	t.Setenv("HOME", fakeHome)
	t.Setenv("PEBBLE_AGY_GEMINI_DIR", "")
	t.Setenv("AGY_GEMINI_DIR", "")

	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	inheritState := filepath.Join(tmp, "state-inherit")
	tbMust(t, os.MkdirAll(filepath.Join(inheritState, "config"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(inheritState, "config", "config.json"), []byte(`{"localFlag": true}`), 0o600))
	hInherit, err := prepareAgyGeminiDir(inheritState, RunOptions{Bot: config.BotConfig{ID: "b-inherit", Workspace: ws}, InheritHostConfig: true})
	tbMust(t, err)
	defer hInherit.cleanup()
	gotInherit := string(tbVal(os.ReadFile(filepath.Join(hInherit.dir, "config", "config.json")))(t))
	for _, want := range []string{`"googleSearch": true`, `"theme": "dark"`, `"localFlag": true`} {
		tbFailIf(t, !strings.Contains(gotInherit, want), "inherit agy config.json missing %s:\n%s", want, gotInherit)
	}
	for _, forbidden := range []string{`"plugins"`, `"hooks"`, `"mcpServers"`, `"oauth"`, `"secret"`} {
		tbFailIf(t, strings.Contains(gotInherit, forbidden), "inherit agy config.json leaked %s:\n%s", forbidden, gotInherit)
	}
	gotMCP := strings.TrimSpace(string(tbVal(os.ReadFile(filepath.Join(hInherit.dir, "config", "mcp_config.json")))(t)))
	tbFailIf(t, gotMCP != `{"mcpServers":{}}`, "inherit agy mcp_config.json = %s, want empty mcpServers", gotMCP)

	strictState := filepath.Join(tmp, "state-strict")
	hStrict, err := prepareAgyGeminiDir(strictState, RunOptions{Bot: config.BotConfig{ID: "b-strict", Workspace: ws}, InheritHostConfig: false})
	tbMust(t, err)
	defer hStrict.cleanup()
	gotStrict := strings.TrimSpace(string(tbVal(os.ReadFile(filepath.Join(hStrict.dir, "config", "config.json")))(t)))
	tbFailIf(t, gotStrict != "{}", "strict agy config.json = %q, want {}", gotStrict)
}
func TestAgyIsolationPersistentStrictAndProbe(t *testing.T) {
	acquireShellSlot(t)
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostCfg, hostCLI := filepath.Join(fakeHome, ".gemini", "config"), filepath.Join(fakeHome, ".gemini", "antigravity-cli")
	for _, d := range []string{filepath.Join(hostCfg, "skills", "s1"), filepath.Join(hostCfg, "agents"), filepath.Join(hostCfg, "plugins", "heavy"), hostCLI} {
		tbMust(t, os.MkdirAll(d, 0o755))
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
	launchLog, fakeAgy := filepath.Join(tmp, "agy-launch.log"), filepath.Join(tmp, "agy")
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
      printf 'SESSION_RPC=%s\n' "$line" >> "` + launchLog + `"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"probe-s1"}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf 'SESSION_RPC=%s\n' "$line" >> "` + launchLog + `"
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
	tbMust(t, os.WriteFile(fakeAgy, []byte(script), 0o755))
	stateDir := filepath.Join(tmp, "state", "harnesses", "agy")
	h := NewAgyHarnessWithStateDir(stateDir)
	h.binary, h.acpSupported = fakeAgy, map[string]bool{fakeAgy: true}
	defer h.Close()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b-agy", Workspace: ws, PermissionMode: config.PermissionModeAuto}, Prompt: "normal"})), "normal agy turn: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b-agy", Workspace: ws, PermissionMode: config.PermissionModeAuto}, Ephemeral: true, Prompt: "strict computer_use", MCPEnv: map[string]string{"PEBBLE_MCP_ROLE": "computer_use"}})), "strict agy turn: %v")
	probeWS := filepath.Join(tmp, "pebble-cache-probe-agy")
	_ = os.MkdirAll(probeWS, 0o755)
	resP1, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cache-probe", Workspace: probeWS, PermissionMode: config.PermissionModePlan}, NoPool: true, ProbeMode: true, Prompt: "probe 1"})
	tbFailIf(t, err != nil, "probe turn 1: %v", err)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cache-probe", Workspace: probeWS, PermissionMode: config.PermissionModePlan}, SessionID: resP1.SessionID, NoPool: true, ProbeMode: true, Prompt: "probe 2"})), "probe turn 2: %v")
	rawLog, err := os.ReadFile(launchLog)
	tbMust(t, err)
	var launchLines, rpcLines []string
	for _, line := range strings.Split(strings.TrimSpace(string(rawLog)), "\n") {
		if strings.HasPrefix(line, "SESSION_RPC=") {
			rpcLines = append(rpcLines, line)
		} else if line != "" {
			launchLines = append(launchLines, line)
		}
	}
	tbFailIf(t, len(launchLines) != 4 || len(rpcLines) != 4, "expected 4 launches and 4 session RPCs, got %d/%d:\n%s", len(launchLines), len(rpcLines), rawLog)
	if !strings.Contains(launchLines[0], "GDIR="+stateDir+"|") || !strings.Contains(launchLines[0], "--app-data-dir pebble-acp") || !strings.Contains(launchLines[0], "GEMINI=no|HOOKS=no|PLUGINS=no|TOK=yes") || !strings.Contains(launchLines[0], `MCP={"mcpServers":{}}`) || strings.Contains(launchLines[0], "heavy") {
		t.Fatalf("unexpected normal agy launch:\n%s", launchLines[0])
	}
	if strings.Contains(rpcLines[0], `"name":"host-mcp"`) {
		t.Fatalf("expected normal agy ACP session/new to exclude host-mcp under strict default isolation, got:\n%s", rpcLines[0])
	}
	var strictDir string
	for _, part := range strings.Split(launchLines[1], "|") {
		zzSet(strings.HasPrefix(part, "GDIR="), &strictDir, strings.TrimPrefix(part, "GDIR="))
	}
	if strictDir == "" || strictDir == stateDir || !strings.Contains(launchLines[1], "GEMINI=no|HOOKS=no|PLUGINS=no|TOK=yes") || strings.Contains(launchLines[1], "host-mcp") || strings.Contains(rpcLines[1], "host-mcp") {
		t.Fatalf("unexpected strict agy launch:\n%s\n%s", launchLines[1], rpcLines[1])
	}
	if _, err := os.Stat(strictDir); !os.IsNotExist(err) {
		t.Fatalf("expected strict temp agy dir %q cleaned up, stat err=%v", strictDir, err)
	}
	wantProbeDir := filepath.Join(probeWS, ".pebble-probe-agy")
	for i := 2; i <= 3; i++ {
		if !strings.Contains(launchLines[i], "GDIR="+wantProbeDir+"|") || !strings.Contains(launchLines[i], "GEMINI=no|HOOKS=no|PLUGINS=no|TOK=yes") || strings.Contains(launchLines[i], "host-mcp") || strings.Contains(rpcLines[i], "host-mcp") {
			t.Fatalf("unexpected probe turn %d agy launch:\n%s\n%s", i-1, launchLines[i], rpcLines[i])
		}
	}
}
func TestCodexIsolationPersistentStrictProbeMCPAndResumeError(t *testing.T) {
	acquireShellSlot(t)
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostCodex := filepath.Join(fakeHome, ".codex")
	tbMust(t, os.MkdirAll(filepath.Join(hostCodex, "skills"), 0o755))
	_ = os.WriteFile(filepath.Join(hostCodex, "auth.json"), []byte(`{"token":"host"}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostCodex, "hooks.json"), []byte(`{"orca":true}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostCodex, "memories_1.sqlite"), []byte("host-mem"), 0o600)
	_ = os.WriteFile(filepath.Join(hostCodex, "config.toml"), []byte(strings.Join([]string{`model_provider = "custom"`, `[model_providers.custom]`, `base_url = "http://127.0.0.1:4096/v1"`, `[mcp_servers.user_tool]`, `command = "user-mcp"`, `[hooks]`, `on_turn = "orca"`, `[tui]`, `theme = "light"`}, "\n")+"\n"), 0o600)
	t.Setenv("HOME", fakeHome)
	t.Setenv("CODEX_HOME", "")
	logFile, fakeCodex := filepath.Join(tmp, "codex-iso.log"), filepath.Join(tmp, "codex")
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
	tbMust(t, os.WriteFile(fakeCodex, []byte(script), 0o755))
	stateDir := filepath.Join(tmp, "state", "harnesses", "codex")
	h := NewCodexHarnessWithStateDir(stateDir)
	h.binary, h.appServerSupported = fakeCodex, map[string]bool{fakeCodex: true}
	defer h.Close()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-1", Workspace: ws, PermissionMode: config.PermissionModeAuto}, Prompt: "normal", MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "cx-1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_codex_secret"}})), "normal codex turn: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-1", Workspace: ws, PermissionMode: config.PermissionModeAuto}, Ephemeral: true, Prompt: "cu task", MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "cx-1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_cu", "PEBBLE_MCP_ROLE": "computer_use"}})), "strict computer_use codex turn: %v")
	probeWS := filepath.Join(tmp, "pebble-cache-probe-codex")
	_ = os.MkdirAll(probeWS, 0o755)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cache-probe", Workspace: probeWS, PermissionMode: config.PermissionModePlan}, NoPool: true, ProbeMode: true, Prompt: "probe 1"})), "codex probe turn: %v")
	_, resumeErr := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cx-missing", Workspace: ws, PermissionMode: config.PermissionModeAuto}, SessionID: "missing-rollout", Prompt: "hi"})
	tbFailIf(t, resumeErr == nil || !strings.Contains(resumeErr.Error(), `failed to resume session "missing-rollout"`), "expected failed to resume error on missing rollout, got %v", resumeErr)
	raw, err := os.ReadFile(logFile)
	tbMust(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	tbFailIf(t, len(lines) < 3, "expected at least 3 codex launches, got %d:\n%s", len(lines), raw)
	if !strings.Contains(lines[0], "HOME="+stateDir+"|") || !strings.Contains(lines[0], "TOK=pbl_s_codex_secret|") || !strings.Contains(lines[0], "AUTH=yes|HOOKS=no|MEM=no|SKILLS=no|") || !strings.Contains(lines[0], "mcp_servers.pebble.env_vars=[\"PEBBLE_API_TOKEN\"]") || strings.Contains(lines[0], "ARGS=app-server --stdio -c mcp_servers.pebble.command=\"/usr/local/bin/pebble\" -c mcp_servers.pebble.args=[\"mcp\", \"--bot-id\", \"cx-1\"] -c mcp_servers.pebble.tool_timeout_sec=86400 -c mcp_servers.pebble.env_vars=[\"PEBBLE_API_TOKEN\"]") == false || strings.Contains(strings.Split(lines[0], "|TOK=")[0], "pbl_s_codex_secret") ||
		!strings.Contains(lines[0], "[model_providers.custom]") ||
		strings.Contains(lines[0], "[mcp_servers.user_tool]") ||
		strings.Contains(lines[0], "[hooks]") ||
		strings.Contains(lines[0], "[tui]") {
		t.Fatalf("unexpected normal codex launch:\n%s", lines[0])
	}
	var strictHome string
	for _, part := range strings.Split(lines[1], "|") {
		zzSet(strings.HasPrefix(part, "HOME="), &strictHome, strings.TrimPrefix(part, "HOME="))
	}
	if strictHome == "" || strictHome == stateDir || !strings.Contains(lines[1], "AUTH=yes|HOOKS=no|MEM=no|SKILLS=no|") || !strings.Contains(lines[1], "[model_providers.custom]") || strings.Contains(lines[1], "user_tool") {
		t.Fatalf("unexpected strict codex launch:\n%s", lines[1])
	}
	if _, err := os.Stat(strictHome); !os.IsNotExist(err) {
		t.Fatalf("expected strict codex temp dir %q cleaned up, stat err=%v", strictHome, err)
	}
	if wantProbeHome := filepath.Join(probeWS, ".pebble-probe-codex"); !strings.Contains(lines[2], "HOME="+wantProbeHome+"|") || strings.Contains(lines[2], "mcp_servers.pebble") || strings.Contains(lines[2], "user_tool") {
		t.Fatalf("unexpected probe codex launch:\n%s", lines[2])
	}
}
func TestClaudeParameterLevelIsolation(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	argsLog, fakeClaude := filepath.Join(tmp, "claude-args.log"), filepath.Join(tmp, "claude")
	script := `#!/bin/sh
echo "ARGS:$*" >> "` + argsLog + `"
while IFS= read -r line; do
  echo '{"type":"result","subtype":"success","session_id":"cl-iso-1","result":"ok","is_error":false}'
done
`
	tbMust(t, os.WriteFile(fakeClaude, []byte(script), 0o755))
	h := NewClaudeHarness()
	h.binary = fakeClaude
	defer h.Close()
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cl-1", Workspace: ws, PermissionMode: config.PermissionModeAuto}, Prompt: "normal", MCPCommand: []string{"/usr/local/bin/pebble", "mcp"}})), "normal claude turn: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cl-1", Workspace: ws, PermissionMode: config.PermissionModeAuto}, Ephemeral: true, Prompt: "cu", MCPCommand: []string{"/usr/local/bin/pebble", "mcp"}, MCPEnv: map[string]string{"PEBBLE_MCP_ROLE": "computer_use"}})), "computer_use claude turn: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cl-1", Workspace: ws, PermissionMode: config.PermissionModePlan}, Ephemeral: true, TextOnly: true, Prompt: "text"})), "textOnly claude turn: %v")
	raw := tbVal(os.ReadFile(argsLog))(t)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	tbFailIf(t, len(lines) != 3, "expected 3 claude runs, got %d:\n%s", len(lines), raw)
	for i, ln := range lines {
		tbFailIf(t, !strings.Contains(ln, `--settings {"disableAllHooks":true}`), "run %d missing --settings disableAllHooks:\n%s", i+1, ln)
	}
	if !strings.Contains(lines[0], "--strict-mcp-config") || !strings.Contains(lines[0], "--setting-sources project,local") {
		t.Fatalf("normal run must enforce --strict-mcp-config and --setting-sources project,local:\n%s", lines[0])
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
	for _, d := range []string{filepath.Join(hostQoder, ".auth"), filepath.Join(hostQoder, ".models"), filepath.Join(hostQoder, "skills"), filepath.Join(hostQoder, "plugins")} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	_ = os.WriteFile(filepath.Join(hostQoder, ".auth", "cred.json"), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostQoder, ".models", "catalog.json"), []byte(`[]`), 0o600)
	_ = os.WriteFile(filepath.Join(hostQoder, "AGENTS.md"), []byte("# Host Qoder\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostQoder, "settings.json"), []byte(`{"hooks":{"PreToolUse":[]},"plugins":{"p":true},"mcpServers":{"magpie":{"url":"http://127.0.0.1/mcp"}}}`), 0o600)
	t.Setenv("HOME", fakeHome)
	t.Setenv("QODER_CONFIG_DIR", "")
	logFile, fakeQoder := filepath.Join(tmp, "qoder.log"), filepath.Join(tmp, "qoder")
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
	tbMust(t, os.WriteFile(fakeQoder, []byte(script), 0o755))
	stateDir := filepath.Join(tmp, "state", "harnesses", "qoder")
	h := NewQoderHarnessWithStateDir(stateDir)
	h.opts.Binaries = []string{fakeQoder}
	t.Setenv("QODER_BIN", fakeQoder)
	defer h.Close()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "qd-1", Workspace: ws, PermissionMode: config.PermissionModeAuto}, Prompt: "normal"})), "normal qoder turn: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "qd-1", Workspace: ws, PermissionMode: config.PermissionModeAuto}, Ephemeral: true, Prompt: "strict", MCPEnv: map[string]string{"PEBBLE_MCP_ROLE": "computer_use"}})), "strict qoder turn: %v")
	raw, err := os.ReadFile(logFile)
	tbMust(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	tbFailIf(t, len(lines) != 2, "expected 2 qoder launches, got %d:\n%s", len(lines), raw)
	if !strings.Contains(lines[0], "CDIR="+stateDir+"|AUTH=yes|MODELS=yes|AGENTS=no|PLUGINS=no|") || strings.Contains(lines[0], "magpie") || strings.Contains(lines[0], "hooks") {
		t.Fatalf("unexpected normal qoder launch:\n%s", lines[0])
	}
	var strictDir string
	for _, part := range strings.Split(lines[1], "|") {
		zzSet(strings.HasPrefix(part, "CDIR="), &strictDir, strings.TrimPrefix(part, "CDIR="))
	}
	if strictDir == "" || strictDir == stateDir || !strings.Contains(lines[1], "AUTH=yes|MODELS=yes|AGENTS=no|PLUGINS=no|") || strings.Contains(lines[1], "magpie") {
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
	for _, d := range []string{filepath.Join(hostPi, "extensions"), filepath.Join(hostPi, "sessions")} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	_ = os.WriteFile(filepath.Join(hostPi, "auth.json"), []byte(`{"k":"v"}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostPi, "models.json"), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostPi, "AGENTS.md"), []byte("# Host Pi\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostPi, "mcp.json"), []byte(`{"mcpServers":{"host-pi":{"command":"echo"}}}`), 0o644)
	t.Setenv("HOME", fakeHome)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", "")
	logFile, fakePi := filepath.Join(tmp, "pi-iso.log"), filepath.Join(tmp, "pi")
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
	tbMust(t, os.WriteFile(fakePi, []byte(script), 0o755))
	stateDir := filepath.Join(tmp, "state", "harnesses", "pi")
	h := NewPiHarnessWithStateDir(stateDir)
	h.binary = fakePi
	defer h.Close()
	ws := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "pi-1", Workspace: ws}, Prompt: "normal"})), "normal pi turn: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "pi-1", Workspace: ws}, Ephemeral: true, Prompt: "cu", MCPCommand: []string{"/usr/local/bin/pebble", "mcp"}, MCPEnv: map[string]string{"PEBBLE_MCP_ROLE": "computer_use"}})), "strict pi turn: %v")
	raw, err := os.ReadFile(logFile)
	tbMust(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	tbFailIf(t, len(lines) != 2, "expected 2 pi launches, got %d:\n%s", len(lines), raw)
	if wantSessDir := filepath.Join(stateDir, "sessions"); !strings.Contains(lines[0], "--session-dir "+wantSessDir) {
		t.Fatalf("normal pi turn missing isolated --session-dir %s:\n%s", wantSessDir, lines[0])
	}
	if !strings.Contains(lines[0], "AUTH=yes|EXT=no|AGENTS=no|") || strings.Contains(lines[0], "host-pi") {
		t.Fatalf("normal pi turn must stay strictly isolated from host ~/.pi/agent:\n%s", lines[0])
	}
	var strictDir string
	for _, part := range strings.Split(lines[1], "|") {
		zzSet(strings.HasPrefix(part, "ADIR="), &strictDir, strings.TrimPrefix(part, "ADIR="))
	}
	if strictDir == "" || !strings.Contains(lines[1], "AUTH=yes|EXT=no|AGENTS=no|") || strings.Contains(lines[1], "host-pi") {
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
	tbFailIf(t, mcpDoc.MCPServers["pebble"] == nil || mcpDoc.MCPServers["host-pi"] != nil, "strict pi mcp.json should contain only pebble, got %+v", mcpDoc.MCPServers)
	if _, err := os.Stat(strictDir); !os.IsNotExist(err) {
		t.Fatalf("expected strict pi dir %q cleaned up, stat err=%v", strictDir, err)
	}
}
func TestAgyLegacySingleSessionMigration(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostCLI := filepath.Join(fakeHome, ".gemini", "antigravity-cli")
	for _, d := range []string{filepath.Join(hostCLI, "conversations"), filepath.Join(hostCLI, "annotations"), filepath.Join(hostCLI, "brain", "target-sid")} {
		tbMust(t, os.MkdirAll(d, 0o755))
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
	stateDir, ws := filepath.Join(tmp, "state", "harnesses", "agy"), filepath.Join(tmp, "ws")
	_ = os.MkdirAll(ws, 0o755)
	strictHandle, err := prepareAgyGeminiDir(stateDir, RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, SessionID: "target-sid", Ephemeral: true})
	tbFailIf(t, err != nil, "prepare strict agy dir: %v", err)
	if _, err := os.Stat(filepath.Join(strictHandle.dir, agyAppDataDir, "conversations", "target-sid.db")); !os.IsNotExist(err) {
		strictHandle.cleanup()
		t.Fatalf("strict mode must not migrate legacy session, stat err=%v", err)
	}
	strictHandle.cleanup()
	probeHandle, err := prepareAgyGeminiDir(stateDir, RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, SessionID: "target-sid", ProbeMode: true})
	tbFailIf(t, err != nil, "prepare probe agy dir: %v", err)
	if _, err := os.Stat(filepath.Join(probeHandle.dir, agyAppDataDir, "conversations", "target-sid.db")); !os.IsNotExist(err) {
		t.Fatalf("probe mode must not migrate legacy session, stat err=%v", err)
	}
	h, err := prepareAgyGeminiDir(stateDir, RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, SessionID: "target-sid"})
	tbFailIf(t, err != nil, "prepare persistent agy dir: %v", err)
	tbFailIf(t, h.dir != stateDir, "expected dir %q, got %q", stateDir, h.dir)
	appDir := filepath.Join(stateDir, agyAppDataDir)
	for path, want := range map[string]string{filepath.Join(appDir, "conversations", "target-sid.db"): "legacy-db", filepath.Join(appDir, "conversations", "target-sid.db-wal"): "legacy-wal", filepath.Join(appDir, "annotations", "target-sid.pbtxt"): "title: \"legacy\"\n", filepath.Join(appDir, "brain", "target-sid", "note.txt"): "brain-note"} {
		fi, lerr := os.Lstat(path)
		tbFailIf(t, lerr != nil, "expected migrated file %s: %v", path, lerr)
		tbFailIf(t, fi.Mode()&os.ModeSymlink != 0, "expected regular copied file, got symlink at %s", path)
		got, rerr := os.ReadFile(path)
		tbFailIf(t, rerr != nil || string(got) != want, "unexpected content at %s: got=%q err=%v", path, string(got), rerr)
	}
	for _, forbidden := range []string{filepath.Join(appDir, "brain", "target-sid", "outside-link"), filepath.Join(appDir, "conversations", "other-sid.db"), filepath.Join(appDir, "annotations", "other-sid.pbtxt"), filepath.Join(appDir, "conversation_summaries.db")} {
		if _, serr := os.Lstat(forbidden); !os.IsNotExist(serr) {
			t.Fatalf("unexpected file copied into isolated state dir: %s (err=%v)", forbidden, serr)
		}
	}
	dstDB := filepath.Join(appDir, "conversations", "target-sid.db")
	_ = os.WriteFile(dstDB, []byte("newer-isolated-db"), 0o600)
	_ = os.WriteFile(filepath.Join(hostCLI, "conversations", "target-sid.db"), []byte("stale-host-db"), 0o600)
	tbMustf(t, tbDrop1(prepareAgyGeminiDir(stateDir, RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, SessionID: "target-sid"})), "second prepare agy dir: %v")
	gotDB, err := os.ReadFile(dstDB)
	tbFailIf(t, err != nil || string(gotDB) != "newer-isolated-db", "existing isolated session must not be overwritten, got=%q err=%v", string(gotDB), err)
}
func TestAgyHasRuntimeSession(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostCLI, stateDir := filepath.Join(fakeHome, ".gemini", "antigravity-cli", "conversations"), filepath.Join(tmp, "state", "harnesses", "agy")
	isoConv, overrideDir := filepath.Join(stateDir, agyAppDataDir, "conversations"), filepath.Join(tmp, "override")
	overrideConv := filepath.Join(overrideDir, agyAppDataDir, "conversations")
	for _, d := range []string{hostCLI, isoConv, overrideConv} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	_ = os.WriteFile(filepath.Join(hostCLI, "host-only.db"), []byte("h"), 0o600)
	_ = os.WriteFile(filepath.Join(isoConv, "iso-db.db"), []byte("d"), 0o600)
	_ = os.WriteFile(filepath.Join(isoConv, "iso-pb.pb"), []byte("p"), 0o600)
	_ = os.WriteFile(filepath.Join(overrideConv, "ovr-sid.db"), []byte("o"), 0o600)
	t.Setenv("HOME", fakeHome)
	t.Setenv("AGY_BIN", "")
	t.Setenv("PEBBLE_AGY_GEMINI_DIR", "")
	t.Setenv("AGY_GEMINI_DIR", "")
	fakeBin, fakeStreamBin := filepath.Join(tmp, "agy"), filepath.Join(tmp, "stream-agy")
	_ = os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o755)
	_ = os.WriteFile(fakeStreamBin, []byte("#!/bin/sh\n"), 0o755)
	h := NewAgyHarnessWithStateDir(stateDir)
	h.binary, h.acpSupported = fakeBin, map[string]bool{fakeBin: true}
	bot := config.BotConfig{ID: "b-agy", Workspace: filepath.Join(tmp, "ws")}
	tbFailNowIf(t, h.HasRuntimeSession(bot, "missing-sid"), "expected false for missing session")
	for _, bad := range []string{"", ".", "..", "../escape", "a/b", `a\b`} {
		tbFailIf(t, h.HasRuntimeSession(bot, bad), "expected false for invalid session id %q", bad)
	}
	tbFailNowIf(t, !h.HasRuntimeSession(bot, "host-only"), "expected true when session exists in legacy host dir")
	tbFailNowIf(t, !h.HasRuntimeSession(bot, "iso-db"), "expected true when .db exists in isolated dir")
	tbFailNowIf(t, !h.HasRuntimeSession(bot, "iso-pb"), "expected true when .pb exists in isolated dir")
	t.Setenv("PEBBLE_AGY_GEMINI_DIR", overrideDir)
	tbFailNowIf(t, !h.HasRuntimeSession(bot, "ovr-sid"), "expected true when session exists in PEBBLE_AGY_GEMINI_DIR")
	tbFailNowIf(t, h.HasRuntimeSession(bot, "iso-db"), "expected false for isolated session when PEBBLE_AGY_GEMINI_DIR overrides")
	t.Setenv("PEBBLE_AGY_GEMINI_DIR", "")
	hStream := &AgyHarness{binary: fakeStreamBin, stateDir: stateDir, acpSupported: map[string]bool{fakeStreamBin: false}}
	tbFailNowIf(t, !hStream.HasRuntimeSession(bot, "missing-sid"), "expected true when agy ACP is known unsupported (legacy stream mode)")
}
func TestAgyIsolationStripsPebbleFromHostMCPConfig(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostCfg := filepath.Join(fakeHome, ".gemini", "config")
	tbMust(t, os.MkdirAll(hostCfg, 0o755))
	hostMCP := filepath.Join(hostCfg, "mcp_config.json")
	hostContent := `{"mcpServers":{"zeta":{"command":"echo","args":["z"]},"magpie":{"serverUrl":"http://127.0.0.1:3425/mcp/magpie"},"disabled-srv":{"command":"echo","disabled":true},"pebble":{"command":"/host/pebble"},"bot-hub":{"command":"/host/old"}}}`
	tbMust(t, os.WriteFile(hostMCP, []byte(hostContent), 0o600))

	// Pre-create a legacy symlink at stateDir/config/mcp_config.json -> hostMCP
	// to verify prepareAgyGeminiDir replaces the symlink with empty mcpServers without mutating hostMCP.
	stateDir := filepath.Join(tmp, "state", "harnesses", "agy")
	isoCfg := filepath.Join(stateDir, "config")
	tbMust(t, os.MkdirAll(isoCfg, 0o755))
	isoMCP := filepath.Join(isoCfg, "mcp_config.json")
	tbMust(t, os.Symlink(hostMCP, isoMCP))

	t.Setenv("HOME", fakeHome)
	t.Setenv("PEBBLE_AGY_GEMINI_DIR", "")
	t.Setenv("AGY_GEMINI_DIR", "")

	opts := RunOptions{Bot: config.BotConfig{ID: "forge", Workspace: filepath.Join(tmp, "ws")}}
	h, err := prepareAgyGeminiDir(stateDir, opts)
	tbMust(t, err)
	defer h.cleanup()

	fi := tbVal(os.Lstat(isoMCP))(t)
	tbFailIf(t, fi.Mode()&os.ModeSymlink != 0, "expected isolated mcp_config.json to be a regular file, not a symlink")
	isoRaw := strings.TrimSpace(string(tbVal(os.ReadFile(isoMCP))(t)))
	tbFailIf(t, isoRaw != `{"mcpServers":{}}`, "expected empty isolated mcp_config.json to prevent async loading race, got: %s", isoRaw)

	// Host MCP servers must never be injected into ACP mcpServers under strict default isolation.
	extra := loadAgyHostACPServers(opts)
	tbFailIf(t, len(extra) != 0, "expected 0 host ACP MCP servers under strict default isolation, got %d: %#v", len(extra), extra)
	tbFailIf(t, len(loadAgyHostACPServers(RunOptions{Bot: opts.Bot, Ephemeral: true})) != 0, "ephemeral run must not load host ACP servers")
	tbFailIf(t, len(loadAgyHostACPServers(RunOptions{Bot: opts.Bot, TextOnly: true})) != 0, "text-only run must not load host ACP servers")

	// Host file must remain untouched.
	hostAfter := string(tbVal(os.ReadFile(hostMCP))(t))
	tbFailIf(t, hostAfter != hostContent, "host mcp_config.json was unexpectedly mutated:\ngot:  %s\nwant: %s", hostAfter, hostContent)
}

func TestQoderCNConfigDirIsolation(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostCN := filepath.Join(fakeHome, ".qoder-cn")
	hostIntl := filepath.Join(fakeHome, ".qoder")
	for _, d := range []string{
		filepath.Join(hostCN, ".auth"),
		filepath.Join(hostCN, ".models"),
		filepath.Join(hostIntl, ".auth"),
	} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	tbMust(t, os.WriteFile(filepath.Join(hostCN, ".auth", "cred.json"), []byte(`{"edition":"cn"}`), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(hostIntl, ".auth", "cred.json"), []byte(`{"edition":"intl"}`), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(hostCN, "settings.json"), []byte(`{"mcpServers":{"cn-mcp":{"url":"http://127.0.0.1/cn"}}}`), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(hostIntl, "settings.json"), []byte(`{"mcpServers":{"intl-mcp":{"url":"http://127.0.0.1/intl"}}}`), 0o600))

	t.Setenv("HOME", fakeHome)
	t.Setenv("QODER_CONFIG_DIR", "")
	t.Setenv("QODERCN_CONFIG_DIR", "")

	opts := RunOptions{Bot: config.BotConfig{ID: "qd-cn", Workspace: filepath.Join(tmp, "ws")}}

	// Running qoderclicn picks ~/.qoder-cn over ~/.qoder.
	stateCN := filepath.Join(tmp, "state", "qoder-cn")
	hCN, err := prepareQoderConfigDirForBinary(stateCN, "/usr/local/bin/qoderclicn", opts)
	tbMust(t, err)
	defer hCN.cleanup()
	cnCred := string(tbVal(os.ReadFile(filepath.Join(hCN.dir, ".auth", "cred.json")))(t))
	tbFailIf(t, !strings.Contains(cnCred, `"cn"`), "expected qoderclicn to link ~/.qoder-cn auth, got %s", cnCred)
	cnSet := strings.TrimSpace(string(tbVal(os.ReadFile(filepath.Join(hCN.dir, "settings.json")))(t)))
	tbFailIf(t, cnSet != "{}", "expected empty qoderclicn settings.json under strict default isolation, got: %s", cnSet)

	// QODERCN_CONFIG_DIR overrides qodercn / qoderclicn in non-strict mode, but not international qodercli.
	customCN := filepath.Join(tmp, "custom-cn")
	tbMust(t, os.MkdirAll(customCN, 0o755))
	t.Setenv("QODERCN_CONFIG_DIR", customCN)

	hOverride, err := prepareQoderConfigDirForBinary(stateCN, "/usr/local/bin/qodercn", opts)
	tbMust(t, err)
	tbFailIf(t, hOverride.dir != customCN, "qodercn dir = %q, want QODERCN_CONFIG_DIR %q", hOverride.dir, customCN)

	stateIntl := filepath.Join(tmp, "state", "qoder-intl")
	hIntl, err := prepareQoderConfigDirForBinary(stateIntl, "/usr/local/bin/qodercli", opts)
	tbMust(t, err)
	defer hIntl.cleanup()
	tbFailIf(t, hIntl.dir != stateIntl, "qodercli dir = %q, want %q (must not use QODERCN_CONFIG_DIR)", hIntl.dir, stateIntl)
	intlCred := string(tbVal(os.ReadFile(filepath.Join(hIntl.dir, ".auth", "cred.json")))(t))
	tbFailIf(t, !strings.Contains(intlCred, `"intl"`), "expected qodercli to link ~/.qoder auth, got %s", intlCred)
}
func TestAgyUnifiedOAuthMigrationAndStaleRegularFileSync(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostCLI := filepath.Join(fakeHome, ".gemini", "antigravity-cli")
	stateDir := filepath.Join(tmp, "state", "agy")
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(hostCLI, 0o700))
	tbMust(t, os.MkdirAll(ws, 0o755))

	t.Setenv("HOME", fakeHome)
	t.Setenv("PEBBLE_AGY_GEMINI_DIR", "")
	t.Setenv("AGY_GEMINI_DIR", "")

	// Step 1: Host starts with legacy OAuth token; agy refreshes it into a regular file in pebble-acp.
	legacyHost := filepath.Join(hostCLI, agyLegacyOAuthToken)
	tbMust(t, os.WriteFile(legacyHost, []byte("legacy-old-account"), 0o600))
	opts := RunOptions{Bot: config.BotConfig{ID: "slate", Workspace: ws}}
	h, err := prepareAgyGeminiDir(stateDir, opts)
	tbMust(t, err)
	appDir := filepath.Join(h.dir, agyAppDataDir)
	legacyDst := filepath.Join(appDir, agyLegacyOAuthToken)
	tbMust(t, os.Remove(legacyDst))
	tbMust(t, os.WriteFile(legacyDst, []byte("legacy-refreshed-regular-file"), 0o600))
	fpLegacy := agyHostAuthFingerprint(opts)
	tbFailIf(t, fpLegacy == "", "expected non-empty legacy host auth fingerprint")

	// Step 2: Host logs out legacy and logs into unified OAuth.
	tbMust(t, os.Remove(legacyHost))
	unifiedHost := filepath.Join(hostCLI, agyUnifiedOAuthToken)
	sessionHost := filepath.Join(hostCLI, agyUnifiedOAuthSession)
	tbMust(t, os.WriteFile(unifiedHost, []byte("unified-account-a"), 0o600))
	tbMust(t, os.WriteFile(sessionHost, []byte(""), 0o600))

	fpUnifiedA := agyHostAuthFingerprint(opts)
	tbFailIf(t, fpUnifiedA == "" || fpUnifiedA == fpLegacy, "expected fingerprint to change on legacy->unified switch: legacy=%s unified=%s", fpLegacy, fpUnifiedA)

	_, err = prepareAgyGeminiDir(stateDir, opts)
	tbMust(t, err)
	_, legacyErr := os.Lstat(legacyDst)
	tbFailIf(t, !os.IsNotExist(legacyErr), "expected stale legacy regular file to be removed after unified migration, got err=%v", legacyErr)
	unifiedDst := filepath.Join(appDir, agyUnifiedOAuthToken)
	tbFailIf(t, string(tbVal(os.ReadFile(unifiedDst))(t)) != "unified-account-a", "expected unified token to be synced")
	_, sessErr := os.Stat(filepath.Join(appDir, agyUnifiedOAuthSession))
	tbMust(t, sessErr)

	// Step 3: agy atomically turns unifiedDst into a regular file, then host re-logs in later with newer mtime.
	tbMust(t, os.Remove(unifiedDst))
	tbMust(t, os.WriteFile(unifiedDst, []byte("unified-account-a-refreshed"), 0o600))
	older := time.Now().Add(-2 * time.Minute)
	tbMust(t, os.Chtimes(unifiedDst, older, older))
	tbMust(t, os.WriteFile(unifiedHost, []byte("unified-account-b"), 0o600))
	newer := time.Now().Add(-10 * time.Second)
	tbMust(t, os.Chtimes(unifiedHost, newer, newer))

	fpUnifiedB := agyHostAuthFingerprint(opts)
	tbFailIf(t, fpUnifiedB == fpUnifiedA, "expected fingerprint to change when host unified token updates")

	_, err = prepareAgyGeminiDir(stateDir, opts)
	tbMust(t, err)
	tbFailIf(t, string(tbVal(os.ReadFile(unifiedDst))(t)) != "unified-account-b", "expected newer host token to replace stale regular file")

	// Step 4: If isolated regular file is NEWER than host file (in-place refresh), preserve isolated file.
	tbMust(t, os.Remove(unifiedDst))
	tbMust(t, os.WriteFile(unifiedDst, []byte("unified-account-b-refreshed"), 0o600))
	freshest := time.Now()
	tbMust(t, os.Chtimes(unifiedDst, freshest, freshest))
	_, err = prepareAgyGeminiDir(stateDir, opts)
	tbMust(t, err)
	tbFailIf(t, string(tbVal(os.ReadFile(unifiedDst))(t)) != "unified-account-b-refreshed", "expected fresher isolated token to be preserved")
}
func TestCodexAuthReLoginReplacesStaleRegularFile(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	hostCodex := filepath.Join(fakeHome, ".codex")
	stateDir := filepath.Join(tmp, "state", "codex")
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(hostCodex, 0o700))
	tbMust(t, os.MkdirAll(ws, 0o755))

	t.Setenv("HOME", fakeHome)
	t.Setenv("CODEX_HOME", "")

	hostAuth := filepath.Join(hostCodex, "auth.json")
	tbMust(t, os.WriteFile(hostAuth, []byte(`{"token":"old"}`), 0o600))
	opts := RunOptions{Bot: config.BotConfig{ID: "cx", Workspace: ws}}
	h, err := prepareCodexHome(stateDir, opts)
	tbMust(t, err)

	dstAuth := filepath.Join(h.dir, "auth.json")
	tbMust(t, os.Remove(dstAuth))
	tbMust(t, os.WriteFile(dstAuth, []byte(`{"token":"old-refreshed"}`), 0o600))
	older := time.Now().Add(-2 * time.Minute)
	tbMust(t, os.Chtimes(dstAuth, older, older))

	tbMust(t, os.WriteFile(hostAuth, []byte(`{"token":"new-account"}`), 0o600))
	newer := time.Now().Add(-5 * time.Second)
	tbMust(t, os.Chtimes(hostAuth, newer, newer))

	_, err = prepareCodexHome(stateDir, opts)
	tbMust(t, err)
	tbFailIf(t, string(tbVal(os.ReadFile(dstAuth))(t)) != `{"token":"new-account"}`, "expected newer codex host auth.json to replace stale regular file")
}
func TestPiAndHostAuthFingerprintsAcrossHarnesses(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	ws := filepath.Join(tmp, "ws")
	piBase := filepath.Join(fakeHome, ".pi", "agent")
	codexHost := filepath.Join(fakeHome, ".codex")
	qoderHost := filepath.Join(fakeHome, ".qoder", ".auth")
	customHost := filepath.Join(fakeHome, ".myacp")
	for _, d := range []string{ws, piBase, codexHost, qoderHost, customHost} {
		tbMust(t, os.MkdirAll(d, 0o700))
	}
	t.Setenv("HOME", fakeHome)
	t.Setenv("PI_CODING_AGENT_DIR", piBase)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("QODER_CONFIG_DIR", "")
	t.Setenv("QODERCN_CONFIG_DIR", "")

	// 1. Pi: non-strict isolated dir replaces stale regular auth.json on newer host re-login + fingerprint changes.
	piAuth := filepath.Join(piBase, "auth.json")
	tbMust(t, os.WriteFile(piAuth, []byte(`{"user":"a"}`), 0o600))
	fpPiA := piHostAuthFingerprint(piBase)
	tbFailIf(t, fpPiA == "", "expected non-empty pi auth fingerprint")
	opts := RunOptions{Bot: config.BotConfig{ID: "pi-bot", Workspace: ws}}
	isoPi, _, _, err := buildIsolatedPiAgentDir(opts, false, false, filepath.Join(tmp, "state", "pi"))
	tbMust(t, err)
	dstPiAuth := filepath.Join(isoPi, "auth.json")
	tbMust(t, os.Remove(dstPiAuth))
	tbMust(t, os.WriteFile(dstPiAuth, []byte(`{"user":"a-refreshed"}`), 0o600))
	older := time.Now().Add(-2 * time.Minute)
	tbMust(t, os.Chtimes(dstPiAuth, older, older))
	tbMust(t, os.WriteFile(piAuth, []byte(`{"user":"b"}`), 0o600))
	newer := time.Now().Add(-5 * time.Second)
	tbMust(t, os.Chtimes(piAuth, newer, newer))
	fpPiB := piHostAuthFingerprint(piBase)
	tbFailIf(t, fpPiB == "" || fpPiB == fpPiA, "expected pi auth fingerprint to change: %s vs %s", fpPiA, fpPiB)
	_, _, _, err = buildIsolatedPiAgentDir(opts, false, false, filepath.Join(tmp, "state", "pi"))
	tbMust(t, err)
	tbFailIf(t, string(tbVal(os.ReadFile(dstPiAuth))(t)) != `{"user":"b"}`, "expected newer pi host auth.json to replace stale regular file")

	// 2. Codex fingerprint changes on auth.json update.
	codexAuth := filepath.Join(codexHost, "auth.json")
	tbMust(t, os.WriteFile(codexAuth, []byte(`{"acct":"1"}`), 0o600))
	fpCx1 := codexHostAuthFingerprint(opts)
	tbMust(t, os.WriteFile(codexAuth, []byte(`{"acct":"2"}`), 0o600))
	fpCx2 := codexHostAuthFingerprint(opts)
	tbFailIf(t, fpCx1 == "" || fpCx2 == "" || fpCx1 == fpCx2, "expected codex auth fingerprint change: %s vs %s", fpCx1, fpCx2)

	// 3. Qoder fingerprint changes when .auth/cred.json updates.
	qoderCred := filepath.Join(qoderHost, "cred.json")
	tbMust(t, os.WriteFile(qoderCred, []byte(`{"acct":"1"}`), 0o600))
	fpQd1 := qoderHostAuthFingerprint("/usr/local/bin/qodercli", opts)
	tbMust(t, os.WriteFile(qoderCred, []byte(`{"acct":"2"}`), 0o600))
	fpQd2 := qoderHostAuthFingerprint("/usr/local/bin/qodercli", opts)
	tbFailIf(t, fpQd1 == "" || fpQd2 == "" || fpQd1 == fpQd2, "expected qoder auth fingerprint change: %s vs %s", fpQd1, fpQd2)

	// 4. Custom ACP fingerprint changes when token file updates.
	customTok := filepath.Join(customHost, "oauth_creds.json")
	tbMust(t, os.WriteFile(customTok, []byte(`{"tok":"1"}`), 0o600))
	fpCa1 := customACPHostAuthFingerprint(".myacp")
	tbMust(t, os.WriteFile(customTok, []byte(`{"tok":"2"}`), 0o600))
	fpCa2 := customACPHostAuthFingerprint(".myacp")
	tbFailIf(t, fpCa1 == "" || fpCa2 == "" || fpCa1 == fpCa2, "expected custom acp auth fingerprint change: %s vs %s", fpCa1, fpCa2)

	// 5. Sidecar FP beats mtime race (T1 host switch < T2 isolated refresh) & host logout cleans managed regular files.
	raceSrc := filepath.Join(tmp, "host-tok")
	raceDst := filepath.Join(tmp, "iso-tok")
	tbMust(t, os.WriteFile(raceSrc, []byte("acct-A"), 0o600))
	syncAuthFile(raceSrc, raceDst)
	// T1: host switches to acct-B; T2 (newer): old running proc refreshes iso-tok into a regular file.
	tbMust(t, os.WriteFile(raceSrc, []byte("acct-B"), 0o600))
	t1 := time.Now().Add(-30 * time.Second)
	tbMust(t, os.Chtimes(raceSrc, t1, t1))
	tbMust(t, os.Remove(raceDst))
	tbMust(t, os.WriteFile(raceDst, []byte("acct-A-refreshed-later"), 0o600))
	t2 := time.Now().Add(-5 * time.Second)
	tbMust(t, os.Chtimes(raceDst, t2, t2))
	syncAuthFile(raceSrc, raceDst)
	tbFailIf(t, string(tbVal(os.ReadFile(raceDst))(t)) != "acct-B", "expected sidecar FP mismatch to replace regular file even when dst mtime > src mtime")

	// Host logout removes a Pebble-managed regular file (after CLI turned symlink into regular file).
	tbMust(t, os.Remove(raceDst))
	tbMust(t, os.WriteFile(raceDst, []byte("acct-B-refreshed"), 0o600))
	tbMust(t, os.Remove(raceSrc))
	syncAuthFile(raceSrc, raceDst)
	_, err = os.Lstat(raceDst)
	tbFailIf(t, !os.IsNotExist(err), "expected managed regular auth file to be removed after host logout, got err=%v", err)

	// Unmanaged standalone regular file (no sidecar) is preserved when host has no auth file.
	standaloneDst := filepath.Join(tmp, "standalone-tok")
	tbMust(t, os.WriteFile(standaloneDst, []byte("manual-login"), 0o600))
	syncAuthFile(filepath.Join(tmp, "nonexistent-host-tok"), standaloneDst)
	tbFailIf(t, string(tbVal(os.ReadFile(standaloneDst))(t)) != "manual-login", "expected unmanaged standalone auth file to be preserved")
}

func TestStrictIsolationToggleInheritAndAlwaysStrictModes(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	ws := filepath.Join(tmp, "ws")
	hostGeminiCfg := filepath.Join(fakeHome, ".gemini", "config")
	hostCodex := filepath.Join(fakeHome, ".codex")
	hostQoder := filepath.Join(fakeHome, ".qoder")
	hostPi := filepath.Join(fakeHome, ".pi", "agent")
	hostClaude := filepath.Join(fakeHome, ".claude")
	hostOC := filepath.Join(fakeHome, ".config", "opencode")
	for _, d := range []string{
		filepath.Join(hostGeminiCfg, "skills", "g-skill"),
		filepath.Join(hostGeminiCfg, "agents"),
		filepath.Join(hostCodex, "skills", "cx-skill"),
		filepath.Join(hostCodex, "agents"),
		filepath.Join(hostQoder, ".auth"),
		filepath.Join(hostQoder, ".models"),
		filepath.Join(hostQoder, "skills", "qd-skill"),
		filepath.Join(hostQoder, "agents"),
		filepath.Join(hostPi, "skills", "pi-skill"),
		filepath.Join(hostPi, "agents"),
		filepath.Join(hostClaude, "skills", "cl-skill"),
		filepath.Join(hostClaude, "agents"),
		filepath.Join(hostOC, "skills", "oc-skill"),
		filepath.Join(hostOC, "agents"),
		ws,
	} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	_ = os.WriteFile(filepath.Join(hostGeminiCfg, "GEMINI.md"), []byte("# Host Rules\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostGeminiCfg, "mcp_config.json"), []byte(`{"mcpServers":{"host-mcp":{"command":"echo"}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(hostGeminiCfg, "skills", "g-skill", "SKILL.md"), []byte("---\nname: g-skill\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostGeminiCfg, "agents", "g-agent.md"), []byte("# agent\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostCodex, "auth.json"), []byte(`{"tok":"cx"}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostCodex, "config.toml"), []byte("[mcp_servers.user_tool]\ncommand = \"user-mcp\"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(hostCodex, "skills", "cx-skill", "SKILL.md"), []byte("---\nname: cx-skill\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostCodex, "agents", "cx-agent.md"), []byte("# agent\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostQoder, ".auth", "cred.json"), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostQoder, "AGENTS.md"), []byte("# Qoder\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostQoder, "settings.json"), []byte(`{"mcpServers":{"magpie":{"url":"http://127.0.0.1/mcp"}}}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostPi, "auth.json"), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(hostPi, "mcp.json"), []byte(`{"mcpServers":{"host-pi":{"command":"echo"}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(hostPi, "skills", "pi-skill", "SKILL.md"), []byte("---\nname: pi-skill\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostPi, "agents", "pi-agent.md"), []byte("# agent\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostClaude, "skills", "cl-skill", "SKILL.md"), []byte("---\nname: cl-skill\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostClaude, "agents", "cl-agent.md"), []byte("# agent\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostOC, "skills", "oc-skill", "SKILL.md"), []byte("---\nname: oc-skill\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hostOC, "agents", "oc-agent.md"), []byte("# agent\n"), 0o644)

	t.Setenv("HOME", fakeHome)
	t.Setenv("PEBBLE_AGY_GEMINI_DIR", "")
	t.Setenv("AGY_GEMINI_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("QODER_CONFIG_DIR", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")

	bot := config.BotConfig{ID: "iso-toggle", Workspace: ws}
	strictOpts := RunOptions{Bot: bot}
	inheritOpts := RunOptions{Bot: bot, InheritHostConfig: true}
	textOnlyInherit := RunOptions{Bot: bot, InheritHostConfig: true, TextOnly: true}
	ephemeralInherit := RunOptions{Bot: bot, InheritHostConfig: true, Ephemeral: true}
	cuInherit := RunOptions{Bot: bot, InheritHostConfig: true, MCPEnv: map[string]string{"PEBBLE_MCP_ROLE": "computer_use"}}

	// Pool digest must change when InheritHostConfig flips.
	if computePoolEnvFingerprint(strictOpts, poolDigestBase|poolDigestIncludeMCP).Digest == computePoolEnvFingerprint(inheritOpts, poolDigestBase|poolDigestIncludeMCP).Digest {
		t.Fatal("expected poolEnvFingerprint digest to differ between strict and inherit modes")
	}

	// Agy: default strict excludes host MCP/symlinks; InheritHostConfig restores both; TextOnly/Ephemeral/computer_use stay strict.
	if got := loadAgyHostACPServers(strictOpts); len(got) != 0 {
		t.Fatalf("strict agy must not load host MCPs, got %+v", got)
	}
	if got := loadAgyHostACPServers(inheritOpts); len(got) != 1 {
		t.Fatalf("inherit agy expected 1 host MCP, got %+v", got)
	}
	for _, tc := range []struct {
		name string
		opts RunOptions
	}{{"textOnly", textOnlyInherit}, {"ephemeral", ephemeralInherit}, {"computer_use", cuInherit}} {
		if got := loadAgyHostACPServers(tc.opts); len(got) != 0 {
			t.Fatalf("%s with InheritHostConfig must stay strict for agy MCPs, got %+v", tc.name, got)
		}
	}
	agyState := filepath.Join(tmp, "state", "agy")
	agyInheritH, err := prepareAgyGeminiDir(agyState, inheritOpts)
	tbMust(t, err)
	if _, err := os.Lstat(filepath.Join(agyInheritH.dir, "config", "GEMINI.md")); err != nil {
		t.Fatalf("inherit agy missing GEMINI.md symlink: %v", err)
	}
	agyStrictH, err := prepareAgyGeminiDir(agyState, strictOpts)
	tbMust(t, err)
	if _, err := os.Lstat(filepath.Join(agyStrictH.dir, "config", "GEMINI.md")); !os.IsNotExist(err) {
		t.Fatalf("strict agy must remove stale GEMINI.md symlink, stat err=%v", err)
	}

	// Codex: inherit keeps [mcp_servers.user_tool] and skills symlink; strict strips both.
	cxState := filepath.Join(tmp, "state", "codex")
	cxInheritH, err := prepareCodexHome(cxState, inheritOpts)
	tbMust(t, err)
	if raw, _ := os.ReadFile(filepath.Join(cxInheritH.dir, "config.toml")); !strings.Contains(string(raw), "user_tool") {
		t.Fatalf("inherit codex config.toml missing user_tool:\n%s", raw)
	}
	if _, err := os.Lstat(filepath.Join(cxInheritH.dir, "skills")); err != nil {
		t.Fatalf("inherit codex missing skills symlink: %v", err)
	}
	cxStrictH, err := prepareCodexHome(cxState, strictOpts)
	tbMust(t, err)
	if raw, _ := os.ReadFile(filepath.Join(cxStrictH.dir, "config.toml")); strings.Contains(string(raw), "user_tool") {
		t.Fatalf("strict codex config.toml must strip user_tool:\n%s", raw)
	}
	if _, err := os.Lstat(filepath.Join(cxStrictH.dir, "skills")); !os.IsNotExist(err) {
		t.Fatalf("strict codex must remove stale skills symlink, stat err=%v", err)
	}

	// Qoder: inherit keeps magpie + AGENTS.md symlink; strict strips both.
	qdState := filepath.Join(tmp, "state", "qoder")
	qdInheritH, err := prepareQoderConfigDir(qdState, inheritOpts)
	tbMust(t, err)
	if raw, _ := os.ReadFile(filepath.Join(qdInheritH.dir, "settings.json")); !strings.Contains(string(raw), "magpie") {
		t.Fatalf("inherit qoder settings.json missing magpie:\n%s", raw)
	}
	qdStrictH, err := prepareQoderConfigDir(qdState, strictOpts)
	tbMust(t, err)
	if raw, _ := os.ReadFile(filepath.Join(qdStrictH.dir, "settings.json")); strings.Contains(string(raw), "magpie") {
		t.Fatalf("strict qoder settings.json must strip magpie:\n%s", raw)
	}

	// OpenCode env: strict isolates XDG_CONFIG_HOME; inherit leaves host default.
	oc := NewOpenCodeHarnessWithDB("", filepath.Join(tmp, "state", "opencode.db"))
	hasXDG := func(env []string) bool {
		for _, kv := range env {
			if strings.HasPrefix(kv, "XDG_CONFIG_HOME=") && strings.TrimPrefix(kv, "XDG_CONFIG_HOME=") != "" {
				return true
			}
		}
		return false
	}
	tbFailIf(t, !hasXDG(oc.opencodeEnvFor(nil, true)), "strict opencode must set isolated XDG_CONFIG_HOME")
	tbFailIf(t, hasXDG(oc.opencodeEnvFor(nil, false)), "inherit opencode must not override XDG_CONFIG_HOME")

	// ListCommands/ListAgents respect contextInheritsHostConfig.
	hasCmd := func(list []SlashCommand, name string) bool {
		for _, c := range list {
			if c.Name == name {
				return true
			}
		}
		return false
	}
	hasAgent := func(list []AgentInfo, name string) bool {
		for _, a := range list {
			if a.Name == name {
				return true
			}
		}
		return false
	}
	inheritCtx := WithInheritHostConfig(context.Background(), true)
	strictCtx := context.Background()
	agyH := NewAgyHarnessWithStateDir(agyState)
	tbFailIf(t, hasCmd(tbVal(agyH.ListCommands(strictCtx, bot))(t), "g-skill"), "strict agy ListCommands leaked g-skill")
	tbFailIf(t, !hasCmd(tbVal(agyH.ListCommands(inheritCtx, bot))(t), "g-skill"), "inherit agy ListCommands missing g-skill")
	tbFailIf(t, hasAgent(tbVal(agyH.ListAgents(strictCtx, bot))(t), "g-agent"), "strict agy ListAgents leaked g-agent")
	tbFailIf(t, !hasAgent(tbVal(agyH.ListAgents(inheritCtx, bot))(t), "g-agent"), "inherit agy ListAgents missing g-agent")
	cxH := NewCodexHarnessWithStateDir(cxState)
	tbFailIf(t, hasCmd(tbVal(cxH.ListCommands(strictCtx, bot))(t), "cx-skill"), "strict codex ListCommands leaked cx-skill")
	tbFailIf(t, !hasCmd(tbVal(cxH.ListCommands(inheritCtx, bot))(t), "cx-skill"), "inherit codex ListCommands missing cx-skill")
	piH := NewPiHarnessWithStateDir(filepath.Join(tmp, "state", "pi"))
	tbFailIf(t, hasCmd(tbVal(piH.ListCommands(strictCtx, bot))(t), "pi-skill"), "strict pi ListCommands leaked pi-skill")
	tbFailIf(t, !hasCmd(tbVal(piH.ListCommands(inheritCtx, bot))(t), "pi-skill"), "inherit pi ListCommands missing pi-skill")
	clH := NewClaudeHarness()
	tbFailIf(t, hasCmd(tbVal(clH.ListCommands(strictCtx, bot))(t), "cl-skill"), "strict claude ListCommands leaked cl-skill")
	tbFailIf(t, !hasCmd(tbVal(clH.ListCommands(inheritCtx, bot))(t), "cl-skill"), "inherit claude ListCommands missing cl-skill")
	tbFailIf(t, hasCmd(tbVal(oc.ListCommands(strictCtx, bot))(t), "oc-skill"), "strict opencode ListCommands leaked oc-skill")
	tbFailIf(t, !hasCmd(tbVal(oc.ListCommands(inheritCtx, bot))(t), "oc-skill"), "inherit opencode ListCommands missing oc-skill")
}

func TestComputerUsePersistentIsolatedDirAcrossHarnessesAndCleanup(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "home")
	stateRoot := filepath.Join(tmp, "state", "harnesses")
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))

	// Populate host dirs with files that MUST stay excluded under strict computer_use isolation.
	hostGeminiCfg := filepath.Join(fakeHome, ".gemini", "config")
	hostCodex := filepath.Join(fakeHome, ".codex")
	hostQoder := filepath.Join(fakeHome, ".qoder")
	for _, d := range []string{hostGeminiCfg, hostCodex, hostQoder} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	tbMust(t, os.WriteFile(filepath.Join(hostGeminiCfg, "GEMINI.md"), []byte("# Host Rules\n"), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(hostGeminiCfg, "mcp_config.json"), []byte(`{"mcpServers":{"host-mcp":{"command":"echo"}}}`), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(hostCodex, "config.toml"), []byte("[mcp_servers.user_mcp]\ncommand = \"echo\"\n"), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(hostQoder, "settings.json"), []byte(`{"mcpServers":{"user_qoder":{"command":"echo"}}}`), 0o600))

	t.Setenv("HOME", fakeHome)
	t.Setenv("PEBBLE_AGY_GEMINI_DIR", "")
	t.Setenv("AGY_GEMINI_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("QODER_CONFIG_DIR", "")
	t.Setenv("QODERCN_CONFIG_DIR", "")

	taskID := "tsk_cu_persist_42"
	cuOpts := RunOptions{
		Bot:       config.BotConfig{ID: "ops", Workspace: ws},
		Ephemeral: false,
		MCPEnv:    map[string]string{"PEBBLE_MCP_ROLE": "computer_use", "PEBBLE_TASK_ID": taskID},
		ExtraEnv:  map[string]string{"PEBBLE_MCP_ROLE": "computer_use", "PEBBLE_TASK_ID": taskID},
	}

	// 1. Agy: Turn 1 -> cleanup (no-op on persistent dir) -> Turn 2 reuses same dir & session files.
	agyState := filepath.Join(stateRoot, "agy")
	agyH1, err := prepareAgyGeminiDir(agyState, cuOpts)
	tbMustf(t, err, "prepareAgyGeminiDir turn 1: %v")
	wantAgyDir := filepath.Join(agyState, "cu-tasks", taskID)
	tbFailIf(t, agyH1.dir != wantAgyDir || agyH1.tempDir != "", "expected persistent agy cu-tasks dir %q with empty tempDir, got dir=%q tempDir=%q", wantAgyDir, agyH1.dir, agyH1.tempDir)
	// Strict config isolation must remain intact.
	mcpRaw := strings.TrimSpace(string(tbVal(os.ReadFile(filepath.Join(agyH1.dir, "config", "mcp_config.json")))(t)))
	tbFailIf(t, mcpRaw != `{"mcpServers":{}}`, "expected empty mcp_config.json in computer_use dir, got %q", mcpRaw)
	if _, serr := os.Stat(filepath.Join(agyH1.dir, "config", "GEMINI.md")); !os.IsNotExist(serr) {
		t.Fatalf("expected host GEMINI.md excluded from computer_use agy dir, err=%v", serr)
	}
	agyConvDir := filepath.Join(agyH1.dir, agyAppDataDir, "conversations")
	tbMust(t, os.MkdirAll(agyConvDir, 0o700))
	tbMust(t, os.WriteFile(filepath.Join(agyConvDir, "cu-agy-sid-1.db"), []byte("turn1-state"), 0o600))
	agyH1.cleanup() // must NOT delete persistent cu-tasks dir

	agyH2, err := prepareAgyGeminiDir(agyState, cuOpts)
	tbMustf(t, err, "prepareAgyGeminiDir turn 2: %v")
	tbFailIf(t, agyH2.dir != wantAgyDir, "expected turn 2 agy dir=%q, got %q", wantAgyDir, agyH2.dir)
	if got := string(tbVal(os.ReadFile(filepath.Join(agyConvDir, "cu-agy-sid-1.db")))(t)); got != "turn1-state" {
		t.Fatalf("expected agy session file preserved across turns, got %q", got)
	}
	fakeAgyBin := filepath.Join(tmp, "agy")
	tbMust(t, os.WriteFile(fakeAgyBin, []byte("#!/bin/sh\n"), 0o755))
	agyHarness := NewAgyHarnessWithStateDir(agyState)
	agyHarness.binary, agyHarness.acpSupported = fakeAgyBin, map[string]bool{fakeAgyBin: true}
	agyCheckOpts := cuOpts
	agyCheckOpts.SessionID = "cu-agy-sid-1"
	tbFailIf(t, !HasRuntimeSessionWithOpts(agyHarness, agyCheckOpts), "expected AgyHarness.HasRuntimeSessionWithOpts=true for cu-tasks session")
	agyMissingOpts := cuOpts
	agyMissingOpts.SessionID = "cu-agy-missing"
	tbFailIf(t, HasRuntimeSessionWithOpts(agyHarness, agyMissingOpts), "expected AgyHarness.HasRuntimeSessionWithOpts=false for missing cu-tasks session")

	// 2. Codex: Turn 1 -> cleanup (no-op) -> Turn 2 reuses same dir & rollout file.
	codexState := filepath.Join(stateRoot, "codex")
	cxH1, err := prepareCodexHome(codexState, cuOpts)
	tbMustf(t, err, "prepareCodexHome turn 1: %v")
	wantCodexDir := filepath.Join(codexState, "cu-tasks", taskID)
	tbFailIf(t, cxH1.dir != wantCodexDir || cxH1.tempDir != "", "expected persistent codex cu-tasks dir %q with empty tempDir, got dir=%q tempDir=%q", wantCodexDir, cxH1.dir, cxH1.tempDir)
	cxCfg := string(tbVal(os.ReadFile(filepath.Join(cxH1.dir, "config.toml")))(t))
	tbFailIf(t, strings.Contains(cxCfg, "user_mcp"), "expected host mcp_servers stripped in computer_use codex dir, got %q", cxCfg)
	cxSessDir := filepath.Join(cxH1.dir, "sessions", "2026")
	tbMust(t, os.MkdirAll(cxSessDir, 0o700))
	tbMust(t, os.WriteFile(filepath.Join(cxSessDir, "rollout-cu-th-1.jsonl"), []byte("{}\n"), 0o600))
	cxH1.cleanup()

	cxH2, err := prepareCodexHome(codexState, cuOpts)
	tbMustf(t, err, "prepareCodexHome turn 2: %v")
	tbFailIf(t, cxH2.dir != wantCodexDir, "expected turn 2 codex dir=%q, got %q", wantCodexDir, cxH2.dir)
	cxHarness := NewCodexHarnessWithStateDir(codexState)
	cxCheckOpts := cuOpts
	cxCheckOpts.SessionID = "cu-th-1"
	tbFailIf(t, !HasRuntimeSessionWithOpts(cxHarness, cxCheckOpts), "expected CodexHarness.HasRuntimeSessionWithOpts=true for cu-tasks rollout")
	cxMissingOpts := cuOpts
	cxMissingOpts.SessionID = "cu-th-missing"
	tbFailIf(t, HasRuntimeSessionWithOpts(cxHarness, cxMissingOpts), "expected CodexHarness.HasRuntimeSessionWithOpts=false for missing cu-tasks rollout")

	// 3. Qoder & custom_acp: Turn 1 -> cleanup (no-op) -> Turn 2 reuses same dir.
	qoderState := filepath.Join(stateRoot, "qoder")
	qH1, err := prepareQoderConfigDirForBinary(qoderState, "qodercli", cuOpts)
	tbMustf(t, err, "prepareQoderConfigDir turn 1: %v")
	wantQoderDir := filepath.Join(qoderState, "cu-tasks", taskID)
	tbFailIf(t, qH1.dir != wantQoderDir || qH1.tempDir != "", "expected persistent qoder cu-tasks dir %q, got dir=%q tempDir=%q", wantQoderDir, qH1.dir, qH1.tempDir)
	tbMust(t, os.WriteFile(filepath.Join(qH1.dir, "session.json"), []byte(`{"id":"q1"}`), 0o600))
	qH1.cleanup()
	qH2, err := prepareQoderConfigDirForBinary(qoderState, "qodercli", cuOpts)
	tbMustf(t, err, "prepareQoderConfigDir turn 2: %v")
	tbFailIf(t, qH2.dir != wantQoderDir, "expected turn 2 qoder dir=%q, got %q", wantQoderDir, qH2.dir)
	if _, serr := os.Stat(filepath.Join(qH2.dir, "session.json")); serr != nil {
		t.Fatalf("expected qoder session file preserved across turns: %v", serr)
	}

	customState := filepath.Join(stateRoot, "custom-acp")
	cH1, err := prepareCustomACPConfigDir("custom-acp", customState, ".custom-acp", cuOpts)
	tbMustf(t, err, "prepareCustomACPConfigDir turn 1: %v")
	wantCustomDir := filepath.Join(customState, "cu-tasks", taskID)
	tbFailIf(t, cH1.dir != wantCustomDir || cH1.tempDir != "", "expected persistent custom_acp cu-tasks dir %q, got dir=%q tempDir=%q", wantCustomDir, cH1.dir, cH1.tempDir)
	cH1.cleanup()

	// 4. Ephemeral=true must still allocate a throwaway temp dir that is removed on cleanup.
	ephOpts := cuOpts
	ephOpts.Ephemeral = true
	ephH, err := prepareAgyGeminiDir(agyState, ephOpts)
	tbMustf(t, err, "prepareAgyGeminiDir ephemeral: %v")
	tbFailIf(t, ephH.tempDir == "" || ephH.dir == wantAgyDir, "expected ephemeral computer_use to use temp dir, got dir=%q tempDir=%q", ephH.dir, ephH.tempDir)
	ephH.cleanup()
	if _, serr := os.Stat(ephH.dir); !os.IsNotExist(serr) {
		t.Fatalf("expected ephemeral dir %q cleaned up, stat err=%v", ephH.dir, serr)
	}

	// 5. CleanupTaskIsolatedState removes cu-tasks/<taskID> across all harness kinds and invalidates HasRuntimeSessionWithOpts.
	CleanupTaskIsolatedState(stateRoot, taskID)
	for _, removedDir := range []string{wantAgyDir, wantCodexDir, wantQoderDir, wantCustomDir} {
		if _, serr := os.Stat(removedDir); !os.IsNotExist(serr) {
			t.Fatalf("expected CleanupTaskIsolatedState to remove %q, stat err=%v", removedDir, serr)
		}
	}
	tbFailIf(t, HasRuntimeSessionWithOpts(agyHarness, agyCheckOpts), "expected AgyHarness.HasRuntimeSessionWithOpts=false after cleanup")
	tbFailIf(t, HasRuntimeSessionWithOpts(cxHarness, cxCheckOpts), "expected CodexHarness.HasRuntimeSessionWithOpts=false after cleanup")
}

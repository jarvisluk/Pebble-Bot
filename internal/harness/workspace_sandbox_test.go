package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPermissionCapabilitiesSupportsNativeSandbox(t *testing.T) {
	t.Parallel()
	tbFailNowIf(t, !CapabilitiesOf(NewCodexHarness()).SupportsNativeSandbox, "expected CodexHarness.PermissionCapabilities().SupportsNativeSandbox == true")
	tbFailNowIf(t, !CapabilitiesOf(NewClaudeHarness()).SupportsNativeSandbox, "expected ClaudeHarness.PermissionCapabilities().SupportsNativeSandbox == true")
	tbFailNowIf(t, CapabilitiesOf(NewAgyHarness()).SupportsNativeSandbox, "expected AgyHarness.PermissionCapabilities().SupportsNativeSandbox == false")
	tbFailNowIf(t, CapabilitiesOf(NewPiHarness()).SupportsNativeSandbox, "expected PiHarness.PermissionCapabilities().SupportsNativeSandbox == false")
}
func TestCodexPoliciesWithSandbox(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, mode                                string
		workspaceSandbox                          bool
		wantApproval, wantSandbox, wantPolicyType string
	}{{name: "auto default backward-compatible", mode: config.PermissionModeAuto, workspaceSandbox: false, wantApproval: "never", wantSandbox: "danger-full-access", wantPolicyType: "dangerFullAccess"}, {name: "auto workspace sandbox opt-in", mode: config.PermissionModeAuto, workspaceSandbox: true, wantApproval: "on-request", wantSandbox: "workspace-write", wantPolicyType: "workspaceWrite"}, {name: "empty mode defaults to auto with sandbox opt-in", mode: "", workspaceSandbox: true, wantApproval: "on-request", wantSandbox: "workspace-write", wantPolicyType: "workspaceWrite"}, {name: "ask mode uses on-request", mode: config.PermissionModeAsk, workspaceSandbox: true, wantApproval: "on-request", wantSandbox: "workspace-write", wantPolicyType: "workspaceWrite"}, {name: "plan mode unchanged", mode: config.PermissionModePlan, workspaceSandbox: true, wantApproval: "never", wantSandbox: "read-only", wantPolicyType: "readOnly"}}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if ap, sb, pt := codexPoliciesWithSandbox(tc.mode, tc.workspaceSandbox); ap != tc.wantApproval || sb != tc.wantSandbox || pt != tc.wantPolicyType {
				t.Fatalf("codexPoliciesWithSandbox(%q, %v) = (%q, %q, %q), want (%q, %q, %q)", tc.mode, tc.workspaceSandbox, ap, sb, pt, tc.wantApproval, tc.wantSandbox, tc.wantPolicyType)
			}
		})
	}
	if ap, sb, pt := codexPolicies(config.PermissionModeAuto); ap != "never" || sb != "danger-full-access" || pt != "dangerFullAccess" {
		t.Fatalf("codexPolicies(auto) = (%q, %q, %q), want backward-compatible danger-full-access", ap, sb, pt)
	}
}
func TestCodexExecModeArgsWithSandbox(t *testing.T) {
	t.Parallel()
	if got := codexExecModeArgsWithSandbox(config.PermissionModeAuto, false); !reflect.DeepEqual(got, []string{"--sandbox", "workspace-write"}) {
		t.Fatalf("auto false = %v, want [--sandbox workspace-write]", got)
	}
	if got := codexExecModeArgsWithSandbox(config.PermissionModeAuto, true); !reflect.DeepEqual(got, []string{"--sandbox", "workspace-write"}) {
		t.Fatalf("auto true = %v, want [--sandbox workspace-write]", got)
	}
	if got := codexExecModeArgsWithSandbox(config.PermissionModeAsk, true); !reflect.DeepEqual(got, []string{"--sandbox", "workspace-write"}) {
		t.Fatalf("ask true = %v, want [--sandbox workspace-write]", got)
	}
	if got := codexExecModeArgsWithSandbox(config.PermissionModePlan, true); !reflect.DeepEqual(got, []string{"--sandbox", "read-only"}) {
		t.Fatalf("plan true = %v, want [--sandbox read-only]", got)
	}
	if got := codexExecModeArgs(config.PermissionModeAuto); !reflect.DeepEqual(got, []string{"--sandbox", "workspace-write"}) {
		t.Fatalf("codexExecModeArgs(auto) = %v, want [--sandbox workspace-write]", got)
	}
}
func TestPoolEnvDigestInvalidatesOnWorkspaceSandboxToggle(t *testing.T) {
	t.Parallel()
	base := RunOptions{Bot: config.BotConfig{ID: "b1", Env: map[string]string{"FOO": "1"}}, ExtraEnv: map[string]string{"PEBBLE_HOP": "0"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-1"}, WorkspaceSandbox: false}
	sandboxed := base
	sandboxed.WorkspaceSandbox = true
	tbFailNowIf(t, poolEnvDigest(base) == poolEnvDigest(sandboxed), "poolEnvDigest must change when RunOptions.WorkspaceSandbox toggles")
	backOff := sandboxed
	backOff.WorkspaceSandbox = false
	tbFailNowIf(t, poolEnvDigest(base) != poolEnvDigest(backOff), "poolEnvDigest must be deterministic when WorkspaceSandbox returns to false")
}
func TestApplyClaudeWorkspaceSandboxArgsMerge(t *testing.T) {
	t.Parallel()
	t.Run("disabled leaves args untouched", func(t *testing.T) {
		t.Parallel()
		in := []string{"-p", "--permission-mode", "bypassPermissions"}
		got := applyClaudeWorkspaceSandboxArgs(in, false)
		tbFailIf(t, !reflect.DeepEqual(got, in), "got %v, want %v", got, in)
	})
	t.Run("enabled appends canonical settings json", func(t *testing.T) {
		t.Parallel()
		in := []string{"-p", "--permission-mode", "bypassPermissions"}
		got, want := applyClaudeWorkspaceSandboxArgs(in, true), []string{"-p", "--permission-mode", "bypassPermissions", "--settings", `{"sandbox":{"enabled":true,"autoAllowBashIfSandboxed":true}}`}
		tbFailIf(t, !reflect.DeepEqual(got, want), "got %v, want %v", got, want)
	})
	t.Run("enabled merges safely with existing inline settings json", func(t *testing.T) {
		t.Parallel()
		in := []string{"-p", "--settings", `{"theme":"dark","sandbox":{"excludedCommands":["docker"]}}`}
		got := applyClaudeWorkspaceSandboxArgs(in, true)
		tbFailIf(t, len(got) != 3 || got[1] != "--settings", "unexpected merged args: %v", got)
		var doc map[string]any
		if err := json.Unmarshal([]byte(got[2]), &doc); err != nil {
			t.Fatalf("unmarshal merged settings: %v (raw=%q)", err, got[2])
		}
		tbFailIf(t, doc["theme"] != "dark", "existing setting theme lost: %+v", doc)
		sb, _ := doc["sandbox"].(map[string]any)
		tbFailIf(t, sb == nil || sb["enabled"] != true || sb["autoAllowBashIfSandboxed"] != true, "sandbox overlay missing: %+v", sb)
		excl, _ := sb["excludedCommands"].([]any)
		tbFailIf(t, len(excl) != 1 || excl[0] != "docker", "existing sandbox.excludedCommands lost: %+v", sb)
	})
	t.Run("enabled merges safely with --settings=<file>", func(t *testing.T) {
		t.Parallel()
		settingsFile := filepath.Join(t.TempDir(), "settings.json")
		tbMust(t, os.WriteFile(settingsFile, []byte(`{"cleanupPeriodDays":7}`), 0o600))
		in := []string{"-p", "--settings=" + settingsFile}
		got := applyClaudeWorkspaceSandboxArgs(in, true)
		tbFailIf(t, len(got) != 2 || !strings.HasPrefix(got[1], "--settings="), "unexpected args: %v", got)
		var doc map[string]any
		tbMustf(t, json.Unmarshal([]byte(strings.TrimPrefix(got[1], "--settings=")), &doc), "unmarshal merged file settings: %v")
		tbFailIf(t, doc["cleanupPeriodDays"] != float64(7), "existing file setting lost: %+v", doc)
		sb, _ := doc["sandbox"].(map[string]any)
		tbFailIf(t, sb == nil || sb["enabled"] != true || sb["autoAllowBashIfSandboxed"] != true, "sandbox overlay missing: %+v", sb)
	})
}
func TestCodexAppServerAndExecWorkspaceSandboxAndPoolEviction(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	t.Run("app-server toggles sandbox policy and evicts pooled proc", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		logFile, pidFile, script := filepath.Join(dir, "app-sandbox.log"), filepath.Join(dir, "app-sandbox-pids.log"), filepath.Join(dir, "mock-codex-app-sb")
		body := `#!/bin/sh
echo "PID:$$" >> "` + pidFile + `"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"codex-test"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      echo "THREAD_START:$line" >> "` + logFile + `"
      printf '{"id":%s,"result":{"thread":{"id":"th-sb-1"}}}\n' "$id"
      ;;
    *'"method":"thread/resume"'*)
      echo "THREAD_RESUME:$line" >> "` + logFile + `"
      printf '{"id":%s,"result":{"thread":{"id":"th-sb-1"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      echo "TURN_START:$line" >> "` + logFile + `"
      printf '{"id":%s,"result":{"turn":{"id":"t1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"item/agentMessage/delta","params":{"threadId":"th-sb-1","delta":"ok"}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"th-sb-1","turn":{"id":"t1","status":"completed"}}}\n'
      ;;
  esac
done
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h := NewCodexHarness()
		h.binary, h.appServerSupported = script, map[string]bool{script: true}
		defer h.Close()
		bot := config.BotConfig{ID: "cx-sb", Workspace: ws, PermissionMode: config.PermissionModeAuto}
		res1 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "turn 1 unsandboxed", WorkspaceSandbox: false}))(t, "turn 1: %v")
		tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "turn 2 reused", WorkspaceSandbox: false})), "turn 2: %v")
		tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "turn 3 sandboxed", WorkspaceSandbox: true})), "turn 3: %v")
		tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "turn 4 sandboxed reused", WorkspaceSandbox: true})), "turn 4: %v")
		pidRaw := tbVal(os.ReadFile(pidFile))(t)
		pids := strings.Split(strings.TrimSpace(string(pidRaw)), "\n")
		tbFailIf(t, len(pids) != 2, "expected exactly 2 codex app-server spawns (evicted once on WorkspaceSandbox toggle), got %d:\n%s", len(pids), pidRaw)
		logRaw := tbVal(os.ReadFile(logFile))(t)
		logText := string(logRaw)
		for _, want := range []string{`"approvalPolicy":"never"`, `"sandbox":"danger-full-access"`, `"sandboxPolicy":{"type":"dangerFullAccess"}`, `"sandbox":"workspace-write"`, `"sandboxPolicy":{"type":"workspaceWrite"}`} {
			tbFailIf(t, !strings.Contains(logText, want), "codex app-server log missing %q:\n%s", want, logText)
		}
	})
	t.Run("exec fallback uses --sandbox workspace-write", func(t *testing.T) {
		t.Parallel()
		acquireShellSlot(t)
		argsFile, script := filepath.Join(dir, "exec-sb-args.log"), filepath.Join(dir, "mock-codex-exec-sb")
		body := `#!/bin/sh
echo "ARGS:$*" >> "` + argsFile + `"
cat >/dev/null
echo '{"type":"thread.started","thread_id":"th-exec-sb"}'
echo '{"type":"item.completed","item":{"id":"m1","type":"agent_message","text":"ok"}}'
echo '{"type":"turn.completed"}'
`
		tbMust(t, os.WriteFile(script, []byte(body), 0o755))
		h, bot := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: false}}, config.BotConfig{ID: "cx-exec-sb", Workspace: ws, PermissionMode: config.PermissionModeAuto}
		tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "unsandboxed", WorkspaceSandbox: false})), "exec unsandboxed: %v")
		tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "sandboxed", WorkspaceSandbox: true})), "exec sandboxed: %v")
		raw := tbVal(os.ReadFile(argsFile))(t)
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		tbFailIf(t, len(lines) != 2, "expected 2 exec runs, got %d:\n%s", len(lines), raw)
		tbLazyF(t, !strings.Contains(lines[0], "exec --json --sandbox workspace-write -"), "unsandboxed exec args = %q, want --sandbox workspace-write", func() []any { return []any{lines[0]} })
		tbLazyF(t, !strings.Contains(lines[1], "exec --json --sandbox workspace-write -"), "sandboxed exec args = %q, want --sandbox workspace-write", func() []any { return []any{lines[1]} })
	})
}
func TestClaudeWorkspaceSandboxFlagsTextOnlyAndPoolEviction(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	argsLog, pidLog, settingsLog, fakeClaude := filepath.Join(tmp, "claude-sb-args.log"), filepath.Join(tmp, "claude-sb-pids.log"), filepath.Join(tmp, "claude-sb-settings.log"), filepath.Join(tmp, "fake-claude-sb")
	script := `#!/bin/sh
echo "PID:$$" >> "` + pidLog + `"
echo "ARGS:$*" >> "` + argsLog + `"
prev=""
for arg in "$@"; do
  if [ "$prev" = "--settings" ]; then
    printf '%s\n' "$arg" >> "` + settingsLog + `"
    prev=""
    continue
  fi
  case "$arg" in
    --settings) prev="--settings" ;;
    --settings=*) printf '%s\n' "${arg#--settings=}" >> "` + settingsLog + `" ;;
  esac
done
while IFS= read -r line; do
  case "$line" in
    *'"type":"user"'*)
      printf '{"type":"result","session_id":"cl-sb-1","is_error":false,"result":"ok"}\n'
      ;;
  esac
done
`
	tbMust(t, os.WriteFile(fakeClaude, []byte(script), 0o755))
	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()
	bot := config.BotConfig{ID: "cl-sb", Workspace: ws, PermissionMode: config.PermissionModeAuto}
	res1 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "t1 unsandboxed", WorkspaceSandbox: false}))(t, "t1: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "t2 reused", WorkspaceSandbox: false})), "t2: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "t3 sandboxed", WorkspaceSandbox: true})), "t3: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "t4 sandboxed reused", WorkspaceSandbox: true})), "t4: %v")
	tbMustf(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "t5 textOnly sandboxed", TextOnly: true, WorkspaceSandbox: true})), "t5: %v")
	pidRaw := tbVal(os.ReadFile(pidLog))(t)
	pids := strings.Split(strings.TrimSpace(string(pidRaw)), "\n")
	tbFailIf(t, len(pids) != 3, "expected 3 claude spawns (unsandboxed pooled + sandboxed pooled + unpooled textOnly), got %d:\n%s", len(pids), pidRaw)
	argsRaw := tbVal(os.ReadFile(argsLog))(t)
	argLines := strings.Split(strings.TrimSpace(string(argsRaw)), "\n")
	tbFailIf(t, len(argLines) != 3, "expected 3 arg lines, got %d:\n%s", len(argLines), argsRaw)
	settingsRaw := tbVal(os.ReadFile(settingsLog))(t)
	settingsLines := strings.Split(strings.TrimSpace(string(settingsRaw)), "\n")
	tbFailIf(t, len(settingsLines) != 3, "expected exactly one --settings per spawn (3 total), got %d:\n%s", len(settingsLines), settingsRaw)
	var doc0, doc1, doc2 map[string]any
	tbMustf(t, json.Unmarshal([]byte(settingsLines[0]), &doc0), "parse turn 1 settings: %v")
	tbFailIf(t, doc0["disableAllHooks"] != true || doc0["sandbox"] != nil, "unsandboxed claude must have disableAllHooks without sandbox: %+v", doc0)
	tbMustf(t, json.Unmarshal([]byte(settingsLines[1]), &doc1), "parse turn 3 settings: %v")
	sb1, _ := doc1["sandbox"].(map[string]any)
	tbFailIf(t, doc1["disableAllHooks"] != true || sb1 == nil || sb1["enabled"] != true || sb1["autoAllowBashIfSandboxed"] != true, "sandboxed claude settings missing disableAllHooks or sandbox: %+v", doc1)
	tbLazyF(t, !strings.Contains(argLines[1], "--permission-mode bypassPermissions"), "sandboxed claude args missing --permission-mode bypassPermissions: %s", func() []any { return []any{argLines[1]} })
	tbMustf(t, json.Unmarshal([]byte(settingsLines[2]), &doc2), "parse turn 5 settings: %v")
	sb2, _ := doc2["sandbox"].(map[string]any)
	tbFailIf(t, doc2["disableAllHooks"] != true || sb2 == nil || sb2["enabled"] != true || sb2["autoAllowBashIfSandboxed"] != true, "textOnly sandboxed claude settings missing disableAllHooks or sandbox: %+v", doc2)
	tbLazyF(t, !strings.Contains(argLines[2], "--strict-mcp-config") || !strings.Contains(argLines[2], "--tools"), "textOnly sandboxed claude args broke textOnly flags: %s", func() []any { return []any{argLines[2]} })
}

package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"bot-hub/internal/config"
)

func TestPermissionCapabilitiesSupportsNativeSandbox(t *testing.T) {
	t.Parallel()

	if !CapabilitiesOf(NewCodexHarness()).SupportsNativeSandbox {
		t.Fatal("expected CodexHarness.PermissionCapabilities().SupportsNativeSandbox == true")
	}
	if !CapabilitiesOf(NewClaudeHarness()).SupportsNativeSandbox {
		t.Fatal("expected ClaudeHarness.PermissionCapabilities().SupportsNativeSandbox == true")
	}
	if CapabilitiesOf(NewAgyHarness()).SupportsNativeSandbox {
		t.Fatal("expected AgyHarness.PermissionCapabilities().SupportsNativeSandbox == false")
	}
	if CapabilitiesOf(NewPiHarness()).SupportsNativeSandbox {
		t.Fatal("expected PiHarness.PermissionCapabilities().SupportsNativeSandbox == false")
	}
}

func TestCodexPoliciesWithSandbox(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		mode             string
		workspaceSandbox bool
		wantApproval     string
		wantSandbox      string
		wantPolicyType   string
	}{
		{
			name:             "auto default backward-compatible",
			mode:             config.PermissionModeAuto,
			workspaceSandbox: false,
			wantApproval:     "never",
			wantSandbox:      "danger-full-access",
			wantPolicyType:   "dangerFullAccess",
		},
		{
			name:             "auto workspace sandbox opt-in",
			mode:             config.PermissionModeAuto,
			workspaceSandbox: true,
			wantApproval:     "never",
			wantSandbox:      "workspace-write",
			wantPolicyType:   "workspaceWrite",
		},
		{
			name:             "empty mode defaults to auto with sandbox opt-in",
			mode:             "",
			workspaceSandbox: true,
			wantApproval:     "never",
			wantSandbox:      "workspace-write",
			wantPolicyType:   "workspaceWrite",
		},
		{
			name:             "ask mode unchanged",
			mode:             config.PermissionModeAsk,
			workspaceSandbox: true,
			wantApproval:     "untrusted",
			wantSandbox:      "workspace-write",
			wantPolicyType:   "workspaceWrite",
		},
		{
			name:             "plan mode unchanged",
			mode:             config.PermissionModePlan,
			workspaceSandbox: true,
			wantApproval:     "never",
			wantSandbox:      "read-only",
			wantPolicyType:   "readOnly",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ap, sb, pt := codexPoliciesWithSandbox(tc.mode, tc.workspaceSandbox)
			if ap != tc.wantApproval || sb != tc.wantSandbox || pt != tc.wantPolicyType {
				t.Fatalf("codexPoliciesWithSandbox(%q, %v) = (%q, %q, %q), want (%q, %q, %q)",
					tc.mode, tc.workspaceSandbox, ap, sb, pt,
					tc.wantApproval, tc.wantSandbox, tc.wantPolicyType)
			}
		})
	}

	// Verify codexPolicies wrapper preserves legacy default behavior.
	ap, sb, pt := codexPolicies(config.PermissionModeAuto)
	if ap != "never" || sb != "danger-full-access" || pt != "dangerFullAccess" {
		t.Fatalf("codexPolicies(auto) = (%q, %q, %q), want backward-compatible danger-full-access", ap, sb, pt)
	}
}

func TestCodexExecModeArgsWithSandbox(t *testing.T) {
	t.Parallel()

	if got := codexExecModeArgsWithSandbox(config.PermissionModeAuto, false); !reflect.DeepEqual(got, []string{"--full-auto"}) {
		t.Fatalf("auto false = %v, want [--full-auto]", got)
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
	if got := codexExecModeArgs(config.PermissionModeAuto); !reflect.DeepEqual(got, []string{"--full-auto"}) {
		t.Fatalf("codexExecModeArgs(auto) = %v, want [--full-auto]", got)
	}
}

func TestPoolEnvDigestInvalidatesOnWorkspaceSandboxToggle(t *testing.T) {
	t.Parallel()

	base := RunOptions{
		Bot:              config.BotConfig{ID: "b1", Env: map[string]string{"FOO": "1"}},
		ExtraEnv:         map[string]string{"PEBBLE_HOP": "0"},
		MCPEnv:           map[string]string{"PEBBLE_API_TOKEN": "tok-1"},
		WorkspaceSandbox: false,
	}
	sandboxed := base
	sandboxed.WorkspaceSandbox = true

	if poolEnvDigest(base) == poolEnvDigest(sandboxed) {
		t.Fatal("poolEnvDigest must change when RunOptions.WorkspaceSandbox toggles")
	}

	backOff := sandboxed
	backOff.WorkspaceSandbox = false
	if poolEnvDigest(base) != poolEnvDigest(backOff) {
		t.Fatal("poolEnvDigest must be deterministic when WorkspaceSandbox returns to false")
	}
}

func TestApplyClaudeWorkspaceSandboxArgsMerge(t *testing.T) {
	t.Parallel()

	t.Run("disabled leaves args untouched", func(t *testing.T) {
		t.Parallel()
		in := []string{"-p", "--permission-mode", "bypassPermissions"}
		got := applyClaudeWorkspaceSandboxArgs(in, false)
		if !reflect.DeepEqual(got, in) {
			t.Fatalf("got %v, want %v", got, in)
		}
	})

	t.Run("enabled appends canonical settings json", func(t *testing.T) {
		t.Parallel()
		in := []string{"-p", "--permission-mode", "bypassPermissions"}
		got := applyClaudeWorkspaceSandboxArgs(in, true)
		want := []string{"-p", "--permission-mode", "bypassPermissions", "--settings", `{"sandbox":{"enabled":true,"autoAllowBashIfSandboxed":true}}`}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("enabled merges safely with existing inline settings json", func(t *testing.T) {
		t.Parallel()
		in := []string{"-p", "--settings", `{"theme":"dark","sandbox":{"excludedCommands":["docker"]}}`}
		got := applyClaudeWorkspaceSandboxArgs(in, true)
		if len(got) != 3 || got[1] != "--settings" {
			t.Fatalf("unexpected merged args: %v", got)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(got[2]), &doc); err != nil {
			t.Fatalf("unmarshal merged settings: %v (raw=%q)", err, got[2])
		}
		if doc["theme"] != "dark" {
			t.Fatalf("existing setting theme lost: %+v", doc)
		}
		sb, _ := doc["sandbox"].(map[string]any)
		if sb == nil || sb["enabled"] != true || sb["autoAllowBashIfSandboxed"] != true {
			t.Fatalf("sandbox overlay missing: %+v", sb)
		}
		excl, _ := sb["excludedCommands"].([]any)
		if len(excl) != 1 || excl[0] != "docker" {
			t.Fatalf("existing sandbox.excludedCommands lost: %+v", sb)
		}
	})

	t.Run("enabled merges safely with --settings=<file>", func(t *testing.T) {
		t.Parallel()
		settingsFile := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(settingsFile, []byte(`{"cleanupPeriodDays":7}`), 0o600); err != nil {
			t.Fatal(err)
		}
		in := []string{"-p", "--settings=" + settingsFile}
		got := applyClaudeWorkspaceSandboxArgs(in, true)
		if len(got) != 2 || !strings.HasPrefix(got[1], "--settings=") {
			t.Fatalf("unexpected args: %v", got)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(got[1], "--settings=")), &doc); err != nil {
			t.Fatalf("unmarshal merged file settings: %v", err)
		}
		if doc["cleanupPeriodDays"] != float64(7) {
			t.Fatalf("existing file setting lost: %+v", doc)
		}
		sb, _ := doc["sandbox"].(map[string]any)
		if sb == nil || sb["enabled"] != true || sb["autoAllowBashIfSandboxed"] != true {
			t.Fatalf("sandbox overlay missing: %+v", sb)
		}
	})
}

func TestCodexAppServerAndExecWorkspaceSandboxAndPoolEviction(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("app-server toggles sandbox policy and evicts pooled proc", func(t *testing.T) {
		t.Parallel()
		logFile := filepath.Join(dir, "app-sandbox.log")
		pidFile := filepath.Join(dir, "app-sandbox-pids.log")
		script := filepath.Join(dir, "mock-codex-app-sb")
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
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}

		h := NewCodexHarness()
		h.binary = script
		h.appServerSupported = map[string]bool{script: true}
		defer h.Close()

		bot := config.BotConfig{ID: "cx-sb", Workspace: ws, PermissionMode: config.PermissionModeAuto}

		// Turn 1: WorkspaceSandbox=false -> danger-full-access / dangerFullAccess
		res1, err := h.RunTurn(context.Background(), RunOptions{
			Bot:              bot,
			Prompt:           "turn 1 unsandboxed",
			WorkspaceSandbox: false,
		})
		if err != nil {
			t.Fatalf("turn 1: %v", err)
		}

		// Turn 2: same SessionID & WorkspaceSandbox=false -> MUST reuse warm pooled proc.
		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:              bot,
			SessionID:        res1.SessionID,
			Prompt:           "turn 2 reused",
			WorkspaceSandbox: false,
		}); err != nil {
			t.Fatalf("turn 2: %v", err)
		}

		// Turn 3: toggle WorkspaceSandbox=true -> MUST evict pooled proc & respawn with workspace-write / workspaceWrite!
		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:              bot,
			SessionID:        res1.SessionID,
			Prompt:           "turn 3 sandboxed",
			WorkspaceSandbox: true,
		}); err != nil {
			t.Fatalf("turn 3: %v", err)
		}

		// Turn 4: keep WorkspaceSandbox=true -> MUST reuse the newly spawned sandboxed proc.
		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:              bot,
			SessionID:        res1.SessionID,
			Prompt:           "turn 4 sandboxed reused",
			WorkspaceSandbox: true,
		}); err != nil {
			t.Fatalf("turn 4: %v", err)
		}

		pidRaw, err := os.ReadFile(pidFile)
		if err != nil {
			t.Fatal(err)
		}
		pids := strings.Split(strings.TrimSpace(string(pidRaw)), "\n")
		if len(pids) != 2 {
			t.Fatalf("expected exactly 2 codex app-server spawns (evicted once on WorkspaceSandbox toggle), got %d:\n%s", len(pids), pidRaw)
		}

		logRaw, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatal(err)
		}
		logText := string(logRaw)
		for _, want := range []string{
			`"approvalPolicy":"never"`,
			`"sandbox":"danger-full-access"`,
			`"sandboxPolicy":{"type":"dangerFullAccess"}`,
			`"sandbox":"workspace-write"`,
			`"sandboxPolicy":{"type":"workspaceWrite"}`,
		} {
			if !strings.Contains(logText, want) {
				t.Fatalf("codex app-server log missing %q:\n%s", want, logText)
			}
		}
	})

	t.Run("exec fallback toggles --full-auto vs --sandbox workspace-write", func(t *testing.T) {
		t.Parallel()
		argsFile := filepath.Join(dir, "exec-sb-args.log")
		script := filepath.Join(dir, "mock-codex-exec-sb")
		body := `#!/bin/sh
echo "ARGS:$*" >> "` + argsFile + `"
cat >/dev/null
echo '{"type":"thread.started","thread_id":"th-exec-sb"}'
echo '{"type":"item.completed","item":{"id":"m1","type":"agent_message","text":"ok"}}'
echo '{"type":"turn.completed"}'
`
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}

		h := &CodexHarness{binary: script, appServerSupported: map[string]bool{script: false}}
		bot := config.BotConfig{ID: "cx-exec-sb", Workspace: ws, PermissionMode: config.PermissionModeAuto}

		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:              bot,
			Prompt:           "unsandboxed",
			WorkspaceSandbox: false,
		}); err != nil {
			t.Fatalf("exec unsandboxed: %v", err)
		}
		if _, err := h.RunTurn(context.Background(), RunOptions{
			Bot:              bot,
			Prompt:           "sandboxed",
			WorkspaceSandbox: true,
		}); err != nil {
			t.Fatalf("exec sandboxed: %v", err)
		}

		raw, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) != 2 {
			t.Fatalf("expected 2 exec runs, got %d:\n%s", len(lines), raw)
		}
		if !strings.Contains(lines[0], "exec --json --full-auto -") {
			t.Fatalf("unsandboxed exec args = %q, want --full-auto", lines[0])
		}
		if !strings.Contains(lines[1], "exec --json --sandbox workspace-write -") {
			t.Fatalf("sandboxed exec args = %q, want --sandbox workspace-write", lines[1])
		}
	})
}

func TestClaudeWorkspaceSandboxFlagsTextOnlyAndPoolEviction(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	argsLog := filepath.Join(tmp, "claude-sb-args.log")
	pidLog := filepath.Join(tmp, "claude-sb-pids.log")
	settingsLog := filepath.Join(tmp, "claude-sb-settings.log")
	fakeClaude := filepath.Join(tmp, "fake-claude-sb")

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
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := &ClaudeHarness{binary: fakeClaude, cmdCache: make(map[string][]SlashCommand)}
	defer h.Close()

	bot := config.BotConfig{ID: "cl-sb", Workspace: ws, PermissionMode: config.PermissionModeAuto}

	// Turn 1: WorkspaceSandbox=false -> baseline disableAllHooks only (no sandbox overlay).
	res1, err := h.RunTurn(context.Background(), RunOptions{
		Bot:              bot,
		Prompt:           "t1 unsandboxed",
		WorkspaceSandbox: false,
	})
	if err != nil {
		t.Fatalf("t1: %v", err)
	}

	// Turn 2: same SessionID & WorkspaceSandbox=false -> reused pooled proc.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:              bot,
		SessionID:        res1.SessionID,
		Prompt:           "t2 reused",
		WorkspaceSandbox: false,
	}); err != nil {
		t.Fatalf("t2: %v", err)
	}

	// Turn 3: toggle WorkspaceSandbox=true -> evicts pooled proc, spawns with merged sandbox+disableAllHooks --settings JSON and --permission-mode bypassPermissions.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:              bot,
		SessionID:        res1.SessionID,
		Prompt:           "t3 sandboxed",
		WorkspaceSandbox: true,
	}); err != nil {
		t.Fatalf("t3: %v", err)
	}

	// Turn 4: WorkspaceSandbox=true with same SessionID -> reused sandboxed proc.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:              bot,
		SessionID:        res1.SessionID,
		Prompt:           "t4 sandboxed reused",
		WorkspaceSandbox: true,
	}); err != nil {
		t.Fatalf("t4: %v", err)
	}

	// Turn 5: TextOnly + WorkspaceSandbox=true (unpooled) -> keeps --tools "" and --strict-mcp-config intact alongside merged --settings.
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:              bot,
		Prompt:           "t5 textOnly sandboxed",
		TextOnly:         true,
		WorkspaceSandbox: true,
	}); err != nil {
		t.Fatalf("t5: %v", err)
	}

	pidRaw, err := os.ReadFile(pidLog)
	if err != nil {
		t.Fatal(err)
	}
	pids := strings.Split(strings.TrimSpace(string(pidRaw)), "\n")
	if len(pids) != 3 {
		t.Fatalf("expected 3 claude spawns (unsandboxed pooled + sandboxed pooled + unpooled textOnly), got %d:\n%s", len(pids), pidRaw)
	}

	argsRaw, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	argLines := strings.Split(strings.TrimSpace(string(argsRaw)), "\n")
	if len(argLines) != 3 {
		t.Fatalf("expected 3 arg lines, got %d:\n%s", len(argLines), argsRaw)
	}

	settingsRaw, err := os.ReadFile(settingsLog)
	if err != nil {
		t.Fatal(err)
	}
	settingsLines := strings.Split(strings.TrimSpace(string(settingsRaw)), "\n")
	if len(settingsLines) != 3 {
		t.Fatalf("expected exactly one --settings per spawn (3 total), got %d:\n%s", len(settingsLines), settingsRaw)
	}
	var doc0, doc1, doc2 map[string]any
	if err := json.Unmarshal([]byte(settingsLines[0]), &doc0); err != nil {
		t.Fatalf("parse turn 1 settings: %v", err)
	}
	if doc0["disableAllHooks"] != true || doc0["sandbox"] != nil {
		t.Fatalf("unsandboxed claude must have disableAllHooks without sandbox: %+v", doc0)
	}
	if err := json.Unmarshal([]byte(settingsLines[1]), &doc1); err != nil {
		t.Fatalf("parse turn 3 settings: %v", err)
	}
	sb1, _ := doc1["sandbox"].(map[string]any)
	if doc1["disableAllHooks"] != true || sb1 == nil || sb1["enabled"] != true || sb1["autoAllowBashIfSandboxed"] != true {
		t.Fatalf("sandboxed claude settings missing disableAllHooks or sandbox: %+v", doc1)
	}
	if !strings.Contains(argLines[1], "--permission-mode bypassPermissions") {
		t.Fatalf("sandboxed claude args missing --permission-mode bypassPermissions: %s", argLines[1])
	}
	if err := json.Unmarshal([]byte(settingsLines[2]), &doc2); err != nil {
		t.Fatalf("parse turn 5 settings: %v", err)
	}
	sb2, _ := doc2["sandbox"].(map[string]any)
	if doc2["disableAllHooks"] != true || sb2 == nil || sb2["enabled"] != true || sb2["autoAllowBashIfSandboxed"] != true {
		t.Fatalf("textOnly sandboxed claude settings missing disableAllHooks or sandbox: %+v", doc2)
	}
	if !strings.Contains(argLines[2], "--strict-mcp-config") || !strings.Contains(argLines[2], "--tools") {
		t.Fatalf("textOnly sandboxed claude args broke textOnly flags: %s", argLines[2])
	}
}

package harness

import (
	"bot-hub/internal/config"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var shellTestSem = make(chan struct{}, min(12, max(4, runtime.GOMAXPROCS(0))))

func acquireShellSlot(t *testing.T) {
	t.Helper()
	shellTestSem <- struct{}{}
	t.Cleanup(func() { <-shellTestSem })
}
func TestScanSkillDirsFollowsSymlinksAndSharedSkills(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws, realSkill := t.TempDir(), filepath.Join(t.TempDir(), "my-skill")
	tbMust(t, os.MkdirAll(realSkill, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(realSkill, "SKILL.md"), []byte("---\nname: linked-skill\ndescription: 软链技能\n---\n"), 0o644))
	sharedDir := filepath.Join(ws, ".agents", "skills")
	tbMust(t, os.MkdirAll(sharedDir, 0o755))
	tbMust(t, os.Symlink(realSkill, filepath.Join(sharedDir, "my-skill")))
	hostSharedDir := filepath.Join(home, ".agents", "skills", "global-only")
	tbMust(t, os.MkdirAll(hostSharedDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(hostSharedDir, "SKILL.md"), []byte("---\nname: global-only\ndescription: host\n---\n"), 0o644))
	got := scanSharedSkills(ws)
	tbFailIf(t, len(got) != 1 || got[0].Name != "linked-skill" || got[0].Source != "skill" || got[0].Description != "软链技能", "unexpected shared symlinked skills: %+v", got)
}
func TestScanAgentsDirMarkdownAndTOML(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tbMust(t, os.WriteFile(filepath.Join(dir, "Explore.md"), []byte("---\nname: Explore\ndescription: 代码检索\n---\nbody\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(dir, "reviewer.toml"), []byte("name = \"grok-reviewer\"\ndescription = \"代码评审员\"\n[model]\nname = \"ignored\"\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(dir, ".hidden.md"), []byte("---\nname: hidden\n---\n"), 0o644))
	got := scanAgentsDir(dir)
	tbFailIf(t, len(got) != 2, "expected 2 agents, got %+v", got)
	byName := map[string]string{}
	for _, a := range got {
		byName[a.Name] = a.Description
	}
	tbFailIf(t, byName["Explore"] != "代码检索" || byName["grok-reviewer"] != "代码评审员", "unexpected agents parsed: %+v", byName)
}
func TestHarnessesListCommandsAndAgents(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()
	tbMust(t, os.MkdirAll(filepath.Join(ws, ".agents", "skills", "shared-skill"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(ws, ".agents", "skills", "shared-skill", "SKILL.md"), []byte("---\ndescription: 共享技能\n---\n"), 0o644))
	tbMust(t, os.MkdirAll(filepath.Join(ws, ".claude", "agents"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(ws, ".claude", "agents", "custom.md"), []byte("---\ndescription: 自定义代理\n---\n"), 0o644))
	ctx, bot, claude := context.Background(), config.BotConfig{ID: "b1", Workspace: ws}, NewClaudeHarness()
	defer claude.Close()
	cCmds := tbVal(claude.ListCommands(ctx, bot))(t)
	assertHasCommand(t, cCmds, "help")
	assertHasCommand(t, cCmds, "shared-skill")
	cAgents := tbVal(claude.ListAgents(ctx, bot))(t)
	assertHasAgent(t, cAgents, "Explore")
	assertHasAgent(t, cAgents, "custom")
	agy := NewAgyHarness()
	aCmds := tbVal(agy.ListCommands(ctx, bot))(t)
	assertHasCommand(t, aCmds, "goal")
	assertHasCommand(t, aCmds, "shared-skill")
	dsh := NewDshHarness()
	dCmds := tbVal(dsh.ListCommands(ctx, bot))(t)
	assertLacksCommand(t, dCmds, "compact")
	assertHasCommand(t, dCmds, "shared-skill")
}
func TestHarnessSupportsCompactCapabilities(t *testing.T) {
	t.Parallel()
	cases := []struct {
		h    Harness
		want bool
	}{{NewAgyHarness(), true}, {NewCodexHarness(), true}, {NewClaudeHarness(), true}, {NewOpenCodeHarness(""), true}, {NewPiHarness(), true}, {NewDshHarness(), false}, {NewCodeBuddyHarness(), false}}
	for _, tc := range cases {
		if got := SupportsCompact(tc.h); got != tc.want {
			t.Fatalf("SupportsCompact(%s) = %v, want %v", tc.h.Kind(), got, tc.want)
		}
	}
	tbFailNowIf(t, !IsCompactCommand("/compact") || !IsCompactCommand("  /COMPACT focus on tests  "), "expected IsCompactCommand to match /compact and /compact <args>")
	tbFailNowIf(t, IsCompactCommand("/compaction") || IsCompactCommand("compact") || IsCompactCommand(""), "expected IsCompactCommand to reject non-/compact prompts")
}

func TestDefaultRegistry14HarnessCompactionParity(t *testing.T) {
	t.Parallel()
	reg := NewDefaultRegistry(&config.HubConfig{})
	defer reg.Close()
	all := reg.All()
	wantCompact := map[string]bool{
		"opencode":  true,
		"codebuddy": false,
		"qoder":     false,
		"codex":     true,
		"claude":    true,
		"grok":      false,
		"trae":      false,
		"pi":        true,
		"dsh":       false,
		"agy":       true,
		"copilot":   false,
		"kimi":      false,
		"qwen":      false,
		"minimax":   false,
	}
	wantNativeAutoCompact := map[string]bool{
		"codex": true,
	}
	if len(all) != len(wantCompact) {
		t.Fatalf("NewDefaultRegistry returned %d harnesses, want %d", len(all), len(wantCompact))
	}
	seen := make(map[string]bool, len(all))
	for _, h := range all {
		kind := h.Kind()
		seen[kind] = true
		expCompact, ok := wantCompact[kind]
		if !ok {
			t.Fatalf("unexpected built-in harness %q in default registry", kind)
		}
		if got := SupportsCompact(h); got != expCompact {
			t.Fatalf("SupportsCompact(%s) = %v, want %v", kind, got, expCompact)
		}
		if h.Label() == "" {
			t.Fatalf("harness %q returned empty label", kind)
		}
		// Verify HandlesNativeAutoCompact contract is deterministic with explicit 200K/75% options.
		if kind != "claude" {
			opts := RunOptions{Bot: config.BotConfig{ID: "t-" + kind, Harness: kind}, ContextWindowTokens: 200000, AutoCompactThresholdPct: 75}
			if got, exp := HandlesNativeAutoCompact(h, opts), wantNativeAutoCompact[kind]; got != exp {
				t.Fatalf("HandlesNativeAutoCompact(%s) = %v, want %v", kind, got, exp)
			}
		}
	}
	for kind := range wantCompact {
		if !seen[kind] {
			t.Fatalf("missing built-in harness %q in default registry", kind)
		}
	}
}
func assertHasCommand(t *testing.T, cmds []SlashCommand, name string) {
	t.Helper()
	for _, c := range cmds {
		if c.Name == name {
			return
		}
	}
	t.Fatalf("expected command %q in %+v", name, cmds)
}
func assertLacksCommand(t *testing.T, cmds []SlashCommand, name string) {
	t.Helper()
	for _, c := range cmds {
		tbFailIf(t, c.Name == name, "did not expect command %q in %+v", name, cmds)
	}
}
func assertHasAgent(t *testing.T, agents []AgentInfo, name string) {
	t.Helper()
	for _, a := range agents {
		if a.Name == name {
			return
		}
	}
	t.Fatalf("expected agent %q in %+v", name, agents)
}
func TestEnsureWorkspacePebbleSetupSkillDiscoveredByHarnesses(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	cfg, ocBot, clBot := &config.HubConfig{ProjectRoot: root, SharedDir: filepath.Join(root, "workspaces", "_shared")}, config.BotConfig{ID: "oc", Name: "OC", Workspace: filepath.Join(root, "workspaces", "oc"), Harness: "opencode"}, config.BotConfig{ID: "cl", Name: "CL", Workspace: filepath.Join(root, "workspaces", "cl"), Harness: "claude"}
	tbMust(t, config.EnsureWorkspace(&ocBot, cfg, ""))
	tbMust(t, config.EnsureWorkspace(&clBot, cfg, ""))
	ctx := context.Background()
	listers := []struct {
		name string
		h    CommandLister
		bot  config.BotConfig
	}{{"claude", NewClaudeHarness(), clBot}, {"agy", NewAgyHarness(), ocBot}, {"dsh", NewDshHarness(), ocBot}, {"opencode", NewOpenCodeHarness(""), ocBot}, {"pi", NewPiHarness(), ocBot}, {"codex", NewCodexHarness(), ocBot}, {"codebuddy", NewCodeBuddyHarness(), ocBot}}
	for _, tc := range listers {
		cmds, err := tc.h.ListCommands(ctx, tc.bot)
		tbLazyF(t, err != nil, "%s ListCommands failed: %v", func() []any { return []any{tc.name, err} })
		var found *SlashCommand
		for i := range cmds {
			if cmds[i].Name == config.PebbleSetupSkillName {
				found = &cmds[i]
				break
			}
		}
		tbLazyF(t, found == nil, "%s did not discover %q skill in %+v", func() []any { return []any{tc.name, config.PebbleSetupSkillName, cmds} })
		tbLazyF(t, found.Source != "skill" || found.Description == "", "%s unexpected skill entry: %+v", func() []any { return []any{tc.name, *found} })
	}
	wsCustom := filepath.Join(root, "workspaces", "custom-claude")
	tbMust(t, config.EnsureClaudeWorkspaceSkill(wsCustom))
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(wsCustom, ".claude", "skills", config.PebbleSetupSkillName, "SKILL.md"))), "expected EnsureClaudeWorkspaceSkill to create SKILL.md: %v")
}
func TestClaudeHarnessMigratesLegacyClaudeMD(t *testing.T) {
	tmp := t.TempDir()
	argLog, fakeClaude := filepath.Join(tmp, "claude-args.log"), filepath.Join(tmp, "fake-claude.sh")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" > \"" + argLog + "\"\nwhile IFS= read -r _line; do\n  printf '{\"type\":\"result\",\"session_id\":\"cl-1\",\"result\":\"ok\"}\\n'\ndone\n"
	tbMust(t, os.WriteFile(fakeClaude, []byte(script), 0o755))
	t.Setenv("CLAUDE_BIN", fakeClaude)
	h := NewClaudeHarness()
	defer h.Close()
	wsLegacy := filepath.Join(tmp, "ws-legacy")
	tbMust(t, os.MkdirAll(wsLegacy, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(wsLegacy, "CLAUDE.md"), []byte("@_shared/BOT_HUB.md\n@AGENTS.md\n"), 0o644))
	res, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cl1", Workspace: wsLegacy, Harness: "claude"}, Prompt: "hi", MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "cl1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok-cl"}})
	tbFailIf(t, err != nil || res.Text != "ok", "RunTurn wsLegacy failed: res=%+v err=%v", res, err)
	migrated := tbVal(os.ReadFile(filepath.Join(wsLegacy, "CLAUDE.md")))(t)
	tbFailIf(t, string(migrated) != "@_shared/PEBBLE.md\n@AGENTS.md\n", "expected CLAUDE.md migrated, got %q", migrated)
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(wsLegacy, ".claude", "skills", config.PebbleSetupSkillName, "SKILL.md"))), "expected Claude pebble-setup skill ensured: %v")
	argsRaw := tbVal(os.ReadFile(argLog))(t)
	tbFailIf(t, !strings.Contains(string(argsRaw), `"pebble"`) || strings.Contains(string(argsRaw), `"bot-hub"`), "expected --mcp-config to register pebble MCP server, got:\n%s", argsRaw)
	wsCustom := filepath.Join(tmp, "ws-custom")
	tbMust(t, os.MkdirAll(wsCustom, 0o755))
	const customContent = "# My Custom Instructions\nDo not overwrite.\n"
	tbMust(t, os.WriteFile(filepath.Join(wsCustom, "CLAUDE.md"), []byte(customContent), 0o644))
	tbMust(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "cl2", Workspace: wsCustom, Harness: "claude"}, Prompt: "hi"})))
	gotCustom := tbVal(os.ReadFile(filepath.Join(wsCustom, "CLAUDE.md")))(t)
	tbFailIf(t, string(gotCustom) != customContent, "expected custom CLAUDE.md untouched, got %q", gotCustom)
}
func TestClassifyError429Boundary(t *testing.T) {
	t.Parallel()
	nonLimit := []string{"syntax error on line 429 of server.go", "processed 429 items before crash", "received 429000 tokens in response", "offset 1429 out of range", "listen tcp :4290: bind: address already in use", "query returned 429 rows with null field"}
	for _, msg := range nonLimit {
		c := ClassifyError(errors.New(msg), "")
		tbFailIf(t, c.Kind != ErrorKindRuntime, "ClassifyError(%q) = %q, want %q (false 429 match)", msg, c.Kind, ErrorKindRuntime)
	}
	limit := []string{"HTTP/2 429", "upstream returned status_code=429", `{"error":{"status":429,"message":"slow down"}}`, "request failed (429)", "API error 429: try again later", "429 Too Many Requests"}
	for _, msg := range limit {
		c := ClassifyError(errors.New(msg), "")
		tbFailIf(t, c.Kind != ErrorKindUsageLimit || !c.Retryable, "ClassifyError(%q) = %+v, want retryable usage_limit", msg, c)
	}
}

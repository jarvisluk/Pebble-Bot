package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bot-hub/internal/config"
)

// shellTestSem bounds concurrent #!/bin/sh mock harness tests so parallel runs
// speed up internal/harness without saturating macOS exec/syspolicyd across sibling packages.
var shellTestSem = make(chan struct{}, 4)

func acquireShellSlot(t *testing.T) {
	t.Helper()
	shellTestSem <- struct{}{}
	t.Cleanup(func() { <-shellTestSem })
}

func TestScanSkillDirsFollowsSymlinksAndSharedSkills(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	ws := t.TempDir()
	realSkill := filepath.Join(t.TempDir(), "my-skill")
	if err := os.MkdirAll(realSkill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realSkill, "SKILL.md"), []byte("---\nname: linked-skill\ndescription: 软链技能\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	sharedDir := filepath.Join(home, ".agents", "skills")
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realSkill, filepath.Join(sharedDir, "my-skill")); err != nil {
		t.Fatal(err)
	}

	got := scanSharedSkills(ws)
	if len(got) != 1 || got[0].Name != "linked-skill" || got[0].Source != "skill" || got[0].Description != "软链技能" {
		t.Fatalf("unexpected shared symlinked skills: %+v", got)
	}
}

func TestScanAgentsDirMarkdownAndTOML(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Explore.md"), []byte("---\nname: Explore\ndescription: 代码检索\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "reviewer.toml"), []byte("name = \"grok-reviewer\"\ndescription = \"代码评审员\"\n[model]\nname = \"ignored\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden.md"), []byte("---\nname: hidden\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := scanAgentsDir(dir)
	if len(got) != 2 {
		t.Fatalf("expected 2 agents, got %+v", got)
	}
	byName := map[string]string{}
	for _, a := range got {
		byName[a.Name] = a.Description
	}
	if byName["Explore"] != "代码检索" || byName["grok-reviewer"] != "代码评审员" {
		t.Fatalf("unexpected agents parsed: %+v", byName)
	}
}

func TestHarnessesListCommandsAndAgents(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()

	if err := os.MkdirAll(filepath.Join(ws, ".agents", "skills", "shared-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".agents", "skills", "shared-skill", "SKILL.md"), []byte("---\ndescription: 共享技能\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".claude", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".claude", "agents", "custom.md"), []byte("---\ndescription: 自定义代理\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	bot := config.BotConfig{ID: "b1", Workspace: ws}

	claude := NewClaudeHarness()
	defer claude.Close()
	cCmds, err := claude.ListCommands(ctx, bot)
	if err != nil {
		t.Fatal(err)
	}
	assertHasCommand(t, cCmds, "help")
	assertHasCommand(t, cCmds, "shared-skill")
	cAgents, err := claude.ListAgents(ctx, bot)
	if err != nil {
		t.Fatal(err)
	}
	assertHasAgent(t, cAgents, "Explore")
	assertHasAgent(t, cAgents, "custom")

	agy := NewAgyHarness()
	aCmds, err := agy.ListCommands(ctx, bot)
	if err != nil {
		t.Fatal(err)
	}
	assertHasCommand(t, aCmds, "goal")
	assertHasCommand(t, aCmds, "shared-skill")

	dsh := NewDshHarness()
	dCmds, err := dsh.ListCommands(ctx, bot)
	if err != nil {
		t.Fatal(err)
	}
	assertLacksCommand(t, dCmds, "compact")
	assertHasCommand(t, dCmds, "shared-skill")
}

func TestHarnessSupportsCompactCapabilities(t *testing.T) {
	t.Parallel()
	cases := []struct {
		h    Harness
		want bool
	}{
		{NewAgyHarness(), true},
		{NewCodexHarness(), true},
		{NewClaudeHarness(), true},
		{NewOpenCodeHarness(""), true},
		{NewPiHarness(), true},
		{NewDshHarness(), false},
		{NewCodeBuddyHarness(), false},
	}
	for _, tc := range cases {
		if got := SupportsCompact(tc.h); got != tc.want {
			t.Fatalf("SupportsCompact(%s) = %v, want %v", tc.h.Kind(), got, tc.want)
		}
	}
	if !IsCompactCommand("/compact") || !IsCompactCommand("  /COMPACT focus on tests  ") {
		t.Fatal("expected IsCompactCommand to match /compact and /compact <args>")
	}
	if IsCompactCommand("/compaction") || IsCompactCommand("compact") || IsCompactCommand("") {
		t.Fatal("expected IsCompactCommand to reject non-/compact prompts")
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
		if c.Name == name {
			t.Fatalf("did not expect command %q in %+v", name, cmds)
		}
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
	cfg := &config.HubConfig{
		ProjectRoot: root,
		SharedDir:   filepath.Join(root, "workspaces", "_shared"),
	}

	ocBot := config.BotConfig{ID: "oc", Name: "OC", Workspace: filepath.Join(root, "workspaces", "oc"), Harness: "opencode"}
	clBot := config.BotConfig{ID: "cl", Name: "CL", Workspace: filepath.Join(root, "workspaces", "cl"), Harness: "claude"}
	if err := config.EnsureWorkspace(&ocBot, cfg, ""); err != nil {
		t.Fatal(err)
	}
	if err := config.EnsureWorkspace(&clBot, cfg, ""); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	listers := []struct {
		name string
		h    CommandLister
		bot  config.BotConfig
	}{
		{"claude", NewClaudeHarness(), clBot},
		{"agy", NewAgyHarness(), ocBot},
		{"dsh", NewDshHarness(), ocBot},
		{"opencode", NewOpenCodeHarness(""), ocBot},
		{"pi", NewPiHarness(), ocBot},
		{"codex", NewCodexHarness(), ocBot},
		{"codebuddy", NewCodeBuddyHarness(), ocBot},
	}

	for _, tc := range listers {
		cmds, err := tc.h.ListCommands(ctx, tc.bot)
		if err != nil {
			t.Fatalf("%s ListCommands failed: %v", tc.name, err)
		}
		var found *SlashCommand
		for i := range cmds {
			if cmds[i].Name == config.PebbleSetupSkillName {
				found = &cmds[i]
				break
			}
		}
		if found == nil {
			t.Fatalf("%s did not discover %q skill in %+v", tc.name, config.PebbleSetupSkillName, cmds)
		}
		if found.Source != "skill" || found.Description == "" {
			t.Fatalf("%s unexpected skill entry: %+v", tc.name, *found)
		}
	}

	wsCustom := filepath.Join(root, "workspaces", "custom-claude")
	if err := config.EnsureClaudeWorkspaceSkill(wsCustom); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(wsCustom, ".claude", "skills", config.PebbleSetupSkillName, "SKILL.md")); err != nil {
		t.Fatalf("expected EnsureClaudeWorkspaceSkill to create SKILL.md: %v", err)
	}
}

func TestClaudeHarnessMigratesLegacyClaudeMD(t *testing.T) {
	tmp := t.TempDir()
	argLog := filepath.Join(tmp, "claude-args.log")
	fakeClaude := filepath.Join(tmp, "fake-claude.sh")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" > \"" + argLog + "\"\nwhile IFS= read -r _line; do\n  printf '{\"type\":\"result\",\"session_id\":\"cl-1\",\"result\":\"ok\"}\\n'\ndone\n"
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_BIN", fakeClaude)

	h := NewClaudeHarness()
	defer h.Close()

	// 1. Legacy CLAUDE.md bridge migrates to @_shared/PEBBLE.md and passes "pebble" in --mcp-config.
	wsLegacy := filepath.Join(tmp, "ws-legacy")
	if err := os.MkdirAll(wsLegacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsLegacy, "CLAUDE.md"), []byte("@_shared/BOT_HUB.md\n@AGENTS.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "cl1", Workspace: wsLegacy, Harness: "claude"},
		Prompt:     "hi",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "cl1"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "tok-cl"},
	})
	if err != nil || res.Text != "ok" {
		t.Fatalf("RunTurn wsLegacy failed: res=%+v err=%v", res, err)
	}
	migrated, err := os.ReadFile(filepath.Join(wsLegacy, "CLAUDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(migrated) != "@_shared/PEBBLE.md\n@AGENTS.md\n" {
		t.Fatalf("expected CLAUDE.md migrated, got %q", migrated)
	}
	if _, err := os.Stat(filepath.Join(wsLegacy, ".claude", "skills", config.PebbleSetupSkillName, "SKILL.md")); err != nil {
		t.Fatalf("expected Claude pebble-setup skill ensured: %v", err)
	}
	argsRaw, err := os.ReadFile(argLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(argsRaw), `"pebble"`) || strings.Contains(string(argsRaw), `"bot-hub"`) {
		t.Fatalf("expected --mcp-config to register pebble MCP server, got:\n%s", argsRaw)
	}

	// 2. Custom CLAUDE.md must never be overwritten.
	wsCustom := filepath.Join(tmp, "ws-custom")
	if err := os.MkdirAll(wsCustom, 0o755); err != nil {
		t.Fatal(err)
	}
	const customContent = "# My Custom Instructions\nDo not overwrite.\n"
	if err := os.WriteFile(filepath.Join(wsCustom, "CLAUDE.md"), []byte(customContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "cl2", Workspace: wsCustom, Harness: "claude"},
		Prompt: "hi",
	}); err != nil {
		t.Fatal(err)
	}
	gotCustom, err := os.ReadFile(filepath.Join(wsCustom, "CLAUDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(gotCustom) != customContent {
		t.Fatalf("expected custom CLAUDE.md untouched, got %q", gotCustom)
	}
}

func TestClassifyError429Boundary(t *testing.T) {
	t.Parallel()

	// Arbitrary occurrences of "429" must NOT be misclassified as usage_limit.
	nonLimit := []string{
		"syntax error on line 429 of server.go",
		"processed 429 items before crash",
		"received 429000 tokens in response",
		"offset 1429 out of range",
		"listen tcp :4290: bind: address already in use",
		"query returned 429 rows with null field",
	}
	for _, msg := range nonLimit {
		c := ClassifyError(errors.New(msg), "")
		if c.Kind != ErrorKindRuntime {
			t.Fatalf("ClassifyError(%q) = %q, want %q (false 429 match)", msg, c.Kind, ErrorKindRuntime)
		}
	}

	// Genuine HTTP/API 429 signals MUST classify as ErrorKindUsageLimit.
	limit := []string{
		"HTTP/2 429",
		"upstream returned status_code=429",
		`{"error":{"status":429,"message":"slow down"}}`,
		"request failed (429)",
		"API error 429: try again later",
		"429 Too Many Requests",
	}
	for _, msg := range limit {
		c := ClassifyError(errors.New(msg), "")
		if c.Kind != ErrorKindUsageLimit || !c.Retryable {
			t.Fatalf("ClassifyError(%q) = %+v, want retryable usage_limit", msg, c)
		}
	}
}

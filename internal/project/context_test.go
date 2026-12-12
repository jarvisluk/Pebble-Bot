package project

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeContextTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func TestCollectProjectContextLocalDedupeAndSupplemental(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()

	// Root instructions: AGENTS.md + pure alias CLAUDE.md
	writeContextTestFile(t, repo, "AGENTS.md", "# Repo Rules\nRun `make test` before committing.\n")
	writeContextTestFile(t, repo, "CLAUDE.md", "@AGENTS.md\n")

	// Rules: always_on vs conditional
	writeContextTestFile(t, repo, ".agents/rules/security.md", "---\ntrigger: always_on\ndescription: Security guardrails\n---\nNever commit secrets.\n")
	writeContextTestFile(t, repo, ".agents/rules/pebble.md", "---\ntrigger: always_on\n---\nPebble internal should be ignored.\n")
	writeContextTestFile(t, repo, ".claude/rules/swift.md", "---\npaths:\n  - \"apps/apple/**\"\ndescription: SwiftUI rules\n---\nUse SwiftUI native controls.\n")
	writeContextTestFile(t, repo, ".claude/rules/general.md", "# General Claude Rule\nPrefer small diffs.\n")
	writeContextTestFile(t, repo, ".cursor/rules/style.mdc", "---\nalwaysApply: true\ndescription: Style\n---\nKeep functions concise.\n")

	// Skills, agents, commands, docs
	writeContextTestFile(t, repo, ".agents/skills/release/SKILL.md", "---\nname: release\ndescription: Release workflow\n---\nBody omitted from index.\n")
	writeContextTestFile(t, repo, ".agents/skills/pebble-setup/SKILL.md", "---\nname: pebble-setup\ndescription: Should be excluded\n---\nIgnored.\n")
	writeContextTestFile(t, repo, ".claude/skills/ios-debug/SKILL.md", "---\nname: ios-debug\ndescription: iOS debugging\n---\nBody omitted.\n")
	writeContextTestFile(t, repo, ".claude/agents/reviewer.md", "---\nname: reviewer\ndescription: Code reviewer\n---\nPrompt body.\n")
	writeContextTestFile(t, repo, ".agents/workflows/deploy.md", "---\nname: deploy\ndescription: Deploy pipeline\n---\nSteps.\n")
	writeContextTestFile(t, repo, "DESIGN.md", "# Visual Design System\nTokens and layout.\n")
	writeContextTestFile(t, repo, "docs/rules/native-clients.md", "# Native Client Rules\nDetails.\n")

	// Symlink escaping repo root must be ignored.
	outside := filepath.Join(t.TempDir(), "secret.md")
	_ = os.WriteFile(outside, []byte("TOP SECRET"), 0o600)
	_ = os.Symlink(outside, filepath.Join(repo, "GEMINI.md"))

	got, err := CollectProjectContext(ctx, repo, ContextOptions{ProjectID: "demo", NodeID: "mac"})
	if err != nil {
		t.Fatalf("CollectProjectContext: %v", err)
	}
	if got.Source != ContextSourceLocal {
		t.Fatalf("source = %q, want %q", got.Source, ContextSourceLocal)
	}
	if got.Digest == "" {
		t.Fatal("expected non-empty digest")
	}

	// Verify AGENTS.md aliased CLAUDE.md and GEMINI.md symlink escape was ignored.
	var agentsInst *ContextInstruction
	for i := range got.Instructions {
		inst := &got.Instructions[i]
		if inst.Path == "AGENTS.md" {
			agentsInst = inst
		}
		if inst.Path == "CLAUDE.md" {
			t.Fatalf("pure @AGENTS.md CLAUDE.md should be folded into aliases, not duplicated")
		}
		if inst.Path == "GEMINI.md" {
			t.Fatalf("escaping symlink GEMINI.md must not be read")
		}
		if strings.Contains(inst.Path, "pebble.md") {
			t.Fatalf("pebble-managed rule %q must be excluded", inst.Path)
		}
	}
	if agentsInst == nil {
		t.Fatal("expected AGENTS.md instruction")
	}
	if !containsString(agentsInst.Aliases, "CLAUDE.md") {
		t.Fatalf("expected CLAUDE.md in AGENTS.md aliases, got %v", agentsInst.Aliases)
	}

	// Verify progressive disclosure indexes
	if len(got.Skills) != 2 {
		t.Fatalf("expected 2 skills (excluding pebble-setup), got %+v", got.Skills)
	}
	if len(got.Rules) != 1 || got.Rules[0].Path != ".claude/rules/swift.md" {
		t.Fatalf("expected 1 conditional rule (.claude/rules/swift.md), got %+v", got.Rules)
	}
	if len(got.Agents) != 1 || got.Agents[0].Name != "reviewer" {
		t.Fatalf("expected reviewer agent, got %+v", got.Agents)
	}
	if len(got.Commands) != 1 || got.Commands[0].Name != "deploy" {
		t.Fatalf("expected deploy command, got %+v", got.Commands)
	}
	if len(got.Docs) != 2 {
		t.Fatalf("expected DESIGN.md and docs/rules/native-clients.md in Docs, got %+v", got.Docs)
	}

	// Full coordinator format contains everything (including AGENTS.md, rules, skills, docs)
	coord := got.FormatForCoordinator()
	for _, want := range []string{"AGENTS.md", "Never commit secrets.", "Prefer small diffs.", "Keep functions concise.", "release", "ios-debug", "DESIGN.md"} {
		if !strings.Contains(coord, want) {
			t.Errorf("FormatForCoordinator missing %q:\n%s", want, coord)
		}
	}

	// Claude supplemental: skips AGENTS.md (aliased by CLAUDE.md) & .claude/rules/general.md & ios-debug,
	// but DOES inject .agents/rules/security.md, .cursor/rules/style.mdc, and .agents/skills/release!
	claudeSup := got.FormatSupplementalForHarness("claude")
	if strings.Contains(claudeSup, "Run `make test`") {
		t.Errorf("claude supplemental must not duplicate AGENTS.md when aliased by CLAUDE.md:\n%s", claudeSup)
	}
	if strings.Contains(claudeSup, "Prefer small diffs.") {
		t.Errorf("claude supplemental must not duplicate .claude/rules/general.md:\n%s", claudeSup)
	}
	if !strings.Contains(claudeSup, "Never commit secrets.") || !strings.Contains(claudeSup, "Keep functions concise.") || !strings.Contains(claudeSup, "release") {
		t.Errorf("claude supplemental missing non-claude rules/skills:\n%s", claudeSup)
	}

	// Codex supplemental: skips AGENTS.md and .agents/skills/release,
	// but DOES inject .claude/rules/general.md, .agents/rules/security.md, .cursor/rules/style.mdc, and .claude/skills/ios-debug!
	codexSup := got.FormatSupplementalForHarness("codex")
	if strings.Contains(codexSup, "Run `make test`") {
		t.Errorf("codex supplemental must not duplicate AGENTS.md:\n%s", codexSup)
	}
	if !strings.Contains(codexSup, "Prefer small diffs.") || !strings.Contains(codexSup, "ios-debug") {
		t.Errorf("codex supplemental missing claude rules/skills:\n%s", codexSup)
	}

	// Agy supplemental: skips AGENTS.md and .agents/rules/security.md and .agents/skills/release,
	// but DOES inject .claude/rules/general.md and .claude/skills/ios-debug!
	agySup := got.FormatSupplementalForHarness("agy")
	if strings.Contains(agySup, "Run `make test`") || strings.Contains(agySup, "Never commit secrets.") {
		t.Errorf("agy supplemental must not duplicate AGENTS.md or .agents/rules:\n%s", agySup)
	}
	if !strings.Contains(agySup, "Prefer small diffs.") || !strings.Contains(agySup, "ios-debug") {
		t.Errorf("agy supplemental missing claude rules/skills:\n%s", agySup)
	}
}

func TestClaudeSupplementalInjectsAgentsMDWhenClaudeMDAbsent(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	writeContextTestFile(t, repo, "AGENTS.md", "# Only Agents MD\nStrict rule A.\n")

	got, err := CollectProjectContext(ctx, repo, ContextOptions{})
	if err != nil {
		t.Fatalf("CollectProjectContext: %v", err)
	}
	// Claude has no CLAUDE.md bridge, so AGENTS.md MUST be injected!
	claudeSup := got.FormatSupplementalForHarness("claude")
	if !strings.Contains(claudeSup, "Strict rule A.") {
		t.Fatalf("expected AGENTS.md injected for claude when CLAUDE.md absent, got:\n%s", claudeSup)
	}
	// Codex & Agy natively load AGENTS.md, so supplemental must be empty (zero extra tokens!).
	if s := got.FormatSupplementalForHarness("codex"); s != "" {
		t.Fatalf("expected empty supplemental for codex, got:\n%s", s)
	}
	if s := got.FormatSupplementalForHarness("agy"); s != "" {
		t.Fatalf("expected empty supplemental for agy, got:\n%s", s)
	}
}

func TestCollectProjectContextFromMirror(t *testing.T) {
	ctx := context.Background()
	srcRepo := t.TempDir()
	mustGit := func(dir string, args ...string) {
		t.Helper()
		if _, err := runGit(ctx, dir, []string{
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@local",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@local",
		}, nil, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	mustGit(srcRepo, "init", "-b", "main")
	writeContextTestFile(t, srcRepo, "AGENTS.md", "# Mirror Rules\nFollow offline mirror rules.\n")
	writeContextTestFile(t, srcRepo, ".agents/skills/build/SKILL.md", "---\nname: build\ndescription: Build app\n---\nSteps.\n")
	writeContextTestFile(t, srcRepo, "README.md", "# Demo Project\n")
	mustGit(srcRepo, "add", "-A")
	mustGit(srcRepo, "commit", "-m", "initial")

	mirrors := NewMirrorManager(t.TempDir())
	mirrorPath, err := mirrors.EnsureMirror(ctx, "demo")
	if err != nil {
		t.Fatalf("EnsureMirror: %v", err)
	}
	// Push srcRepo main into mirror under refs/nodes/mac/heads/main
	mustGit(srcRepo, "push", mirrorPath, "+refs/heads/main:refs/nodes/mac/heads/main")

	got, err := mirrors.CollectProjectContextFromMirror(ctx, "demo", "", ContextOptions{ProjectID: "demo", NodeID: "mac"})
	if err != nil {
		t.Fatalf("CollectProjectContextFromMirror: %v", err)
	}
	if got.Source != ContextSourceMirror {
		t.Fatalf("source = %q, want %q", got.Source, ContextSourceMirror)
	}
	if got.Ref != "refs/nodes/mac/heads/main" {
		t.Fatalf("ref = %q, want refs/nodes/mac/heads/main", got.Ref)
	}
	if got.CurrentBranch != "main" {
		t.Fatalf("currentBranch = %q, want main", got.CurrentBranch)
	}
	if len(got.Instructions) != 1 || !strings.Contains(got.Instructions[0].Content, "Follow offline mirror rules.") {
		t.Fatalf("unexpected mirror instructions: %+v", got.Instructions)
	}
	if len(got.Skills) != 1 || got.Skills[0].Name != "build" {
		t.Fatalf("unexpected mirror skills: %+v", got.Skills)
	}
	if len(got.Docs) != 1 || got.Docs[0].Path != "README.md" {
		t.Fatalf("unexpected mirror docs: %+v", got.Docs)
	}
}

func TestCollectProjectContextBudgetTruncation(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	writeContextTestFile(t, repo, "AGENTS.md", strings.Repeat("A", 500))
	writeContextTestFile(t, repo, "CLAUDE.md", strings.Repeat("B", 500))

	got, err := CollectProjectContext(ctx, repo, ContextOptions{MaxChars: 300})
	if err != nil {
		t.Fatalf("CollectProjectContext: %v", err)
	}
	if !got.Truncated {
		t.Fatal("expected Truncated=true")
	}
	if len(got.Instructions) != 1 || !got.Instructions[0].Truncated {
		t.Fatalf("expected truncated first instruction and skipped second, got %+v", got.Instructions)
	}
}

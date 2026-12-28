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
	tbMustf(t, os.MkdirAll(filepath.Dir(full), 0o755), "mkdir %s: %v", rel)
	tbMustf(t, os.WriteFile(full, []byte(content), 0o644), "write %s: %v", rel)
}
func TestCollectProjectContextLocalDedupeAndSupplemental(t *testing.T) {
	t.Parallel()
	ctx, repo := context.Background(), t.TempDir()
	writeContextTestFile(t, repo, "AGENTS.md", "# Repo Rules\nRun `make test` before committing.\n")
	writeContextTestFile(t, repo, "CLAUDE.md", "@AGENTS.md\n")
	writeContextTestFile(t, repo, ".agents/rules/security.md", "---\ntrigger: always_on\ndescription: Security guardrails\n---\nNever commit secrets.\n")
	writeContextTestFile(t, repo, ".agents/rules/pebble.md", "---\ntrigger: always_on\n---\nPebble internal should be ignored.\n")
	writeContextTestFile(t, repo, ".claude/rules/swift.md", "---\npaths:\n  - \"apps/apple/**\"\ndescription: SwiftUI rules\n---\nUse SwiftUI native controls.\n")
	writeContextTestFile(t, repo, ".claude/rules/general.md", "# General Claude Rule\nPrefer small diffs.\n")
	writeContextTestFile(t, repo, ".cursor/rules/style.mdc", "---\nalwaysApply: true\ndescription: Style\n---\nKeep functions concise.\n")
	writeContextTestFile(t, repo, ".agents/skills/release/SKILL.md", "---\nname: release\ndescription: Release workflow\n---\nBody omitted from index.\n")
	writeContextTestFile(t, repo, ".agents/skills/pebble-setup/SKILL.md", "---\nname: pebble-setup\ndescription: Should be excluded\n---\nIgnored.\n")
	writeContextTestFile(t, repo, ".claude/skills/ios-debug/SKILL.md", "---\nname: ios-debug\ndescription: iOS debugging\n---\nBody omitted.\n")
	writeContextTestFile(t, repo, ".claude/agents/reviewer.md", "---\nname: reviewer\ndescription: Code reviewer\n---\nPrompt body.\n")
	writeContextTestFile(t, repo, ".agents/workflows/deploy.md", "---\nname: deploy\ndescription: Deploy pipeline\n---\nSteps.\n")
	writeContextTestFile(t, repo, "DESIGN.md", "# Visual Design System\nTokens and layout.\n")
	writeContextTestFile(t, repo, "docs/rules/native-clients.md", "# Native Client Rules\nDetails.\n")
	outside := filepath.Join(t.TempDir(), "secret.md")
	_ = os.WriteFile(outside, []byte("TOP SECRET"), 0o600)
	_ = os.Symlink(outside, filepath.Join(repo, "GEMINI.md"))
	got := tbVal(CollectProjectContext(ctx, repo, ContextOptions{ProjectID: "demo", NodeID: "mac"}))(t, "CollectProjectContext: %v")
	tbFailIf(t, got.Source != ContextSourceLocal, "source = %q, want %q", got.Source, ContextSourceLocal)
	tbFailNowIf(t, got.Digest == "", "expected non-empty digest")
	var agentsInst *ContextInstruction
	for i := range got.Instructions {
		inst := &got.Instructions[i]
		tbIf(inst.Path == "AGENTS.md", func() { agentsInst = inst })
		tbFailIf(t, inst.Path == "CLAUDE.md", "pure @AGENTS.md CLAUDE.md should be folded into aliases, not duplicated")
		tbFailIf(t, inst.Path == "GEMINI.md", "escaping symlink GEMINI.md must not be read")
		tbLazyF(t, strings.Contains(inst.Path, "pebble.md"), "pebble-managed rule %q must be excluded", func() []any { return []any{inst.Path} })
	}
	tbFailNowIf(t, agentsInst == nil, "expected AGENTS.md instruction")
	tbLazyF(t, !containsString(agentsInst.Aliases, "CLAUDE.md"), "expected CLAUDE.md in AGENTS.md aliases, got %v", func() []any { return []any{agentsInst.Aliases} })
	tbLazyF(t, len(got.Skills) != 2, "expected 2 skills (excluding pebble-setup), got %+v", func() []any { return []any{got.Skills} })
	tbLazyF(t, len(got.Rules) != 2, "expected 2 rules (.claude/rules/swift.md and docs/rules/native-clients.md), got %+v", func() []any { return []any{got.Rules} })
	tbLazyF(t, len(got.Agents) != 1 || got.Agents[0].Name != "reviewer", "expected reviewer agent, got %+v", func() []any { return []any{got.Agents} })
	tbLazyF(t, len(got.Commands) != 1 || got.Commands[0].Name != "deploy", "expected deploy command, got %+v", func() []any { return []any{got.Commands} })
	tbLazyF(t, len(got.Docs) != 1 || got.Docs[0].Path != "DESIGN.md", "expected only DESIGN.md in Docs, got %+v", func() []any { return []any{got.Docs} })
	coord := got.FormatForCoordinator()
	for _, want := range []string{"AGENTS.md", "Never commit secrets.", "Prefer small diffs.", "Keep functions concise.", "release", "ios-debug", "DESIGN.md"} {
		tbErrIf(t, !strings.Contains(coord, want), "FormatForCoordinator missing %q:\n%s", want, coord)
	}
	claudeSup := got.FormatSupplementalForHarness("claude")
	tbErrIf(t, strings.Contains(claudeSup, "Run `make test`"), "claude supplemental must not duplicate AGENTS.md when aliased by CLAUDE.md:\n%s", claudeSup)
	tbErrIf(t, strings.Contains(claudeSup, "Prefer small diffs."), "claude supplemental must not duplicate .claude/rules/general.md:\n%s", claudeSup)
	tbErrIf(t, !strings.Contains(claudeSup, "Never commit secrets.") || !strings.Contains(claudeSup, "Keep functions concise.") || !strings.Contains(claudeSup, "release"), "claude supplemental missing non-claude rules/skills:\n%s", claudeSup)
	codexSup := got.FormatSupplementalForHarness("codex")
	tbErrIf(t, strings.Contains(codexSup, "Run `make test`"), "codex supplemental must not duplicate AGENTS.md:\n%s", codexSup)
	tbErrIf(t, !strings.Contains(codexSup, "Prefer small diffs.") || !strings.Contains(codexSup, "ios-debug"), "codex supplemental missing claude rules/skills:\n%s", codexSup)
	agySup := got.FormatSupplementalForHarness("agy")
	tbErrIf(t, strings.Contains(agySup, "Run `make test`") || strings.Contains(agySup, "Never commit secrets."), "agy supplemental must not duplicate AGENTS.md or .agents/rules:\n%s", agySup)
	tbErrIf(t, !strings.Contains(agySup, "Prefer small diffs.") || !strings.Contains(agySup, "ios-debug"), "agy supplemental missing claude rules/skills:\n%s", agySup)
}
func TestClaudeSupplementalInjectsAgentsMDWhenClaudeMDAbsent(t *testing.T) {
	t.Parallel()
	ctx, repo := context.Background(), t.TempDir()
	writeContextTestFile(t, repo, "AGENTS.md", "# Only Agents MD\nStrict rule A.\n")
	got := tbVal(CollectProjectContext(ctx, repo, ContextOptions{}))(t, "CollectProjectContext: %v")
	claudeSup := got.FormatSupplementalForHarness("claude")
	tbFailIf(t, !strings.Contains(claudeSup, "Strict rule A."), "expected AGENTS.md injected for claude when CLAUDE.md absent, got:\n%s", claudeSup)
	tbGotEq(t, got.FormatSupplementalForHarness("codex"), "", "expected empty supplemental for codex, got:\n%s")
	tbGotEq(t, got.FormatSupplementalForHarness("agy"), "", "expected empty supplemental for agy, got:\n%s")
}
func TestCollectProjectContextFromMirror(t *testing.T) {
	t.Parallel()
	ctx, srcRepo := context.Background(), t.TempDir()
	mustGit := func(dir string, args ...string) {
		t.Helper()
		if _, err := runGit(ctx, dir, []string{"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@local", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@local"}, nil, args...); err != nil {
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
	mirrorPath := tbVal(mirrors.EnsureMirror(ctx, "demo"))(t, "EnsureMirror: %v")
	mustGit(srcRepo, "push", mirrorPath, "+refs/heads/main:refs/nodes/mac/heads/main")
	got := tbVal(mirrors.CollectProjectContextFromMirror(ctx, "demo", "", ContextOptions{ProjectID: "demo", NodeID: "mac"}))(t, "CollectProjectContextFromMirror: %v")
	tbFailIf(t, got.Source != ContextSourceMirror, "source = %q, want %q", got.Source, ContextSourceMirror)
	tbFailIf(t, got.Ref != "refs/nodes/mac/heads/main", "ref = %q, want refs/nodes/mac/heads/main", got.Ref)
	tbFailIf(t, got.CurrentBranch != "main", "currentBranch = %q, want main", got.CurrentBranch)
	tbLazyF(t, len(got.Instructions) != 1 || !strings.Contains(got.Instructions[0].Content, "Follow offline mirror rules."), "unexpected mirror instructions: %+v", func() []any { return []any{got.Instructions} })
	tbLazyF(t, len(got.Skills) != 1 || got.Skills[0].Name != "build", "unexpected mirror skills: %+v", func() []any { return []any{got.Skills} })
	tbLazyF(t, len(got.Docs) != 1 || got.Docs[0].Path != "README.md", "unexpected mirror docs: %+v", func() []any { return []any{got.Docs} })
}
func TestCollectProjectContextBudgetTruncation(t *testing.T) {
	t.Parallel()
	ctx, repo := context.Background(), t.TempDir()
	writeContextTestFile(t, repo, "AGENTS.md", strings.Repeat("A", 500))
	writeContextTestFile(t, repo, "CLAUDE.md", strings.Repeat("B", 500))
	got := tbVal(CollectProjectContext(ctx, repo, ContextOptions{MaxChars: 300}))(t, "CollectProjectContext: %v")
	tbFailNowIf(t, !got.Truncated, "expected Truncated=true")
	tbLazyF(t, len(got.Instructions) != 1 || !got.Instructions[0].Truncated, "expected truncated first instruction and skipped second, got %+v", func() []any { return []any{got.Instructions} })
}

func TestCollectProjectContextSurfacesDivergedAndWIPPeers(t *testing.T) {
	t.Parallel()
	ctx, bare := context.Background(), filepath.Join(t.TempDir(), "mirror.git")
	if !cloneProjectBareGitTemplate(t, bare) {
		testRunGit(t, "", "init", "--bare", bare)
	}
	nodeLocal := initTestRepo(t, map[string]string{"AGENTS.md": "# Rules\nKeep sync clean.\n"})
	peerA := filepath.Join(t.TempDir(), "peerA")
	peerB := filepath.Join(t.TempDir(), "peerB")
	testRunGit(t, "", "clone", nodeLocal, peerA)
	testRunGit(t, "", "clone", nodeLocal, peerB)

	writeAndCommit(t, peerA, "a.txt", "a\n", "peer-a commit")
	tbMust(t, os.WriteFile(filepath.Join(peerA, "wip.txt"), []byte("wip on a\n"), 0o644))
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: peerA, NodeID: "peer-a", RemoteURL: bare, ShadowWIP: true, IncludeUntracked: true})))

	writeAndCommit(t, peerB, "b.txt", "b\n", "peer-b commit")
	tbMust(t, tbDrop1(PushNodeRefs(ctx, PushOptions{Dir: peerB, NodeID: "peer-b", RemoteURL: bare})))

	tbMust(t, tbDrop1(FetchNodeRefs(ctx, FetchOptions{Dir: nodeLocal, SelfNodeID: "local", RemoteURL: bare, AutoFastForward: AutoFFOff})))

	got := tbVal(CollectProjectContext(ctx, nodeLocal, ContextOptions{ProjectID: "demo", NodeID: "local"}))(t, "CollectProjectContext: %v")
	tbFailIf(t, got.SyncRelation != RefRelationDiverged, "SyncRelation = %q, want %q", got.SyncRelation, RefRelationDiverged)
	tbFailIf(t, len(got.DivergedPeers) != 2 || got.DivergedPeers[0] != "peer-a" || got.DivergedPeers[1] != "peer-b", "DivergedPeers = %v, want [peer-a peer-b]", got.DivergedPeers)
	tbFailIf(t, len(got.WIPPeers) != 1 || got.WIPPeers[0] != "peer-a", "WIPPeers = %v, want [peer-a]", got.WIPPeers)

	md := got.FormatForCoordinator()
	for _, want := range []string{"sync=diverged", "diverged_peers=peer-a,peer-b", "wip_peers=peer-a"} {
		tbErrIf(t, !strings.Contains(md, want), "FormatForCoordinator missing %q:\n%s", want, md)
	}
}

func TestFormatSupplementalForHarness_IncludesDocsRules(t *testing.T) {
	t.Parallel()
	ctx, repo := context.Background(), t.TempDir()
	writeContextTestFile(t, repo, "AGENTS.md", "# Repo\nBase rules.\n")
	writeContextTestFile(t, repo, "README.md", "# Readme\nOverview.\n")
	writeContextTestFile(t, repo, "docs/rules/index-only.md", "---\ntrigger: model_decision\nglobs:\n  - \"internal/**\"\ndescription: Index rule desc\n---\nSecret body not inlined.\n")
	bodyA := "A_" + strings.Repeat("a", 800)
	bodyB := "B_" + strings.Repeat("b", 800)
	writeContextTestFile(t, repo, "docs/rules/inline-a.md", "---\ninline: true\ndescription: Inline A\n---\n"+bodyA+"\n")
	writeContextTestFile(t, repo, "docs/rules/inline-b.md", "---\ninline: true\ndescription: Inline B\n---\n"+bodyB+"\n")

	got1 := tbVal(CollectProjectContext(ctx, repo, ContextOptions{ProjectID: "demo"}))(t, "CollectProjectContext: %v")
	tbFailIf(t, len(got1.Docs) != 1 || got1.Docs[0].Path != "README.md", "expected only README.md in Docs, got %+v", got1.Docs)
	tbFailIf(t, len(got1.Rules) != 3, "expected 3 docs/rules/*.md entries in Rules, got %+v", got1.Rules)

	for _, hk := range []string{"claude", "codex", "agy", "opencode", "pi", "unknown-acp"} {
		sup := got1.FormatSupplementalForHarness(hk)
		tbErrIf(t, !strings.Contains(sup, "docs/rules/index-only.md"), "harness %s missing docs/rules/index-only.md:\n%s", hk, sup)
		tbErrIf(t, !strings.Contains(sup, "Index rule desc"), "harness %s missing index rule description:\n%s", hk, sup)
		tbErrIf(t, strings.Contains(sup, "Secret body not inlined."), "harness %s must keep index-only rule body omitted:\n%s", hk, sup)
		tbErrIf(t, !strings.Contains(sup, "A_"), "harness %s missing inline rule A body:\n%s", hk, sup)
		tbErrIf(t, strings.Count(sup, "b") >= 800, "harness %s exceeded global 1200-rune inline cap across inline-a + inline-b:\n%s", hk, sup)
	}

	// Verify content edit changes Digest even when frontmatter/heading stay identical.
	writeContextTestFile(t, repo, "docs/rules/index-only.md", "---\ntrigger: model_decision\nglobs:\n  - \"internal/**\"\ndescription: Index rule desc\n---\nUpdated body text.\n")
	got2 := tbVal(CollectProjectContext(ctx, repo, ContextOptions{ProjectID: "demo"}))(t, "CollectProjectContext after edit: %v")
	tbFailIf(t, got2.Digest == got1.Digest, "expected rule body edit to invalidate Digest (%q)", got1.Digest)

	// Verify FormatForTurn helper dispatches properly.
	tbFailIf(t, !strings.Contains(got2.FormatForTurn("coordinator", ""), "[Project Context]"), "expected coordinator header from FormatForTurn")
	tbFailIf(t, !strings.Contains(got2.FormatForTurn("supplemental", "claude"), "[Supplemental Project Context]"), "expected supplemental header from FormatForTurn")
}

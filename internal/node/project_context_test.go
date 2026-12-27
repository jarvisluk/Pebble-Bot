package node

import (
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type kindCaptureHarness struct {
	kind  string
	mu    sync.Mutex
	calls []harness.RunOptions
}

func (k *kindCaptureHarness) Kind() string                             { return k.kind }
func (k *kindCaptureHarness) Label() string                            { return k.kind }
func (k *kindCaptureHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (k *kindCaptureHarness) Close()                                   {}
func (k *kindCaptureHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	k.mu.Lock()
	k.calls = append(k.calls, opts)
	k.mu.Unlock()
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess-cap", Text: "ok"}, nil
}
func TestAgentProjectContextRPC(t *testing.T) {
	t.Parallel()
	repoDir := t.TempDir()
	tbMust(t, os.WriteFile(filepath.Join(repoDir, "AGENTS.md"), []byte("# Repo Rules\nAlways run make test.\n"), 0o644))
	tbMust(t, os.MkdirAll(filepath.Join(repoDir, ".claude", "skills", "deploy"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(repoDir, ".claude", "skills", "deploy", "SKILL.md"), []byte("---\nname: deploy\ndescription: Ship release\n---\n# Body\n"), 0o644))
	agentNoFiles := NewAgent(AgentOptions{NodeID: "node-nofiles", Permissions: []string{PermAgent}, Workspaces: []NodeWorkspace{{ID: "ws-app", Name: "app", Path: repoDir, ProjectID: "proj-app"}}})
	defer agentNoFiles.Close()
	denied := agentNoFiles.execute(context.Background(), Command{Action: "project_context", Args: json.RawMessage(`{"projectId":"proj-app"}`)})
	tbFailIf(t, denied.OK, "expected permission error without PermFiles, got OK: %+v", denied)
	agent := NewAgent(AgentOptions{NodeID: "node-mac", Permissions: []string{PermFiles}, Workspaces: []NodeWorkspace{{ID: "ws-app", Name: "app", Path: repoDir, ProjectID: "proj-app"}}})
	defer agent.Close()
	res := agent.execute(context.Background(), Command{Action: "project_context", Args: json.RawMessage(`{"projectId":"proj-app"}`)})
	tbFailIf(t, !res.OK, "project_context failed: %s", res.Error)
	var got project.ProjectContext
	tbMustf(t, json.Unmarshal([]byte(res.Output), &got), "unmarshal project_context: %v")
	tbFailIf(t, got.Source != project.ContextSourceNode || got.NodeID != "node-mac" || got.ProjectID != "proj-app" || got.WorkspaceID != "ws-app", "unexpected context metadata: %+v", got)
	tbLazyF(t, len(got.Instructions) != 1 || got.Instructions[0].Path != "AGENTS.md", "unexpected instructions: %+v", func() []any { return []any{got.Instructions} })
	tbLazyF(t, len(got.Skills) != 1 || got.Skills[0].Name != "deploy", "unexpected skills: %+v", func() []any { return []any{got.Skills} })
}
func TestHandleAgentStartInjectsSupplementalProjectContext(t *testing.T) {
	t.Parallel()
	repoDir := t.TempDir()
	tbMust(t, os.WriteFile(filepath.Join(repoDir, "AGENTS.md"), []byte("# Repo Rules\nUse go test ./... before merge.\n"), 0o644))
	claudeFake, reg := &kindCaptureHarness{kind: "claude"}, harness.NewRegistry()
	reg.Register(claudeFake)
	agent := NewAgent(AgentOptions{NodeID: "node-mac", BaseURL: "http://127.0.0.1:3789", Permissions: []string{PermAgent, PermFiles}, Workspaces: []NodeWorkspace{{ID: "ws-repo", Name: "repo", Path: repoDir}}, HarnessRegistry: reg})
	defer agent.Close()
	agent.handleAgentStart(AgentStartRequest{TaskID: "task-ctx-1", BotID: "bot-1", Harness: "claude", Prompt: "fix tests", Workdir: repoDir, SystemPromptAppend: "# Pebble Sub-bot Worker Guide"})
	agent.handleAgentStart(AgentStartRequest{TaskID: "task-ctx-cu", BotID: "bot-1", Harness: "claude", Prompt: "click button", Workdir: repoDir, ExtraEnv: map[string]string{"PEBBLE_MCP_ROLE": "computer_use"}})
	claudeFake.mu.Lock()
	calls := append([]harness.RunOptions(nil), claudeFake.calls...)
	claudeFake.mu.Unlock()
	tbFailIf(t, len(calls) != 2, "expected 2 harness turns, got %d", len(calls))
	tbLazyF(t, !strings.Contains(calls[0].SystemPromptAppend, "# Pebble Sub-bot Worker Guide"), "missing base SystemPromptAppend: %q", func() []any { return []any{calls[0].SystemPromptAppend} })
	tbLazyF(t, !strings.Contains(calls[0].SystemPromptAppend, "Use go test ./... before merge."), "expected AGENTS.md supplemental injection for claude harness, got: %q", func() []any { return []any{calls[0].SystemPromptAppend} })
	tbFailIf(t, calls[1].SystemPromptAppend != "", "computer_use task must not inject supplemental project context, got: %q", calls[1].SystemPromptAppend)
}

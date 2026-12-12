package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"bot-hub/internal/harness"
	"bot-hub/internal/project"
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
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "sess-cap",
		Text:      "ok",
	}, nil
}

func TestAgentProjectContextRPC(t *testing.T) {
	t.Parallel()

	repoDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repoDir, "AGENTS.md"), []byte("# Repo Rules\nAlways run make test.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repoDir, ".claude", "skills", "deploy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".claude", "skills", "deploy", "SKILL.md"), []byte("---\nname: deploy\ndescription: Ship release\n---\n# Body\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Denied when PermFiles is absent.
	agentNoFiles := NewAgent(AgentOptions{
		NodeID:      "node-nofiles",
		Permissions: []string{PermAgent},
		Workspaces: []NodeWorkspace{
			{ID: "ws-app", Name: "app", Path: repoDir, ProjectID: "proj-app"},
		},
	})
	defer agentNoFiles.Close()
	denied := agentNoFiles.execute(context.Background(), Command{
		Action: "project_context",
		Args:   json.RawMessage(`{"projectId":"proj-app"}`),
	})
	if denied.OK {
		t.Fatalf("expected permission error without PermFiles, got OK: %+v", denied)
	}

	// Allowed with PermFiles.
	agent := NewAgent(AgentOptions{
		NodeID:      "node-mac",
		Permissions: []string{PermFiles},
		Workspaces: []NodeWorkspace{
			{ID: "ws-app", Name: "app", Path: repoDir, ProjectID: "proj-app"},
		},
	})
	defer agent.Close()

	res := agent.execute(context.Background(), Command{
		Action: "project_context",
		Args:   json.RawMessage(`{"projectId":"proj-app"}`),
	})
	if !res.OK {
		t.Fatalf("project_context failed: %s", res.Error)
	}
	var got project.ProjectContext
	if err := json.Unmarshal([]byte(res.Output), &got); err != nil {
		t.Fatalf("unmarshal project_context: %v", err)
	}
	if got.Source != project.ContextSourceNode || got.NodeID != "node-mac" || got.ProjectID != "proj-app" || got.WorkspaceID != "ws-app" {
		t.Fatalf("unexpected context metadata: %+v", got)
	}
	if len(got.Instructions) != 1 || got.Instructions[0].Path != "AGENTS.md" {
		t.Fatalf("unexpected instructions: %+v", got.Instructions)
	}
	if len(got.Skills) != 1 || got.Skills[0].Name != "deploy" {
		t.Fatalf("unexpected skills: %+v", got.Skills)
	}
}

func TestHandleAgentStartInjectsSupplementalProjectContext(t *testing.T) {
	t.Parallel()

	repoDir := t.TempDir()
	// AGENTS.md is not natively loaded by Claude Code when CLAUDE.md doesn't @import it.
	if err := os.WriteFile(filepath.Join(repoDir, "AGENTS.md"), []byte("# Repo Rules\nUse go test ./... before merge.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	claudeFake := &kindCaptureHarness{kind: "claude"}
	reg := harness.NewRegistry()
	reg.Register(claudeFake)

	agent := NewAgent(AgentOptions{
		NodeID:          "node-mac",
		BaseURL:         "http://127.0.0.1:3789",
		Permissions:     []string{PermAgent, PermFiles},
		HarnessRegistry: reg,
	})
	defer agent.Close()

	agent.handleAgentStart(AgentStartRequest{
		TaskID:             "task-ctx-1",
		BotID:              "bot-1",
		Harness:            "claude",
		Prompt:             "fix tests",
		Workdir:            repoDir,
		SystemPromptAppend: "# Pebble Sub-bot Worker Guide",
	})

	// computer_use role must NOT get supplemental project context.
	agent.handleAgentStart(AgentStartRequest{
		TaskID:  "task-ctx-cu",
		BotID:   "bot-1",
		Harness: "claude",
		Prompt:  "click button",
		Workdir: repoDir,
		ExtraEnv: map[string]string{
			"PEBBLE_MCP_ROLE": "computer_use",
		},
	})

	claudeFake.mu.Lock()
	calls := append([]harness.RunOptions(nil), claudeFake.calls...)
	claudeFake.mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("expected 2 harness turns, got %d", len(calls))
	}

	if !strings.Contains(calls[0].SystemPromptAppend, "# Pebble Sub-bot Worker Guide") {
		t.Fatalf("missing base SystemPromptAppend: %q", calls[0].SystemPromptAppend)
	}
	if !strings.Contains(calls[0].SystemPromptAppend, "Use go test ./... before merge.") {
		t.Fatalf("expected AGENTS.md supplemental injection for claude harness, got: %q", calls[0].SystemPromptAppend)
	}
	if calls[1].SystemPromptAppend != "" {
		t.Fatalf("computer_use task must not inject supplemental project context, got: %q", calls[1].SystemPromptAppend)
	}
}

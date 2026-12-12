package node

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bot-hub/internal/harness"
)

func TestRemoteAgentRippleEnvAllowlistAndMCPPropagation(t *testing.T) {
	t.Parallel()
	capH := &multiTurnCaptureHarness{}
	reg := harness.NewRegistry()
	reg.Register(capH)

	agent := NewAgent(AgentOptions{
		NodeID:          "node-ripple",
		BaseURL:         "http://192.168.1.50:3789",
		Token:           "node-device-secret",
		Permissions:     []string{PermAgent},
		Enabled:         false,
		HarnessRegistry: reg,
	})
	defer agent.Close()

	agent.handleAgentStart(AgentStartRequest{
		TaskID:             "task-rip-1",
		BotID:              "bot-r",
		Harness:            "fake",
		Prompt:             "execute ripple slice",
		SystemPromptAppend: "# Pebble Ripple Member Guide",
		Workdir:            t.TempDir(),
		MCPHubURL:          "http://127.0.0.1:3789",
		ExtraEnv: map[string]string{
			"PEBBLE_API_TOKEN":    "pbl_s_rip_tok",
			"PEBBLE_RIPPLE_ID":    "rip-42",
			"PEBBLE_RIPPLE_ALIAS": "worker-1",
			"PEBBLE_RIPPLE_ROLE":  "worker",
			"PEBBLE_TASK_KIND":    "ripple",
			"PEBBLE_MCP_ROLE":     "worker",
			"PEBBLE_MCP_TOOLSET":  "ripple",
			"LD_PRELOAD":          "/tmp/evil.so",
		},
	})

	agent.handleAgentSend(AgentSendRequest{
		TaskID: "task-rip-1",
		Prompt: "second turn",
		ExtraEnv: map[string]string{
			"PEBBLE_API_TOKEN":    "pbl_s_rip_tok_2",
			"PEBBLE_RIPPLE_ID":    "rip-42",
			"PEBBLE_RIPPLE_ALIAS": "worker-1",
			"PEBBLE_RIPPLE_ROLE":  "verifier",
			"PEBBLE_TASK_KIND":    "ripple",
		},
	})

	capH.mu.Lock()
	calls := append([]harness.RunOptions(nil), capH.calls...)
	capH.mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("expected 2 harness turns, got %d", len(calls))
	}

	turn1 := calls[0]
	for k, want := range map[string]string{
		"PEBBLE_URL":          "http://192.168.1.50:3789",
		"PEBBLE_API_TOKEN":    "pbl_s_rip_tok",
		"PEBBLE_RIPPLE_ID":    "rip-42",
		"PEBBLE_RIPPLE_ALIAS": "worker-1",
		"PEBBLE_RIPPLE_ROLE":  "worker",
		"PEBBLE_TASK_KIND":    "ripple",
		"PEBBLE_MCP_ROLE":     "worker",
		"PEBBLE_MCP_TOOLSET":  "ripple",
	} {
		if turn1.ExtraEnv[k] != want {
			t.Fatalf("Turn 1 ExtraEnv[%s] = %q, want %q", k, turn1.ExtraEnv[k], want)
		}
		if turn1.MCPEnv[k] != want {
			t.Fatalf("Turn 1 MCPEnv[%s] = %q, want %q", k, turn1.MCPEnv[k], want)
		}
	}
	if _, leaked := turn1.ExtraEnv["LD_PRELOAD"]; leaked {
		t.Fatalf("Turn 1 leaked LD_PRELOAD: %v", turn1.ExtraEnv)
	}
	if turn1.SystemPromptAppend != "# Pebble Ripple Member Guide" {
		t.Fatalf("Turn 1 SystemPromptAppend = %q, want # Pebble Ripple Member Guide", turn1.SystemPromptAppend)
	}

	turn2 := calls[1]
	if turn2.MCPEnv["PEBBLE_RIPPLE_ID"] != "rip-42" ||
		turn2.MCPEnv["PEBBLE_RIPPLE_ALIAS"] != "worker-1" ||
		turn2.MCPEnv["PEBBLE_RIPPLE_ROLE"] != "verifier" ||
		turn2.MCPEnv["PEBBLE_TASK_KIND"] != "ripple" {
		t.Fatalf("Turn 2 MCPEnv missing refreshed ripple keys: %+v", turn2.MCPEnv)
	}
	if turn2.SystemPromptAppend != "# Pebble Ripple Member Guide" {
		t.Fatalf("Turn 2 SystemPromptAppend = %q, want # Pebble Ripple Member Guide", turn2.SystemPromptAppend)
	}
}

func TestResolveMCPHubURLLoopbackGuard(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		reqMCP      string
		tunnelProxy string
		baseURL     string
		want        string
	}{
		{
			name:    "remote node ignores 127.0.0.1 MCPHubURL and uses baseURL",
			reqMCP:  "http://127.0.0.1:3789/",
			baseURL: "http://192.168.1.20:3789/",
			want:    "http://192.168.1.20:3789",
		},
		{
			name:    "remote node ignores localhost MCPHubURL and uses baseURL",
			reqMCP:  "http://localhost:3789",
			baseURL: "https://hub.tailnet.ts.net/",
			want:    "https://hub.tailnet.ts.net",
		},
		{
			name:    "remote node ignores IPv6 loopback MCPHubURL",
			reqMCP:  "http://[::1]:3789",
			baseURL: "http://100.64.0.12:3789",
			want:    "http://100.64.0.12:3789",
		},
		{
			name:        "remote node prefers TunnelProxy over baseURL when MCPHubURL is loopback",
			reqMCP:      "http://127.0.0.1:3789",
			tunnelProxy: "http://127.0.0.1:41234/",
			baseURL:     "https://hub.tailnet.ts.net",
			want:        "http://127.0.0.1:41234",
		},
		{
			name:    "remote node honors explicit non-loopback MCPHubURL",
			reqMCP:  "https://mcp.example.com:8443/",
			baseURL: "http://192.168.1.20:3789",
			want:    "https://mcp.example.com:8443",
		},
		{
			name:    "localhost test keeps loopback MCPHubURL when baseURL is also loopback",
			reqMCP:  "http://127.0.0.1:8888",
			baseURL: "http://127.0.0.1:9999",
			want:    "http://127.0.0.1:8888",
		},
		{
			name:    "empty baseURL keeps loopback MCPHubURL",
			reqMCP:  "http://localhost:3789",
			baseURL: "",
			want:    "http://localhost:3789",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveMCPHubURL(tc.reqMCP, tc.tunnelProxy, tc.baseURL)
			if got != tc.want {
				t.Fatalf("resolveMCPHubURL(%q, %q, %q) = %q, want %q", tc.reqMCP, tc.tunnelProxy, tc.baseURL, got, tc.want)
			}
		})
	}
}

type blockingCancelHarness struct {
	started chan string
}

func (b *blockingCancelHarness) Kind() string                             { return "blocking" }
func (b *blockingCancelHarness) Label() string                            { return "Blocking" }
func (b *blockingCancelHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (b *blockingCancelHarness) Close()                                   {}
func (b *blockingCancelHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	b.started <- opts.Bot.Workspace
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestRemoteAgentCancelAndPruneCleanUpTasksAndScratchDirs(t *testing.T) {
	t.Parallel()
	capH := &multiTurnCaptureHarness{}
	blockH := &blockingCancelHarness{started: make(chan string, 1)}
	reg := harness.NewRegistry()
	reg.Register(capH)
	reg.Register(blockH)

	agent := NewAgent(AgentOptions{
		NodeID:          "node-gc",
		BaseURL:         "http://127.0.0.1:9999",
		Permissions:     []string{PermAgent},
		Enabled:         false,
		HarnessRegistry: reg,
	})
	defer agent.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		agent.handleAgentStart(AgentStartRequest{
			TaskID:  "task-cancel-active",
			BotID:   "bot-gc",
			Harness: "blocking",
			Prompt:  "wait",
		})
	}()
	scratchPath := <-blockH.started
	if _, err := os.Stat(scratchPath); err != nil {
		t.Fatalf("expected scratch dir %q to exist while running: %v", scratchPath, err)
	}
	agent.handleAgentCancel(AgentCancelRequest{TaskID: "task-cancel-active"})
	<-done
	if _, err := os.Stat(scratchPath); !os.IsNotExist(err) {
		t.Fatalf("expected cancelled scratch dir %q removed, err=%v", scratchPath, err)
	}
	agent.tasksMu.Lock()
	_, stillPresent := agent.tasks["task-cancel-active"]
	agent.tasksMu.Unlock()
	if stillPresent {
		t.Fatal("expected cancelled task removed from a.tasks")
	}

	userDir := t.TempDir()
	agent.handleAgentStart(AgentStartRequest{
		TaskID:  "task-cancel-userdir",
		BotID:   "bot-gc",
		Harness: "fake",
		Prompt:  "hi",
		Workdir: userDir,
	})
	agent.handleAgentCancel(AgentCancelRequest{TaskID: "task-cancel-userdir"})
	if _, err := os.Stat(userDir); err != nil {
		t.Fatalf("cancel must never delete user workdir %q: %v", userDir, err)
	}
	agent.tasksMu.Lock()
	_, stillUser := agent.tasks["task-cancel-userdir"]
	agent.tasksMu.Unlock()
	if stillUser {
		t.Fatal("expected cancelled user-dir task removed from a.tasks")
	}

	staleScratch := filepath.Join(t.TempDir(), "stale-scratch")
	freshScratch := filepath.Join(t.TempDir(), "fresh-scratch")
	if err := os.MkdirAll(staleScratch, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(freshScratch, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	agent.tasksMu.Lock()
	agent.tasks["stale-1"] = &remoteAgentTask{
		taskID:       "stale-1",
		scratchDir:   staleScratch,
		lastActiveAt: now.Add(-remoteTaskIdleTTL - time.Minute),
	}
	agent.tasks["fresh-1"] = &remoteAgentTask{
		taskID:       "fresh-1",
		scratchDir:   freshScratch,
		lastActiveAt: now.Add(-time.Minute),
	}
	agent.tasksMu.Unlock()

	agent.pruneIdleTasks(now)

	if _, err := os.Stat(staleScratch); !os.IsNotExist(err) {
		t.Fatalf("expected stale scratch dir removed, err=%v", err)
	}
	if _, err := os.Stat(freshScratch); err != nil {
		t.Fatalf("fresh scratch dir should remain intact, err=%v", err)
	}
	agent.tasksMu.Lock()
	_, hasStale := agent.tasks["stale-1"]
	_, hasFresh := agent.tasks["fresh-1"]
	agent.tasksMu.Unlock()
	if hasStale || !hasFresh {
		t.Fatalf("unexpected task map state after prune: hasStale=%v hasFresh=%v", hasStale, hasFresh)
	}
}

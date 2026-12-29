package node

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
	"bot-hub/internal/worktree"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type parityStubHarness struct {
	kind string
	fn   func(context.Context, harness.RunOptions) (*harness.TurnResult, error)
}

func (s *parityStubHarness) Kind() string                           { return s.kind }
func (s *parityStubHarness) Label() string                          { return s.kind }
func (s *parityStubHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (s *parityStubHarness) SupportsSession() bool                  { return true }
func (s *parityStubHarness) Close()                                 {}
func (s *parityStubHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return s.fn(ctx, opts)
}

func initNodeGitRepo(t *testing.T, dir string) {
	t.Helper()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	run("init")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "init")
}

func TestNodeAgentRemoteEnvSetupRedactionAndWorktreeGuards(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	reg := NewRegistry(nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/nodes/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		reg.ServeWS(r.Context(), conn)
	})
	mux.HandleFunc("POST /api/nodes/disconnect", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	wsDir := t.TempDir()
	initNodeGitRepo(t, wsDir)
	stateDir := t.TempDir()
	setupMarker := filepath.Join(wsDir, "ws-setup.log")

	var mu sync.Mutex
	var seenEnvs []map[string]string
	hReg := harness.NewRegistry()
	hReg.Register(&parityStubHarness{
		kind: "wsstub",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			cp := make(map[string]string, len(opts.Bot.Env))
			for k, v := range opts.Bot.Env {
				cp[k] = v
			}
			mu.Lock()
			seenEnvs = append(seenEnvs, cp)
			mu.Unlock()
			sec := opts.Bot.Env["WS_VAULT_SECRET"]
			if opts.OnText != nil && sec != "" {
				opts.OnText("ws-chunk-" + sec[:6])
				opts.OnText(sec[6:] + "-done")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ws-s1", Text: "reply:" + sec}, nil
		},
	})

	agent := NewAgent(AgentOptions{
		NodeID:          "ws-node-1",
		Name:            "WS Node 1",
		BaseURL:         srv.URL,
		StateDir:        stateDir,
		Permissions:     []string{PermAgent, PermExec, PermFiles},
		Enabled:         true,
		Workspaces:      []NodeWorkspace{{ID: "ws1", Name: "WS1", Path: wsDir}},
		HarnessRegistry: hReg,
	})
	defer agent.Close()

	waitNodeCond(t, 5*time.Second, func() bool {
		info, ok := reg.Get("ws-node-1")
		return ok && info.Connected && info.Transport == "ws"
	}, "ws-node-1 connected")

	info, _ := reg.Get("ws-node-1")
	if !slices.Contains(info.Capabilities, protocol.CapNodeRemoteEnv) || !slices.Contains(info.Capabilities, protocol.CapNodeRemoteSetup) {
		t.Fatalf("expected CapNodeRemoteEnv and CapNodeRemoteSetup, got %v", info.Capabilities)
	}

	remoteExec := NewRemoteExecutor(reg, "ws-node-1")
	const secretVal = "sk-ws-secret-value-5555"
	setupCmd := fmt.Sprintf(`printf "wsrun:%%s\n" "$WS_VAULT_SECRET" >> %q`, setupMarker)

	// 1. Positive Turn 1 + Follow-up Turn 2 (stamp cached, redaction enforced, UserEnv not retained when omitted).
	var notices []string
	var streamed strings.Builder
	r1, err := remoteExec.RunTurn(ctx, execplane.TurnRequest{
		TaskID:           "tsk-ws-env-1",
		DispatchSeq:      1,
		Bot:              config.BotConfig{ID: "bot-ws", Harness: "wsstub"},
		Prompt:           "turn 1",
		WorkspaceID:      "ws1",
		PermissionMode:   config.PermissionModeAuto,
		UserEnv:          map[string]string{"WS_VAULT_SECRET": secretVal, "PATH": "/bad"},
		SensitiveEnvKeys: []string{"WS_VAULT_SECRET"},
		SetupCommand:     setupCmd,
		OnText:           func(c string) { streamed.WriteString(c) },
		OnNotice:         func(code, _ string, _ map[string]any) { notices = append(notices, code) },
	})
	if err != nil {
		t.Fatalf("ws turn 1 failed: %v", err)
	}
	if strings.Contains(streamed.String(), secretVal) || strings.Contains(r1.Text, secretVal) {
		t.Fatalf("secret leaked on Legacy WS turn: streamed=%q text=%q", streamed.String(), r1.Text)
	}
	if !slices.Contains(notices, protocol.NoticeRemoteEnvKeysBlocked) {
		t.Fatalf("expected %s notice, got %v", protocol.NoticeRemoteEnvKeysBlocked, notices)
	}
	rawMarker, err := os.ReadFile(setupMarker)
	if err != nil || strings.TrimSpace(string(rawMarker)) != "wsrun:"+secretVal {
		t.Fatalf("unexpected ws setup marker: err=%v content=%q", err, string(rawMarker))
	}

	// Follow-up turn 2 without UserEnv must NOT see retained Turn 1 secret, and setup command must hit stamp cache.
	_, err = remoteExec.RunTurn(ctx, execplane.TurnRequest{
		TaskID:         "tsk-ws-env-1",
		DispatchSeq:    2,
		IsFollowUp:     true,
		Bot:            config.BotConfig{ID: "bot-ws", Harness: "wsstub"},
		Prompt:         "turn 2",
		WorkspaceID:    "ws1",
		PermissionMode: config.PermissionModeAuto,
	})
	if err != nil {
		t.Fatalf("ws turn 2 failed: %v", err)
	}
	mu.Lock()
	if len(seenEnvs) != 2 || seenEnvs[0]["WS_VAULT_SECRET"] != secretVal || seenEnvs[1]["WS_VAULT_SECRET"] != "" {
		mu.Unlock()
		t.Fatalf("expected Turn 1 secret and zero retained Turn 2 secret, got %+v", seenEnvs)
	}
	mu.Unlock()
	rawMarker2, _ := os.ReadFile(setupMarker)
	if len(strings.Split(strings.TrimSpace(string(rawMarker2)), "\n")) != 1 {
		t.Fatalf("expected WS setup stamp cache hit on follow-up, got %q", string(rawMarker2))
	}

	// 2. SetupCommand negative gates on Legacy WS: plan mode and missing PermExec.
	var planNotices []string
	_, err = remoteExec.RunTurn(ctx, execplane.TurnRequest{
		TaskID:         "tsk-ws-plan",
		DispatchSeq:    1,
		Bot:            config.BotConfig{ID: "bot-plan", Harness: "wsstub"},
		Prompt:         "plan turn",
		WorkspaceID:    "ws1",
		PermissionMode: config.PermissionModePlan,
		SetupCommand:   "exit 99",
		OnNotice:       func(code, _ string, _ map[string]any) { planNotices = append(planNotices, code) },
	})
	if err != nil || !slices.Contains(planNotices, protocol.NoticeRemoteSetupSkippedPlanMode) {
		t.Fatalf("expected plan mode skip notice, err=%v notices=%v", err, planNotices)
	}

	agentNoExec := NewAgent(AgentOptions{
		NodeID:          "ws-node-noexec",
		Name:            "WS Node NoExec",
		BaseURL:         srv.URL,
		StateDir:        t.TempDir(),
		Permissions:     []string{PermAgent, PermFiles},
		Enabled:         true,
		Workspaces:      []NodeWorkspace{{ID: "ws1", Name: "WS1", Path: wsDir}},
		HarnessRegistry: hReg,
	})
	defer agentNoExec.Close()
	waitNodeCond(t, 5*time.Second, func() bool {
		info, ok := reg.Get("ws-node-noexec")
		return ok && info.Connected && info.Transport == "ws"
	}, "ws-node-noexec connected")
	noExecRemote := NewRemoteExecutor(reg, "ws-node-noexec")
	var noExecNotices []string
	_, err = noExecRemote.RunTurn(ctx, execplane.TurnRequest{
		TaskID:         "tsk-ws-noexec",
		DispatchSeq:    1,
		Bot:            config.BotConfig{ID: "bot-noexec", Harness: "wsstub"},
		Prompt:         "noexec turn",
		WorkspaceID:    "ws1",
		PermissionMode: config.PermissionModeAuto,
		SetupCommand:   "exit 99",
		OnNotice:       func(code, _ string, _ map[string]any) { noExecNotices = append(noExecNotices, code) },
	})
	if err != nil || !slices.Contains(noExecNotices, protocol.NoticeRemoteSetupSkippedNoExecPerm) {
		t.Fatalf("expected no-exec skip notice, err=%v notices=%v", err, noExecNotices)
	}

	// 3. Isolated worktree path safety guards on BOTH handleAgentStart and handleAgentSend.
	// 3a. Empty WorktreePath must NEVER fall back to main workspace.
	_, err = remoteExec.RunTurn(ctx, execplane.TurnRequest{
		TaskID:         "tsk-wt-empty",
		DispatchSeq:    1,
		Bot:            config.BotConfig{ID: "bot-wt", Harness: "wsstub"},
		Prompt:         "empty wt",
		WorkspaceID:    "ws1",
		Isolation:      worktree.IsolationWorktree,
		WorktreePath:   "",
		PermissionMode: config.PermissionModeAuto,
	})
	if err == nil || !strings.Contains(err.Error(), "isolated task workspace") {
		t.Fatalf("expected hard reject on empty WorktreePath, got %v", err)
	}

	// 3b. Path outside managed dir must be rejected.
	_, err = remoteExec.RunTurn(ctx, execplane.TurnRequest{
		TaskID:         "tsk-wt-escape",
		DispatchSeq:    1,
		Bot:            config.BotConfig{ID: "bot-wt", Harness: "wsstub"},
		Prompt:         "escape wt",
		WorkspaceID:    "ws1",
		Isolation:      worktree.IsolationWorktree,
		WorktreePath:   wsDir,
		PermissionMode: config.PermissionModeAuto,
	})
	if err == nil || !strings.Contains(err.Error(), "outside node managed") {
		t.Fatalf("expected managed dir rejection, got %v", err)
	}

	// 3c. Valid temp_dir belonging to task A cannot be mounted by task B.
	prepA, pErr := worktree.Prepare(ctx, worktree.NewLocker(), worktree.PrepareRequest{
		TaskID:    "tsk-owner-a",
		StateDir:  stateDir,
		Isolation: worktree.IsolationTempDir,
	})
	if pErr != nil {
		t.Fatalf("prepare temp_dir A: %v", pErr)
	}
	_, err = remoteExec.RunTurn(ctx, execplane.TurnRequest{
		TaskID:         "tsk-owner-b",
		DispatchSeq:    1,
		Bot:            config.BotConfig{ID: "bot-wt", Harness: "wsstub"},
		Prompt:         "steal wt",
		Isolation:      worktree.IsolationTempDir,
		WorktreePath:   prepA.WorktreePath,
		PermissionMode: config.PermissionModeAuto,
	})
	if err == nil || !strings.Contains(err.Error(), "does not belong to task") {
		t.Fatalf("expected wrong task owner rejection, got %v", err)
	}

	// 3d. Valid temp_dir starts cleanly, then deleting it before hot SendTurn rejects follow-up!
	_, err = remoteExec.RunTurn(ctx, execplane.TurnRequest{
		TaskID:         "tsk-owner-a",
		DispatchSeq:    1,
		Bot:            config.BotConfig{ID: "bot-wt", Harness: "wsstub"},
		Prompt:         "turn 1 ok",
		Isolation:      worktree.IsolationTempDir,
		WorktreePath:   prepA.WorktreePath,
		PermissionMode: config.PermissionModeAuto,
	})
	if err != nil {
		t.Fatalf("temp_dir turn 1 failed: %v", err)
	}
	if err := os.RemoveAll(prepA.WorktreePath); err != nil {
		t.Fatalf("remove temp_dir: %v", err)
	}
	_, err = remoteExec.RunTurn(ctx, execplane.TurnRequest{
		TaskID:         "tsk-owner-a",
		DispatchSeq:    2,
		IsFollowUp:     true,
		Bot:            config.BotConfig{ID: "bot-wt", Harness: "wsstub"},
		Prompt:         "turn 2 after removal",
		Isolation:      worktree.IsolationTempDir,
		WorktreePath:   prepA.WorktreePath,
		PermissionMode: config.PermissionModeAuto,
	})
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("expected hot follow-up error after isolated dir removal, got %v", err)
	}
}

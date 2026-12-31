package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func startTestNodeWSServer(t *testing.T, h *Hub, onWS func(*websocket.Conn)) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/nodes/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		tbIf(onWS != nil, func() { onWS(conn) })
		h.Nodes().ServeWS(r.Context(), conn)
	})
	mux.HandleFunc("POST /api/nodes/disconnect", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}
func waitForHubCondition(t *testing.T, timeout time.Duration, fn func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}
func TestRemoteBotTaskLifecycleApprovalsFollowUpAndCancel(t *testing.T) {
	t.Parallel()
	mainWakeCh := make(chan string, 4)
	localHarness := &taskTestHarness{
		kind: "remotefake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mainWakeCh <- opts.Prompt
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "main_s1", Text: "woke"}, nil
		},
	}
	h, _ := newTaskTestHub(t, localHarness, func(cfg *config.HubConfig) {
		cfg.HTTP, cfg.Bots[0].PermissionMode = config.HTTPConfig{Host: "127.0.0.1", Port: 3799}, config.PermissionModeAuto
	})
	tbMust(t, os.MkdirAll(h.cfg.Bots[0].Workspace, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(h.cfg.Bots[0].Workspace, "AGENTS.md"), []byte("Role: Ops specialist for remote builds"), 0o644))
	tbMust(t, os.MkdirAll(h.cfg.SharedDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(h.cfg.SharedDir, "USER.md"), []byte("Prefer concise outputs"), 0o644))
	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	if _, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "hi", DeviceID: "missing-node"}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected missing node error, got %v", err)
	}
	srv := startTestNodeWSServer(t, h, nil)
	noAgentNode := node.NewAgent(node.AgentOptions{NodeID: "files-only", BaseURL: srv.URL, Permissions: []string{node.PermFiles}, Enabled: true})
	defer noAgentNode.Close()
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("files-only")
		return ok && info.Connected
	}, "files-only connected")
	if _, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "hi", DeviceID: "files-only"}); err == nil || !strings.Contains(err.Error(), node.PermLabel(node.PermAgent)) {
		t.Fatalf("expected PermAgent validation error, got %v", err)
	}
	remoteRepo := t.TempDir()
	remoteSub := filepath.Join(remoteRepo, "sub")
	tbMust(t, os.MkdirAll(remoteSub, 0o755))
	var mu sync.Mutex
	var seenOpts []harness.RunOptions
	var turnCount atomic.Int32
	var blockCancelTurn, cancelStarted = make(chan struct{}), make(chan struct{})
	remoteFake := &taskTestHarness{
		kind: "remotefake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := turnCount.Add(1)
			mu.Lock()
			seenOpts = append(seenOpts, opts)
			mu.Unlock()
			if strings.Contains(opts.Prompt, "hang-remote-cancel") {
				close(cancelStarted)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			if n == 1 {
				tbIf(opts.OnText != nil, func() { opts.OnText("remote-chunk-1 ") })
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read_file") })
				qResp, err := opts.OnQuestion(ctx, harness.QuestionRequest{ID: "rq1", Title: "Pick target", Fields: []harness.QuestionField{{Key: "target", Title: "Target", Type: "string"}}})
				if err != nil {
					return nil, err
				}
				pResp, err := opts.OnPermission(ctx, harness.PermissionRequest{ID: "rp1", ToolName: "bash", Kind: "shell", Summary: "make test"})
				if err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "remote-rt-1", Text: fmt.Sprintf("done:%v:%s", qResp.Answers["target"], pResp.Decision), Usage: harness.Usage{CostUSD: 0.02, InputTokens: 20, OutputTokens: 10}}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: opts.SessionID, Text: "followup:" + opts.Prompt}, nil
		},
	}
	remoteReg := harness.NewRegistry()
	remoteReg.Register(remoteFake)
	agent := node.NewAgent(node.AgentOptions{NodeID: "mac-studio", Name: "Mac Studio", BaseURL: srv.URL, Token: "node-secret", Permissions: []string{node.PermAgent, node.PermFiles}, Enabled: true, MaxPermissionMode: config.PermissionModeAsk, Workspaces: []node.NodeWorkspace{{ID: "repo", Name: "Repo", Path: remoteRepo}}, HarnessRegistry: remoteReg})
	defer agent.Close()
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("mac-studio")
		return ok && info.Connected && info.Transport == "ws"
	}, "mac-studio ws connected")
	time.Sleep(25 * time.Millisecond)
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Title: "Remote Build", Prompt: "run remote suite", DeviceID: "mac-studio", WorkspaceID: "repo", Workdir: "sub", Delivery: state.TaskDeliveryWake})
	tbFailIf(t, err != nil, "SpawnTask remote failed: %v", err)
	var pq PendingQuestion
	waitForHubCondition(t, 5*time.Second, func() bool {
		qs := h.ListQuestions("ops")
		if cur, _ := h.GetTask(tk.ID); len(qs) == 1 && cur != nil && cur.Status == state.TaskStatusWaitingQuestion {
			pq = qs[0]
			return true
		}
		return false
	},
		"remote pending question",
	)
	tbFailIf(t, pq.TaskID != tk.ID || pq.DeviceID != "mac-studio", "unexpected question binding: %+v", pq)
	if cur, _ := h.GetTask(tk.ID); cur.Status != state.TaskStatusWaitingQuestion {
		t.Fatalf("expected waiting_question, got %q", cur.Status)
	}
	tbMust(t, tbDrop1(h.AnswerQuestion(pq.ID, map[string]any{"target": "staging"}, false, "")))
	var pa PendingApproval
	waitForHubCondition(t, 5*time.Second, func() bool {
		aprs := h.ListApprovals("ops")
		if cur, _ := h.GetTask(tk.ID); len(aprs) == 1 && cur != nil && cur.Status == state.TaskStatusWaitingApproval {
			pa = aprs[0]
			return true
		}
		return false
	},
		"remote pending approval",
	)
	tbFailIf(t, pa.TaskID != tk.ID || pa.DeviceID != "mac-studio", "unexpected approval binding: %+v", pa)
	if cur, _ := h.GetTask(tk.ID); cur.Status != state.TaskStatusWaitingApproval {
		t.Fatalf("expected waiting_approval, got %q", cur.Status)
	}
	tbMust(t, tbDrop1(h.ReplyApproval(pa.ID, "allow_once", "", "")))
	doneTk, err := h.WaitTask(context.Background(), tk.ID)
	tbFailIf(t, err != nil || doneTk.Status != state.TaskStatusCompleted, "remote task failed: %+v err=%v", doneTk, err)
	tbFailIf(t, doneTk.Output != "done:staging:allow_once" || doneTk.RuntimeSessionID != "remote-rt-1", "unexpected remote task output/session: %+v", doneTk)
	mu.Lock()
	firstOpts := seenOpts[0]
	mu.Unlock()
	tbLazyF(t, strings.Contains(firstOpts.Prompt, "Ops specialist for remote builds"), "remote worker prompt must not leak parent AGENTS.md, got:\n%s", func() []any { return []any{firstOpts.Prompt} })
	tbLazyF(t, strings.Contains(firstOpts.Prompt, "Prefer concise outputs"), "USER.md must not be duplicated in remote ContextSummary prompt, got:\n%s", func() []any { return []any{firstOpts.Prompt} })
	tbLazyF(t, !strings.Contains(firstOpts.SystemPromptAppend, "Prefer concise outputs"), "expected full USER.md in remote SystemPromptAppend, got:\n%s", func() []any { return []any{firstOpts.SystemPromptAppend} })
	tbLazyF(t, !strings.Contains(firstOpts.SystemPromptAppend, "# Pebble Sub-bot Worker Guide") || strings.Contains(firstOpts.SystemPromptAppend, "always the Coordinator"), "expected subtaskPlatformInstructions in remote SystemPromptAppend, got %q", func() []any { return []any{firstOpts.SystemPromptAppend} })
	tbFailIf(t, firstOpts.ExtraEnv["PEBBLE_URL"] != "http://127.0.0.1:3799", "expected MCPHubURL propagated to remote PEBBLE_URL, got %v", firstOpts.ExtraEnv)
	tbFailIf(t, firstOpts.ExtraEnv["AGENT_BROWSER_SESSION"] != "bot-ops", "expected AGENT_BROWSER_SESSION=bot-ops propagated to remote worker, got %v", firstOpts.ExtraEnv)
	select {
	case wakePrompt := <-mainWakeCh:
		tbFailIf(t, !strings.Contains(wakePrompt, "done:staging:allow_once"), "unexpected wake prompt: %q", wakePrompt)
	case <-time.After(3 * time.Second):
		t.Fatal("expected wake delivery after remote task completion")
	}
	evts, err := h.ListTaskEvents(tk.ID, 0, 50)
	tbMust(t, err)
	var sawChunkEvt, sawToolEvt bool
	for _, ev := range evts {
		tbIf(ev.EventType == state.TaskEventChunk, func() { sawChunkEvt = true })
		tbIf(ev.EventType == state.TaskEventToolUse, func() { sawToolEvt = true })
	}
	tbFailIf(t, !sawChunkEvt || !sawToolEvt, "expected chunk and tool_use in bot_task_events, got %+v", evts)
	var sawSSEChunk, sawSSETool, sawSSECompleted bool
drainSSE:
	for {
		select {
		case ev := <-subCh:
			switch ev.Type {
			case "task_chunk":
				sawSSEChunk = true
			case "task_tool_use":
				sawSSETool = true
			case "task_completed":
				sawSSECompleted = true
			}
		default:
			break drainSSE
		}
	}
	tbFailIf(t, !sawSSEChunk || !sawSSETool || !sawSSECompleted, "expected task_chunk, task_tool_use, task_completed SSE events (got chunk=%v tool=%v done=%v)", sawSSEChunk, sawSSETool, sawSSECompleted)
	tbMustf(t, tbDrop1(h.SendToTask(context.Background(), tk.ID, "second step")), "SendToTask remote failed: %v")
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, err := h.GetTask(tk.ID)
		return err == nil && cur.Status == state.TaskStatusCompleted && cur.Output == "followup:second step"
	}, "remote follow-up completion")
	mu.Lock()
	if len(seenOpts) < 2 || seenOpts[1].SessionID != "remote-rt-1" {
		mu.Unlock()
		t.Fatalf("expected follow-up SessionID remote-rt-1, got %+v", seenOpts)
	}
	mu.Unlock()
	if _, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "remote wt missing workdir", DeviceID: "mac-studio", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true}); err == nil || !strings.Contains(err.Error(), "workspaceId or workdir is required") {
		t.Fatalf("expected remote worktree missing workdir error, got %v", err)
	}
	tbFailIf(t, tbDrop1(h.GetTaskDiff(context.Background(), tk.ID)) == nil, "expected GetTaskDiff on scratch non-git remote task to fail")
	tbFailIf(t, tbDrop1(h.LandTask(context.Background(), tk.ID, false)) == nil, "expected LandTask on non-worktree remote task to fail")
	_ = blockCancelTurn
	cTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "hang-remote-cancel", DeviceID: "mac-studio", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	<-cancelStarted
	cancelled, err := h.CancelTask(cTask.ID)
	tbFailIf(t, err != nil || cancelled.Status != state.TaskStatusCancelled, "CancelTask remote failed: %+v err=%v", cancelled, err)
}
func TestRemoteBotTaskOfflineSettlementAndReconnect(t *testing.T) {
	t.Parallel()
	wakeCh := make(chan string, 4)
	localHarness := &taskTestHarness{
		kind: "offlinefake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			wakeCh <- opts.Prompt
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "m1", Text: "ack"}, nil
		},
	}
	h, store := newTaskTestHub(t, localHarness, nil)
	h.Nodes().SetDisconnectGracePeriod(150 * time.Millisecond)
	var connMu sync.Mutex
	var lastWS *websocket.Conn
	srv := startTestNodeWSServer(t, h, func(c *websocket.Conn) {
		connMu.Lock()
		lastWS = c
		connMu.Unlock()
	})
	startedTurn, remoteReg := make(chan struct{}), harness.NewRegistry()
	remoteReg.Register(&taskTestHarness{
		kind: "offlinefake",
		fn: func(ctx context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			close(startedTurn)
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	agent := node.NewAgent(node.AgentOptions{NodeID: "flaky-mac", BaseURL: srv.URL, Permissions: []string{node.PermAgent}, Enabled: true, HarnessRegistry: remoteReg})
	defer agent.Close()
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("flaky-mac")
		return ok && info.Connected
	}, "flaky-mac connected")
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Title: "Flaky Job", Prompt: "wait", DeviceID: "flaky-mac", Delivery: state.TaskDeliveryWake})
	tbMust(t, err)
	<-startedTurn
	agent.Close()
	connMu.Lock()
	ws := lastWS
	connMu.Unlock()
	tbIf(ws != nil, func() { _ = ws.Close(websocket.StatusNormalClosure, "drop") })
	doneTk, err := h.WaitTask(context.Background(), tk.ID)
	tbMust(t, err)
	tbFailIf(t, doneTk.Status != state.TaskStatusPausedOffline || doneTk.RecoveryState != state.TaskRecoveryDeviceOffline || !strings.Contains(doneTk.Error, "remote device offline"), "expected paused_offline remote device offline, got %+v", doneTk)
	select {
	case msg := <-wakeCh:
		tbFailIf(t, !strings.Contains(msg, "paused_offline") || !strings.Contains(strings.ToLower(msg), "offline"), "expected wake prompt with offline pause decision report, got %q", msg)
	case <-time.After(3 * time.Second):
		t.Fatal("expected wake trigger when remote device went offline")
	}
	dangling, err := store.CreateBotTask(state.BotTask{BotID: "ops", Kind: state.TaskKindWorker, Prompt: "orphaned-db", Status: state.TaskStatusRunning, DeviceID: "reconn-node"})
	tbMust(t, err)
	h.handleRemoteNodeReconnected("reconn-node", node.NodeInfo{ID: "reconn-node", Name: "Reconn"}, nil)
	reconciled, err := h.GetTask(dangling.ID)
	tbFailIf(t, err != nil || reconciled.Status != state.TaskStatusFailed || !strings.Contains(reconciled.Error, "lost after node reconnect"), "expected reconciled failed task, got %+v err=%v", reconciled, err)
}
func initTestGitRepo(t *testing.T) string {
	t.Helper()
	repo, ctx := t.TempDir(), context.Background()
	tbMust(t, tbDrop1(runGit(ctx, repo, nil, "init")))
	tbMust(t, tbDrop1(runGit(ctx, repo, nil, "config", "user.name", "Test User")))
	tbMust(t, tbDrop1(runGit(ctx, repo, nil, "config", "user.email", "test@example.com")))
	tbMust(t, os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644))
	tbMust(t, tbDrop1(runGit(ctx, repo, nil, "add", "README.md")))
	tbMust(t, tbDrop1(runGit(ctx, repo, nil, "commit", "--no-verify", "-m", "chore: initial commit")))
	return repo
}
func TestBotTaskWorktreeIsolationCheckpointDiffAndRollback(t *testing.T) {
	t.Parallel()
	repo := initTestGitRepo(t)
	origHead, err := runGit(context.Background(), repo, nil, "rev-parse", "HEAD")
	tbMust(t, err)
	th := &taskTestHarness{
		kind: "wtfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Prompt == "temp-dir-job" {
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "scratch.txt"), []byte("tmp\n"), 0o644); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-tmp", Text: "temp-ok"}, nil
			}
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "README.md"), []byte("hello\nmodified in worktree\n"), 0o644); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "new_file.txt"), []byte("brand new\n"), 0o644); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-wt", Text: "wt-done:" + opts.Bot.Workspace}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) { cfg.Bots[0].Workspace = repo })
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "edit in worktree", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbFailIf(t, err != nil, "SpawnTask worktree failed: %v", err)
	wantBranch := tk.WorktreeBranch
	tbFailIf(t, !strings.HasPrefix(wantBranch, "pebble/edit-in-worktree-") || !strings.Contains(tk.WorktreePath, filepath.Join("worktrees", tk.ID)), "unexpected worktree metadata: %+v", tk)
	doneTk, err := h.WaitTask(context.Background(), tk.ID)
	tbFailIf(t, err != nil || doneTk.Status != state.TaskStatusCompleted, "worktree task failed: %+v err=%v", doneTk, err)
	tbFailIf(t, doneTk.CheckpointRef != "refs/pebble/checkpoints/"+tk.ID, "expected CheckpointRef, got %+v", doneTk)
	curHead, _ := runGit(context.Background(), repo, nil, "rev-parse", "HEAD")
	origStatus, _ := runGit(context.Background(), repo, nil, "status", "--porcelain")
	tbFailIf(t, curHead != origHead || origStatus != "", "expected original repo untouched (head=%s vs %s, status=%q)", curHead, origHead, origStatus)
	wtHead, _ := runGit(context.Background(), doneTk.WorktreePath, nil, "rev-parse", "HEAD")
	wtStatus, _ := runGit(context.Background(), doneTk.WorktreePath, nil, "status", "--porcelain")
	tbFailIf(t, wtHead != origHead || !strings.Contains(wtStatus, "README.md") || !strings.Contains(wtStatus, "new_file.txt"), "expected worktree index/HEAD untouched with tracked+untracked changes, head=%s status=%q", wtHead, wtStatus)
	diff, err := h.GetTaskDiff(context.Background(), tk.ID)
	tbFailIf(t, err != nil, "GetTaskDiff failed: %v", err)
	tbFailIf(t, diff.Branch != wantBranch || diff.CheckpointRef != doneTk.CheckpointRef || len(diff.Files) != 2, "unexpected TaskDiffResult: %+v", diff)
	tbLazyF(t, !strings.Contains(diff.Patch, "modified in worktree") || !strings.Contains(diff.Patch, "brand new"), "expected patch to include tracked & untracked changes:\n%s", func() []any { return []any{diff.Patch} })
	rb1, err := h.RollbackTask(context.Background(), tk.ID, false)
	tbFailIf(t, err != nil || !rb1.RolledBack || rb1.RemovedWorktree, "RollbackTask(removeWorktree=false) failed: %+v err=%v", rb1, err)
	wtStatusAfter, _ := runGit(context.Background(), doneTk.WorktreePath, nil, "status", "--porcelain")
	tbFailIf(t, wtStatusAfter != "", "expected clean worktree after rollback, got %q", wtStatusAfter)
	tk2, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "edit again", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	done2, err := h.WaitTask(context.Background(), tk2.ID)
	tbFailIf(t, err != nil || done2.Status != state.TaskStatusCompleted, "second worktree task failed: %+v err=%v", done2, err)
	rb2, err := h.RollbackTask(context.Background(), tk2.ID, true)
	tbFailIf(t, err != nil || !rb2.RemovedWorktree, "RollbackTask(removeWorktree=true) failed: %+v err=%v", rb2, err)
	if _, statErr := os.Stat(done2.WorktreePath); !os.IsNotExist(statErr) {
		t.Fatalf("expected worktree dir removed: %s", done2.WorktreePath)
	}
	if _, bErr := runGit(context.Background(), repo, nil, "rev-parse", "--verify", done2.WorktreeBranch); bErr == nil {
		t.Fatalf("expected worktree branch %s removed", done2.WorktreeBranch)
	}
	tkTmp, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Prompt: "temp-dir-job", Isolation: state.TaskIsolationTempDir, Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	tbLazyF(t, !strings.Contains(tkTmp.WorktreePath, filepath.Join("task-dirs", tkTmp.ID)), "expected task-dirs path, got %q", func() []any { return []any{tkTmp.WorktreePath} })
	tbMust(t, tbDrop1(h.WaitTask(context.Background(), tkTmp.ID)))
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(tkTmp.WorktreePath, "scratch.txt"))), "expected scratch.txt inside temp_dir: %v")
	tbMust(t, tbDrop1(h.RollbackTask(context.Background(), tkTmp.ID, true)))
	if _, err := os.Stat(tkTmp.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("expected temp_dir removed after rollback")
	}
	if _, err := h.GetTaskDiff(context.Background(), "nonexistent"); !errors.Is(err, state.ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}
}
func TestSubtaskIsolationEnvBrowserSessionPromptsAndRemoteRipple(t *testing.T) {
	t.Parallel()
	repo := initTestGitRepo(t)
	var mu sync.Mutex
	var captured = make(map[string]harness.RunOptions)
	localH := &taskTestHarness{
		kind: "isofake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			tid := opts.ExtraEnv["PEBBLE_TASK_ID"]
			mu.Lock()
			captured[tid] = opts
			mu.Unlock()
			if strings.Contains(opts.Prompt, "edit-in-wt") {
				if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "feature.txt"), []byte("clean\n"), 0o644); err != nil {
					return nil, err
				}
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-" + tid, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, localH, func(cfg *config.HubConfig) {
		cfg.HTTP, cfg.Bots[0].Workspace = config.HTTPConfig{Host: "127.0.0.1", Port: 3798}, repo
		cfg.Bots = append(cfg.Bots, config.BotConfig{ID: "custom", Name: "Custom", Workspace: filepath.Join(cfg.ProjectRoot, "workspaces", "custom"), Harness: "isofake", Env: map[string]string{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "0", "AGENT_BROWSER_SESSION": "pinned-custom-session"}})
		_ = os.MkdirAll(cfg.Bots[1].Workspace, 0o755)
	})
	wt1, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Prompt: "edit-in-wt 1", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	wt2, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Prompt: "worktree 2", Isolation: state.TaskIsolationWorktree, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	rtTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindRoutine, Prompt: "routine check", Isolation: state.TaskIsolationTempDir, Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	deskTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindDesktop, Prompt: "desktop check", MCPRole: "computer_use", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	overrideTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "custom", Kind: state.TaskKindWorker, Prompt: "respect bot env overrides", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	reqEnvOverrideTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Prompt: "respect req extraEnv override", ExtraEnv: map[string]string{"AGENT_BROWSER_SESSION": "explicit-req-sess"}, Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	for _, id := range []string{wt1.ID, wt2.ID, rtTask.ID, deskTask.ID, overrideTask.ID, reqEnvOverrideTask.ID} {
		done, err := h.WaitTask(context.Background(), id)
		tbFailIf(t, err != nil || done.Status != state.TaskStatusCompleted, "task %s failed: %+v err=%v", id, done, err)
	}
	mu.Lock()
	o1, o2, oRt, oDesk, oCustom, oReqOv := captured[wt1.ID], captured[wt2.ID], captured[rtTask.ID], captured[deskTask.ID], captured[overrideTask.ID], captured[reqEnvOverrideTask.ID]
	mu.Unlock()
	if !o1.SkipWorkspaceWrites || !o2.SkipWorkspaceWrites || !oRt.SkipWorkspaceWrites || !oDesk.SkipWorkspaceWrites {
		t.Fatalf("expected SkipWorkspaceWrites=true for worktree/temp_dir/desktop: wt1=%v wt2=%v rt=%v desk=%v", o1.SkipWorkspaceWrites, o2.SkipWorkspaceWrites, oRt.SkipWorkspaceWrites, oDesk.SkipWorkspaceWrites)
	}
	tbFailIf(t, o1.PlatformInstructionsPath != "" || !strings.Contains(o1.SystemPromptAppend, "# Pebble Sub-bot Worker Guide") || strings.Contains(o1.SystemPromptAppend, "proactively start a Ripple"), "expected slim worker SystemPromptAppend without Main Bot PEBBLE.md, got path=%q append=%q", o1.PlatformInstructionsPath, o1.SystemPromptAppend)
	tbFailIf(t, oRt.PlatformInstructionsPath != "" || !strings.Contains(oRt.SystemPromptAppend, "# Pebble Routine Task Guide"), "expected slim routine SystemPromptAppend, got path=%q append=%q", oRt.PlatformInstructionsPath, oRt.SystemPromptAppend)
	tbFailIf(t, oDesk.PlatformInstructionsPath != "" || oDesk.SystemPromptAppend != "", "expected no PEBBLE.md / SystemPromptAppend for computer_use desktop task, got path=%q append=%q", oDesk.PlatformInstructionsPath, oDesk.SystemPromptAppend)
	tbLazyF(t, o1.ExtraEnv["AGENT_BROWSER_SESSION"] != "task-"+wt1.ID || o2.ExtraEnv["AGENT_BROWSER_SESSION"] != "task-"+wt2.ID || o1.ExtraEnv["AGENT_BROWSER_SESSION"] == o2.ExtraEnv["AGENT_BROWSER_SESSION"], "expected distinct task-scoped AGENT_BROWSER_SESSION, got wt1=%q wt2=%q", func() []any { return []any{o1.ExtraEnv["AGENT_BROWSER_SESSION"], o2.ExtraEnv["AGENT_BROWSER_SESSION"]} })
	tbFailIf(t, oRt.ExtraEnv["AGENT_BROWSER_SESSION"] != "task-"+rtTask.ID, "expected routine AGENT_BROWSER_SESSION=task-%s, got %q", rtTask.ID, oRt.ExtraEnv["AGENT_BROWSER_SESSION"])
	tbFailIf(t, oDesk.ExtraEnv["AGENT_BROWSER_SESSION"] != "bot-ops", "expected desktop task to keep bot-ops browser session, got %q", oDesk.ExtraEnv["AGENT_BROWSER_SESSION"])
	if _, exists := oCustom.ExtraEnv["AGENT_BROWSER_SESSION"]; exists {
		t.Fatalf("expected bot.Env AGENT_BROWSER_SESSION override to avoid ExtraEnv overwrite, got %+v", oCustom.ExtraEnv)
	}
	tbFailIf(t, oReqOv.ExtraEnv["AGENT_BROWSER_SESSION"] != "explicit-req-sess", "expected req.ExtraEnv AGENT_BROWSER_SESSION preserved, got %q", oReqOv.ExtraEnv["AGENT_BROWSER_SESSION"])
	tbFailIf(t, o1.ExtraEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] != "1", "expected CLAUDE_CODE_DISABLE_AUTO_MEMORY=1 on local task, got %+v", o1.ExtraEnv)
	if _, exists := oCustom.ExtraEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"]; exists {
		t.Fatalf("expected bot.Env CLAUDE_CODE_DISABLE_AUTO_MEMORY override respected, got %+v", oCustom.ExtraEnv)
	}
	diffRes, err := h.GetTaskDiff(context.Background(), wt1.ID)
	tbFailIf(t, err != nil, "GetTaskDiff failed: %v", err)
	tbLazyF(t, len(diffRes.Files) != 1 || diffRes.Files[0].Path != "feature.txt", "expected clean worktree diff with only feature.txt, got %+v", func() []any { return []any{diffRes.Files} })
	srv := startTestNodeWSServer(t, h, nil)
	var remMu sync.Mutex
	var remOpts harness.RunOptions
	remFake := &taskTestHarness{
		kind: "isofake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			remMu.Lock()
			remOpts = opts
			remMu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rem-rpl-1", Text: "done"}, nil
		},
	}
	remReg := harness.NewRegistry()
	remReg.Register(remFake)
	remAgent := node.NewAgent(node.AgentOptions{NodeID: "remote-rpl-node", BaseURL: srv.URL, Permissions: []string{node.PermAgent}, Enabled: true, HarnessRegistry: remReg})
	defer remAgent.Close()
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("remote-rpl-node")
		return ok && info.Connected && info.Transport == "ws"
	}, "remote-rpl-node connected")
	time.Sleep(25 * time.Millisecond)
	tbMust(t, os.WriteFile(filepath.Join(h.cfg.Bots[0].Workspace, "AGENTS.md"), []byte("Parent Coordinator Persona Must Not Leak"), 0o644))
	tbMust(t, os.MkdirAll(h.cfg.SharedDir, 0o755))
	const remoteTailSentinel = "REMOTE_USER_MD_TAIL_SENTINEL_PAST_4500_RUNES"
	longRemoteUserMD := "Shared User Prefs\n" + strings.Repeat("Keep remote workers aligned with global safety rules.\n", 90) + remoteTailSentinel + "\n"
	tbMust(t, os.WriteFile(filepath.Join(h.cfg.SharedDir, "USER.md"), []byte(longRemoteUserMD), 0o644))
	remTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Prompt: "remote ripple slice", DeviceID: "remote-rpl-node", RippleID: "rpl_remote_1", Alias: "builder", Role: state.TaskRoleWorker, Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "SpawnTask remote ripple failed: %v", err)
	doneRem, err := h.WaitTask(context.Background(), remTask.ID)
	tbFailIf(t, err != nil || doneRem.Status != state.TaskStatusCompleted, "remote ripple task failed: %+v err=%v", doneRem, err)
	remMu.Lock()
	gotRem := remOpts
	remMu.Unlock()
	tbFailNowIf(t, !gotRem.SkipWorkspaceWrites, "expected SkipWorkspaceWrites=true on remote ripple worker")
	tbLazyF(t, strings.Contains(gotRem.Prompt, "Parent Coordinator Persona Must Not Leak"), "remote ripple worker leaked parent AGENTS.md:\n%s", func() []any { return []any{gotRem.Prompt} })
	tbLazyF(t, !strings.Contains(gotRem.SystemPromptAppend, "# Pebble Ripple Member Guide"), "expected remote ripple worker SystemPromptAppend to contain Ripple Member Guide, got %q", func() []any { return []any{gotRem.SystemPromptAppend} })
	tbFailIf(t, strings.Count(gotRem.SystemPromptAppend, remoteTailSentinel) != 1, "expected full untruncated USER.md once in remote SystemPromptAppend, count=%d", strings.Count(gotRem.SystemPromptAppend, remoteTailSentinel))
	tbFailIf(t, strings.Contains(gotRem.Prompt, remoteTailSentinel), "expected USER.md not duplicated in remote Prompt ContextSummary")
	for k, want := range map[string]string{"PEBBLE_TASK_KIND": state.TaskKindWorker, "PEBBLE_DEVICE_ID": "remote-rpl-node", "PEBBLE_RIPPLE_ID": "rpl_remote_1", "PEBBLE_RIPPLE_ALIAS": "builder", "PEBBLE_RIPPLE_ROLE": state.TaskRoleWorker} {
		tbFailIf(t, gotRem.ExtraEnv[k] != want, "remote ExtraEnv[%q] = %q, want %q", k, gotRem.ExtraEnv[k], want)
		tbFailIf(t, gotRem.MCPEnv[k] != want, "remote MCPEnv[%q] = %q, want %q", k, gotRem.MCPEnv[k], want)
	}
	tbFailIf(t, gotRem.ExtraEnv["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] != "1", "expected remote CLAUDE_CODE_DISABLE_AUTO_MEMORY=1, got %+v", gotRem.ExtraEnv)
	nonPrivateBot := config.BotConfig{Workspace: h.cfg.Bots[0].Workspace, Description: "Secret Bot Description"}
	tbGotEq(t, h.buildRemoteContextSummary(nonPrivateBot, false), "", "expected empty buildRemoteContextSummary now that USER.md travels via SystemPromptAppend, got %q")
	privateBot := nonPrivateBot
	privateBot.PrivateSessions = true
	tbGotEq(t, h.buildRemoteContextSummary(privateBot, false), "", "expected empty buildRemoteContextSummary for PrivateSessions bot, got %q")
	tbGotEq(t, h.buildRemoteContextSummary(nonPrivateBot, true), "", "expected empty buildRemoteContextSummary for computer_use worker, got %q")
}

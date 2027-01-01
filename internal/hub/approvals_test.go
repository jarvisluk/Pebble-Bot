package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type questionTestHarness struct {
	run func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (q *questionTestHarness) Kind() string                             { return "opencode" }
func (q *questionTestHarness) Label() string                            { return "OpenCode" }
func (q *questionTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (q *questionTestHarness) Close()                                   {}
func (q *questionTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return q.run(ctx, opts)
}
func TestHubQuestionLifecycleAndUnattendedBypass(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	var mu sync.Mutex
	var sawOnQuestion []bool
	reg := harness.NewRegistry()
	reg.Register(&questionTestHarness{
		run: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			sawOnQuestion = append(sawOnQuestion, opts.OnQuestion != nil)
			mu.Unlock()
			if opts.OnQuestion != nil {
				resp, err := opts.OnQuestion(ctx, harness.QuestionRequest{ID: "frm_1", Title: "Confirm", Fields: []harness.QuestionField{{Key: "q0", Title: "Drink", Type: "string"}}})
				if err != nil {
					return nil, err
				}
				return &harness.TurnResult{Text: fmt.Sprint(resp.Answers["q0"])}, nil
			}
			return &harness.TurnResult{Text: "unattended"}, nil
		},
	})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}}}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	type out struct {
		res *harness.TurnResult
		err error
	}
	done := make(chan out, 1)
	go func() {
		r, err := h.Send(context.Background(), "ops", "choose", SendOptions{Source: "user"})
		done <- out{r, err}
	}()
	var qID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListQuestions("ops"); len(items) == 1 {
			qID = items[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailIf(t, qID == "", "expected pending question in hub")
	items, err := h.AnswerQuestion(qID, map[string]any{"q0": "tea"}, false, "")
	tbFailIf(t, err != nil || len(items) != 0, "AnswerQuestion failed: items=%+v err=%v", items, err)
	if _, err := h.AnswerQuestion(qID, nil, false, ""); !errors.Is(err, ErrQuestionNotFound) {
		t.Fatalf("expected ErrQuestionNotFound on second answer, got %v", err)
	}
	res := <-done
	tbFailIf(t, res.err != nil || res.res.Text != "tea", "unexpected interactive turn result: %+v err=%v", res.res, res.err)
	sawQuestionsEvent, drainDeadline := false, time.After(500*time.Millisecond)
drain:
	for {
		select {
		case ev := <-evCh:
			if ev.Type == "questions" {
				sawQuestionsEvent = true
				break drain
			}
		case <-drainDeadline:
			break drain
		}
	}
	tbFailIf(t, !sawQuestionsEvent, "expected questions SSE event to be broadcast")
	routineDone := make(chan out, 1)
	go func() {
		r, err := h.Send(context.Background(), "ops", "cron", SendOptions{Source: "routine:morning"})
		routineDone <- out{r, err}
	}()
	var qID2 string
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListQuestions("ops"); len(items) == 1 {
			qID2 = items[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailIf(t, qID2 == "", "expected pending question for routine turn")
	_, err = h.AnswerQuestion(qID2, map[string]any{"q0": "coffee"}, false, "")
	tbFailIf(t, err != nil, "AnswerQuestion for routine failed: %v", err)
	res2 := <-routineDone
	tbFailIf(t, res2.err != nil || res2.res.Text != "coffee", "unexpected routine interactive turn result: %+v err=%v", res2.res, res2.err)
	res3, err := h.Send(context.Background(), "ops", "compact", SendOptions{Source: "auto_compact"})
	tbFailIf(t, err != nil || res3.Text != "unattended", "unexpected auto_compact turn result: %+v err=%v", res3, err)
	mu.Lock()
	defer mu.Unlock()
	tbFailIf(t, len(sawOnQuestion) != 3 || !sawOnQuestion[0] || !sawOnQuestion[1] || sawOnQuestion[2], "expected OnQuestion=[true, true, false], got %v", sawOnQuestion)
}

type envCaptureHarness struct {
	mu       sync.Mutex
	lastOpts harness.RunOptions
}

func (e *envCaptureHarness) Kind() string                             { return "fake" }
func (e *envCaptureHarness) Label() string                            { return "Fake" }
func (e *envCaptureHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (e *envCaptureHarness) Close()                                   {}
func (e *envCaptureHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	e.mu.Lock()
	e.lastOpts = opts
	e.mu.Unlock()
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses-env", Text: "ok"}, nil
}
func TestPermissionModeApprovalLifecycleAndSessionAllow(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	var mu sync.Mutex
	var unattendedSawNilPerm bool
	var lastDecisions []string
	fullHarness := &permCapHarness{
		kind: "capfull", caps: harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}, InteractiveApproval: true, SupportsAllowAlways: true},
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Ephemeral {
				mu.Lock()
				unattendedSawNilPerm = opts.OnPermission == nil
				mu.Unlock()
				dec := harness.ResolveApprovalDecision(ctx, opts, harness.PermissionRequest{ToolName: "bash", Kind: "shell", RawInput: map[string]any{"command": "rm -rf /tmp/x"}})
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: dec.Decision}, nil
			}
			if opts.OnPermission == nil {
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "no-perm-cb"}, nil
			}
			resp, err := opts.OnPermission(ctx, harness.PermissionRequest{ID: "r1", ToolName: "bash", Kind: "shell", Title: "bash", Summary: "echo hi", RawInput: map[string]any{"command": "echo hi", "secret": "s3cr3t"}, Options: []harness.PermissionOption{{ID: "real_once", Kind: "allow_once", Label: "Allow once"}, {ID: "session_allow", Kind: "allow_always", Label: "Allow for session"}, {ID: "deny", Kind: "reject", Label: "Deny"}}})
			if err != nil {
				return nil, err
			}
			mu.Lock()
			lastDecisions = append(lastDecisions, resp.Decision+":"+resp.OptionID+":"+resp.Reason)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: resp.Decision}, nil
		},
	}
	autoOnlyHarness := &permCapHarness{
		kind: "capauto", caps: harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto}},
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "auto"}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(fullHarness)
	reg.Register(autoOnlyHarness)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "dev", Name: "Dev", Workspace: filepath.Join(tmp, "workspaces", "dev"), Harness: "capfull", PermissionMode: config.PermissionModeAsk}}}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()
	resQ, err := h.HandleInput(context.Background(), "dev", "/mode", SendOptions{Source: "web"})
	tbFailIf(t, err != nil || !strings.Contains(resQ.Text, "Current permission mode: ask") || strings.Contains(resQ.Text, "edit"), "/mode query failed: res=%+v err=%v", resQ, err)
	resLegacy, err := h.HandleInput(context.Background(), "dev", "/mode edit", SendOptions{Source: "web"})
	tbFailIf(t, err != nil || !strings.Contains(resLegacy.Text, "permission mode to ask"), "/mode edit should normalize to ask: res=%+v err=%v", resLegacy, err)
	tbFailNowIf(t, tbDrop1(h.HandleInput(context.Background(), "dev", "/mode invalid", SendOptions{Source: "web"})) == nil, "expected /mode invalid to fail")
	done1 := make(chan *harness.TurnResult, 1)
	go func() {
		r, err := h.HandleInput(context.Background(), "dev", "run tool 1", SendOptions{Source: "web"})
		tbErrIf(t, err != nil, "turn 1 error: %v", err)
		done1 <- r
	}()
	var apr PendingApproval
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if list := h.ListApprovals("dev"); len(list) == 1 {
			apr = list[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailIf(t, apr.ID == "" || apr.RawInput["secret"] != "[REDACTED]", "expected redacted pending approval, got %+v", apr)
	tbMustf(t, tbDrop1(h.ReplyApproval(apr.ID, "allow_always", "session_allow", "")), "ReplyApproval failed: %v")
	<-done1
	res2, err := h.HandleInput(context.Background(), "dev", "run tool 2", SendOptions{Source: "web"})
	tbFailIf(t, err != nil || res2.Text != "allow_once", "expected sessionAllow hit -> allow_once, got %+v err=%v", res2, err)
	mu.Lock()
	if len(lastDecisions) < 2 || lastDecisions[1] != "allow_once:real_once:" {
		mu.Unlock()
		t.Fatalf("expected second decision to select real_once (not session_allow), got %+v", lastDecisions)
	}
	mu.Unlock()
	tbMust(t, tbDrop2(h.ResetSession("dev")))
	done3 := make(chan error, 1)
	go func() {
		_, err := h.HandleInput(context.Background(), "dev", "run tool 3", SendOptions{Source: "web"})
		done3 <- err
	}()
	var apr3 PendingApproval
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if list := h.ListApprovals("dev"); len(list) == 1 {
			apr3 = list[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailNowIf(t, apr3.ID == "", "expected prompt after ResetSession cleared sessionAllow")
	tbMust(t, tbDrop1(h.ReplyApproval(apr3.ID, "reject", "deny", "危险命令")))
	tbMust(t, <-done3)
	msgs, _ := h.Messages("dev", 20)
	var sawAuditAllow, sawAuditDeny bool
	for _, m := range msgs {
		tbIf(m.Role == "system" && strings.Contains(m.Text, "Always allowed for this session: bash"), func() { sawAuditAllow = true })
		tbIf(m.Role == "system" && strings.Contains(m.Text, "Rejected bash") && strings.Contains(m.Text, "危险命令"), func() { sawAuditDeny = true })
	}
	tbFailIf(t, !sawAuditAllow || !sawAuditDeny, "missing audit messages in %+v", msgs)
	isoRes, err := h.RunIsolated(context.Background(), "dev", "routine", IsolatedOptions{Source: "routine", PermissionMode: config.PermissionModeAsk})
	tbFailIf(t, err != nil || isoRes.Text != "reject", "expected unattended ask to auto-deny, got res=%+v err=%v", isoRes, err)
	mu.Lock()
	if !unattendedSawNilPerm {
		mu.Unlock()
		t.Fatal("expected OnPermission == nil for unattended routine")
	}
	mu.Unlock()
	capAutoKind, askMode := "capauto", config.PermissionModeAsk
	st, err := h.UpdateBot("dev", BotUpdate{Harness: &capAutoKind})
	tbFailIf(t, err != nil || st.PermissionMode != config.PermissionModeAuto, "expected auto fallback when switching harness, got st=%+v err=%v", st, err)
	tbFailNowIf(t, tbDrop1(h.UpdateBot("dev", BotUpdate{PermissionMode: &askMode})) == nil, "expected explicit unsupported permission mode on capauto to fail")
}
func TestBackgroundSourceConsistencyTaskAndRipple(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name                                                      string
		opts                                                      SendOptions
		wantInternal, wantDirect, wantInteractive, wantUserFacing bool
	}{
		{name: "empty_user_source", opts: SendOptions{}, wantInternal: false, wantDirect: true, wantInteractive: true, wantUserFacing: true},
		{name: "web_user_source", opts: SendOptions{Source: "web"}, wantInternal: false, wantDirect: true, wantInteractive: true, wantUserFacing: true},
		{name: "cli_source", opts: SendOptions{Source: "cli"}, wantInternal: false, wantDirect: true, wantInteractive: true, wantUserFacing: true},
		{name: "desktop_task", opts: SendOptions{Source: "desktop_task"}, wantInternal: false, wantDirect: true, wantInteractive: true, wantUserFacing: true},
		{name: "webhook", opts: SendOptions{Source: "webhook"}, wantInternal: false, wantDirect: false, wantInteractive: true, wantUserFacing: false},
		{name: "routine_prefixed", opts: SendOptions{Source: "routine:morning"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "routine_bare", opts: SendOptions{Source: "routine"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "schedule_prefixed", opts: SendOptions{Source: "schedule:daily"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "cron_prefixed", opts: SendOptions{Source: "cron:nightly"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "watch_prefixed", opts: SendOptions{Source: "watch:disk"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "bot_prefixed", opts: SendOptions{Source: "bot:alice"}, wantInternal: false, wantDirect: false, wantInteractive: true, wantUserFacing: false},
		{name: "bot_reply_prefixed", opts: SendOptions{Source: "bot_reply:tsk_1"}, wantInternal: false, wantDirect: false, wantInteractive: true, wantUserFacing: false},
		{name: "peer_prefixed", opts: SendOptions{Source: "peer:mac-mini"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: false},
		{name: "from_bot_id_peer", opts: SendOptions{Source: "web", FromBotID: "alice"}, wantInternal: false, wantDirect: false, wantInteractive: true, wantUserFacing: false},
		{name: "from_bot_id_notify_user", opts: SendOptions{Source: "bot:alice", FromBotID: "alice", NotifyUser: true}, wantInternal: false, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "task_wakeup", opts: SendOptions{Source: "task:tsk_123"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "ripple_wakeup", opts: SendOptions{Source: "ripple:rpl_456"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "system_bare", opts: SendOptions{Source: "system"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "system_wakeup", opts: SendOptions{Source: "system:wakeup"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "system_cluster_rejoin", opts: SendOptions{Source: "system:cluster_rejoin", Hop: 1}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "system_node_offline", opts: SendOptions{Source: "system:node_offline", Hop: 1}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "system_wait_escalation", opts: SendOptions{Source: "system:wait_escalation"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "system_secret", opts: SendOptions{Source: "system:secret"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "system_takeover", opts: SendOptions{Source: "system:takeover"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "system_uppercase", opts: SendOptions{Source: "SYSTEM:cluster_rejoin"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "card_resume", opts: SendOptions{Source: "card:card_1"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "terminal_handback", opts: SendOptions{Source: "terminal:term_1"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: true},
		{name: "memory_dream", opts: SendOptions{Source: "memory_dream"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: false},
		{name: "memory_flush", opts: SendOptions{Source: "memory_flush"}, wantInternal: true, wantDirect: false, wantInteractive: true, wantUserFacing: false},
		{name: "auto_compact_both", opts: SendOptions{Source: "auto_compact", autoCompact: true}, wantInternal: true, wantDirect: false, wantInteractive: false, wantUserFacing: false},
		{name: "auto_compact_source_only", opts: SendOptions{Source: "auto_compact"}, wantInternal: true, wantDirect: false, wantInteractive: false, wantUserFacing: false},
		{name: "auto_compact_flag_only", opts: SendOptions{autoCompact: true}, wantInternal: true, wantDirect: false, wantInteractive: false, wantUserFacing: false},
		{name: "pebble_compact_source_only", opts: SendOptions{Source: "pebble_compact"}, wantInternal: true, wantDirect: false, wantInteractive: false, wantUserFacing: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isInternalSystemWakeupSource(tc.opts); got != tc.wantInternal {
				t.Fatalf("isInternalSystemWakeupSource(%+v) = %v, want %v", tc.opts, got, tc.wantInternal)
			}
			if got := isUserDirectSource(tc.opts); got != tc.wantDirect {
				t.Fatalf("isUserDirectSource(%+v) = %v, want %v", tc.opts, got, tc.wantDirect)
			}
			if got := isInteractiveQuestionSource(tc.opts); got != tc.wantInteractive {
				t.Fatalf("isInteractiveQuestionSource(%+v) = %v, want %v", tc.opts, got, tc.wantInteractive)
			}
			if got := isUserFacingTurn(tc.opts, false); got != tc.wantUserFacing {
				t.Fatalf("isUserFacingTurn(%+v, false) = %v, want %v", tc.opts, got, tc.wantUserFacing)
			}
		})
	}
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	var mu sync.Mutex
	var sawOnQuestion, sawOnPerm []bool
	var hRef *Hub
	reg := harness.NewRegistry()
	reg.Register(&questionTestHarness{
		run: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			sawOnQuestion, sawOnPerm = append(sawOnQuestion, opts.OnQuestion != nil), append(sawOnPerm, opts.OnPermission != nil)
			mu.Unlock()
			switch {
			case strings.Contains(opts.Prompt, "empty"):
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_bg", Text: ""}, nil
			case strings.Contains(opts.Prompt, "explicit-send"):
				if _, sErr := hRef.SendOutboundMessage(opts.Bot.ID, "formal alert", nil); sErr != nil {
					return nil, sErr
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_bg", Text: "internal trace"}, nil
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_bg", Text: "raw coordination note"}, nil
			}
		},
	})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	hRef = h
	tbMustf(t, tbDrop1(h.Send(context.Background(), "ops", "task raw output", SendOptions{Source: "task:tsk_1"})), "task wakeup failed: %v")
	tbMustf(t, tbDrop1(h.Send(context.Background(), "ops", "ripple empty", SendOptions{Source: "ripple:rpl_1"})), "ripple empty wakeup failed: %v")
	tbMustf(t, tbDrop1(h.Send(context.Background(), "ops", "ripple explicit-send", SendOptions{Source: "ripple:rpl_1"})), "ripple explicit-send wakeup failed: %v")
	mu.Lock()
	for i := range sawOnQuestion {
		if !sawOnQuestion[i] || !sawOnPerm[i] {
			mu.Unlock()
			t.Fatalf("background turn %d expected interactive callbacks, got onQuestion=%v onPerm=%v", i, sawOnQuestion[i], sawOnPerm[i])
		}
	}
	mu.Unlock()
	msgs, sawFormalAlert, sawAutoTaskReply := tbVal(h.Messages("ops", 50))(t), false, false
	for _, m := range msgs {
		tbFailIf(t, m.Role == "agent_reply", "background task/ripple wakeup unexpectedly emitted agent_reply: %+v", m)
		tbFailIf(t, m.Role == "system" && m.Text == "No response returned.", "background empty wakeup unexpectedly emitted No response returned.: %+v", m)
		tbFailIf(t, m.Role == "assistant" && m.Text == "internal trace", "explicit send_message wakeup must not duplicate trailing trace: %+v", m)
		tbIf(m.Role == "assistant" && m.Text == "formal alert", func() { sawFormalAlert = true })
		tbIf(m.Role == "assistant" && m.Text == "raw coordination note", func() { sawAutoTaskReply = true })
	}
	tbFailIf(t, !sawAutoTaskReply, "expected auto-delivered assistant bubble on task wakeup without send_message, got %+v", msgs)
	tbFailIf(t, !sawFormalAlert, "expected explicit send_message assistant bubble on ripple wakeup, got %+v", msgs)
}
func TestCloneAttributionOnApprovalsAndQuestions(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&questionTestHarness{
		run: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	})
	bot := config.BotConfig{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{bot}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	rippleClone, soloTask := tbVal(store.CreateBotTask(state.BotTask{ID: "tsk_ripple_clone", BotID: "ops", Kind: state.TaskKindWorker, Title: "@parser", Prompt: "parse logs", Status: state.TaskStatusRunning, RippleID: "rpl_attr_1", Alias: "parser", Role: state.TaskRoleWorker}))(t), tbVal(store.CreateBotTask(state.BotTask{ID: "tsk_solo_worker", BotID: "ops", Kind: state.TaskKindWorker, Title: "Build Release Bundle", Prompt: "build release", Status: state.TaskStatusRunning}))(t)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	drainEvent := func(wantType string) Event {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-evCh:
				if ev.Type == wantType {
					return ev
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE event %q", wantType)
			}
		}
	}
	aprDone := make(chan error, 1)
	go func() {
		_, aErr := h.RequestApprovalForTask(context.Background(), bot, rippleClone.ID, "local", config.PermissionModeAsk, harness.PermissionRequest{ToolName: "bash", Kind: "shell", Title: "Run migration", Summary: "go test ./..."})
		aprDone <- aErr
	}()
	var gotApr PendingApproval
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListApprovals("ops"); len(items) == 1 {
			gotApr = items[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailNowIf(t, gotApr.ID == "", "expected pending approval for ripple clone")
	tbFailIf(t, gotApr.TaskID != rippleClone.ID || gotApr.TaskAlias != "parser" || gotApr.TaskTitle != "@parser" || gotApr.RippleID != "rpl_attr_1", "unexpected ripple clone approval attribution: %+v", gotApr)
	rawApr := tbVal(json.Marshal(gotApr))(t)
	var aprJSON map[string]any
	tbMust(t, json.Unmarshal(rawApr, &aprJSON))
	tbFailIf(t, aprJSON["taskAlias"] != "parser" || aprJSON["taskTitle"] != "@parser" || aprJSON["rippleId"] != "rpl_attr_1", "unexpected approval JSON attribution: %s", string(rawApr))
	aprEv := drainEvent("approvals")
	evPayload, _ := aprEv.Payload.(ApprovalsPayload)
	if len(evPayload.Items) != 1 || evPayload.Items[0].TaskAlias != "parser" || evPayload.Items[0].TaskTitle != "@parser" || evPayload.Items[0].RippleID != "rpl_attr_1" {
		t.Fatalf("expected approvals SSE event with clone attribution, got %+v", aprEv.Payload)
	}
	taskEvs, sawTaskAttr := tbVal(store.ListBotTaskEvents(rippleClone.ID, 0, 20))(t), false
	for _, ev := range taskEvs {
		if ev.EventType == state.TaskEventApproval {
			if m, ok := ev.Payload.(map[string]any); ok && m["taskAlias"] == "parser" && m["taskTitle"] == "@parser" && m["rippleId"] == "rpl_attr_1" {
				sawTaskAttr = true
			}
		}
	}
	tbFailIf(t, !sawTaskAttr, "expected task waiting_approval event to carry clone attribution, got %+v", taskEvs)
	tbMust(t, tbDrop1(h.ReplyApproval(gotApr.ID, "allow_once", "", "")))
	tbMustf(t, <-aprDone, "RequestApprovalForTask failed: %v")
	qDone := make(chan error, 1)
	go func() {
		_, qErr := h.AskQuestionForTask(context.Background(), bot, rippleClone.ID, "local", harness.QuestionRequest{Title: "Pick target branch", Fields: []harness.QuestionField{{Key: "branch", Title: "Branch", Type: "string"}}})
		qDone <- qErr
	}()
	var gotQ PendingQuestion
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListQuestions("ops"); len(items) == 1 {
			gotQ = items[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailNowIf(t, gotQ.ID == "", "expected pending question for ripple clone")
	tbFailIf(t, gotQ.TaskID != rippleClone.ID || gotQ.TaskAlias != "parser" || gotQ.TaskTitle != "@parser" || gotQ.RippleID != "rpl_attr_1", "unexpected ripple clone question attribution: %+v", gotQ)
	rawQ := tbVal(json.Marshal(gotQ))(t)
	var qJSON map[string]any
	tbMust(t, json.Unmarshal(rawQ, &qJSON))
	tbFailIf(t, qJSON["taskAlias"] != "parser" || qJSON["taskTitle"] != "@parser" || qJSON["rippleId"] != "rpl_attr_1", "unexpected question JSON attribution: %s", string(rawQ))
	qEv := drainEvent("questions")
	qPayload, _ := qEv.Payload.(QuestionsPayload)
	if len(qPayload.Items) != 1 || qPayload.Items[0].TaskAlias != "parser" || qPayload.Items[0].TaskTitle != "@parser" || qPayload.Items[0].RippleID != "rpl_attr_1" {
		t.Fatalf("expected questions SSE event with clone attribution, got %+v", qEv.Payload)
	}
	tbMust(t, tbDrop1(h.AnswerQuestion(gotQ.ID, map[string]any{"branch": "main"}, false, "")))
	tbMustf(t, <-qDone, "AskQuestionForTask failed: %v")
	soloDone := make(chan error, 1)
	go func() {
		_, sErr := h.RequestApprovalForTask(context.Background(), bot, soloTask.ID, "", config.PermissionModeAsk, harness.PermissionRequest{ToolName: "write", Title: "Write manifest"})
		soloDone <- sErr
	}()
	var soloApr PendingApproval
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListApprovals("ops"); len(items) == 1 {
			soloApr = items[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailIf(t, soloApr.TaskID != soloTask.ID || soloApr.TaskTitle != "Build Release Bundle" || soloApr.TaskAlias != "" || soloApr.RippleID != "", "unexpected standalone task approval attribution: %+v", soloApr)
	rawSolo, _ := json.Marshal(soloApr)
	var soloJSON map[string]any
	_ = json.Unmarshal(rawSolo, &soloJSON)
	tbFailIf(t, soloJSON["taskTitle"] != "Build Release Bundle", "expected taskTitle in standalone JSON: %s", string(rawSolo))
	if _, hasAlias := soloJSON["taskAlias"]; hasAlias {
		t.Fatalf("expected empty taskAlias omitted from JSON: %s", string(rawSolo))
	}
	if _, hasRipple := soloJSON["rippleId"]; hasRipple {
		t.Fatalf("expected empty rippleId omitted from JSON: %s", string(rawSolo))
	}
	tbMust(t, tbDrop1(h.ReplyApproval(soloApr.ID, "allow_once", "", "")))
	tbMust(t, <-soloDone)
	mainDone := make(chan error, 1)
	go func() {
		_, mErr := h.AskQuestion(context.Background(), bot, harness.QuestionRequest{Title: "Main bot confirm", Fields: []harness.QuestionField{{Key: "ok", Title: "OK", Type: "boolean"}}})
		mainDone <- mErr
	}()
	var mainQ PendingQuestion
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListQuestions("ops"); len(items) == 1 {
			mainQ = items[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	rawMain, _ := json.Marshal(mainQ)
	var mainJSON map[string]any
	_ = json.Unmarshal(rawMain, &mainJSON)
	for _, k := range []string{"taskId", "taskAlias", "taskTitle", "rippleId"} {
		if _, exists := mainJSON[k]; exists {
			t.Fatalf("expected main-bot question JSON to omit %q, got %s", k, string(rawMain))
		}
	}
	tbMust(t, tbDrop1(h.AnswerQuestion(mainQ.ID, map[string]any{"ok": true}, false, "")))
	tbMust(t, <-mainDone)
	missingCtx, missingCancel := context.WithCancel(context.Background())
	missingDone := make(chan error, 1)
	go func() {
		_, mErr := h.RequestApprovalForTask(missingCtx, bot, "tsk_does_not_exist", "", config.PermissionModeAsk, harness.PermissionRequest{ToolName: "bash"})
		missingDone <- mErr
	}()
	var missingApr PendingApproval
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListApprovals("ops"); len(items) == 1 {
			missingApr = items[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if missingApr.TaskID != "tsk_does_not_exist" || missingApr.TaskAlias != "" || missingApr.TaskTitle != "" || missingApr.RippleID != "" {
		missingCancel()
		t.Fatalf("expected empty attribution for missing taskID, got %+v", missingApr)
	}
	missingCancel()
	<-missingDone
}

func TestRequestCrossBotApprovalPausesSubTaskTurnTimeout(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&questionTestHarness{
		run: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"},
			{ID: "worker", Name: "Worker", Workspace: filepath.Join(tmp, "worker"), Harness: "opencode"},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	baseCtx, group := harness.WithTurnTimeoutPauseGroup(context.Background())
	turnCtx, cancelTurn := harness.NewPausableTimeout(baseCtx, 200*time.Millisecond)
	defer cancelTurn()
	taskID := "tsk_cross_bot_pause"
	run := &activeTaskRun{botID: "ops"}
	run.setActivePauseGroup(group)
	h.tasksMu.Lock()
	h.taskStateLocked(taskID).run = run
	h.tasksMu.Unlock()
	defer func() {
		h.tasksMu.Lock()
		h.clearTaskRunLocked(taskID, run)
		h.tasksMu.Unlock()
	}()
	errCh := make(chan error, 1)
	go func() {
		errCh <- h.RequestCrossBotApproval(context.Background(), CrossBotApprovalRequest{
			CallerBotID: "ops",
			TaskID:      taskID,
			TargetBotID: "worker",
			Action:      "update_bot",
		})
	}()
	var aprID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := h.ListApprovals("ops"); len(items) == 1 {
			aprID = items[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailNowIf(t, aprID == "", "expected pending cross-bot approval")
	time.Sleep(300 * time.Millisecond)
	tbMustf(t, turnCtx.Err(), "expected sub-task turn timeout to stay paused while waiting on cross-bot approval, got %v")
	tbMustf(t, tbDrop1(h.ReplyApproval(aprID, "allow_once", "", "")), "ReplyApproval failed: %v")
	tbMustf(t, <-errCh, "RequestCrossBotApproval failed: %v")
}

func TestHubPersistentUpdateApprovalSupersedeExpiryAndInterruptSafety(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"},
		},
	}
	h := New(cfg, store, nil, harness.NewRegistry())

	resolvedV1 := make(chan harness.PermissionResponse, 1)
	p1, err := h.CreateUpdateApproval(UpdateApprovalRequest{
		CallerBotID:    "ops",
		Source:         "local",
		CurrentVersion: "0.4.5",
		TargetVersion:  "0.4.6+aaa",
		TTL:            24 * time.Hour,
		OnResolve: func(resp harness.PermissionResponse) {
			resolvedV1 <- resp
		},
	})
	tbMust(t, err)
	tbFailIf(t, p1.ID == "" || p1.Superseded != 0, "unexpected p1: %+v", p1)

	// Persistent update approval must NOT count as DrainActivity().PendingInputs or trigger wait watchdog escalation.
	tbFailIf(t, h.DrainActivity().PendingInputs != 0, "persistent update approval must not block DrainActivity PendingInputs")
	if items := h.collectWaitingInteractions(h.now().UTC().Add(2 * time.Hour)); len(items) != 0 {
		t.Fatalf("persistent update approval must not trigger wait escalation watchdog, got %+v", items)
	}

	// Interrupt / CancelApprovalsByBot("ops") must NOT destroy persistent update approval.
	tbFailIf(t, h.cancelMainSessionApprovalsByBot("ops") != 0, "interrupt must not cancel persistent update approval")
	tbFailIf(t, h.CancelApprovalsByBot("ops") != 0, "session cancel must not cancel persistent update approval")
	tbFailIf(t, len(h.ListApprovals("ops")) != 1, "expected persistent update approval to remain active")

	// Creating a newer update approval supersedes the older one and invokes OnResolve("superseded").
	resolvedV2 := make(chan harness.PermissionResponse, 1)
	p2, err := h.CreateUpdateApproval(UpdateApprovalRequest{
		CallerBotID:    "ops",
		Source:         "local",
		CurrentVersion: "0.4.5",
		TargetVersion:  "0.4.7+bbb",
		TTL:            150 * time.Millisecond,
		OnResolve: func(resp harness.PermissionResponse) {
			resolvedV2 <- resp
		},
	})
	tbMust(t, err)
	tbFailIf(t, p2.Superseded != 1, "expected p2 to supersede 1 older approval, got %+v", p2)
	select {
	case resp := <-resolvedV1:
		tbFailIf(t, resp.Decision != "superseded", "expected v1 decision=superseded, got %+v", resp)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for v1 supersede callback")
	}

	// Expiry fires OnResolve("expired") and removes card.
	select {
	case resp := <-resolvedV2:
		tbFailIf(t, resp.Decision != "expired", "expected v2 decision=expired, got %+v", resp)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for v2 expiry callback")
	}
	tbFailIf(t, len(h.ListApprovals("ops")) != 0, "expected 0 approvals after expiry")

	// Hub.Close() cancels surviving persistent update approval and invokes OnResolve("cancelled").
	resolvedV3 := make(chan harness.PermissionResponse, 1)
	_, err = h.CreateUpdateApproval(UpdateApprovalRequest{
		CallerBotID:    "ops",
		Source:         "local",
		CurrentVersion: "0.4.5",
		TargetVersion:  "0.4.8+ccc",
		TTL:            24 * time.Hour,
		OnResolve: func(resp harness.PermissionResponse) {
			resolvedV3 <- resp
		},
	})
	tbMust(t, err)
	h.Close()
	select {
	case resp := <-resolvedV3:
		tbFailIf(t, resp.Decision != "cancelled", "expected v3 decision=cancelled on Hub.Close, got %+v", resp)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for v3 cancel callback on Hub.Close")
	}
}

package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type handoffCallRecord struct {
	Harness   string
	SessionID string
	Prompt    string
	Model     string
}

type handoffFakeHarness struct {
	kind  string
	mu    sync.Mutex
	calls []handoffCallRecord
	onRun func(ctx context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (f *handoffFakeHarness) Kind() string { return f.kind }

func (f *handoffFakeHarness) Label() string { return strings.ToUpper(f.kind) }

func (f *handoffFakeHarness) Models(context.Context) ([]string, error) { return nil, nil }

func (f *handoffFakeHarness) Close() {}

func (f *handoffFakeHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	idx := len(f.calls)
	f.calls = append(f.calls, handoffCallRecord{
		Harness:   f.kind,
		SessionID: opts.SessionID,
		Prompt:    opts.Prompt,
		Model:     opts.Bot.Model,
	})
	fn := f.onRun
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, idx, opts)
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "rt_" + f.kind + "_default",
		Text:      f.kind + " ok",
	}, nil
}

func (f *handoffFakeHarness) snapshotCalls() []handoffCallRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]handoffCallRecord, len(f.calls))
	copy(out, f.calls)
	return out
}

func newCrossHarnessTestHub(t *testing.T, codexH, claudeH *handoffFakeHarness) (*Hub, string) {
	t.Helper()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "dev")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	reg := harness.NewRegistry()
	reg.Register(codexH)
	reg.Register(claudeH)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "hub.db"),
		DefaultModels: map[string]string{
			"codex":  "gpt-5.4",
			"claude": "sonnet",
		},
		Bots: []config.BotConfig{
			{
				ID:             "dev",
				Name:           "Dev",
				Workspace:      ws,
				Harness:        "codex",
				Model:          "gpt-5.4",
				ModelInherited: true,
			},
		},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(h.Close)
	return h, ws
}

func runHandoffTestGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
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

func TestCrossHarnessSwitchABAndABAWithGitWorkspace(t *testing.T) {
	t.Parallel()
	var wsPath string
	codexH := &handoffFakeHarness{
		kind: "codex",
		onRun: func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch callIdx {
			case 0:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_codex_1", Model: "gpt-5.4", Text: "Proposed REST endpoint /v1/x"}, nil
			case 1:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_codex_1", Model: "gpt-5.4", Text: "Reviewed app.go changes from claude"}, nil
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_codex_1", Model: "gpt-5.4", Text: "Final polish complete"}, nil
			}
		},
	}
	claudeH := &handoffFakeHarness{
		kind: "claude",
		onRun: func(_ context.Context, _ int, opts harness.RunOptions) (*harness.TurnResult, error) {
			if err := os.WriteFile(filepath.Join(wsPath, "app.go"), []byte("package main\n// updated by claude\n"), 0o644); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(wsPath, "notes.md"), []byte("claude implementation notes\n"), 0o644); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_claude_1", Model: "sonnet", Text: "Implemented /v1/x in app.go"}, nil
		},
	}

	h, ws := newCrossHarnessTestHub(t, codexH, claudeH)
	wsPath = ws

	runHandoffTestGit(t, ws, "init")
	if err := os.WriteFile(filepath.Join(ws, "app.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runHandoffTestGit(t, ws, "add", "app.go")
	runHandoffTestGit(t, ws, "commit", "--no-verify", "-m", "chore: initial commit")

	if _, err := h.Send(context.Background(), "dev", "Design API for X", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("turn 1 codex failed: %v", err)
	}
	sess1, ok := h.store.Get("dev")
	if !ok || sess1.Harness != "codex" || sess1.RuntimeSessionID != "rt_codex_1" || sess1.TurnCount != 1 {
		t.Fatalf("unexpected session after turn 1: ok=%v sess=%+v", ok, sess1)
	}
	bCodex1, ok, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess1.ID, "codex")
	if err != nil || !ok || bCodex1.RuntimeSessionID != "rt_codex_1" || bCodex1.LastSyncedSeq <= 0 {
		t.Fatalf("expected codex binding after turn 1, got ok=%v err=%v b=%+v", ok, err, bCodex1)
	}

	claudeName := "claude"
	stSwitchB, err := h.UpdateBot("dev", BotUpdate{Harness: &claudeName})
	if err != nil {
		t.Fatalf("UpdateBot to claude failed: %v", err)
	}
	if stSwitchB.ArchivedSessions != 0 || stSwitchB.Session == nil || stSwitchB.Session.ID != sess1.ID ||
		stSwitchB.Session.Harness != "claude" || stSwitchB.Session.RuntimeSessionID != "" {
		t.Fatalf("expected continuous logical session on switch A->B, got %+v", stSwitchB)
	}

	if _, err := h.Send(context.Background(), "dev", "Implement the API now", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("turn 2 claude failed: %v", err)
	}
	claudeCalls := claudeH.snapshotCalls()
	if len(claudeCalls) != 1 || claudeCalls[0].SessionID != "" {
		t.Fatalf("expected fresh native session on claude turn 2, got %+v", claudeCalls)
	}
	if !strings.Contains(claudeCalls[0].Prompt, "Cross-harness handoff") ||
		!strings.Contains(claudeCalls[0].Prompt, "[Recent conversation window]") ||
		!strings.Contains(claudeCalls[0].Prompt, "Design API for X") ||
		!strings.Contains(claudeCalls[0].Prompt, "Proposed REST endpoint /v1/x") ||
		!strings.Contains(claudeCalls[0].Prompt, "Implement the API now") {
		t.Fatalf("expected Case B cross-harness seed on claude turn 2, got:\n%s", claudeCalls[0].Prompt)
	}

	sessAfterB, ok := h.store.Get("dev")
	if !ok || sessAfterB.ID != sess1.ID || sessAfterB.TurnCount != 2 || sessAfterB.RuntimeSessionID != "rt_claude_1" {
		t.Fatalf("expected continuous logical session after claude turn 2, got ok=%v sess=%+v", ok, sessAfterB)
	}

	codexName := "codex"
	stSwitchA, err := h.UpdateBot("dev", BotUpdate{Harness: &codexName})
	if err != nil {
		t.Fatalf("UpdateBot back to codex failed: %v", err)
	}
	if stSwitchA.ArchivedSessions != 0 || stSwitchA.Session == nil || stSwitchA.Session.ID != sess1.ID ||
		stSwitchA.Session.Harness != "codex" || stSwitchA.Session.RuntimeSessionID != "rt_codex_1" {
		t.Fatalf("expected codex runtime restored on switch B->A, got %+v", stSwitchA)
	}

	if _, err := h.Send(context.Background(), "dev", "Review the implementation", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("turn 3 codex failed: %v", err)
	}
	codexCalls := codexH.snapshotCalls()
	if len(codexCalls) != 2 || codexCalls[1].SessionID != "rt_codex_1" {
		t.Fatalf("expected codex turn 3 to resume rt_codex_1, got %+v", codexCalls)
	}
	p3 := codexCalls[1].Prompt
	if !strings.Contains(p3, "[Delta conversation since your last turn]") ||
		!strings.Contains(p3, "Implement the API now") ||
		!strings.Contains(p3, "Implemented /v1/x in app.go") ||
		!strings.Contains(p3, "Review the implementation") {
		t.Fatalf("expected Case A delta messages from claude in codex turn 3, got:\n%s", p3)
	}
	if strings.Contains(p3, "Design API for X") || strings.Contains(p3, "Proposed REST endpoint /v1/x") {
		t.Fatalf("Case A delta must NOT re-send codex's own prior turns, got:\n%s", p3)
	}
	if !strings.Contains(p3, "[Workspace files modified since your last turn") ||
		!strings.Contains(p3, "app.go") || !strings.Contains(p3, "notes.md") {
		t.Fatalf("expected workspace modified-files warning note in Case A delta, got:\n%s", p3)
	}

	if _, err := h.Send(context.Background(), "dev", "Add changelog entry", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("turn 4 codex failed: %v", err)
	}
	codexCalls = codexH.snapshotCalls()
	if len(codexCalls) != 3 || codexCalls[2].SessionID != "rt_codex_1" {
		t.Fatalf("expected codex turn 4 to continue rt_codex_1, got %+v", codexCalls)
	}
	if codexCalls[2].Prompt != "Add changelog entry" {
		t.Fatalf("expected Case C zero-overhead prompt on normal same-harness turn, got:\n%s", codexCalls[2].Prompt)
	}

	msgs, err := h.Messages("dev", 50)
	if err != nil {
		t.Fatal(err)
	}
	switchNotes := 0
	for _, m := range msgs {
		if m.SessionID != sess1.ID {
			t.Fatalf("expected all messages on logical session %s, found %+v", sess1.ID, m)
		}
		if m.Role == "system" && strings.Contains(m.Text, "Switched harness") {
			switchNotes++
		}
	}
	if switchNotes != 2 {
		t.Fatalf("expected 2 harness switch system messages on logical session, got %d", switchNotes)
	}
}

func TestCrossHarnessDeltaHandoffNonGitMtimeNote(t *testing.T) {
	t.Parallel()
	var wsPath string
	codexH := &handoffFakeHarness{
		kind: "codex",
		onRun: func(_ context.Context, _ int, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_codex_ng", Text: "codex ack"}, nil
		},
	}
	claudeH := &handoffFakeHarness{
		kind: "claude",
		onRun: func(_ context.Context, _ int, opts harness.RunOptions) (*harness.TurnResult, error) {
			time.Sleep(15 * time.Millisecond)
			if err := os.WriteFile(filepath.Join(wsPath, "draft.txt"), []byte("updated outside git\n"), 0o644); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_claude_ng", Text: "wrote draft.txt"}, nil
		},
	}

	h, ws := newCrossHarnessTestHub(t, codexH, claudeH)
	wsPath = ws

	if err := os.WriteFile(filepath.Join(ws, "existing.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)

	if _, err := h.Send(context.Background(), "dev", "start non-git", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	claudeName := "claude"
	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &claudeName}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Send(context.Background(), "dev", "edit draft", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	codexName := "codex"
	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &codexName}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Send(context.Background(), "dev", "check draft", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}

	calls := codexH.snapshotCalls()
	if len(calls) != 2 {
		t.Fatalf("expected 2 codex calls, got %d", len(calls))
	}
	if !strings.Contains(calls[1].Prompt, "[Workspace files modified since your last turn") ||
		!strings.Contains(calls[1].Prompt, "draft.txt") {
		t.Fatalf("expected non-git mtime note mentioning draft.txt, got:\n%s", calls[1].Prompt)
	}
	if strings.Contains(calls[1].Prompt, "existing.txt") {
		t.Fatalf("pre-existing untouched file should not appear in mtime modified note:\n%s", calls[1].Prompt)
	}
}

func TestCrossHarnessFatalResumeFallbackToSeed(t *testing.T) {
	t.Parallel()
	codexH := &handoffFakeHarness{
		kind: "codex",
		onRun: func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
			if callIdx == 0 {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_codex_stale", Text: "Codex initial architecture"}, nil
			}
			if opts.SessionID == "rt_codex_stale" {
				return nil, errors.New("failed to resume: session not found (rt_codex_stale)")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_codex_fresh", Text: "Codex recovered cleanly"}, nil
		},
	}
	claudeH := &handoffFakeHarness{
		kind: "claude",
		onRun: func(_ context.Context, _ int, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_claude_1", Text: "Claude built parser"}, nil
		},
	}

	h, _ := newCrossHarnessTestHub(t, codexH, claudeH)

	if _, err := h.Send(context.Background(), "dev", "Kick off codex", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	sess1, _ := h.store.Get("dev")

	claudeName := "claude"
	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &claudeName}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Send(context.Background(), "dev", "Build parser", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}

	codexName := "codex"
	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &codexName}); err != nil {
		t.Fatal(err)
	}
	res, err := h.Send(context.Background(), "dev", "Write parser tests", SendOptions{Source: "web"})
	if err != nil {
		t.Fatalf("expected transparent Case B fallback after fatal resume error, got err=%v", err)
	}
	if res.SessionID != "rt_codex_fresh" || res.Text != "Codex recovered cleanly" {
		t.Fatalf("unexpected fallback result: %+v", res)
	}

	codexCalls := codexH.snapshotCalls()
	if len(codexCalls) != 3 {
		t.Fatalf("expected 3 codex calls (turn1, failed resume, fresh retry), got %d", len(codexCalls))
	}
	if codexCalls[1].SessionID != "rt_codex_stale" || !strings.Contains(codexCalls[1].Prompt, "[Delta conversation since your last turn]") {
		t.Fatalf("expected attempt 0 to try Case A delta resume on rt_codex_stale, got %+v", codexCalls[1])
	}
	if codexCalls[2].SessionID != "" ||
		!strings.Contains(codexCalls[2].Prompt, "Cross-harness handoff") ||
		!strings.Contains(codexCalls[2].Prompt, "Kick off codex") ||
		!strings.Contains(codexCalls[2].Prompt, "Codex initial architecture") ||
		!strings.Contains(codexCalls[2].Prompt, "Build parser") ||
		!strings.Contains(codexCalls[2].Prompt, "Claude built parser") {
		t.Fatalf("expected attempt 1 to retry cleanly as Case B with full logical session seed, got:\n%s", codexCalls[2].Prompt)
	}

	sessNow, ok := h.store.Get("dev")
	if !ok || sessNow.ID != sess1.ID || sessNow.TurnCount != 3 || sessNow.RuntimeSessionID != "rt_codex_fresh" || h.store.ArchivedCount("dev") != 0 {
		t.Fatalf("unexpected session after fallback: ok=%v sess=%+v archived=%d", ok, sessNow, h.store.ArchivedCount("dev"))
	}
	bCodex, ok, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess1.ID, "codex")
	if !ok || bCodex.RuntimeSessionID != "rt_codex_fresh" {
		t.Fatalf("expected codex binding updated to rt_codex_fresh, got ok=%v b=%+v", ok, bCodex)
	}
	bClaude, ok, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess1.ID, "claude")
	if !ok || bClaude.RuntimeSessionID != "rt_claude_1" {
		t.Fatalf("expected claude binding preserved after codex fallback, got ok=%v b=%+v", ok, bClaude)
	}
	msgs, _ := h.Messages("dev", 50)
	userCount := 0
	for _, m := range msgs {
		if m.Role == "user" {
			userCount++
		}
	}
	if userCount != 3 {
		t.Fatalf("expected exactly 3 user messages (no duplicate on retry), got %d", userCount)
	}
}

func TestCrossHarnessZeroTurnBounceAndExplicitReset(t *testing.T) {
	t.Parallel()
	codexH := &handoffFakeHarness{
		kind: "codex",
		onRun: func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
			if callIdx <= 1 {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_codex_before_reset", Text: "pre-reset codex reply"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_codex_after_reset", Text: "post-reset codex reply"}, nil
		},
	}
	claudeH := &handoffFakeHarness{
		kind: "claude",
		onRun: func(_ context.Context, _ int, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_claude_after_reset", Text: "post-reset claude reply"}, nil
		},
	}

	h, _ := newCrossHarnessTestHub(t, codexH, claudeH)

	if _, err := h.Send(context.Background(), "dev", "Pre-reset secret", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	sessBeforeReset, _ := h.store.Get("dev")

	claudeName, codexName := "claude", "codex"
	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &claudeName}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &codexName}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Send(context.Background(), "dev", "Same codex after zero-turn bounce", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	calls := codexH.snapshotCalls()
	if calls[1].SessionID != "rt_codex_before_reset" || calls[1].Prompt != "Same codex after zero-turn bounce" {
		t.Fatalf("expected zero-turn bounce to resume cleanly without delta prefix, got %+v", calls[1])
	}

	if _, existed, err := h.ResetSession("dev"); err != nil || !existed {
		t.Fatalf("ResetSession: existed=%v err=%v", existed, err)
	}
	if _, err := h.Send(context.Background(), "dev", "Fresh topic after reset", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	sessAfterReset, ok := h.store.Get("dev")
	if !ok || sessAfterReset.ID == sessBeforeReset.ID || sessAfterReset.RuntimeSessionID != "rt_codex_after_reset" {
		t.Fatalf("expected brand-new logical session after /reset, old=%s new=%+v", sessBeforeReset.ID, sessAfterReset)
	}
	calls = codexH.snapshotCalls()
	if calls[2].SessionID != "" ||
		strings.Contains(calls[2].Prompt, "Pre-reset secret") ||
		strings.Contains(calls[2].Prompt, "[Recent conversation window]") ||
		strings.Contains(calls[2].Prompt, "[Delta conversation") {
		t.Fatalf("explicit /reset must start completely clean, got %+v", calls[2])
	}
	bindingsAfterReset, err := h.store.ListHarnessBindings(state.HarnessBindingOwnerSession, sessAfterReset.ID)
	if err != nil || len(bindingsAfterReset) != 1 || bindingsAfterReset[0].RuntimeSessionID != "rt_codex_after_reset" {
		t.Fatalf("expected only new session binding after /reset, got err=%v list=%+v", err, bindingsAfterReset)
	}

	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &claudeName}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Send(context.Background(), "dev", "Continue fresh topic", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	claudeCalls := claudeH.snapshotCalls()
	if len(claudeCalls) != 1 || claudeCalls[0].SessionID != "" {
		t.Fatalf("expected fresh claude call, got %+v", claudeCalls)
	}
	if !strings.Contains(claudeCalls[0].Prompt, "Fresh topic after reset") ||
		strings.Contains(claudeCalls[0].Prompt, "Pre-reset secret") {
		t.Fatalf("expected post-reset cross-harness seed without pre-reset leak, got:\n%s", claudeCalls[0].Prompt)
	}
}

func TestMidFlightHarnessSwitchDoesNotClobberActiveSession(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	release := make(chan struct{})

	codexH := &handoffFakeHarness{
		kind: "codex",
		onRun: func(_ context.Context, _ int, opts harness.RunOptions) (*harness.TurnResult, error) {
			close(started)
			<-release
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_codex_inflight", Text: "Mid-flight codex result"}, nil
		},
	}
	claudeH := &handoffFakeHarness{
		kind: "claude",
		onRun: func(_ context.Context, _ int, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_claude_next", Text: "Claude picked up cleanly"}, nil
		},
	}

	h, _ := newCrossHarnessTestHub(t, codexH, claudeH)

	done := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "dev", "Long codex turn", SendOptions{Source: "web"})
		done <- err
	}()
	<-started

	claudeName := "claude"
	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &claudeName}); err != nil {
		t.Fatalf("mid-flight UpdateBot failed: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("in-flight codex turn failed: %v", err)
	}

	sess, ok := h.store.Get("dev")
	if !ok || sess.Harness != "claude" || sess.RuntimeSessionID != "" || sess.TurnCount != 1 {
		t.Fatalf("expected active session to remain on claude after mid-flight switch, got ok=%v sess=%+v", ok, sess)
	}
	bCodex, ok, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, "codex")
	if err != nil || !ok || bCodex.RuntimeSessionID != "rt_codex_inflight" {
		t.Fatalf("expected in-flight codex binding saved, got ok=%v err=%v b=%+v", ok, err, bCodex)
	}

	if _, err := h.Send(context.Background(), "dev", "Follow up on claude", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("claude follow-up failed: %v", err)
	}
	claudeCalls := claudeH.snapshotCalls()
	if len(claudeCalls) != 1 || !strings.Contains(claudeCalls[0].Prompt, "Mid-flight codex result") {
		t.Fatalf("expected claude follow-up to seed mid-flight codex output, got %+v", claudeCalls)
	}
}

func TestSameHarnessMissingSessionRecoversWithSeed(t *testing.T) {
	t.Parallel()
	agyH := &handoffFakeHarness{
		kind: "codex",
		onRun: func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch callIdx {
			case 0:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_legacy_host_1", Text: "Saved architecture plan"}, nil
			case 1:
				if opts.SessionID != "rt_legacy_host_1" {
					t.Fatalf("expected resume attempt on rt_legacy_host_1, got %q", opts.SessionID)
				}
				return nil, errors.New(`failed to resume session "rt_legacy_host_1": codex thread/resume error (-32600): no rollout found for thread id rt_legacy_host_1`)
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_isolated_fresh", Text: "Recovered seamlessly"}, nil
			}
		},
	}
	claudeH := &handoffFakeHarness{kind: "claude"}

	h, _ := newCrossHarnessTestHub(t, agyH, claudeH)

	if _, err := h.Send(context.Background(), "dev", "Draft architecture", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	sess1, ok := h.store.Get("dev")
	if !ok {
		t.Fatal("missing active session after turn 1")
	}

	res, err := h.Send(context.Background(), "dev", "Implement step 1", SendOptions{Source: "web"})
	if err != nil {
		t.Fatalf("expected seamless recovery after missing runtime session, got err=%v", err)
	}
	if res.SessionID != "rt_isolated_fresh" || res.Text != "Recovered seamlessly" {
		t.Fatalf("unexpected recovery result: %+v", res)
	}

	calls := agyH.snapshotCalls()
	if len(calls) != 3 {
		t.Fatalf("expected 3 calls (turn1, failed resume, fresh seeded retry), got %d", len(calls))
	}
	if calls[2].SessionID != "" || !strings.Contains(calls[2].Prompt, "Draft architecture") || !strings.Contains(calls[2].Prompt, "Saved architecture plan") {
		t.Fatalf("expected fresh retry seeded with prior conversation, got:\n%s", calls[2].Prompt)
	}

	sessNow, ok := h.store.Get("dev")
	if !ok || sessNow.ID != sess1.ID || sessNow.RuntimeSessionID != "rt_isolated_fresh" || h.store.ArchivedCount("dev") != 0 {
		t.Fatalf("expected active session preserved without archiving, got ok=%v sess=%+v archived=%d", ok, sessNow, h.store.ArchivedCount("dev"))
	}
	msgs, _ := h.Messages("dev", 50)
	for _, m := range msgs {
		if strings.Contains(m.Text, "could not be resumed") {
			t.Fatalf("unexpected resume failure notice in chat timeline: %+v", m)
		}
	}
}

type checkableHandoffFakeHarness struct {
	*handoffFakeHarness
	hasRuntimeSession func(bot config.BotConfig, sessionID string) bool
}

func (c *checkableHandoffFakeHarness) HasRuntimeSession(bot config.BotConfig, sessionID string) bool {
	if c.hasRuntimeSession != nil {
		return c.hasRuntimeSession(bot, sessionID)
	}
	return true
}

func TestMissingRuntimeSessionPrecheckSkipsWastedResume(t *testing.T) {
	t.Parallel()
	var hasRuntime atomic.Bool
	hasRuntime.Store(true)

	base := &handoffFakeHarness{
		kind: "codex",
		onRun: func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
			if callIdx == 0 {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_1", Text: "First turn output"}, nil
			}
			if opts.SessionID != "" {
				t.Fatalf("expected empty SessionID after precheck cleared stale binding, got %q", opts.SessionID)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_2", Text: "Recovered on first call"}, nil
		},
	}
	codexH := &checkableHandoffFakeHarness{
		handoffFakeHarness: base,
		hasRuntimeSession: func(_ config.BotConfig, sessionID string) bool {
			return hasRuntime.Load()
		},
	}
	claudeH := &handoffFakeHarness{kind: "claude"}

	h, _ := newCrossHarnessTestHub(t, base, claudeH)
	h.registry.Register(codexH)

	if _, err := h.Send(context.Background(), "dev", "First turn", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	sess1, ok := h.store.Get("dev")
	if !ok {
		t.Fatal("missing active session after turn 1")
	}

	hasRuntime.Store(false)
	res, err := h.Send(context.Background(), "dev", "Second turn", SendOptions{Source: "web"})
	if err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if res.SessionID != "rt_2" || res.Text != "Recovered on first call" {
		t.Fatalf("unexpected turn 2 result: %+v", res)
	}

	calls := base.snapshotCalls()
	if len(calls) != 2 {
		t.Fatalf("expected exactly 2 calls without wasted resume attempt, got %d", len(calls))
	}
	if calls[1].SessionID != "" ||
		!strings.Contains(calls[1].Prompt, "Cross-harness handoff") ||
		!strings.Contains(calls[1].Prompt, "First turn") ||
		!strings.Contains(calls[1].Prompt, "First turn output") ||
		!strings.Contains(calls[1].Prompt, "Second turn") {
		t.Fatalf("expected single seeded call, got:\n%s", calls[1].Prompt)
	}

	sessNow, ok := h.store.Get("dev")
	if !ok || sessNow.ID != sess1.ID || sessNow.RuntimeSessionID != "rt_2" || h.store.ArchivedCount("dev") != 0 {
		t.Fatalf("expected active session preserved, got ok=%v sess=%+v archived=%d", ok, sessNow, h.store.ArchivedCount("dev"))
	}
	msgs, _ := h.Messages("dev", 50)
	for _, m := range msgs {
		if strings.Contains(m.Text, "could not be resumed") {
			t.Fatalf("unexpected resume failure notice in chat timeline: %+v", m)
		}
	}
}

func TestMissingRuntimeSessionPrecheckWorksAcrossModelSwitch(t *testing.T) {
	t.Parallel()
	var hasRuntime atomic.Bool
	hasRuntime.Store(true)

	base := &handoffFakeHarness{
		kind: "codex",
		onRun: func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
			if callIdx == 0 {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_stale", Model: "gpt-5.4", Text: "Initial openai plan"}, nil
			}
			if opts.SessionID != "" {
				t.Fatalf("expected empty SessionID after precheck across model switch, got %q", opts.SessionID)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_fresh", Model: opts.Bot.Model, Text: "Recovered after model switch"}, nil
		},
	}
	codexH := &checkableHandoffFakeHarness{
		handoffFakeHarness: base,
		hasRuntimeSession: func(_ config.BotConfig, sessionID string) bool {
			return hasRuntime.Load()
		},
	}
	claudeH := &handoffFakeHarness{kind: "claude"}

	h, _ := newCrossHarnessTestHub(t, base, claudeH)
	h.registry.Register(codexH)

	if _, err := h.Send(context.Background(), "dev", "Start task", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	sess1, ok := h.store.Get("dev")
	if !ok {
		t.Fatal("missing session after turn 1")
	}

	nextModel := "gpt-5.3-codex"
	if _, err := h.UpdateBot("dev", BotUpdate{Model: &nextModel}); err != nil {
		t.Fatalf("UpdateBot model failed: %v", err)
	}
	hasRuntime.Store(false)

	res, err := h.Send(context.Background(), "dev", "Continue on 5.3", SendOptions{Source: "web"})
	if err != nil {
		t.Fatalf("expected precheck recovery across same-provider model switch, got err=%v", err)
	}
	if res.SessionID != "rt_fresh" || res.Text != "Recovered after model switch" {
		t.Fatalf("unexpected result: %+v", res)
	}

	calls := base.snapshotCalls()
	if len(calls) != 2 {
		t.Fatalf("expected 2 calls without wasted resume attempt, got %d", len(calls))
	}
	if calls[1].SessionID != "" ||
		calls[1].Model != "gpt-5.3-codex" ||
		!strings.Contains(calls[1].Prompt, "Cross-harness handoff") ||
		!strings.Contains(calls[1].Prompt, "Start task") ||
		!strings.Contains(calls[1].Prompt, "Initial openai plan") {
		t.Fatalf("expected single seeded call on gpt-5.3-codex, got %+v", calls[1])
	}

	sessNow, ok := h.store.Get("dev")
	if !ok || sessNow.ID != sess1.ID || sessNow.RuntimeSessionID != "rt_fresh" || h.store.ArchivedCount("dev") != 0 {
		t.Fatalf("expected session preserved without archiving, got ok=%v sess=%+v archived=%d", ok, sessNow, h.store.ArchivedCount("dev"))
	}
	msgs, _ := h.Messages("dev", 50)
	for _, m := range msgs {
		if strings.Contains(m.Text, "could not be resumed") {
			t.Fatalf("unexpected resume failure notice in chat timeline: %+v", m)
		}
	}
}

func TestTaskMissingRuntimeSessionPrecheckAndFallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("precheck skips wasted resume", func(t *testing.T) {
		var hasRuntime atomic.Bool
		hasRuntime.Store(true)

		base := &handoffFakeHarness{
			kind: "alpha",
			onRun: func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
				if callIdx == 0 {
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_task_1", Text: "task step 1 output"}, nil
				}
				if opts.SessionID != "" {
					t.Fatalf("expected empty SessionID after task precheck, got %q", opts.SessionID)
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_task_2", Text: "task step 2 output"}, nil
			},
		}
		alphaH := &checkableHandoffFakeHarness{
			handoffFakeHarness: base,
			hasRuntimeSession: func(_ config.BotConfig, sessionID string) bool {
				return hasRuntime.Load()
			},
		}
		h, store := newTaskTestHub(t, alphaH, nil)

		tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
			BotID:    "ops",
			Title:    "Precheck Worker",
			Prompt:   "run step 1",
			Harness:  "alpha",
			Delivery: state.TaskDeliverySilent,
		})
		if err != nil {
			t.Fatal(err)
		}
		done1, err := h.WaitTask(ctx, tk.ID)
		if err != nil || done1.RuntimeSessionID != "rt_task_1" {
			t.Fatalf("turn 1 failed: %+v err=%v", done1, err)
		}

		hasRuntime.Store(false)
		if _, err := h.SendToTask(ctx, tk.ID, "run step 2"); err != nil {
			t.Fatal(err)
		}
		done2, err := h.WaitTask(ctx, tk.ID)
		if err != nil || done2.Status != state.TaskStatusCompleted || done2.RuntimeSessionID != "rt_task_2" {
			t.Fatalf("turn 2 failed: %+v err=%v", done2, err)
		}

		calls := base.snapshotCalls()
		if len(calls) != 2 {
			t.Fatalf("expected exactly 2 calls without wasted resume attempt, got %d", len(calls))
		}
		if calls[1].SessionID != "" || !strings.Contains(calls[1].Prompt, "Continued on harness alpha") || !strings.Contains(calls[1].Prompt, "task step 1 output") {
			t.Fatalf("expected seeded handoff prompt on turn 2, got:\n%s", calls[1].Prompt)
		}
		bind, ok, err := store.GetHarnessBinding(state.HarnessBindingOwnerTask, tk.ID, "alpha")
		if err != nil || !ok || bind.RuntimeSessionID != "rt_task_2" {
			t.Fatalf("expected updated task binding rt_task_2, got ok=%v err=%v bind=%+v", ok, err, bind)
		}
	})

	t.Run("same-model missing session fallback recovers", func(t *testing.T) {
		codexH := &handoffFakeHarness{
			kind: "codex",
			onRun: func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
				switch callIdx {
				case 0:
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_codex_stale", Model: "gpt-5.4", Text: "task step 1 codex"}, nil
				case 1:
					if opts.SessionID != "rt_codex_stale" {
						t.Fatalf("expected attempt 0 to try rt_codex_stale, got %q", opts.SessionID)
					}
					return nil, errors.New("failed to resume: session not found (rt_codex_stale)")
				default:
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_codex_fresh", Model: opts.Bot.Model, Text: "task recovered codex"}, nil
				}
			},
		}
		h, store := newTaskTestHub(t, codexH, func(cfg *config.HubConfig) {
			cfg.Bots[0].Model = "gpt-5.4"
		})

		tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
			BotID:    "ops",
			Title:    "Fallback Worker",
			Prompt:   "step 1",
			Harness:  "codex",
			Model:    "gpt-5.4",
			Delivery: state.TaskDeliverySilent,
		})
		if err != nil {
			t.Fatal(err)
		}
		done1, err := h.WaitTask(ctx, tk.ID)
		if err != nil || done1.RuntimeSessionID != "rt_codex_stale" {
			t.Fatalf("turn 1 failed: %+v err=%v", done1, err)
		}

		if _, err := h.SendToTask(ctx, tk.ID, "step 2"); err != nil {
			t.Fatal(err)
		}
		done2, err := h.WaitTask(ctx, tk.ID)
		if err != nil || done2.Status != state.TaskStatusCompleted || done2.RuntimeSessionID != "rt_codex_fresh" {
			t.Fatalf("turn 2 failed: %+v err=%v", done2, err)
		}

		calls := codexH.snapshotCalls()
		if len(calls) != 3 {
			t.Fatalf("expected 3 calls, got %d", len(calls))
		}
		if calls[2].SessionID != "" || !strings.Contains(calls[2].Prompt, "Continued on harness codex") || !strings.Contains(calls[2].Prompt, "task step 1 codex") {
			t.Fatalf("expected seeded retry on attempt 1, got:\n%s", calls[2].Prompt)
		}
		bind, ok, err := store.GetHarnessBinding(state.HarnessBindingOwnerTask, tk.ID, "codex")
		if err != nil || !ok || bind.RuntimeSessionID != "rt_codex_fresh" {
			t.Fatalf("expected updated task binding rt_codex_fresh, got ok=%v err=%v bind=%+v", ok, err, bind)
		}
	})

	t.Run("remote brain skips local precheck", func(t *testing.T) {
		base := &handoffFakeHarness{kind: "alpha"}
		alphaH := &checkableHandoffFakeHarness{
			handoffFakeHarness: base,
			hasRuntimeSession: func(_ config.BotConfig, sessionID string) bool {
				return false
			},
		}
		h, store := newTaskTestHub(t, alphaH, nil)
		bot, ok := h.GetBot("ops")
		if !ok {
			t.Fatal("missing ops bot")
		}

		remoteTask := state.BotTask{
			ID:               "tsk_remote_1",
			BotID:            "ops",
			Kind:             state.TaskKindWorker,
			DeviceID:         "remote-peer-1",
			Harness:          "alpha",
			RuntimeSessionID: "rt_remote_1",
		}
		if err := store.UpsertHarnessBinding(state.HarnessBinding{
			OwnerKind:        state.HarnessBindingOwnerTask,
			OwnerID:          remoteTask.ID,
			Harness:          "alpha",
			RuntimeSessionID: "rt_remote_1",
			LastSyncedSeq:    1,
			UpdatedAt:        time.Now().UTC().Format(state.FixedWidthUTCFormat),
		}); err != nil {
			t.Fatal(err)
		}

		gotSid, _, _ := h.prepareTaskHarnessTurn(ctx, &remoteTask, bot, "follow up", "", nil)
		if gotSid != "rt_remote_1" || remoteTask.RuntimeSessionID != "rt_remote_1" {
			t.Fatalf("remote brain task must preserve remote runtime session, got sid=%q task=%+v", gotSid, remoteTask)
		}
		bind, found, err := store.GetHarnessBinding(state.HarnessBindingOwnerTask, remoteTask.ID, "alpha")
		if err != nil || !found || bind.RuntimeSessionID != "rt_remote_1" {
			t.Fatalf("expected remote binding preserved, found=%v err=%v bind=%+v", found, err, bind)
		}
	})
}

func TestContextOverflowStillArchivesSession(t *testing.T) {
	t.Parallel()
	codexH := &handoffFakeHarness{
		kind: "codex",
		onRun: func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch callIdx {
			case 0:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_full_1", Text: "Initial reply"}, nil
			case 1:
				return nil, errors.New("context_length_exceeded: maximum context length reached")
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_new_2", Text: "Fresh session after overflow"}, nil
			}
		},
	}
	claudeH := &handoffFakeHarness{kind: "claude"}

	h, _ := newCrossHarnessTestHub(t, codexH, claudeH)

	if _, err := h.Send(context.Background(), "dev", "Turn 1", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	sess1, _ := h.store.Get("dev")

	res, err := h.Send(context.Background(), "dev", "Turn 2 overflow", SendOptions{Source: "web"})
	if err != nil {
		t.Fatalf("expected overflow retry to succeed, got %v", err)
	}
	if res.SessionID != "rt_new_2" {
		t.Fatalf("unexpected SessionID after overflow: %q", res.SessionID)
	}
	sess2, _ := h.store.Get("dev")
	if sess2.ID == sess1.ID || h.store.ArchivedCount("dev") != 1 {
		t.Fatalf("expected context overflow to archive previous session, sess1=%s sess2=%s archived=%d", sess1.ID, sess2.ID, h.store.ArchivedCount("dev"))
	}
}

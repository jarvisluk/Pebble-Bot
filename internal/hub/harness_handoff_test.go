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
	Harness, SessionID, Prompt, Model string
}
type handoffFakeHarness struct {
	kind  string
	mu    sync.Mutex
	calls []handoffCallRecord
	onRun func(ctx context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (f *handoffFakeHarness) Kind() string                             { return f.kind }
func (f *handoffFakeHarness) Label() string                            { return strings.ToUpper(f.kind) }
func (f *handoffFakeHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *handoffFakeHarness) Close()                                   {}
func (f *handoffFakeHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	idx := len(f.calls)
	f.calls = append(f.calls, handoffCallRecord{Harness: f.kind, SessionID: opts.SessionID, Prompt: opts.Prompt, Model: opts.Bot.Model})
	fn := f.onRun
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, idx, opts)
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_" + f.kind + "_default", Text: f.kind + " ok"}, nil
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
	tbMust(t, os.MkdirAll(ws, 0o755))
	store := tbVal(state.NewStore(filepath.Join(tmp, "hub.db")))(t)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(codexH)
	reg.Register(claudeH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "hub.db"), DefaultModels: map[string]string{"codex": "gpt-5.4", "claude": "sonnet"}, Bots: []config.BotConfig{{ID: "dev", Name: "Dev", Workspace: ws, Harness: "codex", Model: "gpt-5.4", ModelInherited: true}}}
	h := New(cfg, store, nil, reg)
	t.Cleanup(h.Close)
	return h, ws
}
func runHandoffTestGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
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
	tbMust(t, os.WriteFile(filepath.Join(ws, "app.go"), []byte("package main\n"), 0o644))
	runHandoffTestGit(t, ws, "add", "app.go")
	runHandoffTestGit(t, ws, "commit", "--no-verify", "-m", "chore: initial commit")
	tbMustf(t, tbDrop1(h.Send(context.Background(), "dev", "Design API for X", SendOptions{Source: "web"})), "turn 1 codex failed: %v")
	sess1, ok := h.store.Get("dev")
	tbFailIf(t, !ok || sess1.Harness != "codex" || sess1.RuntimeSessionID != "rt_codex_1" || sess1.TurnCount != 1, "unexpected session after turn 1: ok=%v sess=%+v", ok, sess1)
	bCodex1, ok, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess1.ID, "codex")
	tbFailIf(t, err != nil || !ok || bCodex1.RuntimeSessionID != "rt_codex_1" || bCodex1.LastSyncedSeq <= 0, "expected codex binding after turn 1, got ok=%v err=%v b=%+v", ok, err, bCodex1)
	claudeName := "claude"
	stSwitchB := tbVal(h.UpdateBot("dev", BotUpdate{Harness: &claudeName}))(t, "UpdateBot to claude failed: %v")
	tbFailIf(t, stSwitchB.ArchivedSessions != 0 || stSwitchB.Session == nil || stSwitchB.Session.ID != sess1.ID || stSwitchB.Session.Harness != "claude" || stSwitchB.Session.RuntimeSessionID != "", "expected continuous logical session on switch A->B, got %+v", stSwitchB)
	tbMustf(t, tbDrop1(h.Send(context.Background(), "dev", "Implement the API now", SendOptions{Source: "web"})), "turn 2 claude failed: %v")
	claudeCalls := claudeH.snapshotCalls()
	tbFailIf(t, len(claudeCalls) != 1 || claudeCalls[0].SessionID != "", "expected fresh native session on claude turn 2, got %+v", claudeCalls)
	tbLazyF(t, !strings.Contains(claudeCalls[0].Prompt, "Cross-harness handoff") || !strings.Contains(claudeCalls[0].Prompt, "[Recent conversation window]") || !strings.Contains(claudeCalls[0].Prompt, "Design API for X") || !strings.Contains(claudeCalls[0].Prompt, "Proposed REST endpoint /v1/x") || !strings.Contains(claudeCalls[0].Prompt, "Implement the API now"), "expected Case B cross-harness seed on claude turn 2, got:\n%s", func() []any { return []any{claudeCalls[0].Prompt} })
	if sessAfterB, ok := h.store.Get("dev"); !ok || sessAfterB.ID != sess1.ID || sessAfterB.TurnCount != 2 || sessAfterB.RuntimeSessionID != "rt_claude_1" {
		t.Fatalf("expected continuous logical session after claude turn 2, got ok=%v sess=%+v", ok, sessAfterB)
	}
	codexName := "codex"
	stSwitchA := tbVal(h.UpdateBot("dev", BotUpdate{Harness: &codexName}))(t, "UpdateBot back to codex failed: %v")
	tbFailIf(t, stSwitchA.ArchivedSessions != 0 || stSwitchA.Session == nil || stSwitchA.Session.ID != sess1.ID || stSwitchA.Session.Harness != "codex" || stSwitchA.Session.RuntimeSessionID != "rt_codex_1", "expected codex runtime restored on switch B->A, got %+v", stSwitchA)
	tbMustf(t, tbDrop1(h.Send(context.Background(), "dev", "Review the implementation", SendOptions{Source: "web"})), "turn 3 codex failed: %v")
	codexCalls := codexH.snapshotCalls()
	tbFailIf(t, len(codexCalls) != 2 || codexCalls[1].SessionID != "rt_codex_1", "expected codex turn 3 to resume rt_codex_1, got %+v", codexCalls)
	p3 := codexCalls[1].Prompt
	tbFailIf(t, !strings.Contains(p3, "[Delta conversation since your last turn]") || !strings.Contains(p3, "Implement the API now") || !strings.Contains(p3, "Implemented /v1/x in app.go") || !strings.Contains(p3, "Review the implementation"), "expected Case A delta messages from claude in codex turn 3, got:\n%s", p3)
	tbFailIf(t, strings.Contains(p3, "Design API for X") || strings.Contains(p3, "Proposed REST endpoint /v1/x"), "Case A delta must NOT re-send codex's own prior turns, got:\n%s", p3)
	tbFailIf(t, !strings.Contains(p3, "[Workspace files modified since your last turn") || !strings.Contains(p3, "app.go") || !strings.Contains(p3, "notes.md"), "expected workspace modified-files warning note in Case A delta, got:\n%s", p3)
	tbMustf(t, tbDrop1(h.Send(context.Background(), "dev", "Add changelog entry", SendOptions{Source: "web"})), "turn 4 codex failed: %v")
	codexCalls = codexH.snapshotCalls()
	tbFailIf(t, len(codexCalls) != 3 || codexCalls[2].SessionID != "rt_codex_1", "expected codex turn 4 to continue rt_codex_1, got %+v", codexCalls)
	tbFailIf(t, codexCalls[2].Prompt != "Add changelog entry", "expected Case C zero-overhead prompt on normal same-harness turn, got:\n%s", codexCalls[2].Prompt)
	msgs, switchNotes := tbVal(h.Messages("dev", 50))(t), 0
	for _, m := range msgs {
		tbFailIf(t, m.SessionID != sess1.ID, "expected all messages on logical session %s, found %+v", sess1.ID, m)
		tbIf(m.Role == "system" && strings.Contains(m.Text, "Switched harness"), func() { switchNotes++ })
	}
	tbFailIf(t, switchNotes != 2, "expected 2 harness switch system messages on logical session, got %d", switchNotes)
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
	tbMust(t, os.WriteFile(filepath.Join(ws, "existing.txt"), []byte("old\n"), 0o644))
	time.Sleep(15 * time.Millisecond)
	tbMust(t, tbDrop1(h.Send(context.Background(), "dev", "start non-git", SendOptions{Source: "web"})))
	claudeName := "claude"
	tbMust(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Harness: &claudeName})))
	tbMust(t, tbDrop1(h.Send(context.Background(), "dev", "edit draft", SendOptions{Source: "web"})))
	codexName := "codex"
	tbMust(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Harness: &codexName})))
	tbMust(t, tbDrop1(h.Send(context.Background(), "dev", "check draft", SendOptions{Source: "web"})))
	calls := codexH.snapshotCalls()
	tbFailIf(t, len(calls) != 2, "expected 2 codex calls, got %d", len(calls))
	tbLazyF(t, !strings.Contains(calls[1].Prompt, "[Workspace files modified since your last turn") || !strings.Contains(calls[1].Prompt, "draft.txt"), "expected non-git mtime note mentioning draft.txt, got:\n%s", func() []any { return []any{calls[1].Prompt} })
	tbLazyF(t, strings.Contains(calls[1].Prompt, "existing.txt"), "pre-existing untouched file should not appear in mtime modified note:\n%s", func() []any { return []any{calls[1].Prompt} })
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
	tbMust(t, tbDrop1(h.Send(context.Background(), "dev", "Kick off codex", SendOptions{Source: "web"})))
	sess1, _ := h.store.Get("dev")
	claudeName := "claude"
	tbMust(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Harness: &claudeName})))
	tbMust(t, tbDrop1(h.Send(context.Background(), "dev", "Build parser", SendOptions{Source: "web"})))
	codexName := "codex"
	tbMust(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Harness: &codexName})))
	res := tbVal(h.Send(context.Background(), "dev", "Write parser tests", SendOptions{Source: "web"}))(t, "expected transparent Case B fallback after fatal resume error, got err=%v")
	tbFailIf(t, res.SessionID != "rt_codex_fresh" || res.Text != "Codex recovered cleanly", "unexpected fallback result: %+v", res)
	codexCalls := codexH.snapshotCalls()
	tbFailIf(t, len(codexCalls) != 3, "expected 3 codex calls (turn1, failed resume, fresh retry), got %d", len(codexCalls))
	tbFailIf(t, codexCalls[1].SessionID != "rt_codex_stale" || !strings.Contains(codexCalls[1].Prompt, "[Delta conversation since your last turn]"), "expected attempt 0 to try Case A delta resume on rt_codex_stale, got %+v", codexCalls[1])
	tbFailIf(t, codexCalls[2].SessionID != "" || !strings.Contains(codexCalls[2].Prompt, "Cross-harness handoff") || !strings.Contains(codexCalls[2].Prompt, "Kick off codex") || !strings.Contains(codexCalls[2].Prompt, "Codex initial architecture") || !strings.Contains(codexCalls[2].Prompt, "Build parser") || !strings.Contains(codexCalls[2].Prompt, "Claude built parser"), "expected attempt 1 to retry cleanly as Case B with full logical session seed, got:\n%s", codexCalls[2].Prompt)
	sessNow, ok := h.store.Get("dev")
	tbLazyF(t, !ok || sessNow.ID != sess1.ID || sessNow.TurnCount != 3 || sessNow.RuntimeSessionID != "rt_codex_fresh" || h.store.ArchivedCount("dev") != 0, "unexpected session after fallback: ok=%v sess=%+v archived=%d", func() []any { return []any{ok, sessNow, h.store.ArchivedCount("dev")} })
	bCodex, ok, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess1.ID, "codex")
	tbFailIf(t, !ok || bCodex.RuntimeSessionID != "rt_codex_fresh", "expected codex binding updated to rt_codex_fresh, got ok=%v b=%+v", ok, bCodex)
	bClaude, ok, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess1.ID, "claude")
	tbFailIf(t, !ok || bClaude.RuntimeSessionID != "rt_claude_1", "expected claude binding preserved after codex fallback, got ok=%v b=%+v", ok, bClaude)
	msgs, _ := h.Messages("dev", 50)
	userCount := 0
	for _, m := range msgs {
		tbIf(m.Role == "user", func() { userCount++ })
	}
	tbFailIf(t, userCount != 3, "expected exactly 3 user messages (no duplicate on retry), got %d", userCount)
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
	tbMust(t, tbDrop1(h.Send(context.Background(), "dev", "Pre-reset secret", SendOptions{Source: "web"})))
	sessBeforeReset, _ := h.store.Get("dev")
	claudeName, codexName := "claude", "codex"
	tbMust(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Harness: &claudeName})))
	tbMust(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Harness: &codexName})))
	tbMust(t, tbDrop1(h.Send(context.Background(), "dev", "Same codex after zero-turn bounce", SendOptions{Source: "web"})))
	calls := codexH.snapshotCalls()
	tbFailIf(t, calls[1].SessionID != "rt_codex_before_reset" || calls[1].Prompt != "Same codex after zero-turn bounce", "expected zero-turn bounce to resume cleanly without delta prefix, got %+v", calls[1])
	if _, existed, err := h.ResetSession("dev"); err != nil || !existed {
		t.Fatalf("ResetSession: existed=%v err=%v", existed, err)
	}
	tbMust(t, tbDrop1(h.Send(context.Background(), "dev", "Fresh topic after reset", SendOptions{Source: "web"})))
	sessAfterReset, ok := h.store.Get("dev")
	tbLazyF(t, !ok || sessAfterReset.ID == sessBeforeReset.ID || sessAfterReset.RuntimeSessionID != "rt_codex_after_reset", "expected brand-new logical session after /reset, old=%s new=%+v", func() []any { return []any{sessBeforeReset.ID, sessAfterReset} })
	calls = codexH.snapshotCalls()
	tbFailIf(t, calls[2].SessionID != "" || strings.Contains(calls[2].Prompt, "Pre-reset secret") || strings.Contains(calls[2].Prompt, "[Recent conversation window]") || strings.Contains(calls[2].Prompt, "[Delta conversation"), "explicit /reset must start completely clean, got %+v", calls[2])
	bindingsAfterReset, err := h.store.ListHarnessBindings(state.HarnessBindingOwnerSession, sessAfterReset.ID)
	tbFailIf(t, err != nil || len(bindingsAfterReset) != 1 || bindingsAfterReset[0].RuntimeSessionID != "rt_codex_after_reset", "expected only new session binding after /reset, got err=%v list=%+v", err, bindingsAfterReset)
	tbMust(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Harness: &claudeName})))
	tbMust(t, tbDrop1(h.Send(context.Background(), "dev", "Continue fresh topic", SendOptions{Source: "web"})))
	claudeCalls := claudeH.snapshotCalls()
	tbFailIf(t, len(claudeCalls) != 1 || claudeCalls[0].SessionID != "", "expected fresh claude call, got %+v", claudeCalls)
	tbLazyF(t, !strings.Contains(claudeCalls[0].Prompt, "Fresh topic after reset") || strings.Contains(claudeCalls[0].Prompt, "Pre-reset secret"), "expected post-reset cross-harness seed without pre-reset leak, got:\n%s", func() []any { return []any{claudeCalls[0].Prompt} })
}
func TestMidFlightHarnessSwitchDoesNotClobberActiveSession(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}), make(chan struct{})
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
	tbMustf(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Harness: &claudeName})), "mid-flight UpdateBot failed: %v")
	close(release)
	tbMustf(t, <-done, "in-flight codex turn failed: %v")
	sess, ok := h.store.Get("dev")
	tbFailIf(t, !ok || sess.Harness != "claude" || sess.RuntimeSessionID != "" || sess.TurnCount != 1, "expected active session to remain on claude after mid-flight switch, got ok=%v sess=%+v", ok, sess)
	bCodex, ok, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, "codex")
	tbFailIf(t, err != nil || !ok || bCodex.RuntimeSessionID != "rt_codex_inflight", "expected in-flight codex binding saved, got ok=%v err=%v b=%+v", ok, err, bCodex)
	tbMustf(t, tbDrop1(h.Send(context.Background(), "dev", "Follow up on claude", SendOptions{Source: "web"})), "claude follow-up failed: %v")
	if claudeCalls := claudeH.snapshotCalls(); len(claudeCalls) != 1 || !strings.Contains(claudeCalls[0].Prompt, "Mid-flight codex result") {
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
				tbFailIf(t, opts.SessionID != "rt_legacy_host_1", "expected resume attempt on rt_legacy_host_1, got %q", opts.SessionID)
				return nil, errors.New(`failed to resume session "rt_legacy_host_1": codex thread/resume error (-32600): no rollout found for thread id rt_legacy_host_1`)
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_isolated_fresh", Text: "Recovered seamlessly"}, nil
			}
		},
	}
	claudeH := &handoffFakeHarness{kind: "claude"}
	h, _ := newCrossHarnessTestHub(t, agyH, claudeH)
	tbMust(t, tbDrop1(h.Send(context.Background(), "dev", "Draft architecture", SendOptions{Source: "web"})))
	sess1, ok := h.store.Get("dev")
	tbFailNowIf(t, !ok, "missing active session after turn 1")
	res := tbVal(h.Send(context.Background(), "dev", "Implement step 1", SendOptions{Source: "web"}))(t, "expected seamless recovery after missing runtime session, got err=%v")
	tbFailIf(t, res.SessionID != "rt_isolated_fresh" || res.Text != "Recovered seamlessly", "unexpected recovery result: %+v", res)
	calls := agyH.snapshotCalls()
	tbFailIf(t, len(calls) != 3, "expected 3 calls (turn1, failed resume, fresh seeded retry), got %d", len(calls))
	tbFailIf(t, calls[2].SessionID != "" || !strings.Contains(calls[2].Prompt, "Draft architecture") || !strings.Contains(calls[2].Prompt, "Saved architecture plan"), "expected fresh retry seeded with prior conversation, got:\n%s", calls[2].Prompt)
	if sessNow, ok := h.store.Get("dev"); !ok || sessNow.ID != sess1.ID || sessNow.RuntimeSessionID != "rt_isolated_fresh" || h.store.ArchivedCount("dev") != 0 {
		t.Fatalf("expected active session preserved without archiving, got ok=%v sess=%+v archived=%d", ok, sessNow, h.store.ArchivedCount("dev"))
	}
	msgs, _ := h.Messages("dev", 50)
	for _, m := range msgs {
		tbFailIf(t, strings.Contains(m.Text, "could not be resumed"), "unexpected resume failure notice in chat timeline: %+v", m)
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
			tbFailIf(t, opts.SessionID != "", "expected empty SessionID after precheck cleared stale binding, got %q", opts.SessionID)
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_2", Text: "Recovered on first call"}, nil
		},
	}
	codexH := &checkableHandoffFakeHarness{
		handoffFakeHarness: base,
		hasRuntimeSession:  func(_ config.BotConfig, sessionID string) bool { return hasRuntime.Load() },
	}
	claudeH := &handoffFakeHarness{kind: "claude"}
	h, _ := newCrossHarnessTestHub(t, base, claudeH)
	h.registry.Register(codexH)
	tbMust(t, tbDrop1(h.Send(context.Background(), "dev", "First turn", SendOptions{Source: "web"})))
	sess1, ok := h.store.Get("dev")
	tbFailNowIf(t, !ok, "missing active session after turn 1")
	hasRuntime.Store(false)
	res := tbVal(h.Send(context.Background(), "dev", "Second turn", SendOptions{Source: "web"}))(t, "turn 2 failed: %v")
	tbFailIf(t, res.SessionID != "rt_2" || res.Text != "Recovered on first call", "unexpected turn 2 result: %+v", res)
	calls := base.snapshotCalls()
	tbFailIf(t, len(calls) != 2, "expected exactly 2 calls without wasted resume attempt, got %d", len(calls))
	tbFailIf(t, calls[1].SessionID != "" || !strings.Contains(calls[1].Prompt, "Cross-harness handoff") || !strings.Contains(calls[1].Prompt, "First turn") || !strings.Contains(calls[1].Prompt, "First turn output") || !strings.Contains(calls[1].Prompt, "Second turn"), "expected single seeded call, got:\n%s", calls[1].Prompt)
	if sessNow, ok := h.store.Get("dev"); !ok || sessNow.ID != sess1.ID || sessNow.RuntimeSessionID != "rt_2" || h.store.ArchivedCount("dev") != 0 {
		t.Fatalf("expected active session preserved, got ok=%v sess=%+v archived=%d", ok, sessNow, h.store.ArchivedCount("dev"))
	}
	msgs, _ := h.Messages("dev", 50)
	for _, m := range msgs {
		tbFailIf(t, strings.Contains(m.Text, "could not be resumed"), "unexpected resume failure notice in chat timeline: %+v", m)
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
			tbFailIf(t, opts.SessionID != "", "expected empty SessionID after precheck across model switch, got %q", opts.SessionID)
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_fresh", Model: opts.Bot.Model, Text: "Recovered after model switch"}, nil
		},
	}
	codexH := &checkableHandoffFakeHarness{
		handoffFakeHarness: base,
		hasRuntimeSession:  func(_ config.BotConfig, sessionID string) bool { return hasRuntime.Load() },
	}
	claudeH := &handoffFakeHarness{kind: "claude"}
	h, _ := newCrossHarnessTestHub(t, base, claudeH)
	h.registry.Register(codexH)
	tbMust(t, tbDrop1(h.Send(context.Background(), "dev", "Start task", SendOptions{Source: "web"})))
	sess1, ok := h.store.Get("dev")
	tbFailNowIf(t, !ok, "missing session after turn 1")
	nextModel := "gpt-5.3-codex"
	tbMustf(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Model: &nextModel})), "UpdateBot model failed: %v")
	hasRuntime.Store(false)
	res := tbVal(h.Send(context.Background(), "dev", "Continue on 5.3", SendOptions{Source: "web"}))(t, "expected precheck recovery across same-provider model switch, got err=%v")
	tbFailIf(t, res.SessionID != "rt_fresh" || res.Text != "Recovered after model switch", "unexpected result: %+v", res)
	calls := base.snapshotCalls()
	tbFailIf(t, len(calls) != 2, "expected 2 calls without wasted resume attempt, got %d", len(calls))
	tbFailIf(t, calls[1].SessionID != "" || calls[1].Model != "gpt-5.3-codex" || !strings.Contains(calls[1].Prompt, "Cross-harness handoff") || !strings.Contains(calls[1].Prompt, "Start task") || !strings.Contains(calls[1].Prompt, "Initial openai plan"), "expected single seeded call on gpt-5.3-codex, got %+v", calls[1])
	if sessNow, ok := h.store.Get("dev"); !ok || sessNow.ID != sess1.ID || sessNow.RuntimeSessionID != "rt_fresh" || h.store.ArchivedCount("dev") != 0 {
		t.Fatalf("expected session preserved without archiving, got ok=%v sess=%+v archived=%d", ok, sessNow, h.store.ArchivedCount("dev"))
	}
	msgs, _ := h.Messages("dev", 50)
	for _, m := range msgs {
		tbFailIf(t, strings.Contains(m.Text, "could not be resumed"), "unexpected resume failure notice in chat timeline: %+v", m)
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
				tbFailIf(t, opts.SessionID != "", "expected empty SessionID after task precheck, got %q", opts.SessionID)
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_task_2", Text: "task step 2 output"}, nil
			},
		}
		alphaH := &checkableHandoffFakeHarness{
			handoffFakeHarness: base,
			hasRuntimeSession:  func(_ config.BotConfig, sessionID string) bool { return hasRuntime.Load() },
		}
		h, store := newTaskTestHub(t, alphaH, nil)
		tk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Precheck Worker", Prompt: "run step 1", Harness: "alpha", Delivery: state.TaskDeliverySilent})
		tbMust(t, err)
		done1, err := h.WaitTask(ctx, tk.ID)
		tbFailIf(t, err != nil || done1.RuntimeSessionID != "rt_task_1", "turn 1 failed: %+v err=%v", done1, err)
		hasRuntime.Store(false)
		tbMust(t, tbDrop1(h.SendToTask(ctx, tk.ID, "run step 2")))
		done2, err := h.WaitTask(ctx, tk.ID)
		tbFailIf(t, err != nil || done2.Status != state.TaskStatusCompleted || done2.RuntimeSessionID != "rt_task_2", "turn 2 failed: %+v err=%v", done2, err)
		calls := base.snapshotCalls()
		tbFailIf(t, len(calls) != 2, "expected exactly 2 calls without wasted resume attempt, got %d", len(calls))
		tbFailIf(t, calls[1].SessionID != "" || !strings.Contains(calls[1].Prompt, "Continued on harness alpha") || !strings.Contains(calls[1].Prompt, "task step 1 output"), "expected seeded handoff prompt on turn 2, got:\n%s", calls[1].Prompt)
		bind, ok, err := store.GetHarnessBinding(state.HarnessBindingOwnerTask, tk.ID, "alpha")
		tbFailIf(t, err != nil || !ok || bind.RuntimeSessionID != "rt_task_2", "expected updated task binding rt_task_2, got ok=%v err=%v bind=%+v", ok, err, bind)
	})
	t.Run("same-model missing session fallback recovers", func(t *testing.T) {
		codexH := &handoffFakeHarness{
			kind: "codex",
			onRun: func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
				switch callIdx {
				case 0:
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_codex_stale", Model: "gpt-5.4", Text: "task step 1 codex"}, nil
				case 1:
					tbFailIf(t, opts.SessionID != "rt_codex_stale", "expected attempt 0 to try rt_codex_stale, got %q", opts.SessionID)
					return nil, errors.New("failed to resume: session not found (rt_codex_stale)")
				default:
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_codex_fresh", Model: opts.Bot.Model, Text: "task recovered codex"}, nil
				}
			},
		}
		h, store := newTaskTestHub(t, codexH, func(cfg *config.HubConfig) { cfg.Bots[0].Model = "gpt-5.4" })
		tk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Fallback Worker", Prompt: "step 1", Harness: "codex", Model: "gpt-5.4", Delivery: state.TaskDeliverySilent})
		tbMust(t, err)
		done1, err := h.WaitTask(ctx, tk.ID)
		tbFailIf(t, err != nil || done1.RuntimeSessionID != "rt_codex_stale", "turn 1 failed: %+v err=%v", done1, err)
		tbMust(t, tbDrop1(h.SendToTask(ctx, tk.ID, "step 2")))
		done2, err := h.WaitTask(ctx, tk.ID)
		tbFailIf(t, err != nil || done2.Status != state.TaskStatusCompleted || done2.RuntimeSessionID != "rt_codex_fresh", "turn 2 failed: %+v err=%v", done2, err)
		calls := codexH.snapshotCalls()
		tbFailIf(t, len(calls) != 3, "expected 3 calls, got %d", len(calls))
		tbFailIf(t, calls[2].SessionID != "" || !strings.Contains(calls[2].Prompt, "Continued on harness codex") || !strings.Contains(calls[2].Prompt, "task step 1 codex"), "expected seeded retry on attempt 1, got:\n%s", calls[2].Prompt)
		bind, ok, err := store.GetHarnessBinding(state.HarnessBindingOwnerTask, tk.ID, "codex")
		tbFailIf(t, err != nil || !ok || bind.RuntimeSessionID != "rt_codex_fresh", "expected updated task binding rt_codex_fresh, got ok=%v err=%v bind=%+v", ok, err, bind)
	})
	t.Run("remote brain skips local precheck", func(t *testing.T) {
		base := &handoffFakeHarness{kind: "alpha"}
		alphaH := &checkableHandoffFakeHarness{
			handoffFakeHarness: base,
			hasRuntimeSession:  func(_ config.BotConfig, sessionID string) bool { return false },
		}
		h, store := newTaskTestHub(t, alphaH, nil)
		bot, ok := h.GetBot("ops")
		tbFailNowIf(t, !ok, "missing ops bot")
		remoteTask := state.BotTask{ID: "tsk_remote_1", BotID: "ops", Kind: state.TaskKindWorker, DeviceID: "remote-peer-1", Harness: "alpha", RuntimeSessionID: "rt_remote_1"}
		tbMust(t, store.UpsertHarnessBinding(state.HarnessBinding{OwnerKind: state.HarnessBindingOwnerTask, OwnerID: remoteTask.ID, Harness: "alpha", RuntimeSessionID: "rt_remote_1", LastSyncedSeq: 1, UpdatedAt: time.Now().UTC().Format(state.FixedWidthUTCFormat)}))
		gotSid, _, _ := h.prepareTaskHarnessTurn(ctx, &remoteTask, bot, "follow up", "", nil)
		tbFailIf(t, gotSid != "rt_remote_1" || remoteTask.RuntimeSessionID != "rt_remote_1", "remote brain task must preserve remote runtime session, got sid=%q task=%+v", gotSid, remoteTask)
		bind, found, err := store.GetHarnessBinding(state.HarnessBindingOwnerTask, remoteTask.ID, "alpha")
		tbFailIf(t, err != nil || !found || bind.RuntimeSessionID != "rt_remote_1", "expected remote binding preserved, found=%v err=%v bind=%+v", found, err, bind)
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
	tbMust(t, tbDrop1(h.Send(context.Background(), "dev", "Turn 1", SendOptions{Source: "web"})))
	sess1, _ := h.store.Get("dev")
	res := tbVal(h.Send(context.Background(), "dev", "Turn 2 overflow", SendOptions{Source: "web"}))(t, "expected overflow retry to succeed, got %v")
	tbFailIf(t, res.SessionID != "rt_new_2", "unexpected SessionID after overflow: %q", res.SessionID)
	if sess2, _ := h.store.Get("dev"); sess2.ID == sess1.ID || h.store.ArchivedCount("dev") != 1 {
		t.Fatalf("expected context overflow to archive previous session, sess1=%s sess2=%s archived=%d", sess1.ID, sess2.ID, h.store.ArchivedCount("dev"))
	}
}

package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type fatalSessionHarness struct {
	mu                             sync.Mutex
	calls                          int
	prompts, sessIDs, flushPrompts []string
	failAll                        bool
}

func (f *fatalSessionHarness) Kind() string                             { return "fataltest" }
func (f *fatalSessionHarness) Label() string                            { return "FatalTest" }
func (f *fatalSessionHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *fatalSessionHarness) Close()                                   {}
func (f *fatalSessionHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if opts.Ephemeral {
		f.mu.Lock()
		f.flushPrompts = append(f.flushPrompts, opts.Prompt)
		f.mu.Unlock()
		return &harness.TurnResult{BotID: opts.Bot.ID, Text: "NOOP"}, nil
	}
	f.mu.Lock()
	f.calls++
	idx := f.calls
	f.prompts = append(f.prompts, opts.Prompt)
	f.sessIDs = append(f.sessIDs, opts.SessionID)
	failAll := f.failAll
	f.mu.Unlock()
	tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("Bash") })
	if idx == 1 {
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_ses_1", Text: "first ok"}, nil
	}
	if idx == 2 || failAll {
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: opts.SessionID, Text: "partial analysis before overflow"}, errors.New("API error: prompt is too long (context_length_exceeded)")
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_ses_2", Text: "recovered answer"}, nil
}
func TestFatalErrorAutoArchiveRetryAndRecall(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	fh, reg := &fatalSessionHarness{}, harness.NewRegistry()
	reg.Register(fh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "a", Name: "Bot A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "fataltest", PrivateSessions: true}, {ID: "b", Name: "Bot B", Workspace: filepath.Join(tmp, "workspaces", "b"), Harness: "fataltest"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	tbMustf(t, tbDrop1(h.Send(context.Background(), "a", "setup context", SendOptions{})), "turn 1 failed: %v")
	res, err := h.Send(context.Background(), "a", "continue task", SendOptions{})
	tbFailIf(t, err != nil, "expected transparent retry to succeed, got err=%v", err)
	tbFailIf(t, res.Text != "recovered answer" || res.SessionID != "rt_ses_2", "unexpected retry result: %+v", res)
	fh.mu.Lock()
	tbFailIf(t, fh.calls != 3 || fh.sessIDs[1] != "rt_ses_1" || fh.sessIDs[2] != "", "unexpected harness calls: calls=%d sessIDs=%v", fh.calls, fh.sessIDs)
	tbLazyF(t, !strings.Contains(fh.prompts[2], "Use recall_session if you need prior context") || !strings.Contains(fh.prompts[2], "status=error"), "expected breadcrumb in retried turn 1 prompt, got:\n%s", func() []any { return []any{fh.prompts[2]} })
	fh.mu.Unlock()
	msgs, err := h.Messages("a", 50)
	tbMust(t, err)
	userCount := 0
	for _, m := range msgs {
		tbIf(m.Role == "user", func() { userCount++ })
	}
	tbFailIf(t, userCount != 2, "expected 2 user messages in timeline, got %d", userCount)
	if _, err := h.ListSessions("b", state.SessionListOptions{BotID: "a"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden listing private bot a from b, got %v", err)
	}
	if _, err := h.RecallSession("b", state.RecallOptions{BotID: "a", SessionID: "previous"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden recalling private bot a from b, got %v", err)
	}
	globalForB := tbVal(h.ListSessions("b", state.SessionListOptions{BotID: "*"}))(t)
	for _, s := range globalForB {
		tbFailIf(t, s.BotID == "a", "private bot a leaked into global search for b: %+v", s)
	}
	prevRecall := tbVal(h.RecallSession("a", state.RecallOptions{SessionID: "previous"}))(t, "self recall previous failed: %v")
	tbFailIf(t, prevRecall.Session.Status != "error" || !strings.Contains(prevRecall.Session.LastError, "context_length_exceeded"), "unexpected archived error session metadata: %+v", prevRecall.Session)
	hasPartial := false
	for _, m := range prevRecall.Messages {
		tbIf(strings.Contains(m.Text, "partial analysis before overflow"), func() { hasPartial = true })
	}
	tbLazyF(t, !hasPartial, "expected partial text saved in archived error session: %+v", func() []any { return []any{prevRecall.Messages} })
}

type slowRotateHarness struct {
	started, release chan struct{}
	calls            atomic.Int32
	prompts          []string
	mu               sync.Mutex
}

func (s *slowRotateHarness) Kind() string                             { return "slowrot" }
func (s *slowRotateHarness) Label() string                            { return "SlowRot" }
func (s *slowRotateHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (s *slowRotateHarness) Close()                                   {}
func (s *slowRotateHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	n := s.calls.Add(1)
	s.mu.Lock()
	s.prompts = append(s.prompts, opts.Prompt)
	s.mu.Unlock()
	if n == 1 && s.started != nil {
		close(s.started)
		select {
		case <-s.release:
		case <-ctx.Done():
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_1"}, ctx.Err()
		}
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_" + opts.Bot.ID, Text: "done"}, nil
}
func TestDeferredRotateAndMidFlightResetIsolation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	sh, reg := &slowRotateHarness{started: make(chan struct{}), release: make(chan struct{})}, harness.NewRegistry()
	reg.Register(sh)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "slowrot"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	done := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "a", "turn one", SendOptions{})
		done <- err
	}()
	<-sh.started
	rot, err := h.RotateSession("a", "context got noisy; resume auth refactor", true)
	tbFailIf(t, err != nil || !rot.Deferred, "expected deferred rotate while busy, got %+v err=%v", rot, err)
	close(sh.release)
	tbMustf(t, <-done, "turn 1 failed: %v")
	if _, ok := store.Get("a"); ok {
		t.Fatal("expected active session to be archived right after deferred rotate turn finished")
	}
	tbMustf(t, tbDrop1(h.Send(context.Background(), "a", "turn two", SendOptions{})), "turn 2 failed: %v")
	sh.mu.Lock()
	p2 := sh.prompts[1]
	sh.mu.Unlock()
	tbFailIf(t, !strings.Contains(p2, "resume auth refactor"), "expected handoff note in new session turn 1 prompt, got:\n%s", p2)
}

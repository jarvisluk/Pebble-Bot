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
	"time"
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

func TestPostRotationRecallTracking(t *testing.T) {
	t.Parallel()
	newFixture := func(t *testing.T) (*Hub, *state.Store, state.SessionRecord, state.SessionRecord, state.ChatMessage) {
		t.Helper()
		tmp := t.TempDir()
		store, err := state.NewStore(filepath.Join(tmp, "pebble.db"))
		tbMust(t, err)
		t.Cleanup(func() { _ = store.Close() })
		reg := harness.NewRegistry()
		cfg := &config.HubConfig{
			ProjectRoot: tmp,
			SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
			StateFile:   filepath.Join(tmp, "pebble.db"),
			Bots:        []config.BotConfig{{ID: "a", Name: "Bot A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "stub"}},
		}
		h := New(cfg, store, nil, reg)
		t.Cleanup(h.Close)

		oldSess, err := store.EnsureActiveSession("a", "stub", "m1")
		tbMust(t, err)
		_, err = store.AppendMessage(state.ChatMessage{BotID: "a", SessionID: oldSess.ID, Turn: 1, Role: "user", From: "user", Text: "archived alpha needle"})
		tbMust(t, err)
		archived, existed, err := store.ArchiveActive("a", "reset", "", "")
		tbFailIf(t, err != nil || !existed, "ArchiveActive: existed=%v err=%v", existed, err)

		active, err := store.EnsureActiveSession("a", "stub", "m1")
		tbMust(t, err)
		tbMust(t, tbDrop1(store.RecordTurnDetail(active.ID, state.TurnRecordUpdate{RuntimeSessionID: "rt_active_1", IncrementTurn: true})))
		active, _ = store.Get("a")
		activeMsg, err := store.AppendMessage(state.ChatMessage{BotID: "a", SessionID: active.ID, Turn: 1, Role: "user", From: "user", Text: "current beta needle"})
		tbMust(t, err)

		tbMust(t, tbDrop1(store.InsertContextRotation(state.ContextRotationRecord{
			ID:           state.NewContextRotationID(),
			BotID:        "a",
			OldSessionID: archived.ID,
			NewSessionID: active.ID,
			Harness:      "stub",
			Model:        "m1",
			Reason:       "cache_expired",
			CreatedAt:    time.Now().UTC().Format(time.RFC3339Nano),
		})))
		return h, store, archived, active, activeMsg
	}

	recalledCount := func(t *testing.T, store *state.Store) int {
		t.Helper()
		stats, err := store.GetContextStats("a", 7, 10)
		tbMust(t, err)
		return stats.PostRotationRecallCount
	}

	t.Run("active session recalls and searches do not mark recalled", func(t *testing.T) {
		t.Parallel()
		h, store, _, active, activeMsg := newFixture(t)
		for _, sid := range []string{"active", "current", "ACTIVE", active.ID, active.RuntimeSessionID} {
			tbVal(h.RecallSession("a", state.RecallOptions{BotID: "a", SessionID: sid, Tail: 5}))(t, "RecallSession("+sid+"): %v")
			tbFailIf(t, recalledCount(t, store) != 0, "expected RecallSession(%q) not to mark recalled", sid)
		}
		tbVal(h.RecallSession("a", state.RecallOptions{BotID: "a", MessageID: activeMsg.ID}))(t, "RecallSession(active MessageID): %v")
		tbFailIf(t, recalledCount(t, store) != 0, "expected RecallSession(active MessageID) not to mark recalled")

		for _, sid := range []string{"active", "current", "ACTIVE", active.ID, active.RuntimeSessionID} {
			tbVal(h.SearchHistory("a", state.HistorySearchOptions{Query: "needle", SessionID: sid, Limit: 5}))(t, "SearchHistory("+sid+"): %v")
			tbFailIf(t, recalledCount(t, store) != 0, "expected SearchHistory(%q) not to mark recalled", sid)
		}
	})

	t.Run("SkipRecallTrack suppresses marking", func(t *testing.T) {
		t.Parallel()
		h, store, archived, _, _ := newFixture(t)
		tbVal(h.RecallSession("a", state.RecallOptions{BotID: "a", SessionID: "previous", Tail: 5, SkipRecallTrack: true}))(t)
		tbVal(h.RecallSession("a", state.RecallOptions{BotID: "a", SessionID: archived.ID, Tail: 5, SkipRecallTrack: true}))(t)
		tbVal(h.SearchHistory("a", state.HistorySearchOptions{Query: "archived", Limit: 5, SkipRecallTrack: true}))(t)
		tbFailIf(t, recalledCount(t, store) != 0, "expected SkipRecallTrack not to mark recalled")
	})

	t.Run("previous recall marks recalled", func(t *testing.T) {
		t.Parallel()
		h, store, _, _, _ := newFixture(t)
		tbVal(h.RecallSession("a", state.RecallOptions{SessionID: "previous", Tail: 5}))(t)
		tbFailIf(t, recalledCount(t, store) != 1, "expected recalling previous to mark recalled=1, got %d", recalledCount(t, store))
	})

	t.Run("unscoped history search marks recalled", func(t *testing.T) {
		t.Parallel()
		h, store, _, _, _ := newFixture(t)
		tbVal(h.SearchHistory("a", state.HistorySearchOptions{Query: "archived", Limit: 5}))(t)
		tbFailIf(t, recalledCount(t, store) != 1, "expected unscoped SearchHistory to mark recalled=1, got %d", recalledCount(t, store))
	})

	t.Run("archived session history search marks recalled", func(t *testing.T) {
		t.Parallel()
		h, store, archived, _, _ := newFixture(t)
		tbVal(h.SearchHistory("a", state.HistorySearchOptions{Query: "archived", SessionID: archived.ID, Limit: 5}))(t)
		tbFailIf(t, recalledCount(t, store) != 1, "expected archived SearchHistory to mark recalled=1, got %d", recalledCount(t, store))
	})
}

func TestNewSlashCommandAndManualRotationDivider(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "pebble.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "pebble.db"),
		Bots:        []config.BotConfig{{ID: "a", Name: "Bot A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "stub"}},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(h.Close)

	cmds, err := h.ListBotCommands(context.Background(), "a")
	tbMust(t, err)
	foundNew := false
	for _, c := range cmds {
		if c.Name == "new" && c.Source == "hub" {
			foundNew = true
			break
		}
	}
	tbFailIf(t, !foundNew, "expected hub builtin /new in ListBotCommands, got %+v", cmds)

	sess, err := store.EnsureActiveSession("a", "stub", "m1")
	tbMust(t, err)
	tbMust(t, tbDrop1(store.RecordTurnDetail(sess.ID, state.TurnRecordUpdate{
		RuntimeSessionID: "rt_1",
		ContextTokens:    120_000,
		IncrementTurn:    true,
	})))

	res, err := h.HandleInput(context.Background(), "a", "/new", SendOptions{})
	tbMustf(t, err, "/new failed: %v")
	tbFailIf(t, res == nil || !strings.Contains(res.Text, sess.ID), "unexpected /new result: %+v", res)

	msgs, err := h.Messages("a", 10)
	tbMust(t, err)
	var rotMsg *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "context_rotation" {
			rotMsg = &msgs[i]
		}
	}
	tbFailIf(t, rotMsg == nil, "expected persisted context_rotation message after /new, got %+v", msgs)
	tbFailIf(t, rotMsg.From != "system" || rotMsg.Rotation == nil, "expected system rotation payload, got %+v", rotMsg)
	tbFailIf(t, rotMsg.Rotation.Reason != "manual" || rotMsg.Rotation.PrevContextTokens != 120_000 || rotMsg.Rotation.OldSessionID != sess.ID, "unexpected manual rotation record: %+v", rotMsg.Rotation)
	tbFailIf(t, rotMsg.Rotation.CompletedAt != "", "manual rotation must leave completedAt empty so aggregate savings stats stay unskewed, got %+v", rotMsg.Rotation)

	stats, err := store.GetContextStats("a", 7, 10)
	tbMust(t, err)
	tbFailIf(t, stats.CompletedRotationCount != 0 || stats.NegativeSavingsCount != 0, "manual rotation must not skew completed/negative savings stats: %+v", stats)
}

type cmdFilterStubHarness struct {
	cmds []harness.SlashCommand
}

func (c *cmdFilterStubHarness) Kind() string                             { return "cmdfilterstub" }
func (c *cmdFilterStubHarness) Label() string                            { return "CmdFilterStub" }
func (c *cmdFilterStubHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (c *cmdFilterStubHarness) Close()                                   {}
func (c *cmdFilterStubHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_cmd_1", Text: "ok"}, nil
}
func (c *cmdFilterStubHarness) ListCommands(_ context.Context, _ config.BotConfig) ([]harness.SlashCommand, error) {
	return c.cmds, nil
}

func TestListBotCommandsFiltersConflictsAndStatusShowsEffectiveModel(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "pebble.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(&cmdFilterStubHarness{
		cmds: []harness.SlashCommand{
			{Name: "clear", Description: "Clear engine session", Source: "harness"},
			{Name: "model", Description: "Switch engine model", Source: "harness"},
			{Name: "memory", Description: "Engine memory", Source: "harness"},
			{Name: "schedule", Description: "Engine schedule", Source: "harness"},
			{Name: "session", Description: "Engine session", Source: "harness"},
			{Name: "review", Description: "Code review", Source: "harness"},
			{Name: "memory", Description: "User memory skill", Source: "skill"},
			{Name: "deploy", Description: "Deploy workflow", Source: "workflow"},
		},
	})
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "pebble.db"),
		DefaultHarness: "cmdfilterstub",
		DefaultModels:  map[string]string{"cmdfilterstub": "claude-sonnet-4-6"},
		Bots:           []config.BotConfig{{ID: "a", Name: "Bot A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "cmdfilterstub"}},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(h.Close)

	cmds, err := h.ListBotCommands(context.Background(), "a")
	tbMust(t, err)
	byKey := make(map[string]harness.SlashCommand, len(cmds))
	for _, c := range cmds {
		byKey[c.Source+":"+c.Name] = c
	}
	tbFailIf(t, byKey["hub:new"].Name == "", "expected hub:new in slash menu")
	tbFailIf(t, byKey["hub:reset"].Name == "", "expected hub:reset in slash menu")
	tbFailIf(t, byKey["hub:compact"].Name == "", "expected hub:compact in slash menu")
	tbFailIf(t, byKey["hub:clear"].Name != "", "did not expect hub:clear in slash menu")
	tbFailIf(t, byKey["harness:clear"].Name != "", "expected harness:clear to be filtered")
	tbFailIf(t, byKey["harness:model"].Name != "", "expected harness:model to be filtered")
	tbFailIf(t, byKey["harness:memory"].Name != "", "expected harness:memory to be filtered")
	tbFailIf(t, byKey["harness:schedule"].Name != "", "expected harness:schedule to be filtered")
	tbFailIf(t, byKey["harness:session"].Name != "", "expected harness:session to be filtered")
	tbFailIf(t, byKey["harness:review"].Name == "", "expected non-conflicting harness:review to remain")
	tbFailIf(t, byKey["skill:memory"].Name == "", "expected user skill:memory to never be filtered")
	tbFailIf(t, byKey["workflow:deploy"].Name == "", "expected user workflow:deploy to remain")

	// /status should show real effective engine and model, never "(opencode default)".
	statusRes, err := h.HandleInput(context.Background(), "a", "/status", SendOptions{})
	tbMust(t, err)
	tbFailIf(t, statusRes == nil || strings.Contains(statusRes.Text, "opencode default"), "stale default model leaked into /status: %+v", statusRes)
	tbFailIf(t, !strings.Contains(statusRes.Text, "Engine: cmdfilterstub"), "expected Engine line in /status: %s", statusRes.Text)
	tbFailIf(t, !strings.Contains(statusRes.Text, "Model: claude-sonnet-4-6"), "expected real effective model in /status: %s", statusRes.Text)

	// /clear remains backward-compatible when typed directly even though hidden from suggestions.
	clearRes, err := h.HandleInput(context.Background(), "a", "/clear", SendOptions{})
	tbMust(t, err)
	tbFailIf(t, clearRes == nil || clearRes.Text == "", "expected direct /clear compatibility to keep working")
}

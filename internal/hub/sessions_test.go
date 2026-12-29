package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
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

func TestParseNewSessionCmd(t *testing.T) {
	t.Parallel()
	cases := []struct {
		input   string
		body    string
		hasBody bool
		ok      bool
	}{
		{input: "/new", body: "", hasBody: false, ok: true},
		{input: "/NEW", body: "", hasBody: false, ok: true},
		{input: "/new   ", body: "", hasBody: false, ok: true},
		{input: "  /New\t\n ", body: "", hasBody: false, ok: true},
		{input: "/new hello", body: "hello", hasBody: true, ok: true},
		{input: "/NEW   hello world", body: "hello world", hasBody: true, ok: true},
		{input: "/new\nline1\nline2", body: "line1\nline2", hasBody: true, ok: true},
		{input: "/new\u3000hello", body: "hello", hasBody: true, ok: true},
		{input: "/news foo", body: "", hasBody: false, ok: false},
		{input: "/new_session", body: "", hasBody: false, ok: false},
		{input: "hello /new", body: "", hasBody: false, ok: false},
	}
	for _, tc := range cases {
		body, hasBody, ok := parseNewSessionCmd(tc.input)
		if body != tc.body || hasBody != tc.hasBody || ok != tc.ok {
			t.Errorf("parseNewSessionCmd(%q) = (%q, %v, %v), want (%q, %v, %v)", tc.input, body, hasBody, ok, tc.body, tc.hasBody, tc.ok)
		}
	}
}

type slashNewTestHarness struct {
	kind          string
	supportsSteer bool
	mu            sync.Mutex
	calls         int
	prompts       []string
	sessIDs       []string
	steered       []string
	blockTurn     int
	startedCh     chan struct{}
	releaseCh     chan struct{}
}

func (s *slashNewTestHarness) Kind() string                             { return s.kind }
func (s *slashNewTestHarness) Label() string                            { return s.kind }
func (s *slashNewTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (s *slashNewTestHarness) Close()                                   {}
func (s *slashNewTestHarness) SupportsSteer() bool                      { return s.supportsSteer }
func (s *slashNewTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	s.mu.Lock()
	s.calls++
	idx := s.calls
	s.prompts = append(s.prompts, opts.Prompt)
	s.sessIDs = append(s.sessIDs, opts.SessionID)
	blockThis := s.blockTurn == idx && s.releaseCh != nil
	startedCh := s.startedCh
	releaseCh := s.releaseCh
	s.mu.Unlock()

	if blockThis {
		if startedCh != nil {
			select {
			case startedCh <- struct{}{}:
			default:
			}
		}
	waitLoop:
		for {
			select {
			case req, ok := <-opts.SteerCh:
				if !ok {
					opts.SteerCh = nil
					continue
				}
				s.mu.Lock()
				s.steered = append(s.steered, req.Prompt)
				s.mu.Unlock()
				if req.ResultCh != nil {
					req.ResultCh <- nil
				}
			case <-releaseCh:
				break waitLoop
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: fmt.Sprintf("rt_slashnew_%d", idx),
		Text:      fmt.Sprintf("reply-%d", idx),
		Usage:     harness.Usage{InputTokens: 1500, OutputTokens: 100},
	}, nil
}

func newSlashNewTestHub(t *testing.T, th *slashNewTestHarness) (*Hub, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "pebble.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot:            tmp,
		SharedDir:              filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:              filepath.Join(tmp, "pebble.db"),
		DefaultHarness:         th.Kind(),
		DefaultRunningSendMode: config.RunningSendModeSteer,
		Bots: []config.BotConfig{{
			ID:        "a",
			Name:      "Bot A",
			Workspace: filepath.Join(tmp, "workspaces", "a"),
			Harness:   th.Kind(),
		}},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(h.Close)
	return h, store
}

func assertStrictMSOrdering(t *testing.T, earlier, later state.ChatMessage, label string) {
	t.Helper()
	t1, ok1 := parseTimestamp(earlier.CreatedAt)
	t2, ok2 := parseTimestamp(later.CreatedAt)
	tbFailIf(t, !ok1 || !ok2, "%s: invalid timestamps earlier=%q later=%q", label, earlier.CreatedAt, later.CreatedAt)
	tbFailIf(t, !(earlier.CreatedAt < later.CreatedAt), "%s: expected %q < %q", label, earlier.CreatedAt, later.CreatedAt)
	tbFailIf(t, t2.Sub(t1) < time.Millisecond, "%s: expected >=1ms gap between divider (%q) and user (%q), got %v", label, earlier.CreatedAt, later.CreatedAt, t2.Sub(t1))
}

func TestSlashNewWithBodyRotatesAndInsertsDividerBeforeUserMsg(t *testing.T) {
	t.Parallel()
	for _, asyncMode := range []bool{false, true} {
		name := "sync"
		if asyncMode {
			name = "async"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			th := &slashNewTestHarness{kind: "slashnew_" + name}
			h, store := newSlashNewTestHub(t, th)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			// Turn 1 establishes an active session.
			_, err := h.HandleInput(ctx, "a", "initial topic", SendOptions{Source: "web"})
			tbMust(t, err)
			oldSess, ok := store.Get("a")
			tbFailIf(t, !ok, "expected active session after turn 1")

			// Turn 2 via `/new <body multiline>` must rotate, insert divider before user msg, strip `/new`, and backfill NewSessionID.
			rawInput := "/NEW  fresh topic\nsecond line"
			if asyncMode {
				_, receipt, accepted, err := h.HandleInputAsyncWithReceipt("a", rawInput, SendOptions{Source: "web"})
				tbMust(t, err)
				tbFailIf(t, !accepted || receipt.AppliedMode != AppliedDeliveryStarted, "unexpected async receipt: accepted=%v receipt=%+v", accepted, receipt)
				waitForCondition(t, 5*time.Second, func() bool {
					th.mu.Lock()
					done := th.calls >= 2
					th.mu.Unlock()
					if !done {
						return false
					}
					st, _ := h.Status("a")
					return len(st) == 1 && !st[0].Busy
				}, "async /new turn completed")
			} else {
				res, err := h.HandleInput(ctx, "a", rawInput, SendOptions{Source: "web"})
				tbMust(t, err)
				tbFailIf(t, res == nil || res.Text != "reply-2", "unexpected sync reply: %+v", res)
			}

			// Verify old session archived and new session active.
			archived, ok := store.GetSessionByID(oldSess.ID)
			tbFailIf(t, !ok || archived.Status != "reset", "expected old session archived with status=reset, got ok=%v %+v", ok, archived)
			newSess, ok := store.Get("a")
			tbFailIf(t, !ok || newSess.ID == oldSess.ID, "expected new active session distinct from %q, got %+v", oldSess.ID, newSess)

			// Verify prompt was stripped of `/new ` and harness started a fresh runtime session.
			th.mu.Lock()
			tbFailIf(t, len(th.prompts) != 2, "expected 2 harness calls, got %d", len(th.prompts))
			tbFailIf(t, th.sessIDs[1] != "", "expected empty runtime sessionId on rotated turn, got %q", th.sessIDs[1])
			tbFailIf(t, strings.HasPrefix(strings.ToLower(strings.TrimSpace(th.prompts[1])), "/new"), "prompt still contained /new prefix: %q", th.prompts[1])
			tbFailIf(t, !strings.Contains(th.prompts[1], "fresh topic\nsecond line"), "expected stripped multiline body in prompt, got %q", th.prompts[1])
			th.mu.Unlock()

			// Verify strict message ordering and BackfillOnTurn metadata on divider.
			msgs, err := h.Messages("a", 50)
			tbMust(t, err)
			tbFailIf(t, len(msgs) != 5, "expected 5 messages (old_u, old_a, divider, new_u, new_a), got %d: %+v", len(msgs), msgs)
			roles := []string{msgs[0].Role, msgs[1].Role, msgs[2].Role, msgs[3].Role, msgs[4].Role}
			wantRoles := []string{"user", "assistant", "context_rotation", "user", "assistant"}
			for i := range wantRoles {
				tbFailIf(t, roles[i] != wantRoles[i], "msg[%d].Role = %q, want %q (all roles=%v)", i, roles[i], wantRoles[i], roles)
			}
			dividerMsg, newUserMsg := msgs[2], msgs[3]
			tbFailIf(t, newUserMsg.Text != "fresh topic\nsecond line", "expected persisted user text stripped of /new, got %q", newUserMsg.Text)
			tbFailIf(t, newUserMsg.SessionID != newSess.ID, "new user msg sessionId=%q, want %q", newUserMsg.SessionID, newSess.ID)
			assertStrictMSOrdering(t, dividerMsg, newUserMsg, name+" divider<new_user")
			tbFailIf(t, dividerMsg.Rotation == nil || dividerMsg.Rotation.Reason != "manual", "expected manual rotation payload, got %+v", dividerMsg.Rotation)
			tbFailIf(t, dividerMsg.Rotation.OldSessionID != oldSess.ID, "divider OldSessionID=%q, want %q", dividerMsg.Rotation.OldSessionID, oldSess.ID)
			tbFailIf(t, dividerMsg.Rotation.NewSessionID != newSess.ID, "expected BackfillOnTurn to populate NewSessionID=%q, got %+v", newSess.ID, dividerMsg.Rotation)
			tbFailIf(t, dividerMsg.Rotation.ActualFirstTurnContextTokens <= 0, "expected BackfillOnTurn to populate ActualFirstTurnContextTokens, got %+v", dividerMsg.Rotation)
		})
	}
}

func TestSlashNewWithBodyWhileBusyDefersRotationUntilDequeue(t *testing.T) {
	t.Parallel()
	startedCh := make(chan struct{}, 1)
	releaseCh := make(chan struct{})
	th := &slashNewTestHarness{
		kind:          "slashnewbusy",
		supportsSteer: true,
		blockTurn:     1,
		startedCh:     startedCh,
		releaseCh:     releaseCh,
	}
	h, store := newSlashNewTestHub(t, th)

	// Start turn 1 and block inside harness.
	_, r1, accepted1, err := h.HandleInputAsyncWithReceipt("a", "old turn work", SendOptions{Source: "web"})
	tbMust(t, err)
	tbFailIf(t, !accepted1 || r1.AppliedMode != AppliedDeliveryStarted, "unexpected r1: %+v", r1)
	select {
	case <-startedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn 1 to start")
	}
	oldSess, ok := store.Get("a")
	tbFailIf(t, !ok, "expected active session while turn 1 is in-flight")

	// Send `/new <msg>` while busy (even with explicit DeliveryModeSteer) -> must NOT steer, must queue.
	_, r2, accepted2, err := h.HandleInputAsyncWithReceipt("a", "/new fresh queued prompt", SendOptions{Source: "web", DeliveryMode: DeliveryModeSteer})
	tbMust(t, err)
	tbFailIf(t, !accepted2 || r2.AppliedMode != AppliedDeliveryQueued, "expected /new <msg> while busy to be queued (no steer), got accepted=%v receipt=%+v", accepted2, r2)

	// Verify persisted delivery preserves RotateBeforeTurn=true for restart durability.
	pending, err := store.ListPendingDeliveries(state.DeliveryTargetBot, "a", 10)
	tbMust(t, err)
	tbFailIf(t, len(pending) != 1, "expected 1 persisted delivery, got %d", len(pending))
	decoded := decodeBotQueuePayload(pending[0].PayloadJSON)
	tbFailIf(t, !decoded.RotateBeforeTurn || decoded.Prompt != "fresh queued prompt", "unexpected persisted payload: %+v", decoded)

	// While turn 1 is still running, old session must still be active and no divider should exist yet.
	curSess, ok := store.Get("a")
	tbFailIf(t, !ok || curSess.ID != oldSess.ID, "session rotated prematurely while busy: cur=%+v old=%+v", curSess, oldSess)
	midMsgs, err := h.Messages("a", 20)
	tbMust(t, err)
	for _, m := range midMsgs {
		tbFailIf(t, m.Role == "context_rotation", "divider appeared prematurely before turn 1 finished: %+v", midMsgs)
	}

	// Release turn 1 and wait for turn 2 to complete.
	close(releaseCh)
	waitForCondition(t, 5*time.Second, func() bool {
		th.mu.Lock()
		done := th.calls >= 2
		th.mu.Unlock()
		if !done {
			return false
		}
		st, _ := h.Status("a")
		return len(st) == 1 && !st[0].Busy && st[0].Queued == 0
	}, "turn 2 after deferred /new rotation finished")

	// Verify zero steers happened.
	th.mu.Lock()
	tbFailIf(t, len(th.steered) != 0, "expected /new <msg> not to steer into old turn, got steered=%v", th.steered)
	tbFailIf(t, th.sessIDs[1] != "", "expected fresh runtime session for turn 2, got %q", th.sessIDs[1])
	th.mu.Unlock()

	newSess, ok := store.Get("a")
	tbFailIf(t, !ok || newSess.ID == oldSess.ID, "expected new active session after dequeue rotation, got %+v", newSess)

	// Verify strict timeline order: old_user -> old_assistant -> context_rotation -> new_user -> new_assistant.
	msgs, err := h.Messages("a", 50)
	tbMust(t, err)
	tbFailIf(t, len(msgs) != 5, "expected 5 messages, got %d: %+v", len(msgs), msgs)
	wantRoles := []string{"user", "assistant", "context_rotation", "user", "assistant"}
	for i, want := range wantRoles {
		tbFailIf(t, msgs[i].Role != want, "msg[%d].Role = %q, want %q (msgs=%+v)", i, msgs[i].Role, want, msgs)
	}
	tbFailIf(t, msgs[0].Text != "old turn work" || msgs[1].Text != "reply-1" || msgs[3].Text != "fresh queued prompt" || msgs[4].Text != "reply-2", "unexpected message texts: %+v", msgs)
	tbFailIf(t, msgs[0].SessionID != oldSess.ID || msgs[1].SessionID != oldSess.ID, "old messages should belong to %q", oldSess.ID)
	tbFailIf(t, msgs[3].SessionID != newSess.ID || msgs[4].SessionID != newSess.ID, "new messages should belong to %q", newSess.ID)
	assertStrictMSOrdering(t, msgs[2], msgs[3], "busy deferred divider<new_user")
	tbFailIf(t, msgs[2].Rotation == nil || msgs[2].Rotation.OldSessionID != oldSess.ID || msgs[2].Rotation.NewSessionID != newSess.ID, "unexpected rotation metadata: %+v", msgs[2].Rotation)
}

func TestSlashNewConsecutiveAndIdempotentClientMsgID(t *testing.T) {
	t.Parallel()
	th := &slashNewTestHarness{kind: "slashnewidem"}
	h, store := newSlashNewTestHub(t, th)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Seed initial session.
	_, err := h.HandleInput(ctx, "a", "seed turn", SendOptions{Source: "web"})
	tbMust(t, err)

	// 1. Consecutive `/new msg1` + `/new msg2` -> 2 dividers.
	_, err = h.HandleInput(ctx, "a", "/new msg1", SendOptions{Source: "web"})
	tbMust(t, err)
	_, err = h.HandleInput(ctx, "a", "/new msg2", SendOptions{Source: "web"})
	tbMust(t, err)

	countDividers := func() int {
		msgs, gErr := h.Messages("a", 100)
		tbMust(t, gErr)
		n := 0
		for i, m := range msgs {
			if m.Role == "context_rotation" {
				n++
				if i+1 < len(msgs) && msgs[i+1].Role == "user" {
					assertStrictMSOrdering(t, m, msgs[i+1], fmt.Sprintf("divider[%d]<user", n))
				}
			}
		}
		return n
	}
	tbFailIf(t, countDividers() != 2, "expected 2 dividers after consecutive /new msg1 + /new msg2, got %d", countDividers())

	// 2. Bare `/new` followed by `/new msg3` -> only 1 additional divider (total 3, not 4).
	_, err = h.HandleInput(ctx, "a", "/new", SendOptions{Source: "web"})
	tbMust(t, err)
	tbFailIf(t, countDividers() != 3, "expected 3 dividers after bare /new, got %d", countDividers())
	// Advance past the bare /new divider's millisecond before sending a separate /new msg3.
	if msgs, gErr := h.Messages("a", 100); gErr == nil && len(msgs) > 0 {
		if lastTS, ok := parseTimestamp(msgs[len(msgs)-1].CreatedAt); ok {
			for !time.Now().After(lastTS.Add(time.Millisecond)) {
				runtime.Gosched()
			}
		}
	}
	_, err = h.HandleInput(ctx, "a", "/new msg3", SendOptions{Source: "web"})
	tbMust(t, err)
	tbFailIf(t, countDividers() != 3, "expected still 3 dividers after bare /new + /new msg3, got %d", countDividers())

	// 3. Duplicate ClientMsgID on `/new msg4` must NOT rotate or add a duplicate divider.
	_, err = h.HandleInput(ctx, "a", "/new msg4", SendOptions{Source: "web", ClientMsgID: "cid-new-4"})
	tbMust(t, err)
	tbFailIf(t, countDividers() != 4, "expected 4 dividers after /new msg4, got %d", countDividers())
	sessAfter4, ok := store.Get("a")
	tbFailIf(t, !ok, "expected active session after /new msg4")

	// Repeat via HandleInput (sync) with same ClientMsgID.
	_, err = h.HandleInput(ctx, "a", "/new msg4", SendOptions{Source: "web", ClientMsgID: "cid-new-4"})
	tbMust(t, err)
	// Repeat via HandleInputAsyncWithReceipt (async) with same ClientMsgID.
	_, dupReceipt, accepted, err := h.HandleInputAsyncWithReceipt("a", "/new msg4", SendOptions{Source: "web", ClientMsgID: "cid-new-4"})
	tbMust(t, err)
	tbFailIf(t, !accepted || !dupReceipt.Deduplicated, "expected deduplicated receipt, got accepted=%v receipt=%+v", accepted, dupReceipt)

	tbFailIf(t, countDividers() != 4, "duplicate clientMsgId must not create extra divider, got %d", countDividers())
	sessAfterDup, ok := store.Get("a")
	tbFailIf(t, !ok || sessAfterDup.ID != sessAfter4.ID, "duplicate clientMsgId must not rotate session: before=%q after=%q", sessAfter4.ID, sessAfterDup.ID)
}

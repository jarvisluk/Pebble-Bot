package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeHarness struct {
	delay                        time.Duration
	activeByBot                  sync.Map
	overlapFound                 atomic.Bool
	maxConcurrent, currentGlobal atomic.Int32
	overlapDone                  chan struct{}
	overlapOnce                  sync.Once
}

func (f *fakeHarness) Kind() string                             { return "fake" }
func (f *fakeHarness) Label() string                            { return "Fake" }
func (f *fakeHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *fakeHarness) Close()                                   {}
func (f *fakeHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if _, loaded := f.activeByBot.LoadOrStore(opts.Bot.ID, true); loaded {
		f.overlapFound.Store(true)
	}
	defer f.activeByBot.Delete(opts.Bot.ID)
	cur := f.currentGlobal.Add(1)
	for {
		if prev := f.maxConcurrent.Load(); cur <= prev || f.maxConcurrent.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer f.currentGlobal.Add(-1)
	if f.overlapDone != nil {
		if cur >= 2 {
			f.overlapOnce.Do(func() { close(f.overlapDone) })
		} else {
			select {
			case <-f.overlapDone:
			case <-time.After(2 * time.Second):
			}
		}
	}
	time.Sleep(f.delay)
	sid := opts.SessionID
	tbIf(sid == "", func() { sid = "ses_" + opts.Bot.ID })
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Text: "echo:" + opts.Prompt, DurationMs: f.delay.Milliseconds(), Usage: harness.Usage{CostUSD: 0.01}}, nil
}
func TestHubSerializationConcurrencyCollabAndCreate(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbFailIf(t, err != nil, "new store: %v", err)
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbFailIf(t, err != nil, "new message store: %v", err)
	fake, reg := &fakeHarness{delay: 10 * time.Millisecond, overlapDone: make(chan struct{})}, harness.NewRegistry()
	reg.Register(fake)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "a", Name: "Bot A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "fake"}, {ID: "b", Name: "Bot B", Workspace: filepath.Join(tmp, "workspaces", "b"), Harness: "fake"}}}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		if _, err := h.Send(context.Background(), "a", "turn1", SendOptions{}); err != nil {
			t.Errorf("a turn1: %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		if _, err := h.Send(context.Background(), "a", "turn2", SendOptions{}); err != nil {
			t.Errorf("a turn2: %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		if _, err := h.Send(context.Background(), "b", "turn1", SendOptions{}); err != nil {
			t.Errorf("b turn1: %v", err)
		}
	}()
	wg.Wait()
	tbFailIf(t, fake.overlapFound.Load(), "same bot executed concurrently; expected strict per-bot serialization")
	tbLazyF(t, fake.maxConcurrent.Load() < 2, "expected different bots to run concurrently, maxConcurrent=%d", func() []any { return []any{fake.maxConcurrent.Load()} })
	recA, ok := store.Get("a")
	tbFailIf(t, !ok || recA.SessionID != "ses_a" || recA.TurnCount != 2, "unexpected session record for a: %+v (ok=%v)", recA, ok)
	askRes, err := h.MessageBot(context.Background(), "a", "b", "please summarize", 0)
	tbFailIf(t, err != nil, "MessageBot failed: %v", err)
	tbFailIf(t, askRes.SessionID != "ses_b", "expected forwarded turn to use ses_b, got %q", askRes.SessionID)
	msgsA, _ := h.Messages("a", 50)
	hasOut := false
	for _, m := range msgsA {
		tbIf(m.Role == "bot_out" && m.To == "bot:b", func() { hasOut = true })
	}
	tbFailIf(t, !hasOut, "expected bot_out message in sender timeline")
	if _, err := h.MessageBot(context.Background(), "a", "b", "loop", MaxBotHopDepth); err == nil || !strings.Contains(err.Error(), "hop limit") {
		t.Fatalf("expected hop limit error, got %v", err)
	}
	created, err := h.CreateBot(CreateBotRequest{ID: "writer", Harness: "fake", Name: "Writer Bot", Description: "Writes docs", Instructions: "# Writer\nWrite clearly."})
	tbFailIf(t, err != nil, "CreateBot failed: %v", err)
	tbFailIf(t, created.ID != "writer", "unexpected created bot: %+v", created)
	detail, err := h.GetBotDetail("writer")
	tbFailIf(t, err != nil || !strings.Contains(detail.Instructions, "Write clearly."), "GetBotDetail failed: %+v, err=%v", detail, err)
	tbMustf(t, tbDrop1(h.HandleInput(context.Background(), "a", "/reset", SendOptions{})), "/reset failed: %v")
	if _, ok := store.Get("a"); ok {
		t.Fatalf("expected session a to be cleared after /reset")
	}
}

type failOnceHarness struct {
	calls     atomic.Int32
	gotSecond string
}

func (f *failOnceHarness) Kind() string                             { return "failonce" }
func (f *failOnceHarness) Label() string                            { return "FailOnce" }
func (f *failOnceHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *failOnceHarness) Close()                                   {}
func (f *failOnceHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if f.calls.Add(1) == 1 {
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_first"}, context.DeadlineExceeded
	}
	f.gotSecond = opts.SessionID
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: opts.SessionID, Text: "ok"}, nil
}
func TestFailedTurnKeepsSession(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	fake, reg := &failOnceHarness{}, harness.NewRegistry()
	reg.Register(fake)
	cfg := &config.HubConfig{ProjectRoot: tmp, StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(tmp, "a"), Harness: "failonce"}}}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()
	tbFailNowIf(t, tbDrop1(h.Send(context.Background(), "a", "hi", SendOptions{})) == nil, "expected first turn to fail")
	tbMustf(t, tbDrop1(h.Send(context.Background(), "a", "again", SendOptions{})), "second turn: %v")
	tbFailIf(t, fake.gotSecond != "ses_first", "second turn session = %q, want ses_first", fake.gotSecond)
}
func TestRunTurnInjectsPebbleEnvAndMCP(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	capH, reg := &envCaptureHarness{}, harness.NewRegistry()
	reg.Register(capH)
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	cfg := &config.HubConfig{ProjectRoot: tmp, ConfigPath: cfgPath, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), HTTP: config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "tok-run"}, Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "fake"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	tbMustf(t, tbDrop1(h.Send(context.Background(), "alpha", "hello", SendOptions{})), "Send failed: %v")
	capH.mu.Lock()
	opts := capH.lastOpts
	capH.mu.Unlock()
	tok := opts.ExtraEnv["PEBBLE_API_TOKEN"]
	tbFailIf(t, opts.ExtraEnv["PEBBLE_URL"] != "http://127.0.0.1:3789" || opts.ExtraEnv["PEBBLE_BOT_ID"] != "alpha" || opts.ExtraEnv["PEBBLE_CONFIG"] != cfgPath, "unexpected ExtraEnv in RunTurn: %+v", opts.ExtraEnv)
	tbFailIf(t, tok == "" || tok == "tok-run" || !strings.HasPrefix(tok, ScopedTokenPrefix), "expected hub-issued scoped token in ExtraEnv, got %q", tok)
	tbFailIf(t, opts.MCPEnv["PEBBLE_API_TOKEN"] != tok, "expected MCPEnv PEBBLE_API_TOKEN %q to match ExtraEnv %q", opts.MCPEnv["PEBBLE_API_TOKEN"], tok)
	claims, ok := h.LookupScopedToken(tok)
	tbFailIf(t, !ok || claims.BotID != "alpha" || claims.Role != "", "unexpected scoped token claims: ok=%v claims=%+v", ok, claims)
}

type cancelTestHarness struct {
	started   chan struct{}
	cancelErr error
	mu        sync.Mutex
}

func (c *cancelTestHarness) Kind() string                             { return "fake" }
func (c *cancelTestHarness) Label() string                            { return "Fake" }
func (c *cancelTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (c *cancelTestHarness) Close()                                   {}
func (c *cancelTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	select {
	case c.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	c.mu.Lock()
	err := c.cancelErr
	c.mu.Unlock()
	if err != nil {
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses-cancel"}, err
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses-cancel"}, ctx.Err()
}
func TestTurnCancelCausesDistinguishUserStopFromUnexpectedCancel(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	ch, reg := &cancelTestHarness{started: make(chan struct{}, 4)}, harness.NewRegistry()
	reg.Register(ch)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "fake"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	done1 := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "a", "turn-user-stop", SendOptions{Source: "web"})
		done1 <- err
	}()
	<-ch.started
	if ok, err := h.Interrupt("a"); err != nil || !ok {
		t.Fatalf("Interrupt failed: ok=%v err=%v", ok, err)
	}
	tbFailNowIf(t, <-done1 == nil, "expected error after Interrupt")
	msgs, _ := h.Messages("a", 10)
	tbFailIf(t, len(msgs) == 0 || msgs[len(msgs)-1].From != "system" || msgs[len(msgs)-1].Text != "Stopped", "expected final message to be Stopped system note, got %+v", msgs)
	for _, m := range msgs {
		tbFailIf(t, m.From == "error", "unexpected error card on clean manual Stop: %+v", msgs)
	}
	ch.mu.Lock()
	ch.cancelErr = &harness.InterruptedAfterError{Cause: `pi interrupted after error for bot "a": HTTP 429 rate limit`}
	ch.mu.Unlock()
	done2 := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "a", "turn-stop-after-err", SendOptions{Source: "web"})
		done2 <- err
	}()
	<-ch.started
	if ok, err := h.Interrupt("a"); err != nil || !ok {
		t.Fatalf("Interrupt 2 failed: ok=%v err=%v", ok, err)
	}
	<-done2
	msgs, _ = h.Messages("a", 20)
	var sawRetryErr, sawStopped bool
	for _, m := range msgs[len(msgs)-2:] {
		tbIf(m.From == "error" && strings.Contains(m.Text, "HTTP 429 rate limit"), func() { sawRetryErr = true })
		tbIf(m.From == "system" && m.Text == "Stopped", func() { sawStopped = true })
	}
	tbLazyF(t, !sawRetryErr || !sawStopped, "expected both upstream error and Stopped, got %+v", func() []any { return []any{msgs[len(msgs)-2:]} })
	ch.mu.Lock()
	ch.cancelErr = nil
	ch.mu.Unlock()
	callerCtx, callerCancel := context.WithCancelCause(context.Background())
	done3 := make(chan error, 1)
	go func() {
		_, err := h.Send(callerCtx, "a", "turn-external-cancel", SendOptions{Source: "web"})
		done3 <- err
	}()
	<-ch.started
	callerCancel(errors.New("caller connection dropped"))
	<-done3
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		msgs, _ = h.Messages("a", 30)
		last := msgs[len(msgs)-1]
		if last.From == "error" && strings.Contains(last.Text, "caller connection dropped") {
			return
		}
		tbFailIf(t, last.From == "system" && last.Text == "Stopped" && last.Turn == 3, "unexpected silent Stopped on non-user cancellation: %+v", last)
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected error message with cancel cause, got %+v", msgs)
}

type emptyTurnHarness struct{}

func (emptyTurnHarness) Kind() string                             { return "fake" }
func (emptyTurnHarness) Label() string                            { return "Fake" }
func (emptyTurnHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (emptyTurnHarness) Close()                                   {}
func (emptyTurnHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses-empty", Text: ""}, nil
}
func TestEmptyDirectTurnRecordsNoResponseSystemNote(t *testing.T) {
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(emptyTurnHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "fake"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	tbMustf(t, tbDrop1(h.Send(context.Background(), "a", "hello", SendOptions{Source: "web"})), "direct Send failed: %v")
	msgs, _ := h.Messages("a", 10)
	tbFailIf(t, len(msgs) != 2 || msgs[1].Role != "system" || msgs[1].From != "system" || msgs[1].Text != "No response returned.", "expected user + No response returned system note, got %+v", msgs)
	tbMustf(t, tbDrop1(h.Send(context.Background(), "a", "bg event", SendOptions{Source: "webhook"})), "webhook Send failed: %v")
	msgs, _ = h.Messages("a", 10)
	tbFailIf(t, len(msgs) != 3 || msgs[2].Role != "user", "expected webhook empty turn to stay silent, got %+v", msgs)
}

type retryFuncHarness struct {
	kind string
	fn   func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (r *retryFuncHarness) Kind() string                             { return r.kind }
func (r *retryFuncHarness) Label() string                            { return r.kind }
func (r *retryFuncHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (r *retryFuncHarness) Close()                                   {}
func (r *retryFuncHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if r == nil || r.fn == nil {
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: opts.SessionID}, nil
	}
	return r.fn(ctx, opts)
}
func TestDefaultTurnRetryBackoffBounds(t *testing.T) {
	t.Parallel()
	for i := 0; i < 20; i++ {
		d0 := defaultTurnRetryBackoff(0)
		tbFailIf(t, d0 < 2*time.Second || d0 > 2*time.Second+400*time.Millisecond, "defaultTurnRetryBackoff(0) = %s, want within [2s, 2.4s]", d0)
		d1 := defaultTurnRetryBackoff(1)
		tbFailIf(t, d1 < 6*time.Second || d1 > 6*time.Second+1200*time.Millisecond, "defaultTurnRetryBackoff(1) = %s, want within [6s, 7.2s]", d1)
	}
}
func TestExecuteTurnTransientRetryAndSafetyGuards(t *testing.T) {
	t.Parallel()
	newRetryHub := func(t *testing.T, fn func(context.Context, harness.RunOptions) (*harness.TurnResult, error)) *Hub {
		t.Helper()
		tmp := t.TempDir()
		store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
		reg.Register(&retryFuncHarness{kind: "fake", fn: fn})
		cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "fake"}}}
		h := New(cfg, store, nil, reg)
		h.setTurnRetryBackoff(func(int) time.Duration { return time.Millisecond })
		t.Cleanup(func() { h.Close() })
		return h
	}
	t.Run("recovers_after_two_transient_errors", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32
		h := newRetryHub(t, func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := attempts.Add(1)
			switch n {
			case 1:
				return nil, errors.New("HTTP 503 Service Unavailable")
			case 2:
				return nil, errors.New("HTTP 429 Too Many Requests")
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_ok", Text: "success-on-3"}, nil
			}
		})
		res, err := h.Send(context.Background(), "a", "hello", SendOptions{Source: "web"})
		tbFailIf(t, err != nil || res.Text != "success-on-3", "expected recovery on 3rd attempt, got res=%+v err=%v", res, err)
		tbGotEq(t, attempts.Load(), 3, "attempts = %d, want 3")
		msgs, _ := h.Messages("a", 20)
		for _, m := range msgs {
			tbFailIf(t, m.From == "error", "unexpected error card on recovered turn: %+v", msgs)
		}
	})
	t.Run("exhausts_retries_after_three_attempts", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32
		h := newRetryHub(t, func(_ context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			attempts.Add(1)
			return nil, errors.New("HTTP 502 Bad Gateway")
		})
		tbFailNowIf(t, tbDrop1(h.Send(context.Background(), "a", "hello", SendOptions{Source: "web"})) == nil, "expected error after exhausting retries")
		if got := attempts.Load(); got != maxTransientTurnRetries+1 {
			t.Fatalf("attempts = %d, want %d", got, maxTransientTurnRetries+1)
		}
	})
	t.Run("never_retries_timeout_auth_runtime_or_after_side_effects", func(t *testing.T) {
		t.Parallel()
		var hRef *Hub
		var attempts atomic.Int32
		h := newRetryHub(t, func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			attempts.Add(1)
			lines := strings.Split(strings.TrimSpace(opts.Prompt), "\n")
			lastLine := strings.TrimSpace(lines[len(lines)-1])
			switch lastLine {
			case "timeout":
				return nil, errors.New("bot timed out after 30s")
			case "auth":
				return nil, errors.New("HTTP 401 Unauthorized")
			case "runtime":
				return nil, errors.New("nil pointer dereference")
			case "tool-then-429":
				tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("bash") })
				return nil, errors.New("HTTP 429 Too Many Requests")
			case "sent-then-503":
				_, _ = hRef.SendOutboundMessage(opts.Bot.ID, "already sent", nil)
				return nil, errors.New("HTTP 503 Service Unavailable")
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
			}
		})
		hRef = h
		for _, prompt := range []string{"timeout", "auth", "runtime", "tool-then-429", "sent-then-503"} {
			attempts.Store(0)
			if _, err := h.Send(context.Background(), "a", prompt, SendOptions{Source: "web"}); err == nil {
				t.Fatalf("expected error for %q", prompt)
			}
			if got := attempts.Load(); got != 1 {
				t.Fatalf("prompt %q retried unexpectedly: attempts=%d, want 1", prompt, got)
			}
		}
	})
	t.Run("preserves_fatal_session_archive_and_retry", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32
		h := newRetryHub(t, func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := attempts.Add(1)
			if n == 1 {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_1", Text: "first"}, nil
			}
			if n == 2 && opts.SessionID == "ses_1" {
				return nil, errors.New("context_length_exceeded: maximum context length reached")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_2", Text: "fresh-ok"}, nil
		})
		tbMust(t, tbDrop1(h.Send(context.Background(), "a", "turn 1", SendOptions{Source: "web"})))
		res, err := h.Send(context.Background(), "a", "turn 2", SendOptions{Source: "web"})
		tbFailIf(t, err != nil || res.SessionID != "ses_2" || res.Text != "fresh-ok", "expected fatal session archive-and-retry to succeed, got res=%+v err=%v", res, err)
	})
	t.Run("interrupt_aborts_backoff_sleep_immediately", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32
		firstFailed := make(chan struct{})
		h := newRetryHub(t, func(_ context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			tbIf(attempts.Add(1) == 1, func() { close(firstFailed) })
			return nil, errors.New("HTTP 429 rate limit")
		})
		h.setTurnRetryBackoff(func(int) time.Duration { return 10 * time.Second })
		done := make(chan error, 1)
		go func() {
			_, err := h.Send(context.Background(), "a", "interrupt-backoff", SendOptions{Source: "web"})
			done <- err
		}()
		<-firstFailed
		time.Sleep(20 * time.Millisecond)
		start := time.Now()
		if ok, err := h.Interrupt("a"); err != nil || !ok {
			t.Fatalf("Interrupt failed: ok=%v err=%v", ok, err)
		}
		err, elapsed := <-done, time.Since(start)
		tbFailIf(t, !errors.Is(err, context.Canceled), "expected context.Canceled on Interrupt during backoff, got %v", err)
		tbFailIf(t, elapsed > 2*time.Second, "Interrupt took %s; expected immediate abort during 10s backoff", elapsed)
		tbGotEq(t, attempts.Load(), 1, "expected 1 attempt before Interrupt during backoff, got %d")
		msgs, _ := h.Messages("a", 10)
		var sawErr, sawStopped bool
		for _, m := range msgs {
			tbIf(m.From == "error" && strings.Contains(m.Text, "HTTP 429 rate limit"), func() { sawErr = true })
			tbIf(m.From == "system" && m.Text == "Stopped", func() { sawStopped = true })
		}
		tbFailIf(t, !sawErr || !sawStopped, "expected upstream error + Stopped messages on Interrupt during backoff, got %+v", msgs)
	})
}
func TestSendAndSendAsyncNoOrphanUserMessageOnEnqueueFailure(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	blockStarted, releaseBlock := make(chan struct{}), make(chan struct{})
	var blockOnce sync.Once
	reg := harness.NewRegistry()
	reg.Register(&retryFuncHarness{
		kind: "fake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Prompt == "blocker" {
				blockOnce.Do(func() { close(blockStarted) })
				select {
				case <-releaseBlock:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(tmp, "workspaces", "a"), Harness: "fake"}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	tbMustf(t, tbDrop1(h.SendAsync("a", "blocker", SendOptions{Source: "web"})), "SendAsync blocker: %v")
	<-blockStarted
	var wg sync.WaitGroup
	var accepted, queueFull atomic.Int32
	const floodCount = botLaneQueueCap + 16
	for i := 0; i < floodCount; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if _, sendErr := h.SendAsync("a", fmt.Sprintf("flood-%d", idx), SendOptions{Source: "web"}); sendErr == nil {
				accepted.Add(1)
			} else if errors.Is(sendErr, ErrBotQueueFull) {
				queueFull.Add(1)
			} else {
				t.Errorf("unexpected SendAsync error: %v", sendErr)
			}
		}(i)
	}
	wg.Wait()
	tbLazyF(t, accepted.Load() != botLaneQueueCap || queueFull.Load() != 16, "accepted=%d queueFull=%d, want %d and 16", func() []any { return []any{accepted.Load(), queueFull.Load(), botLaneQueueCap} })
	cancelCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, err := h.Send(cancelCtx, "a", "orphan-send-timeout", SendOptions{Source: "web"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded on full queue Send, got %v", err)
	}
	msgs, err := h.Messages("a", 200)
	tbMust(t, err)
	tbFailIf(t, len(msgs) != 1, "persisted user messages while busy = %d, want 1 (queued messages stay in delivery queue until dequeued)", len(msgs))
	for _, m := range msgs {
		tbFailIf(t, m.Text == "orphan-send-timeout", "found orphaned user message from cancelled Send: %+v", m)
	}
	statuses, err := h.Status("a")
	tbFailIf(t, err != nil || len(statuses) != 1, "expected bot status for a, got %v err=%v", statuses, err)
	st := statuses[0]
	tbLazyF(t, st.Queued != botLaneQueueCap || len(st.QueuedItems) != botLaneQueueCap, "queued=%d items=%d, want %d", func() []any { return []any{st.Queued, len(st.QueuedItems), botLaneQueueCap} })
	for _, q := range st.QueuedItems {
		tbFailIf(t, q.Text == "orphan-send-timeout", "found orphaned queued item from cancelled Send: %+v", q)
	}
	close(releaseBlock)
	h.Close()
	if _, err := h.SendAsync("a", "orphan-after-close-async", SendOptions{Source: "web"}); !errors.Is(err, ErrHubClosed) {
		t.Fatalf("expected ErrHubClosed from SendAsync after Close, got %v", err)
	}
	if _, err := h.Send(context.Background(), "a", "orphan-after-close-sync", SendOptions{Source: "web"}); !errors.Is(err, ErrHubClosed) {
		t.Fatalf("expected ErrHubClosed from Send after Close, got %v", err)
	}
}

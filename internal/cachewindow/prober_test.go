package cachewindow

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type virtualClock struct {
	mu                 sync.Mutex
	now                time.Time
	waiters            []*clockWaiter
	notify, stop, done chan struct{}
}
type clockWaiter struct {
	wakeAt time.Time
	ch     chan struct{}
	ctx    context.Context
}

func newVirtualClock(start time.Time) *virtualClock {
	c := &virtualClock{now: start, notify: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	go c.run()
	return c
}
func (c *virtualClock) Close() {
	close(c.stop)
	<-c.done
}
func (c *virtualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}
func (c *virtualClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	c.mu.Lock()
	w := &clockWaiter{wakeAt: c.now.Add(d), ch: make(chan struct{}), ctx: ctx}
	c.waiters = append(c.waiters, w)
	c.mu.Unlock()
	select {
	case c.notify <- struct{}{}:
	default:
	}
	select {
	case <-w.ch:
		return nil
	case <-ctx.Done():
		c.removeWaiter(w)
		return ctx.Err()
	}
}
func (c *virtualClock) removeWaiter(target *clockWaiter) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, w := range c.waiters {
		if w == target {
			c.waiters = append(c.waiters[:i], c.waiters[i+1:]...)
			return
		}
	}
}
func (c *virtualClock) run() {
	defer close(c.done)
	for {
		select {
		case <-c.stop:
			return
		case <-c.notify:
		case <-time.After(1 * time.Millisecond):
		}
		timer := time.NewTimer(2 * time.Millisecond)
	settle:
		for {
			select {
			case <-c.stop:
				timer.Stop()
				return
			case <-c.notify:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(2 * time.Millisecond)
			case <-timer.C:
				break settle
			}
		}
		c.mu.Lock()
		active := c.waiters[:0]
		for _, w := range c.waiters {
			tbIf(w.ctx.Err() == nil, func() { active = append(active, w) })
		}
		c.waiters = active
		if len(c.waiters) == 0 {
			c.mu.Unlock()
			continue
		}
		earliest := c.waiters[0].wakeAt
		for _, w := range c.waiters[1:] {
			tbIf(w.wakeAt.Before(earliest), func() { earliest = w.wakeAt })
		}
		tbIf(earliest.After(c.now), func() { c.now = earliest })
		remaining := c.waiters[:0]
		var toWake []*clockWaiter
		for _, w := range c.waiters {
			if !w.wakeAt.After(c.now) {
				toWake = append(toWake, w)
			} else {
				remaining = append(remaining, w)
			}
		}
		c.waiters = remaining
		c.mu.Unlock()
		for _, w := range toWake {
			close(w.ch)
		}
	}
}

type simulatedProviderRunner struct {
	clock              *virtualClock
	ttl                time.Duration
	telemetrySupported bool
	mu                 sync.Mutex
	nextSession        int
	sessions           map[string]*simSession
	warmPrompts        map[string]int
	followUpDelays     []int
	flakeOnceAtDelay   map[int]int
}
type simSession struct {
	lastActive time.Time
	promptSize int
}

func newSimulatedRunner(clock *virtualClock, ttl time.Duration, telemetrySupported bool) *simulatedProviderRunner {
	return &simulatedProviderRunner{clock: clock, ttl: ttl, telemetrySupported: telemetrySupported, sessions: make(map[string]*simSession), warmPrompts: make(map[string]int), flakeOnceAtDelay: make(map[int]int)}
}
func (r *simulatedProviderRunner) RunProbeTurn(ctx context.Context, in ProbeTurnInput) (ProbeTurnOutput, error) {
	if err := ctx.Err(); err != nil {
		return ProbeTurnOutput{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	if in.SessionID == "" {
		r.nextSession++
		sid := fmt.Sprintf("sim-sess-%d", r.nextSession)
		r.warmPrompts[in.Prompt]++
		promptTokens := 4500
		r.sessions[sid] = &simSession{lastActive: now, promptSize: promptTokens}
		if !r.telemetrySupported {
			return ProbeTurnOutput{SessionID: sid, TelemetryPresent: false}, nil
		}
		return ProbeTurnOutput{SessionID: sid, TotalInputTokens: promptTokens, CacheReadTokens: 0, CacheWriteTokens: promptTokens, TelemetryPresent: true}, nil
	}
	sess, ok := r.sessions[in.SessionID]
	if !ok {
		return ProbeTurnOutput{}, fmt.Errorf("unknown session %q", in.SessionID)
	}
	idle := now.Sub(sess.lastActive)
	idleSec := int(math.Round(idle.Seconds()))
	r.followUpDelays, sess.lastActive = append(r.followUpDelays, idleSec), now
	if !r.telemetrySupported {
		return ProbeTurnOutput{SessionID: in.SessionID, TelemetryPresent: false}, nil
	}
	totalIn, hit := sess.promptSize+20, idle <= r.ttl
	if hit && r.flakeOnceAtDelay[idleSec] > 0 {
		r.flakeOnceAtDelay[idleSec]--
		hit = false
	}
	if hit {
		return ProbeTurnOutput{SessionID: in.SessionID, TotalInputTokens: totalIn, CacheReadTokens: sess.promptSize - 50, CacheWriteTokens: 70, TelemetryPresent: true}, nil
	}
	return ProbeTurnOutput{SessionID: in.SessionID, TotalInputTokens: totalIn, CacheReadTokens: 0, CacheWriteTokens: totalIn, TelemetryPresent: true}, nil
}
func TestBuildProbePromptProperties(t *testing.T) {
	t.Parallel()
	p1, p1Again, p2 := BuildProbePrompt("nonce-alpha"), BuildProbePrompt("nonce-alpha"), BuildProbePrompt("nonce-beta")
	tbFailNowIf(t, p1 != p1Again, "BuildProbePrompt is not deterministic for identical nonce")
	tbFailNowIf(t, p1 == p2, "BuildProbePrompt collided for different nonces")
	tbFailNowIf(t, !strings.Contains(p1, "Nonce: nonce-alpha"), "prompt missing nonce header")
	tbFailNowIf(t, !strings.Contains(p1, "Do not call any tools. Reply with exactly: OK"), "prompt missing strict no-tool instruction")
	estTokens := len(p1) / 4
	tbFailIf(t, estTokens < 3800 || estTokens > 5800, "estimated token length = %d (chars=%d), want ~4500", estTokens, len(p1))
}
func TestProberConverges5MinuteTTLAndCancelsLongerAnchors(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	defer clock.Close()
	runner := newSimulatedRunner(clock, 300*time.Second, true)
	prober := NewProber(runner)
	prober.NowFunc, prober.SleepFunc = clock.Now, clock.Sleep
	target := NormalizeTarget("pi", "openrouter", "anthropic/claude-sonnet-4-5", "")
	var phases []string
	var progMu sync.Mutex
	res, err := prober.StartProbe(
		context.Background(), target,
		ProbeOptions{
			OnProgress: func(p ProbeProgress) {
				progMu.Lock()
				phases = append(phases, p.Phase)
				progMu.Unlock()
			},
		},
	)
	tbFailIf(t, err != nil, "StartProbe failed: %v", err)
	tbFailIf(t, res.Profile.Status != StatusProbed, "status = %q, want %q", res.Profile.Status, StatusProbed)
	tbFailIf(t, res.Profile.Key != "pi::openrouter::anthropic/claude-sonnet-4-5", "key = %q, unexpected", res.Profile.Key)
	runner.mu.Lock()
	warmCount := runner.nextSession
	runner.mu.Unlock()
	tbFailIf(t, warmCount > 7, "expected staged bracketing to avoid warming Wave-2 anchors (warmCalls=%d, want <=7)", warmCount)
	if diff := math.Abs(float64(res.Profile.EstimatedTTLSec - 300)); diff > 30 {
		t.Fatalf("EstimatedTTLSec = %d, want within ±30s of 300s (bounds=[%d, %d])", res.Profile.EstimatedTTLSec, res.Profile.LowerBoundSec, res.Profile.UpperBoundSec)
	}
	runner.mu.Lock()
	delays, uniquePrompts := append([]int(nil), runner.followUpDelays...), len(runner.warmPrompts)
	runner.mu.Unlock()
	for _, d := range delays {
		tbFailIf(t, d > 360, "longer anchor %ds executed follow-up turn instead of being cancelled (delays=%v)", d, delays)
	}
	tbFailIf(t, uniquePrompts < 6, "expected unique nonce per probe session, got %d unique prompts", uniquePrompts)
	tbFailIf(t, len(phases) == 0 || phases[len(phases)-1] != ProbePhaseCompleted, "unexpected progress phases: %v", phases)
}
func TestProberConverges1HourTTL(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	defer clock.Close()
	runner := newSimulatedRunner(clock, 3600*time.Second, true)
	prober := NewProber(runner)
	prober.NowFunc, prober.SleepFunc = clock.Now, clock.Sleep
	target := NormalizeTarget("claude", "", "", "claude-opus-4-6")
	res := tbVal(prober.StartProbe(context.Background(), target, ProbeOptions{ForceDeterministic: true}))(t, "StartProbe failed: %v")
	tbFailIf(t, res.Profile.Status != StatusProbed, "status = %q, want %q", res.Profile.Status, StatusProbed)
	tbFailIf(t, res.Profile.LowerBoundSec < 3300 || res.Profile.UpperBoundSec > 3960, "bounds = [%d, %d], expected tight bracket around 3600s", res.Profile.LowerBoundSec, res.Profile.UpperBoundSec)
	if diff := math.Abs(float64(res.Profile.EstimatedTTLSec - 3600)); diff > 180 {
		t.Fatalf("EstimatedTTLSec = %d, want within ±180s of 3600s (bounds=[%d, %d])", res.Profile.EstimatedTTLSec, res.Profile.LowerBoundSec, res.Profile.UpperBoundSec)
	}
}
func TestProberFlakeGuardPreventsFalseCollapse(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	defer clock.Close()
	runner := newSimulatedRunner(clock, 300*time.Second, true)
	runner.flakeOnceAtDelay[240] = 1
	prober := NewProber(runner)
	prober.NowFunc, prober.SleepFunc = clock.Now, clock.Sleep
	target := NormalizeTarget("pi", "anthropic", "claude-sonnet-4-5", "")
	res := tbVal(prober.StartProbe(context.Background(), target, ProbeOptions{ForceDeterministic: true}))(t, "StartProbe failed: %v")
	tbFailIf(t, res.Profile.LowerBoundSec < 240, "LowerBoundSec = %d, flake guard failed to recover from 240s LRU flake (upper=%d)", res.Profile.LowerBoundSec, res.Profile.UpperBoundSec)
	tbFailIf(t, res.Profile.UpperBoundSec <= 240, "UpperBoundSec = %d, collapsed to flaky midpoint 240s", res.Profile.UpperBoundSec)
	if diff := math.Abs(float64(res.Profile.EstimatedTTLSec - 300)); diff > 30 {
		t.Fatalf("EstimatedTTLSec = %d, want within ±30s of 300s", res.Profile.EstimatedTTLSec)
	}
}
func TestProberUnsupportedStopsAfterSmokeTest(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	defer clock.Close()
	runner := newSimulatedRunner(clock, 300*time.Second, false)
	prober := NewProber(runner)
	prober.NowFunc, prober.SleepFunc = clock.Now, clock.Sleep
	target := NormalizeTarget("dsh", "", "", "deepseek-chat")
	res := tbVal(prober.StartProbe(context.Background(), target, ProbeOptions{}))(t, "StartProbe failed: %v")
	tbFailIf(t, res.Profile.Status != StatusUnsupported, "status = %q, want %q", res.Profile.Status, StatusUnsupported)
	tbLazyF(t, len(res.Observations) != 1, "observations = %d, want exactly 1 (zero wasted probes)", func() []any { return []any{len(res.Observations)} })
	runner.mu.Lock()
	sessionCount := runner.nextSession
	runner.mu.Unlock()
	tbFailIf(t, sessionCount != 1, "created %d sessions, want exactly 1 for smoke test only", sessionCount)
}
func TestProberContextCancellationAndDeduplication(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	blockingRunner := probeRunnerFunc(func(ctx context.Context, in ProbeTurnInput) (ProbeTurnOutput, error) {
		tbIf(calls.Add(1) == 1, func() { close(started) })
		select {
		case <-ctx.Done():
			return ProbeTurnOutput{}, ctx.Err()
		case <-release:
			return ProbeTurnOutput{SessionID: "s1", TotalInputTokens: 4500, CacheReadTokens: 4400, TelemetryPresent: true}, nil
		}
	})
	prober, target := NewProber(blockingRunner), NormalizeTarget("codex", "", "", "gpt-5.3-codex")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh, resCh := make(chan error, 1), make(chan *ProbeResult, 1)
	go func() {
		res, err := prober.StartProbe(ctx, target, ProbeOptions{})
		resCh <- res
		errCh <- err
	}()
	<-started
	if _, err := prober.StartProbe(context.Background(), target, ProbeOptions{}); !errors.Is(err, ErrProbeAlreadyRunning) {
		t.Fatalf("duplicate StartProbe err = %v, want ErrProbeAlreadyRunning", err)
	}
	if prog, ok := prober.ActiveProbe(target.Key()); !ok || prog.ProfileKey != target.Key() {
		t.Fatalf("ActiveProbe = (%+v, %v), want active entry", prog, ok)
	}
	tbFailNowIf(t, !prober.CancelProbe(target.Key()), "CancelProbe returned false for running probe")
	select {
	case err := <-errCh:
		tbFailIf(t, !errors.Is(err, context.Canceled), "cancelled StartProbe err = %v, want context.Canceled", err)
		res := <-resCh
		tbFailIf(t, res == nil || !res.Cancelled, "expected partial cancelled ProbeResult, got %+v", res)
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("StartProbe did not exit promptly after CancelProbe")
	}
	if _, ok := prober.ActiveProbe(target.Key()); ok {
		t.Fatal("ActiveProbe still present after cancellation")
	}
}

type probeRunnerFunc func(ctx context.Context, in ProbeTurnInput) (ProbeTurnOutput, error)

func (f probeRunnerFunc) RunProbeTurn(ctx context.Context, in ProbeTurnInput) (ProbeTurnOutput, error) {
	return f(ctx, in)
}
func TestProberShortTTLBelowFirstAnchor(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	defer clock.Close()
	runner := newSimulatedRunner(clock, 60*time.Second, true)
	prober := NewProber(runner)
	prober.NowFunc, prober.SleepFunc = clock.Now, clock.Sleep
	target := NormalizeTarget("opencode", "openrouter", "openai/gpt-5", "")
	res := tbVal(prober.StartProbe(context.Background(), target, ProbeOptions{}))(t, "StartProbe failed: %v")
	tbFailIf(t, res.Profile.Status != StatusProbed, "status = %q, want %q", res.Profile.Status, StatusProbed)
	if diff := math.Abs(float64(res.Profile.EstimatedTTLSec - 60)); diff > 20 {
		t.Fatalf("EstimatedTTLSec = %d, want within ±20s of 60s (bounds=[%d, %d])", res.Profile.EstimatedTTLSec, res.Profile.LowerBoundSec, res.Profile.UpperBoundSec)
	}
	runner.mu.Lock()
	delays := append([]int(nil), runner.followUpDelays...)
	runner.mu.Unlock()
	for _, d := range delays {
		tbFailIf(t, d > 120, "anchor %ds ran follow-up after 120s anchor missed (delays=%v)", d, delays)
	}
}
func TestProberAllAnchorsHitExceedsMaxWindow(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	defer clock.Close()
	runner := newSimulatedRunner(clock, 7200*time.Second, true)
	prober := NewProber(runner)
	prober.NowFunc, prober.SleepFunc = clock.Now, clock.Sleep
	target := NormalizeTarget("agy", "", "", "gemini-2.5-pro")
	res := tbVal(prober.StartProbe(context.Background(), target, ProbeOptions{}))(t, "StartProbe failed: %v")
	tbFailIf(t, res.Profile.Status != StatusProbed, "status = %q, want %q", res.Profile.Status, StatusProbed)
	tbFailIf(t, res.Profile.LowerBoundSec != 3960 || res.Profile.UpperBoundSec != 0 || res.Profile.EstimatedTTLSec != 3960, "profile = %+v, want lower=3960 upper=0 est=3960", res.Profile)
}
func TestProberRejectsSessionResetAndAggregatedTelemetry(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	defer clock.Close()
	target := NormalizeTarget("codex", "openai", "gpt-5", "")
	t.Run("silent new session on follow-up fails instead of poisoning MISS", func(t *testing.T) {
		p := NewProber(probeRunnerFunc(func(_ context.Context, in ProbeTurnInput) (ProbeTurnOutput, error) {
			if in.SessionID == "" {
				return ProbeTurnOutput{SessionID: "sess-warm", TotalInputTokens: 4500, TelemetryPresent: true}, nil
			}
			return ProbeTurnOutput{SessionID: "sess-new-reset", TotalInputTokens: 4500, TelemetryPresent: true}, nil
		}))
		p.NowFunc, p.SleepFunc = clock.Now, clock.Sleep
		res, err := p.StartProbe(context.Background(), target, ProbeOptions{})
		tbFailIf(t, !errors.Is(err, ErrProbeSessionReset), "err = %v, want ErrProbeSessionReset (res=%+v)", err, res)
		tbLazyF(t, res != nil && len(res.Observations) != 0, "must not record observation on session reset, got %+v", func() []any { return []any{res.Observations} })
	})
	t.Run("aggregated multi-step follow-up fails instead of fake HIT", func(t *testing.T) {
		p := NewProber(probeRunnerFunc(func(_ context.Context, in ProbeTurnInput) (ProbeTurnOutput, error) {
			if in.SessionID == "" {
				return ProbeTurnOutput{SessionID: "sess-1", TotalInputTokens: 4500, TelemetryPresent: true}, nil
			}
			return ProbeTurnOutput{SessionID: "sess-1", TotalInputTokens: 9000, CacheReadTokens: 4500, TelemetryPresent: true, AggregatedOnly: true}, nil
		}))
		p.NowFunc, p.SleepFunc = clock.Now, clock.Sleep
		res, err := p.StartProbe(context.Background(), target, ProbeOptions{})
		tbFailIf(t, !errors.Is(err, ErrProbeAggregatedTelemetry), "err = %v, want ErrProbeAggregatedTelemetry (res=%+v)", err, res)
		tbLazyF(t, res != nil && len(res.Observations) != 0, "must not record observation on aggregated telemetry, got %+v", func() []any { return []any{res.Observations} })
	})
}

func TestProberShortCircuitsDeterministicTTL(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	prober := NewProber(probeRunnerFunc(func(_ context.Context, _ ProbeTurnInput) (ProbeTurnOutput, error) {
		calls.Add(1)
		return ProbeTurnOutput{}, errors.New("should not be called")
	}))
	target := NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", "")
	res, err := prober.StartProbe(context.Background(), target, ProbeOptions{})
	tbFailIf(t, err != nil, "StartProbe deterministic target failed: %v", err)
	tbFailIf(t, calls.Load() != 0, "expected 0 runner calls for deterministic TTL target, got %d", calls.Load())
	tbFailIf(t, res.Profile.Status != StatusProbed || res.Profile.EstimatedTTLSec != 300, "unexpected short-circuit profile: %+v", res.Profile)
}

func TestProberSequentialAnchorsNoWastedColdWrites(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	defer clock.Close()
	// TTL=60s: smoke(15s) hits, first anchor(120s) misses; sequential probing must NOT warm 360/960/2160/3960.
	runner := newSimulatedRunner(clock, 60*time.Second, true)
	prober := NewProber(runner)
	prober.NowFunc, prober.SleepFunc = clock.Now, clock.Sleep
	target := NormalizeTarget("agy", "google", "gemini-4-hydrogen-medium", "")
	_, err := prober.StartProbe(context.Background(), target, ProbeOptions{MaxBinarySteps: 0})
	tbFailIf(t, err != nil, "StartProbe failed: %v", err)
	runner.mu.Lock()
	warmCount := runner.nextSession
	runner.mu.Unlock()
	// smoke(1) + anchor 120(1) + up to 4 binary steps = <= 6 (no wasted 360s/960s/2160s/3960s warmups).
	tbFailIf(t, warmCount > 6, "sequential probing warmed %d sessions, want <= 6 (no wasted parallel anchor writes)", warmCount)
}

func TestProberExtendedAnchorsForGPT56(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	defer clock.Close()
	runner := newSimulatedRunner(clock, 43200*time.Second, true)
	prober := NewProber(runner)
	prober.NowFunc, prober.SleepFunc = clock.Now, clock.Sleep
	target := NormalizeTarget("opencode", "openai", "gpt-5.6", "")
	res, err := prober.StartProbe(context.Background(), target, ProbeOptions{})
	tbFailIf(t, err != nil, "StartProbe failed: %v", err)
	tbFailIf(t, res.Profile.Status != StatusProbed, "status = %q, want probed", res.Profile.Status)
	tbFailIf(t, res.Profile.LowerBoundSec < 28800 || res.Profile.UpperBoundSec > 46800,
		"expected >1h extended anchors bracket around 43200s, got [%d, %d]", res.Profile.LowerBoundSec, res.Profile.UpperBoundSec)
}

func TestProberRequestStartAnchorIncludesWarmTurnDuration(t *testing.T) {
	t.Parallel()
	cur := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	advance := func(d time.Duration) {
		mu.Lock()
		cur = cur.Add(d)
		mu.Unlock()
	}
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return cur
	}
	runner := probeRunnerFunc(func(_ context.Context, in ProbeTurnInput) (ProbeTurnOutput, error) {
		if in.SessionID == "" {
			advance(25 * time.Second) // warm turn takes 25s
			return ProbeTurnOutput{SessionID: "s-warm", TotalInputTokens: 5000, CacheWriteTokens: 5000, TelemetryPresent: true}, nil
		}
		return ProbeTurnOutput{SessionID: in.SessionID, TotalInputTokens: 5020, CacheReadTokens: 4900, TelemetryPresent: true}, nil
	})
	prober := NewProber(runner)
	prober.NowFunc = nowFn
	prober.SleepFunc = func(_ context.Context, d time.Duration) error {
		advance(d)
		return nil
	}
	target := NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", "")
	res, err := prober.StartProbe(context.Background(), target, ProbeOptions{
		SmokeDelaySec:      15,
		AnchorsSec:         []int{120},
		ForceDeterministic: true,
	})
	tbFailIf(t, err != nil, "StartProbe failed: %v", err)
	tbFailIf(t, len(res.Observations) < 2, "expected 2 observations, got %d", len(res.Observations))
	// Smoke (15 + 25 = 40s) and Anchor (120 + 25 = 145s).
	tbFailIf(t, res.Observations[0].IdleSec != 40, "smoke IdleSec = %d, want 40 (15s sleep + 25s warm turn)", res.Observations[0].IdleSec)
	tbFailIf(t, res.Observations[1].IdleSec != 145, "anchor IdleSec = %d, want 145 (120s sleep + 25s warm turn)", res.Observations[1].IdleSec)
}

func TestProberSmokeOnlyDoesNotMarkProbed(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	defer clock.Close()
	runner := newSimulatedRunner(clock, 300*time.Second, true)
	prober := NewProber(runner)
	prober.NowFunc, prober.SleepFunc = clock.Now, clock.Sleep
	target := NormalizeTarget("agy", "google", "gemini-4-neon-medium", "")
	// All anchors <= SmokeDelaySec so zero post-smoke anchors run.
	res, err := prober.StartProbe(context.Background(), target, ProbeOptions{
		SmokeDelaySec: 15,
		AnchorsSec:    []int{10, 15},
	})
	tbFailIf(t, err != nil, "StartProbe failed: %v", err)
	tbFailIf(t, res.Profile.Status == StatusProbed, "smoke-only probe must not set StatusProbed, got %+v", res.Profile)
}

func TestBuildProbePromptForTargetGemini4Floor(t *testing.T) {
	t.Parallel()
	pDefault := BuildProbePrompt("nonce-default")
	tbFailIf(t, len(pDefault)/4 < 4600, "default BuildProbePrompt estTokens=%d, want >= 4600", len(pDefault)/4)

	gem4 := NormalizeTarget("agy", "google", "gemini-4-neon-medium", "")
	pGem4 := BuildProbePromptForTarget(gem4, "nonce-gem4")
	estGem4 := len(pGem4) / 4
	tbFailIf(t, estGem4 < 6600, "Gemini 4 probe prompt estTokens=%d, want >= 6600 (4096+2050+512)", estGem4)
}

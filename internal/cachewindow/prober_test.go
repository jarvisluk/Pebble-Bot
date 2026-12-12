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
	mu      sync.Mutex
	now     time.Time
	waiters []*clockWaiter
	notify  chan struct{}
	stop    chan struct{}
	done    chan struct{}
}

type clockWaiter struct {
	wakeAt time.Time
	ch     chan struct{}
	ctx    context.Context
}

func newVirtualClock(start time.Time) *virtualClock {
	c := &virtualClock{
		now:    start,
		notify: make(chan struct{}, 1),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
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
	w := &clockWaiter{
		wakeAt: c.now.Add(d),
		ch:     make(chan struct{}),
		ctx:    ctx,
	}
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
			if w.ctx.Err() == nil {
				active = append(active, w)
			}
		}
		c.waiters = active
		if len(c.waiters) == 0 {
			c.mu.Unlock()
			continue
		}

		earliest := c.waiters[0].wakeAt
		for _, w := range c.waiters[1:] {
			if w.wakeAt.Before(earliest) {
				earliest = w.wakeAt
			}
		}
		if earliest.After(c.now) {
			c.now = earliest
		}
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

	mu               sync.Mutex
	nextSession      int
	sessions         map[string]*simSession
	warmPrompts      map[string]int
	followUpDelays   []int
	flakeOnceAtDelay map[int]int
}

type simSession struct {
	lastActive time.Time
	promptSize int
}

func newSimulatedRunner(clock *virtualClock, ttl time.Duration, telemetrySupported bool) *simulatedProviderRunner {
	return &simulatedProviderRunner{
		clock:              clock,
		ttl:                ttl,
		telemetrySupported: telemetrySupported,
		sessions:           make(map[string]*simSession),
		warmPrompts:        make(map[string]int),
		flakeOnceAtDelay:   make(map[int]int),
	}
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
		r.sessions[sid] = &simSession{
			lastActive: now,
			promptSize: promptTokens,
		}
		if !r.telemetrySupported {
			return ProbeTurnOutput{
				SessionID:        sid,
				TelemetryPresent: false,
			}, nil
		}
		return ProbeTurnOutput{
			SessionID:        sid,
			TotalInputTokens: promptTokens,
			CacheReadTokens:  0,
			CacheWriteTokens: promptTokens,
			TelemetryPresent: true,
		}, nil
	}

	sess, ok := r.sessions[in.SessionID]
	if !ok {
		return ProbeTurnOutput{}, fmt.Errorf("unknown session %q", in.SessionID)
	}
	idle := now.Sub(sess.lastActive)
	idleSec := int(math.Round(idle.Seconds()))
	r.followUpDelays = append(r.followUpDelays, idleSec)
	sess.lastActive = now

	if !r.telemetrySupported {
		return ProbeTurnOutput{
			SessionID:        in.SessionID,
			TelemetryPresent: false,
		}, nil
	}

	totalIn := sess.promptSize + 20
	hit := idle <= r.ttl
	if hit && r.flakeOnceAtDelay[idleSec] > 0 {
		r.flakeOnceAtDelay[idleSec]--
		hit = false
	}

	if hit {
		return ProbeTurnOutput{
			SessionID:        in.SessionID,
			TotalInputTokens: totalIn,
			CacheReadTokens:  sess.promptSize - 50,
			CacheWriteTokens: 70,
			TelemetryPresent: true,
		}, nil
	}
	return ProbeTurnOutput{
		SessionID:        in.SessionID,
		TotalInputTokens: totalIn,
		CacheReadTokens:  0,
		CacheWriteTokens: totalIn,
		TelemetryPresent: true,
	}, nil
}

func TestBuildProbePromptProperties(t *testing.T) {
	t.Parallel()
	p1 := BuildProbePrompt("nonce-alpha")
	p1Again := BuildProbePrompt("nonce-alpha")
	p2 := BuildProbePrompt("nonce-beta")

	if p1 != p1Again {
		t.Fatal("BuildProbePrompt is not deterministic for identical nonce")
	}
	if p1 == p2 {
		t.Fatal("BuildProbePrompt collided for different nonces")
	}
	if !strings.Contains(p1, "Nonce: nonce-alpha") {
		t.Fatal("prompt missing nonce header")
	}
	if !strings.Contains(p1, "Do not call any tools. Reply with exactly: OK") {
		t.Fatal("prompt missing strict no-tool instruction")
	}
	estTokens := len(p1) / 4
	if estTokens < 3800 || estTokens > 5800 {
		t.Fatalf("estimated token length = %d (chars=%d), want ~4500", estTokens, len(p1))
	}
}

func TestProberConverges5MinuteTTLAndCancelsLongerAnchors(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	defer clock.Close()

	runner := newSimulatedRunner(clock, 300*time.Second, true)
	prober := NewProber(runner)
	prober.NowFunc = clock.Now
	prober.SleepFunc = clock.Sleep

	target := NormalizeTarget("pi", "openrouter", "anthropic/claude-sonnet-4-5", "")

	var phases []string
	var progMu sync.Mutex
	res, err := prober.StartProbe(context.Background(), target, ProbeOptions{
		OnProgress: func(p ProbeProgress) {
			progMu.Lock()
			phases = append(phases, p.Phase)
			progMu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("StartProbe failed: %v", err)
	}

	if res.Profile.Status != StatusProbed {
		t.Fatalf("status = %q, want %q", res.Profile.Status, StatusProbed)
	}
	if res.Profile.Key != "pi::openrouter::anthropic/claude-sonnet-4-5" {
		t.Fatalf("key = %q, unexpected", res.Profile.Key)
	}
	runner.mu.Lock()
	warmCount := runner.nextSession
	runner.mu.Unlock()
	if warmCount > 7 {
		t.Fatalf("expected staged bracketing to avoid warming Wave-2 anchors (warmCalls=%d, want <=7)", warmCount)
	}
	diff := math.Abs(float64(res.Profile.EstimatedTTLSec - 300))
	if diff > 30 {
		t.Fatalf("EstimatedTTLSec = %d, want within ±30s of 300s (bounds=[%d, %d])",
			res.Profile.EstimatedTTLSec, res.Profile.LowerBoundSec, res.Profile.UpperBoundSec)
	}

	runner.mu.Lock()
	delays := append([]int(nil), runner.followUpDelays...)
	uniquePrompts := len(runner.warmPrompts)
	runner.mu.Unlock()

	for _, d := range delays {
		if d > 360 {
			t.Fatalf("longer anchor %ds executed follow-up turn instead of being cancelled (delays=%v)", d, delays)
		}
	}
	if uniquePrompts < 6 {
		t.Fatalf("expected unique nonce per probe session, got %d unique prompts", uniquePrompts)
	}
	if len(phases) == 0 || phases[len(phases)-1] != ProbePhaseCompleted {
		t.Fatalf("unexpected progress phases: %v", phases)
	}
}

func TestProberConverges1HourTTL(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	defer clock.Close()

	runner := newSimulatedRunner(clock, 3600*time.Second, true)
	prober := NewProber(runner)
	prober.NowFunc = clock.Now
	prober.SleepFunc = clock.Sleep

	target := NormalizeTarget("claude", "", "", "claude-opus-4-6")
	res, err := prober.StartProbe(context.Background(), target, ProbeOptions{})
	if err != nil {
		t.Fatalf("StartProbe failed: %v", err)
	}

	if res.Profile.Status != StatusProbed {
		t.Fatalf("status = %q, want %q", res.Profile.Status, StatusProbed)
	}
	if res.Profile.LowerBoundSec < 3300 || res.Profile.UpperBoundSec > 3960 {
		t.Fatalf("bounds = [%d, %d], expected tight bracket around 3600s",
			res.Profile.LowerBoundSec, res.Profile.UpperBoundSec)
	}
	diff := math.Abs(float64(res.Profile.EstimatedTTLSec - 3600))
	if diff > 180 {
		t.Fatalf("EstimatedTTLSec = %d, want within ±180s of 3600s (bounds=[%d, %d])",
			res.Profile.EstimatedTTLSec, res.Profile.LowerBoundSec, res.Profile.UpperBoundSec)
	}
}

func TestProberFlakeGuardPreventsFalseCollapse(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	defer clock.Close()

	runner := newSimulatedRunner(clock, 300*time.Second, true)
	runner.flakeOnceAtDelay[240] = 1

	prober := NewProber(runner)
	prober.NowFunc = clock.Now
	prober.SleepFunc = clock.Sleep

	target := NormalizeTarget("pi", "anthropic", "claude-sonnet-4-5", "")
	res, err := prober.StartProbe(context.Background(), target, ProbeOptions{})
	if err != nil {
		t.Fatalf("StartProbe failed: %v", err)
	}

	if res.Profile.LowerBoundSec < 240 {
		t.Fatalf("LowerBoundSec = %d, flake guard failed to recover from 240s LRU flake (upper=%d)",
			res.Profile.LowerBoundSec, res.Profile.UpperBoundSec)
	}
	if res.Profile.UpperBoundSec <= 240 {
		t.Fatalf("UpperBoundSec = %d, collapsed to flaky midpoint 240s", res.Profile.UpperBoundSec)
	}
	diff := math.Abs(float64(res.Profile.EstimatedTTLSec - 300))
	if diff > 30 {
		t.Fatalf("EstimatedTTLSec = %d, want within ±30s of 300s", res.Profile.EstimatedTTLSec)
	}
}

func TestProberUnsupportedStopsAfterSmokeTest(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	defer clock.Close()

	runner := newSimulatedRunner(clock, 300*time.Second, false)
	prober := NewProber(runner)
	prober.NowFunc = clock.Now
	prober.SleepFunc = clock.Sleep

	target := NormalizeTarget("dsh", "", "", "deepseek-chat")
	res, err := prober.StartProbe(context.Background(), target, ProbeOptions{})
	if err != nil {
		t.Fatalf("StartProbe failed: %v", err)
	}
	if res.Profile.Status != StatusUnsupported {
		t.Fatalf("status = %q, want %q", res.Profile.Status, StatusUnsupported)
	}
	if len(res.Observations) != 1 {
		t.Fatalf("observations = %d, want exactly 1 (zero wasted probes)", len(res.Observations))
	}

	runner.mu.Lock()
	sessionCount := runner.nextSession
	runner.mu.Unlock()
	if sessionCount != 1 {
		t.Fatalf("created %d sessions, want exactly 1 for smoke test only", sessionCount)
	}
}

func TestProberContextCancellationAndDeduplication(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	release := make(chan struct{})

	var calls atomic.Int32
	blockingRunner := probeRunnerFunc(func(ctx context.Context, in ProbeTurnInput) (ProbeTurnOutput, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-ctx.Done():
			return ProbeTurnOutput{}, ctx.Err()
		case <-release:
			return ProbeTurnOutput{
				SessionID:        "s1",
				TotalInputTokens: 4500,
				CacheReadTokens:  4400,
				TelemetryPresent: true,
			}, nil
		}
	})

	prober := NewProber(blockingRunner)
	target := NormalizeTarget("codex", "", "", "gpt-5.3-codex")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	resCh := make(chan *ProbeResult, 1)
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

	if !prober.CancelProbe(target.Key()) {
		t.Fatal("CancelProbe returned false for running probe")
	}

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled StartProbe err = %v, want context.Canceled", err)
		}
		res := <-resCh
		if res == nil || !res.Cancelled {
			t.Fatalf("expected partial cancelled ProbeResult, got %+v", res)
		}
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
	prober.NowFunc = clock.Now
	prober.SleepFunc = clock.Sleep

	target := NormalizeTarget("opencode", "openrouter", "openai/gpt-5", "")
	res, err := prober.StartProbe(context.Background(), target, ProbeOptions{})
	if err != nil {
		t.Fatalf("StartProbe failed: %v", err)
	}
	if res.Profile.Status != StatusProbed {
		t.Fatalf("status = %q, want %q", res.Profile.Status, StatusProbed)
	}
	diff := math.Abs(float64(res.Profile.EstimatedTTLSec - 60))
	if diff > 20 {
		t.Fatalf("EstimatedTTLSec = %d, want within ±20s of 60s (bounds=[%d, %d])",
			res.Profile.EstimatedTTLSec, res.Profile.LowerBoundSec, res.Profile.UpperBoundSec)
	}
	runner.mu.Lock()
	delays := append([]int(nil), runner.followUpDelays...)
	runner.mu.Unlock()
	for _, d := range delays {
		if d > 120 {
			t.Fatalf("anchor %ds ran follow-up after 120s anchor missed (delays=%v)", d, delays)
		}
	}
}

func TestProberAllAnchorsHitExceedsMaxWindow(t *testing.T) {
	t.Parallel()
	clock := newVirtualClock(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	defer clock.Close()

	runner := newSimulatedRunner(clock, 7200*time.Second, true)
	prober := NewProber(runner)
	prober.NowFunc = clock.Now
	prober.SleepFunc = clock.Sleep

	target := NormalizeTarget("agy", "", "", "gemini-2.5-pro")
	res, err := prober.StartProbe(context.Background(), target, ProbeOptions{})
	if err != nil {
		t.Fatalf("StartProbe failed: %v", err)
	}
	if res.Profile.Status != StatusProbed {
		t.Fatalf("status = %q, want %q", res.Profile.Status, StatusProbed)
	}
	if res.Profile.LowerBoundSec != 3960 || res.Profile.UpperBoundSec != 0 || res.Profile.EstimatedTTLSec != 3960 {
		t.Fatalf("profile = %+v, want lower=3960 upper=0 est=3960", res.Profile)
	}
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
		p.NowFunc = clock.Now
		p.SleepFunc = clock.Sleep
		res, err := p.StartProbe(context.Background(), target, ProbeOptions{})
		if !errors.Is(err, ErrProbeSessionReset) {
			t.Fatalf("err = %v, want ErrProbeSessionReset (res=%+v)", err, res)
		}
		if res != nil && len(res.Observations) != 0 {
			t.Fatalf("must not record observation on session reset, got %+v", res.Observations)
		}
	})

	t.Run("aggregated multi-step follow-up fails instead of fake HIT", func(t *testing.T) {
		p := NewProber(probeRunnerFunc(func(_ context.Context, in ProbeTurnInput) (ProbeTurnOutput, error) {
			if in.SessionID == "" {
				return ProbeTurnOutput{SessionID: "sess-1", TotalInputTokens: 4500, TelemetryPresent: true}, nil
			}
			return ProbeTurnOutput{SessionID: "sess-1", TotalInputTokens: 9000, CacheReadTokens: 4500, TelemetryPresent: true, AggregatedOnly: true}, nil
		}))
		p.NowFunc = clock.Now
		p.SleepFunc = clock.Sleep
		res, err := p.StartProbe(context.Background(), target, ProbeOptions{})
		if !errors.Is(err, ErrProbeAggregatedTelemetry) {
			t.Fatalf("err = %v, want ErrProbeAggregatedTelemetry (res=%+v)", err, res)
		}
		if res != nil && len(res.Observations) != 0 {
			t.Fatalf("must not record observation on aggregated telemetry, got %+v", res.Observations)
		}
	})
}

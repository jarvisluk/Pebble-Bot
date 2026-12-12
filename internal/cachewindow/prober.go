package cachewindow

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	ProbePhaseStarting     = "starting"
	ProbePhaseSmoke        = "smoke"
	ProbePhaseBracketing   = "bracketing"
	ProbePhaseBinarySearch = "binary_search"
	ProbePhaseCompleted    = "completed"
	ProbePhaseUnsupported  = "unsupported"
	ProbePhaseCancelled    = "cancelled"
	ProbePhaseFailed       = "failed"

	DefaultSmokeDelaySec  = 15
	DefaultMaxBinarySteps = 4
	DefaultStepAlignSec   = 15
	DefaultMinBracketSec  = 30

	smokeMinCacheReadTokens = 500
	smokeMinHitRatio        = 0.35
	firstWaveAnchorCount    = 2
)

var DefaultAnchorDelaysSec = []int{120, 360, 960, 2160, 3960}

var ErrProbeAlreadyRunning = errors.New("probe already running for profile")

var ErrNilProbeRunner = errors.New("probe runner is nil")

var ErrProbeMissingSessionID = errors.New("probe warm turn did not return a session ID")

var ErrProbeSessionReset = errors.New("probe follow-up started a new session instead of resuming")

var ErrProbeAggregatedTelemetry = errors.New("probe turn returned multi-step aggregated telemetry")

type ProbeTurnInput struct {
	Target    Target
	SessionID string
	Prompt    string
}

type ProbeTurnOutput struct {
	SessionID        string
	TotalInputTokens int
	CacheReadTokens  int
	CacheWriteTokens int
	TelemetryPresent bool
	AggregatedOnly   bool
}

type ProbeRunner interface {
	RunProbeTurn(ctx context.Context, in ProbeTurnInput) (ProbeTurnOutput, error)
}

type ProbeOptions struct {
	SmokeDelaySec    int
	AnchorsSec       []int
	MaxBinarySteps   int
	StepAlignSec     int
	MinBracketSec    int
	EnableFlakeGuard *bool
	OnProgress       func(ProbeProgress)
}

type ProbeProgress struct {
	ProfileKey        string        `json:"profileKey"`
	Target            Target        `json:"target"`
	Phase             string        `json:"phase"`
	Step              int           `json:"step"`
	LowerBoundSec     int           `json:"lowerBoundSec"`
	UpperBoundSec     int           `json:"upperBoundSec"`
	EstimatedTTLSec   int           `json:"estimatedTtlSec"`
	LatestObservation *Observation  `json:"latestObservation,omitempty"`
	Status            string        `json:"status"`
	Elapsed           time.Duration `json:"elapsed"`
	Message           string        `json:"message,omitempty"`
}

type ProbeResult struct {
	Target       Target        `json:"target"`
	Profile      Profile       `json:"profile"`
	Observations []Observation `json:"observations"`
	Elapsed      time.Duration `json:"elapsed"`
	Cancelled    bool          `json:"cancelled,omitempty"`
}

type activeProbeEntry struct {
	cancel   context.CancelFunc
	progress ProbeProgress
}

type Prober struct {
	runner    ProbeRunner
	NowFunc   func() time.Time
	SleepFunc func(context.Context, time.Duration) error

	mu     sync.Mutex
	active map[string]*activeProbeEntry
}

func NewProber(runner ProbeRunner) *Prober {
	return &Prober{
		runner:    runner,
		NowFunc:   time.Now,
		SleepFunc: defaultSleep,
		active:    make(map[string]*activeProbeEntry),
	}
}

func (p *Prober) CancelProbe(profileKey string) bool {
	p.mu.Lock()
	entry, ok := p.active[profileKey]
	p.mu.Unlock()
	if !ok {
		return false
	}
	entry.cancel()
	return true
}

func (p *Prober) ActiveProbe(profileKey string) (ProbeProgress, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.active[profileKey]
	if !ok {
		return ProbeProgress{}, false
	}
	return cloneProgress(entry.progress), true
}

func (p *Prober) ActiveProbes() []ProbeProgress {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]ProbeProgress, 0, len(p.active))
	for _, entry := range p.active {
		out = append(out, cloneProgress(entry.progress))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ProfileKey < out[j].ProfileKey
	})
	return out
}

func (p *Prober) StartProbe(ctx context.Context, target Target, opts ProbeOptions) (*ProbeResult, error) {
	if p.runner == nil {
		return nil, ErrNilProbeRunner
	}

	target = canonicalizeTarget(target)
	key := target.Key()

	probeCtx, cancel := context.WithCancel(ctx)
	startTime := p.now()

	initProgress := ProbeProgress{
		ProfileKey: key,
		Target:     target,
		Phase:      ProbePhaseStarting,
		Status:     StatusUnknown,
	}

	p.mu.Lock()
	if p.active == nil {
		p.active = make(map[string]*activeProbeEntry)
	}
	if _, exists := p.active[key]; exists {
		p.mu.Unlock()
		cancel()
		return nil, ErrProbeAlreadyRunning
	}
	p.active[key] = &activeProbeEntry{
		cancel:   cancel,
		progress: initProgress,
	}
	p.mu.Unlock()

	defer func() {
		cancel()
		p.mu.Lock()
		delete(p.active, key)
		p.mu.Unlock()
	}()

	cfg := resolveProbeOptions(opts)
	runID := generateRunID()
	var observations []Observation
	stepCounter := 0

	emit := func(phase string, step, lo, hi int, latest *Observation, status, msg string) {
		est := 0
		if lo > 0 && hi > lo {
			est = (lo + hi) / 2
		} else if lo > 0 {
			est = lo
		}
		prog := ProbeProgress{
			ProfileKey:        key,
			Target:            target,
			Phase:             phase,
			Step:              step,
			LowerBoundSec:     lo,
			UpperBoundSec:     hi,
			EstimatedTTLSec:   est,
			LatestObservation: cloneObs(latest),
			Status:            status,
			Elapsed:           p.elapsed(startTime),
			Message:           msg,
		}
		p.mu.Lock()
		if entry, ok := p.active[key]; ok {
			entry.progress = cloneProgress(prog)
		}
		p.mu.Unlock()
		if cfg.onProgress != nil {
			cfg.onProgress(prog)
		}
	}

	cancelledResult := func(lo, hi int, err error) (*ProbeResult, error) {
		prof := RecomputeProfileForTarget(target, observations, p.now())
		emit(ProbePhaseCancelled, stepCounter, lo, hi, nil, prof.Status, "probe cancelled")
		return &ProbeResult{
			Target:       target,
			Profile:      prof,
			Observations: observations,
			Elapsed:      p.elapsed(startTime),
			Cancelled:    true,
		}, err
	}

	failedResult := func(lo, hi int, err error) (*ProbeResult, error) {
		prof := RecomputeProfileForTarget(target, observations, p.now())
		emit(ProbePhaseFailed, stepCounter, lo, hi, nil, prof.Status, err.Error())
		return &ProbeResult{
			Target:       target,
			Profile:      prof,
			Observations: observations,
			Elapsed:      p.elapsed(startTime),
		}, err
	}

	emit(ProbePhaseSmoke, 0, 0, 0, nil, StatusUnknown, fmt.Sprintf("running smoke test at %ds", cfg.smokeDelaySec))
	smokeObs, smokeOut, smokeRatio, err := p.runSingleProbe(probeCtx, target, makeNonce(runID, "smoke", 0), cfg.smokeDelaySec)
	if err != nil {
		if probeCtx.Err() != nil {
			return cancelledResult(0, 0, probeCtx.Err())
		}
		return failedResult(0, 0, err)
	}

	if !smokeOut.TelemetryPresent || smokeOut.CacheReadTokens < smokeMinCacheReadTokens || smokeRatio < smokeMinHitRatio {
		smokeObs.Hit = false
		observations = append(observations, smokeObs)
		prof := Profile{
			Key:            key,
			Harness:        target.Harness,
			Provider:       target.Provider,
			Model:          target.Model,
			Status:         StatusUnsupported,
			SampleCount:    len(observations),
			LastProbedAt:   p.now(),
			LastObservedAt: smokeObs.ObservedAt,
		}
		emit(ProbePhaseUnsupported, 0, 0, 0, &smokeObs, StatusUnsupported, "prompt cache telemetry unavailable or smoke test missed")
		return &ProbeResult{
			Target:       target,
			Profile:      prof,
			Observations: observations,
			Elapsed:      p.elapsed(startTime),
		}, nil
	}

	smokeObs.Hit = true
	observations = append(observations, smokeObs)
	lo := cfg.smokeDelaySec
	hi := 0
	emit(ProbePhaseSmoke, 0, lo, hi, &smokeObs, StatusLearning, fmt.Sprintf("smoke test hit at %ds", cfg.smokeDelaySec))

	anchors := filterAnchors(cfg.anchorsSec, cfg.smokeDelaySec)
	if len(anchors) > 0 {
		emit(ProbePhaseBracketing, stepCounter, lo, hi, nil, StatusLearning, fmt.Sprintf("probing %d bracket anchors", len(anchors)))

		type anchorOutcome struct {
			obs Observation
			err error
		}

		var waves [][]int
		if len(anchors) > firstWaveAnchorCount {
			waves = [][]int{anchors[:firstWaveAnchorCount], anchors[firstWaveAnchorCount:]}
		} else {
			waves = [][]int{anchors}
		}

		anchorIdx := 0
		var step1Err error
	waveLoop:
		for _, wave := range waves {
			anchorCancels := make([]context.CancelFunc, len(wave))
			anchorChs := make([]chan anchorOutcome, len(wave))
			var wg sync.WaitGroup

			for i, delaySec := range wave {
				aCtx, aCancel := context.WithCancel(probeCtx)
				anchorCancels[i] = aCancel
				ch := make(chan anchorOutcome, 1)
				anchorChs[i] = ch
				nonce := makeNonce(runID, "anchor", anchorIdx)
				anchorIdx++
				wg.Add(1)
				go func(ctx context.Context, n string, d int, out chan<- anchorOutcome) {
					defer wg.Done()
					obs, _, _, runErr := p.runSingleProbe(ctx, target, n, d)
					out <- anchorOutcome{obs: obs, err: runErr}
				}(aCtx, nonce, delaySec, ch)
			}

			cancelRemaining := func(fromIdx int) {
				for j := fromIdx; j < len(anchorCancels); j++ {
					anchorCancels[j]()
				}
			}

			bracketFound := false
			for i, delaySec := range wave {
				var res anchorOutcome
				select {
				case res = <-anchorChs[i]:
				case <-probeCtx.Done():
					cancelRemaining(0)
					wg.Wait()
					return cancelledResult(lo, hi, probeCtx.Err())
				}

				if res.err != nil {
					cancelRemaining(0)
					wg.Wait()
					if probeCtx.Err() != nil {
						return cancelledResult(lo, hi, probeCtx.Err())
					}
					step1Err = res.err
					break
				}

				stepCounter++
				observations = append(observations, res.obs)
				if res.obs.Hit {
					lo = delaySec
					emit(ProbePhaseBracketing, stepCounter, lo, hi, &res.obs, StatusLearning, fmt.Sprintf("anchor %ds hit", delaySec))
					continue
				}

				hi = delaySec
				bracketFound = true
				cancelRemaining(i + 1)
				emit(ProbePhaseBracketing, stepCounter, lo, hi, &res.obs, StatusLearning, fmt.Sprintf("anchor %ds missed, cancelling longer anchors", delaySec))
				break
			}

			cancelRemaining(0)
			wg.Wait()

			if step1Err != nil || bracketFound {
				break waveLoop
			}
		}

		if step1Err != nil {
			return failedResult(lo, hi, step1Err)
		}
	}

	binarySteps := 0
	retried := make(map[int]bool)

	for hi > lo && (hi-lo) > maxInt(cfg.minBracketSec, lo/10) && binarySteps < cfg.maxBinarySteps {
		if probeCtx.Err() != nil {
			return cancelledResult(lo, hi, probeCtx.Err())
		}

		mid := alignMidpoint(lo, hi, cfg.stepAlignSec)
		if mid <= lo || mid >= hi {
			break
		}

		binarySteps++
		stepCounter++
		emit(ProbePhaseBinarySearch, stepCounter, lo, hi, nil, StatusLearning, fmt.Sprintf("probing midpoint %ds", mid))

		obs, _, _, err := p.runSingleProbe(probeCtx, target, makeNonce(runID, "bin", binarySteps), mid)
		if err != nil {
			if probeCtx.Err() != nil {
				return cancelledResult(lo, hi, probeCtx.Err())
			}
			return failedResult(lo, hi, err)
		}
		observations = append(observations, obs)

		if obs.Hit {
			lo = mid
			emit(ProbePhaseBinarySearch, stepCounter, lo, hi, &obs, StatusLearning, fmt.Sprintf("midpoint %ds hit", mid))
			continue
		}

		if cfg.enableFlakeGuard && !retried[mid] && (mid-lo) <= (hi-lo)/2 && binarySteps < cfg.maxBinarySteps {
			retried[mid] = true
			binarySteps++
			stepCounter++
			emit(ProbePhaseBinarySearch, stepCounter, lo, hi, &obs, StatusLearning, fmt.Sprintf("midpoint %ds missed, running flake-guard confirmation", mid))

			confirmObs, _, _, cErr := p.runSingleProbe(probeCtx, target, makeNonce(runID, "confirm", binarySteps), mid)
			if cErr != nil {
				if probeCtx.Err() != nil {
					return cancelledResult(lo, hi, probeCtx.Err())
				}
				return failedResult(lo, hi, cErr)
			}
			observations = append(observations, confirmObs)

			if confirmObs.Hit {
				lo = mid
				emit(ProbePhaseBinarySearch, stepCounter, lo, hi, &confirmObs, StatusLearning, fmt.Sprintf("flake-guard confirmation at %ds hit", mid))
				continue
			}

			hi = mid
			emit(ProbePhaseBinarySearch, stepCounter, lo, hi, &confirmObs, StatusLearning, fmt.Sprintf("flake-guard confirmation at %ds missed", mid))
			continue
		}

		hi = mid
		emit(ProbePhaseBinarySearch, stepCounter, lo, hi, &obs, StatusLearning, fmt.Sprintf("midpoint %ds missed", mid))
	}

	prof := RecomputeProfileForTarget(target, observations, p.now())
	prof.Status = StatusProbed
	emit(ProbePhaseCompleted, stepCounter, prof.LowerBoundSec, prof.UpperBoundSec, nil, prof.Status, "probe completed")

	return &ProbeResult{
		Target:       target,
		Profile:      prof,
		Observations: observations,
		Elapsed:      p.elapsed(startTime),
	}, nil
}

func (p *Prober) runSingleProbe(ctx context.Context, target Target, nonce string, delaySec int) (Observation, ProbeTurnOutput, float64, error) {
	warmPrompt := BuildProbePrompt(nonce)
	warmOut, err := p.runner.RunProbeTurn(ctx, ProbeTurnInput{
		Target:    target,
		SessionID: "",
		Prompt:    warmPrompt,
	})
	if err != nil {
		return Observation{}, ProbeTurnOutput{}, 0, err
	}
	warmSID := strings.TrimSpace(warmOut.SessionID)
	if warmSID == "" {
		return Observation{}, ProbeTurnOutput{}, 0, ErrProbeMissingSessionID
	}

	if delaySec > 0 {
		if err := p.sleep(ctx, time.Duration(delaySec)*time.Second); err != nil {
			return Observation{}, ProbeTurnOutput{}, 0, err
		}
	}

	probeOut, err := p.runner.RunProbeTurn(ctx, ProbeTurnInput{
		Target:    target,
		SessionID: warmSID,
		Prompt:    ProbeFollowUpPrompt,
	})
	if err != nil {
		return Observation{}, ProbeTurnOutput{}, 0, err
	}
	if followSID := strings.TrimSpace(probeOut.SessionID); followSID != "" && followSID != warmSID {
		return Observation{}, ProbeTurnOutput{}, 0, fmt.Errorf("%w (warm=%s, followUp=%s)", ErrProbeSessionReset, warmSID, followSID)
	}
	if probeOut.AggregatedOnly {
		return Observation{}, ProbeTurnOutput{}, 0, ErrProbeAggregatedTelemetry
	}

	prevTokens := warmOut.TotalInputTokens
	if prevTokens <= 0 {
		prevTokens = probeOut.TotalInputTokens
	}
	_, hit, hitRatio := ClassifyHit(
		prevTokens,
		probeOut.TotalInputTokens,
		probeOut.CacheReadTokens,
		probeOut.CacheWriteTokens,
		probeOut.TelemetryPresent,
	)

	contextTokens := probeOut.TotalInputTokens
	if prevTokens > contextTokens {
		contextTokens = prevTokens
	}

	obs := Observation{
		Source:           SourceProbe,
		IdleSec:          delaySec,
		Hit:              hit,
		ContextTokens:    contextTokens,
		CacheReadTokens:  probeOut.CacheReadTokens,
		CacheWriteTokens: probeOut.CacheWriteTokens,
		ObservedAt:       p.now(),
	}
	return obs, probeOut, hitRatio, nil
}

func (p *Prober) now() time.Time {
	if p.NowFunc != nil {
		return p.NowFunc()
	}
	return time.Now()
}

func (p *Prober) elapsed(start time.Time) time.Duration {
	d := p.now().Sub(start)
	if d < 0 {
		return 0
	}
	return d
}

func (p *Prober) sleep(ctx context.Context, d time.Duration) error {
	if p.SleepFunc != nil {
		return p.SleepFunc(ctx, d)
	}
	return defaultSleep(ctx, d)
}

func defaultSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type resolvedProbeOptions struct {
	smokeDelaySec    int
	anchorsSec       []int
	maxBinarySteps   int
	stepAlignSec     int
	minBracketSec    int
	enableFlakeGuard bool
	onProgress       func(ProbeProgress)
}

func resolveProbeOptions(opts ProbeOptions) resolvedProbeOptions {
	smoke := opts.SmokeDelaySec
	if smoke <= 0 {
		smoke = DefaultSmokeDelaySec
	}
	anchors := opts.AnchorsSec
	if len(anchors) == 0 {
		anchors = append([]int(nil), DefaultAnchorDelaysSec...)
	} else {
		anchors = append([]int(nil), anchors...)
	}
	maxSteps := opts.MaxBinarySteps
	if maxSteps <= 0 {
		maxSteps = DefaultMaxBinarySteps
	}
	align := opts.StepAlignSec
	if align <= 0 {
		align = DefaultStepAlignSec
	}
	minBracket := opts.MinBracketSec
	if minBracket <= 0 {
		minBracket = DefaultMinBracketSec
	}
	flakeGuard := true
	if opts.EnableFlakeGuard != nil {
		flakeGuard = *opts.EnableFlakeGuard
	}
	return resolvedProbeOptions{
		smokeDelaySec:    smoke,
		anchorsSec:       anchors,
		maxBinarySteps:   maxSteps,
		stepAlignSec:     align,
		minBracketSec:    minBracket,
		enableFlakeGuard: flakeGuard,
		onProgress:       opts.OnProgress,
	}
}

func filterAnchors(anchors []int, minExclusive int) []int {
	sorted := append([]int(nil), anchors...)
	sort.Ints(sorted)
	out := make([]int, 0, len(sorted))
	prev := minExclusive
	for _, a := range sorted {
		if a > prev {
			out = append(out, a)
			prev = a
		}
	}
	return out
}

func alignMidpoint(lo, hi, step int) int {
	raw := (lo + hi) / 2
	if step <= 1 {
		return raw
	}
	floored := (raw / step) * step
	if floored > lo && floored < hi {
		return floored
	}
	ceiled := floored + step
	if ceiled > lo && ceiled < hi {
		return ceiled
	}
	return raw
}

func canonicalizeTarget(t Target) Target {
	return Target{
		Harness:  normalizeSegment(t.Harness, defaultHarness),
		Provider: normalizeSegment(t.Provider, defaultProvider),
		Model:    normalizeSegment(t.Model, defaultModel),
	}
}

func generateRunID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("run-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func makeNonce(runID, stage string, idx int) string {
	return fmt.Sprintf("pebble-probe-%s-%s-%d", runID, stage, idx)
}

func cloneObs(o *Observation) *Observation {
	if o == nil {
		return nil
	}
	cp := *o
	return &cp
}

func cloneProgress(p ProbeProgress) ProbeProgress {
	p.LatestObservation = cloneObs(p.LatestObservation)
	return p
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

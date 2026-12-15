package cachewindow

import (
	"math"
	"sort"
	"time"
)

const (
	SourcePassive = "passive"
	SourceProbe   = "probe"

	StatusUnknown     = "unknown"
	StatusLearning    = "learning"
	StatusProbed      = "probed"
	StatusUnsupported = "unsupported"

	MinClassifyContextTokens     = 2048
	MinClassifyMissContextTokens = 4096
	MinClassifyCacheRead         = 512
	MinClassifyHitRatio          = 0.35

	DefaultFallbackTTLSec = 300
	MinEffectiveTTLSec    = 60

	passiveWeight   = 1.0
	probeWeight     = 2.0
	passiveHalfLife = 14 * 24 * time.Hour
	probeHalfLife   = 30 * 24 * time.Hour

	hitAsymmetry = 2.5

	minSupportWeight = 0.15

	unsupportedShortIdleSec  = 30
	unsupportedMinMissWeight = 2.5
	unsupportedMinSessions   = 2
	upperBoundMinSessions    = 2
	unsupportedExpiry        = 7 * 24 * time.Hour

	keepCachedCostFactor       = 0.10
	missWriteCostFactor        = 1.25
	uncertainRotateProb        = 0.55
	confirmedSavingsMultiplier = 1.6
	unsupportedSavingsMult     = 2.0
	unlearnedSavingsMultiplier = 2.5
	guardedSavingsMultiplier   = 2.5
)

type Observation struct {
	Source           string    `json:"source"`
	SessionID        string    `json:"sessionId,omitempty"`
	IdleSec          int       `json:"idleSec"`
	Hit              bool      `json:"hit"`
	ContextTokens    int       `json:"contextTokens"`
	CacheReadTokens  int       `json:"cacheReadTokens"`
	CacheWriteTokens int       `json:"cacheWriteTokens"`
	ObservedAt       time.Time `json:"observedAt"`
}

type Profile struct {
	Key             string    `json:"key"`
	Harness         string    `json:"harness"`
	Provider        string    `json:"provider"`
	Model           string    `json:"model"`
	Status          string    `json:"status"`
	LowerBoundSec   int       `json:"lowerBoundSec"`
	UpperBoundSec   int       `json:"upperBoundSec"`
	EstimatedTTLSec int       `json:"estimatedTtlSec"`
	Confidence      float64   `json:"confidence"`
	SampleCount     int       `json:"sampleCount"`
	LastProbedAt    time.Time `json:"lastProbedAt,omitempty"`
	LastObservedAt  time.Time `json:"lastObservedAt,omitempty"`
}

type RotationInput struct {
	Target               Target
	Profile              Profile
	IdleSec              int
	CurrentContextTokens int
	ContextWindowTokens  int
	EstSeedTokens        int
	MinRotateTokens      int
	FallbackTTLSec       int
	SessionCacheTTLSec   int
	ManualTTLSec         int
	AutoRotateEnabled    bool
	WarmBloatRotate      bool
	SupportsCompact      bool
	CompactLowGain       bool
	ExplorationDue       bool
	ShortFollowUpGuard   bool
	ActiveSubtasks       bool
}

type RotationDecision struct {
	ShouldRotate    bool    `json:"shouldRotate"`
	Reason          string  `json:"reason"`
	IdleSec         int     `json:"idleSec"`
	EffectiveTTLSec int     `json:"effectiveTtlSec"`
	TTLSource       string  `json:"ttlSource,omitempty"`
	HitProb         float64 `json:"hitProb"`
	UsedExploration bool    `json:"usedExploration,omitempty"`
}

type Estimator struct{}

func NewEstimator() *Estimator {
	return &Estimator{}
}

func (e *Estimator) ClassifyHit(prevContextTokens, totalInputTokens, cacheReadTokens, cacheWriteTokens int, telemetrySupported bool) (usable bool, hit bool, hitRatio float64) {
	return ClassifyHit(prevContextTokens, totalInputTokens, cacheReadTokens, cacheWriteTokens, telemetrySupported)
}

func (e *Estimator) RecomputeProfile(obs []Observation, now time.Time) Profile {
	return RecomputeProfile(obs, now)
}

func (e *Estimator) RecomputeProfileForTarget(target Target, obs []Observation, now time.Time) Profile {
	return RecomputeProfileForTarget(target, obs, now)
}

func (e *Estimator) HitProbability(p Profile, idleSec int, fallbackTTLSec int) float64 {
	return HitProbability(p, idleSec, fallbackTTLSec)
}

func (e *Estimator) DecideRotation(in RotationInput) RotationDecision {
	return DecideRotation(in)
}

func ClassifyHit(prevContextTokens, totalInputTokens, cacheReadTokens, cacheWriteTokens int, telemetrySupported bool) (usable bool, hit bool, hitRatio float64) {
	if !telemetrySupported || prevContextTokens < MinClassifyContextTokens || totalInputTokens < MinClassifyContextTokens {
		return false, false, 0
	}
	if cacheReadTokens < 0 {
		cacheReadTokens = 0
	}
	if cacheWriteTokens < 0 {
		cacheWriteTokens = 0
	}
	denom := totalInputTokens
	if prevContextTokens < denom {
		denom = prevContextTokens
	}
	hitRatio = float64(cacheReadTokens) / float64(denom)
	if hitRatio > 1.0 {
		hitRatio = 1.0
	}
	if cacheReadTokens == 0 {
		if cacheWriteTokens == 0 && (prevContextTokens < MinClassifyMissContextTokens || totalInputTokens < MinClassifyMissContextTokens) {
			return false, false, 0
		}
		return true, false, 0
	}
	hit = cacheReadTokens >= MinClassifyCacheRead && hitRatio >= MinClassifyHitRatio
	return true, hit, hitRatio
}

type weightedObs struct {
	obs    Observation
	weight float64
}

func RecomputeProfileForTarget(target Target, obs []Observation, now time.Time) Profile {
	p := RecomputeProfile(obs, now)
	p.Key = target.Key()
	p.Harness = target.Harness
	p.Provider = target.Provider
	p.Model = target.Model
	return p
}

func RecomputeProfile(obs []Observation, now time.Time) Profile {
	if len(obs) == 0 {
		return Profile{Status: StatusUnknown}
	}
	if now.IsZero() {
		now = time.Now()
	}

	items := make([]weightedObs, 0, len(obs))
	var (
		totalWeight    float64
		hasProbe       bool
		lastProbedAt   time.Time
		lastObservedAt time.Time
	)

	for _, o := range obs {
		if o.IdleSec < 0 {
			continue
		}
		w := observationWeight(o, now)
		items = append(items, weightedObs{obs: o, weight: w})
		totalWeight += w
		if o.Source == SourceProbe {
			hasProbe = true
			if o.ObservedAt.After(lastProbedAt) {
				lastProbedAt = o.ObservedAt
			}
		}
		if o.ObservedAt.After(lastObservedAt) {
			lastObservedAt = o.ObservedAt
		}
	}

	if len(items) == 0 {
		return Profile{Status: StatusUnknown}
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].obs.IdleSec != items[j].obs.IdleSec {
			return items[i].obs.IdleSec < items[j].obs.IdleSec
		}
		return items[i].obs.ObservedAt.Before(items[j].obs.ObservedAt)
	})

	lowerBound := computeLowerBound(items)
	upperBound := computeUpperBound(items, lowerBound)

	if lowerBound == 0 && isUnsupportedObservations(items, now) {
		return Profile{
			Status:         StatusUnsupported,
			SampleCount:    len(items),
			LastProbedAt:   lastProbedAt,
			LastObservedAt: lastObservedAt,
		}
	}

	estimatedTTL := computeEstimatedTTL(items, lowerBound, upperBound)
	confidence := computeConfidence(items, totalWeight, lowerBound, upperBound, estimatedTTL, hasProbe)

	status := StatusLearning
	if hasProbe && lowerBound > 0 {
		status = StatusProbed
	}

	return Profile{
		Status:          status,
		LowerBoundSec:   lowerBound,
		UpperBoundSec:   upperBound,
		EstimatedTTLSec: estimatedTTL,
		Confidence:      confidence,
		SampleCount:     len(items),
		LastProbedAt:    lastProbedAt,
		LastObservedAt:  lastObservedAt,
	}
}

func isUnsupportedObservations(items []weightedObs, now time.Time) bool {
	var (
		hasProbeSmokeMiss bool
		shortMissWeight   float64
		latestProbeSmoke  time.Time
		latestShortMiss   time.Time
		latestHit         time.Time
		hasSessionTags    bool
		missSessions      = make(map[string]struct{})
	)
	for _, it := range items {
		if it.obs.Hit {
			if it.obs.ObservedAt.After(latestHit) {
				latestHit = it.obs.ObservedAt
			}
			continue
		}
		if it.obs.IdleSec <= unsupportedShortIdleSec {
			if !now.IsZero() && !it.obs.ObservedAt.IsZero() && now.Sub(it.obs.ObservedAt) > unsupportedExpiry {
				continue
			}
			shortMissWeight += it.weight
			if it.obs.ObservedAt.After(latestShortMiss) {
				latestShortMiss = it.obs.ObservedAt
			}
			if it.obs.Source == SourceProbe && it.weight >= minSupportWeight {
				hasProbeSmokeMiss = true
				if it.obs.ObservedAt.After(latestProbeSmoke) {
					latestProbeSmoke = it.obs.ObservedAt
				}
			} else if sid := cleanToken(it.obs.SessionID); sid != "" {
				hasSessionTags = true
				missSessions[sid] = struct{}{}
			}
		}
	}
	if hasProbeSmokeMiss && !latestHit.After(latestProbeSmoke) {
		return true
	}
	if shortMissWeight < unsupportedMinMissWeight {
		return false
	}
	if hasSessionTags && len(missSessions) < unsupportedMinSessions {
		return false
	}
	if !now.IsZero() && !latestShortMiss.IsZero() && now.Sub(latestShortMiss) > unsupportedExpiry {
		return false
	}
	return true
}

func observationWeight(o Observation, now time.Time) float64 {
	base := passiveWeight
	halfLife := passiveHalfLife
	if o.Source == SourceProbe {
		base = probeWeight
		halfLife = probeHalfLife
	}
	if o.ObservedAt.IsZero() {
		return base
	}
	age := now.Sub(o.ObservedAt)
	if age <= 0 {
		return base
	}
	return base * math.Pow(0.5, age.Hours()/halfLife.Hours())
}

func computeLowerBound(items []weightedObs) int {
	var hitTimes []int
	var maxHitWeight float64
	for _, it := range items {
		if it.obs.Hit && it.obs.IdleSec > 0 {
			hitTimes = append(hitTimes, it.obs.IdleSec)
			if it.weight > maxHitWeight {
				maxHitWeight = it.weight
			}
		}
	}
	if len(hitTimes) == 0 || maxHitWeight <= 0 {
		return 0
	}

	minReq := minSupportWeight
	if maxHitWeight < minReq {
		minReq = maxHitWeight * 0.5
	}

	best := 0
	seen := -1
	for i := len(hitTimes) - 1; i >= 0; i-- {
		t := hitTimes[i]
		if t == seen {
			continue
		}
		seen = t

		var hitAtOrAbove, missAtOrBelow float64
		for _, it := range items {
			if it.obs.Hit && it.obs.IdleSec >= t {
				hitAtOrAbove += it.weight
			} else if !it.obs.Hit && it.obs.IdleSec <= t {
				missAtOrBelow += it.weight
			}
		}

		if hitAtOrAbove >= minReq && hitAtOrAbove*hitAsymmetry >= missAtOrBelow {
			best = t
			break
		}
	}
	return best
}

func computeUpperBound(items []weightedObs, lowerBound int) int {
	var missTimes []int
	var totalMissAbove float64
	hasProbeMissAbove := false
	hasTaggedPassiveAbove := false
	passiveSessionsAbove := make(map[string]struct{})

	for _, it := range items {
		if !it.obs.Hit && it.obs.IdleSec > lowerBound {
			missTimes = append(missTimes, it.obs.IdleSec)
			totalMissAbove += it.weight
			if it.obs.Source == SourceProbe {
				hasProbeMissAbove = true
			} else if sid := cleanToken(it.obs.SessionID); sid != "" {
				hasTaggedPassiveAbove = true
				passiveSessionsAbove[sid] = struct{}{}
			}
		}
	}
	if len(missTimes) == 0 || totalMissAbove <= 0 {
		return 0
	}
	if !hasProbeMissAbove && hasTaggedPassiveAbove && len(passiveSessionsAbove) < upperBoundMinSessions {
		return 0
	}

	minReq := minSupportWeight
	if totalMissAbove < minReq {
		minReq = totalMissAbove * 0.5
	}

	var cumWeight float64
	seenSessions := make(map[string]struct{})
	for _, it := range items {
		if it.obs.Hit || it.obs.IdleSec <= lowerBound {
			continue
		}
		cumWeight += it.weight
		if sid := cleanToken(it.obs.SessionID); sid != "" && it.obs.Source != SourceProbe {
			seenSessions[sid] = struct{}{}
		}
		if cumWeight >= minReq {
			if !hasProbeMissAbove && hasTaggedPassiveAbove && len(seenSessions) < upperBoundMinSessions {
				continue
			}
			return it.obs.IdleSec
		}
	}
	return missTimes[0]
}

func computeEstimatedTTL(items []weightedObs, lowerBound, upperBound int) int {
	switch {
	case lowerBound > 0 && upperBound > lowerBound:
		return fitLogisticMidpoint(items, lowerBound, upperBound)
	case lowerBound > 0 && upperBound == 0:
		return lowerBound
	default:
		return 0
	}
}

func fitLogisticMidpoint(items []weightedObs, lowerBound, upperBound int) int {
	lo := float64(lowerBound)
	hi := float64(upperBound)
	span := hi - lo
	mid := (lo + hi) / 2.0
	k := 4.0 / math.Max(span, 30.0)
	reg := 0.05 * k / math.Max(span, 30.0)

	grad := func(T float64) float64 {
		g := reg * (T - mid)
		for _, it := range items {
			if !it.obs.Hit && it.obs.IdleSec <= lowerBound {
				continue
			}
			w := it.weight
			t := float64(it.obs.IdleSec)
			p := sigmoid(-k * (t - T))
			if it.obs.Hit {
				g -= w * k * (1.0 - p)
			} else {
				g += w * k * p
			}
		}
		return g
	}

	if grad(lo) >= 0 {
		return lowerBound
	}
	if grad(hi) <= 0 {
		return upperBound
	}

	a, b := lo, hi
	for i := 0; i < 40; i++ {
		m := (a + b) / 2.0
		if grad(m) < 0 {
			a = m
		} else {
			b = m
		}
	}
	t50 := int(math.Round((a + b) / 2.0))
	if t50 < lowerBound {
		return lowerBound
	}
	if t50 > upperBound {
		return upperBound
	}
	return t50
}

func computeConfidence(items []weightedObs, totalWeight float64, lowerBound, upperBound, estimatedTTL int, hasProbe bool) float64 {
	if len(items) == 0 || totalWeight <= 0 {
		return 0
	}
	sampleScore := 1.0 - math.Exp(-totalWeight/6.0)

	var conf float64
	if lowerBound > 0 && upperBound > lowerBound {
		denom := float64(estimatedTTL)
		if denom < 1 {
			denom = float64(lowerBound+upperBound) / 2.0
		}
		relGap := float64(upperBound-lowerBound) / denom
		tightness := 1.0 / (1.0 + 2.0*relGap)
		conf = 0.35*sampleScore + 0.65*tightness
		if totalWeight < 2.0 {
			conf *= 0.5 + 0.25*totalWeight
		}
	} else if lowerBound > 0 || upperBound > 0 {
		capVal := 0.55
		if hasProbe && lowerBound >= 3600 {
			capVal = 0.65
		}
		conf = capVal * sampleScore
	}

	if conf < 0 {
		return 0
	}
	if conf > 1.0 {
		return 1.0
	}
	return math.Round(conf*1000) / 1000
}

func HitProbability(p Profile, idleSec int, fallbackTTLSec int) float64 {
	if idleSec <= 0 {
		return 1.0
	}
	if p.Status == StatusUnsupported {
		return 0.0
	}
	fallback := fallbackTTLSec
	if fallback <= 0 {
		fallback = DefaultFallbackTTLSec
	}

	var t50, k float64
	switch {
	case p.LowerBoundSec > 0 && p.UpperBoundSec > p.LowerBoundSec:
		if p.EstimatedTTLSec > 0 {
			t50 = float64(p.EstimatedTTLSec)
		} else {
			t50 = float64(p.LowerBoundSec+p.UpperBoundSec) / 2.0
		}
		span := float64(p.UpperBoundSec - p.LowerBoundSec)
		k = 4.0 / math.Max(span, 30.0)

	case p.LowerBoundSec > 0 && p.UpperBoundSec == 0:
		eff := p.EstimatedTTLSec
		if eff < p.LowerBoundSec {
			eff = p.LowerBoundSec
		}
		if fallback > eff {
			eff = fallback
		}
		t50 = float64(eff)
		if t50 <= float64(p.LowerBoundSec) {
			t50 = float64(p.LowerBoundSec) * 1.25
		}
		k = 4.0 / math.Max(t50*0.5, 60.0)

	default:
		t50 = float64(fallback)
		k = 4.0 / math.Max(t50*0.5, 60.0)
	}

	return sigmoid(-k * (float64(idleSec) - t50))
}

func EffectiveTTL(p Profile, fallbackTTLSec int) int {
	return effectiveTTLForProfile(p, fallbackTTLSec)
}

func effectiveTTLForProfile(p Profile, fallbackTTLSec int) int {
	fallback := fallbackTTLSec
	if fallback <= 0 {
		fallback = DefaultFallbackTTLSec
	}
	if p.Status == StatusUnsupported || p.LowerBoundSec <= 0 {
		return fallback
	}
	minFloor := MinEffectiveTTLSec
	if fallback < minFloor {
		minFloor = fallback
	}
	var eff int
	switch {
	case p.LowerBoundSec > 0 && p.UpperBoundSec > p.LowerBoundSec:
		if p.EstimatedTTLSec > 0 {
			eff = p.EstimatedTTLSec
		} else {
			eff = (p.LowerBoundSec + p.UpperBoundSec) / 2
		}
	default:
		eff = p.EstimatedTTLSec
		if eff < p.LowerBoundSec {
			eff = p.LowerBoundSec
		}
		if fallback > eff {
			eff = fallback
		}
	}
	if eff < minFloor {
		eff = minFloor
	}
	return eff
}

func DecideRotation(in RotationInput) RotationDecision {
	resolved := ResolveTTL(ResolveTTLInput{
		Target:             in.Target,
		Profile:            in.Profile,
		SessionCacheTTLSec: in.SessionCacheTTLSec,
		ManualTTLSec:       in.ManualTTLSec,
		FallbackTTLSec:     in.FallbackTTLSec,
	})
	effTTL := resolved.TTLSec
	explicitTTL := resolved.Source == TTLSourceManual || resolved.Source == TTLSourceResponse1h
	hitProb := HitProbability(in.Profile, in.IdleSec, effTTL)
	if explicitTTL {
		hitProb = HitProbability(Profile{}, in.IdleSec, effTTL)
	}
	if resolved.Source == TTLSourceResponse1h && in.IdleSec < effTTL {
		hitProb = 0.95
	}

	decision := func(rotate bool, reason string) RotationDecision {
		return RotationDecision{
			ShouldRotate:    rotate,
			Reason:          reason,
			IdleSec:         in.IdleSec,
			EffectiveTTLSec: effTTL,
			TTLSource:       resolved.Source,
			HitProb:         hitProb,
		}
	}

	if !in.AutoRotateEnabled {
		return decision(false, "auto_rotate_disabled")
	}

	canWarmRotate := in.WarmBloatRotate && (!in.SupportsCompact || in.CompactLowGain)
	if canWarmRotate && in.ContextWindowTokens > 0 && in.CurrentContextTokens >= in.ContextWindowTokens*WarmWindowLimitPct/100 {
		if in.CurrentContextTokens >= in.MinRotateTokens && (in.EstSeedTokens <= 0 || in.CurrentContextTokens >= int(math.Ceil(float64(in.EstSeedTokens)*confirmedSavingsMultiplier))) {
			return decision(true, "warm_window_limit")
		}
	}

	if in.IdleSec <= 0 {
		if canWarmRotate && warmBloatPaysOff(in.CurrentContextTokens, in.EstSeedTokens, in.MinRotateTokens, resolved.ReadCostFactor, resolved.WriteCostFactor) {
			return decision(true, "warm_bloat_cost")
		}
		return decision(false, "active_session")
	}
	if in.CurrentContextTokens < in.MinRotateTokens {
		return decision(false, "below_min_rotate_tokens")
	}

	if resolved.Source == TTLSourceResponse1h && in.IdleSec < effTTL {
		if canWarmRotate && warmBloatPaysOff(in.CurrentContextTokens, in.EstSeedTokens, in.MinRotateTokens, resolved.ReadCostFactor, resolved.WriteCostFactor) {
			return decision(true, "warm_bloat_cost")
		}
		return decision(false, "cache_hot_response_ttl")
	}

	if !explicitTTL && in.Profile.LowerBoundSec > 0 && in.IdleSec < in.Profile.LowerBoundSec {
		if canWarmRotate && warmBloatPaysOff(in.CurrentContextTokens, in.EstSeedTokens, in.MinRotateTokens, resolved.ReadCostFactor, resolved.WriteCostFactor) {
			return decision(true, "warm_bloat_cost")
		}
		return decision(false, "cache_hot_lower_bound")
	}

	if !resolved.TelemetrySupported && !explicitTTL && resolved.Source != TTLSourceProbed {
		if canWarmRotate && warmBloatPaysOff(in.CurrentContextTokens, in.EstSeedTokens, in.MinRotateTokens, resolved.ReadCostFactor, resolved.WriteCostFactor) {
			return decision(true, "warm_bloat_cost")
		}
		return decision(false, "telemetry_unsupported")
	}

	requiredMult := confirmedSavingsMultiplier
	if !explicitTTL {
		switch {
		case in.Profile.Status == StatusUnsupported:
			requiredMult = unsupportedSavingsMult
		case in.Profile.UpperBoundSec == 0:
			requiredMult = unlearnedSavingsMultiplier
		}
	}
	if (in.ShortFollowUpGuard || in.ActiveSubtasks) && in.IdleSec < effTTL*3/2 && requiredMult < guardedSavingsMultiplier {
		requiredMult = guardedSavingsMultiplier
	}
	if in.EstSeedTokens > 0 && in.CurrentContextTokens < int(math.Ceil(float64(in.EstSeedTokens)*requiredMult)) {
		return decision(false, "insufficient_token_savings")
	}

	if in.IdleSec >= effTTL {
		needsExploration := in.ExplorationDue &&
			!explicitTTL &&
			in.Profile.Status != StatusProbed &&
			in.Profile.Status != StatusUnsupported &&
			in.Profile.UpperBoundSec == 0 &&
			in.CurrentContextTokens < ExplorationMaxContextToken &&
			in.IdleSec <= effTTL*4
		if needsExploration {
			d := decision(false, "skipped_for_ttl_exploration")
			d.UsedExploration = true
			return d
		}
		return decision(true, "cache_expired")
	}

	inUncertainZone := !explicitTTL &&
		in.Profile.LowerBoundSec > 0 &&
		in.Profile.UpperBoundSec > in.Profile.LowerBoundSec &&
		in.IdleSec >= in.Profile.LowerBoundSec &&
		in.IdleSec < in.Profile.UpperBoundSec
	if inUncertainZone && hitProb < uncertainRotateProb {
		cCur := float64(in.CurrentContextTokens)
		cSeed := float64(in.EstSeedTokens)
		readF := resolved.ReadCostFactor
		writeF := resolved.WriteCostFactor
		if readF <= 0 {
			readF = keepCachedCostFactor
		}
		if writeF <= 0 {
			writeF = missWriteCostFactor
		}
		expectedKeep := hitProb*(readF*cCur) + (1.0-hitProb)*(writeF*cCur)
		expectedRotate := writeF * cSeed
		if expectedRotate < expectedKeep {
			return decision(true, "cost_optimal_uncertain_zone")
		}
	}

	if canWarmRotate && warmBloatPaysOff(in.CurrentContextTokens, in.EstSeedTokens, in.MinRotateTokens, resolved.ReadCostFactor, resolved.WriteCostFactor) {
		return decision(true, "warm_bloat_cost")
	}

	return decision(false, "cache_likely_warm")
}

func warmBloatPaysOff(curCtx, estSeed, minRotate int, readFactor, writeFactor float64) bool {
	if curCtx <= 0 || estSeed <= 0 || curCtx < minRotate {
		return false
	}
	stale := curCtx - estSeed
	if stale < WarmBloatMinStaleTokens {
		return false
	}
	if curCtx < int(math.Ceil(float64(estSeed)*confirmedSavingsMultiplier)) {
		return false
	}
	if readFactor <= 0 {
		readFactor = keepCachedCostFactor
	}
	if writeFactor <= 0 {
		writeFactor = missWriteCostFactor
	}
	k := float64(WarmBloatHorizonTurns)
	keepCost := k * readFactor * float64(curCtx)
	rebuildCost := writeFactor*float64(estSeed) + (k-1.0)*readFactor*float64(estSeed)
	return rebuildCost < keepCost
}

func sigmoid(x float64) float64 {
	if x >= 0 {
		z := math.Exp(-x)
		return 1.0 / (1.0 + z)
	}
	z := math.Exp(x)
	return z / (1.0 + z)
}

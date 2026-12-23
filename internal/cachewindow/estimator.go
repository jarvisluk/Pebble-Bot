package cachewindow

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"sync"
	"time"
)

const SourcePassive, SourceProbe, StatusUnknown, StatusLearning, StatusProbed, StatusUnsupported, MinClassifyContextTokens, MinClassifyMissContextTokens, MinClassifyCacheRead, MinClassifyHitRatio, DefaultFallbackTTLSec, MinEffectiveTTLSec = "passive", "probe", "unknown", "learning", "probed", "unsupported", 2048, 4096, 512, 0.35, 300, 60
const passiveWeight, probeWeight, passiveHalfLife, probeHalfLife, hitAsymmetry, contradictedMissWeightFactor, minSupportWeight, unsupportedShortIdleSec, unsupportedMinMissWeight, unsupportedMinSessions, upperBoundMinSessions, unsupportedExpiry, keepCachedCostFactor = 1.0, 2.0, 14 * 24 * time.Hour, 30 * 24 * time.Hour, 2.5, 0.25, 0.15, 30, 2.5, 2, 2, 7 * 24 * time.Hour, 0.10
const missWriteCostFactor, uncertainRotateProb, confirmedSavingsMultiplier, unsupportedSavingsMult, unlearnedSavingsMultiplier, guardedSavingsMultiplier = 1.25, 0.55, 1.6, 2.0, 2.5, 2.5
const RequestStartTTLSafetyBufferSec, defaultExpectedRemainingTurns = 15, 3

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
	Target                                                                                                                               Target
	Profile                                                                                                                              Profile
	IdleSec, CurrentContextTokens, ContextWindowTokens, EstSeedTokens, MinRotateTokens, FallbackTTLSec, SessionCacheTTLSec, ManualTTLSec int
	LastTurnDurationSec, ExpectedRemainingTurns                                                                                          int
	AutoRotateEnabled, ExplorationDue, ShortFollowUpGuard, ActiveSubtasks                                                                bool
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

func NewEstimator() *Estimator { return &Estimator{} }
func (e *Estimator) ClassifyHit(prevContextTokens, totalInputTokens, cacheReadTokens, cacheWriteTokens int, telemetrySupported bool) (usable bool, hit bool, hitRatio float64) {
	return ClassifyHit(prevContextTokens, totalInputTokens, cacheReadTokens, cacheWriteTokens, telemetrySupported)
}
func (e *Estimator) ClassifyHitWithPrior(prior PriorSpec, prevContextTokens, totalInputTokens, cacheReadTokens, cacheWriteTokens int, telemetrySupported bool) (usable bool, hit bool, hitRatio float64) {
	return ClassifyHitWithPrior(prior, prevContextTokens, totalInputTokens, cacheReadTokens, cacheWriteTokens, telemetrySupported)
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
func (e *Estimator) DecideRotation(in RotationInput) RotationDecision { return DecideRotation(in) }
func ClassifyHit(prevContextTokens, totalInputTokens, cacheReadTokens, cacheWriteTokens int, telemetrySupported bool) (usable bool, hit bool, hitRatio float64) {
	return ClassifyHitWithPrior(PriorSpec{}, prevContextTokens, totalInputTokens, cacheReadTokens, cacheWriteTokens, telemetrySupported)
}
func ClassifyHitWithPrior(prior PriorSpec, prevContextTokens, totalInputTokens, cacheReadTokens, cacheWriteTokens int, telemetrySupported bool) (usable bool, hit bool, hitRatio float64) {
	minCtx := max(MinClassifyContextTokens, prior.MinCacheTokens)
	if !telemetrySupported || prevContextTokens < minCtx || totalInputTokens < minCtx {
		return false, false, 0
	}
	cacheReadTokens, cacheWriteTokens = max(cacheReadTokens, 0), max(cacheWriteTokens, 0)
	denom := totalInputTokens
	zzSet(prevContextTokens < denom, &denom, prevContextTokens)
	if prior.TrailingRecomputeTokens > 0 {
		denom -= prior.TrailingRecomputeTokens
		if denom <= 0 {
			return false, false, 0
		}
	}
	hitRatio = float64(cacheReadTokens) / float64(denom)
	zzSet(hitRatio > 1.0, &hitRatio, 1.0)
	if cacheReadTokens == 0 {
		minMissCtx := max(MinClassifyMissContextTokens, prior.MinCacheTokens)
		if cacheWriteTokens == 0 && (prevContextTokens < minMissCtx || totalInputTokens < minMissCtx) {
			return false, false, 0
		}
		return true, false, 0
	}
	hit = cacheReadTokens >= MinClassifyCacheRead && hitRatio >= MinClassifyHitRatio
	return true, hit, hitRatio
}

const (
	prefixFlagHasProbeMiss       uint8 = 1 << 0
	prefixFlagHasTaggedPassive   uint8 = 1 << 1
	prefixFlagAtLeastTwoSessions uint8 = 1 << 2
)

type weightedObs struct {
	idleSec       int
	weight        float64
	prefixMiss    float64
	prefixMinMiss float64
	obsAtNano     int64
	obsIdx        int32
	prefixFlags   uint8
	hit           bool
	isProbe       bool
}

func compareWeightedObs(a, b weightedObs) int {
	if c := cmp.Compare(a.idleSec, b.idleSec); c != 0 {
		return c
	}
	return cmp.Compare(a.obsAtNano, b.obsAtNano)
}

// twoSessionSet tracks whether at least two distinct non-empty session IDs
// have been seen, without allocating a map.
type twoSessionSet struct {
	first string
	count uint8
}

func (s *twoSessionSet) add(sid string) {
	if s.count >= 2 || sid == "" {
		return
	}
	if s.count == 0 {
		s.first = sid
		s.count = 1
		return
	}
	if sid != s.first {
		s.count = 2
	}
}

func (s *twoSessionSet) atLeastTwo() bool {
	return s.count >= 2
}

var weightedObsSlicePool = sync.Pool{
	New: func() any {
		s := make([]weightedObs, 0, 256)
		return &s
	},
}

var logisticBucketSlicePool = sync.Pool{
	New: func() any {
		s := make([]logisticBucket, 0, 256)
		return &s
	},
}

func RecomputeProfileForTarget(target Target, obs []Observation, now time.Time) Profile {
	prior := LookupPrior(target)
	floor := implicitShortMissFloorSec(prior)
	p := recomputeProfileInternal(obs, now, floor)
	if p.LowerBoundSec > unsupportedShortIdleSec && p.UpperBoundSec == 0 && prior.Known && prior.TTLSec > p.EstimatedTTLSec {
		p.EstimatedTTLSec = prior.TTLSec
	}
	if p.Status != StatusProbed && p.LowerBoundSec > 0 && p.UpperBoundSec > p.LowerBoundSec {
		if prior.Known && prior.TTLSec > 0 && p.LowerBoundSec <= prior.TTLSec && p.UpperBoundSec > prior.TTLSec {
			if p.EstimatedTTLSec > prior.TTLSec {
				p.EstimatedTTLSec = prior.TTLSec
			}
		} else if (!prior.Known || p.LowerBoundSec > prior.TTLSec) && p.UpperBoundSec > p.LowerBoundSec*2 {
			capSec := max(prior.TTLSec, p.LowerBoundSec*2)
			if p.EstimatedTTLSec > capSec {
				p.EstimatedTTLSec = capSec
			}
		}
	}
	p.Key = target.Key()
	p.Harness, p.Provider, p.Model = target.Harness, target.Provider, target.Model
	return p
}
func RecomputeProfile(obs []Observation, now time.Time) Profile {
	return recomputeProfileInternal(obs, now, 0)
}
func recomputeProfileInternal(obs []Observation, now time.Time, shortMissFloorSec int) Profile {
	if len(obs) == 0 {
		return Profile{Status: StatusUnknown}
	}
	if now.IsZero() {
		now = time.Now()
	}
	var pooledPtr *[]weightedObs
	var items []weightedObs
	if len(obs) <= 64 {
		var stackItems [64]weightedObs
		items = stackItems[:0]
	} else {
		pooledPtr = weightedObsSlicePool.Get().(*[]weightedObs)
		buf := (*pooledPtr)[:0]
		if cap(buf) < len(obs) {
			buf = make([]weightedObs, 0, len(obs))
		}
		items = buf
		defer func() {
			if cap(items) <= 8192 {
				*pooledPtr = items[:0]
				weightedObsSlicePool.Put(pooledPtr)
			}
		}()
	}
	var totalWeight float64
	var hasProbe bool
	var lastProbedAt, lastObservedAt time.Time
	for idx := range obs {
		o := &obs[idx]
		if o.IdleSec < 0 {
			continue
		}
		if shortMissFloorSec > 0 && !o.Hit && o.IdleSec < shortMissFloorSec && o.Source == SourcePassive {
			continue
		}
		w := observationWeight(*o, now)
		isProbe := o.Source == SourceProbe
		items = append(items, weightedObs{
			idleSec:   o.IdleSec,
			weight:    w,
			obsAtNano: o.ObservedAt.UnixNano(),
			obsIdx:    int32(idx),
			hit:       o.Hit,
			isProbe:   isProbe,
		})
		totalWeight += w
		if isProbe {
			if hasProbe = true; o.ObservedAt.After(lastProbedAt) {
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
	// Fast check: skip sort if already sorted by (idleSec, observedAt).
	alreadySorted := true
	for i := 1; i < len(items); i++ {
		if items[i-1].idleSec > items[i].idleSec ||
			(items[i-1].idleSec == items[i].idleSec && items[i].obsAtNano < items[i-1].obsAtNano) {
			alreadySorted = false
			break
		}
	}
	if !alreadySorted {
		slices.SortFunc(items, compareWeightedObs)
	}
	lowerBound := computeLowerBound(items, obs)
	upperBound := computeUpperBound(items, obs, lowerBound)
	if lowerBound == 0 && isUnsupportedObservations(items, obs, now) {
		return Profile{Status: StatusUnsupported, SampleCount: len(items), LastProbedAt: lastProbedAt, LastObservedAt: lastObservedAt}
	}
	estimatedTTL := computeEstimatedTTL(items, lowerBound, upperBound)
	confidence, status := computeConfidence(items, totalWeight, lowerBound, upperBound, estimatedTTL, hasProbe), StatusLearning
	zzSet(hasProbe && lowerBound > 0, &status, StatusProbed)
	return Profile{Status: status, LowerBoundSec: lowerBound, UpperBoundSec: upperBound, EstimatedTTLSec: estimatedTTL, Confidence: confidence, SampleCount: len(items), LastProbedAt: lastProbedAt, LastObservedAt: lastObservedAt}
}
func isUnsupportedObservations(items []weightedObs, obs []Observation, now time.Time) bool {
	var hasProbeSmokeMiss bool
	var shortMissWeight float64
	var latestProbeSmoke, latestShortMiss, latestHit time.Time
	var hasSessionTags bool
	var missSessions twoSessionSet
	for _, it := range items {
		o := &obs[it.obsIdx]
		if it.hit {
			if o.ObservedAt.After(latestHit) {
				latestHit = o.ObservedAt
			}
			continue
		}
		if it.idleSec <= unsupportedShortIdleSec {
			if !now.IsZero() && !o.ObservedAt.IsZero() && now.Sub(o.ObservedAt) > unsupportedExpiry {
				continue
			}
			shortMissWeight += it.weight
			if o.ObservedAt.After(latestShortMiss) {
				latestShortMiss = o.ObservedAt
			}
			if it.isProbe && it.weight >= minSupportWeight {
				if hasProbeSmokeMiss = true; o.ObservedAt.After(latestProbeSmoke) {
					latestProbeSmoke = o.ObservedAt
				}
			} else if o.SessionID != "" {
				if sid := cleanToken(o.SessionID); sid != "" {
					hasSessionTags = true
					missSessions.add(sid)
				}
			}
		}
	}
	if hasProbeSmokeMiss && !latestHit.After(latestProbeSmoke) {
		return true
	}
	if shortMissWeight < unsupportedMinMissWeight {
		return false
	}
	if hasSessionTags && !missSessions.atLeastTwo() {
		return false
	}
	return !(!now.IsZero() && !latestShortMiss.IsZero() && now.Sub(latestShortMiss) > unsupportedExpiry)
}
func observationWeight(o Observation, now time.Time) float64 {
	base, halfLife := passiveWeight, passiveHalfLife
	if o.Source == SourceProbe {
		base, halfLife = probeWeight, probeHalfLife
	}
	if o.ObservedAt.IsZero() {
		return base
	}
	age := now.Sub(o.ObservedAt)
	if age <= 0 {
		return base
	}
	return base * math.Exp2(-float64(age)/float64(halfLife))
}
func computeLowerBound(items []weightedObs, obs []Observation) int {
	var maxHitWeight float64
	var hasHit bool
	var cumMiss, cumMinMiss float64
	var flags uint8
	var missSessions twoSessionSet
	var earliestPassiveObsAt time.Time
	for i := range items {
		it := &items[i]
		if it.hit {
			if it.idleSec > 0 {
				hasHit = true
				if it.weight > maxHitWeight {
					maxHitWeight = it.weight
				}
			}
		} else {
			cumMiss += it.weight
			if it.isProbe {
				flags |= prefixFlagHasProbeMiss
				cumMinMiss += it.weight
			} else {
				o := &obs[it.obsIdx]
				if o.SessionID != "" {
					if sid := cleanToken(o.SessionID); sid != "" {
						flags |= prefixFlagHasTaggedPassive
						missSessions.add(sid)
						if missSessions.atLeastTwo() {
							flags |= prefixFlagAtLeastTwoSessions
						}
					}
				}
				if !o.ObservedAt.IsZero() {
					cumMinMiss += it.weight * contradictedMissWeightFactor
					if earliestPassiveObsAt.IsZero() || o.ObservedAt.Before(earliestPassiveObsAt) {
						earliestPassiveObsAt = o.ObservedAt
					}
				} else {
					cumMinMiss += it.weight
				}
			}
		}
		it.prefixMiss = cumMiss
		it.prefixMinMiss = cumMinMiss
		it.prefixFlags = flags
	}
	if !hasHit || maxHitWeight <= 0 {
		return 0
	}
	minReq := minSupportWeight
	zzSet(maxHitWeight < minReq, &minReq, maxHitWeight*0.5)
	var hitAtOrAbove float64
	var latestHitAt time.Time
	for i := len(items) - 1; i >= 0; {
		t := items[i].idleSec
		groupEnd := i
		groupHasHit := false
		for i >= 0 && items[i].idleSec == t {
			if items[i].hit {
				hitAtOrAbove += items[i].weight
				groupHasHit = true
				if obsAt := obs[items[i].obsIdx].ObservedAt; obsAt.After(latestHitAt) {
					latestHitAt = obsAt
				}
			}
			i--
		}
		if t <= 0 {
			break
		}
		if !groupHasHit || hitAtOrAbove < minReq {
			continue
		}
		threshold := hitAtOrAbove * hitAsymmetry
		ge := &items[groupEnd]
		if threshold >= ge.prefixMiss {
			return t
		}
		// Single-session passive misses without probe corroboration are ignored (missAtOrBelow = 0).
		if ge.prefixFlags&(prefixFlagHasProbeMiss|prefixFlagHasTaggedPassive|prefixFlagAtLeastTwoSessions) == prefixFlagHasTaggedPassive {
			return t
		}
		// O(1) pruning: if no passive miss can be contradicted or even full contradiction cannot satisfy threshold.
		if latestHitAt.IsZero() || earliestPassiveObsAt.IsZero() || !earliestPassiveObsAt.Before(latestHitAt) {
			continue
		}
		if threshold < ge.prefixMinMiss {
			continue
		}
		var missAtOrBelow float64
		for j := 0; j <= groupEnd; j++ {
			it := items[j]
			if it.hit {
				continue
			}
			mw := it.weight
			if !it.isProbe {
				if obsAt := obs[it.obsIdx].ObservedAt; !obsAt.IsZero() && obsAt.Before(latestHitAt) {
					mw *= contradictedMissWeightFactor
				}
			}
			missAtOrBelow += mw
		}
		if threshold >= missAtOrBelow {
			return t
		}
	}
	return 0
}
func computeUpperBound(items []weightedObs, obs []Observation, lowerBound int) int {
	start := sort.Search(len(items), func(i int) bool {
		return items[i].idleSec > lowerBound
	})
	if start >= len(items) {
		return 0
	}
	firstMissTime, hasMiss := 0, false
	var totalMissAbove float64
	hasProbeMissAbove, hasTaggedPassiveAbove := false, false
	var passiveSessionsAbove twoSessionSet
	for i := start; i < len(items); i++ {
		it := items[i]
		if it.hit {
			continue
		}
		if !hasMiss {
			firstMissTime, hasMiss = it.idleSec, true
		}
		totalMissAbove += it.weight
		if it.isProbe {
			hasProbeMissAbove = true
		} else if sidRaw := obs[it.obsIdx].SessionID; sidRaw != "" {
			if sid := cleanToken(sidRaw); sid != "" {
				hasTaggedPassiveAbove = true
				passiveSessionsAbove.add(sid)
			}
		}
	}
	if !hasMiss || totalMissAbove <= 0 {
		return 0
	}
	if !hasProbeMissAbove && hasTaggedPassiveAbove && !passiveSessionsAbove.atLeastTwo() {
		return 0
	}
	minReq := minSupportWeight
	zzSet(totalMissAbove < minReq, &minReq, totalMissAbove*0.5)
	var cumWeight float64
	needSessionCheck := !hasProbeMissAbove && hasTaggedPassiveAbove
	var seenSessions twoSessionSet
	for i := start; i < len(items); i++ {
		it := items[i]
		if it.hit {
			continue
		}
		cumWeight += it.weight
		if needSessionCheck && !it.isProbe && !seenSessions.atLeastTwo() {
			if sidRaw := obs[it.obsIdx].SessionID; sidRaw != "" {
				if sid := cleanToken(sidRaw); sid != "" {
					seenSessions.add(sid)
				}
			}
		}
		if cumWeight >= minReq {
			if needSessionCheck && !seenSessions.atLeastTwo() {
				continue
			}
			return it.idleSec
		}
	}
	return firstMissTime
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
type logisticBucket struct {
	t      float64
	hitWK  float64
	missWK float64
}

func fitLogisticMidpoint(items []weightedObs, lowerBound, upperBound int) int {
	lo := math.Log(math.Max(float64(lowerBound), 1.0))
	hi := math.Log(math.Max(float64(upperBound), 1.0))
	span, mid := hi-lo, (lo+hi)/2.0
	minSpan := 30.0 / math.Max(float64(upperBound), 30.0)
	effSpan := math.Max(span, minSpan)
	k := 4.0 / effSpan
	reg := 0.05 * k / effSpan
	var pooledBucketsPtr *[]logisticBucket
	var buckets []logisticBucket
	if len(items) <= 64 {
		var stackBuckets [64]logisticBucket
		buckets = stackBuckets[:0]
	} else {
		pooledBucketsPtr = logisticBucketSlicePool.Get().(*[]logisticBucket)
		buf := (*pooledBucketsPtr)[:0]
		if cap(buf) < len(items) {
			buf = make([]logisticBucket, 0, len(items))
		}
		buckets = buf
		defer func() {
			if cap(buckets) <= 8192 {
				*pooledBucketsPtr = buckets[:0]
				logisticBucketSlicePool.Put(pooledBucketsPtr)
			}
		}()
	}
	for _, it := range items {
		if !it.hit && it.idleSec <= lowerBound {
			continue
		}
		t := math.Log(math.Max(float64(it.idleSec), 1.0))
		wk := it.weight * k
		if n := len(buckets); n > 0 && buckets[n-1].t == t {
			if it.hit {
				buckets[n-1].hitWK += wk
			} else {
				buckets[n-1].missWK += wk
			}
			continue
		}
		var b logisticBucket
		b.t = t
		if it.hit {
			b.hitWK = wk
		} else {
			b.missWK = wk
		}
		buckets = append(buckets, b)
	}
	grad := func(U float64) float64 {
		g := reg * (U - mid)
		for _, bk := range buckets {
			p := sigmoid(-k * (bk.t - U))
			g += bk.missWK*p - bk.hitWK*(1.0-p)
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
		if math.Round(math.Exp(a)) == math.Round(math.Exp(b)) {
			break
		}
		if m := (a + b) / 2.0; grad(m) < 0 {
			a = m
		} else {
			b = m
		}
	}
	t50 := int(math.Round(math.Exp((a + b) / 2.0)))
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
		relGap := math.Log(math.Max(float64(upperBound), 1.0)) - math.Log(math.Max(float64(lowerBound), 1.0))
		tightness := 1.0 / (1.0 + 2.0*relGap)
		if conf = 0.35*sampleScore + 0.65*tightness; totalWeight < 2.0 {
			conf *= 0.5 + 0.25*totalWeight
		}
	} else if lowerBound > 0 || upperBound > 0 {
		capVal := 0.55
		zzSet(hasProbe && lowerBound >= 3600, &capVal, 0.65)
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
	zzSet(fallback <= 0, &fallback, DefaultFallbackTTLSec)
	switch {
	case p.LowerBoundSec > 0 && p.UpperBoundSec > p.LowerBoundSec:
		// Match fitLogisticMidpoint's log-time logistic parameterization so wide
		// overnight upper bounds do not flatten the sigmoid in linear seconds.
		lo := math.Log(math.Max(float64(p.LowerBoundSec), 1.0))
		hi := math.Log(math.Max(float64(p.UpperBoundSec), 1.0))
		span := hi - lo
		minSpan := 30.0 / math.Max(float64(p.UpperBoundSec), 30.0)
		effSpan := math.Max(span, minSpan)
		k := 4.0 / effSpan
		var t50Log float64
		if p.EstimatedTTLSec > 0 {
			t50Log = math.Log(float64(p.EstimatedTTLSec))
		} else {
			t50Log = (lo + hi) / 2.0
		}
		return sigmoid(-k * (math.Log(math.Max(float64(idleSec), 1.0)) - t50Log))
	case p.LowerBoundSec > 0 && p.UpperBoundSec == 0:
		eff := p.EstimatedTTLSec
		zzSet(eff < p.LowerBoundSec, &eff, p.LowerBoundSec)
		zzSet(fallback > eff, &eff, fallback)
		t50 := float64(eff)
		zzSet(t50 <= float64(p.LowerBoundSec), &t50, float64(p.LowerBoundSec)*1.25)
		k := 4.0 / math.Max(t50*0.5, 60.0)
		return sigmoid(-k * (float64(idleSec) - t50))
	default:
		t50 := float64(fallback)
		k := 4.0 / math.Max(t50*0.5, 60.0)
		return sigmoid(-k * (float64(idleSec) - t50))
	}
}
func EffectiveTTL(p Profile, fallbackTTLSec int) int {
	return effectiveTTLForProfile(p, fallbackTTLSec)
}
func effectiveTTLForProfile(p Profile, fallbackTTLSec int) int {
	fallback := fallbackTTLSec
	zzSet(fallback <= 0, &fallback, DefaultFallbackTTLSec)
	if p.Status == StatusUnsupported || p.LowerBoundSec <= 0 {
		return fallback
	}
	minFloor := MinEffectiveTTLSec
	zzSet(fallback < minFloor, &minFloor, fallback)
	var eff int
	switch {
	case p.LowerBoundSec > 0 && p.UpperBoundSec > p.LowerBoundSec:
		if p.EstimatedTTLSec > 0 {
			eff = p.EstimatedTTLSec
		} else {
			eff = geometricMidpoint(p.LowerBoundSec, p.UpperBoundSec)
		}
	default:
		eff = p.EstimatedTTLSec
		zzSet(eff < p.LowerBoundSec, &eff, p.LowerBoundSec)
		zzSet(fallback > eff, &eff, fallback)
	}
	eff = max(eff, minFloor)
	return eff
}
func DecideRotation(in RotationInput) RotationDecision {
	resolved := ResolveTTL(ResolveTTLInput{Target: in.Target, Profile: in.Profile, SessionCacheTTLSec: in.SessionCacheTTLSec, ManualTTLSec: in.ManualTTLSec, FallbackTTLSec: in.FallbackTTLSec})
	effTTL, explicitTTL := resolved.TTLSec, resolved.Source == TTLSourceManual || resolved.Source == TTLSourceResponse1h
	anchorElapsedSec := in.IdleSec
	if in.IdleSec > 0 && resolved.TTLAnchor == TTLAnchorRequestStart {
		if in.LastTurnDurationSec > 0 {
			anchorElapsedSec += in.LastTurnDurationSec
		} else if explicitTTL || resolved.CacheMode == CacheModeExplicit {
			anchorElapsedSec += RequestStartTTLSafetyBufferSec
		}
	}
	var hitProb float64
	if resolved.Source == TTLSourceResponse1h && anchorElapsedSec < effTTL {
		hitProb = 0.95
	} else if explicitTTL {
		hitProb = HitProbability(Profile{}, anchorElapsedSec, effTTL)
	} else {
		hitProb = HitProbability(in.Profile, anchorElapsedSec, effTTL)
	}
	decision := func(rotate bool, reason string) RotationDecision {
		return RotationDecision{ShouldRotate: rotate, Reason: reason, IdleSec: in.IdleSec, EffectiveTTLSec: effTTL, TTLSource: resolved.Source, HitProb: hitProb}
	}
	if !in.AutoRotateEnabled {
		return decision(false, "auto_rotate_disabled")
	}
	if in.IdleSec <= 0 {
		return decision(false, "active_session")
	}
	if in.CurrentContextTokens < in.MinRotateTokens {
		return decision(false, "below_min_rotate_tokens")
	}
	if resolved.Source == TTLSourceResponse1h && anchorElapsedSec < effTTL {
		return decision(false, "cache_hot_response_ttl")
	}
	if !explicitTTL && in.Profile.LowerBoundSec > 0 && anchorElapsedSec < in.Profile.LowerBoundSec {
		return decision(false, "cache_hot_lower_bound")
	}
	if !resolved.TelemetrySupported && !explicitTTL && resolved.Source != TTLSourceProbed {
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
	zzSet((in.ShortFollowUpGuard || in.ActiveSubtasks) && anchorElapsedSec < effTTL*3/2 && requiredMult < guardedSavingsMultiplier, &requiredMult, guardedSavingsMultiplier)
	if in.EstSeedTokens > 0 && in.CurrentContextTokens < int(math.Ceil(float64(in.EstSeedTokens)*requiredMult)) {
		return decision(false, "insufficient_token_savings")
	}
	if anchorElapsedSec >= effTTL {
		if needsExploration := in.ExplorationDue && !explicitTTL && in.Profile.Status != StatusProbed && in.Profile.Status != StatusUnsupported && in.Profile.UpperBoundSec == 0 && in.CurrentContextTokens < ExplorationMaxContextToken && anchorElapsedSec <= effTTL*4; needsExploration {
			d := decision(false, "skipped_for_ttl_exploration")
			d.UsedExploration = true
			return d
		}
		return decision(true, "cache_expired")
	}
	if inUncertainZone := !explicitTTL && in.Profile.LowerBoundSec > 0 && in.Profile.UpperBoundSec > in.Profile.LowerBoundSec && in.Profile.UpperBoundSec >= effTTL && anchorElapsedSec >= in.Profile.LowerBoundSec && anchorElapsedSec < in.Profile.UpperBoundSec; inUncertainZone && hitProb < uncertainRotateProb {
		cCur, cSeed, readF, writeF := float64(in.CurrentContextTokens), float64(in.EstSeedTokens), resolved.ReadCostFactor, resolved.WriteCostFactor
		zzSet(readF <= 0, &readF, keepCachedCostFactor)
		zzSet(writeF <= 0, &writeF, missWriteCostFactor)
		remTurns := in.ExpectedRemainingTurns
		if remTurns <= 0 {
			remTurns = defaultExpectedRemainingTurns
		}
		extraTurns := float64(remTurns - 1)
		expectedKeep := hitProb*(readF*cCur) + (1.0-hitProb)*(writeF*cCur) + extraTurns*(readF*cCur)
		if expectedRotate := writeF*cSeed + extraTurns*(readF*cSeed); expectedRotate < expectedKeep {
			return decision(true, "cost_optimal_uncertain_zone")
		}
	}
	return decision(false, "cache_likely_warm")
}
func geometricMidpoint(lo, hi int) int {
	if lo <= 0 && hi <= 0 {
		return 0
	}
	if lo <= 0 {
		return hi
	}
	if hi <= lo {
		return lo
	}
	mid := int(math.Round(math.Exp(0.5 * (math.Log(float64(lo)) + math.Log(float64(hi))))))
	if mid < lo {
		return lo
	}
	if mid > hi {
		return hi
	}
	return mid
}
func sigmoid(x float64) float64 {
	if x >= 0 {
		z := math.Exp(-x)
		return 1.0 / (1.0 + z)
	}
	z := math.Exp(x)
	return z / (1.0 + z)
}

package state

import (
	"math"
	"sort"
	"strings"
)

const StartupHeavyThresholdTokens, StartupCriticalThresholdTokens, CacheHitLowThreshold, CacheHitCriticalThreshold = 25000, 45000, 0.70, 0.40

type HarnessCacheEval struct {
	Harness                string  `json:"harness"`
	FirstTurnCount         int     `json:"firstTurnCount"`
	AvgFirstTurnTokens     int     `json:"avgFirstTurnTokens"`
	P90FirstTurnTokens     int     `json:"p90FirstTurnTokens"`
	EstBasePromptTokens    int     `json:"estBasePromptTokens"`
	AvgFirstTurnDurationMs int     `json:"avgFirstTurnDurationMs"`
	WarmTurnCount          int     `json:"warmTurnCount"`
	AvgCacheHitRate        float64 `json:"avgCacheHitRate"`
	PassiveEvalCount       int     `json:"passiveEvalCount"`
	PassiveHitRate         float64 `json:"passiveHitRate"`
	TotalCacheReadTokens   int64   `json:"totalCacheReadTokens"`
	TotalCacheWriteTokens  int64   `json:"totalCacheWriteTokens"`
	StartupHealth          string  `json:"startupHealth"`
	CacheHealth            string  `json:"cacheHealth"`
	OverallHealth          string  `json:"overallHealth"`
}

func ClassifyStartupHealth(firstTurnCount, avgTokens int) string {
	if firstTurnCount <= 0 || avgTokens <= 0 {
		return "no_data"
	}
	if avgTokens >= StartupCriticalThresholdTokens {
		return "critical"
	}
	if avgTokens >= StartupHeavyThresholdTokens {
		return "heavy"
	}
	return "good"
}
func ClassifyCacheHealth(sampleCount int, hitRate float64) string {
	if sampleCount <= 0 {
		return "no_data"
	}
	if hitRate < CacheHitCriticalThreshold {
		return "critical"
	}
	if hitRate < CacheHitLowThreshold {
		return "low"
	}
	return "good"
}
func ClassifyOverallHealth(startupHealth, cacheHealth string) string {
	if startupHealth == "critical" || cacheHealth == "critical" {
		return "critical"
	}
	if startupHealth == "heavy" || cacheHealth == "low" {
		return "warn"
	}
	if startupHealth == "good" || cacheHealth == "good" {
		return "good"
	}
	return "no_data"
}
func healthSeverityRank(h string) int {
	switch h {
	case "critical":
		return 0
	case "warn":
		return 1
	case "good":
		return 2
	default:
		return 3
	}
}

type harnessEvalRotSample struct {
	harnessName, newSessID string
	actual                 int
}

type harnessEvalAccum struct {
	firstTokens                 []int
	firstDurSum                 int64
	firstDurCount               int
	baseSamples                 []int
	warmCount                   int
	warmHitRateSum              float64
	cacheReadSum, cacheWriteSum int64
	passiveCount, passiveHitSum int
}

// harnessEvalAggregator accumulates per-harness startup and cache metrics in a
// single streaming pass over turn_telemetry rows.
type harnessEvalAggregator struct {
	rotFirstBySession     map[string]int
	seenFirstTurnSessions map[string]bool
	byHarness             map[string]*harnessEvalAccum
}

func newHarnessEvalAggregator(rotFirstBySession map[string]int, baseByHarness map[string][]int) *harnessEvalAggregator {
	agg := &harnessEvalAggregator{
		rotFirstBySession:     rotFirstBySession,
		seenFirstTurnSessions: make(map[string]bool, 16),
		byHarness:             make(map[string]*harnessEvalAccum, 8),
	}
	for hName, samples := range baseByHarness {
		if acc := agg.ensure(hName); acc != nil && len(samples) > 0 {
			acc.baseSamples = append(acc.baseSamples, samples...)
		}
	}
	return agg
}

func (a *harnessEvalAggregator) ensure(raw string) *harnessEvalAccum {
	k := strings.ToLower(strings.TrimSpace(raw))
	if k == "" {
		return nil
	}
	if acc, ok := a.byHarness[k]; ok {
		return acc
	}
	acc := &harnessEvalAccum{}
	a.byHarness[k] = acc
	return acc
}

// addTurn ingests one turn_telemetry row and returns whether the row counted
// as a warm cache evaluation along with its clamped [0, 1] hit rate.
func (a *harnessEvalAggregator) addTurn(r TurnTelemetryRow) (warmEvaluated bool, warmRate float64) {
	acc := a.ensure(r.Harness)
	if r.PassiveHit >= 0 && acc != nil {
		acc.passiveCount++
		if r.PassiveHit != 0 {
			acc.passiveHitSum++
		}
	}
	if r.Turn <= 0 {
		return false, 0
	}
	resumedFailedFirstTurn := r.Turn == 1 && (r.ColdReason == ColdReasonProviderTTLExpired || r.ColdReason == ColdReasonImplicitCacheMiss)
	if r.Turn == 1 && !resumedFailedFirstTurn {
		if acc != nil {
			startTokens := r.FirstStepContextTokens
			if startTokens <= 0 && r.SessionID != "" {
				startTokens = a.rotFirstBySession[r.SessionID]
			}
			if startTokens <= 0 && !r.HasTools {
				startTokens = r.ContextTokens
			}
			if startTokens > 0 {
				acc.firstTokens = append(acc.firstTokens, startTokens)
				if r.SessionID != "" {
					a.seenFirstTurnSessions[r.SessionID] = true
				}
				if r.DurationMs > 0 {
					acc.firstDurSum += r.DurationMs
					acc.firstDurCount++
				}
			}
		}
		return false, 0
	}

	expectedColdFresh := NormalizeColdReason(string(r.ColdReason)).IsExpectedFreshColdStart()
	hasEvalTelemetry := r.CacheHitRate > 0 || r.ContextTokens > 0 || r.FirstStepContextTokens > 0 || r.CacheReadTokens > 0 || r.CacheWriteTokens > 0
	effHitRate := -1.0
	if r.CacheHitRate >= 0 && hasEvalTelemetry {
		effHitRate = r.CacheHitRate
	}
	if effHitRate >= 0 {
		if acc != nil {
			acc.cacheReadSum += r.CacheReadTokens
			acc.cacheWriteSum += r.CacheWriteTokens
		}
		if effHitRate > 0 || !expectedColdFresh {
			rate := min(max(effHitRate, 0), 1)
			if acc != nil {
				acc.warmCount++
				acc.warmHitRateSum += rate
			}
			return true, rate
		}
		return false, 0
	}
	if r.CacheReadTokens > 0 || r.CacheWriteTokens > 0 {
		if acc != nil {
			acc.cacheReadSum += r.CacheReadTokens
			acc.cacheWriteSum += r.CacheWriteTokens
		}
		if !r.HasTools && r.ContextTokens > 0 && !expectedColdFresh {
			rate := min(max(float64(r.CacheReadTokens)/float64(r.ContextTokens), 0), 1)
			if acc != nil {
				acc.warmCount++
				acc.warmHitRateSum += rate
			}
			return true, rate
		}
	}
	return false, 0
}

func (a *harnessEvalAggregator) finalize(rotSamples []harnessEvalRotSample) []HarnessCacheEval {
	for _, rs := range rotSamples {
		acc := a.ensure(rs.harnessName)
		if acc == nil || rs.actual <= 0 {
			continue
		}
		if rs.newSessID == "" || !a.seenFirstTurnSessions[rs.newSessID] {
			acc.firstTokens = append(acc.firstTokens, rs.actual)
			if rs.newSessID != "" {
				a.seenFirstTurnSessions[rs.newSessID] = true
			}
		}
	}
	out := make([]HarnessCacheEval, 0, len(a.byHarness))
	for harnessName, acc := range a.byHarness {
		ev := HarnessCacheEval{
			Harness:               harnessName,
			FirstTurnCount:        len(acc.firstTokens),
			WarmTurnCount:         acc.warmCount,
			PassiveEvalCount:      acc.passiveCount,
			TotalCacheReadTokens:  acc.cacheReadSum,
			TotalCacheWriteTokens: acc.cacheWriteSum,
		}
		if len(acc.firstTokens) > 0 {
			sort.Ints(acc.firstTokens)
			var sum int64
			for _, v := range acc.firstTokens {
				sum += int64(v)
			}
			ev.AvgFirstTurnTokens = int(math.Round(float64(sum) / float64(len(acc.firstTokens))))
			p90Idx := int(math.Ceil(0.9*float64(len(acc.firstTokens)))) - 1
			p90Idx = max(p90Idx, 0)
			zzSet(p90Idx >= len(acc.firstTokens), &p90Idx, len(acc.firstTokens)-1)
			ev.P90FirstTurnTokens = acc.firstTokens[p90Idx]
		}
		if acc.firstDurCount > 0 {
			ev.AvgFirstTurnDurationMs = int(math.Round(float64(acc.firstDurSum) / float64(acc.firstDurCount)))
		}
		if len(acc.baseSamples) > 0 {
			sort.Ints(acc.baseSamples)
			ev.EstBasePromptTokens = acc.baseSamples[len(acc.baseSamples)/2]
		}
		if acc.warmCount > 0 {
			ev.AvgCacheHitRate = math.Round(acc.warmHitRateSum/float64(acc.warmCount)*10000) / 10000
		}
		if acc.passiveCount > 0 {
			ev.PassiveHitRate = math.Round(float64(acc.passiveHitSum)/float64(acc.passiveCount)*10000) / 10000
		}
		ev.StartupHealth = ClassifyStartupHealth(ev.FirstTurnCount, ev.AvgFirstTurnTokens)
		if ev.WarmTurnCount > 0 {
			ev.CacheHealth = ClassifyCacheHealth(ev.WarmTurnCount, ev.AvgCacheHitRate)
		} else {
			ev.CacheHealth = ClassifyCacheHealth(ev.PassiveEvalCount, ev.PassiveHitRate)
		}
		ev.OverallHealth = ClassifyOverallHealth(ev.StartupHealth, ev.CacheHealth)
		out = append(out, ev)
	}
	sort.Slice(out, func(i, j int) bool {
		ri := healthSeverityRank(out[i].OverallHealth)
		if rj := healthSeverityRank(out[j].OverallHealth); ri != rj {
			return ri < rj
		}
		si := out[i].FirstTurnCount + out[i].WarmTurnCount + out[i].PassiveEvalCount
		if sj := out[j].FirstTurnCount + out[j].WarmTurnCount + out[j].PassiveEvalCount; si != sj {
			return si > sj
		}
		return out[i].Harness < out[j].Harness
	})
	return out
}

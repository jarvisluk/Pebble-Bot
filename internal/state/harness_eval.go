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
type contextSessionTurnKey struct {
	sessionID string
	turn      int
}

type harnessEvalRotSample struct {
	harnessName, newSessID string
	actual                 int
}

type harnessEvalObsBucket struct {
	cnt, hits int
}

type harnessEvalTurnRow struct {
	id              int64
	harnessName     string
	sessionID       string
	turn            int
	ctxTokens       int
	firstStepTokens int
	hasTools        bool
	cacheRead       int64
	cacheWrite      int64
	effHitRate      float64
	coldReason      string
	durMs           int64
	rankBits        uint8
}

func buildHarnessCacheEvaluations(
	rotFirstBySession map[string]int,
	rotSamples []harnessEvalRotSample,
	baseByHarness map[string][]int,
	bestByTurn map[contextSessionTurnKey]harnessEvalTurnRow,
	obsByHarness map[string]harnessEvalObsBucket,
) []HarnessCacheEval {
	type accum struct {
		firstTokens                 []int
		firstDurSum                 int64
		firstDurCount               int
		baseSamples                 []int
		warmCount                   int
		warmHitRateSum              float64
		cacheReadSum, cacheWriteSum int64
		passiveCount, passiveHitSum int
	}
	byHarness := map[string]*accum{}
	ensure := func(raw string) *accum {
		k := strings.ToLower(strings.TrimSpace(raw))
		if k == "" {
			return nil
		}
		if a, ok := byHarness[k]; ok {
			return a
		}
		a := &accum{}
		byHarness[k] = a
		return a
	}
	for hName, samples := range baseByHarness {
		if acc := ensure(hName); acc != nil && len(samples) > 0 {
			acc.baseSamples = samples
		}
	}
	seenFirstTurnSessions := map[string]bool{}
	for _, m := range bestByTurn {
		acc := ensure(m.harnessName)
		if acc == nil {
			continue
		}
		resumedFailedFirstTurn := m.turn == 1 && (m.coldReason == string(ColdReasonProviderTTLExpired) || m.coldReason == string(ColdReasonImplicitCacheMiss))
		if m.turn == 1 && !resumedFailedFirstTurn {
			startTokens := m.firstStepTokens
			if startTokens <= 0 && m.sessionID != "" {
				startTokens = rotFirstBySession[m.sessionID]
			}
			if startTokens <= 0 && !m.hasTools {
				startTokens = m.ctxTokens
			}
			if startTokens > 0 {
				if acc.firstTokens = append(acc.firstTokens, startTokens); m.sessionID != "" {
					seenFirstTurnSessions[m.sessionID] = true
				}
				if m.durMs > 0 {
					acc.firstDurSum += m.durMs
					acc.firstDurCount++
				}
			}
			continue
		}
		expectedColdFresh := ColdReason(m.coldReason).IsExpectedFreshColdStart()
		if m.effHitRate >= 0 {
			acc.cacheReadSum += m.cacheRead
			acc.cacheWriteSum += m.cacheWrite
			if m.effHitRate > 0 || !expectedColdFresh {
				rate := min(max(m.effHitRate, 0), 1)
				acc.warmCount++
				acc.warmHitRateSum += rate
			}
		} else if m.cacheRead > 0 || m.cacheWrite > 0 {
			acc.cacheReadSum += m.cacheRead
			acc.cacheWriteSum += m.cacheWrite
			if !m.hasTools && m.ctxTokens > 0 && !expectedColdFresh {
				rate := min(max(float64(m.cacheRead)/float64(m.ctxTokens), 0), 1)
				acc.warmCount++
				acc.warmHitRateSum += rate
			}
		}
	}
	for _, rs := range rotSamples {
		acc := ensure(rs.harnessName)
		if acc == nil || rs.actual <= 0 {
			continue
		}
		if rs.newSessID == "" || !seenFirstTurnSessions[rs.newSessID] {
			if acc.firstTokens = append(acc.firstTokens, rs.actual); rs.newSessID != "" {
				seenFirstTurnSessions[rs.newSessID] = true
			}
		}
	}
	for hName, b := range obsByHarness {
		if acc := ensure(hName); acc != nil {
			acc.passiveCount += b.cnt
			acc.passiveHitSum += b.hits
		}
	}
	out := make([]HarnessCacheEval, 0, len(byHarness))
	for harnessName, acc := range byHarness {
		ev := HarnessCacheEval{Harness: harnessName, FirstTurnCount: len(acc.firstTokens), WarmTurnCount: acc.warmCount, PassiveEvalCount: acc.passiveCount, TotalCacheReadTokens: acc.cacheReadSum, TotalCacheWriteTokens: acc.cacheWriteSum}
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
		if ev.StartupHealth = ClassifyStartupHealth(ev.FirstTurnCount, ev.AvgFirstTurnTokens); ev.WarmTurnCount > 0 {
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

func (s *Store) getHarnessCacheEvaluations(botID, cutoff string) ([]HarnessCacheEval, error) {
	rotFirstBySession := map[string]int{}
	var rotSamples []harnessEvalRotSample
	baseByHarness := map[string][]int{}
	rotWhere, rotArgs := `created_at >= ? AND completed_at != '' AND actual_first_turn_context_tokens > 0 AND reason != 'auto_compact' AND harness != ''`, []any{cutoff}
	if botID != "" {
		rotWhere += ` AND bot_id = ?`
		rotArgs = append(rotArgs, botID)
	}
	rotRows, err := s.reader().Query(`
		SELECT LOWER(harness), new_session_id, actual_first_turn_context_tokens, seed_chars, memory_snapshot_chars
		FROM context_rotations
		WHERE `+rotWhere, rotArgs...)
	if err != nil {
		return nil, err
	}
	for rotRows.Next() {
		var harnessName, newSessID string
		var actual, seedChars, memChars int
		if err := rotRows.Scan(&harnessName, &newSessID, &actual, &seedChars, &memChars); err != nil {
			rotRows.Close()
			return nil, err
		}
		k := strings.ToLower(strings.TrimSpace(harnessName))
		if k == "" || actual <= 0 {
			continue
		}
		if newSessID != "" {
			rotFirstBySession[newSessID] = actual
		}
		rotSamples = append(rotSamples, harnessEvalRotSample{harnessName: k, newSessID: newSessID, actual: actual})
		varEst := (seedChars + memChars) / 3
		base := actual - varEst
		if base < 1000 {
			base = actual / 2
		}
		if base > 0 {
			baseByHarness[k] = append(baseByHarness[k], base)
		}
	}
	if err := rotRows.Err(); err != nil {
		rotRows.Close()
		return nil, err
	}
	rotRows.Close()
	msgWhere, msgArgs := `created_at >= ?`, []any{cutoff}
	if botID != "" {
		msgWhere = `bot_id = ? AND created_at >= ?`
		msgArgs = []any{botID, cutoff}
	}
	rows, err := s.reader().Query(
		`
		SELECT
			id,
			session_id,
			turn,
			context_tokens,
			first_step_context_tokens,
			CASE WHEN TRIM(tools_json) NOT IN ('', '[]') THEN 1 ELSE 0 END,
			cache_read_tokens,
			cache_write_tokens,
			cache_hit_rate,
			cold_reason,
			CASE WHEN TRIM(origin_host) != '' THEN 1 ELSE 0 END,
			duration_ms
		FROM messages
		WHERE `+msgWhere+`
		  AND turn > 0
		  AND role IN ('assistant', 'internal', 'bot_out', 'agent_reply')
	`,
		msgArgs...,
	)
	if err != nil {
		return nil, err
	}
	bestByTurn := make(map[contextSessionTurnKey]harnessEvalTurnRow, 64)
	seenSessionIDs := make(map[string]struct{}, 16)
	sessionIDs := make([]string, 0, 16)
	var rawColdReason []byte
	for rows.Next() {
		var id int64
		var sessionID string
		var hasToolsInt, hasOriginInt int
		var turn, ctxTokens, firstStepTokens int
		var cacheRead, cacheWrite, durMs int64
		var rawHitRate float64
		if err := rows.Scan(&id, &sessionID, &turn, &ctxTokens, &firstStepTokens, &hasToolsInt, &cacheRead, &cacheWrite, &rawHitRate, &rawColdReason, &hasOriginInt, &durMs); err != nil {
			rows.Close()
			return nil, err
		}
		hasTelemetry := rawHitRate > 0 || ctxTokens > 0 || firstStepTokens > 0 || cacheRead > 0 || cacheWrite > 0
		var rankBits uint8
		if hasTelemetry {
			rankBits |= 4
		}
		if hasOriginInt != 0 {
			rankBits |= 2
		}
		if rawHitRate >= 0 {
			rankBits |= 1
		}
		key := contextSessionTurnKey{sessionID: sessionID, turn: turn}
		if prev, exists := bestByTurn[key]; exists {
			if rankBits < prev.rankBits || (rankBits == prev.rankBits && id <= prev.id) {
				continue
			}
		} else if sessionID != "" {
			if _, ok := seenSessionIDs[sessionID]; !ok {
				seenSessionIDs[sessionID] = struct{}{}
				sessionIDs = append(sessionIDs, sessionID)
			}
		}
		effHitRate := -1.0
		if rawHitRate >= 0 && hasTelemetry {
			effHitRate = rawHitRate
		}
		bestByTurn[key] = harnessEvalTurnRow{
			id:              id,
			sessionID:       sessionID,
			turn:            turn,
			ctxTokens:       ctxTokens,
			firstStepTokens: firstStepTokens,
			hasTools:        hasToolsInt != 0,
			cacheRead:       cacheRead,
			cacheWrite:      cacheWrite,
			effHitRate:      effHitRate,
			coldReason:      strings.TrimSpace(string(rawColdReason)),
			durMs:           durMs,
			rankBits:        rankBits,
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	sessionMeta, err := s.loadSessionEvalMetaBatch(sessionIDs)
	if err != nil {
		return nil, err
	}
	for key, ev := range bestByTurn {
		meta := sessionMeta[key.sessionID]
		if meta.harness == "" {
			delete(bestByTurn, key)
			continue
		}
		ev.harnessName = meta.harness
		bestByTurn[key] = ev
	}
	obsWhere, obsArgs := `source = 'passive' AND created_at >= ? AND harness != ''`, []any{cutoff}
	if botID != "" {
		obsWhere += ` AND bot_id = ?`
		obsArgs = append(obsArgs, botID)
	}
	obsRows, err := s.reader().Query(
		`
		SELECT LOWER(harness), COUNT(*), COALESCE(SUM(CASE WHEN hit != 0 THEN 1 ELSE 0 END), 0)
		FROM cache_window_observations
		WHERE `+obsWhere+`
		GROUP BY LOWER(harness)
	`,
		obsArgs...,
	)
	if err != nil {
		return nil, err
	}
	obsByHarness := make(map[string]harnessEvalObsBucket, 8)
	for obsRows.Next() {
		var harnessName string
		var cnt, hits int
		if err := obsRows.Scan(&harnessName, &cnt, &hits); err != nil {
			obsRows.Close()
			return nil, err
		}
		k := strings.ToLower(strings.TrimSpace(harnessName))
		if k == "" {
			continue
		}
		b := obsByHarness[k]
		b.cnt += cnt
		b.hits += hits
		obsByHarness[k] = b
	}
	if err := obsRows.Err(); err != nil {
		obsRows.Close()
		return nil, err
	}
	obsRows.Close()
	return buildHarnessCacheEvaluations(rotFirstBySession, rotSamples, baseByHarness, bestByTurn, obsByHarness), nil
}

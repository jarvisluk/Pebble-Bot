package state

import (
	"math"
	"sort"
	"strings"
)

const (
	StartupHeavyThresholdTokens    = 25000
	StartupCriticalThresholdTokens = 45000
	CacheHitLowThreshold           = 0.70
	CacheHitCriticalThreshold      = 0.40
)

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

func (s *Store) getHarnessCacheEvaluations(botID, cutoff string) ([]HarnessCacheEval, error) {
	type accum struct {
		firstTokens    []int
		firstDurSum    int64
		firstDurCount  int
		baseSamples    []int
		warmCount      int
		warmHitRateSum float64
		cacheReadSum   int64
		cacheWriteSum  int64
		passiveCount   int
		passiveHitSum  int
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

	type rotFirstSample struct {
		harnessName string
		newSessID   string
		actual      int
	}
	rotFirstBySession := map[string]int{}
	var rotSamples []rotFirstSample

	rotWhere := `created_at >= ? AND completed_at != '' AND actual_first_turn_context_tokens > 0 AND reason != 'auto_compact' AND harness != ''`
	rotArgs := []any{cutoff}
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
		var (
			harnessName string
			newSessID   string
			actual      int
			seedChars   int
			memChars    int
		)
		if err := rotRows.Scan(&harnessName, &newSessID, &actual, &seedChars, &memChars); err != nil {
			rotRows.Close()
			return nil, err
		}
		acc := ensure(harnessName)
		if acc == nil || actual <= 0 {
			continue
		}
		if newSessID != "" {
			rotFirstBySession[newSessID] = actual
		}
		rotSamples = append(rotSamples, rotFirstSample{
			harnessName: harnessName,
			newSessID:   newSessID,
			actual:      actual,
		})
		varEst := (seedChars + memChars) / 3
		base := actual - varEst
		if base < 1000 {
			base = actual / 2
		}
		if base > 0 {
			acc.baseSamples = append(acc.baseSamples, base)
		}
	}
	if err := rotRows.Err(); err != nil {
		rotRows.Close()
		return nil, err
	}
	rotRows.Close()

	seenFirstTurnSessions := map[string]bool{}
	msgWhere := `m.created_at >= ? AND s.harness != ''`
	msgArgs := []any{cutoff}
	if botID != "" {
		msgWhere += ` AND m.bot_id = ?`
		msgArgs = append(msgArgs, botID)
	}

	rows, err := s.reader().Query(`
		SELECT
			LOWER(s.harness),
			m.session_id,
			m.turn,
			MAX(m.context_tokens),
			MAX(m.first_step_context_tokens),
			MAX(CASE WHEN TRIM(m.tools_json) NOT IN ('', '[]') THEN 1 ELSE 0 END),
			MAX(m.cache_read_tokens),
			MAX(m.cache_write_tokens),
			MAX(CASE
				WHEN m.role IN ('assistant', 'internal', 'bot_out', 'agent_reply')
				 AND m.cache_hit_rate >= 0
				 AND (m.cache_hit_rate > 0 OR m.context_tokens > 0 OR m.first_step_context_tokens > 0 OR m.cache_read_tokens > 0 OR m.cache_write_tokens > 0)
				THEN m.cache_hit_rate
				ELSE -1
			END),
			MAX(m.duration_ms)
		FROM messages m
		JOIN sessions s ON s.id = m.session_id
		WHERE `+msgWhere+`
		  AND m.turn > 0
		GROUP BY m.session_id, m.turn
	`, msgArgs...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var (
			harnessName      string
			sessionID        string
			turn             int
			ctxTokens        int
			firstStepTokens  int
			hasTools         int
			cacheRead        int64
			cacheWrite       int64
			hitRate          float64
			durMs            int64
		)
		if err := rows.Scan(&harnessName, &sessionID, &turn, &ctxTokens, &firstStepTokens, &hasTools, &cacheRead, &cacheWrite, &hitRate, &durMs); err != nil {
			rows.Close()
			return nil, err
		}
		acc := ensure(harnessName)
		if acc == nil {
			continue
		}
		if turn == 1 {
			startTokens := firstStepTokens
			if startTokens <= 0 && sessionID != "" {
				startTokens = rotFirstBySession[sessionID]
			}
			if startTokens <= 0 && hasTools == 0 {
				startTokens = ctxTokens
			}
			if startTokens > 0 {
				acc.firstTokens = append(acc.firstTokens, startTokens)
				if sessionID != "" {
					seenFirstTurnSessions[sessionID] = true
				}
				if durMs > 0 {
					acc.firstDurSum += durMs
					acc.firstDurCount++
				}
			}
			continue
		}
		if hitRate >= 0 {
			rate := hitRate
			if rate > 1 {
				rate = 1
			}
			if rate < 0 {
				rate = 0
			}
			acc.warmCount++
			acc.warmHitRateSum += rate
			acc.cacheReadSum += cacheRead
			acc.cacheWriteSum += cacheWrite
		} else if cacheRead > 0 || cacheWrite > 0 {
			acc.cacheReadSum += cacheRead
			acc.cacheWriteSum += cacheWrite
			if hasTools == 0 && ctxTokens > 0 {
				rate := float64(cacheRead) / float64(ctxTokens)
				if rate > 1 {
					rate = 1
				}
				if rate < 0 {
					rate = 0
				}
				acc.warmCount++
				acc.warmHitRateSum += rate
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	for _, rs := range rotSamples {
		acc := ensure(rs.harnessName)
		if acc == nil || rs.actual <= 0 {
			continue
		}
		if rs.newSessID == "" || !seenFirstTurnSessions[rs.newSessID] {
			acc.firstTokens = append(acc.firstTokens, rs.actual)
			if rs.newSessID != "" {
				seenFirstTurnSessions[rs.newSessID] = true
			}
		}
	}

	obsWhere := `source = 'passive' AND created_at >= ? AND harness != ''`
	obsArgs := []any{cutoff}
	if botID != "" {
		obsWhere += ` AND bot_id = ?`
		obsArgs = append(obsArgs, botID)
	}
	obsRows, err := s.reader().Query(`
		SELECT LOWER(harness), COUNT(*), COALESCE(SUM(CASE WHEN hit != 0 THEN 1 ELSE 0 END), 0)
		FROM cache_window_observations
		WHERE `+obsWhere+`
		GROUP BY LOWER(harness)
	`, obsArgs...)
	if err != nil {
		return nil, err
	}
	for obsRows.Next() {
		var (
			harnessName string
			cnt         int
			hits        int
		)
		if err := obsRows.Scan(&harnessName, &cnt, &hits); err != nil {
			obsRows.Close()
			return nil, err
		}
		acc := ensure(harnessName)
		if acc == nil {
			continue
		}
		acc.passiveCount += cnt
		acc.passiveHitSum += hits
	}
	if err := obsRows.Err(); err != nil {
		obsRows.Close()
		return nil, err
	}
	obsRows.Close()

	out := make([]HarnessCacheEval, 0, len(byHarness))
	for harnessName, acc := range byHarness {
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
			if p90Idx < 0 {
				p90Idx = 0
			}
			if p90Idx >= len(acc.firstTokens) {
				p90Idx = len(acc.firstTokens) - 1
			}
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
		rj := healthSeverityRank(out[j].OverallHealth)
		if ri != rj {
			return ri < rj
		}
		si := out[i].FirstTurnCount + out[i].WarmTurnCount + out[i].PassiveEvalCount
		sj := out[j].FirstTurnCount + out[j].WarmTurnCount + out[j].PassiveEvalCount
		if si != sj {
			return si > sj
		}
		return out[i].Harness < out[j].Harness
	})
	return out, nil
}

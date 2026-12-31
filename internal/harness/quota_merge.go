package harness

import (
	"math"
	"sort"
	"strings"
	"time"
)

// NodeQuotaError represents a whole-host quota fetch failure (e.g. peer offline or timeout).
type NodeQuotaError struct {
	PeerID   string `json:"peerId"`
	PeerName string `json:"peerName,omitempty"`
	Error    string `json:"error"`
}

// QuotaIssueItem describes a folded host-level or harness-level failure.
// When associated with an active account card it is attached to MergedQuotaAccount.HostIssues;
// otherwise it is collected in MergedClusterQuotasResult.Issues.
type QuotaIssueItem struct {
	Kind       string `json:"kind"` // "node_error" | "harness_issue"
	PeerID     string `json:"peerId"`
	PeerName   string `json:"peerName,omitempty"`
	HarnessID  string `json:"harnessId,omitempty"`
	Label      string `json:"label,omitempty"`
	Status     string `json:"status,omitempty"`
	ErrorCode  string `json:"errorCode,omitempty"`
	Error      string `json:"error,omitempty"`
	AccountKey string `json:"accountKey,omitempty"`
}

// MergedQuotaAccount is a deduplicated, account-centric quota view aggregated across hosts.
type MergedQuotaAccount struct {
	AccountKey      string           `json:"accountKey"`
	DisplayLabel    string           `json:"displayLabel,omitempty"`
	SourcePeers     []string         `json:"sourcePeers,omitempty"`
	SourceNames     []string         `json:"sourceNames,omitempty"`
	SharedHostCount int              `json:"sharedHostCount"`
	Quota           HarnessQuota     `json:"quota"`
	HostIssues      []QuotaIssueItem `json:"hostIssues,omitempty"`
}

// MergedClusterQuotasResult is the account-centric deduplicated quota payload plus
// folded single-host/unassociated issues.
type MergedClusterQuotasResult struct {
	Accounts []MergedQuotaAccount `json:"accounts"`
	Issues   []QuotaIssueItem     `json:"issues,omitempty"`
}

// MergeQuotaHistoryPoints merges multiple host history series for the same quota bucket:
//   - parses RFC3339/RFC3339Nano timestamps and drops invalid points
//   - sorts chronologically across all hosts
//   - deduplicates points within the same second by keeping the lower remaining percent
//   - runs cycle sanitization (bounds, upward reset jump truncation, non-increasing clamp)
//   - caps series length at 96 points while preserving first and most recent observations
func MergeQuotaHistoryPoints(series [][]QuotaHistoryPoint, minTime, maxTime time.Time, currentRem *float64) []QuotaHistoryPoint {
	total := 0
	for _, s := range series {
		total += len(s)
	}
	if total == 0 {
		return nil
	}
	type rawPt struct {
		ts  time.Time
		rem float64
	}
	parsed := make([]rawPt, 0, total)
	for _, s := range series {
		for _, pt := range s {
			raw := strings.TrimSpace(pt.Timestamp)
			if raw == "" {
				continue
			}
			t, err := time.Parse(time.RFC3339Nano, raw)
			if err != nil {
				continue
			}
			rem := math.Max(0, math.Min(100, math.Round(pt.RemainingPercent*10)/10))
			parsed = append(parsed, rawPt{ts: t.UTC(), rem: rem})
		}
	}
	if len(parsed) == 0 {
		return nil
	}
	sort.SliceStable(parsed, func(i, j int) bool {
		return parsed[i].ts.Before(parsed[j].ts)
	})

	// Deduplicate points falling in the same second, keeping the lower remaining
	// percent so concurrent host observations stay monotonic within the cycle.
	dedup := make([]QuotaHistoryPoint, 0, len(parsed))
	var lastSec int64
	hasLast := false
	for _, p := range parsed {
		sec := p.ts.Truncate(time.Second).Unix()
		if hasLast && sec == lastSec {
			if p.rem < dedup[len(dedup)-1].RemainingPercent {
				dedup[len(dedup)-1].RemainingPercent = p.rem
			}
			continue
		}
		dedup = append(dedup, QuotaHistoryPoint{
			Timestamp:        p.ts.UTC().Format(time.RFC3339),
			RemainingPercent: p.rem,
		})
		lastSec = sec
		hasLast = true
	}

	cleaned := sanitizeCycleHistoryPoints(dedup, minTime, maxTime, currentRem)
	const maxHistoryPoints = 96
	if len(cleaned) > maxHistoryPoints {
		trimmed := make([]QuotaHistoryPoint, 0, maxHistoryPoints)
		trimmed = append(trimmed, cleaned[0])
		trimmed = append(trimmed, cleaned[len(cleaned)-(maxHistoryPoints-1):]...)
		cleaned = trimmed
	}
	return cleaned
}

func quotaSyntheticBucketCount(q HarnessQuota) int {
	n := 0
	for _, g := range q.Groups {
		for _, b := range g.Buckets {
			if !b.Disabled && b.SyntheticReset {
				n++
			}
		}
	}
	return n
}

func quotaActiveBucketCount(q HarnessQuota) int {
	n := 0
	for _, g := range q.Groups {
		for _, b := range g.Buckets {
			if !b.Disabled && b.RemainingPercent != nil {
				n++
			}
		}
	}
	if q.Credits != nil {
		n++
	}
	return n
}

func parseQuotaTime(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// isBetterLiveQuota reports whether candidate should beat current as the primary snapshot
// for a deduplicated account:
//  1. Prefer snapshots without syntheticReset (or with fewer synthetic-reset buckets).
//  2. Prefer newer fetchedAt timestamp.
//  3. Prefer richer active bucket/credit data.
//  4. Deterministic tie-break on peerId.
func isBetterLiveQuota(candidate, current HarnessQuota) bool {
	cSynth := quotaSyntheticBucketCount(candidate)
	curSynth := quotaSyntheticBucketCount(current)
	if cSynth != curSynth {
		return cSynth < curSynth
	}
	cTime := parseQuotaTime(candidate.FetchedAt)
	curTime := parseQuotaTime(current.FetchedAt)
	if !cTime.Equal(curTime) {
		return cTime.After(curTime)
	}
	cBuckets := quotaActiveBucketCount(candidate)
	curBuckets := quotaActiveBucketCount(current)
	if cBuckets != curBuckets {
		return cBuckets > curBuckets
	}
	return strings.TrimSpace(candidate.PeerID) < strings.TrimSpace(current.PeerID)
}

func quotaBucketMergeKey(g QuotaGroup, b QuotaBucket) string {
	gKey := strings.ToLower(strings.TrimSpace(cmpOr(strings.TrimSpace(g.ID), strings.TrimSpace(g.Name))))
	bKey := strings.ToLower(strings.TrimSpace(cmpOr(strings.TrimSpace(b.ID), strings.TrimSpace(b.Label))))
	return gKey + "|" + bKey
}

func cloneQuotaBucket(b QuotaBucket) QuotaBucket {
	cb := b
	if b.UsedPercent != nil {
		v := *b.UsedPercent
		cb.UsedPercent = &v
	}
	if b.RemainingPercent != nil {
		v := *b.RemainingPercent
		cb.RemainingPercent = &v
	}
	if len(b.History) > 0 {
		cb.History = make([]QuotaHistoryPoint, len(b.History))
		copy(cb.History, b.History)
	}
	return cb
}

func quotaHarnessSortRank(harnessID string) int {
	switch strings.ToLower(strings.TrimSpace(harnessID)) {
	case "agy":
		return 0
	case "codex":
		return 1
	case "claude":
		return 2
	case "grok":
		return 3
	case "dsh":
		return 4
	default:
		return 100
	}
}

// MergeClusterQuotas merges multi-host harness quota snapshots into an account-centric,
// deduplicated list plus folded single-host / unassociated issues:
//   - agy / codex dedup by (harnessId, lower(email))
//   - grok dedup by (harnessId, team:<id>)
//   - no-email harnesses (claude, dsh, or empty/non-email entries) dedup when accountAliases
//     assigns the same alias across hosts; otherwise remain separated per source host
//   - among status=="ok" snapshots for the same account, prefers non-syntheticReset and latest fetchedAt
//   - merges bucket history across contributing hosts by timestamp and sanitizes for the current cycle
//   - attaches single-host needs_login/error issues to their live account card when associated,
//     and folds nodeErrors + unassociated harness issues into Issues.
func MergeClusterQuotas(quotas []HarnessQuota, nodeErrors []NodeQuotaError, aliases map[string]string, now time.Time) MergedClusterQuotasResult {
	type liveBucket struct {
		accountKey   string
		displayLabel string
		entries      []HarnessQuota
		issues       []QuotaIssueItem
	}

	byKey := make(map[string]*liveBucket)
	var pendingIssues []QuotaIssueItem

	for _, q := range quotas {
		status := strings.ToLower(strings.TrimSpace(q.Status))
		switch status {
		case "ok":
			acctKey, displayLabel := NormalizeAccountKey(q.HarnessID, q.PeerID, q.Account, aliases)
			grp, ok := byKey[acctKey]
			if !ok {
				grp = &liveBucket{
					accountKey:   acctKey,
					displayLabel: displayLabel,
				}
				byKey[acctKey] = grp
			} else if grp.displayLabel == "" && displayLabel != "" {
				grp.displayLabel = displayLabel
			}
			grp.entries = append(grp.entries, q)
		case "needs_login", "error":
			acctKey, _ := NormalizeAccountKey(q.HarnessID, q.PeerID, q.Account, aliases)
			pendingIssues = append(pendingIssues, QuotaIssueItem{
				Kind:       "harness_issue",
				PeerID:     strings.TrimSpace(q.PeerID),
				PeerName:   strings.TrimSpace(q.PeerName),
				HarnessID:  strings.ToLower(strings.TrimSpace(q.HarnessID)),
				Label:      strings.TrimSpace(q.Label),
				Status:     status,
				ErrorCode:  strings.TrimSpace(q.ErrorCode),
				Error:      strings.TrimSpace(q.Error),
				AccountKey: acctKey,
			})
		}
	}

	issues := make([]QuotaIssueItem, 0, len(nodeErrors)+len(pendingIssues))
	for _, ne := range nodeErrors {
		errMsg := strings.TrimSpace(ne.Error)
		if errMsg == "" {
			continue
		}
		issues = append(issues, QuotaIssueItem{
			Kind:     "node_error",
			PeerID:   strings.TrimSpace(ne.PeerID),
			PeerName: strings.TrimSpace(ne.PeerName),
			Error:    errMsg,
		})
	}
	for _, iss := range pendingIssues {
		if grp, ok := byKey[iss.AccountKey]; ok {
			grp.issues = append(grp.issues, iss)
		} else {
			issues = append(issues, iss)
		}
	}

	accounts := make([]MergedQuotaAccount, 0, len(byKey))
	for _, grp := range byKey {
		winnerIdx := 0
		for i := 1; i < len(grp.entries); i++ {
			if isBetterLiveQuota(grp.entries[i], grp.entries[winnerIdx]) {
				winnerIdx = i
			}
		}
		winner := cloneHarnessQuota(grp.entries[winnerIdx])
		_, winnerLabel := NormalizeAccountKey(winner.HarnessID, winner.PeerID, winner.Account, aliases)
		displayLabel := cmpOr(winnerLabel, grp.displayLabel)

		// Collect deduplicated contributing hosts.
		type peerRef struct {
			id   string
			name string
		}
		peerMap := make(map[string]peerRef, len(grp.entries))
		for _, ent := range grp.entries {
			pid := strings.TrimSpace(ent.PeerID)
			pname := strings.TrimSpace(ent.PeerName)
			if pid == "" {
				continue
			}
			k := strings.ToLower(pid)
			if existing, exists := peerMap[k]; !exists {
				peerMap[k] = peerRef{id: pid, name: cmpOr(pname, pid)}
			} else if existing.name == existing.id && pname != "" {
				peerMap[k] = peerRef{id: existing.id, name: pname}
			}
		}
		peers := make([]peerRef, 0, len(peerMap))
		for _, pr := range peerMap {
			peers = append(peers, pr)
		}
		sort.Slice(peers, func(i, j int) bool {
			li, lj := strings.ToLower(peers[i].name), strings.ToLower(peers[j].name)
			if li != lj {
				return li < lj
			}
			return peers[i].id < peers[j].id
		})
		sourcePeers := make([]string, 0, len(peers))
		sourceNames := make([]string, 0, len(peers))
		for _, pr := range peers {
			sourcePeers = append(sourcePeers, pr.id)
			sourceNames = append(sourceNames, pr.name)
		}
		sharedCnt := len(sourcePeers)
		if sharedCnt == 0 {
			sharedCnt = 1
		}

		// Determine reference time for window bounds.
		refTime := now.UTC()
		winnerFetched := parseQuotaTime(winner.FetchedAt)
		if refTime.IsZero() {
			if !winnerFetched.IsZero() {
				refTime = winnerFetched
			} else {
				refTime = time.Now().UTC()
			}
		} else if !winnerFetched.IsZero() && winnerFetched.Before(refTime) {
			refTime = winnerFetched
		}

		// Merge per-bucket history across all contributing hosts (and substitute
		// a non-synthetic bucket if the winner had a partial synthetic reset).
		for gi := range winner.Groups {
			g := &winner.Groups[gi]
			for bi := range g.Buckets {
				b := &g.Buckets[bi]
				if b.WindowMinutes <= 0 {
					b.WindowMinutes = inferQuotaWindowMinutes(b.Window, b.Label)
				}
				if b.Disabled {
					continue
				}
				targetKey := quotaBucketMergeKey(*g, *b)

				if b.SyntheticReset {
					var bestReal *QuotaBucket
					var bestRealTime time.Time
					for _, ent := range grp.entries {
						entTime := parseQuotaTime(ent.FetchedAt)
						for _, eg := range ent.Groups {
							for _, eb := range eg.Buckets {
								if eb.Disabled || eb.SyntheticReset || eb.RemainingPercent == nil {
									continue
								}
								if quotaBucketMergeKey(eg, eb) != targetKey {
									continue
								}
								if bestReal == nil || entTime.After(bestRealTime) {
									cp := cloneQuotaBucket(eb)
									bestReal = &cp
									bestRealTime = entTime
								}
							}
						}
					}
					if bestReal != nil {
						if bestReal.WindowMinutes <= 0 {
							bestReal.WindowMinutes = inferQuotaWindowMinutes(bestReal.Window, bestReal.Label)
						}
						*b = *bestReal
					}
				}

				if b.RemainingPercent == nil {
					continue
				}

				var seriesList [][]QuotaHistoryPoint
				for _, ent := range grp.entries {
					for _, eg := range ent.Groups {
						for _, eb := range eg.Buckets {
							if eb.Disabled || eb.SyntheticReset || len(eb.History) == 0 {
								continue
							}
							if quotaBucketMergeKey(eg, eb) != targetKey {
								continue
							}
							if strings.TrimSpace(b.ResetAt) != "" && strings.TrimSpace(eb.ResetAt) != "" && resetAtRolledOver(eb.ResetAt, b.ResetAt) {
								continue
							}
							seriesList = append(seriesList, eb.History)
						}
					}
				}

				var minTime, maxTime time.Time
				if rawReset := strings.TrimSpace(b.ResetAt); rawReset != "" && b.WindowMinutes > 0 {
					if rt := parseQuotaTime(rawReset); !rt.IsZero() {
						minTime = rt.Add(-time.Duration(b.WindowMinutes) * time.Minute)
						maxTime = rt
					}
				} else if b.WindowMinutes > 0 {
					minTime = refTime.Add(-time.Duration(b.WindowMinutes) * time.Minute)
				}
				b.History = MergeQuotaHistoryPoints(seriesList, minTime, maxTime, b.RemainingPercent)
			}
		}

		sortQuotaIssues(grp.issues)
		accounts = append(accounts, MergedQuotaAccount{
			AccountKey:      grp.accountKey,
			DisplayLabel:    displayLabel,
			SourcePeers:     sourcePeers,
			SourceNames:     sourceNames,
			SharedHostCount: sharedCnt,
			Quota:           winner,
			HostIssues:      grp.issues,
		})
	}

	sort.Slice(accounts, func(i, j int) bool {
		ri := quotaHarnessSortRank(accounts[i].Quota.HarnessID)
		rj := quotaHarnessSortRank(accounts[j].Quota.HarnessID)
		if ri != rj {
			return ri < rj
		}
		hi := strings.ToLower(accounts[i].Quota.HarnessID)
		hj := strings.ToLower(accounts[j].Quota.HarnessID)
		if hi != hj {
			return hi < hj
		}
		li := strings.ToLower(accounts[i].DisplayLabel)
		lj := strings.ToLower(accounts[j].DisplayLabel)
		if li != lj {
			return li < lj
		}
		return accounts[i].AccountKey < accounts[j].AccountKey
	})
	sortQuotaIssues(issues)

	return MergedClusterQuotasResult{
		Accounts: accounts,
		Issues:   issues,
	}
}

func sortQuotaIssues(issues []QuotaIssueItem) {
	sort.Slice(issues, func(i, j int) bool {
		if issues[i].Kind != issues[j].Kind {
			return issues[i].Kind > issues[j].Kind // "node_error" before "harness_issue"
		}
		pi := strings.ToLower(cmpOr(issues[i].PeerName, issues[i].PeerID))
		pj := strings.ToLower(cmpOr(issues[j].PeerName, issues[j].PeerID))
		if pi != pj {
			return pi < pj
		}
		if issues[i].PeerID != issues[j].PeerID {
			return issues[i].PeerID < issues[j].PeerID
		}
		if issues[i].HarnessID != issues[j].HarnessID {
			return issues[i].HarnessID < issues[j].HarnessID
		}
		return issues[i].Status < issues[j].Status
	})
}

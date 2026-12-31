package harness

import (
	"fmt"
	"math"
	"testing"
	"time"
)

func TestMergeClusterQuotas_AutoDedupAndNoBlindMerge(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 31, 12, 10, 0, 0, time.UTC)
	resetAt := "2026-12-31T15:00:00Z"

	quotas := []HarnessQuota{
		// agy: same email across two hosts -> auto-merged, latest fetchedAt wins
		{
			HarnessID: "agy",
			Label:     "Antigravity",
			Installed: true,
			Status:    "ok",
			Account:   "Alice@Example.COM",
			PeerID:    "mbp-1",
			PeerName:  "MacBook Pro",
			FetchedAt: "2026-12-31T12:00:00Z",
			Groups: []QuotaGroup{{
				Name: "Gemini Models",
				Buckets: []QuotaBucket{{
					ID:               "gemini-5h",
					Label:            "5-Hour",
					Window:           "5h",
					WindowMinutes:    300,
					RemainingPercent: ptrFloat(70),
					ResetAt:          resetAt,
				}},
			}},
		},
		{
			HarnessID: "agy",
			Label:     "Antigravity",
			Installed: true,
			Status:    "ok",
			Account:   "alice@example.com",
			PeerID:    "mac-mini",
			PeerName:  "Mac mini",
			FetchedAt: "2026-12-31T12:05:00Z",
			Groups: []QuotaGroup{{
				Name: "Gemini Models",
				Buckets: []QuotaBucket{{
					ID:               "gemini-5h",
					Label:            "5-Hour",
					Window:           "5h",
					WindowMinutes:    300,
					RemainingPercent: ptrFloat(62),
					ResetAt:          resetAt,
				}},
			}},
		},
		// codex: same email across two hosts -> auto-merged
		{
			HarnessID: "codex",
			Label:     "Codex",
			Installed: true,
			Status:    "ok",
			Account:   "dev@example.com",
			PeerID:    "mbp-1",
			PeerName:  "MacBook Pro",
			FetchedAt: "2026-12-31T12:02:00Z",
			Groups: []QuotaGroup{{
				ID:   "codex",
				Name: "Codex",
				Buckets: []QuotaBucket{{
					ID:               "codex-5h",
					Label:            "5-Hour Limit",
					Window:           "5h",
					WindowMinutes:    300,
					RemainingPercent: ptrFloat(48),
					ResetAt:          resetAt,
				}},
			}},
		},
		{
			HarnessID: "codex",
			Label:     "Codex",
			Installed: true,
			Status:    "ok",
			Account:   "DEV@EXAMPLE.COM",
			PeerID:    "predator",
			PeerName:  "Predator",
			FetchedAt: "2026-12-31T12:08:00Z",
			Groups: []QuotaGroup{{
				ID:   "codex",
				Name: "Codex",
				Buckets: []QuotaBucket{{
					ID:               "codex-5h",
					Label:            "5-Hour Limit",
					Window:           "5h",
					WindowMinutes:    300,
					RemainingPercent: ptrFloat(41),
					ResetAt:          resetAt,
				}},
			}},
		},
		// grok: same team:<id> across two hosts -> auto-merged
		{
			HarnessID: "grok",
			Label:     "Grok",
			Installed: true,
			Status:    "ok",
			Account:   "team:Team_42",
			PeerID:    "mbp-1",
			PeerName:  "MacBook Pro",
			FetchedAt: "2026-12-31T12:01:00Z",
			Credits:   &QuotaCreditBalance{Currency: "USD", Balance: ptrRawFloat(18.50), HasCredits: true, DisplayValue: "$18.50"},
		},
		{
			HarnessID: "grok",
			Label:     "Grok",
			Installed: true,
			Status:    "ok",
			Account:   "team:team_42",
			PeerID:    "mac-mini",
			PeerName:  "Mac mini",
			FetchedAt: "2026-12-31T12:09:00Z",
			Credits:   &QuotaCreditBalance{Currency: "USD", Balance: ptrRawFloat(17.25), HasCredits: true, DisplayValue: "$17.25"},
		},
		// claude: no aliases -> MUST remain separate per host
		{
			HarnessID: "claude",
			Label:     "Claude",
			Installed: true,
			Status:    "ok",
			PeerID:    "mbp-1",
			PeerName:  "MacBook Pro",
			FetchedAt: "2026-12-31T12:04:00Z",
			Groups: []QuotaGroup{{
				ID:   "claude",
				Name: "Claude",
				Buckets: []QuotaBucket{{
					ID:               "five_hour",
					Label:            "5-Hour",
					Window:           "5h",
					WindowMinutes:    300,
					RemainingPercent: ptrFloat(80),
					ResetAt:          resetAt,
				}},
			}},
		},
		{
			HarnessID: "claude",
			Label:     "Claude",
			Installed: true,
			Status:    "ok",
			PeerID:    "mac-mini",
			PeerName:  "Mac mini",
			FetchedAt: "2026-12-31T12:06:00Z",
			Groups: []QuotaGroup{{
				ID:   "claude",
				Name: "Claude",
				Buckets: []QuotaBucket{{
					ID:               "five_hour",
					Label:            "5-Hour",
					Window:           "5h",
					WindowMinutes:    300,
					RemainingPercent: ptrFloat(55),
					ResetAt:          resetAt,
				}},
			}},
		},
		// dsh: no aliases -> MUST remain separate per host
		{
			HarnessID: "dsh",
			Label:     "DeepSeek",
			Installed: true,
			Status:    "ok",
			PeerID:    "mbp-1",
			PeerName:  "MacBook Pro",
			FetchedAt: "2026-12-31T12:03:00Z",
			Credits:   &QuotaCreditBalance{Currency: "CNY", Balance: ptrRawFloat(50), HasCredits: true},
		},
		{
			HarnessID: "dsh",
			Label:     "DeepSeek",
			Installed: true,
			Status:    "ok",
			PeerID:    "predator",
			PeerName:  "Predator",
			FetchedAt: "2026-12-31T12:07:00Z",
			Credits:   &QuotaCreditBalance{Currency: "CNY", Balance: ptrRawFloat(99), HasCredits: true},
		},
		// unsupported & not_installed must be ignored
		{HarnessID: "opencode", Label: "OpenCode", Installed: true, Status: "unsupported", PeerID: "mbp-1"},
		{HarnessID: "pi", Label: "Pi", Installed: false, Status: "not_installed", PeerID: "mbp-1"},
	}

	res := MergeClusterQuotas(quotas, nil, nil, now)
	// Expected: 1 agy + 1 codex + 2 claude + 1 grok + 2 dsh = 7 accounts.
	if len(res.Accounts) != 7 {
		t.Fatalf("expected 7 merged accounts (1 agy, 1 codex, 2 claude, 1 grok, 2 dsh), got %d: %+v", len(res.Accounts), res.Accounts)
	}
	if len(res.Issues) != 0 {
		t.Fatalf("expected 0 issues, got %+v", res.Issues)
	}

	byHarness := map[string][]MergedQuotaAccount{}
	for _, a := range res.Accounts {
		byHarness[a.Quota.HarnessID] = append(byHarness[a.Quota.HarnessID], a)
	}
	if len(byHarness["agy"]) != 1 || byHarness["agy"][0].SharedHostCount != 2 || *byHarness["agy"][0].Quota.Groups[0].Buckets[0].RemainingPercent != 62 {
		t.Fatalf("agy did not auto-merge with freshest reading: %+v", byHarness["agy"])
	}
	if len(byHarness["codex"]) != 1 || byHarness["codex"][0].SharedHostCount != 2 || *byHarness["codex"][0].Quota.Groups[0].Buckets[0].RemainingPercent != 41 {
		t.Fatalf("codex did not auto-merge with freshest reading: %+v", byHarness["codex"])
	}
	if len(byHarness["grok"]) != 1 || byHarness["grok"][0].SharedHostCount != 2 || byHarness["grok"][0].DisplayLabel != "team:team_42" || *byHarness["grok"][0].Quota.Credits.Balance != 17.25 {
		t.Fatalf("grok did not auto-merge by team:<id>: %+v", byHarness["grok"])
	}
	if len(byHarness["claude"]) != 2 || len(byHarness["dsh"]) != 2 {
		t.Fatalf("unaliased claude/dsh must NOT blindly merge: claude=%d dsh=%d", len(byHarness["claude"]), len(byHarness["dsh"]))
	}

	// Now configure matching accountAliases for claude and dsh -> both merge into 1 each!
	aliases := map[string]string{
		"mbp-1:claude":    "Work Claude",
		"mac-mini:claude": "work claude",
		"mbp-1:dsh":       "Org DeepSeek",
		"predator:dsh":    "Org DeepSeek",
	}
	resAliased := MergeClusterQuotas(quotas, nil, aliases, now)
	if len(resAliased.Accounts) != 5 {
		t.Fatalf("expected 5 merged accounts with claude/dsh aliases, got %d", len(resAliased.Accounts))
	}
	byHarnessAliased := map[string][]MergedQuotaAccount{}
	for _, a := range resAliased.Accounts {
		byHarnessAliased[a.Quota.HarnessID] = append(byHarnessAliased[a.Quota.HarnessID], a)
	}
	if len(byHarnessAliased["claude"]) != 1 || byHarnessAliased["claude"][0].SharedHostCount != 2 || *byHarnessAliased["claude"][0].Quota.Groups[0].Buckets[0].RemainingPercent != 55 {
		t.Fatalf("aliased claude did not merge properly: %+v", byHarnessAliased["claude"])
	}
	if len(byHarnessAliased["dsh"]) != 1 || byHarnessAliased["dsh"][0].SharedHostCount != 2 || *byHarnessAliased["dsh"][0].Quota.Credits.Balance != 99 {
		t.Fatalf("aliased dsh did not merge properly: %+v", byHarnessAliased["dsh"])
	}
}

func TestMergeClusterQuotas_PrefersNonSyntheticOverNewerSyntheticReset(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 31, 16, 10, 0, 0, time.UTC)
	aliases := map[string]string{
		"mbp-1:claude":    "Personal Claude",
		"mac-mini:claude": "Personal Claude",
	}
	quotas := []HarnessQuota{
		// Host A: newer fetchedAt, but syntheticReset=true (stale clock rollover)
		{
			HarnessID: "claude",
			Label:     "Claude",
			Installed: true,
			Status:    "ok",
			PeerID:    "mbp-1",
			PeerName:  "MacBook Pro",
			FetchedAt: "2026-12-31T16:05:00Z",
			Groups: []QuotaGroup{{
				ID:   "claude",
				Name: "Claude",
				Buckets: []QuotaBucket{{
					ID:               "five_hour",
					Label:            "5-Hour",
					Window:           "5h",
					WindowMinutes:    300,
					RemainingPercent: ptrFloat(100),
					SyntheticReset:   true,
				}},
			}},
		},
		// Host B: slightly older fetchedAt, but real non-synthetic observation
		{
			HarnessID: "claude",
			Label:     "Claude",
			Installed: true,
			Status:    "ok",
			PeerID:    "mac-mini",
			PeerName:  "Mac mini",
			FetchedAt: "2026-12-31T15:50:00Z",
			Groups: []QuotaGroup{{
				ID:   "claude",
				Name: "Claude",
				Buckets: []QuotaBucket{{
					ID:               "five_hour",
					Label:            "5-Hour",
					Window:           "5h",
					WindowMinutes:    300,
					RemainingPercent: ptrFloat(76),
					ResetAt:          "2026-12-31T20:30:00Z",
					SyntheticReset:   false,
					History: []QuotaHistoryPoint{
						{Timestamp: "2026-12-31T15:35:00Z", RemainingPercent: 90},
						{Timestamp: "2026-12-31T15:50:00Z", RemainingPercent: 76},
					},
				}},
			}},
		},
	}

	res := MergeClusterQuotas(quotas, nil, aliases, now)
	if len(res.Accounts) != 1 {
		t.Fatalf("expected 1 merged claude account, got %d", len(res.Accounts))
	}
	b := res.Accounts[0].Quota.Groups[0].Buckets[0]
	if b.SyntheticReset {
		t.Fatal("expected non-synthetic snapshot to beat newer syntheticReset snapshot")
	}
	if b.RemainingPercent == nil || *b.RemainingPercent != 76 {
		t.Fatalf("expected remaining=76 from real snapshot, got %v", b.RemainingPercent)
	}
	if len(b.History) != 2 {
		t.Fatalf("expected real history preserved (2 points), got %+v", b.History)
	}
}

func TestMergeClusterQuotas_HistoryMergeAndSanitization(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 31, 12, 10, 0, 0, time.UTC)
	curReset := "2026-12-31T15:00:00Z"
	oldReset := "2026-12-31T10:00:00Z"

	quotas := []HarnessQuota{
		// Host A: awake all morning with rich burn curve + duplicate timestamp at 11:00
		{
			HarnessID: "codex",
			Label:     "Codex",
			Installed: true,
			Status:    "ok",
			Account:   "user@example.com",
			PeerID:    "mbp-1",
			PeerName:  "MacBook Pro",
			FetchedAt: "2026-12-31T11:55:00Z",
			Groups: []QuotaGroup{{
				ID:   "codex",
				Name: "Codex",
				Buckets: []QuotaBucket{{
					ID:               "codex-5h",
					Label:            "5-Hour Limit",
					Window:           "5h",
					WindowMinutes:    300,
					RemainingPercent: ptrFloat(48),
					ResetAt:          curReset,
					History: []QuotaHistoryPoint{
						{Timestamp: "2026-12-31T10:15:00Z", RemainingPercent: 95},
						{Timestamp: "2026-12-31T11:00:00Z", RemainingPercent: 72},
						{Timestamp: "2026-12-31T11:55:00Z", RemainingPercent: 48},
					},
				}},
			}},
		},
		// Host B: just woke up with newer fetchedAt and only 1 point (+ same-second point at 11:00 with TZ offset)
		{
			HarnessID: "codex",
			Label:     "Codex",
			Installed: true,
			Status:    "ok",
			Account:   "user@example.com",
			PeerID:    "mac-mini",
			PeerName:  "Mac mini",
			FetchedAt: "2026-12-31T12:05:00Z",
			Groups: []QuotaGroup{{
				ID:   "codex",
				Name: "Codex",
				Buckets: []QuotaBucket{{
					ID:               "codex-5h",
					Label:            "5-Hour Limit",
					Window:           "5h",
					WindowMinutes:    300,
					RemainingPercent: ptrFloat(40),
					ResetAt:          curReset,
					History: []QuotaHistoryPoint{
						{Timestamp: "2026-12-31T19:00:00+08:00", RemainingPercent: 70}, // same instant as 11:00:00Z, lower pct wins
						{Timestamp: "2026-12-31T12:05:00Z", RemainingPercent: 40},
					},
				}},
			}},
		},
		// Host C: lagging host still on previous cycle (oldReset) -> its history MUST be excluded
		{
			HarnessID: "codex",
			Label:     "Codex",
			Installed: true,
			Status:    "ok",
			Account:   "user@example.com",
			PeerID:    "old-box",
			PeerName:  "Old Box",
			FetchedAt: "2026-12-31T09:50:00Z",
			Groups: []QuotaGroup{{
				ID:   "codex",
				Name: "Codex",
				Buckets: []QuotaBucket{{
					ID:               "codex-5h",
					Label:            "5-Hour Limit",
					Window:           "5h",
					WindowMinutes:    300,
					RemainingPercent: ptrFloat(5),
					ResetAt:          oldReset,
					History: []QuotaHistoryPoint{
						{Timestamp: "2026-12-31T09:00:00Z", RemainingPercent: 15},
						{Timestamp: "2026-12-31T09:50:00Z", RemainingPercent: 5},
					},
				}},
			}},
		},
	}

	res := MergeClusterQuotas(quotas, nil, nil, now)
	if len(res.Accounts) != 1 {
		t.Fatalf("expected 1 merged codex account, got %d", len(res.Accounts))
	}
	b := res.Accounts[0].Quota.Groups[0].Buckets[0]
	if *b.RemainingPercent != 40 {
		t.Fatalf("expected freshest remaining=40, got %.1f", *b.RemainingPercent)
	}
	want := []QuotaHistoryPoint{
		{Timestamp: "2026-12-31T10:15:00Z", RemainingPercent: 95},
		{Timestamp: "2026-12-31T11:00:00Z", RemainingPercent: 70},
		{Timestamp: "2026-12-31T11:55:00Z", RemainingPercent: 48},
		{Timestamp: "2026-12-31T12:05:00Z", RemainingPercent: 40},
	}
	if len(b.History) != len(want) {
		t.Fatalf("merged history len=%d, want %d: got %+v", len(b.History), len(want), b.History)
	}
	for i := range want {
		if b.History[i].Timestamp != want[i].Timestamp || math.Abs(b.History[i].RemainingPercent-want[i].RemainingPercent) > 1e-6 {
			t.Fatalf("history[%d] = %+v, want %+v", i, b.History[i], want[i])
		}
	}

	// Verify 96-point cap preserves first and last points.
	big := make([]QuotaHistoryPoint, 120)
	base := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	for i := range big {
		big[i] = QuotaHistoryPoint{
			Timestamp:        base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339),
			RemainingPercent: 100 - float64(i)*0.5,
		}
	}
	capped := MergeQuotaHistoryPoints([][]QuotaHistoryPoint{big}, base, base.Add(5*time.Hour), ptrFloat(40))
	if len(capped) != 96 {
		t.Fatalf("expected capped history len=96, got %d", len(capped))
	}
	if capped[0].Timestamp != big[0].Timestamp || capped[len(capped)-1].Timestamp != big[len(big)-1].Timestamp {
		t.Fatalf("cap must preserve first and last points: first=%v last=%v", capped[0], capped[len(capped)-1])
	}
	_ = fmt.Sprint(capped[0])
}

func TestMergeClusterQuotas_SingleHostErrorsAndIssueFolding(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 31, 12, 10, 0, 0, time.UTC)
	aliases := map[string]string{
		"mbp-1:claude":    "Main Claude",
		"mac-mini:claude": "Main Claude",
	}

	quotas := []HarnessQuota{
		// Codex healthy on mbp-1, rate-limited error on mac-mini (same email -> attaches to card HostIssues)
		{
			HarnessID: "codex",
			Label:     "Codex",
			Installed: true,
			Status:    "ok",
			Account:   "user@example.com",
			PeerID:    "mbp-1",
			PeerName:  "MacBook Pro",
			FetchedAt: "2026-12-31T12:05:00Z",
			Groups: []QuotaGroup{{
				ID:   "codex",
				Name: "Codex",
				Buckets: []QuotaBucket{{
					ID:               "codex-5h",
					Label:            "5-Hour Limit",
					Window:           "5h",
					RemainingPercent: ptrFloat(55),
				}},
			}},
		},
		{
			HarnessID: "codex",
			Label:     "Codex",
			Installed: true,
			Status:    "error",
			ErrorCode: "rate_limited",
			Error:     "HTTP 429",
			Account:   "user@example.com",
			PeerID:    "mac-mini",
			PeerName:  "Mac mini",
		},
		// Codex logged out on predator (empty account -> unassociated -> folds into bottom Issues)
		{
			HarnessID: "codex",
			Label:     "Codex",
			Installed: true,
			Status:    "needs_login",
			ErrorCode: "needs_login",
			PeerID:    "predator",
			PeerName:  "Predator",
		},
		// Claude healthy on mbp-1, error on mac-mini with same alias -> attaches to card HostIssues
		{
			HarnessID: "claude",
			Label:     "Claude",
			Installed: true,
			Status:    "ok",
			PeerID:    "mbp-1",
			PeerName:  "MacBook Pro",
			FetchedAt: "2026-12-31T12:05:00Z",
			Groups: []QuotaGroup{{
				ID:   "claude",
				Name: "Claude",
				Buckets: []QuotaBucket{{
					ID:               "five_hour",
					Label:            "5-Hour",
					Window:           "5h",
					RemainingPercent: ptrFloat(82),
				}},
			}},
		},
		{
			HarnessID: "claude",
			Label:     "Claude",
			Installed: true,
			Status:    "error",
			ErrorCode: "timeout",
			Error:     "timed out",
			PeerID:    "mac-mini",
			PeerName:  "Mac mini",
		},
		// Agy failed on ALL hosts -> no live card -> folds into bottom Issues
		{
			HarnessID: "agy",
			Label:     "Antigravity",
			Installed: true,
			Status:    "needs_login",
			ErrorCode: "needs_login",
			Account:   "expired@example.com",
			PeerID:    "mbp-1",
			PeerName:  "MacBook Pro",
		},
	}

	nodeErrors := []NodeQuotaError{
		{PeerID: "offline-box", PeerName: "Offline Box", Error: "peer unreachable"},
	}

	res := MergeClusterQuotas(quotas, nodeErrors, aliases, now)
	if len(res.Accounts) != 2 {
		t.Fatalf("expected 2 healthy accounts (codex + claude), got %d: %+v", len(res.Accounts), res.Accounts)
	}
	for _, a := range res.Accounts {
		if len(a.HostIssues) != 1 || a.HostIssues[0].PeerID != "mac-mini" {
			t.Fatalf("expected 1 attached host issue from mac-mini on %s, got %+v", a.Quota.HarnessID, a.HostIssues)
		}
		if a.Quota.Status != "ok" {
			t.Fatalf("expected healthy ok quota preserved on %s, got %q", a.Quota.HarnessID, a.Quota.Status)
		}
	}

	// Bottom Issues should contain: 1 node_error (offline-box) + 2 unassociated harness_issues (agy on mbp-1, codex on predator).
	if len(res.Issues) != 3 {
		t.Fatalf("expected 3 folded bottom issues, got %d: %+v", len(res.Issues), res.Issues)
	}
	if res.Issues[0].Kind != "node_error" || res.Issues[0].PeerID != "offline-box" {
		t.Fatalf("expected node_error sorted first, got %+v", res.Issues[0])
	}
	seenUnassoc := map[string]bool{}
	for _, iss := range res.Issues[1:] {
		seenUnassoc[iss.PeerID+":"+iss.HarnessID+":"+iss.Status] = true
	}
	if !seenUnassoc["mbp-1:agy:needs_login"] || !seenUnassoc["predator:codex:needs_login"] {
		t.Fatalf("unexpected folded harness issues: %+v", res.Issues)
	}
}

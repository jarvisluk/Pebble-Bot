package harness

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// QuotaHistoryPoint records a timestamped remaining-percent observation within a cycle.
type QuotaHistoryPoint struct {
	Timestamp        string  `json:"ts"`
	RemainingPercent float64 `json:"remainingPercent"`
}

// QuotaBucket represents a single rate-limit or usage window (e.g. 5-hour or weekly).
type QuotaBucket struct {
	ID               string              `json:"id"`
	Label            string              `json:"label"`
	Window           string              `json:"window,omitempty"`
	WindowMinutes    int                 `json:"windowMinutes,omitempty"`
	UsedPercent      *float64            `json:"usedPercent,omitempty"`
	RemainingPercent *float64            `json:"remainingPercent,omitempty"`
	ResetAt          string              `json:"resetAt,omitempty"`
	Disabled         bool                `json:"disabled,omitempty"`
	Note             string              `json:"note,omitempty"`
	SyntheticReset   bool                `json:"syntheticReset,omitempty"`
	History          []QuotaHistoryPoint `json:"history,omitempty"`
}

// QuotaGroup groups related quota buckets (e.g. Gemini Models vs Claude and GPT models).
type QuotaGroup struct {
	ID          string        `json:"id,omitempty"`
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	Buckets     []QuotaBucket `json:"buckets"`
}

// QuotaCreditBalance represents monetary balance or extra-usage credits.
type QuotaCreditBalance struct {
	Currency     string   `json:"currency,omitempty"`
	Balance      *float64 `json:"balance,omitempty"`
	Used         *float64 `json:"used,omitempty"`
	Limit        *float64 `json:"limit,omitempty"`
	Unlimited    bool     `json:"unlimited,omitempty"`
	HasCredits   bool     `json:"hasCredits,omitempty"`
	DisplayValue string   `json:"displayValue,omitempty"`
}

// HarnessQuota is the normalized quota snapshot returned for a single harness.
type HarnessQuota struct {
	HarnessID  string              `json:"harnessId"`
	Label      string              `json:"label"`
	Installed  bool                `json:"installed"`
	AuthStatus string              `json:"authStatus,omitempty"`
	Status     string              `json:"status"`
	ErrorCode  string              `json:"errorCode,omitempty"`
	Error      string              `json:"error,omitempty"`
	Source     string              `json:"source,omitempty"`
	Plan       string              `json:"plan,omitempty"`
	Account    string              `json:"account,omitempty"`
	Groups     []QuotaGroup        `json:"groups,omitempty"`
	Credits    *QuotaCreditBalance `json:"credits,omitempty"`
	FetchedAt  string              `json:"fetchedAt,omitempty"`
	Cached     bool                `json:"cached,omitempty"`
	PeerID     string              `json:"peerId,omitempty"`
	PeerName   string              `json:"peerName,omitempty"`
}

const (
	quotaCacheTTL           = 180 * time.Second
	quotaMinRefreshInterval = 30 * time.Second
	quotaMaxStaleAge        = 30 * time.Minute
	quotaErrCacheTTL        = 60 * time.Second
	quotaRateLimitBackoff   = 5 * time.Minute
	quotaCircuitBreakTTL    = 15 * time.Minute
	quotaProbeTimeout       = 15 * time.Second
	quotaResetJumpThreshold = 1.5
)

type quotaCacheEntry struct {
	quota         HarnessQuota
	fetched       time.Time
	ttl           time.Duration
	circuitBroken bool
}

type quotaInflightCall struct {
	done  chan struct{}
	quota HarnessQuota
}

var (
	quotaCacheMu             sync.Mutex
	quotaCache               = make(map[string]quotaCacheEntry)
	quotaDiskLoaded          bool
	quotaCacheDiskPathFunc   = defaultQuotaCacheDiskPath
	quotaHistoryMu           sync.Mutex
	quotaHistory             = make(map[string]quotaHistorySeries)
	quotaHistoryLoaded       bool
	quotaHistoryDiskPathFunc = defaultQuotaHistoryDiskPath
	quotaInflight            = make(map[string]*quotaInflightCall)
	claudePassiveMu        sync.RWMutex
	claudePassiveQuota     *HarnessQuota
	quotaExecFunc           = defaultQuotaExec
	defaultQuotaExecPtr     = reflect.ValueOf(defaultQuotaExec).Pointer()
	quotaAgyLoginStatusFn   = defaultQueryAgyLoginStatus
	quotaClaudeAuthStatusFn = defaultQueryClaudeAuthStatus
	quotaHTTPClient         = newQuotaHTTPClient()
	quotaCodexRPCFn         = defaultQueryCodexRateLimits
	deepseekBalURL         = "https://api.deepseek.com/user/balance"
	xaiManagementBase      = "https://management-api.x.ai"
	quotaNowFunc           = time.Now
)

type quotaDiskEntry struct {
	Quota         HarnessQuota `json:"quota"`
	FetchedUnix   int64        `json:"fetchedUnix"`
	TTLSeconds    int64        `json:"ttlSeconds"`
	CircuitBroken bool         `json:"circuitBroken,omitempty"`
}

type quotaDiskFile struct {
	Version int                       `json:"version"`
	Entries map[string]quotaDiskEntry `json:"entries"`
}

func defaultQuotaCacheDiskPath() string {
	if flag.Lookup("test.v") != nil {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".pebble", "quota-cache.json")
}

type quotaHistorySeries struct {
	ResetAt       string              `json:"resetAt,omitempty"`
	WindowMinutes int                 `json:"windowMinutes,omitempty"`
	Points        []QuotaHistoryPoint `json:"points,omitempty"`
}

type quotaHistoryDiskFile struct {
	Version int                           `json:"version"`
	Series  map[string]quotaHistorySeries `json:"series"`
}

func defaultQuotaHistoryDiskPath() string {
	if flag.Lookup("test.v") != nil {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".pebble", "quota-history.json")
}

func ensureQuotaHistoryLoadedLocked() {
	if quotaHistoryLoaded {
		return
	}
	quotaHistoryLoaded = true
	path := strings.TrimSpace(quotaHistoryDiskPathFunc())
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return
	}
	var disk quotaHistoryDiskFile
	if json.Unmarshal(raw, &disk) != nil || len(disk.Series) == 0 {
		return
	}
	for k, s := range disk.Series {
		quotaHistory[k] = s
	}
}

func writeQuotaHistoryDiskFile(path string, file quotaHistoryDiskFile) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	data, err := json.Marshal(file)
	if err != nil {
		return
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func inferQuotaWindowMinutes(window, label string) int {
	w := strings.ToLower(strings.TrimSpace(window))
	l := strings.ToLower(strings.TrimSpace(label))
	switch w {
	case "5h", "5_hour", "five_hour":
		return 300
	case "weekly", "7d", "seven_day", "week":
		return 10080
	case "monthly", "30d", "month":
		return 43200
	case "daily", "24h", "1d", "day":
		return 1440
	}
	if len(w) >= 2 {
		unit := w[len(w)-1]
		if n, err := strconv.Atoi(w[:len(w)-1]); err == nil && n > 0 {
			switch unit {
			case 'm':
				return n
			case 'h':
				return n * 60
			case 'd':
				return n * 1440
			}
		}
	}
	switch {
	case strings.Contains(l, "5-hour") || strings.Contains(l, "five hour") || strings.Contains(l, "5 hour"):
		return 300
	case strings.Contains(l, "weekly") || strings.Contains(l, "7-day") || strings.Contains(l, "7 day"):
		return 10080
	case strings.Contains(l, "monthly") || strings.Contains(l, "30-day"):
		return 43200
	case strings.Contains(l, "daily") || strings.Contains(l, "24-hour"):
		return 1440
	}
	return 0
}

// ResetAtRolledOver reports whether next represents a new quota cycle relative to prev,
// absorbing minor clock/rounding jitter of up to 5 minutes into the same cycle.
func ResetAtRolledOver(prev, next string) bool {
	return resetAtRolledOver(prev, next)
}

func resetAtRolledOver(prev, next string) bool {
	prev = strings.TrimSpace(prev)
	next = strings.TrimSpace(next)
	if prev == "" || next == "" || prev == next {
		return false
	}
	t1, err1 := time.Parse(time.RFC3339, prev)
	t2, err2 := time.Parse(time.RFC3339, next)
	if err1 != nil || err2 != nil {
		return prev != next
	}
	diff := t2.Sub(t1)
	if diff < 0 {
		diff = -diff
	}
	return diff > 5*time.Minute
}

type parsedQuotaHistoryPoint struct {
	ts  time.Time
	raw string
	rem float64
}

// sanitizeCycleHistoryPoints removes observations from prior quota cycles:
//   - unparseable timestamps or timestamps outside [minTime, maxTime] (strictly no pre-cycle grace window)
//   - any points preceding an upward replenishment jump (>= quotaResetJumpThreshold, e.g. 0% -> 100%)
//   - all historical points if currentRem itself jumped upward relative to prior observations
//   - minor sub-threshold upward rounding jitter, clamped so a single cycle stays non-increasing
func sanitizeCycleHistoryPoints(pts []QuotaHistoryPoint, minTime, maxTime time.Time, currentRem *float64) []QuotaHistoryPoint {
	if len(pts) == 0 {
		return nil
	}
	parsed := make([]parsedQuotaHistoryPoint, 0, len(pts))
	outOfOrder := false
	for _, pt := range pts {
		raw := strings.TrimSpace(pt.Timestamp)
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			continue
		}
		rem := math.Max(0, math.Min(100, math.Round(pt.RemainingPercent*10)/10))
		if len(parsed) > 0 && t.Before(parsed[len(parsed)-1].ts) {
			outOfOrder = true
		}
		parsed = append(parsed, parsedQuotaHistoryPoint{ts: t.UTC(), raw: raw, rem: rem})
	}
	if len(parsed) == 0 {
		return nil
	}
	if outOfOrder {
		sort.SliceStable(parsed, func(i, j int) bool {
			return parsed[i].ts.Before(parsed[j].ts)
		})
	}

	// Truncate before any upward reset jump across the entire stored series first so pre-reset
	// troughs (e.g. 0% -> 100% when resetAt was omitted after reset) are discarded cleanly.
	cutIdx := 0
	minSinceCut := parsed[0].rem
	for i := 1; i < len(parsed); i++ {
		if parsed[i].rem-parsed[i-1].rem >= quotaResetJumpThreshold || parsed[i].rem-minSinceCut >= quotaResetJumpThreshold {
			cutIdx = i
			minSinceCut = parsed[i].rem
		} else if parsed[i].rem < minSinceCut {
			minSinceCut = parsed[i].rem
		}
	}
	parsed = parsed[cutIdx:]

	filtered := parsed[:0]
	for _, p := range parsed {
		if !minTime.IsZero() && p.ts.Before(minTime) {
			continue
		}
		if !maxTime.IsZero() && p.ts.After(maxTime) {
			continue
		}
		filtered = append(filtered, p)
	}
	if len(filtered) == 0 {
		return nil
	}

	if currentRem != nil {
		cur := math.Max(0, math.Min(100, math.Round(*currentRem*10)/10))
		minRem := filtered[0].rem
		for _, p := range filtered[1:] {
			if p.rem < minRem {
				minRem = p.rem
			}
		}
		lastRem := filtered[len(filtered)-1].rem
		if cur-lastRem >= quotaResetJumpThreshold || cur-minRem >= quotaResetJumpThreshold {
			return nil
		}
	}

	out := make([]QuotaHistoryPoint, len(filtered))
	prevRem := 100.0
	floorRem := 0.0
	if currentRem != nil {
		floorRem = math.Max(0, math.Min(100, math.Round(*currentRem*10)/10))
	}
	for i, p := range filtered {
		clamped := math.Min(prevRem, math.Max(floorRem, p.rem))
		prevRem = clamped
		out[i] = QuotaHistoryPoint{
			Timestamp:        p.raw,
			RemainingPercent: clamped,
		}
	}
	return out
}

func quotaHistoryPointsEqual(a, b []QuotaHistoryPoint) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Timestamp != b[i].Timestamp || math.Abs(a[i].RemainingPercent-b[i].RemainingPercent) > 1e-6 {
			return false
		}
	}
	return true
}

func cloneHarnessQuota(q HarnessQuota) HarnessQuota {
	cp := q
	if q.Credits != nil {
		cr := *q.Credits
		if q.Credits.Balance != nil {
			v := *q.Credits.Balance
			cr.Balance = &v
		}
		if q.Credits.Used != nil {
			v := *q.Credits.Used
			cr.Used = &v
		}
		if q.Credits.Limit != nil {
			v := *q.Credits.Limit
			cr.Limit = &v
		}
		cp.Credits = &cr
	}
	if len(q.Groups) > 0 {
		cp.Groups = make([]QuotaGroup, len(q.Groups))
		for gi, g := range q.Groups {
			cg := g
			if len(g.Buckets) > 0 {
				cg.Buckets = make([]QuotaBucket, len(g.Buckets))
				for bi, b := range g.Buckets {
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
					cg.Buckets[bi] = cb
				}
			}
			cp.Groups[gi] = cg
		}
	}
	return cp
}

func quotaHasExpiredResetAt(q HarnessQuota, now time.Time) bool {
	if q.Status != "ok" {
		return false
	}
	nowUTC := now.UTC()
	for _, g := range q.Groups {
		for _, b := range g.Buckets {
			if b.Disabled {
				continue
			}
			raw := strings.TrimSpace(b.ResetAt)
			if raw == "" {
				continue
			}
			if rt, err := time.Parse(time.RFC3339, raw); err == nil && !nowUTC.Before(rt.UTC()) {
				return true
			}
		}
	}
	return false
}

func sanitizeQuotaSnapshotForRead(q HarnessQuota, now time.Time) HarnessQuota {
	cp := cloneHarnessQuota(q)
	if cp.Status != "ok" || len(cp.Groups) == 0 {
		return cp
	}
	refTime := now.UTC()
	if rawFetched := strings.TrimSpace(cp.FetchedAt); rawFetched != "" {
		if ft, err := time.Parse(time.RFC3339, rawFetched); err == nil && ft.Before(refTime) {
			refTime = ft.UTC()
		}
	}
	for gi := range cp.Groups {
		for bi := range cp.Groups[gi].Buckets {
			b := &cp.Groups[gi].Buckets[bi]
			if b.WindowMinutes <= 0 {
				b.WindowMinutes = inferQuotaWindowMinutes(b.Window, b.Label)
			}
			if b.Disabled || b.RemainingPercent == nil || len(b.History) == 0 {
				continue
			}
			var minTime, maxTime time.Time
			if rawReset := strings.TrimSpace(b.ResetAt); rawReset != "" && b.WindowMinutes > 0 {
				if rt, err := time.Parse(time.RFC3339, rawReset); err == nil {
					minTime = rt.UTC().Add(-time.Duration(b.WindowMinutes) * time.Minute)
					maxTime = rt.UTC()
				}
			} else if b.WindowMinutes > 0 {
				minTime = refTime.Add(-time.Duration(b.WindowMinutes) * time.Minute)
			}
			b.History = sanitizeCycleHistoryPoints(b.History, minTime, maxTime, b.RemainingPercent)
		}
	}
	return cp
}

func recordAndAttachQuotaHistory(q *HarnessQuota, now time.Time) {
	if q == nil || q.Status != "ok" || len(q.Groups) == 0 {
		return
	}
	nowUTC := now.UTC()
	obsUTC := nowUTC
	if q.Source == "claude_stream_passive" {
		if ft, err := time.Parse(time.RFC3339, strings.TrimSpace(q.FetchedAt)); err == nil {
			obsUTC = ft.UTC()
		}
	}
	obsISO := obsUTC.Format(time.RFC3339)

	quotaHistoryMu.Lock()
	ensureQuotaHistoryLoadedLocked()
	changed := false

	for gi := range q.Groups {
		g := &q.Groups[gi]
		gKey := strings.TrimSpace(g.ID)
		if gKey == "" {
			gKey = strings.TrimSpace(g.Name)
		}
		for bi := range g.Buckets {
			b := &g.Buckets[bi]
			if b.WindowMinutes <= 0 {
				b.WindowMinutes = inferQuotaWindowMinutes(b.Window, b.Label)
			}
			if b.Disabled || b.RemainingPercent == nil {
				continue
			}
			rem := math.Round(*b.RemainingPercent*10) / 10
			bKey := q.HarnessID + "|" + gKey + "|" + cmpOr(strings.TrimSpace(b.ID), strings.TrimSpace(b.Label))
			series := quotaHistory[bKey]
			var minTime, maxTime time.Time

			if resetAtRolledOver(series.ResetAt, b.ResetAt) {
				series = quotaHistorySeries{}
				changed = true
			} else if prevResetRaw := strings.TrimSpace(series.ResetAt); prevResetRaw != "" && strings.TrimSpace(b.ResetAt) == "" {
				// Providers like Antigravity omit reset_time after a depleted/active cycle resets back to 100%.
				// Drop any observations recorded before the prior reset boundary and clear the expired resetAt.
				if prevReset, err := time.Parse(time.RFC3339, prevResetRaw); err == nil {
					minTime = prevReset.UTC()
					if !nowUTC.Before(prevReset.UTC()) || rem >= 99.9 {
						series.ResetAt = ""
						changed = true
					}
				} else {
					series.ResetAt = ""
					changed = true
				}
			}
			if b.ResetAt != "" && series.ResetAt != b.ResetAt {
				series.ResetAt = b.ResetAt
				changed = true
			}
			if b.WindowMinutes > 0 && series.WindowMinutes != b.WindowMinutes {
				series.WindowMinutes = b.WindowMinutes
				changed = true
			}

			if b.ResetAt != "" && b.WindowMinutes > 0 {
				if resetTime, err := time.Parse(time.RFC3339, b.ResetAt); err == nil {
					cycleStart := resetTime.UTC().Add(-time.Duration(b.WindowMinutes) * time.Minute)
					if minTime.IsZero() || cycleStart.After(minTime) {
						minTime = cycleStart
					}
					maxTime = resetTime.UTC()
				}
			} else if b.WindowMinutes > 0 {
				windowFloor := obsUTC.Add(-time.Duration(b.WindowMinutes) * time.Minute)
				if minTime.IsZero() || windowFloor.After(minTime) {
					minTime = windowFloor
				}
			}

			cleaned := sanitizeCycleHistoryPoints(series.Points, minTime, maxTime, &rem)
			if !quotaHistoryPointsEqual(series.Points, cleaned) {
				series.Points = cleaned
				changed = true
			}

			shouldAppend := len(series.Points) == 0
			if !shouldAppend {
				last := series.Points[len(series.Points)-1]
				if math.Abs(last.RemainingPercent-rem) >= 0.2 {
					shouldAppend = true
				} else if lastTime, err := time.Parse(time.RFC3339, last.Timestamp); err == nil && obsUTC.Sub(lastTime) >= 10*time.Minute {
					shouldAppend = true
				}
			}
			if shouldAppend {
				series.Points = append(series.Points, QuotaHistoryPoint{
					Timestamp:        obsISO,
					RemainingPercent: rem,
				})
				// Cap series length while preserving first and most recent points.
				const maxHistoryPoints = 96
				if len(series.Points) > maxHistoryPoints {
					trimmed := make([]QuotaHistoryPoint, 0, maxHistoryPoints)
					trimmed = append(trimmed, series.Points[0])
					trimmed = append(trimmed, series.Points[len(series.Points)-(maxHistoryPoints-1):]...)
					series.Points = trimmed
				}
				changed = true
			}
			quotaHistory[bKey] = series
			if len(series.Points) > 0 {
				cp := make([]QuotaHistoryPoint, len(series.Points))
				copy(cp, series.Points)
				b.History = cp
			} else {
				b.History = nil
			}
		}
	}

	var diskFile quotaHistoryDiskFile
	var diskPath string
	if changed {
		diskPath = quotaHistoryDiskPathFunc()
		diskFile = quotaHistoryDiskFile{
			Version: 1,
			Series:  make(map[string]quotaHistorySeries, len(quotaHistory)),
		}
		for k, s := range quotaHistory {
			diskFile.Series[k] = s
		}
	}
	quotaHistoryMu.Unlock()

	if changed && diskPath != "" {
		writeQuotaHistoryDiskFile(diskPath, diskFile)
	}
}

func ensureQuotaDiskLoadedLocked() {
	if quotaDiskLoaded {
		return
	}
	quotaDiskLoaded = true
	path := strings.TrimSpace(quotaCacheDiskPathFunc())
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return
	}
	var disk quotaDiskFile
	if json.Unmarshal(raw, &disk) != nil || len(disk.Entries) == 0 {
		return
	}
	for k, ent := range disk.Entries {
		ttl := time.Duration(ent.TTLSeconds) * time.Second
		if ttl <= 0 {
			ttl = quotaCacheTTL
		}
		// Legacy v1 disk caches predate automatic agy/claude account extraction;
		// mark ok snapshots missing Account as stale so they revalidate once on upgrade.
		if disk.Version < 2 && ent.Quota.Status == "ok" && strings.TrimSpace(ent.Quota.Account) == "" && (k == "agy" || k == "claude" || k == "codex") {
			ttl = 0
		}
		fetched := time.Unix(ent.FetchedUnix, 0)
		quotaCache[k] = quotaCacheEntry{
			quota:         ent.Quota,
			fetched:       fetched,
			ttl:           ttl,
			circuitBroken: ent.CircuitBroken,
		}
		if k == "claude" && ent.Quota.Status == "ok" && ent.Quota.Source == "claude_stream_passive" {
			cp := cloneHarnessQuota(ent.Quota)
			claudePassiveMu.Lock()
			if claudePassiveQuota == nil {
				claudePassiveQuota = &cp
			}
			claudePassiveMu.Unlock()
		}
	}
}

func snapshotQuotaCacheLocked() quotaDiskFile {
	out := quotaDiskFile{
		Version: 2,
		Entries: make(map[string]quotaDiskEntry, len(quotaCache)),
	}
	for k, ent := range quotaCache {
		out.Entries[k] = quotaDiskEntry{
			Quota:         ent.quota,
			FetchedUnix:   ent.fetched.Unix(),
			TTLSeconds:    int64(ent.ttl.Seconds()),
			CircuitBroken: ent.circuitBroken,
		}
	}
	return out
}

func writeQuotaDiskFile(path string, file quotaDiskFile) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	data, err := json.Marshal(file)
	if err != nil {
		return
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func InvalidateQuotaCache() {
	quotaCacheMu.Lock()
	clear(quotaCache)
	quotaDiskLoaded = false
	quotaCacheMu.Unlock()
	quotaHistoryMu.Lock()
	clear(quotaHistory)
	quotaHistoryLoaded = false
	quotaHistoryMu.Unlock()
	claudePassiveMu.Lock()
	claudePassiveQuota = nil
	claudePassiveMu.Unlock()
}

func newQuotaHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = quotaHTTPProxyFunc
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: tr,
	}
}

func defaultQuotaExec(ctx context.Context, bin string, args ...string) (int, []byte, []byte, error) {
	cctx, cancel := context.WithTimeout(ctx, quotaProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Env = augmentedEnv(quotaProxyEnv())
	configureContextCommand(cmd)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		if cctx.Err() != nil {
			return 1, []byte(stdout.String()), []byte(stderr.String()), cctx.Err()
		}
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), []byte(stdout.String()), []byte(stderr.String()), err
		}
		return 1, []byte(stdout.String()), []byte(stderr.String()), err
	}
	return 0, []byte(stdout.String()), []byte(stderr.String()), nil
}

// QueryAllHarnessQuotas queries quotas across all registered harnesses in canonical order.
func QueryAllHarnessQuotas(ctx context.Context, reg *Registry, forceRefresh bool) []HarnessQuota {
	if reg == nil {
		reg = NewDefaultRegistry(nil)
	}
	all := reg.All()
	results := make([]HarnessQuota, len(all))
	var wg sync.WaitGroup
	for i, h := range all {
		wg.Add(1)
		go func(idx int, item Harness) {
			defer wg.Done()
			if bd, ok := item.(BinaryDetector); ok && bd.IsCustom() {
				installed, _ := bd.DetectBinary()
				results[idx] = HarnessQuota{
					HarnessID:  item.Kind(),
					Label:      item.Label(),
					Installed:  installed,
					AuthStatus: zzPick(installed, "ready", "unknown"),
					Status:     "unsupported",
					ErrorCode:  "quota_unsupported",
					FetchedAt:  quotaNowFunc().UTC().Format(time.RFC3339),
				}
				return
			}
			results[idx] = QueryHarnessQuota(ctx, item.Kind(), item.Label(), forceRefresh)
		}(i, h)
	}
	wg.Wait()
	return results
}

// QueryHarnessQuota returns the quota snapshot for a single harness with TTL caching,
// a minimum refresh cooldown floor, and single-flight coalescing.
func QueryHarnessQuota(ctx context.Context, kind, label string, forceRefresh bool) HarnessQuota {
	kind = strings.TrimSpace(kind)
	if label == "" {
		label = kind
	}
	now := quotaNowFunc()

	quotaCacheMu.Lock()
	ensureQuotaDiskLoadedLocked()
	if ent, ok := quotaCache[kind]; ok {
		age := now.Sub(ent.fetched)
		withinTTL := age < ent.ttl
		canRefresh := !ent.circuitBroken || age >= quotaCircuitBreakTTL
		expiredReset := canRefresh && age >= quotaMinRefreshInterval && quotaHasExpiredResetAt(ent.quota, now)
		tooStaleForSWR := !withinTTL && canRefresh && age >= quotaMaxStaleAge
		if !forceRefresh && !expiredReset && !tooStaleForSWR {
			q := sanitizeQuotaSnapshotForRead(ent.quota, now)
			q.Cached = true
			if q.Label == "" {
				q.Label = label
			}
			// Stale-while-revalidate: serve recent snapshot immediately and refresh in background.
			shouldRevalidate := !withinTTL && canRefresh
			if shouldRevalidate && quotaInflight[kind] == nil {
				bgCall := &quotaInflightCall{done: make(chan struct{})}
				quotaInflight[kind] = bgCall
				go finishQuotaInflight(context.Background(), kind, label, bgCall)
			}
			quotaCacheMu.Unlock()
			return q
		}
		// Enforce a hard cooldown floor even on forceRefresh (?fresh=1), and respect circuit-breakers
		// (e.g. HTTP 403 / account restriction) so rapid refresh clicks cannot trigger abuse protections.
		if withinTTL && (age < quotaMinRefreshInterval || ent.circuitBroken) {
			q := sanitizeQuotaSnapshotForRead(ent.quota, now)
			q.Cached = true
			if q.Label == "" {
				q.Label = label
			}
			quotaCacheMu.Unlock()
			return q
		}
	}
	if call, ok := quotaInflight[kind]; ok {
		quotaCacheMu.Unlock()
		select {
		case <-call.done:
			q := call.quota
			q.Cached = true
			return q
		case <-ctx.Done():
			return HarnessQuota{
				HarnessID: kind,
				Label:     label,
				Status:    "error",
				ErrorCode: "timeout",
				Error:     "Quota query timed out",
				FetchedAt: quotaNowFunc().UTC().Format(time.RFC3339),
			}
		}
	}
	call := &quotaInflightCall{done: make(chan struct{})}
	quotaInflight[kind] = call
	quotaCacheMu.Unlock()
	return finishQuotaInflight(ctx, kind, label, call)
}

func finishQuotaInflight(ctx context.Context, kind, label string, call *quotaInflightCall) HarnessQuota {
	probeCtx, cancel := context.WithTimeout(ctx, quotaProbeTimeout)
	defer cancel()
	q := queryHarnessQuotaLive(probeCtx, kind, label)
	now := quotaNowFunc()
	if q.FetchedAt == "" {
		q.FetchedAt = now.UTC().Format(time.RFC3339)
	}
	recordAndAttachQuotaHistory(&q, now)
	ttl := quotaCacheTTL
	circuitBroken := false
	if q.Status == "error" {
		switch q.ErrorCode {
		case "account_restricted":
			ttl = quotaCircuitBreakTTL
			circuitBroken = true
		case "rate_limited":
			ttl = quotaRateLimitBackoff
		default:
			ttl = quotaErrCacheTTL
		}
	}
	call.quota = q
	quotaCacheMu.Lock()
	if quotaInflight[kind] == call {
		delete(quotaInflight, kind)
	}
	quotaCache[kind] = quotaCacheEntry{
		quota:         q,
		fetched:       quotaNowFunc(),
		ttl:           ttl,
		circuitBroken: circuitBroken,
	}
	diskSnap := snapshotQuotaCacheLocked()
	diskPath := quotaCacheDiskPathFunc()
	close(call.done)
	quotaCacheMu.Unlock()
	writeQuotaDiskFile(diskPath, diskSnap)
	return q
}

func queryHarnessQuotaLive(ctx context.Context, kind, label string) HarnessQuota {
	if !IsBuiltinHarness(kind) {
		return HarnessQuota{
			HarnessID:  kind,
			Label:      label,
			AuthStatus: "unknown",
			Status:     "unsupported",
			ErrorCode:  "quota_unsupported",
			FetchedAt:  time.Now().UTC().Format(time.RFC3339),
		}
	}
	installed, binPath := DetectHarness(kind)
	base := HarnessQuota{
		HarnessID: kind,
		Label:     label,
		Installed: installed,
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if !installed {
		base.Status = "not_installed"
		base.ErrorCode = "not_installed"
		base.AuthStatus = "unknown"
		return base
	}
	authStatus, _ := DetectHarnessAuthCached(ctx, kind)
	base.AuthStatus = authStatus

	switch kind {
	case "agy":
		return queryAgyQuota(ctx, binPath, base)
	case "codex":
		return queryCodexQuota(ctx, binPath, base)
	case "claude":
		return queryClaudeQuota(ctx, binPath, base)
	case "grok":
		return queryGrokQuota(ctx, base)
	case "dsh":
		return queryDshQuota(ctx, base)
	case "pi":
		return queryPiQuota(ctx, base)
	case "codebuddy", "qoder", "opencode", "trae", "copilot", "kimi", "qwen", "minimax":
		base.Status = "unsupported"
		base.ErrorCode = "quota_unsupported"
		return base
	default:
		base.Status = "unsupported"
		base.ErrorCode = "quota_unsupported"
		return base
	}
}

func ptrFloat(v float64) *float64 {
	c := math.Round(v*10) / 10
	if c < 0 {
		c = 0
	}
	if c > 100 {
		c = 100
	}
	return &c
}

func ptrRawFloat(v float64) *float64 {
	c := math.Round(v*100) / 100
	return &c
}

func isAuthErrorText(s string) bool {
	low := strings.ToLower(s)
	return strings.Contains(low, "not logged in") ||
		strings.Contains(low, "unauthenticated") ||
		strings.Contains(low, "unauthorized") ||
		strings.Contains(low, "sign in") ||
		strings.Contains(low, "login required") ||
		strings.Contains(low, "authentication required")
}

func isAccountRestrictedText(s string) bool {
	low := strings.ToLower(s)
	return strings.Contains(low, "403") ||
		strings.Contains(low, "disabled in this account") ||
		strings.Contains(low, "terms of service") ||
		strings.Contains(low, "account suspended") ||
		strings.Contains(low, "not eligible") ||
		strings.Contains(low, "eligibility") ||
		strings.Contains(low, "permission_denied") ||
		strings.Contains(low, "run /logout to sign in with another account") ||
		strings.Contains(low, "appeal")
}

func isRateLimitErrorText(s string) bool {
	low := strings.ToLower(s)
	return strings.Contains(low, "429") ||
		strings.Contains(low, "rate limit") ||
		strings.Contains(low, "too many requests") ||
		strings.Contains(low, "resource_exhausted")
}

func isAgyAPIKeyUnsupportedText(code int, s string) bool {
	low := strings.ToLower(s)
	if strings.Contains(low, "gemini api key") || strings.Contains(low, "ai studio") {
		return true
	}
	return code == 2 && strings.TrimSpace(os.Getenv("GEMINI_API_KEY")) != ""
}

// --- Antigravity CLI (agy) ---

type agyUsageResponse struct {
	Status  string `json:"status"`
	Error   string `json:"error"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			Account     string `json:"account"`
			Email       string `json:"email"`
			Description string `json:"description"`
			Groups      []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Buckets     []struct {
					ID                string   `json:"id"`
					Name              string   `json:"name"`
					Description       string   `json:"description"`
					Window            string   `json:"window"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         string   `json:"reset_time"`
					Disabled          bool     `json:"disabled"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

func queryAgyQuota(ctx context.Context, binPath string, base HarnessQuota) HarnessQuota {
	base.Source = "agy_cli"
	code, stdout, stderr, err := quotaExecFunc(ctx, binPath, "usage", "--json")
	combined := strings.TrimSpace(string(stdout) + "\n" + string(stderr))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			base.Status = "error"
			base.ErrorCode = "timeout"
			base.Error = "agy usage timed out"
			return base
		}
		if isAgyAPIKeyUnsupportedText(code, combined) {
			base.Status = "api_key"
			base.ErrorCode = "api_key_metered"
			return base
		}
		if isAccountRestrictedText(combined) {
			base.Status = "error"
			base.ErrorCode = "account_restricted"
			base.Error = quotaErrorSummary(combined, 240)
			base.Account = detectAgyAccount(ctx, binPath)
			return base
		}
		if isRateLimitErrorText(combined) {
			base.Status = "error"
			base.ErrorCode = "rate_limited"
			base.Error = quotaErrorSummary(combined, 180)
			base.Account = detectAgyAccount(ctx, binPath)
			return base
		}
		if isAuthErrorText(combined) {
			base.Status = "needs_login"
			base.ErrorCode = "needs_login"
			base.AuthStatus = "needs_login"
			return base
		}
		if code != 0 && len(stdout) == 0 {
			base.Status = "error"
			base.ErrorCode = "fetch_failed"
			base.Error = quotaErrorSummary(combined, 180)
			base.Account = detectAgyAccount(ctx, binPath)
			return base
		}
	}
	rawJSON := extractJSONObject(stdout)
	if len(rawJSON) == 0 {
		if isAgyAPIKeyUnsupportedText(code, combined) {
			base.Status = "api_key"
			base.ErrorCode = "api_key_metered"
			return base
		}
		if isAccountRestrictedText(combined) {
			base.Status = "error"
			base.ErrorCode = "account_restricted"
			base.Error = quotaErrorSummary(combined, 240)
			base.Account = detectAgyAccount(ctx, binPath)
			return base
		}
		if isAuthErrorText(combined) {
			base.Status = "needs_login"
			base.ErrorCode = "needs_login"
			base.AuthStatus = "needs_login"
			return base
		}
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = "Invalid response from agy usage"
		return base
	}
	var parsed agyUsageResponse
	if uerr := json.Unmarshal(rawJSON, &parsed); uerr != nil {
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = "Failed to parse agy usage JSON"
		return base
	}
	if strings.EqualFold(parsed.Status, "ERROR") || parsed.Error != "" {
		if isAccountRestrictedText(parsed.Error) {
			base.Status = "error"
			base.ErrorCode = "account_restricted"
			base.Error = quotaErrorSummary(parsed.Error, 240)
			base.Account = detectAgyAccount(ctx, binPath)
			return base
		}
		if isRateLimitErrorText(parsed.Error) {
			base.Status = "error"
			base.ErrorCode = "rate_limited"
			base.Error = quotaErrorSummary(parsed.Error, 180)
			base.Account = detectAgyAccount(ctx, binPath)
			return base
		}
		if isAuthErrorText(parsed.Error) {
			base.Status = "needs_login"
			base.ErrorCode = "needs_login"
			base.AuthStatus = "needs_login"
			return base
		}
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = quotaErrorSummary(parsed.Error, 180)
		base.Account = detectAgyAccount(ctx, binPath)
		return base
	}
	groups := make([]QuotaGroup, 0, len(parsed.Command.Data.Groups))
	for _, g := range parsed.Command.Data.Groups {
		qg := QuotaGroup{
			Name:        strings.TrimSpace(g.Name),
			Description: strings.TrimSpace(g.Description),
			Buckets:     make([]QuotaBucket, 0, len(g.Buckets)),
		}
		for _, b := range g.Buckets {
			qb := QuotaBucket{
				ID:       strings.TrimSpace(b.ID),
				Label:    strings.TrimSpace(b.Name),
				Window:   strings.TrimSpace(b.Window),
				ResetAt:  strings.TrimSpace(b.ResetTime),
				Disabled: b.Disabled,
				Note:     strings.TrimSpace(b.Description),
			}
			if b.RemainingFraction != nil && !b.Disabled {
				rem := *b.RemainingFraction * 100.0
				qb.RemainingPercent = ptrFloat(rem)
				qb.UsedPercent = ptrFloat(100.0 - rem)
			}
			qg.Buckets = append(qg.Buckets, qb)
		}
		if len(qg.Buckets) > 0 {
			groups = append(groups, qg)
		}
	}
	base.Status = "ok"
	base.AuthStatus = "ready"
	if acct := cmpOr(strings.TrimSpace(parsed.Command.Data.Account), strings.TrimSpace(parsed.Command.Data.Email)); acct != "" && !LooksLikeQuotaSecretToken(acct) {
		base.Account = acct
	} else if acct := detectAgyAccount(ctx, binPath); acct != "" {
		base.Account = acct
	}
	base.Groups = groups
	return base
}

func extractFirstEmailFromText(raw string) string {
	for _, field := range strings.Fields(raw) {
		cand := strings.Trim(field, "()[]{}<>\"'.,;:!?")
		if LooksLikeEmail(cand) {
			return strings.ToLower(cand)
		}
	}
	return ""
}

// parseAgyLoginStatusAccount extracts the signed-in Google email from `agy login --status`
// output (e.g. "Signed in as user@example.com (Google OAuth)." or JSON) while rejecting
// non-email strings and API keys/secret tokens.
func parseAgyLoginStatusAccount(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if obj := extractJSONObject([]byte(trimmed)); len(obj) > 0 {
		var doc struct {
			LoggedIn *bool  `json:"loggedIn"`
			SignedIn *bool  `json:"signedIn"`
			Email    string `json:"email"`
			Account  string `json:"account"`
			Active   string `json:"active"`
		}
		if json.Unmarshal(obj, &doc) == nil {
			if (doc.LoggedIn != nil && !*doc.LoggedIn) || (doc.SignedIn != nil && !*doc.SignedIn) {
				return ""
			}
			for _, cand := range []string{doc.Email, doc.Account, doc.Active} {
				if LooksLikeEmail(cand) {
					return strings.ToLower(strings.TrimSpace(cand))
				}
			}
		}
	}
	low := strings.ToLower(trimmed)
	if strings.Contains(low, "not signed in") || strings.Contains(low, "not logged in") {
		return ""
	}
	return extractFirstEmailFromText(trimmed)
}

func defaultQueryAgyLoginStatus(ctx context.Context, binPath string) string {
	if strings.TrimSpace(binPath) == "" {
		return ""
	}
	// When unit tests override quotaExecFunc without overriding quotaAgyLoginStatusFn,
	// avoid shelling out to a host `agy` binary on the developer machine.
	if reflect.ValueOf(quotaExecFunc).Pointer() != defaultQuotaExecPtr {
		return ""
	}
	if ctx != nil && ctx.Err() != nil {
		return ""
	}
	subCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	code, stdout, stderr, err := defaultQuotaExec(subCtx, binPath, "login", "--status")
	if err != nil || code != 0 {
		return ""
	}
	return parseAgyLoginStatusAccount(string(stdout) + "\n" + string(stderr))
}

func detectAgyAccount(ctx context.Context, binPath string) string {
	if acct := strings.TrimSpace(quotaAgyLoginStatusFn(ctx, binPath)); acct != "" && !LooksLikeQuotaSecretToken(acct) {
		return acct
	}
	return detectAgyAccountLabel()
}

func detectAgyAccountLabel() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	for _, rel := range []string{
		filepath.Join(".gemini", "google_accounts.json"),
		filepath.Join(".agy", "google_accounts.json"),
	} {
		raw, err := os.ReadFile(filepath.Join(home, rel))
		if err != nil || len(raw) == 0 {
			continue
		}
		var doc struct {
			Active string `json:"active"`
			Email  string `json:"email"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			if v := cmpOr(strings.TrimSpace(doc.Active), strings.TrimSpace(doc.Email)); v != "" && !LooksLikeQuotaSecretToken(v) {
				return v
			}
		}
	}
	return ""
}

// --- OpenAI Codex CLI (codex app-server account/rateLimits/read) ---

type codexRateLimitWindow struct {
	UsedPercent        float64 `json:"usedPercent"`
	WindowDurationMins int     `json:"windowDurationMins"`
	ResetsAt           int64   `json:"resetsAt"`
}

type codexRateLimitEntry struct {
	LimitID   string                `json:"limitId"`
	LimitName *string               `json:"limitName"`
	Primary   *codexRateLimitWindow `json:"primary"`
	Secondary *codexRateLimitWindow `json:"secondary"`
	Credits   *struct {
		HasCredits bool    `json:"hasCredits"`
		Unlimited  bool    `json:"unlimited"`
		Balance    *string `json:"balance"`
	} `json:"credits"`
	PlanType string `json:"planType"`
}

type codexRateLimitsResult struct {
	OrdinaryUsageAllowed bool                           `json:"ordinaryUsageAllowed"`
	Account              string                         `json:"account,omitempty"`
	RateLimits           *codexRateLimitEntry           `json:"rateLimits"`
	RateLimitsByLimitID  map[string]codexRateLimitEntry `json:"rateLimitsByLimitId"`
}

func defaultQueryCodexRateLimits(ctx context.Context, binPath string) (*codexRateLimitsResult, error) {
	cctx, cancel := context.WithTimeout(ctx, quotaProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, binPath, "app-server")
	cmd.Env = augmentedEnv(quotaProxyEnv())
	configureContextCommand(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	reqs := []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"clientInfo": map[string]any{"name": "pebble", "version": "1.0"}}},
		{"jsonrpc": "2.0", "method": "initialized", "params": map[string]any{}},
		{"jsonrpc": "2.0", "id": 2, "method": "account/read", "params": map[string]any{}},
		{"jsonrpc": "2.0", "id": 3, "method": "account/rateLimits/read", "params": map[string]any{}},
	}
	for _, r := range reqs {
		b, _ := json.Marshal(r)
		if _, werr := stdin.Write(append(b, '\n')); werr != nil {
			return nil, werr
		}
	}

	res, parseErr := parseCodexAppServerStream(stdout)
	if parseErr != nil {
		return nil, parseErr
	}
	if res != nil {
		return res, nil
	}
	if cctx.Err() != nil {
		return nil, cctx.Err()
	}
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return nil, errors.New(msg)
	}
	return nil, errors.New("codex app-server closed without rateLimits response")
}

// parseCodexAppServerStream reads JSON-RPC responses from `codex app-server`, handling
// out-of-order delivery between id=2 (account/read) and id=3 (account/rateLimits/read)
// so account email is never silently dropped when rateLimits returns first.
func parseCodexAppServerStream(r io.Reader) (*codexRateLimitsResult, error) {
	type rpcResp struct {
		ID     json.RawMessage `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	var (
		accountLabel  string
		gotAccount    bool
		gotRateLimits bool
		rateRes       *codexRateLimitsResult
		rateErr       error
	)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var msg rpcResp
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		idStr := strings.TrimSpace(string(msg.ID))
		if idStr == "2" {
			gotAccount = true
			if msg.Error == nil && len(msg.Result) > 0 {
				var acctResp struct {
					Account *struct {
						Email    string `json:"email"`
						Name     string `json:"name"`
						Username string `json:"username"`
						Type     string `json:"type"`
					} `json:"account"`
				}
				if json.Unmarshal(msg.Result, &acctResp) == nil && acctResp.Account != nil {
					cand := cmpOr(strings.TrimSpace(acctResp.Account.Email), cmpOr(strings.TrimSpace(acctResp.Account.Username), strings.TrimSpace(acctResp.Account.Name)))
					if cand != "" && !LooksLikeQuotaSecretToken(cand) {
						accountLabel = cand
					}
				}
			}
			if gotRateLimits {
				break
			}
			continue
		}
		if idStr != "3" {
			continue
		}
		gotRateLimits = true
		if msg.Error != nil {
			rateErr = fmt.Errorf("%s", msg.Error.Message)
		} else {
			var res codexRateLimitsResult
			if err := json.Unmarshal(msg.Result, &res); err != nil {
				rateErr = err
			} else {
				rateRes = &res
			}
		}
		if gotAccount {
			break
		}
	}
	if rateErr != nil {
		return nil, rateErr
	}
	if rateRes != nil {
		if accountLabel != "" && strings.TrimSpace(rateRes.Account) == "" {
			rateRes.Account = accountLabel
		}
		return rateRes, nil
	}
	return nil, nil
}

func detectCodexAccountFromAuthFile() string {
	cfgDir := codexConfigDir()
	if cfgDir == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(cfgDir, "auth.json"))
	if err != nil || len(raw) == 0 {
		return ""
	}
	var doc struct {
		Email  string `json:"email"`
		Tokens *struct {
			IDToken string `json:"id_token"`
		} `json:"tokens"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	if email := strings.TrimSpace(doc.Email); email != "" && !LooksLikeQuotaSecretToken(email) {
		return email
	}
	if doc.Tokens == nil || strings.TrimSpace(doc.Tokens.IDToken) == "" {
		return ""
	}
	parts := strings.Split(strings.TrimSpace(doc.Tokens.IDToken), ".")
	if len(parts) < 2 {
		return ""
	}
	seg := strings.TrimRight(parts[1], "=")
	payload, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return ""
	}
	var claims struct {
		Email   string `json:"email"`
		Name    string `json:"name"`
		Profile *struct {
			Email string `json:"email"`
		} `json:"https://api.openai.com/profile"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	profileEmail := ""
	if claims.Profile != nil {
		profileEmail = strings.TrimSpace(claims.Profile.Email)
	}
	cand := cmpOr(strings.TrimSpace(claims.Email), cmpOr(profileEmail, strings.TrimSpace(claims.Name)))
	if LooksLikeQuotaSecretToken(cand) {
		return ""
	}
	return cand
}

func formatCodexWindow(mins int) (windowKey, label string) {
	switch {
	case mins <= 0:
		return "window", "Usage Limit"
	case mins == 300:
		return "5h", "5-Hour Limit"
	case mins == 10080:
		return "weekly", "Weekly Limit"
	case mins >= 40320 && mins <= 44640:
		return "monthly", "Monthly Limit"
	case mins%1440 == 0:
		days := mins / 1440
		return fmt.Sprintf("%dd", days), fmt.Sprintf("%d-Day Limit", days)
	case mins%60 == 0:
		hours := mins / 60
		return fmt.Sprintf("%dh", hours), fmt.Sprintf("%d-Hour Limit", hours)
	default:
		return fmt.Sprintf("%dm", mins), fmt.Sprintf("%d-Min Limit", mins)
	}
}

func codexWindowToBucket(idPrefix string, w *codexRateLimitWindow) QuotaBucket {
	winKey, label := formatCodexWindow(w.WindowDurationMins)
	used := w.UsedPercent
	rem := 100.0 - used
	resetAt := ""
	if w.ResetsAt > 0 {
		resetAt = time.Unix(w.ResetsAt, 0).UTC().Format(time.RFC3339)
	}
	return QuotaBucket{
		ID:               idPrefix + "-" + winKey,
		Label:            label,
		Window:           winKey,
		WindowMinutes:    w.WindowDurationMins,
		UsedPercent:      ptrFloat(used),
		RemainingPercent: ptrFloat(rem),
		ResetAt:          resetAt,
	}
}

func queryCodexQuota(ctx context.Context, binPath string, base HarnessQuota) HarnessQuota {
	base.Source = "codex_app_server"
	hasAuthFile := false
	if cfgDir := codexConfigDir(); cfgDir != "" && nonEmptyFile(filepath.Join(cfgDir, "auth.json")) {
		hasAuthFile = true
	}
	if strings.TrimSpace(os.Getenv("OPENAI_API_KEY")) != "" && !hasAuthFile {
		base.Status = "api_key"
		base.ErrorCode = "api_key_metered"
		return base
	}
	if base.AuthStatus == "needs_login" && !hasAuthFile {
		base.Status = "needs_login"
		base.ErrorCode = "needs_login"
		return base
	}
	res, err := quotaCodexRPCFn(ctx, binPath)
	if err != nil {
		if hasAuthFile {
			if acct := detectCodexAccountFromAuthFile(); acct != "" {
				base.Account = acct
			}
		}
		if errors.Is(err, context.DeadlineExceeded) {
			base.Status = "error"
			base.ErrorCode = "timeout"
			base.Error = "Codex quota query timed out"
			return base
		}
		if isAuthErrorText(err.Error()) {
			base.Status = "needs_login"
			base.ErrorCode = "needs_login"
			base.AuthStatus = "needs_login"
			return base
		}
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = quotaErrorSummary(err.Error(), 180)
		return base
	}
	if res == nil || (res.RateLimits == nil && len(res.RateLimitsByLimitID) == 0) {
		if res != nil && strings.TrimSpace(res.Account) != "" && !LooksLikeQuotaSecretToken(res.Account) {
			base.Account = strings.TrimSpace(res.Account)
		} else if hasAuthFile {
			if acct := detectCodexAccountFromAuthFile(); acct != "" {
				base.Account = acct
			}
		}
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = "Empty rateLimits response from Codex"
		return base
	}

	entries := make([]codexRateLimitEntry, 0, len(res.RateLimitsByLimitID)+1)
	seen := make(map[string]bool)
	if res.RateLimits != nil {
		id := strings.TrimSpace(res.RateLimits.LimitID)
		if id == "" {
			id = "codex"
		}
		seen[id] = true
		entries = append(entries, *res.RateLimits)
	}
	if len(res.RateLimitsByLimitID) > 0 {
		keys := make([]string, 0, len(res.RateLimitsByLimitID))
		for k := range res.RateLimitsByLimitID {
			if !seen[k] {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			entries = append(entries, res.RateLimitsByLimitID[k])
		}
	}

	groups := make([]QuotaGroup, 0, len(entries))
	for _, ent := range entries {
		if base.Plan == "" && strings.TrimSpace(ent.PlanType) != "" {
			base.Plan = strings.TrimSpace(ent.PlanType)
		}
		if base.Credits == nil && ent.Credits != nil && (ent.Credits.HasCredits || ent.Credits.Unlimited || (ent.Credits.Balance != nil && strings.TrimSpace(*ent.Credits.Balance) != "")) {
			cb := &QuotaCreditBalance{
				HasCredits: ent.Credits.HasCredits,
				Unlimited:  ent.Credits.Unlimited,
			}
			if ent.Credits.Balance != nil {
				rawBal := strings.TrimSpace(*ent.Credits.Balance)
				cb.DisplayValue = rawBal
				if f, perr := strconv.ParseFloat(strings.TrimPrefix(rawBal, "$"), 64); perr == nil {
					cb.Balance = ptrRawFloat(f)
					cb.Currency = "USD"
				}
			}
			base.Credits = cb
		}
		name := "Codex"
		if ent.LimitName != nil && strings.TrimSpace(*ent.LimitName) != "" {
			name = strings.TrimSpace(*ent.LimitName)
		} else if id := strings.TrimSpace(ent.LimitID); id != "" && id != "codex" {
			name = id
		}
		buckets := make([]QuotaBucket, 0, 2)
		if ent.Primary != nil {
			buckets = append(buckets, codexWindowToBucket(ent.LimitID+"-primary", ent.Primary))
		}
		if ent.Secondary != nil {
			buckets = append(buckets, codexWindowToBucket(ent.LimitID+"-secondary", ent.Secondary))
		}
		if len(buckets) > 0 {
			groups = append(groups, QuotaGroup{
				ID:      ent.LimitID,
				Name:    name,
				Buckets: buckets,
			})
		}
	}
	base.Status = "ok"
	base.AuthStatus = "ready"
	if acct := strings.TrimSpace(res.Account); acct != "" {
		base.Account = acct
	} else if acct := detectCodexAccountFromAuthFile(); acct != "" {
		base.Account = acct
	}
	base.Groups = groups
	return base
}

// --- Anthropic Claude Code (passive official stream-json rate_limit_event only) ---
// Per Anthropic's Claude Code Legal & Compliance policy, third-party tools must NEVER read
// local Claude OAuth credentials or call api.anthropic.com/api/oauth/usage directly.
// Pebble only captures official rate_limit_event payloads emitted passively by the unmodified
// `claude -p --output-format stream-json` CLI during normal sessions.

type claudePassiveWindow struct {
	Utilization *float64 `json:"utilization"`
	UsedPercent *float64 `json:"used_percentage"`
	ResetsAt    any      `json:"resets_at"`
	ResetsAtCC  any      `json:"resetsAt"`
}

func parsePassiveResetTime(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		if t > 1e12 {
			return time.UnixMilli(int64(t)).UTC().Format(time.RFC3339)
		}
		if t > 0 {
			return time.Unix(int64(t), 0).UTC().Format(time.RFC3339)
		}
	case json.Number:
		if n, err := t.Int64(); err == nil && n > 0 {
			if n > 1e12 {
				return time.UnixMilli(n).UTC().Format(time.RFC3339)
			}
			return time.Unix(n, 0).UTC().Format(time.RFC3339)
		}
	}
	return ""
}

func passiveWindowPercent(w *claudePassiveWindow) (float64, bool) {
	if w == nil {
		return 0, false
	}
	var raw float64
	switch {
	case w.UsedPercent != nil:
		raw = *w.UsedPercent
	case w.Utilization != nil:
		raw = *w.Utilization
		if raw >= 0 && raw <= 1.0 {
			raw *= 100.0
		}
	default:
		return 0, false
	}
	return raw, true
}

func recordClaudeRateLimitEvent(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var info struct {
		RateLimitType  string               `json:"rateLimitType"`
		Utilization    *float64             `json:"utilization"`
		ResetsAt       any                  `json:"resetsAt"`
		UnifiedWindows map[string]*claudePassiveWindow `json:"unifiedWindows"`
		FiveHour       *claudePassiveWindow `json:"five_hour"`
		SevenDay       *claudePassiveWindow `json:"seven_day"`
	}
	if json.Unmarshal(raw, &info) != nil {
		return
	}

	var buckets []QuotaBucket
	addWin := func(id, label, win string, w *claudePassiveWindow) {
		used, ok := passiveWindowPercent(w)
		if !ok {
			return
		}
		resetAt := parsePassiveResetTime(w.ResetsAt)
		if resetAt == "" {
			resetAt = parsePassiveResetTime(w.ResetsAtCC)
		}
		buckets = append(buckets, QuotaBucket{
			ID:               id,
			Label:            label,
			Window:           win,
			UsedPercent:      ptrFloat(used),
			RemainingPercent: ptrFloat(100.0 - used),
			ResetAt:          resetAt,
		})
	}

	if len(info.UnifiedWindows) > 0 {
		addWin("five_hour", "5-Hour Limit", "5h", info.UnifiedWindows["five_hour"])
		addWin("seven_day", "Weekly Limit", "weekly", info.UnifiedWindows["seven_day"])
		addWin("seven_day_sonnet", "Weekly Sonnet", "weekly", info.UnifiedWindows["seven_day_sonnet"])
		addWin("seven_day_opus", "Weekly Opus", "weekly", info.UnifiedWindows["seven_day_opus"])
	} else {
		addWin("five_hour", "5-Hour Limit", "5h", info.FiveHour)
		addWin("seven_day", "Weekly Limit", "weekly", info.SevenDay)
	}
	if len(buckets) == 0 && info.Utilization != nil {
		used := *info.Utilization
		if used >= 0 && used <= 1.0 {
			used *= 100.0
		}
		winKey, label := "window", "Usage Limit"
		switch strings.ToLower(strings.TrimSpace(info.RateLimitType)) {
		case "five_hour":
			winKey, label = "5h", "5-Hour Limit"
		case "seven_day":
			winKey, label = "weekly", "Weekly Limit"
		}
		buckets = append(buckets, QuotaBucket{
			ID:               cmpOr(strings.TrimSpace(info.RateLimitType), "claude-window"),
			Label:            label,
			Window:           winKey,
			UsedPercent:      ptrFloat(used),
			RemainingPercent: ptrFloat(100.0 - used),
			ResetAt:          parsePassiveResetTime(info.ResetsAt),
		})
	}
	if len(buckets) == 0 {
		return
	}

	now := quotaNowFunc()
	snap := HarnessQuota{
		HarnessID:  "claude",
		Label:      "Claude Code",
		Installed:  true,
		AuthStatus: "ready",
		Status:     "ok",
		Source:     "claude_stream_passive",
		Groups: []QuotaGroup{{
			ID:      "claude",
			Name:    "Claude",
			Buckets: buckets,
		}},
		FetchedAt: now.UTC().Format(time.RFC3339),
	}
	recordAndAttachQuotaHistory(&snap, now)
	stored := cloneHarnessQuota(snap)
	claudePassiveMu.Lock()
	claudePassiveQuota = &stored
	claudePassiveMu.Unlock()
	quotaCacheMu.Lock()
	delete(quotaCache, "claude")
	quotaCacheMu.Unlock()
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// parseClaudeAuthStatusAccount extracts the signed-in email and subscription plan from
// the official `claude auth status` JSON output (never reading credential files or OAuth tokens).
func parseClaudeAuthStatusAccount(raw string) (email, plan string) {
	obj := extractJSONObject([]byte(raw))
	if len(obj) == 0 {
		return "", ""
	}
	var doc struct {
		LoggedIn         *bool  `json:"loggedIn"`
		Email            string `json:"email"`
		AccountEmail     string `json:"accountEmail"`
		SubscriptionType string `json:"subscriptionType"`
		Account          *struct {
			Email string `json:"email"`
		} `json:"account"`
		User *struct {
			Email string `json:"email"`
		} `json:"user"`
	}
	if json.Unmarshal(obj, &doc) != nil {
		return "", ""
	}
	if doc.LoggedIn != nil && !*doc.LoggedIn {
		return "", ""
	}
	candidates := []string{doc.Email, doc.AccountEmail}
	if doc.Account != nil {
		candidates = append(candidates, doc.Account.Email)
	}
	if doc.User != nil {
		candidates = append(candidates, doc.User.Email)
	}
	for _, cand := range candidates {
		if LooksLikeEmail(cand) {
			email = strings.ToLower(strings.TrimSpace(cand))
			break
		}
	}
	if p := strings.TrimSpace(doc.SubscriptionType); p != "" && !LooksLikeQuotaSecretToken(p) {
		plan = p
	}
	return email, plan
}

func defaultQueryClaudeAuthStatus(ctx context.Context, binPath string) (string, string) {
	if strings.TrimSpace(binPath) == "" {
		return "", ""
	}
	if ctx != nil && ctx.Err() != nil {
		return "", ""
	}
	code, out, err := runAuthCheckFunc(ctx, binPath, "auth", "status")
	if err != nil || code != 0 {
		return "", ""
	}
	return parseClaudeAuthStatusAccount(out)
}

func queryClaudeQuota(ctx context.Context, binPath string, base HarnessQuota) HarnessQuota {
	claudePassiveMu.RLock()
	var snap *HarnessQuota
	if claudePassiveQuota != nil {
		cp := cloneHarnessQuota(*claudePassiveQuota)
		snap = &cp
	}
	claudePassiveMu.RUnlock()
	if snap != nil {
		if strings.TrimSpace(snap.Account) == "" && strings.TrimSpace(binPath) != "" {
			email, plan := quotaClaudeAuthStatusFn(ctx, binPath)
			if email != "" || (snap.Plan == "" && plan != "") {
				if email != "" {
					snap.Account = email
				}
				if snap.Plan == "" && plan != "" {
					snap.Plan = plan
				}
				claudePassiveMu.Lock()
				if claudePassiveQuota != nil {
					if email != "" && strings.TrimSpace(claudePassiveQuota.Account) == "" {
						claudePassiveQuota.Account = email
					}
					if plan != "" && strings.TrimSpace(claudePassiveQuota.Plan) == "" {
						claudePassiveQuota.Plan = plan
					}
				}
				claudePassiveMu.Unlock()
			}
		}
		nowUTC := quotaNowFunc().UTC()
		if fetchedAt, ferr := time.Parse(time.RFC3339, strings.TrimSpace(snap.FetchedAt)); ferr == nil {
			rolledAny := false
			for gi := range snap.Groups {
				for bi := range snap.Groups[gi].Buckets {
					b := &snap.Groups[gi].Buckets[bi]
					if rt, rerr := time.Parse(time.RFC3339, strings.TrimSpace(b.ResetAt)); rerr == nil {
						if fetchedAt.UTC().Before(rt.UTC()) && !nowUTC.Before(rt.UTC()) {
							b.UsedPercent = ptrFloat(0)
							b.RemainingPercent = ptrFloat(100)
							b.ResetAt = ""
							b.SyntheticReset = true
							b.History = nil
							rolledAny = true
						}
					}
				}
			}
			if rolledAny {
				snap.FetchedAt = nowUTC.Format(time.RFC3339)
			}
		}
		snap.Label = base.Label
		snap.Installed = base.Installed
		return *snap
	}
	base.Status = "unsupported"
	base.ErrorCode = "quota_unsupported"
	return base
}

// --- xAI Grok CLI (official xAI Management API when configured; SuperGrok is interactive /usage only) ---

func queryGrokQuota(ctx context.Context, base HarnessQuota) HarnessQuota {
	mgmtKey := strings.TrimSpace(os.Getenv("XAI_MANAGEMENT_KEY"))
	teamID := strings.TrimSpace(os.Getenv("XAI_TEAM_ID"))
	if mgmtKey != "" && teamID != "" {
		base.Source = "xai_management_api"
		if !LooksLikeQuotaSecretToken(teamID) {
			base.Account = "team:" + teamID
		}
		endpoint := strings.TrimRight(xaiManagementBase, "/") + "/v1/billing/teams/" + teamID + "/prepaid/balance"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			base.Status = "error"
			base.ErrorCode = "fetch_failed"
			base.Error = err.Error()
			return base
		}
		req.Header.Set("Authorization", "Bearer "+mgmtKey)
		req.Header.Set("Accept", "application/json")
		resp, err := quotaHTTPClient.Do(req)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				base.Status = "error"
				base.ErrorCode = "timeout"
				base.Error = "xAI billing request timed out"
				return base
			}
			base.Status = "error"
			base.ErrorCode = "fetch_failed"
			base.Error = quotaErrorSummary(err.Error(), 180)
			return base
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			base.Status = "needs_login"
			base.ErrorCode = "needs_login"
			base.AuthStatus = "needs_login"
			return base
		}
		if resp.StatusCode >= 400 {
			base.Status = "error"
			base.ErrorCode = "fetch_failed"
			base.Error = fmt.Sprintf("xAI Management API returned HTTP %d", resp.StatusCode)
			return base
		}
		var parsed map[string]any
		if json.Unmarshal(body, &parsed) != nil {
			base.Status = "error"
			base.ErrorCode = "fetch_failed"
			base.Error = "Failed to parse xAI billing response"
			return base
		}
		if total, ok := parsed["total"].(map[string]any); ok {
			if rawVal, ok := total["val"].(string); ok && strings.TrimSpace(rawVal) != "" {
				if cents, perr := strconv.ParseFloat(strings.TrimSpace(rawVal), 64); perr == nil {
					usd := cents / 100.0
					base.Credits = &QuotaCreditBalance{
						Currency:     "USD",
						Balance:      ptrRawFloat(usd),
						HasCredits:   usd > 0,
						DisplayValue: fmt.Sprintf("$%.2f", usd),
					}
					base.Status = "ok"
					base.AuthStatus = "ready"
					base.Account = "team:" + teamID
					return base
				}
			}
		}
		base.Status = "unsupported"
		base.ErrorCode = "quota_unsupported"
		return base
	}
	base.Status = "unsupported"
	base.ErrorCode = "quota_unsupported"
	return base
}

// --- DeepSeek Harness (dsh -> DeepSeek /user/balance API) ---

type deepseekBalanceResp struct {
	IsAvailable  bool `json:"is_available"`
	BalanceInfos []struct {
		Currency        string `json:"currency"`
		TotalBalance    string `json:"total_balance"`
		GrantedBalance  string `json:"granted_balance"`
		ToppedUpBalance string `json:"topped_up_balance"`
	} `json:"balance_infos"`
}

func queryDshQuota(ctx context.Context, base HarnessQuota) HarnessQuota {
	apiKey := strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
	if apiKey == "" {
		base.Status = "unsupported"
		base.ErrorCode = "quota_unsupported"
		return base
	}
	base.Source = "deepseek_api"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, deepseekBalURL, nil)
	if err != nil {
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = err.Error()
		return base
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")
	resp, err := quotaHTTPClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			base.Status = "error"
			base.ErrorCode = "timeout"
			base.Error = "DeepSeek balance request timed out"
			return base
		}
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = quotaErrorSummary(err.Error(), 180)
		return base
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		base.Status = "needs_login"
		base.ErrorCode = "needs_login"
		base.AuthStatus = "needs_login"
		return base
	}
	if resp.StatusCode >= 400 {
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = fmt.Sprintf("DeepSeek balance API returned HTTP %d", resp.StatusCode)
		return base
	}
	var parsed deepseekBalanceResp
	if err := json.Unmarshal(body, &parsed); err != nil {
		base.Status = "error"
		base.ErrorCode = "fetch_failed"
		base.Error = "Failed to parse DeepSeek balance response"
		return base
	}
	if len(parsed.BalanceInfos) > 0 {
		info := parsed.BalanceInfos[0]
		cb := &QuotaCreditBalance{
			Currency:     strings.TrimSpace(info.Currency),
			HasCredits:   parsed.IsAvailable,
			DisplayValue: strings.TrimSpace(info.TotalBalance),
		}
		if f, perr := strconv.ParseFloat(strings.TrimSpace(info.TotalBalance), 64); perr == nil {
			cb.Balance = ptrRawFloat(f)
		}
		base.Credits = cb
	}
	base.Status = "ok"
	base.AuthStatus = "ready"
	return base
}

// --- Pi Coding Agent (pi) ---
// Pi has no official unified quota CLI or API; never inspect ~/.pi/agent/auth.json for OAuth tokens.

func queryPiQuota(_ context.Context, base HarnessQuota) HarnessQuota {
	base.Status = "unsupported"
	base.ErrorCode = "quota_unsupported"
	return base
}

func extractJSONObject(raw []byte) []byte {
	s := strings.TrimSpace(string(raw))
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start < 0 || end <= start {
		return nil
	}
	return []byte(s[start : end+1])
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func stringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func quotaErrorSummary(s string, max int) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	if max <= 0 || len(s) <= max {
		return s
	}
	count := 0
	for i := range s {
		if count == max {
			return s[:i] + "..."
		}
		count++
	}
	return s
}

package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	quotaAlertsPollInterval = 5 * time.Minute
	quotaAlertsPeerTimeout  = 10 * time.Second
	quotaAlertsDedupWindow  = 7 * 24 * time.Hour

	// quotaResetMinRecoveryPct requires a genuine upward replenishment (>= 1.5%,
	// matching harness.quotaResetJumpThreshold) from a genuinely consumed state
	// before emitting a quota_reset notification, preventing false positives from
	// idle full buckets whose estimated resetAt slides forward or minor rounding jitter.
	quotaResetMinRecoveryPct = 1.5

	quotaLevelOK       = "ok"
	quotaLevelWarn     = "warn"
	quotaLevelCritical = "critical"
)

// QuotaAlertSample is a single normalized bucket observation fed into the pure state machine.
type QuotaAlertSample struct {
	AccountKey       string
	DisplayLabel     string
	HarnessID        string
	HarnessLabel     string
	BucketID         string
	BucketLabel      string
	Window           string
	RemainingPercent float64
	HasRemaining     bool
	ResetAt          string
	Disabled         bool
	SyntheticReset   bool
}

// QuotaAlertEvent describes a push notification emitted by EvaluateQuotaBucketAlert.
type QuotaAlertEvent struct {
	Kind       string // "quota_warn", "quota_critical", "quota_reset", "quota_reset_soon"
	Level      string // "active" or "time-sensitive"
	DedupKey   string
	CollapseID string
	DeepLink   string
	Title      string
	Body       string
	Loc        *push.PushLoc
	Suppressed bool // true when suppressed by quiet hours / DND
}

func formatFixedUTCString(t time.Time) string {
	return t.UTC().Format(state.FixedWidthUTCFormat)
}

func quotaCycleKey(accountKey, bucketID, resetAt string) string {
	rt := strings.TrimSpace(resetAt)
	if rt == "" {
		return accountKey + ":" + bucketID + ":no-reset"
	}
	if t, err := time.Parse(time.RFC3339Nano, rt); err == nil {
		return accountKey + ":" + bucketID + ":" + t.UTC().Format(time.RFC3339)
	}
	return accountKey + ":" + bucketID + ":" + rt
}

// resetAtRolledForward reports whether next advances strictly more than 5 minutes
// past prev. Unlike symmetric harness.ResetAtRolledOver, backwards jumps from stale
// snapshots never count as a forward cycle rollover for reset notifications.
func resetAtRolledForward(prev, next string) bool {
	prev = strings.TrimSpace(prev)
	next = strings.TrimSpace(next)
	if prev == "" || next == "" || prev == next {
		return false
	}
	t1, err1 := time.Parse(time.RFC3339Nano, prev)
	t2, err2 := time.Parse(time.RFC3339Nano, next)
	if err1 != nil || err2 != nil {
		return prev != next
	}
	return t2.Sub(t1) > 5*time.Minute
}

func hasValidObservedRemaining(prev *state.QuotaAlertState) bool {
	if prev == nil {
		return false
	}
	if math.IsNaN(prev.LastRemainingPct) || math.IsInf(prev.LastRemainingPct, 0) {
		return false
	}
	if prev.LastRemainingPct < 0 || prev.LastRemainingPct > 100 {
		return false
	}
	if strings.TrimSpace(prev.LastObservedAt) != "" {
		return true
	}
	// Legacy persisted rows predating last_observed_at still carry UpdatedAt;
	// reject uninitialized structs (both timestamps empty) and guard against an
	// unobserved 0% default unless LastLevel was critical.
	if strings.TrimSpace(prev.UpdatedAt) != "" {
		return prev.LastRemainingPct > 0 || prev.LastLevel == quotaLevelCritical
	}
	return false
}

// isQuotaReplenished reports whether curRem reflects a genuine recovery from a
// previously observed consumed state, filtering out idle full buckets (100% -> 100%),
// floating/rounding jitter (< 1.5%), and unchanged or still-draining buckets.
func isQuotaReplenished(prev *state.QuotaAlertState, curRem float64) bool {
	if !hasValidObservedRemaining(prev) {
		return false
	}
	if math.IsNaN(curRem) || math.IsInf(curRem, 0) {
		return false
	}
	prevRem := prev.LastRemainingPct
	return prevRem <= 100.0-quotaResetMinRecoveryPct && curRem-prevRem >= quotaResetMinRecoveryPct
}

func parseHHMMMinutes(hhmm string) (int, bool) {
	s := strings.TrimSpace(hhmm)
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	h, err1 := strconv.Atoi(s[:2])
	m, err2 := strconv.Atoi(s[3:])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func isInQuietHours(cfg state.QuotaAlertsConfig, now time.Time) bool {
	if !cfg.QuietHoursEnabled {
		return false
	}
	startMin, ok1 := parseHHMMMinutes(cfg.QuietHoursStart)
	endMin, ok2 := parseHHMMMinutes(cfg.QuietHoursEnd)
	if !ok1 || !ok2 || startMin == endMin {
		return false
	}
	cur := now.Hour()*60 + now.Minute()
	if startMin < endMin {
		return cur >= startMin && cur < endMin
	}
	return cur >= startMin || cur < endMin
}

func buildQuotaDeepLink(harnessID, accountKey, window string) string {
	q := url.Values{}
	if h := strings.TrimSpace(harnessID); h != "" {
		q.Set("harness", h)
	}
	if a := strings.TrimSpace(accountKey); a != "" {
		q.Set("account", a)
	}
	if w := strings.TrimSpace(window); w != "" {
		q.Set("window", w)
	}
	if enc := q.Encode(); enc != "" {
		return "pebble://settings/quota?" + enc
	}
	return "pebble://settings/quota"
}

func quotaDisplayTarget(sample QuotaAlertSample) string {
	name := strings.TrimSpace(sample.HarnessLabel)
	if name == "" {
		name = strings.TrimSpace(sample.HarnessID)
	}
	if lbl := strings.TrimSpace(sample.DisplayLabel); lbl != "" {
		return fmt.Sprintf("%s (%s)", name, lbl)
	}
	return name
}

// EvaluateQuotaBucketAlert is the pure, side-effect-free V1 quota alert state machine.
// It enforces:
//   - Credit-only harness exclusion (grok, dsh).
//   - Synthetic reset suppression (never fires quota_reset from Claude synthetic 100% snapshots).
//   - Cycle rollover via forward resetAt shift (> 5m) gated by genuine upward quota replenishment
//     (>= 1.5% recovery from a consumed state), preventing false resets on idle full buckets.
//   - Warn/critical hysteresis to prevent boundary flapping.
//   - Reset-soon gating (low quota only by default).
//   - Quiet hours / DND with optional critical time-sensitive bypass.
func EvaluateQuotaBucketAlert(cfg state.QuotaAlertsConfig, prev *state.QuotaAlertState, sample QuotaAlertSample, now time.Time) (state.QuotaAlertState, []QuotaAlertEvent) {
	nowUTC := now.UTC()
	var next state.QuotaAlertState
	if prev != nil {
		next = *prev
	}
	next.AccountKey = sample.AccountKey
	next.HarnessID = strings.ToLower(strings.TrimSpace(sample.HarnessID))
	next.BucketID = sample.BucketID

	if !harness.IsPercentageQuotaHarness(sample.HarnessID) || sample.Disabled || !sample.HasRemaining {
		return next, nil
	}

	// Synthetic reset snapshots (e.g. Claude clock passing b.ResetAt) must NEVER
	// trigger a quota_reset notification or overwrite real cycle state.
	if sample.SyntheticReset {
		next.LastSyntheticReset = true
		next.UpdatedAt = formatFixedUTCString(nowUTC)
		return next, nil
	}

	rem := sample.RemainingPercent
	if rem < 0 {
		rem = 0
	}
	if rem > 100 {
		rem = 100
	}
	if next.LastLevel == "" {
		next.LastLevel = quotaLevelOK
	}

	inDND := isInQuietHours(cfg, now)
	target := quotaDisplayTarget(sample)
	bucketName := strings.TrimSpace(sample.BucketLabel)
	if bucketName == "" {
		bucketName = sample.BucketID
	}
	deepLink := buildQuotaDeepLink(sample.HarnessID, sample.AccountKey, sample.Window)
	var events []QuotaAlertEvent

	// Cycle initialization & rollover detection (no fixed 5m rounding, no hourly no-reset bucket).
	curResetAt := strings.TrimSpace(sample.ResetAt)
	prevResetAt := strings.TrimSpace(next.LastResetAt)
	emitQuotaReset := func(resetCycleKey string) {
		if cfg.ResetNotify && next.ResetSentCycle != resetCycleKey {
			dedupKey := resetCycleKey + ":reset"
			events = append(events, QuotaAlertEvent{
				Kind:       "quota_reset",
				Level:      "active",
				DedupKey:   dedupKey,
				CollapseID: harness.QuotaCollapseID(sample.AccountKey, sample.BucketID, "quota_reset"),
				DeepLink:   deepLink,
				Title:      fmt.Sprintf("%s quota reset", target),
				Body:       fmt.Sprintf("%s is back to %.0f%% remaining.", bucketName, rem),
				Loc: &push.PushLoc{
					TitleKey:  push.LocKeyQuotaResetTitle,
					TitleArgs: []string{target},
					BodyKey:   push.LocKeyQuotaResetBody,
					BodyArgs:  []string{bucketName, fmt.Sprintf("%.0f", rem)},
				},
				Suppressed: inDND,
			})
			next.ResetSentCycle = resetCycleKey
			next.ResetSentAt = formatFixedUTCString(nowUTC)
		}
		next.LastLevel = quotaLevelOK
		next.WarnSentAt = ""
		next.CriticalSentAt = ""
		next.ResetSoonSentAt = ""
		next.BurnFastSentAt = ""
	}
	if prev == nil || next.CycleKey == "" {
		next.LastResetAt = curResetAt
		next.CycleKey = quotaCycleKey(sample.AccountKey, sample.BucketID, curResetAt)
	} else if curResetAt != "" && prevResetAt != "" && resetAtRolledForward(prevResetAt, curResetAt) {
		oldCycle := next.CycleKey
		newCycle := quotaCycleKey(sample.AccountKey, sample.BucketID, curResetAt)
		if isQuotaReplenished(prev, rem) {
			emitQuotaReset(oldCycle)
		}
		next.LastResetAt = curResetAt
		next.CycleKey = newCycle
	} else if curResetAt != "" && prevResetAt == "" {
		// Real resetAt appeared after a no-reset or synthetic state: bind to this real cycle.
		next.LastResetAt = curResetAt
		next.CycleKey = quotaCycleKey(sample.AccountKey, sample.BucketID, curResetAt)
		if isQuotaReplenished(prev, rem) {
			emitQuotaReset(next.CycleKey)
		}
	} else if curResetAt == "" && prevResetAt != "" && isQuotaReplenished(prev, rem) {
		// Providers like Antigravity omit reset_time after a consumed cycle resets back to 100%.
		passedBoundary := rem >= 100.0-quotaResetMinRecoveryPct
		if !passedBoundary {
			if prevRT, err := time.Parse(time.RFC3339Nano, prevResetAt); err == nil {
				passedBoundary = !nowUTC.Before(prevRT.UTC().Add(-5 * time.Minute))
			}
		}
		if passedBoundary {
			oldCycle := next.CycleKey
			emitQuotaReset(oldCycle)
			next.LastResetAt = ""
			next.CycleKey = quotaCycleKey(sample.AccountKey, sample.BucketID, "")
		}
	}

	next.LastSyntheticReset = false

	// Threshold & hysteresis state transitions.
	warn := float64(cfg.WarnPercent)
	crit := float64(cfg.CriticalPercent)
	hyst := float64(cfg.HysteresisPercent)
	curLevel := next.LastLevel
	newLevel := curLevel

	switch curLevel {
	case quotaLevelCritical:
		if rem > warn+hyst {
			newLevel = quotaLevelOK
		} else if rem > crit+hyst {
			newLevel = quotaLevelWarn
		}
	case quotaLevelWarn:
		if rem <= crit {
			newLevel = quotaLevelCritical
		} else if rem > warn+hyst {
			newLevel = quotaLevelOK
		}
	default: // quotaLevelOK
		if rem <= crit {
			newLevel = quotaLevelCritical
		} else if rem <= warn {
			newLevel = quotaLevelWarn
		}
	}

	if newLevel == quotaLevelCritical && next.CriticalSentAt == "" {
		level := "active"
		suppressed := inDND
		if cfg.CriticalBypassDND {
			level = "time-sensitive"
			suppressed = false
		}
		events = append(events, QuotaAlertEvent{
			Kind:       "quota_critical",
			Level:      level,
			DedupKey:   next.CycleKey + ":critical",
			CollapseID: harness.QuotaCollapseID(sample.AccountKey, sample.BucketID, "quota_critical"),
			DeepLink:   deepLink,
			Title:      fmt.Sprintf("%s quota critical", target),
			Body:       fmt.Sprintf("%s has %.0f%% remaining.", bucketName, rem),
			Loc: &push.PushLoc{
				TitleKey:  push.LocKeyQuotaCriticalTitle,
				TitleArgs: []string{target},
				BodyKey:   push.LocKeyQuotaCriticalBody,
				BodyArgs:  []string{bucketName, fmt.Sprintf("%.0f", rem)},
			},
			Suppressed: suppressed,
		})
		next.CriticalSentAt = formatFixedUTCString(nowUTC)
	} else if newLevel == quotaLevelWarn && curLevel != quotaLevelCritical && next.WarnSentAt == "" {
		events = append(events, QuotaAlertEvent{
			Kind:       "quota_warn",
			Level:      "active",
			DedupKey:   next.CycleKey + ":warn",
			CollapseID: harness.QuotaCollapseID(sample.AccountKey, sample.BucketID, "quota_warn"),
			DeepLink:   deepLink,
			Title:      fmt.Sprintf("%s quota low", target),
			Body:       fmt.Sprintf("%s has %.0f%% remaining.", bucketName, rem),
			Loc: &push.PushLoc{
				TitleKey:  push.LocKeyQuotaWarnTitle,
				TitleArgs: []string{target},
				BodyKey:   push.LocKeyQuotaWarnBody,
				BodyArgs:  []string{bucketName, fmt.Sprintf("%.0f", rem)},
			},
			Suppressed: inDND,
		})
		next.WarnSentAt = formatFixedUTCString(nowUTC)
	}

	// Reset-soon reminder (only when low by default to avoid noise at 90% remaining).
	if cfg.ResetSoonMinutes > 0 && curResetAt != "" && next.ResetSoonSentAt == "" {
		lowEnough := !cfg.ResetSoonOnlyWhenLow || newLevel == quotaLevelWarn || newLevel == quotaLevelCritical
		if lowEnough {
			if resetTime, err := time.Parse(time.RFC3339Nano, curResetAt); err == nil {
				until := resetTime.UTC().Sub(nowUTC)
				if until > 0 && until <= time.Duration(cfg.ResetSoonMinutes)*time.Minute {
					mins := int(until.Round(time.Minute).Minutes())
					if mins < 1 {
						mins = 1
					}
					events = append(events, QuotaAlertEvent{
						Kind:       "quota_reset_soon",
						Level:      "active",
						DedupKey:   next.CycleKey + ":reset_soon",
						CollapseID: harness.QuotaCollapseID(sample.AccountKey, sample.BucketID, "quota_reset_soon"),
						DeepLink:   deepLink,
						Title:      fmt.Sprintf("%s resets soon", target),
						Body:       fmt.Sprintf("%s resets in %dm (%.0f%% left).", bucketName, mins, rem),
						Loc: &push.PushLoc{
							TitleKey:  push.LocKeyQuotaResetSoonTitle,
							TitleArgs: []string{target},
							BodyKey:   push.LocKeyQuotaResetSoonBody,
							BodyArgs:  []string{bucketName, strconv.Itoa(mins), fmt.Sprintf("%.0f", rem)},
						},
						Suppressed: inDND,
					})
					next.ResetSoonSentAt = formatFixedUTCString(nowUTC)
				}
			}
		}
	}

	// Burn-rate alert ("quota burning too fast"): at most once per cycle when
	// remaining quota drops significantly over >= 5 minutes faster than configured %/h.
	if cfg.BurnFastPercentPerHour > 0 && next.BurnFastSentAt == "" && prev != nil && prev.CycleKey == next.CycleKey && strings.TrimSpace(prev.LastObservedAt) != "" && rem > crit {
		if prevObs, err := time.Parse(time.RFC3339Nano, prev.LastObservedAt); err == nil {
			dt := nowUTC.Sub(prevObs.UTC())
			drop := prev.LastRemainingPct - rem
			if dt >= 5*time.Minute && drop >= 5.0 {
				ratePerHour := drop / dt.Hours()
				if ratePerHour >= float64(cfg.BurnFastPercentPerHour) {
					events = append(events, QuotaAlertEvent{
						Kind:       "quota_burn_fast",
						Level:      "active",
						DedupKey:   next.CycleKey + ":burn_fast",
						CollapseID: harness.QuotaCollapseID(sample.AccountKey, sample.BucketID, "quota_burn_fast"),
						DeepLink:   deepLink,
						Title:      fmt.Sprintf("%s burning quota fast", target),
						Body:       fmt.Sprintf("%s dropped %.0f%% (~%.0f%%/h), %.0f%% remaining.", bucketName, drop, ratePerHour, rem),
						Loc: &push.PushLoc{
							TitleKey:  push.LocKeyQuotaBurnFastTitle,
							TitleArgs: []string{target},
							BodyKey:   push.LocKeyQuotaBurnFastBody,
							BodyArgs:  []string{bucketName, fmt.Sprintf("%.0f", drop), fmt.Sprintf("%.0f", ratePerHour), fmt.Sprintf("%.0f", rem)},
						},
						Suppressed: inDND,
					})
					next.BurnFastSentAt = formatFixedUTCString(nowUTC)
				}
			}
		}
	}

	next.LastLevel = newLevel
	next.LastRemainingPct = rem
	next.LastObservedAt = formatFixedUTCString(nowUTC)
	next.UpdatedAt = formatFixedUTCString(nowUTC)
	return next, events
}

// SetPeerQuotaFetcher installs the callback used by the schedule leader to fetch
// remote peer quotas (typically wired by HTTPServer via callPeerJSON("/api/harnesses/quota")).
func (h *Hub) SetPeerQuotaFetcher(fn func(ctx context.Context, peerID string) ([]harness.HarnessQuota, error)) {
	if h == nil {
		return
	}
	h.peerQuotaFetcherMu.Lock()
	h.peerQuotaFetcher = fn
	h.peerQuotaFetcherMu.Unlock()
}

func configQuotaAlertsToState(q *config.QuotaAlertsConfig) state.QuotaAlertsConfig {
	if q == nil {
		return state.DefaultQuotaAlertsConfig()
	}
	out := state.QuotaAlertsConfig{
		Enabled:                q.Enabled,
		WarnPercent:            q.WarnPercent,
		CriticalPercent:        q.CriticalPercent,
		HysteresisPercent:      q.HysteresisPercent,
		BurnFastPercentPerHour: q.BurnFastPercentPerHour,
		DailyCap:               q.DailyCap,
		ResetNotify:            q.ResetNotify,
		ResetSoonMinutes:       q.ResetSoonMinutes,
		ResetSoonOnlyWhenLow:   q.ResetSoonOnlyWhenLow,
		CriticalBypassDND:      q.CriticalBypassDND,
		QuietHoursEnabled:      q.QuietHoursEnabled,
		QuietHoursStart:        q.QuietHoursStart,
		QuietHoursEnd:          q.QuietHoursEnd,
		AccountAliases:         map[string]string{},
	}
	for k, v := range q.AccountAliases {
		out.AccountAliases[k] = v
	}
	return out
}

func stateQuotaAlertsToConfig(q state.QuotaAlertsConfig, updatedAt, updatedBy string) *config.QuotaAlertsConfig {
	aliases := map[string]string{}
	for k, v := range q.AccountAliases {
		aliases[k] = v
	}
	return &config.QuotaAlertsConfig{
		Enabled:                q.Enabled,
		WarnPercent:            q.WarnPercent,
		CriticalPercent:        q.CriticalPercent,
		HysteresisPercent:      q.HysteresisPercent,
		BurnFastPercentPerHour: q.BurnFastPercentPerHour,
		DailyCap:               q.DailyCap,
		ResetNotify:            q.ResetNotify,
		ResetSoonMinutes:       q.ResetSoonMinutes,
		ResetSoonOnlyWhenLow:   q.ResetSoonOnlyWhenLow,
		CriticalBypassDND:      q.CriticalBypassDND,
		QuietHoursEnabled:      q.QuietHoursEnabled,
		QuietHoursStart:        q.QuietHoursStart,
		QuietHoursEnd:          q.QuietHoursEnd,
		AccountAliases:         aliases,
		UpdatedAt:              strings.TrimSpace(updatedAt),
		UpdatedBy:              strings.TrimSpace(updatedBy),
	}
}

// migrateLegacyQuotaAndPushConfig promotes one-time local SQLite meta overrides
// for quota alerts and push categories into HubConfig in memory when HubConfig
// does not yet carry them, without stamping synthetic newer timestamps so remote
// Mesh edits remain authoritative.
func (h *Hub) migrateLegacyQuotaAndPushConfig() {
	if h == nil || h.cfg == nil || h.store == nil {
		return
	}
	h.lanesMu.Lock()
	if h.cfg.QuotaAlerts == nil {
		if raw := strings.TrimSpace(h.store.GetMeta(state.QuotaAlertsConfigMetaKey)); raw != "" {
			stCfg := h.store.GetQuotaAlertsConfig()
			h.cfg.QuotaAlerts = stateQuotaAlertsToConfig(stCfg, "", "")
		}
	}
	var pushCatsToApply *config.PushCategoriesConfig
	if h.cfg.PushCategoriesUpdatedAt == "" && h.cfg.Push.Categories.IsZero() {
		if raw := strings.TrimSpace(h.store.GetMeta(pushCategoriesMetaKey)); raw != "" {
			var persisted config.PushCategoriesConfig
			if json.Unmarshal([]byte(raw), &persisted) == nil {
				h.cfg.Push.Categories = config.ClonePushCategoriesConfig(persisted)
				cp := config.ClonePushCategoriesConfig(persisted)
				pushCatsToApply = &cp
			}
		}
	} else if !h.cfg.Push.Categories.IsZero() {
		cp := config.ClonePushCategoriesConfig(h.cfg.Push.Categories)
		pushCatsToApply = &cp
	}
	h.lanesMu.Unlock()
	if pushCatsToApply != nil && h.push != nil {
		h.push.SetCategories(*pushCatsToApply)
	}
}

// GetQuotaAlertsConfig returns the cluster-synced V1 quota alerts config (or defaults).
func (h *Hub) GetQuotaAlertsConfig() state.QuotaAlertsConfig {
	if h == nil {
		return state.DefaultQuotaAlertsConfig()
	}
	h.lanesMu.RLock()
	var qa *config.QuotaAlertsConfig
	if h.cfg != nil && h.cfg.QuotaAlerts != nil {
		qa = config.CloneQuotaAlertsConfig(h.cfg.QuotaAlerts)
	}
	h.lanesMu.RUnlock()
	if qa != nil {
		stCfg := configQuotaAlertsToState(qa)
		if err := state.NormalizeAndValidateQuotaAlertsConfig(&stCfg); err == nil {
			return stCfg
		}
	}
	if h.store != nil {
		return h.store.GetQuotaAlertsConfig()
	}
	return state.DefaultQuotaAlertsConfig()
}

// SetQuotaAlertsConfig validates, persists, and Mesh-syncs the V1 quota alerts config.
func (h *Hub) SetQuotaAlertsConfig(cfg state.QuotaAlertsConfig) error {
	if h == nil {
		return fmt.Errorf("hub unavailable")
	}
	if err := state.NormalizeAndValidateQuotaAlertsConfig(&cfg); err != nil {
		return err
	}
	h.lanesMu.Lock()
	if h.cfg == nil {
		h.lanesMu.Unlock()
		return fmt.Errorf("config unavailable")
	}
	prevAt := ""
	if h.cfg.QuotaAlerts != nil {
		prevAt = h.cfg.QuotaAlerts.UpdatedAt
	}
	updatedAt := nextMonotonicEmbedTimestamp(prevAt)
	updatedBy := strings.TrimSpace(h.HostID())
	nextQA := stateQuotaAlertsToConfig(cfg, updatedAt, updatedBy)
	h.cfg.QuotaAlerts = config.CloneQuotaAlertsConfig(nextQA)
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	h.lanesMu.Unlock()

	if cfgPath != "" {
		saved := config.CloneQuotaAlertsConfig(nextQA)
		h.cfgPersist.enqueue(cfgPath, projectRoot, "quotaAlerts", func(raw *config.HubConfig) error {
			raw.QuotaAlerts = config.CloneQuotaAlertsConfig(saved)
			return nil
		})
	}
	if h.store != nil {
		_ = h.store.SetQuotaAlertsConfig(cfg)
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed", Payload: SettingsChangedPayload{Section: "quotaAlerts"}})
	h.notifyLocalSettingsSync()
	return nil
}

const pushCategoriesMetaKey = "push_categories_v1"

// PushCategoriesView is the resolved boolean representation of push category toggles.
type PushCategoriesView struct {
	Bot                  bool `json:"bot"`
	ApprovalsAndTakeover bool `json:"approvalsAndTakeover"`
	ProjectSync          bool `json:"projectSync"`
	Quota                bool `json:"quota"`
	SystemAndMesh        bool `json:"systemAndMesh"`
}

func resolvePushCategoriesView(c config.PushCategoriesConfig) PushCategoriesView {
	return PushCategoriesView{
		Bot:                  c.Bot == nil || *c.Bot,
		ApprovalsAndTakeover: c.ApprovalsAndTakeover == nil || *c.ApprovalsAndTakeover,
		ProjectSync:          c.ProjectSync == nil || *c.ProjectSync,
		Quota:                c.Quota == nil || *c.Quota,
		SystemAndMesh:        c.SystemAndMesh == nil || *c.SystemAndMesh,
	}
}

// GetPushCategories returns the effective cluster-synced push category toggles.
func (h *Hub) GetPushCategories() PushCategoriesView {
	if h == nil {
		return resolvePushCategoriesView(config.PushCategoriesConfig{})
	}
	h.lanesMu.RLock()
	var cats config.PushCategoriesConfig
	hasCfgCats := false
	if h.cfg != nil {
		cats = config.ClonePushCategoriesConfig(h.cfg.Push.Categories)
		hasCfgCats = h.cfg.PushCategoriesUpdatedAt != "" || !cats.IsZero()
	}
	h.lanesMu.RUnlock()
	if !hasCfgCats && h.store != nil {
		if raw := strings.TrimSpace(h.store.GetMeta(pushCategoriesMetaKey)); raw != "" {
			var persisted config.PushCategoriesConfig
			if json.Unmarshal([]byte(raw), &persisted) == nil {
				cats = persisted
			}
		}
	}
	return resolvePushCategoriesView(cats)
}

// SetPushCategories persists push category toggles to HubConfig, SQLite fallback,
// live push manager, and triggers immediate Mesh portable settings sync.
func (h *Hub) SetPushCategories(v PushCategoriesView) (PushCategoriesView, error) {
	if h == nil {
		return v, fmt.Errorf("hub unavailable")
	}
	bBot, bAppr, bProj, bQuota, bSys := v.Bot, v.ApprovalsAndTakeover, v.ProjectSync, v.Quota, v.SystemAndMesh
	cats := config.PushCategoriesConfig{
		Bot:                  &bBot,
		ApprovalsAndTakeover: &bAppr,
		ProjectSync:          &bProj,
		Quota:                &bQuota,
		SystemAndMesh:        &bSys,
	}
	h.lanesMu.Lock()
	if h.cfg == nil {
		h.lanesMu.Unlock()
		return v, fmt.Errorf("config unavailable")
	}
	updatedAt := nextMonotonicEmbedTimestamp(h.cfg.PushCategoriesUpdatedAt)
	updatedBy := strings.TrimSpace(h.HostID())
	h.cfg.Push.Categories = config.ClonePushCategoriesConfig(cats)
	h.cfg.PushCategoriesUpdatedAt = updatedAt
	h.cfg.PushCategoriesUpdatedBy = updatedBy
	cfgPath, projectRoot := h.cfg.ConfigPath, h.cfg.ProjectRoot
	h.lanesMu.Unlock()

	if cfgPath != "" {
		saved := config.ClonePushCategoriesConfig(cats)
		h.cfgPersist.enqueue(cfgPath, projectRoot, "pushCategories", func(raw *config.HubConfig) error {
			raw.Push.Categories = config.ClonePushCategoriesConfig(saved)
			raw.PushCategoriesUpdatedAt = updatedAt
			raw.PushCategoriesUpdatedBy = updatedBy
			return nil
		})
	}
	if h.store != nil {
		if raw, err := json.Marshal(cats); err == nil {
			_ = h.store.SetMeta(pushCategoriesMetaKey, string(raw))
		}
	}
	if h.push != nil {
		h.push.SetCategories(cats)
	}
	h.InvalidateAppliedPortableHashes()
	h.broadcast(Event{Type: "settings_changed", Payload: SettingsChangedPayload{Section: "pushCategories"}})
	h.notifyLocalSettingsSync()
	return v, nil
}

// SendTestQuotaAlert sends a manual test notification through the real push pipeline.
func (h *Hub) SendTestQuotaAlert(ctx context.Context) bool {
	if h == nil || h.push == nil {
		return false
	}
	_ = ctx
	return h.push.SendQuotaAlert(push.QuotaAlertOptions{
		Alert: push.APSAlert{
			Title: "Quota alerts test",
			Body:  "Notifications for low quota and resets are working.",
		},
		Loc: &push.PushLoc{
			TitleKey: push.LocKeyQuotaTestTitle,
			BodyKey:  push.LocKeyQuotaTestBody,
		},
		Level:       "active",
		CollapseID:  harness.QuotaCollapseID("test", "test", "quota_test"),
		DeepLink:    "pebble://settings/quota",
		Kind:        "quota_test",
		DedupKey:    fmt.Sprintf("quota_test:%d", time.Now().UTC().UnixNano()),
		DedupWindow: 10 * time.Second,
	})
}

func (h *Hub) startQuotaAlertsLoop() {
	if h == nil || h.bgCtx == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(quotaAlertsPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-h.bgCtx.Done():
				return
			case <-ticker.C:
				h.runQuotaAlertsTick(h.bgCtx)
			}
		}
	}()
}

func (h *Hub) collectAllClusterQuotas(ctx context.Context) []harness.HarnessQuota {
	selfID := strings.TrimSpace(h.selfCanonicalScheduleID())
	var mu sync.Mutex
	var all []harness.HarnessQuota

	var wg sync.WaitGroup
	// Local host quotas with independent 10s timeout.
	wg.Add(1)
	go func() {
		defer wg.Done()
		lCtx, cancel := context.WithTimeout(ctx, quotaAlertsPeerTimeout)
		defer cancel()
		quotas := h.HarnessQuotas(lCtx, "", false)
		for i := range quotas {
			if strings.TrimSpace(quotas[i].PeerID) == "" {
				quotas[i].PeerID = selfID
			}
		}
		mu.Lock()
		all = append(all, quotas...)
		mu.Unlock()
	}()

	// Remote online peers fetched concurrently with independent 10s timeouts.
	// Collect from BOTH legacy WS nodes AND pure Mesh peers so pure Mesh
	// topologies evaluate cluster-wide quota alerts seamlessly.
	h.peerQuotaFetcherMu.RLock()
	fetcher := h.peerQuotaFetcher
	h.peerQuotaFetcherMu.RUnlock()
	if fetcher != nil {
		seenPeers := make(map[string]struct{})
		var peerIDs []string
		addPeer := func(rawID string) {
			pid := strings.TrimSpace(rawID)
			if pid == "" || strings.EqualFold(pid, selfID) || strings.EqualFold(pid, "local") {
				return
			}
			key := strings.ToLower(pid)
			if _, dup := seenPeers[key]; dup {
				return
			}
			seenPeers[key] = struct{}{}
			peerIDs = append(peerIDs, pid)
		}
		if h.nodes != nil {
			for _, n := range h.nodes.List() {
				if !n.Connected {
					continue
				}
				addPeer(n.ID)
			}
		}
		for _, cap := range h.PeerCapabilities(ctx) {
			if !cap.Online || strings.EqualFold(strings.TrimSpace(cap.PriorityTier), "client_only") {
				continue
			}
			addPeer(cap.PeerID)
		}
		for _, pid := range h.onlineRemoteNodeIDs() {
			addPeer(pid)
		}
		for _, peerID := range peerIDs {
			wg.Add(1)
			go func(pid string) {
				defer wg.Done()
				pCtx, cancel := context.WithTimeout(ctx, quotaAlertsPeerTimeout)
				defer cancel()
				quotas, err := fetcher(pCtx, pid)
				if err != nil {
					log.Printf("[quota-alerts] peer=%s quota fetch skipped: %v", pid, err)
					return
				}
				for i := range quotas {
					if strings.TrimSpace(quotas[i].PeerID) == "" {
						quotas[i].PeerID = pid
					}
				}
				mu.Lock()
				all = append(all, quotas...)
				mu.Unlock()
			}(peerID)
		}
	}

	wg.Wait()
	return all
}

func (h *Hub) runQuotaAlertsTick(ctx context.Context) {
	if h == nil || h.store == nil || h.push == nil {
		return
	}
	cfg := h.GetQuotaAlertsConfig()
	if !cfg.Enabled {
		return
	}
	isLeader, _, _ := h.IsMeshScheduleLeader(ctx)
	if !isLeader {
		return
	}
	h.SyncMeshQuotaAlertState(ctx)
	quotas := h.collectAllClusterQuotas(ctx)
	h.evaluateClusterQuotasForAlerts(cfg, quotas, time.Now())
}

func (h *Hub) evaluateClusterQuotasForAlerts(cfg state.QuotaAlertsConfig, quotas []harness.HarnessQuota, now time.Time) {
	if h == nil || h.store == nil || h.push == nil {
		return
	}
	merged := harness.MergeClusterQuotas(quotas, nil, cfg.AccountAliases, now)
	sentToday := 0
	if cfg.DailyCap > 0 {
		dayStart := now.UTC().Truncate(24 * time.Hour)
		if n, err := h.store.CountQuotaAlertsSentSince(formatFixedUTCString(dayStart)); err == nil {
			sentToday = n
		}
	}
	for _, acct := range merged.Accounts {
		q := acct.Quota
		if !harness.IsPercentageQuotaHarness(q.HarnessID) {
			continue
		}
		acctKey, displayLabel := acct.AccountKey, acct.DisplayLabel
		for _, g := range q.Groups {
			for _, b := range g.Buckets {
				if b.Disabled || b.RemainingPercent == nil {
					continue
				}
				bucketID := strings.TrimSpace(b.ID)
				if bucketID == "" {
					bucketID = strings.TrimSpace(b.Label)
				}
				if bucketID == "" {
					continue
				}
				prev, err := h.store.GetQuotaAlertState(acctKey, bucketID)
				if err != nil {
					log.Printf("[quota-alerts] load state failed acct=%s bucket=%s: %v", acctKey, bucketID, err)
					continue
				}
				sample := QuotaAlertSample{
					AccountKey:       acctKey,
					DisplayLabel:     displayLabel,
					HarnessID:        q.HarnessID,
					HarnessLabel:     q.Label,
					BucketID:         bucketID,
					BucketLabel:      b.Label,
					Window:           b.Window,
					RemainingPercent: *b.RemainingPercent,
					HasRemaining:     true,
					ResetAt:          b.ResetAt,
					Disabled:         b.Disabled,
					SyntheticReset:   b.SyntheticReset,
				}
				next, events := EvaluateQuotaBucketAlert(cfg, prev, sample, now)
				var failedKinds map[string]bool
				var anyPushSucceeded bool
				for _, ev := range events {
					if ev.Suppressed {
						continue
					}
					if cfg.DailyCap > 0 && sentToday >= cfg.DailyCap {
						log.Printf("[quota-alerts] daily cap (%d) reached; suppressing %s for acct=%s bucket=%s", cfg.DailyCap, ev.Kind, acctKey, bucketID)
						continue
					}
					if h.push.SendQuotaAlert(push.QuotaAlertOptions{
						Alert: push.APSAlert{
							Title: ev.Title,
							Body:  ev.Body,
						},
						Loc:         ev.Loc,
						Level:       ev.Level,
						CollapseID:  ev.CollapseID,
						DeepLink:    ev.DeepLink,
						Kind:        ev.Kind,
						DedupKey:    ev.DedupKey,
						DedupWindow: quotaAlertsDedupWindow,
					}) {
						anyPushSucceeded = true
						sentToday++
						dispatch := state.QuotaAlertDispatch{
							DispatchKey: strings.TrimSpace(ev.DedupKey),
							AccountKey:  acctKey,
							HarnessID:   strings.ToLower(strings.TrimSpace(q.HarnessID)),
							BucketID:    bucketID,
							Kind:        ev.Kind,
							SentAt:      formatFixedUTCString(now),
						}
						if err := h.store.RecordQuotaAlertDispatch(dispatch); err != nil {
							log.Printf("[quota-alerts] persist dispatch failed acct=%s bucket=%s kind=%s: %v", acctKey, bucketID, ev.Kind, err)
						} else {
							h.publishMeshQuotaAlertDispatch(dispatch)
						}
					} else {
						if failedKinds == nil {
							failedKinds = make(map[string]bool, len(events))
						}
						failedKinds[ev.Kind] = true
					}
				}
				if len(failedKinds) > 0 {
					var (
						prevLevel          = quotaLevelOK
						prevWarnSentAt     string
						prevCriticalSentAt string
						prevResetSoonSent  string
						prevBurnFastSent   string
						prevResetSentCycle string
						prevResetSentAt    string
					)
					if prev != nil {
						if prev.LastLevel != "" {
							prevLevel = prev.LastLevel
						}
						prevWarnSentAt = prev.WarnSentAt
						prevCriticalSentAt = prev.CriticalSentAt
						prevResetSoonSent = prev.ResetSoonSentAt
						prevBurnFastSent = prev.BurnFastSentAt
						prevResetSentCycle = prev.ResetSentCycle
						prevResetSentAt = prev.ResetSentAt
					}
					if failedKinds["quota_warn"] {
						next.WarnSentAt = prevWarnSentAt
					}
					if failedKinds["quota_critical"] {
						next.CriticalSentAt = prevCriticalSentAt
					}
					if failedKinds["quota_reset_soon"] {
						next.ResetSoonSentAt = prevResetSoonSent
					}
					if failedKinds["quota_burn_fast"] {
						next.BurnFastSentAt = prevBurnFastSent
						if prev != nil && !anyPushSucceeded {
							next.LastObservedAt = prev.LastObservedAt
							next.LastRemainingPct = prev.LastRemainingPct
						}
					}
					if failedKinds["quota_reset"] {
						next.ResetSentCycle = prevResetSentCycle
						next.ResetSentAt = prevResetSentAt
						if prev != nil && !anyPushSucceeded {
							next.CycleKey = prev.CycleKey
							next.LastResetAt = prev.LastResetAt
							next.LastRemainingPct = prev.LastRemainingPct
							next.LastObservedAt = prev.LastObservedAt
							next.LastLevel = prevLevel
							next.WarnSentAt = prevWarnSentAt
							next.CriticalSentAt = prevCriticalSentAt
							next.ResetSoonSentAt = prevResetSoonSent
							next.BurnFastSentAt = prevBurnFastSent
						}
					}
				}
				if err := h.store.UpsertQuotaAlertState(next); err != nil {
					log.Printf("[quota-alerts] persist state failed acct=%s bucket=%s: %v", acctKey, bucketID, err)
					continue
				}
				idleFullCycleSlide := prev != nil &&
					len(events) == 0 &&
					prev.LastLevel == next.LastLevel &&
					prev.WarnSentAt == next.WarnSentAt &&
					prev.CriticalSentAt == next.CriticalSentAt &&
					prev.ResetSoonSentAt == next.ResetSoonSentAt &&
					prev.BurnFastSentAt == next.BurnFastSentAt &&
					prev.ResetSentAt == next.ResetSentAt &&
					prev.ResetSentCycle == next.ResetSentCycle &&
					prev.LastRemainingPct >= 100.0-quotaResetMinRecoveryPct &&
					next.LastRemainingPct >= 100.0-quotaResetMinRecoveryPct
				stateMeaningfullyChanged := !idleFullCycleSlide && (prev == nil ||
					prev.CycleKey != next.CycleKey ||
					prev.LastLevel != next.LastLevel ||
					prev.WarnSentAt != next.WarnSentAt ||
					prev.CriticalSentAt != next.CriticalSentAt ||
					prev.ResetSoonSentAt != next.ResetSoonSentAt ||
					prev.BurnFastSentAt != next.BurnFastSentAt ||
					prev.ResetSentAt != next.ResetSentAt ||
					prev.ResetSentCycle != next.ResetSentCycle ||
					anyPushSucceeded)
				if stateMeaningfullyChanged {
					h.publishMeshQuotaAlertState(next)
				}
			}
		}
	}
	h.SyncSystemAlerts()
}

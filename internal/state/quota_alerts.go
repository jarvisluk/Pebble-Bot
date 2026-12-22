package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const QuotaAlertsConfigMetaKey = "quota_alerts_config_v1"

// QuotaAlertsConfig holds V1 quota alert settings stored under meta[quota_alerts_config_v1].
type QuotaAlertsConfig struct {
	Enabled                bool              `json:"enabled"`
	WarnPercent            int               `json:"warnPercent"`
	CriticalPercent        int               `json:"criticalPercent"`
	HysteresisPercent      int               `json:"hysteresisPercent"`
	BurnFastPercentPerHour int               `json:"burnFastPercentPerHour"`
	DailyCap               int               `json:"dailyCap"`
	ResetNotify            bool              `json:"resetNotify"`
	ResetSoonMinutes       int               `json:"resetSoonMinutes"`
	ResetSoonOnlyWhenLow   bool              `json:"resetSoonOnlyWhenLow"`
	CriticalBypassDND      bool              `json:"criticalBypassDnd"`
	QuietHoursEnabled      bool              `json:"quietHoursEnabled"`
	QuietHoursStart        string            `json:"quietHoursStart"`
	QuietHoursEnd          string            `json:"quietHoursEnd"`
	AccountAliases         map[string]string `json:"accountAliases,omitempty"`
}

// DefaultQuotaAlertsConfig returns the recommended V1 defaults.
// Enabled is false so upgrades introduce zero unexpected notifications.
func DefaultQuotaAlertsConfig() QuotaAlertsConfig {
	return QuotaAlertsConfig{
		Enabled:                false,
		WarnPercent:            20,
		CriticalPercent:        5,
		HysteresisPercent:      5,
		BurnFastPercentPerHour: 30,
		DailyCap:               10,
		ResetNotify:            true,
		ResetSoonMinutes:       0,
		ResetSoonOnlyWhenLow:   true,
		CriticalBypassDND:      true,
		QuietHoursEnabled:      false,
		QuietHoursStart:        "23:00",
		QuietHoursEnd:          "08:00",
		AccountAliases:         map[string]string{},
	}
}

func isValidHHMM(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	hh, err1 := strconv.Atoi(s[:2])
	mm, err2 := strconv.Atoi(s[3:])
	return err1 == nil && err2 == nil && hh >= 0 && hh <= 23 && mm >= 0 && mm <= 59
}

// NormalizeAndValidateQuotaAlertsConfig validates and normalizes cfg in place.
func NormalizeAndValidateQuotaAlertsConfig(cfg *QuotaAlertsConfig) error {
	if cfg == nil {
		return errors.New("quota alerts config is required")
	}
	if cfg.WarnPercent < 1 || cfg.WarnPercent > 99 {
		return fmt.Errorf("warnPercent must be between 1 and 99 (got %d)", cfg.WarnPercent)
	}
	if cfg.CriticalPercent < 0 || cfg.CriticalPercent > 98 {
		return fmt.Errorf("criticalPercent must be between 0 and 98 (got %d)", cfg.CriticalPercent)
	}
	if cfg.CriticalPercent >= cfg.WarnPercent {
		return fmt.Errorf("criticalPercent (%d) must be less than warnPercent (%d)", cfg.CriticalPercent, cfg.WarnPercent)
	}
	if cfg.HysteresisPercent < 0 || cfg.HysteresisPercent > 20 {
		return fmt.Errorf("hysteresisPercent must be between 0 and 20 (got %d)", cfg.HysteresisPercent)
	}
	if cfg.BurnFastPercentPerHour < 0 || cfg.BurnFastPercentPerHour > 100 {
		return fmt.Errorf("burnFastPercentPerHour must be between 0 and 100 (got %d)", cfg.BurnFastPercentPerHour)
	}
	if cfg.DailyCap < 0 || cfg.DailyCap > 100 {
		return fmt.Errorf("dailyCap must be between 0 and 100 (got %d)", cfg.DailyCap)
	}
	switch cfg.ResetSoonMinutes {
	case 0, 15, 30, 60:
	default:
		return fmt.Errorf("resetSoonMinutes must be one of 0, 15, 30, 60 (got %d)", cfg.ResetSoonMinutes)
	}
	cfg.QuietHoursStart = strings.TrimSpace(cfg.QuietHoursStart)
	cfg.QuietHoursEnd = strings.TrimSpace(cfg.QuietHoursEnd)
	if cfg.QuietHoursStart == "" {
		cfg.QuietHoursStart = "23:00"
	}
	if cfg.QuietHoursEnd == "" {
		cfg.QuietHoursEnd = "08:00"
	}
	if !isValidHHMM(cfg.QuietHoursStart) || !isValidHHMM(cfg.QuietHoursEnd) {
		return errors.New("quietHoursStart and quietHoursEnd must use HH:MM format")
	}
	cleaned := make(map[string]string, len(cfg.AccountAliases))
	for k, v := range cfg.AccountAliases {
		ck := strings.TrimSpace(k)
		cv := strings.TrimSpace(v)
		if ck == "" || cv == "" {
			continue
		}
		if len(ck) > 128 || len([]rune(cv)) > 64 {
			return errors.New("accountAliases key/value exceeds maximum length")
		}
		cleaned[ck] = cv
	}
	cfg.AccountAliases = cleaned
	return nil
}

// GetQuotaAlertsConfig loads quota alert settings from meta, falling back to defaults.
func (s *Store) GetQuotaAlertsConfig() QuotaAlertsConfig {
	def := DefaultQuotaAlertsConfig()
	if s == nil {
		return def
	}
	raw := strings.TrimSpace(s.GetMeta(QuotaAlertsConfigMetaKey))
	if raw == "" {
		return def
	}
	cfg := def
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return def
	}
	if cfg.AccountAliases == nil {
		cfg.AccountAliases = map[string]string{}
	}
	if err := NormalizeAndValidateQuotaAlertsConfig(&cfg); err != nil {
		return def
	}
	return cfg
}

// SetQuotaAlertsConfig validates and persists quota alert settings in meta.
func (s *Store) SetQuotaAlertsConfig(cfg QuotaAlertsConfig) error {
	if s == nil {
		return errors.New("store is nil")
	}
	if err := NormalizeAndValidateQuotaAlertsConfig(&cfg); err != nil {
		return err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.SetMeta(QuotaAlertsConfigMetaKey, string(raw))
}

// QuotaAlertState maps to a row in quota_alert_state.
type QuotaAlertState struct {
	AccountKey         string
	HarnessID          string
	BucketID           string
	LastResetAt        string
	CycleKey           string
	LastLevel          string
	LastRemainingPct   float64
	WarnSentAt         string
	CriticalSentAt     string
	ResetSoonSentAt    string
	BurnFastSentAt     string
	ResetSentAt        string
	ResetSentCycle     string
	LastObservedAt     string
	LastSyntheticReset bool
	UpdatedAt          string
}

// GetQuotaAlertState returns the persisted alert state for (accountKey, bucketID), or nil if absent.
func (s *Store) GetQuotaAlertState(accountKey, bucketID string) (*QuotaAlertState, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	var st QuotaAlertState
	var synth int
	err := s.reader().QueryRow(`
		SELECT account_key, harness_id, bucket_id, last_reset_at, cycle_key,
		       last_level, last_remaining_pct, warn_sent_at, critical_sent_at,
		       reset_soon_sent_at, burn_fast_sent_at, reset_sent_at, reset_sent_cycle,
		       last_observed_at, last_synthetic_reset, updated_at
		FROM quota_alert_state
		WHERE account_key = ? AND bucket_id = ?
	`, accountKey, bucketID).Scan(
		&st.AccountKey, &st.HarnessID, &st.BucketID, &st.LastResetAt, &st.CycleKey,
		&st.LastLevel, &st.LastRemainingPct, &st.WarnSentAt, &st.CriticalSentAt,
		&st.ResetSoonSentAt, &st.BurnFastSentAt, &st.ResetSentAt, &st.ResetSentCycle,
		&st.LastObservedAt, &synth, &st.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st.LastSyntheticReset = synth != 0
	return &st, nil
}

// CountQuotaAlertsSentSince returns the total number of quota alert dispatches
// recorded at or after sinceUTC across all accounts and buckets.
func (s *Store) CountQuotaAlertsSentSince(sinceUTC string) (int, error) {
	if s == nil || s.db == nil || strings.TrimSpace(sinceUTC) == "" {
		return 0, nil
	}
	var count int
	err := s.reader().QueryRow(`
		SELECT COALESCE(SUM(
			(CASE WHEN warn_sent_at >= ? THEN 1 ELSE 0 END) +
			(CASE WHEN critical_sent_at >= ? THEN 1 ELSE 0 END) +
			(CASE WHEN reset_soon_sent_at >= ? THEN 1 ELSE 0 END) +
			(CASE WHEN burn_fast_sent_at >= ? THEN 1 ELSE 0 END) +
			(CASE WHEN reset_sent_at >= ? THEN 1 ELSE 0 END)
		), 0)
		FROM quota_alert_state
	`, sinceUTC, sinceUTC, sinceUTC, sinceUTC, sinceUTC).Scan(&count)
	return count, err
}

// UpsertQuotaAlertState inserts or replaces a row in quota_alert_state using fixed-width UTC timestamps.
func (s *Store) UpsertQuotaAlertState(st QuotaAlertState) error {
	if s == nil || s.db == nil {
		return errors.New("store is nil")
	}
	updatedAt := strings.TrimSpace(st.UpdatedAt)
	if updatedAt == "" || !isFixedWidthUTC(updatedAt) {
		updatedAt = formatFixedUTC(time.Now())
	}
	lastResetAt := strings.TrimSpace(st.LastResetAt)
	if lastResetAt != "" && !isFixedWidthUTC(lastResetAt) {
		if t, err := time.Parse(time.RFC3339Nano, lastResetAt); err == nil {
			lastResetAt = formatFixedUTC(t)
		}
	}
	synth := 0
	if st.LastSyntheticReset {
		synth = 1
	}
	_, err := s.db.Exec(`
		INSERT INTO quota_alert_state (
			account_key, harness_id, bucket_id, last_reset_at, cycle_key,
			last_level, last_remaining_pct, warn_sent_at, critical_sent_at,
			reset_soon_sent_at, burn_fast_sent_at, reset_sent_at, reset_sent_cycle,
			last_observed_at, last_synthetic_reset, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_key, bucket_id) DO UPDATE SET
			harness_id           = excluded.harness_id,
			last_reset_at        = excluded.last_reset_at,
			cycle_key            = excluded.cycle_key,
			last_level           = excluded.last_level,
			last_remaining_pct   = excluded.last_remaining_pct,
			warn_sent_at         = excluded.warn_sent_at,
			critical_sent_at     = excluded.critical_sent_at,
			reset_soon_sent_at   = excluded.reset_soon_sent_at,
			burn_fast_sent_at    = excluded.burn_fast_sent_at,
			reset_sent_at        = excluded.reset_sent_at,
			reset_sent_cycle     = excluded.reset_sent_cycle,
			last_observed_at     = excluded.last_observed_at,
			last_synthetic_reset = excluded.last_synthetic_reset,
			updated_at           = excluded.updated_at
	`,
		st.AccountKey, st.HarnessID, st.BucketID, lastResetAt, st.CycleKey,
		st.LastLevel, st.LastRemainingPct, st.WarnSentAt, st.CriticalSentAt,
		st.ResetSoonSentAt, st.BurnFastSentAt, st.ResetSentAt, st.ResetSentCycle,
		st.LastObservedAt, synth, updatedAt,
	)
	return err
}

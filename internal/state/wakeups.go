package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	WakeupTargetBot  = "bot"
	WakeupTargetTask = "task"

	WakeupWaitKindBot     = "bot"
	WakeupWaitKindSession = "session"
	WakeupWaitKindTask    = "task"

	WakeupWaitModeAll = "all"
	WakeupWaitModeAny = "any"

	WakeupStatusPending   = "pending"
	WakeupStatusFired     = "fired"
	WakeupStatusCancelled = "cancelled"
	WakeupStatusExpired   = "expired"
)

var ErrWakeupNotFound = errors.New("wakeup not found")

type WakeupWaitTarget struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Label   string `json:"label,omitempty"`
	BotID   string `json:"botId,omitempty"`
	Done    bool   `json:"done"`
	MinTurn int    `json:"minTurn,omitempty"`
}

type DeferredWakeup struct {
	ID              string             `json:"id"`
	TargetKind      string             `json:"targetKind"`
	TargetID        string             `json:"targetId"`
	WaitTargets     []WakeupWaitTarget `json:"waitTargets,omitempty"`
	WaitMode        string             `json:"waitMode"`
	FireAt          string             `json:"fireAt,omitempty"`
	TimeoutAt       string             `json:"timeoutAt,omitempty"`
	Prompt          string             `json:"prompt"`
	PassSummary     bool               `json:"passSummary"`
	Status          string             `json:"status"`
	TriggerReason   string             `json:"triggerReason,omitempty"`
	Hop             int                `json:"hop,omitempty"`
	CreatedByBotID  string             `json:"createdByBotId,omitempty"`
	CreatedByTaskID string             `json:"createdByTaskId,omitempty"`
	CreatedAt       string             `json:"createdAt"`
	UpdatedAt       string             `json:"updatedAt"`
}

type WakeupListFilter struct {
	TargetKind string
	TargetID   string
	Status     string
	Limit      int
}

const deferredWakeupSelectCols = `
	id, target_kind, target_id, wait_targets_json, wait_mode,
	fire_at, timeout_at, prompt, pass_summary, status, trigger_reason,
	hop, created_by_bot_id, created_by_task_id, created_at, updated_at
`

func encodeWakeupWaitTargetsJSON(targets []WakeupWaitTarget) string {
	if len(targets) == 0 {
		return "[]"
	}
	b, err := json.Marshal(targets)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func decodeWakeupWaitTargetsJSON(raw string) []WakeupWaitTarget {
	if raw == "" || raw == "[]" || raw == "null" {
		return nil
	}
	var out []WakeupWaitTarget
	if json.Unmarshal([]byte(raw), &out) != nil || len(out) == 0 {
		return nil
	}
	return out
}

func scanDeferredWakeupRow(r rowScanner) (DeferredWakeup, error) {
	var w DeferredWakeup
	var waitJSON string
	var passSummary int
	err := r.Scan(
		&w.ID, &w.TargetKind, &w.TargetID, &waitJSON, &w.WaitMode,
		&w.FireAt, &w.TimeoutAt, &w.Prompt, &passSummary, &w.Status, &w.TriggerReason,
		&w.Hop, &w.CreatedByBotID, &w.CreatedByTaskID, &w.CreatedAt, &w.UpdatedAt,
	)
	if err != nil {
		return DeferredWakeup{}, err
	}
	w.WaitTargets = decodeWakeupWaitTargetsJSON(waitJSON)
	w.PassSummary = passSummary != 0
	return w, nil
}

func (s *Store) CreateDeferredWakeup(w DeferredWakeup) (DeferredWakeup, error) {
	if s == nil || s.db == nil {
		return DeferredWakeup{}, errors.New("state store unavailable")
	}
	now := formatFixedUTC(time.Now().UTC())
	if strings.TrimSpace(w.ID) == "" {
		w.ID = "wkp_" + randomIDSuffix(8)
	}
	w.TargetKind = strings.ToLower(strings.TrimSpace(w.TargetKind))
	w.TargetID = strings.TrimSpace(w.TargetID)
	w.WaitMode = strings.ToLower(strings.TrimSpace(w.WaitMode))
	if w.WaitMode == "" {
		w.WaitMode = WakeupWaitModeAll
	}
	w.Status = strings.ToLower(strings.TrimSpace(w.Status))
	if w.Status == "" {
		w.Status = WakeupStatusPending
	}
	w.FireAt = NormalizeTimestampUTC(strings.TrimSpace(w.FireAt))
	w.TimeoutAt = NormalizeTimestampUTC(strings.TrimSpace(w.TimeoutAt))
	if strings.TrimSpace(w.CreatedAt) == "" {
		w.CreatedAt = now
	} else {
		w.CreatedAt = NormalizeTimestampUTC(w.CreatedAt)
	}
	if strings.TrimSpace(w.UpdatedAt) == "" {
		w.UpdatedAt = w.CreatedAt
	} else {
		w.UpdatedAt = NormalizeTimestampUTC(w.UpdatedAt)
	}
	passInt := 0
	if w.PassSummary {
		passInt = 1
	}
	_, err := s.db.Exec(`
		INSERT INTO deferred_wakeups (
			id, target_kind, target_id, wait_targets_json, wait_mode,
			fire_at, timeout_at, prompt, pass_summary, status, trigger_reason,
			hop, created_by_bot_id, created_by_task_id, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		w.ID, w.TargetKind, w.TargetID, encodeWakeupWaitTargetsJSON(w.WaitTargets), w.WaitMode,
		w.FireAt, w.TimeoutAt, w.Prompt, passInt, w.Status, w.TriggerReason,
		w.Hop, w.CreatedByBotID, w.CreatedByTaskID, w.CreatedAt, w.UpdatedAt,
	)
	if err != nil {
		return DeferredWakeup{}, err
	}
	return w, nil
}

func (s *Store) GetDeferredWakeup(id string) (DeferredWakeup, bool, error) {
	if s == nil || s.db == nil {
		return DeferredWakeup{}, false, errors.New("state store unavailable")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return DeferredWakeup{}, false, nil
	}
	row := s.reader().QueryRow(`SELECT `+deferredWakeupSelectCols+` FROM deferred_wakeups WHERE id = ?`, id)
	w, err := scanDeferredWakeupRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return DeferredWakeup{}, false, nil
	}
	if err != nil {
		return DeferredWakeup{}, false, err
	}
	return w, true, nil
}

func (s *Store) ListDeferredWakeups(filter WakeupListFilter) ([]DeferredWakeup, error) {
	if s == nil || s.db == nil {
		return []DeferredWakeup{}, nil
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	where := []string{"1=1"}
	var args []any
	if tk := strings.ToLower(strings.TrimSpace(filter.TargetKind)); tk != "" {
		where = append(where, "target_kind = ?")
		args = append(args, tk)
	}
	if tid := strings.TrimSpace(filter.TargetID); tid != "" {
		where = append(where, "target_id = ?")
		args = append(args, tid)
	}
	if st := strings.ToLower(strings.TrimSpace(filter.Status)); st != "" {
		where = append(where, "status = ?")
		args = append(args, st)
	}
	args = append(args, limit)
	rows, err := s.reader().Query(`
		SELECT `+deferredWakeupSelectCols+`
		FROM deferred_wakeups
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY created_at ASC, id ASC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	out, err := scanAllRows(rows, scanDeferredWakeupRow, min(limit, 32))
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []DeferredWakeup{}
	}
	return out, nil
}

func (s *Store) UpdateDeferredWakeup(w DeferredWakeup) error {
	if s == nil || s.db == nil {
		return errors.New("state store unavailable")
	}
	id := strings.TrimSpace(w.ID)
	if id == "" {
		return ErrWakeupNotFound
	}
	now := formatFixedUTC(time.Now().UTC())
	w.UpdatedAt = now
	w.FireAt = NormalizeTimestampUTC(strings.TrimSpace(w.FireAt))
	w.TimeoutAt = NormalizeTimestampUTC(strings.TrimSpace(w.TimeoutAt))
	passInt := 0
	if w.PassSummary {
		passInt = 1
	}
	res, err := s.db.Exec(`
		UPDATE deferred_wakeups
		SET wait_targets_json = ?, wait_mode = ?, fire_at = ?, timeout_at = ?,
		    prompt = ?, pass_summary = ?, status = ?, trigger_reason = ?, updated_at = ?
		WHERE id = ?
	`,
		encodeWakeupWaitTargetsJSON(w.WaitTargets), w.WaitMode, w.FireAt, w.TimeoutAt,
		w.Prompt, passInt, w.Status, w.TriggerReason, w.UpdatedAt, id,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrWakeupNotFound
	}
	return nil
}

func (s *Store) CancelDeferredWakeup(id string) (DeferredWakeup, bool, error) {
	if s == nil || s.db == nil {
		return DeferredWakeup{}, false, errors.New("state store unavailable")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return DeferredWakeup{}, false, ErrWakeupNotFound
	}
	now := formatFixedUTC(time.Now().UTC())
	res, err := s.db.Exec(`
		UPDATE deferred_wakeups
		SET status = ?, trigger_reason = ?, updated_at = ?
		WHERE id = ? AND status = ?
	`, WakeupStatusCancelled, "cancelled", now, id, WakeupStatusPending)
	if err != nil {
		return DeferredWakeup{}, false, err
	}
	n, _ := res.RowsAffected()
	cur, ok, gErr := s.GetDeferredWakeup(id)
	if gErr != nil {
		return DeferredWakeup{}, false, gErr
	}
	if !ok {
		return DeferredWakeup{}, false, ErrWakeupNotFound
	}
	return cur, n > 0, nil
}

func (s *Store) MarkWakeupFired(id, status, triggerReason string) (DeferredWakeup, bool, error) {
	if s == nil || s.db == nil {
		return DeferredWakeup{}, false, errors.New("state store unavailable")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return DeferredWakeup{}, false, ErrWakeupNotFound
	}
	st := strings.ToLower(strings.TrimSpace(status))
	if st == "" {
		st = WakeupStatusFired
	}
	now := formatFixedUTC(time.Now().UTC())
	res, err := s.db.Exec(`
		UPDATE deferred_wakeups
		SET status = ?, trigger_reason = ?, updated_at = ?
		WHERE id = ? AND status = ?
	`, st, strings.TrimSpace(triggerReason), now, id, WakeupStatusPending)
	if err != nil {
		return DeferredWakeup{}, false, err
	}
	n, _ := res.RowsAffected()
	cur, ok, gErr := s.GetDeferredWakeup(id)
	if gErr != nil {
		return DeferredWakeup{}, false, gErr
	}
	if !ok {
		return DeferredWakeup{}, false, ErrWakeupNotFound
	}
	return cur, n > 0, nil
}

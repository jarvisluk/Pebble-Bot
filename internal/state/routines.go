package state

import (
	"fmt"
	"strings"
	"time"
)

const routineRunSelectCols = `
  id, bot_id, routine_id, routine_name, trigger, status, delivery, model,
  output, error, duration_ms, cost_usd, input_tokens, output_tokens,
  started_at, finished_at, injected_at, slot_key
`

func scanRoutineRunRow(scanner interface{ Scan(...any) error }) (RoutineRun, error) {
	var r RoutineRun
	err := scanner.Scan(
		&r.ID,
		&r.BotID,
		&r.RoutineID,
		&r.RoutineName,
		&r.Trigger,
		&r.Status,
		&r.Delivery,
		&r.Model,
		&r.Output,
		&r.Error,
		&r.DurationMs,
		&r.CostUSD,
		&r.InputTokens,
		&r.OutputTokens,
		&r.StartedAt,
		&r.FinishedAt,
		&r.InjectedAt,
		&r.SlotKey,
	)
	return r, err
}

func (s *Store) RecordRoutineRun(run RoutineRun) (RoutineRun, error) {
	if run.ID == "" {
		run.ID = fmt.Sprintf("run_%d_%d_%s", time.Now().UTC().UnixMilli(), s.seq.Add(1), randomIDSuffix(4))
	}
	now := formatFixedUTC(time.Now())
	if run.StartedAt == "" {
		run.StartedAt = now
	} else {
		run.StartedAt = NormalizeTimestampUTC(run.StartedAt)
	}
	if run.FinishedAt == "" {
		run.FinishedAt = now
	} else {
		run.FinishedAt = NormalizeTimestampUTC(run.FinishedAt)
	}
	if run.Trigger == "" {
		run.Trigger = "schedule"
	}
	if run.Status == "" {
		run.Status = "ok"
	}
	if run.Delivery == "" {
		run.Delivery = "receipt"
	}
	run.CostUSD = roundCost(run.CostUSD)

	if _, err := s.db.Exec(`
		INSERT INTO routine_runs(`+routineRunSelectCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, run.ID, run.BotID, run.RoutineID, run.RoutineName, run.Trigger, run.Status, run.Delivery, run.Model,
		run.Output, run.Error, run.DurationMs, run.CostUSD, run.InputTokens, run.OutputTokens,
		run.StartedAt, run.FinishedAt, run.InjectedAt, run.SlotKey); err != nil {
		return run, err
	}
	return run, nil
}

func (s *Store) ListRoutineRuns(botID, routineID string, limit int) ([]RoutineRun, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	where := []string{"bot_id = ?"}
	args := []any{botID}
	if strings.TrimSpace(routineID) != "" {
		where = append(where, "routine_id = ?")
		args = append(args, strings.TrimSpace(routineID))
	}
	args = append(args, limit)
	rows, err := s.reader().Query(`
		SELECT `+routineRunSelectCols+`
		FROM routine_runs
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY started_at DESC, rowid DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []RoutineRun{}
	for rows.Next() {
		r, err := scanRoutineRunRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) LatestRoutineRun(botID, routineID string) (RoutineRun, bool) {
	row := s.reader().QueryRow(`
		SELECT `+routineRunSelectCols+`
		FROM routine_runs
		WHERE bot_id = ? AND routine_id = ?
		ORDER BY started_at DESC, rowid DESC
		LIMIT 1
	`, botID, routineID)
	r, err := scanRoutineRunRow(row)
	if err != nil {
		return RoutineRun{}, false
	}
	return r, true
}

func (s *Store) HasDailyRunOnDate(botID, routineID, localDate string) bool {
	return s.HasDailyRunOnDateInLocation(botID, routineID, localDate, time.Local)
}

// HasDailyRunOnDateInLocation reports whether a scheduled daily run already exists
// for (botID, routineID) on localDate as interpreted in loc.
func (s *Store) HasDailyRunOnDateInLocation(botID, routineID, localDate string, loc *time.Location) bool {
	if loc == nil {
		loc = time.Local
	}
	rows, err := s.reader().Query(`
		SELECT started_at
		FROM routine_runs
		WHERE bot_id = ? AND routine_id = ? AND trigger = 'schedule'
		  AND status != 'cancelled'
		  AND slot_key NOT LIKE '%:interval:%'
		  AND slot_key NOT LIKE '%:cron:%'
		  AND slot_key NOT LIKE '%:once:%'
		ORDER BY started_at DESC, rowid DESC
		LIMIT 20
	`, botID, routineID)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var startedAt string
		if err := rows.Scan(&startedAt); err != nil {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, startedAt); err == nil {
			if t.In(loc).Format("2006-01-02") == localDate {
				return true
			}
		} else if t, err := time.Parse(time.RFC3339, startedAt); err == nil {
			if t.In(loc).Format("2006-01-02") == localDate {
				return true
			}
		}
	}
	return false
}

// HasCompletedRoutineSlotKey reports whether a routine run with slotKey already finished
// cleanly with status "ok" or "silent".
func (s *Store) HasCompletedRoutineSlotKey(slotKey string) bool {
	if s == nil || s.reader() == nil || strings.TrimSpace(slotKey) == "" {
		return false
	}
	var dummy int
	err := s.reader().QueryRow(`
		SELECT 1
		FROM routine_runs
		WHERE slot_key = ? AND status IN ('ok', 'silent')
		LIMIT 1
	`, strings.TrimSpace(slotKey)).Scan(&dummy)
	return err == nil
}

// RoutineWatchState stores the last zero-token shell watch probe state for a routine.
type RoutineWatchState struct {
	BotID           string `json:"botId"`
	RoutineID       string `json:"routineId"`
	LastHash        string `json:"lastHash"`
	LastExitCode    int    `json:"lastExitCode"`
	LastCheckedAt   string `json:"lastCheckedAt,omitempty"`
	LastTriggeredAt string `json:"lastTriggeredAt,omitempty"`
}

func (s *Store) GetRoutineWatchState(botID, routineID string) (RoutineWatchState, bool) {
	if s == nil || s.reader() == nil {
		return RoutineWatchState{}, false
	}
	var st RoutineWatchState
	err := s.reader().QueryRow(`
		SELECT bot_id, routine_id, last_hash, last_exit_code, last_checked_at, last_triggered_at
		FROM routine_watch_state
		WHERE bot_id = ? AND routine_id = ?
	`, strings.TrimSpace(botID), strings.TrimSpace(routineID)).Scan(
		&st.BotID,
		&st.RoutineID,
		&st.LastHash,
		&st.LastExitCode,
		&st.LastCheckedAt,
		&st.LastTriggeredAt,
	)
	if err != nil {
		return RoutineWatchState{}, false
	}
	return st, true
}

func (s *Store) UpsertRoutineWatchState(st RoutineWatchState) error {
	if s == nil || s.db == nil {
		return nil
	}
	botID := strings.TrimSpace(st.BotID)
	routineID := strings.TrimSpace(st.RoutineID)
	if botID == "" || routineID == "" {
		return fmt.Errorf("bot_id and routine_id are required")
	}
	checkedAt := NormalizeTimestampUTC(st.LastCheckedAt)
	triggeredAt := NormalizeTimestampUTC(st.LastTriggeredAt)
	_, err := s.db.Exec(`
		INSERT INTO routine_watch_state(bot_id, routine_id, last_hash, last_exit_code, last_checked_at, last_triggered_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(bot_id, routine_id) DO UPDATE SET
			last_hash = excluded.last_hash,
			last_exit_code = excluded.last_exit_code,
			last_checked_at = excluded.last_checked_at,
			last_triggered_at = excluded.last_triggered_at
	`, botID, routineID, st.LastHash, st.LastExitCode, checkedAt, triggeredAt)
	return err
}

func (s *Store) DeleteRoutineWatchState(botID, routineID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.Exec(`
		DELETE FROM routine_watch_state
		WHERE bot_id = ? AND routine_id = ?
	`, strings.TrimSpace(botID), strings.TrimSpace(routineID))
	return err
}

func (s *Store) ListPendingReceipts(botID string, limit int) ([]RoutineRun, error) {
	if limit <= 0 {
		limit = 5
	}
	rows, err := s.reader().Query(`
		SELECT `+routineRunSelectCols+`
		FROM (
			SELECT `+routineRunSelectCols+`, rowid AS _rid
			FROM routine_runs
			WHERE bot_id = ? AND delivery = 'receipt' AND status = 'ok' AND output != '' AND injected_at = ''
			ORDER BY _rid DESC
			LIMIT ?
		) sub
		ORDER BY _rid ASC
	`, botID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []RoutineRun{}
	for rows.Next() {
		r, err := scanRoutineRunRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) MarkReceiptsInjected(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	placeholders := make([]string, len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, now)
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	inClause := strings.Join(placeholders, ",")
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE routine_runs SET injected_at = ? WHERE injected_at = '' AND id IN (`+inClause+`)`, args...); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE bot_tasks SET injected_at = ? WHERE injected_at = '' AND id IN (`+inClause+`)`, args...); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DismissPendingReceipts(botID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`
		UPDATE routine_runs
		SET injected_at = 'dismissed'
		WHERE bot_id = ? AND delivery = 'receipt' AND status = 'ok' AND injected_at = ''
	`, botID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		UPDATE bot_tasks
		SET injected_at = 'dismissed'
		WHERE bot_id = ? AND delivery = 'receipt' AND status = 'completed' AND injected_at = ''
	`, botID); err != nil {
		return err
	}
	return tx.Commit()
}

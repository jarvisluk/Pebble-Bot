package state

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const routineRunSelectCols = `
  id, bot_id, routine_id, routine_name, trigger, status, delivery, harness, model,
  model_fallback_json, output, error, duration_ms, cost_usd, input_tokens, output_tokens,
  started_at, finished_at, injected_at, slot_key
`

func scanRoutineRunRow(scanner rowScanner) (RoutineRun, error) {
	var r RoutineRun
	var modelFallbackJSON string
	err := scanner.Scan(&r.ID, &r.BotID, &r.RoutineID, &r.RoutineName, &r.Trigger, &r.Status, &r.Delivery, &r.Harness, &r.Model, &modelFallbackJSON, &r.Output, &r.Error, &r.DurationMs, &r.CostUSD, &r.InputTokens, &r.OutputTokens, &r.StartedAt, &r.FinishedAt, &r.InjectedAt, &r.SlotKey)
	if err != nil {
		return RoutineRun{}, err
	}
	r.ModelFallback = decodeModelFallbackJSON(modelFallbackJSON)
	return r, nil
}
func (s *Store) RecordRoutineRun(run RoutineRun) (RoutineRun, error) {
	if run.ID == "" {
		run.ID = formatTimedSeqID("run_", s.seq.Add(1))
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
	run.Trigger = cmp.Or(run.Trigger, "schedule")
	run.Status = cmp.Or(run.Status, "ok")
	run.Delivery = cmp.Or(run.Delivery, "receipt")
	run.CostUSD = roundCost(run.CostUSD)
	modelFallbackJSON := encodeModelFallbackJSON(run.ModelFallback)
	var err error
	if st := s.getLazyStmt(lazyStmtRecordRoutineRun); st != nil {
		_, err = st.Exec(
			run.ID, run.BotID, run.RoutineID, run.RoutineName, run.Trigger, run.Status, run.Delivery, run.Harness, run.Model, modelFallbackJSON, run.Output, run.Error, run.DurationMs, run.CostUSD, run.InputTokens, run.OutputTokens, run.StartedAt, run.FinishedAt, run.InjectedAt, run.SlotKey,
		)
	} else {
		_, err = s.db.Exec(
			`
			INSERT INTO routine_runs(`+routineRunSelectCols+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			run.ID, run.BotID, run.RoutineID, run.RoutineName, run.Trigger, run.Status, run.Delivery, run.Harness, run.Model, modelFallbackJSON, run.Output, run.Error, run.DurationMs, run.CostUSD, run.InputTokens, run.OutputTokens, run.StartedAt, run.FinishedAt, run.InjectedAt, run.SlotKey,
		)
	}
	if err != nil {
		return run, err
	}
	s.routineErrCache.bump()
	s.latestRoutineRunCache.bump()
	s.routineSlotDoneCache.bump()
	return run, nil
}
func (s *Store) ListRoutineRuns(botID, routineID string, limit int) ([]RoutineRun, error) {
	zzSet(limit <= 0, &limit, 20)
	limit = min(limit, 200)
	where, args := []string{"bot_id = ?"}, []any{botID}
	if strings.TrimSpace(routineID) != "" {
		where, args = append(where, "routine_id = ?"), append(args, strings.TrimSpace(routineID))
	}
	args = append(args, limit)
	rows, err := s.reader().Query(
		`
		SELECT `+routineRunSelectCols+`
		FROM routine_runs
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY started_at DESC, rowid DESC
		LIMIT ?
	`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	return scanAllRows(rows, scanRoutineRunRow, 8)
}
func (s *Store) GetRoutineRun(id string) (RoutineRun, bool, error) {
	if id = strings.TrimSpace(id); id == "" || s == nil || s.reader() == nil {
		return RoutineRun{}, false, nil
	}
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtGetRoutineRun); st != nil {
		row = st.QueryRow(id)
	} else {
		row = s.reader().QueryRow(
			`
			SELECT `+routineRunSelectCols+`
			FROM routine_runs
			WHERE id = ?
		`,
			id,
		)
	}
	r, err := scanRoutineRunRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return RoutineRun{}, false, nil
		}
		return RoutineRun{}, false, err
	}
	return r, true, nil
}
func (s *Store) LatestRoutineRun(botID, routineID string) (RoutineRun, bool) {
	if s == nil || s.reader() == nil {
		return RoutineRun{}, false
	}
	key := routinePairKey{botID: botID, routineID: routineID}
	if cached, ver, hit := s.latestRoutineRunCache.get(key); hit {
		return cached.val, cached.ok
	} else {
		var row *sql.Row
		if st := s.getLazyStmt(lazyStmtLatestRoutineRun); st != nil {
			row = st.QueryRow(botID, routineID)
		} else {
			row = s.reader().QueryRow(
				`
				SELECT `+routineRunSelectCols+`
				FROM routine_runs
				WHERE bot_id = ? AND routine_id = ?
				ORDER BY started_at DESC, rowid DESC
				LIMIT 1
			`,
				botID, routineID,
			)
		}
		r, err := scanRoutineRunRow(row)
		if err != nil {
			s.latestRoutineRunCache.put(key, ver, optVal[RoutineRun]{}, 256)
			return RoutineRun{}, false
		}
		s.latestRoutineRunCache.put(key, ver, optVal[RoutineRun]{val: r, ok: true}, 256)
		return r, true
	}
}
func normalizeUniqueBotIDs(botIDs []string) ([]string, []string, []any) {
	seen := make(map[string]struct{}, len(botIDs))
	uniq := make([]string, 0, len(botIDs))
	for _, id := range botIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		uniq = append(uniq, id)
	}
	if len(uniq) == 0 {
		return nil, nil, nil
	}
	placeholders := make([]string, len(uniq))
	args := make([]any, len(uniq))
	for i, id := range uniq {
		placeholders[i] = "?"
		args[i] = id
	}
	return uniq, placeholders, args
}
func (s *Store) LatestRoutineRunsBatch(botIDs []string) map[string]map[string]RoutineRun {
	out := make(map[string]map[string]RoutineRun)
	if s == nil || s.reader() == nil {
		return out
	}
	_, placeholders, args := normalizeUniqueBotIDs(botIDs)
	if len(placeholders) == 0 {
		return out
	}
	rows, err := s.reader().Query(
		`
		SELECT `+routineRunSelectCols+`
		FROM (
			SELECT (
				SELECT r2.rowid
				FROM routine_runs r2
				WHERE r2.bot_id = d.bot_id AND r2.routine_id = d.routine_id
				ORDER BY r2.started_at DESC, r2.rowid DESC
				LIMIT 1
			) AS latest_rowid
			FROM (
				SELECT DISTINCT bot_id, routine_id
				FROM routine_runs
				WHERE bot_id IN (`+strings.Join(placeholders, ",")+`)
			) d
		) x
		JOIN routine_runs ON routine_runs.rowid = x.latest_rowid
	`,
		args...,
	)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		r, scanErr := scanRoutineRunRow(rows)
		if scanErr != nil {
			continue
		}
		byRoutine := out[r.BotID]
		if byRoutine == nil {
			byRoutine = make(map[string]RoutineRun)
			out[r.BotID] = byRoutine
		}
		byRoutine[r.RoutineID] = r
	}
	return out
}
func (s *Store) CountRoutineErrors(botID string, routineIDs, watchRoutineIDs []string) int {
	if s == nil || s.reader() == nil || len(routineIDs) == 0 {
		return 0
	}
	if botID = strings.TrimSpace(botID); botID == "" {
		return 0
	}
	cacheKey := routineErrCacheKey(botID, routineIDs, watchRoutineIDs)
	cached, cacheVer, hit := s.routineErrCache.get(cacheKey)
	if hit {
		return cached
	}
	uniqRoutines, seen := make([]string, 0, len(routineIDs)), make(map[string]struct{}, len(routineIDs))
	for _, id := range routineIDs {
		if id = strings.TrimSpace(id); id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id], uniqRoutines = struct{}{}, append(uniqRoutines, id)
	}
	if len(uniqRoutines) == 0 {
		s.routineErrCache.put(cacheKey, cacheVer, 0, 128)
		return 0
	}
	failed := make(map[string]struct{}, len(uniqRoutines))
	valueTerms := make([]string, len(uniqRoutines))
	queryArgs := make([]any, 0, len(uniqRoutines)+1)
	for i, id := range uniqRoutines {
		valueTerms[i] = "(?)"
		queryArgs = append(queryArgs, id)
	}
	queryArgs = append(queryArgs, botID)
	acks, _ := s.ListRoutineErrorAcks(botID)
	if rows, err := s.reader().Query(
		`
		WITH target(rid) AS (VALUES `+strings.Join(valueTerms, ",")+`)
		SELECT r.routine_id, r.id, r.status
		FROM target
		JOIN routine_runs r
		  ON r.rowid = (
			SELECT r2.rowid
			FROM routine_runs r2
			WHERE r2.bot_id = ? AND r2.routine_id = target.rid
			ORDER BY r2.started_at DESC, r2.rowid DESC
			LIMIT 1
		  )
		WHERE r.status = 'error'
	`,
		queryArgs...,
	); err == nil {
		for rows.Next() {
			var rid, runID, status string
			if scanErr := rows.Scan(&rid, &runID, &status); scanErr == nil && status == "error" {
				if ack, ok := acks[rid]; ok && ack.AckedRunID != "" && ack.AckedRunID == runID {
					continue
				}
				failed[rid] = struct{}{}
			}
		}
		_ = rows.Close()
	}
	if len(watchRoutineIDs) > 0 {
		pendingWatch, watchSeen := make([]string, 0, len(watchRoutineIDs)), make(map[string]struct{}, len(watchRoutineIDs))
		for _, id := range watchRoutineIDs {
			if id = strings.TrimSpace(id); id == "" {
				continue
			}
			if _, ok := failed[id]; ok {
				continue
			}
			if _, dup := watchSeen[id]; dup {
				continue
			}
			watchSeen[id], pendingWatch = struct{}{}, append(pendingWatch, id)
		}
		if len(pendingWatch) > 0 {
			wPlaceholders, wArgs := make([]string, len(pendingWatch)), make([]any, 0, len(pendingWatch)+1)
			wArgs = append(wArgs, botID)
			for i, id := range pendingWatch {
				wPlaceholders[i], wArgs = "?", append(wArgs, id)
			}
			if wRows, wErr := s.reader().Query(
				`
				SELECT w.routine_id, w.last_checked_at
				FROM routine_watch_state w
				WHERE w.bot_id = ? AND w.last_exit_code != 0 AND w.routine_id IN (`+strings.Join(wPlaceholders, ",")+`)
				  AND NOT (
					w.last_checked_at != '' AND EXISTS (
						SELECT 1
						FROM routine_runs r
						WHERE r.bot_id = w.bot_id AND r.routine_id = w.routine_id
						  AND r.status IN ('ok', 'silent')
						  AND (
							(r.finished_at != '' AND r.finished_at > w.last_checked_at)
							OR (r.started_at != '' AND r.started_at > w.last_checked_at)
						  )
					)
				  )
			`,
				wArgs...,
			); wErr == nil {
				for wRows.Next() {
					var rid, checkedAt string
					if scanErr := wRows.Scan(&rid, &checkedAt); scanErr == nil && rid != "" {
						if ack, ok := acks[rid]; ok && IsWatchErrorAcked(ack, checkedAt) {
							continue
						}
						failed[rid] = struct{}{}
					}
				}
				_ = wRows.Close()
			}
		}
	}
	s.routineErrCache.put(cacheKey, cacheVer, len(failed), 128)
	return len(failed)
}

type RoutineErrorAck struct {
	BotID        string `json:"botId"`
	RoutineID    string `json:"routineId"`
	AckedRunID   string `json:"ackedRunId,omitempty"`
	AckedWatchAt string `json:"ackedWatchAt,omitempty"`
	AckedAt      string `json:"ackedAt,omitempty"`
	OriginHost   string `json:"originHost,omitempty"`
}

func IsWatchErrorAcked(ack RoutineErrorAck, lastCheckedAt string) bool {
	ackedAt := strings.TrimSpace(ack.AckedWatchAt)
	if ackedAt == "" {
		return false
	}
	checked := strings.TrimSpace(lastCheckedAt)
	if checked == "" {
		return true
	}
	return NormalizeTimestampUTC(ackedAt) >= NormalizeTimestampUTC(checked)
}

// IsWatchErrorSupersededByRun reports whether a failed watch snapshot has been
// superseded by a strictly newer healthy routine run ("ok" or "silent"),
// preventing stale watch errors from reviving ghost red dots after reconnect.
func IsWatchErrorSupersededByRun(ws *RoutineWatchState, run *RoutineRun) bool {
	if ws == nil || run == nil || ws.LastExitCode == 0 {
		return false
	}
	checked := strings.TrimSpace(ws.LastCheckedAt)
	if checked == "" {
		return false
	}
	if run.Status != "ok" && run.Status != "silent" {
		return false
	}
	normChecked := NormalizeTimestampUTC(checked)
	if fin := strings.TrimSpace(run.FinishedAt); fin != "" && NormalizeTimestampUTC(fin) > normChecked {
		return true
	}
	if st := strings.TrimSpace(run.StartedAt); st != "" && NormalizeTimestampUTC(st) > normChecked {
		return true
	}
	return false
}
func (s *Store) loadRoutineErrorAckMap(botID string) (map[string]RoutineErrorAck, error) {
	if cached, ver, hit := s.routineAckMapCache.get(botID); hit {
		return cached, nil
	} else {
		rows, err := s.reader().Query(
			`
			SELECT bot_id, routine_id, acked_run_id, acked_watch_at, acked_at, origin_host
			FROM routine_error_acks
			WHERE bot_id = ?
		`,
			botID,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := make(map[string]RoutineErrorAck)
		for rows.Next() {
			var ack RoutineErrorAck
			if err := rows.Scan(&ack.BotID, &ack.RoutineID, &ack.AckedRunID, &ack.AckedWatchAt, &ack.AckedAt, &ack.OriginHost); err != nil {
				return nil, err
			}
			out[ack.RoutineID] = ack
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		s.routineAckMapCache.put(botID, ver, out, 128)
		return out, nil
	}
}
func (s *Store) GetRoutineErrorAck(botID, routineID string) (RoutineErrorAck, bool) {
	if s == nil || s.reader() == nil {
		return RoutineErrorAck{}, false
	}
	bid, rid := strings.TrimSpace(botID), strings.TrimSpace(routineID)
	if bid == "" || rid == "" {
		return RoutineErrorAck{}, false
	}
	acks, err := s.loadRoutineErrorAckMap(bid)
	if err != nil {
		return RoutineErrorAck{}, false
	}
	ack, ok := acks[rid]
	return ack, ok
}
func (s *Store) RoutineErrorAcksBatch(botIDs []string) map[string]map[string]RoutineErrorAck {
	out := make(map[string]map[string]RoutineErrorAck)
	if s == nil || s.reader() == nil {
		return out
	}
	_, placeholders, args := normalizeUniqueBotIDs(botIDs)
	if len(placeholders) == 0 {
		return out
	}
	rows, err := s.reader().Query(
		`
		SELECT bot_id, routine_id, acked_run_id, acked_watch_at, acked_at, origin_host
		FROM routine_error_acks
		WHERE bot_id IN (`+strings.Join(placeholders, ",")+`)
	`,
		args...,
	)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var ack RoutineErrorAck
		if scanErr := rows.Scan(&ack.BotID, &ack.RoutineID, &ack.AckedRunID, &ack.AckedWatchAt, &ack.AckedAt, &ack.OriginHost); scanErr != nil {
			continue
		}
		byRoutine := out[ack.BotID]
		if byRoutine == nil {
			byRoutine = make(map[string]RoutineErrorAck)
			out[ack.BotID] = byRoutine
		}
		byRoutine[ack.RoutineID] = ack
	}
	return out
}
func (s *Store) ListRoutineErrorAcks(botID string) (map[string]RoutineErrorAck, error) {
	if s == nil || s.reader() == nil {
		return make(map[string]RoutineErrorAck), nil
	}
	if botID = strings.TrimSpace(botID); botID == "" {
		return make(map[string]RoutineErrorAck), nil
	}
	acks, err := s.loadRoutineErrorAckMap(botID)
	if err != nil {
		return make(map[string]RoutineErrorAck), err
	}
	return cloneRoutineAckMap(acks), nil
}
func (s *Store) AckRoutineError(botID, routineID, ackedRunID, ackedWatchAt string) (RoutineErrorAck, error) {
	botID, routineID = strings.TrimSpace(botID), strings.TrimSpace(routineID)
	if botID == "" || routineID == "" {
		return RoutineErrorAck{}, fmt.Errorf("bot_id and routine_id are required")
	}
	ack := RoutineErrorAck{BotID: botID, RoutineID: routineID, AckedRunID: strings.TrimSpace(ackedRunID), AckedWatchAt: NormalizeTimestampUTC(ackedWatchAt), AckedAt: formatFixedUTC(time.Now()), OriginHost: s.GetOrCreateHostID("")}
	if s == nil || s.db == nil {
		return ack, nil
	}
	_, err := s.db.Exec(
		`
		INSERT INTO routine_error_acks(bot_id, routine_id, acked_run_id, acked_watch_at, acked_at, origin_host)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(bot_id, routine_id) DO UPDATE SET
			acked_run_id = excluded.acked_run_id,
			acked_watch_at = excluded.acked_watch_at,
			acked_at = excluded.acked_at,
			origin_host = excluded.origin_host
	`,
		ack.BotID, ack.RoutineID, ack.AckedRunID, ack.AckedWatchAt, ack.AckedAt, ack.OriginHost,
	)
	if err == nil {
		s.routineErrCache.bump()
		s.routineAckMapCache.bump()
	}
	return ack, err
}
func (s *Store) ClearRoutineErrorAck(botID, routineID string) error {
	_, err := s.AckRoutineError(botID, routineID, "", "")
	return err
}
func (s *Store) HasDailyRunOnDate(botID, routineID, localDate string) bool {
	return s.HasDailyRunOnDateInLocation(botID, routineID, localDate, time.Local)
}
func (s *Store) HasDailyRunOnDateInLocation(botID, routineID, localDate string, loc *time.Location) bool {
	if s == nil || s.reader() == nil {
		return false
	}
	zzSet(loc == nil, &loc, time.Local)
	dateStr := strings.TrimSpace(localDate)
	dayStart, err := time.ParseInLocation("2006-01-02", dateStr, loc)
	if err != nil {
		return false
	}
	startUTC := formatFixedUTC(dayStart.UTC())
	endUTC := formatFixedUTC(dayStart.AddDate(0, 0, 1).UTC())
	rows, err := s.reader().Query(
		`
		SELECT started_at
		FROM routine_runs
		WHERE bot_id = ? AND routine_id = ? AND trigger = 'schedule'
		  AND status != 'cancelled'
		  AND started_at >= ? AND started_at < ?
		  AND slot_key NOT LIKE '%:interval:%'
		  AND slot_key NOT LIKE '%:cron:%'
		  AND slot_key NOT LIKE '%:once:%'
		ORDER BY started_at DESC, rowid DESC
	`,
		botID, routineID, startUTC, endUTC,
	)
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
			if t.In(loc).Format("2006-01-02") == dateStr {
				return true
			}
		} else if t, err := time.Parse(time.RFC3339, startedAt); err == nil {
			if t.In(loc).Format("2006-01-02") == dateStr {
				return true
			}
		}
	}
	return false
}
func (s *Store) HasCompletedRoutineSlotKey(slotKey string) bool {
	if s == nil || s.reader() == nil {
		return false
	}
	key := strings.TrimSpace(slotKey)
	if key == "" {
		return false
	}
	cached, ver, hit := s.routineSlotDoneCache.get(key)
	if hit {
		return cached
	}
	var dummy int
	err := s.reader().QueryRow(
		`
		SELECT 1
		FROM routine_runs
		WHERE slot_key = ? AND status IN ('ok', 'silent')
		LIMIT 1
	`,
		key,
	).Scan(&dummy)
	done := err == nil
	s.routineSlotDoneCache.put(key, ver, done, 1024)
	return done
}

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
	key := routinePairKey{botID: strings.TrimSpace(botID), routineID: strings.TrimSpace(routineID)}
	if cached, ver, hit := s.routineWatchCache.get(key); hit {
		return cached.val, cached.ok
	} else {
		var st RoutineWatchState
		if err := s.reader().QueryRow(
			`
			SELECT bot_id, routine_id, last_hash, last_exit_code, last_checked_at, last_triggered_at
			FROM routine_watch_state
			WHERE bot_id = ? AND routine_id = ?
		`,
			key.botID, key.routineID,
		).Scan(
			&st.BotID, &st.RoutineID, &st.LastHash, &st.LastExitCode, &st.LastCheckedAt, &st.LastTriggeredAt,
		); err != nil {
			s.routineWatchCache.put(key, ver, optVal[RoutineWatchState]{}, 256)
			return RoutineWatchState{}, false
		}
		s.routineWatchCache.put(key, ver, optVal[RoutineWatchState]{val: st, ok: true}, 256)
		return st, true
	}
}
func (s *Store) RoutineWatchStatesBatch(botIDs []string) map[string]map[string]RoutineWatchState {
	out := make(map[string]map[string]RoutineWatchState)
	if s == nil || s.reader() == nil {
		return out
	}
	_, placeholders, args := normalizeUniqueBotIDs(botIDs)
	if len(placeholders) == 0 {
		return out
	}
	rows, err := s.reader().Query(
		`
		SELECT bot_id, routine_id, last_hash, last_exit_code, last_checked_at, last_triggered_at
		FROM routine_watch_state
		WHERE bot_id IN (`+strings.Join(placeholders, ",")+`)
	`,
		args...,
	)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var st RoutineWatchState
		if scanErr := rows.Scan(&st.BotID, &st.RoutineID, &st.LastHash, &st.LastExitCode, &st.LastCheckedAt, &st.LastTriggeredAt); scanErr != nil {
			continue
		}
		byRoutine := out[st.BotID]
		if byRoutine == nil {
			byRoutine = make(map[string]RoutineWatchState)
			out[st.BotID] = byRoutine
		}
		byRoutine[st.RoutineID] = st
	}
	return out
}
func (s *Store) UpsertRoutineWatchState(st RoutineWatchState) error {
	if s == nil || s.db == nil {
		return nil
	}
	botID, routineID := strings.TrimSpace(st.BotID), strings.TrimSpace(st.RoutineID)
	if botID == "" || routineID == "" {
		return fmt.Errorf("bot_id and routine_id are required")
	}
	checkedAt, triggeredAt := NormalizeTimestampUTC(st.LastCheckedAt), NormalizeTimestampUTC(st.LastTriggeredAt)
	_, err := s.db.Exec(
		`
		INSERT INTO routine_watch_state(bot_id, routine_id, last_hash, last_exit_code, last_checked_at, last_triggered_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(bot_id, routine_id) DO UPDATE SET
			last_hash = excluded.last_hash,
			last_exit_code = excluded.last_exit_code,
			last_checked_at = excluded.last_checked_at,
			last_triggered_at = excluded.last_triggered_at
	`,
		botID, routineID, st.LastHash, st.LastExitCode, checkedAt, triggeredAt,
	)
	if err == nil {
		s.routineErrCache.bump()
		s.routineWatchCache.bump()
	}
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
	if err == nil {
		s.routineErrCache.bump()
		s.routineWatchCache.bump()
	}
	return err
}

type RoutineFailureState struct {
	BotID               string `json:"botId"`
	RoutineID           string `json:"routineId"`
	ConsecutiveFailures int    `json:"consecutiveFailures"`
	FirstFailedAt       string `json:"firstFailedAt,omitempty"`
	LastFailedAt        string `json:"lastFailedAt,omitempty"`
	LastErrorSig        string `json:"lastErrorSig,omitempty"`
	LastEscalatedCount  int    `json:"lastEscalatedCount,omitempty"`
	LastEscalatedAt     string `json:"lastEscalatedAt,omitempty"`
}

func (s *Store) GetRoutineFailureState(botID, routineID string) (RoutineFailureState, bool) {
	if s == nil || s.reader() == nil {
		return RoutineFailureState{}, false
	}
	bid, rid := strings.TrimSpace(botID), strings.TrimSpace(routineID)
	if bid == "" || rid == "" {
		return RoutineFailureState{}, false
	}
	var st RoutineFailureState
	if err := s.reader().QueryRow(
		`
		SELECT bot_id, routine_id, consecutive_failures, first_failed_at, last_failed_at, last_error_sig, last_escalated_count, last_escalated_at
		FROM routine_failure_state
		WHERE bot_id = ? AND routine_id = ?
	`,
		bid, rid,
	).Scan(
		&st.BotID, &st.RoutineID, &st.ConsecutiveFailures, &st.FirstFailedAt, &st.LastFailedAt, &st.LastErrorSig, &st.LastEscalatedCount, &st.LastEscalatedAt,
	); err != nil {
		return RoutineFailureState{}, false
	}
	return st, true
}

func (s *Store) UpsertRoutineFailureState(st RoutineFailureState) error {
	if s == nil || s.db == nil {
		return nil
	}
	bid, rid := strings.TrimSpace(st.BotID), strings.TrimSpace(st.RoutineID)
	if bid == "" || rid == "" {
		return fmt.Errorf("bot_id and routine_id are required")
	}
	_, err := s.db.Exec(
		`
		INSERT INTO routine_failure_state(
			bot_id, routine_id, consecutive_failures, first_failed_at, last_failed_at,
			last_error_sig, last_escalated_count, last_escalated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(bot_id, routine_id) DO UPDATE SET
			consecutive_failures = excluded.consecutive_failures,
			first_failed_at = excluded.first_failed_at,
			last_failed_at = excluded.last_failed_at,
			last_error_sig = excluded.last_error_sig,
			last_escalated_count = excluded.last_escalated_count,
			last_escalated_at = excluded.last_escalated_at
	`,
		bid, rid, st.ConsecutiveFailures, NormalizeTimestampUTC(st.FirstFailedAt), NormalizeTimestampUTC(st.LastFailedAt),
		st.LastErrorSig, st.LastEscalatedCount, NormalizeTimestampUTC(st.LastEscalatedAt),
	)
	return err
}

func (s *Store) DeleteRoutineFailureState(botID, routineID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.Exec(`
		DELETE FROM routine_failure_state
		WHERE bot_id = ? AND routine_id = ?
	`, strings.TrimSpace(botID), strings.TrimSpace(routineID))
	return err
}

func (s *Store) ListFailingRoutineStates() ([]RoutineFailureState, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	rows, err := s.reader().Query(`
		SELECT bot_id, routine_id, consecutive_failures, first_failed_at, last_failed_at, last_error_sig, last_escalated_count, last_escalated_at
		FROM routine_failure_state
		WHERE consecutive_failures > 0
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RoutineFailureState
	for rows.Next() {
		var st RoutineFailureState
		if scanErr := rows.Scan(
			&st.BotID, &st.RoutineID, &st.ConsecutiveFailures, &st.FirstFailedAt, &st.LastFailedAt, &st.LastErrorSig, &st.LastEscalatedCount, &st.LastEscalatedAt,
		); scanErr != nil {
			return nil, scanErr
		}
		out = append(out, st)
	}
	return out, rows.Err()
}
func (s *Store) ListPendingReceipts(botID string, limit int) ([]RoutineRun, error) {
	zzSet(limit <= 0, &limit, 5)
	rows, err := s.reader().Query(
		`
		SELECT `+routineRunSelectCols+`
		FROM (
			SELECT `+routineRunSelectCols+`, rowid AS _rid
			FROM routine_runs
			WHERE bot_id = ? AND delivery = 'receipt' AND status = 'ok' AND output != '' AND injected_at = ''
			ORDER BY _rid DESC
			LIMIT ?
		) sub
		ORDER BY _rid ASC
	`,
		botID, limit,
	)
	if err != nil {
		return nil, err
	}
	return scanAllRows(rows, scanRoutineRunRow, limit)
}
func markReceiptsInjectedTx(tx *sql.Tx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	now, placeholders, args := time.Now().UTC().Format(time.RFC3339), make([]string, len(ids)), make([]any, 0, len(ids)+1)
	args = append(args, now)
	for i, id := range ids {
		placeholders[i], args = "?", append(args, id)
	}
	inClause := strings.Join(placeholders, ",")
	if _, err := tx.Exec(`UPDATE routine_runs SET injected_at = ? WHERE injected_at = '' AND id IN (`+inClause+`)`, args...); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE bot_tasks SET injected_at = ? WHERE injected_at = '' AND id IN (`+inClause+`)`, args...); err != nil {
		return err
	}
	return nil
}
func (s *Store) MarkReceiptsInjected(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := markReceiptsInjectedTx(tx, ids); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.bumpTaskVersion()
	s.latestRoutineRunCache.bump()
	s.routineSlotDoneCache.bump()
	return nil
}
// shouldDismissPendingReceiptsOnArchiveStatus reports whether archiving a session
// with status represents an explicit user reset/clear that should discard pending
// background receipts, rather than a lossless continuous-work checkpoint/rotation
// (such as "compacted" or "cache_rotated").
func shouldDismissPendingReceiptsOnArchiveStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "reset", "cleared":
		return true
	default:
		return false
	}
}
func dismissPendingReceiptsTx(tx *sql.Tx, botID string) error {
	if _, err := tx.Exec(
		`
		UPDATE routine_runs
		SET injected_at = 'dismissed'
		WHERE bot_id = ? AND delivery = 'receipt' AND status = 'ok' AND injected_at = ''
	`,
		botID,
	); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`
		UPDATE bot_tasks
		SET injected_at = 'dismissed'
		WHERE bot_id = ? AND delivery = 'receipt' AND status = 'completed' AND injected_at = '' AND reply_to_bot_id = ''
	`,
		botID,
	); err != nil {
		return err
	}
	return nil
}
func (s *Store) DismissPendingReceipts(botID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := dismissPendingReceiptsTx(tx, botID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.bumpTaskVersion()
	s.latestRoutineRunCache.bump()
	s.routineSlotDoneCache.bump()
	return nil
}

package state

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

type TrashedBotRecord struct {
	ID           string `json:"id"`
	BotJSON      string `json:"botJson"`
	Instructions string `json:"instructions,omitempty"`
	DeletedAt    string `json:"deletedAt"`
	ExpiresAt    string `json:"expiresAt"`
	DeletedBy    string `json:"deletedBy,omitempty"`
}

func (s *Store) PutTrashedBot(rec TrashedBotRecord) error {
	if s == nil || s.db == nil {
		return nil
	}
	id := strings.TrimSpace(rec.ID)
	if id == "" {
		return errors.New("trashed bot id is required")
	}
	deletedAt := NormalizeTimestampUTC(rec.DeletedAt)
	zzIf(deletedAt == "", func() { deletedAt = formatFixedUTC(time.Now()) })
	expiresAt := NormalizeTimestampUTC(rec.ExpiresAt)
	zzIf(expiresAt == "", func() { expiresAt = formatFixedUTC(time.Now().Add(7 * 24 * time.Hour)) })
	_, err := s.db.Exec(
		`
		INSERT INTO trashed_bots(id, bot_json, instructions, deleted_at, expires_at, deleted_by)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			bot_json = excluded.bot_json,
			instructions = excluded.instructions,
			deleted_at = excluded.deleted_at,
			expires_at = excluded.expires_at,
			deleted_by = excluded.deleted_by
	`,
		id, rec.BotJSON, rec.Instructions, deletedAt, expiresAt, strings.TrimSpace(rec.DeletedBy),
	)
	if err == nil {
		s.trashedBotsCache.bump()
	}
	return err
}

func (s *Store) UpdateTrashedBotsBatch(recs []TrashedBotRecord) error {
	if s == nil || s.db == nil || len(recs) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`UPDATE trashed_bots SET bot_json = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, rec := range recs {
		id := strings.TrimSpace(rec.ID)
		if id == "" {
			continue
		}
		if _, err := stmt.Exec(rec.BotJSON, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.trashedBotsCache.bump()
	return nil
}
func (s *Store) GetTrashedBot(id string) (TrashedBotRecord, bool, error) {
	if s == nil || s.db == nil {
		return TrashedBotRecord{}, false, nil
	}
	if id = strings.TrimSpace(id); id == "" {
		return TrashedBotRecord{}, false, nil
	}
	var rec TrashedBotRecord
	err := s.reader().QueryRow(
		`
		SELECT id, bot_json, instructions, deleted_at, expires_at, deleted_by
		FROM trashed_bots
		WHERE id = ?
	`,
		id,
	).Scan(&rec.ID, &rec.BotJSON, &rec.Instructions, &rec.DeletedAt, &rec.ExpiresAt, &rec.DeletedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return TrashedBotRecord{}, false, nil
	}
	if err != nil {
		return TrashedBotRecord{}, false, err
	}
	return rec, true, nil
}
func (s *Store) ListTrashedBots() ([]TrashedBotRecord, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if cached, ver, hit := s.trashedBotsCache.get(struct{}{}); hit {
		return cloneTrashedBots(cached), nil
	} else {
		rows, err := s.reader().Query(`
			SELECT id, bot_json, instructions, deleted_at, expires_at, deleted_by
			FROM trashed_bots
			ORDER BY deleted_at DESC, id ASC
		`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := make([]TrashedBotRecord, 0)
		for rows.Next() {
			var rec TrashedBotRecord
			if err := rows.Scan(&rec.ID, &rec.BotJSON, &rec.Instructions, &rec.DeletedAt, &rec.ExpiresAt, &rec.DeletedBy); err != nil {
				return nil, err
			}
			out = append(out, rec)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		s.trashedBotsCache.put(struct{}{}, ver, cloneTrashedBots(out), 2)
		return out, nil
	}
}
func (s *Store) DeleteTrashedBot(id string) (bool, error) {
	if s == nil || s.db == nil {
		return false, nil
	}
	if id = strings.TrimSpace(id); id == "" {
		return false, nil
	}
	res, err := s.db.Exec(`DELETE FROM trashed_bots WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		s.trashedBotsCache.bump()
	}
	return n > 0, nil
}
func (s *Store) ListExpiredTrashedBots(now time.Time) ([]TrashedBotRecord, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	zzIf(now.IsZero(), func() { now = time.Now() })
	cutoff := formatFixedUTC(now)
	rows, err := s.reader().Query(
		`
		SELECT id, bot_json, instructions, deleted_at, expires_at, deleted_by
		FROM trashed_bots
		WHERE expires_at <= ?
		ORDER BY expires_at ASC, id ASC
	`,
		cutoff,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TrashedBotRecord, 0)
	for rows.Next() {
		var rec TrashedBotRecord
		if err := rows.Scan(&rec.ID, &rec.BotJSON, &rec.Instructions, &rec.DeletedAt, &rec.ExpiresAt, &rec.DeletedBy); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
func (s *Store) PurgeBotData(botID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	if botID = strings.TrimSpace(botID); botID == "" {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmts := []struct {
		query string
		args  []any
	}{{`DELETE FROM harness_bindings WHERE owner_kind = 'session' AND owner_id IN (SELECT id FROM sessions WHERE bot_id = ?)`, []any{botID}}, {`DELETE FROM harness_bindings WHERE owner_kind = 'task' AND owner_id IN (SELECT id FROM bot_tasks WHERE bot_id = ?)`, []any{botID}}, {`DELETE FROM bot_task_events WHERE bot_id = ?`, []any{botID}}, {`DELETE FROM bot_tasks WHERE bot_id = ?`, []any{botID}}, {`DELETE FROM ripple_posts WHERE bot_id = ?`, []any{botID}}, {`DELETE FROM ripples WHERE bot_id = ?`, []any{botID}}, {`DELETE FROM bot_stage_latest WHERE bot_id = ?`, []any{botID}}, {`DELETE FROM agent_deliveries WHERE target_kind = 'bot' AND target_id = ?`, []any{botID}}, {`DELETE FROM session_turn_embeddings WHERE bot_id = ?`, []any{botID}}, {`DELETE FROM context_rotations WHERE bot_id = ?`, []any{botID}}, {`DELETE FROM routine_runs WHERE bot_id = ?`, []any{botID}}, {`DELETE FROM attachments WHERE bot_id = ?`, []any{botID}}, {`DELETE FROM messages WHERE bot_id = ?`, []any{botID}}, {`DELETE FROM sessions WHERE bot_id = ?`, []any{botID}}}
	for _, st := range stmts {
		if _, err := tx.Exec(st.query, st.args...); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "no such table") {
				continue
			}
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidateHistoryIndex()
	s.clearStageCardCache(botID)
	s.clearInteractiveMsgCache(botID)
	s.bumpBotMessageVersion(botID)
	s.bumpTaskVersion()
	s.bumpDeliveryVersion()
	s.activeSessionCache.bump()
	s.bindingCache.bump()
	s.bindingListCache.bump()
	s.routineErrCache.bump()
	s.latestRoutineRunCache.bump()
	s.routineSlotDoneCache.bump()
	s.latestStageCache.bump()
	s.rippleByIDCache.bump()
	s.rippleListCache.bump()
	s.ripplePostCountCache.bump()
	s.rippleLatestPostCache.bump()
	s.attachmentByIDCache.bump()
	return nil
}

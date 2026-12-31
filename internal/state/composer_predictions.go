package state

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ComposerPredictionRecord persists the latest composer prediction (or empty
// tombstone when Text == "") for a bot so predictions survive restarts and sync
// monotonically across nodes via Mesh EventLog and HTTP SyncDelta.
type ComposerPredictionRecord struct {
	BotID      string `json:"botId"`
	SessionID  string `json:"sessionId,omitempty"`
	MessageID  string `json:"messageId,omitempty"`
	Text       string `json:"text"`
	Epoch      uint64 `json:"epoch,omitempty"`
	CreatedAt  string `json:"createdAt,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
	OriginHost string `json:"originHost,omitempty"`
}

const composerPredictionUpsertSQL = `
INSERT INTO composer_predictions (
  bot_id, session_id, message_id, text, epoch, created_at, updated_at, origin_host
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(bot_id) DO UPDATE SET
  session_id  = excluded.session_id,
  message_id  = excluded.message_id,
  text        = excluded.text,
  epoch       = excluded.epoch,
  created_at  = excluded.created_at,
  updated_at  = excluded.updated_at,
  origin_host = excluded.origin_host
WHERE excluded.epoch > composer_predictions.epoch
   OR (excluded.epoch = composer_predictions.epoch AND excluded.updated_at > composer_predictions.updated_at)
`

func (s *Store) ComposerPredictionVersion() uint64 {
	if s == nil {
		return 0
	}
	return s.composerPredVer.Load()
}

func FormatComposerPredictionCursor(updatedAt, botID string) string {
	ts := NormalizeTimestampUTC(updatedAt)
	if ts == "" {
		return ""
	}
	id := strings.TrimSpace(botID)
	if id == "" {
		return ts
	}
	return ts + "|" + id
}

func ParseComposerPredictionCursor(cursor string) (updatedAt string, botID string, hasID bool) {
	c := strings.TrimSpace(cursor)
	if c == "" {
		return "", "", false
	}
	if tsPart, idPart, ok := strings.Cut(c, "|"); ok {
		return NormalizeTimestampUTC(tsPart), strings.TrimSpace(idPart), true
	}
	return NormalizeTimestampUTC(c), "", false
}

func CompareComposerPredictionCursor(a, b string) int {
	tsA, idA, _ := ParseComposerPredictionCursor(a)
	tsB, idB, _ := ParseComposerPredictionCursor(b)
	if tsA != tsB {
		if tsA < tsB {
			return -1
		}
		return 1
	}
	if idA != idB {
		if idA < idB {
			return -1
		}
		return 1
	}
	return 0
}

func normalizeComposerPredictionRecord(rec ComposerPredictionRecord) (ComposerPredictionRecord, bool) {
	rec.BotID = strings.TrimSpace(rec.BotID)
	if rec.BotID == "" {
		return ComposerPredictionRecord{}, false
	}
	rec.SessionID = strings.TrimSpace(rec.SessionID)
	rec.MessageID = strings.TrimSpace(rec.MessageID)
	rec.Text = strings.TrimSpace(rec.Text)
	rec.OriginHost = strings.TrimSpace(rec.OriginHost)
	rec.CreatedAt = NormalizeTimestampUTC(rec.CreatedAt)
	rec.UpdatedAt = NormalizeTimestampUTC(rec.UpdatedAt)
	if rec.UpdatedAt == "" {
		if rec.CreatedAt != "" {
			rec.UpdatedAt = rec.CreatedAt
		} else {
			rec.UpdatedAt = formatFixedUTC(time.Now())
		}
	}
	if rec.Text != "" && rec.CreatedAt == "" {
		rec.CreatedAt = rec.UpdatedAt
	}
	return rec, true
}

func (s *Store) GetComposerPrediction(botID string) (ComposerPredictionRecord, bool, error) {
	if s == nil || s.reader() == nil {
		return ComposerPredictionRecord{}, false, nil
	}
	bid := strings.TrimSpace(botID)
	if bid == "" {
		return ComposerPredictionRecord{}, false, nil
	}
	var rec ComposerPredictionRecord
	var epoch int64
	err := s.reader().QueryRow(`
		SELECT bot_id, session_id, message_id, text, epoch, created_at, updated_at, origin_host
		FROM composer_predictions
		WHERE bot_id = ?
	`, bid).Scan(
		&rec.BotID, &rec.SessionID, &rec.MessageID, &rec.Text,
		&epoch, &rec.CreatedAt, &rec.UpdatedAt, &rec.OriginHost,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ComposerPredictionRecord{}, false, nil
		}
		return ComposerPredictionRecord{}, false, err
	}
	if epoch > 0 {
		rec.Epoch = uint64(epoch)
	}
	rec.CreatedAt = NormalizeTimestampUTC(rec.CreatedAt)
	rec.UpdatedAt = NormalizeTimestampUTC(rec.UpdatedAt)
	return rec, true, nil
}

func (s *Store) UpsertComposerPrediction(rec ComposerPredictionRecord) (bool, error) {
	if s == nil || s.db == nil {
		return false, nil
	}
	norm, ok := normalizeComposerPredictionRecord(rec)
	if !ok {
		return false, nil
	}
	res, err := s.db.Exec(
		composerPredictionUpsertSQL,
		norm.BotID, norm.SessionID, norm.MessageID, norm.Text,
		int64(norm.Epoch), norm.CreatedAt, norm.UpdatedAt, norm.OriginHost,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		s.composerPredVer.Add(1)
		return true, nil
	}
	return false, nil
}

func (s *Store) DeleteComposerPrediction(botID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	bid := strings.TrimSpace(botID)
	if bid == "" {
		return nil
	}
	res, err := s.db.Exec(`DELETE FROM composer_predictions WHERE bot_id = ?`, bid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		s.composerPredVer.Add(1)
	}
	return nil
}

// ExportComposerPredictionsSinceExcludingOrigin exports composer_predictions rows
// ordered by composite cursor (updated_at, bot_id), excluding rows authored by
// excludeOriginHost to prevent cross-host sync echoes.
func (s *Store) ExportComposerPredictionsSinceExcludingOrigin(afterCursor string, limit int, excludeOriginHost string) ([]ComposerPredictionRecord, string, error) {
	if s == nil || s.reader() == nil {
		return nil, afterCursor, nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	afterTS, afterBotID, hasID := ParseComposerPredictionCursor(afterCursor)
	excludeOrigin := strings.TrimSpace(excludeOriginHost)

	tx, err := s.reader().Begin()
	if err != nil {
		return nil, afterCursor, err
	}
	defer func() { _ = tx.Rollback() }()

	var maxTS, maxBotID string
	if err := tx.QueryRow(`
		SELECT updated_at, bot_id
		FROM composer_predictions
		WHERE updated_at != ''
		ORDER BY updated_at DESC, bot_id DESC
		LIMIT 1
	`).Scan(&maxTS, &maxBotID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, afterCursor, nil
		}
		return nil, afterCursor, err
	}
	maxTS = NormalizeTimestampUTC(maxTS)
	maxCursor := FormatComposerPredictionCursor(maxTS, maxBotID)
	if afterTS != "" && CompareComposerPredictionCursor(maxCursor, afterCursor) <= 0 {
		return nil, afterCursor, nil
	}

	conds := []string{`updated_at != ''`}
	var args []any
	if afterTS != "" {
		if hasID {
			conds = append(conds, `(updated_at, bot_id) > (?, ?)`)
			args = append(args, afterTS, afterBotID)
		} else {
			conds = append(conds, `updated_at > ?`)
			args = append(args, afterTS)
		}
	}
	conds = append(conds, `(updated_at, bot_id) <= (?, ?)`)
	args = append(args, maxTS, maxBotID)
	if excludeOrigin != "" {
		conds = append(conds, `LOWER(TRIM(origin_host)) != LOWER(?)`)
		args = append(args, excludeOrigin)
	}
	args = append(args, limit)

	rows, err := tx.Query(`
		SELECT bot_id, session_id, message_id, text, epoch, created_at, updated_at, origin_host
		FROM composer_predictions
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY updated_at ASC, bot_id ASC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, afterCursor, err
	}
	defer rows.Close()

	var out []ComposerPredictionRecord
	next := afterCursor
	for rows.Next() {
		var rec ComposerPredictionRecord
		var epoch int64
		if err := rows.Scan(
			&rec.BotID, &rec.SessionID, &rec.MessageID, &rec.Text,
			&epoch, &rec.CreatedAt, &rec.UpdatedAt, &rec.OriginHost,
		); err != nil {
			return nil, afterCursor, err
		}
		if epoch > 0 {
			rec.Epoch = uint64(epoch)
		}
		rec.CreatedAt = NormalizeTimestampUTC(rec.CreatedAt)
		rec.UpdatedAt = NormalizeTimestampUTC(rec.UpdatedAt)
		out = append(out, rec)
		cur := FormatComposerPredictionCursor(rec.UpdatedAt, rec.BotID)
		if CompareComposerPredictionCursor(cur, next) > 0 {
			next = cur
		}
	}
	if err := rows.Err(); err != nil {
		return nil, afterCursor, err
	}
	if len(out) < limit && CompareComposerPredictionCursor(maxCursor, next) > 0 {
		next = maxCursor
	}
	return out, next, nil
}

func (s *Store) ImportComposerPredictions(recs []ComposerPredictionRecord) ([]ComposerPredictionRecord, error) {
	if s == nil || s.db == nil || len(recs) == 0 {
		return nil, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	applied, err := s.importComposerPredictionsTx(tx, recs)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if len(applied) > 0 {
		s.composerPredVer.Add(1)
	}
	return applied, nil
}

func (s *Store) importComposerPredictionsTx(tx *sql.Tx, recs []ComposerPredictionRecord) ([]ComposerPredictionRecord, error) {
	if len(recs) == 0 {
		return nil, nil
	}
	stmt, err := tx.Prepare(composerPredictionUpsertSQL)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	var applied []ComposerPredictionRecord
	for _, rec := range recs {
		norm, ok := normalizeComposerPredictionRecord(rec)
		if !ok {
			continue
		}
		res, err := stmt.Exec(
			norm.BotID, norm.SessionID, norm.MessageID, norm.Text,
			int64(norm.Epoch), norm.CreatedAt, norm.UpdatedAt, norm.OriginHost,
		)
		if err != nil {
			return applied, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			applied = append(applied, norm)
		}
	}
	return applied, nil
}

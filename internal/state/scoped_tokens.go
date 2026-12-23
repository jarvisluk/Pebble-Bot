package state

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// BotScopedTokenRecord stores a persistent bot-scoped auth token in SQLite.
type BotScopedTokenRecord struct {
	BotID     string `json:"botId"`
	Token     string `json:"token"`
	TokenHash string `json:"tokenHash"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

func (s *Store) GetBotScopedToken(botID string) (BotScopedTokenRecord, bool, error) {
	if s == nil || s.reader() == nil {
		return BotScopedTokenRecord{}, false, nil
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return BotScopedTokenRecord{}, false, nil
	}
	cached, ver, hit := s.scopedTokenCache.get(botID)
	if hit {
		return cached.val, cached.ok, nil
	}
	var rec BotScopedTokenRecord
	var row *sql.Row
	if s.getLazyStmt(lazyStmtGetBotScopedToken) != nil {
		row = s.getLazyStmt(lazyStmtGetBotScopedToken).QueryRow(botID)
	} else {
		row = s.reader().QueryRow(`
		SELECT bot_id, token, token_hash, created_at, updated_at
		FROM bot_scoped_tokens
		WHERE bot_id = ?
		LIMIT 1
	`, botID)
	}
	err := row.Scan(&rec.BotID, &rec.Token, &rec.TokenHash, &rec.CreatedAt, &rec.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		s.scopedTokenCache.put(botID, ver, optVal[BotScopedTokenRecord]{}, 128)
		return BotScopedTokenRecord{}, false, nil
	}
	if err != nil {
		return BotScopedTokenRecord{}, false, err
	}
	s.scopedTokenCache.put(botID, ver, optVal[BotScopedTokenRecord]{val: rec, ok: true}, 128)
	return rec, true, nil
}

func (s *Store) UpsertBotScopedToken(rec BotScopedTokenRecord) error {
	if s == nil || s.db == nil {
		return nil
	}
	rec.BotID = strings.TrimSpace(rec.BotID)
	rec.Token = strings.TrimSpace(rec.Token)
	rec.TokenHash = strings.TrimSpace(rec.TokenHash)
	if rec.BotID == "" {
		return fmt.Errorf("bot scoped token bot_id is required")
	}
	if rec.Token == "" {
		return fmt.Errorf("bot scoped token value is required")
	}
	if rec.TokenHash == "" {
		sum := sha256.Sum256([]byte(rec.Token))
		rec.TokenHash = hex.EncodeToString(sum[:])
	}
	now := formatFixedUTC(time.Now())
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = now
	} else {
		rec.CreatedAt = NormalizeTimestampUTC(rec.CreatedAt)
	}
	if strings.TrimSpace(rec.UpdatedAt) == "" {
		rec.UpdatedAt = now
	} else {
		rec.UpdatedAt = NormalizeTimestampUTC(rec.UpdatedAt)
	}
	var err error
	if s.getLazyStmt(lazyStmtUpsertBotScopedToken) != nil {
		_, err = s.getLazyStmt(lazyStmtUpsertBotScopedToken).Exec(rec.BotID, rec.Token, rec.TokenHash, rec.CreatedAt, rec.UpdatedAt)
	} else {
		_, err = s.db.Exec(`
		INSERT INTO bot_scoped_tokens(bot_id, token, token_hash, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(bot_id) DO UPDATE SET
			token      = excluded.token,
			token_hash = excluded.token_hash,
			updated_at = excluded.updated_at
	`, rec.BotID, rec.Token, rec.TokenHash, rec.CreatedAt, rec.UpdatedAt)
	}
	if err == nil {
		s.scopedTokenCache.bump()
	}
	return err
}

func (s *Store) DeleteBotScopedToken(botID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return nil
	}
	var err error
	if s.getLazyStmt(lazyStmtDeleteBotScopedToken) != nil {
		_, err = s.getLazyStmt(lazyStmtDeleteBotScopedToken).Exec(botID)
	} else {
		_, err = s.db.Exec(`DELETE FROM bot_scoped_tokens WHERE bot_id = ?`, botID)
	}
	if err == nil {
		s.scopedTokenCache.bump()
	}
	return err
}

func (s *Store) ListBotScopedTokens() ([]BotScopedTokenRecord, error) {
	if s == nil || s.reader() == nil {
		return []BotScopedTokenRecord{}, nil
	}
	rows, err := s.reader().Query(`
		SELECT bot_id, token, token_hash, created_at, updated_at
		FROM bot_scoped_tokens
		ORDER BY bot_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BotScopedTokenRecord{}
	for rows.Next() {
		var rec BotScopedTokenRecord
		if err := rows.Scan(&rec.BotID, &rec.Token, &rec.TokenHash, &rec.CreatedAt, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

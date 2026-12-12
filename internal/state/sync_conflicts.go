package state

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

type SyncConflict struct {
	ConflictID   string `json:"conflictId"`
	Path         string `json:"path"`
	LocalHost    string `json:"localHost,omitempty"`
	RemoteHost   string `json:"remoteHost,omitempty"`
	WinnerSHA    string `json:"winnerSha,omitempty"`
	ConflictSHA  string `json:"conflictSha,omitempty"`
	ConflictPath string `json:"conflictPath"`
	Status       string `json:"status"`
	Resolution   string `json:"resolution,omitempty"`
	CreatedAt    string `json:"createdAt"`
	ResolvedAt   string `json:"resolvedAt,omitempty"`
}

func ensureMessagesSyncColumns(db *sql.DB) error {
	for _, col := range []struct {
		name string
		ddl  string
	}{
		{"client_msg_id", "ALTER TABLE messages ADD COLUMN client_msg_id TEXT NOT NULL DEFAULT ''"},
		{"origin_host", "ALTER TABLE messages ADD COLUMN origin_host TEXT NOT NULL DEFAULT ''"},
	} {
		var exists int
		err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('messages') WHERE name = ?`, col.name).Scan(&exists)
		if err != nil {
			return err
		}
		if exists == 0 {
			if _, err := db.Exec(col.ddl); err != nil {
				return err
			}
		}
	}
	_, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_messages_client_msg ON messages(bot_id, client_msg_id) WHERE client_msg_id != ''`)
	return err
}

func DeterministicConflictID(relPath, winnerSHA, conflictSHA string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(relPath) + "|" + strings.TrimSpace(winnerSHA) + "|" + strings.TrimSpace(conflictSHA)))
	return "cf_" + hex.EncodeToString(h[:8])
}

func (s *Store) RecordSyncConflict(c SyncConflict) (SyncConflict, error) {
	if s == nil || s.db == nil {
		return c, nil
	}
	if strings.TrimSpace(c.ConflictID) == "" {
		c.ConflictID = DeterministicConflictID(c.Path, c.WinnerSHA, c.ConflictSHA)
	}
	if strings.TrimSpace(c.Status) == "" {
		c.Status = "unresolved"
	}
	if strings.TrimSpace(c.CreatedAt) == "" {
		c.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err := s.db.Exec(`
		INSERT INTO sync_conflicts(
			conflict_id, path, local_host, remote_host, winner_sha, conflict_sha,
			conflict_path, status, resolution, created_at, resolved_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(conflict_id) DO UPDATE SET
			conflict_path = CASE WHEN excluded.conflict_path != '' THEN excluded.conflict_path ELSE sync_conflicts.conflict_path END,
			status        = CASE WHEN sync_conflicts.status = 'resolved' THEN 'resolved' ELSE excluded.status END
	`, c.ConflictID, c.Path, c.LocalHost, c.RemoteHost, c.WinnerSHA, c.ConflictSHA,
		c.ConflictPath, c.Status, c.Resolution, c.CreatedAt, c.ResolvedAt)
	return c, err
}

func (s *Store) ListSyncConflicts(includeResolved bool) ([]SyncConflict, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	q := `
		SELECT conflict_id, path, local_host, remote_host, winner_sha, conflict_sha,
		       conflict_path, status, resolution, created_at, resolved_at
		FROM sync_conflicts
	`
	if !includeResolved {
		q += ` WHERE status = 'unresolved'`
	}
	q += ` ORDER BY created_at DESC`
	rows, err := s.reader().Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SyncConflict
	for rows.Next() {
		var c SyncConflict
		if err := rows.Scan(
			&c.ConflictID, &c.Path, &c.LocalHost, &c.RemoteHost, &c.WinnerSHA, &c.ConflictSHA,
			&c.ConflictPath, &c.Status, &c.Resolution, &c.CreatedAt, &c.ResolvedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetSyncConflict(conflictID string) (SyncConflict, bool, error) {
	if s == nil || s.reader() == nil || strings.TrimSpace(conflictID) == "" {
		return SyncConflict{}, false, nil
	}
	var c SyncConflict
	err := s.reader().QueryRow(`
		SELECT conflict_id, path, local_host, remote_host, winner_sha, conflict_sha,
		       conflict_path, status, resolution, created_at, resolved_at
		FROM sync_conflicts
		WHERE conflict_id = ?
	`, strings.TrimSpace(conflictID)).Scan(
		&c.ConflictID, &c.Path, &c.LocalHost, &c.RemoteHost, &c.WinnerSHA, &c.ConflictSHA,
		&c.ConflictPath, &c.Status, &c.Resolution, &c.CreatedAt, &c.ResolvedAt,
	)
	if err == sql.ErrNoRows {
		return SyncConflict{}, false, nil
	}
	if err != nil {
		return SyncConflict{}, false, err
	}
	return c, true, nil
}

func (s *Store) ResolveSyncConflict(conflictID, resolution string) (SyncConflict, error) {
	if s == nil || s.db == nil {
		return SyncConflict{}, fmt.Errorf("store unavailable")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.Exec(`
		UPDATE sync_conflicts
		SET status = 'resolved', resolution = ?, resolved_at = ?
		WHERE conflict_id = ?
	`, strings.TrimSpace(resolution), now, strings.TrimSpace(conflictID))
	if err != nil {
		return SyncConflict{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return SyncConflict{}, fmt.Errorf("sync conflict %q not found", conflictID)
	}
	c, _, err := s.GetSyncConflict(conflictID)
	return c, err
}

func (s *Store) FindMessageByClientMsgID(botID, clientMsgID string) (string, bool) {
	if s == nil || s.reader() == nil || strings.TrimSpace(botID) == "" || strings.TrimSpace(clientMsgID) == "" {
		return "", false
	}
	var msgUID string
	err := s.reader().QueryRow(`
		SELECT msg_uid FROM messages WHERE bot_id = ? AND client_msg_id = ? LIMIT 1
	`, strings.TrimSpace(botID), strings.TrimSpace(clientMsgID)).Scan(&msgUID)
	if err != nil || msgUID == "" {
		return "", false
	}
	return msgUID, true
}

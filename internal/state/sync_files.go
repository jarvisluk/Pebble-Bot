package state

import (
	"cmp"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"strings"
	"time"
)

type SyncFileRecord struct {
	Path      string `json:"path"`
	SHA256    string `json:"sha256,omitempty"`
	Size      int64  `json:"size,omitempty"`
	MTimeUnix int64  `json:"mtimeUnix,omitempty"`
	Deleted   bool   `json:"deleted,omitempty"`
	VCJSON    string `json:"vcJson"`
	UpdatedBy string `json:"updatedBy,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

func (s *Store) GetOrCreateHostID(fallback string) string {
	if s == nil || s.db == nil {
		return sanitizeSyncHost(fallback)
	}
	if cached, ok := s.hostIDCache.Load().(string); ok && cached != "" {
		return cached
	}
	s.hostIDMu.Lock()
	defer s.hostIDMu.Unlock()
	if s.hostID != "" {
		s.hostIDCache.Store(s.hostID)
		return s.hostID
	}
	var cur string
	if err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'sync_host_id'`).Scan(&cur); err == nil {
		if cur = strings.TrimSpace(cur); cur != "" {
			s.hostID = cur
			s.hostIDCache.Store(cur)
			return cur
		}
	}
	b := make([]byte, 2)
	_, _ = rand.Read(b)
	id := sanitizeSyncHost(fallback) + "-" + hex.EncodeToString(b)
	if err := s.setMetaLocked("sync_host_id", id); err == nil {
		s.hostID = id
		s.hostIDCache.Store(id)
	}
	return id
}
func sanitizeSyncHost(v string) string {
	if v = strings.TrimSpace(strings.ToLower(v)); v == "" {
		return "host"
	}
	var b strings.Builder
	for _, r := range v {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	return cmp.Or(res, "host")
}
func (s *Store) ListSyncFiles() ([]SyncFileRecord, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	rows, err := s.reader().Query(`
		SELECT path, sha256, size, mtime_unix, deleted, vc_json, updated_by, updated_at
		FROM sync_files
		ORDER BY path ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SyncFileRecord
	for rows.Next() {
		var r SyncFileRecord
		var del int
		if err := rows.Scan(&r.Path, &r.SHA256, &r.Size, &r.MTimeUnix, &del, &r.VCJSON, &r.UpdatedBy, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Deleted = del != 0
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *Store) GetSyncFile(relPath string) (SyncFileRecord, bool, error) {
	if s == nil || s.reader() == nil {
		return SyncFileRecord{}, false, nil
	}
	var r SyncFileRecord
	var del int
	err := s.reader().QueryRow(`
		SELECT path, sha256, size, mtime_unix, deleted, vc_json, updated_by, updated_at
		FROM sync_files WHERE path = ?
	`, relPath).Scan(&r.Path, &r.SHA256, &r.Size, &r.MTimeUnix, &del, &r.VCJSON, &r.UpdatedBy, &r.UpdatedAt)
	if err == sql.ErrNoRows {
		return SyncFileRecord{}, false, nil
	}
	if err != nil {
		return SyncFileRecord{}, false, err
	}
	r.Deleted = del != 0
	return r, true, nil
}
func (s *Store) UpsertSyncFile(r SyncFileRecord) error {
	if s == nil || s.db == nil {
		return nil
	}
	del, vc := zzPick(r.Deleted, 1, 0), cmp.Or(strings.TrimSpace(r.VCJSON), "{}")
	_, err := s.db.Exec(
		`
		INSERT INTO sync_files(path, sha256, size, mtime_unix, deleted, vc_json, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET
			sha256     = excluded.sha256,
			size       = excluded.size,
			mtime_unix = excluded.mtime_unix,
			deleted    = excluded.deleted,
			vc_json    = excluded.vc_json,
			updated_by = excluded.updated_by,
			updated_at = excluded.updated_at
	`,
		r.Path, r.SHA256, r.Size, r.MTimeUnix, del, vc, r.UpdatedBy, r.UpdatedAt,
	)
	return err
}
func (s *Store) UpsertSyncFilesBatch(records []SyncFileRecord) error {
	if s == nil || s.db == nil || len(records) == 0 {
		return nil
	}
	if len(records) == 1 {
		return s.UpsertSyncFile(records[0])
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`
		INSERT INTO sync_files(path, sha256, size, mtime_unix, deleted, vc_json, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET
			sha256     = excluded.sha256,
			size       = excluded.size,
			mtime_unix = excluded.mtime_unix,
			deleted    = excluded.deleted,
			vc_json    = excluded.vc_json,
			updated_by = excluded.updated_by,
			updated_at = excluded.updated_at
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range records {
		del, vc := zzPick(r.Deleted, 1, 0), cmp.Or(strings.TrimSpace(r.VCJSON), "{}")
		if _, err := stmt.Exec(r.Path, r.SHA256, r.Size, r.MTimeUnix, del, vc, r.UpdatedBy, r.UpdatedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) PruneDeletedSyncFiles(olderThan time.Time) (int, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	res, err := s.db.Exec(`
		DELETE FROM sync_files
		WHERE deleted = 1 AND updated_at != '' AND updated_at < ?
	`, olderThan.UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

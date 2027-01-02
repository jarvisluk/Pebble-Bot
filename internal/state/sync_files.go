package state

import (
	"cmp"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"maps"
	"slices"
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
func (s *Store) loadSyncFilesSnapshot() (syncFilesSnapshot, error) {
	if snap, ver, hit := s.syncFilesCache.get(struct{}{}); hit {
		return snap, nil
	} else {
		var (
			rows *sql.Rows
			err  error
		)
		if st := s.getLazyStmt(lazyStmtListSyncFiles); st != nil {
			rows, err = st.Query()
		} else {
			rows, err = s.reader().Query(`
				SELECT path, sha256, size, mtime_unix, deleted, vc_json, updated_by, updated_at
				FROM sync_files
				ORDER BY path ASC
			`)
		}
		if err != nil {
			return syncFilesSnapshot{}, err
		}
		defer rows.Close()
		var list []SyncFileRecord
		for rows.Next() {
			var r SyncFileRecord
			var del int
			if err := rows.Scan(&r.Path, &r.SHA256, &r.Size, &r.MTimeUnix, &del, &r.VCJSON, &r.UpdatedBy, &r.UpdatedAt); err != nil {
				return syncFilesSnapshot{}, err
			}
			r.Deleted = del != 0
			list = append(list, r)
		}
		if err := rows.Err(); err != nil {
			return syncFilesSnapshot{}, err
		}
		byPath := make(map[string]SyncFileRecord, len(list))
		for _, r := range list {
			byPath[r.Path] = r
		}
		snap := syncFilesSnapshot{list: list, byPath: byPath}
		s.syncFilesCache.put(struct{}{}, ver, snap, 2)
		return snap, nil
	}
}
func (s *Store) ListSyncFiles() ([]SyncFileRecord, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	snap, err := s.loadSyncFilesSnapshot()
	if err != nil {
		return nil, err
	}
	if len(snap.list) == 0 {
		return nil, nil
	}
	out := make([]SyncFileRecord, len(snap.list))
	copy(out, snap.list)
	return out, nil
}
func (s *Store) GetSyncFile(relPath string) (SyncFileRecord, bool, error) {
	if s == nil || s.reader() == nil {
		return SyncFileRecord{}, false, nil
	}
	if snap, _, hit := s.syncFilesCache.get(struct{}{}); hit {
		r, ok := snap.byPath[relPath]
		return r, ok, nil
	}
	var r SyncFileRecord
	var del int
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtGetSyncFile); st != nil {
		row = st.QueryRow(relPath)
	} else {
		row = s.reader().QueryRow(`
			SELECT path, sha256, size, mtime_unix, deleted, vc_json, updated_by, updated_at
			FROM sync_files WHERE path = ?
		`, relPath)
	}
	err := row.Scan(&r.Path, &r.SHA256, &r.Size, &r.MTimeUnix, &del, &r.VCJSON, &r.UpdatedBy, &r.UpdatedAt)
	if err == sql.ErrNoRows {
		return SyncFileRecord{}, false, nil
	}
	if err != nil {
		return SyncFileRecord{}, false, err
	}
	r.Deleted = del != 0
	return r, true, nil
}
func normalizeSyncFileRecord(r SyncFileRecord) SyncFileRecord {
	r.VCJSON = cmp.Or(strings.TrimSpace(r.VCJSON), "{}")
	return r
}

func patchSyncFilesSnapshot(snap syncFilesSnapshot, changed []SyncFileRecord) syncFilesSnapshot {
	var nextByPath map[string]SyncFileRecord
	if snap.byPath != nil {
		nextByPath = maps.Clone(snap.byPath)
	} else {
		nextByPath = make(map[string]SyncFileRecord, len(changed))
	}
	var added []SyncFileRecord
	nextList := make([]SyncFileRecord, len(snap.list), len(snap.list)+len(changed))
	copy(nextList, snap.list)
	for _, r := range changed {
		_, existed := nextByPath[r.Path]
		nextByPath[r.Path] = r
		if existed {
			if idx, ok := slices.BinarySearchFunc(nextList, r.Path, func(item SyncFileRecord, target string) int {
				return cmp.Compare(item.Path, target)
			}); ok {
				nextList[idx] = r
				continue
			}
		}
		added = append(added, r)
	}
	if len(added) == 1 {
		r := added[0]
		idx, _ := slices.BinarySearchFunc(nextList, r.Path, func(item SyncFileRecord, target string) int {
			return cmp.Compare(item.Path, target)
		})
		nextList = slices.Insert(nextList, idx, r)
	} else if len(added) > 1 {
		nextList = append(nextList, added...)
		slices.SortFunc(nextList, func(a, b SyncFileRecord) int {
			return cmp.Compare(a.Path, b.Path)
		})
	}
	return syncFilesSnapshot{list: nextList, byPath: nextByPath}
}

func (s *Store) execUpsertSyncFile(r SyncFileRecord) error {
	del := zzPick(r.Deleted, 1, 0)
	if st := s.getLazyStmt(lazyStmtUpsertSyncFile); st != nil {
		_, err := st.Exec(r.Path, r.SHA256, r.Size, r.MTimeUnix, del, r.VCJSON, r.UpdatedBy, r.UpdatedAt)
		return err
	}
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
		r.Path, r.SHA256, r.Size, r.MTimeUnix, del, r.VCJSON, r.UpdatedBy, r.UpdatedAt,
	)
	return err
}

func (s *Store) UpsertSyncFile(r SyncFileRecord) error {
	if s == nil || s.db == nil {
		return nil
	}
	norm := normalizeSyncFileRecord(r)
	s.syncFilesWriteMu.Lock()
	defer s.syncFilesWriteMu.Unlock()
	snap, ver, hit := s.syncFilesCache.get(struct{}{})
	if hit {
		if existing, ok := snap.byPath[norm.Path]; ok && existing == norm {
			return nil
		}
	}
	if err := s.execUpsertSyncFile(norm); err != nil {
		return err
	}
	if hit {
		s.syncFilesCache.swap(struct{}{}, ver, patchSyncFilesSnapshot(snap, []SyncFileRecord{norm}), 2)
	} else {
		s.syncFilesCache.bump()
	}
	return nil
}

func (s *Store) UpsertSyncFilesBatch(records []SyncFileRecord) error {
	if s == nil || s.db == nil || len(records) == 0 {
		return nil
	}
	if len(records) == 1 {
		return s.UpsertSyncFile(records[0])
	}
	s.syncFilesWriteMu.Lock()
	defer s.syncFilesWriteMu.Unlock()
	snap, ver, hit := s.syncFilesCache.get(struct{}{})
	if hit {
		// Zero-allocation fast path when every record in the batch already matches the warm snapshot.
		anyChanged := false
		for _, raw := range records {
			norm := normalizeSyncFileRecord(raw)
			if existing, ok := snap.byPath[norm.Path]; !ok || existing != norm {
				anyChanged = true
				break
			}
		}
		if !anyChanged {
			return nil
		}
	}
	// Collapse duplicate paths within the batch (last-write-wins) and normalize VCJSON.
	dedup := make([]SyncFileRecord, 0, len(records))
	seenIdx := make(map[string]int, len(records))
	for _, raw := range records {
		norm := normalizeSyncFileRecord(raw)
		if idx, dup := seenIdx[norm.Path]; dup {
			dedup[idx] = norm
		} else {
			seenIdx[norm.Path] = len(dedup)
			dedup = append(dedup, norm)
		}
	}
	changed := dedup
	if hit {
		changed = changed[:0]
		for _, norm := range dedup {
			if existing, ok := snap.byPath[norm.Path]; ok && existing == norm {
				continue
			}
			changed = append(changed, norm)
		}
		if len(changed) == 0 {
			return nil
		}
	}
	if len(changed) == 1 {
		if err := s.execUpsertSyncFile(changed[0]); err != nil {
			return err
		}
		if hit {
			s.syncFilesCache.swap(struct{}{}, ver, patchSyncFilesSnapshot(snap, changed), 2)
		} else {
			s.syncFilesCache.bump()
		}
		return nil
	}
	_ = s.getLazyStmt(lazyStmtUpsertSyncFile)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var stmt *sql.Stmt
	if st := s.getCachedLazyStmt(lazyStmtUpsertSyncFile); st != nil {
		stmt = tx.Stmt(st)
	} else {
		stmt, err = tx.Prepare(`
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
	}
	for _, r := range changed {
		del := zzPick(r.Deleted, 1, 0)
		if _, err := stmt.Exec(r.Path, r.SHA256, r.Size, r.MTimeUnix, del, r.VCJSON, r.UpdatedBy, r.UpdatedAt); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if hit {
		s.syncFilesCache.swap(struct{}{}, ver, patchSyncFilesSnapshot(snap, changed), 2)
	} else {
		s.syncFilesCache.bump()
	}
	return nil
}

func (s *Store) DeleteSyncFiles(paths []string) (int, error) {
	if s == nil || s.db == nil || len(paths) == 0 {
		return 0, nil
	}
	unique := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		unique = append(unique, p)
	}
	if len(unique) == 0 {
		return 0, nil
	}
	s.syncFilesWriteMu.Lock()
	defer s.syncFilesWriteMu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`DELETE FROM sync_files WHERE path = ?`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	var total int64
	for _, p := range unique {
		res, err := stmt.Exec(p)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			total += n
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if total > 0 {
		s.syncFilesCache.bump()
	}
	return int(total), nil
}

func (s *Store) PruneDeletedSyncFiles(olderThan time.Time) (int, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	s.syncFilesWriteMu.Lock()
	defer s.syncFilesWriteMu.Unlock()
	res, err := s.db.Exec(`
		DELETE FROM sync_files
		WHERE deleted = 1 AND updated_at != '' AND updated_at < ?
	`, olderThan.UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		s.syncFilesCache.bump()
	}
	return int(n), nil
}

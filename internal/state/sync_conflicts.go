package state

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrSyncConflictAlreadyResolved is returned when ResolveSyncConflict is called
// on a conflict that has already been resolved (by the user or superseded).
var ErrSyncConflictAlreadyResolved = errors.New("sync conflict already resolved")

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
		name, ddl string
	}{
		{"client_msg_id", "ALTER TABLE messages ADD COLUMN client_msg_id TEXT NOT NULL DEFAULT ''"}, {"origin_host", "ALTER TABLE messages ADD COLUMN origin_host TEXT NOT NULL DEFAULT ''"}, {"steered", "ALTER TABLE messages ADD COLUMN steered INTEGER NOT NULL DEFAULT 0"}, {"bot_read_at", "ALTER TABLE messages ADD COLUMN bot_read_at TEXT NOT NULL DEFAULT ''"}, {"reply_to_json", "ALTER TABLE messages ADD COLUMN reply_to_json TEXT NOT NULL DEFAULT ''"}, {"forwarded_from_json", "ALTER TABLE messages ADD COLUMN forwarded_from_json TEXT NOT NULL DEFAULT ''"}, {"model_fallback_json", "ALTER TABLE messages ADD COLUMN model_fallback_json TEXT NOT NULL DEFAULT ''"}, {"notice_json", "ALTER TABLE messages ADD COLUMN notice_json TEXT NOT NULL DEFAULT ''"}, {"task_id", "ALTER TABLE messages ADD COLUMN task_id TEXT NOT NULL DEFAULT ''"}, {"interrupted_reason", "ALTER TABLE messages ADD COLUMN interrupted_reason TEXT NOT NULL DEFAULT ''"},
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
	s.syncConflictsWriteMu.Lock()
	defer s.syncConflictsWriteMu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return c, err
	}
	defer func() { _ = tx.Rollback() }()

	// If this exact conflict_id was already explicitly resolved by the user
	// (not merely auto-superseded), do not reopen it and do not supersede any
	// newer active conflict on the same path.
	var existingStatus, existingResolution string
	qErr := tx.QueryRow(`SELECT status, resolution FROM sync_conflicts WHERE conflict_id = ?`, c.ConflictID).Scan(&existingStatus, &existingResolution)
	if qErr == nil && existingStatus == "resolved" && existingResolution != "superseded" {
		c.Status = existingStatus
		c.Resolution = existingResolution
		return c, nil
	}
	if qErr != nil && !errors.Is(qErr, sql.ErrNoRows) {
		return c, qErr
	}

	if c.Status == "unresolved" && strings.TrimSpace(c.Path) != "" && strings.TrimSpace(c.ConflictPath) != "" {
		if _, err := tx.Exec(
			`UPDATE sync_conflicts SET status = 'resolved', resolution = 'superseded', resolved_at = ? WHERE status = 'unresolved' AND path = ? AND conflict_path = ? AND conflict_id != ?`,
			c.CreatedAt, c.Path, c.ConflictPath, c.ConflictID,
		); err != nil {
			return c, err
		}
	}
	if _, err := tx.Exec(
		`
		INSERT INTO sync_conflicts(
			conflict_id, path, local_host, remote_host, winner_sha, conflict_sha,
			conflict_path, status, resolution, created_at, resolved_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(conflict_id) DO UPDATE SET
			conflict_path = CASE WHEN excluded.conflict_path != '' THEN excluded.conflict_path ELSE sync_conflicts.conflict_path END,
			status        = CASE WHEN sync_conflicts.status = 'resolved' AND sync_conflicts.resolution != 'superseded' THEN 'resolved' ELSE excluded.status END,
			resolution    = CASE WHEN sync_conflicts.status = 'resolved' AND sync_conflicts.resolution != 'superseded' THEN sync_conflicts.resolution ELSE excluded.resolution END,
			resolved_at   = CASE WHEN sync_conflicts.status = 'resolved' AND sync_conflicts.resolution != 'superseded' THEN sync_conflicts.resolved_at ELSE excluded.resolved_at END,
			created_at    = CASE WHEN sync_conflicts.status = 'resolved' AND sync_conflicts.resolution = 'superseded' AND excluded.status = 'unresolved' THEN excluded.created_at ELSE sync_conflicts.created_at END
	`,
		c.ConflictID, c.Path, c.LocalHost, c.RemoteHost, c.WinnerSHA, c.ConflictSHA, c.ConflictPath, c.Status, c.Resolution, c.CreatedAt, c.ResolvedAt,
	); err != nil {
		return c, err
	}
	if err := tx.Commit(); err != nil {
		return c, err
	}
	s.syncConflictsCache.bump()
	return c, nil
}
func (s *Store) ListSyncConflicts(includeResolved bool) ([]SyncConflict, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	if cached, ver, hit := s.syncConflictsCache.get(includeResolved); hit {
		return cloneSyncConflicts(cached), nil
	} else {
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
			if err := rows.Scan(&c.ConflictID, &c.Path, &c.LocalHost, &c.RemoteHost, &c.WinnerSHA, &c.ConflictSHA, &c.ConflictPath, &c.Status, &c.Resolution, &c.CreatedAt, &c.ResolvedAt); err != nil {
				return nil, err
			}
			out = append(out, c)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		s.syncConflictsCache.put(includeResolved, ver, cloneSyncConflicts(out), 4)
		return out, nil
	}
}
func (s *Store) GetSyncConflict(conflictID string) (SyncConflict, bool, error) {
	if s == nil || s.reader() == nil || strings.TrimSpace(conflictID) == "" {
		return SyncConflict{}, false, nil
	}
	var c SyncConflict
	err := s.reader().QueryRow(
		`
		SELECT conflict_id, path, local_host, remote_host, winner_sha, conflict_sha,
		       conflict_path, status, resolution, created_at, resolved_at
		FROM sync_conflicts
		WHERE conflict_id = ?
	`,
		strings.TrimSpace(conflictID),
	).Scan(
		&c.ConflictID, &c.Path, &c.LocalHost, &c.RemoteHost, &c.WinnerSHA, &c.ConflictSHA, &c.ConflictPath, &c.Status, &c.Resolution, &c.CreatedAt, &c.ResolvedAt,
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
	id := strings.TrimSpace(conflictID)
	resVal := strings.TrimSpace(resolution)
	now := time.Now().UTC().Format(time.RFC3339)

	s.syncConflictsWriteMu.Lock()
	res, err := s.db.Exec(
		`
		UPDATE sync_conflicts
		SET status = 'resolved', resolution = ?, resolved_at = ?
		WHERE conflict_id = ? AND status = 'unresolved'
	`,
		resVal, now, id,
	)
	if err != nil {
		s.syncConflictsWriteMu.Unlock()
		return SyncConflict{}, err
	}
	affected, _ := res.RowsAffected()
	if affected > 0 {
		s.syncConflictsCache.bump()
	}
	s.syncConflictsWriteMu.Unlock()

	if affected == 0 {
		existing, ok, gErr := s.GetSyncConflict(id)
		if gErr != nil {
			return SyncConflict{}, gErr
		}
		if !ok {
			return SyncConflict{}, fmt.Errorf("sync conflict %q not found", conflictID)
		}
		return existing, fmt.Errorf("%w: %q (resolution=%q)", ErrSyncConflictAlreadyResolved, conflictID, existing.Resolution)
	}
	c, _, err := s.GetSyncConflict(id)
	return c, err
}
func (s *Store) FindMessageByClientMsgID(botID, clientMsgID string) (string, bool) {
	if s == nil || s.reader() == nil || strings.TrimSpace(botID) == "" || strings.TrimSpace(clientMsgID) == "" {
		return "", false
	}
	var msgUID string
	if err := s.reader().QueryRow(`
		SELECT msg_uid FROM messages WHERE bot_id = ? AND client_msg_id = ? LIMIT 1
	`, strings.TrimSpace(botID), strings.TrimSpace(clientMsgID)).Scan(&msgUID); err != nil || msgUID == "" {
		return "", false
	}
	return msgUID, true
}

const portableMetaKey = "sync_portable_meta_v1"

type PortableScheduleMeta struct {
	UpdatedAt string `json:"updatedAt,omitempty"`
	UpdatedBy string `json:"updatedBy,omitempty"`
	Deleted   bool   `json:"deleted,omitempty"`
	DeletedAt string `json:"deletedAt,omitempty"`
	Digest    string `json:"digest,omitempty"`
}
type PortableBotMeta struct {
	UpdatedAt      string                          `json:"updatedAt,omitempty"`
	UpdatedBy      string                          `json:"updatedBy,omitempty"`
	Deleted        bool                            `json:"deleted,omitempty"`
	DeletedAt      string                          `json:"deletedAt,omitempty"`
	Digest         string                          `json:"digest,omitempty"`
	Schedules      map[string]PortableScheduleMeta `json:"schedules,omitempty"`
	FieldUpdatedAt map[string]string               `json:"fieldUpdatedAt,omitempty"`
	FieldDigests   map[string]string               `json:"fieldDigests,omitempty"`
}
type PortableProjectMeta struct {
	UpdatedAt string `json:"updatedAt,omitempty"`
	UpdatedBy string `json:"updatedBy,omitempty"`
	Deleted   bool   `json:"deleted,omitempty"`
	DeletedAt string `json:"deletedAt,omitempty"`
	Digest    string `json:"digest,omitempty"`
}
type PortableMetaState struct {
	Bots                   map[string]PortableBotMeta     `json:"bots,omitempty"`
	Projects               map[string]PortableProjectMeta `json:"projects,omitempty"`
	PrimaryBotID           string                         `json:"primaryBotId,omitempty"`
	PrimaryBotUpdatedAt    string                         `json:"primaryBotUpdatedAt,omitempty"`
	SettingsFieldUpdatedAt map[string]string              `json:"settingsFieldUpdatedAt,omitempty"`
	SettingsFieldDigests   map[string]string              `json:"settingsFieldDigests,omitempty"`
}

func (st *PortableMetaState) ensureMaps() {
	if st.Bots == nil {
		st.Bots = make(map[string]PortableBotMeta)
	}
	if st.Projects == nil {
		st.Projects = make(map[string]PortableProjectMeta)
	}
}
func (s *Store) LoadPortableMeta() (PortableMetaState, error) {
	out := PortableMetaState{Bots: make(map[string]PortableBotMeta)}
	if s == nil || s.reader() == nil {
		return out, nil
	}
	if snap, ver, hit := s.portableMetaCache.get(struct{}{}); hit {
		return clonePortableMetaState(snap.state), nil
	} else {
		var raw string
		err := s.reader().QueryRow(`SELECT value FROM meta WHERE key = ?`, portableMetaKey).Scan(&raw)
		if err == sql.ErrNoRows || strings.TrimSpace(raw) == "" {
			out.ensureMaps()
			s.portableMetaCache.put(struct{}{}, ver, portableMetaSnapshot{raw: raw, state: clonePortableMetaState(out), exists: err == nil}, 2)
			return out, nil
		}
		if err != nil {
			return out, err
		}
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			empty := PortableMetaState{Bots: make(map[string]PortableBotMeta), Projects: make(map[string]PortableProjectMeta)}
			return empty, nil
		}
		out.ensureMaps()
		s.portableMetaCache.put(struct{}{}, ver, portableMetaSnapshot{raw: raw, state: clonePortableMetaState(out), exists: true}, 2)
		return out, nil
	}
}
func (s *Store) SavePortableMeta(st PortableMetaState) error {
	if s == nil || s.db == nil {
		return nil
	}
	st.ensureMaps()
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	rawStr := string(raw)
	s.portableMetaMu.Lock()
	defer s.portableMetaMu.Unlock()
	if err := s.SetMeta(portableMetaKey, rawStr); err != nil {
		return err
	}
	ver := s.portableMetaCache.ver.Load() + 1
	s.portableMetaCache.put(struct{}{}, ver, portableMetaSnapshot{raw: rawStr, state: clonePortableMetaState(st), exists: true}, 2)
	return nil
}
func (s *Store) UpdatePortableMeta(fn func(st *PortableMetaState) error) (PortableMetaState, error) {
	out := PortableMetaState{Bots: make(map[string]PortableBotMeta), Projects: make(map[string]PortableProjectMeta)}
	if s == nil || s.db == nil {
		if fn != nil {
			if err := fn(&out); err != nil {
				return out, err
			}
		}
		return out, nil
	}
	s.portableMetaMu.Lock()
	defer s.portableMetaMu.Unlock()
	var (
		raw         string
		hasExisting bool
	)
	snap, ver, hit := s.portableMetaCache.get(struct{}{})
	if hit {
		raw = snap.raw
		hasExisting = snap.exists
		out = clonePortableMetaState(snap.state)
	} else {
		qerr := s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, portableMetaKey).Scan(&raw)
		if qerr != nil && qerr != sql.ErrNoRows {
			return out, qerr
		}
		hasExisting = qerr == nil
		if strings.TrimSpace(raw) != "" {
			_ = json.Unmarshal([]byte(raw), &out)
		}
	}
	out.ensureMaps()
	if fn != nil {
		if err := fn(&out); err != nil {
			return out, err
		}
	}
	out.ensureMaps()
	encoded, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	encodedStr := string(encoded)
	if hasExisting && encodedStr == raw {
		// Unchanged: 0 write transactions, 0 INSERT, 0 COMMIT.
		if !hit {
			s.portableMetaCache.put(struct{}{}, ver, portableMetaSnapshot{raw: raw, state: clonePortableMetaState(out), exists: true}, 2)
		}
		return out, nil
	}
	if _, err := s.db.Exec(`
		INSERT INTO meta(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, portableMetaKey, encodedStr); err != nil {
		return out, err
	}
	s.metaCache.bump()
	s.portableMetaCache.bump()
	nextVer := s.portableMetaCache.ver.Load() + 1
	s.portableMetaCache.put(struct{}{}, nextVer, portableMetaSnapshot{raw: encodedStr, state: clonePortableMetaState(out), exists: true}, 2)
	return out, nil
}
func (s *Store) RecordBotTombstone(botID, hostID string, at time.Time) error {
	if botID = strings.TrimSpace(botID); s == nil || botID == "" {
		return nil
	}
	if at.IsZero() {
		at = time.Now()
	}
	ts := formatFixedUTC(at)
	hostID = strings.TrimSpace(hostID)
	_, err := s.UpdatePortableMeta(func(st *PortableMetaState) error {
		cur := st.Bots[botID]
		cur.Deleted, cur.DeletedAt, cur.UpdatedAt, cur.UpdatedBy, cur.Digest = true, ts, ts, hostID, ""
		st.Bots[botID] = cur
		return nil
	})
	return err
}
func (s *Store) RecordScheduleTombstone(botID, scheduleID, hostID string, at time.Time) error {
	botID, scheduleID = strings.TrimSpace(botID), strings.TrimSpace(scheduleID)
	if s == nil || botID == "" || scheduleID == "" {
		return nil
	}
	if at.IsZero() {
		at = time.Now()
	}
	ts := formatFixedUTC(at)
	hostID = strings.TrimSpace(hostID)
	_, err := s.UpdatePortableMeta(func(st *PortableMetaState) error {
		cur := st.Bots[botID]
		if cur.Schedules == nil {
			cur.Schedules = make(map[string]PortableScheduleMeta)
		}
		cur.Schedules[scheduleID] = PortableScheduleMeta{UpdatedAt: ts, UpdatedBy: hostID, Deleted: true, DeletedAt: ts}
		cur.UpdatedAt, cur.UpdatedBy = ts, hostID
		st.Bots[botID] = cur
		return nil
	})
	return err
}
func (s *Store) RecordProjectTombstone(projectID, hostID string, at time.Time) error {
	if projectID = strings.TrimSpace(projectID); s == nil || projectID == "" {
		return nil
	}
	if at.IsZero() {
		at = time.Now()
	}
	ts := formatFixedUTC(at)
	hostID = strings.TrimSpace(hostID)
	_, err := s.UpdatePortableMeta(func(st *PortableMetaState) error {
		cur := st.Projects[projectID]
		cur.Deleted, cur.DeletedAt, cur.UpdatedAt, cur.UpdatedBy, cur.Digest = true, ts, ts, hostID, ""
		st.Projects[projectID] = cur
		return nil
	})
	return err
}
func (s *Store) ReassignBotData(oldBotID, newBotID string) error {
	oldBotID, newBotID = strings.TrimSpace(oldBotID), strings.TrimSpace(newBotID)
	if s == nil || s.db == nil || oldBotID == "" || newBotID == "" || oldBotID == newBotID {
		return nil
	}
	s.syncFilesWriteMu.Lock()
	defer s.syncFilesWriteMu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range []string{`UPDATE sessions SET bot_id = ? WHERE bot_id = ?`, `UPDATE messages SET bot_id = ? WHERE bot_id = ?`, `UPDATE routine_runs SET bot_id = ? WHERE bot_id = ?`, `UPDATE bot_tasks SET bot_id = ? WHERE bot_id = ?`} {
		if _, err := tx.Exec(stmt, newBotID, oldBotID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM sync_files WHERE path LIKE ?`, "workspaces/"+oldBotID+"/%"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidateHistoryIndex()
	s.bumpBotMessageVersion(oldBotID)
	s.bumpBotMessageVersion(newBotID)
	s.activeSessionCache.bump()
	s.bumpTaskVersion()
	s.routineErrCache.bump()
	s.latestRoutineRunCache.bump()
	s.routineSlotDoneCache.bump()
	s.syncFilesCache.bump()
	return nil
}

package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
	"weak"
)

const AttachmentStatusStaged, AttachmentStatusCommitted, AttachmentStatusDeleted = "staged", "committed", "deleted"

type AttachmentMetadata struct {
	Width          int      `json:"width,omitempty"`
	Height         int      `json:"height,omitempty"`
	LineCount      int      `json:"lineCount,omitempty"`
	PageCount      int      `json:"pageCount,omitempty"`
	CSVColumns     []string `json:"csvColumns,omitempty"`
	CSVRows        int      `json:"csvRows,omitempty"`
	ArchiveEntries []string `json:"archiveEntries,omitempty"`
	ArchiveCount   int      `json:"archiveCount,omitempty"`
	Summary        string   `json:"summary,omitempty"`
	MediaFileID    string   `json:"mediaFileId,omitempty"`
}
type AttachmentRecord struct {
	ID         string             `json:"id"`
	BotID      string             `json:"botId"`
	SessionID  string             `json:"sessionId,omitempty"`
	MessageUID string             `json:"messageUid,omitempty"`
	BlobHash   string             `json:"blobHash,omitempty"`
	SHA256     string             `json:"sha256,omitempty"`
	Filename   string             `json:"filename"`
	Kind       string             `json:"kind"`
	MimeType   string             `json:"mimeType"`
	Size       int64              `json:"size"`
	Status     string             `json:"status"`
	OriginHost string             `json:"originHost,omitempty"`
	OriginPeer string             `json:"originPeer,omitempty"`
	Meta       AttachmentMetadata `json:"meta,omitempty"`
	CreatedAt  string             `json:"createdAt"`
	UpdatedAt  string             `json:"updatedAt"`
	ExpiresAt  string             `json:"expiresAt,omitempty"`
}

func (r AttachmentRecord) StorageMediaID() string {
	if id := strings.TrimSpace(r.Meta.MediaFileID); id != "" {
		return id
	}
	return strings.TrimSpace(r.ID)
}
func (r AttachmentRecord) ToMessageMedia() MessageMedia {
	storageID := r.StorageMediaID()
	return MessageMedia{ID: r.ID, Kind: r.Kind, URL: "/api/media/" + storageID, MimeType: r.MimeType, Name: r.Filename, Size: r.Size, BlobHash: r.BlobHash, SHA256: r.SHA256, Width: r.Meta.Width, Height: r.Meta.Height}
}
func (s *Store) UpsertAttachment(rec AttachmentRecord) error {
	if s == nil || s.db == nil {
		return nil
	}
	id := strings.TrimSpace(rec.ID)
	if id == "" {
		return errors.New("attachment id is required")
	}
	now := formatFixedUTC(time.Now().UTC())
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
	zzIf(strings.TrimSpace(rec.ExpiresAt) != "", func() { rec.ExpiresAt = NormalizeTimestampUTC(rec.ExpiresAt) })
	zzIf(strings.TrimSpace(rec.Status) == "", func() { rec.Status = AttachmentStatusStaged })
	zzIf(strings.TrimSpace(rec.Kind) == "", func() { rec.Kind = "file" })
	zzIf(strings.TrimSpace(rec.MimeType) == "", func() { rec.MimeType = "application/octet-stream" })
	metaJSON := "{}"
	if b, err := json.Marshal(rec.Meta); err == nil && len(b) > 0 {
		metaJSON = string(b)
	}
	var err error
	botID, sessionID, messageUID := strings.TrimSpace(rec.BotID), strings.TrimSpace(rec.SessionID), strings.TrimSpace(rec.MessageUID)
	blobHash, sha256Hex := strings.TrimSpace(rec.BlobHash), strings.ToLower(strings.TrimSpace(rec.SHA256))
	filename, kind, mimeType := strings.TrimSpace(rec.Filename), strings.TrimSpace(rec.Kind), strings.TrimSpace(rec.MimeType)
	status, originHost, originPeer := strings.TrimSpace(rec.Status), strings.TrimSpace(rec.OriginHost), strings.TrimSpace(rec.OriginPeer)
	if st := s.getLazyStmt(lazyStmtUpsertAttachment); st != nil {
		_, err = st.Exec(
			id, botID, sessionID, messageUID, blobHash, sha256Hex, filename, kind, mimeType, rec.Size, status, originHost, originPeer, metaJSON, rec.CreatedAt, rec.UpdatedAt, rec.ExpiresAt,
		)
	} else {
		_, err = s.db.Exec(
			`
		INSERT INTO attachments (
			id, bot_id, session_id, message_uid, blob_hash, sha256,
			filename, kind, mime_type, size, status, origin_host, origin_peer,
			metadata_json, created_at, updated_at, expires_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			session_id = CASE WHEN excluded.session_id != '' THEN excluded.session_id ELSE attachments.session_id END,
			message_uid = CASE WHEN excluded.message_uid != '' THEN excluded.message_uid ELSE attachments.message_uid END,
			blob_hash = CASE WHEN excluded.blob_hash != '' THEN excluded.blob_hash ELSE attachments.blob_hash END,
			sha256 = CASE WHEN excluded.sha256 != '' THEN excluded.sha256 ELSE attachments.sha256 END,
			filename = excluded.filename,
			kind = excluded.kind,
			mime_type = excluded.mime_type,
			size = excluded.size,
			status = excluded.status,
			origin_host = CASE WHEN excluded.origin_host != '' THEN excluded.origin_host ELSE attachments.origin_host END,
			origin_peer = CASE WHEN excluded.origin_peer != '' THEN excluded.origin_peer ELSE attachments.origin_peer END,
			metadata_json = excluded.metadata_json,
			updated_at = excluded.updated_at,
			expires_at = excluded.expires_at
	`,
			id, botID, sessionID, messageUID, blobHash, sha256Hex, filename, kind, mimeType, rec.Size, status, originHost, originPeer, metaJSON, rec.CreatedAt, rec.UpdatedAt, rec.ExpiresAt,
		)
	}
	if err == nil {
		s.attachmentByIDCache.bump()
	}
	return err
}
func scanAttachmentRow(scan func(dest ...any) error) (AttachmentRecord, error) {
	var rec AttachmentRecord
	var metaJSON string
	if err := scan(&rec.ID, &rec.BotID, &rec.SessionID, &rec.MessageUID, &rec.BlobHash, &rec.SHA256, &rec.Filename, &rec.Kind, &rec.MimeType, &rec.Size, &rec.Status, &rec.OriginHost, &rec.OriginPeer, &metaJSON, &rec.CreatedAt, &rec.UpdatedAt, &rec.ExpiresAt); err != nil {
		return AttachmentRecord{}, err
	}
	if trimmed := strings.TrimSpace(metaJSON); trimmed != "" && trimmed != "{}" {
		_ = json.Unmarshal([]byte(trimmed), &rec.Meta)
	}
	return rec, nil
}

const attachmentSelectCols = `
	id, bot_id, session_id, message_uid, blob_hash, sha256,
	filename, kind, mime_type, size, status, origin_host, origin_peer,
	metadata_json, created_at, updated_at, expires_at
`

func (s *Store) GetAttachment(id string) (AttachmentRecord, bool, error) {
	if s == nil || s.reader() == nil {
		return AttachmentRecord{}, false, nil
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return AttachmentRecord{}, false, nil
	}
	if cached, ver, hit := s.attachmentByIDCache.get(cleanID); hit {
		if !cached.ok {
			return AttachmentRecord{}, false, nil
		}
		return cloneAttachmentRecord(cached.val), true, nil
	} else {
		var row *sql.Row
		if st := s.getLazyStmt(lazyStmtGetAttachment); st != nil {
			row = st.QueryRow(cleanID)
		} else {
			row = s.reader().QueryRow(`SELECT `+attachmentSelectCols+` FROM attachments WHERE id = ?`, cleanID)
		}
		rec, err := scanAttachmentRow(row.Scan)
		if errors.Is(err, sql.ErrNoRows) {
			s.attachmentByIDCache.put(cleanID, ver, optVal[AttachmentRecord]{}, 512)
			return AttachmentRecord{}, false, nil
		}
		if err != nil {
			return AttachmentRecord{}, false, err
		}
		s.attachmentByIDCache.put(cleanID, ver, optVal[AttachmentRecord]{val: cloneAttachmentRecord(rec), ok: true}, 512)
		return rec, true, nil
	}
}
func (s *Store) GetAttachmentBySHA256(sha256Hex string) (AttachmentRecord, bool, error) {
	if s == nil || s.reader() == nil {
		return AttachmentRecord{}, false, nil
	}
	h := strings.ToLower(strings.TrimSpace(sha256Hex))
	if h == "" {
		return AttachmentRecord{}, false, nil
	}
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtGetAttachmentBySHA256); st != nil {
		row = st.QueryRow(h, AttachmentStatusDeleted)
	} else {
		row = s.reader().QueryRow(
			`
		SELECT `+attachmentSelectCols+`
		FROM attachments
		WHERE sha256 = ? AND status != ?
		ORDER BY created_at DESC
		LIMIT 1
	`,
			h, AttachmentStatusDeleted,
		)
	}
	rec, err := scanAttachmentRow(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return AttachmentRecord{}, false, nil
	}
	if err != nil {
		return AttachmentRecord{}, false, err
	}
	return rec, true, nil
}
func (s *Store) ListBotAttachments(botID, sessionID string, limit int) ([]AttachmentRecord, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	botID, sessionID = strings.TrimSpace(botID), strings.TrimSpace(sessionID)
	zzIf(limit <= 0, func() { limit = 50 })
	limit = min(limit, 500)
	var rows *sql.Rows
	var err error
	if sessionID != "" {
		if st := s.getLazyStmt(lazyStmtListBotSessionAttachments); st != nil {
			rows, err = st.Query(botID, sessionID, AttachmentStatusCommitted, limit)
		} else {
			rows, err = s.reader().Query(
				`
			SELECT `+attachmentSelectCols+`
			FROM attachments
			WHERE bot_id = ? AND session_id = ? AND status = ?
			ORDER BY created_at DESC
			LIMIT ?
		`,
				botID, sessionID, AttachmentStatusCommitted, limit,
			)
		}
	} else {
		if st := s.getLazyStmt(lazyStmtListBotAttachments); st != nil {
			rows, err = st.Query(botID, AttachmentStatusCommitted, limit)
		} else {
			rows, err = s.reader().Query(
				`
			SELECT `+attachmentSelectCols+`
			FROM attachments
			WHERE bot_id = ? AND status = ?
			ORDER BY created_at DESC
			LIMIT ?
		`,
				botID, AttachmentStatusCommitted, limit,
			)
		}
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AttachmentRecord
	for rows.Next() {
		rec, serr := scanAttachmentRow(rows.Scan)
		if serr != nil {
			return nil, serr
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
func (s *Store) CommitAttachments(ids []string, sessionID, messageUID string) error {
	if s == nil || s.db == nil || len(ids) == 0 {
		return nil
	}
	now := formatFixedUTC(time.Now().UTC())
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`
		UPDATE attachments
		SET status = ?,
			session_id = CASE WHEN ? != '' THEN ? ELSE session_id END,
			message_uid = CASE WHEN ? != '' THEN ? ELSE message_uid END,
			expires_at = '',
			updated_at = ?
		WHERE id = ? AND status != ?
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	sid, muid := strings.TrimSpace(sessionID), strings.TrimSpace(messageUID)
	for _, rawID := range ids {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if _, err := stmt.Exec(AttachmentStatusCommitted, sid, sid, muid, muid, now, id, AttachmentStatusDeleted); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.attachmentByIDCache.bump()
	return nil
}
func (s *Store) UpdateAttachmentBlobHash(id, blobHash, originPeer string) error {
	if s == nil || s.db == nil {
		return nil
	}
	id, blobHash = strings.TrimSpace(id), strings.TrimSpace(blobHash)
	if id == "" || blobHash == "" {
		return nil
	}
	now := formatFixedUTC(time.Now().UTC())
	peer := strings.TrimSpace(originPeer)
	var err error
	if st := s.getLazyStmt(lazyStmtUpdateAttachmentBlobHash); st != nil {
		_, err = st.Exec(blobHash, peer, peer, now, id)
	} else {
		_, err = s.db.Exec(
			`
		UPDATE attachments
		SET blob_hash = ?,
			origin_peer = CASE WHEN ? != '' THEN ? ELSE origin_peer END,
			updated_at = ?
		WHERE id = ?
	`,
			blobHash, peer, peer, now, id,
		)
	}
	if err == nil {
		s.attachmentByIDCache.bump()
	}
	return err
}
func (s *Store) DeleteAttachment(id string) error {
	if s == nil || s.db == nil {
		return nil
	}
	if id = strings.TrimSpace(id); id == "" {
		return nil
	}
	var err error
	if st := s.getLazyStmt(lazyStmtDeleteAttachment); st != nil {
		_, err = st.Exec(id)
	} else {
		_, err = s.db.Exec(`DELETE FROM attachments WHERE id = ?`, id)
	}
	if err == nil {
		s.attachmentByIDCache.bump()
	}
	return err
}
func (s *Store) ListExpiredStagedAttachments(now time.Time, limit int) ([]AttachmentRecord, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	zzIf(limit <= 0, func() { limit = 200 })
	cutoff := formatFixedUTC(now.UTC())
	rows, err := s.reader().Query(
		`
		SELECT `+attachmentSelectCols+`
		FROM attachments
		WHERE status = ? AND expires_at != '' AND expires_at <= ?
		ORDER BY expires_at ASC
		LIMIT ?
	`,
		AttachmentStatusStaged, cutoff, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AttachmentRecord
	for rows.Next() {
		rec, serr := scanAttachmentRow(rows.Scan)
		if serr != nil {
			return nil, serr
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
func (s *Store) CountStorageMediaRefs(storageID string) (int, error) {
	if s == nil || s.reader() == nil {
		return 0, nil
	}
	if storageID = strings.TrimSpace(storageID); storageID == "" {
		return 0, nil
	}
	pattern := `%"mediaFileId":"` + storageID + `"%`
	var count int
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtCountStorageMediaRefs); st != nil {
		row = st.QueryRow(storageID, storageID, pattern)
	} else {
		row = s.reader().QueryRow(
			`
		SELECT
			(SELECT COUNT(*) FROM attachments WHERE id = ? AND status != 'deleted')
			+
			(SELECT COUNT(*) FROM attachments WHERE status != 'deleted' AND id != ? AND instr(metadata_json, '"mediaFileId":"') > 0 AND metadata_json LIKE ?)
	`,
			storageID, storageID, pattern,
		)
	}
	if err := row.Scan(&count); err != nil {
		return 0, err
	}
	if count > 0 {
		return count, nil
	}
	// Also check committed chat messages (including messages synced from remote hosts
	// whose attachments table rows live on the origin host) so GC never deletes a
	// deduplicated media file that is still referenced by any message.
	var msgRefs int
	urlPattern := `%/api/media/` + storageID + `%`
	idPattern := `%"id":"` + storageID + `"%`
	if err := s.reader().QueryRow(
		`SELECT COUNT(*) FROM messages WHERE media_json != '[]' AND media_json != '' AND (media_json LIKE ? OR media_json LIKE ?)`,
		urlPattern, idPattern,
	).Scan(&msgRefs); err == nil {
		count += msgRefs
	}
	return count, nil
}

const maxMediaBlobIndexEntries = 8192

type mediaBlobCacheEntry struct {
	blobHash   string
	originHost string
}

type mediaBlobFallbackIndex struct {
	mu              sync.Mutex
	indexedMaxRowID int64
	overflowed      bool
	entries         map[string]mediaBlobCacheEntry
}

var (
	mediaBlobFallbackRegistryMu sync.Mutex
	mediaBlobFallbackRegistry   = make(map[weak.Pointer[Store]]*mediaBlobFallbackIndex)
)

func getMediaBlobFallbackIndex(s *Store) *mediaBlobFallbackIndex {
	wp := weak.Make(s)
	mediaBlobFallbackRegistryMu.Lock()
	defer mediaBlobFallbackRegistryMu.Unlock()
	if idx, ok := mediaBlobFallbackRegistry[wp]; ok {
		return idx
	}
	for k := range mediaBlobFallbackRegistry {
		if k.Value() == nil {
			delete(mediaBlobFallbackRegistry, k)
		}
	}
	idx := &mediaBlobFallbackIndex{
		entries: make(map[string]mediaBlobCacheEntry),
	}
	mediaBlobFallbackRegistry[wp] = idx
	return idx
}

func (idx *mediaBlobFallbackIndex) record(key string, entry mediaBlobCacheEntry) {
	if key == "" {
		return
	}
	if _, exists := idx.entries[key]; !exists && len(idx.entries) >= maxMediaBlobIndexEntries {
		idx.overflowed = true
		return
	}
	idx.entries[key] = entry
}

func (idx *mediaBlobFallbackIndex) syncFromDB(s *Store) (overflowed bool, ok bool) {
	var curMaxRowID int64
	if err := s.reader().QueryRow(`SELECT COALESCE(MAX(rowid), 0) FROM messages`).Scan(&curMaxRowID); err != nil {
		return false, false
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if curMaxRowID < idx.indexedMaxRowID {
		// Messages table shrank (e.g. compaction/reset); rebuild from scratch.
		idx.entries = make(map[string]mediaBlobCacheEntry)
		idx.indexedMaxRowID = 0
		idx.overflowed = false
	}
	if curMaxRowID > idx.indexedMaxRowID {
		rows, err := s.reader().Query(
			`SELECT rowid, media_json, origin_host FROM messages WHERE rowid > ? AND media_json != '[]' AND media_json != '' ORDER BY rowid ASC`,
			idx.indexedMaxRowID,
		)
		if err != nil {
			return false, false
		}
		defer rows.Close()
		var maxSeen int64 = idx.indexedMaxRowID
		for rows.Next() {
			var rowID int64
			var mediaJSON, host string
			if rows.Scan(&rowID, &mediaJSON, &host) != nil {
				continue
			}
			if rowID > maxSeen {
				maxSeen = rowID
			}
			trimmedHost := strings.TrimSpace(host)
			for _, m := range decodeMediaJSON(mediaJSON) {
				hash := strings.TrimSpace(m.BlobHash)
				if hash == "" {
					continue
				}
				entry := mediaBlobCacheEntry{blobHash: hash, originHost: trimmedHost}
				mid := strings.TrimSpace(m.ID)
				if mid != "" {
					idx.record(mid, entry)
				}
				if u := strings.TrimSpace(m.URL); u != "" {
					if pos := strings.LastIndex(u, "/api/media/"); pos >= 0 {
						if urlID := u[pos+len("/api/media/"):]; urlID != "" && urlID != mid {
							idx.record(urlID, entry)
						}
					}
				}
			}
		}
		if rows.Err() != nil {
			return false, false
		}
		if curMaxRowID > maxSeen {
			maxSeen = curMaxRowID
		}
		idx.indexedMaxRowID = maxSeen
	}
	return idx.overflowed, true
}

func (idx *mediaBlobFallbackIndex) lookup(id string) (mediaBlobCacheEntry, bool, bool) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	ent, hit := idx.entries[id]
	return ent, hit, idx.overflowed
}

// FindMediaBlobHash looks up a content-addressed BLAKE2b blob hash for mediaID
// across local attachment records and synced chat messages so a surviving host
// can materialize deduplicated media from local EventLog CAS even when the
// original uploading host is offline.
func (s *Store) FindMediaBlobHash(mediaID string) (blobHash string, originHost string) {
	if s == nil || s.reader() == nil {
		return "", ""
	}
	id := strings.TrimSpace(mediaID)
	if id == "" {
		return "", ""
	}
	if rec, ok, err := s.GetAttachment(id); err == nil && ok && strings.TrimSpace(rec.BlobHash) != "" {
		return strings.TrimSpace(rec.BlobHash), strings.TrimSpace(rec.OriginHost)
	}
	idx := getMediaBlobFallbackIndex(s)
	if _, ok := idx.syncFromDB(s); ok {
		if ent, hit, overflowed := idx.lookup(id); hit {
			return ent.blobHash, ent.originHost
		} else if !overflowed {
			return "", ""
		}
	}
	urlPattern := `%/api/media/` + id + `%`
	idPattern := `%"id":"` + id + `"%`
	rows, err := s.reader().Query(
		`SELECT media_json, origin_host FROM messages WHERE media_json != '[]' AND media_json != '' AND (media_json LIKE ? OR media_json LIKE ?) ORDER BY created_at DESC, id DESC LIMIT 16`,
		urlPattern, idPattern,
	)
	if err != nil {
		return "", ""
	}
	defer rows.Close()
	for rows.Next() {
		var mediaJSON, host string
		if rows.Scan(&mediaJSON, &host) != nil {
			continue
		}
		for _, m := range decodeMediaJSON(mediaJSON) {
			if strings.TrimSpace(m.BlobHash) == "" {
				continue
			}
			if strings.TrimSpace(m.ID) == id || strings.HasSuffix(strings.TrimSpace(m.URL), "/api/media/"+id) {
				return strings.TrimSpace(m.BlobHash), strings.TrimSpace(host)
			}
		}
	}
	return "", ""
}
func (s *Store) CountBlobHashRefs(blobHash string) (int, error) {
	if s == nil || s.reader() == nil {
		return 0, nil
	}
	h := strings.TrimSpace(blobHash)
	if h == "" {
		return 0, nil
	}
	var count int
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtCountBlobHashRefs); st != nil {
		row = st.QueryRow(AttachmentStatusDeleted, h)
	} else {
		row = s.reader().QueryRow(
			`
		SELECT COUNT(*)
		FROM attachments
		WHERE status != ? AND blob_hash = ?
	`,
			AttachmentStatusDeleted, h,
		)
	}
	return count, row.Scan(&count)
}

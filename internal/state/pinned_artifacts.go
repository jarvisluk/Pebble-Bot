package state

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// PinnedArtifact persists a bot-scoped workspace file pinned to the Bot's
// right-side Workspace panel. Keyed uniquely by (BotID, Path) so repeated
// pinning updates metadata & timestamp in-place without duplicate entries, and
// uses Deleted tombstones + UpdatedAt LWW + OriginHost for cross-device sync.
type PinnedArtifact struct {
	BotID      string `json:"botId"`
	Path       string `json:"path"`
	Title      string `json:"title,omitempty"`
	MimeType   string `json:"mimeType,omitempty"`
	PinnedBy   string `json:"pinnedBy,omitempty"`
	PinnedAt   string `json:"pinnedAt,omitempty"`
	UpdatedAt  string `json:"updatedAt"`
	Deleted    bool   `json:"deleted,omitempty"`
	OriginHost string `json:"originHost,omitempty"`

	// Live workspace stat fields populated on read (not persisted in SQLite).
	FileModTime string `json:"fileModTime,omitempty"`
	FileSize    int64  `json:"fileSize,omitempty"`
	Missing     bool   `json:"missing,omitempty"`
}

func normalizePinnedArtifact(in PinnedArtifact) PinnedArtifact {
	in.BotID = strings.TrimSpace(in.BotID)
	in.Path = strings.TrimSpace(in.Path)
	in.Title = strings.TrimSpace(in.Title)
	in.MimeType = strings.TrimSpace(in.MimeType)
	in.PinnedBy = strings.ToLower(strings.TrimSpace(in.PinnedBy))
	if in.PinnedBy != "bot" && in.PinnedBy != "user" {
		in.PinnedBy = "user"
	}
	in.PinnedAt = NormalizeTimestampUTC(in.PinnedAt)
	in.UpdatedAt = NormalizeTimestampUTC(in.UpdatedAt)
	in.OriginHost = strings.TrimSpace(in.OriginHost)
	return in
}

func FormatPinnedArtifactCursor(updatedAt, botID, path string) string {
	norm := NormalizeTimestampUTC(updatedAt)
	bid := strings.TrimSpace(botID)
	p := strings.TrimSpace(path)
	if norm == "" && bid == "" && p == "" {
		return ""
	}
	return norm + "|" + bid + "|" + p
}

func ParsePinnedArtifactCursor(cursor string) (updatedAt, botID, path string) {
	c := strings.TrimSpace(cursor)
	if c == "" {
		return "", "", ""
	}
	ts, rest, ok := strings.Cut(c, "|")
	if !ok {
		return NormalizeTimestampUTC(c), "", ""
	}
	bid, p, _ := strings.Cut(rest, "|")
	return NormalizeTimestampUTC(ts), strings.TrimSpace(bid), strings.TrimSpace(p)
}

func ComparePinnedArtifactCursor(a, b string) int {
	aTS, aBot, aPath := ParsePinnedArtifactCursor(a)
	bTS, bBot, bPath := ParsePinnedArtifactCursor(b)
	if aTS != bTS {
		if aTS < bTS {
			return -1
		}
		return 1
	}
	if aBot != bBot {
		if aBot < bBot {
			return -1
		}
		return 1
	}
	if aPath != bPath {
		if aPath < bPath {
			return -1
		}
		return 1
	}
	return 0
}

func mergePinnedArtifactValues(cur PinnedArtifact, hasCur bool, in PinnedArtifact) (PinnedArtifact, bool) {
	in = normalizePinnedArtifact(in)
	if !hasCur {
		return in, true
	}
	cur = normalizePinnedArtifact(cur)
	if in.UpdatedAt < cur.UpdatedAt {
		return cur, false
	}
	if in.UpdatedAt == cur.UpdatedAt {
		// Deterministic tie-breaker: tombstone wins on exact same timestamp, else
		// lexicographically greater (OriginHost, Title) wins for commutativity.
		if in.Deleted == cur.Deleted {
			if in.Title == cur.Title && in.MimeType == cur.MimeType && in.PinnedBy == cur.PinnedBy && in.PinnedAt == cur.PinnedAt {
				return cur, false
			}
			if in.OriginHost < cur.OriginHost || (in.OriginHost == cur.OriginHost && in.Title <= cur.Title) {
				return cur, false
			}
		} else if !in.Deleted {
			return cur, false
		}
	}
	merged := in
	if merged.PinnedAt == "" {
		merged.PinnedAt = cur.PinnedAt
	}
	if merged.MimeType == "" && !merged.Deleted {
		merged.MimeType = cur.MimeType
	}
	changed := merged.Title != cur.Title ||
		merged.MimeType != cur.MimeType ||
		merged.PinnedBy != cur.PinnedBy ||
		merged.PinnedAt != cur.PinnedAt ||
		merged.UpdatedAt != cur.UpdatedAt ||
		merged.Deleted != cur.Deleted ||
		merged.OriginHost != cur.OriginHost
	return merged, changed
}

func getPinnedArtifactTx(tx *sql.Tx, botID, relPath string) (PinnedArtifact, bool, error) {
	var a PinnedArtifact
	var delInt int
	err := tx.QueryRow(`
		SELECT bot_id, path, title, mime_type, pinned_by, pinned_at, updated_at, deleted, origin_host
		FROM bot_pinned_artifacts
		WHERE bot_id = ? AND path = ?
		LIMIT 1
	`, botID, relPath).Scan(&a.BotID, &a.Path, &a.Title, &a.MimeType, &a.PinnedBy, &a.PinnedAt, &a.UpdatedAt, &delInt, &a.OriginHost)
	if errors.Is(err, sql.ErrNoRows) {
		return PinnedArtifact{}, false, nil
	}
	if err != nil {
		return PinnedArtifact{}, false, err
	}
	a.Deleted = delInt != 0
	return normalizePinnedArtifact(a), true, nil
}

func upsertPinnedArtifactTx(tx *sql.Tx, a PinnedArtifact) error {
	delInt := 0
	if a.Deleted {
		delInt = 1
	}
	_, err := tx.Exec(`
		INSERT INTO bot_pinned_artifacts(
			bot_id, path, title, mime_type, pinned_by, pinned_at, updated_at, deleted, origin_host
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(bot_id, path) DO UPDATE SET
			title       = excluded.title,
			mime_type   = excluded.mime_type,
			pinned_by   = excluded.pinned_by,
			pinned_at   = excluded.pinned_at,
			updated_at  = excluded.updated_at,
			deleted     = excluded.deleted,
			origin_host = excluded.origin_host
	`, a.BotID, a.Path, a.Title, a.MimeType, a.PinnedBy, a.PinnedAt, a.UpdatedAt, delInt, a.OriginHost)
	return err
}

// UpsertPinnedArtifact creates or updates a pinned artifact in-place for (botID, relPath).
func (s *Store) UpsertPinnedArtifact(botID, relPath, title, mimeType, pinnedBy, originHost string) (PinnedArtifact, error) {
	if s == nil || s.db == nil {
		return PinnedArtifact{}, nil
	}
	botID = strings.TrimSpace(botID)
	relPath = strings.TrimSpace(relPath)
	if botID == "" || relPath == "" {
		return PinnedArtifact{}, errors.New("botId and path are required")
	}
	s.pinnedArtifactWriteMu.Lock()
	defer s.pinnedArtifactWriteMu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return PinnedArtifact{}, err
	}
	defer func() { _ = tx.Rollback() }()

	cur, hasCur, err := getPinnedArtifactTx(tx, botID, relPath)
	if err != nil {
		return PinnedArtifact{}, err
	}
	nowTS := bumpTimestampStrictlyAfter(time.Now().UTC(), cur.UpdatedAt)
	pinnedAt := nowTS
	if hasCur && !cur.Deleted && cur.PinnedAt != "" {
		pinnedAt = cur.PinnedAt
	}
	finalTitle := strings.TrimSpace(title)
	if finalTitle == "" && hasCur && !cur.Deleted {
		finalTitle = cur.Title
	}
	finalMime := strings.TrimSpace(mimeType)
	if finalMime == "" && hasCur {
		finalMime = cur.MimeType
	}
	next := normalizePinnedArtifact(PinnedArtifact{
		BotID:      botID,
		Path:       relPath,
		Title:      finalTitle,
		MimeType:   finalMime,
		PinnedBy:   pinnedBy,
		PinnedAt:   pinnedAt,
		UpdatedAt:  nowTS,
		Deleted:    false,
		OriginHost: originHost,
	})
	if err := upsertPinnedArtifactTx(tx, next); err != nil {
		return PinnedArtifact{}, err
	}
	if err := tx.Commit(); err != nil {
		return PinnedArtifact{}, err
	}
	return next, nil
}

// DeletePinnedArtifact marks a pinned artifact as deleted (tombstone) for cross-device unpin sync.
func (s *Store) DeletePinnedArtifact(botID, relPath, originHost string) (PinnedArtifact, bool, error) {
	if s == nil || s.db == nil {
		return PinnedArtifact{}, false, nil
	}
	botID = strings.TrimSpace(botID)
	relPath = strings.TrimSpace(relPath)
	if botID == "" || relPath == "" {
		return PinnedArtifact{}, false, errors.New("botId and path are required")
	}
	s.pinnedArtifactWriteMu.Lock()
	defer s.pinnedArtifactWriteMu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return PinnedArtifact{}, false, err
	}
	defer func() { _ = tx.Rollback() }()

	cur, hasCur, err := getPinnedArtifactTx(tx, botID, relPath)
	if err != nil {
		return PinnedArtifact{}, false, err
	}
	if !hasCur || cur.Deleted {
		return cur, false, nil
	}
	nowTS := bumpTimestampStrictlyAfter(time.Now().UTC(), cur.UpdatedAt)
	next := cur
	next.Deleted = true
	next.UpdatedAt = nowTS
	next.OriginHost = strings.TrimSpace(originHost)
	if err := upsertPinnedArtifactTx(tx, next); err != nil {
		return PinnedArtifact{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return PinnedArtifact{}, false, err
	}
	return next, true, nil
}

// ListPinnedArtifacts returns active (non-deleted) pinned artifacts for botID,
// ordered by most recently updated first.
func (s *Store) ListPinnedArtifacts(botID string) ([]PinnedArtifact, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return nil, nil
	}
	rows, err := s.reader().Query(`
		SELECT bot_id, path, title, mime_type, pinned_by, pinned_at, updated_at, deleted, origin_host
		FROM bot_pinned_artifacts
		WHERE bot_id = ? AND deleted = 0
		ORDER BY updated_at DESC, path ASC
	`, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PinnedArtifact, 0)
	for rows.Next() {
		var a PinnedArtifact
		var delInt int
		if err := rows.Scan(&a.BotID, &a.Path, &a.Title, &a.MimeType, &a.PinnedBy, &a.PinnedAt, &a.UpdatedAt, &delInt, &a.OriginHost); err != nil {
			return nil, err
		}
		a.Deleted = delInt != 0
		out = append(out, normalizePinnedArtifact(a))
	}
	return out, rows.Err()
}

// MergePinnedArtifact applies a replicated PinnedArtifact record using LWW + tombstone rules.
func (s *Store) MergePinnedArtifact(in PinnedArtifact) (PinnedArtifact, bool, error) {
	if s == nil || s.db == nil {
		return PinnedArtifact{}, false, nil
	}
	in = normalizePinnedArtifact(in)
	if in.BotID == "" || in.Path == "" || in.UpdatedAt == "" {
		return PinnedArtifact{}, false, nil
	}
	s.pinnedArtifactWriteMu.Lock()
	defer s.pinnedArtifactWriteMu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return PinnedArtifact{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	cur, hasCur, err := getPinnedArtifactTx(tx, in.BotID, in.Path)
	if err != nil {
		return PinnedArtifact{}, false, err
	}
	merged, changed := mergePinnedArtifactValues(cur, hasCur, in)
	if !changed {
		return cur, false, nil
	}
	if err := upsertPinnedArtifactTx(tx, merged); err != nil {
		return PinnedArtifact{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return PinnedArtifact{}, false, err
	}
	return merged, true, nil
}

// ExportPinnedArtifactsSinceExcludingOrigin exports active & tombstone pinned
// artifact rows after afterCursor for HTTP syncer delta pulls/pushes.
func (s *Store) ExportPinnedArtifactsSinceExcludingOrigin(afterCursor string, limit int, excludeOrigin string) ([]PinnedArtifact, string, error) {
	if s == nil || s.reader() == nil {
		return nil, afterCursor, nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	afterTS, afterBot, afterPath := ParsePinnedArtifactCursor(afterCursor)
	excludeOrigin = strings.TrimSpace(excludeOrigin)

	var (
		rows *sql.Rows
		err  error
	)
	if afterTS == "" {
		rows, err = s.reader().Query(`
			SELECT bot_id, path, title, mime_type, pinned_by, pinned_at, updated_at, deleted, origin_host
			FROM bot_pinned_artifacts
			WHERE updated_at != ''
			ORDER BY updated_at ASC, bot_id ASC, path ASC
			LIMIT ?
		`, limit)
	} else {
		rows, err = s.reader().Query(`
			SELECT bot_id, path, title, mime_type, pinned_by, pinned_at, updated_at, deleted, origin_host
			FROM bot_pinned_artifacts
			WHERE updated_at > ?
			   OR (updated_at = ? AND (bot_id > ? OR (bot_id = ? AND path > ?)))
			ORDER BY updated_at ASC, bot_id ASC, path ASC
			LIMIT ?
		`, afterTS, afterTS, afterBot, afterBot, afterPath, limit)
	}
	if err != nil {
		return nil, afterCursor, err
	}
	defer rows.Close()

	nextCursor := afterCursor
	out := make([]PinnedArtifact, 0)
	for rows.Next() {
		var a PinnedArtifact
		var delInt int
		if err := rows.Scan(&a.BotID, &a.Path, &a.Title, &a.MimeType, &a.PinnedBy, &a.PinnedAt, &a.UpdatedAt, &delInt, &a.OriginHost); err != nil {
			return nil, afterCursor, err
		}
		a.Deleted = delInt != 0
		a = normalizePinnedArtifact(a)
		cur := FormatPinnedArtifactCursor(a.UpdatedAt, a.BotID, a.Path)
		if ComparePinnedArtifactCursor(cur, nextCursor) > 0 {
			nextCursor = cur
		}
		if excludeOrigin != "" && strings.EqualFold(a.OriginHost, excludeOrigin) {
			continue
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, afterCursor, err
	}
	return out, nextCursor, nil
}

func (s *Store) importPinnedArtifactsTx(tx *sql.Tx, rows []PinnedArtifact) ([]string, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	changedSet := make(map[string]struct{}, len(rows))
	for _, raw := range rows {
		in := normalizePinnedArtifact(raw)
		if in.BotID == "" || in.Path == "" || in.UpdatedAt == "" {
			continue
		}
		cur, hasCur, err := getPinnedArtifactTx(tx, in.BotID, in.Path)
		if err != nil {
			return nil, err
		}
		merged, changed := mergePinnedArtifactValues(cur, hasCur, in)
		if !changed {
			continue
		}
		if err := upsertPinnedArtifactTx(tx, merged); err != nil {
			return nil, err
		}
		changedSet[in.BotID] = struct{}{}
	}
	if len(changedSet) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(changedSet))
	for bid := range changedSet {
		out = append(out, bid)
	}
	return out, nil
}

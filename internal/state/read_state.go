package state

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

const maxUnreadCountCap = 100

// BotReadState persists a bot's cross-device human read watermark and manual-unread
// state. MergeBotReadState implements a commutative, associative, idempotent merge:
//   - (LastReadAt, LastReadMsgID) advances monotonically (never regresses)
//   - UpdatedAt tracks the latest read-clear timestamp
//   - ManualUnreadAt tracks the latest manual mark-unread timestamp
//   - ManualUnread is true iff ManualUnreadAt != "" && ManualUnreadAt > UpdatedAt
type BotReadState struct {
	BotID          string `json:"botId"`
	LastReadAt     string `json:"lastReadAt,omitempty"`
	LastReadMsgID  string `json:"lastReadMsgId,omitempty"`
	ManualUnread   bool   `json:"manualUnread,omitempty"`
	ManualUnreadAt string `json:"manualUnreadAt,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
	OriginHost     string `json:"originHost,omitempty"`
}

// BotUnreadSummary is the computed per-bot read/unread view exposed to clients.
type BotUnreadSummary struct {
	BotID            string `json:"botId"`
	LastReadAt       string `json:"lastReadAt,omitempty"`
	LastReadMsgID    string `json:"lastReadMsgId,omitempty"`
	FirstUnreadMsgID string `json:"firstUnreadMsgId,omitempty"`
	UnreadCount      int    `json:"unreadCount"`
	ManualUnread     bool   `json:"manualUnread,omitempty"`
}

type unreadSummaryCacheEntry struct {
	msgVer        uint64
	globalReadVer uint64
	botReadVer    uint64
	summary       BotUnreadSummary
}

// backfillBotReadStateBaseline initializes bot_read_state for legacy databases
// that already contain messages so upgrading users do not suddenly see 99+
// historical unread badges across all existing bots.
func backfillBotReadStateBaseline(db *sql.DB) error {
	if hasMetaMarker(db, metaKeyMigrationBackfillBotReadState) {
		return nil
	}
	if !tableHasAnyRow(db, "messages") {
		return setMetaMarker(db, metaKeyMigrationBackfillBotReadState)
	}
	rows, err := db.Query(`
		SELECT DISTINCT bot_id
		FROM messages
		WHERE role != 'internal' AND bot_id != ''
	`)
	if err != nil {
		return err
	}
	var botIDs []string
	for rows.Next() {
		var bid string
		if err := rows.Scan(&bid); err != nil {
			_ = rows.Close()
			return err
		}
		if bid = strings.TrimSpace(bid); bid != "" {
			botIDs = append(botIDs, bid)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, botID := range botIDs {
		var msgUID, createdAt string
		err := tx.QueryRow(`
			SELECT msg_uid, created_at
			FROM messages
			WHERE bot_id = ? AND role != 'internal'
			ORDER BY created_at DESC, id DESC
			LIMIT 1
		`, botID).Scan(&msgUID, &createdAt)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		normTS := NormalizeTimestampUTC(createdAt)
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO bot_read_state(
				bot_id, last_read_at, last_read_msg_id,
				manual_unread, manual_unread_at, updated_at, origin_host
			) VALUES (?, ?, ?, 0, '', ?, '')
		`, botID, normTS, strings.TrimSpace(msgUID), normTS); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, '1')`, metaKeyMigrationBackfillBotReadState); err != nil {
		return err
	}
	return tx.Commit()
}

func bumpTimestampStrictlyAfter(now time.Time, floors ...string) string {
	best := now.UTC()
	for _, raw := range floors {
		s := NormalizeTimestampUTC(raw)
		if s == "" {
			continue
		}
		if t, ok := parseFixedUTC(s); ok && !best.After(t) {
			best = t.Add(time.Nanosecond)
		}
	}
	return formatFixedUTC(best)
}

func readStatePairGreater(aAt, aMsg, bAt, bMsg string) bool {
	if aAt != bAt {
		return aAt > bAt
	}
	return aMsg > bMsg
}

func normalizeBotReadState(st BotReadState) BotReadState {
	st.BotID = strings.TrimSpace(st.BotID)
	st.LastReadAt = NormalizeTimestampUTC(st.LastReadAt)
	st.LastReadMsgID = strings.TrimSpace(st.LastReadMsgID)
	st.ManualUnreadAt = NormalizeTimestampUTC(st.ManualUnreadAt)
	st.UpdatedAt = NormalizeTimestampUTC(st.UpdatedAt)
	st.OriginHost = strings.TrimSpace(st.OriginHost)
	if st.ManualUnreadAt != "" {
		st.ManualUnread = st.ManualUnreadAt > st.UpdatedAt
	} else {
		st.ManualUnread = false
	}
	return st
}

func mergeBotReadStateValues(cur BotReadState, hasCur bool, in BotReadState) (BotReadState, bool) {
	in = normalizeBotReadState(in)
	if !hasCur {
		return in, true
	}
	cur = normalizeBotReadState(cur)
	merged := cur
	if readStatePairGreater(in.LastReadAt, in.LastReadMsgID, cur.LastReadAt, cur.LastReadMsgID) {
		merged.LastReadAt = in.LastReadAt
		merged.LastReadMsgID = in.LastReadMsgID
	}
	if in.UpdatedAt > cur.UpdatedAt {
		merged.UpdatedAt = in.UpdatedAt
		if in.OriginHost != "" {
			merged.OriginHost = in.OriginHost
		}
	}
	if in.ManualUnreadAt > cur.ManualUnreadAt {
		merged.ManualUnreadAt = in.ManualUnreadAt
		if in.ManualUnreadAt > merged.UpdatedAt && in.OriginHost != "" {
			merged.OriginHost = in.OriginHost
		}
	}
	merged.ManualUnread = merged.ManualUnreadAt != "" && merged.ManualUnreadAt > merged.UpdatedAt
	changed := merged.LastReadAt != cur.LastReadAt ||
		merged.LastReadMsgID != cur.LastReadMsgID ||
		merged.ManualUnread != cur.ManualUnread ||
		merged.ManualUnreadAt != cur.ManualUnreadAt ||
		merged.UpdatedAt != cur.UpdatedAt
	return merged, changed
}

func (s *Store) readStateVersionsLocked(botID string) (globalVer, botVer uint64) {
	globalVer = s.readStateVer.Load()
	if s.readStateBotVer != nil {
		botVer = s.readStateBotVer[botID]
	}
	return globalVer, botVer
}

func (s *Store) invalidateReadStateCache(botID string) {
	if s == nil {
		return
	}
	s.readStateMu.Lock()
	if botID == "" {
		s.readStateVer.Add(1)
		clear(s.unreadSummaryCache)
		clear(s.readStateBotVer)
	} else {
		if s.readStateBotVer == nil {
			s.readStateBotVer = make(map[string]uint64, 16)
		}
		s.readStateBotVer[botID]++
		delete(s.unreadSummaryCache, botID)
	}
	s.readStateMu.Unlock()
}

const getBotReadStateSQL = `
		SELECT bot_id, last_read_at, last_read_msg_id, manual_unread, manual_unread_at, updated_at, origin_host
		FROM bot_read_state
		WHERE bot_id = ?
		LIMIT 1
	`

const upsertBotReadStateSQL = `
		INSERT INTO bot_read_state(
			bot_id, last_read_at, last_read_msg_id,
			manual_unread, manual_unread_at, updated_at, origin_host
		) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(bot_id) DO UPDATE SET
			last_read_at     = excluded.last_read_at,
			last_read_msg_id = excluded.last_read_msg_id,
			manual_unread    = excluded.manual_unread,
			manual_unread_at = excluded.manual_unread_at,
			updated_at       = excluded.updated_at,
			origin_host      = excluded.origin_host
	`

func (s *Store) getBotReadStateLocked(botID string) (BotReadState, bool, error) {
	var st BotReadState
	var manualInt int
	var row *sql.Row
	if ps := s.getLazyStmt(lazyStmtGetBotReadStateWrite); ps != nil {
		row = ps.QueryRow(botID)
	} else {
		row = s.db.QueryRow(getBotReadStateSQL, botID)
	}
	err := row.Scan(&st.BotID, &st.LastReadAt, &st.LastReadMsgID, &manualInt, &st.ManualUnreadAt, &st.UpdatedAt, &st.OriginHost)
	if errors.Is(err, sql.ErrNoRows) {
		return BotReadState{}, false, nil
	}
	if err != nil {
		return BotReadState{}, false, err
	}
	st.ManualUnread = manualInt != 0
	return normalizeBotReadState(st), true, nil
}

func (s *Store) GetBotReadState(botID string) (BotReadState, bool, error) {
	if s == nil || s.reader() == nil {
		return BotReadState{}, false, nil
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return BotReadState{}, false, nil
	}
	var st BotReadState
	var manualInt int
	var row *sql.Row
	if ps := s.getLazyStmt(lazyStmtGetBotReadState); ps != nil {
		row = ps.QueryRow(botID)
	} else {
		row = s.reader().QueryRow(getBotReadStateSQL, botID)
	}
	err := row.Scan(&st.BotID, &st.LastReadAt, &st.LastReadMsgID, &manualInt, &st.ManualUnreadAt, &st.UpdatedAt, &st.OriginHost)
	if errors.Is(err, sql.ErrNoRows) {
		return BotReadState{}, false, nil
	}
	if err != nil {
		return BotReadState{}, false, err
	}
	st.ManualUnread = manualInt != 0
	return normalizeBotReadState(st), true, nil
}

func getBotReadStateTx(tx *sql.Tx, botID string) (BotReadState, bool, error) {
	var st BotReadState
	var manualInt int
	err := tx.QueryRow(`
		SELECT bot_id, last_read_at, last_read_msg_id, manual_unread, manual_unread_at, updated_at, origin_host
		FROM bot_read_state
		WHERE bot_id = ?
		LIMIT 1
	`, botID).Scan(&st.BotID, &st.LastReadAt, &st.LastReadMsgID, &manualInt, &st.ManualUnreadAt, &st.UpdatedAt, &st.OriginHost)
	if errors.Is(err, sql.ErrNoRows) {
		return BotReadState{}, false, nil
	}
	if err != nil {
		return BotReadState{}, false, err
	}
	st.ManualUnread = manualInt != 0
	return normalizeBotReadState(st), true, nil
}

func upsertBotReadStateTx(tx *sql.Tx, st BotReadState) error {
	manualInt := 0
	if st.ManualUnread {
		manualInt = 1
	}
	_, err := tx.Exec(`
		INSERT INTO bot_read_state(
			bot_id, last_read_at, last_read_msg_id,
			manual_unread, manual_unread_at, updated_at, origin_host
		) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(bot_id) DO UPDATE SET
			last_read_at     = excluded.last_read_at,
			last_read_msg_id = excluded.last_read_msg_id,
			manual_unread    = excluded.manual_unread,
			manual_unread_at = excluded.manual_unread_at,
			updated_at       = excluded.updated_at,
			origin_host      = excluded.origin_host
	`, st.BotID, st.LastReadAt, st.LastReadMsgID, manualInt, st.ManualUnreadAt, st.UpdatedAt, st.OriginHost)
	return err
}

func FormatBotReadStateCursor(ts, botID string) string {
	norm := NormalizeTimestampUTC(ts)
	id := strings.TrimSpace(botID)
	if norm == "" && id == "" {
		return ""
	}
	return norm + "|" + id
}

func ParseBotReadStateCursor(cursor string) (ts, botID string, hasKey bool) {
	c := strings.TrimSpace(cursor)
	if c == "" {
		return "", "", false
	}
	if tsPart, idPart, ok := strings.Cut(c, "|"); ok {
		return NormalizeTimestampUTC(tsPart), strings.TrimSpace(idPart), true
	}
	return NormalizeTimestampUTC(c), "", false
}

func CompareBotReadStateCursor(a, b string) int {
	tsA, idA, _ := ParseBotReadStateCursor(a)
	tsB, idB, _ := ParseBotReadStateCursor(b)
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

// ExportBotReadStatesSinceExcludingOrigin exports bot_read_state rows modified
// after afterCursor, skipping rows originated by excludeOriginHost while still
// advancing the returned cursor to prevent re-scanning unchanged rows.
func (s *Store) ExportBotReadStatesSinceExcludingOrigin(afterCursor string, limit int, excludeOriginHost string) ([]BotReadState, string, error) {
	if s == nil || s.reader() == nil {
		return nil, afterCursor, nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	afterTS, afterBotID, hasKey := ParseBotReadStateCursor(afterCursor)
	excludeOrigin := strings.TrimSpace(excludeOriginHost)

	tx, err := s.reader().Begin()
	if err != nil {
		return nil, afterCursor, err
	}
	defer func() { _ = tx.Rollback() }()

	var maxTS, maxBotID string
	if err := tx.QueryRow(`
		SELECT MAX(updated_at, manual_unread_at, last_read_at), bot_id
		FROM bot_read_state
		WHERE bot_id != ''
		ORDER BY MAX(updated_at, manual_unread_at, last_read_at) DESC, bot_id DESC
		LIMIT 1
	`).Scan(&maxTS, &maxBotID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, afterCursor, nil
		}
		return nil, afterCursor, err
	}
	maxTS = NormalizeTimestampUTC(maxTS)
	maxCursor := FormatBotReadStateCursor(maxTS, maxBotID)
	if afterCursor != "" && CompareBotReadStateCursor(maxCursor, afterCursor) <= 0 {
		return nil, afterCursor, nil
	}

	conds := []string{`bot_id != ''`}
	var args []any
	if afterCursor != "" {
		if hasKey {
			conds = append(conds, `(MAX(updated_at, manual_unread_at, last_read_at), bot_id) > (?, ?)`)
			args = append(args, afterTS, afterBotID)
		} else {
			conds = append(conds, `MAX(updated_at, manual_unread_at, last_read_at) > ?`)
			args = append(args, afterTS)
		}
	}
	conds = append(conds, `(MAX(updated_at, manual_unread_at, last_read_at), bot_id) <= (?, ?)`)
	args = append(args, maxTS, maxBotID)
	if excludeOrigin != "" {
		conds = append(conds, `LOWER(TRIM(origin_host)) != LOWER(?)`)
		args = append(args, excludeOrigin)
	}
	args = append(args, limit)

	rows, err := tx.Query(`
		SELECT bot_id, last_read_at, last_read_msg_id, manual_unread, manual_unread_at, updated_at, origin_host,
		       MAX(updated_at, manual_unread_at, last_read_at) AS eff_ts
		FROM bot_read_state
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY MAX(updated_at, manual_unread_at, last_read_at) ASC, bot_id ASC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, afterCursor, err
	}
	defer rows.Close()

	var (
		out      []BotReadState
		lastTS   string
		lastBot  string
	)
	for rows.Next() {
		var st BotReadState
		var manualInt int
		var effTS string
		if err := rows.Scan(&st.BotID, &st.LastReadAt, &st.LastReadMsgID, &manualInt, &st.ManualUnreadAt, &st.UpdatedAt, &st.OriginHost, &effTS); err != nil {
			return nil, afterCursor, err
		}
		st.ManualUnread = manualInt != 0
		st = normalizeBotReadState(st)
		out = append(out, st)
		lastTS = NormalizeTimestampUTC(effTS)
		lastBot = st.BotID
	}
	if err := rows.Err(); err != nil {
		return nil, afterCursor, err
	}
	if len(out) < limit {
		return out, maxCursor, nil
	}
	return out, FormatBotReadStateCursor(lastTS, lastBot), nil
}

func (s *Store) importBotReadStatesTx(tx *sql.Tx, states []BotReadState) ([]string, error) {
	if len(states) == 0 {
		return nil, nil
	}
	var getStmt, upsertStmt *sql.Stmt
	if len(states) > 1 {
		if ps := s.getCachedLazyStmt(lazyStmtGetBotReadStateWrite); ps != nil {
			getStmt = tx.Stmt(ps)
		} else if p, err := tx.Prepare(getBotReadStateSQL); err == nil {
			getStmt = p
		}
		if getStmt != nil {
			defer getStmt.Close()
		}
		if ps := s.getCachedLazyStmt(lazyStmtUpsertBotReadState); ps != nil {
			upsertStmt = tx.Stmt(ps)
		} else if p, err := tx.Prepare(upsertBotReadStateSQL); err == nil {
			upsertStmt = p
		}
		if upsertStmt != nil {
			defer upsertStmt.Close()
		}
	}
	seen := make(map[string]struct{}, len(states))
	var changedBots []string
	for _, in := range states {
		in.BotID = strings.TrimSpace(in.BotID)
		if in.BotID == "" {
			continue
		}
		var (
			cur    BotReadState
			hasCur bool
			err    error
		)
		if getStmt != nil {
			var manualInt int
			qErr := getStmt.QueryRow(in.BotID).Scan(&cur.BotID, &cur.LastReadAt, &cur.LastReadMsgID, &manualInt, &cur.ManualUnreadAt, &cur.UpdatedAt, &cur.OriginHost)
			if errors.Is(qErr, sql.ErrNoRows) {
				hasCur = false
			} else if qErr != nil {
				return nil, qErr
			} else {
				cur.ManualUnread = manualInt != 0
				cur = normalizeBotReadState(cur)
				hasCur = true
			}
		} else {
			cur, hasCur, err = getBotReadStateTx(tx, in.BotID)
			if err != nil {
				return nil, err
			}
		}
		merged, changed := mergeBotReadStateValues(cur, hasCur, in)
		if !changed {
			continue
		}
		if upsertStmt != nil {
			manualInt := 0
			if merged.ManualUnread {
				manualInt = 1
			}
			if _, err = upsertStmt.Exec(merged.BotID, merged.LastReadAt, merged.LastReadMsgID, manualInt, merged.ManualUnreadAt, merged.UpdatedAt, merged.OriginHost); err != nil {
				return nil, err
			}
		} else if err := upsertBotReadStateTx(tx, merged); err != nil {
			return nil, err
		}
		if _, dup := seen[in.BotID]; !dup {
			seen[in.BotID] = struct{}{}
			changedBots = append(changedBots, in.BotID)
		}
	}
	return changedBots, nil
}

func (s *Store) upsertBotReadStateLocked(st BotReadState) error {
	manualInt := 0
	if st.ManualUnread {
		manualInt = 1
	}
	if ps := s.getLazyStmt(lazyStmtUpsertBotReadState); ps != nil {
		_, err := ps.Exec(st.BotID, st.LastReadAt, st.LastReadMsgID, manualInt, st.ManualUnreadAt, st.UpdatedAt, st.OriginHost)
		return err
	}
	_, err := s.db.Exec(upsertBotReadStateSQL, st.BotID, st.LastReadAt, st.LastReadMsgID, manualInt, st.ManualUnreadAt, st.UpdatedAt, st.OriginHost)
	return err
}

// MarkBotRead advances the bot's human read cursor monotonically and clears any
// manual unread flag. When both lastReadMsgID and lastReadAt are empty, the
// server resolves the latest visible message for botID to avoid client clock skew.
func (s *Store) MarkBotRead(botID, lastReadMsgID, lastReadAt, originHost string) (BotReadState, bool, error) {
	if s == nil || s.db == nil {
		return BotReadState{}, false, nil
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return BotReadState{}, false, nil
	}
	lastReadMsgID = strings.TrimSpace(lastReadMsgID)
	lastReadAt = NormalizeTimestampUTC(lastReadAt)
	originHost = strings.TrimSpace(originHost)

	s.readStateWriteMu.Lock()
	defer s.readStateWriteMu.Unlock()

	cur, hasCur, err := s.getBotReadStateLocked(botID)
	if err != nil {
		return BotReadState{}, false, err
	}

	if lastReadMsgID != "" && lastReadAt == "" {
		var msgTS string
		var row *sql.Row
		if ps := s.getLazyStmt(lazyStmtGetVisibleMessageCreatedAt); ps != nil {
			row = ps.QueryRow(botID, lastReadMsgID)
		} else {
			row = s.db.QueryRow(`
			SELECT created_at FROM messages
			WHERE bot_id = ? AND msg_uid = ? AND role != 'internal'
			LIMIT 1
		`, botID, lastReadMsgID)
		}
		if qErr := row.Scan(&msgTS); qErr == nil {
			lastReadAt = NormalizeTimestampUTC(msgTS)
		}
	}
	if lastReadMsgID == "" && lastReadAt == "" {
		var latestUID, latestTS string
		var row *sql.Row
		if ps := s.getLazyStmt(lazyStmtLatestVisibleMessageUIDAndCreatedAt); ps != nil {
			row = ps.QueryRow(botID)
		} else {
			row = s.db.QueryRow(`
			SELECT msg_uid, created_at
			FROM messages
			WHERE bot_id = ? AND role != 'internal'
			ORDER BY created_at DESC, id DESC
			LIMIT 1
		`, botID)
		}
		qErr := row.Scan(&latestUID, &latestTS)
		if qErr == nil {
			lastReadMsgID = strings.TrimSpace(latestUID)
			lastReadAt = NormalizeTimestampUTC(latestTS)
		} else if !errors.Is(qErr, sql.ErrNoRows) {
			return BotReadState{}, false, qErr
		}
	}

	updatedAt := bumpTimestampStrictlyAfter(time.Now().UTC(), cur.UpdatedAt, cur.ManualUnreadAt)
	if lastReadAt == "" {
		lastReadAt = updatedAt
	}
	in := BotReadState{
		BotID:          botID,
		LastReadAt:     lastReadAt,
		LastReadMsgID:  lastReadMsgID,
		ManualUnread:   false,
		ManualUnreadAt: cur.ManualUnreadAt,
		UpdatedAt:      updatedAt,
		OriginHost:     originHost,
	}
	merged, changed := mergeBotReadStateValues(cur, hasCur, in)
	if !changed {
		return merged, false, nil
	}
	if err := s.upsertBotReadStateLocked(merged); err != nil {
		return BotReadState{}, false, err
	}
	s.invalidateReadStateCache(botID)
	return merged, true, nil
}

// MarkBotManualUnread sets the manual unread flag without regressing last_read_at.
func (s *Store) MarkBotManualUnread(botID, originHost string) (BotReadState, bool, error) {
	if s == nil || s.db == nil {
		return BotReadState{}, false, nil
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return BotReadState{}, false, nil
	}
	originHost = strings.TrimSpace(originHost)

	s.readStateWriteMu.Lock()
	defer s.readStateWriteMu.Unlock()

	cur, hasCur, err := s.getBotReadStateLocked(botID)
	if err != nil {
		return BotReadState{}, false, err
	}
	manualAt := bumpTimestampStrictlyAfter(time.Now().UTC(), cur.UpdatedAt, cur.ManualUnreadAt)
	in := BotReadState{
		BotID:          botID,
		LastReadAt:     cur.LastReadAt,
		LastReadMsgID:  cur.LastReadMsgID,
		ManualUnread:   true,
		ManualUnreadAt: manualAt,
		UpdatedAt:      cur.UpdatedAt,
		OriginHost:     originHost,
	}
	merged, changed := mergeBotReadStateValues(cur, hasCur, in)
	if !changed {
		return merged, false, nil
	}
	if err := s.upsertBotReadStateLocked(merged); err != nil {
		return BotReadState{}, false, err
	}
	s.invalidateReadStateCache(botID)
	return merged, true, nil
}

// MergeBotReadState merges a replicated BotReadState using monotonic max-merge
// on (last_read_at, last_read_msg_id) and LWW on (updated_at, manual_unread_at).
func (s *Store) MergeBotReadState(in BotReadState) (BotReadState, bool, error) {
	if s == nil || s.db == nil {
		return BotReadState{}, false, nil
	}
	in.BotID = strings.TrimSpace(in.BotID)
	if in.BotID == "" {
		return BotReadState{}, false, nil
	}

	s.readStateWriteMu.Lock()
	defer s.readStateWriteMu.Unlock()

	cur, hasCur, err := s.getBotReadStateLocked(in.BotID)
	if err != nil {
		return BotReadState{}, false, err
	}
	merged, changed := mergeBotReadStateValues(cur, hasCur, in)
	if !changed {
		return merged, false, nil
	}
	if err := s.upsertBotReadStateLocked(merged); err != nil {
		return BotReadState{}, false, err
	}
	s.invalidateReadStateCache(in.BotID)
	return merged, true, nil
}

// GetBotUnreadSummary computes (with versioned in-memory caching) the bot's
// read watermark, unread count (capped at 100), first unread message UID, and
// manual unread flag. Only visible non-user roles count toward unreadCount.
func (s *Store) GetBotUnreadSummary(botID string) (BotUnreadSummary, error) {
	botID = strings.TrimSpace(botID)
	if s == nil || s.reader() == nil || botID == "" {
		return BotUnreadSummary{BotID: botID}, nil
	}
	_, msgVer := s.BotMessageVersion(botID)
	s.readStateMu.RLock()
	globalReadVer, botReadVer := s.readStateVersionsLocked(botID)
	if ent, ok := s.unreadSummaryCache[botID]; ok && ent.msgVer == msgVer && ent.globalReadVer == globalReadVer && ent.botReadVer == botReadVer {
		s.readStateMu.RUnlock()
		return ent.summary, nil
	}
	s.readStateMu.RUnlock()

	st, hasState, err := s.GetBotReadState(botID)
	if err != nil {
		return BotUnreadSummary{}, err
	}
	summary := BotUnreadSummary{
		BotID:         botID,
		LastReadAt:    st.LastReadAt,
		LastReadMsgID: st.LastReadMsgID,
		ManualUnread:  st.ManualUnread,
	}

	var rows *sql.Rows
	if !hasState || st.LastReadAt == "" {
		rows, err = s.reader().Query(`
			SELECT msg_uid, created_at
			FROM messages
			WHERE bot_id = ?
			  AND role != 'internal'
			  AND role IN ('assistant', 'stage', 'card', 'bot_in', 'bot_out')
			ORDER BY created_at ASC, id ASC
			LIMIT ?
		`, botID, maxUnreadCountCap)
	} else {
		// Include role != 'internal' so SQLite matches partial index idx_messages_bot_created.
		rows, err = s.reader().Query(`
			SELECT msg_uid, created_at
			FROM messages
			WHERE bot_id = ?
			  AND role != 'internal'
			  AND role IN ('assistant', 'stage', 'card', 'bot_in', 'bot_out')
			  AND created_at >= ?
			ORDER BY created_at ASC, id ASC
			LIMIT ?
		`, botID, st.LastReadAt, maxUnreadCountCap+8)
	}
	if err != nil {
		return BotUnreadSummary{}, err
	}
	defer rows.Close()

	count := 0
	firstUnread := ""
	for rows.Next() {
		var uid, createdAt string
		if err := rows.Scan(&uid, &createdAt); err != nil {
			return BotUnreadSummary{}, err
		}
		if hasState && st.LastReadAt != "" {
			if createdAt < st.LastReadAt {
				continue
			}
			if createdAt == st.LastReadAt && (st.LastReadMsgID == "" || uid <= st.LastReadMsgID) {
				continue
			}
		}
		if firstUnread == "" {
			firstUnread = uid
		}
		count++
		if count >= maxUnreadCountCap {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return BotUnreadSummary{}, err
	}
	summary.UnreadCount = count
	summary.FirstUnreadMsgID = firstUnread

	_, msgVerAfter := s.BotMessageVersion(botID)
	s.readStateMu.Lock()
	globalReadVerAfter, botReadVerAfter := s.readStateVersionsLocked(botID)
	if msgVerAfter == msgVer && globalReadVerAfter == globalReadVer && botReadVerAfter == botReadVer {
		if s.unreadSummaryCache == nil {
			s.unreadSummaryCache = make(map[string]unreadSummaryCacheEntry, 16)
		}
		s.unreadSummaryCache[botID] = unreadSummaryCacheEntry{
			msgVer:        msgVer,
			globalReadVer: globalReadVer,
			botReadVer:    botReadVer,
			summary:       summary,
		}
	}
	s.readStateMu.Unlock()
	return summary, nil
}

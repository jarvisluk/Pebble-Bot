package state

import (
	"database/sql"
	"sort"
	"strings"
	"time"
)

const (
	activeSessionOrderSQL = `CASE WHEN turn_count > 0 THEN 1 ELSE 0 END DESC, last_active_at DESC, turn_count DESC, created_at DESC, id DESC`

	runtimeSessionOrderSQL = `CASE WHEN status = 'active' THEN 1 ELSE 0 END DESC, last_active_at DESC, created_at DESC, id DESC`

	metaKeyMigrationSessionsNormTS = "migration_sessions_norm_ts_v1"
)

type activeSessionCand struct {
	id           string
	turnCount    int
	createdAt    string
	lastActiveAt string
	hasInFlight  bool
	localWarm    bool
	lastHost     string
}

func isBetterActiveSession(a, b activeSessionCand) bool {
	if a.hasInFlight != b.hasInFlight {
		return a.hasInFlight
	}
	aHasTurns := a.turnCount > 0
	bHasTurns := b.turnCount > 0
	if aHasTurns != bHasTurns {
		return aHasTurns
	}
	if a.lastActiveAt != b.lastActiveAt {
		return a.lastActiveAt > b.lastActiveAt
	}
	if a.localWarm != b.localWarm {
		return a.localWarm
	}
	if a.turnCount != b.turnCount {
		return a.turnCount > b.turnCount
	}
	if a.createdAt != b.createdAt {
		return a.createdAt > b.createdAt
	}
	return a.id > b.id
}

func bumpTimestampUTCBy1ns(ts string) string {
	norm := NormalizeTimestampUTC(ts)
	if norm == "" {
		return ""
	}
	parsed, err := time.Parse(time.RFC3339Nano, norm)
	if err != nil {
		return norm
	}
	return formatFixedUTC(parsed.Add(time.Nanosecond))
}

func supersededEndedAt(winnerLastActive, loserCreated, loserLastActive, now string) string {
	wTS := NormalizeTimestampUTC(winnerLastActive)
	lCreated := NormalizeTimestampUTC(loserCreated)
	lLast := NormalizeTimestampUTC(loserLastActive)

	loserWatermark := lCreated
	if lLast > loserWatermark {
		loserWatermark = lLast
	}

	ended := wTS
	if loserWatermark > ended {
		ended = loserWatermark
	}
	if ended == "" {
		ended = NormalizeTimestampUTC(now)
	}
	if loserWatermark != "" && ended <= loserWatermark {
		if bumped := bumpTimestampUTCBy1ns(loserWatermark); bumped != "" {
			ended = bumped
		}
	}
	return ended
}

func reconcileActiveSessionsTx(tx *sql.Tx, botID, now string) (int, error) {
	return reconcileActiveSessionsTxWithGuard(tx, botID, now, nil)
}

func reconcileActiveSessionsTxWithGuard(tx *sql.Tx, botID, now string, isProtected func(string) bool) (int, error) {
	botID = strings.TrimSpace(botID)
	if tx == nil || botID == "" {
		return 0, nil
	}
	// Fast path: 99%+ of bots have at most 1 active session; skip meta & correlated subqueries.
	var activeCount int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM (SELECT 1 FROM sessions WHERE bot_id = ? AND status = 'active' LIMIT 2)`, botID).Scan(&activeCount); err != nil {
		return 0, err
	}
	if activeCount <= 1 {
		return 0, nil
	}
	var localHostID string
	_ = tx.QueryRow(`SELECT value FROM meta WHERE key = 'sync_host_id'`).Scan(&localHostID)
	localHostID = strings.TrimSpace(localHostID)

	rows, err := tx.Query(`
		SELECT s.id, s.turn_count, s.created_at, s.last_active_at,
		       s.runtime_session_id,
		       EXISTS(
		           SELECT 1 FROM inflight_runs r
		           WHERE r.session_id = s.id AND r.status = ?
		       ) AS has_inflight,
		       EXISTS(
		           SELECT 1 FROM harness_bindings b
		           WHERE b.owner_kind = ? AND b.owner_id = s.id AND b.runtime_session_id != ''
		       ) AS has_local_binding,
		       COALESCE(
		           (SELECT m.origin_host FROM messages m
		            WHERE m.session_id = s.id
		              AND m.origin_host != ''
		              AND m.role IN ('assistant', 'internal')
		              AND m.sender NOT LIKE 'routine:%'
		              AND m.sender NOT LIKE 'task:%'
		              AND (m.input_tokens > 0 OR m.output_tokens > 0 OR m.cache_read_tokens > 0 OR m.cache_write_tokens > 0 OR m.context_tokens > 0 OR m.duration_ms > 0)
		            ORDER BY m.created_at DESC, m.id DESC
		            LIMIT 1),
		           (SELECT b.host_id FROM harness_bindings b
		            WHERE b.owner_kind = ? AND b.owner_id = s.id AND b.host_id != ''
		            ORDER BY b.updated_at DESC
		            LIMIT 1),
		           ''
		       ) AS last_host
		FROM sessions s
		WHERE s.bot_id = ? AND s.status = 'active'
	`, InFlightStatusRunning, HarnessBindingOwnerSession, HarnessBindingOwnerSession, botID)
	if err != nil {
		return 0, err
	}
	var cands []activeSessionCand
	for rows.Next() {
		var c activeSessionCand
		var rawCreated, rawLast, runtimeID, lastHost string
		var hasInFlightInt, hasLocalBindingInt int
		if err := rows.Scan(&c.id, &c.turnCount, &rawCreated, &rawLast, &runtimeID, &hasInFlightInt, &hasLocalBindingInt, &lastHost); err != nil {
			_ = rows.Close()
			return 0, err
		}
		c.createdAt = NormalizeTimestampUTC(rawCreated)
		c.lastActiveAt = NormalizeTimestampUTC(rawLast)
		if c.lastActiveAt == "" {
			c.lastActiveAt = c.createdAt
		}
		c.hasInFlight = hasInFlightInt != 0 || (isProtected != nil && isProtected(c.id))
		c.localWarm = strings.TrimSpace(runtimeID) != "" || hasLocalBindingInt != 0
		c.lastHost = strings.TrimSpace(lastHost)
		cands = append(cands, c)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	_ = rows.Close()

	if len(cands) <= 1 {
		return 0, nil
	}

	sort.Slice(cands, func(i, j int) bool {
		return isBetterActiveSession(cands[i], cands[j])
	})

	winner := cands[0]
	superseded := 0
	for _, loser := range cands[1:] {
		// Hard invariant: never supersede an active session with an in-flight local turn.
		if loser.hasInFlight {
			continue
		}
		ended := supersededEndedAt(winner.lastActiveAt, loser.createdAt, loser.lastActiveAt, now)
		res, err := tx.Exec(`
			UPDATE sessions
			SET status = 'superseded', ended_at = ?
			WHERE id = ? AND status = 'active'
		`, ended, loser.id)
		if err != nil {
			return superseded, err
		}
		if n, err := res.RowsAffected(); err == nil && n > 0 {
			superseded += int(n)
			// Keep loser's harness_bindings intact and mark the remote winner so the
			// next turn on this host records cross_host_superseded as its cold reason.
			// Compare last execution host_id/origin_host against localHostID to handle
			// 3-host topologies where neither loser nor winner may be locally warm.
			isCrossHost := false
			if localHostID != "" && winner.lastHost != "" {
				isCrossHost = !strings.EqualFold(winner.lastHost, localHostID) && (loser.localWarm || loser.lastHost != "" || loser.turnCount > 0)
			} else {
				isCrossHost = loser.localWarm && !winner.localWarm
			}
			if isCrossHost {
				if err := setPendingColdReasonTx(tx, botID, winner.id, ColdReasonCrossHostSuperseded); err != nil {
					return superseded, err
				}
			}
		}
	}
	return superseded, nil
}

func normalizeLegacySessionTimestamps(db *sql.DB) error {
	if hasMetaMarker(db, metaKeyMigrationSessionsNormTS) {
		return nil
	}
	if !tableHasAnyRow(db, "sessions") {
		return nil
	}
	rows, err := db.Query(`
		SELECT id, created_at, last_active_at, ended_at
		FROM sessions
		WHERE LENGTH(created_at) != ?
		   OR LENGTH(last_active_at) != ?
		   OR (ended_at != '' AND LENGTH(ended_at) != ?)
	`, len(FixedWidthUTCFormat), len(FixedWidthUTCFormat), len(FixedWidthUTCFormat))
	if err != nil {
		return err
	}
	type tsRow struct {
		id, createdAt, lastActiveAt, endedAt string
	}
	var updates []tsRow
	for rows.Next() {
		var r tsRow
		if err := rows.Scan(&r.id, &r.createdAt, &r.lastActiveAt, &r.endedAt); err != nil {
			_ = rows.Close()
			return err
		}
		nc := NormalizeTimestampUTC(r.createdAt)
		nl := NormalizeTimestampUTC(r.lastActiveAt)
		ne := NormalizeTimestampUTC(r.endedAt)
		if nc != r.createdAt || nl != r.lastActiveAt || ne != r.endedAt {
			updates = append(updates, tsRow{id: r.id, createdAt: nc, lastActiveAt: nl, endedAt: ne})
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if len(updates) == 0 {
		return setMetaMarker(db, metaKeyMigrationSessionsNormTS)
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`UPDATE sessions SET created_at = ?, last_active_at = ?, ended_at = ? WHERE id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, u := range updates {
		if _, err := stmt.Exec(u.createdAt, u.lastActiveAt, u.endedAt, u.id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES (?, '1')`, metaKeyMigrationSessionsNormTS); err != nil {
		return err
	}
	return tx.Commit()
}

func reconcileDuplicateActiveSessions(db *sql.DB) error {
	rows, err := db.Query(`
		SELECT bot_id
		FROM sessions
		WHERE status = 'active'
		GROUP BY bot_id
		HAVING COUNT(*) > 1
	`)
	if err != nil {
		return err
	}
	var botIDs []string
	for rows.Next() {
		var botID string
		if err := rows.Scan(&botID); err != nil {
			_ = rows.Close()
			return err
		}
		if strings.TrimSpace(botID) != "" {
			botIDs = append(botIDs, botID)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if len(botIDs) == 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := formatFixedUTC(time.Now())
	for _, botID := range botIDs {
		if _, err := reconcileActiveSessionsTx(tx, botID, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) LatestSessionWarmTurn(sessionID string) (originHost string, executedAt string, contextTokens int, ok bool) {
	if s == nil || s.reader() == nil {
		return "", "", 0, false
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return "", "", 0, false
	}
	err := s.reader().QueryRow(`
		SELECT origin_host, created_at, COALESCE(context_tokens, 0)
		FROM messages
		WHERE session_id = ?
		  AND origin_host != ''
		  AND role IN ('assistant', 'internal')
		  AND sender NOT LIKE 'routine:%'
		  AND sender NOT LIKE 'task:%'
		  AND (input_tokens > 0 OR output_tokens > 0 OR cache_read_tokens > 0 OR cache_write_tokens > 0 OR context_tokens > 0 OR duration_ms > 0)
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, sessionID).Scan(&originHost, &executedAt, &contextTokens)
	if err != nil {
		return "", "", 0, false
	}
	originHost = strings.TrimSpace(originHost)
	executedAt = NormalizeTimestampUTC(executedAt)
	if originHost == "" || executedAt == "" {
		return "", "", 0, false
	}
	if contextTokens < 0 {
		contextTokens = 0
	}
	return originHost, executedAt, contextTokens, true
}

func (s *Store) LatestSessionWarmHost(sessionID string) (originHost string, executedAt string, ok bool) {
	originHost, executedAt, _, ok = s.LatestSessionWarmTurn(sessionID)
	return originHost, executedAt, ok
}

package state

import (
	"database/sql"
	"strings"
	"time"
)

const (
	BotHostAffinitySourceTurn        = "turn"
	BotHostAffinitySourceManual      = "manual"
	BotHostAffinitySourceManualReset = "manual_reset"
)

type BotHostAffinity struct {
	BotID     string `json:"botId"`
	HostID    string `json:"hostId,omitempty"`
	LastRunAt string `json:"lastRunAt,omitempty"`
	Source    string `json:"source,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

func (s *Store) GetBotHostAffinity(botID string) (BotHostAffinity, bool, error) {
	if s == nil || s.reader() == nil {
		return BotHostAffinity{}, false, nil
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return BotHostAffinity{}, false, nil
	}
	cached, ver, hit := s.hostAffinityCache.get(botID)
	if hit {
		return cached.val, cached.ok, nil
	}
	var rec BotHostAffinity
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtGetBotHostAffinity); st != nil {
		row = st.QueryRow(botID)
	} else {
		row = s.reader().QueryRow(`
			SELECT bot_id, host_id, last_run_at, source, updated_at
			FROM bot_host_affinity
			WHERE bot_id = ?
		`, botID)
	}
	err := row.Scan(&rec.BotID, &rec.HostID, &rec.LastRunAt, &rec.Source, &rec.UpdatedAt)
	if err == sql.ErrNoRows {
		s.hostAffinityCache.put(botID, ver, optVal[BotHostAffinity]{}, 128)
		return BotHostAffinity{}, false, nil
	}
	if err != nil {
		return BotHostAffinity{}, false, err
	}
	rec.BotID = strings.TrimSpace(rec.BotID)
	rec.HostID = strings.TrimSpace(rec.HostID)
	rec.LastRunAt = NormalizeTimestampUTC(rec.LastRunAt)
	rec.Source = strings.TrimSpace(rec.Source)
	rec.UpdatedAt = NormalizeTimestampUTC(rec.UpdatedAt)
	s.hostAffinityCache.put(botID, ver, optVal[BotHostAffinity]{val: rec, ok: true}, 128)
	return rec, true, nil
}

func (s *Store) UpsertBotHostAffinity(rec BotHostAffinity) (bool, error) {
	if s == nil || s.db == nil {
		return false, nil
	}
	rec.BotID = strings.TrimSpace(rec.BotID)
	if rec.BotID == "" {
		return false, nil
	}
	rec.HostID = strings.TrimSpace(rec.HostID)
	rec.Source = strings.TrimSpace(rec.Source)
	now := formatFixedUTC(time.Now().UTC())
	rec.UpdatedAt = NormalizeTimestampUTC(rec.UpdatedAt)
	if rec.UpdatedAt == "" {
		rec.UpdatedAt = now
	}
	rec.LastRunAt = NormalizeTimestampUTC(rec.LastRunAt)
	if rec.LastRunAt == "" && rec.HostID != "" {
		rec.LastRunAt = rec.UpdatedAt
	}

	var (
		res sql.Result
		err error
	)
	if st := s.getLazyStmt(lazyStmtUpsertBotHostAffinity); st != nil {
		res, err = st.Exec(rec.BotID, rec.HostID, rec.LastRunAt, rec.Source, rec.UpdatedAt)
	} else {
		res, err = s.db.Exec(`
			INSERT INTO bot_host_affinity(bot_id, host_id, last_run_at, source, updated_at)
			VALUES(?, ?, ?, ?, ?)
			ON CONFLICT(bot_id) DO UPDATE SET
				host_id     = excluded.host_id,
				last_run_at = excluded.last_run_at,
				source      = excluded.source,
				updated_at  = excluded.updated_at
			WHERE excluded.updated_at >= bot_host_affinity.updated_at
		`, rec.BotID, rec.HostID, rec.LastRunAt, rec.Source, rec.UpdatedAt)
	}
	if err != nil {
		return false, err
	}
	affected, _ := res.RowsAffected()
	if affected > 0 {
		s.hostAffinityCache.bump()
	}
	return affected > 0, nil
}

func (s *Store) LatestBotExecutionHost(botID string) (originHost string, executedAt string, ok bool) {
	if s == nil || s.reader() == nil {
		return "", "", false
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return "", "", false
	}
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtLatestBotExecutionHost); st != nil {
		row = st.QueryRow(botID)
	} else {
		row = s.reader().QueryRow(`
		SELECT origin_host, created_at
		FROM messages
		WHERE bot_id = ?
		  AND origin_host != ''
		  AND role IN ('assistant', 'internal')
		  AND sender NOT LIKE 'routine:%'
		  AND sender NOT LIKE 'task:%'
		  AND (input_tokens > 0 OR output_tokens > 0 OR cache_read_tokens > 0 OR cache_write_tokens > 0 OR context_tokens > 0 OR duration_ms > 0)
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, botID)
	}
	err := row.Scan(&originHost, &executedAt)
	if err != nil {
		return "", "", false
	}
	originHost = strings.TrimSpace(originHost)
	executedAt = NormalizeTimestampUTC(executedAt)
	if originHost == "" || executedAt == "" {
		return "", "", false
	}
	return originHost, executedAt, true
}

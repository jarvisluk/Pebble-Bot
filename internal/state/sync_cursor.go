package state

import (
	"bot-hub/internal/cachewindow"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
)

type SyncMessageRow struct {
	RowID                  int64      `json:"rowId"`
	MsgUID                 string     `json:"msgUid"`
	SessionID              string     `json:"sessionId,omitempty"`
	BotID                  string     `json:"botId"`
	Turn                   int        `json:"turn,omitempty"`
	Role                   string     `json:"role"`
	Sender                 string     `json:"sender,omitempty"`
	Recipient              string     `json:"recipient,omitempty"`
	Text                   string     `json:"text"`
	MediaJSON              string     `json:"mediaJson,omitempty"`
	StageJSON              string     `json:"stageJson,omitempty"`
	CardJSON               string     `json:"cardJson,omitempty"`
	NextStepsJSON          string     `json:"nextStepsJson,omitempty"`
	ToolsJSON              string     `json:"toolsJson,omitempty"`
	DurationMs             int64      `json:"durationMs,omitempty"`
	GenerationDurationMs   int64      `json:"generationDurationMs,omitempty"`
	CostUSD                float64    `json:"costUsd,omitempty"`
	InputTokens            int        `json:"inputTokens,omitempty"`
	OutputTokens           int        `json:"outputTokens,omitempty"`
	CacheReadTokens        int        `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens       int        `json:"cacheWriteTokens,omitempty"`
	ContextTokens          int        `json:"contextTokens,omitempty"`
	FirstStepContextTokens int        `json:"firstStepContextTokens,omitempty"`
	CacheHitRate           float64    `json:"cacheHitRate,omitempty"`
	RotationJSON           string     `json:"rotationJson,omitempty"`
	ReplyToJSON            string     `json:"replyToJson,omitempty"`
	ForwardedFromJSON      string     `json:"forwardedFromJson,omitempty"`
	ModelFallbackJSON      string     `json:"modelFallbackJson,omitempty"`
	NoticeJSON             string     `json:"noticeJson,omitempty"`
	ClientMsgID            string     `json:"clientMsgId,omitempty"`
	OriginHost             string     `json:"originHost,omitempty"`
	Steered                bool       `json:"steered,omitempty"`
	BotReadAt              string     `json:"botReadAt,omitempty"`
	ColdReason             ColdReason `json:"coldReason,omitempty"`
	TaskID                 string     `json:"taskId,omitempty"`
	InterruptedReason      string     `json:"interruptedReason,omitempty"`
	CreatedAt              string     `json:"createdAt"`
}

// MaxMessageRowID returns the highest local rowid in messages for cursor-lag telemetry.
func (s *Store) MaxMessageRowID() int64 {
	if s == nil || s.reader() == nil {
		return 0
	}
	var maxID int64
	_ = s.reader().QueryRow(`SELECT COALESCE(MAX(id), 0) FROM messages`).Scan(&maxID)
	return maxID
}

func FormatRoutineRunCursor(startedAt, id string) string {
	ts := NormalizeTimestampUTC(startedAt)
	if id = strings.TrimSpace(id); ts == "" {
		return ""
	}
	if id == "" {
		return ts
	}
	return ts + "|" + id
}
func ParseRoutineRunCursor(cursor string) (startedAt string, id string, hasID bool) {
	c := strings.TrimSpace(cursor)
	if c == "" {
		return "", "", false
	}
	if tsPart, idPart, ok := strings.Cut(c, "|"); ok {
		return NormalizeTimestampUTC(tsPart), strings.TrimSpace(idPart), true
	}
	return NormalizeTimestampUTC(c), "", false
}
func CompareRoutineRunCursor(a, b string) int {
	tsA, idA, _ := ParseRoutineRunCursor(a)
	tsB, idB, _ := ParseRoutineRunCursor(b)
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

type SyncDelta struct {
	Messages                 []SyncMessageRow           `json:"messages,omitempty"`
	NextMsgCursor            int64                      `json:"nextMsgCursor"`
	RoutineRuns              []RoutineRun               `json:"routineRuns,omitempty"`
	NextRunCursor            string                     `json:"nextRunCursor,omitempty"`
	RoutineErrorAcks         []RoutineErrorAck          `json:"routineErrorAcks,omitempty"`
	NextAckCursor            string                     `json:"nextAckCursor,omitempty"`
	RoutineWatchStates       []RoutineWatchState        `json:"routineWatchStates,omitempty"`
	NextWatchStateCursor     string                     `json:"nextWatchStateCursor,omitempty"`
	Sessions                 []SyncSessionRow           `json:"sessions,omitempty"`
	NextSessionCursor        string                     `json:"nextSessionCursor,omitempty"`
	TurnTelemetry            []TurnTelemetryRow         `json:"turnTelemetry,omitempty"`
	NextTelemetryCursor      string                     `json:"nextTelemetryCursor,omitempty"`
	BotReadStates            []BotReadState             `json:"botReadStates,omitempty"`
	NextReadStateCursor      string                     `json:"nextReadStateCursor,omitempty"`
	ComposerPredictions      []ComposerPredictionRecord `json:"composerPredictions,omitempty"`
	NextComposerPredCursor   string                     `json:"nextComposerPredCursor,omitempty"`
	PinnedArtifacts           []PinnedArtifact           `json:"pinnedArtifacts,omitempty"`
	NextPinnedArtifactCursor  string                     `json:"nextPinnedArtifactCursor,omitempty"`
	CompactionBlocks          []CompactionBlock          `json:"compactionBlocks,omitempty"`
	NextCompactionBlockCursor string                     `json:"nextCompactionBlockCursor,omitempty"`
	ConflictResolutions       []SyncConflictResolution   `json:"conflictResolutions,omitempty"`
	NextConflictResCursor     string                     `json:"nextConflictResCursor,omitempty"`
}

func (s *Store) GetMeta(key string) string {
	if s == nil || s.reader() == nil {
		return ""
	}
	if val, ver, hit := s.metaCache.get(key); hit {
		return val
	} else {
		var dbVal string
		var row *sql.Row
		if st := s.getLazyStmt(lazyStmtGetMeta); st != nil {
			row = st.QueryRow(key)
		} else {
			row = s.reader().QueryRow(`SELECT value FROM meta WHERE key = ?`, key)
		}
		err := row.Scan(&dbVal)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				s.metaCache.put(key, ver, "", 256)
			}
			return ""
		}
		s.metaCache.put(key, ver, dbVal, 256)
		return dbVal
	}
}
func isClusterManifestMetaKey(key string) bool {
	return key == "cluster_manifest" || key == "cluster_manifest_v1"
}
func (s *Store) SetMeta(key, value string) error {
	if s == nil || s.db == nil {
		return nil
	}
	markManifest := isClusterManifestMetaKey(key) && strings.TrimSpace(value) != ""
	if markManifest {
		s.clusterManifestDirty.Store(true)
	}
	if key == "sync_host_id" {
		s.hostIDMu.Lock()
		defer s.hostIDMu.Unlock()
		err := s.setMetaLocked(key, value)
		if err == nil {
			trimmed := strings.TrimSpace(value)
			s.hostID = trimmed
			s.hostIDCache.Store(trimmed)
		}
		return err
	}
	err := s.setMetaLocked(key, value)
	if err == nil && markManifest {
		s.clusterManifestDirty.Store(true)
	}
	return err
}
func (s *Store) SetMetaBatch(pairs map[string]string) error {
	if s == nil || s.db == nil || len(pairs) == 0 {
		return nil
	}
	if len(pairs) == 1 {
		for k, v := range pairs {
			return s.SetMeta(k, v)
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(`
		INSERT INTO meta(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	markManifest := false
	for k, v := range pairs {
		if isClusterManifestMetaKey(k) && strings.TrimSpace(v) != "" {
			markManifest = true
		}
		if _, err := stmt.Exec(k, v); err != nil {
			return err
		}
	}
	if markManifest {
		s.clusterManifestDirty.Store(true)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.metaCache.bump()
	if _, hasPortable := pairs[portableMetaKey]; hasPortable {
		s.portableMetaCache.bump()
	}
	if markManifest {
		s.clusterManifestDirty.Store(true)
	}
	if hostVal, ok := pairs["sync_host_id"]; ok {
		s.hostIDMu.Lock()
		trimmed := strings.TrimSpace(hostVal)
		s.hostID = trimmed
		s.hostIDCache.Store(trimmed)
		s.hostIDMu.Unlock()
	}
	return nil
}
func (s *Store) setMetaLocked(key, value string) error {
	var err error
	if st := s.getLazyStmt(lazyStmtSetMeta); st != nil {
		_, err = st.Exec(key, value)
	} else {
		_, err = s.db.Exec(`
			INSERT INTO meta(key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value
		`, key, value)
	}
	if err == nil {
		s.metaCache.bump()
		if key == portableMetaKey {
			s.portableMetaCache.bump()
		}
	}
	return err
}
func (s *Store) ExportMessagesSince(afterRowID int64, limit int) ([]SyncMessageRow, int64, error) {
	return s.ExportMessagesSinceExcludingOrigin(afterRowID, limit, "")
}

const syncMessageSelectCols = `
	id, msg_uid, session_id, bot_id, turn, role, sender, recipient,
	text, media_json, stage_json, card_json, next_steps_json, tools_json, duration_ms, generation_duration_ms, cost_usd,
	input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
	context_tokens, first_step_context_tokens, cache_hit_rate, rotation_json, reply_to_json, forwarded_from_json, model_fallback_json, notice_json, client_msg_id, origin_host, steered, bot_read_at, cold_reason, task_id, interrupted_reason, created_at
`

func scanSyncMessageRow(scanner rowScanner) (SyncMessageRow, error) {
	var r SyncMessageRow
	var steeredInt int
	var coldReason string
	if err := scanner.Scan(&r.RowID, &r.MsgUID, &r.SessionID, &r.BotID, &r.Turn, &r.Role, &r.Sender, &r.Recipient, &r.Text, &r.MediaJSON, &r.StageJSON, &r.CardJSON, &r.NextStepsJSON, &r.ToolsJSON, &r.DurationMs, &r.GenerationDurationMs, &r.CostUSD, &r.InputTokens, &r.OutputTokens, &r.CacheReadTokens, &r.CacheWriteTokens, &r.ContextTokens, &r.FirstStepContextTokens, &r.CacheHitRate, &r.RotationJSON, &r.ReplyToJSON, &r.ForwardedFromJSON, &r.ModelFallbackJSON, &r.NoticeJSON, &r.ClientMsgID, &r.OriginHost, &steeredInt, &r.BotReadAt, &coldReason, &r.TaskID, &r.InterruptedReason, &r.CreatedAt); err != nil {
		return SyncMessageRow{}, err
	}
	r.Steered = steeredInt != 0
	r.ColdReason = ColdReason(coldReason)
	r.InterruptedReason = strings.TrimSpace(r.InterruptedReason)
	r.CreatedAt = NormalizeTimestampUTC(r.CreatedAt)
	return r, nil
}

func (s *Store) ExportMessagesSinceExcludingOrigin(afterRowID int64, limit int, excludeOriginHost string) ([]SyncMessageRow, int64, error) {
	if s == nil || s.reader() == nil {
		return nil, afterRowID, nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	excludeOrigin := strings.TrimSpace(excludeOriginHost)
	// Fast path: in steady-state polling (no new messages since afterRowID),
	// check MAX(id) with a prepared query before running the multi-column SELECT.
	if st := s.getLazyStmt(lazyStmtMaxMessageID); st != nil {
		var fastMaxID int64
		if err := st.QueryRow().Scan(&fastMaxID); err == nil && fastMaxID <= afterRowID {
			return nil, afterRowID, nil
		}
	}
	if excludeOrigin == "" {
		var (
			rows *sql.Rows
			err  error
		)
		if st := s.getLazyStmt(lazyStmtExportMessagesSince); st != nil {
			rows, err = st.Query(afterRowID, limit)
		} else {
			rows, err = s.reader().Query(`
				SELECT `+syncMessageSelectCols+`
				FROM messages
				WHERE id > ?
				ORDER BY id ASC -- archcheck:allow
				LIMIT ?
			`, afterRowID, limit)
		}
		if err != nil {
			return nil, afterRowID, err
		}
		out, err := scanAllRows(rows, scanSyncMessageRow, 16)
		if err != nil {
			return nil, afterRowID, err
		}
		next := afterRowID
		for _, r := range out {
			if r.RowID > next {
				next = r.RowID
			}
		}
		return out, next, nil
	}
	tx, err := s.reader().Begin()
	if err != nil {
		return nil, afterRowID, err
	}
	defer func() { _ = tx.Rollback() }()
	var maxID int64
	if st := s.getCachedLazyStmt(lazyStmtMaxMessageID); st != nil {
		err = tx.Stmt(st).QueryRow().Scan(&maxID)
	} else {
		err = tx.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM messages`).Scan(&maxID)
	}
	if err != nil {
		return nil, afterRowID, err
	}
	if maxID <= afterRowID {
		return nil, afterRowID, nil
	}
	var rows *sql.Rows
	if st := s.getCachedLazyStmt(lazyStmtExportMessagesSinceExclOrigin); st != nil {
		rows, err = tx.Stmt(st).Query(afterRowID, maxID, excludeOrigin, limit)
	} else {
		rows, err = tx.Query(`
			SELECT `+syncMessageSelectCols+`
			FROM messages
			WHERE id > ? AND id <= ? AND LOWER(TRIM(origin_host)) != LOWER(?)
			ORDER BY id ASC -- archcheck:allow
			LIMIT ?
		`, afterRowID, maxID, excludeOrigin, limit)
	}
	if err != nil {
		return nil, afterRowID, err
	}
	out, err := scanAllRows(rows, scanSyncMessageRow, 16)
	if err != nil {
		return nil, afterRowID, err
	}
	next := afterRowID
	for _, r := range out {
		if r.RowID > next {
			next = r.RowID
		}
	}
	if len(out) < limit && maxID > next {
		next = maxID
	}
	return out, next, nil
}

type historyIndexInsert struct {
	rowID int64
	msg   ChatMessage
}

type ImportMessagesResult struct {
	Affected int
	Inserted,
	Updated []ChatMessage
	TouchedBots []string

	histInserts []historyIndexInsert
	histBulk    bool
}

func (r SyncMessageRow) ToChatMessage() ChatMessage {
	interruptedReason := strings.TrimSpace(r.InterruptedReason)
	msg := ChatMessage{ID: strings.TrimSpace(r.MsgUID), BotID: strings.TrimSpace(r.BotID), Role: r.Role, From: r.Sender, To: r.Recipient, Text: r.Text, SessionID: r.SessionID, Turn: r.Turn, DurationMs: r.DurationMs, GenerationDurationMs: r.GenerationDurationMs, CostUSD: r.CostUSD, InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, CacheReadTokens: r.CacheReadTokens, CacheWriteTokens: r.CacheWriteTokens, ContextTokens: r.ContextTokens, FirstStepContextTokens: r.FirstStepContextTokens, ClientMsgID: r.ClientMsgID, OriginHost: r.OriginHost, Steered: r.Steered, BotReadAt: r.BotReadAt, ColdReason: r.ColdReason, TaskID: strings.TrimSpace(r.TaskID), Interrupted: interruptedReason != "", InterruptedReason: interruptedReason, CreatedAt: NormalizeTimestampUTC(r.CreatedAt)}
	if r.CacheHitRate >= 0 && (r.CacheHitRate > 0 || r.CacheReadTokens > 0 || r.CacheWriteTokens > 0 || r.ContextTokens > 0 || r.FirstStepContextTokens > 0) {
		v := r.CacheHitRate
		msg.CacheHitRate = &v
	}
	msg.Media = decodeMediaJSON(r.MediaJSON)
	msg.Stage = decodeStageJSON(r.StageJSON)
	msg.Card = decodeJSONPtr(r.CardJSON, func(c *ChatCard) bool { return c.ID != "" })
	msg.NextSteps = decodeNextStepsJSON(r.NextStepsJSON)
	msg.Tools = decodeJSONSlice[string](r.ToolsJSON)
	msg.Rotation = decodeJSONPtr(r.RotationJSON, func(rot *ContextRotationRecord) bool {
		return rot.ID != "" || rot.OldSessionID != "" || rot.Reason != ""
	})
	msg.ReplyTo = decodeReplyToJSON(r.ReplyToJSON)
	msg.ForwardedFrom = decodeForwardedFromJSON(r.ForwardedFromJSON)
	msg.ModelFallback = decodeModelFallbackJSON(r.ModelFallbackJSON)
	msg.Notice = decodeLocalizedNoticeJSON(r.NoticeJSON)
	return msg
}
func (s *Store) ExportMessagesByUIDs(uids []string, excludeOrigin string) ([]SyncMessageRow, error) {
	if s == nil || s.reader() == nil || len(uids) == 0 {
		return nil, nil
	}
	clean := make([]string, 0, len(uids))
	seen := make(map[string]struct{}, len(uids))
	for _, raw := range uids {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		if _, dup := seen[u]; dup {
			continue
		}
		seen[u] = struct{}{}
		clean = append(clean, u)
	}
	if len(clean) == 0 {
		return nil, nil
	}
	placeholders := strings.Repeat("?,", len(clean))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, 0, len(clean)+1)
	for _, u := range clean {
		args = append(args, u)
	}
	query := `SELECT ` + syncMessageSelectCols + ` FROM messages WHERE msg_uid IN (` + placeholders + `)`
	if excludeOrigin = strings.TrimSpace(excludeOrigin); excludeOrigin != "" {
		query += ` AND LOWER(TRIM(origin_host)) != LOWER(?)`
		args = append(args, excludeOrigin)
	}
	query += ` ORDER BY created_at ASC, id ASC`
	rows, err := s.reader().Query(query, args...)
	if err != nil {
		return nil, err
	}
	return scanAllRows(rows, scanSyncMessageRow, len(clean))
}
func (s *Store) ImportMessages(rows []SyncMessageRow) (int, error) {
	res, err := s.ImportMessagesDetailed(rows)
	return res.Affected, err
}

const importMessageUpsertSQL = `
		INSERT INTO messages(
			msg_uid, session_id, bot_id, turn, role, sender, recipient,
			text, media_json, stage_json, card_json, next_steps_json, tools_json, duration_ms, generation_duration_ms, cost_usd,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
			context_tokens, first_step_context_tokens, cache_hit_rate, rotation_json, reply_to_json, forwarded_from_json, model_fallback_json, notice_json, client_msg_id, origin_host, steered, bot_read_at, cold_reason, task_id, interrupted_reason, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(msg_uid) DO UPDATE SET
			session_id                = CASE WHEN excluded.session_id != '' AND messages.session_id != excluded.session_id AND (messages.session_id = '' OR (messages.role = 'user' AND excluded.turn > 0)) THEN excluded.session_id ELSE messages.session_id END,
			turn                      = CASE WHEN excluded.session_id != '' AND messages.session_id != excluded.session_id AND (messages.session_id = '' OR (messages.role = 'user' AND excluded.turn > 0)) THEN excluded.turn ELSE messages.turn END,
			stage_json                = CASE WHEN excluded.stage_json != '' AND excluded.stage_json != messages.stage_json THEN excluded.stage_json ELSE messages.stage_json END,
			card_json                 = CASE
				WHEN messages.card_json = '' AND excluded.card_json != '' THEN excluded.card_json
				WHEN messages.card_json != '' AND excluded.card_json != ''
				  AND json_valid(excluded.card_json)
				  AND (
				    NOT json_valid(messages.card_json)
				    OR COALESCE(json_extract(excluded.card_json, '$.revision'), 0) > COALESCE(json_extract(messages.card_json, '$.revision'), 0)
				    OR (
				      COALESCE(json_extract(messages.card_json, '$.status'), '') IN ('', 'pending')
				      AND COALESCE(json_extract(messages.card_json, '$.resolvedAt'), '') = ''
				      AND (
				        COALESCE(json_extract(excluded.card_json, '$.status'), '') NOT IN ('', 'pending')
				        OR COALESCE(json_extract(excluded.card_json, '$.resolvedAt'), '') != ''
				        OR COALESCE(json_extract(excluded.card_json, '$.errorText'), '') != ''
				      )
				    )
				  )
				  THEN excluded.card_json
				ELSE messages.card_json
			END,
			next_steps_json           = CASE
				WHEN messages.next_steps_json = '' AND excluded.next_steps_json != '' THEN excluded.next_steps_json
				WHEN messages.next_steps_json != '' AND excluded.next_steps_json != ''
				  AND (NOT json_valid(messages.next_steps_json) OR COALESCE(json_extract(messages.next_steps_json, '$.selectedOptionId'), '') = '')
				  AND json_valid(excluded.next_steps_json) AND COALESCE(json_extract(excluded.next_steps_json, '$.selectedOptionId'), '') != ''
				  THEN excluded.next_steps_json
				ELSE messages.next_steps_json
			END,
			tools_json                = CASE WHEN excluded.tools_json NOT IN ('', '[]') AND (messages.tools_json IN ('', '[]') OR (json_valid(excluded.tools_json) AND json_valid(messages.tools_json) AND json_array_length(excluded.tools_json) > json_array_length(messages.tools_json))) THEN excluded.tools_json ELSE messages.tools_json END,
			duration_ms               = CASE WHEN excluded.duration_ms > messages.duration_ms THEN excluded.duration_ms ELSE messages.duration_ms END,
			generation_duration_ms    = CASE WHEN excluded.generation_duration_ms > messages.generation_duration_ms THEN excluded.generation_duration_ms ELSE messages.generation_duration_ms END,
			cost_usd                  = CASE WHEN excluded.cost_usd > messages.cost_usd THEN excluded.cost_usd ELSE messages.cost_usd END,
			input_tokens              = CASE WHEN excluded.input_tokens > messages.input_tokens THEN excluded.input_tokens ELSE messages.input_tokens END,
			output_tokens             = CASE WHEN excluded.output_tokens > messages.output_tokens THEN excluded.output_tokens ELSE messages.output_tokens END,
			cache_read_tokens         = CASE WHEN excluded.cache_read_tokens > messages.cache_read_tokens THEN excluded.cache_read_tokens ELSE messages.cache_read_tokens END,
			cache_write_tokens        = CASE WHEN excluded.cache_write_tokens > messages.cache_write_tokens THEN excluded.cache_write_tokens ELSE messages.cache_write_tokens END,
			context_tokens            = CASE WHEN excluded.context_tokens > messages.context_tokens THEN excluded.context_tokens ELSE messages.context_tokens END,
			first_step_context_tokens = CASE WHEN excluded.first_step_context_tokens > messages.first_step_context_tokens THEN excluded.first_step_context_tokens ELSE messages.first_step_context_tokens END,
			cache_hit_rate            = CASE
				WHEN messages.cache_hit_rate < 0 AND excluded.cache_hit_rate >= 0 THEN excluded.cache_hit_rate
				WHEN excluded.cache_hit_rate >= 0 AND excluded.context_tokens > messages.context_tokens THEN excluded.cache_hit_rate
				WHEN messages.cache_hit_rate = 0 AND messages.cache_read_tokens = 0 AND messages.cache_write_tokens = 0 AND messages.context_tokens = 0 AND messages.first_step_context_tokens = 0 AND excluded.cache_hit_rate != 0 THEN excluded.cache_hit_rate
				ELSE messages.cache_hit_rate
			END,
			rotation_json             = CASE
				WHEN messages.rotation_json = '' AND excluded.rotation_json != '' THEN excluded.rotation_json
				WHEN messages.rotation_json != '' AND excluded.rotation_json != ''
				  AND json_valid(excluded.rotation_json)
				  AND (
				    NOT json_valid(messages.rotation_json)
				    OR (COALESCE(json_extract(messages.rotation_json, '$.actualFirstTurnContextTokens'), 0) <= 0
				        AND COALESCE(json_extract(excluded.rotation_json, '$.actualFirstTurnContextTokens'), 0) > 0)
				    OR (COALESCE(json_extract(messages.rotation_json, '$.completedAt'), '') = ''
				        AND COALESCE(json_extract(excluded.rotation_json, '$.completedAt'), '') != ''
				        AND COALESCE(json_extract(messages.rotation_json, '$.actualFirstTurnContextTokens'), 0) <= 0)
				  )
				  THEN excluded.rotation_json
				ELSE messages.rotation_json
			END,
			reply_to_json             = CASE WHEN messages.reply_to_json = '' AND excluded.reply_to_json != '' THEN excluded.reply_to_json ELSE messages.reply_to_json END,
			forwarded_from_json       = CASE WHEN messages.forwarded_from_json = '' AND excluded.forwarded_from_json != '' THEN excluded.forwarded_from_json ELSE messages.forwarded_from_json END,
			model_fallback_json       = CASE WHEN messages.model_fallback_json = '' AND excluded.model_fallback_json != '' THEN excluded.model_fallback_json ELSE messages.model_fallback_json END,
			notice_json               = CASE WHEN messages.notice_json = '' AND excluded.notice_json != '' THEN excluded.notice_json ELSE messages.notice_json END,
			steered                   = CASE WHEN excluded.steered != 0 THEN 1 ELSE messages.steered END,
			bot_read_at               = CASE WHEN messages.bot_read_at = '' AND excluded.bot_read_at != '' THEN excluded.bot_read_at ELSE messages.bot_read_at END,
			cold_reason               = CASE WHEN messages.cold_reason = '' AND excluded.cold_reason != '' THEN excluded.cold_reason ELSE messages.cold_reason END,
			task_id                   = CASE WHEN messages.task_id = '' AND excluded.task_id != '' THEN excluded.task_id ELSE messages.task_id END,
			interrupted_reason        = CASE WHEN messages.interrupted_reason = '' AND excluded.interrupted_reason != '' THEN excluded.interrupted_reason ELSE messages.interrupted_reason END
		WHERE
			(excluded.session_id != '' AND messages.session_id != excluded.session_id AND (messages.session_id = '' OR (messages.role = 'user' AND excluded.turn > 0))) OR
			(excluded.stage_json != '' AND excluded.stage_json != messages.stage_json) OR
			(messages.card_json = '' AND excluded.card_json != '') OR
			(messages.card_json != '' AND excluded.card_json != ''
			  AND json_valid(excluded.card_json)
			  AND (
			    NOT json_valid(messages.card_json)
			    OR COALESCE(json_extract(excluded.card_json, '$.revision'), 0) > COALESCE(json_extract(messages.card_json, '$.revision'), 0)
			    OR (
			      COALESCE(json_extract(messages.card_json, '$.status'), '') IN ('', 'pending')
			      AND COALESCE(json_extract(messages.card_json, '$.resolvedAt'), '') = ''
			      AND (
			        COALESCE(json_extract(excluded.card_json, '$.status'), '') NOT IN ('', 'pending')
			        OR COALESCE(json_extract(excluded.card_json, '$.resolvedAt'), '') != ''
			        OR COALESCE(json_extract(excluded.card_json, '$.errorText'), '') != ''
			      )
			    )
			  )) OR
			(messages.next_steps_json = '' AND excluded.next_steps_json != '') OR
			(messages.next_steps_json != '' AND excluded.next_steps_json != ''
			  AND (NOT json_valid(messages.next_steps_json) OR COALESCE(json_extract(messages.next_steps_json, '$.selectedOptionId'), '') = '')
			  AND json_valid(excluded.next_steps_json) AND COALESCE(json_extract(excluded.next_steps_json, '$.selectedOptionId'), '') != '') OR
			(excluded.tools_json NOT IN ('', '[]') AND (messages.tools_json IN ('', '[]') OR (json_valid(excluded.tools_json) AND json_valid(messages.tools_json) AND json_array_length(excluded.tools_json) > json_array_length(messages.tools_json)))) OR
			(excluded.duration_ms > messages.duration_ms) OR
			(excluded.generation_duration_ms > messages.generation_duration_ms) OR
			(excluded.cost_usd > messages.cost_usd) OR
			(excluded.input_tokens > messages.input_tokens) OR
			(excluded.output_tokens > messages.output_tokens) OR
			(excluded.cache_read_tokens > messages.cache_read_tokens) OR
			(excluded.cache_write_tokens > messages.cache_write_tokens) OR
			(excluded.context_tokens > messages.context_tokens) OR
			(excluded.first_step_context_tokens > messages.first_step_context_tokens) OR
			(messages.cache_hit_rate < 0 AND excluded.cache_hit_rate >= 0) OR
			(excluded.cache_hit_rate >= 0 AND excluded.context_tokens > messages.context_tokens) OR
			(messages.cache_hit_rate = 0 AND messages.cache_read_tokens = 0 AND messages.cache_write_tokens = 0 AND messages.context_tokens = 0 AND messages.first_step_context_tokens = 0 AND excluded.cache_hit_rate != 0) OR
			(messages.rotation_json = '' AND excluded.rotation_json != '') OR
			(messages.rotation_json != '' AND excluded.rotation_json != ''
			  AND json_valid(excluded.rotation_json)
			  AND (
			    NOT json_valid(messages.rotation_json)
			    OR (COALESCE(json_extract(messages.rotation_json, '$.actualFirstTurnContextTokens'), 0) <= 0
			        AND COALESCE(json_extract(excluded.rotation_json, '$.actualFirstTurnContextTokens'), 0) > 0)
			    OR (COALESCE(json_extract(messages.rotation_json, '$.completedAt'), '') = ''
			        AND COALESCE(json_extract(excluded.rotation_json, '$.completedAt'), '') != ''
			        AND COALESCE(json_extract(messages.rotation_json, '$.actualFirstTurnContextTokens'), 0) <= 0)
			  )) OR
			(messages.reply_to_json = '' AND excluded.reply_to_json != '') OR
			(messages.forwarded_from_json = '' AND excluded.forwarded_from_json != '') OR
			(messages.model_fallback_json = '' AND excluded.model_fallback_json != '') OR
			(messages.notice_json = '' AND excluded.notice_json != '') OR
			(excluded.steered != 0 AND messages.steered = 0) OR
			(messages.bot_read_at = '' AND excluded.bot_read_at != '') OR
			(messages.cold_reason = '' AND excluded.cold_reason != '') OR
			(messages.task_id = '' AND excluded.task_id != '') OR
			(messages.interrupted_reason = '' AND excluded.interrupted_reason != '')
	`

func (s *Store) ImportMessagesDetailed(rows []SyncMessageRow) (ImportMessagesResult, error) {
	var out ImportMessagesResult
	if s == nil || s.db == nil || len(rows) == 0 {
		return out, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	out, err = s.importMessagesDetailedTx(tx, rows)
	if err != nil {
		return out, err
	}
	if err := tx.Commit(); err != nil {
		return out, err
	}
	s.applyImportedMessagesPostCommit(out)
	return out, nil
}

func (s *Store) applyImportedMessagesPostCommit(out ImportMessagesResult) {
	if s == nil {
		return
	}
	if out.Affected > 0 {
		if out.histBulk {
			s.invalidateHistoryIndex()
		} else {
			for _, ins := range out.histInserts {
				s.appendToHistoryIndex(ins.rowID, ins.msg)
			}
			for _, upd := range out.Updated {
				s.updateHistoryIndexSession(upd.ID, upd.SessionID, upd.Turn)
				s.updateHistoryIndexTools(upd.ID, upd.Tools)
			}
		}
		s.compactionCache.clearMessages()
	}
	for _, bid := range out.TouchedBots {
		s.clearInteractiveMsgCache(bid)
		s.bumpBotMessageVersion(bid)
	}
}

func (s *Store) importMessagesDetailedTx(tx *sql.Tx, rows []SyncMessageRow) (ImportMessagesResult, error) {
	var out ImportMessagesResult
	if len(rows) == 0 {
		return out, nil
	}
	const maxDetailedImportRows = 128
	trackDetailed := len(rows) <= maxDetailedImportRows
	out.histBulk = !trackDetailed
	existingUIDs := make(map[string]struct{})
	if trackDetailed {
		validUIDs := make([]any, 0, len(rows))
		for _, r := range rows {
			if uid := strings.TrimSpace(r.MsgUID); uid != "" {
				validUIDs = append(validUIDs, uid)
			}
		}
		if len(validUIDs) > 0 {
			ph := strings.Repeat("?,", len(validUIDs))
			ph = ph[:len(ph)-1]
			if qRows, qErr := tx.Query(`SELECT msg_uid FROM messages WHERE msg_uid IN (`+ph+`)`, validUIDs...); qErr == nil {
				for qRows.Next() {
					var uid string
					if qRows.Scan(&uid) == nil && uid != "" {
						existingUIDs[uid] = struct{}{}
					}
				}
				if rErr := qRows.Err(); rErr != nil {
					_ = qRows.Close()
					return out, rErr
				}
				_ = qRows.Close()
			}
		}
	}
	clientMsgToUID := make(map[string]string)
	// Batch-prefetch existing canonical msg_uid mappings for (bot_id, client_msg_id)
	// to avoid an N+1 QueryRow per row inside the import loop.
	cidsByBot := make(map[string][]string)
	seenBotCID := make(map[string]struct{})
	for _, r := range rows {
		uid := strings.TrimSpace(r.MsgUID)
		botID := strings.TrimSpace(r.BotID)
		cid := strings.TrimSpace(r.ClientMsgID)
		if uid == "" || botID == "" || cid == "" {
			continue
		}
		key := botID + "\x00" + cid
		if _, dup := seenBotCID[key]; dup {
			continue
		}
		seenBotCID[key] = struct{}{}
		cidsByBot[botID] = append(cidsByBot[botID], cid)
	}
	const clientMsgPrefetchChunk = 500
	for botID, cids := range cidsByBot {
		for start := 0; start < len(cids); start += clientMsgPrefetchChunk {
			end := start + clientMsgPrefetchChunk
			if end > len(cids) {
				end = len(cids)
			}
			chunk := cids[start:end]
			args := make([]any, 0, len(chunk)+1)
			args = append(args, botID)
			for _, cid := range chunk {
				args = append(args, cid)
			}
			ph := strings.Repeat("?,", len(chunk))
			ph = ph[:len(ph)-1]
			qRows, qErr := tx.Query(`SELECT client_msg_id, msg_uid FROM messages WHERE bot_id = ? AND client_msg_id IN (`+ph+`) AND client_msg_id != ''`, args...)
			if qErr != nil {
				return out, qErr
			}
			for qRows.Next() {
				var cid, dbUID string
				if sErr := qRows.Scan(&cid, &dbUID); sErr != nil {
					_ = qRows.Close()
					return out, sErr
				}
				if cid != "" && dbUID != "" {
					clientMsgToUID[botID+"\x00"+cid] = dbUID
				}
			}
			if rErr := qRows.Err(); rErr != nil {
				_ = qRows.Close()
				return out, rErr
			}
			_ = qRows.Close()
		}
	}
	stmt, err := tx.Prepare(importMessageUpsertSQL)
	if err != nil {
		return out, err
	}
	defer stmt.Close()
	var mergeDupStmt *sql.Stmt
	defer func() {
		if mergeDupStmt != nil {
			_ = mergeDupStmt.Close()
		}
	}()
	touchedBots := make(map[string]struct{})
	var updatedUIDs []string
	for _, r := range rows {
		uid := strings.TrimSpace(r.MsgUID)
		botID := strings.TrimSpace(r.BotID)
		if uid == "" || botID == "" {
			continue
		}
		cid := strings.TrimSpace(r.ClientMsgID)
		r.ClientMsgID = cid
		r.BotID = botID
		steeredInt := zzPick(r.Steered, 1, 0)
		botReadAt := strings.TrimSpace(r.BotReadAt)
		taskID := strings.TrimSpace(r.TaskID)
		if cid != "" {
			key := botID + "\x00" + cid
			canonUID := clientMsgToUID[key]
			if canonUID != "" && canonUID != uid {
				// Cross-node duplicate for the same (bot_id, client_msg_id) with a distinct msg_uid:
				// never insert a second row; merge monotonic metadata onto the canonical row instead.
				if mergeDupStmt == nil {
					var pErr error
					mergeDupStmt, pErr = tx.Prepare(`
						UPDATE messages
						SET bot_read_at   = CASE WHEN bot_read_at = '' AND ? != '' THEN ? ELSE bot_read_at END,
						    steered       = CASE WHEN ? != 0 THEN 1 ELSE steered END,
						    reply_to_json = CASE WHEN reply_to_json = '' AND ? != '' THEN ? ELSE reply_to_json END,
						    task_id       = CASE WHEN task_id = '' AND ? != '' THEN ? ELSE task_id END
						WHERE msg_uid = ?
						  AND ((bot_read_at = '' AND ? != '') OR (? != 0 AND steered = 0) OR (reply_to_json = '' AND ? != '') OR (task_id = '' AND ? != ''))
					`)
					if pErr != nil {
						return out, pErr
					}
				}
				mRes, mErr := mergeDupStmt.Exec(botReadAt, botReadAt, steeredInt, r.ReplyToJSON, r.ReplyToJSON, taskID, taskID, canonUID, botReadAt, steeredInt, r.ReplyToJSON, taskID)
				if mErr != nil {
					return out, mErr
				}
				if n, nErr := mRes.RowsAffected(); nErr == nil && n > 0 {
					out.Affected += int(n)
					touchedBots[botID] = struct{}{}
					if trackDetailed {
						updatedUIDs = append(updatedUIDs, canonUID)
					}
				}
				continue
			}
		}
		mediaJSON := r.MediaJSON
		if mediaJSON == "" {
			mediaJSON = "[]"
		}
		toolsJSON := r.ToolsJSON
		if toolsJSON == "" {
			toolsJSON = "[]"
		}
		cacheHitRate := r.CacheHitRate
		if cacheHitRate == 0 && r.CacheReadTokens == 0 && r.CacheWriteTokens == 0 && r.ContextTokens == 0 && r.FirstStepContextTokens == 0 {
			cacheHitRate = -1
		}
		normCreated := NormalizeTimestampUTC(r.CreatedAt)
		interruptedReason := strings.TrimSpace(r.InterruptedReason)
		res, err := stmt.Exec(uid, r.SessionID, botID, r.Turn, r.Role, r.Sender, r.Recipient, r.Text, mediaJSON, r.StageJSON, r.CardJSON, r.NextStepsJSON, toolsJSON, r.DurationMs, r.GenerationDurationMs, r.CostUSD, r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens, r.ContextTokens, r.FirstStepContextTokens, cacheHitRate, r.RotationJSON, r.ReplyToJSON, r.ForwardedFromJSON, r.ModelFallbackJSON, r.NoticeJSON, cid, r.OriginHost, steeredInt, botReadAt, strings.TrimSpace(string(r.ColdReason)), taskID, interruptedReason, normCreated)
		if err != nil {
			return out, err
		}
		if cid != "" {
			clientMsgToUID[botID+"\x00"+cid] = uid
		}
		if r.Role == "context_rotation" && r.RotationJSON != "" {
			if rotErr := upsertContextRotationFromJSONTx(tx, uid, r.RotationJSON); rotErr != nil {
				return out, rotErr
			}
		}
		if n, err := res.RowsAffected(); err == nil && n > 0 {
			out.Affected += int(n)
			if touchedBots[botID] = struct{}{}; trackDetailed {
				if _, existed := existingUIDs[uid]; existed {
					updatedUIDs = append(updatedUIDs, uid)
				} else {
					existingUIDs[uid] = struct{}{}
					r.MediaJSON = mediaJSON
					r.ToolsJSON = toolsJSON
					r.CacheHitRate = cacheHitRate
					if r.CreatedAt = normCreated; r.Role != "internal" {
						chatMsg := r.ToChatMessage()
						out.Inserted = append(out.Inserted, chatMsg)
						if chatMsg.Role != "context_rotation" {
							rowID, _ := res.LastInsertId()
							out.histInserts = append(out.histInserts, historyIndexInsert{rowID: rowID, msg: chatMsg})
						}
					}
				}
			}
		}
	}
	if trackDetailed && len(updatedUIDs) > 0 {
		if len(updatedUIDs) == 1 {
			row := tx.QueryRow(`SELECT `+messageSelectCols+` FROM messages WHERE msg_uid = ? LIMIT 1`, updatedUIDs[0])
			if m, sErr := scanMessageRow(row); sErr == nil && m.Role != "internal" {
				out.Updated = append(out.Updated, m)
			}
		} else {
			args := make([]any, len(updatedUIDs))
			for i, uid := range updatedUIDs {
				args[i] = uid
			}
			ph := strings.Repeat("?,", len(args))
			ph = ph[:len(ph)-1]
			if qRows, qErr := tx.Query(`SELECT `+messageSelectCols+` FROM messages WHERE msg_uid IN (`+ph+`)`, args...); qErr == nil {
				byUID := make(map[string]ChatMessage, len(updatedUIDs))
				for qRows.Next() {
					if m, sErr := scanMessageRow(qRows); sErr == nil && m.Role != "internal" {
						byUID[m.ID] = m
					}
				}
				if rErr := qRows.Err(); rErr != nil {
					_ = qRows.Close()
					return out, rErr
				}
				_ = qRows.Close()
				for _, uid := range updatedUIDs {
					if m, ok := byUID[uid]; ok {
						out.Updated = append(out.Updated, m)
					}
				}
			}
		}
	}
	if len(touchedBots) > 0 {
		out.TouchedBots = make([]string, 0, len(touchedBots))
		for bid := range touchedBots {
			out.TouchedBots = append(out.TouchedBots, bid)
		}
		sort.Strings(out.TouchedBots)
	}
	if len(out.Inserted) > 1 {
		sort.SliceStable(out.Inserted, func(i, j int) bool {
			return out.Inserted[i].CreatedAt < out.Inserted[j].CreatedAt
		})
	}
	// Transition compatibility: project telemetry-bearing messages synced from
	// older peers into turn_telemetry via INSERT OR IGNORE so stats are not lost
	// during mixed-version rollouts while never overwriting authoritative rows.
	if err := s.projectMessagesToTurnTelemetryTx(tx, rows); err != nil {
		return out, err
	}
	return out, nil
}
func (s *Store) ExportRoutineRunsSince(afterCursor string, limit int) ([]RoutineRun, string, error) {
	if s == nil || s.reader() == nil {
		return nil, afterCursor, nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	afterTS, afterID, hasID := ParseRoutineRunCursor(afterCursor)
	hasLegacyRows := false
	if !s.routineRunsNoLegacyTS.Load() {
		var legacyMarker int
		hasLegacyRows = s.reader().QueryRow(
			`SELECT 1 FROM routine_runs INDEXED BY idx_routine_runs_legacy_ts WHERE LENGTH(started_at) != 30 LIMIT 1`,
		).Scan(&legacyMarker) == nil
		if !hasLegacyRows {
			s.routineRunsNoLegacyTS.Store(true)
		}
	}
	if hasLegacyRows {
		rows, err := s.reader().Query(`SELECT ` + routineRunSelectCols + ` FROM routine_runs`)
		if err != nil {
			return nil, afterCursor, err
		}
		defer rows.Close()
		var all []RoutineRun
		for rows.Next() {
			r, err := scanRoutineRunRow(rows)
			if err != nil {
				return nil, afterCursor, err
			}
			r.StartedAt = NormalizeTimestampUTC(r.StartedAt)
			if r.FinishedAt = NormalizeTimestampUTC(r.FinishedAt); afterTS != "" {
				if hasID {
					if r.StartedAt < afterTS || (r.StartedAt == afterTS && r.ID <= afterID) {
						continue
					}
				} else if r.StartedAt <= afterTS {
					continue
				}
			}
			all = append(all, r)
		}
		if err := rows.Err(); err != nil {
			return nil, afterCursor, err
		}
		sort.Slice(all, func(i, j int) bool {
			if all[i].StartedAt != all[j].StartedAt {
				return all[i].StartedAt < all[j].StartedAt
			}
			return all[i].ID < all[j].ID
		})
		if len(all) > limit {
			all = all[:limit]
		}
		next := afterCursor
		if len(all) > 0 {
			last := all[len(all)-1]
			next = FormatRoutineRunCursor(last.StartedAt, last.ID)
		}
		return all, next, nil
	}
	if afterTS != "" {
		if st := s.getLazyStmt(lazyStmtLatestRoutineRunCursor); st != nil {
			var maxTS, maxID string
			err := st.QueryRow().Scan(&maxTS, &maxID)
			if err == sql.ErrNoRows {
				return nil, afterCursor, nil
			}
			if err == nil {
				if hasID {
					if maxTS < afterTS || (maxTS == afterTS && maxID <= afterID) {
						return nil, afterCursor, nil
					}
				} else if maxTS <= afterTS {
					return nil, afterCursor, nil
				}
			}
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	switch {
	case afterTS == "":
		if st := s.getLazyStmt(lazyStmtExportRoutineRunsSinceAll); st != nil {
			rows, err = st.Query(limit)
		} else {
			rows, err = s.reader().Query(`
				SELECT `+routineRunSelectCols+`
				FROM routine_runs
				ORDER BY started_at ASC, id ASC
				LIMIT ?
			`, limit)
		}
	case hasID:
		if st := s.getLazyStmt(lazyStmtExportRoutineRunsSinceTSID); st != nil {
			rows, err = st.Query(afterTS, afterID, limit)
		} else {
			rows, err = s.reader().Query(`
				SELECT `+routineRunSelectCols+`
				FROM routine_runs
				WHERE (started_at, id) > (?, ?)
				ORDER BY started_at ASC, id ASC
				LIMIT ?
			`, afterTS, afterID, limit)
		}
	default:
		if st := s.getLazyStmt(lazyStmtExportRoutineRunsSinceTS); st != nil {
			rows, err = st.Query(afterTS, limit)
		} else {
			rows, err = s.reader().Query(`
				SELECT `+routineRunSelectCols+`
				FROM routine_runs
				WHERE started_at > ?
				ORDER BY started_at ASC, id ASC
				LIMIT ?
			`, afterTS, limit)
		}
	}
	if err != nil {
		return nil, afterCursor, err
	}
	defer rows.Close()
	var out []RoutineRun
	next := afterCursor
	for rows.Next() {
		r, err := scanRoutineRunRow(rows)
		if err != nil {
			return nil, afterCursor, err
		}
		r.StartedAt = NormalizeTimestampUTC(r.StartedAt)
		r.FinishedAt = NormalizeTimestampUTC(r.FinishedAt)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, afterCursor, err
	}
	if len(out) > 0 {
		last := out[len(out)-1]
		next = FormatRoutineRunCursor(last.StartedAt, last.ID)
	}
	return out, next, nil
}

const (
	importRoutineRunCheckSlotSQL = `SELECT 1 FROM routine_runs WHERE slot_key = ? LIMIT 1`
	importRoutineRunInsertSQL    = `
		INSERT OR IGNORE INTO routine_runs(` + routineRunSelectCols + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	importRoutineClearStaleWatchSQL = `
		UPDATE routine_watch_state
		SET last_hash = '', last_exit_code = 0, last_checked_at = ?
		WHERE bot_id = ? AND routine_id = ? AND last_exit_code != 0 AND last_checked_at < ?
	`
	importRoutineErrorAckUpsertSQL = `
		INSERT INTO routine_error_acks(bot_id, routine_id, acked_run_id, acked_watch_at, acked_at, origin_host)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(bot_id, routine_id) DO UPDATE SET
			acked_run_id = excluded.acked_run_id,
			acked_watch_at = excluded.acked_watch_at,
			acked_at = excluded.acked_at,
			origin_host = excluded.origin_host
		WHERE excluded.acked_at > routine_error_acks.acked_at
	`
)

func (s *Store) ImportRoutineRuns(runs []RoutineRun) (int, error) {
	if s == nil || s.db == nil || len(runs) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	inserted, err := s.importRoutineRunsTx(tx, runs)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if inserted > 0 {
		s.routineErrCache.bump()
		s.latestRoutineRunCache.bump()
		s.routineSlotDoneCache.bump()
		s.routineWatchCache.bump()
	}
	return inserted, nil
}

func (s *Store) importRoutineRunsTx(tx *sql.Tx, runs []RoutineRun) (int, error) {
	if len(runs) == 0 {
		return 0, nil
	}
	checkSlotStmt, err := tx.Prepare(importRoutineRunCheckSlotSQL)
	if err != nil {
		return 0, err
	}
	defer checkSlotStmt.Close()
	insStmt, err := tx.Prepare(importRoutineRunInsertSQL)
	if err != nil {
		return 0, err
	}
	defer insStmt.Close()
	clearWatchStmt, err := tx.Prepare(importRoutineClearStaleWatchSQL)
	if err != nil {
		return 0, err
	}
	defer clearWatchStmt.Close()
	inserted := 0
	for _, r := range runs {
		if strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.BotID) == "" {
			continue
		}
		if sk := strings.TrimSpace(r.SlotKey); sk != "" {
			var dummy int
			if err := checkSlotStmt.QueryRow(sk).Scan(&dummy); err == nil {
				continue
			} else if err != sql.ErrNoRows {
				return 0, err
			}
		}
		normStart, normFinish := NormalizeTimestampUTC(r.StartedAt), NormalizeTimestampUTC(r.FinishedAt)
		res, err := insStmt.Exec(r.ID, r.BotID, r.RoutineID, r.RoutineName, r.Trigger, r.Status, r.Delivery, r.Harness, r.Model, encodeModelFallbackJSON(r.ModelFallback), r.Output, r.Error, r.DurationMs, r.CostUSD, r.InputTokens, r.OutputTokens, normStart, normFinish, r.InjectedAt, r.SlotKey)
		if err != nil {
			return 0, err
		}
		if n, err := res.RowsAffected(); err == nil && n > 0 {
			inserted += int(n)
			if (r.Status == "silent" || r.Status == "ok") && strings.TrimSpace(r.RoutineID) != "" && normStart != "" {
				checkedAt := normFinish
				if checkedAt < normStart {
					checkedAt = normStart
				}
				_, _ = clearWatchStmt.Exec(checkedAt, r.BotID, r.RoutineID, normStart)
			}
		}
	}
	return inserted, nil
}
func (s *Store) ExportRoutineErrorAcksSince(afterAt string, limit int) ([]RoutineErrorAck, string, error) {
	if s == nil || s.reader() == nil {
		return nil, afterAt, nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	afterNorm := strings.TrimSpace(afterAt)
	var (
		rows *sql.Rows
		err  error
	)
	if afterNorm == "" {
		if st := s.getLazyStmt(lazyStmtExportRoutineErrorAcksAll); st != nil {
			rows, err = st.Query(limit)
		} else {
			rows, err = s.reader().Query(`
				SELECT bot_id, routine_id, acked_run_id, acked_watch_at, acked_at, origin_host
				FROM routine_error_acks
				ORDER BY acked_at ASC, bot_id ASC, routine_id ASC
				LIMIT ?
			`, limit)
		}
	} else {
		normTS := NormalizeTimestampUTC(afterNorm)
		if st := s.getLazyStmt(lazyStmtMaxRoutineErrorAckAt); st != nil {
			var maxAckedAt string
			if err := st.QueryRow().Scan(&maxAckedAt); err == nil && maxAckedAt <= normTS {
				return nil, afterAt, nil
			}
		}
		if st := s.getLazyStmt(lazyStmtExportRoutineErrorAcksAfter); st != nil {
			rows, err = st.Query(normTS, limit)
		} else {
			rows, err = s.reader().Query(`
				SELECT bot_id, routine_id, acked_run_id, acked_watch_at, acked_at, origin_host
				FROM routine_error_acks
				WHERE acked_at > ?
				ORDER BY acked_at ASC, bot_id ASC, routine_id ASC
				LIMIT ?
			`, normTS, limit)
		}
	}
	if err != nil {
		return nil, afterAt, err
	}
	defer rows.Close()
	var out []RoutineErrorAck
	next := afterAt
	for rows.Next() {
		var ack RoutineErrorAck
		if err := rows.Scan(&ack.BotID, &ack.RoutineID, &ack.AckedRunID, &ack.AckedWatchAt, &ack.AckedAt, &ack.OriginHost); err != nil {
			return nil, afterAt, err
		}
		ack.AckedAt = NormalizeTimestampUTC(ack.AckedAt)
		ack.AckedWatchAt = NormalizeTimestampUTC(ack.AckedWatchAt)
		if out = append(out, ack); ack.AckedAt > next {
			next = ack.AckedAt
		}
	}
	return out, next, rows.Err()
}
func (s *Store) ImportRoutineErrorAcks(acks []RoutineErrorAck) (int, error) {
	if s == nil || s.db == nil || len(acks) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	updated, err := s.importRoutineErrorAcksTx(tx, acks)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if updated > 0 {
		s.routineErrCache.bump()
		s.routineAckMapCache.bump()
	}
	return updated, nil
}

func (s *Store) importRoutineErrorAcksTx(tx *sql.Tx, acks []RoutineErrorAck) (int, error) {
	if len(acks) == 0 {
		return 0, nil
	}
	stmt, err := tx.Prepare(importRoutineErrorAckUpsertSQL)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	updated := 0
	for _, ack := range acks {
		botID := strings.TrimSpace(ack.BotID)
		routineID := strings.TrimSpace(ack.RoutineID)
		if botID == "" || routineID == "" {
			continue
		}
		ackedAt := NormalizeTimestampUTC(ack.AckedAt)
		if ackedAt == "" {
			ackedAt = formatFixedUTC(time.Now())
		}
		res, err := stmt.Exec(botID, routineID, strings.TrimSpace(ack.AckedRunID), NormalizeTimestampUTC(ack.AckedWatchAt), ackedAt, strings.TrimSpace(ack.OriginHost))
		if err != nil {
			return updated, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			updated++
		}
	}
	return updated, nil
}

const importRoutineWatchStateUpsertSQL = `
	INSERT INTO routine_watch_state(bot_id, routine_id, last_hash, last_exit_code, last_checked_at, last_triggered_at)
	VALUES (?, ?, ?, ?, ?, ?)
	ON CONFLICT(bot_id, routine_id) DO UPDATE SET
		last_hash         = excluded.last_hash,
		last_exit_code    = excluded.last_exit_code,
		last_checked_at   = excluded.last_checked_at,
		last_triggered_at = CASE WHEN excluded.last_triggered_at > routine_watch_state.last_triggered_at THEN excluded.last_triggered_at ELSE routine_watch_state.last_triggered_at END
	WHERE excluded.last_checked_at > routine_watch_state.last_checked_at
	   OR (excluded.last_checked_at = routine_watch_state.last_checked_at AND routine_watch_state.last_exit_code != 0 AND excluded.last_exit_code = 0)
`

func (s *Store) ExportRoutineWatchStatesSince(afterAt string, limit int) ([]RoutineWatchState, string, error) {
	if s == nil || s.reader() == nil {
		return nil, afterAt, nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	afterNorm := strings.TrimSpace(afterAt)
	var (
		rows *sql.Rows
		err  error
	)
	if afterNorm == "" {
		rows, err = s.reader().Query(`
			SELECT bot_id, routine_id, last_hash, last_exit_code, last_checked_at, last_triggered_at
			FROM routine_watch_state
			WHERE last_checked_at != ''
			ORDER BY last_checked_at ASC, bot_id ASC, routine_id ASC
			LIMIT ?
		`, limit)
	} else {
		normTS := NormalizeTimestampUTC(afterNorm)
		rows, err = s.reader().Query(`
			SELECT bot_id, routine_id, last_hash, last_exit_code, last_checked_at, last_triggered_at
			FROM routine_watch_state
			WHERE last_checked_at > ?
			ORDER BY last_checked_at ASC, bot_id ASC, routine_id ASC
			LIMIT ?
		`, normTS, limit)
	}
	if err != nil {
		return nil, afterAt, err
	}
	defer rows.Close()
	var out []RoutineWatchState
	next := afterAt
	for rows.Next() {
		var ws RoutineWatchState
		if err := rows.Scan(&ws.BotID, &ws.RoutineID, &ws.LastHash, &ws.LastExitCode, &ws.LastCheckedAt, &ws.LastTriggeredAt); err != nil {
			return nil, afterAt, err
		}
		ws.LastCheckedAt = NormalizeTimestampUTC(ws.LastCheckedAt)
		ws.LastTriggeredAt = NormalizeTimestampUTC(ws.LastTriggeredAt)
		out = append(out, ws)
		if ws.LastCheckedAt > next {
			next = ws.LastCheckedAt
		}
	}
	return out, next, rows.Err()
}

func (s *Store) ImportRoutineWatchStates(states []RoutineWatchState) (int, error) {
	if s == nil || s.db == nil || len(states) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	updated, err := s.importRoutineWatchStatesTx(tx, states)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if updated > 0 {
		s.routineErrCache.bump()
		s.routineWatchCache.bump()
	}
	return updated, nil
}

func (s *Store) importRoutineWatchStatesTx(tx *sql.Tx, states []RoutineWatchState) (int, error) {
	if len(states) == 0 {
		return 0, nil
	}
	stmt, err := tx.Prepare(importRoutineWatchStateUpsertSQL)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	updated := 0
	for _, ws := range states {
		botID := strings.TrimSpace(ws.BotID)
		routineID := strings.TrimSpace(ws.RoutineID)
		if botID == "" || routineID == "" {
			continue
		}
		checkedAt := NormalizeTimestampUTC(ws.LastCheckedAt)
		if checkedAt == "" {
			continue
		}
		triggeredAt := NormalizeTimestampUTC(ws.LastTriggeredAt)
		res, err := stmt.Exec(botID, routineID, ws.LastHash, ws.LastExitCode, checkedAt, triggeredAt)
		if err != nil {
			return updated, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			updated++
		}
	}
	return updated, nil
}

// ImportSyncDeltaResult summarizes a single-transaction unified SyncDelta import.
type ImportSyncDeltaResult struct {
	SessionsSynced             int
	Messages                   ImportMessagesResult
	TurnTelemetrySynced        int
	CacheWindowProfilesUpdated int
	RoutineRunsInserted        int
	RoutineAcksSynced          int
	RoutineWatchStatesSynced   int
	BotReadStatesSynced        int
	BotReadStatesChangedBots   []string
	ComposerPredictionsSynced  int
	AppliedComposerPredictions []ComposerPredictionRecord
	PinnedArtifactsSynced      int
	PinnedArtifactsChangedBots []string
	CompactionBlocksSynced     int
	ConflictResolutionsSynced  int
	AppliedConflictResolutions []SyncConflict
}

// ImportSyncDelta applies sessions, messages, turn telemetry, routine runs,
// routine error acks, bot read states, composer predictions, pinned artifacts,
// and compaction blocks from a SyncDelta inside a single atomic SQLite
// transaction, skipping empty slices with zero SQL work and preserving exact
// per-table semantics.
func (s *Store) ImportSyncDelta(delta SyncDelta) (ImportSyncDeltaResult, error) {
	var out ImportSyncDeltaResult
	if s == nil || s.db == nil {
		return out, nil
	}
	if len(delta.Sessions) == 0 && len(delta.Messages) == 0 && len(delta.TurnTelemetry) == 0 && len(delta.RoutineRuns) == 0 && len(delta.RoutineErrorAcks) == 0 && len(delta.RoutineWatchStates) == 0 && len(delta.BotReadStates) == 0 && len(delta.ComposerPredictions) == 0 && len(delta.PinnedArtifacts) == 0 && len(delta.CompactionBlocks) == 0 && len(delta.ConflictResolutions) == 0 {
		return out, nil
	}
	if len(delta.BotReadStates) > 0 {
		s.readStateWriteMu.Lock()
		defer s.readStateWriteMu.Unlock()
	}
	if len(delta.PinnedArtifacts) > 0 {
		s.pinnedArtifactWriteMu.Lock()
		defer s.pinnedArtifactWriteMu.Unlock()
	}
	if len(delta.ConflictResolutions) > 0 {
		s.syncConflictsWriteMu.Lock()
		defer s.syncConflictsWriteMu.Unlock()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	if len(delta.Sessions) > 0 {
		out.SessionsSynced, err = s.importSessionsTx(tx, delta.Sessions)
		if err != nil {
			return ImportSyncDeltaResult{}, err
		}
	}
	var (
		affectedCacheTargets []cachewindow.Target
		trimmedCacheKeys     []string
		insertedCacheObs     map[string]int
	)
	if len(delta.TurnTelemetry) > 0 {
		out.TurnTelemetrySynced, err = s.importTurnTelemetryTx(tx, delta.TurnTelemetry)
		if err != nil {
			return ImportSyncDeltaResult{}, err
		}
		if out.TurnTelemetrySynced > 0 {
			affectedCacheTargets, trimmedCacheKeys, insertedCacheObs, err = s.importCacheWindowObsFromTelemetryTx(tx, delta.TurnTelemetry)
			if err != nil {
				return ImportSyncDeltaResult{}, err
			}
		}
	}
	if len(delta.Messages) > 0 {
		out.Messages, err = s.importMessagesDetailedTx(tx, delta.Messages)
		if err != nil {
			return ImportSyncDeltaResult{}, err
		}
	}
	if len(delta.RoutineRuns) > 0 {
		out.RoutineRunsInserted, err = s.importRoutineRunsTx(tx, delta.RoutineRuns)
		if err != nil {
			return ImportSyncDeltaResult{}, err
		}
	}
	if len(delta.RoutineErrorAcks) > 0 {
		out.RoutineAcksSynced, err = s.importRoutineErrorAcksTx(tx, delta.RoutineErrorAcks)
		if err != nil {
			return ImportSyncDeltaResult{}, err
		}
	}
	if len(delta.RoutineWatchStates) > 0 {
		out.RoutineWatchStatesSynced, err = s.importRoutineWatchStatesTx(tx, delta.RoutineWatchStates)
		if err != nil {
			return ImportSyncDeltaResult{}, err
		}
	}
	if len(delta.BotReadStates) > 0 {
		out.BotReadStatesChangedBots, err = s.importBotReadStatesTx(tx, delta.BotReadStates)
		if err != nil {
			return ImportSyncDeltaResult{}, err
		}
		out.BotReadStatesSynced = len(out.BotReadStatesChangedBots)
	}
	if len(delta.ComposerPredictions) > 0 {
		out.AppliedComposerPredictions, err = s.importComposerPredictionsTx(tx, delta.ComposerPredictions)
		if err != nil {
			return ImportSyncDeltaResult{}, err
		}
		out.ComposerPredictionsSynced = len(out.AppliedComposerPredictions)
	}
	if len(delta.PinnedArtifacts) > 0 {
		out.PinnedArtifactsChangedBots, err = s.importPinnedArtifactsTx(tx, delta.PinnedArtifacts)
		if err != nil {
			return ImportSyncDeltaResult{}, err
		}
		out.PinnedArtifactsSynced = len(out.PinnedArtifactsChangedBots)
	}
	var appliedCompactionBlocks []importedCompactionBlock
	if len(delta.CompactionBlocks) > 0 {
		appliedCompactionBlocks, err = s.importCompactionBlocksTx(tx, delta.CompactionBlocks)
		if err != nil {
			return ImportSyncDeltaResult{}, err
		}
		out.CompactionBlocksSynced = len(appliedCompactionBlocks)
	}
	if len(delta.ConflictResolutions) > 0 {
		out.AppliedConflictResolutions, err = s.importSyncConflictResolutionsTx(tx, delta.ConflictResolutions)
		if err != nil {
			return ImportSyncDeltaResult{}, err
		}
		out.ConflictResolutionsSynced = len(out.AppliedConflictResolutions)
	}
	if err := tx.Commit(); err != nil {
		return ImportSyncDeltaResult{}, err
	}
	if out.ConflictResolutionsSynced > 0 {
		s.syncConflictsCache.bump()
	}
	if len(delta.Sessions) > 0 {
		s.activeSessionCache.bump()
	}
	s.applyImportedMessagesPostCommit(out.Messages)
	if len(appliedCompactionBlocks) > 0 {
		s.applyImportedCompactionBlocksToCache(appliedCompactionBlocks)
	}
	for _, bid := range out.BotReadStatesChangedBots {
		s.invalidateReadStateCache(bid)
	}
	if out.RoutineRunsInserted > 0 || out.RoutineAcksSynced > 0 || out.RoutineWatchStatesSynced > 0 {
		s.routineErrCache.bump()
	}
	if out.RoutineRunsInserted > 0 {
		s.latestRoutineRunCache.bump()
		s.routineSlotDoneCache.bump()
		s.routineWatchCache.bump()
	} else if out.RoutineWatchStatesSynced > 0 {
		s.routineWatchCache.bump()
	}
	if out.RoutineAcksSynced > 0 {
		s.routineAckMapCache.bump()
	}
	if len(insertedCacheObs) > 0 {
		trimmedSet := make(map[string]struct{}, len(trimmedCacheKeys))
		for _, k := range trimmedCacheKeys {
			trimmedSet[k] = struct{}{}
		}
		s.cacheWindowObsMu.Lock()
		if s.cacheWindowObsCounts != nil {
			for k, n := range insertedCacheObs {
				if _, trimmed := trimmedSet[k]; trimmed {
					s.cacheWindowObsCounts[k] = MaxCacheWindowObservationsPerProfile
				} else if cur, known := s.cacheWindowObsCounts[k]; known {
					s.cacheWindowObsCounts[k] = cur + n
				}
			}
		}
		s.cacheWindowObsMu.Unlock()
	}
	if len(affectedCacheTargets) > 0 {
		now := time.Now().UTC()
		for _, target := range affectedCacheTargets {
			updated, rErr := s.RecomputeAndUpsertCacheWindowProfile(target, false, false, now)
			if rErr != nil {
				return out, rErr
			}
			if updated {
				out.CacheWindowProfilesUpdated++
			}
		}
	}
	if out.ComposerPredictionsSynced > 0 {
		s.composerPredVer.Add(1)
	}
	return out, nil
}
func (s *Store) HasRoutineSlotKey(slotKey string) bool {
	if s == nil || s.reader() == nil || strings.TrimSpace(slotKey) == "" {
		return false
	}
	sk := strings.TrimSpace(slotKey)
	var dummy int
	if err := s.reader().QueryRow(`SELECT 1 FROM routine_runs WHERE slot_key = ? AND status != 'cancelled' LIMIT 1`, sk).Scan(&dummy); err == nil {
		return true
	}
	return s.reader().QueryRow(`SELECT 1 FROM bot_tasks WHERE slot_key = ? AND status != 'cancelled' LIMIT 1`, sk).Scan(&dummy) == nil
}
func (s *Store) RecentMessagesForHandoff(botID string, limit int) ([]SyncMessageRow, error) {
	if s == nil || s.reader() == nil || strings.TrimSpace(botID) == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 8
	}
	rows, err := s.reader().Query(`
		SELECT id, msg_uid, session_id, bot_id, turn, role, sender, recipient,
		       text, media_json, tools_json, duration_ms, cost_usd,
		       input_tokens, output_tokens, client_msg_id, origin_host, created_at
		FROM messages
		WHERE bot_id = ? AND role != 'internal' AND role IN ('user', 'assistant', 'agent_reply') AND text != ''
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, botID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var desc []SyncMessageRow
	for rows.Next() {
		var r SyncMessageRow
		if err := rows.Scan(&r.RowID, &r.MsgUID, &r.SessionID, &r.BotID, &r.Turn, &r.Role, &r.Sender, &r.Recipient, &r.Text, &r.MediaJSON, &r.ToolsJSON, &r.DurationMs, &r.CostUSD, &r.InputTokens, &r.OutputTokens, &r.ClientMsgID, &r.OriginHost, &r.CreatedAt); err != nil {
			return nil, err
		}
		desc = append(desc, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(desc)-1; i < j; i, j = i+1, j-1 {
		desc[i], desc[j] = desc[j], desc[i]
	}
	return desc, nil
}

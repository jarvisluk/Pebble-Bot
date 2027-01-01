package state

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const InFlightOwnerBot, InFlightOwnerTask, InFlightStatusRunning, InFlightStatusCompleted, InFlightStatusFailed, maxInFlightPartialTextBytes = "bot", "task", "running", "completed", "failed", 8192

type InFlightRun struct {
	RunID            string   `json:"runId"`
	OwnerKind        string   `json:"ownerKind"`
	OwnerID          string   `json:"ownerId"`
	BotID            string   `json:"botId"`
	SessionID        string   `json:"sessionId,omitempty"`
	RuntimeSessionID string   `json:"runtimeSessionId,omitempty"`
	Harness          string   `json:"harness,omitempty"`
	Model            string   `json:"model,omitempty"`
	TurnNum          int      `json:"turnNum,omitempty"`
	DispatchSeq      int64    `json:"dispatchSeq,omitempty"`
	UserMsgID        string   `json:"userMsgId,omitempty"`
	Prompt           string   `json:"prompt,omitempty"`
	DisplayText      string   `json:"displayText,omitempty"`
	Source           string   `json:"source,omitempty"`
	FromBotID        string   `json:"fromBotId,omitempty"`
	Hop              int      `json:"hop,omitempty"`
	AttachmentsJSON  string   `json:"attachmentsJson,omitempty"`
	StageJSON        string   `json:"stageJson,omitempty"`
	MetaJSON         string   `json:"metaJson,omitempty"`
	RunnerDetached   bool     `json:"runnerDetached,omitempty"`
	LastSeq          int64    `json:"lastSeq,omitempty"`
	PartialText      string   `json:"partialText,omitempty"`
	Tools            []string `json:"tools,omitempty"`
	RecoveryCount    int      `json:"recoveryCount,omitempty"`
	Status           string   `json:"status"`
	Error            string   `json:"error,omitempty"`
	CreatedAt        string   `json:"createdAt"`
	UpdatedAt        string   `json:"updatedAt"`
}

func truncateUTF8Tail(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && (s[start]&0xc0) == 0x80 {
		start++
	}
	return s[start:]
}
func (s *Store) UpsertInFlightRun(r InFlightRun) error {
	if s == nil || s.db == nil {
		return nil
	}
	if r.RunID = strings.TrimSpace(r.RunID); r.RunID == "" {
		return errors.New("inflight run_id is required")
	}
	r.Status = cmp.Or(r.Status, InFlightStatusRunning)
	zzIf(strings.TrimSpace(r.AttachmentsJSON) == "", func() { r.AttachmentsJSON = "[]" })
	zzIf(strings.TrimSpace(r.MetaJSON) == "", func() { r.MetaJSON = "{}" })
	toolsJSON := encodeStringSliceJSONFast(r.Tools)
	now := formatFixedUTC(time.Now())
	zzIf(strings.TrimSpace(r.CreatedAt) == "", func() { r.CreatedAt = now })
	r.UpdatedAt = now
	r.PartialText = truncateUTF8Tail(r.PartialText, maxInFlightPartialTextBytes)
	detached := zzPick(r.RunnerDetached, 1, 0)
	if st := s.getLazyStmt(lazyStmtUpsertInFlightRun); st != nil {
		_, err := st.Exec(
			r.RunID, r.OwnerKind, r.OwnerID, r.BotID, r.SessionID, r.RuntimeSessionID, r.Harness, r.Model, r.TurnNum, r.DispatchSeq, r.UserMsgID, r.Prompt, r.DisplayText, r.Source, r.FromBotID, r.Hop, r.AttachmentsJSON, r.StageJSON, r.MetaJSON, detached, r.LastSeq, r.PartialText, toolsJSON, r.RecoveryCount, r.Status, r.Error, r.CreatedAt, r.UpdatedAt,
		)
		return err
	}
	_, err := s.db.Exec(
		`
		INSERT INTO inflight_runs (
			run_id, owner_kind, owner_id, bot_id, session_id, runtime_session_id,
			harness, model, turn_num, dispatch_seq, user_msg_id, prompt, display_text,
			source, from_bot_id, hop, attachments_json, stage_json, meta_json,
			runner_detached, last_seq, partial_text, tools_json, recovery_count,
			status, error, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(run_id) DO UPDATE SET
			owner_kind = excluded.owner_kind,
			owner_id = excluded.owner_id,
			bot_id = excluded.bot_id,
			session_id = excluded.session_id,
			runtime_session_id = excluded.runtime_session_id,
			harness = excluded.harness,
			model = excluded.model,
			turn_num = excluded.turn_num,
			dispatch_seq = excluded.dispatch_seq,
			user_msg_id = excluded.user_msg_id,
			prompt = excluded.prompt,
			display_text = excluded.display_text,
			source = excluded.source,
			from_bot_id = excluded.from_bot_id,
			hop = excluded.hop,
			attachments_json = excluded.attachments_json,
			stage_json = excluded.stage_json,
			meta_json = excluded.meta_json,
			runner_detached = excluded.runner_detached,
			last_seq = excluded.last_seq,
			partial_text = excluded.partial_text,
			tools_json = excluded.tools_json,
			recovery_count = excluded.recovery_count,
			status = excluded.status,
			error = excluded.error,
			updated_at = excluded.updated_at
	`,
		r.RunID, r.OwnerKind, r.OwnerID, r.BotID, r.SessionID, r.RuntimeSessionID, r.Harness, r.Model, r.TurnNum, r.DispatchSeq, r.UserMsgID, r.Prompt, r.DisplayText, r.Source, r.FromBotID, r.Hop, r.AttachmentsJSON, r.StageJSON, r.MetaJSON, detached, r.LastSeq, r.PartialText, toolsJSON, r.RecoveryCount, r.Status, r.Error, r.CreatedAt, r.UpdatedAt,
	)
	return err
}
func encodeStringSliceJSONFast(ss []string) string {
	if len(ss) == 0 {
		return "[]"
	}
	total := 2 + (len(ss)-1) + 2*len(ss)
	for _, s := range ss {
		total += len(s)
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c < 0x20 || c >= 0x7f || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
				if b, err := json.Marshal(ss); err == nil {
					return string(b)
				}
				return "[]"
			}
		}
	}
	var b strings.Builder
	b.Grow(total)
	b.WriteByte('[')
	for i, s := range ss {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('"')
		b.WriteString(s)
		b.WriteByte('"')
	}
	b.WriteByte(']')
	return b.String()
}
func (s *Store) UpdateInFlightRunProgress(runID string, lastSeq int64, runtimeSessionID, partialText string, tools []string) error {
	if s == nil || s.db == nil {
		return nil
	}
	if runID = strings.TrimSpace(runID); runID == "" {
		return nil
	}
	toolsJSON := encodeStringSliceJSONFast(tools)
	partialText = truncateUTF8Tail(partialText, maxInFlightPartialTextBytes)
	now := formatFixedUTC(time.Now())
	rtSID := strings.TrimSpace(runtimeSessionID)
	if st := s.getLazyStmt(lazyStmtUpdateInFlightRunProgress); st != nil {
		_, err := st.Exec(lastSeq, lastSeq, rtSID, rtSID, partialText, toolsJSON, now, runID)
		return err
	}
	_, err := s.db.Exec(
		`
		UPDATE inflight_runs
		SET last_seq = CASE WHEN ? > last_seq THEN ? ELSE last_seq END,
		    runtime_session_id = CASE WHEN ? <> '' THEN ? ELSE runtime_session_id END,
		    partial_text = ?,
		    tools_json = ?,
		    updated_at = ?
		WHERE run_id = ?
	`,
		lastSeq, lastSeq, rtSID, rtSID, partialText, toolsJSON, now, runID,
	)
	return err
}
func (s *Store) UpdateInFlightRunMeta(runID, metaJSON string) error {
	if s == nil || s.db == nil {
		return nil
	}
	if runID = strings.TrimSpace(runID); runID == "" {
		return nil
	}
	metaJSON = strings.TrimSpace(metaJSON)
	if metaJSON == "" {
		metaJSON = "{}"
	}
	now := formatFixedUTC(time.Now())
	_, err := s.db.Exec(`UPDATE inflight_runs SET meta_json = ?, updated_at = ? WHERE run_id = ?`, metaJSON, now, runID)
	return err
}
func (s *Store) IncrementInFlightRunRecovery(runID string) (int, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	if runID = strings.TrimSpace(runID); runID == "" {
		return 0, nil
	}
	now := formatFixedUTC(time.Now())
	var count int
	var err error
	if st := s.getLazyStmt(lazyStmtIncrementInFlightRunRecovery); st != nil {
		err = st.QueryRow(now, runID).Scan(&count)
	} else {
		err = s.db.QueryRow(
			`
		UPDATE inflight_runs
		SET recovery_count = recovery_count + 1,
		    runner_detached = 0,
		    last_seq = 0,
		    updated_at = ?
		WHERE run_id = ?
		RETURNING recovery_count
	`,
			now, runID,
		).Scan(&count)
	}
	if err != nil {
		return 0, err
	}
	return count, nil
}
func (s *Store) DeleteInFlightRun(runID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	if runID = strings.TrimSpace(runID); runID == "" {
		return nil
	}
	if st := s.getLazyStmt(lazyStmtDeleteInFlightRun); st != nil {
		_, err := st.Exec(runID)
		return err
	}
	_, err := s.db.Exec(`DELETE FROM inflight_runs WHERE run_id = ?`, runID)
	return err
}
func (s *Store) DeleteInFlightRunsByOwner(ownerKind, ownerID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	if st := s.getLazyStmt(lazyStmtDeleteInFlightRunsByOwner); st != nil {
		_, err := st.Exec(ownerKind, ownerID)
		return err
	}
	_, err := s.db.Exec(`DELETE FROM inflight_runs WHERE owner_kind = ? AND owner_id = ?`, ownerKind, ownerID)
	return err
}
func scanInFlightRun(scan func(dest ...any) error) (InFlightRun, error) {
	var r InFlightRun
	var detached int
	var toolsJSON string
	if err := scan(&r.RunID, &r.OwnerKind, &r.OwnerID, &r.BotID, &r.SessionID, &r.RuntimeSessionID, &r.Harness, &r.Model, &r.TurnNum, &r.DispatchSeq, &r.UserMsgID, &r.Prompt, &r.DisplayText, &r.Source, &r.FromBotID, &r.Hop, &r.AttachmentsJSON, &r.StageJSON, &r.MetaJSON, &detached, &r.LastSeq, &r.PartialText, &toolsJSON, &r.RecoveryCount, &r.Status, &r.Error, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return InFlightRun{}, err
	}
	r.RunnerDetached = detached != 0
	if toolsJSON != "" && toolsJSON != "[]" {
		_ = json.Unmarshal([]byte(toolsJSON), &r.Tools)
	}
	return r, nil
}
func (s *Store) GetInFlightRun(runID string) (InFlightRun, bool, error) {
	if s == nil || s.reader() == nil {
		return InFlightRun{}, false, nil
	}
	row := s.reader().QueryRow(
		`
		SELECT run_id, owner_kind, owner_id, bot_id, session_id, runtime_session_id,
		       harness, model, turn_num, dispatch_seq, user_msg_id, prompt, display_text,
		       source, from_bot_id, hop, attachments_json, stage_json, meta_json,
		       runner_detached, last_seq, partial_text, tools_json, recovery_count,
		       status, error, created_at, updated_at
		FROM inflight_runs
		WHERE run_id = ?
	`,
		strings.TrimSpace(runID),
	)
	r, err := scanInFlightRun(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return InFlightRun{}, false, nil
	}
	if err != nil {
		return InFlightRun{}, false, err
	}
	return r, true, nil
}
func parseInFlightTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if ts, ok := parseFixedUTC(s); ok {
		return ts, true
	}
	if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return ts.UTC(), true
	}
	if ts, err := time.Parse(time.RFC3339, s); err == nil {
		return ts.UTC(), true
	}
	return time.Time{}, false
}

// ListStaleDetachedInFlightRuns returns running inflight runs with runner_detached=1.
// Age is evaluated from created_at (falling back to updated_at only when created_at is
// empty or unparseable) so repeated UpsertInFlightRun calls refreshing updated_at cannot
// keep a zombie run alive indefinitely. When maxAge <= 0, all detached running rows are returned.
func (s *Store) ListStaleDetachedInFlightRuns(now time.Time, maxAge time.Duration) ([]InFlightRun, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	rows, err := s.reader().Query(
		`
		SELECT run_id, owner_kind, owner_id, bot_id, session_id, runtime_session_id,
		       harness, model, turn_num, dispatch_seq, user_msg_id, prompt, display_text,
		       source, from_bot_id, hop, attachments_json, stage_json, meta_json,
		       runner_detached, last_seq, partial_text, tools_json, recovery_count,
		       status, error, created_at, updated_at
		FROM inflight_runs
		WHERE status = ? AND runner_detached = 1
		ORDER BY created_at ASC
	`,
		InFlightStatusRunning,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	var out []InFlightRun
	for rows.Next() {
		r, err := scanInFlightRun(rows.Scan)
		if err != nil {
			return nil, err
		}
		if maxAge > 0 {
			ts, ok := parseInFlightTimestamp(r.CreatedAt)
			if !ok {
				ts, ok = parseInFlightTimestamp(r.UpdatedAt)
			}
			if !ok || now.Sub(ts) <= maxAge {
				continue
			}
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
func (s *Store) ListRunningInFlightRuns() ([]InFlightRun, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	rows, err := s.reader().Query(
		`
		SELECT run_id, owner_kind, owner_id, bot_id, session_id, runtime_session_id,
		       harness, model, turn_num, dispatch_seq, user_msg_id, prompt, display_text,
		       source, from_bot_id, hop, attachments_json, stage_json, meta_json,
		       runner_detached, last_seq, partial_text, tools_json, recovery_count,
		       status, error, created_at, updated_at
		FROM inflight_runs
		WHERE status = ?
		ORDER BY created_at ASC
	`,
		InFlightStatusRunning,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InFlightRun
	for rows.Next() {
		r, err := scanInFlightRun(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

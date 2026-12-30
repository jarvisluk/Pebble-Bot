package state

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const DeliveryTargetBot, DeliveryTargetTask, DeliveryStatusPending, DeliveryStatusInFlight, DeliveryStatusAcked, DeliveryStatusDead, DeliveryPriorityFront, DeliveryPriorityUser, DeliveryPriorityAgent, DeliveryPriorityMaintenance, DeliveryModeQueue, DeliveryModeQueuedFront = "bot", "task", "pending", "in_flight", "acked", "dead", 10, 20, 30, 40, "queue", "queued_front"
const QueuedKindUser, QueuedKindTask, QueuedKindBot, QueuedKindRoutine, QueuedKindRipple, QueuedKindSystem = "user", "task", "bot", "routine", "ripple", "system"

type AgentDelivery struct {
	ID          int64  `json:"id"`
	TargetKind  string `json:"targetKind"`
	TargetID    string `json:"targetId"`
	Source      string `json:"source,omitempty"`
	BoardSeq    int64  `json:"boardSeq,omitempty"`
	PayloadJSON string `json:"payloadJson,omitempty"`
	Status      string `json:"status"`
	DispatchSeq int64  `json:"dispatchSeq,omitempty"`
	Priority    int    `json:"priority,omitempty"`
	Mode        string `json:"mode,omitempty"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
}
type QueuedItem struct {
	ID          int64           `json:"id"`
	Text        string          `json:"text"`
	Preview     string          `json:"preview"`
	Kind        string          `json:"kind,omitempty"`
	Editable    bool            `json:"editable"`
	Source      string          `json:"source,omitempty"`
	FromBotID   string          `json:"fromBotId,omitempty"`
	Mode        string          `json:"mode"`
	Priority    int             `json:"priority,omitempty"`
	Media         []MessageMedia        `json:"media,omitempty"`
	ReplyTo       *MessageReplyTo       `json:"replyTo,omitempty"`
	ForwardedFrom *MessageForwardedFrom `json:"forwardedFrom,omitempty"`
	ClientMsgID   string                `json:"clientMsgId,omitempty"`
	CreatedAt   string          `json:"createdAt"`
}

func ClassifyQueuedItem(source, fromBotID string) (string, bool) {
	if strings.TrimSpace(fromBotID) != "" {
		return QueuedKindBot, false
	}
	src := strings.ToLower(strings.TrimSpace(source))
	switch {
	case strings.HasPrefix(src, "bot:") || strings.HasPrefix(src, "bot_reply:"):
		return QueuedKindBot, false
	case src == "task" || strings.HasPrefix(src, "task:"):
		return QueuedKindTask, false
	case src == "ripple" || strings.HasPrefix(src, "ripple:"):
		return QueuedKindRipple, false
	case src == "routine" || strings.HasPrefix(src, "routine:"):
		return QueuedKindRoutine, false
	case src == "system" || strings.HasPrefix(src, "system:") || src == "card" || strings.HasPrefix(src, "card:") || src == "terminal" || strings.HasPrefix(src, "terminal:") || src == "webhook" || src == "auto_compact":
		return QueuedKindSystem, false
	default:
		return QueuedKindUser, true
	}
}
func parseBracketTaskHeader(line string) (label string, prefix string, ok bool) {
	line = strings.TrimSpace(line)
	var rest string
	switch {
	case strings.HasPrefix(line, "[Task completed:"):
		rest = strings.TrimSpace(strings.TrimPrefix(line, "[Task completed:"))
	case strings.HasPrefix(line, "[Task failed:"):
		rest, prefix = strings.TrimSpace(strings.TrimPrefix(line, "[Task failed:")), "Failed: "
	case strings.HasPrefix(line, "[Task cancelled:"):
		rest, prefix = strings.TrimSpace(strings.TrimPrefix(line, "[Task cancelled:")), "Cancelled: "
	default:
		return "", "", false
	}
	if strings.HasSuffix(rest, "]") {
		rest = strings.TrimSpace(strings.TrimSuffix(rest, "]"))
	}
	if idx := strings.Index(rest, " (id="); idx > 0 {
		rest = strings.TrimSpace(rest[:idx])
	}
	if rest == "" {
		return "", prefix, false
	}
	return rest, prefix, true
}
func FormatQueuedDisplayText(kind, raw string) string {
	if raw = strings.TrimSpace(raw); raw == "" {
		return ""
	}
	switch kind {
	case QueuedKindTask:
		lines := strings.Split(raw, "\n")
		first := strings.TrimSpace(lines[0])
		if label, prefix, ok := parseBracketTaskHeader(first); ok {
			return prefix + label
		}
		if strings.HasPrefix(first, "[Coalesced task completions") {
			var labels []string
			for _, ln := range lines[1:] {
				if label, prefix, ok := parseBracketTaskHeader(ln); ok {
					labels = append(labels, prefix+label)
				}
			}
			if len(labels) > 0 {
				return strings.Join(labels, " · ")
			}
		}
		if cleaned, lbl := StripSystemPromptPrefixes(raw); cleaned != "" {
			return cleaned
		} else if lbl != "" {
			return lbl
		}
		return raw
	case QueuedKindBot, QueuedKindRoutine, QueuedKindRipple, QueuedKindSystem:
		if cleaned, lbl := StripSystemPromptPrefixes(raw); cleaned != "" {
			return cleaned
		} else if lbl != "" {
			return lbl
		}
		return raw
	default:
		return raw
	}
}

const agentDeliverySelectCols = `
  id, target_kind, target_id, source, board_seq, payload_json,
  status, dispatch_seq, priority, mode, created_at, updated_at
`

func scanAgentDelivery(scanner interface{ Scan(...any) error }) (AgentDelivery, error) {
	var d AgentDelivery
	if err := scanner.Scan(&d.ID, &d.TargetKind, &d.TargetID, &d.Source, &d.BoardSeq, &d.PayloadJSON, &d.Status, &d.DispatchSeq, &d.Priority, &d.Mode, &d.CreatedAt, &d.UpdatedAt); err != nil {
		return AgentDelivery{}, err
	}
	return d, nil
}
func normalizeAgentDelivery(d AgentDelivery) (AgentDelivery, error) {
	d.TargetKind = strings.ToLower(strings.TrimSpace(d.TargetKind))
	d.TargetID = strings.TrimSpace(d.TargetID)
	d.Source = strings.TrimSpace(d.Source)
	d.PayloadJSON = strings.TrimSpace(d.PayloadJSON)
	d.Status = strings.ToLower(strings.TrimSpace(d.Status))
	switch d.TargetKind {
	case DeliveryTargetBot, DeliveryTargetTask:
	default:
		return AgentDelivery{}, fmt.Errorf("invalid delivery target_kind %q", d.TargetKind)
	}
	if d.TargetID == "" {
		return AgentDelivery{}, errors.New("delivery target_id is required")
	}
	d.PayloadJSON = cmp.Or(d.PayloadJSON, "{}")
	d.Status = cmp.Or(d.Status, DeliveryStatusPending)
	switch d.Status {
	case DeliveryStatusPending, DeliveryStatusInFlight, DeliveryStatusAcked, DeliveryStatusDead:
	default:
		return AgentDelivery{}, fmt.Errorf("invalid delivery status %q", d.Status)
	}
	d.BoardSeq = max(d.BoardSeq, 0)
	if d.DispatchSeq = max(d.DispatchSeq, 0); d.Priority <= 0 {
		d.Priority = DeliveryPriorityUser
	}
	d.Mode = strings.ToLower(strings.TrimSpace(d.Mode))
	d.Mode = cmp.Or(d.Mode, DeliveryModeQueue)
	switch d.Mode {
	case DeliveryModeQueue, DeliveryModeQueuedFront:
	default:
		d.Mode = DeliveryModeQueue
	}
	if strings.TrimSpace(d.CreatedAt) == "" {
		d.CreatedAt = formatFixedUTC(time.Now())
	} else {
		d.CreatedAt = NormalizeTimestampUTC(d.CreatedAt)
	}
	if strings.TrimSpace(d.UpdatedAt) == "" {
		d.UpdatedAt = d.CreatedAt
	} else {
		d.UpdatedAt = NormalizeTimestampUTC(d.UpdatedAt)
	}
	return d, nil
}
func (s *Store) bumpDeliveryVersion() {
	if s != nil {
		s.deliveryVer.Add(1)
		s.pendingDelivCountCache.bump()
	}
}
func (s *Store) EnqueueAgentDelivery(d AgentDelivery) (AgentDelivery, error) {
	if s == nil || s.db == nil {
		return AgentDelivery{}, errors.New("state store unavailable")
	}
	d, err := normalizeAgentDelivery(d)
	if err != nil {
		return AgentDelivery{}, err
	}
	var res sql.Result
	if st := s.getLazyStmt(lazyStmtEnqueueDelivery); st != nil {
		res, err = st.Exec(
			d.TargetKind, d.TargetID, d.Source, d.BoardSeq, d.PayloadJSON, d.Status, d.DispatchSeq, d.Priority, d.Mode, d.CreatedAt, d.UpdatedAt,
		)
	} else {
		res, err = s.db.Exec(
			`
		INSERT INTO agent_deliveries(
			target_kind, target_id, source, board_seq, payload_json,
			status, dispatch_seq, priority, mode, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
			d.TargetKind, d.TargetID, d.Source, d.BoardSeq, d.PayloadJSON, d.Status, d.DispatchSeq, d.Priority, d.Mode, d.CreatedAt, d.UpdatedAt,
		)
	}
	if err != nil {
		return AgentDelivery{}, err
	}
	id, _ := res.LastInsertId()
	d.ID = id
	s.bumpDeliveryVersion()
	return d, nil
}
func (s *Store) ClaimPendingDeliveries(targetKind, targetID string, dispatchSeq int64, limit int) ([]AgentDelivery, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("state store unavailable")
	}
	targetKind, targetID = strings.ToLower(strings.TrimSpace(targetKind)), strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" {
		return []AgentDelivery{}, nil
	}
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 1000)
	now := formatFixedUTC(time.Now())
	if st := s.getLazyStmt(lazyStmtClaimPendingDeliveries); st != nil {
		rows, err := st.Query(dispatchSeq, now, targetKind, targetID, limit)
		if err != nil {
			return nil, err
		}
		out := make([]AgentDelivery, 0, min(limit, 16))
		for rows.Next() {
			d, scanErr := scanAgentDelivery(rows)
			if scanErr != nil {
				_ = rows.Close()
				return nil, scanErr
			}
			out = append(out, d)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
		if len(out) == 0 {
			return []AgentDelivery{}, nil
		}
		if len(out) > 1 {
			slices.SortFunc(out, func(a, b AgentDelivery) int {
				if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
					return c
				}
				return cmp.Compare(a.ID, b.ID)
			})
		}
		s.bumpDeliveryVersion()
		return out, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Query(
		`
		SELECT `+agentDeliverySelectCols+`
		FROM agent_deliveries
		WHERE target_kind = ? AND target_id = ? AND status = 'pending'
		ORDER BY priority ASC, id ASC
		LIMIT ?
	`,
		targetKind, targetID, limit,
	)
	if err != nil {
		return nil, err
	}
	var claimed []AgentDelivery
	for rows.Next() {
		d, scanErr := scanAgentDelivery(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		claimed = append(claimed, d)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if _ = rows.Close(); len(claimed) == 0 {
		return []AgentDelivery{}, nil
	}
	stmt, err := tx.Prepare(`
		UPDATE agent_deliveries
		SET status = 'in_flight', dispatch_seq = ?, updated_at = ?
		WHERE id = ? AND status = 'pending'
	`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	out := make([]AgentDelivery, 0, len(claimed))
	for _, d := range claimed {
		res, execErr := stmt.Exec(dispatchSeq, now, d.ID)
		if execErr != nil {
			return nil, execErr
		}
		if n, _ := res.RowsAffected(); n > 0 {
			d.Status = DeliveryStatusInFlight
			d.DispatchSeq = dispatchSeq
			d.UpdatedAt = now
			out = append(out, d)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if len(out) > 0 {
		s.bumpDeliveryVersion()
	}
	return out, nil
}
func (s *Store) AckDeliveriesByDispatch(targetKind, targetID string, dispatchSeq int64) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("state store unavailable")
	}
	targetKind, targetID = strings.ToLower(strings.TrimSpace(targetKind)), strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" {
		return 0, nil
	}
	now := formatFixedUTC(time.Now())
	var res sql.Result
	var err error
	if st := s.getLazyStmt(lazyStmtAckDeliveries); st != nil {
		res, err = st.Exec(now, targetKind, targetID, dispatchSeq)
	} else {
		res, err = s.db.Exec(
			`
		UPDATE agent_deliveries
		SET status = 'acked', updated_at = ?
		WHERE target_kind = ? AND target_id = ? AND status = 'in_flight' AND dispatch_seq = ?
	`,
			now, targetKind, targetID, dispatchSeq,
		)
	}
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if n > 0 {
		s.bumpDeliveryVersion()
	}
	return n, err
}
func (s *Store) ReleaseInFlightDeliveries(targetKind, targetID string, dispatchSeq int64) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("state store unavailable")
	}
	targetKind, targetID = strings.ToLower(strings.TrimSpace(targetKind)), strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" {
		return 0, nil
	}
	now := formatFixedUTC(time.Now())
	var res sql.Result
	var err error
	if st := s.getLazyStmt(lazyStmtReleaseDeliveries); st != nil {
		res, err = st.Exec(now, targetKind, targetID, dispatchSeq)
	} else {
		res, err = s.db.Exec(
			`
		UPDATE agent_deliveries
		SET status = 'pending', dispatch_seq = 0, updated_at = ?
		WHERE target_kind = ? AND target_id = ? AND status = 'in_flight' AND dispatch_seq = ?
	`,
			now, targetKind, targetID, dispatchSeq,
		)
	}
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if n > 0 {
		s.bumpDeliveryVersion()
	}
	return n, err
}
func (s *Store) MarkDeliveriesDead(targetKind, targetID string) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("state store unavailable")
	}
	targetKind, targetID = strings.ToLower(strings.TrimSpace(targetKind)), strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" {
		return 0, nil
	}
	now := formatFixedUTC(time.Now())
	var (
		res sql.Result
		err error
	)
	if st := s.getLazyStmt(lazyStmtMarkDeliveriesDead); st != nil {
		res, err = st.Exec(now, targetKind, targetID)
	} else {
		res, err = s.db.Exec(
			`
		UPDATE agent_deliveries
		SET status = 'dead', updated_at = ?
		WHERE target_kind = ? AND target_id = ? AND status IN ('pending', 'in_flight')
	`,
			now, targetKind, targetID,
		)
	}
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if n > 0 {
		s.bumpDeliveryVersion()
	}
	return n, err
}
func (s *Store) ListPendingDeliveries(targetKind, targetID string, limit int) ([]AgentDelivery, error) {
	if s == nil || s.reader() == nil {
		return []AgentDelivery{}, nil
	}
	targetKind, targetID = strings.ToLower(strings.TrimSpace(targetKind)), strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" {
		return []AgentDelivery{}, nil
	}
	if targetKind == DeliveryTargetTask {
		dver := s.deliveryVer.Load()
		s.delivCacheMu.RLock()
		knownEmpty := s.taskDelivVer == dver+1 && s.taskDelivCnt == 0
		s.delivCacheMu.RUnlock()
		if knownEmpty {
			return []AgentDelivery{}, nil
		}
	}
	countKey := pendingDelivCacheKey{targetKind: targetKind, targetID: targetID}
	cachedCnt, countVer, countHit := s.pendingDelivCountCache.get(countKey)
	if countHit && cachedCnt == 0 {
		return []AgentDelivery{}, nil
	}
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 1000)
	var rows *sql.Rows
	var err error
	if st := s.getLazyStmt(lazyStmtListPendingDeliveries); st != nil {
		rows, err = st.Query(targetKind, targetID, limit)
	} else {
		rows, err = s.reader().Query(
			`
		SELECT `+agentDeliverySelectCols+`
		FROM agent_deliveries
		WHERE target_kind = ? AND target_id = ? AND status = 'pending'
		ORDER BY priority ASC, id ASC
		LIMIT ?
	`,
			targetKind, targetID, limit,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AgentDelivery, 0, min(limit, 32))
	for rows.Next() {
		d, scanErr := scanAgentDelivery(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		s.pendingDelivCountCache.put(countKey, countVer, 0, 256)
	}
	return out, nil
}
func (s *Store) ListPendingDeliveriesBatch(targetKind string, targetIDs []string, perTargetLimit int) (map[string][]AgentDelivery, error) {
	out := make(map[string][]AgentDelivery)
	if s == nil || s.reader() == nil || len(targetIDs) == 0 {
		return out, nil
	}
	if targetKind = strings.ToLower(strings.TrimSpace(targetKind)); targetKind == "" {
		return out, nil
	}
	if targetKind == DeliveryTargetTask {
		dver := s.deliveryVer.Load()
		s.delivCacheMu.RLock()
		knownEmpty := s.taskDelivVer == dver+1 && s.taskDelivCnt == 0
		s.delivCacheMu.RUnlock()
		if knownEmpty {
			return out, nil
		}
	}
	if perTargetLimit <= 0 {
		perTargetLimit = 100
	}
	perTargetLimit = min(perTargetLimit, 1000)
	unique, seen := make([]string, 0, len(targetIDs)), make(map[string]struct{}, len(targetIDs))
	for _, raw := range targetIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id], unique = struct{}{}, append(unique, id)
	}
	if len(unique) == 0 {
		return out, nil
	}
	if dverBefore := s.deliveryVer.Load(); targetKind == DeliveryTargetTask {
		var hasAny int
		if err := s.reader().QueryRow(`SELECT EXISTS(SELECT 1 FROM agent_deliveries WHERE target_kind = 'task' AND status = 'pending' LIMIT 1)`).Scan(&hasAny); err == nil && hasAny == 0 {
			if s.deliveryVer.Load() == dverBefore {
				s.delivCacheMu.Lock()
				s.taskDelivVer, s.taskDelivCnt = dverBefore+1, 0
				s.delivCacheMu.Unlock()
			}
			return out, nil
		}
	}
	const chunkSize = 500
	for start := 0; start < len(unique); start += chunkSize {
		end := min(start+chunkSize, len(unique))
		chunk := unique[start:end]
		placeholders, args := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ","), make([]any, 0, len(chunk)+1)
		args = append(args, targetKind)
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := s.reader().Query(
			`
			SELECT `+agentDeliverySelectCols+`
			FROM agent_deliveries
			WHERE target_kind = ? AND status = 'pending' AND target_id IN (`+placeholders+`)
			ORDER BY target_id ASC, priority ASC, id ASC
		`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			d, scanErr := scanAgentDelivery(rows)
			if scanErr != nil {
				_ = rows.Close()
				return nil, scanErr
			}
			if len(out[d.TargetID]) < perTargetLimit {
				out[d.TargetID] = append(out[d.TargetID], d)
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}
func (s *Store) RecoverInFlightDeliveries() (int64, error) {
	return s.RecoverInFlightDeliveriesExcept(nil)
}

func (s *Store) RecoverInFlightDeliveriesExcept(protectedTaskIDs map[string]bool) (int64, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	now := formatFixedUTC(time.Now())
	deadRes, err := tx.Exec(
		`
		UPDATE agent_deliveries
		SET status = 'dead', updated_at = ?
		WHERE target_kind = 'task'
		  AND status IN ('pending', 'in_flight')
		  AND (
		    NOT EXISTS (SELECT 1 FROM bot_tasks bt WHERE bt.id = agent_deliveries.target_id)
		    OR EXISTS (
		      SELECT 1 FROM bot_tasks bt
		      WHERE bt.id = agent_deliveries.target_id
		        AND bt.status IN ('completed', 'failed', 'cancelled')
		    )
		  )
	`,
		now,
	)
	if err != nil {
		return 0, err
	}
	deadN, _ := deadRes.RowsAffected()
	var (
		resetRes sql.Result
	)
	var excludeIDs []string
	for id, keep := range protectedTaskIDs {
		if keep && strings.TrimSpace(id) != "" {
			excludeIDs = append(excludeIDs, strings.TrimSpace(id))
		}
	}
	if len(excludeIDs) == 0 {
		resetRes, err = tx.Exec(
			`
			UPDATE agent_deliveries
			SET status = 'pending', dispatch_seq = 0, updated_at = ?
			WHERE status = 'in_flight'
		`,
			now,
		)
	} else {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(excludeIDs)), ",")
		args := make([]any, 0, len(excludeIDs)+1)
		args = append(args, now)
		for _, id := range excludeIDs {
			args = append(args, id)
		}
		resetRes, err = tx.Exec(
			`
			UPDATE agent_deliveries
			SET status = 'pending', dispatch_seq = 0, updated_at = ?
			WHERE status = 'in_flight'
			  AND NOT (target_kind = 'task' AND target_id IN (`+placeholders+`))
		`,
			args...,
		)
	}
	if err != nil {
		return 0, err
	}
	resetN, _ := resetRes.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if deadN+resetN > 0 {
		s.bumpDeliveryVersion()
	}
	return deadN + resetN, nil
}
func (s *Store) GetPendingDelivery(targetKind, targetID string, id int64) (AgentDelivery, bool, error) {
	if s == nil || s.reader() == nil {
		return AgentDelivery{}, false, nil
	}
	targetKind, targetID = strings.ToLower(strings.TrimSpace(targetKind)), strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" || id <= 0 {
		return AgentDelivery{}, false, nil
	}
	row := s.reader().QueryRow(
		`
		SELECT `+agentDeliverySelectCols+`
		FROM agent_deliveries
		WHERE id = ? AND target_kind = ? AND target_id = ? AND status = 'pending'
	`,
		id, targetKind, targetID,
	)
	d, err := scanAgentDelivery(row)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return AgentDelivery{}, false, nil
		}
		return AgentDelivery{}, false, err
	}
	return d, true, nil
}
func (s *Store) DeletePendingDelivery(targetKind, targetID string, id int64) (AgentDelivery, bool, error) {
	if s == nil || s.db == nil {
		return AgentDelivery{}, false, errors.New("state store unavailable")
	}
	targetKind, targetID = strings.ToLower(strings.TrimSpace(targetKind)), strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" || id <= 0 {
		return AgentDelivery{}, false, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return AgentDelivery{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	row := tx.QueryRow(
		`
		SELECT `+agentDeliverySelectCols+`
		FROM agent_deliveries
		WHERE id = ? AND target_kind = ? AND target_id = ? AND status = 'pending'
	`,
		id, targetKind, targetID,
	)
	d, scanErr := scanAgentDelivery(row)
	if scanErr != nil {
		if strings.Contains(scanErr.Error(), "no rows") {
			return AgentDelivery{}, false, nil
		}
		return AgentDelivery{}, false, scanErr
	}
	now := formatFixedUTC(time.Now())
	res, err := tx.Exec(
		`
		UPDATE agent_deliveries
		SET status = 'dead', updated_at = ?
		WHERE id = ? AND target_kind = ? AND target_id = ? AND status = 'pending'
	`,
		now, id, targetKind, targetID,
	)
	if err != nil {
		return AgentDelivery{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AgentDelivery{}, false, nil
	}
	if err := tx.Commit(); err != nil {
		return AgentDelivery{}, false, err
	}
	s.bumpDeliveryVersion()
	d.Status, d.UpdatedAt = DeliveryStatusDead, now
	return d, true, nil
}
func (s *Store) UpdatePendingDeliveryPayload(targetKind, targetID string, id int64, payloadJSON string) (AgentDelivery, bool, error) {
	if s == nil || s.db == nil {
		return AgentDelivery{}, false, errors.New("state store unavailable")
	}
	targetKind, targetID = strings.ToLower(strings.TrimSpace(targetKind)), strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" || id <= 0 {
		return AgentDelivery{}, false, nil
	}
	now := formatFixedUTC(time.Now())
	res, err := s.db.Exec(
		`
		UPDATE agent_deliveries
		SET payload_json = ?, updated_at = ?
		WHERE id = ? AND target_kind = ? AND target_id = ? AND status = 'pending'
	`,
		payloadJSON, now, id, targetKind, targetID,
	)
	if err != nil {
		return AgentDelivery{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AgentDelivery{}, false, nil
	}
	s.bumpDeliveryVersion()
	return s.GetPendingDelivery(targetKind, targetID, id)
}
func (s *Store) PromotePendingDelivery(targetKind, targetID string, id int64, priority int, mode string) (AgentDelivery, bool, error) {
	if s == nil || s.db == nil {
		return AgentDelivery{}, false, errors.New("state store unavailable")
	}
	targetKind, targetID = strings.ToLower(strings.TrimSpace(targetKind)), strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" || id <= 0 {
		return AgentDelivery{}, false, nil
	}
	if priority <= 0 {
		priority = DeliveryPriorityFront
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	mode = cmp.Or(mode, DeliveryModeQueuedFront)
	now := formatFixedUTC(time.Now())
	res, err := s.db.Exec(
		`
		UPDATE agent_deliveries
		SET priority = ?, mode = ?, updated_at = ?
		WHERE id = ? AND target_kind = ? AND target_id = ? AND status = 'pending'
	`,
		priority, mode, now, id, targetKind, targetID,
	)
	if err != nil {
		return AgentDelivery{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AgentDelivery{}, false, nil
	}
	s.bumpDeliveryVersion()
	return s.GetPendingDelivery(targetKind, targetID, id)
}
func (s *Store) CountPendingDeliveries(targetKind, targetID string) (int, error) {
	if s == nil || s.reader() == nil {
		return 0, nil
	}
	targetKind, targetID = strings.ToLower(strings.TrimSpace(targetKind)), strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" {
		return 0, nil
	}
	if targetKind == DeliveryTargetTask {
		dver := s.deliveryVer.Load()
		s.delivCacheMu.RLock()
		knownEmpty := s.taskDelivVer == dver+1 && s.taskDelivCnt == 0
		s.delivCacheMu.RUnlock()
		if knownEmpty {
			return 0, nil
		}
	}
	key := pendingDelivCacheKey{targetKind: targetKind, targetID: targetID}
	if cached, ver, hit := s.pendingDelivCountCache.get(key); hit {
		return cached, nil
	} else {
		var n int
		err := s.reader().QueryRow(
			`
			SELECT COUNT(1)
			FROM agent_deliveries
			WHERE target_kind = ? AND target_id = ? AND status = 'pending'
		`,
			targetKind, targetID,
		).Scan(&n)
		if err == nil {
			s.pendingDelivCountCache.put(key, ver, n, 256)
		}
		return n, err
	}
}
func (s *Store) AckDeliveryByID(id int64) error {
	if s == nil || s.db == nil || id <= 0 {
		return nil
	}
	now := formatFixedUTC(time.Now())
	_, err := s.db.Exec(
		`
		UPDATE agent_deliveries
		SET status = 'acked', updated_at = ?
		WHERE id = ? AND status IN ('pending', 'in_flight')
	`,
		now, id,
	)
	if err == nil {
		s.bumpDeliveryVersion()
	}
	return err
}
func (s *Store) ReleaseDeliveryByID(id int64) error {
	if s == nil || s.db == nil || id <= 0 {
		return nil
	}
	now := formatFixedUTC(time.Now())
	_, err := s.db.Exec(
		`
		UPDATE agent_deliveries
		SET status = 'pending', dispatch_seq = 0, updated_at = ?
		WHERE id = ? AND status = 'in_flight'
	`,
		now, id,
	)
	if err == nil {
		s.bumpDeliveryVersion()
	}
	return err
}
func (s *Store) ClaimDeliveryByID(targetKind, targetID string, id, dispatchSeq int64) (AgentDelivery, bool, error) {
	if s == nil || s.db == nil || id <= 0 {
		return AgentDelivery{}, false, nil
	}
	targetKind, targetID = strings.ToLower(strings.TrimSpace(targetKind)), strings.TrimSpace(targetID)
	now := formatFixedUTC(time.Now())
	res, err := s.db.Exec(
		`
		UPDATE agent_deliveries
		SET status = 'in_flight', dispatch_seq = ?, updated_at = ?
		WHERE id = ? AND target_kind = ? AND target_id = ? AND status = 'pending'
	`,
		dispatchSeq, now, id, targetKind, targetID,
	)
	if err != nil {
		return AgentDelivery{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AgentDelivery{}, false, nil
	}
	s.bumpDeliveryVersion()
	row := s.reader().QueryRow(
		`
		SELECT `+agentDeliverySelectCols+`
		FROM agent_deliveries
		WHERE id = ?
	`,
		id,
	)
	d, err := scanAgentDelivery(row)
	if err != nil {
		return AgentDelivery{}, false, err
	}
	return d, true, nil
}
func (s *Store) FindActiveDeliveryByClientMsgID(targetKind, targetID, clientMsgID string) (AgentDelivery, bool) {
	if s == nil || s.reader() == nil {
		return AgentDelivery{}, false
	}
	targetKind = strings.ToLower(strings.TrimSpace(targetKind))
	targetID = strings.TrimSpace(targetID)
	clientMsgID = strings.TrimSpace(clientMsgID)
	if targetKind == "" || targetID == "" || clientMsgID == "" {
		return AgentDelivery{}, false
	}
	encodedNeedle, err := json.Marshal(clientMsgID)
	if err != nil {
		return AgentDelivery{}, false
	}
	rows, err := s.reader().Query(
		`
		SELECT `+agentDeliverySelectCols+`
		FROM agent_deliveries
		WHERE target_kind = ? AND target_id = ?
		  AND status IN ('pending', 'in_flight')
		  AND instr(payload_json, ?) > 0
		ORDER BY id DESC
		LIMIT 32
	`,
		targetKind, targetID, string(encodedNeedle),
	)
	if err != nil {
		return AgentDelivery{}, false
	}
	defer rows.Close()
	for rows.Next() {
		d, scanErr := scanAgentDelivery(rows)
		if scanErr != nil {
			continue
		}
		var payload struct {
			ClientMsgID string `json:"clientMsgId"`
		}
		if json.Unmarshal([]byte(d.PayloadJSON), &payload) == nil && payload.ClientMsgID == clientMsgID {
			return d, true
		}
	}
	return AgentDelivery{}, false
}

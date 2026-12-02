package state

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	DeliveryTargetBot  = "bot"
	DeliveryTargetTask = "task"

	DeliveryStatusPending  = "pending"
	DeliveryStatusInFlight = "in_flight"
	DeliveryStatusAcked    = "acked"
	DeliveryStatusDead     = "dead"
)

// AgentDelivery represents a durable queued message or wakeup in the SQLite
// agent_deliveries mailbox.
type AgentDelivery struct {
	ID          int64  `json:"id"`
	TargetKind  string `json:"targetKind"`
	TargetID    string `json:"targetId"`
	Source      string `json:"source,omitempty"`
	BoardSeq    int64  `json:"boardSeq,omitempty"`
	PayloadJSON string `json:"payloadJson,omitempty"`
	Status      string `json:"status"`
	DispatchSeq int64  `json:"dispatchSeq,omitempty"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
}

const agentDeliverySelectCols = `
  id, target_kind, target_id, source, board_seq, payload_json,
  status, dispatch_seq, created_at, updated_at
`

func scanAgentDelivery(scanner interface{ Scan(...any) error }) (AgentDelivery, error) {
	var d AgentDelivery
	err := scanner.Scan(
		&d.ID,
		&d.TargetKind,
		&d.TargetID,
		&d.Source,
		&d.BoardSeq,
		&d.PayloadJSON,
		&d.Status,
		&d.DispatchSeq,
		&d.CreatedAt,
		&d.UpdatedAt,
	)
	if err != nil {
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
	if d.PayloadJSON == "" {
		d.PayloadJSON = "{}"
	}
	if d.Status == "" {
		d.Status = DeliveryStatusPending
	}
	switch d.Status {
	case DeliveryStatusPending, DeliveryStatusInFlight, DeliveryStatusAcked, DeliveryStatusDead:
	default:
		return AgentDelivery{}, fmt.Errorf("invalid delivery status %q", d.Status)
	}
	if d.BoardSeq < 0 {
		d.BoardSeq = 0
	}
	if d.DispatchSeq < 0 {
		d.DispatchSeq = 0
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

// EnqueueAgentDelivery persists a new delivery row in agent_deliveries.
func (s *Store) EnqueueAgentDelivery(d AgentDelivery) (AgentDelivery, error) {
	if s == nil || s.db == nil {
		return AgentDelivery{}, errors.New("state store unavailable")
	}
	d, err := normalizeAgentDelivery(d)
	if err != nil {
		return AgentDelivery{}, err
	}
	res, err := s.db.Exec(`
		INSERT INTO agent_deliveries(
			target_kind, target_id, source, board_seq, payload_json,
			status, dispatch_seq, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		d.TargetKind, d.TargetID, d.Source, d.BoardSeq, d.PayloadJSON,
		d.Status, d.DispatchSeq, d.CreatedAt, d.UpdatedAt,
	)
	if err != nil {
		return AgentDelivery{}, err
	}
	id, _ := res.LastInsertId()
	d.ID = id
	return d, nil
}

// ClaimPendingDeliveries atomically transitions up to limit pending rows for
// (targetKind, targetID) into in_flight stamped with dispatchSeq, ordered by id ASC.
func (s *Store) ClaimPendingDeliveries(targetKind, targetID string, dispatchSeq int64, limit int) ([]AgentDelivery, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("state store unavailable")
	}
	targetKind = strings.ToLower(strings.TrimSpace(targetKind))
	targetID = strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" {
		return []AgentDelivery{}, nil
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.Query(`
		SELECT `+agentDeliverySelectCols+`
		FROM agent_deliveries
		WHERE target_kind = ? AND target_id = ? AND status = 'pending'
		ORDER BY id ASC
		LIMIT ?
	`, targetKind, targetID, limit)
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
	_ = rows.Close()
	if len(claimed) == 0 {
		return []AgentDelivery{}, nil
	}

	now := formatFixedUTC(time.Now())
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
	return out, nil
}

// AckDeliveriesByDispatch transitions in_flight deliveries for (targetKind, targetID, dispatchSeq)
// into acked and returns the count updated.
func (s *Store) AckDeliveriesByDispatch(targetKind, targetID string, dispatchSeq int64) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("state store unavailable")
	}
	targetKind = strings.ToLower(strings.TrimSpace(targetKind))
	targetID = strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" {
		return 0, nil
	}
	now := formatFixedUTC(time.Now())
	res, err := s.db.Exec(`
		UPDATE agent_deliveries
		SET status = 'acked', updated_at = ?
		WHERE target_kind = ? AND target_id = ? AND status = 'in_flight' AND dispatch_seq = ?
	`, now, targetKind, targetID, dispatchSeq)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return n, err
}

// ReleaseInFlightDeliveries transitions in_flight deliveries for (targetKind, targetID, dispatchSeq)
// back to pending (clearing dispatch_seq) so a subsequent turn can consume them.
func (s *Store) ReleaseInFlightDeliveries(targetKind, targetID string, dispatchSeq int64) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("state store unavailable")
	}
	targetKind = strings.ToLower(strings.TrimSpace(targetKind))
	targetID = strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" {
		return 0, nil
	}
	now := formatFixedUTC(time.Now())
	res, err := s.db.Exec(`
		UPDATE agent_deliveries
		SET status = 'pending', dispatch_seq = 0, updated_at = ?
		WHERE target_kind = ? AND target_id = ? AND status = 'in_flight' AND dispatch_seq = ?
	`, now, targetKind, targetID, dispatchSeq)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return n, err
}

// MarkDeliveriesDead marks all pending and in_flight deliveries for (targetKind, targetID) as dead.
func (s *Store) MarkDeliveriesDead(targetKind, targetID string) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("state store unavailable")
	}
	targetKind = strings.ToLower(strings.TrimSpace(targetKind))
	targetID = strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" {
		return 0, nil
	}
	now := formatFixedUTC(time.Now())
	res, err := s.db.Exec(`
		UPDATE agent_deliveries
		SET status = 'dead', updated_at = ?
		WHERE target_kind = ? AND target_id = ? AND status IN ('pending', 'in_flight')
	`, now, targetKind, targetID)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return n, err
}

// ListPendingDeliveries returns up to limit pending deliveries for (targetKind, targetID) ordered by id ASC.
func (s *Store) ListPendingDeliveries(targetKind, targetID string, limit int) ([]AgentDelivery, error) {
	if s == nil || s.reader() == nil {
		return []AgentDelivery{}, nil
	}
	targetKind = strings.ToLower(strings.TrimSpace(targetKind))
	targetID = strings.TrimSpace(targetID)
	if targetKind == "" || targetID == "" {
		return []AgentDelivery{}, nil
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	rows, err := s.reader().Query(`
		SELECT `+agentDeliverySelectCols+`
		FROM agent_deliveries
		WHERE target_kind = ? AND target_id = ? AND status = 'pending'
		ORDER BY id ASC
		LIMIT ?
	`, targetKind, targetID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []AgentDelivery{}
	for rows.Next() {
		d, scanErr := scanAgentDelivery(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// RecoverInFlightDeliveries reconciles stale mailbox rows on Hub startup without
// auto-replaying interrupted turns:
//   - For terminal or missing tasks, pending/in_flight deliveries are marked dead.
//   - For non-terminal tasks and bot targets, stale in_flight deliveries are reset to pending.
func (s *Store) RecoverInFlightDeliveries() (int64, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	now := formatFixedUTC(time.Now())

	// 1. Terminal (or orphaned/deleted) task targets: mark stale pending/in_flight -> dead.
	deadRes, err := tx.Exec(`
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
	`, now)
	if err != nil {
		return 0, err
	}
	deadN, _ := deadRes.RowsAffected()

	// 2. Remaining non-terminal task targets and bot targets: reset stale in_flight -> pending.
	resetRes, err := tx.Exec(`
		UPDATE agent_deliveries
		SET status = 'pending', dispatch_seq = 0, updated_at = ?
		WHERE status = 'in_flight'
	`, now)
	if err != nil {
		return 0, err
	}
	resetN, _ := resetRes.RowsAffected()

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deadN + resetN, nil
}

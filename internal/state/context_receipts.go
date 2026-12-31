package state

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

const (
	contextReceiptMaxPerOwner = 50
	contextReceiptMaxAgeDays  = 7

	WakeupStatusDelivering = "delivering"
	WakeupStatusFailed     = "failed"

	DefaultWakeupLeaseDuration = 30 * time.Second
	DefaultWakeupMaxAttempts   = 5
)

// ContextReceipt records lightweight per-turn context assembly and cache metadata.
type ContextReceipt struct {
	ID           int64  `json:"id"`
	OwnerKind    string `json:"ownerKind"`
	OwnerID      string `json:"ownerId"`
	BotID        string `json:"botId"`
	SessionID    string `json:"sessionId,omitempty"`
	Turn         int    `json:"turn"`
	Harness      string `json:"harness"`
	PrefixHash   string `json:"prefixHash,omitempty"`
	WarmCacheHit int    `json:"warmCacheHit"`
	ColdReason   string `json:"coldReason,omitempty"`
	ReceiptJSON  string `json:"receiptJson"`
	CreatedAt    string `json:"createdAt"`
}

// InsertContextReceipt persists a context receipt and enforces retention:
// keep the last 50 rows per (owner_kind, owner_id) and prune rows older than 7 days.
func (s *Store) InsertContextReceipt(r ContextReceipt) error {
	if s == nil || s.db == nil {
		return errors.New("store is not initialized")
	}
	r.OwnerKind = strings.TrimSpace(r.OwnerKind)
	r.OwnerID = strings.TrimSpace(r.OwnerID)
	r.BotID = strings.TrimSpace(r.BotID)
	if r.OwnerKind == "" || r.OwnerID == "" || r.BotID == "" {
		return errors.New("owner_kind, owner_id, and bot_id are required")
	}
	if strings.TrimSpace(r.ReceiptJSON) == "" {
		r.ReceiptJSON = "{}"
	}
	if strings.TrimSpace(r.CreatedAt) == "" {
		r.CreatedAt = formatFixedUTC(time.Now().UTC())
	} else {
		r.CreatedAt = NormalizeTimestampUTC(r.CreatedAt)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`
		INSERT INTO context_receipts (
			owner_kind, owner_id, bot_id, session_id, turn, harness,
			prefix_hash, warm_cache_hit, cold_reason, receipt_json, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, r.OwnerKind, r.OwnerID, r.BotID, r.SessionID, r.Turn, r.Harness, r.PrefixHash, r.WarmCacheHit, r.ColdReason, r.ReceiptJSON, r.CreatedAt); err != nil {
		return err
	}
	// Ring-buffer cap: keep last 50 rows per (owner_kind, owner_id).
	if _, err := tx.Exec(`
		DELETE FROM context_receipts
		WHERE owner_kind = ? AND owner_id = ?
		  AND id <= (
		    SELECT id FROM context_receipts
		    WHERE owner_kind = ? AND owner_id = ?
		    ORDER BY id DESC
		    LIMIT 1 OFFSET ?
		  )
	`, r.OwnerKind, r.OwnerID, r.OwnerKind, r.OwnerID, contextReceiptMaxPerOwner); err != nil {
		return err
	}
	cutoff := formatFixedUTC(time.Now().UTC().AddDate(0, 0, -contextReceiptMaxAgeDays))
	if _, err := tx.Exec(`DELETE FROM context_receipts WHERE created_at < ?`, cutoff); err != nil {
		return err
	}
	return tx.Commit()
}

// ListContextReceiptsByBot returns recent context receipts for a bot, optionally scoped to sessionID.
func (s *Store) ListContextReceiptsByBot(botID, sessionID string, limit int) ([]ContextReceipt, error) {
	if s == nil || s.reader() == nil {
		return []ContextReceipt{}, nil
	}
	botID = strings.TrimSpace(botID)
	sessionID = strings.TrimSpace(sessionID)
	if botID == "" {
		return []ContextReceipt{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var (
		rows *sql.Rows
		err  error
	)
	if sessionID != "" {
		rows, err = s.reader().Query(`
			SELECT id, owner_kind, owner_id, bot_id, session_id, turn, harness,
			       prefix_hash, warm_cache_hit, cold_reason, receipt_json, created_at
			FROM context_receipts
			WHERE bot_id = ? AND session_id = ?
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		`, botID, sessionID, limit)
	} else {
		rows, err = s.reader().Query(`
			SELECT id, owner_kind, owner_id, bot_id, session_id, turn, harness,
			       prefix_hash, warm_cache_hit, cold_reason, receipt_json, created_at
			FROM context_receipts
			WHERE bot_id = ?
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		`, botID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ContextReceipt, 0, 16)
	for rows.Next() {
		var r ContextReceipt
		if err := rows.Scan(&r.ID, &r.OwnerKind, &r.OwnerID, &r.BotID, &r.SessionID, &r.Turn, &r.Harness, &r.PrefixHash, &r.WarmCacheHit, &r.ColdReason, &r.ReceiptJSON, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// GetLatestContextReceipt returns the most recent context receipt for an owner.
func (s *Store) GetLatestContextReceipt(ownerKind, ownerID string) (*ContextReceipt, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	ownerKind = strings.TrimSpace(ownerKind)
	ownerID = strings.TrimSpace(ownerID)
	if ownerKind == "" || ownerID == "" {
		return nil, nil
	}
	var r ContextReceipt
	err := s.reader().QueryRow(`
		SELECT id, owner_kind, owner_id, bot_id, session_id, turn, harness,
		       prefix_hash, warm_cache_hit, cold_reason, receipt_json, created_at
		FROM context_receipts
		WHERE owner_kind = ? AND owner_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, ownerKind, ownerID).Scan(&r.ID, &r.OwnerKind, &r.OwnerID, &r.BotID, &r.SessionID, &r.Turn, &r.Harness, &r.PrefixHash, &r.WarmCacheHit, &r.ColdReason, &r.ReceiptJSON, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// PendingTaskWakeRow is a durable record for taskWakeCoalescer crash recovery.
type PendingTaskWakeRow struct {
	BotID      string
	TaskID     string
	Summary    string
	Stage      string
	Hop        int
	EnqueuedAt string
}

func (s *Store) UpsertPendingTaskWake(row PendingTaskWakeRow) error {
	if s == nil || s.db == nil {
		return errors.New("store is not initialized")
	}
	if strings.TrimSpace(row.BotID) == "" || strings.TrimSpace(row.TaskID) == "" {
		return nil
	}
	if strings.TrimSpace(row.EnqueuedAt) == "" {
		row.EnqueuedAt = formatFixedUTC(time.Now().UTC())
	} else {
		row.EnqueuedAt = NormalizeTimestampUTC(row.EnqueuedAt)
	}
	_, err := s.db.Exec(`
		INSERT INTO pending_task_wakes (bot_id, task_id, summary, stage, hop, enqueued_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(bot_id, task_id) DO UPDATE SET
			summary = excluded.summary,
			stage = excluded.stage,
			hop = excluded.hop,
			enqueued_at = excluded.enqueued_at
	`, row.BotID, row.TaskID, row.Summary, row.Stage, row.Hop, row.EnqueuedAt)
	return err
}

func (s *Store) DeletePendingTaskWakesByBot(botID string) error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.Exec(`DELETE FROM pending_task_wakes WHERE bot_id = ?`, botID)
	return err
}

func (s *Store) DeletePendingTaskWakesByTaskIDs(botID string, taskIDs []string) error {
	if s == nil || s.db == nil || strings.TrimSpace(botID) == "" || len(taskIDs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(taskIDs))
	seen := make(map[string]struct{}, len(taskIDs))
	for _, id := range taskIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, botID)
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	_, err := s.db.Exec(`DELETE FROM pending_task_wakes WHERE bot_id = ? AND task_id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	return err
}

func (s *Store) ListAllPendingTaskWakes() ([]PendingTaskWakeRow, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	rows, err := s.reader().Query(`
		SELECT bot_id, task_id, summary, stage, hop, enqueued_at
		FROM pending_task_wakes
		ORDER BY enqueued_at ASC, bot_id ASC, task_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingTaskWakeRow
	for rows.Next() {
		var r PendingTaskWakeRow
		if err := rows.Scan(&r.BotID, &r.TaskID, &r.Summary, &r.Stage, &r.Hop, &r.EnqueuedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) HasPendingTaskWake(taskID string) (bool, error) {
	if s == nil || s.reader() == nil {
		return false, nil
	}
	id := strings.TrimSpace(taskID)
	if id == "" {
		return false, nil
	}
	var one int
	err := s.reader().QueryRow(`SELECT 1 FROM pending_task_wakes WHERE task_id = ? LIMIT 1`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) ListPendingTaskWakeIDs(taskIDs []string) (map[string]bool, error) {
	if s == nil || s.reader() == nil || len(taskIDs) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(taskIDs))
	seen := make(map[string]struct{}, len(taskIDs))
	for _, raw := range taskIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	out := make(map[string]bool, len(ids))
	const chunkSize = 500
	for start := 0; start < len(ids); start += chunkSize {
		end := min(start+chunkSize, len(ids))
		chunk := ids[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := s.reader().Query(`SELECT task_id FROM pending_task_wakes WHERE task_id IN (`+placeholders+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var tid string
			if err := rows.Scan(&tid); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[tid] = true
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// WakeupRetryBackoff returns exponential backoff capped at 5 minutes: min(5m, 5s*2^(attempt-1)).
func WakeupRetryBackoff(attempt int) time.Duration {
	if attempt <= 1 {
		return 5 * time.Second
	}
	shift := attempt - 1
	if shift > 10 {
		return 5 * time.Minute
	}
	d := 5 * time.Second * time.Duration(1<<shift)
	if d > 5*time.Minute {
		return 5 * time.Minute
	}
	return d
}

// ClaimWakeupForDelivery atomically claims a pending wakeup (whose retry window has elapsed)
// into 'delivering' state with a lease and incremented attempt_count.
func (s *Store) ClaimWakeupForDelivery(id string, leaseDuration time.Duration, triggerReason string, now time.Time) (DeferredWakeup, bool, int, error) {
	if s == nil || s.db == nil {
		return DeferredWakeup{}, false, 0, errors.New("store is not initialized")
	}
	if leaseDuration <= 0 {
		leaseDuration = DefaultWakeupLeaseDuration
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	nowStr := formatFixedUTC(now)
	leaseUntilStr := formatFixedUTC(now.Add(leaseDuration))

	var w DeferredWakeup
	var waitJSON string
	var passSummary, attemptCount int
	var row *sql.Row
	if ps := s.getLazyStmt(lazyStmtClaimWakeupDelivery); ps != nil {
		row = ps.QueryRow(WakeupStatusDelivering, leaseUntilStr, triggerReason, triggerReason, nowStr, id, WakeupStatusPending, nowStr)
	} else {
		row = s.db.QueryRow(`
		UPDATE deferred_wakeups
		SET status = ?,
		    attempt_count = attempt_count + 1,
		    lease_until = ?,
		    trigger_reason = CASE WHEN ? != '' THEN ? ELSE trigger_reason END,
		    updated_at = ?
		WHERE id = ?
		  AND status = ?
		  AND (next_retry_at = '' OR next_retry_at <= ?)
		RETURNING `+deferredWakeupSelectCols+`, attempt_count
	`, WakeupStatusDelivering, leaseUntilStr, triggerReason, triggerReason, nowStr, id, WakeupStatusPending, nowStr)
	}
	err := row.Scan(
		&w.ID, &w.TargetKind, &w.TargetID, &waitJSON, &w.WaitMode,
		&w.FireAt, &w.TimeoutAt, &w.Prompt, &passSummary, &w.Status, &w.TriggerReason,
		&w.Hop, &w.CreatedByBotID, &w.CreatedByTaskID, &w.NextRetryAt, &w.CreatedAt, &w.UpdatedAt, &w.OriginHost,
		&attemptCount,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return DeferredWakeup{}, false, 0, nil
		}
		return DeferredWakeup{}, false, 0, err
	}
	w.WaitTargets = decodeWakeupWaitTargetsJSON(waitJSON)
	w.PassSummary = passSummary != 0
	s.wakeupIdx.mu.Lock()
	s.wakeupIdx.removePendingLocked(id)
	s.wakeupIdx.mu.Unlock()
	return w, true, attemptCount, nil
}

// MarkWakeupDeliverySucceeded transitions a 'delivering' wakeup to its terminal status ('fired' or 'expired').
func (s *Store) MarkWakeupDeliverySucceeded(id, status, triggerReason string, now time.Time) error {
	if s == nil || s.db == nil {
		return errors.New("store is not initialized")
	}
	if status == "" {
		status = WakeupStatusFired
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowStr := formatFixedUTC(now.UTC())
	var err error
	if ps := s.getLazyStmt(lazyStmtMarkWakeupDeliverySucceeded); ps != nil {
		_, err = ps.Exec(status, triggerReason, triggerReason, nowStr, id, WakeupStatusDelivering)
	} else {
		_, err = s.db.Exec(`
		UPDATE deferred_wakeups
		SET status = ?,
		    lease_until = '',
		    next_retry_at = '',
		    last_error = '',
		    trigger_reason = CASE WHEN ? != '' THEN ? ELSE trigger_reason END,
		    updated_at = ?
		WHERE id = ? AND status = ?
	`, status, triggerReason, triggerReason, nowStr, id, WakeupStatusDelivering)
	}
	if err == nil {
		s.wakeupIdx.mu.Lock()
		s.wakeupIdx.removePendingLocked(id)
		s.wakeupIdx.mu.Unlock()
	}
	return err
}

// MarkWakeupDeliveryFailed records a delivery error on a 'delivering' wakeup.
// If attempt_count >= maxAttempts, it transitions to 'failed'; otherwise back to 'pending' with next_retry_at.
func (s *Store) MarkWakeupDeliveryFailed(id, errMsg string, maxAttempts int, now time.Time) (bool, string, error) {
	if s == nil || s.db == nil {
		return false, "", errors.New("store is not initialized")
	}
	if maxAttempts <= 0 {
		maxAttempts = DefaultWakeupMaxAttempts
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	nowStr := formatFixedUTC(now)
	tx, err := s.db.Begin()
	if err != nil {
		return false, "", err
	}
	defer func() { _ = tx.Rollback() }()

	var attemptCount int
	if err := tx.QueryRow(`SELECT attempt_count FROM deferred_wakeups WHERE id = ?`, id).Scan(&attemptCount); err != nil {
		return false, "", err
	}
	errMsg = truncateRunes(strings.TrimSpace(errMsg), 500)
	if attemptCount >= maxAttempts {
		if _, err := tx.Exec(`
			UPDATE deferred_wakeups
			SET status = ?,
			    lease_until = '',
			    next_retry_at = '',
			    last_error = ?,
			    updated_at = ?
			WHERE id = ? AND status = ?
		`, WakeupStatusFailed, errMsg, nowStr, id, WakeupStatusDelivering); err != nil {
			return false, "", err
		}
		if err := tx.Commit(); err != nil {
			return false, "", err
		}
		return true, "", nil
	}
	nextRetry := formatFixedUTC(now.Add(WakeupRetryBackoff(attemptCount)))
	w, wErr := scanDeferredWakeupRow(tx.QueryRow(`
		UPDATE deferred_wakeups
		SET status = ?,
		    lease_until = '',
		    next_retry_at = ?,
		    last_error = ?,
		    updated_at = ?
		WHERE id = ? AND status = ?
		RETURNING `+deferredWakeupSelectCols+`
	`, WakeupStatusPending, nextRetry, errMsg, nowStr, id, WakeupStatusDelivering))
	if wErr != nil && !errors.Is(wErr, sql.ErrNoRows) {
		return false, "", wErr
	}
	if err := tx.Commit(); err != nil {
		return false, "", err
	}
	if wErr == nil {
		s.wakeupIdx.mu.Lock()
		s.wakeupIdx.addPendingLocked(w)
		s.wakeupIdx.mu.Unlock()
	}
	return false, nextRetry, nil
}

// RecoverAllDeliveringWakeupsOnStartup unconditionally resets every 'delivering'
// wakeup back to 'pending' (or 'failed' if attempt_count >= maxAttempts) when a
// newly started Hub owns the state directory lock and no prior process can finish
// those in-flight deliveries.
func (s *Store) RecoverAllDeliveringWakeupsOnStartup(now time.Time, maxAttempts int) (int64, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	if maxAttempts <= 0 {
		maxAttempts = DefaultWakeupMaxAttempts
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowStr := formatFixedUTC(now.UTC())
	res1, err := s.db.Exec(`
		UPDATE deferred_wakeups
		SET status = ?,
		    lease_until = '',
		    last_error = CASE WHEN last_error = '' THEN 'interrupted during delivery after max attempts' ELSE last_error END,
		    updated_at = ?
		WHERE status = ? AND attempt_count >= ?
	`, WakeupStatusFailed, nowStr, WakeupStatusDelivering, maxAttempts)
	if err != nil {
		return 0, err
	}
	n1, _ := res1.RowsAffected()
	rows, err := s.db.Query(`
		UPDATE deferred_wakeups
		SET status = ?,
		    lease_until = '',
		    next_retry_at = ?,
		    updated_at = ?
		WHERE status = ? AND attempt_count < ?
		RETURNING `+deferredWakeupSelectCols+`
	`, WakeupStatusPending, nowStr, nowStr, WakeupStatusDelivering, maxAttempts)
	if err != nil {
		return n1, err
	}
	var pending []DeferredWakeup
	for rows.Next() {
		if w, sErr := scanDeferredWakeupRow(rows); sErr == nil {
			pending = append(pending, w)
		}
	}
	_ = rows.Close()
	n2 := int64(len(pending))
	if len(pending) > 0 {
		s.wakeupIdx.mu.Lock()
		for _, w := range pending {
			s.wakeupIdx.addPendingLocked(w)
		}
		s.wakeupIdx.mu.Unlock()
	}
	return n1 + n2, nil
}

// SweepExpiredWakeupLeases resets 'delivering' wakeups whose lease_until has expired back to 'pending'
// (or 'failed' if attempt_count >= maxAttempts).
func (s *Store) SweepExpiredWakeupLeases(now time.Time, maxAttempts int) (int64, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	if maxAttempts <= 0 {
		maxAttempts = DefaultWakeupMaxAttempts
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowStr := formatFixedUTC(now.UTC())
	res1, err := s.db.Exec(`
		UPDATE deferred_wakeups
		SET status = ?,
		    lease_until = '',
		    last_error = CASE WHEN last_error = '' THEN 'lease expired after max attempts' ELSE last_error END,
		    updated_at = ?
		WHERE status = ? AND lease_until != '' AND lease_until <= ? AND attempt_count >= ?
	`, WakeupStatusFailed, nowStr, WakeupStatusDelivering, nowStr, maxAttempts)
	if err != nil {
		return 0, err
	}
	n1, _ := res1.RowsAffected()
	rows, err := s.db.Query(`
		UPDATE deferred_wakeups
		SET status = ?,
		    lease_until = '',
		    next_retry_at = ?,
		    updated_at = ?
		WHERE status = ? AND (lease_until = '' OR lease_until <= ?) AND attempt_count < ?
		RETURNING `+deferredWakeupSelectCols+`
	`, WakeupStatusPending, nowStr, nowStr, WakeupStatusDelivering, nowStr, maxAttempts)
	if err != nil {
		return n1, err
	}
	var pending []DeferredWakeup
	for rows.Next() {
		if w, sErr := scanDeferredWakeupRow(rows); sErr == nil {
			pending = append(pending, w)
		}
	}
	_ = rows.Close()
	n2 := int64(len(pending))
	if len(pending) > 0 {
		s.wakeupIdx.mu.Lock()
		for _, w := range pending {
			s.wakeupIdx.addPendingLocked(w)
		}
		s.wakeupIdx.mu.Unlock()
	}
	return n1 + n2, nil
}

// SetHarnessBindingAgentsDigest persists the injected AGENTS.md/CLAUDE.md digest on harness_bindings.
func (s *Store) SetHarnessBindingAgentsDigest(ownerKind, ownerID, harness, digest string) error {
	if s == nil || s.db == nil {
		return nil
	}
	ownerKind = strings.TrimSpace(ownerKind)
	ownerID = strings.TrimSpace(ownerID)
	harness = strings.TrimSpace(harness)
	if ownerKind == "" || ownerID == "" || harness == "" {
		return nil
	}
	nowStr := formatFixedUTC(time.Now().UTC())
	_, err := s.db.Exec(`
		UPDATE harness_bindings
		SET injected_agents_digest = ?, updated_at = ?
		WHERE owner_kind = ? AND owner_id = ? AND harness = ?
	`, digest, nowStr, ownerKind, ownerID, harness)
	return err
}

// GetHarnessBindingAgentsDigest reads the persisted AGENTS.md/CLAUDE.md digest from harness_bindings.
func (s *Store) GetHarnessBindingAgentsDigest(ownerKind, ownerID, harness string) (string, error) {
	if s == nil || s.reader() == nil {
		return "", nil
	}
	var digest string
	err := s.reader().QueryRow(`
		SELECT COALESCE(injected_agents_digest, '')
		FROM harness_bindings
		WHERE owner_kind = ? AND owner_id = ? AND harness = ?
	`, strings.TrimSpace(ownerKind), strings.TrimSpace(ownerID), strings.TrimSpace(harness)).Scan(&digest)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return digest, err
}

// GetWakeupAttemptInfo returns status, attempt_count, lease_until, last_error, next_retry_at for a wakeup.
func (s *Store) GetWakeupAttemptInfo(id string) (status string, attemptCount int, leaseUntil, lastError, nextRetryAt string, err error) {
	if s == nil || s.reader() == nil {
		return "", 0, "", "", "", errors.New("store is not initialized")
	}
	err = s.reader().QueryRow(`
		SELECT status, COALESCE(attempt_count, 0), COALESCE(lease_until, ''), COALESCE(last_error, ''), COALESCE(next_retry_at, '')
		FROM deferred_wakeups
		WHERE id = ?
	`, id).Scan(&status, &attemptCount, &leaseUntil, &lastError, &nextRetryAt)
	return
}

package state

import (
	"context"
	"strings"
	"time"
)

// TurnOutcomeCommit describes all state mutations for a single completed turn
// to be committed atomically in one SQLite transaction.
type TurnOutcomeCommit struct {
	BotID                         string
	SessionID                     string
	TurnUpdate                    *TurnRecordUpdate
	UpdateTurnMetaID              string
	UpdateTurnMeta                *MessageTurnMeta
	AppendMessages                []ChatMessage
	TurnTelemetry                 *TurnTelemetryRow
	FinalizeCompactionBlockID     string
	FinalizeCompactionTokenBefore int
	CompleteRotationNewSessionID  string
	CompleteRotationActualTokens  int
	InsertRotation                *ContextRotationRecord
	InjectedReceiptIDs            []string
	Binding                       *HarnessBinding
	AdvanceBindingSeq             bool
	DeferHandoffSync              bool
	ArchiveAfterTurn              bool
	ArchiveStatus                 string
	ArchiveLastError              string
	ArchiveHandoffNote            string
	DeleteInFlightRunID           string
	SetPendingColdReason          ColdReason
	EmitOutboxKind                string
	EmitOutboxPayload             string
}

// TurnOutcomeResult captures the persisted records produced by CommitTurnOutcome.
type TurnOutcomeResult struct {
	Session                *SessionRecord
	UpdatedMessage         *ChatMessage
	AppendedMessages       []ChatMessage
	UpdatedCompactionBlock *CompactionBlock
	CompletedRotation      *ContextRotationRecord
	InsertedRotation       *ContextRotationRecord
	ArchivedSession        *SessionRecord
	OutboxSeq              int64
}

// CommitTurnOutcome executes all turn outcome mutations in a single SQLite
// transaction and updates in-memory message/history caches only after commit.
func (s *Store) CommitTurnOutcome(in TurnOutcomeCommit) (TurnOutcomeResult, error) {
	var out TurnOutcomeResult
	if s == nil || s.db == nil {
		return out, nil
	}

	// Resolve localHost and seed per-bot max message timestamps before opening
	// the transaction to avoid nested DB access on the single-connection writer pool.
	localHost := s.HostID()
	for _, m := range in.AppendMessages {
		if m.Role != "internal" && strings.TrimSpace(m.BotID) != "" {
			s.ensureBotMaxCreatedAt(m.BotID)
		}
	}
	now := formatFixedUTC(time.Now())

	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()

	botID := strings.TrimSpace(in.BotID)
	sessionID := strings.TrimSpace(in.SessionID)

	// (a) Update session turn metrics/detail.
	if in.TurnUpdate != nil {
		rec, err := recordTurnDetailTx(tx, sessionID, *in.TurnUpdate, localHost)
		if err != nil {
			return TurnOutcomeResult{}, err
		}
		out.Session = &rec
		if botID == "" {
			botID = rec.BotID
		}
	}

	// (b) Update existing message turn metadata and append new messages.
	type appendedEntry struct {
		rowID int64
		msg   ChatMessage
	}
	var appendedEntries []appendedEntry
	rewroteBots := make(map[string]struct{})
	appendedBots := make(map[string]struct{})

	if uid := strings.TrimSpace(in.UpdateTurnMetaID); uid != "" && in.UpdateTurnMeta != nil {
		msg, updated, err := updateMessageTurnMetaTx(tx, uid, *in.UpdateTurnMeta)
		if err != nil {
			return TurnOutcomeResult{}, err
		}
		if updated {
			out.UpdatedMessage = &msg
			if msg.BotID != "" {
				rewroteBots[msg.BotID] = struct{}{}
				if botID == "" {
					botID = msg.BotID
				}
			}
		}
	}

	if len(in.AppendMessages) > 0 {
		out.AppendedMessages = make([]ChatMessage, 0, len(in.AppendMessages))
		appendedEntries = make([]appendedEntry, 0, len(in.AppendMessages))
		for _, m := range in.AppendMessages {
			persisted, rowID, err := s.appendMessageTx(tx, m)
			if err != nil {
				return TurnOutcomeResult{}, err
			}
			out.AppendedMessages = append(out.AppendedMessages, persisted)
			appendedEntries = append(appendedEntries, appendedEntry{rowID: rowID, msg: persisted})
			if persisted.BotID != "" {
				appendedBots[persisted.BotID] = struct{}{}
				if botID == "" {
					botID = persisted.BotID
				}
			}
		}
	}

	// (b2) Atomically persist single-source-of-truth turn telemetry.
	if in.TurnTelemetry != nil {
		row := *in.TurnTelemetry
		if strings.TrimSpace(row.SessionID) == "" {
			row.SessionID = sessionID
		}
		if strings.TrimSpace(row.BotID) == "" {
			row.BotID = botID
		}
		if strings.TrimSpace(row.OriginHost) == "" {
			row.OriginHost = localHost
		}
		if strings.TrimSpace(row.CreatedAt) == "" {
			row.CreatedAt = now
		}
		if err := s.upsertTurnTelemetryTx(tx, row); err != nil {
			return TurnOutcomeResult{}, err
		}
	}

	// (b3) Optional compaction block boundary backfill after final turn messages are appended.
	var updatedCompactionBlock *CompactionBlock
	var updatedCompactionRowID int64
	if strings.TrimSpace(in.FinalizeCompactionBlockID) != "" && sessionID != "" {
		tokenBefore := in.FinalizeCompactionTokenBefore
		if in.TurnUpdate != nil && in.TurnUpdate.ContextTokens > tokenBefore {
			tokenBefore = in.TurnUpdate.ContextTokens
		}
		var cbErr error
		updatedCompactionBlock, updatedCompactionRowID, cbErr = finalizeCompactionBlockBoundaryTx(tx, in.FinalizeCompactionBlockID, sessionID, tokenBefore)
		if cbErr != nil {
			return TurnOutcomeResult{}, cbErr
		}
		out.UpdatedCompactionBlock = updatedCompactionBlock
	}

	// (c) Complete pending context rotation and/or insert a new rotation record.
	if newSessID := strings.TrimSpace(in.CompleteRotationNewSessionID); newSessID != "" {
		actualTokens := in.CompleteRotationActualTokens
		if actualTokens <= 0 && in.TurnUpdate != nil {
			actualTokens = in.TurnUpdate.ContextTokens
		}
		comp, err := completeContextRotationByNewSessionTx(tx, newSessID, actualTokens)
		if err != nil {
			return TurnOutcomeResult{}, err
		}
		out.CompletedRotation = comp
	}
	if in.InsertRotation != nil {
		ins, err := insertContextRotationTx(tx, *in.InsertRotation)
		if err != nil {
			return TurnOutcomeResult{}, err
		}
		out.InsertedRotation = &ins
	}

	// (d) Mark injected receipts.
	if len(in.InjectedReceiptIDs) > 0 {
		if err := markReceiptsInjectedTx(tx, in.InjectedReceiptIDs); err != nil {
			return TurnOutcomeResult{}, err
		}
	}

	// (e) Upsert harness binding (advancing LastSyncedSeq when requested).
	if in.Binding != nil {
		b := *in.Binding
		if strings.TrimSpace(b.HostID) == "" {
			b.HostID = localHost
		}
		if in.AdvanceBindingSeq && !in.DeferHandoffSync {
			targetSess := strings.TrimSpace(b.OwnerID)
			if targetSess == "" {
				targetSess = sessionID
			}
			if targetSess != "" {
				latestSeq, err := latestSessionMessageSeqTx(tx, targetSess)
				if err != nil {
					return TurnOutcomeResult{}, err
				}
				if latestSeq > b.LastSyncedSeq {
					b.LastSyncedSeq = latestSeq
				}
			}
		}
		if err := upsertHarnessBindingTx(tx, b); err != nil {
			return TurnOutcomeResult{}, err
		}
	}

	// (f) Optional post-turn archive + dismiss pending receipts (only on explicit reset/clear).
	dismissReceipts := in.ArchiveAfterTurn && shouldDismissPendingReceiptsOnArchiveStatus(in.ArchiveStatus)
	if in.ArchiveAfterTurn {
		if sessionID != "" {
			archived, ok, err := archiveSessionByIDTx(tx, sessionID, in.ArchiveStatus, in.ArchiveLastError, in.ArchiveHandoffNote, now)
			if err != nil {
				return TurnOutcomeResult{}, err
			}
			if ok {
				out.ArchivedSession = &archived
				if botID == "" {
					botID = archived.BotID
				}
			}
		}
		if botID != "" && dismissReceipts {
			if err := dismissPendingReceiptsTx(tx, botID); err != nil {
				return TurnOutcomeResult{}, err
			}
		}
	}

	// (g) Delete completed in-flight run record.
	if runID := strings.TrimSpace(in.DeleteInFlightRunID); runID != "" {
		if _, err := tx.Exec(`DELETE FROM inflight_runs WHERE run_id = ?`, runID); err != nil {
			return TurnOutcomeResult{}, err
		}
	}

	// (g2) Optional pending cold reason for the next turn on this session.
	if reason := NormalizeColdReason(string(in.SetPendingColdReason)); reason != ColdReasonNone && botID != "" && sessionID != "" {
		if err := setPendingColdReasonTx(tx, botID, sessionID, reason); err != nil {
			return TurnOutcomeResult{}, err
		}
	}

	// (h) Emit turn outbox event.
	if kind := strings.TrimSpace(in.EmitOutboxKind); kind != "" {
		payload := strings.TrimSpace(in.EmitOutboxPayload)
		if payload == "" {
			payload = "{}"
		}
		execRes, err := tx.Exec(`
			INSERT INTO turn_outbox(kind, bot_id, session_id, payload, created_at)
			VALUES (?, ?, ?, ?, ?)
		`, kind, botID, sessionID, payload, now)
		if err != nil {
			return TurnOutcomeResult{}, err
		}
		out.OutboxSeq, _ = execRes.LastInsertId()
	}

	if err := tx.Commit(); err != nil {
		return TurnOutcomeResult{}, err
	}

	// Post-commit cache and index maintenance.
	if out.UpdatedMessage != nil {
		s.updateHistoryIndexTools(out.UpdatedMessage.ID, out.UpdatedMessage.Tools)
	}
	for _, ent := range appendedEntries {
		s.appendToHistoryIndex(ent.rowID, ent.msg)
	}
	for b := range rewroteBots {
		s.bumpBotMessageVersion(b)
	}
	for _, ent := range appendedEntries {
		if ent.msg.BotID == "" {
			continue
		}
		if _, already := rewroteBots[ent.msg.BotID]; !already {
			s.bumpBotMessageAppendVersionWithTimestamp(ent.msg.BotID, ent.msg.Role, ent.msg.CreatedAt)
		}
	}
	_ = appendedBots

	if updatedCompactionBlock != nil {
		c := &s.compactionCache
		c.mu.Lock()
		if c.hydrated.Load() {
			c.upsertLocked(newCompactionBlockEntry(*updatedCompactionBlock, updatedCompactionRowID))
		}
		c.mu.Unlock()
		c.evictMessages(updatedCompactionBlock.ID)
		if bridge := s.compactionCache.eventBridge.Load(); bridge != nil {
			_, _ = bridge.RecordCompactionBlock(context.Background(), *updatedCompactionBlock)
		}
	}
	if in.TurnUpdate != nil || in.ArchiveAfterTurn || len(in.AppendMessages) > 0 {
		s.activeSessionCache.bump()
	}
	if in.Binding != nil {
		s.bindingCache.bump()
		s.bindingListCache.bump()
	}
	if len(in.InjectedReceiptIDs) > 0 || dismissReceipts {
		s.bumpTaskVersion()
		s.latestRoutineRunCache.bump()
		s.routineSlotDoneCache.bump()
	}
	if NormalizeColdReason(string(in.SetPendingColdReason)) != ColdReasonNone {
		s.metaCache.bump()
	}

	return out, nil
}

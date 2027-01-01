package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	VaultProposalStatusPending   = "pending"
	VaultProposalStatusResolved  = "resolved"
	VaultProposalStatusRejected  = "rejected"
	VaultProposalStatusExpired   = "expired"
	VaultProposalStatusCancelled = "cancelled"
)

// SyncedVaultSaveProposal stores an encrypted pending vault save proposal (or
// its wiped terminal tombstone) so cross-host confirmation succeeds even if the
// originating host goes offline. Secret material is ONLY stored inside
// CiphertextB64 encrypted with the cluster Vault keyring.
type SyncedVaultSaveProposal struct {
	ProposalID     string   `json:"proposalId"`
	CardID         string   `json:"cardId"`
	BotID          string   `json:"botId"`
	TaskID         string   `json:"taskId,omitempty"`
	Title          string   `json:"title"`
	Kind           string   `json:"kind"`
	Subkind        string   `json:"subkind,omitempty"`
	IsOverwrite    bool     `json:"isOverwrite,omitempty"`
	ExistingItemID string   `json:"existingItemId,omitempty"`
	ExistingTitle  string   `json:"existingTitle,omitempty"`
	ConflictFields []string `json:"conflictFields,omitempty"`
	Reason         string   `json:"reason,omitempty"`
	Source         string   `json:"source,omitempty"`
	KeyID          string   `json:"keyId,omitempty"`
	SaltHex        string   `json:"saltHex,omitempty"`
	NonceHex       string   `json:"nonceHex,omitempty"`
	CiphertextB64  string   `json:"ciphertextB64,omitempty"`
	Status         string   `json:"status"`
	OriginHost     string   `json:"originHost,omitempty"`
	CreatedAt      string   `json:"createdAt"`
	ExpiresAt      string   `json:"expiresAt"`
	UpdatedAt      string   `json:"updatedAt"`
}

func IsVaultProposalTerminalStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case VaultProposalStatusResolved,
		VaultProposalStatusRejected,
		VaultProposalStatusExpired,
		VaultProposalStatusCancelled:
		return true
	default:
		return false
	}
}

func (s *Store) UpsertSyncedVaultSaveProposal(p SyncedVaultSaveProposal) (bool, error) {
	if s == nil || s.db == nil {
		return false, nil
	}
	p.ProposalID = strings.TrimSpace(p.ProposalID)
	if p.ProposalID == "" {
		return false, nil
	}
	if strings.TrimSpace(p.Status) == "" {
		p.Status = VaultProposalStatusPending
	}
	nowStr := time.Now().UTC().Format(FixedWidthUTCFormat)
	if strings.TrimSpace(p.CreatedAt) == "" {
		p.CreatedAt = nowStr
	}
	if strings.TrimSpace(p.UpdatedAt) == "" {
		p.UpdatedAt = nowStr
	}
	if IsVaultProposalTerminalStatus(p.Status) {
		// Always wipe ciphertext when transitioning to any terminal tombstone.
		p.KeyID = ""
		p.SaltHex = ""
		p.NonceHex = ""
		p.CiphertextB64 = ""
	}
	conflictsJSON := "[]"
	if len(p.ConflictFields) > 0 {
		if raw, err := json.Marshal(p.ConflictFields); err == nil {
			conflictsJSON = string(raw)
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	var curStatus, curUpdated string
	err = tx.QueryRow(
		`SELECT status, updated_at FROM vault_save_proposals WHERE proposal_id = ?`,
		p.ProposalID,
	).Scan(&curStatus, &curUpdated)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if err == nil {
		// Terminal tombstones always win over pending; otherwise LWW by updated_at.
		if IsVaultProposalTerminalStatus(curStatus) && !IsVaultProposalTerminalStatus(p.Status) {
			return false, nil
		}
		if curStatus == p.Status && curUpdated >= p.UpdatedAt {
			return false, nil
		}
		if !IsVaultProposalTerminalStatus(p.Status) && curUpdated >= p.UpdatedAt {
			return false, nil
		}
	}
	_, execErr := tx.Exec(`
			INSERT INTO vault_save_proposals (
				proposal_id, card_id, bot_id, task_id, title, kind, subkind,
				is_overwrite, existing_item_id, existing_title, conflict_fields_json,
				reason, source, key_id, salt_hex, nonce_hex, ciphertext_b64,
				status, origin_host, created_at, expires_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(proposal_id) DO UPDATE SET
				card_id = CASE WHEN excluded.card_id != '' THEN excluded.card_id ELSE vault_save_proposals.card_id END,
				bot_id = CASE WHEN excluded.bot_id != '' THEN excluded.bot_id ELSE vault_save_proposals.bot_id END,
				task_id = CASE WHEN excluded.task_id != '' THEN excluded.task_id ELSE vault_save_proposals.task_id END,
				title = CASE WHEN excluded.title != '' THEN excluded.title ELSE vault_save_proposals.title END,
				kind = CASE WHEN excluded.kind != '' THEN excluded.kind ELSE vault_save_proposals.kind END,
				subkind = CASE WHEN excluded.subkind != '' THEN excluded.subkind ELSE vault_save_proposals.subkind END,
				is_overwrite = excluded.is_overwrite,
				existing_item_id = excluded.existing_item_id,
				existing_title = excluded.existing_title,
				conflict_fields_json = excluded.conflict_fields_json,
				reason = excluded.reason,
				source = excluded.source,
				key_id = excluded.key_id,
				salt_hex = excluded.salt_hex,
				nonce_hex = excluded.nonce_hex,
				ciphertext_b64 = excluded.ciphertext_b64,
				status = excluded.status,
				origin_host = CASE WHEN excluded.origin_host != '' THEN excluded.origin_host ELSE vault_save_proposals.origin_host END,
				expires_at = CASE WHEN excluded.expires_at != '' THEN excluded.expires_at ELSE vault_save_proposals.expires_at END,
				updated_at = excluded.updated_at
		`,
		p.ProposalID, p.CardID, p.BotID, p.TaskID, p.Title, p.Kind, p.Subkind,
		boolToInt(p.IsOverwrite), p.ExistingItemID, p.ExistingTitle, conflictsJSON,
		p.Reason, p.Source, p.KeyID, p.SaltHex, p.NonceHex, p.CiphertextB64,
		p.Status, p.OriginHost, p.CreatedAt, p.ExpiresAt, p.UpdatedAt,
	)
	if execErr != nil {
		return false, execErr
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) GetSyncedVaultSaveProposal(proposalID string) (SyncedVaultSaveProposal, bool, error) {
	if s == nil || s.db == nil {
		return SyncedVaultSaveProposal{}, false, nil
	}
	proposalID = strings.TrimSpace(proposalID)
	if proposalID == "" {
		return SyncedVaultSaveProposal{}, false, nil
	}
	var out SyncedVaultSaveProposal
	var isOver int
	var conflictsJSON string
	err := s.reader().QueryRow(`
		SELECT proposal_id, card_id, bot_id, task_id, title, kind, subkind,
			is_overwrite, existing_item_id, existing_title, conflict_fields_json,
			reason, source, key_id, salt_hex, nonce_hex, ciphertext_b64,
			status, origin_host, created_at, expires_at, updated_at
		FROM vault_save_proposals
		WHERE proposal_id = ?
	`, proposalID).Scan(
		&out.ProposalID, &out.CardID, &out.BotID, &out.TaskID, &out.Title, &out.Kind, &out.Subkind,
		&isOver, &out.ExistingItemID, &out.ExistingTitle, &conflictsJSON,
		&out.Reason, &out.Source, &out.KeyID, &out.SaltHex, &out.NonceHex, &out.CiphertextB64,
		&out.Status, &out.OriginHost, &out.CreatedAt, &out.ExpiresAt, &out.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return SyncedVaultSaveProposal{}, false, nil
	}
	if err != nil {
		return SyncedVaultSaveProposal{}, false, err
	}
	out.IsOverwrite = isOver != 0
	out.ConflictFields = unmarshalStringSlice(conflictsJSON)
	return out, true, nil
}

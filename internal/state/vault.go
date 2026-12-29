package state

import (
	"bot-hub/internal/vault"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

func init() {
	schemaMigrations = append(schemaMigrations, struct {
		table   string
		cols    []schemaColSpec
		indexes []string
	}{
		table: "vault_items",
		cols: []schemaColSpec{
			{"passkey_rp_id", "TEXT NOT NULL DEFAULT ''"},
			{"passkey_rp_name", "TEXT NOT NULL DEFAULT ''"},
			{"passkey_credential_id", "TEXT NOT NULL DEFAULT ''"},
			{"passkey_user_handle", "TEXT NOT NULL DEFAULT ''"},
			{"passkey_user_display_name", "TEXT NOT NULL DEFAULT ''"},
			{"passkey_algorithm", "INTEGER NOT NULL DEFAULT 0"},
			{"passkey_sign_count", "INTEGER NOT NULL DEFAULT 0"},
			{"passkey_transports_json", "TEXT NOT NULL DEFAULT '[]'"},
			{"passkey_backup_eligible", "INTEGER NOT NULL DEFAULT 0"},
			{"passkey_backup_state", "INTEGER NOT NULL DEFAULT 0"},
			{"otp_type", "TEXT NOT NULL DEFAULT ''"},
			{"otp_counter", "INTEGER NOT NULL DEFAULT 0"},
			{"has_recovery_codes", "INTEGER NOT NULL DEFAULT 0"},
			{"external_source", "TEXT NOT NULL DEFAULT ''"},
			{"custom_field_keys_json", "TEXT NOT NULL DEFAULT '[]'"},
			{"card_brand", "TEXT NOT NULL DEFAULT ''"},
			{"card_last4", "TEXT NOT NULL DEFAULT ''"},
			{"card_exp_month", "INTEGER NOT NULL DEFAULT 0"},
			{"card_exp_year", "INTEGER NOT NULL DEFAULT 0"},
			{"card_nickname", "TEXT NOT NULL DEFAULT ''"},
			{"billing_address_id", "TEXT NOT NULL DEFAULT ''"},
			{"has_cvv", "INTEGER NOT NULL DEFAULT 0"},
			{"bank_name", "TEXT NOT NULL DEFAULT ''"},
			{"account_type", "TEXT NOT NULL DEFAULT ''"},
			{"account_last4", "TEXT NOT NULL DEFAULT ''"},
			{"addr_label", "TEXT NOT NULL DEFAULT ''"},
			{"addr_city_summary", "TEXT NOT NULL DEFAULT ''"},
		},
		indexes: []string{
			`CREATE INDEX IF NOT EXISTS idx_vault_items_passkey_rp ON vault_items(passkey_rp_id) WHERE passkey_rp_id != '' AND deleted_at = ''`,
			`CREATE INDEX IF NOT EXISTS idx_vault_items_passkey_cred ON vault_items(passkey_credential_id) WHERE passkey_credential_id != '' AND deleted_at = ''`,
		},
	})
}

func (s *Store) GetVaultMeta(key string) string {
	return s.GetMeta(key)
}
func (s *Store) SetVaultMeta(key, val string) error {
	return s.SetMeta(key, val)
}
func marshalStringSlice(in []string) string {
	if len(in) == 0 {
		return "[]"
	}
	b, err := json.Marshal(in)
	if err != nil {
		return "[]"
	}
	return string(b)
}
func unmarshalStringSlice(raw string) []string {
	if raw == "" || raw == "[]" {
		return nil
	}
	if raw = strings.TrimSpace(raw); raw == "" || raw == "[]" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

const vaultColumns = `
	id, kind, subkind, title, subtitle, url, hosts_json, username, env_keys_json,
	ssh_public_key, ssh_fingerprint, ssh_algorithm, ssh_host, ssh_port, target_node_id,
	tags_json, auto_approve, allowed_bots_json, has_totp, has_note,
	passkey_rp_id, passkey_rp_name, passkey_credential_id, passkey_user_handle, passkey_user_display_name,
	passkey_algorithm, passkey_sign_count, passkey_transports_json, passkey_backup_eligible, passkey_backup_state,
	otp_type, otp_counter, has_recovery_codes, external_source, custom_field_keys_json,
	card_brand, card_last4, card_exp_month, card_exp_year, card_nickname, billing_address_id, has_cvv,
	bank_name, account_type, account_last4, addr_label, addr_city_summary,
	key_id, salt_hex, nonce_hex, ciphertext_b64, origin_host, origin_peer_id, pq_sig_json,
	last_used_at, last_used_by, usage_count, created_at, updated_at, deleted_at
`

const vaultUpsertSQL = `
	INSERT INTO vault_items (
		id, kind, subkind, title, subtitle, url, hosts_json, username, env_keys_json,
		ssh_public_key, ssh_fingerprint, ssh_algorithm, ssh_host, ssh_port, target_node_id,
		tags_json, auto_approve, allowed_bots_json, has_totp, has_note,
		passkey_rp_id, passkey_rp_name, passkey_credential_id, passkey_user_handle, passkey_user_display_name,
		passkey_algorithm, passkey_sign_count, passkey_transports_json, passkey_backup_eligible, passkey_backup_state,
		otp_type, otp_counter, has_recovery_codes, external_source, custom_field_keys_json,
		card_brand, card_last4, card_exp_month, card_exp_year, card_nickname, billing_address_id, has_cvv,
		bank_name, account_type, account_last4, addr_label, addr_city_summary,
		key_id, salt_hex, nonce_hex, ciphertext_b64, origin_host, origin_peer_id, pq_sig_json,
		last_used_at, last_used_by, usage_count, created_at, updated_at, deleted_at
	) VALUES (
		?, ?, ?, ?, ?, ?, ?, ?, ?,
		?, ?, ?, ?, ?, ?,
		?, ?, ?, ?, ?,
		?, ?, ?, ?, ?,
		?, ?, ?, ?, ?,
		?, ?, ?, ?, ?,
		?, ?, ?, ?, ?, ?, ?,
		?, ?, ?, ?, ?,
		?, ?, ?, ?, ?, ?, ?,
		?, ?, ?, ?, ?, ?
	)
	ON CONFLICT(id) DO UPDATE SET
		kind = excluded.kind,
		subkind = excluded.subkind,
		title = excluded.title,
		subtitle = excluded.subtitle,
		url = excluded.url,
		hosts_json = excluded.hosts_json,
		username = excluded.username,
		env_keys_json = excluded.env_keys_json,
		ssh_public_key = excluded.ssh_public_key,
		ssh_fingerprint = excluded.ssh_fingerprint,
		ssh_algorithm = excluded.ssh_algorithm,
		ssh_host = excluded.ssh_host,
		ssh_port = excluded.ssh_port,
		target_node_id = excluded.target_node_id,
		tags_json = excluded.tags_json,
		auto_approve = excluded.auto_approve,
		allowed_bots_json = excluded.allowed_bots_json,
		has_totp = excluded.has_totp,
		has_note = excluded.has_note,
		passkey_rp_id = excluded.passkey_rp_id,
		passkey_rp_name = excluded.passkey_rp_name,
		passkey_credential_id = excluded.passkey_credential_id,
		passkey_user_handle = excluded.passkey_user_handle,
		passkey_user_display_name = excluded.passkey_user_display_name,
		passkey_algorithm = excluded.passkey_algorithm,
		passkey_sign_count = excluded.passkey_sign_count,
		passkey_transports_json = excluded.passkey_transports_json,
		passkey_backup_eligible = excluded.passkey_backup_eligible,
		passkey_backup_state = excluded.passkey_backup_state,
		otp_type = excluded.otp_type,
		otp_counter = excluded.otp_counter,
		has_recovery_codes = excluded.has_recovery_codes,
		external_source = excluded.external_source,
		custom_field_keys_json = excluded.custom_field_keys_json,
		card_brand = excluded.card_brand,
		card_last4 = excluded.card_last4,
		card_exp_month = excluded.card_exp_month,
		card_exp_year = excluded.card_exp_year,
		card_nickname = excluded.card_nickname,
		billing_address_id = excluded.billing_address_id,
		has_cvv = excluded.has_cvv,
		bank_name = excluded.bank_name,
		account_type = excluded.account_type,
		account_last4 = excluded.account_last4,
		addr_label = excluded.addr_label,
		addr_city_summary = excluded.addr_city_summary,
		key_id = excluded.key_id,
		salt_hex = excluded.salt_hex,
		nonce_hex = excluded.nonce_hex,
		ciphertext_b64 = excluded.ciphertext_b64,
		origin_host = excluded.origin_host,
		origin_peer_id = excluded.origin_peer_id,
		pq_sig_json = excluded.pq_sig_json,
		last_used_at = CASE WHEN excluded.last_used_at != '' THEN excluded.last_used_at ELSE vault_items.last_used_at END,
		last_used_by = CASE WHEN excluded.last_used_by != '' THEN excluded.last_used_by ELSE vault_items.last_used_by END,
		usage_count = CASE WHEN excluded.usage_count > vault_items.usage_count THEN excluded.usage_count ELSE vault_items.usage_count END,
		created_at = vault_items.created_at,
		updated_at = excluded.updated_at,
		deleted_at = excluded.deleted_at
`

func vaultRecordExecArgs(r vault.StoredRecord) []any {
	r.CreatedAt = NormalizeTimestampUTC(r.CreatedAt)
	if r.UpdatedAt = NormalizeTimestampUTC(r.UpdatedAt); r.DeletedAt != "" {
		r.DeletedAt = NormalizeTimestampUTC(r.DeletedAt)
	}
	return []any{
		r.ID, r.Kind, r.Subkind, r.Title, r.Subtitle, r.URL, marshalStringSlice(r.Hosts), r.Username, marshalStringSlice(r.EnvKeys),
		r.SSHPublicKey, r.SSHFingerprint, r.SSHAlgorithm, r.SSHHost, r.SSHPort, r.TargetNodeID,
		marshalStringSlice(r.Tags), boolToInt(r.AutoApprove), marshalStringSlice(r.AllowedBots), boolToInt(r.HasTOTP), boolToInt(r.HasNote),
		r.PasskeyRPID, r.PasskeyRPName, r.PasskeyCredentialID, r.PasskeyUserHandle, r.PasskeyUserDisplayName,
		r.PasskeyAlgorithm, int64(r.PasskeySignCount), marshalStringSlice(r.PasskeyTransports), boolToInt(r.PasskeyBackupEligible), boolToInt(r.PasskeyBackupState),
		r.OTPType, int64(r.OTPCounter), boolToInt(r.HasRecoveryCodes), r.ExternalSource, marshalStringSlice(r.CustomFieldKeys),
		r.CardBrand, r.CardLast4, r.CardExpMonth, r.CardExpYear, r.CardNickname, r.BillingAddressID, boolToInt(r.HasCVV),
		r.BankName, r.AccountType, r.AccountLast4, r.AddrLabel, r.AddrCitySummary,
		r.KeyID, r.SaltHex, r.NonceHex, r.CiphertextB64, r.OriginHost, r.OriginPeerID, r.PQSigJSON,
		r.LastUsedAt, r.LastUsedBy, r.UsageCount, r.CreatedAt, r.UpdatedAt, r.DeletedAt,
	}
}

func scanVaultRow(scanner interface{ Scan(dest ...any) error }) (vault.StoredRecord, error) {
	var (
		r               vault.StoredRecord
		hostsRaw        string
		envKeysRaw      string
		customFieldsRaw string
		tagsRaw         string
		allowedRaw      string
		transportsRaw   string
		autoApprove     int
		hasTOTP         int
		hasNote         int
		pkSignCount     int64
		pkBackupElig    int
		pkBackupState   int
		otpCounter      int64
		hasRecCodes     int
		hasCVV          int
	)
	if err := scanner.Scan(
		&r.ID, &r.Kind, &r.Subkind, &r.Title, &r.Subtitle, &r.URL, &hostsRaw, &r.Username, &envKeysRaw,
		&r.SSHPublicKey, &r.SSHFingerprint, &r.SSHAlgorithm, &r.SSHHost, &r.SSHPort, &r.TargetNodeID,
		&tagsRaw, &autoApprove, &allowedRaw, &hasTOTP, &hasNote,
		&r.PasskeyRPID, &r.PasskeyRPName, &r.PasskeyCredentialID, &r.PasskeyUserHandle, &r.PasskeyUserDisplayName,
		&r.PasskeyAlgorithm, &pkSignCount, &transportsRaw, &pkBackupElig, &pkBackupState,
		&r.OTPType, &otpCounter, &hasRecCodes, &r.ExternalSource, &customFieldsRaw,
		&r.CardBrand, &r.CardLast4, &r.CardExpMonth, &r.CardExpYear, &r.CardNickname, &r.BillingAddressID, &hasCVV,
		&r.BankName, &r.AccountType, &r.AccountLast4, &r.AddrLabel, &r.AddrCitySummary,
		&r.KeyID, &r.SaltHex, &r.NonceHex, &r.CiphertextB64, &r.OriginHost, &r.OriginPeerID, &r.PQSigJSON,
		&r.LastUsedAt, &r.LastUsedBy, &r.UsageCount, &r.CreatedAt, &r.UpdatedAt, &r.DeletedAt,
	); err != nil {
		return vault.StoredRecord{}, err
	}
	r.Hosts = unmarshalStringSlice(hostsRaw)
	r.EnvKeys = unmarshalStringSlice(envKeysRaw)
	r.CustomFieldKeys = unmarshalStringSlice(customFieldsRaw)
	r.Tags = unmarshalStringSlice(tagsRaw)
	r.AllowedBots = unmarshalStringSlice(allowedRaw)
	r.PasskeyTransports = unmarshalStringSlice(transportsRaw)
	r.AutoApprove = autoApprove != 0
	r.HasTOTP = hasTOTP != 0
	r.HasNote = hasNote != 0
	if pkSignCount > 0 {
		r.PasskeySignCount = uint32(pkSignCount)
	}
	r.PasskeyBackupEligible = pkBackupElig != 0
	r.PasskeyBackupState = pkBackupState != 0
	if otpCounter > 0 {
		r.OTPCounter = uint64(otpCounter)
	}
	r.HasRecoveryCodes = hasRecCodes != 0
	r.HasCVV = hasCVV != 0
	return r, nil
}
func (s *Store) loadVaultRecordsSnapshot() (vaultRecordsSnapshot, error) {
	if cached, ver, hit := s.vaultRecordsCache.get(struct{}{}); hit {
		return cached, nil
	} else {
		rows, err := s.reader().Query(`SELECT ` + vaultColumns + ` FROM vault_items ORDER BY updated_at DESC, id ASC`)
		if err != nil {
			return vaultRecordsSnapshot{}, err
		}
		defer rows.Close()
		var all, active []vault.StoredRecord
		byID := make(map[string]vault.StoredRecord, 16)
		for rows.Next() {
			r, sErr := scanVaultRow(rows)
			if sErr != nil {
				return vaultRecordsSnapshot{}, sErr
			}
			all = append(all, r)
			if r.DeletedAt == "" {
				active = append(active, r)
			}
			byID[r.ID] = r
		}
		if err := rows.Err(); err != nil {
			return vaultRecordsSnapshot{}, err
		}
		snap := vaultRecordsSnapshot{all: all, active: active, byID: byID}
		s.vaultRecordsCache.put(struct{}{}, ver, snap, 1)
		return snap, nil
	}
}
func (s *Store) ListVaultRecords(includeDeleted bool) ([]vault.StoredRecord, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	snap, err := s.loadVaultRecordsSnapshot()
	if err != nil {
		return nil, err
	}
	if includeDeleted {
		return cloneVaultRecords(snap.all), nil
	}
	return cloneVaultRecords(snap.active), nil
}
func (s *Store) ListVaultRecordsUpdatedAfter(afterUpdatedAt string) ([]vault.StoredRecord, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	after := strings.TrimSpace(afterUpdatedAt)
	if after == "" {
		return s.ListVaultRecords(true)
	}
	normAfter := NormalizeTimestampUTC(after)
	snap, err := s.loadVaultRecordsSnapshot()
	if err != nil {
		return nil, err
	}
	// snap.all is sorted by updated_at DESC, id ASC; O(1) fast path when idle.
	if len(snap.all) == 0 || snap.all[0].UpdatedAt <= normAfter {
		return nil, nil
	}
	n := 0
	for n < len(snap.all) && snap.all[n].UpdatedAt > normAfter {
		n++
	}
	out := make([]vault.StoredRecord, n)
	for i := 0; i < n; i++ {
		out[i] = cloneVaultRecord(snap.all[i])
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt < out[j].UpdatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}
func (s *Store) UpsertVaultRecordsBatch(records []vault.StoredRecord) error {
	if s == nil || s.db == nil || len(records) == 0 {
		return nil
	}
	if len(records) == 1 {
		return s.UpsertVaultRecord(records[0])
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.Prepare(vaultUpsertSQL)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range records {
		if _, err := stmt.Exec(vaultRecordExecArgs(r)...); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.vaultRecordsCache.bump()
	s.vaultRecVer.Add(1)
	return nil
}
func (s *Store) VaultRecordsVersion() uint64 {
	if s == nil {
		return 0
	}
	return s.vaultRecVer.Load()
}
func (s *Store) GetVaultRecord(id string, includeDeleted bool) (vault.StoredRecord, bool, error) {
	if s == nil || s.reader() == nil {
		return vault.StoredRecord{}, false, nil
	}
	key := strings.TrimSpace(id)
	if key == "" {
		return vault.StoredRecord{}, false, nil
	}
	snap, err := s.loadVaultRecordsSnapshot()
	if err != nil {
		return vault.StoredRecord{}, false, err
	}
	rec, ok := snap.byID[key]
	if !ok || (!includeDeleted && rec.DeletedAt != "") {
		return vault.StoredRecord{}, false, nil
	}
	return cloneVaultRecord(rec), true, nil
}
func (s *Store) UpsertVaultRecord(r vault.StoredRecord) error {
	if s == nil || s.db == nil {
		return errors.New("state store unavailable")
	}
	args := vaultRecordExecArgs(r)
	var err error
	if st := s.getLazyStmt(lazyStmtUpsertVaultRecord); st != nil {
		_, err = st.Exec(args...)
	} else {
		_, err = s.db.Exec(vaultUpsertSQL, args...)
	}
	if err == nil {
		s.vaultRecordsCache.bump()
		s.vaultRecVer.Add(1)
	}
	return err
}
func (s *Store) TouchVaultUsage(id, actor, usedAt string) error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.Exec(`
		UPDATE vault_items
		SET last_used_at = ?, last_used_by = ?, usage_count = usage_count + 1
		WHERE id = ?
	`, NormalizeTimestampUTC(usedAt), strings.TrimSpace(actor), strings.TrimSpace(id))
	if err == nil {
		s.vaultRecordsCache.bump()
	}
	return err
}
func (s *Store) RecordVaultUsage(id, actor, usedAt string, entry vault.AuditEntry) error {
	if s == nil || s.db == nil {
		return nil
	}
	ts := NormalizeTimestampUTC(usedAt)
	auditTS := NormalizeTimestampUTC(entry.CreatedAt)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`
		UPDATE vault_items
		SET last_used_at = ?, last_used_by = ?, usage_count = usage_count + 1
		WHERE id = ?
	`, ts, strings.TrimSpace(actor), strings.TrimSpace(id)); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err = tx.Exec(`
		INSERT INTO vault_audit(item_id, item_title, actor_kind, actor_id, caller_cwd, action, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, entry.ItemID, entry.ItemTitle, entry.ActorKind, entry.ActorID, entry.CallerCwd, entry.Action, auditTS); err != nil {
		_ = tx.Rollback()
		return err
	}
	if s.vaultAuditWrites.Add(1)%32 == 0 {
		_, _ = tx.Exec(`
			DELETE FROM vault_audit WHERE id < (
				SELECT id FROM vault_audit ORDER BY id DESC LIMIT 1 OFFSET 199
			)
		`)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.vaultRecordsCache.bump()
	return nil
}
func (s *Store) AppendVaultAudit(entry vault.AuditEntry) error {
	if s == nil || s.db == nil {
		return nil
	}
	ts := NormalizeTimestampUTC(entry.CreatedAt)
	_, err := s.db.Exec(`
		INSERT INTO vault_audit(item_id, item_title, actor_kind, actor_id, caller_cwd, action, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, entry.ItemID, entry.ItemTitle, entry.ActorKind, entry.ActorID, entry.CallerCwd, entry.Action, ts)
	if err == nil && s.vaultAuditWrites.Add(1)%32 == 0 {
		_, _ = s.db.Exec(`
			DELETE FROM vault_audit WHERE id < (
				SELECT id FROM vault_audit ORDER BY id DESC LIMIT 1 OFFSET 199
			)
		`)
	}
	return err
}
func (s *Store) ListVaultAudit(limit int) ([]vault.AuditEntry, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	rows, err := s.reader().Query(`
		SELECT id, item_id, item_title, actor_kind, actor_id, caller_cwd, action, created_at
		FROM vault_audit
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []vault.AuditEntry
	for rows.Next() {
		var e vault.AuditEntry
		if sErr := rows.Scan(&e.ID, &e.ItemID, &e.ItemTitle, &e.ActorKind, &e.ActorID, &e.CallerCwd, &e.Action, &e.CreatedAt); sErr != nil {
			return nil, sErr
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

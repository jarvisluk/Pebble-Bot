package state

import (
	"bot-hub/internal/vault"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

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
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

const vaultColumns = `
	id, kind, subkind, title, subtitle, url, hosts_json, username, env_keys_json,
	ssh_public_key, ssh_fingerprint, ssh_algorithm, ssh_host, ssh_port, target_node_id,
	tags_json, auto_approve, allowed_bots_json, has_totp, has_note,
	key_id, salt_hex, nonce_hex, ciphertext_b64, origin_host, origin_peer_id, pq_sig_json,
	last_used_at, last_used_by, usage_count, created_at, updated_at, deleted_at
`

func scanVaultRow(scanner interface{ Scan(dest ...any) error }) (vault.StoredRecord, error) {
	var (
		r           vault.StoredRecord
		hostsRaw    string
		envKeysRaw  string
		tagsRaw     string
		allowedRaw  string
		autoApprove int
		hasTOTP     int
		hasNote     int
	)
	err := scanner.Scan(
		&r.ID, &r.Kind, &r.Subkind, &r.Title, &r.Subtitle, &r.URL, &hostsRaw, &r.Username, &envKeysRaw,
		&r.SSHPublicKey, &r.SSHFingerprint, &r.SSHAlgorithm, &r.SSHHost, &r.SSHPort, &r.TargetNodeID,
		&tagsRaw, &autoApprove, &allowedRaw, &hasTOTP, &hasNote,
		&r.KeyID, &r.SaltHex, &r.NonceHex, &r.CiphertextB64, &r.OriginHost, &r.OriginPeerID, &r.PQSigJSON,
		&r.LastUsedAt, &r.LastUsedBy, &r.UsageCount, &r.CreatedAt, &r.UpdatedAt, &r.DeletedAt,
	)
	if err != nil {
		return vault.StoredRecord{}, err
	}
	r.Hosts = unmarshalStringSlice(hostsRaw)
	r.EnvKeys = unmarshalStringSlice(envKeysRaw)
	r.Tags = unmarshalStringSlice(tagsRaw)
	r.AllowedBots = unmarshalStringSlice(allowedRaw)
	r.AutoApprove = autoApprove != 0
	r.HasTOTP = hasTOTP != 0
	r.HasNote = hasNote != 0
	return r, nil
}

func (s *Store) ListVaultRecords(includeDeleted bool) ([]vault.StoredRecord, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	query := `SELECT ` + vaultColumns + ` FROM vault_items `
	if !includeDeleted {
		query += `WHERE deleted_at = '' `
	}
	query += `ORDER BY updated_at DESC, id ASC`

	rows, err := s.reader().Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []vault.StoredRecord
	for rows.Next() {
		r, sErr := scanVaultRow(rows)
		if sErr != nil {
			return nil, sErr
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ListVaultRecordsUpdatedAfter(afterUpdatedAt string) ([]vault.StoredRecord, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	after := strings.TrimSpace(afterUpdatedAt)
	if after == "" {
		return s.ListVaultRecords(true)
	}
	rows, err := s.reader().Query(
		`SELECT `+vaultColumns+` FROM vault_items WHERE updated_at > ? ORDER BY updated_at ASC, id ASC`,
		NormalizeTimestampUTC(after),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []vault.StoredRecord
	for rows.Next() {
		r, sErr := scanVaultRow(rows)
		if sErr != nil {
			return nil, sErr
		}
		out = append(out, r)
	}
	return out, rows.Err()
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

	stmt, err := tx.Prepare(`
		INSERT INTO vault_items (
			id, kind, subkind, title, subtitle, url, hosts_json, username, env_keys_json,
			ssh_public_key, ssh_fingerprint, ssh_algorithm, ssh_host, ssh_port, target_node_id,
			tags_json, auto_approve, allowed_bots_json, has_totp, has_note,
			key_id, salt_hex, nonce_hex, ciphertext_b64, origin_host, origin_peer_id, pq_sig_json,
			last_used_at, last_used_by, usage_count, created_at, updated_at, deleted_at
		) VALUES (
			?, ?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?,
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
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, r := range records {
		aa, ht, hn := 0, 0, 0
		if r.AutoApprove {
			aa = 1
		}
		if r.HasTOTP {
			ht = 1
		}
		if r.HasNote {
			hn = 1
		}
		r.CreatedAt = NormalizeTimestampUTC(r.CreatedAt)
		r.UpdatedAt = NormalizeTimestampUTC(r.UpdatedAt)
		if r.DeletedAt != "" {
			r.DeletedAt = NormalizeTimestampUTC(r.DeletedAt)
		}
		if _, err := stmt.Exec(
			r.ID, r.Kind, r.Subkind, r.Title, r.Subtitle, r.URL, marshalStringSlice(r.Hosts), r.Username, marshalStringSlice(r.EnvKeys),
			r.SSHPublicKey, r.SSHFingerprint, r.SSHAlgorithm, r.SSHHost, r.SSHPort, r.TargetNodeID,
			marshalStringSlice(r.Tags), aa, marshalStringSlice(r.AllowedBots), ht, hn,
			r.KeyID, r.SaltHex, r.NonceHex, r.CiphertextB64, r.OriginHost, r.OriginPeerID, r.PQSigJSON,
			r.LastUsedAt, r.LastUsedBy, r.UsageCount, r.CreatedAt, r.UpdatedAt, r.DeletedAt,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) GetVaultRecord(id string, includeDeleted bool) (vault.StoredRecord, bool, error) {
	if s == nil || s.reader() == nil {
		return vault.StoredRecord{}, false, nil
	}
	query := `SELECT ` + vaultColumns + ` FROM vault_items WHERE id = ?`
	if !includeDeleted {
		query += ` AND deleted_at = ''`
	}
	r, err := scanVaultRow(s.reader().QueryRow(query, strings.TrimSpace(id)))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return vault.StoredRecord{}, false, nil
		}
		return vault.StoredRecord{}, false, err
	}
	return r, true, nil
}

func (s *Store) UpsertVaultRecord(r vault.StoredRecord) error {
	if s == nil || s.db == nil {
		return errors.New("state store unavailable")
	}
	aa := 0
	if r.AutoApprove {
		aa = 1
	}
	ht := 0
	if r.HasTOTP {
		ht = 1
	}
	hn := 0
	if r.HasNote {
		hn = 1
	}
	r.CreatedAt = NormalizeTimestampUTC(r.CreatedAt)
	r.UpdatedAt = NormalizeTimestampUTC(r.UpdatedAt)
	if r.DeletedAt != "" {
		r.DeletedAt = NormalizeTimestampUTC(r.DeletedAt)
	}
	_, err := s.db.Exec(`
		INSERT INTO vault_items (
			id, kind, subkind, title, subtitle, url, hosts_json, username, env_keys_json,
			ssh_public_key, ssh_fingerprint, ssh_algorithm, ssh_host, ssh_port, target_node_id,
			tags_json, auto_approve, allowed_bots_json, has_totp, has_note,
			key_id, salt_hex, nonce_hex, ciphertext_b64, origin_host, origin_peer_id, pq_sig_json,
			last_used_at, last_used_by, usage_count, created_at, updated_at, deleted_at
		) VALUES (
			?, ?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?,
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
	`,
		r.ID, r.Kind, r.Subkind, r.Title, r.Subtitle, r.URL, marshalStringSlice(r.Hosts), r.Username, marshalStringSlice(r.EnvKeys),
		r.SSHPublicKey, r.SSHFingerprint, r.SSHAlgorithm, r.SSHHost, r.SSHPort, r.TargetNodeID,
		marshalStringSlice(r.Tags), aa, marshalStringSlice(r.AllowedBots), ht, hn,
		r.KeyID, r.SaltHex, r.NonceHex, r.CiphertextB64, r.OriginHost, r.OriginPeerID, r.PQSigJSON,
		r.LastUsedAt, r.LastUsedBy, r.UsageCount, r.CreatedAt, r.UpdatedAt, r.DeletedAt,
	)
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
	return err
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
	if err == nil {
		_, _ = s.db.Exec(`
			DELETE FROM vault_audit WHERE id NOT IN (
				SELECT id FROM vault_audit ORDER BY created_at DESC, id DESC LIMIT 200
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

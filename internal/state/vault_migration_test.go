package state

import (
	"bot-hub/internal/vault"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestVaultSQLiteMigrationAndNewFieldsRoundTrip(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "legacy_vault.db")

	// Simulate a pre-upgrade database that only has the original vault_items columns.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	legacyDDL := `
		CREATE TABLE vault_items (
			id TEXT PRIMARY KEY, kind TEXT NOT NULL, subkind TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL, subtitle TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '',
			hosts_json TEXT NOT NULL DEFAULT '[]', username TEXT NOT NULL DEFAULT '',
			env_keys_json TEXT NOT NULL DEFAULT '[]', ssh_public_key TEXT NOT NULL DEFAULT '',
			ssh_fingerprint TEXT NOT NULL DEFAULT '', ssh_algorithm TEXT NOT NULL DEFAULT '',
			ssh_host TEXT NOT NULL DEFAULT '', ssh_port INTEGER NOT NULL DEFAULT 0,
			target_node_id TEXT NOT NULL DEFAULT '', tags_json TEXT NOT NULL DEFAULT '[]',
			auto_approve INTEGER NOT NULL DEFAULT 1, allowed_bots_json TEXT NOT NULL DEFAULT '[]',
			has_totp INTEGER NOT NULL DEFAULT 0, has_note INTEGER NOT NULL DEFAULT 0,
			key_id TEXT NOT NULL, salt_hex TEXT NOT NULL, nonce_hex TEXT NOT NULL,
			ciphertext_b64 TEXT NOT NULL, origin_host TEXT NOT NULL DEFAULT '',
			origin_peer_id TEXT NOT NULL DEFAULT '', pq_sig_json TEXT NOT NULL DEFAULT '',
			last_used_at TEXT NOT NULL DEFAULT '', last_used_by TEXT NOT NULL DEFAULT '',
			usage_count INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL, deleted_at TEXT NOT NULL DEFAULT ''
		);
		INSERT INTO vault_items (
			id, kind, title, key_id, salt_hex, nonce_hex, ciphertext_b64, created_at, updated_at
		) VALUES (
			'vlt_legacy_1', 'website_login', 'Legacy Login', 'vk_1', 'aa', 'bb', 'cc', '2026-01-01T00:00:00.000000000Z', '2026-01-01T00:00:00.000000000Z'
		);
	`
	if _, err := rawDB.Exec(legacyDDL); err != nil {
		_ = rawDB.Close()
		t.Fatalf("seed legacy db: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	// Open with NewStore; idempotent ALTER TABLE migrations should upgrade vault_items seamlessly.
	store, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore on legacy db: %v", err)
	}
	defer store.Close()

	// Verify legacy row is still readable.
	legacyRec, ok, err := store.GetVaultRecord("vlt_legacy_1", false)
	if err != nil || !ok || legacyRec.Title != "Legacy Login" {
		t.Fatalf("expected legacy record intact, got ok=%v err=%v rec=%+v", ok, err, legacyRec)
	}

	// Verify all 15 new columns exist.
	wantCols := []string{
		"passkey_rp_id", "passkey_rp_name", "passkey_credential_id", "passkey_user_handle",
		"passkey_user_display_name", "passkey_algorithm", "passkey_sign_count",
		"passkey_transports_json", "passkey_backup_eligible", "passkey_backup_state",
		"otp_type", "otp_counter", "has_recovery_codes", "external_source",
		"custom_field_keys_json",
	}
	rows, err := store.DB().Query(`PRAGMA table_info(vault_items)`)
	if err != nil {
		t.Fatalf("pragma table_info: %v", err)
	}
	colSet := make(map[string]bool)
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctyp string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			t.Fatalf("scan table_info: %v", err)
		}
		colSet[name] = true
	}
	_ = rows.Close()
	for _, c := range wantCols {
		if !colSet[c] {
			t.Fatalf("missing migrated column %q in vault_items", c)
		}
	}

	// Round-trip a Passkey + HOTP/RecoveryCodes/ExternalSource record.
	pkRec := vault.StoredRecord{
		ID:                     "vlt_passkey_rt",
		Kind:                   vault.KindPasskey,
		Title:                  "GitHub Passkey",
		URL:                    "https://github.com",
		Hosts:                  []string{"github.com"},
		Username:               "alice",
		AutoApprove:            true,
		HasTOTP:                true,
		PasskeyRPID:            "github.com",
		PasskeyRPName:          "GitHub",
		PasskeyCredentialID:    "cred_abc123",
		PasskeyUserHandle:      "uh_xyz789",
		PasskeyUserDisplayName: "Alice",
		PasskeyAlgorithm:       vault.COSEAlgES256,
		PasskeySignCount:       7,
		PasskeyTransports:      []string{"internal", "hybrid"},
		PasskeyBackupEligible:  true,
		PasskeyBackupState:     true,
		OTPType:                vault.OTPTypeHOTP,
		OTPCounter:             42,
		HasRecoveryCodes:       true,
		ExternalSource:         "cxf",
		KeyID:                  "vk_1",
		SaltHex:                "11",
		NonceHex:               "22",
		CiphertextB64:          "33",
		CreatedAt:              "2026-12-17T00:00:00.000000000Z",
		UpdatedAt:              "2026-12-17T00:00:00.000000000Z",
	}
	if err := store.UpsertVaultRecord(pkRec); err != nil {
		t.Fatalf("UpsertVaultRecord: %v", err)
	}
	got, ok, err := store.GetVaultRecord("vlt_passkey_rt", false)
	if err != nil || !ok {
		t.Fatalf("GetVaultRecord: ok=%v err=%v", ok, err)
	}
	if got.PasskeyRPID != "github.com" ||
		got.PasskeyRPName != "GitHub" ||
		got.PasskeyCredentialID != "cred_abc123" ||
		got.PasskeyUserHandle != "uh_xyz789" ||
		got.PasskeyUserDisplayName != "Alice" ||
		got.PasskeyAlgorithm != vault.COSEAlgES256 ||
		got.PasskeySignCount != 7 ||
		len(got.PasskeyTransports) != 2 ||
		!got.PasskeyBackupEligible ||
		!got.PasskeyBackupState ||
		got.OTPType != vault.OTPTypeHOTP ||
		got.OTPCounter != 42 ||
		!got.HasRecoveryCodes ||
		got.ExternalSource != "cxf" {
		t.Fatalf("round-trip mismatch: got=%+v", got)
	}

	// Round-trip a Personal Info record with CustomFieldKeys.
	piRec := vault.StoredRecord{
		ID:              "vlt_personal_rt",
		Kind:            vault.KindPersonalInfo,
		Title:           "Passport Info",
		Subtitle:        "Birth Date, Full Name, Passport No",
		CustomFieldKeys: []string{"Birth Date", "Full Name", "Passport No"},
		AutoApprove:     true,
		KeyID:           "vk_1",
		SaltHex:         "44",
		NonceHex:        "55",
		CiphertextB64:   "66",
		CreatedAt:       "2026-12-24T00:00:00.000000000Z",
		UpdatedAt:       "2026-12-24T00:00:00.000000000Z",
	}
	if err := store.UpsertVaultRecord(piRec); err != nil {
		t.Fatalf("UpsertVaultRecord personal_info: %v", err)
	}
	gotPI, ok, err := store.GetVaultRecord("vlt_personal_rt", false)
	if err != nil || !ok {
		t.Fatalf("GetVaultRecord personal_info: ok=%v err=%v", ok, err)
	}
	if gotPI.Kind != vault.KindPersonalInfo || len(gotPI.CustomFieldKeys) != 3 || gotPI.CustomFieldKeys[0] != "Birth Date" || gotPI.CustomFieldKeys[2] != "Passport No" {
		t.Fatalf("personal_info round-trip mismatch: got=%+v", gotPI)
	}

	// Round-trip a Payment Card record with BillingAddressID (needed for intra-vault merge migration).
	cardRec := vault.StoredRecord{
		ID:               "vlt_card_rt",
		Kind:             vault.KindPaymentCard,
		Title:            "Corp Visa",
		CardBrand:        "visa",
		CardLast4:        "4242",
		CardExpMonth:     12,
		CardExpYear:      2029,
		CardNickname:     "Corp",
		BillingAddressID: "vlt_addr_1",
		HasCVV:           true,
		KeyID:            "vk_1",
		SaltHex:          "77",
		NonceHex:         "88",
		CiphertextB64:    "99",
		CreatedAt:        "2026-12-29T00:00:00.000000000Z",
		UpdatedAt:        "2026-12-29T00:00:00.000000000Z",
	}
	if err := store.UpsertVaultRecord(cardRec); err != nil {
		t.Fatalf("UpsertVaultRecord payment_card: %v", err)
	}
	gotCard, ok, err := store.GetVaultRecord("vlt_card_rt", false)
	if err != nil || !ok {
		t.Fatalf("GetVaultRecord payment_card: ok=%v err=%v", ok, err)
	}
	if gotCard.BillingAddressID != "vlt_addr_1" || gotCard.CardLast4 != "4242" || !gotCard.HasCVV {
		t.Fatalf("payment_card round-trip mismatch: got=%+v", gotCard)
	}
}

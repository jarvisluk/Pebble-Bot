package hub

import (
	"bot-hub/internal/vault"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func encryptTestBrowserBlob(t *testing.T, aesKey, plain []byte) []byte {
	t.Helper()
	pad := aes.BlockSize - (len(plain) % aes.BlockSize)
	padded := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	blk, err := aes.NewCipher(aesKey)
	if err != nil {
		t.Fatalf("aes cipher: %v", err)
	}
	iv := bytes.Repeat([]byte{' '}, aes.BlockSize)
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(blk, iv).CryptBlocks(out, padded)
	return append([]byte("v10"), out...)
}

func TestVaultBrowserSQLiteReaderAndImportEndToEnd(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	userDataDir := filepath.Join(tmp, "Chrome")
	defaultDir := filepath.Join(userDataDir, "Default")
	if err := os.MkdirAll(defaultDir, 0o700); err != nil {
		t.Fatalf("mkdir Default: %v", err)
	}
	dbPath := filepath.Join(defaultDir, "Login Data")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath))
	if err != nil {
		t.Fatalf("open synthetic sqlite: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE meta (key LONGVARCHAR NOT NULL UNIQUE PRIMARY KEY, value LONGVARCHAR);
		INSERT INTO meta (key, value) VALUES ('version', '24');
		CREATE TABLE logins (
			origin_url VARCHAR NOT NULL,
			action_url VARCHAR,
			username_value VARCHAR,
			password_value BLOB,
			date_created INTEGER NOT NULL,
			date_password_modified INTEGER NOT NULL,
			blacklisted_by_user INTEGER NOT NULL
		);
	`)
	if err != nil {
		t.Fatalf("create synthetic tables: %v", err)
	}

	rawKey := []byte("synthetic-keychain-secret-2026")
	aesKey := vault.DeriveChromiumAESKeyDarwin(rawKey)
	defer vault.ZeroBytes(aesKey)

	ghHash := sha256.Sum256([]byte("github.com"))
	ghBlob := encryptTestBrowserBlob(t, aesKey, append(ghHash[:], []byte("synthetic_gh_pw_42")...))
	blkBlob := encryptTestBrowserBlob(t, aesKey, []byte("should_be_ignored"))

	if _, err := db.Exec(
		`INSERT INTO logins (origin_url, action_url, username_value, password_value, date_created, date_password_modified, blacklisted_by_user) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"https://github.com/login", "https://github.com/session", "alice", ghBlob, 13350000000000000, 13360000000000000, 0,
	); err != nil {
		t.Fatalf("insert login row: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO logins (origin_url, action_url, username_value, password_value, date_created, date_password_modified, blacklisted_by_user) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"https://blocked.example.com", "", "bob", blkBlob, 13350000000000000, 0, 1,
	); err != nil {
		t.Fatalf("insert blacklisted row: %v", err)
	}
	_ = db.Close()

	ver, rows, err := ReadChromiumLoginDataSQLite(dbPath)
	if err != nil {
		t.Fatalf("ReadChromiumLoginDataSQLite: %v", err)
	}
	if ver != 24 {
		t.Fatalf("expected dbVersion 24, got %d", ver)
	}
	if len(rows) != 1 || rows[0].Username != "alice" {
		t.Fatalf("expected 1 non-blacklisted row for alice, got %+v", rows)
	}

	// End-to-end Hub.ImportVaultFromBrowser with synthetic profile and key.
	h, _, _ := newVaultProposalTestHub(t)

	autoApproveFalse := false
	preview, err := h.ImportVaultFromBrowser(vault.BrowserImportRequest{
		Browser:     vault.BrowserChrome,
		ProfileID:   "Default",
		OnConflict:  vault.ConflictMerge,
		AutoApprove: &autoApproveFalse,
		DryRun:      true,
		UserDataDir: userDataDir,
		RawKey:      rawKey,
		OSOverride:  "darwin",
	})
	if err != nil {
		t.Fatalf("preview browser import: %v", err)
	}
	if preview.Total != 1 || preview.Added != 1 || preview.DecryptedRows != 1 {
		t.Fatalf("unexpected browser preview result: %+v", preview)
	}

	applied, err := h.ImportVaultFromBrowser(vault.BrowserImportRequest{
		Browser:     vault.BrowserChrome,
		ProfileID:   "Default",
		OnConflict:  vault.ConflictMerge,
		AutoApprove: &autoApproveFalse,
		DryRun:      false,
		UserDataDir: userDataDir,
		RawKey:      rawKey,
		OSOverride:  "darwin",
	})
	if err != nil {
		t.Fatalf("apply browser import: %v", err)
	}
	if applied.Added != 1 {
		t.Fatalf("expected 1 added, got %+v", applied)
	}

	svc, err := h.EnsureVault()
	if err != nil {
		t.Fatalf("EnsureVault: %v", err)
	}
	items, err := svc.ListItems(vault.KindWebsiteLogin, "github", "")
	if err != nil || len(items) != 1 {
		t.Fatalf("expected 1 imported github login, got %+v err=%v", items, err)
	}
	rev, err := svc.RevealItem(items[0].ID)
	if err != nil {
		t.Fatalf("reveal imported item: %v", err)
	}
	if rev.Secret.Password != "synthetic_gh_pw_42" || rev.Item.AutoApprove {
		t.Fatalf("unexpected revealed item: pw=%q autoApprove=%v", rev.Secret.Password, rev.Item.AutoApprove)
	}
}

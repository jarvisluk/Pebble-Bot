package hub

import (
	"bot-hub/internal/vault"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

func copyFilePrivate(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

// scrubAndRemoveFile overwrites a temporary database copy with zero bytes before unlinking.
func scrubAndRemoveFile(path string) {
	st, err := os.Stat(path)
	if err == nil && !st.IsDir() && st.Size() > 0 {
		if f, oErr := os.OpenFile(path, os.O_WRONLY, 0o600); oErr == nil {
			zeros := make([]byte, 32*1024)
			remaining := st.Size()
			for remaining > 0 {
				n := int64(len(zeros))
				if remaining < n {
					n = remaining
				}
				if _, wErr := f.Write(zeros[:n]); wErr != nil {
					break
				}
				remaining -= n
			}
			_ = f.Close()
		}
	}
	_ = os.Remove(path)
}

// ReadChromiumLoginDataSQLite safely copies a Chromium `Login Data` SQLite DB (and WAL/SHM
// sidecars if present) into a private 0700 temp directory, queries non-blacklisted login rows
// in read-only mode, and immediately scrubs and removes all temp copies on exit.
func ReadChromiumLoginDataSQLite(loginDataPath string) (int, []vault.BrowserLoginRow, error) {
	tmpDir, err := os.MkdirTemp("", "pebble-browser-import-*")
	if err != nil {
		return 0, nil, fmt.Errorf("create temp dir: %w", err)
	}
	_ = os.Chmod(tmpDir, 0o700)
	tmpDB := filepath.Join(tmpDir, "login_data.sqlite")
	defer func() {
		scrubAndRemoveFile(tmpDB)
		scrubAndRemoveFile(tmpDB + "-wal")
		scrubAndRemoveFile(tmpDB + "-shm")
		_ = os.RemoveAll(tmpDir)
	}()

	if err := copyFilePrivate(loginDataPath, tmpDB); err != nil {
		return 0, nil, fmt.Errorf("copy login database: %w", err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		sidecar := loginDataPath + suffix
		if st, sErr := os.Stat(sidecar); sErr == nil && !st.IsDir() {
			_ = copyFilePrivate(sidecar, tmpDB+suffix)
		}
	}

	dsn := "file:" + filepath.ToSlash(tmpDB) + "?mode=ro&_pragma=busy_timeout(2000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return 0, nil, fmt.Errorf("open login database: %w", err)
	}
	defer db.Close()

	dbVersion := 0
	var verStr string
	if qErr := db.QueryRow(`SELECT value FROM meta WHERE key = 'version'`).Scan(&verStr); qErr == nil {
		if parsed, pErr := strconv.Atoi(strings.TrimSpace(verStr)); pErr == nil && parsed > 0 {
			dbVersion = parsed
		}
	}

	qRows, err := db.Query(`SELECT origin_url, action_url, username_value, password_value, date_created, date_password_modified FROM logins WHERE blacklisted_by_user = 0`)
	if err != nil {
		// Older Chromium schemas may not have date_password_modified; fall back cleanly.
		qRows, err = db.Query(`SELECT origin_url, action_url, username_value, password_value, date_created, 0 FROM logins WHERE blacklisted_by_user = 0`)
		if err != nil {
			return 0, nil, fmt.Errorf("query browser logins: %w", err)
		}
	}
	defer qRows.Close()

	var rows []vault.BrowserLoginRow
	for qRows.Next() {
		var (
			originURL    sql.NullString
			actionURL    sql.NullString
			username     sql.NullString
			passwordBlob []byte
			dateCreated  sql.NullInt64
			dateModified sql.NullInt64
		)
		if scanErr := qRows.Scan(&originURL, &actionURL, &username, &passwordBlob, &dateCreated, &dateModified); scanErr != nil {
			continue
		}
		blobCopy := make([]byte, len(passwordBlob))
		copy(blobCopy, passwordBlob)
		rows = append(rows, vault.BrowserLoginRow{
			OriginURL:    originURL.String,
			ActionURL:    actionURL.String,
			Username:     username.String,
			PasswordBlob: blobCopy,
			DateCreated:  dateCreated.Int64,
			DateModified: dateModified.Int64,
		})
	}
	if err := qRows.Err(); err != nil {
		for i := range rows {
			vault.ZeroBytes(rows[i].PasswordBlob)
		}
		return 0, nil, fmt.Errorf("iterate browser logins: %w", err)
	}
	return dbVersion, rows, nil
}

// DetectLocalVaultBrowsers reports installed local Chrome/Edge profiles on this desktop host.
func (h *Hub) DetectLocalVaultBrowsers() vault.LocalBrowsersStatus {
	if h != nil {
		h.vaultMu.Lock()
		fn := h.browserDetector
		h.vaultMu.Unlock()
		if fn != nil {
			return fn()
		}
	}
	return vault.DiscoverLocalBrowsers()
}

// SetVaultBrowserDetector overrides local browser discovery (used in tests with synthetic profiles).
func (h *Hub) SetVaultBrowserDetector(fn func() vault.LocalBrowsersStatus) {
	if h == nil {
		return
	}
	h.vaultMu.Lock()
	h.browserDetector = fn
	h.vaultMu.Unlock()
}

// ImportVaultFromBrowser reads and deduplicates Chrome/Edge logins into Pebble Vault.
func (h *Hub) ImportVaultFromBrowser(req vault.BrowserImportRequest) (vault.BrowserImportResult, error) {
	svc, err := h.EnsureVault()
	if err != nil {
		return vault.BrowserImportResult{}, err
	}
	return svc.ImportFromBrowser(req, ReadChromiumLoginDataSQLite)
}

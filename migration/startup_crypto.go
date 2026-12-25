package migration

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"telecloud/utils"
)

type keyLoader func() ([]byte, error)

// PrepareStartupEncryption runs before InitDB or any key-producing operation.
// The supported migration target is SQLite. Other drivers retain their existing
// startup behavior (but the key loader never replaces invalid existing keys).
func PrepareStartupEncryption(ctx context.Context, driver, path string) error {
	return prepareStartupEncryption(ctx, driver, path, utils.LoadExistingMasterKey, utils.LoadMasterKey)
}
func prepareStartupEncryption(ctx context.Context, driver, path string, existing, fresh keyLoader) error {
	driver = strings.ToLower(strings.TrimSpace(driver))
	if driver != "" && driver != "sqlite" {
		_, err := fresh()
		return err
	}
	// Use the same ordinary filename as InitDB; refuse URI ambiguity or
	// in-memory DBs at this safety boundary.
	if path == "" || strings.HasPrefix(strings.ToLower(path), "file:") || strings.Contains(path, "?") || path == ":memory:" {
		return errors.New("unsupported SQLite database path for startup safety check")
	}
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		if err = noSidecars(path); err != nil {
			return errors.New("SQLite database missing but existing sidecar requires review")
		}
		_, err = fresh()
		return err
	}
	if err != nil || !fi.Mode().IsRegular() {
		return errors.New("existing SQLite database is invalid or inaccessible")
	}
	// A non-new database must use the original key (no auto-generation).
	key, err := existing()
	if err != nil {
		return err
	}
	// Read-only mode, unlike immutable, sees legitimate WAL commits. Do not
	// change journal mode or use the write handle. SQLite may use WAL locks.
	db, err := sql.Open("sqlite", dbURL(path, "mode=ro&_pragma=query_only(ON)&_pragma=busy_timeout(5000)"))
	if err != nil {
		return errors.New("existing database crypto preflight cannot open read-only")
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return errors.New("existing database crypto preflight cannot read")
	}
	defer tx.Rollback()
	if err = verifyStartupCrypto(ctx, tx, key); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return errors.New("existing database crypto preflight read failed")
	}
	return nil
}
func verifyStartupCrypto(ctx context.Context, db queryer, key []byte) error {
	has := func(table string) (bool, error) {
		n, e := count(ctx, db, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", table)
		return n == 1, e
	}
	markerExists, err := has("schema_version")
	if err != nil {
		return errors.New("existing encryption schema unreadable")
	}
	var version int
	if markerExists {
		err = db.QueryRowContext(ctx, "SELECT version FROM schema_version WHERE id='encryption'").Scan(&version)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return errors.New("existing encryption marker unreadable")
		}
	}
	if version == 1 {
		report, ok := checkCrypto(ctx, db, key)
		if ok {
			return nil
		}
		// A freshly initialized / not-yet-configured installation may have
		// no settings or Telegram sessions; never ignore bad ciphertext.
		if (report.Stage == "no_tg_sessions" || report.Stage == "encrypted_settings_missing") &&
			report.SessionsChecked == report.SessionsAuthenticated &&
			report.SettingsChecked == report.SettingsAuthenticated {
			if report.SessionsChecked+report.SettingsChecked > 0 {
				return nil
			}
			// With no authentication witness, allow only an empty, unfinished
			// install, not an established account or stored/shared file.
			for _, q := range []string{
				"SELECT count(*) FROM settings WHERE key IN ('admin_username','admin_password_hash') AND value<>''",
				"SELECT count(*) FROM files",
				"SELECT count(*) FROM child_accounts",
				"SELECT count(*) FROM passkeys",
				"SELECT count(*) FROM sessions",
			} {
				n, e := count(ctx, db, q)
				if e != nil || n != 0 {
					return errors.New("existing installation has no cryptographic authentication witness")
				}
			}
			return nil
		}
		return errors.New("existing encryption cannot authenticate with the configured master key")
	}
	if version != 0 {
		return errors.New("existing encryption schema version requires review")
	}
	// A missing or zero marker is ambiguous if any security-bearing records
	// already exist. Do not let legacy re-encryption wrap unknown ciphertext.
	for _, s := range []struct{ table, q string }{
		{"settings", "SELECT count(*) FROM settings WHERE value<>''"},
		{"tg_sessions", "SELECT count(*) FROM tg_sessions"},
		{"files", "SELECT count(*) FROM files"},
		{"child_accounts", "SELECT count(*) FROM child_accounts"},
		{"passkeys", "SELECT count(*) FROM passkeys"},
		{"sessions", "SELECT count(*) FROM sessions"},
	} {
		exists, e := has(s.table)
		if e != nil {
			return errors.New("existing encryption schema unreadable")
		}
		if exists {
			n, e := count(ctx, db, s.q)
			if e != nil || n != 0 {
				return errors.New("existing unversioned security data requires offline review")
			}
		}
	}
	return nil
}

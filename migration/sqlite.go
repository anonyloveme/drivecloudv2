// Package migration implements additive, versioned SQLite schema steps only.
// It never creates Telegram clients, changes original row values, or repairs conflicts.
package migration

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
)

const Version = 1
const Name = "drivecloud-v2-additive-baseline"
const ledger = "drive_schema_migrations"

// Frozen schema; do NOT edit a released step. Introduce a new version on future builds.
const extraDDL = `
CREATE TABLE IF NOT EXISTS drive_activity (
 account_scope VARCHAR(191) NOT NULL, occurred_unix BIGINT NOT NULL, event_id VARCHAR(36) NOT NULL,
 action VARCHAR(32) NOT NULL, file_id BIGINT NOT NULL DEFAULT 0, filename TEXT NOT NULL,
 parent_path TEXT NOT NULL, size_bytes BIGINT NOT NULL DEFAULT 0, PRIMARY KEY (account_scope,occurred_unix,event_id)
);
CREATE TABLE IF NOT EXISTS drive_storage_history (
 account_scope VARCHAR(191) NOT NULL, day_utc VARCHAR(10) NOT NULL, observed_unix BIGINT NOT NULL,
 active_bytes BIGINT NOT NULL, trashed_bytes BIGINT NOT NULL, file_count BIGINT NOT NULL,
 PRIMARY KEY (account_scope, day_utc)
);
CREATE TABLE IF NOT EXISTS upload_cleanup_queue (
 job_id VARCHAR(36) NOT NULL, storage_scope VARCHAR(64) NOT NULL, message_id BIGINT NOT NULL,
 created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (job_id, message_id)
);
CREATE TABLE IF NOT EXISTS file_requests (
 token VARCHAR(64) PRIMARY KEY, folder_id BIGINT NOT NULL, owner VARCHAR(191) NOT NULL,
 folder_path TEXT NOT NULL, password_hash VARCHAR(100) NOT NULL, expires_unix BIGINT NOT NULL,
 used_bytes BIGINT NOT NULL DEFAULT 0, max_bytes BIGINT NOT NULL, max_file_bytes BIGINT NOT NULL, revoked INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS file_request_attempts (
 token VARCHAR(64) PRIMARY KEY, attempts BIGINT NOT NULL DEFAULT 0
);
`

type addColumn struct{ Table, Name, Definition string }

var additions = []addColumn{
	{"sessions", "username", "TEXT DEFAULT ''"}, {"sessions", "expires_at", "DATETIME"},
	{"child_accounts", "api_key", "TEXT"}, {"child_accounts", "webdav_enabled", "INTEGER DEFAULT 1"},
	{"child_accounts", "api_enabled", "INTEGER DEFAULT 1"}, {"child_accounts", "force_password_change", "INTEGER DEFAULT 0"},
	{"child_accounts", "s3_access_key", "TEXT"}, {"child_accounts", "s3_secret_key", "TEXT"}, {"child_accounts", "s3_enabled", "INTEGER DEFAULT 1"},
	{"passkeys", "backup_eligible", "BOOLEAN DEFAULT 0"}, {"passkeys", "backup_state", "BOOLEAN DEFAULT 0"}, {"passkeys", "name", "TEXT"},
	{"files", "owner", "TEXT DEFAULT ''"}, {"files", "deleted_at", "DATETIME"}, {"files", "share_password", "TEXT"},
	{"files", "share_views", "INTEGER DEFAULT 0"}, {"files", "share_downloads", "INTEGER DEFAULT 0"}, {"files", "share_expires_at", "DATETIME"},
	{"files", "status", "TEXT"}, {"upload_tasks", "overwrite", "BOOLEAN DEFAULT 0"},
}

const extraIndexes = `
CREATE UNIQUE INDEX IF NOT EXISTS idx_child_accounts_api_key ON child_accounts(api_key);
CREATE UNIQUE INDEX IF NOT EXISTS idx_child_accounts_s3_key ON child_accounts(s3_access_key);
CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_active_files ON files(path, filename, owner) WHERE deleted_at IS NULL;
`

func statements(raw string) []string {
	var out []string
	for _, x := range strings.Split(raw, ";") {
		if s := strings.TrimSpace(x); s != "" {
			out = append(out, s)
		}
	}
	return out
}
func Digest() string {
	h := sha256.New()
	fmt.Fprintln(h, Version, Name)
	for _, s := range statements(frozenBase + extraDDL + extraIndexes) {
		fmt.Fprintln(h, s)
	}
	for _, c := range additions {
		fmt.Fprintln(h, c.Table, c.Name, c.Definition)
	}
	fmt.Fprintln(h, quarantineDDL)
	for _, t := range quarantineTriggers {
		fmt.Fprintln(h, t)
	}
	return hex.EncodeToString(h.Sum(nil))
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func validIdent(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for i, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}
func ident(s string) string {
	if !validIdent(s) {
		panic("invalid bounded schema identifier")
	}
	return `"` + s + `"`
}

type Column struct {
	Name, Type          string
	NotNull, PK, Hidden int
	Default             sql.NullString
}

func columns(ctx context.Context, q queryer, t string) ([]Column, error) {
	if !validIdent(t) {
		return nil, errors.New("unsupported_table_identifier")
	}
	rows, e := q.QueryContext(ctx, "PRAGMA table_xinfo("+ident(t)+")")
	if e != nil {
		return nil, errors.New("column_metadata_unreadable")
	}
	defer rows.Close()
	var out []Column
	for rows.Next() {
		var c Column
		var cid int
		if rows.Scan(&cid, &c.Name, &c.Type, &c.NotNull, &c.Default, &c.PK, &c.Hidden) != nil || !validIdent(c.Name) || c.Hidden != 0 {
			return nil, errors.New("unsupported_column_metadata")
		}
		out = append(out, c)
	}
	if rows.Err() != nil {
		return nil, errors.New("column_metadata_unreadable")
	}
	return out, nil
}
func count(ctx context.Context, q queryer, s string, args ...any) (int64, error) {
	var n int64
	if q.QueryRowContext(ctx, s, args...).Scan(&n) != nil {
		return 0, errors.New("scalar_query_failed")
	}
	return n, nil
}

// Never repair by deleting, relabeling an owner, or overwriting a pre-existing value.
func validateShape(ctx context.Context, q queryer) error {
	for _, c := range additions {
		cs, e := columns(ctx, q, c.Table)
		if e != nil {
			return e
		}
		ok := false
		for _, x := range cs {
			if x.Name == c.Name {
				ok = true
			}
		}
		if !ok {
			return errors.New("missing_migrated_column")
		}
	}
	for _, table := range []string{"files", "settings", "sessions", "share_sessions", "tg_sessions", "child_accounts", "passkeys", "file_parts", "upload_tasks", "upload_chunks", "user_settings", "audit_log", "drive_activity", "drive_storage_history", "upload_cleanup_queue", "file_requests", "file_request_attempts", "drive_migration_quarantine"} {
		n, e := count(ctx, q, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", table)
		if e != nil || n != 1 {
			return errors.New("missing_migrated_table")
		}
	}
	// Preserve V1's partial unique index even if its column order differs.
	rows, e := q.QueryContext(ctx, "PRAGMA index_list(files)")
	if e != nil {
		return errors.New("active_index_unreadable")
	}
	found := false
	for rows.Next() {
		var seq, unique, partial int
		var name, origin string
		if rows.Scan(&seq, &name, &unique, &origin, &partial) != nil {
			rows.Close()
			return errors.New("active_index_unreadable")
		}
		if name == "idx_active_files" && unique == 1 && partial == 1 {
			found = true
		}
	}
	if rows.Err() != nil {
		rows.Close()
		return errors.New("active_index_unreadable")
	}
	rows.Close()
	if !found {
		return errors.New("active_index_missing_or_not_partial_unique")
	}
	rows, e = q.QueryContext(ctx, "PRAGMA index_info(idx_active_files)")
	if e != nil {
		return errors.New("active_index_unreadable")
	}
	var names []string
	for rows.Next() {
		var a, b int
		var n string
		if rows.Scan(&a, &b, &n) != nil {
			rows.Close()
			return errors.New("active_index_unreadable")
		}
		names = append(names, n)
	}
	if rows.Err() != nil {
		rows.Close()
		return errors.New("active_index_unreadable")
	}
	rows.Close()
	sort.Strings(names)
	if strings.Join(names, ",") != "filename,owner,path" {
		return errors.New("active_index_wrong_columns")
	}
	var sqlText string
	if q.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type='index' AND name='idx_active_files'").Scan(&sqlText) != nil {
		return errors.New("active_index_unreadable")
	}
	s := strings.ToLower(strings.Join(strings.Fields(sqlText), " "))
	i := strings.LastIndex(s, " where ")
	if i < 0 {
		return errors.New("active_index_wrong_predicate")
	}
	pred := strings.TrimSpace(s[i+7:])
	pred = strings.Trim(pred, "() ")
	pred = strings.ReplaceAll(pred, `"`, "")
	pred = strings.Trim(pred, "() ")
	if strings.Join(strings.Fields(pred), " ") != "deleted_at is null" {
		return errors.New("active_index_wrong_predicate")
	}
	return nil
}

// ApplySQLite is a database-only transaction. Call on a candidate copy during
// cutover. Passing a live writable production connection is not a backup.
func ApplySQLite(ctx context.Context, db *sql.DB) error { return applySQLite(ctx, db, false) }

// ApplyClone is explicitly for a proven offline V1 clone, not a running app.
func ApplyClone(ctx context.Context, db *sql.DB) error { return applySQLite(ctx, db, true) }
func applySQLite(ctx context.Context, db *sql.DB, legacy bool) error {
	if db == nil {
		return errors.New("missing_database")
	}
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return errors.New("begin_migration_failed")
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS drive_schema_migrations(version INTEGER PRIMARY KEY,name TEXT NOT NULL,checksum TEXT NOT NULL,applied_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP)`); e != nil {
		return errors.New("migration_ledger_failed")
	}
	n, e := count(ctx, tx, "SELECT count(*) FROM drive_schema_migrations")
	if e != nil {
		return e
	}
	if n != 0 {
		if legacy {
			return errors.New("offline_clone_already_versioned")
		}
		if n != 1 {
			return errors.New("unsupported_schema_version")
		}
		var name, checksum string
		if tx.QueryRowContext(ctx, "SELECT name,checksum FROM drive_schema_migrations WHERE version=?", Version).Scan(&name, &checksum) != nil || name != Name || checksum != Digest() {
			return errors.New("schema_ledger_checksum_mismatch")
		}
		if e = validateShape(ctx, tx); e != nil {
			return e
		}
		if e = verifyQuarantine(ctx, tx); e != nil {
			return e
		}
		if e = tx.Commit(); e != nil {
			return errors.New("migration_commit_failed")
		}
		return nil
	}
	// Snapshot all pre-existing table rows/columns at one transactional point.
	before, e := Capture(ctx, tx)
	if e != nil {
		return e
	}
	// New tables first, because older databases may lack columns needed by indexes.
	for _, s := range statements(frozenBase + extraDDL) {
		if strings.HasPrefix(strings.ToUpper(s), "CREATE TABLE ") {
			if _, e = tx.ExecContext(ctx, s); e != nil {
				return errors.New("create_schema_failed")
			}
		}
	}
	for _, c := range additions {
		cs, e := columns(ctx, tx, c.Table)
		if e != nil {
			return e
		}
		found := false
		for _, x := range cs {
			if x.Name == c.Name {
				found = true
				break
			}
		}
		if !found {
			if _, e = tx.ExecContext(ctx, "ALTER TABLE "+ident(c.Table)+" ADD COLUMN "+ident(c.Name)+" "+c.Definition); e != nil {
				return errors.New("add_column_failed")
			}
		}
	}
	// Unknown owner, active duplicates, invalid references are blocked, never deduplicated.
	for _, q := range []string{
		"SELECT count(*) FROM files WHERE owner IS NULL OR owner=''",
		"SELECT count(*) FROM (SELECT 1 FROM files WHERE deleted_at IS NULL GROUP BY owner,path,filename HAVING count(*)>1)",
		"SELECT count(*) FROM file_parts p LEFT JOIN files f ON f.id=p.file_id WHERE f.id IS NULL",
	} {
		n, e := count(ctx, tx, q)
		if e != nil {
			return e
		}
		if n != 0 {
			return errors.New("existing_metadata_conflict_requires_review")
		}
	}
	for _, s := range statements(frozenBase + extraIndexes) {
		u := strings.ToUpper(s)
		if strings.HasPrefix(u, "CREATE INDEX ") || strings.HasPrefix(u, "CREATE UNIQUE INDEX ") {
			if _, e = tx.ExecContext(ctx, s); e != nil {
				return errors.New("create_index_failed")
			}
		}
	}
	if e = addQuarantine(ctx, tx, legacy); e != nil {
		return e
	}
	if e = validateShape(ctx, tx); e != nil {
		return e
	}
	after, e := Compare(ctx, tx, before)
	if e != nil {
		return e
	}
	if !after.Equal {
		return errors.New("original_rows_or_schema_changed")
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO drive_schema_migrations(version,name,checksum) VALUES(?,?,?)", Version, Name, Digest()); e != nil {
		return errors.New("record_migration_failed")
	}
	if e = tx.Commit(); e != nil {
		return errors.New("migration_commit_failed")
	}
	return nil
}

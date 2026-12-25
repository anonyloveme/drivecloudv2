package migration

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type Finding struct {
	Code  string `json:"code"`
	Count int64  `json:"count,omitempty"`
}
type Audit struct {
	Status                       string           `json:"status"`
	Counts                       map[string]int64 `json:"counts"`
	Blockers                     []Finding        `json:"blockers"`
	Preserved                    []Finding        `json:"preserved_baseline_anomalies"`
	KeyVerified                  bool             `json:"key_verified"`
	Crypto                       CryptoAudit      `json:"crypto"`
	OriginalTables, OriginalRows int
}

func audit() Audit {
	return Audit{Status: "ready_for_offline_rehearsal_only", Counts: map[string]int64{}, Blockers: []Finding{}, Preserved: []Finding{}}
}
func (r *Audit) block(code string, n int64) {
	r.Status = "blocked"
	r.Blockers = append(r.Blockers, Finding{code, n})
}
func (r *Audit) note(code string, n int64) {
	if n > 0 {
		r.Preserved = append(r.Preserved, Finding{code, n})
	}
}
func fileRegular(path string, max int64) (os.FileInfo, error) {
	fi, e := os.Lstat(path)
	if e != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 || (max > 0 && fi.Size() > max) {
		return nil, errors.New("invalid_offline_artifact")
	}
	abs, e := filepath.Abs(path)
	if e != nil {
		return nil, errors.New("invalid_offline_artifact")
	}
	resolved, e := filepath.EvalSymlinks(abs)
	if e != nil || !strings.EqualFold(resolved, abs) {
		return nil, errors.New("symlink_or_reparse_point_refused")
	}
	return fi, nil
}
func noSidecars(path string) error {
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(path + s); e == nil || !os.IsNotExist(e) {
			return errors.New("sqlite_sidecar_present")
		}
	}
	return nil
}
func dbURL(path, query string) string {
	a, _ := filepath.Abs(path)
	v := filepath.ToSlash(a)
	if !strings.HasPrefix(v, "/") {
		v = "/" + v
	}
	u := url.URL{Scheme: "file", Path: v, RawQuery: query}
	return u.String()
}
func OpenOffline(path string) (*sql.DB, error) {
	if _, e := fileRegular(path, 1<<30); e != nil {
		return nil, e
	}
	if e := noSidecars(path); e != nil {
		return nil, e
	}
	db, e := sql.Open("sqlite", dbURL(path, "mode=ro&immutable=1"))
	if e != nil {
		return nil, errors.New("open_offline_failed")
	}
	db.SetMaxOpenConns(1)
	if _, e = db.Exec("PRAGMA query_only=ON"); e != nil {
		db.Close()
		return nil, errors.New("open_offline_failed")
	}
	return db, nil
}
func keyFile(path string) ([]byte, []byte, error) {
	if _, e := fileRegular(path, 4096); e != nil {
		return nil, nil, e
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		return nil, nil, errors.New("key_unreadable")
	}
	s := strings.TrimSpace(string(raw))
	if b, e := hex.DecodeString(s); e == nil && len(b) == 32 {
		return raw, b, nil
	}
	for _, v := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, e := v.DecodeString(s); e == nil && len(b) == 32 {
			return raw, b, nil
		}
	}
	return nil, nil, errors.New("invalid_master_key_format")
}
func aead(k []byte) (cipher.AEAD, error) {
	b, e := aes.NewCipher(k)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCM(b)
}
func validCipher(g cipher.AEAD, b []byte) bool {
	if len(b) < g.NonceSize()+g.Overhead() {
		return false
	}
	p, e := g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], nil)
	for i := range p {
		p[i] = 0
	}
	return e == nil
}

// CryptoAudit contains aggregate authentication results only. It deliberately
// contains no key, ciphertext, setting names, session IDs or decrypted values.
type CryptoAudit struct {
	Stage                 string `json:"stage"`
	SessionsChecked       int    `json:"sessions_checked"`
	SessionsAuthenticated int    `json:"sessions_authenticated"`
	SettingsChecked       int    `json:"settings_checked"`
	SettingsAuthenticated int    `json:"settings_authenticated"`
}

func checkCrypto(ctx context.Context, q queryer, key []byte) (CryptoAudit, bool) {
	report := CryptoAudit{Stage: "invalid_key"}
	g, e := aead(key)
	if e != nil {
		return report, false
	}
	report.Stage = "encryption_version_requires_review"
	var version int
	if e = q.QueryRowContext(ctx, "SELECT version FROM schema_version WHERE id='encryption'").Scan(&version); e != nil || version != 1 {
		return report, false
	}
	report.Stage = "tg_sessions_unreadable"
	rows, e := q.QueryContext(ctx, "SELECT data FROM tg_sessions")
	if e != nil {
		return report, false
	}
	for rows.Next() {
		var b []byte
		if rows.Scan(&b) != nil {
			rows.Close()
			return report, false
		}
		report.SessionsChecked++
		if validCipher(g, b) {
			report.SessionsAuthenticated++
		}
	}
	if rows.Err() != nil {
		rows.Close()
		return report, false
	}
	rows.Close()
	report.Stage = "settings_unreadable"
	rows, e = q.QueryContext(ctx, `SELECT value FROM settings WHERE key IN ('api_id','api_hash','log_group_id','bot_tokens','gdrive_api_key','gdrive_oauth_client_secret','gdrive_oauth_access_token','gdrive_oauth_refresh_token','gdrive_oauth_token_expiry') AND value<>''`)
	if e != nil {
		return report, false
	}
	for rows.Next() {
		var s string
		if rows.Scan(&s) != nil {
			rows.Close()
			return report, false
		}
		report.SettingsChecked++
		if !strings.HasPrefix(s, "enc:v1:") {
			continue
		}
		// Both actual V1 and V2 utils.EncryptString/DecryptString use RawStdEncoding.
		// This is authenticated AES-GCM with nonce || ciphertext || tag, not a fallback.
		// Padded or unknown encodings are incompatible with the application and must block.
		b, e := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(s, "enc:v1:"))
		if e == nil && validCipher(g, b) {
			report.SettingsAuthenticated++
		}
	}
	if rows.Err() != nil {
		rows.Close()
		return report, false
	}
	rows.Close()
	switch {
	case report.SessionsChecked == 0:
		report.Stage = "no_tg_sessions"
	case report.SessionsAuthenticated != report.SessionsChecked:
		report.Stage = "encrypted_session_requires_review"
	case report.SettingsChecked == 0:
		report.Stage = "encrypted_settings_missing"
	case report.SettingsAuthenticated != report.SettingsChecked:
		report.Stage = "encrypted_setting_requires_review"
	default:
		report.Stage = "authenticated"
		return report, true
	}
	return report, false
}
func Inspect(ctx context.Context, db *sql.DB, key []byte) Audit {
	r := audit()
	var integrity string
	if db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity) != nil || integrity != "ok" {
		r.block("sqlite_integrity_failed", 0)
		return r
	}
	fk, e := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if e != nil {
		r.block("foreign_key_check_failed", 0)
		return r
	}
	var fkN int64
	for fk.Next() {
		fkN++
	}
	if fk.Err() != nil {
		r.block("foreign_key_check_failed", 0)
	}
	fk.Close()
	if fkN > 0 {
		r.block("foreign_key_violation", fkN)
	}
	required := []string{"files", "settings", "sessions", "share_sessions", "tg_sessions", "child_accounts", "passkeys", "file_parts", "upload_tasks", "upload_chunks", "user_settings", "audit_log", "schema_version"}
	for _, t := range required {
		n, e := count(ctx, db, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", t)
		if e != nil || n != 1 {
			r.block("required_table_missing", 0)
			return r
		}
		n, e = count(ctx, db, "SELECT count(*) FROM "+ident(t))
		if e != nil {
			r.block("table_read_failed", 0)
			return r
		}
		r.Counts[t] = n
	}
	for _, c := range []struct{ code, q string }{
		{"blank_owner", "SELECT count(*) FROM files WHERE owner IS NULL OR owner=''"},
		{"duplicate_active", "SELECT count(*) FROM (SELECT 1 FROM files WHERE deleted_at IS NULL GROUP BY owner,path,filename HAVING count(*)>1)"},
		{"orphan_part", "SELECT count(*) FROM file_parts p LEFT JOIN files f ON f.id=p.file_id WHERE f.id IS NULL"},
		{"bad_part_geometry", "SELECT count(*) FROM file_parts WHERE message_id<=0 OR part_index<0 OR size<0"},
		{"bad_part_sequence", "SELECT count(*) FROM (SELECT file_id FROM file_parts GROUP BY file_id HAVING min(part_index)<>0 OR max(part_index)<>count(*)-1 OR count(distinct part_index)<>count(*))"},
		{"multipart_size_mismatch", "SELECT count(*) FROM (SELECT f.id FROM files f JOIN file_parts p ON f.id=p.file_id GROUP BY f.id HAVING sum(p.size)<>f.size)"},
		{"unknown_file_owner", "SELECT count(*) FROM files f WHERE f.owner NOT IN (SELECT value FROM settings WHERE key='admin_username' UNION SELECT username FROM child_accounts)"},
		{"unknown_session_owner", "SELECT count(*) FROM sessions s WHERE s.username IS NULL OR s.username NOT IN (SELECT value FROM settings WHERE key='admin_username' UNION SELECT username FROM child_accounts)"},
		{"unknown_passkey_owner", "SELECT count(*) FROM passkeys p WHERE p.username NOT IN (SELECT value FROM settings WHERE key='admin_username' UNION SELECT username FROM child_accounts)"},
		{"active_upload_recent_or_unclocked", "SELECT count(*) FROM upload_tasks WHERE created_at IS NULL OR datetime(created_at) IS NULL OR datetime(created_at)>datetime('now','-24 hours')"},
		{"orphan_receipt", "SELECT count(*) FROM upload_chunks c LEFT JOIN upload_tasks t ON c.task_id=t.id WHERE t.id IS NULL"},
	} {
		n, e := count(ctx, db, c.q)
		if e != nil {
			r.block("integrity_query_unavailable", 0)
			return r
		}
		if n > 0 {
			r.block(c.code, n)
		}
	}
	for _, a := range []struct{ code, q string }{
		{"missing_message_reference_preserve", "SELECT count(*) FROM files WHERE is_folder=0 AND (message_id IS NULL OR message_id<=0)"},
		{"legacy_upload_tasks_quarantine", "SELECT count(*) FROM upload_tasks"},
		{"legacy_receipts_quarantine", "SELECT count(*) FROM upload_chunks"},
	} {
		n, e := count(ctx, db, a.q)
		if e != nil {
			r.block("anomaly_query_unavailable", 0)
			return r
		}
		r.note(a.code, n)
	}
	crypto, ok := checkCrypto(ctx, db, key)
	r.Crypto = crypto
	if !ok {
		r.block("key_or_encryption_requires_review", 0)
	} else {
		r.KeyVerified = true
	}
	s, e := Capture(ctx, db)
	if e != nil {
		r.block("raw_fingerprint_unavailable", 0)
	} else {
		r.OriginalTables = len(s.tables)
		r.OriginalRows = s.total
	}
	return r
}
func copyExact(src, dst string) error {
	if _, e := fileRegular(src, 1<<30); e != nil {
		return e
	}
	f, e := os.Open(src)
	if e != nil {
		return errors.New("read_source_failed")
	}
	defer f.Close()
	out, e := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return errors.New("staging_target_exists_or_unavailable")
	}
	_, e = io.Copy(out, f)
	if e == nil {
		e = out.Sync()
	}
	closeErr := out.Close()
	if e != nil || closeErr != nil {
		return errors.New("staging_copy_failed")
	}
	return nil
}

type Result struct {
	Audit         Audit                   `json:"audit"`
	GoogleGrant   *LegacyGoogleGrantAudit `json:"google_legacy_grant,omitempty"`
	Comparison    Comparison              `json:"comparison"`
	KeyBytesEqual bool                    `json:"key_bytes_equal"`
	Quarantined   int64                   `json:"quarantined_objects"`
	Status        string                  `json:"status"`
}

// Rehearse clones an already consistent OFFLINE backup to a NEW local directory.
// It won't overwrite input/output; no Docker, OS service, or remote calls.
// Caller must separately authorize capturing production data. No cutover here.
func Rehearse(ctx context.Context, source, keyPath, stage string) (Result, error) {
	return rehearse(ctx, source, keyPath, stage, false)
}

// Explicit operator proof/approval flag only. No live or startup API calls.
func RehearseWithVerifiedLegacyGoogleGrant(ctx context.Context, source, keyPath, stage string) (Result, error) {
	return rehearse(ctx, source, keyPath, stage, true)
}

func rehearse(ctx context.Context, source, keyPath, stage string, bindGoogle bool) (Result, error) {
	r := Result{Status: "blocked"}
	raw, key, e := keyFile(keyPath)
	if e != nil {
		return r, e
	}
	defer func() {
		for i := range raw {
			raw[i] = 0
		}
		for i := range key {
			key[i] = 0
		}
	}()
	src, e := OpenOffline(source)
	if e != nil {
		return r, e
	}
	defer src.Close()
	r.Audit = Inspect(ctx, src, key)
	if r.Audit.Status == "blocked" {
		return r, errors.New("preflight_blocked")
	}
	var google legacyGooglePlan
	if bindGoogle {
		google, e = inspectLegacyGoogle(ctx, src, key)
		r.GoogleGrant = &google.audit
		if e != nil || !google.canProceed() {
			return r, errors.New("google_legacy_grant_requires_review")
		}
	}
	before, e := Capture(ctx, src)
	if e != nil {
		return r, e
	}
	if e = os.Mkdir(stage, 0700); e != nil {
		return r, errors.New("staging_directory_must_be_new")
	}
	dbPath, keyDst := filepath.Join(stage, "database.db"), filepath.Join(stage, "master.key")
	if e = copyExact(source, dbPath); e != nil {
		return r, e
	}
	if e = copyExact(keyPath, keyDst); e != nil {
		return r, e
	}
	// Clone must start as exact same bytes before migration. Compare all original rows.
	candidate, e := OpenOffline(dbPath)
	if e != nil {
		return r, e
	}
	c, e := Compare(ctx, candidate, before)
	candidate.Close()
	if e != nil || !c.Equal {
		return r, errors.New("copied_metadata_different")
	}
	d, e := sql.Open("sqlite", dbURL(dbPath, "mode=rw&_pragma=foreign_keys(ON)&_pragma=journal_mode(DELETE)&_pragma=busy_timeout(5000)"))
	if e != nil {
		return r, errors.New("open_stage_failed")
	}
	d.SetMaxOpenConns(1)
	if e = ApplyClone(ctx, d); e != nil {
		d.Close()
		return r, e
	}
	if bindGoogle {
		google, e = bindLegacyGoogle(ctx, d, key, before, google)
		r.GoogleGrant = &google.audit
		if e != nil {
			d.Close()
			return r, e
		}
	}
	if e = d.Close(); e != nil {
		return r, errors.New("close_stage_failed")
	}
	out, e := OpenOffline(dbPath)
	if e != nil {
		return r, e
	}
	defer out.Close()
	if bindGoogle && google.audit.AddedSettings == 2 {
		r.Comparison, e = compareWithLegacyGoogle(ctx, out, before, &google)
	} else {
		r.Comparison, e = Compare(ctx, out, before)
	}
	if e != nil || !r.Comparison.Equal {
		return r, errors.New("original_rows_changed")
	}
	if r.GoogleGrant != nil {
		r.GoogleGrant.OriginalRowsEqual = true
	}
	var integrity string
	if out.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity) != nil || integrity != "ok" {
		return r, errors.New("stage_integrity_failed")
	}
	key2, e := os.ReadFile(keyDst)
	if e != nil {
		return r, errors.New("staged_key_unreadable")
	}
	r.KeyBytesEqual = bytes.Equal(raw, key2)
	for i := range key2 {
		key2[i] = 0
	}
	if !r.KeyBytesEqual {
		return r, errors.New("staged_key_different")
	}
	if r.Quarantined, e = count(ctx, out, "SELECT count(*) FROM drive_migration_quarantine"); e != nil {
		return r, e
	}
	r.Status = "offline_clone_verified_no_cutover"
	return r, nil
}
func InspectPath(ctx context.Context, db, keyPath string) (Audit, error) {
	r := audit()
	raw, key, e := keyFile(keyPath)
	if e != nil {
		return r, e
	}
	defer func() {
		for i := range raw {
			raw[i] = 0
		}
		for i := range key {
			key[i] = 0
		}
	}()
	x, e := OpenOffline(db)
	if e != nil {
		return r, e
	}
	defer x.Close()
	return Inspect(ctx, x, key), nil
}
func FixedError(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if len(s) > 100 {
		return "migration_failed"
	}
	for _, r := range s {
		if r == '_' || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			continue
		}
		return "migration_failed"
	}
	return s
}

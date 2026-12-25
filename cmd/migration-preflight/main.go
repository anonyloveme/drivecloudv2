// migration-preflight checks an offline SQLite BACKUP, never the live V1 DB.
// No production code, Telegram client, or network is imported.
package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type finding struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Count    int64  `json:"count,omitempty"`
}
type report struct {
	Status   string           `json:"status"`
	Counts   map[string]int64 `json:"counts"`
	Checks   map[string]bool  `json:"checks"`
	Findings []finding        `json:"findings"`
}

func newReport() *report { return &report{"pass", map[string]int64{}, map[string]bool{}, []finding{}} }
func (r *report) add(severity, code string, count int64) {
	r.Findings = append(r.Findings, finding{severity, code, count})
	if severity == "blocker" {
		r.Status = "blocked"
	} else if r.Status == "pass" {
		r.Status = "review"
	}
}
func scalar(db *sql.DB, q string, args ...any) (int64, error) {
	var n int64
	err := db.QueryRow(q, args...).Scan(&n)
	return n, err
}
func openSnapshot(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, errors.New("invalid_snapshot_path")
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("snapshot_not_regular_file")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(abs + suffix); err == nil || !os.IsNotExist(err) {
			return nil, errors.New("sqlite_sidecar_present_use_clean_offline_backup")
		}
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro&immutable=1"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, errors.New("snapshot_open_failed")
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA query_only=ON"); err != nil {
		db.Close()
		return nil, errors.New("snapshot_open_failed")
	}
	return db, nil
}
func columns(db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var def any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &def, &pk); err != nil {
			return nil, err
		}
		m[name] = true
	}
	return m, rows.Err()
}
func keyCipher(path string) (cipher.AEAD, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return nil, errors.New("invalid_master_key_file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("invalid_master_key_file")
	}
	s := strings.TrimSpace(string(raw))
	var key []byte
	if b, e := hex.DecodeString(s); e == nil && len(b) == 32 {
		key = b
	} else {
		for _, e := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if b, x := e.DecodeString(s); x == nil && len(b) == 32 {
				key = b
				break
			}
		}
	}
	if len(key) != 32 {
		return nil, errors.New("invalid_master_key_format")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func decrypt(gcm cipher.AEAD, blob []byte) ([]byte, bool) {
	if gcm == nil || len(blob) < gcm.NonceSize()+gcm.Overhead() {
		return nil, false
	}
	p, err := gcm.Open(nil, blob[:gcm.NonceSize()], blob[gcm.NonceSize():], nil)
	return p, err == nil
}
func inspect(path, keyPath string) (*report, error) {
	r := newReport()
	db, err := openSnapshot(path)
	if err != nil {
		return r, err
	}
	defer db.Close()
	var integrity string
	if err = db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		r.add("blocker", "sqlite_integrity_failed", 0)
	} else {
		r.Checks["sqlite_integrity"] = true
	}
	fk, err := db.Query("PRAGMA foreign_key_check")
	if err != nil {
		r.add("blocker", "foreign_key_check_failed", 0)
	} else {
		var n int64
		for fk.Next() {
			n++
		}
		if fk.Err() != nil {
			r.add("blocker", "foreign_key_check_failed", 0)
		}
		fk.Close()
		r.Counts["foreign_key_violations"] = n
		if n > 0 {
			r.add("blocker", "foreign_key_violations", n)
		}
	}
	tables := map[string]map[string]bool{}
	for _, name := range []string{"files", "file_parts", "settings", "child_accounts", "tg_sessions", "sessions", "share_sessions", "passkeys", "user_settings", "upload_tasks", "upload_chunks", "upload_cleanup_queue"} {
		c, e := columns(db, name)
		if e != nil {
			return r, errors.New("schema_inspection_failed")
		}
		tables[name] = c
		if len(c) > 0 {
			n, e := scalar(db, "SELECT COUNT(*) FROM "+name)
			if e != nil {
				return r, errors.New("table_count_failed")
			}
			r.Counts[name] = n
		}
	}
	for _, name := range []string{"files", "settings", "file_parts", "tg_sessions", "child_accounts"} {
		if len(tables[name]) == 0 {
			r.add("blocker", "missing_table_"+name, 0)
		}
	}
	settings := map[string]string{}
	if tables["settings"]["key"] && tables["settings"]["value"] {
		rows, e := db.Query("SELECT key,value FROM settings")
		if e != nil {
			return r, errors.New("settings_scan_failed")
		}
		for rows.Next() {
			var k, v string
			if e := rows.Scan(&k, &v); e != nil {
				rows.Close()
				return r, errors.New("settings_scan_failed")
			}
			settings[k] = v
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return r, errors.New("settings_scan_failed")
		}
	}
	var gcm cipher.AEAD
	if keyPath != "" {
		gcm, err = keyCipher(keyPath)
		if err != nil {
			r.add("blocker", "invalid_master_key", 0)
		} else {
			r.Checks["master_key_format"] = true
			if i, e := os.Stat(keyPath); e == nil && runtime.GOOS != "windows" && i.Mode().Perm()&0077 != 0 {
				r.add("review", "master_key_permissions_too_broad", 0)
			}
		}
	} else {
		r.add("blocker", "master_key_required", 0)
	}
	badSettings := int64(0)
	encSettings := int64(0)
	legacySettings := int64(0)
	sensitive := map[string]bool{"api_id": true, "api_hash": true, "log_group_id": true, "bot_tokens": true, "gdrive_api_key": true, "gdrive_oauth_client_secret": true, "gdrive_oauth_access_token": true, "gdrive_oauth_refresh_token": true, "gdrive_oauth_token_expiry": true}
	valid := map[string]bool{}
	for k, v := range settings {
		if v == "" {
			continue
		}
		if strings.HasPrefix(v, "enc:v1:") {
			encSettings++
			b, e := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(v, "enc:v1:"))
			p, ok := decrypt(gcm, b)
			if e != nil || !ok {
				badSettings++
				continue
			}
			v = string(p)
		} else if sensitive[k] {
			legacySettings++
		}
		switch k {
		case "api_id":
			n, e := strconv.ParseInt(v, 10, 64)
			valid[k] = e == nil && n > 0
		case "api_hash":
			raw, e := hex.DecodeString(v)
			valid[k] = e == nil && len(raw) == 16
		case "log_group_id":
			n, e := strconv.ParseInt(v, 10, 64)
			valid[k] = v == "me" || v == "self" || (e == nil && n != 0)
		case "admin_username":
			valid[k] = strings.TrimSpace(v) != ""
		case "admin_password_hash":
			_, e := bcrypt.Cost([]byte(v))
			valid[k] = e == nil
		}
	}
	r.Counts["encrypted_settings"] = encSettings
	r.Counts["legacy_sensitive_settings"] = legacySettings
	r.Counts["undecryptable_settings"] = badSettings
	if badSettings > 0 {
		r.add("blocker", "settings_key_mismatch_or_corruption", badSettings)
	}
	for _, k := range []string{"api_id", "api_hash", "log_group_id", "admin_username", "admin_password_hash"} {
		r.Checks[k+"_present"] = valid[k]
		if !valid[k] {
			r.add("blocker", "missing_or_invalid_"+k, 0)
		}
	}
	var decryptable, legacySessions, badSessions int64
	var usableMainSession bool
	if tables["tg_sessions"]["data"] && tables["tg_sessions"]["session_id"] {
		rows, e := db.Query("SELECT data, session_id = 'main' FROM tg_sessions")
		if e != nil {
			return r, errors.New("session_scan_failed")
		}
		for rows.Next() {
			var b []byte
			var isMain bool
			if e := rows.Scan(&b, &isMain); e != nil {
				rows.Close()
				return r, errors.New("session_scan_failed")
			}
			if p, ok := decrypt(gcm, b); ok && json.Valid(p) {
				decryptable++
				usableMainSession = usableMainSession || isMain
			} else if json.Valid(b) {
				legacySessions++
				usableMainSession = usableMainSession || isMain
			} else {
				badSessions++
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return r, errors.New("session_scan_failed")
		}
	}
	r.Checks["main_telegram_session_usable"] = usableMainSession
	if !usableMainSession {
		r.add("blocker", "main_telegram_session_missing_or_unreadable", 0)
	}
	r.Counts["decryptable_sessions"] = decryptable
	r.Counts["legacy_json_sessions"] = legacySessions
	r.Counts["unreadable_sessions"] = badSessions
	if badSessions > 0 {
		r.add("blocker", "session_key_mismatch_or_corruption", badSessions)
	}
	if decryptable+legacySessions == 0 {
		r.add("blocker", "no_usable_telegram_session", 0)
	}
	r.Checks["key_authentication_verified"] = encSettings+decryptable > 0 && badSettings+badSessions == 0
	if !r.Checks["key_authentication_verified"] {
		r.add("review", "key_not_authenticated_by_existing_ciphertext", 0)
	}
	// Exact raw grouping includes deleted rows: this mirrors V2's unconditional DELETE.
	f := tables["files"]
	if f["id"] && f["path"] && f["filename"] {
		owner := "''"
		if f["owner"] {
			owner = "owner"
		}
		q := "SELECT COALESCE(SUM(n-1),0) FROM (SELECT COUNT(*) n FROM files GROUP BY path,filename," + owner + " HAVING COUNT(*)>1)"
		n, e := scalar(db, q)
		if e != nil {
			return r, errors.New("duplicate_scan_failed")
		}
		r.Counts["raw_duplicate_rows_at_risk"] = n
		if n > 0 {
			r.add("blocker", "startup_dedup_would_remove_metadata", n)
		}
		// Project the common backfill case. Ambiguous child ownership is a blocker,
		// so we never claim the projection is exact for unusual usernames/paths.
		if tables["child_accounts"]["username"] {
			folder := "0"
			if f["is_folder"] {
				folder = "f.is_folder"
			}
			own := "''"
			if f["owner"] {
				own = "f.owner"
			}
			match := "(f.path='/'||c.username OR f.path LIKE '/'||c.username||'/%' OR (f.path='/' AND f.filename=c.username AND " + folder + "=1))"
			amb, e := scalar(db, "SELECT COUNT(*) FROM files f WHERE COALESCE("+own+",'')='' AND (SELECT COUNT(*) FROM child_accounts c WHERE "+match+")>1")
			if e != nil {
				return r, errors.New("owner_projection_failed")
			}
			r.Counts["ambiguous_backfill_rows"] = amb
			if amb > 0 {
				r.add("blocker", "ambiguous_child_owner_backfill", amb)
			}
			proj := "CASE WHEN COALESCE(" + own + ",'')<>'' THEN " + own + " ELSE COALESCE((SELECT username FROM child_accounts c WHERE " + match + " ORDER BY username LIMIT 1),NULLIF(?,'')," + own + ") END"
			n, e = scalar(db, "WITH projected AS (SELECT path,filename,"+proj+" AS owner FROM files f) SELECT COALESCE(SUM(n-1),0) FROM (SELECT COUNT(*) n FROM projected GROUP BY path,filename,owner HAVING COUNT(*)>1)", settings["admin_username"])
			if e != nil {
				return r, errors.New("owner_projection_failed")
			}
			r.Counts["projected_duplicate_rows_at_risk"] = n
			if n > 0 {
				r.add("blocker", "owner_backfill_dedup_would_remove_metadata", n)
			}
		}
		if f["message_id"] && f["is_folder"] {
			n, e := scalar(db, "SELECT COUNT(*) FROM files WHERE is_folder=0 AND COALESCE(message_id,0)=0")
			if e != nil {
				return r, errors.New("file_reference_scan_failed")
			}
			r.Counts["files_without_message_id"] = n
			if n > 0 {
				r.add("review", "files_without_message_id_check_incomplete_uploads", n)
			}
		}
		if tables["file_parts"]["file_id"] {
			n, e := scalar(db, "SELECT COUNT(*) FROM file_parts p LEFT JOIN files f ON p.file_id=f.id WHERE f.id IS NULL")
			if e != nil {
				return r, errors.New("part_reference_scan_failed")
			}
			r.Counts["orphan_parts"] = n
			if n > 0 {
				r.add("blocker", "orphaned_file_parts", n)
			}
		}
	} else {
		r.add("blocker", "files_core_columns_missing", 0)
	}
	parts := tables["file_parts"]
	if parts["file_id"] && parts["part_index"] && parts["size"] && parts["message_id"] && f["size"] && f["message_id"] {
		n, e := scalar(db, "SELECT COUNT(*) FROM (SELECT file_id FROM file_parts GROUP BY file_id HAVING COUNT(*)<>COUNT(DISTINCT part_index) OR MAX(part_index)-MIN(part_index)+1<>COUNT(*) OR MIN(part_index) NOT IN (0,1) OR MIN(message_id)<=0 OR MIN(size)<0)")
		if e != nil {
			return r, errors.New("part_geometry_scan_failed")
		}
		r.Counts["invalid_multipart_geometry"] = n
		if n > 0 {
			r.add("blocker", "invalid_multipart_geometry", n)
		}
		n, e = scalar(db, "SELECT COUNT(*) FROM files f JOIN (SELECT file_id,SUM(size) as total FROM file_parts GROUP BY file_id) p ON p.file_id=f.id WHERE f.size<>p.total")
		if e != nil {
			return r, errors.New("part_size_scan_failed")
		}
		r.Counts["multipart_size_mismatches"] = n
		if n > 0 {
			r.add("blocker", "multipart_size_mismatches", n)
		}
		n, e = scalar(db, "SELECT COUNT(*) FROM files f JOIN file_parts p ON p.file_id=f.id WHERE p.part_index=(SELECT MIN(p2.part_index) FROM file_parts p2 WHERE p2.file_id=p.file_id) AND f.message_id<>p.message_id")
		if e != nil {
			return r, errors.New("part_message_scan_failed")
		}
		r.Counts["multipart_first_message_mismatches"] = n
		if n > 0 {
			r.add("blocker", "multipart_first_message_mismatches", n)
		}
	}
	if r.Counts["upload_cleanup_queue"] > 0 {
		r.add("review", "pending_remote_cleanup_requires_storage_identity_review", r.Counts["upload_cleanup_queue"])
	}
	if r.Counts["upload_tasks"] > 0 {
		r.add("review", "pending_uploads_require_quiescence", r.Counts["upload_tasks"])
	}
	r.add("review", "actual_telegram_storage_not_verified", 0)
	return r, nil
}

// Core metadata is hashed in memory and only aggregate differences are emitted.
type fingerprint struct {
	hash  [32]byte
	owner string
}

func fingerprints(db *sql.DB, table string, fields []string, ownerField bool) (map[int64]fingerprint, error) {
	c, err := columns(db, table)
	if err != nil || !c["id"] {
		return nil, errors.New("comparison_schema_missing_" + table)
	}
	selection := []string{"id"}
	for _, field := range fields {
		if c[field] {
			selection = append(selection, field)
		} else {
			selection = append(selection, "NULL")
		}
	}
	if ownerField {
		if c["owner"] {
			selection = append(selection, "COALESCE(owner,'')")
		} else {
			selection = append(selection, "''")
		}
	}
	rows, err := db.Query("SELECT " + strings.Join(selection, ",") + " FROM " + table)
	if err != nil {
		return nil, errors.New("comparison_read_failed_" + table)
	}
	defer rows.Close()
	result := map[int64]fingerprint{}
	for rows.Next() {
		var id int64
		var owner string
		values := make([]any, len(fields))
		dest := []any{&id}
		for i := range values {
			dest = append(dest, &values[i])
		}
		if ownerField {
			dest = append(dest, &owner)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, errors.New("comparison_read_failed_" + table)
		}
		encoded, err := json.Marshal(values)
		if err != nil {
			return nil, errors.New("comparison_hash_failed_" + table)
		}
		result[id] = fingerprint{hash: sha256.Sum256(encoded), owner: owner}
	}
	if rows.Err() != nil {
		return nil, errors.New("comparison_read_failed_" + table)
	}
	return result, nil
}
func compareSnapshots(r *report, before, after string) error {
	beforeInfo, beforeErr := os.Stat(before)
	afterInfo, afterErr := os.Stat(after)
	if beforeErr == nil && afterErr == nil && os.SameFile(beforeInfo, afterInfo) {
		return errors.New("comparison_requires_distinct_snapshots")
	}
	a, e := openSnapshot(before)
	if e != nil {
		return e
	}
	defer a.Close()
	b, e := openSnapshot(after)
	if e != nil {
		return e
	}
	defer b.Close()
	for _, spec := range []struct {
		table  string
		fields []string
		owner  bool
	}{
		{"files", []string{"path", "filename", "message_id", "size", "is_folder", "share_token", "deleted_at"}, true},
		{"file_parts", []string{"file_id", "message_id", "part_index", "size"}, false},
	} {
		x, e := fingerprints(a, spec.table, spec.fields, spec.owner)
		if e != nil {
			return e
		}
		y, e := fingerprints(b, spec.table, spec.fields, spec.owner)
		if e != nil {
			return e
		}
		var missing, added, changed, ownerChanged int64
		for id, v := range x {
			w, ok := y[id]
			if !ok {
				missing++
				continue
			}
			if v.hash != w.hash {
				changed++
			}
			if v.owner != "" && v.owner != w.owner {
				ownerChanged++
			}
		}
		for id := range y {
			if _, ok := x[id]; !ok {
				added++
			}
		}
		r.Counts["comparison_"+spec.table+"_missing"] = missing
		r.Counts["comparison_"+spec.table+"_added"] = added
		r.Counts["comparison_"+spec.table+"_changed"] = changed
		if missing+added+changed+ownerChanged > 0 {
			r.add("blocker", "migration_changed_"+spec.table+"_metadata", missing+added+changed+ownerChanged)
		}
		if spec.owner {
			r.Counts["comparison_existing_owner_changed"] = ownerChanged
		}
	}
	return nil
}
func run(args []string) int {
	fs := flag.NewFlagSet("migration-preflight", flag.ContinueOnError)
	snapshot := fs.String("snapshot", "", "offline SQLite backup path (not live V1)")
	key := fs.String("key-file", "", "copied master.key path (never echoed)")
	after := fs.String("after", "", "optional independently migrated offline staging backup")
	offline := fs.Bool("confirm-offline-copy", false, "confirm all inputs are offline backup copies, not live databases")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *snapshot == "" || !*offline {
		fmt.Fprintln(os.Stderr, "required: -confirm-offline-copy -snapshot PATH -key-file PATH")
		return 2
	}
	r, e := inspect(*snapshot, *key)
	if e != nil {
		r.add("blocker", e.Error(), 0)
	}
	if *after != "" && e == nil {
		// Inspect both independently, and do not include plaintext values.
		afterReport, err := inspect(*after, *key)
		if err != nil {
			r.add("blocker", "after_"+err.Error(), 0)
		} else {
			for _, f := range afterReport.Findings {
				if f.Severity == "blocker" {
					r.add(f.Severity, "after_"+f.Code, f.Count)
				}
			}
			for _, table := range []string{"child_accounts", "tg_sessions", "passkeys", "user_settings", "settings", "sessions", "share_sessions", "upload_tasks", "upload_cleanup_queue"} {
				beforeCount, afterCount := r.Counts[table], afterReport.Counts[table]
				r.Counts["comparison_"+table+"_before"] = beforeCount
				r.Counts["comparison_"+table+"_after"] = afterCount
				if afterCount < beforeCount {
					severity := "blocker"
					if table == "sessions" || table == "share_sessions" || table == "upload_tasks" {
						severity = "review"
					}
					r.add(severity, "migration_reduced_"+table, beforeCount-afterCount)
				}
			}
			if err := compareSnapshots(r, *snapshot, *after); err != nil {
				r.add("blocker", err.Error(), 0)
			}
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(r)
	if r.Status == "blocked" {
		return 2
	}
	return 0
}
func main() { os.Exit(run(os.Args[1:])) }

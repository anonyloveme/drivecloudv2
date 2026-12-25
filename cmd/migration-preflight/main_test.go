package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"golang.org/x/crypto/bcrypt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// All secrets, sessions and files are synthetic. The preflight tool never sees
// a user's original database or connects to Telegram.
func fixture(t *testing.T, dir, name string) (string, string) {
	t.Helper()
	dbPath := filepath.Join(dir, name+".db")
	keyPath := filepath.Join(dir, name+".key")
	key := bytes.Repeat([]byte{0x42}, 32)
	if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(key)), 0600); err != nil {
		t.Fatal(err)
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	seq := byte(0)
	enc := func(p string) []byte {
		seq++
		nonce := bytes.Repeat([]byte{seq}, gcm.NonceSize())
		return append(nonce, gcm.Seal(nil, nonce, []byte(p), nil)...)
	}
	encstr := func(p string) string { return "enc:v1:" + base64.RawStdEncoding.EncodeToString(enc(p)) }
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ddl := `
 CREATE TABLE files (id INTEGER PRIMARY KEY,message_id INTEGER,filename TEXT,path TEXT,size INTEGER,is_folder INTEGER,owner TEXT,share_token TEXT,deleted_at TEXT);
 CREATE TABLE file_parts (id INTEGER PRIMARY KEY,file_id INTEGER,message_id INTEGER,part_index INTEGER,size INTEGER);
 CREATE TABLE settings(key TEXT PRIMARY KEY,value TEXT NOT NULL);
 CREATE TABLE child_accounts(username TEXT PRIMARY KEY);
 CREATE TABLE tg_sessions(session_id TEXT PRIMARY KEY,data BLOB NOT NULL);
 CREATE TABLE upload_tasks(id TEXT PRIMARY KEY);
 CREATE TABLE upload_chunks(task_id TEXT,chunk_index INTEGER);
 INSERT INTO child_accounts VALUES ('child');
 INSERT INTO files VALUES (1,101,'synthetic-file','/',10,0,'admin','synthetic-share',NULL);
 INSERT INTO files VALUES (2,102,'multipart','/child',8,0,'child',NULL,NULL);
 INSERT INTO file_parts VALUES (1,2,102,0,4),(2,2,103,1,4);
 `
	if _, err := db.Exec(ddl); err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("synthetic-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"api_id": encstr("12345"), "api_hash": encstr("0123456789abcdef0123456789abcdef"), "log_group_id": encstr("-12345"), "admin_username": "admin", "admin_password_hash": string(hash), "bot_tokens": encstr("synthetic-bot-token")} {
		if _, err := db.Exec("INSERT INTO settings VALUES (?,?)", k, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("INSERT INTO tg_sessions VALUES (?,?)", "main", enc(`{"synthetic-session":true}`)); err != nil {
		t.Fatal(err)
	}
	return dbPath, keyPath
}
func mutate(t *testing.T, p, q string) {
	t.Helper()
	db, e := sql.Open("sqlite", p)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(q); e != nil {
		t.Fatal(e)
	}
}
func digest(t *testing.T, p string) [32]byte {
	t.Helper()
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	return sha256.Sum256(b)
}
func has(r *report, code string) bool {
	for _, f := range r.Findings {
		if f.Code == code {
			return true
		}
	}
	return false
}

func TestPreflightReadOnlyAndRedacted(t *testing.T) {
	db, key := fixture(t, t.TempDir(), "clean")
	beforeDB, beforeKey := digest(t, db), digest(t, key)
	r, e := inspect(db, key)
	if e != nil {
		t.Fatal(e)
	}
	if r.Status != "review" || !r.Checks["key_authentication_verified"] || !r.Checks["main_telegram_session_usable"] || r.Counts["encrypted_settings"] != 4 || r.Counts["decryptable_sessions"] != 1 {
		t.Fatalf("unexpected report: %+v", r)
	}
	if digest(t, db) != beforeDB || digest(t, key) != beforeKey {
		t.Fatal("snapshot/key were modified")
	}
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		if _, e = os.Stat(db + s); !os.IsNotExist(e) {
			t.Fatalf("unexpected sidecar %s", s)
		}
	}
	b, _ := json.Marshal(r)
	for _, secret := range []string{"0123456789abcdef0123456789abcdef", "synthetic-password", "synthetic-session", "synthetic-bot-token", "synthetic-file", "synthetic-share"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("secret leaked into report")
		}
	}
}
func TestPreflightBlocksWrongKeyAndMissingMainSession(t *testing.T) {
	db, key := fixture(t, t.TempDir(), "wrong")
	if e := os.WriteFile(key, []byte(hex.EncodeToString(bytes.Repeat([]byte{0x13}, 32))), 0600); e != nil {
		t.Fatal(e)
	}
	r, e := inspect(db, key)
	if e != nil {
		t.Fatal(e)
	}
	if r.Status != "blocked" || !has(r, "settings_key_mismatch_or_corruption") || !has(r, "session_key_mismatch_or_corruption") {
		t.Fatalf("wrong key not blocked: %+v", r)
	}
	r, e = inspect(db, "")
	if e != nil {
		t.Fatal(e)
	}
	if !has(r, "master_key_required") {
		t.Fatal("missing key not blocked")
	}
}
func TestPreflightBlocksDedupIncludingTrashAndBackfill(t *testing.T) {
	db, key := fixture(t, t.TempDir(), "dup")
	mutate(t, db, `INSERT INTO files VALUES(3,104,'synthetic-file','/',12,0,'admin',NULL,'2026-01-01');
 INSERT INTO files VALUES(4,105,'multipart','/child',8,0,'',NULL,NULL);`)
	r, e := inspect(db, key)
	if e != nil {
		t.Fatal(e)
	}
	if r.Status != "blocked" || r.Counts["raw_duplicate_rows_at_risk"] != 1 || r.Counts["projected_duplicate_rows_at_risk"] != 2 {
		t.Fatalf("wrong dedup risk: %+v", r)
	}
}
func TestPreflightBlocksPartProblems(t *testing.T) {
	db, key := fixture(t, t.TempDir(), "parts")
	mutate(t, db, `UPDATE file_parts SET size=7 WHERE id=1;
 INSERT INTO file_parts VALUES(3,999,104,0,1);
 INSERT INTO file_parts VALUES(4,2,105,1,1);`)
	r, e := inspect(db, key)
	if e != nil {
		t.Fatal(e)
	}
	for _, code := range []string{"orphaned_file_parts", "multipart_size_mismatches", "invalid_multipart_geometry"} {
		if !has(r, code) {
			t.Fatalf("missing finding %s", code)
		}
	}
}
func TestPreflightRejectsSidecars(t *testing.T) {
	db, _ := fixture(t, t.TempDir(), "sidecar")
	if e := os.WriteFile(db+"-wal", []byte("synthetic"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := openSnapshot(db); e == nil || e.Error() != "sqlite_sidecar_present_use_clean_offline_backup" {
		t.Fatalf("sidecar not blocked: %v", e)
	}
}
func TestCompareDetectsMissingChangedAndOwner(t *testing.T) {
	dir := t.TempDir()
	a, key := fixture(t, dir, "before")
	b, _ := fixture(t, dir, "after")
	mutate(t, b, `DELETE FROM files WHERE id=1; UPDATE files SET owner='other',message_id=202 WHERE id=2; DELETE FROM file_parts WHERE id=1;`)
	r, e := inspect(a, key)
	if e != nil {
		t.Fatal(e)
	}
	if e := compareSnapshots(newReport(), a, a); e == nil || e.Error() != "comparison_requires_distinct_snapshots" {
		t.Fatalf("identical snapshot comparison accepted: %v", e)
	}
	if e = compareSnapshots(r, a, b); e != nil {
		t.Fatal(e)
	}
	if r.Status != "blocked" || r.Counts["comparison_files_missing"] != 1 || r.Counts["comparison_files_changed"] != 1 || r.Counts["comparison_existing_owner_changed"] != 1 || r.Counts["comparison_file_parts_missing"] != 1 {
		t.Fatalf("comparison: %+v", r)
	}
}

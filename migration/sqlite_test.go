package migration

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var ctx = context.Background()

func must(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, e := db.Exec(q, args...); e != nil {
		t.Fatal("synthetic SQL", e)
	}
}
func fixture(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "before.db")
	kp := filepath.Join(dir, "master.key")
	db, e := sql.Open("sqlite", dbURL(p, "mode=rwc&_pragma=foreign_keys(ON)&_pragma=journal_mode(DELETE)"))
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	// Re-create V1-shaped synthetic metadata only. V1 status TEXT remains,
	// share_expires_at absent, old session expiry and s3/passkey columns present.
	v1 := strings.Replace(frozenBase, "share_expires_at DATETIME", "status TEXT", 1)
	for _, s := range statements(v1) {
		if strings.HasPrefix(strings.ToUpper(s), "CREATE TABLE ") {
			must(t, db, s)
		}
	}
	for _, c := range additions {
		if c.Name == "share_expires_at" || c.Name == "status" {
			continue
		}
		cs, e := columns(ctx, db, c.Table)
		if e != nil {
			t.Fatal(e)
		}
		found := false
		for _, v := range cs {
			if v.Name == c.Name {
				found = true
			}
		}
		if !found {
			must(t, db, "ALTER TABLE "+ident(c.Table)+" ADD COLUMN "+ident(c.Name)+" "+c.Definition)
		}
	}
	for _, s := range statements(v1) {
		u := strings.ToUpper(s)
		if strings.HasPrefix(u, "CREATE INDEX ") || strings.HasPrefix(u, "CREATE UNIQUE INDEX ") {
			must(t, db, s)
		}
	}
	must(t, db, "CREATE UNIQUE INDEX idx_active_files ON files(owner,path,filename) WHERE deleted_at IS NULL")
	must(t, db, "CREATE UNIQUE INDEX idx_child_accounts_api_key ON child_accounts(api_key)")
	must(t, db, "CREATE UNIQUE INDEX idx_child_accounts_s3_key ON child_accounts(s3_access_key)")
	must(t, db, "CREATE TABLE schema_version(id TEXT PRIMARY KEY,version INTEGER NOT NULL)")
	must(t, db, "INSERT INTO schema_version VALUES('encryption',1)")
	hash, e := bcrypt.GenerateFromPassword([]byte("synthetic-admin-only"), bcrypt.MinCost)
	if e != nil {
		t.Fatal(e)
	}
	mk := make([]byte, 32)
	if _, e = rand.Read(mk); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(kp, []byte(hex.EncodeToString(mk)+"\n"), 0600); e != nil {
		t.Fatal(e)
	}
	g, e := aead(mk)
	if e != nil {
		t.Fatal(e)
	}
	encrypt := func(s string) []byte {
		n := make([]byte, g.NonceSize())
		if _, e = rand.Read(n); e != nil {
			t.Fatal(e)
		}
		return g.Seal(n, n, []byte(s), nil)
	}
	must(t, db, "INSERT INTO settings(key,value) VALUES('admin_username','qa-admin'),('admin_password_hash',?)", string(hash))
	for i, k := range []string{"api_id", "api_hash", "log_group_id", "bot_tokens", "gdrive_api_key", "gdrive_oauth_client_secret", "gdrive_oauth_access_token", "gdrive_oauth_refresh_token", "gdrive_oauth_token_expiry"} {
		must(t, db, "INSERT INTO settings VALUES(?,?)", k, "enc:v1:"+base64.RawStdEncoding.EncodeToString(encrypt("synthetic-value"+strings.Repeat("x", i%3))))
	}
	must(t, db, "INSERT INTO tg_sessions(session_id,data) VALUES('main',?),('bot-fixture',?)", encrypt("QA main session"), encrypt("QA bot session"))
	must(t, db, "INSERT INTO child_accounts(username,password_hash,api_key,s3_access_key,s3_secret_key) VALUES('qa-child',?,'qa-api','qa-s3','synthetic-key')", string(hash))
	must(t, db, "INSERT INTO sessions(token,username,created_at,expires_at) VALUES('qa-token-admin','qa-admin','2026-01-01 00:00:00','2026-01-02 00:00:00'),('qa-token-child','qa-child','2027-01-01 00:00:00','2027-01-02 00:00:00')")
	must(t, db, "INSERT INTO passkeys(username,credential_id,public_key,sign_count,name,backup_state) VALUES('qa-child',x'0102',x'00010203',5,'synthetic passkey',1)")
	must(t, db, "INSERT INTO files(id,message_id,filename,path,size,is_folder,owner,status,thumb_path,share_token,share_password,share_views,share_downloads) VALUES(1,NULL,'qa folder','/',0,1,'qa-admin','opaque',NULL,NULL,NULL,0,0),(2,100,'qa multipart.bin','/qa folder',12,0,'qa-admin','opaque','/app/data/thumbs/mock.jpg','qa-share',?,14,2),(3,200,'qa child.bin','/',9,0,'qa-child','opaque',NULL,NULL,NULL,0,0),(4,NULL,'unknown ref.bin','/',7,0,'qa-child','opaque',NULL,NULL,NULL,0,0)", string(hash))
	// Same name in trash and active is legitimate: original destructive dedup lost one.
	must(t, db, "INSERT INTO files(id,message_id,filename,path,size,is_folder,owner,status,deleted_at) VALUES(5,201,'qa child.bin','/',8,0,'qa-child','opaque','2026-02-01 00:00:00')")
	must(t, db, "INSERT INTO file_parts(id,file_id,message_id,part_index,size) VALUES(10,2,100,0,5),(11,2,101,1,7)")
	must(t, db, "INSERT INTO upload_tasks(id,filename,owner,overwrite,created_at) VALUES('qa-task-old-one','legacy1','qa-admin',0,'2000-01-01 00:00:00'),('qa-task-old-two','legacy2','qa-child',1,'2000-01-01 00:00:00')")
	must(t, db, "INSERT INTO upload_chunks(task_id,chunk_index) VALUES('qa-task-old-one',0),('qa-task-old-one',1),('qa-task-old-two',0)")
	must(t, db, "INSERT INTO share_sessions(token,share_token,expires_at) VALUES('qa-secret-share','qa-share','2027-01-01 00:00:00')")
	must(t, db, "INSERT INTO audit_log(ts,actor,action) VALUES('2000-01-01 00:00:00','qa-admin','synthetic')")
	must(t, db, "INSERT INTO user_settings VALUES('qa-child','theme','dark')")
	must(t, db, "CREATE TABLE extra_state(k TEXT PRIMARY KEY,v)")
	must(t, db, "INSERT INTO extra_state VALUES('nul',?),('blob',x'610062'),('real',CAST(1.25 AS REAL)),('null',NULL)", "a\x00b")
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	return p, kp
}
func fileHash(t *testing.T, p string) [32]byte {
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	return sha256.Sum256(b)
}
func rw(t *testing.T, p string) *sql.DB {
	d, e := sql.Open("sqlite", dbURL(p, "mode=rw&_pragma=foreign_keys(ON)&_pragma=journal_mode(DELETE)"))
	if e != nil {
		t.Fatal(e)
	}
	d.SetMaxOpenConns(1)
	return d
}
func TestClonePreservesAllAndQuarantines(t *testing.T) {
	p, k := fixture(t)
	beforeDB, beforeKey := fileHash(t, p), fileHash(t, k)
	stage := filepath.Join(filepath.Dir(p), "new-stage")
	r, e := Rehearse(ctx, p, k, stage)
	if e != nil {
		t.Fatalf("%v %+v", e, r.Audit)
	}
	if !r.Comparison.Equal || !r.KeyBytesEqual || r.Quarantined != 3 || r.Audit.Counts["files"] != 5 || r.Audit.Counts["upload_tasks"] != 2 || r.Audit.Counts["upload_chunks"] != 3 {
		t.Fatalf("%+v", r)
	}
	if fileHash(t, p) != beforeDB || fileHash(t, k) != beforeKey {
		t.Fatal("source modified")
	}
	d := rw(t, filepath.Join(stage, "database.db"))
	defer d.Close()
	for _, q := range []string{"DELETE FROM upload_tasks WHERE id='qa-task-old-one'", "DELETE FROM upload_chunks WHERE task_id='qa-task-old-one'", "UPDATE upload_chunks SET chunk_index=9 WHERE task_id='qa-task-old-one'", "UPDATE upload_tasks SET filename='bad' WHERE id='qa-task-old-one'", "UPDATE files SET message_id=55 WHERE id=4", "DELETE FROM files WHERE id=4"} {
		if _, e = d.Exec(q); e == nil {
			t.Fatal("quarantine mutation accepted")
		}
	}
	if e = ApplySQLite(ctx, d); e != nil {
		t.Fatal("idempotent boot", e)
	}
	n, e := count(ctx, d, "SELECT count(*) FROM files")
	if e != nil || n != 5 {
		t.Fatal("original trash entry lost")
	}
	must(t, d, "INSERT INTO upload_tasks(id,filename,owner) VALUES('new-valid','new','qa-admin')")
	must(t, d, "DELETE FROM upload_tasks WHERE id='new-valid'")
	t.Logf("original tables=%d rows=%d; 5 files incl active+trash duplicate; 3 quarantined objects; source and key byte equality", r.Comparison.Tables, r.Comparison.Rows)
}
func TestConflictRollbackAndNoDedup(t *testing.T) {
	p, _ := fixture(t)
	d := rw(t, p)
	must(t, d, "DROP INDEX idx_active_files")
	must(t, d, "INSERT INTO files(id,message_id,filename,path,size,is_folder,owner,status) VALUES(99,333,'qa child.bin','/',2,0,'qa-child','opaque')")
	before, e := Capture(ctx, d)
	if e != nil {
		t.Fatal(e)
	}
	if e = ApplySQLite(ctx, d); e == nil {
		t.Fatal("conflicting active rows were not blocked")
	}
	after, e := Compare(ctx, d, before)
	if e != nil || !after.Equal {
		t.Fatal("rollback changed original rows")
	}
	n, e := count(ctx, d, "SELECT count(*) FROM sqlite_master WHERE name='drive_schema_migrations'")
	if e != nil || n != 0 {
		t.Fatal("failed ledger persisted")
	}
	if n, _ = count(ctx, d, "SELECT count(*) FROM files"); n != 6 {
		t.Fatal("dedup happened")
	}
	d.Close()
}
func TestFingerprintDetectsRawChangeAndTypes(t *testing.T) {
	p, k := fixture(t)
	stage := filepath.Join(filepath.Dir(p), "check")
	if _, e := Rehearse(ctx, p, k, stage); e != nil {
		t.Fatal(e)
	}
	a, e := OpenOffline(p)
	if e != nil {
		t.Fatal(e)
	}
	s, e := Capture(ctx, a)
	a.Close()
	if e != nil {
		t.Fatal(e)
	}
	d := rw(t, filepath.Join(stage, "database.db"))
	must(t, d, "UPDATE child_accounts SET password_hash='changed' WHERE username='qa-child'")
	must(t, d, "UPDATE files SET status='changed' WHERE id=2")
	must(t, d, "UPDATE extra_state SET v='a' WHERE k='blob'")
	r, e := Compare(ctx, d, s)
	if e != nil || r.Equal || r.Changed < 3 {
		t.Fatal("row-count-only comparison would miss raw tampering")
	}
	d.Close()
}
func TestBlockingInputsAndFresh(t *testing.T) {
	p, k := fixture(t)
	raw, e := os.ReadFile(k)
	if e != nil {
		t.Fatal(e)
	}
	bad := filepath.Join(filepath.Dir(k), "wrong.key")
	mk := make([]byte, 32)
	rand.Read(mk)
	os.WriteFile(bad, []byte(hex.EncodeToString(mk)), 0600)
	r, e := InspectPath(ctx, p, bad)
	if e != nil || r.Status != "blocked" {
		t.Fatal("wrong key accepted")
	}
	stage := filepath.Join(filepath.Dir(p), "exists")
	os.Mkdir(stage, 0700)
	if _, e = Rehearse(ctx, p, k, stage); e == nil {
		t.Fatal("overwrote stage")
	}
	if e = os.WriteFile(p+"-wal", []byte("synthetic sidecar"), 0600); e != nil {
		t.Fatal(e)
	}
	if d, e := OpenOffline(p); e == nil {
		d.Close()
		t.Fatal("sidecar accepted")
	}
	os.Remove(p + "-wal")
	d := rw(t, p)
	must(t, d, "UPDATE upload_tasks SET created_at=CURRENT_TIMESTAMP")
	d.Close()
	r, e = InspectPath(ctx, p, k)
	if e != nil || r.Status != "blocked" {
		t.Fatal("recent task not blocked")
	}
	if v, _ := os.ReadFile(k); string(v) != string(raw) {
		t.Fatal("key changed")
	}
	fresh := filepath.Join(filepath.Dir(p), "fresh.db")
	f, e := sql.Open("sqlite", dbURL(fresh, "mode=rwc"))
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if e = ApplySQLite(ctx, f); e != nil {
		t.Fatal("fresh schema", e)
	}
	if e = ApplySQLite(ctx, f); e != nil {
		t.Fatal("fresh reboot", e)
	}
	must(t, f, "UPDATE drive_schema_migrations SET checksum='corrupt'")
	if e = ApplySQLite(ctx, f); e == nil {
		t.Fatal("altered ledger accepted")
	}
}

// V1/production setting envelope is RAW standard base64, never padded.
// The synthetic value lengths cover all three payload-length residues so the
// first implementation's erroneous padded decoder cannot accidentally pass.
func TestCryptoMatchesApplicationEnvelope(t *testing.T) {
	p, k := fixture(t)
	r, e := InspectPath(ctx, p, k)
	if e != nil || r.Status == "blocked" || !r.KeyVerified || r.Crypto.Stage != "authenticated" ||
		r.Crypto.SessionsChecked != 2 || r.Crypto.SessionsAuthenticated != 2 ||
		r.Crypto.SettingsChecked != 9 || r.Crypto.SettingsAuthenticated != 9 {
		t.Fatalf("valid raw-format fixture refused: %+v %v", r, e)
	}
	db := rw(t, p)
	var original string
	if e = db.QueryRow("SELECT value FROM settings WHERE key='api_id'").Scan(&original); e != nil {
		t.Fatal(e)
	}
	payload, e := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(original, "enc:v1:"))
	if e != nil || len(payload)%3 == 0 {
		t.Fatal("fixture must require padding under padded decoder")
	}
	pristine := append([]byte(nil), payload...)
	payload[len(payload)-1] ^= 0x80
	cases := []struct{ name, value string }{
		{"padded_but_authenticated", "enc:v1:" + base64.StdEncoding.EncodeToString(pristine)},
		{"corrupt_authentication_tag", "enc:v1:" + base64.RawStdEncoding.EncodeToString(payload)},
		{"malformed_raw_base64", "enc:v1:*invalid"},
		{"wrong_prefix", "enc:v2:" + base64.RawStdEncoding.EncodeToString(pristine)},
		{"plaintext", "synthetic-plaintext"},
		{"short_cipher", "enc:v1:AQID"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must(t, db, "UPDATE settings SET value=? WHERE key='api_id'", tc.value)
			_, key, e := keyFile(k)
			if e != nil {
				t.Fatal(e)
			}
			report, ok := checkCrypto(ctx, db, key)
			if ok || report.Stage != "encrypted_setting_requires_review" || report.SettingsAuthenticated != 8 || report.SettingsChecked != 9 || report.SessionsAuthenticated != 2 {
				t.Fatalf("bad setting accepted %+v", report)
			}
		})
	}
	must(t, db, "UPDATE settings SET value=? WHERE key='api_id'", original)
	_, key, e := keyFile(k)
	if e != nil {
		t.Fatal(e)
	}
	report, ok := checkCrypto(ctx, db, key)
	if !ok || report.Stage != "authenticated" {
		t.Fatal("restored valid setting was refused")
	}
	wrong := append([]byte(nil), key...)
	wrong[0] ^= 0x80
	report, ok = checkCrypto(ctx, db, wrong)
	if ok || report.SessionsAuthenticated != 0 || report.SettingsAuthenticated != 0 {
		t.Fatal("wrong key accepted")
	}
	var session []byte
	if e = db.QueryRow("SELECT data FROM tg_sessions WHERE session_id='main'").Scan(&session); e != nil {
		t.Fatal(e)
	}
	session[len(session)-1] ^= 1
	must(t, db, "UPDATE tg_sessions SET data=? WHERE session_id='main'", session)
	report, ok = checkCrypto(ctx, db, key)
	if ok || report.Stage != "encrypted_session_requires_review" || report.SessionsAuthenticated != 1 || report.SettingsAuthenticated != 9 {
		t.Fatal("tampered session was accepted")
	}
	must(t, db, "UPDATE schema_version SET version=2 WHERE id='encryption'")
	report, ok = checkCrypto(ctx, db, key)
	if ok || report.Stage != "encryption_version_requires_review" {
		t.Fatal("unknown schema version accepted")
	}
	db.Close()
}

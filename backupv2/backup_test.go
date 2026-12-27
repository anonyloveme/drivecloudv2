package backupv2

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeKey(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }
func fakeScope() Scope {
	return Scope{OwnerID: strings.Repeat("01", 16), AccountID: 1, PeerKind: "channel", PeerID: 2}
}
func testLimits() Limits {
	return Limits{ChunkBytes: 4096, DatabaseBytes: 4 << 20, Timeout: 30 * time.Second, CallTimeout: 3 * time.Second}
}

type object struct {
	scope Scope
	name  string
	data  []byte
	ref   Ref
}
type memStore struct {
	scope    Scope
	objects  map[Ref]object
	writes   []string
	attempts int
	failMode string
	failAt   int
}

func newStore() *memStore                                           { return &memStore{scope: fakeScope(), objects: make(map[Ref]object)} }
func (s *memStore) CurrentScope(ctx context.Context) (Scope, error) { return s.scope, ctx.Err() }
func (s *memStore) Put(ctx context.Context, scope Scope, name string, data []byte) (Ref, error) {
	if ctx.Err() != nil || scope != s.scope {
		return Ref{}, ErrScope
	}
	s.attempts++
	hit := s.failAt > 0 && s.attempts == s.failAt
	if hit && s.failMode == "not_written" {
		return Ref{}, ErrNotWritten
	}
	if hit && s.failMode == "timeout" {
		<-ctx.Done()
		return Ref{}, ctx.Err()
	}
	if hit && s.failMode == "switch" {
		s.scope.PeerID++
		return Ref{}, ErrScope
	}
	r := Ref{int64(s.attempts), int64(10000 + s.attempts)}
	s.objects[r] = object{scope, name, bytes.Clone(data), r}
	s.writes = append(s.writes, name)
	if hit && s.failMode == "uncertain" {
		return Ref{}, errors.New("unknown result")
	}
	if hit && s.failMode == "corrupt" {
		o := s.objects[r]
		o.data[0] ^= 1
		s.objects[r] = o
	}
	return r, nil
}
func (s *memStore) Get(ctx context.Context, scope Scope, r Ref, name string, max int) ([]byte, error) {
	if ctx.Err() != nil || scope != s.scope {
		return nil, ErrScope
	}
	o, ok := s.objects[r]
	if !ok || o.scope != scope || o.name != name || o.ref != r || len(o.data) > max {
		return nil, ErrStorage
	}
	return bytes.Clone(o.data), nil
}
func syntheticEncrypted(t *testing.T, key, plain []byte) []byte {
	t.Helper()
	b, e := aes.NewCipher(key)
	if e != nil {
		t.Fatal(e)
	}
	a, e := cipher.NewGCM(b)
	if e != nil {
		t.Fatal(e)
	}
	out, e := encrypt(a, plain, nil)
	if e != nil {
		t.Fatal(e)
	}
	return out
}
func fixture(t *testing.T) (*sql.DB, []byte) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "synthetic.db")
	db, e := sql.Open("sqlite", p+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(3000)")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = db.Close() })
	ddl := `CREATE TABLE settings(key TEXT PRIMARY KEY,value TEXT NOT NULL);
 CREATE TABLE schema_version(id TEXT PRIMARY KEY,version INTEGER);
 INSERT INTO schema_version VALUES('encryption',1);
 CREATE TABLE tg_sessions(session_id TEXT PRIMARY KEY,data BLOB NOT NULL);
 CREATE TABLE files(id INTEGER PRIMARY KEY,filename TEXT,path TEXT,owner TEXT,message_id INTEGER,size INTEGER,is_folder INTEGER,deleted_at TEXT);
 CREATE TABLE file_parts(id INTEGER PRIMARY KEY,file_id INTEGER REFERENCES files(id),message_id INTEGER,part_index INTEGER,size INTEGER);
 CREATE TABLE child_accounts(username TEXT,password_hash TEXT);
 CREATE TABLE sessions(token TEXT,username TEXT,expires_at TEXT);
 CREATE TABLE upload_tasks(id TEXT,owner TEXT);
 CREATE TABLE test_payload(id INTEGER PRIMARY KEY,payload BLOB);
 INSERT INTO files VALUES(1,'synthetic-only.txt','/','synthetic-owner',10,70,0,NULL);
 INSERT INTO files VALUES(2,'folder','/','synthetic-owner',NULL,0,1,NULL);
 INSERT INTO files VALUES(3,'retired.txt','/','synthetic-owner',11,900,0,'deleted');
 INSERT INTO file_parts VALUES(1,1,10,0,70);
 INSERT INTO test_payload VALUES(1,zeroblob(190000));
 INSERT INTO test_payload VALUES(2,zeroblob(190000));`
	if _, e = db.Exec(ddl); e != nil {
		t.Fatal(e)
	}
	key := fakeKey(19)
	value := "enc:v1:" + base64.RawStdEncoding.EncodeToString(syntheticEncrypted(t, key, []byte("synthetic credential never actual")))
	if _, e = db.Exec("INSERT INTO settings(key,value) VALUES('api_id',?)", value); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO tg_sessions VALUES('synthetic-session',?)", syntheticEncrypted(t, key, []byte("synthetic session never actual"))); e != nil {
		t.Fatal(e)
	}
	// WAL content committed immediately before the snapshot must be included.
	if _, e = db.Exec("INSERT INTO test_payload VALUES(3,?)", []byte("committed-in-wal")); e != nil {
		t.Fatal(e)
	}
	return db, key
}
func newStage(t *testing.T) *Stage {
	t.Helper()
	s, e := NewStage(t.TempDir())
	if e != nil {
		t.Fatal("private stage", e)
	}
	t.Cleanup(func() {
		if e := s.Close(); e != nil {
			t.Errorf("stage close: %v", e)
		}
	})
	return s
}
func snapshot(t *testing.T) (*Stage, []byte, *sql.DB) {
	t.Helper()
	db, key := fixture(t)
	s := newStage(t)
	if e := s.Snapshot(context.Background(), db, key, testLimits()); e != nil {
		t.Fatalf("snapshot: %v", e)
	}
	return s, key, db
}
func create(t *testing.T) (*memStore, *Stage, []byte, Receipt) {
	t.Helper()
	s, m, _ := snapshot(t)
	st := newStore()
	r, e := Create(context.Background(), st, st.scope, s, m, fakeKey(29), testLimits())
	if e != nil {
		t.Fatalf("create: %v", e)
	}
	return st, s, m, r
}
func TestEncryptedMultipartBackupRoundTrip(t *testing.T) {
	st, s, m, r := create(t)
	if len(st.writes) < 10 || !strings.HasSuffix(st.writes[len(st.writes)-1], "-manifest") {
		t.Fatal("multipart/commit last missing")
	}
	for _, o := range st.objects {
		if bytes.Contains(o.data, m) || bytes.Contains(o.data, []byte("SQLite format 3")) || bytes.Contains(o.data, []byte("synthetic credential never actual")) || bytes.Contains(o.data, []byte("synthetic-only.txt")) {
			t.Fatal("plaintext exposed")
		}
	}
	summary, e := InspectManifest(context.Background(), st, st.scope, r, fakeKey(29), testLimits())
	if e != nil || summary.MetadataFiles != 1 || summary.ReferencedFileBytes != 70 || summary.PartCount != len(st.writes)-1 || summary.DatabaseBytes <= int64(testLimits().ChunkBytes) {
		t.Fatalf("catalog summary wrong: %v %v", summary, e)
	}
	out := newStage(t)
	restoredKey, e := Restore(context.Background(), st, st.scope, r, fakeKey(29), out, testLimits())
	if e != nil || !bytes.Equal(m, restoredKey) {
		t.Fatalf("restore: %v", e)
	}
	p, e := out.VerifiedRestorePath()
	if e != nil {
		t.Fatal(e)
	}
	original, e := os.ReadFile(filepath.Join(s.path, snapshotName))
	if e != nil {
		t.Fatal(e)
	}
	restored, e := os.ReadFile(p)
	if e != nil || !bytes.Equal(original, restored) {
		t.Fatal("full bytes mismatch")
	}
	db, e := sql.Open("sqlite", sqliteURI(p, true))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var row string
	if e = db.QueryRow("SELECT payload FROM test_payload WHERE id=3").Scan(&row); e != nil || row != "committed-in-wal" {
		t.Fatal("WAL row missing")
	}
	// Separate second backup retains historical backup/version and no deletion API.
	r2, e := Create(context.Background(), st, st.scope, s, m, fakeKey(29), testLimits())
	if e != nil || r2.ID == r.ID || r2.Ref == r.Ref {
		t.Fatal("separate version failed")
	}
	if _, e = InspectManifest(context.Background(), st, st.scope, r, fakeKey(29), testLimits()); e != nil {
		t.Fatal("old backup lost")
	}
}
func assertNoRestore(t *testing.T, st *memStore, r Receipt, key []byte, s Scope) {
	t.Helper()
	out := newStage(t)
	if k, e := Restore(context.Background(), st, s, r, key, out, testLimits()); e == nil || k != nil {
		t.Fatal("invalid restore accepted")
	}
	if _, e := out.VerifiedRestorePath(); e == nil {
		t.Fatal("invalid stage promoted")
	}
	if _, e := os.Stat(filepath.Join(out.path, restoreName)); !os.IsNotExist(e) {
		t.Fatal("partial plaintext remained")
	}
}
func TestEncryptedMultipartRejectsMissingCorruptAndWrongScopeKey(t *testing.T) {
	st, _, _, r := create(t)
	ctx := context.Background()
	m, e := readManifest(ctx, st, st.scope, r, fakeKey(29), testLimits())
	if e != nil {
		t.Fatal(e)
	}
	defer clear(m.MasterKey)
	assertNoRestore(t, st, r, fakeKey(30), st.scope)
	other := st.scope
	other.PeerID++
	assertNoRestore(t, st, r, fakeKey(29), other)
	other = st.scope
	other.AccountID++
	assertNoRestore(t, st, r, fakeKey(29), other)
	other = st.scope
	other.OwnerID = strings.Repeat("02", 16)
	assertNoRestore(t, st, r, fakeKey(29), other)
	weird := r
	weird.Ref.DocumentID++
	assertNoRestore(t, st, weird, fakeKey(29), st.scope)
	first := m.Parts[0].Ref
	saved := st.objects[first]
	delete(st.objects, first)
	assertNoRestore(t, st, r, fakeKey(29), st.scope)
	st.objects[first] = saved
	wrong := saved
	wrong.data = bytes.Clone(saved.data)
	wrong.data[0] ^= 1
	st.objects[first] = wrong
	assertNoRestore(t, st, r, fakeKey(29), st.scope)
	st.objects[first] = saved
	wrong = saved
	wrong.name = marker(m.ID, 1)
	st.objects[first] = wrong
	assertNoRestore(t, st, r, fakeKey(29), st.scope)
	st.objects[first] = saved
	wrong = saved
	wrong.scope.PeerID++
	st.objects[first] = wrong
	assertNoRestore(t, st, r, fakeKey(29), st.scope)
	st.objects[first] = saved
}
func alteredManifest(t *testing.T, st *memStore, r Receipt, edit func(*manifest)) Receipt {
	t.Helper()
	k := fakeKey(29)
	m, e := readManifest(context.Background(), st, st.scope, r, k, testLimits())
	if e != nil {
		t.Fatal(e)
	}
	edit(&m)
	defer clear(m.MasterKey)
	raw, e := json.Marshal(m)
	if e != nil {
		t.Fatal(e)
	}
	defer clear(raw)
	a, e := aead(k, m.ID, "manifest")
	if e != nil {
		t.Fatal(e)
	}
	sealed, e := encrypt(a, raw, aad(m.ID, st.scope, -1))
	if e != nil {
		t.Fatal(e)
	}
	obj := st.objects[r.Ref]
	obj.data = sealed
	st.objects[r.Ref] = obj
	r.Bytes = len(sealed)
	r.SHA256 = hash(sealed)
	return r
}
func TestAuthenticatedManifestStillRejectsInvalidSequenceHashesCountsKey(t *testing.T) {
	tests := map[string]func(*manifest){
		"sequence":                func(m *manifest) { m.Parts[0], m.Parts[1] = m.Parts[1], m.Parts[0] },
		"duplicate":               func(m *manifest) { m.Parts[1].Ref = m.Parts[0].Ref },
		"length":                  func(m *manifest) { m.Parts[0].Bytes++ },
		"whole hash":              func(m *manifest) { m.SHA256 = strings.Repeat("00", 32) },
		"per-part plaintext hash": func(m *manifest) { m.Parts[0].SHA256 = strings.Repeat("00", 32) },
		"statistics":              func(m *manifest) { m.FileCount++ },
		"original db key":         func(m *manifest) { m.MasterKey = fakeKey(24) },
	}
	st, _, _, r := create(t)
	original := st.objects[r.Ref]
	for name, edit := range tests {
		t.Run(name, func(t *testing.T) {
			st.objects[r.Ref] = original
			rr := alteredManifest(t, st, r, edit)
			assertNoRestore(t, st, rr, fakeKey(29), st.scope)
		})
	}
}
func TestEncryptedMultipartFailedWritesNoManifestNoBlindRetry(t *testing.T) {
	s, m, _ := snapshot(t)
	for _, mode := range []string{"uncertain", "corrupt", "timeout", "switch"} {
		t.Run(mode, func(t *testing.T) {
			st := newStore()
			st.failAt = 2
			st.failMode = mode
			l := testLimits()
			if mode == "timeout" {
				l.CallTimeout = 20 * time.Millisecond
			}
			r, e := Create(context.Background(), st, fakeScope(), s, m, fakeKey(29), l)
			if e == nil || r.ID != "" || st.attempts != 2 {
				t.Fatalf("false success/retry mode %s attempts %d: %v", mode, st.attempts, e)
			}
			for _, n := range st.writes {
				if strings.HasSuffix(n, "-manifest") {
					t.Fatal("partial backup committed")
				}
			}
		})
	}
	st := newStore()
	st.failMode = "not_written"
	st.failAt = 2
	if _, e := Create(context.Background(), st, st.scope, s, m, fakeKey(29), testLimits()); e != nil || st.attempts != len(st.writes)+1 {
		t.Fatal("definite-no-write retry failed")
	}
	// Failure of a manifest send after actual remote commit is uncertain.
	total := len(st.writes)
	st = newStore()
	st.failMode = "uncertain"
	st.failAt = total
	if r, e := Create(context.Background(), st, st.scope, s, m, fakeKey(29), testLimits()); !errors.Is(e, ErrUncertainCommit) || r.ID != "" || st.attempts != total {
		t.Fatal("unknown manifest falsely committed/retried")
	}
}
func TestSQLiteSnapshotWALKeyAndSizeBounds(t *testing.T) {
	db, key := fixture(t)
	s := newStage(t)
	l := testLimits()
	l.DatabaseBytes = 4096
	if e := s.Snapshot(context.Background(), db, key, l); e == nil {
		t.Fatal("oversize snapshot accepted")
	}
	if _, e := os.Stat(filepath.Join(s.path, snapshotName)); !os.IsNotExist(e) {
		t.Fatal("oversize leftover")
	}
	if e := s.Snapshot(context.Background(), db, fakeKey(88), testLimits()); e == nil {
		t.Fatal("wrong master key accepted")
	}
	if _, e := os.Stat(filepath.Join(s.path, snapshotName)); !os.IsNotExist(e) {
		t.Fatal("invalid key snapshot leftover")
	}
	// Database has committed WAL data, not a raw DB copy.
	if e := s.Snapshot(context.Background(), db, key, testLimits()); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Exec("INSERT INTO test_payload VALUES(4,'after-snapshot')"); e != nil {
		t.Fatal(e)
	}
	snap, e := sql.Open("sqlite", sqliteURI(filepath.Join(s.path, snapshotName), true))
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	var n int
	if e = snap.QueryRow("SELECT count(*) FROM test_payload WHERE id=4").Scan(&n); e != nil || n != 0 {
		t.Fatal("source subsequent write leaked")
	}
}
func TestSQLiteSnapshotRejectsForeignKeyAndLegacyPlaintext(t *testing.T) {
	for _, bad := range []string{"INSERT INTO file_parts VALUES(2,999,12,0,50)", "UPDATE settings SET value='synthetic-legacy-plaintext' WHERE key='api_id'"} {
		t.Run(fmt.Sprint(len(bad)), func(t *testing.T) {
			db, key := fixture(t)
			if _, e := db.Exec(bad); e != nil {
				t.Fatal(e)
			}
			s := newStage(t)
			if e := s.Snapshot(context.Background(), db, key, testLimits()); e == nil {
				t.Fatal("invalid db accepted")
			}
		})
	}
}

func TestSQLiteSnapshotConcurrentCommittedTransactions(t *testing.T) {
	db, key := fixture(t)
	db.SetMaxOpenConns(3)
	// Transaction commits the same new payload for both rows; a WAL snapshot
	// must never observe a torn transaction while a separate writer runs.
	if _, e := db.Exec("UPDATE test_payload SET payload='same-initial' WHERE id IN(1,2)"); e != nil {
		t.Fatal(e)
	}
	ready := make(chan struct{})
	stop := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				result <- nil
				return
			default:
			}
			if _, e := db.Exec("UPDATE test_payload SET payload=? WHERE id IN(1,2)", fmt.Sprintf("transaction-%d", i)); e != nil {
				result <- e
				if i == 0 {
					close(ready)
				}
				return
			}
			if i == 0 {
				close(ready)
			}
			time.Sleep(time.Millisecond)
		}
	}()
	<-ready
	s := newStage(t)
	e := s.Snapshot(context.Background(), db, key, testLimits())
	close(stop)
	if writerErr := <-result; writerErr != nil {
		t.Fatal(writerErr)
	}
	if e != nil {
		t.Fatal(e)
	}
	snap, e := sql.Open("sqlite", sqliteURI(filepath.Join(s.path, snapshotName), true))
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	var n int
	if e = snap.QueryRow("SELECT count(DISTINCT payload) FROM test_payload WHERE id IN(1,2)").Scan(&n); e != nil || n != 1 {
		t.Fatal("torn transaction")
	}
}

func TestRecoveryKeyMustBeIndependentAndStrong(t *testing.T) {
	s, m, _ := snapshot(t)
	st := newStore()
	for _, key := range [][]byte{nil, make([]byte, 32), m, []byte("weak-password")} {
		if _, e := Create(context.Background(), st, st.scope, s, m, key, testLimits()); !errors.Is(e, ErrKey) {
			t.Fatal("invalid recovery key accepted")
		}
	}
	if st.attempts != 0 {
		t.Fatal("invalid key caused upload")
	}
	a, e := GenerateRecoveryKey()
	if e != nil || !keyOK(a) {
		t.Fatal("random key failed")
	}
	b, e := GenerateRecoveryKey()
	if e != nil || bytes.Equal(a, b) {
		t.Fatal("duplicate random key")
	}
}

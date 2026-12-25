package vault

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

type fakeDoc struct {
	marker string
	scope  string
	part   Part
	data   []byte
}
type fakeStorage struct {
	mu            sync.Mutex
	scope         string
	docs          map[int]fakeDoc
	next          int
	puts, deletes int
	corrupt       bool
	ambiguous     bool
	finishKnown   bool
	deleteFail    bool
	sendStarted   chan struct{}
	waitCancel    bool
}

func (f *fakeStorage) Scope(ctx context.Context) (string, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.scope == "" {
		return "", ErrStorage
	}
	return f.scope, nil
}
func (f *fakeStorage) Put(ctx context.Context, scope, marker string, r io.Reader, size int64, progress func(int64)) (Part, error) {
	data, e := io.ReadAll(r)
	if e != nil {
		return Part{}, e
	}
	if int64(len(data)) != size {
		return Part{}, ErrIntegrity
	}
	f.mu.Lock()
	f.puts++
	if f.scope != scope {
		f.mu.Unlock()
		return Part{}, ErrStorage
	}
	f.next++
	part := Part{MessageID: f.next, DocumentID: int64(f.next + 123456), Size: size}
	f.docs[part.MessageID] = fakeDoc{marker, scope, part, data}
	started, wait, ambiguous, known := f.sendStarted, f.waitCancel, f.ambiguous, f.finishKnown
	f.mu.Unlock()
	if started != nil {
		close(started)
	}
	if wait {
		<-ctx.Done()
		if known {
			return part, ctx.Err()
		}
		return Part{}, ctx.Err()
	}
	if ambiguous {
		return Part{}, ErrStorage
	}
	if progress != nil {
		progress(size)
	}
	return part, nil
}
func (f *fakeStorage) Fetch(ctx context.Context, scope, marker string, p Part, w io.Writer) error {
	f.mu.Lock()
	d, ok := f.docs[p.MessageID]
	corrupt := f.corrupt
	active := f.scope
	f.mu.Unlock()
	if !ok || active != scope || scope != d.scope || marker != d.marker || p != d.part {
		return ErrIntegrity
	}
	data := append([]byte(nil), d.data...)
	if corrupt && len(data) > 0 {
		data[0] ^= 1
	}
	for len(data) > 0 {
		if e := ctx.Err(); e != nil {
			return e
		}
		n := 7
		if n > len(data) {
			n = len(data)
		}
		if _, e := w.Write(data[:n]); e != nil {
			return e
		}
		data = data[n:]
	}
	return nil
}
func (f *fakeStorage) Delete(ctx context.Context, scope, marker string, p Part) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return e
	}
	d, ok := f.docs[p.MessageID]
	if f.deleteFail || !ok || scope != d.scope || f.scope != scope || marker != d.marker || p != d.part {
		return ErrStorage
	}
	delete(f.docs, p.MessageID)
	f.deletes++
	return nil
}
func fixture(t *testing.T) (*Service, *fakeStorage, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.sqlite")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		"CREATE TABLE settings(key TEXT PRIMARY KEY,value TEXT)",
		"INSERT INTO settings VALUES('admin_username','admin')",
		"CREATE TABLE child_accounts(id INTEGER PRIMARY KEY AUTOINCREMENT,username TEXT UNIQUE)",
		"INSERT INTO child_accounts(username) VALUES('alice'),('bob')",
		"CREATE TABLE files(id INTEGER PRIMARY KEY,message_id INTEGER)",
		"CREATE TABLE file_parts(id INTEGER PRIMARY KEY,message_id INTEGER)",
	} {
		if _, e = db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	f := &fakeStorage{scope: "scope-a", docs: make(map[int]fakeDoc)}
	s, e := New(db, f, filepath.Join(t.TempDir(), "stage"), func(string) (uint64, error) { return 2 << 30, nil })
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, f, db
}
func reserve(t *testing.T, s *Service, user string, size int64) PublicAsset {
	t.Helper()
	a, e := s.Reserve(context.Background(), user, "Ảnh 🎄.bin", "application/octet-stream", size)
	if e != nil {
		t.Fatal(e)
	}
	return a
}
func upload(t *testing.T, s *Service, user string, data []byte) PublicAsset {
	t.Helper()
	a := reserve(t, s, user, int64(len(data)))
	a, e := s.Upload(context.Background(), user, a.ID, bytes.NewReader(data))
	if e != nil {
		t.Fatal(e)
	}
	if a.State != Ready {
		t.Fatalf("state=%s", a.State)
	}
	return a
}
func wantErr(t *testing.T, e, errorWant error) {
	t.Helper()
	if !errors.Is(e, errorWant) {
		t.Fatalf("wanted %v got %v", errorWant, e)
	}
}
func count(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if e := db.QueryRow(q, args...).Scan(&n); e != nil {
		t.Fatal(e)
	}
	return n
}

func TestVaultOwnerIsolationAndNoOrdinaryRecords(t *testing.T) {
	s, f, db := fixture(t)
	ctx := context.Background()
	a := upload(t, s, "alice", []byte("private"))
	for _, owner := range []string{"bob", "admin", "missing"} {
		_, e := s.Get(ctx, owner, a.ID)
		wantErr(t, e, ErrNotFound)
		_, e = s.Prepare(ctx, owner, a.ID)
		wantErr(t, e, ErrNotFound)
		wantErr(t, s.Delete(ctx, owner, a.ID), ErrNotFound)
		wantErr(t, s.Cancel(ctx, owner, a.ID), ErrNotFound)
	}
	list, e := s.List(ctx, "alice")
	if e != nil || len(list) != 1 {
		t.Fatal(list, e)
	}
	list, e = s.List(ctx, "admin")
	if e != nil || len(list) != 0 {
		t.Fatal(list, e)
	}
	if count(t, db, "SELECT COUNT(*) FROM files") != 0 || count(t, db, "SELECT COUNT(*) FROM file_parts") != 0 {
		t.Fatal("ordinary inventory changed")
	}
	j, e := json.Marshal(a)
	if e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{"scope-a", "child:", "marker", "message_id", "document_id"} {
		if bytes.Contains(j, []byte(bad)) {
			t.Fatalf("public metadata leak %s", bad)
		}
	}
	// A newly created child with the same username cannot inherit old content.
	if _, e = db.Exec("DELETE FROM child_accounts WHERE username='alice'"); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO child_accounts(username) VALUES('alice')"); e != nil {
		t.Fatal(e)
	}
	_, e = s.Get(ctx, "alice", a.ID)
	wantErr(t, e, ErrNotFound)
	if f.deletes != 0 || len(f.docs) != 1 {
		t.Fatal("storage changed")
	}
}
func TestVaultAdminGenerationStableAndDifferentNameFailsClosed(t *testing.T) {
	s, _, db := fixture(t)
	ctx := context.Background()
	a := upload(t, s, "admin", []byte("secret"))
	if _, e := s.Get(ctx, "admin", a.ID); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Exec("UPDATE settings SET value='different' WHERE key='admin_username'"); e != nil {
		t.Fatal(e)
	}
	_, e := s.Get(ctx, "different", a.ID)
	wantErr(t, e, ErrNotFound)
}
func TestVaultExactRoundtripAllOutputs(t *testing.T) {
	s, f, _ := fixture(t)
	ctx := context.Background()
	for _, n := range []int{0, 1, 2, 3, 4, 127, 131071, 131072, 131073, 262151} {
		data := make([]byte, n)
		for i := range data {
			data[i] = byte(i*71 + 17)
		}
		a := upload(t, s, "alice", data)
		hash := sha256.Sum256(data)
		if a.SHA != hex.EncodeToString(hash[:]) {
			t.Fatal("sha")
		}
		if a.Name != "Ảnh 🎄.bin" {
			t.Fatal(a.Name)
		}
		for _, format := range []string{"raw", "dataurl", "packet"} {
			p, e := s.Prepare(ctx, "alice", a.ID)
			if e != nil {
				t.Fatal(e)
			}
			var out bytes.Buffer
			e = WriteBase64(ctx, p.Asset, p.File, &out, format)
			p.Close()
			if e != nil {
				t.Fatal(e)
			}
			length, e := OutputLength(a, format)
			if e != nil || length != int64(out.Len()) {
				t.Fatalf("length %d/%d", out.Len(), length)
			}
			code := base64.StdEncoding.EncodeToString(data)
			want := code
			if format == "dataurl" {
				want = "data:application/octet-stream;base64," + code
			} else if format == "packet" {
				want = Header(a) + code + Footer
			}
			if out.String() != want {
				t.Fatalf("bad %s n=%d", format, n)
			}
		}
		if e := s.Delete(ctx, "alice", a.ID); e != nil {
			t.Fatal(e)
		}
	}
	if f.puts != 9 || f.deletes != 9 || len(f.docs) != 0 {
		t.Fatalf("remote put/delete %d/%d", f.puts, f.deletes)
	}
	files, e := os.ReadDir(s.stageDir)
	if e != nil || len(files) != 1 || files[0].Name() != "vault-stage.lock" {
		t.Fatalf("staging retained %v %v", files, e)
	}
}
func TestVaultSizeMismatchAndDiskAdmissionNoSend(t *testing.T) {
	s, f, _ := fixture(t)
	ctx := context.Background()
	_, e := s.Reserve(ctx, "alice", "large", "", MaxBytes+1)
	wantErr(t, e, ErrBadInput)
	a := reserve(t, s, "alice", 3)
	_, e = s.Upload(ctx, "alice", a.ID, strings.NewReader("four"))
	wantErr(t, e, ErrIntegrity)
	old, e := s.Get(ctx, "alice", a.ID)
	if e != nil || old.State != Failed {
		t.Fatal(old, e)
	}
	a = reserve(t, s, "alice", 6)
	_, e = s.Upload(ctx, "alice", a.ID, strings.NewReader("short"))
	wantErr(t, e, ErrIntegrity)
	s.diskFree = func(string) (uint64, error) { return 0, nil }
	a = reserve(t, s, "alice", 1)
	_, e = s.Upload(ctx, "alice", a.ID, strings.NewReader("x"))
	wantErr(t, e, ErrDisk)
	if f.puts != 0 || len(f.docs) != 0 {
		t.Fatal("sent invalid file")
	}
}
func TestVaultCorruptDownloadAndChangedScopeBlocked(t *testing.T) {
	s, f, _ := fixture(t)
	ctx := context.Background()
	a := upload(t, s, "alice", []byte("original"))
	f.corrupt = true
	_, e := s.Prepare(ctx, "alice", a.ID)
	wantErr(t, e, ErrIntegrity)
	f.corrupt = false
	f.scope = "scope-b"
	_, e = s.Prepare(ctx, "alice", a.ID)
	wantErr(t, e, ErrStorage)
	wantErr(t, s.Delete(ctx, "alice", a.ID), ErrStorage)
	if f.deletes != 0 {
		t.Fatal("wrong scope deletion")
	}
	a, e = s.Get(ctx, "alice", a.ID)
	if e != nil || a.State != DeletePending {
		t.Fatal(a, e)
	}
	f.scope = "scope-a"
	if e = s.Delete(ctx, "alice", a.ID); e != nil {
		t.Fatal(e)
	}
}
func TestVaultDeleteChecksOrdinaryReferencesAndRetainsOnFailure(t *testing.T) {
	s, f, db := fixture(t)
	ctx := context.Background()
	a := upload(t, s, "alice", []byte("original"))
	var mid int
	if e := db.QueryRow("SELECT message_id FROM base64_vault_parts WHERE asset_id=?", a.ID).Scan(&mid); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Exec("INSERT INTO files(message_id) VALUES(?)", mid); e != nil {
		t.Fatal(e)
	}
	wantErr(t, s.Delete(ctx, "alice", a.ID), ErrReconcile)
	if f.deletes != 0 {
		t.Fatal("unsafe deletion")
	}
	if _, e := db.Exec("DELETE FROM files"); e != nil {
		t.Fatal(e)
	}
	f.deleteFail = true
	wantErr(t, s.Delete(ctx, "alice", a.ID), ErrStorage)
	a, e := s.Get(ctx, "alice", a.ID)
	if e != nil || a.State != DeletePending {
		t.Fatal(a, e)
	}
	_, e = s.Prepare(ctx, "alice", a.ID)
	wantErr(t, e, ErrConflict)
	f.deleteFail = false
	if e = s.Delete(ctx, "alice", a.ID); e != nil {
		t.Fatal(e)
	}
	if count(t, db, "SELECT COUNT(*) FROM base64_vault_parts") != 0 {
		t.Fatal("part metadata retained")
	}
}
func TestVaultAmbiguousSendAndRestartRetainEvidence(t *testing.T) {
	s, f, db := fixture(t)
	ctx := context.Background()
	a := reserve(t, s, "alice", 3)
	f.ambiguous = true
	_, e := s.Upload(ctx, "alice", a.ID, strings.NewReader("abc"))
	wantErr(t, e, ErrReconcile)
	old, e := s.Get(ctx, "alice", a.ID)
	if e != nil || old.State != Uncertain {
		t.Fatal(old, e)
	}
	wantErr(t, s.Delete(ctx, "alice", a.ID), ErrReconcile)
	if f.deletes != 0 || len(f.docs) != 1 {
		t.Fatal("unknown doc deleted")
	}
	b := reserve(t, s, "alice", 2)
	if _, e = db.Exec("UPDATE base64_vault_assets SET state=? WHERE id=?", Storing, b.ID); e != nil {
		t.Fatal(e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	s2, e := New(db, f, s.stageDir, s.diskFree)
	if e != nil {
		t.Fatal(e)
	}
	defer s2.Close()
	b, e = s2.Get(ctx, "alice", b.ID)
	if e != nil || b.State != Uncertain {
		t.Fatal(b, e)
	}
	wantErr(t, s2.Delete(ctx, "alice", b.ID), ErrReconcile)
}
func TestVaultCancelRetainsKnownRemotePart(t *testing.T) {
	s, f, db := fixture(t)
	ctx := context.Background()
	a := reserve(t, s, "alice", 3)
	f.sendStarted = make(chan struct{})
	f.waitCancel = true
	f.finishKnown = true
	done := make(chan error, 1)
	go func() { _, e := s.Upload(ctx, "alice", a.ID, strings.NewReader("abc")); done <- e }()
	select {
	case <-f.sendStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("send did not start")
	}
	if e := s.Cancel(ctx, "alice", a.ID); e != nil {
		t.Fatal(e)
	}
	select {
	case e := <-done:
		wantErr(t, e, ErrReconcile)
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not terminate")
	}
	if count(t, db, "SELECT COUNT(*) FROM base64_vault_parts WHERE asset_id=?", a.ID) != 1 {
		t.Fatal("known remote reference lost")
	}
	if e := s.Delete(ctx, "alice", a.ID); e != nil {
		t.Fatal(e)
	}
	if f.deletes != 1 {
		t.Fatal("explicit cleanup failed")
	}
}
func TestVaultAtomicReservationAndBoundedQuota(t *testing.T) {
	s, _, db := fixture(t)
	ctx := context.Background()
	out := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { _, e := s.Reserve(ctx, "alice", "x", "", MaxBytes); out <- e }()
	}
	x, y := <-out, <-out
	if (x == nil) == (y == nil) {
		t.Fatalf("expected one success %v %v", x, y)
	}
	if x != nil {
		wantErr(t, x, ErrBusy)
	} else {
		wantErr(t, y, ErrBusy)
	}
	if count(t, db, "SELECT COUNT(*) FROM base64_vault_assets") != 1 {
		t.Fatal("reservation raced")
	}
	list, e := s.List(ctx, "alice")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Cancel(ctx, "alice", list[0].ID); e != nil {
		t.Fatal(e)
	}
	if e = s.Delete(ctx, "alice", list[0].ID); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 10; i++ {
		a := reserve(t, s, "alice", MaxBytes)
		if e = s.Cancel(ctx, "alice", a.ID); e != nil {
			t.Fatal(e)
		}
	}
	_, e = s.Reserve(ctx, "alice", "one more", "", 1)
	wantErr(t, e, ErrLimit)
	if _, e = s.Reserve(ctx, "bob", "one more", "", 1); e != nil {
		t.Fatal("owner quota leaked", e)
	}
}
func TestVaultFilenameHeadersAndWriterFailure(t *testing.T) {
	a := PublicAsset{Name: "../bad\r\nContent-Length:5\u202E.exe", Mime: "text/html\r\nX-Evil:1", Size: 3, SHA: strings.Repeat("0", 64)}
	h := Header(a)
	if strings.Contains(h, "\r") || strings.Contains(h, "X-Evil") || strings.Contains(h, "\u202E") {
		t.Fatal("unsafe metadata")
	}
	if !strings.Contains(h, "type: application/octet-stream\n") {
		t.Fatal(h)
	}
	var out bytes.Buffer
	e := WriteBase64(context.Background(), a, strings.NewReader("ab"), &out, "packet")
	wantErr(t, e, ErrIntegrity)
	if strings.HasSuffix(out.String(), Footer) {
		t.Fatal("success footer after short source")
	}
	if strings.ContainsAny(OutputName(a, "packet"), "/\\\r\n") {
		t.Fatal("unsafe download name")
	}
}

func TestVaultStageLockAndCrashTempCleanup(t *testing.T) {
	s, f, db := fixture(t)
	if _, e := New(db, f, s.stageDir, s.diskFree); !errors.Is(e, ErrBusy) {
		t.Fatalf("second instance lock: %v", e)
	}
	orphan := filepath.Join(s.stageDir, "vault-stage-123456")
	unrelated := filepath.Join(s.stageDir, "unrelated.txt")
	if e := os.WriteFile(orphan, []byte("old temp"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(unrelated, []byte("do not delete"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	s2, e := New(db, f, s.stageDir, s.diskFree)
	if e != nil {
		t.Fatal(e)
	}
	defer s2.Close()
	if _, e = os.Stat(orphan); !os.IsNotExist(e) {
		t.Fatal("known crash staging file retained", e)
	}
	if b, e := os.ReadFile(unrelated); e != nil || string(b) != "do not delete" {
		t.Fatal("unrelated file changed", e)
	}
}

func (f *fakeStorage) Find(ctx context.Context, scope, marker string, size, created int64, expected Part) (Part, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return Part{}, e
	}
	if f.scope != scope {
		return Part{}, ErrReconcile
	}
	var result Part
	count := 0
	for _, d := range f.docs {
		if d.scope == scope && d.marker == marker && d.part.Size == size && (expected.MessageID <= 0 || expected.MessageID == d.part.MessageID) {
			result = d.part
			count++
		}
	}
	if count != 1 {
		return Part{}, ErrReconcile
	}
	return result, nil
}
func TestVaultReconcileExactOriginalKeepsQuotaAndNoRemoteDeletion(t *testing.T) {
	s, f, db := fixture(t)
	ctx := context.Background()
	a := reserve(t, s, "alice", 3)
	f.ambiguous = true
	_, e := s.Upload(ctx, "alice", a.ID, strings.NewReader("abc"))
	wantErr(t, e, ErrReconcile)
	if count(t, db, "SELECT COUNT(*) FROM base64_vault_parts WHERE asset_id=?", a.ID) != 0 {
		t.Fatal("assumed remote ID")
	}
	_, e = s.Reconcile(ctx, "bob", a.ID)
	wantErr(t, e, ErrNotFound)
	_, e = s.Reconcile(ctx, "admin", a.ID)
	wantErr(t, e, ErrNotFound)
	f.corrupt = true
	_, e = s.Reconcile(ctx, "alice", a.ID)
	wantErr(t, e, ErrReconcile)
	old, e := s.Get(ctx, "alice", a.ID)
	if e != nil || old.State != Uncertain || old.Size != 3 {
		t.Fatal(old, e)
	}
	f.corrupt = false
	f.mu.Lock()
	for _, d := range f.docs {
		duplicate := d
		duplicate.part.MessageID = 999
		duplicate.part.DocumentID = 998
		f.docs[999] = duplicate
		break
	}
	f.mu.Unlock()
	_, e = s.Reconcile(ctx, "alice", a.ID)
	wantErr(t, e, ErrReconcile)
	f.mu.Lock()
	delete(f.docs, 999)
	f.mu.Unlock()
	a, e = s.Reconcile(ctx, "alice", a.ID)
	if e != nil || a.State != Ready || a.Size != 3 {
		t.Fatal(a, e)
	}
	if f.deletes != 0 || f.puts != 1 || count(t, db, "SELECT COUNT(*) FROM base64_vault_parts WHERE asset_id=?", a.ID) != 1 {
		t.Fatal("reconcile created/deleted remote data")
	}
	wantErr(t, s.Cancel(ctx, "alice", a.ID), ErrConflict)
	if count(t, db, "SELECT cancel_requested FROM base64_vault_assets WHERE id=?", a.ID) != 0 {
		t.Fatal("ready asset marked cancelled")
	}
	f.deleteFail = true
	wantErr(t, s.Delete(ctx, "alice", a.ID), ErrStorage)
	a, e = s.Reconcile(ctx, "alice", a.ID)
	if e != nil || a.State != DeletePending {
		t.Fatal(a, e)
	}
	f.deleteFail = false
	if e = s.Delete(ctx, "alice", a.ID); e != nil {
		t.Fatal(e)
	}
}
func TestVaultMissingReconciliationNeverReleasesAccounting(t *testing.T) {
	s, f, db := fixture(t)
	ctx := context.Background()
	a := reserve(t, s, "alice", 3)
	f.ambiguous = true
	_, e := s.Upload(ctx, "alice", a.ID, strings.NewReader("abc"))
	wantErr(t, e, ErrReconcile)
	f.mu.Lock()
	clear(f.docs)
	f.mu.Unlock()
	_, e = s.Reconcile(ctx, "alice", a.ID)
	wantErr(t, e, ErrReconcile)
	wantErr(t, s.Delete(ctx, "alice", a.ID), ErrReconcile)
	if count(t, db, "SELECT size FROM base64_vault_assets WHERE id=?", a.ID) != 3 {
		t.Fatal("quota silently released")
	}
}
func TestVaultRejectsStagingSymlinkAndPreexistingForeignDirectory(t *testing.T) {
	root := t.TempDir()
	foreign := filepath.Join(root, "foreign")
	if e := os.Mkdir(foreign, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(foreign, "unrelated.txt"), []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := prepareStageDirectory(foreign); !errors.Is(e, ErrDisk) {
		t.Fatal("accepted foreign directory", e)
	}
	if b, e := os.ReadFile(filepath.Join(foreign, "unrelated.txt")); e != nil || string(b) != "keep" {
		t.Fatal("changed unrelated", e)
	}
	symlink := filepath.Join(root, "link")
	if e := os.Symlink(foreign, symlink); e != nil {
		t.Log("platform does not permit test symlink")
		return
	}
	if _, e := prepareStageDirectory(filepath.Join(symlink, "vault-stage")); !errors.Is(e, ErrDisk) {
		t.Fatal("accepted reparse parent", e)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

type countTailWriter struct {
	n    int64
	tail string
}

func (w *countTailWriter) Write(p []byte) (int, error) {
	n := len(p)
	w.n += int64(n)
	if len(p) > 16 {
		p = p[len(p)-16:]
	}
	w.tail += string(p)
	if len(w.tail) > 16 {
		w.tail = w.tail[len(w.tail)-16:]
	}
	return n, nil
}
func TestVaultExact50MiBStreamingLength(t *testing.T) {
	a := PublicAsset{Name: "bound.bin", Mime: "application/octet-stream", Size: MaxBytes, SHA: strings.Repeat("0", 64)}
	var w countTailWriter
	if e := WriteBase64(context.Background(), a, io.LimitReader(zeroReader{}, MaxBytes), &w, "raw"); e != nil {
		t.Fatal(e)
	}
	want, e := OutputLength(a, "raw")
	if e != nil || w.n != want || !strings.HasSuffix(w.tail, "=") || strings.HasSuffix(w.tail, "==") {
		t.Fatalf("bad exact limit size/padding %d %d %q", w.n, want, w.tail)
	}
}
func TestVaultWindowsJunctionFixture(t *testing.T) {
	path := os.Getenv("VAULT_TEST_REPARSE")
	if path == "" {
		t.Skip("no explicit junction fixture")
	}
	if _, e := prepareStageDirectory(path); !errors.Is(e, ErrDisk) {
		t.Fatal("accepted staging junction itself", e)
	}
	if _, e := prepareStageDirectory(filepath.Join(path, "vault-stage")); !errors.Is(e, ErrDisk) {
		t.Fatal("accepted Windows reparse directory", e)
	}
}

func TestVaultRejectsReplacedStageDirectory(t *testing.T) {
	s, _, _ := fixture(t)
	renamed := s.stageDir + "-old"
	if e := os.Rename(s.stageDir, renamed); e != nil {
		t.Log("platform prevented rename of locked directory")
		return
	}
	if e := os.Mkdir(s.stageDir, 0700); e != nil {
		t.Fatal(e)
	}
	if f, e := s.stage(); !errors.Is(e, ErrDisk) {
		if f != nil {
			dropStage(f)
		}
		t.Fatal("accepted replaced stage directory", e)
	}
}

type diagnosticFixtureStorage struct{ *fakeStorage }

func (s *diagnosticFixtureStorage) Find(ctx context.Context, scope, marker string, size, created int64, prior Part) (Part, error) {
	return Part{}, WithDiagnostic(ErrReconcile, "mime_mismatch")
}
func TestVaultDiagnosticOnlyOwnedKnownReference(t *testing.T) {
	s, f, db := fixture(t)
	ctx := context.Background()
	a := reserve(t, s, "alice", 3)
	f.ambiguous = true
	if _, e := s.Upload(ctx, "alice", a.ID, strings.NewReader("abc")); !errors.Is(e, ErrReconcile) {
		t.Fatal("missing uncertain state")
	}
	s.storage = &diagnosticFixtureStorage{f}
	if _, e := s.Reconcile(ctx, "alice", a.ID); !errors.Is(e, ErrReconcile) || DiagnosticFrom(e) != "" {
		t.Fatal("unknown reference leaked diagnostic")
	}
	var scope string
	if e := db.QueryRow("SELECT storage_scope FROM base64_vault_assets WHERE id=?", a.ID).Scan(&scope); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Exec("INSERT INTO base64_vault_parts(asset_id,part_index,storage_scope,message_id,document_id,size) VALUES(?,0,?,1,0,3)", a.ID, scope); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Reconcile(ctx, "alice", a.ID); !errors.Is(e, ErrReconcile) || DiagnosticFrom(e) != "mime_mismatch" {
		t.Fatal("owned known reference lacks safe diagnostic")
	}
	if _, e := s.Reconcile(ctx, "bob", a.ID); DiagnosticFrom(e) != "" || !errors.Is(e, ErrNotFound) {
		t.Fatal("foreign owner learned a diagnostic")
	}
	f.scope = "other-scope"
	if _, e := s.Reconcile(ctx, "alice", a.ID); DiagnosticFrom(e) != "scope_mismatch" {
		t.Fatal("scope mismatch diagnostic missing")
	}
	got, e := s.Get(ctx, "alice", a.ID)
	if e != nil || got.State != Uncertain || f.puts != 1 || f.deletes != 0 {
		t.Fatal("reconciliation changed uncertain state or contacted send/delete")
	}
	if code := DiagnosticFrom(WithDiagnostic(ErrReconcile, "private remote string")); code != "" {
		t.Fatal("untrusted reason escaped allowlist")
	}
	if e := WithDiagnostic(errors.New("private error"), "mime_mismatch"); e.Error() != ErrReconcile.Error() {
		t.Fatal("untrusted error leaked")
	}
}

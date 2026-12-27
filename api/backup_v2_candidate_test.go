package api

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"telecloud/backupv2"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func backupTestKey(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }
func setupBackupCandidate(t *testing.T, available bool, source *sql.DB, storage func(context.Context, string) (backupv2.Store, error)) (*SecureBackupService, *gin.Engine) {
	t.Helper()
	control, e := backupv2.OpenControl(t.TempDir(), backupTestKey(90))
	if e != nil {
		t.Fatal(e)
	}
	l := backupv2.DefaultLimits()
	l.ChunkBytes = 64 << 10
	l.DatabaseBytes = 4 << 20
	l.Timeout = 60 * time.Second
	l.CallTimeout = 3 * time.Second
	if storage == nil {
		storage = func(context.Context, string) (backupv2.Store, error) { return nil, backupv2.ErrScope }
	}
	s, e := NewSecureBackupService(context.Background(), SecureBackupOptions{Control: control, StageParent: t.TempDir(), Source: func() *sql.DB { return source }, MasterKey: func() ([]byte, error) { return backupTestKey(19), nil }, Storage: storage, AcquireLease: testSyntheticPermit, Admitted: func() bool { return true }, Limits: l, TransfersApproved: available, SiteOrigin: "http://localhost:8197"})
	if e != nil {
		_ = control.Close()
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = s.Close() })
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api")
	registerSecureBackupRoutes(g, s, func(c *gin.Context) bool { return c.GetHeader("X-Synthetic-Admin") == "yes" })
	return s, r
}
func requestBackup(t *testing.T, r *gin.Engine, method, path, body string, admin, csrf, origin bool, status int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://localhost:8197/api/settings/backup-v2"+path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if admin {
		req.Header.Set("X-Synthetic-Admin", "yes")
	}
	if csrf {
		req.Header.Set(csrfHeaderName, "synthetic-csrf")
		req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "synthetic-csrf"})
	}
	if origin {
		req.Header.Set("Origin", "http://localhost:8197")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("%s %s: status got %d want %d", method, path, w.Code, status)
	}
	if w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("missing no-store")
	}
	return w
}
func configureCandidate(t *testing.T, r *gin.Engine) {
	t.Helper()
	key := hex.EncodeToString(backupTestKey(29))
	requestBackup(t, r, "POST", "/key/configure", `{"key":"`+key+`","saved":true}`, true, true, true, 200)
	requestBackup(t, r, "POST", "/key/confirm", `{"key":"`+key+`"}`, true, true, true, 200)
}
func TestSecureBackupCandidateAdminCSRFOriginAndKeySecrets(t *testing.T) {
	s, r := setupBackupCandidate(t, false, nil, nil)
	key := hex.EncodeToString(backupTestKey(29))
	payload := `{"key":"` + key + `","saved":true}`
	requestBackup(t, r, "POST", "/key/configure", payload, false, true, true, 403)
	requestBackup(t, r, "POST", "/key/configure", payload, true, false, true, 403)
	requestBackup(t, r, "POST", "/key/configure", payload, true, true, false, 403)
	requestBackup(t, r, "POST", "/key/configure", `{"key":"`+strings.Repeat("a", 600)+`","saved":true}`, true, true, true, 400)
	k, e := s.opt.Control.KeyStatus(context.Background())
	if e != nil || k.Configured {
		t.Fatal("blocked request configured key")
	}
	// A cookie-less Basic auth path is not a backup admin session.
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/", nil)
	c.Set("is_admin", true)
	if actualBackupAdmin(c) {
		t.Fatal("anonymous admin accepted")
	}
	req := httptest.NewRequest("POST", "http://localhost:8197/api/settings/backup-v2/key/configure", strings.NewReader(payload))
	req.RemoteAddr = "203.0.113.1:1234"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Synthetic-Admin", "yes")
	req.Header.Set("Origin", "http://localhost:8197")
	req.Header.Set(csrfHeaderName, "synthetic-csrf")
	req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "synthetic-csrf"})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal("non-loopback plaintext accepted")
	}
	w = requestBackup(t, r, "POST", "/key/configure", payload, true, true, true, 200)
	if strings.Contains(w.Body.String(), key) {
		t.Fatal("key echoed")
	}
	requestBackup(t, r, "POST", "/key/confirm", `{"key":"`+hex.EncodeToString(backupTestKey(30))+`"}`, true, true, true, 400)
	requestBackup(t, r, "POST", "/key/confirm", `{"key":"`+key+`"}`, true, true, true, 200)
	w = requestBackup(t, r, "GET", "/status", "", true, false, false, 200)
	if strings.Contains(w.Body.String(), key) || !strings.Contains(w.Body.String(), `"verified":true`) || !strings.Contains(w.Body.String(), `"available":false`) {
		t.Fatal("status incorrect or secret leaked")
	}
	requestBackup(t, r, "POST", "/automatic", `{"enabled":true}`, true, true, true, 409)
	requestBackup(t, r, "POST", "/start", "", true, true, true, 409)
}

type apiFakeObject struct {
	name  string
	data  []byte
	scope backupv2.Scope
	ref   backupv2.Ref
}
type apiFakeStore struct {
	scope   backupv2.Scope
	counter int64
	objects map[backupv2.Ref]apiFakeObject
}

func (s *apiFakeStore) CurrentScope(ctx context.Context) (backupv2.Scope, error) {
	return s.scope, ctx.Err()
}
func (s *apiFakeStore) Put(ctx context.Context, scope backupv2.Scope, name string, data []byte) (backupv2.Ref, error) {
	if scope != s.scope || ctx.Err() != nil {
		return backupv2.Ref{}, backupv2.ErrScope
	}
	s.counter++
	r := backupv2.Ref{MessageID: s.counter, DocumentID: 1000 + s.counter}
	s.objects[r] = apiFakeObject{name, bytes.Clone(data), scope, r}
	return r, nil
}
func (s *apiFakeStore) Get(ctx context.Context, scope backupv2.Scope, r backupv2.Ref, name string, n int) ([]byte, error) {
	o, ok := s.objects[r]
	if ctx.Err() != nil || !ok || o.scope != scope || o.name != name || o.ref != r || len(o.data) != n {
		return nil, backupv2.ErrIntegrity
	}
	return bytes.Clone(o.data), nil
}
func syntheticAPISource(t *testing.T) *sql.DB {
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "fixture.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	ddl := `CREATE TABLE settings(key TEXT PRIMARY KEY,value TEXT NOT NULL);
 CREATE TABLE schema_version(id TEXT PRIMARY KEY,version INTEGER);INSERT INTO schema_version VALUES('encryption',1);
 CREATE TABLE tg_sessions(session_id TEXT PRIMARY KEY,data BLOB NOT NULL);
 CREATE TABLE files(id INTEGER PRIMARY KEY,filename TEXT,path TEXT,owner TEXT,message_id INTEGER,size INTEGER,is_folder INTEGER,deleted_at TEXT);
 CREATE TABLE file_parts(id INTEGER PRIMARY KEY,file_id INTEGER REFERENCES files(id),message_id INTEGER,part_index INTEGER,size INTEGER);
 CREATE TABLE child_accounts(username TEXT,password_hash TEXT);CREATE TABLE sessions(token TEXT,username TEXT,expires_at TEXT);
 CREATE TABLE upload_tasks(id TEXT,owner TEXT);
 INSERT INTO files VALUES(1,'synthetic.txt','/','fixture',10,70,0,NULL);
 INSERT INTO file_parts VALUES(1,1,10,0,70);
 CREATE TABLE fake_data(payload BLOB);INSERT INTO fake_data VALUES(zeroblob(140000));`
	if _, e = db.Exec(ddl); e != nil {
		t.Fatal(e)
	}
	b, e := aes.NewCipher(backupTestKey(19))
	if e != nil {
		t.Fatal(e)
	}
	a, e := cipher.NewGCM(b)
	if e != nil {
		t.Fatal(e)
	}
	nonce := make([]byte, a.NonceSize())
	if _, e = io.ReadFull(rand.Reader, nonce); e != nil {
		t.Fatal(e)
	}
	enc := a.Seal(nonce, nonce, []byte("fake-api-credential"), nil)
	if _, e = db.Exec("INSERT INTO settings VALUES('api_id',?)", "enc:v1:"+base64.RawStdEncoding.EncodeToString(enc)); e != nil {
		t.Fatal(e)
	}
	return db
}
func waitCandidate(t *testing.T, r *gin.Engine) map[string]any {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		w := requestBackup(t, r, "GET", "/status", "", true, false, false, 200)
		var s map[string]any
		if e := json.Unmarshal(w.Body.Bytes(), &s); e != nil {
			t.Fatal(e)
		}
		if s["busy"] == false {
			return s
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("candidate timeout")
	return nil
}
func TestSecureBackupCandidateAcceptedDurableCatalogPreview(t *testing.T) {
	src := syntheticAPISource(t)
	var st *apiFakeStore
	_, r := setupBackupCandidate(t, true, src, func(ctx context.Context, owner string) (backupv2.Store, error) {
		if st == nil {
			st = &apiFakeStore{scope: backupv2.Scope{OwnerID: owner, AccountID: 1, PeerKind: "self", PeerID: 1}, objects: map[backupv2.Ref]apiFakeObject{}}
		}
		return st, nil
	})
	configureCandidate(t, r)
	w := requestBackup(t, r, "POST", "/start", "", true, true, true, 202)
	var accepted struct {
		ID string `json:"job_id"`
	}
	if e := json.Unmarshal(w.Body.Bytes(), &accepted); e != nil || len(accepted.ID) != 32 {
		t.Fatal("durable ID missing")
	}
	status := waitCandidate(t, r)
	if status["outcome"] != "verified" {
		t.Fatal("backup not verified")
	}
	w = requestBackup(t, r, "GET", "/catalog", "", true, false, false, 200)
	var cat struct{ Items []backupv2.CatalogEntry }
	if e := json.Unmarshal(w.Body.Bytes(), &cat); e != nil || len(cat.Items) != 1 || cat.Items[0].ID != accepted.ID || cat.Items[0].Summary == nil || cat.Items[0].Summary.MetadataFiles != 1 {
		t.Fatal("catalog not committed")
	}
	requestBackup(t, r, "POST", "/"+accepted.ID+"/preview", "", true, true, true, 202)
	status = waitCandidate(t, r)
	if status["outcome"] != "verified" || status["action"] != "preview" {
		t.Fatal("restore validation not verified")
	}
	w = requestBackup(t, r, "POST", "/"+accepted.ID+"/locator", "", true, true, true, 200)
	if strings.Contains(w.Body.String(), hex.EncodeToString(backupTestKey(29))) || strings.Contains(w.Body.String(), "MasterKey") {
		t.Fatal("key in locator")
	}
	if w.Header().Get("Content-Disposition") == "" {
		t.Fatal("locator not download")
	}
}

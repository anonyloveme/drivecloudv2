package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"telecloud/config"
	"telecloud/database"
)

type requestLimitFixture struct {
	t          *testing.T
	r          *gin.Engine
	alice, bob string
}

func newRequestLimitFixture(t *testing.T) requestLimitFixture {
	t.Helper()
	dir := t.TempDir()
	if err := database.InitDB("sqlite", filepath.Join(dir, "fixture.db"), ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })
	requestRates = newPublicRateLimiter()
	requestLinkRates = newPublicRateLimiter()
	requestPasswords = newPublicRateLimiter()
	requestVerifyLinkRates = newPublicRateLimiter()
	requestMetaRates = newPublicRateLimiter()
	if err := database.SetSetting("admin_username", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.DB.Exec("INSERT INTO files(id,filename,path,owner,is_folder) VALUES(1,'drop','/','alice',1),(2,'drop','/bob','bob',1)"); err != nil {
		t.Fatal(err)
	}
	alice, err := database.CreateSession("alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := database.CreateSession("bob")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(&config.Config{TempDir: filepath.Join(dir, "temp")}, nil, nil, nil)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	g := r.Group("/api", authMiddleware(), csrfMiddleware())
	g.POST("/folders/:id/file-requests", h.handleCreateFileRequest)
	g.GET("/folders/:id/file-requests", h.handleListFileRequests)
	g.PATCH("/file-requests/:token", h.handleEditFileRequest)
	g.DELETE("/file-requests/:token", h.handleRevokeFileRequest)
	r.GET("/r/:token/meta", h.handleFileRequestMeta)
	r.POST("/r/:token/verify", h.handleVerifyFileRequest)
	fake := func(_ context.Context, _, name, _, _, _ string, _ *config.Config, _ string, guard func(*database.WrappedTx) error) (int64, string, error) {
		tx, err := database.DB.Beginx()
		if err != nil {
			return 0, "", err
		}
		defer tx.Rollback()
		if err := guard(tx); err != nil {
			return 0, "", err
		}
		return 1, name, tx.Commit()
	}
	r.POST("/r/:token/upload", func(c *gin.Context) { h.fileRequestUpload(c, true, fake) })
	return requestLimitFixture{t, r, alice, bob}
}
func (f requestLimitFixture) do(method, uri, body, login, guest string, csrf bool, want int) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(method, uri, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if strings.Contains(uri, "/upload?") {
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("X-File-Request-Upload", "1")
	}
	if guest != "" {
		req.Header.Set("X-File-Request-Session", guest)
	}
	if login != "" {
		req.AddCookie(&http.Cookie{Name: "session_token", Value: login})
		if csrf {
			req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "fixture"})
			req.Header.Set(csrfHeaderName, "fixture")
		}
	}
	req.RemoteAddr = "192.0.2.1:12345"
	w := httptest.NewRecorder()
	f.r.ServeHTTP(w, req)
	if w.Code != want {
		f.t.Fatalf("%s %s code=%d want=%d response=%s", method, uri, w.Code, want, w.Body.String())
	}
	return w
}

type requestLimitReply struct {
	Token     string `json:"token"`
	Expires   int64  `json:"expires_unix"`
	Never     bool   `json:"never_expires"`
	Unlimited bool   `json:"unlimited_total"`
	Total     int64  `json:"max_total_bytes"`
	Used      int64  `json:"used_bytes"`
	PerFile   int64  `json:"max_file_bytes"`
	Attempts  int64  `json:"max_upload_attempts"`
}

func decodeLimitReply(t *testing.T, w *httptest.ResponseRecorder) requestLimitReply {
	t.Helper()
	var v requestLimitReply
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}
func (f requestLimitFixture) create(body string) requestLimitReply {
	f.t.Helper()
	return decodeLimitReply(f.t, f.do("POST", "/api/folders/1/file-requests", body, f.alice, "", true, 201))
}
func (f requestLimitFixture) exec(q string, args ...interface{}) {
	f.t.Helper()
	if _, err := database.DB.Exec(q, args...); err != nil {
		f.t.Fatal(err)
	}
}
func (f requestLimitFixture) row(token string) fileRequest {
	f.t.Helper()
	var r fileRequest
	if err := database.DB.Get(&r, "SELECT * FROM file_requests WHERE token=?", token); err != nil {
		f.t.Fatal(err)
	}
	return r
}
func TestFileRequestQuotaDefaultsPresetsLegacyAndOverflow(t *testing.T) {
	f := newRequestLimitFixture(t)
	before := time.Now().Unix()
	d := f.create("{}")
	if !d.Unlimited || d.Total != 0 || d.Never || d.Expires < before+72*3600 || d.Expires > time.Now().Unix()+72*3600 || d.PerFile != requestFileMax || d.Attempts != requestAttemptMax {
		t.Fatalf("bad defaults: %+v", d)
	}
	public := f.do("GET", "/r/"+d.Token+"/meta", "", "", "", false, 200)
	meta := decodeLimitReply(t, public)
	if !meta.Unlimited || meta.Total != 0 || meta.Never || meta.Expires != d.Expires || meta.PerFile != requestFileMax || meta.Attempts != requestAttemptMax || strings.Contains(public.Body.String(), d.Token) {
		t.Fatal("incorrect guest limits or capability leak")
	}
	for _, mib := range []int64{1024, 2048, 5120, 777, requestMaxMiB} {
		got := f.create(fmt.Sprintf(`{"hours":24,"max_mib":%d}`, mib))
		if got.Unlimited || got.Total != mib<<20 || got.PerFile != requestFileMax || got.Never {
			t.Fatalf("preset/custom cap failed %d: %+v", mib, got)
		}
	}
	legacy := f.create(`{"hours":12,"max_mib":1,"max_file_mib":1}`)
	if legacy.Unlimited || legacy.Total != 1<<20 || legacy.PerFile != 1<<20 {
		t.Fatal("old bounded link semantics changed")
	}
	small := f.create(`{"max_mib":1}`)
	if small.PerFile != 1<<20 {
		t.Fatal("default max file exceeds cap")
	}
	for _, body := range []string{
		`{"hours":-1}`, `{"hours":721}`, `{"max_mib":-1}`, fmt.Sprintf(`{"max_mib":%d}`, requestMaxMiB+1),
		`{"max_mib":9223372036854775808}`, `{"max_file_mib":51}`, `{"max_mib":1,"max_file_mib":2}`, `{"max_file_mib":0}`,
	} {
		f.do("POST", "/api/folders/1/file-requests", body, f.alice, "", true, 400)
	}
}
func TestFileRequestExpiryEditSameTokenAndNoReactivation(t *testing.T) {
	f := newRequestLimitFixture(t)
	d := f.create(`{"password":"fixture-password","hours":72,"max_mib":1024}`)
	f.exec("UPDATE file_requests SET used_bytes=? WHERE token=?", 12345, d.Token)
	f.exec("INSERT INTO file_request_attempts(token,attempts) VALUES(?,9)", d.Token)
	old := f.row(d.Token)
	endpoint := "/api/file-requests/" + d.Token
	f.do("PATCH", endpoint, `{"hours":0}`, "", "", false, 401)
	f.do("PATCH", endpoint, `{"hours":0}`, f.bob, "", true, 404)
	f.do("PATCH", endpoint, `{"hours":0}`, f.alice, "", false, 403)
	for _, body := range []string{`{}`, `{"hours":1}`, `{"hours":-1}`, `{"hours":721}`} {
		f.do("PATCH", endpoint, body, f.alice, "", true, 400)
	}
	for _, hours := range []int64{24, 72, 168, 720, 0} {
		start := time.Now().Unix()
		got := decodeLimitReply(t, f.do("PATCH", endpoint, fmt.Sprintf(`{"hours":%d,"max_mib":0}`, hours), f.alice, "", true, 200))
		if got.Token != d.Token || got.Total != old.MaxBytes || got.Unlimited || got.Used != old.Used || got.PerFile != old.MaxFileBytes || got.Never != (hours == 0) {
			t.Fatalf("edit changed capability or limits: %+v", got)
		}
		if hours == 0 && got.Expires != 0 || hours > 0 && (got.Expires < start+hours*3600 || got.Expires > time.Now().Unix()+hours*3600) {
			t.Fatal("edit expiry incorrect")
		}
	}
	current := f.row(d.Token)
	if current.PasswordHash != old.PasswordHash || current.Expires != 0 || current.Owner != old.Owner || current.FolderPath != old.FolderPath {
		t.Fatal("edit altered authorization")
	}
	var attempts int64
	if e := database.DB.Get(&attempts, "SELECT attempts FROM file_request_attempts WHERE token=?", d.Token); e != nil || attempts != 9 {
		t.Fatal("edition reset attempt cap", e)
	}
	list := f.do("GET", "/api/folders/1/file-requests", "", f.alice, "", true, 200)
	var rows []requestLimitReply
	if e := json.Unmarshal(list.Body.Bytes(), &rows); e != nil || len(rows) != 1 || rows[0].Token != d.Token || !rows[0].Never {
		t.Fatal("never link not listed")
	}
	meta := decodeLimitReply(t, f.do("GET", "/r/"+d.Token+"/meta", "", "", "", false, 200))
	if !meta.Never || meta.Expires != 0 {
		t.Fatal("never meta not active")
	}
	// Revoke never-expiring link and never allow edit to reactivate it.
	f.do("DELETE", endpoint, "", f.alice, "", true, 204)
	f.do("PATCH", endpoint, `{"hours":0}`, f.alice, "", true, 404)
	f.do("GET", "/r/"+d.Token+"/meta", "", "", "", false, 404)
	expired := f.create("{}")
	f.exec("UPDATE file_requests SET expires_unix=? WHERE token=?", time.Now().Unix()-1, expired.Token)
	f.do("PATCH", "/api/file-requests/"+expired.Token, `{"hours":0}`, f.alice, "", true, 404)
	f.do("GET", "/r/"+expired.Token+"/meta", "", "", "", false, 404)
	moved := f.create(`{"hours":0}`)
	f.exec("UPDATE files SET filename='moved' WHERE id=1")
	f.do("PATCH", "/api/file-requests/"+moved.Token, `{"hours":168}`, f.alice, "", true, 404)
	f.do("GET", "/r/"+moved.Token+"/meta", "", "", "", false, 404)
}
func TestFileRequestNeverSessionAndCurrentFinalization(t *testing.T) {
	f := newRequestLimitFixture(t)
	d := f.create(`{"hours":0,"password":"fixture-password"}`)
	verified := f.do("POST", "/r/"+d.Token+"/verify", `{"password":"fixture-password"}`, "", "", false, 200)
	var session map[string]string
	if err := json.Unmarshal(verified.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	token := session["session"]
	var expires time.Time
	if err := database.DB.Get(&expires, "SELECT expires_at FROM share_sessions WHERE token=?", token); err != nil {
		t.Fatal(err)
	}
	if !expires.After(time.Now().Add(50*time.Minute)) || expires.After(time.Now().Add(time.Hour)) {
		t.Fatal("never-expiring link incorrectly lengthens guest session")
	}
	f.do("POST", "/r/"+d.Token+"/upload?filename=qa.txt", "x", "", token, false, 201)
	if f.row(d.Token).Used != 1 {
		t.Fatal("unlimited link does not track reservations")
	}
	// Latest expiry wins even if finalization holds stale original metadata.
	f.do("PATCH", "/api/file-requests/"+d.Token, `{"hours":24}`, f.alice, "", true, 200)
	staleRow := f.row(d.Token)
	staleRow.Expires = time.Now().Unix() - 1
	f.do("PATCH", "/api/file-requests/"+d.Token, `{"hours":0}`, f.alice, "", true, 200)
	check := func(r fileRequest, s string, want bool) {
		tx, err := database.DB.Beginx()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		ok := requestGuard(r, s)(tx) == nil
		if ok != want {
			t.Fatal("guard did not use current expiry and session")
		}
	}
	check(staleRow, token, true)
	f.exec("UPDATE file_requests SET expires_unix=? WHERE token=?", time.Now().Unix()-1, d.Token)
	staleRow.Expires = 0
	check(staleRow, token, false)
	f.do("POST", "/r/"+d.Token+"/upload?filename=qa.txt", "x", "", token, false, 404)
	// A finite short lifetime bounds password-session validity.
	short := f.create(`{"password":"fixture-password","hours":24}`)
	shortExpiry := time.Now().Add(10 * time.Minute).Unix()
	f.exec("UPDATE file_requests SET expires_unix=? WHERE token=?", shortExpiry, short.Token)
	shortVerified := f.do("POST", "/r/"+short.Token+"/verify", `{"password":"fixture-password"}`, "", "", false, 200)
	if err := json.Unmarshal(shortVerified.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if err := database.DB.Get(&expires, "SELECT expires_at FROM share_sessions WHERE token=?", session["session"]); err != nil {
		t.Fatal(err)
	}
	if expires.Unix() != shortExpiry {
		t.Fatal("finite link session is not clamped")
	}
}
func TestFileRequestUnlimitedReservationOverflowAndAttemptCeiling(t *testing.T) {
	f := newRequestLimitFixture(t)
	d := f.create(`{"hours":0}`)
	now := time.Now()
	f.exec("UPDATE file_requests SET used_bytes=? WHERE token=?", requestMaxInt64-2, d.Token)
	if e := reserveFileRequestAttempt(d.Token, 2, now); e != nil {
		t.Fatal(e)
	}
	if e := reserveFileRequestAttempt(d.Token, 1, now); !errors.Is(e, errFileRequestQuota) {
		t.Fatal("signed overflow was accepted", e)
	}
	var usage int64
	var kind string
	if e := database.DB.Get(&usage, "SELECT used_bytes FROM file_requests WHERE token=?", d.Token); e != nil || usage != requestMaxInt64 {
		t.Fatal("usage counter overflowed", e)
	}
	if e := database.DB.Get(&kind, "SELECT typeof(used_bytes) FROM file_requests WHERE token=?", d.Token); e != nil || kind != "integer" {
		t.Fatal("usage counter converted to floating point", e)
	}
	f.exec("UPDATE file_requests SET used_bytes=0 WHERE token=?", d.Token)
	f.exec("UPDATE file_request_attempts SET attempts=? WHERE token=?", requestAttemptMax-1, d.Token)
	out := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { out <- reserveFileRequestAttempt(d.Token, 10, now) }()
	}
	a, b := <-out, <-out
	if !((a == nil && errors.Is(b, errFileRequestQuota)) || (b == nil && errors.Is(a, errFileRequestQuota))) {
		t.Fatalf("unlimited attempt ceiling failed %v/%v", a, b)
	}
	if f.row(d.Token).Used != 10 {
		t.Fatal("denied attempt did not roll back usage")
	}
	other := f.create(`{"hours":0,"max_mib":1,"max_file_mib":1}`)
	f.exec("UPDATE file_requests SET used_bytes=? WHERE token=?", (1<<20)-1, other.Token)
	if e := reserveFileRequestAttempt(other.Token, 1, now); e != nil {
		t.Fatal(e)
	}
	if e := reserveFileRequestAttempt(other.Token, 1, now); !errors.Is(e, errFileRequestQuota) {
		t.Fatal("bounded legacy ceiling bypass", e)
	}
	for _, bad := range []int64{0, -1, requestFileMax + 1} {
		if e := reserveFileRequestAttempt(other.Token, bad, now); !errors.Is(e, errFileRequestQuota) {
			t.Fatal("invalid length accepted", e)
		}
	}
	neg := f.create("{}")
	f.exec("UPDATE file_requests SET used_bytes=-1 WHERE token=?", neg.Token)
	if e := reserveFileRequestAttempt(neg.Token, 1, now); !errors.Is(e, errFileRequestQuota) {
		t.Fatal("negative counter accepted", e)
	}
}

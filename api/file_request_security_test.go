package api

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"telecloud/config"
	"telecloud/database"
	"testing"
	"time"
)

func TestFileRequestAdversarialNames(t *testing.T) {
	for _, name := range []string{"../x", "..\\x", "a/b", "a\\b", "a:b", "x\".txt", "<x>.html", "a\r\nb", "a\u202Etxt", "a\u200B.txt", "a.", " a", "x ", ".", "..", strings.Repeat("x", 201)} {
		if validRequestName(name) {
			t.Errorf("accepted unsafe filename %q", name)
		}
	}
	for _, name := range []string{"Ảnh cưới 2026.jpg", "a (1).txt", "report.pdf", "資料.txt"} {
		if !validRequestName(name) {
			t.Errorf("rejected safe filename %q", name)
		}
	}
}
func TestFileRequestAttemptCeilingTransactional(t *testing.T) {
	if err := database.InitDB("sqlite", filepath.Join(t.TempDir(), "fixture.db"), ""); err != nil {
		t.Fatal(err)
	}
	defer database.CloseDB()
	now := time.Now()
	for _, token := range []string{"fixture", "other"} {
		if _, e := database.DB.Exec("INSERT INTO file_requests(token,folder_id,owner,folder_path,password_hash,expires_unix,max_bytes,max_file_bytes) VALUES(?,1,'fixture','/fixture','',?,1000000,1000)", token, now.Add(time.Hour).Unix()); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := database.DB.Exec("INSERT INTO file_request_attempts(token,attempts) VALUES('fixture',?)", requestAttemptMax-1); e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	out := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); out <- reserveFileRequestAttempt("fixture", 1, now) }()
	}
	wg.Wait()
	close(out)
	ok, blocked := 0, 0
	for e := range out {
		if e == nil {
			ok++
		} else if errors.Is(e, errFileRequestQuota) {
			blocked++
		} else {
			t.Fatal(e)
		}
	}
	if ok != 1 || blocked != 1 {
		t.Fatalf("attempt ceiling: %d passed %d blocked", ok, blocked)
	}
	var used, attempts int64
	database.DB.Get(&used, "SELECT used_bytes FROM file_requests WHERE token='fixture'")
	database.DB.Get(&attempts, "SELECT attempts FROM file_request_attempts WHERE token='fixture'")
	if used != 1 || attempts != requestAttemptMax {
		t.Fatalf("quota rollback failed: %d/%d", used, attempts)
	}
	if e := reserveFileRequestAttempt("other", 1, now); e != nil {
		t.Fatal("different link blocked", e)
	}
}
func TestFileRequestLogRedaction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(old)
	r := gin.New()
	r.Use(redactedRequestLogger(), redactedRecovery())
	r.POST("/r/:token/upload", func(c *gin.Context) { panic("fixture panic secret") })
	for _, url := range []string{"/r/fixture-capability/upload?filename=fixture-private", "/r/fixture-capability/unknown?filename=fixture-private"} {
		req := httptest.NewRequest(http.MethodPost, url, nil)
		req.Header.Set("X-File-Request-Session", "fixture-credential")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != 500 && rec.Code != 404 {
			t.Fatal(rec.Code)
		}
	}
	for _, secret := range []string{"fixture-capability", "fixture-private", "fixture-credential", "fixture panic secret"} {
		if strings.Contains(buf.String(), secret) {
			t.Fatal("secret leaked")
		}
	}
	if !strings.Contains(buf.String(), "/r/:token/upload") {
		t.Fatal("route pattern missing")
	}
}

func TestFileRequestPasswordBruteForceAndExpiredSession(t *testing.T) {
	if err := database.InitDB("sqlite", filepath.Join(t.TempDir(), "fixture.db"), ""); err != nil {
		t.Fatal(err)
	}
	defer database.CloseDB()
	requestPasswords = newPublicRateLimiter()
	requestVerifyLinkRates = newPublicRateLimiter()
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, e := database.DB.Exec("INSERT INTO files (id,filename,path,owner,is_folder,size) VALUES(1,'drop','/','fixture-owner',1,0)"); e != nil {
		t.Fatal(e)
	}
	for _, token := range []string{"fixture-protected-one", "fixture-protected-two"} {
		if _, e := database.DB.Exec("INSERT INTO file_requests(token,folder_id,owner,folder_path,password_hash,expires_unix,max_bytes,max_file_bytes) VALUES(?,1,'fixture-owner','/drop',?,?,1000000,1000)", token, string(hash), time.Now().Add(time.Hour).Unix()); e != nil {
			t.Fatal(e)
		}
	}
	h := NewHandler(&config.Config{}, nil, nil, nil)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	r.POST("/r/:token/verify", h.handleVerifyFileRequest)
	verify := func(token, ip, password string) int {
		req := httptest.NewRequest("POST", "/r/"+token+"/verify", strings.NewReader(fmt.Sprintf(`{"password":%q}`, password)))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = ip + ":12345"
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if strings.Contains(rec.Body.String(), string(hash)) {
			t.Fatal("password hash leaked")
		}
		return rec.Code
	}
	for i := 0; i < 5; i++ {
		if got := verify("fixture-protected-one", "192.0.2.1", "incorrect"); got != 401 {
			t.Fatal("expected wrong password", got)
		}
	}
	if got := verify("fixture-protected-one", "192.0.2.1", "fixture-password"); got != 429 {
		t.Fatal("IP cap bypass", got)
	}
	for i := 0; i < 5; i++ {
		if got := verify("fixture-protected-one", fmt.Sprintf("192.0.2.%d", i+10), "incorrect"); got != 401 {
			t.Fatal("expected wrong password", got)
		}
	}
	if got := verify("fixture-protected-one", "192.0.2.100", "fixture-password"); got != 429 {
		t.Fatal("distributed link cap bypass", got)
	}
	if got := verify("fixture-protected-two", "192.0.2.101", "fixture-password"); got != 200 {
		t.Fatal("unrelated link blocked", got)
	}
	var fr fileRequest
	if e := database.DB.Get(&fr, "SELECT * FROM file_requests WHERE token=?", "fixture-protected-two"); e != nil {
		t.Fatal(e)
	}
	if _, e := database.DB.Exec("INSERT INTO share_sessions(token,share_token,expires_at) VALUES(?,?,?)", "fixture-expired", "file-request:"+fr.Token, time.Now().Add(-time.Minute)); e != nil {
		t.Fatal(e)
	}
	tx, e := database.DB.Beginx()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	if requestGuard(fr, "fixture-expired")(tx) == nil {
		t.Fatal("expired password session reached finalize")
	}
}

func TestFileRequestMediaTypeAndRateMemory(t *testing.T) {
	if err := database.InitDB("sqlite", filepath.Join(t.TempDir(), "fixture.db"), ""); err != nil {
		t.Fatal(err)
	}
	defer database.CloseDB()
	requestRates = newPublicRateLimiter()
	requestLinkRates = newPublicRateLimiter()
	if _, e := database.DB.Exec("INSERT INTO files (id,filename,path,owner,is_folder,size) VALUES(1,'drop','/','fixture-owner',1,0)"); e != nil {
		t.Fatal(e)
	}
	if _, e := database.DB.Exec("INSERT INTO file_requests(token,folder_id,owner,folder_path,password_hash,expires_unix,max_bytes,max_file_bytes) VALUES('fixture-media',1,'fixture-owner','/drop','',?,1000000,1000)", time.Now().Add(time.Hour).Unix()); e != nil {
		t.Fatal(e)
	}
	h := NewHandler(&config.Config{}, nil, nil, nil)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	// With nil uploader/config temp dir, any incorrect acceptance would panic
	// or try disk work; these requests must reject before quota reservation.
	r.POST("/r/:token/upload", func(c *gin.Context) { h.fileRequestUpload(c, true, nil) })
	for _, tc := range []struct {
		contentType string
		length      int64
		want        int
	}{
		{"multipart/form-data; boundary=fixture", 1, 415},
		{"application/json", 1, 415},
		{"application/octet-stream", -1, 413},
		{"application/octet-stream", 1001, 413},
	} {
		req := httptest.NewRequest("POST", "/r/fixture-media/upload?filename=fixture.txt", strings.NewReader("x"))
		req.ContentLength = tc.length
		req.Header.Set("X-File-Request-Upload", "1")
		req.Header.Set("Content-Type", tc.contentType)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("media/length status: got %d want %d", rec.Code, tc.want)
		}
	}
	var used, attempts int64
	database.DB.Get(&used, "SELECT used_bytes FROM file_requests WHERE token='fixture-media'")
	database.DB.Get(&attempts, "SELECT COUNT(*) FROM file_request_attempts WHERE token='fixture-media'")
	if used != 0 || attempts != 0 {
		t.Fatal("invalid media consumed quota")
	}
	lim := newPublicRateLimiter()
	now := time.Now()
	for i := 0; i < 20000; i++ {
		if !lim.allow(fmt.Sprint(i), now, 2, time.Minute) {
			t.Fatal("early capacity denial")
		}
	}
	if lim.allow("new", now, 2, time.Minute) || len(lim.entries) != 20000 {
		t.Fatal("rate map exceeded hard cap")
	}
	if !lim.allow("1", now, 2, time.Minute) {
		t.Fatal("existing entry denied early")
	}
	if !lim.allow("new", now.Add(2*time.Minute), 2, time.Minute) || len(lim.entries) != 1 {
		t.Fatal("expired entries not released")
	}
}

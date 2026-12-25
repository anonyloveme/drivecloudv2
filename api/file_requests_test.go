package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"telecloud/config"
	"telecloud/database"
)

func TestFileRequestHTTP(t *testing.T) {
	dir := t.TempDir()
	if err := database.InitDB("sqlite", filepath.Join(dir, "test.db"), ""); err != nil {
		t.Fatal(err)
	}
	defer database.CloseDB()
	requestRates = newPublicRateLimiter()
	requestPasswords = newPublicRateLimiter()
	requestLinkRates = newPublicRateLimiter()
	requestVerifyLinkRates = newPublicRateLimiter()
	if e := database.SetSetting("admin_username", "alice"); e != nil {
		t.Fatal(e)
	}
	for _, u := range []string{"alice", "bob"} {
		if _, e := database.DB.Exec("INSERT INTO files (filename,path,owner,is_folder,size) VALUES ('drop','/',?,1,0)", u); e != nil {
			t.Fatal(e)
		}
	}
	var id int64
	database.RODB.Get(&id, "SELECT id FROM files WHERE owner='alice'")
	alice, _ := database.CreateSession("alice")
	bob, _ := database.CreateSession("bob")
	h := NewHandler(&config.Config{TempDir: filepath.Join(dir, "temp")}, nil, nil, nil)
	var calls int
	var mu sync.Mutex
	var hook func()
	fake := func(ctx context.Context, fp, name, dest, mime, task string, cfg *config.Config, owner string, guard func(*database.WrappedTx) error) (int64, string, error) {
		if b, e := os.ReadFile(fp); e != nil || len(b) == 0 || owner != "alice" || dest != "/drop" || mime != "application/octet-stream" {
			t.Errorf("bad data/scope")
			return 0, "", errors.New("fake failed")
		}
		if hook != nil {
			hook()
		}
		tx, e := database.DB.Beginx()
		if e != nil {
			return 0, "", e
		}
		defer tx.Rollback()
		if e = guard(tx); e != nil {
			return 0, "", e
		}
		mu.Lock()
		calls++
		mu.Unlock()
		// Same owner/path uniqueness mechanism; actual uploader's unique insert is
		// covered separately by DB and upload integration tests.
		return 1, name, tx.Commit()
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	owner := r.Group("/api", authMiddleware(), csrfMiddleware())
	owner.POST("/folders/:id/file-requests", h.handleCreateFileRequest)
	owner.GET("/folders/:id/file-requests", h.handleListFileRequests)
	owner.DELETE("/file-requests/:token", h.handleRevokeFileRequest)
	r.GET("/r/:token/meta", h.handleFileRequestMeta)
	r.POST("/r/:token/verify", h.handleVerifyFileRequest)
	r.POST("/r/:token/upload", func(c *gin.Context) { h.fileRequestUpload(c, true, fake) })
	r.GET("/s/:token/meta", h.handleGetSharedFileMeta)
	request := func(method, url, body, login, session string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if strings.Contains(url, "/upload?") {
			req.Header.Set("Content-Type", "application/octet-stream")
		}
		req.Header.Set("X-File-Request-Upload", "1")
		if strings.Contains(req.URL.Path, "/upload") {
			req.Header.Set("Content-Type", "application/octet-stream")
		}
		req.Header.Set("X-File-Request-Session", session)
		if login != "" {
			req.AddCookie(&http.Cookie{Name: "session_token", Value: login})
			req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "fixture"})
			req.Header.Set(csrfHeaderName, "fixture")
		}
		// independent synthetic IPs, except explicit rate tests below
		req.RemoteAddr = "127.0.0." + strconv.Itoa(len(url)%200+1) + ":12345"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	httpChecks := 0
	expect := func(w *httptest.ResponseRecorder, want int) {
		httpChecks++
		t.Helper()
		if w.Code != want {
			t.Fatalf("status %d != %d: %s", w.Code, want, w.Body.String())
		}
	}
	base := "/api/folders/" + strconv.FormatInt(id, 10) + "/file-requests"
	create := func(password string) string {
		w := request("POST", base, `{"hours":24,"max_mib":1,"max_file_mib":1,"password":"`+password+`"}`, alice, "")
		expect(w, 201)
		var v map[string]any
		json.Unmarshal(w.Body.Bytes(), &v)
		return v["token"].(string)
	}
	expect(request("POST", base, `{"hours":24,"max_mib":1,"max_file_mib":1}`, "", ""), 401)
	expect(request("POST", base, `{"hours":24,"max_mib":1,"max_file_mib":1}`, bob, ""), 404)
	token := create("secret")
	route := "/r/" + token
	expect(request("GET", route+"/meta", "", "", ""), 200)
	expect(request("GET", "/s/"+token+"/meta", "", "", ""), 404)
	expect(request("GET", route+"/files", "", "", ""), 404)
	expect(request("GET", base, "", "", ""), 401)
	expect(request("DELETE", "/api/file-requests/"+token, "", bob, ""), 404)
	expect(request("POST", route+"/upload?filename=a.txt", "x", alice, alice), 401)
	expect(request("POST", route+"/verify", `{"password":"wrong"}`, "", ""), 401)
	w := request("POST", route+"/verify", `{"password":"secret"}`, "", "")
	expect(w, 200)
	var s map[string]string
	json.Unmarshal(w.Body.Bytes(), &s)
	sess := s["session"]
	expect(request("POST", route+"/upload?filename=..%2Fa.txt", "x", "", sess), 400)
	expect(request("POST", route+"/upload?filename=a.txt&overwrite=true", "x", "", sess), 400)
	expect(request("POST", route+"/upload?filename=a.txt&path=/other", "x", "", sess), 400)
	expect(request("POST", route+"/upload?filename=a.txt", "", "", sess), 413)
	expect(request("POST", route+"/upload?filename=a.txt", "x", "", sess), 201)
	other := create("secret")
	expect(request("POST", "/r/"+other+"/upload?filename=a.txt", "x", "", sess), 401)
	// Total quota atomic: set near ceiling and launch 2 requests with 5 bytes each.
	if _, e := database.DB.Exec("UPDATE file_requests SET used_bytes=? WHERE token=?", (1<<20)-5, token); e != nil {
		t.Fatal(e)
	}
	out := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() { out <- request("POST", route+"/upload?filename=b.txt", "12345", "", sess).Code }()
	}
	a, b := <-out, <-out
	if !((a == 201 && b == 429) || (a == 429 && b == 201)) {
		t.Fatalf("quota concurrent %d/%d", a, b)
	}
	// In-flight revoke and expiry block publication at guarded final transaction.
	rev := create("")
	hook = func() { database.DB.Exec("UPDATE file_requests SET revoked=1 WHERE token=?", rev) }
	expect(request("POST", "/r/"+rev+"/upload?filename=c.txt", "x", "", ""), 502)
	expect(request("GET", "/r/"+rev+"/meta", "", "", ""), 404)
	exp := create("")
	hook = func() {
		database.DB.Exec("UPDATE file_requests SET expires_unix=? WHERE token=?", time.Now().Unix()-1, exp)
	}
	expect(request("POST", "/r/"+exp+"/upload?filename=d.txt", "x", "", ""), 502)
	hook = nil
	expect(request("DELETE", "/api/file-requests/"+token, "", alice, ""), 204)
	expect(request("POST", route+"/upload?filename=x.txt", "x", "", sess), 404)
	if calls != 2 {
		t.Fatalf("published %d", calls)
	}
	// Body-length mismatch and bounded cleanup with fresh token.
	fresh := create("")
	req := httptest.NewRequest("POST", "/r/"+fresh+"/upload?filename=short.txt", io.NopCloser(bytes.NewReader([]byte("x"))))
	req.ContentLength = 3
	req.Header.Set("X-File-Request-Upload", "1")
	if strings.Contains(req.URL.Path, "/upload") {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	req.RemoteAddr = "127.0.0.252:12345"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	expect(rec, 400)
	// Moving or deleting the destination never redirects uploads into another path.
	requestRates = newPublicRateLimiter()
	moved := create("")
	hook = func() { database.DB.Exec("UPDATE files SET filename='moved' WHERE id=?", id) }
	expect(request("POST", "/r/"+moved+"/upload?filename=e.txt", "x", "", ""), 502)
	expect(request("GET", "/r/"+moved+"/meta", "", "", ""), 404)
	hook = nil
	database.DB.Exec("UPDATE files SET filename='drop' WHERE id=?", id)
	missing := create("")
	database.DB.Exec("UPDATE files SET deleted_at=CURRENT_TIMESTAMP WHERE id=?", id)
	expect(request("GET", "/r/"+missing+"/meta", "", "", ""), 404)
	database.DB.Exec("UPDATE files SET deleted_at=NULL WHERE id=?", id)
	// Rate cap: fixed client, request with valid token but oversized body length.
	rate := create("")
	for i := 0; i < 13; i++ {
		req := httptest.NewRequest("POST", "/r/"+rate+"/upload?filename=x.txt", strings.NewReader("x"))
		req.ContentLength = requestFileMax + 1
		req.Header.Set("X-File-Request-Upload", "1")
		if strings.Contains(req.URL.Path, "/upload") {
			req.Header.Set("Content-Type", "application/octet-stream")
		}
		req.RemoteAddr = "127.0.0.253:1"
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if i < 12 {
			expect(rec, 413)
		} else {
			expect(rec, 429)
		}
	}

	t.Logf("PASS %d explicit HTTP response checks plus concurrent quota, publication and temp cleanup assertions", httpChecks)
	entries, e := os.ReadDir(h.cfg.TempDir)
	if e != nil || len(entries) != 0 {
		t.Fatalf("temp leak: %v %v", entries, e)
	}
}

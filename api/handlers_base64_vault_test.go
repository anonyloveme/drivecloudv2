package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"telecloud/database"
	"telecloud/vault"
)

type vaultHTTPFake struct {
	data          []byte
	scope, marker string
	put, deleted  int
}

func (f *vaultHTTPFake) Scope(context.Context) (string, error) { return "fixture-scope", nil }
func (f *vaultHTTPFake) Put(ctx context.Context, scope, marker string, r io.Reader, size int64, p func(int64)) (vault.Part, error) {
	var e error
	f.data, e = io.ReadAll(r)
	if e != nil {
		return vault.Part{}, e
	}
	f.scope = scope
	f.marker = marker
	f.put++
	return vault.Part{MessageID: 111, DocumentID: 222, Size: size}, nil
}
func (f *vaultHTTPFake) Fetch(ctx context.Context, scope, marker string, p vault.Part, w io.Writer) error {
	if scope != f.scope || marker != f.marker || p.MessageID != 111 || p.DocumentID != 222 {
		return vault.ErrIntegrity
	}
	_, e := w.Write(f.data)
	return e
}
func (f *vaultHTTPFake) Delete(ctx context.Context, scope, marker string, p vault.Part) error {
	if scope != f.scope || marker != f.marker || p.MessageID != 111 || p.DocumentID != 222 {
		return vault.ErrIntegrity
	}
	f.deleted++
	return nil
}

type deadlineRecorder struct{ *httptest.ResponseRecorder }

func (r deadlineRecorder) SetReadDeadline(time.Time) error  { return nil }
func (r deadlineRecorder) SetWriteDeadline(time.Time) error { return nil }

func TestVaultHTTPAuthCSRFAndDownload(t *testing.T) {
	dir := t.TempDir()
	if e := database.InitDB("sqlite", filepath.Join(dir, "db.sqlite"), ""); e != nil {
		t.Fatal(e)
	}
	defer database.CloseDB()
	if e := database.SetSetting("admin_username", "admin"); e != nil {
		t.Fatal(e)
	}
	if _, e := database.DB.Exec("INSERT INTO child_accounts(username,password_hash,force_password_change) VALUES('alice','fixture',0),('bob','fixture',0)"); e != nil {
		t.Fatal(e)
	}
	alice, e := database.CreateSession("alice")
	if e != nil {
		t.Fatal(e)
	}
	bob, e := database.CreateSession("bob")
	if e != nil {
		t.Fatal(e)
	}
	admin, e := database.CreateSession("admin")
	if e != nil {
		t.Fatal(e)
	}
	f := &vaultHTTPFake{}
	service, e := vault.New(database.DB.DB.DB, f, filepath.Join(dir, "stage"), func(string) (uint64, error) { return 2 << 30, nil })
	if e != nil {
		t.Fatal(e)
	}
	defer service.Close()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(gzipMiddleware())
	g := r.Group("/api", authMiddleware(), csrfMiddleware())
	registerVaultHandlers(g, service)
	base := "/api/tools/base64/vault"
	do := func(method, path, token, contentType, body string, csrf bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "session_token", Value: token})
		}
		if csrf {
			req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "fixture"})
			req.Header.Set(csrfHeaderName, "fixture")
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		req.Header.Set("Accept-Encoding", "gzip")
		// Use the gzip-bypassing download route; other responses don't need decode
		// for status checks. JSON responses below request identity encoding where needed.
		if method == http.MethodPost || method == http.MethodGet || method == http.MethodPut {
			req.Header.Del("Accept-Encoding")
		}
		out := httptest.NewRecorder()
		r.ServeHTTP(deadlineRecorder{out}, req)
		return out
	}
	want := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status {
			t.Fatalf("want %d got %d (%s)", status, w.Code, w.Body.String())
		}
	}
	reserveBody := "{\"name\":\"Ảnh.txt\",\"mime\":\"text/plain\",\"size\":3}"
	want(do("GET", base, "", "", "", false), 401)
	want(do("POST", base, alice, "application/json", reserveBody, false), 403)
	want(do("POST", base, alice, "application/json", "{\"name\":\"x\",\"size\":3,\"owner\":\"bob\"}", true), 400)
	ares := do("POST", base, alice, "application/json", reserveBody, true)
	want(ares, 201)
	var a vault.PublicAsset
	if e = json.Unmarshal(ares.Body.Bytes(), &a); e != nil || a.ID == "" {
		t.Fatal(a, e)
	}
	asset := base + "/" + a.ID
	want(do("GET", asset, bob, "", "", false), 404)
	want(do("GET", asset, admin, "", "", false), 404)
	want(do("GET", base+"/download/"+a.ID, bob, "", "", false), 400)
	want(do("GET", base+"/download/"+a.ID+"?format=packet", bob, "", "", false), 404)
	want(do("PUT", asset+"/content", alice, "text/plain", "abc", true), 400)
	want(do("PUT", asset+"/content", bob, "application/octet-stream", "abc", true), 404)
	want(do("PUT", asset+"/content", alice, "application/octet-stream", "abc", false), 403)
	want(do("POST", asset+"/reconcile", bob, "", "", true), 404)
	want(do("POST", asset+"/reconcile", alice, "", "", false), 403)
	want(do("PUT", asset+"/content", alice, "application/octet-stream", "abc", true), 200)
	if f.put != 1 {
		t.Fatal("wrong upload count")
	}
	var normal int
	if e = database.DB.Get(&normal, "SELECT COUNT(*) FROM files"); e != nil || normal != 0 {
		t.Fatal(normal, e)
	}
	list := do("GET", base, bob, "", "", false)
	want(list, 200)
	if strings.Contains(list.Body.String(), a.ID) {
		t.Fatal("cross-owner inventory leak")
	}
	tx, e := database.DB.Beginx()
	if e != nil {
		t.Fatal(e)
	}
	e = vaultChildDeletionGuard(context.Background(), tx, "alice")
	_ = tx.Rollback()
	if e != vault.ErrConflict {
		t.Fatal("account deletion guard", e)
	}
	for _, fmt := range []string{"packet", "raw", "dataurl"} {
		out := do("GET", base+"/download/"+a.ID+"?format="+fmt, alice, "", "", false)
		want(out, 200)
		if out.Header().Get("Content-Type") != "text/plain; charset=utf-8" || out.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(out.Header().Get("Content-Disposition"), "attachment") {
			t.Fatal("unsafe download headers", out.Header())
		}
		if fmt == "raw" && out.Body.String() != "YWJj" {
			t.Fatal(out.Body.String())
		}
		if fmt == "dataurl" && out.Body.String() != "data:text/plain;base64,YWJj" {
			t.Fatal(out.Body.String())
		}
		if fmt == "packet" && !strings.HasSuffix(out.Body.String(), "\nYWJj\n-----END FILE-BASE64-----") {
			t.Fatal(out.Body.String())
		}
	}
	want(do("DELETE", asset, bob, "", "", true), 404)
	want(do("DELETE", asset, alice, "", "", false), 403)
	want(do("DELETE", asset, alice, "", "", true), 204)
	if f.deleted != 1 {
		t.Fatal("wrong delete count")
	}
	want(do("GET", asset, alice, "", "", false), 404)
}

func TestVaultRecoveredDeletionHTTPErrorSafe(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	vaultError(c, vault.ErrDeleteBlocked)
	if w.Code != http.StatusConflict || strings.TrimSpace(w.Body.String()) != "{\"error\":\"recovered_filename_deletion_blocked\"}" {
		t.Fatal("unexpected error disclosure")
	}
}

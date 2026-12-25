package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"telecloud/config"
	"telecloud/database"
)

func publicShareFixtureRouter(h *Handler) *gin.Engine {
	r := gin.New()
	r.GET("/s/:token/meta", h.handleGetSharedFileMeta)
	r.GET("/s/:token/api/files", h.handleGetSharedFolderFiles)
	r.GET("/s/:token/zip", h.handleDownloadSharedFolderZip)
	r.POST("/s/:token/verify", h.handleVerifySharePassword)
	r.GET("/s/:token/download", h.handleDownloadSharedFile)
	r.GET("/s/:token/stream", h.handleStreamSharedFile)
	r.GET("/s/:token/thumb", h.handleGetSharedThumb)
	r.GET("/s/:token/file/:id/dl", h.handleDownloadSharedFileInFolder)
	r.GET("/s/:token/file/:id/stream", h.handleStreamSharedFileInFolder)
	r.GET("/s/:token/file/:id/thumb", h.handleGetSharedFileThumbInFolder)
	r.GET("/s/:token/cbz/list", h.handleGetSharedComicPages)
	r.GET("/s/:token/cbz/page", h.handleGetSharedComicPage)
	r.GET("/s/:token/epub/meta", h.handleGetSharedEpubMeta)
	r.GET("/s/:token/epub/resource/*path", h.handleGetSharedEpubResource)
	r.GET("/s/:token/file/:id/cbz/list", h.handleGetSharedComicPages)
	r.GET("/s/:token/file/:id/epub/meta", h.handleGetSharedEpubMeta)
	return r
}
func publicShareReq(t *testing.T, r *gin.Engine, method, uri, body string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
	t.Helper()
	q := httptest.NewRequest(method, uri, strings.NewReader(body))
	if method == "POST" {
		q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie != nil {
		q.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, q)
	if w.Code != want {
		t.Fatalf("%s %s status=%d want=%d: %s", method, uri, w.Code, want, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("missing private public response headers on %s", uri)
	}
	return w
}
func shareExec(t *testing.T, q string, args ...interface{}) {
	t.Helper()
	if _, err := database.DB.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}
func TestPublicSharedFolderDTOPathAndThumbnailIsolation(t *testing.T) {
	initShareScopeTestDB(t)
	base := "/alice-secret-persisted-parent/share_%!"
	token := "fixture-root-viewer"
	otherToken := "fixture-child-private-token"
	addShareScopeFixture(t, "share_%!", "/alice-secret-persisted-parent", "alice", true, 0, nil, &token)
	message, zero := 91, 0
	id := addShareScopeFixture(t, "photo.png", base, "alice", false, 11, &message, &otherToken)
	invalidThumbID := addShareScopeFixture(t, "plain.txt", base, "alice", false, 12, &message, nil)
	childID := addShareScopeFixture(t, "nested", base, "alice", true, 0, nil, nil)
	addShareScopeFixture(t, "child.txt", base+"/nested", "alice", false, 17, &message, nil)
	addShareScopeFixture(t, "empty", base, "alice", true, 0, nil, nil)
	addShareScopeFixture(t, "cross-owner.txt", base, "bob", false, 100, &message, nil)
	addShareScopeFixture(t, "sibling.txt", base+"-other", "alice", false, 100, &message, nil)
	addShareScopeFixture(t, "wildcard.txt", "/alice-secret-persisted-parent/shareXX!", "alice", false, 100, &message, nil)
	addShareScopeFixture(t, "provisional.txt", base, "alice", false, 100, &zero, nil)
	addShareScopeFixture(t, "pending.txt", base, "alice", false, 100, nil, nil)
	addShareScopeFixture(t, "malformed.txt", base+"/../private", "alice", false, 100, &message, nil)
	addShareScopeFixture(t, "../escape.txt", base, "alice", false, 100, &message, nil)
	dir := t.TempDir()
	thumbDir := filepath.Join(dir, "thumbs")
	if err := os.Mkdir(thumbDir, 0700); err != nil {
		t.Fatal(err)
	}
	ownThumb := filepath.Join(thumbDir, "fixture-thumb.png")
	foreignLocal := filepath.Join(dir, "fixture-secret-local.txt")
	if err := os.WriteFile(ownThumb, []byte("fixture thumbnail only"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(foreignLocal, []byte("fixture unrelated local data"), 0600); err != nil {
		t.Fatal(err)
	}
	shareExec(t, "UPDATE files SET thumb_path=?, share_password=?, share_views=77 WHERE id=?", ownThumb, "fixture-hash", id)
	shareExec(t, "UPDATE files SET thumb_path=? WHERE id=?", foreignLocal, invalidThumbID)
	h := &Handler{cfg: &config.Config{ThumbsDir: thumbDir}}
	r := publicShareFixtureRouter(h)
	route := "/s/" + token
	w := publicShareReq(t, r, "GET", route+"/meta", "", nil, 200)
	if !strings.Contains(w.Body.String(), `"is_folder":true`) {
		t.Fatal("metadata-first folder distinction failed")
	}
	w = publicShareReq(t, r, "GET", route+"/api/files", "", nil, 200)
	var got struct {
		Files []map[string]json.RawMessage `json:"files"`
		Total int64                        `json:"total_size"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 4 || got.Total != 40 {
		t.Fatalf("unexpected public list len=%d total=%d", len(got.Files), got.Total)
	}
	expected := map[string]bool{"id": true, "filename": true, "size": true, "created_at": true, "is_folder": true, "mime_type": true, "has_thumb": true}
	for _, row := range got.Files {
		if len(row) != len(expected) {
			t.Fatalf("unexpected number of fields in public row %d", len(row))
		}
		for k := range row {
			if !expected[k] {
				t.Fatalf("unexpected public field %s", k)
			}
		}
		var name string
		var hasThumb bool
		_ = json.Unmarshal(row["filename"], &name)
		_ = json.Unmarshal(row["has_thumb"], &hasThumb)
		if hasThumb != (name == "photo.png") {
			t.Fatalf("thumbnail presence wrong for %s", name)
		}
	}
	for _, bad := range []string{"alice-secret", "fixture-child-private-token", "fixture-hash", "thumb_path", "message_id", "share_token", "fixture-secret-local", "cross-owner", "malformed", "provisional", "pending", "escape.txt"} {
		if strings.Contains(w.Body.String(), bad) {
			t.Fatalf("private/ineligible content leaked: %s", bad)
		}
	}
	for _, requestPath := range []string{"../private", "/nested/../../private", "nested/../nested", "nested\\secret"} {
		publicShareReq(t, r, "GET", route+"/api/files?path="+url.QueryEscape(requestPath), "", nil, 403)
	}
	w = publicShareReq(t, r, "GET", route+"/api/files?path=%2Fnested", "", nil, 200)
	if !strings.Contains(w.Body.String(), "child.txt") || strings.Contains(w.Body.String(), "photo.png") {
		t.Fatal("nested listing wrong")
	}
	w = publicShareReq(t, r, "GET", route+"/api/files?path=%2Fempty", "", nil, 200)
	if !strings.Contains(w.Body.String(), `"files":[]`) {
		t.Fatal("empty list is not an array")
	}
	w = publicShareReq(t, r, "GET", route+"/file/"+strconv.Itoa(id)+"/thumb", "", nil, 200)
	if w.Body.String() != "fixture thumbnail only" {
		t.Fatal("wrong thumbnail content")
	}
	publicShareReq(t, r, "GET", route+"/file/"+strconv.Itoa(invalidThumbID)+"/thumb", "", nil, 404)
	publicShareReq(t, r, "GET", route+"/file/"+strconv.Itoa(childID)+"/stream", "", nil, 404)
}
func TestPublicSharedFolderBoundariesPasswordExpiryAndRevocation(t *testing.T) {
	initShareScopeTestDB(t)
	token := "fixture-protected-folder"
	root := addShareScopeFixture(t, "drop", "/", "alice", true, 0, nil, &token)
	msg, zero := 91, 0
	own := addShareScopeFixture(t, "own.cbz", "/drop", "alice", false, 10, &msg, nil)
	foreign := addShareScopeFixture(t, "foreign.cbz", "/drop", "bob", false, 10, &msg, nil)
	sibling := addShareScopeFixture(t, "sibling.epub", "/drop-other", "alice", false, 10, &msg, nil)
	bad := addShareScopeFixture(t, "malformed.cbz", "/drop/../private", "alice", false, 10, &msg, nil)
	pending := addShareScopeFixture(t, "pending.cbz", "/drop", "alice", false, 10, &zero, nil)
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-pass"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	shareExec(t, "UPDATE files SET share_password=? WHERE id=?", string(hash), root)
	h := &Handler{}
	r := publicShareFixtureRouter(h)
	route := "/s/" + token
	publicShareReq(t, r, "GET", route+"/meta", "", nil, 401)
	publicShareReq(t, r, "GET", route+"/api/files", "", nil, 401)
	publicShareReq(t, r, "GET", route+"/zip", "", nil, 403)
	publicShareReq(t, r, "GET", route+"/file/"+strconv.Itoa(own)+"/dl", "", nil, 403)
	publicShareReq(t, r, "POST", route+"/verify", "password=bad", nil, 401)
	ver := publicShareReq(t, r, "POST", route+"/verify", "password=fixture-pass", nil, 200)
	cookies := ver.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("missing share session")
	}
	cookie := cookies[0]
	publicShareReq(t, r, "GET", route+"/api/files", "", cookie, 200)
	// Denied calls never reach the real storage reader.
	for _, tc := range []struct{ id, status int }{{foreign, 404}, {sibling, 403}, {bad, 403}, {pending, 404}} {
		for _, suffix := range []string{"/dl", "/stream", "/thumb", "/cbz/list", "/epub/meta"} {
			publicShareReq(t, r, "GET", route+"/file/"+strconv.Itoa(tc.id)+suffix, "", cookie, tc.status)
		}
	}
	exp := time.Now().Add(-time.Hour)
	shareExec(t, "UPDATE files SET share_expires_at=? WHERE id=?", exp, root)
	for _, suffix := range []string{"/meta", "/api/files", "/zip", "/file/" + strconv.Itoa(own) + "/dl", "/file/" + strconv.Itoa(own) + "/stream", "/file/" + strconv.Itoa(own) + "/thumb", "/file/" + strconv.Itoa(own) + "/epub/meta"} {
		publicShareReq(t, r, "GET", route+suffix, "", cookie, 410)
	}
	shareExec(t, "UPDATE files SET share_token=NULL WHERE id=?", root)
	publicShareReq(t, r, "GET", route+"/meta", "", cookie, 404)
	publicShareReq(t, r, "GET", route+"/file/"+strconv.Itoa(own)+"/stream", "", cookie, 404)

	// Single-file CBZ/EPUB routes previously bypassed expiry.
	single := "fixture-expired-single"
	singleID := addShareScopeFixture(t, "book.cbz", "/", "alice", false, 10, &msg, &single)
	w := publicShareReq(t, r, "GET", "/s/"+single+"/meta", "", nil, 200)
	if !strings.Contains(w.Body.String(), `"is_folder":false`) {
		t.Fatal("metadata-first single file distinction failed")
	}
	shareExec(t, "UPDATE files SET share_expires_at=? WHERE id=?", exp, singleID)
	for _, suffix := range []string{"/cbz/list", "/cbz/page?path=abc.jpg", "/epub/meta", "/epub/resource/test.xhtml"} {
		publicShareReq(t, r, "GET", "/s/"+single+suffix, "", nil, 410)
	}
}
func TestPublicSharedZipNoTraversingArchiveEntries(t *testing.T) {
	initShareScopeTestDB(t)
	token := "fixture-zip-guard"
	base := "/share_%!"
	addShareScopeFixture(t, "share_%!", "/", "alice", true, 0, nil, &token)
	addShareScopeFixture(t, "safe", base, "alice", true, 0, nil, nil)
	addShareScopeFixture(t, "nested", base+"/safe", "alice", true, 0, nil, nil)
	addShareScopeFixture(t, "foreign", base, "bob", true, 0, nil, nil)
	addShareScopeFixture(t, "sibling", base+"other", "alice", true, 0, nil, nil)
	addShareScopeFixture(t, "../../escape", base, "alice", true, 0, nil, nil)
	addShareScopeFixture(t, "traverse", base+"/../private", "alice", true, 0, nil, nil)
	addShareScopeFixture(t, "C:bad", base, "alice", true, 0, nil, nil)
	addShareScopeFixture(t, ".. ", base, "alice", true, 0, nil, nil)
	h := &Handler{}
	r := publicShareFixtureRouter(h)
	publicShareReq(t, r, "GET", "/s/"+token+"/zip?path=%2F..", "", nil, 403)
	w := publicShareReq(t, r, "GET", "/s/"+token+"/zip", "", nil, 200)
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"share_%!/safe/": true, "share_%!/safe/nested/": true}
	if len(z.File) != len(want) {
		t.Fatalf("unexpected zip entries %d", len(z.File))
	}
	for _, f := range z.File {
		if !want[f.Name] {
			t.Fatalf("unsafe archive name: %s", f.Name)
		}
		delete(want, f.Name)
	}
}

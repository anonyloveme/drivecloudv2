package api

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"telecloud/database"
)

func initShareScopeTestDB(t *testing.T) {
	t.Helper()
	if err := database.InitDB("sqlite", filepath.Join(t.TempDir(), "share-scope.db"), ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })
	gin.SetMode(gin.TestMode)
}

func addShareScopeFixture(t *testing.T, name, dir, owner string, isFolder bool, size int64, messageID *int, token *string) int {
	t.Helper()
	result, err := database.DB.Exec("INSERT INTO files (filename,path,owner,is_folder,size,message_id,share_token) VALUES (?,?,?,?,?,?,?)",
		name, dir, owner, isFolder, size, messageID, token)
	if err != nil {
		t.Fatal(err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return int(id)
}

func TestSharedFolderScopeUsesOwnerAndLiteralPath(t *testing.T) {
	initShareScopeTestDB(t)
	shareToken := "fixture-folder"
	addShareScopeFixture(t, "team_%!", "/", "alice", true, 0, nil, &shareToken)
	message := 123
	own := addShareScopeFixture(t, "report.txt", "/team_%!", "alice", false, 10, &message, nil)
	foreign := addShareScopeFixture(t, "separate-account.txt", "/team_%!", "bob", false, 20, &message, nil)
	addShareScopeFixture(t, "nested.txt", "/team_%!/working", "alice", false, 30, &message, nil)
	addShareScopeFixture(t, "unshared.txt", "/teamXA!/working", "alice", false, 40, &message, nil)

	h := &Handler{}
	r := gin.New()
	r.GET("/s/:token/api/files", h.handleGetSharedFolderFiles)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/s/fixture-folder/api/files", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var got struct {
		Files     []struct{ Filename string } `json:"files"`
		TotalSize int64                       `json:"total_size"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 1 || got.Files[0].Filename != "report.txt" || got.TotalSize != 40 {
		t.Fatalf("folder scope returned %d rows totaling %d bytes, want 1 visible row totaling 40 bytes", len(got.Files), got.TotalSize)
	}

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	if item, err := h.resolveSharedFileInFolder(ctx, shareToken, own); err != nil || item.ID != own {
		t.Fatalf("shared owner item could not be resolved: %v", err)
	}
	if _, err := h.resolveSharedFileInFolder(ctx, shareToken, foreign); err == nil {
		t.Fatal("item from different owner must not be resolved")
	}
}

func TestSharedFolderZipOnlyContainsOwnedDescendants(t *testing.T) {
	initShareScopeTestDB(t)
	shareToken := "fixture-zip"
	addShareScopeFixture(t, "team_%!", "/", "alice", true, 0, nil, &shareToken)
	addShareScopeFixture(t, "working", "/team_%!", "alice", true, 0, nil, nil)
	addShareScopeFixture(t, "own", "/team_%!/working", "alice", true, 0, nil, nil)
	addShareScopeFixture(t, "foreign", "/team_%!/working", "bob", true, 0, nil, nil)
	addShareScopeFixture(t, "unshared", "/teamXA!/working", "alice", true, 0, nil, nil)

	// Directory-only ZIP fixture: no Telegram reads or writes.
	h := &Handler{}
	r := gin.New()
	r.GET("/s/:token/zip", h.handleDownloadSharedFolderZip)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/s/fixture-zip/zip", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"team_%!/working/": true, "team_%!/working/own/": true}
	if len(z.File) != len(want) {
		t.Fatalf("ZIP contains %d entries, want %d", len(z.File), len(want))
	}
	for _, f := range z.File {
		if !want[f.Name] {
			t.Fatal("ZIP contains a directory outside the expected shared subtree")
		}
		delete(want, f.Name)
	}
}

func TestShareCreateRejectsLongPasswordWithoutChangingLink(t *testing.T) {
	initShareScopeTestDB(t)
	existingToken := "fixture-existing-share"
	message := 123
	id := addShareScopeFixture(t, "report.txt", "/", "alice", false, 10, &message, &existingToken)
	h := &Handler{}
	r := gin.New()
	r.POST("/api/files/:id/share", func(c *gin.Context) {
		c.Set("username", "alice")
		h.handleShareFile(c)
	})
	share := func(password string) *httptest.ResponseRecorder {
		form := url.Values{"password": {password}}
		request := httptest.NewRequest(http.MethodPost, "/api/files/"+strconv.Itoa(id)+"/share", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, request)
		return w
	}
	if w := share(strings.Repeat("é", 37)); w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for password over the byte limit", w.Code)
	}
	var token, hash sql.NullString
	if err := database.RODB.Get(&token, "SELECT share_token FROM files WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	if !token.Valid || token.String != existingToken {
		t.Fatal("invalid password changed the existing link")
	}

	if w := share(strings.Repeat("é", 36)); w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 for valid byte-limit password", w.Code)
	}
	if err := database.RODB.Get(&hash, "SELECT share_password FROM files WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	if !hash.Valid || len(hash.String) == 0 {
		t.Fatal("successful protected share must store a password hash")
	}
}

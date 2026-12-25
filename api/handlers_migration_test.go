package api

import (
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"telecloud/database"
	"testing"
)

func TestMigrationQuarantineUserSafe(t *testing.T) {
	initShareScopeTestDB(t)
	must := func(q string, a ...interface{}) {
		t.Helper()
		if _, e := database.DB.Exec(q, a...); e != nil {
			t.Fatal(e)
		}
	}
	must("INSERT INTO upload_tasks(id,filename,owner) VALUES('legacy-fixture-1','qa','alice')")
	must("INSERT INTO upload_chunks(task_id,chunk_index) VALUES('legacy-fixture-1',0)")
	must("INSERT INTO drive_migration_quarantine(kind,object_id,reason_code) VALUES('upload_task','legacy-fixture-1','legacy_interrupted_upload')")
	folder := addShareScopeFixture(t, "team_%", "/", "alice", true, 0, nil, nil)
	protected := addShareScopeFixture(t, "unresolved", "/team_%", "alice", false, 123, nil, nil)
	otherMessage := 321
	normal := addShareScopeFixture(t, "other", "/elsewhere", "alice", false, 10, &otherMessage, nil)
	wild := addShareScopeFixture(t, "safe", "/teamXA", "alice", false, 10, &otherMessage, nil)
	must("UPDATE files SET deleted_at=CURRENT_TIMESTAMP WHERE id IN (?,?,?)", folder, protected, normal)
	must("INSERT INTO drive_migration_quarantine(kind,object_id,reason_code) VALUES('missing_message_ref',CAST(? AS TEXT),'preexisting_reference_unresolved')", protected)
	// Nil Telegram config: any unsafe remote cleanup would not be appropriate here.
	h := &Handler{}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("username", c.GetHeader("X-Fixture-Owner"))
		c.Set("is_admin", c.GetHeader("X-Fixture-Role") == "admin")
	})
	r.POST("/cancel", h.handleCancelUpload)
	r.GET("/check/:task_id", h.handleGetUploadCheck)
	r.GET("/status", h.handleGetMigrationStatus)
	r.POST("/empty", h.handleEmptyTrash)
	r.DELETE("/permanent/:id", h.handlePermanentDeleteFile)
	call := func(method, path, body, owner, role string) *httptest.ResponseRecorder {
		q := httptest.NewRequest(method, path, strings.NewReader(body))
		q.Header.Set("X-Fixture-Owner", owner)
		q.Header.Set("X-Fixture-Role", role)
		if body != "" {
			q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, q)
		return w
	}
	for _, route := range []string{"/cancel", "/check/legacy-fixture-1"} {
		method := http.MethodPost
		body := url.Values{"task_id": {"legacy-fixture-1"}}.Encode()
		if strings.HasPrefix(route, "/check") {
			method = http.MethodGet
			body = ""
		}
		w := call(method, route, body, "alice", "")
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "legacy_task_requires_review") {
			t.Fatalf("owned protected task response %d", w.Code)
		}
	}
	w := call("POST", "/empty", "", "alice", "")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "legacy_file_requires_review") {
		t.Fatalf("empty trash protected %d", w.Code)
	}
	w = call("DELETE", "/permanent/"+itoaFixture(folder), "", "alice", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("folder containing unresolved ref %d", w.Code)
	}
	w = call("GET", "/status", "", "alice", "")
	if w.Code != http.StatusForbidden {
		t.Fatal("non-admin saw review report")
	}
	w = call("GET", "/status", "", "alice", "admin")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "\"review_only\":true") || strings.Contains(w.Body.String(), "legacy-fixture-1") {
		t.Fatal("admin aggregate report incorrect")
	}
	for _, id := range []int{folder, protected, normal, wild} {
		var n int
		database.RODB.Get(&n, "SELECT COUNT(*) FROM files WHERE id=?", id)
		if n != 1 {
			t.Fatal("delete touched protected or unrelated metadata")
		}
	}
	var n int
	database.RODB.Get(&n, "SELECT COUNT(*) FROM upload_chunks WHERE task_id='legacy-fixture-1'")
	if n != 1 {
		t.Fatal("stale receipt deleted")
	}
	ids, e := database.FolderDescendantIDs("alice", "/team_%")
	if e != nil || len(ids) != 1 || ids[0] != protected {
		t.Fatal("folder prefix wildcard leak")
	}
	result, e := database.DeleteOwnedFileIDs([]int{normal}, "alice", true)
	if e != nil {
		t.Fatal("ordinary unrelated trash deletion must remain available", e)
	}
	if len(result.Messages) != 0 {
		t.Fatal("shared remote message must not be deleted")
	}
	must("INSERT INTO upload_tasks(id,filename,owner) VALUES('new-valid','ok','alice')")
	must("DELETE FROM upload_tasks WHERE id='new-valid'")
}
func itoaFixture(id int) string { // use strconv without leaking any real user identifiers
	return strconv.Itoa(id)
}

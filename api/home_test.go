package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"telecloud/database"
)

func homeFixture(t *testing.T) {
	t.Helper()
	if err := database.InitDB("sqlite", filepath.Join(t.TempDir(), "home.db"), ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })
	homeExec(t, "INSERT INTO settings(key,value) VALUES('admin_username','admin')")
	homeExec(t, "INSERT INTO child_accounts(username,password_hash) VALUES('alice','fixture'),('bob','fixture')")
}
func homeExec(t *testing.T, q string, args ...interface{}) {
	t.Helper()
	if _, err := database.DB.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}
func homeRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	// Internal synthetic test-only identity middleware. Production routes use
	// authMiddleware; an HTTP X-Owner header never authenticates production.
	r.Use(func(c *gin.Context) { c.Set("username", c.GetHeader("X-Fixture-Owner")); c.Next() })
	h := &Handler{}
	r.GET("/home", h.handleDriveHome)
	r.GET("/activity", h.handleDriveActivity)
	r.GET("/storage-history", h.handleDriveStorageHistory)
	r.POST("/folders", h.handlePostFolders)
	r.PUT("/files/:id/rename", h.handleRenameFile)
	r.DELETE("/files/:id", h.handleDeleteFile)
	r.POST("/files/:id/restore", h.handleRestoreFile)
	return r
}
func homeRequest(t *testing.T, r *gin.Engine, owner, method, path string, form url.Values, code int) string {
	t.Helper()
	var req *http.Request
	if form != nil {
		req = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	req.Header.Set("X-Fixture-Owner", owner)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != code {
		t.Fatalf("%s %s status=%d want=%d response=%s", method, path, w.Code, code, w.Body.String())
	}
	return w.Body.String()
}
func TestDriveHomeOwnerProjectionAndCompletedOnly(t *testing.T) {
	homeFixture(t)
	homeExec(t, `INSERT INTO files (filename,path,owner,is_folder,size,message_id,mime_type,share_token,share_password,thumb_path,deleted_at) VALUES
		('family.jpg','/alice/photos','alice',0,100,101,'image/jpeg','fixture-secret-share-token','fixture-secret-hash','fixture-secret-thumb-path',NULL),
		('clip.mp4','/alice','alice',0,200,102,'application/octet-stream',NULL,NULL,NULL,NULL),
		('missing.bin','/alice','alice',0,999,NULL,NULL,NULL,NULL,NULL,NULL),
		('pending.bin','/alice','alice',0,888,0,NULL,NULL,NULL,NULL,NULL),
		('trash.txt','/alice','alice',0,40,103,'text/plain',NULL,NULL,NULL,CURRENT_TIMESTAMP),
		('alice','/','alice',1,0,NULL,NULL,NULL,NULL,NULL,NULL),
		('photos','/alice','alice',1,0,NULL,NULL,NULL,NULL,NULL,NULL),
		('other-private.txt','/bob','bob',0,300,104,'text/plain',NULL,NULL,NULL,NULL),
		('admin-only.txt','/','admin',0,500,105,'text/plain',NULL,NULL,NULL,NULL)`)
	r := homeRouter()
	body := homeRequest(t, r, "alice", "GET", "/home", nil, 200)
	for _, bad := range []string{"fixture-secret", "message_id", "share_token", "share_password", "thumb_path", "other-private", "admin-only", "missing.bin", "pending.bin", "trash.txt", "/alice/"} {
		if strings.Contains(body, bad) {
			t.Fatalf("unexpected sensitive/incomplete field %s", bad)
		}
	}
	var result struct {
		Storage      database.DriveStorage `json:"storage"`
		Recent       []homeRecent          `json:"recent"`
		Categories   []homeCategory        `json:"categories"`
		ActiveShares int                   `json:"active_shares"`
	}
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	if result.Storage.ActiveBytes != 300 || result.Storage.TrashedBytes != 40 || result.Storage.FileCount != 2 || result.Storage.FolderCount != 1 || result.Storage.TrashFileCount != 1 || len(result.Recent) != 2 || len(result.Categories) != 5 || result.ActiveShares != 1 {
		t.Fatalf("incorrect completed-only metrics: %+v", result)
	}
	if result.Categories[0].Bytes != 100 || result.Categories[1].Bytes != 200 {
		t.Fatalf("unexpected file hints: %+v", result.Categories)
	}
	var photo bool
	for _, f := range result.Recent {
		if f.Filename == "family.jpg" {
			photo = f.Path == "/photos" && f.HasThumb
		}
	}
	if !photo {
		t.Fatal("recent path/thumb not projected correctly")
	}
	adminBody := homeRequest(t, r, "admin", "GET", "/home", nil, 200)
	if strings.Contains(adminBody, "family.jpg") || strings.Contains(adminBody, "other-private") || !strings.Contains(adminBody, "admin-only.txt") {
		t.Fatal("admin dashboard isn't owner-only")
	}
	homeRequest(t, r, "", "GET", "/home", nil, 401)
	homeRequest(t, r, "missing", "GET", "/home", nil, 401)
}
func homeRecord(t *testing.T, owner, action, name string, commit bool) {
	t.Helper()
	tx, err := database.DB.Beginx()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := database.RecordDriveActivity(tx, owner, action, 11, name, "/"+owner+"/pics", 42); err != nil {
		t.Fatal(err)
	}
	if commit {
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
}
func TestDriveActivityFiltersCursorAndDeletedAccount(t *testing.T) {
	homeFixture(t)
	r := homeRouter()
	if body := homeRequest(t, r, "alice", "GET", "/activity", nil, 200); !strings.Contains(body, `"events":[]`) {
		t.Fatal("preexisting history fabricated")
	}
	homeRecord(t, "alice", database.DriveUpload, "new-photo.jpg", true)
	homeRecord(t, "alice", database.DriveFileReceived, "received.mp4", true)
	homeRecord(t, "alice", database.DriveRename, "rolledback.jpg", false)
	homeRecord(t, "bob", database.DriveUpload, "other-private.jpg", true)
	homeRecord(t, "admin", database.DriveUpload, "admin-private.jpg", true)
	body := homeRequest(t, r, "alice", "GET", "/activity?days=7&action=all&limit=1", nil, 200)
	var page struct {
		Events []activityRow `json:"events"`
		Next   string        `json:"next_cursor"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil || len(page.Events) != 1 || page.Next == "" {
		t.Fatalf("bad first page: %v", err)
	}
	old := page.Events[0].ID
	body = homeRequest(t, r, "alice", "GET", "/activity?days=7&limit=1&cursor="+url.QueryEscape(page.Next), nil, 200)
	if err := json.Unmarshal([]byte(body), &page); err != nil || len(page.Events) != 1 || page.Events[0].ID == old || page.Next != "" {
		t.Fatalf("bad second page %v", err)
	}
	body = homeRequest(t, r, "alice", "GET", "/activity?action=file_received", nil, 200)
	if !strings.Contains(body, "received.mp4") || !strings.Contains(body, `"path":"/pics"`) || strings.Contains(body, "new-photo") || strings.Contains(body, "other-private") || strings.Contains(body, "rolledback") {
		t.Fatal("activity filter or privacy failed")
	}
	for _, uri := range []string{"/activity?days=6", "/activity?action=bad", "/activity?limit=101", "/activity?cursor=invalid"} {
		homeRequest(t, r, "alice", "GET", uri, nil, 400)
	}
	homeRequest(t, r, "", "GET", "/activity", nil, 401)
	homeExec(t, "DELETE FROM child_accounts WHERE username='alice'")
	homeExec(t, "INSERT INTO child_accounts(username,password_hash) VALUES('alice','new-fixture')")
	if body := homeRequest(t, r, "alice", "GET", "/activity", nil, 200); !strings.Contains(body, `"events":[]`) {
		t.Fatal("reused username inherited private history")
	}
}

func TestDriveStorageHistoryActualObservationsAndIsolation(t *testing.T) {
	homeFixture(t)
	r := homeRouter()
	body := homeRequest(t, r, "alice", "GET", "/storage-history?days=7", nil, 200)
	if !strings.Contains(body, `"points":[]`) {
		t.Fatal("new history fabricated")
	}
	homeExec(t, "INSERT INTO files(filename,path,owner,is_folder,size,message_id) VALUES('a','/alice','alice',0,20,1),('b','/bob','bob',0,90,2)")
	now := time.Now().UTC().Truncate(24 * time.Hour).Add(time.Hour)
	yesterday := now.AddDate(0, 0, -1)
	if err := database.CaptureDriveStorage(yesterday); err != nil {
		t.Fatal(err)
	}
	homeExec(t, "UPDATE files SET size=30 WHERE owner='alice'")
	if err := database.CaptureDriveStorage(now); err != nil {
		t.Fatal(err)
	}
	// Same UTC day updates the observed snapshot; no duplicate rows.
	if err := database.CaptureDriveStorage(now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	body = homeRequest(t, r, "alice", "GET", "/storage-history?days=7", nil, 200)
	var response struct {
		Points []storagePoint `json:"points"`
		Scope  string         `json:"scope"`
	}
	if err := json.Unmarshal([]byte(body), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Points) != 2 || response.Scope != "logical_data" || response.Points[0].ActiveBytes != 20 || response.Points[1].ActiveBytes != 30 || response.Points[0].Date != yesterday.Format("2006-01-02") {
		t.Fatalf("incorrect storage snapshots: %+v", response)
	}
	homeExec(t, "DELETE FROM child_accounts WHERE username='alice'")
	homeExec(t, "INSERT INTO child_accounts(username,password_hash) VALUES('alice','new-fixture')")
	if body := homeRequest(t, r, "alice", "GET", "/storage-history", nil, 200); !strings.Contains(body, `"points":[]`) {
		t.Fatal("reused username inherited storage history")
	}
}

func TestDriveActivityMutationsOnlyOnSuccess(t *testing.T) {
	homeFixture(t)
	homeExec(t, "INSERT INTO files(id,filename,path,owner,is_folder,size,message_id) VALUES(9,'sample.txt','/alice','alice',0,22,5)")
	r := homeRouter()
	homeRequest(t, r, "alice", "POST", "/folders", url.Values{"name": {"pics"}, "path": {"/"}}, 200)
	homeRequest(t, r, "alice", "PUT", "/files/9/rename", url.Values{"new_name": {"renamed.txt"}}, 200)
	homeRequest(t, r, "bob", "PUT", "/files/9/rename", url.Values{"new_name": {"wrong.txt"}}, 404)
	homeRequest(t, r, "alice", "DELETE", "/files/9", nil, 200)
	homeRequest(t, r, "alice", "DELETE", "/files/9", nil, 200)
	homeRequest(t, r, "alice", "POST", "/files/9/restore", nil, 200)
	homeRequest(t, r, "alice", "POST", "/files/9/restore", nil, 400)
	body := homeRequest(t, r, "alice", "GET", "/activity", nil, 200)
	var result struct{ Events []activityRow }
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Events) != 4 {
		t.Fatalf("want exactly four committed mutations, got %d", len(result.Events))
	}
	for _, event := range result.Events {
		if event.Path != "/" {
			t.Fatal("exposed internal parent path")
		}
	}
	if body := homeRequest(t, r, "bob", "GET", "/activity", nil, 200); !strings.Contains(body, `"events":[]`) {
		t.Fatal("denied rename produced activity")
	}
}

func TestDriveHomeCountsNeverExpiringOwnedRequests(t *testing.T) {
	homeFixture(t)
	homeExec(t, "INSERT INTO files(id,filename,path,owner,is_folder) VALUES(21,'drop','/alice','alice',1),(22,'drop','/bob','bob',1)")
	now := time.Now().Unix()
	for _, row := range []struct {
		token       string
		folder      int
		owner, path string
		expires     int64
		revoked     int
	}{
		{"never", 21, "alice", "/alice/drop", 0, 0},
		{"finite", 21, "alice", "/alice/drop", now + 3600, 0},
		{"revoked", 21, "alice", "/alice/drop", 0, 1},
		{"expired", 21, "alice", "/alice/drop", now - 1, 0},
		{"moved", 21, "alice", "/alice/previous", 0, 0},
		{"foreign", 22, "bob", "/bob/drop", 0, 0},
	} {
		homeExec(t, "INSERT INTO file_requests(token,folder_id,owner,folder_path,password_hash,expires_unix,max_bytes,max_file_bytes,revoked) VALUES(?,?,?,?,?,?,?,?,?)", row.token, row.folder, row.owner, row.path, "", row.expires, 0, requestFileMax, row.revoked)
	}
	r := homeRouter()
	var result struct {
		ActiveRequests int `json:"active_requests"`
	}
	if err := json.Unmarshal([]byte(homeRequest(t, r, "alice", "GET", "/home", nil, 200)), &result); err != nil || result.ActiveRequests != 2 {
		t.Fatalf("want two current owner requests, got %+v (%v)", result, err)
	}
	if err := json.Unmarshal([]byte(homeRequest(t, r, "bob", "GET", "/home", nil, 200)), &result); err != nil || result.ActiveRequests != 1 {
		t.Fatalf("want one separate owner request, got %+v (%v)", result, err)
	}
}

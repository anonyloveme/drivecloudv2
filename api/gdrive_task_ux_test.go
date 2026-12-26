package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"telecloud/database"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"telecloud/tgclient"
	"telecloud/ws"
)

func openGoogleFixture(t *testing.T, id, user string, admin bool, want int) map[string]any {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"open_task_id": id})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/gdrive/import", strings.NewReader(string(b)))
	c.Request.Header.Set("Content-Type", "application/json")
	token := uuid.NewString()
	homeExec(t, "INSERT INTO sessions(token,username,expires_at) VALUES(?,?,?)", token, user, time.Now().Add(time.Hour))
	c.Request.AddCookie(&http.Cookie{Name: "session_token", Value: token})
	c.Set("username", user)
	c.Set("is_admin", admin)
	(&Handler{}).handlePostGDriveImport(c)
	if w.Code != want {
		t.Fatalf("open task status=%d want=%d body=%s", w.Code, want, w.Body.String())
	}
	var out map[string]any
	if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
		t.Fatal(e)
	}
	return out
}
func removeGoogleTaskFixture(id string) {
	tgclient.TaskMutex.Lock()
	delete(tgclient.UploadTasks, id)
	tgclient.TaskMutex.Unlock()
}
func TestGoogleTaskOpenDestinationExactOwnerAndIdentity(t *testing.T) {
	homeFixture(t)
	if _, _, e := createDriveFolderWithID("/alice", "Fixture", "alice", false, nil); e != nil {
		t.Fatal(e)
	}
	p, folderID, e := createDriveFolderWithID("/alice", "Fixture", "alice", false, nil)
	if e != nil || p != "/alice/Fixture (1)" || folderID <= 0 {
		t.Fatalf("actual unique root missing: %s %d %v", p, folderID, e)
	}
	id := uuid.NewString()
	defer removeGoogleTaskFixture(id)
	scope, _, err := database.DriveAccountScope(database.RODB, "alice")
	if err != nil {
		t.Fatal(err)
	}
	meta := ws.GoogleImportProgress{AccountScope: scope, PlanReady: true, SourceName: "Fixture", SourceKind: "folder", PlannedItems: 1, PlannedFolders: 1, CreatedFolders: 1, DestinationReady: true, DestinationPath: "/Fixture (1)", DestinationFolderID: folderID, Finished: true}
	tgclient.UpdateGoogleImportTask(id, "alice", "done", "done", meta)
	out := openGoogleFixture(t, id, "alice", false, 200)
	if out["path"] != "/Fixture (1)" || len(out) != 1 {
		t.Fatalf("actual destination not projected: %v", out)
	}
	openGoogleFixture(t, id, "bob", false, 404)
	openGoogleFixture(t, id, "admin", true, 404)
	homeExec(t, "UPDATE files SET deleted_at=CURRENT_TIMESTAMP WHERE id=?", folderID)
	if _, newID, e := createDriveFolderWithID("/alice", "Fixture (1)", "alice", false, nil); e != nil || newID == folderID {
		t.Fatal("fixture recreation failed")
	}
	openGoogleFixture(t, id, "alice", false, 404)
	rootID := uuid.NewString()
	defer removeGoogleTaskFixture(rootID)
	meta.DestinationPath = "/"
	meta.DestinationFolderID = 0
	meta.SourceKind = "file"
	meta.PlannedFolders = 0
	meta.CreatedFolders = 0
	meta.PlannedFiles = 1
	meta.ImportedFiles = 1
	tgclient.UpdateGoogleImportTask(rootID, "alice", "done", "done", meta)
	if openGoogleFixture(t, rootID, "alice", false, 200)["path"] != "/" {
		t.Fatal("implicit root rejected")
	}
	listingID := uuid.NewString()
	defer removeGoogleTaskFixture(listingID)
	tgclient.UpdateGoogleImportTask(listingID, "alice", "processing", "listing", ws.GoogleImportProgress{AccountScope: scope})
	openGoogleFixture(t, listingID, "alice", false, 409)
}
func TestGoogleEmptyImportRecordsActualRootWithoutTelegram(t *testing.T) {
	homeFixture(t)
	d := mockDrive(func(r *http.Request) (int, string, string) {
		if strings.HasSuffix(r.URL.Path, "/"+rootID) {
			return 200, `{"id":"` + rootID + `","name":"Empty source","mimeType":"application/vnd.google-apps.folder"}`, "application/json"
		}
		return 200, `{"files":[]}`, "application/json"
	})
	id := uuid.NewString()
	defer removeGoogleTaskFixture(id)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	driveImportSlots <- struct{}{}
	a, dest := fixtureDriveAuthority(t, "alice", "/alice")
	tgclient.UpdateGoogleImportTask(id, "alice", "processing", "listing", ws.GoogleImportProgress{AccountScope: googleAccountScope(a)})
	(&Handler{}).processDrivePlan(ctx, cancel, d, driveRef{ID: rootID}, id, dest, a, "rename")
	status := tgclient.GetTask(id)
	if status == nil || status.Status != "done" || status.Filename != "Empty source" || status.GoogleImport == nil {
		t.Fatal("empty source metadata missing")
	}
	p := status.GoogleImport
	if !p.Finished || p.PlannedItems != 1 || p.CompletedItems != 1 || p.CreatedFolders != 1 || p.ImportedFiles != 0 || p.DestinationPath != "/Empty source" || p.DestinationFolderID <= 0 || status.ETA != 0 {
		t.Fatalf("incorrect empty source confirmation %+v", p)
	}
	if openGoogleFixture(t, id, "alice", false, 200)["path"] != "/Empty source" {
		t.Fatal("created root destination not navigable")
	}
}

func TestV1GoogleTaskProjectionRejectsRecreatedAccount(t *testing.T) {
	homeFixture(t)
	a, _ := fixtureDriveAuthority(t, "alice", "/alice")
	if _, _, e := createDriveFolderWithID("/alice", "OldSource", "alice", false, nil); e != nil {
		t.Fatal(e)
	}
	id := uuid.NewString()
	defer removeGoogleTaskFixture(id)
	folderID, e := driveDestinationIdentity(database.RODB, "/alice/OldSource", "alice", false)
	if e != nil {
		t.Fatal(e)
	}
	meta := ws.GoogleImportProgress{AccountScope: googleAccountScope(a), PlanReady: true, Finished: true, SourceName: "private-fixture-name", SourceKind: "folder", PlannedItems: 1, PlannedFolders: 1, CreatedFolders: 1, DestinationReady: true, DestinationPath: "/OldSource", DestinationFolderID: folderID}
	tgclient.UpdateGoogleImportTask(id, "alice", "done", "private-fixture-message", meta)
	activeID := uuid.NewString()
	defer removeGoogleTaskFixture(activeID)
	activeMeta := meta
	activeMeta.Finished = false
	tgclient.UpdateGoogleImportTask(activeID, "alice", "processing", "private-fixture-message", activeMeta)
	h := &Handler{}
	request := func(token, endpoint, method string, run func(*gin.Context), want int, contains bool) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(method, endpoint, nil)
		c.Request.AddCookie(&http.Cookie{Name: "session_token", Value: token})
		c.Set("username", "alice")
		c.Set("is_admin", false)
		c.Params = gin.Params{{Key: "task_id", Value: id}}
		run(c)
		if w.Code != want || strings.Contains(w.Body.String(), "private-fixture-name") != contains {
			t.Fatalf("projection status=%d want=%d contains=%v body=%s", w.Code, want, contains, w.Body.String())
		}
	}
	request(a.session, "/api/tasks?known="+id, "GET", h.handleGetTasks, 200, true)
	request(a.session, "/api/progress/"+id, "GET", h.handleGetProgress, 200, true)
	if openGoogleFixture(t, id, "alice", false, 200)["path"] != "/OldSource" {
		t.Fatal("current account destination hidden")
	}
	homeExec(t, "DELETE FROM child_accounts WHERE username='alice'")
	homeExec(t, "DELETE FROM sessions WHERE username='alice'")
	homeExec(t, "INSERT INTO child_accounts(username,password_hash) VALUES('alice','replacement-fixture')")
	recreated, _ := fixtureDriveAuthority(t, "alice", "/alice")
	if googleAccountScope(recreated) == meta.AccountScope {
		t.Fatal("same-name incarnation reused")
	}
	request(recreated.session, "/api/tasks?known="+id, "GET", h.handleGetTasks, 200, false)
	request(recreated.session, "/api/progress/"+id, "GET", h.handleGetProgress, 404, false)
	openGoogleFixture(t, id, "alice", false, 404)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/upload/cancel", strings.NewReader("task_id="+activeID))
	c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.Request.AddCookie(&http.Cookie{Name: "session_token", Value: recreated.session})
	c.Set("username", "alice")
	c.Set("is_admin", false)
	h.handleCancelUpload(c)
	if w.Code != 404 || tgclient.GetTask(activeID).Status != "processing" || tgclient.CancelTask(activeID, "alice") {
		t.Fatal("recreated account cancelled old active task")
	}
	if tgclient.GetTask(id) == nil {
		t.Fatal("fixture did not exercise retained terminal task")
	}
}
